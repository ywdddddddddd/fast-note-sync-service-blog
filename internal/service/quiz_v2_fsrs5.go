package service

// FSRS-5: the single scheduler the site runs.
//
// The equations, the 19 default weights and the decay/factor pair are the ones published by
// open-spaced-repetition (py-fsrs v5, DEFAULT_PARAMETERS). They are written out here rather than
// imported because the service ships as one static binary and because every constant below is
// part of the product's contract: a reader's next review date must be reproducible from this
// file alone.
//
// Three things are deliberately *not* stock FSRS-5, because they are product decisions:
//
//	1. The six business grades (1..6) are mapped onto FSRS's four (1..4) by fsrs5G. A grade of
//	   1..6 must never be fed into D0/D'/ShortTerm directly — grade 5 and 6 would read as
//	   "Easy"/"Good" in FSRS's own numbering and silently inflate memory.
//	2. A first "Easy" answer uses S0 = 16 - 2*bankDiff days instead of w3. That makes the first
//	   interval 14/12/10/8/6 days for an easy..hard question, and — because the interval is
//	   derived from S and the target retention — raising rTarget still tightens it.
//	3. Every interval is anchored on the profile's study-day boundary (nextRefresh) rather than
//	   on "now + N days", so a reader who studies at 23:00 and one who studies at 07:00 see the
//	   same due date.
//
// FSRS-5：站点唯一运行的调度器。
//
// 方程、19 个默认权重与 decay/factor 取自 open-spaced-repetition（py-fsrs v5 的
// DEFAULT_PARAMETERS）。这里把它们写出来而不是引依赖，一是服务以单个静态二进制发布，二是下面
// 每个常量都是产品契约的一部分：读者的下次复习日期必须仅凭这个文件就能复现。
//
// 有三处刻意不是原版 FSRS-5，因为它们是产品决定：
//
//	1. 六档业务评分（1..6）由 fsrs5G 映射到 FSRS 的四档（1..4）。1..6 绝不能直接代入
//	   D0/D'/ShortTerm——5 和 6 在 FSRS 自己的编号里会被读成「Easy」「Good」，悄悄放大记忆量。
//	2. 首答「简单」用 S0 = 16 - 2*bankDiff 天而不是 w3。这使首轮间隔对易..难的题分别是
//	   14/12/10/8/6 天；又因为间隔由 S 与目标保持率共同推出，调高 rTarget 仍会收紧它。
//	3. 每个间隔都锚定在账号的学习日边界（nextRefresh）上，而不是「现在 + N 天」，因此 23:00
//	   学习的读者与 07:00 学习的读者看到同一个到期日。

import (
	"fmt"
	"hash/fnv"
	"math"
	"strconv"
)

// fsrs5W is the FSRS-5 default weight vector, in the order the published equations use it.
//
// fsrs5W 是 FSRS-5 的默认权重向量，顺序与公开方程一致。
var fsrs5W = [19]float64{
	0.40255, 1.18385, 3.173, 15.69105, 7.1949,
	0.5345, 1.4604, 0.0046, 1.54575, 0.1192,
	1.01925, 1.9395, 0.11, 0.29605, 2.2698,
	0.2315, 2.9898, 0.51655, 0.6621,
}

const (
	// fsrs5Decay and fsrs5Factor are the forgetting curve's two constants:
	// R(t,S) = (1 + factor*t/S)^decay, which equals 0.9 exactly at t = S.
	//
	// fsrs5Decay 与 fsrs5Factor 是遗忘曲线的两个常量：
	// R(t,S) = (1 + factor*t/S)^decay，在 t = S 时恰好等于 0.9。
	fsrs5Decay  = -0.5
	fsrs5Factor = 19.0 / 81.0

	// fsrs5MaxS is the stability ceiling: ten years, the point at which a card is retired.
	// fsrs5MaxDays is the ceiling for a scheduled interval before graduation.
	//
	// fsrs5MaxS 是 stability 上限：十年，卡片到此退役。
	// fsrs5MaxDays 是毕业之前调度间隔的上限。
	fsrs5MaxS    = 3650.0
	fsrs5MaxDays = 365
)

// FSRS5AlgoSemver is the version stamped on every card and review-log row this path writes. It is
// the label a later parameter fit (P2) and the ECE report (M12) group by, so two rows produced by
// different formulas can never be averaged together by accident.
//
// FSRS5AlgoSemver 是这条路径写入每张卡片与每条复习日志的版本号。它是后续参数拟合（P2）与 ECE
// 报告（M12）的分组标签，使两套公式产出的行绝不会被意外平均到一起。
const FSRS5AlgoSemver = "v2.1.0"

// The six business grades. The numbers are what the workbench sends, so they must not be
// renumbered; fsrs5G is the only place that turns them into FSRS's own 1..4.
//
// 六档业务评分。数字就是工作台发送的值，不可重新编号；fsrs5G 是唯一把它们变成 FSRS 自己的
// 1..4 的地方。
const (
	GradeAgain    = 1 // 不会 / 答错
	GradeGuess    = 2 // 蒙对
	GradePartial  = 3 // 部分会
	GradeGood     = 4 // 会
	GradeEasy     = 5 // 简单
	GradeMastered = 6 // 直接掌握 / 毕业
)

// fsrs5H is the hazard multiplier per business grade. "Again" is zero because a lapse is not a
// success at all; "Guess" and "Partial" are fractions because a half-remembered answer must not
// earn a full interval; "Good" and "Easy" are one because they are honest recalls.
//
// fsrs5H 是各业务档的风险乘数。「不会」为零，因为遗忘根本不是成功；「蒙对」「部分会」是分数，
// 因为半记得的答案不该拿到完整间隔；「会」「简单」为一，因为它们诚实的回忆。
func fsrs5H(grade int) float64 {
	switch grade {
	case GradeAgain:
		return 0
	case GradeGuess:
		return 0.25
	case GradePartial:
		return 0.50
	case GradeMastered:
		return 1.0
	default:
		return 1.0
	}
}

// fsrs5G maps a business grade onto FSRS's own four-point scale: 1 again, 2 hard, 3 good,
// 4 easy. Guess and Partial both read as "hard" (a weak but non-zero recall), Good as "good",
// Easy as "easy", and anything else (Mastered included) as "good".
//
// fsrs5G 把业务评分映射到 FSRS 自己的四档：1 again、2 hard、3 good、4 easy。「蒙对」与
// 「部分会」都读作 hard（弱但非零的回忆），「会」读作 good，「简单」读作 easy，其余（含
// 「直接掌握」）读作 good。
func fsrs5G(grade int) int {
	switch grade {
	case GradeAgain:
		return 1
	case GradeGuess, GradePartial:
		return 2
	case GradeGood:
		return 3
	case GradeEasy:
		return 4
	default:
		return 3
	}
}

// fsrs5ClampS bounds a stability to [0.1, 3650] days.
//
// fsrs5ClampS 把 stability 夹到 [0.1, 3650] 天。
func fsrs5ClampS(s float64) float64 {
	return fsrsClamp(s, 0.1, fsrs5MaxS)
}

// fsrs5R is the retrievability after t days at stability s. A non-positive stability means the
// card holds no memory yet, so it reads as zero rather than dividing by zero.
//
// fsrs5R 是在 stability 为 s 时经过 t 天后的可提取度。stability 非正说明卡片还没有记忆，
// 因此读作 0 而不是除以零。
func fsrs5R(t, s float64) float64 {
	if s <= 0 {
		return 0
	}
	if t < 0 {
		t = 0
	}
	return math.Pow(1+fsrs5Factor*t/s, fsrs5Decay)
}

// fsrs5Interval is the number of days that brings retrievability down to rTarget. At the
// default 0.90 it returns exactly s, which is the definition of stability.
//
// fsrs5Interval 是把可提取度降到 rTarget 所需的天数。默认 0.90 时它恰好返回 s，
// 这正是 stability 的定义。
func fsrs5Interval(s, rTarget float64) float64 {
	if s <= 0 {
		return 0
	}
	if rTarget <= 0 || rTarget >= 1 {
		rTarget = 0.9
	}
	return s / fsrs5Factor * (math.Pow(rTarget, 1/fsrs5Decay) - 1)
}

// fsrs5D0 is the first-learned difficulty for one FSRS grade: w4 - exp(w5*(G-1)) + 1.
//
// fsrs5D0 是首次学习后按 FSRS 评分给出的 difficulty：w4 - exp(w5*(G-1)) + 1。
func fsrs5D0(fsrsG int) float64 {
	g := float64(qv2ClampInt(fsrsG, 1, 4))
	return fsrsClamp(fsrs5W[4]-math.Exp(fsrs5W[5]*(g-1))+1, 1, 10)
}

// qv2EffectiveBankDiff folds the bank's 1..5 difficulty into the range the priors use, reading
// a missing or out-of-range value as the middle (3) so a bank without difficulty data behaves
// like an average question instead of the easiest one.
//
// qv2EffectiveBankDiff 把题库的 1..5 难度折进先验所用的区间；缺失或越界的值读作中间值（3），
// 使没有难度数据的题库表现得像一道普通题，而不是最容易的题。
func qv2EffectiveBankDiff(bankDiff int) int {
	if bankDiff < 1 || bankDiff > 5 {
		return 3
	}
	return bankDiff
}

// fsrs5DInit is the first-learned difficulty blended with the question's own difficulty:
// prior = 2.0 + 1.5*(bankDiff-1), and the result is half D0 and half prior. A missing
// difficulty uses D0 alone — inventing a prior from no data would be worse than not having one.
//
// fsrs5DInit 是首学 difficulty 与题目自身难度的混合：prior = 2.0 + 1.5*(bankDiff-1)，
// 结果取 D0 与 prior 各一半。难度缺失时只用 D0——凭没有的数据编一个先验比没有先验更糟。
func fsrs5DInit(fsrsG, bankDiff int) float64 {
	d0 := fsrs5D0(fsrsG)
	if bankDiff < 1 || bankDiff > 5 {
		return d0
	}
	prior := 2.0 + 1.5*float64(bankDiff-1)
	return fsrsClamp(0.5*d0+0.5*prior, 1, 10)
}

// fsrs5UpdateD applies the FSRS-5 difficulty update: a linear drift by grade and a mean reversion
// toward D0(good). The bank's own difficulty is blended in by fsrs5DInit for a first learn only
// (A6②): mixing 0.2*prior into every later review would keep pulling a card back to the label
// printed on the question, so the difficulty dimension would never tell two readers apart.
//
// fsrs5UpdateD 应用 FSRS-5 的 difficulty 更新：按评分线性漂移、向 D0(good) 均值回归。题库难度只由
// fsrs5DInit 在首学时融合（A6②）：每次复习都混入 0.2*prior 会不断把卡片拉回题目上印的标签，
// 难度维度就永远区分不出两个读者。
func fsrs5UpdateD(prev float64, fsrsG, bankDiff int) float64 {
	g := qv2ClampInt(fsrsG, 1, 4)
	if prev <= 0 {
		return fsrs5DInit(g, bankDiff)
	}
	d := prev - fsrs5W[6]*float64(g-3)
	return fsrsClamp(fsrs5W[7]*fsrs5D0(4)+(1-fsrs5W[7])*d, 1, 10)
}

// fsrs5S0 is the stability a card gets from its very first answer. Again/Guess/Partial are the
// published w0 and fractions of w2; Easy is the product rule 16 - 2*bankDiff days, which is
// what makes the first interval 14/12/10/8/6 days for an easy..hard question.
//
// fsrs5S0 是卡片第一次作答后得到的 stability。不会/蒙对/部分会用公开的 w0 与 w2 的分数；
// 简单用产品规则 16 - 2*bankDiff 天，正是它让易..难的题首轮间隔为 14/12/10/8/6 天。
func fsrs5S0(grade, bankDiff int) float64 {
	switch grade {
	case GradeAgain:
		return fsrs5ClampS(fsrs5W[0])
	case GradeGuess:
		return fsrs5ClampS(fsrs5W[2] * 0.25)
	case GradePartial:
		return fsrs5ClampS(fsrs5W[2] * 0.50)
	case GradeEasy:
		return fsrs5ClampS(float64(16 - 2*qv2EffectiveBankDiff(bankDiff)))
	default:
		return fsrs5ClampS(fsrs5W[2])
	}
}

// fsrs5Success is the stability gain after a successful recall:
//
//	S' = S * (1 + exp(w8) * (11-D) * S^-w9 * (exp(w10*(1-R))-1) * h)
//
// A recall the scheduler itself expected to fail (R < 0.5) is capped at h = 0.5: remembering
// something it had written off is evidence, but not the same evidence as a clean scheduled
// review, and letting h through there would let a lucky streak double a card's interval.
//
// fsrs5Success 是成功回忆后的 stability 增益：
//
//	S' = S * (1 + exp(w8) * (11-D) * S^-w9 * (exp(w10*(1-R))-1) * h)
//
// 调度器自己都预期会忘（R < 0.5）时，h 被压到 0.5：想起一件它已判定遗忘的事是证据，但与一次
// 干净的按期复习不是同一种证据；若放行，一次侥幸的连对就能把卡片间隔翻倍。
func fsrs5Success(s, d, r, h float64) float64 {
	if s <= 0 {
		s = fsrs5W[2]
	}
	if d <= 0 {
		d = 5
	}
	r = fsrsClamp(r, 0, 1)
	if r < 0.5 && h > 0.5 {
		h = 0.5
	}
	gain := math.Exp(fsrs5W[8]) * (11 - d) * math.Pow(s, -fsrs5W[9]) *
		(math.Exp(fsrs5W[10]*(1-r)) - 1) * h
	return fsrs5ClampS(s * (1 + gain))
}

// fsrs5Lapse is the stability left after a forgotten review:
//
//	S' = min(S, w11 * D^-w12 * ((S+1)^w13 - 1) * exp(w14*(1-R)))
//
// fsrs5Lapse 是遗忘一次之后留下的 stability：
//
//	S' = min(S, w11 * D^-w12 * ((S+1)^w13 - 1) * exp(w14*(1-R)))
func fsrs5Lapse(s, d, r float64) float64 {
	if s <= 0 {
		return fsrs5ClampS(fsrs5W[0])
	}
	if d <= 0 {
		d = 5
	}
	r = fsrsClamp(r, 0, 1)
	lapse := fsrs5W[11] * math.Pow(d, -fsrs5W[12]) * (math.Pow(s+1, fsrs5W[13]) - 1) *
		math.Exp(fsrs5W[14]*(1-r))
	if lapse > s {
		lapse = s
	}
	return fsrs5ClampS(lapse)
}

// fsrs5ShortTerm is the same-sitting update: a flashback answered right reinforces the card by
// 41% (G=3), one answered wrong halves it (G=1).
//
// fsrs5ShortTerm 是当轮回闪的更新：答对把卡片强化 41%（G=3），答错减半（G=1）。
func fsrs5ShortTerm(s float64, fsrsG int) float64 {
	if s <= 0 {
		s = fsrs5W[0]
	}
	g := float64(qv2ClampInt(fsrsG, 1, 4))
	return fsrs5ClampS(s * math.Exp(fsrs5W[17]*(g-3+fsrs5W[18])))
}

// lastIntervalDays is the interval the card was actually given last time. It prefers the
// stored LastInterval and only falls back to the due/last-review difference for rows written
// before that column existed — POST /defer moves due_at without a review, so the difference can
// understate the interval and must never be the primary source.
//
// lastIntervalDays 是卡片上一次真正得到的间隔。它优先读存储的 LastInterval，只对该列存在之前
// 写入的行回退到 due/last_review 之差——POST /defer 会不经过复习就移动 due_at，因此那个差值
// 可能低估间隔，绝不能作为主要来源。
func lastIntervalDays(prev FSRSCard) int {
	if prev.LastInterval > 0 {
		return prev.LastInterval
	}
	if prev.LastReviewAt > 0 && prev.DueAt > prev.LastReviewAt {
		if d := int(math.Round(float64(prev.DueAt-prev.LastReviewAt) / float64(fsrsDaySeconds))); d >= 1 {
			return d
		}
	}
	return 0
}

// fsrs5FuzzDays spreads intervals of three days or more by up to ±8%, deterministically per
// (profile, question, repetition): the same review always lands on the same day, so a retry or
// a double-submitted request cannot move a card, while two cards learned together stop falling
// due together. Short intervals are never fuzzed — a ±8% jitter on "tomorrow" is noise, not
// spacing.
//
// fsrs5FuzzDays 把三天及以上的间隔按 ±8% 抖动，且按（档案、题目、第几次复习）确定：同一次复习
// 永远落在同一天，因此重试或重复提交都不会移动卡片，而一起学到的两张卡片也不会一起到期。
// 短间隔从不抖动——对「明天」做 ±8% 的抖动只是噪声，不是间隔。
func fsrs5FuzzDays(days int, profileID, qid string, reps int, fuzzEnabled bool) (int, float64) {
	if !fuzzEnabled || days < 3 {
		return days, 0
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(profileID + "|" + qid + "|" + strconv.Itoa(reps)))
	u := float64(h.Sum64()%20001)/10000.0 - 1.0 // [-1, 1]
	fuzzed := int(math.Round(float64(days) * (1 + 0.08*u)))
	fuzzed = qv2ClampInt(fuzzed, 3, fsrs5MaxDays)
	return fuzzed, 0.08 * u
}

// ScheduleTraceV2 is everything one scheduled review is allowed to explain: the days it really
// took, the days it was planned for, the days the retention formula used, that retention, the
// hazard multiplier, the fuzz it applied, the interval it produced and the sentences the
// workbench shows behind "why?".
//
// ScheduleTraceV2 是一次调度允许解释的全部内容：实际经过的天数、原本计划的天数、保持率公式
// 所用的天数、该保持率、风险乘数、施加的抖动、产出的间隔，以及工作台在「为什么」背后展示的句子。
type ScheduleTraceV2 struct {
	TActual   int
	TPlanned  int
	TEff      int
	Retention float64
	H         float64
	FuzzPct   float64
	Days      int
	Factors   []string
}

// FSRSScheduleV2Pure is the one scheduling pure function: the live grader, the AdjustSRS replay,
// the M10 forward-load forecast and cmd/quizsim all call it, so the formulas exist exactly once.
// Its arguments and return values are the ones FSRSScheduleV2 always had; that name is now a thin
// alias kept for the call sites written against it.
//
// The rules a flashback obeys — and the reason this function is longer than the equations:
//
//  1. A flashback on an old card never overwrites the multi-day interval or the last-review
//     timestamp the reader just earned (A6①): three minutes of short-term memory must not erase
//     a scheduling decision that was worth days.
//  2. A flashback drifts difficulty gently (±0.1/±0.3) rather than running a full update: it is
//     a same-sitting reinforcement, not a spaced review.
//  3. The same-day ceiling (T-38): the positive gain fires at most once per study day, only for a
//     card that failed today and has not been rescued yet, and it is capped at the stability the
//     card held when that day started. A card that did not fail today only counts day_recovered.
//  4. DayReps is consumed by a flashback and by nothing else, so one ordinary cross-day review
//     cannot eat the day's three re-flashes.
//  5. The interval is anchored on nextRefresh, so "tomorrow" means the profile's next study day
//     and not "24 hours from this second"; a guessed answer never lengthens an interval.
//
// FSRSScheduleV2Pure 是唯一的调度纯函数：线上判分、AdjustSRS 重判、M10 前向负载推演与
// cmd/quizsim 都调它，公式因此只有一份。参数与返回值与 FSRSScheduleV2 完全一致，后者现在是
// 一层薄别名，留给按旧名字写的调用点。
//
// 回闪必须遵守的规则，也正是这个函数比方程更长的原因：
//
//  1. 老卡上的回闪绝不覆盖读者刚挣到的多天间隔与上次复习时间（A6①）：三分钟的短期记忆不该
//     抹掉一个价值数天的调度决定。
//  2. 回闪只让 difficulty 轻微漂移（±0.1/±0.3），而不是跑完整更新：它是当轮强化，不是间隔复习。
//  3. 同日天花板（T-38）：正向增益每个学习日最多触发一次，只对今日曾失误且尚未补救的卡生效，
//     并封顶在当日开始时的 stability。今日未失误的卡只记 day_recovered。
//  4. DayReps 只由回闪消耗，别的都不消耗，因此一次普通的跨天复习吃不掉当天三次回闪额度。
//  5. 间隔锚定在 nextRefresh 上，因此「明天」指账号的下一个学习日，而不是「此刻起 24 小时」；
//     蒙对的答案绝不延长间隔。
func FSRSScheduleV2Pure(profileID, qid string, prev FSRSCard, grade int, h float64,
	now, nextRefresh int64, rTarget float64, bankDiff int, isFlashback bool, fuzzEnabled bool) (FSRSCard, ScheduleTraceV2) {

	if grade < GradeAgain || grade > GradeMastered {
		grade = GradeGood
	}
	if now <= 0 {
		now = 1
	}
	if nextRefresh <= now {
		nextRefresh = now + fsrsDaySeconds
	}
	rTarget = fsrs5ClampRTarget(rTarget)
	if h <= 0 {
		h = fsrs5H(grade)
	}

	fsrsG := fsrs5G(grade)
	next := prev
	next.AlgoVer = 2
	next.Grade = grade

	s := prev.Stability
	if s < 0 {
		s = 0
	}
	d := prev.Difficulty
	if d <= 0 {
		d = fsrs5D0(fsrsG)
	}
	planned := lastIntervalDays(prev)
	actual := 0
	if prev.LastReviewAt > 0 && now > prev.LastReviewAt {
		actual = int(math.Round(float64(now-prev.LastReviewAt) / float64(fsrsDaySeconds)))
	}
	overdue := 0
	if prev.DueAt > 0 && now > prev.DueAt {
		overdue = int(math.Round(float64(now-prev.DueAt) / float64(fsrsDaySeconds)))
	}

	// t_eff caps the elapsed days at twice the planned interval. A month away from a five-day
	// card says nothing about a five-day memory: letting the raw gap through would deflate the
	// retention the success formula reads and pay the reader for having been absent, which is
	// the opposite of what a spaced-repetition scheduler is for.
	//
	// t_eff 把实际经过天数封顶在计划间隔的两倍。离开一张五天卡片一个月，并不能说明那个
	// 五天记忆如何：放行原始间隔会压低成功公式读到的保持率，等于为「缺席」付钱，而这正是
	// 间隔复习调度器要避免的事。
	tEff := actual
	if planned > 0 && actual > 2*planned {
		tEff = 2 * planned
	}
	r := fsrs5R(float64(tEff), s)

	trace := ScheduleTraceV2{
		TActual:   actual,
		TPlanned:  planned,
		TEff:      tEff,
		Retention: r,
		H:         h,
		Factors:   make([]string, 0, 6),
	}
	next.OverdueDays = overdue
	if overdue > 0 {
		trace.Factors = append(trace.Factors, fmt.Sprintf("逾期 %d 天", overdue))
	}
	if tEff != actual {
		trace.Factors = append(trace.Factors, fmt.Sprintf("逾期封顶 2×（t=%d天）", tEff))
	}

	// ── Same-sitting flashback ────────────────────────────────────────────────────────────
	if isFlashback {
		// A flashback is the only thing that consumes the day's three re-flashes, and it is the
		// only branch that may write LastReviewAt on a card that never had one (A6①).
		//
		// 回闪是当天三次额度唯一的消耗者，也是唯一可能给从未复习过的卡片写 LastReviewAt 的分支（A6①）。
		next.DayReps++
		if grade == GradeAgain {
			s = fsrs5ShortTerm(s, 1)
			d = fsrsClamp(d+0.3, 1, 10)
			next.State = FSRSStateRelearning
			next.DayFailed = 1
			next.GraduatedReason = ""
			next.DueAt = nextRefresh
			next.LastInterval = 1
			trace.Factors = append(trace.Factors, "回闪答错：回到明日复习")
		} else {
			if prev.DayFailed == 1 && prev.DayRecovered == 0 {
				// One rescue per study day, capped at the stability the card held when the day
				// started: re-flashing a card just failed must never beat answering it right
				// the first time.
				//
				// 每个学习日只补救一次，并封顶在当日开始时的 stability：刚答错的卡靠回闪
				// 绝不该赢过第一次就答对。
				sRec := fsrs5ShortTerm(s, 3)
				capS := fsrs5W[2]
				if prev.StabilityBeforeDay > 0 {
					capS = prev.StabilityBeforeDay
				}
				s = math.Min(sRec, capS)
				d = fsrsClamp(d-0.1, 1, 10)
				trace.Factors = append(trace.Factors, "回闪答对：当日首次补救")
			} else {
				// Nothing to rescue: the card either did not fail today (its multi-day interval
				// is already scheduled) or has already been rescued once.
				//
				// 没有可补救的东西：卡片今日未失误（多天间隔已经排好），或已经补救过一次。
				trace.Factors = append(trace.Factors, "回闪答对：不放大 S")
			}
			if prev.DueAt < nextRefresh {
				next.DueAt = nextRefresh
				next.LastInterval = 1
			}
			next.DayRecovered = prev.DayRecovered + 1
			if next.State == FSRSStateNew {
				next.State = FSRSStateLearning
			}
		}
		if prev.LastReviewAt <= 0 {
			next.LastReviewAt = now
		}
		next.Stability = fsrs5ClampS(s)
		next.Difficulty = d
		next.FuzzPct = 0
		next.LastR = r
		next.LastH = h
		trace.Days = lastIntervalDays(next)
		return next, trace
	}

	// ── Direct mastery ───────────────────────────────────────────────────────────────────
	if grade == GradeMastered {
		next.State = FSRSStateReview
		next.Reps = prev.Reps + 1
		next.Stability = fsrs5MaxS
		next.Difficulty = fsrsClamp(d-1.5, 1, 10)
		next.DueAt = now + int64(fsrs5MaxS)*fsrsDaySeconds
		next.LastInterval = int(fsrs5MaxS)
		next.FuzzPct = 0
		next.LastReviewAt = now
		next.LastR = r
		next.LastH = h
		trace.Days = int(fsrs5MaxS)
		trace.Factors = append(trace.Factors, "直接掌握：毕业，不再推送")
		return next, trace
	}

	firstLearn := prev.Stability <= 0 || prev.LastReviewAt <= 0

	switch {
	case grade == GradeAgain:
		// Trap: a lapse always returns to tomorrow's boundary and always resets the
		// interval to one day, so the "I forgot it" signal is never diluted by a long
		// interval the card happened to carry.
		//
		// 陷阱：遗忘一律回到明日的边界并把间隔重置为一天，使「我忘了」这个信号永远不会被
		// 卡片恰好带着的长间隔稀释。
		next.State = FSRSStateRelearning
		next.Lapses = prev.Lapses + 1
		next.DayFailed = 1
		if firstLearn {
			s = fsrs5S0(GradeAgain, bankDiff)
			d = fsrs5DInit(fsrsG, bankDiff)
		} else {
			s = fsrs5Lapse(s, d, r)
			d = fsrs5UpdateD(d, fsrsG, bankDiff)
		}
		next.DueAt = nextRefresh
		next.LastInterval = 1
		next.FuzzPct = 0
		trace.Days = 1
		trace.Factors = append(trace.Factors, "遗忘：回到明日复习")

	case firstLearn && grade <= GradePartial:
		// A first "guess"/"partial" is not a multi-day memory yet, but it is also not a failure:
		// day_failed is only ever set by a lapse or by a wrong flashback, so this card does not
		// earn the same-day rescue that a card answered wrong does.
		//
		// 首答的「蒙对」「部分会」还不是多天的记忆，但也不是失误：day_failed 只由遗忘或回闪答错
		// 置位，因此这张卡拿不到「答错卡」才有的同日补救。
		next.State = FSRSStateLearning
		s = fsrs5S0(grade, bankDiff)
		d = fsrs5DInit(fsrsG, bankDiff)
		next.DueAt = nextRefresh
		next.LastInterval = 1
		next.FuzzPct = 0
		trace.Days = 1
		trace.Factors = append(trace.Factors, "首答：明日复习")

	default:
		if firstLearn {
			s = fsrs5S0(grade, bankDiff)
			d = fsrs5DInit(fsrsG, bankDiff)
			next.State = FSRSStateLearning
			trace.Factors = append(trace.Factors,
				fmt.Sprintf("首学 S0=%.1f 天", s))
		} else {
			s = fsrs5Success(s, d, r, h)
			d = fsrs5UpdateD(d, fsrsG, bankDiff)
			next.State = FSRSStateReview
		}
		next.Reps = prev.Reps + 1

		days := int(math.Round(fsrs5Interval(s, rTarget)))
		if days > fsrs5MaxDays {
			days = fsrs5MaxDays
			trace.Factors = append(trace.Factors, "间隔封顶 365 天")
		}
		if days < 1 {
			days = 1
		}
		days, fuzzPct := fsrs5FuzzDays(days, profileID, qid, next.Reps, fuzzEnabled)
		if grade == GradeGuess && planned > 0 && days > planned {
			days = planned
			trace.Factors = append(trace.Factors, "h=0.25（运气好，不延长）")
		}
		next.DueAt = nextRefresh + int64(days-1)*fsrsDaySeconds
		next.LastInterval = days
		next.FuzzPct = fuzzPct
		trace.Days = days
		trace.FuzzPct = fuzzPct
		if fuzzPct != 0 {
			trace.Factors = append(trace.Factors, fmt.Sprintf("浮动 %+.1f%%", fuzzPct*100))
		}
	}

	next.Stability = fsrs5ClampS(s)
	next.Difficulty = fsrsClamp(d, 1, 10)
	next.LastR = r
	next.LastH = h
	// A cross-day review is the one place LastReviewAt is written unconditionally: it is what
	// makes the next t a real elapsed time instead of an artefact of the flashback rule.
	//
	// 跨天复习是唯一无条件写 LastReviewAt 的地方：它使下一次的 t 是真实经过的时间，而不是回闪
	// 规则留下的假象。
	next.LastReviewAt = now
	if next.Stability >= fsrs5MaxS {
		trace.Factors = append(trace.Factors, "S 饱和")
	}
	if s > 0 {
		trace.Factors = append(trace.Factors,
			fmt.Sprintf("保持率 R=%.2f（t=%d天，S=%.1f天）", r, tEff, next.Stability))
	}
	trace.Factors = append(trace.Factors, fmt.Sprintf("难度 D=%.1f", next.Difficulty))
	return next, trace
}

// FSRSScheduleV2 grades one card and returns the next card plus its trace. It is the name the
// service and the tests were written against; the formulas live in FSRSScheduleV2Pure so that a
// replay, a forecast and a live answer cannot drift apart.
//
// FSRSScheduleV2 为一张卡片判分并返回下一张卡片及其轨迹。它是服务与测试一直使用的名字；公式
// 放在 FSRSScheduleV2Pure 里，使重判、推演与线上作答不会各自漂移。
func FSRSScheduleV2(profileID, qid string, prev FSRSCard, grade int, h float64,
	now, nextRefresh int64, rTarget float64, bankDiff int, isFlashback bool, fuzzEnabled bool) (FSRSCard, ScheduleTraceV2) {

	return FSRSScheduleV2Pure(profileID, qid, prev, grade, h, now, nextRefresh, rTarget,
		bankDiff, isFlashback, fuzzEnabled)
}

// fsrs5ClampRTarget bounds the desired retention to the range the settings panel offers. A
// value outside it is read as the default rather than clamped, because 0.0 means "unset" and
// clamping it to 0.80 would silently change a reader who never touched the setting.
//
// fsrs5ClampRTarget 把目标保持率夹到设置面板提供的区间内。区间外的值读作默认值而不是夹取，
// 因为 0.0 表示「未设置」，把它夹到 0.80 会悄悄改变从未动过设置的读者。
func fsrs5ClampRTarget(rTarget float64) float64 {
	if rTarget < 0.80 || rTarget > 0.95 {
		return 0.90
	}
	return rTarget
}

// FormatNextIntervalV2 renders a due date as the sentence the reader sees. It is aligned on
// nextRefresh so "明天复习" means the next study day, and it spells graduation out as "about ten
// years" instead of a number nobody reads.
//
// FormatNextIntervalV2 把到期日渲染成读者看到的句子。它以 nextRefresh 为基准，因此「明天复习」
// 指下一个学习日；毕业则明确写成「约 10 年」，而不是一个没人会读的数字。
func FormatNextIntervalV2(now, dueAt, nextRefresh int64) string {
	if dueAt <= 0 {
		return ""
	}
	if dueAt <= now {
		return "本轮回炉"
	}
	days := 0
	if nextRefresh > now {
		if dueAt <= nextRefresh {
			// Anything at or before the next study-day boundary is "tomorrow" to the reader,
			// however many hours away that boundary happens to be.
			//
			// 任何不晚于下一个学习日边界的到期日，对读者都是「明天」，无论那个边界还有几小时。
			return "明天复习"
		}
		days = int(math.Round(float64(dueAt-nextRefresh)/float64(fsrsDaySeconds))) + 1
	} else {
		days = int(math.Ceil(float64(dueAt-now) / float64(fsrsDaySeconds)))
	}
	if days <= 1 {
		return "明天复习"
	}
	if days >= fsrsMasteredDays {
		return "已毕业，约 10 年后复习"
	}
	if days < 30 {
		return fmt.Sprintf("%d 天后复习", days)
	}
	if days < 365 {
		months := int(math.Round(float64(days) / 30.0))
		if months < 1 {
			months = 1
		}
		return fmt.Sprintf("%d 个月后复习", months)
	}
	years := int(math.Round(float64(days) / 365.0))
	if years < 1 {
		years = 1
	}
	return fmt.Sprintf("%d 年后复习", years)
}

// ── Per-study-day extension (#7/#12) ─────────────────────────────────

// qv2CardDay is the per-study-day half of a card: the day streak, the day's difficulty drop, the
// flashback sequence the server handed out, and the study day the wrong book was cleared on.
//
// It is a separate value rather than four more fields on FSRSCard because the cards themselves are
// already persisted by qv2SaveCard, whose contract must not grow: a path that does not track the
// day counters (a forecast, a re-grade of an old card) leaves them exactly as they were instead of
// silently zeroing them.
//
// qv2CardDay 是卡片的按学习日那一半：当日连对、当日难度下降量、服务端下发的回闪序号，以及错题本被
// 清除的那个学习日。
//
// 它是独立的值而不是 FSRSCard 上再加四个字段，因为卡片本身已由 qv2SaveCard 持久化，而那个契约不该
// 变宽：不跟踪按日计数的路径（推演、对旧卡片重判）会让它们原样保留，而不是悄悄清零。
type qv2CardDay struct {
	DayStreak       int
	DayDDrop        float64
	FlashbackSeq    int
	WrongClearedYmd string
}

const (
	// qv2MaxSameDayRescues caps how many times one study day may rescue a card through the
	// short-term update. One rescue per day is what keeps "answer it wrong, then re-flash it"
	// from beating "answer it right the first time".
	//
	// qv2MaxSameDayRescues 限制一个学习日内可以通过短期更新补救同一张卡片的次数。每天一次，
	// 正是它让「先答错再回闪」赢不过「一次答对」。
	qv2MaxSameDayRescues = 1

	// qv2MaxSameDayFlashbacks caps the consolidation loop of one card in one study day (#7).
	// Six is three full chances at a three-in-a-row: enough to genuinely consolidate, few enough
	// that a forged queue cannot grind a card's difficulty down by repetition.
	//
	// qv2MaxSameDayFlashbacks 限制同一张卡片在一个学习日内的巩固循环（#7）。六次是三轮完整的三连对
	// 机会：足以真正巩固，又少到伪造的队列无法靠重复把卡片难度磨低。
	qv2MaxSameDayFlashbacks = 6

	// qv2DayStreakTarget is the "three in a row inside one study day" the consolidation loop is
	// aiming at (#7). Reaching it is a real consolidation and lets the card leave today's queue.
	//
	// qv2DayStreakTarget 是巩固循环的目标「同一学习日内连对三次」（#7）。达到它就是真正的巩固，
	// 卡片因此可以离开今日队列。
	qv2DayStreakTarget = 3

	// qv2DayDDropCap bounds how much difficulty one day may be credited with removing. The drop
	// is a display/telemetry figure, so an anomalous pair of reviews must not report a whole
	// point of "this got easier today".
	//
	// qv2DayDDropCap 限制一天可以被记为降低了多少难度。这个下降量是展示/遥测数字，因此一对异常
	// 复习不能报告「今天这张卡简单了一整点」。
	qv2DayDDropCap = 1.0
)

// qv2RolloverCardDay resets the per-day half when a card belongs to an earlier study day, and
// records the stability the day starts with — the ceiling of the same-day rescue (T-38).
//
// It reports whether a rollover happened, so the caller can log it once instead of testing the day
// key twice.
//
// qv2RolloverCardDay 在卡片属于更早的学习日时重置按日的那一半，并记下这一天开始时的
// stability——也就是同日补救的天花板（T-38）。
//
// 它报告是否真的发生了跨日，使调用方只判一次日键、只记一条日志。
func qv2RolloverCardDay(card *FSRSCard, day *qv2CardDay, dayYmd string) bool {
	if card == nil || day == nil {
		return false
	}
	if card.DayYmd == dayYmd {
		return false
	}
	card.DayReps = 0
	card.DayRecovered = 0
	card.DayFailed = 0
	card.DayYmd = dayYmd
	card.StabilityBeforeDay = card.Stability
	day.DayStreak = 0
	day.DayDDrop = 0
	day.FlashbackSeq = 0
	day.WrongClearedYmd = ""
	return true
}

// qv2ScheduleResult is what one extended schedule produced: the card, the per-day half, the trace,
// and whether the day's consolidation loop hit its cap without reaching three in a row (#7).
//
// qv2ScheduleResult 是一次扩展调度产出的东西：卡片、按日的那一半、轨迹，以及当日巩固循环是否在
// 没有连对三次的情况下触到上限（#7）。
type qv2ScheduleResult struct {
	Card                FSRSCard
	Day                 qv2CardDay
	Trace               ScheduleTraceV2
	FlashbackCapReached bool
}

// FSRSScheduleV2Day schedules one review with the per-day bookkeeping of #7/#12 and returns every
// piece the caller has to persist.
//
// The rule it adds on top of FSRSScheduleV2Pure is exactly the day streak:
//
//  1. A correct answer (grade >= Good) extends the day streak by one, a wrong one clears it.
//  2. A flashback consumes one numbered slot, so the next flashback of the same card on the same
//     day is only accepted with sequence n+1.
//  3. When six flashbacks are spent and the streak still has not reached three, the card leaves
//     today's queue gently — it falls due at the next study-day refresh — instead of being refused
//     forever, and the caller is told so it can stop offering it (#7).
//
// FSRSScheduleV2Day 在 FSRSScheduleV2Pure 之上加上的规则恰好就是当日连对：
//
//  1. 答对（评分 >= Good）当日连对 +1，答错清零。
//  2. 一次回闪消耗一个编号槽位，因此同一张卡同一天的下一次回闪只有在序号为 n+1 时才被接受。
//  3. 六次回闪用尽且连对仍未达三次时，卡片温和地离开今日队列——到期日改为下一个学习日刷新点——
//     而不是被永久拒绝，并把这件事告诉调用方，使它不再继续发这道题（#7）。
func FSRSScheduleV2Day(profileID, qid string, prev FSRSCard, day qv2CardDay, grade int,
	now, nextRefresh int64, rTarget float64, bankDiff int, isFlashback, fuzzEnabled bool) qv2ScheduleResult {

	next, trace := FSRSScheduleV2Pure(profileID, qid, prev, grade, fsrs5H(grade), now, nextRefresh,
		rTarget, bankDiff, isFlashback, fuzzEnabled)

	out := qv2ScheduleResult{Card: next, Day: day, Trace: trace}
	if grade >= GradeGood {
		out.Day.DayStreak++
	} else {
		out.Day.DayStreak = 0
	}
	// The drop is measured against the difficulty the day started with, not against the previous
	// review: two correct answers in a row must not report twice the improvement that happened
	// once.
	//
	// 下降量对着这一天开始时的难度算，而不是对着上一次复习：连续两次答对不该把只发生过一次的
	// 提升报告两遍。
	startD := prev.Difficulty
	if out.Day.DayDDrop < 0 {
		out.Day.DayDDrop = 0
	}
	if startD > 0 && next.Difficulty > 0 && startD > next.Difficulty {
		out.Day.DayDDrop = math.Min(qv2DayDDropCap, out.Day.DayDDrop+startD-next.Difficulty)
	}
	if isFlashback {
		out.Day.FlashbackSeq++
	}
	if isFlashback && next.DayReps >= qv2MaxSameDayFlashbacks && out.Day.DayStreak < qv2DayStreakTarget {
		// The consolidation loop is spent. A card that keeps being handed out and keeps not
		// sticking must go back to tomorrow rather than loop forever inside one sitting.
		//
		// 巩固循环已用尽。一张反复发出却始终没记住的卡必须回到明天，而不是在一次自习里无限循环。
		next.DueAt = nextRefresh
		next.LastInterval = 1
		out.Card = next
		out.FlashbackCapReached = true
		trace.Factors = append(trace.Factors,
			fmt.Sprintf("今日回闪已满 %d 次（连对 %d/%d），明日再巩固",
				qv2MaxSameDayFlashbacks, out.Day.DayStreak, qv2DayStreakTarget))
		out.Trace = trace
	}
	return out
}

// qv2LearnedDay applies the 「已会」 rule (#12) to an extended schedule result: the reader says they
// already know the question, so it is scheduled exactly like a FSRS "Good" answer, the day streak is
// filled to the target (the consolidation the loop was chasing has happened), and the wrong book is
// cleared for this study day.
//
// It deliberately does NOT graduate the card permanently: 「已会」 is a statement about today, not a
// promise for ten years, and the 3650-day retirement stays reserved for the explicit 「掌握」 grade
// and the clean-streak rule.
//
// qv2LearnedDay 把「已会」规则（#12）应用到一次扩展调度结果上：读者说这道题已经会了，因此它完全按
// FSRS 的 Good 排期，当日连对被填到目标值（巩固循环一直在追的那件事已经发生），并且错题本在这个
// 学习日被清除。
//
// 它刻意不让卡片永久毕业：「已会」是对今天的陈述，不是十年的许诺，3650 天的退役仍然只留给显式的
// 「掌握」评分与全对连击规则。
func qv2LearnedDay(res qv2ScheduleResult, dayYmd string) qv2ScheduleResult {
	res.Day.DayStreak = qv2DayStreakTarget
	res.Day.WrongClearedYmd = dayYmd
	res.FlashbackCapReached = false
	res.Trace.Factors = append(res.Trace.Factors, "已会：按 Good 排入复习，并清除错题本")
	return res
}

// qv2CapStabilityForDay holds a card's stability at the value it started the day with, and re-derives
// its due date from that capped stability.
//
// It exists for exactly one rule (#12): a card that failed earlier today and is now declared 「已会」
// must not end the day stronger than it began it. Without the cap, one wrong answer plus one skip
// would be worth more than answering it right the first time.
//
// qv2CapStabilityForDay 把卡片的 stability 压回这一天开始时的值，并按压过之后的 stability 重算到期日。
//
// 它只服务于一条规则（#12）：一张今天早些时候答错、现在被声明「已会」的卡片，不能在一天结束时比
// 开始时更强。没有这个上限，一次答错加一次跳过会比一次答对更值钱。
func qv2CapStabilityForDay(next *FSRSCard, capS, rTarget float64, nextRefresh int64) {
	if next == nil || capS <= 0 || next.Stability <= capS {
		return
	}
	next.Stability = fsrs5ClampS(capS)
	days := int(math.Round(fsrs5Interval(next.Stability, fsrs5ClampRTarget(rTarget))))
	days = qv2ClampInt(days, 1, fsrs5MaxDays)
	next.DueAt = nextRefresh + int64(days-1)*fsrsDaySeconds
	next.LastInterval = days
	next.Explain = append(next.Explain, fmt.Sprintf("当日曾失误：S 封顶 %.1f 天", next.Stability))
}

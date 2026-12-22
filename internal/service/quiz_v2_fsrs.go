package service

import (
	"fmt"
	"math"
)

// The v1 scheduler: the emergency rollback path.
//
// Production runs FSRS-5 in quiz_v2_fsrs5.go; this file is what `quiz-algo-version: 1` falls
// back to when a deployment has to be rescued without a code change. It is kept — not deleted —
// because a rollback that needs a rebuild is not a rollback, and because the two schedulers
// must stay readable side by side while the FSRS-5 numbers are still being tuned.
//
// The algorithm here is a simplified FSRS-4.5: it keeps the shape — a stability that grows with
// each successful recall, a difficulty that drifts with each grade, and a forgetting curve
// R = 0.9^(elapsed/stability) — but fixes the parameters to round numbers so the behaviour is
// explainable in one sentence per grade and can be asserted exactly in a test. Nothing here is
// random: the same card, grade and clock always produce the same next card.
//
// v1 调度器：紧急回滚路径。
//
// 生产环境运行的是 quiz_v2_fsrs5.go 里的 FSRS-5；本文件是 `quiz-algo-version: 1` 在不改代码的
// 前提下抢救部署时的回退目标。它被保留而不是删除，因为需要重新编译的回滚不算回滚，也因为
// FSRS-5 的数字还在调，两套调度器必须能并排读。
//
// 这里的算法是简化版 FSRS-4.5：保留形状——随每次成功回忆增长的 stability、随每次评分漂移的
// difficulty、以及遗忘曲线 R = 0.9^(elapsed/stability)——但把参数固定成整数，使每一档的行为
// 都能一句话说清、也能在测试里精确断言。这里没有任何随机：同一张卡片、同一档评分、同一个时钟，
// 永远得到同一张新卡片。

// FSRS grades. The numbers are the ones the browser sends, so they must not be renumbered.
//
// FSRS 评分档位。数字就是浏览器发送的值，不可重新编号。
const (
	FSRSRatingAgain    = 1 // 重来 / 不会 / 答错
	FSRSRatingHard     = 2 // 模糊 / 蒙对
	FSRSRatingGood     = 3 // 良好 / 答对 / 已掌握
	FSRSRatingEasy     = 4 // 太简单
	FSRSRatingMastered = 5 // 直接掌握 / 毕业不再推送
)

// FSRS card states.
//
// FSRS 卡片状态。
const (
	FSRSStateNew        = 0
	FSRSStateLearning   = 1
	FSRSStateReview     = 2
	FSRSStateRelearning = 3
)

// FSRSCard is one profile's memory state for one question. Times are unix seconds.
//
// The fields after LastReviewAt are the FSRS-5 bookkeeping columns added by the incremental
// migration: they are persisted with the card (except Explain, which is reconstructed from
// quiz_review_log) so the workbench can explain a due date without replaying history.
//
// FSRSCard 是一个档案在一道题上的记忆状态。时间均为 Unix 秒。
//
// LastReviewAt 之后的字段是增量迁移加入的 FSRS-5 记账列：它们随卡片一起落库（Explain 除外，
// 它由 quiz_review_log 重建），使工作台无需重放历史就能解释一个到期日。
type FSRSCard struct {
	State        int     `json:"state"`
	Stability    float64 `json:"stability"`
	Difficulty   float64 `json:"difficulty"`
	Reps         int     `json:"reps"`
	Lapses       int     `json:"lapses"`
	DueAt        int64   `json:"dueAt"`
	LastReviewAt int64   `json:"lastReviewAt"`

	// Grade is the last business grade (1..6). DayReps/DayRecovered/DayFailed are the
	// per-study-day counters, and DayYmd is the day they belong to: a stale day is reset by
	// SubmitAnswer rather than added to, which is what keeps "3 flashbacks a day" honest
	// across a midnight rollover.
	//
	// Grade 是最近一次业务评分（1..6）。DayReps/DayRecovered/DayFailed 是按学习日的计数，
	// DayYmd 是它们所属的那一天：SubmitAnswer 会重置过期的一天而不是累加，这正是「一天三次
	// 回闪」在跨过刷新点后仍然诚实的原因。
	Grade        int    `json:"grade"`
	DayReps      int    `json:"dayReps"`
	DayRecovered int    `json:"dayRecovered"`
	DayYmd       string `json:"dayYmd"`
	DayFailed    int    `json:"dayFailed"`

	// StabilityBeforeDay is the stability the card held when the current study day started.
	// It is the ceiling of the same-day rescue rule: a flashback answered right after a lapse
	// may reinforce the card, but never past the memory it had before the first answer of the
	// day — otherwise three minutes of re-flashing would beat answering it right the first time.
	// SubmitAnswer writes it when it rolls the day counters over, so within one day it stays put.
	//
	// StabilityBeforeDay 是当前学习日开始时的 stability，也是同日补救规则的天花板：答错之后回闪
	// 答对可以强化卡片，但绝不越过这一天首次作答之前的记忆——否则三分钟的回闪会赢过第一次就答对。
	// SubmitAnswer 在跨学习日清零计数时写入它，因此同一天内它保持不变。
	StabilityBeforeDay float64 `json:"stabilityBeforeDay"`

	// LastInterval is the interval this card was given at its last review, in days. OverdueDays
	// is how late that review was. LastInterval is the scheduler's own memory of what it
	// promised, so a deferral that moves due_at cannot rewrite it.
	//
	// LastInterval 是这张卡片上次复习得到的间隔（天）；OverdueDays 是那次复习迟了多久。
	// LastInterval 是调度器对自己承诺的记忆，因此移动 due_at 的顺延无法改写它。
	LastInterval int `json:"lastInterval"`
	OverdueDays  int `json:"overdueDays"`

	// FuzzPct, LastR and LastH are the jitter applied, the retrievability predicted at review
	// time and the hazard multiplier used. They exist for the explain panel only.
	//
	// FuzzPct、LastR 与 LastH 分别是施加的抖动、复习时预测的可提取度与所用的风险乘数。
	// 它们只为可解释面板而存在。
	FuzzPct float64 `json:"fuzzPct"`
	LastR   float64 `json:"lastR"`
	LastH   float64 `json:"lastH"`

	// AlgoVer is the scheduler that produced this card (2 = FSRS-5, 1 = the v1 rollback).
	//
	// AlgoVer 是产出这张卡片的调度器（2 = FSRS-5，1 = v1 回滚）。
	AlgoVer int `json:"algoVer"`

	// GraduatedReason mirrors the question state's reason so a card list can explain why a card
	// stopped being scheduled without loading the state row.
	//
	// GraduatedReason 与题目状态的同名字段一致，使卡片列表无需加载状态行就能解释一张卡片为何
	// 不再被调度。
	GraduatedReason string `json:"graduatedReason,omitempty"`

	// Explain holds the human-readable scheduling factors of the last review, newest first. It
	// is reconstructed from quiz_review_log and never written to quiz_srs_cards.
	//
	// Explain 保存最近一次复习的可读调度因子（新的在前）。它由 quiz_review_log 重建，
	// 从不写入 quiz_srs_cards。
	Explain []string `json:"explain,omitempty"`
}

const (
	// fsrsRelearnSeconds is the ten-minute requeue of an "Again" grade in the v1 scheduler.
	// Ten minutes is short enough to still be in the same sitting and long enough that the
	// answer is not simply echoed back from short-term memory.
	//
	// It is a v1 constant only: FSRS-5 (the production path) never requeues inside a sitting —
	// a lapse lands on nextRefresh and the same-sitting reinforcement is the flashback queue.
	//
	// fsrsRelearnSeconds 是 v1 调度器里「重来」档的十分钟回炉间隔。十分钟足够短，还在同一次
	// 自习里；又足够长，使答案不是刚从短期记忆里回声出来的。
	//
	// 它只是 v1 的常量：FSRS-5（生产路径）从不在一次自习内重排——遗忘落到 nextRefresh，
	// 而当轮强化由回闪队列负责。
	fsrsRelearnSeconds int64 = 600

	fsrsDaySeconds int64 = 86400

	fsrsMinIntervalDays = 1
	fsrsMaxIntervalDays = 365

	fsrsMasteredDays      = 3650
	fsrsMasteredLabelDays = 365 * 5

	fsrsMinStability = 0.1
)

// fsrsClamp bounds v to [lo, hi].
//
// fsrsClamp 把 v 夹到 [lo, hi]。
func fsrsClamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// fsrsInitialStability is the first-learned stability, in days, per grade. "Again" is
// expressed in days rather than seconds so the retention formula stays in one unit; 0.01 day
// is the ten-minute requeue.
//
// fsrsInitialStability 是首次学习后按评分给出的 stability（天）。「重来」也用天表示，
// 使保持率公式只有一种单位；0.01 天正是十分钟的回炉间隔。
func fsrsInitialStability(rating int) float64 {
	switch rating {
	case FSRSRatingAgain:
		return 0.01
	case FSRSRatingHard:
		return 0.5
	case FSRSRatingEasy:
		return 4.0
	default:
		return 1.0
	}
}

// fsrsInitialDifficulty is the first-learned difficulty per grade, clamped to [1, 10].
//
// fsrsInitialDifficulty 是首次学习后按评分给出的 difficulty，夹在 [1, 10]。
func fsrsInitialDifficulty(rating int) float64 {
	var d float64
	switch rating {
	case FSRSRatingAgain:
		d = 7.2
	case FSRSRatingHard:
		d = 6.0
	case FSRSRatingEasy:
		d = 3.2
	default:
		d = 5.0
	}
	return fsrsClamp(d, 1.0, 10.0)
}

// fsrsInitialIntervalDays is the first interval per grade. Again is handled separately because
// it is measured in minutes.
//
// fsrsInitialIntervalDays 是首次学习后按评分给出的间隔（天）。「重来」单独处理，因为它以分钟计。
func fsrsInitialIntervalDays(rating int) int {
	switch rating {
	case FSRSRatingHard:
		return 1
	case FSRSRatingEasy:
		return 4
	default:
		return 1
	}
}

// FSRSSchedule returns the card after grading it. A card that was never reviewed (zero
// stability or zero LastReviewAt) takes the initial values; every later grade applies the
// update rules.
//
// FSRSSchedule 返回评分后的卡片。从未复习过的卡片（stability 或 LastReviewAt 为零）走初始值；
// 之后的每一次评分都走更新规则。
func FSRSSchedule(prev FSRSCard, rating int, now int64) FSRSCard {
	if rating < FSRSRatingAgain || rating > FSRSRatingMastered {
		rating = FSRSRatingGood
	}
	if now <= 0 {
		now = 1
	}

	next := prev
	next.LastReviewAt = now

	// Direct mastery / graduation: retire the card for 10 years so it never clogs future reviews.
	//
	// 直接掌握 / 毕业：卡片稳定度拉到 10 年，不再进入日常复习队列。
	if rating == FSRSRatingMastered {
		d0 := fsrsClamp(prev.Difficulty, 1.0, 10.0)
		reps := prev.Reps + 1
		if reps < 1 {
			reps = 1
		}
		next.State = FSRSStateReview
		next.Reps = reps
		next.Difficulty = fsrsClamp(d0-1.5, 1.0, 10.0)
		next.Stability = float64(fsrsMasteredDays)
		next.DueAt = now + int64(fsrsMasteredDays)*fsrsDaySeconds
		return next
	}

	// First learn: no history to build on.
	//
	// 首次学习：没有可继承的历史。
	if prev.Stability <= 0 || prev.LastReviewAt <= 0 {
		next.Stability = fsrsInitialStability(rating)
		next.Difficulty = fsrsInitialDifficulty(rating)
		if rating == FSRSRatingAgain {
			next.State = FSRSStateRelearning
			next.Lapses = prev.Lapses + 1
			next.Reps = prev.Reps
			next.DueAt = now + fsrsRelearnSeconds
			return next
		}
		next.State = FSRSStateLearning
		next.Reps = prev.Reps + 1
		next.DueAt = now + int64(fsrsInitialIntervalDays(rating))*fsrsDaySeconds
		return next
	}

	// Elapsed days since the last review, floored at zero: a clock that jumped backwards must
	// not make retention exceed 1 and inflate the next interval.
	//
	// 距上次复习经过的天数，下限为零：时钟回拨不该让保持率超过 1 并撑大下一次间隔。
	elapsed := float64(now-prev.LastReviewAt) / float64(fsrsDaySeconds)
	if elapsed < 0 {
		elapsed = 0
	}
	stability := math.Max(prev.Stability, fsrsMinStability)
	retention := math.Exp(math.Log(0.9) * elapsed / stability)
	retention = fsrsClamp(retention, 0.0, 1.0)

	// The stability formulas read the difficulty the card had *before* this grade, which is
	// what the FSRS update equations do: the grade moves difficulty, and the memory gain is
	// measured against the state the card was actually in.
	//
	// stability 公式读的是本次评分之前卡片已有的 difficulty——这正是 FSRS 更新方程的做法：
	// 评分改变 difficulty，而记忆增益是相对卡片当时真正所处的状态来度量的。
	d0 := fsrsClamp(prev.Difficulty, 1.0, 10.0)

	switch rating {
	case FSRSRatingAgain:
		next.Lapses = prev.Lapses + 1
		next.Reps = prev.Reps
		next.State = FSRSStateRelearning
		next.Difficulty = fsrsClamp(d0+1.2, 1.0, 10.0)
		next.Stability = math.Max(0.2, prev.Stability*0.25)
		next.DueAt = now + fsrsRelearnSeconds

	case FSRSRatingHard:
		next.Reps = prev.Reps + 1
		next.State = FSRSStateReview
		next.Difficulty = fsrsClamp(d0+0.4, 1.0, 10.0)
		next.Stability = math.Max(1.0, prev.Stability*(1.15+(1-retention)*0.2))
		days := int(math.Round(next.Stability))
		if days < fsrsMinIntervalDays {
			days = fsrsMinIntervalDays
		}
		next.DueAt = now + int64(days)*fsrsDaySeconds

	case FSRSRatingEasy:
		next.Reps = prev.Reps + 1
		next.State = FSRSStateReview
		next.Difficulty = fsrsClamp(d0-0.8, 1.0, 10.0)
		next.Stability = math.Max(4.0, prev.Stability*(2.6+(10-d0)*0.15))
		days := int(math.Round(next.Stability))
		if days < 2 {
			days = 2
		}
		if days > fsrsMaxIntervalDays {
			days = fsrsMaxIntervalDays
		}
		next.DueAt = now + int64(days)*fsrsDaySeconds

	default: // FSRSRatingGood
		next.Reps = prev.Reps + 1
		next.State = FSRSStateReview
		next.Difficulty = fsrsClamp(d0-0.15, 1.0, 10.0)
		next.Stability = math.Max(1.0, prev.Stability*(1.85+(10-d0)*0.12)*(0.9+(1-retention)*0.4))
		days := int(math.Round(next.Stability))
		if days < fsrsMinIntervalDays {
			days = fsrsMinIntervalDays
		}
		if days > fsrsMaxIntervalDays {
			days = fsrsMaxIntervalDays
		}
		next.DueAt = now + int64(days)*fsrsDaySeconds
	}

	return next
}

// FSRSScheduleForStudyDay schedules a card onto the profile's study-day boundaries: Again and
// Hard always land on nextRefresh (same-sitting flashback is handled by the UI instead of a
// 10-minute FSRS requeue), and Good/Easy shorten intervals for low-accuracy questions (Low-First).
//
// FSRSScheduleForStudyDay 按账号的学习日边界调度卡片：Again 与 Hard 统一落到下一个学习日刷新点
// nextRefresh（当轮回闪由前端单独处理，不再用 10 分钟重排进复习队列），Good/Easy 对历史正确率偏低的
// 题目按 Low-First 规则缩短间隔。
func FSRSScheduleForStudyDay(prev FSRSCard, rating int, now int64, nextRefresh int64, histAccuracy float64, attempts int) FSRSCard {
	if rating < FSRSRatingAgain || rating > FSRSRatingMastered {
		rating = FSRSRatingGood
	}
	if now <= 0 {
		now = 1
	}
	if nextRefresh <= now {
		nextRefresh = now + fsrsDaySeconds
	}

	next := prev
	next.LastReviewAt = now

	if rating == FSRSRatingMastered {
		d0 := fsrsClamp(prev.Difficulty, 1.0, 10.0)
		reps := prev.Reps + 1
		if reps < 1 {
			reps = 1
		}
		next.State = FSRSStateReview
		next.Reps = reps
		next.Difficulty = fsrsClamp(d0-1.5, 1.0, 10.0)
		next.Stability = float64(fsrsMasteredDays)
		next.DueAt = now + int64(fsrsMasteredDays)*fsrsDaySeconds
		return next
	}

	firstLearn := prev.Stability <= 0 || prev.LastReviewAt <= 0
	var retention float64
	if !firstLearn {
		elapsed := float64(now-prev.LastReviewAt) / float64(fsrsDaySeconds)
		if elapsed < 0 {
			elapsed = 0
		}
		stability := math.Max(prev.Stability, fsrsMinStability)
		retention = fsrsClamp(math.Exp(math.Log(0.9)*elapsed/stability), 0.0, 1.0)
	}
	d0 := fsrsClamp(prev.Difficulty, 1.0, 10.0)

	if rating == FSRSRatingAgain {
		next.Lapses = prev.Lapses + 1
		next.Reps = prev.Reps
		next.State = FSRSStateRelearning
		if firstLearn {
			next.Difficulty = fsrsInitialDifficulty(FSRSRatingAgain)
			next.Stability = math.Max(0.2, prev.Stability*0.25)
		} else {
			next.Difficulty = fsrsClamp(d0+1.2, 1.0, 10.0)
			next.Stability = math.Max(0.2, prev.Stability*0.25)
		}
		next.DueAt = nextRefresh
		return next
	}

	if rating == FSRSRatingHard {
		next.Reps = prev.Reps + 1
		if firstLearn {
			next.State = FSRSStateLearning
			next.Stability = fsrsInitialStability(FSRSRatingHard)
			next.Difficulty = fsrsInitialDifficulty(FSRSRatingHard)
		} else {
			next.State = FSRSStateReview
			next.Difficulty = fsrsClamp(d0+0.4, 1.0, 10.0)
			next.Stability = math.Max(1.0, prev.Stability*(1.15+(1-retention)*0.2))
		}
		next.DueAt = nextRefresh
		return next
	}

	// FSRSRatingGood or FSRSRatingEasy
	next.Reps = prev.Reps + 1
	var days int
	if firstLearn {
		next.State = FSRSStateLearning
		next.Stability = fsrsInitialStability(rating)
		next.Difficulty = fsrsInitialDifficulty(rating)
		days = fsrsInitialIntervalDays(rating)
	} else {
		next.State = FSRSStateReview
		if rating == FSRSRatingEasy {
			next.Difficulty = fsrsClamp(d0-0.8, 1.0, 10.0)
			next.Stability = math.Max(4.0, prev.Stability*(2.6+(10-d0)*0.15))
			days = int(math.Round(next.Stability))
			if days < 2 {
				days = 2
			}
		} else {
			next.Difficulty = fsrsClamp(d0-0.15, 1.0, 10.0)
			next.Stability = math.Max(1.0, prev.Stability*(1.85+(10-d0)*0.12)*(0.9+(1-retention)*0.4))
			days = int(math.Round(next.Stability))
			if days < fsrsMinIntervalDays {
				days = fsrsMinIntervalDays
			}
		}
		if days > fsrsMaxIntervalDays {
			days = fsrsMaxIntervalDays
		}
	}

	if attempts >= 2 {
		if histAccuracy < 0.6 {
			days = int(math.Round(float64(days) * 0.6))
		} else if histAccuracy < 0.8 {
			days = int(math.Round(float64(days) * 0.8))
		}
		if days < 1 {
			days = 1
		}
	}
	next.DueAt = nextRefresh + int64(days-1)*fsrsDaySeconds
	return next
}

// FormatNextInterval renders the gap between now and dueAt as the sentence a reader sees.
//
// FormatNextInterval 把 now 与 dueAt 之间的间隔渲染成读者看到的那句话。
func FormatNextInterval(now, dueAt int64) string {
	if dueAt <= 0 {
		return ""
	}
	delta := dueAt - now
	if delta <= 0 {
		return "本轮回炉"
	}
	if delta <= 36*3600 {
		return "明天复习"
	}
	days := int(math.Ceil(float64(delta) / float64(fsrsDaySeconds)))
	if days >= fsrsMasteredLabelDays {
		return "已掌握，不再推送"
	}
	if days <= 1 {
		return "明天复习"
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

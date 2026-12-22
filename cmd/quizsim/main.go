// Package main 是刷题记忆算法规范 v2.1 的 M12 离线校准工具 cmd/quizsim。
//
// 三个子命令共用同一个调度纯函数 service.FSRSScheduleV2Pure，模拟器里不再实现第二份公式：
//   - sim：合成题库与 9 类合成用户，回放 60 天并导出 CSV；
//   - ece：三桶聚类 Bootstrap 校准度监控（T-47）；
//   - pareto：每日时间预算约束下的参数选点（T-48）。
//
// 所有参数集与复习日志都带 service.FSRS5AlgoSemver，确保调参前后可按 semver 回溯对比（T-49）。
package main

import (
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"math/rand"
	"os"
	"sort"
	"strconv"

	"github.com/haierkeys/fast-note-sync-service/internal/service"
)

const (
	// daySeconds 是一天的秒数，与 service 内部的学习日边界同量纲。
	daySeconds = int64(24 * 60 * 60)
	// simBaseUnix 是回放的第一天起点，固定值保证同一 seed 的结果可复现。
	simBaseUnix = int64(1_700_000_000)

	defaultDays        = 60
	defaultQuestions   = 2000
	defaultDailyCap    = 40
	defaultSeed        = int64(20261213)
	defaultRTarget     = 0.90
	defaultBootstrap   = 1000
	defaultTimeBudget  = 45 * 60.0 // 每日 45 分钟
	retentionWindowDay = 7         // 期末保持率取最后 7 天的复习样本
	graduatedHorizon   = 365       // 一年内不再推送即视为毕业

	// minBucketSamples / minBucketProfiles 是「桶内样本达标」的门槛：样本太少时
	// Bootstrap 置信区间没有意义，宁可不判定也不误报。
	minBucketSamples  = 30
	minBucketProfiles = 2
	// eceAlpha 是双侧显著性水平，对应 95% 置信区间。
	eceAlpha = 0.05

	// 作答模型常量（规范 §4.6.2）：真实记忆率 0.85 对模型目标 0.90，刻意留 5pp 校准差。
	trueRecallRate  = 0.85
	modelTargetRate = 0.90
	guessCorrectP   = 0.25
	guessMarkP      = 0.10
	partialMarkP    = 0.25 // 0.10 蒙对 + 0.15 部分会
)

// ── 合成题库 ─────────────────────────────────────────────────────────────────

// QuestionKind 是题型，决定单题作答耗时（时间预算的计量单位）。
type QuestionKind int

const (
	KindSingle QuestionKind = iota // 单选
	KindMulti                      // 多选
	KindJudge                      // 判断
	KindSubjective                 // 主观
)

// String 返回题型的中文名，用于日志与 CSV 之外的报告。
func (k QuestionKind) String() string {
	switch k {
	case KindSingle:
		return "单选"
	case KindMulti:
		return "多选"
	case KindJudge:
		return "判断"
	case KindSubjective:
		return "主观"
	}
	return "未知"
}

// seconds 是单题作答耗时（秒），只用于每日时间预算的估算。
func (k QuestionKind) seconds() float64 {
	switch k {
	case KindSingle:
		return 20
	case KindMulti:
		return 35
	case KindJudge:
		return 12
	case KindSubjective:
		return 60
	}
	return 20
}

// kindWeights 是题型分布：单选 70% / 多选 15% / 判断 10% / 主观 5%。
var kindWeights = []struct {
	kind   QuestionKind
	weight float64
}{
	{KindSingle, 0.70},
	{KindMulti, 0.15},
	{KindJudge, 0.10},
	{KindSubjective, 0.05},
}

// simSubjects 是 5 个合成学科，每科 10 章。
var simSubjects = [5]string{"内科", "外科", "药理", "病理", "解剖"}

// Question 是一道合成题目。
type Question struct {
	QID        string
	Subject    string
	Chapter    int
	Kind       QuestionKind
	Difficulty int // 1..5，同时作为 FSRS-5 的 bankDiff 入参
}

// SynthesizeQuestions 合成 count 道题：5 学科 × 10 章、题型按 kindWeights 分布、
// difficulty 1..5 近似正态（均值 3，标准差 1）。
func SynthesizeQuestions(seed int64, count int) []Question {
	if count <= 0 {
		count = defaultQuestions
	}
	rng := rand.New(rand.NewSource(seed))
	qs := make([]Question, 0, count)
	for i := 0; i < count; i++ {
		qs = append(qs, Question{
			QID:        fmt.Sprintf("q%05d", i),
			Subject:    simSubjects[i%len(simSubjects)],
			Chapter:    (i / len(simSubjects)) % 10,
			Kind:       pickKind(rng),
			Difficulty: clampInt(int(math.Round(3+rng.NormFloat64())), 1, 5),
		})
	}
	return qs
}

// pickKind 按 kindWeights 抽一个题型。
func pickKind(rng *rand.Rand) QuestionKind {
	x := rng.Float64()
	acc := 0.0
	for _, kw := range kindWeights {
		acc += kw.weight
		if x < acc {
			return kw.kind
		}
	}
	return KindSingle
}

// ── 合成用户 ─────────────────────────────────────────────────────────────────

// Cadence 是复习行为：每日、每 3 天、中断 7 天。
type Cadence int

const (
	CadenceDaily Cadence = iota
	CadenceEvery3
	CadenceBreak7
	// break7Start/break7End 是「中断 7 天」用户停学的日期区间（含两端）。
	break7Start = 31
	break7End   = 37
)

// String 返回行为的中文名。
func (c Cadence) String() string {
	switch c {
	case CadenceDaily:
		return "每日"
	case CadenceEvery3:
		return "每3天"
	case CadenceBreak7:
		return "中断7天"
	}
	return "未知"
}

// code 是行为在 CSV/JSON 里的 ASCII 标识，避免离线分析时受控制台编码影响。
func (c Cadence) code() string {
	switch c {
	case CadenceDaily:
		return "daily"
	case CadenceEvery3:
		return "every3"
	case CadenceBreak7:
		return "break7"
	}
	return "unknown"
}

// studiesOn 判断第 day 天（从 1 开始）是否学习。
func (c Cadence) studiesOn(day int) bool {
	switch c {
	case CadenceEvery3:
		return day%3 == 0
	case CadenceBreak7:
		return day < break7Start || day > break7End
	}
	return true
}

// UserProfile 是一个合成用户：记忆强度 θ 乘在真实回忆概率上。
type UserProfile struct {
	ID      string
	Theta   float64
	Cadence Cadence
}

// SynthesizeUsers 合成 3 种记忆强度 × 3 种行为 = 9 个用户。
func SynthesizeUsers() []UserProfile {
	thetas := []float64{0.85, 1.0, 1.15}
	cadences := []Cadence{CadenceDaily, CadenceEvery3, CadenceBreak7}
	users := make([]UserProfile, 0, len(thetas)*len(cadences))
	for _, theta := range thetas {
		for _, c := range cadences {
			users = append(users, UserProfile{
				ID:      fmt.Sprintf("u-t%03d-%s", int(math.Round(theta*100)), c.code()),
				Theta:   theta,
				Cadence: c,
			})
		}
	}
	return users
}

// ── 回放 ─────────────────────────────────────────────────────────────────────

// ReviewSample 是一条跨天复习样本，ECE 的输入单元。
type ReviewSample struct {
	Day       int
	ProfileID string
	Predicted float64 // 复习时刻模型预测的保持率 R
	Correct   bool
	Grade     int
}

// DayMetric 是 CSV 的一行：某用户某天的日指标。
type DayMetric struct {
	Day         int
	Algo        string
	User        string
	Reviews     int
	Due         int
	Overdue     int
	Accuracy    float64
	Graduated   int
	AvgInterval float64
	// DailyTime 是该用户当天的作答耗时（秒），只供 Pareto 预算约束使用，不进 CSV。
	DailyTime float64
}

// SimConfig 是一次回放的配置。零值字段由 withDefaults 补齐。
type SimConfig struct {
	Seed          int64
	Days          int
	QuestionCount int
	DailyCap      int
	RTarget       float64
	Fuzz          bool
}

// withDefaults 把非正字段补成默认值，使测试可以只写关心的字段。
func (c SimConfig) withDefaults() SimConfig {
	if c.Seed == 0 {
		c.Seed = defaultSeed
	}
	if c.Days <= 0 {
		c.Days = defaultDays
	}
	if c.QuestionCount <= 0 {
		c.QuestionCount = defaultQuestions
	}
	if c.DailyCap <= 0 {
		c.DailyCap = defaultDailyCap
	}
	if c.RTarget <= 0 || c.RTarget >= 1 {
		c.RTarget = defaultRTarget
	}
	return c
}

// SimResult 是一次回放的全部产出。
type SimResult struct {
	AlgoSemver   string
	Config       SimConfig
	Questions    int
	Users        int
	Rows         []DayMetric
	Samples      []ReviewSample
	P85DailyTime float64
	EndRetention float64
}

// RunSimulation 用 service.FSRSScheduleV2Pure 回放 Days 天，返回日指标与复习样本。
func RunSimulation(cfg SimConfig) SimResult {
	cfg = cfg.withDefaults()
	questions := SynthesizeQuestions(cfg.Seed, cfg.QuestionCount)
	users := SynthesizeUsers()

	res := SimResult{
		AlgoSemver: service.FSRS5AlgoSemver,
		Config:     cfg,
		Questions:  len(questions),
		Users:      len(users),
	}
	for _, user := range users {
		rows, samples := simulateUser(cfg, user, questions)
		res.Rows = append(res.Rows, rows...)
		res.Samples = append(res.Samples, samples...)
	}
	res.P85DailyTime = percentileOfActiveDays(res.Rows)
	res.EndRetention = meanRetentionOfLastWindow(res.Samples, cfg.Days)
	return res
}

// simulateUser 回放一个用户：每天取到期队列（逾期优先），不足则补新题，直到每日上限。
func simulateUser(cfg SimConfig, user UserProfile, questions []Question) ([]DayMetric, []ReviewSample) {
	rng := rand.New(rand.NewSource(cfg.Seed ^ hashString(user.ID)))
	cards := make([]service.FSRSCard, len(questions))
	seen := make([]bool, len(questions))
	rows := make([]DayMetric, 0, cfg.Days)
	samples := make([]ReviewSample, 0, cfg.Days*cfg.DailyCap)

	for day := 1; day <= cfg.Days; day++ {
		dayStart := simBaseUnix + int64(day-1)*daySeconds
		nextRefresh := dayStart + daySeconds

		stats := summarizeCards(cards, seen, dayStart)
		row := DayMetric{
			Day:         day,
			Algo:        service.FSRS5AlgoSemver,
			User:        user.ID,
			Due:         stats.Due,
			Overdue:     stats.Overdue,
			Graduated:   stats.Graduated,
			AvgInterval: stats.AvgInterval,
		}
		if !user.Cadence.studiesOn(day) {
			rows = append(rows, row)
			continue
		}

		queue := buildQueue(cards, seen, dayStart, cfg.DailyCap)
		correctCount := 0
		for _, idx := range queue {
			q := questions[idx]
			prev := cards[idx]

			// 预测保持率来自纯函数的 trace，模拟器不再实现第二份 FSRS-5 曲线。
			predicted := predictedRetention(user.ID, q.QID, prev, dayStart, nextRefresh, cfg, q.Difficulty)
			grade, correct := drawAnswer(rng, predicted, user.Theta)

			next, trace := service.FSRSScheduleV2Pure(user.ID, q.QID, prev, grade, 0,
				dayStart, nextRefresh, cfg.RTarget, q.Difficulty, false, cfg.Fuzz)
			cards[idx] = next
			row.Reviews++
			row.DailyTime += q.Kind.seconds()
			if correct {
				correctCount++
			}
			// 只收跨天复习样本：首学卡片的 R 恒为 0，混进 ECE 会把桶拉偏。
			if prev.LastReviewAt > 0 {
				samples = append(samples, ReviewSample{
					Day:       day,
					ProfileID: user.ID,
					Predicted: trace.Retention,
					Correct:   correct,
					Grade:     grade,
				})
			}
		}
		if row.Reviews > 0 {
			row.Accuracy = float64(correctCount) / float64(row.Reviews)
		}
		rows = append(rows, row)
	}
	return rows, samples
}

// predictedRetention 读取纯函数在同一时刻给出的预测保持率（trace.Retention）。
// 该值与 grade 无关，因此用 GradeGood 探针一次即可，不产生任何副作用。
func predictedRetention(profileID, qid string, prev service.FSRSCard, now, nextRefresh int64,
	cfg SimConfig, bankDiff int) float64 {
	_, trace := service.FSRSScheduleV2Pure(profileID, qid, prev, service.GradeGood, 0,
		now, nextRefresh, cfg.RTarget, bankDiff, false, cfg.Fuzz)
	return trace.Retention
}

// drawAnswer 按规范 §4.6.2 的作答模型抽一次判分：先算真实回忆概率，再叠加四选一的蒙对概率，
// 答对中 10% 记为蒙对、15% 记为部分会。
func drawAnswer(rng *rand.Rand, predicted, theta float64) (int, bool) {
	pRecall := clampFloat(trueRecallRate*(predicted/modelTargetRate)*theta, 0, 1)
	pCorrect := pRecall + (1-pRecall)*guessCorrectP
	if rng.Float64() >= pCorrect {
		return service.GradeAgain, false
	}
	switch u := rng.Float64(); {
	case u < guessMarkP:
		return service.GradeGuess, true
	case u < partialMarkP:
		return service.GradePartial, true
	}
	return service.GradeGood, true
}

// buildQueue 组装当天队列：先按到期时间升序取已到期的卡片，再用新题补到每日上限。
// 入队即标记 seen，避免同一天把同一道新题重复入队。
func buildQueue(cards []service.FSRSCard, seen []bool, dayStart int64, cap int) []int {
	dueIdx := make([]int, 0, len(cards))
	for i := range cards {
		if seen[i] && cards[i].DueAt <= dayStart {
			dueIdx = append(dueIdx, i)
		}
	}
	sort.SliceStable(dueIdx, func(a, b int) bool {
		return cards[dueIdx[a]].DueAt < cards[dueIdx[b]].DueAt
	})
	if len(dueIdx) > cap {
		dueIdx = dueIdx[:cap]
	}
	queue := dueIdx
	for i := 0; i < len(cards) && len(queue) < cap; i++ {
		if !seen[i] {
			seen[i] = true
			queue = append(queue, i)
		}
	}
	return queue
}

// cardStats 是某一天开始时卡片集合的汇总指标。
type cardStats struct {
	Due         int
	Overdue     int
	Graduated   int
	AvgInterval float64
}

// summarizeCards 统计当日到期、逾期、毕业数量与平均间隔。逾期是到期的子集：
// 到期按「当天内到期」计，逾期按「当天开始前就该复习」计。
func summarizeCards(cards []service.FSRSCard, seen []bool, dayStart int64) cardStats {
	var st cardStats
	var sum float64
	var n int
	for i := range cards {
		if !seen[i] {
			continue
		}
		c := cards[i]
		if c.DueAt < dayStart+daySeconds {
			st.Due++
		}
		if c.DueAt < dayStart {
			st.Overdue++
		}
		if c.DueAt > dayStart+graduatedHorizon*daySeconds {
			st.Graduated++
		}
		if c.LastInterval > 0 {
			sum += float64(c.LastInterval)
			n++
		}
	}
	if n > 0 {
		st.AvgInterval = sum / float64(n)
	}
	return st
}

// percentileOfActiveDays 取有复习的日子的每日耗时分布的 P85，作为「每日时间预算」的实测值。
func percentileOfActiveDays(rows []DayMetric) float64 {
	times := make([]float64, 0, len(rows))
	for _, r := range rows {
		if r.Reviews > 0 {
			times = append(times, r.DailyTime)
		}
	}
	if len(times) == 0 {
		return 0
	}
	sort.Float64s(times)
	return percentile(times, 0.85)
}

// meanRetentionOfLastWindow 是期末期望保持率 R̄_end：最后 retentionWindowDay 天复习样本的
// 平均预测保持率。取模型自报值，避免在模拟器里另写一份保持率公式。
func meanRetentionOfLastWindow(samples []ReviewSample, days int) float64 {
	if len(samples) == 0 {
		return 0
	}
	from := days - retentionWindowDay + 1
	var sum float64
	var n int
	for _, s := range samples {
		if s.Day >= from {
			sum += s.Predicted
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

// WriteCSV 按 day,algo,user,reviews,due,overdue,accuracy,graduated,avg_interval 输出日指标。
func WriteCSV(w io.Writer, rows []DayMetric) error {
	cw := csv.NewWriter(w)
	header := []string{"day", "algo", "user", "reviews", "due", "overdue", "accuracy", "graduated", "avg_interval"}
	if err := cw.Write(header); err != nil {
		return err
	}
	for _, r := range rows {
		rec := []string{
			strconv.Itoa(r.Day),
			r.Algo,
			r.User,
			strconv.Itoa(r.Reviews),
			strconv.Itoa(r.Due),
			strconv.Itoa(r.Overdue),
			strconv.FormatFloat(r.Accuracy, 'f', 4, 64),
			strconv.Itoa(r.Graduated),
			strconv.FormatFloat(r.AvgInterval, 'f', 2, 64),
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// ── 三桶 Bootstrap ECE（T-47）───────────────────────────────────────────────

// bucketSpec 是一个宽桶的定义；hiInclusive 只对最高桶为真，使 R=1.00 有归属。
type bucketSpec struct {
	Label       string
	Lo, Hi      float64
	HiInclusive bool
}

// eceBuckets 是规范固定的三个宽桶。
var eceBuckets = [3]bucketSpec{
	{Label: "[0.00,0.80)", Lo: 0, Hi: 0.80},
	{Label: "[0.80,0.90)", Lo: 0.80, Hi: 0.90},
	{Label: "[0.90,1.00]", Lo: 0.90, Hi: 1.00, HiInclusive: true},
}

// bucketIndex 返回 R 所属桶号，越界返回 -1。
func bucketIndex(r float64) int {
	for i, b := range eceBuckets {
		if r < b.Lo {
			continue
		}
		if b.HiInclusive {
			if r <= b.Hi {
				return i
			}
			continue
		}
		if r < b.Hi {
			return i
		}
	}
	return -1
}

// ECEBucket 是一个桶的校准结论。
type ECEBucket struct {
	Label          string
	Samples        int
	Profiles       int
	MeanPredicted  float64
	ActualAccuracy float64
	CILow          float64
	CIHigh         float64
	Adequate       bool
	Alert          bool
}

// ECEReport 是一次三桶 ECE 的完整结论。
type ECEReport struct {
	AlgoSemver string
	Iterations int
	Samples    int
	Dropped    int
	Buckets    []ECEBucket
	Alerts     int
}

// HasAlert 表示至少有一个达标桶触发参数校准告警。
func (r ECEReport) HasAlert() bool { return r.Alerts > 0 }

// EvaluateThreeBucketECE 对跨天复习样本做三桶聚类 Bootstrap 校准度监控：
// 剔除蒙对（grade == GradeGuess），按预测保持率 R 分三桶，以 profile_id 为聚类单元重采样
// iterations 次求实际答对率的 95% 置信区间；仅当 mean(R) ∉ [CI_low, CI_high] 时告警。
// 同一 seed 的结果完全确定，便于离线复现与回归。
func EvaluateThreeBucketECE(samples []ReviewSample, iterations int, seed int64) ECEReport {
	if iterations <= 0 {
		iterations = defaultBootstrap
	}
	report := ECEReport{AlgoSemver: service.FSRS5AlgoSemver, Iterations: iterations}

	perBucket := make([][]ReviewSample, len(eceBuckets))
	for _, s := range samples {
		if s.Grade == service.GradeGuess {
			report.Dropped++
			continue
		}
		if i := bucketIndex(s.Predicted); i >= 0 {
			perBucket[i] = append(perBucket[i], s)
			report.Samples++
		}
	}

	report.Buckets = make([]ECEBucket, 0, len(eceBuckets))
	for i, spec := range eceBuckets {
		report.Buckets = append(report.Buckets, evaluateBucket(i, spec, perBucket[i], iterations, seed))
	}
	for _, b := range report.Buckets {
		if b.Alert {
			report.Alerts++
		}
	}
	return report
}

// evaluateBucket 计算单桶的预测均值、实际答对率与聚类 Bootstrap 置信区间。
func evaluateBucket(idx int, spec bucketSpec, samples []ReviewSample, iterations int, seed int64) ECEBucket {
	b := ECEBucket{Label: spec.Label, Samples: len(samples)}
	if len(samples) == 0 {
		return b
	}

	byProfile := make(map[string][]ReviewSample, 8)
	var predictedSum float64
	var correct int
	for _, s := range samples {
		byProfile[s.ProfileID] = append(byProfile[s.ProfileID], s)
		predictedSum += s.Predicted
		if s.Correct {
			correct++
		}
	}
	b.Profiles = len(byProfile)
	b.MeanPredicted = predictedSum / float64(len(samples))
	b.ActualAccuracy = float64(correct) / float64(len(samples))
	if len(samples) < minBucketSamples || b.Profiles < minBucketProfiles {
		return b
	}

	profiles := make([]string, 0, len(byProfile))
	for p := range byProfile {
		profiles = append(profiles, p)
	}
	sort.Strings(profiles) // 固定顺序，使同一 seed 的重采样完全确定
	rng := rand.New(rand.NewSource(seed + int64(idx)*7919))
	b.CILow, b.CIHigh = bootstrapAccuracyCI(byProfile, profiles, iterations, rng)
	b.Adequate = true
	b.Alert = b.MeanPredicted < b.CILow || b.MeanPredicted > b.CIHigh
	return b
}

// bootstrapAccuracyCI 以 profile_id 为聚类单元有放回重采样，返回实际答对率的 95% 置信区间。
func bootstrapAccuracyCI(byProfile map[string][]ReviewSample, profiles []string, iterations int, rng *rand.Rand) (float64, float64) {
	accs := make([]float64, 0, iterations)
	for it := 0; it < iterations; it++ {
		var correct, total int
		for range profiles {
			p := profiles[rng.Intn(len(profiles))]
			for _, s := range byProfile[p] {
				total++
				if s.Correct {
					correct++
				}
			}
		}
		if total == 0 {
			continue
		}
		accs = append(accs, float64(correct)/float64(total))
	}
	if len(accs) == 0 {
		return 0, 0
	}
	sort.Float64s(accs)
	return percentile(accs, eceAlpha/2), percentile(accs, 1-eceAlpha/2)
}

// ── 时间预算 Pareto 选点（T-48）─────────────────────────────────────────────

// ParamSet 是一组待扫描的调度参数。rTarget 与 fuzz 都是纯函数的入参。
type ParamSet struct {
	RTarget float64
	Fuzz    bool
}

// String 便于报告里标识一组参数。
func (p ParamSet) String() string {
	return fmt.Sprintf("rTarget=%.2f,fuzz=%t", p.RTarget, p.Fuzz)
}

// ParamResult 是一组参数的扫描结果。
type ParamResult struct {
	Params       ParamSet
	AlgoSemver   string
	P85DailyTime float64
	EndRetention float64
	Feasible     bool
}

// FeasibleUnder 判断该参数组是否满足每日时间预算硬约束 P85(daily_time) <= B_time。
func (r ParamResult) FeasibleUnder(budget float64) bool {
	return r.P85DailyTime <= budget
}

// SelectParetoBest 在可行域（P85(daily_time) <= budget）内选出期末期望保持率最高的参数组。
// 超预算的参数组即使保持率更高也被淘汰；保持率相同时优先更省时间、再优先更低 rTarget，
// 使选点在浮点噪声下仍然稳定。可行域为空时返回 ok=false。
func SelectParetoBest(results []ParamResult, budget float64) (ParamResult, bool) {
	var best ParamResult
	found := false
	for _, r := range results {
		if !r.FeasibleUnder(budget) {
			continue
		}
		if !found || betterCandidate(r, best) {
			best = r
			found = true
		}
	}
	return best, found
}

// betterCandidate 是 SelectParetoBest 的排序规则：保持率高者优先，其次耗时低者，再次 rTarget 低者。
func betterCandidate(a, b ParamResult) bool {
	if a.EndRetention != b.EndRetention {
		return a.EndRetention > b.EndRetention
	}
	if a.P85DailyTime != b.P85DailyTime {
		return a.P85DailyTime < b.P85DailyTime
	}
	return a.Params.RTarget < b.Params.RTarget
}

// DefaultParamGrid 是默认扫描网格：rTarget 四档 × 浮动开关两档。
func DefaultParamGrid() []ParamSet {
	rTargets := []float64{0.80, 0.85, 0.90, 0.93}
	grid := make([]ParamSet, 0, len(rTargets)*2)
	for _, rt := range rTargets {
		grid = append(grid, ParamSet{RTarget: rt, Fuzz: false})
		grid = append(grid, ParamSet{RTarget: rt, Fuzz: true})
	}
	return grid
}

// ScanParamGrid 对每组参数跑一次回放，产出带 algo_semver 的扫描结果。
func ScanParamGrid(cfg SimConfig, grid []ParamSet, budget float64) []ParamResult {
	results := make([]ParamResult, 0, len(grid))
	for _, p := range grid {
		runCfg := cfg
		runCfg.RTarget = p.RTarget
		runCfg.Fuzz = p.Fuzz
		res := RunSimulation(runCfg)
		results = append(results, ParamResult{
			Params:       p,
			AlgoSemver:   res.AlgoSemver,
			P85DailyTime: res.P85DailyTime,
			EndRetention: res.EndRetention,
			Feasible:     res.P85DailyTime <= budget,
		})
	}
	return results
}

// ── 工具函数 ─────────────────────────────────────────────────────────────────

// percentile 在已升序的样本上做线性插值分位，p ∈ [0,1]。
func percentile(sorted []float64, p float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if p <= 0 {
		return sorted[0]
	}
	if p >= 1 {
		return sorted[n-1]
	}
	pos := p * float64(n-1)
	lo := int(math.Floor(pos))
	hi := lo + 1
	if hi >= n {
		return sorted[n-1]
	}
	frac := pos - float64(lo)
	return sorted[lo]*(1-frac) + sorted[hi]*frac
}

// hashString 把用户 ID 映射成稳定的 RNG 种子，使每个用户的随机流互不干扰且可复现。
func hashString(s string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return int64(h.Sum64() & 0x7fffffffffffffff)
}

// clampFloat 把 v 收敛到 [lo, hi]。
func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// clampInt 把 v 收敛到 [lo, hi]。
func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ── CLI ──────────────────────────────────────────────────────────────────────

func main() {
	if err := runCLI(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "quizsim: %v\n", err)
		os.Exit(1)
	}
}

// runCLI 解析参数并分发子命令，便于测试直接驱动。
func runCLI(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("quizsim", flag.ContinueOnError)
	fs.SetOutput(stderr)
	mode := fs.String("mode", "sim", "子命令：sim | ece | pareto")
	out := fs.String("out", "", "sim 模式的 CSV 输出路径（空则写 stdout）")
	days := fs.Int("days", defaultDays, "回放天数")
	seed := fs.Int64("seed", defaultSeed, "随机种子（同种子结果可复现）")
	questions := fs.Int("questions", defaultQuestions, "合成题目数量")
	dailyCap := fs.Int("daily-cap", defaultDailyCap, "每日复习上限")
	rTarget := fs.Float64("r-target", defaultRTarget, "目标保持率 rTarget")
	fuzz := fs.Bool("fuzz", true, "是否启用间隔浮动")
	budget := fs.Float64("budget", defaultTimeBudget, "每日时间预算 B_time（秒）")
	iters := fs.Int("iters", defaultBootstrap, "Bootstrap 重采样次数")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg := SimConfig{
		Seed:          *seed,
		Days:          *days,
		QuestionCount: *questions,
		DailyCap:      *dailyCap,
		RTarget:       *rTarget,
		Fuzz:          *fuzz,
	}

	switch *mode {
	case "sim":
		res := RunSimulation(cfg)
		if *out == "" {
			return WriteCSV(stdout, res.Rows)
		}
		f, err := os.Create(*out)
		if err != nil {
			return err
		}
		defer f.Close()
		if err := WriteCSV(f, res.Rows); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "已写出 %d 行到 %s（algo_semver=%s, P85(daily_time)=%.0fs, R_end=%.4f）\n",
			len(res.Rows), *out, res.AlgoSemver, res.P85DailyTime, res.EndRetention)
		return nil

	case "ece":
		res := RunSimulation(cfg)
		return writeJSON(stdout, EvaluateThreeBucketECE(res.Samples, *iters, cfg.Seed))

	case "pareto":
		results := ScanParamGrid(cfg, DefaultParamGrid(), *budget)
		best, ok := SelectParetoBest(results, *budget)
		return writeJSON(stdout, map[string]any{
			"algo_semver": service.FSRS5AlgoSemver,
			"budget":      *budget,
			"selected":    best,
			"has_best":    ok,
			"grid":        results,
		})
	}
	return fmt.Errorf("未知子命令 %q（可选 sim / ece / pareto）", *mode)
}

// writeJSON 以缩进 JSON 输出报告。
func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

package main

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/haierkeys/fast-note-sync-service/internal/service"
)

// synthSamples 生成 profiles 个档案、每个 perProfile 条、预测值统一为 predicted 的样本；
// accuracy(p) 给出第 p 个档案的答对率，用于构造「完美校准」与「明显偏离」两种场景。
func synthSamples(profiles, perProfile int, predicted float64, accuracy func(p int) float64) []ReviewSample {
	samples := make([]ReviewSample, 0, profiles*perProfile)
	for p := 0; p < profiles; p++ {
		want := int(math.Round(accuracy(p) * float64(perProfile)))
		for i := 0; i < perProfile; i++ {
			samples = append(samples, ReviewSample{
				Day:       1,
				ProfileID: fmt.Sprintf("p%d", p),
				Predicted: predicted,
				Correct:   i < want,
				Grade:     service.GradeGood,
			})
		}
	}
	return samples
}

// T-47 三桶 ECE：验证 [0,0.80)/[0.80,0.90)/[0.90,1.00] 分桶、按 profile_id 聚类的 1000 次
// Bootstrap 置信区间、完美校准不告警、明显偏离 CI 时告警、以及蒙对样本被剔除。
func TestThreeBucketECEBootstrap(t *testing.T) {
	// 1) 分桶边界：0.79 → 桶0，0.80 → 桶1，0.89 → 桶1，0.90/1.00 → 桶2。
	cases := []struct {
		predicted float64
		want      int
	}{
		{0.00, 0}, {0.50, 0}, {0.79, 0},
		{0.80, 1}, {0.85, 1}, {0.89, 1},
		{0.90, 2}, {0.95, 2}, {1.00, 2},
	}
	for _, c := range cases {
		if got := bucketIndex(c.predicted); got != c.want {
			t.Fatalf("bucketIndex(%.2f) = %d, 期望 %d", c.predicted, got, c.want)
		}
	}

	t.Run("分桶与蒙对剔除", func(t *testing.T) {
		samples := synthSamples(2, 20, 0.50, func(int) float64 { return 0.5 })
		samples = append(samples, synthSamples(2, 20, 0.85, func(int) float64 { return 0.85 })...)
		samples = append(samples, synthSamples(2, 20, 0.95, func(int) float64 { return 0.95 })...)
		// 10 条蒙对样本必须被剔除，且不计入任何桶。
		for i := 0; i < 10; i++ {
			samples = append(samples, ReviewSample{
				Day: 1, ProfileID: fmt.Sprintf("p%d", i%2), Predicted: 0.95,
				Correct: true, Grade: service.GradeGuess,
			})
		}

		report := EvaluateThreeBucketECE(samples, defaultBootstrap, 42)
		if report.Dropped != 10 {
			t.Fatalf("Dropped = %d, 期望 10（蒙对样本应被剔除）", report.Dropped)
		}
		if report.Samples != 120 {
			t.Fatalf("Samples = %d, 期望 120（10 条蒙对样本不计入桶）", report.Samples)
		}
		if report.Iterations != defaultBootstrap {
			t.Fatalf("Iterations = %d, 期望 %d", report.Iterations, defaultBootstrap)
		}
		if report.AlgoSemver != service.FSRS5AlgoSemver {
			t.Fatalf("AlgoSemver = %q, 期望 %q", report.AlgoSemver, service.FSRS5AlgoSemver)
		}
		if len(report.Buckets) != 3 {
			t.Fatalf("桶数 = %d, 期望 3", len(report.Buckets))
		}
		wantLabels := []string{"[0.00,0.80)", "[0.80,0.90)", "[0.90,1.00]"}
		wantCounts := []int{40, 40, 40}
		for i, b := range report.Buckets {
			if b.Label != wantLabels[i] {
				t.Fatalf("桶 %d 标签 = %q, 期望 %q", i, b.Label, wantLabels[i])
			}
			if b.Samples != wantCounts[i] {
				t.Fatalf("桶 %q 样本数 = %d, 期望 %d", b.Label, b.Samples, wantCounts[i])
			}
			if !b.Adequate {
				t.Fatalf("桶 %q 样本达标但 Adequate=false", b.Label)
			}
		}
	})

	t.Run("聚类单元是profile_id而非单条样本", func(t *testing.T) {
		// 两个档案：一个全对、一个全错，各 40 条。按档案聚类重采样的 CI 必然很宽；
		// 若误按单条样本重采样，CI 会收窄到 ±0.1 附近。
		samples := synthSamples(2, 40, 0.50, func(p int) float64 {
			if p == 0 {
				return 1.0
			}
			return 0.0
		})
		report := EvaluateThreeBucketECE(samples, defaultBootstrap, 7)
		b := report.Buckets[0]
		if b.Profiles != 2 || b.Samples != 80 {
			t.Fatalf("桶0 = %d 档案 / %d 样本, 期望 2 / 80", b.Profiles, b.Samples)
		}
		if width := b.CIHigh - b.CILow; width < 0.3 {
			t.Fatalf("CI 宽度 = %.3f, 期望 ≥ 0.3（说明按 profile_id 聚类重采样）", width)
		}
		if b.CILow > 0.5 || b.CIHigh < 0.5 {
			t.Fatalf("CI = [%.3f, %.3f], 期望覆盖 0.5", b.CILow, b.CIHigh)
		}
	})

	t.Run("完美校准不告警", func(t *testing.T) {
		// 预测 0.85，四个档案答对率 0.75/0.80/0.90/0.95，均值正好 0.85 → mean(R) 落在 CI 内。
		samples := synthSamples(4, 40, 0.85, func(p int) float64 {
			return []float64{0.75, 0.80, 0.90, 0.95}[p]
		})
		report := EvaluateThreeBucketECE(samples, defaultBootstrap, 20261213)
		b := report.Buckets[1]
		if !b.Adequate {
			t.Fatalf("桶 %q 未达标，无法判定", b.Label)
		}
		if math.Abs(b.MeanPredicted-0.85) > 1e-9 {
			t.Fatalf("mean(R) = %.4f, 期望 0.85", b.MeanPredicted)
		}
		if math.Abs(b.ActualAccuracy-0.85) > 1e-9 {
			t.Fatalf("实际答对率 = %.4f, 期望 0.85", b.ActualAccuracy)
		}
		if b.MeanPredicted < b.CILow || b.MeanPredicted > b.CIHigh {
			t.Fatalf("mean(R)=%.4f 不在 CI [%.4f, %.4f] 内", b.MeanPredicted, b.CILow, b.CIHigh)
		}
		if b.Alert {
			t.Fatalf("完美校准却告警：CI = [%.4f, %.4f]", b.CILow, b.CIHigh)
		}
		if report.HasAlert() {
			t.Fatalf("完美校准却产生 %d 个告警", report.Alerts)
		}
	})

	t.Run("明显偏离CI时告警", func(t *testing.T) {
		// 预测 0.95（桶2），实际只有 0.45~0.55 → mean(R) 远高于 CI_high。
		samples := synthSamples(4, 40, 0.95, func(p int) float64 {
			return []float64{0.45, 0.50, 0.55, 0.50}[p]
		})
		report := EvaluateThreeBucketECE(samples, defaultBootstrap, 20261213)
		b := report.Buckets[2]
		if !b.Adequate {
			t.Fatalf("桶 %q 未达标，无法判定", b.Label)
		}
		if b.MeanPredicted <= b.CIHigh {
			t.Fatalf("mean(R)=%.4f 未超出 CI_high=%.4f，构造成立性不足", b.MeanPredicted, b.CIHigh)
		}
		if !b.Alert {
			t.Fatalf("mean(R)=%.4f 超出 CI [%.4f, %.4f] 却未告警", b.MeanPredicted, b.CILow, b.CIHigh)
		}
		if report.Alerts != 1 || !report.HasAlert() {
			t.Fatalf("Alerts = %d, 期望 1", report.Alerts)
		}
	})

	t.Run("同种子结果确定", func(t *testing.T) {
		samples := synthSamples(6, 30, 0.85, func(p int) float64 {
			return []float64{0.70, 0.75, 0.80, 0.90, 0.95, 0.85}[p]
		})
		a := EvaluateThreeBucketECE(samples, defaultBootstrap, 99)
		b := EvaluateThreeBucketECE(samples, defaultBootstrap, 99)
		for i := range a.Buckets {
			if a.Buckets[i].CILow != b.Buckets[i].CILow || a.Buckets[i].CIHigh != b.Buckets[i].CIHigh {
				t.Fatalf("桶 %d 两次 CI 不一致：%v vs %v", i, a.Buckets[i], b.Buckets[i])
			}
		}
	})

	t.Run("样本不足不判定", func(t *testing.T) {
		samples := synthSamples(1, 5, 0.95, func(int) float64 { return 0.0 })
		report := EvaluateThreeBucketECE(samples, defaultBootstrap, 1)
		if b := report.Buckets[2]; b.Adequate || b.Alert {
			t.Fatalf("样本不足却判定：Adequate=%t Alert=%t", b.Adequate, b.Alert)
		}
	})
}

// T-48 时间预算 Pareto：验证以 P85(daily_time) <= B_time 过滤可行域后选取 R̄_end 最高的参数组，
// 超预算组即使保持率更高也被淘汰，且结果携带 algo_semver。
func TestParetoBudgetSelection(t *testing.T) {
	t.Run("P85分位", func(t *testing.T) {
		if got := percentile([]float64{0, 10}, 0.85); math.Abs(got-8.5) > 1e-9 {
			t.Fatalf("percentile([0,10],0.85) = %v, 期望 8.5", got)
		}
		if got := percentile([]float64{5}, 0.85); got != 5 {
			t.Fatalf("单元素分位 = %v, 期望 5", got)
		}
	})

	t.Run("超预算高保持率组被淘汰", func(t *testing.T) {
		results := []ParamResult{
			{Params: ParamSet{RTarget: 0.85}, AlgoSemver: service.FSRS5AlgoSemver, P85DailyTime: 1200, EndRetention: 0.86},
			{Params: ParamSet{RTarget: 0.93}, AlgoSemver: service.FSRS5AlgoSemver, P85DailyTime: 3600, EndRetention: 0.95},
			{Params: ParamSet{RTarget: 0.90}, AlgoSemver: service.FSRS5AlgoSemver, P85DailyTime: 2400, EndRetention: 0.91},
		}
		const budget = 2700.0
		best, ok := SelectParetoBest(results, budget)
		if !ok {
			t.Fatal("可行域非空却返回 ok=false")
		}
		if best.Params.RTarget != 0.90 {
			t.Fatalf("选中 rTarget=%v, 期望 0.90（0.93 组 P85=3600 超预算应被淘汰）", best.Params.RTarget)
		}
		if best.EndRetention != 0.91 {
			t.Fatalf("选中 R_end=%v, 期望 0.91", best.EndRetention)
		}
		if best.AlgoSemver != service.FSRS5AlgoSemver {
			t.Fatalf("AlgoSemver = %q, 期望 %q", best.AlgoSemver, service.FSRS5AlgoSemver)
		}
		if results[1].FeasibleUnder(budget) {
			t.Fatal("P85=3600 > 2700 却被判为可行")
		}
		if !results[2].FeasibleUnder(budget) {
			t.Fatal("P85=2400 <= 2700 却被判为不可行")
		}
	})

	t.Run("预算收紧后选点下移", func(t *testing.T) {
		results := []ParamResult{
			{Params: ParamSet{RTarget: 0.85}, AlgoSemver: service.FSRS5AlgoSemver, P85DailyTime: 1200, EndRetention: 0.86},
			{Params: ParamSet{RTarget: 0.93}, AlgoSemver: service.FSRS5AlgoSemver, P85DailyTime: 3600, EndRetention: 0.95},
			{Params: ParamSet{RTarget: 0.90}, AlgoSemver: service.FSRS5AlgoSemver, P85DailyTime: 2400, EndRetention: 0.91},
		}
		best, ok := SelectParetoBest(results, 1500)
		if !ok || best.Params.RTarget != 0.85 {
			t.Fatalf("预算 1500 时选中 %+v (ok=%t), 期望 rTarget=0.85", best, ok)
		}
	})

	t.Run("可行域为空", func(t *testing.T) {
		results := []ParamResult{
			{Params: ParamSet{RTarget: 0.90}, AlgoSemver: service.FSRS5AlgoSemver, P85DailyTime: 2400, EndRetention: 0.91},
		}
		if _, ok := SelectParetoBest(results, 600); ok {
			t.Fatal("所有参数组都超预算却返回 ok=true")
		}
	})

	t.Run("真实网格扫描", func(t *testing.T) {
		cfg := SimConfig{Seed: 20261213, Days: 10, QuestionCount: 120, DailyCap: 6, Fuzz: true}
		grid := []ParamSet{{RTarget: 0.85, Fuzz: false}, {RTarget: 0.93, Fuzz: false}}
		results := ScanParamGrid(cfg, grid, defaultTimeBudget)
		if len(results) != len(grid) {
			t.Fatalf("扫描结果 %d 组, 期望 %d 组", len(results), len(grid))
		}
		for _, r := range results {
			if r.AlgoSemver != service.FSRS5AlgoSemver {
				t.Fatalf("参数组 %v 缺 algo_semver：%q", r.Params, r.AlgoSemver)
			}
			if r.P85DailyTime <= 0 || r.EndRetention <= 0 {
				t.Fatalf("参数组 %v 指标非法：P85=%v R_end=%v", r.Params, r.P85DailyTime, r.EndRetention)
			}
		}
		best, ok := SelectParetoBest(results, math.MaxFloat64)
		if !ok {
			t.Fatal("预算无限大时可行域不应为空")
		}
		if best.AlgoSemver != service.FSRS5AlgoSemver {
			t.Fatalf("选中组 AlgoSemver = %q", best.AlgoSemver)
		}
		if _, ok := SelectParetoBest(results, 1); ok {
			t.Fatal("预算 1 秒时不应有可行参数组")
		}
	})
}

// TestRunSimulationCSV 验证 RunSimulation 能调用 service.FSRSScheduleV2Pure 跑通，
// 并生成非空 CSV 与合法指标。
func TestRunSimulationCSV(t *testing.T) {
	cfg := SimConfig{Seed: 20261213, Days: 12, QuestionCount: 150, DailyCap: 8, RTarget: 0.90, Fuzz: true}
	res := RunSimulation(cfg)

	if res.AlgoSemver != service.FSRS5AlgoSemver {
		t.Fatalf("AlgoSemver = %q, 期望 %q", res.AlgoSemver, service.FSRS5AlgoSemver)
	}
	if res.Users != 9 {
		t.Fatalf("合成用户数 = %d, 期望 9", res.Users)
	}
	if res.Questions != 150 {
		t.Fatalf("合成题目数 = %d, 期望 150", res.Questions)
	}
	if len(res.Rows) != res.Users*cfg.Days {
		t.Fatalf("日指标行数 = %d, 期望 %d", len(res.Rows), res.Users*cfg.Days)
	}

	var totalReviews int
	for _, r := range res.Rows {
		totalReviews += r.Reviews
		if r.Algo != service.FSRS5AlgoSemver {
			t.Fatalf("day=%d user=%s algo=%q, 期望 %q", r.Day, r.User, r.Algo, service.FSRS5AlgoSemver)
		}
		if r.Accuracy < 0 || r.Accuracy > 1 {
			t.Fatalf("day=%d user=%s accuracy=%v 越界", r.Day, r.User, r.Accuracy)
		}
		if r.Overdue > r.Due {
			t.Fatalf("day=%d user=%s overdue=%d > due=%d", r.Day, r.User, r.Overdue, r.Due)
		}
		if r.AvgInterval < 0 || r.Graduated < 0 || r.Reviews < 0 {
			t.Fatalf("day=%d user=%s 出现负指标：%+v", r.Day, r.User, r)
		}
		if r.DailyTime < 0 {
			t.Fatalf("day=%d user=%s daily_time=%v 为负", r.Day, r.User, r.DailyTime)
		}
	}
	if totalReviews == 0 {
		t.Fatal("12 天回放没有任何复习发生")
	}
	if len(res.Samples) == 0 {
		t.Fatal("没有产生跨天复习样本，ECE 无法工作")
	}
	for _, s := range res.Samples {
		if s.Predicted <= 0 || s.Predicted > 1 {
			t.Fatalf("样本预测保持率 %v 越界（profile=%s day=%d）", s.Predicted, s.ProfileID, s.Day)
		}
		if s.Grade < service.GradeAgain || s.Grade > service.GradeMastered {
			t.Fatalf("样本 grade=%d 非法", s.Grade)
		}
	}
	if res.P85DailyTime <= 0 {
		t.Fatalf("P85(daily_time) = %v, 期望 > 0", res.P85DailyTime)
	}
	if res.EndRetention <= 0 || res.EndRetention > 1 {
		t.Fatalf("R_end = %v 越界", res.EndRetention)
	}

	var buf bytes.Buffer
	if err := WriteCSV(&buf, res.Rows); err != nil {
		t.Fatalf("WriteCSV 失败：%v", err)
	}
	if buf.Len() == 0 {
		t.Fatal("CSV 为空")
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != len(res.Rows)+1 {
		t.Fatalf("CSV 行数 = %d, 期望 %d（含表头）", len(lines), len(res.Rows)+1)
	}
	if got := strings.TrimSpace(lines[0]); got != "day,algo,user,reviews,due,overdue,accuracy,graduated,avg_interval" {
		t.Fatalf("CSV 表头 = %q", got)
	}

	records, err := csv.NewReader(strings.NewReader(buf.String())).ReadAll()
	if err != nil {
		t.Fatalf("CSV 解析失败：%v", err)
	}
	for i, rec := range records[1:] {
		if len(rec) != 9 {
			t.Fatalf("第 %d 行列数 = %d, 期望 9", i+1, len(rec))
		}
		if rec[1] != service.FSRS5AlgoSemver {
			t.Fatalf("第 %d 行 algo = %q, 期望 %q", i+1, rec[1], service.FSRS5AlgoSemver)
		}
	}
}

// TestSynthesizeFixtures 验证合成题库与合成用户符合规范 §4.6.2 的规模与分布。
func TestSynthesizeFixtures(t *testing.T) {
	questions := SynthesizeQuestions(defaultSeed, defaultQuestions)
	if len(questions) != defaultQuestions {
		t.Fatalf("题目数 = %d, 期望 %d", len(questions), defaultQuestions)
	}
	subjects := map[string]bool{}
	chapters := map[int]bool{}
	kinds := map[QuestionKind]int{}
	for _, q := range questions {
		subjects[q.Subject] = true
		chapters[q.Chapter] = true
		kinds[q.Kind]++
		if q.Difficulty < 1 || q.Difficulty > 5 {
			t.Fatalf("题目 %s 难度 %d 越界", q.QID, q.Difficulty)
		}
	}
	if len(subjects) != 5 || len(chapters) != 10 {
		t.Fatalf("学科/章数 = %d/%d, 期望 5/10", len(subjects), len(chapters))
	}
	if !(kinds[KindSingle] > kinds[KindMulti] && kinds[KindMulti] > kinds[KindJudge] && kinds[KindJudge] > kinds[KindSubjective]) {
		t.Fatalf("题型分布不符合单选>多选>判断>主观：%v", kinds)
	}
	if got := float64(kinds[KindSingle]) / float64(len(questions)); math.Abs(got-0.70) > 0.05 {
		t.Fatalf("单选占比 = %.3f, 期望 0.70±0.05", got)
	}

	users := SynthesizeUsers()
	if len(users) != 9 {
		t.Fatalf("用户数 = %d, 期望 9", len(users))
	}
	thetas := map[float64]bool{}
	cadences := map[Cadence]bool{}
	for _, u := range users {
		thetas[u.Theta] = true
		cadences[u.Cadence] = true
	}
	if len(thetas) != 3 || len(cadences) != 3 {
		t.Fatalf("θ/行为种类 = %d/%d, 期望 3/3", len(thetas), len(cadences))
	}
	// 中断 7 天的用户在第 31~37 天停学，其余行为天天学。
	for _, u := range users {
		switch u.Cadence {
		case CadenceDaily:
			if !u.Cadence.studiesOn(break7Start) {
				t.Fatal("每日用户不应停学")
			}
		case CadenceEvery3:
			if !u.Cadence.studiesOn(3) || u.Cadence.studiesOn(4) {
				t.Fatal("每 3 天用户的学习日应为 3 的倍数")
			}
		case CadenceBreak7:
			if u.Cadence.studiesOn(break7Start) || u.Cadence.studiesOn(break7End) ||
				!u.Cadence.studiesOn(break7Start-1) || !u.Cadence.studiesOn(break7End+1) {
				t.Fatalf("中断 7 天用户的停学区间应为 %d..%d", break7Start, break7End)
			}
		}
	}
}

// TestRunCLI 验证三个子命令都能跑通（sim 写 CSV、ece/pareto 输出 JSON）。
func TestRunCLI(t *testing.T) {
	t.Run("sim写CSV", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		err := runCLI([]string{"-mode=sim", "-days=5", "-questions=40", "-daily-cap=4"}, &out, &errBuf)
		if err != nil {
			t.Fatalf("sim 失败：%v (stderr=%s)", err, errBuf.String())
		}
		if !strings.HasPrefix(out.String(), "day,algo,user,") {
			t.Fatalf("sim 输出不是 CSV：%q", out.String())
		}
	})

	t.Run("ece输出JSON", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		err := runCLI([]string{"-mode=ece", "-days=8", "-questions=60", "-daily-cap=5", "-iters=50"}, &out, &errBuf)
		if err != nil {
			t.Fatalf("ece 失败：%v (stderr=%s)", err, errBuf.String())
		}
		for _, want := range []string{"\"Buckets\"", "[0.80,0.90)", service.FSRS5AlgoSemver} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("ece 输出缺少 %q：%s", want, out.String())
			}
		}
	})

	t.Run("pareto输出JSON", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		err := runCLI([]string{"-mode=pareto", "-days=6", "-questions=40", "-daily-cap=4", "-budget=100000"}, &out, &errBuf)
		if err != nil {
			t.Fatalf("pareto 失败：%v (stderr=%s)", err, errBuf.String())
		}
		for _, want := range []string{"\"selected\"", "\"has_best\": true", service.FSRS5AlgoSemver} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("pareto 输出缺少 %q：%s", want, out.String())
			}
		}
	})

	t.Run("未知子命令报错", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		if err := runCLI([]string{"-mode=nope"}, &out, &errBuf); err == nil {
			t.Fatal("未知子命令应返回错误")
		}
	})
}

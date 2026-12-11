package service

// The end-to-end test against the real, shipped question bank.
//
// Every other test in this package builds a seven-row fixture so it can pin exact numbers. This
// one does the opposite: it opens storage/database/quiz-bank.sqlite3 — the 149,758-question,
// six-bank file the deployment actually serves — and walks the whole feature over it. The fixture proves the
// code is self-consistent; this proves the code agrees with the data.
//
// 对真实上线题库的端到端测试。
//
// 本包其它测试都现建一个七行夹具，以便钉住确切数字。这一个相反：它打开
// storage/database/quiz-bank.sqlite3——部署真正在服务的 149,758 道题、六个库——并在上面走完整条链路。
// 夹具证明代码自洽，这个证明代码与数据一致。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/config"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"go.uber.org/zap"
)

// qv2RealBankPath is where the build script leaves the bank, relative to internal/service.
//
// qv2RealBankPath 是构建脚本留下的题库位置，相对于 internal/service。
const qv2RealBankPath = "../../storage/database/quiz-bank.sqlite3"

// TestQuizV2RealBankEndToEnd is the integration contract: real counts, real q_modes, real
// groups, real search, real answering, real plans, real exams, real export.
//
// TestQuizV2RealBankEndToEnd 是集成契约：真实题数、真实 q_mode、真实题组、真实搜索、真实作答、
// 真实计划、真实模考、真实导出。
func TestQuizV2RealBankEndToEnd(t *testing.T) {
	if _, err := os.Stat(qv2RealBankPath); err != nil {
		t.Skipf("real bank not present at %s: %v", qv2RealBankPath, err)
	}
	dir := t.TempDir()
	svc := NewQuizV2Service(&config.BlogConfig{
		QuizBankPath:   qv2RealBankPath,
		QuizUserDBPath: filepath.Join(dir, "quiz-user.sqlite3"),
	}, "real-bank-sign-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	const profile = "real-bank-e2e"

	if !svc.Available() {
		t.Fatal("the real bank should be readable")
	}

	// ── 1. Bootstrap: the six banks and their exact sizes ─────────────────────────────────
	// ── 1. Bootstrap：六个库与确切题数 ──────────────────────────────────────────────────────

	boot, err := svc.Bootstrap(ctx, profile)
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if !boot.Available {
		t.Fatal("bootstrap says the bank is unavailable")
	}
	wantBanks := map[string]int{
		"final": 80310, "kaoyan": 2550, "school": 24202,
		"assistant": 9032, "practitioner": 26041, "attending": 7623,
	}
	gotBanks := map[string]int{}
	total := 0
	for _, b := range boot.Banks {
		gotBanks[b.BankKey] = b.QuestionCount
		total += b.QuestionCount
		if b.Name == "" {
			t.Errorf("bank %q has no display name", b.BankKey)
		}
	}
	if len(boot.Banks) != len(wantBanks) {
		t.Errorf("banks = %d, want %d (%v)", len(boot.Banks), len(wantBanks), gotBanks)
	}
	for key, want := range wantBanks {
		if gotBanks[key] != want {
			t.Errorf("bank %q = %d questions, want %d", key, gotBanks[key], want)
		}
	}
	if total != 149758 {
		t.Errorf("bank total = %d, want 149758", total)
	}

	// ── 2. GetTree: 4 / 13 / 41 / 22 / 3 / 3 roots, non-empty children, conserved counts ──
	// ── 2. GetTree：4 / 13 / 41 / 22 / 3 / 3 个一级目录，子节点非空，计数守恒 ────────────────

	wantRoots := map[string]int{
		"final": 4, "kaoyan": 13, "school": 41,
		"assistant": 22, "practitioner": 3, "attending": 3,
	}
	for key, want := range wantRoots {
		tree, err := svc.GetTree(ctx, profile, key)
		if err != nil {
			t.Fatalf("tree %s: %v", key, err)
		}
		if len(tree.Nodes) != want {
			t.Errorf("tree %s roots = %d, want %d", key, len(tree.Nodes), want)
			continue
		}
		sum := 0
		for _, n := range tree.Nodes {
			if n.QuestionCount <= 0 {
				t.Errorf("tree %s node %q has %d questions", key, n.Title, n.QuestionCount)
			}
			if len(n.Children) == 0 {
				t.Errorf("tree %s node %q has no children", key, n.Title)
			}
			sum += n.QuestionCount
		}
		if sum != wantBanks[key] {
			t.Errorf("tree %s level-1 counts sum to %d, want %d", key, sum, wantBanks[key])
		}
		if tree.Bank.QuestionCount != wantBanks[key] {
			t.Errorf("tree %s bank count = %d, want %d", key, tree.Bank.QuestionCount, wantBanks[key])
		}
	}

	// ── 2b. The three new banks carry a real level-1 → level-2 → level-3 tree ─────────────
	// ── 2b. 三个新库带有真正的 Level-1 → Level-2 → Level-3 目录 ──────────────────────────
	//
	// The old three banks are two levels deep; the new three are three. No fixture can prove
	// that the rollup and the range filter survive a third level, so this walks the real tree
	// and checks the two invariants that make a three-level bank usable: every parent's count
	// is the sum of its children, and a level-3 node is a leaf.
	//
	// 老三个库只有两层，新三个库有三层。夹具无法证明汇总与范围筛选在第三层仍然成立，
	// 因此这里走真实目录，检查让三层题库可用的两条不变量：每个父节点的计数等于其子节点之和，
	// 且 Level-3 节点是叶子。

	type qv2RealTreeShape struct{ roots, level2, level3 int }
	shapes := map[string]qv2RealTreeShape{
		"final":        {4, 46, 1147},
		"practitioner": {3, 52, 454},
		"attending":    {3, 19, 96},
	}
	for key, want := range shapes {
		tree, err := svc.GetTree(ctx, profile, key)
		if err != nil {
			t.Fatalf("tree %s: %v", key, err)
		}
		var l1, l2, l3, rootSum int
		for _, root := range tree.Nodes {
			l1++
			rootSum += root.QuestionCount
			paperSum := 0
			for _, paper := range root.Children {
				l2++
				paperSum += paper.QuestionCount
				if len(paper.Children) == 0 {
					t.Errorf("%s: level-2 node %s (%q) has no chapters", key, paper.NodeID, paper.Title)
					continue
				}
				chapterSum := 0
				for _, chapter := range paper.Children {
					l3++
					chapterSum += chapter.QuestionCount
					if chapter.Level != 3 {
						t.Errorf("%s: %s is nested at depth 3 but says level %d", key, chapter.NodeID, chapter.Level)
					}
					if len(chapter.Children) != 0 {
						t.Errorf("%s: level-3 node %s has %d children", key, chapter.NodeID, len(chapter.Children))
					}
				}
				if chapterSum != paper.QuestionCount {
					t.Errorf("%s: %s chapters sum to %d, the node says %d",
						key, paper.NodeID, chapterSum, paper.QuestionCount)
				}
			}
			if paperSum != root.QuestionCount {
				t.Errorf("%s: %s papers sum to %d, the node says %d",
					key, root.NodeID, paperSum, root.QuestionCount)
			}
		}
		if l1 != want.roots || l2 != want.level2 || l3 != want.level3 {
			t.Errorf("%s: tree shape = L1 %d / L2 %d / L3 %d, want %d / %d / %d",
				key, l1, l2, l3, want.roots, want.level2, want.level3)
		}
		if rootSum != wantBanks[key] || tree.Bank.QuestionCount != wantBanks[key] {
			t.Errorf("%s: level-1 counts sum to %d (bank says %d), want %d",
				key, rootSum, tree.Bank.QuestionCount, wantBanks[key])
		}
	}

	// ── 2c. A node id is a bank-scoped range at every level ────────────────────────────────
	// ── 2c. 节点 id 在每一层都是带库的范围 ────────────────────────────────────────────────
	//
	// Each row pins one real node at one level: its exact size, and the fact that the estimate
	// and the browsing page both agree with the tree. A level-1 or level-2 node has no column
	// of its own in quiz_questions, so these numbers can only come out right if the node is
	// expanded into the chapters under it. The query shape is the workbench's own openNode():
	// a node with children goes in as subject_id, a leaf goes in as chapter_id plus its
	// parent, because a bare chapter value is not a subject value.
	//
	// 每一行钉住某一层的一个真实节点：它的确切题数，以及预估与浏览页都与目录一致。
	// Level-1/Level-2 节点在 quiz_questions 里没有自己的列，因此只有把它展开成其下的章节，
	// 这些数字才可能对。查询形状就是工作台自己的 openNode()：有子节点的节点作为 subject_id，
	// 叶子作为 chapter_id 并带上父级，因为裸的章节值并不是学科值。

	realNodes := []struct {
		name, bank, node, parent string
		level, want              int
	}{
		{"final 大一期末", "final", "final:g:y1", "", 1, 5262},
		{"final 医学细胞生物学", "final", "final:s:y1-cec62705", "", 2, 780},
		{"final 绪论", "final", "final:c:y1-3fae5d-45000", "final:s:y1-3fae5da2", 3, 18},
		{"practitioner 学科刷题", "practitioner", "practitioner:g:subject", "", 1, 13344},
		{"practitioner 第1站", "practitioner", "practitioner:s:skill-88772f20", "", 2, 36},
		{"practitioner 牙痛", "practitioner", "practitioner:c:skill-1db16f-4001", "practitioner:s:skill-1db16fcb", 3, 22},
		{"attending 基础知识", "attending", "attending:g:basic", "", 1, 2590},
		{"attending 行为规范", "attending", "attending:s:basic-cced8ec5", "", 2, 276},
		{"attending 口腔微生物学", "attending", "attending:c:basic-623155-3001", "attending:s:basic-623155e2", 3, 96},
	}
	for _, n := range realNodes {
		est, err := svc.EstimatePlanScope(ctx, dto.QuizPlanScope{Chapters: []string{n.node}}, nil, nil)
		if err != nil {
			t.Fatalf("estimate %s: %v", n.name, err)
		}
		if est != n.want {
			t.Errorf("estimate %s (%s) = %d, want %d", n.name, n.node, est, n.want)
		}
		req := dto.QuizQueryReq{Bank: n.bank, Limit: 5}
		if n.level == 3 {
			req.SubjectID = n.parent
			req.ChapterID = n.node
		} else {
			req.SubjectID = n.node
		}
		page, err := svc.QueryQuestions(ctx, profile, req)
		if err != nil {
			t.Fatalf("query %s: %v", n.name, err)
		}
		if page.Total != n.want {
			t.Errorf("query %s (level %d) = %d questions, want %d", n.name, n.level, page.Total, n.want)
		}
		for _, q := range page.Questions {
			if q.BankKey != n.bank {
				t.Errorf("query %s returned %s from bank %q, want %q", n.name, q.QID, q.BankKey, n.bank)
				break
			}
		}
	}

	// A chapter value that exists in two banks must stay in the bank its node names. 7001 is
	// such a value: 191 questions in assistant, 71 in school. The node id resolves to one of
	// them, while the bare value keeps the legacy union (262) for old clients.
	//
	// 在两个库里都存在的章节值必须留在它节点所指的那个库里。7001 就是这样的值：
	// assistant 191 题、school 71 题。节点 id 收敛到其中之一，而裸值保留旧客户端的并集（262）。
	for _, c := range []struct {
		name  string
		scope dto.QuizPlanScope
		want  int
	}{
		{"assistant:c:7001", dto.QuizPlanScope{Chapters: []string{"assistant:c:7001"}}, 191},
		{"school:c:7001", dto.QuizPlanScope{Chapters: []string{"school:c:7001"}}, 71},
		{"bare 7001 (legacy union)", dto.QuizPlanScope{Chapters: []string{"7001"}}, 262},
	} {
		got, err := svc.EstimatePlanScope(ctx, c.scope, nil, nil)
		if err != nil {
			t.Fatalf("estimate %s: %v", c.name, err)
		}
		if got != c.want {
			t.Errorf("estimate %s = %d, want %d", c.name, got, c.want)
		}
	}

	// ── 3. The four q_modes are exactly the frozen contract ───────────────────────────────
	// ── 3. 四种 q_mode 正是冻结的契约 ──────────────────────────────────────────────────────
	//
	// The four totals must add up to the whole bank: a question with an unexpected q_mode
	// would show up as a shortfall here, and a 多选 question counted as 主观 would show up as
	// a surplus in mode 4.
	//
	// 四个总数必须加回整库：一道 q_mode 意外的题会在这里表现为缺口，而一道被当成主观题的
	// 多选会表现为 mode 4 的盈余。

	modeTotals := map[int]int{}
	for _, mode := range []int{QuizQModeSingle, QuizQModeMulti, QuizQModeJudge, QuizQModeSubjective} {
		page, err := svc.QueryQuestions(ctx, profile, dto.QuizQueryReq{QModes: []int{mode}, Limit: 50})
		if err != nil {
			t.Fatalf("query q_mode=%d: %v", mode, err)
		}
		if page.Total == 0 {
			t.Errorf("q_mode=%d returned no questions", mode)
		}
		for _, q := range page.Questions {
			if q.QMode != mode {
				t.Errorf("q_mode=%d filter returned %s with qMode=%d", mode, q.QID, q.QMode)
			}
		}
		modeTotals[mode] = page.Total
	}
	if sum := modeTotals[1] + modeTotals[2] + modeTotals[3] + modeTotals[4]; sum != 149758 {
		t.Errorf("q_mode totals sum to %d, want 149758 (%v)", sum, modeTotals)
	}
	if modeTotals[QuizQModeMulti] == 0 || modeTotals[QuizQModeJudge] == 0 || modeTotals[QuizQModeSubjective] == 0 {
		t.Fatalf("one of the non-single modes is empty: %v", modeTotals)
	}

	// A multiple-choice question must never be judged as subjective, and a subjective one
	// must never be judged as objective. This is the exact defect this test exists for.
	//
	// 多选题绝不能被当成主观题判，主观题也绝不能被当成客观题判。这正是本测试存在的缺陷。
	if qv2IsSubjective(QuizQModeMulti, "多选题") {
		t.Error("a 多选 question must be objective")
	}
	if qv2IsSubjective(QuizQModeMulti, "B型题") {
		t.Error("a B型 question stored as q_mode=2 must be objective")
	}
	if !qv2IsSubjective(QuizQModeSubjective, "填空题") {
		t.Error("a q_mode=4 填空 question must be subjective")
	}
	if qv2IsSubjective(QuizQModeSingle, "单选题") || qv2IsSubjective(QuizQModeJudge, "判断题") {
		t.Error("single choice and true/false must be objective")
	}

	// ── 4. Grouped questions: A3/A4 case clusters and B1 shared options ───────────────────
	// ── 4. 题组：A3/A4 病例串题与 B1 共用选项 ─────────────────────────────────────────────

	a34, err := svc.QueryQuestions(ctx, profile, dto.QuizQueryReq{TypeStrs: []string{"A3/A4型题"}, Limit: 50})
	if err != nil {
		t.Fatalf("query A3/A4: %v", err)
	}
	a34Seen := false
	a34MultiSeen := false
	for _, q := range a34.Questions {
		if q.Group == nil {
			continue
		}
		if q.Group.GroupType != "a3a4" || q.Group.SharedStem == "" || q.Group.TotalInGroup < 1 {
			t.Errorf("A3/A4 group payload = %+v", q.Group)
		}
		a34Seen = true
		if q.Group.TotalInGroup >= 2 {
			a34MultiSeen = true
		}
	}
	if !a34Seen || !a34MultiSeen {
		t.Errorf("A3/A4 shared case groups missing: seen=%v multiSeen=%v", a34Seen, a34MultiSeen)
	}

	b1, err := svc.QueryQuestions(ctx, profile, dto.QuizQueryReq{TypeStrs: []string{"B型题"}, Limit: 50})
	if err != nil {
		t.Fatalf("query B型: %v", err)
	}
	b1Seen := false
	for _, q := range b1.Questions {
		if q.Group == nil {
			continue
		}
		if q.Group.GroupType != "b1" || len(q.Group.SharedOptions) == 0 {
			t.Errorf("B1 group payload = %+v", q.Group)
		}
		b1Seen = true
	}
	if !b1Seen {
		t.Error("no B型 question carried its shared option pool")
	}

	// ── 5. High-frequency cross-school filter, server-side and paged ───────────────────────
	// ── 5. 跨校高频筛选，服务端分页 ───────────────────────────────────────────────────────

	hf, err := svc.QueryQuestions(ctx, profile, dto.QuizQueryReq{Status: "high_freq", Limit: 50})
	if err != nil {
		t.Fatalf("query high_freq: %v", err)
	}
	if hf.Total != 5014 {
		t.Errorf("high_freq total = %d, want 5014", hf.Total)
	}
	if len(hf.Questions) == 0 {
		t.Fatal("high_freq returned no rows")
	}
	prev := 1 << 30
	for _, q := range hf.Questions {
		if q.DupSchoolCount <= 1 {
			t.Errorf("high_freq returned %s with dupSchoolCount=%d", q.QID, q.DupSchoolCount)
		}
		if q.DupSchoolCount > prev {
			t.Errorf("high_freq is not ordered by dupSchoolCount DESC: %d after %d", q.DupSchoolCount, prev)
		}
		prev = q.DupSchoolCount
	}
	// The alias spellings a client may send must land on the same bucket.
	//
	// 客户端可能发送的别名写法必须落到同一个桶。
	for _, alias := range []string{"highfreq", "high-frequency", "dup"} {
		alt, err := svc.QueryQuestions(ctx, profile, dto.QuizQueryReq{Status: alias, Limit: 5})
		if err != nil {
			t.Fatalf("query status=%s: %v", alias, err)
		}
		if alt.Total != hf.Total {
			t.Errorf("status=%s total = %d, want %d", alias, alt.Total, hf.Total)
		}
	}

	// ── 6. Search: two runes go through LIKE, three through FTS ───────────────────────────
	// ── 6. 搜索：两个字走 LIKE，三个字走 FTS ──────────────────────────────────────────────

	two, err := svc.QueryQuestions(ctx, profile, dto.QuizQueryReq{Query: "龋齿", Limit: 20})
	if err != nil {
		t.Fatalf("search 龋齿: %v", err)
	}
	if two.Total == 0 {
		t.Error("searching 龋齿 found nothing")
	}
	for _, q := range two.Questions {
		if !strings.Contains(q.Stem+q.Explanation+q.RestoreText, "龋齿") {
			t.Errorf("%s matched 龋齿 but does not contain it", q.QID)
		}
	}
	three, err := svc.QueryQuestions(ctx, profile, dto.QuizQueryReq{Query: "牙本质", Limit: 20})
	if err != nil {
		t.Fatalf("search 牙本质: %v", err)
	}
	if three.Total == 0 {
		t.Error("searching 牙本质 (FTS) found nothing")
	}

	// ── 7. Answering: every mode, right and wrong ─────────────────────────────────────────
	// ── 7. 作答：每一种模式，答对与答错 ───────────────────────────────────────────────────

	single := qv2RealPick(t, svc, ctx, profile, dto.QuizQueryReq{QModes: []int{QuizQModeSingle}, Limit: 20},
		func(q dto.QuizQuestionDTO) bool {
			return len(q.Answer) == 1 && len(q.Options) >= 2
		})
	wrongLetter := qv2RealOtherLetter(single)
	wrong, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{QID: single.QID, Choice: wrongLetter})
	if err != nil {
		t.Fatalf("answer single wrong: %v", err)
	}
	if wrong.Correct || wrong.UserState.Status != QuizStatusWrong || !wrong.UserState.IsWrongBook {
		t.Errorf("single wrong verdict = %+v", wrong)
	}
	if wrong.CorrectAnswer != single.Answer {
		t.Errorf("correct answer = %q, want %q", wrong.CorrectAnswer, single.Answer)
	}
	right, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{QID: single.QID, Choice: single.Answer})
	if err != nil {
		t.Fatalf("answer single right: %v", err)
	}
	if !right.Correct || right.UserState.Status != QuizStatusMastered || right.UserState.IsWrongBook {
		t.Errorf("single right verdict = %+v", right)
	}
	if right.SRS == nil || right.SRS.NextLabel == "" {
		t.Error("a graded answer must schedule a card with a human label")
	}

	multi := qv2RealPick(t, svc, ctx, profile, dto.QuizQueryReq{QModes: []int{QuizQModeMulti}, Limit: 50},
		func(q dto.QuizQuestionDTO) bool { return len(q.Answer) >= 2 })
	partial, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{QID: multi.QID, Choice: multi.Answer[:1]})
	if err != nil {
		t.Fatalf("answer multi partial: %v", err)
	}
	if partial.Correct {
		t.Errorf("a partial selection on %s must be wrong (answer %q)", multi.QID, multi.Answer)
	}
	reversed := qv2RealReverse(multi.Answer)
	full, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{QID: multi.QID, Choice: reversed})
	if err != nil {
		t.Fatalf("answer multi full: %v", err)
	}
	if !full.Correct {
		t.Errorf("multi answer %q submitted as %q must be correct", multi.Answer, reversed)
	}
	if full.UserState.IsWrongBook {
		t.Error("a correct multi answer must leave the wrong book")
	}

	judge := qv2RealPick(t, svc, ctx, profile, dto.QuizQueryReq{QModes: []int{QuizQModeJudge}, Limit: 20},
		func(q dto.QuizQuestionDTO) bool { return len(q.Options) == 2 })
	judged, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{QID: judge.QID, Choice: judge.Answer})
	if err != nil {
		t.Fatalf("answer judge: %v", err)
	}
	if !judged.Correct {
		t.Errorf("judge answer %q should be correct for %s", judge.Answer, judge.QID)
	}

	subjective := qv2RealPick(t, svc, ctx, profile, dto.QuizQueryReq{QModes: []int{QuizQModeSubjective}, Limit: 20},
		func(q dto.QuizQuestionDTO) bool { return true })
	hard, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{QID: subjective.QID, Rating: FSRSRatingHard})
	if err != nil {
		t.Fatalf("answer subjective hard: %v", err)
	}
	if hard.Correct || hard.UserState.Status != QuizStatusFuzzy || !hard.UserState.IsWrongBook {
		t.Errorf("subjective Hard verdict = %+v", hard)
	}
	again, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{QID: subjective.QID, Rating: FSRSRatingAgain})
	if err != nil {
		t.Fatalf("answer subjective again: %v", err)
	}
	if again.Correct || again.UserState.Status != QuizStatusWrong || !again.UserState.IsWrongBook {
		t.Errorf("subjective Again verdict = %+v", again)
	}
	good, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{QID: subjective.QID, Rating: FSRSRatingGood})
	if err != nil {
		t.Fatalf("answer subjective good: %v", err)
	}
	if !good.Correct || good.UserState.Status != QuizStatusMastered || good.UserState.IsWrongBook {
		t.Errorf("subjective Good verdict = %+v", good)
	}

	adjusted, err := svc.AdjustSRS(ctx, profile, dto.QuizSRSAdjustReq{QID: single.QID, Rating: FSRSRatingEasy})
	if err != nil {
		t.Fatalf("adjust srs: %v", err)
	}
	if adjusted.DueAt <= time.Now().Unix() {
		t.Errorf("Easy should push the card into the future: %+v", adjusted)
	}

	// ── 8. Plans: a multi-bank scope, estimate, queue, quota ──────────────────────────────
	// ── 8. 计划：跨库范围、预估、队列、配额 ───────────────────────────────────────────────
	//
	// The scope deliberately mixes a 考研 subject with a 院校 year, which is the union the
	// plan editor produces when a reader ticks both. The estimate of the union must equal the
	// sum of the two halves, and each half must be estimable on its own.
	//
	// 范围刻意同时选一个考研学科与一个院校年份，这正是读者两处都勾时计划编辑器产生的并集。
	// 并集的预估必须等于两半之和，而每一半也必须能单独预估。

	subjectOnly, err := svc.EstimatePlanScope(ctx, dto.QuizPlanScope{Subjects: []string{"63"}}, nil, nil)
	if err != nil {
		t.Fatalf("estimate subject: %v", err)
	}
	chapterOnly, err := svc.EstimatePlanScope(ctx, dto.QuizPlanScope{Chapters: []string{"11025"}}, nil, nil)
	if err != nil {
		t.Fatalf("estimate chapter: %v", err)
	}
	if subjectOnly != 535 || chapterOnly != 181 {
		t.Errorf("half estimates = %d / %d, want 535 / 181", subjectOnly, chapterOnly)
	}
	union, err := svc.EstimatePlanScope(ctx, dto.QuizPlanScope{
		Subjects: []string{"63"}, Chapters: []string{"11025"},
	}, nil, nil)
	if err != nil {
		t.Fatalf("estimate union: %v", err)
	}
	if union != subjectOnly+chapterOnly {
		t.Errorf("union estimate = %d, want %d", union, subjectOnly+chapterOnly)
	}
	allModes, err := svc.EstimatePlanScope(ctx, dto.QuizPlanScope{
		Subjects: []string{"63"}, Chapters: []string{"11025"},
	}, []int{1, 2, 3, 4}, nil)
	if err != nil {
		t.Fatalf("estimate with all modes: %v", err)
	}
	if allModes != union {
		t.Errorf("all four modes = %d, want the whole union %d", allModes, union)
	}

	plan, err := svc.UpsertPlan(ctx, profile, dto.QuizPlanUpsertReq{
		Name:        "真实题库 · 跨库计划",
		Scope:       dto.QuizPlanScope{Subjects: []string{"63"}, Chapters: []string{"11025"}},
		QModes:      []int{1, 2, 3, 4},
		DailyNew:    20,
		DailyReview: 20,
		SetActive:   true,
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}
	if plan.TotalInScope != union || !plan.IsActive {
		t.Errorf("plan = %+v, want total %d and active", plan, union)
	}
	queue, err := svc.GetPlanQueue(ctx, profile, plan.PlanID)
	if err != nil {
		t.Fatalf("plan queue: %v", err)
	}
	if queue.NewCount != 20 || len(queue.Questions) != 20 {
		t.Fatalf("queue = new %d, questions %d, want 20/20", queue.NewCount, len(queue.Questions))
	}
	queued := queue.Questions[0]
	rated := FSRSRatingGood
	if !qv2IsSubjective(queued.QMode, queued.TypeStr) {
		rated = 0
	}
	if _, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{
		QID: queued.QID, Choice: queued.Answer, Rating: rated, PlanID: plan.PlanID,
		ScopeKey: "plan:" + plan.PlanID, Index: 0,
	}); err != nil {
		t.Fatalf("answer in plan: %v", err)
	}
	queue2, err := svc.GetPlanQueue(ctx, profile, plan.PlanID)
	if err != nil {
		t.Fatalf("plan queue again: %v", err)
	}
	if queue2.NewCount != 19 || queue2.Plan.TodayNewDone != 1 {
		t.Errorf("after one answer: new %d, todayNew %d, want 19/1", queue2.NewCount, queue2.Plan.TodayNewDone)
	}
	if queue2.Plan.LearnedCount < 1 {
		t.Errorf("learned count = %d, want at least 1", queue2.Plan.LearnedCount)
	}

	// ── 9. Mock exams: objective paper and subjective paper ───────────────────────────────
	// ── 9. 模考：客观卷与主观卷 ───────────────────────────────────────────────────────────

	paper, err := svc.StartExam(ctx, profile, dto.QuizExamStartReq{
		Title: "真实题库 · 客观卷", Mode: "exam", Bank: "kaoyan",
		QModes: []int{QuizQModeSingle, QuizQModeMulti, QuizQModeJudge},
		Count:  10, DurationMin: 30,
	})
	if err != nil {
		t.Fatalf("start exam: %v", err)
	}
	if paper.TotalCount != 10 || len(paper.Questions) != 10 {
		t.Fatalf("paper = %d/%d, want 10/10", paper.TotalCount, len(paper.Questions))
	}
	if paper.DurationSec != 1800 {
		t.Errorf("duration = %d, want 1800", paper.DurationSec)
	}
	answers := map[string]string{}
	for _, q := range paper.Questions {
		if qv2IsSubjective(q.QMode, q.TypeStr) {
			t.Errorf("objective paper contains subjective question %s (qMode=%d)", q.QID, q.QMode)
		}
		answers[q.QID] = q.Answer
	}
	result, err := svc.SubmitExam(ctx, profile, dto.QuizExamSubmitReq{
		Title: paper.Title, Mode: "exam", DurationSec: 600, Answers: answers,
	})
	if err != nil {
		t.Fatalf("submit exam: %v", err)
	}
	if result.TotalCount != 10 || result.CorrectCount != 10 || result.WrongCount != 0 {
		t.Errorf("exam result = total %d correct %d wrong %d", result.TotalCount, result.CorrectCount, result.WrongCount)
	}
	if result.ObjectiveCount != 10 || result.SubjectiveCount != 0 || result.ObjectiveCorrect != 10 {
		t.Errorf("exam split = objective %d/%d subjective %d",
			result.ObjectiveCorrect, result.ObjectiveCount, result.SubjectiveCount)
	}
	if result.Accuracy != 1 {
		t.Errorf("accuracy = %v, want 1", result.Accuracy)
	}
	if len(result.TypeStats) == 0 {
		t.Error("type stats must not be empty")
	}

	subjPaper, err := svc.StartExam(ctx, profile, dto.QuizExamStartReq{
		Title: "真实题库 · 主观卷", Mode: "exam", Bank: "assistant",
		QModes: []int{QuizQModeSubjective}, Count: 5, DurationMin: 30,
	})
	if err != nil {
		t.Fatalf("start subjective exam: %v", err)
	}
	if subjPaper.TotalCount != 5 {
		t.Fatalf("subjective paper = %d questions, want 5", subjPaper.TotalCount)
	}
	ratings := map[string]int{}
	for _, q := range subjPaper.Questions {
		if !qv2IsSubjective(q.QMode, q.TypeStr) {
			t.Errorf("subjective paper contains objective question %s (qMode=%d)", q.QID, q.QMode)
		}
		ratings[q.QID] = FSRSRatingGood
	}
	subjResult, err := svc.SubmitExam(ctx, profile, dto.QuizExamSubmitReq{
		Title: subjPaper.Title, Mode: "exam", DurationSec: 300, SelfRatings: ratings,
	})
	if err != nil {
		t.Fatalf("submit subjective exam: %v", err)
	}
	if subjResult.SubjectiveCount != 5 || subjResult.ObjectiveCount != 0 {
		t.Errorf("subjective split = objective %d subjective %d, want 0/5",
			subjResult.ObjectiveCount, subjResult.SubjectiveCount)
	}
	if subjResult.CorrectCount != 5 || subjResult.AnsweredCount != 5 {
		t.Errorf("subjective result = correct %d answered %d, want 5/5",
			subjResult.CorrectCount, subjResult.AnsweredCount)
	}

	history, err := svc.ListExamHistory(ctx, profile, 10)
	if err != nil {
		t.Fatalf("exam history: %v", err)
	}
	if len(history) != 2 {
		t.Errorf("history rows = %d, want 2", len(history))
	}

	// ── 9b. 年份刷题: a whole year and one unit over the real three-level tree ────────────
	// ── 9b. 年份刷题：整年与单单元，走真实三层目录 ──────────────────────────────────────
	//
	// The workbench sends the year node as subject_id with no chapter for 「整年」, and the
	// unit node as chapter_id for 「分单元」. 2008 is the year pinned here because its 165
	// questions fit under the 300-question paper cap, so "the whole year" is provable rather
	// than clipped: all four of its units must appear in the paper.
	//
	// 工作台「整年」只发年份节点作为 subject_id、不带章节；「分单元」则带上单元节点作为 chapter_id。
	// 这里钉 2008 年，因为它 165 道题在 300 题的卷面上限之内，「整年」因此是可证的而不是被截断的：
	// 它的四个单元必须全部出现在卷面上。

	yearPaper, err := svc.StartExam(ctx, profile, dto.QuizExamStartReq{
		Title: "真实题库 · 2008 年份整卷", Mode: "year", Bank: "practitioner",
		SubjectID: "practitioner:s:year-2008", Count: 300, DurationMin: 240,
	})
	if err != nil {
		t.Fatalf("start whole-year exam: %v", err)
	}
	if yearPaper.TotalCount != 165 || len(yearPaper.Questions) != 165 {
		t.Errorf("whole-year paper = %d/%d questions, want 165/165",
			yearPaper.TotalCount, len(yearPaper.Questions))
	}
	units := map[string]int{}
	for _, q := range yearPaper.Questions {
		if q.BankKey != "practitioner" {
			t.Errorf("whole-year paper contains %s from bank %q", q.QID, q.BankKey)
			break
		}
		units[q.ChapterID]++
	}
	if len(units) != 4 {
		t.Errorf("whole-year paper covers %d units (%v), want all 4", len(units), units)
	}
	for _, unit := range []string{"year-527dc6-15001", "year-527dc6-15002", "year-527dc6-15003", "year-527dc6-15004"} {
		if units[unit] == 0 {
			t.Errorf("whole-year paper is missing unit %s", unit)
		}
	}

	unitPaper, err := svc.StartExam(ctx, profile, dto.QuizExamStartReq{
		Title: "真实题库 · 2008 第四单元", Mode: "year", Bank: "practitioner",
		SubjectID: "practitioner:s:year-2008", ChapterID: "practitioner:c:year-527dc6-15004",
		Count: 300, DurationMin: 120,
	})
	if err != nil {
		t.Fatalf("start unit exam: %v", err)
	}
	if unitPaper.TotalCount != 121 {
		t.Errorf("unit paper = %d questions, want 121", unitPaper.TotalCount)
	}
	for _, q := range unitPaper.Questions {
		if q.ChapterID != "year-527dc6-15004" {
			t.Errorf("unit paper contains %s with chapterId=%q, want year-527dc6-15004", q.QID, q.ChapterID)
			break
		}
	}

	// ── 10. Private note and Markdown export ─────────────────────────────────────────────
	// ── 10. 私人笔记与 Markdown 导出 ──────────────────────────────────────────────────────

	const note = "口诀：釉质最硬，本质次之，牙髓居中。"
	if _, err := svc.UpdateMeta(ctx, profile, dto.QuizMetaReq{
		QID: single.QID, NoteText: qv2StrPtr(note), IsFavorite: qv2BoolPtr(true),
	}); err != nil {
		t.Fatalf("save note: %v", err)
	}
	name, body, err := svc.ExportMarkdown(ctx, profile, "notes")
	if err != nil {
		t.Fatalf("export notes: %v", err)
	}
	if !strings.HasSuffix(name, ".md") || !strings.Contains(name, "notes") {
		t.Errorf("export filename = %q", name)
	}
	if !strings.Contains(body, note) {
		t.Errorf("export body has no private note:\n%s", body)
	}
	if !strings.Contains(body, single.Stem) {
		t.Errorf("export body has no question stem:\n%s", body)
	}
	favName, favBody, err := svc.ExportMarkdown(ctx, profile, "favorite")
	if err != nil {
		t.Fatalf("export favourite: %v", err)
	}
	if !strings.Contains(favName, "favorite") || !strings.Contains(favBody, note) {
		t.Errorf("favourite export = %q\n%s", favName, favBody)
	}

	// ── 11. Bootstrap now reports the progress this test produced ─────────────────────────
	// ── 11. Bootstrap 现在报告本测试产生的进度 ────────────────────────────────────────────

	// One question is left wrong on purpose. The wrong book is a to-do list, not an archive:
	// every question answered wrong earlier in this test was answered correctly afterwards and
	// has therefore already left it, so a fresh wrong answer is what proves the badge works.
	//
	// 刻意留一道题答错。错题本是一张待办清单而不是档案馆：本测试前面答错的每一道题随后都被
	// 答对了，因此早已离开错题本；一条新的错答才是角标仍然有效的证据。
	sticky := qv2RealPick(t, svc, ctx, profile, dto.QuizQueryReq{QModes: []int{QuizQModeSingle}, Limit: 50},
		func(q dto.QuizQuestionDTO) bool {
			return q.QID != single.QID && len(q.Answer) == 1 && len(q.Options) >= 2
		})
	if _, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{
		QID: sticky.QID, Choice: qv2RealOtherLetter(sticky),
	}); err != nil {
		t.Fatalf("leave one question wrong: %v", err)
	}

	after, err := svc.Bootstrap(ctx, profile)
	if err != nil {
		t.Fatalf("bootstrap after: %v", err)
	}
	if after.TotalDone == 0 || after.TotalCorrect == 0 {
		t.Errorf("bootstrap counters = done %d correct %d, want non-zero", after.TotalDone, after.TotalCorrect)
	}
	if after.FavoriteCount != 1 {
		t.Errorf("favourite count = %d, want 1", after.FavoriteCount)
	}
	if after.WrongBookCount == 0 {
		t.Error("the wrong book should hold the questions answered wrong")
	}
	if len(after.Plans) != 1 || after.Plans[0].PlanID != plan.PlanID {
		t.Errorf("bootstrap plans = %+v, want the one plan", after.Plans)
	}

	// ── 12. Behavior stats in analytics & DeletePlan(resetSRS=true) preserves user state ──
	if _, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{
		QID: single.QID, Action: "dont_know", PlanID: plan.PlanID,
	}); err != nil {
		t.Fatalf("dont_know answer on real bank: %v", err)
	}
	if _, err := svc.AdjustSRS(ctx, profile, dto.QuizSRSAdjustReq{
		QID: single.QID, Rating: FSRSRatingHard,
	}); err != nil {
		t.Fatalf("adjust guessed on real bank: %v", err)
	}
	if err := svc.DeletePlan(ctx, profile, plan.PlanID, true); err != nil {
		t.Fatalf("delete real bank plan with resetSRS=true: %v", err)
	}
	stAfterDel, err := svc.qv2LoadState(ctx, profile, single.QID)
	if err != nil || stAfterDel == nil || stAfterDel.DontKnowCount != 1 || stAfterDel.GuessedCount != 1 {
		t.Fatalf("user state & behavior counts must survive DeletePlan(resetSRS=true): %+v err=%v", stAfterDel, err)
	}
}

// qv2RealPick pages through a filter until one question satisfies keep, or fails the test.
//
// qv2RealPick 在一个筛选里翻页，直到有一道题满足 keep；找不到就让测试失败。
func qv2RealPick(t *testing.T, svc *QuizV2Service, ctx context.Context, profile string,
	req dto.QuizQueryReq, keep func(dto.QuizQuestionDTO) bool) dto.QuizQuestionDTO {
	t.Helper()
	req.Limit = 50
	for offset := 0; offset < 500; offset += 50 {
		req.Offset = offset
		page, err := svc.QueryQuestions(ctx, profile, req)
		if err != nil {
			t.Fatalf("pick: %v", err)
		}
		for _, q := range page.Questions {
			if keep(q) {
				return q
			}
		}
		if offset+50 >= page.Total {
			break
		}
	}
	t.Fatalf("no question matched the picker in %+v", req)
	return dto.QuizQuestionDTO{}
}

// qv2RealOtherLetter returns a letter that is present in the options but is not the answer, so
// a wrong submission is guaranteed to be a real option rather than an unparsable string.
//
// qv2RealOtherLetter 返回一个出现在选项里、但不是答案的字母，使错误提交一定是一个真实选项，
// 而不是一个解析不出来的字符串。
func qv2RealOtherLetter(q dto.QuizQuestionDTO) string {
	answer := qv2Letters(q.Answer)
	for _, opt := range q.Options {
		if !strings.Contains(answer, opt.Key) {
			return opt.Key
		}
	}
	return "Z"
}

// qv2RealReverse reverses the letters of an answer, which is the order-insensitivity check.
//
// qv2RealReverse 反转答案的字母顺序，这正是顺序无关性的检查。
func qv2RealReverse(answer string) string {
	runes := []rune(strings.TrimSpace(answer))
	for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
		runes[i], runes[j] = runes[j], runes[i]
	}
	return string(runes)
}

// TestQuizV2RealBankTreeIDsQueryQuestions is the regression for the shipped defect where every
// 章节刷题 entry answered `{"total":0,"questions":[]}`.
//
// The workbench sends the tree's node ids (kaoyan:c:66002, school:s:15), while quiz_questions
// stores only the value (66002, 15). Nothing in the fixtures could catch that: they use bare ids
// on both sides. This test walks the real tree of all three banks and asks for questions the way
// the browser does, so a future rename of the node-id shape fails here instead of in production.
//
// TestQuizV2RealBankTreeIDsQueryQuestions 是「章节刷题全三库返回 0 题」这一线上缺陷的回归。
//
// 工作台发的是目录节点 id（kaoyan:c:66002、school:s:15），而 quiz_questions 只存值（66002、15）。
// 夹具抓不到这件事：它两边都用裸 id。这个测试走完三个库的真实目录，按浏览器的方式取题，
// 因此将来节点 id 的形状再变，会在这里失败而不是在线上。
func TestQuizV2RealBankTreeIDsQueryQuestions(t *testing.T) {
	if _, err := os.Stat(qv2RealBankPath); err != nil {
		t.Skipf("real bank not present at %s: %v", qv2RealBankPath, err)
	}
	dir := t.TempDir()
	svc := NewQuizV2Service(&config.BlogConfig{
		QuizBankPath:   qv2RealBankPath,
		QuizUserDBPath: filepath.Join(dir, "quiz-user.sqlite3"),
	}, "real-bank-sign-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	const profile = "real-bank-tree-ids"

	// ── 1. Every bank: the first chapter of the first subject must return its questions ────
	// ── 1. 每个库：第一个学科的第一个章节必须取到题 ──────────────────────────────────────
	for _, bankKey := range []string{"kaoyan", "school", "assistant"} {
		tree, err := svc.GetTree(ctx, profile, bankKey)
		if err != nil {
			t.Fatalf("tree %s: %v", bankKey, err)
		}
		if len(tree.Nodes) == 0 || len(tree.Nodes[0].Children) == 0 {
			t.Fatalf("tree %s has no two-level node to open", bankKey)
		}
		subject := tree.Nodes[0]
		chapter := subject.Children[0]

		// The exact request the workbench builds in openNode().
		page, err := svc.QueryQuestions(ctx, profile, dto.QuizQueryReq{
			Mode:      "chapter",
			Bank:      bankKey,
			SubjectID: subject.NodeID,
			ChapterID: chapter.NodeID,
			Limit:     50,
		})
		if err != nil {
			t.Fatalf("query %s %s/%s: %v", bankKey, subject.NodeID, chapter.NodeID, err)
		}
		if page.Total == 0 || len(page.Questions) == 0 {
			t.Errorf("chapter %s/%s returned total=%d questions=%d, want non-empty",
				subject.NodeID, chapter.NodeID, page.Total, len(page.Questions))
			continue
		}
		if page.Total != chapter.QuestionCount {
			t.Errorf("chapter %s total=%d, tree says %d", chapter.NodeID, page.Total, chapter.QuestionCount)
		}
		for _, q := range page.Questions {
			if q.ChapterID != qv2ScopeID(chapter.NodeID) {
				t.Errorf("chapter %s returned %s with chapterId=%q", chapter.NodeID, q.QID, q.ChapterID)
				break
			}
		}

		// A subject node on its own must cover all of its chapters.
		bySubject, err := svc.QueryQuestions(ctx, profile, dto.QuizQueryReq{
			Mode: "chapter", Bank: bankKey, SubjectID: subject.NodeID, Limit: 50,
		})
		if err != nil {
			t.Fatalf("query subject %s: %v", subject.NodeID, err)
		}
		if bySubject.Total != subject.QuestionCount {
			t.Errorf("subject %s total=%d, tree says %d", subject.NodeID, bySubject.Total, subject.QuestionCount)
		}
	}

	// ── 2. The three ids the QA report named, pinned by hand ──────────────────────────────
	// ── 2. QA 报告点名的三个 id，手工钉住 ────────────────────────────────────────────────
	pinned := []struct {
		bank      string
		chapterID string
		want      int
	}{
		{"kaoyan", "kaoyan:c:66002", 121},
		{"school", "school:c:15001", 23},
		{"assistant", "assistant:c:7001", 191},
	}
	for _, p := range pinned {
		page, err := svc.QueryQuestions(ctx, profile, dto.QuizQueryReq{
			Mode: "chapter", Bank: p.bank, ChapterID: p.chapterID, Limit: 5,
		})
		if err != nil {
			t.Fatalf("pinned query %s: %v", p.chapterID, err)
		}
		if page.Total != p.want {
			t.Errorf("%s total=%d, want %d", p.chapterID, page.Total, p.want)
		}
		if len(page.Questions) == 0 {
			t.Errorf("%s returned no questions", p.chapterID)
		}
	}

	// ── 3. A plan scope built from node ids estimates the subject, not the whole bank ─────
	// ── 3. 用节点 id 建的计划范围预估的是学科，而不是整库 ────────────────────────────────
	subjectScope, err := svc.EstimatePlanScope(ctx, dto.QuizPlanScope{
		Subjects: []string{"kaoyan:s:66"},
	}, nil, nil)
	if err != nil {
		t.Fatalf("estimate subject node: %v", err)
	}
	if subjectScope != 328 {
		t.Errorf("estimate {subjects:[kaoyan:s:66]} = %d, want 328", subjectScope)
	}
	chapterScope, err := svc.EstimatePlanScope(ctx, dto.QuizPlanScope{
		Chapters: []string{"kaoyan:c:66002"},
	}, nil, nil)
	if err != nil {
		t.Fatalf("estimate chapter node: %v", err)
	}
	if chapterScope != 121 {
		t.Errorf("estimate {chapters:[kaoyan:c:66002]} = %d, want 121", chapterScope)
	}
	// The buggy client sent the whole bank together with the subject; the server must still
	// count the union exactly (2550 here) rather than silently dropping the subject.
	union, err := svc.EstimatePlanScope(ctx, dto.QuizPlanScope{
		Banks: []string{"kaoyan"}, Subjects: []string{"kaoyan:s:66"},
	}, nil, nil)
	if err != nil {
		t.Fatalf("estimate union: %v", err)
	}
	if union != 2550 {
		t.Errorf("estimate union = %d, want the whole kaoyan bank 2550", union)
	}

	// ── 4. A plan saved with node ids queues real questions ──────────────────────────────
	// ── 4. 用节点 id 保存的计划必须能排出真题队列 ────────────────────────────────────────
	plan, err := svc.UpsertPlan(ctx, profile, dto.QuizPlanUpsertReq{
		Name:        "节点 id 计划",
		Scope:       dto.QuizPlanScope{Subjects: []string{"kaoyan:s:66"}},
		QModes:      []int{1, 2, 3, 4},
		DailyNew:    10,
		DailyReview: 10,
		SetActive:   true,
	})
	if err != nil {
		t.Fatalf("upsert node-id plan: %v", err)
	}
	if plan.TotalInScope != 328 {
		t.Errorf("plan totalInScope = %d, want 328", plan.TotalInScope)
	}
	queue, err := svc.GetPlanQueue(ctx, profile, plan.PlanID)
	if err != nil {
		t.Fatalf("node-id plan queue: %v", err)
	}
	if queue.NewCount == 0 || len(queue.Questions) == 0 {
		t.Errorf("node-id plan queue is empty: new=%d questions=%d", queue.NewCount, len(queue.Questions))
	}

	// ── 5. 院校真题整卷: a school node plus a year node must assemble a paper ──────────────
	// ── 5. 院校真题整卷：院校节点加年份节点必须能组出卷子 ────────────────────────────────
	paper, err := svc.StartExam(ctx, profile, dto.QuizExamStartReq{
		Title: "院校真题整卷", Mode: "school", Bank: "school",
		SubjectID: "school:s:15", ChapterID: "school:c:15001",
		QModes: []int{QuizQModeSingle, QuizQModeMulti, QuizQModeJudge},
		Count:  0, DurationMin: 120,
	})
	if err != nil {
		t.Fatalf("start school exam: %v", err)
	}
	if paper.TotalCount == 0 || len(paper.Questions) == 0 {
		t.Errorf("school paper is empty: total=%d questions=%d", paper.TotalCount, len(paper.Questions))
	}
	for _, q := range paper.Questions {
		if q.ChapterID != "15001" {
			t.Errorf("school paper contains %s with chapterId=%q, want 15001", q.QID, q.ChapterID)
			break
		}
		if qv2IsSubjective(q.QMode, q.TypeStr) {
			t.Errorf("school paper contains subjective question %s", q.QID)
			break
		}
	}
}

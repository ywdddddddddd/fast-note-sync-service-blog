package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gosqlite "github.com/glebarez/sqlite"
	"github.com/haierkeys/fast-note-sync-service/internal/config"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"go.uber.org/zap"
)

func qv2BuildGuestTestBank(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open(gosqlite.DriverName, qv2DSN(path, "journal_mode(WAL)", "busy_timeout(5000)"))
	if err != nil {
		t.Fatalf("open guest test bank: %v", err)
	}
	defer db.Close()
	for _, stmt := range qv2TestBankSchema {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("create guest bank schema: %v", err)
		}
	}
	for _, stmt := range []string{
		`CREATE INDEX idx_q_chapter ON quiz_questions(bank_key, chapter_id, sort_order)`,
		`CREATE INDEX idx_q_group ON quiz_questions(group_key, group_seq)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("create guest bank index: %v", err)
		}
	}

	banks := [][]any{
		{"kaoyan", "口腔考研", 1, 16, "学科", "章节"},
		{"practitioner", "执业医师", 2, 2, "学科", "章节"},
		{"school", "院校真题", 3, 2, "学科", "章节"},
		{"final", "期末题库", 4, 1, "学科", "章节"},
	}
	for _, b := range banks {
		if _, err := db.Exec(`INSERT INTO quiz_banks (bank_key, name, sort_order, question_count, subject_label, chapter_label)
			VALUES (?, ?, ?, ?, ?, ?)`, b...); err != nil {
			t.Fatalf("insert bank: %v", err)
		}
	}

	nodes := [][]any{
		{"kaoyan:s:S1", "kaoyan", "", 1, "牙周病学", 1, 12, "S1"},
		{"kaoyan:c:C1", "kaoyan", "kaoyan:s:S1", 2, "第一章 分类", 1, 8, "C1"},
		{"kaoyan:c:C2", "kaoyan", "kaoyan:s:S1", 2, "第二章 病例", 2, 4, "C2"},
		{"kaoyan:s:S2", "kaoyan", "", 1, "口腔修复学", 2, 4, "S2"},
		{"kaoyan:c:C3", "kaoyan", "kaoyan:s:S2", 2, "第三章 主观", 1, 4, "C3"},
	}
	for _, n := range nodes {
		if _, err := db.Exec(`INSERT INTO quiz_nodes
			(node_id, bank_key, parent_id, level, title, sort_order, question_count, identity_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, n...); err != nil {
			t.Fatalf("insert node: %v", err)
		}
	}

	groups := [][]any{
		{"k-g1", "kaoyan", "C1", "A3A4", "患者女，42岁，刷牙出血3年。", `[]`, 1},
		{"k-big", "kaoyan", "C2", "A3A4", "超长共用题干。", `[]`, 1},
	}
	for _, g := range groups {
		if _, err := db.Exec(`INSERT INTO quiz_groups
			(group_key, bank_key, chapter_id, group_type, shared_stem, shared_options_json, sort_order)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, g...); err != nil {
			t.Fatalf("insert group: %v", err)
		}
	}

	insert := func(bank string, q qv2TestQuestion) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO quiz_questions
			(qid, raw_id, bank_key, subject_id, subject_name, chapter_id, chapter_name, sort_order,
			 q_mode, type_str, group_key, group_seq, stem, options_json, answer, explanation,
			 restore_text, outline_text, difficulty, exam_year, school_name, dup_fingerprint,
			 dup_school_count, dup_schools_json)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			q.QID, q.RawID, bank, q.SubjectID, q.SubjectName, q.ChapterID, q.ChapterName, q.SortOrder,
			q.QMode, q.TypeStr, q.GroupKey, q.GroupSeq, q.Stem, q.OptionsJSON, q.Answer,
			q.Explanation, q.RestoreText, q.OutlineText, q.Difficulty, q.ExamYear, q.SchoolName,
			"", q.DupSchoolCount, q.DupSchoolsJSON); err != nil {
			t.Fatalf("insert question %s: %v", q.QID, err)
		}
	}

	optsAB := `[{"key":"A","text":"甲"},{"key":"B","text":"乙"},{"key":"C","text":"丙"}]`
	// C1：含重复 sort_order 测试 qid 稳定打破平手 + 跨页 A3/A4 组 k-g1（4 题）
	insert("kaoyan", qv2TestQuestion{
		QID: "kaoyan:q1", RawID: "1", SubjectID: "S1", SubjectName: "牙周病学",
		ChapterID: "C1", ChapterName: "第一章 分类", SortOrder: 1, QMode: QuizQModeSingle, TypeStr: "A1型题",
		Stem: "2018年牙周病新分类中III期牙周炎的特征是？", OptionsJSON: optsAB,
		Answer: "A", Explanation: "依据2018年牙周病新分类标准。", RestoreText: "2018年分期", OutlineText: "牙周分期",
		Difficulty: 2, ExamYear: "2023", SchoolName: "四川大学", DupSchoolCount: 3,
		DupSchoolsJSON: `["四川大学","北京大学","上海交通大学"]`,
	})
	insert("kaoyan", qv2TestQuestion{
		QID: "kaoyan:q2a", RawID: "2a", SubjectID: "S1", SubjectName: "牙周病学",
		ChapterID: "C1", ChapterName: "第一章 分类", SortOrder: 2, QMode: QuizQModeSingle, TypeStr: "A1型题",
		Stem: "平手测试 A", OptionsJSON: optsAB, Answer: "B", Difficulty: 2,
		ExamYear: "2021", SchoolName: "中山大学", DupSchoolsJSON: `["中山大学"]`,
	})
	insert("kaoyan", qv2TestQuestion{
		QID: "kaoyan:q2b", RawID: "2b", SubjectID: "S1", SubjectName: "牙周病学",
		ChapterID: "C1", ChapterName: "第一章 分类", SortOrder: 2, QMode: QuizQModeSingle, TypeStr: "A1型题",
		Stem: "平手测试 B", OptionsJSON: optsAB, Answer: "A", Difficulty: 3,
	})
	for i := 1; i <= 4; i++ {
		insert("kaoyan", qv2TestQuestion{
			QID: fmt.Sprintf("kaoyan:g1-%d", i), RawID: fmt.Sprintf("g1-%d", i),
			SubjectID: "S1", SubjectName: "牙周病学", ChapterID: "C1", ChapterName: "第一章 分类",
			SortOrder: 10 + i, QMode: QuizQModeSingle, TypeStr: "A3/A4型题",
			GroupKey: "k-g1", GroupSeq: i, Stem: fmt.Sprintf("病例串第%d题", i),
			OptionsJSON: optsAB, Answer: "A", Difficulty: 2,
			ExamYear: "2022", SchoolName: "武汉大学", DupSchoolsJSON: `["武汉大学"]`,
		})
	}
	insert("kaoyan", qv2TestQuestion{
		QID: "kaoyan:q9", RawID: "9", SubjectID: "S1", SubjectName: "牙周病学",
		ChapterID: "C1", ChapterName: "第一章 分类", SortOrder: 20, QMode: QuizQModeSingle, TypeStr: "A1型题",
		Stem: "C1 末尾题", OptionsJSON: optsAB, Answer: "C", Difficulty: 2,
	})

	// C2：超长组 k-big（12 题），用于验证软上限 size+8 不丢不重
	for i := 1; i <= 12; i++ {
		insert("kaoyan", qv2TestQuestion{
			QID: fmt.Sprintf("kaoyan:big-%02d", i), RawID: fmt.Sprintf("big-%02d", i),
			SubjectID: "S1", SubjectName: "牙周病学", ChapterID: "C2", ChapterName: "第二章 病例",
			SortOrder: i, QMode: QuizQModeSingle, TypeStr: "A3/A4型题",
			GroupKey: "k-big", GroupSeq: i, Stem: fmt.Sprintf("长组第%d题", i),
			OptionsJSON: optsAB, Answer: "A", Difficulty: 2,
		})
	}

	// C3：主观题
	insert("kaoyan", qv2TestQuestion{
		QID: "kaoyan:subj1", RawID: "subj1", SubjectID: "S2", SubjectName: "口腔修复学",
		ChapterID: "C3", ChapterName: "第三章 主观", SortOrder: 1, QMode: QuizQModeSubjective, TypeStr: "名词解释",
		Stem: "龈沟", Answer: "游离龈与牙面之间的环形间隙。", Difficulty: 3,
	})

	// practitioner 公开题
	insert("practitioner", qv2TestQuestion{
		QID: "practitioner:p1", RawID: "p1", SubjectID: "PS1", SubjectName: "口内",
		ChapterID: "PC1", ChapterName: "第一章", SortOrder: 1, QMode: QuizQModeSingle, TypeStr: "A1型题",
		Stem: "执医题 1", OptionsJSON: optsAB, Answer: "A", Difficulty: 2,
		ExamYear: "2020", SchoolName: "执医模拟", DupSchoolsJSON: `["某校"]`,
	})
	insert("practitioner", qv2TestQuestion{
		QID: "practitioner:p2", RawID: "p2", SubjectID: "PS1", SubjectName: "口内",
		ChapterID: "PC1", ChapterName: "第一章", SortOrder: 2, QMode: QuizQModeSingle, TypeStr: "A1型题",
		Stem: "执医题 2", OptionsJSON: optsAB, Answer: "B", Difficulty: 2,
	})

	// 受限题库 school / final
	insert("school", qv2TestQuestion{
		QID: "school:s1", RawID: "s1", SubjectID: "SS1", SubjectName: "私密",
		ChapterID: "SC1", ChapterName: "私密章", SortOrder: 1, QMode: QuizQModeSingle, TypeStr: "A1型题",
		Stem: "院校真题 1", OptionsJSON: optsAB, Answer: "A", Difficulty: 2,
		ExamYear: "2024", SchoolName: "四川大学",
	})
	insert("school", qv2TestQuestion{
		QID: "school:s2", RawID: "s2", SubjectID: "SS1", SubjectName: "私密",
		ChapterID: "SC1", ChapterName: "私密章", SortOrder: 2, QMode: QuizQModeSingle, TypeStr: "A1型题",
		Stem: "院校真题 2", OptionsJSON: optsAB, Answer: "B", Difficulty: 2,
	})
	insert("final", qv2TestQuestion{
		QID: "final:f1", RawID: "f1", SubjectID: "FS1", SubjectName: "期末",
		ChapterID: "FC1", ChapterName: "期末章", SortOrder: 1, QMode: QuizQModeSingle, TypeStr: "A1型题",
		Stem: "期末题 1", OptionsJSON: optsAB, Answer: "A", Difficulty: 2,
	})
}

func newGuestTestService(t *testing.T, withUserDB bool) (*QuizV2Service, string) {
	t.Helper()
	dir := t.TempDir()
	bankPath := filepath.Join(dir, "quiz-bank.sqlite3")
	qv2BuildGuestTestBank(t, bankPath)
	cfg := &config.BlogConfig{
		QuizBankPath:   bankPath,
		QuizUserDBPath: filepath.Join(dir, "quiz-user.sqlite3"),
	}
	var svc *QuizV2Service
	if withUserDB {
		svc = NewQuizV2Service(cfg, "guest-test-secret", zap.NewNop())
	} else {
		// 刻意不初始化 userDB，并注入 userErr，验证 Guest* 方法零用户库接触。
		svc = &QuizV2Service{
			cfg:     cfg,
			logger:  zap.NewNop(),
			userDB:  nil,
			userErr: errors.New("forbidden: guest must never touch userDB"),
		}
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc, bankPath
}

func TestQuizV2GuestWhitelistAndZeroUserDB(t *testing.T) {
	svc, _ := newGuestTestService(t, false)
	ctx := context.Background()

	if !IsQuizGuestAllowedBank("kaoyan") || !IsQuizGuestAllowedBank("practitioner") {
		t.Fatal("expected kaoyan and practitioner to be allowed")
	}
	for _, bad := range []string{"school", "final", "attending", "assistant", "custom:abc", ""} {
		if IsQuizGuestAllowedBank(bad) {
			t.Fatalf("bank %q must not be allowed", bad)
		}
		if _, err := svc.GuestQueue(ctx, bad, "", "", 10, nil); !errors.Is(err, ErrGuestForbidden) {
			t.Fatalf("GuestQueue(%q) err = %v, want ErrGuestForbidden", bad, err)
		}
		if _, err := svc.GuestGetTree(ctx, bad); !errors.Is(err, ErrGuestForbidden) {
			t.Fatalf("GuestGetTree(%q) err = %v, want ErrGuestForbidden", bad, err)
		}
		if _, err := svc.GuestGetFacets(ctx, bad, "", ""); !errors.Is(err, ErrGuestForbidden) {
			t.Fatalf("GuestGetFacets(%q) err = %v, want ErrGuestForbidden", bad, err)
		}
	}

	// 真实 bank_key 硬校验：qid 属于 school / final 必须拒绝
	for _, restrictedQID := range []string{"school:s1", "final:f1"} {
		if _, err := svc.GuestEvalAnswer(ctx, dto.QuizGuestEvalReq{
			QID:    restrictedQID,
			Choice: "A",
		}); !errors.Is(err, ErrGuestForbidden) {
			t.Fatalf("GuestEvalAnswer(%q) err = %v, want ErrGuestForbidden", restrictedQID, err)
		}
	}

	// GuestFetchCards 严格过滤非白名单 qid，保留合法顺序并剥离结构化年份/院校
	cards, err := svc.GuestFetchCards(ctx, []string{"school:s1", "kaoyan:q1", "final:f1", "missing:1", "practitioner:p1", "kaoyan:q1"})
	if err != nil {
		t.Fatalf("GuestFetchCards: %v", err)
	}
	if len(cards) != 2 || cards[0].QID != "kaoyan:q1" || cards[1].QID != "practitioner:p1" {
		t.Fatalf("GuestFetchCards got %+v, want [kaoyan:q1, practitioner:p1]", cards)
	}
	if cards[0].ExamYear != "" || cards[0].SchoolName != "" || len(cards[0].DupSchools) != 0 || cards[0].DupSchools == nil {
		t.Fatalf("structured fields not stripped: year=%q school=%q dup=%#v",
			cards[0].ExamYear, cards[0].SchoolName, cards[0].DupSchools)
	}
	if !strings.Contains(cards[0].Stem, "2018年牙周病新分类") || !strings.Contains(cards[0].Explanation, "2018年牙周病新分类") {
		t.Fatalf("stem/explanation year text was wrongly altered: %q / %q", cards[0].Stem, cards[0].Explanation)
	}

	// userDB == nil 时全流程只读/无状态方法均应成功
	tree, err := svc.GuestGetTree(ctx, "kaoyan")
	if err != nil {
		t.Fatalf("GuestGetTree: %v", err)
	}
	if tree.Bank != "kaoyan" || tree.Name != "口腔考研" || len(tree.Nodes) != 2 {
		t.Fatalf("unexpected tree: %+v", tree)
	}
	facets, err := svc.GuestGetFacets(ctx, "kaoyan", "", "")
	if err != nil {
		t.Fatalf("GuestGetFacets: %v", err)
	}
	if facets.Years == nil || len(facets.Years) != 0 {
		t.Fatalf("facets.Years must be non-nil empty slice, got %#v", facets.Years)
	}
	if len(facets.Subjects) == 0 || len(facets.Chapters) == 0 || len(facets.Types) == 0 {
		t.Fatalf("unexpected empty facets: %+v", facets)
	}
	evalResp, err := svc.GuestEvalAnswer(ctx, dto.QuizGuestEvalReq{
		QID:    "kaoyan:q1",
		Choice: "A",
		Mode:   "chapter",
	})
	if err != nil {
		t.Fatalf("GuestEvalAnswer: %v", err)
	}
	if !evalResp.Correct || evalResp.Bank != "kaoyan" || !evalResp.IsNewLearned || evalResp.NextIntervalLabel == "" {
		t.Fatalf("unexpected evalResp: %+v", evalResp)
	}
}

func TestQuizV2GuestQueuePaginationAndGroupIntegrity(t *testing.T) {
	svc, _ := newGuestTestService(t, false)
	ctx := context.Background()

	// C1 共 8 题：[q1, q2a, q2b, g1-1, g1-2, g1-3, g1-4, q9]
	// size=4 会在 g1-1 处截断，应自动补齐 g1-2/3/4（不腰斩 A3/A4）
	p1, err := svc.GuestQueue(ctx, "kaoyan", "C1", "", 4, nil)
	if err != nil {
		t.Fatalf("GuestQueue p1: %v", err)
	}
	if len(p1.Questions) != 7 || !p1.HasMore || p1.NextCursor == "" {
		t.Fatalf("p1 len=%d hasMore=%v cursor=%q, want len=7 hasMore=true",
			len(p1.Questions), p1.HasMore, p1.NextCursor)
	}
	wantP1 := []string{"kaoyan:q1", "kaoyan:q2a", "kaoyan:q2b", "kaoyan:g1-1", "kaoyan:g1-2", "kaoyan:g1-3", "kaoyan:g1-4"}
	for i, w := range wantP1 {
		if p1.Questions[i].QID != w {
			t.Fatalf("p1[%d]=%s want %s", i, p1.Questions[i].QID, w)
		}
		if p1.Questions[i].ExamYear != "" || p1.Questions[i].SchoolName != "" || len(p1.Questions[i].DupSchools) != 0 {
			t.Fatalf("p1[%d] metadata leaked: %+v", i, p1.Questions[i])
		}
	}
	if !strings.Contains(p1.Questions[0].Stem, "2018年牙周病新分类") || p1.Questions[0].Answer != "A" {
		t.Fatalf("p1[0] lost content or answer: %+v", p1.Questions[0])
	}

	p2, err := svc.GuestQueue(ctx, "kaoyan", "C1", p1.NextCursor, 4, nil)
	if err != nil {
		t.Fatalf("GuestQueue p2: %v", err)
	}
	if len(p2.Questions) != 1 || p2.Questions[0].QID != "kaoyan:q9" || p2.HasMore {
		t.Fatalf("p2 unexpected: %+v", p2)
	}

	// C2 超长组 k-big 共 12 题，size=2 软上限 10；连续分页应无重无漏收齐 12 题
	seen := map[string]int{}
	cursor := ""
	var sizes []int
	for page := 0; page < 5; page++ {
		r, qerr := svc.GuestQueue(ctx, "kaoyan", "C2", cursor, 2, nil)
		if qerr != nil {
			t.Fatalf("GuestQueue C2 page %d: %v", page, qerr)
		}
		sizes = append(sizes, len(r.Questions))
		for _, q := range r.Questions {
			seen[q.QID]++
		}
		cursor = r.NextCursor
		if !r.HasMore {
			break
		}
	}
	if len(seen) != 12 || sizes[0] != 10 || sizes[1] != 2 {
		t.Fatalf("C2 pagination mismatch: unique=%d sizes=%v seen=%v", len(seen), sizes, seen)
	}
	for qid, cnt := range seen {
		if cnt != 1 {
			t.Fatalf("duplicate qid %s count=%d", qid, cnt)
		}
	}

	// exclude 过滤
	ex, err := svc.GuestQueue(ctx, "kaoyan", "C1", "", 3, []string{"kaoyan:q1", "kaoyan:q2a"})
	if err != nil {
		t.Fatalf("GuestQueue exclude: %v", err)
	}
	if ex.Questions[0].QID != "kaoyan:q2b" {
		t.Fatalf("exclude failed, first qid=%s want kaoyan:q2b", ex.Questions[0].QID)
	}
	// 非法游标应报错
	if _, err := svc.GuestQueue(ctx, "kaoyan", "", "%%%invalid%%%", 10, nil); err == nil {
		t.Fatal("expected error for malformed cursor")
	}
}

func TestQuizV2GuestEvalMatchesSubmitAnswer(t *testing.T) {
	svc, _ := newGuestTestService(t, true)
	ctx := context.Background()
	const profile = "parity-profile"

	fuzzOff := false
	quickOn := true
	refresh := 2
	if err := svc.SavePrefs(ctx, profile, dto.QuizUserPrefs{
		RefreshHour:            &refresh,
		Timezone:               "Asia/Shanghai",
		RTarget:                0.90,
		FuzzEnabled:            &fuzzOff,
		QuickSlashEnabled:      &quickOn,
		MasterStreakAfterWrong: 4,
	}); err != nil {
		t.Fatalf("SavePrefs: %v", err)
	}
	guestPrefs := &dto.QuizGuestEvalPrefsDTO{
		RefreshHour:            &refresh,
		Timezone:               "Asia/Shanghai",
		RTarget:                0.90,
		FuzzEnabled:            &fuzzOff,
		QuickSlashEnabled:      true,
		MasterStreakAfterWrong: 4,
	}

	assertMatch := func(name string, sub *dto.QuizAnswerResp, gst *dto.QuizGuestEvalResp) {
		t.Helper()
		if sub.Correct != gst.Correct || sub.QuickSlashed != gst.QuickSlashed ||
			sub.NeedsRating != gst.NeedsRating || sub.FlashbackRejected != gst.FlashbackRejected ||
			sub.FlashbackCapReached != gst.FlashbackCapReached {
			t.Fatalf("%s verdict mismatch: sub=(correct=%v qs=%v nr=%v fbr=%v) guest=(correct=%v qs=%v nr=%v fbr=%v)",
				name, sub.Correct, sub.QuickSlashed, sub.NeedsRating, sub.FlashbackRejected,
				gst.Correct, gst.QuickSlashed, gst.NeedsRating, gst.FlashbackRejected)
		}
		if sub.SRS == nil {
			return
		}
		if sub.SRS.State != gst.NextCard.State ||
			sub.SRS.Stability != gst.NextCard.Stability ||
			sub.SRS.Difficulty != gst.NextCard.Difficulty ||
			sub.SRS.Reps != gst.NextCard.Reps ||
			sub.SRS.Lapses != gst.NextCard.Lapses ||
			sub.SRS.LastInterval != gst.NextCard.LastInterval ||
			sub.SRS.Grade != gst.NextCard.Grade ||
			math.Abs(float64(sub.SRS.DueAt-gst.NextCard.DueAt)) > 1 {
			t.Fatalf("%s SRS mismatch:\n  sub  =%+v\n  guest=%+v", name, sub.SRS, gst.NextCard)
		}
	}

	// 1. 首学客观答对
	sub1, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{
		QID: "kaoyan:q1", Choice: "A", Mode: "chapter", ElapsedMs: 8000,
	})
	if err != nil {
		t.Fatalf("SubmitAnswer first right: %v", err)
	}
	gst1, err := svc.GuestEvalAnswer(ctx, dto.QuizGuestEvalReq{
		QID: "kaoyan:q1", Choice: "A", Mode: "chapter", ElapsedMs: 8000, Prefs: guestPrefs,
	})
	if err != nil {
		t.Fatalf("GuestEvalAnswer first right: %v", err)
	}
	assertMatch("first-right", sub1, gst1)

	// 2. 接着做一次复习（答错）
	sub2, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{
		QID: "kaoyan:q1", Choice: "B", Mode: "chapter", ElapsedMs: 9000,
	})
	if err != nil {
		t.Fatalf("SubmitAnswer review wrong: %v", err)
	}
	gst2, err := svc.GuestEvalAnswer(ctx, dto.QuizGuestEvalReq{
		QID: "kaoyan:q1", Choice: "B", Mode: "chapter", ElapsedMs: 9000,
		Card: &gst1.NextCard, State: &gst1.NextState, Prefs: guestPrefs,
	})
	if err != nil {
		t.Fatalf("GuestEvalAnswer review wrong: %v", err)
	}
	assertMatch("review-wrong", sub2, gst2)

	// 3. 同日回闪（答对）
	sub3, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{
		QID: "kaoyan:q1", Choice: "A", Mode: "chapter", IsFlashback: true, FlashbackSeq: 1, ElapsedMs: 6000,
	})
	if err != nil {
		t.Fatalf("SubmitAnswer flashback: %v", err)
	}
	gst3, err := svc.GuestEvalAnswer(ctx, dto.QuizGuestEvalReq{
		QID: "kaoyan:q1", Choice: "A", Mode: "chapter", IsFlashback: true, FlashbackSeq: 1, ElapsedMs: 6000,
		Card: &gst2.NextCard, State: &gst2.NextState, Prefs: guestPrefs,
	})
	if err != nil {
		t.Fatalf("GuestEvalAnswer flashback: %v", err)
	}
	assertMatch("flashback", sub3, gst3)

	// 4. 回闪序号错误被拒
	subBadSeq, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{
		QID: "kaoyan:q1", Choice: "A", Mode: "chapter", IsFlashback: true, FlashbackSeq: 99, ElapsedMs: 6000,
	})
	if err != nil {
		t.Fatalf("SubmitAnswer bad seq: %v", err)
	}
	gstBadSeq, err := svc.GuestEvalAnswer(ctx, dto.QuizGuestEvalReq{
		QID: "kaoyan:q1", Choice: "A", Mode: "chapter", IsFlashback: true, FlashbackSeq: 99, ElapsedMs: 6000,
		Card: &gst3.NextCard, State: &gst3.NextState, Prefs: guestPrefs,
	})
	if err != nil {
		t.Fatalf("GuestEvalAnswer bad seq: %v", err)
	}
	assertMatch("flashback-bad-seq", subBadSeq, gstBadSeq)
	if !gstBadSeq.FlashbackRejected {
		t.Fatal("expected flashback rejection for wrong seq")
	}

	// 5. 快斩（首次无卡客观对 2.5s）
	subQS, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{
		QID: "kaoyan:q2a", Choice: "B", Mode: "chapter", ElapsedMs: 2500,
	})
	if err != nil {
		t.Fatalf("SubmitAnswer quick slash: %v", err)
	}
	gstQS, err := svc.GuestEvalAnswer(ctx, dto.QuizGuestEvalReq{
		QID: "kaoyan:q2a", Choice: "B", Mode: "chapter", ElapsedMs: 2500, Prefs: guestPrefs,
	})
	if err != nil {
		t.Fatalf("GuestEvalAnswer quick slash: %v", err)
	}
	assertMatch("quick-slash", subQS, gstQS)
	if !gstQS.QuickSlashed || gstQS.NextCard.Stability != fsrs5MaxS {
		t.Fatalf("expected quick slash graduation, got %+v", gstQS)
	}

	// 6. 主观题未评分 NeedsRating
	subNR, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{
		QID: "kaoyan:subj1", Mode: "chapter",
	})
	if err != nil {
		t.Fatalf("SubmitAnswer needs rating: %v", err)
	}
	gstNR, err := svc.GuestEvalAnswer(ctx, dto.QuizGuestEvalReq{
		QID: "kaoyan:subj1", Mode: "chapter", Prefs: guestPrefs,
	})
	if err != nil {
		t.Fatalf("GuestEvalAnswer needs rating: %v", err)
	}
	assertMatch("subjective-needs-rating", subNR, gstNR)
}

func TestQuizV2GuestSanitizeInputs(t *testing.T) {
	svc, _ := newGuestTestService(t, false)
	ctx := context.Background()

	badRefresh := 99
	card := &dto.QuizGuestCardDTO{
		State:              99,
		Stability:          math.NaN(),
		Difficulty:         math.Inf(1),
		Reps:               -5,
		Lapses:             9999999,
		DueAt:              -100,
		LastReviewAt:       math.MaxInt64,
		DayReps:            99999,
		DayYmd:             "not-a-date",
		FuzzPct:            math.Inf(-1),
		LastR:              999.0,
		LastH:              math.NaN(),
		DayStreak:          999,
		DayDDrop:           math.Inf(1),
		FlashbackSeq:       999,
		StabilityBeforeDay: math.Inf(1),
	}
	st := &dto.QuizGuestStateDTO{
		QID:          "school:forged",
		Status:       99,
		AttemptCount: -10,
		WrongCount:   9999999,
		IsDup:        5,
	}
	prefs := &dto.QuizGuestEvalPrefsDTO{
		RefreshHour:            &badRefresh,
		Timezone:               "Mars/Olympus",
		RTarget:                math.NaN(),
		MasterStreakAfterWrong: 99,
	}

	sanCard, sanDay := qv2SanitizeGuestCard(card)
	if math.IsNaN(sanCard.Stability) || sanCard.Stability != 0 ||
		sanCard.Difficulty != 5.0 || sanCard.Reps != 0 || sanCard.Lapses != qv2GuestMaxCounter ||
		sanCard.FuzzPct != 0 || sanCard.LastR != 10 || sanCard.LastH != 0 ||
		sanCard.DayYmd != "" || sanDay.DayStreak != 10 || sanDay.FlashbackSeq != 100 || sanDay.DayDDrop != 0 {
		t.Fatalf("card sanitization failed: card=%+v day=%+v", sanCard, sanDay)
	}
	sanPrefs := qv2SanitizeGuestPrefs(prefs)
	if sanPrefs.RefreshHour != 23 || sanPrefs.Timezone != "" || sanPrefs.RTarget != 0.90 || sanPrefs.MasterStreak != 10 {
		t.Fatalf("prefs sanitization failed: %+v", sanPrefs)
	}
	if qv2GuestLoadLocation("Mars/Olympus") != time.Local || qv2GuestLoadLocation("") != time.Local {
		t.Fatal("expected invalid/empty timezone to fall back to time.Local")
	}

	resp, err := svc.GuestEvalAnswer(ctx, dto.QuizGuestEvalReq{
		QID:          "kaoyan:q1",
		Choice:       "A",
		Mode:         "chapter",
		ElapsedMs:    999999999,
		FlashbackSeq: -5,
		Card:         card,
		State:        st,
		Prefs:        prefs,
	})
	if err != nil {
		t.Fatalf("GuestEvalAnswer with dirty inputs failed: %v", err)
	}
	if resp.NextState.QID != "kaoyan:q1" || resp.NextState.Bank != "kaoyan" {
		t.Fatalf("state qid/bank trusted client input: %+v", resp.NextState)
	}
	if _, err := json.Marshal(resp); err != nil {
		t.Fatalf("response is not valid JSON (likely NaN/Inf): %v", err)
	}
}

func TestQuizV2GuestImportGuardrails(t *testing.T) {
	svc, bankPath := newGuestTestService(t, true)
	ctx := context.Background()
	const profile = "import-target"

	// 往测试库再灌 420 道 kaoyan 题以覆盖 400 分批事务路径
	bdb, err := sql.Open(gosqlite.DriverName, qv2DSN(bankPath, "journal_mode(WAL)", "busy_timeout(5000)"))
	if err != nil {
		t.Fatalf("reopen test bank: %v", err)
	}
	bulkReqCards := make([]dto.QuizGuestCardImportDTO, 0, 425)
	for i := 1; i <= 420; i++ {
		qid := fmt.Sprintf("kaoyan:bulk-%03d", i)
		if _, err := bdb.Exec(`INSERT INTO quiz_questions
			(qid, raw_id, bank_key, subject_id, subject_name, chapter_id, chapter_name, sort_order,
			 q_mode, type_str, group_key, group_seq, stem, options_json, answer, explanation,
			 restore_text, outline_text, difficulty, exam_year, school_name, dup_fingerprint,
			 dup_school_count, dup_schools_json)
			VALUES (?, ?, 'kaoyan', 'S1', '牙周病学', 'CB', '批量章', ?, 1, 'A1型题', '', 0, '题干', '[]', 'A', '', '', '', 2, '', '', '', 1, '[]')`,
			qid, qid, i); err != nil {
			bdb.Close()
			t.Fatalf("insert bulk q: %v", err)
		}
		bulkReqCards = append(bulkReqCards, dto.QuizGuestCardImportDTO{
			QID: qid,
			QuizGuestCardDTO: dto.QuizGuestCardDTO{
				State: FSRSStateReview, Stability: 5.5, Difficulty: 4.5, Reps: 1, DueAt: time.Now().Unix() + 86400,
			},
		})
	}
	_ = bdb.Close()

	// 预置正式账号已有记录（不得被导入覆盖！）
	existingCard := FSRSCard{State: FSRSStateReview, Stability: 42.5, Difficulty: 3.2, Reps: 7, DueAt: 1900000000}
	if err := svc.qv2SaveCard(ctx, profile, "kaoyan:q1", existingCard); err != nil {
		t.Fatalf("seed card: %v", err)
	}
	existingState := dto.QuizUserStateDTO{
		QID: "kaoyan:q1", Status: QuizStatusMastered, AttemptCount: 9,
		NoteText: "我的正式笔记", IsDup: 1, DupOf: "kaoyan:q0",
	}
	if err := svc.qv2SaveState(ctx, profile, existingState); err != nil {
		t.Fatalf("seed state: %v", err)
	}

	cards := append([]dto.QuizGuestCardImportDTO{
		{QID: "kaoyan:q1", QuizGuestCardDTO: dto.QuizGuestCardDTO{State: FSRSStateLearning, Stability: 1.0, Reps: 1}},
		{QID: "kaoyan:q2a", QuizGuestCardDTO: dto.QuizGuestCardDTO{State: FSRSStateReview, Stability: math.NaN(), Difficulty: math.Inf(1), Reps: 2}},
		{QID: "practitioner:p1", QuizGuestCardDTO: dto.QuizGuestCardDTO{State: FSRSStateReview, Stability: 3.5, Difficulty: 5.0, Reps: 1}},
		{QID: "school:s1", QuizGuestCardDTO: dto.QuizGuestCardDTO{State: FSRSStateReview, Stability: 3.5, Reps: 1}},
		{QID: "final:f1", QuizGuestCardDTO: dto.QuizGuestCardDTO{State: FSRSStateReview, Stability: 3.5, Reps: 1}},
		{QID: "missing:x1", QuizGuestCardDTO: dto.QuizGuestCardDTO{State: FSRSStateReview, Stability: 3.5, Reps: 1}},
		{QID: "", QuizGuestCardDTO: dto.QuizGuestCardDTO{State: FSRSStateReview}},
	}, bulkReqCards...)
	states := []dto.QuizGuestStateDTO{
		{QID: "kaoyan:q1", Status: QuizStatusWrong, NoteText: "恶意覆盖笔记", IsDup: -1, DupOf: "other"},
		{QID: "kaoyan:q2a", Status: QuizStatusMastered, AttemptCount: 2, NoteText: "游客新笔记"},
		{QID: "school:s1", Status: QuizStatusWrong, NoteText: "违规院校笔记"},
		{QID: "", Status: QuizStatusWrong},
	}

	resp, err := svc.ImportGuestProgress(ctx, profile, dto.QuizGuestImportReq{Cards: cards, States: states})
	if err != nil {
		t.Fatalf("ImportGuestProgress: %v", err)
	}
	if resp.ImportedCards != 422 || resp.SkippedCards != 2 || resp.ImportedStates != 1 || resp.SkippedStates != 2 || resp.RejectedBank != 4 {
		t.Fatalf("unexpected import counts: %+v", resp)
	}

	// 验证正式账号已有记录未被覆盖
	gotCard, err := svc.qv2LoadCard(ctx, profile, "kaoyan:q1")
	if err != nil || gotCard.Stability != 42.5 || gotCard.Reps != 7 {
		t.Fatalf("existing card overwritten: %+v err=%v", gotCard, err)
	}
	gotState, err := svc.qv2LoadState(ctx, profile, "kaoyan:q1")
	if err != nil || gotState == nil || gotState.NoteText != "我的正式笔记" || gotState.IsDup != 1 || gotState.DupOf != "kaoyan:q0" {
		t.Fatalf("existing state overwritten: %+v err=%v", gotState, err)
	}

	// 验证新导入 NaN/Inf 卡片已被消毒
	gotQ2a, err := svc.qv2LoadCard(ctx, profile, "kaoyan:q2a")
	if err != nil || math.IsNaN(gotQ2a.Stability) || math.IsInf(gotQ2a.Difficulty, 0) || gotQ2a.Difficulty != 5.0 {
		t.Fatalf("imported dirty card not sanitized: %+v err=%v", gotQ2a, err)
	}

	// 验证非白名单未入库 & 统计/日志表零新增行
	udb, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	for _, tbl := range []string{"quiz_profile_daily_stats", "quiz_plan_daily_logs", "quiz_review_log"} {
		var cnt int
		if err := udb.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+tbl).Scan(&cnt); err != nil {
			t.Fatalf("count %s: %v", tbl, err)
		}
		if cnt != 0 {
			t.Fatalf("table %s polluted with %d rows", tbl, cnt)
		}
	}
	var badCnt int
	if err := udb.QueryRowContext(ctx, `SELECT COUNT(*) FROM quiz_srs_cards WHERE qid IN ('school:s1','final:f1','missing:x1')`).Scan(&badCnt); err != nil {
		t.Fatalf("count rejected cards: %v", err)
	}
	if badCnt != 0 {
		t.Fatalf("rejected bank cards leaked into user db: %d", badCnt)
	}

	// 超上限拒绝
	tooMany := make([]dto.QuizGuestCardImportDTO, qv2GuestImportMaxItems+1)
	if _, err := svc.ImportGuestProgress(ctx, profile, dto.QuizGuestImportReq{Cards: tooMany}); err == nil {
		t.Fatal("expected error when exceeding import cap")
	}
}

func TestQuizV2GuestRealBankPaginationAndPlan(t *testing.T) {
	if _, err := os.Stat(qv2RealBankPath); err != nil {
		t.Skipf("real bank not present at %s: %v", qv2RealBankPath, err)
	}
	svc := &QuizV2Service{
		cfg:     &config.BlogConfig{QuizBankPath: qv2RealBankPath},
		logger:  zap.NewNop(),
		userErr: errors.New("forbidden: guest must never touch userDB"),
	}
	t.Cleanup(func() { _ = svc.Close() })
	ctx := context.Background()

	// 核验 idx_q_chapter 被真实命中且无全表 filesort
	bdb, err := svc.bank()
	if err != nil {
		t.Fatalf("open real bank: %v", err)
	}
	rows, err := bdb.QueryContext(ctx,
		`EXPLAIN QUERY PLAN SELECT `+qv2QuestionCols+` FROM quiz_questions
		  WHERE bank_key = ? AND (chapter_id, sort_order, qid) > (?, ?, ?)
		  ORDER BY chapter_id, sort_order, qid LIMIT 30`, "kaoyan", "c1", 1, "q1")
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	var planLines []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			rows.Close()
			t.Fatalf("scan explain: %v", err)
		}
		planLines = append(planLines, detail)
	}
	rows.Close()
	joined := strings.Join(planLines, " | ")
	if !strings.Contains(joined, "idx_q_chapter") {
		t.Fatalf("query plan did not use idx_q_chapter: %s", joined)
	}

	// 全量分页遍历 kaoyan（2,550 题），确认无重无漏且结构化字段清空
	seen := make(map[string]struct{}, 2600)
	cursor := ""
	for i := 0; i < 100; i++ {
		page, err := svc.GuestQueue(ctx, "kaoyan", "", cursor, 50, nil)
		if err != nil {
			t.Fatalf("GuestQueue page %d: %v", i, err)
		}
		for _, q := range page.Questions {
			if _, dup := seen[q.QID]; dup {
				t.Fatalf("duplicate qid %s on page %d", q.QID, i)
			}
			if q.ExamYear != "" || q.SchoolName != "" || len(q.DupSchools) != 0 {
				t.Fatalf("leaked structured metadata on %s: year=%q school=%q dup=%v",
					q.QID, q.ExamYear, q.SchoolName, q.DupSchools)
			}
			seen[q.QID] = struct{}{}
		}
		cursor = page.NextCursor
		if !page.HasMore {
			break
		}
	}
	if len(seen) != 2550 {
		t.Fatalf("kaoyan paginated count = %d, want 2550", len(seen))
	}
}

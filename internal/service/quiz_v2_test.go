package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	gosqlite "github.com/glebarez/sqlite"
	"github.com/haierkeys/fast-note-sync-service/internal/config"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"go.uber.org/zap"
)

// ── Fixture ──────────────────────────────────────────────────────────────────────────────
//
// The bank is built here with the frozen schema rather than shipped as a binary fixture: the
// test then states the contract it depends on, and a schema change breaks the test at the
// place that must be updated instead of inside an opaque .sqlite3 file.
//
// 题库在这里按冻结的表结构现建，而不是以二进制夹具形式提供：测试因此显式声明它依赖的契约，
// 表结构一变就在必须修改的地方失败，而不是在一个不透明的 .sqlite3 文件里失败。

var qv2TestBankSchema = []string{
	`CREATE TABLE quiz_banks (
		bank_key       TEXT PRIMARY KEY,
		name           TEXT,
		sort_order     INTEGER,
		question_count INTEGER,
		subject_label  TEXT,
		chapter_label  TEXT)`,
	`CREATE TABLE quiz_nodes (
		node_id        TEXT PRIMARY KEY,
		bank_key       TEXT,
		parent_id      TEXT,
		level          INTEGER,
		title          TEXT,
		sort_order     INTEGER,
		question_count INTEGER,
		identity_id    TEXT)`,
	`CREATE TABLE quiz_groups (
		group_key           TEXT PRIMARY KEY,
		bank_key            TEXT,
		chapter_id          TEXT,
		group_type          TEXT,
		shared_stem         TEXT,
		shared_options_json TEXT,
		sort_order          INTEGER)`,
	`CREATE TABLE quiz_questions (
		qid               TEXT PRIMARY KEY,
		raw_id            TEXT,
		bank_key          TEXT,
		subject_id        TEXT,
		subject_name      TEXT,
		chapter_id        TEXT,
		chapter_name      TEXT,
		sort_order        INTEGER,
		q_mode            INTEGER,
		type_str          TEXT,
		group_key         TEXT,
		group_seq         INTEGER,
		stem              TEXT,
		options_json      TEXT,
		answer            TEXT,
		explanation       TEXT,
		restore_text      TEXT,
		outline_text      TEXT,
		difficulty        INTEGER,
		exam_year         TEXT,
		school_name       TEXT,
		dup_fingerprint   TEXT,
		dup_school_count  INTEGER,
		dup_schools_json  TEXT)`,
}

type qv2TestQuestion struct {
	QID, RawID, SubjectID, SubjectName, ChapterID, ChapterName string
	TypeStr, GroupKey                                          string
	SortOrder, QMode, GroupSeq, Difficulty                     int
	Stem, OptionsJSON, Answer, Explanation, RestoreText        string
	OutlineText, ExamYear, SchoolName, DupSchoolsJSON          string
	DupSchoolCount                                             int
}

func qv2TestQuestions() []qv2TestQuestion {
	return []qv2TestQuestion{
		{
			QID: "q1", RawID: "raw-1", SubjectID: "S1", SubjectName: "口腔修复学",
			ChapterID: "C1", ChapterName: "第一章 牙体解剖", TypeStr: "单选题",
			SortOrder: 1, QMode: 1, Difficulty: 2,
			Stem:        "牙冠最外层的组织是？",
			OptionsJSON: `[{"key":"A","text":"牙釉质"},{"key":"B","text":"牙本质"}]`,
			Answer:      "A", Explanation: "牙釉质覆盖牙冠表面。",
			ExamYear: "2019", SchoolName: "四川大学", DupSchoolCount: 2,
			DupSchoolsJSON: `["四川大学","北京大学"]`,
		},
		{
			QID: "q2", RawID: "raw-2", SubjectID: "S1", SubjectName: "口腔修复学",
			ChapterID: "C1", ChapterName: "第一章 牙体解剖", TypeStr: "多选题",
			SortOrder: 2, QMode: QuizQModeMulti, Difficulty: 3,
			Stem:        "下列属于牙体硬组织的有？",
			OptionsJSON: `[{"key":"A","text":"牙釉质"},{"key":"B","text":"牙本质"},{"key":"C","text":"牙髓"}]`,
			Answer:      "AB", Explanation: "牙髓是软组织。",
		},
		{
			QID: "q3", RawID: "raw-3", SubjectID: "S1", SubjectName: "口腔修复学",
			ChapterID: "C2", ChapterName: "第二章 牙周", TypeStr: "判断题",
			SortOrder: 3, QMode: QuizQModeJudge, Difficulty: 1,
			Stem:        "牙龈炎一定进展为牙周炎。",
			OptionsJSON: `[{"key":"A","text":"正确"},{"key":"B","text":"错误"}]`,
			Answer:      "B", Explanation: "并非必然进展。",
		},
		{
			QID: "q4", RawID: "raw-4", SubjectID: "S1", SubjectName: "口腔修复学",
			ChapterID: "C2", ChapterName: "第二章 牙周", TypeStr: "名词解释",
			SortOrder: 4, QMode: QuizQModeSubjective, Difficulty: 4,
			Stem:        "牙周袋",
			Answer:      "牙周袋是龈沟深度超过3mm的病理状态。",
			RestoreText: "牙周袋是龈沟深度超过3mm的病理状态。",
		},
		{
			QID: "q5", RawID: "raw-5", SubjectID: "S2", SubjectName: "口腔颌面外科学",
			ChapterID: "C3", ChapterName: "第三章 病例串题", TypeStr: "单选题",
			GroupKey: "g-a34", GroupSeq: 1, SortOrder: 5, QMode: 1, Difficulty: 3,
			Stem:        "该患者最可能的诊断是？",
			OptionsJSON: `[{"key":"A","text":"牙髓炎"},{"key":"B","text":"根尖周炎"},{"key":"C","text":"牙周炎"}]`,
			Answer:      "B", Explanation: "结合影像学表现。",
		},
		{
			QID: "q6", RawID: "raw-6", SubjectID: "S2", SubjectName: "口腔颌面外科学",
			ChapterID: "C3", ChapterName: "第三章 病例串题", TypeStr: "单选题",
			GroupKey: "g-a34", GroupSeq: 2, SortOrder: 6, QMode: 1, Difficulty: 3,
			Stem:        "首选的处理是？",
			OptionsJSON: `[{"key":"A","text":"观察"},{"key":"B","text":"开髓引流"},{"key":"C","text":"拔除"}]`,
			Answer:      "C", Explanation: "无保留价值。",
		},
		{
			QID: "q7", RawID: "raw-7", SubjectID: "S2", SubjectName: "口腔颌面外科学",
			ChapterID: "C3", ChapterName: "第三章 病例串题", TypeStr: "单选题",
			GroupKey: "g-b1", GroupSeq: 1, SortOrder: 7, QMode: 1, Difficulty: 2,
			Stem:        "共用选项题：以下情况选用哪种麻醉？",
			OptionsJSON: `["甲","乙"]`,
			Answer:      "A", Explanation: "见共用选项。",
		},
	}
}

func qv2BuildTestBank(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open(gosqlite.DriverName, qv2DSN(path, "journal_mode(WAL)", "busy_timeout(5000)"))
	if err != nil {
		t.Fatalf("open bank: %v", err)
	}
	defer db.Close()
	for _, stmt := range qv2TestBankSchema {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("create bank schema: %v", err)
		}
	}
	// Trigram is what makes a Chinese substring searchable; if this build lacks it, the plain
	// tokenizer is used and the service's LIKE fallback still has to make search work.
	//
	// trigram 是让中文子串可搜的关键；若该构建没有它，就用普通分词器，
	// 而服务的 LIKE 兜底仍必须让搜索可用。
	if _, err := db.Exec(`CREATE VIRTUAL TABLE quiz_questions_fts USING fts5(qid, stem, explanation, restore_text, tokenize='trigram')`); err != nil {
		if _, err := db.Exec(`CREATE VIRTUAL TABLE quiz_questions_fts USING fts5(qid, stem, explanation, restore_text)`); err != nil {
			t.Fatalf("create fts: %v", err)
		}
	}
	if _, err := db.Exec(`INSERT INTO quiz_banks (bank_key, name, sort_order, question_count, subject_label, chapter_label)
		VALUES ('oral', '口腔题库', 1, 7, '学科', '章节')`); err != nil {
		t.Fatalf("insert bank: %v", err)
	}
	nodes := [][]any{
		{"n-s1", "oral", "", 1, "口腔修复学", 1, 4, "S1"},
		{"n-c1", "oral", "n-s1", 2, "第一章 牙体解剖", 1, 2, "C1"},
		{"n-c2", "oral", "n-s1", 2, "第二章 牙周", 2, 2, "C2"},
		{"n-s2", "oral", "", 1, "口腔颌面外科学", 2, 3, "S2"},
	}
	for _, n := range nodes {
		if _, err := db.Exec(`INSERT INTO quiz_nodes
			(node_id, bank_key, parent_id, level, title, sort_order, question_count, identity_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, n...); err != nil {
			t.Fatalf("insert node: %v", err)
		}
	}
	groups := [][]any{
		{"g-a34", "oral", "C3", "A3A4", "患者男，35岁，要求修复缺失牙。", `[{"key":"A","text":"甲"},{"key":"B","text":"乙"}]`, 1},
		{"g-b1", "oral", "C3", "B1", "共用选项", `["甲","乙"]`, 2},
	}
	for _, g := range groups {
		if _, err := db.Exec(`INSERT INTO quiz_groups
			(group_key, bank_key, chapter_id, group_type, shared_stem, shared_options_json, sort_order)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, g...); err != nil {
			t.Fatalf("insert group: %v", err)
		}
	}
	for _, q := range qv2TestQuestions() {
		qv2InsertTestQuestion(t, db, "oral", q)
	}
}

// qv2InsertTestQuestion inserts one fixture question and its search row into an open bank file.
// The bank key is a parameter because the fixtures now hold more than one bank.
//
// qv2InsertTestQuestion 向一个已打开的题库文件插入一道夹具题及其搜索行。库键是参数，
// 因为夹具现在不止一个库。
func qv2InsertTestQuestion(t *testing.T, db *sql.DB, bankKey string, q qv2TestQuestion) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO quiz_questions
		(qid, raw_id, bank_key, subject_id, subject_name, chapter_id, chapter_name, sort_order,
		 q_mode, type_str, group_key, group_seq, stem, options_json, answer, explanation,
		 restore_text, outline_text, difficulty, exam_year, school_name, dup_fingerprint,
		 dup_school_count, dup_schools_json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		q.QID, q.RawID, bankKey, q.SubjectID, q.SubjectName, q.ChapterID, q.ChapterName, q.SortOrder,
		q.QMode, q.TypeStr, q.GroupKey, q.GroupSeq, q.Stem, q.OptionsJSON, q.Answer,
		q.Explanation, q.RestoreText, q.OutlineText, q.Difficulty, q.ExamYear, q.SchoolName,
		"fp-"+q.QID, q.DupSchoolCount, q.DupSchoolsJSON); err != nil {
		t.Fatalf("insert question %s: %v", q.QID, err)
	}
	if _, err := db.Exec(`INSERT INTO quiz_questions_fts (qid, stem, explanation, restore_text)
		VALUES (?, ?, ?, ?)`, q.QID, q.Stem, q.Explanation, q.RestoreText); err != nil {
		t.Fatalf("insert fts %s: %v", q.QID, err)
	}
}

type qv2TestEnv struct {
	bankPath string
	userPath string
}

func qv2NewTestEnv(t *testing.T) *qv2TestEnv {
	t.Helper()
	dir := t.TempDir()
	env := &qv2TestEnv{
		bankPath: filepath.Join(dir, "quiz-bank.sqlite3"),
		userPath: filepath.Join(dir, "quiz-user.sqlite3"),
	}
	qv2BuildTestBank(t, env.bankPath)
	return env
}

func (e *qv2TestEnv) service(t *testing.T, passphrases ...string) *QuizV2Service {
	t.Helper()
	cfg := &config.BlogConfig{
		QuizBankPath:    e.bankPath,
		QuizUserDBPath:  e.userPath,
		QuizPassphrases: passphrases,
	}
	svc := NewQuizV2Service(cfg, "test-sign-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

func qv2BoolPtr(b bool) *bool    { return &b }
func qv2StrPtr(s string) *string { return &s }
func qv2IntPtr(i int) *int       { return &i }

// ── Gate and isolation ───────────────────────────────────────────────────────────────────

// TestQuizV2PassphraseIsolation is the security contract in one test: two passphrases get two
// profiles, neither can read the other's progress, a tampered cookie is rejected, and removing
// a passphrase revokes every cookie signed for it immediately.
//
// TestQuizV2PassphraseIsolation 用一个测试覆盖安全契约：两个口令得到两个档案，彼此读不到对方的
// 进度，被篡改的 Cookie 被拒绝，删掉一条口令会立刻吊销为它签发的所有 Cookie。
func TestQuizV2PassphraseIsolation(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t, "alpha", "beta")
	ctx := context.Background()

	if !svc.GateEnabled() {
		t.Fatal("gate should be enabled with two passphrases")
	}
	if _, ok := svc.VerifyPassphrase("nope"); ok {
		t.Fatal("unknown passphrase must not verify")
	}
	if _, ok := svc.VerifyPassphrase("  "); ok {
		t.Fatal("blank passphrase must not verify")
	}
	aID, ok := svc.VerifyPassphrase("alpha")
	if !ok || aID == "" {
		t.Fatal("alpha must verify")
	}
	bID, ok := svc.VerifyPassphrase("beta")
	if !ok || bID == "" {
		t.Fatal("beta must verify")
	}
	if aID == bID {
		t.Fatal("two passphrases must map to two profiles")
	}
	if strings.Contains(aID, "alpha") {
		t.Fatal("profile id must not leak the passphrase")
	}

	cookie := svc.IssueSessionCookieValue(aID)
	got, ok := svc.VerifySessionCookieValue(cookie)
	if !ok || got != aID {
		t.Fatalf("cookie verify = (%q, %v), want (%q, true)", got, ok, aID)
	}
	if _, ok := svc.VerifySessionCookieValue(cookie + "0"); ok {
		t.Fatal("tampered signature must be rejected")
	}
	if _, ok := svc.VerifySessionCookieValue(aID + "." + "1" + ".deadbeef"); ok {
		t.Fatal("forged cookie must be rejected")
	}
	if _, ok := svc.VerifySessionCookieValue("garbage"); ok {
		t.Fatal("malformed cookie must be rejected")
	}
	if eff, ok := svc.EffectiveProfileID(cookie); !ok || eff != aID {
		t.Fatal("effective profile should come from the cookie")
	}

	resp, err := svc.SubmitAnswer(ctx, aID, dto.QuizAnswerReq{QID: "q1", Choice: "A"})
	if err != nil {
		t.Fatalf("submit as alpha: %v", err)
	}
	if !resp.Correct {
		t.Fatal("A is the answer to q1")
	}

	bootB, err := svc.Bootstrap(ctx, bID)
	if err != nil {
		t.Fatalf("bootstrap beta: %v", err)
	}
	if bootB.TotalDone != 0 {
		t.Fatalf("beta sees alpha's progress: TotalDone=%d", bootB.TotalDone)
	}
	bootA, err := svc.Bootstrap(ctx, aID)
	if err != nil {
		t.Fatalf("bootstrap alpha: %v", err)
	}
	if bootA.TotalDone != 1 || bootA.TotalCorrect != 1 {
		t.Fatalf("alpha progress = done %d correct %d, want 1/1", bootA.TotalDone, bootA.TotalCorrect)
	}
	if bootA.ProfileHint == "" || len(bootA.ProfileHint) > 8 {
		t.Fatalf("profile hint = %q, want a short label", bootA.ProfileHint)
	}

	// Revoke: a service configured with only "beta" must reject alpha's cookie on the next
	// request, without any revocation list.
	//
	// 吊销：只配置了 beta 的服务必须在下一个请求就拒绝 alpha 的 Cookie，且不需要任何吊销名单。
	revoked := env.service(t, "beta")
	if _, ok := revoked.VerifySessionCookieValue(cookie); ok {
		t.Fatal("cookie of a removed passphrase must be rejected immediately")
	}
}

// TestQuizV2GateOffSharesDefaultProfile keeps the no-passphrase deployment working: everybody
// is "default" and no cookie is needed.
//
// TestQuizV2GateOffSharesDefaultProfile 让未配置口令的部署照常工作：所有人都是 default，无需 Cookie。
func TestQuizV2GateOffSharesDefaultProfile(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	if svc.GateEnabled() {
		t.Fatal("gate should be off without passphrases")
	}
	if id, ok := svc.EffectiveProfileID(""); !ok || id != "default" {
		t.Fatalf("EffectiveProfileID = (%q, %v), want (default, true)", id, ok)
	}
	if id, ok := svc.EffectiveProfileID("anything"); !ok || id != "default" {
		t.Fatal("gate-off must ignore the cookie entirely")
	}
}

// ── FSRS ─────────────────────────────────────────────────────────────────────────────────

// TestQuizV2FSRSInitialGrades pins the four first-learn outcomes exactly. These numbers are
// the whole scheduler's contract with the UI: "Again" must come back in ten minutes, "Easy"
// must not come back tomorrow.
//
// TestQuizV2FSRSInitialGrades 精确固定首次学习的四种结果。这些数字就是调度器与界面的全部契约：
// 「重来」必须十分钟后回来，「太简单」不该明天就回来。
func TestQuizV2FSRSInitialGrades(t *testing.T) {
	now := int64(1_700_000_000)

	again := FSRSSchedule(FSRSCard{}, FSRSRatingAgain, now)
	if again.DueAt != now+600 {
		t.Fatalf("Again due in %d seconds, want 600", again.DueAt-now)
	}
	if again.State != FSRSStateRelearning {
		t.Fatalf("Again state = %d, want relearning", again.State)
	}
	if again.Stability != 0.01 || again.Difficulty != 7.2 {
		t.Fatalf("Again card = %+v", again)
	}
	if got := FormatNextInterval(now, again.DueAt); got != "明天复习" {
		t.Fatalf("Again label = %q, want 明天复习", got)
	}

	hard := FSRSSchedule(FSRSCard{}, FSRSRatingHard, now)
	if hard.Stability != 0.5 || hard.Difficulty != 6.0 {
		t.Fatalf("Hard card = %+v", hard)
	}
	if hard.DueAt != now+86400 {
		t.Fatalf("Hard due in %d seconds, want one day", hard.DueAt-now)
	}

	good := FSRSSchedule(FSRSCard{}, FSRSRatingGood, now)
	if good.Stability != 1.0 || good.Difficulty != 5.0 {
		t.Fatalf("Good card = %+v", good)
	}
	if good.DueAt != now+86400 {
		t.Fatalf("Good due in %d seconds, want one day", good.DueAt-now)
	}
	if got := FormatNextInterval(now, good.DueAt); got != "明天复习" {
		t.Fatalf("Good label = %q", got)
	}

	easy := FSRSSchedule(FSRSCard{}, FSRSRatingEasy, now)
	if easy.Stability != 4.0 || easy.Difficulty != 3.2 {
		t.Fatalf("Easy card = %+v", easy)
	}
	if easy.DueAt != now+4*86400 {
		t.Fatalf("Easy due in %d seconds, want four days", easy.DueAt-now)
	}
	if got := FormatNextInterval(now, easy.DueAt); got != "4 天后复习" {
		t.Fatalf("Easy label = %q", got)
	}
}

// TestQuizV2FSRSReviewUpdates checks the four update rules: stability grows on success, shrinks
// on a lapse, difficulty drifts the right way, and the interval stays inside its bounds.
//
// TestQuizV2FSRSReviewUpdates 检查四条更新规则：成功时 stability 增长、遗忘时收缩、
// difficulty 朝正确方向漂移、间隔留在边界之内。
func TestQuizV2FSRSReviewUpdates(t *testing.T) {
	now := int64(1_700_000_000)
	first := FSRSSchedule(FSRSCard{}, FSRSRatingGood, now)

	good := FSRSSchedule(first, FSRSRatingGood, now+86400)
	if good.Reps != first.Reps+1 {
		t.Fatalf("Good reps = %d, want %d", good.Reps, first.Reps+1)
	}
	if good.State != FSRSStateReview {
		t.Fatalf("Good state = %d, want review", good.State)
	}
	if good.Stability <= first.Stability {
		t.Fatalf("Good stability did not grow: %v -> %v", first.Stability, good.Stability)
	}
	if good.Difficulty >= first.Difficulty {
		t.Fatalf("Good difficulty did not fall: %v -> %v", first.Difficulty, good.Difficulty)
	}
	if good.DueAt <= now+86400 {
		t.Fatalf("Good next due %d is not after the review time", good.DueAt)
	}

	easy := FSRSSchedule(first, FSRSRatingEasy, now+86400)
	if easy.Stability < 4.0 {
		t.Fatalf("Easy stability = %v, want at least 4", easy.Stability)
	}
	if easy.DueAt-(now+86400) < 2*86400 {
		t.Fatalf("Easy interval = %d days, want at least 2", (easy.DueAt-(now+86400))/86400)
	}

	hard := FSRSSchedule(first, FSRSRatingHard, now+86400)
	if hard.Stability < 1.0 {
		t.Fatalf("Hard stability = %v, want at least 1", hard.Stability)
	}
	if hard.Difficulty <= first.Difficulty {
		t.Fatalf("Hard difficulty did not rise: %v -> %v", first.Difficulty, hard.Difficulty)
	}

	lapse := FSRSSchedule(first, FSRSRatingAgain, now+86400)
	if lapse.Lapses != first.Lapses+1 {
		t.Fatalf("Again lapses = %d, want %d", lapse.Lapses, first.Lapses+1)
	}
	if lapse.DueAt != now+86400+600 {
		t.Fatalf("Again requeue = %d seconds, want 600", lapse.DueAt-(now+86400))
	}
	if lapse.Stability >= first.Stability {
		t.Fatalf("Again stability did not shrink: %v -> %v", first.Stability, lapse.Stability)
	}
	if lapse.State != FSRSStateRelearning {
		t.Fatalf("Again state = %d, want relearning", lapse.State)
	}

	// A long absence must produce a bigger boost than a same-day review: the reader who
	// remembered it after a month has demonstrated more.
	//
	// 长期缺席必须比当天复习带来更大的增益：隔了一个月还记得，说明记住的更多。
	fresh := FSRSSchedule(first, FSRSRatingGood, now+86400)
	stale := FSRSSchedule(first, FSRSRatingGood, now+30*86400)
	if stale.Stability <= fresh.Stability {
		t.Fatalf("stale stability %v should beat fresh %v", stale.Stability, fresh.Stability)
	}
}

// TestQuizV2FormatNextInterval pins the wording the UI shows.
//
// TestQuizV2FormatNextInterval 固定界面显示的措辞。
func TestQuizV2FormatNextInterval(t *testing.T) {
	now := int64(1_700_000_000)
	cases := []struct {
		due  int64
		want string
	}{
		{0, ""},
		{now - 10, "本轮回炉"},
		{now, "本轮回炉"},
		{now + 600, "明天复习"},
		{now + 36*3600, "明天复习"},
		{now + 86400, "明天复习"},
		{now + 4*86400, "4 天后复习"},
		{now + 30*86400, "1 个月后复习"},
		{now + 365*86400, "1 年后复习"},
	}
	for _, c := range cases {
		if got := FormatNextInterval(now, c.due); got != c.want {
			t.Fatalf("FormatNextInterval(%d) = %q, want %q", c.due-now, got, c.want)
		}
	}
}

// TestQuizV2AdjustSRS checks that a manual re-grade moves the card and is validated.
//
// TestQuizV2AdjustSRS 检查手动重判会移动卡片，且非法评分被拒绝。
func TestQuizV2AdjustSRS(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()
	now := time.Now().Unix()

	easy, err := svc.AdjustSRS(ctx, "p1", dto.QuizSRSAdjustReq{QID: "q1", Rating: FSRSRatingEasy})
	if err != nil {
		t.Fatalf("adjust easy: %v", err)
	}
	if easy.DueAt <= now {
		t.Fatalf("easy card due in the past: %d", easy.DueAt)
	}
	if easy.NextLabel == "" {
		t.Fatal("next label must be filled")
	}
	if easy.Stability != 12.0 {
		t.Fatalf("easy stability = %v, want 12 (16-2*bankDiff for q1)", easy.Stability)
	}

	again, err := svc.AdjustSRS(ctx, "p1", dto.QuizSRSAdjustReq{QID: "q1", Rating: FSRSRatingAgain})
	if err != nil {
		t.Fatalf("adjust again: %v", err)
	}
	_, _, nextRefresh := qv2StudyDayBounds(now, 2)
	if again.DueAt < nextRefresh-5 || again.DueAt > nextRefresh+5 {
		t.Fatalf("again due = %d, want nextRefresh %d", again.DueAt, nextRefresh)
	}
	if again.Lapses != 1 {
		t.Fatalf("again lapses = %d, want 1", again.Lapses)
	}

	if _, err := svc.AdjustSRS(ctx, "p1", dto.QuizSRSAdjustReq{QID: "q1", Rating: 9}); err == nil {
		t.Fatal("rating 9 must be rejected")
	}
	if _, err := svc.AdjustSRS(ctx, "p1", dto.QuizSRSAdjustReq{QID: "", Rating: 3}); err == nil {
		t.Fatal("empty qid must be rejected")
	}
}

// ── Answering ────────────────────────────────────────────────────────────────────────────

// TestQuizV2AnswerJudging covers the three kinds of verdict: single choice, order-insensitive
// multiple choice, and subjective self-assessment — including what each does to the wrong book.
//
// TestQuizV2AnswerJudging 覆盖三种判定：单选、顺序无关的多选、主观自评——包括各自对错题本的影响。
func TestQuizV2AnswerJudging(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	wrong, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "B"})
	if err != nil {
		t.Fatalf("wrong answer: %v", err)
	}
	if wrong.Correct {
		t.Fatal("B is not the answer to q1")
	}
	if wrong.CorrectAnswer != "A" {
		t.Fatalf("correct answer = %q, want A", wrong.CorrectAnswer)
	}
	if wrong.UserState.Status != QuizStatusWrong || !wrong.UserState.IsWrongBook {
		t.Fatalf("wrong answer state = %+v", wrong.UserState)
	}
	if wrong.UserState.WrongCount != 1 || wrong.UserState.AttemptCount != 1 {
		t.Fatalf("counters = %+v", wrong.UserState)
	}
	if wrong.SRS == nil || wrong.SRS.DueAt <= time.Now().Unix()+900 {
		t.Fatalf("wrong answer must schedule to next study day instead of 10m: %+v", wrong.SRS)
	}

	right, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "A"})
	if err != nil {
		t.Fatalf("right answer: %v", err)
	}
	if !right.Correct || right.UserState.Status != QuizStatusMastered {
		t.Fatalf("right answer state = %+v", right.UserState)
	}
	if right.UserState.IsWrongBook {
		t.Fatal("a correct answer must leave the wrong book")
	}
	if right.UserState.AttemptCount != 2 || right.UserState.StreakCorrect != 1 {
		t.Fatalf("counters = %+v", right.UserState)
	}

	multi, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q2", Choice: "ba"})
	if err != nil {
		t.Fatalf("multi answer: %v", err)
	}
	if !multi.Correct {
		t.Fatal("BA must equal AB for a multiple-choice question")
	}
	multiWrong, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q2", Choice: "A"})
	if err != nil {
		t.Fatalf("partial multi answer: %v", err)
	}
	if multiWrong.Correct {
		t.Fatal("a partial selection must be wrong")
	}

	subjHard, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q4", Rating: FSRSRatingHard})
	if err != nil {
		t.Fatalf("subjective hard: %v", err)
	}
	if subjHard.UserState.Status != QuizStatusFuzzy || !subjHard.UserState.IsWrongBook {
		t.Fatalf("hard subjective state = %+v", subjHard.UserState)
	}
	subjGood, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q4", Rating: FSRSRatingGood})
	if err != nil {
		t.Fatalf("subjective good: %v", err)
	}
	if subjGood.UserState.Status != QuizStatusMastered || subjGood.UserState.IsWrongBook {
		t.Fatalf("good subjective state = %+v", subjGood.UserState)
	}

	judge, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q3", Choice: "B"})
	if err != nil {
		t.Fatalf("judge answer: %v", err)
	}
	if !judge.Correct {
		t.Fatal("B is the answer to q3")
	}
}

// TestQuizV2ReciteMode pins the one place the mode changes the verdict: in recite mode the
// answer is already on screen, so the reader's own grade decides — even for an objective
// question, where a selection would otherwise be compared with the bank's answer.
//
// TestQuizV2ReciteMode 固定模式改变判定的唯一位置：背诵模式下答案就在屏幕上，
// 因此由读者自己的评分决定——即使对客观题也是如此，否则会拿选择去和题库答案比对。
func TestQuizV2ReciteMode(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	good, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Mode: "recite", Rating: FSRSRatingEasy,
	})
	if err != nil {
		t.Fatalf("recite easy: %v", err)
	}
	if !good.Correct || good.UserState.Status != QuizStatusMastered {
		t.Fatalf("recite easy = %+v", good.UserState)
	}

	again, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q2", Mode: "recite", Rating: FSRSRatingAgain,
	})
	if err != nil {
		t.Fatalf("recite again: %v", err)
	}
	if again.Correct {
		t.Fatal("recite with rating 1 must be wrong")
	}
	if again.UserState.Status != QuizStatusWrong || !again.UserState.IsWrongBook {
		t.Fatalf("recite again state = %+v", again.UserState)
	}
}

// TestQuizV2MetaAndPrefs covers the two small write paths: flags/notes and the preference blob.
//
// TestQuizV2MetaAndPrefs 覆盖两条小的写入路径：标记/笔记与偏好块。
func TestQuizV2MetaAndPrefs(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	meta, err := svc.UpdateMeta(ctx, "p1", dto.QuizMetaReq{
		QID: "q1", IsFavorite: qv2BoolPtr(true), NoteText: qv2StrPtr("记一下"),
	})
	if err != nil {
		t.Fatalf("update meta: %v", err)
	}
	if !meta.IsFavorite || meta.NoteText != "记一下" {
		t.Fatalf("meta = %+v", meta)
	}
	meta2, err := svc.UpdateMeta(ctx, "p1", dto.QuizMetaReq{QID: "q1", NoteText: qv2StrPtr("改一下")})
	if err != nil {
		t.Fatalf("update note only: %v", err)
	}
	if !meta2.IsFavorite {
		t.Fatal("updating the note must not clear the favourite flag")
	}
	if meta2.NoteText != "改一下" {
		t.Fatalf("note = %q", meta2.NoteText)
	}
	meta3, err := svc.UpdateMeta(ctx, "p1", dto.QuizMetaReq{QID: "q1", IsFavorite: qv2BoolPtr(false)})
	if err != nil {
		t.Fatalf("clear favourite: %v", err)
	}
	if meta3.IsFavorite {
		t.Fatal("favourite flag should be cleared")
	}

	if err := svc.SavePrefs(ctx, "p1", dto.QuizUserPrefs{
		AutoNext: false, ShuffleOptions: true, FontSize: "lg", ActivePlanID: "plan-x",
	}); err != nil {
		t.Fatalf("save prefs: %v", err)
	}
	prefs, err := svc.qv2LoadPrefs(ctx, "p1")
	if err != nil {
		t.Fatalf("load prefs: %v", err)
	}
	if prefs.AutoNext || !prefs.ShuffleOptions || prefs.FontSize != "lg" || prefs.ActivePlanID != "plan-x" {
		t.Fatalf("prefs = %+v", prefs)
	}
}

// ── Queries, groups, tree ────────────────────────────────────────────────────────────────

// TestQuizV2QueryFiltersAndGroups covers paging, the status buckets, search, and the group
// attachment that makes a case cluster readable.
//
// TestQuizV2QueryFiltersAndGroups 覆盖分页、状态桶、搜索，以及让病例串题可读的题组附加。
func TestQuizV2QueryFiltersAndGroups(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	all, err := svc.QueryQuestions(ctx, "p1", dto.QuizQueryReq{Bank: "oral"})
	if err != nil {
		t.Fatalf("query all: %v", err)
	}
	if all.Total != 7 || len(all.Questions) != 7 {
		t.Fatalf("total = %d, questions = %d, want 7/7", all.Total, len(all.Questions))
	}

	page, err := svc.QueryQuestions(ctx, "p1", dto.QuizQueryReq{Bank: "oral", Limit: 2, Offset: 2})
	if err != nil {
		t.Fatalf("query page: %v", err)
	}
	if page.Total != 7 || len(page.Questions) != 2 {
		t.Fatalf("page = total %d, len %d", page.Total, len(page.Questions))
	}
	if page.Questions[0].QID != "q3" {
		t.Fatalf("page starts at %q, want q3", page.Questions[0].QID)
	}

	newOnly, err := svc.QueryQuestions(ctx, "p1", dto.QuizQueryReq{Bank: "oral", Status: "new"})
	if err != nil {
		t.Fatalf("query new: %v", err)
	}
	if newOnly.Total != 7 {
		t.Fatalf("new total = %d, want 7", newOnly.Total)
	}

	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "B"}); err != nil {
		t.Fatalf("answer wrong: %v", err)
	}
	wrongOnly, err := svc.QueryQuestions(ctx, "p1", dto.QuizQueryReq{Bank: "oral", Status: "wrong"})
	if err != nil {
		t.Fatalf("query wrong: %v", err)
	}
	if wrongOnly.Total != 1 || wrongOnly.Questions[0].QID != "q1" {
		t.Fatalf("wrong bucket = %d %v", wrongOnly.Total, wrongOnly.Questions)
	}
	if wrongOnly.Questions[0].UserState == nil || !wrongOnly.Questions[0].UserState.IsWrongBook {
		t.Fatal("the wrong question must carry its state")
	}

	// Search: a three-rune term goes through FTS (or the LIKE fallback when the index cannot
	// tokenise it), a one-rune term can only go through LIKE.
	//
	// 搜索：三个字的词走 FTS（索引切不动时走 LIKE 兜底），一个字的词只能走 LIKE。
	long, err := svc.QueryQuestions(ctx, "p1", dto.QuizQueryReq{Bank: "oral", Query: "牙釉质"})
	if err != nil {
		t.Fatalf("search long: %v", err)
	}
	if long.Total == 0 {
		t.Fatal("searching 牙釉质 should find q1")
	}
	short, err := svc.QueryQuestions(ctx, "p1", dto.QuizQueryReq{Bank: "oral", Query: "牙"})
	if err != nil {
		t.Fatalf("search short: %v", err)
	}
	if short.Total == 0 {
		t.Fatal("searching 牙 should find something")
	}

	chapter, err := svc.QueryQuestions(ctx, "p1", dto.QuizQueryReq{Bank: "oral", ChapterID: "C3"})
	if err != nil {
		t.Fatalf("query chapter: %v", err)
	}
	if chapter.Total != 3 {
		t.Fatalf("chapter C3 total = %d, want 3", chapter.Total)
	}
	groupSeen := false
	for _, q := range chapter.Questions {
		if q.GroupKey == "" {
			continue
		}
		if q.Group == nil {
			t.Fatalf("question %s has a group key but no group payload", q.QID)
		}
		if q.GroupKey == "g-a34" {
			groupSeen = true
			if q.Group.TotalInGroup != 2 {
				t.Fatalf("group total = %d, want 2", q.Group.TotalInGroup)
			}
			if q.Group.GroupType != "A3A4" || q.Group.SharedStem == "" {
				t.Fatalf("group payload = %+v", q.Group)
			}
			if len(q.Group.SharedOptions) != 2 {
				t.Fatalf("shared options = %d, want 2", len(q.Group.SharedOptions))
			}
		}
	}
	if !groupSeen {
		t.Fatal("the A3/A4 group was not attached")
	}

	// Checkpoint: submitting with a scope key must be readable on the next query.
	//
	// 断点：带 scope key 提交后，下一次查询必须能读到它。
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q5", Choice: "B", ScopeKey: "C3", Index: 4}); err != nil {
		t.Fatalf("answer with scope: %v", err)
	}
	resumed, err := svc.QueryQuestions(ctx, "p1", dto.QuizQueryReq{Bank: "oral", ChapterID: "C3", ScopeKey: "C3"})
	if err != nil {
		t.Fatalf("query with scope: %v", err)
	}
	if resumed.CheckpointQID != "q5" || resumed.CheckpointIndex != 4 {
		t.Fatalf("checkpoint = %q/%d, want q5/4", resumed.CheckpointQID, resumed.CheckpointIndex)
	}
}

// TestQuizV2QuestionJSONShape pins the wire shape the browser relies on: an option list is
// always an array, never null or missing, even for a question that has no options at all.
//
// TestQuizV2QuestionJSONShape 固定浏览器依赖的线上形态：选项列表永远是数组，
// 绝不是 null 或缺失，即使这道题本来就没有选项。
func TestQuizV2QuestionJSONShape(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	resp, err := svc.QueryQuestions(ctx, "p1", dto.QuizQueryReq{Bank: "oral", ChapterID: "C2"})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	var subjective *dto.QuizQuestionDTO
	for i := range resp.Questions {
		if resp.Questions[i].QID == "q4" {
			subjective = &resp.Questions[i]
		}
	}
	if subjective == nil {
		t.Fatal("q4 missing from the C2 page")
	}
	raw, err := json.Marshal(subjective)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(raw), `"options":null`) || !strings.Contains(string(raw), `"options":[]`) {
		t.Fatalf("options must serialize as []: %s", raw)
	}
	if strings.Contains(string(raw), `"dupSchools":null`) {
		t.Fatalf("dupSchools must serialize as []: %s", raw)
	}
}

// TestQuizV2Tree checks the chapter tree: nesting, and progress rolled up to the ancestors.
//
// TestQuizV2Tree 检查章节目录树：嵌套关系，以及向上汇总到祖先的进度。
func TestQuizV2Tree(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	tree, err := svc.GetTree(ctx, "p1", "oral")
	if err != nil {
		t.Fatalf("get tree: %v", err)
	}
	if tree.Bank.BankKey != "oral" || tree.Bank.Name != "口腔题库" {
		t.Fatalf("bank = %+v", tree.Bank)
	}
	if len(tree.Nodes) != 2 {
		t.Fatalf("roots = %d, want 2", len(tree.Nodes))
	}
	var s1 *dto.QuizNodeDTO
	for i := range tree.Nodes {
		if tree.Nodes[i].NodeID == "n-s1" {
			s1 = &tree.Nodes[i]
		}
	}
	if s1 == nil {
		t.Fatal("node n-s1 missing")
	}
	if len(s1.Children) != 2 {
		t.Fatalf("n-s1 children = %d, want 2", len(s1.Children))
	}

	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "A"}); err != nil {
		t.Fatalf("answer: %v", err)
	}
	tree, err = svc.GetTree(ctx, "p1", "oral")
	if err != nil {
		t.Fatalf("get tree again: %v", err)
	}
	for i := range tree.Nodes {
		if tree.Nodes[i].NodeID != "n-s1" {
			continue
		}
		if tree.Nodes[i].DoneCount != 1 || tree.Nodes[i].CorrectCount != 1 {
			t.Fatalf("n-s1 progress = done %d correct %d, want 1/1",
				tree.Nodes[i].DoneCount, tree.Nodes[i].CorrectCount)
		}
		for _, child := range tree.Nodes[i].Children {
			if child.NodeID == "n-c1" && child.DoneCount != 1 {
				t.Fatalf("n-c1 done = %d, want 1", child.DoneCount)
			}
		}
	}
}

// ── Plans ────────────────────────────────────────────────────────────────────────────────

// TestQuizV2PlanCRUDAndQueue walks the plan lifecycle and the interleaved queue: estimate,
// create, queue today's new questions, answer one, and watch the quota shrink.
//
// TestQuizV2PlanCRUDAndQueue 走一遍计划生命周期与穿插队列：预估、创建、取今日新题、答一题、
// 看配额减少。
func TestQuizV2PlanCRUDAndQueue(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	estimate, err := svc.EstimatePlanScope(ctx, dto.QuizPlanScope{Banks: []string{"oral"}}, nil, nil)
	if err != nil {
		t.Fatalf("estimate: %v", err)
	}
	if estimate != 7 {
		t.Fatalf("estimate = %d, want 7", estimate)
	}
	subjectOnly, err := svc.EstimatePlanScope(ctx, dto.QuizPlanScope{Subjects: []string{"S1"}}, nil, nil)
	if err != nil {
		t.Fatalf("estimate subject: %v", err)
	}
	if subjectOnly != 4 {
		t.Fatalf("subject estimate = %d, want 4", subjectOnly)
	}
	objectiveOnly, err := svc.EstimatePlanScope(ctx, dto.QuizPlanScope{Banks: []string{"oral"}},
		[]int{QuizQModeSingle, QuizQModeMulti, QuizQModeJudge}, nil)
	if err != nil {
		t.Fatalf("estimate mode: %v", err)
	}
	if objectiveOnly != 6 {
		t.Fatalf("objective estimate = %d, want 6", objectiveOnly)
	}

	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name:        "冲刺计划",
		Scope:       dto.QuizPlanScope{Banks: []string{"oral"}},
		DailyNew:    3,
		DailyReview: 2,
		SetActive:   true,
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}
	if plan.PlanID == "" || !plan.IsActive {
		t.Fatalf("plan = %+v", plan)
	}
	if plan.TotalInScope != 7 || plan.DailyNew != 3 || plan.DailyReview != 2 {
		t.Fatalf("plan numbers = %+v", plan)
	}

	queue, err := svc.GetPlanQueue(ctx, "p1", plan.PlanID)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if queue.NewCount != 3 || len(queue.Questions) != 3 {
		t.Fatalf("queue = new %d, questions %d, want 3/3", queue.NewCount, len(queue.Questions))
	}
	if queue.ReviewCount != 0 {
		t.Fatalf("review count = %d, want 0 before any answer", queue.ReviewCount)
	}

	first := queue.Questions[0]
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: first.QID, Choice: first.Answer, PlanID: plan.PlanID,
	}); err != nil {
		t.Fatalf("answer in plan: %v", err)
	}

	queue2, err := svc.GetPlanQueue(ctx, "p1", plan.PlanID)
	if err != nil {
		t.Fatalf("queue again: %v", err)
	}
	if queue2.NewCount != 2 {
		t.Fatalf("new count after one answer = %d, want 2", queue2.NewCount)
	}
	if queue2.Plan.TodayNewDone != 1 || queue2.Plan.TodayCorrect != 1 {
		t.Fatalf("today = new %d correct %d, want 1/1", queue2.Plan.TodayNewDone, queue2.Plan.TodayCorrect)
	}
	if queue2.Plan.LearnedCount != 1 {
		t.Fatalf("learned = %d, want 1", queue2.Plan.LearnedCount)
	}

	updated, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		PlanID:      plan.PlanID,
		Name:        "改名后的计划",
		Scope:       dto.QuizPlanScope{Subjects: []string{"S1"}},
		DailyNew:    5,
		DailyReview: 5,
	})
	if err != nil {
		t.Fatalf("update plan: %v", err)
	}
	if updated.Name != "改名后的计划" || updated.TotalInScope != 4 {
		t.Fatalf("updated plan = %+v", updated)
	}
	plans, err := svc.ListPlans(ctx, "p1")
	if err != nil {
		t.Fatalf("list plans: %v", err)
	}
	if len(plans) != 1 {
		t.Fatalf("plans = %d, want 1 (update must not duplicate)", len(plans))
	}

	second, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "第二个计划", Scope: dto.QuizPlanScope{Chapters: []string{"C3"}}, DailyNew: 1, DailyReview: 1,
	})
	if err != nil {
		t.Fatalf("second plan: %v", err)
	}
	if err := svc.SetActivePlan(ctx, "p1", second.PlanID); err != nil {
		t.Fatalf("set active: %v", err)
	}
	plans, err = svc.ListPlans(ctx, "p1")
	if err != nil {
		t.Fatalf("list plans 2: %v", err)
	}
	active := 0
	for _, p := range plans {
		if p.IsActive {
			active++
			if p.PlanID != second.PlanID {
				t.Fatalf("active plan = %q, want %q", p.PlanID, second.PlanID)
			}
		}
	}
	if active != 1 {
		t.Fatalf("active plans = %d, want exactly 1", active)
	}

	if err := svc.DeletePlan(ctx, "p1", plan.PlanID, false); err != nil {
		t.Fatalf("delete plan: %v", err)
	}
	plans, err = svc.ListPlans(ctx, "p1")
	if err != nil {
		t.Fatalf("list plans 3: %v", err)
	}
	if len(plans) != 1 || plans[0].PlanID != second.PlanID {
		t.Fatalf("plans after delete = %+v", plans)
	}
	if err := svc.DeletePlan(ctx, "p1", "does-not-exist", false); err != nil {
		t.Fatalf("deleting a missing plan must be a no-op: %v", err)
	}
}

// TestQuizV2PlanQueueInterleavesReviews checks the mixing rule: due reviews come first, then
// new questions, and the same group stays adjacent.
//
// TestQuizV2PlanQueueInterleavesReviews 检查混合规则：到期复习先出，然后是新题，
// 且同一题组保持相邻。
func TestQuizV2PlanQueueInterleavesReviews(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "穿插", Scope: dto.QuizPlanScope{Banks: []string{"oral"}}, DailyNew: 4, DailyReview: 4,
	})
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	// Two questions become due reviews, three stay new.
	//
	// 两道题变成到期复习，三道仍是新题。
	for _, qid := range []string{"q5", "q6"} {
		if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: qid, Choice: "A"}); err != nil {
			t.Fatalf("answer %s: %v", qid, err)
		}
	}
	// Force both cards due now: a manual "Again" requeues them in ten minutes, so move the
	// clock by writing the cards directly.
	//
	// 把两张卡片强制设为现在到期：手动「重来」只是十分钟后回炉，因此直接把卡片写过去。
	db, err := svc.user()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	if _, err := db.Exec(`UPDATE quiz_srs_cards SET due_at = ? WHERE profile_id = ?`, time.Now().Unix()-60, "p1"); err != nil {
		t.Fatalf("force due: %v", err)
	}

	queue, err := svc.GetPlanQueue(ctx, "p1", plan.PlanID)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if queue.ReviewCount != 2 {
		t.Fatalf("review count = %d, want 2", queue.ReviewCount)
	}
	if queue.NewCount != 4 {
		t.Fatalf("new count = %d, want 4", queue.NewCount)
	}
	if len(queue.Questions) != 6 {
		t.Fatalf("questions = %d, want 6", len(queue.Questions))
	}
	// The two most urgent reviews lead.
	//
	// 最紧迫的两道复习题排在最前。
	if queue.Questions[0].QID != "q5" && queue.Questions[0].QID != "q6" {
		t.Fatalf("queue starts with %q, want a due review", queue.Questions[0].QID)
	}
	// q5 and q6 share group g-a34 and must end up adjacent.
	//
	// q5 与 q6 同属 g-a34 题组，必须相邻。
	pos := map[string]int{}
	for i, q := range queue.Questions {
		pos[q.QID] = i
	}
	if d := pos["q6"] - pos["q5"]; d != 1 && d != -1 {
		t.Fatalf("group members are %d apart, want adjacent", d)
	}
}

// TestQuizV2PlanQueueByKind pins the strict split a flashcard-style home screen depends on:
// "new" hands out only questions without a memory card, "review" only the cards due now, and
// the two remaining badges shrink exactly as the reader answers and are capped by what the
// scope still holds.
//
// TestQuizV2PlanQueueByKind 钉住背单词式主页依赖的严格分流："new" 只发出没有记忆卡片的题，
// "review" 只发出此刻到期的卡片，而两个剩余角标随作答精确递减，并被范围里真正剩下的题数封顶。
func TestQuizV2PlanQueueByKind(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name:        "分流计划",
		Scope:       dto.QuizPlanScope{Banks: []string{"oral"}},
		DailyNew:    3,
		DailyReview: 2,
	})
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}

	// Nothing has been answered yet: everything is new, nothing is due, and the new badge is the
	// quota (3) rather than the size of the bank (7).
	//
	// 还没有任何作答：全是新题、没有到期，新学角标是配额 3 而不是题库的 7。
	if plan.TodayRemNew != 3 || plan.TodayRemReview != 0 {
		t.Fatalf("fresh plan badges = new %d review %d, want 3/0", plan.TodayRemNew, plan.TodayRemReview)
	}

	newOnly, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, "new")
	if err != nil {
		t.Fatalf("queue new: %v", err)
	}
	if newOnly.ReviewCount != 0 {
		t.Fatalf("new queue review count = %d, want 0", newOnly.ReviewCount)
	}
	if newOnly.NewCount != 3 || len(newOnly.Questions) != 3 {
		t.Fatalf("new queue = %d questions, %d new, want 3/3",
			len(newOnly.Questions), newOnly.NewCount)
	}
	for _, q := range newOnly.Questions {
		if q.SRS != nil {
			t.Fatalf("new queue handed out %s, which already has a card", q.QID)
		}
	}

	// Two questions get learned, then their cards are forced due: a manual "Again" only requeues
	// them ten minutes out, so the clock is moved by writing the cards directly.
	//
	// 两道题被学习，随后卡片被强制设为到期：手动「重来」只是十分钟后回炉，因此直接改写卡片来拨动时钟。
	for _, qid := range []string{"q5", "q6"} {
		if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
			QID: qid, Choice: "A", PlanID: plan.PlanID,
		}); err != nil {
			t.Fatalf("answer %s: %v", qid, err)
		}
	}
	db, err := svc.user()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	if _, err := db.Exec(`UPDATE quiz_srs_cards SET due_at = ? WHERE profile_id = ?`,
		time.Now().Unix()-60, "p1"); err != nil {
		t.Fatalf("force due: %v", err)
	}

	reviewOnly, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, "review")
	if err != nil {
		t.Fatalf("queue review: %v", err)
	}
	if reviewOnly.NewCount != 0 {
		t.Fatalf("review queue new count = %d, want 0", reviewOnly.NewCount)
	}
	if reviewOnly.ReviewCount != 2 || len(reviewOnly.Questions) != 2 {
		t.Fatalf("review queue = %d questions, %d reviews, want 2/2",
			len(reviewOnly.Questions), reviewOnly.ReviewCount)
	}
	now := time.Now().Unix()
	for _, q := range reviewOnly.Questions {
		if q.SRS == nil {
			t.Fatalf("review queue handed out %s, which has no card", q.QID)
		}
		if q.SRS.DueAt > now {
			t.Fatalf("review queue handed out %s due at %d, which is still in the future",
				q.QID, q.SRS.DueAt)
		}
	}
	// After two new answers the new quota is 3-2 = 1, and the review badge is the two due cards.
	//
	// 两道新题之后新学配额是 3-2=1，复习角标就是那两张到期卡片。
	if reviewOnly.Plan.TodayRemNew != 1 || reviewOnly.Plan.TodayRemReview != 2 {
		t.Fatalf("badges after two answers = new %d review %d, want 1/2",
			reviewOnly.Plan.TodayRemNew, reviewOnly.Plan.TodayRemReview)
	}

	newAfter, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, qv2QueueKindNew)
	if err != nil {
		t.Fatalf("queue new again: %v", err)
	}
	if newAfter.NewCount != 1 || len(newAfter.Questions) != 1 || newAfter.ReviewCount != 0 {
		t.Fatalf("new queue after two answers = %d questions, %d new, %d reviews, want 1/1/0",
			len(newAfter.Questions), newAfter.NewCount, newAfter.ReviewCount)
	}
	if q := newAfter.Questions[0]; q.SRS != nil {
		t.Fatalf("new queue handed out %s, which already has a card", q.QID)
	} else if q.QID == "q5" || q.QID == "q6" {
		t.Fatalf("new queue handed out learned question %s", q.QID)
	}

	// Answering one of the due reviews moves the review badge, not the new one.
	//
	// 复习一张到期卡片只让复习角标移动，不动新学角标。
	dueQID := reviewOnly.Questions[0].QID
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: dueQID, Choice: "A", PlanID: plan.PlanID, IsSRS: true,
	}); err != nil {
		t.Fatalf("answer review %s: %v", dueQID, err)
	}
	afterReview, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, "review")
	if err != nil {
		t.Fatalf("queue review again: %v", err)
	}
	if afterReview.Plan.TodayRemReview != 1 || afterReview.Plan.TodayRemNew != 1 {
		t.Fatalf("badges after one review = new %d review %d, want 1/1",
			afterReview.Plan.TodayRemNew, afterReview.Plan.TodayRemReview)
	}
	if afterReview.ReviewCount != 1 || len(afterReview.Questions) != 1 {
		t.Fatalf("review queue after one review = %d questions, want 1", len(afterReview.Questions))
	}
	if afterReview.Questions[0].QID == dueQID {
		t.Fatalf("answered review %s is still in the queue", dueQID)
	}

	// An unknown kind is "all", never an empty queue: a typo in a query parameter must not look
	// like a plan that has nothing left to do.
	//
	// 未知 kind 按 "all" 处理，绝不返回空队列：查询参数打错不该看起来像计划已经做完。
	fallback, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, "  ")
	if err != nil {
		t.Fatalf("queue fallback: %v", err)
	}
	if fallback.NewCount != 1 || fallback.ReviewCount != 1 || len(fallback.Questions) != 2 {
		t.Fatalf("fallback queue = %d questions, %d new, %d reviews, want 2/1/1",
			len(fallback.Questions), fallback.NewCount, fallback.ReviewCount)
	}

	// A generous quota is capped by the scope: 500 new a day cannot promise more than the five
	// questions that still have no card, and 1000 reviews cannot promise more than the one due.
	//
	// 宽松配额被范围封顶：每天 500 道新题也承诺不出那五道还没有卡片的题，1000 道复习也承诺不出
	// 那一张到期卡片。
	wide, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name:        "宽松配额",
		Scope:       dto.QuizPlanScope{Banks: []string{"oral"}},
		DailyNew:    500,
		DailyReview: 1000,
	})
	if err != nil {
		t.Fatalf("wide plan: %v", err)
	}
	if wide.TodayRemNew != 5 || wide.TodayRemReview != 1 {
		t.Fatalf("capped badges = new %d review %d, want 5/1", wide.TodayRemNew, wide.TodayRemReview)
	}
}

// ── Exams ────────────────────────────────────────────────────────────────────────────────

// TestQuizV2Exam covers assembling a paper, grading it, and reading it back from history.
//
// TestQuizV2Exam 覆盖组卷、判分，以及从历史里读回。
func TestQuizV2Exam(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	start, err := svc.StartExam(ctx, "p1", dto.QuizExamStartReq{
		Title: "期末模考", Mode: "exam", Bank: "oral", Count: 5, DurationMin: 30,
	})
	if err != nil {
		t.Fatalf("start exam: %v", err)
	}
	if start.TotalCount != 5 || len(start.Questions) != 5 {
		t.Fatalf("paper = %d/%d, want 5/5", start.TotalCount, len(start.Questions))
	}
	if start.DurationSec != 1800 {
		t.Fatalf("duration = %d, want 1800", start.DurationSec)
	}
	if start.SessionSeed == "" {
		t.Fatal("session seed must be filled")
	}

	answers := map[string]string{}
	ratings := map[string]int{}
	for _, q := range start.Questions {
		if !qv2IsSubjective(q.QMode, q.TypeStr) {
			answers[q.QID] = q.Answer
		} else {
			ratings[q.QID] = FSRSRatingEasy
		}
	}
	result, err := svc.SubmitExam(ctx, "p1", dto.QuizExamSubmitReq{
		Title: "期末模考", Mode: "exam", DurationSec: 600, Answers: answers, SelfRatings: ratings,
	})
	if err != nil {
		t.Fatalf("submit exam: %v", err)
	}
	if result.SessionID == "" {
		t.Fatal("session id must be filled")
	}
	if result.TotalCount != 5 || result.CorrectCount != 5 || result.WrongCount != 0 {
		t.Fatalf("result = total %d correct %d wrong %d", result.TotalCount, result.CorrectCount, result.WrongCount)
	}
	if result.Accuracy != 1 {
		t.Fatalf("accuracy = %v, want 1", result.Accuracy)
	}
	if len(result.TypeStats) == 0 {
		t.Fatal("type stats must not be empty")
	}

	history, err := svc.ListExamHistory(ctx, "p1", 10)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("history rows = %d, want 1", len(history))
	}
	if history[0].SessionID != result.SessionID || history[0].CorrectCount != 5 {
		t.Fatalf("history row = %+v", history[0])
	}

	// A wrong paper must report the wrong ids and feed the wrong book.
	//
	// 答错的试卷必须报出错题 id，并写进错题本。
	start2, err := svc.StartExam(ctx, "p1", dto.QuizExamStartReq{Bank: "oral", Count: 2})
	if err != nil {
		t.Fatalf("start exam 2: %v", err)
	}
	badAnswers := map[string]string{}
	for _, q := range start2.Questions {
		if !qv2IsSubjective(q.QMode, q.TypeStr) {
			badAnswers[q.QID] = "Z"
		}
	}
	bad, err := svc.SubmitExam(ctx, "p1", dto.QuizExamSubmitReq{Title: "错卷", Answers: badAnswers})
	if err != nil {
		t.Fatalf("submit bad exam: %v", err)
	}
	if bad.CorrectCount != 0 || len(bad.WrongQIDs) != bad.TotalCount {
		t.Fatalf("bad result = correct %d wrong ids %d total %d", bad.CorrectCount, len(bad.WrongQIDs), bad.TotalCount)
	}
	if bad.Accuracy != 0 {
		t.Fatalf("bad accuracy = %v, want 0", bad.Accuracy)
	}
	history, err = svc.ListExamHistory(ctx, "p1", 10)
	if err != nil {
		t.Fatalf("history 2: %v", err)
	}
	if len(history) != 2 {
		t.Fatalf("history rows = %d, want 2", len(history))
	}

	// A paper submitted with its full qid list must count every question, including the ones
	// the reader never answered: an exam is the whole paper, not the part that was filled in.
	//
	// 带着完整 qid 列表交卷时，卷子上的每一题都要计入，包括读者完全没答的题：
	// 一场考试是整张卷子，而不是填了的那部分。
	start3, err := svc.StartExam(ctx, "p1", dto.QuizExamStartReq{Bank: "oral", Count: 3})
	if err != nil {
		t.Fatalf("start exam 3: %v", err)
	}
	qids := make([]string, 0, len(start3.Questions))
	partialAnswers := map[string]string{}
	skipped := false
	for _, q := range start3.Questions {
		qids = append(qids, q.QID)
		if qv2IsSubjective(q.QMode, q.TypeStr) {
			continue
		}
		if !skipped {
			skipped = true
			continue
		}
		partialAnswers[q.QID] = q.Answer
	}
	partial, err := svc.SubmitExam(ctx, "p1", dto.QuizExamSubmitReq{
		Title: "半卷", QIDs: qids, Answers: partialAnswers,
	})
	if err != nil {
		t.Fatalf("submit partial exam: %v", err)
	}
	if partial.TotalCount != len(qids) {
		t.Fatalf("partial paper total = %d, want %d", partial.TotalCount, len(qids))
	}
	if partial.AnsweredCount != len(partialAnswers) {
		t.Fatalf("partial paper answered = %d, want %d", partial.AnsweredCount, len(partialAnswers))
	}
	if partial.CorrectCount != len(partialAnswers) {
		t.Fatalf("partial paper correct = %d, want %d", partial.CorrectCount, len(partialAnswers))
	}
	if partial.WrongCount != len(qids)-len(partialAnswers) {
		t.Fatalf("partial paper wrong = %d, want %d", partial.WrongCount, len(qids)-len(partialAnswers))
	}
}

// ── Migration and export ─────────────────────────────────────────────────────────────────

// TestQuizV2MigrateAndExport covers the local wrong-book import and the Markdown export.
//
// TestQuizV2MigrateAndExport 覆盖本地错题本导入与 Markdown 导出。
func TestQuizV2MigrateAndExport(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	migrated, err := svc.MigrateLocalWrongBook(ctx, "p1", []dto.QuizLocalMigrateItem{
		{ID: "q1", WrongCount: 2, IsFavorite: true, UserChoice: "B"},
		{Stem: "牙周袋", WrongCount: 1},
		{ID: "ghost", Stem: "题库里没有这道题", WrongCount: 1},
	})
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if migrated.Received != 3 || migrated.Matched != 2 || migrated.Unmatched != 1 {
		t.Fatalf("migrated = %+v, want 3/2/1", migrated)
	}

	state, err := svc.qv2LoadState(ctx, "p1", "q1")
	if err != nil || state == nil {
		t.Fatalf("state after migrate: %v %+v", err, state)
	}
	if !state.IsWrongBook || !state.IsFavorite || state.WrongCount != 2 {
		t.Fatalf("state = %+v", state)
	}
	if state.Status != QuizStatusWrong {
		t.Fatalf("status = %d, want wrong", state.Status)
	}

	name, body, err := svc.ExportMarkdown(ctx, "p1", "wrong")
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if !strings.HasSuffix(name, ".md") {
		t.Fatalf("filename = %q", name)
	}
	if !strings.Contains(body, "错题本") {
		t.Fatalf("export body has no title:\n%s", body)
	}
	if !strings.Contains(body, "牙釉质") {
		t.Fatalf("export body has no options:\n%s", body)
	}
	if !strings.Contains(body, "牙周袋") {
		t.Fatalf("export body has no subjective question:\n%s", body)
	}
	if !strings.Contains(body, "共 2 题") {
		t.Fatalf("export should hold the two migrated questions:\n%s", body)
	}

	favName, favBody, err := svc.ExportMarkdown(ctx, "p1", "favorite")
	if err != nil {
		t.Fatalf("export favourite: %v", err)
	}
	if !strings.Contains(favName, "favorite") || !strings.Contains(favBody, "收藏") {
		t.Fatalf("favourite export = %q\n%s", favName, favBody)
	}
}

// ── Availability ─────────────────────────────────────────────────────────────────────────

// TestQuizV2UnavailableBank keeps the "start the service first, copy the bank later" path
// working: no bank means a page that says so, not an error.
//
// TestQuizV2UnavailableBank 让「先启服务、后传题库」的路径可用：没有题库只意味着页面这样说明，
// 而不是一个错误。
func TestQuizV2UnavailableBank(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.BlogConfig{
		QuizBankPath:   filepath.Join(dir, "missing.sqlite3"),
		QuizUserDBPath: filepath.Join(dir, "quiz-user.sqlite3"),
	}
	svc := NewQuizV2Service(cfg, "", zap.NewNop())
	defer svc.Close()
	ctx := context.Background()

	if svc.Available() {
		t.Fatal("a missing bank must not be available")
	}
	boot, err := svc.Bootstrap(ctx, "default")
	if err != nil {
		t.Fatalf("bootstrap without a bank: %v", err)
	}
	if boot.Available {
		t.Fatal("bootstrap must report the bank as unavailable")
	}
	if boot.GateEnabled {
		t.Fatal("gate should be off")
	}
	if _, err := svc.QueryQuestions(ctx, "default", dto.QuizQueryReq{}); err == nil {
		t.Fatal("querying without a bank must fail")
	}

	// Drop the bank in place: the same service must pick it up without a restart.
	//
	// 把题库放进去：同一个服务必须无需重启就能用上它。
	qv2BuildTestBank(t, cfg.QuizBankPath)
	if !svc.Available() {
		t.Fatal("the bank should become available after the file appears")
	}
	boot, err = svc.Bootstrap(ctx, "default")
	if err != nil {
		t.Fatalf("bootstrap after the bank appeared: %v", err)
	}
	if !boot.Available || len(boot.Banks) != 1 || boot.Banks[0].QuestionCount != 7 {
		t.Fatalf("bootstrap after bank = %+v", boot)
	}
}

// TestQuizV2BootstrapCounters checks the dashboard numbers.
//
// TestQuizV2BootstrapCounters 检查仪表盘数字。
func TestQuizV2BootstrapCounters(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "统计", Scope: dto.QuizPlanScope{Banks: []string{"oral"}}, DailyNew: 5, DailyReview: 5,
	})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "A", PlanID: plan.PlanID}); err != nil {
		t.Fatalf("answer right: %v", err)
	}
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q2", Choice: "C", PlanID: plan.PlanID}); err != nil {
		t.Fatalf("answer wrong: %v", err)
	}
	if _, err := svc.UpdateMeta(ctx, "p1", dto.QuizMetaReq{QID: "q3", IsFavorite: qv2BoolPtr(true)}); err != nil {
		t.Fatalf("favourite: %v", err)
	}

	boot, err := svc.Bootstrap(ctx, "p1")
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if boot.TotalDone != 2 || boot.TotalCorrect != 1 {
		t.Fatalf("totals = done %d correct %d, want 2/1", boot.TotalDone, boot.TotalCorrect)
	}
	if boot.WrongBookCount != 1 {
		t.Fatalf("wrong book = %d, want 1", boot.WrongBookCount)
	}
	if boot.FavoriteCount != 1 {
		t.Fatalf("favourites = %d, want 1", boot.FavoriteCount)
	}
	if boot.TodayDone != 2 || boot.TodayCorrect != 1 {
		t.Fatalf("today = done %d correct %d, want 2/1", boot.TodayDone, boot.TodayCorrect)
	}
	if len(boot.Banks) != 1 || boot.Banks[0].DoneCount != 2 || boot.Banks[0].WrongCount != 1 {
		t.Fatalf("bank summary = %+v", boot.Banks)
	}
	if len(boot.Plans) != 1 {
		t.Fatalf("plans = %d, want 1", len(boot.Plans))
	}
}

// TestQuizV2ScopeIDReducesTreeNodeIDs pins the boundary between the tree's node ids and the
// question bank's columns. It is a table rather than a real-bank test so a future node-id shape
// fails here in milliseconds, with the exact input named.
//
// TestQuizV2ScopeIDReducesTreeNodeIDs 钉住目录节点 id 与题库列之间的那条边界。用表驱动而不是
// 真实题库，是为了将来节点 id 的形状再变时，这里能在毫秒内失败并指出确切的输入。
func TestQuizV2ScopeIDReducesTreeNodeIDs(t *testing.T) {
	cases := map[string]string{
		"kaoyan:c:66002":       "66002",
		"kaoyan:s:66":          "66",
		"school:c:15001":       "15001",
		"school:s:15":          "15",
		"assistant:c:7001":     "7001",
		"66002":                "66002",
		"  66  ":               "66",
		"口腔解剖生理学":              "口腔解剖生理学",
		"school:c:15001:extra": "extra",
		"":                     "",
	}
	for in, want := range cases {
		if got := qv2ScopeID(in); got != want {
			t.Errorf("qv2ScopeID(%q) = %q, want %q", in, got, want)
		}
	}

	got := qv2ScopeIDs([]string{"kaoyan:s:66", "66", " kaoyan:s:61 ", "", "kaoyan:s:66"})
	want := []string{"66", "61"}
	if len(got) != len(want) {
		t.Fatalf("qv2ScopeIDs = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("qv2ScopeIDs = %v, want %v", got, want)
		}
	}
}

// ── Wave 1 Backend Enhancements ──────────────────────────────────────────────────────────

func TestQuizV2ConfigAITipQR(t *testing.T) {
	var cfg config.BlogConfig
	if got := cfg.AITipQRFile(); got != config.DefaultAITipQRPath {
		t.Fatalf("default AITipQRFile = %q, want %q", got, config.DefaultAITipQRPath)
	}
	cfg.AITipQRPath = "   "
	if got := cfg.AITipQRFile(); got != config.DefaultAITipQRPath {
		t.Fatalf("blank AITipQRFile = %q, want default", got)
	}
	cfg.AITipQRPath = " storage/uploads/custom-tip.png "
	if got := cfg.AITipQRFile(); got != "storage/uploads/custom-tip.png" {
		t.Fatalf("custom AITipQRFile = %q, want trimmed path", got)
	}
}

func TestFSRSMasteredAndFormat(t *testing.T) {
	now := int64(1_700_000_000)

	// Fresh card graduated directly with FSRSRatingMastered (5).
	fresh := FSRSSchedule(FSRSCard{}, FSRSRatingMastered, now)
	if fresh.State != FSRSStateReview {
		t.Fatalf("fresh mastered state = %d, want %d", fresh.State, FSRSStateReview)
	}
	if fresh.Reps != 1 {
		t.Fatalf("fresh mastered reps = %d, want 1", fresh.Reps)
	}
	if fresh.Stability != 3650 {
		t.Fatalf("fresh mastered stability = %v, want 3650", fresh.Stability)
	}
	if fresh.DueAt != now+3650*86400 {
		t.Fatalf("fresh mastered dueAt = %d, want %d", fresh.DueAt, now+3650*86400)
	}
	if fresh.LastReviewAt != now {
		t.Fatalf("fresh mastered lastReviewAt = %d, want %d", fresh.LastReviewAt, now)
	}
	if fresh.Difficulty < 1.0 || fresh.Difficulty > 10.0 {
		t.Fatalf("fresh mastered difficulty out of range: %v", fresh.Difficulty)
	}
	if got := FormatNextInterval(now, fresh.DueAt); got != "已掌握，不再推送" {
		t.Fatalf("mastered label = %q, want 已掌握，不再推送", got)
	}

	// Existing card drops difficulty by 1.5 (clamped to [1,10]) and bumps reps.
	prev := FSRSCard{State: FSRSStateLearning, Stability: 2.0, Difficulty: 6.0, Reps: 3, LastReviewAt: now - 86400}
	grad := FSRSSchedule(prev, FSRSRatingMastered, now)
	if grad.Reps != 4 || grad.Difficulty != 4.5 || grad.Stability != 3650 || grad.State != FSRSStateReview {
		t.Fatalf("graduated card = %+v", grad)
	}

	// Threshold boundary for FormatNextInterval: >= 5 years => "已掌握，不再推送", < 5 years => years.
	if got := FormatNextInterval(now, now+365*5*86400); got != "已掌握，不再推送" {
		t.Fatalf("5y label = %q, want 已掌握，不再推送", got)
	}
	if got := FormatNextInterval(now, now+365*4*86400); got != "4 年后复习" {
		t.Fatalf("4y label = %q, want 4 年后复习", got)
	}
}

func TestQuizV2SkipTomorrowOnFirstRightAndMigration(t *testing.T) {
	dir := t.TempDir()
	bankPath := filepath.Join(dir, "quiz-bank.sqlite3")
	userPath := filepath.Join(dir, "quiz-user.sqlite3")
	qv2BuildTestBank(t, bankPath)

	// Simulate an existing production database built before skip_tomorrow existed.
	legacyDB, err := sql.Open(gosqlite.DriverName, qv2DSN(userPath, "journal_mode(WAL)", "busy_timeout(5000)"))
	if err != nil {
		t.Fatalf("open legacy db: %v", err)
	}
	_, err = legacyDB.Exec(`CREATE TABLE quiz_plans (
		plan_id        TEXT PRIMARY KEY,
		profile_id     TEXT NOT NULL,
		name           TEXT NOT NULL DEFAULT '',
		scope_json     TEXT NOT NULL DEFAULT '{}',
		q_modes_json   TEXT NOT NULL DEFAULT '[]',
		type_strs_json TEXT NOT NULL DEFAULT '[]',
		daily_new      INTEGER NOT NULL DEFAULT 0,
		daily_review   INTEGER NOT NULL DEFAULT 0,
		is_active      INTEGER NOT NULL DEFAULT 0,
		created_at     INTEGER NOT NULL DEFAULT 0,
		updated_at     INTEGER NOT NULL DEFAULT 0
	)`)
	if err != nil {
		t.Fatalf("create legacy table: %v", err)
	}
	_, err = legacyDB.Exec(`INSERT INTO quiz_plans
		(plan_id, profile_id, name, scope_json, daily_new, daily_review, is_active, created_at, updated_at)
		VALUES ('legacy-plan', 'p1', '老计划', '{"banks":["oral"]}', 10, 20, 1, 100, 100)`)
	if err != nil {
		t.Fatalf("insert legacy plan: %v", err)
	}
	_ = legacyDB.Close()

	cfg := &config.BlogConfig{QuizBankPath: bankPath, QuizUserDBPath: userPath}
	svc := NewQuizV2Service(cfg, "secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	ctx := context.Background()

	// Migrated legacy plan must default SkipTomorrowOnFirstRight to true.
	plans, err := svc.ListPlans(ctx, "p1")
	if err != nil || len(plans) != 1 {
		t.Fatalf("list migrated plans = %d, err = %v", len(plans), err)
	}
	if !plans[0].SkipTomorrowOnFirstRight {
		t.Fatal("legacy plan must default SkipTomorrowOnFirstRight=true after migration")
	}

	// First-learn objective right answer on skip_tomorrow=true plan => promoted to Easy, whose
	// FSRS-5 first stability is 16-2*bankDiff days (q1 is difficulty 2, so 12 days).
	ans1, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "A", PlanID: "legacy-plan",
	})
	if err != nil {
		t.Fatalf("submit q1 right: %v", err)
	}
	if ans1.SRS == nil || ans1.SRS.Stability != 12.0 || ans1.SRS.LastInterval < 11 || ans1.SRS.LastInterval > 13 {
		t.Fatalf("first-right with skip_tomorrow=true should promote to Easy (S0=12d), got %+v", ans1.SRS)
	}

	// First-learn objective wrong answer schedules to nextRefresh; subsequent right answer has existing card => NOT promoted!
	ans2Wrong, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q2", Choice: "A", PlanID: "legacy-plan",
	})
	if err != nil {
		t.Fatalf("submit q2 wrong: %v", err)
	}
	if ans2Wrong.SRS == nil || ans2Wrong.SRS.NextLabel != "明天复习" {
		t.Fatalf("first-wrong should schedule to tomorrow review, got %+v", ans2Wrong.SRS)
	}
	ans2Right, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q2", Choice: "AB", PlanID: "legacy-plan",
	})
	if err != nil {
		t.Fatalf("submit q2 right on 2nd try: %v", err)
	}
	if ans2Right.SRS == nil || ans2Right.SRS.NextLabel != "明天复习" {
		t.Fatalf("retry right after wrong should NOT skip tomorrow, got %+v", ans2Right.SRS)
	}

	// First-learn subjective Good with active plan (no PlanID passed) => promoted to Easy.
	// q4 is difficulty 4, so Easy's first stability is 16-2*4 = 8 days.
	ans4, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q4", Rating: FSRSRatingGood,
	})
	if err != nil {
		t.Fatalf("submit subjective q4 good: %v", err)
	}
	if ans4.SRS == nil || ans4.SRS.Stability != 8.0 || ans4.SRS.LastInterval < 7 || ans4.SRS.LastInterval > 9 {
		t.Fatalf("subjective first-good under active skip_tomorrow plan should be Easy (S0=8d), got %+v", ans4.SRS)
	}

	// Update plan explicitly disabling SkipTomorrowOnFirstRight, then update again with nil (must preserve false).
	disabled, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		PlanID:                   "legacy-plan",
		Name:                     "老计划-关减负",
		Scope:                    dto.QuizPlanScope{Banks: []string{"oral"}},
		DailyNew:                 10,
		DailyReview:              20,
		SkipTomorrowOnFirstRight: qv2BoolPtr(false),
	})
	if err != nil || disabled.SkipTomorrowOnFirstRight {
		t.Fatalf("disabled plan = %+v, err = %v", disabled, err)
	}
	preserved, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		PlanID:      "legacy-plan",
		Name:        "老计划-保留原值",
		Scope:       dto.QuizPlanScope{Banks: []string{"oral"}},
		DailyNew:    12,
		DailyReview: 20,
	})
	if err != nil || preserved.SkipTomorrowOnFirstRight {
		t.Fatalf("nil SkipTomorrowOnFirstRight on update must preserve false, got %+v, err=%v", preserved, err)
	}

	// First-learn objective right when skip_tomorrow=false => stays Good (明天复习).
	ans3, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q3", Choice: "B", PlanID: "legacy-plan",
	})
	if err != nil {
		t.Fatalf("submit q3 right: %v", err)
	}
	if ans3.SRS == nil || ans3.SRS.NextLabel != "3 天后复习" || ans3.SRS.Stability != qv2Round2(fsrs5W[2]) {
		t.Fatalf("first-right with skip_tomorrow=false should stay Good (S0=w2), got %+v", ans3.SRS)
	}

	// AdjustSRS rating=5 (Mastered) on both an existing wrong card and a brand-new card.
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q5", Choice: "A"}); err != nil {
		t.Fatalf("wrong q5: %v", err)
	}
	adj5, err := svc.AdjustSRS(ctx, "p1", dto.QuizSRSAdjustReq{QID: "q5", Rating: FSRSRatingMastered})
	if err != nil {
		t.Fatalf("adjust q5 mastered: %v", err)
	}
	if adj5.NextLabel != "已毕业，约 10 年后复习" || adj5.Stability != 3650 {
		t.Fatalf("adj5 = %+v", adj5)
	}
	st5, err := svc.qv2LoadState(ctx, "p1", "q5")
	if err != nil || st5 == nil || st5.Status != QuizStatusMastered || st5.IsWrongBook {
		t.Fatalf("q5 state after rating=5 = %+v, err=%v", st5, err)
	}

	// AdjustSRS rating=5 on q7 (never answered before) must also write status=1, is_wrong_book=0.
	adj7, err := svc.AdjustSRS(ctx, "p1", dto.QuizSRSAdjustReq{QID: "q7", Rating: FSRSRatingMastered})
	if err != nil || adj7.NextLabel != "已毕业，约 10 年后复习" {
		t.Fatalf("adj7 = %+v, err=%v", adj7, err)
	}
	st7, err := svc.qv2LoadState(ctx, "p1", "q7")
	if err != nil || st7 == nil || st7.Status != QuizStatusMastered || st7.IsWrongBook {
		t.Fatalf("q7 state after rating=5 = %+v, err=%v", st7, err)
	}
	if _, err := svc.AdjustSRS(ctx, "p1", dto.QuizSRSAdjustReq{QID: "q7", Rating: 6}); err == nil {
		t.Fatal("rating 6 must be rejected")
	}
}

func TestQuizV2RandomQuestionsAndPrefs(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	// Cloud prefs round-trip with RandomConfig.
	wantCfg := &dto.QuizRandomConfig{
		Scope:        dto.QuizPlanScope{Banks: []string{"oral"}, Subjects: []string{"S1"}},
		QModes:       []int{QuizQModeSingle, QuizQModeMulti},
		Count:        25,
		PreferUndone: true,
	}
	if err := svc.SavePrefs(ctx, "p1", dto.QuizUserPrefs{
		AutoNext:     true,
		FontSize:     "md",
		RandomConfig: wantCfg,
	}); err != nil {
		t.Fatalf("save prefs with randomConfig: %v", err)
	}
	loadedPrefs, err := svc.qv2LoadPrefs(ctx, "p1")
	if err != nil || loadedPrefs.RandomConfig == nil {
		t.Fatalf("load prefs randomConfig = %+v, err=%v", loadedPrefs.RandomConfig, err)
	}
	if loadedPrefs.RandomConfig.Count != 25 || !loadedPrefs.RandomConfig.PreferUndone || len(loadedPrefs.RandomConfig.QModes) != 2 {
		t.Fatalf("randomConfig mismatch = %+v", loadedPrefs.RandomConfig)
	}

	// Mark 3 questions done (q1, q2, q3); 4 remain undone (q4, q5, q6, q7).
	for _, qid := range []string{"q1", "q2", "q3"} {
		if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: qid, Choice: "A"}); err != nil {
			t.Fatalf("answer %s: %v", qid, err)
		}
	}
	// Request count=2 (clamped to 5) with PreferUndone=true => all 4 undone MUST be present + 1 done!
	resp, err := svc.RandomQuestions(ctx, "p1", dto.QuizRandomConfig{
		Scope:        dto.QuizPlanScope{Banks: []string{"oral"}},
		Count:        2,
		PreferUndone: true,
	})
	if err != nil {
		t.Fatalf("random questions: %v", err)
	}
	if resp.TotalInScope != 7 || resp.Count != 5 || len(resp.Questions) != 5 {
		t.Fatalf("random resp = total %d count %d len %d, want 7/5/5", resp.TotalInScope, resp.Count, len(resp.Questions))
	}
	pos := map[string]int{}
	for i, q := range resp.Questions {
		pos[q.QID] = i
	}
	for _, undoneQ := range []string{"q4", "q5", "q6", "q7"} {
		if _, ok := pos[undoneQ]; !ok {
			t.Fatalf("PreferUndone=true missed undone question %s; got %v", undoneQ, pos)
		}
	}
	// q5 and q6 belong to group g-a34 => must be adjacent and q5 before q6.
	if pos["q6"]-pos["q5"] != 1 {
		t.Fatalf("group g-a34 members not adjacent in order: q5=%d, q6=%d", pos["q5"], pos["q6"])
	}

	// Mode filter + scope check: only subjective in S1 => TotalInScope=1, Count=1.
	subjResp, err := svc.RandomQuestions(ctx, "p1", dto.QuizRandomConfig{
		Scope:        dto.QuizPlanScope{Subjects: []string{"S1"}},
		QModes:       []int{QuizQModeSubjective},
		Count:        20,
		PreferUndone: false,
	})
	if err != nil {
		t.Fatalf("random subjective: %v", err)
	}
	if subjResp.TotalInScope != 1 || subjResp.Count != 1 || subjResp.Questions[0].QID != "q4" {
		t.Fatalf("random subjective = %+v", subjResp)
	}
}

func TestQuizV2PlanAnalytics(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name:        "口腔全科冲刺",
		Scope:       dto.QuizPlanScope{Banks: []string{"oral"}},
		DailyNew:    2,
		DailyReview: 10,
		SetActive:   true,
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}

	now := time.Now().Unix()
	_, dayStartUnix, _ := qv2StudyDayBounds(now, 2)
	todayStart := time.Unix(dayStartUnix, 0)

	db, err := svc.user()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}

	// Seed states and SRS cards covering every single mastery bucket and forecast window:
	// q1 (C1): mastered via stability=3650 (excluded from forecast7d!)
	// q2 (C1): reviewing (state=2, stability=6), due tomorrow (offset=1)
	// q3 (C2): learning (state=1, stability=1), due today/overdue (offset=0)
	// q4 (C2): mastered via no-SRS-card rule (status=1, streak_correct=2)
	// q5 (C3): mastered via stability=25, due in 4 days (offset=4)
	// q6 (C3): learning wrong (state=3, stability=0.2, status=3, is_wrong_book=1), due in 10 min (offset=0)
	// q7 (C3): unlearned (no state, no card)
	seedState := func(qid string, status, attempts, wrong, streak, isWrong int) {
		t.Helper()
		_, err := db.Exec(`INSERT INTO quiz_user_state
			(profile_id, qid, status, last_choice, last_correct, attempt_count, wrong_count, streak_correct, is_wrong_book, is_favorite, note_text, updated_at)
			VALUES ('p1', ?, ?, '', ?, ?, ?, ?, ?, 0, '', ?)`,
			qid, status, qv2BoolToInt(status == QuizStatusMastered), attempts, wrong, streak, isWrong, now)
		if err != nil {
			t.Fatalf("seed state %s: %v", qid, err)
		}
	}
	seedCard := func(qid string, state int, stability float64, dueAt, lastRev int64) {
		t.Helper()
		_, err := db.Exec(`INSERT INTO quiz_srs_cards
			(profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at)
			VALUES ('p1', ?, ?, ?, 5.0, 2, 0, ?, ?)`,
			qid, state, stability, dueAt, lastRev)
		if err != nil {
			t.Fatalf("seed card %s: %v", qid, err)
		}
	}

	seedState("q1", QuizStatusMastered, 1, 0, 1, 0)
	seedCard("q1", FSRSStateReview, 3650, now+3650*86400, now)

	seedState("q2", QuizStatusMastered, 2, 0, 2, 0)
	seedCard("q2", FSRSStateReview, 6, todayStart.AddDate(0, 0, 1).Unix()+3600, now-86400)

	seedState("q3", QuizStatusMastered, 1, 0, 1, 0)
	seedCard("q3", FSRSStateLearning, 1, todayStart.Unix()-120, now-86400)

	seedState("q4", QuizStatusMastered, 2, 0, 2, 0)

	seedState("q5", QuizStatusMastered, 3, 0, 3, 0)
	seedCard("q5", FSRSStateReview, 25, todayStart.AddDate(0, 0, 4).Unix()+3600, now-86400)

	seedState("q6", QuizStatusWrong, 1, 1, 0, 1)
	seedCard("q6", FSRSStateRelearning, 0.2, todayStart.Unix()+600, now)

	// Seed daily logs: today, yesterday, 2 days ago (streak = 3), plus 5 days ago (4 active days in 14d).
	seedLog := func(offsetDays, newDone, revDone, okDone, badDone int) {
		t.Helper()
		ymd := todayStart.AddDate(0, 0, offsetDays).Format(qv2DayLayout)
		_, err := db.Exec(`INSERT INTO quiz_plan_daily_logs
			(profile_id, plan_id, day_ymd, new_done, review_done, correct_done, wrong_done)
			VALUES ('p1', ?, ?, ?, ?, ?, ?)`, plan.PlanID, ymd, newDone, revDone, okDone, badDone)
		if err != nil {
			t.Fatalf("seed log %d: %v", offsetDays, err)
		}
	}
	seedLog(0, 2, 2, 3, 1)  // total 4, acc 75%
	seedLog(-1, 3, 1, 4, 0) // total 4, acc 100%
	seedLog(-2, 1, 1, 1, 1) // total 2, acc 50%
	seedLog(-5, 2, 0, 2, 0) // total 2, acc 100%

	// Seed today's AI advice cache.
	todayYmd := todayStart.Format(qv2DayLayout)
	if err := svc.SavePlanAIAdviceCache(ctx, "p1", plan.PlanID, todayYmd, "1. 重点复习病例串题", "deepseek-chat"); err != nil {
		t.Fatalf("save advice cache: %v", err)
	}

	got, err := svc.GetPlanAnalytics(ctx, "p1", plan.PlanID)
	if err != nil {
		t.Fatalf("GetPlanAnalytics: %v", err)
	}

	// Mastery exact 4-bucket invariant.
	m := got.Mastery
	if m.Total != 7 || m.Unlearned != 1 || m.Learning != 2 || m.Reviewing != 1 || m.Mastered != 3 {
		t.Fatalf("Mastery = %+v, want total=7 unlearned=1 learning=2 reviewing=1 mastered=3", m)
	}
	if m.Unlearned+m.Learning+m.Reviewing+m.Mastered != m.Total {
		t.Fatalf("Mastery buckets do not sum to Total: %+v", m)
	}

	// Forecast 7d: offset 0 = 2 (q3+q6), offset 1 = 1 (q2), offset 4 = 1 (q5); q1 (stability 3650) excluded.
	if len(got.Forecast7d) != 7 {
		t.Fatalf("Forecast7d len = %d, want 7", len(got.Forecast7d))
	}
	if got.Forecast7d[0].Label != "今日" || got.Forecast7d[0].DueCount != 2 {
		t.Fatalf("Forecast7d[0] = %+v, want 今日/2", got.Forecast7d[0])
	}
	if got.Forecast7d[1].Label != "明天" || got.Forecast7d[1].DueCount != 1 {
		t.Fatalf("Forecast7d[1] = %+v, want 明天/1", got.Forecast7d[1])
	}
	if got.Forecast7d[2].Label != "后天" || got.Forecast7d[3].Label != "第4天" {
		t.Fatalf("Forecast7d labels = %q, %q", got.Forecast7d[2].Label, got.Forecast7d[3].Label)
	}
	if got.Forecast7d[4].DueCount != 1 {
		t.Fatalf("Forecast7d[4] = %+v, want dueCount=1", got.Forecast7d[4])
	}

	// Trend 14d: continuous 14 days ending today.
	if len(got.Trend14d) != 14 {
		t.Fatalf("Trend14d len = %d, want 14", len(got.Trend14d))
	}
	lastDay := got.Trend14d[13]
	if lastDay.DayYmd != todayYmd || lastDay.NewDone != 2 || lastDay.ReviewDone != 2 || lastDay.Accuracy != 75 {
		t.Fatalf("Trend14d[13] = %+v", lastDay)
	}

	// Summary KPIs.
	if got.Summary.TotalDone != 6 || got.Summary.WrongBookInScope != 1 || got.Summary.StreakDays != 3 {
		t.Fatalf("Summary = %+v, want totalDone=6 wrongBook=1 streak=3", got.Summary)
	}
	if got.Summary.AvgDaily != 3 { // (4+4+2+2)/4 = 3.0
		t.Fatalf("AvgDaily = %v, want 3", got.Summary.AvgDaily)
	}
	if got.Summary.EstimatedFinishDays != 1 { // ceil(1 / 2) = 1
		t.Fatalf("EstimatedFinishDays = %d, want 1", got.Summary.EstimatedFinishDays)
	}
	if got.Summary.OverallAccuracy != qv2Round2(500.0/6.0) {
		t.Fatalf("OverallAccuracy = %v, want %.2f", got.Summary.OverallAccuracy, qv2Round2(500.0/6.0))
	}

	// WeakNodes sorted by accuracy ASC, wrongCount DESC => C3 (50%, wrong 1) must be first.
	if len(got.WeakNodes) != 3 {
		t.Fatalf("WeakNodes len = %d, want 3: %+v", len(got.WeakNodes), got.WeakNodes)
	}
	if got.WeakNodes[0].NodeID != "C3" || got.WeakNodes[0].Accuracy != 50 || got.WeakNodes[0].WrongCount != 1 {
		t.Fatalf("WeakNodes[0] = %+v, want C3 acc=50 wrong=1", got.WeakNodes[0])
	}

	// Cached AI advice populated.
	if got.CachedAdvice != "1. 重点复习病例串题" || got.AdviceDayYmd != todayYmd {
		t.Fatalf("cached advice = (%q, %q)", got.CachedAdvice, got.AdviceDayYmd)
	}
}

func TestAskDirectCompletionExtraBodyAndFailover(t *testing.T) {
	// Route 1 fails with HTTP 429 (should immediately failover to route 2).
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	defer failSrv.Close()

	var capturedBody map[string]any
	var capturedSession string
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedSession = r.Header.Get("x-opencode-session")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &capturedBody)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"thinking\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"1. 建议先复盘牙周章节\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer okSrv.Close()

	routes := []AskRoute{
		{Name: "primary", BaseURL: failSrv.URL, APIKey: "k1", Model: "m1", Retries: 1},
		{
			Name:    "deepseek-official",
			BaseURL: okSrv.URL,
			APIKey:  "k2",
			Model:   "deepseek-chat",
			Headers: map[string]string{"x-opencode-session": "${uuid}"},
			ExtraBody: map[string]any{
				"reasoning_effort": "medium",
			},
		},
	}

	text, model, err := AskDirectCompletion(context.Background(), routes, "系统指令", "用户摘要", 1024)
	if err != nil {
		t.Fatalf("AskDirectCompletion: %v", err)
	}
	if text != "1. 建议先复盘牙周章节" || model != "deepseek-chat" {
		t.Fatalf("got (%q, %q)", text, model)
	}
	if capturedBody["reasoning_effort"] != "medium" {
		t.Fatalf("ExtraBody reasoning_effort was not forwarded: %+v", capturedBody)
	}
	if gotMax, ok := capturedBody["max_tokens"].(float64); !ok || int(gotMax) != 1024 {
		t.Fatalf("max_tokens = %v, want 1024", capturedBody["max_tokens"])
	}
	if !askUUIDRe.MatchString(capturedSession) {
		t.Fatalf("header ${uuid} was not expanded: %q", capturedSession)
	}

	// Non-streaming JSON upstream response must also be parsed cleanly.
	jsonSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"1. 非流式响应正常"}}]}`)
	}))
	defer jsonSrv.Close()

	text2, model2, err := AskDirectCompletion(context.Background(), []AskRoute{
		{Name: "json-route", BaseURL: jsonSrv.URL, APIKey: "k", Model: "m-json", ExtraBody: map[string]any{"stream": false}},
	}, "sys", "usr", 512)
	if err != nil || text2 != "1. 非流式响应正常" || model2 != "m-json" {
		t.Fatalf("non-streaming AskDirectCompletion = (%q, %q, %v)", text2, model2, err)
	}
}

// ── Hot reload and the three-level tree ──────────────────────────────────────────────────

// qv2TestNode is one directory node of a fixture bank.
//
// qv2TestNode 是夹具题库的一个目录节点。
type qv2TestNode struct {
	NodeID, ParentID, Title, Identity string
	Level, SortOrder, QuestionCount   int
}

// qv2TestBank is one bank of a fixture file.
//
// qv2TestBank 是夹具文件中的一个库。
type qv2TestBank struct {
	Key, Name string
	Nodes     []qv2TestNode
	Questions []qv2TestQuestion
}

// qv2BuildBankFile writes a bank file holding every given bank. It is the multi-bank,
// multi-level counterpart of qv2BuildTestBank: the hot-reload test needs a replacement file
// with a second bank in it, and the tree test needs a real level-1 → level-2 → level-3
// directory rather than the flat two-level fixture.
//
// The file is built without WAL on purpose: the tests rename it into place while the service
// still holds the previous file open, and a stale -wal next to the target path would be
// replayed into the new file.
//
// qv2BuildBankFile 写出一个包含全部给定库的题库文件。它是 qv2BuildTestBank 的多库、多层版本：
// 热重载测试需要一份含第二个库的替换文件，树测试需要真正的 Level-1 → Level-2 → Level-3 目录，
// 而不是扁平的两层夹具。
//
// 文件刻意不用 WAL：测试会在服务仍持有上一个文件时把它重命名就位，而目标路径旁残留的 -wal
// 会被回放进新文件。
func qv2BuildBankFile(t *testing.T, path string, banks []qv2TestBank) {
	t.Helper()
	db, err := sql.Open(gosqlite.DriverName, qv2DSN(path, "busy_timeout(5000)"))
	if err != nil {
		t.Fatalf("open bank: %v", err)
	}
	defer db.Close()
	for _, stmt := range qv2TestBankSchema {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("create bank schema: %v", err)
		}
	}
	if _, err := db.Exec(`CREATE VIRTUAL TABLE quiz_questions_fts USING fts5(qid, stem, explanation, restore_text)`); err != nil {
		t.Fatalf("create fts: %v", err)
	}
	for i, b := range banks {
		if _, err := db.Exec(`INSERT INTO quiz_banks
			(bank_key, name, sort_order, question_count, subject_label, chapter_label)
			VALUES (?, ?, ?, ?, '学科', '章节')`,
			b.Key, b.Name, i+1, len(b.Questions)); err != nil {
			t.Fatalf("insert bank %s: %v", b.Key, err)
		}
		for _, n := range b.Nodes {
			if _, err := db.Exec(`INSERT INTO quiz_nodes
				(node_id, bank_key, parent_id, level, title, sort_order, question_count, identity_id)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				n.NodeID, b.Key, n.ParentID, n.Level, n.Title, n.SortOrder, n.QuestionCount, n.Identity); err != nil {
				t.Fatalf("insert node %s: %v", n.NodeID, err)
			}
		}
		for _, q := range b.Questions {
			qv2InsertTestQuestion(t, db, b.Key, q)
		}
	}
}

// qv2ChoiceQuestion builds one single-choice fixture question whose answer is A.
//
// qv2ChoiceQuestion 构造一道答案为 A 的单选夹具题。
func qv2ChoiceQuestion(qid, subjectID, subjectName, chapterID, chapterName string, sortOrder int) qv2TestQuestion {
	return qv2TestQuestion{
		QID: qid, RawID: "raw-" + qid,
		SubjectID: subjectID, SubjectName: subjectName,
		ChapterID: chapterID, ChapterName: chapterName,
		TypeStr: "单选题", SortOrder: sortOrder, QMode: QuizQModeSingle,
		Stem:        "题目 " + qid,
		OptionsJSON: `[{"key":"A","text":"对"},{"key":"B","text":"错"}]`,
		Answer:      "A", Explanation: "解析 " + qid,
	}
}

// qv2ThreeLevelBanks is the three-level fixture. "final" holds one year group (level 1), two
// papers (level 2) and three chapters (level 3); "other" deliberately reuses the chapter id
// "y1-1-01" so a cross-bank leak shows up as extra questions instead of passing silently.
//
// qv2ThreeLevelBanks 是三层夹具。「final」有一个年份组（Level 1）、两份卷（Level 2）与三个章节
// （Level 3）；「other」故意复用 chapter_id「y1-1-01」，使跨库串题会表现为多出来的题，
// 而不是静默通过。
func qv2ThreeLevelBanks() []qv2TestBank {
	return []qv2TestBank{
		{
			Key: "final", Name: "期末真题",
			Nodes: []qv2TestNode{
				{NodeID: "final:g:y1", Level: 1, Title: "2025 年真题", SortOrder: 1, QuestionCount: 5, Identity: "y1"},
				{NodeID: "final:s:y1-1", ParentID: "final:g:y1", Level: 2, Title: "第一单元", SortOrder: 1, QuestionCount: 3, Identity: "y1-1"},
				{NodeID: "final:s:y1-2", ParentID: "final:g:y1", Level: 2, Title: "第二单元", SortOrder: 2, QuestionCount: 2, Identity: "y1-2"},
				{NodeID: "final:c:y1-1-01", ParentID: "final:s:y1-1", Level: 3, Title: "牙体牙髓病学", SortOrder: 1, QuestionCount: 2, Identity: "y1-1-01"},
				{NodeID: "final:c:y1-1-02", ParentID: "final:s:y1-1", Level: 3, Title: "牙周病学", SortOrder: 2, QuestionCount: 1, Identity: "y1-1-02"},
				{NodeID: "final:c:y1-2-01", ParentID: "final:s:y1-2", Level: 3, Title: "口腔颌面外科学", SortOrder: 1, QuestionCount: 2, Identity: "y1-2-01"},
			},
			Questions: []qv2TestQuestion{
				qv2ChoiceQuestion("f1", "y1-1", "第一单元", "y1-1-01", "牙体牙髓病学", 1),
				qv2ChoiceQuestion("f2", "y1-1", "第一单元", "y1-1-01", "牙体牙髓病学", 2),
				qv2ChoiceQuestion("f3", "y1-1", "第一单元", "y1-1-02", "牙周病学", 3),
				qv2ChoiceQuestion("f4", "y1-2", "第二单元", "y1-2-01", "口腔颌面外科学", 4),
				qv2ChoiceQuestion("f5", "y1-2", "第二单元", "y1-2-01", "口腔颌面外科学", 5),
			},
		},
		{
			Key: "other", Name: "另一个库",
			Nodes: []qv2TestNode{
				{NodeID: "other:s:o1", Level: 1, Title: "撞号学科", SortOrder: 1, QuestionCount: 3, Identity: "o1"},
				{NodeID: "other:c:y1-1-01", ParentID: "other:s:o1", Level: 2, Title: "同号章节", SortOrder: 1, QuestionCount: 3, Identity: "y1-1-01"},
			},
			Questions: []qv2TestQuestion{
				qv2ChoiceQuestion("o1", "o1", "撞号学科", "y1-1-01", "同号章节", 1),
				qv2ChoiceQuestion("o2", "o1", "撞号学科", "y1-1-01", "同号章节", 2),
				qv2ChoiceQuestion("o3", "o1", "撞号学科", "y1-1-01", "同号章节", 3),
			},
		},
	}
}

// qv2ReloadBanks is the replacement file for the hot-reload test: the same "oral" bank the
// service already serves, plus a second bank it has never seen.
//
// qv2ReloadBanks 是热重载测试的替换文件：服务已在服务的同一个「oral」库，加上一个它从未见过的库。
func qv2ReloadBanks() []qv2TestBank {
	return []qv2TestBank{
		{
			Key: "oral", Name: "口腔题库",
			Nodes: []qv2TestNode{
				{NodeID: "n-s1", Level: 1, Title: "口腔修复学", SortOrder: 1, QuestionCount: 4, Identity: "S1"},
				{NodeID: "n-c1", ParentID: "n-s1", Level: 2, Title: "第一章 牙体解剖", SortOrder: 1, QuestionCount: 2, Identity: "C1"},
				{NodeID: "n-c2", ParentID: "n-s1", Level: 2, Title: "第二章 牙周", SortOrder: 2, QuestionCount: 2, Identity: "C2"},
				{NodeID: "n-s2", Level: 1, Title: "口腔颌面外科学", SortOrder: 2, QuestionCount: 3, Identity: "S2"},
			},
			Questions: qv2TestQuestions(),
		},
		{
			Key: "extra", Name: "新增题库",
			Nodes: []qv2TestNode{
				{NodeID: "extra:s:e1", Level: 1, Title: "新增学科", SortOrder: 1, QuestionCount: 2, Identity: "E1"},
				{NodeID: "extra:c:e1-1", ParentID: "extra:s:e1", Level: 2, Title: "新增章节", SortOrder: 1, QuestionCount: 2, Identity: "E1-1"},
			},
			Questions: []qv2TestQuestion{
				qv2ChoiceQuestion("x1", "E1", "新增学科", "E1-1", "新增章节", 1),
				qv2ChoiceQuestion("x2", "E1", "新增学科", "E1-1", "新增章节", 2),
			},
		},
	}
}

// qv2ForceBankCheck makes the next bank() call re-stat the file instead of trusting the
// two-second cache, so a test observes a reload immediately rather than after a sleep.
//
// qv2ForceBankCheck 使下一次 bank() 调用重新 stat 文件而不是相信两秒缓存，测试因此能立刻看到
// 一次重载，而不必 sleep。
func qv2ForceBankCheck(s *QuizV2Service) {
	s.bankMu.Lock()
	s.bankCheckedAt = time.Time{}
	s.bankMu.Unlock()
}

// qv2TreeNodesByID flattens a nested tree into node_id -> node.
//
// qv2TreeNodesByID 把嵌套的树摊平成 node_id → 节点。
func qv2TreeNodesByID(nodes []dto.QuizNodeDTO) map[string]dto.QuizNodeDTO {
	out := make(map[string]dto.QuizNodeDTO, len(nodes))
	var walk func([]dto.QuizNodeDTO)
	walk = func(in []dto.QuizNodeDTO) {
		for _, n := range in {
			out[n.NodeID] = n
			walk(n.Children)
		}
	}
	walk(nodes)
	return out
}

// qv2ReplaceBankFile swaps a freshly built bank file into place the way a deployment does. On
// Linux that is one rename; Windows refuses to rename over a file the running service still has
// open, so the same bytes are copied into the live path instead. Either way the file the service
// watches changes, which is what the reload has to notice.
//
// qv2ReplaceBankFile 像一次部署那样把刚构建好的题库文件换进就位。在 Linux 上是一次 rename；
// Windows 拒绝重命名一个仍被运行中服务打开的文件，因此改为把同样的字节拷贝进现用路径。
// 两种方式都改变了服务监视的那个文件，而热重载必须注意到这一点。
func qv2ReplaceBankFile(t *testing.T, next, path string) {
	t.Helper()
	if err := os.Rename(next, path); err == nil {
		return
	}
	raw, err := os.ReadFile(next)
	if err != nil {
		t.Fatalf("read the replacement bank: %v", err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("copy the replacement bank into place: %v", err)
	}
}

// TestQuizV2BankHotReload is the "no restart" contract: a deployment replaces the bank file
// while the service is running and the very next request must read the new banks — while a
// corrupt replacement must leave the previous bank serving instead of taking the page down.
//
// TestQuizV2BankHotReload 是「不停服」契约：部署在服务运行中替换题库文件，下一个请求就必须读到
// 新的库；而一次损坏的替换必须让上一个题库继续服务，而不是把页面弄挂。
func TestQuizV2BankHotReload(t *testing.T) {
	dir := t.TempDir()
	bankPath := filepath.Join(dir, "quiz-bank.sqlite3")
	userPath := filepath.Join(dir, "quiz-user.sqlite3")
	qv2BuildTestBank(t, bankPath)

	cfg := &config.BlogConfig{
		QuizBankPath:   bankPath,
		QuizUserDBPath: userPath,
	}
	svc := NewQuizV2Service(cfg, "test-sign-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	ctx := context.Background()

	page, err := svc.QueryQuestions(ctx, "p1", dto.QuizQueryReq{})
	if err != nil {
		t.Fatalf("query before reload: %v", err)
	}
	if page.Total != 7 {
		t.Fatalf("total before reload = %d, want 7", page.Total)
	}

	// A deployment writes the new bank next to the old one and renames it into place, which is
	// the only replacement shape that never exposes a half-written file.
	//
	// 部署把新题库写在旧题库旁边再重命名就位，这是唯一不会暴露半写文件的替换方式。
	next := filepath.Join(dir, "quiz-bank.next.sqlite3")
	qv2BuildBankFile(t, next, qv2ReloadBanks())
	qv2ReplaceBankFile(t, next, bankPath)
	qv2ForceBankCheck(svc)

	page, err = svc.QueryQuestions(ctx, "p1", dto.QuizQueryReq{Bank: "extra"})
	if err != nil {
		t.Fatalf("query the new bank: %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("new bank total = %d, want 2", page.Total)
	}
	page, err = svc.QueryQuestions(ctx, "p1", dto.QuizQueryReq{Bank: "oral"})
	if err != nil {
		t.Fatalf("query the old bank after reload: %v", err)
	}
	if page.Total != 7 {
		t.Fatalf("old bank total after reload = %d, want 7", page.Total)
	}
	boot, err := svc.Bootstrap(ctx, "p1")
	if err != nil {
		t.Fatalf("bootstrap after reload: %v", err)
	}
	if len(boot.Banks) != 2 {
		t.Fatalf("banks after reload = %d, want 2", len(boot.Banks))
	}

	// A corrupt file must be rejected and the bank that is already open must keep answering: a
	// bad copy degrades to "still the previous bank", never to an outage. The config is pointed
	// at it rather than overwriting the live file, because an in-place corrupt write would
	// destroy the very handle this test asserts is still serving.
	//
	// 损坏的文件必须被拒绝，已经打开的题库必须继续作答：一次坏的拷贝退化成「还是上一个题库」，
	// 绝不是一次故障。这里把配置指向它，而不是覆盖现用文件，因为一次原地的损坏写入会毁掉
	// 本测试正要断言仍在服务的那个句柄。
	broken := filepath.Join(dir, "quiz-bank.broken.sqlite3")
	if err := os.WriteFile(broken, []byte("this is not a sqlite database"), 0o644); err != nil {
		t.Fatalf("write broken bank: %v", err)
	}
	cfg.QuizBankPath = broken
	qv2ForceBankCheck(svc)

	if !svc.Available() {
		t.Fatal("a broken replacement must not make the open bank unavailable")
	}
	page, err = svc.QueryQuestions(ctx, "p1", dto.QuizQueryReq{Bank: "extra"})
	if err != nil {
		t.Fatalf("query after a broken replacement: %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("total after a broken replacement = %d, want the previous bank's 2", page.Total)
	}
}

// TestQuizV2ThreeLevelTreeScopeAndExam walks a real level-1 → level-2 → level-3 bank: the tree
// must roll progress up through all three levels, and every entry point — plan estimate, random
// drill, whole-subject browsing and whole-paper exam — must read the same exact chapter set,
// with a second bank reusing one chapter id to prove nothing leaks across banks.
//
// TestQuizV2ThreeLevelTreeScopeAndExam 走一个真正的 Level-1 → Level-2 → Level-3 题库：树必须把进度
// 向上汇总穿过三层，而每一个入口——计划预估、随机刷题、整科开刷与整卷模考——都必须读到同一组
// 精确章节，并由第二个库复用一个章节 id 来证明没有任何东西跨库泄漏。
func TestQuizV2ThreeLevelTreeScopeAndExam(t *testing.T) {
	dir := t.TempDir()
	bankPath := filepath.Join(dir, "quiz-bank.sqlite3")
	userPath := filepath.Join(dir, "quiz-user.sqlite3")
	qv2BuildBankFile(t, bankPath, qv2ThreeLevelBanks())

	svc := NewQuizV2Service(&config.BlogConfig{
		QuizBankPath:   bankPath,
		QuizUserDBPath: userPath,
	}, "test-sign-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	ctx := context.Background()
	const profile = "p3"

	tree, err := svc.GetTree(ctx, profile, "final")
	if err != nil {
		t.Fatalf("get tree: %v", err)
	}
	if len(tree.Nodes) != 1 || tree.Nodes[0].NodeID != "final:g:y1" {
		t.Fatalf("roots = %+v, want the single year group", tree.Nodes)
	}
	if got := len(tree.Nodes[0].Children); got != 2 {
		t.Fatalf("level-2 children = %d, want 2", got)
	}
	if got := len(tree.Nodes[0].Children[0].Children); got != 2 {
		t.Fatalf("level-3 children of the first paper = %d, want 2", got)
	}

	// One right answer in y1-1-01 and one wrong answer in y1-2-01: every level above them must
	// report exactly that, which is what "progress rolls up" means for a three-level tree.
	//
	// 在 y1-1-01 答对一道、在 y1-2-01 答错一道：它们上面的每一层都必须恰好报告这个数字，
	// 这就是三层树的「进度向上汇总」。
	if _, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{QID: "f1", Choice: "A"}); err != nil {
		t.Fatalf("answer f1: %v", err)
	}
	if _, err := svc.SubmitAnswer(ctx, profile, dto.QuizAnswerReq{QID: "f4", Choice: "B"}); err != nil {
		t.Fatalf("answer f4: %v", err)
	}
	tree, err = svc.GetTree(ctx, profile, "final")
	if err != nil {
		t.Fatalf("get tree after answering: %v", err)
	}
	nodes := qv2TreeNodesByID(tree.Nodes)
	for _, want := range []struct {
		id                   string
		done, correct, wrong int
	}{
		{"final:c:y1-1-01", 1, 1, 0},
		{"final:c:y1-1-02", 0, 0, 0},
		{"final:c:y1-2-01", 1, 0, 1},
		{"final:s:y1-1", 1, 1, 0},
		{"final:s:y1-2", 1, 0, 1},
		{"final:g:y1", 2, 1, 1},
	} {
		n, ok := nodes[want.id]
		if !ok {
			t.Fatalf("node %s missing from the tree", want.id)
		}
		if n.DoneCount != want.done || n.CorrectCount != want.correct || n.WrongCount != want.wrong {
			t.Errorf("%s progress = done %d correct %d wrong %d, want %d/%d/%d",
				want.id, n.DoneCount, n.CorrectCount, n.WrongCount, want.done, want.correct, want.wrong)
		}
	}
	if tree.Bank.DoneCount != 2 || tree.Bank.CorrectCount != 1 || tree.Bank.WrongCount != 1 {
		t.Errorf("bank progress = done %d correct %d wrong %d, want 2/1/1",
			tree.Bank.DoneCount, tree.Bank.CorrectCount, tree.Bank.WrongCount)
	}

	// Every scope shape, including the two the old value-only match got wrong: a level-1 or
	// level-2 node (which has no column of its own) and a chapter id that exists in two banks.
	//
	// 每一种范围形状，包括旧的值匹配弄错的两种：Level-1/Level-2 节点（它没有自己的列），
	// 以及一个在两个库里都存在的章节 id。
	for _, c := range []struct {
		name  string
		scope dto.QuizPlanScope
		want  int
	}{
		{"level-1 year group", dto.QuizPlanScope{Subjects: []string{"final:g:y1"}}, 5},
		{"level-2 paper", dto.QuizPlanScope{Chapters: []string{"final:s:y1-1"}}, 3},
		{"level-3 chapter", dto.QuizPlanScope{Chapters: []string{"final:c:y1-2-01"}}, 2},
		{"colliding chapter id stays in its bank", dto.QuizPlanScope{Chapters: []string{"final:c:y1-1-01"}}, 2},
		{"the other bank's same id", dto.QuizPlanScope{Chapters: []string{"other:c:y1-1-01"}}, 3},
		{"union of a node and a whole bank", dto.QuizPlanScope{Banks: []string{"other"}, Subjects: []string{"final:g:y1"}}, 8},
	} {
		got, err := svc.EstimatePlanScope(ctx, c.scope, nil, nil)
		if err != nil {
			t.Fatalf("estimate %s: %v", c.name, err)
		}
		if got != c.want {
			t.Errorf("estimate %s = %d, want %d", c.name, got, c.want)
		}
	}

	// A random drill over a level-1, level-2 and level-3 node: the pool must be the node's
	// chapters and nothing else.
	//
	// 在 Level-1、Level-2、Level-3 节点上随机刷题：题池必须是该节点的章节，别的都不能进来。
	for _, c := range []struct {
		name  string
		scope dto.QuizPlanScope
		bank  string
		want  int
	}{
		{"level-1", dto.QuizPlanScope{Subjects: []string{"final:g:y1"}}, "final", 5},
		{"level-2", dto.QuizPlanScope{Subjects: []string{"final:s:y1-1"}}, "final", 3},
		{"level-3", dto.QuizPlanScope{Chapters: []string{"final:c:y1-2-01"}}, "final", 2},
		{"other bank's same chapter id", dto.QuizPlanScope{Chapters: []string{"other:c:y1-1-01"}}, "other", 3},
	} {
		resp, err := svc.RandomQuestions(ctx, profile, dto.QuizRandomConfig{Scope: c.scope, Count: 20})
		if err != nil {
			t.Fatalf("random %s: %v", c.name, err)
		}
		if resp.TotalInScope != c.want {
			t.Errorf("random %s totalInScope = %d, want %d", c.name, resp.TotalInScope, c.want)
		}
		for _, q := range resp.Questions {
			if q.BankKey != c.bank {
				t.Errorf("random %s returned %s from bank %q, want %q", c.name, q.QID, q.BankKey, c.bank)
				break
			}
		}
	}

	// 整科开刷: the workbench sends a level-2 node as the subject and nothing else.
	//
	// 整科开刷：工作台只发一个 Level-2 节点作为学科。
	page, err := svc.QueryQuestions(ctx, profile, dto.QuizQueryReq{
		Bank: "final", SubjectID: "final:s:y1-1", Limit: 50,
	})
	if err != nil {
		t.Fatalf("query a whole paper: %v", err)
	}
	if page.Total != 3 {
		t.Errorf("whole paper total = %d, want 3", page.Total)
	}
	page, err = svc.QueryQuestions(ctx, profile, dto.QuizQueryReq{
		Bank: "final", SubjectID: "final:g:y1", Limit: 50,
	})
	if err != nil {
		t.Fatalf("query a whole year group: %v", err)
	}
	if page.Total != 5 {
		t.Errorf("whole year group total = %d, want 5", page.Total)
	}
	page, err = svc.QueryQuestions(ctx, profile, dto.QuizQueryReq{
		Bank: "final", SubjectID: "final:s:y1-1", ChapterID: "final:c:y1-1-02", Limit: 50,
	})
	if err != nil {
		t.Fatalf("query a chapter inside a paper: %v", err)
	}
	if page.Total != 1 {
		t.Errorf("chapter inside a paper total = %d, want 1", page.Total)
	}

	// 整卷模考: a level-1 node with no chapter id assembles the whole paper.
	//
	// 整卷模考：一个不带章节 id 的 Level-1 节点组出整份卷子。
	paper, err := svc.StartExam(ctx, profile, dto.QuizExamStartReq{
		Title: "整卷", Mode: "exam", Bank: "final", SubjectID: "final:g:y1", Count: 100,
	})
	if err != nil {
		t.Fatalf("start a whole-paper exam: %v", err)
	}
	if paper.TotalCount != 5 {
		t.Errorf("whole-paper exam total = %d, want 5", paper.TotalCount)
	}
	for _, q := range paper.Questions {
		if q.BankKey != "final" {
			t.Errorf("whole-paper exam contains %s from bank %q", q.QID, q.BankKey)
			break
		}
	}
	paper, err = svc.StartExam(ctx, profile, dto.QuizExamStartReq{
		Title: "单卷", Mode: "exam", Bank: "final", SubjectID: "final:s:y1-1", Count: 100,
	})
	if err != nil {
		t.Fatalf("start a single-paper exam: %v", err)
	}
	if paper.TotalCount != 3 {
		t.Errorf("single-paper exam total = %d, want 3", paper.TotalCount)
	}
}

// ── Shared AI explanations and the leaderboard ────────────────────────────────────────────

// TestQv2MaskPassphrase pins the one rule that matters: the plaintext never comes back out.
//
// TestQv2MaskPassphrase 钉住唯一重要的一条：明文绝不会从返回值里出来。
func TestQv2MaskPassphrase(t *testing.T) {
	cases := []struct{ in, want string }{
		{"ywd-demo-0000-3jsp", "ywd-****-3jsp"},
		{"a-bcdef", "a-****-bcdef"},
		{"abcdefgh", "ab****gh"},
		{"abc", "****"},
		{"", "****"},
		{"toolongprefix-abcdef", "to****ef"},
	}
	for _, tc := range cases {
		got := qv2MaskPassphrase(tc.in)
		if got != tc.want {
			t.Errorf("qv2MaskPassphrase(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if tc.in != "" && strings.Contains(got, tc.in) {
			t.Errorf("qv2MaskPassphrase(%q) leaked the plaintext: %q", tc.in, got)
		}
	}
}

// qv2SeedLeaderboardStates inserts answered rows for one profile. The tag keeps two batches for
// the same profile from colliding on the (profile_id, qid) primary key.
//
// qv2SeedLeaderboardStates 为一个档案插入已作答的行。tag 使同一档案的两批数据不会在
// (profile_id, qid) 主键上撞车。
func qv2SeedLeaderboardStates(t *testing.T, userPath, profileID, tag string, done, correct int, updatedAt int64) {
	t.Helper()
	db, err := sql.Open(gosqlite.DriverName, qv2DSN(userPath, "journal_mode(WAL)", "busy_timeout(5000)"))
	if err != nil {
		t.Fatalf("open user db: %v", err)
	}
	defer db.Close()
	for i := 0; i < done; i++ {
		lastCorrect := 0
		wrongCount := 1
		if i < correct {
			lastCorrect = 1
			wrongCount = 0
		}
		if _, err := db.Exec(
			`INSERT INTO quiz_user_state (profile_id, qid, attempt_count, wrong_count, last_correct, updated_at)
			 VALUES (?, ?, 1, ?, ?, ?)`,
			profileID, fmt.Sprintf("%s-%d", tag, i), wrongCount, lastCorrect, updatedAt); err != nil {
			t.Fatalf("seed leaderboard state %s/%s-%d: %v", profileID, tag, i, err)
		}
	}
}

func qv2AlmostEqual(a, b float64) bool {
	diff := a - b
	return diff < 1e-9 && diff > -1e-9
}

// TestQuizV2Leaderboard covers the whole ranking contract: done and accuracy orderings, the
// 20-question qualification floor, the 7d window, nickname override, IsMe, and a passphrase that
// was removed from the config.
//
// TestQuizV2Leaderboard 覆盖整份排名契约：done 与 accuracy 两种排序、20 题合格线、7d 窗口、
// 昵称覆盖、IsMe，以及已从配置删掉的口令。
func TestQuizV2Leaderboard(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t, "alpha", "beta", "gamma")
	ctx := context.Background()
	now := time.Now().Unix()

	alphaID := qv2ProfileID("alpha")
	betaID := qv2ProfileID("beta")
	gammaID := qv2ProfileID("gamma")
	ghostID := qv2ProfileID("ghost")

	// alpha: 25 done / 20 correct in the window, plus 5 older rows outside it.
	// beta: 30 / 30. gamma: 10 / 9 (below the accuracy floor). ghost: 50 / 50, not configured.
	//
	// alpha：窗口内 25 题对 20 题，另有 5 条窗口外的旧记录。
	// beta：30/30。gamma：10/9（低于正确率门槛）。ghost：50/50，但不在配置中。
	qv2SeedLeaderboardStates(t, env.userPath, alphaID, "recent", 25, 20, now)
	qv2SeedLeaderboardStates(t, env.userPath, alphaID, "old", 5, 5, now-8*86400)
	qv2SeedLeaderboardStates(t, env.userPath, betaID, "recent", 30, 30, now)
	qv2SeedLeaderboardStates(t, env.userPath, gammaID, "recent", 10, 9, now)
	qv2SeedLeaderboardStates(t, env.userPath, ghostID, "recent", 50, 50, now)

	if err := svc.SavePrefs(ctx, alphaID, dto.QuizUserPrefs{Nickname: " 老白 "}); err != nil {
		t.Fatalf("save alpha nickname: %v", err)
	}
	// Control characters are dropped and the result is capped at 16 runes.
	// 控制字符被丢弃，结果按 rune 截断到 16 个字符。
	if err := svc.SavePrefs(ctx, betaID, dto.QuizUserPrefs{
		Nickname: "\n  一二三四五六七八九十一二三四五六七八九十\t ",
	}); err != nil {
		t.Fatalf("save beta nickname: %v", err)
	}
	prefs, err := svc.qv2LoadPrefs(ctx, betaID)
	if err != nil {
		t.Fatalf("load beta prefs: %v", err)
	}
	if prefs.Nickname != "一二三四五六七八九十一二三四五六" {
		t.Fatalf("nickname normalization = %q, want 16 runes", prefs.Nickname)
	}

	// done ordering over all time: beta(30, 1.0) beats alpha(30, 0.8333) on accuracy.
	// 全时段 done 排序：beta(30, 1.0) 凭正确率压过 alpha(30, 0.8333)。
	board, err := svc.GetLeaderboard(ctx, alphaID, "all", "done")
	if err != nil {
		t.Fatalf("leaderboard done: %v", err)
	}
	if board.Range != "all" || board.Sort != "done" || board.MinAccuracyDone != qv2LeaderboardMinAccuracyDone {
		t.Fatalf("leaderboard meta = %+v", board)
	}
	if board.TotalActive != 3 || len(board.Items) != 3 {
		t.Fatalf("done board items = %d total=%d, want 3", len(board.Items), board.TotalActive)
	}
	wantDone := []struct {
		profile string
		done    int
		correct int
		rank    int
	}{
		{betaID, 30, 30, 1},
		{alphaID, 30, 25, 2},
		{gammaID, 10, 9, 3},
	}
	for i, want := range wantDone {
		got := board.Items[i]
		if strings.Contains(got.DisplayName, "alpha") || strings.Contains(got.MaskedKey, "alpha") {
			t.Fatalf("display name leaked a passphrase: %+v", got)
		}
		if got.DoneCount != want.done || got.CorrectCount != want.correct || got.Rank != want.rank {
			t.Fatalf("done item %d = %+v, want %+v", i, got, want)
		}
		if !got.Qualified {
			t.Fatalf("done item %d must be qualified", i)
		}
	}
	if board.Items[0].DisplayName != "一二三四五六七八九十一二三四五六" {
		t.Fatalf("nickname override = %q", board.Items[0].DisplayName)
	}
	if board.Items[1].DisplayName != "老白" {
		t.Fatalf("alpha display name = %q, want 老白", board.Items[1].DisplayName)
	}
	if board.Items[2].DisplayName != "口令 #3 · ga****ma" {
		t.Fatalf("gamma display name = %q, want masked default", board.Items[2].DisplayName)
	}
	if board.Me == nil || !board.Me.IsMe || board.Me.Rank != 2 || board.Me.Nickname != "老白" {
		t.Fatalf("Me = %+v, want alpha rank 2", board.Me)
	}
	if !qv2AlmostEqual(board.Items[1].Accuracy, 25.0/30.0) {
		t.Fatalf("alpha accuracy = %v, want 25/30", board.Items[1].Accuracy)
	}

	// accuracy ordering: beta(1.0) then alpha(0.8333) qualify; gamma(10) does not.
	// 正确率排序：beta(1.0)、alpha(0.8333) 合格；gamma(10 题) 不合格。
	board, err = svc.GetLeaderboard(ctx, gammaID, "all", "accuracy")
	if err != nil {
		t.Fatalf("leaderboard accuracy: %v", err)
	}
	if len(board.Items) != 3 {
		t.Fatalf("accuracy board items = %d, want 3", len(board.Items))
	}
	if board.Items[0].Rank != 1 || board.Items[1].Rank != 2 {
		t.Fatalf("qualified ranks = %d,%d, want 1,2", board.Items[0].Rank, board.Items[1].Rank)
	}
	if board.Items[2].Qualified || board.Items[2].Rank != 0 {
		t.Fatalf("gamma must be unqualified with rank 0: %+v", board.Items[2])
	}
	if board.Items[2].DoneCount != 10 {
		t.Fatalf("unqualified ordering = %+v, want gamma last", board.Items[2])
	}
	if board.Me == nil || !board.Me.IsMe || board.Me.Rank != 0 || board.Me.Qualified {
		t.Fatalf("gamma Me = %+v", board.Me)
	}

	// 7d drops alpha's five old rows: 25/20 instead of 30/25.
	// 7d 丢弃 alpha 那五条旧记录：25/20 而不是 30/25。
	board, err = svc.GetLeaderboard(ctx, alphaID, "7d", "done")
	if err != nil {
		t.Fatalf("leaderboard 7d: %v", err)
	}
	if board.Range != "7d" {
		t.Fatalf("range = %q, want 7d", board.Range)
	}
	if board.Items[1].DoneCount != 25 || board.Items[1].CorrectCount != 20 {
		t.Fatalf("7d alpha = %+v, want 25/20", board.Items[1])
	}

	// Unknown values normalise rather than fail.
	// 未知取值归一化，而不是报错。
	board, err = svc.GetLeaderboard(ctx, alphaID, "bogus", "bogus")
	if err != nil {
		t.Fatalf("leaderboard normalisation: %v", err)
	}
	if board.Range != "all" || board.Sort != "done" {
		t.Fatalf("normalised meta = %+v", board)
	}

	// A passphrase removed from the config must vanish from the board, and its own Me row is an
	// identity with rank 0 rather than a ranked entry.
	// 已从配置删除的口令必须从榜单消失，它自己的 Me 只是一条 0 名次的身份，而不是上榜条目。
	board, err = svc.GetLeaderboard(ctx, ghostID, "all", "done")
	if err != nil {
		t.Fatalf("leaderboard ghost: %v", err)
	}
	for _, item := range board.Items {
		if item.DoneCount == 50 && item.CorrectCount == 50 {
			t.Fatalf("removed passphrase still on the board: %+v", item)
		}
	}
	if board.Me == nil || board.Me.Rank != 0 || !board.Me.IsMe {
		t.Fatalf("ghost Me = %+v", board.Me)
	}

	// Gate off: one shared default profile, no items yet, Me still filled.
	// 未设门禁：只有一个共享的 default 档案，尚无条目，Me 仍被填充。
	openSvc := env.service(t)
	board, err = openSvc.GetLeaderboard(ctx, "default", "all", "done")
	if err != nil {
		t.Fatalf("leaderboard gate off: %v", err)
	}
	if len(board.Items) != 0 || board.TotalActive != 0 {
		t.Fatalf("gate-off board = %+v, want empty items", board)
	}
	if board.Me == nil || board.Me.Slot != 1 || board.Me.MaskedKey != "default" || !board.Me.IsMe {
		t.Fatalf("gate-off Me = %+v", board.Me)
	}
}

// qv2MockUpstream is a minimal OpenAI-compatible SSE server that records every request body.
//
// qv2MockUpstream 是一个最小的 OpenAI 兼容 SSE 服务，记录每一次请求体。
type qv2MockUpstream struct {
	mu       sync.Mutex
	requests []map[string]any
	replies  []string
	failAt   int // 1-based index of the request that answers HTTP 500; 0 = never
	delay    time.Duration
	server   *httptest.Server
}

func newQv2MockUpstream(t *testing.T, replies ...string) *qv2MockUpstream {
	t.Helper()
	m := &qv2MockUpstream{replies: replies}
	m.server = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(m.server.Close)
	return m
}

func (m *qv2MockUpstream) handle(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)

	m.mu.Lock()
	idx := len(m.requests)
	m.requests = append(m.requests, body)
	reply := ""
	if len(m.replies) > 0 {
		if idx < len(m.replies) {
			reply = m.replies[idx]
		} else {
			reply = m.replies[len(m.replies)-1]
		}
	}
	fail := m.failAt > 0 && idx+1 == m.failAt
	m.mu.Unlock()

	if m.delay > 0 {
		time.Sleep(m.delay)
	}
	if fail {
		http.Error(w, "mock upstream failure", http.StatusInternalServerError)
		return
	}
	chunk, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"delta": map[string]any{"content": reply}}},
	})
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = io.WriteString(w, "data: "+string(chunk)+"\n\n")
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
}

func (m *qv2MockUpstream) snapshot() []map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]map[string]any, len(m.requests))
	copy(out, m.requests)
	return out
}

func (m *qv2MockUpstream) route() []AskRoute {
	return []AskRoute{{
		Name:    "mock",
		BaseURL: m.server.URL,
		APIKey:  "sk-test",
		Model:   "deepseek-chat",
		Timeout: 5 * time.Second,
	}}
}

// TestGenerateQuestionAIExplainSelfVerify pins the two-stage contract: two requests, the second
// carrying the first draft as an assistant message, temperatures at or below 0.2, the audit block
// stripped, and verified=true only when <final> parsed.
//
// TestGenerateQuestionAIExplainSelfVerify 钉住两段式契约：两次请求，第二次把初稿作为 assistant 消息携带，
// 温度不高于 0.2，审校块被剥离，只有解析出 <final> 时 verified 才为 true。
func TestGenerateQuestionAIExplainSelfVerify(t *testing.T) {
	const draft = "### 一、答案归因\n- 锚点：牙釉质覆盖牙冠表面。\n### 二、核心解题思路\n根据题目给定答案，选 A。"
	mock := newQv2MockUpstream(t,
		draft,
		"<audit>A.[有答案依据] 第一句。\nC.[与答案冲突] 应删除。</audit>\n<final>### 一、答案归因\n牙釉质是牙冠最外层。</final>",
	)
	q := &dto.QuizQuestionDTO{
		QID:         "q1",
		TypeStr:     "单选题",
		Stem:        "牙冠最外层的组织是？",
		Options:     []dto.QuizOptionDTO{{Key: "A", Text: "牙釉质"}, {Key: "B", Text: "牙本质"}},
		Answer:      "A",
		Explanation: "牙釉质覆盖牙冠表面。",
		RestoreText: "牙体解剖",
	}

	content, verified, model, err := GenerateQuestionAIExplain(context.Background(), mock.route(), q, true)
	if err != nil {
		t.Fatalf("generate with self-verify: %v", err)
	}
	if !verified {
		t.Fatal("verified must be true when <final> parsed")
	}
	if content != "### 一、答案归因\n牙釉质是牙冠最外层。" {
		t.Fatalf("verified content = %q", content)
	}
	if strings.Contains(content, "<audit>") || strings.Contains(content, "A.[有答案依据]") {
		t.Fatalf("audit leaked into the final text: %q", content)
	}
	if model != "deepseek-chat" {
		t.Fatalf("model = %q, want deepseek-chat", model)
	}

	requests := mock.snapshot()
	if len(requests) != 2 {
		t.Fatalf("self-verify made %d requests, want 2", len(requests))
	}
	for i, req := range requests {
		temp, _ := req["temperature"].(float64)
		if temp > 0.2 {
			t.Fatalf("request %d temperature = %v, want <= 0.2", i, temp)
		}
	}
	if got, _ := requests[0]["max_tokens"].(float64); got != qv2AIExplainStage1Tokens {
		t.Fatalf("stage 1 max_tokens = %v, want %d", got, qv2AIExplainStage1Tokens)
	}
	if got, _ := requests[1]["max_tokens"].(float64); got != qv2AIExplainStage2Tokens {
		t.Fatalf("stage 2 max_tokens = %v, want %d", got, qv2AIExplainStage2Tokens)
	}
	msgs, _ := requests[1]["messages"].([]any)
	if len(msgs) != 4 {
		t.Fatalf("stage 2 messages = %d, want 4", len(msgs))
	}
	assistant, _ := msgs[2].(map[string]any)
	if assistant["role"] != "assistant" || assistant["content"] != draft {
		t.Fatalf("stage 2 must replay the draft as an assistant message: %+v", assistant)
	}
	verifyMsg, _ := msgs[3].(map[string]any)
	if verifyMsg["role"] != "user" || !strings.Contains(verifyMsg["content"].(string), "<audit>") {
		t.Fatalf("stage 2 verify prompt missing: %+v", verifyMsg)
	}

	// selfVerify=false: one request, verified=false, the draft comes back untouched.
	// selfVerify=false：一次请求，verified=false，初稿原样返回。
	single := newQv2MockUpstream(t, draft)
	content, verified, _, err = GenerateQuestionAIExplain(context.Background(), single.route(), q, false)
	if err != nil {
		t.Fatalf("generate without self-verify: %v", err)
	}
	if verified {
		t.Fatal("verified must be false without the second pass")
	}
	if content != draft {
		t.Fatalf("single-pass content = %q, want the draft", content)
	}
	if len(single.snapshot()) != 1 {
		t.Fatalf("single pass made %d requests, want 1", len(single.snapshot()))
	}

	// A failed second pass falls back to the draft, honestly marked unverified.
	// 第二段失败时回退到初稿，并如实标记为未验证。
	failing := newQv2MockUpstream(t, draft, "unused")
	failing.failAt = 2
	content, verified, _, err = GenerateQuestionAIExplain(context.Background(), failing.route(), q, true)
	if err != nil {
		t.Fatalf("stage 2 failure must not fail the call: %v", err)
	}
	if verified || content != draft {
		t.Fatalf("stage 2 failure = verified:%v content:%q, want draft/unverified", verified, content)
	}
}

func TestExtractVerifiedExplain(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
		ok   bool
	}{
		{"plain", "<audit>A 类</audit><final>正文</final>", "正文", true},
		{"residual audit inside final", "<final><audit>x</audit>干净正文</final>", "干净正文", true},
		{"unclosed final", "<final>正文", "正文", true},
		{"no tags", "只有正文", "", false},
		{"empty final", "<audit>A</audit><final>   </final>", "", false},
		{"only audit", "<audit>A</audit>", "", false},
	}
	for _, tc := range cases {
		got, ok := extractVerifiedExplain(tc.raw)
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: extractVerifiedExplain(%q) = (%q,%v), want (%q,%v)", tc.name, tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

// TestQuizV2AIExplainSharedCacheAndSingleflight covers the three properties the feature is built
// on: one explanation shared across profiles, HasAIExplain hydrated on every question read, and
// concurrent cold requests merged into a single upstream call.
//
// TestQuizV2AIExplainSharedCacheAndSingleflight 覆盖这个功能赖以成立的三条性质：一份讲解跨档案共享、
// 每次读取题目都水合 HasAIExplain、并发冷请求合并成一次上游调用。
func TestQuizV2AIExplainSharedCacheAndSingleflight(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t, "alpha", "beta")
	ctx := context.Background()

	mock := newQv2MockUpstream(t,
		"### 一、答案归因\n共享讲解正文",
		"### 一、答案归因\n第二份讲解",
	)
	mock.delay = 100 * time.Millisecond
	routes := mock.route()

	alphaID := qv2ProfileID("alpha")
	betaID := qv2ProfileID("beta")

	first, err := svc.GetOrGenerateQuestionAIExplain(ctx, routes, "q1", alphaID, false)
	if err != nil {
		t.Fatalf("alpha generate: %v", err)
	}
	if first.Cached || !strings.Contains(first.Content, "共享讲解正文") || first.CreatedAt == 0 {
		t.Fatalf("alpha first response = %+v", first)
	}

	second, err := svc.GetOrGenerateQuestionAIExplain(ctx, routes, "q1", betaID, false)
	if err != nil {
		t.Fatalf("beta read: %v", err)
	}
	if !second.Cached || second.Content != first.Content || second.CreatedAt != first.CreatedAt {
		t.Fatalf("beta must read alpha's cached explanation: %+v", second)
	}
	if calls := len(mock.snapshot()); calls != 1 {
		t.Fatalf("shared cache used %d upstream calls, want 1", calls)
	}

	// Hydration: beta's normal question read carries the flag.
	// 水合：beta 的常规题目读取带着这个标志。
	page, err := svc.QueryQuestions(ctx, betaID, dto.QuizQueryReq{Limit: 50})
	if err != nil {
		t.Fatalf("query questions: %v", err)
	}
	seen := false
	for _, q := range page.Questions {
		if q.QID != "q1" {
			continue
		}
		seen = true
		if !q.HasAIExplain {
			t.Fatal("q1 must carry hasAiExplain after the shared explanation exists")
		}
	}
	if !seen {
		t.Fatal("q1 missing from the question page")
	}
	for _, q := range page.Questions {
		if q.QID != "q1" && q.HasAIExplain {
			t.Fatalf("%s must not claim an explanation it does not have", q.QID)
		}
	}

	// Singleflight: two cold requests for q2 overlap and share one upstream call.
	// singleflight：q2 的两个冷请求重叠，共用一次上游调用。
	start := make(chan struct{})
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, errs[i] = svc.GetOrGenerateQuestionAIExplain(ctx, routes, "q2", alphaID, false)
		}(i)
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent request %d: %v", i, err)
		}
	}
	if calls := len(mock.snapshot()); calls != 2 {
		t.Fatalf("upstream calls = %d, want 2 (one per qid)", calls)
	}
}

// TestQuizV2GetQuestionByIDWithGroup pins the question read the explainer depends on: a complete
// DTO, the group's shared stem and shared options attached, and a sentinel error for a qid the
// bank does not hold.
//
// TestQuizV2GetQuestionByIDWithGroup 钉住讲解器依赖的题目读取：完整 DTO、附上题组共用题干与共用选项，
// 以及题库缺少该 qid 时的哨兵错误。
func TestQuizV2GetQuestionByIDWithGroup(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	q, err := svc.GetQuestionByID(ctx, "q5")
	if err != nil {
		t.Fatalf("get q5: %v", err)
	}
	if q.QID != "q5" || q.Stem == "" || q.Answer != "B" {
		t.Fatalf("q5 = %+v", q)
	}
	if q.Group == nil || q.Group.SharedStem != "患者男，35岁，要求修复缺失牙。" || len(q.Group.SharedOptions) != 2 {
		t.Fatalf("q5 group = %+v, want shared stem and two shared options", q.Group)
	}

	prompt := buildQuestionAIExplainPrompt(q)
	for _, want := range []string{
		"题型：单选题",
		"共用病例：患者男，35岁，要求修复缺失牙。",
		"题干：该患者最可能的诊断是？",
		"【给定正确答案】B",
		"【题目原解析】结合影像学表现。",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt missing %q:\n%s", want, prompt)
		}
	}

	if _, err := svc.GetQuestionByID(ctx, "no-such-qid"); !errors.Is(err, ErrQuizQuestionNotFound) {
		t.Fatalf("missing qid error = %v, want ErrQuizQuestionNotFound", err)
	}
}

// ── Wave 2: Zero-loss migration, 02:00 rollover, Low-First, flashback, behavior, SSE ──────

func TestQuizV2EnsureUserSchemaZeroDataLoss(t *testing.T) {
	dir := t.TempDir()
	bankPath := filepath.Join(dir, "quiz-bank.sqlite3")
	userPath := filepath.Join(dir, "quiz-user.sqlite3")
	qv2BuildTestBank(t, bankPath)

	// Create a legacy quiz-user.sqlite3 WITHOUT the 4 behavior columns and WITHOUT quiz_profile_daily_stats.
	legacyDB, err := sql.Open(gosqlite.DriverName, qv2DSN(userPath, "journal_mode(WAL)", "busy_timeout(5000)"))
	if err != nil {
		t.Fatalf("open legacy db: %v", err)
	}
	_, err = legacyDB.Exec(`CREATE TABLE quiz_user_state (
		profile_id     TEXT    NOT NULL,
		qid            TEXT    NOT NULL,
		status         INTEGER NOT NULL DEFAULT 0,
		last_choice    TEXT    NOT NULL DEFAULT '',
		last_correct   INTEGER NOT NULL DEFAULT 0,
		attempt_count  INTEGER NOT NULL DEFAULT 0,
		wrong_count    INTEGER NOT NULL DEFAULT 0,
		streak_correct INTEGER NOT NULL DEFAULT 0,
		is_wrong_book  INTEGER NOT NULL DEFAULT 0,
		is_favorite    INTEGER NOT NULL DEFAULT 0,
		note_text      TEXT    NOT NULL DEFAULT '',
		updated_at     INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (profile_id, qid)
	)`)
	if err != nil {
		t.Fatalf("create legacy state table: %v", err)
	}
	_, err = legacyDB.Exec(`INSERT INTO quiz_user_state
		(profile_id, qid, status, last_choice, last_correct, attempt_count, wrong_count, streak_correct, is_wrong_book, is_favorite, note_text, updated_at)
		VALUES ('p1', 'q1', 3, 'B', 0, 4, 2, 0, 1, 1, '老笔记不能丢', 1700000100)`)
	if err != nil {
		t.Fatalf("insert legacy state row: %v", err)
	}
	// A legacy card table without any FSRS-5 column, holding one card whose due date is five
	// days after its review: that is the one value the migration is allowed to derive.
	_, err = legacyDB.Exec(`CREATE TABLE quiz_srs_cards (
		profile_id     TEXT    NOT NULL,
		qid            TEXT    NOT NULL,
		state          INTEGER NOT NULL DEFAULT 0,
		stability      REAL    NOT NULL DEFAULT 0,
		difficulty     REAL    NOT NULL DEFAULT 0,
		reps           INTEGER NOT NULL DEFAULT 0,
		lapses         INTEGER NOT NULL DEFAULT 0,
		due_at         INTEGER NOT NULL DEFAULT 0,
		last_review_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (profile_id, qid)
	)`)
	if err != nil {
		t.Fatalf("create legacy card table: %v", err)
	}
	_, err = legacyDB.Exec(`INSERT INTO quiz_srs_cards
		(profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at)
		VALUES ('p1', 'q1', 2, 9.5, 4.0, 3, 1, 1700432100, 1700000100)`)
	if err != nil {
		t.Fatalf("insert legacy card row: %v", err)
	}
	_ = legacyDB.Close()

	// Opening QuizV2Service must run qv2EnsureUserSchema without dropping or truncating anything.
	svc := NewQuizV2Service(&config.BlogConfig{
		QuizBankPath:   bankPath,
		QuizUserDBPath: userPath,
	}, "secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	st, err := svc.qv2LoadState(ctx, "p1", "q1")
	if err != nil || st == nil {
		t.Fatalf("load migrated state: err=%v st=%+v", err, st)
	}
	if st.AttemptCount != 4 || st.WrongCount != 2 || !st.IsWrongBook || !st.IsFavorite || st.NoteText != "老笔记不能丢" {
		t.Fatalf("legacy user data was altered or lost: %+v", st)
	}
	if st.DontKnowCount != 0 || st.PartialCount != 0 || st.GuessedCount != 0 || st.DirectMasterCount != 0 {
		t.Fatalf("new behavior columns should default to 0: %+v", st)
	}
	if st.CleanStreak != 0 || st.LastCleanAt != 0 || st.GraduatedReason != "" || st.BestStreak != 0 {
		t.Fatalf("new streak columns should default to zero: %+v", st)
	}

	// The legacy card survives, gains the FSRS-5 columns at their defaults, and has its interval
	// backfilled from the only two columns that can prove it.
	card, err := svc.qv2LoadCard(ctx, "p1", "q1")
	if err != nil {
		t.Fatalf("load migrated card: %v", err)
	}
	if card.Stability != 9.5 || card.Difficulty != 4.0 || card.Reps != 3 || card.Lapses != 1 {
		t.Fatalf("legacy card data was altered: %+v", card)
	}
	if card.LastInterval != 5 {
		t.Fatalf("last_interval backfill = %d, want 5", card.LastInterval)
	}
	if card.AlgoVer != 0 || card.Grade != 0 || card.DayReps != 0 || card.DayYmd != "" {
		t.Fatalf("algo_ver and the day counters must not be invented: %+v", card)
	}

	// The two new tables and every new column must exist after the migration.
	db, err := svc.user()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	for _, table := range []string{"quiz_review_log", "quiz_algo_params"} {
		var name string
		if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name); err != nil {
			t.Fatalf("table %s missing after migration: %v", table, err)
		}
	}
	for _, c := range []struct{ table, col string }{
		{"quiz_srs_cards", "grade"}, {"quiz_srs_cards", "day_reps"}, {"quiz_srs_cards", "day_recovered"},
		{"quiz_srs_cards", "day_ymd"}, {"quiz_srs_cards", "day_failed"}, {"quiz_srs_cards", "last_interval"},
		{"quiz_srs_cards", "overdue_days"}, {"quiz_srs_cards", "fuzz_pct"}, {"quiz_srs_cards", "last_r"},
		{"quiz_srs_cards", "last_h"}, {"quiz_srs_cards", "algo_ver"},
		{"quiz_user_state", "best_streak"}, {"quiz_user_state", "last_streak_day"},
		{"quiz_user_state", "graduated_reason"}, {"quiz_user_state", "clean_streak"},
		{"quiz_user_state", "last_clean_at"},
		{"quiz_review_log", "reps_before"}, {"quiz_review_log", "last_review_before"},
		{"quiz_review_log", "clean_streak_before"}, {"quiz_review_log", "last_clean_at_before"},
		{"quiz_review_log", "elapsed_ms"}, {"quiz_review_log", "flags"}, {"quiz_review_log", "algo_ver"},
	} {
		rows, err := db.Query(`PRAGMA table_info(` + c.table + `)`)
		if err != nil {
			t.Fatalf("table_info %s: %v", c.table, err)
		}
		found := false
		for rows.Next() {
			var cid, notNull, pk int
			var name, colType string
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
				rows.Close()
				t.Fatalf("scan table_info %s: %v", c.table, err)
			}
			if strings.EqualFold(name, c.col) {
				found = true
			}
		}
		rows.Close()
		if !found {
			t.Fatalf("column %s.%s missing after migration", c.table, c.col)
		}
	}

	// Idempotent second call must succeed cleanly.
	if err := qv2EnsureUserSchema(db); err != nil {
		t.Fatalf("second qv2EnsureUserSchema failed: %v", err)
	}
}

func TestQuizV2StudyDayBoundsAndPrefs(t *testing.T) {
	loc := time.Local
	t0159 := time.Date(2026, 12, 11, 1, 59, 59, 0, loc)
	ymd1, start1, next1 := qv2StudyDayBounds(t0159.Unix(), 2)
	if ymd1 != "2026-12-10" {
		t.Fatalf("01:59:59 dayYmd = %q, want 2026-12-10", ymd1)
	}
	wantStart1 := time.Date(2026, 12, 10, 2, 0, 0, 0, loc).Unix()
	wantNext1 := time.Date(2026, 12, 11, 2, 0, 0, 0, loc).Unix()
	if start1 != wantStart1 || next1 != wantNext1 {
		t.Fatalf("01:59:59 bounds = (%d, %d), want (%d, %d)", start1, next1, wantStart1, wantNext1)
	}

	t0200 := time.Date(2026, 12, 11, 2, 0, 0, 0, loc)
	ymd2, start2, next2 := qv2StudyDayBounds(t0200.Unix(), 2)
	if ymd2 != "2026-12-11" {
		t.Fatalf("02:00:00 dayYmd = %q, want 2026-12-11", ymd2)
	}
	wantStart2 := time.Date(2026, 12, 11, 2, 0, 0, 0, loc).Unix()
	wantNext2 := wantStart2 + 86400
	if start2 != wantStart2 || next2 != wantNext2 {
		t.Fatalf("02:00:00 bounds = (%d, %d), want (%d, %d)", start2, next2, wantStart2, wantNext2)
	}

	// Clamping SavePrefs: RefreshHour -> 0..6, MasterStreakAfterWrong -> 2..10 (0 defaults to 4 on load).
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	rh := 9
	if err := svc.SavePrefs(ctx, "p1", dto.QuizUserPrefs{
		RefreshHour:            &rh,
		MasterStreakAfterWrong: 99,
	}); err != nil {
		t.Fatalf("save clamped prefs: %v", err)
	}
	loaded, err := svc.qv2LoadPrefs(ctx, "p1")
	if err != nil {
		t.Fatalf("load prefs: %v", err)
	}
	if loaded.RefreshHour == nil || *loaded.RefreshHour != 6 {
		t.Fatalf("RefreshHour = %v, want 6", loaded.RefreshHour)
	}
	if loaded.MasterStreakAfterWrong != 10 {
		t.Fatalf("MasterStreakAfterWrong = %d, want 10", loaded.MasterStreakAfterWrong)
	}

	rhZero := -2
	if err := svc.SavePrefs(ctx, "p1", dto.QuizUserPrefs{
		RefreshHour:            &rhZero,
		MasterStreakAfterWrong: 0,
	}); err != nil {
		t.Fatalf("save zero prefs: %v", err)
	}
	prefs := svc.qv2ProfileSchedulePrefs(ctx, "p1")
	if prefs.RefreshHour != 0 || prefs.MasterStreak != 4 {
		t.Fatalf("effective prefs = (%d, %d), want (0, 4)", prefs.RefreshHour, prefs.MasterStreak)
	}
	if prefs.Timezone != qv2DefaultTimezone || prefs.RTarget != 0.90 || !prefs.FuzzEnabled || !prefs.ShuffleFlashback {
		t.Fatalf("scheduling defaults = %+v", prefs)
	}

	// Verify daily quota resets when yesterday's log belongs to previous study day.
	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "刷新重置", Scope: dto.QuizPlanScope{Banks: []string{"oral"}}, DailyNew: 5, DailyReview: 5, SetActive: true,
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}
	yesterdayYmd, _, _ := qv2StudyDayBounds(time.Now().Unix()-86400, 0)
	if err := svc.qv2BumpDailyLog(ctx, "p1", plan.PlanID, yesterdayYmd, 5, 0, 5, 0); err != nil {
		t.Fatalf("bump yesterday log: %v", err)
	}
	plans, err := svc.ListPlans(ctx, "p1")
	if err != nil || len(plans) != 1 {
		t.Fatalf("list plans: %v", err)
	}
	if plans[0].TodayNewDone != 0 || plans[0].TodayRemNew != 5 {
		t.Fatalf("today quota should reset to 0 done / 5 rem, got %+v", plans[0])
	}
}

func TestQuizV2FSRSStudyDayLowFirstAndDeferral(t *testing.T) {
	now := int64(1_700_000_000)
	nextRefresh := now + 12*3600

	// Again & Hard both schedule strictly to nextRefresh (no 600s requeue).
	ag := FSRSScheduleForStudyDay(FSRSCard{}, FSRSRatingAgain, now, nextRefresh, 0.2, 3)
	if ag.DueAt != nextRefresh {
		t.Fatalf("Again DueAt = %d, want nextRefresh %d", ag.DueAt, nextRefresh)
	}
	hd := FSRSScheduleForStudyDay(FSRSCard{}, FSRSRatingHard, now, nextRefresh, 0.5, 2)
	if hd.DueAt != nextRefresh {
		t.Fatalf("Hard DueAt = %d, want nextRefresh %d", hd.DueAt, nextRefresh)
	}

	// Low-First is only an ordering rule in FSRS-5: the interval no longer shrinks for a
	// low-accuracy question. The 0.6x/0.8x discount survives only in the v1 rollback scheduler,
	// which is exactly what this block pins.
	baseCard := FSRSCard{State: FSRSStateReview, Stability: 10.0, Difficulty: 5.0, Reps: 3, LastReviewAt: now - 10*86400}
	highAcc := FSRSScheduleForStudyDay(baseCard, FSRSRatingGood, now, nextRefresh, 0.95, 5)
	midAcc := FSRSScheduleForStudyDay(baseCard, FSRSRatingGood, now, nextRefresh, 0.70, 5)
	lowAcc := FSRSScheduleForStudyDay(baseCard, FSRSRatingGood, now, nextRefresh, 0.40, 5)
	if !(lowAcc.DueAt <= midAcc.DueAt && midAcc.DueAt <= highAcc.DueAt && lowAcc.DueAt < highAcc.DueAt) {
		t.Fatalf("v1 Low-First should shorten intervals: low=%d mid=%d high=%d", lowAcc.DueAt, midAcc.DueAt, highAcc.DueAt)
	}
	// FSRS-5 must ignore the historical accuracy entirely: the same card and grade produce the
	// same interval whatever the reader's past looks like.
	v2Low, _ := FSRSScheduleV2("p1", "q1", baseCard, GradeGood, 1, now, nextRefresh, 0.90, 3, false, false)
	v2High, _ := FSRSScheduleV2("p1", "q1", baseCard, GradeGood, 1, now, nextRefresh, 0.90, 3, false, false)
	if v2Low.DueAt != v2High.DueAt {
		t.Fatalf("FSRS-5 must not discount by accuracy: %d vs %d", v2Low.DueAt, v2High.DueAt)
	}

	// Low-First queue ordering + overflow deferral persisted to nextRefresh.
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "低正确率优先", Scope: dto.QuizPlanScope{Banks: []string{"oral"}}, DailyNew: 5, DailyReview: 2, SetActive: true,
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}
	db, err := svc.user()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	curNow := time.Now().Unix()
	_, _, curNextRefresh := qv2StudyDayBoundsInTZ(curNow, 2, qv2DefaultTimezone)

	// Seed 4 due cards with distinct accuracies:
	// q3: 25% (1/4), q2: 50% (1/2), q1: 90% (9/10), q4: 100% (5/5)
	seed := func(qid string, attempts, wrong int, dueOffset int64) {
		_, err := db.Exec(`INSERT INTO quiz_user_state (profile_id, qid, status, attempt_count, wrong_count, updated_at)
			VALUES ('p1', ?, 1, ?, ?, ?)`, qid, attempts, wrong, curNow)
		if err != nil {
			t.Fatalf("seed state %s: %v", qid, err)
		}
		_, err = db.Exec(`INSERT INTO quiz_srs_cards (profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at)
			VALUES ('p1', ?, 2, 2.0, 5.0, 2, 0, ?, ?)`, qid, curNow-dueOffset, curNow-86400)
		if err != nil {
			t.Fatalf("seed card %s: %v", qid, err)
		}
	}
	seed("q1", 10, 1, 100) // acc 0.90
	seed("q2", 2, 1, 50)   // acc 0.50
	seed("q3", 4, 3, 20)   // acc 0.25 -> lowest!
	seed("q4", 5, 0, 200)  // acc 1.00

	queue, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, "review")
	if err != nil {
		t.Fatalf("review queue: %v", err)
	}
	if queue.Plan.DueCount != 2 || queue.Plan.TodayRemReview != 2 || queue.ReviewCount != 2 || len(queue.Questions) != 2 {
		t.Fatalf("capped queue mismatch: plan=%+v reviewCount=%d len=%d", queue.Plan, queue.ReviewCount, len(queue.Questions))
	}
	if queue.Plan.TotalDueInScope != 4 || queue.Plan.OverflowDueCount != 2 {
		t.Fatalf("plan must report the backlog without moving it: %+v", queue.Plan)
	}
	if queue.Questions[0].QID != "q3" || queue.Questions[1].QID != "q2" {
		t.Fatalf("Low-First order = [%s, %s], want [q3, q2]", queue.Questions[0].QID, queue.Questions[1].QID)
	}

	// A GET must be read-only: the overflow is still due right now, not pushed to tomorrow.
	cards, err := svc.qv2LoadCards(ctx, "p1", []string{"q1", "q2", "q3", "q4"})
	if err != nil {
		t.Fatalf("load cards: %v", err)
	}
	if cards["q1"].DueAt > curNow || cards["q4"].DueAt > curNow {
		t.Fatalf("GET must not defer: q1=%d q4=%d now=%d", cards["q1"].DueAt, cards["q4"].DueAt, curNow)
	}

	// POST /defer is the only call that moves the backlog, and it moves exactly the overflow.
	deferred, err := svc.DeferPlanOverflow(ctx, "p1", plan.PlanID, nil)
	if err != nil {
		t.Fatalf("defer overflow: %v", err)
	}
	if deferred.DeferredCount != 2 || deferred.NextRefresh != curNextRefresh {
		t.Fatalf("defer result = %+v, want 2 cards to %d", deferred, curNextRefresh)
	}
	cards, err = svc.qv2LoadCards(ctx, "p1", []string{"q1", "q2", "q3", "q4"})
	if err != nil {
		t.Fatalf("load cards after defer: %v", err)
	}
	if cards["q1"].DueAt != curNextRefresh || cards["q4"].DueAt != curNextRefresh {
		t.Fatalf("overflow cards not deferred to nextRefresh=%d: q1=%d q4=%d", curNextRefresh, cards["q1"].DueAt, cards["q4"].DueAt)
	}
	if cards["q2"].DueAt > curNow || cards["q3"].DueAt > curNow {
		t.Fatalf("top Low-First cards should stay due today: q2=%d q3=%d", cards["q2"].DueAt, cards["q3"].DueAt)
	}

	// daily_review = 0 means "no limit": every due card is handed out and nothing overflows.
	unlimited, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "不限复习", Scope: dto.QuizPlanScope{Banks: []string{"oral"}}, DailyNew: 5, DailyReview: 0,
	})
	if err != nil {
		t.Fatalf("upsert unlimited plan: %v", err)
	}
	for _, qid := range []string{"q1", "q2", "q3", "q4"} {
		if _, err := db.Exec(`UPDATE quiz_srs_cards SET due_at = ? WHERE profile_id = 'p1' AND qid = ?`, curNow-60, qid); err != nil {
			t.Fatalf("reseed %s: %v", qid, err)
		}
	}
	all, err := svc.GetPlanQueueByKind(ctx, "p1", unlimited.PlanID, "review")
	if err != nil {
		t.Fatalf("unlimited review queue: %v", err)
	}
	if all.Plan.DueCount != 4 || all.Plan.TodayRemReview != 4 || all.ReviewCount != 4 || all.Plan.OverflowDueCount != 0 {
		t.Fatalf("daily_review=0 must be unlimited: plan=%+v reviewCount=%d", all.Plan, all.ReviewCount)
	}

	// DeletePlan with resetSRS=true deletes SRS cards in plan scope while preserving quiz_user_state & wrong book.
	scopedPlan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "仅C1", Scope: dto.QuizPlanScope{Chapters: []string{"C1"}}, DailyNew: 5, DailyReview: 5,
	})
	if err != nil {
		t.Fatalf("upsert scoped plan: %v", err)
	}
	if err := svc.DeletePlan(ctx, "p1", scopedPlan.PlanID, true); err != nil {
		t.Fatalf("delete plan resetSRS=true: %v", err)
	}
	afterCards, err := svc.qv2LoadCards(ctx, "p1", []string{"q1", "q2", "q3", "q4"})
	if err != nil {
		t.Fatalf("load cards after reset delete: %v", err)
	}
	if _, ok := afterCards["q1"]; ok {
		t.Fatal("q1 (in C1) SRS card should be deleted on resetSRS=true")
	}
	if _, ok := afterCards["q2"]; ok {
		t.Fatal("q2 (in C1) SRS card should be deleted on resetSRS=true")
	}
	if _, ok := afterCards["q3"]; !ok {
		t.Fatal("q3 (in C2, outside C1) SRS card must be preserved")
	}
	st1, err := svc.qv2LoadState(ctx, "p1", "q1")
	if err != nil || st1 == nil || st1.AttemptCount != 10 {
		t.Fatalf("quiz_user_state must never be deleted on resetSRS=true: %+v", st1)
	}
}

func TestQuizV2BehaviorFieldsFlashbackAndStreakGraduation(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	if err := svc.SavePrefs(ctx, "p1", dto.QuizUserPrefs{MasterStreakAfterWrong: 3}); err != nil {
		t.Fatalf("save prefs: %v", err)
	}
	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "行为追踪", Scope: dto.QuizPlanScope{Banks: []string{"oral"}}, DailyNew: 10, DailyReview: 10, SetActive: true,
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}

	// 1. Action="dont_know" on q1 (even with right choice "A" sent, forced wrong + dont_know_count=1).
	dk, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "A", Action: "dont_know", PlanID: plan.PlanID,
	})
	if err != nil {
		t.Fatalf("dont_know: %v", err)
	}
	if dk.Correct || dk.UserState.DontKnowCount != 1 || dk.UserState.Status != QuizStatusWrong || !dk.UserState.IsWrongBook {
		t.Fatalf("dont_know verdict = %+v", dk.UserState)
	}
	if dk.SRS == nil || dk.SRS.NextLabel != "明天复习" {
		t.Fatalf("dont_know SRS = %+v, want 明天复习", dk.SRS)
	}

	// 2. Action="partial" on q2 => partial_count=1, Status=QuizStatusFuzzy, DueAt=nextRefresh.
	pt, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q2", Action: "partial", PlanID: plan.PlanID,
	})
	if err != nil {
		t.Fatalf("partial: %v", err)
	}
	if pt.Correct || pt.UserState.PartialCount != 1 || pt.UserState.Status != QuizStatusFuzzy {
		t.Fatalf("partial verdict = %+v", pt.UserState)
	}

	// 3. Flashback isolation on q1:
	// Correct flashback does NOT increment attempt_count, streak_correct, or today plan quota.
	fbRight, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "A", PlanID: plan.PlanID, IsFlashback: true,
	})
	if err != nil {
		t.Fatalf("flashback right: %v", err)
	}
	if !fbRight.Correct || fbRight.UserState.AttemptCount != 1 || fbRight.UserState.StreakCorrect != 0 {
		t.Fatalf("flashback right must not bump attempt/streak: %+v", fbRight.UserState)
	}
	plansAfterFB, err := svc.ListPlans(ctx, "p1")
	if err != nil || plansAfterFB[0].TodayNewDone != 2 {
		t.Fatalf("flashback must not consume daily quota: %+v", plansAfterFB[0])
	}

	// Wrong flashback clears streak_correct and keeps due_at = nextRefresh.
	fbWrong, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "B", PlanID: plan.PlanID, IsFlashback: true,
	})
	if err != nil {
		t.Fatalf("flashback wrong: %v", err)
	}
	if fbWrong.Correct || fbWrong.UserState.StreakCorrect != 0 || fbWrong.SRS.NextLabel != "明天复习" {
		t.Fatalf("flashback wrong = %+v", fbWrong)
	}

	// 4. AdjustSRS Hard ("蒙对") -> guessed_count=1, DirectMaster ("直接掌握") -> direct_master_count=1.
	if _, err := svc.AdjustSRS(ctx, "p1", dto.QuizSRSAdjustReq{QID: "q3", Rating: FSRSRatingHard}); err != nil {
		t.Fatalf("adjust hard: %v", err)
	}
	st3, _ := svc.qv2LoadState(ctx, "p1", "q3")
	if st3 == nil || st3.GuessedCount != 1 || st3.Status != QuizStatusFuzzy || !st3.IsWrongBook {
		t.Fatalf("adjust hard state = %+v", st3)
	}
	if _, err := svc.AdjustSRS(ctx, "p1", dto.QuizSRSAdjustReq{QID: "q5", Rating: FSRSRatingMastered}); err != nil {
		t.Fatalf("adjust mastered: %v", err)
	}
	st5, _ := svc.qv2LoadState(ctx, "p1", "q5")
	if st5 == nil || st5.DirectMasterCount != 1 || st5.Status != QuizStatusMastered || st5.IsWrongBook {
		t.Fatalf("adjust mastered state = %+v", st5)
	}

	// 5. Graduation is judged after scheduling: a card the scheduler just gave a week or more
	// of stability, answered cleanly on a third separate day, retires. A streak alone is not
	// enough — the algorithm has to agree the card is solid.
	db, err := svc.user()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	now := time.Now().Unix()
	if _, err := db.Exec(`UPDATE quiz_srs_cards
		SET state = 2, stability = 10.0, difficulty = 5.0, reps = 3, lapses = 0,
		    due_at = ?, last_review_at = ?, last_interval = 2, algo_ver = 2
		WHERE profile_id = 'p1' AND qid = 'q1'`, now, now-2*86400); err != nil {
		t.Fatalf("seed card: %v", err)
	}
	if _, err := db.Exec(`UPDATE quiz_user_state
		SET clean_streak = 3, last_clean_at = ?, graduated_reason = ''
		WHERE profile_id = 'p1' AND qid = 'q1'`, now-2*86400); err != nil {
		t.Fatalf("seed clean streak: %v", err)
	}
	grad, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "A", PlanID: plan.PlanID, Mode: "plan", ElapsedMs: 4000,
	})
	if err != nil {
		t.Fatalf("graduate: %v", err)
	}
	if grad.SRS.Stability != 3650 || grad.UserState.GraduatedReason != "streak" || grad.UserState.CleanStreak != 4 {
		t.Fatalf("clean streak 4 on a week-old card must graduate: srs=%+v state=%+v", grad.SRS, grad.UserState)
	}
	if grad.SRS.NextLabel != "连续答对 4 次已掌握，不再推送" {
		t.Fatalf("graduation label = %q", grad.SRS.NextLabel)
	}

	// A fast answer never extends the clean streak: three seconds is the floor of a recall.
	if _, err := db.Exec(`UPDATE quiz_user_state
		SET clean_streak = 3, last_clean_at = ?, graduated_reason = ''
		WHERE profile_id = 'p1' AND qid = 'q2'`, now-2*86400); err != nil {
		t.Fatalf("seed fast streak: %v", err)
	}
	fast, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q2", Choice: "AB", PlanID: plan.PlanID, Mode: "plan", ElapsedMs: 900,
	})
	if err != nil {
		t.Fatalf("fast answer: %v", err)
	}
	if fast.UserState.CleanStreak != 3 || fast.SRS.Stability >= 3000 {
		t.Fatalf("a sub-3s answer must not extend the streak: %+v", fast.UserState)
	}

	// 6. GetPlanAnalytics aggregates Behavior counts across the plan scope.
	an, err := svc.GetPlanAnalytics(ctx, "p1", plan.PlanID)
	if err != nil {
		t.Fatalf("analytics: %v", err)
	}
	if an.Behavior.DontKnowCount != 1 || an.Behavior.PartialCount != 1 ||
		an.Behavior.GuessedCount != 1 || an.Behavior.DirectMasterCount != 1 {
		t.Fatalf("Behavior stats = %+v, want 1/1/1/1", an.Behavior)
	}
}

func TestQuizV2LeaderboardCumulativeAccuracyAndPlanProgress(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t, "alpha", "beta")
	ctx := context.Background()

	alphaID := qv2ProfileID("alpha")
	betaID := qv2ProfileID("beta")

	// Alpha misses q1 once, then answers q1 right => DoneCount=1, TotalAttempts=2, CorrectCount=1, Accuracy=0.5.
	plan, err := svc.UpsertPlan(ctx, alphaID, dto.QuizPlanUpsertReq{
		Name: "每日打卡", Scope: dto.QuizPlanScope{Banks: []string{"oral"}}, DailyNew: 1, DailyReview: 1, SetActive: true,
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}
	if _, err := svc.SubmitAnswer(ctx, alphaID, dto.QuizAnswerReq{QID: "q1", Choice: "B", PlanID: plan.PlanID}); err != nil {
		t.Fatalf("alpha wrong: %v", err)
	}
	if _, err := svc.SubmitAnswer(ctx, alphaID, dto.QuizAnswerReq{QID: "q1", Choice: "A", PlanID: plan.PlanID}); err != nil {
		t.Fatalf("alpha right: %v", err)
	}

	// Beta answers q1 right once (no active plan).
	if _, err := svc.SubmitAnswer(ctx, betaID, dto.QuizAnswerReq{QID: "q1", Choice: "A"}); err != nil {
		t.Fatalf("beta right: %v", err)
	}

	for _, rng := range []string{"all", "7d"} {
		board, err := svc.GetLeaderboard(ctx, alphaID, rng, "done")
		if err != nil {
			t.Fatalf("leaderboard %s: %v", rng, err)
		}
		if len(board.Items) != 2 {
			t.Fatalf("board %s len = %d, want 2", rng, len(board.Items))
		}
		var alphaRow, betaRow *dto.QuizLeaderboardEntryDTO
		for i := range board.Items {
			if board.Items[i].IsMe {
				alphaRow = &board.Items[i]
			} else {
				betaRow = &board.Items[i]
			}
		}
		if alphaRow == nil || betaRow == nil {
			t.Fatalf("missing rows in %s: %+v", rng, board.Items)
		}
		if alphaRow.DoneCount != 1 || alphaRow.TotalAttempts != 2 || alphaRow.CorrectCount != 1 || !qv2AlmostEqual(alphaRow.Accuracy, 0.5) {
			t.Fatalf("%s alpha accuracy row = %+v", rng, alphaRow)
		}
		if !alphaRow.HasActivePlan || alphaRow.TodayPlanDone != 2 || alphaRow.TodayPlanTarget != 2 || !alphaRow.TodayPlanCompleted {
			t.Fatalf("%s alpha plan progress = %+v", rng, alphaRow)
		}
		if betaRow.HasActivePlan || betaRow.TodayPlanCompleted {
			t.Fatalf("%s beta has no active plan: %+v", rng, betaRow)
		}
	}
}

func TestGenerateQuestionAIExplainStream(t *testing.T) {
	// Chunked SSE upstream simulating split <audit> and split </final> across UTF-8 runes.
	var callNum int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		callNum++
		n := callNum
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		sendChunk := func(delta map[string]any) {
			b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": delta}}})
			_, _ = io.WriteString(w, "data: "+string(b)+"\n\n")
		}
		if n == 1 {
			sendChunk(map[string]any{"reasoning_content": "先分析牙冠组织"})
			sendChunk(map[string]any{"content": "初稿内容"})
		} else {
			sendChunk(map[string]any{"reasoning_content": "逐句核对"})
			for _, part := range []string{
				"<au",
				"dit>A.[有答案依据] 事实。</aud",
				"it>\n<fin",
				"al>\n### 一、答案归因\n牙釉质覆盖牙",
				"冠表面，是最硬的组织。",
				"</fi",
				"nal>",
			} {
				sendChunk(map[string]any{"content": part})
			}
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	routes := []AskRoute{{
		Name: "stream-mock", BaseURL: srv.URL, APIKey: "sk-test", Model: "deepseek-chat", Timeout: 5 * time.Second,
	}}
	q := &dto.QuizQuestionDTO{
		QID: "q1", TypeStr: "单选题", Stem: "牙冠最外层的组织是？",
		Options: []dto.QuizOptionDTO{{Key: "A", Text: "牙釉质"}}, Answer: "A",
	}

	var events []QuizAIExplainEvent
	var deltaText strings.Builder
	var thinkingCount, stageCount int
	content, verified, model, err := GenerateQuestionAIExplainStream(context.Background(), routes, q, true, func(ev QuizAIExplainEvent) {
		events = append(events, ev)
		switch ev.Type {
		case "stage":
			stageCount++
		case "thinking":
			thinkingCount++
		case "delta":
			deltaText.WriteString(ev.Text)
		}
	})
	if err != nil {
		t.Fatalf("GenerateQuestionAIExplainStream: %v", err)
	}
	if !verified || model != "deepseek-chat" {
		t.Fatalf("got verified=%v model=%q", verified, model)
	}
	const want = "### 一、答案归因\n牙釉质覆盖牙冠表面，是最硬的组织。"
	if content != want {
		t.Fatalf("content = %q, want %q", content, want)
	}
	if deltaText.String() != want {
		t.Fatalf("streamed deltas = %q, want %q", deltaText.String(), want)
	}
	if strings.Contains(deltaText.String(), "<audit>") || strings.Contains(deltaText.String(), "</final>") || strings.Contains(deltaText.String(), "<final>") {
		t.Fatalf("leaked XML tag into streamed deltas: %q", deltaText.String())
	}
	if stageCount < 3 || thinkingCount < 2 {
		t.Fatalf("expected stage>=3 and thinking>=2, got stage=%d thinking=%d (events=%+v)", stageCount, thinkingCount, events)
	}

	// Service-level stream: cache hit emits done directly; singleflight waiter emits stage then done(cached=true).
	env := qv2NewTestEnv(t)
	svc := env.service(t, "alpha", "beta")
	var cacheEvents []QuizAIExplainEvent
	resp1, err := svc.GetOrGenerateQuestionAIExplainStream(context.Background(), routes, "q1", qv2ProfileID("alpha"), true, func(ev QuizAIExplainEvent) {
		cacheEvents = append(cacheEvents, ev)
	})
	if err != nil || resp1.Cached || resp1.Content != want {
		t.Fatalf("first stream = %+v, err=%v", resp1, err)
	}
	if len(cacheEvents) == 0 || cacheEvents[len(cacheEvents)-1].Type != "done" {
		t.Fatalf("last event must be done: %+v", cacheEvents)
	}

	var hitEvents []QuizAIExplainEvent
	resp2, err := svc.GetOrGenerateQuestionAIExplainStream(context.Background(), routes, "q1", qv2ProfileID("beta"), true, func(ev QuizAIExplainEvent) {
		hitEvents = append(hitEvents, ev)
	})
	if err != nil || !resp2.Cached || resp2.Content != want {
		t.Fatalf("cache hit stream = %+v, err=%v", resp2, err)
	}
	if len(hitEvents) != 1 || hitEvents[0].Type != "done" || hitEvents[0].Resp == nil || !hitEvents[0].Resp.Cached {
		t.Fatalf("cache hit must emit single done event: %+v", hitEvents)
	}
}

// ── FSRS-5 engine ────────────────────────────────────────────────────────────────────────

// TestQuizV2FSRS5CoreMath pins the equations, the grade mapping and the first-answer stabilities.
// Every number here is a product promise: change one and a reader's next date moves.
//
// TestQuizV2FSRS5CoreMath 固定方程、评分映射与首答 stability。这里的每个数字都是产品承诺：
// 改一个，读者的下次日期就会移动。
func TestQuizV2FSRS5CoreMath(t *testing.T) {
	// The forgetting curve is 1 at t=0 and exactly 0.9 at t=S — that is what makes S "days until
	// 90% recall" rather than a fitted constant.
	if r := fsrs5R(0, 10); math.Abs(r-1) > 1e-9 {
		t.Fatalf("R(0,10) = %v, want 1", r)
	}
	if r := fsrs5R(10, 10); math.Abs(r-0.9) > 1e-9 {
		t.Fatalf("R(10,10) = %v, want 0.9", r)
	}
	if r := fsrs5R(5, 0); r != 0 {
		t.Fatalf("R with zero stability = %v, want 0", r)
	}

	// The interval that lands on a target retention: at 0.90 it is exactly S, and a higher
	// target shortens it.
	if d := fsrs5Interval(10, 0.90); math.Abs(d-10) > 1e-6 {
		t.Fatalf("interval at 0.90 = %v, want 10", d)
	}
	if d := fsrs5Interval(10, 0.95); d < 4 || d > 5 {
		t.Fatalf("interval at 0.95 = %v, want about 4.6", d)
	}

	// The six business grades fold onto FSRS's four; 1..6 must never be fed in directly.
	for _, c := range []struct{ grade, want int }{
		{GradeAgain, 1}, {GradeGuess, 2}, {GradePartial, 2}, {GradeGood, 3},
		{GradeEasy, 4}, {GradeMastered, 3}, {0, 3}, {9, 3},
	} {
		if got := fsrs5G(c.grade); got != c.want {
			t.Fatalf("fsrs5G(%d) = %d, want %d", c.grade, got, c.want)
		}
	}

	// First-answer stabilities.
	if s := fsrs5S0(GradeAgain, 3); s != fsrs5ClampS(fsrs5W[0]) {
		t.Fatalf("S0(again) = %v, want w0", s)
	}
	if s := fsrs5S0(GradeGuess, 3); math.Abs(s-fsrs5W[2]*0.25) > 1e-9 {
		t.Fatalf("S0(guess) = %v, want w2*0.25", s)
	}
	if s := fsrs5S0(GradePartial, 3); math.Abs(s-fsrs5W[2]*0.50) > 1e-9 {
		t.Fatalf("S0(partial) = %v, want w2*0.50", s)
	}
	if s := fsrs5S0(GradeGood, 3); s != fsrs5ClampS(fsrs5W[2]) {
		t.Fatalf("S0(good) = %v, want w2", s)
	}
	// Easy is the product rule 16-2*bankDiff, and a missing difficulty reads as the middle.
	for _, c := range []struct {
		bankDiff int
		want     float64
	}{{1, 14}, {2, 12}, {3, 10}, {4, 8}, {5, 6}, {0, 10}, {9, 10}} {
		if s := fsrs5S0(GradeEasy, c.bankDiff); s != c.want {
			t.Fatalf("S0(easy, diff %d) = %v, want %v", c.bankDiff, s, c.want)
		}
	}

	// Difficulty: no prior without bank data, and a hard question starts harder than an easy one.
	if d := fsrs5DInit(3, 0); d != fsrs5D0(3) {
		t.Fatalf("DInit without a prior = %v, want D0 %v", d, fsrs5D0(3))
	}
	if easy, hard := fsrs5DInit(3, 1), fsrs5DInit(3, 5); hard <= easy {
		t.Fatalf("a hard question must start harder: easy=%v hard=%v", easy, hard)
	}
	if d := fsrs5UpdateD(5, 4, 0); d >= 5 {
		t.Fatalf("an Easy grade must lower difficulty: %v", d)
	}
	if d := fsrs5UpdateD(5, 1, 0); d <= 5 {
		t.Fatalf("an Again grade must raise difficulty: %v", d)
	}

	// Success grows stability, a lapse shrinks it, and a recall the scheduler expected to fail
	// is capped at h=0.5.
	if s := fsrs5Success(10, 5, 0.9, 1); s <= 10 {
		t.Fatalf("success stability = %v, want > 10", s)
	}
	if s := fsrs5Lapse(10, 5, 0.9); s >= 10 {
		t.Fatalf("lapse stability = %v, want < 10", s)
	}
	if a, b := fsrs5Success(10, 5, 0.2, 1), fsrs5Success(10, 5, 0.2, 0.5); math.Abs(a-b) > 1e-9 {
		t.Fatalf("h must be capped at 0.5 when R<0.5: %v vs %v", a, b)
	}
	if s := fsrs5Success(3650, 1, 0.1, 1); s > fsrs5MaxS {
		t.Fatalf("stability must saturate at %v, got %v", fsrs5MaxS, s)
	}

	// Short-term reinforcement: right grows, wrong halves.
	if s := fsrs5ShortTerm(10, 3); s <= 10 {
		t.Fatalf("short-term right = %v, want > 10", s)
	}
	if s := fsrs5ShortTerm(10, 1); s >= 10 {
		t.Fatalf("short-term wrong = %v, want < 10", s)
	}

	// Fuzz is deterministic, bounded to ±8%, and only applies from three days up.
	d1, p1 := fsrs5FuzzDays(10, "p1", "q1", 1, true)
	d2, p2 := fsrs5FuzzDays(10, "p1", "q1", 1, true)
	if d1 != d2 || p1 != p2 {
		t.Fatalf("fuzz must be deterministic: %d/%v vs %d/%v", d1, p1, d2, p2)
	}
	if d1 < 9 || d1 > 11 {
		t.Fatalf("fuzz on 10 days = %d, want 9..11", d1)
	}
	if _, p := fsrs5FuzzDays(2, "p1", "q1", 1, true); p != 0 {
		t.Fatalf("short intervals must not be fuzzed, got %v", p)
	}
	if d, p := fsrs5FuzzDays(10, "p1", "q1", 1, false); d != 10 || p != 0 {
		t.Fatalf("fuzz disabled must be a no-op, got %d/%v", d, p)
	}

	// lastIntervalDays prefers the stored interval over the due/last-review difference, because
	// POST /defer moves due_at without a review.
	if d := lastIntervalDays(FSRSCard{LastInterval: 7, DueAt: 100, LastReviewAt: 50}); d != 7 {
		t.Fatalf("lastIntervalDays = %d, want the stored 7", d)
	}
	if d := lastIntervalDays(FSRSCard{DueAt: 11 * 86400, LastReviewAt: 86400}); d != 10 {
		t.Fatalf("lastIntervalDays fallback = %d, want 10", d)
	}
	if d := lastIntervalDays(FSRSCard{}); d != 0 {
		t.Fatalf("lastIntervalDays of a fresh card = %d, want 0", d)
	}
}

// TestQuizV2FSRS5FirstIntervalAndRetentionTarget checks that the first Easy interval is
// 14/12/10/8/6 days, that it is anchored on the study-day boundary, and that raising the target
// retention tightens it.
//
// TestQuizV2FSRS5FirstIntervalAndRetentionTarget 检查首答 Easy 的间隔是 14/12/10/8/6 天、
// 锚定在学习日边界上，并确认调高目标保持率会收紧它。
func TestQuizV2FSRS5FirstIntervalAndRetentionTarget(t *testing.T) {
	now := int64(1_700_000_000)
	nextRefresh := now + 6*3600

	for _, c := range []struct {
		bankDiff int
		wantDays int
	}{{1, 14}, {2, 12}, {3, 10}, {4, 8}, {5, 6}} {
		next, trace := FSRSScheduleV2("p1", "q1", FSRSCard{}, GradeEasy, 1, now, nextRefresh,
			0.90, c.bankDiff, false, false)
		wantDue := nextRefresh + int64(c.wantDays-1)*86400
		if next.DueAt != wantDue || next.LastInterval != c.wantDays {
			t.Fatalf("easy diff %d: due=%d interval=%d, want %d/%d",
				c.bankDiff, next.DueAt, next.LastInterval, wantDue, c.wantDays)
		}
		if next.Stability != float64(c.wantDays) {
			t.Fatalf("easy diff %d: S0 = %v, want %d", c.bankDiff, next.Stability, c.wantDays)
		}
		if trace.Days != c.wantDays {
			t.Fatalf("easy diff %d: trace days = %d, want %d", c.bankDiff, trace.Days, c.wantDays)
		}
	}

	// Raising the target retention must shorten the first interval, not lengthen it.
	loose, _ := FSRSScheduleV2("p1", "q1", FSRSCard{}, GradeEasy, 1, now, nextRefresh, 0.90, 3, false, false)
	tight, _ := FSRSScheduleV2("p1", "q1", FSRSCard{}, GradeEasy, 1, now, nextRefresh, 0.95, 3, false, false)
	if tight.LastInterval >= loose.LastInterval {
		t.Fatalf("rTarget 0.95 must tighten the interval: %d vs %d", tight.LastInterval, loose.LastInterval)
	}

	// A first Good answer is w2 days, and a first guess/partial is never a multi-day interval.
	good, _ := FSRSScheduleV2("p1", "q1", FSRSCard{}, GradeGood, 1, now, nextRefresh, 0.90, 3, false, false)
	if good.Stability != fsrsClamp(fsrs5W[2], 0.1, fsrs5MaxS) {
		t.Fatalf("first Good stability = %v, want w2", good.Stability)
	}
	for _, grade := range []int{GradeGuess, GradePartial} {
		first, _ := FSRSScheduleV2("p1", "q1", FSRSCard{}, grade, fsrs5H(grade), now, nextRefresh, 0.90, 3, false, false)
		if first.DueAt != nextRefresh || first.LastInterval != 1 {
			t.Fatalf("first grade %d must land on tomorrow, got due=%d interval=%d",
				grade, first.DueAt, first.LastInterval)
		}
	}
}

// TestQuizV2FSRS5FlashbackTraps is trap 1 and trap 2 in one test: a flashback on an old card
// must not overwrite the interval it just earned, and a wrong flashback must drift difficulty
// gently instead of running a full update.
//
// TestQuizV2FSRS5FlashbackTraps 在一个测试里覆盖陷阱 1 与陷阱 2：老卡上的回闪绝不能覆盖它刚
// 挣到的间隔，而答错的回闪必须轻微漂移 difficulty 而不是跑完整更新。
func TestQuizV2FSRS5FlashbackTraps(t *testing.T) {
	now := int64(1_700_000_000)
	nextRefresh := now + 6*3600

	// An old card that was answered correctly a moment ago and now carries a ten-day interval.
	old := FSRSCard{
		State: FSRSStateReview, Stability: 12, Difficulty: 5, Reps: 3, Lapses: 1,
		DueAt: nextRefresh + 9*86400, LastReviewAt: now - 60, LastInterval: 10,
	}
	next, trace := FSRSScheduleV2("p1", "q1", old, GradeGood, 1, now, nextRefresh, 0.90, 3, true, true)
	if next.Stability != old.Stability || next.Difficulty != old.Difficulty ||
		next.DueAt != old.DueAt || next.LastInterval != old.LastInterval {
		t.Fatalf("a flashback on an old card must not move the schedule:\n old=%+v\n new=%+v", old, next)
	}
	if next.DayRecovered != 1 {
		t.Fatalf("a recovered flashback must be counted: %+v", next)
	}
	if next.DayReps != old.DayReps+1 {
		t.Fatalf("a flashback must still consume the daily budget: %d", next.DayReps)
	}
	if trace.Days != 10 {
		t.Fatalf("trace days = %d, want the untouched 10", trace.Days)
	}

	// The same card answered wrong: stability shrinks, difficulty rises by exactly 0.3, and the
	// card goes back to tomorrow.
	wrong, _ := FSRSScheduleV2("p1", "q1", old, GradeAgain, 0, now, nextRefresh, 0.90, 3, true, true)
	if wrong.Stability >= old.Stability {
		t.Fatalf("a wrong flashback must shrink stability: %v -> %v", old.Stability, wrong.Stability)
	}
	if math.Abs(wrong.Difficulty-(old.Difficulty+0.3)) > 1e-9 {
		t.Fatalf("a wrong flashback must drift D by +0.3: %v -> %v", old.Difficulty, wrong.Difficulty)
	}
	if wrong.DueAt != nextRefresh || wrong.LastInterval != 1 || wrong.State != FSRSStateRelearning {
		t.Fatalf("a wrong flashback must land on tomorrow in relearning: %+v", wrong)
	}
	if wrong.DayFailed != 1 {
		t.Fatalf("a wrong flashback must be counted as a failure: %+v", wrong)
	}

	// A correct flashback on a card that is not yet due tomorrow reinforces it and moves it to
	// the boundary.
	pending := FSRSCard{State: FSRSStateLearning, Stability: 2, Difficulty: 6, DueAt: now - 100}
	reinforced, _ := FSRSScheduleV2("p1", "q1", pending, GradeGood, 1, now, nextRefresh, 0.90, 3, true, true)
	if reinforced.DueAt != nextRefresh || reinforced.LastInterval != 1 {
		t.Fatalf("a same-sitting flashback must land on tomorrow: %+v", reinforced)
	}
	if reinforced.Stability <= pending.Stability {
		t.Fatalf("a correct flashback must reinforce stability: %v -> %v", pending.Stability, reinforced.Stability)
	}
	if math.Abs(reinforced.Difficulty-(pending.Difficulty-0.1)) > 1e-9 {
		t.Fatalf("a correct flashback must drift D by -0.1: %v", reinforced.Difficulty)
	}
}

// TestQuizV2FSRS5GuessNeverExtends is trap 4: a guessed answer may keep an interval but never
// lengthen it.
//
// TestQuizV2FSRS5GuessNeverExtends 是陷阱 4：蒙对可以保住间隔，但绝不延长它。
func TestQuizV2FSRS5GuessNeverExtends(t *testing.T) {
	now := int64(1_700_000_000)
	nextRefresh := now + 6*3600
	prev := FSRSCard{
		State: FSRSStateReview, Stability: 20, Difficulty: 5, Reps: 2,
		DueAt: nextRefresh - 86400, LastReviewAt: now - 10*86400, LastInterval: 10,
	}
	next, trace := FSRSScheduleV2("p1", "q1", prev, GradeGuess, fsrs5H(GradeGuess), now, nextRefresh,
		0.90, 3, false, false)
	if next.LastInterval > 10 {
		t.Fatalf("a guess must not lengthen the interval: %d > 10", next.LastInterval)
	}
	if next.DueAt > nextRefresh+9*86400 {
		t.Fatalf("a guess must not push the due date past the old interval: %d", next.DueAt)
	}
	if next.Stability <= prev.Stability {
		t.Fatalf("a guess is still a success, so stability should grow: %v", next.Stability)
	}
	if trace.H != 0.25 {
		t.Fatalf("guess hazard = %v, want 0.25", trace.H)
	}

	// A lapse always resets the interval to one day, whatever the card carried.
	lapse, _ := FSRSScheduleV2("p1", "q1", prev, GradeAgain, 0, now, nextRefresh, 0.90, 3, false, false)
	if lapse.LastInterval != 1 || lapse.DueAt != nextRefresh {
		t.Fatalf("a lapse must reset the interval: %+v", lapse)
	}
	if lapse.Lapses != prev.Lapses+1 {
		t.Fatalf("a lapse must be counted: %d", lapse.Lapses)
	}
}

// ── Service behaviour ────────────────────────────────────────────────────────────────────

// TestQuizV2NeedsRatingWritesNothing is P-02: an ungraded subjective answer asks for the model
// answer, so no attempt, no streak and no log row may be written.
//
// TestQuizV2NeedsRatingWritesNothing 是 P-02：未评分的主观题是在要参考答案，因此不能写任何
// 作答、连对或日志行。
func TestQuizV2NeedsRatingWritesNothing(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	resp, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q4"})
	if err != nil {
		t.Fatalf("submit unrated subjective: %v", err)
	}
	if !resp.NeedsRating || resp.Correct {
		t.Fatalf("unrated subjective must ask for a rating: %+v", resp)
	}
	if resp.CorrectAnswer == "" {
		t.Fatal("the model answer must still travel back")
	}
	if st, err := svc.qv2LoadState(ctx, "p1", "q4"); err != nil || st != nil {
		t.Fatalf("no state row may be written: %+v err=%v", st, err)
	}
	db, err := svc.user()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	var logs int
	if err := db.QueryRow(`SELECT COUNT(*) FROM quiz_review_log WHERE profile_id = 'p1' AND qid = 'q4'`).Scan(&logs); err != nil {
		t.Fatalf("count logs: %v", err)
	}
	if logs != 0 {
		t.Fatalf("no review log may be written, got %d", logs)
	}

	// The same question with a rating is a real answer.
	graded, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q4", Rating: FSRSRatingGood})
	if err != nil || graded.NeedsRating || !graded.Correct {
		t.Fatalf("rated subjective must be graded: %+v err=%v", graded, err)
	}
}

// TestQuizV2FlashbackCapAndCrossDayReset is M6 plus trap 2: the server refuses a fourth
// flashback of one card in a day, and the counters start over when the study day changes.
//
// TestQuizV2FlashbackCapAndCrossDayReset 是 M6 加陷阱 2：服务端拒绝同一张卡片一天内的第四次
// 回闪，而计数在学习日变化时从零开始。
func TestQuizV2FlashbackCapAndCrossDayReset(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	for i := 0; i < qv2MaxFlashbacksPerDay; i++ {
		resp, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "A", IsFlashback: true})
		if err != nil {
			t.Fatalf("flashback %d: %v", i+1, err)
		}
		if resp.FlashbackRejected {
			t.Fatalf("flashback %d must be accepted", i+1)
		}
		if resp.SRS.DayReps != i+1 {
			t.Fatalf("flashback %d: day reps = %d", i+1, resp.SRS.DayReps)
		}
	}
	rejected, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "A", IsFlashback: true})
	if err != nil {
		t.Fatalf("fourth flashback: %v", err)
	}
	if !rejected.FlashbackRejected {
		t.Fatalf("the fourth flashback must be refused: %+v", rejected)
	}
	if rejected.SRS.DayReps != qv2MaxFlashbacksPerDay {
		t.Fatalf("a refused flashback must not consume budget: %d", rejected.SRS.DayReps)
	}

	// Trap 2: a card whose counters belong to an earlier day starts today at zero.
	db, err := svc.user()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	if _, err := db.Exec(`UPDATE quiz_srs_cards SET day_ymd = '2000-01-01' WHERE profile_id = 'p1' AND qid = 'q1'`); err != nil {
		t.Fatalf("rewind day: %v", err)
	}
	fresh, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "A", IsFlashback: true})
	if err != nil {
		t.Fatalf("flashback after rollover: %v", err)
	}
	if fresh.FlashbackRejected {
		t.Fatal("a card from an earlier day must be flashable again")
	}
	if fresh.SRS.DayReps != 1 {
		t.Fatalf("day reps after rollover = %d, want 1", fresh.SRS.DayReps)
	}
}

// TestQuizV2AdjustSRSReplay is trap 3: a re-grade replaces the review it corrects instead of
// adding a second one, so the repetition count and the interval do not compound.
//
// TestQuizV2AdjustSRSReplay 是陷阱 3：重判替换它纠正的那次复习而不是再加一次，因此重复次数与
// 间隔不会复利。
func TestQuizV2AdjustSRSReplay(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	first, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "A", ElapsedMs: 4000})
	if err != nil {
		t.Fatalf("first answer: %v", err)
	}
	before, err := svc.qv2LoadCard(ctx, "p1", "q1")
	if err != nil {
		t.Fatalf("load card: %v", err)
	}
	adjusted, err := svc.AdjustSRS(ctx, "p1", dto.QuizSRSAdjustReq{QID: "q1", Action: "easy"})
	if err != nil {
		t.Fatalf("adjust easy: %v", err)
	}
	if adjusted.Reps != first.SRS.Reps {
		t.Fatalf("a replay must not add a repetition: %d -> %d", first.SRS.Reps, adjusted.Reps)
	}
	if adjusted.Stability <= before.Stability {
		t.Fatalf("Easy must still grow stability: %v -> %v", before.Stability, adjusted.Stability)
	}

	logs, err := svc.qv2RecentReviewLogs(ctx, "p1", "q1", 5)
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	if len(logs) != 2 {
		t.Fatalf("want the answer plus the replay, got %d rows", len(logs))
	}
	if logs[0].Source != "adjust" || logs[0].Flags&qv2FlagAdjustReplay == 0 {
		t.Fatalf("the newest row must be a marked replay: %+v", logs[0])
	}
	if logs[0].RepsBefore != 0 || logs[0].IntervalBefore != 0 {
		t.Fatalf("the replay must start from the pre-review snapshot: %+v", logs[0])
	}
	if logs[0].CleanStreakBefore != logs[1].CleanStreakBefore {
		t.Fatalf("the replay must restore the streak base: %d vs %d",
			logs[0].CleanStreakBefore, logs[1].CleanStreakBefore)
	}

	// The four buttons are the contract; an unknown one is rejected.
	for _, c := range []struct {
		action string
		grade  int
	}{{"master", GradeMastered}, {"partial", GradePartial}, {"guess", GradeGuess}, {"easy", GradeEasy}} {
		if got := qv2GradeFromAction(c.action); got != c.grade {
			t.Fatalf("action %q -> grade %d, want %d", c.action, got, c.grade)
		}
	}
	if _, err := svc.AdjustSRS(ctx, "p1", dto.QuizSRSAdjustReq{QID: "q1", Action: "nonsense"}); err == nil {
		t.Fatal("an unknown action must be rejected")
	}
}

// TestQuizV2ReviewLogSnapshot checks that every graded review leaves a full before/after row.
//
// TestQuizV2ReviewLogSnapshot 检查每次判分复习都留下一条完整的前后快照。
func TestQuizV2ReviewLogSnapshot(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	resp, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "A", ElapsedMs: 2000})
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	logs, err := svc.qv2RecentReviewLogs(ctx, "p1", "q1", 5)
	if err != nil || len(logs) != 1 {
		t.Fatalf("logs = %d, err = %v", len(logs), err)
	}
	l := logs[0]
	if l.Source != "answer" || l.Grade != GradeGood || l.AlgoVer != 2 {
		t.Fatalf("log header = %+v", l)
	}
	if l.RepsBefore != 0 || l.LastReviewBefore != 0 || l.IntervalBefore != 0 {
		t.Fatalf("a first review must start from zero: %+v", l)
	}
	if l.StabilityAfter != fsrs5W[2] || l.IntervalAfter != resp.SRS.LastInterval {
		t.Fatalf("log after-values must match the card: %+v vs %+v", l, resp.SRS)
	}
	if l.ElapsedMs != 2000 || l.Flags&qv2FlagFastAnswer == 0 {
		t.Fatalf("elapsed time and its flag must be recorded: %+v", l)
	}
	if l.Flags&qv2FlagVeryFast != 0 {
		t.Fatalf("two seconds is fast but not very fast: %+v", l)
	}
	if l.Flags&qv2FlagClockMismatch != 0 {
		t.Fatalf("a first answer cannot have a clock mismatch: %+v", l)
	}
}

// TestQuizV2PlanDeferForecastAndSRSDetail covers the three new read endpoints.
//
// TestQuizV2PlanDeferForecastAndSRSDetail 覆盖三个新的读取接口。
func TestQuizV2PlanDeferForecastAndSRSDetail(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "预测", Scope: dto.QuizPlanScope{Banks: []string{"oral"}},
		DailyNew: 5, DailyReview: 10, SetActive: true,
		// Skip-tomorrow is off so a first Good answer keeps its w2 interval (three days),
		// which is what makes the day-3 bucket predictable.
		SkipTomorrowOnFirstRight: qv2BoolPtr(false),
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "A", PlanID: plan.PlanID, ElapsedMs: 4000,
	}); err != nil {
		t.Fatalf("answer: %v", err)
	}

	detail, err := svc.GetSRSDetail(ctx, "p1", "q1")
	if err != nil {
		t.Fatalf("srs detail: %v", err)
	}
	if detail.Card == nil || detail.CurrentR <= 0.9 || len(detail.Logs) != 1 {
		t.Fatalf("srs detail = %+v", detail)
	}
	if len(detail.Card.Explain) == 0 {
		t.Fatal("the detail must explain the last review")
	}

	forecast, err := svc.GetPlanForecast(ctx, "p1", plan.PlanID, 7)
	if err != nil {
		t.Fatalf("forecast: %v", err)
	}
	if forecast.Days != 7 || len(forecast.Items) != 7 {
		t.Fatalf("forecast shape = %+v", forecast)
	}
	total := 0
	for _, item := range forecast.Items {
		total += item.DueCount
	}
	if total != 1 {
		t.Fatalf("the one scheduled card must appear exactly once, got %d", total)
	}
	if forecast.Items[3].DueCount != 1 {
		t.Fatalf("a first Good answer is due on day 3, got %+v", forecast.Items)
	}
	if forecast.OverdueCount != 0 {
		t.Fatalf("nothing is overdue yet: %+v", forecast)
	}

	// A deferral with keep=0 pushes everything to tomorrow and reports it.
	deferred, err := svc.DeferPlanOverflow(ctx, "p1", plan.PlanID, qv2IntPtr(0))
	if err != nil {
		t.Fatalf("defer: %v", err)
	}
	if deferred.DeferredCount != 0 {
		t.Fatalf("nothing is due today, so nothing can be deferred: %+v", deferred)
	}
	if deferred.Plan.PlanID != plan.PlanID {
		t.Fatalf("the refreshed plan must travel back: %+v", deferred.Plan)
	}
}

// TestQuizV2ExamWrongEntersTomorrow is User Round 1 A5: a question missed in a mock exam joins
// tomorrow's review, creating a card when there is none and only moving due_at when there is.
//
// TestQuizV2ExamWrongEntersTomorrow 是 User Round 1 A5：模考答错的题进入明日复习，没有卡片时
// 建一张，有卡片时只移动 due_at。
func TestQuizV2ExamWrongEntersTomorrow(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	now := time.Now().Unix()
	_, _, nextRefresh := qv2StudyDayBoundsInTZ(now, 2, qv2DefaultTimezone)

	if _, err := svc.SubmitExam(ctx, "p1", dto.QuizExamSubmitReq{
		Title: "模考", QIDs: []string{"q1"}, Answers: map[string]string{"q1": "B"},
	}); err != nil {
		t.Fatalf("submit exam: %v", err)
	}
	card, err := svc.qv2LoadCard(ctx, "p1", "q1")
	if err != nil {
		t.Fatalf("load card: %v", err)
	}
	if card.State != FSRSStateLearning || card.DueAt != nextRefresh ||
		card.Stability != fsrs5W[0] || card.LastInterval != 1 || card.AlgoVer != 2 {
		t.Fatalf("a missed exam question must create an initial learning card: %+v", card)
	}

	// A card that already exists only has its due date pulled forward; its memory is untouched.
	db, err := svc.user()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	if _, err := db.Exec(`UPDATE quiz_srs_cards
		SET stability = 30, difficulty = 4, due_at = ?, last_review_at = ?
		WHERE profile_id = 'p1' AND qid = 'q1'`, now+30*86400, now-86400); err != nil {
		t.Fatalf("seed far card: %v", err)
	}
	if _, err := svc.SubmitExam(ctx, "p1", dto.QuizExamSubmitReq{
		Title: "模考2", QIDs: []string{"q1"}, Answers: map[string]string{"q1": "B"},
	}); err != nil {
		t.Fatalf("submit exam 2: %v", err)
	}
	card, err = svc.qv2LoadCard(ctx, "p1", "q1")
	if err != nil {
		t.Fatalf("load card 2: %v", err)
	}
	if card.DueAt != nextRefresh {
		t.Fatalf("a missed exam question must be pulled forward: due=%d want %d", card.DueAt, nextRefresh)
	}
	if card.Stability != 30 || card.Difficulty != 4 {
		t.Fatalf("an exam answer must not rewrite the memory state: %+v", card)
	}
}

// TestQuizV2V1RollbackScheduler pins the emergency rollback: with quiz-algo-version 1 the site
// runs the old study-day scheduler and stamps no algorithm version.
//
// TestQuizV2V1RollbackScheduler 固定紧急回滚：quiz-algo-version 为 1 时站点运行旧的学习日
// 调度器，且不写算法版本。
func TestQuizV2V1RollbackScheduler(t *testing.T) {
	env := qv2NewTestEnv(t)
	one := 1
	svc := NewQuizV2Service(&config.BlogConfig{
		QuizBankPath:    env.bankPath,
		QuizUserDBPath:  env.userPath,
		QuizAlgoVersion: &one,
	}, "secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	ctx := context.Background()

	now := time.Now().Unix()
	_, _, nextRefresh := qv2StudyDayBoundsInTZ(now, 2, qv2DefaultTimezone)

	resp, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "B"})
	if err != nil {
		t.Fatalf("v1 answer: %v", err)
	}
	if resp.SRS.DueAt != nextRefresh {
		t.Fatalf("v1 Again must land on nextRefresh: %d vs %d", resp.SRS.DueAt, nextRefresh)
	}
	if resp.SRS.AlgoVer != 0 {
		t.Fatalf("the v1 scheduler must not stamp an algorithm version: %+v", resp.SRS)
	}
	if resp.SRS.Stability != fsrsClamp(0.2, 0.1, fsrs5MaxS) && resp.SRS.Stability > 1 {
		t.Fatalf("v1 first-learn Again stability = %v", resp.SRS.Stability)
	}

	// And a correct answer keeps the v1 shape: one day, stability 1.
	ok, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q2", Choice: "AB"})
	if err != nil {
		t.Fatalf("v1 correct: %v", err)
	}
	if ok.SRS.DueAt != nextRefresh || ok.SRS.Stability != 1.0 {
		t.Fatalf("v1 first-learn Good = %+v", ok.SRS)
	}
}

// TestQuizV2PrefsMigrationV0 checks the one-shot preference migration: a blob without a version
// gains the scheduling keys, the streak threshold becomes 4, and everything the reader chose is
// carried through.
//
// TestQuizV2PrefsMigrationV0 检查一次性偏好迁移：没有版本号的块获得调度键、连对阈值变为 4，
// 而读者选过的一切都原样带过。
func TestQuizV2PrefsMigrationV0(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	db, err := svc.user()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	legacy := `{"autoNext":false,"shuffleOptions":true,"fontSize":"lg","nickname":"小明",` +
		`"refreshHour":3,"activePlanId":"pl-1","masterStreakAfterWrong":7}`
	if _, err := db.Exec(`INSERT INTO quiz_user_prefs (profile_id, prefs_json, updated_at) VALUES ('p1', ?, 0)`, legacy); err != nil {
		t.Fatalf("seed legacy prefs: %v", err)
	}

	prefs, err := svc.qv2LoadPrefs(ctx, "p1")
	if err != nil {
		t.Fatalf("load prefs: %v", err)
	}
	if prefs.MasterStreakAfterWrong != 4 {
		t.Fatalf("a v0 blob must be migrated to the new default 4, got %d", prefs.MasterStreakAfterWrong)
	}
	if prefs.PrefsVersion != qv2PrefsVersion {
		t.Fatalf("prefs version = %d, want %d", prefs.PrefsVersion, qv2PrefsVersion)
	}
	if prefs.Timezone != qv2DefaultTimezone || prefs.RTarget != 0.90 {
		t.Fatalf("scheduling keys not filled: %+v", prefs)
	}
	if prefs.FuzzEnabled == nil || !*prefs.FuzzEnabled || prefs.ShuffleFlashback == nil || !*prefs.ShuffleFlashback {
		t.Fatalf("fuzz/shuffle must default to on: %+v", prefs)
	}
	if prefs.Nickname != "小明" || prefs.FontSize != "lg" || prefs.ActivePlanID != "pl-1" ||
		!prefs.ShuffleOptions || prefs.AutoNext || prefs.RefreshHour == nil || *prefs.RefreshHour != 3 {
		t.Fatalf("the reader's own choices must survive the migration: %+v", prefs)
	}

	// The migration is written back once, so the next read is a plain read.
	var raw string
	if err := db.QueryRow(`SELECT prefs_json FROM quiz_user_prefs WHERE profile_id = 'p1'`).Scan(&raw); err != nil {
		t.Fatalf("read back: %v", err)
	}
	var stored dto.QuizUserPrefs
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		t.Fatalf("decode stored prefs: %v", err)
	}
	if stored.PrefsVersion != qv2PrefsVersion || stored.MasterStreakAfterWrong != 4 {
		t.Fatalf("the migration must be persisted: %+v", stored)
	}

	// SavePrefs clamps the target retention and repairs an unknown zone.
	if err := svc.SavePrefs(ctx, "p1", dto.QuizUserPrefs{RTarget: 0.99, Timezone: "Mars/Olympus"}); err != nil {
		t.Fatalf("save prefs: %v", err)
	}
	saved, err := svc.qv2LoadPrefs(ctx, "p1")
	if err != nil {
		t.Fatalf("reload prefs: %v", err)
	}
	if saved.RTarget != 0.95 || saved.Timezone != qv2DefaultTimezone {
		t.Fatalf("invalid scheduling keys must be repaired: %+v", saved)
	}
}

// TestQuizV2AntiCheatWindow is M5: the 60-second window trips on ten sub-1.5-second answers or
// fifteen direct-mastery clicks, an unsent elapsed time is never counted as fast, and a client
// clock that claims more time than physically passed is called out.
//
// TestQuizV2AntiCheatWindow 是 M5：60 秒窗口在十次一秒半以内的作答或十五次直接掌握点击时
// 触发；未发送的耗时绝不计为快速；自称耗时超过物理经过时间的客户端时钟会被标出。
func TestQuizV2AntiCheatWindow(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	now := time.Now().Unix()

	// Ten sub-1.5s answers inside one minute pause the session.
	for i := 0; i < qv2GuardVeryFastLimit; i++ {
		flags, paused := svc.qv2GuardAnswer("p1", "s1", now+int64(i), GradeGood, 800)
		if flags&qv2FlagVeryFast == 0 || flags&qv2FlagFastAnswer == 0 {
			t.Fatalf("answer %d must be flagged fast and very fast: %d", i+1, flags)
		}
		wantPaused := i == qv2GuardVeryFastLimit-1
		if paused != wantPaused {
			t.Fatalf("paused after %d very fast answers = %v, want %v", i+1, paused, wantPaused)
		}
	}

	// The same ten answers spread over more than a minute never trip it: the window really is
	// a window, not a session total.
	for i := 0; i < qv2GuardVeryFastLimit; i++ {
		if _, paused := svc.qv2GuardAnswer("p1", "s2", now+int64(i*10), GradeGood, 800); paused {
			t.Fatalf("a spread-out session must not pause at answer %d", i+1)
		}
	}

	// Fifteen direct-mastery clicks inside one minute pause it as well.
	paused := false
	for i := 0; i < qv2GuardDirectMasterLimit; i++ {
		_, paused = svc.qv2GuardAnswer("p1", "s3", now+int64(i), GradeMastered, 0)
	}
	if !paused {
		t.Fatal("fifteen direct mastery clicks must pause the session")
	}

	// elapsedMs == 0 means "not sent" (an older client, or a test) and is never fast.
	flags, paused := svc.qv2GuardAnswer("p1", "s4", now, GradeGood, 0)
	if flags&qv2FlagFastAnswer != 0 || flags&qv2FlagVeryFast != 0 || paused {
		t.Fatalf("an unsent elapsed time must not be flagged: %d paused=%v", flags, paused)
	}

	// A client that claims a minute of thinking one second after its last answer is lying.
	flags, _ = svc.qv2GuardAnswer("p1", "s4", now+1, GradeGood, 60000)
	if flags&qv2FlagClockMismatch == 0 {
		t.Fatalf("a 60s claim after 1s must be flagged as a clock mismatch: %d", flags)
	}

	// Three seconds is the floor of a recall: 2999ms is fast, 3000ms is not.
	if flags, _ := svc.qv2GuardAnswer("p1", "s5", now, GradeGood, 2999); flags&qv2FlagFastAnswer == 0 {
		t.Fatalf("2999ms must be flagged fast: %d", flags)
	}
	if flags, _ := svc.qv2GuardAnswer("p1", "s6", now, GradeGood, 3000); flags&qv2FlagFastAnswer != 0 {
		t.Fatalf("3000ms must not be flagged fast: %d", flags)
	}
}

// TestQuizV2FSRS5EffectiveDaysCap pins t_eff = min(t_actual, 2*I_planned): a month away from a
// five-day card is capped at ten days, so the success formula is not paid for the absence.
//
// TestQuizV2FSRS5EffectiveDaysCap 固定 t_eff = min(t_actual, 2*I_planned)：离开一张五天卡片
// 一个月，按十天封顶，成功公式因此不会为「缺席」付钱。
func TestQuizV2FSRS5EffectiveDaysCap(t *testing.T) {
	now := int64(1_700_000_000)
	nextRefresh := now + 6*3600

	// planned = 5 days, actual = 30 days.
	prev := FSRSCard{
		State: FSRSStateReview, Stability: 10, Difficulty: 5, Reps: 3,
		DueAt: now - 25*86400, LastReviewAt: now - 30*86400, LastInterval: 5,
	}
	next, trace := FSRSScheduleV2("p1", "q1", prev, GradeGood, 1, now, nextRefresh, 0.90, 3, false, false)
	if trace.TPlanned != 5 || trace.TActual != 30 {
		t.Fatalf("trace days = planned %d / actual %d, want 5 / 30", trace.TPlanned, trace.TActual)
	}
	if trace.TEff != 10 {
		t.Fatalf("t_eff = %d, want 10 (2 x planned)", trace.TEff)
	}
	if math.Abs(trace.Retention-fsrs5R(10, 10)) > 1e-9 {
		t.Fatalf("retention = %v, want R(10,10) = %v", trace.Retention, fsrs5R(10, 10))
	}
	if !strings.Contains(strings.Join(trace.Factors, "|"), "逾期封顶 2×") {
		t.Fatalf("the cap must be explained: %v", trace.Factors)
	}

	// The gain must be the capped one, not the one the raw 30-day gap would have earned.
	uncapped := fsrs5Success(10, 5, fsrs5R(30, 10), 1)
	if next.Stability >= uncapped {
		t.Fatalf("capped stability %v must be below the uncapped %v", next.Stability, uncapped)
	}
	if math.Abs(next.Stability-fsrs5Success(10, 5, fsrs5R(10, 10), 1)) > 1e-9 {
		t.Fatalf("capped stability = %v, want the t_eff=10 gain", next.Stability)
	}

	// Below twice the planned interval nothing is capped.
	soon := prev
	soon.LastReviewAt = now - 8*86400
	_, soonTrace := FSRSScheduleV2("p1", "q1", soon, GradeGood, 1, now, nextRefresh, 0.90, 3, false, false)
	if soonTrace.TEff != 8 || soonTrace.TEff != soonTrace.TActual {
		t.Fatalf("an 8-day gap on a 5-day card must stay uncapped: %+v", soonTrace)
	}

	// A card with no planned interval (first learn) is never capped either.
	fresh := FSRSCard{LastReviewAt: now - 40*86400}
	_, freshTrace := FSRSScheduleV2("p1", "q1", fresh, GradeGood, 1, now, nextRefresh, 0.90, 3, false, false)
	if freshTrace.TEff != 40 || freshTrace.TPlanned != 0 {
		t.Fatalf("a first-learn card must not be capped: %+v", freshTrace)
	}
}

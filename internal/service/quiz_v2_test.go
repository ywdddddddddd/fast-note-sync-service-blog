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
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	gosqlite "github.com/glebarez/sqlite"
	"github.com/haierkeys/fast-note-sync-service/internal/config"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/xuri/excelize/v2"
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
	db, err := svc.writeDB()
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
	db, err := svc.writeDB()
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

	db, err := svc.writeDB()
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
	svc.bumpProfileVersion("p1")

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
	if got.Summary.AvgDaily != 2 { // 12 / min(14, daysSinceEarliest=6) = 2.0
		t.Fatalf("AvgDaily = %v, want 2", got.Summary.AvgDaily)
	}
	if got.WindowDays != 14 {
		t.Fatalf("WindowDays = %d, want 14", got.WindowDays)
	}
	if got.EarliestDayYmd == "" || got.EarliestStateAt <= 0 || got.HasPreLogHistory {
		t.Fatalf("analytics history fields = day=%q stateAt=%d preLog=%v", got.EarliestDayYmd, got.EarliestStateAt, got.HasPreLogHistory)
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

// T-22 / T-23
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
	if card.StabilityBeforeDay != 0 {
		t.Fatalf("the same-day ceiling must default to 0 on a legacy row: %+v", card)
	}

	// The two new tables and every new column must exist after the migration.
	db, err := svc.writeDB()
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
		{"quiz_srs_cards", "stability_before_day"},
		{"quiz_user_state", "best_streak"}, {"quiz_user_state", "last_streak_day"},
		{"quiz_user_state", "graduated_reason"}, {"quiz_user_state", "clean_streak"},
		{"quiz_user_state", "last_clean_at"},
		{"quiz_review_log", "reps_before"}, {"quiz_review_log", "last_review_before"},
		{"quiz_review_log", "clean_streak_before"}, {"quiz_review_log", "last_clean_at_before"},
		{"quiz_review_log", "elapsed_ms"}, {"quiz_review_log", "flags"}, {"quiz_review_log", "algo_ver"},
		{"quiz_review_log", "due_before"}, {"quiz_review_log", "due_after"},
		{"quiz_review_log", "algo_semver"},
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

// T-21 / T-33
func TestQuizV2StudyDayBoundsAndPrefs(t *testing.T) {
	loc := qv2LoadLocation(qv2DefaultTimezone)
	t0159 := time.Date(2026, 12, 11, 1, 59, 59, 0, loc)
	ymd1, start1, next1 := qv2StudyDayBoundsInTZ(t0159.Unix(), 2, qv2DefaultTimezone)
	if ymd1 != "2026-12-10" {
		t.Fatalf("01:59:59 dayYmd = %q, want 2026-12-10", ymd1)
	}
	wantStart1 := time.Date(2026, 12, 10, 2, 0, 0, 0, loc).Unix()
	wantNext1 := time.Date(2026, 12, 11, 2, 0, 0, 0, loc).Unix()
	if start1 != wantStart1 || next1 != wantNext1 {
		t.Fatalf("01:59:59 bounds = (%d, %d), want (%d, %d)", start1, next1, wantStart1, wantNext1)
	}

	t0200 := time.Date(2026, 12, 11, 2, 0, 0, 0, loc)
	ymd2, start2, next2 := qv2StudyDayBoundsInTZ(t0200.Unix(), 2, qv2DefaultTimezone)
	if ymd2 != "2026-12-11" {
		t.Fatalf("02:00:00 dayYmd = %q, want 2026-12-11", ymd2)
	}
	wantStart2 := time.Date(2026, 12, 11, 2, 0, 0, 0, loc).Unix()
	wantNext2 := wantStart2 + 86400
	if start2 != wantStart2 || next2 != wantNext2 {
		t.Fatalf("02:00:00 bounds = (%d, %d), want (%d, %d)", start2, next2, wantStart2, wantNext2)
	}

	// M8: an empty zone falls back to the product default (CST, +08:00), never to the server's
	// local zone — a container running in UTC must not shift everybody's day by eight hours.
	if _, offset := time.Unix(1_700_000_000, 0).In(qv2LoadLocation("")).Zone(); offset != 8*3600 {
		t.Fatalf("an empty zone must fall back to +08:00, got %d", offset)
	}
	if _, offset := time.Unix(1_700_000_000, 0).In(qv2LoadLocation("Mars/Olympus")).Zone(); offset != 8*3600 {
		t.Fatalf("an unknown zone must fall back to +08:00, got %d", offset)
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
	yesterdayYmd, _, _ := qv2StudyDayBoundsInTZ(time.Now().Unix()-86400, 0, qv2DefaultTimezone)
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
	db, err := svc.writeDB()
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
	svc.bumpProfileVersion("p1")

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
	svc.bumpProfileVersion("p1")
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

// T-14 / T-15 / T-16 / T-19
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
	db, err := svc.writeDB()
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
// T-01 / T-02 / T-03 / T-04 / T-05 / T-06 / T-07 / T-08 / T-10 / T-11 / T-13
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
	// T-01: and it is strictly decreasing in t, point by point — a curve that dipped anywhere
	// would make a longer absence look like better recall.
	prevR := 1.0
	for _, elapsed := range []float64{0, 0.5, 1, 2, 5, 10, 20, 50, 100, 365} {
		r := fsrs5R(elapsed, 10)
		if r > prevR+1e-12 {
			t.Fatalf("R must decrease with t: R(%v,10) = %v after %v", elapsed, r, prevR)
		}
		prevR = r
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

	// T-03: the gain is monotone in both directions — the closer the card was to being forgotten
	// the more a recall is worth, and the harder the question the less it pays.
	lastGain := 0.0
	for _, retention := range []float64{0.95, 0.9, 0.8, 0.7, 0.6, 0.55} {
		gain := fsrs5Success(10, 5, retention, 1)
		if gain <= lastGain {
			t.Fatalf("a lower retention must pay more: R=%v gave %v after %v", retention, gain, lastGain)
		}
		lastGain = gain
	}
	lastGain = math.Inf(1)
	for _, d := range []float64{1, 3, 5, 7, 9} {
		gain := fsrs5Success(10, d, 0.9, 1)
		if gain >= lastGain {
			t.Fatalf("a harder question must pay less: D=%v gave %v after %v", d, gain, lastGain)
		}
		lastGain = gain
	}
	lastLapse := 0.0
	for _, retention := range []float64{0.95, 0.9, 0.8, 0.7} {
		lapse := fsrs5Lapse(100, 5, retention)
		if lapse <= lastLapse {
			t.Fatalf("a lower retention must leave more after a lapse: R=%v gave %v after %v",
				retention, lapse, lastLapse)
		}
		lastLapse = lapse
	}
	lastLapse = math.Inf(1)
	for _, d := range []float64{1, 3, 5, 7, 9} {
		lapse := fsrs5Lapse(100, d, 0.9)
		if lapse >= lastLapse {
			t.Fatalf("a harder question must leave less after a lapse: D=%v gave %v after %v",
				d, lapse, lastLapse)
		}
		lastLapse = lapse
	}

	// T-07: h scales the gain of a success linearly, so a guess earns exactly a quarter of a
	// clean recall and a partial exactly half, while the three tiers stay strictly ordered.
	baseGain := fsrs5Success(10, 5, 0.9, 0)
	goodGain := fsrs5Success(10, 5, 0.9, 1)
	partialGain := fsrs5Success(10, 5, 0.9, fsrs5H(GradePartial))
	guessGain := fsrs5Success(10, 5, 0.9, fsrs5H(GradeGuess))
	if baseGain != 10 {
		t.Fatalf("h=0 must leave stability untouched: %v", baseGain)
	}
	if !(guessGain < partialGain && partialGain < goodGain) {
		t.Fatalf("the h tiers must be ordered: guess=%v partial=%v good=%v",
			guessGain, partialGain, goodGain)
	}
	if ratio := (guessGain - 10) / (goodGain - 10); math.Abs(ratio-0.25) > 1e-9 {
		t.Fatalf("a guess must earn a quarter of a clean recall, got %v", ratio)
	}
	if ratio := (partialGain - 10) / (goodGain - 10); math.Abs(ratio-0.50) > 1e-9 {
		t.Fatalf("a partial must earn half of a clean recall, got %v", ratio)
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

// T-11 / T-30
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

// T-18
// TestQuizV2FSRS5FlashbackTraps is trap 1 and trap 2 in one test: a flashback on an old card
// must not overwrite the interval it just earned, and a wrong flashback must drift difficulty
// gently instead of running a full update. T-38 narrows the positive half — only a card that
// failed today and has not been rescued yet gains stability — so the old "any correct flashback
// reinforces" assertion is gone.
//
// T-18 在一个测试里覆盖陷阱 1 与陷阱 2：老卡上的回闪绝不能覆盖它刚挣到的间隔，而答错的回闪必须
// 轻微漂移 difficulty 而不是跑完整更新。T-38 收窄了正向的那一半——只有今日曾失误且尚未补救的卡
// 才涨 stability——因此旧断言「任何回闪答对都强化」被删除。
func TestQuizV2FSRS5FlashbackTraps(t *testing.T) {
	now := int64(1_700_000_000)
	nextRefresh := now + 6*3600

	// An old card that was answered correctly a moment ago and now carries a ten-day interval.
	old := FSRSCard{
		State: FSRSStateReview, Stability: 12, Difficulty: 5, Reps: 3, Lapses: 1,
		DueAt: nextRefresh + 9*86400, LastReviewAt: now - 60, LastInterval: 10,
	}
	for _, grade := range []int{GradeGood, GradeGuess, GradePartial} {
		next, trace := FSRSScheduleV2("p1", "q1", old, grade, fsrs5H(grade), now, nextRefresh, 0.90, 3, true, true)
		if next.Stability != old.Stability || next.Difficulty != old.Difficulty ||
			next.DueAt != old.DueAt || next.LastInterval != old.LastInterval {
			t.Fatalf("a flashback (grade %d) on an old card must not move the schedule:\n old=%+v\n new=%+v",
				grade, old, next)
		}
		if next.DayRecovered != 1 {
			t.Fatalf("a recovered flashback must be counted: %+v", next)
		}
		if next.DayReps != old.DayReps+1 {
			t.Fatalf("a flashback must still consume the daily budget: %d", next.DayReps)
		}
		if next.LastReviewAt != old.LastReviewAt {
			t.Fatalf("A6①: a flashback must not overwrite LastReviewAt: %d -> %d",
				old.LastReviewAt, next.LastReviewAt)
		}
		if trace.Days != 10 {
			t.Fatalf("trace days = %d, want the untouched 10", trace.Days)
		}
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
	if wrong.LastReviewAt != old.LastReviewAt {
		t.Fatalf("A6①: a wrong flashback must not overwrite LastReviewAt either: %+v", wrong)
	}

	// A card that failed earlier today and has not been rescued yet: this flashback is the one
	// rescue the day allows, and it lands the card on tomorrow's boundary.
	pending := FSRSCard{
		State: FSRSStateLearning, Stability: 2, Difficulty: 6, DueAt: now - 100,
		DayFailed: 1, StabilityBeforeDay: 6,
	}
	reinforced, _ := FSRSScheduleV2("p1", "q1", pending, GradeGood, 1, now, nextRefresh, 0.90, 3, true, true)
	if reinforced.DueAt != nextRefresh || reinforced.LastInterval != 1 {
		t.Fatalf("a same-sitting flashback must land on tomorrow: %+v", reinforced)
	}
	wantS := math.Min(fsrs5ShortTerm(pending.Stability, 3), pending.StabilityBeforeDay)
	if math.Abs(reinforced.Stability-wantS) > 1e-9 {
		t.Fatalf("the rescue must be min(short-term, stability_before_day) = %v, got %v",
			wantS, reinforced.Stability)
	}
	if reinforced.Stability <= pending.Stability {
		t.Fatalf("the first rescue must still reinforce stability: %v -> %v", pending.Stability, reinforced.Stability)
	}
	if math.Abs(reinforced.Difficulty-(pending.Difficulty-0.1)) > 1e-9 {
		t.Fatalf("a correct flashback must drift D by -0.1: %v", reinforced.Difficulty)
	}
}

// T-38
// TestQuizV2FSRS5SameDayCeiling pins the same-day ceiling invariant of M6: the positive flashback
// gain fires at most once per study day, only for a card that failed today and has not been
// rescued yet, is capped at the stability the day started with, and never pulls a due date that
// is already scheduled for tomorrow or later back to tomorrow.
//
// ① 老卡点蒙对/部分会后触发同日回闪且答对：不覆盖跨天 DueAt，不叠乘 ×1.408；
// ② 当日答错卡回闪答对多轮：仅首次补救乘 ×1.408，且 S' <= stability_before_day（新卡 <= w2）；
// ③ 回闪不覆盖 LastReviewAt；
// ④ 回闪答错清零 clean_streak 与 GraduatedReason。
func TestQuizV2FSRS5SameDayCeiling(t *testing.T) {
	now := int64(1_700_000_000)
	nextRefresh := now + 6*3600

	// ① An old card that was answered right a moment ago: its ten-day interval is already
	// scheduled past tomorrow, so a weak success (guess/partial) must leave every scheduling
	// field alone — no ×1.408, no due date pulled forward.
	old := FSRSCard{
		State: FSRSStateReview, Stability: 12, Difficulty: 5, Reps: 3,
		DueAt: nextRefresh + 9*86400, LastReviewAt: now - 60, LastInterval: 10,
		StabilityBeforeDay: 12,
	}
	for _, grade := range []int{GradeGuess, GradePartial, GradeGood} {
		next, _ := FSRSScheduleV2Pure("p1", "q1", old, grade, fsrs5H(grade), now, nextRefresh,
			0.90, 3, true, true)
		if next.Stability != old.Stability {
			t.Fatalf("① grade %d: a card that did not fail today must not gain stability: %v -> %v",
				grade, old.Stability, next.Stability)
		}
		if next.DueAt != old.DueAt || next.LastInterval != old.LastInterval {
			t.Fatalf("① grade %d: the cross-day due date must be kept: due=%d interval=%d",
				grade, next.DueAt, next.LastInterval)
		}
		if next.Difficulty != old.Difficulty {
			t.Fatalf("① grade %d: difficulty must not drift without a rescue: %v -> %v",
				grade, old.Difficulty, next.Difficulty)
		}
		if next.DayRecovered != 1 || next.DayReps != 1 {
			t.Fatalf("① grade %d: only the day counters move: %+v", grade, next)
		}
	}

	// ② A card that failed today: the first rescue multiplies by ~1.408 and every later
	// flashback of the same day leaves stability where the first one left it, capped at the
	// stability the day started with.
	failed := FSRSCard{
		State: FSRSStateRelearning, Stability: 2, Difficulty: 6, Reps: 4,
		DueAt: nextRefresh, LastReviewAt: now - 300, LastInterval: 1,
		DayFailed: 1, StabilityBeforeDay: 6,
	}
	first, _ := FSRSScheduleV2Pure("p1", "q1", failed, GradeGood, 1, now, nextRefresh, 0.90, 3, true, true)
	wantFirst := math.Min(fsrs5ShortTerm(failed.Stability, 3), failed.StabilityBeforeDay)
	if math.Abs(first.Stability-wantFirst) > 1e-9 {
		t.Fatalf("② the first rescue = %v, want min(short-term, before-day) = %v", first.Stability, wantFirst)
	}
	if first.Stability > failed.StabilityBeforeDay {
		t.Fatalf("② the rescue must stay under stability_before_day %v, got %v",
			failed.StabilityBeforeDay, first.Stability)
	}
	second, _ := FSRSScheduleV2Pure("p1", "q1", first, GradeGood, 1, now, nextRefresh, 0.90, 3, true, true)
	if second.Stability != first.Stability {
		t.Fatalf("② a second rescue in the same day must not compound: %v -> %v", first.Stability, second.Stability)
	}
	if second.DayRecovered != 2 {
		t.Fatalf("② every recovered flashback is counted: %+v", second)
	}

	// A brand-new card has no stability of its own yet, so its ceiling is the first-Good w2.
	fresh := FSRSCard{
		State: FSRSStateLearning, Stability: fsrs5W[0], Difficulty: 6,
		DueAt: nextRefresh, LastReviewAt: now - 60, LastInterval: 1, DayFailed: 1,
	}
	freshNext, _ := FSRSScheduleV2Pure("p1", "q1", fresh, GradeGood, 1, now, nextRefresh, 0.90, 3, true, true)
	if freshNext.Stability > fsrs5W[2] {
		t.Fatalf("② a new card's rescue must stay under w2=%v, got %v", fsrs5W[2], freshNext.Stability)
	}

	// ③ A flashback never rewrites LastReviewAt on a card that has one; only a card that never
	// was reviewed gets the timestamp it needs to be scheduled at all.
	if first.LastReviewAt != failed.LastReviewAt {
		t.Fatalf("③ a flashback must not overwrite LastReviewAt: %d -> %d",
			failed.LastReviewAt, first.LastReviewAt)
	}
	never := FSRSCard{State: FSRSStateNew, DueAt: 0, StabilityBeforeDay: 0}
	neverNext, _ := FSRSScheduleV2Pure("p1", "q1", never, GradeGood, 1, now, nextRefresh, 0.90, 3, true, true)
	if neverNext.LastReviewAt != now {
		t.Fatalf("③ a card that was never reviewed must get a timestamp: %d, want %d",
			neverNext.LastReviewAt, now)
	}

	// ④ A wrong flashback is a real failure: it must break the clean streak and clear the
	// graduation reason it was heading for.
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	wall := time.Now().Unix()
	if _, err := db.Exec(`UPDATE quiz_user_state
		SET clean_streak = 4, last_clean_at = ?, graduated_reason = 'streak'
		WHERE profile_id = 'p1' AND qid = 'q1'`, wall-2*86400); err != nil {
		t.Fatalf("seed streak: %v", err)
	}
	// The card has to exist before the answer, and it must not be graduated already.
	if _, err := db.Exec(`INSERT INTO quiz_srs_cards
		(profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at,
		 grade, day_reps, day_recovered, day_ymd, day_failed, last_interval, overdue_days,
		 fuzz_pct, last_r, last_h, algo_ver, stability_before_day)
		VALUES ('p1', 'q1', 2, 10, 5, 3, 0, ?, ?, 4, 0, 0, '', 0, 10, 0, 0, 0, 0, 2, 10)`,
		wall, wall-2*86400); err != nil {
		t.Fatalf("seed card: %v", err)
	}
	resp, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "B", IsFlashback: true, ElapsedMs: 4000,
	})
	if err != nil {
		t.Fatalf("wrong flashback: %v", err)
	}
	if resp.Correct {
		t.Fatalf("④ the seeded wrong choice must be judged wrong: %+v", resp)
	}
	if resp.UserState.CleanStreak != 0 || resp.UserState.LastCleanAt != 0 {
		t.Fatalf("④ a wrong flashback must clear the clean streak: %+v", resp.UserState)
	}
	if resp.UserState.GraduatedReason != "" {
		t.Fatalf("④ a wrong flashback must clear the graduation reason: %+v", resp.UserState)
	}
	if resp.SRS.GraduatedReason != "" {
		t.Fatalf("④ the card's graduation reason must be cleared too: %+v", resp.SRS)
	}
	// A6① must not drag the audit row back to the day the card was last reviewed: the log is
	// stamped with the server clock, which is also what the AdjustSRS replay window reads.
	logs, err := svc.qv2RecentReviewLogs(ctx, "p1", "q1", 5)
	if err != nil || len(logs) != 1 {
		t.Fatalf("logs = %d, err = %v", len(logs), err)
	}
	if logs[0].At < wall-600 {
		t.Fatalf("③ the flashback row must be stamped now, got at=%d (wall=%d)", logs[0].At, wall)
	}
}

// T-29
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
	db, err := svc.writeDB()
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
// T-17
func TestQuizV2FlashbackCapAndCrossDayReset(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	for i := 0; i < qv2MaxSameDayFlashbacks; i++ {
		resp, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "A", IsFlashback: true,
			FlashbackSeq: i + 1})
		if err != nil {
			t.Fatalf("flashback %d: %v", i+1, err)
		}
		if resp.FlashbackRejected {
			t.Fatalf("flashback %d must be accepted: %+v", i+1, resp)
		}
		if resp.SRS.DayReps != i+1 {
			t.Fatalf("flashback %d: day reps = %d", i+1, resp.SRS.DayReps)
		}
	}
	rejected, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "A", IsFlashback: true,
		FlashbackSeq: qv2MaxSameDayFlashbacks + 1})
	if err != nil {
		t.Fatalf("seventh flashback: %v", err)
	}
	if !rejected.FlashbackRejected {
		t.Fatalf("the seventh flashback must be refused: %+v", rejected)
	}
	if rejected.SRS.DayReps != qv2MaxSameDayFlashbacks {
		t.Fatalf("a refused flashback must not consume budget: %d", rejected.SRS.DayReps)
	}

	// Trap 2: a card whose counters belong to an earlier day starts today at zero.
	db, err := svc.writeDB()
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

// T-36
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

// T-36
// TestQuizV2AdjustSRSFlashbackReplay covers the P1.5 half of trap 3: a re-grade inside the same
// ten minutes must be able to replay a *flashback* — the row says it was one — and doing so must
// neither consume a second re-flash of the day's three nor count the rescue twice.
//
// TestQuizV2AdjustSRSFlashbackReplay 覆盖陷阱 3 在 P1.5 的那一半：十分钟内的重判必须能重放一次
// *回闪*——日志行本身就说明了它是——且不得再吃掉当天三次额度中的一次，也不得把补救记两遍。
func TestQuizV2AdjustSRSFlashbackReplay(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	// Answer wrong, then rescue it with a flashback: the card is back on tomorrow's boundary.
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "B", ElapsedMs: 4000}); err != nil {
		t.Fatalf("wrong answer: %v", err)
	}
	fb, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "A", IsFlashback: true, ElapsedMs: 4000,
	})
	if err != nil {
		t.Fatalf("flashback: %v", err)
	}
	if fb.FlashbackRejected || fb.SRS.DayReps != 1 {
		t.Fatalf("the first flashback must be accepted and counted: %+v", fb)
	}

	adjusted, err := svc.AdjustSRS(ctx, "p1", dto.QuizSRSAdjustReq{QID: "q1", Action: "easy"})
	if err != nil {
		t.Fatalf("adjust after a flashback: %v", err)
	}
	if adjusted.DayReps != fb.SRS.DayReps {
		t.Fatalf("a replay must not consume another flashback: %d -> %d", fb.SRS.DayReps, adjusted.DayReps)
	}

	logs, err := svc.qv2RecentReviewLogs(ctx, "p1", "q1", 5)
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	if len(logs) != 3 {
		t.Fatalf("want the answer, the flashback and the replay, got %d rows", len(logs))
	}
	if logs[0].Source != "adjust" || logs[0].Flags&qv2FlagAdjustReplay == 0 {
		t.Fatalf("the newest row must be a marked replay: %+v", logs[0])
	}
	if logs[0].DueBefore != fb.SRS.DueAt {
		t.Fatalf("the replay must start from the flashback's due date: before=%d want %d",
			logs[0].DueBefore, fb.SRS.DueAt)
	}
	if logs[0].AlgoSemver != FSRS5AlgoSemver {
		t.Fatalf("the replay must be stamped with the semver: %q", logs[0].AlgoSemver)
	}
}

// T-26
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
	// P1.5: the row carries the due date on both sides and the algorithm semver, which is what
	// lets AdjustSRS replay from the snapshot and M12 group rows by formula version.
	if l.DueBefore != 0 || l.DueAfter != resp.SRS.DueAt {
		t.Fatalf("the log must carry both due dates: before=%d after=%d card=%d",
			l.DueBefore, l.DueAfter, resp.SRS.DueAt)
	}
	if l.AlgoSemver != FSRS5AlgoSemver {
		t.Fatalf("algo semver = %q, want %q", l.AlgoSemver, FSRS5AlgoSemver)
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
	db, err := svc.writeDB()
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

// T-24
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

	db, err := svc.writeDB()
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

// T-32 / T-33 / T-34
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

// T-09 / T-35
// TestQuizV2FSRS5EffectiveDaysCap pins t_eff = min(t_actual, 2*I_planned): a month away from a
// five-day card is capped at ten days, so the success formula is not paid for the absence. It also
// pins the other half of the same decision: a review that crosses the 02:00 rollover but is less
// than a day later (23:00 → 09:00, t = 0.42) is a cross-day review and must take fsrs5Success /
// fsrs5Lapse, never the same-sitting short-term formula.
//
// TestQuizV2FSRS5EffectiveDaysCap 固定 t_eff = min(t_actual, 2*I_planned)：离开一张五天卡片
// 一个月，按十天封顶，成功公式因此不会为「缺席」付钱。它也固定同一决定的另一半：跨过 02:00
// 刷新点但不足一天（23:00 → 09:00，t = 0.42）的复习属于跨天复习，必须走 fsrs5Success /
// fsrs5Lapse，绝不走当轮短期公式。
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

	// T-35: 23:00 answered, 09:00 next morning. The study day rolled over at 02:00, so this is a
	// cross-day review, but only 0.42 days have passed — which is exactly the case that used to
	// be misread as a same-sitting flashback.
	lateNight := FSRSCard{
		State: FSRSStateReview, Stability: 10, Difficulty: 5, Reps: 2,
		DueAt: nextRefresh, LastReviewAt: now - 36288, LastInterval: 10,
	}
	cross, crossTrace := FSRSScheduleV2Pure("p1", "q1", lateNight, GradeGood, 1, now, nextRefresh,
		0.90, 3, false, false)
	if crossTrace.TActual != 0 || crossTrace.TEff != 0 {
		t.Fatalf("a 0.42-day gap rounds to 0 elapsed days: %+v", crossTrace)
	}
	if math.Abs(crossTrace.Retention-1) > 1e-9 {
		t.Fatalf("retention at t=0 = %v, want 1", crossTrace.Retention)
	}
	if want := fsrs5Success(lateNight.Stability, lateNight.Difficulty, crossTrace.Retention, 1); math.Abs(cross.Stability-want) > 1e-9 {
		t.Fatalf("cross-day success = %v, want the fsrs5Success value %v", cross.Stability, want)
	}
	if math.Abs(cross.Stability-fsrs5ShortTerm(lateNight.Stability, 3)) < 1e-9 {
		t.Fatalf("a cross-day review must not use the short-term formula: %v", cross.Stability)
	}
	if cross.LastInterval != 10 || cross.DueAt != nextRefresh+9*86400 {
		t.Fatalf("a cross-day review keeps its interval: %+v", cross)
	}
	crossWrong, _ := FSRSScheduleV2Pure("p1", "q1", lateNight, GradeAgain, 0, now, nextRefresh,
		0.90, 3, false, false)
	if want := fsrs5Lapse(lateNight.Stability, lateNight.Difficulty, crossTrace.Retention); math.Abs(crossWrong.Stability-want) > 1e-9 {
		t.Fatalf("cross-day lapse = %v, want the fsrs5Lapse value %v", crossWrong.Stability, want)
	}
	if math.Abs(crossWrong.Stability-fsrs5ShortTerm(lateNight.Stability, 1)) < 1e-9 {
		t.Fatalf("a cross-day lapse must not use the short-term formula: %v", crossWrong.Stability)
	}
}

// ── M9: micro-batch scheduling ───────────────────────────────────────────────────────────

// qv2M9Banks is the multi-subject fixture the M9 scheduler is measured on: three subjects that
// still hold 20/10/10 unlearned questions (a 2:1:1 split), one shared-stem group straddling the
// fifth question of S1 so a batch boundary lands inside it, and one inside S2 so a quota boundary
// can land inside it.
//
// qv2M9Banks 是度量 M9 调度器的多学科夹具：三个学科分别还剩 20/10/10 道未学题（2:1:1 的比例），
// 一个共用题干题组跨在 S1 的第五、六题上使批边界落在它中间，另一个在 S2 内部使配额边界能落在它中间。
func qv2M9Banks() []qv2TestBank {
	questions := make([]qv2TestQuestion, 0, 40)
	for i := 1; i <= 20; i++ {
		q := qv2ChoiceQuestion(fmt.Sprintf("a%02d", i), "S1", "学科一", "C1", "章一", i)
		if i == 5 || i == 6 {
			q.GroupKey, q.GroupSeq = "g-atomic", i-4
		}
		questions = append(questions, q)
	}
	for i := 1; i <= 10; i++ {
		q := qv2ChoiceQuestion(fmt.Sprintf("b%02d", i), "S2", "学科二", "C2", "章二", i)
		if i == 3 || i == 4 {
			q.GroupKey, q.GroupSeq = "g-case", i-2
		}
		questions = append(questions, q)
	}
	for i := 1; i <= 10; i++ {
		questions = append(questions, qv2ChoiceQuestion(fmt.Sprintf("c%02d", i), "S3", "学科三", "C3", "章三", i))
	}
	return []qv2TestBank{{
		Key: "m9", Name: "M9 夹具",
		Nodes: []qv2TestNode{
			{NodeID: "m9:s:S1", Level: 1, Title: "学科一", SortOrder: 1, QuestionCount: 20, Identity: "S1"},
			{NodeID: "m9:c:C1", ParentID: "m9:s:S1", Level: 2, Title: "章一", SortOrder: 1, QuestionCount: 20, Identity: "C1"},
			{NodeID: "m9:s:S2", Level: 1, Title: "学科二", SortOrder: 2, QuestionCount: 10, Identity: "S2"},
			{NodeID: "m9:c:C2", ParentID: "m9:s:S2", Level: 2, Title: "章二", SortOrder: 1, QuestionCount: 10, Identity: "C2"},
			{NodeID: "m9:s:S3", Level: 1, Title: "学科三", SortOrder: 3, QuestionCount: 10, Identity: "S3"},
			{NodeID: "m9:c:C3", ParentID: "m9:s:S3", Level: 2, Title: "章三", SortOrder: 1, QuestionCount: 10, Identity: "C3"},
		},
		Questions: questions,
	}}
}

// qv2M9Service builds a service over the M9 fixture bank.
//
// qv2M9Service 在 M9 夹具题库上构建一个服务。
func qv2M9Service(t *testing.T) *QuizV2Service {
	t.Helper()
	dir := t.TempDir()
	bankPath := filepath.Join(dir, "quiz-bank.sqlite3")
	qv2BuildBankFile(t, bankPath, qv2M9Banks())
	svc := NewQuizV2Service(&config.BlogConfig{
		QuizBankPath:   bankPath,
		QuizUserDBPath: filepath.Join(dir, "quiz-user.sqlite3"),
	}, "test-sign-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

// qv2QueueSubjectBlocks counts how many separate micro-blocks each subject occupies in a queue.
// A subject that is drained in one go occupies one block; a subject the scheduler comes back to
// occupies several.
//
// qv2QueueSubjectBlocks 统计每个学科在队列中占据多少个独立微块。一次被取尽的学科占一个块；
// 调度器又回到的学科占多个块。
func qv2QueueSubjectBlocks(questions []dto.QuizQuestionDTO) map[string]int {
	out := make(map[string]int, 4)
	prev := ""
	for _, q := range questions {
		if q.SubjectID != prev {
			out[q.SubjectID]++
			prev = q.SubjectID
		}
	}
	return out
}

// qv2QueuePositions maps each qid to its position in the queue.
//
// qv2QueuePositions 把每个 qid 映射到它在队列中的位置。
func qv2QueuePositions(questions []dto.QuizQuestionDTO) map[string]int {
	out := make(map[string]int, len(questions))
	for i, q := range questions {
		out[q.QID] = i
	}
	return out
}

// T-39
func TestQuizV2M9MicroBatchSWRRAndGroupOverflow(t *testing.T) {
	svc := qv2M9Service(t)
	ctx := context.Background()

	// ① balanced 微块 SWRR：2:1:1 的剩余量下每个微块只含一个学科，三科都被调度（没有
	// max_daily_subjects），总量严格按比例，权重最大的学科先出。
	//
	// ① balanced micro-batch SWRR: at a 2:1:1 split every micro-block holds one subject, all three
	// subjects are scheduled (no max_daily_subjects), the totals follow the ratio exactly, and the
	// heaviest subject leads.
	swrr, err := svc.UpsertPlan(ctx, "swrr", dto.QuizPlanUpsertReq{
		Name:         "均衡计划",
		Scope:        dto.QuizPlanScope{Banks: []string{"m9"}},
		DailyNew:     40,
		DailyReview:  0,
		BatchSize:    5,
		ScheduleMode: qv2ScheduleModeBalanced,
	})
	if err != nil {
		t.Fatalf("upsert balanced plan: %v", err)
	}
	if swrr.ScheduleMode != qv2ScheduleModeBalanced || swrr.BatchSize != 5 {
		t.Fatalf("balanced plan settings = %+v, want balanced/5", swrr)
	}
	if swrr.TodayRemNew != 40 {
		t.Fatalf("todayRemNew = %d, want 40", swrr.TodayRemNew)
	}
	queue, err := svc.GetPlanQueueByKind(ctx, "swrr", swrr.PlanID, qv2QueueKindNew)
	if err != nil {
		t.Fatalf("balanced queue: %v", err)
	}
	if queue.NewCount != 40 || len(queue.Questions) != 40 {
		t.Fatalf("balanced queue = %d questions, %d new, want 40/40", len(queue.Questions), queue.NewCount)
	}
	if queue.SoftOverflow {
		t.Fatal("a queue that lands exactly on the quota must not report a soft overflow")
	}
	perSubject := map[string]int{}
	for _, q := range queue.Questions {
		perSubject[q.SubjectID]++
	}
	if perSubject["S1"] != 20 || perSubject["S2"] != 10 || perSubject["S3"] != 10 {
		t.Fatalf("per-subject new questions = %v, want S1:20 S2:10 S3:10", perSubject)
	}
	blocks := qv2QueueSubjectBlocks(queue.Questions)
	for _, subject := range []string{"S1", "S2", "S3"} {
		if blocks[subject] < 2 {
			t.Fatalf("subject %s occupies %d block(s), want the scheduler to return to it", subject, blocks[subject])
		}
	}
	if queue.Questions[0].SubjectID != "S1" {
		t.Fatalf("queue starts with %s, want the heaviest subject S1", queue.Questions[0].SubjectID)
	}
	// The first block is 6 rather than 5: a05 closes the g-atomic group, so a06 is pulled in even
	// though the batch boundary fell between them (A3).
	//
	// 第一个块是 6 而不是 5：a05 收尾 g-atomic 题组，因此即使批边界落在它们之间也要把 a06 一并收入（A3）。
	firstBlock := 0
	for _, q := range queue.Questions {
		if q.SubjectID != queue.Questions[0].SubjectID {
			break
		}
		firstBlock++
	}
	if firstBlock != 6 {
		t.Fatalf("first micro-block = %d questions, want 6 (batch 5 plus the completed group)", firstBlock)
	}
	positions := qv2QueuePositions(queue.Questions)
	if d := positions["a06"] - positions["a05"]; d != 1 {
		t.Fatalf("g-atomic members are %d apart, want adjacent", d)
	}

	// ② 配额边界上的题组软溢出：dailyNew=5 而第 5 题属于 g-atomic，整组顺延后 6 道，SoftOverflow。
	//
	// ② A shared-stem group crossing the quota: dailyNew=5 but the fifth question belongs to
	// g-atomic, so the whole group is taken (6 questions) and SoftOverflow is reported.
	overflow, err := svc.UpsertPlan(ctx, "overflow", dto.QuizPlanUpsertReq{
		Name:      "软溢出计划",
		Scope:     dto.QuizPlanScope{Subjects: []string{"m9:s:S1"}},
		DailyNew:  5,
		BatchSize: 5,
	})
	if err != nil {
		t.Fatalf("upsert overflow plan: %v", err)
	}
	overflowQueue, err := svc.GetPlanQueueByKind(ctx, "overflow", overflow.PlanID, qv2QueueKindNew)
	if err != nil {
		t.Fatalf("overflow queue: %v", err)
	}
	if !overflowQueue.SoftOverflow {
		t.Fatal("a group that pushes the pile past the quota must report softOverflow")
	}
	if overflowQueue.NewCount != 6 || len(overflowQueue.Questions) != 6 {
		t.Fatalf("overflow queue = %d questions, %d new, want 6/6", len(overflowQueue.Questions), overflowQueue.NewCount)
	}
	overflowPos := qv2QueuePositions(overflowQueue.Questions)
	if _, ok := overflowPos["a05"]; !ok {
		t.Fatal("overflow queue dropped a05, the question that opened the group")
	}
	if _, ok := overflowPos["a06"]; !ok {
		t.Fatal("overflow queue dropped a06, the rest of the group")
	}
	if d := overflowPos["a06"] - overflowPos["a05"]; d != 1 {
		t.Fatalf("g-atomic members are %d apart in the overflow queue, want adjacent", d)
	}

	// A quota that lands exactly on the group's last member is not an overflow: dailyNew=6 takes
	// a01..a06 and stops.
	//
	// 配额正好落在题组最后一名成员上不算溢出：dailyNew=6 取 a01..a06 后停止。
	exact, err := svc.UpsertPlan(ctx, "exact", dto.QuizPlanUpsertReq{
		Name:      "恰好计划",
		Scope:     dto.QuizPlanScope{Subjects: []string{"m9:s:S1"}},
		DailyNew:  6,
		BatchSize: 5,
	})
	if err != nil {
		t.Fatalf("upsert exact plan: %v", err)
	}
	exactQueue, err := svc.GetPlanQueueByKind(ctx, "exact", exact.PlanID, qv2QueueKindNew)
	if err != nil {
		t.Fatalf("exact queue: %v", err)
	}
	if exactQueue.SoftOverflow || exactQueue.NewCount != 6 {
		t.Fatalf("exact queue = %d new, softOverflow %v, want 6/false",
			exactQueue.NewCount, exactQueue.SoftOverflow)
	}

	// ③ custom：按 subjectOrder 依次推进，并在只勾选一个学科时严格只发该学科。
	//
	// ③ custom: the reader's own order is followed one micro-batch at a time, and a single ticked
	// subject is the only thing handed out.
	custom, err := svc.UpsertPlan(ctx, "custom", dto.QuizPlanUpsertReq{
		Name:         "自定义顺序",
		Scope:        dto.QuizPlanScope{Banks: []string{"m9"}},
		DailyNew:     14,
		BatchSize:    5,
		ScheduleMode: qv2ScheduleModeCustom,
		SubjectOrder: []string{"m9|S3", "S1"},
	})
	if err != nil {
		t.Fatalf("upsert custom plan: %v", err)
	}
	if custom.ScheduleMode != qv2ScheduleModeCustom || len(custom.SubjectOrder) != 2 ||
		custom.SubjectOrder[0] != "m9|S3" || custom.SubjectOrder[1] != "S1" {
		t.Fatalf("custom plan settings = %+v, want custom with the stored order", custom)
	}
	customQueue, err := svc.GetPlanQueueByKind(ctx, "custom", custom.PlanID, qv2QueueKindNew)
	if err != nil {
		t.Fatalf("custom queue: %v", err)
	}
	if customQueue.NewCount != 14 || len(customQueue.Questions) != 14 {
		t.Fatalf("custom queue = %d questions, want 14", len(customQueue.Questions))
	}
	for i, q := range customQueue.Questions {
		want := "S3"
		if i >= 10 {
			want = "S1"
		}
		if q.SubjectID != want {
			t.Fatalf("custom queue position %d is %s, want %s (order m9|S3 then S1)",
				i, q.SubjectID, want)
		}
	}
	subset, err := svc.UpsertPlan(ctx, "subset", dto.QuizPlanUpsertReq{
		Name:         "只激活一科",
		Scope:        dto.QuizPlanScope{Banks: []string{"m9"}},
		DailyNew:     20,
		BatchSize:    5,
		ScheduleMode: qv2ScheduleModeCustom,
		SubjectOrder: []string{"S2"},
	})
	if err != nil {
		t.Fatalf("upsert subset plan: %v", err)
	}
	subsetQueue, err := svc.GetPlanQueueByKind(ctx, "subset", subset.PlanID, qv2QueueKindNew)
	if err != nil {
		t.Fatalf("subset queue: %v", err)
	}
	if subsetQueue.NewCount != 10 {
		t.Fatalf("subset queue = %d new, want the 10 questions of the only active subject", subsetQueue.NewCount)
	}
	for _, q := range subsetQueue.Questions {
		if q.SubjectID != "S2" {
			t.Fatalf("subset queue handed out %s from %s, want only S2", q.QID, q.SubjectID)
		}
	}

	// ④ 复习队列聚合：grouped 把一个学科整块发出，full_mix 只保持题组相邻而跨科完全打散。
	//
	// ④ Review aggregation: grouped hands out one subject per micro-block, full_mix keeps only the
	// shared-stem group adjacent and lets the subjects interleave.
	const reviewer = "reviewer"
	for _, qid := range []string{"a01", "a02", "a03", "b01", "b02", "b03", "b04"} {
		if _, err := svc.SubmitAnswer(ctx, reviewer, dto.QuizAnswerReq{QID: qid, Choice: "A"}); err != nil {
			t.Fatalf("answer %s: %v", qid, err)
		}
	}
	// Every card is given the same stability and review date, so the Low-First order is decided by
	// due_at alone and the two plans differ only in how they aggregate.
	//
	// 每张卡片给同样的 stability 与复习时间，使 Low-First 顺序只由 due_at 决定，两个计划的差别就只在
	// 于它们如何聚合。
	userDB, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	dueOrder := []string{"a01", "b01", "a02", "b02", "a03", "b03", "b04"}
	now := time.Now().Unix()
	for i, qid := range dueOrder {
		if _, err := userDB.Exec(
			`UPDATE quiz_srs_cards SET stability = 10, difficulty = 5, last_review_at = ?,
			        due_at = ?
			  WHERE profile_id = ? AND qid = ?`,
			now-5*86400, now-600+int64(i), reviewer, qid); err != nil {
			t.Fatalf("shape card %s: %v", qid, err)
		}
	}
	reviewScope := dto.QuizPlanScope{Subjects: []string{"m9:s:S1", "m9:s:S2"}}
	grouped, err := svc.UpsertPlan(ctx, reviewer, dto.QuizPlanUpsertReq{
		Name: "分组复习", Scope: reviewScope, DailyNew: 0, DailyReview: 100,
		BatchSize: 3, ReviewInterleave: qv2ReviewGrouped,
	})
	if err != nil {
		t.Fatalf("upsert grouped plan: %v", err)
	}
	mixed, err := svc.UpsertPlan(ctx, reviewer, dto.QuizPlanUpsertReq{
		Name: "全混复习", Scope: reviewScope, DailyNew: 0, DailyReview: 100,
		BatchSize: 3, ReviewInterleave: qv2ReviewFullMix,
	})
	if err != nil {
		t.Fatalf("upsert full_mix plan: %v", err)
	}
	if grouped.ReviewInterleave != qv2ReviewGrouped || mixed.ReviewInterleave != qv2ReviewFullMix {
		t.Fatalf("review interleave settings = %q / %q", grouped.ReviewInterleave, mixed.ReviewInterleave)
	}
	groupedQueue, err := svc.GetPlanQueueByKind(ctx, reviewer, grouped.PlanID, qv2QueueKindReview)
	if err != nil {
		t.Fatalf("grouped review queue: %v", err)
	}
	mixedQueue, err := svc.GetPlanQueueByKind(ctx, reviewer, mixed.PlanID, qv2QueueKindReview)
	if err != nil {
		t.Fatalf("full_mix review queue: %v", err)
	}
	if groupedQueue.ReviewCount != 7 || mixedQueue.ReviewCount != 7 {
		t.Fatalf("review counts = %d / %d, want 7 / 7", groupedQueue.ReviewCount, mixedQueue.ReviewCount)
	}
	if len(groupedQueue.Questions) != 7 || len(mixedQueue.Questions) != 7 {
		t.Fatalf("review queues = %d / %d questions, want 7 / 7",
			len(groupedQueue.Questions), len(mixedQueue.Questions))
	}
	// Both shapes hand out the same pile: only the order differs.
	//
	// 两种形态发出的是同一堆题：只有顺序不同。
	groupedSet := map[string]struct{}{}
	for _, q := range groupedQueue.Questions {
		groupedSet[q.QID] = struct{}{}
	}
	for _, q := range mixedQueue.Questions {
		if _, ok := groupedSet[q.QID]; !ok {
			t.Fatalf("full_mix handed out %s, which grouped did not", q.QID)
		}
	}
	// grouped: the first micro-block is one subject.
	//
	// grouped：第一个微块是一个学科。
	firstSubject := groupedQueue.Questions[0].SubjectID
	for i := 0; i < 3; i++ {
		if groupedQueue.Questions[i].SubjectID != firstSubject {
			t.Fatalf("grouped review position %d is %s, want the whole first block to be %s",
				i, groupedQueue.Questions[i].SubjectID, firstSubject)
		}
	}
	// full_mix: the same three positions span both subjects.
	//
	// full_mix：同样这三个位置跨了两个学科。
	mixedSubjects := map[string]struct{}{}
	for i := 0; i < 3; i++ {
		mixedSubjects[mixedQueue.Questions[i].SubjectID] = struct{}{}
	}
	if len(mixedSubjects) < 2 {
		t.Fatalf("full_mix first block covers %d subject(s), want the subjects interleaved", len(mixedSubjects))
	}
	// Both keep the shared-stem group adjacent.
	//
	// 两者都保持共用题干题组相邻。
	for name, q := range map[string][]dto.QuizQuestionDTO{
		"grouped": groupedQueue.Questions, "full_mix": mixedQueue.Questions,
	} {
		pos := qv2QueuePositions(q)
		if d := pos["b04"] - pos["b03"]; d != 1 && d != -1 {
			t.Fatalf("%s: g-case members are %d apart, want adjacent", name, d)
		}
	}

	// ⑤ quiz_plans 的 6 列：写进去的每个设置都读得回来，旧客户端不传时读到默认值，越界值被收敛。
	//
	// ⑤ The six quiz_plans columns: every stored setting reads back, an older client reads the
	// defaults, and out-of-range values are folded into the supported range.
	const keeper = "keeper"
	stored, err := svc.UpsertPlan(ctx, keeper, dto.QuizPlanUpsertReq{
		Name:             "持久化计划",
		Scope:            dto.QuizPlanScope{Banks: []string{"m9"}},
		DailyNew:         8,
		DailyReview:      9,
		ScheduleMode:     qv2ScheduleModeCustom,
		BatchSize:        7,
		ReviewInterleave: qv2ReviewFullMix,
		SubjectOrder:     []string{"m9|S2"},
		DeadlineAt:       qv2TestInt64(1800000000),
		PrevQuota:        &dto.QuizPlanQuotaSnapshotDTO{DailyNew: 20, DailyReview: 60, SavedAt: 1790000000},
	})
	if err != nil {
		t.Fatalf("upsert stored plan: %v", err)
	}
	var (
		mode, interleave, orderJSON, quotaJSON string
		batchSize                              int
		deadlineAt                             int64
	)
	if err := userDB.QueryRow(
		`SELECT schedule_mode, batch_size, review_interleave, subject_order_json, deadline_at,
		        prev_quota_json
		   FROM quiz_plans WHERE plan_id = ?`, stored.PlanID).
		Scan(&mode, &batchSize, &interleave, &orderJSON, &deadlineAt, &quotaJSON); err != nil {
		t.Fatalf("read the six plan columns: %v", err)
	}
	if mode != qv2ScheduleModeCustom || batchSize != 7 || interleave != qv2ReviewFullMix ||
		orderJSON != `["m9|S2"]` || deadlineAt != 1800000000 ||
		quotaJSON != `{"dailyNew":20,"dailyReview":60,"savedAt":1790000000}` {
		t.Fatalf("stored columns = %q/%d/%q/%s/%d/%s", mode, batchSize, interleave, orderJSON,
			deadlineAt, quotaJSON)
	}
	reloaded, err := svc.ListPlans(ctx, keeper)
	if err != nil {
		t.Fatalf("list plans: %v", err)
	}
	if len(reloaded) != 1 {
		t.Fatalf("plans = %d, want 1", len(reloaded))
	}
	got := reloaded[0]
	if got.ScheduleMode != qv2ScheduleModeCustom || got.BatchSize != 7 ||
		got.ReviewInterleave != qv2ReviewFullMix || len(got.SubjectOrder) != 1 ||
		got.SubjectOrder[0] != "m9|S2" || got.DeadlineAt != 1800000000 {
		t.Fatalf("reloaded plan = %+v, want every stored setting back", got)
	}
	if got.PrevQuota == nil || got.PrevQuota.DailyNew != 20 || got.PrevQuota.DailyReview != 60 ||
		got.PrevQuota.SavedAt != 1790000000 {
		t.Fatalf("reloaded prevQuota = %+v, want the saved snapshot", got.PrevQuota)
	}

	defaults, err := svc.UpsertPlan(ctx, keeper, dto.QuizPlanUpsertReq{
		Name: "默认计划", Scope: dto.QuizPlanScope{Banks: []string{"m9"}}, DailyNew: 8, DailyReview: 9,
	})
	if err != nil {
		t.Fatalf("upsert default plan: %v", err)
	}
	if defaults.ScheduleMode != qv2ScheduleModeBalanced || defaults.BatchSize != qv2PlanDefaultBatchSize ||
		defaults.ReviewInterleave != qv2ReviewGrouped || defaults.SubjectOrder == nil ||
		len(defaults.SubjectOrder) != 0 || defaults.DeadlineAt != 0 || defaults.PrevQuota != nil {
		t.Fatalf("defaults = %+v, want balanced/10/grouped/[]/0/nil", defaults)
	}

	clamped, err := svc.UpsertPlan(ctx, keeper, dto.QuizPlanUpsertReq{
		Name: "越界计划", Scope: dto.QuizPlanScope{Banks: []string{"m9"}}, DailyNew: 8, DailyReview: 9,
		ScheduleMode: "whatever", BatchSize: 1000, ReviewInterleave: "whatever", DeadlineAt: qv2TestInt64(-5),
	})
	if err != nil {
		t.Fatalf("upsert clamped plan: %v", err)
	}
	if clamped.ScheduleMode != qv2ScheduleModeBalanced || clamped.BatchSize != 100 ||
		clamped.ReviewInterleave != qv2ReviewGrouped || clamped.DeadlineAt != 0 {
		t.Fatalf("clamped = %+v, want balanced/100/grouped/0", clamped)
	}
	tooSmall, err := svc.UpsertPlan(ctx, keeper, dto.QuizPlanUpsertReq{
		Name: "过小计划", Scope: dto.QuizPlanScope{Banks: []string{"m9"}}, DailyNew: 8, DailyReview: 9,
		BatchSize: 2,
	})
	if err != nil {
		t.Fatalf("upsert too-small plan: %v", err)
	}
	if tooSmall.BatchSize != 5 {
		t.Fatalf("batchSize = %d, want the 5 floor", tooSmall.BatchSize)
	}
}

// TestQuizV2M9CustomSubjectOrderNodeIDs 验证 M9 custom 模式在 SubjectOrder 传入真库目录节点 id
// （单科节点、三层分组节点）、"bank|subject" 与裸学科 id，以及仅勾选部分章节（不全科目）时的队列顺序与范围。
func TestQuizV2M9CustomSubjectOrderNodeIDs(t *testing.T) {
	dir := t.TempDir()
	bankPath := filepath.Join(dir, "quiz-bank.sqlite3")
	qv2BuildBankFile(t, bankPath, []qv2TestBank{
		{
			Key: "kaoyan", Name: "考研西综",
			Nodes: []qv2TestNode{
				{NodeID: "kaoyan:s:66", Level: 1, Title: "病理学", SortOrder: 1, QuestionCount: 4, Identity: "66"},
				{NodeID: "kaoyan:c:66001", ParentID: "kaoyan:s:66", Level: 2, Title: "第一章", SortOrder: 1, QuestionCount: 2, Identity: "66001"},
				{NodeID: "kaoyan:c:66002", ParentID: "kaoyan:s:66", Level: 2, Title: "第二章", SortOrder: 2, QuestionCount: 2, Identity: "66002"},
				{NodeID: "kaoyan:s:63", Level: 1, Title: "生理学", SortOrder: 2, QuestionCount: 2, Identity: "63"},
				{NodeID: "kaoyan:c:63001", ParentID: "kaoyan:s:63", Level: 2, Title: "绪论", SortOrder: 1, QuestionCount: 2, Identity: "63001"},
			},
			Questions: []qv2TestQuestion{
				qv2ChoiceQuestion("k66-1", "66", "病理学", "66001", "第一章", 1),
				qv2ChoiceQuestion("k66-2", "66", "病理学", "66001", "第一章", 2),
				qv2ChoiceQuestion("k66-3", "66", "病理学", "66002", "第二章", 3),
				qv2ChoiceQuestion("k66-4", "66", "病理学", "66002", "第二章", 4),
				qv2ChoiceQuestion("k63-1", "63", "生理学", "63001", "绪论", 1),
				qv2ChoiceQuestion("k63-2", "63", "生理学", "63001", "绪论", 2),
			},
		},
		{
			Key: "final", Name: "期末真题",
			Nodes: []qv2TestNode{
				{NodeID: "final:g:y1", Level: 1, Title: "大一学年", SortOrder: 1, QuestionCount: 4, Identity: "y1"},
				{NodeID: "final:s:y1-cec62705", ParentID: "final:g:y1", Level: 2, Title: "组胚", SortOrder: 1, QuestionCount: 2, Identity: "y1-cec62705"},
				{NodeID: "final:c:y1-cec62705-01", ParentID: "final:s:y1-cec62705", Level: 3, Title: "上皮组织", SortOrder: 1, QuestionCount: 2, Identity: "y1-cec62705-01"},
				{NodeID: "final:s:y1-002", ParentID: "final:g:y1", Level: 2, Title: "解剖", SortOrder: 2, QuestionCount: 2, Identity: "y1-002"},
				{NodeID: "final:c:y1-002-01", ParentID: "final:s:y1-002", Level: 3, Title: "骨学", SortOrder: 1, QuestionCount: 2, Identity: "y1-002-01"},
			},
			Questions: []qv2TestQuestion{
				qv2ChoiceQuestion("f1-1", "y1-cec62705", "组胚", "y1-cec62705-01", "上皮组织", 1),
				qv2ChoiceQuestion("f1-2", "y1-cec62705", "组胚", "y1-cec62705-01", "上皮组织", 2),
				qv2ChoiceQuestion("f2-1", "y1-002", "解剖", "y1-002-01", "骨学", 1),
				qv2ChoiceQuestion("f2-2", "y1-002", "解剖", "y1-002-01", "骨学", 2),
			},
		},
		{
			Key: "school", Name: "校内库",
			Nodes: []qv2TestNode{
				{NodeID: "school:s:15", Level: 1, Title: "口腔解剖", SortOrder: 1, QuestionCount: 2, Identity: "15"},
				{NodeID: "school:c:15001", ParentID: "school:s:15", Level: 2, Title: "牙体", SortOrder: 1, QuestionCount: 2, Identity: "15001"},
				{NodeID: "school:s:66", Level: 1, Title: "撞号病理", SortOrder: 2, QuestionCount: 2, Identity: "66"},
				{NodeID: "school:c:66001", ParentID: "school:s:66", Level: 2, Title: "同号章", SortOrder: 1, QuestionCount: 2, Identity: "66001"},
			},
			Questions: []qv2TestQuestion{
				qv2ChoiceQuestion("s15-1", "15", "口腔解剖", "15001", "牙体", 1),
				qv2ChoiceQuestion("s15-2", "15", "口腔解剖", "15001", "牙体", 2),
				qv2ChoiceQuestion("s66-1", "66", "撞号病理", "66001", "同号章", 1),
				qv2ChoiceQuestion("s66-2", "66", "撞号病理", "66001", "同号章", 2),
			},
		},
	})
	svc := NewQuizV2Service(&config.BlogConfig{
		QuizBankPath:   bankPath,
		QuizUserDBPath: filepath.Join(dir, "quiz-user.sqlite3"),
	}, "test-sign-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	ctx := context.Background()

	// ① 混合真库节点 id（组节点 final:g:y1、单科节点 kaoyan:s:66）、bank|subject（school|15）与裸 id（63），
	// 且不误入未指定的 school:s:66。
	mixedPlan, err := svc.UpsertPlan(ctx, "p-mixed", dto.QuizPlanUpsertReq{
		Name:         "混合节点顺序",
		Scope:        dto.QuizPlanScope{Banks: []string{"kaoyan", "final", "school"}},
		DailyNew:     20,
		BatchSize:    5,
		ScheduleMode: qv2ScheduleModeCustom,
		SubjectOrder: []string{"final:g:y1", "kaoyan:s:66", "school|15", "63"},
	})
	if err != nil {
		t.Fatalf("upsert mixedPlan: %v", err)
	}
	mixedQ, err := svc.GetPlanQueueByKind(ctx, "p-mixed", mixedPlan.PlanID, qv2QueueKindNew)
	if err != nil {
		t.Fatalf("mixed queue: %v", err)
	}
	wantMixedQIDs := []string{
		"f1-1", "f1-2", "f2-1", "f2-2",
		"k66-1", "k66-2", "k66-3", "k66-4",
		"s15-1", "s15-2",
		"k63-1", "k63-2",
	}
	if len(mixedQ.Questions) != len(wantMixedQIDs) {
		t.Fatalf("mixed queue len = %d, want %d", len(mixedQ.Questions), len(wantMixedQIDs))
	}
	for i, wantID := range wantMixedQIDs {
		if mixedQ.Questions[i].QID != wantID {
			t.Fatalf("mixed queue[%d] = %s, want %s", i, mixedQ.Questions[i].QID, wantID)
		}
	}

	// ② 仅勾选学科下部分章节（不全科目：scope.Chapters 非空、scope.Subjects 为空），
	// SubjectOrder 仍传学科节点 kaoyan:s:66 与组节点 final:g:y1，应精确只发勾选章节并保序。
	partialPlan, err := svc.UpsertPlan(ctx, "p-partial", dto.QuizPlanUpsertReq{
		Name:         "部分章节计划",
		Scope:        dto.QuizPlanScope{Chapters: []string{"kaoyan:c:66001", "final:c:y1-002-01"}},
		DailyNew:     20,
		BatchSize:    5,
		ScheduleMode: qv2ScheduleModeCustom,
		SubjectOrder: []string{"kaoyan:s:66", "final:g:y1"},
	})
	if err != nil {
		t.Fatalf("upsert partialPlan: %v", err)
	}
	partialQ, err := svc.GetPlanQueueByKind(ctx, "p-partial", partialPlan.PlanID, qv2QueueKindNew)
	if err != nil {
		t.Fatalf("partial queue: %v", err)
	}
	wantPartialQIDs := []string{"k66-1", "k66-2", "f2-1", "f2-2"}
	if len(partialQ.Questions) != len(wantPartialQIDs) {
		t.Fatalf("partial queue len = %d, want %d", len(partialQ.Questions), len(wantPartialQIDs))
	}
	for i, wantID := range wantPartialQIDs {
		if partialQ.Questions[i].QID != wantID {
			t.Fatalf("partial queue[%d] = %s, want %s", i, partialQ.Questions[i].QID, wantID)
		}
	}

	// ③ 覆盖分支 a("bank|bank:s:id") 与分支 c(节点未命中时按库前缀+qv2ScopeID 及裸值兜底)。
	_, idx, err := svc.bankAndIndex()
	if err != nil {
		t.Fatalf("bankAndIndex: %v", err)
	}
	// 复制索引并删去 school:s:66 节点，模拟目录未命中该节点但章节仍在 scope 中的回退场景。
	trimmedIdx := &qv2NodeIndex{
		nodes:    make(map[string]*qv2NodeInfo, len(idx.nodes)),
		byIdent:  idx.byIdent,
		chapters: idx.chapters,
	}
	for k, v := range idx.nodes {
		if k != "school:s:66" {
			trimmedIdx.nodes[k] = v
		}
	}
	order, _ := qv2FreshSubjectOrder(trimmedIdx, dto.QuizPlanDTO{
		Scope:        dto.QuizPlanScope{Banks: []string{"kaoyan", "school"}},
		ScheduleMode: qv2ScheduleModeCustom,
		SubjectOrder: []string{"school:s:66", "kaoyan|kaoyan:s:66", "63"},
	}, &qv2ScopeUsage{CardsBySubject: map[qv2SubjectKey]int{}}, nil)
	wantOrder := []qv2SubjectKey{
		{Bank: "school", Subject: "66"},
		{Bank: "kaoyan", Subject: "66"},
		{Bank: "kaoyan", Subject: "63"},
	}
	if len(order) != len(wantOrder) {
		t.Fatalf("fallback order len = %d (%v), want %d (%v)", len(order), order, len(wantOrder), wantOrder)
	}
	for i, wantKey := range wantOrder {
		if order[i] != wantKey {
			t.Fatalf("fallback order[%d] = %v, want %v", i, order[i], wantKey)
		}
	}
}

// ── M10 / M11 fixtures ────────────────────────────────────────────────────────────────────
//
// The three seeds below write the rows the new statistics read. They go through the service's own
// database handle so the schema under test is the schema production uses.
//
// 下面三个种子函数写入新统计所读取的行。它们走服务自己的数据库句柄，因此被测的表结构就是线上用的
// 那一份。

// qv2SeedDailyStats writes one quiz_profile_daily_stats row.
//
// qv2SeedDailyStats 写入一条 quiz_profile_daily_stats 行。
func qv2SeedDailyStats(t *testing.T, svc *QuizV2Service, profileID, dayYmd string, attempts, correct int, validMs int64) {
	t.Helper()
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO quiz_profile_daily_stats
		(profile_id, day_ymd, attempts, correct_count, valid_elapsed_ms)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(profile_id, day_ymd) DO UPDATE SET
		  attempts = excluded.attempts,
		  correct_count = excluded.correct_count,
		  valid_elapsed_ms = excluded.valid_elapsed_ms`,
		profileID, dayYmd, attempts, correct, validMs); err != nil {
		t.Fatalf("seed daily stats %s: %v", dayYmd, err)
	}
}

// qv2SeedLogRow is one hand-built review-log row: only the columns the M10/M11 statistics read.
//
// qv2SeedLogRow 是一行手工构造的复习日志：只填 M10/M11 统计读取的那些列。
type qv2SeedLogRow struct {
	QID             string
	At              int64
	Grade           int
	StateBefore     int
	StabilityBefore float64
	ElapsedMs       int64
	Flags           int
	UserChoice      string
	AttemptID       string
	IsFlashback     bool
	AlgoSemver      string
}

// qv2SeedReviewLog writes one review-log row with a unique id.
//
// qv2SeedReviewLog 写入一条带唯一 id 的复习日志。
func qv2SeedReviewLog(t *testing.T, svc *QuizV2Service, profileID string, row qv2SeedLogRow) {
	t.Helper()
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	semver := row.AlgoSemver
	if semver == "" {
		semver = FSRS5AlgoSemver
	}
	attemptID := row.AttemptID
	if attemptID == "" {
		attemptID = uuidNewForTest()
	}
	if _, err := db.Exec(`INSERT INTO quiz_review_log
		(id, profile_id, qid, at, source, grade, is_flashback, state_before, stability_before,
		 elapsed_ms, flags, user_choice, attempt_id, algo_ver, algo_semver)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 2, ?)`,
		uuidNewForTest(), profileID, row.QID, row.At, "answer", row.Grade,
		qv2BoolToInt(row.IsFlashback), row.StateBefore, row.StabilityBefore,
		row.ElapsedMs, row.Flags, row.UserChoice, attemptID, semver); err != nil {
		t.Fatalf("seed review log: %v", err)
	}
}

// qv2SeedPlanDailyLog writes one plan daily-log row.
//
// qv2SeedPlanDailyLog 写入一条计划日志行。
func qv2SeedPlanDailyLog(t *testing.T, svc *QuizV2Service, profileID, planID, dayYmd string, newDone, reviewDone int) {
	t.Helper()
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO quiz_plan_daily_logs
		(profile_id, plan_id, day_ymd, new_done, review_done, correct_done, wrong_done)
		VALUES (?, ?, ?, ?, ?, 0, 0)
		ON CONFLICT(profile_id, plan_id, day_ymd) DO UPDATE SET
		  new_done = excluded.new_done, review_done = excluded.review_done`,
		profileID, planID, dayYmd, newDone, reviewDone); err != nil {
		t.Fatalf("seed plan daily log %s: %v", dayYmd, err)
	}
}

// uuidNewForTest is a cheap unique id for seeded rows. The service's own ids come from the uuid
// package; a counter is enough here and keeps the seed independent of it.
//
// uuidNewForTest 为种子行生成廉价的唯一 id。服务自己的 id 来自 uuid 包；这里一个计数器就够，
// 也让种子与它解耦。
var qv2SeedSeq int64

func uuidNewForTest() string {
	qv2SeedSeq++
	return fmt.Sprintf("seed-%d-%d", time.Now().UnixNano(), qv2SeedSeq)
}

// qv2SeedActiveDays writes n consecutive active study days, all with the same accuracy.
//
// qv2SeedActiveDays 写入 n 个连续活跃学习日，正确率相同。
func qv2SeedActiveDays(t *testing.T, svc *QuizV2Service, profileID string, n, attempts, correct int, validMs int64) {
	t.Helper()
	base := time.Now().In(qv2LoadLocation(qv2DefaultTimezone)).AddDate(0, 0, -n)
	for i := 0; i < n; i++ {
		day := base.AddDate(0, 0, i).Format(qv2DayLayout)
		qv2SeedDailyStats(t, svc, profileID, day, attempts, correct, validMs)
	}
}

// qv2DecodeLogTrace decodes the two JSON process columns of one review-log row.
//
// qv2DecodeLogTrace 解码一条复习日志的两个 JSON 过程列。
func qv2DecodeLogTrace(t *testing.T, l qv2ReviewLog) ([]dto.QuizExcludedStepDTO, []string) {
	t.Helper()
	var trace []dto.QuizExcludedStepDTO
	var final []string
	if strings.TrimSpace(l.ExcludedTrace) != "" {
		if err := json.Unmarshal([]byte(l.ExcludedTrace), &trace); err != nil {
			t.Fatalf("decode excluded trace %q: %v", l.ExcludedTrace, err)
		}
	}
	if strings.TrimSpace(l.FinalExcluded) != "" {
		if err := json.Unmarshal([]byte(l.FinalExcluded), &final); err != nil {
			t.Fatalf("decode final excluded %q: %v", l.FinalExcluded, err)
		}
	}
	return trace, final
}

// qv2LastLog returns the newest review-log row of one card.
//
// qv2LastLog 返回一张卡片最新的复习日志行。
func qv2LastLog(t *testing.T, svc *QuizV2Service, profileID, qid string) qv2ReviewLog {
	t.Helper()
	logs, err := svc.qv2AllReviewLogs(context.Background(), profileID, qid)
	if err != nil {
		t.Fatalf("all review logs: %v", err)
	}
	if len(logs) == 0 {
		t.Fatalf("no review log for %s", qid)
	}
	return logs[len(logs)-1]
}

// qv2HasFeature reports whether any injected fact contains the marker.
//
// qv2HasFeature 报告是否有任何注入事实包含该标记。
func qv2HasFeature(features []string, marker string) bool {
	for _, f := range features {
		if strings.Contains(f, marker) {
			return true
		}
	}
	return false
}

// qv2BranchJSON renders a branch series for comparison.
//
// qv2BranchJSON 把一条分支序列渲染成可比较的字符串。
func qv2BranchJSON(t *testing.T, days []dto.QuizPlanForecastDayDTO) string {
	t.Helper()
	raw, err := json.Marshal(days)
	if err != nil {
		t.Fatalf("marshal branch: %v", err)
	}
	return string(raw)
}

// T-40
// TestQuizV2ForecastObservationPeriodAndPresets pins M10's cold start: below 14 active days the
// response says so, offers the three presets with their exact rates, and drives the branches from
// the standard preset instead of inventing a personal curve.
//
// T-40
// TestQuizV2ForecastObservationPeriodAndPresets 钉住 M10 的冷启动：活跃日不足 14 天时响应如实说明，
// 给出三条精确费率的预设，并由标准预设驱动分支，而不是凭空造一条个人曲线。
func TestQuizV2ForecastObservationPeriodAndPresets(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "观察期", Scope: dto.QuizPlanScope{Banks: []string{"oral"}},
		DailyNew: 5, DailyReview: 10, SetActive: true,
		SkipTomorrowOnFirstRight: qv2BoolPtr(false),
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}
	qv2SeedActiveDays(t, svc, "p1", 3, 20, 13, 120000)

	out, err := svc.GetPlanForecast(ctx, "p1", plan.PlanID, 7)
	if err != nil {
		t.Fatalf("forecast: %v", err)
	}
	if !out.InObservationPeriod {
		t.Fatalf("3 active days must be an observation period: %+v", out)
	}
	if len(out.Presets) != 3 {
		t.Fatalf("presets = %d, want 3", len(out.Presets))
	}
	wantRates := []float64{0.80, 0.65, 0.50}
	selected := 0
	for i, p := range out.Presets {
		if math.Abs(p.CorrectRate-wantRates[i]) > 1e-9 {
			t.Fatalf("preset %d rate = %v, want %v", i, p.CorrectRate, wantRates[i])
		}
		if p.Label == "" || p.Key == "" {
			t.Fatalf("preset %d is not renderable: %+v", i, p)
		}
		if p.Selected {
			selected++
			if p.Key != qv2ForecastPresetStandardKey {
				t.Fatalf("the selected preset must be the standard one, got %q", p.Key)
			}
		}
	}
	if selected != 1 {
		t.Fatalf("exactly one preset must be selected, got %d", selected)
	}
	if out.Branches == nil {
		t.Fatal("the observation period still has to produce three branches")
	}
	for name, series := range map[string][]dto.QuizPlanForecastDayDTO{
		"optimistic": out.Branches.Optimistic,
		"base":       out.Branches.Base,
		"stress":     out.Branches.Stress,
	} {
		if len(series) != 7 {
			t.Fatalf("%s branch = %d days, want 7", name, len(series))
		}
	}
	// The three presets must actually drive three different curves: a single shared series is
	// exactly the fabricated line this test exists to prevent.
	if qv2BranchJSON(t, out.Branches.Optimistic) == qv2BranchJSON(t, out.Branches.Stress) {
		t.Fatalf("optimistic and stress branches are identical: %s", qv2BranchJSON(t, out.Branches.Base))
	}
	// Zero jitter: the same request twice produces byte-identical branches.
	again, err := svc.GetPlanForecast(ctx, "p1", plan.PlanID, 7)
	if err != nil {
		t.Fatalf("forecast again: %v", err)
	}
	if qv2BranchJSON(t, out.Branches.Base) != qv2BranchJSON(t, again.Branches.Base) {
		t.Fatal("the forecast is not deterministic across two identical requests")
	}

	// 14 active days end the observation period and drop the presets.
	qv2SeedActiveDays(t, svc, "p1", 14, 20, 15, 120000)
	mature, err := svc.GetPlanForecast(ctx, "p1", plan.PlanID, 7)
	if err != nil {
		t.Fatalf("mature forecast: %v", err)
	}
	if mature.InObservationPeriod {
		t.Fatal("14 active days must end the observation period")
	}
	if len(mature.Presets) != 0 {
		t.Fatalf("a mature profile must not be offered cold-start presets: %+v", mature.Presets)
	}
	if mature.Branches == nil || len(mature.Branches.Base) != 7 {
		t.Fatalf("a mature profile still needs three branches: %+v", mature.Branches)
	}
}

// T-41
// TestQuizV2ForecastQMCBranchesAndHorizon pins the three properties that make the forecast
// believable: the golden-ratio sequence reproduces the branch CDF without a seed, the simulation
// schedules through the same FSRSScheduleV2Pure the live grader uses, and the horizon comes from
// the plan's deadline.
//
// T-41
// TestQuizV2ForecastQMCBranchesAndHorizon 钉住让预测可信的三个性质：黄金分割序列无需种子就能复现分支
// CDF、推演通过与线上判分相同的 FSRSScheduleV2Pure 调度、窗口来自计划的截止日。
func TestQuizV2ForecastQMCBranchesAndHorizon(t *testing.T) {
	// (a) The QMC sequence alone: deterministic, and its empirical CDF matches the distribution.
	dist := [5]float64{0.10, 0.10, 0.20, 0.40, 0.20}
	counts := [6]int{}
	const draws = 5000
	for k := 1; k <= draws; k++ {
		grade := qv2QMCGrade(dist, k)
		if grade < 1 || grade > 5 {
			t.Fatalf("QMC grade %d out of range at k=%d", grade, k)
		}
		counts[grade]++
		if again := qv2QMCGrade(dist, k); again != grade {
			t.Fatalf("QMC is not deterministic at k=%d: %d vs %d", k, grade, again)
		}
	}
	for grade := 1; grade <= 5; grade++ {
		share := float64(counts[grade]) / float64(draws)
		if math.Abs(share-dist[grade-1]) > 0.02 {
			t.Fatalf("grade %d share = %.3f, want %.3f (QMC did not converge to the CDF)",
				grade, share, dist[grade-1])
		}
	}

	// (b) Same source: with every answer graded "again", the simulated card must be due exactly
	// where FSRSScheduleV2Pure puts it.
	now := time.Now().Unix()
	dayYmd, dayStart, nextRefresh := qv2StudyDayBoundsInTZ(now, 2, qv2DefaultTimezone)
	card := FSRSCard{
		State: FSRSStateReview, Stability: 10, Difficulty: 5, Reps: 3,
		DueAt: dayStart, LastReviewAt: dayStart - 10*fsrsDaySeconds, LastInterval: 10, AlgoVer: 2,
	}
	days := []qv2ForecastDay{
		{Start: dayStart, Ymd: dayYmd},
		{Start: nextRefresh, Ymd: "d2"},
		{Start: nextRefresh + fsrsDaySeconds, Ymd: "d3"},
	}
	allAgain := [5]float64{1, 0, 0, 0, 0}
	series := qv2ForecastSimulate("p1", []qv2ForecastSimCard{{QID: "q1", Card: card}},
		0, days, allAgain, allAgain, 0.90, 0)
	if len(series) != 3 || series[0].DueCount != 1 {
		t.Fatalf("the one due card must be answered on day 0: %+v", series)
	}
	next, _ := FSRSScheduleV2Pure("p1", "q1", card, GradeAgain, fsrs5H(GradeAgain),
		dayStart, nextRefresh, 0.90, 0, false, false)
	if next.DueAt != nextRefresh {
		t.Fatalf("a lapse must land on the next study day: due=%d want %d", next.DueAt, nextRefresh)
	}
	if series[1].DueCount != 1 {
		t.Fatalf("the lapsed card must come back on day 1: %+v", series)
	}

	// (c) The horizon: the deadline decides, otherwise 60, and an explicit width is clamped to 90.
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()
	noDeadline, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "无截止", Scope: dto.QuizPlanScope{Banks: []string{"oral"}},
		DailyNew: 2, DailyReview: 5, SetActive: true,
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}
	auto, err := svc.GetPlanForecast(ctx, "p1", noDeadline.PlanID, 0)
	if err != nil {
		t.Fatalf("auto horizon: %v", err)
	}
	if auto.Days != qv2ForecastFallbackDays || auto.HorizonDays != qv2ForecastFallbackDays {
		t.Fatalf("a plan without a deadline must fall back to %d days: %+v",
			qv2ForecastFallbackDays, auto)
	}

	deadline, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "有截止", Scope: dto.QuizPlanScope{Banks: []string{"oral"}},
		DailyNew: 2, DailyReview: 5, SetActive: true,
		DeadlineAt: qv2TestInt64(time.Now().Unix() + 20*fsrsDaySeconds),
	})
	if err != nil {
		t.Fatalf("upsert deadline plan: %v", err)
	}
	byDeadline, err := svc.GetPlanForecast(ctx, "p1", deadline.PlanID, 0)
	if err != nil {
		t.Fatalf("deadline horizon: %v", err)
	}
	if byDeadline.HorizonDays != 20 {
		t.Fatalf("a deadline 20 days out must give a 20-day horizon, got %d", byDeadline.HorizonDays)
	}

	clamped, err := svc.GetPlanForecast(ctx, "p1", noDeadline.PlanID, 200)
	if err != nil {
		t.Fatalf("clamped horizon: %v", err)
	}
	if clamped.Days != qv2ForecastMaxDays || len(clamped.Items) != qv2ForecastMaxDays {
		t.Fatalf("an explicit width must be clamped to %d days: %d", qv2ForecastMaxDays, clamped.Days)
	}
}

// T-42
// TestQuizV2ForecastTukeyBackpressureAndQuotaUndo pins M10's time side: the Tukey fence clips an
// absurd elapsed time, the four disqualifying flags keep a row out of the sample, the advice never
// exceeds 30% of daily_new, and prev_quota_json makes the undo exact and idempotent.
//
// T-42
// TestQuizV2ForecastTukeyBackpressureAndQuotaUndo 钉住 M10 的时间一侧：Tukey 围栏裁掉荒谬的耗时、
// 四个取消资格标志把行挡在样本外、建议绝不超过 daily_new 的 30%，而 prev_quota_json 让撤销精确且幂等。
func TestQuizV2ForecastTukeyBackpressureAndQuotaUndo(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "反压", Scope: dto.QuizPlanScope{Banks: []string{"oral"}},
		DailyNew: 10, DailyReview: 20, SetActive: true,
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}

	now := time.Now().Unix()
	newCosts := make([]float64, 0, 21)
	revCosts := make([]float64, 0, 21)
	for i := 0; i < 20; i++ {
		newMs := int64(2000 + i*1000)
		revMs := int64(1000 + i*1000)
		newCosts = append(newCosts, float64(newMs))
		revCosts = append(revCosts, float64(revMs))
		qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
			QID: "q1", At: now - int64(100-i), Grade: GradeGood,
			StateBefore: FSRSStateNew, StabilityBefore: 0, ElapsedMs: newMs,
		})
		qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
			QID: "q2", At: now - int64(100-i), Grade: GradeGood,
			StateBefore: FSRSStateReview, StabilityBefore: 12, ElapsedMs: revMs,
		})
	}
	// One absurd outlier per side: an hour-long "answer" must not move the per-question cost.
	newCosts = append(newCosts, 3600000)
	revCosts = append(revCosts, 3600000)
	qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
		QID: "q1", At: now, Grade: GradeGood, StateBefore: FSRSStateNew, ElapsedMs: 3600000,
	})
	qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
		QID: "q2", At: now, Grade: GradeGood,
		StateBefore: FSRSStateReview, StabilityBefore: 12, ElapsedMs: 3600000,
	})

	avgNew, avgRev := svc.qv2ForecastTimeCost(ctx, "p1")
	wantNew := int64(math.Round(qv2TukeyMean(newCosts)))
	wantRev := int64(math.Round(qv2TukeyMean(revCosts)))
	if avgNew != wantNew || avgRev != wantRev {
		t.Fatalf("Tukey means = (%d, %d), want (%d, %d)", avgNew, avgRev, wantNew, wantRev)
	}
	plainNew := 0.0
	for _, v := range newCosts {
		plainNew += v
	}
	plainNew /= float64(len(newCosts))
	if plainNew <= float64(avgNew)*2 {
		t.Fatalf("the fence did not clip the outlier: plain mean %.0f vs winsorized %d",
			plainNew, avgNew)
	}

	// A flagged row is not evidence about reading speed, so it must not enter the sample.
	qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
		QID: "q1", At: now + 1, Grade: GradeGood, StateBefore: FSRSStateNew,
		ElapsedMs: 999999, Flags: qv2FlagFastAnswer,
	})
	if again, _ := svc.qv2ForecastTimeCost(ctx, "p1"); again != avgNew {
		t.Fatalf("a fast_answer row changed the sample: %d vs %d", again, avgNew)
	}

	// Three consecutive active days far below the plan's quota: the advice must appear.
	dayBase := time.Now().In(qv2LoadLocation(qv2DefaultTimezone)).AddDate(0, 0, -3)
	for i := 0; i < qv2BackpressurePressureDays; i++ {
		day := dayBase.AddDate(0, 0, i).Format(qv2DayLayout)
		qv2SeedPlanDailyLog(t, svc, "p1", plan.PlanID, day, 3, 7)
		qv2SeedDailyStats(t, svc, "p1", day, 10, 8, 300000)
	}

	out, err := svc.GetPlanForecast(ctx, "p1", plan.PlanID, 7)
	if err != nil {
		t.Fatalf("forecast: %v", err)
	}
	if out.Backpressure == nil {
		t.Fatalf("three under-completed days must produce advice: %+v", out)
	}
	bp := out.Backpressure
	wantDeltaNew := int(math.Round(qv2BackpressureDamping * float64(plan.DailyNew)))
	if bp.DeltaNew != wantDeltaNew {
		t.Fatalf("deltaNew = %d, want %d (30%% damping)", bp.DeltaNew, wantDeltaNew)
	}
	if bp.Lambda < 1 || bp.Lambda > 4 {
		t.Fatalf("lambda = %v, want 1..4", bp.Lambda)
	}
	if bp.DeltaReview != int(math.Round(bp.Lambda*float64(bp.DeltaNew))) {
		t.Fatalf("deltaReview = %d, want round(lambda*deltaNew)", bp.DeltaReview)
	}
	if bp.AvgNewMs != avgNew || bp.AvgRevMs != avgRev {
		t.Fatalf("advice costs = (%d, %d), want (%d, %d)", bp.AvgNewMs, bp.AvgRevMs, avgNew, avgRev)
	}
	if bp.DailyBudgetP50Ms <= 0 || bp.DailyBudgetP75Ms < bp.DailyBudgetP50Ms {
		t.Fatalf("daily budget = (%d, %d)", bp.DailyBudgetP50Ms, bp.DailyBudgetP75Ms)
	}
	if strings.TrimSpace(bp.Reason) == "" {
		t.Fatal("the confirmation bar must be able to explain itself")
	}

	// The 30% ceiling is enforced server-side: one step larger than the advice is refused.
	if _, err := svc.ApplyPlanQuota(ctx, "p1", plan.PlanID, dto.QuizQuotaApplyReq{
		DeltaNew: wantDeltaNew + 1, DeltaReview: 1,
	}); err == nil {
		t.Fatal("a deltaNew above the 30% damping limit must be refused")
	}

	applied, err := svc.ApplyPlanQuota(ctx, "p1", plan.PlanID, dto.QuizQuotaApplyReq{
		DeltaNew: bp.DeltaNew, DeltaReview: bp.DeltaReview, Reason: "T-42",
	})
	if err != nil {
		t.Fatalf("apply quota: %v", err)
	}
	if applied.Plan.DailyNew != plan.DailyNew-bp.DeltaNew ||
		applied.Plan.DailyReview != plan.DailyReview+bp.DeltaReview {
		t.Fatalf("applied plan = %+v", applied.Plan)
	}
	if applied.Plan.PrevQuota == nil ||
		applied.Plan.PrevQuota.DailyNew != plan.DailyNew ||
		applied.Plan.PrevQuota.DailyReview != plan.DailyReview {
		t.Fatalf("prev quota snapshot = %+v", applied.Plan.PrevQuota)
	}

	undone, err := svc.UndoPlanQuota(ctx, "p1", plan.PlanID)
	if err != nil {
		t.Fatalf("undo quota: %v", err)
	}
	if !undone.Undone || undone.Plan.DailyNew != plan.DailyNew || undone.Plan.DailyReview != plan.DailyReview {
		t.Fatalf("undo = %+v", undone)
	}
	if undone.Plan.PrevQuota != nil {
		t.Fatalf("the snapshot must be consumed by the undo: %+v", undone.Plan.PrevQuota)
	}

	// Idempotent: a second undo succeeds and changes nothing.
	again, err := svc.UndoPlanQuota(ctx, "p1", plan.PlanID)
	if err != nil {
		t.Fatalf("second undo: %v", err)
	}
	if again.Undone || again.Plan.DailyNew != plan.DailyNew || again.Plan.DailyReview != plan.DailyReview {
		t.Fatalf("second undo must be a no-op: %+v", again)
	}
}

// T-43
// TestQuizV2ExcludedTraceCleaningAndMultiChoiceFacts pins M11's cleaning rules and the per-type
// switch: a self-contradicting exclusion is repaired, an illegal letter is dropped, a multi-answer
// question gets objective facts instead of the N_opt-2 rule, and a two-option question gets no
// exclusion facts at all.
//
// T-43
// TestQuizV2ExcludedTraceCleaningAndMultiChoiceFacts 钉住 M11 的清洗规则与按题型开关：自相矛盾的排除
// 被修正、非法字母被丢弃、多答案题得到客观事实而不是 N_opt-2 规则、两个选项的题完全得不到排除事实。
func TestQuizV2ExcludedTraceCleaningAndMultiChoiceFacts(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	// q1 is a two-option single choice with answer A. The reader picked B and left B crossed out,
	// plus one letter that is not an option at all.
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "B",
		FinalExcluded: []string{"B", "Z"},
		ExcludedTrace: []dto.QuizExcludedStepDTO{
			{Opt: "B", Disp: "B", Act: "ex"},
			{Opt: "Z", Act: "ex"},
		},
	}); err != nil {
		t.Fatalf("answer q1: %v", err)
	}
	log := qv2LastLog(t, svc, "p1", "q1")
	trace, final := qv2DecodeLogTrace(t, log)
	if len(final) != 0 {
		t.Fatalf("the submitted choice must be removed from finalExcluded: %v", final)
	}
	sawIn := false
	for _, step := range trace {
		if step.Opt == "Z" {
			t.Fatalf("an illegal option letter survived cleaning: %+v", trace)
		}
		if step.Opt == "B" && step.Act == "in" {
			sawIn = true
		}
	}
	if !sawIn {
		t.Fatalf("cleaning must append the \"in\" event it repaired: %+v", trace)
	}

	q1, err := svc.GetQuestionByID(ctx, "q1")
	if err != nil {
		t.Fatalf("question q1: %v", err)
	}
	ev := svc.qv2DiagnosisEvidenceOf(ctx, "p1", q1, &qv2DiagnosisAttempt{
		Grade: log.Grade, UserChoice: log.UserChoice, ElapsedMs: 0,
		ExcludedTrace: trace, FinalExcluded: final,
	})
	if len(ev.Features) == 0 {
		t.Fatalf("a two-option question must still emit the #5.5 attempt timeline fact: %+v", ev)
	}
	if ev.IsTwoChoiceMiss {
		t.Fatalf("a two-option question must never be a two-choice miss: %+v", ev)
	}
	for _, f := range ev.Features {
		for _, forbidden := range []string{"划掉", "漏排", "二选一"} {
			if strings.Contains(f, forbidden) {
				t.Fatalf("a two-option question must emit no exclusion/near-miss rule fact (%q): %+v", forbidden, ev.Features)
			}
		}
	}

	// q2 is a three-option multi-answer question with answer AB. Excluding A and leaving C
	// unexcluded must be reported as two objective facts, never as a near-miss.
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q2", Choice: "C",
		FinalExcluded: []string{"A"},
		ExcludedTrace: []dto.QuizExcludedStepDTO{{Opt: "A", Act: "ex"}},
	}); err != nil {
		t.Fatalf("answer q2: %v", err)
	}
	multiLog := qv2LastLog(t, svc, "p1", "q2")
	multiTrace, multiFinal := qv2DecodeLogTrace(t, multiLog)
	if len(multiFinal) != 1 || multiFinal[0] != "A" {
		t.Fatalf("a multi-answer exclusion must survive: %v", multiFinal)
	}
	q2, err := svc.GetQuestionByID(ctx, "q2")
	if err != nil {
		t.Fatalf("question q2: %v", err)
	}
	multiEv := svc.qv2DiagnosisEvidenceOf(ctx, "p1", q2, &qv2DiagnosisAttempt{
		Grade: multiLog.Grade, UserChoice: multiLog.UserChoice, ElapsedMs: 0,
		ExcludedTrace: multiTrace, FinalExcluded: multiFinal,
	})
	if multiEv.IsTwoChoiceMiss {
		t.Fatal("a multi-answer question must never be called a two-choice near-miss")
	}
	if !qv2HasFeature(multiEv.Features, "误划掉了正确项 A") {
		t.Fatalf("the wrongly crossed correct option must be reported: %+v", multiEv.Features)
	}
	if !qv2HasFeature(multiEv.Features, "漏排了干扰项 C") {
		t.Fatalf("the never-excluded distractor must be reported: %+v", multiEv.Features)
	}
}

// T-44
// TestQuizV2TwoChoiceMissFeature pins the single-choice near-miss: it fires only for a single-choice
// question with at least three options whose remaining exclusions are exactly N_opt-2, and it never
// fires for a two-option question.
//
// T-44
// TestQuizV2TwoChoiceMissFeature 钉住单选二选一惜败：它只对至少三个选项、且剩余排除恰好为 N_opt-2 的
// 单选题触发，并且绝不对两个选项的题触发。
func TestQuizV2TwoChoiceMissFeature(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	// q5 is a three-option single choice with answer B. Excluding A leaves exactly one exclusion,
	// which is N_opt-2, and the reader then picked C.
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q5", Choice: "C",
		FinalExcluded: []string{"A"},
		ExcludedTrace: []dto.QuizExcludedStepDTO{{Opt: "A", Act: "ex"}},
	}); err != nil {
		t.Fatalf("answer q5: %v", err)
	}
	log := qv2LastLog(t, svc, "p1", "q5")
	trace, final := qv2DecodeLogTrace(t, log)
	q5, err := svc.GetQuestionByID(ctx, "q5")
	if err != nil {
		t.Fatalf("question q5: %v", err)
	}
	ev := svc.qv2DiagnosisEvidenceOf(ctx, "p1", q5, &qv2DiagnosisAttempt{
		Grade: log.Grade, UserChoice: log.UserChoice, ElapsedMs: 0,
		ExcludedTrace: trace, FinalExcluded: final,
	})
	if !ev.IsTwoChoiceMiss || ev.ConfusedChoice != "C" || ev.CorrectChoice != "B" {
		t.Fatalf("near-miss = %+v", ev)
	}
	if !qv2HasFeature(ev.Features, "二选一失误") {
		t.Fatalf("the near-miss fact must be injected: %+v", ev.Features)
	}

	// Two exclusions on a three-option question is not N_opt-2, and the correct option being
	// excluded is a different mistake altogether.
	notNear := svc.qv2DiagnosisEvidenceOf(ctx, "p1", q5, &qv2DiagnosisAttempt{
		Grade: GradeAgain, UserChoice: "C", FinalExcluded: []string{"A", "B"},
	})
	if notNear.IsTwoChoiceMiss {
		t.Fatalf("two exclusions of three options must not be a near-miss: %+v", notNear)
	}
	if !qv2HasFeature(notNear.Features, "仍被用户划掉排除") {
		t.Fatalf("the excluded correct option must still be reported: %+v", notNear.Features)
	}

	// A true/false question has two options, so the rule is switched off entirely.
	q3, err := svc.GetQuestionByID(ctx, "q3")
	if err != nil {
		t.Fatalf("question q3: %v", err)
	}
	judge := svc.qv2DiagnosisEvidenceOf(ctx, "p1", q3, &qv2DiagnosisAttempt{
		Grade: GradeAgain, UserChoice: "A", FinalExcluded: []string{"B"},
	})
	if judge.IsTwoChoiceMiss {
		t.Fatalf("a two-option question must never be a two-choice miss: %+v", judge)
	}
	if len(judge.Features) == 0 {
		t.Fatalf("a two-option question must still emit the #5.5 attempt timeline fact: %+v", judge)
	}
	for _, f := range judge.Features {
		for _, forbidden := range []string{"划掉", "漏排", "二选一失误"} {
			if strings.Contains(f, forbidden) {
				t.Fatalf("a two-option question must emit no exclusion/near-miss rule fact (%q): %+v", forbidden, judge.Features)
			}
		}
	}
}

// T-45
// TestQuizV2DiagnosisSpeedPercentileAndStubbornDistractor pins the two statistical features: the
// reading-speed percentile needs 30 plain-text answers and a 15% rank, images and tables skip it
// outright, and the recurring distractor needs all three of its gates.
//
// T-45
// TestQuizV2DiagnosisSpeedPercentileAndStubbornDistractor 钉住两个统计特征：阅读速度分位需要 30 条纯文本
// 作答与 15% 的分位、含图/表直接跳过，而顽固干扰项需要它的三道门全部成立。
func TestQuizV2DiagnosisSpeedPercentileAndStubbornDistractor(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	q1, err := svc.GetQuestionByID(ctx, "q1")
	if err != nil {
		t.Fatalf("question q1: %v", err)
	}
	now := time.Now().Unix()
	// 10 plain-text answers: not enough history for a percentile.
	for i := 0; i < 10; i++ {
		qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
			QID: "q1", At: now - int64(100-i), Grade: GradeGood, ElapsedMs: 5000,
		})
	}
	fastAttempt := &qv2DiagnosisAttempt{Grade: GradeAgain, UserChoice: "B", ElapsedMs: 1000}
	if ev := svc.qv2DiagnosisEvidenceOf(ctx, "p1", q1, fastAttempt); qv2HasFeature(ev.Features, "低置信背景") {
		t.Fatalf("10 historical answers are not enough for a percentile: %+v", ev.Features)
	}

	// 35 answers, all slower per character than this one: the percentile now applies.
	for i := 10; i < 35; i++ {
		qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
			QID: "q1", At: now - int64(100-i), Grade: GradeGood, ElapsedMs: 5000,
		})
	}
	ev := svc.qv2DiagnosisEvidenceOf(ctx, "p1", q1, fastAttempt)
	if !qv2HasFeature(ev.Features, "低置信背景") {
		t.Fatalf("a fastest-1%% answer must inject the reading-speed fact: %+v", ev.Features)
	}

	// A slow answer at the same history must not inject it.
	slowAttempt := &qv2DiagnosisAttempt{Grade: GradeAgain, UserChoice: "B", ElapsedMs: 60000}
	if evSlow := svc.qv2DiagnosisEvidenceOf(ctx, "p1", q1, slowAttempt); qv2HasFeature(evSlow.Features, "低置信背景") {
		t.Fatalf("a slow answer must not be called fast: %+v", evSlow.Features)
	}

	// Images and tables skip the feature by construction.
	if _, plain := qv2PlainTextTau(&dto.QuizQuestionDTO{Stem: "题干<img src=\"x\">"}, 1000); plain {
		t.Fatal("an image question must not be measured for reading speed")
	}
	if _, plain := qv2PlainTextTau(&dto.QuizQuestionDTO{Stem: "题干<table><tr></tr></table>"}, 1000); plain {
		t.Fatal("a table question must not be measured for reading speed")
	}
	if _, plain := qv2PlainTextTau(&dto.QuizQuestionDTO{Stem: "纯文本题干", Explanation: "<img src=x>"}, 1000); plain {
		t.Fatal("an image in the explanation must also skip the feature")
	}

	// The recurring distractor: three attempts, two wrong, the same distractor in half of them.
	for i := 0; i < 3; i++ {
		qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
			QID: "q1", At: now - int64(50-i), Grade: GradeAgain, UserChoice: "B",
		})
	}
	stubborn := svc.qv2DiagnosisEvidenceOf(ctx, "p1", q1, &qv2DiagnosisAttempt{
		Grade: GradeAgain, UserChoice: "B", ElapsedMs: 0,
	})
	if !qv2HasFeature(stubborn.Features, "历史事实") {
		t.Fatalf("three attempts on the same distractor must be reported: %+v", stubborn.Features)
	}

	// q5: three attempts but only one wrong — the second gate fails.
	q5, err := svc.GetQuestionByID(ctx, "q5")
	if err != nil {
		t.Fatalf("question q5: %v", err)
	}
	for i, grade := range []int{GradeGood, GradeGood, GradeAgain} {
		qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
			QID: "q5", At: now - int64(40-i), Grade: grade, UserChoice: "C",
		})
	}
	if ev := svc.qv2DiagnosisEvidenceOf(ctx, "p1", q5, &qv2DiagnosisAttempt{
		Grade: GradeAgain, UserChoice: "C", ElapsedMs: 0,
	}); qv2HasFeature(ev.Features, "历史事实") {
		t.Fatalf("one wrong answer out of three must not be called recurring: %+v", ev.Features)
	}

	// q6: two wrong answers, but never the same distractor — the third gate fails.
	q6, err := svc.GetQuestionByID(ctx, "q6")
	if err != nil {
		t.Fatalf("question q6: %v", err)
	}
	for i, picked := range []string{"A", "B", "A"} {
		grade := GradeAgain
		if i == 2 {
			grade = GradeGood
		}
		qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
			QID: "q6", At: now - int64(30-i), Grade: grade, UserChoice: picked,
		})
	}
	if ev := svc.qv2DiagnosisEvidenceOf(ctx, "p1", q6, &qv2DiagnosisAttempt{
		Grade: GradeAgain, UserChoice: "C", ElapsedMs: 0,
	}); qv2HasFeature(ev.Features, "历史事实") {
		t.Fatalf("a distractor the reader never picked must not be reported: %+v", ev.Features)
	}
}

// T-46
// TestQuizV2TrajectoryFoldFirstWrongAndDiagnosisIsolation pins the M11 detail contract: the timeline
// folds same-day flashbacks under the day's node, first_wrong_* is written once, flashback_count
// counts every re-flash, and the personal diagnosis never touches the shared explanation cache.
//
// T-46
// TestQuizV2TrajectoryFoldFirstWrongAndDiagnosisIsolation 钉住 M11 的详情契约：时间轴把同日回闪折叠在
// 当天节点下、first_wrong_* 只写一次、flashback_count 统计每次回闪，而个人诊断绝不碰共享讲解缓存。
func TestQuizV2TrajectoryFoldFirstWrongAndDiagnosisIsolation(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	// A wrong answer, then a partial one: the first failure is recorded once.
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "B", ElapsedMs: 4000,
	}); err != nil {
		t.Fatalf("answer q1: %v", err)
	}
	first, err := svc.qv2LoadState(ctx, "p1", "q1")
	if err != nil || first == nil {
		t.Fatalf("load state: %v", err)
	}
	if first.FirstWrongAt == 0 || first.FirstWrongGrade != GradeAgain {
		t.Fatalf("the first failure must be recorded: %+v", first)
	}
	firstAt := first.FirstWrongAt

	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "B", Action: "partial",
	}); err != nil {
		t.Fatalf("second answer q1: %v", err)
	}
	second, err := svc.qv2LoadState(ctx, "p1", "q1")
	if err != nil || second == nil {
		t.Fatalf("load state again: %v", err)
	}
	if second.FirstWrongAt != firstAt || second.FirstWrongGrade != GradeAgain {
		t.Fatalf("first_wrong_* must never be overwritten: %+v", second)
	}

	// Two same-sitting flashbacks, answered right.
	for i := 0; i < 2; i++ {
		if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
			QID: "q1", Choice: "A", IsFlashback: true,
		}); err != nil {
			t.Fatalf("flashback %d: %v", i, err)
		}
	}
	third, err := svc.qv2LoadState(ctx, "p1", "q1")
	if err != nil || third == nil {
		t.Fatalf("load state after flashbacks: %v", err)
	}
	if third.FlashbackCount != 2 {
		t.Fatalf("flashback_count = %d, want 2", third.FlashbackCount)
	}

	detail, err := svc.GetSRSDetail(ctx, "p1", "q1")
	if err != nil {
		t.Fatalf("srs detail: %v", err)
	}
	if len(detail.Logs) != 2 {
		t.Fatalf("two ordinary answers on one day must be two nodes, got %d", len(detail.Logs))
	}
	folded := detail.Logs[len(detail.Logs)-1]
	if len(folded.Flashbacks) != 2 {
		t.Fatalf("the day's flashbacks must fold under its node: %+v", detail.Logs)
	}
	for _, fb := range folded.Flashbacks {
		if !fb.IsFlashback || fb.DayYmd != folded.DayYmd {
			t.Fatalf("a folded flashback must keep its day and its flag: %+v", fb)
		}
	}
	if detail.FirstWrongAt != firstAt || detail.FirstWrongGrade != GradeAgain || detail.FlashbackCount != 2 {
		t.Fatalf("the detail header must carry the trajectory summary: %+v", detail)
	}

	// The diagnosis is personal: it is stored in its own table, cached per attempt, and the shared
	// explanation cache stays empty.
	mock := newQv2MockUpstream(t, "### 一、过程事实\n- 推测混淆点在牙釉质与牙本质之间。")
	routes := mock.route()
	logs, err := svc.qv2AllReviewLogs(ctx, "p1", "q1")
	if err != nil || len(logs) == 0 {
		t.Fatalf("review logs: %v", err)
	}
	attemptID := logs[0].AttemptID
	if attemptID == "" {
		t.Fatal("every submission must carry an attempt id")
	}
	diag, err := svc.GetOrGenerateAIDiagnosis(ctx, routes, "p1", dto.QuizAIDiagnosisReq{
		QID: "q1", AttemptID: attemptID,
	})
	if err != nil {
		t.Fatalf("generate diagnosis: %v", err)
	}
	if diag.Content == "" || diag.AttemptID != attemptID || diag.Cached || diag.CreatedAt == 0 {
		t.Fatalf("diagnosis = %+v", diag)
	}
	cachedDiag, err := svc.GetOrGenerateAIDiagnosis(ctx, routes, "p1", dto.QuizAIDiagnosisReq{
		QID: "q1", AttemptID: attemptID,
	})
	if err != nil {
		t.Fatalf("cached diagnosis: %v", err)
	}
	if !cachedDiag.Cached || cachedDiag.Content != diag.Content {
		t.Fatalf("cached diagnosis = %+v", cachedDiag)
	}
	if calls := len(mock.snapshot()); calls != 1 {
		t.Fatalf("the diagnosis cache used %d upstream calls, want 1", calls)
	}
	if _, found, err := svc.GetQuestionAIExplain(ctx, "q1"); err != nil || found {
		t.Fatalf("the personal diagnosis polluted the shared explanation cache: found=%v err=%v", found, err)
	}

	// A clean correct answer has nothing to diagnose.
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q2", Choice: "AB"}); err != nil {
		t.Fatalf("answer q2: %v", err)
	}
	cleanLogs, err := svc.qv2AllReviewLogs(ctx, "p1", "q2")
	if err != nil || len(cleanLogs) == 0 {
		t.Fatalf("q2 logs: %v", err)
	}
	if _, err := svc.GetOrGenerateAIDiagnosis(ctx, routes, "p1", dto.QuizAIDiagnosisReq{
		QID: "q2", AttemptID: cleanLogs[len(cleanLogs)-1].AttemptID,
	}); !errors.Is(err, ErrQuizAIDiagnosisNotApplicable) {
		t.Fatalf("a clean answer must be refused, got %v", err)
	}
}

// T-49
// TestQuizV2AlgoSemverTrace pins the version trail: every review-log row is stamped with the formula
// that produced it, and quiz_algo_params carries the same label plus its fit bookkeeping.
//
// T-49
// TestQuizV2AlgoSemverTrace 钉住版本留痕：每条复习日志都盖上产出它的公式版本，而 quiz_algo_params
// 携带同一个标签以及它的拟合记账。
func TestQuizV2AlgoSemverTrace(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "A"}); err != nil {
		t.Fatalf("answer: %v", err)
	}
	log := qv2LastLog(t, svc, "p1", "q1")
	if log.AlgoVer != 2 || log.AlgoSemver != FSRS5AlgoSemver {
		t.Fatalf("review log version = %d/%q, want 2/%q", log.AlgoVer, log.AlgoSemver, FSRS5AlgoSemver)
	}
	if qv2AlgoSemver(1) != "v1" || qv2AlgoSemver(2) != FSRS5AlgoSemver {
		t.Fatalf("semver mapping = %q / %q", qv2AlgoSemver(1), qv2AlgoSemver(2))
	}

	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	// The composite primary key (profile_id, algo_ver) and updated_at are historical facts; the
	// three new columns are the version trail beside them.
	if _, err := db.Exec(`INSERT INTO quiz_algo_params
		(profile_id, algo_ver, params_json, updated_at, algo_semver, sample_count, fitted_at)
		VALUES ('p1', 2, '{}', 1, ?, 240, 1700000000)`, FSRS5AlgoSemver); err != nil {
		t.Fatalf("insert algo params: %v", err)
	}
	var semver string
	var samples int
	var fittedAt int64
	if err := db.QueryRow(`SELECT algo_semver, sample_count, fitted_at FROM quiz_algo_params
		WHERE profile_id = 'p1' AND algo_ver = 2`).Scan(&semver, &samples, &fittedAt); err != nil {
		t.Fatalf("read algo params: %v", err)
	}
	if semver != FSRS5AlgoSemver || samples != 240 || fittedAt != 1700000000 {
		t.Fatalf("algo params trail = %q/%d/%d", semver, samples, fittedAt)
	}

	// A row written without the trail reads back as "unknown", which is exactly what the reader of
	// an old parameter set needs to know.
	if _, err := db.Exec(`INSERT INTO quiz_algo_params (profile_id, algo_ver, params_json, updated_at)
		VALUES ('p1', 1, '{}', 2)`); err != nil {
		t.Fatalf("insert legacy algo params: %v", err)
	}
	if err := db.QueryRow(`SELECT algo_semver, sample_count, fitted_at FROM quiz_algo_params
		WHERE profile_id = 'p1' AND algo_ver = 1`).Scan(&semver, &samples, &fittedAt); err != nil {
		t.Fatalf("read legacy algo params: %v", err)
	}
	if semver != "" || samples != 0 || fittedAt != 0 {
		t.Fatalf("a legacy parameter row must read as unknown: %q/%d/%d", semver, samples, fittedAt)
	}
}

// TestQuizV2RelatedNotesConfigAndBootstrap 验证关联笔记开关配置、Bootstrap 透传与预留接口行为。
func TestQuizV2RelatedNotesConfigAndBootstrap(t *testing.T) {
	ctx := context.Background()

	// 1. 默认配置（未设置或 nil）一律关闭；显式 false 关闭；显式 true 开启。
	var defaultCfg config.BlogConfig
	if defaultCfg.QuizRelatedNotesEnabled() {
		t.Fatal("default QuizRelatedNotesEnabled must be false")
	}
	if offCfg := (config.BlogConfig{QuizRelatedNotes: qv2BoolPtr(false)}); offCfg.QuizRelatedNotesEnabled() {
		t.Fatal("explicit false QuizRelatedNotesEnabled must be false")
	}
	if onCfg := (config.BlogConfig{QuizRelatedNotes: qv2BoolPtr(true)}); !onCfg.QuizRelatedNotesEnabled() {
		t.Fatal("explicit true QuizRelatedNotesEnabled must be true")
	}

	// 2. 默认关闭时 Bootstrap 返回 RelatedNotesEnabled=false，GetQuestionRelatedNotes 返回空切片且不报错。
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	boot, err := svc.Bootstrap(ctx, "p1")
	if err != nil {
		t.Fatalf("bootstrap (disabled): %v", err)
	}
	if boot.RelatedNotesEnabled {
		t.Fatal("bootstrap RelatedNotesEnabled = true, want false by default")
	}
	relOff, err := svc.GetQuestionRelatedNotes(ctx, "p1", "q1")
	if err != nil {
		t.Fatalf("related notes (disabled): %v", err)
	}
	if relOff.QID != "q1" || relOff.Enabled || relOff.Items == nil || len(relOff.Items) != 0 {
		t.Fatalf("related notes (disabled) = %+v", relOff)
	}
	// 默认关闭时仍做轻量主键存在性校验：缺失 qid 返回 ErrQuizQuestionNotFound。
	if _, err := svc.GetQuestionRelatedNotes(ctx, "p1", "missing-qid"); !errors.Is(err, ErrQuizQuestionNotFound) {
		t.Fatalf("missing qid (disabled) err = %v, want ErrQuizQuestionNotFound", err)
	}

	// 3. 显式开启时 Bootstrap 返回 RelatedNotesEnabled=true，预留接口返回 Enabled=true 与空切片。
	onCfg := &config.BlogConfig{
		QuizBankPath:     env.bankPath,
		QuizUserDBPath:   filepath.Join(t.TempDir(), "quiz-user-on.sqlite3"),
		QuizRelatedNotes: qv2BoolPtr(true),
	}
	svcOn := NewQuizV2Service(onCfg, "quiz-v2-test-secret", zap.NewNop())
	t.Cleanup(func() { _ = svcOn.Close() })

	bootOn, err := svcOn.Bootstrap(ctx, "p1")
	if err != nil {
		t.Fatalf("bootstrap (enabled): %v", err)
	}
	if !bootOn.RelatedNotesEnabled {
		t.Fatal("bootstrap RelatedNotesEnabled = false, want true when quiz-related-notes is true")
	}
	relOn, err := svcOn.GetQuestionRelatedNotes(ctx, "p1", "q1")
	if err != nil {
		t.Fatalf("related notes (enabled): %v", err)
	}
	if relOn.QID != "q1" || !relOn.Enabled || relOn.Items == nil || len(relOn.Items) != 0 {
		t.Fatalf("related notes (enabled) = %+v", relOn)
	}
}

// TestQuizV2PrefsAutoNextDelayAndAutoExpand 验证新增偏好字段的默认值、区间夹取与持久化兼容性。
func TestQuizV2PrefsAutoNextDelayAndAutoExpand(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	// 1. 新档案与旧版本 JSON 缺省时，AutoNextDelayMs=0、AutoExpandExplain=nil（即前端按自动展开处理）。
	defPrefs, err := svc.qv2LoadPrefs(ctx, "fresh-p")
	if err != nil {
		t.Fatalf("load fresh prefs: %v", err)
	}
	if defPrefs.AutoNextDelayMs != 0 || defPrefs.AutoExpandExplain != nil {
		t.Fatalf("default prefs unexpected: %+v", defPrefs)
	}

	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO quiz_user_prefs (profile_id, prefs_json, updated_at) VALUES ('legacy-p', ?, 0)`,
		`{"autoNext":true,"fontSize":"md","prefsVersion":2}`); err != nil {
		t.Fatalf("seed legacy prefs: %v", err)
	}
	legacyPrefs, err := svc.qv2LoadPrefs(ctx, "legacy-p")
	if err != nil {
		t.Fatalf("load legacy prefs: %v", err)
	}
	if legacyPrefs.AutoNextDelayMs != 0 || legacyPrefs.AutoExpandExplain != nil {
		t.Fatalf("legacy prefs must keep nil/0 defaults: %+v", legacyPrefs)
	}

	// 2. 合法区间 200..5000 与 false 持久、0 保留、越界 clamp。
	for _, tc := range []struct {
		name       string
		inDelay    int
		wantDelay  int
		inExpand   *bool
		wantExpand *bool
	}{
		{name: "zero-and-false", inDelay: 0, wantDelay: 0, inExpand: qv2BoolPtr(false), wantExpand: qv2BoolPtr(false)},
		{name: "below-min-clamp", inDelay: 50, wantDelay: 200, inExpand: qv2BoolPtr(true), wantExpand: qv2BoolPtr(true)},
		{name: "negative-clamp", inDelay: -10, wantDelay: 200, inExpand: nil, wantExpand: nil},
		{name: "valid-mid", inDelay: 1200, wantDelay: 1200, inExpand: qv2BoolPtr(false), wantExpand: qv2BoolPtr(false)},
		{name: "above-max-clamp", inDelay: 99999, wantDelay: 5000, inExpand: nil, wantExpand: nil},
	} {
		if err := svc.SavePrefs(ctx, "p1", dto.QuizUserPrefs{
			AutoNextDelayMs:   tc.inDelay,
			AutoExpandExplain: tc.inExpand,
		}); err != nil {
			t.Fatalf("%s save prefs: %v", tc.name, err)
		}
		got, err := svc.qv2LoadPrefs(ctx, "p1")
		if err != nil {
			t.Fatalf("%s load prefs: %v", tc.name, err)
		}
		if got.AutoNextDelayMs != tc.wantDelay {
			t.Fatalf("%s AutoNextDelayMs = %d, want %d", tc.name, got.AutoNextDelayMs, tc.wantDelay)
		}
		if tc.wantExpand == nil {
			if got.AutoExpandExplain != nil {
				t.Fatalf("%s AutoExpandExplain = %v, want nil", tc.name, *got.AutoExpandExplain)
			}
		} else if got.AutoExpandExplain == nil || *got.AutoExpandExplain != *tc.wantExpand {
			t.Fatalf("%s AutoExpandExplain = %v, want %v", tc.name, got.AutoExpandExplain, *tc.wantExpand)
		}
	}
}

// TestQuizV2AutoScrollToExplainDefaultAndSave verifies nil defaults (scroll enabled) and persistence.
func TestQuizV2AutoScrollToExplainDefaultAndSave(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t, "scroll-pass")
	ctx := context.Background()

	legacy, err := svc.qv2LoadPrefs(ctx, "legacy-scroll")
	if err != nil {
		t.Fatalf("load legacy prefs: %v", err)
	}
	if legacy.AutoScrollToExplain == nil || !*legacy.AutoScrollToExplain {
		t.Fatalf("legacy AutoScrollToExplain = %v, want true", legacy.AutoScrollToExplain)
	}

	if err := svc.SavePrefs(ctx, "p-scroll", dto.QuizUserPrefs{
		AutoExpandExplain:   qv2BoolPtr(true),
		AutoScrollToExplain: qv2BoolPtr(false),
	}); err != nil {
		t.Fatalf("save prefs false: %v", err)
	}
	got, err := svc.qv2LoadPrefs(ctx, "p-scroll")
	if err != nil {
		t.Fatalf("load prefs false: %v", err)
	}
	if got.AutoScrollToExplain == nil || *got.AutoScrollToExplain {
		t.Fatalf("AutoScrollToExplain = %v, want false", got.AutoScrollToExplain)
	}
}

// TestQuizV2CustomBankLifecycleAndIsolation covers preview/commit, quota enforcement, profile
// isolation, mixed system+custom plans, searching/answering custom questions, and deletion freeing quota.
func TestQuizV2CustomBankLifecycleAndIsolation(t *testing.T) {
	env := qv2NewTestEnv(t)
	cfg := &config.BlogConfig{
		QuizBankPath:        env.bankPath,
		QuizUserDBPath:      env.userPath,
		QuizPassphrases:     []string{"alpha", "beta"},
		QuizCustomBankLimit: qv2IntPtr(4),
	}
	svc := NewQuizV2Service(cfg, "test-sign-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	alphaID := svc.ProfileIDForPassphrase("alpha")
	betaID := svc.ProfileIDForPassphrase("beta")

	// 1. Preview + Commit 3 Fojiao-style questions into alpha's account.
	fjJSON := `[
		{"题号":1,"题型":"单选","题干":"1.正常体温24小时波动相差不超过( )","选项":"A.0.5℃ | B.0.8℃ | C.1℃ | D.1.2℃","答案":"C","难度":2,"易错项":"A","解析":""},
		{"题号":2,"题型":"多选","题干":"2.脉搏增快常见于哪些病变？","选项":"A.休克 | B.心力衰竭 | C.颅内压增高","答案":"AB","难度":6,"易错项":"C","解析":""},
		{"题号":3,"题型":"判断","题干":"3.牙釉质是人体最硬的钙化组织。","选项":"A.对 | B.错","答案":"对","难度":2,"解析":""}
	]`
	prev, err := svc.PreviewCustomBank(ctx, alphaID, nil, dto.QuizCustomImportPreviewReq{
		Source:          "text",
		Name:            "佛脚测试库",
		RawText:         fjJSON,
		ChunkSize:       2,
		StripLeadNumber: qv2BoolPtr(true),
	})
	if err != nil {
		t.Fatalf("preview custom bank: %v", err)
	}
	if prev.PreviewToken == "" || prev.ValidCount != 3 || prev.WouldExceed {
		t.Fatalf("unexpected preview: %+v", prev)
	}
	if len(prev.Samples) != 3 {
		t.Fatalf("expected 3 sample question types, got %d", len(prev.Samples))
	}

	commit, err := svc.CommitCustomBankImport(ctx, alphaID, dto.QuizCustomImportCommitReq{
		PreviewToken:    prev.PreviewToken,
		Name:            "佛脚测试库",
		ChunkSize:       2,
		StripLeadNumber: qv2BoolPtr(true),
	})
	if err != nil {
		t.Fatalf("commit custom bank: %v", err)
	}
	if !strings.HasPrefix(commit.Bank.BankKey, "c_") || commit.ImportedCount != 3 {
		t.Fatalf("unexpected commit resp: %+v", commit)
	}
	if commit.Quota.Used != 3 || commit.Quota.Remaining != 1 {
		t.Fatalf("unexpected quota after commit: %+v", commit.Quota)
	}

	// 2. Quota enforcement: limit is 4, remaining is 1 -> trying to import 2 more fails.
	overPrev, err := svc.PreviewCustomBank(ctx, alphaID, nil, dto.QuizCustomImportPreviewReq{
		Source:  "text",
		Name:    "超额库",
		RawText: "1. 超额题一？\nA. 甲\nB. 乙\n答案：A\n\n2. 超额题二？\nA. 甲\nB. 乙\n答案：B\n",
	})
	if err != nil {
		t.Fatalf("over-quota preview: %v", err)
	}
	if !overPrev.WouldExceed {
		t.Fatalf("expected WouldExceed=true when importing 2 with remaining 1, got %+v", overPrev.Quota)
	}
	if _, err := svc.CommitCustomBankImport(ctx, alphaID, dto.QuizCustomImportCommitReq{
		PreviewToken: overPrev.PreviewToken,
	}); err == nil {
		t.Fatal("expected over-quota commit to return an error")
	}

	// 3. Profile isolation: beta sees neither alpha's bank, tree, query, nor question.
	betaBoot, err := svc.Bootstrap(ctx, betaID)
	if err != nil {
		t.Fatalf("beta bootstrap: %v", err)
	}
	for _, b := range betaBoot.Banks {
		if b.BankKey == commit.Bank.BankKey || b.IsCustom {
			t.Fatalf("beta saw alpha's custom bank: %+v", b)
		}
	}
	if _, err := svc.GetTree(ctx, betaID, commit.Bank.BankKey); err == nil {
		t.Fatal("beta should not access alpha's custom bank tree")
	}
	alphaTree, err := svc.GetTree(ctx, alphaID, commit.Bank.BankKey)
	if err != nil {
		t.Fatalf("alpha custom tree: %v", err)
	}
	if alphaTree.Bank.QuestionCount != 3 || len(alphaTree.Nodes) == 0 {
		t.Fatalf("unexpected alpha custom tree: %+v", alphaTree)
	}

	// 4. Query, search, mixed plan queue, and answer on custom question.
	qPage, err := svc.QueryQuestions(ctx, alphaID, dto.QuizQueryReq{Bank: commit.Bank.BankKey, Limit: 10})
	if err != nil || len(qPage.Questions) != 3 {
		t.Fatalf("alpha query custom bank = %v, len=%d", err, len(qPage.Questions))
	}
	customQ := qPage.Questions[0]
	if _, err := svc.GetQuestionByIDForProfile(ctx, betaID, customQ.QID); err == nil {
		t.Fatal("beta should not load alpha's custom qid")
	}

	searchResp, err := svc.QueryQuestions(ctx, alphaID, dto.QuizQueryReq{Query: "正常体温", Limit: 10})
	if err != nil || len(searchResp.Questions) == 0 || searchResp.Questions[0].QID != customQ.QID {
		t.Fatalf("global search did not return custom question: err=%v resp=%+v", err, searchResp)
	}

	plan, err := svc.UpsertPlan(ctx, alphaID, dto.QuizPlanUpsertReq{
		Name: "系统+自定义混合计划",
		Scope: dto.QuizPlanScope{
			Banks: []string{"oral", commit.Bank.BankKey},
		},
		DailyNew: 20, DailyReview: 20, SetActive: true,
	})
	if err != nil {
		t.Fatalf("create mixed plan: %v", err)
	}
	queue, err := svc.GetPlanQueueByKind(ctx, alphaID, plan.PlanID, "new")
	if err != nil || queue.NewCount < 4 {
		t.Fatalf("mixed plan queue err=%v newCount=%d", err, queue.NewCount)
	}
	ans, err := svc.SubmitAnswer(ctx, alphaID, dto.QuizAnswerReq{
		QID: customQ.QID, Choice: "C", Mode: "plan", PlanID: plan.PlanID, ElapsedMs: 4000,
	})
	if err != nil || !ans.Correct {
		t.Fatalf("submit custom question answer err=%v ans=%+v", err, ans)
	}

	// 5. Delete frees quota immediately and removes custom questions.
	delResp, err := svc.DeleteCustomBank(ctx, alphaID, commit.Bank.BankKey)
	if err != nil {
		t.Fatalf("delete custom bank: %v", err)
	}
	if delResp.FreedCount != 3 || delResp.Quota.Used != 0 || delResp.Quota.Remaining != 4 {
		t.Fatalf("unexpected delete resp: %+v", delResp)
	}
	if _, err := svc.GetQuestionByIDForProfile(ctx, alphaID, customQ.QID); err == nil {
		t.Fatal("deleted custom question should no longer be readable")
	}
}

// TestQuizV2RenameCustomBank covers the rename contract: the new name is normalized onto one
// line, it is what Bootstrap and ListCustomBanks hand back afterwards, and every way of reaching
// a bank that is not the caller's own is refused — a shipped bank key, another profile's bank,
// and a key that does not exist.
//
// TestQuizV2RenameCustomBank 覆盖改名契约：新名字被压成一行，之后 Bootstrap 与 ListCustomBanks
// 返回的就是它；而每一种「碰到不属于自己的题库」的路径都被拒绝——随包发行的题库键、别人的题库、
// 以及不存在的键。
func TestQuizV2RenameCustomBank(t *testing.T) {
	env := qv2NewTestEnv(t)
	cfg := &config.BlogConfig{
		QuizBankPath:        env.bankPath,
		QuizUserDBPath:      env.userPath,
		QuizPassphrases:     []string{"alpha", "beta"},
		QuizCustomBankLimit: qv2IntPtr(20),
	}
	svc := NewQuizV2Service(cfg, "test-sign-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	alphaID := svc.ProfileIDForPassphrase("alpha")
	betaID := svc.ProfileIDForPassphrase("beta")

	prev, err := svc.PreviewCustomBank(ctx, alphaID, nil, dto.QuizCustomImportPreviewReq{
		Source:  "text",
		Name:    "待改名题库",
		RawText: "1. 改名测试题一？\nA. 甲\nB. 乙\n答案：A\n\n2. 改名测试题二？\nA. 甲\nB. 乙\n答案：B\n",
	})
	if err != nil {
		t.Fatalf("preview custom bank: %v", err)
	}
	commit, err := svc.CommitCustomBankImport(ctx, alphaID, dto.QuizCustomImportCommitReq{
		PreviewToken: prev.PreviewToken,
		Name:         "待改名题库",
	})
	if err != nil {
		t.Fatalf("commit custom bank: %v", err)
	}
	bankKey := commit.Bank.BankKey

	// 1. A name pasted out of a PDF arrives with tabs, newlines and runs of spaces; all of them
	// collapse onto one line, and the surrounding whitespace of the arguments is ignored too.
	//
	// 从 PDF 粘贴来的名字带着制表符、换行与连续空格；它们全部压成一行，参数首尾的空白也被忽略。
	const wantName = "改 名 后 的题库"
	resp, err := svc.RenameCustomBank(ctx, "  "+alphaID+"  ", " "+bankKey+" ", "  改 名\t后\n的题库  ")
	if err != nil {
		t.Fatalf("rename custom bank: %v", err)
	}
	if resp.Bank.Name != wantName {
		t.Fatalf("renamed name = %q, want %q", resp.Bank.Name, wantName)
	}
	if resp.Bank.BankKey != bankKey || !resp.Bank.IsCustom || resp.Bank.QuestionCount != commit.Bank.QuestionCount {
		t.Fatalf("rename response lost the bank's other fields: %+v", resp.Bank)
	}

	// 2. The new name is what the reader sees next: both the bootstrap payload and the dedicated
	// list carry it, and the quota is untouched by a rename.
	//
	// 新名字就是读者接下来看到的：bootstrap 载荷与专用列表都带着它，而改名不动配额。
	boot, err := svc.Bootstrap(ctx, alphaID)
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	seen := false
	for _, b := range boot.Banks {
		if b.BankKey == bankKey {
			seen = true
			if b.Name != wantName {
				t.Fatalf("bootstrap name = %q, want %q", b.Name, wantName)
			}
		}
	}
	if !seen {
		t.Fatalf("bootstrap no longer lists the renamed bank %s", bankKey)
	}
	list, err := svc.ListCustomBanks(ctx, alphaID)
	if err != nil {
		t.Fatalf("list custom banks: %v", err)
	}
	if len(list.Banks) != 1 || list.Banks[0].Name != wantName {
		t.Fatalf("list custom banks = %+v, want one bank named %q", list.Banks, wantName)
	}
	if list.Quota.Used != commit.Quota.Used {
		t.Fatalf("rename changed the quota: used %d, want %d", list.Quota.Used, commit.Quota.Used)
	}

	// 3. Refusals: blank, too long, a shipped bank, someone else's bank, an unknown custom key.
	// None of them may leave a partial write behind.
	//
	// 拒绝：空白、过长、随包题库、别人的题库、未知的自定义键。它们都不许留下半次写入。
	for _, c := range []struct {
		name      string
		profileID string
		bankKey   string
		newName   string
	}{
		{"blank name", alphaID, bankKey, " \t\r\n "},
		{"too long", alphaID, bankKey, strings.Repeat("牙", qv2CustomBankNameMaxRunes+1)},
		{"shipped bank", alphaID, "oral", "偷改官方"},
		{"unknown shipped bank", alphaID, "final", "偷改官方"},
		{"other profile", betaID, bankKey, "偷改别人的"},
		{"unknown custom key", alphaID, "c_0000000000", "无中生有"},
		{"missing profile", "", bankKey, "无主"},
	} {
		if _, err := svc.RenameCustomBank(ctx, c.profileID, c.bankKey, c.newName); err == nil {
			t.Fatalf("%s: expected an error, got nil", c.name)
		}
	}
	after, err := svc.ListCustomBanks(ctx, alphaID)
	if err != nil {
		t.Fatalf("list custom banks after refusals: %v", err)
	}
	if len(after.Banks) != 1 || after.Banks[0].Name != wantName {
		t.Fatalf("a refused rename changed the stored name: %+v", after.Banks)
	}

	// 4. The cap itself is inclusive: exactly eighty characters still fits the picker's row.
	//
	// 上限本身是闭区间：正好八十个字仍能放进选择器那一行。
	exact := strings.Repeat("牙", qv2CustomBankNameMaxRunes)
	if resp, err := svc.RenameCustomBank(ctx, alphaID, bankKey, exact); err != nil || resp.Bank.Name != exact {
		t.Fatalf("rename to exactly %d characters = %+v, err=%v", qv2CustomBankNameMaxRunes, resp, err)
	}
}

// ── 取消掌握 / 误点撤回 / 耗时封顶 / 软溢出下标 / 选项占位符 ──────────────────────────────

// qv2DailyStats reads one study day's aggregate straight out of the user database, so a test can
// assert what a retraction gave back without going through a chart endpoint.
//
// qv2DailyStats 直接从用户库读一个学习日的聚合，使测试无需绕道图表端点就能断言撤回退回了什么。
func qv2DailyStats(t *testing.T, svc *QuizV2Service, profileID, dayYmd string) (attempts, correct int, validMs int64) {
	t.Helper()
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	err = db.QueryRow(
		`SELECT attempts, correct_count, COALESCE(valid_elapsed_ms, 0)
		   FROM quiz_profile_daily_stats WHERE profile_id = ? AND day_ymd = ?`,
		profileID, dayYmd).Scan(&attempts, &correct, &validMs)
	if err != nil {
		t.Fatalf("read daily stats of %s: %v", dayYmd, err)
	}
	return attempts, correct, validMs
}

// qv2TodayYmd folds now into the profile's study day, so a test can name the row it expects.
//
// qv2TodayYmd 把此刻折算成该档案的学习日，使测试能指名它所期望的那一行。
func qv2TodayYmd(t *testing.T, svc *QuizV2Service, profileID string) string {
	t.Helper()
	prefs := svc.qv2ProfileSchedulePrefs(context.Background(), profileID)
	dayYmd, _, _ := qv2StudyDayBoundsInTZ(time.Now().Unix(), prefs.RefreshHour, prefs.Timezone)
	return dayYmd
}

// TestQuizV2UnmasterSubjectiveMastered pins the case the audit found: a subjective 掌握 is written as
// an ordinary answer row with grade 6, so the undo has to see it — and because that rating created
// the card, the retraction deletes the card instead of leaving a zero-stability ghost behind.
//
// TestQuizV2UnmasterSubjectiveMastered 钉住审计发现的那种情形：主观题的「掌握」写下的是一条 grade 6
// 的普通作答行，因此撤销必须看得见它——而那次自评正是创建卡片的那一次，所以撤回要删掉卡片，而不是
// 留下一张零稳定度的幽灵卡。
func TestQuizV2UnmasterSubjectiveMastered(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()
	dayYmd := qv2TodayYmd(t, svc, "p1")

	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q4", Rating: FSRSRatingMastered, ElapsedMs: 90000,
	}); err != nil {
		t.Fatalf("rate q4 mastered: %v", err)
	}
	log := qv2LastLog(t, svc, "p1", "q4")
	if log.Source != "answer" || log.Grade != GradeMastered {
		t.Fatalf("a subjective 掌握 must be an answer row with grade 6: %+v", log)
	}
	if card, err := svc.qv2LoadCard(ctx, "p1", "q4"); err != nil || !qv2CardExists(card) {
		t.Fatalf("the mastery must create a card: %+v, err=%v", card, err)
	}

	out, err := svc.AdjustSRS(ctx, "p1", dto.QuizSRSAdjustReq{QID: "q4", Action: "unmaster"})
	if err != nil {
		t.Fatalf("取消掌握: %v", err)
	}
	if !out.UnmasteredToPending {
		t.Fatal("a retracted subjective mastery must go back to pending self-rating")
	}
	if card, err := svc.qv2LoadCard(ctx, "p1", "q4"); err != nil || qv2CardExists(card) {
		t.Fatalf("the rating's card must be deleted, not zeroed: %+v, err=%v", card, err)
	}
	st, err := svc.qv2LoadState(ctx, "p1", "q4")
	if err != nil || st == nil {
		t.Fatalf("state: %+v, err=%v", st, err)
	}
	if st.AttemptCount != 0 || st.Status != QuizStatusUndone || st.IsWrongBook || st.LastCorrect {
		t.Fatalf("the question must look untouched again: %+v", st)
	}
	if attempts, correct, valid := qv2DailyStats(t, svc, "p1", dayYmd); attempts != 0 || correct != 0 || valid != 0 {
		t.Fatalf("daily stats after retraction = %d/%d/%d, want 0/0/0", attempts, correct, valid)
	}
	if logs, err := svc.qv2RecentReviewLogs(ctx, "p1", "q4", 5); err != nil || len(logs) != 0 {
		t.Fatalf("the retracted row must be deleted: %d rows, err=%v", len(logs), err)
	}

	// With an earlier answer still on record the retraction must return the question to *that*
	// answer's state instead of declaring it untouched.
	// 有更早的作答仍在记录中时，撤回必须把题目恢复到那次作答留下的状态，而不是宣称它未做。
	for i := 0; i < 2; i++ {
		if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
			QID: "q4", Rating: FSRSRatingGood, ElapsedMs: 90000,
		}); err != nil {
			t.Fatalf("rate q4 good (%d): %v", i, err)
		}
	}
	if _, err := svc.AdjustSRS(ctx, "p1", dto.QuizSRSAdjustReq{QID: "q4", Action: "unmaster"}); err != nil {
		t.Fatalf("取消掌握 with history: %v", err)
	}
	st, err = svc.qv2LoadState(ctx, "p1", "q4")
	if err != nil || st == nil {
		t.Fatalf("state after the second retraction: %+v, err=%v", st, err)
	}
	if st.AttemptCount != 1 || st.Status != QuizStatusMastered || !st.LastCorrect {
		t.Fatalf("the surviving answer must speak for the question: %+v", st)
	}
	if card, err := svc.qv2LoadCard(ctx, "p1", "q4"); err != nil || !qv2CardExists(card) {
		t.Fatalf("the earlier rating's card must be kept: %+v, err=%v", card, err)
	}
}

// TestQuizV2UnmasterReplaysAnswer pins "取消掌握" for an objective question: the answer survives,
// the graduation does not, and the card lands exactly where that answer had left it.
//
// TestQuizV2UnmasterReplaysAnswer 钉住客观题的「取消掌握」：作答保留、毕业撤销，卡片恰好落在那次
// 作答曾经留下的位置。
func TestQuizV2UnmasterReplaysAnswer(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	answer, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "A", ElapsedMs: 6000})
	if err != nil {
		t.Fatalf("answer q1: %v", err)
	}
	if _, err := svc.AdjustSRS(ctx, "p1", dto.QuizSRSAdjustReq{QID: "q1", Action: "master"}); err != nil {
		t.Fatalf("mark mastered: %v", err)
	}
	graduated, err := svc.qv2LoadCard(ctx, "p1", "q1")
	if err != nil {
		t.Fatalf("load graduated card: %v", err)
	}
	// The card carries the graduation in its schedule, not in graduated_reason: that column is a
	// request-scoped label and is deliberately not persisted.
	//
	// 卡片的毕业体现在它的排期上，而不是 graduated_reason：那一列是请求范围内的标签，刻意不落库。
	if graduated.Stability != fsrs5MaxS || graduated.Grade != GradeMastered {
		t.Fatalf("the card did not graduate: %+v", graduated)
	}

	reverted, err := svc.AdjustSRS(ctx, "p1", dto.QuizSRSAdjustReq{QID: "q1", Action: "unmaster"})
	if err != nil {
		t.Fatalf("取消掌握: %v", err)
	}
	if reverted.GraduatedReason != "" {
		t.Fatalf("取消掌握 must clear the graduation: %+v", reverted)
	}
	if reverted.UnmasteredToPending {
		t.Fatal("an objective question keeps its answer, so it is not pending a self-rating")
	}
	if reverted.Stability != answer.SRS.Stability || reverted.LastInterval != answer.SRS.LastInterval {
		t.Fatalf("the replay must land on the answer's own schedule: got S=%.2f I=%d, want S=%.2f I=%d",
			reverted.Stability, reverted.LastInterval, answer.SRS.Stability, answer.SRS.LastInterval)
	}

	st, err := svc.qv2LoadState(ctx, "p1", "q1")
	if err != nil || st == nil {
		t.Fatalf("state: %+v, err=%v", st, err)
	}
	if st.GraduatedReason != "" || st.DirectMasterCount != 0 {
		t.Fatalf("the state must stop claiming graduation: %+v", st)
	}
	if st.Status != QuizStatusMastered || st.IsWrongBook {
		t.Fatalf("a question answered right stays in the mastered bucket: %+v", st)
	}

	logs, err := svc.qv2RecentReviewLogs(ctx, "p1", "q1", 10)
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	if len(logs) != 3 {
		t.Fatalf("want the answer, the mastery and the replay, got %d rows", len(logs))
	}
	if logs[0].Source != "adjust" || logs[0].Flags&qv2FlagAdjustReplay == 0 || logs[0].Grade != GradeGood {
		t.Fatalf("the newest row must be a replay of the answer: %+v", logs[0])
	}
}

// TestQuizV2UnmasterRevertsSubjectiveRating pins the other unmaster shape: a subjective question
// whose own Good rating is the last thing that happened to it goes back to "pending self-rating",
// and everything that rating moved is rolled back with it.
//
// TestQuizV2UnmasterRevertsSubjectiveRating 钉住取消掌握的另一形态：一道「最后一次发生的事就是它
// 自己的 Good 自评」的主观题回到「待自评」，而那次自评推动过的一切随之回滚。
func TestQuizV2UnmasterRevertsSubjectiveRating(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()
	dayYmd := qv2TodayYmd(t, svc, "p1")

	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q4", Rating: FSRSRatingGood, ElapsedMs: 90000,
	}); err != nil {
		t.Fatalf("rate q4: %v", err)
	}
	rated, err := svc.qv2LoadState(ctx, "p1", "q4")
	if err != nil || rated == nil {
		t.Fatalf("state after rating: %+v, err=%v", rated, err)
	}
	if rated.Status != QuizStatusMastered || rated.AttemptCount != 1 {
		t.Fatalf("a Good self-rating must look mastered: %+v", rated)
	}
	if attempts, correct, _ := qv2DailyStats(t, svc, "p1", dayYmd); attempts != 1 || correct != 1 {
		t.Fatalf("daily stats after one rating = %d/%d, want 1/1", attempts, correct)
	}

	out, err := svc.AdjustSRS(ctx, "p1", dto.QuizSRSAdjustReq{QID: "q4", Action: "unmaster"})
	if err != nil {
		t.Fatalf("取消掌握: %v", err)
	}
	if !out.UnmasteredToPending {
		t.Fatal("a retracted self-rating puts the question back into pending self-rating")
	}
	if out.Stability != 0 || out.Reps != 0 {
		t.Fatalf("the card must go back to before the rating: %+v", out)
	}

	st, err := svc.qv2LoadState(ctx, "p1", "q4")
	if err != nil || st == nil {
		t.Fatalf("state after retraction: %+v, err=%v", st, err)
	}
	if st.Status != QuizStatusUndone || st.AttemptCount != 0 || st.IsWrongBook || st.LastCorrect {
		t.Fatalf("the question must look untouched again: %+v", st)
	}
	logs, err := svc.qv2RecentReviewLogs(ctx, "p1", "q4", 5)
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	if len(logs) != 0 {
		t.Fatalf("the retracted rating's row must be deleted, %d left", len(logs))
	}
	if attempts, correct, valid := qv2DailyStats(t, svc, "p1", dayYmd); attempts != 0 || correct != 0 || valid != 0 {
		t.Fatalf("daily stats after retraction = %d/%d/%d, want 0/0/0", attempts, correct, valid)
	}
}

// TestQuizV2UnmasterWithoutHistory pins the third shape: a card that is mastered but has no answer
// to replay is simply put back into the rotation one day out.
//
// TestQuizV2UnmasterWithoutHistory 钉住第三种形态：一张已掌握却没有作答可重放的卡片，被简单放回
// 轮转、一天后到期。
func TestQuizV2UnmasterWithoutHistory(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()
	now := time.Now().Unix()

	if err := svc.qv2SaveCard(ctx, "p1", "q3", FSRSCard{
		State: FSRSStateReview, Stability: fsrs5MaxS, Difficulty: 5, Reps: 4,
		DueAt: now + 3650*fsrsDaySeconds, LastReviewAt: now, LastInterval: 3650, AlgoVer: 2,
	}); err != nil {
		t.Fatalf("seed mastered card: %v", err)
	}
	if err := svc.qv2SaveState(ctx, "p1", dto.QuizUserStateDTO{
		QID: "q3", Status: QuizStatusMastered, AttemptCount: 2, DirectMasterCount: 1,
		GraduatedReason: "direct", UpdatedAt: now,
	}); err != nil {
		t.Fatalf("seed mastered state: %v", err)
	}

	out, err := svc.AdjustSRS(ctx, "p1", dto.QuizSRSAdjustReq{QID: "q3", Action: "unmaster"})
	if err != nil {
		t.Fatalf("取消掌握 without history: %v", err)
	}
	if out.State != FSRSStateReview || out.LastInterval != 1 {
		t.Fatalf("the card must come back one day out: %+v", out)
	}
	if out.Stability != qv2Round2(fsrs5W[2]) {
		t.Fatalf("stability = %v, want the FSRS-5 good-memory floor %.2f", out.Stability, fsrs5W[2])
	}
	if out.DueAt <= now || out.GraduatedReason != "" {
		t.Fatalf("the card must be due again and no longer graduated: %+v", out)
	}
	st, err := svc.qv2LoadState(ctx, "p1", "q3")
	if err != nil || st == nil {
		t.Fatalf("state: %+v, err=%v", st, err)
	}
	if st.GraduatedReason != "" || st.DirectMasterCount != 0 || st.Status == QuizStatusMastered {
		t.Fatalf("the state must leave the mastered bucket: %+v", st)
	}
}

// TestQuizV2DiagnosisOptionPlaceholders pins the placeholder protocol: bare option letters inside a
// diagnosis become {{OPT:X}}, and medical terms that merely contain a letter are left alone.
//
// TestQuizV2DiagnosisOptionPlaceholders 钉住占位符协议：诊断里裸写的选项字母变成 {{OPT:X}}，而只是
// 含有某个字母的医学名词保持原样。
func TestQuizV2DiagnosisOptionPlaceholders(t *testing.T) {
	q := &dto.QuizQuestionDTO{
		QID:    "q1",
		Answer: "E",
		Options: []dto.QuizOptionDTO{
			{Key: "A"}, {Key: "B"}, {Key: "C"}, {Key: "D"}, {Key: "E"},
		},
	}
	text := "本题正确项为 E 牙冠延长术，你选的是 C 龈切除（C 错）。\n" +
		"| 鉴别维度 | 你选的 C | 正确的 E |\n" +
		"**A. 牙釉质** 与 **B. 牙本质** 不同。\n" +
		"选 A 会漏诊；错选的 D 也常见。\n" +
		"维生素C 与 III类洞、B超、C型题、A组链球菌都不参与本题。\n"
	got := qv2CanonicalizeDiagnosisOptRefs(text, q)

	for _, want := range []string{"{{OPT:E}} 牙冠延长术", "{{OPT:C}} 龈切除", "（{{OPT:C}} 错）",
		"你选的 {{OPT:C}}", "正确的 {{OPT:E}}", "**{{OPT:A}}. 牙釉质**", "**{{OPT:B}}. 牙本质**",
		"选 {{OPT:A}}", "错选的 {{OPT:D}}"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	for _, keep := range []string{"维生素C", "III类洞", "B超", "C型题", "A组链球菌"} {
		if !strings.Contains(got, keep) {
			t.Fatalf("the medical term %q was rewritten away:\n%s", keep, got)
		}
	}
	if strings.Contains(got, "维生素{{OPT:C}}") || strings.Contains(got, "{{OPT:C}}型题") {
		t.Fatalf("a medical term was mistaken for an option reference:\n%s", got)
	}

	// An already-canonical text is not wrapped twice, and a multi-letter reference is wrapped
	// letter by letter so the client never has to split one placeholder.
	if idempotent := qv2CanonicalizeDiagnosisOptRefs(got, q); idempotent != got {
		t.Fatalf("canonicalising twice changed the text:\n%s\n%s", got, idempotent)
	}
	multi := qv2CanonicalizeDiagnosisOptRefs("（AB 均对）", q)
	if !strings.Contains(multi, "{{OPT:A}}{{OPT:B}}") {
		t.Fatalf("a multi-letter reference must be wrapped per letter: %q", multi)
	}

	// A letter that is not an option of this question is left exactly as written.
	two := &dto.QuizQuestionDTO{
		QID: "q3", Answer: "B",
		Options: []dto.QuizOptionDTO{{Key: "A"}, {Key: "B"}},
	}
	if got := qv2CanonicalizeDiagnosisOptRefs("（E 错）选 C", two); strings.Contains(got, "{{OPT:") {
		t.Fatalf("letters outside this question's options must be untouched: %q", got)
	}

	// The contract the model is given has to say so too, and the near-miss instruction must show
	// the placeholders rather than bare letters — the model repeats what it is shown.
	// 给模型的契约也必须这么说，而二选一惜败的指令必须展示占位符而不是裸字母——模型会照着写。
	if !strings.Contains(qv2AIDiagnosisSystem, "{{OPT:A}}") {
		t.Fatal("the diagnosis contract must carry the {{OPT:X}} placeholder rule")
	}
	nearMiss := buildQuestionAIDiagnosisPrompt(
		&dto.QuizQuestionDTO{QID: "q1", TypeStr: "单选题", Stem: "题干", QMode: 1,
			Options: []dto.QuizOptionDTO{{Key: "A"}, {Key: "B"}, {Key: "C"}}},
		&qv2DiagnosisAttempt{Grade: GradeAgain, UserChoice: "C"},
		qv2DiagnosisEvidence{IsTwoChoiceMiss: true, ConfusedChoice: "C", CorrectChoice: "A"},
	)
	if !strings.Contains(nearMiss, "{{OPT:C}} 与 {{OPT:A}}") {
		t.Fatalf("the near-miss hint must point with placeholders:\n%s", nearMiss)
	}
}

// TestQuizV2SoftOverflowAt pins the index the workbench prints its "one last shared case ahead"
// notice at: the first question of the crossing case cluster, never the top of the queue.
//
// TestQuizV2SoftOverflowAt 钉住工作台打印「接下来是最后一套共用病例」所用的下标：越界病例的第一道题，
// 而不是队列开头。
func TestQuizV2SoftOverflowAt(t *testing.T) {
	svc := qv2M9Service(t)
	ctx := context.Background()

	// dailyNew=5 but a05 opens the g-atomic group, so the group is completed to six questions.
	// dailyNew=5，而 a05 开启 g-atomic 题组，因此题组被收齐到六道题。
	plan, err := svc.UpsertPlan(ctx, "soft", dto.QuizPlanUpsertReq{
		Name: "收尾病例", Scope: dto.QuizPlanScope{Subjects: []string{"m9:s:S1"}},
		DailyNew: 5, BatchSize: 5, SetActive: true,
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}
	queue, err := svc.GetPlanQueueByKind(ctx, "soft", plan.PlanID, qv2QueueKindNew)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if !queue.SoftOverflow || queue.NewCount != 6 {
		t.Fatalf("queue = %d questions, softOverflow=%v, want 6/true", queue.NewCount, queue.SoftOverflow)
	}
	if queue.SoftOverflowAt != 4 {
		t.Fatalf("softOverflowAt = %d, want 4 (a05 opens the crossing case)", queue.SoftOverflowAt)
	}
	if queue.Questions[queue.SoftOverflowAt].QID != "a05" {
		t.Fatalf("softOverflowAt points at %q, want a05", queue.Questions[queue.SoftOverflowAt].QID)
	}

	// A quota that lands exactly on the group's last member does not overflow, so the field stays 0
	// and the workbench never reads it.
	// 配额正好落在题组最后一名成员上不算溢出，因此该字段保持 0，工作台也不会去读它。
	exact, err := svc.UpsertPlan(ctx, "exact", dto.QuizPlanUpsertReq{
		Name: "恰好计划", Scope: dto.QuizPlanScope{Subjects: []string{"m9:s:S1"}},
		DailyNew: 6, BatchSize: 5, SetActive: true,
	})
	if err != nil {
		t.Fatalf("upsert exact plan: %v", err)
	}
	exactQueue, err := svc.GetPlanQueueByKind(ctx, "exact", exact.PlanID, qv2QueueKindNew)
	if err != nil {
		t.Fatalf("exact queue: %v", err)
	}
	if exactQueue.SoftOverflow || exactQueue.SoftOverflowAt != 0 {
		t.Fatalf("a queue that lands exactly on the quota = overflow %v at %d, want false/0",
			exactQueue.SoftOverflow, exactQueue.SoftOverflowAt)
	}
}

// TestQuizV2MisclickRetractsWrongAnswer pins the whole retraction: the card, the state, the review
// log, the day's statistics and the plan's log all give back what the wrong answer took, and the
// misclick counter is the only thing that grows.
//
// TestQuizV2MisclickRetractsWrongAnswer 钉住整条撤回链：卡片、状态、复习日志、当日统计与计划日志都
// 退回那次错答取走的东西，而只有误点计数会增长。
func TestQuizV2MisclickRetractsWrongAnswer(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()
	dayYmd := qv2TodayYmd(t, svc, "p1")

	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name:  "误点计划",
		Scope: dto.QuizPlanScope{Banks: []string{"oral"}},
		// SkipTomorrowOnFirstRight would promote a first correct answer to Easy, which would hide
		// the retraction behind a different grade.
		// SkipTomorrowOnFirstRight 会把首次答对提升为 Easy，那会让撤回藏在一个不同的评分后面。
		DailyNew: 20, DailyReview: 20, SetActive: true,
		SkipTomorrowOnFirstRight: qv2BoolPtr(false),
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}
	answered, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "B", ElapsedMs: 8000, PlanID: plan.PlanID, AttemptID: "att-wrong-1",
	})
	if err != nil {
		t.Fatalf("wrong answer: %v", err)
	}
	if answered.Correct {
		t.Fatal("q1's answer is A, so picking B must be wrong")
	}
	if attempts, _, _ := qv2DailyStats(t, svc, "p1", dayYmd); attempts != 1 {
		t.Fatalf("daily attempts after one answer = %d, want 1", attempts)
	}

	out, err := svc.UndoWrongAttempt(ctx, "p1", dto.QuizMisclickReq{
		QID: "q1", AttemptID: "att-wrong-1", PlanID: plan.PlanID,
	})
	if err != nil {
		t.Fatalf("misclick: %v", err)
	}
	if !out.Reverted {
		t.Fatal("the newest answer is a wrong one, so it must be retracted")
	}
	if out.SRS != nil {
		t.Fatalf("that answer created the card, so the retraction removes it: %+v", out.SRS)
	}
	if out.UserState.MisclickCount != 1 {
		t.Fatalf("misclick count = %d, want 1", out.UserState.MisclickCount)
	}
	if out.UserState.AttemptCount != 0 || out.UserState.WrongCount != 0 {
		t.Fatalf("the answer's counters must be given back: %+v", out.UserState)
	}
	if out.UserState.Status != QuizStatusUndone || out.UserState.IsWrongBook || out.UserState.LastCorrect {
		t.Fatalf("the question must look untouched again: %+v", out.UserState)
	}
	if card, err := svc.qv2LoadCard(ctx, "p1", "q1"); err != nil || qv2CardExists(card) {
		t.Fatalf("the card must be gone: %+v, err=%v", card, err)
	}
	logs, err := svc.qv2RecentReviewLogs(ctx, "p1", "q1", 5)
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	if len(logs) != 0 {
		t.Fatalf("the retracted row must be deleted, %d left", len(logs))
	}
	if attempts, correct, valid := qv2DailyStats(t, svc, "p1", dayYmd); attempts != 0 || correct != 0 || valid != 0 {
		t.Fatalf("daily stats after retraction = %d/%d/%d, want 0/0/0", attempts, correct, valid)
	}
	if planDTO, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, qv2QueueKindNew); err != nil {
		t.Fatalf("plan after retraction: %v", err)
	} else if planDTO.Plan.TodayNewDone != 0 {
		t.Fatalf("the plan's new-done counter must be given back: %d", planDTO.Plan.TodayNewDone)
	}

	// A second click finds nothing to retract, and a correct answer is never retracted.
	// 再点一次找不到可撤回的东西，而答对的作答永远不会被撤回。
	again, err := svc.UndoWrongAttempt(ctx, "p1", dto.QuizMisclickReq{QID: "q1"})
	if err != nil {
		t.Fatalf("second misclick: %v", err)
	}
	if again.Reverted {
		t.Fatal("there is no answer left to retract")
	}
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "A", ElapsedMs: 6000, PlanID: plan.PlanID, AttemptID: "att-right",
	}); err != nil {
		t.Fatalf("correct answer: %v", err)
	}
	right, err := svc.UndoWrongAttempt(ctx, "p1", dto.QuizMisclickReq{QID: "q1", PlanID: plan.PlanID})
	if err != nil {
		t.Fatalf("misclick on a correct answer: %v", err)
	}
	if right.Reverted {
		t.Fatal("a correct answer is not a mis-click")
	}
	if right.SRS == nil || right.SRS.Reps == 0 {
		t.Fatalf("a refused retraction must still report the live card: %+v", right.SRS)
	}

	// A retraction on a card that already existed restores its before-snapshot instead of deleting
	// it, and gives the lapse it had counted back.
	// 已有卡片上的撤回恢复它的前置快照而不是删除它，并把那一次遗忘计数退回去。
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q5", Choice: "A", ElapsedMs: 6000, PlanID: plan.PlanID,
	}); err != nil {
		t.Fatalf("first wrong answer on q5: %v", err)
	}
	beforeSecond, err := svc.qv2LoadCard(ctx, "p1", "q5")
	if err != nil {
		t.Fatalf("card after first wrong answer: %v", err)
	}
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q5", Choice: "A", ElapsedMs: 6000, PlanID: plan.PlanID, AttemptID: "att-wrong-2",
	}); err != nil {
		t.Fatalf("second wrong answer on q5: %v", err)
	}
	second, err := svc.UndoWrongAttempt(ctx, "p1", dto.QuizMisclickReq{
		QID: "q5", AttemptID: "att-wrong-2", PlanID: plan.PlanID,
	})
	if err != nil {
		t.Fatalf("misclick on q5: %v", err)
	}
	if !second.Reverted || second.SRS == nil {
		t.Fatalf("the second answer must be retracted and the card kept: %+v", second)
	}
	if second.SRS.Stability != qv2Round2(beforeSecond.Stability) {
		t.Fatalf("the card must go back to its before-snapshot: S=%v, want %v",
			second.SRS.Stability, qv2Round2(beforeSecond.Stability))
	}
	if second.SRS.Lapses != beforeSecond.Lapses {
		t.Fatalf("the retracted lapse must be given back: lapses=%d, want %d",
			second.SRS.Lapses, beforeSecond.Lapses)
	}
	if second.UserState.AttemptCount != 1 || second.UserState.MisclickCount != 1 {
		t.Fatalf("state after the second retraction = %+v", second.UserState)
	}
}

// TestQuizV2ElapsedCapPerQuestionType pins the server-side ceiling: a single choice may claim two
// minutes, a 名词解释 three, and a capped sample is marked so no statistic ever averages it in.
//
// TestQuizV2ElapsedCapPerQuestionType 钉住服务端上限：单选题最多声称两分钟、名词解释三分钟，而
// 被封顶的样本会被打上标记，使任何统计都不会把它平均进去。
func TestQuizV2ElapsedCapPerQuestionType(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	for _, c := range []struct {
		typeStr string
		want    int64
	}{
		{"论述题", qv2ElapsedCapEssayMs},
		{"病例分析", qv2ElapsedCapEssayMs},
		{"病史采集", qv2ElapsedCapEssayMs},
		{"简答题", qv2ElapsedCapShortMs},
		{"名词解释", qv2ElapsedCapTermMs},
		{"A3型题", qv2ElapsedCapCaseMs},
		{"A4型题", qv2ElapsedCapCaseMs},
		{"单选题", qv2ElapsedCapDefaultMs},
		{"多选题", qv2ElapsedCapDefaultMs},
		{"不定项选择题", qv2ElapsedCapDefaultMs},
		{"判断题", qv2ElapsedCapDefaultMs},
		{"B型题", qv2ElapsedCapDefaultMs},
		{"C型题", qv2ElapsedCapDefaultMs},
		{"填空题", qv2ElapsedCapDefaultMs},
	} {
		if got := qv2MaxElapsedMsForType(&qv2QuestionRow{TypeStr: c.typeStr}); got != c.want {
			t.Fatalf("%s ceiling = %d, want %d", c.typeStr, got, c.want)
		}
	}
	if got := qv2MaxElapsedMsForType(nil); got != qv2ElapsedCapDefaultMs {
		t.Fatalf("a nil question must fall back to the default ceiling, got %d", got)
	}

	// A quarter of an hour on a single choice is stored as two minutes, and the row says why.
	// 单选题上的十五分钟被存成两分钟，而日志行说明了原因。
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "A", ElapsedMs: 900000,
	}); err != nil {
		t.Fatalf("answer q1: %v", err)
	}
	capped := qv2LastLog(t, svc, "p1", "q1")
	if capped.ElapsedMs != qv2ElapsedCapDefaultMs {
		t.Fatalf("stored elapsed = %d, want the %d ceiling", capped.ElapsedMs, qv2ElapsedCapDefaultMs)
	}
	if capped.Flags&qv2FlagElapsedCapped == 0 {
		t.Fatalf("the row must be marked as capped: %+v", capped)
	}
	if !strings.Contains(qv2FlagsLabel(capped.Flags), "elapsed_capped") {
		t.Fatalf("the flag must render: %q", qv2FlagsLabel(capped.Flags))
	}
	if qv2ForecastFlagMask&qv2FlagElapsedCapped == 0 {
		t.Fatal("a capped sample must be disqualified from the time-cost statistics")
	}

	// A 名词解释 gets its own, larger ceiling.
	// 名词解释有它自己更大的一条上限。
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q4", Rating: FSRSRatingGood, ElapsedMs: 900000,
	}); err != nil {
		t.Fatalf("rate q4: %v", err)
	}
	if got := qv2LastLog(t, svc, "p1", "q4").ElapsedMs; got != qv2ElapsedCapTermMs {
		t.Fatalf("名词解释 stored elapsed = %d, want %d", got, qv2ElapsedCapTermMs)
	}

	// One honest answer is all the reading-speed history may see: the two capped rows are dropped.
	// 阅读速度历史只该看到一个诚实的作答：两条被封顶的行被丢掉。
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q2", Choice: "AB", ElapsedMs: 8000,
	}); err != nil {
		t.Fatalf("answer q2: %v", err)
	}
	history, err := svc.qv2PlainTextTauHistory(ctx, "p1")
	if err != nil {
		t.Fatalf("tau history: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("tau history holds %d samples, want only the uncapped answer", len(history))
	}

	// The prompt tells the model the number is a ceiling, not a reading.
	// Prompt 会告诉模型那个数字是上限而不是读数。
	q, err := svc.GetQuestionByID(ctx, "q1")
	if err != nil {
		t.Fatalf("question q1: %v", err)
	}
	prompt := buildQuestionAIDiagnosisPrompt(q, &qv2DiagnosisAttempt{
		Grade: GradeAgain, UserChoice: "B", ElapsedMs: qv2ElapsedCapDefaultMs,
		Flags: qv2FlagElapsedCapped,
	}, qv2DiagnosisEvidence{})
	if !strings.Contains(prompt, "已触发该题型超时封顶") {
		t.Fatalf("a capped answer must be annotated in the prompt:\n%s", prompt)
	}
}

// qv2TestInt64 is the pointer helper the plan tests use for the nullable deadline field (#9).
//
// qv2TestInt64 是计划测试为可空截止日字段（#9）使用的指针辅助函数。
func qv2TestInt64(v int64) *int64 { return &v }

// ── Wave 1A tests ────────────────────────────────────────────────────────────────────────

// TestQuizV2IdempotentReplay is Ops-1: the same attempt id submitted twice is answered from the
// first row, never graded a second time and never counted twice.
//
// TestQuizV2IdempotentReplay 是 Ops-1：同一个 attempt id 提交两次时由第一行回答，绝不重新判分，也绝不
// 重复计数。
func TestQuizV2IdempotentReplay(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	first, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "A", AttemptID: "att-1"})
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	if first.Replay {
		t.Fatal("the first submission must not be marked as a replay")
	}
	second, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "B", AttemptID: "att-1"})
	if err != nil {
		t.Fatalf("replay submit: %v", err)
	}
	if !second.Replay {
		t.Fatalf("the second submission must be a replay: %+v", second)
	}
	if second.Correct != first.Correct || second.UserState.AttemptCount != first.UserState.AttemptCount {
		t.Fatalf("replay must return the original verdict and state: first=%+v second=%+v", first, second)
	}
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	var logs int
	if err := db.QueryRow(`SELECT COUNT(*) FROM quiz_review_log WHERE profile_id = 'p1' AND qid = 'q1'`).Scan(&logs); err != nil {
		t.Fatalf("count logs: %v", err)
	}
	if logs != 1 {
		t.Fatalf("one attempt must produce exactly one row, got %d", logs)
	}
}

// TestQuizV2RetractAnswerRestoresSnapshot is Ops-1 + #12: retraction marks the row retracted instead
// of deleting it, and restores the card, the user state and the day's aggregates.
//
// TestQuizV2RetractAnswerRestoresSnapshot 是 Ops-1 + #12：撤回把行标记为已撤回而不是删除，并还原卡片、
// 用户态与当日聚合。
func TestQuizV2RetractAnswerRestoresSnapshot(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "retract-plan", Scope: dto.QuizPlanScope{Banks: []string{"kaoyan"}},
		DailyNew: 10, DailyReview: 10, SetActive: true,
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}
	first, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "A", AttemptID: "att-retract", PlanID: plan.PlanID,
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if !first.Correct {
		t.Fatalf("q1 with choice A should be correct: %+v", first)
	}
	out, err := svc.RetractAnswer(ctx, "p1", dto.QuizRetractReq{
		QID: "q1", AttemptID: "att-retract", Reason: "misclick", PlanID: plan.PlanID,
	})
	if err != nil {
		t.Fatalf("retract: %v", err)
	}
	if !out.OK || !out.Reverted {
		t.Fatalf("retract must succeed: %+v", out)
	}
	if out.RestoredUserState.AttemptCount != 0 {
		t.Fatalf("attempt count must be restored to 0, got %d", out.RestoredUserState.AttemptCount)
	}
	if out.RestoredSRS != nil {
		t.Fatalf("a card created by the retracted answer must be deleted: %+v", out.RestoredSRS)
	}
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	var retracted, rows int
	if err := db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(retracted), 0) FROM quiz_review_log
		WHERE profile_id = 'p1' AND qid = 'q1'`).Scan(&rows, &retracted); err != nil {
		t.Fatalf("count logs: %v", err)
	}
	if rows != 1 || retracted != 1 {
		t.Fatalf("the row must stay and be marked retracted: rows=%d retracted=%d", rows, retracted)
	}
	if out.DailyStats == nil || out.DailyStats.ProfileTodayUniqueDone != 0 {
		t.Fatalf("retracted answer must leave the daily unique count: %+v", out.DailyStats)
	}
	// A second retraction of the same attempt is a no-op.
	again, err := svc.RetractAnswer(ctx, "p1", dto.QuizRetractReq{QID: "q1", AttemptID: "att-retract"})
	if err != nil {
		t.Fatalf("second retract: %v", err)
	}
	if again.OK {
		t.Fatalf("already-retracted attempt must not retract twice: %+v", again)
	}
}

// TestQuizV2WeeklySmartArithmeticMeanNoZero pins #14: below ten calendar days the weekday average is
// an unconditional arithmetic mean, so a weekday whose only active days are heavy reads as heavy
// instead of being trimmed to zero; and the schedule stays locked below 21 study days.
//
// TestQuizV2WeeklySmartArithmeticMeanNoZero 固定 #14：十个日历日以下星期几平均值是无条件算术均值，因此
// 只有重学习日的星期几读作重，而不是被截尾成零；课表在 21 个学习日以下保持锁定。
func TestQuizV2WeeklySmartArithmeticMeanNoZero(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	// Five active days, all on today's weekday, 60 minutes each. cal_d is 8 (< 10).
	now := time.Now().Unix()
	todayYmd, _, _ := qv2StudyDayBoundsInTZ(now, 4, "UTC")
	today, _ := time.ParseInLocation("2006-01-02", todayYmd, time.UTC)
	weekday := int(today.Weekday())
	for i := 1; i <= 5; i++ {
		day := today.AddDate(0, 0, -7*i).Format("2006-01-02")
		qv2SeedDailyStats(t, svc, "p1", day, 10, 8, 60*60*1000)
		light := today.AddDate(0, 0, -7*i-1).Format("2006-01-02")
		qv2SeedDailyStats(t, svc, "p1", light, 10, 8, 10*60*1000)
	}
	stats, err := svc.qv2WeeklySmartStatsOf(ctx, "p1", now, now+86400, 4, "UTC")
	if err != nil {
		t.Fatalf("weekly stats: %v", err)
	}
	averages := qv2WeekdayAverages(stats)
	if averages[weekday] <= 0 {
		t.Fatalf("a weekday with five heavy active days must not average to zero: %v (weekday=%d)", averages, weekday)
	}
	// Under-observed weekdays inherit the observed mean, exactly as qv2WeeklySmartWeights does.
	//
	// 观测不足的星期几继承已观测均值，与 qv2WeeklySmartWeights 完全一致。
	filled := make([]float64, 7)
	fallback := averages[weekday]
	for i := 0; i < 7; i++ {
		if averages[i] > 0 {
			filled[i] = averages[i]
		} else {
			filled[i] = fallback
		}
	}
	weights := qv2NormalizeWeeklyWeights(filled)
	sum := 0.0
	for _, w := range weights {
		sum += w
	}
	if math.Abs(sum-7.0) > 1e-9 {
		t.Fatalf("normalised weights must sum to 7.0, got %v", sum)
	}
	if weights[weekday] <= 1.0 {
		t.Fatalf("the heavy weekday must outweigh the even split: %v", weights)
	}
	// Cold start: five active days is below the 21-day gate.
	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "weekly-plan", Scope: dto.QuizPlanScope{Banks: []string{"kaoyan"}},
		DailyNew: 20, DailyReview: 20, WeeklySmartEnabled: qv2TestBool(true),
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}
	smart, err := svc.GetPlanWeeklySmart(ctx, "p1", plan.PlanID)
	if err != nil {
		t.Fatalf("weekly smart: %v", err)
	}
	if smart.Unlocked {
		t.Fatalf("five active days must not unlock the seven-day schedule: %+v", smart)
	}
}

// TestQuizV2UnlimitedBatchPoolAndPlanIsolation pins #8: the batch count is isolated by plan id, and
// the batch is complete once its target is met or the pool is exhausted with no active flashback.
//
// TestQuizV2UnlimitedBatchPoolAndPlanIsolation 固定 #8：批次计数按计划 id 隔离，而批次在目标达成或范围
// 取尽且无活跃回闪时判为完结。
func TestQuizV2UnlimitedBatchPoolAndPlanIsolation(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	planA, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "unlimited-a", Scope: dto.QuizPlanScope{Banks: []string{"kaoyan"}},
		QuotaMode: qv2QuotaModeUnlimited, BatchTarget: 1, DailyReview: 10,
	})
	if err != nil {
		t.Fatalf("upsert A: %v", err)
	}
	planB, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "unlimited-b", Scope: dto.QuizPlanScope{Banks: []string{"kaoyan"}},
		QuotaMode: qv2QuotaModeUnlimited, BatchTarget: 1, DailyReview: 10,
	})
	if err != nil {
		t.Fatalf("upsert B: %v", err)
	}
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "A", PlanID: planA.PlanID,
	}); err != nil {
		t.Fatalf("submit for A: %v", err)
	}
	// Plan B must not see plan A's batch progress.
	doneA, err := svc.qv2BatchDone(ctx, "p1", planA.PlanID, 1)
	if err != nil || doneA != 1 {
		t.Fatalf("plan A batch done = %d err=%v, want 1", doneA, err)
	}
	doneB, err := svc.qv2BatchDone(ctx, "p1", planB.PlanID, 1)
	if err != nil || doneB != 0 {
		t.Fatalf("plan B must be isolated from plan A: done=%d err=%v", doneB, err)
	}
	queue, err := svc.GetPlanQueueByKind(ctx, "p1", planA.PlanID, qv2QueueKindAll)
	if err != nil {
		t.Fatalf("queue A: %v", err)
	}
	if !queue.Plan.BatchComplete || queue.Plan.BatchDone != 1 {
		t.Fatalf("plan A's batch must be complete at target 1: %+v", queue.Plan)
	}
	next, err := svc.NextUnlimitedBatch(ctx, "p1", planA.PlanID)
	if err != nil {
		t.Fatalf("next batch: %v", err)
	}
	if next.UnlimitedBatchSeq != 2 {
		t.Fatalf("batch sequence must advance to 2, got %d", next.UnlimitedBatchSeq)
	}
}

// TestQuizV2UndoPresetSubjects pins #10: a start point that moves back restores only the questions the
// preset rule had graduated, and never touches a real answer.
//
// TestQuizV2UndoPresetSubjects 固定 #10：回退的起始点只还原预置规则毕业的题，绝不碰真实作答。
func TestQuizV2UndoPresetSubjects(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "preset-plan", Scope: dto.QuizPlanScope{Banks: []string{"oral"}},
		DailyNew: 10, DailyReview: 10, DrawMode: qv2DrawModeOrder,
		StartPoints:  map[string]string{"S1": "q3"},
		BeforeAction: "master",
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}
	if plan.PresetMasteredCount == 0 {
		t.Fatalf("the preset rule must have graduated the earlier questions: %+v", plan)
	}
	// Move the point back to q1 and undo subject 63: q1's predecessors are restored.
	moved, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		PlanID: plan.PlanID, Name: "preset-plan",
		Scope:    dto.QuizPlanScope{Banks: []string{"oral"}},
		DailyNew: 10, DailyReview: 10, DrawMode: qv2DrawModeOrder,
		StartPoints: map[string]string{"S1": "q1"}, UndoPresetSubjects: []string{"S1"},
	})
	if err != nil {
		t.Fatalf("move start point: %v", err)
	}
	if moved.PresetMasteredCount >= plan.PresetMasteredCount {
		t.Fatalf("moving the point back must restore preset rows: before=%d after=%d",
			plan.PresetMasteredCount, moved.PresetMasteredCount)
	}

	// Clearing the subject's start point completely must also restore every preset row: an empty
	// qid means "nothing precedes it", so the new-before set is empty and the whole old-before set
	// is restored (#10).
	//
	// 彻底清空某科的起始点也必须全数还原之前的预置行：空 qid 意味着「它之前没有题」，因此新前置集合为空，
	// 整个旧前置集合都会被还原（#10）。
	cleared, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		PlanID: plan.PlanID, Name: "preset-plan",
		Scope:    dto.QuizPlanScope{Banks: []string{"oral"}},
		DailyNew: 10, DailyReview: 10, DrawMode: qv2DrawModeOrder,
		StartPoints: map[string]string{"S1": "q3"}, BeforeAction: "master",
	})
	if err != nil {
		t.Fatalf("re-arm preset: %v", err)
	}
	if cleared.PresetMasteredCount == 0 {
		t.Fatalf("re-armed preset must graduate earlier questions: %+v", cleared)
	}
	empty, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		PlanID: plan.PlanID, Name: "preset-plan",
		Scope:    dto.QuizPlanScope{Banks: []string{"oral"}},
		DailyNew: 10, DailyReview: 10, DrawMode: qv2DrawModeOrder,
		StartPoints: map[string]string{}, UndoPresetSubjects: []string{"S1"},
	})
	if err != nil {
		t.Fatalf("clear start point: %v", err)
	}
	if empty.PresetMasteredCount != 0 {
		t.Fatalf("clearing the start point must restore every preset row, got %d", empty.PresetMasteredCount)
	}
}

// TestQuizV2BackpressureExcludesDeadlineAndUnlimited pins #13's two exclusions and the 80% boundary.
//
// TestQuizV2BackpressureExcludesDeadlineAndUnlimited 固定 #13 的两个排除项与 80% 边界。
func TestQuizV2BackpressureExcludesDeadlineAndUnlimited(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	deadline, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "deadline-plan", Scope: dto.QuizPlanScope{Banks: []string{"kaoyan"}},
		DailyNew: 20, DailyReview: 20, QuotaMode: qv2QuotaModeDeadline,
		DeadlineAt: qv2TestInt64(time.Now().Unix() + 10*fsrsDaySeconds),
	})
	if err != nil {
		t.Fatalf("upsert deadline: %v", err)
	}
	unlimited, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "unlimited-plan", Scope: dto.QuizPlanScope{Banks: []string{"kaoyan"}},
		QuotaMode: qv2QuotaModeUnlimited, BatchTarget: 5,
	})
	if err != nil {
		t.Fatalf("upsert unlimited: %v", err)
	}
	fixed, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "fixed-plan", Scope: dto.QuizPlanScope{Banks: []string{"kaoyan"}},
		DailyNew: 20, DailyReview: 20,
	})
	if err != nil {
		t.Fatalf("upsert fixed: %v", err)
	}
	now := time.Now().Unix()
	db, derr := svc.writeDB()
	if derr != nil {
		t.Fatalf("user db: %v", derr)
	}
	if _, derr := db.Exec(`UPDATE quiz_plans SET created_at = ? WHERE profile_id = 'p1'`, now-30*fsrsDaySeconds); derr != nil {
		t.Fatalf("rewind plan created_at: %v", derr)
	}
	prefs := svc.qv2ProfileSchedulePrefs(ctx, "p1")
	todayYmd, _, _ := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)
	today, _ := time.ParseInLocation("2006-01-02", todayYmd, qv2LoadLocation(prefs.Timezone))
	for i := 1; i <= 3; i++ {
		day := today.AddDate(0, 0, -i).Format("2006-01-02")
		qv2SeedPlanDailyLog(t, svc, "p1", fixed.PlanID, day, 5, 0) // 5 of 20 = 25% < 80%
	}
	for _, p := range []string{deadline.PlanID, unlimited.PlanID} {
		row, err := svc.qv2LoadPlanRow(ctx, "p1", p)
		if err != nil || row == nil {
			t.Fatalf("load plan %s: %v", p, err)
		}
		streak, err := svc.qv2BackpressureStreak(ctx, "p1", *row, now)
		if err != nil {
			t.Fatalf("streak %s: %v", p, err)
		}
		if streak != 0 {
			t.Fatalf("plan %s must be excluded from #13, got streak %d", p, streak)
		}
	}
	bp, err := svc.GetPlanBackpressure(ctx, "p1", fixed.PlanID)
	if err != nil {
		t.Fatalf("get backpressure: %v", err)
	}
	if bp.ConsecutiveDays < 3 || !bp.Active {
		t.Fatalf("three missed days must activate the warning: %+v", bp)
	}
	dismissed, err := svc.TriggerPlanBackpressure(ctx, "p1", fixed.PlanID, dto.QuizBackpressureTriggerReq{Dismiss: true})
	if err != nil {
		t.Fatalf("dismiss: %v", err)
	}
	if dismissed.DismissedAt == 0 {
		t.Fatalf("dismissal must record its moment: %+v", dismissed)
	}
	after, err := svc.GetPlanBackpressure(ctx, "p1", fixed.PlanID)
	if err != nil {
		t.Fatalf("get after dismiss: %v", err)
	}
	if after.Active {
		t.Fatalf("a dismissed warning must be inactive for seven days: %+v", after)
	}
}

// TestQuizV2DailyStatsUniqueDedup pins #15: answering one question twice counts once.
//
// TestQuizV2DailyStatsUniqueDedup 固定 #15：同一道题答两次只算一次。
func TestQuizV2DailyStatsUniqueDedup(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{QID: "q1", Choice: "A"}); err != nil {
			t.Fatalf("submit %d: %v", i+1, err)
		}
	}
	prefs := svc.qv2ProfileSchedulePrefs(ctx, "p1")
	summary := svc.qv2DailyStatsSummary(ctx, "p1", "", time.Now().Unix(), prefs.RefreshHour, prefs.Timezone)
	if summary.ProfileTodayUniqueDone != 1 {
		t.Fatalf("two answers on one question must count once, got %d", summary.ProfileTodayUniqueDone)
	}
	if summary.ProfileTodayDone != 2 {
		t.Fatalf("the raw count must still be 2, got %d", summary.ProfileTodayDone)
	}
}

// TestQuizV2OwnerPassphraseAndFeedback pins #2: an owner passphrase authenticates as an owner without
// entering AllQuizPassphrases (so the cookie signing key cannot move), and private banks are refused
// by the feedback inbox.
//
// TestQuizV2OwnerPassphraseAndFeedback 固定 #2：站主口令以站主身份认证而不进入 AllQuizPassphrases（因此
// Cookie 签名密钥不会移动），且反馈收件箱拒绝私有题库。
func TestQuizV2OwnerPassphraseAndFeedback(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t, "reader-pass")
	svc.cfg.QuizOwnerPassphrases = []string{"owner-pass"}

	if got := svc.cfg.AllQuizPassphrases(); len(got) != 1 || got[0] != "reader-pass" {
		t.Fatalf("owner passphrase must not enter AllQuizPassphrases: %v", got)
	}
	if svc.qv2SigningKey() == "owner-pass" {
		t.Fatalf("the cookie signing key must never become the owner passphrase")
	}
	ownerProfile, ok := svc.VerifyPassphrase("owner-pass")
	if !ok {
		t.Fatal("the owner passphrase must authenticate")
	}
	if !svc.IsOwnerProfile(ownerProfile) {
		t.Fatal("the owner passphrase profile must be recognised as owner")
	}
	readerProfile, ok := svc.VerifyPassphrase("reader-pass")
	if !ok || svc.IsOwnerProfile(readerProfile) {
		t.Fatal("a reader profile must never be an owner")
	}
	ctx := context.Background()
	if _, err := svc.SubmitFeedback(ctx, readerProfile, dto.QuizFeedbackReq{
		QID: "c_abc:1", BankID: "c_abc", Category: "wrong_answer",
	}); err == nil {
		t.Fatal("feedback for a private bank must be refused")
	}
	if _, err := svc.ListFeedback(ctx, readerProfile, "admin", "", 10); err == nil {
		t.Fatal("a reader must not read the admin inbox")
	}
	if _, err := svc.SubmitFeedback(ctx, readerProfile, dto.QuizFeedbackReq{
		QID: "q1", Category: "wrong_answer", Detail: "answer looks off",
	}); err != nil {
		t.Fatalf("feedback for a system question: %v", err)
	}
	inbox, err := svc.ListFeedback(ctx, ownerProfile, "admin", "", 10)
	if err != nil {
		t.Fatalf("owner inbox: %v", err)
	}
	if len(inbox.Items) != 1 {
		t.Fatalf("owner inbox must see the report, got %d", len(inbox.Items))
	}
}

// qv2TestBool is a small pointer helper for the boolean plan fields.
//
// qv2TestBool 是计划布尔字段的小指针辅助函数。
func qv2TestBool(v bool) *bool { return &v }

// ── Draw-mode cursor continuity (#10) ────────────────────────────────────────────────────

// qv2SeedBigSubject inserts n questions into one dedicated subject and chapter, so a draw-mode scan
// can cross the 500-row batch boundary inside a single subject.
//
// qv2SeedBigSubject 往一个专用学科与章节插入 n 道题，使抽题模式的一次扫描能在同一个学科内跨过 500 行的
// 批次边界。
func qv2SeedBigSubject(t *testing.T, env *qv2TestEnv, subject, chapter string, n int) {
	t.Helper()
	db, err := sql.Open(gosqlite.DriverName, qv2DSN(env.bankPath, "journal_mode(WAL)", "busy_timeout(5000)"))
	if err != nil {
		t.Fatalf("open bank for seeding: %v", err)
	}
	defer db.Close()
	nodes := [][]any{
		{"n-" + subject, "oral", "", 1, subject, 1, n, subject},
		{"n-" + chapter, "oral", "n-" + subject, 2, chapter, 1, n, chapter},
	}
	for _, node := range nodes {
		if _, err := db.Exec(`INSERT INTO quiz_nodes
			(node_id, bank_key, parent_id, level, title, sort_order, question_count, identity_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, node...); err != nil {
			t.Fatalf("insert big node: %v", err)
		}
	}
	for i := 1; i <= n; i++ {
		qid := fmt.Sprintf("big-%04d", i)
		qv2InsertTestQuestion(t, db, "oral", qv2TestQuestion{
			QID: qid, RawID: "raw-" + qid, SubjectID: subject, SubjectName: "大章节学科",
			ChapterID: chapter, ChapterName: "大章节", TypeStr: "单选题",
			SortOrder: i, QMode: 1, Difficulty: 2,
			Stem:        fmt.Sprintf("大题第 %d 道：以下哪项正确？", i),
			OptionsJSON: `[{"key":"A","text":"甲"},{"key":"B","text":"乙"}]`,
			Answer:      "A",
		})
	}
}

// qv2MarkCardsLearned gives each qid a live memory card, which is what makes a draw-mode scan skip
// it. The card is due in the future so it is not treated as an overdue review either.
//
// qv2MarkCardsLearned 给每个 qid 一张有效的记忆卡片，这正是抽题扫描跳过它的原因。卡片到期日在未来，
// 因此不会被当成逾期复习。
func qv2MarkCardsLearned(t *testing.T, svc *QuizV2Service, qids []string) {
	t.Helper()
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	now := time.Now().Unix()
	for _, qid := range qids {
		if _, err := db.Exec(`INSERT INTO quiz_srs_cards
			(profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at, grade, algo_ver)
			VALUES ('p1', ?, 2, 10, 5, 1, 0, ?, ?, 4, 2)`,
			qid, now+30*fsrsDaySeconds, now); err != nil {
			t.Fatalf("mark learned %s: %v", qid, err)
		}
	}
	svc.bumpProfileVersion("p1")
}

// qv2QueueQIDs flattens a queue response into the qid order the workbench will hand out.
//
// qv2QueueQIDs 把队列响应压平成工作台将要发出的 qid 顺序。
func qv2QueueQIDs(resp *dto.QuizPlanQueueResp) []string {
	out := make([]string, 0, len(resp.Questions))
	for _, q := range resp.Questions {
		out = append(out, q.QID)
	}
	return out
}

// qv2DrawAll drains one draw-mode cursor completely, returning the qid order it produced. It is the
// direct cursor-level form of the queue read: limit is the whole scan batch, so a stream longer than
// qv2FreshScanBatch is forced to continue on a second query.
//
// qv2DrawAll 完整抽干一个抽题模式游标，返回它产出的 qid 顺序。它是队列读取的游标级直接形态：limit 就是
// 整个扫描批，因此长于 qv2FreshScanBatch 的流被迫在第二条查询上继续。
func qv2DrawAll(t *testing.T, svc *QuizV2Service, planID, mode string) []string {
	t.Helper()
	ctx := context.Background()
	row, err := svc.qv2LoadPlanRow(ctx, "p1", planID)
	if err != nil || row == nil {
		t.Fatalf("load plan: %v", err)
	}
	plan := row.qv2PlanDTO()
	banks, idx, err := svc.qv2BanksFor(ctx, "p1")
	if err != nil {
		t.Fatalf("banks: %v", err)
	}
	scope, err := qv2ResolvePlanScope(ctx, banks, idx, plan)
	if err != nil {
		t.Fatalf("resolve scope: %v", err)
	}
	snap, err := svc.qv2LoadSnapshot(ctx, "p1")
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	taken := make(map[string]struct{}, 1024)
	key := qv2SubjectKey{Bank: "oral", Subject: "S_BIG"}
	cursor := &qv2DrawCursor{}
	out := make([]string, 0, 1024)
	for round := 0; round < 64; round++ {
		batch, err := svc.qv2DrawTake(ctx, banks, scope, cursor, &key, mode, qv2FreshScanBatch, snap, taken)
		if err != nil {
			t.Fatalf("draw take round %d: %v", round, err)
		}
		out = append(out, batch.QIDs...)
		if len(batch.QIDs) == 0 {
			break
		}
	}
	return out
}

// TestQuizV2DrawModeOrderCursorCrossesScanBatch is the regression guard for the cursor comparison:
// order and reverse must walk the reading order strictly, with no skipped and no duplicated
// question, even when a scan crosses the 500-row batch boundary inside one chapter.
//
// TestQuizV2DrawModeOrderCursorCrossesScanBatch 是游标比较的回归护栏：即使一次扫描在一个章节内跨过 500
// 行的批次边界，order 与 reverse 也必须严格按阅读顺序走完，不丢题、不重题。
func TestQuizV2DrawModeOrderCursorCrossesScanBatch(t *testing.T) {
	const total = 600
	newEnv := func(t *testing.T) (*QuizV2Service, *dto.QuizPlanDTO) {
		t.Helper()
		env := qv2NewTestEnv(t)
		qv2SeedBigSubject(t, env, "S_BIG", "C_BIG", total)
		svc := env.service(t)
		plan, err := svc.UpsertPlan(context.Background(), "p1", dto.QuizPlanUpsertReq{
			Name: "big-order", Scope: dto.QuizPlanScope{Subjects: []string{"S_BIG"}},
			DailyNew: 500, DailyReview: 10, DrawMode: qv2DrawModeOrder,
		})
		if err != nil {
			t.Fatalf("upsert plan: %v", err)
		}
		return svc, plan
	}

	t.Run("order", func(t *testing.T) {
		svc, plan := newEnv(t)
		ctx := context.Background()
		learned := make([]string, 0, 520)
		for i := 1; i <= 520; i++ {
			learned = append(learned, fmt.Sprintf("big-%04d", i))
		}
		qv2MarkCardsLearned(t, svc, learned)

		row, err := svc.qv2LoadPlanRow(ctx, "p1", plan.PlanID)
		if err != nil || row == nil {
			t.Fatalf("load plan: %v", err)
		}
		if row.DrawMode != qv2DrawModeOrder {
			t.Fatalf("draw mode = %q, want order", row.DrawMode)
		}
		queue, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, qv2QueueKindNew)
		if err != nil {
			t.Fatalf("queue: %v", err)
		}
		got := qv2QueueQIDs(queue)
		want := make([]string, 0, 80)
		for i := 521; i <= total; i++ {
			want = append(want, fmt.Sprintf("big-%04d", i))
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("order queue must be strictly continuous:\n got=%v\nwant=%v", got, want)
		}
	})

	t.Run("reverse", func(t *testing.T) {
		svc, plan := newEnv(t)
		ctx := context.Background()
		if _, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			PlanID: plan.PlanID, Name: "big-order",
			Scope:    dto.QuizPlanScope{Subjects: []string{"S_BIG"}},
			DailyNew: 500, DailyReview: 10, DrawMode: qv2DrawModeReverse,
		}); err != nil {
			t.Fatalf("switch to reverse: %v", err)
		}
		learned := make([]string, 0, 520)
		for i := total - 519; i <= total; i++ {
			learned = append(learned, fmt.Sprintf("big-%04d", i))
		}
		qv2MarkCardsLearned(t, svc, learned)

		queue, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, qv2QueueKindNew)
		if err != nil {
			t.Fatalf("queue: %v", err)
		}
		got := qv2QueueQIDs(queue)
		want := make([]string, 0, 80)
		for i := total - 520; i >= 1; i-- {
			want = append(want, fmt.Sprintf("big-%04d", i))
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("reverse queue must be strictly continuous:\n got=%v\nwant=%v", got, want)
		}
	})

	t.Run("order_full_traversal", func(t *testing.T) {
		svc, plan := newEnv(t)
		got := qv2DrawAll(t, svc, plan.PlanID, qv2DrawModeOrder)
		want := make([]string, 0, total)
		for i := 1; i <= total; i++ {
			want = append(want, fmt.Sprintf("big-%04d", i))
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("order must walk every question exactly once across the scan batch:\n got=%v\nwant=%v", got, want)
		}
	})

	t.Run("reverse_full_traversal", func(t *testing.T) {
		svc, plan := newEnv(t)
		ctx := context.Background()
		if _, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			PlanID: plan.PlanID, Name: "big-order",
			Scope:    dto.QuizPlanScope{Subjects: []string{"S_BIG"}},
			DailyNew: 500, DailyReview: 10, DrawMode: qv2DrawModeReverse,
		}); err != nil {
			t.Fatalf("switch to reverse: %v", err)
		}
		got := qv2DrawAll(t, svc, plan.PlanID, qv2DrawModeReverse)
		want := make([]string, 0, total)
		for i := total; i >= 1; i-- {
			want = append(want, fmt.Sprintf("big-%04d", i))
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("reverse must walk every question exactly once across the scan batch:\n got=%v\nwant=%v", got, want)
		}
	})

	t.Run("order_start_wraps", func(t *testing.T) {
		svc, plan := newEnv(t)
		ctx := context.Background()
		if _, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			PlanID: plan.PlanID, Name: "big-order",
			Scope:    dto.QuizPlanScope{Subjects: []string{"S_BIG"}},
			DailyNew: 500, DailyReview: 10, DrawMode: qv2DrawModeOrder,
			StartPoints: map[string]string{"S_BIG": "big-0551"},
		}); err != nil {
			t.Fatalf("set start point: %v", err)
		}
		queue, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, qv2QueueKindNew)
		if err != nil {
			t.Fatalf("queue: %v", err)
		}
		got := qv2QueueQIDs(queue)
		want := make([]string, 0, qv2QueueMaxItems)
		for i := 551; i <= total; i++ {
			want = append(want, fmt.Sprintf("big-%04d", i))
		}
		for i := 1; i <= 50; i++ {
			want = append(want, fmt.Sprintf("big-%04d", i))
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("order start point must cover the tail then wrap to the head exactly once:\n got=%v\nwant=%v",
				got, want)
		}
	})

	t.Run("reverse_start_wraps", func(t *testing.T) {
		svc, plan := newEnv(t)
		ctx := context.Background()
		if _, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			PlanID: plan.PlanID, Name: "big-order",
			Scope:    dto.QuizPlanScope{Subjects: []string{"S_BIG"}},
			DailyNew: 500, DailyReview: 10, DrawMode: qv2DrawModeReverse,
			StartPoints: map[string]string{"S_BIG": "big-0050"},
		}); err != nil {
			t.Fatalf("set start point: %v", err)
		}
		queue, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, qv2QueueKindNew)
		if err != nil {
			t.Fatalf("queue: %v", err)
		}
		got := qv2QueueQIDs(queue)
		want := make([]string, 0, qv2QueueMaxItems)
		for i := 50; i >= 1; i-- {
			want = append(want, fmt.Sprintf("big-%04d", i))
		}
		for i := total; i >= total-49; i-- {
			want = append(want, fmt.Sprintf("big-%04d", i))
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("reverse start point must cover downward then wrap to the top exactly once:\n got=%v\nwant=%v",
				got, want)
		}
	})
}

// TestQuizV2DrawModeCustomBankStartPoint is #10 on a reader's own import: a start point in a c_* bank
// must begin exactly there and wrap around, not be discarded by the system->custom cursor crossing.
//
// TestQuizV2DrawModeCustomBankStartPoint 是 #10 在读者自己导入题库上的情形：c_* 题库里的起始点必须
// 恰好从那道题开始并回绕，而不是被「系统→自定义」的游标跨越丢掉。
func TestQuizV2DrawModeCustomBankStartPoint(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	const total = 30
	items := make([]map[string]string, 0, total)
	for i := 1; i <= total; i++ {
		items = append(items, map[string]string{
			"题号": fmt.Sprintf("%d", i),
			"题型": "单选",
			"题干": fmt.Sprintf("自定义第 %d 题：以下哪项正确？", i),
			"选项": "A.甲 | B.乙 | C.丙 | D.丁",
			"答案": "A",
		})
	}
	raw, err := json.Marshal(items)
	if err != nil {
		t.Fatalf("marshal custom items: %v", err)
	}
	prev, err := svc.PreviewCustomBank(ctx, "p1", nil, dto.QuizCustomImportPreviewReq{
		Source: "text", Name: "起始点自定义库", RawText: string(raw), ChunkSize: 100,
		StripLeadNumber: qv2BoolPtr(true),
	})
	if err != nil {
		t.Fatalf("preview custom bank: %v", err)
	}
	if prev.ValidCount != total {
		t.Fatalf("preview valid count = %d, want %d", prev.ValidCount, total)
	}
	commit, err := svc.CommitCustomBankImport(ctx, "p1", dto.QuizCustomImportCommitReq{
		PreviewToken: prev.PreviewToken, ChunkSize: 100, StripLeadNumber: qv2BoolPtr(true),
	})
	if err != nil {
		t.Fatalf("commit custom bank: %v", err)
	}
	bankKey := commit.Bank.BankKey
	if !strings.HasPrefix(bankKey, "c_") {
		t.Fatalf("custom bank key = %q", bankKey)
	}

	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	rows, err := db.Query(`SELECT qid, subject_id FROM quiz_custom_questions
		WHERE profile_id = 'p1' AND bank_key = ? ORDER BY sort_order, qid`, bankKey)
	if err != nil {
		t.Fatalf("query custom questions: %v", err)
	}
	qids := make([]string, 0, total)
	subject := ""
	for rows.Next() {
		var qid, subjectID string
		if err := rows.Scan(&qid, &subjectID); err != nil {
			rows.Close()
			t.Fatalf("scan custom question: %v", err)
		}
		qids = append(qids, qid)
		subject = subjectID
	}
	rows.Close()
	if len(qids) != total {
		t.Fatalf("custom questions = %d, want %d", len(qids), total)
	}

	start := qids[9]
	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "custom-order", Scope: dto.QuizPlanScope{Banks: []string{bankKey}},
		DailyNew: total, DailyReview: 10, DrawMode: qv2DrawModeOrder,
		StartPoints: map[string]string{subject: start},
	})
	if err != nil {
		t.Fatalf("upsert custom plan: %v", err)
	}
	queue, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, qv2QueueKindNew)
	if err != nil {
		t.Fatalf("custom queue: %v", err)
	}
	got := qv2QueueQIDs(queue)
	want := make([]string, 0, total)
	want = append(want, qids[9:]...)
	want = append(want, qids[:9]...)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("custom start point must begin there and wrap:\n got=%v\nwant=%v", got, want)
	}
}

// TestQuizV2LegacyProdSchemaMigration is the production-upgrade regression guard: a real V1
// database whose tables predate every column added in this round must open, migrate and serve
// Bootstrap without error, keeping every historical row and backfilling the new indexes/keys.
//
// The ordering matters: qv2UserSchema runs before ALTER TABLE, so any index in it that names a
// newly-added column (plan_id / batch_seq / rand_key) would fail on an old database. The indexes
// over those columns must therefore be created after the columns exist.
//
// TestQuizV2LegacyProdSchemaMigration 是线上升级回归护栏：一套真实 V1 老库（所有表都缺少本轮新增列）
// 必须能零报错打开、迁移并完成 Bootstrap，保留全部历史行，并回填新索引与新键。
//
// 顺序很关键：qv2UserSchema 在 ALTER TABLE 之前执行，因此其中任何引用新增列（plan_id / batch_seq /
// rand_key）的索引都会在老库上失败。这些列的索引必须在列存在之后再创建。
func TestQuizV2LegacyProdSchemaMigration(t *testing.T) {
	env := qv2NewTestEnv(t)
	now := time.Now().Unix()

	// Build the V1-era user database by hand: no V3 columns anywhere.
	legacyDB, err := sql.Open(gosqlite.DriverName, qv2DSN(env.userPath, "journal_mode(WAL)", "busy_timeout(5000)"))
	if err != nil {
		t.Fatalf("open legacy user db: %v", err)
	}
	legacySchema := []string{
		`CREATE TABLE quiz_user_state (
			profile_id TEXT NOT NULL, qid TEXT NOT NULL, status INTEGER NOT NULL DEFAULT 0,
			last_choice TEXT NOT NULL DEFAULT '', last_correct INTEGER NOT NULL DEFAULT 0,
			attempt_count INTEGER NOT NULL DEFAULT 0, wrong_count INTEGER NOT NULL DEFAULT 0,
			streak_correct INTEGER NOT NULL DEFAULT 0, is_wrong_book INTEGER NOT NULL DEFAULT 0,
			is_favorite INTEGER NOT NULL DEFAULT 0, note_text TEXT NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (profile_id, qid))`,
		`CREATE TABLE quiz_profile_daily_stats (
			profile_id TEXT NOT NULL, day_ymd TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0,
			correct_count INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (profile_id, day_ymd))`,
		`CREATE TABLE quiz_srs_cards (
			profile_id TEXT NOT NULL, qid TEXT NOT NULL, state INTEGER NOT NULL DEFAULT 0,
			stability REAL NOT NULL DEFAULT 0, difficulty REAL NOT NULL DEFAULT 0,
			reps INTEGER NOT NULL DEFAULT 0, lapses INTEGER NOT NULL DEFAULT 0,
			due_at INTEGER NOT NULL DEFAULT 0, last_review_at INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (profile_id, qid))`,
		`CREATE TABLE quiz_plans (
			plan_id TEXT PRIMARY KEY, profile_id TEXT NOT NULL, name TEXT NOT NULL DEFAULT '',
			scope_json TEXT NOT NULL DEFAULT '{}', q_modes_json TEXT NOT NULL DEFAULT '[]',
			type_strs_json TEXT NOT NULL DEFAULT '[]', daily_new INTEGER NOT NULL DEFAULT 0,
			daily_review INTEGER NOT NULL DEFAULT 0, is_active INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE quiz_review_log (
			id TEXT PRIMARY KEY, profile_id TEXT NOT NULL, qid TEXT NOT NULL,
			at INTEGER NOT NULL DEFAULT 0, source TEXT NOT NULL DEFAULT '',
			grade INTEGER NOT NULL DEFAULT 0, is_flashback INTEGER NOT NULL DEFAULT 0,
			state_before INTEGER NOT NULL DEFAULT 0, stability_before REAL NOT NULL DEFAULT 0,
			difficulty_before REAL NOT NULL DEFAULT 0, interval_before INTEGER NOT NULL DEFAULT 0,
			reps_before INTEGER NOT NULL DEFAULT 0, last_review_before INTEGER NOT NULL DEFAULT 0,
			clean_streak_before INTEGER NOT NULL DEFAULT 0, last_clean_at_before INTEGER NOT NULL DEFAULT 0,
			overdue_days INTEGER NOT NULL DEFAULT 0, elapsed_days INTEGER NOT NULL DEFAULT 0,
			effective_days INTEGER NOT NULL DEFAULT 0, retention REAL NOT NULL DEFAULT 0,
			h REAL NOT NULL DEFAULT 0, state_after INTEGER NOT NULL DEFAULT 0,
			stability_after REAL NOT NULL DEFAULT 0, difficulty_after REAL NOT NULL DEFAULT 0,
			interval_after INTEGER NOT NULL DEFAULT 0, fuzz_pct REAL NOT NULL DEFAULT 0,
			elapsed_ms INTEGER NOT NULL DEFAULT 0, flags INTEGER NOT NULL DEFAULT 0,
			algo_ver INTEGER NOT NULL DEFAULT 0)`,
		`CREATE INDEX idx_quiz_review_log_card ON quiz_review_log (profile_id, qid, at DESC)`,
		`CREATE INDEX idx_quiz_review_log_recent ON quiz_review_log (profile_id, at DESC)`,
		`CREATE TABLE quiz_custom_banks (
			profile_id TEXT NOT NULL, bank_key TEXT NOT NULL, name TEXT NOT NULL DEFAULT '',
			subject_label TEXT NOT NULL DEFAULT '', chapter_label TEXT NOT NULL DEFAULT '',
			source_type TEXT NOT NULL DEFAULT '', source_ref TEXT NOT NULL DEFAULT '',
			question_count INTEGER NOT NULL DEFAULT 0, sort_order INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (profile_id, bank_key))`,
		`CREATE TABLE quiz_custom_nodes (
			profile_id TEXT NOT NULL, node_id TEXT NOT NULL, bank_key TEXT NOT NULL DEFAULT '',
			parent_id TEXT NOT NULL DEFAULT '', level INTEGER NOT NULL DEFAULT 0,
			title TEXT NOT NULL DEFAULT '', sort_order INTEGER NOT NULL DEFAULT 0,
			question_count INTEGER NOT NULL DEFAULT 0, identity_id TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (profile_id, node_id))`,
		`CREATE TABLE quiz_custom_questions (
			profile_id TEXT NOT NULL, qid TEXT NOT NULL, raw_id TEXT NOT NULL DEFAULT '',
			bank_key TEXT NOT NULL DEFAULT '', subject_id TEXT NOT NULL DEFAULT '',
			subject_name TEXT NOT NULL DEFAULT '', chapter_id TEXT NOT NULL DEFAULT '',
			chapter_name TEXT NOT NULL DEFAULT '', type_str TEXT NOT NULL DEFAULT '',
			q_mode INTEGER NOT NULL DEFAULT 0, stem TEXT NOT NULL DEFAULT '',
			options_json TEXT NOT NULL DEFAULT '[]', answer TEXT NOT NULL DEFAULT '',
			explanation TEXT NOT NULL DEFAULT '', restore_text TEXT NOT NULL DEFAULT '',
			outline_text TEXT NOT NULL DEFAULT '', difficulty INTEGER NOT NULL DEFAULT 0,
			dup_school_count INTEGER NOT NULL DEFAULT 0, dup_schools_json TEXT NOT NULL DEFAULT '[]',
			exam_year TEXT NOT NULL DEFAULT '', school_name TEXT NOT NULL DEFAULT '',
			group_key TEXT NOT NULL DEFAULT '', group_type TEXT NOT NULL DEFAULT '',
			group_seq INTEGER NOT NULL DEFAULT 0, shared_stem TEXT NOT NULL DEFAULT '',
			shared_options_json TEXT NOT NULL DEFAULT '[]', sort_order INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (profile_id, qid))`,
		`CREATE INDEX idx_qcq_scope_order ON quiz_custom_questions (profile_id, bank_key, subject_id, chapter_id, sort_order, qid)`,
		`CREATE INDEX idx_qcq_group ON quiz_custom_questions (profile_id, group_key, group_seq, qid)`,
		`CREATE INDEX idx_qcn_bank ON quiz_custom_nodes (profile_id, bank_key, level, sort_order, node_id)`,
	}
	for _, stmt := range legacySchema {
		if _, err := legacyDB.Exec(stmt); err != nil {
			_ = legacyDB.Close()
			t.Fatalf("create legacy schema: %v", err)
		}
	}
	seed := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO quiz_plans
			(plan_id, profile_id, name, scope_json, q_modes_json, type_strs_json, daily_new,
			 daily_review, is_active, created_at, updated_at)
			VALUES ('legacy-plan', 'p1', '旧计划', '{"banks":["oral"],"subjects":[],"chapters":[]}',
			        '[]', '[]', 10, 20, 1, ?, ?)`, []any{now, now}},
		{`INSERT INTO quiz_srs_cards
			(profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at)
			VALUES ('p1', 'q1', 2, 10.5, 5, 1, 0, ?, ?)`, []any{now + 86400, now}},
		{`INSERT INTO quiz_user_state
			(profile_id, qid, status, last_choice, last_correct, attempt_count, wrong_count,
			 streak_correct, is_wrong_book, is_favorite, note_text, updated_at)
			VALUES ('p1', 'q1', 2, 'A', 1, 1, 0, 1, 0, 1, '旧笔记', ?)`, []any{now}},
		{`INSERT INTO quiz_review_log
			(id, profile_id, qid, at, source, grade, is_flashback, state_before, stability_before,
			 difficulty_before, interval_before, reps_before, last_review_before,
			 clean_streak_before, last_clean_at_before, overdue_days, elapsed_days, effective_days,
			 retention, h, state_after, stability_after, difficulty_after, interval_after,
			 fuzz_pct, elapsed_ms, flags, algo_ver)
			VALUES ('legacy-log', 'p1', 'q1', ?, 'answer', 4, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
			        0, 1, 2, 10.5, 5, 1, 0, 3000, 0, 2)`, []any{now}},
		{`INSERT INTO quiz_custom_banks
			(profile_id, bank_key, name, subject_label, chapter_label, source_type, source_ref,
			 question_count, sort_order, created_at, updated_at)
			VALUES ('p1', 'c_legacy', '旧自定义库', '学科', '章节', 'text', '', 1, 0, ?, ?)`,
			[]any{now, now}},
		{`INSERT INTO quiz_custom_questions
			(profile_id, qid, raw_id, bank_key, subject_id, subject_name, chapter_id, chapter_name,
			 type_str, q_mode, stem, options_json, answer, sort_order)
			VALUES ('p1', 'c_legacy:q1', 'q1', 'c_legacy', 's1', '旧学科', 'ch1', '旧章节',
			        '单选题', 1, '旧自定义题', '[]', 'A', 1)`, nil},
	}
	for _, row := range seed {
		if _, err := legacyDB.Exec(row.query, row.args...); err != nil {
			_ = legacyDB.Close()
			t.Fatalf("seed legacy row: %v", err)
		}
	}
	if err := legacyDB.Close(); err != nil {
		t.Fatalf("close legacy user db: %v", err)
	}

	// Opening the service runs the full migration path against the legacy file.
	svc := env.service(t)
	ctx := context.Background()
	boot, err := svc.Bootstrap(ctx, "p1")
	if err != nil {
		t.Fatalf("bootstrap on legacy database: %v", err)
	}
	if !boot.Available {
		t.Fatal("the system bank must be available after migration")
	}
	if len(boot.Plans) != 1 || boot.Plans[0].PlanID != "legacy-plan" || boot.Plans[0].QuotaMode != qv2QuotaModeFixed {
		t.Fatalf("legacy plan must survive with default quota mode: %+v", boot.Plans)
	}

	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	// Every historical row must still be there with its original values.
	preserved := []struct {
		query string
		want  int
	}{
		{`SELECT COUNT(*) FROM quiz_plans WHERE plan_id = 'legacy-plan' AND name = '旧计划'`, 1},
		{`SELECT COUNT(*) FROM quiz_srs_cards WHERE profile_id = 'p1' AND qid = 'q1' AND stability = 10.5`, 1},
		{`SELECT COUNT(*) FROM quiz_user_state WHERE profile_id = 'p1' AND qid = 'q1' AND note_text = '旧笔记'`, 1},
		{`SELECT COUNT(*) FROM quiz_review_log WHERE id = 'legacy-log' AND grade = 4`, 1},
		{`SELECT COUNT(*) FROM quiz_custom_questions WHERE profile_id = 'p1' AND qid = 'c_legacy:q1'`, 1},
	}
	for _, check := range preserved {
		var got int
		if err := db.QueryRow(check.query).Scan(&got); err != nil {
			t.Fatalf("verify preserved row (%s): %v", check.query, err)
		}
		if got != check.want {
			t.Fatalf("historical row lost (%s): got %d want %d", check.query, got, check.want)
		}
	}

	// New columns must exist with their documented defaults on the legacy rows.
	var quotaMode, drawMode string
	var batchSeq int
	if err := db.QueryRow(`SELECT quota_mode, draw_mode, unlimited_batch_seq
		FROM quiz_plans WHERE plan_id = 'legacy-plan'`).Scan(&quotaMode, &drawMode, &batchSeq); err != nil {
		t.Fatalf("read migrated plan columns: %v", err)
	}
	if quotaMode != qv2QuotaModeFixed || drawMode != qv2DrawModeLegacy || batchSeq != 1 {
		t.Fatalf("legacy plan defaults wrong: quota=%q draw=%q batch=%d", quotaMode, drawMode, batchSeq)
	}
	var planID, attemptID string
	var retracted int
	if err := db.QueryRow(`SELECT plan_id, batch_seq, retracted, attempt_id
		FROM quiz_review_log WHERE id = 'legacy-log'`).Scan(&planID, &batchSeq, &retracted, &attemptID); err != nil {
		t.Fatalf("read migrated review log columns: %v", err)
	}
	if planID != "" || batchSeq != 0 || retracted != 0 || attemptID != "" {
		t.Fatalf("legacy review log defaults wrong: plan=%q batch=%d retracted=%d attempt=%q",
			planID, batchSeq, retracted, attemptID)
	}

	// All three new indexes must exist after migration.
	var indexCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master
		WHERE type = 'index' AND name IN ('idx_quiz_review_log_batch', 'idx_qcq_rand', 'uq_quiz_review_log_attempt')`).
		Scan(&indexCount); err != nil {
		t.Fatalf("query sqlite_master indexes: %v", err)
	}
	if indexCount != 3 {
		t.Fatalf("expected 3 migrated indexes, got %d", indexCount)
	}

	// The custom question's rand_key must be backfilled with the same hash a new import writes.
	var randKey int64
	if err := db.QueryRow(`SELECT rand_key FROM quiz_custom_questions
		WHERE profile_id = 'p1' AND qid = 'c_legacy:q1'`).Scan(&randKey); err != nil {
		t.Fatalf("read backfilled rand_key: %v", err)
	}
	if want := qv2ShuffleKey("c_legacy:q1"); randKey <= 0 || randKey != want {
		t.Fatalf("rand_key backfill = %d, want %d", randKey, want)
	}
}

// TestQuizV2QueueHardCap 验证单次队列下发硬上限 100，以及不限新题/不限复习的配额截断与软溢出标记。
func TestQuizV2QueueHardCap(t *testing.T) {
	const seeded = 150
	newEnv := func(t *testing.T) *QuizV2Service {
		t.Helper()
		env := qv2NewTestEnv(t)
		qv2SeedBigSubject(t, env, "S_CAP", "C_CAP", seeded)
		return env.service(t)
	}

	t.Run("fixed_daily_new_capped", func(t *testing.T) {
		svc := newEnv(t)
		ctx := context.Background()
		plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			Name:        "新题上限",
			Scope:       dto.QuizPlanScope{Subjects: []string{"S_CAP"}},
			DailyNew:    500,
			DailyReview: 10,
		})
		if err != nil {
			t.Fatalf("upsert plan: %v", err)
		}
		for _, kind := range []string{qv2QueueKindNew, qv2QueueKindAll} {
			q, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, kind)
			if err != nil {
				t.Fatalf("queue %s: %v", kind, err)
			}
			if len(q.Questions) > qv2QueueMaxItems {
				t.Fatalf("queue %s returned %d questions, want <= %d", kind, len(q.Questions), qv2QueueMaxItems)
			}
			if q.NewCount != qv2QueueMaxItems || len(q.Questions) != qv2QueueMaxItems {
				t.Fatalf("queue %s = new %d / questions %d, want %d/%d",
					kind, q.NewCount, len(q.Questions), qv2QueueMaxItems, qv2QueueMaxItems)
			}
			if q.SoftOverflow || q.SoftOverflowAt != 0 {
				t.Fatalf("queue %s soft-overflow flag leaked on batch truncation: %+v", kind, q)
			}
		}
	})

	t.Run("unlimited_new_batch_target_zero", func(t *testing.T) {
		svc := newEnv(t)
		ctx := context.Background()
		plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			Name:        "不限新题",
			Scope:       dto.QuizPlanScope{Subjects: []string{"S_CAP"}},
			QuotaMode:   qv2QuotaModeUnlimited,
			BatchTarget: 0,
			DailyNew:    20,
			DailyReview: 10,
		})
		if err != nil {
			t.Fatalf("upsert plan: %v", err)
		}
		if plan.TodayRemNew != qv2UnlimitedNewDailyCap {
			t.Fatalf("unlimited plan TodayRemNew = %d, want %d", plan.TodayRemNew, qv2UnlimitedNewDailyCap)
		}
		q, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, qv2QueueKindNew)
		if err != nil {
			t.Fatalf("queue new: %v", err)
		}
		if len(q.Questions) > qv2QueueMaxItems || q.NewCount != qv2QueueMaxItems || len(q.Questions) != qv2QueueMaxItems {
			t.Fatalf("unlimited queue = new %d / questions %d, want 100/100", q.NewCount, len(q.Questions))
		}
		if q.SoftOverflow || q.SoftOverflowAt != 0 {
			t.Fatalf("unlimited queue must not report soft overflow: %+v", q)
		}
	})

	t.Run("unlimited_review_daily_review_zero", func(t *testing.T) {
		svc := newEnv(t)
		ctx := context.Background()
		db, err := svc.writeDB()
		if err != nil {
			t.Fatalf("user db: %v", err)
		}
		now := time.Now().Unix()
		for i := 1; i <= 120; i++ {
			qid := fmt.Sprintf("big-%04d", i)
			if _, err := db.Exec(`INSERT INTO quiz_srs_cards
				(profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at, grade, algo_ver)
				VALUES ('p1', ?, 2, 10, 5, 1, 0, ?, ?, 4, 2)`,
				qid, now-60, now); err != nil {
				t.Fatalf("seed due card %s: %v", qid, err)
			}
		}
		plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			Name:        "不限复习",
			Scope:       dto.QuizPlanScope{Subjects: []string{"S_CAP"}},
			DailyNew:    10,
			DailyReview: 0,
		})
		if err != nil {
			t.Fatalf("upsert plan: %v", err)
		}
		if plan.DueCount != qv2UnlimitedReviewCap || plan.TodayRemReview != qv2UnlimitedReviewCap {
			t.Fatalf("unlimited review badges = due %d today %d, want %d/%d",
				plan.DueCount, plan.TodayRemReview, qv2UnlimitedReviewCap, qv2UnlimitedReviewCap)
		}
		if plan.OverflowDueCount != 0 {
			t.Fatalf("unlimited review must not report overflow, got %d", plan.OverflowDueCount)
		}
		rev, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, qv2QueueKindReview)
		if err != nil {
			t.Fatalf("queue review: %v", err)
		}
		if rev.ReviewCount != qv2UnlimitedReviewCap || len(rev.Questions) != qv2UnlimitedReviewCap || rev.NewCount != 0 {
			t.Fatalf("review queue = %d questions, reviews %d, new %d; want 100/100/0",
				len(rev.Questions), rev.ReviewCount, rev.NewCount)
		}
		if rev.SoftOverflow {
			t.Fatal("review queue must not report soft overflow")
		}
		all, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, qv2QueueKindAll)
		if err != nil {
			t.Fatalf("queue all: %v", err)
		}
		if len(all.Questions) != qv2QueueMaxItems || all.ReviewCount != 90 || all.NewCount != 10 {
			t.Fatalf("mixed queue = %d questions, reviews %d, new %d; want 100/90/10",
				len(all.Questions), all.ReviewCount, all.NewCount)
		}
		if all.SoftOverflow {
			t.Fatal("mixed queue must not report soft overflow")
		}
	})
}

// TestQuizV2GroupAdjacentLargeOrder 验证 O(N) 分桶实现与旧 O(N²) 语义完全一致，并覆盖 10k 级顺序。
func TestQuizV2GroupAdjacentLargeOrder(t *testing.T) {
	naive := func(order []string, groupOf map[string]string) []string {
		used := make(map[string]bool, len(order))
		out := make([]string, 0, len(order))
		for _, qid := range order {
			if used[qid] {
				continue
			}
			used[qid] = true
			out = append(out, qid)
			g := groupOf[qid]
			if g == "" {
				continue
			}
			for _, other := range order {
				if used[other] || groupOf[other] != g {
					continue
				}
				used[other] = true
				out = append(out, other)
			}
		}
		return out
	}

	// 小规模随机化对照旧 O(N²) 实现（含重复 qid）。
	seed := uint64(0x9e3779b97f4a7c15)
	next := func() uint64 {
		seed = seed*6364136223846793005 + 1442695040888963407
		return seed
	}
	small := make([]string, 0, 300)
	smallGroup := make(map[string]string, 300)
	for i := 0; i < 300; i++ {
		qid := fmt.Sprintf("q-%d", next()%260)
		small = append(small, qid)
		if _, ok := smallGroup[qid]; !ok && next()%3 != 0 {
			smallGroup[qid] = fmt.Sprintf("g-%d", next()%40)
		}
	}
	gotSmall := qv2GroupAdjacent(small, smallGroup)
	wantSmall := naive(small, smallGroup)
	if strings.Join(gotSmall, ",") != strings.Join(wantSmall, ",") {
		t.Fatalf("group adjacent mismatch against naive implementation:\n got=%v\nwant=%v", gotSmall, wantSmall)
	}

	// 10,000 条交错题组与无题组混排的顺序一致性。
	const groups = 2000
	order := make([]string, 0, 10000)
	groupOf := make(map[string]string, 10000)
	for round := 0; round < 4; round++ {
		for g := 0; g < groups; g++ {
			qid := fmt.Sprintf("q-%04d-%d", g, round)
			order = append(order, qid)
			groupOf[qid] = fmt.Sprintf("group-%04d", g)
			if round == 0 {
				order = append(order, fmt.Sprintf("u-%04d", g))
			}
		}
	}
	if len(order) != 10000 {
		t.Fatalf("large fixture length = %d, want 10000", len(order))
	}
	want := make([]string, 0, len(order))
	for g := 0; g < groups; g++ {
		for round := 0; round < 4; round++ {
			want = append(want, fmt.Sprintf("q-%04d-%d", g, round))
		}
		want = append(want, fmt.Sprintf("u-%04d", g))
	}
	got := qv2GroupAdjacent(order, groupOf)
	if len(got) != len(want) {
		t.Fatalf("large group adjacent length = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("large group adjacent mismatch at index %d: got %q want %q", i, got[i], want[i])
		}
	}
}

// TestQuizV2ContextCancellation 验证取消上下文能中断范围统计、游标读取与调度循环。
func TestQuizV2ContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	svc := &QuizV2Service{}
	scope := &qv2PlanScope{
		where:   &qv2Where{},
		matcher: qv2NewScopeMatcher(dto.QuizPlanScope{}, nil, nil, nil),
	}
	snap := &qv2UserSnapshot{
		states:  map[string]qv2UserStat{"q1": {Attempts: 1}},
		due:     map[string]int64{},
		cards:   map[string]struct{}{},
		cardMap: map[string]FSRSCard{},
	}
	usage := &qv2ScopeUsage{CardsBySubject: map[qv2SubjectKey]int{}}

	if _, err := svc.qv2ScopeUsageWithFacts(ctx, scope, snap, []string{"q1"},
		map[string]qv2ScopeFacts{"q1": {BankKey: "oral"}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("scope usage err = %v, want context.Canceled", err)
	}
	if _, err := svc.qv2CursorTake(ctx, &qv2Banks{}, scope, &qv2ReadingCursor{}, nil, 5, snap,
		map[string]struct{}{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cursor take err = %v, want context.Canceled", err)
	}
	if _, err := svc.qv2DrawTake(ctx, &qv2Banks{}, scope, &qv2DrawCursor{}, nil, qv2DrawModeOrder, 5, snap,
		map[string]struct{}{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("draw take err = %v, want context.Canceled", err)
	}
	if _, err := svc.qv2ScheduleFresh(ctx, &qv2Banks{}, nil, scope, dto.QuizPlanDTO{}, snap, usage, 5); !errors.Is(err, context.Canceled) {
		t.Fatalf("schedule fresh err = %v, want context.Canceled", err)
	}
	if _, err := svc.qv2ScheduleFreshDraw(ctx, &qv2Banks{}, scope,
		dto.QuizPlanDTO{DrawMode: qv2DrawModeSubjectRand}, snap, usage,
		[]qv2SubjectKey{{Bank: "oral", Subject: "S1"}}, 5, qv2DrawModeSubjectRand); !errors.Is(err, context.Canceled) {
		t.Fatalf("schedule fresh draw subject-rand err = %v, want context.Canceled", err)
	}
	if _, err := svc.qv2ScheduleFreshDraw(ctx, &qv2Banks{}, scope,
		dto.QuizPlanDTO{DrawMode: qv2DrawModeOrder}, snap, usage, nil, 5, qv2DrawModeOrder); !errors.Is(err, context.Canceled) {
		t.Fatalf("schedule fresh draw default err = %v, want context.Canceled", err)
	}
}

// TestQuizV2ProgressStatsAccuracy 验证 Bootstrap、系统题库 GetTree、自定义题库树与范围预估的进度统计准确。
func TestQuizV2ProgressStatsAccuracy(t *testing.T) {
	t.Run("system_bootstrap_and_tree", func(t *testing.T) {
		env := qv2NewTestEnv(t)
		svc := env.service(t)
		ctx := context.Background()
		plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			Name: "进度统计", Scope: dto.QuizPlanScope{Banks: []string{"oral"}},
			DailyNew: 5, DailyReview: 5,
		})
		if err != nil {
			t.Fatalf("upsert plan: %v", err)
		}
		db, err := svc.writeDB()
		if err != nil {
			t.Fatalf("user db: %v", err)
		}
		now := time.Now().Unix()
		rows := []struct {
			qid       string
			status    int
			attempts  int
			wrongBook int
			favorite  int
		}{
			{"q1", QuizStatusMastered, 1, 0, 0},
			{"q3", 0, 1, 1, 0},
			{"q5", QuizStatusMastered, 0, 0, 0},
			{"q7", 0, 0, 1, 0},
			{"q2", 0, 0, 0, 1},
		}
		for _, r := range rows {
			if _, err := db.Exec(`INSERT INTO quiz_user_state
				(profile_id, qid, status, attempt_count, wrong_count, is_wrong_book, is_favorite, updated_at)
				VALUES ('p1', ?, ?, ?, 0, ?, ?, ?)`,
				r.qid, r.status, r.attempts, r.wrongBook, r.favorite, now); err != nil {
				t.Fatalf("insert state %s: %v", r.qid, err)
			}
		}
		svc.bumpProfileVersion("p1")

		checkTree := func(tree *dto.QuizTreeDTO) {
			t.Helper()
			if tree.Bank.DoneCount != 2 || tree.Bank.CorrectCount != 2 || tree.Bank.WrongCount != 2 {
				t.Fatalf("summary progress = done %d correct %d wrong %d, want 2/2/2",
					tree.Bank.DoneCount, tree.Bank.CorrectCount, tree.Bank.WrongCount)
			}
			found := map[string]dto.QuizNodeDTO{}
			var walk func([]dto.QuizNodeDTO)
			walk = func(ns []dto.QuizNodeDTO) {
				for _, n := range ns {
					found[n.NodeID] = n
					walk(n.Children)
				}
			}
			walk(tree.Nodes)
			checks := []struct {
				id                   string
				done, correct, wrong int
			}{
				{"n-s1", 2, 1, 1},
				{"n-c1", 1, 1, 0},
				{"n-c2", 1, 0, 1},
				{"n-s2", 0, 1, 1},
			}
			for _, c := range checks {
				n, ok := found[c.id]
				if !ok {
					t.Fatalf("node %s missing", c.id)
				}
				if n.DoneCount != c.done || n.CorrectCount != c.correct || n.WrongCount != c.wrong {
					t.Fatalf("node %s = done %d correct %d wrong %d, want %d/%d/%d",
						c.id, n.DoneCount, n.CorrectCount, n.WrongCount, c.done, c.correct, c.wrong)
				}
			}
		}

		tree, err := svc.GetTree(ctx, "p1", "oral")
		if err != nil {
			t.Fatalf("get tree before cache: %v", err)
		}
		checkTree(tree)

		boot, err := svc.Bootstrap(ctx, "p1")
		if err != nil {
			t.Fatalf("bootstrap: %v", err)
		}
		if boot.TotalDone != 2 || boot.TotalCorrect != 2 || boot.WrongBookCount != 2 || boot.FavoriteCount != 1 {
			t.Fatalf("bootstrap progress = done %d correct %d wrongBook %d favorite %d, want 2/2/2/1",
				boot.TotalDone, boot.TotalCorrect, boot.WrongBookCount, boot.FavoriteCount)
		}
		if len(boot.Plans) != 1 || boot.Plans[0].PlanID != plan.PlanID ||
			boot.Plans[0].LearnedCount != 2 || boot.Plans[0].TotalInScope != 7 {
			t.Fatalf("bootstrap plan progress = %+v, want plan %s learned 2/7", boot.Plans, plan.PlanID)
		}

		tree, err = svc.GetTree(ctx, "p1", "oral")
		if err != nil {
			t.Fatalf("get tree after cache: %v", err)
		}
		checkTree(tree)

		est, err := svc.EstimatePlanScopeReport(ctx, "p1", dto.QuizPlanEstimateReq{
			Scope: dto.QuizPlanScope{Banks: []string{"oral"}},
		})
		if err != nil {
			t.Fatalf("estimate report: %v", err)
		}
		if est.Count != 7 || est.LearnedInScope != 2 || est.Unlearned != 5 {
			t.Fatalf("estimate report = count %d learned %d unlearned %d, want 7/2/5",
				est.Count, est.LearnedInScope, est.Unlearned)
		}
	})

	t.Run("custom_tree", func(t *testing.T) {
		env := qv2NewTestEnv(t)
		svc := env.service(t)
		ctx := context.Background()
		items := []map[string]string{
			{"题号": "1", "题型": "单选", "题干": "自定义进度题一", "选项": "A.甲 | B.乙", "答案": "A"},
			{"题号": "2", "题型": "单选", "题干": "自定义进度题二", "选项": "A.甲 | B.乙", "答案": "A"},
			{"题号": "3", "题型": "单选", "题干": "自定义进度题三", "选项": "A.甲 | B.乙", "答案": "A"},
			{"题号": "4", "题型": "单选", "题干": "自定义进度题四", "选项": "A.甲 | B.乙", "答案": "A"},
		}
		raw, err := json.Marshal(items)
		if err != nil {
			t.Fatalf("marshal custom items: %v", err)
		}
		prev, err := svc.PreviewCustomBank(ctx, "p1", nil, dto.QuizCustomImportPreviewReq{
			Source: "text", Name: "自定义进度库", RawText: string(raw), ChunkSize: 10,
		})
		if err != nil {
			t.Fatalf("preview custom bank: %v", err)
		}
		commit, err := svc.CommitCustomBankImport(ctx, "p1", dto.QuizCustomImportCommitReq{
			PreviewToken: prev.PreviewToken, Name: "自定义进度库", ChunkSize: 10,
		})
		if err != nil {
			t.Fatalf("commit custom bank: %v", err)
		}
		bankKey := commit.Bank.BankKey
		db, err := svc.writeDB()
		if err != nil {
			t.Fatalf("user db: %v", err)
		}
		qrows, err := db.QueryContext(ctx,
			`SELECT qid FROM quiz_custom_questions WHERE profile_id = 'p1' AND bank_key = ? ORDER BY sort_order`, bankKey)
		if err != nil {
			t.Fatalf("query custom qids: %v", err)
		}
		var qids []string
		for qrows.Next() {
			var qid string
			if err := qrows.Scan(&qid); err != nil {
				qrows.Close()
				t.Fatalf("scan custom qid: %v", err)
			}
			qids = append(qids, qid)
		}
		qrows.Close()
		if len(qids) != 4 {
			t.Fatalf("custom qids = %d, want 4", len(qids))
		}
		now := time.Now().Unix()
		states := []struct {
			qid       string
			status    int
			attempts  int
			wrongBook int
			favorite  int
		}{
			{qids[0], QuizStatusMastered, 1, 0, 0},
			{qids[1], 0, 1, 1, 0},
			{qids[2], QuizStatusMastered, 1, 0, 0},
			{qids[3], 0, 0, 0, 1},
		}
		for _, s := range states {
			if _, err := db.Exec(`INSERT INTO quiz_user_state
				(profile_id, qid, status, attempt_count, wrong_count, is_wrong_book, is_favorite, updated_at)
				VALUES ('p1', ?, ?, ?, 0, ?, ?, ?)`,
				s.qid, s.status, s.attempts, s.wrongBook, s.favorite, now); err != nil {
				t.Fatalf("insert custom state %s: %v", s.qid, err)
			}
		}
		// 把第三题移到树中不存在的章节：其进度只计入题库汇总，不落到任何节点。
		if _, err := db.Exec(`UPDATE quiz_custom_questions SET chapter_id = 'ghost-chapter'
			WHERE profile_id = 'p1' AND bank_key = ? AND qid = ?`, bankKey, qids[2]); err != nil {
			t.Fatalf("move custom question to ghost chapter: %v", err)
		}

		tree, err := svc.GetTree(ctx, "p1", bankKey)
		if err != nil {
			t.Fatalf("custom tree: %v", err)
		}
		if tree.Bank.DoneCount != 3 || tree.Bank.CorrectCount != 2 || tree.Bank.WrongCount != 1 {
			t.Fatalf("custom summary = done %d correct %d wrong %d, want 3/2/1",
				tree.Bank.DoneCount, tree.Bank.CorrectCount, tree.Bank.WrongCount)
		}
		var rootsDone, rootsCorrect, rootsWrong int
		for _, n := range tree.Nodes {
			rootsDone += n.DoneCount
			rootsCorrect += n.CorrectCount
			rootsWrong += n.WrongCount
		}
		if rootsDone != 2 || rootsCorrect != 1 || rootsWrong != 1 {
			t.Fatalf("custom root rollup = done %d correct %d wrong %d, want 2/1/1",
				rootsDone, rootsCorrect, rootsWrong)
		}
	})
}

// TestQuizV2OwnerOnlyGateAndSigningKey covers P0/P1-8: an owner-only deployment must enable the
// gate, accept owner cookies on later requests, and never derive the signing key from a
// passphrase or the empty string.
//
// TestQuizV2OwnerOnlyGateAndSigningKey 覆盖 P0/P1-8：仅配置站主口令时必须开启门禁，后续请求能通过站主
// Cookie 校验，且签名密钥绝不回退到口令或空串。
func TestQuizV2OwnerOnlyGateAndSigningKey(t *testing.T) {
	env := qv2NewTestEnv(t)
	cfg := &config.BlogConfig{
		QuizBankPath:         env.bankPath,
		QuizUserDBPath:       env.userPath,
		QuizOwnerPassphrases: []string{"own"},
	}
	svc := NewQuizV2Service(cfg, "test-sign-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	if !svc.GateEnabled() {
		t.Fatal("owner-only config must enable the gate")
	}
	if (&QuizV2Service{}).GateEnabled() {
		t.Fatal("nil cfg must not enable the gate")
	}
	var nilSvc *QuizV2Service
	if nilSvc.GateEnabled() {
		t.Fatal("nil service must not enable the gate")
	}
	if _, ok := svc.VerifySessionCookieValue(""); ok {
		t.Fatal("empty cookie must be rejected")
	}
	ownerID, ok := svc.VerifyPassphrase("own")
	if !ok || ownerID == "" {
		t.Fatal("owner passphrase must verify")
	}
	if !svc.IsOwnerProfile(ownerID) {
		t.Fatal("owner passphrase profile must be recognised as owner")
	}
	cookie := svc.IssueSessionCookieValue(ownerID)
	got, ok := svc.VerifySessionCookieValue(cookie)
	if !ok || got != ownerID {
		t.Fatalf("owner cookie verify = (%q, %v), want (%q, true)", got, ok, ownerID)
	}
	if eff, ok := svc.EffectiveProfileID(cookie); !ok || eff != ownerID {
		t.Fatalf("owner EffectiveProfileID = (%q, %v), want (%q, true)", eff, ok, ownerID)
	}
	readerCookie := svc.IssueSessionCookieValue(qv2ProfileID("reader"))
	if _, ok := svc.VerifySessionCookieValue(readerCookie); ok {
		t.Fatal("reader cookie must not verify on an owner-only deployment")
	}
	if svc.IsOwnerProfile(qv2ProfileID("reader")) {
		t.Fatal("reader profile must not be an owner")
	}

	cfgBoth := &config.BlogConfig{
		QuizBankPath:         env.bankPath,
		QuizUserDBPath:       filepath.Join(t.TempDir(), "quiz-user-both.sqlite3"),
		QuizPassphrases:      []string{"reader"},
		QuizOwnerPassphrases: []string{"owner"},
	}
	svcBoth := NewQuizV2Service(cfgBoth, "test-sign-secret", zap.NewNop())
	t.Cleanup(func() { _ = svcBoth.Close() })
	readerID, ok := svcBoth.VerifyPassphrase("reader")
	if !ok {
		t.Fatal("reader passphrase must verify")
	}
	ownerID2, ok := svcBoth.VerifyPassphrase("owner")
	if !ok {
		t.Fatal("owner passphrase must verify alongside reader")
	}
	if got, ok := svcBoth.VerifySessionCookieValue(svcBoth.IssueSessionCookieValue(readerID)); !ok || got != readerID {
		t.Fatal("reader cookie must verify when both lists are configured")
	}
	if got, ok := svcBoth.VerifySessionCookieValue(svcBoth.IssueSessionCookieValue(ownerID2)); !ok || got != ownerID2 {
		t.Fatal("owner cookie must verify when both lists are configured")
	}
	if svcBoth.IsOwnerProfile(readerID) || !svcBoth.IsOwnerProfile(ownerID2) {
		t.Fatal("owner profile classification is wrong")
	}
}

func TestQuizV2SigningKeyNeverUsesPassphraseOrEmpty(t *testing.T) {
	env := qv2NewTestEnv(t)
	cfg := &config.BlogConfig{
		QuizBankPath:    env.bankPath,
		QuizUserDBPath:  env.userPath,
		QuizPassphrases: []string{"first-pass", "second-pass"},
	}
	svc := NewQuizV2Service(cfg, "", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	key := svc.qv2SigningKey()
	if key == "" {
		t.Fatal("signing key must not be empty when signSecret is empty")
	}
	if key == "first-pass" || key == "second-pass" {
		t.Fatalf("signing key = %q, must not fall back to a passphrase", key)
	}
	if len(key) != 64 {
		t.Fatalf("ephemeral signing key length = %d, want 64 hex chars", len(key))
	}
	pid, ok := svc.VerifyPassphrase("first-pass")
	if !ok {
		t.Fatal("passphrase must verify")
	}
	cookie := svc.IssueSessionCookieValue(pid)
	if got, ok := svc.VerifySessionCookieValue(cookie); !ok || got != pid {
		t.Fatalf("cookie verify with ephemeral key = (%q, %v), want (%q, true)", got, ok, pid)
	}
	other := NewQuizV2Service(&config.BlogConfig{
		QuizUserDBPath: filepath.Join(t.TempDir(), "other.sqlite3"),
	}, "", zap.NewNop())
	t.Cleanup(func() { _ = other.Close() })
	if otherKey := other.qv2SigningKey(); otherKey == "" || otherKey == key {
		t.Fatalf("ephemeral signing keys must be non-empty and distinct: %q vs %q", otherKey, key)
	}
	withSecret := NewQuizV2Service(&config.BlogConfig{
		QuizUserDBPath: filepath.Join(t.TempDir(), "secret.sqlite3"),
	}, "explicit-secret", zap.NewNop())
	t.Cleanup(func() { _ = withSecret.Close() })
	if got := withSecret.qv2SigningKey(); got != "explicit-secret" {
		t.Fatalf("configured signing key = %q, want explicit-secret", got)
	}
}

func TestQuizV2ImportCustomBankBytesIdempotentNoDeadlock(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t, "reader-pass")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	payload := []byte(`[{"题号":"1","题干":"幂等题一","题型":"单选","选项":"A.甲|B.乙","答案":"A"}]`)
	opts := qv2ImportParseOpts{Filename: "idem.json", SourceRef: "idem-ref"}
	first, err := svc.ImportCustomBankBytes(ctx, "p-idem", payload, opts, true)
	if err != nil {
		t.Fatalf("first import: %v", err)
	}
	second, err := svc.ImportCustomBankBytes(ctx, "p-idem", payload, opts, true)
	if err != nil {
		t.Fatalf("second idempotent import (must not deadlock): %v", err)
	}
	if second.Bank.BankKey != first.Bank.BankKey || second.ImportedCount != first.ImportedCount {
		t.Fatalf("second import = %+v, want same bank as %+v", second, first)
	}
	limit := svc.qv2CustomBankLimit()
	if second.Quota.Used != 1 || second.Quota.Limit != limit || second.Quota.Remaining != limit-1 {
		t.Fatalf("second quota = %+v, want used 1 / limit %d", second.Quota, limit)
	}
	list, err := svc.ListCustomBanks(ctx, "p-idem")
	if err != nil {
		t.Fatalf("list custom banks: %v", err)
	}
	if len(list.Banks) != 1 {
		t.Fatalf("custom banks = %d, want 1", len(list.Banks))
	}
}

// TestQuizV2ImportStreamingTruncation covers P0-5: every streaming parser must stop as soon as
// qv2ImportMaxRows is reached and XLSX parsing must cap sheet count and stream rows.
//
// TestQuizV2ImportStreamingTruncation 覆盖 P0-5：各流式解析器在达到 qv2ImportMaxRows 时立即停止，
// 且 XLSX 解析限制 Sheet 数量并流式读取行。
func TestQuizV2ImportStreamingTruncation(t *testing.T) {
	checkTruncated := func(name string, sink *qv2ImportSink) {
		t.Helper()
		if len(sink.questions) != 2 {
			t.Fatalf("%s parsed questions = %d, want 2", name, len(sink.questions))
		}
		if sink.seen != qv2ImportMaxRows {
			t.Fatalf("%s sink.seen = %d, want %d", name, sink.seen, qv2ImportMaxRows)
		}
		want := fmt.Sprintf("题目数超过 %d", qv2ImportMaxRows)
		found := false
		for _, w := range sink.warnings {
			if strings.Contains(w, want) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("%s warnings = %v, want %q", name, sink.warnings, want)
		}
	}

	jsonArr := `[{"题号":"1","题干":"题一","题型":"单选","选项":"A.甲|B.乙","答案":"A"},` +
		`{"题号":"2","题干":"题二","题型":"单选","选项":"A.甲|B.乙","答案":"A"},{"broken":]`
	sink := &qv2ImportSink{seen: qv2ImportMaxRows - 2}
	if err := qv2ImportParseJSON([]byte(jsonArr), sink); err != nil {
		t.Fatalf("json array truncation: %v", err)
	}
	checkTruncated("json-array", sink)

	jsonWrap := `{"questions":[{"题号":"1","题干":"题一","题型":"单选","选项":"A.甲|B.乙","答案":"A"},` +
		`{"题号":"2","题干":"题二","题型":"单选","选项":"A.甲|B.乙","答案":"A"},{"broken":]}`
	sink = &qv2ImportSink{seen: qv2ImportMaxRows - 2}
	if err := qv2ImportParseJSON([]byte(jsonWrap), sink); err != nil {
		t.Fatalf("json wrapper truncation: %v", err)
	}
	checkTruncated("json-wrapper", sink)

	jsonl := `{"题号":"1","题干":"题一","题型":"单选","选项":"A.甲|B.乙","答案":"A"}` + "\n" +
		`{"题号":"2","题干":"题二","题型":"单选","选项":"A.甲|B.乙","答案":"A"}` + "\n" +
		`{"broken":]`
	sink = &qv2ImportSink{seen: qv2ImportMaxRows - 2}
	if err := qv2ImportParseJSON([]byte(jsonl), sink); err != nil {
		t.Fatalf("jsonl truncation: %v", err)
	}
	checkTruncated("jsonl", sink)

	if parsed, err := qv2ParseCustomBank([]byte(`{"题号":"1","题干":"题一","题型":"单选","选项":"A.甲|B.乙","答案":"A"}`+"\n"+
		`{"题号":"2","题干":"题二","题型":"单选","选项":"A.甲|B.乙","答案":"A"}`),
		qv2ImportParseOpts{Filename: "bank.jsonl"}); err != nil || len(parsed.Questions) != 2 {
		t.Fatalf("normal jsonl parse = (%v, %v), want 2 questions", parsed, err)
	}

	csvData := "题型,题干,选项,答案\n单选,题一,A.甲|B.乙,A\n单选,题二,A.甲|B.乙,A\n单选,题三,A.甲|B.乙,A\n"
	sink = &qv2ImportSink{seen: qv2ImportMaxRows - 2}
	if err := qv2ImportParseCSV([]byte(csvData), qv2ImportParseOpts{Filename: "t.csv"}, sink); err != nil {
		t.Fatalf("csv truncation: %v", err)
	}
	checkTruncated("csv", sink)

	txtData := "1. 题一\nA. 甲\nB. 乙\n答案：A\n\n2. 题二\nA. 甲\nB. 乙\n答案：A\n\n3. 题三\nA. 甲\nB. 乙\n答案：A\n"
	sink = &qv2ImportSink{seen: qv2ImportMaxRows - 2}
	if err := qv2ImportParseText([]byte(txtData), sink); err != nil {
		t.Fatalf("text truncation: %v", err)
	}
	checkTruncated("text", sink)

	f := excelize.NewFile()
	header := []interface{}{"题干", "选项", "答案"}
	if err := f.SetSheetName(f.GetSheetName(0), "S00"); err != nil {
		t.Fatalf("rename sheet: %v", err)
	}
	for i := 0; i < qv2ImportXLSXMaxSheets+3; i++ {
		sheet := fmt.Sprintf("S%02d", i)
		if i > 0 {
			if _, err := f.NewSheet(sheet); err != nil {
				t.Fatalf("new sheet %s: %v", sheet, err)
			}
		}
		if err := f.SetSheetRow(sheet, "A1", &header); err != nil {
			t.Fatalf("header %s: %v", sheet, err)
		}
		row := []interface{}{fmt.Sprintf("题%d", i+1), "A.甲|B.乙", "A"}
		if err := f.SetSheetRow(sheet, "A2", &row); err != nil {
			t.Fatalf("row %s: %v", sheet, err)
		}
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatalf("write many-sheet xlsx: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close xlsx: %v", err)
	}
	parsed, err := qv2ParseCustomBank(buf.Bytes(), qv2ImportParseOpts{Filename: "many.xlsx"})
	if err != nil {
		t.Fatalf("parse many-sheet xlsx: %v", err)
	}
	if len(parsed.Questions) != qv2ImportXLSXMaxSheets {
		t.Fatalf("many-sheet xlsx questions = %d, want %d", len(parsed.Questions), qv2ImportXLSXMaxSheets)
	}
	if !strings.Contains(strings.Join(parsed.Warnings, "\n"), fmt.Sprintf("Sheet 数量超过 %d", qv2ImportXLSXMaxSheets)) {
		t.Fatalf("many-sheet xlsx warnings = %v, want sheet cap warning", parsed.Warnings)
	}

	f2 := excelize.NewFile()
	sheet2 := f2.GetSheetName(0)
	if err := f2.SetSheetRow(sheet2, "A1", &header); err != nil {
		t.Fatalf("xlsx2 header: %v", err)
	}
	for i := 0; i < 5; i++ {
		row := []interface{}{fmt.Sprintf("题%d", i+1), "A.甲|B.乙", "A"}
		if err := f2.SetSheetRow(sheet2, fmt.Sprintf("A%d", i+2), &row); err != nil {
			t.Fatalf("xlsx2 row %d: %v", i, err)
		}
	}
	buf2, err := f2.WriteToBuffer()
	if err != nil {
		t.Fatalf("write truncation xlsx: %v", err)
	}
	if err := f2.Close(); err != nil {
		t.Fatalf("close xlsx2: %v", err)
	}
	sink = &qv2ImportSink{seen: qv2ImportMaxRows - 2}
	if err := qv2ImportParseXLSX(buf2.Bytes(), sink); err != nil {
		t.Fatalf("xlsx truncation: %v", err)
	}
	checkTruncated("xlsx", sink)
}

func TestQuizV2CustomPreviewCacheBounds(t *testing.T) {
	svc := &QuizV2Service{}
	base := time.Now()
	for i := 0; i < qv2CustomPreviewMaxPerProfile+2; i++ {
		svc.qv2StoreCustomPreview(fmt.Sprintf("p1-%d", i), &qv2CustomPreviewEntry{
			profileID:     "p1",
			questionCount: 10,
			expires:       base.Add(time.Duration(i+1) * time.Minute),
		})
	}
	svc.qv2StoreCustomPreview("p2-0", &qv2CustomPreviewEntry{
		profileID:     "p2",
		questionCount: 10,
		expires:       base.Add(time.Hour),
	})
	if _, ok := svc.customPreviews["p2-0"]; !ok {
		t.Fatal("p2 preview must not be evicted by p1 spamming")
	}
	p1Count := 0
	for _, e := range svc.customPreviews {
		if e.profileID == "p1" {
			p1Count++
		}
	}
	if p1Count != qv2CustomPreviewMaxPerProfile {
		t.Fatalf("p1 previews = %d, want %d", p1Count, qv2CustomPreviewMaxPerProfile)
	}
	if _, ok := svc.customPreviews["p1-0"]; ok {
		t.Fatal("oldest p1 preview must be evicted first")
	}
	if _, ok := svc.customPreviews[fmt.Sprintf("p1-%d", qv2CustomPreviewMaxPerProfile+1)]; !ok {
		t.Fatal("newest p1 preview is missing")
	}

	svc2 := &QuizV2Service{}
	svc2.qv2StoreCustomPreview("a1", &qv2CustomPreviewEntry{profileID: "a", questionCount: 100000, expires: base.Add(time.Minute)})
	svc2.qv2StoreCustomPreview("b1", &qv2CustomPreviewEntry{profileID: "b", questionCount: 100000, expires: base.Add(2 * time.Minute)})
	svc2.qv2StoreCustomPreview("a2", &qv2CustomPreviewEntry{profileID: "a", questionCount: 100000, expires: base.Add(3 * time.Minute)})
	total := 0
	for _, e := range svc2.customPreviews {
		total += e.questionCount
	}
	if total > qv2CustomPreviewMaxQuestions {
		t.Fatalf("cached questions = %d, exceeds budget %d", total, qv2CustomPreviewMaxQuestions)
	}
	if _, ok := svc2.customPreviews["b1"]; !ok {
		t.Fatal("b's preview must be kept when the inserting profile's own oldest preview can be evicted")
	}
	if _, ok := svc2.customPreviews["a2"]; !ok {
		t.Fatal("new preview must be stored")
	}
}

// TestQuizV2EstimatePlanScopeReportKeepsFullTypeBreakdown pins #3/#21: a type filter narrows
// TotalInScope, but ByTypeBreakdown still describes the whole scope so the editor can render and
// disable the excluded types.
func TestQuizV2EstimatePlanScopeReportKeepsFullTypeBreakdown(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	est, err := svc.EstimatePlanScopeReport(ctx, "p1", dto.QuizPlanEstimateReq{
		Scope:    dto.QuizPlanScope{Banks: []string{"oral"}},
		TypeStrs: []string{"单选题"},
	})
	if err != nil {
		t.Fatalf("estimate report: %v", err)
	}
	if est.TotalInScope != 4 || est.Unlearned != 4 {
		t.Fatalf("estimate total = %d unlearned = %d, want 4/4", est.TotalInScope, est.Unlearned)
	}
	counts := map[string]int{}
	total := 0
	for _, row := range est.ByTypeBreakdown {
		counts[row.TypeStr] += row.Count
		total += row.Count
	}
	if total != 7 || counts["单选题"] != 4 || counts["多选题"] != 1 ||
		counts["判断题"] != 1 || counts["名词解释"] != 1 {
		t.Fatalf("breakdown = %+v (total %d), want full scope 7 with 单选4/多选1/判断1/名词解释1",
			est.ByTypeBreakdown, total)
	}
}

// TestQuizV2TreeTypeBreakdownSystemAndCustom checks that both system and custom trees populate
// per-node TypeBreakdown, rolling chapters up to ancestors and unmatched/subject-direct rows into
// their matching subject node.
func TestQuizV2TreeTypeBreakdownSystemAndCustom(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	collectTree := func(tree *dto.QuizTreeDTO) map[string]dto.QuizNodeDTO {
		out := make(map[string]dto.QuizNodeDTO)
		var walk func([]dto.QuizNodeDTO)
		walk = func(list []dto.QuizNodeDTO) {
			for _, n := range list {
				out[n.NodeID] = n
				walk(n.Children)
			}
		}
		walk(tree.Nodes)
		return out
	}
	typeMap := func(list []dto.QuizTypeCountDTO) map[string]int {
		out := make(map[string]int, len(list))
		for _, row := range list {
			out[row.TypeStr] += row.Count
		}
		return out
	}
	checkNode := func(nodes map[string]dto.QuizNodeDTO, id string, want map[string]int) {
		t.Helper()
		n, ok := nodes[id]
		if !ok {
			t.Fatalf("node %s missing", id)
		}
		got := typeMap(n.TypeBreakdown)
		if len(got) != len(want) {
			t.Fatalf("node %s breakdown = %v, want %v", id, got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Fatalf("node %s breakdown = %v, want %v", id, got, want)
			}
		}
	}

	tree, err := svc.GetTree(ctx, "p1", "oral")
	if err != nil {
		t.Fatalf("get system tree: %v", err)
	}
	sysNodes := collectTree(tree)
	checkNode(sysNodes, "n-s1", map[string]int{"单选题": 1, "多选题": 1, "判断题": 1, "名词解释": 1})
	checkNode(sysNodes, "n-c1", map[string]int{"单选题": 1, "多选题": 1})
	checkNode(sysNodes, "n-c2", map[string]int{"判断题": 1, "名词解释": 1})
	// n-s2 has no chapter node; its S2/C3 questions roll into the subject node by identity.
	checkNode(sysNodes, "n-s2", map[string]int{"单选题": 3})

	items := []map[string]string{
		{"题号": "1", "题型": "单选题", "题干": "树一", "选项": "A.甲 | B.乙", "答案": "A"},
		{"题号": "2", "题型": "多选题", "题干": "树二", "选项": "A.甲 | B.乙 | C.丙", "答案": "AB"},
		{"题号": "3", "题型": "单选题", "题干": "树三", "选项": "A.甲 | B.乙", "答案": "A"},
		{"题号": "4", "题型": "多选题", "题干": "树四", "选项": "A.甲 | B.乙 | C.丙", "答案": "AB"},
	}
	raw, err := json.Marshal(items)
	if err != nil {
		t.Fatalf("marshal items: %v", err)
	}
	prev, err := svc.PreviewCustomBank(ctx, "p1", nil, dto.QuizCustomImportPreviewReq{
		Source: "text", Name: "分面树库", RawText: string(raw), ChunkSize: 10,
	})
	if err != nil {
		t.Fatalf("preview custom bank: %v", err)
	}
	commit, err := svc.CommitCustomBankImport(ctx, "p1", dto.QuizCustomImportCommitReq{
		PreviewToken: prev.PreviewToken, Name: "分面树库", ChunkSize: 10,
	})
	if err != nil {
		t.Fatalf("commit custom bank: %v", err)
	}
	bankKey := commit.Bank.BankKey
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	qrows, err := db.QueryContext(ctx,
		`SELECT qid FROM quiz_custom_questions WHERE profile_id = 'p1' AND bank_key = ? ORDER BY sort_order`, bankKey)
	if err != nil {
		t.Fatalf("query custom qids: %v", err)
	}
	var qids []string
	for qrows.Next() {
		var qid string
		if err := qrows.Scan(&qid); err != nil {
			qrows.Close()
			t.Fatalf("scan custom qid: %v", err)
		}
		qids = append(qids, qid)
	}
	qrows.Close()
	if len(qids) != 4 {
		t.Fatalf("custom qids = %d, want 4", len(qids))
	}
	// qids[0] becomes subject-direct (empty chapter), qids[1] lands on a ghost chapter.
	if _, err := db.ExecContext(ctx,
		`UPDATE quiz_custom_questions SET chapter_id = '' WHERE profile_id = 'p1' AND qid = ?`, qids[0]); err != nil {
		t.Fatalf("clear chapter: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE quiz_custom_questions SET chapter_id = 'ghost' WHERE profile_id = 'p1' AND qid = ?`, qids[1]); err != nil {
		t.Fatalf("ghost chapter: %v", err)
	}

	ctree, err := svc.GetTree(ctx, "p1", bankKey)
	if err != nil {
		t.Fatalf("get custom tree: %v", err)
	}
	if len(ctree.Nodes) == 0 || len(ctree.Nodes[0].Children) == 0 {
		t.Fatalf("custom tree missing subject/chapter nodes: %+v", ctree.Nodes)
	}
	customChapterID := ctree.Nodes[0].Children[0].NodeID
	customNodes := collectTree(ctree)
	checkNode(customNodes, customChapterID, map[string]int{"单选题": 1, "多选题": 1})
	checkNode(customNodes, bankKey+":s:"+ctree.Nodes[0].IdentityID, map[string]int{"单选题": 2, "多选题": 2})
}

// TestQuizV2QuestionFacetsUserSubsets checks that wrong-book and favorite facets are computed
// from the profile's own state rows only, while the normal modes aggregate the question bank.
func TestQuizV2QuestionFacetsUserSubsets(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	states := []struct {
		qid        string
		wrong, fav int
	}{
		{"q1", 1, 0}, {"q3", 1, 0}, {"q5", 1, 0},
		{"q2", 0, 1}, {"q6", 0, 1},
	}
	for _, s := range states {
		if _, err := db.ExecContext(ctx,
			`INSERT INTO quiz_user_state (profile_id, qid, is_wrong_book, is_favorite, updated_at)
			 VALUES ('p1', ?, ?, ?, 1)`, s.qid, s.wrong, s.fav); err != nil {
			t.Fatalf("seed state %s: %v", s.qid, err)
		}
	}
	facetMap := func(list []dto.QuizFacetNodeDTO) map[string]int {
		out := make(map[string]int, len(list))
		for _, n := range list {
			out[n.ID] = n.Count
		}
		return out
	}
	typeMap := func(list []dto.QuizTypeCountDTO) map[string]int {
		out := make(map[string]int, len(list))
		for _, row := range list {
			out[row.TypeStr] += row.Count
		}
		return out
	}
	checkFacets := func(name string, got map[string]int, want map[string]int) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s = %v, want %v", name, got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Fatalf("%s = %v, want %v", name, got, want)
			}
		}
	}

	wrong, err := svc.QuestionFacets(ctx, "p1", dto.QuizQuestionFacetsReq{Mode: "wrong"})
	if err != nil {
		t.Fatalf("wrong facets: %v", err)
	}
	checkFacets("wrong subjects", facetMap(wrong.Subjects), map[string]int{"S1": 2, "S2": 1})
	checkFacets("wrong chapters", facetMap(wrong.Chapters), map[string]int{"C1": 1, "C2": 1, "C3": 1})
	checkFacets("wrong types", typeMap(wrong.Types), map[string]int{"单选题": 2, "判断题": 1})
	if wrong.Subjects[0].ID != "S1" || wrong.Subjects[0].Title != "口腔修复学" {
		t.Fatalf("wrong subjects order/title = %+v", wrong.Subjects)
	}

	byNode, err := svc.QuestionFacets(ctx, "p1", dto.QuizQuestionFacetsReq{
		Mode: "wrong", SubjectID: "n-s1",
	})
	if err != nil {
		t.Fatalf("wrong facets by node: %v", err)
	}
	checkFacets("wrong node subjects", facetMap(byNode.Subjects), map[string]int{"S1": 2, "S2": 1})
	checkFacets("wrong node chapters", facetMap(byNode.Chapters), map[string]int{"C1": 1, "C2": 1})
	checkFacets("wrong node types", typeMap(byNode.Types), map[string]int{"单选题": 1, "判断题": 1})

	byChapter, err := svc.QuestionFacets(ctx, "p1", dto.QuizQuestionFacetsReq{
		Mode: "wrong", SubjectID: "S1", ChapterID: "C2",
	})
	if err != nil {
		t.Fatalf("wrong facets by chapter: %v", err)
	}
	checkFacets("wrong chapter chapters", facetMap(byChapter.Chapters), map[string]int{"C1": 1, "C2": 1})
	checkFacets("wrong chapter types", typeMap(byChapter.Types), map[string]int{"判断题": 1})

	fav, err := svc.QuestionFacets(ctx, "p1", dto.QuizQuestionFacetsReq{Mode: "favorite"})
	if err != nil {
		t.Fatalf("favorite facets: %v", err)
	}
	checkFacets("favorite subjects", facetMap(fav.Subjects), map[string]int{"S1": 1, "S2": 1})
	checkFacets("favorite chapters", facetMap(fav.Chapters), map[string]int{"C1": 1, "C3": 1})
	checkFacets("favorite types", typeMap(fav.Types), map[string]int{"多选题": 1, "单选题": 1})

	empty, err := svc.QuestionFacets(ctx, "p2", dto.QuizQuestionFacetsReq{Mode: "wrong"})
	if err != nil {
		t.Fatalf("empty wrong facets: %v", err)
	}
	if len(empty.Subjects) != 0 || len(empty.Chapters) != 0 || len(empty.Types) != 0 {
		t.Fatalf("p2 wrong facets must be empty, got %+v", empty)
	}

	normal, err := svc.QuestionFacets(ctx, "p1", dto.QuizQuestionFacetsReq{
		Mode: "chapter", Bank: "oral", SubjectID: "S1",
	})
	if err != nil {
		t.Fatalf("normal facets: %v", err)
	}
	checkFacets("normal subjects", facetMap(normal.Subjects), map[string]int{"S1": 4, "S2": 3})
	checkFacets("normal chapters", facetMap(normal.Chapters), map[string]int{"C1": 2, "C2": 2})
	checkFacets("normal types", typeMap(normal.Types), map[string]int{
		"单选题": 1, "多选题": 1, "判断题": 1, "名词解释": 1,
	})
}

// TestQuizV2StartExamScopePrecedenceAndTypeFilter checks that a non-empty Scope overrides the
// legacy bank/subject/chapter fields and that TypeStrs narrows the assembled paper.
func TestQuizV2StartExamScopePrecedenceAndTypeFilter(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	byScope, err := svc.StartExam(ctx, "p1", dto.QuizExamStartReq{
		Bank: "no-such-bank", SubjectID: "S1", ChapterID: "C1",
		Scope: &dto.QuizPlanScope{Subjects: []string{"S2"}},
		Count: 10,
	})
	if err != nil {
		t.Fatalf("start scope exam: %v", err)
	}
	if byScope.TotalCount != 3 {
		t.Fatalf("scope exam total = %d, want 3", byScope.TotalCount)
	}
	for _, q := range byScope.Questions {
		if q.SubjectID != "S2" {
			t.Fatalf("scope precedence failed: %s subject = %s, want S2", q.QID, q.SubjectID)
		}
	}

	typeOnly, err := svc.StartExam(ctx, "p1", dto.QuizExamStartReq{
		Scope:    &dto.QuizPlanScope{Banks: []string{"oral"}},
		TypeStrs: []string{"多选题"},
		Count:    10,
	})
	if err != nil {
		t.Fatalf("start type-filtered exam: %v", err)
	}
	if typeOnly.TotalCount != 1 || typeOnly.Questions[0].QID != "q2" {
		t.Fatalf("type-filtered exam = %+v, want only q2", typeOnly.Questions)
	}

	legacy, err := svc.StartExam(ctx, "p1", dto.QuizExamStartReq{
		Bank: "oral", SubjectID: "S1", TypeStrs: []string{"判断题"}, Count: 10,
	})
	if err != nil {
		t.Fatalf("start legacy exam: %v", err)
	}
	if legacy.TotalCount != 1 || legacy.Questions[0].QID != "q3" {
		t.Fatalf("legacy type-filtered exam = %+v, want only q3", legacy.Questions)
	}
}

// TestQuizV2AnnotationExplainLimitsAndConcurrency covers the explain track, rune limits, color
// validation, per-anchor cap and serialized overlap checks under concurrent writes.
func TestQuizV2AnnotationExplainLimitsAndConcurrency(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	explain, err := svc.UpsertQuizAnnotation(ctx, "p1", dto.QuizAnnotationUpsertReq{
		AnchorKey: "g-a34", QID: "q1", GroupKey: "g-a34", Field: "explain",
		StartRune: 0, EndRune: 2, Quote: "牙釉", Tail: "质", Note: "解析批注",
	})
	if err != nil {
		t.Fatalf("upsert explain annotation: %v", err)
	}
	if explain.Field != "explain" || explain.AnchorKey != "q1" || explain.Color != "n1" {
		t.Fatalf("explain annotation = %+v, want field explain anchor q1 color n1", explain)
	}

	_, err = svc.UpsertQuizAnnotation(ctx, "p1", dto.QuizAnnotationUpsertReq{
		QID: "q1", Field: "options", StartRune: 0, EndRune: 1,
	})
	if !errors.Is(err, ErrQuizAnnotationInvalidField) ||
		err.Error() != "批注字段必须为 case、stem 或 explain" {
		t.Fatalf("invalid field error = %v", err)
	}
	_, err = svc.UpsertQuizAnnotation(ctx, "p1", dto.QuizAnnotationUpsertReq{
		Field: "explain", StartRune: 0, EndRune: 1,
	})
	if !errors.Is(err, ErrQuizAnnotationMissingQID) {
		t.Fatalf("missing qid error = %v, want ErrQuizAnnotationMissingQID", err)
	}
	_, err = svc.UpsertQuizAnnotation(ctx, "p1", dto.QuizAnnotationUpsertReq{
		QID: "q1", Field: "explain", StartRune: 10, EndRune: 11, Color: "n9",
	})
	if !errors.Is(err, ErrQuizAnnotationInvalidColor) {
		t.Fatalf("invalid color error = %v, want ErrQuizAnnotationInvalidColor", err)
	}
	colored, err := svc.UpsertQuizAnnotation(ctx, "p1", dto.QuizAnnotationUpsertReq{
		QID: "q1", Field: "explain", StartRune: 10, EndRune: 11, Color: " N4 ",
	})
	if err != nil {
		t.Fatalf("upsert normalized color: %v", err)
	}
	if colored.Color != "n4" {
		t.Fatalf("normalized color = %q, want n4", colored.Color)
	}

	// Exact boundary rune counts pass; one rune over fails with ErrQuizAnnotationTooLong.
	maxed, err := svc.UpsertQuizAnnotation(ctx, "p1", dto.QuizAnnotationUpsertReq{
		QID: "q1", Field: "explain", Line: 1, StartRune: 0, EndRune: 1,
		Quote: strings.Repeat("字", 2000),
		Tail:  strings.Repeat("尾", 32),
		Note:  strings.Repeat("注", 4000),
	})
	if err != nil {
		t.Fatalf("boundary rune limits must pass: %v", err)
	}
	_, err = svc.UpsertQuizAnnotation(ctx, "p1", dto.QuizAnnotationUpsertReq{
		QID: "q1", Field: "explain", Line: 2, StartRune: 0, EndRune: 1,
		Quote: strings.Repeat("字", 2001),
	})
	if !errors.Is(err, ErrQuizAnnotationTooLong) {
		t.Fatalf("quote limit error = %v, want ErrQuizAnnotationTooLong", err)
	}
	_, err = svc.UpsertQuizAnnotation(ctx, "p1", dto.QuizAnnotationUpsertReq{
		QID: "q1", Field: "explain", Line: 3, StartRune: 0, EndRune: 1,
		Tail: strings.Repeat("尾", 33),
	})
	if !errors.Is(err, ErrQuizAnnotationTooLong) {
		t.Fatalf("tail limit error = %v, want ErrQuizAnnotationTooLong", err)
	}
	_, err = svc.UpsertQuizAnnotation(ctx, "p1", dto.QuizAnnotationUpsertReq{
		QID: "q1", Field: "explain", Line: 4, StartRune: 0, EndRune: 1,
		Note: strings.Repeat("注", 4001),
	})
	if !errors.Is(err, ErrQuizAnnotationTooLong) {
		t.Fatalf("note limit error = %v, want ErrQuizAnnotationTooLong", err)
	}
	_, err = svc.PatchQuizAnnotation(ctx, "p1", maxed.ID, nil, qv2StrPtr(strings.Repeat("注", 4001)))
	if !errors.Is(err, ErrQuizAnnotationTooLong) {
		t.Fatalf("patch note limit error = %v, want ErrQuizAnnotationTooLong", err)
	}
	_, err = svc.PatchQuizAnnotation(ctx, "p1", maxed.ID, qv2StrPtr("bad"), nil)
	if !errors.Is(err, ErrQuizAnnotationInvalidColor) {
		t.Fatalf("patch color error = %v, want ErrQuizAnnotationInvalidColor", err)
	}

	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	now := time.Now().Unix()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin seed tx: %v", err)
	}
	for i := 0; i < qv2AnnotationMaxPerAnchor; i++ {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO quiz_question_annotations
			   (profile_id, anchor_key, qid, group_key, field, line, start_rune, end_rune,
			    quote, tail, color, note, created_at, updated_at)
			 VALUES ('p1', 'q7', 'q7', '', 'stem', 0, ?, ?, 'q', '', 'n1', '', ?, ?)`,
			i*2, i*2+1, now, now); err != nil {
			tx.Rollback()
			t.Fatalf("seed annotation %d: %v", i, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit seed annotations: %v", err)
	}
	_, err = svc.UpsertQuizAnnotation(ctx, "p1", dto.QuizAnnotationUpsertReq{
		QID: "q7", Field: "stem", Line: 0, StartRune: 1000, EndRune: 1001,
	})
	if !errors.Is(err, ErrQuizAnnotationLimit) {
		t.Fatalf("anchor limit error = %v, want ErrQuizAnnotationLimit", err)
	}

	const workers = 8
	errs := make([]error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = svc.UpsertQuizAnnotation(ctx, "p1", dto.QuizAnnotationUpsertReq{
				QID: "q6", Field: "explain", Line: 0, StartRune: 0, EndRune: 2, Quote: "首选",
			})
		}(i)
	}
	wg.Wait()
	success, overlaps := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrQuizAnnotationOverlap):
			overlaps++
		default:
			t.Fatalf("unexpected concurrent upsert error: %v", err)
		}
	}
	if success != 1 || overlaps != workers-1 {
		t.Fatalf("concurrent upsert = %d success / %d overlap, want 1 / %d", success, overlaps, workers-1)
	}
}

// ── Wave 1A: duplicate marker, quick slash, backfill, queue continuation, ramp, memory ──────

func TestQuizV2DupThreeStateAndSymmetry(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name:        "重复题计划",
		Scope:       dto.QuizPlanScope{Banks: []string{"oral"}},
		DailyNew:    10,
		DailyReview: 10,
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}

	// q1: is_dup=1 with dup_of=q2; q2: is_dup=-1 whitelist; q3: mark then unmark.
	st1, err := svc.UpdateMeta(ctx, "p1", dto.QuizMetaReq{
		QID: "q1", IsDup: qv2BoolPtr(true), DupOf: qv2StrPtr("q2"),
	})
	if err != nil {
		t.Fatalf("mark q1 dup: %v", err)
	}
	if st1.IsDup != 1 || st1.DupOf != "q2" {
		t.Fatalf("q1 state = isDup %d dupOf %q, want 1/q2", st1.IsDup, st1.DupOf)
	}
	st2, err := svc.UpdateMeta(ctx, "p1", dto.QuizMetaReq{QID: "q2", SimDupAllow: qv2BoolPtr(true)})
	if err != nil {
		t.Fatalf("whitelist q2: %v", err)
	}
	if st2.IsDup != -1 {
		t.Fatalf("q2 isDup = %d, want -1", st2.IsDup)
	}
	if _, err := svc.UpdateMeta(ctx, "p1", dto.QuizMetaReq{QID: "q3", IsDup: qv2BoolPtr(true)}); err != nil {
		t.Fatalf("mark q3 dup: %v", err)
	}
	st3, err := svc.UpdateMeta(ctx, "p1", dto.QuizMetaReq{QID: "q3", IsDup: qv2BoolPtr(false)})
	if err != nil {
		t.Fatalf("unmark q3 dup: %v", err)
	}
	if st3.IsDup != 0 {
		t.Fatalf("q3 isDup = %d, want 0", st3.IsDup)
	}

	// qv2SaveState must never overwrite is_dup / dup_of.
	loaded, err := svc.qv2LoadState(ctx, "p1", "q1")
	if err != nil || loaded == nil {
		t.Fatalf("load q1 state: err=%v st=%+v", err, loaded)
	}
	loaded.NoteText = "保留重复标记"
	if err := svc.qv2SaveState(ctx, "p1", *loaded); err != nil {
		t.Fatalf("save q1 state: %v", err)
	}
	reloaded, err := svc.qv2LoadState(ctx, "p1", "q1")
	if err != nil || reloaded == nil {
		t.Fatalf("reload q1 state: err=%v st=%+v", err, reloaded)
	}
	if reloaded.IsDup != 1 || reloaded.DupOf != "q2" || reloaded.NoteText != "保留重复标记" {
		t.Fatalf("qv2SaveState overwrote dup fields: %+v", reloaded)
	}

	// qv2LoadStates and qv2LoadSnapshot load the three states correctly.
	states, err := svc.qv2LoadStates(ctx, "p1", []string{"q1", "q2", "q3"})
	if err != nil {
		t.Fatalf("load states: %v", err)
	}
	if states["q1"].IsDup != 1 || states["q1"].DupOf != "q2" || states["q2"].IsDup != -1 || states["q3"].IsDup != 0 {
		t.Fatalf("load states dup fields wrong: q1=%+v q2=%+v q3=%+v", states["q1"], states["q2"], states["q3"])
	}
	snap, err := svc.qv2LoadSnapshot(ctx, "p1")
	if err != nil {
		t.Fatalf("load snapshot: %v", err)
	}
	if len(snap.dups) != 1 {
		t.Fatalf("snap.dups len = %d, want 1: %+v", len(snap.dups), snap.dups)
	}
	if _, ok := snap.dups["q1"]; !ok {
		t.Fatalf("snap.dups missing q1: %+v", snap.dups)
	}
	if _, ok := snap.dups["q2"]; ok {
		t.Fatalf("snap.dups must not include is_dup=-1 q2")
	}
	if _, ok := snap.simDupAllow["q2"]; !ok {
		t.Fatalf("snap.simDupAllow missing q2: %+v", snap.simDupAllow)
	}
	if _, ok := snap.simDupAllow["q1"]; ok {
		t.Fatalf("snap.simDupAllow must not include is_dup=1 q1")
	}

	// Status tokens: markeddup/mydup filter is_dup=1; dup remains highfreq alias.
	if qv2StatusToken("markeddup", "") != "markeddup" ||
		qv2StatusToken("mydup", "") != "markeddup" ||
		qv2StatusToken("dup", "") != "highfreq" {
		t.Fatalf("status token mapping broken")
	}

	// Default QueryQuestions excludes is_dup=1 (q1) but keeps whitelist q2.
	qresp, err := svc.QueryQuestions(ctx, "p1", dto.QuizQueryReq{Bank: "oral", Limit: 50})
	if err != nil {
		t.Fatalf("query default: %v", err)
	}
	seenDefault := map[string]bool{}
	for _, q := range qresp.Questions {
		seenDefault[q.QID] = true
	}
	if seenDefault["q1"] {
		t.Fatalf("default QueryQuestions must exclude is_dup=1 q1")
	}
	if !seenDefault["q2"] {
		t.Fatalf("default QueryQuestions must keep is_dup=-1 q2")
	}
	// status=markeddup shows q1 only (for restore).
	mresp, err := svc.QueryQuestions(ctx, "p1", dto.QuizQueryReq{Bank: "oral", Status: "markeddup", Limit: 50})
	if err != nil {
		t.Fatalf("query markeddup: %v", err)
	}
	if len(mresp.Questions) != 1 || mresp.Questions[0].QID != "q1" {
		t.Fatalf("markeddup query = %+v, want only q1", qv2QueueQIDs(&dto.QuizPlanQueueResp{Questions: mresp.Questions}))
	}

	// Symmetric exclusion in plan progress: seed q1 (dup) and q4 (normal) as learned + due.
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	now := time.Now().Unix()
	if _, err := db.Exec(`UPDATE quiz_user_state SET attempt_count = 1, status = 1, updated_at = ? WHERE profile_id = 'p1' AND qid = 'q1'`, now); err != nil {
		t.Fatalf("update q1 state: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO quiz_user_state (profile_id, qid, status, attempt_count, is_wrong_book, is_favorite, updated_at)
		VALUES ('p1', 'q4', 1, 1, 0, 0, ?)`, now); err != nil {
		t.Fatalf("insert q4 state: %v", err)
	}
	for _, qid := range []string{"q1", "q4"} {
		if _, err := db.Exec(`INSERT INTO quiz_srs_cards
			(profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at, grade, algo_ver)
			VALUES ('p1', ?, 2, 10, 5, 1, 0, ?, ?, 4, 2)`, qid, now-60, now-86400); err != nil {
			t.Fatalf("insert card %s: %v", qid, err)
		}
	}
	svc.bumpProfileVersion("p1")
	plans, err := svc.ListPlans(ctx, "p1")
	if err != nil || len(plans) != 1 {
		t.Fatalf("list plans: err=%v len=%d", err, len(plans))
	}
	p := plans[0]
	if p.TotalInScope != 6 || p.DupCount != 1 || p.LearnedCount != 1 || p.Unlearned != 5 {
		t.Fatalf("plan progress = total %d dup %d learned %d unlearned %d; want 6/1/1/5",
			p.TotalInScope, p.DupCount, p.LearnedCount, p.Unlearned)
	}
	if p.DueCount != 1 || p.TotalDueInScope != 1 || p.TotalOverdueReview != 1 {
		t.Fatalf("plan due counts = due %d totalDue %d overdue %d; want 1/1/1",
			p.DueCount, p.TotalDueInScope, p.TotalOverdueReview)
	}
	queue, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, qv2QueueKindAll)
	if err != nil {
		t.Fatalf("queue all: %v", err)
	}
	seenQueue := map[string]bool{}
	for _, q := range queue.Questions {
		seenQueue[q.QID] = true
	}
	if seenQueue["q1"] {
		t.Fatalf("plan queue must exclude is_dup=1 q1")
	}
	if !seenQueue["q4"] {
		t.Fatalf("plan queue must include normal due q4")
	}

	// RandomQuestions and StartExam exclude is_dup=1.
	rresp, err := svc.RandomQuestions(ctx, "p1", dto.QuizRandomConfig{
		Scope: dto.QuizPlanScope{Banks: []string{"oral"}}, Count: 100, PreferUndone: false,
	})
	if err != nil {
		t.Fatalf("random questions: %v", err)
	}
	if rresp.TotalInScope != 6 {
		t.Fatalf("random TotalInScope = %d, want 6", rresp.TotalInScope)
	}
	for _, q := range rresp.Questions {
		if q.QID == "q1" {
			t.Fatalf("RandomQuestions must exclude is_dup=1 q1")
		}
	}
	eresp, err := svc.StartExam(ctx, "p1", dto.QuizExamStartReq{Bank: "oral", Count: 100})
	if err != nil {
		t.Fatalf("start exam: %v", err)
	}
	if eresp.TotalCount != 6 {
		t.Fatalf("exam TotalCount = %d, want 6", eresp.TotalCount)
	}
	for _, q := range eresp.Questions {
		if q.QID == "q1" {
			t.Fatalf("StartExam must exclude is_dup=1 q1")
		}
	}
}

func TestQuizV2SimDedupA34AndWhitelist(t *testing.T) {
	env := qv2NewTestEnv(t)
	db, err := sql.Open(gosqlite.DriverName, qv2DSN(env.bankPath, "journal_mode(WAL)", "busy_timeout(5000)"))
	if err != nil {
		t.Fatalf("open bank: %v", err)
	}
	sharedStem := "患者男，45岁，右下后牙缺失半年，要求修复。检查见牙槽嵴低平，以下哪项修复方案最合适？"
	insert := func(qid, group string, seq int, stem string) {
		t.Helper()
		qv2InsertTestQuestion(t, db, "oral", qv2TestQuestion{
			QID: qid, RawID: "raw-" + qid, SubjectID: "S_DUP", SubjectName: "去重学科",
			ChapterID: "C_DUP", ChapterName: "去重章节", TypeStr: "单选题",
			SortOrder: seq, QMode: 1, Difficulty: 2, GroupKey: group, GroupSeq: seq,
			Stem:        stem,
			OptionsJSON: `[{"key":"A","text":"甲"},{"key":"B","text":"乙"}]`,
			Answer:      "A",
		})
	}
	// q8/q9 share group g-dup and identical stem (A3/A4 siblings); q10 is a standalone duplicate;
	// q11 is unrelated; q12..q23 are extra duplicates to exercise the 10-record skip cap.
	insert("q8", "g-dup", 1, sharedStem)
	insert("q9", "g-dup", 2, sharedStem)
	insert("q10", "", 3, sharedStem)
	insert("q11", "", 4, "完全不同的另一个题干内容用于对比测试XYZ")
	for i := 12; i <= 23; i++ {
		insert(fmt.Sprintf("q%d", i), "", i, sharedStem)
	}
	_ = db.Close()

	svc := env.service(t)
	ctx := context.Background()
	prefs := qv2DefaultPrefs()
	prefs.ExpSimDedupEnabled = qv2BoolPtr(true)
	prefs.ExpSimDedupThreshold = 0.85
	if err := svc.SavePrefs(ctx, "p1", prefs); err != nil {
		t.Fatalf("save prefs: %v", err)
	}
	udb, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	now := time.Now().Unix()
	if _, err := udb.Exec(`INSERT INTO quiz_user_state (profile_id, qid, status, attempt_count, is_wrong_book, is_favorite, updated_at)
		VALUES ('p1', 'q8', 1, 1, 0, 0, ?)`, now); err != nil {
		t.Fatalf("seed q8 state: %v", err)
	}
	if _, err := udb.Exec(`INSERT INTO quiz_srs_cards
		(profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at, grade, algo_ver)
		VALUES ('p1', 'q8', 2, 10, 5, 1, 0, ?, ?, 4, 2)`, now+30*fsrsDaySeconds, now); err != nil {
		t.Fatalf("seed q8 card: %v", err)
	}
	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name:        "去重计划",
		Scope:       dto.QuizPlanScope{Subjects: []string{"S_DUP"}},
		DailyNew:    50,
		DailyReview: 10,
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}
	q, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, qv2QueueKindNew)
	if err != nil {
		t.Fatalf("queue new: %v", err)
	}
	seen := map[string]bool{}
	for _, qid := range qv2QueueQIDs(q) {
		seen[qid] = true
	}
	if !seen["q9"] {
		t.Fatalf("same-group sibling q9 must never be skipped by sim dedup: %v", qv2QueueQIDs(q))
	}
	if !seen["q11"] {
		t.Fatalf("unrelated q11 must be kept: %v", qv2QueueQIDs(q))
	}
	if seen["q10"] {
		t.Fatalf("standalone duplicate q10 should be skipped: %v", qv2QueueQIDs(q))
	}
	if len(q.SimDupSkipped) != qv2SimDedupSkipRecordCap {
		t.Fatalf("SimDupSkipped len = %d, want cap %d", len(q.SimDupSkipped), qv2SimDedupSkipRecordCap)
	}
	for _, sk := range q.SimDupSkipped {
		if sk.SimDupOf != "q8" || sk.SimDupScore < 0.85 {
			t.Fatalf("skip record wrong: %+v", sk)
		}
		if qv2RuneLen(sk.StemPreview) > qv2SimDedupStemPreviewLen {
			t.Fatalf("stemPreview rune len = %d, want <= %d", qv2RuneLen(sk.StemPreview), qv2SimDedupStemPreviewLen)
		}
	}

	// Whitelist q10 (is_dup=-1): it must be kept and never skipped.
	if _, err := svc.UpdateMeta(ctx, "p1", dto.QuizMetaReq{QID: "q10", SimDupAllow: qv2BoolPtr(true)}); err != nil {
		t.Fatalf("whitelist q10: %v", err)
	}
	q2, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, qv2QueueKindNew)
	if err != nil {
		t.Fatalf("queue new after whitelist: %v", err)
	}
	seen2 := map[string]bool{}
	for _, qid := range qv2QueueQIDs(q2) {
		seen2[qid] = true
	}
	if !seen2["q10"] {
		t.Fatalf("whitelisted q10 must be kept: %v", qv2QueueQIDs(q2))
	}
}

func TestQuizV2QuickSlashAndRetract(t *testing.T) {
	t.Run("trigger_and_retract", func(t *testing.T) {
		env := qv2NewTestEnv(t)
		svc := env.service(t)
		ctx := context.Background()
		prefs := qv2DefaultPrefs()
		prefs.QuickSlashEnabled = qv2BoolPtr(true)
		if err := svc.SavePrefs(ctx, "p1", prefs); err != nil {
			t.Fatalf("save prefs: %v", err)
		}
		plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			Name: "快斩计划", Scope: dto.QuizPlanScope{Banks: []string{"oral"}},
			DailyNew: 10, DailyReview: 10,
		})
		if err != nil {
			t.Fatalf("upsert plan: %v", err)
		}
		now := time.Now().Unix()
		resp, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
			QID: "q1", Choice: "A", Mode: "plan", PlanID: plan.PlanID, ElapsedMs: 2000,
		})
		if err != nil {
			t.Fatalf("submit q1: %v", err)
		}
		if !resp.QuickSlashed || !resp.Correct {
			t.Fatalf("q1 quickSlash=%v correct=%v, want true/true", resp.QuickSlashed, resp.Correct)
		}
		if resp.UserState.GraduatedReason != "quick" || resp.UserState.DirectMasterCount != 1 || resp.UserState.CleanStreak != 0 {
			t.Fatalf("q1 state wrong: %+v", resp.UserState)
		}
		if resp.SRS == nil || resp.SRS.Stability != 3650 || resp.SRS.LastInterval != 3650 || resp.SRS.GraduatedReason != "quick" {
			t.Fatalf("q1 SRS wrong: %+v", resp.SRS)
		}
		if resp.SRS.DueAt < now+3649*fsrsDaySeconds || resp.SRS.DueAt > now+3651*fsrsDaySeconds {
			t.Fatalf("q1 dueAt = %d, want ~now+3650d", resp.SRS.DueAt)
		}
		l := qv2LastLog(t, svc, "p1", "q1")
		if l.Flags&qv2FlagQuickSlash == 0 {
			t.Fatalf("q1 log flags = %d, missing qv2FlagQuickSlash", l.Flags)
		}
		newDone, reviewDone, _, _, err := svc.qv2TodayLog(ctx, "p1", plan.PlanID, now, 2, qv2DefaultTimezone)
		if err != nil || newDone != 1 || reviewDone != 0 {
			t.Fatalf("today log = new %d review %d err %v, want 1/0", newDone, reviewDone, err)
		}

		// Negative cases: too fast, wrong mode, subjective, learned action, >5s.
		neg := []struct {
			qid string
			req dto.QuizAnswerReq
		}{
			{"q2", dto.QuizAnswerReq{QID: "q2", Choice: "AB", Mode: "plan", PlanID: plan.PlanID, ElapsedMs: 1000}},
			{"q3", dto.QuizAnswerReq{QID: "q3", Choice: "B", Mode: "random", PlanID: plan.PlanID, ElapsedMs: 2000}},
			{"q4", dto.QuizAnswerReq{QID: "q4", Rating: FSRSRatingGood, Mode: "plan", PlanID: plan.PlanID, ElapsedMs: 2000}},
			{"q5", dto.QuizAnswerReq{QID: "q5", Choice: "B", Mode: "plan", PlanID: plan.PlanID, Action: "learned", ElapsedMs: 2000}},
			{"q7", dto.QuizAnswerReq{QID: "q7", Choice: "A", Mode: "plan", PlanID: plan.PlanID, ElapsedMs: 6000}},
		}
		for _, tc := range neg {
			r, err := svc.SubmitAnswer(ctx, "p1", tc.req)
			if err != nil {
				t.Fatalf("submit %s: %v", tc.qid, err)
			}
			if r.QuickSlashed {
				t.Fatalf("%s must not quick-slash: %+v", tc.qid, r)
			}
			if r.UserState.GraduatedReason == "quick" {
				t.Fatalf("%s graduatedReason must not be quick", tc.qid)
			}
		}

		// Retract the quick-slash answer: card deleted, quick reason and directMaster rolled back.
		ret, err := svc.RetractAnswer(ctx, "p1", dto.QuizRetractReq{
			QID: "q1", AttemptID: resp.AttemptID, Reason: "undo_learned", PlanID: plan.PlanID,
		})
		if err != nil {
			t.Fatalf("retract q1: %v", err)
		}
		if !ret.OK || !ret.Reverted || ret.RestoredSRS != nil {
			t.Fatalf("retract q1 = ok %v reverted %v srs %+v, want ok/reverted/nil", ret.OK, ret.Reverted, ret.RestoredSRS)
		}
		if ret.RestoredUserState.GraduatedReason != "" || ret.RestoredUserState.DirectMasterCount != 0 || ret.RestoredUserState.AttemptCount != 0 {
			t.Fatalf("retract q1 state wrong: %+v", ret.RestoredUserState)
		}
		card, err := svc.qv2LoadCard(ctx, "p1", "q1")
		if err != nil || qv2CardExists(card) {
			t.Fatalf("q1 card should be deleted after retract: err=%v card=%+v", err, card)
		}
	})

	t.Run("not_counted_in_direct_master_guard", func(t *testing.T) {
		env := qv2NewTestEnv(t)
		qv2SeedBigSubject(t, env, "S_QS", "C_QS", 20)
		svc := env.service(t)
		ctx := context.Background()
		prefs := qv2DefaultPrefs()
		prefs.QuickSlashEnabled = qv2BoolPtr(true)
		if err := svc.SavePrefs(ctx, "p1", prefs); err != nil {
			t.Fatalf("save prefs: %v", err)
		}
		plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			Name: "快斩频控", Scope: dto.QuizPlanScope{Subjects: []string{"S_QS"}},
			DailyNew: 30, DailyReview: 10,
		})
		if err != nil {
			t.Fatalf("upsert plan: %v", err)
		}
		for i := 1; i <= 16; i++ {
			qid := fmt.Sprintf("big-%04d", i)
			r, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
				QID: qid, Choice: "A", Mode: "plan", PlanID: plan.PlanID, ElapsedMs: 2000,
			})
			if err != nil {
				t.Fatalf("submit %s: %v", qid, err)
			}
			if !r.QuickSlashed {
				t.Fatalf("%s did not quick-slash", qid)
			}
			l := qv2LastLog(t, svc, "p1", qid)
			if l.Flags&qv2FlagAnomaly != 0 {
				t.Fatalf("%s tripped anomaly flag (flags=%d); quick slash must not feed directMaster bucket", qid, l.Flags)
			}
		}
	})
}

func TestQuizV2BackfillDailyLogsStreamingAndWindow(t *testing.T) {
	t.Run("minExistingDayNonEmpty", func(t *testing.T) {
		env := qv2NewTestEnv(t)
		raw, err := sql.Open(gosqlite.DriverName, qv2DSN(env.userPath, "journal_mode(WAL)", "busy_timeout(5000)"))
		if err != nil {
			t.Fatalf("open raw user db: %v", err)
		}
		mustExec := func(q string, args ...any) {
			t.Helper()
			if _, err := raw.Exec(q, args...); err != nil {
				t.Fatalf("raw exec %q: %v", q, err)
			}
		}
		mustExec(`CREATE TABLE quiz_review_log (
			id TEXT PRIMARY KEY, profile_id TEXT NOT NULL, qid TEXT NOT NULL,
			at INTEGER NOT NULL DEFAULT 0, source TEXT NOT NULL DEFAULT '',
			grade INTEGER NOT NULL DEFAULT 0, is_flashback INTEGER NOT NULL DEFAULT 0,
			state_before INTEGER NOT NULL DEFAULT 0, reps_before INTEGER NOT NULL DEFAULT 0,
			retracted INTEGER NOT NULL DEFAULT 0, plan_id TEXT NOT NULL DEFAULT '',
			elapsed_ms INTEGER NOT NULL DEFAULT 0, flags INTEGER NOT NULL DEFAULT 0)`)
		mustExec(`CREATE TABLE quiz_plan_daily_logs (
			profile_id TEXT NOT NULL, plan_id TEXT NOT NULL, day_ymd TEXT NOT NULL,
			new_done INTEGER NOT NULL DEFAULT 0, review_done INTEGER NOT NULL DEFAULT 0,
			correct_done INTEGER NOT NULL DEFAULT 0, wrong_done INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (profile_id, plan_id, day_ymd))`)
		mustExec(`CREATE TABLE quiz_profile_daily_stats (
			profile_id TEXT NOT NULL, day_ymd TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0,
			correct_count INTEGER NOT NULL DEFAULT 0, valid_elapsed_ms INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (profile_id, day_ymd))`)
		mustExec(`CREATE TABLE quiz_user_prefs (
			profile_id TEXT PRIMARY KEY, prefs_json TEXT NOT NULL DEFAULT '{}', updated_at INTEGER NOT NULL DEFAULT 0)`)
		mustExec(`INSERT INTO quiz_user_prefs (profile_id, prefs_json, updated_at)
			VALUES ('p1', '{"refreshHour":2,"timezone":"Invalid/Zone"}', 1700000000)`)

		now := time.Now()
		base := time.Date(now.Year(), now.Month(), now.Day(), 2, 0, 0, 0, time.Local)
		dayAt := func(offset int) (string, int64) {
			tm := base.AddDate(0, 0, offset).Add(time.Hour)
			return tm.Format(qv2DayLayout), tm.Unix()
		}
		dMinus4, atMinus4 := dayAt(-4)
		dMinus3, atMinus3 := dayAt(-3)
		dMinus2, atMinus2 := dayAt(-2)
		dMinus1, atMinus1 := dayAt(-1)

		// Existing plan log at D-1 (minExistingDay = D-1) and profile stats at D-2.
		mustExec(`INSERT INTO quiz_plan_daily_logs (profile_id, plan_id, day_ymd, new_done, review_done, correct_done, wrong_done)
			VALUES ('p1', 'plan1', ?, 5, 0, 0, 0)`, dMinus1)
		mustExec(`INSERT INTO quiz_profile_daily_stats (profile_id, day_ymd, attempts, correct_count, valid_elapsed_ms)
			VALUES ('p1', ?, 7, 7, 0)`, dMinus2)

		insertLog := func(id, qid string, at int64, source string, grade, repsBefore, stateBefore, retracted, flashback int, planID string, elapsedMs int64) {
			mustExec(`INSERT INTO quiz_review_log
				(id, profile_id, qid, at, source, grade, is_flashback, state_before, reps_before, retracted, plan_id, elapsed_ms, flags)
				VALUES (?, 'p1', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
				id, qid, at, source, grade, flashback, stateBefore, repsBefore, retracted, planID, elapsedMs)
		}
		insertLog("l1", "q1", atMinus3, "answer", 4, 0, 0, 0, 0, "plan1", 2000)
		insertLog("l2", "q2", atMinus3, "answer", 4, 0, 0, 1, 0, "plan1", 2000)
		insertLog("l3", "q3", atMinus3, "answer", 4, 0, 0, 0, 1, "plan1", 2000)
		insertLog("l4", "q4", atMinus3, "adjust", 4, 0, 0, 0, 0, "plan1", 2000)
		insertLog("l5", "q5", atMinus3, "retract", 4, 0, 0, 0, 0, "plan1", 2000)
		insertLog("l6", "q6", atMinus3, "undo_learned", 4, 0, 0, 0, 0, "plan1", 2000)
		insertLog("l7", "q7", atMinus2, "answer", 1, 1, 2, 0, 0, "plan1", 4000)
		insertLog("l8", "q8", atMinus1, "answer", 4, 0, 0, 0, 0, "plan1", 2000)
		insertLog("l9", "q9", atMinus4, "answer", 4, 0, 0, 0, 0, "plan1", 3000)
		_ = raw.Close()

		svc := env.service(t)
		db, err := svc.writeDB()
		if err != nil {
			t.Fatalf("user db: %v", err)
		}
		getPlan := func(ymd string) (newDone, reviewDone, correctDone, wrongDone int, ok bool) {
			err := db.QueryRow(`SELECT new_done, review_done, correct_done, wrong_done
				FROM quiz_plan_daily_logs WHERE profile_id = 'p1' AND plan_id = 'plan1' AND day_ymd = ?`, ymd).
				Scan(&newDone, &reviewDone, &correctDone, &wrongDone)
			if errors.Is(err, sql.ErrNoRows) {
				return 0, 0, 0, 0, false
			}
			if err != nil {
				t.Fatalf("query plan log %s: %v", ymd, err)
			}
			return newDone, reviewDone, correctDone, wrongDone, true
		}
		if n, r, c, w, ok := getPlan(dMinus1); !ok || n != 5 || r != 0 || c != 0 || w != 0 {
			t.Fatalf("existing D-1 plan log overwritten: %d/%d/%d/%d ok=%v", n, r, c, w, ok)
		}
		if n, r, c, w, ok := getPlan(dMinus3); !ok || n != 1 || r != 0 || c != 1 || w != 0 {
			t.Fatalf("D-3 plan log = %d/%d/%d/%d ok=%v, want 1/0/1/0", n, r, c, w, ok)
		}
		if n, r, c, w, ok := getPlan(dMinus2); !ok || n != 0 || r != 1 || c != 0 || w != 1 {
			t.Fatalf("D-2 plan log = %d/%d/%d/%d ok=%v, want 0/1/0/1", n, r, c, w, ok)
		}
		if n, r, c, w, ok := getPlan(dMinus4); !ok || n != 1 || r != 0 || c != 1 || w != 0 {
			t.Fatalf("D-4 plan log = %d/%d/%d/%d ok=%v, want 1/0/1/0", n, r, c, w, ok)
		}

		getProfile := func(ymd string) (attempts, correct, validMs int, ok bool) {
			err := db.QueryRow(`SELECT attempts, correct_count, valid_elapsed_ms
				FROM quiz_profile_daily_stats WHERE profile_id = 'p1' AND day_ymd = ?`, ymd).
				Scan(&attempts, &correct, &validMs)
			if errors.Is(err, sql.ErrNoRows) {
				return 0, 0, 0, false
			}
			if err != nil {
				t.Fatalf("query profile stats %s: %v", ymd, err)
			}
			return attempts, correct, validMs, true
		}
		if a, c, _, ok := getProfile(dMinus2); !ok || a != 7 || c != 7 {
			t.Fatalf("existing D-2 profile stats overwritten: %d/%d ok=%v", a, c, ok)
		}
		if a, c, ms, ok := getProfile(dMinus3); !ok || a != 1 || c != 1 || ms != 2000 {
			t.Fatalf("D-3 profile stats = %d/%d/%d ok=%v, want 1/1/2000", a, c, ms, ok)
		}
		if a, c, ms, ok := getProfile(dMinus4); !ok || a != 1 || c != 1 || ms != 3000 {
			t.Fatalf("D-4 profile stats = %d/%d/%d ok=%v, want 1/1/3000", a, c, ms, ok)
		}
		if _, _, _, ok := getProfile(dMinus1); ok {
			t.Fatalf("D-1 profile stats must not be backfilled when minExistingDay=%s", dMinus2)
		}
		var metaVal string
		if err := db.QueryRow(`SELECT value FROM quiz_schema_meta WHERE key = 'backfill_daily_logs_v1'`).Scan(&metaVal); err != nil || metaVal != "done" {
			t.Fatalf("schema meta = %q err=%v, want done", metaVal, err)
		}
		// Idempotent second call must not duplicate rows or alter counts.
		if err := qv2EnsureUserSchema(db); err != nil {
			t.Fatalf("second ensure: %v", err)
		}
		if n, r, c, w, ok := getPlan(dMinus3); !ok || n != 1 || r != 0 || c != 1 || w != 0 {
			t.Fatalf("D-3 plan log changed after idempotent ensure: %d/%d/%d/%d ok=%v", n, r, c, w, ok)
		}
	})

	t.Run("minExistingDayEmpty", func(t *testing.T) {
		env := qv2NewTestEnv(t)
		raw, err := sql.Open(gosqlite.DriverName, qv2DSN(env.userPath, "journal_mode(WAL)", "busy_timeout(5000)"))
		if err != nil {
			t.Fatalf("open raw user db: %v", err)
		}
		mustExec := func(q string, args ...any) {
			t.Helper()
			if _, err := raw.Exec(q, args...); err != nil {
				t.Fatalf("raw exec %q: %v", q, err)
			}
		}
		mustExec(`CREATE TABLE quiz_review_log (
			id TEXT PRIMARY KEY, profile_id TEXT NOT NULL, qid TEXT NOT NULL,
			at INTEGER NOT NULL DEFAULT 0, source TEXT NOT NULL DEFAULT '',
			grade INTEGER NOT NULL DEFAULT 0, is_flashback INTEGER NOT NULL DEFAULT 0,
			state_before INTEGER NOT NULL DEFAULT 0, reps_before INTEGER NOT NULL DEFAULT 0,
			retracted INTEGER NOT NULL DEFAULT 0, plan_id TEXT NOT NULL DEFAULT '',
			elapsed_ms INTEGER NOT NULL DEFAULT 0, flags INTEGER NOT NULL DEFAULT 0)`)
		mustExec(`CREATE TABLE quiz_plan_daily_logs (
			profile_id TEXT NOT NULL, plan_id TEXT NOT NULL, day_ymd TEXT NOT NULL,
			new_done INTEGER NOT NULL DEFAULT 0, review_done INTEGER NOT NULL DEFAULT 0,
			correct_done INTEGER NOT NULL DEFAULT 0, wrong_done INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (profile_id, plan_id, day_ymd))`)
		mustExec(`CREATE TABLE quiz_profile_daily_stats (
			profile_id TEXT NOT NULL, day_ymd TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0,
			correct_count INTEGER NOT NULL DEFAULT 0, valid_elapsed_ms INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (profile_id, day_ymd))`)
		mustExec(`CREATE TABLE quiz_user_prefs (
			profile_id TEXT PRIMARY KEY, prefs_json TEXT NOT NULL DEFAULT '{}', updated_at INTEGER NOT NULL DEFAULT 0)`)
		mustExec(`INSERT INTO quiz_user_prefs (profile_id, prefs_json, updated_at)
			VALUES ('p1', '{"refreshHour":2,"timezone":"Invalid/Zone"}', 1700000000)`)

		now := time.Now()
		base := time.Date(now.Year(), now.Month(), now.Day(), 2, 0, 0, 0, time.Local)
		dayAt := func(offset int) (string, int64) {
			tm := base.AddDate(0, 0, offset).Add(time.Hour)
			return tm.Format(qv2DayLayout), tm.Unix()
		}
		dMinus2, atMinus2 := dayAt(-2)
		dMinus1, atMinus1 := dayAt(-1)
		if _, err := raw.Exec(`INSERT INTO quiz_review_log
			(id, profile_id, qid, at, source, grade, is_flashback, state_before, reps_before, retracted, plan_id, elapsed_ms, flags)
			VALUES ('a1', 'p1', 'q1', ?, 'answer', 4, 0, 0, 0, 0, 'plan1', 2000, 0),
			       ('a2', 'p1', 'q2', ?, 'answer', 1, 0, 2, 1, 0, 'plan1', 4000, 0)`,
			atMinus2, atMinus1); err != nil {
			t.Fatalf("seed logs: %v", err)
		}
		_ = raw.Close()

		svc := env.service(t)
		db, err := svc.writeDB()
		if err != nil {
			t.Fatalf("user db: %v", err)
		}
		var n, r, c, w int
		if err := db.QueryRow(`SELECT new_done, review_done, correct_done, wrong_done FROM quiz_plan_daily_logs
			WHERE profile_id = 'p1' AND plan_id = 'plan1' AND day_ymd = ?`, dMinus2).Scan(&n, &r, &c, &w); err != nil {
			t.Fatalf("query D-2 plan log: %v", err)
		}
		if n != 1 || r != 0 || c != 1 || w != 0 {
			t.Fatalf("D-2 plan log = %d/%d/%d/%d, want 1/0/1/0", n, r, c, w)
		}
		if err := db.QueryRow(`SELECT new_done, review_done, correct_done, wrong_done FROM quiz_plan_daily_logs
			WHERE profile_id = 'p1' AND plan_id = 'plan1' AND day_ymd = ?`, dMinus1).Scan(&n, &r, &c, &w); err != nil {
			t.Fatalf("query D-1 plan log: %v", err)
		}
		if n != 0 || r != 1 || c != 0 || w != 1 {
			t.Fatalf("D-1 plan log = %d/%d/%d/%d, want 0/1/0/1", n, r, c, w)
		}
		var attempts, correct, validMs int
		if err := db.QueryRow(`SELECT attempts, correct_count, valid_elapsed_ms FROM quiz_profile_daily_stats
			WHERE profile_id = 'p1' AND day_ymd = ?`, dMinus2).Scan(&attempts, &correct, &validMs); err != nil {
			t.Fatalf("query D-2 profile stats: %v", err)
		}
		if attempts != 1 || correct != 1 || validMs != 2000 {
			t.Fatalf("D-2 profile stats = %d/%d/%d, want 1/1/2000", attempts, correct, validMs)
		}
		if err := db.QueryRow(`SELECT attempts, correct_count, valid_elapsed_ms FROM quiz_profile_daily_stats
			WHERE profile_id = 'p1' AND day_ymd = ?`, dMinus1).Scan(&attempts, &correct, &validMs); err != nil {
			t.Fatalf("query D-1 profile stats: %v", err)
		}
		if attempts != 1 || correct != 0 || validMs != 4000 {
			t.Fatalf("D-1 profile stats = %d/%d/%d, want 1/0/4000", attempts, correct, validMs)
		}
		if err := qv2EnsureUserSchema(db); err != nil {
			t.Fatalf("second ensure: %v", err)
		}
	})

	t.Run("analyticsWindowAndPreLogHistory", func(t *testing.T) {
		env := qv2NewTestEnv(t)
		svc := env.service(t)
		ctx := context.Background()
		plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			Name: "窗口分析", Scope: dto.QuizPlanScope{Banks: []string{"oral"}},
			DailyNew: 2, DailyReview: 10,
		})
		if err != nil {
			t.Fatalf("upsert plan: %v", err)
		}
		now := time.Now().Unix()
		todayYmd, dayStartUnix, _ := qv2StudyDayBounds(now, 2)
		dayAt := func(offset int) string {
			return time.Unix(dayStartUnix+int64(offset)*fsrsDaySeconds, 0).Format(qv2DayLayout)
		}
		db, err := svc.writeDB()
		if err != nil {
			t.Fatalf("user db: %v", err)
		}
		seedLog := func(offset, newDone, revDone, okDone, badDone int) {
			t.Helper()
			if _, err := db.Exec(`INSERT INTO quiz_plan_daily_logs
				(profile_id, plan_id, day_ymd, new_done, review_done, correct_done, wrong_done)
				VALUES ('p1', ?, ?, ?, ?, ?, ?)`, plan.PlanID, dayAt(offset), newDone, revDone, okDone, badDone); err != nil {
				t.Fatalf("seed log %d: %v", offset, err)
			}
		}
		seedLog(0, 2, 2, 3, 1)
		seedLog(-1, 3, 1, 4, 0)
		seedLog(-2, 1, 1, 1, 1)
		seedLog(-5, 2, 0, 2, 0)
		stateAt := time.Unix(dayStartUnix-10*fsrsDaySeconds, 0).Unix() + 3600
		if _, err := db.Exec(`INSERT INTO quiz_user_state
			(profile_id, qid, status, attempt_count, updated_at) VALUES ('p1', 'q1', 1, 1, ?)`, stateAt); err != nil {
			t.Fatalf("seed state: %v", err)
		}
		svc.bumpProfileVersion("p1")
		got14, err := svc.GetPlanAnalyticsWindow(ctx, "p1", plan.PlanID, 14)
		if err != nil {
			t.Fatalf("analytics 14: %v", err)
		}
		if got14.WindowDays != 14 || len(got14.Trend14d) != 14 {
			t.Fatalf("14d window = %d / len %d, want 14/14", got14.WindowDays, len(got14.Trend14d))
		}
		if got14.EarliestStateAt != stateAt || !got14.HasPreLogHistory || got14.EarliestDayYmd == "" {
			t.Fatalf("14d history fields = day=%q stateAt=%d preLog=%v", got14.EarliestDayYmd, got14.EarliestStateAt, got14.HasPreLogHistory)
		}
		if got14.Summary.AvgDaily != qv2Round2(12.0/11.0) {
			t.Fatalf("14d AvgDaily = %v, want %v (denom min(14,11))", got14.Summary.AvgDaily, qv2Round2(12.0/11.0))
		}
		got30, err := svc.GetPlanAnalyticsWindow(ctx, "p1", plan.PlanID, 30)
		if err != nil {
			t.Fatalf("analytics 30: %v", err)
		}
		if got30.WindowDays != 30 || len(got30.Trend14d) != 30 || got30.Summary.AvgDaily != qv2Round2(12.0/11.0) {
			t.Fatalf("30d window = %d len=%d avg=%v", got30.WindowDays, len(got30.Trend14d), got30.Summary.AvgDaily)
		}
		gotAll, err := svc.GetPlanAnalyticsWindow(ctx, "p1", plan.PlanID, 0)
		if err != nil {
			t.Fatalf("analytics 0: %v", err)
		}
		if gotAll.WindowDays != 11 || len(gotAll.Trend14d) != 11 || gotAll.Summary.AvgDaily != qv2Round2(12.0/11.0) {
			t.Fatalf("all-history window = %d len=%d avg=%v, want 11/11/%.2f", gotAll.WindowDays, len(gotAll.Trend14d), gotAll.Summary.AvgDaily, qv2Round2(12.0/11.0))
		}
		if todayYmd == "" {
			t.Fatal("todayYmd empty")
		}
	})
}

func TestQuizV2QueueExcludeHasMoreAndExtraGroup(t *testing.T) {
	t.Run("exclude_and_hasmore", func(t *testing.T) {
		env := qv2NewTestEnv(t)
		qv2SeedBigSubject(t, env, "S_Q", "C_Q", 130)
		svc := env.service(t)
		ctx := context.Background()
		plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			Name: "续拉队列", Scope: dto.QuizPlanScope{Subjects: []string{"S_Q"}},
			DailyNew: 500, DailyReview: 10,
		})
		if err != nil {
			t.Fatalf("upsert plan: %v", err)
		}
		first, err := svc.GetPlanQueueByKindExclude(ctx, "p1", plan.PlanID, qv2QueueKindNew, nil)
		if err != nil {
			t.Fatalf("first queue: %v", err)
		}
		if first.NewCount != 100 || len(first.Questions) != 100 || !first.HasMore || first.RemainingNew != 30 || first.TotalRemaining != 30 || first.RemainingReview != 0 {
			t.Fatalf("first queue = new %d q %d hasMore %v remNew %d remRev %d total %d",
				first.NewCount, len(first.Questions), first.HasMore, first.RemainingNew, first.RemainingReview, first.TotalRemaining)
		}
		firstQIDs := qv2QueueQIDs(first)
		second, err := svc.GetPlanQueueByKindExclude(ctx, "p1", plan.PlanID, qv2QueueKindNew, firstQIDs)
		if err != nil {
			t.Fatalf("second queue: %v", err)
		}
		if second.NewCount != 30 || len(second.Questions) != 30 || second.HasMore || second.RemainingNew != 0 || second.TotalRemaining != 0 {
			t.Fatalf("second queue = new %d q %d hasMore %v remNew %d total %d",
				second.NewCount, len(second.Questions), second.HasMore, second.RemainingNew, second.TotalRemaining)
		}
		seen := map[string]bool{}
		for _, qid := range firstQIDs {
			seen[qid] = true
		}
		for _, qid := range qv2QueueQIDs(second) {
			if seen[qid] {
				t.Fatalf("second queue repeated excluded qid %s", qid)
			}
		}
		// Exclude cap is 120: passing all 130 leaves only the last 10.
		allExclude := make([]string, 0, 130)
		for i := 1; i <= 130; i++ {
			allExclude = append(allExclude, fmt.Sprintf("big-%04d", i))
		}
		capped, err := svc.GetPlanQueueByKindExclude(ctx, "p1", plan.PlanID, qv2QueueKindNew, allExclude)
		if err != nil {
			t.Fatalf("capped exclude queue: %v", err)
		}
		if capped.NewCount != 10 || capped.HasMore {
			t.Fatalf("capped exclude queue = new %d hasMore %v, want 10/false", capped.NewCount, capped.HasMore)
		}
	})

	t.Run("a34_not_split_on_soft_overflow", func(t *testing.T) {
		env := qv2NewTestEnv(t)
		db, err := sql.Open(gosqlite.DriverName, qv2DSN(env.bankPath, "journal_mode(WAL)", "busy_timeout(5000)"))
		if err != nil {
			t.Fatalf("open bank: %v", err)
		}
		insert := func(qid, group string, seq int) {
			t.Helper()
			qv2InsertTestQuestion(t, db, "oral", qv2TestQuestion{
				QID: qid, RawID: "raw-" + qid, SubjectID: "S_G", SubjectName: "题组学科",
				ChapterID: "C_G", ChapterName: "题组章节", TypeStr: "单选题",
				SortOrder: seq, QMode: 1, Difficulty: 2, GroupKey: group, GroupSeq: seq,
				Stem:        fmt.Sprintf("题组测试题干 %d", seq),
				OptionsJSON: `[{"key":"A","text":"甲"},{"key":"B","text":"乙"}]`,
				Answer:      "A",
			})
		}
		seq := 1
		for i := 1; i <= 98; i++ {
			insert(fmt.Sprintf("g-%04d", seq), "", seq)
			seq++
		}
		groupQIDs := []string{}
		for i := 1; i <= 5; i++ {
			qid := fmt.Sprintf("g-%04d", seq)
			groupQIDs = append(groupQIDs, qid)
			insert(qid, "g-cross", seq)
			seq++
		}
		for i := 1; i <= 4; i++ {
			insert(fmt.Sprintf("g-%04d", seq), "", seq)
			seq++
		}
		_ = db.Close()

		svc := env.service(t)
		ctx := context.Background()
		plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			Name: "题组软溢出", Scope: dto.QuizPlanScope{Subjects: []string{"S_G"}},
			DailyNew: 500, DailyReview: 10,
		})
		if err != nil {
			t.Fatalf("upsert plan: %v", err)
		}
		q, err := svc.GetPlanQueueByKindExclude(ctx, "p1", plan.PlanID, qv2QueueKindNew, nil)
		if err != nil {
			t.Fatalf("queue new: %v", err)
		}
		if !q.SoftOverflow {
			t.Fatalf("expected SoftOverflow for crossing A3/A4 group: %+v", q)
		}
		if q.NewCount <= 100 || q.NewCount > 105 {
			t.Fatalf("soft overflow newCount = %d, want 101..105", q.NewCount)
		}
		seen := map[string]bool{}
		for _, qid := range qv2QueueQIDs(q) {
			seen[qid] = true
		}
		for _, gq := range groupQIDs {
			if !seen[gq] {
				t.Fatalf("A3/A4 group member %s was split from first batch: %v", gq, qv2QueueQIDs(q))
			}
		}
		if !q.HasMore || q.TotalRemaining != 4 {
			t.Fatalf("after soft overflow = hasMore %v totalRemaining %d, want true/4", q.HasMore, q.TotalRemaining)
		}
		next, err := svc.GetPlanQueueByKindExclude(ctx, "p1", plan.PlanID, qv2QueueKindNew, qv2QueueQIDs(q))
		if err != nil {
			t.Fatalf("next queue: %v", err)
		}
		if next.NewCount != 4 || next.HasMore {
			t.Fatalf("next queue = new %d hasMore %v, want 4/false", next.NewCount, next.HasMore)
		}
	})

	t.Run("extra_group_breaks_daily_new", func(t *testing.T) {
		env := qv2NewTestEnv(t)
		qv2SeedBigSubject(t, env, "S_X", "C_X", 130)
		svc := env.service(t)
		ctx := context.Background()
		plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			Name: "加餐组", Scope: dto.QuizPlanScope{Subjects: []string{"S_X"}},
			DailyNew: 5, DailyReview: 5,
		})
		if err != nil {
			t.Fatalf("upsert plan: %v", err)
		}
		eg, err := svc.GetPlanExtraGroup(ctx, "p1", plan.PlanID, 10)
		if err != nil {
			t.Fatalf("extra group: %v", err)
		}
		if !eg.IsExtraGroup || eg.HasMore || eg.NewCount != 10 || len(eg.Questions) != 10 {
			t.Fatalf("extra group = isExtra %v hasMore %v new %d q %d, want true/false/10/10",
				eg.IsExtraGroup, eg.HasMore, eg.NewCount, len(eg.Questions))
		}
		// Size clamping: 0 -> prefs default 10; 1 -> 5; 100 -> 20.
		egDefault, err := svc.GetPlanExtraGroup(ctx, "p1", plan.PlanID, 0)
		if err != nil || egDefault.NewCount != 10 {
			t.Fatalf("extra group default size = %d err=%v, want 10", egDefault.NewCount, err)
		}
		egMin, err := svc.GetPlanExtraGroup(ctx, "p1", plan.PlanID, 1)
		if err != nil || egMin.NewCount != 5 {
			t.Fatalf("extra group min clamp = %d err=%v, want 5", egMin.NewCount, err)
		}
		egMax, err := svc.GetPlanExtraGroup(ctx, "p1", plan.PlanID, 100)
		if err != nil || egMax.NewCount != 20 {
			t.Fatalf("extra group max clamp = %d err=%v, want 20", egMax.NewCount, err)
		}
	})

	t.Run("extra_group_fills_reviews_and_excludes_dup", func(t *testing.T) {
		env := qv2NewTestEnv(t)
		qv2SeedBigSubject(t, env, "S_E", "C_E", 14)
		svc := env.service(t)
		ctx := context.Background()
		db, err := svc.writeDB()
		if err != nil {
			t.Fatalf("user db: %v", err)
		}
		now := time.Now().Unix()
		// big-0001..big-0010 are due cards; big-0002 is marked duplicate (is_dup=1).
		for i := 1; i <= 10; i++ {
			qid := fmt.Sprintf("big-%04d", i)
			if _, err := db.Exec(`INSERT INTO quiz_srs_cards
				(profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at, grade, algo_ver)
				VALUES ('p1', ?, 2, 10, 5, 1, 0, ?, ?, 4, 2)`, qid, now-60, now-86400); err != nil {
				t.Fatalf("seed due card %s: %v", qid, err)
			}
		}
		if _, err := db.Exec(`INSERT INTO quiz_user_state (profile_id, qid, status, is_dup, updated_at)
			VALUES ('p1', 'big-0002', 1, 1, ?)
			ON CONFLICT(profile_id, qid) DO UPDATE SET is_dup = 1`, now); err != nil {
			t.Fatalf("mark dup big-0002: %v", err)
		}
		plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			Name: "加餐补复习", Scope: dto.QuizPlanScope{Subjects: []string{"S_E"}},
			DailyNew: 1, DailyReview: 1,
		})
		if err != nil {
			t.Fatalf("upsert plan: %v", err)
		}
		eg, err := svc.GetPlanExtraGroup(ctx, "p1", plan.PlanID, 10)
		if err != nil {
			t.Fatalf("extra group: %v", err)
		}
		if !eg.IsExtraGroup || eg.HasMore || eg.NewCount != 4 || eg.ReviewCount != 6 || len(eg.Questions) != 10 {
			t.Fatalf("extra group fill = new %d review %d q %d extra %v hasMore %v, want 4/6/10/true/false",
				eg.NewCount, eg.ReviewCount, len(eg.Questions), eg.IsExtraGroup, eg.HasMore)
		}
		for _, q := range eg.Questions {
			if q.QID == "big-0002" {
				t.Fatalf("extra group must exclude is_dup=1 big-0002")
			}
		}
	})
}

func TestQuizV2RampRestartDynamicAndBackpressureFix(t *testing.T) {
	t.Run("ramp_restart_and_cancel", func(t *testing.T) {
		env := qv2NewTestEnv(t)
		qv2SeedBigSubject(t, env, "S_R", "C_R", 20)
		svc := env.service(t)
		ctx := context.Background()
		plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			Name: "缓坡计划", Scope: dto.QuizPlanScope{Subjects: []string{"S_R"}},
			DailyNew: 10, DailyReview: 30,
		})
		if err != nil {
			t.Fatalf("upsert plan: %v", err)
		}
		db, err := svc.writeDB()
		if err != nil {
			t.Fatalf("user db: %v", err)
		}
		now := time.Now().Unix()
		for i := 1; i <= 12; i++ {
			qid := fmt.Sprintf("big-%04d", i)
			if _, err := db.Exec(`INSERT INTO quiz_srs_cards
				(profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at, grade, algo_ver)
				VALUES ('p1', ?, 2, 10, 5, 1, 0, ?, ?, 4, 2)`, qid, now-3600, now-86400); err != nil {
				t.Fatalf("seed overdue %s: %v", qid, err)
			}
		}
		// big-0013 stability >= 3000 (excluded); big-0014 is_dup=1 (excluded); big-0015 future due.
		if _, err := db.Exec(`INSERT INTO quiz_srs_cards
			(profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at, grade, algo_ver)
			VALUES ('p1', 'big-0013', 2, 4000, 5, 1, 0, ?, ?, 4, 2)`, now-3600, now-86400); err != nil {
			t.Fatalf("seed stable card: %v", err)
		}
		if _, err := db.Exec(`INSERT INTO quiz_srs_cards
			(profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at, grade, algo_ver)
			VALUES ('p1', 'big-0014', 2, 10, 5, 1, 0, ?, ?, 4, 2)`, now-3600, now-86400); err != nil {
			t.Fatalf("seed dup card: %v", err)
		}
		if _, err := db.Exec(`INSERT INTO quiz_user_state (profile_id, qid, status, is_dup, updated_at)
			VALUES ('p1', 'big-0014', 1, 1, ?)`, now); err != nil {
			t.Fatalf("mark big-0014 dup: %v", err)
		}
		if _, err := db.Exec(`INSERT INTO quiz_srs_cards
			(profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at, grade, algo_ver)
			VALUES ('p1', 'big-0015', 2, 10, 5, 1, 0, ?, ?, 4, 2)`, now+86400, now); err != nil {
			t.Fatalf("seed future card: %v", err)
		}
		svc.bumpProfileVersion("p1")

		resp, err := svc.RampPlanRestart(ctx, "p1", plan.PlanID, dto.QuizPlanRampRestartReq{Days: 3, DailyReviewCap: 3})
		if err != nil {
			t.Fatalf("ramp restart: %v", err)
		}
		if resp.Redistributed != 9 {
			t.Fatalf("Redistributed = %d, want 9", resp.Redistributed)
		}
		wantPerDay := []int{3, 5, 4}
		if len(resp.PerDay) != 3 || resp.PerDay[0] != wantPerDay[0] || resp.PerDay[1] != wantPerDay[1] || resp.PerDay[2] != wantPerDay[2] {
			t.Fatalf("PerDay = %v, want %v", resp.PerDay, wantPerDay)
		}
		if !resp.Plan.RampEnabled || resp.Plan.RampDays != 3 || resp.Plan.RampDailyReviewCap != 3 {
			t.Fatalf("plan ramp fields wrong: %+v", resp.Plan)
		}
		todayYmd, _, nextRefresh := qv2StudyDayBoundsInTZ(now, 2, qv2DefaultTimezone)
		if todayT, perr := time.ParseInLocation(qv2DayLayout, todayYmd, qv2LoadLocation(qv2DefaultTimezone)); perr == nil {
			wantEnd := todayT.AddDate(0, 0, 2).Format(qv2DayLayout)
			if resp.Plan.RampEndYmd != wantEnd {
				t.Fatalf("RampEndYmd = %q, want %q", resp.Plan.RampEndYmd, wantEnd)
			}
		}
		var dueToday, dueDay1, dueDay2 int
		for i := 1; i <= 12; i++ {
			var due int64
			if err := db.QueryRow(`SELECT due_at FROM quiz_srs_cards WHERE profile_id = 'p1' AND qid = ?`, fmt.Sprintf("big-%04d", i)).Scan(&due); err != nil {
				t.Fatalf("query due %d: %v", i, err)
			}
			switch {
			case due <= now:
				dueToday++
			case due <= nextRefresh+fsrsDaySeconds+120:
				dueDay1++
			default:
				dueDay2++
			}
		}
		if dueToday != 3 || dueDay1 != 5 || dueDay2 != 4 {
			t.Fatalf("due buckets = today %d day1 %d day2 %d, want 3/5/4", dueToday, dueDay1, dueDay2)
		}
		var stableDue, dupDue int64
		_ = db.QueryRow(`SELECT due_at FROM quiz_srs_cards WHERE profile_id = 'p1' AND qid = 'big-0013'`).Scan(&stableDue)
		_ = db.QueryRow(`SELECT due_at FROM quiz_srs_cards WHERE profile_id = 'p1' AND qid = 'big-0014'`).Scan(&dupDue)
		if stableDue > now || dupDue > now {
			t.Fatalf("excluded cards were moved: stable=%d dup=%d now=%d", stableDue, dupDue, now)
		}
		rev, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, qv2QueueKindReview)
		if err != nil {
			t.Fatalf("review queue: %v", err)
		}
		if !rev.Plan.RampEnabled || rev.Plan.TodayRemReview != 3 {
			t.Fatalf("ramp review queue = enabled %v todayRemReview %d, want true/3", rev.Plan.RampEnabled, rev.Plan.TodayRemReview)
		}

		// Cancel: ramp flags cleared, already redistributed due dates kept.
		cancel, err := svc.RampPlanRestart(ctx, "p1", plan.PlanID, dto.QuizPlanRampRestartReq{Cancel: true})
		if err != nil {
			t.Fatalf("cancel ramp: %v", err)
		}
		if cancel.Redistributed != 0 || cancel.Plan.RampEnabled || cancel.Plan.RampDailyReviewCap != 0 || cancel.Plan.RampEndYmd != "" {
			t.Fatalf("cancel ramp = redistributed %d plan %+v", cancel.Redistributed, cancel.Plan)
		}
		var keptDue int64
		_ = db.QueryRow(`SELECT due_at FROM quiz_srs_cards WHERE profile_id = 'p1' AND qid = 'big-0004'`).Scan(&keptDue)
		if keptDue <= now {
			t.Fatalf("cancel must not roll back redistributed due dates (big-0004 due=%d now=%d)", keptDue, now)
		}

		// Empty overdue: no ramp enabled.
		emptyPlan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			Name: "无逾期计划", Scope: dto.QuizPlanScope{Subjects: []string{"S_EMPTY"}},
			DailyNew: 5, DailyReview: 5,
		})
		if err != nil {
			t.Fatalf("upsert empty plan: %v", err)
		}
		emptyResp, err := svc.RampPlanRestart(ctx, "p1", emptyPlan.PlanID, dto.QuizPlanRampRestartReq{Days: 5})
		if err != nil {
			t.Fatalf("empty ramp: %v", err)
		}
		if emptyResp.Redistributed != 0 || emptyResp.Plan.RampEnabled {
			t.Fatalf("empty overdue ramp = redistributed %d enabled %v, want 0/false", emptyResp.Redistributed, emptyResp.Plan.RampEnabled)
		}
	})

	t.Run("expired_ramp_dynamic_recovery", func(t *testing.T) {
		env := qv2NewTestEnv(t)
		qv2SeedBigSubject(t, env, "S_R", "C_R", 20)
		svc := env.service(t)
		ctx := context.Background()
		plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			Name: "过期缓坡", Scope: dto.QuizPlanScope{Subjects: []string{"S_R"}},
			DailyNew: 10, DailyReview: 30,
		})
		if err != nil {
			t.Fatalf("upsert plan: %v", err)
		}
		db, err := svc.writeDB()
		if err != nil {
			t.Fatalf("user db: %v", err)
		}
		now := time.Now().Unix()
		for i := 1; i <= 10; i++ {
			qid := fmt.Sprintf("big-%04d", i)
			if _, err := db.Exec(`INSERT INTO quiz_srs_cards
				(profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at, grade, algo_ver)
				VALUES ('p1', ?, 2, 10, 5, 1, 0, ?, ?, 4, 2)`, qid, now-60, now-86400); err != nil {
				t.Fatalf("seed due %s: %v", qid, err)
			}
		}
		todayYmd, _, _ := qv2StudyDayBoundsInTZ(now, 2, qv2DefaultTimezone)
		loc := qv2LoadLocation(qv2DefaultTimezone)
		today, perr := time.ParseInLocation(qv2DayLayout, todayYmd, loc)
		if perr != nil {
			t.Fatalf("parse today: %v", perr)
		}
		yesterdayYmd := today.AddDate(0, 0, -1).Format(qv2DayLayout)
		if _, err := db.Exec(`UPDATE quiz_plans SET ramp_enabled = 1, ramp_days = 3, ramp_end_ymd = ?, ramp_daily_review_cap = 3 WHERE profile_id = 'p1' AND plan_id = ?`,
			yesterdayYmd, plan.PlanID); err != nil {
			t.Fatalf("set expired ramp: %v", err)
		}
		svc.bumpProfileVersion("p1")
		rev, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, qv2QueueKindReview)
		if err != nil {
			t.Fatalf("review queue: %v", err)
		}
		if rev.Plan.RampEnabled {
			t.Fatalf("expired ramp must read RampEnabled=false dynamically")
		}
		if rev.Plan.TodayRemReview != 10 {
			t.Fatalf("expired ramp TodayRemReview = %d, want 10 (cap must not apply)", rev.Plan.TodayRemReview)
		}
	})

	t.Run("backpressure_fix_start_yesterday_denom_and_weekly_gate", func(t *testing.T) {
		env := qv2NewTestEnv(t)
		svc := env.service(t)
		ctx := context.Background()
		plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			Name: "反压修复", Scope: dto.QuizPlanScope{Banks: []string{"oral"}},
			DailyNew: 10, DailyReview: 30,
		})
		if err != nil {
			t.Fatalf("upsert plan: %v", err)
		}
		db, err := svc.writeDB()
		if err != nil {
			t.Fatalf("user db: %v", err)
		}
		now := time.Now().Unix()
		todayYmd, dayStartUnix, _ := qv2StudyDayBoundsInTZ(now, 2, qv2DefaultTimezone)
		// Create the plan 3 study days ago so the loop considers yesterday, -2, -3 (and stops at -4).
		createdAt := dayStartUnix - 3*fsrsDaySeconds
		if _, err := db.Exec(`UPDATE quiz_plans SET created_at = ? WHERE profile_id = 'p1' AND plan_id = ?`, createdAt, plan.PlanID); err != nil {
			t.Fatalf("update created_at: %v", err)
		}
		loc := qv2LoadLocation(qv2DefaultTimezone)
		today, _ := time.ParseInLocation(qv2DayLayout, todayYmd, loc)
		for _, offset := range []int{-1, -2, -3} {
			ymd := today.AddDate(0, 0, offset).Format(qv2DayLayout)
			if _, err := db.Exec(`INSERT INTO quiz_plan_daily_logs
				(profile_id, plan_id, day_ymd, new_done, review_done, correct_done, wrong_done)
				VALUES ('p1', ?, ?, 10, 0, 10, 0)`, plan.PlanID, ymd); err != nil {
				t.Fatalf("seed daily log %d: %v", offset, err)
			}
		}
		q, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, qv2QueueKindAll)
		if err != nil {
			t.Fatalf("queue all: %v", err)
		}
		if q.Plan.Backpressure == nil {
			t.Fatalf("Plan.Backpressure must be populated")
		}
		if q.Plan.Backpressure.ConsecutiveDays != 3 || !q.Plan.Backpressure.Active {
			t.Fatalf("backpressure = %+v, want 3 consecutive days and active", q.Plan.Backpressure)
		}
		// Ramp active suppresses Backpressure.Active.
		endYmd := today.AddDate(0, 0, 2).Format(qv2DayLayout)
		if _, err := db.Exec(`UPDATE quiz_plans SET ramp_enabled = 1, ramp_end_ymd = ?, ramp_daily_review_cap = 5 WHERE profile_id = 'p1' AND plan_id = ?`,
			endYmd, plan.PlanID); err != nil {
			t.Fatalf("set ramp: %v", err)
		}
		q2, err := svc.GetPlanQueueByKind(ctx, "p1", plan.PlanID, qv2QueueKindAll)
		if err != nil {
			t.Fatalf("queue all after ramp: %v", err)
		}
		if !q2.Plan.RampEnabled || q2.Plan.Backpressure == nil || q2.Plan.Backpressure.Active {
			t.Fatalf("active ramp must suppress backpressure: ramp=%v bp=%+v", q2.Plan.RampEnabled, q2.Plan.Backpressure)
		}

		// Weekly smart unlock gate: with DailyReview=0 and a huge weekly quota for yesterday,
		// the gate (<21 active days) must keep base quota 10 so done=10 breaks the streak.
		gatePlan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
			Name: "周课表门控", Scope: dto.QuizPlanScope{Banks: []string{"oral"}},
			DailyNew: 10, DailyReview: 0,
			WeeklySmartEnabled: qv2BoolPtr(true),
			WeeklyManual:       qv2BoolPtr(true),
		})
		if err != nil {
			t.Fatalf("upsert gate plan: %v", err)
		}
		if _, err := db.Exec(`UPDATE quiz_plans SET created_at = ? WHERE profile_id = 'p1' AND plan_id = ?`, createdAt, gatePlan.PlanID); err != nil {
			t.Fatalf("update gate created_at: %v", err)
		}
		yesterdayWd := int(today.AddDate(0, 0, -1).Weekday())
		gateQuotas := []int{0, 0, 0, 0, 0, 0, 0}
		gateQuotas[yesterdayWd] = 100
		if _, err := db.Exec(`UPDATE quiz_plans SET weekly_weights_json = ?, weekly_quotas_json = ? WHERE profile_id = 'p1' AND plan_id = ?`,
			qv2MarshalWeeklyWeights([]float64{1, 1, 1, 1, 1, 1, 1}), qv2MarshalWeeklyQuotas(gateQuotas), gatePlan.PlanID); err != nil {
			t.Fatalf("set gate quotas: %v", err)
		}
		for _, offset := range []int{-1, -2, -3} {
			ymd := today.AddDate(0, 0, offset).Format(qv2DayLayout)
			if _, err := db.Exec(`INSERT INTO quiz_plan_daily_logs
				(profile_id, plan_id, day_ymd, new_done, review_done, correct_done, wrong_done)
				VALUES ('p1', ?, ?, 10, 0, 10, 0)`, gatePlan.PlanID, ymd); err != nil {
				t.Fatalf("seed gate daily log %d: %v", offset, err)
			}
		}
		gateQ, err := svc.GetPlanQueueByKind(ctx, "p1", gatePlan.PlanID, qv2QueueKindAll)
		if err != nil {
			t.Fatalf("queue gate plan: %v", err)
		}
		if gateQ.Plan.Backpressure == nil || gateQ.Plan.Backpressure.ConsecutiveDays != 0 {
			t.Fatalf("weekly smart unlock gate failed: bp=%+v, want 0 (base quota 10 met)", gateQ.Plan.Backpressure)
		}
	})
}

func TestQuizV2MetaWrongBookFalseAndDupFields(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()
	st, err := svc.UpdateMeta(ctx, "p1", dto.QuizMetaReq{QID: "q1", IsWrongBook: qv2BoolPtr(true)})
	if err != nil || !st.IsWrongBook {
		t.Fatalf("set wrongbook true: err=%v st=%+v", err, st)
	}
	st, err = svc.UpdateMeta(ctx, "p1", dto.QuizMetaReq{QID: "q1", IsWrongBook: qv2BoolPtr(false)})
	if err != nil || st.IsWrongBook {
		t.Fatalf("set wrongbook false: err=%v st=%+v", err, st)
	}
	reloaded, err := svc.qv2LoadState(ctx, "p1", "q1")
	if err != nil || reloaded == nil || reloaded.IsWrongBook {
		t.Fatalf("reloaded wrongbook false: err=%v st=%+v", err, reloaded)
	}
	// nil preserves existing value.
	if _, err := svc.UpdateMeta(ctx, "p1", dto.QuizMetaReq{QID: "q1", IsWrongBook: qv2BoolPtr(true)}); err != nil {
		t.Fatalf("set wrongbook true again: %v", err)
	}
	st, err = svc.UpdateMeta(ctx, "p1", dto.QuizMetaReq{QID: "q1", NoteText: qv2StrPtr("keep")})
	if err != nil || !st.IsWrongBook {
		t.Fatalf("nil IsWrongBook must preserve true: err=%v st=%+v", err, st)
	}
}

func TestQuizV2Candidate350kHeapAlloc(t *testing.T) {
	if qv2CandidateLimit < 600000 {
		t.Fatalf("qv2CandidateLimit = %d, want >= 600000", qv2CandidateLimit)
	}
	const n = 350000
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	qids := make([]string, n)
	for i := 0; i < n; i++ {
		qids[i] = fmt.Sprintf("q-%06d", i)
	}
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(qids)
	delta := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	t.Logf("350k qid slice HeapAlloc delta = %.2f MB (before=%.2f MB after=%.2f MB)",
		float64(delta)/(1024*1024), float64(before.HeapAlloc)/(1024*1024), float64(after.HeapAlloc)/(1024*1024))
	if delta > 100*1024*1024 {
		t.Fatalf("350k qid slice HeapAlloc delta = %.2f MB, want <= 100 MB", float64(delta)/(1024*1024))
	}
}

// TestQuizV2AIExplainPromptVersionAndUpsert pins the shared-explanation version gate: a legacy
// prompt_version=0 row misses both the read and the HasAIExplain hydration, the current-version
// upsert overwrites that old row via DO UPDATE, and a future version is never downgraded.
//
// TestQuizV2AIExplainPromptVersionAndUpsert 钉住共享讲解的版本门槛：prompt_version=0 的旧行在读取与
// HasAIExplain 水合时都自动未命中，当前版本 upsert 通过 DO UPDATE 覆盖旧行，而未来版本绝不被降级覆盖。
func TestQuizV2AIExplainPromptVersionAndUpsert(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t, "alpha")
	ctx := context.Background()
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}

	if _, err := db.Exec(`INSERT INTO quiz_question_ai_explain
		(qid, content, verified, model, created_at, created_by, prompt_version)
		VALUES ('q1', '旧版讲解', 1, 'old-model', 100, 'seed', 0)`); err != nil {
		t.Fatalf("seed legacy explain: %v", err)
	}
	if _, found, err := svc.GetQuestionAIExplain(ctx, "q1"); err != nil || found {
		t.Fatalf("prompt_version=0 row must miss: found=%v err=%v", found, err)
	}
	page, err := svc.QueryQuestions(ctx, "p1", dto.QuizQueryReq{Limit: 50})
	if err != nil {
		t.Fatalf("query questions: %v", err)
	}
	for _, q := range page.Questions {
		if q.QID == "q1" && q.HasAIExplain {
			t.Fatal("prompt_version=0 row must not hydrate hasAiExplain")
		}
	}

	createdAt, err := svc.SaveQuestionAIExplain(ctx, "q1", "新版讲解", true, "new-model", "p1")
	if err != nil {
		t.Fatalf("save current version: %v", err)
	}
	if createdAt == 0 {
		t.Fatal("save must return a non-zero created_at")
	}
	var content, model, createdBy string
	var verified, version int
	if err := db.QueryRow(`SELECT content, verified, model, created_by, prompt_version
	                        FROM quiz_question_ai_explain WHERE qid = 'q1'`).
		Scan(&content, &verified, &model, &createdBy, &version); err != nil {
		t.Fatalf("read saved explain: %v", err)
	}
	if content != "新版讲解" || verified != 1 || model != "new-model" || createdBy != "p1" || version != qv2AIExplainPromptVersion {
		t.Fatalf("saved row = content:%q verified:%d model:%q createdBy:%q version:%d", content, verified, model, createdBy, version)
	}
	resp, found, err := svc.GetQuestionAIExplain(ctx, "q1")
	if err != nil || !found || !resp.Cached || resp.Content != "新版讲解" {
		t.Fatalf("current-version read = %+v found=%v err=%v", resp, found, err)
	}

	// A newer version row must not be downgraded by the current writer.
	if _, err := db.Exec(`INSERT INTO quiz_question_ai_explain
		(qid, content, verified, model, created_at, created_by, prompt_version)
		VALUES ('q2', '未来版讲解', 1, 'future', 200, 'seed', ?)`, qv2AIExplainPromptVersion+1); err != nil {
		t.Fatalf("seed future explain: %v", err)
	}
	if _, err := svc.SaveQuestionAIExplain(ctx, "q2", "当前版不应覆盖", false, "now", "p1"); err != nil {
		t.Fatalf("save over future version: %v", err)
	}
	var q2Content string
	var q2Version int
	if err := db.QueryRow(`SELECT content, prompt_version FROM quiz_question_ai_explain WHERE qid = 'q2'`).
		Scan(&q2Content, &q2Version); err != nil {
		t.Fatalf("read q2 explain: %v", err)
	}
	if q2Content != "未来版讲解" || q2Version != qv2AIExplainPromptVersion+1 {
		t.Fatalf("future version was downgraded: content=%q version=%d", q2Content, q2Version)
	}

	qids, err := svc.qv2AIExplainQIDs(ctx, []string{"q1", "q2"})
	if err != nil {
		t.Fatalf("qv2AIExplainQIDs: %v", err)
	}
	if _, ok := qids["q1"]; !ok {
		t.Fatalf("current-version q1 missing from qv2AIExplainQIDs: %v", qids)
	}
	if _, ok := qids["q2"]; ok {
		t.Fatalf("future-version q2 must not be hydrated: %v", qids)
	}
}

// TestQuizV2AIDiagnosisPromptVersionAndUpsert pins the diagnosis version gate: a prompt_version=0
// row misses the read, the current-version upsert overwrites it via DO UPDATE with input_hash='',
// a future version is protected, and a non-empty input_hash row is never served as baseline.
//
// TestQuizV2AIDiagnosisPromptVersionAndUpsert 钉住诊断的版本门槛：prompt_version=0 的旧行读取未命中，
// 当前版本 upsert 以 input_hash='' 通过 DO UPDATE 覆盖旧行，未来版本受保护，且 input_hash 非空行绝不作为基准提供。
func TestQuizV2AIDiagnosisPromptVersionAndUpsert(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t, "alpha")
	ctx := context.Background()
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}

	if _, err := db.Exec(`INSERT INTO quiz_question_ai_diagnosis
		(profile_id, qid, attempt_id, content, model, created_at, prompt_version, input_hash)
		VALUES ('p1', 'q1', 'att-old', '旧版诊断', 'old-model', 100, 0, '')`); err != nil {
		t.Fatalf("seed legacy diagnosis: %v", err)
	}
	if _, found, err := svc.qv2LoadAIDiagnosis(ctx, "p1", "q1", "att-old"); err != nil || found {
		t.Fatalf("prompt_version=0 diagnosis must miss: found=%v err=%v", found, err)
	}
	createdAt, err := svc.qv2SaveAIDiagnosis(ctx, "p1", "q1", "att-old", "新版诊断", "new-model")
	if err != nil {
		t.Fatalf("save current diagnosis: %v", err)
	}
	if createdAt <= 100 {
		t.Fatalf("createdAt = %d, want overwritten (>100)", createdAt)
	}
	var content, model, inputHash string
	var version int
	if err := db.QueryRow(`SELECT content, model, prompt_version, input_hash
	                        FROM quiz_question_ai_diagnosis
	                       WHERE profile_id = 'p1' AND qid = 'q1' AND attempt_id = 'att-old'`).
		Scan(&content, &model, &version, &inputHash); err != nil {
		t.Fatalf("read saved diagnosis: %v", err)
	}
	if content != "新版诊断" || model != "new-model" || version != qv2AIDiagnosisPromptVersion || inputHash != "" {
		t.Fatalf("saved diagnosis = content:%q model:%q version:%d inputHash:%q", content, model, version, inputHash)
	}
	resp, found, err := svc.qv2LoadAIDiagnosis(ctx, "p1", "q1", "att-old")
	if err != nil || !found || resp.Content != "新版诊断" {
		t.Fatalf("current-version diagnosis read = %+v found=%v err=%v", resp, found, err)
	}

	// A newer version row must not be downgraded.
	if _, err := db.Exec(`INSERT INTO quiz_question_ai_diagnosis
		(profile_id, qid, attempt_id, content, model, created_at, prompt_version, input_hash)
		VALUES ('p1', 'q1', 'att-future', '未来诊断', 'future', 200, ?, '')`, qv2AIDiagnosisPromptVersion+1); err != nil {
		t.Fatalf("seed future diagnosis: %v", err)
	}
	if _, err := svc.qv2SaveAIDiagnosis(ctx, "p1", "q1", "att-future", "不应覆盖", "now"); err != nil {
		t.Fatalf("save over future diagnosis: %v", err)
	}
	var futureContent string
	var futureVersion int
	if err := db.QueryRow(`SELECT content, prompt_version FROM quiz_question_ai_diagnosis
	                        WHERE profile_id = 'p1' AND qid = 'q1' AND attempt_id = 'att-future'`).
		Scan(&futureContent, &futureVersion); err != nil {
		t.Fatalf("read future diagnosis: %v", err)
	}
	if futureContent != "未来诊断" || futureVersion != qv2AIDiagnosisPromptVersion+1 {
		t.Fatalf("future diagnosis was downgraded: content=%q version=%d", futureContent, futureVersion)
	}

	// A row with a non-empty input_hash is not a baseline cache entry.
	if _, err := db.Exec(`INSERT INTO quiz_question_ai_diagnosis
		(profile_id, qid, attempt_id, content, model, created_at, prompt_version, input_hash)
		VALUES ('p1', 'q1', 'att-stuck', '卡点诊断', 'm', 300, ?, 'stuck-hash')`, qv2AIDiagnosisPromptVersion); err != nil {
		t.Fatalf("seed stuck diagnosis: %v", err)
	}
	if _, found, err := svc.qv2LoadAIDiagnosis(ctx, "p1", "q1", "att-stuck"); err != nil || found {
		t.Fatalf("input_hash != '' row must not load as baseline: found=%v err=%v", found, err)
	}
}

// TestQuizV2DiagnosisStuckPointAndBranches pins the stuck-point contract and the three diagnosis
// branches: normalization caps at 300 runes, the prompt carries <user_stuck_point>, wrong/correct/
// non-choice scenes get distinct labels, and a stuck-point diagnosis skips cache read/write so
// the baseline row stays untouched.
//
// TestQuizV2DiagnosisStuckPointAndBranches 钉住卡点契约与三种诊断分支：规范化截断到 300 字符，
// Prompt 携带 <user_stuck_point>，答错/答对深究/非选择题得到不同场景标签，且卡点诊断跳过缓存读写，
// 不覆盖基准诊断行。
func TestQuizV2DiagnosisStuckPointAndBranches(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t, "alpha")
	ctx := context.Background()

	long := strings.Repeat("牙", 350)
	if got := qv2NormalizeStuckPoint("  " + long + "  "); len([]rune(got)) != 300 {
		t.Fatalf("normalized stuck point runes = %d, want 300", len([]rune(got)))
	}
	if got := qv2NormalizeStuckPoint("   "); got != "" {
		t.Fatalf("blank stuck point = %q, want empty", got)
	}

	q1, err := svc.GetQuestionByID(ctx, "q1")
	if err != nil {
		t.Fatalf("load q1: %v", err)
	}
	q4, err := svc.GetQuestionByID(ctx, "q4")
	if err != nil {
		t.Fatalf("load q4: %v", err)
	}
	if got := qv2DiagnosisSceneLabel(q1, &qv2DiagnosisAttempt{Grade: GradeAgain, UserChoice: "B"}); got != "答错选择题" {
		t.Fatalf("wrong-choice scene = %q, want 答错选择题", got)
	}
	if got := qv2DiagnosisSceneLabel(q1, &qv2DiagnosisAttempt{Grade: GradeGuess, UserChoice: "A"}); got != "答对深究" {
		t.Fatalf("correct-choice scene = %q, want 答对深究", got)
	}
	if got := qv2DiagnosisSceneLabel(q4, &qv2DiagnosisAttempt{Grade: GradeAgain}); got != "非选择题（填空/简答/论述）" {
		t.Fatalf("non-choice scene = %q, want 非选择题（填空/简答/论述）", got)
	}
	wrongPrompt := buildQuestionAIDiagnosisPrompt(q1, &qv2DiagnosisAttempt{Grade: GradeAgain, UserChoice: "B"}, qv2DiagnosisEvidence{})
	if !strings.Contains(wrongPrompt, "诊断场景：答错选择题") {
		t.Fatalf("wrong prompt missing scene label:\n%s", wrongPrompt)
	}
	correctPrompt := buildQuestionAIDiagnosisPrompt(q1, &qv2DiagnosisAttempt{Grade: GradeGuess, UserChoice: "A"}, qv2DiagnosisEvidence{})
	if !strings.Contains(correctPrompt, "诊断场景：答对深究") {
		t.Fatalf("correct prompt missing scene label:\n%s", correctPrompt)
	}
	nonChoicePrompt := buildQuestionAIDiagnosisPrompt(q4, &qv2DiagnosisAttempt{Grade: GradeAgain}, qv2DiagnosisEvidence{})
	if !strings.Contains(nonChoicePrompt, "诊断场景：非选择题（填空/简答/论述）") {
		t.Fatalf("non-choice prompt missing scene label:\n%s", nonChoicePrompt)
	}
	stuckPrompt := buildQuestionAIDiagnosisPrompt(q1, &qv2DiagnosisAttempt{Grade: GradeAgain, UserChoice: "B"},
		qv2DiagnosisEvidence{StuckPoint: "  我总是分不清牙釉质和牙本质  "})
	if !strings.Contains(stuckPrompt, "<user_stuck_point>\n我总是分不清牙釉质和牙本质\n</user_stuck_point>") {
		t.Fatalf("stuck prompt missing delimited block:\n%s", stuckPrompt)
	}

	now := time.Now().Unix()
	qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
		QID: "q1", At: now, Grade: GradeAgain, UserChoice: "B", ElapsedMs: 4000, AttemptID: "att-diag-1",
	})
	mock := newQv2MockUpstream(t,
		"### 为什么选 {{OPT:A}} 而不是 {{OPT:B}}\n基准诊断正文",
		"### 你这次可能卡在哪\n针对卡点的诊断正文",
	)
	routes := mock.route()
	base, err := svc.GetOrGenerateAIDiagnosis(ctx, routes, "p1", dto.QuizAIDiagnosisReq{QID: "q1", AttemptID: "att-diag-1"})
	if err != nil {
		t.Fatalf("baseline diagnosis: %v", err)
	}
	if base.Cached || !strings.Contains(base.Content, "基准诊断正文") {
		t.Fatalf("baseline diagnosis = %+v", base)
	}

	if _, found, err := svc.AIDiagnosisCached(ctx, "p1", dto.QuizAIDiagnosisReq{
		QID: "q1", AttemptID: "att-diag-1", StuckPoint: "我分不清牙釉质和牙本质",
	}); err != nil || found {
		t.Fatalf("stuckPoint must skip cache read: found=%v err=%v", found, err)
	}
	stuck, err := svc.StreamQuestionAIDiagnosisWithStuck(ctx, routes, "p1",
		dto.QuizAIDiagnosisReq{QID: "q1", AttemptID: "att-diag-1"}, "我分不清牙釉质和牙本质", nil)
	if err != nil {
		t.Fatalf("stuck diagnosis: %v", err)
	}
	if stuck.Cached || !strings.Contains(stuck.Content, "针对卡点的诊断正文") {
		t.Fatalf("stuck diagnosis = %+v", stuck)
	}
	reqs := mock.snapshot()
	if len(reqs) != 2 {
		t.Fatalf("upstream calls = %d, want 2 (baseline + stuck)", len(reqs))
	}
	msgs, _ := reqs[1]["messages"].([]any)
	if len(msgs) < 2 {
		t.Fatalf("stuck request messages = %+v", msgs)
	}
	userMsg, _ := msgs[1].(map[string]any)
	promptText, _ := userMsg["content"].(string)
	if !strings.Contains(promptText, "<user_stuck_point>\n我分不清牙釉质和牙本质\n</user_stuck_point>") ||
		!strings.Contains(promptText, "诊断场景：答错选择题") {
		t.Fatalf("stuck request prompt missing stuck block or scene:\n%s", promptText)
	}

	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	var stored, inputHash string
	if err := db.QueryRow(`SELECT content, input_hash FROM quiz_question_ai_diagnosis
	                        WHERE profile_id = 'p1' AND qid = 'q1' AND attempt_id = 'att-diag-1'`).
		Scan(&stored, &inputHash); err != nil {
		t.Fatalf("read baseline row: %v", err)
	}
	if !strings.Contains(stored, "基准诊断正文") || strings.Contains(stored, "针对卡点") || inputHash != "" {
		t.Fatalf("stuck diagnosis overwrote baseline: content=%q inputHash=%q", stored, inputHash)
	}
	again, err := svc.GetOrGenerateAIDiagnosis(ctx, routes, "p1", dto.QuizAIDiagnosisReq{QID: "q1", AttemptID: "att-diag-1"})
	if err != nil {
		t.Fatalf("baseline cache read: %v", err)
	}
	if !again.Cached || !strings.Contains(again.Content, "基准诊断正文") {
		t.Fatalf("baseline cache after stuck = %+v", again)
	}
	if calls := len(mock.snapshot()); calls != 2 {
		t.Fatalf("upstream calls after baseline hit = %d, want 2", calls)
	}
}

// TestQuizV2AIExplainCustomBankPrivateAndBranches pins custom-bank privacy and the explain prompt
// branches: a c_* question never reads or writes the shared explanation cache, another profile
// cannot generate it, and choice/non-choice prompts carry their scene labels.
//
// TestQuizV2AIExplainCustomBankPrivateAndBranches 钉住自定义题库隐私与讲解分支：c_* 题目绝不读写
// 共享讲解缓存，其他档案无法生成它，选择题/非选择题 Prompt 各自携带场景标签。
func TestQuizV2AIExplainCustomBankPrivateAndBranches(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t, "alpha", "beta")
	ctx := context.Background()
	alphaID := qv2ProfileID("alpha")
	betaID := qv2ProfileID("beta")

	payload := []byte(`[{"题号":"1","题干":"自定义隐私题","题型":"单选","选项":"A.甲|B.乙","答案":"A","解析":"自定义解析"}]`)
	commit, err := svc.ImportCustomBankBytes(ctx, alphaID, payload, qv2ImportParseOpts{
		Filename: "privacy.json", SourceRef: "privacy-ref",
	}, true)
	if err != nil {
		t.Fatalf("import custom bank: %v", err)
	}
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	var customQID string
	if err := db.QueryRow(`SELECT qid FROM quiz_custom_questions WHERE profile_id = ? AND bank_key = ? LIMIT 1`,
		alphaID, commit.Bank.BankKey).Scan(&customQID); err != nil {
		t.Fatalf("load custom qid: %v", err)
	}
	if !strings.HasPrefix(customQID, "c_") {
		t.Fatalf("custom qid = %q, want c_ prefix", customQID)
	}

	mock := newQv2MockUpstream(t, "### 为什么选 A（排除易混项）\n自定义讲解正文")
	routes := mock.route()
	resp, err := svc.GetOrGenerateQuestionAIExplainStreamForProfile(ctx, routes, alphaID, customQID, false, nil)
	if err != nil {
		t.Fatalf("generate custom explain: %v", err)
	}
	if resp.Cached || !strings.Contains(resp.Content, "自定义讲解正文") {
		t.Fatalf("custom explain = %+v", resp)
	}
	var sharedCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM quiz_question_ai_explain WHERE qid = ?`, customQID).Scan(&sharedCount); err != nil {
		t.Fatalf("count shared explain: %v", err)
	}
	if sharedCount != 0 {
		t.Fatalf("custom question wrote %d shared explain rows, want 0", sharedCount)
	}

	// Even a simulated legacy shared row for a c_* qid must neither be read nor overwritten.
	if _, err := db.Exec(`INSERT INTO quiz_question_ai_explain
		(qid, content, verified, model, created_at, created_by, prompt_version)
		VALUES (?, '泄露的共享讲解', 1, 'seed', 100, 'seed', ?)`, customQID, qv2AIExplainPromptVersion); err != nil {
		t.Fatalf("seed leaked shared explain: %v", err)
	}
	if _, found, err := svc.GetQuestionAIExplain(ctx, customQID); err != nil || found {
		t.Fatalf("custom qid must not read shared cache: found=%v err=%v", found, err)
	}
	if qids, err := svc.qv2AIExplainQIDs(ctx, []string{customQID}); err != nil || len(qids) != 0 {
		t.Fatalf("custom qid must not hydrate from shared cache: qids=%v err=%v", qids, err)
	}
	resp2, err := svc.GetOrGenerateQuestionAIExplainStreamForProfile(ctx, routes, alphaID, customQID, false, nil)
	if err != nil {
		t.Fatalf("second custom explain: %v", err)
	}
	if resp2.Cached || strings.Contains(resp2.Content, "泄露") {
		t.Fatalf("custom explain served shared row: %+v", resp2)
	}
	var seeded string
	if err := db.QueryRow(`SELECT content FROM quiz_question_ai_explain WHERE qid = ?`, customQID).Scan(&seeded); err != nil {
		t.Fatalf("read seeded shared row: %v", err)
	}
	if seeded != "泄露的共享讲解" {
		t.Fatalf("custom explain overwrote shared row: %q", seeded)
	}

	if _, err := svc.GetOrGenerateQuestionAIExplainStreamForProfile(ctx, routes, betaID, customQID, false, nil); !errors.Is(err, ErrQuizQuestionNotFound) {
		t.Fatalf("another profile's custom explain error = %v, want ErrQuizQuestionNotFound", err)
	}

	q1, err := svc.GetQuestionByID(ctx, "q1")
	if err != nil {
		t.Fatalf("load q1: %v", err)
	}
	q4, err := svc.GetQuestionByID(ctx, "q4")
	if err != nil {
		t.Fatalf("load q4: %v", err)
	}
	if p := buildQuestionAIExplainPrompt(q1); !strings.Contains(p, "讲解场景：选择题") {
		t.Fatalf("choice explain prompt missing scene:\n%s", p)
	}
	if p := buildQuestionAIExplainPrompt(q4); !strings.Contains(p, "讲解场景：非选择题（填空/简答/论述）") {
		t.Fatalf("non-choice explain prompt missing scene:\n%s", p)
	}
}

// TestQuizV2AIExplainSingleflightKeyIsProfileScoped pins the singleflight key change: two
// profiles racing on the same cold system question do not merge into one in-flight call because
// the key is profileID + ":" + qid.
//
// TestQuizV2AIExplainSingleflightKeyIsProfileScoped 钉住 singleflight 键变更：两个档案并发请求同一道
// 冷系统题不会合并为一次在途调用，因为键是 profileID + ":" + qid。
func TestQuizV2AIExplainSingleflightKeyIsProfileScoped(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t, "alpha", "beta")
	ctx := context.Background()
	alphaID := qv2ProfileID("alpha")
	betaID := qv2ProfileID("beta")

	mock := newQv2MockUpstream(t,
		"### 为什么选 A（排除易混项）\n讲解甲",
		"### 为什么选 A（排除易混项）\n讲解乙",
	)
	mock.delay = 100 * time.Millisecond
	routes := mock.route()

	start := make(chan struct{})
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, pid := range []string{alphaID, betaID} {
		wg.Add(1)
		go func(i int, pid string) {
			defer wg.Done()
			<-start
			_, errs[i] = svc.GetOrGenerateQuestionAIExplainForProfile(ctx, routes, pid, "q3", false)
		}(i, pid)
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("profile request %d: %v", i, err)
		}
	}
	if calls := len(mock.snapshot()); calls != 2 {
		t.Fatalf("cross-profile singleflight calls = %d, want 2 (key must include profileID)", calls)
	}
}

package routers

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	gosqlite "github.com/glebarez/sqlite"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
)

func buildGuestAPITestBank(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open(gosqlite.DriverName, path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open test bank: %v", err)
	}
	defer db.Close()

	stmts := []string{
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
		`CREATE INDEX idx_q_chapter ON quiz_questions(bank_key, chapter_id, sort_order)`,
		`CREATE INDEX idx_q_group ON quiz_questions(group_key, group_seq)`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("exec schema: %v", err)
		}
	}

	banks := [][]any{
		{"kaoyan", "考研考点分类题", 1, 5, "学科", "章节"},
		{"practitioner", "口腔执业医师考试题", 2, 2, "学科", "章节"},
		{"school", "院校真题", 3, 2, "学科", "章节"},
		{"final", "期末题库", 4, 1, "学科", "章节"},
	}
	for _, b := range banks {
		if _, err := db.Exec(`INSERT INTO quiz_banks (bank_key, name, sort_order, question_count, subject_label, chapter_label) VALUES (?, ?, ?, ?, ?, ?)`, b...); err != nil {
			t.Fatalf("insert bank: %v", err)
		}
	}

	nodes := [][]any{
		{"kaoyan:s:S1", "kaoyan", "", 1, "牙周病学", 1, 5, "S1"},
		{"kaoyan:c:C1", "kaoyan", "kaoyan:s:S1", 2, "第一章 概述", 1, 5, "C1"},
		{"practitioner:s:PS1", "practitioner", "", 1, "口内", 1, 2, "PS1"},
		{"practitioner:c:PC1", "practitioner", "practitioner:s:PS1", 2, "第一章", 1, 2, "PC1"},
	}
	for _, n := range nodes {
		if _, err := db.Exec(`INSERT INTO quiz_nodes (node_id, bank_key, parent_id, level, title, sort_order, question_count, identity_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, n...); err != nil {
			t.Fatalf("insert node: %v", err)
		}
	}

	opts := `[{"key":"A","text":"甲"},{"key":"B","text":"乙"},{"key":"C","text":"丙"}]`
	insertQ := func(qid, bank, sid, sname, cid, cname string, order int, stem, ans, year, school, dupJSON string) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO quiz_questions
			(qid, raw_id, bank_key, subject_id, subject_name, chapter_id, chapter_name, sort_order,
			 q_mode, type_str, group_key, group_seq, stem, options_json, answer, explanation,
			 restore_text, outline_text, difficulty, exam_year, school_name, dup_fingerprint,
			 dup_school_count, dup_schools_json)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			qid, qid, bank, sid, sname, cid, cname, order,
			service.QuizQModeSingle, "A1型题", "", 0, stem, opts, ans, "解析",
			"还原", "大纲", 2, year, school, "", 1, dupJSON); err != nil {
			t.Fatalf("insert question %s: %v", qid, err)
		}
	}
	for i := 1; i <= 5; i++ {
		insertQ(fmt.Sprintf("kaoyan:q%d", i), "kaoyan", "S1", "牙周病学", "C1", "第一章 概述", i,
			fmt.Sprintf("考研题 %d", i), "A", "2023", "四川大学", `["四川大学"]`)
	}
	insertQ("practitioner:p1", "practitioner", "PS1", "口内", "PC1", "第一章", 1, "执医题 1", "B", "2022", "某校", `["某校"]`)
	insertQ("practitioner:p2", "practitioner", "PS1", "口内", "PC1", "第一章", 2, "执医题 2", "A", "2021", "某校", `[]`)
	insertQ("school:s1", "school", "SS1", "私密", "SC1", "私密章", 1, "院校真题 1", "A", "2024", "四川大学", `["四川大学"]`)
	insertQ("school:s2", "school", "SS1", "私密", "SC1", "私密章", 2, "院校真题 2", "B", "2024", "北京大学", `["北京大学"]`)
	insertQ("final:f1", "final", "FS1", "期末", "FC1", "期末章", 1, "期末题 1", "A", "2024", "某校", `[]`)
}

func setupGuestAPITestServer(t *testing.T) (*gin.Engine, *service.QuizV2Service, string) {
	t.Helper()
	quizGateLimiter.reset()
	resetGuestAPIState()
	t.Cleanup(func() {
		quizGateLimiter.reset()
		resetGuestAPIState()
	})
	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	buildGuestAPITestBank(t, bankPath)
	return newQuizTestServer(t, []string{quizTestPassphrase}, bankPath)
}

func TestBlogQuizV2GuestAPIEndpointsNoCookie(t *testing.T) {
	r, _, _ := setupGuestAPITestServer(t)

	// 1. GET /guest/tree（无需 Cookie，验证扁平 JSON 与 10 分钟缓存）
	rec := quizDo(r, http.MethodGet, "/api/blog/quiz/guest/tree?bank=kaoyan", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /guest/tree = %d, body=%s", rec.Code, rec.Body.String())
	}
	var treeResp dto.QuizGuestTreeResp
	if err := json.Unmarshal(rec.Body.Bytes(), &treeResp); err != nil {
		t.Fatalf("unmarshal tree: %v", err)
	}
	if treeResp.Bank != "kaoyan" || treeResp.Total != 5 || len(treeResp.Nodes) != 1 {
		t.Fatalf("unexpected tree resp: %+v", treeResp)
	}
	if _, hit := guestTreeRespCache.get("kaoyan"); !hit {
		t.Fatalf("expected kaoyan tree response to be cached")
	}

	// 验证第二个白名单库也能缓存，且缓存上限为 2。
	rec2 := quizDo(r, http.MethodGet, "/api/blog/quiz/guest/tree?bank=practitioner", "", nil)
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET /guest/tree?bank=practitioner = %d, body=%s", rec2.Code, rec2.Body.String())
	}
	guestTreeRespCache.set("school", []byte(`{"bank":"school"}`))
	if _, hit := guestTreeRespCache.get("school"); hit {
		t.Fatalf("non-whitelist bank must not be stored in tree cache")
	}

	// 2. GET /guest/facets（强制 years: []）
	rec = quizDo(r, http.MethodGet, "/api/blog/quiz/guest/facets?bank=kaoyan&subjectId=S1", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /guest/facets = %d, body=%s", rec.Code, rec.Body.String())
	}
	var facetsRaw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &facetsRaw); err != nil {
		t.Fatalf("unmarshal facets raw: %v", err)
	}
	yearsVal, exists := facetsRaw["years"]
	if !exists {
		t.Fatalf("facets missing years field: %s", rec.Body.String())
	}
	yearsSlice, ok := yearsVal.([]any)
	if !ok || len(yearsSlice) != 0 {
		t.Fatalf("facets years must be empty array [], got %#v", yearsVal)
	}

	// 3. GET /guest/queue（size 夹取与 exclude 过滤）
	rec = quizDo(r, http.MethodGet, "/api/blog/quiz/guest/queue?bank=kaoyan&chapterId=C1&size=2&exclude=kaoyan:q1", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /guest/queue = %d, body=%s", rec.Code, rec.Body.String())
	}
	var qResp dto.QuizGuestQueueResp
	if err := json.Unmarshal(rec.Body.Bytes(), &qResp); err != nil {
		t.Fatalf("unmarshal queue: %v", err)
	}
	if qResp.Bank != "kaoyan" || len(qResp.Questions) != 2 || !qResp.HasMore || qResp.NextCursor == "" {
		t.Fatalf("unexpected queue resp: %+v", qResp)
	}
	if qResp.Questions[0].QID == "kaoyan:q1" {
		t.Fatalf("excluded qid should not be returned")
	}
	if qResp.Questions[0].ExamYear != "" || qResp.Questions[0].SchoolName != "" || len(qResp.Questions[0].DupSchools) != 0 {
		t.Fatalf("guest queue leaked school/year metadata: %+v", qResp.Questions[0])
	}

	// 4. POST /guest/cards-fetch（返回 {"questions": [...]} 并过滤非白名单 qid）
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/guest/cards-fetch", `{"qids":["kaoyan:q1","school:s1"]}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /guest/cards-fetch = %d, body=%s", rec.Code, rec.Body.String())
	}
	var cfResp struct {
		Questions []dto.QuizQuestionDTO `json:"questions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &cfResp); err != nil {
		t.Fatalf("unmarshal cards-fetch: %v", err)
	}
	if len(cfResp.Questions) != 1 || cfResp.Questions[0].QID != "kaoyan:q1" {
		t.Fatalf("unexpected cards-fetch resp: %+v", cfResp)
	}

	// 5. POST /guest/eval（无状态判分返回 QuizGuestEvalResp）
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/guest/eval", `{"qid":"kaoyan:q1","choice":"A","mode":"quiz"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /guest/eval = %d, body=%s", rec.Code, rec.Body.String())
	}
	var evalResp dto.QuizGuestEvalResp
	if err := json.Unmarshal(rec.Body.Bytes(), &evalResp); err != nil {
		t.Fatalf("unmarshal eval: %v", err)
	}
	if evalResp.QID != "kaoyan:q1" || evalResp.Bank != "kaoyan" || !evalResp.Correct || evalResp.CorrectAnswer != "A" {
		t.Fatalf("unexpected eval resp: %+v", evalResp)
	}
}

func TestBlogQuizV2GuestAPISecurityAndBounds(t *testing.T) {
	r, _, _ := setupGuestAPITestServer(t)

	// 白名单拦截：403 + 中文提示。
	for _, path := range []string{
		"/api/blog/quiz/guest/tree?bank=school",
		"/api/blog/quiz/guest/facets?bank=final",
		"/api/blog/quiz/guest/queue?bank=school",
	} {
		rec := quizDo(r, http.MethodGet, path, "", nil)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s = %d, want 403, body=%s", path, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), guestForbiddenMsg) {
			t.Fatalf("GET %s missing forbidden msg: %s", path, rec.Body.String())
		}
	}

	rec := quizDo(r, http.MethodPost, "/api/blog/quiz/guest/eval", `{"qid":"school:s1","choice":"A","mode":"quiz"}`, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST /guest/eval school qid = %d, want 403, body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), guestForbiddenMsg) {
		t.Fatalf("POST /guest/eval missing forbidden msg: %s", rec.Body.String())
	}

	// 不存在的 qid 返回 404。
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/guest/eval", `{"qid":"kaoyan:missing","choice":"A","mode":"quiz"}`, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST /guest/eval missing qid = %d, want 404", rec.Code)
	}

	// 高级路由严禁挂在 /api/blog/quiz/guest 下。
	for _, methodPath := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/blog/quiz/guest/ai-explain"},
		{http.MethodPost, "/api/blog/quiz/guest/ai-explain"},
		{http.MethodGet, "/api/blog/quiz/guest/leaderboard"},
		{http.MethodPost, "/api/blog/quiz/guest/import-guest-progress"},
		{http.MethodGet, "/api/blog/quiz/guest/annotations"},
		{http.MethodGet, "/api/blog/quiz/guest/feedback"},
		{http.MethodGet, "/api/blog/quiz/guest/export/markdown"},
		{http.MethodGet, "/api/blog/quiz/guest/questions"},
	} {
		rec = quizDo(r, methodPath.method, methodPath.path, "", nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s = %d, want 404", methodPath.method, methodPath.path, rec.Code)
		}
	}

	// cards-fetch 超过 100 条 qid 返回 400。
	tooMany := make([]string, 101)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("kaoyan:q%d", i)
	}
	rawTooMany, _ := json.Marshal(map[string]any{"qids": tooMany})
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/guest/cards-fetch", string(rawTooMany), nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST /guest/cards-fetch 101 qids = %d, want 400", rec.Code)
	}

	// MaxBytesReader(64KB) 超大请求体返回 413。
	oversize := `{"qid":"kaoyan:q1","choice":"` + strings.Repeat("A", 66<<10) + `"}`
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/guest/eval", oversize, nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("POST /guest/eval oversize = %d, want 413", rec.Code)
	}
	oversizeCards := `{"qids":["` + strings.Repeat("k", 66<<10) + `"]}`
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/guest/cards-fetch", oversizeCards, nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("POST /guest/cards-fetch oversize = %d, want 413", rec.Code)
	}
}

func TestGuestLRUEvictionAndDailyBudget(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, guestBudgetLoc)
	rl := newGuestLRURateLimiter(guestLimiterMaxKeys, time.Minute, 5)
	rl.now = func() time.Time { return now }

	// 插入 10,500 个 key，确认硬上限保持为 10,000 且淘汰最久未用 key。
	for i := 0; i < 10500; i++ {
		if !rl.allow(fmt.Sprintf("10.0.%d.%d", i/256, i%256)) {
			t.Fatalf("unexpected deny for key %d", i)
		}
	}
	if got := rl.len(); got != guestLimiterMaxKeys {
		t.Fatalf("rate limiter len = %d, want %d", got, guestLimiterMaxKeys)
	}
	rl.mu.Lock()
	_, hasOldest := rl.items["10.0.0.0"]
	_, hasNewest := rl.items[fmt.Sprintf("10.0.%d.%d", 10499/256, 10499%256)]
	rl.mu.Unlock()
	if hasOldest {
		t.Fatalf("expected oldest key 10.0.0.0 to be evicted")
	}
	if !hasNewest {
		t.Fatalf("expected newest key to remain")
	}

	// 验证日预算表同样受 LRU 10,000 容量上限保护且跨日重置。
	budget := newGuestLRUDailyBudget(guestLimiterMaxKeys, guestQueueDailyCap)
	budget.now = func() time.Time { return now }
	for i := 0; i < 10500; i++ {
		budget.consume(fmt.Sprintf("10.1.%d.%d", i/256, i%256), 1)
	}
	if got := budget.len(); got != guestLimiterMaxKeys {
		t.Fatalf("daily budget len = %d, want %d", got, guestLimiterMaxKeys)
	}
	budget.consume("203.0.113.10", 600)
	if budget.hasRemaining("203.0.113.10") {
		t.Fatalf("expected daily budget to be exhausted at 600")
	}
	now = now.Add(24 * time.Hour)
	if !budget.hasRemaining("203.0.113.10") {
		t.Fatalf("expected daily budget to reset on next day")
	}
}

func TestBlogQuizV2GuestAPIDailyBudgetsAndRateLimits(t *testing.T) {
	r, _, _ := setupGuestAPITestServer(t)

	// 验证 /guest/queue 每日预算 600 触发 429，跨日后恢复。
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, guestBudgetLoc)
	guestQueueDailyBudget.now = func() time.Time { return now }
	guestCardsDailyBudget.now = func() time.Time { return now }
	t.Cleanup(func() {
		guestQueueDailyBudget.now = time.Now
		guestCardsDailyBudget.now = time.Now
	})

	reqQueue := func() int {
		rec := quizDo(r, http.MethodGet, "/api/blog/quiz/guest/queue?bank=kaoyan&size=5", "", nil)
		return rec.Code
	}
	// 先消耗 595 题，剩余 5 题，下一次实际返回 5 题刚好触顶 600，再下一次触发 429。
	guestQueueDailyBudget.consume("192.0.2.1", 595)
	if code := reqQueue(); code != http.StatusOK {
		t.Fatalf("queue at 595/600 = %d, want 200", code)
	}
	if code := reqQueue(); code != http.StatusTooManyRequests {
		t.Fatalf("queue at 600/600 = %d, want 429", code)
	}
	now = now.Add(24 * time.Hour)
	if code := reqQueue(); code != http.StatusOK {
		t.Fatalf("queue after day rollover = %d, want 200", code)
	}

	// 验证 /guest/cards-fetch 每日预算 1200 触发 429。
	guestCardsDailyBudget.consume("192.0.2.1", 1199)
	rec := quizDo(r, http.MethodPost, "/api/blog/quiz/guest/cards-fetch", `{"qids":["kaoyan:q1"]}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cards-fetch at 1199/1200 = %d, want 200", rec.Code)
	}
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/guest/cards-fetch", `{"qids":["kaoyan:q1"]}`, nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("cards-fetch at 1200/1200 = %d, want 429", rec.Code)
	}

	// 验证 /guest/tree 30 次/分/IP 限流。
	guestTreeLimiter.reset()
	for i := 0; i < guestTreeRateLimit; i++ {
		rec = quizDo(r, http.MethodGet, "/api/blog/quiz/guest/tree?bank=kaoyan", "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("tree req %d = %d, want 200", i+1, rec.Code)
		}
	}
	rec = quizDo(r, http.MethodGet, "/api/blog/quiz/guest/tree?bank=kaoyan", "", nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("tree req 31 = %d, want 429", rec.Code)
	}
}

func TestBlogQuizV2GuestImportProgress(t *testing.T) {
	r, _, userDBPath := setupGuestAPITestServer(t)

	payload := `{"cards":[{"qid":"kaoyan:q1","state":2,"stability":5.5,"difficulty":4.2,"reps":2,"dueAt":1800000000,"lastReviewAt":1700000000},{"qid":"school:s1","state":2,"stability":3,"difficulty":5,"reps":1}],"states":[{"qid":"kaoyan:q1","status":1,"attemptCount":2,"lastCorrect":true}]}`

	// 1. 未登录返回 401。
	rec := quizDo(r, http.MethodPost, "/api/blog/quiz/import-guest-progress", payload, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated import = %d, want 401", rec.Code)
	}

	// 登录拿到 Cookie。
	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d, body=%s", authRec.Code, authRec.Body.String())
	}
	cookie := quizSessionCookie(t, authRec)

	// 2. 第 1 次导入成功，过滤 school:s1 且不写入 quiz_profile_daily_stats。
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/import-guest-progress", payload, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("import #1 = %d, body=%s", rec.Code, rec.Body.String())
	}
	var impResp dto.QuizGuestImportResp
	if err := json.Unmarshal(rec.Body.Bytes(), &impResp); err != nil {
		t.Fatalf("unmarshal import resp: %v", err)
	}
	if impResp.ImportedCards != 1 || impResp.ImportedStates != 1 || impResp.RejectedBank != 1 {
		t.Fatalf("unexpected import resp: %+v", impResp)
	}

	userDB, err := sql.Open(gosqlite.DriverName, userDBPath)
	if err != nil {
		t.Fatalf("open user db: %v", err)
	}
	defer userDB.Close()
	var dailyCount int
	if err := userDB.QueryRow(`SELECT COUNT(*) FROM quiz_profile_daily_stats`).Scan(&dailyCount); err != nil {
		t.Fatalf("query quiz_profile_daily_stats: %v", err)
	}
	if dailyCount != 0 {
		t.Fatalf("quiz_profile_daily_stats count = %d, want 0", dailyCount)
	}

	// 3. 验证载荷超过 std 2MB 限制（约 2.2MB 空白填充）仍能通过。
	bigValid := payload + strings.Repeat(" ", 2<<20+200<<10)
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/import-guest-progress", bigValid, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("import #2 (>2MB) = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}

	// 4. 第 3 次成功，第 4 次触发每小时 3 次频控返回 429。
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/import-guest-progress", `{"cards":[],"states":[]}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("import #3 = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/import-guest-progress", `{"cards":[],"states":[]}`, cookie)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("import #4 = %d, want 429, body=%s", rec.Code, rec.Body.String())
	}
}

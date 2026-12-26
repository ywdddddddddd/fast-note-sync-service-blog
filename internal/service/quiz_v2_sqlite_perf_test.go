package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/dto"
)

// qv2TestCacheVersion 读取指定档案的当前写版本（测试辅助）。
func qv2TestCacheVersion(svc *QuizV2Service, profileID string) uint64 {
	svc.profileCacheMu.Lock()
	defer svc.profileCacheMu.Unlock()
	if e := svc.profileCache[profileID]; e != nil {
		return e.version
	}
	return 0
}

// qv2TestCheckConnsPragmas 同时持有 n 条连接并逐条断言 PRAGMA 生效。
func qv2TestCheckConnsPragmas(t *testing.T, db *sql.DB, n int, checks map[string]string) {
	t.Helper()
	ctx := context.Background()
	conns := make([]*sql.Conn, 0, n)
	for i := 0; i < n; i++ {
		conn, err := db.Conn(ctx)
		if err != nil {
			t.Fatalf("acquire conn %d: %v", i, err)
		}
		conns = append(conns, conn)
	}
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()
	for i, conn := range conns {
		for pragma, want := range checks {
			var got any
			if err := conn.QueryRowContext(ctx, "PRAGMA "+pragma).Scan(&got); err != nil {
				t.Fatalf("conn %d PRAGMA %s: %v", i, pragma, err)
			}
			if gotStr := fmt.Sprint(got); gotStr != want {
				t.Fatalf("conn %d PRAGMA %s = %v, want %s", i, pragma, got, want)
			}
		}
	}
}

// TestQuizV2SQLiteDSNPragmasAndReadWriteSplit 验证 DSN 级 PRAGMA 在每条连接生效、读写连接池分离、
// 只读池拒绝写入，以及 userWriteDB.BeginTx（_txlock=immediate）正常工作。
func TestQuizV2SQLiteDSNPragmasAndReadWriteSplit(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	dsn := qv2DSN("quiz-user.sqlite3", qv2UserWriteDSNPragmas...)
	if !strings.Contains(dsn, "_txlock=immediate") {
		t.Fatalf("write DSN missing top-level _txlock=immediate: %s", dsn)
	}
	if strings.Contains(dsn, "_pragma=_txlock") {
		t.Fatalf("_txlock must not be encoded as _pragma: %s", dsn)
	}

	writeDB, err := svc.writeDB()
	if err != nil {
		t.Fatalf("writeDB: %v", err)
	}
	readDB, err := svc.readDB()
	if err != nil {
		t.Fatalf("readDB: %v", err)
	}
	bankDB, err := svc.bank()
	if err != nil {
		t.Fatalf("bank: %v", err)
	}

	qv2TestCheckConnsPragmas(t, writeDB, 1, map[string]string{
		"journal_mode":       "wal",
		"busy_timeout":       "5000",
		"synchronous":        "1",
		"foreign_keys":       "1",
		"cache_size":         "-16000",
		"temp_store":         "2",
		"wal_autocheckpoint": "1000",
		"journal_size_limit": "67108864",
	})

	readChecks := map[string]string{
		"query_only":   "1",
		"busy_timeout": "5000",
		"cache_size":   "-16000",
		"temp_store":   "2",
		"foreign_keys": "1",
	}
	qv2TestCheckConnsPragmas(t, readDB, 4, readChecks)

	bankChecks := map[string]string{
		"query_only":   "1",
		"busy_timeout": "5000",
		"cache_size":   "-16000",
		"temp_store":   "2",
	}
	if runtime.GOOS != "windows" {
		bankChecks["mmap_size"] = "134217728"
	}
	qv2TestCheckConnsPragmas(t, bankDB, 3, bankChecks)

	// 只读连接池必须拒绝写入。
	if _, err := readDB.ExecContext(ctx,
		`INSERT INTO quiz_user_prefs (profile_id, prefs_json, updated_at) VALUES ('p1', '{}', 0)`); err == nil {
		t.Fatal("userReadDB must reject writes via query_only(1)")
	}

	// userWriteDB.BeginTx（BEGIN IMMEDIATE）可正常执行，未提交写对只读池不可见。
	tx, err := writeDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("writeDB.BeginTx: %v", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO quiz_user_prefs (profile_id, prefs_json, updated_at) VALUES ('p1', '{"nickname":"tx"}', 1)`); err != nil {
		_ = tx.Rollback()
		t.Fatalf("tx insert: %v", err)
	}
	var visible int
	if err := readDB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM quiz_user_prefs WHERE profile_id = 'p1'`).Scan(&visible); err != nil {
		_ = tx.Rollback()
		t.Fatalf("read before commit: %v", err)
	}
	if visible != 0 {
		_ = tx.Rollback()
		t.Fatalf("uncommitted write visible to read pool: %d", visible)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("tx commit: %v", err)
	}
	if err := readDB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM quiz_user_prefs WHERE profile_id = 'p1'`).Scan(&visible); err != nil {
		t.Fatalf("read after commit: %v", err)
	}
	if visible != 1 {
		t.Fatalf("committed write not visible: %d", visible)
	}

	// 回滚不留下任何写入。
	tx2, err := writeDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("second BeginTx: %v", err)
	}
	if _, err := tx2.ExecContext(ctx,
		`UPDATE quiz_user_prefs SET prefs_json = '{"nickname":"rolled-back"}' WHERE profile_id = 'p1'`); err != nil {
		_ = tx2.Rollback()
		t.Fatalf("tx2 update: %v", err)
	}
	if err := tx2.Rollback(); err != nil {
		t.Fatalf("tx2 rollback: %v", err)
	}
	var raw string
	if err := readDB.QueryRowContext(ctx,
		`SELECT prefs_json FROM quiz_user_prefs WHERE profile_id = 'p1'`).Scan(&raw); err != nil {
		t.Fatalf("read after rollback: %v", err)
	}
	if raw != `{"nickname":"tx"}` {
		t.Fatalf("rollback polluted prefs_json: %s", raw)
	}
}

// TestQuizV2SubmitAnswerSingleTxAtomicityAndCacheInvalidation 验证 SubmitAnswer 单事务原子性
// （中途失败整体回滚且不污染快照缓存）、提交后缓存失效、幂等重放与 RetractAnswer 还原。
func TestQuizV2SubmitAnswerSingleTxAtomicityAndCacheInvalidation(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "atomic-plan", Scope: dto.QuizPlanScope{Banks: []string{"oral"}},
		DailyNew: 5, DailyReview: 5, SetActive: true,
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}
	snap0, err := svc.qv2LoadSnapshot(ctx, "p1")
	if err != nil {
		t.Fatalf("load snapshot 0: %v", err)
	}
	ver0 := qv2TestCacheVersion(svc, "p1")

	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("writeDB: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`CREATE TRIGGER qv2_test_abort_review_log BEFORE INSERT ON quiz_review_log
		 BEGIN SELECT RAISE(ABORT, 'forced review log failure'); END`); err != nil {
		t.Fatalf("create abort trigger: %v", err)
	}
	_, submitErr := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "A", AttemptID: "att-atomic", PlanID: plan.PlanID,
	})
	if submitErr == nil {
		t.Fatal("SubmitAnswer must fail when review log insert is aborted")
	}
	if _, err := db.ExecContext(ctx, `DROP TRIGGER qv2_test_abort_review_log`); err != nil {
		t.Fatalf("drop abort trigger: %v", err)
	}

	// 事务内所有写入必须整体回滚。
	for _, table := range []string{
		"quiz_review_log", "quiz_user_state", "quiz_srs_cards",
		"quiz_profile_daily_stats", "quiz_plan_daily_logs", "quiz_checkpoints",
	} {
		var n int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE profile_id = 'p1'`).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if n != 0 {
			t.Fatalf("table %s has %d rows after rolled-back SubmitAnswer, want 0", table, n)
		}
	}

	// 回滚不得递增版本或污染缓存。
	if verAfterFail := qv2TestCacheVersion(svc, "p1"); verAfterFail != ver0 {
		t.Fatalf("version changed on rollback: %d -> %d", ver0, verAfterFail)
	}
	snapAfterFail, err := svc.qv2LoadSnapshot(ctx, "p1")
	if err != nil {
		t.Fatalf("load snapshot after rollback: %v", err)
	}
	if snapAfterFail != snap0 {
		t.Fatal("rolled-back transaction must not invalidate or replace cached snapshot")
	}

	// 正常提交后，写后读必须立即看到最新状态（缓存已在 Commit 后失效）。
	resp, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "A", AttemptID: "att-ok", PlanID: plan.PlanID,
	})
	if err != nil {
		t.Fatalf("submit ok: %v", err)
	}
	if resp.Replay || !resp.Correct || resp.UserState.AttemptCount != 1 {
		t.Fatalf("submit response = %+v", resp)
	}
	ver1 := qv2TestCacheVersion(svc, "p1")
	if ver1 <= ver0 {
		t.Fatalf("version must increment after commit: %d -> %d", ver0, ver1)
	}
	snap1, err := svc.qv2LoadSnapshot(ctx, "p1")
	if err != nil {
		t.Fatalf("load snapshot 1: %v", err)
	}
	if snap1 == snap0 {
		t.Fatal("snapshot cache must be invalidated after commit")
	}
	if st, ok := snap1.states["q1"]; !ok || st.Attempts != 1 {
		t.Fatalf("snapshot after commit state q1 = %+v, ok=%v", st, ok)
	}
	if _, ok := snap1.cards["q1"]; !ok {
		t.Fatal("snapshot after commit missing q1 card")
	}

	// 幂等重放：同一 AttemptID 不再写第二行、不重复计数。
	replay, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q1", Choice: "B", AttemptID: "att-ok", PlanID: plan.PlanID,
	})
	if err != nil {
		t.Fatalf("replay submit: %v", err)
	}
	if !replay.Replay || replay.Correct != resp.Correct || replay.UserState.AttemptCount != 1 {
		t.Fatalf("replay response = %+v", replay)
	}
	var logs, attempts int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM quiz_review_log WHERE profile_id = 'p1' AND qid = 'q1'`).Scan(&logs); err != nil {
		t.Fatalf("count review logs: %v", err)
	}
	if err := db.QueryRowContext(ctx,
		`SELECT attempt_count FROM quiz_user_state WHERE profile_id = 'p1' AND qid = 'q1'`).Scan(&attempts); err != nil {
		t.Fatalf("read attempt_count: %v", err)
	}
	if logs != 1 || attempts != 1 {
		t.Fatalf("idempotent replay wrote duplicate state: logs=%d attempts=%d", logs, attempts)
	}

	// RetractAnswer 还原状态与卡片，并同样在写后失效快照缓存。
	retract, err := svc.RetractAnswer(ctx, "p1", dto.QuizRetractReq{
		QID: "q1", AttemptID: "att-ok", Reason: "misclick", PlanID: plan.PlanID,
	})
	if err != nil {
		t.Fatalf("retract: %v", err)
	}
	if !retract.OK || !retract.Reverted || retract.RestoredUserState.AttemptCount != 0 || retract.RestoredSRS != nil {
		t.Fatalf("retract response = %+v", retract)
	}
	if ver2 := qv2TestCacheVersion(svc, "p1"); ver2 <= ver1 {
		t.Fatalf("version must increment after retract: %d -> %d", ver1, ver2)
	}
	snap2, err := svc.qv2LoadSnapshot(ctx, "p1")
	if err != nil {
		t.Fatalf("load snapshot 2: %v", err)
	}
	if st, ok := snap2.states["q1"]; ok && st.Attempts != 0 {
		t.Fatalf("snapshot after retract q1 attempts = %d, want 0", st.Attempts)
	}
	if _, ok := snap2.cards["q1"]; ok {
		t.Fatal("snapshot after retract still has q1 card")
	}
	var retracted int
	if err := db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(retracted), 0) FROM quiz_review_log WHERE profile_id = 'p1' AND qid = 'q1'`).Scan(&retracted); err != nil {
		t.Fatalf("read retracted: %v", err)
	}
	if retracted != 1 {
		t.Fatalf("retracted sum = %d, want 1", retracted)
	}
}

// TestQuizV2BackpressureStreakSingleRangeQueryEquivalenceAndIndex 验证单条范围 SQL 计算的
// 反压连击与旧逐日查询逻辑等价，并确认覆盖索引 idx_quiz_review_log_plan_day 已创建。
func TestQuizV2BackpressureStreakSingleRangeQueryEquivalenceAndIndex(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	plan, err := svc.UpsertPlan(ctx, "p1", dto.QuizPlanUpsertReq{
		Name: "streak-plan", Scope: dto.QuizPlanScope{Banks: []string{"oral"}},
		DailyNew: 10, DailyReview: 5,
	})
	if err != nil {
		t.Fatalf("upsert plan: %v", err)
	}
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("writeDB: %v", err)
	}
	now := time.Now().Unix()
	createdAt := now - 30*86400
	if _, err := db.ExecContext(ctx,
		`UPDATE quiz_plans SET created_at = ? WHERE profile_id = 'p1' AND plan_id = ?`,
		createdAt, plan.PlanID); err != nil {
		t.Fatalf("update created_at: %v", err)
	}
	prefs := svc.qv2ProfileSchedulePrefs(ctx, "p1")
	dayYmd, _, _ := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)
	loc := qv2LoadLocation(prefs.Timezone)
	today, err := time.ParseInLocation(qv2DayLayout, dayYmd, loc)
	if err != nil {
		t.Fatalf("parse today: %v", err)
	}
	seedDay := func(offset, done int) {
		t.Helper()
		ymd := today.AddDate(0, 0, offset).Format(qv2DayLayout)
		if _, err := db.ExecContext(ctx,
			`INSERT INTO quiz_plan_daily_logs (profile_id, plan_id, day_ymd, new_done, review_done, correct_done, wrong_done)
			 VALUES ('p1', ?, ?, ?, 0, ?, 0)`,
			plan.PlanID, ymd, done, done); err != nil {
			t.Fatalf("seed day %d: %v", offset, err)
		}
	}
	// quota = 15, threshold = 0.8*15 = 12: done 5 is unfinished, done 15 is finished.
	seedDay(-1, 5)
	seedDay(-2, 5)
	seedDay(-3, 15) // 连续未完成在此中断
	seedDay(-4, 5)
	seedDay(-5, 5)
	seedDay(-6, 5)

	row, err := svc.qv2LoadPlanRow(ctx, "p1", plan.PlanID)
	if err != nil || row == nil {
		t.Fatalf("load plan row: %v", err)
	}
	got, err := svc.qv2BackpressureStreak(ctx, "p1", *row, now)
	if err != nil {
		t.Fatalf("qv2BackpressureStreak: %v", err)
	}

	// 用旧逐日 QueryRow 逻辑独立计算参考值。
	createdDay := time.Unix(max(0, row.CreatedAt), 0).In(loc).Format(qv2DayLayout)
	ref := 0
	for i := 1; i < 30; i++ {
		day := today.AddDate(0, 0, -i).Format(qv2DayLayout)
		if day < createdDay {
			break
		}
		quota := plan.DailyNew + plan.DailyReview
		if quota <= 0 {
			continue
		}
		var done int
		if err := db.QueryRowContext(ctx,
			`SELECT COALESCE(new_done, 0) + COALESCE(review_done, 0)
			   FROM quiz_plan_daily_logs WHERE profile_id = ? AND plan_id = ? AND day_ymd = ?`,
			"p1", plan.PlanID, day).Scan(&done); err != nil && err != sql.ErrNoRows {
			t.Fatalf("reference query day %s: %v", day, err)
		}
		if float64(done) >= qv2BackpressureRatio*float64(quota) {
			break
		}
		ref++
	}
	if got != ref || got != 2 {
		t.Fatalf("backpressure streak = %d, reference = %d, want 2", got, ref)
	}

	var idxName string
	if err := db.QueryRowContext(ctx,
		`SELECT name FROM sqlite_master WHERE type = 'index' AND name = 'idx_quiz_review_log_plan_day'`).Scan(&idxName); err != nil {
		t.Fatalf("idx_quiz_review_log_plan_day missing: %v", err)
	}
	if idxName != "idx_quiz_review_log_plan_day" {
		t.Fatalf("index name = %q", idxName)
	}
}

// TestQuizV2CachesBoundedAndInvalidated 验证 prefs/快照/自定义题库缓存有上限且写后失效，
// 以及合法 profileID 缓存绝不缓存非法 ID。
func TestQuizV2CachesBoundedAndInvalidated(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t, "alpha")
	ctx := context.Background()

	// prefs 缓存在 SavePrefs 后失效。
	if _, err := svc.qv2LoadPrefs(ctx, "p1"); err != nil {
		t.Fatalf("load prefs 0: %v", err)
	}
	if err := svc.SavePrefs(ctx, "p1", dto.QuizUserPrefs{Nickname: "缓存昵称"}); err != nil {
		t.Fatalf("save prefs: %v", err)
	}
	gotPrefs, err := svc.qv2LoadPrefs(ctx, "p1")
	if err != nil {
		t.Fatalf("load prefs 1: %v", err)
	}
	if gotPrefs.Nickname != "缓存昵称" {
		t.Fatalf("prefs cache not invalidated after SavePrefs: %+v", gotPrefs)
	}

	// 上限：写入超过上限的档案后，缓存 map 大小必须被限制。
	for i := 0; i < qv2PrefsCacheMax+32; i++ {
		pid := fmt.Sprintf("prefs-%03d", i)
		if _, err := svc.qv2LoadPrefs(ctx, pid); err != nil {
			t.Fatalf("load prefs %s: %v", pid, err)
		}
	}
	svc.prefsCacheMu.Lock()
	prefsLen := len(svc.prefsCache)
	svc.prefsCacheMu.Unlock()
	if prefsLen > qv2PrefsCacheMax {
		t.Fatalf("prefsCache len = %d, cap = %d", prefsLen, qv2PrefsCacheMax)
	}

	for i := 0; i < qv2SnapshotCacheMax+32; i++ {
		pid := fmt.Sprintf("snap-%03d", i)
		if _, err := svc.qv2LoadSnapshot(ctx, pid); err != nil {
			t.Fatalf("load snapshot %s: %v", pid, err)
		}
	}
	svc.profileCacheMu.Lock()
	snapLen := len(svc.profileCache)
	svc.profileCacheMu.Unlock()
	if snapLen > qv2SnapshotCacheMax {
		t.Fatalf("profileCache len = %d, cap = %d", snapLen, qv2SnapshotCacheMax)
	}

	for i := 0; i < qv2CustomBankCacheMax+32; i++ {
		pid := fmt.Sprintf("custom-%03d", i)
		if _, _, err := svc.qv2BanksFor(ctx, pid); err != nil {
			t.Fatalf("banksFor %s: %v", pid, err)
		}
	}
	svc.customBankMu.Lock()
	customLen := len(svc.customBankCache)
	svc.customBankMu.Unlock()
	if customLen > qv2CustomBankCacheMax {
		t.Fatalf("customBankCache len = %d, cap = %d", customLen, qv2CustomBankCacheMax)
	}

	// 合法 profileID 缓存：只缓存配置中存在的 ID，非法 ID 绝不进入缓存。
	validID, ok := svc.VerifyPassphrase("alpha")
	if !ok || validID == "" {
		t.Fatal("alpha passphrase must resolve")
	}
	validCookie := svc.IssueSessionCookieValue(validID)
	if got, ok := svc.VerifySessionCookieValue(validCookie); !ok || got != validID {
		t.Fatalf("valid cookie verify = (%q, %v)", got, ok)
	}
	invalidCookie := svc.IssueSessionCookieValue("not-configured-profile")
	if _, ok := svc.VerifySessionCookieValue(invalidCookie); ok {
		t.Fatal("cookie for unconfigured profile must be rejected")
	}
	svc.validProfileMu.Lock()
	_, validCached := svc.validProfiles[validID]
	_, invalidCached := svc.validProfiles["not-configured-profile"]
	validLen := len(svc.validProfiles)
	svc.validProfileMu.Unlock()
	if !validCached {
		t.Fatal("valid profile id should be cached")
	}
	if invalidCached {
		t.Fatal("invalid profile id must never be cached")
	}
	if validLen > qv2ValidProfileCacheMax {
		t.Fatalf("validProfiles len = %d, cap = %d", validLen, qv2ValidProfileCacheMax)
	}
}

// TestQuizV2RelatedNotesDisabledLightweightExistence 验证配置关闭时 GetQuestionRelatedNotes 仍做
// 轻量主键存在性校验：存在返回 Enabled=false，不存在返回 ErrQuizQuestionNotFound。
func TestQuizV2RelatedNotesDisabledLightweightExistence(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()

	resp, err := svc.GetQuestionRelatedNotes(ctx, "p1", "q1")
	if err != nil {
		t.Fatalf("disabled related notes existing qid: %v", err)
	}
	if resp == nil || resp.Enabled || len(resp.Items) != 0 {
		t.Fatalf("disabled related notes response = %+v", resp)
	}
	if _, err := svc.GetQuestionRelatedNotes(ctx, "p1", "missing-qid"); !errors.Is(err, ErrQuizQuestionNotFound) {
		t.Fatalf("disabled related notes missing qid err = %v, want ErrQuizQuestionNotFound", err)
	}
	if _, err := svc.GetQuestionRelatedNotes(ctx, "p1", "c_deadbeef01:missing"); !errors.Is(err, ErrQuizQuestionNotFound) {
		t.Fatalf("disabled related notes missing custom qid err = %v, want ErrQuizQuestionNotFound", err)
	}
}

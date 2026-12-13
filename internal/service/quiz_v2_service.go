package service

// Quiz v2: a two-database practice engine.
//
//   quiz-bank.sqlite3  — the frozen, read-only question bank built offline by
//                        scripts/build_quiz_bank.py. Never written here.
//   quiz-user.sqlite3  — everything a reader produces: answers, memory cards, plans, exam
//                        history. One row per profile, so two passphrases never see each
//                        other's progress.
//
// The two files are deliberately not joined in SQL: they are separate connections, and the
// user database is the only one that can be written. Cross-database work therefore happens in
// Go, over qid sets small enough (the bank is ~13k rows) that it stays a few milliseconds.
//
// 刷题 v2：双数据库练习引擎。
//
//   quiz-bank.sqlite3  —— 由 scripts/build_quiz_bank.py 离线构建的冻结只读题库，这里从不写入。
//   quiz-user.sqlite3  —— 读者产生的一切：作答、记忆卡片、计划、模考历史。按 profile 一行一档，
//                          两个口令因此永远看不到彼此的进度。
//
// 两个文件刻意不在 SQL 里 join：它们是各自独立的连接，而只有用户库可写。跨库的工作因此在 Go
// 里完成，涉及的 qid 集合足够小（题库约一万三千行），耗时仍是几毫秒。

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"
	"unicode"
	"unicode/utf8"

	gosqlite "github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/haierkeys/fast-note-sync-service/internal/config"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"go.uber.org/zap"
)

// Question status values, frozen by the user-database schema.
//
// 题目状态值，由用户库表结构冻结。
const (
	QuizStatusUndone   = 0 // 未做
	QuizStatusMastered = 1 // 已掌握 / 做对
	QuizStatusFuzzy    = 2 // 模糊 / Hard
	QuizStatusWrong    = 3 // 错题 / 不会
)

// Question modes, frozen by the bank's q_mode column and mirrored by the workbench UI. The four
// values are the whole contract between the bank, the judge and the browser: 1 single choice,
// 2 multiple choice, 3 true/false, 4 subjective. Whether a question is objective is decided from
// q_mode, not from its type string, so a future bank cannot make the judge treat a case-analysis
// question as a single choice — and a multiple-choice question can never be mistaken for a
// subjective one, nor the other way round.
//
// 题目模式，由题库的 q_mode 列与工作台界面共同冻结。四个值就是题库、判分器与浏览器之间的全部
// 契约：1 单选、2 多选、3 判断、4 主观。一道题是否客观题由 q_mode 决定，而不是由题型字符串决定，
// 因此将来的题库无法让判分器把病例分析题当成单选——多选题也绝不会被误判为主观题，反之亦然。
const (
	QuizQModeSingle     = 1 // 单选：A1 / A2 / A3-A4 / B型 / 单选
	QuizQModeMulti      = 2 // 多选：多选题 / X型题
	QuizQModeJudge      = 3 // 判断：对 / 错
	QuizQModeSubjective = 4 // 主观：名词解释 / 简答 / 填空 / 论述 / 病例分析 / 病史采集
)

// Session cookie lifetime. 180 days: long enough that a reader is not asked for the passphrase
// every term, short enough that a leaked cookie eventually dies on its own.
//
// 会话 Cookie 有效期。180 天：读者不必每学期重新输入口令，而泄露的 Cookie 终会自行失效。
const qv2SessionTTLSeconds int64 = 180 * 86400

const (
	qv2DayLayout = "2006-01-02"
	// qv2CandidateLimit caps the candidate qid read. It must stay above the whole bank: a scope
	// that silently stops at the cap would make "随机 20 题" draw from the first 50k questions
	// only, and a plan would under-count its own range without saying so. The shipped bank is
	// ~36k rows today and the target is a full 150k+ library, so the cap is set well past it.
	//
	// qv2CandidateLimit 是候选 qid 读取的上限。它必须高于整库：一个悄悄停在上限的范围会让
	// 「随机 20 题」只从最前面五万题里抽，计划也会无声地少算自己的范围。现网题库约 3.6 万行，
	// 目标是 15 万+ 的全库，因此上限设得远高于它。
	qv2CandidateLimit = 300000
	qv2DefaultLimit   = 20
	qv2MaxLimit       = 200
	qv2ChunkSize      = 400
)

const (
	// qv2BankCheckInterval is how often a live bank handle re-stats its file. Two seconds keeps a
	// hot reload visible almost immediately while costing one stat per two seconds instead of one
	// per query.
	//
	// qv2BankCheckInterval 是已打开的题库句柄重新 stat 文件的间隔。两秒让热重载几乎立刻生效，
	// 代价是每两秒一次 stat，而不是每次查询一次。
	qv2BankCheckInterval = 2 * time.Second
	// qv2BankCloseDelay is how long the replaced handle stays open. In-flight queries on the old
	// connection keep running to completion, so a reload never fails a request that was already
	// reading the previous bank.
	//
	// qv2BankCloseDelay 是被替换句柄保持打开的时长。旧连接上正在进行的查询会跑完，
	// 因此热重载绝不会让一个已经在读旧题库的请求失败。
	qv2BankCloseDelay = 30 * time.Second
)

// ErrQuizPlanNotFound is returned when a requested study plan does not exist for this profile.
//
// ErrQuizPlanNotFound 在本档案下找不到指定学习计划时返回。
var ErrQuizPlanNotFound = errors.New("quiz v2: plan not found")

// ErrQuizQuestionNotFound is returned when the question bank does not hold the requested qid.
//
// ErrQuizQuestionNotFound 在题库中找不到指定题目时返回。
var ErrQuizQuestionNotFound = errors.New("quiz v2: question not found")

// QuizV2Service is the practice engine. It is safe for concurrent use: the user database is
// limited to one connection (SQLite allows a single writer anyway), and the bank connection is
// guarded by bankMu because it is opened lazily, may be reopened when a deployment drops a new
// bank file in place, and owns the directory-tree index built alongside it.
//
// QuizV2Service 是练习引擎。它可并发使用：用户库限制为单连接（SQLite 本就只允许一个写者），
// 题库连接由 bankMu 保护，因为它是懒加载的、部署替换题库文件后可能重新打开，并拥有随它一起
// 构建的目录树索引。
type QuizV2Service struct {
	cfg        *config.BlogConfig
	signSecret string
	logger     *zap.Logger

	bankMu        sync.Mutex
	bankDB        *sql.DB
	bankRetired   []*sql.DB         // replaced handles still serving in-flight queries
	bankPath      string            // file the open handle was opened from
	bankModTime   time.Time         // its mtime when opened, to notice an atomic replacement
	bankSize      int64             // its size when opened, for the same reason
	bankCheckedAt time.Time         // when the file was last stat'ed
	qidBank       map[string]string // qid -> bank_key, built once per bank connection
	nodeCache     *qv2NodeIndex     // directory tree of the open bank, built with it

	userMu  sync.Mutex
	userDB  *sql.DB
	userErr error

	// explainCalls merges concurrent AI explanation requests for the same qid into one model
	// call: the first request generates, the rest wait and read its answer.
	//
	// explainCalls 把同一道题的并发 AI 讲解请求合并成一次模型调用：第一个请求生成，其余等待并读取它的结果。
	explainMu    sync.Mutex
	explainCalls map[string]*qv2ExplainCall

	// guardMu guards guards, the in-memory anti-cheat windows. They are deliberately not
	// persisted: a restart must not be able to launder a paused session, and a window that
	// outlives its 30 minutes is worthless anyway.
	//
	// guardMu 保护 guards，即内存里的防作弊窗口。它们刻意不落库：重启不该能洗白一个已暂停的
	// 会话，而超过 30 分钟的窗口本来就没有意义。
	guardMu sync.Mutex
	guards  map[string]*qv2SessionGuard
}

// NewQuizV2Service builds the engine. The user database is opened (and created) eagerly so a
// misconfigured path is reported at startup rather than on the first answer; the bank is opened
// lazily so a deployment can start the service first and copy the bank file in afterwards.
//
// NewQuizV2Service 构建引擎。用户库在构造时就打开（并创建），使配置错误的路径在启动时而非
// 第一次作答时暴露；题库懒加载，使部署可以先启服务、后传题库文件。
func NewQuizV2Service(cfg *config.BlogConfig, signSecret string, logger *zap.Logger) *QuizV2Service {
	if cfg == nil {
		cfg = &config.BlogConfig{}
	}
	if logger == nil {
		logger = zap.NewNop()
	}
	s := &QuizV2Service{cfg: cfg, signSecret: signSecret, logger: logger,
		guards: make(map[string]*qv2SessionGuard, 16)}
	db, err := s.openUserDB()
	if err != nil {
		s.userErr = err
		logger.Warn("quiz v2: user database unavailable",
			zap.String("path", cfg.QuizUserDBFile()), zap.Error(err))
		return s
	}
	s.userDB = db
	return s
}

// Close releases both database handles. It is safe to call twice: App.Close and Shutdown both
// reach it, and the second call must not panic on an already-closed handle.
//
// Close 释放两个数据库句柄。可以重复调用：App.Close 与 Shutdown 都会走到这里，
// 第二次调用不能因为句柄已关闭而 panic。
func (s *QuizV2Service) Close() error {
	var firstErr error
	s.bankMu.Lock()
	if s.bankDB != nil {
		if err := s.bankDB.Close(); err != nil {
			firstErr = err
		}
		s.bankDB = nil
		s.qidBank = nil
		s.nodeCache = nil
		s.bankPath = ""
		s.bankModTime = time.Time{}
		s.bankSize = 0
		s.bankCheckedAt = time.Time{}
	}
	for _, retired := range s.bankRetired {
		if err := retired.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	s.bankRetired = nil
	s.bankMu.Unlock()

	s.userMu.Lock()
	if s.userDB != nil {
		if err := s.userDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		s.userDB = nil
	}
	s.userMu.Unlock()
	return firstErr
}

// ── User database ──────────────────────────────────────────────────────────────────────────

// qv2UserSchema is the complete user-database schema. Every statement is idempotent, so
// opening an existing file is a no-op and adding a table later needs no migration step.
//
// qv2UserSchema 是完整的用户库表结构。每条语句都幂等，因此打开既有文件是空操作，
// 以后新增表也不需要迁移步骤。
var qv2UserSchema = []string{
	`CREATE TABLE IF NOT EXISTS quiz_user_state (
		profile_id          TEXT    NOT NULL,
		qid                 TEXT    NOT NULL,
		status              INTEGER NOT NULL DEFAULT 0,
		last_choice         TEXT    NOT NULL DEFAULT '',
		last_correct        INTEGER NOT NULL DEFAULT 0,
		attempt_count       INTEGER NOT NULL DEFAULT 0,
		wrong_count         INTEGER NOT NULL DEFAULT 0,
		streak_correct      INTEGER NOT NULL DEFAULT 0,
		dont_know_count     INTEGER NOT NULL DEFAULT 0,
		partial_count       INTEGER NOT NULL DEFAULT 0,
		guessed_count       INTEGER NOT NULL DEFAULT 0,
		direct_master_count INTEGER NOT NULL DEFAULT 0,
		is_wrong_book       INTEGER NOT NULL DEFAULT 0,
		is_favorite         INTEGER NOT NULL DEFAULT 0,
		note_text           TEXT    NOT NULL DEFAULT '',
		updated_at          INTEGER NOT NULL DEFAULT 0,
		best_streak         INTEGER NOT NULL DEFAULT 0,
		last_streak_day     TEXT    NOT NULL DEFAULT '',
		graduated_reason    TEXT    NOT NULL DEFAULT '',
		clean_streak        INTEGER NOT NULL DEFAULT 0,
		last_clean_at       INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (profile_id, qid)
	)`,
	`CREATE TABLE IF NOT EXISTS quiz_profile_daily_stats (
		profile_id    TEXT    NOT NULL,
		day_ymd       TEXT    NOT NULL,
		attempts      INTEGER NOT NULL DEFAULT 0,
		correct_count INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (profile_id, day_ymd)
	)`,
	`CREATE TABLE IF NOT EXISTS quiz_srs_cards (
		profile_id     TEXT    NOT NULL,
		qid            TEXT    NOT NULL,
		state          INTEGER NOT NULL DEFAULT 0,
		stability      REAL    NOT NULL DEFAULT 0,
		difficulty     REAL    NOT NULL DEFAULT 0,
		reps           INTEGER NOT NULL DEFAULT 0,
		lapses         INTEGER NOT NULL DEFAULT 0,
		due_at         INTEGER NOT NULL DEFAULT 0,
		last_review_at INTEGER NOT NULL DEFAULT 0,
		grade          INTEGER NOT NULL DEFAULT 0,
		day_reps       INTEGER NOT NULL DEFAULT 0,
		day_recovered  INTEGER NOT NULL DEFAULT 0,
		day_ymd        TEXT    NOT NULL DEFAULT '',
		day_failed     INTEGER NOT NULL DEFAULT 0,
		last_interval  INTEGER NOT NULL DEFAULT 0,
		overdue_days   INTEGER NOT NULL DEFAULT 0,
		fuzz_pct       REAL    NOT NULL DEFAULT 0,
		last_r         REAL    NOT NULL DEFAULT 0,
		last_h         REAL    NOT NULL DEFAULT 0,
		algo_ver       INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (profile_id, qid)
	)`,
	`CREATE TABLE IF NOT EXISTS quiz_plans (
		plan_id         TEXT    PRIMARY KEY,
		profile_id      TEXT    NOT NULL,
		name            TEXT    NOT NULL DEFAULT '',
		scope_json      TEXT    NOT NULL DEFAULT '{}',
		q_modes_json    TEXT    NOT NULL DEFAULT '[]',
		type_strs_json  TEXT    NOT NULL DEFAULT '[]',
		daily_new       INTEGER NOT NULL DEFAULT 0,
		daily_review    INTEGER NOT NULL DEFAULT 0,
		skip_tomorrow   INTEGER NOT NULL DEFAULT 1,
		is_active       INTEGER NOT NULL DEFAULT 0,
		created_at      INTEGER NOT NULL DEFAULT 0,
		updated_at      INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE TABLE IF NOT EXISTS quiz_plan_ai_advice (
		profile_id  TEXT    NOT NULL,
		plan_id     TEXT    NOT NULL,
		day_ymd     TEXT    NOT NULL,
		advice_text TEXT    NOT NULL DEFAULT '',
		model       TEXT    NOT NULL DEFAULT '',
		updated_at  INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (profile_id, plan_id, day_ymd)
	)`,
	`CREATE TABLE IF NOT EXISTS quiz_plan_daily_logs (
		profile_id   TEXT    NOT NULL,
		plan_id      TEXT    NOT NULL,
		day_ymd      TEXT    NOT NULL,
		new_done     INTEGER NOT NULL DEFAULT 0,
		review_done  INTEGER NOT NULL DEFAULT 0,
		correct_done INTEGER NOT NULL DEFAULT 0,
		wrong_done   INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (profile_id, plan_id, day_ymd)
	)`,
	`CREATE TABLE IF NOT EXISTS quiz_checkpoints (
		profile_id TEXT    NOT NULL,
		scope_key  TEXT    NOT NULL,
		last_qid   TEXT    NOT NULL DEFAULT '',
		last_index INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (profile_id, scope_key)
	)`,
	`CREATE TABLE IF NOT EXISTS quiz_exam_sessions (
		session_id     TEXT    PRIMARY KEY,
		profile_id     TEXT    NOT NULL,
		title          TEXT    NOT NULL DEFAULT '',
		mode           TEXT    NOT NULL DEFAULT '',
		total_count    INTEGER NOT NULL DEFAULT 0,
		correct_count  INTEGER NOT NULL DEFAULT 0,
		answered_count INTEGER NOT NULL DEFAULT 0,
		duration_sec   INTEGER NOT NULL DEFAULT 0,
		payload_json   TEXT    NOT NULL DEFAULT '',
		created_at     INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE TABLE IF NOT EXISTS quiz_user_prefs (
		profile_id TEXT PRIMARY KEY,
		prefs_json TEXT    NOT NULL DEFAULT '{}',
		updated_at INTEGER NOT NULL DEFAULT 0
	)`,
	// quiz_question_ai_explain is shared by every profile: an explanation of a question is a
	// property of the question, not of the reader who paid for it.
	//
	// quiz_question_ai_explain 由全部档案共享：一道题的讲解属于题目本身，而不是属于付费生成它的读者。
	`CREATE TABLE IF NOT EXISTS quiz_question_ai_explain (
		qid        TEXT PRIMARY KEY,
		content    TEXT    NOT NULL,
		verified   INTEGER NOT NULL DEFAULT 0,
		model      TEXT    NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL DEFAULT 0,
		created_by TEXT    NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS idx_quiz_user_state_wrong ON quiz_user_state (profile_id, is_wrong_book, updated_at)`,
	`CREATE INDEX IF NOT EXISTS idx_quiz_user_state_fav ON quiz_user_state (profile_id, is_favorite, updated_at)`,
	`CREATE INDEX IF NOT EXISTS idx_quiz_user_state_status ON quiz_user_state (profile_id, status)`,
	// The leaderboard aggregates the whole profile by updated_at; without this index every
	// request would scan the table once per profile.
	//
	// 排行榜按 updated_at 聚合整个档案；没有这个索引，每次请求都要按档案扫一遍全表。
	`CREATE INDEX IF NOT EXISTS idx_quiz_user_state_profile_updated ON quiz_user_state (profile_id, updated_at)`,
	`CREATE INDEX IF NOT EXISTS idx_quiz_srs_due ON quiz_srs_cards (profile_id, due_at)`,
	// quiz_review_log is the audit trail behind every scheduled review. It is append-only and
	// carries a full before/after snapshot of the card plus the *Before copies of the state
	// counters, which is what lets AdjustSRS replay a review instead of re-counting it.
	//
	// quiz_review_log 是每次调度复习背后的审计轨迹。它只追加，并携带卡片的完整前后快照，
	// 外加状态计数的 *Before 副本——正是它使 AdjustSRS 能重放一次复习，而不是重新计数。
	`CREATE TABLE IF NOT EXISTS quiz_review_log (
		id                   TEXT    PRIMARY KEY,
		profile_id           TEXT    NOT NULL,
		qid                  TEXT    NOT NULL,
		at                   INTEGER NOT NULL DEFAULT 0,
		source               TEXT    NOT NULL DEFAULT '',
		grade                INTEGER NOT NULL DEFAULT 0,
		is_flashback         INTEGER NOT NULL DEFAULT 0,
		state_before         INTEGER NOT NULL DEFAULT 0,
		stability_before     REAL    NOT NULL DEFAULT 0,
		difficulty_before    REAL    NOT NULL DEFAULT 0,
		interval_before      INTEGER NOT NULL DEFAULT 0,
		reps_before          INTEGER NOT NULL DEFAULT 0,
		last_review_before   INTEGER NOT NULL DEFAULT 0,
		clean_streak_before  INTEGER NOT NULL DEFAULT 0,
		last_clean_at_before INTEGER NOT NULL DEFAULT 0,
		overdue_days         INTEGER NOT NULL DEFAULT 0,
		elapsed_days         INTEGER NOT NULL DEFAULT 0,
		effective_days       INTEGER NOT NULL DEFAULT 0,
		retention            REAL    NOT NULL DEFAULT 0,
		h                    REAL    NOT NULL DEFAULT 0,
		state_after          INTEGER NOT NULL DEFAULT 0,
		stability_after      REAL    NOT NULL DEFAULT 0,
		difficulty_after     REAL    NOT NULL DEFAULT 0,
		interval_after       INTEGER NOT NULL DEFAULT 0,
		fuzz_pct             REAL    NOT NULL DEFAULT 0,
		elapsed_ms           INTEGER NOT NULL DEFAULT 0,
		flags                INTEGER NOT NULL DEFAULT 0,
		algo_ver             INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX IF NOT EXISTS idx_quiz_review_log_card ON quiz_review_log (profile_id, qid, at DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_quiz_review_log_recent ON quiz_review_log (profile_id, at DESC)`,
	// quiz_algo_params is where a per-profile weight set would live if the site ever fits its
	// own parameters. It is created now so that day needs no migration, and left empty because
	// the shipped behaviour is the published default vector.
	//
	// quiz_algo_params 是站点将来若自拟合参数时按档案保存权重的地方。现在就建表，使那一天无需
	// 迁移；保持为空，因为当前行为就是公开的默认权重向量。
	`CREATE TABLE IF NOT EXISTS quiz_algo_params (
		profile_id  TEXT    NOT NULL,
		algo_ver    INTEGER NOT NULL DEFAULT 0,
		params_json TEXT    NOT NULL DEFAULT '{}',
		updated_at  INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (profile_id, algo_ver)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_quiz_plans_active ON quiz_plans (profile_id, is_active)`,
	`CREATE INDEX IF NOT EXISTS idx_quiz_plan_logs_day ON quiz_plan_daily_logs (profile_id, day_ymd)`,
	`CREATE INDEX IF NOT EXISTS idx_quiz_exam_created ON quiz_exam_sessions (profile_id, created_at)`,
}

// qv2DSN builds a file: URI with pragmas. The path is made absolute because the service may be
// started from any working directory, and a relative SQLite path would then point somewhere
// different than the operator expects.
//
// qv2DSN 构造带 pragma 的 file: URI。路径被转成绝对路径，因为服务可能从任意工作目录启动，
// 相对路径的 SQLite 文件会指向与运维预期不同的位置。
func qv2DSN(path string, pragmas ...string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	slash := "/" + strings.TrimPrefix(filepath.ToSlash(abs), "/")
	var b strings.Builder
	b.WriteString("file://")
	b.WriteString(slash)
	sep := "?"
	for _, p := range pragmas {
		b.WriteString(sep)
		sep = "&"
		b.WriteString("_pragma=")
		b.WriteString(url.QueryEscape(p))
	}
	return b.String()
}

// openUserDB creates the parent directory, opens the file and installs the schema. WAL plus a
// single connection is the combination that keeps SQLite from returning SQLITE_BUSY under a
// burst of answers: one writer, no lock contention, and readers never block a write.
//
// openUserDB 创建父目录、打开文件并安装表结构。WAL 加单连接是让 SQLite 在一串作答请求下
// 不返回 SQLITE_BUSY 的组合：只有一个写者、没有锁竞争，读也不会阻塞写。
func (s *QuizV2Service) openUserDB() (*sql.DB, error) {
	path := s.cfg.QuizUserDBFile()
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("quiz v2: create user db directory: %w", err)
		}
	}
	db, err := sql.Open(gosqlite.DriverName, qv2DSN(path,
		"journal_mode(WAL)", "busy_timeout(5000)", "synchronous(NORMAL)", "foreign_keys(1)"))
	if err != nil {
		return nil, fmt.Errorf("quiz v2: open user db: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("quiz v2: ping user db: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, stmt := range qv2UserSchema {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("quiz v2: install user schema: %w", err)
		}
	}
	if err := qv2MigrateUserDB(ctx, db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("quiz v2: migrate user schema: %w", err)
	}
	if err := qv2EnsureUserSchema(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("quiz v2: ensure user schema: %w", err)
	}
	return db, nil
}

// qv2EnsureColumn adds one column to an existing table when it is missing. It is the only
// migration primitive the user database needs: PRAGMA table_info is an O(1) catalogue read,
// ALTER TABLE ... ADD COLUMN with a NOT NULL DEFAULT is an O(1) metadata change in SQLite, and
// running the pair again is a no-op. That combination is what makes an upgrade lossless on a
// database that already holds a reader's whole history.
//
// qv2EnsureColumn 在列缺失时给既有表加一列。它是用户库唯一需要的迁移原语：PRAGMA table_info
// 是 O(1) 的目录读取，带 NOT NULL DEFAULT 的 ALTER TABLE ... ADD COLUMN 在 SQLite 里是 O(1) 的
// 元数据变更，而把这对操作再跑一遍是空操作。正是这个组合使一个已经装着读者全部历史的数据库
// 能够零丢失升级。
func qv2EnsureColumn(ctx context.Context, db *sql.DB, table, col, ddl string) error {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		if strings.EqualFold(name, col) {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if found {
		return nil
	}
	_, err = db.ExecContext(ctx, `ALTER TABLE `+table+` ADD COLUMN `+col+` `+ddl)
	return err
}

// qv2EnsureUserSchema brings a user database of any age up to the current shape without losing
// a single row: it adds the FSRS-5 bookkeeping columns to quiz_srs_cards, the streak columns to
// quiz_user_state, creates quiz_review_log and quiz_algo_params, and backfills the one value
// that can be derived from data that already exists (last_interval).
//
// algo_ver is deliberately *not* backfilled: 0 means "written before FSRS-5 existed", which is
// exactly what the operator needs to know when deciding whether to trust an old due date.
//
// qv2EnsureUserSchema 把任何年代的用户库升到当前形状而不丢一行：给 quiz_srs_cards 补 FSRS-5
// 记账列、给 quiz_user_state 补连击列、建 quiz_review_log 与 quiz_algo_params，并回填唯一
// 一个能从既有数据推导出来的值（last_interval）。
//
// algo_ver 刻意不回填：0 表示「在 FSRS-5 存在之前写入」，而这正是运维判断一个旧到期日是否
// 可信时需要知道的事。
func qv2EnsureUserSchema(db *sql.DB) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	for _, col := range []struct{ name, ddl string }{
		{"grade", "INTEGER NOT NULL DEFAULT 0"},
		{"day_reps", "INTEGER NOT NULL DEFAULT 0"},
		{"day_recovered", "INTEGER NOT NULL DEFAULT 0"},
		{"day_ymd", "TEXT NOT NULL DEFAULT ''"},
		{"day_failed", "INTEGER NOT NULL DEFAULT 0"},
		{"last_interval", "INTEGER NOT NULL DEFAULT 0"},
		{"overdue_days", "INTEGER NOT NULL DEFAULT 0"},
		{"fuzz_pct", "REAL NOT NULL DEFAULT 0"},
		{"last_r", "REAL NOT NULL DEFAULT 0"},
		{"last_h", "REAL NOT NULL DEFAULT 0"},
		{"algo_ver", "INTEGER NOT NULL DEFAULT 0"},
	} {
		if err := qv2EnsureColumn(ctx, db, "quiz_srs_cards", col.name, col.ddl); err != nil {
			return err
		}
	}

	for _, col := range []struct{ name, ddl string }{
		{"dont_know_count", "INTEGER NOT NULL DEFAULT 0"},
		{"partial_count", "INTEGER NOT NULL DEFAULT 0"},
		{"guessed_count", "INTEGER NOT NULL DEFAULT 0"},
		{"direct_master_count", "INTEGER NOT NULL DEFAULT 0"},
		{"best_streak", "INTEGER NOT NULL DEFAULT 0"},
		{"last_streak_day", "TEXT NOT NULL DEFAULT ''"},
		{"graduated_reason", "TEXT NOT NULL DEFAULT ''"},
		{"clean_streak", "INTEGER NOT NULL DEFAULT 0"},
		{"last_clean_at", "INTEGER NOT NULL DEFAULT 0"},
	} {
		if err := qv2EnsureColumn(ctx, db, "quiz_user_state", col.name, col.ddl); err != nil {
			return err
		}
	}

	// The two new tables and their indexes are created from the same statements a fresh
	// database uses, so there is exactly one definition of each.
	//
	// 两张新表及其索引用与新库完全相同的语句创建，因此每张表只有一个定义。
	for _, stmt := range qv2UserSchema {
		if !strings.Contains(stmt, "quiz_review_log") && !strings.Contains(stmt, "quiz_algo_params") &&
			!strings.Contains(stmt, "quiz_profile_daily_stats") {
			continue
		}
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}

	// Backfill only what the existing columns can prove: a card reviewed at least a day before
	// it fell due was given that many days. Cards whose due_at is at or before last_review_at
	// are left at 0 rather than guessed at.
	//
	// 只回填既有列能证明的东西：一张在到期前至少一天被复习过的卡片，当时得到的间隔就是那么多天。
	// due_at 不晚于 last_review_at 的卡片保持 0，而不是去猜。
	_, err := db.ExecContext(ctx,
		`UPDATE quiz_srs_cards
		    SET last_interval = MIN(3650, CAST((due_at - last_review_at) / 86400 AS INTEGER))
		  WHERE last_interval = 0 AND last_review_at > 0 AND due_at > last_review_at`)
	return err
}

// qv2MigrateUserDB applies idempotent column additions to existing quiz-user.sqlite3 databases
// created by earlier builds so upgrades stay zero-downtime and lossless.
//
// qv2MigrateUserDB 对早期版本创建的用户库执行幂等加列迁移，保证线上已有库零错误平滑升级。
func qv2MigrateUserDB(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(quiz_plans)`)
	if err != nil {
		return err
	}
	hasSkipTomorrow := false
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		if strings.EqualFold(name, "skip_tomorrow") {
			hasSkipTomorrow = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if !hasSkipTomorrow {
		if _, err := db.ExecContext(ctx,
			`ALTER TABLE quiz_plans ADD COLUMN skip_tomorrow INTEGER NOT NULL DEFAULT 1`); err != nil {
			return err
		}
	}
	return nil
}

// user returns the user database handle.
//
// user 返回用户库句柄。
func (s *QuizV2Service) user() (*sql.DB, error) {
	s.userMu.Lock()
	defer s.userMu.Unlock()
	if s.userDB != nil {
		return s.userDB, nil
	}
	if s.userErr != nil {
		return nil, s.userErr
	}
	return nil, errors.New("quiz v2: user database is not initialized")
}

// ── Question bank ──────────────────────────────────────────────────────────────────────────

// bank returns the read-only bank handle, opening it on first use and swapping it for a new file
// when a deployment replaces the bank in place. A missing file is not an error condition the
// caller must handle differently from a closed bank: both mean Available() == false, and both are
// retried on the next call so dropping the file in place starts working without a restart.
//
// bank 返回只读题库句柄，首次使用时打开，并在部署原地替换题库文件后换成新文件。文件缺失与
// 题库关闭对调用者是同一种情况：都意味着 Available() == false，且都会在下一次调用时重试，
// 因此把文件放进去无需重启即可生效。
func (s *QuizV2Service) bank() (*sql.DB, error) {
	s.bankMu.Lock()
	defer s.bankMu.Unlock()
	return s.bankLocked()
}

// bankAndIndex returns the bank handle together with the directory index built from it, both
// under the same lock, so a caller can never pair a fresh index with a stale connection.
//
// bankAndIndex 返回题库句柄与由它构建的目录索引，两者在同一把锁下取得，调用者因此绝不会
// 把新索引和旧连接配在一起。
func (s *QuizV2Service) bankAndIndex() (*sql.DB, *qv2NodeIndex, error) {
	s.bankMu.Lock()
	defer s.bankMu.Unlock()
	db, err := s.bankLocked()
	if err != nil {
		return nil, nil, err
	}
	return db, s.nodeCache, nil
}

// bankLocked returns the open bank, opening it or reloading it as needed. Callers must hold
// bankMu.
//
// The reload is what makes a deployment a file copy rather than a restart: every
// qv2BankCheckInterval the file is stat'ed, and a new mtime/size (an atomic rename has landed)
// triggers a fresh read-only connection. The new file is validated before it is trusted, and a
// half-written or corrupt replacement leaves the old handle serving — a bad copy must degrade to
// "still the previous bank", never to an outage. The old handle is closed qv2BankCloseDelay
// later so queries already running on it finish instead of failing.
//
// bankLocked 返回已打开的题库，需要时打开或热重载。调用者必须持有 bankMu。
//
// 热重载正是让一次部署变成「拷贝文件」而不是「重启」的东西：每隔 qv2BankCheckInterval 对文件做
// 一次 stat，mtime/大小变化（原子重命名已就位）就新建一个只读连接。新文件在启用前先验证，
// 半写完或损坏的替换文件会让旧句柄继续服务——一次坏的拷贝必须退化成「还是上一个题库」，
// 绝不能变成一次故障。旧句柄在 qv2BankCloseDelay 之后才关闭，使已经在它上面运行的查询跑完
// 而不是失败。
func (s *QuizV2Service) bankLocked() (*sql.DB, error) {
	path := s.cfg.QuizBankFile()
	if s.bankDB != nil {
		if time.Since(s.bankCheckedAt) < qv2BankCheckInterval {
			return s.bankDB, nil
		}
		if s.bankFileUnchangedLocked(path) {
			s.bankCheckedAt = time.Now()
			return s.bankDB, nil
		}
	}
	st, err := os.Stat(path)
	if err != nil {
		if s.bankDB != nil {
			// The file vanished or became unreadable after a successful open. Keep serving the
			// handle we already have rather than turning a transient filesystem hiccup into an
			// empty quiz page.
			//
			// 文件在成功打开后消失或变得不可读。继续用已经拿到的句柄服务，
			// 而不是把一次瞬时的文件系统抖动变成一张空白刷题页。
			s.logger.Warn("quiz v2: bank file stat failed, keeping the open bank",
				zap.String("path", path), zap.Error(err))
			s.bankCheckedAt = time.Now()
			return s.bankDB, nil
		}
		return nil, fmt.Errorf("quiz v2: bank file unavailable: %w", err)
	}
	if st.IsDir() {
		if s.bankDB != nil {
			s.bankCheckedAt = time.Now()
			return s.bankDB, nil
		}
		return nil, fmt.Errorf("quiz v2: bank path is a directory: %s", path)
	}

	db, idx, err := qv2OpenBankFile(path)
	if err != nil {
		if s.bankDB != nil {
			// A replacement that is still being written, or a copy that was truncated: report it
			// and keep the previous bank. The next check retries once the copy completes.
			//
			// 仍在写入的替换文件，或被截断的拷贝：记一条日志并保留上一个题库。
			// 下一次检查会在拷贝完成后重试。
			s.logger.Warn("quiz v2: bank reload failed, keeping the open bank",
				zap.String("path", path), zap.Error(err))
			s.bankCheckedAt = time.Now()
			return s.bankDB, nil
		}
		return nil, err
	}

	oldDB := s.bankDB
	s.bankDB = db
	s.nodeCache = idx
	s.qidBank = nil
	s.bankPath = path
	s.bankModTime = st.ModTime()
	s.bankSize = st.Size()
	s.bankCheckedAt = time.Now()
	if oldDB != nil {
		s.bankRetired = append(s.bankRetired, oldDB)
		time.AfterFunc(qv2BankCloseDelay, func() {
			s.bankMu.Lock()
			s.retireBankLocked(oldDB)
			s.bankMu.Unlock()
		})
	}
	return db, nil
}

// retireBankLocked closes one replaced handle and forgets it. Closing twice is harmless: the
// shutdown path may have closed it already, and a SQLite handle reports that as an error the
// caller has no reason to act on.
//
// retireBankLocked 关闭一个被替换的句柄并忘掉它。重复关闭是无害的：关停路径可能已经关过它，
// 而 SQLite 句柄只会把它报成一个调用者无需处理的错误。
func (s *QuizV2Service) retireBankLocked(db *sql.DB) {
	for i, retired := range s.bankRetired {
		if retired == db {
			s.bankRetired = append(s.bankRetired[:i], s.bankRetired[i+1:]...)
			break
		}
	}
	_ = db.Close()
}

// bankFileUnchangedLocked reports whether the file on disk is still the one the open handle came
// from. A different path, mtime or size means a replacement landed and the handle must be
// rebuilt; an unchanged file only refreshes bankCheckedAt.
//
// bankFileUnchangedLocked 报告磁盘上的文件是否仍是已打开句柄所来自的那一个。路径、mtime 或大小
// 不同意味着替换已经就位、句柄必须重建；文件未变则只刷新 bankCheckedAt。
func (s *QuizV2Service) bankFileUnchangedLocked(path string) bool {
	if path != s.bankPath {
		return false
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return false
	}
	return st.ModTime().Equal(s.bankModTime) && st.Size() == s.bankSize
}

// qv2OpenBankFile opens a bank file read-only and validates it, returning the handle together
// with the directory index built from it.
//
// qv2OpenBankFile 以只读方式打开题库文件并验证它，返回句柄以及由它构建的目录索引。
func qv2OpenBankFile(path string) (*sql.DB, *qv2NodeIndex, error) {
	db, err := sql.Open(gosqlite.DriverName, qv2DSN(path, "query_only(1)", "busy_timeout(5000)"))
	if err != nil {
		return nil, nil, fmt.Errorf("quiz v2: open bank: %w", err)
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, nil, fmt.Errorf("quiz v2: ping bank: %w", err)
	}
	if err := qv2ValidateBank(db); err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	return db, qv2BuildNodeIndex(db), nil
}

// qv2ValidateBank proves a freshly opened file really is a question bank. A truncated copy, a
// zero-length file or an unrelated SQLite database all fail here, which is what lets a reload
// reject them without touching the handle that is still serving.
//
// Only quiz_questions is required: it is the table every read path needs, and it is what a
// half-written copy loses first. quiz_banks is optional on purpose — a bank built without the
// summary table still serves questions, and qv2BankSummaries derives the picker from the
// questions themselves — so requiring it here would reject a bank the engine can use.
//
// qv2ValidateBank 证明刚打开的文件确实是一个题库。被截断的拷贝、零字节文件或一个无关的 SQLite
// 数据库都会在这里失败，热重载因此能在不碰仍在服务的句柄的前提下拒绝它们。
//
// 只要求 quiz_questions：它是每条读取路径都需要的表，也是半写完的拷贝最先丢掉的东西。
// quiz_banks 刻意是可选的——没有摘要表的题库仍能提供题目，qv2BankSummaries 会从题目本身推导出
// 选择器列表——在这里强制要求它反而会拒绝一个引擎本来能用的题库。
func qv2ValidateBank(db *sql.DB) error {
	var questions int
	if err := db.QueryRow(`SELECT COUNT(*) FROM quiz_questions`).Scan(&questions); err != nil {
		return fmt.Errorf("quiz v2: bank is not a readable question bank: %w", err)
	}
	return nil
}

// ── Directory tree index ─────────────────────────────────────────────────────────────────

// qv2NodeInfo is one node of the bank's directory tree, held in memory for the lifetime of the
// bank connection.
//
// Chapters is the whole point of the index: it is every chapter_id value stored in
// quiz_questions for the leaves under this node. A leaf owns its own value, a subject owns the
// union of its chapters, and a level-1 year group owns every chapter of every paper under it —
// which is what makes "整科开刷" and "整卷模考" exact instead of a prefix guess.
//
// qv2NodeInfo 是题库目录树的一个节点，在题库连接的生命周期内常驻内存。
//
// Chapters 正是这个索引存在的理由：它是该节点之下每个叶子在 quiz_questions 里对应的全部
// chapter_id 值。叶子拥有自己的值，学科拥有其全部章节的并集，而 Level-1 的年份组拥有其下
// 每一份卷子的每一章——「整科开刷」与「整卷模考」因此是精确的，而不是一次前缀猜测。
type qv2NodeInfo struct {
	NodeID     string
	BankKey    string
	ParentID   string
	Level      int
	IdentityID string
	Children   []string
	Chapters   []string
}

// ownChapterKey is the chapter_id this node itself owns, when its id follows the bank's
// "bank:c:<chapter_id>" naming. Subject-style ids ("bank:s:...", "bank:g:...") own nothing.
//
// ownChapterKey 是该节点自身拥有的 chapter_id，前提是它的 id 遵循题库的
// 「库:c:<chapter_id>」命名。学科式 id（「库:s:…」「库:g:…」）不拥有任何章节。
func (n *qv2NodeInfo) ownChapterKey() string {
	if strings.HasPrefix(n.NodeID, n.BankKey+":c:") {
		return qv2ScopeID(n.NodeID)
	}
	return ""
}

// qv2NodeIndex is the bank's directory tree in memory. It is built once per bank connection
// (including every hot reload) and never mutated afterwards, so readers need no lock of their
// own: bankMu already hands it out together with the connection it was built from.
//
// qv2NodeIndex 是内存中的题库目录树。它每个题库连接（含每次热重载）构建一次，之后不再改动，
// 因此读取方不需要自己的锁：bankMu 已经把它和它所来自的连接一起交出。
type qv2NodeIndex struct {
	nodes   map[string]*qv2NodeInfo
	byIdent map[string][]string // identity_id -> node ids, for the tree rollup fallback
}

// qv2BuildNodeIndex reads the directory tree and precomputes every node's chapter set. A bank
// without a quiz_nodes table yields an empty index: every scope then falls back to the legacy
// value/name match, which is exactly how the engine behaved before the index existed.
//
// qv2BuildNodeIndex 读取目录树并预先算好每个节点的章节集合。没有 quiz_nodes 表的题库得到空索引：
// 所有范围都退回旧的值/名称匹配，也就是索引出现之前引擎的行为。
func qv2BuildNodeIndex(db *sql.DB) *qv2NodeIndex {
	idx := &qv2NodeIndex{
		nodes:   make(map[string]*qv2NodeInfo, 256),
		byIdent: make(map[string][]string, 256),
	}
	rows, err := db.Query(`SELECT node_id, COALESCE(bank_key, ''), COALESCE(parent_id, ''),
	                              COALESCE(level, 0), COALESCE(identity_id, '')
	                         FROM quiz_nodes`)
	if err != nil {
		return idx
	}
	defer rows.Close()
	order := make([]string, 0, 256)
	for rows.Next() {
		n := &qv2NodeInfo{}
		if err := rows.Scan(&n.NodeID, &n.BankKey, &n.ParentID, &n.Level, &n.IdentityID); err != nil {
			return idx
		}
		if _, dup := idx.nodes[n.NodeID]; dup {
			continue
		}
		idx.nodes[n.NodeID] = n
		order = append(order, n.NodeID)
	}
	if err := rows.Err(); err != nil {
		return idx
	}

	for _, id := range order {
		n := idx.nodes[id]
		if n.ParentID == "" {
			continue
		}
		if parent, ok := idx.nodes[n.ParentID]; ok {
			parent.Children = append(parent.Children, id)
		}
	}

	// Bottom-up chapter sets. The state map makes a corrupt tree (a parent cycle) terminate
	// instead of recursing until the stack dies.
	//
	// 自底向上求章节集合。state 让一棵损坏的树（父节点成环）终止，而不是递归到栈溢出。
	const (
		qv2NodeVisiting = 1
		qv2NodeDone     = 2
	)
	state := make(map[string]uint8, len(order))
	var collect func(id string) []string
	collect = func(id string) []string {
		n := idx.nodes[id]
		if n == nil {
			return nil
		}
		switch state[id] {
		case qv2NodeDone:
			return n.Chapters
		case qv2NodeVisiting:
			return nil
		}
		state[id] = qv2NodeVisiting
		var out []string
		if own := n.ownChapterKey(); own != "" {
			out = append(out, own)
		}
		for _, child := range n.Children {
			out = append(out, collect(child)...)
		}
		if len(n.Children) == 0 && len(out) == 0 {
			// A leaf that does not follow the "bank:c:value" naming is matched through its
			// identity, which is what the older banks store in chapter_id.
			//
			// 不遵循「库:c:值」命名的叶子通过 identity 匹配，老题库正是把它存进 chapter_id。
			if ident := strings.TrimSpace(n.IdentityID); ident != "" {
				out = append(out, ident)
			}
		}
		n.Chapters = qv2TrimList(out)
		state[id] = qv2NodeDone
		return n.Chapters
	}
	for _, id := range order {
		collect(id)
	}

	for _, id := range order {
		n := idx.nodes[id]
		if ident := strings.TrimSpace(n.IdentityID); ident != "" {
			idx.byIdent[ident] = append(idx.byIdent[ident], id)
		}
	}
	return idx
}

// node looks one node up. A nil index answers nil, so callers never need a nil check of their own.
//
// node 查找一个节点。空索引返回 nil，调用者因此不必自己判空。
func (x *qv2NodeIndex) node(id string) *qv2NodeInfo {
	if x == nil {
		return nil
	}
	return x.nodes[strings.TrimSpace(id)]
}

// scopeClause renders the precise filter for a set of tree node ids: one
// "(bank_key = ? AND chapter_id IN (...))" term per bank, ORed together. Ids that are not nodes
// of this bank are ignored here and handled by the legacy fallback in qv2ApplyScope.
//
// A node with no chapters still contributes an empty set rather than being dropped: a branch
// that holds no questions must count zero, not everything.
//
// scopeClause 为一组目录节点 id 渲染精确筛选：每个库一个
// 「(bank_key = ? AND chapter_id IN (...))」项，彼此 OR。不是本库节点的 id 在这里被忽略，
// 由 qv2ApplyScope 的旧兜底分支处理。
//
// 没有章节的节点仍然贡献一个空集合而不是被丢掉：一个不含题目的分支必须计为 0，而不是全部。
func (x *qv2NodeIndex) scopeClause(ids []string) (string, []any) {
	if x == nil || len(ids) == 0 {
		return "", nil
	}
	banks := make([]string, 0, 2)
	byBank := make(map[string][]string, 2)
	for _, id := range ids {
		n := x.node(id)
		if n == nil {
			continue
		}
		if _, seen := byBank[n.BankKey]; !seen {
			banks = append(banks, n.BankKey)
		}
		byBank[n.BankKey] = append(byBank[n.BankKey], n.Chapters...)
	}
	if len(banks) == 0 {
		return "", nil
	}
	parts := make([]string, 0, len(banks))
	args := make([]any, 0, len(banks)*2)
	for _, bank := range banks {
		chapters := qv2TrimList(byBank[bank])
		// The IN list is chunked because a level-1 node of a large bank can own thousands of
		// chapters, and SQLite has a hard limit on bound parameters.
		//
		// IN 列表分块，因为大库的 Level-1 节点可能拥有数千个章节，而 SQLite 对绑定参数有硬上限。
		terms := make([]string, 0, 1)
		var chapterArgs []any
		for _, chunk := range qv2Chunks(chapters, qv2ChunkSize) {
			terms = append(terms, "chapter_id IN "+qv2In(len(chunk)))
			chapterArgs = append(chapterArgs, qv2AnyStrings(chunk)...)
		}
		if len(terms) == 0 {
			terms = append(terms, "chapter_id IN "+qv2In(0))
		}
		parts = append(parts, "(bank_key = ? AND ("+strings.Join(terms, " OR ")+"))")
		args = append(args, bank)
		args = append(args, chapterArgs...)
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

// unresolved returns the ids that are not nodes of this bank's tree, in their original order.
//
// unresolved 返回不是本库目录节点的 id，保持原顺序。
func (x *qv2NodeIndex) unresolved(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if x.node(id) == nil {
			out = append(out, id)
		}
	}
	return out
}

// Available reports whether a readable bank is present. It does not touch the user database:
// a reader with no bank still gets a page that says "题库未就绪" rather than an error.
//
// Available 报告是否存在可读的题库。它不碰用户库：没有题库时读者看到的仍是一句
// 「题库未就绪」的页面，而不是一个错误。
func (s *QuizV2Service) Available() bool {
	_, err := s.bank()
	return err == nil
}

// ── Passphrase gate and session cookie ────────────────────────────────────────────────────

// GateEnabled reports whether any passphrase is configured.
//
// GateEnabled 报告是否配置了任何口令。
func (s *QuizV2Service) GateEnabled() bool {
	return len(s.cfg.AllQuizPassphrases()) > 0
}

// qv2ProfileID derives a stable, non-reversible profile id from a passphrase. The plaintext
// never leaves this function: the id is a truncated SHA-256 of a domain-separated string, so
// even a leaked database cannot be turned back into the passphrase that produced it.
//
// qv2ProfileID 从口令派生稳定且不可逆的 profile id。明文不会离开这个函数：
// id 是带域分隔前缀的 SHA-256 截断值，因此即使数据库泄露也无法反推出产生它的口令。
func qv2ProfileID(passphrase string) string {
	sum := sha256.Sum256([]byte("fns-quiz-profile:" + passphrase))
	return hex.EncodeToString(sum[:])[:32]
}

// VerifyPassphrase checks a submitted passphrase against every configured one in constant time
// and returns the profile it belongs to.
//
// VerifyPassphrase 以恒定时间把提交的口令与全部已配置口令逐一比对，返回它所属的档案。
func (s *QuizV2Service) VerifyPassphrase(pass string) (string, bool) {
	pass = strings.TrimSpace(pass)
	if pass == "" {
		return "", false
	}
	submitted := []byte(pass)
	hit := ""
	matched := false
	for _, p := range s.cfg.AllQuizPassphrases() {
		// ConstantTimeCompare returns 0 for different lengths without looking at the bytes,
		// which is the best this primitive can do; the loop still walks every entry so the
		// number of comparisons does not depend on which passphrase matched.
		//
		// ConstantTimeCompare 对长度不同的输入不看字节就返回 0，这是该原语能做到的上限；
		// 循环仍然走完全部条目，使比较次数不取决于命中的是第几条口令。
		if subtle.ConstantTimeCompare([]byte(p), submitted) == 1 && !matched {
			hit = qv2ProfileID(p)
			matched = true
		}
	}
	return hit, matched
}

// qv2SigningKey returns the HMAC key: the configured share-token key when present, otherwise
// the first passphrase, otherwise the empty string. It never panics — an unsigned deployment
// still gets a deterministic (if weak) signature instead of a crash on the first login.
//
// qv2SigningKey 返回 HMAC 密钥：优先使用配置的 share-token key，其次第一条口令，最后是空串。
// 它永不 panic——未配置密钥的部署仍得到确定的（虽然弱的）签名，而不是在第一次登录时崩溃。
func (s *QuizV2Service) qv2SigningKey() string {
	if k := strings.TrimSpace(s.signSecret); k != "" {
		return k
	}
	if ps := s.cfg.AllQuizPassphrases(); len(ps) > 0 {
		return ps[0]
	}
	return ""
}

func (s *QuizV2Service) qv2Sign(payload string) string {
	mac := hmac.New(sha256.New, []byte(s.qv2SigningKey()))
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

// IssueSessionCookieValue signs profileID with its issue time. The format is
// "profileID.issuedUnix.hmacHex"; the profile id is inside the signed payload, so a client
// cannot swap it for another profile's id.
//
// IssueSessionCookieValue 把 profileID 与签发时间一起签名。格式为
// "profileID.issuedUnix.hmacHex"；profile id 在被签名的载荷里，客户端无法把它换成别人的 id。
func (s *QuizV2Service) IssueSessionCookieValue(profileID string) string {
	issued := time.Now().Unix()
	payload := profileID + "." + strconv.FormatInt(issued, 10)
	return payload + "." + s.qv2Sign(payload)
}

// VerifySessionCookieValue checks shape, age, signature and — crucially — that the profile is
// still backed by a configured passphrase. Removing a passphrase therefore revokes every
// cookie issued for it on the very next request, without a restart and without a revocation
// list.
//
// VerifySessionCookieValue 校验格式、时效、签名，以及最关键的一点：该档案仍对应一条已配置的
// 口令。因此删掉一条口令会在下一次请求时立刻吊销为它签发的所有 Cookie，无需重启、也无需
// 一张吊销名单。
func (s *QuizV2Service) VerifySessionCookieValue(val string) (string, bool) {
	val = strings.TrimSpace(val)
	if val == "" {
		return "", false
	}
	parts := strings.Split(val, ".")
	if len(parts) != 3 {
		return "", false
	}
	profileID, issuedStr, sig := parts[0], parts[1], parts[2]
	if profileID == "" || issuedStr == "" || sig == "" {
		return "", false
	}
	issued, err := strconv.ParseInt(issuedStr, 10, 64)
	if err != nil {
		return "", false
	}
	now := time.Now().Unix()
	if issued > now+300 {
		// A cookie from the future is a clock jump or a forgery; either way it is not valid
		// yet, and accepting it would make the TTL meaningless.
		//
		// 来自未来的 Cookie 是时钟跳变或伪造；两种情况下它都还不该有效，
		// 接受它会让有效期失去意义。
		return "", false
	}
	if now-issued > qv2SessionTTLSeconds {
		return "", false
	}
	payload := profileID + "." + issuedStr
	if subtle.ConstantTimeCompare([]byte(sig), []byte(s.qv2Sign(payload))) != 1 {
		return "", false
	}
	for _, p := range s.cfg.AllQuizPassphrases() {
		if subtle.ConstantTimeCompare([]byte(qv2ProfileID(p)), []byte(profileID)) == 1 {
			return profileID, true
		}
	}
	return "", false
}

// EffectiveProfileID resolves the profile a request belongs to. With no passphrase configured
// everybody shares "default"; otherwise the cookie must verify.
//
// EffectiveProfileID 解析请求所属的档案。未配置口令时所有人共用 default；否则 Cookie 必须通过校验。
func (s *QuizV2Service) EffectiveProfileID(cookieVal string) (string, bool) {
	if !s.GateEnabled() {
		return "default", true
	}
	return s.VerifySessionCookieValue(cookieVal)
}

// ── Small helpers ─────────────────────────────────────────────────────────────────────────

// qv2Where accumulates ANDed conditions with their arguments.
//
// qv2Where 累积以 AND 连接的查询条件及其参数。
type qv2Where struct {
	conds []string
	args  []any
}

func (w *qv2Where) add(cond string, args ...any) {
	if strings.TrimSpace(cond) == "" {
		return
	}
	w.conds = append(w.conds, cond)
	w.args = append(w.args, args...)
}

func (w *qv2Where) clause() string {
	if len(w.conds) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(w.conds, " AND ")
}

// qv2In renders n placeholders.
//
// qv2In 渲染 n 个占位符。
func qv2In(n int) string {
	if n <= 0 {
		return "(NULL)"
	}
	return "(" + strings.TrimSuffix(strings.Repeat("?,", n), ",") + ")"
}

func qv2AnyStrings(in []string) []any {
	out := make([]any, 0, len(in))
	for _, s := range in {
		out = append(out, s)
	}
	return out
}

func qv2AnyInts(in []int) []any {
	out := make([]any, 0, len(in))
	for _, v := range in {
		out = append(out, v)
	}
	return out
}

// qv2TrimList trims, drops empties and de-duplicates while keeping order.
//
// qv2TrimList 去空白、丢空串、保序去重。
func qv2TrimList(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// qv2ScopeID reduces a tree node id to the value the question bank stores in
// quiz_questions.subject_id / chapter_id.
//
// The tree names a node "bank:level:value" (kaoyan:c:66002, school:s:15) because a bare "2015"
// collides across 41 schools, while the question rows keep only the value (66002, 15). Every
// caller that receives a node id from the workbench must cross that boundary, or the filter
// matches nothing and the reader gets an empty page that looks like a broken bank.
//
// Names and bare ids pass through unchanged: the same columns are also matched by name, and an
// older client may still send the identity alone.
//
// qv2ScopeID 把目录节点 id 收敛成题库在 quiz_questions.subject_id / chapter_id 里存的值。
//
// 目录把节点命名为「库:层级:值」（kaoyan:c:66002、school:s:15），因为裸的「2015」会在 41 所学校之间撞车；
// 而题目行只存值（66002、15）。每个收到工作台节点 id 的调用方都必须跨过这条边界，
// 否则筛选匹配不到任何行，读者看到的是一张「题库坏了」的空页面。
//
// 名称与裸 id 原样返回：同样的列也按名称匹配，旧客户端可能仍只发 identity。
func qv2ScopeID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, ":") {
		return s
	}
	parts := strings.Split(s, ":")
	if last := strings.TrimSpace(parts[len(parts)-1]); last != "" {
		return last
	}
	return s
}

// qv2ScopeIDs normalises a scope list: trimmed, reduced to bank values, de-duplicated, order kept.
//
// qv2ScopeIDs 收敛一个范围列表：去空白、还原成题库值、保序去重。
func qv2ScopeIDs(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, s := range in {
		s = qv2ScopeID(s)
		if s == "" {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// qv2ApplyScope adds the union filter of a plan scope. The three lists are ORed, so selecting a
// subject covers all of its chapters and selecting a chapter narrows to it; an empty scope
// means the whole bank.
//
// A subject or chapter that names a tree node resolves through idx into an exact
// (bank_key, chapter_id IN (...)) set, which is the only correct reading of a node id: the
// stripped value alone ("15001") collides with the same chapter number in another bank, and a
// level-1 or level-2 node (a whole subject, a whole year) has no column of its own to match.
// Everything that is not a node id — a bare id, a display name, a plan written by hand — keeps
// the legacy value/name match.
//
// qv2ApplyScope 添加计划范围的并集筛选。三个列表之间是 OR，因此选中某学科即覆盖其下全部章节，
// 选中某章节则收窄到它；全空表示整个题库。
//
// 指向目录节点的学科或章节通过 idx 收敛成一个精确的 (bank_key, chapter_id IN (...)) 集合，
// 这是读一个节点 id 唯一正确的方式：只取剥掉前缀后的值（「15001」）会与另一个库里的同号章节撞车，
// 而 Level-1/Level-2 节点（整个学科、整个年份）根本没有自己的列可匹配。
// 不是节点 id 的一切——裸 id、显示名称、手写的计划——保留旧的值/名称匹配。
func qv2ApplyScope(w *qv2Where, bank string, scope dto.QuizPlanScope, idx *qv2NodeIndex) {
	if b := strings.TrimSpace(bank); b != "" {
		w.add("bank_key = ?", b)
	}
	banks := qv2TrimList(scope.Banks)
	subjects := qv2TrimList(scope.Subjects)
	chapters := qv2TrimList(scope.Chapters)

	var parts []string
	var args []any
	if len(banks) > 0 {
		parts = append(parts, "bank_key IN "+qv2In(len(banks)))
		args = append(args, qv2AnyStrings(banks)...)
	}
	if cond, nodeArgs := idx.scopeClause(append(append([]string{}, subjects...), chapters...)); cond != "" {
		parts = append(parts, cond)
		args = append(args, nodeArgs...)
	}
	if loose := idx.unresolved(subjects); len(loose) > 0 {
		values := qv2ScopeIDs(loose)
		parts = append(parts, "(subject_id IN "+qv2In(len(values))+" OR subject_name IN "+qv2In(len(values))+")")
		args = append(args, qv2AnyStrings(values)...)
		args = append(args, qv2AnyStrings(values)...)
	}
	if loose := idx.unresolved(chapters); len(loose) > 0 {
		values := qv2ScopeIDs(loose)
		parts = append(parts, "(chapter_id IN "+qv2In(len(values))+" OR chapter_name IN "+qv2In(len(values))+")")
		args = append(args, qv2AnyStrings(values)...)
		args = append(args, qv2AnyStrings(values)...)
	}
	if len(parts) > 0 {
		w.add("("+strings.Join(parts, " OR ")+")", args...)
	}
}

// qv2NodeFilter adds the filter for one tree node id or bare value. A node with children — a
// subject, a year group, a whole paper — expands to every chapter under it, so "整科开刷" and
// "整卷模考" both work; a leaf, a bare id or a display name keeps the original value/name match.
//
// qv2NodeFilter 添加一个目录节点 id 或裸值的筛选。有子节点的节点——一个学科、一个年份组、
// 一整卷——展开成它下面每一个章节，使「整科开刷」与「整卷模考」都能用；叶子节点、裸 id
// 或显示名称保留原来的值/名称匹配。
func qv2NodeFilter(w *qv2Where, column, raw string, idx *qv2NodeIndex) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return
	}
	if n := idx.node(raw); n != nil && len(n.Children) > 0 {
		if cond, args := idx.scopeClause([]string{raw}); cond != "" {
			w.add(cond, args...)
			return
		}
	}
	value := qv2ScopeID(raw)
	name := strings.TrimSuffix(column, "_id") + "_name"
	w.add("("+column+" IN (?,?) OR "+name+" IN (?,?))", value, raw, value, raw)
}

// qv2ApplyModes adds the mode and type filters.
//
// qv2ApplyModes 添加模式与题型筛选。
func qv2ApplyModes(w *qv2Where, qModes []int, typeStrs []string) {
	if len(qModes) > 0 {
		w.add("q_mode IN "+qv2In(len(qModes)), qv2AnyInts(qModes)...)
	}
	if types := qv2TrimList(typeStrs); len(types) > 0 {
		w.add("type_str IN "+qv2In(len(types)), qv2AnyStrings(types)...)
	}
}

// qv2OptionKey maps an option index to its letter.
//
// qv2OptionKey 把选项下标映射为字母。
func qv2OptionKey(i int) string {
	if i < 0 || i > 25 {
		return strconv.Itoa(i + 1)
	}
	return string(rune('A' + i))
}

// qv2ParseOptions reads the bank's options JSON. Three shapes are accepted because the bank is
// generated outside this package and the exact encoding is a build detail: a list of
// {key,text} objects, a list of plain strings, or a letter-keyed map. Anything else yields no
// options rather than an error — a question without options is still a usable question.
//
// qv2ParseOptions 读取题库的选项 JSON。接受三种形态，因为题库在本包之外生成、确切编码属于
// 构建细节：{key,text} 对象数组、纯字符串数组、或以字母为键的映射。其他形态返回空选项而不是
// 错误——没有选项的题目仍然是一道可用的题目。
func qv2ParseOptions(raw string) []dto.QuizOptionDTO {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil
	}
	var objs []dto.QuizOptionDTO
	if err := json.Unmarshal([]byte(raw), &objs); err == nil && len(objs) > 0 {
		out := make([]dto.QuizOptionDTO, 0, len(objs))
		for i, o := range objs {
			key := strings.TrimSpace(o.Key)
			if key == "" {
				key = qv2OptionKey(i)
			}
			out = append(out, dto.QuizOptionDTO{Key: key, Text: o.Text})
		}
		return out
	}
	var strs []string
	if err := json.Unmarshal([]byte(raw), &strs); err == nil && len(strs) > 0 {
		out := make([]dto.QuizOptionDTO, 0, len(strs))
		for i, s := range strs {
			out = append(out, dto.QuizOptionDTO{Key: qv2OptionKey(i), Text: s})
		}
		return out
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(raw), &m); err == nil && len(m) > 0 {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]dto.QuizOptionDTO, 0, len(keys))
		for _, k := range keys {
			out = append(out, dto.QuizOptionDTO{Key: k, Text: m[k]})
		}
		return out
	}
	return nil
}

// qv2ParseStringList reads a JSON array of strings, tolerating objects that carry a "school"
// or "name" field, which is how a duplicate-school list may be encoded.
//
// qv2ParseStringList 读取字符串 JSON 数组，并容忍携带 school 或 name 字段的对象——
// 重复院校列表可能是那样编码的。
func qv2ParseStringList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil
	}
	var strs []string
	if err := json.Unmarshal([]byte(raw), &strs); err == nil {
		return strs
	}
	var objs []map[string]any
	if err := json.Unmarshal([]byte(raw), &objs); err == nil {
		out := make([]string, 0, len(objs))
		for _, o := range objs {
			for _, k := range []string{"school", "name", "title", "label"} {
				if v, ok := o[k].(string); ok && strings.TrimSpace(v) != "" {
					out = append(out, v)
					break
				}
			}
		}
		return out
	}
	return nil
}

// qv2OptionsOrEmpty makes a nil option list serialize as [] rather than null. The browser
// reads .length on it without a guard.
//
// qv2OptionsOrEmpty 让 nil 选项列表序列化成 [] 而不是 null。浏览器不加判断就读取它的 .length。
func qv2OptionsOrEmpty(in []dto.QuizOptionDTO) []dto.QuizOptionDTO {
	if in == nil {
		return []dto.QuizOptionDTO{}
	}
	return in
}

// qv2StringsOrEmpty is the same for string lists.
//
// qv2StringsOrEmpty 对字符串列表做同样的事。
func qv2StringsOrEmpty(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

// qv2IsSubjective decides whether a question is graded by the reader rather than by comparing
// letters. q_mode is authoritative; the type string is only a fallback for a bank that predates
// the four-value contract, and an unrecognised type there falls on the subjective side, which is
// the safe direction: a subjective question is self-assessed and can never be silently marked
// wrong by a letter comparison.
//
// qv2IsSubjective 判断一道题是否由读者自评而不是按字母比对判分。q_mode 是权威；题型字符串只用于
// 早于四值契约的题库兜底，且那里认不出的题型落在主观一侧——这是安全的方向：主观题由读者自评，
// 绝不会被字母比对悄悄判错。
func qv2IsSubjective(qMode int, typeStr string) bool {
	switch qMode {
	case QuizQModeSingle, QuizQModeMulti, QuizQModeJudge:
		return false
	case QuizQModeSubjective:
		return true
	}
	return !qv2IsObjectiveType(typeStr)
}

// qv2IsObjectiveType is the type-string fallback used when a bank carries no usable q_mode. It
// is not the primary rule any more: qv2IsSubjective decides from q_mode first.
//
// qv2IsObjectiveType 是题库没有可用 q_mode 时的题型字符串兜底。它不再是主规则：
// qv2IsSubjective 先按 q_mode 判定。
func qv2IsObjectiveType(typeStr string) bool {
	t := strings.TrimSpace(typeStr)
	if t == "" {
		return false
	}
	switch {
	case strings.Contains(t, "单选"), strings.Contains(t, "多选"), strings.Contains(t, "判断"), strings.Contains(t, "填空"):
		return true
	case strings.Contains(t, "名词解释"), strings.Contains(t, "简答"), strings.Contains(t, "论述"),
		strings.Contains(t, "病例"), strings.Contains(t, "问答"), strings.Contains(t, "分析"):
		return false
	}
	return false
}

// qv2NormalizeText folds a typed answer to its comparable core: lower case, no whitespace, no
// punctuation. Two people who remember the same sentence rarely type the same spaces.
//
// qv2NormalizeText 把输入答案折叠成可比较的核心：小写、去空白、去标点。
// 记住同一句话的两个人，很少打出同样的空格。
func qv2NormalizeText(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		if strings.ContainsRune("，。、；：？！“”‘’（）《》【】〈〉—…·,.;:?!\"'()[]{}<>~`", r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// qv2Letters extracts the distinct option letters of an answer, sorted. Sorting is what makes
// "BA" and "AB" the same multiple-choice answer.
//
// qv2Letters 提取答案中的不重复选项字母并排序。排序正是让 "BA" 与 "AB" 成为同一个多选题答案的原因。
func qv2Letters(s string) string {
	seen := [26]bool{}
	for _, r := range strings.ToUpper(s) {
		if r >= 'A' && r <= 'Z' {
			seen[r-'A'] = true
		}
	}
	var b strings.Builder
	for i, ok := range seen {
		if ok {
			b.WriteRune(rune('A' + i))
		}
	}
	return b.String()
}

// qv2Similarity is the longest-common-subsequence ratio of two strings, measured against the
// longer side. Insertions and deletions therefore cost proportionally, which is what a typed
// recollection of a sentence needs: 软腭与硬腭交界处 still matches 软腭与硬腭交界的部位, while
// 骨上袋 does not match 骨下袋.
//
// qv2Similarity 是两个字符串的最长公共子序列比值，以较长一边为分母。因此增删字符按比例扣分，
// 这正是手打回忆一句话所需要的：软腭与硬腭交界处 仍能匹配 软腭与硬腭交界的部位，
// 而 骨上袋 不会匹配 骨下袋。
func qv2Similarity(a, b string) float64 {
	ar, br := []rune(a), []rune(b)
	if len(ar) == 0 || len(br) == 0 {
		return 0
	}
	prev := make([]int, len(br)+1)
	cur := make([]int, len(br)+1)
	for i := 1; i <= len(ar); i++ {
		for j := 1; j <= len(br); j++ {
			switch {
			case ar[i-1] == br[j-1]:
				cur[j] = prev[j-1] + 1
			case prev[j] >= cur[j-1]:
				cur[j] = prev[j]
			default:
				cur[j] = cur[j-1]
			}
		}
		prev, cur = cur, prev
		for j := range cur {
			cur[j] = 0
		}
	}
	lcs := prev[len(br)]
	longest := len(ar)
	if len(br) > longest {
		longest = len(br)
	}
	return float64(lcs) / float64(longest)
}

// qv2JudgeChoice compares a submission with the stored answer.
//
// qv2JudgeChoice 把提交与保存的答案比较。
func qv2JudgeChoice(typeStr, answer, choice string) bool {
	if strings.Contains(typeStr, "填空") {
		want := qv2NormalizeText(answer)
		got := qv2NormalizeText(choice)
		if want == "" || got == "" {
			return false
		}
		if want == got {
			return true
		}
		return qv2Similarity(got, want) >= 0.75
	}
	want := qv2Letters(answer)
	got := qv2Letters(choice)
	if want == "" || got == "" {
		return false
	}
	return want == got
}

// qv2RuneLen is the rune count used to decide between FTS and LIKE.
//
// qv2RuneLen 是用于在 FTS 与 LIKE 之间做决定的字符数。
func qv2RuneLen(s string) int {
	return utf8.RuneCountInString(s)
}

// qv2Today is the local calendar day used by the daily plan logs. It is local rather than UTC
// because "today's quota" is a wall-clock notion for the reader.
//
// qv2Today 是每日计划日志使用的本地日历日。用本地时间而不是 UTC，因为「今天的配额」对读者
// 是墙上时钟的概念。
func qv2Today(now int64) string {
	return time.Unix(now, 0).Format(qv2DayLayout)
}

// qv2StudyDayBoundsInTZ resolves the active study-day key (YYYY-MM-DD), its start unix
// timestamp and the next rollover unix timestamp for a profile's local refreshHour in its own
// IANA timezone.
//
// The zone matters because "today" is a wall-clock notion: a reader in Shanghai and a reader in
// Berlin must each get their own day, and a name (not an offset) is what makes a daylight
// saving transition land on the right hour. An unknown or empty name falls back to
// Asia/Shanghai — the product's default — rather than to the server's local zone, so a
// container running in UTC cannot silently shift everybody's day by eight hours.
//
// The next boundary is computed by adding one calendar day in the zone, not 86400 seconds: on
// the two days a year a zone shifts its clocks, a day is 23 or 25 hours long.
//
// qv2StudyDayBoundsInTZ 按账号自己的 IANA 时区与刷新小时（夹取 0..6，如 2 代表 02:00）计算
// 当前所属学习日、学习日起始时间戳与下一个刷新时间戳。
//
// 时区很关键，因为「今天」是墙上时钟的概念：上海的读者与柏林的读者必须各自得到自己的那一天，
// 而用名字（不是偏移量）才能让夏令时切换落在正确的小时上。未知或空名字回退到产品默认的
// Asia/Shanghai，而不是服务器本地时区，使一个跑在 UTC 的容器无法悄悄把所有人的一天挪八小时。
//
// 下一个边界按时区加一个日历日算出，而不是加 86400 秒：在一年中时区拨钟的那两天，一天是
// 23 或 25 小时。
func qv2StudyDayBoundsInTZ(nowUnix int64, refreshHour int, tz string) (dayYmd string, dayStart int64, nextRefresh int64) {
	refreshHour = qv2ClampInt(refreshHour, 0, 6)
	loc := qv2LoadLocation(tz)
	t := time.Unix(nowUnix, 0).In(loc)
	shifted := t.Add(-time.Duration(refreshHour) * time.Hour)
	dayYmd = shifted.Format(qv2DayLayout)
	dayStart = time.Date(shifted.Year(), shifted.Month(), shifted.Day(), refreshHour, 0, 0, 0, loc).Unix()
	nextRefresh = time.Date(shifted.Year(), shifted.Month(), shifted.Day()+1, refreshHour, 0, 0, 0, loc).Unix()
	return dayYmd, dayStart, nextRefresh
}

// qv2StudyDayBounds is the timezone-less form kept for the v1 rollback path and for callers
// that have no profile in hand. An empty zone means the server's local zone, which is what the
// v1 scheduler always assumed.
//
// qv2StudyDayBounds 是无时区的形式，留给 v1 回滚路径与手里没有档案的调用方。空时区表示
// 服务器本地时区，这正是 v1 调度器一直假定的事。
func qv2StudyDayBounds(nowUnix int64, refreshHour int) (dayYmd string, dayStart int64, nextRefresh int64) {
	return qv2StudyDayBoundsInTZ(nowUnix, refreshHour, "")
}

// qv2LoadLocation resolves an IANA zone name, falling back to Asia/Shanghai. The tzdata package
// is embedded (see the blank import) so this works in a scratch container that ships no zoneinfo.
//
// qv2LoadLocation 解析 IANA 时区名，回退到 Asia/Shanghai。tzdata 包已内嵌（见空导入），
// 因此在一个不带 zoneinfo 的精简容器里也能工作。
func qv2LoadLocation(tz string) *time.Location {
	if name := strings.TrimSpace(tz); name != "" {
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	if name := strings.TrimSpace(tz); name == "" {
		return time.Local
	}
	return time.FixedZone("CST", 8*3600)
}

// qv2ClampInt bounds v to [lo, hi].
//
// qv2ClampInt 把 v 夹到 [lo, hi]。
func qv2ClampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// qv2FirstNonEmpty returns the first trimmed non-empty value.
//
// qv2FirstNonEmpty 返回第一个去空白后非空的值。
func qv2FirstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// qv2BoolToInt converts a bool to the 0/1 the schema stores.
//
// qv2BoolToInt 把布尔值转成表结构存储的 0/1。
func qv2BoolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// qv2Round2 rounds to two decimals so a float that travelled through JSON and SQLite compares
// equal to the value a test computed.
//
// qv2Round2 保留两位小数，使经过 JSON 与 SQLite 往返的浮点数与测试算出的值相等。
func qv2Round2(v float64) float64 {
	return math.Round(v*100) / 100
}

// ── Bank rows ─────────────────────────────────────────────────────────────────────────────

// qv2QuestionRow is one row of quiz_questions with the nullable columns already folded to
// zero values by COALESCE. The bank is generated outside this package, so every text column is
// read defensively: a NULL must not turn a whole page request into an error.
//
// qv2QuestionRow 是 quiz_questions 的一行，可空列已由 COALESCE 折叠为零值。题库在本包之外
// 生成，因此每个文本列都防御性读取：一个 NULL 不该让整页请求变成错误。
type qv2QuestionRow struct {
	QID            string
	RawID          string
	BankKey        string
	SubjectID      string
	SubjectName    string
	ChapterID      string
	ChapterName    string
	TypeStr        string
	GroupKey       string
	Stem           string
	OptionsJSON    string
	Answer         string
	Explanation    string
	RestoreText    string
	OutlineText    string
	ExamYear       string
	SchoolName     string
	DupFingerprint string
	DupSchoolsJSON string
	SortOrder      int
	QMode          int
	GroupSeq       int
	Difficulty     int
	DupSchoolCount int
}

// qv2QuestionCols is the shared select list. Column order matches qv2ScanQuestion exactly; the
// two must be edited together.
//
// qv2QuestionCols 是共用的选择列表。列顺序与 qv2ScanQuestion 严格一致，两者必须一起修改。
const qv2QuestionCols = `qid, COALESCE(raw_id, ''), COALESCE(bank_key, ''), COALESCE(subject_id, ''), ` +
	`COALESCE(subject_name, ''), COALESCE(chapter_id, ''), COALESCE(chapter_name, ''), ` +
	`COALESCE(type_str, ''), COALESCE(group_key, ''), COALESCE(stem, ''), COALESCE(options_json, ''), ` +
	`COALESCE(answer, ''), COALESCE(explanation, ''), COALESCE(restore_text, ''), COALESCE(outline_text, ''), ` +
	`COALESCE(exam_year, ''), COALESCE(school_name, ''), COALESCE(dup_fingerprint, ''), ` +
	`COALESCE(dup_schools_json, ''), COALESCE(sort_order, 0), COALESCE(q_mode, 0), ` +
	`COALESCE(group_seq, 0), COALESCE(difficulty, 0), COALESCE(dup_school_count, 0)`

// qv2Scanner is the slice of *sql.Row / *sql.Rows that scanning needs.
//
// qv2Scanner 是扫描所需的 *sql.Row / *sql.Rows 交集。
type qv2Scanner interface {
	Scan(dest ...any) error
}

func qv2ScanQuestion(sc qv2Scanner) (qv2QuestionRow, error) {
	var r qv2QuestionRow
	err := sc.Scan(&r.QID, &r.RawID, &r.BankKey, &r.SubjectID, &r.SubjectName, &r.ChapterID,
		&r.ChapterName, &r.TypeStr, &r.GroupKey, &r.Stem, &r.OptionsJSON, &r.Answer,
		&r.Explanation, &r.RestoreText, &r.OutlineText, &r.ExamYear, &r.SchoolName,
		&r.DupFingerprint, &r.DupSchoolsJSON, &r.SortOrder, &r.QMode, &r.GroupSeq,
		&r.Difficulty, &r.DupSchoolCount)
	return r, err
}

// qv2Chunks splits a slice into fixed-size windows for IN (...) queries. SQLite's variable
// limit is 999 by default, so 400 leaves room for the extra profile_id argument.
//
// qv2Chunks 把切片切成固定大小的窗口，用于 IN (...) 查询。SQLite 默认变量上限是 999，
// 取 400 给额外的 profile_id 参数留出余量。
func qv2Chunks(in []string, size int) [][]string {
	if size <= 0 {
		size = qv2ChunkSize
	}
	if len(in) == 0 {
		return nil
	}
	out := make([][]string, 0, (len(in)+size-1)/size)
	for start := 0; start < len(in); start += size {
		end := start + size
		if end > len(in) {
			end = len(in)
		}
		out = append(out, in[start:end])
	}
	return out
}

// qv2CandidateQIDs returns the ordered qid list matching the filter. Only the key column is
// read: the page's rows are fetched afterwards, so a 13k-question scan costs one narrow read
// rather than 13k full question bodies.
//
// qv2CandidateQIDs 返回匹配筛选的有序 qid 列表。只读取键列：页面的行随后才取，
// 因此一万三千道题的扫描只是一次窄读，而不是一万三千个完整题体。
func qv2CandidateQIDs(ctx context.Context, db *sql.DB, w *qv2Where) ([]string, error) {
	return qv2CandidateQIDsOrdered(ctx, db, w, qv2DefaultOrder)
}

// qv2DefaultOrder is the reading order of a chapter: bank, subject, chapter, then the bank's own
// sort_order. It is what makes "resume where I stopped" mean something.
//
// qv2DefaultOrder 是一个章节的阅读顺序：库、学科、章节，然后是题库自己的 sort_order。
// 它正是「从上次停下的地方继续」有意义的原因。
const qv2DefaultOrder = `COALESCE(bank_key, ''), COALESCE(subject_id, ''), COALESCE(chapter_id, ''), ` +
	`COALESCE(sort_order, 0), qid`

// qv2CandidateQIDsOrdered is the same read with a caller-chosen ORDER BY. The high-frequency
// filter uses it to lead with the questions the most schools have asked.
//
// qv2CandidateQIDsOrdered 是同一次读取，只是排序由调用方给。高频筛选用它把最多院校考过的题排在前面。
func qv2CandidateQIDsOrdered(ctx context.Context, db *sql.DB, w *qv2Where, order string) ([]string, error) {
	if strings.TrimSpace(order) == "" {
		order = qv2DefaultOrder
	}
	q := `SELECT qid FROM quiz_questions` + w.clause() + ` ORDER BY ` + order + ` LIMIT ?`
	args := append(append([]any{}, w.args...), qv2CandidateLimit)
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0, 256)
	for rows.Next() {
		var qid string
		if err := rows.Scan(&qid); err != nil {
			return nil, err
		}
		out = append(out, qid)
	}
	return out, rows.Err()
}

// qv2LoadQuestionsByQIDs loads full rows for a qid list and returns them in that exact order.
// The order matters: it is the interleaved queue the plan algorithm just built.
//
// qv2LoadQuestionsByQIDs 为 qid 列表加载完整行，并按该顺序返回。顺序很重要：
// 它正是计划算法刚刚排好的穿插队列。
func qv2LoadQuestionsByQIDs(ctx context.Context, db *sql.DB, qids []string) ([]qv2QuestionRow, error) {
	if len(qids) == 0 {
		return nil, nil
	}
	found := make(map[string]qv2QuestionRow, len(qids))
	for _, chunk := range qv2Chunks(qids, qv2ChunkSize) {
		q := `SELECT ` + qv2QuestionCols + ` FROM quiz_questions WHERE qid IN ` + qv2In(len(chunk))
		rows, err := db.QueryContext(ctx, q, qv2AnyStrings(chunk)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			r, err := qv2ScanQuestion(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			found[r.QID] = r
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	out := make([]qv2QuestionRow, 0, len(qids))
	for _, qid := range qids {
		if r, ok := found[qid]; ok {
			out = append(out, r)
		}
	}
	return out, nil
}

// qv2BankQuestion loads exactly one question.
//
// qv2BankQuestion 加载恰好一道题。
func (s *QuizV2Service) qv2BankQuestion(ctx context.Context, qid string) (*qv2QuestionRow, error) {
	db, err := s.bank()
	if err != nil {
		return nil, err
	}
	row := db.QueryRowContext(ctx, `SELECT `+qv2QuestionCols+` FROM quiz_questions WHERE qid = ?`, qid)
	r, err := qv2ScanQuestion(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: %q", ErrQuizQuestionNotFound, qid)
		}
		return nil, err
	}
	return &r, nil
}

// qv2FTSQuery turns free text into an FTS5 phrase. Quoting the whole input means the user
// cannot inject FTS operators, and a phrase is what a search box means anyway.
//
// qv2FTSQuery 把自由文本变成一个 FTS5 短语。整体加引号意味着用户无法注入 FTS 操作符，
// 而搜索框本来就该按短语理解。
func qv2FTSQuery(s string) string {
	return `"` + strings.ReplaceAll(strings.TrimSpace(s), `"`, `""`) + `"`
}

// qv2SearchCond builds the search predicate. FTS is used when the term is at least three runes
// (shorter terms are below the trigram window and would match nothing); LIKE is the fallback
// and also the path for short terms.
//
// qv2SearchCond 构造搜索谓词。词长至少三个字符时用 FTS（更短的词落在 trigram 窗口之外，
// 什么也匹配不到）；LIKE 是兜底，也是短词走的路径。
func qv2SearchCond(search string, useFTS bool) (string, []any) {
	if useFTS {
		return "qid IN (SELECT qid FROM quiz_questions_fts WHERE quiz_questions_fts MATCH ?)",
			[]any{qv2FTSQuery(search)}
	}
	like := "%" + search + "%"
	return "(stem LIKE ? OR explanation LIKE ? OR restore_text LIKE ?)", []any{like, like, like}
}

// ── User state and memory cards ───────────────────────────────────────────────────────────

// qv2UserStat is the narrow projection used by counts and queue building. Reading note_text
// for thirteen thousand rows to compute a badge count would be wasteful, so the heavy columns
// are only loaded for the page that actually shows them.
//
// qv2UserStat 是计数与队列构建使用的窄投影。为了算一个角标而读取一万三千行的 note_text 是浪费，
// 因此重列只在真正展示它们的页面里加载。
type qv2UserStat struct {
	Status     int
	Attempts   int
	WrongCount int
	IsWrong    bool
	IsFavorite bool
	UpdatedAt  int64
}

// qv2UserSnapshot is one read of everything the counts need: per-question state, the cards
// that are due now, and the set of questions that have a card at all.
//
// qv2UserSnapshot 是一次读全计数所需的一切：每题状态、当前到期的卡片、以及有卡片的所有题目集合。
type qv2UserSnapshot struct {
	states  map[string]qv2UserStat
	due     map[string]int64
	cards   map[string]struct{}
	cardMap map[string]FSRSCard
}

func (s *QuizV2Service) qv2LoadSnapshot(ctx context.Context, profileID string) (*qv2UserSnapshot, error) {
	db, err := s.user()
	if err != nil {
		return nil, err
	}
	snap := &qv2UserSnapshot{
		states:  make(map[string]qv2UserStat),
		due:     make(map[string]int64),
		cards:   make(map[string]struct{}),
		cardMap: make(map[string]FSRSCard),
	}
	rows, err := db.QueryContext(ctx,
		`SELECT qid, status, attempt_count, wrong_count, is_wrong_book, is_favorite, updated_at
		   FROM quiz_user_state WHERE profile_id = ?`, profileID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var qid string
		var st qv2UserStat
		var wrong, fav int
		if err := rows.Scan(&qid, &st.Status, &st.Attempts, &st.WrongCount, &wrong, &fav, &st.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		st.IsWrong = wrong != 0
		st.IsFavorite = fav != 0
		snap.states[qid] = st
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	now := time.Now().Unix()
	rows, err = db.QueryContext(ctx,
		`SELECT `+qv2CardCols+` FROM quiz_srs_cards WHERE profile_id = ?`, profileID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var qid string
		var c FSRSCard
		if err := qv2ScanCard(rows, &qid, &c); err != nil {
			rows.Close()
			return nil, err
		}
		snap.cards[qid] = struct{}{}
		snap.cardMap[qid] = c
		if c.DueAt <= now {
			snap.due[qid] = c.DueAt
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	return snap, nil
}

// qv2LoadStates loads the full state rows for one page of questions.
//
// qv2LoadStates 为一页题目加载完整状态行。
func (s *QuizV2Service) qv2LoadStates(ctx context.Context, profileID string, qids []string) (map[string]dto.QuizUserStateDTO, error) {
	out := make(map[string]dto.QuizUserStateDTO, len(qids))
	if len(qids) == 0 {
		return out, nil
	}
	db, err := s.user()
	if err != nil {
		return nil, err
	}
	for _, chunk := range qv2Chunks(qids, qv2ChunkSize) {
		q := `SELECT qid, status, last_choice, last_correct, attempt_count, wrong_count,
		             streak_correct, COALESCE(dont_know_count, 0), COALESCE(partial_count, 0),
		             COALESCE(guessed_count, 0), COALESCE(direct_master_count, 0),
		             is_wrong_book, is_favorite, note_text, updated_at,
		             COALESCE(best_streak, 0), COALESCE(last_streak_day, ''),
		             COALESCE(graduated_reason, ''), COALESCE(clean_streak, 0),
		             COALESCE(last_clean_at, 0)
		        FROM quiz_user_state WHERE profile_id = ? AND qid IN ` + qv2In(len(chunk))
		args := append([]any{profileID}, qv2AnyStrings(chunk)...)
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var st dto.QuizUserStateDTO
			var lastCorrect, wrong, fav int
			if err := rows.Scan(&st.QID, &st.Status, &st.LastChoice, &lastCorrect, &st.AttemptCount,
				&st.WrongCount, &st.StreakCorrect, &st.DontKnowCount, &st.PartialCount,
				&st.GuessedCount, &st.DirectMasterCount, &wrong, &fav, &st.NoteText, &st.UpdatedAt,
				&st.BestStreak, &st.LastStreakDay, &st.GraduatedReason, &st.CleanStreak,
				&st.LastCleanAt); err != nil {
				rows.Close()
				return nil, err
			}
			st.LastCorrect = lastCorrect != 0
			st.IsWrongBook = wrong != 0
			st.IsFavorite = fav != 0
			out[st.QID] = st
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

// qv2LoadState loads one state row, returning nil when the question was never touched.
//
// qv2LoadState 加载一条状态行，题目从未被触碰时返回 nil。
func (s *QuizV2Service) qv2LoadState(ctx context.Context, profileID, qid string) (*dto.QuizUserStateDTO, error) {
	m, err := s.qv2LoadStates(ctx, profileID, []string{qid})
	if err != nil {
		return nil, err
	}
	if st, ok := m[qid]; ok {
		return &st, nil
	}
	return nil, nil
}

// qv2SaveState upserts one state row.
//
// qv2SaveState 写入一条状态行（存在则更新）。
func (s *QuizV2Service) qv2SaveState(ctx context.Context, profileID string, st dto.QuizUserStateDTO) error {
	db, err := s.user()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx,
		`INSERT INTO quiz_user_state
		   (profile_id, qid, status, last_choice, last_correct, attempt_count, wrong_count,
		    streak_correct, dont_know_count, partial_count, guessed_count, direct_master_count,
		    is_wrong_book, is_favorite, note_text, updated_at,
		    best_streak, last_streak_day, graduated_reason, clean_streak, last_clean_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(profile_id, qid) DO UPDATE SET
		   status = excluded.status,
		   last_choice = excluded.last_choice,
		   last_correct = excluded.last_correct,
		   attempt_count = excluded.attempt_count,
		   wrong_count = excluded.wrong_count,
		   streak_correct = excluded.streak_correct,
		   dont_know_count = excluded.dont_know_count,
		   partial_count = excluded.partial_count,
		   guessed_count = excluded.guessed_count,
		   direct_master_count = excluded.direct_master_count,
		   is_wrong_book = excluded.is_wrong_book,
		   is_favorite = excluded.is_favorite,
		   note_text = excluded.note_text,
		   updated_at = excluded.updated_at,
		   best_streak = excluded.best_streak,
		   last_streak_day = excluded.last_streak_day,
		   graduated_reason = excluded.graduated_reason,
		   clean_streak = excluded.clean_streak,
		   last_clean_at = excluded.last_clean_at`,
		profileID, st.QID, st.Status, st.LastChoice, qv2BoolToInt(st.LastCorrect),
		st.AttemptCount, st.WrongCount, st.StreakCorrect,
		st.DontKnowCount, st.PartialCount, st.GuessedCount, st.DirectMasterCount,
		qv2BoolToInt(st.IsWrongBook), qv2BoolToInt(st.IsFavorite), st.NoteText, st.UpdatedAt,
		st.BestStreak, st.LastStreakDay, st.GraduatedReason, st.CleanStreak, st.LastCleanAt)
	return err
}

// qv2CardCols is the shared select list for a memory card. Column order matches qv2ScanCard
// exactly; the two must be edited together.
//
// qv2CardCols 是记忆卡片的共用选择列表。列顺序与 qv2ScanCard 严格一致，两者必须一起修改。
const qv2CardCols = `qid, state, stability, difficulty, reps, lapses, due_at, last_review_at,
	COALESCE(grade, 0), COALESCE(day_reps, 0), COALESCE(day_recovered, 0), COALESCE(day_ymd, ''),
	COALESCE(day_failed, 0), COALESCE(last_interval, 0), COALESCE(overdue_days, 0),
	COALESCE(fuzz_pct, 0), COALESCE(last_r, 0), COALESCE(last_h, 0), COALESCE(algo_ver, 0)`

// qv2ScanCard reads one row of qv2CardCols into a card.
//
// qv2ScanCard 把 qv2CardCols 的一行读进一张卡片。
func qv2ScanCard(sc qv2Scanner, qid *string, c *FSRSCard) error {
	return sc.Scan(qid, &c.State, &c.Stability, &c.Difficulty, &c.Reps, &c.Lapses,
		&c.DueAt, &c.LastReviewAt, &c.Grade, &c.DayReps, &c.DayRecovered, &c.DayYmd,
		&c.DayFailed, &c.LastInterval, &c.OverdueDays, &c.FuzzPct, &c.LastR, &c.LastH, &c.AlgoVer)
}

// qv2LoadCards loads the memory cards for one page of questions.
//
// qv2LoadCards 为一页题目加载记忆卡片。
func (s *QuizV2Service) qv2LoadCards(ctx context.Context, profileID string, qids []string) (map[string]FSRSCard, error) {
	out := make(map[string]FSRSCard, len(qids))
	if len(qids) == 0 {
		return out, nil
	}
	db, err := s.user()
	if err != nil {
		return nil, err
	}
	for _, chunk := range qv2Chunks(qids, qv2ChunkSize) {
		q := `SELECT ` + qv2CardCols + ` FROM quiz_srs_cards WHERE profile_id = ? AND qid IN ` + qv2In(len(chunk))
		args := append([]any{profileID}, qv2AnyStrings(chunk)...)
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var qid string
			var c FSRSCard
			if err := qv2ScanCard(rows, &qid, &c); err != nil {
				rows.Close()
				return nil, err
			}
			out[qid] = c
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

// qv2LoadCard loads one memory card, returning the zero card when it does not exist. A zero
// card is exactly what FSRSSchedule treats as "first learn".
//
// qv2LoadCard 加载一张记忆卡片，不存在时返回零值卡片。零值卡片正是 FSRSSchedule 视为
// 「首次学习」的输入。
func (s *QuizV2Service) qv2LoadCard(ctx context.Context, profileID, qid string) (FSRSCard, error) {
	m, err := s.qv2LoadCards(ctx, profileID, []string{qid})
	if err != nil {
		return FSRSCard{}, err
	}
	return m[qid], nil
}

// qv2SaveCard upserts one memory card, including every FSRS-5 bookkeeping column.
//
// qv2SaveCard 写入一张记忆卡片（存在则更新），包含全部 FSRS-5 记账列。
func (s *QuizV2Service) qv2SaveCard(ctx context.Context, profileID, qid string, c FSRSCard) error {
	db, err := s.user()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx,
		`INSERT INTO quiz_srs_cards
		   (profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at,
		    grade, day_reps, day_recovered, day_ymd, day_failed, last_interval, overdue_days,
		    fuzz_pct, last_r, last_h, algo_ver)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(profile_id, qid) DO UPDATE SET
		   state = excluded.state,
		   stability = excluded.stability,
		   difficulty = excluded.difficulty,
		   reps = excluded.reps,
		   lapses = excluded.lapses,
		   due_at = excluded.due_at,
		   last_review_at = excluded.last_review_at,
		   grade = excluded.grade,
		   day_reps = excluded.day_reps,
		   day_recovered = excluded.day_recovered,
		   day_ymd = excluded.day_ymd,
		   day_failed = excluded.day_failed,
		   last_interval = excluded.last_interval,
		   overdue_days = excluded.overdue_days,
		   fuzz_pct = excluded.fuzz_pct,
		   last_r = excluded.last_r,
		   last_h = excluded.last_h,
		   algo_ver = excluded.algo_ver`,
		profileID, qid, c.State, c.Stability, c.Difficulty, c.Reps, c.Lapses, c.DueAt, c.LastReviewAt,
		c.Grade, c.DayReps, c.DayRecovered, c.DayYmd, c.DayFailed, c.LastInterval, c.OverdueDays,
		c.FuzzPct, c.LastR, c.LastH, c.AlgoVer)
	return err
}

// qv2CardDTO converts a card to its wire form with the human interval label. nextRefresh is the
// profile's next study-day boundary, so "明天复习" is aligned on the day the reader will
// actually study rather than on 24 hours from this second.
//
// qv2CardDTO 把卡片转成传输形态，并附上人话间隔标签。nextRefresh 是账号的下一个学习日边界，
// 因此「明天复习」对齐到读者真正会学习的那一天，而不是此刻起 24 小时。
func qv2CardDTO(qid string, c FSRSCard, now, nextRefresh int64) *dto.QuizSRSCardDTO {
	return &dto.QuizSRSCardDTO{
		QID:             qid,
		State:           c.State,
		Stability:       qv2Round2(c.Stability),
		Difficulty:      qv2Round2(c.Difficulty),
		Reps:            c.Reps,
		Lapses:          c.Lapses,
		DueAt:           c.DueAt,
		LastReviewAt:    c.LastReviewAt,
		NextLabel:       FormatNextIntervalV2(now, c.DueAt, nextRefresh),
		Grade:           c.Grade,
		DayReps:         c.DayReps,
		DayRecovered:    c.DayRecovered,
		DayYmd:          c.DayYmd,
		DayFailed:       c.DayFailed,
		LastInterval:    c.LastInterval,
		OverdueDays:     c.OverdueDays,
		FuzzPct:         qv2Round2(c.FuzzPct),
		LastR:           qv2Round2(c.LastR),
		LastH:           qv2Round2(c.LastH),
		AlgoVer:         c.AlgoVer,
		GraduatedReason: c.GraduatedReason,
		Explain:         c.Explain,
	}
}

// ── Question decoration ───────────────────────────────────────────────────────────────────

// qv2LoadGroups loads the shared-stem groups for a page, including how many questions each
// group holds so the UI can say "3/5" while walking a case cluster.
//
// qv2LoadGroups 为一页题目加载共用题干题组，并带上每组题数，使界面在走病例串题时能显示「3/5」。
func (s *QuizV2Service) qv2LoadGroups(ctx context.Context, db *sql.DB, keys []string) (map[string]dto.QuizGroupDTO, error) {
	out := make(map[string]dto.QuizGroupDTO, len(keys))
	keys = qv2TrimList(keys)
	if len(keys) == 0 {
		return out, nil
	}
	for _, chunk := range qv2Chunks(keys, qv2ChunkSize) {
		q := `SELECT group_key, COALESCE(group_type, ''), COALESCE(shared_stem, ''),
		             COALESCE(shared_options_json, '')
		        FROM quiz_groups WHERE group_key IN ` + qv2In(len(chunk))
		rows, err := db.QueryContext(ctx, q, qv2AnyStrings(chunk)...)
		if err != nil {
			// A bank without the groups table is still a usable bank; the questions simply
			// carry their own stems.
			//
			// 没有题组表的题库仍然可用；题目只是各自带着自己的题干。
			return out, nil
		}
		for rows.Next() {
			var key, groupType, stem, opts string
			if err := rows.Scan(&key, &groupType, &stem, &opts); err != nil {
				rows.Close()
				return out, nil
			}
			out[key] = dto.QuizGroupDTO{
				GroupKey:      key,
				GroupType:     groupType,
				SharedStem:    stem,
				SharedOptions: qv2OptionsOrEmpty(qv2ParseOptions(opts)),
			}
		}
		rows.Close()

		cq := `SELECT group_key, COUNT(*) FROM quiz_questions WHERE group_key IN ` + qv2In(len(chunk)) +
			` GROUP BY group_key`
		crows, err := db.QueryContext(ctx, cq, qv2AnyStrings(chunk)...)
		if err != nil {
			continue
		}
		for crows.Next() {
			var key string
			var n int
			if err := crows.Scan(&key, &n); err != nil {
				break
			}
			g := out[key]
			g.GroupKey = key
			g.TotalInGroup = n
			out[key] = g
		}
		crows.Close()
	}
	return out, nil
}

// qv2QuestionDTO maps one bank row plus its group to the wire form. It is the single mapping
// shared by the profile-aware hydration below and the AI explainer's question read, so the two
// can never disagree about what a question contains.
//
// qv2QuestionDTO 把一行题库数据与题组映射成传输形态。它是下方按档案水合与 AI 讲解读取共用的
// 唯一映射，因此两者对「一道题包含什么」永远不会产生分歧。
func qv2QuestionDTO(r qv2QuestionRow, groups map[string]dto.QuizGroupDTO) dto.QuizQuestionDTO {
	q := dto.QuizQuestionDTO{
		QID:            r.QID,
		RawID:          r.RawID,
		BankKey:        r.BankKey,
		SubjectID:      r.SubjectID,
		SubjectName:    r.SubjectName,
		ChapterID:      r.ChapterID,
		ChapterName:    r.ChapterName,
		TypeStr:        r.TypeStr,
		GroupKey:       r.GroupKey,
		Stem:           r.Stem,
		Answer:         r.Answer,
		Explanation:    r.Explanation,
		RestoreText:    r.RestoreText,
		OutlineText:    r.OutlineText,
		ExamYear:       r.ExamYear,
		SchoolName:     r.SchoolName,
		SortOrder:      r.SortOrder,
		QMode:          r.QMode,
		GroupSeq:       r.GroupSeq,
		Difficulty:     r.Difficulty,
		DupSchoolCount: r.DupSchoolCount,
		Options:        qv2OptionsOrEmpty(qv2ParseOptions(r.OptionsJSON)),
		DupSchools:     qv2StringsOrEmpty(qv2ParseStringList(r.DupSchoolsJSON)),
	}
	if g, ok := groups[r.GroupKey]; ok {
		gg := g
		q.Group = &gg
	}
	return q
}

// qv2Decorate turns bank rows into the wire form: options parsed, group attached, this
// profile's state and card attached. It is the single place that decides what a question looks
// like on the wire, so the practice page, the plan queue and the exam paper can never drift.
//
// qv2Decorate 把题库行转成传输形态：解析选项、附上题组、附上本档案的状态与卡片。
// 它是决定一道题在线上长什么样的唯一位置，因此练习页、计划队列与试卷永远不会漂移。
func (s *QuizV2Service) qv2Decorate(ctx context.Context, profileID string, rows []qv2QuestionRow) ([]dto.QuizQuestionDTO, error) {
	if len(rows) == 0 {
		return []dto.QuizQuestionDTO{}, nil
	}
	bankDB, err := s.bank()
	if err != nil {
		return nil, err
	}
	qids := make([]string, 0, len(rows))
	groupKeys := make([]string, 0, len(rows))
	for _, r := range rows {
		qids = append(qids, r.QID)
		if strings.TrimSpace(r.GroupKey) != "" {
			groupKeys = append(groupKeys, r.GroupKey)
		}
	}
	groups, err := s.qv2LoadGroups(ctx, bankDB, groupKeys)
	if err != nil {
		return nil, err
	}
	states, err := s.qv2LoadStates(ctx, profileID, qids)
	if err != nil {
		return nil, err
	}
	cards, err := s.qv2LoadCards(ctx, profileID, qids)
	if err != nil {
		return nil, err
	}
	explained, err := s.qv2AIExplainQIDs(ctx, qids)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	_, _, nextRefresh := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)
	out := make([]dto.QuizQuestionDTO, 0, len(rows))
	for _, r := range rows {
		q := qv2QuestionDTO(r, groups)
		if st, ok := states[r.QID]; ok {
			stCopy := st
			q.UserState = &stCopy
		}
		if c, ok := cards[r.QID]; ok {
			q.SRS = qv2CardDTO(r.QID, c, now, nextRefresh)
		}
		if _, ok := explained[r.QID]; ok {
			q.HasAIExplain = true
		}
		out = append(out, q)
	}
	return out, nil
}

// ── Question queries ─────────────────────────────────────────────────────────────────────

// qv2StatusToken folds the many spellings a client may send into one bucket name.
//
// qv2StatusToken 把客户端可能发送的多种写法折叠成一个桶名。
func qv2StatusToken(status, mode string) string {
	token := strings.ToLower(strings.TrimSpace(status))
	if token == "" {
		token = strings.ToLower(strings.TrimSpace(mode))
	}
	switch token {
	case "new", "undone", "todo", "unlearned", "notstarted":
		return "new"
	case "mastered", "done", "correct", "known":
		return "mastered"
	case "fuzzy", "hard", "vague":
		return "fuzzy"
	case "wrong", "error", "mistake":
		return "wrong"
	case "wrongbook", "wrong-book", "book":
		return "wrongbook"
	case "favorite", "favourite", "fav", "star":
		return "favorite"
	case "due", "review":
		return "due"
	case "learned", "srs", "card":
		return "learned"
	// Cross-school high-frequency questions are a bank column, not a per-profile bucket: the
	// same 5,014 rows are "high frequency" for every reader, so the filter belongs in SQL and
	// can page across the whole bank instead of being applied to one hand-pulled page.
	//
	// 跨校高频题是题库的一列，不是按档案的状态桶：同一批 5,014 行对每个读者都是「高频」，
	// 因此这个筛选属于 SQL，可以跨全库分页，而不是只作用于手动拉下的一页。
	case "high_freq", "highfreq", "high-frequency", "dup", "dupschool", "dupschools", "crossschool":
		return "highfreq"
	}
	return ""
}

// qv2QIDSet runs a single-column qid query into a set.
//
// qv2QIDSet 把单列 qid 查询读成集合。
func (s *QuizV2Service) qv2QIDSet(ctx context.Context, query string, args ...any) (map[string]struct{}, error) {
	db, err := s.user()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]struct{}, 256)
	for rows.Next() {
		var qid string
		if err := rows.Scan(&qid); err != nil {
			return nil, err
		}
		out[qid] = struct{}{}
	}
	return out, rows.Err()
}

// qv2FilterByStatus narrows an ordered qid list to one bucket, preserving order.
//
// qv2FilterByStatus 把有序 qid 列表收窄到一个桶，保持顺序。
func (s *QuizV2Service) qv2FilterByStatus(ctx context.Context, profileID, token string, qids []string) ([]string, error) {
	if token == "" || len(qids) == 0 {
		return qids, nil
	}
	var set map[string]struct{}
	var err error
	switch token {
	case "new":
		set, err = s.qv2QIDSet(ctx,
			`SELECT qid FROM quiz_user_state WHERE profile_id = ? AND attempt_count > 0`, profileID)
	case "mastered":
		set, err = s.qv2QIDSet(ctx,
			`SELECT qid FROM quiz_user_state WHERE profile_id = ? AND status = ?`, profileID, QuizStatusMastered)
	case "fuzzy":
		set, err = s.qv2QIDSet(ctx,
			`SELECT qid FROM quiz_user_state WHERE profile_id = ? AND status = ?`, profileID, QuizStatusFuzzy)
	case "wrong":
		set, err = s.qv2QIDSet(ctx,
			`SELECT qid FROM quiz_user_state WHERE profile_id = ? AND status = ?`, profileID, QuizStatusWrong)
	case "wrongbook":
		set, err = s.qv2QIDSet(ctx,
			`SELECT qid FROM quiz_user_state WHERE profile_id = ? AND is_wrong_book = 1`, profileID)
	case "favorite":
		set, err = s.qv2QIDSet(ctx,
			`SELECT qid FROM quiz_user_state WHERE profile_id = ? AND is_favorite = 1`, profileID)
	case "due":
		set, err = s.qv2QIDSet(ctx,
			`SELECT qid FROM quiz_srs_cards WHERE profile_id = ? AND due_at <= ?`, profileID, time.Now().Unix())
	case "learned":
		set, err = s.qv2QIDSet(ctx,
			`SELECT qid FROM quiz_srs_cards WHERE profile_id = ?`, profileID)
	default:
		return qids, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(qids))
	for _, qid := range qids {
		if _, ok := set[qid]; ok {
			if token == "new" {
				// "new" is the complement: a question is new when it has no attempts.
				//
				// 「新题」是补集：没有作答记录才算新。
				continue
			}
			out = append(out, qid)
			continue
		}
		if token == "new" {
			out = append(out, qid)
		}
	}
	return out, nil
}

// QueryQuestions returns one page of questions for a filter, plus the resume checkpoint of its
// scope. The candidate list is read as qids first so the status bucket can be applied in Go —
// the user database is a different connection and cannot be joined.
//
// QueryQuestions 按筛选返回一页题目，以及该范围的续做断点。候选先以 qid 列表读出，
// 使状态桶可以在 Go 里套用——用户库是另一个连接，无法 join。
func (s *QuizV2Service) QueryQuestions(ctx context.Context, profileID string, req dto.QuizQueryReq) (*dto.QuizQuestionsResp, error) {
	bankDB, idx, err := s.bankAndIndex()
	if err != nil {
		return nil, err
	}
	limit := req.Limit
	if limit <= 0 {
		limit = qv2DefaultLimit
	}
	limit = qv2ClampInt(limit, 1, qv2MaxLimit)
	offset := req.Offset
	if offset < 0 {
		offset = 0
	}

	// The status token is resolved before the candidate read because one of them — high
	// frequency — is a bank column and changes the ORDER BY, while every other one is a
	// per-profile bucket applied afterwards in Go.
	//
	// 状态词在读取候选之前解析，因为其中一个——高频——是题库的列并会改变 ORDER BY，
	// 而其余每一个都是按档案的状态桶，随后在 Go 里套用。
	token := qv2StatusToken(req.Status, req.Mode)
	highFreq := token == "highfreq"
	order := qv2DefaultOrder
	if highFreq {
		order = `COALESCE(dup_school_count, 1) DESC, COALESCE(sort_order, 0), qid`
	}

	build := func(useFTS bool) *qv2Where {
		w := &qv2Where{}
		if bank := strings.TrimSpace(req.Bank); bank != "" {
			w.add("bank_key = ?", bank)
		}
		// The workbench sends the tree node id (kaoyan:s:66, final:g:y1). A node that has
		// children — a whole subject, a whole year, a whole paper — expands to every chapter
		// under it, so "整科开刷" and "整卷模考" are exact; a leaf keeps the value/name match.
		//
		// 工作台发的是目录节点 id（kaoyan:s:66、final:g:y1）。有子节点的节点——整个学科、
		// 整个年份、整卷——展开成它下面每一个章节，使「整科开刷」与「整卷模考」精确；
		// 叶子节点保留值/名称匹配。
		qv2NodeFilter(w, "subject_id", req.SubjectID, idx)
		qv2NodeFilter(w, "chapter_id", req.ChapterID, idx)
		qv2ApplyModes(w, req.QModes, req.TypeStrs)
		if req.Difficulty > 0 {
			w.add("difficulty = ?", req.Difficulty)
		}
		if highFreq {
			w.add("dup_school_count > 1")
		}
		if search := strings.TrimSpace(req.Query); search != "" {
			cond, args := qv2SearchCond(search, useFTS)
			w.add(cond, args...)
		}
		return w
	}

	search := strings.TrimSpace(req.Query)
	useFTS := search != "" && qv2RuneLen(search) >= 3
	qids, err := qv2CandidateQIDsOrdered(ctx, bankDB, build(useFTS), order)
	if err != nil && useFTS {
		// The FTS table may be missing or tokenised differently than expected; LIKE always
		// works, so a broken index degrades the search instead of failing the page.
		//
		// FTS 表可能缺失、分词方式也可能与预期不同；LIKE 总是可用，因此索引坏了只是让搜索退化，
		// 而不是让整页失败。
		qids, err = qv2CandidateQIDsOrdered(ctx, bankDB, build(false), order)
		useFTS = false
	}
	if err != nil {
		return nil, err
	}
	if useFTS && len(qids) == 0 {
		// An empty FTS result is indistinguishable from an index that does not tokenise
		// Chinese the way we hope; one LIKE retry makes search work either way.
		//
		// 空的 FTS 结果与「索引没有按我们期望的方式切分中文」无法区分；
		// 重试一次 LIKE 让搜索在两种情况下都能用。
		if alt, altErr := qv2CandidateQIDsOrdered(ctx, bankDB, build(false), order); altErr == nil {
			qids = alt
		}
	}

	if !highFreq {
		qids, err = s.qv2FilterByStatus(ctx, profileID, token, qids)
		if err != nil {
			return nil, err
		}
	}

	resp := &dto.QuizQuestionsResp{
		Total:     len(qids),
		Offset:    offset,
		Limit:     limit,
		Questions: []dto.QuizQuestionDTO{},
	}
	if scopeKey := strings.TrimSpace(req.ScopeKey); scopeKey != "" {
		cp, err := s.qv2LoadCheckpoint(ctx, profileID, scopeKey)
		if err == nil && cp != nil {
			resp.CheckpointQID = cp.LastQID
			resp.CheckpointIndex = cp.LastIndex
		}
	}
	if offset >= len(qids) {
		return resp, nil
	}
	end := offset + limit
	if end > len(qids) {
		end = len(qids)
	}
	rows, err := qv2LoadQuestionsByQIDs(ctx, bankDB, qids[offset:end])
	if err != nil {
		return nil, err
	}
	questions, err := s.qv2Decorate(ctx, profileID, rows)
	if err != nil {
		return nil, err
	}
	resp.Questions = questions
	return resp, nil
}

// ── Checkpoints ──────────────────────────────────────────────────────────────────────────

// qv2Checkpoint is one resume point.
//
// qv2Checkpoint 是一个续做断点。
type qv2Checkpoint struct {
	LastQID   string
	LastIndex int
}

func (s *QuizV2Service) qv2LoadCheckpoint(ctx context.Context, profileID, scopeKey string) (*qv2Checkpoint, error) {
	db, err := s.user()
	if err != nil {
		return nil, err
	}
	var cp qv2Checkpoint
	err = db.QueryRowContext(ctx,
		`SELECT last_qid, last_index FROM quiz_checkpoints WHERE profile_id = ? AND scope_key = ?`,
		profileID, scopeKey).Scan(&cp.LastQID, &cp.LastIndex)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &cp, nil
}

func (s *QuizV2Service) qv2SaveCheckpoint(ctx context.Context, profileID, scopeKey, qid string, index int) error {
	if strings.TrimSpace(scopeKey) == "" {
		return nil
	}
	db, err := s.user()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx,
		`INSERT INTO quiz_checkpoints (profile_id, scope_key, last_qid, last_index, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(profile_id, scope_key) DO UPDATE SET
		   last_qid = excluded.last_qid,
		   last_index = excluded.last_index,
		   updated_at = excluded.updated_at`,
		profileID, scopeKey, qid, index, time.Now().Unix())
	return err
}

// ── Answering ────────────────────────────────────────────────────────────────────────────

// qv2AnswerOutcome is what one graded answer produced.
//
// qv2AnswerOutcome 是一次判分产生的全部结果。
type qv2AnswerOutcome struct {
	State        dto.QuizUserStateDTO
	Card         FSRSCard
	HasCard      bool
	FirstAttempt bool
}

// qv2ApplyAnswer folds one verdict into the profile's state (and, when withSRS is set, into the
// memory card). Keeping this in one function is what makes a practice answer and an exam answer
// agree on what "wrong" means.
//
// qv2ApplyAnswer 把一个判定折进档案状态（withSRS 为真时也折进记忆卡片）。
// 把它集中在一个函数里，正是让练习作答与模考作答对「答错」的理解保持一致的原因。
func (s *QuizV2Service) qv2ApplyAnswer(ctx context.Context, profileID, qid, choice string, correct bool,
	rating int, now int64, withSRS bool) (*qv2AnswerOutcome, error) {

	prev, err := s.qv2LoadState(ctx, profileID, qid)
	if err != nil {
		return nil, err
	}
	st := dto.QuizUserStateDTO{QID: qid}
	if prev != nil {
		st = *prev
	}
	out := &qv2AnswerOutcome{FirstAttempt: st.AttemptCount == 0}

	st.AttemptCount++
	st.LastChoice = choice
	st.LastCorrect = correct
	switch {
	case correct:
		st.Status = QuizStatusMastered
		st.StreakCorrect++
		// A question answered correctly leaves the wrong book: the book is a to-do list, not
		// an archive. UpdateMeta can put it back by hand.
		//
		// 答对的题目离开错题本：错题本是一张待办清单，不是档案馆。需要归档时可用 UpdateMeta 手动放回。
		st.IsWrongBook = false
	case rating == FSRSRatingHard:
		st.Status = QuizStatusFuzzy
		st.StreakCorrect = 0
		st.WrongCount++
		st.IsWrongBook = true
	default:
		st.Status = QuizStatusWrong
		st.StreakCorrect = 0
		st.WrongCount++
		st.IsWrongBook = true
	}
	st.UpdatedAt = now
	if err := s.qv2SaveState(ctx, profileID, st); err != nil {
		return nil, err
	}
	out.State = st

	if withSRS {
		card, err := s.qv2LoadCard(ctx, profileID, qid)
		if err != nil {
			return nil, err
		}
		next := FSRSSchedule(card, rating, now)
		if err := s.qv2SaveCard(ctx, profileID, qid, next); err != nil {
			return nil, err
		}
		out.Card = next
		out.HasCard = true
	}
	return out, nil
}

// SubmitAnswer grades one practice answer. The verdict is computed here, never taken from the
// client: the browser may say what it picked, it may not say whether it was right.
//
// SubmitAnswer 判一道练习作答。判定在这里算出，从不采信客户端：浏览器可以说它选了什么，
// 但不能说它是否答对。
// qv2MaxFlashbacksPerDay is the server-side cap on same-sitting re-flashes of one card. Three
// is enough to rescue a card that slipped during the sitting and few enough that a forged queue
// cannot grind a card's difficulty down by repetition.
//
// qv2MaxFlashbacksPerDay 是服务端对同一张卡片当轮回闪次数的上限。三次足以救回一张在自习中
// 滑落的卡片，又少到伪造的队列无法靠重复把卡片的难度磨低。
const qv2MaxFlashbacksPerDay = 3

// qv2GradeFromRating folds the five FSRS ratings the browser sends onto the six business grades.
//
// qv2GradeFromRating 把浏览器发来的五档 FSRS 评分折成六档业务评分。
func qv2GradeFromRating(rating int) int {
	switch rating {
	case FSRSRatingAgain:
		return GradeAgain
	case FSRSRatingHard:
		return GradeGuess
	case FSRSRatingGood:
		return GradeGood
	case FSRSRatingEasy:
		return GradeEasy
	case FSRSRatingMastered:
		return GradeMastered
	default:
		return GradeGood
	}
}

// SubmitAnswer grades one practice answer. The verdict is computed here, never taken from the
// client: the browser may say what it picked, it may not say whether it was right.
//
// The order of the steps is the contract:
//
//  1. An ungraded subjective answer is a request for the model answer, not an answer (P-02).
//  2. The per-day counters are reset when the card belongs to an earlier study day (trap 2).
//  3. The server refuses a fourth flashback of the same card in one day (M6).
//  4. `now` is always the server's clock, and the anti-cheat window is fed from it (M5).
//  5. The card is scheduled, and only then is graduation judged — a clean streak may only
//     retire a card the scheduler itself just decided is worth at least a week (trap 4.1).
//  6. One review-log row is appended for every graded answer, including a refused-later one.
//
// SubmitAnswer 判一道练习作答。判定在这里算出，从不采信客户端：浏览器可以说它选了什么，
// 但不能说它是否答对。
//
// 步骤顺序就是契约：
//
//  1. 未评分的主观题是在要参考答案，不是作答（P-02）。
//  2. 卡片属于更早的学习日时，按日计数被重置（陷阱 2）。
//  3. 服务端拒绝同一张卡片一天内的第四次回闪（M6）。
//  4. `now` 永远是服务端时钟，防作弊窗口由它驱动（M5）。
//  5. 先调度卡片，之后才判毕业——全对连击只能让调度器自己刚判定「至少值一周」的卡片退役
//     （陷阱 4.1）。
//  6. 每一次判分作答都追加一条复习日志，包括之后被拒绝的那种。
func (s *QuizV2Service) SubmitAnswer(ctx context.Context, profileID string, req dto.QuizAnswerReq) (*dto.QuizAnswerResp, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	qid := strings.TrimSpace(req.QID)
	if qid == "" {
		return nil, errors.New("quiz v2: qid required")
	}
	q, err := s.qv2BankQuestion(ctx, qid)
	if err != nil {
		return nil, err
	}

	rating := req.Rating
	if rating < FSRSRatingAgain || rating > FSRSRatingMastered {
		rating = 0
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	// Recite mode shows the answer first and asks the reader to grade themselves, so even an
	// objective question is judged by the rating there rather than by a selection.
	//
	// 背诵模式先给答案、由读者自评，因此在那个模式下连客观题也按评分判定，而不是按选择判定。
	recite := mode == "recite"
	objective := !recite && !qv2IsSubjective(q.QMode, q.TypeStr)

	// P-02: nothing is written for an ungraded subjective answer. Counting it would fill the
	// wrong book and burn a daily quota on a question the reader has not answered yet.
	//
	// P-02：未评分的主观题不写任何表。计进去会塞满错题本，并在一道读者还没作答的题上
	// 消耗每日配额。
	if !objective && action == "" && rating == 0 {
		st := dto.QuizUserStateDTO{QID: qid}
		if prev, loadErr := s.qv2LoadState(ctx, profileID, qid); loadErr == nil && prev != nil {
			st = *prev
		}
		return &dto.QuizAnswerResp{
			QID:           qid,
			CorrectAnswer: q.Answer,
			UserState:     st,
			NeedsRating:   true,
		}, nil
	}

	var correct bool
	var grade int
	switch action {
	case "dont_know":
		correct = false
		grade = GradeAgain
		rating = FSRSRatingAgain
	case "partial":
		correct = false
		grade = GradePartial
		rating = FSRSRatingHard
	default:
		action = ""
		if objective {
			correct = qv2JudgeChoice(q.TypeStr, q.Answer, req.Choice)
			if rating == 0 {
				if correct {
					rating = FSRSRatingGood
				} else {
					rating = FSRSRatingAgain
				}
			}
		} else {
			// A subjective question cannot be judged by a machine; the reader's own grade is the
			// verdict, and an ungraded submission was already answered above with NeedsRating.
			//
			// 主观题机器判不了；读者自己的评分就是判定，而未评分的提交已在上面以 NeedsRating 返回。
			if rating == 0 {
				rating = FSRSRatingGood
			}
			correct = rating >= FSRSRatingGood
		}
		grade = qv2GradeFromRating(rating)
	}

	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	now := time.Now().Unix()
	dayYmd, _, nextRefresh := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)

	prev, err := s.qv2LoadState(ctx, profileID, qid)
	if err != nil {
		return nil, err
	}
	st := dto.QuizUserStateDTO{QID: qid}
	if prev != nil {
		st = *prev
	}
	card, err := s.qv2LoadCard(ctx, profileID, qid)
	if err != nil {
		return nil, err
	}
	// Trap 2: the per-day counters belong to exactly one study day. A card carried across the
	// rollover starts today at zero instead of inheriting yesterday's flashback budget.
	//
	// 陷阱 2：按日计数只属于一个学习日。跨过刷新点的卡片今天从零开始，而不是继承昨天的回闪额度。
	if card.DayYmd != dayYmd {
		card.DayReps = 0
		card.DayRecovered = 0
		card.DayFailed = 0
		card.DayYmd = dayYmd
	}

	// M6: the server owns the flashback cap. A client that keeps re-flashing one card is
	// refused here, before anything is written, so a forged queue cannot grind a card down.
	//
	// M6：回闪上限由服务端掌握。反复回闪同一张卡片的客户端在这里、在任何写入之前被拒绝，
	// 因此伪造的队列无法把卡片磨低。
	if req.IsFlashback && card.DayReps >= qv2MaxFlashbacksPerDay {
		return &dto.QuizAnswerResp{
			QID:               qid,
			CorrectAnswer:     q.Answer,
			UserState:         st,
			SRS:               qv2CardDTO(qid, card, now, nextRefresh),
			FlashbackRejected: true,
		}, nil
	}

	// M5: `now` is the server's clock and the only clock the window reads.
	//
	// M5：`now` 是服务端时钟，也是窗口唯一读取的时钟。
	flags, paused := s.qv2GuardAnswer(profileID, req.ScopeKey, now, grade, req.ElapsedMs)

	cleanStreakBefore, lastCleanAtBefore := st.CleanStreak, st.LastCleanAt
	cleanAnswer := correct && action == "" && grade >= GradeGood

	// Flashback isolation: a same-sitting flashback reinforces short-term recall without
	// inflating attempt_count, streak_correct, daily plan quotas or daily profile stats.
	//
	// 回闪隔离：当轮回闪强化短期记忆，但不抬高 attempt_count、streak_correct、每日计划配额
	// 与每日档案统计。
	if req.IsFlashback {
		st.LastChoice = req.Choice
		st.LastCorrect = correct
		st.UpdatedAt = now
		if !correct {
			st.StreakCorrect = 0
			st.IsWrongBook = true
			switch action {
			case "dont_know":
				st.DontKnowCount++
				st.Status = QuizStatusWrong
			case "partial":
				st.PartialCount++
				st.Status = QuizStatusFuzzy
			default:
				if grade == GradeGuess {
					st.Status = QuizStatusFuzzy
				} else {
					st.Status = QuizStatusWrong
				}
			}
		}
		// A flashback is never a clean review: it is the same sitting, not a spaced one, so it
		// neither extends nor resets the clean streak.
		//
		// 回闪永远不算干净的复习：它发生在同一次自习，不是间隔复习，因此既不延长也不清零连击。
		nextCard, trace := s.qv2ScheduleFor(profileID, qid, card, q, grade, rating, now, nextRefresh, prefs, st, true)
		nextCard.DayYmd = dayYmd
		nextCard.Explain = trace.Factors
		if err := s.qv2SaveCard(ctx, profileID, qid, nextCard); err != nil {
			return nil, err
		}
		if err := s.qv2SaveState(ctx, profileID, st); err != nil {
			return nil, err
		}
		s.qv2LogReview(ctx, profileID, qid, "flashback", card, nextCard, trace, grade,
			cleanStreakBefore, lastCleanAtBefore, req.ElapsedMs, flags)
		if !correct {
			if err := s.qv2SaveCheckpoint(ctx, profileID, req.ScopeKey, qid, req.Index); err != nil {
				s.logger.Warn("quiz v2: checkpoint update failed", zap.String("profile", profileID), zap.Error(err))
			}
		}
		return &dto.QuizAnswerResp{
			QID:           qid,
			Correct:       correct,
			CorrectAnswer: q.Answer,
			UserState:     st,
			SRS:           qv2CardDTO(qid, nextCard, now, nextRefresh),
		}, nil
	}

	firstAttempt := st.AttemptCount == 0
	st.AttemptCount++
	st.LastChoice = req.Choice
	st.LastCorrect = correct
	st.UpdatedAt = now
	switch action {
	case "dont_know":
		st.DontKnowCount++
	case "partial":
		st.PartialCount++
	}
	switch {
	case correct && grade >= GradeGood:
		st.Status = QuizStatusMastered
		st.StreakCorrect++
		st.IsWrongBook = false
	case grade == GradeGuess || grade == GradePartial:
		// A guessed or half-remembered answer stays in the wrong book and does not extend a
		// streak — the reader has not demonstrated the recall yet.
		//
		// 蒙对或部分会的答案留在错题本里，也不延长连对——读者还没有证明自己记得。
		st.Status = QuizStatusFuzzy
		st.StreakCorrect = 0
		st.IsWrongBook = true
		if !correct {
			st.WrongCount++
		}
	default:
		st.Status = QuizStatusWrong
		st.StreakCorrect = 0
		st.WrongCount++
		st.IsWrongBook = true
	}
	if correct && grade >= GradeGood {
		if st.StreakCorrect > st.BestStreak {
			st.BestStreak = st.StreakCorrect
		}
		st.LastStreakDay = dayYmd
	}

	// First-learn relief: when a brand-new question is answered right / rated Good and the
	// linked (or active) plan enables SkipTomorrowOnFirstRight, promote the grade to Easy so the
	// card consolidates in 6..14 days instead of crowding tomorrow's queue.
	//
	// 首学减负：此前无记忆卡片的新题首次做对 / 评 Good，且关联计划（或活跃计划）开启了
	// 「一次做对跳过明日复习」，则把评分提升为 Easy，使卡片在 6..14 天后巩固，不再压进明天。
	if correct && grade == GradeGood && firstAttempt &&
		s.qv2PlanSkipTomorrow(ctx, profileID, req.PlanID) {
		grade = GradeEasy
		rating = FSRSRatingEasy
	}

	// Trap 4.1: the clean streak is extended only by a genuinely clean review — correct, no
	// action shortcut, at least Good, in a plan or chapter session, and slow enough to be a
	// recall rather than a reflex. Extension is spaced at least two days apart, so clicking
	// through ten cards in a minute can never build a streak.
	//
	// 陷阱 4.1：只有真正干净的复习才延长全对连击——答对、没有用快捷动作、至少 Good、发生在
	// 计划或章节会话里，并且慢到像回忆而不是反射。延长至少间隔两天，因此一分钟点完十张卡片
	// 永远攒不出连击。
	if cleanAnswer {
		if (mode == "plan" || mode == "chapter") && req.ElapsedMs >= qv2FastAnswerMs {
			if st.LastCleanAt == 0 || now-st.LastCleanAt >= 2*fsrsDaySeconds {
				st.CleanStreak++
				st.LastCleanAt = now
			}
		}
	} else {
		st.CleanStreak = 0
		st.LastCleanAt = 0
	}

	nextCard, trace := s.qv2ScheduleFor(profileID, qid, card, q, grade, rating, now, nextRefresh, prefs, st, false)

	// Trap 4.1, second half: graduation is judged on the card the scheduler just produced. The
	// stability floor is what stops a streak from retiring a question the algorithm still
	// considers fragile.
	//
	// 陷阱 4.1 的后半：毕业依据调度器刚产出的卡片来判。stability 下限正是阻止连击让一道算法
	// 仍认为脆弱的题目退役的那道门。
	graduatedByStreak := false
	if cleanAnswer && (mode == "plan" || mode == "chapter") && req.ElapsedMs >= qv2FastAnswerMs &&
		st.CleanStreak >= prefs.MasterStreak && nextCard.Stability >= 7.0 {
		if paused {
			flags |= qv2FlagGraduationPaused
		} else {
			nextCard.Stability = fsrs5MaxS
			nextCard.DueAt = now + int64(fsrs5MaxS)*fsrsDaySeconds
			nextCard.State = FSRSStateReview
			nextCard.Grade = GradeMastered
			nextCard.LastInterval = int(fsrs5MaxS)
			nextCard.FuzzPct = 0
			nextCard.GraduatedReason = "streak"
			st.GraduatedReason = "streak"
			st.Status = QuizStatusMastered
			st.IsWrongBook = false
			graduatedByStreak = true
		}
	}

	nextCard.DayYmd = dayYmd
	nextCard.Explain = trace.Factors
	if err := s.qv2SaveState(ctx, profileID, st); err != nil {
		return nil, err
	}
	if err := s.qv2SaveCard(ctx, profileID, qid, nextCard); err != nil {
		return nil, err
	}
	s.qv2LogReview(ctx, profileID, qid, "answer", card, nextCard, trace, grade,
		cleanStreakBefore, lastCleanAtBefore, req.ElapsedMs, flags)

	if err := s.qv2BumpProfileDailyStats(ctx, profileID, dayYmd, 1, qv2BoolToInt(correct)); err != nil {
		s.logger.Warn("quiz v2: profile daily stats update failed",
			zap.String("profile", profileID), zap.Error(err))
	}

	if planID := strings.TrimSpace(req.PlanID); planID != "" {
		newInc, reviewInc := 0, 0
		// A scheduled review counts as a review even on the first attempt: the queue handed it
		// out as one, and the daily quota must reflect what the reader actually did.
		//
		// 计划内的复习即使发生在第一次作答也计为复习：队列就是这样把它发出来的，
		// 每日配额必须反映读者真正做了什么。
		if firstAttempt && !req.IsSRS {
			newInc = 1
		} else {
			reviewInc = 1
		}
		correctInc, wrongInc := 0, 0
		if correct {
			correctInc = 1
		} else {
			wrongInc = 1
		}
		if err := s.qv2BumpDailyLog(ctx, profileID, planID, dayYmd, newInc, reviewInc, correctInc, wrongInc); err != nil {
			s.logger.Warn("quiz v2: daily log update failed",
				zap.String("profile", profileID), zap.String("plan", planID), zap.Error(err))
		}
	}
	if err := s.qv2SaveCheckpoint(ctx, profileID, req.ScopeKey, qid, req.Index); err != nil {
		s.logger.Warn("quiz v2: checkpoint update failed", zap.String("profile", profileID), zap.Error(err))
	}

	srsDTO := qv2CardDTO(qid, nextCard, now, nextRefresh)
	if graduatedByStreak {
		srsDTO.NextLabel = fmt.Sprintf("连续答对 %d 次已掌握，不再推送", st.CleanStreak)
	}
	return &dto.QuizAnswerResp{
		QID:           qid,
		Correct:       correct,
		CorrectAnswer: q.Answer,
		UserState:     st,
		SRS:           srsDTO,
	}, nil
}

// qv2ScheduleFor dispatches one review to the scheduler the site is configured to run and
// returns the next card plus its trace. Version 1 is the emergency rollback: it keeps the
// pre-FSRS-5 flashback rules and the study-day scheduler, including the Low-First interval
// discount that FSRS-5 replaced with a plain ordering rule.
//
// qv2ScheduleFor 把一次复习分派给站点配置运行的调度器，并返回下一张卡片及其轨迹。版本 1 是
// 紧急回滚：它保留 FSRS-5 之前的回闪规则与学习日调度器，包括 FSRS-5 已改为纯排序规则的
// Low-First 间隔打折。
func (s *QuizV2Service) qv2ScheduleFor(profileID, qid string, card FSRSCard,
	q *qv2QuestionRow, grade, rating int, now, nextRefresh int64, prefs qv2SchedulePrefs,
	st dto.QuizUserStateDTO, isFlashback bool) (FSRSCard, ScheduleTraceV2) {

	if s.cfg.EffectiveQuizAlgoVersion() == 1 {
		next := qv2ScheduleV1(card, rating, st.LastCorrect, now, nextRefresh, st, isFlashback)
		return next, ScheduleTraceV2{
			TPlanned: lastIntervalDays(card),
			Days:     lastIntervalDays(next),
			H:        fsrs5H(grade),
			Factors:  []string{"v1 应急回滚调度"},
		}
	}
	return FSRSScheduleV2(profileID, qid, card, grade, fsrs5H(grade), now, nextRefresh,
		prefs.RTarget, q.Difficulty, isFlashback, prefs.FuzzEnabled)
}

// qv2ScheduleV1 is the rollback scheduler: the exact behaviour the site ran before FSRS-5, kept
// so `quiz-algo-version: 1` restores it without a rebuild.
//
// qv2ScheduleV1 是回滚调度器：站点在 FSRS-5 之前运行的确切行为，保留它使
// `quiz-algo-version: 1` 无需重新编译即可恢复。
func qv2ScheduleV1(card FSRSCard, rating int, correct bool, now, nextRefresh int64,
	st dto.QuizUserStateDTO, isFlashback bool) FSRSCard {

	if isFlashback {
		next := card
		if next.LastReviewAt <= 0 {
			next.LastReviewAt = now
		}
		if next.State == FSRSStateNew {
			next.State = FSRSStateRelearning
		}
		if next.Stability <= 0 {
			next.Stability = 0.2
		}
		if next.Difficulty <= 0 {
			next.Difficulty = 7.2
		}
		if correct && card.DueAt >= nextRefresh {
			// The v1 rule: a flashback never pulls a card forward, it only keeps it at the
			// boundary it already had.
			//
			// v1 的规则：回闪从不把卡片提前，只把它留在原本就有的边界上。
			return next
		}
		next.DueAt = nextRefresh
		return next
	}
	attempts := st.AttemptCount
	histAccuracy := 1.0
	if attempts > 0 {
		histAccuracy = float64(max(0, attempts-st.WrongCount)) / float64(attempts)
	}
	return FSRSScheduleForStudyDay(card, rating, now, nextRefresh, histAccuracy, attempts)
}

// qv2BumpDailyLog adds today's counts to a plan's log. The upsert adds rather than overwrites,
// so concurrent answers cannot lose one another's increments.
//
// qv2BumpDailyLog 把今日计数累加到计划的日志里。upsert 是相加而不是覆盖，
// 因此并发的作答不会互相吞掉对方的增量。
func (s *QuizV2Service) qv2BumpDailyLog(ctx context.Context, profileID, planID, dayYmd string,
	newInc, reviewInc, correctInc, wrongInc int) error {
	db, err := s.user()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx,
		`INSERT INTO quiz_plan_daily_logs
		   (profile_id, plan_id, day_ymd, new_done, review_done, correct_done, wrong_done)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(profile_id, plan_id, day_ymd) DO UPDATE SET
		   new_done = new_done + excluded.new_done,
		   review_done = review_done + excluded.review_done,
		   correct_done = correct_done + excluded.correct_done,
		   wrong_done = wrong_done + excluded.wrong_done`,
		profileID, planID, dayYmd, newInc, reviewInc, correctInc, wrongInc)
	return err
}

// qv2BumpProfileDailyStats records non-flashback attempt and correctness increments per study day.
//
// qv2BumpProfileDailyStats 按学习日累加非回闪提交的作答次数与正确次数，供近 7 天排行榜使用。
func (s *QuizV2Service) qv2BumpProfileDailyStats(ctx context.Context, profileID, dayYmd string, attemptsInc, correctInc int) error {
	db, err := s.user()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx,
		`INSERT INTO quiz_profile_daily_stats (profile_id, day_ymd, attempts, correct_count)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(profile_id, day_ymd) DO UPDATE SET
		   attempts = attempts + excluded.attempts,
		   correct_count = correct_count + excluded.correct_count`,
		profileID, dayYmd, attemptsInc, correctInc)
	return err
}

// ── Anti-cheat window and review log ──────────────────────────────────────────────────────

// The flag bits written to quiz_review_log.flags and rendered by qv2FlagsLabel.
//
// 写入 quiz_review_log.flags 并由 qv2FlagsLabel 渲染的位掩码。
const (
	qv2FlagFastAnswer       = 1  // answered faster than a human reads the stem / 比读完题干还快
	qv2FlagVeryFast         = 2  // answered faster than a human reads the question / 比读完题目还快
	qv2FlagAnomaly          = 4  // the 60-second window tripped / 60 秒窗口触发
	qv2FlagGraduationPaused = 8  // graduation suppressed because the window tripped / 因窗口触发而压制毕业
	qv2FlagClockMismatch    = 16 // elapsedMs contradicts the physical gap / elapsedMs 与物理间隔矛盾
	qv2FlagAdjustReplay     = 32 // this row replays an earlier review (AdjustSRS) / 此行重放了一次更早的复习
)

const (
	// qv2GuardWindowSeconds is the sliding window the anomaly counters live in.
	// qv2GuardWindowSeconds 是异常计数所在的滑动窗口。
	qv2GuardWindowSeconds int64 = 60
	// qv2GuardIdleSeconds is how long a session's window survives without an answer.
	// qv2GuardIdleSeconds 是一个会话的窗口在无作答情况下存活的时长。
	qv2GuardIdleSeconds int64 = 30 * 60
	// qv2GuardDirectMasterLimit and qv2GuardVeryFastLimit are the two trip wires: fifteen
	// "I already know this" clicks or ten sub-1.5-second answers inside one minute is not
	// studying, it is a script.
	//
	// qv2GuardDirectMasterLimit 与 qv2GuardVeryFastLimit 是两条绊线：一分钟内十五次
	// 「我已经会了」或十次一秒半以内的作答不是学习，是脚本。
	qv2GuardDirectMasterLimit = 15
	qv2GuardVeryFastLimit     = 10
	// qv2VeryFastMs and qv2FastAnswerMs are the two speed thresholds. Below 1.5s nothing has
	// been read; below 3s nothing has been recalled.
	//
	// qv2VeryFastMs 与 qv2FastAnswerMs 是两个速度阈值。一秒半以内什么都没读；三秒以内
	// 什么都没回忆。
	qv2VeryFastMs   int64 = 1500
	qv2FastAnswerMs int64 = 3000
	// qv2ClockSlackMs is how far a client's own elapsed time may exceed the physical gap
	// between two answers before the clock is called a liar.
	//
	// qv2ClockSlackMs 是客户端自报耗时可以超出两次作答物理间隔多少毫秒，超过就判定时钟在说谎。
	qv2ClockSlackMs int64 = 5000
)

// qv2SessionGuard is one profile-and-scope anti-cheat window. It is memory only: a restart must
// not be able to launder a paused session.
//
// qv2SessionGuard 是一个档案加范围的防作弊窗口。它只在内存里：重启不该能洗白一个已暂停的会话。
type qv2SessionGuard struct {
	windowStart  int64
	directMaster int
	veryFast     int
	paused       bool
	lastAnswerAt int64
	lastSeen     int64
}

// qv2GuardAnswer registers one answer in the profile's 60-second window and returns the flags it
// observed plus whether the session is paused.
//
// An elapsed time of zero means "not sent" (an older client, or a test): it is never counted as
// fast, because punishing a client for a field it does not know about would break every reader
// on an older build. Only an explicit 0 < elapsedMs < 1500 feeds the very-fast counter.
//
// qv2GuardAnswer 在档案的 60 秒窗口里登记一次作答，返回观察到的标记与会话是否已暂停。
//
// 耗时为 0 表示「未发送」（旧客户端或测试）：它绝不计为快速，因为惩罚一个不知道自己不认识的
// 字段的客户端会让旧版本上的每位读者都受罚。只有明确的 0 < elapsedMs < 1500 才计入极快计数。
func (s *QuizV2Service) qv2GuardAnswer(profileID, scopeKey string, now int64, grade int, elapsedMs int64) (int, bool) {
	key := profileID + ":" + scopeKey
	s.guardMu.Lock()
	defer s.guardMu.Unlock()
	if s.guards == nil {
		s.guards = make(map[string]*qv2SessionGuard, 16)
	}
	for k, g := range s.guards {
		if now-g.lastSeen > qv2GuardIdleSeconds {
			delete(s.guards, k)
		}
	}
	g := s.guards[key]
	if g == nil {
		g = &qv2SessionGuard{windowStart: now}
		s.guards[key] = g
	}

	flags := 0
	if elapsedMs > 0 {
		if elapsedMs < qv2FastAnswerMs {
			flags |= qv2FlagFastAnswer
		}
		if elapsedMs < qv2VeryFastMs {
			flags |= qv2FlagVeryFast
		}
		if g.lastAnswerAt > 0 && elapsedMs > (now-g.lastAnswerAt)*1000+qv2ClockSlackMs {
			flags |= qv2FlagClockMismatch
		}
	}

	if now-g.windowStart > qv2GuardWindowSeconds {
		g.windowStart = now
		g.directMaster = 0
		g.veryFast = 0
	}
	if grade == GradeMastered {
		g.directMaster++
	}
	if elapsedMs > 0 && elapsedMs < qv2VeryFastMs {
		g.veryFast++
	}
	if g.directMaster >= qv2GuardDirectMasterLimit || g.veryFast >= qv2GuardVeryFastLimit {
		g.paused = true
	}
	if g.paused {
		flags |= qv2FlagAnomaly
	}
	g.lastAnswerAt = now
	g.lastSeen = now
	return flags, g.paused
}

// qv2FlagsLabel renders a flag bitmask as the compact marker string the API returns.
//
// qv2FlagsLabel 把标记位掩码渲染成接口返回的紧凑标记串。
func qv2FlagsLabel(flags int) string {
	if flags == 0 {
		return ""
	}
	names := make([]string, 0, 6)
	for _, bit := range []struct {
		flag int
		name string
	}{
		{qv2FlagFastAnswer, "fast_answer"},
		{qv2FlagVeryFast, "very_fast"},
		{qv2FlagAnomaly, "anomaly"},
		{qv2FlagGraduationPaused, "graduation_paused"},
		{qv2FlagClockMismatch, "client_clock_mismatch"},
		{qv2FlagAdjustReplay, "adjust_replay"},
	} {
		if flags&bit.flag != 0 {
			names = append(names, bit.name)
		}
	}
	return strings.Join(names, ",")
}

// qv2ReviewLog is one row of quiz_review_log: the full before/after snapshot of a single review
// plus the state counters that review started from.
//
// The *Before copies of the state counters are what makes AdjustSRS a replay rather than a
// second review: a re-grade can restore the card and the streak the reader actually had before
// the answer it is replacing.
//
// qv2ReviewLog 是 quiz_review_log 的一行：一次复习的完整前后快照，外加该次复习起始时的状态计数。
//
// 状态计数的 *Before 副本正是让 AdjustSRS 成为重放而不是第二次复习的东西：重判可以恢复读者
// 在被替换的那次作答之前真正拥有的卡片与连击。
type qv2ReviewLog struct {
	ID                string
	ProfileID         string
	QID               string
	At                int64
	Source            string
	Grade             int
	IsFlashback       bool
	StateBefore       int
	StabilityBefore   float64
	DifficultyBefore  float64
	IntervalBefore    int
	RepsBefore        int
	LastReviewBefore  int64
	CleanStreakBefore int
	LastCleanAtBefore int64
	OverdueDays       int
	ElapsedDays       int
	EffectiveDays     int
	Retention         float64
	H                 float64
	StateAfter        int
	StabilityAfter    float64
	DifficultyAfter   float64
	IntervalAfter     int
	FuzzPct           float64
	ElapsedMs         int64
	Flags             int
	AlgoVer           int
}

// qv2AppendReviewLog writes one review-log row.
//
// qv2AppendReviewLog 写入一条复习日志。
func (s *QuizV2Service) qv2AppendReviewLog(ctx context.Context, profileID, qid string, l qv2ReviewLog) error {
	db, err := s.user()
	if err != nil {
		return err
	}
	if strings.TrimSpace(l.ID) == "" {
		l.ID = uuid.NewString()
	}
	_, err = db.ExecContext(ctx,
		`INSERT INTO quiz_review_log
		   (id, profile_id, qid, at, source, grade, is_flashback, state_before, stability_before,
		    difficulty_before, interval_before, reps_before, last_review_before,
		    clean_streak_before, last_clean_at_before, overdue_days, elapsed_days, effective_days,
		    retention, h, state_after, stability_after, difficulty_after, interval_after,
		    fuzz_pct, elapsed_ms, flags, algo_ver)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		l.ID, profileID, qid, l.At, l.Source, l.Grade, qv2BoolToInt(l.IsFlashback),
		l.StateBefore, l.StabilityBefore, l.DifficultyBefore, l.IntervalBefore, l.RepsBefore,
		l.LastReviewBefore, l.CleanStreakBefore, l.LastCleanAtBefore, l.OverdueDays,
		l.ElapsedDays, l.EffectiveDays, l.Retention, l.H, l.StateAfter, l.StabilityAfter,
		l.DifficultyAfter, l.IntervalAfter, l.FuzzPct, l.ElapsedMs, l.Flags, l.AlgoVer)
	return err
}

// qv2LogReview snapshots one graded review. A failure is logged and swallowed: the answer has
// already been written, and losing an audit row must never turn a successful submission into an
// error the reader sees.
//
// qv2LogReview 为一次判分复习拍快照。失败只记日志并吞掉：作答已经写入，丢一条审计行绝不该
// 把一次成功的提交变成读者看到的错误。
func (s *QuizV2Service) qv2LogReview(ctx context.Context, profileID, qid, source string,
	before, after FSRSCard, trace ScheduleTraceV2, grade int,
	cleanStreakBefore int, lastCleanAtBefore int64, elapsedMs int64, flags int) {

	row := qv2ReviewLog{
		ProfileID:         profileID,
		QID:               qid,
		At:                after.LastReviewAt,
		Source:            source,
		Grade:             grade,
		IsFlashback:       source == "flashback",
		StateBefore:       before.State,
		StabilityBefore:   before.Stability,
		DifficultyBefore:  before.Difficulty,
		IntervalBefore:    lastIntervalDays(before),
		RepsBefore:        before.Reps,
		LastReviewBefore:  before.LastReviewAt,
		CleanStreakBefore: cleanStreakBefore,
		LastCleanAtBefore: lastCleanAtBefore,
		OverdueDays:       after.OverdueDays,
		ElapsedDays:       trace.TActual,
		EffectiveDays:     trace.TEff,
		Retention:         trace.Retention,
		H:                 trace.H,
		StateAfter:        after.State,
		StabilityAfter:    after.Stability,
		DifficultyAfter:   after.Difficulty,
		IntervalAfter:     after.LastInterval,
		FuzzPct:           after.FuzzPct,
		ElapsedMs:         elapsedMs,
		Flags:             flags,
		AlgoVer:           after.AlgoVer,
	}
	if err := s.qv2AppendReviewLog(ctx, profileID, qid, row); err != nil {
		s.logger.Warn("quiz v2: review log write failed",
			zap.String("profile", profileID), zap.String("qid", qid), zap.Error(err))
	}
}

// qv2RecentReviewLogs reads the newest rows of one card's history.
//
// qv2RecentReviewLogs 读取一张卡片最新的若干条历史。
func (s *QuizV2Service) qv2RecentReviewLogs(ctx context.Context, profileID, qid string, limit int) ([]qv2ReviewLog, error) {
	limit = qv2ClampInt(limit, 1, 100)
	db, err := s.user()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx,
		`SELECT id, at, source, grade, is_flashback, state_before, stability_before,
		        difficulty_before, interval_before, reps_before, last_review_before,
		        clean_streak_before, last_clean_at_before, overdue_days, elapsed_days,
		        effective_days, retention, h, state_after, stability_after, difficulty_after,
		        interval_after, fuzz_pct, elapsed_ms, flags, algo_ver
		   FROM quiz_review_log WHERE profile_id = ? AND qid = ?
		  ORDER BY at DESC, rowid DESC LIMIT ?`, profileID, qid, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]qv2ReviewLog, 0, limit)
	for rows.Next() {
		var l qv2ReviewLog
		var flashback int
		if err := rows.Scan(&l.ID, &l.At, &l.Source, &l.Grade, &flashback, &l.StateBefore,
			&l.StabilityBefore, &l.DifficultyBefore, &l.IntervalBefore, &l.RepsBefore,
			&l.LastReviewBefore, &l.CleanStreakBefore, &l.LastCleanAtBefore, &l.OverdueDays,
			&l.ElapsedDays, &l.EffectiveDays, &l.Retention, &l.H, &l.StateAfter,
			&l.StabilityAfter, &l.DifficultyAfter, &l.IntervalAfter, &l.FuzzPct, &l.ElapsedMs,
			&l.Flags, &l.AlgoVer); err != nil {
			return nil, err
		}
		l.ProfileID = profileID
		l.QID = qid
		l.IsFlashback = flashback != 0
		out = append(out, l)
	}
	return out, rows.Err()
}

// qv2LastReplayableLog finds the most recent ordinary review of a card inside the replay
// window. Adjust rows and flashbacks are excluded: replaying a replay would compound, and a
// flashback never moved the schedule in the first place.
//
// qv2LastReplayableLog 在重放窗口内找到一张卡片最近一次普通复习。重判行与回闪被排除：
// 重放一次重放会复利，而回闪本来就没有移动过调度。
func (s *QuizV2Service) qv2LastReplayableLog(ctx context.Context, profileID, qid string, since int64) (*qv2ReviewLog, error) {
	db, err := s.user()
	if err != nil {
		return nil, err
	}
	var l qv2ReviewLog
	var flashback int
	err = db.QueryRowContext(ctx,
		`SELECT id, at, source, grade, is_flashback, state_before, stability_before,
		        difficulty_before, interval_before, reps_before, last_review_before,
		        clean_streak_before, last_clean_at_before, overdue_days, elapsed_days,
		        effective_days, retention, h, state_after, stability_after, difficulty_after,
		        interval_after, fuzz_pct, elapsed_ms, flags, algo_ver
		   FROM quiz_review_log
		  WHERE profile_id = ? AND qid = ? AND at >= ? AND source <> 'adjust' AND is_flashback = 0
		  ORDER BY at DESC, rowid DESC LIMIT 1`, profileID, qid, since).
		Scan(&l.ID, &l.At, &l.Source, &l.Grade, &flashback, &l.StateBefore,
			&l.StabilityBefore, &l.DifficultyBefore, &l.IntervalBefore, &l.RepsBefore,
			&l.LastReviewBefore, &l.CleanStreakBefore, &l.LastCleanAtBefore, &l.OverdueDays,
			&l.ElapsedDays, &l.EffectiveDays, &l.Retention, &l.H, &l.StateAfter,
			&l.StabilityAfter, &l.DifficultyAfter, &l.IntervalAfter, &l.FuzzPct, &l.ElapsedMs,
			&l.Flags, &l.AlgoVer)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	l.ProfileID = profileID
	l.QID = qid
	l.IsFlashback = flashback != 0
	return &l, nil
}

// qv2ReviewLogDTO converts a stored row to its wire form.
//
// qv2ReviewLogDTO 把存储行转成传输形态。
func qv2ReviewLogDTO(l qv2ReviewLog) dto.QuizReviewLogDTO {
	return dto.QuizReviewLogDTO{
		ID:               l.ID,
		At:               l.At,
		Source:           l.Source,
		Grade:            l.Grade,
		IsFlashback:      l.IsFlashback,
		StateBefore:      l.StateBefore,
		StabilityBefore:  qv2Round2(l.StabilityBefore),
		DifficultyBefore: qv2Round2(l.DifficultyBefore),
		IntervalBefore:   l.IntervalBefore,
		OverdueDays:      l.OverdueDays,
		ElapsedDays:      l.ElapsedDays,
		EffectiveDays:    l.EffectiveDays,
		Retention:        qv2Round2(l.Retention),
		H:                qv2Round2(l.H),
		StateAfter:       l.StateAfter,
		StabilityAfter:   qv2Round2(l.StabilityAfter),
		DifficultyAfter:  qv2Round2(l.DifficultyAfter),
		IntervalAfter:    l.IntervalAfter,
		FuzzPct:          qv2Round2(l.FuzzPct),
		ElapsedMs:        l.ElapsedMs,
		Flags:            qv2FlagsLabel(l.Flags),
		AlgoVer:          l.AlgoVer,
	}
}

// qv2GradeFromAction maps the workbench's four semantic buttons onto business grades, or 0
// when the action is not one of them. Action wins over Rating because it carries the reader's
// intent rather than a number the client derived itself.
//
// qv2GradeFromAction 把工作台的四个语义按钮映射到业务评分；不是这四个之一时返回 0。
// Action 优先于 Rating，因为它携带的是读者的意图，而不是客户端自己推导出的数字。
func qv2GradeFromAction(action string) int {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "master":
		return GradeMastered
	case "partial":
		return GradePartial
	case "guess":
		return GradeGuess
	case "easy":
		return GradeEasy
	}
	return 0
}

// AdjustSRS re-grades a card without answering the question again.
//
// Trap 3 is the whole reason this function is longer than it looks: a re-grade must *replace*
// the review it is correcting, not add a second one. If the card was reviewed in the last ten
// minutes, the pre-review snapshot is read back out of quiz_review_log and the new grade is
// scheduled from there — so the repetition count does not grow, the interval is computed from
// the interval that really preceded it, and a reader who clicks "actually I knew this" three
// times ends up exactly where one click would have left them.
//
// The four buttons map to grades: master → 6 (graduate), partial → 3, guess → 2, easy → 5.
// The legacy numeric Rating is still accepted and folded through qv2GradeFromRating.
//
// AdjustSRS 在不重新作答的情况下重判一张卡片。
//
// 陷阱 3 正是这个函数比看上去更长的全部原因：重判必须*替换*它正在纠正的那次复习，而不是
// 再加一次。若卡片在最近十分钟内被复习过，复习前的快照会从 quiz_review_log 读回，新的评分
// 从那里开始调度——因此重复次数不会增长，间隔由真正在它之前的那个间隔算出，而一个连点三次
// 「其实我会」的读者最终会落在只点一次的位置。
//
// 四个按钮映射到评分：master → 6（毕业）、partial → 3、guess → 2、easy → 5。
// 旧的数字 Rating 仍被接受，并经 qv2GradeFromRating 折算。
func (s *QuizV2Service) AdjustSRS(ctx context.Context, profileID string, req dto.QuizSRSAdjustReq) (*dto.QuizSRSCardDTO, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	qid := strings.TrimSpace(req.QID)
	if qid == "" {
		return nil, errors.New("quiz v2: qid required")
	}

	action := strings.ToLower(strings.TrimSpace(req.Action))
	grade := qv2GradeFromAction(action)
	if grade == 0 {
		if action != "" {
			return nil, fmt.Errorf("quiz v2: unknown action %q", req.Action)
		}
		if req.Rating < FSRSRatingAgain || req.Rating > FSRSRatingMastered {
			return nil, fmt.Errorf("quiz v2: rating must be 1..5, got %d", req.Rating)
		}
		grade = qv2GradeFromRating(req.Rating)
	}
	kind := "easy"
	switch grade {
	case GradeMastered:
		kind = "master"
	case GradeGuess:
		kind = "guess"
	case GradePartial:
		kind = "partial"
	case GradeAgain:
		kind = "again"
	}

	q, err := s.qv2BankQuestion(ctx, qid)
	if err != nil {
		return nil, err
	}
	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	now := time.Now().Unix()
	dayYmd, _, nextRefresh := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)

	card, err := s.qv2LoadCard(ctx, profileID, qid)
	if err != nil {
		return nil, err
	}
	st, err := s.qv2LoadState(ctx, profileID, qid)
	if err != nil {
		return nil, err
	}
	if card.DayYmd != dayYmd {
		card.DayReps = 0
		card.DayRecovered = 0
		card.DayFailed = 0
		card.DayYmd = dayYmd
	}

	baseClean, baseCleanAt := 0, int64(0)
	if st != nil {
		baseClean, baseCleanAt = st.CleanStreak, st.LastCleanAt
	}

	// Trap 3: rebuild the card as it was *before* the review being corrected.
	//
	// 陷阱 3：把卡片重建为被纠正的那次复习*之前*的样子。
	prevCard := card
	replayed := false
	if last, logErr := s.qv2LastReplayableLog(ctx, profileID, qid, now-600); logErr == nil && last != nil {
		prevCard = FSRSCard{
			State:        last.StateBefore,
			Stability:    last.StabilityBefore,
			Difficulty:   last.DifficultyBefore,
			Reps:         last.RepsBefore,
			LastReviewAt: last.LastReviewBefore,
			LastInterval: last.IntervalBefore,
			AlgoVer:      card.AlgoVer,
		}
		// The day counters and the lapse count are facts about the card, not scheduling
		// inputs, so they are carried over from the live row instead of being rewound.
		//
		// 按日计数与遗忘次数是关于卡片的事实，不是调度输入，因此从实时行带过而不是回退。
		prevCard.Lapses = card.Lapses
		prevCard.DayReps = card.DayReps
		prevCard.DayRecovered = card.DayRecovered
		prevCard.DayFailed = card.DayFailed
		prevCard.DayYmd = card.DayYmd
		baseClean, baseCleanAt = last.CleanStreakBefore, last.LastCleanAtBefore
		replayed = true
	}

	next, trace := FSRSScheduleV2(profileID, qid, prevCard, grade, fsrs5H(grade), now, nextRefresh,
		prefs.RTarget, q.Difficulty, false, prefs.FuzzEnabled)
	next.DayYmd = dayYmd
	next.Explain = trace.Factors

	flags := 0
	if replayed {
		flags |= qv2FlagAdjustReplay
	}
	if st == nil {
		st = &dto.QuizUserStateDTO{QID: qid, Status: QuizStatusUndone}
	}
	switch kind {
	case "master":
		st.DirectMasterCount++
		st.Status = QuizStatusMastered
		st.IsWrongBook = false
		st.GraduatedReason = "direct"
		next.GraduatedReason = "direct"
		if st.AttemptCount == 0 {
			st.AttemptCount = 1
			st.LastCorrect = true
		}
		// A direct mastery is exactly what a script would spam, so it feeds the same window a
		// submitted answer does.
		//
		// 直接掌握正是脚本会狂点的东西，因此它与提交的作答喂同一个窗口。
		windowFlags, paused := s.qv2GuardAnswer(profileID, "", now, GradeMastered, 0)
		flags |= windowFlags
		if paused {
			flags |= qv2FlagGraduationPaused
		}
	case "guess", "partial":
		if kind == "guess" {
			st.GuessedCount++
		} else {
			st.PartialCount++
		}
		st.StreakCorrect = 0
		st.Status = QuizStatusFuzzy
		st.IsWrongBook = true
		st.CleanStreak = 0
		st.LastCleanAt = 0
	case "again":
		st.StreakCorrect = 0
		st.Status = QuizStatusWrong
		st.IsWrongBook = true
		st.CleanStreak = 0
		st.LastCleanAt = 0
	default:
		st.Status = QuizStatusMastered
		st.IsWrongBook = false
	}
	st.UpdatedAt = now
	if err := s.qv2SaveState(ctx, profileID, *st); err != nil {
		return nil, err
	}
	if err := s.qv2SaveCard(ctx, profileID, qid, next); err != nil {
		return nil, err
	}
	if err := s.qv2AppendReviewLog(ctx, profileID, qid, qv2ReviewLog{
		ProfileID:         profileID,
		QID:               qid,
		At:                now,
		Source:            "adjust",
		Grade:             grade,
		StateBefore:       prevCard.State,
		StabilityBefore:   prevCard.Stability,
		DifficultyBefore:  prevCard.Difficulty,
		IntervalBefore:    lastIntervalDays(prevCard),
		RepsBefore:        prevCard.Reps,
		LastReviewBefore:  prevCard.LastReviewAt,
		CleanStreakBefore: baseClean,
		LastCleanAtBefore: baseCleanAt,
		OverdueDays:       next.OverdueDays,
		ElapsedDays:       trace.TActual,
		EffectiveDays:     trace.TEff,
		Retention:         trace.Retention,
		H:                 trace.H,
		StateAfter:        next.State,
		StabilityAfter:    next.Stability,
		DifficultyAfter:   next.Difficulty,
		IntervalAfter:     next.LastInterval,
		FuzzPct:           next.FuzzPct,
		Flags:             flags,
		AlgoVer:           next.AlgoVer,
	}); err != nil {
		s.logger.Warn("quiz v2: adjust review log write failed",
			zap.String("profile", profileID), zap.String("qid", qid), zap.Error(err))
	}
	return qv2CardDTO(qid, next, now, nextRefresh), nil
}

// UpdateMeta edits the flags and the note of one question. Pointers mean "leave it alone" when
// nil, which is what lets the favourite button and the note box save independently.
//
// UpdateMeta 编辑一道题的标记与笔记。指针为 nil 表示「不要动」，
// 这正是收藏按钮与笔记框能各自独立保存的原因。
func (s *QuizV2Service) UpdateMeta(ctx context.Context, profileID string, req dto.QuizMetaReq) (*dto.QuizUserStateDTO, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	qid := strings.TrimSpace(req.QID)
	if qid == "" {
		return nil, errors.New("quiz v2: qid required")
	}
	st, err := s.qv2LoadState(ctx, profileID, qid)
	if err != nil {
		return nil, err
	}
	if st == nil {
		st = &dto.QuizUserStateDTO{QID: qid, Status: QuizStatusUndone}
	}
	if req.IsFavorite != nil {
		st.IsFavorite = *req.IsFavorite
	}
	if req.IsWrongBook != nil {
		st.IsWrongBook = *req.IsWrongBook
	}
	if req.NoteText != nil {
		st.NoteText = *req.NoteText
	}
	st.UpdatedAt = time.Now().Unix()
	if err := s.qv2SaveState(ctx, profileID, *st); err != nil {
		return nil, err
	}
	return st, nil
}

// qv2DefaultPrefs is what a reader gets before touching any setting.
//
// MasterStreakAfterWrong is 4 for every account: the product decision is that four clean
// reviews in a row is the point where a question has earned its retirement. PrefsVersion 2 is
// what marks this blob as already carrying the scheduling keys, so the one-shot migration below
// never runs twice.
//
// qv2DefaultPrefs 是读者在动过任何设置之前得到的偏好。
//
// MasterStreakAfterWrong 对所有账号都是 4：产品决定是连续四次干净的复习才算一道题挣到了退役。
// PrefsVersion 2 标记这份块已经带有调度键，使下面的一次性迁移永远不会跑第二次。
func qv2DefaultPrefs() dto.QuizUserPrefs {
	on := true
	return dto.QuizUserPrefs{
		AutoNext:               true,
		ShuffleOptions:         false,
		FontSize:               "md",
		ReciteDefault:          false,
		MasterStreakAfterWrong: 4,
		Timezone:               qv2DefaultTimezone,
		RTarget:                0.90,
		FuzzEnabled:            &on,
		ShuffleFlashback:       &on,
		PrefsVersion:           2,
	}
}

const (
	// qv2DefaultTimezone is the product default study-day zone.
	//
	// qv2DefaultTimezone 是学习日的产品默认时区。
	qv2DefaultTimezone = "Asia/Shanghai"
	// qv2PrefsVersion is the preference schema this build writes. A blob below it is migrated
	// once, on read, so an account created by an older build gains the scheduling keys without
	// an operator running anything.
	//
	// qv2PrefsVersion 是本版本写入的偏好结构版本。低于它的块会在读取时迁移一次，因此旧版本
	// 创建的账号会自行获得调度键，运维无需做任何事。
	qv2PrefsVersion = 2
)

// qv2NormalizeTimezone resolves a zone name to one the tzdb knows, falling back to the product
// default. An empty name is the default, not an error: a client that has never sent the field
// must not be punished for it.
//
// qv2NormalizeTimezone 把时区名解析成 tzdb 认识的名字，回退到产品默认值。空名字即默认值，
// 不是错误：从未发过这个字段的客户端不该因此受罚。
func qv2NormalizeTimezone(tz string) string {
	name := strings.TrimSpace(tz)
	if name == "" {
		return qv2DefaultTimezone
	}
	if _, err := time.LoadLocation(name); err != nil {
		return qv2DefaultTimezone
	}
	return name
}

// qv2SanitizeNickname makes a leaderboard nickname safe to store and to render: control
// characters (newlines included) are dropped, the edges are trimmed, and the result is capped at
// 16 runes so one profile cannot push every other row off the board.
//
// qv2SanitizeNickname 使排行榜昵称可以安全存储与渲染：控制字符（含换行）被丢弃、首尾空白被去掉，
// 并按 rune 限制在 16 个字符以内，以免一个档案把其他行挤出榜单。
func qv2SanitizeNickname(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, raw)
	cleaned = strings.TrimSpace(cleaned)
	if utf8.RuneCountInString(cleaned) > 16 {
		cleaned = string([]rune(cleaned)[:16])
	}
	return cleaned
}

// SavePrefs stores the preference blob. Unknown fields are preserved because the whole JSON is
// replaced with what the client sent, which is what a settings panel expects.
//
// The scheduling keys are validated here rather than on read: a target retention outside
// 0.80..0.95 or a zone the tzdb does not know is a client bug that must be corrected once, at
// the door, instead of being re-interpreted on every answer.
//
// SavePrefs 保存偏好块。未知字段会随客户端发来的整份 JSON 一起替换，这正是设置面板的预期行为。
//
// 调度键在写入时而不是读取时校验：区间外的目标保持率或 tzdb 不认识的时区是客户端的 bug，
// 必须在门口改正一次，而不是在每次作答时重新解释。
func (s *QuizV2Service) SavePrefs(ctx context.Context, profileID string, prefs dto.QuizUserPrefs) error {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return errors.New("quiz v2: profile id required")
	}
	if strings.TrimSpace(prefs.FontSize) == "" {
		prefs.FontSize = "md"
	}
	if prefs.RefreshHour != nil {
		rh := qv2ClampInt(*prefs.RefreshHour, 0, 6)
		prefs.RefreshHour = &rh
	}
	if prefs.MasterStreakAfterWrong != 0 {
		prefs.MasterStreakAfterWrong = qv2ClampInt(prefs.MasterStreakAfterWrong, 2, 10)
	}
	if prefs.RTarget != 0 {
		// The write path clamps instead of defaulting: a client that asked for 0.99 meant
		// "as strict as allowed", not "use the default".
		//
		// 写路径夹取而不是回退默认：客户端要 0.99 的意思是「尽可能严格」，不是「用默认值」。
		prefs.RTarget = fsrsClamp(prefs.RTarget, 0.80, 0.95)
	}
	prefs.Timezone = qv2NormalizeTimezone(prefs.Timezone)
	if prefs.PrefsVersion < qv2PrefsVersion {
		prefs.PrefsVersion = qv2PrefsVersion
	}
	prefs.Nickname = qv2SanitizeNickname(prefs.Nickname)
	return s.qv2StorePrefs(ctx, profileID, prefs)
}

// qv2StorePrefs writes the blob without validating it. It exists so the read path can migrate a
// legacy blob with exactly the same statement the write path uses.
//
// qv2StorePrefs 不做校验地写入偏好块。它的存在是为了让读路径用与写路径完全相同的语句
// 迁移一个旧块。
func (s *QuizV2Service) qv2StorePrefs(ctx context.Context, profileID string, prefs dto.QuizUserPrefs) error {
	raw, err := json.Marshal(prefs)
	if err != nil {
		return err
	}
	db, err := s.user()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx,
		`INSERT INTO quiz_user_prefs (profile_id, prefs_json, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(profile_id) DO UPDATE SET
		   prefs_json = excluded.prefs_json,
		   updated_at = excluded.updated_at`,
		profileID, string(raw), time.Now().Unix())
	return err
}

// qv2LoadPrefs reads the preference blob, filling missing fields with the defaults so a blob
// written by an older build still yields a complete struct.
//
// A blob with prefsVersion 0 predates the scheduling keys entirely: it is migrated once — the
// streak threshold becomes 4, the zone/target/fuzz/shuffle keys are filled in, the version is
// bumped — and written back. Everything the reader had actually chosen (nickname, refresh hour,
// active plan, option shuffling, auto-next, font size, recitation default) is carried through
// untouched, which is the whole point of doing this as a read-time migration.
//
// qv2LoadPrefs 读取偏好块，缺失字段用默认值补齐，使旧版本写下的块仍得到完整结构体。
//
// prefsVersion 为 0 的块完全早于调度键：它被迁移一次——连对阈值改为 4、补齐时区/目标/抖动/
// 穿插键、提升版本号——然后写回。读者真正选过的一切（昵称、刷新小时、当前计划、选项乱序、
// 自动下一题、字号、背诵默认）都原样带过，这正是把这件事做成读取时迁移的全部意义。
func (s *QuizV2Service) qv2LoadPrefs(ctx context.Context, profileID string) (dto.QuizUserPrefs, error) {
	prefs := qv2DefaultPrefs()
	db, err := s.user()
	if err != nil {
		return prefs, err
	}
	var raw string
	err = db.QueryRowContext(ctx, `SELECT prefs_json FROM quiz_user_prefs WHERE profile_id = ?`, profileID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return prefs, nil
	}
	if err != nil {
		return prefs, err
	}
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &prefs)
	}
	// The version must be read from the blob itself: prefs is pre-filled with the current
	// defaults, so a missing key would otherwise look like an already-migrated blob.
	//
	// 版本必须从块本身读出：prefs 已预填当前默认值，否则缺失的键会看起来像已经迁移过的块。
	var versionProbe struct {
		PrefsVersion int `json:"prefsVersion"`
	}
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &versionProbe)
	}
	migrated := versionProbe.PrefsVersion < qv2PrefsVersion
	if migrated {
		prefs.MasterStreakAfterWrong = 4
	}
	if strings.TrimSpace(prefs.FontSize) == "" {
		prefs.FontSize = "md"
	}
	if prefs.RefreshHour != nil {
		rh := qv2ClampInt(*prefs.RefreshHour, 0, 6)
		prefs.RefreshHour = &rh
	}
	if prefs.MasterStreakAfterWrong <= 0 {
		prefs.MasterStreakAfterWrong = 4
	} else {
		prefs.MasterStreakAfterWrong = qv2ClampInt(prefs.MasterStreakAfterWrong, 2, 10)
	}
	if prefs.RTarget <= 0 {
		prefs.RTarget = 0.90
	} else {
		prefs.RTarget = fsrsClamp(prefs.RTarget, 0.80, 0.95)
	}
	prefs.Timezone = qv2NormalizeTimezone(prefs.Timezone)
	if prefs.FuzzEnabled == nil {
		on := true
		prefs.FuzzEnabled = &on
	}
	if prefs.ShuffleFlashback == nil {
		on := true
		prefs.ShuffleFlashback = &on
	}
	if prefs.PrefsVersion < qv2PrefsVersion {
		prefs.PrefsVersion = qv2PrefsVersion
	}
	if migrated {
		if err := s.qv2StorePrefs(ctx, profileID, prefs); err != nil {
			s.logger.Warn("quiz v2: preference migration write failed",
				zap.String("profile", profileID), zap.Error(err))
		}
	}
	return prefs, nil
}

// qv2SchedulePrefs is the scheduling half of a profile's preferences, resolved once per request
// so that one answer never reads two different values of the same setting.
//
// qv2SchedulePrefs 是一个档案偏好里与调度有关的那一半，每请求解析一次，使一次作答不会读到
// 同一个设置的两个不同值。
type qv2SchedulePrefs struct {
	RefreshHour      int
	MasterStreak     int
	RTarget          float64
	FuzzEnabled      bool
	ShuffleFlashback bool
	Timezone         string
}

// qv2ProfileSchedulePrefs resolves every scheduling preference: the study-day refresh hour, the
// graduation streak, the target retention, whether intervals are fuzzed, whether old questions
// are interleaved, and the zone the study day is measured in.
//
// qv2ProfileSchedulePrefs 读取全部调度偏好：学习日刷新小时、毕业连对阈值、目标保持率、
// 是否对间隔抖动、是否穿插旧题，以及度量学习日的时区。
func (s *QuizV2Service) qv2ProfileSchedulePrefs(ctx context.Context, profileID string) qv2SchedulePrefs {
	out := qv2SchedulePrefs{
		RefreshHour:      2,
		MasterStreak:     4,
		RTarget:          0.90,
		FuzzEnabled:      true,
		ShuffleFlashback: true,
		Timezone:         qv2DefaultTimezone,
	}
	prefs, err := s.qv2LoadPrefs(ctx, profileID)
	if err != nil {
		return out
	}
	if prefs.RefreshHour != nil {
		out.RefreshHour = qv2ClampInt(*prefs.RefreshHour, 0, 6)
	}
	if prefs.MasterStreakAfterWrong != 0 {
		out.MasterStreak = qv2ClampInt(prefs.MasterStreakAfterWrong, 2, 10)
	}
	out.RTarget = fsrs5ClampRTarget(prefs.RTarget)
	out.FuzzEnabled = prefs.FuzzEnabled == nil || *prefs.FuzzEnabled
	out.ShuffleFlashback = prefs.ShuffleFlashback == nil || *prefs.ShuffleFlashback
	out.Timezone = qv2NormalizeTimezone(prefs.Timezone)
	return out
}

// StudyDayYmd returns the profile's active study-day YYYY-MM-DD key under its refreshHour and
// timezone settings.
//
// StudyDayYmd 按账号的刷新小时与时区设置返回当前所属学习日（YYYY-MM-DD）。
func (s *QuizV2Service) StudyDayYmd(ctx context.Context, profileID string) string {
	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	dayYmd, _, _ := qv2StudyDayBoundsInTZ(time.Now().Unix(), prefs.RefreshHour, prefs.Timezone)
	return dayYmd
}

// ── Plans ────────────────────────────────────────────────────────────────────────────────

// qv2PlanRow is the stored form of a plan.
//
// qv2PlanRow 是计划的存储形态。
type qv2PlanRow struct {
	PlanID       string
	Name         string
	ScopeJSON    string
	QModesJSON   string
	TypeStrsJSON string
	DailyNew     int
	DailyReview  int
	SkipTomorrow int
	IsActive     int
	CreatedAt    int64
	UpdatedAt    int64
}

// qv2PlanDTO converts the stored row to the wire form, parsing the three JSON columns
// defensively: a hand-edited database must not break the plan list.
//
// qv2PlanDTO 把存储行转成传输形态，防御性解析三个 JSON 列：手工改过的数据库不该让计划列表崩掉。
func (r qv2PlanRow) qv2PlanDTO() dto.QuizPlanDTO {
	out := dto.QuizPlanDTO{
		PlanID:                   r.PlanID,
		Name:                     r.Name,
		Scope:                    dto.QuizPlanScope{Banks: []string{}, Subjects: []string{}, Chapters: []string{}},
		QModes:                   []int{},
		TypeStrs:                 []string{},
		DailyNew:                 r.DailyNew,
		DailyReview:              r.DailyReview,
		SkipTomorrowOnFirstRight: r.SkipTomorrow != 0,
		IsActive:                 r.IsActive != 0,
		CreatedAt:                r.CreatedAt,
		UpdatedAt:                r.UpdatedAt,
	}
	if strings.TrimSpace(r.ScopeJSON) != "" {
		_ = json.Unmarshal([]byte(r.ScopeJSON), &out.Scope)
	}
	if out.Scope.Banks == nil {
		out.Scope.Banks = []string{}
	}
	if out.Scope.Subjects == nil {
		out.Scope.Subjects = []string{}
	}
	if out.Scope.Chapters == nil {
		out.Scope.Chapters = []string{}
	}
	if strings.TrimSpace(r.QModesJSON) != "" {
		_ = json.Unmarshal([]byte(r.QModesJSON), &out.QModes)
	}
	if out.QModes == nil {
		out.QModes = []int{}
	}
	if strings.TrimSpace(r.TypeStrsJSON) != "" {
		_ = json.Unmarshal([]byte(r.TypeStrsJSON), &out.TypeStrs)
	}
	if out.TypeStrs == nil {
		out.TypeStrs = []string{}
	}
	return out
}

// qv2LoadPlanRows reads every plan of a profile, active first and then newest, which is the
// order the plan switcher shows.
//
// qv2LoadPlanRows 读取一个档案的全部计划，当前计划在前、其余按新到旧，正是计划切换器的展示顺序。
func (s *QuizV2Service) qv2LoadPlanRows(ctx context.Context, profileID string) ([]qv2PlanRow, error) {
	db, err := s.user()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx,
		`SELECT plan_id, name, scope_json, q_modes_json, type_strs_json, daily_new, daily_review,
		        COALESCE(skip_tomorrow, 1), is_active, created_at, updated_at
		   FROM quiz_plans WHERE profile_id = ?
		  ORDER BY is_active DESC, updated_at DESC, plan_id`, profileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]qv2PlanRow, 0, 8)
	for rows.Next() {
		var r qv2PlanRow
		if err := rows.Scan(&r.PlanID, &r.Name, &r.ScopeJSON, &r.QModesJSON, &r.TypeStrsJSON,
			&r.DailyNew, &r.DailyReview, &r.SkipTomorrow, &r.IsActive, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// qv2LoadPlanRow reads one plan, returning nil when it does not exist for this profile. The
// profile is part of the WHERE clause, so a plan id from another profile simply does not exist.
//
// qv2LoadPlanRow 读取一个计划，不属于本档案时返回 nil。profile 在 WHERE 里，
// 因此别的档案的计划 id 在这里就是不存在。
func (s *QuizV2Service) qv2LoadPlanRow(ctx context.Context, profileID, planID string) (*qv2PlanRow, error) {
	planID = strings.TrimSpace(planID)
	if planID == "" {
		return nil, nil
	}
	db, err := s.user()
	if err != nil {
		return nil, err
	}
	var r qv2PlanRow
	err = db.QueryRowContext(ctx,
		`SELECT plan_id, name, scope_json, q_modes_json, type_strs_json, daily_new, daily_review,
		        COALESCE(skip_tomorrow, 1), is_active, created_at, updated_at
		   FROM quiz_plans WHERE profile_id = ? AND plan_id = ?`, profileID, planID).
		Scan(&r.PlanID, &r.Name, &r.ScopeJSON, &r.QModesJSON, &r.TypeStrsJSON, &r.DailyNew,
			&r.DailyReview, &r.SkipTomorrow, &r.IsActive, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// qv2PlanSkipTomorrow resolves whether the linked plan (or the profile's active plan when
// planID is empty) skips tomorrow's review on first-learn correct answers.
//
// qv2PlanSkipTomorrow 查询关联计划（未传 planID 时查当前活跃计划）是否开启了首学做对跳过明日复习。
func (s *QuizV2Service) qv2PlanSkipTomorrow(ctx context.Context, profileID, planID string) bool {
	if planID = strings.TrimSpace(planID); planID != "" {
		if row, err := s.qv2LoadPlanRow(ctx, profileID, planID); err == nil && row != nil {
			return row.SkipTomorrow != 0
		}
	}
	db, err := s.user()
	if err != nil {
		return false
	}
	var skip int
	if err := db.QueryRowContext(ctx,
		`SELECT COALESCE(skip_tomorrow, 1) FROM quiz_plans WHERE profile_id = ? AND is_active = 1 LIMIT 1`,
		profileID).Scan(&skip); err != nil {
		return false
	}
	return skip != 0
}

// qv2PlanScopeQIDs returns the ordered qids a plan covers.
//
// qv2PlanScopeQIDs 返回一个计划覆盖的有序 qid。
func (s *QuizV2Service) qv2PlanScopeQIDs(ctx context.Context, plan dto.QuizPlanDTO) ([]string, error) {
	bankDB, idx, err := s.bankAndIndex()
	if err != nil {
		return nil, err
	}
	w := &qv2Where{}
	qv2ApplyScope(w, "", plan.Scope, idx)
	qv2ApplyModes(w, plan.QModes, plan.TypeStrs)
	return qv2CandidateQIDs(ctx, bankDB, w)
}

// qv2TodayLog reads today's counters for one plan using the given study-day refreshHour.
//
// qv2TodayLog 按指定学习日刷新小时读取一个计划今日的计数。
func (s *QuizV2Service) qv2TodayLog(ctx context.Context, profileID, planID string, now int64, refreshHour int) (newDone, reviewDone, correctDone, wrongDone int, err error) {
	db, err := s.user()
	if err != nil {
		return 0, 0, 0, 0, err
	}
	dayYmd, _, _ := qv2StudyDayBounds(now, refreshHour)
	err = db.QueryRowContext(ctx,
		`SELECT COALESCE(new_done, 0), COALESCE(review_done, 0), COALESCE(correct_done, 0),
		        COALESCE(wrong_done, 0)
		   FROM quiz_plan_daily_logs WHERE profile_id = ? AND plan_id = ? AND day_ymd = ?`,
		profileID, planID, dayYmd).
		Scan(&newDone, &reviewDone, &correctDone, &wrongDone)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, 0, 0, nil
	}
	return newDone, reviewDone, correctDone, wrongDone, err
}

func qv2CardRetention(card FSRSCard, now int64) float64 {
	if card.LastReviewAt <= 0 {
		return 0
	}
	elapsedDays := float64(now-card.LastReviewAt) / float64(fsrsDaySeconds)
	if elapsedDays < 0 {
		elapsedDays = 0
	}
	return math.Exp(math.Log(0.9) * elapsedDays / math.Max(card.Stability, fsrsMinStability))
}

// qv2SortDueQIDs ranks due review cards Low-First: lowest historical accuracy first (unattempted
// questions last), then lowest retention R, then earliest due_at, then qid.
//
// qv2SortDueQIDs 按 Low-First 对到期复习卡排序：历史正确率越低越优先（无尝试记录排最后），
// 其次按记忆保持度 R 升序，再按 due_at 与 qid 升序。
func qv2SortDueQIDs(due []string, snap *qv2UserSnapshot, now int64) {
	sort.SliceStable(due, func(i, j int) bool {
		qi, qj := due[i], due[j]
		si := snap.states[qi]
		sj := snap.states[qj]
		hasI := si.Attempts > 0
		hasJ := sj.Attempts > 0
		if hasI != hasJ {
			return hasI
		}
		if hasI && hasJ {
			accI := float64(max(0, si.Attempts-si.WrongCount)) / float64(max(1, si.Attempts))
			accJ := float64(max(0, sj.Attempts-sj.WrongCount)) / float64(max(1, sj.Attempts))
			if accI != accJ {
				return accI < accJ
			}
		}
		ci := snap.cardMap[qi]
		cj := snap.cardMap[qj]
		rI := qv2CardRetention(ci, now)
		rJ := qv2CardRetention(cj, now)
		if rI != rJ {
			return rI < rJ
		}
		if ci.DueAt != cj.DueAt {
			return ci.DueAt < cj.DueAt
		}
		return qi < qj
	})
}

func (s *QuizV2Service) qv2DeferDueCards(ctx context.Context, profileID string, qids []string, nextRefresh int64) error {
	if len(qids) == 0 {
		return nil
	}
	db, err := s.user()
	if err != nil {
		return err
	}
	for _, chunk := range qv2Chunks(qids, qv2ChunkSize) {
		q := `UPDATE quiz_srs_cards SET due_at = ? WHERE profile_id = ? AND qid IN ` + qv2In(len(chunk))
		args := append([]any{nextRefresh, profileID}, qv2AnyStrings(chunk)...)
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			return err
		}
	}
	return nil
}

// qv2PlanStats fills in a plan's live progress against a snapshot taken once per request.
//
// It is a read: it never moves a due date. Overflow is reported through OverflowDueCount and
// only POST /defer (DeferPlanOverflow) actually pushes cards to tomorrow, so a GET can be
// retried, cached or issued by two tabs at once without changing what the reader will see.
//
// qv2PlanStats 用每请求取一次的快照填充计划的实时进度。
//
// 它是只读的：从不移动到期日。溢出通过 OverflowDueCount 报告，只有 POST /defer
// （DeferPlanOverflow）才真正把卡片推到明天，因此一个 GET 可以被重试、缓存或由两个标签页
// 同时发出，而不会改变读者将看到的东西。
func (s *QuizV2Service) qv2PlanStats(ctx context.Context, profileID string, row qv2PlanRow,
	snap *qv2UserSnapshot) (dto.QuizPlanDTO, error) {
	return s.qv2PlanStatsInternal(ctx, profileID, row, snap, false)
}

// qv2PlanStatsInternal computes a plan's counters. deferOverflow is only true for the one caller
// that has been asked to move the backlog (DeferPlanOverflow); every read path passes false.
//
// qv2PlanStatsInternal 计算一个计划的计数。deferOverflow 只对被要求移动积压的那一个调用方
// （DeferPlanOverflow）为真；每条读取路径都传 false。
func (s *QuizV2Service) qv2PlanStatsInternal(ctx context.Context, profileID string, row qv2PlanRow,
	snap *qv2UserSnapshot, deferOverflow bool) (dto.QuizPlanDTO, error) {

	out := row.qv2PlanDTO()
	scopeQIDs, err := s.qv2PlanScopeQIDs(ctx, out)
	if err != nil {
		return out, err
	}
	out.TotalInScope = len(scopeQIDs)

	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	now := time.Now().Unix()
	_, _, nextRefresh := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)

	unlearned := 0
	dueInScope := make([]string, 0, 32)
	for _, qid := range scopeQIDs {
		if st, ok := snap.states[qid]; ok && st.Attempts > 0 {
			out.LearnedCount++
		}
		if _, ok := snap.cards[qid]; !ok {
			unlearned++
		}
		if _, ok := snap.due[qid]; ok {
			dueInScope = append(dueInScope, qid)
		}
	}
	newDone, reviewDone, correctDone, wrongDone, err := s.qv2TodayLog(ctx, profileID, row.PlanID, now, prefs.RefreshHour)
	if err != nil {
		return out, err
	}
	out.TodayNewDone = newDone
	out.TodayReviewDone = reviewDone
	out.TodayCorrect = correctDone
	out.TodayWrong = wrongDone

	// TotalDueInScope is the whole backlog, before the daily quota truncates it. It is what lets
	// the home screen say "还有 37 张顺延到明天" instead of hiding it.
	//
	// TotalDueInScope 是每日配额截断之前的全部积压。正是它让首页能说「还有 37 张顺延到明天」，
	// 而不是把积压藏起来。
	out.TotalDueInScope = len(dueInScope)

	// A plan with DailyReview <= 0 means "no limit": the reader asked for everything that is due,
	// so nothing is overflow and nothing is deferred.
	//
	// DailyReview <= 0 的计划表示「不限」：读者要的是全部到期的题，因此没有溢出，也没有顺延。
	remReview := len(dueInScope)
	if row.DailyReview > 0 {
		remReview = max(0, row.DailyReview-reviewDone)
	}
	if len(dueInScope) > remReview {
		qv2SortDueQIDs(dueInScope, snap, now)
		overflow := dueInScope[remReview:]
		out.OverflowDueCount = len(overflow)
		if deferOverflow {
			if err := s.qv2DeferDueCards(ctx, profileID, overflow, nextRefresh); err != nil {
				return out, err
			}
			for _, qid := range overflow {
				delete(snap.due, qid)
				if c, ok := snap.cardMap[qid]; ok {
					c.DueAt = nextRefresh
					snap.cardMap[qid] = c
				}
			}
		}
		dueInScope = dueInScope[:remReview]
	}
	out.DueCount = len(dueInScope)
	out.TodayRemNew = qv2ClampInt(row.DailyNew-newDone, 0, unlearned)
	out.TodayRemReview = qv2ClampInt(remReview, 0, out.DueCount)
	return out, nil
}

// ListPlans returns every plan with its progress.
//
// ListPlans 返回全部计划及其进度。
func (s *QuizV2Service) ListPlans(ctx context.Context, profileID string) ([]dto.QuizPlanDTO, error) {
	rows, err := s.qv2LoadPlanRows(ctx, profileID)
	if err != nil {
		return nil, err
	}
	out := make([]dto.QuizPlanDTO, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	snap, err := s.qv2LoadSnapshot(ctx, profileID)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		// Listing plans is a read: an overflow is reported, never pushed. The reader decides
		// with POST /defer, which is the only call that moves a due date.
		//
		// 列出计划是读取：溢出只被报告，从不被推走。读者用 POST /defer 做决定，它是唯一
		// 会移动到期日的调用。
		d, err := s.qv2PlanStatsInternal(ctx, profileID, row, snap, false)
		if err != nil {
			// A plan whose scope cannot be counted (bank replaced, table missing) is still a
			// plan the reader can edit; report it with zero progress rather than failing the list.
			//
			// 范围数不出来的计划（题库被替换、表缺失）仍是读者可以编辑的计划；
			// 以零进度报告它，而不是让整个列表失败。
			s.logger.Warn("quiz v2: plan stats failed", zap.String("plan", row.PlanID), zap.Error(err))
			d = row.qv2PlanDTO()
		}
		out = append(out, d)
	}
	return out, nil
}

// UpsertPlan creates or updates a plan and optionally makes it active.
//
// UpsertPlan 新建或更新一个计划，并可把它设为当前计划。
func (s *QuizV2Service) UpsertPlan(ctx context.Context, profileID string, req dto.QuizPlanUpsertReq) (*dto.QuizPlanDTO, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "未命名计划"
	}
	scope := dto.QuizPlanScope{
		Banks:    qv2TrimList(req.Scope.Banks),
		Subjects: qv2TrimList(req.Scope.Subjects),
		Chapters: qv2TrimList(req.Scope.Chapters),
	}
	qModes := req.QModes
	if qModes == nil {
		qModes = []int{}
	}
	typeStrs := qv2TrimList(req.TypeStrs)
	if typeStrs == nil {
		typeStrs = []string{}
	}
	dailyNew := req.DailyNew
	dailyReview := req.DailyReview
	if dailyNew <= 0 && dailyReview <= 0 {
		dailyNew, dailyReview = 20, 60
	}
	dailyNew = qv2ClampInt(dailyNew, 0, 500)
	dailyReview = qv2ClampInt(dailyReview, 0, 1000)

	scopeJSON, _ := json.Marshal(scope)
	modesJSON, _ := json.Marshal(qModes)
	typesJSON, _ := json.Marshal(typeStrs)

	now := time.Now().Unix()
	planID := strings.TrimSpace(req.PlanID)
	db, err := s.user()
	if err != nil {
		return nil, err
	}
	createdAt := now
	skipTomorrow := true
	if planID == "" {
		planID = uuid.NewString()
	} else if existing, err := s.qv2LoadPlanRow(ctx, profileID, planID); err != nil {
		return nil, err
	} else if existing != nil {
		createdAt = existing.CreatedAt
		skipTomorrow = existing.SkipTomorrow != 0
	}
	if req.SkipTomorrowOnFirstRight != nil {
		skipTomorrow = *req.SkipTomorrowOnFirstRight
	}

	if _, err := db.ExecContext(ctx,
		`INSERT INTO quiz_plans
		   (plan_id, profile_id, name, scope_json, q_modes_json, type_strs_json, daily_new,
		    daily_review, skip_tomorrow, is_active, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)
		 ON CONFLICT(plan_id) DO UPDATE SET
		   name = excluded.name,
		   scope_json = excluded.scope_json,
		   q_modes_json = excluded.q_modes_json,
		   type_strs_json = excluded.type_strs_json,
		   daily_new = excluded.daily_new,
		   daily_review = excluded.daily_review,
		   skip_tomorrow = excluded.skip_tomorrow,
		   updated_at = excluded.updated_at
		 WHERE quiz_plans.profile_id = excluded.profile_id`,
		planID, profileID, name, string(scopeJSON), string(modesJSON), string(typesJSON),
		dailyNew, dailyReview, qv2BoolToInt(skipTomorrow), createdAt, now); err != nil {
		return nil, err
	}

	if req.SetActive {
		if err := s.SetActivePlan(ctx, profileID, planID); err != nil {
			return nil, err
		}
	}
	row, err := s.qv2LoadPlanRow(ctx, profileID, planID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("quiz v2: plan %q could not be stored", planID)
	}
	snap, err := s.qv2LoadSnapshot(ctx, profileID)
	if err != nil {
		return nil, err
	}
	d, err := s.qv2PlanStats(ctx, profileID, *row, snap)
	if err != nil {
		d = row.qv2PlanDTO()
	}
	return &d, nil
}

// DeletePlan removes a plan and its daily logs. When resetSRS is true it also deletes SRS
// cards belonging to the plan's scope and clears the clean-run bookkeeping of the questions in
// it, because a reset is a fresh start: a reader who relearns one question must not graduate it
// on the first answer by inheriting a streak from before the reset. Attempts, the wrong book and
// favourites are never touched.
//
// DeletePlan 删除一个计划及其每日日志。当 resetSRS 为 true 时，同时清理计划范围内题目的 SRS
// 记忆卡片，并清零范围内题目的全对连击记录，因为重置就是重新开始：重学一道题的读者不该靠
// 继承重置前的连击在第一次作答就让它毕业。作答次数、错题本与收藏绝不被触碰。
func (s *QuizV2Service) DeletePlan(ctx context.Context, profileID, planID string, resetSRS bool) error {
	profileID = strings.TrimSpace(profileID)
	planID = strings.TrimSpace(planID)
	if profileID == "" || planID == "" {
		return errors.New("quiz v2: profile id and plan id required")
	}
	db, err := s.user()
	if err != nil {
		return err
	}
	if resetSRS {
		if row, loadErr := s.qv2LoadPlanRow(ctx, profileID, planID); loadErr == nil && row != nil {
			if scopeQIDs, scopeErr := s.qv2PlanScopeQIDs(ctx, row.qv2PlanDTO()); scopeErr == nil && len(scopeQIDs) > 0 {
				for _, chunk := range qv2Chunks(scopeQIDs, qv2ChunkSize) {
					q := `DELETE FROM quiz_srs_cards WHERE profile_id = ? AND qid IN ` + qv2In(len(chunk))
					args := append([]any{profileID}, qv2AnyStrings(chunk)...)
					if _, delErr := db.ExecContext(ctx, q, args...); delErr != nil {
						return delErr
					}
					reset := `UPDATE quiz_user_state
					            SET clean_streak = 0, last_clean_at = 0, graduated_reason = ''
					          WHERE profile_id = ? AND qid IN ` + qv2In(len(chunk))
					if _, resetErr := db.ExecContext(ctx, reset, args...); resetErr != nil {
						return resetErr
					}
				}
			}
		}
	}
	if _, err := db.ExecContext(ctx,
		`DELETE FROM quiz_plan_daily_logs WHERE profile_id = ? AND plan_id = ?`, profileID, planID); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx,
		`DELETE FROM quiz_plan_ai_advice WHERE profile_id = ? AND plan_id = ?`, profileID, planID); err != nil {
		return err
	}
	_, err = db.ExecContext(ctx,
		`DELETE FROM quiz_plans WHERE profile_id = ? AND plan_id = ?`, profileID, planID)
	return err
}

// SetActivePlan makes one plan active and clears the flag on the rest. Two statements rather
// than a transaction: the user database has a single connection, and a transaction that then
// ran another helper would deadlock on itself.
//
// SetActivePlan 把一个计划设为当前并清掉其余的标记。用两条语句而不是事务：
// 用户库只有一个连接，事务里再调用别的辅助函数会把自己锁死。
func (s *QuizV2Service) SetActivePlan(ctx context.Context, profileID, planID string) error {
	profileID = strings.TrimSpace(profileID)
	planID = strings.TrimSpace(planID)
	if profileID == "" || planID == "" {
		return errors.New("quiz v2: profile id and plan id required")
	}
	row, err := s.qv2LoadPlanRow(ctx, profileID, planID)
	if err != nil {
		return err
	}
	if row == nil {
		return fmt.Errorf("quiz v2: plan %q not found", planID)
	}
	db, err := s.user()
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE quiz_plans SET is_active = 0 WHERE profile_id = ? AND is_active = 1`, profileID); err != nil {
		return err
	}
	_, err = db.ExecContext(ctx,
		`UPDATE quiz_plans SET is_active = 1, updated_at = ? WHERE profile_id = ? AND plan_id = ?`,
		time.Now().Unix(), profileID, planID)
	return err
}

// EstimatePlanScope counts the questions a scope would cover, so the plan editor can say
// "这个范围有 1234 题" before the reader commits to it.
//
// EstimatePlanScope 统计一个范围会覆盖多少题，使计划编辑器在读者确认之前就能说「这个范围有 1234 题」。
func (s *QuizV2Service) EstimatePlanScope(ctx context.Context, scope dto.QuizPlanScope, qModes []int, typeStrs []string) (int, error) {
	bankDB, idx, err := s.bankAndIndex()
	if err != nil {
		return 0, err
	}
	w := &qv2Where{}
	qv2ApplyScope(w, "", scope, idx)
	qv2ApplyModes(w, qModes, typeStrs)
	var n int
	err = bankDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM quiz_questions`+w.clause(), w.args...).Scan(&n)
	return n, err
}

// qv2Interleave weaves reviews and new questions the way a vocabulary app does: the most
// urgent few reviews first, then a proportional mix so neither pile is exhausted before the
// other.
//
// qv2Interleave 像背单词软件那样把复习题与新题编织起来：最紧迫的几道复习题先出，
// 然后按比例混合，使两堆都不会在另一堆之前被耗尽。
func qv2Interleave(review, fresh []string) []string {
	out := make([]string, 0, len(review)+len(fresh))
	ri, ni := 0, 0
	for i := 0; i < 3 && ri < len(review); i++ {
		out = append(out, review[ri])
		ri++
	}
	ratio := 0.0
	if total := len(review) + len(fresh); total > 0 {
		ratio = float64(len(review)) / float64(total)
	}
	for ri < len(review) || ni < len(fresh) {
		switch {
		case ri >= len(review):
			out = append(out, fresh[ni])
			ni++
		case ni >= len(fresh):
			out = append(out, review[ri])
			ri++
		default:
			// Compare how many reviews should have appeared by now with how many have.
			//
			// 比较「到目前为止应该出现多少复习题」与「实际出现了多少」。
			want := float64(ri+ni+1) * ratio
			if float64(ri) < want {
				out = append(out, review[ri])
				ri++
			} else {
				out = append(out, fresh[ni])
				ni++
			}
		}
	}
	return out
}

// qv2GroupAdjacent pulls the members of a shared-stem group together without disturbing the
// rest of the order. A case cluster split across ten other questions is unreadable, so
// adjacency wins over the exact interleaving.
//
// qv2GroupAdjacent 把同一共用题干题组的成员拉到一起，同时不打乱其余顺序。
// 被十道其他题隔开的病例串题无法阅读，因此相邻优先于精确穿插。
func qv2GroupAdjacent(order []string, groupOf map[string]string) []string {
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

// Queue kinds accepted by GetPlanQueueByKind. "all" is the historical behaviour: due reviews and
// new questions woven together.
//
// GetPlanQueueByKind 接受的队列种类。"all" 是历史行为：到期复习与新题穿插在一起。
const (
	qv2QueueKindNew    = "new"
	qv2QueueKindReview = "review"
	qv2QueueKindAll    = "all"
)

// qv2QueueKind folds anything a client may send into one of the three kinds. An empty or unknown
// value means "all": a plan queue that suddenly returned nothing would look like a broken plan
// rather than a typo in a query parameter.
//
// qv2QueueKind 把客户端可能发来的任何值收敛成三种之一。空值或未知值都表示 "all"：
// 一个突然什么都不返回的计划队列，看起来像是计划坏了，而不是查询参数打错了。
func qv2QueueKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case qv2QueueKindNew:
		return qv2QueueKindNew
	case qv2QueueKindReview:
		return qv2QueueKindReview
	}
	return qv2QueueKindAll
}

// GetPlanQueue builds today's queue for one plan, interleaving due reviews with new questions.
// It is the original entry point and stays for every existing caller.
//
// GetPlanQueue 为一个计划构建今日队列，把到期复习与新题穿插起来。它是原有的入口，为所有既有
// 调用方保留。
func (s *QuizV2Service) GetPlanQueue(ctx context.Context, profileID, planID string) (*dto.QuizPlanQueueResp, error) {
	return s.GetPlanQueueByKind(ctx, profileID, planID, qv2QueueKindAll)
}

// GetPlanQueueByKind builds today's queue for one plan and one kind:
//
//	"new"    — only questions that have no memory card yet, in chapter order;
//	"review" — only the cards due now, the most overdue first;
//	"all"    — both, interleaved the way a vocabulary app does.
//
// A flashcard-style home screen has two buttons, "start learning (N)" and "review (M)", and each
// must hand out exactly its own pile: mixing a due review into a new-learning session is what
// makes a reader stop trusting the number on the button.
//
// GetPlanQueueByKind 为一个计划、一种队列构建今日队列：
//
//	"new"    —— 只取尚未建立记忆卡片的题，按章序；
//	"review" —— 只取此刻到期的卡片，逾期最久的在前；
//	"all"    —— 两者按背单词软件的方式穿插。
//
// 背单词式主页有两个按钮「开始新学 (N)」与「到期复习 (M)」，各自必须只发出自己那一堆：
// 把一道到期复习混进新学里，正是让读者不再相信按钮上数字的原因。
func (s *QuizV2Service) GetPlanQueueByKind(ctx context.Context, profileID, planID, kind string) (*dto.QuizPlanQueueResp, error) {
	kind = qv2QueueKind(kind)
	profileID = strings.TrimSpace(profileID)
	row, err := s.qv2LoadPlanRow(ctx, profileID, planID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("quiz v2: plan %q not found", planID)
	}
	bankDB, err := s.bank()
	if err != nil {
		return nil, err
	}
	snap, err := s.qv2LoadSnapshot(ctx, profileID)
	if err != nil {
		return nil, err
	}
	planDTO, err := s.qv2PlanStats(ctx, profileID, *row, snap)
	if err != nil {
		return nil, err
	}
	scopeQIDs, err := s.qv2PlanScopeQIDs(ctx, planDTO)
	if err != nil {
		return nil, err
	}

	// A plan with DailyReview <= 0 asked for everything that is due, so the queue is not
	// truncated at all.
	//
	// DailyReview <= 0 的计划要的就是全部到期题，因此队列完全不被截断。
	remReview := len(snap.due)
	if row.DailyReview > 0 {
		remReview = row.DailyReview - planDTO.TodayReviewDone
		if remReview < 0 {
			remReview = 0
		}
	}
	remNew := row.DailyNew - planDTO.TodayNewDone
	if remNew < 0 {
		remNew = 0
	}

	// Only the pile this kind asked for is built: "new" must not spend its quota on reviews, and
	// "review" must not hand out a question the reader has never seen.
	//
	// 只构造这一种队列所要的那一堆："new" 不能把配额花在复习上，"review" 也不能发出读者从未见过的题。
	due := make([]string, 0, len(snap.due))
	if kind != qv2QueueKindNew {
		for _, qid := range scopeQIDs {
			if _, ok := snap.due[qid]; ok {
				due = append(due, qid)
			}
		}
		qv2SortDueQIDs(due, snap, time.Now().Unix())
		if len(due) > remReview {
			due = due[:remReview]
		}
	}

	fresh := make([]string, 0, remNew)
	if kind != qv2QueueKindReview {
		for _, qid := range scopeQIDs {
			if _, ok := snap.cards[qid]; ok {
				continue
			}
			fresh = append(fresh, qid)
			if len(fresh) >= remNew {
				break
			}
		}
	}

	var order []string
	switch kind {
	case qv2QueueKindNew:
		order = fresh
	case qv2QueueKindReview:
		order = due
	default:
		order = qv2Interleave(due, fresh)
	}
	if len(order) > 0 {
		rows, err := qv2LoadQuestionsByQIDs(ctx, bankDB, order)
		if err != nil {
			return nil, err
		}
		groupOf := make(map[string]string, len(rows))
		for _, r := range rows {
			if strings.TrimSpace(r.GroupKey) != "" {
				groupOf[r.QID] = r.GroupKey
			}
		}
		order = qv2GroupAdjacent(order, groupOf)
	}
	rows, err := qv2LoadQuestionsByQIDs(ctx, bankDB, order)
	if err != nil {
		return nil, err
	}
	questions, err := s.qv2Decorate(ctx, profileID, rows)
	if err != nil {
		return nil, err
	}
	return &dto.QuizPlanQueueResp{
		Plan:        planDTO,
		ReviewCount: len(due),
		NewCount:    len(fresh),
		Questions:   questions,
	}, nil
}

// ── Mock exams ───────────────────────────────────────────────────────────────────────────

// StartExam assembles a paper. The paper is not stored yet: an abandoned exam must not appear
// in history, and the submit request carries everything needed to grade it.
//
// StartExam 组装一份试卷。此时还不落库：中途放弃的模考不该出现在历史里，
// 而提交请求本身携带了判分所需的一切。
func (s *QuizV2Service) StartExam(ctx context.Context, profileID string, req dto.QuizExamStartReq) (*dto.QuizExamStartResp, error) {
	bankDB, idx, err := s.bankAndIndex()
	if err != nil {
		return nil, err
	}
	w := &qv2Where{}
	if bank := strings.TrimSpace(req.Bank); bank != "" {
		w.add("bank_key = ?", bank)
	}
	// Same boundary as QueryQuestions: a level-1 or level-2 node id expands to the chapters
	// under it, so "执医某年份全套 4 个单元" assembles a whole paper from one node id.
	//
	// 与 QueryQuestions 同一条边界：Level-1/Level-2 节点 id 展开成它下面的章节，
	// 因此「执医某年份全套 4 个单元」用一个节点 id 就能组出整卷。
	qv2NodeFilter(w, "subject_id", req.SubjectID, idx)
	qv2NodeFilter(w, "chapter_id", req.ChapterID, idx)
	qv2ApplyModes(w, req.QModes, nil)

	qids, err := qv2CandidateQIDs(ctx, bankDB, w)
	if err != nil {
		return nil, err
	}
	count := req.Count
	if count <= 0 {
		count = 100
	}
	count = qv2ClampInt(count, 1, 300)
	rand.Shuffle(len(qids), func(i, j int) { qids[i], qids[j] = qids[j], qids[i] })
	if len(qids) > count {
		qids = qids[:count]
	}
	rows, err := qv2LoadQuestionsByQIDs(ctx, bankDB, qids)
	if err != nil {
		return nil, err
	}
	questions, err := s.qv2Decorate(ctx, profileID, rows)
	if err != nil {
		return nil, err
	}
	durationMin := req.DurationMin
	if durationMin <= 0 {
		durationMin = 60
	}
	durationMin = qv2ClampInt(durationMin, 1, 600)
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "模拟考试"
	}
	return &dto.QuizExamStartResp{
		SessionSeed: uuid.NewString(),
		Title:       title,
		Mode:        strings.TrimSpace(req.Mode),
		DurationSec: durationMin * 60,
		TotalCount:  len(questions),
		Questions:   questions,
	}, nil
}

// SubmitExam grades a paper, folds every question into the profile's state and records the
// session. Objective questions are judged from the bank's answer; subjective ones use the
// reader's own grade. No memory card is touched: an exam is a measurement, not a rehearsal.
//
// SubmitExam 判一份试卷，把每道题折进档案状态并记录本次模考。客观题按题库答案判定，
// 主观题用读者自己的评分。不触碰记忆卡片：模考是一次测量，不是一次排练。
func (s *QuizV2Service) SubmitExam(ctx context.Context, profileID string, req dto.QuizExamSubmitReq) (*dto.QuizExamResultResp, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	bankDB, err := s.bank()
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(req.Answers)+len(req.SelfRatings))
	for qid := range req.Answers {
		if q := strings.TrimSpace(qid); q != "" {
			seen[q] = struct{}{}
		}
	}
	for qid := range req.SelfRatings {
		if q := strings.TrimSpace(qid); q != "" {
			seen[q] = struct{}{}
		}
	}
	// The paper itself, not just the answers: a question the reader never touched is still
	// part of the exam and must be graded wrong. Without this the paper silently shrinks to
	// what was answered, and the accuracy becomes "accuracy of the questions I answered".
	//
	// 整张卷子，而不只是答案：读者完全没碰过的题仍是这场考试的一部分，必须计为错。
	// 没有这一段，卷子会悄悄缩成「我答过的题」，正确率也就变成「已答题的正确率」。
	for _, qid := range req.QIDs {
		if q := strings.TrimSpace(qid); q != "" {
			seen[q] = struct{}{}
		}
	}
	qids := make([]string, 0, len(seen))
	for qid := range seen {
		qids = append(qids, qid)
	}
	sort.Strings(qids)

	rows, err := qv2LoadQuestionsByQIDs(ctx, bankDB, qids)
	if err != nil {
		return nil, err
	}

	now := time.Now().Unix()
	examPrefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	examDayYmd, _, examNextRefresh := qv2StudyDayBoundsInTZ(now, examPrefs.RefreshHour, examPrefs.Timezone)
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "模拟考试"
	}
	result := &dto.QuizExamResultResp{
		Title:       title,
		Mode:        strings.TrimSpace(req.Mode),
		DurationSec: req.DurationSec,
		WrongQIDs:   []string{},
		TypeStats:   []dto.QuizExamTypeStatDTO{},
		CreatedAt:   now,
	}
	typeIndex := make(map[string]int, 8)
	for _, row := range rows {
		objective := !qv2IsSubjective(row.QMode, row.TypeStr)
		choice := req.Answers[row.QID]
		rating := req.SelfRatings[row.QID]
		correct := false
		if objective {
			result.ObjectiveCount++
			if strings.TrimSpace(choice) != "" {
				result.AnsweredCount++
				if qv2JudgeChoice(row.TypeStr, row.Answer, choice) {
					correct = true
				}
			}
			if rating < FSRSRatingAgain || rating > FSRSRatingEasy {
				if correct {
					rating = FSRSRatingGood
				} else {
					rating = FSRSRatingAgain
				}
			}
		} else {
			result.SubjectiveCount++
			if rating >= FSRSRatingAgain && rating <= FSRSRatingEasy {
				result.AnsweredCount++
				correct = rating >= FSRSRatingGood
			} else if strings.TrimSpace(choice) != "" {
				// A subjective question answered with text cannot be machine-judged; it counts
				// as answered but not correct, which is the honest reading of "unrated".
				//
				// 用文字作答的主观题机器判不了；它算已作答但不计正确，这是对「未评分」诚实的读法。
				result.AnsweredCount++
			}
		}
		if correct {
			result.CorrectCount++
			if objective {
				result.ObjectiveCorrect++
			}
		} else {
			result.WrongQIDs = append(result.WrongQIDs, row.QID)
		}

		key := strings.TrimSpace(row.TypeStr)
		if key == "" {
			key = "未分类"
		}
		idx, ok := typeIndex[key]
		if !ok {
			idx = len(result.TypeStats)
			typeIndex[key] = idx
			result.TypeStats = append(result.TypeStats, dto.QuizExamTypeStatDTO{TypeStr: key})
		}
		result.TypeStats[idx].Total++
		if correct {
			result.TypeStats[idx].Correct++
		}

		if _, err := s.qv2ApplyAnswer(ctx, profileID, row.QID, choice, correct, rating, now, false); err != nil {
			return nil, err
		}
		// A question missed in a mock exam joins tomorrow's review. Its memory state is left
		// alone — one exam answer is not a spaced review — but the card is pulled forward so
		// the mistake is met again before it is forgotten.
		//
		// 模考中答错的题进入明日复习。它的记忆状态不动——一次考试作答不是间隔复习——但卡片
		// 被提前，使错误在被遗忘之前再遇到一次。
		if !correct {
			if err := s.qv2SendWrongToTomorrow(ctx, profileID, &row, now, examDayYmd, examNextRefresh); err != nil {
				return nil, err
			}
		}
	}

	result.TotalCount = len(rows)
	result.WrongCount = len(result.WrongQIDs)
	if result.TotalCount > 0 {
		result.Accuracy = qv2Round2(float64(result.CorrectCount) / float64(result.TotalCount))
	}

	payload, _ := json.Marshal(map[string]any{
		"qids":        qids,
		"answers":     req.Answers,
		"selfRatings": req.SelfRatings,
	})
	sessionID := uuid.NewString()
	db, err := s.user()
	if err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO quiz_exam_sessions
		   (session_id, profile_id, title, mode, total_count, correct_count, answered_count,
		    duration_sec, payload_json, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sessionID, profileID, result.Title, result.Mode, result.TotalCount, result.CorrectCount,
		result.AnsweredCount, result.DurationSec, string(payload), now); err != nil {
		return nil, err
	}
	result.SessionID = sessionID
	return result, nil
}

// qv2SendWrongToTomorrow puts a question missed in a mock exam into tomorrow's review.
//
// The memory state is deliberately left alone: one exam answer is not a spaced review, and
// letting an exam rewrite stability would let a reader grind a card by re-taking papers. Only the
// due date moves, so the mistake is met again before it is forgotten. A question with no card at
// all gets an initial learning card, because otherwise the mistake would never enter the
// rotation in the first place.
//
// qv2SendWrongToTomorrow 把模考中答错的题放进明日复习。
//
// 记忆状态刻意不动：一次考试作答不是间隔复习，让考试改写 stability 会使读者能靠反复做卷子
// 磨一张卡片。只有到期日移动，使错误在被遗忘之前再遇到一次。完全没有卡片的题会得到一张初始
// 学习卡，否则这个错误从一开始就进不了轮转。
func (s *QuizV2Service) qv2SendWrongToTomorrow(ctx context.Context, profileID string,
	q *qv2QuestionRow, now int64, dayYmd string, nextRefresh int64) error {

	card, err := s.qv2LoadCard(ctx, profileID, q.QID)
	if err != nil {
		return err
	}
	if card.Stability > 0 || card.LastReviewAt > 0 {
		if card.DueAt != 0 && card.DueAt <= nextRefresh {
			// Already due today or tomorrow: nothing to pull forward.
			//
			// 已经今天或明天到期：没有可提前的。
			return nil
		}
		card.DueAt = nextRefresh
		card.DayYmd = dayYmd
		card.DayFailed = 1
		return s.qv2SaveCard(ctx, profileID, q.QID, card)
	}
	fresh := FSRSCard{
		State:        FSRSStateLearning,
		Stability:    fsrs5W[0],
		Difficulty:   fsrs5DInit(GradeAgain, q.Difficulty),
		DueAt:        nextRefresh,
		LastReviewAt: now,
		LastInterval: 1,
		AlgoVer:      2,
		Grade:        GradeAgain,
		DayYmd:       dayYmd,
		DayFailed:    1,
	}
	return s.qv2SaveCard(ctx, profileID, q.QID, fresh)
}

// DeferPlanOverflow pushes today's overflow to tomorrow on the reader's explicit request.
//
// It is the only call that moves a due date in bulk, which is why GET /plans and GET /queue are
// pure reads: a home screen that deferred on every refresh would silently reschedule a reader's
// backlog just because they opened the page. keep is how many cards stay for today; nil means
// "keep the plan's remaining review quota".
//
// DeferPlanOverflow 在读者明确要求时把今日溢出顺延到明天。
//
// 它是唯一批量移动到期日的调用，这正是 GET /plans 与 GET /queue 是纯读取的原因：一个每次刷新
// 都顺延的首页会因为读者打开页面就悄悄重排他的积压。keep 是今天留下多少张；nil 表示
// 「保留计划剩余的复习配额」。
func (s *QuizV2Service) DeferPlanOverflow(ctx context.Context, profileID, planID string, keep *int) (*dto.QuizPlanDeferResp, error) {
	profileID = strings.TrimSpace(profileID)
	planID = strings.TrimSpace(planID)
	if profileID == "" || planID == "" {
		return nil, errors.New("quiz v2: profile id and plan id required")
	}
	row, err := s.qv2LoadPlanRow(ctx, profileID, planID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("quiz v2: plan %q not found", planID)
	}
	snap, err := s.qv2LoadSnapshot(ctx, profileID)
	if err != nil {
		return nil, err
	}
	planDTO, err := s.qv2PlanStatsInternal(ctx, profileID, *row, snap, false)
	if err != nil {
		return nil, err
	}
	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	now := time.Now().Unix()
	_, _, nextRefresh := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)

	scopeQIDs, err := s.qv2PlanScopeQIDs(ctx, planDTO)
	if err != nil {
		return nil, err
	}
	due := make([]string, 0, len(snap.due))
	for _, qid := range scopeQIDs {
		if _, ok := snap.due[qid]; ok {
			due = append(due, qid)
		}
	}
	qv2SortDueQIDs(due, snap, now)

	keepN := planDTO.TodayRemReview
	if keep != nil {
		keepN = *keep
	}
	keepN = qv2ClampInt(keepN, 0, len(due))
	overflow := due[keepN:]
	if err := s.qv2DeferDueCards(ctx, profileID, overflow, nextRefresh); err != nil {
		return nil, err
	}

	// Re-read so the returned plan already reflects the deferral: the home screen must be able
	// to redraw its counters from this one response.
	//
	// 重新读取，使返回的计划已经反映顺延结果：首页必须能用这一个响应重绘计数。
	after, err := s.qv2LoadSnapshot(ctx, profileID)
	if err != nil {
		return nil, err
	}
	planDTO, err = s.qv2PlanStatsInternal(ctx, profileID, *row, after, false)
	if err != nil {
		return nil, err
	}
	return &dto.QuizPlanDeferResp{
		PlanID:        planID,
		DeferredCount: len(overflow),
		NextRefresh:   nextRefresh,
		Plan:          planDTO,
	}, nil
}

// GetPlanForecast buckets the plan's cards over the next days and reports the backlog that is
// already late. Day 0 holds everything due today or earlier, which is why the first bar of the
// chart is the tall one.
//
// GetPlanForecast 把计划的卡片按未来若干天分桶，并报告已经迟到的积压。第 0 天装着今天及更早
// 到期的全部卡片，这正是图表第一根柱子最高的原因。
func (s *QuizV2Service) GetPlanForecast(ctx context.Context, profileID, planID string, days int) (*dto.QuizPlanForecastResp, error) {
	profileID = strings.TrimSpace(profileID)
	planID = strings.TrimSpace(planID)
	if profileID == "" || planID == "" {
		return nil, errors.New("quiz v2: profile id and plan id required")
	}
	if days <= 0 {
		days = 14
	}
	days = qv2ClampInt(days, 1, 30)
	row, err := s.qv2LoadPlanRow(ctx, profileID, planID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("quiz v2: plan %q not found", planID)
	}
	snap, err := s.qv2LoadSnapshot(ctx, profileID)
	if err != nil {
		return nil, err
	}
	planDTO := row.qv2PlanDTO()
	scopeQIDs, err := s.qv2PlanScopeQIDs(ctx, planDTO)
	if err != nil {
		return nil, err
	}

	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	now := time.Now().Unix()
	dayYmd, dayStart, nextRefresh := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)
	loc := qv2LoadLocation(prefs.Timezone)
	base := time.Unix(dayStart, 0).In(loc)

	out := &dto.QuizPlanForecastResp{
		PlanID: planID,
		Days:   days,
		Items:  make([]dto.QuizPlanForecastDayDTO, 0, days),
	}
	for i := 0; i < days; i++ {
		day := time.Date(base.Year(), base.Month(), base.Day()+i, 0, 0, 0, 0, loc)
		out.Items = append(out.Items, dto.QuizPlanForecastDayDTO{DayYmd: day.Format(qv2DayLayout)})
	}
	out.Items[0].DayYmd = dayYmd

	unlearned := 0
	for _, qid := range scopeQIDs {
		if _, ok := snap.cards[qid]; !ok {
			unlearned++
			continue
		}
		card, ok := snap.cardMap[qid]
		if !ok {
			continue
		}
		if card.DueAt < dayStart {
			out.OverdueCount++
		}
		idx := 0
		if card.DueAt > nextRefresh {
			idx = int(math.Round(float64(card.DueAt-nextRefresh)/float64(fsrsDaySeconds))) + 1
		}
		if idx < 0 || idx >= days {
			continue
		}
		out.Items[idx].DueCount++
	}

	newDone, _, _, _, err := s.qv2TodayLog(ctx, profileID, planID, now, prefs.RefreshHour)
	if err != nil {
		return nil, err
	}
	for i := 0; i < days; i++ {
		avail := row.DailyNew
		if i == 0 {
			avail -= newDone
		}
		out.Items[i].NewAvail = qv2ClampInt(avail, 0, unlearned)
	}
	return out, nil
}

// GetSRSDetail returns one card with the history behind it: the retrievability the scheduler
// would predict right now, the clean-run bookkeeping, and the last few reviews.
//
// CurrentR is computed per request rather than stored, because it changes with every passing
// hour and a stored value would be wrong the moment it was written.
//
// GetSRSDetail 返回一张卡片及其背后的历史：调度器此刻会预测的可提取度、全对连击记账，以及
// 最近几次复习。
//
// CurrentR 按请求计算而不是存储，因为它每过一小时就变，存下来的值在写下的那一刻就已经错了。
func (s *QuizV2Service) GetSRSDetail(ctx context.Context, profileID, qid string) (*dto.QuizSRSDetailDTO, error) {
	profileID = strings.TrimSpace(profileID)
	qid = strings.TrimSpace(qid)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	if qid == "" {
		return nil, errors.New("quiz v2: qid required")
	}
	if _, err := s.qv2BankQuestion(ctx, qid); err != nil {
		return nil, err
	}
	card, err := s.qv2LoadCard(ctx, profileID, qid)
	if err != nil {
		return nil, err
	}
	st, err := s.qv2LoadState(ctx, profileID, qid)
	if err != nil {
		return nil, err
	}
	logs, err := s.qv2RecentReviewLogs(ctx, profileID, qid, 5)
	if err != nil {
		return nil, err
	}

	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	now := time.Now().Unix()
	_, _, nextRefresh := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)

	out := &dto.QuizSRSDetailDTO{Logs: make([]dto.QuizReviewLogDTO, 0, len(logs))}
	if card.LastReviewAt > 0 || card.Stability > 0 || card.DueAt > 0 {
		if len(logs) > 0 {
			newest := logs[0]
			card.Explain = []string{
				fmt.Sprintf("保持率 R=%.2f（t=%d天，S=%.1f天）", newest.Retention, newest.EffectiveDays, newest.StabilityAfter),
				fmt.Sprintf("难度 D=%.1f", newest.DifficultyAfter),
				fmt.Sprintf("间隔 %d → %d 天", newest.IntervalBefore, newest.IntervalAfter),
			}
			if newest.FuzzPct != 0 {
				card.Explain = append(card.Explain, fmt.Sprintf("浮动 %+.1f%%", newest.FuzzPct*100))
			}
			if newest.OverdueDays > 0 {
				card.Explain = append(card.Explain, fmt.Sprintf("逾期 %d 天", newest.OverdueDays))
			}
		}
		out.Card = qv2CardDTO(qid, card, now, nextRefresh)
		elapsed := 0.0
		if card.LastReviewAt > 0 && now > card.LastReviewAt {
			elapsed = float64(now-card.LastReviewAt) / float64(fsrsDaySeconds)
		}
		out.CurrentR = qv2Round2(fsrs5R(elapsed, card.Stability))
	}
	if st != nil {
		out.CleanStreak = st.CleanStreak
		out.GraduatedReason = st.GraduatedReason
	}
	for _, l := range logs {
		out.Logs = append(out.Logs, qv2ReviewLogDTO(l))
	}
	return out, nil
}

// ListExamHistory returns the most recent sessions.
//
// ListExamHistory 返回最近的模考记录。
func (s *QuizV2Service) ListExamHistory(ctx context.Context, profileID string, limit int) ([]dto.QuizExamSessionDTO, error) {
	if limit <= 0 {
		limit = 20
	}
	limit = qv2ClampInt(limit, 1, 200)
	db, err := s.user()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx,
		`SELECT session_id, title, mode, total_count, answered_count, correct_count, duration_sec,
		        created_at
		   FROM quiz_exam_sessions WHERE profile_id = ?
		  ORDER BY created_at DESC, session_id DESC LIMIT ?`, profileID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]dto.QuizExamSessionDTO, 0, limit)
	for rows.Next() {
		var d dto.QuizExamSessionDTO
		if err := rows.Scan(&d.SessionID, &d.Title, &d.Mode, &d.TotalCount, &d.AnsweredCount,
			&d.CorrectCount, &d.DurationSec, &d.CreatedAt); err != nil {
			return nil, err
		}
		if d.TotalCount > 0 {
			d.Accuracy = qv2Round2(float64(d.CorrectCount) / float64(d.TotalCount))
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ── Local wrong-book migration ───────────────────────────────────────────────────────────

// qv2MatchLocalItem resolves a locally stored item to a bank qid: by qid, then by raw id, then
// by exact stem. The stem fallback is what rescues an item stored before qids existed.
//
// qv2MatchLocalItem 把本地存储的条目解析成题库 qid：先按 qid，再按 raw id，最后按题干精确匹配。
// 题干兜底正是挽救 qid 出现之前存下的条目的方式。
func (s *QuizV2Service) qv2MatchLocalItem(ctx context.Context, db *sql.DB, item dto.QuizLocalMigrateItem) string {
	if id := strings.TrimSpace(item.ID); id != "" {
		var qid string
		if err := db.QueryRowContext(ctx, `SELECT qid FROM quiz_questions WHERE qid = ? LIMIT 1`, id).Scan(&qid); err == nil {
			return qid
		}
		if err := db.QueryRowContext(ctx, `SELECT qid FROM quiz_questions WHERE raw_id = ? LIMIT 1`, id).Scan(&qid); err == nil {
			return qid
		}
	}
	if stem := strings.TrimSpace(item.Stem); stem != "" {
		var qid string
		if err := db.QueryRowContext(ctx, `SELECT qid FROM quiz_questions WHERE stem = ? LIMIT 1`, stem).Scan(&qid); err == nil {
			return qid
		}
	}
	return ""
}

// MigrateLocalWrongBook merges a browser-side wrong book into the account. Unmatched items are
// counted, not invented: a question that is not in the bank has no answer to practise against,
// and fabricating one would put a phantom row in the wrong book forever.
//
// MigrateLocalWrongBook 把浏览器端的错题本并入账号。未匹配的条目只计数、不凭空创建：
// 不在题库里的题目没有可练习的答案，伪造一条只会在错题本里永久留下一行幽灵。
func (s *QuizV2Service) MigrateLocalWrongBook(ctx context.Context, profileID string, items []dto.QuizLocalMigrateItem) (*dto.QuizMigrateResp, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	bankDB, err := s.bank()
	if err != nil {
		return nil, err
	}
	resp := &dto.QuizMigrateResp{Received: len(items)}
	now := time.Now().Unix()
	for _, item := range items {
		qid := s.qv2MatchLocalItem(ctx, bankDB, item)
		if qid == "" {
			resp.Unmatched++
			continue
		}
		st, err := s.qv2LoadState(ctx, profileID, qid)
		if err != nil {
			return nil, err
		}
		if st == nil {
			st = &dto.QuizUserStateDTO{QID: qid, Status: QuizStatusUndone}
		}
		wrong := item.WrongCount
		if wrong <= 0 {
			wrong = 1
		}
		st.WrongCount += wrong
		st.Status = QuizStatusWrong
		st.IsWrongBook = true
		if strings.TrimSpace(item.UserChoice) != "" {
			st.LastChoice = item.UserChoice
		}
		if item.IsFavorite {
			st.IsFavorite = true
		}
		st.UpdatedAt = now
		if err := s.qv2SaveState(ctx, profileID, *st); err != nil {
			return nil, err
		}
		resp.Matched++
	}
	return resp, nil
}

// ── Markdown export ──────────────────────────────────────────────────────────────────────

// ExportMarkdown renders one tab of the reader's data as a Markdown document. It returns the
// file name and the body; the router decides how to ship it.
//
// ExportMarkdown 把读者某一页数据渲染成 Markdown 文档，返回文件名与正文；由路由决定如何下发。
func (s *QuizV2Service) ExportMarkdown(ctx context.Context, profileID, tab string) (string, string, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return "", "", errors.New("quiz v2: profile id required")
	}
	tab = strings.ToLower(strings.TrimSpace(tab))
	query := `SELECT qid FROM quiz_user_state WHERE profile_id = ? AND attempt_count > 0`
	label := "练习记录"
	switch tab {
	case "wrong", "wrongbook":
		query = `SELECT qid FROM quiz_user_state WHERE profile_id = ? AND is_wrong_book = 1`
		label = "错题本"
		tab = "wrong"
	case "favorite", "favourite":
		query = `SELECT qid FROM quiz_user_state WHERE profile_id = ? AND is_favorite = 1`
		label = "收藏"
		tab = "favorite"
	case "notes", "note":
		query = `SELECT qid FROM quiz_user_state WHERE profile_id = ? AND note_text <> ''`
		label = "笔记"
		tab = "notes"
	default:
		tab = "all"
	}
	query += ` ORDER BY updated_at DESC LIMIT 5000`

	qids, err := s.qv2QIDSet(ctx, query, profileID)
	if err != nil {
		return "", "", err
	}
	ordered := make([]string, 0, len(qids))
	for qid := range qids {
		ordered = append(ordered, qid)
	}
	sort.Strings(ordered)

	states, err := s.qv2LoadStates(ctx, profileID, ordered)
	if err != nil {
		return "", "", err
	}
	var rows []qv2QuestionRow
	if len(ordered) > 0 {
		bankDB, err := s.bank()
		if err != nil {
			return "", "", err
		}
		rows, err = qv2LoadQuestionsByQIDs(ctx, bankDB, ordered)
		if err != nil {
			return "", "", err
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# 刷题导出 · %s\n\n", label)
	fmt.Fprintf(&b, "导出时间：%s\n\n", time.Now().Format("2006-01-02 15:04"))
	fmt.Fprintf(&b, "共 %d 题\n\n", len(rows))
	for i, row := range rows {
		st := states[row.QID]
		fmt.Fprintf(&b, "## %d. %s\n\n", i+1, qv2FirstNonEmpty(row.Stem, row.QID))
		if typeStr := strings.TrimSpace(row.TypeStr); typeStr != "" {
			fmt.Fprintf(&b, "- 题型：%s\n", typeStr)
		}
		for _, opt := range qv2ParseOptions(row.OptionsJSON) {
			fmt.Fprintf(&b, "- %s. %s\n", opt.Key, opt.Text)
		}
		if ans := strings.TrimSpace(row.Answer); ans != "" {
			fmt.Fprintf(&b, "- 答案：%s\n", ans)
		}
		if choice := strings.TrimSpace(st.LastChoice); choice != "" {
			fmt.Fprintf(&b, "- 我的选择：%s\n", choice)
		}
		if st.WrongCount > 0 {
			fmt.Fprintf(&b, "- 错误次数：%d\n", st.WrongCount)
		}
		if expl := strings.TrimSpace(row.Explanation); expl != "" {
			fmt.Fprintf(&b, "- 解析：%s\n", expl)
		}
		if note := strings.TrimSpace(st.NoteText); note != "" {
			fmt.Fprintf(&b, "- 笔记：%s\n", note)
		}
		source := qv2FirstNonEmpty(
			strings.TrimSpace(row.SubjectName+" / "+row.ChapterName),
			row.SubjectName, row.ChapterName, row.BankKey)
		if source != "" {
			fmt.Fprintf(&b, "- 来源：%s\n", source)
		}
		if prov := qv2FirstNonEmpty(strings.TrimSpace(row.SchoolName+" "+row.ExamYear),
			row.SchoolName, row.ExamYear); prov != "" {
			fmt.Fprintf(&b, "- 出处：%s\n", prov)
		}
		b.WriteString("\n")
	}
	filename := fmt.Sprintf("quiz-%s-%s.md", tab, time.Now().Format("20060102"))
	return filename, b.String(), nil
}

// ── Bootstrap ────────────────────────────────────────────────────────────────────────────

// qv2ProfileHint is the short, non-reversible label shown next to "已登录". It is a prefix of
// the already-hashed profile id, so it identifies the profile to its owner without exposing
// anything that could be used to derive the passphrase.
//
// qv2ProfileHint 是「已登录」旁边显示的短标签。它是已哈希 profile id 的前缀，
// 因此对主人可辨认，却不暴露任何能反推口令的东西。
func qv2ProfileHint(profileID string) string {
	if profileID == "" {
		return ""
	}
	if len(profileID) <= 8 {
		return profileID
	}
	return profileID[:8]
}

// qv2BankSummaries lists the banks with this profile's progress.
//
// qv2BankSummaries 列出题库及本档案的进度。
func (s *QuizV2Service) qv2BankSummaries(ctx context.Context, snap *qv2UserSnapshot) ([]dto.QuizBankSummaryDTO, error) {
	bankDB, err := s.bank()
	if err != nil {
		return nil, err
	}
	out := make([]dto.QuizBankSummaryDTO, 0, 4)
	rows, err := bankDB.QueryContext(ctx,
		`SELECT bank_key, COALESCE(name, ''), COALESCE(subject_label, ''), COALESCE(chapter_label, ''),
		        COALESCE(question_count, 0)
		   FROM quiz_banks ORDER BY COALESCE(sort_order, 0), bank_key`)
	if err != nil {
		// A bank built without the summary table still has questions; derive the list from
		// them rather than showing an empty picker.
		//
		// 没有摘要表的题库仍然有题目；从题目推导列表，而不是显示一个空选择器。
		derived, derr := bankDB.QueryContext(ctx,
			`SELECT COALESCE(bank_key, ''), COUNT(*) FROM quiz_questions GROUP BY bank_key ORDER BY bank_key`)
		if derr != nil {
			return out, nil
		}
		defer derived.Close()
		for derived.Next() {
			var key string
			var n int
			if err := derived.Scan(&key, &n); err != nil {
				return out, nil
			}
			out = append(out, dto.QuizBankSummaryDTO{BankKey: key, Name: key, QuestionCount: n})
		}
	} else {
		defer rows.Close()
		for rows.Next() {
			var d dto.QuizBankSummaryDTO
			if err := rows.Scan(&d.BankKey, &d.Name, &d.SubjectLabel, &d.ChapterLabel, &d.QuestionCount); err != nil {
				return nil, err
			}
			out = append(out, d)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	qidBank, err := s.qv2QIDBankMap(ctx)
	if err != nil {
		return out, nil
	}
	byKey := make(map[string]int, len(out))
	for i, d := range out {
		byKey[d.BankKey] = i
	}
	for qid, key := range qidBank {
		idx, ok := byKey[key]
		if !ok {
			continue
		}
		st, ok := snap.states[qid]
		if !ok {
			continue
		}
		if st.Attempts > 0 {
			out[idx].DoneCount++
		}
		if st.Status == QuizStatusMastered {
			out[idx].CorrectCount++
		}
		if st.IsWrong {
			out[idx].WrongCount++
		}
	}
	return out, nil
}

// qv2QIDBankMap builds and caches the qid -> bank_key index. It is the join that cannot happen
// in SQL, materialised once per bank connection.
//
// qv2QIDBankMap 构建并缓存 qid → bank_key 索引。它是 SQL 里做不了的那个 join，
// 每个题库连接只物化一次。
func (s *QuizV2Service) qv2QIDBankMap(ctx context.Context) (map[string]string, error) {
	s.bankMu.Lock()
	if s.qidBank != nil {
		m := s.qidBank
		s.bankMu.Unlock()
		return m, nil
	}
	db, err := s.bankLocked()
	s.bankMu.Unlock()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT qid, COALESCE(bank_key, '') FROM quiz_questions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := make(map[string]string, 4096)
	for rows.Next() {
		var qid, key string
		if err := rows.Scan(&qid, &key); err != nil {
			return nil, err
		}
		m[qid] = key
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.bankMu.Lock()
	s.qidBank = m
	s.bankMu.Unlock()
	return m, nil
}

// Bootstrap returns everything the quiz page needs on first paint.
//
// Bootstrap 返回刷题页首屏需要的全部内容。
func (s *QuizV2Service) Bootstrap(ctx context.Context, profileID string) (*dto.QuizBootstrapDTO, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	out := &dto.QuizBootstrapDTO{
		Available:   s.Available(),
		GateEnabled: s.GateEnabled(),
		ProfileHint: qv2ProfileHint(profileID),
		Banks:       []dto.QuizBankSummaryDTO{},
		Prefs:       qv2DefaultPrefs(),
		Plans:       []dto.QuizPlanDTO{},
	}
	if !out.Available {
		return out, nil
	}

	snap, err := s.qv2LoadSnapshot(ctx, profileID)
	if err != nil {
		return nil, err
	}
	banks, err := s.qv2BankSummaries(ctx, snap)
	if err != nil {
		return nil, err
	}
	out.Banks = banks

	if prefs, err := s.qv2LoadPrefs(ctx, profileID); err == nil {
		out.Prefs = prefs
	}
	if plans, err := s.ListPlans(ctx, profileID); err == nil {
		out.Plans = plans
	}

	for _, st := range snap.states {
		if st.IsWrong {
			out.WrongBookCount++
		}
		if st.IsFavorite {
			out.FavoriteCount++
		}
		if st.Attempts > 0 {
			out.TotalDone++
		}
		if st.Status == QuizStatusMastered {
			out.TotalCorrect++
		}
	}

	db, err := s.user()
	if err != nil {
		return nil, err
	}
	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	now := time.Now().Unix()
	dayYmd, _, _ := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)
	if err := db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(new_done + review_done), 0), COALESCE(SUM(correct_done), 0)
		   FROM quiz_plan_daily_logs WHERE profile_id = ? AND day_ymd = ?`,
		profileID, dayYmd).Scan(&out.TodayDone, &out.TodayCorrect); err != nil {
		s.logger.Warn("quiz v2: today counters unavailable", zap.String("profile", profileID), zap.Error(err))
	}
	return out, nil
}

// ── Chapter tree ─────────────────────────────────────────────────────────────────────────

// GetTree returns one bank and its chapter tree, with this profile's progress folded into
// every node. A node's questions are the ones whose subject or chapter identity equals the
// node's identity_id; progress rolls up to the ancestors so a collapsed chapter still shows
// how much of it is done.
//
// GetTree 返回一个题库及其章节目录树，并把本档案的进度折进每个节点。
// 一个节点的题目是 subject 或 chapter 身份等于该节点 identity_id 的题目；
// 进度向上汇总到祖先，因此折叠的章节仍能看到完成了多少。
func (s *QuizV2Service) GetTree(ctx context.Context, profileID, bankKey string) (*dto.QuizTreeDTO, error) {
	bankDB, err := s.bank()
	if err != nil {
		return nil, err
	}
	bankKey = strings.TrimSpace(bankKey)
	var summary dto.QuizBankSummaryDTO
	if bankKey == "" {
		err = bankDB.QueryRowContext(ctx,
			`SELECT bank_key, COALESCE(name, ''), COALESCE(subject_label, ''), COALESCE(chapter_label, ''),
			        COALESCE(question_count, 0)
			   FROM quiz_banks ORDER BY COALESCE(sort_order, 0), bank_key LIMIT 1`).
			Scan(&summary.BankKey, &summary.Name, &summary.SubjectLabel, &summary.ChapterLabel, &summary.QuestionCount)
	} else {
		err = bankDB.QueryRowContext(ctx,
			`SELECT bank_key, COALESCE(name, ''), COALESCE(subject_label, ''), COALESCE(chapter_label, ''),
			        COALESCE(question_count, 0)
			   FROM quiz_banks WHERE bank_key = ? LIMIT 1`, bankKey).
			Scan(&summary.BankKey, &summary.Name, &summary.SubjectLabel, &summary.ChapterLabel, &summary.QuestionCount)
	}
	if errors.Is(err, sql.ErrNoRows) {
		if bankKey == "" {
			return &dto.QuizTreeDTO{Bank: summary, Nodes: []dto.QuizNodeDTO{}}, nil
		}
		return nil, fmt.Errorf("quiz v2: bank %q not found", bankKey)
	}
	if err != nil {
		return nil, err
	}

	var nodes []dto.QuizNodeDTO
	rows, err := bankDB.QueryContext(ctx,
		`SELECT node_id, COALESCE(bank_key, ''), COALESCE(parent_id, ''), COALESCE(level, 0),
		        COALESCE(title, ''), COALESCE(sort_order, 0), COALESCE(question_count, 0),
		        COALESCE(identity_id, '')
		   FROM quiz_nodes WHERE bank_key = ?
		  ORDER BY COALESCE(level, 0), COALESCE(sort_order, 0), node_id`, summary.BankKey)
	if err == nil {
		for rows.Next() {
			var n dto.QuizNodeDTO
			if err := rows.Scan(&n.NodeID, &n.BankKey, &n.ParentID, &n.Level, &n.Title,
				&n.SortOrder, &n.QuestionCount, &n.IdentityID); err != nil {
				rows.Close()
				return nil, err
			}
			nodes = append(nodes, n)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	index := make(map[string]int, len(nodes))
	for i, n := range nodes {
		index[n.NodeID] = i
	}
	parentOf := make([]int, len(nodes))
	childOf := make([][]int, len(nodes))
	roots := make([]int, 0, len(nodes))
	for i := range nodes {
		parentOf[i] = -1
		pid := nodes[i].ParentID
		if pid == "" {
			roots = append(roots, i)
			continue
		}
		if pi, ok := index[pid]; ok {
			parentOf[i] = pi
			childOf[pi] = append(childOf[pi], i)
			continue
		}
		roots = append(roots, i)
	}

	// identity -> node indexes, then one pass over the bank's questions to roll counts up.
	//
	// identity → 节点下标，然后对题库的题目走一遍，把计数向上汇总。
	byIdentity := make(map[string][]int, len(nodes))
	for i, n := range nodes {
		if id := strings.TrimSpace(n.IdentityID); id != "" {
			byIdentity[id] = append(byIdentity[id], i)
		}
	}
	// touch marks a node and every ancestor of it. A question belongs to exactly one leaf, and
	// its progress is the leaf's plus every level above it, which is what makes the L1/L2/L3
	// numbers of a three-level bank add up.
	//
	// touch 标记一个节点及其全部祖先。一道题只属于一个叶子，它的进度是叶子的加上它上面每一层，
	// 这正是三层题库的 L1/L2/L3 数字能够对上的原因。
	touched := make(map[int]struct{}, 8)
	touch := func(ni int) {
		for cur := ni; cur >= 0; cur = parentOf[cur] {
			if _, seen := touched[cur]; seen {
				break
			}
			touched[cur] = struct{}{}
		}
	}
	snap, err := s.qv2LoadSnapshot(ctx, profileID)
	if err != nil {
		return nil, err
	}
	qrows, qerr := bankDB.QueryContext(ctx,
		`SELECT qid, COALESCE(subject_id, ''), COALESCE(chapter_id, '')
		   FROM quiz_questions WHERE bank_key = ?`, summary.BankKey)
	if qerr == nil {
		for qrows.Next() {
			var qid, subjectID, chapterID string
			if err := qrows.Scan(&qid, &subjectID, &chapterID); err != nil {
				break
			}
			st, hasState := snap.states[qid]
			for k := range touched {
				delete(touched, k)
			}
			// 1. The exact node the bank names for this chapter id. This is the only rule that
			//    is right for both shapes: "bank:c:<chapter_id>" for a two-level bank and
			//    "bank:c:<paper>-<chapter>" for a three-level one.
			//
			// 1. 题库为该 chapter_id 命名的确切节点。只有这条规则对两种形状都正确：
			//    两层的「库:c:<chapter_id>」与三层的「库:c:<卷>-<章>」。
			matched := false
			if chapterID != "" {
				if ni, ok := index[summary.BankKey+":c:"+chapterID]; ok && nodes[ni].BankKey == summary.BankKey {
					touch(ni)
					matched = true
				}
				// 2. Fallback for the older banks, which name a chapter by its identity
				//    (assistant's "302022-" rows): the identity is unique per bank only, so the
				//    node's own bank_key is checked before it is counted.
				//
				// 2. 老题库的兜底，它们用 identity 命名章节（assistant 的「302022-」行）：
				//    identity 只在库内唯一，因此计数前先校验节点自己的 bank_key。
				for _, ni := range byIdentity[chapterID] {
					if nodes[ni].BankKey != summary.BankKey {
						continue
					}
					touch(ni)
					matched = true
				}
			}
			// 3. A question whose chapter is not in the tree at all still belongs to its
			//    subject, so it rolls up there instead of disappearing from every level.
			//
			// 3. 章节根本不在树里的题仍然属于它的学科，因此向上汇总到学科，而不是从每一层消失。
			if !matched && subjectID != "" {
				for _, ni := range byIdentity[subjectID] {
					if nodes[ni].BankKey == summary.BankKey {
						touch(ni)
					}
				}
			}
			for ni := range touched {
				if hasState && st.Attempts > 0 {
					nodes[ni].DoneCount++
				}
				if hasState && st.Status == QuizStatusMastered {
					nodes[ni].CorrectCount++
				}
				if hasState && st.IsWrong {
					nodes[ni].WrongCount++
				}
			}
			if hasState && st.Attempts > 0 {
				summary.DoneCount++
			}
			if hasState && st.Status == QuizStatusMastered {
				summary.CorrectCount++
			}
			if hasState && st.IsWrong {
				summary.WrongCount++
			}
		}
		qrows.Close()
	}

	var build func(i int) dto.QuizNodeDTO
	build = func(i int) dto.QuizNodeDTO {
		n := nodes[i]
		if len(childOf[i]) > 0 {
			n.Children = make([]dto.QuizNodeDTO, 0, len(childOf[i]))
			for _, ci := range childOf[i] {
				n.Children = append(n.Children, build(ci))
			}
		}
		return n
	}
	tree := &dto.QuizTreeDTO{Bank: summary, Nodes: make([]dto.QuizNodeDTO, 0, len(roots))}
	for _, ri := range roots {
		tree.Nodes = append(tree.Nodes, build(ri))
	}
	return tree, nil
}

// ── Random drills ────────────────────────────────────────────────────────────────────────

// RandomQuestions samples N questions from the caller's scope and q_mode filter. When
// PreferUndone is enabled, questions with zero attempts are drawn first and attempted ones only
// fill any remaining shortfall. Shared-stem groups (A3/A4, B1) are re-arranged so members stay
// adjacent and ordered by group_seq.
//
// RandomQuestions 按指定范围与题型随机抽取 N 题。开启 PreferUndone 时优先从未做题池抽取，
// 不足再用已做题补足；抽出后通过 qv2GroupAdjacent 让 A3/A4、B1 同组题相邻且按组内序号排列。
func (s *QuizV2Service) RandomQuestions(ctx context.Context, profileID string, req dto.QuizRandomConfig) (*dto.QuizRandomResp, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	bankDB, idx, err := s.bankAndIndex()
	if err != nil {
		return nil, err
	}

	w := &qv2Where{}
	qv2ApplyScope(w, "", req.Scope, idx)
	qv2ApplyModes(w, req.QModes, nil)

	candidates, err := qv2CandidateQIDs(ctx, bankDB, w)
	if err != nil {
		return nil, err
	}
	totalInScope := len(candidates)

	count := req.Count
	if count <= 0 {
		count = 20
	}
	count = qv2ClampInt(count, 5, 100)

	if totalInScope == 0 {
		return &dto.QuizRandomResp{
			TotalInScope: 0,
			Count:        0,
			Questions:    []dto.QuizQuestionDTO{},
		}, nil
	}

	picked := make([]string, 0, count)
	if req.PreferUndone {
		doneSet, err := s.qv2QIDSet(ctx,
			`SELECT qid FROM quiz_user_state WHERE profile_id = ? AND attempt_count > 0`, profileID)
		if err != nil {
			return nil, err
		}
		undone := make([]string, 0, totalInScope)
		done := make([]string, 0, len(doneSet))
		for _, qid := range candidates {
			if _, ok := doneSet[qid]; ok {
				done = append(done, qid)
			} else {
				undone = append(undone, qid)
			}
		}
		rand.Shuffle(len(undone), func(i, j int) { undone[i], undone[j] = undone[j], undone[i] })
		rand.Shuffle(len(done), func(i, j int) { done[i], done[j] = done[j], done[i] })
		if len(undone) >= count {
			picked = append(picked, undone[:count]...)
		} else {
			picked = append(picked, undone...)
			need := count - len(picked)
			if need > len(done) {
				need = len(done)
			}
			picked = append(picked, done[:need]...)
		}
	} else {
		pool := append([]string(nil), candidates...)
		rand.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
		if len(pool) > count {
			pool = pool[:count]
		}
		picked = append(picked, pool...)
	}

	rows, err := qv2LoadQuestionsByQIDs(ctx, bankDB, picked)
	if err != nil {
		return nil, err
	}
	byQID := make(map[string]qv2QuestionRow, len(rows))
	groupOf := make(map[string]string, len(rows))
	for _, r := range rows {
		byQID[r.QID] = r
		if g := strings.TrimSpace(r.GroupKey); g != "" {
			groupOf[r.QID] = g
		}
	}
	ordered := qv2GroupAdjacent(picked, groupOf)
	orderedRows := make([]qv2QuestionRow, 0, len(ordered))
	for _, qid := range ordered {
		if r, ok := byQID[qid]; ok {
			orderedRows = append(orderedRows, r)
		}
	}
	// Keep sub-questions of the same contiguous shared-stem group in natural GroupSeq order.
	// 同一相邻题组内的子题按 group_seq 升序排列，保证病例串题阅读顺畅。
	for i := 0; i < len(orderedRows); {
		gk := strings.TrimSpace(orderedRows[i].GroupKey)
		if gk == "" {
			i++
			continue
		}
		j := i + 1
		for j < len(orderedRows) && strings.TrimSpace(orderedRows[j].GroupKey) == gk {
			j++
		}
		if j-i > 1 {
			sub := orderedRows[i:j]
			sort.SliceStable(sub, func(a, b int) bool {
				if sub[a].GroupSeq != sub[b].GroupSeq {
					return sub[a].GroupSeq < sub[b].GroupSeq
				}
				return sub[a].SortOrder < sub[b].SortOrder
			})
		}
		i = j
	}

	questions, err := s.qv2Decorate(ctx, profileID, orderedRows)
	if err != nil {
		return nil, err
	}
	return &dto.QuizRandomResp{
		TotalInScope: totalInScope,
		Count:        len(questions),
		Questions:    questions,
	}, nil
}

// ── Plan Analytics & AI Advice ───────────────────────────────────────────────────────────

type qv2ScopeMeta struct {
	QID         string
	BankKey     string
	SubjectID   string
	SubjectName string
	ChapterID   string
	ChapterName string
}

type qv2AnalyticsState struct {
	Status            int
	AttemptCount      int
	WrongCount        int
	StreakCorrect     int
	DontKnowCount     int
	PartialCount      int
	GuessedCount      int
	DirectMasterCount int
	IsWrongBook       bool
}

type qv2DailyLogRow struct {
	NewDone     int
	ReviewDone  int
	CorrectDone int
	WrongDone   int
}

// qv2PlanScopeMetas returns the lightweight per-question taxonomy metadata for one plan scope.
//
// qv2PlanScopeMetas 返回一个计划范围内每道题的轻量分类元数据，供掌握度与薄弱章节聚合使用。
func (s *QuizV2Service) qv2PlanScopeMetas(ctx context.Context, bankDB *sql.DB, plan dto.QuizPlanDTO, idx *qv2NodeIndex) ([]qv2ScopeMeta, error) {
	w := &qv2Where{}
	qv2ApplyScope(w, "", plan.Scope, idx)
	qv2ApplyModes(w, plan.QModes, plan.TypeStrs)
	q := `SELECT qid, COALESCE(bank_key, ''), COALESCE(subject_id, ''), COALESCE(subject_name, ''),
	             COALESCE(chapter_id, ''), COALESCE(chapter_name, '')
	        FROM quiz_questions` + w.clause() + ` ORDER BY ` + qv2DefaultOrder + ` LIMIT ?`
	args := append(append([]any{}, w.args...), qv2CandidateLimit)
	rows, err := bankDB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]qv2ScopeMeta, 0, 256)
	for rows.Next() {
		var m qv2ScopeMeta
		if err := rows.Scan(&m.QID, &m.BankKey, &m.SubjectID, &m.SubjectName, &m.ChapterID, &m.ChapterName); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// GetPlanAnalytics computes the four-chart analytics dashboard for one study plan:
// mastery distribution, 14-day trend, 7-day FSRS forecast, top-8 weak nodes and KPI summary.
//
// GetPlanAnalytics 计算一个学习任务的四图分析仪表盘：掌握度四档分布、近 14 天学习趋势、
// 未来 7 天 FSRS 负荷预测、薄弱章节 Top 8 与汇总 KPI。
func (s *QuizV2Service) GetPlanAnalytics(ctx context.Context, profileID, planID string) (*dto.QuizPlanAnalyticsDTO, error) {
	profileID = strings.TrimSpace(profileID)
	planID = strings.TrimSpace(planID)
	if profileID == "" || planID == "" {
		return nil, errors.New("quiz v2: profile id and plan id required")
	}
	row, err := s.qv2LoadPlanRow(ctx, profileID, planID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("%w: %s", ErrQuizPlanNotFound, planID)
	}
	bankDB, idx, err := s.bankAndIndex()
	if err != nil {
		return nil, err
	}
	userDB, err := s.user()
	if err != nil {
		return nil, err
	}

	snap, err := s.qv2LoadSnapshot(ctx, profileID)
	if err != nil {
		return nil, err
	}
	planDTO, err := s.qv2PlanStats(ctx, profileID, *row, snap)
	if err != nil {
		return nil, err
	}
	metas, err := s.qv2PlanScopeMetas(ctx, bankDB, planDTO, idx)
	if err != nil {
		return nil, err
	}

	// Load full per-question states and SRS cards for this profile once.
	// 一次性读取本档案的全部作答状态与 SRS 卡片。
	stateMap := make(map[string]qv2AnalyticsState, len(snap.states))
	stRows, err := userDB.QueryContext(ctx,
		`SELECT qid, status, attempt_count, wrong_count, streak_correct,
		        COALESCE(dont_know_count, 0), COALESCE(partial_count, 0),
		        COALESCE(guessed_count, 0), COALESCE(direct_master_count, 0), is_wrong_book
		   FROM quiz_user_state WHERE profile_id = ?`, profileID)
	if err != nil {
		return nil, err
	}
	for stRows.Next() {
		var qid string
		var st qv2AnalyticsState
		var wrongBook int
		if err := stRows.Scan(&qid, &st.Status, &st.AttemptCount, &st.WrongCount, &st.StreakCorrect,
			&st.DontKnowCount, &st.PartialCount, &st.GuessedCount, &st.DirectMasterCount, &wrongBook); err != nil {
			stRows.Close()
			return nil, err
		}
		st.IsWrongBook = wrongBook != 0
		stateMap[qid] = st
	}
	if err := stRows.Err(); err != nil {
		stRows.Close()
		return nil, err
	}
	stRows.Close()

	cardMap := make(map[string]FSRSCard, len(snap.cards))
	cRows, err := userDB.QueryContext(ctx,
		`SELECT qid, state, stability, difficulty, reps, lapses, due_at, last_review_at
		   FROM quiz_srs_cards WHERE profile_id = ?`, profileID)
	if err != nil {
		return nil, err
	}
	for cRows.Next() {
		var qid string
		var c FSRSCard
		if err := cRows.Scan(&qid, &c.State, &c.Stability, &c.Difficulty, &c.Reps,
			&c.Lapses, &c.DueAt, &c.LastReviewAt); err != nil {
			cRows.Close()
			return nil, err
		}
		cardMap[qid] = c
	}
	if err := cRows.Err(); err != nil {
		cRows.Close()
		return nil, err
	}
	cRows.Close()

	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	todayYmd, dayStartUnix, _ := qv2StudyDayBoundsInTZ(time.Now().Unix(), prefs.RefreshHour, prefs.Timezone)
	dayBounds := make([]int64, 8)
	for i := 0; i < 8; i++ {
		dayBounds[i] = dayStartUnix + int64(i)*fsrsDaySeconds
	}

	forecast := make([]dto.QuizAnalyticsForecastDTO, 7)
	forecastLabels := [7]string{"今日", "明天", "后天", "第4天", "第5天", "第6天", "第7天"}
	for i := 0; i < 7; i++ {
		forecast[i] = dto.QuizAnalyticsForecastDTO{
			DayOffset: i,
			Label:     forecastLabels[i],
		}
	}

	// Count distinct subjects in scope so multi-subject plans disambiguate identically named
	// chapters (e.g. "第一章 绪论") by prefixing the subject name.
	// 统计范围内不同学科数，跨学科计划给章节名加上学科前缀以消除同名歧义。
	distinctSubjects := make(map[string]struct{}, 8)
	for _, m := range metas {
		sk := qv2FirstNonEmpty(m.SubjectID, m.SubjectName)
		if sk != "" {
			distinctSubjects[sk] = struct{}{}
		}
	}
	multiSubject := len(distinctSubjects) > 1

	type nodeAgg struct {
		nodeID       string
		title        string
		bankKey      string
		totalCount   int
		doneCount    int
		correctCount int
	}
	nodeMap := make(map[string]*nodeAgg, 32)

	mastery := dto.QuizAnalyticsMasteryDTO{Total: len(metas)}
	var behavior dto.QuizPlanBehaviorStatsDTO
	var scopeDone, scopeCorrect, scopeWrongBook int

	for _, m := range metas {
		st, hasState := stateMap[m.QID]
		attempted := hasState && st.AttemptCount > 0
		card, hasCard := cardMap[m.QID]
		if hasState {
			behavior.DontKnowCount += st.DontKnowCount
			behavior.PartialCount += st.PartialCount
			behavior.GuessedCount += st.GuessedCount
			behavior.DirectMasterCount += st.DirectMasterCount
		}

		// Exact 4-way mutually exclusive mastery classification; sum strictly equals Total.
		// 精确互斥的四档掌握度分类，四者之和严格等于 Total。
		switch {
		case !hasCard && !attempted:
			mastery.Unlearned++
		case (hasCard && (card.Stability >= 21 ||
			(card.DueAt > 0 && card.LastReviewAt > 0 && card.DueAt-card.LastReviewAt >= 21*fsrsDaySeconds))) ||
			(!hasCard && hasState && st.Status == QuizStatusMastered && st.StreakCorrect >= 2):
			mastery.Mastered++
		case hasCard && card.State == FSRSStateReview:
			mastery.Reviewing++
		default:
			mastery.Learning++
		}

		if attempted {
			scopeDone++
			if st.Status == QuizStatusMastered {
				scopeCorrect++
			}
		}
		if hasState && st.IsWrongBook {
			scopeWrongBook++
		}

		// 7-day FSRS load forecast (exclude permanently graduated cards with stability >= 3000).
		// 未来 7 天负荷预测（排除 stability >= 3000 的永久毕业卡）。
		if hasCard && card.Stability < 3000 && card.DueAt > 0 {
			if card.DueAt < dayBounds[1] {
				forecast[0].DueCount++
			} else if card.DueAt < dayBounds[7] {
				for d := 1; d < 7; d++ {
					if card.DueAt >= dayBounds[d] && card.DueAt < dayBounds[d+1] {
						forecast[d].DueCount++
						break
					}
				}
			}
		}

		// Per-chapter aggregation for weak-node ranking.
		// 按章节聚合薄弱节点统计。
		var groupKey, nodeID, title string
		switch {
		case m.ChapterID != "":
			groupKey = m.BankKey + "\x00c\x00" + m.SubjectID + "\x00" + m.ChapterID
			nodeID = m.ChapterID
		case m.ChapterName != "":
			groupKey = m.BankKey + "\x00cn\x00" + m.SubjectID + "\x00" + m.ChapterName
			nodeID = m.ChapterName
		case m.SubjectID != "":
			groupKey = m.BankKey + "\x00s\x00" + m.SubjectID
			nodeID = m.SubjectID
		default:
			groupKey = m.BankKey + "\x00b"
			nodeID = qv2FirstNonEmpty(m.SubjectName, m.BankKey)
		}
		agg, ok := nodeMap[groupKey]
		if !ok {
			if m.ChapterName != "" {
				if multiSubject && m.SubjectName != "" && m.SubjectName != m.ChapterName {
					title = m.SubjectName + " · " + m.ChapterName
				} else {
					title = m.ChapterName
				}
			} else {
				title = qv2FirstNonEmpty(m.ChapterID, m.SubjectName, m.SubjectID, m.BankKey)
			}
			agg = &nodeAgg{
				nodeID:  nodeID,
				title:   title,
				bankKey: m.BankKey,
			}
			nodeMap[groupKey] = agg
		}
		agg.totalCount++
		if attempted {
			agg.doneCount++
			if st.Status == QuizStatusMastered {
				agg.correctCount++
			}
		}
	}

	weakNodes := make([]dto.QuizAnalyticsNodeStatDTO, 0, len(nodeMap))
	for _, agg := range nodeMap {
		if agg.doneCount < 1 {
			continue
		}
		wrongCnt := agg.doneCount - agg.correctCount
		acc := qv2Round2(float64(agg.correctCount) * 100.0 / float64(agg.doneCount))
		weakNodes = append(weakNodes, dto.QuizAnalyticsNodeStatDTO{
			NodeID:       agg.nodeID,
			Title:        agg.title,
			BankKey:      agg.bankKey,
			TotalCount:   agg.totalCount,
			DoneCount:    agg.doneCount,
			CorrectCount: agg.correctCount,
			WrongCount:   wrongCnt,
			Accuracy:     acc,
		})
	}
	sort.Slice(weakNodes, func(i, j int) bool {
		if weakNodes[i].Accuracy != weakNodes[j].Accuracy {
			return weakNodes[i].Accuracy < weakNodes[j].Accuracy
		}
		if weakNodes[i].WrongCount != weakNodes[j].WrongCount {
			return weakNodes[i].WrongCount > weakNodes[j].WrongCount
		}
		if weakNodes[i].DoneCount != weakNodes[j].DoneCount {
			return weakNodes[i].DoneCount > weakNodes[j].DoneCount
		}
		return weakNodes[i].NodeID < weakNodes[j].NodeID
	})
	if len(weakNodes) > 8 {
		weakNodes = weakNodes[:8]
	}

	// Daily logs for 14-day trend, active-day average, and streak calculation.
	// 读取每日学习日志，用于近 14 天趋势、学习日均题量与连续学习天数计算。
	logsByDay := make(map[string]qv2DailyLogRow, 32)
	logRows, err := userDB.QueryContext(ctx,
		`SELECT day_ymd, COALESCE(new_done, 0), COALESCE(review_done, 0),
		        COALESCE(correct_done, 0), COALESCE(wrong_done, 0)
		   FROM quiz_plan_daily_logs
		  WHERE profile_id = ? AND plan_id = ?`, profileID, planID)
	if err != nil {
		return nil, err
	}
	for logRows.Next() {
		var ymd string
		var l qv2DailyLogRow
		if err := logRows.Scan(&ymd, &l.NewDone, &l.ReviewDone, &l.CorrectDone, &l.WrongDone); err != nil {
			logRows.Close()
			return nil, err
		}
		logsByDay[ymd] = l
	}
	if err := logRows.Err(); err != nil {
		logRows.Close()
		return nil, err
	}
	logRows.Close()

	trend := make([]dto.QuizAnalyticsDayDTO, 0, 14)
	activeDays14 := 0
	totalDone14 := 0
	for offset := -13; offset <= 0; offset++ {
		day := time.Unix(dayStartUnix+int64(offset)*fsrsDaySeconds, 0)
		ymd := day.Format(qv2DayLayout)
		l := logsByDay[ymd]
		var acc float64
		if denom := l.CorrectDone + l.WrongDone; denom > 0 {
			acc = qv2Round2(float64(l.CorrectDone) * 100.0 / float64(denom))
		}
		if daySum := l.NewDone + l.ReviewDone; daySum > 0 {
			activeDays14++
			totalDone14 += daySum
		}
		trend = append(trend, dto.QuizAnalyticsDayDTO{
			DayYmd:      ymd,
			Label:       day.Format("01/02"),
			NewDone:     l.NewDone,
			ReviewDone:  l.ReviewDone,
			CorrectDone: l.CorrectDone,
			WrongDone:   l.WrongDone,
			Accuracy:    acc,
		})
	}

	dayActive := func(ymd string) bool {
		l, ok := logsByDay[ymd]
		return ok && (l.NewDone+l.ReviewDone > 0 || l.CorrectDone+l.WrongDone > 0)
	}
	streak := 0
	startOffset := 0
	if !dayActive(todayYmd) {
		startOffset = -1
	}
	for offset := startOffset; ; offset-- {
		ymd := time.Unix(dayStartUnix+int64(offset)*fsrsDaySeconds, 0).Format(qv2DayLayout)
		if !dayActive(ymd) {
			break
		}
		streak++
	}

	summary := dto.QuizAnalyticsSummaryDTO{
		TotalDone:        scopeDone,
		StreakDays:       streak,
		WrongBookInScope: scopeWrongBook,
	}
	if scopeDone > 0 {
		summary.OverallAccuracy = qv2Round2(float64(scopeCorrect) * 100.0 / float64(scopeDone))
	}
	if activeDays14 > 0 {
		summary.AvgDaily = qv2Round2(float64(totalDone14) / float64(activeDays14))
	}
	if mastery.Unlearned > 0 {
		daily := planDTO.DailyNew
		if daily < 1 {
			daily = 1
		}
		summary.EstimatedFinishDays = int(math.Ceil(float64(mastery.Unlearned) / float64(daily)))
	}

	out := &dto.QuizPlanAnalyticsDTO{
		Plan:       planDTO,
		Summary:    summary,
		Mastery:    mastery,
		Behavior:   behavior,
		Trend14d:   trend,
		Forecast7d: forecast,
		WeakNodes:  weakNodes,
	}
	if advice, _, ok, err := s.GetPlanAIAdviceCache(ctx, profileID, planID, todayYmd); err == nil && ok {
		out.CachedAdvice = advice
		out.AdviceDayYmd = todayYmd
	}
	return out, nil
}

// GetPlanAIAdviceCache loads the cached AI study advice for a profile, plan and calendar day.
//
// GetPlanAIAdviceCache 读取某档案某计划在指定日期的 AI 诊断缓存。
func (s *QuizV2Service) GetPlanAIAdviceCache(ctx context.Context, profileID, planID, dayYmd string) (advice string, model string, ok bool, err error) {
	db, err := s.user()
	if err != nil {
		return "", "", false, err
	}
	err = db.QueryRowContext(ctx,
		`SELECT COALESCE(advice_text, ''), COALESCE(model, '')
		   FROM quiz_plan_ai_advice
		  WHERE profile_id = ? AND plan_id = ? AND day_ymd = ?`,
		profileID, planID, dayYmd).Scan(&advice, &model)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	if strings.TrimSpace(advice) == "" {
		return "", "", false, nil
	}
	return advice, model, true, nil
}

// SavePlanAIAdviceCache upserts today's AI study diagnosis into quiz-user.sqlite3.
//
// SavePlanAIAdviceCache 将生成的 AI 学习诊断建议写入 quiz-user.sqlite3 缓存表。
func (s *QuizV2Service) SavePlanAIAdviceCache(ctx context.Context, profileID, planID, dayYmd, advice, model string) error {
	db, err := s.user()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx,
		`INSERT INTO quiz_plan_ai_advice (profile_id, plan_id, day_ymd, advice_text, model, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(profile_id, plan_id, day_ymd) DO UPDATE SET
		   advice_text = excluded.advice_text,
		   model = excluded.model,
		   updated_at = excluded.updated_at`,
		profileID, planID, dayYmd, advice, model, time.Now().Unix())
	return err
}

// ── Shared AI explanations ────────────────────────────────────────────────────────────────

// qv2ExplainCall is one in-flight AI explanation shared by every concurrent request for the
// same qid. resp and err are written before done is closed, so a waiter that receives from
// done reads them without taking the mutex again.
//
// qv2ExplainCall 是同一道题的所有并发请求共享的一次 AI 讲解生成。resp 与 err 在 done 关闭之前写入，
// 因此从 done 收到信号的等待者无需再次加锁即可读取。
type qv2ExplainCall struct {
	done chan struct{}
	resp *dto.QuizQuestionAIExplainResp
	err  error
}

// qv2AIExplainQIDs returns the qid set that already holds a shared AI explanation. The read is
// chunked because SQLite caps the number of bound variables per statement.
//
// qv2AIExplainQIDs 返回已有共享 AI 讲解的 qid 集合。读取按批切分，因为 SQLite 限制单条语句的绑定变量数。
func (s *QuizV2Service) qv2AIExplainQIDs(ctx context.Context, qids []string) (map[string]struct{}, error) {
	out := make(map[string]struct{}, len(qids))
	qids = qv2TrimList(qids)
	if len(qids) == 0 {
		return out, nil
	}
	db, err := s.user()
	if err != nil {
		return out, err
	}
	for _, chunk := range qv2Chunks(qids, 500) {
		rows, err := db.QueryContext(ctx,
			`SELECT qid FROM quiz_question_ai_explain WHERE qid IN `+qv2In(len(chunk)),
			qv2AnyStrings(chunk)...)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var qid string
			if err := rows.Scan(&qid); err != nil {
				rows.Close()
				return out, err
			}
			out[qid] = struct{}{}
		}
		rows.Close()
	}
	return out, nil
}

// GetQuestionByID loads one complete question from the read-only bank, including the shared stem
// and shared options of its group. It carries no profile state: the AI explainer reasons about
// the question itself, and every reader gets the same text.
//
// GetQuestionByID 从只读题库加载一道完整题目，含题组的共用题干与共用选项。它不携带档案状态：
// AI 讲解推理的是题目本身，每位读者得到同一份正文。
func (s *QuizV2Service) GetQuestionByID(ctx context.Context, qid string) (*dto.QuizQuestionDTO, error) {
	qid = strings.TrimSpace(qid)
	if qid == "" {
		return nil, ErrQuizQuestionNotFound
	}
	row, err := s.qv2BankQuestion(ctx, qid)
	if err != nil {
		if errors.Is(err, ErrQuizQuestionNotFound) {
			return nil, ErrQuizQuestionNotFound
		}
		return nil, err
	}
	db, err := s.bank()
	if err != nil {
		return nil, err
	}
	groups, err := s.qv2LoadGroups(ctx, db, []string{row.GroupKey})
	if err != nil {
		return nil, err
	}
	q := qv2QuestionDTO(*row, groups)
	return &q, nil
}

// qv2LoadAIExplain reads one cached explanation without touching the Cached flag, which is
// request-scoped and decided by the caller.
//
// qv2LoadAIExplain 读取一条缓存的讲解，但不改动 Cached 标志——那个标志属于单次请求，由调用方决定。
func (s *QuizV2Service) qv2LoadAIExplain(ctx context.Context, qid string) (*dto.QuizQuestionAIExplainResp, bool, error) {
	qid = strings.TrimSpace(qid)
	if qid == "" {
		return nil, false, nil
	}
	db, err := s.user()
	if err != nil {
		return nil, false, err
	}
	var content, model string
	var verified int
	var createdAt int64
	err = db.QueryRowContext(ctx,
		`SELECT content, verified, model, created_at FROM quiz_question_ai_explain WHERE qid = ?`,
		qid).Scan(&content, &verified, &model, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &dto.QuizQuestionAIExplainResp{
		QID:       qid,
		Content:   content,
		Verified:  verified != 0,
		Model:     model,
		CreatedAt: createdAt,
	}, true, nil
}

// GetQuestionAIExplain returns the shared explanation of one question, if any. found is false
// when the question simply has not been explained yet; that is not an error.
//
// GetQuestionAIExplain 返回某道题的共享讲解（若已存在）。found 为 false 只表示还没有人生成过，
// 这不是错误。
func (s *QuizV2Service) GetQuestionAIExplain(ctx context.Context, qid string) (*dto.QuizQuestionAIExplainResp, bool, error) {
	resp, ok, err := s.qv2LoadAIExplain(ctx, qid)
	if err != nil || !ok {
		return resp, ok, err
	}
	resp.Cached = true
	return resp, true, nil
}

// SaveQuestionAIExplain stores a generated explanation and returns the created_at of the row
// that actually took effect. ON CONFLICT DO NOTHING makes the first writer win: a second
// generator racing on the same qid never overwrites an explanation readers may already have seen.
//
// SaveQuestionAIExplain 保存生成的讲解，并返回真正生效那一行的 created_at。
// ON CONFLICT DO NOTHING 让第一个写入者胜出：同一道题上竞争的第二位生成者绝不会覆盖读者可能已经看过的讲解。
func (s *QuizV2Service) SaveQuestionAIExplain(ctx context.Context, qid, content string, verified bool, model, createdBy string) (int64, error) {
	qid = strings.TrimSpace(qid)
	if qid == "" {
		return 0, ErrQuizQuestionNotFound
	}
	db, err := s.user()
	if err != nil {
		return 0, err
	}
	_, err = db.ExecContext(ctx,
		`INSERT INTO quiz_question_ai_explain (qid, content, verified, model, created_at, created_by)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(qid) DO NOTHING`,
		qid, content, qv2BoolToInt(verified), model, time.Now().Unix(), createdBy)
	if err != nil {
		return 0, err
	}
	var createdAt int64
	if err := db.QueryRowContext(ctx,
		`SELECT created_at FROM quiz_question_ai_explain WHERE qid = ?`, qid).Scan(&createdAt); err != nil {
		return 0, err
	}
	return createdAt, nil
}

// GetOrGenerateQuestionAIExplain returns the shared explanation of a question, generating it
// once when the cache is cold. Concurrent requests for the same qid are merged: the first one
// generates, the rest wait for its answer instead of paying for a second model call.
//
// GetOrGenerateQuestionAIExplain 返回某道题的共享讲解，缓存未命中时生成一次。同一道题的并发请求
// 会被合并：第一个生成，其余等待它的结果，而不是再付一次模型调用。
func (s *QuizV2Service) GetOrGenerateQuestionAIExplain(ctx context.Context, routes []AskRoute, qid, createdBy string, selfVerify bool) (*dto.QuizQuestionAIExplainResp, error) {
	return s.GetOrGenerateQuestionAIExplainStream(ctx, routes, qid, createdBy, selfVerify, nil)
}

// GetOrGenerateQuestionAIExplainStream is the streaming variant of GetOrGenerateQuestionAIExplain.
// Cache hits immediately emit a done event; concurrent waiters emit a waiting stage before
// receiving done (cached=true); the leader streams stage/thinking/delta events, persists the
// result, and emits done.
//
// GetOrGenerateQuestionAIExplainStream 是流式版本的共享 AI 讲解获取/生成入口：
// 缓存命中直接发 done；并发等待方发 stage 后等待首位落盘发 done（cached: true）；
// 首位执行流式生成、落盘并发出 done。
func (s *QuizV2Service) GetOrGenerateQuestionAIExplainStream(ctx context.Context, routes []AskRoute, qid, createdBy string, selfVerify bool, emit func(QuizAIExplainEvent)) (*dto.QuizQuestionAIExplainResp, error) {
	qid = strings.TrimSpace(qid)
	if qid == "" {
		return nil, ErrQuizQuestionNotFound
	}
	send := func(ev QuizAIExplainEvent) {
		if emit != nil {
			emit(ev)
		}
	}
	cached, found, err := s.GetQuestionAIExplain(ctx, qid)
	if err != nil {
		return nil, err
	}
	if found {
		send(QuizAIExplainEvent{Type: "done", Resp: cached})
		return cached, nil
	}

	s.explainMu.Lock()
	if s.explainCalls == nil {
		s.explainCalls = make(map[string]*qv2ExplainCall)
	}
	if call, running := s.explainCalls[qid]; running {
		s.explainMu.Unlock()
		send(QuizAIExplainEvent{
			Type:  "stage",
			Icon:  "hourglass",
			Stage: "已有同伴正在生成本题讲解，等待共享结果…",
		})
		select {
		case <-call.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if call.err != nil {
			return nil, call.err
		}
		if call.resp == nil {
			return nil, errors.New("quiz v2: AI explanation unavailable")
		}
		resp := *call.resp
		resp.Cached = true
		send(QuizAIExplainEvent{Type: "done", Resp: &resp})
		return &resp, nil
	}
	call := &qv2ExplainCall{done: make(chan struct{})}
	s.explainCalls[qid] = call
	s.explainMu.Unlock()

	resp, genErr := s.qv2GenerateQuestionAIExplainStream(ctx, routes, qid, createdBy, selfVerify, emit)

	s.explainMu.Lock()
	delete(s.explainCalls, qid)
	s.explainMu.Unlock()
	call.resp, call.err = resp, genErr
	close(call.done)

	if genErr != nil {
		return nil, genErr
	}
	send(QuizAIExplainEvent{Type: "done", Resp: resp})
	return resp, nil
}

// qv2GenerateQuestionAIExplainStream runs the model, persists the result and returns the row that
// is actually stored. Re-reading matters: if another process won the insert, the returned text has
// to be the text the cache holds, not the one this process happened to generate.
//
// qv2GenerateQuestionAIExplainStream 调用模型、落盘并返回真正存入的那一行。重新读取很关键：
// 若另一个进程抢先写入，返回的正文必须是缓存里的那一份，而不是本进程碰巧生成的那一份。
func (s *QuizV2Service) qv2GenerateQuestionAIExplainStream(ctx context.Context, routes []AskRoute, qid, createdBy string, selfVerify bool, emit func(QuizAIExplainEvent)) (*dto.QuizQuestionAIExplainResp, error) {
	q, err := s.GetQuestionByID(ctx, qid)
	if err != nil {
		return nil, err
	}
	content, verified, model, err := GenerateQuestionAIExplainStream(ctx, routes, q, selfVerify, emit)
	if err != nil {
		return nil, err
	}
	createdAt, err := s.SaveQuestionAIExplain(ctx, qid, content, verified, model, createdBy)
	if err != nil {
		// The reader waited for this text; a failed cache write must not throw it away.
		// 读者已经等到了这份正文；缓存写入失败不该把它丢掉。
		s.logger.Warn("quiz v2: AI explanation cache save failed",
			zap.String("qid", qid), zap.Error(err))
		return &dto.QuizQuestionAIExplainResp{
			QID:      qid,
			Content:  content,
			Verified: verified,
			Model:    model,
		}, nil
	}
	if stored, ok, loadErr := s.qv2LoadAIExplain(ctx, qid); loadErr == nil && ok {
		return stored, nil
	}
	return &dto.QuizQuestionAIExplainResp{
		QID:       qid,
		Content:   content,
		Verified:  verified,
		Model:     model,
		CreatedAt: createdAt,
	}, nil
}

// ── Leaderboard ──────────────────────────────────────────────────────────────────────────

// qv2LeaderboardMinAccuracyDone is how many answered questions a profile needs before it can be
// ranked by accuracy. Below it one lucky answer would top the board.
//
// qv2LeaderboardMinAccuracyDone 是按正确率排名所需的最少做题数。低于它时，一次蒙对就能登上榜首。
const qv2LeaderboardMinAccuracyDone = 20

// qv2MaskPassphrase masks one passphrase for public display. The plaintext must never leave the
// server, so every branch returns a string that cannot be turned back into the passphrase.
//
// qv2MaskPassphrase 为公开展示脱敏一个口令。明文绝不能离开服务端，因此每个分支返回的字符串
// 都无法还原成口令。
func qv2MaskPassphrase(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "****"
	}
	runes := []rune(p)
	firstDash, lastDash := -1, -1
	for i, r := range runes {
		if r == '-' {
			if firstDash < 0 {
				firstDash = i
			}
			lastDash = i
		}
	}
	if firstDash > 0 {
		prefix, suffix := runes[:firstDash], runes[lastDash+1:]
		if len(prefix) <= 4 && len(suffix) >= 4 {
			return string(prefix) + "-****-" + string(suffix)
		}
	}
	if len(runes) > 4 {
		return string(runes[:2]) + "****" + string(runes[len(runes)-2:])
	}
	return "****"
}

// qv2LeaderboardProfile is one active passphrase as the leaderboard sees it.
//
// qv2LeaderboardProfile 是排行榜视角下的一条活跃口令。
type qv2LeaderboardProfile struct {
	profileID string
	slot      int
	maskedKey string
}

// qv2LeaderboardRow is one profile's aggregated progress plus the identity shown on the board.
//
// qv2LeaderboardRow 是一个档案的聚合进度及其在榜单上展示的身份。
type qv2LeaderboardRow struct {
	profile            qv2LeaderboardProfile
	nickname           string
	done               int
	correct            int
	totalAttempts      int
	accuracy           float64
	todayPlanTarget    int
	todayPlanDone      int
	todayPlanCompleted bool
	hasActivePlan      bool
}

// qv2LeaderboardDisplayName picks the public name: the reader's nickname when set, otherwise the
// masked passphrase with its slot number.
//
// qv2LeaderboardDisplayName 选择公开名称：有昵称用昵称，否则用带序号与脱敏口令的默认名。
func qv2LeaderboardDisplayName(nickname string, slot int, maskedKey string) string {
	if nickname != "" {
		return nickname
	}
	return fmt.Sprintf("口令 #%d · %s", slot, maskedKey)
}

func (s *QuizV2Service) qv2ProfilePlanProgress(ctx context.Context, profileID string, now int64, refreshHour int) (target, done int, completed, hasActive bool) {
	db, err := s.user()
	if err != nil {
		return 0, 0, false, false
	}
	var row qv2PlanRow
	err = db.QueryRowContext(ctx,
		`SELECT plan_id, name, scope_json, q_modes_json, type_strs_json, daily_new, daily_review,
		        COALESCE(skip_tomorrow, 1), is_active, created_at, updated_at
		   FROM quiz_plans WHERE profile_id = ? AND is_active = 1 LIMIT 1`, profileID).
		Scan(&row.PlanID, &row.Name, &row.ScopeJSON, &row.QModesJSON, &row.TypeStrsJSON, &row.DailyNew,
			&row.DailyReview, &row.SkipTomorrow, &row.IsActive, &row.CreatedAt, &row.UpdatedAt)
	if err != nil {
		return 0, 0, false, false
	}
	if snap, snapErr := s.qv2LoadSnapshot(ctx, profileID); snapErr == nil {
		if planDTO, planErr := s.qv2PlanStatsInternal(ctx, profileID, row, snap, false); planErr == nil {
			target = planDTO.DailyNew + min(planDTO.DailyReview, planDTO.TodayReviewDone+planDTO.TodayRemReview)
			done = planDTO.TodayNewDone + planDTO.TodayReviewDone
			completed = target > 0 && done >= target
			return target, done, completed, true
		}
	}
	newDone, revDone, _, _, _ := s.qv2TodayLog(ctx, profileID, row.PlanID, now, refreshHour)
	target = row.DailyNew + row.DailyReview
	done = newDone + revDone
	completed = target > 0 && done >= target
	return target, done, completed, true
}

// GetLeaderboard aggregates every active passphrase into one ranking. Only profiles that are
// still configured can appear: removing a passphrase revokes its cookies and its row.
//
// GetLeaderboard 把所有活跃口令聚合成一份排名。只有仍在配置中的档案能上榜：删掉一条口令会同时
// 吊销它的 Cookie 与榜单行。
func (s *QuizV2Service) GetLeaderboard(ctx context.Context, currentProfileID, rangeKey, sortKey string) (*dto.QuizLeaderboardResp, error) {
	currentProfileID = strings.TrimSpace(currentProfileID)
	if currentProfileID == "" {
		currentProfileID = "default"
	}
	rangeKey = strings.ToLower(strings.TrimSpace(rangeKey))
	if rangeKey != "7d" {
		rangeKey = "all"
	}
	sortKey = strings.ToLower(strings.TrimSpace(sortKey))
	if sortKey != "accuracy" {
		sortKey = "done"
	}

	profiles := make([]qv2LeaderboardProfile, 0, 8)
	byID := make(map[string]qv2LeaderboardProfile, 8)
	for i, p := range s.cfg.AllQuizPassphrases() {
		entry := qv2LeaderboardProfile{profileID: qv2ProfileID(p), slot: i + 1, maskedKey: qv2MaskPassphrase(p)}
		profiles = append(profiles, entry)
		byID[entry.profileID] = entry
	}
	if len(profiles) == 0 {
		// No gate: everybody shares the default profile, and there is exactly one row to show.
		// 未设门禁：所有人共用 default 档案，榜单上也只有这一行。
		entry := qv2LeaderboardProfile{profileID: currentProfileID, slot: 1, maskedKey: "default"}
		profiles = append(profiles, entry)
		byID[entry.profileID] = entry
	}
	meProfile, meActive := byID[currentProfileID]
	if !meActive {
		// A direct service call may name a profile the config no longer holds. Its row is gone
		// from the board, but Me still has to carry an identity rather than stay null.
		// 直接调用服务时可能传入配置里已不存在的档案。它的榜单行已经消失，但 Me 仍要带上身份而不是留空。
		meProfile = qv2LeaderboardProfile{profileID: currentProfileID, slot: 0, maskedKey: "****"}
	}

	db, err := s.user()
	if err != nil {
		return nil, err
	}

	ids := make([]string, 0, len(profiles)+1)
	for _, p := range profiles {
		ids = append(ids, p.profileID)
	}
	if !meActive {
		ids = append(ids, currentProfileID)
	}
	nicknames := make(map[string]string, len(ids))
	refreshHours := make(map[string]int, len(ids))
	for _, id := range ids {
		refreshHours[id] = 2
	}
	for _, chunk := range qv2Chunks(ids, qv2ChunkSize) {
		rows, err := db.QueryContext(ctx,
			`SELECT profile_id, prefs_json FROM quiz_user_prefs WHERE profile_id IN `+qv2In(len(chunk)),
			qv2AnyStrings(chunk)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, raw string
			if err := rows.Scan(&id, &raw); err != nil {
				rows.Close()
				return nil, err
			}
			var prefs dto.QuizUserPrefs
			if json.Unmarshal([]byte(raw), &prefs) == nil {
				nicknames[id] = qv2SanitizeNickname(prefs.Nickname)
				if prefs.RefreshHour != nil {
					refreshHours[id] = qv2ClampInt(*prefs.RefreshHour, 0, 6)
				}
			}
		}
		rows.Close()
	}

	type statAgg struct {
		done          int
		correct       int
		totalAttempts int
	}
	stats := make(map[string]statAgg, len(profiles))
	now := time.Now().Unix()

	if rangeKey == "all" {
		rows, err := db.QueryContext(ctx,
			`SELECT profile_id, COUNT(*),
			        COALESCE(SUM(attempt_count), 0),
			        COALESCE(SUM(CASE WHEN wrong_count > 0 THEN wrong_count WHEN last_correct = 0 THEN 1 ELSE 0 END), 0)
			   FROM quiz_user_state
			  WHERE attempt_count > 0
			  GROUP BY profile_id`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			var done, attempts, wrong int
			if err := rows.Scan(&id, &done, &attempts, &wrong); err != nil {
				rows.Close()
				return nil, err
			}
			stats[id] = statAgg{
				done:          done,
				correct:       max(0, attempts-wrong),
				totalAttempts: attempts,
			}
		}
		rows.Close()
	} else {
		// 7d: prefer quiz_profile_daily_stats per profile study-day window, with fallback to
		// quiz_user_state for legacy rows created before daily stats existed.
		type dailyRow struct {
			dayYmd   string
			attempts int
			correct  int
		}
		dailyByProfile := make(map[string][]dailyRow, len(profiles))
		earliestYmd := time.Unix(now-8*fsrsDaySeconds, 0).Format(qv2DayLayout)
		dRows, err := db.QueryContext(ctx,
			`SELECT profile_id, day_ymd, COALESCE(attempts, 0), COALESCE(correct_count, 0)
			   FROM quiz_profile_daily_stats
			  WHERE day_ymd >= ?`, earliestYmd)
		if err != nil {
			return nil, err
		}
		for dRows.Next() {
			var id, ymd string
			var att, corr int
			if err := dRows.Scan(&id, &ymd, &att, &corr); err != nil {
				dRows.Close()
				return nil, err
			}
			dailyByProfile[id] = append(dailyByProfile[id], dailyRow{dayYmd: ymd, attempts: att, correct: corr})
		}
		dRows.Close()

		state7d := make(map[string]statAgg, len(profiles))
		sRows, err := db.QueryContext(ctx,
			`SELECT profile_id, COUNT(*),
			        COALESCE(SUM(attempt_count), 0),
			        COALESCE(SUM(CASE WHEN wrong_count > 0 THEN wrong_count WHEN last_correct = 0 THEN 1 ELSE 0 END), 0)
			   FROM quiz_user_state
			  WHERE attempt_count > 0 AND updated_at >= ?
			  GROUP BY profile_id`, now-7*fsrsDaySeconds)
		if err != nil {
			return nil, err
		}
		for sRows.Next() {
			var id string
			var done, attempts, wrong int
			if err := sRows.Scan(&id, &done, &attempts, &wrong); err != nil {
				sRows.Close()
				return nil, err
			}
			state7d[id] = statAgg{
				done:          done,
				correct:       max(0, attempts-wrong),
				totalAttempts: attempts,
			}
		}
		sRows.Close()

		for _, p := range profiles {
			rh := refreshHours[p.profileID]
			startYmd, _, _ := qv2StudyDayBounds(now-6*fsrsDaySeconds, rh)
			var dailyAttempts, dailyCorrect int
			for _, dr := range dailyByProfile[p.profileID] {
				if dr.dayYmd >= startYmd {
					dailyAttempts += dr.attempts
					dailyCorrect += dr.correct
				}
			}
			st := state7d[p.profileID]
			if dailyAttempts > 0 {
				done := st.done
				if done == 0 {
					done = dailyAttempts
				}
				stats[p.profileID] = statAgg{
					done:          done,
					correct:       dailyCorrect,
					totalAttempts: dailyAttempts,
				}
			} else if st.done > 0 {
				stats[p.profileID] = st
			}
		}
	}

	all := make([]qv2LeaderboardRow, 0, len(profiles))
	for _, p := range profiles {
		st := stats[p.profileID]
		row := qv2LeaderboardRow{
			profile:       p,
			nickname:      nicknames[p.profileID],
			done:          st.done,
			correct:       st.correct,
			totalAttempts: st.totalAttempts,
		}
		if row.totalAttempts > 0 {
			row.accuracy = float64(row.correct) / float64(row.totalAttempts)
		}
		if row.done > 0 {
			row.todayPlanTarget, row.todayPlanDone, row.todayPlanCompleted, row.hasActivePlan =
				s.qv2ProfilePlanProgress(ctx, p.profileID, now, refreshHours[p.profileID])
		}
		all = append(all, row)
	}

	sort.SliceStable(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if sortKey == "accuracy" {
			aQualified := a.done >= qv2LeaderboardMinAccuracyDone
			bQualified := b.done >= qv2LeaderboardMinAccuracyDone
			if aQualified != bQualified {
				return aQualified
			}
			if aQualified {
				if a.accuracy != b.accuracy {
					return a.accuracy > b.accuracy
				}
				if a.done != b.done {
					return a.done > b.done
				}
				return a.profile.slot < b.profile.slot
			}
		}
		if a.done != b.done {
			return a.done > b.done
		}
		if a.accuracy != b.accuracy {
			return a.accuracy > b.accuracy
		}
		return a.profile.slot < b.profile.slot
	})

	out := &dto.QuizLeaderboardResp{
		Range:           rangeKey,
		Sort:            sortKey,
		MinAccuracyDone: qv2LeaderboardMinAccuracyDone,
		Items:           make([]dto.QuizLeaderboardEntryDTO, 0, len(all)),
	}
	rank := 0
	for _, row := range all {
		if row.done < 1 {
			// An empty passphrase must not occupy the board.
			// 没做过题的空口令不得占榜。
			continue
		}
		qualified := true
		if sortKey == "accuracy" {
			qualified = row.done >= qv2LeaderboardMinAccuracyDone
		}
		entryRank := 0
		if qualified {
			rank++
			entryRank = rank
		}
		entry := dto.QuizLeaderboardEntryDTO{
			Rank:               entryRank,
			DisplayName:        qv2LeaderboardDisplayName(row.nickname, row.profile.slot, row.profile.maskedKey),
			MaskedKey:          row.profile.maskedKey,
			Nickname:           row.nickname,
			Slot:               row.profile.slot,
			DoneCount:          row.done,
			CorrectCount:       row.correct,
			TotalAttempts:      row.totalAttempts,
			Accuracy:           row.accuracy,
			Qualified:          qualified,
			IsMe:               row.profile.profileID == currentProfileID,
			TodayPlanTarget:    row.todayPlanTarget,
			TodayPlanDone:      row.todayPlanDone,
			TodayPlanCompleted: row.todayPlanCompleted,
			HasActivePlan:      row.hasActivePlan,
		}
		out.Items = append(out.Items, entry)
		if entry.IsMe {
			me := entry
			out.Me = &me
		}
	}
	out.TotalActive = len(out.Items)
	if out.Me == nil {
		// The caller has not answered a question yet, so it is not in Items; Me still has to
		// carry its identity and a zero rank.
		// 调用者还没做过题，因此不在 Items 中；Me 仍要带上它的身份与 0 名次。
		meTarget, meDone, meCompleted, meHasPlan := s.qv2ProfilePlanProgress(ctx, currentProfileID, now, refreshHours[currentProfileID])
		out.Me = &dto.QuizLeaderboardEntryDTO{
			Rank:               0,
			DisplayName:        qv2LeaderboardDisplayName(nicknames[currentProfileID], meProfile.slot, meProfile.maskedKey),
			MaskedKey:          meProfile.maskedKey,
			Nickname:           nicknames[currentProfileID],
			Slot:               meProfile.slot,
			IsMe:               true,
			TodayPlanTarget:    meTarget,
			TodayPlanDone:      meDone,
			TodayPlanCompleted: meCompleted,
			HasActivePlan:      meHasPlan,
		}
	}
	return out, nil
}

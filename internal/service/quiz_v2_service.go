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
	cryptorand "crypto/rand"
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
	"runtime"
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
	qv2CandidateLimit = 600000
	qv2DefaultLimit   = 20
	qv2MaxLimit       = 200
	qv2ChunkSize      = 400

	// 单次队列下发硬上限、无限模式按日截断上限与批次目标封顶，防止大范围计划一次拖垮查询。
	qv2QueueMaxItems        = 100
	qv2UnlimitedNewDailyCap = 100
	qv2UnlimitedReviewCap   = 100
	qv2MaxBatchTarget       = 2000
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
	cfg              *config.BlogConfig
	signSecret       string
	ephemeralSignKey string
	logger           *zap.Logger

	bankMu        sync.Mutex
	bankDB        *sql.DB
	bankGen       uint64            // incremented whenever the open bank handle is replaced
	bankRetired   []*sql.DB         // replaced handles still serving in-flight queries
	bankPath      string            // file the open handle was opened from
	bankModTime   time.Time         // its mtime when opened, to notice an atomic replacement
	bankSize      int64             // its size when opened, for the same reason
	bankCheckedAt time.Time         // when the file was last stat'ed
	nodeCache     *qv2NodeIndex     // directory tree of the open bank, built with it

	// treeTypeMu guards sysTreeTypeCache, the per-bank node type breakdown computed lazily
	// from the read-only system bank.
	//
	// treeTypeMu 保护 sysTreeTypeCache，即从只读系统题库懒加载计算的逐节点题型细分缓存。
	treeTypeMu         sync.Mutex
	sysTreeTypeCache   map[string]map[string][]dto.QuizTypeCountDTO
	sysTreeTypeGen     uint64
	sysTreeTypeInflight map[string]*qv2SysAggCall

	// sysAggMu guards the bounded system-bank aggregate cache (facets, type/subject breakdowns).
	// Entries are tied to bankGen and cleared whenever the bank handle is reloaded.
	//
	// sysAggMu 保护带上限的系统题库聚合缓存（分面、题型/学科计数），条目绑定 bankGen，热重载时清空。
	sysAggMu       sync.Mutex
	sysAggEntries  map[string]qv2SysAggCacheEntry
	sysAggInflight map[string]*qv2SysAggCall

	// annMu serializes annotation writes so overlap checks and inserts cannot race.
	//
	// annMu 串行化批注写入，使重叠检查与插入不会相互竞争。
	annMu sync.Mutex

	userMu      sync.Mutex
	userDB      *sql.DB // legacy single-handle fallback for tests injecting it directly
	userWriteDB *sql.DB // single writer connection (_txlock=immediate)
	userReadDB  *sql.DB // bounded read pool (query_only=1)
	userErr     error

	// profileCacheMu guards the bounded per-profile snapshot cache and version counters.
	//
	// profileCacheMu 保护带上限的按档案快照缓存与版本号。
	profileCacheMu sync.Mutex
	profileCache   map[string]*qv2ProfileCacheEntry

	// prefsCacheMu guards the bounded per-profile preferences cache.
	//
	// prefsCacheMu 保护带上限的按档案偏好缓存。
	prefsCacheMu sync.Mutex
	prefsCache   map[string]qv2PrefsCacheEntry

	// customBankMu guards the bounded per-profile custom-bank node index cache.
	//
	// customBankMu 保护带上限的按档案自定义题库节点索引缓存。
	customBankMu    sync.Mutex
	customBankCache map[string]qv2CustomBankCacheEntry

	// validProfileMu guards the valid-profile-id set cache (only valid ids are cached).
	//
	// validProfileMu 保护合法 profileID 集合缓存（仅缓存合法 ID，绝不缓存非法 ID）。
	validProfileMu  sync.Mutex
	validProfileKey string
	validProfiles   map[string]struct{}

	// leaderboardMu guards the bounded 60s leaderboard response cache.
	//
	// leaderboardMu 保护带上限的 60 秒排行榜响应缓存。
	leaderboardMu    sync.Mutex
	leaderboardCache map[string]qv2LeaderboardCacheEntry

	// stopCtx controls the background warmup goroutine started by NewQuizV2Service.
	//
	// stopCtx 控制 NewQuizV2Service 启动的后台预热 goroutine。
	stopCtx    context.Context
	stopCancel context.CancelFunc
	warmupWG   sync.WaitGroup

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

	// customMu guards customPreviews, the parsed imports waiting for their commit. It is memory
	// only and bounded, because a preview is a browser tab's lifetime, not a record.
	//
	// customMu 保护 customPreviews，即等待提交的已解析导入。它只在内存里且有上限，因为一次预览
	// 属于一个标签页的生命周期，而不是一条记录。
	customMu       sync.Mutex
	customPreviews map[string]*qv2CustomPreviewEntry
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
	stopCtx, stopCancel := context.WithCancel(context.Background())
	s := &QuizV2Service{cfg: cfg, signSecret: signSecret, logger: logger,
		stopCtx: stopCtx, stopCancel: stopCancel,
		guards: make(map[string]*qv2SessionGuard, 16)}
	switch {
	case strings.TrimSpace(signSecret) == "":
		key := make([]byte, 32)
		if _, err := cryptorand.Read(key); err != nil {
			// CSPRNG failure is practically impossible; derive a non-empty fallback instead of signing with "".
			sum := sha256.Sum256([]byte(fmt.Sprintf("quiz-v2-ephemeral-%d", time.Now().UnixNano())))
			s.ephemeralSignKey = hex.EncodeToString(sum[:])
			logger.Warn("quiz v2: failed to generate ephemeral signing key; using time-derived fallback", zap.Error(err))
		} else {
			s.ephemeralSignKey = hex.EncodeToString(key)
			logger.Warn("quiz v2: signing secret is empty; using an ephemeral random key (sessions will not survive restart)")
		}
	case strings.TrimSpace(signSecret) == "fns":
		logger.Warn("quiz v2: using weak default signing secret; configure a strong secret")
	}
	writeDB, readDB, err := s.openUserDB()
	if err != nil {
		s.userErr = err
		logger.Warn("quiz v2: user database unavailable",
			zap.String("path", cfg.QuizUserDBFile()), zap.Error(err))
		return s
	}
	s.userWriteDB = writeDB
	s.userReadDB = readDB
	s.startBackgroundWarmup()
	return s
}

// startBackgroundWarmup launches a stoppable goroutine that pre-warms the core system banks'
// tree type breakdown and question facets when a bank file is present. It never blocks startup.
//
// startBackgroundWarmup 在题库文件存在时启动受 stopCtx 控制的后台 goroutine，预热核心系统题库的
// 逐节点题型细分与题目分面，绝不阻塞启动。
func (s *QuizV2Service) startBackgroundWarmup() {
	if s == nil || s.cfg == nil || s.stopCtx == nil {
		return
	}
	path := strings.TrimSpace(s.cfg.QuizBankFile())
	if path == "" {
		return
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return
	}
	s.warmupWG.Add(1)
	go func() {
		defer s.warmupWG.Done()
		ctx := s.stopCtx
		if ctx == nil || ctx.Err() != nil {
			return
		}
		bankDB, sysIdx, gen, err := s.bankAndIndexGen()
		if err != nil || bankDB == nil {
			return
		}
		for _, bankKey := range QuizGuestAllowedBanks {
			if ctx.Err() != nil {
				return
			}
			bankKey = strings.TrimSpace(bankKey)
			if bankKey == "" {
				continue
			}
			// Warm the per-node type breakdown for this bank.
			//
			// 预热该题库的逐节点题型细分。
			nodes, err := qv2LoadBankNodes(ctx, bankDB, bankKey)
			if err == nil && len(nodes) > 0 {
				index := make(map[string]int, len(nodes))
				for i, n := range nodes {
					index[n.NodeID] = i
				}
				parentOf := make([]int, len(nodes))
				byIdentity := make(map[string][]int, len(nodes))
				for i, n := range nodes {
					parentOf[i] = -1
					if pid := n.ParentID; pid != "" {
						if pi, ok := index[pid]; ok {
							parentOf[i] = pi
						}
					}
					if id := strings.TrimSpace(n.IdentityID); id != "" {
						byIdentity[id] = append(byIdentity[id], i)
					}
				}
				s.qv2SystemTreeTypeBreakdown(ctx, bankDB, bankKey, nodes, index, parentOf, byIdentity)
			}
			if ctx.Err() != nil {
				return
			}
			// Warm QuestionFacets for the default view of this bank.
			//
			// 预热该题库默认视图的 QuestionFacets。
			facetsKey := fmt.Sprintf("facets|%d|%s||", gen, bankKey)
			_, _ = s.sysAggGetOrLoad(ctx, facetsKey, gen, qv2SysAggCacheTTL, func(loadCtx context.Context) (any, error) {
				return s.qv2ComputeQuestionFacets(loadCtx, &qv2Banks{sys: bankDB, bankGen: gen}, sysIdx, bankKey, "", "")
			})
		}
	}()
}

func qv2LoadBankNodes(ctx context.Context, bankDB *sql.DB, bankKey string) ([]dto.QuizNodeDTO, error) {
	rows, err := bankDB.QueryContext(ctx,
		`SELECT node_id, COALESCE(bank_key, ''), COALESCE(parent_id, ''), COALESCE(level, 0),
		        COALESCE(title, ''), COALESCE(sort_order, 0), COALESCE(question_count, 0),
		        COALESCE(identity_id, '')
		   FROM quiz_nodes WHERE bank_key = ?
		  ORDER BY COALESCE(level, 0), COALESCE(sort_order, 0), node_id`, bankKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var nodes []dto.QuizNodeDTO
	for rows.Next() {
		var n dto.QuizNodeDTO
		if err := rows.Scan(&n.NodeID, &n.BankKey, &n.ParentID, &n.Level, &n.Title,
			&n.SortOrder, &n.QuestionCount, &n.IdentityID); err != nil {
			return nil, err
		}
		nodes = append(nodes, n)
	}
	return nodes, rows.Err()
}

// Close releases both database handles. It is safe to call twice: App.Close and Shutdown both
// reach it, and the second call must not panic on an already-closed handle.
//
// Close 释放两个数据库句柄。可以重复调用：App.Close 与 Shutdown 都会走到这里，
// 第二次调用不能因为句柄已关闭而 panic。
func (s *QuizV2Service) Close() error {
	// Cancel and wait briefly for the background warmup before closing handles.
	//
	// 先取消并短暂等待后台预热，再关闭数据库句柄。
	if s.stopCancel != nil {
		s.stopCancel()
	}
	done := make(chan struct{})
	go func() {
		s.warmupWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
	}

	var firstErr error
	s.bankMu.Lock()
	if s.bankDB != nil {
		if err := s.bankDB.Close(); err != nil {
			firstErr = err
		}
		s.bankDB = nil
		s.nodeCache = nil
		s.bankGen++
		s.treeTypeMu.Lock()
		s.sysTreeTypeCache = nil
		s.sysTreeTypeInflight = nil
		s.sysTreeTypeGen = 0
		s.treeTypeMu.Unlock()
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

	s.sysAggMu.Lock()
	s.sysAggEntries = nil
	s.sysAggInflight = nil
	s.sysAggMu.Unlock()

	s.profileCacheMu.Lock()
	s.profileCache = nil
	s.profileCacheMu.Unlock()
	s.prefsCacheMu.Lock()
	s.prefsCache = nil
	s.prefsCacheMu.Unlock()
	s.customBankMu.Lock()
	s.customBankCache = nil
	s.customBankMu.Unlock()
	s.leaderboardMu.Lock()
	s.leaderboardCache = nil
	s.leaderboardMu.Unlock()

	s.userMu.Lock()
	if s.userWriteDB != nil {
		// Checkpoint the WAL before closing the writer so the -wal file is truncated.
		//
		// 关闭写连接前对 WAL 做一次 checkpoint，使 -wal 文件被截断。
		ckCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, _ = s.userWriteDB.ExecContext(ckCtx, `PRAGMA wal_checkpoint(TRUNCATE)`)
		cancel()
		if err := s.userWriteDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		s.userWriteDB = nil
	}
	if s.userReadDB != nil {
		if err := s.userReadDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		s.userReadDB = nil
	}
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
var qv2UserSchema = append([]string{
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
		misclick_count      INTEGER NOT NULL DEFAULT 0,
		-- Wave 1A: three-state duplicate marker (0 normal, 1 marked duplicate, -1 sim-dedup allow).
		--
		-- Wave 1A：三态重复标记（0 正常、1 手动标重复、-1 实验去重白名单）。
		is_dup              INTEGER NOT NULL DEFAULT 0,
		dup_of              TEXT    NOT NULL DEFAULT '',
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
		-- #7/#12: the day streak (three in a row inside one study day), the day's difficulty
		-- drop, the flashback sequence of the day, and the study day on which the wrong book was
		-- cleared. The reset is tied to the existing day_ymd column rather than a second day key.
		--
		-- #7/#12：当日连对（同一学习日内连对三次）、当日难度下降量、当日回闪序号，以及错题本被清除的
		-- 学习日。复位复用既有的 day_ymd 列，而不是再引入一个日键。
		day_streak         INTEGER NOT NULL DEFAULT 0,
		day_d_drop         REAL    NOT NULL DEFAULT 0,
		flashback_seq      INTEGER NOT NULL DEFAULT 0,
		wrong_cleared_ymd  TEXT    NOT NULL DEFAULT '',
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
		updated_at      INTEGER NOT NULL DEFAULT 0,
		-- #8/#9/#10/#13/#14: quota mode, batch target, the unlimited batch sequence, the draw
		-- order, per-subject start points, the seven-day smart weights/quotas, and the moment the
		-- back-pressure warning was dismissed. Every default is what a plan written before this
		-- round already meant, so an upgrade changes no behaviour.
		--
		-- #8/#9/#10/#13/#14：配额模式、批次目标、无限制批次序号、抽题顺序、按学科起始点、七日智能
		-- 权重/配额，以及反压提醒被关掉的时刻。每一个默认值都是本轮之前写入的计划本来就表示的含义，
		-- 因此升级不改变任何行为。
		quota_mode               TEXT    NOT NULL DEFAULT 'fixed',
		batch_target             INTEGER NOT NULL DEFAULT 0,
		unlimited_batch_seq      INTEGER NOT NULL DEFAULT 1,
		draw_mode                TEXT    NOT NULL DEFAULT 'legacy',
		start_points_json        TEXT    NOT NULL DEFAULT '{}',
		weekly_smart_enabled     INTEGER NOT NULL DEFAULT 0,
		weekly_weights_json      TEXT    NOT NULL DEFAULT '[1,1,1,1,1,1,1]',
		weekly_quotas_json       TEXT    NOT NULL DEFAULT '[0,0,0,0,0,0,0]',
		weekly_manual            INTEGER NOT NULL DEFAULT 0,
		backpressure_dismissed_at INTEGER NOT NULL DEFAULT 0,
		-- Wave 1A: ramp plan restart / daily review cap.
		--
		-- Wave 1A：缓坡计划重启与每日复习上限。
		ramp_enabled             INTEGER NOT NULL DEFAULT 0,
		ramp_days                INTEGER NOT NULL DEFAULT 0,
		ramp_started_at          INTEGER NOT NULL DEFAULT 0,
		ramp_end_ymd             TEXT    NOT NULL DEFAULT '',
		ramp_daily_review_cap    INTEGER NOT NULL DEFAULT 0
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
		created_by TEXT    NOT NULL DEFAULT '',
		prompt_version INTEGER NOT NULL DEFAULT 0
	)`,
	// quiz_question_ai_diagnosis is the second AI layer (M11/A1): a wrong-answer diagnosis that
	// belongs to one reader and one attempt. It is a separate table on purpose — the shared
	// explanation above is a property of the question, this one is a property of the mistake, and
	// writing it into the shared cache would leak one reader's process data to everyone.
	//
	// The primary key covers both the lookup and the idempotent write, so no extra index is needed.
	//
	// quiz_question_ai_diagnosis 是第二层 AI（M11/A1）：属于一位读者、一次作答的错因诊断。它刻意是
	// 独立表——上面的共享讲解属于题目本身，而这一份属于那次错误，写进共享缓存就会把一位读者的过程
	// 数据泄露给所有人。
	//
	// 主键同时覆盖查询与幂等写入，因此不需要额外索引。
	`CREATE TABLE IF NOT EXISTS quiz_question_ai_diagnosis (
		profile_id TEXT    NOT NULL,
		qid        TEXT    NOT NULL,
		attempt_id TEXT    NOT NULL,
		content    TEXT    NOT NULL DEFAULT '',
		model      TEXT    NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL DEFAULT 0,
		prompt_version INTEGER NOT NULL DEFAULT 0,
		input_hash TEXT    NOT NULL DEFAULT '',
		PRIMARY KEY (profile_id, qid, attempt_id)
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
		algo_ver             INTEGER NOT NULL DEFAULT 0,
		-- Ops-1/#12: a retracted answer is marked rather than deleted, so the idempotent replay can
		-- still find it and the audit trail stays complete. *_before carries the per-day card
		-- counters and the user-state facts a retraction has to put back exactly.
		--
		-- Ops-1/#12：被撤回的作答只被标记而不被删除，使幂等重放仍能找到它，审计轨迹保持完整。
		-- *_before 携带撤回必须精确还原的按日卡片计数与用户态事实。
		retracted                  INTEGER  NOT NULL DEFAULT 0,
		batch_seq                  INTEGER  NOT NULL DEFAULT 0,
		plan_id                    TEXT     NOT NULL DEFAULT '',
		resp_meta_json             TEXT     NOT NULL DEFAULT '{}',
		day_reps_before            INTEGER  NOT NULL DEFAULT 0,
		day_recovered_before       INTEGER  NOT NULL DEFAULT 0,
		day_failed_before          INTEGER  NOT NULL DEFAULT 0,
		day_streak_before          INTEGER  NOT NULL DEFAULT 0,
		day_d_drop_before          REAL     NOT NULL DEFAULT 0,
		flashback_seq_before       INTEGER  NOT NULL DEFAULT 0,
		wrong_cleared_ymd_before   TEXT     NOT NULL DEFAULT '',
		day_ymd_before             TEXT     NOT NULL DEFAULT '',
		is_wrong_book_before       INTEGER  NOT NULL DEFAULT 0,
		graduated_reason_before    TEXT     NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS idx_quiz_review_log_card ON quiz_review_log (profile_id, qid, at DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_quiz_review_log_recent ON quiz_review_log (profile_id, at DESC)`,
	// idx_quiz_review_log_day drives the #15 de-duplicated daily counters: one (profile, at) range
	// answers COUNT(DISTINCT qid) for the day, and the same range restricted to a plan answers the
	// per-plan figure.
	//
	// idx_quiz_review_log_day 驱动 #15 的去重日计数：一个 (profile, at) 范围回答当日的
	// COUNT(DISTINCT qid)，同范围限定到某个计划则回答按计划的数字。
	`CREATE INDEX IF NOT EXISTS idx_quiz_review_log_day ON quiz_review_log (profile_id, at, qid)`,
	`CREATE INDEX IF NOT EXISTS idx_quiz_review_log_plan_day ON quiz_review_log (profile_id, plan_id, at, qid, retracted)`,
	// quiz_feedback is the question-report inbox (#2). The snapshots are taken when the report is
	// filed, so the inbox can still show what the reader saw after the bank is replaced.
	//
	// quiz_feedback 是题目反馈收件箱（#2）。快照在提交时抓取，因此题库被替换后收件箱仍能展示读者
	// 当时看到的内容。
	`CREATE TABLE IF NOT EXISTS quiz_feedback (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		profile_id    TEXT    NOT NULL,
		qid           TEXT    NOT NULL,
		bank_id       TEXT    NOT NULL,
		category      TEXT    NOT NULL,
		detail        TEXT    NOT NULL DEFAULT '',
		stem_snap     TEXT    NOT NULL DEFAULT '',
		options_snap  TEXT    NOT NULL DEFAULT '[]',
		answer_snap   TEXT    NOT NULL DEFAULT '',
		status        TEXT    NOT NULL DEFAULT 'open',
		resolved_by   TEXT    NOT NULL DEFAULT '',
		resolved_note TEXT    NOT NULL DEFAULT '',
		created_at    INTEGER NOT NULL,
		updated_at    INTEGER NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_quiz_feedback_status ON quiz_feedback (status, created_at)`,
	`CREATE INDEX IF NOT EXISTS idx_quiz_feedback_qid ON quiz_feedback (qid)`,
	// quiz_question_annotations is the anchored-note store (#annotations, Wave 1B). The anchor is
	// a rune range inside one rendered field plus the quote and the text after it, so a re-rendered
	// stem can re-find its note instead of attaching it to the wrong words.
	//
	// quiz_question_annotations 是锚定批注存储（#annotations，Wave 1B）。锚点是某个渲染字段内的
	// 字符区间，加上引文与其后的文本，因此题干重新渲染后仍能找到自己的批注，而不是挂到错误的字上。
	`CREATE TABLE IF NOT EXISTS quiz_question_annotations (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		profile_id  TEXT    NOT NULL,
		anchor_key  TEXT    NOT NULL,
		qid         TEXT    NOT NULL DEFAULT '',
		group_key   TEXT    NOT NULL DEFAULT '',
		field       TEXT    NOT NULL,
		line        INTEGER NOT NULL DEFAULT 0,
		start_rune  INTEGER NOT NULL DEFAULT 0,
		end_rune    INTEGER NOT NULL DEFAULT 0,
		quote       TEXT    NOT NULL DEFAULT '',
		tail        TEXT    NOT NULL DEFAULT '',
		color       TEXT    NOT NULL DEFAULT 'n1',
		note        TEXT    NOT NULL DEFAULT '',
		created_at  INTEGER NOT NULL,
		updated_at  INTEGER NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_quiz_annotations_anchor ON quiz_question_annotations (profile_id, anchor_key)`,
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
	`CREATE TABLE IF NOT EXISTS quiz_schema_meta (
		key        TEXT    PRIMARY KEY,
		value      TEXT    NOT NULL DEFAULT '',
		updated_at INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX IF NOT EXISTS idx_quiz_plans_active ON quiz_plans (profile_id, is_active)`,
	`CREATE INDEX IF NOT EXISTS idx_quiz_plan_logs_day ON quiz_plan_daily_logs (profile_id, day_ymd)`,
	`CREATE INDEX IF NOT EXISTS idx_quiz_exam_created ON quiz_exam_sessions (profile_id, created_at)`,
}, qv2CustomBankSchema...)

// qv2DSN builds a file: URI with pragmas. The path is made absolute because the service may be
// started from any working directory, and a relative SQLite path would then point somewhere
// different than the operator expects. A "_txlock=..." entry is emitted as a top-level DSN
// parameter instead of a _pragma entry.
//
// qv2DSN 构造带 pragma 的 file: URI。路径被转成绝对路径，因为服务可能从任意工作目录启动，
// 相对路径的 SQLite 文件会指向与运维预期不同的位置。"_txlock=..." 项会作为顶层 DSN 参数输出，
// 而不是 _pragma 项。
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
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		b.WriteString(sep)
		sep = "&"
		if strings.HasPrefix(strings.ToLower(p), "_txlock=") {
			b.WriteString("_txlock=")
			b.WriteString(url.QueryEscape(p[len("_txlock="):]))
			continue
		}
		b.WriteString("_pragma=")
		b.WriteString(url.QueryEscape(p))
	}
	return b.String()
}

// qv2UserWriteDSNPragmas and qv2UserReadDSNPragmas are the DSN-level PRAGMAs for the two user
// database pools. Applying them in the DSN makes modernc.org/sqlite run them on every new
// connection instead of only on the first one.
//
// qv2UserWriteDSNPragmas 与 qv2UserReadDSNPragmas 是用户库两个连接池的 DSN 级 PRAGMA。
// 放在 DSN 里使 modernc.org/sqlite 在每条新连接上执行它们，而不是只在第一条连接上执行。
var qv2UserWriteDSNPragmas = []string{
	"journal_mode(WAL)",
	"busy_timeout(5000)",
	"synchronous(NORMAL)",
	"foreign_keys(1)",
	"cache_size(-16000)",
	"temp_store(MEMORY)",
	"wal_autocheckpoint(1000)",
	"journal_size_limit(67108864)",
	"_txlock=immediate",
}

var qv2UserReadDSNPragmas = []string{
	"query_only(1)",
	"busy_timeout(5000)",
	"cache_size(-16000)",
	"temp_store(MEMORY)",
	"foreign_keys(1)",
}

// qv2BankReadDSNPragmas 是系统题库只读连接池的 DSN 级 PRAGMA。
//
// Windows 上 SQLite 的 mmap 会在映射期间锁住文件，导致热重载替换题库文件失败（
// "user-mapped section open"）；生产目标为 Linux，因此 mmap_size 仅在非 Windows 平台启用。
var qv2BankReadDSNPragmas = func() []string {
	pragmas := []string{
		"query_only(1)",
		"busy_timeout(5000)",
		"cache_size(-16000)",
		"temp_store(MEMORY)",
	}
	if runtime.GOOS != "windows" {
		pragmas = append(pragmas, "mmap_size(134217728)")
	}
	return pragmas
}()

// openUserDB creates the parent directory, opens the write and read handles and installs the
// schema. WAL plus a single writer connection keeps SQLite from returning SQLITE_BUSY under a
// burst of answers, while the bounded read pool serves read-only queries concurrently.
//
// openUserDB 创建父目录、打开写/读两个句柄并安装表结构。WAL 加单写连接使 SQLite 在一串作答请求
// 下不返回 SQLITE_BUSY，同时带上限的只读连接池可并发服务只读查询。
func (s *QuizV2Service) openUserDB() (*sql.DB, *sql.DB, error) {
	path := s.cfg.QuizUserDBFile()
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, nil, fmt.Errorf("quiz v2: create user db directory: %w", err)
		}
	}
	writeDB, err := sql.Open(gosqlite.DriverName, qv2DSN(path, qv2UserWriteDSNPragmas...))
	if err != nil {
		return nil, nil, fmt.Errorf("quiz v2: open user write db: %w", err)
	}
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)
	if err := writeDB.Ping(); err != nil {
		_ = writeDB.Close()
		return nil, nil, fmt.Errorf("quiz v2: ping user write db: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, stmt := range qv2UserSchema {
		// idx_quiz_review_log_plan_day references columns added by migration on legacy databases;
		// skip it here and let qv2EnsureUserSchema create it after the columns exist.
		//
		// idx_quiz_review_log_plan_day 引用了旧库需要迁移才存在的列；这里跳过，由 qv2EnsureUserSchema
		// 在列补齐后创建。
		if strings.Contains(stmt, "idx_quiz_review_log_plan_day") {
			continue
		}
		if _, err := writeDB.ExecContext(ctx, stmt); err != nil {
			_ = writeDB.Close()
			return nil, nil, fmt.Errorf("quiz v2: install user schema: %w", err)
		}
	}
	if err := qv2MigrateUserDB(ctx, writeDB); err != nil {
		_ = writeDB.Close()
		return nil, nil, fmt.Errorf("quiz v2: migrate user schema: %w", err)
	}
	if err := qv2EnsureUserSchema(writeDB); err != nil {
		_ = writeDB.Close()
		return nil, nil, fmt.Errorf("quiz v2: ensure user schema: %w", err)
	}
	// The custom-bank table needs its own upgrade step because rand_key is both a new column on an
	// existing table and a value that has to be derived row by row (#10).
	//
	// 自定义题库表需要自己的升级步骤，因为 rand_key 既是既有表上的新列，又是一个必须逐行派生出来的值（#10）。
	if err := qv2EnsureCustomBankSchema(ctx, writeDB); err != nil {
		_ = writeDB.Close()
		return nil, nil, fmt.Errorf("quiz v2: ensure custom bank schema: %w", err)
	}
	readDB, err := sql.Open(gosqlite.DriverName, qv2DSN(path, qv2UserReadDSNPragmas...))
	if err != nil {
		_ = writeDB.Close()
		return nil, nil, fmt.Errorf("quiz v2: open user read db: %w", err)
	}
	readDB.SetMaxOpenConns(4)
	readDB.SetMaxIdleConns(2)
	if err := readDB.Ping(); err != nil {
		_ = readDB.Close()
		_ = writeDB.Close()
		return nil, nil, fmt.Errorf("quiz v2: ping user read db: %w", err)
	}
	return writeDB, readDB, nil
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
		// P1.5: the same-day ceiling needs the stability the card held when the day started.
		//
		// P1.5：同日天花板需要卡片在当日开始时的 stability。
		{"stability_before_day", "REAL NOT NULL DEFAULT 0"},
		// #7/#12: the day streak, the day's difficulty drop, the day's flashback sequence and the
		// study day the wrong book was cleared on. They all reset with day_ymd, so an old card is
		// rolled over by the same rule the existing counters already obey.
		//
		// #7/#12：当日连对、当日难度下降量、当日回闪序号与错题本被清除的学习日。它们都随 day_ymd
		// 复位，因此一张旧卡片会被既有计数已经遵循的同一条规则卷过。
		{"day_streak", "INTEGER NOT NULL DEFAULT 0"},
		{"day_d_drop", "REAL NOT NULL DEFAULT 0"},
		{"flashback_seq", "INTEGER NOT NULL DEFAULT 0"},
		{"wrong_cleared_ymd", "TEXT NOT NULL DEFAULT ''"},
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
		// M11 trajectory summary: the first failure (written once, never overwritten) and the
		// lifetime flashback count. They are O(1) columns beside the existing cumulative counters
		// (dont_know_count / partial_count / guessed_count), which answer "how often" while these
		// answer "when was the first time" and "how many re-flashes in total".
		//
		// M11 轨迹汇总：首次失误（只写一次、后续不覆盖）与终身回闪次数。它们是既有累计计数
		// （dont_know_count / partial_count / guessed_count）旁边的 O(1) 列：后者回答「多少次」，
		// 这两组回答「第一次是什么时候」与「总共回闪了几次」。
		{"first_wrong_at", "INTEGER NOT NULL DEFAULT 0"},
		{"first_wrong_grade", "INTEGER NOT NULL DEFAULT 0"},
		{"flashback_count", "INTEGER NOT NULL DEFAULT 0"},
		// Misclick retraction: how many answers the reader has taken back as a mis-tap. It is its
		// own column rather than a negative adjustment of the other counters, because a retracted
		// answer is a fact about the reader's clicking, not about their memory.
		//
		// 误点撤回：读者以「点错 / 看错」收回的作答次数。它是独立一列，而不是对其它计数的负向
		// 调整，因为被撤回的作答是关于读者点了什么的事实，不是关于他记得什么的事实。
		{"misclick_count", "INTEGER NOT NULL DEFAULT 0"},
		// Wave 1A: three-state duplicate marker (0 normal, 1 marked duplicate, -1 sim-dedup allow).
		//
		// Wave 1A：三态重复标记（0 正常、1 手动标重复、-1 实验去重白名单）。
		{"is_dup", "INTEGER NOT NULL DEFAULT 0"},
		{"dup_of", "TEXT NOT NULL DEFAULT ''"},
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
		if strings.Contains(stmt, "idx_quiz_review_log_plan_day") {
			// Created later after plan_id/retracted columns exist on legacy tables.
			//
			// 在旧表补齐 plan_id/retracted 列之后再创建。
			continue
		}
		if !strings.Contains(stmt, "quiz_review_log") && !strings.Contains(stmt, "quiz_algo_params") &&
			!strings.Contains(stmt, "quiz_profile_daily_stats") &&
			!strings.Contains(stmt, "quiz_question_ai_diagnosis") &&
			!strings.Contains(stmt, "quiz_feedback") &&
			!strings.Contains(stmt, "quiz_question_annotations") {
			continue
		}
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}

	// P1.5 review-log columns: the due date on both sides of a review (so AdjustSRS can replay
	// from the snapshot instead of guessing) and the algorithm semver a row was produced by.
	// They run after the CREATE above, because the table may only just have been created.
	//
	// P1.5 的日志列：复习前后的到期日（使 AdjustSRS 能按快照重放而不用猜）与产出该行的算法
	// 版本号。它们在上面的建表之后执行，因为那张表可能刚刚才被创建。
	for _, col := range []struct{ name, ddl string }{
		{"due_before", "INTEGER NOT NULL DEFAULT 0"},
		{"due_after", "INTEGER NOT NULL DEFAULT 0"},
		{"algo_semver", "TEXT NOT NULL DEFAULT ''"},
		// M11 process data: which submission produced this row, what the reader picked, and the
		// elimination trace behind that pick. None of them can be backfilled — historical rows have
		// no such snapshot — so readers must tolerate the empty defaults.
		//
		// M11 过程数据：这一行由哪次提交产生、读者选了什么，以及这个选择背后的排除轨迹。三者都无法
		// 回填——历史行没有这份快照——因此读取方必须容忍空默认值。
		{"attempt_id", "TEXT NOT NULL DEFAULT ''"},
		{"user_choice", "TEXT NOT NULL DEFAULT ''"},
		{"excluded_trace", "TEXT NOT NULL DEFAULT '[]'"},
		{"final_excluded", "TEXT NOT NULL DEFAULT '[]'"},
		// Ops-1/#12: the retraction marker, the unlimited batch an answer belongs to, the response
		// snapshot an idempotent replay rebuilds, and the per-day card counters plus the user-state
		// facts a retraction has to put back exactly.
		//
		// Ops-1/#12：撤回标记、作答所属的无限制批次、幂等重放重建用的响应快照，以及撤回必须精确
		// 还原的按日卡片计数与用户态事实。
		{"retracted", "INTEGER NOT NULL DEFAULT 0"},
		{"batch_seq", "INTEGER NOT NULL DEFAULT 0"},
		{"plan_id", "TEXT NOT NULL DEFAULT ''"},
		{"resp_meta_json", "TEXT NOT NULL DEFAULT '{}'"},
		{"day_reps_before", "INTEGER NOT NULL DEFAULT 0"},
		{"day_recovered_before", "INTEGER NOT NULL DEFAULT 0"},
		{"day_failed_before", "INTEGER NOT NULL DEFAULT 0"},
		{"day_streak_before", "INTEGER NOT NULL DEFAULT 0"},
		{"day_d_drop_before", "REAL NOT NULL DEFAULT 0"},
		{"flashback_seq_before", "INTEGER NOT NULL DEFAULT 0"},
		{"wrong_cleared_ymd_before", "TEXT NOT NULL DEFAULT ''"},
		{"day_ymd_before", "TEXT NOT NULL DEFAULT ''"},
		{"is_wrong_book_before", "INTEGER NOT NULL DEFAULT 0"},
		{"graduated_reason_before", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := qv2EnsureColumn(ctx, db, "quiz_review_log", col.name, col.ddl); err != nil {
			return err
		}
	}

	// idx_quiz_review_log_batch answers the unlimited-mode batch count (#8): one (profile, plan,
	// batch) range gives COUNT(DISTINCT qid) of what the batch already saw, with no table scan.
	// It is created here rather than in qv2UserSchema because an older database's quiz_review_log
	// table does not have plan_id or batch_seq until the loop above adds them, and an index over
	// missing columns fails the whole schema install.
	//
	// idx_quiz_review_log_batch 服务于无限制模式的批次计数（#8）：一个 (profile, plan, batch) 范围
	// 就能得到本批次已经见过的 COUNT(DISTINCT qid)，无需扫表。它在这里而不是在 qv2UserSchema 里创建，
	// 因为既有库的 quiz_review_log 表在上面的循环加列之前并没有 plan_id 与 batch_seq，对不存在的列
	// 建索引会让整个表结构安装失败。
	if _, err := db.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS idx_quiz_review_log_batch
		   ON quiz_review_log (profile_id, plan_id, batch_seq, qid)`); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS idx_quiz_review_log_plan_day
		   ON quiz_review_log (profile_id, plan_id, at, qid, retracted)`); err != nil {
		return err
	}

	// M10 time budget: the daily aggregate of valid answer time. It is a per-day column rather than
	// a scan of quiz_review_log because the forecast has a 30-second budget and a full log scan
	// would fight the live writer for the lock.
	//
	// M10 时间预算：有效作答时长的日级聚合。它是按日的一列而不是扫 quiz_review_log，因为预测有 30 秒
	// 预算，而全表扫会与线上写入抢锁。
	if err := qv2EnsureColumn(ctx, db, "quiz_profile_daily_stats",
		"valid_elapsed_ms", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}

	// M12 version trace: which formula version a fitted parameter set came from, how many samples
	// it saw and when it was fitted. The composite primary key (profile_id, algo_ver) and
	// updated_at are historical facts and stay untouched.
	//
	// M12 版本留痕：一套拟合参数来自哪个公式版本、看过多少样本、何时拟合。复合主键
	// (profile_id, algo_ver) 与 updated_at 是历史事实，保持不动。
	for _, col := range []struct{ name, ddl string }{
		{"algo_semver", "TEXT NOT NULL DEFAULT ''"},
		{"sample_count", "INTEGER NOT NULL DEFAULT 0"},
		{"fitted_at", "INTEGER NOT NULL DEFAULT 0"},
	} {
		if err := qv2EnsureColumn(ctx, db, "quiz_algo_params", col.name, col.ddl); err != nil {
			return err
		}
	}

	// P3 plan columns: the M9/A3/A5 scheduling settings. Every one of them carries the default an
	// older plan should read, so ADD COLUMN needs no backfill and a plan written by an older client
	// keeps behaving exactly as before.
	//
	// P3 的计划列：M9/A3/A5 的调度设置。每一列都带着旧计划应当读到的默认值，因此 ADD COLUMN 无需
	// 回填，旧客户端写的计划行为完全不变。
	for _, col := range []struct{ name, ddl string }{
		{"schedule_mode", "TEXT NOT NULL DEFAULT 'balanced'"},
		{"batch_size", "INTEGER NOT NULL DEFAULT 10"},
		{"review_interleave", "TEXT NOT NULL DEFAULT 'grouped'"},
		{"subject_order_json", "TEXT NOT NULL DEFAULT '[]'"},
		{"deadline_at", "INTEGER NOT NULL DEFAULT 0"},
		{"prev_quota_json", "TEXT NOT NULL DEFAULT '{}'"},
		// #8/#9/#10/#13/#14: quota mode, batch target, the unlimited batch sequence, the draw
		// order, per-subject start points, the seven-day smart set and the back-pressure dismissal.
		// Every default is the value an older plan already meant, so ADD COLUMN needs no backfill.
		//
		// #8/#9/#10/#13/#14：配额模式、批次目标、无限制批次序号、抽题顺序、按学科起始点、七日智能
		// 课表与反压关闭时刻。每个默认值都是旧计划本来就表示的含义，因此 ADD COLUMN 无需回填。
		{"quota_mode", "TEXT NOT NULL DEFAULT 'fixed'"},
		{"batch_target", "INTEGER NOT NULL DEFAULT 0"},
		{"unlimited_batch_seq", "INTEGER NOT NULL DEFAULT 1"},
		{"draw_mode", "TEXT NOT NULL DEFAULT 'legacy'"},
		{"start_points_json", "TEXT NOT NULL DEFAULT '{}'"},
		{"weekly_smart_enabled", "INTEGER NOT NULL DEFAULT 0"},
		{"weekly_weights_json", "TEXT NOT NULL DEFAULT '[1,1,1,1,1,1,1]'"},
		{"weekly_quotas_json", "TEXT NOT NULL DEFAULT '[0,0,0,0,0,0,0]'"},
		{"weekly_manual", "INTEGER NOT NULL DEFAULT 0"},
		{"backpressure_dismissed_at", "INTEGER NOT NULL DEFAULT 0"},
		// Wave 1A: ramp plan restart / daily review cap.
		//
		// Wave 1A：缓坡计划重启与每日复习上限。
		{"ramp_enabled", "INTEGER NOT NULL DEFAULT 0"},
		{"ramp_days", "INTEGER NOT NULL DEFAULT 0"},
		{"ramp_started_at", "INTEGER NOT NULL DEFAULT 0"},
		{"ramp_end_ymd", "TEXT NOT NULL DEFAULT ''"},
		{"ramp_daily_review_cap", "INTEGER NOT NULL DEFAULT 0"},
	} {
		if err := qv2EnsureColumn(ctx, db, "quiz_plans", col.name, col.ddl); err != nil {
			return err
		}
	}

	// Wave 1A: prompt version columns for AI explain / diagnosis (read/write logic lives in Wave 2a).
	//
	// Wave 1A：AI 讲解与诊断的 prompt 版本列（读写逻辑留给 Wave 2a）。
	if err := qv2EnsureColumn(ctx, db, "quiz_question_ai_explain", "prompt_version", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	for _, col := range []struct{ name, ddl string }{
		{"prompt_version", "INTEGER NOT NULL DEFAULT 0"},
		{"input_hash", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := qv2EnsureColumn(ctx, db, "quiz_question_ai_diagnosis", col.name, col.ddl); err != nil {
			return err
		}
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS quiz_schema_meta (
		key        TEXT    PRIMARY KEY,
		value      TEXT    NOT NULL DEFAULT '',
		updated_at INTEGER NOT NULL DEFAULT 0
	)`); err != nil {
		return err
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
	if err != nil {
		return err
	}
	// Ops-1: one attempt is one log row, enforced by a partial unique index. It is created here
	// rather than in qv2UserSchema because an existing database may already hold duplicates from
	// a double-submitted request of an older build, and an index cannot be created over them: the
	// older copy of each duplicated attempt is removed first.
	//
	// Ops-1：一次提交只对应一条日志，由部分唯一索引保证。它在这里而不是在 qv2UserSchema 里创建，
	// 因为既有库可能已经含有旧版本重复提交写下的重复行，而索引无法在它们之上建立：先删除每一次
	// 重复提交里较旧的那一份。
	if err := qv2EnsureReviewLogAttemptIndex(ctx, db); err != nil {
		return err
	}
	return qv2BackfillDailyLogsOnce(db)
}

// qv2EnsureReviewLogAttemptIndex de-duplicates the review log and then installs the partial unique
// index that makes "one attempt, one row" a database invariant (Ops-1).
//
// The surviving row of a duplicated attempt is the newest one: it is the copy whose *Before
// snapshot matches the card the reader currently holds, so an AdjustSRS replay or a retraction that
// reads it restores the right state.
//
// qv2EnsureReviewLogAttemptIndex 先对复习日志去重，再安装使「一次提交一行」成为数据库不变量的部分
// 唯一索引（Ops-1）。
//
// 重复提交中幸存的永远是最新那一行：它的 *Before 快照与读者当前持有的卡片一致，因此读取它的
// AdjustSRS 重放或撤回会还原正确的状态。
func qv2EnsureReviewLogAttemptIndex(ctx context.Context, db *sql.DB) error {
	const attemptScope = `attempt_id <> ''
		AND source NOT IN ('adjust','misclick','retract','undo_learned')`
	if _, err := db.ExecContext(ctx,
		`DELETE FROM quiz_review_log WHERE `+attemptScope+` AND rowid NOT IN (
		   SELECT MAX(rowid) FROM quiz_review_log WHERE `+attemptScope+`
		    GROUP BY profile_id, qid, attempt_id)`); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx,
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_quiz_review_log_attempt
		   ON quiz_review_log(profile_id, qid, attempt_id)
		 WHERE attempt_id <> '' AND source NOT IN ('adjust','misclick','retract','undo_learned')`)
	return err
}

// qv2BackfillStudyDayYmd folds a timestamp into a study day using the profile's refresh hour and
// timezone; an empty or invalid timezone safely falls back to the server's local zone.
//
// qv2BackfillStudyDayYmd 按账号刷新小时与时区把时间戳折成学习日；空或非法时区安全回退服务器本地时区。
func qv2BackfillStudyDayYmd(nowUnix int64, refreshHour int, tz string) string {
	refreshHour = qv2ClampInt(refreshHour, 0, 6)
	loc := time.Local
	if name := strings.TrimSpace(tz); name != "" {
		if l, err := time.LoadLocation(name); err == nil {
			loc = l
		}
	}
	t := time.Unix(nowUnix, 0).In(loc)
	shifted := t.Add(-time.Duration(refreshHour) * time.Hour)
	return shifted.Format(qv2DayLayout)
}

// qv2BackfillDailyLogsOnce performs the one-time idempotent streaming backfill of historical
// quiz_review_log rows into quiz_plan_daily_logs and quiz_profile_daily_stats.
//
// qv2BackfillDailyLogsOnce 对历史 quiz_review_log 行执行一次性幂等流式回填，写入
// quiz_plan_daily_logs 与 quiz_profile_daily_stats。
func qv2BackfillDailyLogsOnce(db *sql.DB) error {
	const metaKey = "backfill_daily_logs_v1"
	var val string
	err := db.QueryRow(`SELECT COALESCE(value, '') FROM quiz_schema_meta WHERE key = ?`, metaKey).Scan(&val)
	if err == nil && val == "done" {
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	rows, err := db.QueryContext(ctx,
		`SELECT DISTINCT profile_id FROM quiz_review_log
		  WHERE retracted = 0 AND is_flashback = 0
		    AND source NOT IN ('adjust','retract','undo_learned')`)
	if err != nil {
		return err
	}
	profiles := make([]string, 0, 8)
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			rows.Close()
			return err
		}
		if p = strings.TrimSpace(p); p != "" {
			profiles = append(profiles, p)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	sort.Strings(profiles)

	for _, profileID := range profiles {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := qv2BackfillProfileDailyLogs(ctx, db, profileID); err != nil {
			return err
		}
	}
	_, err = db.ExecContext(ctx,
		`INSERT INTO quiz_schema_meta (key, value, updated_at) VALUES (?, 'done', ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		metaKey, time.Now().Unix())
	return err
}

// qv2BackfillProfileDailyLogs streams one profile's historical review logs in bounded batches and
// flushes only days earlier than the existing MIN(day_ymd), using INSERT OR IGNORE.
//
// qv2BackfillProfileDailyLogs 按有界批次流式读取单个档案的历史复习日志，仅回填早于现有
// MIN(day_ymd) 的日期，并使用 INSERT OR IGNORE。
func qv2BackfillProfileDailyLogs(ctx context.Context, db *sql.DB, profileID string) error {
	refreshHour := 2
	tz := ""
	var rawPrefs string
	if err := db.QueryRowContext(ctx, `SELECT prefs_json FROM quiz_user_prefs WHERE profile_id = ?`, profileID).Scan(&rawPrefs); err == nil && strings.TrimSpace(rawPrefs) != "" {
		var p struct {
			RefreshHour *int   `json:"refreshHour"`
			Timezone    string `json:"timezone"`
		}
		if json.Unmarshal([]byte(rawPrefs), &p) == nil {
			if p.RefreshHour != nil {
				refreshHour = qv2ClampInt(*p.RefreshHour, 0, 6)
			}
			tz = strings.TrimSpace(p.Timezone)
		}
	}

	minPlanDay := make(map[string]string, 8)
	prows, err := db.QueryContext(ctx,
		`SELECT plan_id, COALESCE(MIN(day_ymd), '') FROM quiz_plan_daily_logs
		  WHERE profile_id = ? GROUP BY plan_id`, profileID)
	if err != nil {
		return err
	}
	for prows.Next() {
		var planID, minDay string
		if err := prows.Scan(&planID, &minDay); err != nil {
			prows.Close()
			return err
		}
		minPlanDay[strings.TrimSpace(planID)] = strings.TrimSpace(minDay)
	}
	if err := prows.Err(); err != nil {
		prows.Close()
		return err
	}
	prows.Close()

	var minProfileDay string
	if err := db.QueryRowContext(ctx,
		`SELECT COALESCE(MIN(day_ymd), '') FROM quiz_profile_daily_stats WHERE profile_id = ?`,
		profileID).Scan(&minProfileDay); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	minProfileDay = strings.TrimSpace(minProfileDay)

	type planLogAgg struct {
		newDone, reviewDone, correctDone, wrongDone int
	}
	type profileLogAgg struct {
		attempts, correct int
		validMs           int64
	}
	planAgg := make(map[string]map[string]*planLogAgg, 4)
	profileAgg := make(map[string]*profileLogAgg, 32)

	var lastRowid int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx,
			`SELECT rowid, COALESCE(plan_id, ''), at, grade, COALESCE(reps_before, 0),
			        COALESCE(state_before, 0), COALESCE(elapsed_ms, 0), COALESCE(flags, 0)
			   FROM quiz_review_log
			  WHERE profile_id = ? AND retracted = 0 AND is_flashback = 0
			    AND source NOT IN ('adjust','retract','undo_learned') AND rowid > ?
			  ORDER BY rowid LIMIT 2000`, profileID, lastRowid)
		if err != nil {
			return err
		}
		count := 0
		for rows.Next() {
			var rowid int64
			var planID string
			var at int64
			var grade, repsBefore, stateBefore int
			var elapsedMs int64
			var flags int
			if err := rows.Scan(&rowid, &planID, &at, &grade, &repsBefore, &stateBefore, &elapsedMs, &flags); err != nil {
				rows.Close()
				return err
			}
			lastRowid = rowid
			count++
			dayYmd := qv2BackfillStudyDayYmd(at, refreshHour, tz)
			isNew := repsBefore == 0 && stateBefore == 0
			isCorrect := grade >= GradeGood
			planID = strings.TrimSpace(planID)
			if planID != "" {
				minDay := minPlanDay[planID]
				if minDay == "" || dayYmd < minDay {
					m := planAgg[planID]
					if m == nil {
						m = make(map[string]*planLogAgg, 8)
						planAgg[planID] = m
					}
					a := m[dayYmd]
					if a == nil {
						a = &planLogAgg{}
						m[dayYmd] = a
					}
					if isNew {
						a.newDone++
					} else {
						a.reviewDone++
					}
					if isCorrect {
						a.correctDone++
					} else {
						a.wrongDone++
					}
				}
			}
			if minProfileDay == "" || dayYmd < minProfileDay {
				a := profileAgg[dayYmd]
				if a == nil {
					a = &profileLogAgg{}
					profileAgg[dayYmd] = a
				}
				a.attempts++
				if isCorrect {
					a.correct++
				}
				if elapsedMs > 0 && flags&(qv2FlagFastAnswer|qv2FlagVeryFast|qv2FlagAnomaly|qv2FlagClockMismatch) == 0 {
					a.validMs += min(elapsedMs, qv2ValidElapsedCapMs)
				}
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if count == 0 {
			break
		}
	}

	if len(planAgg) == 0 && len(profileAgg) == 0 {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if len(planAgg) > 0 {
		stmt, err := tx.PrepareContext(ctx,
			`INSERT OR IGNORE INTO quiz_plan_daily_logs
			   (profile_id, plan_id, day_ymd, new_done, review_done, correct_done, wrong_done)
			 VALUES (?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		for planID, days := range planAgg {
			for dayYmd, a := range days {
				if _, err := stmt.ExecContext(ctx, profileID, planID, dayYmd,
					a.newDone, a.reviewDone, a.correctDone, a.wrongDone); err != nil {
					stmt.Close()
					return err
				}
			}
		}
		stmt.Close()
	}
	if len(profileAgg) > 0 {
		stmt, err := tx.PrepareContext(ctx,
			`INSERT OR IGNORE INTO quiz_profile_daily_stats
			   (profile_id, day_ymd, attempts, correct_count, valid_elapsed_ms)
			 VALUES (?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		for dayYmd, a := range profileAgg {
			if _, err := stmt.ExecContext(ctx, profileID, dayYmd,
				a.attempts, a.correct, a.validMs); err != nil {
				stmt.Close()
				return err
			}
		}
		stmt.Close()
	}
	return tx.Commit()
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

// user is the legacy user database handle. quiz_v2_ai_explain.go still calls it for both
// diagnosis reads and qv2SaveAIDiagnosis writes (that file is outside this commit's file
// ownership), so it stays write-capable; every read path in the owned files calls readDB() and
// every write path calls writeDB().
//
// user 是兼容用的旧用户库句柄。quiz_v2_ai_explain.go 仍用它执行诊断读取与 qv2SaveAIDiagnosis
// 写入（该文件不在本次改动所有权内），因此保持可写；本批改动文件中的所有只读路径调用 readDB()，
// 所有写路径调用 writeDB()。
func (s *QuizV2Service) user() (*sql.DB, error) {
	return s.writeDB()
}

// readDB returns the read-only user database handle, falling back to a single injected userDB
// for tests that construct the service without openUserDB.
//
// readDB 返回只读用户库句柄；若测试直接注入单 userDB，则平滑回退到该句柄。
func (s *QuizV2Service) readDB() (*sql.DB, error) {
	s.userMu.Lock()
	defer s.userMu.Unlock()
	if s.userReadDB != nil {
		return s.userReadDB, nil
	}
	if s.userDB != nil {
		return s.userDB, nil
	}
	if s.userErr != nil {
		return nil, s.userErr
	}
	return nil, errors.New("quiz v2: user database is not initialized")
}

// writeDB returns the single write user database handle, falling back to a single injected
// userDB for tests that construct the service without openUserDB.
//
// writeDB 返回单写用户库句柄；若测试直接注入单 userDB，则平滑回退到该句柄。
func (s *QuizV2Service) writeDB() (*sql.DB, error) {
	s.userMu.Lock()
	defer s.userMu.Unlock()
	if s.userWriteDB != nil {
		return s.userWriteDB, nil
	}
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

// bankAndIndexGen is bankAndIndex plus the current bank generation, used to bind static
// system-bank aggregate caches to the open bank handle.
//
// bankAndIndexGen 在 bankAndIndex 基础上返回当前题库世代号，用于把系统题库静态聚合缓存绑定到当前句柄。
func (s *QuizV2Service) bankAndIndexGen() (*sql.DB, *qv2NodeIndex, uint64, error) {
	s.bankMu.Lock()
	defer s.bankMu.Unlock()
	db, err := s.bankLocked()
	if err != nil {
		return nil, nil, 0, err
	}
	return db, s.nodeCache, s.bankGen, nil
}

func (s *QuizV2Service) currentBankGen() uint64 {
	s.bankMu.Lock()
	defer s.bankMu.Unlock()
	return s.bankGen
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
	s.bankGen++
	s.nodeCache = idx
	s.treeTypeMu.Lock()
	s.sysTreeTypeCache = nil
	s.sysTreeTypeInflight = nil
	s.sysTreeTypeGen = s.bankGen
	s.treeTypeMu.Unlock()
	s.sysAggMu.Lock()
	s.sysAggEntries = nil
	s.sysAggInflight = nil
	s.sysAggMu.Unlock()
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
	db, err := sql.Open(gosqlite.DriverName, qv2DSN(path, qv2BankReadDSNPragmas...))
	if err != nil {
		return nil, nil, fmt.Errorf("quiz v2: open bank: %w", err)
	}
	db.SetMaxOpenConns(3)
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
	var one int
	err := db.QueryRow(`SELECT 1 FROM quiz_questions LIMIT 1`).Scan(&one)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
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
	// QuestionCount is the directory's own count for this node. It is what lets M9 weight
	// subjects without counting quiz_questions.
	//
	// QuestionCount 是目录为这个节点自己记下的题数。正是它让 M9 不必数 quiz_questions 就能
	// 给学科加权。
	QuestionCount int
	Children      []string
	Chapters      []string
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

// scopeValue is the value quiz_questions stores for this node: the tail of a "bank:level:value"
// node id, or the identity of a node whose id does not follow that naming (the older banks).
//
// scopeValue 是 quiz_questions 为这个节点存的值：遵循「库:层级:值」命名的节点取尾部，
// 不遵循该命名的老库节点取 identity。
func (n *qv2NodeInfo) scopeValue() string {
	if strings.Contains(n.NodeID, ":") {
		return qv2ScopeID(n.NodeID)
	}
	return strings.TrimSpace(n.IdentityID)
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
	// chapters is the static per-chapter accounting the M9 scheduler needs: the question count the
	// directory declares for a chapter and the subject that chapter belongs to. It is built once
	// with the index, so weighting subjects never costs a GROUP BY over the question table.
	//
	// chapters 是 M9 调度所需的静态按章记账：目录为一个章节声明的题数，以及该章所属的学科。
	// 它与索引一起只构建一次，因此给学科加权永远不需要对题目表做一次 GROUP BY。
	chapters map[qv2ChapterKey]qv2ChapterRow
}

// qv2ChapterKey names one chapter of one bank, the pair quiz_questions stores as
// (bank_key, chapter_id).
//
// qv2ChapterKey 命名一个库的一个章节，正是 quiz_questions 存成 (bank_key, chapter_id) 的那一对。
type qv2ChapterKey struct{ Bank, Chapter string }

// qv2ChapterRow is what the directory knows about one chapter without reading quiz_questions.
//
// qv2ChapterRow 是目录在不必读 quiz_questions 的前提下对一个章节所知道的东西。
type qv2ChapterRow struct {
	SubjectID string
	Count     int
}

// qv2SubjectKey names one subject of one bank, which is the unit M9 balances.
//
// qv2SubjectKey 命名一个库的一个学科，正是 M9 做均衡的单位。
type qv2SubjectKey struct{ Bank, Subject string }

// qv2SubjectOrderLabel renders a subject key the way a plan stores it: "bank|subject" when the
// bank matters, the bare subject id otherwise.
//
// qv2SubjectOrderLabel 按计划存储它的方式渲染一个学科键：库有意义时是「库|学科」，否则是裸学科 id。
func (k qv2SubjectKey) label(withBank bool) string {
	if withBank {
		return k.Bank + "|" + k.Subject
	}
	return k.Subject
}

// qv2BuildNodeIndex reads the directory tree and precomputes every node's chapter set. A bank
// without a quiz_nodes table yields an empty index: every scope then falls back to the legacy
// value/name match, which is exactly how the engine behaved before the index existed.
//
// qv2BuildNodeIndex 读取目录树并预先算好每个节点的章节集合。没有 quiz_nodes 表的题库得到空索引：
// 所有范围都退回旧的值/名称匹配，也就是索引出现之前引擎的行为。
func qv2BuildNodeIndex(db *sql.DB) *qv2NodeIndex {
	return qv2BuildNodeIndexQuery(context.Background(), db,
		`SELECT node_id, COALESCE(bank_key, ''), COALESCE(parent_id, ''),
		        COALESCE(level, 0), COALESCE(identity_id, ''),
		        COALESCE(question_count, 0)
		   FROM quiz_nodes`, nil)
}

// qv2BuildNodeIndexQuery is the same build over an arbitrary statement, which is how one profile's
// custom trees are indexed: quiz_custom_nodes carries the same columns and needs only a profile
// predicate in front of them.
//
// qv2BuildNodeIndexQuery 是对任意语句的同一构建，单个档案的自定义树正是这样索引的：
// quiz_custom_nodes 携带同样的列，只需要在前面加一个档案谓词。
func qv2BuildNodeIndexQuery(ctx context.Context, db *sql.DB, query string, args []any) *qv2NodeIndex {
	idx := &qv2NodeIndex{
		nodes:    make(map[string]*qv2NodeInfo, 256),
		byIdent:  make(map[string][]string, 256),
		chapters: make(map[qv2ChapterKey]qv2ChapterRow, 256),
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return idx
	}
	defer rows.Close()
	order := make([]string, 0, 256)
	for rows.Next() {
		n := &qv2NodeInfo{}
		if err := rows.Scan(&n.NodeID, &n.BankKey, &n.ParentID, &n.Level, &n.IdentityID, &n.QuestionCount); err != nil {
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

	// Per-chapter static accounting. A chapter is owned by the node that names it ("bank:c:value")
	// or, in a bank whose ids do not follow that naming, by a leaf's identity — exactly the two
	// rules collect() above already uses to build a node's chapter set. The subject a chapter
	// belongs to is its parent node's value in every one of the six banks: 学科 → 章节 in the
	// two-level banks, 学期·学科 → 章节 and 科目大类 → 章节 in the three-level ones.
	//
	// 按章的静态记账。章节由命名它的节点拥有（「库:c:值」），在不遵循该命名的题库里则由叶子的
	// identity 拥有——正是上面 collect() 建节点章节集所用的两条规则。章节所属的学科在六个库里
	// 都是它父节点的值：两层库是学科 → 章节，三层库是学期·学科 → 章节、科目大类 → 章节。
	for _, id := range order {
		n := idx.nodes[id]
		chapter := n.ownChapterKey()
		if chapter == "" && len(n.Children) == 0 {
			chapter = strings.TrimSpace(n.IdentityID)
		}
		if chapter == "" {
			continue
		}
		subject := ""
		if parent, ok := idx.nodes[n.ParentID]; ok {
			subject = parent.scopeValue()
		}
		idx.chapters[qv2ChapterKey{Bank: n.BankKey, Chapter: chapter}] = qv2ChapterRow{
			SubjectID: subject,
			Count:     n.QuestionCount,
		}
	}
	return idx
}

// scopeSubjectTotals adds up the directory's static question counts per subject inside a scope.
//
// It answers "how many new questions does each subject still hold" in O(nodes) instead of
// counting quiz_questions, which is the difference between a few microseconds and a scan of the
// whole bank on every queue read. A bank without a directory, or a scope that resolves to no
// chapter at all, yields an empty map and the caller keeps the historical single-stream order.
//
// scopeSubjectTotals 汇总目录在一个范围内按学科的静态题数。
//
// 它以 O(节点数) 回答「每个学科还剩多少新题」，而不是去数 quiz_questions，这正是几微秒与每次
// 读队列都扫一遍整库之间的区别。没有目录的题库，或一个解析不出任何章节的范围，得到空映射，
// 调用方则保留历史的单流顺序。
func (x *qv2NodeIndex) scopeSubjectTotals(scope dto.QuizPlanScope) map[qv2SubjectKey]int {
	if x == nil || len(x.chapters) == 0 {
		return nil
	}
	banks := qv2TrimList(scope.Banks)
	subjects := qv2TrimList(scope.Subjects)
	chapters := qv2TrimList(scope.Chapters)

	// The scope is a union of four terms, so the chapter set is the union of what each term
	// selects. A completely empty scope means the whole bank.
	//
	// 范围是四项的并集，因此章节集是每一项所选内容的并集。完全空的范围表示整库。
	picked := make(map[qv2ChapterKey]struct{}, len(x.chapters))
	pick := func(k qv2ChapterKey) { picked[k] = struct{}{} }
	if len(banks) == 0 && len(subjects) == 0 && len(chapters) == 0 {
		for k := range x.chapters {
			pick(k)
		}
	} else {
		for _, bank := range banks {
			for k := range x.chapters {
				if k.Bank == bank {
					pick(k)
				}
			}
		}
		for _, id := range append(append([]string{}, subjects...), chapters...) {
			if n := x.node(id); n != nil {
				for _, chapter := range n.Chapters {
					pick(qv2ChapterKey{Bank: n.BankKey, Chapter: chapter})
				}
			}
		}
		for _, loose := range x.unresolved(subjects) {
			for _, value := range qv2ScopeIDs([]string{loose}) {
				for k, row := range x.chapters {
					if row.SubjectID == value {
						pick(k)
					}
				}
			}
		}
		for _, loose := range x.unresolved(chapters) {
			for _, value := range qv2ScopeIDs([]string{loose}) {
				for k := range x.chapters {
					if k.Chapter == value {
						pick(k)
					}
				}
			}
		}
	}

	out := make(map[qv2SubjectKey]int, 8)
	for k := range picked {
		row := x.chapters[k]
		out[qv2SubjectKey{Bank: k.Bank, Subject: row.SubjectID}] += row.Count
	}
	return out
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
	return s != nil && s.cfg != nil &&
		(len(s.cfg.AllQuizPassphrases()) > 0 || len(s.cfg.QuizOwnerPassphraseList()) > 0)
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

// ProfileIDForPassphrase derives the profile id of one passphrase, so an offline tool can import
// into the same account the site serves without re-implementing the hashing scheme.
//
// ProfileIDForPassphrase 派生单个口令的 profile id，使离线工具能导入到站点服务的同一个账号，
// 而不必重新实现一遍哈希方案。
func (s *QuizV2Service) ProfileIDForPassphrase(passphrase string) string {
	return qv2ProfileID(strings.TrimSpace(passphrase))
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
	// Owner passphrases are checked with the same constant-time comparison and the loop still
	// walks the whole list (#2). They are read from their own list rather than merged into the
	// reader list, so the signing key's position [0] never moves.
	//
	// 站主口令用同样的恒定时间比较，且同样走完整个列表（#2）。它们从自己的列表读取而不是并进读者
	// 列表，因此签名密钥的第 [0] 位永不移动。
	for _, p := range s.cfg.QuizOwnerPassphraseList() {
		if subtle.ConstantTimeCompare([]byte(p), submitted) == 1 && !matched {
			hit = qv2ProfileID(p)
			matched = true
		}
	}
	return hit, matched
}

// IsOwnerProfile reports whether a profile unlocked with an owner passphrase (#2).
//
// The comparison is over derived profile ids, not passphrases: the browser only ever holds the
// derived id, so asking "is this the owner" must not require the secret. The loop walks every
// owner entry without an early return so the timing does not reveal which one matched.
//
// IsOwnerProfile 报告一个档案是否用站主口令解锁（#2）。
//
// 比较的是派生出的 profile id 而不是口令：浏览器只持有派生 id，因此「这是不是站主」不能要求秘密。
// 循环走完全部站主条目而不提前返回，使耗时不泄露命中哪一条。
func (s *QuizV2Service) IsOwnerProfile(profileID string) bool {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" || s.cfg == nil {
		return false
	}
	submitted := []byte(profileID)
	matched := false
	for _, p := range s.cfg.QuizOwnerPassphraseList() {
		if subtle.ConstantTimeCompare([]byte(qv2ProfileID(p)), submitted) == 1 {
			matched = true
		}
	}
	return matched
}

// qv2SigningKey returns the HMAC key: the configured share-token key when present, otherwise the
// ephemeral random key generated at construction. It never falls back to a passphrase or the
// empty string, so an unsigned deployment cannot be forged with a guessable key.
//
// qv2SigningKey 返回 HMAC 密钥：优先使用配置的 share-token key，否则使用构造时生成的进程内临时随机密钥。
// 它绝不回退到口令或空串，因此未配置密钥的部署无法用可猜测的密钥伪造 Cookie。
func (s *QuizV2Service) qv2SigningKey() string {
	if s == nil {
		return ""
	}
	if k := strings.TrimSpace(s.signSecret); k != "" {
		return k
	}
	return s.ephemeralSignKey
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
	if s == nil || s.cfg == nil {
		return "", false
	}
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
	if !s.isValidProfileID(profileID) {
		return "", false
	}
	return profileID, true
}

// isValidProfileID checks profileID against the configured passphrase list, caching only valid
// IDs keyed by a config fingerprint so invalid IDs are never cached and config changes revoke
// cookies immediately.
//
// isValidProfileID 按配置口令校验 profileID，仅缓存合法 ID 并以配置指纹为键，
// 绝不缓存非法 ID，配置变更时立即生效。
func (s *QuizV2Service) isValidProfileID(profileID string) bool {
	if s == nil || s.cfg == nil || profileID == "" {
		return false
	}
	all := s.cfg.AllQuizPassphrases()
	owners := s.cfg.QuizOwnerPassphraseList()
	fp := strings.Join(all, "\x00") + "\x01" + strings.Join(owners, "\x00")
	s.validProfileMu.Lock()
	if s.validProfileKey != fp || s.validProfiles == nil {
		valid := make(map[string]struct{}, min(len(all)+len(owners), qv2ValidProfileCacheMax))
		for _, p := range all {
			if id := qv2ProfileID(p); id != "" && len(valid) < qv2ValidProfileCacheMax {
				valid[id] = struct{}{}
			}
		}
		for _, p := range owners {
			if id := qv2ProfileID(p); id != "" && len(valid) < qv2ValidProfileCacheMax {
				valid[id] = struct{}{}
			}
		}
		s.validProfiles = valid
		s.validProfileKey = fp
	}
	_, ok := s.validProfiles[profileID]
	truncated := !ok && len(all)+len(owners) > len(s.validProfiles)
	s.validProfileMu.Unlock()
	if ok {
		return true
	}
	if !truncated {
		return false
	}
	// 配置口令数超过缓存上限时，对未命中的 ID 直接按配置校验，绝不把非法 ID 写入缓存。
	for _, p := range all {
		if qv2ProfileID(p) == profileID {
			return true
		}
	}
	for _, p := range owners {
		if qv2ProfileID(p) == profileID {
			return true
		}
	}
	return false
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

// clone copies a filter so a caller can narrow it without disturbing the scope it came from.
//
// clone 复制一个筛选，使调用方能在不扰动原范围的前提下收窄它。
func (w *qv2Where) clone() *qv2Where {
	if w == nil {
		return &qv2Where{}
	}
	out := &qv2Where{
		conds: append([]string(nil), w.conds...),
		args:  append([]any(nil), w.args...),
	}
	return out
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

// qv2StudyDayBounds is the timezone-less form kept for callers that have no profile in hand. Its
// empty zone resolves to the product default (Asia/Shanghai), never to the server's local zone,
// so a container running in UTC cannot silently shift everybody's day by eight hours.
//
// qv2StudyDayBounds 是无时区的形式，留给手里没有档案的调用方。空时区解析为产品默认值
// （Asia/Shanghai），绝不是服务器本地时区，因此一个跑在 UTC 的容器无法悄悄把所有人的一天挪八小时。
func qv2StudyDayBounds(nowUnix int64, refreshHour int) (dayYmd string, dayStart int64, nextRefresh int64) {
	return qv2StudyDayBoundsInTZ(nowUnix, refreshHour, "")
}

// qv2LoadLocation resolves an IANA zone name, falling back to Asia/Shanghai. The tzdata package
// is embedded (see the blank import) so this works in a scratch container that ships no zoneinfo.
//
// The fixed zone is the fallback rather than time.Local: a deployment container usually runs in
// UTC, and reading "today" from it would hand a Shanghai reader a day that starts at 08:00.
//
// qv2LoadLocation 解析 IANA 时区名，回退到 Asia/Shanghai。tzdata 包已内嵌（见空导入），
// 因此在一个不带 zoneinfo 的精简容器里也能工作。
//
// 回退用固定时区而不是 time.Local：部署容器通常跑在 UTC，按它读「今天」会让上海的读者拿到一个
// 08:00 才开始的一天。
var (
	qv2LocMu    sync.RWMutex
	qv2LocCache = make(map[string]*time.Location, 8)
)

func qv2LoadLocation(tz string) *time.Location {
	name := strings.TrimSpace(tz)
	qv2LocMu.RLock()
	if loc, ok := qv2LocCache[name]; ok {
		qv2LocMu.RUnlock()
		return loc
	}
	qv2LocMu.RUnlock()
	var loc *time.Location
	if name != "" {
		if l, err := time.LoadLocation(name); err == nil {
			loc = l
		}
	}
	if loc == nil {
		loc = time.FixedZone("CST", 8*3600)
		if name != "" {
			// Invalid zone names are not cached to avoid cache pollution.
			//
			// 非法时区名不缓存，避免缓存污染。
			return loc
		}
	}
	qv2LocMu.Lock()
	if len(qv2LocCache) >= qv2LocationCacheMax {
		for k := range qv2LocCache {
			delete(qv2LocCache, k)
			break
		}
	}
	qv2LocCache[name] = loc
	qv2LocMu.Unlock()
	return loc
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
// The columns are read bare rather than wrapped in COALESCE. Every one of them is NOT NULL in the
// bank schema, and a COALESCE wrapper hides the column from the planner: with
// idx_q_scope_order(bank_key, subject_id, chapter_id, sort_order, qid) in place the sort is free,
// while a wrapped column forces a TEMP B-TREE over the whole scope — the single biggest cost at a
// million questions.
//
// qv2DefaultOrder 是一个章节的阅读顺序：库、学科、章节，然后是题库自己的 sort_order。
// 它正是「从上次停下的地方继续」有意义的原因。
//
// 这些列直接读裸列而不是包一层 COALESCE。它们在题库表结构里全是 NOT NULL，而 COALESCE 包装
// 会让规划器看不见这一列：有了 idx_q_scope_order(bank_key, subject_id, chapter_id, sort_order,
// qid) 之后排序是免费的，而包装过的列会迫使整个范围走一次 TEMP B-TREE——百万题下最大的开销。
const qv2DefaultOrder = `bank_key, subject_id, chapter_id, sort_order, qid`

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
		if err := ctx.Err(); err != nil {
			return nil, err
		}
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
	// GraduatedReason is carried so the #10 preset rule can be excluded from the accuracy
	// denominator without loading every full state row.
	//
	// GraduatedReason 被携带，使 #10 的预置规则无需加载每条完整状态行就能被排除在正确率分母之外。
	GraduatedReason string
	// IsDup / DupOf mirror the three-state duplicate marker on quiz_user_state.
	//
	// IsDup / DupOf 镜像 quiz_user_state 上的三态重复标记。
	IsDup int
	DupOf string
	// Extended counters carried for plan analytics so it never needs a second full state query.
	//
	// 扩展计数供计划分析直接复用快照，无需再次全量查询状态表。
	StreakCorrect     int
	DontKnowCount     int
	PartialCount      int
	GuessedCount      int
	DirectMasterCount int
	MisclickCount     int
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
	// dups holds only is_dup == 1 (manual duplicate); simDupAllow holds only is_dup == -1
	// (experimental dedup whitelist). Never treat other non-zero values as duplicates.
	//
	// dups 只装 is_dup == 1（手动重复）；simDupAllow 只装 is_dup == -1（实验去重白名单）。
	// 严禁把其它非零值当成重复。
	dups        map[string]string
	simDupAllow map[string]struct{}
}

// qv2QueryExecer is the shared query/exec surface of *sql.DB and *sql.Tx, letting helpers run
// either on the read pool or inside a single write transaction.
//
// qv2QueryExecer 是 *sql.DB 与 *sql.Tx 共用的查询/执行接口，使辅助函数既可在只读池上运行，
// 也可在单个写事务内运行。
type qv2QueryExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const (
	qv2SnapshotCacheTTL     = 30 * time.Second
	qv2SnapshotCacheMax     = 256
	qv2PrefsCacheTTL        = 5 * time.Minute
	qv2PrefsCacheMax        = 256
	qv2CustomBankCacheTTL   = 5 * time.Minute
	qv2CustomBankCacheMax   = 256
	qv2SysAggCacheMax       = 512
	qv2SysAggCacheTTL      = 10 * time.Minute
	qv2LeaderboardCacheTTL  = 60 * time.Second
	qv2LeaderboardCacheMax  = 64
	qv2LocationCacheMax     = 256
	qv2ValidProfileCacheMax = 256
)

type qv2ProfileCacheEntry struct {
	version uint64
	snap    *qv2UserSnapshot
	snapAt  time.Time
}

type qv2PrefsCacheEntry struct {
	prefs     dto.QuizUserPrefs
	expiresAt time.Time
}

type qv2CustomBankCacheEntry struct {
	customIdx *qv2NodeIndex
	hasCustom bool
	expiresAt time.Time
}

type qv2SysAggCacheEntry struct {
	gen       uint64
	expiresAt time.Time
	val       any
}

type qv2SysAggCall struct {
	done chan struct{}
	val  any
	err  error
}

type qv2LeaderboardCacheEntry struct {
	resp      *dto.QuizLeaderboardResp
	expiresAt time.Time
}

func (s *QuizV2Service) profileCacheEntryLocked(profileID string) *qv2ProfileCacheEntry {
	if s.profileCache == nil {
		s.profileCache = make(map[string]*qv2ProfileCacheEntry, 16)
	}
	entry := s.profileCache[profileID]
	if entry == nil {
		if len(s.profileCache) >= qv2SnapshotCacheMax {
			for k := range s.profileCache {
				delete(s.profileCache, k)
				break
			}
		}
		entry = &qv2ProfileCacheEntry{}
		s.profileCache[profileID] = entry
	}
	return entry
}

// bumpProfileVersion increments a profile's write version and drops its cached snapshot. It must
// only be called after the write transaction has committed successfully.
//
// bumpProfileVersion 递增档案写版本并清空其快照缓存，必须在写事务成功提交之后调用。
func (s *QuizV2Service) bumpProfileVersion(profileID string) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return
	}
	s.profileCacheMu.Lock()
	entry := s.profileCacheEntryLocked(profileID)
	entry.version++
	entry.snap = nil
	entry.snapAt = time.Time{}
	s.profileCacheMu.Unlock()
}

// qv2LoadSnapshot returns the profile's state/card snapshot, cached per (profileID, profileVersion)
// with a 30s TTL and a 256-profile cap. Callers must treat the returned snapshot as read-only.
//
// qv2LoadSnapshot 返回档案状态/卡片快照，按 (profileID, profileVersion) 缓存，30 秒 TTL、上限 256。
// 调用方必须将返回的快照视为只读。
func (s *QuizV2Service) qv2LoadSnapshot(ctx context.Context, profileID string) (*qv2UserSnapshot, error) {
	profileID = strings.TrimSpace(profileID)
	s.profileCacheMu.Lock()
	entry := s.profileCacheEntryLocked(profileID)
	ver := entry.version
	if entry.snap != nil && time.Since(entry.snapAt) < qv2SnapshotCacheTTL {
		snap := entry.snap
		s.profileCacheMu.Unlock()
		return snap, nil
	}
	s.profileCacheMu.Unlock()

	db, err := s.readDB()
	if err != nil {
		return nil, err
	}
	snap, err := qv2LoadSnapshotFromDB(ctx, db, profileID)
	if err != nil {
		return nil, err
	}

	s.profileCacheMu.Lock()
	cur := s.profileCacheEntryLocked(profileID)
	if cur.version == ver && (cur.snap == nil || time.Since(cur.snapAt) >= qv2SnapshotCacheTTL) {
		cur.snap = snap
		cur.snapAt = time.Now()
	}
	s.profileCacheMu.Unlock()
	return snap, nil
}

func qv2LoadSnapshotFromDB(ctx context.Context, db *sql.DB, profileID string) (*qv2UserSnapshot, error) {
	snap := &qv2UserSnapshot{
		states:      make(map[string]qv2UserStat),
		due:         make(map[string]int64),
		cards:       make(map[string]struct{}),
		cardMap:     make(map[string]FSRSCard),
		dups:        make(map[string]string),
		simDupAllow: make(map[string]struct{}),
	}
	rows, err := db.QueryContext(ctx,
		`SELECT qid, status, attempt_count, wrong_count, is_wrong_book, is_favorite, updated_at,
		        COALESCE(graduated_reason, ''), COALESCE(is_dup, 0), COALESCE(dup_of, ''),
		        COALESCE(streak_correct, 0), COALESCE(dont_know_count, 0), COALESCE(partial_count, 0),
		        COALESCE(guessed_count, 0), COALESCE(direct_master_count, 0), COALESCE(misclick_count, 0)
		   FROM quiz_user_state WHERE profile_id = ?`, profileID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var qid string
		var st qv2UserStat
		var wrong, fav int
		if err := rows.Scan(&qid, &st.Status, &st.Attempts, &st.WrongCount, &wrong, &fav,
			&st.UpdatedAt, &st.GraduatedReason, &st.IsDup, &st.DupOf,
			&st.StreakCorrect, &st.DontKnowCount, &st.PartialCount,
			&st.GuessedCount, &st.DirectMasterCount, &st.MisclickCount); err != nil {
			rows.Close()
			return nil, err
		}
		st.IsWrong = wrong != 0
		st.IsFavorite = fav != 0
		snap.states[qid] = st
		if st.IsDup == 1 {
			snap.dups[qid] = st.DupOf
		} else if st.IsDup == -1 {
			snap.simDupAllow[qid] = struct{}{}
		}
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
			if _, isDup := snap.dups[qid]; !isDup {
				snap.due[qid] = c.DueAt
			}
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
	db, err := s.readDB()
	if err != nil {
		return nil, err
	}
	return qv2LoadStatesWith(ctx, db, profileID, qids)
}

// qv2LoadStatesWith loads full state rows through the given query handle.
//
// qv2LoadStatesWith 通过给定查询句柄加载完整状态行。
func qv2LoadStatesWith(ctx context.Context, q qv2QueryExecer, profileID string, qids []string) (map[string]dto.QuizUserStateDTO, error) {
	out := make(map[string]dto.QuizUserStateDTO, len(qids))
	if len(qids) == 0 {
		return out, nil
	}
	for _, chunk := range qv2Chunks(qids, qv2ChunkSize) {
		query := `SELECT qid, status, last_choice, last_correct, attempt_count, wrong_count,
		             streak_correct, COALESCE(dont_know_count, 0), COALESCE(partial_count, 0),
		             COALESCE(guessed_count, 0), COALESCE(direct_master_count, 0),
		             is_wrong_book, is_favorite, note_text, updated_at,
		             COALESCE(best_streak, 0), COALESCE(last_streak_day, ''),
		             COALESCE(graduated_reason, ''), COALESCE(clean_streak, 0),
		             COALESCE(last_clean_at, 0), COALESCE(first_wrong_at, 0),
		             COALESCE(first_wrong_grade, 0), COALESCE(flashback_count, 0),
		             COALESCE(misclick_count, 0), COALESCE(is_dup, 0), COALESCE(dup_of, '')
		        FROM quiz_user_state WHERE profile_id = ? AND qid IN ` + qv2In(len(chunk))
		args := append([]any{profileID}, qv2AnyStrings(chunk)...)
		rows, err := q.QueryContext(ctx, query, args...)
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
				&st.LastCleanAt, &st.FirstWrongAt, &st.FirstWrongGrade, &st.FlashbackCount,
				&st.MisclickCount, &st.IsDup, &st.DupOf); err != nil {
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

// qv2LoadStateWith loads one state row through the given query handle.
//
// qv2LoadStateWith 通过给定查询句柄加载一条状态行。
func qv2LoadStateWith(ctx context.Context, q qv2QueryExecer, profileID, qid string) (*dto.QuizUserStateDTO, error) {
	m, err := qv2LoadStatesWith(ctx, q, profileID, []string{qid})
	if err != nil {
		return nil, err
	}
	if st, ok := m[qid]; ok {
		return &st, nil
	}
	return nil, nil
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
	db, err := s.writeDB()
	if err != nil {
		return err
	}
	return qv2SaveStateWith(ctx, db, profileID, st)
}

// qv2SaveStateWith upserts one state row through the given query/exec handle (DB or Tx).
//
// qv2SaveStateWith 通过给定句柄（DB 或 Tx）写入一条状态行（存在则更新）。
func qv2SaveStateWith(ctx context.Context, q qv2QueryExecer, profileID string, st dto.QuizUserStateDTO) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO quiz_user_state
		   (profile_id, qid, status, last_choice, last_correct, attempt_count, wrong_count,
		    streak_correct, dont_know_count, partial_count, guessed_count, direct_master_count,
		    is_wrong_book, is_favorite, note_text, updated_at,
		    best_streak, last_streak_day, graduated_reason, clean_streak, last_clean_at,
		    first_wrong_at, first_wrong_grade, flashback_count, misclick_count, is_dup, dup_of)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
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
		   last_clean_at = excluded.last_clean_at,
		   first_wrong_at = excluded.first_wrong_at,
		   first_wrong_grade = excluded.first_wrong_grade,
		   flashback_count = excluded.flashback_count,
		   misclick_count = excluded.misclick_count,
		   is_dup = excluded.is_dup,
		   dup_of = excluded.dup_of`,
		profileID, st.QID, st.Status, st.LastChoice, qv2BoolToInt(st.LastCorrect),
		st.AttemptCount, st.WrongCount, st.StreakCorrect,
		st.DontKnowCount, st.PartialCount, st.GuessedCount, st.DirectMasterCount,
		qv2BoolToInt(st.IsWrongBook), qv2BoolToInt(st.IsFavorite), st.NoteText, st.UpdatedAt,
		st.BestStreak, st.LastStreakDay, st.GraduatedReason, st.CleanStreak, st.LastCleanAt,
		st.FirstWrongAt, st.FirstWrongGrade, st.FlashbackCount, st.MisclickCount, st.IsDup, st.DupOf)
	return err
}

// qv2CardCols is the shared select list for a memory card. Column order matches qv2ScanCard
// exactly; the two must be edited together.
//
// qv2CardCols 是记忆卡片的共用选择列表。列顺序与 qv2ScanCard 严格一致，两者必须一起修改。
const qv2CardCols = `qid, state, stability, difficulty, reps, lapses, due_at, last_review_at,
	COALESCE(grade, 0), COALESCE(day_reps, 0), COALESCE(day_recovered, 0), COALESCE(day_ymd, ''),
	COALESCE(day_failed, 0), COALESCE(last_interval, 0), COALESCE(overdue_days, 0),
	COALESCE(fuzz_pct, 0), COALESCE(last_r, 0), COALESCE(last_h, 0), COALESCE(algo_ver, 0),
	COALESCE(stability_before_day, 0)`

// qv2CardDayCols is the per-study-day half of a card (#7/#12).
//
// qv2CardDayCols 是卡片按学习日的那一半列（#7/#12）。
const qv2CardDayCols = `COALESCE(day_streak, 0), COALESCE(day_d_drop, 0), COALESCE(flashback_seq, 0),
	COALESCE(wrong_cleared_ymd, '')`

// qv2CardAllCols is qv2CardCols plus the per-day columns, used by single-card reads so the card
// and its day counters come back in one query.
//
// qv2CardAllCols 是 qv2CardCols 加上按日列，用于单卡读取一次查回卡片与按日计数。
const qv2CardAllCols = qv2CardCols + `, ` + qv2CardDayCols

// qv2ScanCard reads one row of qv2CardCols into a card.
//
// qv2ScanCard 把 qv2CardCols 的一行读进一张卡片。
func qv2ScanCard(sc qv2Scanner, qid *string, c *FSRSCard) error {
	return sc.Scan(qid, &c.State, &c.Stability, &c.Difficulty, &c.Reps, &c.Lapses,
		&c.DueAt, &c.LastReviewAt, &c.Grade, &c.DayReps, &c.DayRecovered, &c.DayYmd,
		&c.DayFailed, &c.LastInterval, &c.OverdueDays, &c.FuzzPct, &c.LastR, &c.LastH, &c.AlgoVer,
		&c.StabilityBeforeDay)
}

// qv2LoadCards loads the memory cards for one page of questions.
//
// qv2LoadCards 为一页题目加载记忆卡片。
func (s *QuizV2Service) qv2LoadCards(ctx context.Context, profileID string, qids []string) (map[string]FSRSCard, error) {
	out := make(map[string]FSRSCard, len(qids))
	if len(qids) == 0 {
		return out, nil
	}
	db, err := s.readDB()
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
	db, err := s.writeDB()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx,
		`INSERT INTO quiz_srs_cards
		   (profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at,
		    grade, day_reps, day_recovered, day_ymd, day_failed, last_interval, overdue_days,
		    fuzz_pct, last_r, last_h, algo_ver, stability_before_day)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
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
		   algo_ver = excluded.algo_ver,
		   stability_before_day = excluded.stability_before_day`,
		profileID, qid, c.State, c.Stability, c.Difficulty, c.Reps, c.Lapses, c.DueAt, c.LastReviewAt,
		c.Grade, c.DayReps, c.DayRecovered, c.DayYmd, c.DayFailed, c.LastInterval, c.OverdueDays,
		c.FuzzPct, c.LastR, c.LastH, c.AlgoVer, c.StabilityBeforeDay)
	return err
}

// qv2SaveCardAndDayWith upserts one memory card and its per-study-day counters in one statement.
//
// qv2SaveCardAndDayWith 用单条 UPSERT 写入一张记忆卡片及其按学习日计数。
func qv2SaveCardAndDayWith(ctx context.Context, q qv2QueryExecer, profileID, qid string, c FSRSCard, day qv2CardDay) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO quiz_srs_cards
		   (profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at,
		    grade, day_reps, day_recovered, day_ymd, day_failed, last_interval, overdue_days,
		    fuzz_pct, last_r, last_h, algo_ver, stability_before_day,
		    day_streak, day_d_drop, flashback_seq, wrong_cleared_ymd)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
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
		   algo_ver = excluded.algo_ver,
		   stability_before_day = excluded.stability_before_day,
		   day_streak = excluded.day_streak,
		   day_d_drop = excluded.day_d_drop,
		   flashback_seq = excluded.flashback_seq,
		   wrong_cleared_ymd = excluded.wrong_cleared_ymd`,
		profileID, qid, c.State, c.Stability, c.Difficulty, c.Reps, c.Lapses, c.DueAt, c.LastReviewAt,
		c.Grade, c.DayReps, c.DayRecovered, c.DayYmd, c.DayFailed, c.LastInterval, c.OverdueDays,
		c.FuzzPct, c.LastR, c.LastH, c.AlgoVer, c.StabilityBeforeDay,
		day.DayStreak, day.DayDDrop, day.FlashbackSeq, day.WrongClearedYmd)
	return err
}

// qv2SaveCardAndDay upserts one memory card and its per-day counters through the write handle.
//
// qv2SaveCardAndDay 通过写句柄写入一张记忆卡片及其按日计数。
func (s *QuizV2Service) qv2SaveCardAndDay(ctx context.Context, profileID, qid string, c FSRSCard, day qv2CardDay) error {
	db, err := s.writeDB()
	if err != nil {
		return err
	}
	return qv2SaveCardAndDayWith(ctx, db, profileID, qid, c, day)
}

// qv2LoadCardDay reads the per-study-day half of one card (#7/#12).
//
// It is a separate read rather than more columns on qv2CardCols because the card's own select list
// is shared with the snapshot loader, which must stay narrow: the snapshot walks every card of a
// profile and has no use for the day counters. The query is one primary-key lookup.
//
// qv2LoadCardDay 读取一张卡片的按学习日那一半（#7/#12）。
//
// 它是独立的一次读取，而不是往 qv2CardCols 里加列：那份列清单与快照加载器共用，而快照必须保持窄——
// 它会走遍一个档案的全部卡片，完全用不到按日计数。这次查询只是一次主键定位。
func (s *QuizV2Service) qv2LoadCardDay(ctx context.Context, profileID, qid string) (qv2CardDay, error) {
	db, err := s.readDB()
	if err != nil {
		return qv2CardDay{}, err
	}
	var day qv2CardDay
	err = db.QueryRowContext(ctx,
		`SELECT `+qv2CardDayCols+`
		   FROM quiz_srs_cards WHERE profile_id = ? AND qid = ?`, profileID, qid).
		Scan(&day.DayStreak, &day.DayDDrop, &day.FlashbackSeq, &day.WrongClearedYmd)
	if errors.Is(err, sql.ErrNoRows) {
		return qv2CardDay{}, nil
	}
	if err != nil {
		return qv2CardDay{}, err
	}
	return day, nil
}

// qv2LoadCardAndDayWith reads one memory card and its per-day counters in a single query.
//
// qv2LoadCardAndDayWith 用单条查询读取一张记忆卡片及其按日计数。
func qv2LoadCardAndDayWith(ctx context.Context, q qv2QueryExecer, profileID, qid string) (FSRSCard, qv2CardDay, error) {
	var card FSRSCard
	var day qv2CardDay
	var qidOut string
	row := q.QueryRowContext(ctx,
		`SELECT `+qv2CardAllCols+` FROM quiz_srs_cards WHERE profile_id = ? AND qid = ?`, profileID, qid)
	err := row.Scan(&qidOut, &card.State, &card.Stability, &card.Difficulty, &card.Reps, &card.Lapses,
		&card.DueAt, &card.LastReviewAt, &card.Grade, &card.DayReps, &card.DayRecovered, &card.DayYmd,
		&card.DayFailed, &card.LastInterval, &card.OverdueDays, &card.FuzzPct, &card.LastR, &card.LastH,
		&card.AlgoVer, &card.StabilityBeforeDay,
		&day.DayStreak, &day.DayDDrop, &day.FlashbackSeq, &day.WrongClearedYmd)
	if errors.Is(err, sql.ErrNoRows) {
		return FSRSCard{}, qv2CardDay{}, nil
	}
	if err != nil {
		return FSRSCard{}, qv2CardDay{}, err
	}
	return card, day, nil
}

func (s *QuizV2Service) qv2LoadCardAndDay(ctx context.Context, profileID, qid string) (FSRSCard, qv2CardDay, error) {
	db, err := s.readDB()
	if err != nil {
		return FSRSCard{}, qv2CardDay{}, err
	}
	return qv2LoadCardAndDayWith(ctx, db, profileID, qid)
}

// qv2SaveCardDay writes the per-study-day half of one card (#7/#12).
//
// The row is created first when it does not exist yet, because a card is written before its day
// counters on the very first answer: an UPDATE that matched nothing would silently lose the streak
// of a brand-new question.
//
// qv2SaveCardDay 写入一张卡片的按学习日那一半（#7/#12）。
//
// 行不存在时先建行，因为第一次作答时卡片先于按日计数被写入：一条什么都没匹配到的 UPDATE 会
// 静默丢掉一道全新题目的连对。
func (s *QuizV2Service) qv2SaveCardDay(ctx context.Context, profileID, qid string, day qv2CardDay) error {
	db, err := s.writeDB()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx,
		`INSERT INTO quiz_srs_cards (profile_id, qid, day_streak, day_d_drop, flashback_seq,
		                            wrong_cleared_ymd)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(profile_id, qid) DO UPDATE SET
		   day_streak = excluded.day_streak,
		   day_d_drop = excluded.day_d_drop,
		   flashback_seq = excluded.flashback_seq,
		   wrong_cleared_ymd = excluded.wrong_cleared_ymd`,
		profileID, qid, day.DayStreak, day.DayDDrop, day.FlashbackSeq, day.WrongClearedYmd)
	return err
}

// qv2DeleteCard removes one memory card.
//
// Only a retracted first answer uses it: if the undone answer created the card, putting the card
// back means there is no card, not a card full of zeros — a zero-stability card would be handed
// out by the review queue as if the question had been learned.
//
// qv2DeleteCard 删除一张记忆卡片。
//
// 只有「被撤回的首答」用它：若被撤销的作答正是创建卡片的那次，把卡片放回去就是没有卡片，而不是
// 一张全零的卡片——零 stability 的卡片会被复习队列当成已学过的题发出来。
func (s *QuizV2Service) qv2DeleteCard(ctx context.Context, profileID, qid string) error {
	db, err := s.writeDB()
	if err != nil {
		return err
	}
	return qv2DeleteCardWith(ctx, db, profileID, qid)
}

func qv2DeleteCardWith(ctx context.Context, q qv2QueryExecer, profileID, qid string) error {
	_, err := q.ExecContext(ctx,
		`DELETE FROM quiz_srs_cards WHERE profile_id = ? AND qid = ?`, profileID, qid)
	return err
}

// qv2CardDTO converts a card to its wire form with the human interval label. nextRefresh is the
// profile's next study-day boundary, so "明天复习" is aligned on the day the reader will
// actually study rather than on 24 hours from this second.
//
// qv2CardDTO 把卡片转成传输形态，并附上人话间隔标签。nextRefresh 是账号的下一个学习日边界，
// 因此「明天复习」对齐到读者真正会学习的那一天，而不是此刻起 24 小时。
func qv2CardDTO(qid string, c FSRSCard, now, nextRefresh int64) *dto.QuizSRSCardDTO {
	return qv2CardDTODay(qid, c, qv2CardDay{}, now, nextRefresh)
}

// qv2CardDTODay is qv2CardDTO plus the per-study-day half (#7/#12): the day streak, the day's
// difficulty drop, the last accepted flashback sequence and the day the wrong book was cleared.
//
// Callers that do not track the day counters pass the zero value, which renders exactly like the
// fields not existing — they are omitempty.
//
// qv2CardDTODay 是 qv2CardDTO 加上按学习日那一半（#7/#12）：当日连对、当日难度下降量、最后一次被
// 接受的回闪序号，以及错题本被清除的那一天。
//
// 不跟踪按日计数的调用方传零值，渲染结果与这些字段不存在完全一致——它们都是 omitempty。
func qv2CardDTODay(qid string, c FSRSCard, day qv2CardDay, now, nextRefresh int64) *dto.QuizSRSCardDTO {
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
		DayStreak:       day.DayStreak,
		DayDDrop:        qv2Round2(day.DayDDrop),
		FlashbackSeq:    day.FlashbackSeq,
		WrongClearedYmd: day.WrongClearedYmd,
	}
}

// ── Question decoration ───────────────────────────────────────────────────────────────────

// qv2LoadGroups loads the shared-stem groups for a page, including how many questions each
// group holds so the UI can say "3/5" while walking a case cluster.
//
// qv2LoadGroups 为一页题目加载共用题干题组，并带上每组题数，使界面在走病例串题时能显示「3/5」。
func qv2LoadGroups(ctx context.Context, db *sql.DB, keys []string) (map[string]dto.QuizGroupDTO, error) {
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
func (s *QuizV2Service) qv2Decorate(ctx context.Context, profileID string, banks *qv2Banks,
	rows []qv2QuestionRow) ([]dto.QuizQuestionDTO, error) {
	if len(rows) == 0 {
		return []dto.QuizQuestionDTO{}, nil
	}
	qids := make([]string, 0, len(rows))
	groupKeys := make([]string, 0, len(rows))
	for _, r := range rows {
		qids = append(qids, r.QID)
		if strings.TrimSpace(r.GroupKey) != "" {
			groupKeys = append(groupKeys, r.GroupKey)
		}
	}
	groups, err := banks.groups(ctx, groupKeys)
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
			q.IsDup = stCopy.IsDup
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
	case "markeddup", "mydup":
		return "markeddup"
	}
	return ""
}

// qv2QIDSet runs a single-column qid query into a set.
//
// qv2QIDSet 把单列 qid 查询读成集合。
func (s *QuizV2Service) qv2QIDSet(ctx context.Context, query string, args ...any) (map[string]struct{}, error) {
	db, err := s.readDB()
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
	if len(qids) == 0 {
		return qids, nil
	}
	dupSet, err := s.qv2QIDSet(ctx,
		`SELECT qid FROM quiz_user_state WHERE profile_id = ? AND is_dup = 1`, profileID)
	if err != nil {
		return nil, err
	}
	if token == "markeddup" {
		out := make([]string, 0, len(qids))
		for _, qid := range qids {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if _, ok := dupSet[qid]; ok {
				out = append(out, qid)
			}
		}
		return out, nil
	}
	var set map[string]struct{}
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
	}
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(qids))
	for _, qid := range qids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// is_dup == 1 is hidden from every normal status bucket; status=markeddup is the only
		// bucket that shows them so the reader can restore them.
		if _, isDup := dupSet[qid]; isDup {
			continue
		}
		if token == "" || token == "highfreq" {
			out = append(out, qid)
			continue
		}
		if _, ok := set[qid]; ok {
			if token == "new" {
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
	banks, idx, err := s.qv2BanksFor(ctx, profileID)
	if err != nil {
		return nil, err
	}
	// A page filtered to one imported bank never touches the system library at all.
	//
	// 限定到某个已导入题库的分页完全不碰系统题库。
	if qv2IsCustomBankKey(req.Bank) {
		banks = banks.customOnly()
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
	qids, err := banks.candidateQIDs(ctx, build(useFTS), order)
	if err != nil && useFTS {
		// The FTS table may be missing or tokenised differently than expected; LIKE always
		// works, so a broken index degrades the search instead of failing the page.
		//
		// FTS 表可能缺失、分词方式也可能与预期不同；LIKE 总是可用，因此索引坏了只是让搜索退化，
		// 而不是让整页失败。
		qids, err = banks.candidateQIDs(ctx, build(false), order)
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
		if alt, altErr := banks.candidateQIDs(ctx, build(false), order); altErr == nil {
			qids = alt
		}
	}

	qids, err = s.qv2FilterByStatus(ctx, profileID, token, qids)
	if err != nil {
		return nil, err
	}

	resp := &dto.QuizQuestionsResp{
		Total:      len(qids),
		Offset:     offset,
		Limit:      limit,
		Page:       offset/limit + 1,
		PageSize:   limit,
		TotalPages: (len(qids) + limit - 1) / limit,
		HasMore:    offset+limit < len(qids),
		SnapshotAt: time.Now().Unix(),
		Questions:  []dto.QuizQuestionDTO{},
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
	rows, err := banks.loadByQIDs(ctx, qids[offset:end])
	if err != nil {
		return nil, err
	}
	questions, err := s.qv2Decorate(ctx, profileID, banks, rows)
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
	db, err := s.readDB()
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
	db, err := s.writeDB()
	if err != nil {
		return err
	}
	return qv2SaveCheckpointWith(ctx, db, profileID, scopeKey, qid, index)
}

func qv2SaveCheckpointWith(ctx context.Context, q qv2QueryExecer, profileID, scopeKey, qid string, index int) error {
	if strings.TrimSpace(scopeKey) == "" {
		return nil
	}
	_, err := q.ExecContext(ctx,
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
	s.bumpProfileVersion(profileID)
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
// qv2MaxFlashbacksPerDay is the historical name of the daily flashback cap. The value now lives in
// qv2MaxSameDayFlashbacks (#7), where it was split from the same-day rescue cap so the two limits
// can move independently: six consolidation flashes are allowed per day, but only one of them may
// be the short-term S rescue that has to stay under the stability the day started with.
//
// qv2MaxFlashbacksPerDay 是每日回闪上限的历史名字。值现在在 qv2MaxSameDayFlashbacks（#7）里，在那里它与
// 同日补救上限拆开，使两条限制可以各自调整：每天允许六次巩固回闪，但其中只有一次可以是必须守在当日
// 起始 stability 之下的短期 S 补救。
const qv2MaxFlashbacksPerDay = qv2MaxSameDayFlashbacks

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

// qv2ValidElapsedCapMs is the ceiling on how much of one answer's elapsed time counts towards the
// day's valid study time. A tab left open for an hour is not an hour of study, and the daily
// aggregate is what M10's time budget reads.
//
// qv2ValidElapsedCapMs 是单次作答计入当日有效学习时长的上限。一个开着不管的标签页不是一小时的
// 学习，而这个日级聚合正是 M10 时间预算读取的东西。
const qv2ValidElapsedCapMs int64 = 600000

// The per-question-type ceilings on how much elapsed time one answer may claim. They exist because
// the reader's own machine reports the time, and a tab left open overnight reports a night: the
// server stores the ceiling instead and marks the row with qv2FlagElapsedCapped, which keeps that
// sample out of the reading-speed and time-budget statistics entirely.
//
// The numbers follow how long the type honestly takes to read and write, not how long it may take
// to think: 论述题 and the case types are written answers, 简答题 is shorter, 名词解释 and the
// A3/A4 case cluster are shorter still, and a single choice is a click.
//
// 这是每种题型允许一次作答声称的耗时上限。它存在的原因是耗时由读者自己的机器上报，而一个晾了
// 一夜的标签页会报出一整夜：服务端存上限，并给这一行打上 qv2FlagElapsedCapped，从而把该样本
// 完全排除在阅读速度与时间预算统计之外。
//
// 这些数字跟着「读完并写下要多久」走，而不是「想多久都算」：论述题与病例题是书写题，简答题更短，
// 名词解释与 A3/A4 病例串更短，而单选只是一次点击。
const (
	qv2ElapsedCapEssayMs   int64 = 300000 // 论述题 / 病例分析 / 病史采集
	qv2ElapsedCapShortMs   int64 = 240000 // 简答题
	qv2ElapsedCapTermMs    int64 = 180000 // 名词解释
	qv2ElapsedCapCaseMs    int64 = 180000 // A3/A4 病例串（共用病例）
	qv2ElapsedCapDefaultMs int64 = 120000 // 其余题型
)

// qv2MaxElapsedMsForType returns the elapsed-time ceiling of one question type.
//
// The question row carries no group type, so a case cluster is recognised by its type string
// ("A3"/"A4"/"共用病例"/"病例串"), which is the only signal the frozen bank schema offers here.
//
// qv2MaxElapsedMsForType 返回一种题型的耗时上限。
//
// 题目行不带题组类型，因此病例串靠类型串（"A3"/"A4"/"共用病例"/"病例串"）识别——这是冻结的题库
// 表结构在这里唯一提供的信号。
func qv2MaxElapsedMsForType(q *qv2QuestionRow) int64 {
	if q == nil {
		return qv2ElapsedCapDefaultMs
	}
	typeStr := strings.ToUpper(strings.TrimSpace(q.TypeStr))
	switch {
	case strings.Contains(typeStr, "论述") || strings.Contains(typeStr, "病例分析") ||
		strings.Contains(typeStr, "病史采集"):
		return qv2ElapsedCapEssayMs
	case strings.Contains(typeStr, "简答"):
		return qv2ElapsedCapShortMs
	case strings.Contains(typeStr, "名词解释"):
		return qv2ElapsedCapTermMs
	case strings.Contains(typeStr, "A3") || strings.Contains(typeStr, "A4") ||
		strings.Contains(typeStr, "共用病例") || strings.Contains(typeStr, "病例串"):
		return qv2ElapsedCapCaseMs
	}
	return qv2ElapsedCapDefaultMs
}

// qv2CleanExcludedTrace validates the option-elimination process data against the question's own
// option letters (M11/A2). Two rules are enforced here rather than in the browser:
//
//  1. A letter that is not an option of this question is dropped from both the trace and the final
//     set, so a client cannot invent exclusions to steer the AI diagnosis.
//  2. A submission whose own answer is still in the final excluded set is a self-contradiction:
//     the reader evidently selected it, so the server removes it from the final set and appends
//     the "in" event the click should have produced.
//
// A question whose options are not carried on the row itself (a B1 shared-option item keeps them
// on its group) has no legal set to check against; its letters are only normalised, never dropped,
// because the server cannot prove one of them illegal.
//
// qv2CleanExcludedTrace 按题目自己的选项字母校验排除过程数据（M11/A2）。两条规则在这里而不是在
// 浏览器里执行：
//
//  1. 不属于该题选项的字母会同时从轨迹与最终集合中被丢弃，客户端因此无法凭空造出排除来引导 AI 诊断。
//  2. 提交的答案仍在最终排除集合里是自相矛盾：读者显然选中了它，因此服务端把它从最终集合移除，
//     并补上那次点击本应产生的 "in" 事件。
//
// 选项不在题目行上的题（B1 共用选项题把选项放在题组上）没有可比对的合法集合；它的字母只做归一化、
// 绝不丢弃，因为服务端无法证明其中哪个非法。
func qv2CleanExcludedTrace(options []dto.QuizOptionDTO, trace []dto.QuizExcludedStepDTO,
	final []string, choice string, elapsedMs int64) ([]dto.QuizExcludedStepDTO, []string) {

	legal := make(map[string]struct{}, len(options))
	for _, o := range options {
		if key := strings.ToUpper(strings.TrimSpace(o.Key)); key != "" {
			legal[key] = struct{}{}
		}
	}
	validate := len(legal) > 0

	cleanedTrace := make([]dto.QuizExcludedStepDTO, 0, len(trace))
	for _, step := range trace {
		opt := strings.ToUpper(strings.TrimSpace(step.Opt))
		act := strings.ToLower(strings.TrimSpace(step.Act))
		if opt == "" || (act != "ex" && act != "in") {
			continue
		}
		if validate {
			if _, ok := legal[opt]; !ok {
				continue
			}
		}
		cleanedTrace = append(cleanedTrace, dto.QuizExcludedStepDTO{
			Opt:  opt,
			Disp: strings.ToUpper(strings.TrimSpace(step.Disp)),
			T:    max(0, step.T),
			Act:  act,
		})
	}

	seen := make(map[string]struct{}, len(final))
	cleanedFinal := make([]string, 0, len(final))
	for _, raw := range final {
		opt := strings.ToUpper(strings.TrimSpace(raw))
		if opt == "" {
			continue
		}
		if validate {
			if _, ok := legal[opt]; !ok {
				continue
			}
		}
		if _, dup := seen[opt]; dup {
			continue
		}
		seen[opt] = struct{}{}
		cleanedFinal = append(cleanedFinal, opt)
	}

	// The reader's own answer wins over their elimination state: selecting an option that is still
	// crossed out means the crossing was stale, not that the answer is invalid.
	//
	// 读者自己的答案优先于他的排除状态：选中一个仍被划掉的选项，说明那次划掉已过期，而不是答案无效。
	for _, letter := range qv2Letters(strings.ToUpper(strings.TrimSpace(choice))) {
		key := string(letter)
		if _, ok := seen[key]; !ok {
			continue
		}
		delete(seen, key)
		kept := cleanedFinal[:0]
		for _, opt := range cleanedFinal {
			if opt != key {
				kept = append(kept, opt)
			}
		}
		cleanedFinal = kept
		cleanedTrace = append(cleanedTrace, dto.QuizExcludedStepDTO{
			Opt: key, T: max(0, elapsedMs), Act: "in",
		})
	}
	return cleanedTrace, cleanedFinal
}

// qv2MarkFirstWrong records the first failure of a question. It writes once and never overwrites:
// the trajectory header must stay the first time the reader failed, not the most recent one.
//
// qv2MarkFirstWrong 记录一道题的首次失误。它只写一次、后续不覆盖：轨迹头部必须保持读者第一次失误的
// 时刻，而不是最近一次。
func qv2MarkFirstWrong(st *dto.QuizUserStateDTO, grade int, now int64) {
	if st == nil || grade > GradePartial || st.FirstWrongAt > 0 {
		return
	}
	st.FirstWrongAt = now
	st.FirstWrongGrade = grade
}

// qv2AttemptMeta is the response half of one attempt, stored as JSON on its review-log row so an
// idempotent replay can answer without re-grading (Ops-1).
//
// It holds only what cannot be read back from the live card and state: the verdict itself, the
// model answer at the time, and the three response-only flags. Everything else in the response is
// re-read, because a replay must reflect the reader's current card, not the one it had then.
//
// qv2AttemptMeta 是一次作答的响应那一半，以 JSON 存在它的复习日志行上，使幂等重放无需重新判分就能回答
// （Ops-1）。
//
// 它只保存无法从当前卡片与状态读回的东西：判定本身、当时的参考答案，以及三个只属于响应的标记。
// 响应中的其余部分都重新读取，因为重放必须反映读者此刻的卡片，而不是当时的。
type qv2AttemptMeta struct {
	Correct             bool   `json:"correct"`
	CorrectAnswer       string `json:"correctAnswer,omitempty"`
	Grade               int    `json:"grade,omitempty"`
	NeedsRating         bool   `json:"needsRating,omitempty"`
	FlashbackRejected   bool   `json:"flashbackRejected,omitempty"`
	FlashbackCapReached bool   `json:"flashbackCapReached,omitempty"`
	QuickSlashed        bool   `json:"quickSlashed,omitempty"`
	NextLabel           string `json:"nextLabel,omitempty"`
	DayYmd              string `json:"dayYmd,omitempty"`
	PlanID              string `json:"planId,omitempty"`
}

// qv2DailyStatsSummary computes the #15 de-duplicated counters for one study day: how many distinct
// questions the profile finished and how many of them belong to one plan.
//
// Both figures are COUNT(DISTINCT qid) over quiz_review_log with retracted = 0, so re-answering the
// same question ten times still counts once, and a retracted answer stops counting the moment it is
// taken back. The day is the study-day window the scheduler itself uses (dayStart .. nextRefresh),
// which is why the caller passes the bounds instead of a date string: quiz_review_log has no day
// column and deriving one per row would defeat the index.
//
// qv2DailyStatsSummary 计算一个学习日 #15 的去重计数：档案完成了多少道不同的题，其中多少属于某个计划。
//
// 两个数字都是对 quiz_review_log 的 COUNT(DISTINCT qid) 且 retracted = 0，因此同一道题答十次仍只算一次，
// 而被撤回的作答在撤回的那一刻就不再计数。日是调度器自己使用的学习日窗口（dayStart..nextRefresh），
// 这也正是调用方传边界而不是日期串的原因：quiz_review_log 没有日列，逐行折算会毁掉索引。
func (s *QuizV2Service) qv2DailyStatsSummary(ctx context.Context, profileID, planID string,
	now int64, refreshHour int, tz string) *dto.QuizDailyStatsSummaryDTO {

	db, err := s.readDB()
	if err != nil {
		return &dto.QuizDailyStatsSummaryDTO{PlanID: strings.TrimSpace(planID)}
	}
	return s.qv2DailyStatsSummaryWith(ctx, db, profileID, planID, now, refreshHour, tz)
}

// qv2DailyStatsSummaryWith runs the consolidated daily counters through the given handle (DB or Tx).
//
// qv2DailyStatsSummaryWith 通过给定句柄（DB 或 Tx）执行合并后的单条日计数查询。
func (s *QuizV2Service) qv2DailyStatsSummaryWith(ctx context.Context, q qv2QueryExecer, profileID, planID string,
	now int64, refreshHour int, tz string) *dto.QuizDailyStatsSummaryDTO {

	out := &dto.QuizDailyStatsSummaryDTO{PlanID: strings.TrimSpace(planID)}
	dayYmd, dayStart, nextRefresh := qv2StudyDayBoundsInTZ(now, refreshHour, tz)
	out.DayYmd = dayYmd
	if out.PlanID != "" {
		if err := q.QueryRowContext(ctx,
			`SELECT COUNT(DISTINCT qid), COUNT(*),
			        COUNT(DISTINCT CASE WHEN plan_id = ? THEN qid END),
			        COALESCE(SUM(CASE WHEN plan_id = ? THEN 1 ELSE 0 END), 0)
			   FROM quiz_review_log
			  WHERE profile_id = ? AND retracted = 0 AND at >= ? AND at < ?`,
			out.PlanID, out.PlanID, profileID, dayStart, nextRefresh).
			Scan(&out.ProfileTodayUniqueDone, &out.ProfileTodayDone,
				&out.PlanTodayUniqueDone, &out.PlanTodayDone); err != nil {
			s.logger.Warn("quiz v2: daily count failed",
				zap.String("profile", profileID), zap.String("plan", out.PlanID), zap.Error(err))
		}
		return out
	}
	if err := q.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT qid), COUNT(*) FROM quiz_review_log
		   WHERE profile_id = ? AND retracted = 0 AND at >= ? AND at < ?`,
		profileID, dayStart, nextRefresh).Scan(&out.ProfileTodayUniqueDone, &out.ProfileTodayDone); err != nil {
		s.logger.Warn("quiz v2: profile daily count failed",
			zap.String("profile", profileID), zap.Error(err))
	}
	return out
}

// qv2ReplayAttempt answers a retried submission from the review-log row the first attempt wrote
// (Ops-1). It reports false when this attempt id has no row yet, which is the normal first try.
//
// The row is found regardless of `retracted`: a retracted attempt still owns its id, so a retry of
// it must not be allowed to write a second row — the reader asked to take it back, not to record it
// twice. The verdict, model answer and response flags come from the stored meta; the card, the
// state and the daily summary are read live.
//
// qv2ReplayAttempt 用第一次尝试写下的复习日志行回答一次重试（Ops-1）。当这个 attempt id 还没有行时
// 返回假，也就是正常的第一次提交。
//
// 无论 `retracted` 如何都能找到这一行：被撤回的作答仍然拥有它的 id，因此它的重试绝不能再写第二行——
// 读者的意思是收回它，不是再记一次。判定、参考答案与响应标记来自存下的 meta；卡片、状态与日汇总实时读取。
func (s *QuizV2Service) qv2ReplayAttempt(ctx context.Context, profileID, qid, attemptID,
	correctAnswer string) (*dto.QuizAnswerResp, bool, error) {

	db, err := s.readDB()
	if err != nil {
		return nil, false, err
	}
	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	return s.qv2ReplayAttemptWith(ctx, db, profileID, qid, attemptID, correctAnswer, prefs)
}

func (s *QuizV2Service) qv2ReplayAttemptWith(ctx context.Context, q qv2QueryExecer, profileID, qid, attemptID,
	correctAnswer string, prefs qv2SchedulePrefs) (*dto.QuizAnswerResp, bool, error) {

	var metaJSON string
	err := q.QueryRowContext(ctx,
		`SELECT COALESCE(resp_meta_json, '{}') FROM quiz_review_log
		   WHERE profile_id = ? AND qid = ? AND attempt_id = ?
		     AND source NOT IN ('adjust','misclick','retract','undo_learned')
		   ORDER BY rowid DESC LIMIT 1`, profileID, qid, attemptID).Scan(&metaJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var meta qv2AttemptMeta
	if strings.TrimSpace(metaJSON) != "" {
		_ = json.Unmarshal([]byte(metaJSON), &meta)
	}
	now := time.Now().Unix()
	_, _, nextRefresh := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)

	st := dto.QuizUserStateDTO{QID: qid}
	if cur, err := qv2LoadStateWith(ctx, q, profileID, qid); err != nil {
		return nil, false, err
	} else if cur != nil {
		st = *cur
	}
	card, day, err := qv2LoadCardAndDayWith(ctx, q, profileID, qid)
	if err != nil {
		return nil, false, err
	}
	resp := &dto.QuizAnswerResp{
		QID:                 qid,
		Correct:             meta.Correct,
		CorrectAnswer:       qv2FirstNonEmpty(meta.CorrectAnswer, correctAnswer),
		UserState:           st,
		FlashbackRejected:   meta.FlashbackRejected,
		FlashbackCapReached: meta.FlashbackCapReached,
		NeedsRating:         meta.NeedsRating,
		QuickSlashed:        meta.QuickSlashed,
		AttemptID:           attemptID,
		Replay:              true,
	}
	if qv2CardExists(card) {
		srs := qv2CardDTODay(qid, card, day, now, nextRefresh)
		if meta.NextLabel != "" {
			srs.NextLabel = meta.NextLabel
		}
		resp.SRS = srs
	}
	resp.DailyStats = s.qv2DailyStatsSummaryWith(ctx, q, profileID, qv2FirstNonEmpty(meta.PlanID, ""),
		now, prefs.RefreshHour, prefs.Timezone)
	return resp, true, nil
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
	q, err := s.qv2QuestionForProfile(ctx, profileID, qid)
	if err != nil {
		return nil, err
	}

	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	// Ops-1: an attempt id that already produced a row is replayed, never re-graded. This check
	// runs before qv2GuardAnswer on purpose — a client that retries a lost response would
	// otherwise feed the anti-cheat window once per retry and eventually pause its own session
	// for answers it never made.
	//
	// Ops-1：已经产出日志行的 attempt id 会被重放，而不是重新判分。这个检查刻意在 qv2GuardAnswer
	// 之前——否则一个因响应丢失而重试的客户端每重试一次就会喂一次防作弊窗口，最终因为自己从未做过
	// 的作答而暂停整个会话。
	if attemptID := strings.TrimSpace(req.AttemptID); attemptID != "" {
		readDB, err := s.readDB()
		if err != nil {
			return nil, err
		}
		if replay, hit, err := s.qv2ReplayAttemptWith(ctx, readDB, profileID, qid, attemptID, q.Answer, prefs); err != nil {
			return nil, err
		} else if hit {
			return replay, nil
		}
	}

	// M11: the elimination process data is cleaned before anything is written, so the review log
	// and the AI diagnosis both read facts the server has already validated.
	//
	// M11：排除过程数据在任何写入之前先被清洗，因此复习日志与 AI 诊断读到的都是服务端已校验过的事实。
	excludedTrace, finalExcluded := qv2CleanExcludedTrace(qv2ParseOptions(q.OptionsJSON),
		req.ExcludedTrace, req.FinalExcluded, req.Choice, req.ElapsedMs)
	attemptID := strings.TrimSpace(req.AttemptID)
	if attemptID == "" {
		attemptID = uuid.NewString()
	}

	cls := qv2EvalClassify(q, req.Choice, req.Mode, req.Action, req.Rating)
	if cls.NeedsRating {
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

	now := time.Now().Unix()
	dayYmd, _, nextRefresh := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)

	writeDB, err := s.writeDB()
	if err != nil {
		return nil, err
	}
	tx, err := writeDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	prev, err := qv2LoadStateWith(ctx, tx, profileID, qid)
	if err != nil {
		return nil, err
	}
	st := dto.QuizUserStateDTO{QID: qid}
	if prev != nil {
		st = *prev
	}
	card, day, err := qv2LoadCardAndDayWith(ctx, tx, profileID, qid)
	if err != nil {
		return nil, err
	}
	cardExisted := qv2CardExists(card)
	qv2RolloverCardDay(&card, &day, dayYmd)

	if req.IsFlashback {
		if req.FlashbackSeq > 0 && req.FlashbackSeq != day.FlashbackSeq+1 {
			return &dto.QuizAnswerResp{
				QID:               qid,
				CorrectAnswer:     q.Answer,
				UserState:         st,
				SRS:               qv2CardDTODay(qid, card, day, now, nextRefresh),
				FlashbackRejected: true,
				AttemptID:         attemptID,
			}, nil
		}
		if card.DayReps >= qv2MaxSameDayFlashbacks {
			return &dto.QuizAnswerResp{
				QID:                 qid,
				CorrectAnswer:       q.Answer,
				UserState:           st,
				SRS:                 qv2CardDTODay(qid, card, day, now, nextRefresh),
				FlashbackRejected:   true,
				FlashbackCapReached: true,
				AttemptID:           attemptID,
			}, nil
		}
	}

	rawElapsedMs := req.ElapsedMs
	quickSlashCandidate := qv2EvalQuickSlashCandidate(q, cls.Mode, cls.Action, req.IsFlashback,
		prefs, st.AttemptCount, cardExisted, cls.Correct, rawElapsedMs)
	guardFlags, guardPaused := s.qv2GuardAnswerOpts(profileID, req.ScopeKey, now, cls.Grade, rawElapsedMs, quickSlashCandidate)
	quickSlash := quickSlashCandidate && !guardPaused

	cleanStreakBefore, lastCleanAtBefore := st.CleanStreak, st.LastCleanAt
	stateBefore := st
	firstAttempt := st.AttemptCount == 0
	planID := strings.TrimSpace(req.PlanID)
	var planRow *qv2PlanRow
	if planID != "" {
		planRow, err = qv2LoadPlanRowWith(ctx, tx, profileID, planID)
		if err != nil {
			return nil, err
		}
	}
	batchSeq := 0
	if planRow != nil && planRow.QuotaMode == qv2QuotaModeUnlimited {
		batchSeq = max(1, planRow.UnlimitedBatchSeq)
	}
	skipTomorrow := !req.IsFlashback && !quickSlash && cls.Correct && cls.Grade == GradeGood && firstAttempt &&
		qv2PlanSkipTomorrowWithRow(ctx, tx, profileID, req.PlanID, planRow)

	evalOut := qv2EvalAnswerCore(qv2EvalAnswerInput{
		ProfileID:    profileID,
		QID:          qid,
		Question:     q,
		Choice:       req.Choice,
		Mode:         req.Mode,
		Action:       req.Action,
		Rating:       req.Rating,
		IsFlashback:  req.IsFlashback,
		FlashbackSeq: req.FlashbackSeq,
		ElapsedMs:    rawElapsedMs,
		Card:         card,
		Day:          day,
		State:        st,
		Prefs:        prefs,
		Now:          now,
		DayYmd:       dayYmd,
		NextRefresh:  nextRefresh,
		AlgoVersion:  s.cfg.EffectiveQuizAlgoVersion(),
		SkipTomorrow: skipTomorrow,
		GuardFlags:   guardFlags,
		GuardPaused:  guardPaused,
	})
	correct := evalOut.Correct
	grade := evalOut.Grade
	flags := evalOut.Flags
	storedElapsedMs := evalOut.StoredElapsedMs
	quickSlash = evalOut.QuickSlashed
	graduatedByStreak := evalOut.GraduatedByStreak
	nextCard, nextDay, trace := evalOut.NextCard, evalOut.NextDay, evalOut.Trace
	st = evalOut.NextState

	// Flashback isolation: a same-sitting flashback reinforces short-term recall without
	// inflating attempt_count, streak_correct, daily plan quotas or daily profile stats.
	//
	// 回闪隔离：当轮回闪强化短期记忆，但不抬高 attempt_count、streak_correct、每日计划配额
	// 与每日档案统计。
	if req.IsFlashback {
		inserted, err := qv2LogReviewWith(ctx, tx, profileID, qid, evalOut.Source, card, nextCard, trace, grade,
			cleanStreakBefore, lastCleanAtBefore, storedElapsedMs, flags, now, qv2ReviewLogProcess{
				AttemptID:     attemptID,
				UserChoice:    req.Choice,
				ExcludedTrace: excludedTrace,
				FinalExcluded: finalExcluded,
				Before:        stateBefore,
				BeforeDay:     day,
				DayYmd:        dayYmd,
				PlanID:        planID,
				BatchSeq:      batchSeq,
				RespMeta: qv2AttemptMetaJSON(qv2AttemptMeta{
					Correct: correct, CorrectAnswer: q.Answer, Grade: grade,
					FlashbackCapReached: evalOut.FlashbackCapReached,
					NextLabel:           qv2CardDTODay(qid, nextCard, nextDay, now, nextRefresh).NextLabel,
					DayYmd:              dayYmd, PlanID: planID,
				}),
			})
		if err != nil {
			return nil, err
		}
		if !inserted {
			if replay, hit, rerr := s.qv2ReplayAttemptWith(ctx, tx, profileID, qid, attemptID, q.Answer, prefs); rerr != nil {
				return nil, rerr
			} else if hit {
				return replay, nil
			}
		}
		if err := qv2SaveCardAndDayWith(ctx, tx, profileID, qid, nextCard, nextDay); err != nil {
			return nil, err
		}
		if err := qv2SaveStateWith(ctx, tx, profileID, st); err != nil {
			return nil, err
		}
		if !correct {
			if err := qv2SaveCheckpointWith(ctx, tx, profileID, req.ScopeKey, qid, req.Index); err != nil {
				s.logger.Warn("quiz v2: checkpoint update failed", zap.String("profile", profileID), zap.Error(err))
			}
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		s.bumpProfileVersion(profileID)
		return &dto.QuizAnswerResp{
			QID:           qid,
			Correct:       correct,
			CorrectAnswer: q.Answer,
			UserState:     st,
			SRS:           qv2CardDTO(qid, nextCard, now, nextRefresh),
		}, nil
	}

	inserted, err := qv2LogReviewWith(ctx, tx, profileID, qid, evalOut.Source, card, nextCard, trace, grade,
		cleanStreakBefore, lastCleanAtBefore, storedElapsedMs, flags, now, qv2ReviewLogProcess{
			AttemptID:     attemptID,
			UserChoice:    req.Choice,
			ExcludedTrace: excludedTrace,
			FinalExcluded: finalExcluded,
			Before:        stateBefore,
			BeforeDay:     day,
			DayYmd:        dayYmd,
			PlanID:        planID,
			BatchSeq:      batchSeq,
			RespMeta: qv2AttemptMetaJSON(qv2AttemptMeta{
				Correct: correct, CorrectAnswer: q.Answer, Grade: grade,
				FlashbackCapReached: evalOut.FlashbackCapReached,
				QuickSlashed:        quickSlash,
				NextLabel:           qv2CardDTODay(qid, nextCard, nextDay, now, nextRefresh).NextLabel,
				DayYmd:              dayYmd, PlanID: planID,
			}),
		})
	if err != nil {
		return nil, err
	}
	if !inserted {
		if replay, hit, rerr := s.qv2ReplayAttemptWith(ctx, tx, profileID, qid, attemptID, q.Answer, prefs); rerr != nil {
			return nil, rerr
		} else if hit {
			return replay, nil
		}
	}
	if err := qv2SaveStateWith(ctx, tx, profileID, st); err != nil {
		return nil, err
	}
	if err := qv2SaveCardAndDayWith(ctx, tx, profileID, qid, nextCard, nextDay); err != nil {
		return nil, err
	}

	validMs := int64(0)
	if storedElapsedMs > 0 && flags&(qv2FlagFastAnswer|qv2FlagVeryFast|qv2FlagAnomaly|qv2FlagClockMismatch) == 0 {
		validMs = min(storedElapsedMs, qv2ValidElapsedCapMs)
	}
	if err := qv2BumpProfileDailyStatsWith(ctx, tx, profileID, dayYmd, 1, qv2BoolToInt(correct), validMs); err != nil {
		s.logger.Warn("quiz v2: profile daily stats update failed",
			zap.String("profile", profileID), zap.Error(err))
	}

	if planID != "" {
		newInc, reviewInc := 0, 0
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
		if err := qv2BumpDailyLogWith(ctx, tx, profileID, planID, dayYmd, newInc, reviewInc, correctInc, wrongInc); err != nil {
			s.logger.Warn("quiz v2: daily log update failed",
				zap.String("profile", profileID), zap.String("plan", planID), zap.Error(err))
		}
	}
	if err := qv2SaveCheckpointWith(ctx, tx, profileID, req.ScopeKey, qid, req.Index); err != nil {
		s.logger.Warn("quiz v2: checkpoint update failed", zap.String("profile", profileID), zap.Error(err))
	}
	dailyStats := s.qv2DailyStatsSummaryWith(ctx, tx, profileID, planID, now, prefs.RefreshHour, prefs.Timezone)
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.bumpProfileVersion(profileID)

	srsDTO := qv2CardDTODay(qid, nextCard, nextDay, now, nextRefresh)
	if graduatedByStreak {
		srsDTO.NextLabel = fmt.Sprintf("连续答对 %d 次已掌握，不再推送", st.CleanStreak)
	}
	return &dto.QuizAnswerResp{
		QID:           qid,
		Correct:       correct,
		CorrectAnswer: q.Answer,
		UserState:     st,
		SRS:           srsDTO,
		AttemptID:     attemptID,
		QuickSlashed:  quickSlash,
		DailyStats:    dailyStats,
	}, nil
}

// ── 点错 / 看错撤回 ───────────────────────────────────────────────────────────────────────

// qv2CardExists reports whether a question has ever been scheduled. A card that was never written
// reads back as a zero value, which is why "does it exist" cannot be answered by a nil check.
//
// qv2CardExists 报告一道题是否曾经被调度过。从未写入的卡片读回来是全零值，因此「是否存在」无法
// 用 nil 判断回答。
func qv2CardExists(c FSRSCard) bool {
	return c.State != FSRSStateNew || c.Reps > 0 || c.LastReviewAt > 0 || c.Stability > 0
}

// UndoWrongAttempt retracts one wrong answer as a mis-tap ("点错 / 看错").
//
// A retraction is not a re-grade: the answer did not happen. So the card goes back to its
// before-snapshot (or disappears entirely, when that answer is what created it), every state
// counter it moved is decremented, the streak base is restored, the review-log row and its AI
// diagnosis are deleted, and the day's and the plan's aggregates give back what the answer took.
// The misclick counter is the only thing that grows.
//
// UndoWrongAttempt 把一次错答作为「点错 / 看错」撤回。
//
// 撤回不是重判：那次作答没有发生过。因此卡片回到它的前置快照（若那次作答正是创建它的那一次，
// 则整个消失），它推动过的每个状态计数都减回去，连击基准被恢复，复习日志行与它的 AI 诊断被删除，
// 当日与计划的聚合退回那次作答取走的东西。只有误点计数会增长。
func (s *QuizV2Service) UndoWrongAttempt(ctx context.Context, profileID string, req dto.QuizMisclickReq) (*dto.QuizMisclickResp, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	qid := strings.TrimSpace(req.QID)
	if qid == "" {
		return nil, errors.New("quiz v2: qid required")
	}
	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	now := time.Now().Unix()
	dayYmd, _, nextRefresh := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)

	st, err := s.qv2LoadState(ctx, profileID, qid)
	if err != nil {
		return nil, err
	}
	if st == nil {
		st = &dto.QuizUserStateDTO{QID: qid, Status: QuizStatusUndone}
	}
	card, err := s.qv2LoadCard(ctx, profileID, qid)
	if err != nil {
		return nil, err
	}
	resp := &dto.QuizMisclickResp{QID: qid, UserState: *st}
	if qv2CardExists(card) {
		resp.SRS = qv2CardDTO(qid, card, now, nextRefresh)
	}

	// The newest original row decides. Looking for the newest *wrong* row instead would retract an
	// older answer while a newer correct one sits on top of it, which is not what the reader asked.
	//
	// 由最新的原始行决定。若改为找最新的*错*行，就会在一条更新的答对行压在上面时去撤回更早的作答，
	// 而那并不是读者要求的。
	last, err := s.qv2LastOriginalLog(ctx, profileID, qid, now-3600, 0, req.AttemptID)
	if err != nil {
		return nil, err
	}
	if last == nil {
		if last, err = s.qv2LastOriginalLog(ctx, profileID, qid, 0, 0, req.AttemptID); err != nil {
			return nil, err
		}
	}
	if last == nil || last.Grade > GradePartial {
		// Nothing to retract: the newest attempt is a correct answer, or there is none at all.
		// 没有可撤回的东西：最新一次作答是答对的，或根本没有作答。
		return resp, nil
	}

	hadPriorWrong, err := s.qv2HasPriorWrongLog(ctx, profileID, qid, last.At)
	if err != nil {
		return nil, err
	}
	if last.RepsBefore == 0 && last.StabilityBefore <= 0 && last.StateBefore == 0 && !hadPriorWrong {
		// The undone answer is what created the card, so putting the card back means there is no
		// card. A zero-stability card would be handed out by the review queue as if it had been
		// learned.
		//
		// 被撤销的作答正是创建卡片的那一次，因此把卡片放回去就是没有卡片。零 stability 的卡片会被
		// 复习队列当成已学过的题发出来。
		if err := s.qv2DeleteCard(ctx, profileID, qid); err != nil {
			return nil, err
		}
		resp.SRS = nil
	} else {
		restored := qv2CardFromLogBefore(card, last)
		restored.GraduatedReason = ""
		restored.Explain = nil
		restored.DayYmd = dayYmd
		if last.IsFlashback {
			// The retracted flashback gives its slot of the day's three back.
			// 被撤回的回闪交还它在当天三次额度里的那一位。
			restored.DayReps = max(0, card.DayReps-1)
		} else if last.Grade == GradeAgain {
			// A lapse incremented the lifetime lapse count, so the retraction decrements it.
			// 遗忘会抬高终身遗忘次数，因此撤回把它减回去。
			restored.Lapses = max(0, card.Lapses-1)
		}
		if err := s.qv2SaveCard(ctx, profileID, qid, restored); err != nil {
			return nil, err
		}
		// #7/#12: the per-day half is restored from the *Before snapshot as well, so a retracted
		// flashback gives back its streak and sequence slot along with its day-reps slot.
		//
		// #7/#12：按日那一半同样由 *Before 快照还原，使被撤回的回闪连同它的当日回闪位一起交还连对与序号位。
		if err := s.qv2SaveCardDay(ctx, profileID, qid, qv2CardDay{
			DayStreak:       last.DayStreakBefore,
			DayDDrop:        last.DayDDropBefore,
			FlashbackSeq:    last.FlashbackSeqBefore,
			WrongClearedYmd: last.WrongClearedYmdBefore,
		}); err != nil {
			return nil, err
		}
		resp.SRS = qv2CardDTO(qid, restored, now, nextRefresh)
	}

	st.MisclickCount++
	if last.IsFlashback {
		st.FlashbackCount = max(0, st.FlashbackCount-1)
	} else {
		st.AttemptCount = max(0, st.AttemptCount-1)
		switch {
		case last.Grade == GradeGuess:
			st.GuessedCount = max(0, st.GuessedCount-1)
		case last.Grade == GradePartial:
			st.PartialCount = max(0, st.PartialCount-1)
		default:
			st.WrongCount = max(0, st.WrongCount-1)
		}
	}
	st.CleanStreak = last.CleanStreakBefore
	st.LastCleanAt = last.LastCleanAtBefore
	st.UpdatedAt = now

	// The row and its diagnosis go before the state is re-derived: they are the evidence the
	// re-derivation reads, and a diagnosis of a retracted answer would poison the next one.
	//
	// 日志行与它的诊断在状态重推之前删除：它们正是重推所读的证据，而一份针对已撤回作答的诊断会
	// 污染下一份。
	if err := s.qv2DeleteReviewLog(ctx, profileID, last.ID); err != nil {
		return nil, err
	}
	if err := s.qv2DeleteAIDiagnosis(ctx, profileID, qid, last.AttemptID); err != nil {
		s.logger.Warn("quiz v2: misclick diagnosis delete failed",
			zap.String("profile", profileID), zap.String("qid", qid), zap.Error(err))
	}
	if err := s.qv2RederiveStateFromHistory(ctx, profileID, qid, st); err != nil {
		return nil, err
	}
	if err := s.qv2SaveState(ctx, profileID, *st); err != nil {
		return nil, err
	}
	if !last.IsFlashback {
		s.qv2RevertRetractedAnswerStats(ctx, profileID, strings.TrimSpace(req.PlanID), prefs, last,
			st.AttemptCount == 0)
	}

	resp.Reverted = true
	resp.UserState = *st
	s.bumpProfileVersion(profileID)
	return resp, nil
}

// qv2HasPriorWrongLog reports whether a card already had an answer at or below "partial" before the
// given instant.
//
// It is what tells "this answer created the card" from "this answer moved an existing card": both
// can have a zero before-snapshot when the earlier history was itself retracted.
//
// qv2HasPriorWrongLog 报告一张卡片在该时刻之前是否已有「部分会」及以下的作答。
//
// 它正是区分「这次作答创建了卡片」与「这次作答推动了已有的卡片」的东西：当更早的历史本身也被
// 撤回时，两者的前置快照都可能是零。
func (s *QuizV2Service) qv2HasPriorWrongLog(ctx context.Context, profileID, qid string, before int64) (bool, error) {
	db, err := s.readDB()
	if err != nil {
		return false, err
	}
	var n int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM quiz_review_log
		  WHERE profile_id = ? AND qid = ? AND at < ? AND grade <= ? AND source <> 'adjust'`,
		profileID, qid, before, GradePartial).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// qv2RederiveStateFromHistory rewrites the status fields of one state row from the review-log rows
// that are still there.
//
// A retraction deletes a row, so the answer to "what does this question look like now" has to be
// read back instead of decremented: the newest surviving row gives the status, the choice and the
// correctness, and the oldest surviving failure gives the trajectory head. With no rows left the
// question is untouched again, which is a state the schema can express exactly.
//
// qv2RederiveStateFromHistory 用仍然存在的复习日志行重写一条状态行的状态字段。
//
// 撤回会删除一行，因此「这道题现在是什么样」必须重新读出来而不是递减出来：最新的幸存行给出状态、
// 选择与对错，最早的幸存失误给出轨迹头部。一行都不剩时，这道题又回到未做——这是表结构能够精确
// 表达的状态。
func (s *QuizV2Service) qv2RederiveStateFromHistory(ctx context.Context, profileID, qid string,
	st *dto.QuizUserStateDTO) error {

	last, err := s.qv2LastOriginalLog(ctx, profileID, qid, 0, 0, "")
	if err != nil {
		return err
	}
	if last == nil {
		st.Status = QuizStatusUndone
		st.IsWrongBook = false
		st.LastChoice = ""
		st.LastCorrect = false
		st.FirstWrongAt = 0
		st.FirstWrongGrade = 0
		return nil
	}
	st.Status, st.IsWrongBook = qv2StatusForGrade(last.Grade)
	st.LastChoice = last.UserChoice
	st.LastCorrect = last.Grade >= GradeGood

	db, err := s.readDB()
	if err != nil {
		return err
	}
	var firstAt int64
	var firstGrade int
	err = db.QueryRowContext(ctx,
		`SELECT at, grade FROM quiz_review_log
		  WHERE profile_id = ? AND qid = ? AND grade <= ? AND source <> 'adjust'
		  ORDER BY at ASC, rowid ASC LIMIT 1`,
		profileID, qid, GradePartial).Scan(&firstAt, &firstGrade)
	if errors.Is(err, sql.ErrNoRows) {
		st.FirstWrongAt = 0
		st.FirstWrongGrade = 0
		return nil
	}
	if err != nil {
		return err
	}
	st.FirstWrongAt = firstAt
	st.FirstWrongGrade = firstGrade
	return nil
}

// qv2ScheduleFor dispatches one review to the scheduler the site is configured to run and
// returns the next card plus its trace. Version 1 is the emergency rollback: it keeps the
// pre-FSRS-5 flashback rules and the study-day scheduler, including the Low-First interval
// discount that FSRS-5 replaced with a plain ordering rule.
//
// qv2ScheduleFor 把一次复习分派给站点配置运行的调度器，并返回下一张卡片及其轨迹。版本 1 是
// 紧急回滚：它保留 FSRS-5 之前的回闪规则与学习日调度器，包括 FSRS-5 已改为纯排序规则的
// Low-First 间隔打折。
// qv2ScheduleForDay is qv2ScheduleFor plus the per-study-day half (#7/#12): it returns the card,
// the day counters and the trace together, so a caller that persists one persists the other.
//
// The v1 rollback branch deliberately keeps the old scheduler unchanged and passes the day half
// through untouched: a site that pinned quiz-algo-version: 1 asked for the pre-FSRS-5 behaviour,
// and the day streak is a FSRS-5-era concept.
//
// qv2ScheduleForDay 是 qv2ScheduleFor 加上按学习日那一半（#7/#12）：它一起返回卡片、按日计数与轨迹，
// 因此持久化其一的调用方也会持久化另一个。
//
// v1 回滚分支刻意保持旧调度器不变、并按日那一半原样透传：把 quiz-algo-version 钉在 1 的站点要的就是
// FSRS-5 之前的行为，而当日连对是 FSRS-5 时代的概念。
func (s *QuizV2Service) qv2ScheduleForDay(profileID, qid string, card FSRSCard, day qv2CardDay,
	q *qv2QuestionRow, grade, rating int, now, nextRefresh int64, prefs qv2SchedulePrefs,
	st dto.QuizUserStateDTO, isFlashback bool) qv2ScheduleResult {

	if s.cfg.EffectiveQuizAlgoVersion() == 1 {
		next, trace := s.qv2ScheduleFor(profileID, qid, card, q, grade, rating, now, nextRefresh, prefs, st, isFlashback)
		return qv2ScheduleResult{Card: next, Day: day, Trace: trace}
	}
	return FSRSScheduleV2Day(profileID, qid, card, day, grade, now, nextRefresh,
		prefs.RTarget, q.Difficulty, isFlashback, prefs.FuzzEnabled)
}

// qv2AttemptMetaJSON encodes the response half of one attempt for its log row (Ops-1). An encoding
// failure is not fatal: the row simply carries "{}" and a replay falls back to re-reading the live
// card, which is the same answer for every field except the verdict.
//
// qv2AttemptMetaJSON 把一次作答的响应那一半编码进它的日志行（Ops-1）。编码失败不致命：这一行只带
// "{}"，重放退回为读取当前卡片，除了判定之外每个字段都是同一个答案。
func qv2AttemptMetaJSON(meta qv2AttemptMeta) string {
	encoded, err := json.Marshal(meta)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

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
	db, err := s.writeDB()
	if err != nil {
		return err
	}
	return qv2BumpDailyLogWith(ctx, db, profileID, planID, dayYmd, newInc, reviewInc, correctInc, wrongInc)
}

func qv2BumpDailyLogWith(ctx context.Context, q qv2QueryExecer, profileID, planID, dayYmd string,
	newInc, reviewInc, correctInc, wrongInc int) error {
	_, err := q.ExecContext(ctx,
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

// qv2RevertDailyLog subtracts one retracted answer from a plan's log.
//
// It is a separate statement rather than qv2BumpDailyLog with negative increments because the
// clamp belongs in SQL: a retraction that arrives twice, or after the day was reset, must leave
// the counters at zero instead of going negative.
//
// qv2RevertDailyLog 从计划日志里减掉一次被撤回的作答。
//
// 它是独立语句而不是带负数增量的 qv2BumpDailyLog，因为夹取属于 SQL：一次到达两次的撤回，或
// 发生在当日计数已被重置之后的撤回，必须把计数留在零而不是减成负数。
func (s *QuizV2Service) qv2RevertDailyLog(ctx context.Context, profileID, planID, dayYmd string,
	newDec, reviewDec, correctDec, wrongDec int) error {
	db, err := s.writeDB()
	if err != nil {
		return err
	}
	return qv2RevertDailyLogWith(ctx, db, profileID, planID, dayYmd, newDec, reviewDec, correctDec, wrongDec)
}

func qv2RevertDailyLogWith(ctx context.Context, q qv2QueryExecer, profileID, planID, dayYmd string,
	newDec, reviewDec, correctDec, wrongDec int) error {
	_, err := q.ExecContext(ctx,
		`UPDATE quiz_plan_daily_logs
		    SET new_done = MAX(0, new_done - ?), review_done = MAX(0, review_done - ?),
		        correct_done = MAX(0, correct_done - ?), wrong_done = MAX(0, wrong_done - ?)
		  WHERE profile_id = ? AND plan_id = ? AND day_ymd = ?`,
		newDec, reviewDec, correctDec, wrongDec, profileID, planID, dayYmd)
	return err
}

// qv2BumpProfileDailyStats records non-flashback attempt and correctness increments per study day,
// plus the day's valid study time.
//
// validMs is accumulated rather than overwritten, and it is the only source of M10's daily time
// budget: the forecast must never scan quiz_review_log for it.
//
// qv2BumpProfileDailyStats 按学习日累加非回闪提交的作答次数、正确次数与当日有效学习时长。
//
// validMs 是累加而不是覆盖，并且它是 M10 日时间预算的唯一来源：预测绝不为它去扫 quiz_review_log。
func (s *QuizV2Service) qv2BumpProfileDailyStats(ctx context.Context, profileID, dayYmd string, attemptsInc, correctInc int, validMs int64) error {
	db, err := s.writeDB()
	if err != nil {
		return err
	}
	return qv2BumpProfileDailyStatsWith(ctx, db, profileID, dayYmd, attemptsInc, correctInc, validMs)
}

func qv2BumpProfileDailyStatsWith(ctx context.Context, q qv2QueryExecer, profileID, dayYmd string, attemptsInc, correctInc int, validMs int64) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO quiz_profile_daily_stats (profile_id, day_ymd, attempts, correct_count, valid_elapsed_ms)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(profile_id, day_ymd) DO UPDATE SET
		   attempts = attempts + excluded.attempts,
		   correct_count = correct_count + excluded.correct_count,
		   valid_elapsed_ms = valid_elapsed_ms + excluded.valid_elapsed_ms`,
		profileID, dayYmd, attemptsInc, correctInc, max(int64(0), validMs))
	return err
}

// qv2RevertProfileDailyStats subtracts one retracted answer from a study day.
//
// Same reasoning as qv2RevertDailyLog: the clamp lives in SQL so a double retraction cannot push a
// day's counters below zero. The valid study time goes with the answer, because a retracted answer
// was never study time either.
//
// qv2RevertProfileDailyStats 从一个学习日里减掉一次被撤回的作答。
//
// 与 qv2RevertDailyLog 同理：夹取放在 SQL 里，使重复撤回不会把当日计数推到零以下。有效学习时长
// 也随这次作答一起退回，因为被撤回的作答同样不是学习时间。
func (s *QuizV2Service) qv2RevertProfileDailyStats(ctx context.Context, profileID, dayYmd string,
	attemptsDec, correctDec int, validMs int64) error {
	db, err := s.writeDB()
	if err != nil {
		return err
	}
	return qv2RevertProfileDailyStatsWith(ctx, db, profileID, dayYmd, attemptsDec, correctDec, validMs)
}

func qv2RevertProfileDailyStatsWith(ctx context.Context, q qv2QueryExecer, profileID, dayYmd string,
	attemptsDec, correctDec int, validMs int64) error {
	_, err := q.ExecContext(ctx,
		`UPDATE quiz_profile_daily_stats
		    SET attempts = MAX(0, attempts - ?), correct_count = MAX(0, correct_count - ?),
		        valid_elapsed_ms = MAX(0, valid_elapsed_ms - ?)
		  WHERE profile_id = ? AND day_ymd = ?`,
		attemptsDec, correctDec, max(int64(0), validMs), profileID, dayYmd)
	return err
}

// qv2RevertRetractedAnswerStats rolls one retracted answer out of the day's aggregates and out of
// the plan's log.
//
// validMs is recomputed from the row instead of being stored, because the day's aggregate is the
// only place that number ever lived: the review-log row carries the elapsed time and the flags
// that decided whether it counted at all.
//
// firstAttempt decides which of the plan's two counters gives the increment back — a plan counts a
// first answer as new and every later one as a review, and the retraction has to give back the one
// it took.
//
// Callers must not pass a flashback row: a flashback never touched either aggregate.
//
// qv2RevertRetractedAnswerStats 把一次被撤回的作答从当日聚合与计划日志里退回去。
//
// validMs 由日志行重新算出而不是存下来，因为那个数字只存在于当日聚合里：日志行带着耗时，以及
// 决定它到底是否计入的那些标志。
//
// firstAttempt 决定退回计划的哪一个计数——计划把首次作答计为新学、之后都计为复习，撤回必须退回
// 它取走的那一个。
//
// 调用方不得传入回闪行：回闪从未碰过这两个聚合。
func (s *QuizV2Service) qv2RevertRetractedAnswerStats(ctx context.Context, profileID, planID string,
	prefs qv2SchedulePrefs, last *qv2ReviewLog, firstAttempt bool) {

	logDay, _, _ := qv2StudyDayBoundsInTZ(last.At, prefs.RefreshHour, prefs.Timezone)
	validMs := int64(0)
	if last.ElapsedMs > 0 &&
		last.Flags&(qv2FlagFastAnswer|qv2FlagVeryFast|qv2FlagAnomaly|qv2FlagClockMismatch) == 0 {
		validMs = min(last.ElapsedMs, qv2ValidElapsedCapMs)
	}
	correctDec := 0
	if last.Grade >= GradeGood {
		correctDec = 1
	}
	if err := s.qv2RevertProfileDailyStats(ctx, profileID, logDay, 1, correctDec, validMs); err != nil {
		s.logger.Warn("quiz v2: profile daily stats revert failed",
			zap.String("profile", profileID), zap.String("day", logDay), zap.Error(err))
	}

	planID = strings.TrimSpace(planID)
	if planID == "" {
		return
	}
	newDec, reviewDec := 0, 1
	if firstAttempt {
		newDec, reviewDec = 1, 0
	}
	wrongDec := 0
	if last.Grade < GradeGood {
		wrongDec = 1
	}
	if err := s.qv2RevertDailyLog(ctx, profileID, planID, logDay, newDec, reviewDec, correctDec, wrongDec); err != nil {
		s.logger.Warn("quiz v2: plan daily log revert failed",
			zap.String("profile", profileID), zap.String("plan", planID), zap.Error(err))
	}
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
	qv2FlagElapsedCapped    = 64 // the elapsed time hit the per-type ceiling / 耗时触发了题型上限
	// qv2FlagUserKnownSkip marks a 「已会」 (#12) submission: the reader skipped the question by
	// saying they already know it, so the row must never be read as a failed recall by a
	// recurrence or accuracy statistic. The marker lives here and not in note_text, because a
	// reader's own note is theirs and a system marker written into it can never be told apart
	// afterwards.
	//
	// qv2FlagUserKnownSkip 标记一次「已会」（#12）提交：读者以「已经会了」跳过这道题，因此这一行绝
	// 不能被顽固错题或正确率统计读成一次失败的回忆。标记放在这里而不写进 note_text，因为读者自己的
	// 笔记属于读者，而写进其中的系统标记以后再也无法区分。
	qv2FlagUserKnownSkip = 128 // the reader answered 「已会」 / 读者按了「已会」
	// qv2FlagQuickSlash marks a quick-slash graduation: first-try correct objective question
	// answered in 1.5..5s with no prior card.
	//
	// qv2FlagQuickSlash 标记一次快斩毕业：首次作答且在 1.5..5 秒内答对的客观题。
	qv2FlagQuickSlash = 256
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
	return s.qv2GuardAnswerOpts(profileID, scopeKey, now, grade, elapsedMs, false)
}

// qv2GuardAnswerOpts is qv2GuardAnswer with an explicit opt-out for the directMaster bucket.
// Quick-slash graduations must not feed the 15/min manual-direct-master anomaly counter.
//
// qv2GuardAnswerOpts 是带 directMaster 桶主动豁免开关的 qv2GuardAnswer；快斩毕业不得计入人工
// 「直接掌握」15 次/分的异常频控桶。
func (s *QuizV2Service) qv2GuardAnswerOpts(profileID, scopeKey string, now int64, grade int, elapsedMs int64, skipDirectMaster bool) (int, bool) {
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
	if grade == GradeMastered && !skipDirectMaster {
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
		{qv2FlagElapsedCapped, "elapsed_capped"},
		{qv2FlagUserKnownSkip, "user_known_skip_flashback"},
		{qv2FlagQuickSlash, "quick_slash"},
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
	DueBefore         int64
	OverdueDays       int
	ElapsedDays       int
	EffectiveDays     int
	Retention         float64
	H                 float64
	StateAfter        int
	StabilityAfter    float64
	DifficultyAfter   float64
	IntervalAfter     int
	DueAfter          int64
	FuzzPct           float64
	ElapsedMs         int64
	Flags             int
	AlgoVer           int
	AlgoSemver        string

	// AttemptID, UserChoice, ExcludedTrace and FinalExcluded are the M11 process data of the
	// submission that produced this row. The trace pair is stored as JSON text, in the two shapes
	// the wire contract uses, so a reader can parse it without a second table.
	//
	// AttemptID、UserChoice、ExcludedTrace 与 FinalExcluded 是产出这一行的提交的 M11 过程数据。
	// 轨迹对以 JSON 文本存储，形态与线上契约一致，因此读取方无需第二张表就能解析。
	AttemptID     string
	UserChoice    string
	ExcludedTrace string
	FinalExcluded string

	// Ops-1/#12: what the attempt was, so a retry can be answered from this row instead of graded
	// again; the unlimited batch it belongs to (#8); and the per-day card counters plus the
	// user-state facts a retraction has to restore exactly.
	//
	// Ops-1/#12：这次提交是什么，使重试可以由这一行回答而不是再判一次；它所属的无限制批次（#8）；
	// 以及撤回必须精确还原的按日卡片计数与用户态事实。
	Retracted             bool
	BatchSeq              int
	PlanID                string
	RespMeta              string
	DayRepsBefore         int
	DayRecoveredBefore    int
	DayFailedBefore       int
	DayStreakBefore       int
	DayDDropBefore        float64
	FlashbackSeqBefore    int
	WrongClearedYmdBefore string
	DayYmdBefore          string
	IsWrongBookBefore     int
	GraduatedReasonBefore string
}

// qv2ReviewLogProcess is the M11 process data of one submission, in the shape the caller has it.
// It is a struct rather than four more parameters because the callers that have none of it (a
// re-grade) must be able to say so in one word, and because the JSON encoding belongs in exactly
// one place.
//
// qv2ReviewLogProcess 是一次提交的 M11 过程数据，形态与调用方手上的完全一致。它是结构体而不是四个
// 参数：没有这些数据的调用方（重判）能用一个词说清楚，而 JSON 编码只属于一处。
type qv2ReviewLogProcess struct {
	AttemptID     string
	UserChoice    string
	ExcludedTrace []dto.QuizExcludedStepDTO
	FinalExcluded []string

	// Before / BeforeDay / DayYmd / PlanID / BatchSeq / RespMeta are the retraction and replay
	// inputs (Ops-1/#8/#12). Before is the user state as it stood before this answer, and
	// BeforeDay is the card's per-day half in the same moment: together they are what a retraction
	// puts back, so they are captured here rather than re-derived from the surviving history.
	//
	// Before / BeforeDay / DayYmd / PlanID / BatchSeq / RespMeta 是撤回与重放的输入
	// （Ops-1/#8/#12）。Before 是这次作答之前的用户态，BeforeDay 是同一时刻卡片的按日那一半：
	// 两者合起来正是撤回要放回去的东西，因此在这里拍快照，而不是从幸存的历史里重推。
	Before    dto.QuizUserStateDTO
	BeforeDay qv2CardDay
	DayYmd    string
	PlanID    string
	BatchSeq  int
	RespMeta  string
}

// qv2AppendReviewLog writes one review-log row, reporting whether it was actually written.
//
// The insert carries ON CONFLICT DO NOTHING so the partial unique attempt index (Ops-1) turns a
// duplicate submission into a no-op instead of an error. A caller that sees false knows the attempt
// already happened and must not write the card, the state or the statistics a second time.
//
// qv2AppendReviewLog 写入一条复习日志，并报告是否真的写进去了。
//
// 这条 INSERT 带 ON CONFLICT DO NOTHING，使部分唯一 attempt 索引（Ops-1）把重复提交变成一个空操作
// 而不是错误。拿到假的调用方就知道这次提交已经发生过，因此绝不能再写一遍卡片、状态与统计。
func (s *QuizV2Service) qv2AppendReviewLog(ctx context.Context, profileID, qid string, l qv2ReviewLog) (bool, error) {
	db, err := s.writeDB()
	if err != nil {
		return false, err
	}
	return qv2AppendReviewLogWith(ctx, db, profileID, qid, l)
}

func qv2AppendReviewLogWith(ctx context.Context, q qv2QueryExecer, profileID, qid string, l qv2ReviewLog) (bool, error) {
	if strings.TrimSpace(l.ID) == "" {
		l.ID = uuid.NewString()
	}
	res, err := q.ExecContext(ctx,
		`INSERT INTO quiz_review_log
		   (id, profile_id, qid, at, source, grade, is_flashback, state_before, stability_before,
		    difficulty_before, interval_before, reps_before, last_review_before,
		    clean_streak_before, last_clean_at_before, due_before, overdue_days, elapsed_days,
		    effective_days, retention, h, state_after, stability_after, difficulty_after,
		    interval_after, due_after, fuzz_pct, elapsed_ms, flags, algo_ver, algo_semver,
		    attempt_id, user_choice, excluded_trace, final_excluded,
		    retracted, batch_seq, plan_id, resp_meta_json,
		    day_reps_before, day_recovered_before, day_failed_before, day_streak_before,
		    day_d_drop_before, flashback_seq_before, wrong_cleared_ymd_before, day_ymd_before,
		    is_wrong_book_before, graduated_reason_before)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?,
		         ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT DO NOTHING`,
		l.ID, profileID, qid, l.At, l.Source, l.Grade, qv2BoolToInt(l.IsFlashback),
		l.StateBefore, l.StabilityBefore, l.DifficultyBefore, l.IntervalBefore, l.RepsBefore,
		l.LastReviewBefore, l.CleanStreakBefore, l.LastCleanAtBefore, l.DueBefore, l.OverdueDays,
		l.ElapsedDays, l.EffectiveDays, l.Retention, l.H, l.StateAfter, l.StabilityAfter,
		l.DifficultyAfter, l.IntervalAfter, l.DueAfter, l.FuzzPct, l.ElapsedMs, l.Flags,
		l.AlgoVer, l.AlgoSemver, l.AttemptID, l.UserChoice,
		qv2FirstNonEmpty(l.ExcludedTrace, "[]"), qv2FirstNonEmpty(l.FinalExcluded, "[]"),
		qv2BoolToInt(l.Retracted), l.BatchSeq, l.PlanID, qv2FirstNonEmpty(l.RespMeta, "{}"),
		l.DayRepsBefore, l.DayRecoveredBefore, l.DayFailedBefore, l.DayStreakBefore,
		l.DayDDropBefore, l.FlashbackSeqBefore, l.WrongClearedYmdBefore, l.DayYmdBefore,
		l.IsWrongBookBefore, l.GraduatedReasonBefore)
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

// qv2ReviewLogCols is the shared select list for a review-log row. Column order matches
// qv2ScanReviewLog exactly; the two must be edited together.
//
// qv2ReviewLogCols 是复习日志行的共用选择列表。列顺序与 qv2ScanReviewLog 严格一致，两者必须一起修改。
const qv2ReviewLogCols = `id, at, source, grade, is_flashback, state_before, stability_before,
	        difficulty_before, interval_before, reps_before, last_review_before,
	        clean_streak_before, last_clean_at_before, due_before, overdue_days, elapsed_days,
	        effective_days, retention, h, state_after, stability_after, difficulty_after,
	        interval_after, due_after, fuzz_pct, elapsed_ms, flags, algo_ver, algo_semver,
	        COALESCE(attempt_id, ''), COALESCE(user_choice, ''),
	        COALESCE(excluded_trace, '[]'), COALESCE(final_excluded, '[]'),
	        COALESCE(retracted, 0), COALESCE(batch_seq, 0), COALESCE(plan_id, ''),
	        COALESCE(resp_meta_json, '{}'), COALESCE(day_reps_before, 0),
	        COALESCE(day_recovered_before, 0), COALESCE(day_failed_before, 0),
	        COALESCE(day_streak_before, 0), COALESCE(day_d_drop_before, 0),
	        COALESCE(flashback_seq_before, 0), COALESCE(wrong_cleared_ymd_before, ''),
	        COALESCE(day_ymd_before, ''), COALESCE(is_wrong_book_before, 0),
	        COALESCE(graduated_reason_before, '')`

// qv2ScanReviewLog reads one row of qv2ReviewLogCols into a review log.
//
// qv2ScanReviewLog 把 qv2ReviewLogCols 的一行读进一条复习日志。
func qv2ScanReviewLog(sc qv2Scanner, l *qv2ReviewLog) error {
	var flashback, retracted int
	if err := sc.Scan(&l.ID, &l.At, &l.Source, &l.Grade, &flashback, &l.StateBefore,
		&l.StabilityBefore, &l.DifficultyBefore, &l.IntervalBefore, &l.RepsBefore,
		&l.LastReviewBefore, &l.CleanStreakBefore, &l.LastCleanAtBefore, &l.DueBefore,
		&l.OverdueDays, &l.ElapsedDays, &l.EffectiveDays, &l.Retention, &l.H, &l.StateAfter,
		&l.StabilityAfter, &l.DifficultyAfter, &l.IntervalAfter, &l.DueAfter, &l.FuzzPct,
		&l.ElapsedMs, &l.Flags, &l.AlgoVer, &l.AlgoSemver, &l.AttemptID, &l.UserChoice,
		&l.ExcludedTrace, &l.FinalExcluded, &retracted, &l.BatchSeq, &l.PlanID, &l.RespMeta,
		&l.DayRepsBefore, &l.DayRecoveredBefore, &l.DayFailedBefore, &l.DayStreakBefore,
		&l.DayDDropBefore, &l.FlashbackSeqBefore, &l.WrongClearedYmdBefore, &l.DayYmdBefore,
		&l.IsWrongBookBefore, &l.GraduatedReasonBefore); err != nil {
		return err
	}
	l.IsFlashback = flashback != 0
	l.Retracted = retracted != 0
	return nil
}

// qv2DeleteReviewLog removes one review-log row.
//
// It exists for exactly one caller: a retracted answer. A row that describes an answer the reader
// took back would otherwise keep feeding the AI diagnosis' own history features and the recurring
// distractor counter, i.e. the reader would be diagnosed for a click they already said was wrong.
//
// qv2DeleteReviewLog 删除一条复习日志行。
//
// 它只为一个调用方而存在：被撤回的作答。描述一次读者已收回的作答的行，否则会继续喂给 AI 诊断的
// 历史特征与顽固干扰项计数——读者会为自己已经说明是点错的那一次点击而被诊断。
func (s *QuizV2Service) qv2DeleteReviewLog(ctx context.Context, profileID, id string) error {
	db, err := s.writeDB()
	if err != nil {
		return err
	}
	return qv2DeleteReviewLogWith(ctx, db, profileID, id)
}

func qv2DeleteReviewLogWith(ctx context.Context, q qv2QueryExecer, profileID, id string) error {
	_, err := q.ExecContext(ctx,
		`DELETE FROM quiz_review_log WHERE profile_id = ? AND id = ?`, profileID, id)
	return err
}

// qv2DeleteAIDiagnosis removes the stored diagnosis of one attempt.
//
// qv2DeleteAIDiagnosis 删除某次作答已存的诊断。
func (s *QuizV2Service) qv2DeleteAIDiagnosis(ctx context.Context, profileID, qid, attemptID string) error {
	attemptID = strings.TrimSpace(attemptID)
	if attemptID == "" {
		return nil
	}
	db, err := s.writeDB()
	if err != nil {
		return err
	}
	return qv2DeleteAIDiagnosisWith(ctx, db, profileID, qid, attemptID)
}

func qv2DeleteAIDiagnosisWith(ctx context.Context, q qv2QueryExecer, profileID, qid, attemptID string) error {
	attemptID = strings.TrimSpace(attemptID)
	if attemptID == "" {
		return nil
	}
	_, err := q.ExecContext(ctx,
		`DELETE FROM quiz_question_ai_diagnosis WHERE profile_id = ? AND qid = ? AND attempt_id = ?`,
		profileID, qid, attemptID)
	return err
}

// qv2AlgoSemver labels a review-log row with the formula that produced it: the FSRS-5 semver for
// a v2 card, "v1" for the rollback scheduler. Rows written before this column existed read as the
// empty string, which is exactly "unknown".
//
// qv2AlgoSemver 给一条复习日志标上产出它的公式：v2 卡片写 FSRS-5 的版本号，回滚调度器写 "v1"。
// 该列存在之前写入的行读作空串，也就是「未知」。
func qv2AlgoSemver(algoVer int) string {
	if algoVer >= 2 {
		return FSRS5AlgoSemver
	}
	return "v1"
}

// qv2MarshalExcludedTrace encodes the elimination events as the JSON array the column stores. An
// empty trace is written as "[]" rather than "" so every reader can parse the column the same way,
// including rows written by clients that never sent one.
//
// qv2MarshalExcludedTrace 把排除事件编码成该列存储的 JSON 数组。空轨迹写为 "[]" 而不是 ""，
// 使每个读取方都能用同一种方式解析该列，包括由从未发过它的客户端写入的行。
func qv2MarshalExcludedTrace(trace []dto.QuizExcludedStepDTO) string {
	if len(trace) == 0 {
		return "[]"
	}
	encoded, err := json.Marshal(trace)
	if err != nil {
		return "[]"
	}
	return string(encoded)
}

// qv2MarshalExcludedLetters encodes the letters still crossed out at submit time.
//
// qv2MarshalExcludedLetters 编码提交时刻仍被划掉的字母。
func qv2MarshalExcludedLetters(letters []string) string {
	if len(letters) == 0 {
		return "[]"
	}
	encoded, err := json.Marshal(letters)
	if err != nil {
		return "[]"
	}
	return string(encoded)
}

// qv2LogReview snapshots one graded review. A failure is logged and swallowed: the answer has
// already been written, and losing an audit row must never turn a successful submission into an
// error the reader sees.
//
// at is the server clock of this review, not the card's LastReviewAt: a flashback deliberately
// leaves LastReviewAt alone (A6①), so reading the stamp off the card would file the row under the
// day the card was last reviewed — and AdjustSRS' replay window would never see it.
//
// qv2LogReview 为一次判分复习拍快照。失败只记日志并吞掉：作答已经写入，丢一条审计行绝不该
// 把一次成功的提交变成读者看到的错误。
//
// at 是这次复习的服务端时钟，而不是卡片的 LastReviewAt：回闪刻意不动 LastReviewAt（A6①），
// 因此从卡片上读时间戳会把这一行归到卡片上次被复习的那一天——AdjustSRS 的重放窗口也就永远
// 看不到它。
func (s *QuizV2Service) qv2LogReview(ctx context.Context, profileID, qid, source string,
	before, after FSRSCard, trace ScheduleTraceV2, grade int,
	cleanStreakBefore int, lastCleanAtBefore int64, elapsedMs int64, flags int, at int64,
	process qv2ReviewLogProcess) bool {

	db, err := s.writeDB()
	if err != nil {
		s.logger.Warn("quiz v2: review log write failed",
			zap.String("profile", profileID), zap.String("qid", qid), zap.Error(err))
		return false
	}
	inserted, err := qv2LogReviewWith(ctx, db, profileID, qid, source, before, after, trace, grade,
		cleanStreakBefore, lastCleanAtBefore, elapsedMs, flags, at, process)
	if err != nil {
		s.logger.Warn("quiz v2: review log write failed",
			zap.String("profile", profileID), zap.String("qid", qid), zap.Error(err))
	}
	return inserted
}

func qv2LogReviewWith(ctx context.Context, q qv2QueryExecer, profileID, qid, source string,
	before, after FSRSCard, trace ScheduleTraceV2, grade int,
	cleanStreakBefore int, lastCleanAtBefore int64, elapsedMs int64, flags int, at int64,
	process qv2ReviewLogProcess) (bool, error) {

	row := qv2ReviewLog{
		ProfileID:         profileID,
		QID:               qid,
		At:                at,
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
		DueBefore:         before.DueAt,
		OverdueDays:       after.OverdueDays,
		ElapsedDays:       trace.TActual,
		EffectiveDays:     trace.TEff,
		Retention:         trace.Retention,
		H:                 trace.H,
		StateAfter:        after.State,
		StabilityAfter:    after.Stability,
		DifficultyAfter:   after.Difficulty,
		IntervalAfter:     after.LastInterval,
		DueAfter:          after.DueAt,
		FuzzPct:           after.FuzzPct,
		ElapsedMs:         elapsedMs,
		Flags:             flags,
		AlgoVer:           after.AlgoVer,
		AlgoSemver:        qv2AlgoSemver(after.AlgoVer),
		AttemptID:         process.AttemptID,
		UserChoice:        process.UserChoice,
		ExcludedTrace:     qv2MarshalExcludedTrace(process.ExcludedTrace),
		FinalExcluded:     qv2MarshalExcludedLetters(process.FinalExcluded),
		BatchSeq:          process.BatchSeq,
		PlanID:            process.PlanID,
		RespMeta:          process.RespMeta,
		// The *Before copies of the per-day counters come from the card as it stood before this
		// review, and the day half from the caller's snapshot of the same moment.
		//
		// 按日计数的 *Before 副本来自这次复习之前的卡片，按日那一半则来自调用方同一时刻的快照。
		DayRepsBefore:         before.DayReps,
		DayRecoveredBefore:    before.DayRecovered,
		DayFailedBefore:       before.DayFailed,
		DayStreakBefore:       process.BeforeDay.DayStreak,
		DayDDropBefore:        process.BeforeDay.DayDDrop,
		FlashbackSeqBefore:    process.BeforeDay.FlashbackSeq,
		WrongClearedYmdBefore: process.BeforeDay.WrongClearedYmd,
		DayYmdBefore:          before.DayYmd,
		IsWrongBookBefore:     qv2BoolToInt(process.Before.IsWrongBook),
		GraduatedReasonBefore: process.Before.GraduatedReason,
	}
	return qv2AppendReviewLogWith(ctx, q, profileID, qid, row)
}

// qv2RecentReviewLogs reads the newest rows of one card's history.
//
// qv2RecentReviewLogs 读取一张卡片最新的若干条历史。
func (s *QuizV2Service) qv2RecentReviewLogs(ctx context.Context, profileID, qid string, limit int) ([]qv2ReviewLog, error) {
	limit = qv2ClampInt(limit, 1, 100)
	db, err := s.readDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx,
		`SELECT `+qv2ReviewLogCols+`
		   FROM quiz_review_log WHERE profile_id = ? AND qid = ?
		  ORDER BY at DESC, rowid DESC LIMIT ?`, profileID, qid, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]qv2ReviewLog, 0, limit)
	for rows.Next() {
		var l qv2ReviewLog
		if err := qv2ScanReviewLog(rows, &l); err != nil {
			return nil, err
		}
		l.ProfileID = profileID
		l.QID = qid
		out = append(out, l)
	}
	return out, rows.Err()
}

// qv2LastReplayableLog finds the most recent review of a card inside the replay window. Adjust
// rows are excluded — replaying a replay would compound — but flashbacks are not: a re-grade
// inside the same ten minutes must be able to replace the flashback it is correcting, and the row
// itself says whether it was one.
//
// qv2LastReplayableLog 在重放窗口内找到一张卡片最近一次复习。重判行被排除——重放一次重放会
// 复利——但回闪不排除：十分钟内的重判必须能替换它正在纠正的那次回闪，而日志行本身就带着
// 这个事实。
func (s *QuizV2Service) qv2LastReplayableLog(ctx context.Context, profileID, qid string, since int64) (*qv2ReviewLog, error) {
	db, err := s.readDB()
	if err != nil {
		return nil, err
	}
	var l qv2ReviewLog
	row := db.QueryRowContext(ctx,
		`SELECT `+qv2ReviewLogCols+`
		   FROM quiz_review_log
		  WHERE profile_id = ? AND qid = ? AND at >= ? AND source <> 'adjust'
		  ORDER BY at DESC, rowid DESC LIMIT 1`, profileID, qid, since)
	if err := qv2ScanReviewLog(row, &l); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	l.ProfileID = profileID
	l.QID = qid
	return &l, nil
}

// qv2ReviewLogDTO converts a stored row to its wire form.
//
// qv2ReviewLogDTO 把存储行转成传输形态。
func qv2ReviewLogDTO(l qv2ReviewLog) dto.QuizReviewLogDTO {
	out := dto.QuizReviewLogDTO{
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
		AttemptID:        l.AttemptID,
		UserChoice:       l.UserChoice,
		Retracted:        l.Retracted,
	}
	// The two trace columns are JSON text in the wire shapes the contract uses. A hand-edited or
	// pre-M11 row holds an empty string, which simply leaves both slices nil.
	//
	// 两个轨迹列是以线上契约形态存放的 JSON 文本。手工改过的或 M11 之前的行保存空串，两个切片因此
	// 保持为 nil。
	if strings.TrimSpace(l.ExcludedTrace) != "" {
		var trace []dto.QuizExcludedStepDTO
		if err := json.Unmarshal([]byte(l.ExcludedTrace), &trace); err == nil {
			out.ExcludedTrace = trace
		}
	}
	if strings.TrimSpace(l.FinalExcluded) != "" {
		var final []string
		if err := json.Unmarshal([]byte(l.FinalExcluded), &final); err == nil {
			out.FinalExcluded = final
		}
	}
	return out
}

// qv2GradeFromAction maps the workbench's semantic buttons onto business grades, or 0
// when the action is not one of them. Action wins over Rating because it carries the reader's
// intent rather than a number the client derived itself.
//
// "unmaster" is deliberately not mapped: it is an action, not a grade. It returns 0 here and
// AdjustSRS branches on it before this lookup, because "take this card out of the graduated
// state" cannot be expressed as a rating of the answer that is already there.
//
// qv2GradeFromAction 把工作台的语义按钮映射到业务评分；不是这些之一时返回 0。
// Action 优先于 Rating，因为它携带的是读者的意图，而不是客户端自己推导出的数字。
//
// "unmaster" 刻意不映射：它是一个动作，不是评分。它在这里返回 0，而 AdjustSRS 会在这次查表
// 之前就分叉过去——因为「把这张卡片从毕业态取出」无法表达成对已有那次作答的评分。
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
	if grade == 0 && action != qv2ActionUnmaster {
		// "unmaster" is the one action that carries no grade, and it is branched on below once the
		// card and the state are loaded — so it must not be rejected here.
		//
		// "unmaster" 是唯一不携带评分的动作，它在卡片与状态加载之后才分叉，因此绝不能在这里被拒。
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

	q, err := s.qv2QuestionForProfile(ctx, profileID, qid)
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
	day, err := s.qv2LoadCardDay(ctx, profileID, qid)
	if err != nil {
		return nil, err
	}
	// Same rollover rule as SubmitAnswer (#7/#12): the per-day counters — including the day streak
	// and the flashback sequence — start over when the card belongs to an earlier study day.
	//
	// 与 SubmitAnswer 相同的跨日规则（#7/#12）：当卡片属于更早的学习日时，按日计数——包括当日连对与回闪
	// 序号——从零开始。
	qv2RolloverCardDay(&card, &day, dayYmd)

	baseClean, baseCleanAt := 0, int64(0)
	if st != nil {
		baseClean, baseCleanAt = st.CleanStreak, st.LastCleanAt
	}

	// "取消掌握" is the fifth button and the only action that is not a grade, so it is branched on
	// here — after the card and the state are loaded, before the grade lookup.
	//
	// 「取消掌握」是第五个按钮，也是唯一不是评分的动作，因此在这里分叉——在卡片与状态加载之后、
	// 评分查表之前。
	if action == qv2ActionUnmaster {
		return s.qv2UnmasterCard(ctx, profileID, qid, q, card, st, prefs, now, dayYmd, nextRefresh,
			strings.TrimSpace(req.PlanID), strings.TrimSpace(req.AttemptID))
	}

	// Trap 3: rebuild the card as it was *before* the review being corrected. The snapshot now
	// carries the due date on both sides, so the replay starts from the schedule the reader
	// really had; rows written before that column existed fall back to
	// last_review_before + interval_before, which is the same date by construction.
	//
	// 陷阱 3：把卡片重建为被纠正的那次复习*之前*的样子。快照现在带着前后到期日，因此重放从读者
	// 真正拥有过的调度开始；该列存在之前写入的行回退到 last_review_before + interval_before，
	// 按构造那也是同一个日期。
	prevCard := card
	replayed, replayedFlashback := false, false
	if last, logErr := s.qv2LastReplayableLog(ctx, profileID, qid, now-600); logErr == nil && last != nil {
		prevCard = qv2CardFromLogBefore(card, last)
		baseClean, baseCleanAt = last.CleanStreakBefore, last.LastCleanAtBefore
		replayed = true
		replayedFlashback = last.IsFlashback
	}

	next, trace := FSRSScheduleV2Pure(profileID, qid, prevCard, grade, fsrs5H(grade), now, nextRefresh,
		prefs.RTarget, q.Difficulty, replayedFlashback, prefs.FuzzEnabled)
	if replayedFlashback {
		// A replay replaces the flashback it corrects, so it must not consume a second one of
		// the day's three, nor count the rescue twice.
		//
		// 重放替换它纠正的那次回闪，因此既不该再吃掉当天三次额度中的一次，也不该把补救记两遍。
		next.DayReps = card.DayReps
		next.DayRecovered = card.DayRecovered
	}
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
	// #7/#12: the day half follows the card, so an adjustment never leaves a stale streak or
	// flashback sequence on a card it just re-graded.
	//
	// #7/#12：按日那一半随卡片一起写入，使重判不会在刚重判的卡片上留下过期的连对或回闪序号。
	if err := s.qv2SaveCardDay(ctx, profileID, qid, day); err != nil {
		return nil, err
	}
	if _, err := s.qv2AppendReviewLog(ctx, profileID, qid, qv2ReviewLog{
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
		DueBefore:         prevCard.DueAt,
		OverdueDays:       next.OverdueDays,
		ElapsedDays:       trace.TActual,
		EffectiveDays:     trace.TEff,
		Retention:         trace.Retention,
		H:                 trace.H,
		StateAfter:        next.State,
		StabilityAfter:    next.Stability,
		DifficultyAfter:   next.Difficulty,
		IntervalAfter:     next.LastInterval,
		DueAfter:          next.DueAt,
		FuzzPct:           next.FuzzPct,
		Flags:             flags,
		AlgoVer:           next.AlgoVer,
		AlgoSemver:        qv2AlgoSemver(next.AlgoVer),
	}); err != nil {
		s.logger.Warn("quiz v2: adjust review log write failed",
			zap.String("profile", profileID), zap.String("qid", qid), zap.Error(err))
	}
	s.bumpProfileVersion(profileID)
	return qv2CardDTO(qid, next, now, nextRefresh), nil
}

// ── 取消掌握 (unmaster) ────────────────────────────────────────────────────────────────────

// qv2ActionUnmaster is the fifth workbench button and the only action that is not a grade.
//
// qv2ActionUnmaster 是工作台的第五个按钮，也是唯一不是评分的动作。
const qv2ActionUnmaster = "unmaster"

// qv2CardFromLogBefore rebuilds the card as it was *before* the review one log row recorded.
//
// The scheduling inputs come from the row's own snapshot. The day counters, the lapse count and
// the day baseline are facts about the live card rather than scheduling inputs, so they are
// carried over instead of being rewound: a replay happens inside the same study day.
//
// qv2CardFromLogBefore 把卡片重建为某条日志所记录的那次复习*之前*的样子。
//
// 调度输入取自日志自己的快照。按日计数、遗忘次数与当日基准是关于实时卡片的事实而不是调度输入，
// 因此从实时行带过而不是回退——重放发生在同一个学习日内。
func qv2CardFromLogBefore(live FSRSCard, l *qv2ReviewLog) FSRSCard {
	dueBefore := l.DueBefore
	if dueBefore <= 0 {
		// Rows written before due_before existed fall back to last_review_before +
		// interval_before, which is the same date by construction.
		//
		// 该列存在之前写入的行回退到 last_review_before + interval_before，按构造那也是同一个日期。
		dueBefore = l.LastReviewBefore + int64(l.IntervalBefore)*fsrsDaySeconds
	}
	return FSRSCard{
		State:              l.StateBefore,
		Stability:          l.StabilityBefore,
		Difficulty:         l.DifficultyBefore,
		Reps:               l.RepsBefore,
		Lapses:             live.Lapses,
		DueAt:              dueBefore,
		LastReviewAt:       l.LastReviewBefore,
		LastInterval:       l.IntervalBefore,
		AlgoVer:            live.AlgoVer,
		StabilityBeforeDay: live.StabilityBeforeDay,
		DayReps:            live.DayReps,
		DayRecovered:       live.DayRecovered,
		DayFailed:          live.DayFailed,
		DayYmd:             live.DayYmd,
	}
}

// qv2StatusForGrade maps a business grade onto the state row's status and wrong-book flag, so a
// replayed or retracted answer can restore both without re-deriving the switch in SubmitAnswer.
//
// qv2StatusForGrade 把业务评分映射到状态行的 status 与错题本标记，使重放或撤回的作答能恢复两者，
// 而不必重新推导 SubmitAnswer 里的那个 switch。
func qv2StatusForGrade(grade int) (status int, wrongBook bool) {
	switch {
	case grade >= GradeGood:
		return QuizStatusMastered, false
	case grade == GradeGuess || grade == GradePartial:
		return QuizStatusFuzzy, true
	}
	return QuizStatusWrong, true
}

// qv2LastOriginalLog returns the newest review-log row of one card that is neither a re-grade nor
// a grade above maxGrade. A maxGrade of zero means "no ceiling".
//
// since > 0 restricts the search to rows at or after that instant, and attemptID pins the row to
// one submission. Both are optional because the callers want different windows: "取消掌握" prefers
// the last hour and falls back to the whole history, while a mis-click only ever retracts
// something that just happened.
//
// qv2LastOriginalLog 返回一张卡片最新的一条既不是重判、评分也不高于 maxGrade 的复习日志行。
//
// since > 0 把搜索限制在该时刻之后，attemptID 把行钉到某一次提交上。两者都可选，因为调用方要的
// 窗口不同：「取消掌握」优先看最近一小时、再回退到整段历史，而误点撤回只撤回刚刚发生的事。
func (s *QuizV2Service) qv2LastOriginalLog(ctx context.Context, profileID, qid string,
	since int64, maxGrade int, attemptID string) (*qv2ReviewLog, error) {

	db, err := s.readDB()
	if err != nil {
		return nil, err
	}
	query := `SELECT ` + qv2ReviewLogCols + `
	            FROM quiz_review_log
	           WHERE profile_id = ? AND qid = ? AND source <> 'adjust'`
	args := []any{profileID, qid}
	if maxGrade > 0 {
		query += ` AND grade <= ?`
		args = append(args, maxGrade)
	}
	if since > 0 {
		query += ` AND at >= ?`
		args = append(args, since)
	}
	if attemptID = strings.TrimSpace(attemptID); attemptID != "" {
		query += ` AND attempt_id = ?`
		args = append(args, attemptID)
	}
	query += ` ORDER BY at DESC, rowid DESC LIMIT 1`

	var l qv2ReviewLog
	if err := qv2ScanReviewLog(db.QueryRowContext(ctx, query, args...), &l); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	l.ProfileID = profileID
	l.QID = qid
	return &l, nil
}

// qv2HasMasterAdjustAfter reports whether a card was marked mastered after the given instant.
//
// It is what tells the two unmaster shapes apart: a subjective question whose own Good/Easy rating
// is the newest thing that happened to it has no schedule to restore, while one that was rated and
// then marked mastered does.
//
// qv2HasMasterAdjustAfter 报告一张卡片在该时刻之后是否被标为掌握。
//
// 它正是区分两种取消掌握形态的东西：一道「最后一次发生的事就是它自己的 Good/Easy 自评」的主观题
// 没有可恢复的排期，而一道自评后又被标为掌握的题有。
func (s *QuizV2Service) qv2HasMasterAdjustAfter(ctx context.Context, profileID, qid string, since int64) (bool, error) {
	db, err := s.readDB()
	if err != nil {
		return false, err
	}
	var n int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM quiz_review_log
		  WHERE profile_id = ? AND qid = ? AND source = 'adjust' AND grade = ? AND at >= ?`,
		profileID, qid, GradeMastered, since).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// qv2UnmasterCard takes a card out of the graduated state ("取消掌握").
//
// There are three ways a card can have become mastered, so there are three shapes:
//
//  1. An objective question was answered and then marked mastered. The original answer is replayed
//     from its own before-snapshot, so the card lands exactly where that answer would have left it;
//     the answer itself is kept and a marked replay row records the undo.
//  2. A subjective question was self-rated Good/Easy and nothing else has happened to it. There is
//     no schedule to restore — the rating *was* the schedule — so the card and the state go back to
//     the snapshot, the rating's row and its AI diagnosis are deleted, and the attempt counters and
//     the day's statistics are rolled back. The response says so with UnmasteredToPending.
//  3. The card is mastered but no answer at or below "mastered" exists (data written straight into
//     the graduated state). Nothing can be replayed, so the card is simply put back into the
//     review rotation one day out.
//
// qv2UnmasterCard 把一张卡片从毕业态取出（「取消掌握」）。
//
// 卡片变成「已掌握」有三条路，因此有三种形态：
//
//  1. 客观题作答过、随后被标为掌握。原始作答从它自己的前置快照重放，卡片因此恰好落在那次作答会
//     留下的位置；作答本身保留，并追记一条带标记的重放行来记录这次撤销。
//  2. 主观题自评 Good/Easy，之后没有发生任何别的事。没有可恢复的排期——那次自评*就是*排期——
//     因此卡片与状态回到快照，那次自评的日志行与它的 AI 诊断被删除，作答计数与当日统计回滚。
//     响应通过 UnmasteredToPending 说明这一点。
//  3. 卡片是已掌握，但没有任何「掌握」及以下的作答（数据被直接写进毕业态）。没有可重放的东西，
//     卡片于是被简单放回复习轮转，一天后到期。
func (s *QuizV2Service) qv2UnmasterCard(ctx context.Context, profileID, qid string,
	q *qv2QuestionRow, card FSRSCard, st *dto.QuizUserStateDTO, prefs qv2SchedulePrefs,
	now int64, dayYmd string, nextRefresh int64, planID, attemptID string) (*dto.QuizSRSCardDTO, error) {

	// The hour is the window the workbench means: the reader just clicked "已掌握" and is taking it
	// back. A reader who comes back a week later still gets the undo, but from the whole history.
	//
	// 这一小时是工作台所指的窗口：读者刚点过「已掌握」又要收回。一周后才回来的读者同样能撤销，
	// 只是从整段历史里找。
	// A subjective question is "answered" by the reader's own grade, and clicking 掌握 there writes an
	// ordinary answer row with grade 6 — so the ceiling has to be lifted for it, or that row would be
	// invisible and the undo would fall through to the no-history shape. An objective question keeps
	// the ceiling: a grade-6 row there is a re-grade, and feeding it to the replay would graduate the
	// card again.
	//
	// 主观题的「作答」就是读者自己的评分，在那里点「掌握」写下的是一条普通作答行、grade 为 6——
	// 因此必须为它放开上限，否则那一行就看不见，撤销会掉进「无历史」形态。客观题保留上限：那里的
	// grade 6 行是一次重判，把它喂给重放会让卡片再次毕业。
	maxOrigGrade := GradeMastered - 1
	if qv2IsSubjective(q.QMode, q.TypeStr) {
		maxOrigGrade = 0
	}
	last, err := s.qv2LastOriginalLog(ctx, profileID, qid, now-3600, maxOrigGrade, attemptID)
	if err != nil {
		return nil, err
	}
	if last == nil {
		if last, err = s.qv2LastOriginalLog(ctx, profileID, qid, 0, maxOrigGrade, attemptID); err != nil {
			return nil, err
		}
	}
	if st == nil {
		st = &dto.QuizUserStateDTO{QID: qid, Status: QuizStatusUndone}
	}
	if last == nil {
		return s.qv2UnmasterExitGraduation(ctx, profileID, qid, card, st, now, dayYmd, nextRefresh)
	}
	masteredByAdjust, err := s.qv2HasMasterAdjustAfter(ctx, profileID, qid, last.At)
	if err != nil {
		return nil, err
	}
	if qv2IsSubjective(q.QMode, q.TypeStr) && !masteredByAdjust && last.Grade >= GradeGood {
		return s.qv2UnmasterRevertSubjective(ctx, profileID, qid, card, st, prefs, last, now, dayYmd,
			nextRefresh, planID)
	}
	return s.qv2UnmasterReplayAnswer(ctx, profileID, qid, q, card, st, prefs, last, now, dayYmd, nextRefresh)
}

// qv2UnmasterReplayAnswer is unmaster shape 1: replay the last original answer and drop the
// graduation it was followed by.
//
// qv2UnmasterReplayAnswer 是取消掌握的形态 1：重放最近一次原始作答，并丢掉它之后的那次毕业。
func (s *QuizV2Service) qv2UnmasterReplayAnswer(ctx context.Context, profileID, qid string,
	q *qv2QuestionRow, card FSRSCard, st *dto.QuizUserStateDTO, prefs qv2SchedulePrefs,
	last *qv2ReviewLog, now int64, dayYmd string, nextRefresh int64) (*dto.QuizSRSCardDTO, error) {

	prevCard := qv2CardFromLogBefore(card, last)
	next, trace := FSRSScheduleV2Pure(profileID, qid, prevCard, last.Grade, fsrs5H(last.Grade), now,
		nextRefresh, prefs.RTarget, q.Difficulty, last.IsFlashback, prefs.FuzzEnabled)
	if last.IsFlashback {
		// The replay replaces the flashback it corrects, so it must not consume a second one of
		// the day's three.
		//
		// 重放替换它纠正的那次回闪，因此不该再吃掉当天三次额度中的一次。
		next.DayReps = card.DayReps
		next.DayRecovered = card.DayRecovered
	}
	next.DayYmd = dayYmd
	next.Explain = trace.Factors
	next.GraduatedReason = ""

	// The clean streak is left alone on purpose: marking a card mastered never touched it, so the
	// value the state already holds is the value the original answer left behind.
	//
	// 全对连击刻意不动：把卡片标为掌握从未碰过它，因此状态里已有的值就是那次原始作答留下的值。
	st.Status, st.IsWrongBook = qv2StatusForGrade(last.Grade)
	st.GraduatedReason = ""
	st.DirectMasterCount = max(0, st.DirectMasterCount-1)
	st.UpdatedAt = now
	if err := s.qv2SaveState(ctx, profileID, *st); err != nil {
		return nil, err
	}
	if err := s.qv2SaveCard(ctx, profileID, qid, next); err != nil {
		return nil, err
	}
	// #7/#12: replaying the answer also replays its effect on the day streak, so an unmaster
	// cannot leave the card claiming a streak the replayed grade never earned.
	//
	// #7/#12：重放这次作答也会重放它对当日连对的影响，使取消掌握不会让卡片声称一个重放评分从未挣到的连对。
	if day, derr := s.qv2LoadCardDay(ctx, profileID, qid); derr == nil {
		if last.Grade >= GradeGood {
			day.DayStreak++
		} else {
			day.DayStreak = 0
		}
		if err := s.qv2SaveCardDay(ctx, profileID, qid, day); err != nil {
			return nil, err
		}
	}
	if _, err := s.qv2AppendReviewLog(ctx, profileID, qid, qv2ReviewLog{
		ProfileID:         profileID,
		QID:               qid,
		At:                now,
		Source:            "adjust",
		Grade:             last.Grade,
		StateBefore:       prevCard.State,
		StabilityBefore:   prevCard.Stability,
		DifficultyBefore:  prevCard.Difficulty,
		IntervalBefore:    lastIntervalDays(prevCard),
		RepsBefore:        prevCard.Reps,
		LastReviewBefore:  prevCard.LastReviewAt,
		CleanStreakBefore: last.CleanStreakBefore,
		LastCleanAtBefore: last.LastCleanAtBefore,
		DueBefore:         prevCard.DueAt,
		OverdueDays:       next.OverdueDays,
		ElapsedDays:       trace.TActual,
		EffectiveDays:     trace.TEff,
		Retention:         trace.Retention,
		H:                 trace.H,
		StateAfter:        next.State,
		StabilityAfter:    next.Stability,
		DifficultyAfter:   next.Difficulty,
		IntervalAfter:     next.LastInterval,
		DueAfter:          next.DueAt,
		FuzzPct:           next.FuzzPct,
		Flags:             qv2FlagAdjustReplay,
		AlgoVer:           next.AlgoVer,
		AlgoSemver:        qv2AlgoSemver(next.AlgoVer),
	}); err != nil {
		s.logger.Warn("quiz v2: unmaster review log write failed",
			zap.String("profile", profileID), zap.String("qid", qid), zap.Error(err))
	}
	s.bumpProfileVersion(profileID)
	return qv2CardDTO(qid, next, now, nextRefresh), nil
}

// qv2UnmasterRevertSubjective is unmaster shape 2: retract a subjective Good/Easy self-rating and
// put the question back into "pending self-rating".
//
// Everything that rating moved goes with it — the review-log row, its AI diagnosis, the attempt
// counters, the day's statistics and the plan's log — because a diagnosis of an answer the reader
// has taken back would otherwise be read as evidence about their knowledge.
//
// qv2UnmasterRevertSubjective 是取消掌握的形态 2：撤回一次主观题 Good/Easy 自评，把题目放回
// 「待自评」。
//
// 那次自评推动过的一切都随之退回——复习日志行、它的 AI 诊断、作答计数、当日统计与计划日志——
// 否则一份针对读者已收回的作答的诊断会被当成关于他知识的证据。
func (s *QuizV2Service) qv2UnmasterRevertSubjective(ctx context.Context, profileID, qid string,
	card FSRSCard, st *dto.QuizUserStateDTO, prefs qv2SchedulePrefs, last *qv2ReviewLog,
	now int64, dayYmd string, nextRefresh int64, planID string) (*dto.QuizSRSCardDTO, error) {

	prevCard := qv2CardFromLogBefore(card, last)
	prevCard.GraduatedReason = ""
	prevCard.Explain = nil
	prevCard.DayYmd = dayYmd

	if err := s.qv2DeleteReviewLog(ctx, profileID, last.ID); err != nil {
		return nil, err
	}
	if err := s.qv2DeleteAIDiagnosis(ctx, profileID, qid, last.AttemptID); err != nil {
		s.logger.Warn("quiz v2: unmaster diagnosis delete failed",
			zap.String("profile", profileID), zap.String("qid", qid), zap.Error(err))
	}

	st.AttemptCount = max(0, st.AttemptCount-1)
	switch {
	case last.Grade == GradeGuess:
		st.GuessedCount = max(0, st.GuessedCount-1)
	case last.Grade == GradePartial:
		st.PartialCount = max(0, st.PartialCount-1)
	case last.Grade < GradeGood:
		st.WrongCount = max(0, st.WrongCount-1)
	}
	st.CleanStreak = last.CleanStreakBefore
	st.LastCleanAt = last.LastCleanAtBefore
	st.GraduatedReason = ""
	st.UpdatedAt = now
	// The status fields are read back from the rows that survived the delete rather than hardcoded:
	// with no rows left the question is untouched again, and with earlier answers it returns to the
	// state those answers left behind.
	//
	// 状态字段从删除后幸存的日志行读回来，而不是硬编码：一行不剩时题目又回到未做，有更早的作答时
	// 则回到那些作答留下的状态。
	if err := s.qv2RederiveStateFromHistory(ctx, profileID, qid, st); err != nil {
		return nil, err
	}
	if err := s.qv2SaveState(ctx, profileID, *st); err != nil {
		return nil, err
	}

	// A first self-rating has no before-card at all, so putting the card back means there is no
	// card: writing a zero one would leave a row with due_at = 0 that the review queue would hand
	// out as if the question had been learned and had fallen due.
	//
	// 首次自评之前根本没有卡片，因此把卡片放回去就是没有卡片：写一张全零的卡会留下一行
	// due_at = 0 的记录，复习队列会把它当成已学过且已到期的题发出来。
	out := &dto.QuizSRSCardDTO{QID: qid}
	if qv2CardExists(prevCard) {
		if err := s.qv2SaveCard(ctx, profileID, qid, prevCard); err != nil {
			return nil, err
		}
		out = qv2CardDTO(qid, prevCard, now, nextRefresh)
	} else if err := s.qv2DeleteCard(ctx, profileID, qid); err != nil {
		return nil, err
	}
	s.qv2RevertRetractedAnswerStats(ctx, profileID, planID, prefs, last, st.AttemptCount == 0)

	out.UnmasteredToPending = true
	s.bumpProfileVersion(profileID)
	return out, nil
}

// qv2UnmasterExitGraduation is unmaster shape 3: the card is mastered but nothing in its history
// can be replayed, so it is put back into the review rotation one day out.
//
// qv2UnmasterExitGraduation 是取消掌握的形态 3：卡片是已掌握，但历史里没有可重放的东西，因此
// 它被放回复习轮转、一天后到期。
func (s *QuizV2Service) qv2UnmasterExitGraduation(ctx context.Context, profileID, qid string,
	card FSRSCard, st *dto.QuizUserStateDTO, now int64, dayYmd string, nextRefresh int64) (*dto.QuizSRSCardDTO, error) {

	card.State = FSRSStateReview
	card.Stability = fsrs5W[2]
	card.LastInterval = 1
	card.DueAt = nextRefresh
	card.FuzzPct = 0
	card.GraduatedReason = ""
	card.DayYmd = dayYmd
	card.Explain = []string{"取消掌握：历史里没有可重放的作答，放回明日复习"}

	// There is no answer to derive the status from, so the card leaves the mastered bucket without
	// entering the wrong book: the reader has told us they have not learned it, not that they got
	// it wrong.
	//
	// 没有作答可供推导状态，因此卡片离开已掌握一档但不进错题本：读者说的是自己还没学会，
	// 而不是答错了。
	st.Status = QuizStatusFuzzy
	st.GraduatedReason = ""
	st.DirectMasterCount = max(0, st.DirectMasterCount-1)
	st.UpdatedAt = now
	if err := s.qv2SaveState(ctx, profileID, *st); err != nil {
		return nil, err
	}
	if err := s.qv2SaveCard(ctx, profileID, qid, card); err != nil {
		return nil, err
	}
	s.bumpProfileVersion(profileID)
	return qv2CardDTO(qid, card, now, nextRefresh), nil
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
	// Wave 1A: three-state duplicate marker. simDupAllow=true sets -1 (never skipped by the
	// experimental similarity dedup); isDup=true sets 1; isDup=false sets 0.
	//
	// Wave 1A：三态重复标记。simDupAllow=true 置 -1（永不被实验相似去重跳过）；isDup=true 置 1；
	// isDup=false 置 0。
	if req.SimDupAllow != nil && *req.SimDupAllow {
		st.IsDup = -1
	} else if req.IsDup != nil {
		if *req.IsDup {
			st.IsDup = 1
		} else {
			st.IsDup = 0
		}
	} else if req.SimDupAllow != nil && !*req.SimDupAllow {
		if st.IsDup == -1 {
			st.IsDup = 0
		}
	}
	if req.DupOf != nil {
		st.DupOf = strings.TrimSpace(*req.DupOf)
	} else if st.IsDup == 0 {
		st.DupOf = ""
	}
	st.UpdatedAt = time.Now().Unix()
	if err := s.qv2SaveState(ctx, profileID, *st); err != nil {
		return nil, err
	}
	s.bumpProfileVersion(profileID)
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
	quickOff := false
	expOff := false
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
		AutoScrollToExplain:    &on,
		QuickSlashEnabled:      &quickOff,
		ExtraGroupSize:         10,
		ExpSimDedupEnabled:     &expOff,
		ExpSimDedupThreshold:   0.85,
		PrefsVersion:           2,
	}
}

// qv2NormalizeExtraGroupSize snaps the extra-group size to one of 5/10/15/20 (default 10).
//
// qv2NormalizeExtraGroupSize 把加餐组大小收敛到 5/10/15/20 之一（默认 10）。
func qv2NormalizeExtraGroupSize(n int) int {
	if n <= 0 {
		return 10
	}
	switch {
	case n <= 7:
		return 5
	case n <= 12:
		return 10
	case n <= 17:
		return 15
	default:
		return 20
	}
}

// qv2NormalizeSimDedupThreshold clamps the experimental similarity threshold to 0.70..0.98
// (default 0.85 when unset).
//
// qv2NormalizeSimDedupThreshold 把实验相似度阈值夹到 0.70..0.98（未设时默认 0.85）。
func qv2NormalizeSimDedupThreshold(v float64) float64 {
	if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0.85
	}
	if v < 0.70 {
		return 0.70
	}
	if v > 0.98 {
		return 0.98
	}
	return v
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
	if prefs.AutoNextDelayMs != 0 {
		prefs.AutoNextDelayMs = qv2ClampInt(prefs.AutoNextDelayMs, 200, 5000)
	}
	prefs.ExtraGroupSize = qv2NormalizeExtraGroupSize(prefs.ExtraGroupSize)
	prefs.ExpSimDedupThreshold = qv2NormalizeSimDedupThreshold(prefs.ExpSimDedupThreshold)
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
	db, err := s.writeDB()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx,
		`INSERT INTO quiz_user_prefs (profile_id, prefs_json, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(profile_id) DO UPDATE SET
		   prefs_json = excluded.prefs_json,
		   updated_at = excluded.updated_at`,
		profileID, string(raw), time.Now().Unix())
	if err == nil {
		s.invalidatePrefsCache(profileID)
	}
	return err
}

func (s *QuizV2Service) invalidatePrefsCache(profileID string) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return
	}
	s.prefsCacheMu.Lock()
	delete(s.prefsCache, profileID)
	s.prefsCacheMu.Unlock()
}

func qv2ClonePrefs(p dto.QuizUserPrefs) dto.QuizUserPrefs {
	out := p
	if p.RandomConfig != nil {
		rc := *p.RandomConfig
		out.RandomConfig = &rc
	}
	if p.RefreshHour != nil {
		v := *p.RefreshHour
		out.RefreshHour = &v
	}
	if p.FuzzEnabled != nil {
		v := *p.FuzzEnabled
		out.FuzzEnabled = &v
	}
	if p.ShuffleFlashback != nil {
		v := *p.ShuffleFlashback
		out.ShuffleFlashback = &v
	}
	if p.AutoExpandExplain != nil {
		v := *p.AutoExpandExplain
		out.AutoExpandExplain = &v
	}
	if p.AutoScrollToExplain != nil {
		v := *p.AutoScrollToExplain
		out.AutoScrollToExplain = &v
	}
	if p.QuickSlashEnabled != nil {
		v := *p.QuickSlashEnabled
		out.QuickSlashEnabled = &v
	}
	if p.ExpSimDedupEnabled != nil {
		v := *p.ExpSimDedupEnabled
		out.ExpSimDedupEnabled = &v
	}
	return out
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
	profileID = strings.TrimSpace(profileID)
	if profileID != "" {
		s.prefsCacheMu.Lock()
		if entry, ok := s.prefsCache[profileID]; ok && time.Now().Before(entry.expiresAt) {
			prefs := qv2ClonePrefs(entry.prefs)
			s.prefsCacheMu.Unlock()
			return prefs, nil
		}
		s.prefsCacheMu.Unlock()
	}
	prefs := qv2DefaultPrefs()
	// Start with zero version so a single Unmarshal can tell a legacy/missing prefsVersion from
	// an already-migrated blob while preserving the other default fields.
	//
	// 先把版本置零，使单次 Unmarshal 能区分旧版/缺失的 prefsVersion 与已迁移块，同时保留其余默认值。
	prefs.PrefsVersion = 0
	db, err := s.readDB()
	if err != nil {
		return prefs, err
	}
	var raw string
	err = db.QueryRowContext(ctx, `SELECT prefs_json FROM quiz_user_prefs WHERE profile_id = ?`, profileID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		s.storePrefsCache(profileID, prefs)
		return qv2ClonePrefs(prefs), nil
	}
	if err != nil {
		return prefs, err
	}
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &prefs)
	}
	migrated := prefs.PrefsVersion < qv2PrefsVersion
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
	if prefs.AutoScrollToExplain == nil {
		on := true
		prefs.AutoScrollToExplain = &on
	}
	if prefs.PrefsVersion < qv2PrefsVersion {
		prefs.PrefsVersion = qv2PrefsVersion
	}
	if prefs.AutoNextDelayMs != 0 {
		prefs.AutoNextDelayMs = qv2ClampInt(prefs.AutoNextDelayMs, 200, 5000)
	}
	prefs.ExtraGroupSize = qv2NormalizeExtraGroupSize(prefs.ExtraGroupSize)
	prefs.ExpSimDedupThreshold = qv2NormalizeSimDedupThreshold(prefs.ExpSimDedupThreshold)
	if migrated {
		if err := s.qv2StorePrefs(ctx, profileID, prefs); err != nil {
			s.logger.Warn("quiz v2: preference migration write failed",
				zap.String("profile", profileID), zap.Error(err))
		}
	}
	s.storePrefsCache(profileID, prefs)
	return qv2ClonePrefs(prefs), nil
}

func (s *QuizV2Service) storePrefsCache(profileID string, prefs dto.QuizUserPrefs) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return
	}
	s.prefsCacheMu.Lock()
	if s.prefsCache == nil {
		s.prefsCache = make(map[string]qv2PrefsCacheEntry, 16)
	}
	if len(s.prefsCache) >= qv2PrefsCacheMax {
		for k := range s.prefsCache {
			delete(s.prefsCache, k)
			break
		}
	}
	s.prefsCache[profileID] = qv2PrefsCacheEntry{
		prefs:     qv2ClonePrefs(prefs),
		expiresAt: time.Now().Add(qv2PrefsCacheTTL),
	}
	s.prefsCacheMu.Unlock()
}

// sysAggGetOrLoad returns a cached system-bank aggregate bound to gen, merging concurrent
// misses through a singleflight call so a cold 340k-row scan runs once.
//
// sysAggGetOrLoad 返回绑定到 gen 的系统题库聚合缓存，并用 singleflight 合并并发未命中，
// 使冷启动的 34 万行扫描只执行一次。
func (s *QuizV2Service) sysAggGetOrLoad(ctx context.Context, key string, gen uint64, ttl time.Duration,
	loader func(context.Context) (any, error)) (any, error) {
	now := time.Now()
	s.sysAggMu.Lock()
	if s.sysAggEntries != nil {
		if entry, ok := s.sysAggEntries[key]; ok {
			if entry.gen == gen && now.Before(entry.expiresAt) {
				s.sysAggMu.Unlock()
				return entry.val, nil
			}
			delete(s.sysAggEntries, key)
		}
	}
	if s.sysAggInflight == nil {
		s.sysAggInflight = make(map[string]*qv2SysAggCall, 8)
	}
	if call, ok := s.sysAggInflight[key]; ok {
		s.sysAggMu.Unlock()
		select {
		case <-call.done:
			return call.val, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &qv2SysAggCall{done: make(chan struct{})}
	s.sysAggInflight[key] = call
	s.sysAggMu.Unlock()

	val, err := loader(ctx)

	s.sysAggMu.Lock()
	if err == nil && s.sysAggInflight[key] == call {
		if s.sysAggEntries == nil {
			s.sysAggEntries = make(map[string]qv2SysAggCacheEntry, 32)
		}
		if len(s.sysAggEntries) >= qv2SysAggCacheMax {
			for k := range s.sysAggEntries {
				delete(s.sysAggEntries, k)
				break
			}
		}
		s.sysAggEntries[key] = qv2SysAggCacheEntry{gen: gen, expiresAt: time.Now().Add(ttl), val: val}
	}
	if s.sysAggInflight[key] == call {
		delete(s.sysAggInflight, key)
	}
	call.val, call.err = val, err
	close(call.done)
	s.sysAggMu.Unlock()
	return val, err
}

// qv2SchedulePrefs is the scheduling half of a profile's preferences, resolved once per request
// so that one answer never reads two different values of the same setting.
//
// qv2SchedulePrefs 是一个档案偏好里与调度有关的那一半，每请求解析一次，使一次作答不会读到
// 同一个设置的两个不同值。
type qv2SchedulePrefs struct {
	RefreshHour          int
	MasterStreak         int
	RTarget              float64
	FuzzEnabled          bool
	ShuffleFlashback     bool
	Timezone             string
	QuickSlashEnabled    bool
	ExtraGroupSize       int
	ExpSimDedupEnabled   bool
	ExpSimDedupThreshold float64
}

// qv2ProfileSchedulePrefs resolves every scheduling preference: the study-day refresh hour, the
// graduation streak, the target retention, whether intervals are fuzzed, whether old questions
// are interleaved, and the zone the study day is measured in.
//
// qv2ProfileSchedulePrefs 读取全部调度偏好：学习日刷新小时、毕业连对阈值、目标保持率、
// 是否对间隔抖动、是否穿插旧题，以及度量学习日的时区。
func (s *QuizV2Service) qv2ProfileSchedulePrefs(ctx context.Context, profileID string) qv2SchedulePrefs {
	out := qv2SchedulePrefs{
		RefreshHour:          2,
		MasterStreak:         4,
		RTarget:              0.90,
		FuzzEnabled:          true,
		ShuffleFlashback:     true,
		Timezone:             qv2DefaultTimezone,
		QuickSlashEnabled:    false,
		ExtraGroupSize:       10,
		ExpSimDedupEnabled:   false,
		ExpSimDedupThreshold: 0.85,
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
	out.QuickSlashEnabled = prefs.QuickSlashEnabled != nil && *prefs.QuickSlashEnabled
	out.ExtraGroupSize = qv2NormalizeExtraGroupSize(prefs.ExtraGroupSize)
	out.ExpSimDedupEnabled = prefs.ExpSimDedupEnabled != nil && *prefs.ExpSimDedupEnabled
	out.ExpSimDedupThreshold = qv2NormalizeSimDedupThreshold(prefs.ExpSimDedupThreshold)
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
	PlanID           string
	Name             string
	ScopeJSON        string
	QModesJSON       string
	TypeStrsJSON     string
	DailyNew         int
	DailyReview      int
	SkipTomorrow     int
	IsActive         int
	CreatedAt        int64
	UpdatedAt        int64
	ScheduleMode     string
	BatchSize        int
	ReviewInterleave string
	SubjectOrderJSON string
	DeadlineAt       int64
	PrevQuotaJSON    string

	// #8..#14: the quota mode, the batch target and the batch sequence it is counted by, the draw
	// order, the per-subject start points, the seven-day smart set and the back-pressure dismissal.
	//
	// #8..#14：配额模式、批次目标与它的计数序号、抽题顺序、按学科起始点、七日智能课表与反压关闭时刻。
	QuotaMode               string
	BatchTarget             int
	UnlimitedBatchSeq       int
	DrawMode                string
	StartPointsJSON         string
	WeeklySmartEnabled      int
	WeeklyWeightsJSON       string
	WeeklyQuotasJSON        string
	WeeklyManual            int
	BackpressureDismissedAt int64
	RampEnabled             int
	RampDays                int
	RampStartedAt           int64
	RampEndYmd              string
	RampDailyReviewCap      int
}

// qv2PlanCols is the one column list every plan read uses. Keeping it in one place is what stops
// a new column from being added to the writer and forgotten by a reader: a forgotten column reads
// back as its zero value and silently resets the reader's setting.
//
// qv2PlanCols 是每次读计划都用同一份列清单。把它放在一处，正是为了避免新列被加进写入方却被
// 某个读取方遗忘：被遗忘的列读回零值，静默重置读者的设置。
const qv2PlanCols = `plan_id, name, scope_json, q_modes_json, type_strs_json, daily_new, daily_review,
	        COALESCE(skip_tomorrow, 1), is_active, created_at, updated_at,
	        COALESCE(schedule_mode, 'balanced'), COALESCE(batch_size, 10),
	        COALESCE(review_interleave, 'grouped'), COALESCE(subject_order_json, '[]'),
	        COALESCE(deadline_at, 0), COALESCE(prev_quota_json, '{}'),
	        COALESCE(quota_mode, 'fixed'), COALESCE(batch_target, 0),
	        COALESCE(unlimited_batch_seq, 1), COALESCE(draw_mode, 'legacy'),
	        COALESCE(start_points_json, '{}'), COALESCE(weekly_smart_enabled, 0),
	        COALESCE(weekly_weights_json, '[1,1,1,1,1,1,1]'),
	        COALESCE(weekly_quotas_json, '[0,0,0,0,0,0,0]'), COALESCE(weekly_manual, 0),
	        COALESCE(backpressure_dismissed_at, 0),
	        COALESCE(ramp_enabled, 0), COALESCE(ramp_days, 0), COALESCE(ramp_started_at, 0),
	        COALESCE(ramp_end_ymd, ''), COALESCE(ramp_daily_review_cap, 0)`

// scan reads one plan row in qv2PlanCols order.
//
// scan 按 qv2PlanCols 的顺序读取一行计划。
func (r *qv2PlanRow) scan(sc qv2Scanner) error {
	return sc.Scan(&r.PlanID, &r.Name, &r.ScopeJSON, &r.QModesJSON, &r.TypeStrsJSON,
		&r.DailyNew, &r.DailyReview, &r.SkipTomorrow, &r.IsActive, &r.CreatedAt, &r.UpdatedAt,
		&r.ScheduleMode, &r.BatchSize, &r.ReviewInterleave, &r.SubjectOrderJSON,
		&r.DeadlineAt, &r.PrevQuotaJSON, &r.QuotaMode, &r.BatchTarget, &r.UnlimitedBatchSeq,
		&r.DrawMode, &r.StartPointsJSON, &r.WeeklySmartEnabled, &r.WeeklyWeightsJSON,
		&r.WeeklyQuotasJSON, &r.WeeklyManual, &r.BackpressureDismissedAt,
		&r.RampEnabled, &r.RampDays, &r.RampStartedAt, &r.RampEndYmd, &r.RampDailyReviewCap)
}

// qv2PlanScheduleMode folds anything stored or sent into the two supported modes.
//
// qv2PlanScheduleMode 把存储或传来的任何值收敛成两种受支持的模式。
func qv2PlanScheduleMode(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), qv2ScheduleModeCustom) {
		return qv2ScheduleModeCustom
	}
	return qv2ScheduleModeBalanced
}

// qv2PlanReviewInterleave folds anything stored or sent into the two supported review shapes.
//
// qv2PlanReviewInterleave 把存储或传来的任何值收敛成两种受支持的复习形态。
func qv2PlanReviewInterleave(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), qv2ReviewFullMix) {
		return qv2ReviewFullMix
	}
	return qv2ReviewGrouped
}

// qv2PlanBatchSize clamps a micro-batch to the supported 5..100 range, reading 0 (a plan written
// before the setting existed, or a client that never sent it) as the default 10.
//
// qv2PlanBatchSize 把微块夹到受支持的 5..100 范围，0（设置存在之前写的计划，或从未发过它的客户端）
// 读作默认值 10。
func qv2PlanBatchSize(n int) int {
	if n <= 0 {
		return qv2PlanDefaultBatchSize
	}
	return qv2ClampInt(n, 5, 100)
}

const (
	qv2ScheduleModeBalanced = "balanced"
	qv2ScheduleModeCustom   = "custom"
	qv2ReviewGrouped        = "grouped"
	qv2ReviewFullMix        = "full_mix"
	qv2PlanDefaultBatchSize = 10
)

// Quota modes (#9), draw modes (#10), and the four numbers the weekly/back-pressure rules are
// written against.
//
// 「固定 / 截止日 / 无限制」三种配额模式（#9）、抽题模式（#10），以及七日智能课表与反压规则所依据的
// 四个数字。
const (
	qv2QuotaModeFixed     = "fixed"
	qv2QuotaModeDeadline  = "deadline"
	qv2QuotaModeUnlimited = "unlimited"

	qv2DrawModeLegacy          = "legacy"
	qv2DrawModeOrder           = "order"
	qv2DrawModeReverse         = "reverse"
	qv2DrawModeOrderChapRand   = "order_chap_rand"
	qv2DrawModeReverseChapRand = "reverse_chap_rand"
	qv2DrawModeSubjectRand     = "subject_rand"

	// qv2DeadlineMaxRemDays bounds the "remaining days" divisor. A deadline ten years out would
	// otherwise divide the unlearned count by 3650 and hand out one question a day; a deadline
	// that has already passed is clamped to one day and the mode degrades to fixed (#9).
	//
	// qv2DeadlineMaxRemDays 限制「剩余天数」分母。一个十年后的截止日会把未学数除以 3650、每天只发一道题；
	// 已经过去的截止日夹到一天，模式降级按 fixed 执行（#9）。
	qv2DeadlineMaxRemDays = 500

	// qv2WeeklySmartMinDays is the cold-start gate of the seven-day smart schedule (#14): before
	// 21 distinct study days, "which weekday is heavier" is noise, not a measurement.
	//
	// qv2WeeklySmartMinDays 是七日智能课表（#14）的冷启动门：在 21 个不同学习日之前，「哪个星期几更重」
	// 是噪声而不是测量。
	qv2WeeklySmartMinDays = 21

	// qv2WeeklyWindowWeeks is how many weeks back the weekday statistics look. Eight weeks is long
	// enough to see a stable weekday pattern and short enough that a changed routine takes over.
	//
	// qv2WeeklyWindowWeeks 是星期几统计往回看的周数。八周足以看出稳定的星期几规律，又短到改了的作息能接管。
	qv2WeeklyWindowWeeks = 8

	// qv2WeeklyDayCapMinutes is the per-day ceiling of the minutes average: one marathon session
	// must not make its weekday look permanently heavy.
	//
	// qv2WeeklyDayCapMinutes 是单日平均分钟数的上限：一次马拉松式的自习不该让那个星期几永远显得很重。
	qv2WeeklyDayCapMinutes = 180.0

	// The #13 back-pressure thresholds: three consecutive complete study days below 80% of each
	// day's own quota, and a seven-day snooze once the reader dismisses the warning.
	//
	// #13 反压阈值：连续三个完整学习日低于当日自身配额的 80%，以及读者关闭提醒后的七天静默。
	qv2BackpressureRatio         = 0.8
	qv2BackpressureDays          = 3
	qv2BackpressureSnoozeSeconds = 7 * 24 * 60 * 60
)

// qv2PlanQuotaMode folds anything stored or sent into one of the three supported quota modes.
//
// The empty string and every unknown value read as "fixed", which is exactly what a plan written
// before this round meant — that is the whole point of the default.
//
// qv2PlanQuotaMode 把存储或传来的任何值收敛成三种受支持的配额模式之一。
//
// 空串与任何未知值都读作 "fixed"，正是本轮之前写入的计划本来就表示的含义——这就是这个默认值的全部意义。
func qv2PlanQuotaMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case qv2QuotaModeDeadline:
		return qv2QuotaModeDeadline
	case qv2QuotaModeUnlimited:
		return qv2QuotaModeUnlimited
	}
	return qv2QuotaModeFixed
}

// qv2PlanDrawMode folds anything stored or sent into one of the six supported draw orders.
//
// qv2PlanDrawMode 把存储或传来的任何值收敛成六种受支持的抽题顺序之一。
func qv2PlanDrawMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case qv2DrawModeOrder:
		return qv2DrawModeOrder
	case qv2DrawModeReverse:
		return qv2DrawModeReverse
	case qv2DrawModeOrderChapRand:
		return qv2DrawModeOrderChapRand
	case qv2DrawModeReverseChapRand:
		return qv2DrawModeReverseChapRand
	case qv2DrawModeSubjectRand:
		return qv2DrawModeSubjectRand
	}
	return qv2DrawModeLegacy
}

// qv2DrawDirection reports whether a draw mode walks the reading order backwards.
//
// qv2DrawDirection 报告一个抽题模式是否沿阅读顺序反向走。
func qv2DrawDirection(mode string) string {
	switch qv2PlanDrawMode(mode) {
	case qv2DrawModeReverse, qv2DrawModeReverseChapRand:
		return "desc"
	}
	return "asc"
}

// qv2DrawUsesStartPoint reports whether a mode honours a starting question. Only order and reverse
// do: a random order has no "before" to align on, and pretending otherwise would silently ignore a
// point the reader believes they set (#10).
//
// qv2DrawUsesStartPoint 报告一个模式是否采纳起始题。只有 order 与 reverse 采纳：随机顺序没有可对齐的
// 「之前」，假装采纳会静默忽略读者以为自己设好的点（#10）。
func qv2DrawUsesStartPoint(mode string) bool {
	switch qv2PlanDrawMode(mode) {
	case qv2DrawModeOrder, qv2DrawModeReverse:
		return true
	}
	return false
}

// qv2ParseStartPoints decodes the per-subject start points (#10). A hand-edited or absent column
// reads as an empty map rather than failing the plan list.
//
// qv2ParseStartPoints 解出按学科的起始点（#10）。手工改过的或缺失的列读作空映射，而不是让计划列表崩掉。
func qv2ParseStartPoints(raw string) map[string]string {
	out := map[string]string{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	if out == nil {
		out = map[string]string{}
	}
	return out
}

// qv2ParseWeeklyWeights decodes the seven weekday weights (#14), always returning exactly seven
// positive entries: a malformed or partial column falls back to the even split, because a weight
// vector that is short by one day would silently drop that weekday's quota.
//
// qv2ParseWeeklyWeights 解出七个星期几的权重（#14），永远返回正好七个正数项：损坏或不完整的列回退到
// 均分，因为少一天的权重向量会静默吞掉那个星期几的配额。
func qv2ParseWeeklyWeights(raw string) []float64 {
	out := make([]float64, 7)
	for i := range out {
		out[i] = 1
	}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	var parsed []float64
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil || len(parsed) != 7 {
		return out
	}
	for i, v := range parsed {
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			return out
		}
		out[i] = v
	}
	return qv2NormalizeWeeklyWeights(out)
}

// qv2ParseWeeklyQuotas decodes the seven weekday quotas (#14). Zero means "not set", which is why
// an absent column reads as seven zeros instead of seven ones.
//
// qv2ParseWeeklyQuotas 解出七个星期几的配额（#14）。零表示「未设置」，因此缺失的列读作七个零而不是七个一。
func qv2ParseWeeklyQuotas(raw string) []int {
	out := make([]int, 7)
	if strings.TrimSpace(raw) == "" {
		return out
	}
	var parsed []int
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil || len(parsed) != 7 {
		return out
	}
	for i, v := range parsed {
		out[i] = max(0, v)
	}
	return out
}

// qv2NormalizeWeeklyWeights scales seven weights so they sum to exactly 7.0 (#14).
//
// The invariant is what makes "today's quota = base quota × today's weight" leave the weekly total
// unchanged: a heavier Monday is paid for by a lighter Tuesday, never by studying more in total.
// A degenerate vector (all zero, NaN) falls back to the even split rather than dividing by zero.
//
// qv2NormalizeWeeklyWeights 把七个权重缩放到总和恰为 7.0（#14）。
//
// 这个不变量正是让「今日配额 = 基础配额 × 今日权重」保持每周总量不变的东西：更重的周一由更轻的周二
// 付账，而不是靠总体多学。退化的向量（全零、NaN）回退到均分，而不是除以零。
func qv2NormalizeWeeklyWeights(in []float64) []float64 {
	out := make([]float64, 7)
	sum := 0.0
	valid := len(in) == 7
	for i := 0; i < 7 && valid; i++ {
		v := in[i]
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			valid = false
			break
		}
		out[i] = v
		sum += v
	}
	if !valid || sum <= 0 {
		for i := range out {
			out[i] = 1
		}
		return out
	}
	for i := range out {
		out[i] = out[i] * 7.0 / sum
	}
	return out
}

// qv2WeeklyWeightsFromQuotas derives the normalised weight vector from seven quotas (#14).
//
// This is the rule that keeps a hand-edited weekly schedule self-consistent: when the reader sets
// the numbers they actually want to do, the weights behind them are recomputed from those numbers
// instead of being left at whatever an earlier request happened to send.
//
// qv2WeeklyWeightsFromQuotas 由七个配额反推归一化的权重向量（#14）。
//
// 这条规则使手工编辑的周课表保持自洽：当读者设定了他们真正想做的数字时，背后的权重由这些数字重算，
// 而不是停在某个更早的请求恰好发来的值上。
func qv2WeeklyWeightsFromQuotas(quotas []int) []float64 {
	weights := make([]float64, 7)
	for i := 0; i < 7 && i < len(quotas); i++ {
		weights[i] = float64(max(0, quotas[i]))
	}
	return qv2NormalizeWeeklyWeights(weights)
}

// qv2WeeklyQuotasFromWeights renders the weekday quotas a base quota implies (#14).
//
// qv2WeeklyQuotasFromWeights 把一份基础配额按权重渲染成每天的配额（#14）。
func qv2WeeklyQuotasFromWeights(weights []float64, base int) []int {
	out := make([]int, 7)
	for i := 0; i < 7; i++ {
		w := 1.0
		if i < len(weights) && weights[i] > 0 {
			w = weights[i]
		}
		out[i] = max(0, int(math.Round(float64(max(0, base))*w)))
	}
	return out
}

// qv2PlanDTO converts the stored row to the wire form, parsing the JSON columns defensively: a
// hand-edited database must not break the plan list.
//
// qv2PlanDTO 把存储行转成传输形态，防御性解析 JSON 列：手工改过的数据库不该让计划列表崩掉。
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
		ScheduleMode:             qv2PlanScheduleMode(r.ScheduleMode),
		BatchSize:                qv2PlanBatchSize(r.BatchSize),
		ReviewInterleave:         qv2PlanReviewInterleave(r.ReviewInterleave),
		SubjectOrder:             []string{},
		DeadlineAt:               max(0, r.DeadlineAt),
		QuotaMode:                qv2PlanQuotaMode(r.QuotaMode),
		BatchTarget:              max(0, r.BatchTarget),
		UnlimitedBatchSeq:        max(1, r.UnlimitedBatchSeq),
		DrawMode:                 qv2PlanDrawMode(r.DrawMode),
		StartPoints:              qv2ParseStartPoints(r.StartPointsJSON),
		WeeklySmartEnabled:       r.WeeklySmartEnabled != 0,
		WeeklyWeights:            qv2ParseWeeklyWeights(r.WeeklyWeightsJSON),
		WeeklyQuotas:             qv2ParseWeeklyQuotas(r.WeeklyQuotasJSON),
		WeeklyManual:             r.WeeklyManual != 0,
		BackpressureDismissedAt:  max(0, r.BackpressureDismissedAt),
		RampEnabled:              r.RampEnabled != 0,
		RampDays:                 max(0, r.RampDays),
		RampEndYmd:               strings.TrimSpace(r.RampEndYmd),
		RampDailyReviewCap:       max(0, r.RampDailyReviewCap),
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
	if strings.TrimSpace(r.SubjectOrderJSON) != "" {
		_ = json.Unmarshal([]byte(r.SubjectOrderJSON), &out.SubjectOrder)
	}
	if out.SubjectOrder == nil {
		out.SubjectOrder = []string{}
	}
	if strings.TrimSpace(r.PrevQuotaJSON) != "" && r.PrevQuotaJSON != "{}" {
		var snap dto.QuizPlanQuotaSnapshotDTO
		if err := json.Unmarshal([]byte(r.PrevQuotaJSON), &snap); err == nil && snap.SavedAt > 0 {
			out.PrevQuota = &snap
		}
	}
	return out
}

// qv2LoadPlanRows reads every plan of a profile, active first and then newest, which is the
// order the plan switcher shows.
//
// qv2LoadPlanRows 读取一个档案的全部计划，当前计划在前、其余按新到旧，正是计划切换器的展示顺序。
func (s *QuizV2Service) qv2LoadPlanRows(ctx context.Context, profileID string) ([]qv2PlanRow, error) {
	db, err := s.readDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx,
		`SELECT `+qv2PlanCols+`
		   FROM quiz_plans WHERE profile_id = ?
		  ORDER BY is_active DESC, updated_at DESC, plan_id`, profileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]qv2PlanRow, 0, 8)
	for rows.Next() {
		var r qv2PlanRow
		if err := r.scan(rows); err != nil {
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
	db, err := s.readDB()
	if err != nil {
		return nil, err
	}
	return qv2LoadPlanRowWith(ctx, db, profileID, planID)
}

func qv2LoadPlanRowWith(ctx context.Context, q qv2QueryExecer, profileID, planID string) (*qv2PlanRow, error) {
	planID = strings.TrimSpace(planID)
	if planID == "" {
		return nil, nil
	}
	var r qv2PlanRow
	err := r.scan(q.QueryRowContext(ctx,
		`SELECT `+qv2PlanCols+`
		   FROM quiz_plans WHERE profile_id = ? AND plan_id = ?`, profileID, planID))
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
	db, err := s.readDB()
	if err != nil {
		return false
	}
	var row *qv2PlanRow
	if strings.TrimSpace(planID) != "" {
		if r, rerr := qv2LoadPlanRowWith(ctx, db, profileID, planID); rerr == nil {
			row = r
		}
	}
	return qv2PlanSkipTomorrowWithRow(ctx, db, profileID, planID, row)
}

func qv2PlanSkipTomorrowWithRow(ctx context.Context, q qv2QueryExecer, profileID, planID string, row *qv2PlanRow) bool {
	if strings.TrimSpace(planID) != "" && row != nil {
		return row.SkipTomorrow != 0
	}
	var skip int
	if err := q.QueryRowContext(ctx,
		`SELECT COALESCE(skip_tomorrow, 1) FROM quiz_plans WHERE profile_id = ? AND is_active = 1 LIMIT 1`,
		profileID).Scan(&skip); err != nil {
		return false
	}
	return skip != 0
}

// qv2ScopeFacts is the taxonomy of one question: exactly the columns a plan scope is expressed in.
//
// qv2ScopeFacts 是一道题的分类信息：正是计划范围所表达的那些列。
type qv2ScopeFacts struct {
	BankKey     string
	SubjectID   string
	SubjectName string
	ChapterID   string
	ChapterName string
	QMode       int
	TypeStr     string
	GroupKey    string
}

// qv2ScopeMatcher is the Go-side twin of qv2ApplyScope + qv2ApplyModes.
//
// The SQL filter can only be evaluated by the database, which means knowing whether a question is
// in scope costs a row read. A plan's counters need that answer for the few hundred questions the
// reader has actually touched, not for the million in the bank, so the same scope is compiled once
// into a predicate and applied to the reader's own ids. The two paths must agree exactly: the
// matcher mirrors the union of the four scope terms and the ANDed mode filter, including the
// "a node that owns no chapter matches nothing" case.
//
// qv2ScopeMatcher 是 qv2ApplyScope + qv2ApplyModes 的 Go 侧孪生体。
//
// SQL 筛选只能由数据库求值，这意味着「一道题是否在范围内」的答案要读一行才能得到。计划的计数
// 需要这个答案的是读者真正碰过的那几百道题，而不是库里的百万道，因此同一个范围被编译一次成
// 谓词，再施加到读者自己的 id 上。两条路径必须完全一致：匹配器镜像四个范围项的并集与被 AND
// 起来的题型筛选，包括「不拥有任何章节的节点匹配不到东西」这一情形。
type qv2ScopeMatcher struct {
	banks         map[string]struct{}
	bankChapters  map[string]map[string]struct{}
	looseSubjects map[string]struct{}
	looseChapters map[string]struct{}
	qModes        map[int]struct{}
	typeStrs      map[string]struct{}
	open          bool // no scope term at all: the whole bank
}

// qv2NewScopeMatcher compiles a plan scope into a predicate.
//
// qv2NewScopeMatcher 把一个计划范围编译成谓词。
func qv2NewScopeMatcher(scope dto.QuizPlanScope, qModes []int, typeStrs []string, idx *qv2NodeIndex) *qv2ScopeMatcher {
	m := &qv2ScopeMatcher{
		banks:         make(map[string]struct{}, 2),
		bankChapters:  make(map[string]map[string]struct{}, 2),
		looseSubjects: make(map[string]struct{}, 2),
		looseChapters: make(map[string]struct{}, 2),
		qModes:        make(map[int]struct{}, len(qModes)),
		typeStrs:      make(map[string]struct{}, len(typeStrs)),
	}
	for _, bank := range qv2TrimList(scope.Banks) {
		m.banks[bank] = struct{}{}
	}
	subjects := qv2TrimList(scope.Subjects)
	chapters := qv2TrimList(scope.Chapters)
	for _, id := range append(append([]string{}, subjects...), chapters...) {
		n := idx.node(id)
		if n == nil {
			continue
		}
		set, ok := m.bankChapters[n.BankKey]
		if !ok {
			set = make(map[string]struct{}, len(n.Chapters))
			m.bankChapters[n.BankKey] = set
		}
		for _, chapter := range n.Chapters {
			set[chapter] = struct{}{}
		}
	}
	for _, value := range qv2ScopeIDs(idx.unresolved(subjects)) {
		m.looseSubjects[value] = struct{}{}
	}
	for _, value := range qv2ScopeIDs(idx.unresolved(chapters)) {
		m.looseChapters[value] = struct{}{}
	}
	for _, mode := range qModes {
		m.qModes[mode] = struct{}{}
	}
	for _, ts := range qv2TrimList(typeStrs) {
		m.typeStrs[ts] = struct{}{}
	}
	m.open = len(m.banks) == 0 && len(m.bankChapters) == 0 &&
		len(m.looseSubjects) == 0 && len(m.looseChapters) == 0
	return m
}

// matches reports whether one question falls inside the scope.
//
// matches 报告一道题是否落在范围内。
func (m *qv2ScopeMatcher) matches(f qv2ScopeFacts) bool {
	if m == nil {
		return true
	}
	if len(m.qModes) > 0 {
		if _, ok := m.qModes[f.QMode]; !ok {
			return false
		}
	}
	if len(m.typeStrs) > 0 {
		if _, ok := m.typeStrs[f.TypeStr]; !ok {
			return false
		}
	}
	if m.open {
		return true
	}
	if _, ok := m.banks[f.BankKey]; ok {
		return true
	}
	if set, ok := m.bankChapters[f.BankKey]; ok {
		if _, hit := set[f.ChapterID]; hit {
			return true
		}
	}
	if _, ok := m.looseSubjects[f.SubjectID]; ok {
		return true
	}
	if _, ok := m.looseSubjects[f.SubjectName]; ok {
		return true
	}
	if _, ok := m.looseChapters[f.ChapterID]; ok {
		return true
	}
	if _, ok := m.looseChapters[f.ChapterName]; ok {
		return true
	}
	return false
}

// qv2LoadScopeFacts reads the taxonomy of the given qids. Only the eight narrow columns are read:
// a reader with twenty thousand answered questions must not pull twenty thousand question bodies
// on every plan read.
//
// qv2LoadScopeFacts 读取给定 qid 的分类信息。只读那八个窄列：一个作答了两万道题的读者不该在
// 每次读计划时拉回两万道题的题体。
func qv2LoadScopeFacts(ctx context.Context, db *sql.DB, qids []string) (map[string]qv2ScopeFacts, error) {
	out := make(map[string]qv2ScopeFacts, len(qids))
	for _, chunk := range qv2Chunks(qids, qv2ChunkSize) {
		q := `SELECT qid, COALESCE(bank_key, ''), COALESCE(subject_id, ''),
		             COALESCE(subject_name, ''), COALESCE(chapter_id, ''),
		             COALESCE(chapter_name, ''), COALESCE(q_mode, 0), COALESCE(type_str, ''),
		             COALESCE(group_key, '')
		        FROM quiz_questions WHERE qid IN ` + qv2In(len(chunk))
		rows, err := db.QueryContext(ctx, q, qv2AnyStrings(chunk)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var qid string
			var f qv2ScopeFacts
			if err := rows.Scan(&qid, &f.BankKey, &f.SubjectID, &f.SubjectName, &f.ChapterID,
				&f.ChapterName, &f.QMode, &f.TypeStr, &f.GroupKey); err != nil {
				rows.Close()
				return nil, err
			}
			out[qid] = f
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

// qv2PlanScope is one plan's scope resolved once per request: the SQL filter, the exact number of
// questions it covers, and the Go-side predicate the reader's own ids are tested against.
//
// qv2PlanScope 是一个计划的范围，每请求解析一次：SQL 筛选、它精确覆盖的题数，以及用来测试
// 读者自己的 id 的 Go 侧谓词。
type qv2PlanScope struct {
	where   *qv2Where
	matcher *qv2ScopeMatcher
	total   int
}

// qv2ResolvePlanScope turns a plan into its filter and its cardinality. The count is a pure
// aggregate over the covering index, so it costs index pages rather than question bodies, and it
// has no upper bound: a scope of a million questions counts a million instead of silently
// stopping at the old 300k candidate cap.
//
// qv2ResolvePlanScope 把一个计划变成它的筛选与基数。计数是对覆盖索引的纯聚合，因此花的是索引页
// 而不是题体，而且它没有上限：百万题的范围就数一百万，而不是悄悄停在旧的 30 万候选上限。
func qv2ResolvePlanScope(ctx context.Context, banks *qv2Banks, idx *qv2NodeIndex, plan dto.QuizPlanDTO) (*qv2PlanScope, error) {
	w := &qv2Where{}
	qv2ApplyScope(w, "", plan.Scope, idx)
	qv2ApplyModes(w, plan.QModes, plan.TypeStrs)
	out := &qv2PlanScope{
		where:   w,
		matcher: qv2NewScopeMatcher(plan.Scope, plan.QModes, plan.TypeStrs, idx),
	}
	total, err := banks.count(ctx, w)
	if err != nil {
		return nil, err
	}
	out.total = total
	return out, nil
}

// qv2ScopeUsage is what the reader has already done inside one plan scope, computed by walking the
// reader's own rows (M of them) instead of the scope's questions (N of them).
//
// CardsBySubject is what M9 needs to turn a static per-subject total into a remaining count, and
// Due is the whole backlog the review queue is cut from.
//
// qv2ScopeUsage 是读者在一个计划范围内已经做完的事，靠遍历读者自己的行（M 条）而不是范围的题
// （N 道）算出。
//
// CardsBySubject 是 M9 把一个静态的按学科总数变成剩余数所需的东西，Due 是复习队列被截取的那份
// 完整积压。
type qv2ScopeUsage struct {
	Learned        int
	Cards          int
	DupCount       int
	CardsBySubject map[qv2SubjectKey]int
	Due            []string
	Facts          map[string]qv2ScopeFacts
	// Quota is today's resolved allowance (#8/#9/#14), computed once here so the queue and the
	// counters cannot disagree about what today's number is.
	//
	// Quota 是今日解析出来的配额（#8/#9/#14），在这里只算一次，使队列与计数不会对「今天的数字是多少」产生分歧。
	Quota qv2DailyQuota
}

// qv2ScopeUsage walks the union of the reader's states and cards, keeps the ones the matcher puts
// inside the scope, and counts them. Every question the reader never touched contributes nothing
// to any of these counters, so this is exactly equivalent to scanning the scope and is O(M).
//
// qv2ScopeUsage 遍历读者状态与卡片的并集，留下匹配器判定在范围内的那些并计数。读者从未碰过的题
// 对任何计数都贡献零，因此这与扫一遍范围完全等价，而复杂度是 O(M)。
func (s *QuizV2Service) qv2ScopeUsage(ctx context.Context, banks *qv2Banks, scope *qv2PlanScope,
	snap *qv2UserSnapshot) (*qv2ScopeUsage, error) {
	qids := qv2SnapshotScopeQIDs(snap)
	if len(qids) == 0 {
		return &qv2ScopeUsage{
			CardsBySubject: make(map[qv2SubjectKey]int, 8),
			Facts:          make(map[string]qv2ScopeFacts, len(snap.states)),
		}, nil
	}
	facts, err := banks.scopeFacts(ctx, qids)
	if err != nil {
		return nil, err
	}
	return s.qv2ScopeUsageWithFacts(ctx, scope, snap, qids, facts)
}

// qv2SnapshotScopeQIDs 返回快照中状态与卡片并集的题目 id。
func qv2SnapshotScopeQIDs(snap *qv2UserSnapshot) []string {
	qids := make([]string, 0, len(snap.states)+len(snap.cards))
	seen := make(map[string]struct{}, len(snap.states)+len(snap.cards))
	for qid := range snap.states {
		seen[qid] = struct{}{}
		qids = append(qids, qid)
	}
	for qid := range snap.cards {
		if _, dup := seen[qid]; dup {
			continue
		}
		seen[qid] = struct{}{}
		qids = append(qids, qid)
	}
	return qids
}

// qv2ScopeUsageWithFacts 复用预加载的题目分类快照，避免多计划列表逐计划重复查询。
func (s *QuizV2Service) qv2ScopeUsageWithFacts(ctx context.Context, scope *qv2PlanScope,
	snap *qv2UserSnapshot, qids []string, facts map[string]qv2ScopeFacts) (*qv2ScopeUsage, error) {
	out := &qv2ScopeUsage{
		CardsBySubject: make(map[qv2SubjectKey]int, 8),
		Facts:          make(map[string]qv2ScopeFacts, len(snap.states)),
	}
	if len(qids) == 0 {
		return out, nil
	}
	for _, qid := range qids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f, ok := facts[qid]
		if !ok || !scope.matcher.matches(f) {
			continue
		}
		// is_dup == 1 is excluded symmetrically from every counter (cards, learned, due,
		// mastered) and counted once in DupCount so TotalInScope can subtract it.
		//
		// is_dup == 1 从每个计数（卡片、已学、到期、掌握）对称排除，并在 DupCount 中计一次，
		// 使 TotalInScope 可以扣减它。
		if _, isDup := snap.dups[qid]; isDup {
			out.DupCount++
			continue
		}
		out.Facts[qid] = f
		if st, ok := snap.states[qid]; ok && st.Attempts > 0 {
			out.Learned++
		}
		if _, ok := snap.cards[qid]; ok {
			out.Cards++
			out.CardsBySubject[qv2SubjectKey{Bank: f.BankKey, Subject: f.SubjectID}]++
		}
		if _, ok := snap.due[qid]; ok {
			out.Due = append(out.Due, qid)
		}
	}
	return out, nil
}

// qv2TodayLog reads today's counters for one plan using the given study-day refreshHour and the
// profile's own timezone, so the "today" the reader sees and the "today" the queue counts are the
// same day (M8).
//
// qv2TodayLog 按指定学习日刷新小时与账号自己的时区读取一个计划今日的计数，使读者看到的「今天」
// 与队列统计的「今天」是同一天（M8）。
func (s *QuizV2Service) qv2TodayLog(ctx context.Context, profileID, planID string, now int64, refreshHour int, tz string) (newDone, reviewDone, correctDone, wrongDone int, err error) {
	db, err := s.readDB()
	if err != nil {
		return 0, 0, 0, 0, err
	}
	dayYmd, _, _ := qv2StudyDayBoundsInTZ(now, refreshHour, tz)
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

// qv2PlanComputeEnv 是计划列表/队列/分析在一次请求内共享的只读快照与预计算结果，
// 把 profile 级日统计、调度偏好、今日计划日志与快照 qid 集合提到循环外只计算一次。
type qv2PlanComputeEnv struct {
	prefs              qv2SchedulePrefs
	now                int64
	dayYmd             string
	dayStart           int64
	nextRefresh        int64
	qids               []string
	facts              map[string]qv2ScopeFacts
	profileTodayUnique int
	profileTodayDone   int
	todayLogs          map[string]qv2DailyLogRow
	planTodayUnique    map[string]int
	planTodayDone      map[string]int
}

// qv2BuildPlanComputeEnv 一次性读取本请求共享的 profile 级数据。
func (s *QuizV2Service) qv2BuildPlanComputeEnv(ctx context.Context, profileID string,
	snap *qv2UserSnapshot) (*qv2PlanComputeEnv, error) {
	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	now := time.Now().Unix()
	dayYmd, dayStart, nextRefresh := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)
	env := &qv2PlanComputeEnv{
		prefs:           prefs,
		now:             now,
		dayYmd:          dayYmd,
		dayStart:        dayStart,
		nextRefresh:     nextRefresh,
		qids:            qv2SnapshotScopeQIDs(snap),
		todayLogs:       make(map[string]qv2DailyLogRow, 8),
		planTodayUnique: make(map[string]int, 8),
		planTodayDone:   make(map[string]int, 8),
	}
	db, err := s.readDB()
	if err != nil {
		return nil, err
	}
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT qid), COUNT(*) FROM quiz_review_log
		   WHERE profile_id = ? AND retracted = 0 AND at >= ? AND at < ?`,
		profileID, dayStart, nextRefresh).Scan(&env.profileTodayUnique, &env.profileTodayDone); err != nil {
		s.logger.Warn("quiz v2: profile daily count failed",
			zap.String("profile", profileID), zap.Error(err))
	}
	planRows, err := db.QueryContext(ctx,
		`SELECT COALESCE(plan_id, ''), COUNT(DISTINCT qid), COUNT(*)
		   FROM quiz_review_log
		  WHERE profile_id = ? AND retracted = 0 AND at >= ? AND at < ? AND COALESCE(plan_id, '') != ''
		  GROUP BY plan_id`,
		profileID, dayStart, nextRefresh)
	if err != nil {
		s.logger.Warn("quiz v2: plan daily count failed", zap.String("profile", profileID), zap.Error(err))
	} else {
		for planRows.Next() {
			var planID string
			var unique, total int
			if err := planRows.Scan(&planID, &unique, &total); err != nil {
				s.logger.Warn("quiz v2: plan daily count scan failed", zap.String("profile", profileID), zap.Error(err))
				break
			}
			env.planTodayUnique[planID] = unique
			env.planTodayDone[planID] = total
		}
		if err := planRows.Err(); err != nil {
			s.logger.Warn("quiz v2: plan daily count failed", zap.String("profile", profileID), zap.Error(err))
		}
		planRows.Close()
	}
	todayRows, err := db.QueryContext(ctx,
		`SELECT plan_id, COALESCE(new_done, 0), COALESCE(review_done, 0),
		        COALESCE(correct_done, 0), COALESCE(wrong_done, 0)
		   FROM quiz_plan_daily_logs WHERE profile_id = ? AND day_ymd = ?`,
		profileID, dayYmd)
	if err != nil {
		return nil, err
	}
	for todayRows.Next() {
		var planID string
		var l qv2DailyLogRow
		if err := todayRows.Scan(&planID, &l.NewDone, &l.ReviewDone, &l.CorrectDone, &l.WrongDone); err != nil {
			todayRows.Close()
			return nil, err
		}
		env.todayLogs[planID] = l
	}
	if err := todayRows.Err(); err != nil {
		todayRows.Close()
		return nil, err
	}
	todayRows.Close()
	return env, nil
}

// qv2CloneSnapshotForMutation 浅拷贝快照的 due/cardMap 映射，使 deferOverflow 的原地修改
// 绝不污染缓存中的共享快照。
func qv2CloneSnapshotForMutation(snap *qv2UserSnapshot) *qv2UserSnapshot {
	if snap == nil {
		return nil
	}
	cp := *snap
	cp.due = make(map[string]int64, len(snap.due))
	for k, v := range snap.due {
		cp.due[k] = v
	}
	cp.cardMap = make(map[string]FSRSCard, len(snap.cardMap))
	for k, v := range snap.cardMap {
		cp.cardMap[k] = v
	}
	return &cp
}

// qv2CardRetention is the retrievability the scheduler would predict right now. It must be the
// same curve the scheduler itself used: FSRS-5 cards read the power law, and only the v1 cards
// that predate them still read the old 0.9^(t/S) exponential.
//
// qv2CardRetention 是调度器此刻会预测的可提取度。它必须是调度器自己用的那条曲线：FSRS-5 卡片
// 读幂函数，只有先于它的 v1 卡片仍读旧的 0.9^(t/S) 指数。
func qv2CardRetention(card FSRSCard, now int64) float64 {
	if card.LastReviewAt <= 0 {
		return 0
	}
	elapsedDays := float64(now-card.LastReviewAt) / float64(fsrsDaySeconds)
	if elapsedDays < 0 {
		elapsedDays = 0
	}
	if card.AlgoVer >= 2 {
		return fsrs5R(elapsedDays, card.Stability)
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
	db, err := s.writeDB()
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
	s.bumpProfileVersion(profileID)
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
	banks, idx, err := s.qv2BanksFor(ctx, profileID)
	if err != nil {
		return row.qv2PlanDTO(), err
	}
	return s.qv2PlanStatsWithBanks(ctx, profileID, row, snap, banks, idx, nil, deferOverflow)
}

// qv2PlanStatsWithBanks 复用已解析的题库、目录索引与预加载分类快照计算计划统计。
func (s *QuizV2Service) qv2PlanStatsWithBanks(ctx context.Context, profileID string, row qv2PlanRow,
	snap *qv2UserSnapshot, banks *qv2Banks, idx *qv2NodeIndex, facts map[string]qv2ScopeFacts,
	deferOverflow bool) (dto.QuizPlanDTO, error) {
	env, err := s.qv2BuildPlanComputeEnv(ctx, profileID, snap)
	if err != nil {
		return row.qv2PlanDTO(), err
	}
	env.facts = facts
	return s.qv2PlanStatsWithBanksEnv(ctx, profileID, row, snap, banks, idx, env, deferOverflow)
}

// qv2PlanStatsWithBanksEnv 复用已构建的请求级环境计算单个计划统计。
func (s *QuizV2Service) qv2PlanStatsWithBanksEnv(ctx context.Context, profileID string, row qv2PlanRow,
	snap *qv2UserSnapshot, banks *qv2Banks, idx *qv2NodeIndex, env *qv2PlanComputeEnv,
	deferOverflow bool) (dto.QuizPlanDTO, error) {
	scope, err := qv2ResolvePlanScope(ctx, banks, idx, row.qv2PlanDTO())
	if err != nil {
		return row.qv2PlanDTO(), err
	}
	out, _, err := s.qv2PlanProgressWithEnv(ctx, banks, profileID, row, snap, scope, env, deferOverflow)
	return out, err
}

// qv2PlanProgress fills in a plan's counters and hands back the reader's side of the scope: the
// due pile already cut to today's quota, and the per-subject card counts M9 weights its schedule
// with. One call answers both questions, so GetPlanQueueByKind never scans the same scope twice.
//
// The unlearned count is a subtraction rather than a count: TotalInScope comes from one aggregate
// over the covering index, and the cards inside it come from the reader's own rows. A plan that
// covers a million questions therefore costs one COUNT(*) plus O(answered), not a million-row
// qid slice.
//
// qv2PlanProgress 填充一个计划的计数，并交回读者在范围内的那一侧：已经截到今日配额的到期堆，
// 以及 M9 用来给调度加权的按学科卡片数。一次调用同时回答两个问题，因此 GetPlanQueueByKind 绝不
// 会把同一个范围扫两遍。
//
// 未学数是减法而不是计数：TotalInScope 来自对覆盖索引的一次聚合，它里面的卡片来自读者自己的行。
// 因此一个覆盖百万题的计划只需一次 COUNT(*) 加 O(已作答)，而不是一个百万行的 qid 切片。
func (s *QuizV2Service) qv2PlanProgress(ctx context.Context, banks *qv2Banks, profileID string,
	row qv2PlanRow, snap *qv2UserSnapshot, scope *qv2PlanScope,
	deferOverflow bool) (dto.QuizPlanDTO, *qv2ScopeUsage, error) {
	env, err := s.qv2BuildPlanComputeEnv(ctx, profileID, snap)
	if err != nil {
		return row.qv2PlanDTO(), nil, err
	}
	return s.qv2PlanProgressWithEnv(ctx, banks, profileID, row, snap, scope, env, deferOverflow)
}

// qv2PlanProgressWithFacts 在已有预加载分类快照时复用之，避免列表场景重复全量查询。
func (s *QuizV2Service) qv2PlanProgressWithFacts(ctx context.Context, banks *qv2Banks, profileID string,
	row qv2PlanRow, snap *qv2UserSnapshot, scope *qv2PlanScope, facts map[string]qv2ScopeFacts,
	deferOverflow bool) (dto.QuizPlanDTO, *qv2ScopeUsage, error) {
	env, err := s.qv2BuildPlanComputeEnv(ctx, profileID, snap)
	if err != nil {
		return row.qv2PlanDTO(), nil, err
	}
	env.facts = facts
	return s.qv2PlanProgressWithEnv(ctx, banks, profileID, row, snap, scope, env, deferOverflow)
}

// qv2PlanProgressWithEnv 使用请求级预计算环境填充计划计数与范围使用量。
func (s *QuizV2Service) qv2PlanProgressWithEnv(ctx context.Context, banks *qv2Banks, profileID string,
	row qv2PlanRow, snap *qv2UserSnapshot, scope *qv2PlanScope, env *qv2PlanComputeEnv,
	deferOverflow bool) (dto.QuizPlanDTO, *qv2ScopeUsage, error) {
	if env == nil {
		var err error
		env, err = s.qv2BuildPlanComputeEnv(ctx, profileID, snap)
		if err != nil {
			return row.qv2PlanDTO(), nil, err
		}
	}
	if deferOverflow {
		snap = qv2CloneSnapshotForMutation(snap)
	}
	out := row.qv2PlanDTO()
	out.TotalInScope = max(0, scope.total)

	facts := env.facts
	if facts == nil {
		var ferr error
		facts, ferr = banks.scopeFacts(ctx, env.qids)
		if ferr != nil {
			return out, nil, ferr
		}
		env.facts = facts
	}
	usage, err := s.qv2ScopeUsageWithFacts(ctx, scope, snap, env.qids, facts)
	if err != nil {
		return out, nil, err
	}
	out.DupCount = usage.DupCount
	out.TotalInScope = max(0, scope.total-usage.DupCount)
	out.LearnedCount = usage.Learned
	out.LearnedInScope = usage.Learned
	unlearned := max(0, out.TotalInScope-usage.Cards)
	out.Unlearned = unlearned

	prefs := env.prefs
	now := env.now
	// RampEnabled is computed dynamically so an expired ramp never permanently suppresses #13.
	//
	// RampEnabled 动态计算，避免过期的缓坡永久压制 #13。
	out.RampEnabled = row.RampEnabled != 0 && out.RampEndYmd != "" && env.dayYmd <= out.RampEndYmd

	today := env.todayLogs[row.PlanID]
	out.TodayNewDone = today.NewDone
	out.TodayReviewDone = today.ReviewDone
	out.TodayCorrect = today.CorrectDone
	out.TodayWrong = today.WrongDone

	// #8/#9/#14: today's allowance is resolved once and handed to the queue through usage.Quota.
	//
	// #8/#9/#14：今日配额只解析一次，并通过 usage.Quota 交给队列。
	quota, err := s.qv2ResolveDailyQuota(ctx, profileID, out, out.TotalInScope, unlearned, now,
		env.nextRefresh, prefs.RefreshHour, prefs.Timezone)
	if err != nil {
		return out, nil, err
	}
	usage.Quota = quota
	out.DeadlineExpired = quota.DeadlineExpired
	out.BatchDone = quota.BatchDone
	if quota.BatchTarget > 0 {
		out.BatchTarget = quota.BatchTarget
	}
	// #8: the unlimited batch is complete when its target is met (or the pool ran dry) and no card
	// of this batch is still in its same-day flashback loop.
	//
	// #8：当目标达成（或范围取尽）且本批次没有卡片仍在当日回闪循环中时，无限制批次判为完结。
	if quota.UnlimitedNew && quota.BatchTarget > 0 {
		out.PoolExhausted = unlearned == 0
		active, aerr := s.qv2BatchFlashbacksActive(ctx, profileID, row.PlanID, quota.BatchSeq)
		if aerr == nil {
			out.BatchComplete = (quota.BatchDone >= quota.BatchTarget || out.PoolExhausted) && !active
		}
	}
	// #15: the de-duplicated daily counters, mounted on every plan view as well as on the answer
	// and retraction responses.
	//
	// #15：去重后的日计数，既挂在计划视图上，也挂在作答与撤回响应上。
	out.PlanTodayUniqueDone = env.planTodayUnique[row.PlanID]
	out.ProfileTodayUniqueDone = env.profileTodayUnique
	// #10: how many questions the start-point rule pre-graduated inside this scope, so the editor
	// can show it and the reader can undo it knowingly.
	//
	// #10：起始点规则在这个范围内预置毕业了多少题，使编辑器能显示它、读者能知情地撤回它。
	if scope != nil && scope.matcher != nil {
		for qid, st := range snap.states {
			if st.GraduatedReason != qv2PresetReason {
				continue
			}
			if f, ok := usage.Facts[qid]; ok && scope.matcher.matches(f) {
				out.PresetMasteredCount++
			}
		}
	}

	// TotalDueInScope is the whole backlog, before the daily quota truncates it. It is what lets
	// the home screen say "还有 37 张顺延到明天" instead of hiding it.
	//
	// TotalDueInScope 是每日配额截断之前的全部积压。正是它让首页能说「还有 37 张顺延到明天」，
	// 而不是把积压藏起来。
	dueInScope := usage.Due
	out.TotalDueInScope = len(dueInScope)
	// TotalOverdueReview is the uncapped due backlog before daily quota truncation (is_dup=1
	// is already excluded from usage.Due).
	//
	// TotalOverdueReview 是每日配额截断前的未封顶到期积压（is_dup=1 已从 usage.Due 排除）。
	out.TotalOverdueReview = len(dueInScope)
	// Low-First is the order the reader sees, so it is applied whether or not the quota truncates
	// the pile: the queue hands out this exact slice and must not depend on map iteration order.
	//
	// Low-First 是读者看到的顺序，因此无论配额是否截断这一堆都要施加：队列发出的正是这个切片，
	// 不能依赖映射的遍历顺序。
	qv2SortDueQIDs(dueInScope, snap, now)

	// A plan with DailyReview <= 0 means "no limit": the reader asked for everything that is due,
	// so nothing is overflow and nothing is deferred.
	//
	// DailyReview <= 0 的计划表示「不限」：读者要的是全部到期的题，因此没有溢出，也没有顺延。
	remReview := len(dueInScope)
	if quota.Review > 0 {
		remReview = max(0, quota.Review-today.ReviewDone)
	} else {
		remReview = min(len(dueInScope), qv2UnlimitedReviewCap)
	}
	if len(dueInScope) > remReview {
		overflow := dueInScope[remReview:]
		// 只有有限配额才报告或顺延溢出；不限复习只按单次上限截断，绝不触发溢出顺延。
		if quota.Review > 0 {
			out.OverflowDueCount = len(overflow)
			if deferOverflow {
				if err := s.qv2DeferDueCards(ctx, profileID, overflow, env.nextRefresh); err != nil {
					return out, nil, err
				}
				for _, qid := range overflow {
					delete(snap.due, qid)
					if c, ok := snap.cardMap[qid]; ok {
						c.DueAt = env.nextRefresh
						snap.cardMap[qid] = c
					}
				}
			}
		}
		dueInScope = dueInScope[:remReview]
	}
	out.DueCount = len(dueInScope)
	switch {
	case quota.UnlimitedNew && quota.BatchTarget > 0:
		// #8: the remaining new questions of this batch, capped by what is still unlearned.
		//
		// #8：本批次还剩多少新题，并由仍然未学的数量封顶。
		out.TodayRemNew = qv2ClampInt(quota.BatchTarget-quota.BatchDone, 0, unlearned)
	case quota.UnlimitedNew:
		out.TodayRemNew = min(unlearned, qv2UnlimitedNewDailyCap)
	default:
		out.TodayRemNew = qv2ClampInt(quota.New-today.NewDone, 0, unlearned)
	}
	out.TodayRemReview = qv2ClampInt(remReview, 0, out.DueCount)
	usage.Due = dueInScope
	// #13: fill the back-pressure streak on the plan DTO. An active ramp suppresses Active so the
	// reader is not pushed to cut quotas again while already recovering.
	//
	// #13：在计划 DTO 上填充反压连击。缓坡进行中压制 Active，避免读者在恢复期又被要求砍配额。
	if streak, berr := s.qv2BackpressureStreakWithPrefs(ctx, profileID, row, now, prefs); berr == nil {
		active := streak >= qv2BackpressureDays &&
			(now-row.BackpressureDismissedAt) > qv2BackpressureSnoozeSeconds
		if out.RampEnabled {
			active = false
		}
		out.Backpressure = &dto.QuizBackpressureStreakDTO{
			ConsecutiveDays: streak,
			DismissedAt:     row.BackpressureDismissedAt,
			Active:          active,
		}
	}
	return out, usage, nil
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
	banks, idx, err := s.qv2BanksFor(ctx, profileID)
	if err != nil {
		// 题库或目录索引不可用时仍列出计划，以零进度返回，保持与逐计划容错一致的语义。
		s.logger.Warn("quiz v2: plan banks unavailable", zap.String("profile", profileID), zap.Error(err))
		for _, row := range rows {
			out = append(out, row.qv2PlanDTO())
		}
		return out, nil
	}
	return s.qv2ListPlansFromRows(ctx, profileID, rows, snap, banks, idx)
}

// qv2ListPlansWith 供已持有快照与题库索引的调用方复用，避免 Bootstrap 再次加载快照。
func (s *QuizV2Service) qv2ListPlansWith(ctx context.Context, profileID string,
	snap *qv2UserSnapshot, banks *qv2Banks, idx *qv2NodeIndex) ([]dto.QuizPlanDTO, error) {
	rows, err := s.qv2LoadPlanRows(ctx, profileID)
	if err != nil {
		return nil, err
	}
	return s.qv2ListPlansFromRows(ctx, profileID, rows, snap, banks, idx)
}

// qv2ListPlansFromRows 一次性预加载所有计划共享的请求级环境与分类快照，再逐计划计算进度。
func (s *QuizV2Service) qv2ListPlansFromRows(ctx context.Context, profileID string, rows []qv2PlanRow,
	snap *qv2UserSnapshot, banks *qv2Banks, idx *qv2NodeIndex) ([]dto.QuizPlanDTO, error) {
	out := make([]dto.QuizPlanDTO, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	env, envErr := s.qv2BuildPlanComputeEnv(ctx, profileID, snap)
	if envErr != nil {
		s.logger.Warn("quiz v2: plan compute env failed", zap.String("profile", profileID), zap.Error(envErr))
		for _, row := range rows {
			out = append(out, row.qv2PlanDTO())
		}
		return out, nil
	}
	facts, factsErr := banks.scopeFacts(ctx, env.qids)
	if factsErr == nil {
		env.facts = facts
	}
	for _, row := range rows {
		var d dto.QuizPlanDTO
		if factsErr != nil {
			s.logger.Warn("quiz v2: plan stats failed", zap.String("plan", row.PlanID), zap.Error(factsErr))
			d = row.qv2PlanDTO()
		} else {
			// Listing plans is a read: an overflow is reported, never pushed. The reader decides
			// with POST /defer, which is the only call that moves a due date.
			//
			// 列出计划是读取：溢出只被报告，从不被推走。读者用 POST /defer 做决定，它是唯一
			// 会移动到期日的调用。
			var err error
			d, err = s.qv2PlanStatsWithBanksEnv(ctx, profileID, row, snap, banks, idx, env, false)
			if err != nil {
				// A plan whose scope cannot be counted (bank replaced, table missing) is still a
				// plan the reader can edit; report it with zero progress rather than failing the list.
				//
				// 范围数不出来的计划（题库被替换、表缺失）仍是读者可以编辑的计划；
				// 以零进度报告它，而不是让整个列表失败。
				s.logger.Warn("quiz v2: plan stats failed", zap.String("plan", row.PlanID), zap.Error(err))
				d = row.qv2PlanDTO()
			}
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
	db, err := s.writeDB()
	if err != nil {
		return nil, err
	}
	createdAt := now
	skipTomorrow := true
	scheduleMode := qv2PlanScheduleMode(req.ScheduleMode)
	batchSize := qv2PlanBatchSize(req.BatchSize)
	reviewInterleave := qv2PlanReviewInterleave(req.ReviewInterleave)
	subjectOrder := qv2TrimList(req.SubjectOrder)
	if subjectOrder == nil {
		subjectOrder = []string{}
	}
	deadlineAt := int64(0)
	if req.DeadlineAt != nil {
		deadlineAt = max(0, *req.DeadlineAt)
	}
	// #8..#14: the new controls. Every one of them starts from the value a plan written before this
	// round implies, so an older client that never sends them cannot change a schedule.
	//
	// #8..#14：新开关。每一项都从「本轮之前写入的计划所隐含的值」开始，因此从未发过它们的旧客户端
	// 无法改变一个调度。
	quotaMode := qv2PlanQuotaMode(req.QuotaMode)
	if strings.TrimSpace(req.QuotaMode) == "" {
		quotaMode = qv2QuotaModeFixed
	}
	batchTarget := max(0, req.BatchTarget)
	drawMode := qv2PlanDrawMode(req.DrawMode)
	if strings.TrimSpace(req.DrawMode) == "" {
		drawMode = qv2DrawModeLegacy
	}
	startPointsJSON := "{}"
	weeklySmartEnabled := false
	weeklyWeightsJSON := "[1,1,1,1,1,1,1]"
	weeklyQuotasJSON := "[0,0,0,0,0,0,0]"
	weeklyManual := false
	unlimitedBatchSeq := 1
	backpressureDismissedAt := int64(0)
	prevQuotaJSON := "{}"
	prevStartPoints := map[string]string{}
	if planID == "" {
		planID = uuid.NewString()
	} else if existing, err := s.qv2LoadPlanRow(ctx, profileID, planID); err != nil {
		return nil, err
	} else if existing != nil {
		createdAt = existing.CreatedAt
		skipTomorrow = existing.SkipTomorrow != 0
		// A field the request did not send keeps what the plan already holds. Resetting a
		// hand-configured schedule because an older client saved the name would be a silent
		// loss of the reader's own settings.
		//
		// 请求没有发来的字段保留计划已有的值。因为旧客户端保存了一次名称就把手工配置的调度重置掉，
		// 是对读者自己设置的静默丢失。
		if strings.TrimSpace(req.ScheduleMode) == "" {
			scheduleMode = qv2PlanScheduleMode(existing.ScheduleMode)
		}
		if req.BatchSize <= 0 {
			batchSize = qv2PlanBatchSize(existing.BatchSize)
		}
		if strings.TrimSpace(req.ReviewInterleave) == "" {
			reviewInterleave = qv2PlanReviewInterleave(existing.ReviewInterleave)
		}
		if req.SubjectOrder == nil {
			subjectOrder = existing.qv2PlanDTO().SubjectOrder
		}
		if req.DeadlineAt == nil {
			deadlineAt = max(0, existing.DeadlineAt)
		}
		// Every new control is inherited when the request did not carry it, for the same reason
		// the M9 settings are: a client that only renames a plan must not reset its schedule.
		//
		// 请求未携带的每个新开关都继承既有值，理由与 M9 设置相同：只改了一个计划名字的客户端不得
		// 重置它的调度。
		if strings.TrimSpace(req.QuotaMode) == "" {
			quotaMode = qv2PlanQuotaMode(existing.QuotaMode)
		}
		if req.BatchTarget == 0 {
			batchTarget = max(0, existing.BatchTarget)
		}
		if strings.TrimSpace(req.DrawMode) == "" {
			drawMode = qv2PlanDrawMode(existing.DrawMode)
		}
		if req.StartPoints == nil {
			startPointsJSON = qv2FirstNonEmpty(existing.StartPointsJSON, "{}")
		}
		prevStartPoints = qv2ParseStartPoints(existing.StartPointsJSON)
		if req.WeeklySmartEnabled == nil {
			weeklySmartEnabled = existing.WeeklySmartEnabled != 0
		}
		if req.WeeklyWeights == nil {
			weeklyWeightsJSON = qv2FirstNonEmpty(existing.WeeklyWeightsJSON, "[1,1,1,1,1,1,1]")
		}
		if req.WeeklyQuotas == nil {
			weeklyQuotasJSON = qv2FirstNonEmpty(existing.WeeklyQuotasJSON, "[0,0,0,0,0,0,0]")
		}
		if req.WeeklyManual == nil {
			weeklyManual = existing.WeeklyManual != 0
		}
		unlimitedBatchSeq = max(1, existing.UnlimitedBatchSeq)
		backpressureDismissedAt = max(0, existing.BackpressureDismissedAt)
		if strings.TrimSpace(existing.PrevQuotaJSON) != "" {
			prevQuotaJSON = existing.PrevQuotaJSON
		}
	}
	batchTarget = qv2ClampInt(batchTarget, 0, qv2MaxBatchTarget)
	if req.StartPoints != nil {
		if encoded, err := json.Marshal(req.StartPoints); err == nil {
			startPointsJSON = string(encoded)
		}
	}
	if req.WeeklySmartEnabled != nil {
		weeklySmartEnabled = *req.WeeklySmartEnabled
	}
	if req.WeeklyManual != nil {
		weeklyManual = *req.WeeklyManual
	}
	// #14: when the reader edits the quotas they actually see and marks the set manual, the quotas
	// are authoritative and the weights are derived from them. Leaving the two inconsistent would
	// mean the schedule says one thing and the stored weights another.
	//
	// #14：当读者编辑了他们真正看到的配额并把设置标为手动时，以配额为准、由它反推权重。让两者不一致
	// 会意味着课表说一回事、存下的权重说另一回事。
	switch {
	case req.WeeklyQuotas != nil && weeklyManual:
		weeklyQuotasJSON = qv2MarshalWeeklyQuotas(req.WeeklyQuotas)
		weeklyWeightsJSON = qv2MarshalWeeklyWeights(qv2WeeklyWeightsFromQuotas(req.WeeklyQuotas))
	case req.WeeklyWeights != nil:
		weeklyWeightsJSON = qv2MarshalWeeklyWeights(qv2NormalizeWeeklyWeights(req.WeeklyWeights))
		if req.WeeklyQuotas != nil {
			weeklyQuotasJSON = qv2MarshalWeeklyQuotas(req.WeeklyQuotas)
		}
	case req.WeeklyQuotas != nil:
		weeklyQuotasJSON = qv2MarshalWeeklyQuotas(req.WeeklyQuotas)
	}
	if req.PrevQuota != nil {
		if encoded, err := json.Marshal(req.PrevQuota); err == nil {
			prevQuotaJSON = string(encoded)
		}
	}
	if req.SkipTomorrowOnFirstRight != nil {
		skipTomorrow = *req.SkipTomorrowOnFirstRight
	}
	subjectOrderJSON, _ := json.Marshal(subjectOrder)

	if _, err := db.ExecContext(ctx,
		`INSERT INTO quiz_plans
		   (plan_id, profile_id, name, scope_json, q_modes_json, type_strs_json, daily_new,
		    daily_review, skip_tomorrow, is_active, created_at, updated_at,
		    schedule_mode, batch_size, review_interleave, subject_order_json, deadline_at,
		    prev_quota_json, quota_mode, batch_target, unlimited_batch_seq, draw_mode,
		    start_points_json, weekly_smart_enabled, weekly_weights_json, weekly_quotas_json,
		    weekly_manual, backpressure_dismissed_at, ramp_enabled, ramp_days, ramp_started_at,
		    ramp_end_ymd, ramp_daily_review_cap)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0, 0, '', 0)
		 ON CONFLICT(plan_id) DO UPDATE SET
		   name = excluded.name,
		   scope_json = excluded.scope_json,
		   q_modes_json = excluded.q_modes_json,
		   type_strs_json = excluded.type_strs_json,
		   daily_new = excluded.daily_new,
		   daily_review = excluded.daily_review,
		   skip_tomorrow = excluded.skip_tomorrow,
		   schedule_mode = excluded.schedule_mode,
		   batch_size = excluded.batch_size,
		   review_interleave = excluded.review_interleave,
		   subject_order_json = excluded.subject_order_json,
		   deadline_at = excluded.deadline_at,
		   prev_quota_json = excluded.prev_quota_json,
		   quota_mode = excluded.quota_mode,
		   batch_target = excluded.batch_target,
		   unlimited_batch_seq = excluded.unlimited_batch_seq,
		   draw_mode = excluded.draw_mode,
		   start_points_json = excluded.start_points_json,
		   weekly_smart_enabled = excluded.weekly_smart_enabled,
		   weekly_weights_json = excluded.weekly_weights_json,
		   weekly_quotas_json = excluded.weekly_quotas_json,
		   weekly_manual = excluded.weekly_manual,
		   backpressure_dismissed_at = excluded.backpressure_dismissed_at,
		   updated_at = excluded.updated_at
		 WHERE quiz_plans.profile_id = excluded.profile_id`,
		planID, profileID, name, string(scopeJSON), string(modesJSON), string(typesJSON),
		dailyNew, dailyReview, qv2BoolToInt(skipTomorrow), createdAt, now,
		scheduleMode, batchSize, reviewInterleave, string(subjectOrderJSON), deadlineAt,
		prevQuotaJSON, quotaMode, batchTarget, unlimitedBatchSeq, drawMode, startPointsJSON,
		qv2BoolToInt(weeklySmartEnabled), weeklyWeightsJSON, weeklyQuotasJSON,
		qv2BoolToInt(weeklyManual), backpressureDismissedAt); err != nil {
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
	// #10: the two start-point actions run after the plan is stored, so they see the new points.
	// Undoing first means a point that moved back restores its earlier preset rows before a
	// "master" pass re-graduates whatever still precedes the new point.
	//
	// #10：两个起始点动作在计划存好之后运行，因此它们看到的是新的起始点。先撤回意味着回退的起始点会先
	// 还原它先前预置的行，然后「预置已掌握」再重新毕业仍然位于新起始点之前的那些题。
	if len(req.UndoPresetSubjects) > 0 {
		if _, err := s.UndoPresetMasters(ctx, profileID, row.qv2PlanDTO(), prevStartPoints, req.UndoPresetSubjects); err != nil {
			return nil, err
		}
	}
	if strings.EqualFold(strings.TrimSpace(req.BeforeAction), "master") {
		if _, err := s.PresetMasterBefore(ctx, profileID, row.qv2PlanDTO()); err != nil {
			return nil, err
		}
	}
	s.bumpProfileVersion(profileID)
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
	db, err := s.writeDB()
	if err != nil {
		return err
	}
	if resetSRS {
		if row, loadErr := s.qv2LoadPlanRow(ctx, profileID, planID); loadErr == nil && row != nil {
			if banks, idx, berr := s.qv2BanksFor(ctx, profileID); berr == nil {
				if snap, serr := s.qv2LoadSnapshot(ctx, profileID); serr == nil {
					if scope, rerr := qv2ResolvePlanScope(ctx, banks, idx, row.qv2PlanDTO()); rerr == nil {
						qids := qv2SnapshotScopeQIDs(snap)
						if facts, ferr := banks.scopeFacts(ctx, qids); ferr == nil {
							scopeQIDs := make([]string, 0, len(qids))
							for _, qid := range qids {
								if f, ok := facts[qid]; ok && scope.matcher.matches(f) {
									scopeQIDs = append(scopeQIDs, qid)
								}
							}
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
							if len(scopeQIDs) > 0 {
								s.bumpProfileVersion(profileID)
							}
						}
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
	if err == nil {
		s.bumpProfileVersion(profileID)
	}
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
	db, err := s.writeDB()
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
	if err == nil {
		s.bumpProfileVersion(profileID)
	}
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

// EstimatePlanScopeForProfile is the same estimate over both sources, so a plan built from the
// reader's own imports reports their real size.
//
// EstimatePlanScopeForProfile 是在两个来源上的同一个估算，因此由读者自己的导入构成的计划会报告
// 它真实的大小。
func (s *QuizV2Service) EstimatePlanScopeForProfile(ctx context.Context, profileID string,
	scope dto.QuizPlanScope, qModes []int, typeStrs []string) (int, error) {
	bankDB, sysIdx, err := s.bankAndIndex()
	if err != nil {
		return 0, err
	}
	scope.Banks = qv2TrimList(scope.Banks)
	scope.Subjects = qv2TrimList(scope.Subjects)
	scope.Chapters = qv2TrimList(scope.Chapters)
	hasCustomBank := false
	for _, b := range scope.Banks {
		if qv2IsCustomBankKey(b) {
			hasCustomBank = true
			break
		}
	}
	scopeNonEmpty := len(scope.Banks) > 0 || len(scope.Subjects) > 0 || len(scope.Chapters) > 0
	// 范围非空、不含私有库且学科/章节全部被系统目录解析时，只可能命中系统题库，跳过自定义索引与自定义题库查询。
	if scopeNonEmpty && !hasCustomBank &&
		len(sysIdx.unresolved(scope.Subjects)) == 0 && len(sysIdx.unresolved(scope.Chapters)) == 0 {
		w := &qv2Where{}
		qv2ApplyScope(w, "", scope, sysIdx)
		qv2ApplyModes(w, qModes, typeStrs)
		return (&qv2Banks{sys: bankDB, profileID: strings.TrimSpace(profileID)}).count(ctx, w)
	}
	userDB, err := s.readDB()
	if err != nil {
		return 0, err
	}
	customIdx := qv2LoadCustomNodeIndex(ctx, userDB, strings.TrimSpace(profileID))
	banks, idx := qv2BanksForSources(ctx, bankDB, userDB, profileID, sysIdx, customIdx)
	// 只可能命中自定义题的范围只查 customOnly，不碰系统题库。
	if qv2ScopeTargetsCustom(scope, "", idx) {
		banks = banks.customOnly()
	}
	w := &qv2Where{}
	qv2ApplyScope(w, "", scope, idx)
	qv2ApplyModes(w, qModes, typeStrs)
	return banks.count(ctx, w)
}

// qv2GroupAdjacent pulls the members of a shared-stem group together without disturbing the
// rest of the order. A case cluster split across ten other questions is unreadable, so
// adjacency wins over the exact interleaving.
//
// qv2GroupAdjacent 把同一共用题干题组的成员拉到一起，同时不打乱其余顺序。
// 被十道其他题隔开的病例串题无法阅读，因此相邻优先于精确穿插。
func qv2GroupAdjacent(order []string, groupOf map[string]string) []string {
	if len(order) == 0 {
		return []string{}
	}
	// 先按首次出现顺序预分桶，再线性展开，输出顺序与逐题扫描的 O(N²) 版本完全一致。
	members := make(map[string][]string, 8)
	for _, qid := range order {
		if g := groupOf[qid]; g != "" {
			members[g] = append(members[g], qid)
		}
	}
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
		for _, other := range members[g] {
			if used[other] {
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

// qv2FreshScanBatch is how many rows one cursor step reads. The scheduler needs at most batch_size
// questions per step, so a full batch means "there may be more" and a short one means "the range is
// exhausted"; 500 keeps that inference true even when most of the rows already have a card.
//
// qv2FreshScanBatch 是一次游标步读取的行数。调度器每步最多需要 batch_size 道题，因此满批意味着
// 「后面还有」，不满批意味着「范围已尽」；500 这个值即使大多数行都已有卡片也能保证该推断成立。
const qv2FreshScanBatch = 500

// qv2ReadingCursor is one place in the bank's reading order. A micro-batch continues from the last
// row it read instead of re-reading the chapter from its first question, which is what keeps a
// million-question bank to one narrow index range per batch.
//
// qv2ReadingCursor 是题库阅读顺序中的一个位置。一个微块从它读到的最后一行继续，而不是从章节的
// 第一道题重读，这正是百万题的库每批只碰一段窄索引范围的原因。
type qv2ReadingCursor struct {
	Bank      string
	Subject   string
	Chapter   string
	SortOrder int
	QID       string
	Done      bool
	// Custom marks a cursor that has crossed from the system bank into the reader's own imports.
	//
	// Custom 标记一个已经从系统题库跨入读者自己导入的游标。
	Custom bool
}

// qv2CursorBatch is what one cursor step produced: the fresh questions, and the shared-stem group
// of the last one ("" when it has none) so the caller can complete that group.
//
// qv2CursorBatch 是一次游标步的产物：新题，以及最后一题所属的共用题干题组（没有则为空串），
// 使调用方能把这个题组收齐。
type qv2CursorBatch struct {
	QIDs  []string
	Group string
}

// qv2CursorTake reads the next fresh questions of one cursor, skipping the ones that already have
// a memory card and the ones already handed out. It returns fewer than limit only when the range
// is exhausted.
//
// qv2CursorTake 读取一个游标接下来的新题，跳过已有记忆卡片的与已经发出的。只有当范围已尽时，
// 它返回的数量才会少于 limit。
// qv2SimDedup constants bound the experimental similar-stem dedup work.
//
// qv2SimDedup 常量限制实验性相似题干去重的工作量。
const (
	qv2SimDedupRefCap         = 2000
	qv2SimDedupSkipRecordCap  = 10
	qv2SimDedupScanCap        = 4000
	qv2SimDedupStemPreviewLen = 32
)

// qv2SimDedupRef is one pre-encoded reference stem in the similarity window.
//
// qv2SimDedupRef 是相似度窗口中的一条预编码参考题干。
type qv2SimDedupRef struct {
	QID       string
	BankKey   string
	ChapterID string
	GroupKey  string
	Norm      string
	RuneLen   int
	Hashes    []uint64
	FromBatch bool
}

// qv2SimDedupTracker holds the bounded reference window and the skipped records for one queue build.
//
// qv2SimDedupTracker 保存一次队列构建的有界参考窗口与跳过记录。
type qv2SimDedupTracker struct {
	enabled   bool
	threshold float64
	allow     map[string]struct{}
	refs      []qv2SimDedupRef
	skipped   []dto.QuizSimDupSkipDTO
	scanned   int
	maxScan   int
}

// qv2TrigramHashes encodes a normalized stem into sorted, deduplicated uint64 trigram hashes.
//
// qv2TrigramHashes 把归一化题干编码成有序去重的 uint64 trigram 哈希切片。
func qv2TrigramHashes(norm string) []uint64 {
	r := []rune(norm)
	if len(r) < 3 {
		return nil
	}
	h := make([]uint64, 0, len(r)-2)
	for i := 0; i+2 < len(r); i++ {
		v := uint64(1469598103934665603)
		for k := 0; k < 3; k++ {
			v ^= uint64(r[i+k])
			v *= 1099511628211
		}
		h = append(h, v)
	}
	sort.Slice(h, func(i, j int) bool { return h[i] < h[j] })
	out := h[:0]
	for _, v := range h {
		if len(out) == 0 || out[len(out)-1] != v {
			out = append(out, v)
		}
	}
	return out
}

// qv2SortedIntersectCount counts common values in two sorted uint64 slices with two pointers
// (no inner map allocation).
//
// qv2SortedIntersectCount 用双指针求两个有序 uint64 切片的交集大小（内层不分配 map）。
func qv2SortedIntersectCount(a, b []uint64) int {
	i, j, n := 0, 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			n++
			i++
			j++
		case a[i] < b[j]:
			i++
		default:
			j++
		}
	}
	return n
}

// qv2SimDedupSimilarity returns the Jaccard similarity of two normalized stems.
//
// qv2SimDedupSimilarity 返回两个归一化题干的 Jaccard 相似度。
func qv2SimDedupSimilarity(normA, normB string, a, b []uint64) float64 {
	if normA == "" || normB == "" {
		return 0
	}
	if normA == normB {
		return 1
	}
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := qv2SortedIntersectCount(a, b)
	if inter == 0 {
		return 0
	}
	union := len(a) + len(b) - inter
	if union <= 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// qv2StemPreview truncates a stem to at most n runes for SimDupSkipped.
//
// qv2StemPreview 把题干截断到最多 n 个 rune，用于 SimDupSkipped。
func qv2StemPreview(stem string, n int) string {
	s := strings.TrimSpace(stem)
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func (t *qv2SimDedupTracker) addRef(qid, bank, chapter, group, stem string, fromBatch bool) {
	if t == nil || !t.enabled {
		return
	}
	if !fromBatch && len(t.refs) >= qv2SimDedupRefCap {
		return
	}
	norm := qv2NormalizeText(stem)
	t.refs = append(t.refs, qv2SimDedupRef{
		QID: qid, BankKey: bank, ChapterID: chapter, GroupKey: strings.TrimSpace(group),
		Norm: norm, RuneLen: qv2RuneLen(norm), Hashes: qv2TrigramHashes(norm), FromBatch: fromBatch,
	})
}

func (t *qv2SimDedupTracker) check(qid, bank, chapter, group, stem string) (string, float64, bool) {
	if t == nil || !t.enabled || t.scanned >= t.maxScan {
		return "", 0, false
	}
	if _, allowed := t.allow[qid]; allowed {
		return "", 0, false
	}
	norm := qv2NormalizeText(stem)
	runeLen := qv2RuneLen(norm)
	if runeLen == 0 {
		return "", 0, false
	}
	group = strings.TrimSpace(group)
	hashes := qv2TrigramHashes(norm)
	for i := range t.refs {
		ref := &t.refs[i]
		if !ref.FromBatch && (ref.BankKey != bank || ref.ChapterID != chapter) {
			continue
		}
		// Same shared-stem group siblings (A3/A4) must never be treated as duplicates.
		if group != "" && ref.GroupKey == group {
			continue
		}
		if ref.RuneLen == 0 {
			continue
		}
		minLen, maxLen := runeLen, ref.RuneLen
		if minLen > maxLen {
			minLen, maxLen = maxLen, minLen
		}
		if float64(minLen)/float64(maxLen) < t.threshold {
			continue
		}
		score := qv2SimDedupSimilarity(norm, ref.Norm, hashes, ref.Hashes)
		if score >= t.threshold {
			return ref.QID, score, true
		}
	}
	return "", 0, false
}

func (t *qv2SimDedupTracker) recordSkip(qid, dupOf string, score float64, stem string) {
	if t == nil || len(t.skipped) >= qv2SimDedupSkipRecordCap {
		return
	}
	t.skipped = append(t.skipped, dto.QuizSimDupSkipDTO{
		QID:         qid,
		SimDupOf:    dupOf,
		SimDupScore: qv2Round2(score),
		StemPreview: qv2StemPreview(stem, qv2SimDedupStemPreviewLen),
	})
}

// qv2NewSimDedupTracker preloads up to 2,000 recently learned/drawn in-scope questions as the
// reference window for experimental similar-stem dedup.
//
// qv2NewSimDedupTracker 预加载最多 2,000 道范围内近期已学/已抽题目，作为实验性相似题干去重的参考窗口。
func (s *QuizV2Service) qv2NewSimDedupTracker(ctx context.Context, banks *qv2Banks, snap *qv2UserSnapshot,
	usage *qv2ScopeUsage, prefs qv2SchedulePrefs) *qv2SimDedupTracker {

	if !prefs.ExpSimDedupEnabled || banks == nil || snap == nil {
		return nil
	}
	t := &qv2SimDedupTracker{
		enabled:   true,
		threshold: qv2NormalizeSimDedupThreshold(prefs.ExpSimDedupThreshold),
		allow:     snap.simDupAllow,
		maxScan:   qv2SimDedupScanCap,
	}
	type simRefCandidate struct {
		qid       string
		updatedAt int64
	}
	refCands := make([]simRefCandidate, 0, 256)
	seen := make(map[string]struct{}, 256)
	for qid, st := range snap.states {
		if st.Attempts <= 0 {
			continue
		}
		if _, isDup := snap.dups[qid]; isDup {
			continue
		}
		if usage != nil {
			if _, inScope := usage.Facts[qid]; !inScope {
				continue
			}
		}
		if _, dup := seen[qid]; dup {
			continue
		}
		seen[qid] = struct{}{}
		refCands = append(refCands, simRefCandidate{qid: qid, updatedAt: st.UpdatedAt})
	}
	for qid := range snap.cards {
		if _, isDup := snap.dups[qid]; isDup {
			continue
		}
		if usage != nil {
			if _, inScope := usage.Facts[qid]; !inScope {
				continue
			}
		}
		if _, dup := seen[qid]; dup {
			continue
		}
		seen[qid] = struct{}{}
		updatedAt := int64(0)
		if st, ok := snap.states[qid]; ok {
			updatedAt = st.UpdatedAt
		}
		if c, ok := snap.cardMap[qid]; ok {
			updatedAt = max(updatedAt, c.LastReviewAt)
		}
		refCands = append(refCands, simRefCandidate{qid: qid, updatedAt: updatedAt})
	}
	sort.Slice(refCands, func(i, j int) bool {
		if refCands[i].updatedAt != refCands[j].updatedAt {
			return refCands[i].updatedAt > refCands[j].updatedAt
		}
		return refCands[i].qid < refCands[j].qid
	})
	if len(refCands) > qv2SimDedupRefCap {
		refCands = refCands[:qv2SimDedupRefCap]
	}
	refQIDs := make([]string, 0, len(refCands))
	for _, cand := range refCands {
		refQIDs = append(refQIDs, cand.qid)
	}
	if len(refQIDs) > 0 {
		if rows, err := banks.loadByQIDs(ctx, refQIDs); err == nil {
			for _, r := range rows {
				t.addRef(r.QID, r.BankKey, r.ChapterID, r.GroupKey, r.Stem, false)
			}
		}
	}
	return t
}

func (s *QuizV2Service) qv2CursorTake(ctx context.Context, banks *qv2Banks, scope *qv2PlanScope,
	cursor *qv2ReadingCursor, key *qv2SubjectKey, limit int, snap *qv2UserSnapshot,
	taken map[string]struct{}) (qv2CursorBatch, error) {
	return s.qv2CursorTakeWithDedup(ctx, banks, scope, cursor, key, limit, snap, taken, nil)
}

// qv2CursorTakeWithDedup is qv2CursorTake with optional experimental similar-stem dedup.
//
// qv2CursorTakeWithDedup 是带可选实验性相似题干去重的 qv2CursorTake。
func (s *QuizV2Service) qv2CursorTakeWithDedup(ctx context.Context, banks *qv2Banks, scope *qv2PlanScope,
	cursor *qv2ReadingCursor, key *qv2SubjectKey, limit int, snap *qv2UserSnapshot,
	taken map[string]struct{}, dedup *qv2SimDedupTracker) (qv2CursorBatch, error) {

	var out qv2CursorBatch
	if cursor == nil || cursor.Done || limit <= 0 {
		return out, nil
	}
	for {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		w := scope.where.clone()
		if key != nil {
			w.add("bank_key = ? AND subject_id = ?", key.Bank, key.Subject)
		}
		if cursor.QID != "" {
			w.add("(bank_key, subject_id, chapter_id, sort_order, qid) > (?, ?, ?, ?, ?)",
				cursor.Bank, cursor.Subject, cursor.Chapter, cursor.SortOrder, cursor.QID)
		}
		q := `SELECT qid, bank_key, subject_id, chapter_id, sort_order, COALESCE(group_key, ''), COALESCE(stem, '')
		        FROM ` + qv2CursorTable(cursor) + w.clause() + ` ORDER BY ` + qv2DefaultOrder + ` LIMIT ?`
		args := append(append([]any{}, w.args...), qv2FreshScanBatch)
		db := banks.sys
		if cursor.Custom {
			db = banks.user
			cond, cargs := qv2CustomClause(w, banks.profileID)
			q = `SELECT qid, bank_key, subject_id, chapter_id, sort_order, COALESCE(group_key, ''), COALESCE(stem, '')
			        FROM quiz_custom_questions` + cond + ` ORDER BY ` + qv2DefaultOrder + ` LIMIT ?`
			args = append(cargs, qv2FreshScanBatch)
		}
		if db == nil {
			cursor.Done = true
			return out, nil
		}
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return out, err
		}
		scanned := 0
		exhausted := true
		for rows.Next() {
			if err := ctx.Err(); err != nil {
				rows.Close()
				return out, err
			}
			var qid, bank, subject, chapter, group, stem string
			var sortOrder int
			if err := rows.Scan(&qid, &bank, &subject, &chapter, &sortOrder, &group, &stem); err != nil {
				rows.Close()
				return out, err
			}
			scanned++
			cursor.Bank, cursor.Subject, cursor.Chapter = bank, subject, chapter
			cursor.SortOrder, cursor.QID = sortOrder, qid
			if _, isDup := snap.dups[qid]; isDup {
				continue
			}
			if _, ok := snap.cards[qid]; ok {
				continue
			}
			if _, ok := taken[qid]; ok {
				continue
			}
			if dedup != nil && dedup.enabled && dedup.scanned < dedup.maxScan {
				dedup.scanned++
				if dupOf, score, hit := dedup.check(qid, bank, chapter, group, stem); hit {
					dedup.recordSkip(qid, dupOf, score, stem)
					continue
				}
			}
			taken[qid] = struct{}{}
			out.QIDs = append(out.QIDs, qid)
			out.Group = group
			if dedup != nil && dedup.enabled {
				dedup.addRef(qid, bank, chapter, group, stem, true)
			}
			if len(out.QIDs) >= limit {
				exhausted = false
				break
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return out, err
		}
		rows.Close()
		if !exhausted || scanned >= qv2FreshScanBatch {
			return out, nil
		}
		if cursor.Custom || !banks.hasCustom {
			cursor.Done = true
			return out, nil
		}
		cursor.Custom = true
		cursor.Bank, cursor.Subject, cursor.Chapter, cursor.SortOrder, cursor.QID = "", "", "", 0, ""
	}
}

// qv2CursorTable names the table one cursor is currently reading.
//
// qv2CursorTable 命名一个游标当前正在读的表。
func qv2CursorTable(cursor *qv2ReadingCursor) string {
	if cursor != nil && cursor.Custom {
		return "quiz_custom_questions"
	}
	return "quiz_questions"
}

// qv2CompleteGroup appends the rest of a shared-stem group to a micro-batch (A3/A4/B1).
//
// A case cluster split across two days is unreadable, so the group wins over both the batch
// boundary and the daily quota. Only questions that are still new are pulled in: a member that
// already has a card belongs to the review queue and is handled by the review rules instead, so it
// is never handed out twice.
//
// qv2CompleteGroup 把一个共用题干题组的其余成员接到微块末尾（A3/A4/B1）。
//
// 被拆到两天的病例串题无法阅读，因此题组优先于微块边界与每日配额。只收仍是新题的成员：已经
// 有卡片的成员属于复习队列，由复习规则处理，因此绝不会被发两次。
func (s *QuizV2Service) qv2CompleteGroup(ctx context.Context, banks *qv2Banks, scope *qv2PlanScope,
	groupKey string, snap *qv2UserSnapshot, taken map[string]struct{}, block []string) ([]string, error) {
	return s.qv2CompleteGroupWithDedup(ctx, banks, scope, groupKey, snap, taken, block, nil)
}

// qv2CompleteGroupWithDedup completes a shared-stem group while skipping is_dup=1 and registering
// accepted siblings in the dedup reference window (same group_key siblings are never deduped).
//
// qv2CompleteGroupWithDedup 收齐共用题干题组，跳过 is_dup=1，并把接受的同组题登记进去重参考窗口
// （同 group_key 兄弟题永不被去重）。
func (s *QuizV2Service) qv2CompleteGroupWithDedup(ctx context.Context, banks *qv2Banks, scope *qv2PlanScope,
	groupKey string, snap *qv2UserSnapshot, taken map[string]struct{}, block []string,
	dedup *qv2SimDedupTracker) ([]string, error) {

	if strings.TrimSpace(groupKey) == "" {
		return block, nil
	}
	w := scope.where.clone()
	w.add("group_key = ?", groupKey)
	q := `SELECT qid, COALESCE(bank_key, ''), COALESCE(chapter_id, ''), COALESCE(group_key, ''), COALESCE(stem, '')
	        FROM quiz_questions` + w.clause() + ` ORDER BY group_seq, qid`
	args := w.args
	db := banks.sys
	if qv2IsCustomBankKey(qv2CustomBankKeyOfQID(groupKey)) {
		db = banks.user
		cond, cargs := qv2CustomClause(w, banks.profileID)
		q = `SELECT qid, COALESCE(bank_key, ''), COALESCE(chapter_id, ''), COALESCE(group_key, ''), COALESCE(stem, '')
		        FROM quiz_custom_questions` + cond + ` ORDER BY group_seq, qid`
		args = cargs
	}
	if db == nil {
		return block, nil
	}
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return block, err
	}
	defer rows.Close()
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return block, err
		}
		var qid, bank, chapter, group, stem string
		if err := rows.Scan(&qid, &bank, &chapter, &group, &stem); err != nil {
			return block, err
		}
		if _, isDup := snap.dups[qid]; isDup {
			continue
		}
		if _, ok := taken[qid]; ok {
			continue
		}
		if _, ok := snap.cards[qid]; ok {
			continue
		}
		taken[qid] = struct{}{}
		block = append(block, qid)
		if dedup != nil && dedup.enabled {
			dedup.addRef(qid, bank, chapter, group, stem, true)
		}
	}
	return block, rows.Err()
}

// qv2FreshPlan is one new-question round: the questions in the order they will be handed out, the
// micro-blocks they form, and whether completing a group pushed the pile over today's quota.
//
// OverflowGroupKey names the shared-stem group that crossed the quota. It is the group's key
// rather than a position because the caller re-orders the final queue (interleaved with reviews,
// then grouped by shared stem), so only the key can still be located in that order afterwards —
// and the group's first member is where the reader actually enters the closing case.
//
// OverflowGroupKey 指出越过配额的共用题干题组。它存题组键而不是位置，因为调用方会重排最终队列
// （先与复习穿插，再按共用题干聚拢），之后只有键还能在那个顺序里被定位——而题组的首个成员正是
// 读者真正进入那套收尾病例的地方。
type qv2FreshPlan struct {
	QIDs             []string
	Blocks           [][]string
	SoftOverflow     bool
	OverflowGroupKey string
}

func (p *qv2FreshPlan) add(block []string) {
	if len(block) == 0 {
		return
	}
	p.Blocks = append(p.Blocks, block)
	p.QIDs = append(p.QIDs, block...)
}

// qv2FreshSubjectOrder resolves which subjects the new-question scheduler may draw from and how
// many unlearned questions each still holds.
//
// balanced takes every subject with R_i > 0 in bank+subject order, so the schedule is reproducible.
// custom takes the plan's own order ("bank|subject" or a bare subject id) restricted to the
// subjects the scope actually holds; an empty order means the default order. There is no
// max_daily_subjects anywhere: the set of subjects is decided by R_i > 0 alone.
//
// qv2FreshSubjectOrder 解析新题调度可以取题的学科，以及每个学科还剩多少未学题。
//
// balanced 取所有 R_i > 0 的学科并按库+学科排序，使调度可重现。custom 取计划自己的顺序
// （目录节点 id 如「kaoyan:s:66」「final:g:y1」、「库|学科」或裸学科 id），并限制在范围真正
// 拥有的学科内；空顺序表示默认顺序。这里没有任何 max_daily_subjects：学科集完全由 R_i > 0 决定。
func qv2FreshSubjectOrder(idx *qv2NodeIndex, plan dto.QuizPlanDTO,
	usage *qv2ScopeUsage, totals map[qv2SubjectKey]int) ([]qv2SubjectKey, map[qv2SubjectKey]int) {
	if totals == nil {
		totals = idx.scopeSubjectTotals(plan.Scope)
	}
	remaining := make(map[qv2SubjectKey]int, len(totals))
	for key, total := range totals {
		remaining[key] = max(0, total-usage.CardsBySubject[key])
	}
	all := make([]qv2SubjectKey, 0, len(remaining))
	for key := range remaining {
		all = append(all, key)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Bank != all[j].Bank {
			return all[i].Bank < all[j].Bank
		}
		return all[i].Subject < all[j].Subject
	})

	if plan.ScheduleMode == qv2ScheduleModeCustom && len(plan.SubjectOrder) > 0 {
		out := make([]qv2SubjectKey, 0, len(plan.SubjectOrder))
		seen := make(map[qv2SubjectKey]struct{}, len(plan.SubjectOrder))
		addKey := func(key qv2SubjectKey) {
			if _, dup := seen[key]; dup {
				return
			}
			seen[key] = struct{}{}
			out = append(out, key)
		}
		matchBankSub := func(bank, sub string) {
			if sub == "" {
				return
			}
			for _, key := range all {
				if key.Subject == sub && (bank == "" || key.Bank == bank) {
					addKey(key)
				}
			}
		}
		for _, raw := range plan.SubjectOrder {
			item := strings.TrimSpace(raw)
			if item == "" {
				continue
			}
			// a) "bank|subject" 形式：拆分库前缀与学科值（对右侧做 qv2ScopeID 兼容节点 id）。
			if i := strings.Index(item, "|"); i >= 0 {
				matchBankSub(strings.TrimSpace(item[:i]), qv2ScopeID(item[i+1:]))
				continue
			}
			// b) 命中目录节点（单科节点或一级分组节点）：收集节点下章节所属的 (BankKey, SubjectID)，去重保序匹配。
			if idx != nil {
				if n := idx.node(item); n != nil {
					nodeSubs := make(map[qv2SubjectKey]struct{}, 4)
					for _, ch := range n.Chapters {
						row, ok := idx.chapters[qv2ChapterKey{Bank: n.BankKey, Chapter: ch}]
						if !ok {
							continue
						}
						target := qv2SubjectKey{Bank: n.BankKey, Subject: row.SubjectID}
						if _, dup := nodeSubs[target]; dup {
							continue
						}
						nodeSubs[target] = struct{}{}
						if _, inScope := remaining[target]; inScope {
							addKey(target)
						}
					}
					continue
				}
			}
			// c) 无目录或未命中节点：提取潜在库前缀（首段）与 qv2ScopeID(raw)，或按裸值匹配。
			bank, sub := "", qv2ScopeID(item)
			if i := strings.Index(item, ":"); i >= 0 {
				bank = strings.TrimSpace(item[:i])
			}
			matchBankSub(bank, sub)
		}
		return out, remaining
	}

	out := make([]qv2SubjectKey, 0, len(all))
	for _, key := range all {
		if remaining[key] > 0 {
			out = append(out, key)
		}
	}
	return out, remaining
}

// qv2ScheduleFresh answers "which new questions does today's quota hand out" (M9).
//
// The responsibilities are orthogonal on purpose: this function only decides progress, it never
// mixes in an accuracy penalty and never touches the FSRS initial difficulty. A weak subject gets
// more reviews because FSRS-5 itself schedules it that way, not because the queue punishes it.
//
// balanced runs a smooth weighted round robin over the remaining counts: every round each subject
// accumulates w_i = R_i / ΣR, the largest cumulative weight is picked and takes one micro-batch,
// and its weight is decremented by 1. custom walks the reader's own order one micro-batch at a
// time. Both stop at the quota, and both complete the last shared-stem group even when that crosses
// it (A3), reporting the crossing as SoftOverflow.
//
// qv2ScheduleFresh 回答「今日配额发出哪些新题」（M9）。
//
// 职责刻意正交：这个函数只决定进度，绝不掺入正确率惩罚，也绝不碰 FSRS 初始难度。薄弱学科的复习
// 更多是 FSRS-5 自己排出来的，而不是队列在惩罚它。
//
// balanced 在剩余题数上跑平滑加权轮询：每轮每个学科累积 w_i = R_i / ΣR，累积权重最大的被选中并
// 取走一个微块，随后它的权重减 1。custom 按读者自己的顺序一个微块一个微块地推进。两者都停在配额
// 上，也都会把最后一个共用题干题组收齐——即使因此越过配额（A3），并把这次越过报告为 SoftOverflow。
func (s *QuizV2Service) qv2ScheduleFresh(ctx context.Context, banks *qv2Banks, idx *qv2NodeIndex,
	scope *qv2PlanScope, plan dto.QuizPlanDTO, snap *qv2UserSnapshot, usage *qv2ScopeUsage,
	want int) (qv2FreshPlan, error) {
	return s.qv2ScheduleFreshWithDedup(ctx, banks, idx, scope, plan, snap, usage, want, nil, nil)
}

// qv2ScheduleFreshWithDedup is qv2ScheduleFresh with an exclude list and optional experimental
// similar-stem dedup tracker.
//
// qv2ScheduleFreshWithDedup 是带 exclude 列表与可选实验性相似题干去重追踪器的 qv2ScheduleFresh。
func (s *QuizV2Service) qv2ScheduleFreshWithDedup(ctx context.Context, banks *qv2Banks, idx *qv2NodeIndex,
	scope *qv2PlanScope, plan dto.QuizPlanDTO, snap *qv2UserSnapshot, usage *qv2ScopeUsage,
	want int, exclude []string, dedup *qv2SimDedupTracker) (qv2FreshPlan, error) {

	var out qv2FreshPlan
	if want <= 0 {
		return out, nil
	}
	batch := qv2PlanBatchSize(plan.BatchSize)
	taken := make(map[string]struct{}, want+batch+len(exclude))
	for _, qid := range exclude {
		if qid = strings.TrimSpace(qid); qid != "" {
			taken[qid] = struct{}{}
		}
	}
	// #3/#21: the subject weights are computed over the FILTERED scope (qModes / typeStrs), not
	// the whole bank. The old code read the unfiltered directory totals, so a plan limited to one
	// question type still split its quota by the whole bank's subject sizes.
	//
	// #3/#21：学科权重在过滤后的范围（qModes / typeStrs）上计算，而不是整个题库。旧代码读的是未过滤的
	// 目录总数，因此一个只限一种题型的计划仍然按整个题库的学科规模来切配额。
	totals, err := s.qv2ScopeSubjectTotals(ctx, banks, scope)
	if err != nil {
		return out, err
	}
	order, remaining := qv2FreshSubjectOrder(idx, plan, usage, totals)
	// #10: a draw mode other than legacy takes over the whole new-question stream.
	//
	// #10：legacy 以外的抽题模式接管整条新题流。
	if mode := qv2PlanDrawMode(plan.DrawMode); mode != qv2DrawModeLegacy {
		return s.qv2ScheduleFreshDrawWithDedup(ctx, banks, scope, plan, snap, usage, order, want, mode, exclude, dedup)
	}

	// take draws one micro-batch from one subject (key == nil means the whole scope), completes its
	// last shared-stem group, and records the block.
	//
	// take 从一个学科（key 为 nil 表示整个范围）取一个微块，收齐它末尾的共用题干题组，并记下这个块。
	take := func(cursor *qv2ReadingCursor, key *qv2SubjectKey) (bool, error) {
		limit := min(batch, want-len(out.QIDs))
		got, err := s.qv2CursorTakeWithDedup(ctx, banks, scope, cursor, key, limit, snap, taken, dedup)
		if err != nil {
			return false, err
		}
		if len(got.QIDs) == 0 {
			return false, nil
		}
		block, err := s.qv2CompleteGroupWithDedup(ctx, banks, scope, got.Group, snap, taken, got.QIDs, dedup)
		if err != nil {
			return false, err
		}
		out.add(block)
		if len(out.QIDs) > want {
			// Only the last block can cross the quota: take() is only called while the pile is
			// still short of it, and completing the group is the only thing that can push it
			// over — so the crossing group is the one this block just closed.
			//
			// 只有最后一个块能越过配额：take() 只在这一堆还不足配额时被调用，而收齐题组是唯一
			// 能把它推过去的事——因此越界的就是这个块刚刚收齐的那个题组。
			out.SoftOverflow = true
			out.OverflowGroupKey = got.Group
		}
		return true, nil
	}

	switch {
	case len(order) > 0 && plan.ScheduleMode == qv2ScheduleModeCustom:
		for _, key := range order {
			cursor := &qv2ReadingCursor{}
			for len(out.QIDs) < want {
				if err := ctx.Err(); err != nil {
					return out, err
				}
				took, err := take(cursor, &key)
				if err != nil {
					return out, err
				}
				if !took {
					break
				}
			}
			if len(out.QIDs) >= want {
				break
			}
		}
	case len(order) > 0:
		live := make([]qv2SubjectKey, 0, len(order))
		total := 0
		for _, key := range order {
			if remaining[key] > 0 {
				live = append(live, key)
				total += remaining[key]
			}
		}
		cw := make(map[qv2SubjectKey]float64, len(live))
		cursors := make(map[qv2SubjectKey]*qv2ReadingCursor, len(live))
		for _, key := range live {
			cursors[key] = &qv2ReadingCursor{}
		}
		for len(out.QIDs) < want && len(live) > 0 {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			for _, key := range live {
				cw[key] += float64(remaining[key]) / float64(total)
			}
			pick := live[0]
			for _, key := range live[1:] {
				if cw[key] > cw[pick] {
					pick = key
				}
			}
			cw[pick] -= 1
			took, err := take(cursors[pick], &pick)
			if err != nil {
				return out, err
			}
			if !took {
				// The subject is exhausted: drop it from the rotation rather than spinning on it.
				//
				// 该学科已取尽：把它从轮转中移除，而不是在它上面空转。
				for i, key := range live {
					if key == pick {
						live = append(live[:i], live[i+1:]...)
						break
					}
				}
			}
		}
	}

	// Safety net: a bank without a directory has no static per-subject counts, so the weighted pass
	// above never ran. The same reading order then fills the quota in one stream, which is exactly
	// the historical behaviour of such a bank. A custom order is never widened this way: the reader
	// asked for a subset and the subset is what they get.
	//
	// 兜底：没有目录的题库没有静态的按学科计数，因此上面的加权轮不会运行。同一条阅读顺序随后以
	// 单流填满配额，这正是这类题库的历史行为。custom 顺序绝不这样放宽：读者要的是一个子集，
	// 拿到的就是这个子集。
	if len(out.QIDs) < want && (plan.ScheduleMode != qv2ScheduleModeCustom || len(plan.SubjectOrder) == 0) {
		cursor := &qv2ReadingCursor{}
		for len(out.QIDs) < want {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			took, err := take(cursor, nil)
			if err != nil {
				return out, err
			}
			if !took {
				break
			}
		}
	}
	return out, nil
}

// qv2Blocks cuts an ordered qid list into blocks of at most size questions without ever cutting a
// shared-stem group in half.
//
// qv2Blocks 把一个有序 qid 列表切成每块最多 size 道题的块，且绝不把共用题干题组切成两半。
func qv2Blocks(order []string, groupOf map[string]string, size int) [][]string {
	if len(order) == 0 {
		return nil
	}
	if size <= 0 {
		size = qv2PlanDefaultBatchSize
	}
	out := make([][]string, 0, (len(order)+size-1)/size)
	for start := 0; start < len(order); {
		end := min(start+size, len(order))
		for end < len(order) {
			last := groupOf[order[end-1]]
			if last == "" || groupOf[order[end]] != last {
				break
			}
			end++
		}
		out = append(out, order[start:end])
		start = end
	}
	return out
}

// qv2ReviewBlocks cuts today's due pile into the micro-blocks the review queue hands out
// (plan.review_interleave).
//
// grouped (default) keeps one subject together: the pile is bucketed by subject in Low-First
// priority order, shared-stem groups stay adjacent inside a bucket, and the buckets are emitted one
// micro-block at a time. A long case stem is then read once instead of being interrupted by another
// subject every question.
//
// full_mix keeps only the shared-stem groups adjacent and lets Low-First order interleave the
// subjects freely, which is what a reader wants in the last week before an exam.
//
// Both shapes hand out the same questions in the same count: only the order differs.
//
// qv2ReviewBlocks 把今日到期堆切成复习队列发出的微块（plan.review_interleave）。
//
// grouped（默认）把一个学科放在一起：到期堆按 Low-First 优先级分学科装桶，桶内共用题干题组相邻，
// 桶与桶之间一次发一个微块。长病例题干因此只读一次，而不是每道题都被另一个学科打断。
//
// full_mix 只保持共用题干题组相邻，让 Low-First 顺序自由穿插学科，这正是考前最后一周读者要的。
//
// 两种形态发出的题与数量完全相同：只有顺序不同。
func qv2ReviewBlocks(due []string, facts map[string]qv2ScopeFacts, interleave string, batch int) [][]string {
	if len(due) == 0 {
		return nil
	}
	groupOf := make(map[string]string, len(due))
	for _, qid := range due {
		if f, ok := facts[qid]; ok && strings.TrimSpace(f.GroupKey) != "" {
			groupOf[qid] = f.GroupKey
		}
	}
	if interleave == qv2ReviewFullMix {
		return qv2Blocks(qv2GroupAdjacent(due, groupOf), groupOf, batch)
	}

	// Bucket by subject, keeping the order in which each subject first became urgent.
	//
	// 按学科装桶，并保留每个学科第一次变得紧迫的顺序。
	type bucket struct {
		key  qv2SubjectKey
		qids []string
	}
	buckets := make([]*bucket, 0, 4)
	index := make(map[qv2SubjectKey]*bucket, 4)
	for _, qid := range due {
		f := facts[qid]
		key := qv2SubjectKey{Bank: f.BankKey, Subject: f.SubjectID}
		b, ok := index[key]
		if !ok {
			b = &bucket{key: key}
			index[key] = b
			buckets = append(buckets, b)
		}
		b.qids = append(b.qids, qid)
	}
	blocks := make([][][]string, 0, len(buckets))
	for _, b := range buckets {
		blocks = append(blocks, qv2Blocks(qv2GroupAdjacent(b.qids, groupOf), groupOf, batch))
	}
	out := make([][]string, 0, len(due)/max(1, batch)+1)
	for round := 0; ; round++ {
		emitted := false
		for _, perSubject := range blocks {
			if round < len(perSubject) {
				out = append(out, perSubject[round])
				emitted = true
			}
		}
		if !emitted {
			break
		}
	}
	return out
}

// qv2InterleaveBlocks weaves the review blocks and the new-question blocks: the most urgent review
// block leads, then the two piles alternate in proportion to how much of each is left, so neither
// is exhausted before the other.
//
// It is the block-level form of qv2Interleave. Weaving questions instead of blocks would cut a
// micro-block in half, which is exactly what the micro-block exists to prevent.
//
// qv2InterleaveBlocks 把复习块与新题块编织起来：最紧迫的复习块先出，然后两堆按各自剩余量成比例
// 交替，使任何一堆都不会在另一堆之前被耗尽。
//
// 它是 qv2Interleave 的块级形态。按题而不是按块编织会把微块切成两半，而那正是微块存在的理由。
func qv2InterleaveBlocks(review, fresh [][]string) []string {
	total := 0
	for _, b := range review {
		total += len(b)
	}
	for _, b := range fresh {
		total += len(b)
	}
	out := make([]string, 0, total)
	ri, ni := 0, 0
	if ri < len(review) {
		out = append(out, review[ri]...)
		ri++
	}
	for ri < len(review) || ni < len(fresh) {
		switch {
		case ri >= len(review):
			out = append(out, fresh[ni]...)
			ni++
		case ni >= len(fresh):
			out = append(out, review[ri]...)
			ri++
		default:
			// Compare how many review blocks should have appeared by now with how many have.
			//
			// 比较「到目前为止应该出现多少复习块」与「实际出现了多少」。
			want := float64(ri+ni+1) * float64(len(review)) / float64(len(review)+len(fresh))
			if float64(ri) < want {
				out = append(out, review[ri]...)
				ri++
			} else {
				out = append(out, fresh[ni]...)
				ni++
			}
		}
	}
	return out
}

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
	return s.GetPlanQueueByKindExclude(ctx, profileID, planID, kind, nil)
}

// GetPlanQueueByKindExclude is GetPlanQueueByKind with an exclude list (up to 120 qids) and
// continuation metadata (RemainingNew / RemainingReview / TotalRemaining / HasMore).
//
// GetPlanQueueByKindExclude 是带 exclude 列表（上限 120 个 qid）与续拉元信息的 GetPlanQueueByKind。
func (s *QuizV2Service) GetPlanQueueByKindExclude(ctx context.Context, profileID, planID, kind string,
	exclude []string) (*dto.QuizPlanQueueResp, error) {

	kind = qv2QueueKind(kind)
	profileID = strings.TrimSpace(profileID)
	row, err := s.qv2LoadPlanRow(ctx, profileID, planID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("quiz v2: plan %q not found", planID)
	}
	banks, idx, err := s.qv2BanksFor(ctx, profileID)
	if err != nil {
		return nil, err
	}
	snap, err := s.qv2LoadSnapshot(ctx, profileID)
	if err != nil {
		return nil, err
	}
	planDTO := row.qv2PlanDTO()
	scope, err := qv2ResolvePlanScope(ctx, banks, idx, planDTO)
	if err != nil {
		return nil, err
	}
	env, err := s.qv2BuildPlanComputeEnv(ctx, profileID, snap)
	if err != nil {
		return nil, err
	}
	facts, err := banks.scopeFacts(ctx, env.qids)
	if err != nil {
		return nil, err
	}
	env.facts = facts
	planDTO, usage, err := s.qv2PlanProgressWithEnv(ctx, banks, profileID, *row, snap, scope, env, false)
	if err != nil {
		return nil, err
	}
	prefs := env.prefs

	excludeList := make([]string, 0, len(exclude))
	excludeSet := make(map[string]struct{}, len(exclude))
	for _, raw := range exclude {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		qid := strings.TrimSpace(raw)
		if qid == "" {
			continue
		}
		if _, dup := excludeSet[qid]; dup {
			continue
		}
		excludeSet[qid] = struct{}{}
		excludeList = append(excludeList, qid)
		if len(excludeList) >= 120 {
			break
		}
	}

	var due []string
	excludedDue := 0
	if kind != qv2QueueKindNew {
		if len(excludeList) > 0 {
			due = make([]string, 0, len(usage.Due))
			for _, qid := range usage.Due {
				if _, ex := excludeSet[qid]; ex {
					excludedDue++
					continue
				}
				due = append(due, qid)
			}
		} else {
			due = usage.Due
		}
	}
	excludedNew := 0
	if kind != qv2QueueKindReview && len(excludeList) > 0 {
		if scopeFacts, ferr := banks.scopeFacts(ctx, excludeList); ferr == nil {
			for _, qid := range excludeList {
				if _, isDup := snap.dups[qid]; isDup {
					continue
				}
				if _, hasCard := snap.cards[qid]; hasCard {
					continue
				}
				if st, ok := snap.states[qid]; ok && st.Attempts > 0 {
					continue
				}
				if f, ok := scopeFacts[qid]; ok && (scope == nil || scope.matcher == nil || scope.matcher.matches(f)) {
					excludedNew++
				}
			}
		}
	}

	remNew := max(0, planDTO.TodayRemNew)
	totalDueRem := max(0, planDTO.TodayRemReview)
	fetchDue := due
	fetchNew := remNew
	switch kind {
	case qv2QueueKindNew:
		fetchDue = nil
		fetchNew = min(remNew, qv2QueueMaxItems)
	case qv2QueueKindReview:
		if len(fetchDue) > qv2QueueMaxItems {
			fetchDue = fetchDue[:qv2QueueMaxItems]
		}
	default:
		if len(fetchDue)+fetchNew > qv2QueueMaxItems {
			half := qv2QueueMaxItems / 2
			dueCap := min(len(fetchDue), max(half, qv2QueueMaxItems-min(fetchNew, half)))
			fetchDue = fetchDue[:dueCap]
			fetchNew = min(fetchNew, qv2QueueMaxItems-len(fetchDue))
		}
	}

	var dedup *qv2SimDedupTracker
	if kind != qv2QueueKindReview && prefs.ExpSimDedupEnabled {
		dedup = s.qv2NewSimDedupTracker(ctx, banks, snap, usage, prefs)
	}
	fresh := qv2FreshPlan{}
	if kind != qv2QueueKindReview {
		fresh, err = s.qv2ScheduleFreshWithDedup(ctx, banks, idx, scope, planDTO, snap, usage, fetchNew, excludeList, dedup)
		if err != nil {
			return nil, err
		}
	}

	reviewBlocks := qv2ReviewBlocks(fetchDue, usage.Facts, planDTO.ReviewInterleave, planDTO.BatchSize)
	reviewOrder := make([]string, 0, len(fetchDue))
	for _, block := range reviewBlocks {
		reviewOrder = append(reviewOrder, block...)
	}

	var order []string
	switch kind {
	case qv2QueueKindNew:
		order = fresh.QIDs
	case qv2QueueKindReview:
		order = reviewOrder
	default:
		order = qv2InterleaveBlocks(reviewBlocks, fresh.Blocks)
	}
	groupOf := make(map[string]string, len(order))
	var rows []qv2QuestionRow
	if len(order) > 0 {
		loaded, err := banks.loadByQIDs(ctx, order)
		if err != nil {
			return nil, err
		}
		byQID := make(map[string]qv2QuestionRow, len(loaded))
		for _, r := range loaded {
			byQID[r.QID] = r
			if strings.TrimSpace(r.GroupKey) != "" {
				groupOf[r.QID] = r.GroupKey
			}
		}
		order = qv2GroupAdjacent(order, groupOf)
		rows = make([]qv2QuestionRow, 0, len(order))
		for _, qid := range order {
			if r, ok := byQID[qid]; ok {
				rows = append(rows, r)
			}
		}
	}
	questions, err := s.qv2Decorate(ctx, profileID, banks, rows)
	if err != nil {
		return nil, err
	}
	remNewAfter := 0
	remReviewAfter := 0
	if kind == qv2QueueKindNew || kind == qv2QueueKindAll {
		remNewAfter = max(0, remNew-len(fresh.QIDs)-excludedNew)
	}
	if kind == qv2QueueKindReview || kind == qv2QueueKindAll {
		remReviewAfter = max(0, totalDueRem-len(fetchDue)-excludedDue)
	}
	totalRemaining := remNewAfter + remReviewAfter
	resp := &dto.QuizPlanQueueResp{
		Plan:            planDTO,
		ReviewCount:     len(fetchDue),
		NewCount:        len(fresh.QIDs),
		SoftOverflow:    fresh.SoftOverflow,
		SoftOverflowAt:  qv2SoftOverflowIndex(order, groupOf, fresh, fetchNew),
		Questions:       questions,
		RemainingNew:    remNewAfter,
		RemainingReview: remReviewAfter,
		TotalRemaining:  totalRemaining,
		HasMore:         totalRemaining > 0,
	}
	if dedup != nil && len(dedup.skipped) > 0 {
		resp.SimDupSkipped = dedup.skipped
	}
	return resp, nil
}

// GetPlanExtraGroup draws an extra group of unlearned new questions (temporarily breaking through
// daily_new) and fills any shortfall with overdue/overflow reviews. HasMore is always false.
//
// GetPlanExtraGroup 抽取一组加餐新题（临时突破 daily_new），不足时用逾期/溢出复习补齐；HasMore 恒为 false。
func (s *QuizV2Service) GetPlanExtraGroup(ctx context.Context, profileID, planID string, size int) (*dto.QuizPlanQueueResp, error) {
	profileID = strings.TrimSpace(profileID)
	row, err := s.qv2LoadPlanRow(ctx, profileID, planID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("quiz v2: plan %q not found", planID)
	}
	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	if size <= 0 {
		size = prefs.ExtraGroupSize
	}
	size = qv2ClampInt(size, 5, 20)
	banks, idx, err := s.qv2BanksFor(ctx, profileID)
	if err != nil {
		return nil, err
	}
	snap, err := s.qv2LoadSnapshot(ctx, profileID)
	if err != nil {
		return nil, err
	}
	planDTO := row.qv2PlanDTO()
	scope, err := qv2ResolvePlanScope(ctx, banks, idx, planDTO)
	if err != nil {
		return nil, err
	}
	planDTO, usage, err := s.qv2PlanProgress(ctx, banks, profileID, *row, snap, scope, false)
	if err != nil {
		return nil, err
	}
	var dedup *qv2SimDedupTracker
	if prefs.ExpSimDedupEnabled {
		dedup = s.qv2NewSimDedupTracker(ctx, banks, snap, usage, prefs)
	}
	fresh, err := s.qv2ScheduleFreshWithDedup(ctx, banks, idx, scope, planDTO, snap, usage, size, nil, dedup)
	if err != nil {
		return nil, err
	}
	need := max(0, size-len(fresh.QIDs))
	var reviewOrder []string
	var reviewBlocks [][]string
	if need > 0 {
		now := time.Now().Unix()
		dueAll := make([]string, 0, len(snap.due))
		for qid := range snap.due {
			if _, isDup := snap.dups[qid]; isDup {
				continue
			}
			if _, inScope := usage.Facts[qid]; !inScope {
				continue
			}
			dueAll = append(dueAll, qid)
		}
		qv2SortDueQIDs(dueAll, snap, now)
		if len(dueAll) > need {
			dueAll = dueAll[:need]
		}
		reviewBlocks = qv2ReviewBlocks(dueAll, usage.Facts, planDTO.ReviewInterleave, planDTO.BatchSize)
		reviewOrder = make([]string, 0, len(dueAll))
		for _, block := range reviewBlocks {
			reviewOrder = append(reviewOrder, block...)
		}
	}
	var order []string
	switch {
	case len(reviewOrder) == 0:
		order = fresh.QIDs
	case len(fresh.QIDs) == 0:
		order = reviewOrder
	default:
		order = qv2InterleaveBlocks(reviewBlocks, fresh.Blocks)
	}
	groupOf := make(map[string]string, len(order))
	var rows []qv2QuestionRow
	if len(order) > 0 {
		loaded, err := banks.loadByQIDs(ctx, order)
		if err != nil {
			return nil, err
		}
		byQID := make(map[string]qv2QuestionRow, len(loaded))
		for _, r := range loaded {
			byQID[r.QID] = r
			if strings.TrimSpace(r.GroupKey) != "" {
				groupOf[r.QID] = r.GroupKey
			}
		}
		order = qv2GroupAdjacent(order, groupOf)
		rows = make([]qv2QuestionRow, 0, len(order))
		for _, qid := range order {
			if r, ok := byQID[qid]; ok {
				rows = append(rows, r)
			}
		}
	}
	questions, err := s.qv2Decorate(ctx, profileID, banks, rows)
	if err != nil {
		return nil, err
	}
	resp := &dto.QuizPlanQueueResp{
		Plan:           planDTO,
		ReviewCount:    len(reviewOrder),
		NewCount:       len(fresh.QIDs),
		SoftOverflow:   fresh.SoftOverflow,
		SoftOverflowAt: qv2SoftOverflowIndex(order, groupOf, fresh, size),
		Questions:      questions,
		HasMore:        false,
		IsExtraGroup:   true,
	}
	if dedup != nil && len(dedup.skipped) > 0 {
		resp.SimDupSkipped = dedup.skipped
	}
	return resp, nil
}

// qv2SoftOverflowIndex locates the case cluster that crossed the quota in the final queue.
//
// The index is the position of the crossing group's first member, not the position the quota ran
// out at: a case cluster is handed out whole, so the reader enters the closing case at its first
// question — which is what makes "quota done, one last shared case ahead" show up exactly where
// that case starts and never above the queue.
//
// Zero is returned when nothing crossed, and the caller only reads it when SoftOverflow is true,
// so "the crossing case is the very first block" and "nothing overflowed" stay distinguishable.
//
// qv2SoftOverflowIndex 在最终队列里定位越界的那套病例。
//
// 下标是越界题组首个成员的位置，而不是配额用完的位置：病例串是整接发出的，因此读者是在它的
// 第一道题处进入那套收尾病例——这正是「配额已学完，接下来是最后一套共用病例」恰好出现在那套
// 病例开始之处、而绝不会出现在队列开头的原因。
//
// 没有越界时返回 0，而调用方只在 SoftOverflow 为真时才读它——于是「越界病例就是第一块」与
// 「没有溢出」仍然可以区分。
func qv2SoftOverflowIndex(order []string, groupOf map[string]string, fresh qv2FreshPlan, quota int) int {
	if !fresh.SoftOverflow {
		return 0
	}
	if key := strings.TrimSpace(fresh.OverflowGroupKey); key != "" {
		for i, qid := range order {
			if groupOf[qid] == key {
				return i
			}
		}
	}
	// A crossing with no group behind it cannot happen through qv2ScheduleFresh, but a caller that
	// hands in a hand-built plan can still reach here: fall back to the quota itself.
	//
	// 没有题组的越界在 qv2ScheduleFresh 里不会发生，但传入手工构建计划的调用方仍可能走到这里：
	// 回退到配额本身。
	return min(len(order), max(0, quota))
}

// ── Mock exams ───────────────────────────────────────────────────────────────────────────

// StartExam assembles a paper. The paper is not stored yet: an abandoned exam must not appear
// in history, and the submit request carries everything needed to grade it.
//
// StartExam 组装一份试卷。此时还不落库：中途放弃的模考不该出现在历史里，
// 而提交请求本身携带了判分所需的一切。
func (s *QuizV2Service) StartExam(ctx context.Context, profileID string, req dto.QuizExamStartReq) (*dto.QuizExamStartResp, error) {
	banks, idx, err := s.qv2BanksFor(ctx, profileID)
	if err != nil {
		return nil, err
	}
	w := &qv2Where{}
	if req.Scope != nil && (len(req.Scope.Banks) > 0 || len(req.Scope.Subjects) > 0 || len(req.Scope.Chapters) > 0) {
		scope := dto.QuizPlanScope{
			Banks:    qv2TrimList(req.Scope.Banks),
			Subjects: qv2TrimList(req.Scope.Subjects),
			Chapters: qv2TrimList(req.Scope.Chapters),
		}
		if len(scope.Banks) > 0 {
			allCustom := true
			for _, b := range scope.Banks {
				if !qv2IsCustomBankKey(b) {
					allCustom = false
					break
				}
			}
			if allCustom {
				banks = banks.customOnly()
			}
		}
		qv2ApplyScope(w, "", scope, idx)
	} else {
		if qv2IsCustomBankKey(req.Bank) {
			banks = banks.customOnly()
		}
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
	}
	qv2ApplyModes(w, req.QModes, req.TypeStrs)

	qids, err := banks.candidateQIDs(ctx, w, qv2DefaultOrder)
	if err != nil {
		return nil, err
	}
	// Exclude is_dup == 1 from mock exam papers (strictly is_dup = 1).
	//
	// 从模考试卷中排除 is_dup == 1（严格只排除 is_dup = 1）。
	if dupSet, derr := s.qv2QIDSet(ctx,
		`SELECT qid FROM quiz_user_state WHERE profile_id = ? AND is_dup = 1`, profileID); derr == nil && len(dupSet) > 0 {
		filtered := make([]string, 0, len(qids))
		for _, qid := range qids {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if _, isDup := dupSet[qid]; isDup {
				continue
			}
			filtered = append(filtered, qid)
		}
		qids = filtered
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
	rows, err := banks.loadByQIDs(ctx, qids)
	if err != nil {
		return nil, err
	}
	questions, err := s.qv2Decorate(ctx, profileID, banks, rows)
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
	banks, _, err := s.qv2BanksFor(ctx, profileID)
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

	rows, err := banks.loadByQIDs(ctx, qids)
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
	db, err := s.writeDB()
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
	s.bumpProfileVersion(profileID)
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
		if err := s.qv2SaveCard(ctx, profileID, q.QID, card); err != nil {
			return err
		}
		s.bumpProfileVersion(profileID)
		return nil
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
	if err := s.qv2SaveCard(ctx, profileID, q.QID, fresh); err != nil {
		return err
	}
	s.bumpProfileVersion(profileID)
	return nil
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
	banks, idx, err := s.qv2BanksFor(ctx, profileID)
	if err != nil {
		return nil, err
	}
	scope, err := qv2ResolvePlanScope(ctx, banks, idx, row.qv2PlanDTO())
	if err != nil {
		return nil, err
	}
	env, err := s.qv2BuildPlanComputeEnv(ctx, profileID, snap)
	if err != nil {
		return nil, err
	}
	planDTO, usage, err := s.qv2PlanProgressWithEnv(ctx, banks, profileID, *row, snap, scope, env, false)
	if err != nil {
		return nil, err
	}
	now := env.now
	nextRefresh := env.nextRefresh

	due := make([]string, 0, len(snap.due))
	for qid := range snap.due {
		if _, ok := usage.Facts[qid]; ok {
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
	planDTO, _, err = s.qv2PlanProgressWithEnv(ctx, banks, profileID, *row, after, scope, env, false)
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

// ── M10 forecast: QMC branches, time budget and back-pressure ─────────────────────────────

const (
	// qv2ForecastMinDays / qv2ForecastMaxDays are the supported horizon. The ceiling is 90 days:
	// a longer window would simulate a schedule nobody can reason about, and the daily buckets
	// past a quarter are dominated by the 365-day interval cap anyway.
	//
	// qv2ForecastMinDays / qv2ForecastMaxDays 是支持的窗口。上限 90 天：更长的窗口只会推演一份
	// 没人能理解的调度，而过了季度之后的日桶早已被 365 天间隔上限主导。
	qv2ForecastMinDays = 1
	qv2ForecastMaxDays = 90
	// qv2ForecastFallbackDays is the horizon for a plan with no deadline: long enough to show a
	// quarter of load, short enough to stay a preview.
	//
	// qv2ForecastFallbackDays 是没有截止日的计划所用的窗口：长到能看出一个季度的负荷，短到仍只是预览。
	qv2ForecastFallbackDays = 60
	// qv2ForecastObservationDays is the cold-start threshold. Below it the reader's own history is
	// too thin to describe a distribution, so the presets drive the branches instead of a
	// fabricated personal curve.
	//
	// qv2ForecastObservationDays 是冷启动阈值。低于它时读者自己的历史太薄，无法描述一个分布，
	// 因此由预设驱动分支，而不是伪造一条个人曲线。
	qv2ForecastObservationDays = 14
	// qv2ForecastMaxSimCards bounds the simulated card set. The forecast is a preview, not an
	// audit: the soonest-due cards are the ones that shape the next 90 days.
	//
	// qv2ForecastMaxSimCards 限制参与推演的卡片数。预测是预览而不是审计：真正塑造未来 90 天的
	// 就是最近到期的这些卡片。
	qv2ForecastMaxSimCards = 2000
	// qv2ForecastSampleLimit bounds the review-log sample the time-cost statistics read.
	//
	// qv2ForecastSampleLimit 限制耗时统计读取的复习日志样本数。
	qv2ForecastSampleLimit = 500
	// qv2QMCGoldenStep is the one-dimensional golden-ratio low-discrepancy step. Mapping k times
	// this constant into [0,1) gives a deterministic sequence whose empirical CDF converges as fast
	// as a few thousand random draws — with zero seed and therefore zero run-to-run jitter.
	//
	// qv2QMCGoldenStep 是一维黄金分割低差异步长。把 k 乘以这个常数再取小数部分，得到的确定性序列
	// 其经验 CDF 收敛速度与数千次随机抽样相当——而且没有种子，因此也没有逐次抖动。
	qv2QMCGoldenStep = 0.6180339887498949
	// qv2BackpressureDamping is the 30% ceiling on how much of daily_new one adjustment may give up.
	// A bigger single step would be a different plan, not a pressure valve.
	//
	// qv2BackpressureDamping 是单次调整可以牺牲的 daily_new 比例上限（30%）。更大的一步就是换计划，
	// 而不是泄压。
	qv2BackpressureDamping = 0.30
	// qv2BackpressurePressureDays is how many consecutive active days must show pressure before any
	// advice is offered.
	//
	// qv2BackpressurePressureDays 是要连续多少个活跃日显示压力才给出建议。
	qv2BackpressurePressureDays = 3
	// qv2BackpressureCompletionFloor is the completion rate below which a day counts as unfinished.
	//
	// qv2BackpressureCompletionFloor 是一天被算作未完成的完课率下限。
	qv2BackpressureCompletionFloor = 0.70
	// qv2ForecastFlagMask is the flag bits that disqualify an elapsed time from the cost statistics:
	// fast_answer, very_fast, anomaly, client_clock_mismatch and elapsed_capped.
	//
	// elapsed_capped belongs here for the same reason as the other four: a reader who left the
	// tab open for four minutes did not spend four minutes on the question, and letting that
	// sample into the mean would move every future time estimate.
	//
	// qv2ForecastFlagMask 是使一条耗时失去统计资格的标志位：fast_answer、very_fast、anomaly、
	// client_clock_mismatch 与 elapsed_capped。
	//
	// elapsed_capped 与其余四个同理：一个把标签页晾了四分钟的读者并没有在那道题上花四分钟，
	// 放它进均值会挪动此后每一个时间估算。
	qv2ForecastFlagMask = qv2FlagFastAnswer | qv2FlagVeryFast | qv2FlagAnomaly |
		qv2FlagClockMismatch | qv2FlagElapsedCapped
)

// The three cold-start presets. They are the only numbers in M10 that are not derived from the
// reader's own data, and they are stated as such in the response.
//
// 三条冷启动预设。它们是 M10 里唯一不来自读者自身数据的数字，而响应里也如实标明这一点。
const (
	qv2ForecastPresetEasyKey      = "easy"
	qv2ForecastPresetStandardKey  = "standard"
	qv2ForecastPresetStressKey    = "stress"
	qv2ForecastPresetEasyRate     = 0.80
	qv2ForecastPresetStandardRate = 0.65
	qv2ForecastPresetStressRate   = 0.50
)

// qv2ForecastDay is one day of the simulation window: where it starts and which study day it is.
//
// qv2ForecastDay 是推演窗口中的一天：它从何时开始，以及它是哪个学习日。
type qv2ForecastDay struct {
	Start int64
	Ymd   string
}

// qv2ForecastSimCard is one card the simulation may schedule.
//
// qv2ForecastSimCard 是推演可能调度到的一张卡片。
type qv2ForecastSimCard struct {
	QID  string
	Card FSRSCard
}

// qv2ForecastHorizon resolves the simulation window: an explicit width wins, then the plan's
// deadline, then the 60-day fallback.
//
// qv2ForecastHorizon 决定推演窗口：显式宽度优先，其次是计划的截止日，最后是 60 天兜底。
func qv2ForecastHorizon(deadlineAt, now int64, days int) int {
	if days > 0 {
		return qv2ClampInt(days, qv2ForecastMinDays, qv2ForecastMaxDays)
	}
	if deadlineAt > now {
		remaining := int(math.Ceil(float64(deadlineAt-now) / float64(fsrsDaySeconds)))
		return qv2ClampInt(remaining, qv2ForecastMinDays, qv2ForecastMaxDays)
	}
	return qv2ForecastFallbackDays
}

// qv2Percentile is the linear-interpolation percentile of a sample. It is the one quantile
// definition used by every statistic here, so the Tukey fence and the budget range agree.
//
// qv2Percentile 是样本的线性插值分位数。这里每个统计量都用同一个分位数定义，因此 Tukey 围栏与
// 预算区间彼此一致。
func qv2Percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	if len(sorted) == 1 {
		return sorted[0]
	}
	pos := fsrsClamp(p, 0, 1) * float64(len(sorted)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	frac := pos - float64(lo)
	return sorted[lo] + (sorted[hi]-sorted[lo])*frac
}

// qv2TukeyMean is the winsorized mean of a sample: every value above Q3+3·IQR is replaced by that
// fence before averaging. One tab left open for an hour must not move the per-question cost, and
// a fence at three IQRs above the third quartile is the standard non-parametric way to say so.
//
// qv2TukeyMean 是样本的截尾均值：所有高于 Q3+3·IQR 的值在求平均前被替换为该围栏值。一个开着不管
// 一小时的标签页绝不能移动单题耗时，而第三四分位以上三个四分位距的围栏正是表达这件事的标准
// 非参数做法。
func qv2TukeyMean(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	q1 := qv2Percentile(values, 0.25)
	q3 := qv2Percentile(values, 0.75)
	fence := q3 + 3*(q3-q1)
	sum := 0.0
	for _, v := range values {
		sum += math.Min(v, fence)
	}
	return sum / float64(len(values))
}

// qv2QMCGrade maps the k-th answer onto a grade by looking up the branch's CDF at the k-th point of
// the golden-ratio sequence. It is the whole reason the forecast is deterministic: the same card,
// the same day and the same distribution always produce the same grade.
//
// qv2QMCGrade 用黄金分割序列的第 k 个点在该分支 CDF 上查表，把第 k 次作答映射成一个评分。这正是
// 预测确定性的全部来源：同样的卡片、同样的一天、同样的分布，永远产出同样的评分。
func qv2QMCGrade(dist [5]float64, k int) int {
	u := math.Mod(float64(k)*qv2QMCGoldenStep, 1.0)
	acc := 0.0
	for i, p := range dist {
		acc += p
		if u < acc {
			return i + 1
		}
	}
	return GradeEasy
}

// qv2ForecastPresetDistribution turns a preset's clean-correct rate into a grade distribution. The
// shape is part of the preset's meaning: most clean correct answers are "good", a few are "easy"
// and a tenth are lucky guesses, while most misses are "don't know".
//
// qv2ForecastPresetDistribution 把预设的干净答对率变成评分分布。形态是预设含义的一部分：干净答对的
// 大多数是「会」，少数是「简单」，十分之一是蒙对；而失误大多数是「不会」。
func qv2ForecastPresetDistribution(rate float64) [5]float64 {
	rate = fsrsClamp(rate, 0, 1)
	wrong := 1 - rate
	return [5]float64{
		wrong * 0.8, // 1 不会 / again
		rate * 0.1,  // 2 蒙对 / guess
		wrong * 0.2, // 3 部分会 / partial
		rate * 0.75, // 4 会 / good
		rate * 0.15, // 5 简单 / easy
	}
}

// qv2ForecastCorrectMass is the probability a distribution answers correctly, in the same sense the
// daily accuracy column uses: everything except "don't know" and "partial".
//
// qv2ForecastCorrectMass 是分布答对的概率，与日正确率列的含义一致：除「不会」与「部分会」之外的全部。
func qv2ForecastCorrectMass(dist [5]float64) float64 {
	return fsrsClamp(1-dist[0]-dist[2], 0, 1)
}

// qv2ForecastShiftAccuracy moves a distribution to a target accuracy by trading mass between
// "don't know" and "good". The empirical shape is preserved and only the level moves, which is
// what a branch is: the same reader on a better or a worse day.
//
// qv2ForecastShiftAccuracy 通过在「不会」与「会」之间转移质量，把一个分布移到目标正确率。经验形态
// 保持不变，只有水平移动，这正是分支的含义：同一个读者在更好或更差的一天。
func qv2ForecastShiftAccuracy(dist [5]float64, target float64) [5]float64 {
	out := dist
	delta := fsrsClamp(target, 0, 1) - qv2ForecastCorrectMass(out)
	if delta > 0 {
		move := math.Min(delta, out[0])
		out[0] -= move
		out[3] += move
	} else if delta < 0 {
		move := math.Min(-delta, out[3])
		out[3] -= move
		out[0] += move
	}
	return out
}

// qv2ForecastPresetDTOs renders the three presets, marking the one the branches were run with.
//
// qv2ForecastPresetDTOs 渲染三条预设，并标记分支实际使用的那一条。
func qv2ForecastPresetDTOs(selected string) []dto.QuizForecastPresetDTO {
	return []dto.QuizForecastPresetDTO{
		{Key: qv2ForecastPresetEasyKey, Label: "轻松档（时间充裕）", CorrectRate: qv2ForecastPresetEasyRate, Selected: selected == qv2ForecastPresetEasyKey},
		{Key: qv2ForecastPresetStandardKey, Label: "标准档", CorrectRate: qv2ForecastPresetStandardRate, Selected: selected == qv2ForecastPresetStandardKey},
		{Key: qv2ForecastPresetStressKey, Label: "承压档（考前冲刺）", CorrectRate: qv2ForecastPresetStressRate, Selected: selected == qv2ForecastPresetStressKey},
	}
}

// qv2ForecastActiveDays counts the profile's non-flashback active study days. quiz_profile_daily_stats
// only ever receives non-flashback submissions, so the count is exactly the one the cold-start rule
// is written against.
//
// qv2ForecastActiveDays 统计该档案的非回闪活跃学习日。quiz_profile_daily_stats 只接收非回闪提交，
// 因此这个计数正好是冷启动规则所依据的那一个。
func (s *QuizV2Service) qv2ForecastActiveDays(ctx context.Context, profileID string) (int, error) {
	db, err := s.readDB()
	if err != nil {
		return 0, err
	}
	// #14: the cold-start gate of the seven-day schedule counts the profile's distinct active
	// study days across the whole site, not just the rows of one aggregate table. A day the reader
	// only studied through a plan log is still a day they studied, and counting it twice (once in
	// each table) must not happen either — hence the UNION.
	//
	// #14：七日课表的冷启动门统计该档案在全站范围内的不同活跃学习日，而不只是一张聚合表的行。
	// 读者只通过计划日志学习的那一天仍然是学习过的一天，而且它也不能被数两次（两张表各一次）——
	// 这正是用 UNION 的原因。
	var n int
	err = db.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT day_ymd) FROM (
		   SELECT day_ymd FROM quiz_profile_daily_stats WHERE profile_id = ? AND attempts > 0
		   UNION
		   SELECT day_ymd FROM quiz_plan_daily_logs WHERE profile_id = ?
		             AND (new_done + review_done) > 0
		 )`, profileID, profileID).Scan(&n)
	return n, err
}

// qv2ForecastGradeDistributions reads the reader's own grade histograms, split into first-learn
// (state_before = 0 or stability_before <= 0) and review. The split is the whole point: a new
// question and a matured card fail in different ways, and one pooled histogram would blur both.
//
// qv2ForecastGradeDistributions 读取读者自己的评分直方图，按首学（state_before = 0 或
// stability_before <= 0）与复习分开。这个划分正是要点：新题与成熟卡的失败方式不同，合并成一份直方图
// 会把两者都模糊掉。
func (s *QuizV2Service) qv2ForecastGradeDistributions(ctx context.Context, profileID string) (newDist, revDist [5]float64, ok bool) {
	db, err := s.readDB()
	if err != nil {
		return newDist, revDist, false
	}
	rows, err := db.QueryContext(ctx,
		`SELECT CASE WHEN state_before = 0 OR stability_before <= 0 THEN 0 ELSE 1 END AS kind,
		        grade, COUNT(*)
		   FROM quiz_review_log
		  WHERE profile_id = ? AND is_flashback = 0 AND grade BETWEEN 1 AND 5
		  GROUP BY kind, grade`, profileID)
	if err != nil {
		return newDist, revDist, false
	}
	defer rows.Close()
	newTotal, revTotal := 0, 0
	for rows.Next() {
		var kind, grade, count int
		if err := rows.Scan(&kind, &grade, &count); err != nil {
			return newDist, revDist, false
		}
		if grade < 1 || grade > 5 {
			continue
		}
		if kind == 0 {
			newDist[grade-1] += float64(count)
			newTotal += count
		} else {
			revDist[grade-1] += float64(count)
			revTotal += count
		}
	}
	if err := rows.Err(); err != nil {
		return newDist, revDist, false
	}
	if newTotal > 0 {
		for i := range newDist {
			newDist[i] /= float64(newTotal)
		}
	}
	if revTotal > 0 {
		for i := range revDist {
			revDist[i] /= float64(revTotal)
		}
	}
	// One side may be empty (a reader who has only ever reviewed, or only ever learned). The other
	// side's shape is a better guess than a preset, and the caller falls back to the preset only
	// when both are empty.
	//
	// 可能有一侧为空（只复习过、或只首学过）。另一侧的形态比预设更可信，只有当两侧都为空时
	// 调用方才回退到预设。
	if newTotal == 0 && revTotal > 0 {
		newDist = revDist
	}
	if revTotal == 0 && newTotal > 0 {
		revDist = newDist
	}
	return newDist, revDist, newTotal > 0 || revTotal > 0
}

// qv2ForecastAccuracyQuartiles reads the last 14 active days' accuracy and returns its P25/P50/P75.
// Those three levels are what the stress, base and optimistic branches are shifted to.
//
// qv2ForecastAccuracyQuartiles 读取最近 14 个活跃日的正确率并返回其 P25/P50/P75。这三个水平正是承压、
// 基准与乐观分支被移动到的目标。
func (s *QuizV2Service) qv2ForecastAccuracyQuartiles(ctx context.Context, profileID string) (p25, p50, p75 float64, ok bool) {
	db, err := s.readDB()
	if err != nil {
		return 0, 0, 0, false
	}
	rows, err := db.QueryContext(ctx,
		`SELECT correct_count, attempts FROM quiz_profile_daily_stats
		  WHERE profile_id = ? AND attempts > 0
		  ORDER BY day_ymd DESC LIMIT ?`, profileID, qv2ForecastObservationDays)
	if err != nil {
		return 0, 0, 0, false
	}
	defer rows.Close()
	values := make([]float64, 0, qv2ForecastObservationDays)
	for rows.Next() {
		var correct, attempts int
		if err := rows.Scan(&correct, &attempts); err != nil {
			return 0, 0, 0, false
		}
		if attempts <= 0 {
			continue
		}
		values = append(values, fsrsClamp(float64(correct)/float64(attempts), 0, 1))
	}
	if err := rows.Err(); err != nil || len(values) == 0 {
		return 0, 0, 0, false
	}
	return qv2Percentile(values, 0.25), qv2Percentile(values, 0.50), qv2Percentile(values, 0.75), true
}

// qv2ForecastTimeCost returns the Tukey-winsorized per-question cost of a new question and of a
// review. Rows with a non-positive elapsed time or with any of the five disqualifying flags are
// dropped before the fence is computed: a two-second click is not evidence about reading speed, and
// neither is a four-minute tab left open capped to the type's ceiling.
//
// qv2ForecastTimeCost 返回新题与复习题的 Tukey 截尾单题耗时。非正耗时或带五个取消资格标志的行在计算
// 围栏之前就被剔除：两秒钟的一次点击不是关于阅读速度的证据，一个晾了四分钟、被封顶到题型上限的
// 标签页也不是。
func (s *QuizV2Service) qv2ForecastTimeCost(ctx context.Context, profileID string) (avgNew, avgRev int64) {
	db, err := s.readDB()
	if err != nil {
		return 0, 0
	}
	rows, err := db.QueryContext(ctx,
		`SELECT CASE WHEN state_before = 0 OR stability_before <= 0 THEN 0 ELSE 1 END AS kind,
		        elapsed_ms
		   FROM quiz_review_log
		  WHERE profile_id = ? AND is_flashback = 0 AND elapsed_ms > 0
		    AND (flags & ?) = 0
		  ORDER BY at DESC LIMIT ?`, profileID, qv2ForecastFlagMask, qv2ForecastSampleLimit)
	if err != nil {
		return 0, 0
	}
	defer rows.Close()
	newVals := make([]float64, 0, qv2ForecastSampleLimit)
	revVals := make([]float64, 0, qv2ForecastSampleLimit)
	for rows.Next() {
		var kind int
		var ms int64
		if err := rows.Scan(&kind, &ms); err != nil {
			return 0, 0
		}
		if kind == 0 {
			newVals = append(newVals, float64(ms))
		} else {
			revVals = append(revVals, float64(ms))
		}
	}
	return int64(math.Round(qv2TukeyMean(newVals))), int64(math.Round(qv2TukeyMean(revVals)))
}

// qv2ForecastDailyBudget returns the P50/P75 of the last 14 active days' valid study time. It reads
// the daily aggregate and never the review log: the forecast has a 30-second budget and a full log
// scan would fight the live writer for the lock.
//
// qv2ForecastDailyBudget 返回最近 14 个活跃日有效学习时长的 P50/P75。它读日级聚合而绝不扫复习日志：
// 预测有 30 秒预算，而全表扫会与线上写入抢锁。
func (s *QuizV2Service) qv2ForecastDailyBudget(ctx context.Context, profileID string) (p50, p75 int64) {
	db, err := s.readDB()
	if err != nil {
		return 0, 0
	}
	rows, err := db.QueryContext(ctx,
		`SELECT valid_elapsed_ms FROM quiz_profile_daily_stats
		  WHERE profile_id = ? AND valid_elapsed_ms > 0
		  ORDER BY day_ymd DESC LIMIT ?`, profileID, qv2ForecastObservationDays)
	if err != nil {
		return 0, 0
	}
	defer rows.Close()
	values := make([]float64, 0, qv2ForecastObservationDays)
	for rows.Next() {
		var ms int64
		if err := rows.Scan(&ms); err != nil {
			return 0, 0
		}
		values = append(values, float64(ms))
	}
	return int64(math.Round(qv2Percentile(values, 0.50))), int64(math.Round(qv2Percentile(values, 0.75)))
}

// qv2ForecastSimulate runs one branch. For every day it answers whatever fell due plus that day's
// new questions, mapping each answer onto a grade through the branch's CDF and updating the card
// with FSRSScheduleV2Pure — the same pure function the live grader calls, so the preview cannot
// drift away from the scheduler it is previewing.
//
// qv2ForecastSimulate 跑一条分支。每一天它作答当天到期的全部卡片加上当天的新题，每次作答通过该分支的
// CDF 映射成一个评分，并用 FSRSScheduleV2Pure 更新卡片——与线上判分调用的是同一个纯函数，因此预览
// 不会偏离它所预览的那个调度器。
func qv2ForecastSimulate(profileID string, cards []qv2ForecastSimCard, dailyNew int,
	days []qv2ForecastDay, newDist, revDist [5]float64, rTarget float64, unlearned int) []dto.QuizPlanForecastDayDTO {

	sim := make([]FSRSCard, len(cards), len(cards)+dailyNew*len(days))
	qids := make([]string, len(cards), len(cards)+dailyNew*len(days))
	for i, c := range cards {
		sim[i] = c.Card
		qids[i] = c.QID
	}
	remainingNew := max(0, unlearned)
	out := make([]dto.QuizPlanForecastDayDTO, 0, len(days))
	// The sequence starts at k=1 rather than k=0: u_0 would be exactly 0, which lands on the first
	// bin of every distribution and would make the first simulated answer of every forecast a lapse.
	//
	// 序列从 k=1 而不是 k=0 开始：u_0 恰好是 0，会落在每个分布的第一个桶上，使每次预测的第一次推演
	// 作答都变成遗忘。
	k := 1
	for i, day := range days {
		nextRefresh := day.Start + fsrsDaySeconds
		if i+1 < len(days) {
			nextRefresh = days[i+1].Start
		}
		due := 0
		for idx := range sim {
			if sim[idx].GraduatedReason != "" || sim[idx].DueAt > day.Start {
				continue
			}
			due++
			grade := qv2QMCGrade(revDist, k)
			k++
			sim[idx], _ = FSRSScheduleV2Pure(profileID, qids[idx], sim[idx], grade, fsrs5H(grade),
				day.Start, nextRefresh, rTarget, 0, false, false)
		}
		newCount := min(max(0, dailyNew), remainingNew)
		remainingNew -= newCount
		for n := 0; n < newCount; n++ {
			grade := qv2QMCGrade(newDist, k)
			k++
			// A new card joins the simulated set so its first interval can bring it back inside
			// the horizon: a question answered wrong today is due again tomorrow.
			//
			// 新卡加入推演集合，使它的首个间隔能在窗口内把它带回来：今天答错的题明天就会再到期。
			card, _ := FSRSScheduleV2Pure(profileID, "", FSRSCard{}, grade, fsrs5H(grade),
				day.Start, nextRefresh, rTarget, 0, false, false)
			sim = append(sim, card)
			qids = append(qids, "")
		}
		out = append(out, dto.QuizPlanForecastDayDTO{
			DayYmd:   day.Ymd,
			DueCount: due + newCount,
			NewAvail: newCount,
		})
	}
	return out
}

// qv2ForecastBranches builds the optimistic / base / stress triple. Before 14 active days the three
// presets drive it and the response says so; afterwards the reader's own grade histograms drive it,
// shifted to their own accuracy quartiles.
//
// qv2ForecastBranches 构建乐观 / 基准 / 承压三条分支。不足 14 个活跃日时由三条预设驱动，响应里也
// 如实说明；之后由读者自己的评分直方图驱动，并移到他自己的正确率四分位上。
func (s *QuizV2Service) qv2ForecastBranches(ctx context.Context, profileID string, cards []qv2ForecastSimCard,
	dailyNew int, days []qv2ForecastDay, rTarget float64, unlearned int) (*dto.QuizForecastBranchesDTO, bool, error) {

	activeDays, err := s.qv2ForecastActiveDays(ctx, profileID)
	if err != nil {
		return nil, false, err
	}
	if activeDays < qv2ForecastObservationDays {
		return &dto.QuizForecastBranchesDTO{
			Optimistic: qv2ForecastSimulate(profileID, cards, dailyNew, days,
				qv2ForecastPresetDistribution(qv2ForecastPresetEasyRate),
				qv2ForecastPresetDistribution(qv2ForecastPresetEasyRate), rTarget, unlearned),
			Base: qv2ForecastSimulate(profileID, cards, dailyNew, days,
				qv2ForecastPresetDistribution(qv2ForecastPresetStandardRate),
				qv2ForecastPresetDistribution(qv2ForecastPresetStandardRate), rTarget, unlearned),
			Stress: qv2ForecastSimulate(profileID, cards, dailyNew, days,
				qv2ForecastPresetDistribution(qv2ForecastPresetStressRate),
				qv2ForecastPresetDistribution(qv2ForecastPresetStressRate), rTarget, unlearned),
		}, true, nil
	}

	newDist, revDist, ok := s.qv2ForecastGradeDistributions(ctx, profileID)
	if !ok {
		newDist = qv2ForecastPresetDistribution(qv2ForecastPresetStandardRate)
		revDist = newDist
	}
	p25, p50, p75, ok := s.qv2ForecastAccuracyQuartiles(ctx, profileID)
	if !ok {
		p25, p50, p75 = qv2ForecastPresetStressRate, qv2ForecastPresetStandardRate, qv2ForecastPresetEasyRate
	}
	return &dto.QuizForecastBranchesDTO{
		Optimistic: qv2ForecastSimulate(profileID, cards, dailyNew, days,
			qv2ForecastShiftAccuracy(newDist, p75), qv2ForecastShiftAccuracy(revDist, p75), rTarget, unlearned),
		Base: qv2ForecastSimulate(profileID, cards, dailyNew, days,
			qv2ForecastShiftAccuracy(newDist, p50), qv2ForecastShiftAccuracy(revDist, p50), rTarget, unlearned),
		Stress: qv2ForecastSimulate(profileID, cards, dailyNew, days,
			qv2ForecastShiftAccuracy(newDist, p25), qv2ForecastShiftAccuracy(revDist, p25), rTarget, unlearned),
	}, false, nil
}

// qv2ForecastBackpressure turns the time statistics into a suggestion, and only when the last three
// active days actually show pressure: either every one of them finished under 70% of its quota, or
// every one finished while the due pool still overflowed. It never writes anything — the reader
// confirms it through ApplyPlanQuota.
//
// qv2ForecastBackpressure 把耗时统计变成一条建议，且只在最近三个活跃日真的显示压力时：要么三天都只
// 完成配额的 70% 以下，要么三天都完成了而到期池仍在溢出。它绝不写库——读者通过 ApplyPlanQuota 确认。
func (s *QuizV2Service) qv2ForecastBackpressure(ctx context.Context, profileID string, plan qv2PlanRow,
	avgNew, avgRev, budgetP50, budgetP75 int64, overflow bool) *dto.QuizBackpressureAdviceDTO {

	target := plan.DailyNew + plan.DailyReview
	if target <= 0 || plan.DailyNew <= 0 {
		return nil
	}
	db, err := s.readDB()
	if err != nil {
		return nil
	}
	rows, err := db.QueryContext(ctx,
		`SELECT new_done, review_done FROM quiz_plan_daily_logs
		  WHERE profile_id = ? AND plan_id = ?
		  ORDER BY day_ymd DESC LIMIT ?`, profileID, plan.PlanID, qv2BackpressurePressureDays)
	if err != nil {
		return nil
	}
	defer rows.Close()
	days, under, complete := 0, 0, 0
	for rows.Next() {
		var newDone, reviewDone int
		if err := rows.Scan(&newDone, &reviewDone); err != nil {
			return nil
		}
		days++
		if float64(newDone+reviewDone)/float64(target) < qv2BackpressureCompletionFloor {
			under++
		} else {
			complete++
		}
	}
	if days < qv2BackpressurePressureDays {
		return nil
	}
	if under != qv2BackpressurePressureDays && !(complete == qv2BackpressurePressureDays && overflow) {
		return nil
	}

	deltaNew := min(int(math.Round(qv2BackpressureDamping*float64(plan.DailyNew))), plan.DailyNew)
	if deltaNew <= 0 {
		return nil
	}
	lambda := 1.0
	if avgRev > 0 {
		lambda = fsrsClamp(float64(avgNew)/float64(avgRev), 1.0, 4.0)
	}
	deltaReview := int(math.Round(lambda * float64(deltaNew)))
	reason := fmt.Sprintf(
		"最近 %d 个活跃日完课率低于 %.0f%%：新题平均 %.1f 秒、复习平均 %.1f 秒，建议今天少做 %d 道新题，"+
			"把省下的时间换成 %d 道复习（等时长置换比 %.2f）。确认后才会生效，可一键撤销。",
		qv2BackpressurePressureDays, qv2BackpressureCompletionFloor*100,
		float64(avgNew)/1000, float64(avgRev)/1000, deltaNew, deltaReview, lambda)
	return &dto.QuizBackpressureAdviceDTO{
		DeltaNew:         deltaNew,
		DeltaReview:      deltaReview,
		Lambda:           qv2Round2(lambda),
		AvgNewMs:         avgNew,
		AvgRevMs:         avgRev,
		DailyBudgetP50Ms: budgetP50,
		DailyBudgetP75Ms: budgetP75,
		Reason:           reason,
	}
}

// GetPlanForecast buckets the plan's cards over the next days and reports the backlog that is
// already late. Day 0 holds everything due today or earlier, which is why the first bar of the
// chart is the tall one.
//
// It also runs the M10 forward simulation over the same window and, when the last three active days
// show pressure, attaches a time-budget suggestion. It is still a pure read: nothing here writes.
//
// GetPlanForecast 把计划的卡片按未来若干天分桶，并报告已经迟到的积压。第 0 天装着今天及更早
// 到期的全部卡片，这正是图表第一根柱子最高的原因。
//
// 它还在同一窗口上跑 M10 前向推演，并在最近三个活跃日显示压力时附上时间预算建议。它仍然是一次纯读取：
// 这里没有任何东西写库。
func (s *QuizV2Service) GetPlanForecast(ctx context.Context, profileID, planID string, days int) (*dto.QuizPlanForecastResp, error) {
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
	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	now := time.Now().Unix()
	days = qv2ForecastHorizon(row.DeadlineAt, now, days)
	snap, err := s.qv2LoadSnapshot(ctx, profileID)
	if err != nil {
		return nil, err
	}
	banks, idx, err := s.qv2BanksFor(ctx, profileID)
	if err != nil {
		return nil, err
	}
	planDTO := row.qv2PlanDTO()
	scope, err := qv2ResolvePlanScope(ctx, banks, idx, planDTO)
	if err != nil {
		return nil, err
	}
	usage, err := s.qv2ScopeUsage(ctx, banks, scope, snap)
	if err != nil {
		return nil, err
	}

	dayYmd, dayStart, nextRefresh := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)
	loc := qv2LoadLocation(prefs.Timezone)
	base := time.Unix(dayStart, 0).In(loc)

	out := &dto.QuizPlanForecastResp{
		PlanID:      planID,
		Days:        days,
		HorizonDays: days,
		Items:       make([]dto.QuizPlanForecastDayDTO, 0, days),
	}
	simDays := make([]qv2ForecastDay, 0, days)
	for i := 0; i < days; i++ {
		day := time.Date(base.Year(), base.Month(), base.Day()+i, 0, 0, 0, 0, loc)
		out.Items = append(out.Items, dto.QuizPlanForecastDayDTO{DayYmd: day.Format(qv2DayLayout)})
		simDays = append(simDays, qv2ForecastDay{Start: day.Unix(), Ymd: day.Format(qv2DayLayout)})
	}
	out.Items[0].DayYmd = dayYmd
	simDays[0].Ymd = dayYmd

	unlearned := max(0, scope.total-usage.DupCount-usage.Cards)
	dueInScope := len(usage.Due)
	simCards := make([]qv2ForecastSimCard, 0, usage.Cards)
	for qid := range usage.Facts {
		if err := ctx.Err(); err != nil {
			return nil, err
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
		if idx >= 0 && idx < days {
			out.Items[idx].DueCount++
		}
		simCards = append(simCards, qv2ForecastSimCard{QID: qid, Card: card})
	}

	newDone, _, _, _, err := s.qv2TodayLog(ctx, profileID, planID, now, prefs.RefreshHour, prefs.Timezone)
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

	// The soonest-due cards are the ones that shape the horizon, so the simulated set is the first
	// qv2ForecastMaxSimCards of them in due order. Sorting by (due_at, qid) keeps the selection
	// deterministic, which is what lets the branches be reproducible.
	//
	// 最近到期的卡片才是塑造窗口的那些，因此推演集合按到期顺序取前 qv2ForecastMaxSimCards 张。
	// 按 (due_at, qid) 排序使选择确定，这正是分支可复现的原因。
	sort.Slice(simCards, func(i, j int) bool {
		if simCards[i].Card.DueAt != simCards[j].Card.DueAt {
			return simCards[i].Card.DueAt < simCards[j].Card.DueAt
		}
		return simCards[i].QID < simCards[j].QID
	})
	if len(simCards) > qv2ForecastMaxSimCards {
		simCards = simCards[:qv2ForecastMaxSimCards]
	}

	branches, observing, err := s.qv2ForecastBranches(ctx, profileID, simCards, row.DailyNew, simDays, prefs.RTarget, unlearned)
	if err != nil {
		return nil, err
	}
	out.InObservationPeriod = observing
	if observing {
		out.Presets = qv2ForecastPresetDTOs(qv2ForecastPresetStandardKey)
	}
	out.Branches = branches

	avgNew, avgRev := s.qv2ForecastTimeCost(ctx, profileID)
	budgetP50, budgetP75 := s.qv2ForecastDailyBudget(ctx, profileID)
	out.Backpressure = s.qv2ForecastBackpressure(ctx, profileID, *row, avgNew, avgRev,
		budgetP50, budgetP75, dueInScope > row.DailyReview)
	return out, nil
}

// qv2ParseQuotaSnapshot reads the back-pressure snapshot a plan carries. A plan that never had a
// quota change holds "{}", which is not a snapshot: SavedAt is the marker.
//
// qv2ParseQuotaSnapshot 读取计划携带的反压快照。从未改过配额的计划存的是 "{}"，那不是快照：
// SavedAt 才是标记。
func qv2ParseQuotaSnapshot(raw string) (*dto.QuizPlanQuotaSnapshotDTO, bool) {
	if strings.TrimSpace(raw) == "" || raw == "{}" {
		return nil, false
	}
	var snap dto.QuizPlanQuotaSnapshotDTO
	if err := json.Unmarshal([]byte(raw), &snap); err != nil || snap.SavedAt <= 0 {
		return nil, false
	}
	return &snap, true
}

// qv2PlanQuotaResp re-reads the plan after a quota change so the answer carries the refreshed
// counters, not just the two numbers that were written.
//
// qv2PlanQuotaResp 在配额变更后重新读取计划，使回答携带刷新后的计数，而不只是被写入的两个数字。
func (s *QuizV2Service) qv2PlanQuotaResp(ctx context.Context, profileID, planID string, undone bool) (*dto.QuizQuotaApplyResp, error) {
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
	plan, err := s.qv2PlanStatsInternal(ctx, profileID, *row, snap, false)
	if err != nil {
		return nil, err
	}
	return &dto.QuizQuotaApplyResp{Plan: plan, Undone: undone, PrevQuota: plan.PrevQuota}, nil
}

// ApplyPlanQuota applies one confirmed back-pressure adjustment. The old quota pair is stored in
// prev_quota_json first, so one click can put the reader's own numbers back, and the 30% damping
// ceiling is enforced here rather than trusted from the client: a request that would cut more than
// a third of daily_new is refused, not silently clamped.
//
// ApplyPlanQuota 应用一次已确认的反压调整。旧的配额对被先存入 prev_quota_json，使一键就能把读者自己的
// 数字放回去；30% 阻尼上限在这里执行而不是信任客户端：会砍掉 daily_new 三分之一以上的请求被拒绝，
// 而不是被悄悄夹住。
func (s *QuizV2Service) ApplyPlanQuota(ctx context.Context, profileID, planID string, req dto.QuizQuotaApplyReq) (*dto.QuizQuotaApplyResp, error) {
	profileID = strings.TrimSpace(profileID)
	planID = strings.TrimSpace(planID)
	if profileID == "" || planID == "" {
		return nil, errors.New("quiz v2: profile id and plan id required")
	}
	if req.DeltaNew < 0 || req.DeltaReview < 0 {
		return nil, errors.New("quiz v2: quota deltas must not be negative")
	}
	row, err := s.qv2LoadPlanRow(ctx, profileID, planID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("quiz v2: plan %q not found", planID)
	}
	limit := int(math.Round(qv2BackpressureDamping * float64(row.DailyNew)))
	if req.DeltaNew > limit {
		return nil, fmt.Errorf("quiz v2: deltaNew %d exceeds the %.0f%% damping limit (%d)",
			req.DeltaNew, qv2BackpressureDamping*100, limit)
	}
	now := time.Now().Unix()
	snapshot, err := json.Marshal(dto.QuizPlanQuotaSnapshotDTO{
		DailyNew:    row.DailyNew,
		DailyReview: row.DailyReview,
		SavedAt:     now,
	})
	if err != nil {
		return nil, err
	}
	db, err := s.writeDB()
	if err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE quiz_plans SET daily_new = ?, daily_review = ?, prev_quota_json = ?, updated_at = ?
		  WHERE profile_id = ? AND plan_id = ?`,
		max(0, row.DailyNew-req.DeltaNew), max(0, row.DailyReview+req.DeltaReview),
		string(snapshot), now, profileID, planID); err != nil {
		return nil, err
	}
	s.bumpProfileVersion(profileID)
	if reason := strings.TrimSpace(req.Reason); reason != "" {
		s.logger.Info("quiz v2: quota back-pressure applied",
			zap.String("profile", profileID), zap.String("plan", planID),
			zap.Int("delta_new", req.DeltaNew), zap.Int("delta_review", req.DeltaReview),
			zap.String("reason", reason))
	}
	return s.qv2PlanQuotaResp(ctx, profileID, planID, false)
}

// UndoPlanQuota restores the quota pair the last adjustment replaced. It is idempotent: a plan with
// no snapshot is already undone, so a second click succeeds and changes nothing.
//
// UndoPlanQuota 恢复上一次调整所替换的配额对。它是幂等的：没有快照的计划已经是撤销后的状态，因此
// 第二次点击会成功且什么都不改。
func (s *QuizV2Service) UndoPlanQuota(ctx context.Context, profileID, planID string) (*dto.QuizQuotaApplyResp, error) {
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
	snapshot, ok := qv2ParseQuotaSnapshot(row.PrevQuotaJSON)
	if !ok {
		return s.qv2PlanQuotaResp(ctx, profileID, planID, false)
	}
	db, err := s.writeDB()
	if err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE quiz_plans SET daily_new = ?, daily_review = ?, prev_quota_json = '{}', updated_at = ?
		  WHERE profile_id = ? AND plan_id = ?`,
		snapshot.DailyNew, snapshot.DailyReview, time.Now().Unix(), profileID, planID); err != nil {
		return nil, err
	}
	s.bumpProfileVersion(profileID)
	return s.qv2PlanQuotaResp(ctx, profileID, planID, true)
}

// qv2AllReviewLogs reads one card's whole history, oldest first, including the M11 process data.
// It walks idx_quiz_review_log_card, so the cost is the card's own history and not the table's.
// The full history is what the detail page's folded timeline is built from; the five-row read
// below stays for the callers that only need the newest rows.
//
// qv2AllReviewLogs 读取一张卡片的全部历史，从旧到新，含 M11 过程数据。它走 idx_quiz_review_log_card，
// 因此代价是这张卡片自己的历史而不是整张表。详情页折叠后的时间轴正是由全量历史构建的；下面的五行读取
// 留给只需要最新几行的调用方。
func (s *QuizV2Service) qv2AllReviewLogs(ctx context.Context, profileID, qid string) ([]qv2ReviewLog, error) {
	db, err := s.readDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx,
		`SELECT `+qv2ReviewLogCols+`
		   FROM quiz_review_log WHERE profile_id = ? AND qid = ?
		  ORDER BY at ASC, rowid ASC`, profileID, qid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]qv2ReviewLog, 0, 32)
	for rows.Next() {
		var l qv2ReviewLog
		if err := qv2ScanReviewLog(rows, &l); err != nil {
			return nil, err
		}
		l.ProfileID = profileID
		l.QID = qid
		out = append(out, l)
	}
	return out, rows.Err()
}

// qv2FoldReviewLogs turns a card's flat history into the timeline the detail page shows: one node
// per ordinary review, with that study day's flashbacks hanging under it.
//
// The fold happens in Go because quiz_review_log has no day column — only `at` — and adding one is
// out of scope for this round. Every row therefore gets its day_ymd computed from `at` plus the
// profile's refresh hour and time zone, which is exactly the rule the scheduler itself uses.
//
// qv2FoldReviewLogs 把一张卡片的平铺历史变成详情页展示的时间轴：每次普通复习一个节点，当天的回闪挂在
// 它下面。
//
// 折叠在 Go 侧完成，因为 quiz_review_log 没有日列——只有 `at`——而补列不在本轮范围内。每一行的
// day_ymd 因此由 `at` 加上账号的刷新时间与时区折算，正是调度器自己使用的那条规则。
func qv2FoldReviewLogs(logs []qv2ReviewLog, refreshHour int, tz string) []dto.QuizReviewLogDTO {
	out := make([]dto.QuizReviewLogDTO, 0, len(logs))
	// lastNodeOfDay is the node a flashback folds under: the most recent ordinary review of that
	// day. A day that starts with a flashback uses it as its own node, because it really is the
	// first thing that happened that day.
	//
	// lastNodeOfDay 是回闪折叠到的节点：当天最近一次普通复习。以回闪开始的一天用它自己作为节点，
	// 因为它确实是那天发生的第一件事。
	lastNodeOfDay := make(map[string]int, 8)
	for _, l := range logs {
		dayYmd, _, _ := qv2StudyDayBoundsInTZ(l.At, refreshHour, tz)
		item := qv2ReviewLogDTO(l)
		item.DayYmd = dayYmd
		if idx, ok := lastNodeOfDay[dayYmd]; ok && l.IsFlashback {
			out[idx].Flashbacks = append(out[idx].Flashbacks, item)
			continue
		}
		lastNodeOfDay[dayYmd] = len(out)
		out = append(out, item)
	}
	return out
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
	if _, err := s.qv2QuestionForProfile(ctx, profileID, qid); err != nil {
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
	// The detail page shows the whole trajectory, not the last five rows: a folded timeline is
	// only useful if it starts at the beginning.
	//
	// 详情页展示整条轨迹，而不是最近五行：折叠后的时间轴只有在从头开始时才有用。
	logs, err := s.qv2AllReviewLogs(ctx, profileID, qid)
	if err != nil {
		return nil, err
	}

	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	now := time.Now().Unix()
	_, _, nextRefresh := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)

	out := &dto.QuizSRSDetailDTO{Logs: qv2FoldReviewLogs(logs, prefs.RefreshHour, prefs.Timezone)}
	if card.LastReviewAt > 0 || card.Stability > 0 || card.DueAt > 0 {
		if len(logs) > 0 {
			newest := logs[len(logs)-1]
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
		out.FirstWrongAt = st.FirstWrongAt
		out.FirstWrongGrade = st.FirstWrongGrade
		out.FlashbackCount = st.FlashbackCount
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
	db, err := s.readDB()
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
	s.bumpProfileVersion(profileID)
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
		banks, _, err := s.qv2BanksFor(ctx, profileID)
		if err != nil {
			return "", "", err
		}
		rows, err = banks.loadByQIDs(ctx, ordered)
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

	byKey := make(map[string]int, len(out))
	for i, d := range out {
		byKey[d.BankKey] = i
	}
	if len(snap.states) == 0 || len(out) == 0 {
		return out, nil
	}
	stateQIDs := make([]string, 0, len(snap.states))
	for qid := range snap.states {
		if qv2IsCustomQID(qid) {
			continue
		}
		stateQIDs = append(stateQIDs, qid)
	}
	for _, chunk := range qv2Chunks(stateQIDs, qv2ChunkSize) {
		qrows, err := bankDB.QueryContext(ctx,
			`SELECT qid, COALESCE(bank_key, '') FROM quiz_questions WHERE qid IN `+qv2In(len(chunk)),
			qv2AnyStrings(chunk)...)
		if err != nil {
			return out, nil
		}
		for qrows.Next() {
			var qid, key string
			if err := qrows.Scan(&qid, &key); err != nil {
				qrows.Close()
				return nil, err
			}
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
		if err := qrows.Err(); err != nil {
			qrows.Close()
			return nil, err
		}
		qrows.Close()
	}
	return out, nil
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
		Available:           s.Available(),
		GateEnabled:         s.GateEnabled(),
		RelatedNotesEnabled: s.cfg != nil && s.cfg.QuizRelatedNotesEnabled(),
		ProfileHint:         qv2ProfileHint(profileID),
		IsOwner:             s.IsOwnerProfile(profileID),
		Banks:               []dto.QuizBankSummaryDTO{},
		Prefs:               qv2DefaultPrefs(),
		Plans:               []dto.QuizPlanDTO{},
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
	// The reader's own imports follow the frozen library: the picker lists what everyone shares
	// first, then what this account added.
	//
	// 读者自己的导入排在冻结题库之后：选择器先列所有人共享的，再列本账号新增的。
	custom, err := s.qv2CustomBankSummaries(ctx, profileID, snap)
	if err != nil {
		return nil, err
	}
	out.Banks = append(append([]dto.QuizBankSummaryDTO{}, banks...), custom...)
	if quota, qErr := s.CustomBankQuota(ctx, profileID); qErr == nil {
		out.CustomBankQuota = &quota
	}

	if prefs, err := s.qv2LoadPrefs(ctx, profileID); err == nil {
		out.Prefs = prefs
	}
	if planBanks, planIdx, err := s.qv2BanksFor(ctx, profileID); err == nil {
		if plans, err := s.qv2ListPlansWith(ctx, profileID, snap, planBanks, planIdx); err == nil {
			out.Plans = plans
		}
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
		// #10: a question the start-point rule pre-graduated is not something the reader got right.
		// Counting it in TotalCorrect would push the accuracy denominator over 100%.
		//
		// #10：起始点规则预置毕业的题不是读者答对的。把它计入 TotalCorrect 会把正确率分母推到 100% 以上。
		if st.Status == QuizStatusMastered && st.GraduatedReason != qv2PresetReason {
			out.TotalCorrect++
		}
	}

	db, err := s.readDB()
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
	// #15: the de-duplicated profile count for today, so the first paint already shows the number
	// the answer and retraction responses will keep updating.
	//
	// #15：今日去重后的全档案计数，使首屏就已经显示作答与撤回响应会持续更新的那个数字。
	if daily := s.qv2DailyStatsSummary(ctx, profileID, "", now, prefs.RefreshHour, prefs.Timezone); daily != nil {
		out.ProfileTodayUniqueDone = daily.ProfileTodayUniqueDone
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
	// An imported bank is served from the user database by the same shape of tree, so the caller
	// cannot tell the two apart.
	//
	// 已导入的题库由用户库以同构的树作答，因此调用方分辨不出两者。
	if key := strings.TrimSpace(bankKey); qv2IsCustomBankKey(key) {
		return s.qv2CustomTree(ctx, profileID, key)
	}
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
	breakdowns := s.qv2SystemTreeTypeBreakdown(ctx, bankDB, summary.BankKey, nodes, index, parentOf, byIdentity)
	for i := range nodes {
		if list := breakdowns[nodes[i].NodeID]; len(list) > 0 {
			nodes[i].TypeBreakdown = list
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
	db, err := s.readDB()
	if err != nil {
		return nil, err
	}
	states := make(map[string]qv2UserStat, 256)
	urows, err := db.QueryContext(ctx,
		`SELECT qid, status, attempt_count, is_wrong_book
		   FROM quiz_user_state
		  WHERE profile_id = ? AND (attempt_count > 0 OR status = ? OR is_wrong_book != 0)`,
		profileID, QuizStatusMastered)
	if err != nil {
		return nil, err
	}
	for urows.Next() {
		var qid string
		var st qv2UserStat
		var wrong int
		if err := urows.Scan(&qid, &st.Status, &st.Attempts, &wrong); err != nil {
			urows.Close()
			return nil, err
		}
		st.IsWrong = wrong != 0
		states[qid] = st
	}
	if err := urows.Err(); err != nil {
		urows.Close()
		return nil, err
	}
	urows.Close()

	qids := make([]string, 0, len(states))
	for qid := range states {
		qids = append(qids, qid)
	}
	if len(qids) > 0 {
		for _, chunk := range qv2Chunks(qids, qv2ChunkSize) {
			args := append([]any{summary.BankKey}, qv2AnyStrings(chunk)...)
			qrows, qerr := bankDB.QueryContext(ctx,
				`SELECT qid, COALESCE(subject_id, ''), COALESCE(chapter_id, '')
				   FROM quiz_questions WHERE bank_key = ? AND qid IN `+qv2In(len(chunk)), args...)
			if qerr != nil {
				return nil, qerr
			}
			for qrows.Next() {
				var qid, subjectID, chapterID string
				if err := qrows.Scan(&qid, &subjectID, &chapterID); err != nil {
					qrows.Close()
					return nil, err
				}
				st, hasState := states[qid]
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
			if err := qrows.Err(); err != nil {
				qrows.Close()
				return nil, err
			}
			qrows.Close()
		}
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

// qv2SystemTreeTypeBreakdown returns the per-node type breakdown for one system bank,
// cached per bank generation with a 512-entry cap and singleflight merging.
func (s *QuizV2Service) qv2SystemTreeTypeBreakdown(ctx context.Context, bankDB *sql.DB, bankKey string,
	nodes []dto.QuizNodeDTO, index map[string]int, parentOf []int, byIdentity map[string][]int) map[string][]dto.QuizTypeCountDTO {

	gen := s.currentBankGen()
	s.treeTypeMu.Lock()
	if s.sysTreeTypeGen != gen {
		s.sysTreeTypeCache = nil
		s.sysTreeTypeInflight = nil
		s.sysTreeTypeGen = gen
	}
	if s.sysTreeTypeCache != nil {
		if cached, ok := s.sysTreeTypeCache[bankKey]; ok {
			s.treeTypeMu.Unlock()
			return cached
		}
	}
	if s.sysTreeTypeInflight == nil {
		s.sysTreeTypeInflight = make(map[string]*qv2SysAggCall, 4)
	}
	if call, ok := s.sysTreeTypeInflight[bankKey]; ok {
		s.treeTypeMu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return nil
			}
			if v, ok := call.val.(map[string][]dto.QuizTypeCountDTO); ok {
				return v
			}
			return nil
		case <-ctx.Done():
			return nil
		}
	}
	call := &qv2SysAggCall{done: make(chan struct{})}
	s.sysTreeTypeInflight[bankKey] = call
	s.treeTypeMu.Unlock()

	out, err := qv2ComputeSystemTreeTypeBreakdown(ctx, bankDB, bankKey, nodes, index, parentOf, byIdentity)

	s.treeTypeMu.Lock()
	if s.sysTreeTypeGen == gen && err == nil {
		if s.sysTreeTypeCache == nil {
			s.sysTreeTypeCache = make(map[string]map[string][]dto.QuizTypeCountDTO, 8)
		}
		if len(s.sysTreeTypeCache) >= qv2SysAggCacheMax {
			for k := range s.sysTreeTypeCache {
				delete(s.sysTreeTypeCache, k)
				break
			}
		}
		s.sysTreeTypeCache[bankKey] = out
	}
	if s.sysTreeTypeInflight[bankKey] == call {
		delete(s.sysTreeTypeInflight, bankKey)
	}
	call.val, call.err = out, err
	close(call.done)
	s.treeTypeMu.Unlock()
	if err != nil {
		return nil
	}
	return out
}

func qv2ComputeSystemTreeTypeBreakdown(ctx context.Context, bankDB *sql.DB, bankKey string,
	nodes []dto.QuizNodeDTO, index map[string]int, parentOf []int, byIdentity map[string][]int) (map[string][]dto.QuizTypeCountDTO, error) {

	rows, err := bankDB.QueryContext(ctx,
		`SELECT COALESCE(subject_id, ''), COALESCE(chapter_id, ''), COALESCE(q_mode, 0),
		        COALESCE(type_str, ''), COUNT(*)
		   FROM quiz_questions WHERE bank_key = ?
		  GROUP BY 1, 2, 3, 4`, bankKey)
	if err != nil {
		return nil, err
	}
	type typeKey struct {
		qMode   int
		typeStr string
	}
	counts := make([]map[typeKey]int, len(nodes))
	touched := make([]bool, len(nodes))
	touch := func(ni int, k typeKey, count int) {
		for cur := ni; cur >= 0; cur = parentOf[cur] {
			if touched[cur] {
				break
			}
			touched[cur] = true
			if counts[cur] == nil {
				counts[cur] = make(map[typeKey]int, 4)
			}
			counts[cur][k] += count
		}
	}
	for rows.Next() {
		var subjectID, chapterID, typeStr string
		var qMode, count int
		if err := rows.Scan(&subjectID, &chapterID, &qMode, &typeStr, &count); err != nil {
			rows.Close()
			return nil, err
		}
		for i := range touched {
			touched[i] = false
		}
		k := typeKey{qMode: qMode, typeStr: typeStr}
		matched := false
		if chapterID != "" {
			if ni, ok := index[bankKey+":c:"+chapterID]; ok && nodes[ni].BankKey == bankKey {
				touch(ni, k, count)
				matched = true
			}
			for _, ni := range byIdentity[chapterID] {
				if nodes[ni].BankKey == bankKey {
					touch(ni, k, count)
					matched = true
				}
			}
		}
		if !matched && subjectID != "" {
			for _, ni := range byIdentity[subjectID] {
				if nodes[ni].BankKey == bankKey {
					touch(ni, k, count)
				}
			}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	out := make(map[string][]dto.QuizTypeCountDTO, len(nodes))
	for i, m := range counts {
		if len(m) == 0 {
			continue
		}
		list := make([]dto.QuizTypeCountDTO, 0, len(m))
		for k, c := range m {
			list = append(list, dto.QuizTypeCountDTO{QMode: k.qMode, TypeStr: k.typeStr, Count: c})
		}
		qv2SortTypeBreakdown(list)
		out[nodes[i].NodeID] = list
	}
	return out, nil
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
	banks, idx, err := s.qv2BanksFor(ctx, profileID)
	if err != nil {
		return nil, err
	}

	w := &qv2Where{}
	qv2ApplyScope(w, "", req.Scope, idx)
	qv2ApplyModes(w, req.QModes, nil)

	candidates, err := banks.candidateQIDs(ctx, w, qv2DefaultOrder)
	if err != nil {
		return nil, err
	}
	// Exclude is_dup == 1 from random draws (strictly is_dup = 1).
	//
	// 从随机抽题中排除 is_dup == 1（严格只排除 is_dup = 1）。
	if dupSet, derr := s.qv2QIDSet(ctx,
		`SELECT qid FROM quiz_user_state WHERE profile_id = ? AND is_dup = 1`, profileID); derr == nil && len(dupSet) > 0 {
		filtered := make([]string, 0, len(candidates))
		for _, qid := range candidates {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if _, isDup := dupSet[qid]; isDup {
				continue
			}
			filtered = append(filtered, qid)
		}
		candidates = filtered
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
			if err := ctx.Err(); err != nil {
				return nil, err
			}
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

	rows, err := banks.loadByQIDs(ctx, picked)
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

	questions, err := s.qv2Decorate(ctx, profileID, banks, orderedRows)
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

type qv2DailyLogRow struct {
	NewDone     int
	ReviewDone  int
	CorrectDone int
	WrongDone   int
}

// qv2ScopeChapterAgg 是按章节聚合的掌握度与薄弱节点统计。
type qv2ScopeChapterAgg struct {
	nodeID       string
	title        string
	bankKey      string
	totalCount   int
	doneCount    int
	correctCount int
}

// qv2ChapterGroupKey 返回章节聚合键与节点 id，与旧分析逻辑保持完全一致。
func qv2ChapterGroupKey(bankKey, subjectID, subjectName, chapterID, chapterName string) (groupKey, nodeID string) {
	switch {
	case chapterID != "":
		return bankKey + "\x00c\x00" + subjectID + "\x00" + chapterID, chapterID
	case chapterName != "":
		return bankKey + "\x00cn\x00" + subjectID + "\x00" + chapterName, chapterName
	case subjectID != "":
		return bankKey + "\x00s\x00" + subjectID, subjectID
	default:
		return bankKey + "\x00b", qv2FirstNonEmpty(subjectName, bankKey)
	}
}

// qv2ChapterTitle 生成章节展示标题，跨学科计划给章节名加学科前缀。
func qv2ChapterTitle(bankKey, subjectID, subjectName, chapterID, chapterName string, multiSubject bool) string {
	if chapterName != "" {
		if multiSubject && subjectName != "" && subjectName != chapterName {
			return subjectName + " · " + chapterName
		}
		return chapterName
	}
	if chapterID != "" {
		return "未命名章节（" + chapterID + "）"
	}
	return qv2FirstNonEmpty(subjectName, subjectID, bankKey)
}

// qv2ScopeChapterCounts 用两条 GROUP BY 聚合查询统计范围内各章节题量，并用快照里的重复题
// 扣除 is_dup=1 的数量，避免把 34 万题逐行拉进 Go 内存。
func (s *QuizV2Service) qv2ScopeChapterCounts(ctx context.Context, banks *qv2Banks, scope *qv2PlanScope,
	snap *qv2UserSnapshot, facts map[string]qv2ScopeFacts) (map[string]*qv2ScopeChapterAgg, bool, error) {
	type groupRow struct {
		bankKey, subjectID, subjectName, chapterID, chapterName string
		count                                                  int
	}
	rowsOut := make([]groupRow, 0, 64)
	scan := func(db *sql.DB, query string, args []any) error {
		if db == nil {
			return nil
		}
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var g groupRow
			if err := rows.Scan(&g.bankKey, &g.subjectID, &g.subjectName, &g.chapterID, &g.chapterName, &g.count); err != nil {
				return err
			}
			rowsOut = append(rowsOut, g)
		}
		return rows.Err()
	}
	const cols = `COALESCE(bank_key, ''), COALESCE(subject_id, ''), COALESCE(subject_name, ''),
	              COALESCE(chapter_id, ''), COALESCE(chapter_name, ''), COUNT(*)`
	if err := scan(banks.sys,
		`SELECT `+cols+` FROM quiz_questions`+scope.where.clause()+` GROUP BY 1, 2, 3, 4, 5`,
		scope.where.args); err != nil {
		return nil, false, err
	}
	if banks.hasCustom && banks.user != nil {
		cond, args := qv2CustomClause(scope.where, banks.profileID)
		if err := scan(banks.user,
			`SELECT `+cols+` FROM quiz_custom_questions`+cond+` GROUP BY 1, 2, 3, 4, 5`,
			args); err != nil {
			return nil, false, err
		}
	}
	distinctSubjects := make(map[string]struct{}, 8)
	for _, g := range rowsOut {
		if sk := qv2FirstNonEmpty(g.subjectID, g.subjectName); sk != "" {
			distinctSubjects[sk] = struct{}{}
		}
	}
	multiSubject := len(distinctSubjects) > 1
	nodeMap := make(map[string]*qv2ScopeChapterAgg, len(rowsOut))
	for _, g := range rowsOut {
		groupKey, nodeID := qv2ChapterGroupKey(g.bankKey, g.subjectID, g.subjectName, g.chapterID, g.chapterName)
		agg, ok := nodeMap[groupKey]
		if !ok {
			agg = &qv2ScopeChapterAgg{
				nodeID:  nodeID,
				title:   qv2ChapterTitle(g.bankKey, g.subjectID, g.subjectName, g.chapterID, g.chapterName, multiSubject),
				bankKey: g.bankKey,
			}
			nodeMap[groupKey] = agg
		}
		agg.totalCount += g.count
	}
	// is_dup=1 的题在旧分析循环中被跳过，因此从对应章节总量中扣除。
	for qid := range snap.dups {
		if err := ctx.Err(); err != nil {
			return nil, multiSubject, err
		}
		f, ok := facts[qid]
		if !ok || !scope.matcher.matches(f) {
			continue
		}
		groupKey, _ := qv2ChapterGroupKey(f.BankKey, f.SubjectID, f.SubjectName, f.ChapterID, f.ChapterName)
		if agg, ok := nodeMap[groupKey]; ok && agg.totalCount > 0 {
			agg.totalCount--
		}
	}
	return nodeMap, multiSubject, nil
}

// GetPlanAnalytics computes the four-chart analytics dashboard for one study plan:
// mastery distribution, 14-day trend, 7-day FSRS forecast, top-8 weak nodes and KPI summary.
//
// GetPlanAnalytics 计算一个学习任务的四图分析仪表盘：掌握度四档分布、近 14 天学习趋势、
// 未来 7 天 FSRS 负荷预测、薄弱章节 Top 8 与汇总 KPI。
func (s *QuizV2Service) GetPlanAnalytics(ctx context.Context, profileID, planID string) (*dto.QuizPlanAnalyticsDTO, error) {
	return s.GetPlanAnalyticsWindow(ctx, profileID, planID, 14)
}

// GetPlanAnalyticsWindow is GetPlanAnalytics with an explicit trend window (14 default, 30, or 0
// for all history capped at 365 days).
//
// GetPlanAnalyticsWindow 是带显式趋势窗口（默认 14、30，或 0 表示全部历史上限 365 天）的 GetPlanAnalytics。
func (s *QuizV2Service) GetPlanAnalyticsWindow(ctx context.Context, profileID, planID string, days int) (*dto.QuizPlanAnalyticsDTO, error) {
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
	banks, idx, err := s.qv2BanksFor(ctx, profileID)
	if err != nil {
		return nil, err
	}
	userDB, err := s.readDB()
	if err != nil {
		return nil, err
	}

	snap, err := s.qv2LoadSnapshot(ctx, profileID)
	if err != nil {
		return nil, err
	}
	scope, err := qv2ResolvePlanScope(ctx, banks, idx, row.qv2PlanDTO())
	if err != nil {
		return nil, err
	}
	env, err := s.qv2BuildPlanComputeEnv(ctx, profileID, snap)
	if err != nil {
		return nil, err
	}
	facts, err := banks.scopeFacts(ctx, env.qids)
	if err != nil {
		return nil, err
	}
	env.facts = facts
	planDTO, usage, err := s.qv2PlanProgressWithEnv(ctx, banks, profileID, *row, snap, scope, env, false)
	if err != nil {
		return nil, err
	}

	prefs := env.prefs
	todayYmd, dayStartUnix, _ := qv2StudyDayBoundsInTZ(env.now, prefs.RefreshHour, prefs.Timezone)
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

	nodeMap, multiSubject, err := s.qv2ScopeChapterCounts(ctx, banks, scope, snap, facts)
	if err != nil {
		return nil, err
	}

	mastery := dto.QuizAnalyticsMasteryDTO{Total: planDTO.TotalInScope}
	var behavior dto.QuizPlanBehaviorStatsDTO
	var scopeDone, scopeCorrect, scopeWrongBook int

	for qid, m := range usage.Facts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		st, hasState := snap.states[qid]
		attempted := hasState && st.Attempts > 0
		card, hasCard := snap.cardMap[qid]
		if hasState {
			behavior.DontKnowCount += st.DontKnowCount
			behavior.PartialCount += st.PartialCount
			behavior.GuessedCount += st.GuessedCount
			behavior.DirectMasterCount += st.DirectMasterCount
			behavior.MisclickCount += st.MisclickCount
		}

		// Exact 4-way mutually exclusive mastery classification; sum strictly equals Total.
		// 精确互斥的四档掌握度分类，四者之和严格等于 Total。
		switch {
		case !hasCard && !attempted:
			// Unlearned is derived after the loop as Total - Mastered - Reviewing - Learning.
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
		if hasState && st.IsWrong {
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
		groupKey, nodeID := qv2ChapterGroupKey(m.BankKey, m.SubjectID, m.SubjectName, m.ChapterID, m.ChapterName)
		agg, ok := nodeMap[groupKey]
		if !ok {
			agg = &qv2ScopeChapterAgg{
				nodeID:  nodeID,
				title:   qv2ChapterTitle(m.BankKey, m.SubjectID, m.SubjectName, m.ChapterID, m.ChapterName, multiSubject),
				bankKey: m.BankKey,
			}
			nodeMap[groupKey] = agg
		}
		if attempted {
			agg.doneCount++
			if st.Status == QuizStatusMastered {
				agg.correctCount++
			}
		}
	}
	mastery.Unlearned = max(0, mastery.Total-mastery.Mastered-mastery.Reviewing-mastery.Learning)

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

	// Daily logs for the requested trend window, average, and streak calculation.
	// 读取每日学习日志，用于请求窗口内的趋势、均题量与连续学习天数计算。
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

	earliestLogDay := ""
	for ymd := range logsByDay {
		if ymd == "" {
			continue
		}
		if earliestLogDay == "" || ymd < earliestLogDay {
			earliestLogDay = ymd
		}
	}
	var earliestProfileDay string
	_ = userDB.QueryRowContext(ctx,
		`SELECT COALESCE(MIN(day_ymd), '') FROM quiz_profile_daily_stats WHERE profile_id = ?`,
		profileID).Scan(&earliestProfileDay)
	if earliestProfileDay != "" && (earliestLogDay == "" || earliestProfileDay < earliestLogDay) {
		earliestLogDay = earliestProfileDay
	}
	var earliestStateAt int64
	for _, st := range snap.states {
		if st.Attempts > 0 && st.UpdatedAt > 0 && (earliestStateAt == 0 || st.UpdatedAt < earliestStateAt) {
			earliestStateAt = st.UpdatedAt
		}
	}
	var stateDayYmd string
	if earliestStateAt > 0 {
		stateDayYmd, _, _ = qv2StudyDayBoundsInTZ(earliestStateAt, prefs.RefreshHour, prefs.Timezone)
	}
	earliestDayYmd := earliestLogDay
	hasPreLogHistory := false
	if stateDayYmd != "" && (earliestLogDay == "" || stateDayYmd < earliestLogDay) {
		earliestDayYmd = stateDayYmd
		hasPreLogHistory = true
	}
	daysSinceEarliest := 1
	if earliestDayYmd != "" {
		loc := qv2LoadLocation(prefs.Timezone)
		if e, perr := time.ParseInLocation(qv2DayLayout, earliestDayYmd, loc); perr == nil {
			if t, terr := time.ParseInLocation(qv2DayLayout, todayYmd, loc); terr == nil {
				if diff := int(math.Round(t.Sub(e).Hours()/24)) + 1; diff > 0 {
					daysSinceEarliest = diff
				}
			}
		}
	}
	if daysSinceEarliest > 365 {
		daysSinceEarliest = 365
	}

	reqDays := days
	if reqDays != 0 && reqDays != 14 && reqDays != 30 {
		switch {
		case reqDays <= 0:
			reqDays = 0
		case reqDays < 14:
			reqDays = 14
		case reqDays < 30:
			reqDays = 30
		case reqDays > 365:
			reqDays = 365
		}
	}
	windowDays := reqDays
	if windowDays == 0 {
		windowDays = daysSinceEarliest
		if windowDays > 365 {
			windowDays = 365
		}
		if windowDays < 1 {
			windowDays = 1
		}
	}

	trend := make([]dto.QuizAnalyticsDayDTO, 0, windowDays)
	totalDoneWindow := 0
	for offset := -(windowDays - 1); offset <= 0; offset++ {
		day := time.Unix(dayStartUnix+int64(offset)*fsrsDaySeconds, 0)
		ymd := day.Format(qv2DayLayout)
		l := logsByDay[ymd]
		var acc float64
		if denom := l.CorrectDone + l.WrongDone; denom > 0 {
			acc = qv2Round2(float64(l.CorrectDone) * 100.0 / float64(denom))
		}
		if daySum := l.NewDone + l.ReviewDone; daySum > 0 {
			totalDoneWindow += daySum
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
	avgDenom := daysSinceEarliest
	if reqDays != 0 && reqDays < avgDenom {
		avgDenom = reqDays
	}
	if avgDenom < 1 {
		avgDenom = 1
	}
	if totalDoneWindow > 0 {
		summary.AvgDaily = qv2Round2(float64(totalDoneWindow) / float64(avgDenom))
	}
	if mastery.Unlearned > 0 {
		daily := planDTO.DailyNew
		if daily < 1 {
			daily = 1
		}
		summary.EstimatedFinishDays = int(math.Ceil(float64(mastery.Unlearned) / float64(daily)))
	}

	out := &dto.QuizPlanAnalyticsDTO{
		Plan:             planDTO,
		Summary:          summary,
		Mastery:          mastery,
		Behavior:         behavior,
		Trend14d:         trend,
		Forecast7d:       forecast,
		WeakNodes:        weakNodes,
		WindowDays:       windowDays,
		EarliestDayYmd:   earliestDayYmd,
		EarliestStateAt:  earliestStateAt,
		HasPreLogHistory: hasPreLogHistory,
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
	db, err := s.readDB()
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
	db, err := s.writeDB()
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
	db, err := s.readDB()
	if err != nil {
		return out, err
	}
	for _, chunk := range qv2Chunks(qids, 500) {
		args := append(qv2AnyStrings(chunk), qv2AIExplainPromptVersion)
		rows, err := db.QueryContext(ctx,
			`SELECT qid FROM quiz_question_ai_explain WHERE qid IN `+qv2In(len(chunk))+` AND prompt_version = ?`,
			args...)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var qid string
			if err := rows.Scan(&qid); err != nil {
				rows.Close()
				return out, err
			}
			// Custom-bank questions never share an explanation across profiles.
			//
			// 自定义题库题目绝不跨档案共享讲解。
			if strings.HasPrefix(qid, qv2CustomBankPrefix) {
				continue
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
	return s.GetQuestionByIDForProfile(ctx, "", qid)
}

// GetQuestionByIDForProfile loads one complete question for a profile, so an imported question is
// readable by its owner and by nobody else. An empty profile id reads the frozen bank only, which
// is what the shared AI explanation cache needs.
//
// GetQuestionByIDForProfile 为单个档案加载一道完整题目，因此已导入的题目只对其主人可读。空档案 id
// 只读冻结题库，这正是共享 AI 讲解缓存所需的。
func (s *QuizV2Service) GetQuestionByIDForProfile(ctx context.Context, profileID, qid string) (*dto.QuizQuestionDTO, error) {
	qid = strings.TrimSpace(qid)
	if qid == "" {
		return nil, ErrQuizQuestionNotFound
	}
	banks, _, err := s.qv2BanksFor(ctx, profileID)
	if err != nil {
		return nil, err
	}
	row, err := banks.question(ctx, qid)
	if err != nil {
		if errors.Is(err, ErrQuizQuestionNotFound) {
			return nil, ErrQuizQuestionNotFound
		}
		return nil, err
	}
	groups, err := banks.groups(ctx, []string{row.GroupKey})
	if err != nil {
		return nil, err
	}
	q := qv2QuestionDTO(*row, groups)
	return &q, nil
}

// GetQuestionRelatedNotes returns related notes or textbook slices for one question.
// When QuizRelatedNotesEnabled is false, it verifies the question exists and immediately returns
// Enabled=false with an empty slice (no extra search queries).
// When enabled, it reserves the entry point for future textbook-chunk recall.
//
// qv2QuestionExistsForProfile 用主键存在性查询校验题目是否属于当前档案，不拉取题目全文列。
func (s *QuizV2Service) qv2QuestionExistsForProfile(ctx context.Context, profileID, qid string) error {
	qid = strings.TrimSpace(qid)
	if qid == "" {
		return ErrQuizQuestionNotFound
	}
	var one int
	if !qv2IsCustomQID(qid) {
		db, err := s.bank()
		if err != nil {
			return err
		}
		err = db.QueryRowContext(ctx, `SELECT 1 FROM quiz_questions WHERE qid = ? LIMIT 1`, qid).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: %q", ErrQuizQuestionNotFound, qid)
		}
		return err
	}
	db, err := s.readDB()
	if err != nil {
		return err
	}
	err = db.QueryRowContext(ctx,
		`SELECT 1 FROM quiz_custom_questions WHERE profile_id = ? AND qid = ? LIMIT 1`,
		profileID, qid).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %q", ErrQuizQuestionNotFound, qid)
	}
	return err
}

// GetQuestionRelatedNotes 返回某道题的关联笔记或课本切片。
// 当配置关闭时，仅用主键存在性校验确认题目存在（不拉取题目全文列、不做额外搜索查询），
// 不存在仍返回 ErrQuizQuestionNotFound，存在则返回 Enabled=false 与空切片；
// 当未来配置开启时，在此接入课本切片召回。
func (s *QuizV2Service) GetQuestionRelatedNotes(ctx context.Context, profileID, qid string) (*dto.QuizRelatedNotesResp, error) {
	qid = strings.TrimSpace(qid)
	if qid == "" {
		return nil, ErrQuizQuestionNotFound
	}
	if s.cfg == nil || !s.cfg.QuizRelatedNotesEnabled() {
		if err := s.qv2QuestionExistsForProfile(ctx, profileID, qid); err != nil {
			return nil, err
		}
		return &dto.QuizRelatedNotesResp{
			QID:     qid,
			Enabled: false,
			Items:   []dto.QuizRelatedNoteDTO{},
		}, nil
	}
	if _, err := s.qv2QuestionForProfile(ctx, profileID, qid); err != nil {
		if errors.Is(err, ErrQuizQuestionNotFound) {
			return nil, ErrQuizQuestionNotFound
		}
		return nil, err
	}
	// 预留接入点：未来当 quiz-related-notes 设为 true 时，在此接入课本切片召回逻辑
	// （如基于题目题干/章节/知识点检索课本切片并填充 title/headingTitle/snippetHtml/targetUrl）。
	_ = profileID
	return &dto.QuizRelatedNotesResp{
		QID:     qid,
		Enabled: true,
		Items:   []dto.QuizRelatedNoteDTO{},
	}, nil
}

// qv2LoadAIExplain reads one cached explanation without touching the Cached flag, which is
// request-scoped and decided by the caller.
//
// qv2LoadAIExplain 读取一条缓存的讲解，但不改动 Cached 标志——那个标志属于单次请求，由调用方决定。
func (s *QuizV2Service) qv2LoadAIExplain(ctx context.Context, qid string) (*dto.QuizQuestionAIExplainResp, bool, error) {
	qid = strings.TrimSpace(qid)
	if qid == "" || strings.HasPrefix(qid, qv2CustomBankPrefix) {
		return nil, false, nil
	}
	db, err := s.readDB()
	if err != nil {
		return nil, false, err
	}
	var content, model string
	var verified int
	var createdAt int64
	err = db.QueryRowContext(ctx,
		`SELECT content, verified, model, created_at FROM quiz_question_ai_explain
		  WHERE qid = ? AND prompt_version = ?`,
		qid, qv2AIExplainPromptVersion).Scan(&content, &verified, &model, &createdAt)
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
// that actually took effect. The upsert overwrites an older prompt version (or a same-version
// row) but never a newer one, so a stale prompt can be upgraded in place while a future prompt
// version is protected.
//
// SaveQuestionAIExplain 保存生成的讲解，并返回真正生效那一行的 created_at。
// upsert 会覆盖旧 prompt 版本（或同版本行），但绝不覆盖更新版本，使旧提示词可原地升级、未来版本受保护。
func (s *QuizV2Service) SaveQuestionAIExplain(ctx context.Context, qid, content string, verified bool, model, createdBy string) (int64, error) {
	qid = strings.TrimSpace(qid)
	if qid == "" {
		return 0, ErrQuizQuestionNotFound
	}
	// Custom-bank questions are private to their owner and never enter the cross-profile cache.
	//
	// 自定义题库题目只属于其主人，绝不进入跨档案共享缓存。
	if strings.HasPrefix(qid, qv2CustomBankPrefix) {
		return time.Now().Unix(), nil
	}
	db, err := s.writeDB()
	if err != nil {
		return 0, err
	}
	now := time.Now().Unix()
	_, err = db.ExecContext(ctx,
		`INSERT INTO quiz_question_ai_explain (qid, content, verified, model, created_at, created_by, prompt_version)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(qid) DO UPDATE SET
		   content = excluded.content,
		   verified = excluded.verified,
		   model = excluded.model,
		   created_at = excluded.created_at,
		   created_by = excluded.created_by,
		   prompt_version = excluded.prompt_version
		 WHERE excluded.prompt_version >= quiz_question_ai_explain.prompt_version`,
		qid, content, qv2BoolToInt(verified), model, now, createdBy, qv2AIExplainPromptVersion)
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
	return s.GetOrGenerateQuestionAIExplainStreamForProfile(ctx, routes, createdBy, qid, selfVerify, nil)
}

// GetOrGenerateQuestionAIExplainForProfile is the explicit profile-scoped non-streaming entry
// point. It validates question ownership against profileID and keeps custom-bank questions away
// from the shared cache.
//
// GetOrGenerateQuestionAIExplainForProfile 是显式的按档案非流式入口：按 profileID 校验题目归属，
// 并让自定义题库题目远离共享缓存。
func (s *QuizV2Service) GetOrGenerateQuestionAIExplainForProfile(ctx context.Context, routes []AskRoute, profileID, qid string, selfVerify bool) (*dto.QuizQuestionAIExplainResp, error) {
	return s.GetOrGenerateQuestionAIExplainStreamForProfile(ctx, routes, profileID, qid, selfVerify, nil)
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
	return s.GetOrGenerateQuestionAIExplainStreamForProfile(ctx, routes, createdBy, qid, selfVerify, emit)
}

// GetOrGenerateQuestionAIExplainStreamForProfile is the explicit profile-scoped streaming entry.
// Custom-bank questions (qid prefix c_) skip the cross-profile shared cache read and write, and
// the singleflight key is profileID + ":" + qid so two profiles can never share an in-flight
// custom-question explanation.
//
// GetOrGenerateQuestionAIExplainStreamForProfile 是显式的按档案流式入口。自定义题库题目（qid 以 c_
// 开头）跳过跨档案共享缓存的读写，singleflight 键为 profileID + ":" + qid，避免跨档案串联或泄露。
func (s *QuizV2Service) GetOrGenerateQuestionAIExplainStreamForProfile(ctx context.Context, routes []AskRoute, profileID, qid string, selfVerify bool, emit func(QuizAIExplainEvent)) (*dto.QuizQuestionAIExplainResp, error) {
	profileID = strings.TrimSpace(profileID)
	qid = strings.TrimSpace(qid)
	if qid == "" {
		return nil, ErrQuizQuestionNotFound
	}
	send := func(ev QuizAIExplainEvent) {
		if emit != nil {
			emit(ev)
		}
	}
	isCustom := strings.HasPrefix(qid, qv2CustomBankPrefix)
	if !isCustom {
		cached, found, err := s.GetQuestionAIExplain(ctx, qid)
		if err != nil {
			return nil, err
		}
		if found {
			send(QuizAIExplainEvent{Type: "done", Resp: cached})
			return cached, nil
		}
	}

	callKey := profileID + ":" + qid
	s.explainMu.Lock()
	if s.explainCalls == nil {
		s.explainCalls = make(map[string]*qv2ExplainCall)
	}
	if call, running := s.explainCalls[callKey]; running {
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
	s.explainCalls[callKey] = call
	s.explainMu.Unlock()

	resp, genErr := s.qv2GenerateQuestionAIExplainStream(ctx, routes, profileID, qid, selfVerify, emit)

	s.explainMu.Lock()
	delete(s.explainCalls, callKey)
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
// Custom-bank questions (c_*) are private to profileID: they are loaded through
// GetQuestionByIDForProfile (so ownership is enforced) and never read from or written to the
// cross-profile shared cache.
//
// qv2GenerateQuestionAIExplainStream 调用模型、落盘并返回真正存入的那一行。重新读取很关键：
// 若另一个进程抢先写入，返回的正文必须是缓存里的那一份，而不是本进程碰巧生成的那一份。
//
// 自定义题库题目（c_*）只属于 profileID：通过 GetQuestionByIDForProfile 加载（严格校验归属），
// 绝不读写跨档案共享缓存。
func (s *QuizV2Service) qv2GenerateQuestionAIExplainStream(ctx context.Context, routes []AskRoute, profileID, qid string, selfVerify bool, emit func(QuizAIExplainEvent)) (*dto.QuizQuestionAIExplainResp, error) {
	profileID = strings.TrimSpace(profileID)
	qid = strings.TrimSpace(qid)
	q, err := s.GetQuestionByIDForProfile(ctx, profileID, qid)
	if err != nil {
		return nil, err
	}
	content, verified, model, err := GenerateQuestionAIExplainStream(ctx, routes, q, selfVerify, emit)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(qid, qv2CustomBankPrefix) {
		return &dto.QuizQuestionAIExplainResp{
			QID:       qid,
			Content:   content,
			Verified:  verified,
			Model:     model,
			CreatedAt: time.Now().Unix(),
		}, nil
	}
	createdAt, err := s.SaveQuestionAIExplain(ctx, qid, content, verified, model, profileID)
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

// qv2ProfilePlanProgress reports an active plan's today progress for the leaderboard. The day is
// the profile's own study day (refreshHour + timezone), because that is the day its plan quota
// was counted against.
//
// qv2ProfilePlanProgress 为排行榜汇报一个活跃计划今日的进度。那一天是账号自己的学习日
// （刷新小时 + 时区），因为它的计划配额正是按那一天计的。
func (s *QuizV2Service) qv2ProfilePlanProgress(ctx context.Context, profileID string, now int64, refreshHour int, tz string) (target, done int, completed, hasActive bool) {
	db, err := s.readDB()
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
	newDone, revDone, _, _, _ := s.qv2TodayLog(ctx, profileID, row.PlanID, now, refreshHour, tz)
	target = row.DailyNew + row.DailyReview
	done = newDone + revDone
	completed = target > 0 && done >= target
	return target, done, completed, true
}

func qv2CloneLeaderboardResp(in *dto.QuizLeaderboardResp) *dto.QuizLeaderboardResp {
	if in == nil {
		return nil
	}
	out := *in
	out.Items = append([]dto.QuizLeaderboardEntryDTO{}, in.Items...)
	if in.Me != nil {
		me := *in.Me
		out.Me = &me
	}
	return &out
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

	cacheKey := currentProfileID + "|" + rangeKey + "|" + sortKey
	s.leaderboardMu.Lock()
	if s.leaderboardCache != nil {
		if entry, ok := s.leaderboardCache[cacheKey]; ok && time.Now().Before(entry.expiresAt) {
			resp := qv2CloneLeaderboardResp(entry.resp)
			s.leaderboardMu.Unlock()
			return resp, nil
		}
	}
	s.leaderboardMu.Unlock()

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

	db, err := s.readDB()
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
	timezones := make(map[string]string, len(ids))
	for _, id := range ids {
		refreshHours[id] = 2
		timezones[id] = qv2DefaultTimezone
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
				timezones[id] = qv2NormalizeTimezone(prefs.Timezone)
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
			startYmd, _, _ := qv2StudyDayBoundsInTZ(now-6*fsrsDaySeconds, rh, timezones[p.profileID])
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
				s.qv2ProfilePlanProgress(ctx, p.profileID, now, refreshHours[p.profileID], timezones[p.profileID])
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
		meTarget, meDone, meCompleted, meHasPlan := s.qv2ProfilePlanProgress(ctx, currentProfileID, now,
			refreshHours[currentProfileID], timezones[currentProfileID])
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
	s.leaderboardMu.Lock()
	if s.leaderboardCache == nil {
		s.leaderboardCache = make(map[string]qv2LeaderboardCacheEntry, 16)
	}
	if len(s.leaderboardCache) >= qv2LeaderboardCacheMax {
		for k := range s.leaderboardCache {
			delete(s.leaderboardCache, k)
			break
		}
	}
	s.leaderboardCache[cacheKey] = qv2LeaderboardCacheEntry{
		resp:      qv2CloneLeaderboardResp(out),
		expiresAt: time.Now().Add(qv2LeaderboardCacheTTL),
	}
	s.leaderboardMu.Unlock()
	return out, nil
}

// ── Wave 1A: quota modes, draw modes, start points, weekly schedule ──────────────────────

// qv2MarshalWeeklyWeights encodes seven weekday weights for the plan column (#14).
//
// qv2MarshalWeeklyWeights 把七个星期几权重编码进计划列（#14）。
func qv2MarshalWeeklyWeights(weights []float64) string {
	normalised := qv2NormalizeWeeklyWeights(weights)
	encoded, err := json.Marshal(normalised)
	if err != nil {
		return "[1,1,1,1,1,1,1]"
	}
	return string(encoded)
}

// qv2MarshalWeeklyQuotas encodes seven weekday quotas for the plan column (#14).
//
// qv2MarshalWeeklyQuotas 把七个星期几配额编码进计划列（#14）。
func qv2MarshalWeeklyQuotas(quotas []int) string {
	out := make([]int, 7)
	for i := 0; i < 7 && i < len(quotas); i++ {
		out[i] = max(0, quotas[i])
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return "[0,0,0,0,0,0,0]"
	}
	return string(encoded)
}

// qv2DailyQuota is today's resolved allowance for one plan: how many new questions and how many
// reviews, plus the two mode-specific facts the queue and the workbench need (#8/#9/#14).
//
// UnlimitedNew is the sentinel for "no new-question cap at all" (the unlimited mode), which is why
// it is a separate flag rather than a very large number: a caller that multiplies it would
// otherwise inherit a nonsense figure.
//
// qv2DailyQuota 是一个计划今日解析出来的配额：多少新题、多少复习，外加队列与工作台需要的两个模式事实
// （#8/#9/#14）。
//
// UnlimitedNew 是「新题完全不设上限」（无限制模式）的哨兵，因此它是一个独立布尔量而不是一个很大的数字：
// 否则做乘法的调用方会继承一个荒唐的数。
type qv2DailyQuota struct {
	New             int
	Review          int
	UnlimitedNew    bool
	DeadlineExpired bool
	Weekday         int
	SmartWeight     float64
	BatchTarget     int
	BatchDone       int
	BatchSeq        int
	BatchComplete   bool
	PoolExhausted   bool
}

// qv2ResolveDailyQuota is the one place a plan's quota is decided (#8/#9/#14).
//
//	fixed      — the plan's own DailyNew / DailyReview.
//	deadline   — DailyNew is replaced by ceil(unlearned / remaining days), clamped to [1, 500]
//	             remaining days; a deadline that has already passed sets DeadlineExpired and the
//	             mode degrades to fixed instead of dividing by a vanishing number.
//	unlimited  — no new cap; when BatchTarget > 0 the batch's own remaining count is what the
//	             queue is filled to, and the batch is complete when the target is met or the pool
//	             is exhausted and no flashback of this batch is still active.
//
// The seven-day smart weights multiply a fixed/deadline base by today's weight (#14). They are
// orthogonal to unlimited, where they are disabled: an uncapped mode has no quota to weigh.
//
// qv2ResolveDailyQuota 是一个计划配额唯一的决定处（#8/#9/#14）。
//
//	fixed      —— 计划自己的 DailyNew / DailyReview。
//	deadline   —— DailyNew 被换成 ceil(未学 / 剩余天数)，剩余天数夹在 [1, 500]；已经过去的截止日置
//	             DeadlineExpired 并降级按 fixed 执行，而不是去除一个正在归零的数。
//	unlimited  —— 新题不设上限；BatchTarget > 0 时队列按本批次自己的剩余数填满，而批次在目标达成、
//	             或范围取尽且本批次没有仍在回闪的卡片时判为完结。
//
// 七日智能权重乘以 fixed/deadline 的基础值（#14）。它与 unlimited 正交，在后者的模式下禁用：一个没有
// 上限的模式没有配额可加权。
func (s *QuizV2Service) qv2ResolveDailyQuota(ctx context.Context, profileID string, plan dto.QuizPlanDTO,
	total, unlearned int, now, nextRefresh int64, refreshHour int, tz string) (qv2DailyQuota, error) {

	out := qv2DailyQuota{New: plan.DailyNew, Review: plan.DailyReview}
	dayYmd, _, _ := qv2StudyDayBoundsInTZ(now, refreshHour, tz)
	if t, err := time.ParseInLocation("2006-01-02", dayYmd, qv2LoadLocation(tz)); err == nil {
		out.Weekday = int(t.Weekday())
	}

	switch qv2PlanQuotaMode(plan.QuotaMode) {
	case qv2QuotaModeUnlimited:
		out.UnlimitedNew = true
		out.New = 0
		out.BatchTarget = max(0, plan.BatchTarget)
		out.BatchSeq = max(1, plan.UnlimitedBatchSeq)
		if out.BatchTarget > 0 {
			done, err := s.qv2BatchDone(ctx, profileID, plan.PlanID, out.BatchSeq)
			if err != nil {
				return out, err
			}
			out.BatchDone = done
			out.BatchComplete = done >= out.BatchTarget
		}
		if plan.RampEnabled && plan.RampEndYmd != "" && dayYmd <= plan.RampEndYmd && plan.RampDailyReviewCap > 0 {
			if out.Review <= 0 || out.Review > plan.RampDailyReviewCap {
				out.Review = plan.RampDailyReviewCap
			}
		}
		return out, nil

	case qv2QuotaModeDeadline:
		if plan.DeadlineAt <= now {
			// An expired deadline cannot divide anything: the mode means "finish before that
			// day", and that day is gone. The plan keeps working, as a fixed one.
			//
			// 过期的截止日不能做分母：这个模式的含义是「在那天之前学完」，而那天已经过去。计划继续
			// 工作，按固定配额执行。
			out.DeadlineExpired = true
			break
		}
		remDays := int(math.Ceil(float64(plan.DeadlineAt-nextRefresh) / float64(fsrsDaySeconds)))
		remDays = qv2ClampInt(remDays, 1, qv2DeadlineMaxRemDays)
		if unlearned > 0 {
			out.New = int(math.Ceil(float64(unlearned) / float64(remDays)))
		} else {
			out.New = 0
		}
		out.New = qv2ClampInt(out.New, 0, 500)
		out.Review = plan.DailyReview
	}

	// #14: the weekly weight multiplies the base quota of a fixed or deadline plan. Only an
	// unlocked schedule is applied — before 21 study days the weights are noise, not a plan.
	//
	// #14：周权重乘以 fixed 或 deadline 计划的基础配额。只有已解锁的课表才会被应用——在 21 个学习日
	// 之前，权重只是噪声，不是计划。
	if plan.WeeklySmartEnabled {
		weights, unlocked, err := s.qv2WeeklySmartWeights(ctx, profileID, plan, now, nextRefresh, refreshHour, tz)
		if err != nil {
			return out, err
		}
		if unlocked && out.Weekday >= 0 && out.Weekday < len(weights) {
			out.SmartWeight = weights[out.Weekday]
			out.New = max(0, int(math.Round(float64(out.New)*out.SmartWeight)))
		}
	}
	// Wave 1A: ramp plan caps daily review while active (todayYmd <= rampEndYmd).
	//
	// Wave 1A：缓坡进行中（todayYmd <= rampEndYmd）限制每日复习上限。
	if plan.RampEnabled && plan.RampEndYmd != "" && dayYmd <= plan.RampEndYmd && plan.RampDailyReviewCap > 0 {
		if out.Review <= 0 || out.Review > plan.RampDailyReviewCap {
			out.Review = plan.RampDailyReviewCap
		}
	}
	return out, nil
}

// qv2BatchDone counts how many distinct questions one unlimited batch has already handed out (#8).
//
// The three predicates are not optional: profile_id keeps one reader's batch from counting another's,
// plan_id keeps two plans that both use batch 1 apart, and retracted = 0 stops a taken-back answer
// from looking like progress.
//
// qv2BatchDone 统计一个无限制批次已经发出过多少道不同的题（#8）。
//
// 三个谓词都不是可选的：profile_id 防止一位读者的批次去计另一位读者的数，plan_id 把两个都用批次 1 的
// 计划分开，retracted = 0 则不让被撤回的作答看起来像进度。
func (s *QuizV2Service) qv2BatchDone(ctx context.Context, profileID, planID string, batchSeq int) (int, error) {
	db, err := s.readDB()
	if err != nil {
		return 0, err
	}
	var n int
	err = db.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT qid) FROM quiz_review_log
		   WHERE profile_id = ? AND plan_id = ? AND batch_seq = ? AND retracted = 0`,
		profileID, planID, max(1, batchSeq)).Scan(&n)
	return n, err
}

// qv2BatchFlashbacksActive reports whether the batch still has a card in its same-day consolidation
// loop (#8). A batch is not finished while one of its questions is still being re-flashed: the reader
// has not finished that question yet.
//
// qv2BatchFlashbacksActive 报告本批次是否还有卡片处在当日巩固循环中（#8）。只要批次里还有一道题仍在
// 回闪，这个批次就没有结束：读者还没有做完那道题。
func (s *QuizV2Service) qv2BatchFlashbacksActive(ctx context.Context, profileID, planID string, batchSeq int) (bool, error) {
	db, err := s.readDB()
	if err != nil {
		return false, err
	}
	var n int
	err = db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM quiz_review_log
		   WHERE profile_id = ? AND plan_id = ? AND batch_seq = ? AND retracted = 0
		     AND source = 'flashback'
		     AND qid IN (SELECT qid FROM quiz_srs_cards
		                  WHERE profile_id = ? AND COALESCE(day_streak, 0) < ?)`,
		profileID, planID, max(1, batchSeq), profileID, qv2DayStreakTarget).Scan(&n)
	return n > 0, err
}

// NextUnlimitedBatch advances the plan's unlimited batch (#8).
//
// It refuses on a plan that is not in unlimited mode: the batch number is meaningless there, and
// silently incrementing it would make a later switch to unlimited start at an arbitrary batch.
//
// NextUnlimitedBatch 推进计划的无限制批次（#8）。
//
// 对不在无限制模式的计划它会拒绝：批次号在那里没有意义，而静默递增会让以后切到无限制模式时从一个
// 任意的批次号开始。
func (s *QuizV2Service) NextUnlimitedBatch(ctx context.Context, profileID, planID string) (*dto.QuizPlanDTO, error) {
	profileID = strings.TrimSpace(profileID)
	row, err := s.qv2LoadPlanRow(ctx, profileID, planID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("quiz v2: plan %q not found", planID)
	}
	if qv2PlanQuotaMode(row.QuotaMode) != qv2QuotaModeUnlimited {
		return nil, errors.New("quiz v2: next-batch is only available in unlimited quota mode")
	}
	db, err := s.writeDB()
	if err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE quiz_plans SET unlimited_batch_seq = COALESCE(unlimited_batch_seq, 1) + 1, updated_at = ?
		   WHERE profile_id = ? AND plan_id = ?`, time.Now().Unix(), profileID, planID); err != nil {
		return nil, err
	}
	s.bumpProfileVersion(profileID)
	updated, err := s.qv2LoadPlanRow(ctx, profileID, planID)
	if err != nil || updated == nil {
		return nil, err
	}
	snap, err := s.qv2LoadSnapshot(ctx, profileID)
	if err != nil {
		return nil, err
	}
	out, err := s.qv2PlanStats(ctx, profileID, *updated, snap)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// qv2WeeklySmartStats is the weekday histogram behind the seven-day schedule (#14): per weekday, the
// capped minute samples of the last eight weeks and how many calendar occurrences that weekday had.
//
// qv2WeeklySmartStats 是七日课表背后的星期几直方图（#14）：按星期几记录最近八周里被封顶的分钟样本，
// 以及那个星期几在窗口里出现过多少个日历日。
type qv2WeeklySmartStats struct {
	Samples []float64
	CalDays int
}

// qv2WeeklySmartStatsOf reads the profile's daily study minutes and buckets them by weekday.
//
// Only days with a positive valid study time count as active: a day the reader opened the page and
// left is neither evidence of a heavy weekday nor of a light one. Each sample is capped at
// qv2WeeklyDayCapMinutes so one marathon cannot define a weekday.
//
// qv2WeeklySmartStatsOf 读取档案的每日学习分钟数并按星期几分桶。
//
// 只有有效学习时间为正的日子才算活跃：读者打开页面又离开的那一天，既不是「这个星期几很重」的证据，也
// 不是「很轻」的证据。每个样本按 qv2WeeklyDayCapMinutes 封顶，使一次马拉松无法定义一个星期几。
func (s *QuizV2Service) qv2WeeklySmartStatsOf(ctx context.Context, profileID string, now, nextRefresh int64,
	refreshHour int, tz string) ([7]qv2WeeklySmartStats, error) {

	var out [7]qv2WeeklySmartStats
	todayYmd, _, _ := qv2StudyDayBoundsInTZ(now, refreshHour, tz)
	today, err := time.ParseInLocation("2006-01-02", todayYmd, qv2LoadLocation(tz))
	if err != nil {
		return out, err
	}
	windowStart := today.AddDate(0, 0, -7*qv2WeeklyWindowWeeks+1)
	for d := windowStart; !d.After(today); d = d.AddDate(0, 0, 1) {
		out[int(d.Weekday())].CalDays++
	}

	db, err := s.readDB()
	if err != nil {
		return out, err
	}
	rows, err := db.QueryContext(ctx,
		`SELECT day_ymd, COALESCE(valid_elapsed_ms, 0) FROM quiz_profile_daily_stats
		   WHERE profile_id = ? AND day_ymd >= ? ORDER BY day_ymd`,
		profileID, windowStart.Format("2006-01-02"))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var dayYmd string
		var ms int64
		if err := rows.Scan(&dayYmd, &ms); err != nil {
			return out, err
		}
		if ms <= 0 {
			continue
		}
		d, err := time.ParseInLocation("2006-01-02", dayYmd, qv2LoadLocation(tz))
		if err != nil {
			continue
		}
		minutes := math.Min(qv2WeeklyDayCapMinutes, float64(ms)/60000.0)
		wd := int(d.Weekday())
		out[wd].Samples = append(out[wd].Samples, minutes)
	}
	return out, rows.Err()
}

// qv2WeekdayAverages turns the histogram into one average per weekday, leaving 0 for a weekday the
// profile has not observed enough (#14).
//
// The arithmetic is deliberately NOT a trimmed mean below ten calendar days: with five samples,
// dropping the top and bottom 10% rounds to dropping one real day, and a weekday whose only heavy day
// is its best day would read as zero. Trimming starts at ten calendar days, where floor(0.1*n) is at
// least one and the sample is big enough for it to mean something.
//
// qv2WeekdayAverages 把直方图折成每个星期几一个平均值，观测不足的星期几留 0（#14）。
//
// 十个日历日以下刻意不用截尾均值：只有五个样本时，掐掉首尾 10% 实际就是掐掉一整天的真实数据，而一个
// 只有「最好那天」偏重的星期几会被读成 0。截尾从十个日历日开始，那时 floor(0.1*n) 至少是一，样本也大到
// 让截尾有意义。
func qv2WeekdayAverages(stats [7]qv2WeeklySmartStats) [7]float64 {
	var out [7]float64
	for wd := 0; wd < 7; wd++ {
		st := stats[wd]
		n := len(st.Samples)
		if n == 0 {
			continue
		}
		trim := 0
		if st.CalDays >= 10 {
			trim = n / 10
			if trim == 0 && n >= 2 {
				trim = 0
			}
		}
		sorted := append([]float64(nil), st.Samples...)
		sort.Float64s(sorted)
		kept := sorted[trim : n-trim]
		if len(kept) == 0 {
			kept = sorted
		}
		sum := 0.0
		for _, v := range kept {
			sum += v
		}
		out[wd] = sum / float64(len(kept))
	}
	return out
}

// qv2WeeklySmartWeights computes the seven normalised weekday weights of one plan (#14).
//
// It reports unlocked=false when the profile has fewer than 21 distinct study days, which is the
// cold-start gate: before that, a weekday split is noise.
//
// A weekday with no usable sample inherits the mean of the observed weekdays, so the leftover budget
// is spread smoothly instead of being handed to the heavy days a second time; if nothing at all is
// observed, the vector is the even split. Either way the seven weights sum to exactly 7.0.
//
// qv2WeeklySmartWeights 计算一个计划的七个归一化星期几权重（#14）。
//
// 当档案的不同学习日少于 21 天时返回 unlocked=false，也就是冷启动门：在此之前，按星期几拆分只是噪声。
//
// 没有可用样本的星期几继承已观测星期几的均值，使剩余预算被平滑分摊，而不是再交给偏重的那几天一次；如果
// 完全没有观测，向量就是均分。两种情况下七个权重都恰好合计 7.0。
func (s *QuizV2Service) qv2WeeklySmartWeights(ctx context.Context, profileID string, plan dto.QuizPlanDTO,
	now, nextRefresh int64, refreshHour int, tz string) ([]float64, bool, error) {

	activeDays, err := s.qv2ForecastActiveDays(ctx, profileID)
	if err != nil {
		return qv2ParseWeeklyWeights(qv2MarshalWeeklyWeights(plan.WeeklyWeights)), false, err
	}
	if activeDays < qv2WeeklySmartMinDays {
		return qv2ParseWeeklyWeights(qv2MarshalWeeklyWeights(plan.WeeklyWeights)), false, nil
	}
	if plan.WeeklyManual {
		// A hand-edited set is the reader's own decision. It is still normalised, because the
		// weekly total is the invariant the multiplication relies on.
		//
		// 手工编辑的集合是读者自己的决定。它仍然被归一化，因为每周总量正是那个乘法所依赖的不变量。
		return qv2NormalizeWeeklyWeights(plan.WeeklyWeights), true, nil
	}
	stats, err := s.qv2WeeklySmartStatsOf(ctx, profileID, now, nextRefresh, refreshHour, tz)
	if err != nil {
		return qv2ParseWeeklyWeights(qv2MarshalWeeklyWeights(plan.WeeklyWeights)), false, err
	}
	averages := qv2WeekdayAverages(stats)
	observedSum, observed := 0.0, 0
	for _, avg := range averages {
		if avg > 0 {
			observedSum += avg
			observed++
		}
	}
	fallback := 1.0
	if observed > 0 {
		fallback = observedSum / float64(observed)
	}
	weights := make([]float64, 7)
	for wd := 0; wd < 7; wd++ {
		if averages[wd] > 0 {
			weights[wd] = averages[wd]
			continue
		}
		// An under-observed weekday takes the observed mean: the remaining budget is smoothed
		// instead of being piled onto the days that already look heavy.
		//
		// 观测不足的星期几取已观测均值：剩余预算被平滑分摊，而不是堆到本来就显得重的那几天上。
		weights[wd] = fallback
	}
	return qv2NormalizeWeeklyWeights(weights), true, nil
}

// qv2PlanWeeklySmart renders the seven-day schedule of one plan (#14).
//
// qv2PlanWeeklySmart 渲染一个计划的七日课表（#14）。
func (s *QuizV2Service) qv2PlanWeeklySmart(ctx context.Context, profileID string, row *qv2PlanRow,
	now int64) (*dto.QuizWeeklySmartDTO, error) {

	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	_, _, nextRefresh := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)
	plan := row.qv2PlanDTO()
	out := &dto.QuizWeeklySmartDTO{
		RequiredDays: qv2WeeklySmartMinDays,
		Enabled:      plan.WeeklySmartEnabled,
		Manual:       plan.WeeklyManual,
		Weights:      plan.WeeklyWeights,
		Quotas:       plan.WeeklyQuotas,
	}
	activeDays, err := s.qv2ForecastActiveDays(ctx, profileID)
	if err != nil {
		return nil, err
	}
	out.ActiveDays = activeDays
	out.Unlocked = activeDays >= qv2WeeklySmartMinDays

	weights, _, err := s.qv2WeeklySmartWeights(ctx, profileID, plan, now, nextRefresh,
		prefs.RefreshHour, prefs.Timezone)
	if err != nil {
		return nil, err
	}
	out.Weights = weights
	stats, err := s.qv2WeeklySmartStatsOf(ctx, profileID, now, nextRefresh, prefs.RefreshHour, prefs.Timezone)
	if err != nil {
		return nil, err
	}
	averages := qv2WeekdayAverages(stats)
	todayYmd, _, _ := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)
	if t, err := time.ParseInLocation("2006-01-02", todayYmd, qv2LoadLocation(prefs.Timezone)); err == nil {
		out.Weekday = int(t.Weekday())
	}
	base := plan.DailyNew
	if qv2PlanQuotaMode(plan.QuotaMode) == qv2QuotaModeDeadline && plan.DeadlineAt > 0 {
		base = max(base, 1)
	}
	quotas := plan.WeeklyQuotas
	if plan.WeeklyManual {
		quotas = qv2WeeklyQuotasFromWeights(weights, base)
	}
	out.Quotas = quotas
	out.Days = make([]dto.QuizWeeklySmartDayDTO, 0, 7)
	for wd := 0; wd < 7; wd++ {
		day := dto.QuizWeeklySmartDayDTO{
			Weekday:    wd,
			ActiveDays: len(stats[wd].Samples),
			TotalDays:  stats[wd].CalDays,
			AvgMinutes: qv2Round2(averages[wd]),
			Weight:     qv2Round2(weights[wd]),
			Quota:      quotas[wd],
		}
		out.Days = append(out.Days, day)
	}
	if out.Weekday >= 0 && out.Weekday < 7 {
		out.TodayWeight = qv2Round2(weights[out.Weekday])
		out.TodayQuota = quotas[out.Weekday]
		if out.TodayQuota == 0 {
			out.TodayQuota = max(0, int(math.Round(float64(base)*weights[out.Weekday])))
		}
	}
	return out, nil
}

// SavePlanWeeklySmart writes the seven-day schedule of one plan (#14) and answers with the recomputed
// schedule, so the editor shows exactly what the server will use.
//
// qv2PlanRow has no WeeklyWeightsJSONOrEmpty method in the DTO view, so the plan is reloaded after the
// write: that keeps the response honest even when the request only flipped the enabled flag.
//
// SavePlanWeeklySmart 写入一个计划的七日课表（#14），并回答重算后的课表，使编辑器看到的正是服务端将要
// 使用的东西。
//
// DTO 视图里没有 WeeklyWeightsJSONOrEmpty 方法，因此写入后重新加载计划：这样即使请求只翻转了开关，
// 响应也是诚实的。
func (s *QuizV2Service) SavePlanWeeklySmart(ctx context.Context, profileID, planID string,
	req dto.QuizWeeklySmartReq) (*dto.QuizWeeklySmartDTO, error) {

	profileID = strings.TrimSpace(profileID)
	row, err := s.qv2LoadPlanRow(ctx, profileID, planID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("quiz v2: plan %q not found", planID)
	}
	if qv2PlanQuotaMode(row.QuotaMode) == qv2QuotaModeUnlimited {
		return nil, errors.New("quiz v2: the seven-day schedule is not available in unlimited quota mode")
	}
	enabled := row.WeeklySmartEnabled != 0
	manual := row.WeeklyManual != 0
	weights := qv2ParseWeeklyWeights(row.WeeklyWeightsJSON)
	quotas := qv2ParseWeeklyQuotas(row.WeeklyQuotasJSON)
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	if req.WeeklyManual != nil {
		manual = *req.WeeklyManual
	}
	if req.WeeklyQuotas != nil {
		quotas = req.WeeklyQuotas
	}
	switch {
	case req.WeeklyQuotas != nil && manual:
		// #14: the quotas the reader edited are authoritative; the weights are derived from them so
		// the two can never disagree.
		//
		// #14：读者编辑过的配额为准；权重由它反推，使两者永远不会互相矛盾。
		weights = qv2WeeklyWeightsFromQuotas(req.WeeklyQuotas)
	case req.WeeklyWeights != nil:
		weights = qv2NormalizeWeeklyWeights(req.WeeklyWeights)
	}

	db, err := s.writeDB()
	if err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE quiz_plans SET weekly_smart_enabled = ?, weekly_weights_json = ?,
		        weekly_quotas_json = ?, weekly_manual = ?, updated_at = ?
		   WHERE profile_id = ? AND plan_id = ?`,
		qv2BoolToInt(enabled), qv2MarshalWeeklyWeights(weights), qv2MarshalWeeklyQuotas(quotas),
		qv2BoolToInt(manual), time.Now().Unix(), profileID, planID); err != nil {
		return nil, err
	}
	s.bumpProfileVersion(profileID)
	updated, err := s.qv2LoadPlanRow(ctx, profileID, planID)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, fmt.Errorf("quiz v2: plan %q disappeared", planID)
	}
	return s.qv2PlanWeeklySmart(ctx, profileID, updated, time.Now().Unix())
}

// GetPlanWeeklySmart renders the seven-day schedule without changing it (#14).
//
// GetPlanWeeklySmart 只渲染七日课表而不改动它（#14）。
func (s *QuizV2Service) GetPlanWeeklySmart(ctx context.Context, profileID, planID string) (*dto.QuizWeeklySmartDTO, error) {
	row, err := s.qv2LoadPlanRow(ctx, strings.TrimSpace(profileID), planID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("quiz v2: plan %q not found", planID)
	}
	return s.qv2PlanWeeklySmart(ctx, strings.TrimSpace(profileID), row, time.Now().Unix())
}

// ── Start points and preset mastery (#10) ────────────────────────────────────────────────

// qv2PresetReason is the graduated_reason a start-point rule writes. It is the only value the
// undo path is allowed to clear, which is what keeps a hand-marked 「已掌握」 untouched.
//
// qv2PresetReason 是起始点规则写入的 graduated_reason。它是撤回路径唯一允许清除的值，也正是它使手工标记的
// 「已掌握」不被碰。
const qv2PresetReason = "preset"

// qv2PresetMasterLimit bounds how many questions one call may pre-graduate. A million-question scope
// with the start point on the last question would otherwise write a million rows inside one request.
//
// qv2PresetMasterLimit 限制一次调用最多预置多少题。否则一个百万题的范围、起始点又在最后一题时，会在一次
// 请求里写下一百万行。
const qv2PresetMasterLimit = 20000

// qv2PlanSubjectPoint resolves one subject's start point to an exact question, snapped to its
// shared-stem group head (#10).
//
// The snap is not cosmetic: entering a case cluster in the middle hands the reader an A3 item whose
// stem lives on a sibling question. Snapping to the group head means the cluster is always entered at
// its first member, whichever member the reader clicked.
//
// qv2PlanSubjectPoint 把一个学科的起始点解析成确切的题目，并吸附到共用题干题组的组首（#10）。
//
// 吸附不是装饰：从中间进入病例串，会把一道题干在兄弟题上的 A3 题交给读者。吸附到组首意味着无论读者点的是
// 哪一个成员，病例串总是从它的第一个成员进入。
func (s *QuizV2Service) qv2PlanSubjectPoint(ctx context.Context, profileID string, plan dto.QuizPlanDTO, point dto.QuizPlanStartPoint) (*qv2QuestionRow, error) {
	banks, idx, err := s.qv2BanksFor(ctx, profileID)
	if err != nil {
		return nil, err
	}
	w := &qv2Where{}
	qv2ApplyScope(w, "", plan.Scope, idx)
	qv2ApplyModes(w, plan.QModes, plan.TypeStrs)
	if bank := strings.TrimSpace(point.Bank); bank != "" {
		w.add("bank_key = ?", bank)
	}
	if subject := qv2ScopeID(point.Subject); subject != "" {
		w.add("subject_id = ?", subject)
	}
	if chapter := qv2ScopeID(point.Chapter); chapter != "" {
		w.add("chapter_id = ?", chapter)
	}

	qid := strings.TrimSpace(point.QID)
	if qid != "" {
		row, err := banks.question(ctx, qid)
		if err != nil {
			return nil, err
		}
		if row != nil {
			return s.qv2SnapToGroupHead(ctx, banks, w, row)
		}
	}
	// No qid: the client knows the position in the reading order but not the id. The nearest row at
	// or after that position is the point, which is what a slider can honestly send.
	//
	// 没有 qid：客户端知道阅读顺序里的位置但不知道 id。该位置处或之后的最近一行就是那个点，也正是滑块能
	// 诚实发出来的东西。
	order := qv2DefaultOrder
	if qv2DrawDirection(point.Direction) == "desc" {
		order = `bank_key, subject_id, chapter_id, sort_order DESC, qid DESC`
	}
	w.add("sort_order >= ?", max(0, point.SortOrder))
	q := `SELECT ` + qv2QuestionCols + ` FROM quiz_questions` + w.clause() + ` ORDER BY ` + order + ` LIMIT 1`
	args := append([]any{}, w.args...)
	row, err := qv2ScanQuestionRow(ctx, banks.sys, q, args)
	if err != nil {
		return nil, err
	}
	if row == nil && banks.hasCustom {
		cond, cargs := qv2CustomClause(w, banks.profileID)
		cq := `SELECT ` + qv2CustomQuestionCols + ` FROM quiz_custom_questions` + cond + ` ORDER BY ` + order + ` LIMIT 1`
		row, err = qv2ScanQuestionRow(ctx, banks.user, cq, cargs)
		if err != nil {
			return nil, err
		}
	}
	if row == nil {
		return nil, nil
	}
	return s.qv2SnapToGroupHead(ctx, banks, w, row)
}

// qv2SnapToGroupHead moves a resolved point to the first member of its shared-stem group.
//
// qv2SnapToGroupHead 把已解析的起始点移到它共用题干题组的第一个成员。
func (s *QuizV2Service) qv2SnapToGroupHead(ctx context.Context, banks *qv2Banks, w *qv2Where,
	row *qv2QuestionRow) (*qv2QuestionRow, error) {

	if row == nil || strings.TrimSpace(row.GroupKey) == "" {
		return row, nil
	}
	groupWhere := w.clone()
	groupWhere.add("group_key = ?", row.GroupKey)
	order := `group_seq, qid`
	db := banks.sys
	q := `SELECT ` + qv2QuestionCols + ` FROM quiz_questions` + groupWhere.clause() + ` ORDER BY ` + order + ` LIMIT 1`
	args := append([]any{}, groupWhere.args...)
	if qv2IsCustomBankKey(qv2CustomBankKeyOfQID(row.GroupKey)) {
		db = banks.user
		cond, cargs := qv2CustomClause(groupWhere, banks.profileID)
		q = `SELECT ` + qv2CustomQuestionCols + ` FROM quiz_custom_questions` + cond + ` ORDER BY ` + order + ` LIMIT 1`
		args = cargs
	}
	if db == nil {
		return row, nil
	}
	head, err := qv2ScanQuestionRow(ctx, db, q, args)
	if err != nil || head == nil {
		return row, err
	}
	return head, nil
}

// qv2ScanQuestionRow reads at most one question row through a query that already carries its LIMIT.
//
// qv2ScanQuestionRow 通过一条已带 LIMIT 的查询最多读一行题目。
func qv2ScanQuestionRow(ctx context.Context, db *sql.DB, query string, args []any) (*qv2QuestionRow, error) {
	if db == nil {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	row, err := qv2ScanQuestion(rows)
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// PreviewPlanStart answers "which question would I actually begin at, and what is before it" (#10).
//
// qv2PlanSubjectQIDs returns the questions of one subject that precede a point in reading order, which
// is exactly the set the preset rule and its undo operate on. The limit is applied inside SQL so a
// million-question subject cannot be materialised in Go.
//
// qv2PlanSubjectQIDs 返回某个学科在阅读顺序上位于一个起始点之前的题目，正是预置规则及其撤回所操作的集合。
// 上限在 SQL 内施加，使一个百万题的学科不会在 Go 里被物化。
func (s *QuizV2Service) qv2PlanSubjectQIDs(ctx context.Context, profileID string, plan dto.QuizPlanDTO,
	point dto.QuizPlanStartPoint) ([]string, error) {

	// #10: no point means nothing precedes it. Without this guard an empty qid would fall through
	// to the "nearest position" branch and resolve to the subject's first row, which would make
	// "clear the start point" look like "the point is still the first question" and leave every
	// preset row unrestorable.
	//
	// #10：没有起始点意味着它之前没有题。没有这道护栏，空 qid 会落到「最近位置」分支并解析成学科的
	// 第一行，使「清空起始点」看起来像「起始点仍是第一题」，从而让全部预置行无法还原。
	if strings.TrimSpace(point.QID) == "" {
		return nil, nil
	}
	banks, idx, err := s.qv2BanksFor(ctx, profileID)
	if err != nil {
		return nil, err
	}
	w := &qv2Where{}
	qv2ApplyScope(w, "", plan.Scope, idx)
	qv2ApplyModes(w, plan.QModes, plan.TypeStrs)
	if bank := strings.TrimSpace(point.Bank); bank != "" {
		w.add("bank_key = ?", bank)
	}
	if subject := qv2ScopeID(point.Subject); subject != "" {
		w.add("subject_id = ?", subject)
	}
	row, err := s.qv2PlanSubjectPoint(ctx, profileID, plan, point)
	if err != nil || row == nil {
		return nil, err
	}
	if qv2DrawDirection(point.Direction) == "desc" {
		w.add("(chapter_id, sort_order, qid) > (?, ?, ?)", row.ChapterID, row.SortOrder, row.QID)
		order := `bank_key, subject_id, chapter_id, sort_order DESC, qid DESC`
		return banks.candidateQIDs(ctx, w, order)
	}
	w.add("(chapter_id, sort_order, qid) < (?, ?, ?)", row.ChapterID, row.SortOrder, row.QID)
	return banks.candidateQIDs(ctx, w, qv2DefaultOrder)
}

// planScopeOrder is the ascending reading order used by both the preset rule and the preview count.
//
// planScopeOrder 是预置规则与预览计数共用的升序阅读顺序。
func planScopeOrder() string { return qv2DefaultOrder }

// PreviewPlanStart runs the point resolution without changing anything (#10).
//
// PreviewPlanStart 只解析起始点，不改动任何东西（#10）。
func (s *QuizV2Service) PreviewPlanStart(ctx context.Context, profileID string,
	req dto.QuizPlanPreviewStartReq) (*dto.QuizPlanPreviewStartResp, error) {

	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	scope := dto.QuizPlanScope{
		Banks:    qv2TrimList(req.Scope.Banks),
		Subjects: qv2TrimList(req.Scope.Subjects),
		Chapters: qv2TrimList(req.Scope.Chapters),
	}
	plan := dto.QuizPlanDTO{Scope: scope, QModes: req.QModes, TypeStrs: req.TypeStrs}
	point := dto.QuizPlanStartPoint{
		Subject: strings.TrimSpace(req.SubjectID), Chapter: strings.TrimSpace(req.ChapterID),
		QID: strings.TrimSpace(req.QID), SortOrder: req.SortOrder, Direction: req.Direction,
	}
	if len(scope.Banks) == 1 {
		point.Bank = scope.Banks[0]
	}
	row, err := s.qv2PlanSubjectPoint(ctx, profileID, plan, point)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, errors.New("quiz v2: no question matches that start point")
	}
	prior, err := s.qv2PlanSubjectQIDs(ctx, profileID, plan, dto.QuizPlanStartPoint{
		Bank: row.BankKey, Subject: row.SubjectID, QID: row.QID, Direction: point.Direction,
	})
	if err != nil {
		return nil, err
	}
	return &dto.QuizPlanPreviewStartResp{
		QID:            row.QID,
		BankKey:        row.BankKey,
		SubjectID:      row.SubjectID,
		SubjectName:    row.SubjectName,
		ChapterID:      row.ChapterID,
		ChapterName:    row.ChapterName,
		GroupKey:       row.GroupKey,
		StemHead:       qv2StemHead(row.Stem, 2),
		SortOrder:      row.SortOrder,
		PriorCount:     len(prior),
		AlignedToGroup: strings.TrimSpace(row.GroupKey) != "",
		Direction:      qv2DrawDirection(point.Direction),
	}, nil
}

// qv2StemHead returns the first n non-empty lines of a stem, which is what the editor shows so the
// reader can recognise the point they picked.
//
// qv2StemHead 返回题干的前 n 个非空行，编辑器用它让读者认出自己选的点。
func qv2StemHead(stem string, n int) string {
	out := make([]string, 0, n)
	for _, line := range strings.Split(strings.ReplaceAll(stem, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out = append(out, line)
		if len(out) >= n {
			break
		}
	}
	return strings.Join(out, "\n")
}

// PresetMasterBefore pre-graduates the completely unlearned questions before every start point of a
// plan (#10).
//
// "Completely unlearned" is the whole safety rule: a question that already has a card or a state row
// is skipped, so this can never overwrite a real learning record or bury a mistake in the wrong book.
// The rows it writes carry graduated_reason = 'preset' and attempt_count = 0, which is what lets the
// bootstrap leave them out of the accuracy denominator (otherwise a reader would exceed 100%).
//
// PresetMasterBefore 把一个计划每个起始点之前完全未学的题预置为已掌握（#10）。
//
// 「完全未学」就是全部安全规则：已经有卡片或状态行的题会被跳过，因此它绝不会覆盖真实的学习记录，也不会把
// 一个错误埋进错题本。它写入的行带 graduated_reason = 'preset' 与 attempt_count = 0，这正是首屏能把它们
// 排除在正确率分母之外的原因（否则读者会超过 100%）。
func (s *QuizV2Service) PresetMasterBefore(ctx context.Context, profileID string, plan dto.QuizPlanDTO) (int, error) {
	if len(plan.StartPoints) == 0 || !qv2DrawUsesStartPoint(plan.DrawMode) {
		return 0, nil
	}
	subjects := make([]string, 0, len(plan.StartPoints))
	for subject := range plan.StartPoints {
		subjects = append(subjects, subject)
	}
	sort.Strings(subjects)

	now := time.Now().Unix()
	due := now + int64(fsrs5MaxS)*fsrsDaySeconds
	db, err := s.writeDB()
	if err != nil {
		return 0, err
	}
	written := 0
	defer func() {
		if written > 0 {
			s.bumpProfileVersion(profileID)
		}
	}()
	for _, subject := range subjects {
		point := dto.QuizPlanStartPoint{
			Subject: subject, QID: plan.StartPoints[subject],
			Direction: qv2DrawDirection(plan.DrawMode),
		}
		qids, err := s.qv2PlanSubjectQIDs(ctx, profileID, plan, point)
		if err != nil {
			return written, err
		}
		for _, qid := range qids {
			if written >= qv2PresetMasterLimit {
				return written, nil
			}
			// Two NOT EXISTS clauses are the entire guard: an existing card means the question has a
			// memory, an existing state row means the reader touched it. Either one wins over the
			// preset.
			//
			// 两个 NOT EXISTS 就是全部护栏：已有卡片说明这道题有记忆，已有状态行说明读者碰过它。任何
			// 一个都胜过预置。
			res, err := db.ExecContext(ctx,
				`INSERT INTO quiz_srs_cards
				   (profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at,
				    grade, day_reps, day_recovered, day_ymd, day_failed, last_interval, overdue_days,
				    fuzz_pct, last_r, last_h, algo_ver)
				 SELECT ?, ?, ?, ?, ?, 0, 0, ?, 0, ?, 0, 0, '', 0, 3650, 0, 0, 0, 0, 2
				  WHERE NOT EXISTS (SELECT 1 FROM quiz_srs_cards WHERE profile_id = ? AND qid = ?)
				    AND NOT EXISTS (SELECT 1 FROM quiz_user_state WHERE profile_id = ? AND qid = ?)`,
				profileID, qid, FSRSStateReview, fsrs5MaxS, 5.0, due, GradeMastered,
				profileID, qid, profileID, qid)
			if err != nil {
				return written, err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				continue
			}
			if _, err := db.ExecContext(ctx,
				`INSERT INTO quiz_user_state
				   (profile_id, qid, status, last_choice, last_correct, attempt_count, wrong_count,
				    streak_correct, dont_know_count, partial_count, guessed_count, direct_master_count,
				    is_wrong_book, is_favorite, note_text, updated_at, best_streak, last_streak_day,
				    graduated_reason, clean_streak, last_clean_at, misclick_count)
				 VALUES (?, ?, ?, '', 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, '', ?, 0, '', ?, 0, 0, 0)
				 ON CONFLICT(profile_id, qid) DO NOTHING`,
				profileID, qid, QuizStatusMastered, now, qv2PresetReason); err != nil {
				return written, err
			}
			written++
		}
	}
	return written, nil
}

// UndoPresetMasters restores the questions a previous start point had pre-graduated but the new one no
// longer precedes (#10).
//
// Only rows that are still exactly as the preset wrote them are restored: graduated_reason = 'preset'
// AND attempt_count = 0. A question the reader has since answered, or marked 「已掌握」 by hand, is a
// real record and is left alone — which is the difference between "undo my start point" and "erase my
// history".
//
// UndoPresetMasters 还原那些「上一个起始点预置过、而新起始点不再位于其之前」的题（#10）。
//
// 只还原仍然完全保持预置写入时样子的行：graduated_reason = 'preset' 且 attempt_count = 0。读者此后答过的、
// 或手工标为「已掌握」的题是真实记录，保持不动——这正是「撤销我的起始点」与「抹掉我的历史」的区别。
func (s *QuizV2Service) UndoPresetMasters(ctx context.Context, profileID string, plan dto.QuizPlanDTO,
	prevStartPoints map[string]string, subjects []string) (int, error) {

	if len(subjects) == 0 || len(prevStartPoints) == 0 {
		return 0, nil
	}
	db, err := s.writeDB()
	if err != nil {
		return 0, err
	}
	direction := qv2DrawDirection(plan.DrawMode)
	restored := 0
	defer func() {
		if restored > 0 {
			s.bumpProfileVersion(profileID)
		}
	}()
	for _, subject := range qv2TrimList(subjects) {
		oldQID := strings.TrimSpace(prevStartPoints[subject])
		if oldQID == "" {
			continue
		}
		oldBefore, err := s.qv2PlanSubjectQIDs(ctx, profileID, plan, dto.QuizPlanStartPoint{
			Subject: subject, QID: oldQID, Direction: direction,
		})
		if err != nil {
			return restored, err
		}
		newBefore, err := s.qv2PlanSubjectQIDs(ctx, profileID, plan, dto.QuizPlanStartPoint{
			Subject: subject, QID: strings.TrimSpace(plan.StartPoints[subject]), Direction: direction,
		})
		if err != nil {
			return restored, err
		}
		stillBefore := make(map[string]struct{}, len(newBefore))
		for _, qid := range newBefore {
			stillBefore[qid] = struct{}{}
		}
		// The difference is what the OLD point had skipped but the NEW point no longer precedes.
		//
		// 差集正是旧起始点曾跳过、而新起始点不再位于其之前的那些题。
		diff := make([]string, 0, len(oldBefore))
		for _, qid := range oldBefore {
			if _, still := stillBefore[qid]; !still {
				diff = append(diff, qid)
			}
		}
		for _, chunk := range qv2Chunks(diff, qv2ChunkSize) {
			if len(chunk) == 0 {
				continue
			}
			in := qv2In(len(chunk))
			args := append([]any{profileID}, qv2AnyStrings(chunk)...)
			// The preset marker lives on quiz_user_state.graduated_reason (the card table has no
			// such column), so the card is matched through the state row it was written beside.
			//
			// 预置标记存放在 quiz_user_state.graduated_reason 上（卡片表没有这一列），因此卡片通过与它
			// 一起写入的状态行来匹配。
			res, err := db.ExecContext(ctx,
				`DELETE FROM quiz_srs_cards WHERE profile_id = ? AND qid IN `+in+`
				   AND EXISTS (SELECT 1 FROM quiz_user_state s
				                WHERE s.profile_id = quiz_srs_cards.profile_id
				                  AND s.qid = quiz_srs_cards.qid
				                  AND COALESCE(s.graduated_reason, '') = ?
				                  AND COALESCE(s.attempt_count, 0) = 0)`,
				append(args, qv2PresetReason)...)
			if err != nil {
				return restored, err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				restored += int(n)
			}
			if _, err := db.ExecContext(ctx,
				`DELETE FROM quiz_user_state WHERE profile_id = ? AND qid IN `+in+`
				   AND COALESCE(graduated_reason, '') = ? AND COALESCE(attempt_count, 0) = 0`,
				append(args, qv2PresetReason)...); err != nil {
				return restored, err
			}
		}
	}
	return restored, nil
}

// ── Back-pressure (#13) ──────────────────────────────────────────────────────────────────

// qv2BackpressureStreak counts the consecutive complete study days whose done count stayed under 80%
// of that day's own quota (#13).
//
// Three exclusions are the whole correctness of this figure and each of them is deliberate:
//
//  1. deadline and unlimited plans are skipped entirely: their quota is not a fixed number, so
//     "below 80% of it" is not a meaningful judgement.
//  2. days before the plan was created are not counted, because a plan cannot have been missed
//     before it existed.
//  3. a day whose quota was zero is skipped rather than counted as a miss: nothing was asked of the
//     reader that day.
//
// When the seven-day schedule is on, that weekday's own quota is the denominator instead of the
// plan's flat DailyNew, because it is the number the reader was actually shown.
//
// qv2BackpressureStreak 统计连续多少个完整学习日的完成量低于当日自身配额的 80%（#13）。
//
// 三个排除项就是全部正确性，每一个都是刻意的：
//
//  1. deadline 与 unlimited 计划完全跳过：它们的配额不是一个固定数字，因此「低于它的 80%」不是一个
//     有意义的判断。
//  2. 计划创建之前的日子不计入，因为计划在存在之前不可能被「没完成」。
//  3. 配额为零的日子跳过而不是算作未完成：那天没有对读者提出任何要求。
//
// 开启七日课表时，分母是该星期几自己的配额，而不是计划上那个固定 DailyNew，因为那才是读者真正看到的数字。
func (s *QuizV2Service) qv2BackpressureStreak(ctx context.Context, profileID string, row qv2PlanRow,
	now int64) (int, error) {
	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	return s.qv2BackpressureStreakWithPrefs(ctx, profileID, row, now, prefs)
}

// qv2BackpressureStreakWithPrefs is qv2BackpressureStreak with already-loaded scheduling prefs,
// so plan listing and queue building do not reload them per plan. It fetches the whole 29-day
// range in one query and computes the streak in memory.
//
// qv2BackpressureStreakWithPrefs 复用已加载的调度偏好，避免计划列表与队列逐计划重复读取；
// 它用一条范围查询取回 29 天日志，再在内存中计算连击。
func (s *QuizV2Service) qv2BackpressureStreakWithPrefs(ctx context.Context, profileID string, row qv2PlanRow,
	now int64, prefs qv2SchedulePrefs) (int, error) {

	plan := row.qv2PlanDTO()
	mode := qv2PlanQuotaMode(plan.QuotaMode)
	if mode == qv2QuotaModeDeadline || mode == qv2QuotaModeUnlimited {
		return 0, nil
	}
	dayYmd, _, nextRefresh := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)

	weights := qv2ParseWeeklyWeights(row.WeeklyWeightsJSON)
	quotas := qv2ParseWeeklyQuotas(row.WeeklyQuotasJSON)
	weeklyUnlocked := false
	if plan.WeeklySmartEnabled {
		if w, ok, werr := s.qv2WeeklySmartWeights(ctx, profileID, plan, now, nextRefresh, prefs.RefreshHour, prefs.Timezone); werr == nil && ok {
			weights = w
			weeklyUnlocked = true
		}
	}

	loc := qv2LoadLocation(prefs.Timezone)
	today, err := time.ParseInLocation("2006-01-02", dayYmd, loc)
	if err != nil {
		return 0, err
	}
	createdDay := time.Unix(max(0, row.CreatedAt), 0).In(loc).Format(qv2DayLayout)
	startDay := today.AddDate(0, 0, -29).Format(qv2DayLayout)
	endDay := today.AddDate(0, 0, -1).Format(qv2DayLayout)

	db, err := s.readDB()
	if err != nil {
		return 0, err
	}
	doneByDay := make(map[string]int, 29)
	rows, err := db.QueryContext(ctx,
		`SELECT day_ymd, COALESCE(new_done, 0) + COALESCE(review_done, 0)
		   FROM quiz_plan_daily_logs
		  WHERE profile_id = ? AND plan_id = ? AND day_ymd >= ? AND day_ymd <= ?`,
		profileID, plan.PlanID, startDay, endDay)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var day string
		var done int
		if err := rows.Scan(&day, &done); err != nil {
			rows.Close()
			return 0, err
		}
		doneByDay[day] = done
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	streak := 0
	for i := 1; i < 30; i++ {
		day := today.AddDate(0, 0, -i).Format(qv2DayLayout)
		if day < createdDay {
			break
		}
		baseNew := plan.DailyNew
		if weeklyUnlocked {
			wd := int(today.AddDate(0, 0, -i).Weekday())
			if quotas[wd] > 0 {
				baseNew = quotas[wd]
			} else if wd < len(weights) && weights[wd] > 0 {
				baseNew = max(0, int(math.Round(float64(plan.DailyNew)*weights[wd])))
			}
		}
		quota := baseNew + plan.DailyReview
		if quota <= 0 {
			continue
		}
		done := doneByDay[day]
		if float64(done) >= qv2BackpressureRatio*float64(quota) {
			break
		}
		streak++
	}
	return streak, nil
}

// GetPlanBackpressure reports the #13 warning without changing anything.
//
// GetPlanBackpressure 只报告 #13 提醒，不改动任何东西。
func (s *QuizV2Service) GetPlanBackpressure(ctx context.Context, profileID, planID string) (*dto.QuizBackpressureStreakDTO, error) {
	row, err := s.qv2LoadPlanRow(ctx, strings.TrimSpace(profileID), planID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("quiz v2: plan %q not found", planID)
	}
	now := time.Now().Unix()
	streak, err := s.qv2BackpressureStreak(ctx, strings.TrimSpace(profileID), *row, now)
	if err != nil {
		return nil, err
	}
	out := &dto.QuizBackpressureStreakDTO{
		ConsecutiveDays: streak,
		DismissedAt:     row.BackpressureDismissedAt,
	}
	out.Active = streak >= qv2BackpressureDays &&
		(now-row.BackpressureDismissedAt) > qv2BackpressureSnoozeSeconds
	return out, nil
}

// TriggerPlanBackpressure applies the reader's confirmed adjustment, or snoozes the warning (#13).
//
// The ratio is clamped to 0.1..0.9 and applied to the plan's current quota, which is written into
// prev_quota_json so one call can undo it exactly. A dismissal only records the moment: the warning
// comes back after seven days, because a routine that has not changed has not changed.
//
// TriggerPlanBackpressure 应用读者已确认的调整，或让提醒静默（#13）。
//
// 比例夹到 0.1..0.9 并作用在计划当前配额上，写进 prev_quota_json，使一次调用就能精确撤销它。关掉提醒只记下
// 时刻：七天后提醒会回来，因为没变的作息就是没变。
func (s *QuizV2Service) TriggerPlanBackpressure(ctx context.Context, profileID, planID string,
	req dto.QuizBackpressureTriggerReq) (*dto.QuizBackpressureTriggerResp, error) {

	profileID = strings.TrimSpace(profileID)
	row, err := s.qv2LoadPlanRow(ctx, profileID, planID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("quiz v2: plan %q not found", planID)
	}
	now := time.Now().Unix()
	streak, err := s.qv2BackpressureStreak(ctx, profileID, *row, now)
	if err != nil {
		return nil, err
	}
	db, err := s.writeDB()
	if err != nil {
		return nil, err
	}
	out := &dto.QuizBackpressureTriggerResp{OK: true, ConsecutiveDays: streak}
	if req.Dismiss && req.Ratio <= 0 {
		if _, err := db.ExecContext(ctx,
			`UPDATE quiz_plans SET backpressure_dismissed_at = ?, updated_at = ?
			   WHERE profile_id = ? AND plan_id = ?`, now, now, profileID, planID); err != nil {
			return nil, err
		}
		out.DismissedAt = now
	} else {
		ratio := req.Ratio
		if ratio <= 0 {
			ratio = 0.8
		}
		ratio = math.Min(0.9, math.Max(0.1, ratio))
		snapshot := dto.QuizPlanQuotaSnapshotDTO{
			DailyNew:    row.DailyNew,
			DailyReview: row.DailyReview,
			SavedAt:     now,
		}
		encoded, _ := json.Marshal(snapshot)
		newDaily := max(0, int(math.Round(float64(row.DailyNew)*ratio)))
		newReview := max(0, int(math.Round(float64(row.DailyReview)*ratio)))
		if _, err := db.ExecContext(ctx,
			`UPDATE quiz_plans
			    SET daily_new = ?, daily_review = ?, prev_quota_json = ?,
			        backpressure_dismissed_at = ?, updated_at = ?
			  WHERE profile_id = ? AND plan_id = ?`,
			newDaily, newReview, string(encoded), now, now, profileID, planID); err != nil {
			return nil, err
		}
		out.Ratio = ratio
		out.DismissedAt = now
	}
	s.bumpProfileVersion(profileID)
	updated, err := s.qv2LoadPlanRow(ctx, profileID, planID)
	if err != nil {
		return nil, err
	}
	if updated != nil {
		snap, err := s.qv2LoadSnapshot(ctx, profileID)
		if err == nil {
			if d, err := s.qv2PlanStats(ctx, profileID, *updated, snap); err == nil {
				out.Plan = d
			}
		}
		if out.Plan.PlanID == "" {
			out.Plan = updated.qv2PlanDTO()
		}
	}
	return out, nil
}

// RampPlanRestart redistributes overdue cards across a 3/5/7-day ramp, or cancels an active
// ramp without rolling back already redistributed due dates.
//
// RampPlanRestart 把逾期卡片匀散到 3/5/7 天缓坡中，或取消当前缓坡（不回滚已分摊的到期日）。
func (s *QuizV2Service) RampPlanRestart(ctx context.Context, profileID, planID string,
	req dto.QuizPlanRampRestartReq) (*dto.QuizPlanRampRestartResp, error) {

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
	now := time.Now().Unix()
	db, err := s.writeDB()
	if err != nil {
		return nil, err
	}

	if req.Cancel {
		if _, err := db.ExecContext(ctx,
			`UPDATE quiz_plans
			    SET ramp_enabled = 0, ramp_daily_review_cap = 0, ramp_end_ymd = '', updated_at = ?
			  WHERE profile_id = ? AND plan_id = ?`, now, profileID, planID); err != nil {
			return nil, err
		}
		s.bumpProfileVersion(profileID)
		updated, err := s.qv2LoadPlanRow(ctx, profileID, planID)
		if err != nil {
			return nil, err
		}
		snap, err := s.qv2LoadSnapshot(ctx, profileID)
		if err != nil {
			return nil, err
		}
		planDTO, err := s.qv2PlanStats(ctx, profileID, *updated, snap)
		if err != nil {
			planDTO = updated.qv2PlanDTO()
		}
		return &dto.QuizPlanRampRestartResp{Plan: planDTO, Redistributed: 0}, nil
	}

	days := req.Days
	if days != 3 && days != 5 && days != 7 {
		days = 5
	}
	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	todayYmd, _, nextRefresh := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)
	banks, idx, err := s.qv2BanksFor(ctx, profileID)
	if err != nil {
		return nil, err
	}
	snap, err := s.qv2LoadSnapshot(ctx, profileID)
	if err != nil {
		return nil, err
	}
	planDTO := row.qv2PlanDTO()
	scope, err := qv2ResolvePlanScope(ctx, banks, idx, planDTO)
	if err != nil {
		return nil, err
	}
	_, usage, err := s.qv2PlanProgress(ctx, banks, profileID, *row, snap, scope, false)
	if err != nil {
		return nil, err
	}

	overdue := make([]string, 0, len(snap.due))
	for qid := range snap.due {
		if _, isDup := snap.dups[qid]; isDup {
			continue
		}
		if _, inScope := usage.Facts[qid]; !inScope {
			continue
		}
		card, ok := snap.cardMap[qid]
		if !ok || card.DueAt > now || card.Stability >= 3000 {
			continue
		}
		overdue = append(overdue, qid)
	}
	qv2SortDueQIDs(overdue, snap, now)
	totalOverdue := len(overdue)
	if totalOverdue == 0 {
		planDTO, err := s.qv2PlanStats(ctx, profileID, *row, snap)
		if err != nil {
			planDTO = row.qv2PlanDTO()
		}
		return &dto.QuizPlanRampRestartResp{Plan: planDTO, Redistributed: 0}, nil
	}

	dailyCap := req.DailyReviewCap
	if dailyCap <= 0 {
		dailyCap = max(5, int(math.Ceil(float64(totalOverdue)/float64(days))))
	}
	day0Keep := min(dailyCap, int(math.Ceil(float64(totalOverdue)/float64(days))))
	rest := overdue[day0Keep:]
	perDay := make([]int, days)
	perDay[0] = day0Keep
	futureDays := days - 1
	base := len(rest) / futureDays
	rem := len(rest) % futureDays

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	idxRest := 0
	for d := 1; d < days; d++ {
		cnt := base
		if d-1 < rem {
			cnt++
		}
		perDay[d] = cnt
		if cnt == 0 {
			continue
		}
		dueAt := nextRefresh + int64(d)*fsrsDaySeconds
		chunkQIDs := rest[idxRest : idxRest+cnt]
		idxRest += cnt
		for _, chunk := range qv2Chunks(chunkQIDs, qv2ChunkSize) {
			q := `UPDATE quiz_srs_cards SET due_at = ? WHERE profile_id = ? AND qid IN ` + qv2In(len(chunk))
			args := append([]any{dueAt, profileID}, qv2AnyStrings(chunk)...)
			if _, err := tx.ExecContext(ctx, q, args...); err != nil {
				return nil, err
			}
		}
	}
	loc := qv2LoadLocation(prefs.Timezone)
	rampEndYmd := todayYmd
	if t, perr := time.ParseInLocation(qv2DayLayout, todayYmd, loc); perr == nil {
		rampEndYmd = t.AddDate(0, 0, days-1).Format(qv2DayLayout)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE quiz_plans
		    SET ramp_enabled = 1, ramp_days = ?, ramp_started_at = ?, ramp_end_ymd = ?,
		        ramp_daily_review_cap = ?, updated_at = ?
		  WHERE profile_id = ? AND plan_id = ?`,
		days, now, rampEndYmd, dailyCap, now, profileID, planID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.bumpProfileVersion(profileID)

	updated, err := s.qv2LoadPlanRow(ctx, profileID, planID)
	if err != nil {
		return nil, err
	}
	newSnap, err := s.qv2LoadSnapshot(ctx, profileID)
	if err != nil {
		return nil, err
	}
	newPlan, err := s.qv2PlanStats(ctx, profileID, *updated, newSnap)
	if err != nil {
		newPlan = updated.qv2PlanDTO()
	}
	return &dto.QuizPlanRampRestartResp{
		Plan:          newPlan,
		Redistributed: len(rest),
		PerDay:        perDay,
	}, nil
}

// ── Retraction (Ops-1 + #12) ─────────────────────────────────────────────────────────────

// qv2FindRetractableLog finds the newest answer row of one question that has not been retracted yet.
//
// An explicit attempt id pins the exact row; without one the newest original answer decides, which is
// what a reader who just pressed the wrong button means. Adjust rows and the retraction sources are
// excluded because none of them is an answer that can be taken back.
//
// qv2FindRetractableLog 找到一道题最新一条尚未被撤回的作答行。
//
// 显式给出 attempt id 就锁定那一行；没有时由最新的原始作答决定，这正是刚按错按钮的读者所表达的意思。重判行
// 与撤回类 source 被排除，因为它们都不是可以撤回的作答。
func (s *QuizV2Service) qv2FindRetractableLog(ctx context.Context, profileID, qid, attemptID string) (*qv2ReviewLog, error) {
	db, err := s.readDB()
	if err != nil {
		return nil, err
	}
	query := `SELECT ` + qv2ReviewLogCols + `
	            FROM quiz_review_log
	           WHERE profile_id = ? AND qid = ? AND COALESCE(retracted, 0) = 0
	             AND source NOT IN ('adjust','misclick','retract','undo_learned')`
	args := []any{profileID, qid}
	if id := strings.TrimSpace(attemptID); id != "" {
		query += ` AND attempt_id = ?`
		args = append(args, id)
	}
	query += ` ORDER BY rowid DESC LIMIT 1`
	var l qv2ReviewLog
	if err := qv2ScanReviewLog(db.QueryRowContext(ctx, query, args...), &l); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	l.ProfileID = profileID
	l.QID = qid
	return &l, nil
}

// RetractAnswer takes back one recorded answer and restores the exact pre-answer snapshot
// (Ops-1 + #12).
//
// The row is marked retracted = 1 rather than deleted, and no second row is ever inserted: the
// partial unique attempt index would reject a conflicting insert anyway, and keeping the row is what
// lets an idempotent replay of the original submission still find its verdict. Everything the answer
// moved is put back from the *_before columns it stored:
//
//	card  — state, stability, difficulty, due date, last review, last interval, overdue days, the
//	        per-day counters (day reps / recovered / failed / streak / difficulty drop / flashback
//	        sequence / wrong-cleared day) and the day key itself. A card the answer created is
//	        deleted instead of being left as a row of zeros.
//	state — is_wrong_book, graduated_reason, clean_streak, last_clean_at, and the attempt / flashback
//	        / wrong counters; the status is then re-derived from the surviving history so it reflects
//	        the answer that really came before.
//	stats — the day's profile aggregate and the plan's daily log give back what the answer took.
//
// RetractAnswer 撤回一次已记录的作答，并精确还原作答前的快照（Ops-1 + #12）。
//
// 该行被标记为 retracted = 1 而不是删除，且绝不插入第二行：部分唯一 attempt 索引本来就会拒绝冲突的插入，
// 而保留这一行正是让原始提交的幂等重放仍能找到它的判定。这次作答推动的一切都由它存下的 *_before 列放回去：
//
//	卡片 —— 状态、stability、difficulty、到期日、上次复习、上次间隔、逾期天数，以及按日计数（当日回闪数 /
//	        找回数 / 失败数 / 连对 / 难度下降量 / 回闪序号 / 错题清除日）与日键本身。由这次作答创建的卡片会被
//	        删除，而不是留成一行零。
//	状态 —— is_wrong_book、graduated_reason、clean_streak、last_clean_at，以及作答 / 回闪 / 错误计数；随后
//	        状态由幸存的历史重新推导，使它反映真正发生在它之前的那次作答。
//	统计 —— 当日的档案聚合与计划的日日志退回这次作答取走的东西。
func (s *QuizV2Service) RetractAnswer(ctx context.Context, profileID string,
	req dto.QuizRetractReq) (*dto.QuizRetractResp, error) {

	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	qid := strings.TrimSpace(req.QID)
	if qid == "" {
		return nil, errors.New("quiz v2: qid required")
	}
	reason := strings.ToLower(strings.TrimSpace(req.Reason))
	if reason != "undo_learned" {
		reason = "misclick"
	}
	prefs := s.qv2ProfileSchedulePrefs(ctx, profileID)
	now := time.Now().Unix()
	dayYmd, _, nextRefresh := qv2StudyDayBoundsInTZ(now, prefs.RefreshHour, prefs.Timezone)

	st, err := s.qv2LoadState(ctx, profileID, qid)
	if err != nil {
		return nil, err
	}
	if st == nil {
		st = &dto.QuizUserStateDTO{QID: qid, Status: QuizStatusUndone}
	}
	card, err := s.qv2LoadCard(ctx, profileID, qid)
	if err != nil {
		return nil, err
	}
	day, err := s.qv2LoadCardDay(ctx, profileID, qid)
	if err != nil {
		return nil, err
	}
	resp := &dto.QuizRetractResp{QID: qid, Reason: reason, RestoredUserState: *st}
	if qv2CardExists(card) {
		resp.RestoredSRS = qv2CardDTODay(qid, card, day, now, nextRefresh)
	}

	last, err := s.qv2FindRetractableLog(ctx, profileID, qid, req.AttemptID)
	if err != nil {
		return nil, err
	}
	if last == nil {
		resp.DailyStats = s.qv2DailyStatsSummary(ctx, profileID, strings.TrimSpace(req.PlanID),
			now, prefs.RefreshHour, prefs.Timezone)
		return resp, nil
	}

	db, err := s.writeDB()
	if err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE quiz_review_log SET retracted = 1 WHERE profile_id = ? AND id = ?`,
		profileID, last.ID); err != nil {
		return nil, err
	}

	// Card restoration. The before-snapshot is complete except for lapses, which is derived from the
	// grade the retracted answer carried.
	//
	// 卡片还原。前置快照是完整的，除了 lapses——它由被撤回作答所带的评分推导。
	createdCard := (last.RepsBefore == 0 && last.StabilityBefore <= 0 && last.StateBefore == 0) ||
		(last.Flags&qv2FlagQuickSlash != 0 && last.RepsBefore == 0 && last.StateBefore == 0)
	if createdCard {
		if err := s.qv2DeleteCard(ctx, profileID, qid); err != nil {
			return nil, err
		}
		resp.RestoredSRS = nil
	} else {
		restored := FSRSCard{
			State:              last.StateBefore,
			Stability:          last.StabilityBefore,
			Difficulty:         last.DifficultyBefore,
			Reps:               last.RepsBefore,
			Lapses:             card.Lapses,
			DueAt:              last.DueBefore,
			LastReviewAt:       last.LastReviewBefore,
			Grade:              last.Grade,
			DayReps:            last.DayRepsBefore,
			DayRecovered:       last.DayRecoveredBefore,
			DayFailed:          last.DayFailedBefore,
			DayYmd:             last.DayYmdBefore,
			LastInterval:       last.IntervalBefore,
			OverdueDays:        last.OverdueDays,
			FuzzPct:            card.FuzzPct,
			AlgoVer:            last.AlgoVer,
			StabilityBeforeDay: card.StabilityBeforeDay,
		}
		if last.Grade == GradeAgain && !last.IsFlashback {
			restored.Lapses = max(0, card.Lapses-1)
		}
		if restored.DayYmd == "" {
			restored.DayYmd = dayYmd
		}
		if err := s.qv2SaveCard(ctx, profileID, qid, restored); err != nil {
			return nil, err
		}
		restoredDay := qv2CardDay{
			DayStreak:       last.DayStreakBefore,
			DayDDrop:        last.DayDDropBefore,
			FlashbackSeq:    last.FlashbackSeqBefore,
			WrongClearedYmd: last.WrongClearedYmdBefore,
		}
		if err := s.qv2SaveCardDay(ctx, profileID, qid, restoredDay); err != nil {
			return nil, err
		}
		resp.RestoredSRS = qv2CardDTODay(qid, restored, restoredDay, now, nextRefresh)
	}

	// User-state restoration: the *Before facts first, then the counters, then the status re-derived
	// from the surviving history.
	//
	// 用户态还原：先放回 *Before 事实，再退计数，最后由幸存的历史重新推导状态。
	st.IsWrongBook = last.IsWrongBookBefore != 0
	if last.Flags&qv2FlagQuickSlash != 0 {
		// Undo a quick-slash graduation: clear the "quick" reason and give back DirectMasterCount.
		//
		// 回滚快斩毕业：清除 "quick" 原因并退回 DirectMasterCount。
		if st.GraduatedReason == "quick" || last.GraduatedReasonBefore == "quick" {
			st.GraduatedReason = ""
		} else {
			st.GraduatedReason = last.GraduatedReasonBefore
		}
		st.DirectMasterCount = max(0, st.DirectMasterCount-1)
	} else {
		st.GraduatedReason = last.GraduatedReasonBefore
	}
	st.CleanStreak = last.CleanStreakBefore
	st.LastCleanAt = last.LastCleanAtBefore
	if last.IsFlashback {
		st.FlashbackCount = max(0, st.FlashbackCount-1)
	} else {
		st.AttemptCount = max(0, st.AttemptCount-1)
		switch {
		case last.Grade == GradeGuess:
			st.GuessedCount = max(0, st.GuessedCount-1)
		case last.Grade == GradePartial:
			st.PartialCount = max(0, st.PartialCount-1)
		case last.Grade == GradeAgain:
			st.WrongCount = max(0, st.WrongCount-1)
		}
	}
	if reason == "misclick" {
		st.MisclickCount++
	}
	st.UpdatedAt = now
	if err := s.qv2RederiveStateFromHistory(ctx, profileID, qid, st); err != nil {
		return nil, err
	}
	if err := s.qv2SaveState(ctx, profileID, *st); err != nil {
		return nil, err
	}
	if err := s.qv2DeleteAIDiagnosis(ctx, profileID, qid, last.AttemptID); err != nil {
		s.logger.Warn("quiz v2: retract diagnosis delete failed",
			zap.String("profile", profileID), zap.String("qid", qid), zap.Error(err))
	}
	if !last.IsFlashback {
		planID := qv2FirstNonEmpty(strings.TrimSpace(req.PlanID), last.PlanID)
		s.qv2RevertRetractedAnswerStats(ctx, profileID, planID, prefs, last, last.RepsBefore == 0)
	}

	resp.OK = true
	resp.Reverted = true
	resp.RestoredUserState = *st
	resp.DailyStats = s.qv2DailyStatsSummary(ctx, profileID, strings.TrimSpace(req.PlanID),
		now, prefs.RefreshHour, prefs.Timezone)
	s.bumpProfileVersion(profileID)
	return resp, nil
}

// ── Scope report (#3 / #21) ──────────────────────────────────────────────────────────────

// EstimatePlanScopeReport is the plan editor's live scope report (#3/#21).
//
// It answers three questions the editor used to guess at: how many questions the scope holds, how
// many of them are already learned, and why the number is small when it is. The breakdown by type is
// what turns "0 questions" into "you ticked 名词解释 but this bank has none".
//
// A custom bank whose key is missing from the user database is counted as zero instead of falling
// back to the whole default bank: the old fallback made a deleted import look like the entire
// library, which is the bug #21 was filed for.
//
// EstimatePlanScopeReport 是计划编辑器的范围实时报告（#3/#21）。
//
// 它回答编辑器过去只能靠猜的三个问题：范围内有多少题、其中多少已学，以及数字偏小时的原因。按题型细分正是
// 把「0 题」变成「你勾了名词解释但这个题库里没有」的东西。
//
// 用户库里找不到键的自定义题库按零计，而不是回退到整个默认题库：旧的兜底让一个被删掉的导入看起来像整个
// 题库，那正是 #21 被提出的原因。
func (s *QuizV2Service) EstimatePlanScopeReport(ctx context.Context, profileID string,
	req dto.QuizPlanEstimateReq) (*dto.QuizPlanEstimateResp, error) {

	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	scope := dto.QuizPlanScope{
		Banks:    qv2TrimList(req.Scope.Banks),
		Subjects: qv2TrimList(req.Scope.Subjects),
		Chapters: qv2TrimList(req.Scope.Chapters),
	}
	banks, idx, err := s.qv2BanksFor(ctx, profileID)
	if err != nil {
		return nil, err
	}
	// A scope that names only private banks never touches the system library, and a named private
	// bank that does not exist yields zero rather than the default bank's questions.
	//
	// 只点名私有题库的范围完全不碰系统题库，而一个不存在的私有题库得到零，而不是默认题库的题目。
	if len(scope.Banks) > 0 {
		allCustom := true
		for _, b := range scope.Banks {
			if !qv2IsCustomBankKey(b) {
				allCustom = false
				break
			}
		}
		if allCustom {
			banks = banks.customOnly()
		}
	}
	wScope := &qv2Where{}
	qv2ApplyScope(wScope, "", scope, idx)
	w := wScope.clone()
	qv2ApplyModes(w, req.QModes, req.TypeStrs)
	total, err := banks.count(ctx, w)
	if err != nil {
		return nil, err
	}
	out := &dto.QuizPlanEstimateResp{
		Count:           total,
		TotalInScope:    total,
		ByTypeBreakdown: []dto.QuizTypeCountDTO{},
	}
	out.LearnedInScope = 0
	out.Unlearned = total

	// The breakdown and the learned count come from two cheap aggregates rather than a full scan.
	// The breakdown is computed on the unpruned scope so the UI can render every type in the
	// chosen subjects/chapters and disable qModes-excluded ones.
	//
	// 细分与已学数来自两次便宜的聚合，而不是一次全表扫描。
	// 细分在未裁剪的范围上计算，使界面能渲染所选学科/章节中的全部题型。
	breakdown, err := s.qv2ScopeTypeBreakdown(ctx, banks, wScope)
	if err == nil {
		out.ByTypeBreakdown = breakdown
	}
	if learned, err := s.qv2ScopeLearnedCount(ctx, profileID, scope, req.QModes, req.TypeStrs, idx); err == nil {
		out.LearnedInScope = learned
		out.Unlearned = max(0, total-learned)
	}
	switch {
	case total == 0:
		if len(req.QModes) > 0 || len(req.TypeStrs) > 0 {
			out.ScopeHintCode = "filtered_by_type"
		} else {
			out.ScopeHintCode = "low_scope_volume"
		}
	case out.Unlearned == 0 && total > 0:
		out.ScopeHintCode = "exhausted"
	case total < 20:
		out.ScopeHintCode = "low_scope_volume"
	}
	return out, nil
}

// qv2ScopeLearnedCount counts how many questions of a scope the profile has already answered.
//
// It walks the reader's own state rows (M of them) instead of the scope (N of them), which is the same
// O(M) trick qv2ScopeUsage uses.
//
// qv2ScopeLearnedCount 统计一个范围内该档案已经作答过多少题。
//
// 它遍历读者自己的状态行（M 条）而不是范围（N 道），与 qv2ScopeUsage 使用的是同一个 O(M) 技巧。
func (s *QuizV2Service) qv2ScopeLearnedCount(ctx context.Context, profileID string, scope dto.QuizPlanScope,
	qModes []int, typeStrs []string, idx *qv2NodeIndex) (int, error) {
	db, err := s.readDB()
	if err != nil {
		return 0, err
	}
	rows, err := db.QueryContext(ctx,
		`SELECT qid FROM quiz_user_state WHERE profile_id = ? AND attempt_count > 0`, profileID)
	if err != nil {
		return 0, err
	}
	qids := make([]string, 0, 256)
	for rows.Next() {
		var qid string
		if err := rows.Scan(&qid); err != nil {
			rows.Close()
			return 0, err
		}
		qids = append(qids, qid)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	if len(qids) == 0 {
		return 0, nil
	}
	banks, _, err := s.qv2BanksFor(ctx, profileID)
	if err != nil {
		return 0, err
	}
	facts, err := banks.scopeFacts(ctx, qids)
	if err != nil {
		return 0, err
	}
	matcher := qv2NewScopeMatcher(scope, qModes, typeStrs, idx)
	n := 0
	for _, qid := range qids {
		if f, ok := facts[qid]; ok && matcher.matches(f) {
			n++
		}
	}
	return n, nil
}

// qv2ScopeTypeBreakdown groups a scope by (q_mode, type_str). It runs one GROUP BY per source, which
// the covering index answers without touching question bodies. The system-bank half is cached by
// bank generation with singleflight merging, while the custom half is always read fresh.
//
// qv2ScopeTypeBreakdown 按 (q_mode, type_str) 对一个范围分组。它对每个来源跑一次 GROUP BY，覆盖索引即可
// 回答，无需碰题目正文。系统题库部分按题库世代缓存并合并并发请求，自定义题库部分始终实时读取。
func (s *QuizV2Service) qv2ScopeTypeBreakdown(ctx context.Context, banks *qv2Banks, w *qv2Where) ([]dto.QuizTypeCountDTO, error) {
	out := make([]dto.QuizTypeCountDTO, 0, 8)
	collect := func(db *sql.DB, q string, args []any) ([]dto.QuizTypeCountDTO, error) {
		if db == nil {
			return nil, nil
		}
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var list []dto.QuizTypeCountDTO
		for rows.Next() {
			var item dto.QuizTypeCountDTO
			if err := rows.Scan(&item.QMode, &item.TypeStr, &item.Count); err != nil {
				return nil, err
			}
			list = append(list, item)
		}
		return list, rows.Err()
	}
	if banks.sys != nil {
		gen := banks.bankGen
		if gen == 0 {
			gen = s.currentBankGen()
		}
		key := fmt.Sprintf("type|%d|%s|%v", gen, w.clause(), w.args)
		val, err := s.sysAggGetOrLoad(ctx, key, gen, qv2SysAggCacheTTL, func(loadCtx context.Context) (any, error) {
			rows, err := banks.sys.QueryContext(loadCtx,
				`SELECT COALESCE(q_mode, 0), COALESCE(type_str, ''), COUNT(*)
				   FROM quiz_questions`+w.clause()+` GROUP BY 1, 2 ORDER BY 3 DESC, 1, 2`,
				w.args...)
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			list := make([]dto.QuizTypeCountDTO, 0, 8)
			for rows.Next() {
				var item dto.QuizTypeCountDTO
				if err := rows.Scan(&item.QMode, &item.TypeStr, &item.Count); err != nil {
					return nil, err
				}
				list = append(list, item)
			}
			return list, rows.Err()
		})
		if err != nil {
			return nil, err
		}
		if rows, ok := val.([]dto.QuizTypeCountDTO); ok {
			out = append(out, rows...)
		}
	}
	if banks.hasCustom && banks.user != nil {
		cond, args := qv2CustomClause(w, banks.profileID)
		rows, err := collect(banks.user,
			`SELECT COALESCE(q_mode, 0), COALESCE(type_str, ''), COUNT(*)
			   FROM quiz_custom_questions`+cond+` GROUP BY 1, 2 ORDER BY 3 DESC, 1, 2`,
			args)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	qv2SortTypeBreakdown(out)
	return out, nil
}

// qv2SortTypeBreakdown orders type breakdown rows by count desc, qMode asc, typeStr asc.
func qv2SortTypeBreakdown(out []dto.QuizTypeCountDTO) []dto.QuizTypeCountDTO {
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		if out[i].QMode != out[j].QMode {
			return out[i].QMode < out[j].QMode
		}
		return out[i].TypeStr < out[j].TypeStr
	})
	return out
}

// ── Question facets ─────────────────────────────────────────────────────────────────────

// qv2EmptyQuestionFacets returns the zero facet set with non-nil slices so the response always
// carries arrays rather than null.
func qv2EmptyQuestionFacets() *dto.QuizQuestionFacetsResp {
	return &dto.QuizQuestionFacetsResp{
		Subjects: []dto.QuizFacetNodeDTO{},
		Chapters: []dto.QuizFacetNodeDTO{},
		Types:    []dto.QuizTypeCountDTO{},
	}
}

// qv2SortFacetNodes orders facet nodes by count desc, then id asc.
func qv2SortFacetNodes(out []dto.QuizFacetNodeDTO) []dto.QuizFacetNodeDTO {
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// qv2AddFacetCount merges one (id, title, count) into a facet map while preserving first-seen order.
func qv2AddFacetCount(out map[string]*dto.QuizFacetNodeDTO, order *[]string, id, title string, count int) {
	id = strings.TrimSpace(id)
	title = strings.TrimSpace(title)
	if id == "" {
		id = title
	}
	if id == "" {
		return
	}
	if title == "" {
		title = id
	}
	if cur, ok := out[id]; ok {
		cur.Count += count
		if cur.Title == cur.ID && title != id {
			cur.Title = title
		}
		return
	}
	out[id] = &dto.QuizFacetNodeDTO{ID: id, Title: title, Count: count}
	*order = append(*order, id)
}

func qv2FacetNodesFromMap(out map[string]*dto.QuizFacetNodeDTO, order []string) []dto.QuizFacetNodeDTO {
	nodes := make([]dto.QuizFacetNodeDTO, 0, len(order))
	for _, id := range order {
		if n, ok := out[id]; ok {
			nodes = append(nodes, *n)
		}
	}
	return qv2SortFacetNodes(nodes)
}

// qv2CollectFacetGroups runs one GROUP BY over a question source and merges it into out.
func qv2CollectFacetGroups(ctx context.Context, db *sql.DB, table, where string, args []any,
	idCol, titleCol string, out map[string]*dto.QuizFacetNodeDTO, order *[]string) error {

	if db == nil {
		return nil
	}
	rows, err := db.QueryContext(ctx,
		`SELECT COALESCE(`+idCol+`, ''), COALESCE(`+titleCol+`, ''), COUNT(*)
		   FROM `+table+where+` GROUP BY 1, 2`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, title string
		var count int
		if err := rows.Scan(&id, &title, &count); err != nil {
			return err
		}
		qv2AddFacetCount(out, order, id, title, count)
	}
	return rows.Err()
}

// qv2QueryFacetGroups aggregates one subject or chapter facet column across both sources.
func qv2QueryFacetGroups(ctx context.Context, banks *qv2Banks, w *qv2Where,
	idCol, titleCol string) ([]dto.QuizFacetNodeDTO, error) {

	out := make(map[string]*dto.QuizFacetNodeDTO)
	order := make([]string, 0)
	if banks.sys != nil {
		if err := qv2CollectFacetGroups(ctx, banks.sys, "quiz_questions", w.clause(), w.args,
			idCol, titleCol, out, &order); err != nil {
			return nil, err
		}
	}
	if banks.hasCustom && banks.user != nil {
		cond, args := qv2CustomClause(w, banks.profileID)
		if err := qv2CollectFacetGroups(ctx, banks.user, "quiz_custom_questions", cond, args,
			idCol, titleCol, out, &order); err != nil {
			return nil, err
		}
	}
	return qv2FacetNodesFromMap(out, order), nil
}

// qv2FactMatchesNode mirrors qv2NodeFilter in Go for the user-subset facet path: a tree node id
// expands to its chapters, while a leaf, bare id, identity or name matches the stored columns.
func qv2FactMatchesNode(f qv2ScopeFacts, column, raw string, idx *qv2NodeIndex) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return true
	}
	match := func(value string) bool {
		if column == "subject_id" {
			return f.SubjectID == value || f.SubjectID == raw || f.SubjectName == value || f.SubjectName == raw
		}
		return f.ChapterID == value || f.ChapterID == raw || f.ChapterName == value || f.ChapterName == raw
	}
	if n := idx.node(raw); n != nil {
		if len(n.Children) > 0 {
			if f.BankKey != n.BankKey {
				return false
			}
			for _, chapter := range n.Chapters {
				if f.ChapterID == chapter {
					return true
				}
			}
			return false
		}
		return match(n.scopeValue())
	}
	return match(qv2ScopeID(raw))
}

func qv2CloneQuestionFacets(in *dto.QuizQuestionFacetsResp) *dto.QuizQuestionFacetsResp {
	if in == nil {
		return nil
	}
	return &dto.QuizQuestionFacetsResp{
		Subjects: append([]dto.QuizFacetNodeDTO{}, in.Subjects...),
		Chapters: append([]dto.QuizFacetNodeDTO{}, in.Chapters...),
		Types:    append([]dto.QuizTypeCountDTO{}, in.Types...),
	}
}

func (s *QuizV2Service) qv2ComputeQuestionFacets(ctx context.Context, banks *qv2Banks, idx *qv2NodeIndex,
	bank, subjectID, chapterID string) (*dto.QuizQuestionFacetsResp, error) {
	wBank := &qv2Where{}
	if bank != "" {
		wBank.add("bank_key = ?", bank)
	}
	subjects, err := qv2QueryFacetGroups(ctx, banks, wBank, "subject_id", "subject_name")
	if err != nil {
		return nil, err
	}
	wSubject := wBank.clone()
	qv2NodeFilter(wSubject, "subject_id", subjectID, idx)
	chapters, err := qv2QueryFacetGroups(ctx, banks, wSubject, "chapter_id", "chapter_name")
	if err != nil {
		return nil, err
	}
	wAll := wSubject.clone()
	qv2NodeFilter(wAll, "chapter_id", chapterID, idx)
	types, err := s.qv2ScopeTypeBreakdown(ctx, banks, wAll)
	if err != nil {
		return nil, err
	}
	return &dto.QuizQuestionFacetsResp{Subjects: subjects, Chapters: chapters, Types: types}, nil
}

// QuestionFacets returns the subjects, chapters and type breakdown available under the current
// filter. The wrong-book and favorite modes are computed from the profile's own state rows and
// never fall back to the whole bank. System-only requests are cached per bank generation with
// singleflight merging.
//
// QuestionFacets 返回当前筛选条件下可用的学科、章节与题型分面。错题本与收藏模式只根据本档案自己的
// 状态行计算，绝不回退到整个题库。纯系统题库请求按题库世代缓存并合并并发请求。
func (s *QuizV2Service) QuestionFacets(ctx context.Context, profileID string,
	req dto.QuizQuestionFacetsReq) (*dto.QuizQuestionFacetsResp, error) {

	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	bank := strings.TrimSpace(req.Bank)
	subjectID := strings.TrimSpace(req.SubjectID)
	chapterID := strings.TrimSpace(req.ChapterID)

	banks, idx, err := s.qv2BanksFor(ctx, profileID)
	if err != nil {
		return nil, err
	}
	if qv2IsCustomBankKey(bank) {
		banks = banks.customOnly()
	}
	if mode == "wrong" || mode == "favorite" {
		return s.qv2UserSubsetFacets(ctx, profileID, banks, idx, mode, bank, subjectID, chapterID)
	}
	if !banks.hasCustom && banks.sys != nil {
		gen := banks.bankGen
		if gen == 0 {
			gen = s.currentBankGen()
		}
		key := fmt.Sprintf("facets|%d|%s|%s|%s", gen, bank, subjectID, chapterID)
		val, err := s.sysAggGetOrLoad(ctx, key, gen, qv2SysAggCacheTTL, func(loadCtx context.Context) (any, error) {
			return s.qv2ComputeQuestionFacets(loadCtx, &qv2Banks{sys: banks.sys, bankGen: gen}, idx, bank, subjectID, chapterID)
		})
		if err != nil {
			return nil, err
		}
		if resp, ok := val.(*dto.QuizQuestionFacetsResp); ok {
			return qv2CloneQuestionFacets(resp), nil
		}
	}
	return s.qv2ComputeQuestionFacets(ctx, banks, idx, bank, subjectID, chapterID)
}

// qv2UserSubsetFacets builds facets from the profile's wrong-book or favorite qids only.
func (s *QuizV2Service) qv2UserSubsetFacets(ctx context.Context, profileID string, banks *qv2Banks,
	idx *qv2NodeIndex, mode, bank, subjectID, chapterID string) (*dto.QuizQuestionFacetsResp, error) {

	db, err := s.readDB()
	if err != nil {
		return nil, err
	}
	column := "is_wrong_book"
	if mode == "favorite" {
		column = "is_favorite"
	}
	rows, err := db.QueryContext(ctx,
		`SELECT qid FROM quiz_user_state WHERE profile_id = ? AND `+column+` != 0`, profileID)
	if err != nil {
		return nil, err
	}
	qids := make([]string, 0, 64)
	for rows.Next() {
		var qid string
		if err := rows.Scan(&qid); err != nil {
			rows.Close()
			return nil, err
		}
		qids = append(qids, qid)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(qids) == 0 {
		return qv2EmptyQuestionFacets(), nil
	}
	facts, err := banks.scopeFacts(ctx, qids)
	if err != nil {
		return nil, err
	}

	subjectMap := make(map[string]*dto.QuizFacetNodeDTO)
	subjectOrder := make([]string, 0)
	chapterMap := make(map[string]*dto.QuizFacetNodeDTO)
	chapterOrder := make([]string, 0)
	type typeKey struct {
		qMode   int
		typeStr string
	}
	typeCounts := make(map[typeKey]int)

	for _, qid := range qids {
		f, ok := facts[qid]
		if !ok {
			continue
		}
		if bank != "" && f.BankKey != bank {
			continue
		}
		qv2AddFacetCount(subjectMap, &subjectOrder, f.SubjectID, f.SubjectName, 1)
		if !qv2FactMatchesNode(f, "subject_id", subjectID, idx) {
			continue
		}
		qv2AddFacetCount(chapterMap, &chapterOrder, f.ChapterID, f.ChapterName, 1)
		if !qv2FactMatchesNode(f, "chapter_id", chapterID, idx) {
			continue
		}
		typeCounts[typeKey{qMode: f.QMode, typeStr: f.TypeStr}]++
	}

	types := make([]dto.QuizTypeCountDTO, 0, len(typeCounts))
	for k, count := range typeCounts {
		types = append(types, dto.QuizTypeCountDTO{QMode: k.qMode, TypeStr: k.typeStr, Count: count})
	}
	qv2SortTypeBreakdown(types)
	return &dto.QuizQuestionFacetsResp{
		Subjects: qv2FacetNodesFromMap(subjectMap, subjectOrder),
		Chapters: qv2FacetNodesFromMap(chapterMap, chapterOrder),
		Types:    types,
	}, nil
}

// ── Feedback inbox (#2) ──────────────────────────────────────────────────────────────────

// SubmitFeedback files one question report (#2).
//
// A private c_* bank is refused: the admin inbox aggregates across every profile, so accepting a
// reader's own imported question would put one reader's material in front of another. The stem,
// options and answer are snapshotted at filing time so the inbox still shows what the reader saw
// after the bank is replaced.
//
// SubmitFeedback 提交一条题目反馈（#2）。
//
// 私有 c_* 题库被拒绝：admin 收件箱跨全部档案聚合，因此接受读者自己导入的题目会把一位读者的材料摆到另一位
// 读者面前。题干、选项与答案在提交时抓取快照，使题库被替换后收件箱仍能显示读者当时看到的内容。
func (s *QuizV2Service) SubmitFeedback(ctx context.Context, profileID string,
	req dto.QuizFeedbackReq) (*dto.QuizFeedbackDTO, error) {

	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	qid := strings.TrimSpace(req.QID)
	if qid == "" {
		return nil, errors.New("quiz v2: qid required")
	}
	category := strings.TrimSpace(req.Category)
	if category == "" {
		category = "other"
	}
	bankID := strings.TrimSpace(req.BankID)
	if bankID == "" {
		bankID = qv2CustomBankKeyOfQID(qid)
	}
	if qv2IsCustomBankKey(bankID) || qv2IsCustomQID(qid) {
		return nil, errors.New("quiz v2: feedback is not accepted for private banks")
	}
	q, err := s.qv2QuestionForProfile(ctx, profileID, qid)
	if err != nil {
		return nil, err
	}
	if q == nil {
		return nil, fmt.Errorf("quiz v2: question %q not found", qid)
	}
	if bankID == "" {
		bankID = q.BankKey
	}
	now := time.Now().Unix()
	db, err := s.writeDB()
	if err != nil {
		return nil, err
	}
	res, err := db.ExecContext(ctx,
		`INSERT INTO quiz_feedback
		   (profile_id, qid, bank_id, category, detail, stem_snap, options_snap, answer_snap,
		    status, resolved_by, resolved_note, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'open', '', '', ?, ?)`,
		profileID, qid, bankID, category, strings.TrimSpace(req.Detail), q.Stem,
		qv2FirstNonEmpty(q.OptionsJSON, "[]"), q.Answer, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &dto.QuizFeedbackDTO{
		ID:          id,
		QID:         qid,
		BankID:      bankID,
		Category:    category,
		Detail:      strings.TrimSpace(req.Detail),
		StemSnap:    q.Stem,
		OptionsSnap: qv2FirstNonEmpty(q.OptionsJSON, "[]"),
		AnswerSnap:  q.Answer,
		Status:      "open",
		CreatedAt:   now,
		UpdatedAt:   now,
	}, nil
}

// ListFeedback reads the feedback inbox (#2).
//
// The admin scope aggregates every profile and requires IsOwnerProfile; the default scope returns
// only this profile's own reports. Both answer with the same shape so the workbench renders either.
//
// ListFeedback 读取反馈收件箱（#2）。
//
// admin 视图跨全部档案聚合并要求 IsOwnerProfile；默认视图只返回本档案自己的反馈。两者以同一种形状回答，
// 使工作台渲染任一种都一样。
func (s *QuizV2Service) ListFeedback(ctx context.Context, profileID, scope, status string,
	limit int) (*dto.QuizFeedbackListResp, error) {

	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	admin := strings.EqualFold(strings.TrimSpace(scope), "admin")
	if admin && !s.IsOwnerProfile(profileID) {
		return nil, errors.New("quiz v2: owner access required")
	}
	limit = qv2ClampInt(limit, 1, 200)
	if limit == 0 {
		limit = 50
	}
	db, err := s.readDB()
	if err != nil {
		return nil, err
	}
	where := `WHERE 1 = 1`
	args := []any{}
	if !admin {
		where += ` AND profile_id = ?`
		args = append(args, profileID)
	}
	if st := strings.ToLower(strings.TrimSpace(status)); st != "" {
		where += ` AND status = ?`
		args = append(args, st)
	}
	out := &dto.QuizFeedbackListResp{Items: []dto.QuizFeedbackDTO{}}
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM quiz_feedback `+where+` AND status = 'open'`, args...).
		Scan(&out.OpenCount); err != nil {
		return nil, err
	}
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM quiz_feedback `+where, args...).Scan(&out.Total); err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx,
		`SELECT id, qid, bank_id, category, detail, stem_snap, options_snap, answer_snap,
		        status, resolved_by, resolved_note, created_at, updated_at
		   FROM quiz_feedback `+where+` ORDER BY created_at DESC, id DESC LIMIT ?`,
		append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var f dto.QuizFeedbackDTO
		if err := rows.Scan(&f.ID, &f.QID, &f.BankID, &f.Category, &f.Detail, &f.StemSnap,
			&f.OptionsSnap, &f.AnswerSnap, &f.Status, &f.ResolvedBy, &f.ResolvedNote,
			&f.CreatedAt, &f.UpdatedAt); err != nil {
			return nil, err
		}
		out.Items = append(out.Items, f)
	}
	return out, rows.Err()
}

// PatchFeedback resolves or reopens one report (#2). Only an owner may patch, and only within the
// inbox they can see: a reader cannot resolve someone else's report by guessing its id.
//
// PatchFeedback 解决或重新打开一条反馈（#2）。只有站主可以修改，且只能修改他们能看到的收件箱：读者无法靠猜
// id 去解决别人的反馈。
func (s *QuizV2Service) PatchFeedback(ctx context.Context, profileID string, id int64,
	req dto.QuizFeedbackPatchReq) (*dto.QuizFeedbackDTO, error) {

	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	if id <= 0 {
		return nil, errors.New("quiz v2: feedback id required")
	}
	status := strings.ToLower(strings.TrimSpace(req.Status))
	switch status {
	case "open", "resolved", "dismissed":
	case "":
		status = "resolved"
	default:
		return nil, fmt.Errorf("quiz v2: unknown feedback status %q", req.Status)
	}
	db, err := s.writeDB()
	if err != nil {
		return nil, err
	}
	owner := s.IsOwnerProfile(profileID)
	query := `UPDATE quiz_feedback SET status = ?, resolved_by = ?, resolved_note = ?, updated_at = ?`
	args := []any{status, profileID, strings.TrimSpace(req.ResolvedNote), time.Now().Unix()}
	if owner {
		query += ` WHERE id = ?`
		args = append(args, id)
	} else {
		query += ` WHERE id = ? AND profile_id = ?`
		args = append(args, id, profileID)
	}
	res, err := db.ExecContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, fmt.Errorf("quiz v2: feedback %d not found", id)
	}
	var f dto.QuizFeedbackDTO
	if err := db.QueryRowContext(ctx,
		`SELECT id, qid, bank_id, category, detail, stem_snap, options_snap, answer_snap,
		        status, resolved_by, resolved_note, created_at, updated_at
		   FROM quiz_feedback WHERE id = ?`, id).
		Scan(&f.ID, &f.QID, &f.BankID, &f.Category, &f.Detail, &f.StemSnap, &f.OptionsSnap,
			&f.AnswerSnap, &f.Status, &f.ResolvedBy, &f.ResolvedNote, &f.CreatedAt, &f.UpdatedAt); err != nil {
		return nil, err
	}
	return &f, nil
}

// ── Draw modes (#10) ─────────────────────────────────────────────────────────────────────

// qv2ScopeSubjectTotals counts a FILTERED scope's questions per (bank, subject). The system-bank
// half is cached by bank generation with singleflight merging.
//
// qv2ScopeSubjectTotals 统计一个过滤后范围按 (bank, subject) 的题数。系统题库部分按题库世代缓存并合并并发请求。
func (s *QuizV2Service) qv2ScopeSubjectTotals(ctx context.Context, banks *qv2Banks, scope *qv2PlanScope) (map[qv2SubjectKey]int, error) {
	out := make(map[qv2SubjectKey]int, 16)
	collect := func(db *sql.DB, q string, args []any) (map[qv2SubjectKey]int, error) {
		if db == nil {
			return nil, nil
		}
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		res := make(map[qv2SubjectKey]int, 16)
		for rows.Next() {
			var bank, subject string
			var n int
			if err := rows.Scan(&bank, &subject, &n); err != nil {
				return nil, err
			}
			res[qv2SubjectKey{Bank: bank, Subject: subject}] += n
		}
		return res, rows.Err()
	}
	if banks.sys != nil {
		gen := banks.bankGen
		if gen == 0 {
			gen = s.currentBankGen()
		}
		key := fmt.Sprintf("subj|%d|%s|%v", gen, scope.where.clause(), scope.where.args)
		val, err := s.sysAggGetOrLoad(ctx, key, gen, qv2SysAggCacheTTL, func(loadCtx context.Context) (any, error) {
			rows, err := banks.sys.QueryContext(loadCtx,
				`SELECT COALESCE(bank_key, ''), COALESCE(subject_id, ''), COUNT(*)
				   FROM quiz_questions`+scope.where.clause()+` GROUP BY 1, 2`,
				scope.where.args...)
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			res := make(map[qv2SubjectKey]int, 16)
			for rows.Next() {
				var bank, subject string
				var n int
				if err := rows.Scan(&bank, &subject, &n); err != nil {
					return nil, err
				}
				res[qv2SubjectKey{Bank: bank, Subject: subject}] += n
			}
			return res, rows.Err()
		})
		if err != nil {
			return nil, err
		}
		if sysMap, ok := val.(map[qv2SubjectKey]int); ok {
			for k, v := range sysMap {
				out[k] += v
			}
		}
	}
	if banks.hasCustom && banks.user != nil {
		cond, args := qv2CustomClause(scope.where, banks.profileID)
		customMap, err := collect(banks.user,
			`SELECT COALESCE(bank_key, ''), COALESCE(subject_id, ''), COUNT(*)
			   FROM quiz_custom_questions`+cond+` GROUP BY 1, 2`, args)
		if err != nil {
			return nil, err
		}
		for k, v := range customMap {
			out[k] += v
		}
	}
	return out, nil
}

// qv2DrawCursor is one place in a draw-mode stream. Unlike qv2ReadingCursor it carries both the
// reading position and the shuffle key, so the same keyset step serves an ordered draw and a
// per-chapter random one.
//
// qv2DrawCursor 是抽题模式流中的一个位置。与 qv2ReadingCursor 不同，它同时带着阅读位置与洗牌键，使同一个
// keyset 步骤既能服务顺序抽取，也能服务按章随机抽取。
type qv2DrawCursor struct {
	Bank      string
	Subject   string
	Chapter   string
	SortOrder int64
	RandKey   int64
	QID       string
	Custom    bool
	Done      bool
	// WrapBefore bounds a wrap-around cursor to the questions strictly before the original start
	// point, so the deferred earlier segment does not spill back into the tail the first cursor
	// already covered.
	//
	// WrapBefore 把回卷游标限制在原始起始点之前的题目上，使被顺延的前置段不会又溢回第一个游标已经
	// 走过的尾段。
	WrapBefore *qv2DrawCursor
}

// qv2DrawKeyExpr is the shuffle key expression of one table. The system bank is read-only and has no
// rand_key column, so its key is a deterministic hash of the reading position; the reader's own
// imports use the indexed rand_key column, which is what lets a large custom bank be shuffled without
// sorting the whole table or hitting the old 300k candidate cap.
//
// qv2DrawKeyExpr 是一张表的洗牌键表达式。系统题库是只读的、没有 rand_key 列，因此它的键是阅读位置的确定
// 哈希；读者自己的导入使用带索引的 rand_key 列，这正是让一个很大的自定义题库无需全表排序、也不会撞上旧
// 300k 候选上限的原因。
func qv2DrawKeyExpr(custom bool) string {
	if custom {
		return "COALESCE(rand_key, 0)"
	}
	return "((COALESCE(sort_order, 0) * 2654435761) & 2147483647)"
}

// qv2DrawKeyOf returns the exact shuffle key the database holds for one row, so a start-point cursor
// compares against the same value the query orders by.
//
// The custom key is read back rather than recomputed: an import writes rand_key from the question's
// group (or its qid), but a hand-edited or migrated row must still yield the value the index sorts
// on. The system key is the same integer arithmetic as qv2DrawKeyExpr, which is exact because
// sort_order is a small non-negative integer.
//
// qv2DrawKeyOf 返回数据库为一行实际持有的洗牌键，使起始点游标与查询排序所用的值完全一致。
//
// 自定义键是读回来的而不是重算的：导入时 rand_key 由题组（或 qid）写出，但手工改过或迁移过的行仍然
// 必须得到索引真正排序所用的那个值。系统键与 qv2DrawKeyExpr 是同一套整数运算，因为 sort_order 是小的
// 非负整数，所以是精确的。
func (s *QuizV2Service) qv2DrawKeyOf(ctx context.Context, banks *qv2Banks, row *qv2QuestionRow) int64 {
	if row == nil {
		return 0
	}
	if !qv2IsCustomBankKey(row.BankKey) {
		return (int64(row.SortOrder) * 2654435761) & 2147483647
	}
	if banks != nil && banks.user != nil {
		var key int64
		if err := banks.user.QueryRowContext(ctx,
			`SELECT COALESCE(rand_key, 0) FROM quiz_custom_questions
			  WHERE profile_id = ? AND qid = ?`, banks.profileID, row.QID).Scan(&key); err == nil {
			return key
		}
	}
	// A row that vanished between the two reads still gets a deterministic key instead of a zero
	// that would restart the cursor from the top.
	//
	// 在两次读取之间消失的行仍然得到一个确定的键，而不是一个会把游标从顶端重启的零。
	return qv2ShuffleKey(qv2FirstNonEmpty(row.GroupKey, row.QID))
}

// qv2DrawOrderClause is the ORDER BY of a draw mode plus the tuple column its keyset comparison
// must use and the direction of that comparison.
//
// The tuple column is NOT always the shuffle key: order and reverse walk the reading order, which
// is ordered by sort_order, while the two per-chapter random modes are ordered by the shuffle key.
// Comparing a cursor against the wrong column would silently skip roughly half the questions of a
// chapter once a scan crosses more than one batch.
//
// qv2DrawOrderClause 是一个抽题模式的 ORDER BY，外加它的 keyset 比较必须使用的元组列与比较方向。
//
// 元组列不总是洗牌键：order 与 reverse 走阅读顺序，按 sort_order 排序；两种按章随机模式才按洗牌键排序。
// 用错误的列比较游标，会让一次扫描跨过一批后静默丢掉一个章节里大约一半的题。
func qv2DrawOrderClause(mode string, custom bool) (order, tupleCol string, useSortOrder, desc bool) {
	key := qv2DrawKeyExpr(custom)
	switch qv2PlanDrawMode(mode) {
	case qv2DrawModeReverse:
		return `bank_key DESC, subject_id DESC, chapter_id DESC, COALESCE(sort_order, 0) DESC, qid DESC`,
			"COALESCE(sort_order, 0)", true, true
	case qv2DrawModeOrderChapRand:
		return `bank_key, subject_id, chapter_id, ` + key + `, qid`, key, false, false
	case qv2DrawModeReverseChapRand:
		return `bank_key DESC, subject_id DESC, chapter_id DESC, ` + key + ` DESC, qid DESC`, key, false, true
	}
	return `bank_key, subject_id, chapter_id, COALESCE(sort_order, 0), qid`,
		"COALESCE(sort_order, 0)", true, false
}

// qv2DrawTake reads the next fresh questions of one draw-mode cursor, skipping learned and already
// taken ones. It returns fewer than limit only when the stream is exhausted.
//
// qv2DrawTake 读取抽题模式游标接下来的新题，跳过已学与已发出的。只有当流已取尽时返回的数量才少于 limit。
func (s *QuizV2Service) qv2DrawTake(ctx context.Context, banks *qv2Banks, scope *qv2PlanScope,
	cursor *qv2DrawCursor, key *qv2SubjectKey, mode string, limit int, snap *qv2UserSnapshot,
	taken map[string]struct{}) (qv2CursorBatch, error) {
	return s.qv2DrawTakeWithDedup(ctx, banks, scope, cursor, key, mode, limit, snap, taken, nil)
}

// qv2DrawTakeWithDedup is qv2DrawTake with optional experimental similar-stem dedup.
//
// qv2DrawTakeWithDedup 是带可选实验性相似题干去重的 qv2DrawTake。
func (s *QuizV2Service) qv2DrawTakeWithDedup(ctx context.Context, banks *qv2Banks, scope *qv2PlanScope,
	cursor *qv2DrawCursor, key *qv2SubjectKey, mode string, limit int, snap *qv2UserSnapshot,
	taken map[string]struct{}, dedup *qv2SimDedupTracker) (qv2CursorBatch, error) {

	var out qv2CursorBatch
	if cursor == nil || cursor.Done || limit <= 0 {
		return out, nil
	}
	for {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		w := scope.where.clone()
		if key != nil {
			w.add("bank_key = ? AND subject_id = ?", key.Bank, key.Subject)
		}
		custom := cursor.Custom
		if key != nil && qv2IsCustomBankKey(key.Bank) {
			// A custom bank's rows only exist in the user table: never spend a system query on them,
			// and never let the system->custom crossing reset a start-point cursor.
			//
			// 自定义题库的行只存在于用户表里：绝不为它花一次系统查询，也绝不让「系统→自定义」的跨越
			// 重置一个带起始点的游标。
			custom = true
			cursor.Custom = true
		}
		order, tupleCol, useSortOrder, desc := qv2DrawOrderClause(mode, custom)
		keyExpr := qv2DrawKeyExpr(custom)
		if cursor.QID != "" {
			cmp := ">"
			if desc {
				cmp = "<"
			}
			var keyVal any = cursor.RandKey
			if useSortOrder {
				keyVal = cursor.SortOrder
			}
			w.add("(bank_key, subject_id, chapter_id, "+tupleCol+", qid) "+cmp+" (?, ?, ?, ?, ?)",
				cursor.Bank, cursor.Subject, cursor.Chapter, keyVal, cursor.QID)
		}
		if cursor.WrapBefore != nil && cursor.WrapBefore.QID != "" && qv2DrawUsesStartPoint(mode) {
			// The wrap cursor starts from the top of the subject and must stop before the original
			// start point instead of re-scanning the tail segment.
			//
			// 回卷游标从学科顶端出发，必须在原始起始点之前停下，而不是再扫一遍尾段。
			if desc {
				w.add("(chapter_id, COALESCE(sort_order, 0), qid) > (?, ?, ?)",
					cursor.WrapBefore.Chapter, cursor.WrapBefore.SortOrder, cursor.WrapBefore.QID)
			} else {
				w.add("(chapter_id, COALESCE(sort_order, 0), qid) < (?, ?, ?)",
					cursor.WrapBefore.Chapter, cursor.WrapBefore.SortOrder, cursor.WrapBefore.QID)
			}
		}
		cols := `qid, bank_key, subject_id, chapter_id, COALESCE(sort_order, 0), COALESCE(group_key, ''), ` + keyExpr + `, COALESCE(stem, '')`
		table := qv2CursorTable(&qv2ReadingCursor{Custom: custom})
		q := `SELECT ` + cols + ` FROM ` + table + w.clause() + ` ORDER BY ` + order + ` LIMIT ?`
		args := append(append([]any{}, w.args...), qv2FreshScanBatch)
		db := banks.sys
		if custom {
			db = banks.user
			cond, cargs := qv2CustomClause(w, banks.profileID)
			q = `SELECT ` + cols + ` FROM quiz_custom_questions` + cond + ` ORDER BY ` + order + ` LIMIT ?`
			args = append(cargs, qv2FreshScanBatch)
		}
		if db == nil {
			if !custom && banks.hasCustom && banks.user != nil {
				cursor.Custom = true
				cursor.Bank, cursor.Subject, cursor.Chapter, cursor.SortOrder, cursor.RandKey, cursor.QID = "", "", "", 0, 0, ""
				continue
			}
			cursor.Done = true
			return out, nil
		}
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return out, err
		}
		scanned := 0
		for rows.Next() {
			if err := ctx.Err(); err != nil {
				rows.Close()
				return out, err
			}
			var qid, bank, subject, chapter, group, stem string
			var sortOrder, randKey int64
			if err := rows.Scan(&qid, &bank, &subject, &chapter, &sortOrder, &group, &randKey, &stem); err != nil {
				rows.Close()
				return out, err
			}
			scanned++
			cursor.Bank, cursor.Subject, cursor.Chapter = bank, subject, chapter
			cursor.SortOrder, cursor.RandKey, cursor.QID = sortOrder, randKey, qid
			if _, isDup := snap.dups[qid]; isDup {
				continue
			}
			if _, ok := snap.cards[qid]; ok {
				continue
			}
			if _, ok := taken[qid]; ok {
				continue
			}
			if dedup != nil && dedup.enabled && dedup.scanned < dedup.maxScan {
				dedup.scanned++
				if dupOf, score, hit := dedup.check(qid, bank, chapter, group, stem); hit {
					dedup.recordSkip(qid, dupOf, score, stem)
					continue
				}
			}
			taken[qid] = struct{}{}
			out.QIDs = append(out.QIDs, qid)
			out.Group = group
			if dedup != nil && dedup.enabled {
				dedup.addRef(qid, bank, chapter, group, stem, true)
			}
			if len(out.QIDs) >= limit {
				break
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return out, err
		}
		rows.Close()
		// A full scan batch with room left in the batch means there may be more rows in the same
		// source: keep walking the same cursor instead of telling the caller the subject is exhausted.
		//
		// 一次满扫描批且批内仍有空位，说明同一来源里可能还有行：继续沿同一个游标走下去，而不是告诉
		// 调用方这个学科已经取尽。
		if len(out.QIDs) >= limit {
			return out, nil
		}
		if scanned >= qv2FreshScanBatch {
			continue
		}
		if cursor.Custom || !banks.hasCustom {
			cursor.Done = true
			return out, nil
		}
		cursor.Custom = true
		cursor.Bank, cursor.Subject, cursor.Chapter, cursor.SortOrder, cursor.RandKey, cursor.QID = "", "", "", 0, 0, ""
	}
}

// qv2ScheduleFreshDraw builds today's new-question pile for one of the five non-legacy draw modes.
//
// order and reverse honour a per-subject start point with a wrap-around: the point and everything
// after it come first, and the earlier part is handed out only after the rest of the round runs out
// — which is what "defer the earlier ones to the end" means. Every block still completes its
// shared-stem group, so a deferred case cluster is handed out whole.
//
// qv2ScheduleFreshDraw 为五种非 legacy 抽题模式之一构造今日新题堆。
//
// order 与 reverse 通过回卷采纳按学科的起始点：起始点及其之后的部分先出，前置部分只在整轮其余部分耗尽后
// 才发出——这正是「把前置题顺延到末尾」的含义。每个块仍然收齐它的共用题干题组，因此被顺延的病例串也是整组发出。
func (s *QuizV2Service) qv2ScheduleFreshDraw(ctx context.Context, banks *qv2Banks, scope *qv2PlanScope,
	plan dto.QuizPlanDTO, snap *qv2UserSnapshot, usage *qv2ScopeUsage, order []qv2SubjectKey,
	want int, mode string) (qv2FreshPlan, error) {
	return s.qv2ScheduleFreshDrawWithDedup(ctx, banks, scope, plan, snap, usage, order, want, mode, nil, nil)
}

// qv2ScheduleFreshDrawWithDedup is qv2ScheduleFreshDraw with exclude and optional sim-dedup.
//
// qv2ScheduleFreshDrawWithDedup 是带 exclude 与可选相似去重的 qv2ScheduleFreshDraw。
func (s *QuizV2Service) qv2ScheduleFreshDrawWithDedup(ctx context.Context, banks *qv2Banks, scope *qv2PlanScope,
	plan dto.QuizPlanDTO, snap *qv2UserSnapshot, usage *qv2ScopeUsage, order []qv2SubjectKey,
	want int, mode string, exclude []string, dedup *qv2SimDedupTracker) (qv2FreshPlan, error) {

	var out qv2FreshPlan
	batch := qv2PlanBatchSize(plan.BatchSize)
	taken := make(map[string]struct{}, want+batch+len(exclude))
	for _, qid := range exclude {
		if qid = strings.TrimSpace(qid); qid != "" {
			taken[qid] = struct{}{}
		}
	}
	take := func(cursor *qv2DrawCursor, key *qv2SubjectKey) (bool, error) {
		limit := min(batch, want-len(out.QIDs))
		got, err := s.qv2DrawTakeWithDedup(ctx, banks, scope, cursor, key, mode, limit, snap, taken, dedup)
		if err != nil {
			return false, err
		}
		if len(got.QIDs) == 0 {
			return false, nil
		}
		block, err := s.qv2CompleteGroupWithDedup(ctx, banks, scope, got.Group, snap, taken, got.QIDs, dedup)
		if err != nil {
			return false, err
		}
		out.add(block)
		if len(out.QIDs) > want {
			out.SoftOverflow = true
			out.OverflowGroupKey = got.Group
		}
		return true, nil
	}
	emitPoint := func(qid string) error {
		if qid == "" || len(out.QIDs) >= want {
			return nil
		}
		if _, isDup := snap.dups[qid]; isDup {
			return nil
		}
		if _, learned := snap.cards[qid]; learned {
			return nil
		}
		if _, dup := taken[qid]; dup {
			return nil
		}
		row, err := banks.question(ctx, qid)
		if err != nil || row == nil {
			return err
		}
		if scope != nil && scope.matcher != nil {
			facts, ferr := banks.scopeFacts(ctx, []string{qid})
			if ferr != nil {
				return ferr
			}
			if f, ok := facts[qid]; !ok || !scope.matcher.matches(f) {
				return nil
			}
		}
		if dedup != nil && dedup.enabled && dedup.scanned < dedup.maxScan {
			dedup.scanned++
			if dupOf, score, hit := dedup.check(qid, row.BankKey, row.ChapterID, row.GroupKey, row.Stem); hit {
				dedup.recordSkip(qid, dupOf, score, row.Stem)
				return nil
			}
		}
		taken[qid] = struct{}{}
		if dedup != nil && dedup.enabled {
			dedup.addRef(qid, row.BankKey, row.ChapterID, row.GroupKey, row.Stem, true)
		}
		block, err := s.qv2CompleteGroupWithDedup(ctx, banks, scope, row.GroupKey, snap, taken, []string{qid}, dedup)
		if err != nil {
			return err
		}
		out.add(block)
		if len(out.QIDs) > want {
			out.SoftOverflow = true
			out.OverflowGroupKey = row.GroupKey
		}
		return nil
	}

	if mode == qv2DrawModeSubjectRand {
		// A deterministic shuffle of the subject list: the same plan always draws the same subject
		// order, while two plans do not.
		//
		// 对学科列表做确定洗牌：同一个计划永远抽出同一个学科顺序，而两个不同计划不会。
		subjects := append([]qv2SubjectKey(nil), order...)
		sort.SliceStable(subjects, func(i, j int) bool {
			return qv2ShuffleKey(subjects[i].Bank+"|"+subjects[i].Subject) <
				qv2ShuffleKey(subjects[j].Bank+"|"+subjects[j].Subject)
		})
		for _, key := range subjects {
			cursor := &qv2DrawCursor{Custom: qv2IsCustomBankKey(key.Bank)}
			for len(out.QIDs) < want {
				if err := ctx.Err(); err != nil {
					return out, err
				}
				took, err := take(cursor, &key)
				if err != nil {
					return out, err
				}
				if !took {
					break
				}
			}
			if len(out.QIDs) >= want {
				break
			}
		}
		return out, nil
	}

	if qv2DrawUsesStartPoint(mode) && len(plan.StartPoints) > 0 {
		// A start point may be keyed by a bare subject value or by a tree node id, while the subject
		// list the scheduler iterates always carries the bare value: resolve both spellings here so a
		// point set through the tree editor is still honoured by the queue (#10).
		//
		// 起始点可能以裸学科值或目录节点 id 为键，而调度器遍历的学科列表总是带裸值：在这里把两种写法
		// 都解析出来，使通过目录编辑器设下的起始点仍然被队列采纳（#10）。
		startPoints := make(map[string]string, len(plan.StartPoints)*2)
		for rawKey, value := range plan.StartPoints {
			key := strings.TrimSpace(rawKey)
			if key == "" {
				continue
			}
			startPoints[key] = value
			if normalised := qv2ScopeID(key); normalised != "" {
				startPoints[normalised] = value
			}
		}
		for _, key := range order {
			startQID := strings.TrimSpace(startPoints[key.Subject])
			first := &qv2DrawCursor{Custom: qv2IsCustomBankKey(key.Bank)}
			startResolved := false
			if startQID != "" {
				if err := emitPoint(startQID); err != nil {
					return out, err
				}
				if row, err := banks.question(ctx, startQID); err == nil && row != nil {
					first = &qv2DrawCursor{
						Bank: row.BankKey, Subject: row.SubjectID, Chapter: row.ChapterID,
						SortOrder: int64(row.SortOrder),
						RandKey:   s.qv2DrawKeyOf(ctx, banks, row),
						QID:       row.QID,
						Custom:    qv2IsCustomBankKey(row.BankKey),
					}
					startResolved = true
				}
			}
			startPos := *first
			for len(out.QIDs) < want {
				if err := ctx.Err(); err != nil {
					return out, err
				}
				took, err := take(first, &key)
				if err != nil {
					return out, err
				}
				if !took {
					break
				}
			}
			if len(out.QIDs) < want && startResolved {
				// The boundary is a copy of the start position taken before the first cursor walked
				// away from it: `first` itself now points at the last row it read.
				//
				// 边界是第一个游标走开之前拍下的起始位置副本：`first` 此刻已经指向它读到的最后一行。
				wrap := &qv2DrawCursor{
					Custom:     qv2IsCustomBankKey(key.Bank),
					WrapBefore: &startPos,
				}
				for len(out.QIDs) < want {
					if err := ctx.Err(); err != nil {
						return out, err
					}
					took, err := take(wrap, &key)
					if err != nil {
						return out, err
					}
					if !took {
						break
					}
				}
			}
			if len(out.QIDs) >= want {
				break
			}
		}
		return out, nil
	}

	cursor := &qv2DrawCursor{}
	for len(out.QIDs) < want {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		took, err := take(cursor, nil)
		if err != nil {
			return out, err
		}
		if !took {
			break
		}
	}
	return out, nil
}

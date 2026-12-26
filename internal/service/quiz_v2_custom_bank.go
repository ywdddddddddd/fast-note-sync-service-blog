package service

// Quiz v2 custom banks: the reader's own imported question banks.
//
// A custom bank lives in the *user* database, next to the reader's answers, because it belongs to
// one profile: two passphrases must never see each other's imports. Its three tables mirror the
// frozen system bank's shape column for column (quiz_banks / quiz_nodes / quiz_questions), which
// is what lets the whole engine read both with the same SQL predicate and the same row scanner.
//
// Two invariants make the two sources distinguishable without a join:
//
//	bank_key  of a custom bank always starts with "c_"
//	qid       of a custom question is always bank_key + ":" + raw_id, so it starts with "c_" too
//	node_id   is bank_key + ":s:" + subject_id or bank_key + ":c:" + chapter_id
//
// The user database is limited to a single connection (SetMaxOpenConns(1)), so nothing here may
// run a second query while an unclosed rows handle is still open: every read is scanned into a
// slice and closed before the next statement runs.
//
// 刷题 v2 自定义题库：读者自己导入的题库。
//
// 自定义题库存放在*用户库*里，与读者的作答记录放在一起，因为它属于单个档案：两个口令绝不能看到
// 对方导入的题库。它的三张表逐列镜像冻结的系统题库（quiz_banks / quiz_nodes / quiz_questions），
// 正是这一点让整个引擎能用同一份 SQL 谓词与同一个行扫描器读取两个来源。
//
// 两条不变量使两个来源无需 join 就能区分：
//
//	自定义题库的 bank_key 一定以 "c_" 开头
//	自定义题的 qid 一定是 bank_key + ":" + raw_id，因此同样以 "c_" 开头
//	node_id 是 bank_key + ":s:" + subject_id 或 bank_key + ":c:" + chapter_id
//
// 用户库限制为单连接（SetMaxOpenConns(1)），因此这里绝不能在 rows 尚未关闭时执行第二条查询：
// 每次读取都先完整 Scan 成切片并关闭，再执行下一条语句。

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/haierkeys/fast-note-sync-service/internal/dto"
)

const (
	// qv2CustomBankPrefix is the namespace every custom bank key and qid carries.
	//
	// qv2CustomBankPrefix 是每个自定义题库键与题目 id 都携带的命名空间前缀。
	qv2CustomBankPrefix = "c_"

	// qv2CustomPreviewTTL bounds how long a previewed import waits for its commit. Fifteen minutes
	// is one reader reading the preview panel; a token older than that is a forgotten tab.
	//
	// qv2CustomPreviewTTL 限制一次已预览导入等待提交的时间。十五分钟就是读者看一遍预览面板的时间；
	// 更旧的令牌属于被遗忘的标签页。
	qv2CustomPreviewTTL = 15 * time.Minute

	// qv2CustomPreviewMax caps the in-memory preview cache. Twenty-four entries is several readers
	// mid-import at once, and the oldest is dropped rather than growing without bound.
	//
	// qv2CustomPreviewMax 限制内存预览缓存。二十四条足以覆盖多位读者同时导入，超出的丢弃最旧的，
	// 而不是无限增长。
	qv2CustomPreviewMax = 24

	// qv2CustomPreviewMaxPerProfile caps one profile's previews so a single user cannot evict other
	// readers' previews by spamming preview requests.
	//
	// qv2CustomPreviewMaxPerProfile 限制单个档案的预览条数，防止一个用户通过刷预览挤掉其他读者的预览。
	qv2CustomPreviewMaxPerProfile = 4

	// qv2CustomPreviewMaxQuestions caps the total cached questions across all previews.
	//
	// qv2CustomPreviewMaxQuestions 限制所有预览缓存中的总题数。
	qv2CustomPreviewMaxQuestions = 200000

	// qv2CustomBankNameMaxRunes caps a renamed bank. Eighty characters is what fits the picker's
	// one-line row on a phone without ellipsis eating the distinguishing tail of the name.
	//
	// qv2CustomBankNameMaxRunes 限制改名后的题库名。八十个字是手机上选择器单行能放下的长度，
	// 再长省略号就会吃掉名字里用来区分的尾部。
	qv2CustomBankNameMaxRunes = 80

	// qv2CustomFallbackSubjectID/Name collect a source that carries no subject at all.
	//
	// qv2CustomFallbackSubjectID/Name 收纳完全不带学科的来源。
	qv2CustomFallbackSubjectID   = "default"
	qv2CustomFallbackSubjectName = "全部章节"

	// qv2CustomFallbackChapterID/Name collect a question that carries no chapter.
	//
	// qv2CustomFallbackChapterID/Name 收纳不带章节的题目。
	qv2CustomFallbackChapterID   = "default"
	qv2CustomFallbackChapterName = "全部章节"
)

// qv2CustomBankSchema is the custom-bank half of the user schema. It is appended to qv2UserSchema
// so an existing database gains the tables on the next open, without touching a single row.
//
// The indexes are the three reads that actually happen: a chapter page in reading order, an A3/B1
// group completion, and the directory tree of one bank.
//
// qv2CustomBankSchema 是用户库表结构的自定义题库那一半。它被追加到 qv2UserSchema，因此既有数据库
// 在下次打开时获得这些表，而不动任何一行数据。
//
// 三个索引对应真正发生的三次读取：按阅读顺序的章节分页、A3/B1 题组收齐、以及单个题库的目录树。
var qv2CustomBankSchema = []string{
	`CREATE TABLE IF NOT EXISTS quiz_custom_banks (
		profile_id     TEXT    NOT NULL,
		bank_key       TEXT    NOT NULL,
		name           TEXT    NOT NULL DEFAULT '',
		subject_label  TEXT    NOT NULL DEFAULT '',
		chapter_label  TEXT    NOT NULL DEFAULT '',
		source_type    TEXT    NOT NULL DEFAULT '',
		source_ref     TEXT    NOT NULL DEFAULT '',
		question_count INTEGER NOT NULL DEFAULT 0,
		sort_order     INTEGER NOT NULL DEFAULT 0,
		created_at     INTEGER NOT NULL DEFAULT 0,
		updated_at     INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (profile_id, bank_key)
	)`,
	`CREATE TABLE IF NOT EXISTS quiz_custom_nodes (
		profile_id     TEXT    NOT NULL,
		node_id        TEXT    NOT NULL,
		bank_key       TEXT    NOT NULL DEFAULT '',
		parent_id      TEXT    NOT NULL DEFAULT '',
		level          INTEGER NOT NULL DEFAULT 0,
		title          TEXT    NOT NULL DEFAULT '',
		sort_order     INTEGER NOT NULL DEFAULT 0,
		question_count INTEGER NOT NULL DEFAULT 0,
		identity_id    TEXT    NOT NULL DEFAULT '',
		PRIMARY KEY (profile_id, node_id)
	)`,
	`CREATE TABLE IF NOT EXISTS quiz_custom_questions (
		profile_id          TEXT    NOT NULL,
		qid                 TEXT    NOT NULL,
		raw_id              TEXT    NOT NULL DEFAULT '',
		bank_key            TEXT    NOT NULL DEFAULT '',
		subject_id          TEXT    NOT NULL DEFAULT '',
		subject_name        TEXT    NOT NULL DEFAULT '',
		chapter_id          TEXT    NOT NULL DEFAULT '',
		chapter_name        TEXT    NOT NULL DEFAULT '',
		type_str            TEXT    NOT NULL DEFAULT '',
		q_mode              INTEGER NOT NULL DEFAULT 0,
		stem                TEXT    NOT NULL DEFAULT '',
		options_json        TEXT    NOT NULL DEFAULT '[]',
		answer              TEXT    NOT NULL DEFAULT '',
		explanation         TEXT    NOT NULL DEFAULT '',
		restore_text        TEXT    NOT NULL DEFAULT '',
		outline_text        TEXT    NOT NULL DEFAULT '',
		difficulty          INTEGER NOT NULL DEFAULT 0,
		dup_school_count    INTEGER NOT NULL DEFAULT 0,
		dup_schools_json    TEXT    NOT NULL DEFAULT '[]',
		exam_year           TEXT    NOT NULL DEFAULT '',
		school_name         TEXT    NOT NULL DEFAULT '',
		group_key           TEXT    NOT NULL DEFAULT '',
		group_type          TEXT    NOT NULL DEFAULT '',
		group_seq           INTEGER NOT NULL DEFAULT 0,
		shared_stem         TEXT    NOT NULL DEFAULT '',
		shared_options_json TEXT    NOT NULL DEFAULT '[]',
		sort_order          INTEGER NOT NULL DEFAULT 0,
		-- rand_key is the shuffle key (#10). It is derived from the shared-stem group when the
		-- question has one and from the qid otherwise, so a group shares one key and every member
		-- stays adjacent, while the ordering itself is a plain integer index instead of a sort
		-- over the whole table (which the 300k candidate cap used to truncate).
		--
		-- rand_key 是洗牌键（#10）。有共用题干题组时由题组派生、否则由 qid 派生，因此同一题组共享一个键、
		-- 成员始终相邻，而排序本身是一个普通的整数索引，而不是对全表排序（旧的 30 万候选上限会截断它）。
		rand_key            INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (profile_id, qid)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_qcq_scope_order ON quiz_custom_questions (profile_id, bank_key, subject_id, chapter_id, sort_order, qid)`,
	`CREATE INDEX IF NOT EXISTS idx_qcq_group ON quiz_custom_questions (profile_id, group_key, group_seq, qid)`,
	// idx_qcq_rand is deliberately NOT here: an older database's quiz_custom_questions table has no
	// rand_key column until qv2EnsureCustomBankSchema adds it, so the index is created there after
	// the column exists (and after the backfill).
	//
	// idx_qcq_rand 刻意不在这里：既有库的 quiz_custom_questions 表在 qv2EnsureCustomBankSchema
	// 加列之前没有 rand_key 列，因此该索引在那里、在列存在之后（以及回填之后）创建。
	`CREATE INDEX IF NOT EXISTS idx_qcn_bank ON quiz_custom_nodes (profile_id, bank_key, level, sort_order, node_id)`,
}

// qv2CustomQuestionCols is the custom table's twin of qv2QuestionCols: the same twenty-four
// columns in the same order, so qv2ScanQuestion reads both. The custom table has no
// dup_fingerprint column (a duplicate-school fingerprint is a property of the shipped bank), so it
// is projected as an empty string instead of being added to the schema.
//
// qv2CustomQuestionCols 是 qv2QuestionCols 在自定义表上的孪生体：同样的二十四列、同样的顺序，
// 因此 qv2ScanQuestion 能读两者。自定义表没有 dup_fingerprint 列（重复院校指纹是发行题库的属性），
// 因此投影成空串，而不是往表结构里加一列。
const qv2CustomQuestionCols = `qid, COALESCE(raw_id, ''), COALESCE(bank_key, ''), COALESCE(subject_id, ''), ` +
	`COALESCE(subject_name, ''), COALESCE(chapter_id, ''), COALESCE(chapter_name, ''), ` +
	`COALESCE(type_str, ''), COALESCE(group_key, ''), COALESCE(stem, ''), COALESCE(options_json, ''), ` +
	`COALESCE(answer, ''), COALESCE(explanation, ''), COALESCE(restore_text, ''), COALESCE(outline_text, ''), ` +
	`COALESCE(exam_year, ''), COALESCE(school_name, ''), '', COALESCE(dup_schools_json, ''), ` +
	`COALESCE(sort_order, 0), COALESCE(q_mode, 0), COALESCE(group_seq, 0), COALESCE(difficulty, 0), ` +
	`COALESCE(dup_school_count, 0)`

// ── Namespace ───────────────────────────────────────────────────────────────────────────────

// qv2ShuffleKey derives the stable shuffle key of one question or one shared-stem group (#10).
//
// It is an FNV-1a hash of the group key (or the qid when the question has no group), mapped into
// the positive int64 range so the column can never read back as the "not yet backfilled" zero. A
// group therefore shares one key — every member stays adjacent in a random draw — while the draw
// itself orders by one indexed integer instead of sorting the whole table.
//
// qv2ShuffleKey 派生一道题或一个共用题干题组的稳定洗牌键（#10）。
//
// 它是对题组键（无题组时对 qid）的 FNV-1a 哈希，映射到正 int64 范围，使该列绝不会读回「尚未回填」的
// 零值。因此同一题组共用一个键——随机抽题时成员始终相邻——而抽取本身只需按一个带索引的整数排序，
// 而不是对全表排序。
func qv2ShuffleKey(key string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	return int64(h.Sum64()&0x7fffffffffffffff) + 1
}

// qv2EnsureCustomBankSchema brings the custom-question table of an existing database up to the
// current shape: the rand_key column plus its index, and a backfill of every row that predates it.
//
// A fresh database gets both from qv2CustomBankSchema; this function exists for the databases that
// already hold a reader's imports, where ADD COLUMN is the only lossless move. The backfill runs
// over rows whose rand_key is still 0 — i.e. only the first time — and derives the key from the
// group when there is one and from the qid otherwise, exactly matching what a new import writes.
//
// qv2EnsureCustomBankSchema 把既有数据库的自定义题目表升到当前形状：rand_key 列及其索引，并回填每一行。
//
// 新库从 qv2CustomBankSchema 得到两者；这个函数服务于已经装着读者导入内容的库，而在那里 ADD COLUMN
// 是唯一无损的动作。回填只跑在 rand_key 仍为 0 的行上——也就是只有第一次——并按「有题组用题组、否则用
// qid」派生键，与新导入写入的完全一致。
func qv2EnsureCustomBankSchema(ctx context.Context, db *sql.DB) error {
	if err := qv2EnsureColumn(ctx, db, "quiz_custom_questions", "rand_key",
		"INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS idx_qcq_rand
		   ON quiz_custom_questions (profile_id, bank_key, subject_id, rand_key, qid)`); err != nil {
		return err
	}
	type pending struct {
		profileID string
		qid       string
		key       string
	}
	rows, err := db.QueryContext(ctx,
		`SELECT profile_id, qid, CASE WHEN TRIM(COALESCE(group_key, '')) = ''
		                             THEN qid ELSE group_key END
		   FROM quiz_custom_questions WHERE rand_key = 0`)
	if err != nil {
		return err
	}
	var todo []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.profileID, &p.qid, &p.key); err != nil {
			rows.Close()
			return err
		}
		todo = append(todo, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, p := range todo {
		if _, err := db.ExecContext(ctx,
			`UPDATE quiz_custom_questions SET rand_key = ? WHERE profile_id = ? AND qid = ?`,
			qv2ShuffleKey(p.key), p.profileID, p.qid); err != nil {
			return err
		}
	}
	return nil
}

// qv2IsCustomBankKey reports whether a bank key names a reader's own import.
//
// qv2IsCustomBankKey 报告一个题库键是否指向读者自己的导入。
func qv2IsCustomBankKey(k string) bool {
	k = strings.TrimSpace(k)
	return len(k) > len(qv2CustomBankPrefix) && strings.HasPrefix(k, qv2CustomBankPrefix)
}

// qv2IsCustomQID reports whether a qid names a reader's own question. The bank key is the part
// before the first colon, so a bare bank key is not a question id.
//
// qv2IsCustomQID 报告一个 qid 是否指向读者自己的题目。题库键是第一个冒号之前的部分，因此裸的
// 题库键不是题目 id。
func qv2IsCustomQID(qid string) bool {
	qid = strings.TrimSpace(qid)
	if !strings.HasPrefix(qid, qv2CustomBankPrefix) {
		return false
	}
	i := strings.Index(qid, ":")
	return i > len(qv2CustomBankPrefix)
}

// qv2CustomBankKeyOfQID returns the bank key a qid belongs to.
//
// qv2CustomBankKeyOfQID 返回一个 qid 所属的题库键。
func qv2CustomBankKeyOfQID(qid string) string {
	qid = strings.TrimSpace(qid)
	if i := strings.Index(qid, ":"); i > 0 {
		return qid[:i]
	}
	return qid
}

// qv2NewCustomBankKey mints one bank key: "c_" plus ten hex characters. Ten is short enough to
// read in a URL and wide enough (2^40) that two imports of the same profile never collide.
//
// qv2NewCustomBankKey 生成一个题库键："c_" 加十位十六进制字符。十位短到能在 URL 里读，也宽到
// （2^40）同一档案的两次导入绝不会撞车。
func qv2NewCustomBankKey() (string, error) {
	var buf [5]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("quiz v2: mint custom bank key: %w", err)
	}
	return qv2CustomBankPrefix + hex.EncodeToString(buf[:]), nil
}

// ── Quota ───────────────────────────────────────────────────────────────────────────────────

// qv2CustomBankLimit resolves the per-profile question cap, defaulting to 50,000 when the config
// is absent (a unit test builds the service without one).
//
// qv2CustomBankLimit 解析单档案题目上限，配置缺失（单元测试不带配置）时默认 50000。
func (s *QuizV2Service) qv2CustomBankLimit() int {
	if s.cfg == nil {
		return 50000
	}
	return s.cfg.EffectiveQuizCustomBankLimit()
}

// CustomBankQuota reports how much of the profile's own import allowance is used. The sum is over
// the summary rows rather than the questions, so it is O(banks) and not O(questions).
//
// CustomBankQuota 报告本档案自定义题库配额的使用情况。求和走的是摘要行而不是题目表，因此是
// O(题库数) 而不是 O(题目数)。
func (s *QuizV2Service) CustomBankQuota(ctx context.Context, profileID string) (dto.QuizCustomBankQuotaDTO, error) {
	profileID = strings.TrimSpace(profileID)
	limit := s.qv2CustomBankLimit()
	out := dto.QuizCustomBankQuotaDTO{Limit: limit, Remaining: max(0, limit)}
	if profileID == "" {
		return out, nil
	}
	db, err := s.readDB()
	if err != nil {
		return out, err
	}
	var used int
	if err := db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(question_count), 0) FROM quiz_custom_banks WHERE profile_id = ?`,
		profileID).Scan(&used); err != nil {
		return out, err
	}
	out.Used = used
	out.Remaining = max(0, limit-used)
	return out, nil
}

// ── Preview cache ──────────────────────────────────────────────────────────────────────────

// qv2CustomPreviewEntry is one parsed import waiting for its commit. It is keyed by a random
// token and validated against the profile that created it, so a token cannot be replayed by
// another account.
//
// qv2CustomPreviewEntry 是一次等待提交的已解析导入。它按随机令牌索引，并校验创建它的档案，
// 因此令牌无法被另一个账号重放。
type qv2CustomPreviewEntry struct {
	profileID     string
	parsed        *qv2ParsedCustomBank
	questionCount int
	expires       time.Time
}

// qv2ImportParseSem bounds concurrent custom-bank parses so a burst of uploads cannot exhaust CPU
// or memory.
//
// qv2ImportParseSem 限制同时进行的自定义题库解析，避免突发上传打满 CPU 与内存。
var qv2ImportParseSem = make(chan struct{}, 4)

// qv2AcquireImportParse waits for a parse slot or returns a clear busy error when ctx is cancelled.
//
// qv2AcquireImportParse 等待一个解析槽位；ctx 取消时返回明确的繁忙错误。
func qv2AcquireImportParse(ctx context.Context) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case qv2ImportParseSem <- struct{}{}:
		return func() { <-qv2ImportParseSem }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("题库解析繁忙，请稍后重试：%w", ctx.Err())
	}
}

func qv2ParseCustomBankBounded(ctx context.Context, raw []byte, opts qv2ImportParseOpts) (*qv2ParsedCustomBank, error) {
	release, err := qv2AcquireImportParse(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	return qv2ParseCustomBank(raw, opts)
}

// qv2StoreCustomPreview keeps one parsed import for at most qv2CustomPreviewTTL, bounding the
// cache by entry count, per-profile entries and total cached questions.
//
// qv2StoreCustomPreview 最多保留一次已解析导入 qv2CustomPreviewTTL，并按总条数、单档案条数与总题数限制缓存。
func (s *QuizV2Service) qv2StoreCustomPreview(token string, entry *qv2CustomPreviewEntry) {
	if token == "" || entry == nil {
		return
	}
	if entry.questionCount < 0 {
		entry.questionCount = 0
	}
	if entry.questionCount > qv2CustomPreviewMaxQuestions {
		return
	}
	s.customMu.Lock()
	defer s.customMu.Unlock()
	if s.customPreviews == nil {
		s.customPreviews = make(map[string]*qv2CustomPreviewEntry, qv2CustomPreviewMax)
	}
	now := time.Now()
	for k, v := range s.customPreviews {
		if v == nil || v.expires.Before(now) {
			delete(s.customPreviews, k)
		}
	}
	for {
		profileCount := 0
		oldestKey, oldest := "", time.Time{}
		for k, v := range s.customPreviews {
			if v == nil || v.profileID != entry.profileID {
				continue
			}
			profileCount++
			if oldestKey == "" || v.expires.Before(oldest) {
				oldestKey, oldest = k, v.expires
			}
		}
		if profileCount < qv2CustomPreviewMaxPerProfile {
			break
		}
		delete(s.customPreviews, oldestKey)
	}
	for len(s.customPreviews) >= qv2CustomPreviewMax {
		oldestKey, oldest := "", time.Time{}
		for k, v := range s.customPreviews {
			if v != nil && (oldestKey == "" || v.expires.Before(oldest)) {
				oldestKey, oldest = k, v.expires
			}
		}
		if oldestKey == "" {
			break
		}
		delete(s.customPreviews, oldestKey)
	}
	totalQuestions := 0
	for _, v := range s.customPreviews {
		if v != nil {
			totalQuestions += v.questionCount
		}
	}
	for totalQuestions+entry.questionCount > qv2CustomPreviewMaxQuestions {
		oldestKey := ""
		oldest := time.Time{}
		oldestQuestions := 0
		for k, v := range s.customPreviews {
			if v == nil || v.profileID != entry.profileID {
				continue
			}
			if oldestKey == "" || v.expires.Before(oldest) {
				oldestKey, oldest, oldestQuestions = k, v.expires, v.questionCount
			}
		}
		if oldestKey == "" {
			for k, v := range s.customPreviews {
				if v != nil && (oldestKey == "" || v.expires.Before(oldest)) {
					oldestKey, oldest, oldestQuestions = k, v.expires, v.questionCount
				}
			}
		}
		if oldestKey == "" {
			break
		}
		delete(s.customPreviews, oldestKey)
		totalQuestions -= oldestQuestions
	}
	s.customPreviews[token] = entry
}

// qv2TakeCustomPreview consumes one preview token. A token that belongs to another profile is
// treated as missing rather than as an error: the caller's answer is the same either way.
//
// qv2TakeCustomPreview 消费一个预览令牌。属于其他档案的令牌按「不存在」处理而不是报错：两种情况下
// 调用方得到的答复相同。
func (s *QuizV2Service) qv2TakeCustomPreview(token, profileID string) *qv2ParsedCustomBank {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil
	}
	s.customMu.Lock()
	entry, ok := s.customPreviews[token]
	if ok {
		delete(s.customPreviews, token)
	}
	s.customMu.Unlock()
	if !ok || entry == nil || entry.parsed == nil {
		return nil
	}
	if entry.profileID != strings.TrimSpace(profileID) || entry.expires.Before(time.Now()) {
		return nil
	}
	return entry.parsed
}

// ── Preview ────────────────────────────────────────────────────────────────────────────────

// qv2CustomImportOpts derives the parser options of one preview request.
//
// qv2CustomImportOpts 从一次预览请求推导解析器选项。
func qv2CustomImportOpts(req dto.QuizCustomImportPreviewReq, sourceRef string) qv2ImportParseOpts {
	return qv2ImportParseOpts{
		SourceHint:      strings.TrimSpace(req.Source),
		Filename:        strings.TrimSpace(req.Filename),
		BankName:        strings.TrimSpace(req.Name),
		SourceRef:       strings.TrimSpace(sourceRef),
		ChunkSize:       req.ChunkSize,
		StripLeadNumber: req.StripLeadNumber == nil || *req.StripLeadNumber,
	}
}

// PreviewCustomBank parses one upload and reports what committing it would do, without writing
// anything. A 佛脚 code is downloaded here; a file or pasted text is parsed from memory.
//
// PreviewCustomBank 解析一次上传并报告提交它会做什么，而不写入任何东西。佛脚题库码在这里下载；
// 文件或粘贴的文本从内存解析。
func (s *QuizV2Service) PreviewCustomBank(ctx context.Context, profileID string,
	raw []byte, req dto.QuizCustomImportPreviewReq) (*dto.QuizCustomImportPreviewResp, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	body := raw
	sourceRef := strings.TrimSpace(req.Filename)
	if strings.EqualFold(strings.TrimSpace(req.Source), "fojiao") || strings.TrimSpace(req.FojiaoCode) != "" {
		code := strings.TrimSpace(req.FojiaoCode)
		if code == "" {
			code = sourceRef
		}
		downloaded, err := qv2FetchFojiaoCDN(ctx, code)
		if err != nil {
			return nil, err
		}
		body = downloaded
		sourceRef = strings.TrimSpace(code)
		req.Source = "fojiao"
	} else if len(body) == 0 {
		body = []byte(strings.TrimSpace(req.RawText))
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil, errors.New("题库内容为空：请选择文件、粘贴题库文本，或提供佛脚题库码")
	}

	opts := qv2CustomImportOpts(req, sourceRef)
	parsed, err := qv2ParseCustomBankBounded(ctx, body, opts)
	if err != nil {
		return nil, err
	}
	quota, err := s.CustomBankQuota(ctx, profileID)
	if err != nil {
		return nil, err
	}
	breakdown, samples := qv2BuildImportPreviewSamples(parsed.Questions, "")
	token, err := qv2NewCustomBankKey()
	if err != nil {
		return nil, err
	}
	s.qv2StoreCustomPreview(token, &qv2CustomPreviewEntry{
		profileID:     profileID,
		parsed:        parsed,
		questionCount: len(parsed.Questions),
		expires:       time.Now().Add(qv2CustomPreviewTTL),
	})
	return &dto.QuizCustomImportPreviewResp{
		PreviewToken:   token,
		DetectedFormat: parsed.DetectedFormat,
		SuggestedName:  parsed.SuggestedName,
		SourceType:     parsed.SourceType,
		SourceRef:      parsed.SourceRef,
		TotalParsed:    parsed.TotalParsed,
		ValidCount:     len(parsed.Questions),
		SkippedCount:   parsed.SkippedCount,
		Warnings:       parsed.Warnings,
		TypeBreakdown:  breakdown,
		Samples:        samples,
		Quota:          quota,
		WouldExceed:    quota.Remaining < len(parsed.Questions),
	}, nil
}

// ── Commit ─────────────────────────────────────────────────────────────────────────────────

// CommitCustomBankImport writes a previewed import. The token is consumed whether or not the write
// succeeds: a failed commit must be re-previewed, so a stale layout can never be committed twice.
//
// CommitCustomBankImport 写入一次已预览的导入。无论写入是否成功令牌都会被消费：失败的提交必须
// 重新预览，因此过期的排版绝不会被提交两次。
func (s *QuizV2Service) CommitCustomBankImport(ctx context.Context, profileID string,
	req dto.QuizCustomImportCommitReq) (*dto.QuizCustomImportCommitResp, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	parsed := s.qv2TakeCustomPreview(req.PreviewToken, profileID)
	if parsed == nil {
		return nil, errors.New("预览已过期，请重新选择题库文件并预览")
	}
	stripLead := req.StripLeadNumber == nil || *req.StripLeadNumber
	layout := qv2ApplyParsedBankLayout(parsed, req.Name, req.ChunkSize, stripLead)
	if len(layout.Questions) == 0 {
		return nil, errors.New("没有解析出任何有效题目")
	}
	return s.qv2CommitParsedBank(ctx, profileID, layout, false)
}

// ImportCustomBankBytes parses and commits one payload in a single call. It is the CLI's entry
// point: idempotentBySourceRef makes re-running the same file a no-op instead of a duplicate bank.
//
// ImportCustomBankBytes 用一次调用解析并提交一份载荷。它是 CLI 的入口：idempotentBySourceRef
// 使同一个文件重跑成为空操作，而不是复制出一个新题库。
func (s *QuizV2Service) ImportCustomBankBytes(ctx context.Context, profileID string, raw []byte,
	opts qv2ImportParseOpts, idempotentBySourceRef bool) (*dto.QuizCustomImportCommitResp, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	parsed, err := qv2ParseCustomBankBounded(ctx, raw, opts)
	if err != nil {
		return nil, err
	}
	return s.qv2CommitParsedBank(ctx, profileID, parsed, idempotentBySourceRef)
}

// qv2CommitParsedBank writes one parsed bank inside a single transaction: the quota is recomputed
// there so two concurrent imports cannot both pass the check, the directory nodes are built from
// the questions themselves, and every row is inserted before the bank row that advertises them.
//
// qv2CommitParsedBank 在单个事务里写入一个已解析的题库：配额在事务里重算，使两次并发导入无法
// 同时通过校验；目录节点由题目自身构建；每一行都在宣告它的题库行之前插入。
func (s *QuizV2Service) qv2CommitParsedBank(ctx context.Context, profileID string,
	parsed *qv2ParsedCustomBank, idempotentBySourceRef bool) (*dto.QuizCustomImportCommitResp, error) {
	if parsed == nil || len(parsed.Questions) == 0 {
		return nil, errors.New("没有解析出任何有效题目")
	}
	db, err := s.writeDB()
	if err != nil {
		return nil, err
	}
	limit := s.qv2CustomBankLimit()
	sourceRef := strings.TrimSpace(parsed.SourceRef)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if idempotentBySourceRef && sourceRef != "" {
		if existing, err := qv2ExistingCustomBank(ctx, tx, profileID, sourceRef); err != nil {
			return nil, err
		} else if existing != nil {
			var used int
			if err := tx.QueryRowContext(ctx,
				`SELECT COALESCE(SUM(question_count), 0) FROM quiz_custom_banks WHERE profile_id = ?`,
				profileID).Scan(&used); err != nil {
				return nil, err
			}
			quota := dto.QuizCustomBankQuotaDTO{
				Used:      used,
				Limit:     limit,
				Remaining: max(0, limit-used),
			}
			return &dto.QuizCustomImportCommitResp{
				Bank:          *existing,
				ImportedCount: existing.QuestionCount,
				Quota:         quota,
			}, nil
		}
	}

	var used int
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(question_count), 0) FROM quiz_custom_banks WHERE profile_id = ?`,
		profileID).Scan(&used); err != nil {
		return nil, err
	}
	if used+len(parsed.Questions) > limit {
		return nil, fmt.Errorf("自定义题库配额不足：单账号上限 %d 题，已用 %d 题，本次需导入 %d 题。"+
			"请先删除不再需要的自定义题库，或联系站长提升额度", limit, used, len(parsed.Questions))
	}

	bankKey, err := qv2NewCustomBankKey()
	if err != nil {
		return nil, err
	}
	layout := qv2LayoutCustomBank(bankKey, parsed)
	now := time.Now().Unix()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO quiz_custom_banks
		   (profile_id, bank_key, name, subject_label, chapter_label, source_type, source_ref,
		    question_count, sort_order, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
		profileID, bankKey, layout.Name, layout.SubjectLabel, layout.ChapterLabel,
		layout.SourceType, layout.SourceRef, len(layout.Questions), now, now); err != nil {
		return nil, err
	}
	for _, n := range layout.Nodes {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO quiz_custom_nodes
			   (profile_id, node_id, bank_key, parent_id, level, title, sort_order, question_count, identity_id)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			profileID, n.NodeID, n.BankKey, n.ParentID, n.Level, n.Title, n.SortOrder,
			n.QuestionCount, n.IdentityID); err != nil {
			return nil, err
		}
	}
	for _, q := range layout.Questions {
		options, _ := json.Marshal(qv2OptionsOrEmpty(q.Options))
		shared, _ := json.Marshal(qv2OptionsOrEmpty(q.SharedOpts))
		dups, _ := json.Marshal(qv2StringsOrEmpty(nil))
		randKey := qv2ShuffleKey(qv2FirstNonEmpty(q.GroupKey, q.QID))
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO quiz_custom_questions
			   (profile_id, qid, raw_id, bank_key, subject_id, subject_name, chapter_id, chapter_name,
			    type_str, q_mode, stem, options_json, answer, explanation, restore_text, outline_text,
			    difficulty, dup_school_count, dup_schools_json, exam_year, school_name, group_key,
			    group_type, group_seq, shared_stem, shared_options_json, sort_order, rand_key)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, '', '', ?, ?, ?, ?, ?, ?, ?)`,
			profileID, q.QID, q.RawID, bankKey, q.SubjectID, q.SubjectName, q.ChapterID,
			q.ChapterName, q.TypeStr, q.QMode, q.Stem, string(options), q.Answer, q.Explanation,
			q.RestoreText, q.OutlineText, q.Difficulty, string(dups), q.GroupKey, q.GroupType,
			q.GroupSeq, q.SharedStem, string(shared), q.SortOrder, randKey); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.invalidateCustomBankCache(profileID)
	s.bumpProfileVersion(profileID)

	quota, err := s.CustomBankQuota(ctx, profileID)
	if err != nil {
		return nil, err
	}
	return &dto.QuizCustomImportCommitResp{
		Bank: dto.QuizBankSummaryDTO{
			BankKey:       bankKey,
			Name:          layout.Name,
			SubjectLabel:  layout.SubjectLabel,
			ChapterLabel:  layout.ChapterLabel,
			QuestionCount: len(layout.Questions),
			IsCustom:      true,
			SourceType:    layout.SourceType,
			SourceRef:     layout.SourceRef,
		},
		ImportedCount: len(layout.Questions),
		Quota:         quota,
	}, nil
}

// qv2ExistingCustomBank looks one bank up by its idempotency key inside the open transaction.
//
// qv2ExistingCustomBank 在已打开的事务里按幂等键查找一个题库。
func qv2ExistingCustomBank(ctx context.Context, tx *sql.Tx, profileID, sourceRef string) (*dto.QuizBankSummaryDTO, error) {
	var out dto.QuizBankSummaryDTO
	err := tx.QueryRowContext(ctx,
		`SELECT bank_key, COALESCE(name, ''), COALESCE(subject_label, ''), COALESCE(chapter_label, ''),
		        COALESCE(question_count, 0), COALESCE(source_type, ''), COALESCE(source_ref, '')
		   FROM quiz_custom_banks WHERE profile_id = ? AND source_ref = ?
		  ORDER BY created_at LIMIT 1`, profileID, sourceRef).
		Scan(&out.BankKey, &out.Name, &out.SubjectLabel, &out.ChapterLabel, &out.QuestionCount,
			&out.SourceType, &out.SourceRef)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out.IsCustom = true
	return &out, nil
}

// qv2CustomLayout is one parsed bank rewritten into the rows a custom bank stores: the bank's own
// labels, its two-level directory and the questions with their final qids and group keys.
//
// qv2CustomLayout 是一个已解析题库被改写成自定义题库存储的那些行：题库自身的标签、两层目录，
// 以及带最终 qid 与题组键的题目。
type qv2CustomLayout struct {
	Name         string
	SubjectLabel string
	ChapterLabel string
	SourceType   string
	SourceRef    string
	Nodes        []dto.QuizNodeDTO
	Questions    []qv2CustomQuestionRow
	Subjects     int
	ChapterTotal int
}

// qv2CustomQuestionRow is one question with the qid the bank will address it by.
//
// qv2CustomQuestionRow 是一道题，附带题库将来寻址它的 qid。
type qv2CustomQuestionRow struct {
	QID         string
	RawID       string
	SubjectID   string
	SubjectName string
	ChapterID   string
	ChapterName string
	TypeStr     string
	QMode       int
	Stem        string
	Options     []dto.QuizOptionDTO
	Answer      string
	Explanation string
	RestoreText string
	OutlineText string
	Difficulty  int
	GroupKey    string
	GroupType   string
	GroupSeq    int
	SharedStem  string
	SharedOpts  []dto.QuizOptionDTO
	SortOrder   int
}

// qv2LayoutCustomBank assigns every question its final qid, chapter and group key, and derives the
// directory from the questions themselves. It is a pure function so the same rules are testable
// without a database.
//
// A chapter id that appears under two subjects is qualified with its subject, because the tree
// addresses a chapter as "bank_key:c:<chapter_id>" and that id has to be unique inside the bank.
//
// qv2LayoutCustomBank 给每道题分配最终 qid、章节与题组键，并从题目本身推导目录。它是纯函数，
// 因此同一套规则可以脱离数据库测试。
//
// 出现在两个学科下的同一 chapter_id 会用学科限定，因为目录按「bank_key:c:<chapter_id>」寻址章节，
// 而这个 id 必须在库内唯一。
func qv2LayoutCustomBank(bankKey string, parsed *qv2ParsedCustomBank) *qv2CustomLayout {
	out := &qv2CustomLayout{
		Name:         strings.TrimSpace(parsed.SuggestedName),
		SourceType:   strings.TrimSpace(parsed.SourceType),
		SourceRef:    strings.TrimSpace(parsed.SourceRef),
		Questions:    make([]qv2CustomQuestionRow, 0, len(parsed.Questions)),
		Nodes:        make([]dto.QuizNodeDTO, 0, 16),
		ChapterTotal: len(parsed.Questions),
	}
	if out.Name == "" {
		out.Name = "自定义题库"
	}
	usedRaw := make(map[string]int, len(parsed.Questions))
	chapterOwner := make(map[string]string, 16)
	subjectOrder := make([]string, 0, 8)
	subjectNames := make(map[string]string, 8)
	chapterOrder := make(map[string][]string, 8)
	chapterNames := make(map[string]string, 16)
	chapterCounts := make(map[string]int, 16)
	subjectCounts := make(map[string]int, 8)

	for i, q := range parsed.Questions {
		subjectID := strings.TrimSpace(q.SubjectID)
		subjectName := strings.TrimSpace(q.SubjectName)
		if subjectID == "" {
			subjectID = qv2CustomFallbackSubjectID
		}
		if subjectName == "" {
			subjectName = qv2FirstNonEmpty(strings.TrimSpace(q.SubjectName), qv2CustomFallbackSubjectName)
		}
		chapterID := strings.TrimSpace(q.ChapterID)
		chapterName := strings.TrimSpace(q.ChapterName)
		if chapterID == "" {
			chapterID = qv2CustomFallbackChapterID
		}
		if chapterName == "" {
			chapterName = qv2CustomFallbackChapterName
		}
		if owner, ok := chapterOwner[chapterID]; ok && owner != subjectID {
			chapterID = subjectID + "-" + chapterID
		}
		chapterOwner[chapterID] = subjectID

		if _, ok := subjectNames[subjectID]; !ok {
			subjectOrder = append(subjectOrder, subjectID)
			subjectNames[subjectID] = subjectName
			chapterOrder[subjectID] = []string{}
		}
		if _, ok := chapterNames[chapterID]; !ok {
			chapterOrder[subjectID] = append(chapterOrder[subjectID], chapterID)
			chapterNames[chapterID] = chapterName
		}

		rawID := strings.TrimSpace(q.RawID)
		if rawID == "" {
			rawID = fmt.Sprintf("%d", i+1)
		}
		usedRaw[rawID]++
		if n := usedRaw[rawID]; n > 1 {
			rawID = fmt.Sprintf("%s-%d", rawID, n)
		}

		groupKey := strings.TrimSpace(q.GroupKey)
		if groupKey != "" {
			groupKey = bankKey + ":" + groupKey
		}
		subjectCounts[subjectID]++
		chapterCounts[chapterID]++
		out.Questions = append(out.Questions, qv2CustomQuestionRow{
			QID:         bankKey + ":" + rawID,
			RawID:       rawID,
			SubjectID:   subjectID,
			SubjectName: subjectName,
			ChapterID:   chapterID,
			ChapterName: chapterName,
			TypeStr:     q.TypeStr,
			QMode:       q.QMode,
			Stem:        q.Stem,
			Options:     q.Options,
			Answer:      q.Answer,
			Explanation: q.Explanation,
			RestoreText: q.RestoreText,
			OutlineText: q.OutlineText,
			Difficulty:  q.Difficulty,
			GroupKey:    groupKey,
			GroupType:   q.GroupType,
			GroupSeq:    q.GroupSeq,
			SharedStem:  q.SharedStem,
			SharedOpts:  q.SharedOpts,
			SortOrder:   i,
		})
	}

	for si, subjectID := range subjectOrder {
		subjectNodeID := bankKey + ":s:" + subjectID
		out.Nodes = append(out.Nodes, dto.QuizNodeDTO{
			NodeID:        subjectNodeID,
			BankKey:       bankKey,
			Title:         subjectNames[subjectID],
			IdentityID:    subjectID,
			Level:         1,
			SortOrder:     si,
			QuestionCount: subjectCounts[subjectID],
		})
		for ci, chapterID := range chapterOrder[subjectID] {
			out.Nodes = append(out.Nodes, dto.QuizNodeDTO{
				NodeID:        bankKey + ":c:" + chapterID,
				BankKey:       bankKey,
				ParentID:      subjectNodeID,
				Title:         chapterNames[chapterID],
				IdentityID:    chapterID,
				Level:         2,
				SortOrder:     ci,
				QuestionCount: chapterCounts[chapterID],
			})
		}
	}
	out.Subjects = len(subjectOrder)
	out.SubjectLabel = fmt.Sprintf("%d 个学科", len(subjectOrder))
	out.ChapterLabel = fmt.Sprintf("%d 个章节", len(chapterNames))
	return out
}

// ── List and delete ────────────────────────────────────────────────────────────────────────

// ListCustomBanks returns the profile's own banks plus the quota they consume.
//
// ListCustomBanks 返回本档案自己的题库以及它们占用的配额。
func (s *QuizV2Service) ListCustomBanks(ctx context.Context, profileID string) (*dto.QuizCustomBankListResp, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	banks, err := s.qv2CustomBankRows(ctx, profileID)
	if err != nil {
		return nil, err
	}
	quota, err := s.CustomBankQuota(ctx, profileID)
	if err != nil {
		return nil, err
	}
	return &dto.QuizCustomBankListResp{Banks: banks, Quota: quota}, nil
}

// qv2CustomBankRows reads the profile's bank summaries without any progress counters.
//
// qv2CustomBankRows 读取本档案的题库摘要，不含进度计数。
func (s *QuizV2Service) qv2CustomBankRows(ctx context.Context, profileID string) ([]dto.QuizBankSummaryDTO, error) {
	db, err := s.readDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx,
		`SELECT bank_key, COALESCE(name, ''), COALESCE(subject_label, ''), COALESCE(chapter_label, ''),
		        COALESCE(question_count, 0), COALESCE(source_type, ''), COALESCE(source_ref, '')
		   FROM quiz_custom_banks WHERE profile_id = ?
		  ORDER BY COALESCE(sort_order, 0), created_at, bank_key`, profileID)
	if err != nil {
		return nil, err
	}
	out := make([]dto.QuizBankSummaryDTO, 0, 8)
	for rows.Next() {
		var d dto.QuizBankSummaryDTO
		if err := rows.Scan(&d.BankKey, &d.Name, &d.SubjectLabel, &d.ChapterLabel, &d.QuestionCount,
			&d.SourceType, &d.SourceRef); err != nil {
			rows.Close()
			return nil, err
		}
		d.IsCustom = true
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	return out, nil
}

// DeleteCustomBank removes one bank and everything that belongs to it, then frees its quota. The
// reader's own state rows and cards for those questions are deleted with it: a bank that is gone
// must not keep counting towards the wrong book or the review backlog.
//
// DeleteCustomBank 删除一个题库及属于它的一切，随后释放配额。那些题目的作答状态与记忆卡片一并
// 删除：已经不存在的题库不该继续计入错题本或复习积压。
func (s *QuizV2Service) DeleteCustomBank(ctx context.Context, profileID, bankKey string) (*dto.QuizCustomBankDeleteResp, error) {
	profileID = strings.TrimSpace(profileID)
	bankKey = strings.TrimSpace(bankKey)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	if !qv2IsCustomBankKey(bankKey) {
		return nil, errors.New("只能删除自己导入的自定义题库")
	}
	db, err := s.writeDB()
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var count int
	err = tx.QueryRowContext(ctx,
		`SELECT COALESCE(question_count, 0) FROM quiz_custom_banks WHERE profile_id = ? AND bank_key = ?`,
		profileID, bankKey).Scan(&count)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("题库不存在或不属于本账号")
	}
	if err != nil {
		return nil, err
	}
	like := bankKey + ":%"
	for _, stmt := range []string{
		`DELETE FROM quiz_custom_questions WHERE profile_id = ? AND bank_key = ?`,
		`DELETE FROM quiz_custom_nodes WHERE profile_id = ? AND bank_key = ?`,
		`DELETE FROM quiz_user_state WHERE profile_id = ? AND qid LIKE ?`,
		`DELETE FROM quiz_srs_cards WHERE profile_id = ? AND qid LIKE ?`,
		`DELETE FROM quiz_custom_banks WHERE profile_id = ? AND bank_key = ?`,
	} {
		args := []any{profileID, bankKey}
		if strings.Contains(stmt, "LIKE") {
			args = []any{profileID, like}
		}
		if _, err := tx.ExecContext(ctx, stmt, args...); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.invalidateCustomBankCache(profileID)
	s.bumpProfileVersion(profileID)
	quota, err := s.CustomBankQuota(ctx, profileID)
	if err != nil {
		return nil, err
	}
	return &dto.QuizCustomBankDeleteResp{
		DeletedBankKey: bankKey,
		FreedCount:     count,
		Quota:          quota,
	}, nil
}

// RenameCustomBank renames one bank the reader imported. The shipped banks are not renameable:
// their names come with the bank file, so there is no row to write and nothing to read back.
//
// The name is normalized rather than trusted: a newline or a tab would break the one-line layout
// the picker renders, and runs of spaces are what a paste out of a PDF leaves behind.
//
// RenameCustomBank 重命名读者自己导入的一个题库。随包发行的题库不可改名：它们的名字来自题库文件，
// 既没有可写的行，也没有可读回的东西。
//
// 名字是被规范化而不是被信任的：换行或制表符会破坏选择器渲染的单行排版，而连续空格是
// 从 PDF 粘贴留下的痕迹。
func (s *QuizV2Service) RenameCustomBank(ctx context.Context, profileID, bankKey, name string) (*dto.QuizCustomBankRenameResp, error) {
	profileID = strings.TrimSpace(profileID)
	bankKey = strings.TrimSpace(bankKey)
	name = qv2CleanBankName(name)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	if !qv2IsCustomBankKey(bankKey) {
		return nil, errors.New("只能重命名自己导入的自定义题库")
	}
	if name == "" {
		return nil, errors.New("题库名称不能为空")
	}
	if utf8.RuneCountInString(name) > qv2CustomBankNameMaxRunes {
		return nil, fmt.Errorf("题库名称最多 %d 个字", qv2CustomBankNameMaxRunes)
	}
	db, err := s.writeDB()
	if err != nil {
		return nil, err
	}
	res, err := db.ExecContext(ctx,
		`UPDATE quiz_custom_banks SET name = ?, updated_at = ? WHERE profile_id = ? AND bank_key = ?`,
		name, time.Now().Unix(), profileID, bankKey)
	if err != nil {
		return nil, err
	}
	// Zero affected rows is the only signal that separates "renamed" from "no such bank, or
	// somebody else's bank": the WHERE clause is the whole permission check.
	//
	// 影响 0 行是区分「已改名」与「没有这个题库，或这是别人的题库」的唯一信号：
	// WHERE 子句就是全部的权限检查。
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, errors.New("自定义题库不存在或无权限")
	}
	// The summary is read back instead of being assembled from the arguments: subject and chapter
	// labels, the question count and the source fields all live in the row, and the picker shows
	// them next to the new name.
	//
	// 摘要是读回来的，而不是用参数拼出来的：学科/章节标签、题目数与来源字段都在行里，
	// 而选择器会把它们连同新名字一起显示。
	var out dto.QuizBankSummaryDTO
	if err := db.QueryRowContext(ctx,
		`SELECT bank_key, COALESCE(name, ''), COALESCE(subject_label, ''), COALESCE(chapter_label, ''),
		        COALESCE(question_count, 0), COALESCE(source_type, ''), COALESCE(source_ref, '')
		   FROM quiz_custom_banks WHERE profile_id = ? AND bank_key = ?`,
		profileID, bankKey).Scan(&out.BankKey, &out.Name, &out.SubjectLabel, &out.ChapterLabel,
		&out.QuestionCount, &out.SourceType, &out.SourceRef); err != nil {
		return nil, err
	}
	out.IsCustom = true
	s.invalidateCustomBankCache(profileID)
	s.bumpProfileVersion(profileID)
	return &dto.QuizCustomBankRenameResp{Bank: out}, nil
}

// qv2CleanBankName collapses a reader-supplied bank name onto one line: every run of whitespace
// (including the tabs and newlines a paste brings along) becomes a single space, and the ends are
// trimmed.
//
// qv2CleanBankName 把读者提供的题库名压成一行：每一段空白（包括粘贴带进来的制表符与换行）
// 变成一个空格，首尾去掉。
func qv2CleanBankName(name string) string {
	return strings.Join(strings.Fields(name), " ")
}

// ── Directory tree ────────────────────────────────────────────────────────────────────────

// qv2LoadCustomNodeIndex builds the directory index of one profile's custom banks. It reuses the
// system bank's index builder, so both trees are read by exactly the same code.
//
// qv2LoadCustomNodeIndex 构建单个档案自定义题库的目录索引。它复用系统题库的索引构建器，因此两棵树
// 由完全相同的代码读取。
func qv2LoadCustomNodeIndex(ctx context.Context, db *sql.DB, profileID string) *qv2NodeIndex {
	profileID = strings.TrimSpace(profileID)
	if db == nil || profileID == "" {
		return &qv2NodeIndex{nodes: map[string]*qv2NodeInfo{}, byIdent: map[string][]string{},
			chapters: map[qv2ChapterKey]qv2ChapterRow{}}
	}
	return qv2BuildNodeIndexQuery(ctx, db,
		`SELECT node_id, COALESCE(bank_key, ''), COALESCE(parent_id, ''), COALESCE(level, 0),
		        COALESCE(identity_id, ''), COALESCE(question_count, 0)
		   FROM quiz_custom_nodes WHERE profile_id = ?`, []any{profileID})
}

// qv2MergeNodeIndexes unions the system tree with one profile's custom trees. Node ids are
// namespaced by bank key, so the union is a plain map merge; the per-node chapter sets were
// already computed inside each index and stay valid.
//
// qv2MergeNodeIndexes 把系统树与单个档案的自定义树合并。节点 id 由题库键命名空间化，因此合并就是
// 一次映射合并；每个节点的章节集已在各自索引内算好，保持有效。
func qv2MergeNodeIndexes(sysIdx, customIdx *qv2NodeIndex) *qv2NodeIndex {
	sysEmpty := sysIdx == nil || len(sysIdx.nodes) == 0
	customEmpty := customIdx == nil || len(customIdx.nodes) == 0
	switch {
	case customEmpty:
		return sysIdx
	case sysEmpty:
		return customIdx
	}
	out := &qv2NodeIndex{
		nodes:    make(map[string]*qv2NodeInfo, len(sysIdx.nodes)+len(customIdx.nodes)),
		byIdent:  make(map[string][]string, len(sysIdx.byIdent)+len(customIdx.byIdent)),
		chapters: make(map[qv2ChapterKey]qv2ChapterRow, len(sysIdx.chapters)+len(customIdx.chapters)),
	}
	for k, v := range sysIdx.nodes {
		out.nodes[k] = v
	}
	for k, v := range customIdx.nodes {
		out.nodes[k] = v
	}
	for k, v := range sysIdx.byIdent {
		out.byIdent[k] = append(out.byIdent[k], v...)
	}
	for k, v := range customIdx.byIdent {
		out.byIdent[k] = append(out.byIdent[k], v...)
	}
	for k, v := range sysIdx.chapters {
		out.chapters[k] = v
	}
	for k, v := range customIdx.chapters {
		out.chapters[k] = v
	}
	return out
}

// qv2ScopeTargetsCustom reports whether a filter can only match custom questions, so the system
// bank need not be queried at all. It is deliberately conservative: anything it cannot prove is
// custom keeps the system read.
//
// qv2ScopeTargetsCustom 报告一个筛选是否只可能命中自定义题，从而完全不必查系统题库。它刻意保守：
// 任何无法证明是自定义的都保留系统读取。
func qv2ScopeTargetsCustom(scope dto.QuizPlanScope, bank string, idx *qv2NodeIndex) bool {
	if b := strings.TrimSpace(bank); b != "" {
		return qv2IsCustomBankKey(b)
	}
	banks := qv2TrimList(scope.Banks)
	if len(banks) == 0 {
		return false
	}
	for _, b := range banks {
		if !qv2IsCustomBankKey(b) {
			return false
		}
	}
	for _, id := range append(append([]string{}, scope.Subjects...), scope.Chapters...) {
		if n := idx.node(strings.TrimSpace(id)); n != nil && !qv2IsCustomBankKey(n.BankKey) {
			return false
		}
	}
	return true
}

// qv2CustomBankSummaries folds this profile's own banks into the picker's list, with the same
// progress counters the system banks carry.
//
// qv2CustomBankSummaries 把本档案自己的题库折进选择器列表，并带上与系统题库相同的进度计数。
func (s *QuizV2Service) qv2CustomBankSummaries(ctx context.Context, profileID string,
	snap *qv2UserSnapshot) ([]dto.QuizBankSummaryDTO, error) {
	banks, err := s.qv2CustomBankRows(ctx, profileID)
	if err != nil || len(banks) == 0 {
		return banks, err
	}
	index := make(map[string]int, len(banks))
	for i, b := range banks {
		index[b.BankKey] = i
	}
	for qid, st := range snap.states {
		if !qv2IsCustomQID(qid) {
			continue
		}
		at, ok := index[qv2CustomBankKeyOfQID(qid)]
		if !ok {
			continue
		}
		if st.Attempts > 0 {
			banks[at].DoneCount++
		}
		if st.Status == QuizStatusMastered {
			banks[at].CorrectCount++
		}
		if st.IsWrong {
			banks[at].WrongCount++
		}
	}
	return banks, nil
}

// qv2CustomTree builds the chapter tree of one imported bank with this profile's progress folded
// into every node, exactly as GetTree does for a system bank.
//
// qv2CustomTree 构建一个已导入题库的章节目录树，并把本档案的进度折进每个节点，与 GetTree 对系统
// 题库所做的完全一致。
func (s *QuizV2Service) qv2CustomTree(ctx context.Context, profileID, bankKey string) (*dto.QuizTreeDTO, error) {
	db, err := s.readDB()
	if err != nil {
		return nil, err
	}
	var summary dto.QuizBankSummaryDTO
	err = db.QueryRowContext(ctx,
		`SELECT bank_key, COALESCE(name, ''), COALESCE(subject_label, ''), COALESCE(chapter_label, ''),
		        COALESCE(question_count, 0), COALESCE(source_type, ''), COALESCE(source_ref, '')
		   FROM quiz_custom_banks WHERE profile_id = ? AND bank_key = ? LIMIT 1`,
		profileID, bankKey).
		Scan(&summary.BankKey, &summary.Name, &summary.SubjectLabel, &summary.ChapterLabel,
			&summary.QuestionCount, &summary.SourceType, &summary.SourceRef)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("quiz v2: bank %q not found", bankKey)
	}
	if err != nil {
		return nil, err
	}
	summary.IsCustom = true

	nodes := make([]dto.QuizNodeDTO, 0, 16)
	rows, err := db.QueryContext(ctx,
		`SELECT node_id, COALESCE(bank_key, ''), COALESCE(parent_id, ''), COALESCE(level, 0),
		        COALESCE(title, ''), COALESCE(sort_order, 0), COALESCE(question_count, 0),
		        COALESCE(identity_id, '')
		   FROM quiz_custom_nodes WHERE profile_id = ? AND bank_key = ?
		  ORDER BY COALESCE(level, 0), COALESCE(sort_order, 0), node_id`, profileID, bankKey)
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
		if pid := nodes[i].ParentID; pid != "" {
			if pi, ok := index[pid]; ok {
				parentOf[i] = pi
				childOf[pi] = append(childOf[pi], i)
				continue
			}
		}
		roots = append(roots, i)
	}

	byIdentity := make(map[string][]int, len(nodes))
	for i, n := range nodes {
		if id := strings.TrimSpace(n.IdentityID); id != "" {
			byIdentity[id] = append(byIdentity[id], i)
		}
	}
	type typeKey struct {
		qMode   int
		typeStr string
	}
	counts := make([]map[typeKey]int, len(nodes))
	addChain := func(ni int, k typeKey, count int) {
		for cur, steps := ni, 0; cur >= 0 && steps <= len(nodes); cur, steps = parentOf[cur], steps+1 {
			if counts[cur] == nil {
				counts[cur] = make(map[typeKey]int, 4)
			}
			counts[cur][k] += count
		}
	}
	bdRows, err := db.QueryContext(ctx,
		`SELECT COALESCE(subject_id, ''), COALESCE(chapter_id, ''), COALESCE(q_mode, 0),
		        COALESCE(type_str, ''), COUNT(*)
		   FROM quiz_custom_questions
		  WHERE profile_id = ? AND bank_key = ?
		  GROUP BY 1, 2, 3, 4`, profileID, bankKey)
	if err != nil {
		return nil, err
	}
	for bdRows.Next() {
		var subjectID, chapterID, typeStr string
		var qMode, count int
		if err := bdRows.Scan(&subjectID, &chapterID, &qMode, &typeStr, &count); err != nil {
			bdRows.Close()
			return nil, err
		}
		k := typeKey{qMode: qMode, typeStr: typeStr}
		matched := false
		if chapterID != "" {
			if ni, ok := index[bankKey+":c:"+chapterID]; ok && nodes[ni].BankKey == bankKey {
				addChain(ni, k, count)
				matched = true
			} else {
				for _, ni := range byIdentity[chapterID] {
					if nodes[ni].BankKey == bankKey {
						addChain(ni, k, count)
						matched = true
						break
					}
				}
			}
		}
		if !matched && subjectID != "" {
			if ni, ok := index[bankKey+":s:"+subjectID]; ok && nodes[ni].BankKey == bankKey {
				addChain(ni, k, count)
			} else {
				for _, ni := range byIdentity[subjectID] {
					if nodes[ni].BankKey == bankKey {
						addChain(ni, k, count)
						break
					}
				}
			}
		}
	}
	if err := bdRows.Err(); err != nil {
		bdRows.Close()
		return nil, err
	}
	bdRows.Close()
	for i, m := range counts {
		if len(m) == 0 {
			continue
		}
		list := make([]dto.QuizTypeCountDTO, 0, len(m))
		for k, c := range m {
			list = append(list, dto.QuizTypeCountDTO{QMode: k.qMode, TypeStr: k.typeStr, Count: c})
		}
		qv2SortTypeBreakdown(list)
		nodes[i].TypeBreakdown = list
	}

	aggregateRows, err := db.QueryContext(ctx,
		`SELECT COALESCE(q.chapter_id, ''),
		        SUM(CASE WHEN s.attempt_count > 0 THEN 1 ELSE 0 END),
		        SUM(CASE WHEN s.status = ? THEN 1 ELSE 0 END),
		        SUM(CASE WHEN s.is_wrong_book != 0 THEN 1 ELSE 0 END)
		   FROM quiz_user_state s
		   JOIN quiz_custom_questions q
		     ON q.profile_id = s.profile_id AND q.qid = s.qid
		  WHERE s.profile_id = ? AND q.bank_key = ?
		    AND (s.attempt_count > 0 OR s.status = ? OR s.is_wrong_book != 0)
		  GROUP BY q.chapter_id`,
		QuizStatusMastered, profileID, bankKey, QuizStatusMastered)
	if err != nil {
		return nil, err
	}
	defer aggregateRows.Close()

	touched := make([]bool, len(nodes))
	touch := func(ni int) {
		for cur := ni; cur >= 0; cur = parentOf[cur] {
			if touched[cur] {
				break
			}
			touched[cur] = true
		}
	}
	for aggregateRows.Next() {
		var chapterID string
		var done, correct, wrong int
		if err := aggregateRows.Scan(&chapterID, &done, &correct, &wrong); err != nil {
			return nil, err
		}
		// 章节不在目录中的题仍计入题库汇总，只是不会落到任何节点。
		summary.DoneCount += done
		summary.CorrectCount += correct
		summary.WrongCount += wrong
		ni, ok := index[bankKey+":c:"+chapterID]
		if !ok {
			continue
		}
		for i := range touched {
			touched[i] = false
		}
		touch(ni)
		for i, hit := range touched {
			if !hit {
				continue
			}
			nodes[i].DoneCount += done
			nodes[i].CorrectCount += correct
			nodes[i].WrongCount += wrong
		}
	}
	if err := aggregateRows.Err(); err != nil {
		return nil, err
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

// ── Dual-source reads ───────────────────────────────────────────────────────────────────────

// qv2Banks is the pair of question sources one profile-aware read needs: the frozen system bank
// and this profile's own custom banks in the user database. Every helper below answers the same
// question as its single-source twin, over both.
//
// hasCustom is resolved once per read so an account that never imported anything pays a single
// small query and no custom work at all.
//
// qv2Banks 是一次按档案读取所需的两个题目来源：冻结的系统题库，以及用户库里本档案自己的自定义题库。
// 下面每个辅助函数都与它的单来源孪生体回答同一个问题，只是覆盖两者。
//
// hasCustom 每次读取只解析一次，因此从未导入过任何东西的账号只付一次小查询，完全没有自定义开销。
type qv2Banks struct {
	sys       *sql.DB
	user      *sql.DB
	profileID string
	hasCustom bool
	bankGen   uint64
}

// qv2BanksFor resolves both sources and the merged directory index for one read.
//
// qv2BanksFor 为一次读取解析两个来源与合并后的目录索引。
func (s *QuizV2Service) qv2BanksFor(ctx context.Context, profileID string) (*qv2Banks, *qv2NodeIndex, error) {
	bankDB, sysIdx, gen, err := s.bankAndIndexGen()
	if err != nil {
		return nil, nil, err
	}
	userDB, err := s.readDB()
	if err != nil {
		return nil, nil, err
	}
	profileID = strings.TrimSpace(profileID)
	customIdx, hasCustom := s.qv2CustomBankInfo(ctx, userDB, profileID)
	out := &qv2Banks{
		sys:       bankDB,
		user:      userDB,
		profileID: profileID,
		hasCustom: hasCustom,
		bankGen:   gen,
	}
	return out, qv2MergeNodeIndexes(sysIdx, customIdx), nil
}

func (s *QuizV2Service) invalidateCustomBankCache(profileID string) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return
	}
	s.customBankMu.Lock()
	delete(s.customBankCache, profileID)
	s.customBankMu.Unlock()
}

// qv2CustomBankInfo resolves and caches one profile's custom node index and hasCustom flag.
//
// qv2CustomBankInfo 解析并缓存单个档案的自定义节点索引与 hasCustom 标记。
func (s *QuizV2Service) qv2CustomBankInfo(ctx context.Context, userDB *sql.DB, profileID string) (*qv2NodeIndex, bool) {
	profileID = strings.TrimSpace(profileID)
	if profileID != "" {
		s.customBankMu.Lock()
		if entry, ok := s.customBankCache[profileID]; ok && time.Now().Before(entry.expiresAt) {
			idx, has := entry.customIdx, entry.hasCustom
			s.customBankMu.Unlock()
			return idx, has
		}
		s.customBankMu.Unlock()
	}
	customIdx := qv2LoadCustomNodeIndex(ctx, userDB, profileID)
	hasCustom := customIdx != nil && len(customIdx.nodes) > 0
	if !hasCustom && userDB != nil && profileID != "" {
		var n int
		if err := userDB.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM quiz_custom_banks WHERE profile_id = ?`,
			profileID).Scan(&n); err == nil && n > 0 {
			hasCustom = true
		}
	}
	if profileID != "" && userDB != nil {
		s.customBankMu.Lock()
		if s.customBankCache == nil {
			s.customBankCache = make(map[string]qv2CustomBankCacheEntry, 16)
		}
		if len(s.customBankCache) >= qv2CustomBankCacheMax {
			for k := range s.customBankCache {
				delete(s.customBankCache, k)
				break
			}
		}
		s.customBankCache[profileID] = qv2CustomBankCacheEntry{
			customIdx: customIdx,
			hasCustom: hasCustom,
			expiresAt: time.Now().Add(qv2CustomBankCacheTTL),
		}
		s.customBankMu.Unlock()
	}
	return customIdx, hasCustom
}

// qv2BanksForSources 由已加载的双库与目录索引构造来源集合，并判定是否存在自定义题库。
func qv2BanksForSources(ctx context.Context, bankDB, userDB *sql.DB, profileID string,
	sysIdx, customIdx *qv2NodeIndex) (*qv2Banks, *qv2NodeIndex) {
	profileID = strings.TrimSpace(profileID)
	// hasCustom is true when the profile has either a custom tree or at least one imported bank: a
	// flat import without a directory still has questions, and treating it as "no custom bank"
	// would make its questions invisible to every count and queue.
	//
	// hasCustom 在档案既有自定义目录、又至少导入过一个题库时为真：一次没有目录的扁平导入仍然有题，把它
	// 当成「没有自定义题库」会让它的题在每一次计数与队列里都看不见。
	hasCustom := customIdx != nil && len(customIdx.nodes) > 0
	if !hasCustom && userDB != nil {
		var n int
		if err := userDB.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM quiz_custom_banks WHERE profile_id = ?`,
			profileID).Scan(&n); err == nil && n > 0 {
			hasCustom = true
		}
	}
	out := &qv2Banks{
		sys:       bankDB,
		user:      userDB,
		profileID: profileID,
		hasCustom: hasCustom,
	}
	return out, qv2MergeNodeIndexes(sysIdx, customIdx)
}

// customOnly drops the system source, for a read that can only match custom questions.
//
// customOnly 丢弃系统来源，用于只可能命中自定义题的读取。
func (b *qv2Banks) customOnly() *qv2Banks {
	if b == nil {
		return nil
	}
	return &qv2Banks{user: b.user, profileID: b.profileID, hasCustom: b.hasCustom}
}

// qv2CustomClause renders a system-bank predicate against quiz_custom_questions. The profile is
// ANDed in front rather than appended, because every custom read must be scoped to its owner.
//
// qv2CustomClause 把系统题库的谓词渲染到 quiz_custom_questions 上。档案条件 AND 在最前面而不是
// 追加在后面，因为每次自定义读取都必须限定在它的主人之内。
func qv2CustomClause(w *qv2Where, profileID string) (string, []any) {
	args := make([]any, 0, len(w.args)+1)
	args = append(args, profileID)
	args = append(args, w.args...)
	if len(w.conds) == 0 {
		return " WHERE profile_id = ?", args
	}
	return " WHERE profile_id = ? AND (" + strings.Join(w.conds, " AND ") + ")", args
}

// candidateQIDs reads the ordered qid list of a filter from both sources. The system bank's order
// is preserved and the profile's own questions follow it: a mixed page is the frozen library first
// and the reader's own additions after it, which is also the order the picker lists them in.
//
// candidateQIDs 从两个来源读取筛选的有序 qid 列表。系统题库的顺序保留，本档案自己的题目接在后面：
// 混合页面就是先冻结题库、后读者自己的补充，也正是选择器列出它们的顺序。
func (b *qv2Banks) candidateQIDs(ctx context.Context, w *qv2Where, order string) ([]string, error) {
	if strings.TrimSpace(order) == "" {
		order = qv2DefaultOrder
	}
	out := make([]string, 0, 256)
	if b.sys != nil {
		sys, err := qv2CandidateQIDsOrdered(ctx, b.sys, w, order)
		if err != nil {
			return nil, err
		}
		out = append(out, sys...)
	}
	if b.hasCustom && b.user != nil {
		cond, args := qv2CustomClause(w, b.profileID)
		args = append(args, qv2CandidateLimit)
		rows, err := b.user.QueryContext(ctx,
			`SELECT qid FROM quiz_custom_questions`+cond+` ORDER BY `+order+` LIMIT ?`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var qid string
			if err := rows.Scan(&qid); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, qid)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	if len(out) > qv2CandidateLimit {
		out = out[:qv2CandidateLimit]
	}
	return out, nil
}

// count is the cardinality of a filter over both sources.
//
// count 是一个筛选在两个来源上的基数。
func (b *qv2Banks) count(ctx context.Context, w *qv2Where) (int, error) {
	total := 0
	if b.sys != nil {
		if err := b.sys.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM quiz_questions`+w.clause(), w.args...).Scan(&total); err != nil {
			return 0, err
		}
	}
	if b.hasCustom && b.user != nil {
		cond, args := qv2CustomClause(w, b.profileID)
		var n int
		if err := b.user.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM quiz_custom_questions`+cond, args...).Scan(&n); err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// loadByQIDs loads full rows for a qid list in that exact order, whichever source each qid lives
// in. The order matters: it is the interleaved queue the plan algorithm just built.
//
// loadByQIDs 为 qid 列表加载完整行并保持该顺序，无论每个 qid 属于哪个来源。顺序很重要：它正是
// 计划算法刚刚排好的穿插队列。
func (b *qv2Banks) loadByQIDs(ctx context.Context, qids []string) ([]qv2QuestionRow, error) {
	if len(qids) == 0 {
		return nil, nil
	}
	sysQIDs := make([]string, 0, len(qids))
	customQIDs := make([]string, 0, len(qids))
	for _, qid := range qids {
		if qv2IsCustomQID(qid) {
			customQIDs = append(customQIDs, qid)
		} else {
			sysQIDs = append(sysQIDs, qid)
		}
	}
	found := make(map[string]qv2QuestionRow, len(qids))
	if len(sysQIDs) > 0 && b.sys != nil {
		rows, err := qv2LoadQuestionsByQIDs(ctx, b.sys, sysQIDs)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			found[r.QID] = r
		}
	}
	if len(customQIDs) > 0 {
		rows, err := b.qv2LoadCustomQuestions(ctx, customQIDs)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			found[r.QID] = r
		}
	}
	out := make([]qv2QuestionRow, 0, len(qids))
	for _, qid := range qids {
		if r, ok := found[qid]; ok {
			out = append(out, r)
		}
	}
	return out, nil
}

// qv2LoadCustomQuestions reads full rows out of quiz_custom_questions for one profile.
//
// qv2LoadCustomQuestions 从 quiz_custom_questions 读取单个档案的完整题目行。
func (b *qv2Banks) qv2LoadCustomQuestions(ctx context.Context, qids []string) ([]qv2QuestionRow, error) {
	if b.user == nil || b.profileID == "" || len(qids) == 0 {
		return nil, nil
	}
	out := make([]qv2QuestionRow, 0, len(qids))
	for _, chunk := range qv2Chunks(qids, qv2ChunkSize) {
		args := append([]any{b.profileID}, qv2AnyStrings(chunk)...)
		rows, err := b.user.QueryContext(ctx,
			`SELECT `+qv2CustomQuestionCols+` FROM quiz_custom_questions
			  WHERE profile_id = ? AND qid IN `+qv2In(len(chunk)), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			r, err := qv2ScanQuestion(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

// scopeFacts reads the taxonomy of the given qids from whichever source holds them.
//
// scopeFacts 从持有这些 qid 的来源读取它们的分类信息。
func (b *qv2Banks) scopeFacts(ctx context.Context, qids []string) (map[string]qv2ScopeFacts, error) {
	out := make(map[string]qv2ScopeFacts, len(qids))
	if len(qids) == 0 {
		return out, nil
	}
	sysQIDs := make([]string, 0, len(qids))
	customQIDs := make([]string, 0, len(qids))
	for _, qid := range qids {
		if qv2IsCustomQID(qid) {
			customQIDs = append(customQIDs, qid)
		} else {
			sysQIDs = append(sysQIDs, qid)
		}
	}
	if len(sysQIDs) > 0 && b.sys != nil {
		facts, err := qv2LoadScopeFacts(ctx, b.sys, sysQIDs)
		if err != nil {
			return nil, err
		}
		for k, v := range facts {
			out[k] = v
		}
	}
	if len(customQIDs) > 0 && b.user != nil && b.profileID != "" {
		for _, chunk := range qv2Chunks(customQIDs, qv2ChunkSize) {
			args := append([]any{b.profileID}, qv2AnyStrings(chunk)...)
			rows, err := b.user.QueryContext(ctx,
				`SELECT qid, COALESCE(bank_key, ''), COALESCE(subject_id, ''),
				        COALESCE(subject_name, ''), COALESCE(chapter_id, ''),
				        COALESCE(chapter_name, ''), COALESCE(q_mode, 0), COALESCE(type_str, ''),
				        COALESCE(group_key, '')
				   FROM quiz_custom_questions
				  WHERE profile_id = ? AND qid IN `+qv2In(len(chunk)), args...)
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
	}
	return out, nil
}

// groups loads the shared-stem groups of a page from both sources. A custom question carries its
// group inline (the import wrote it there), so no second table is involved for those keys.
//
// groups 从两个来源加载一页题目的共用题干题组。自定义题把题组内联携带（导入时就写在那里），
// 因此这些键不涉及第二张表。
func (b *qv2Banks) groups(ctx context.Context, keys []string) (map[string]dto.QuizGroupDTO, error) {
	out := make(map[string]dto.QuizGroupDTO, len(keys))
	keys = qv2TrimList(keys)
	if len(keys) == 0 {
		return out, nil
	}
	sysKeys := make([]string, 0, len(keys))
	customKeys := make([]string, 0, len(keys))
	for _, k := range keys {
		if qv2IsCustomBankKey(qv2CustomBankKeyOfQID(k)) {
			customKeys = append(customKeys, k)
		} else {
			sysKeys = append(sysKeys, k)
		}
	}
	if len(sysKeys) > 0 && b.sys != nil {
		groups, err := qv2LoadGroups(ctx, b.sys, sysKeys)
		if err != nil {
			return nil, err
		}
		for k, v := range groups {
			out[k] = v
		}
	}
	if len(customKeys) > 0 && b.user != nil && b.profileID != "" {
		for _, chunk := range qv2Chunks(customKeys, qv2ChunkSize) {
			args := append([]any{b.profileID}, qv2AnyStrings(chunk)...)
			rows, err := b.user.QueryContext(ctx,
				`SELECT group_key, COALESCE(group_type, ''), COALESCE(shared_stem, ''),
				        COALESCE(shared_options_json, ''), COUNT(*)
				   FROM quiz_custom_questions
				  WHERE profile_id = ? AND group_key IN `+qv2In(len(chunk))+` GROUP BY group_key`, args...)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var key, groupType, stem, opts string
				var n int
				if err := rows.Scan(&key, &groupType, &stem, &opts, &n); err != nil {
					rows.Close()
					return nil, err
				}
				out[key] = dto.QuizGroupDTO{
					GroupKey:      key,
					GroupType:     groupType,
					SharedStem:    stem,
					SharedOptions: qv2OptionsOrEmpty(qv2ParseOptions(opts)),
					TotalInGroup:  n,
				}
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return nil, err
			}
			rows.Close()
		}
	}
	return out, nil
}

// question loads exactly one question from whichever source owns its qid.
//
// question 从拥有该 qid 的来源加载恰好一道题。
func (b *qv2Banks) question(ctx context.Context, qid string) (*qv2QuestionRow, error) {
	qid = strings.TrimSpace(qid)
	if qid == "" {
		return nil, fmt.Errorf("%w: %q", ErrQuizQuestionNotFound, qid)
	}
	if qv2IsCustomQID(qid) {
		if b.user == nil || b.profileID == "" {
			return nil, fmt.Errorf("%w: %q", ErrQuizQuestionNotFound, qid)
		}
		row := b.user.QueryRowContext(ctx,
			`SELECT `+qv2CustomQuestionCols+` FROM quiz_custom_questions
			  WHERE profile_id = ? AND qid = ?`, b.profileID, qid)
		r, err := qv2ScanQuestion(row)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("%w: %q", ErrQuizQuestionNotFound, qid)
			}
			return nil, err
		}
		return &r, nil
	}
	if b.sys == nil {
		return nil, fmt.Errorf("%w: %q", ErrQuizQuestionNotFound, qid)
	}
	row := b.sys.QueryRowContext(ctx,
		`SELECT `+qv2QuestionCols+` FROM quiz_questions WHERE qid = ?`, qid)
	r, err := qv2ScanQuestion(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: %q", ErrQuizQuestionNotFound, qid)
		}
		return nil, err
	}
	return &r, nil
}

// qv2QuestionForProfile loads one question row for a profile: an imported question is read from
// that profile's own tables, everything else from the frozen bank exactly as before.
//
// qv2QuestionForProfile 为单个档案加载一道题目行：已导入的题从该档案自己的表读取，其余仍按原样
// 从冻结题库读取。
func (s *QuizV2Service) qv2QuestionForProfile(ctx context.Context, profileID, qid string) (*qv2QuestionRow, error) {
	if !qv2IsCustomQID(qid) {
		return s.qv2BankQuestion(ctx, qid)
	}
	banks, _, err := s.qv2BanksFor(ctx, profileID)
	if err != nil {
		return nil, err
	}
	return banks.question(ctx, qid)
}

// QuizImportParseOpts builds the parser options an offline tool needs. The option struct itself
// stays unexported: the CLI can hold one, but the parser's contract is only reachable through this
// single door, so a second caller cannot invent its own subset of fields.
//
// QuizImportParseOpts 构建离线工具需要的解析器选项。选项结构体本身保持不导出：CLI 可以持有一个，
// 但解析器的契约只能通过这一扇门抵达，第二个调用方因此无法自创一个字段子集。
func QuizImportParseOpts(sourceHint, filename, bankName, sourceRef string, chunkSize int, stripLead bool) qv2ImportParseOpts {
	return qv2ImportParseOpts{
		SourceHint:      strings.TrimSpace(sourceHint),
		Filename:        strings.TrimSpace(filename),
		BankName:        strings.TrimSpace(bankName),
		SourceRef:       strings.TrimSpace(sourceRef),
		ChunkSize:       chunkSize,
		StripLeadNumber: stripLead,
	}
}

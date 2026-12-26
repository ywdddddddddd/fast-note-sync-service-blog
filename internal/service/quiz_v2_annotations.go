package service

// Quiz v2: anchored text annotations on a question's stem, shared case or explanation.
//
// The anchor is split into tracks on purpose:
//
//	case     shared-case annotations bind to groupKey, so every sub-question of an A3/A4 case shares
//	         the same marks;
//	stem     stem annotations bind to qid, so one sub-question's stem marks never bleed into its
//	         siblings' stems;
//	explain  explanation annotations bind to qid, keeping each question's explanation marks separate.
//
// 刷题 v2：题干、共用病例或解析上的锚定文本批注。
//
// 锚点刻意分成三条轨道：
//
//	case     共用病例批注绑定 groupKey，使 A3/A4 病例串题的所有子题共享同一批标记；
//	stem     题干批注绑定 qid，使某道子题的题干标记绝不串到兄弟子题的题干上；
//	explain  解析批注绑定 qid，使每道题的解析标记彼此隔离。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/dto"
)

var (
	// ErrQuizAnnotationNotFound is returned when an annotation id does not belong to the profile.
	//
	// ErrQuizAnnotationNotFound 表示批注编号不属于该档案或不存在。
	ErrQuizAnnotationNotFound = errors.New("批注不存在")
	// ErrQuizAnnotationOverlap is the exact refusal shown when a highlight range overlaps an
	// existing one on the same anchor/field/line.
	//
	// ErrQuizAnnotationOverlap 是同一锚点/字段/行上高亮区间重叠时返回的精确拒绝消息。
	ErrQuizAnnotationOverlap = errors.New("该文本范围已存在高亮，不支持重叠划词")
	// ErrQuizAnnotationInvalidField reports a field outside the supported tracks.
	//
	// ErrQuizAnnotationInvalidField 表示字段不在支持的轨道内。
	ErrQuizAnnotationInvalidField = errors.New("批注字段必须为 case、stem 或 explain")
	// ErrQuizAnnotationTooLong reports a quote, tail or note beyond its rune limit.
	//
	// ErrQuizAnnotationTooLong 表示引文、后文或笔记超出字符上限。
	ErrQuizAnnotationTooLong = errors.New("批注内容超出长度限制")
	// ErrQuizAnnotationLimit reports more than 200 annotations already anchored on one key.
	//
	// ErrQuizAnnotationLimit 表示同一锚点下的批注数量已达上限。
	ErrQuizAnnotationLimit = errors.New("该位置批注数量已达上限")
	// ErrQuizAnnotationInvalidColor reports a highlight color outside n1..n4.
	//
	// ErrQuizAnnotationInvalidColor 表示高亮颜色不在 n1 至 n4 范围内。
	ErrQuizAnnotationInvalidColor = errors.New("批注颜色必须为 n1 至 n4")
	// ErrQuizAnnotationMissingGroupKey reports a case annotation without a group key.
	//
	// ErrQuizAnnotationMissingGroupKey 表示共用病例批注缺少题组标识。
	ErrQuizAnnotationMissingGroupKey = errors.New("共用病例批注缺少题组标识")
	// ErrQuizAnnotationMissingQID reports a stem annotation without a qid.
	//
	// ErrQuizAnnotationMissingQID 表示题干批注缺少题目 ID。
	ErrQuizAnnotationMissingQID = errors.New("题干批注缺少题目 ID")
	// ErrQuizAnnotationInvalidRange reports an empty or inverted rune range.
	//
	// ErrQuizAnnotationInvalidRange 表示划词区间为空或起止颠倒。
	ErrQuizAnnotationInvalidRange = errors.New("划词范围不正确")
)

const qv2AnnotationSelectColumns = `id, anchor_key, COALESCE(qid, ''), COALESCE(group_key, ''),
	field, line, start_rune, end_rune, COALESCE(quote, ''), COALESCE(tail, ''),
	COALESCE(color, 'n1'), COALESCE(note, ''), created_at, updated_at`

// qv2AnnotationScanner is the shared Scan surface of *sql.Row and *sql.Rows.
//
// qv2AnnotationScanner 是 *sql.Row 与 *sql.Rows 共用的 Scan 接口。
type qv2AnnotationScanner interface {
	Scan(dest ...any) error
}

// qv2AnnotationQueryer is the shared single-row query surface of *sql.DB and *sql.Tx.
//
// qv2AnnotationQueryer 是 *sql.DB 与 *sql.Tx 共用的单行查询接口。
type qv2AnnotationQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const (
	qv2AnnotationMaxQuoteRunes = 2000
	qv2AnnotationMaxTailRunes  = 32
	qv2AnnotationMaxNoteRunes  = 4000
	qv2AnnotationMaxPerAnchor  = 200
)

func qv2NormalizeAnnotationColor(raw string) (string, error) {
	color := strings.ToLower(strings.TrimSpace(raw))
	if color == "" {
		return "n1", nil
	}
	switch color {
	case "n1", "n2", "n3", "n4":
		return color, nil
	default:
		return "", ErrQuizAnnotationInvalidColor
	}
}

func qv2ValidateAnnotationLengths(quote, tail, note string) error {
	if qv2RuneLen(quote) > qv2AnnotationMaxQuoteRunes ||
		qv2RuneLen(tail) > qv2AnnotationMaxTailRunes ||
		qv2RuneLen(note) > qv2AnnotationMaxNoteRunes {
		return ErrQuizAnnotationTooLong
	}
	return nil
}

func qv2AnnotationAnchorCount(ctx context.Context, q qv2AnnotationQueryer, profileID, anchorKey string) (int, error) {
	var count int
	if err := q.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM quiz_question_annotations WHERE profile_id = ? AND anchor_key = ?`,
		profileID, anchorKey).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

func scanQuizAnnotation(scanner qv2AnnotationScanner) (dto.QuizAnnotationDTO, error) {
	var out dto.QuizAnnotationDTO
	err := scanner.Scan(
		&out.ID, &out.AnchorKey, &out.QID, &out.GroupKey,
		&out.Field, &out.Line, &out.StartRune, &out.EndRune,
		&out.Quote, &out.Tail, &out.Color, &out.Note,
		&out.CreatedAt, &out.UpdatedAt,
	)
	return out, err
}

// qv2NormalizeAnnotationKeys trims, drops empties, and deduplicates anchor keys in order.
//
// qv2NormalizeAnnotationKeys 按顺序去空白、丢弃空项并去重锚点键。
func qv2NormalizeAnnotationKeys(keys []string) []string {
	out := make([]string, 0, len(keys))
	seen := make(map[string]struct{}, len(keys))
	for _, raw := range keys {
		key := strings.TrimSpace(raw)
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, key)
	}
	return out
}

// ListQuizAnnotations returns every annotation anchored on any of anchorKeys for one profile,
// ordered by line, start rune and id. A single key is echoed in AnchorKey for compatibility with
// the single-anchor response shape; multiple keys are merged into Items.
//
// ListQuizAnnotations 返回某档案锚定在任意 anchorKeys 上的全部批注，按行号、起始字符与编号排序。
// 单个键会回显在 AnchorKey 中以兼容单锚点响应形态；多个键会合并进 Items。
func (s *QuizV2Service) ListQuizAnnotations(ctx context.Context, profileID string, anchorKeys []string) (*dto.QuizAnnotationsResp, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	keys := qv2NormalizeAnnotationKeys(anchorKeys)
	resp := &dto.QuizAnnotationsResp{Items: make([]dto.QuizAnnotationDTO, 0)}
	if len(keys) == 1 {
		resp.AnchorKey = keys[0]
	}
	if len(keys) == 0 {
		return resp, nil
	}
	db, err := s.readDB()
	if err != nil {
		return nil, err
	}
	for _, chunk := range qv2Chunks(keys, qv2ChunkSize) {
		query := `SELECT ` + qv2AnnotationSelectColumns + `
		            FROM quiz_question_annotations
		           WHERE profile_id = ? AND anchor_key IN ` + qv2In(len(chunk)) + `
		           ORDER BY line ASC, start_rune ASC, id ASC`
		args := append([]any{profileID}, qv2AnyStrings(chunk)...)
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			item, scanErr := scanQuizAnnotation(rows)
			if scanErr != nil {
				rows.Close()
				return nil, scanErr
			}
			resp.Items = append(resp.Items, item)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return resp, nil
}

// qv2AnnotationOverlaps reports whether [startRune, endRune) overlaps an existing annotation on
// the same (profile, anchor_key, field, line). excludeID skips the row being updated.
//
// qv2AnnotationOverlaps 报告 [startRune, endRune) 是否与同一 (profile, anchor_key, field, line)
// 上已有批注重叠。excludeID 用于跳过正在更新的那一行。
func qv2AnnotationOverlaps(ctx context.Context, q qv2AnnotationQueryer, profileID, anchorKey, field string,
	line, startRune, endRune int, excludeID int64) (bool, error) {

	query := `SELECT COUNT(*) FROM quiz_question_annotations
	           WHERE profile_id = ? AND anchor_key = ? AND field = ? AND line = ?
	             AND start_rune < ? AND end_rune > ?`
	args := []any{profileID, anchorKey, field, line, endRune, startRune}
	if excludeID > 0 {
		query += ` AND id <> ?`
		args = append(args, excludeID)
	}
	var count int
	if err := q.QueryRowContext(ctx, query, args...).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// qv2LoadAnnotationByID loads one annotation scoped to its owner profile.
//
// qv2LoadAnnotationByID 按所属档案加载一条批注。
func qv2LoadAnnotationByID(ctx context.Context, q qv2AnnotationQueryer, profileID string, id int64) (*dto.QuizAnnotationDTO, error) {
	query := `SELECT ` + qv2AnnotationSelectColumns + `
	            FROM quiz_question_annotations
	           WHERE id = ? AND profile_id = ?`
	item, err := scanQuizAnnotation(q.QueryRowContext(ctx, query, id, profileID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrQuizAnnotationNotFound
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// UpsertQuizAnnotation creates (ID == 0) or updates one annotation. The anchor key is always
// derived from the field track — case -> groupKey, stem/explain -> qid — so a spoofed anchorKey in
// the request can never cross the A3/A4 sub-question boundary.
//
// UpsertQuizAnnotation 新建（ID == 0）或更新一条批注。锚点键始终由字段轨道推导——case -> groupKey，
// stem/explain -> qid——因此请求里伪造的 anchorKey 绝不可能跨越 A3/A4 子题的边界。
func (s *QuizV2Service) UpsertQuizAnnotation(ctx context.Context, profileID string, req dto.QuizAnnotationUpsertReq) (*dto.QuizAnnotationDTO, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	field := strings.ToLower(strings.TrimSpace(req.Field))
	qid := strings.TrimSpace(req.QID)
	groupKey := strings.TrimSpace(req.GroupKey)
	var anchorKey string
	switch field {
	case "case":
		if groupKey == "" {
			return nil, ErrQuizAnnotationMissingGroupKey
		}
		anchorKey = groupKey
	case "stem", "explain":
		if qid == "" {
			return nil, ErrQuizAnnotationMissingQID
		}
		anchorKey = qid
	default:
		return nil, ErrQuizAnnotationInvalidField
	}
	line := req.Line
	if line < 0 {
		line = 0
	}
	if req.StartRune < 0 || req.EndRune <= req.StartRune {
		return nil, ErrQuizAnnotationInvalidRange
	}
	if err := qv2ValidateAnnotationLengths(req.Quote, req.Tail, req.Note); err != nil {
		return nil, err
	}
	color, err := qv2NormalizeAnnotationColor(req.Color)
	if err != nil {
		return nil, err
	}
	db, err := s.writeDB()
	if err != nil {
		return nil, err
	}
	s.annMu.Lock()
	defer s.annMu.Unlock()
	now := time.Now().Unix()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if req.ID > 0 {
		if _, err := qv2LoadAnnotationByID(ctx, tx, profileID, req.ID); err != nil {
			return nil, err
		}
		overlap, err := qv2AnnotationOverlaps(ctx, tx, profileID, anchorKey, field, line,
			req.StartRune, req.EndRune, req.ID)
		if err != nil {
			return nil, err
		}
		if overlap {
			return nil, ErrQuizAnnotationOverlap
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE quiz_question_annotations
			    SET anchor_key = ?, qid = ?, group_key = ?, field = ?, line = ?,
			        start_rune = ?, end_rune = ?, quote = ?, tail = ?, color = ?, note = ?,
			        updated_at = ?
			  WHERE id = ? AND profile_id = ?`,
			anchorKey, qid, groupKey, field, line, req.StartRune, req.EndRune,
			req.Quote, req.Tail, color, req.Note, now, req.ID, profileID); err != nil {
			return nil, err
		}
		out, err := qv2LoadAnnotationByID(ctx, tx, profileID, req.ID)
		if err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return out, nil
	}

	overlap, err := qv2AnnotationOverlaps(ctx, tx, profileID, anchorKey, field, line,
		req.StartRune, req.EndRune, 0)
	if err != nil {
		return nil, err
	}
	if overlap {
		return nil, ErrQuizAnnotationOverlap
	}
	existing, err := qv2AnnotationAnchorCount(ctx, tx, profileID, anchorKey)
	if err != nil {
		return nil, err
	}
	if existing >= qv2AnnotationMaxPerAnchor {
		return nil, ErrQuizAnnotationLimit
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO quiz_question_annotations
		   (profile_id, anchor_key, qid, group_key, field, line, start_rune, end_rune,
		    quote, tail, color, note, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		profileID, anchorKey, qid, groupKey, field, line, req.StartRune, req.EndRune,
		req.Quote, req.Tail, color, req.Note, now, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	out, err := qv2LoadAnnotationByID(ctx, tx, profileID, id)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// PatchQuizAnnotation updates only color and/or note on an existing annotation.
//
// PatchQuizAnnotation 只更新一条已有批注的 color 与/或 note。
func (s *QuizV2Service) PatchQuizAnnotation(ctx context.Context, profileID string, id int64,
	color, note *string) (*dto.QuizAnnotationDTO, error) {

	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	if id <= 0 {
		return nil, ErrQuizAnnotationNotFound
	}
	var newColor string
	if color != nil {
		c, err := qv2NormalizeAnnotationColor(*color)
		if err != nil {
			return nil, err
		}
		newColor = c
	}
	if note != nil && qv2RuneLen(*note) > qv2AnnotationMaxNoteRunes {
		return nil, ErrQuizAnnotationTooLong
	}
	db, err := s.writeDB()
	if err != nil {
		return nil, err
	}
	s.annMu.Lock()
	defer s.annMu.Unlock()
	existing, err := qv2LoadAnnotationByID(ctx, db, profileID, id)
	if err != nil {
		return nil, err
	}
	if color == nil {
		newColor = existing.Color
	}
	newNote := existing.Note
	if note != nil {
		newNote = *note
	}
	now := time.Now().Unix()
	if _, err := db.ExecContext(ctx,
		`UPDATE quiz_question_annotations
		    SET color = ?, note = ?, updated_at = ?
		  WHERE id = ? AND profile_id = ?`,
		newColor, newNote, now, id, profileID); err != nil {
		return nil, err
	}
	return qv2LoadAnnotationByID(ctx, db, profileID, id)
}

// DeleteQuizAnnotation deletes one annotation scoped to (id, profile_id). It is idempotent: an
// absent row is not an error, which also avoids revealing whether another profile owns the id.
//
// DeleteQuizAnnotation 按 (id, profile_id) 删除一条批注。它是幂等的：行不存在不算错误，也避免
// 泄露其他档案是否拥有该编号。
func (s *QuizV2Service) DeleteQuizAnnotation(ctx context.Context, profileID string, id int64) error {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return errors.New("quiz v2: profile id required")
	}
	if id <= 0 {
		return nil
	}
	db, err := s.writeDB()
	if err != nil {
		return err
	}
	s.annMu.Lock()
	defer s.annMu.Unlock()
	_, err = db.ExecContext(ctx,
		`DELETE FROM quiz_question_annotations WHERE id = ? AND profile_id = ?`, id, profileID)
	if err != nil {
		return fmt.Errorf("quiz v2: delete annotation: %w", err)
	}
	return nil
}

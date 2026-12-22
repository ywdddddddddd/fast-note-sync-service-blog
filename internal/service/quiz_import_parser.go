package service

// Quiz v2 custom-bank import parser.
//
// One pure-function engine turns whatever a reader uploads into qv2ParsedQuestion rows: the 佛脚
// .q / .df binary, 佛脚 and 医考帮 JSON exports, generic JSON/JSONL, Excel workbooks, CSV/TSV and
// plain text or Markdown. Nothing here touches a database or the network except
// qv2FetchFojiaoCDN, so the whole parser is testable from memory.
//
// The two rules that matter for correctness are shared with the rest of the engine rather than
// re-implemented: option letters come from qv2OptionKey and answers are folded with qv2Letters,
// exactly what qv2JudgeChoice compares at answer time. A 判断题 is stored as the two options
// A.对 / B.错 with a letter answer, which is how the shipped bank encodes it.
//
// 刷题 v2 自定义题库导入解析器。
//
// 一个纯函数引擎把读者上传的任何内容转成 qv2ParsedQuestion：佛脚 .q / .df 二进制、佛脚与医考帮
// JSON 导出、通用 JSON/JSONL、Excel 工作簿、CSV/TSV，以及纯文本或 Markdown。除 qv2FetchFojiaoCDN
// 外这里不碰数据库与网络，因此整个解析器可以直接在内存里测试。
//
// 两条关乎正确性的规则复用引擎既有实现而不是另写一份：选项字母来自 qv2OptionKey，答案用
// qv2Letters 折叠——正是 qv2JudgeChoice 判分时比较的东西。判断题按题库现有编码存成 A.对 / B.错
// 两个选项加字母答案。

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"

	"github.com/haierkeys/fast-note-sync-service/internal/dto"
)

const (
	// qv2ImportMaxRows bounds one parse. The 50,000-question account quota is enforced at commit
	// time; this cap only stops a malformed file from exhausting memory.
	//
	// qv2ImportMaxRows 限制单次解析。5 万题的账号额度在提交时校验，这个上限只是防止畸形文件耗尽内存。
	qv2ImportMaxRows = 100000
	// qv2ImportMaxBytes is the 佛脚 CDN download cap.
	//
	// qv2ImportMaxBytes 是佛脚 CDN 下载上限。
	qv2ImportMaxBytes = 20 << 20
	// qv2ImportMaxLineBytes bounds one JSONL/text line so a single giant line cannot force a huge allocation.
	//
	// qv2ImportMaxLineBytes 限制 JSONL/文本的单行长度，避免单行超大内容造成巨量分配。
	qv2ImportMaxLineBytes = 8 << 20
	// qv2ImportXLSXMaxSheets bounds how many sheets one workbook parse scans.
	//
	// qv2ImportXLSXMaxSheets 限制单个工作簿最多扫描的 Sheet 数量。
	qv2ImportXLSXMaxSheets = 32
)

// qv2ImportParseOpts carries everything the parser needs beyond the payload itself.
//
// qv2ImportParseOpts 携带载荷之外解析器需要的一切。
type qv2ImportParseOpts struct {
	SourceHint      string // "", "fojiao", "json", "csv", "xlsx", "txt", "md"
	Filename        string
	BankName        string
	SourceRef       string
	ChunkSize       int  // 0 或 >0（当题目没有自带章节或用户指定时，每 ChunkSize 题自动分成 第1章 (1-N) 等；也可以提供 qv2RechunkParsedQuestions）
	StripLeadNumber bool // 清理题干开头的 "1." / "1、" / "(1)" 等题号前缀
}

// qv2ParsedQuestion is one question as the parser produces it, before it is written to a bank.
//
// qv2ParsedQuestion 是解析器产出的一道题，尚未写入题库。
type qv2ParsedQuestion struct {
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
	Difficulty  int // 0 或 1..5
	GroupKey    string
	GroupType   string // "", "a3", "b1"
	GroupSeq    int
	SharedStem  string
	SharedOpts  []dto.QuizOptionDTO
	SortOrder   int
}

// qv2ParsedCustomBank is one parse result: the questions plus what the preview panel reports.
//
// qv2ParsedCustomBank 是一次解析结果：题目本身，以及预览面板要报告的信息。
type qv2ParsedCustomBank struct {
	DetectedFormat string
	SuggestedName  string
	SourceType     string
	SourceRef      string
	TotalParsed    int
	SkippedCount   int
	Warnings       []string
	Questions      []qv2ParsedQuestion
}

// qv2ImportSink accumulates parsed questions and the first few skip reasons.
//
// qv2ImportSink 累积解析出的题目与前几条跳过原因。
type qv2ImportSink struct {
	questions []qv2ParsedQuestion
	warnings  []string
	skipped   int
	seen      int
}

func (s *qv2ImportSink) add(q *qv2ParsedQuestion, reason, label string) {
	if s.seen >= qv2ImportMaxRows {
		return
	}
	s.seen++
	if q == nil {
		s.skipped++
		if len(s.warnings) < 20 {
			s.warnings = append(s.warnings, label+"："+reason)
		}
		return
	}
	s.questions = append(s.questions, *q)
}

// qv2ParseCustomBank parses one uploaded payload into questions and applies the requested layout.
//
// qv2ParseCustomBank 解析一次上传的载荷，并应用请求的排版。
func qv2ParseCustomBank(raw []byte, opts qv2ImportParseOpts) (*qv2ParsedCustomBank, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, errors.New("题库内容为空")
	}
	body, err := qv2ImportUnwrap(raw)
	if err != nil {
		return nil, err
	}
	format := qv2ImportDetectFormat(body, opts)
	sink := &qv2ImportSink{}
	switch format {
	case "xlsx":
		err = qv2ImportParseXLSX(body, sink)
	case "json":
		err = qv2ImportParseJSON(body, sink)
	case "csv":
		err = qv2ImportParseCSV(body, opts, sink)
	default:
		err = qv2ImportParseText(body, sink)
	}
	if err != nil {
		return nil, err
	}
	if len(sink.questions) == 0 {
		return nil, errors.New("没有解析出任何有效题目")
	}
	qv2ImportAssignGroups(sink.questions)
	out := &qv2ParsedCustomBank{
		DetectedFormat: format,
		SourceType:     qv2ImportSourceType(opts, format),
		SourceRef:      strings.TrimSpace(opts.SourceRef),
		TotalParsed:    len(sink.questions) + sink.skipped,
		SkippedCount:   sink.skipped,
		Warnings:       sink.warnings,
		Questions:      sink.questions,
	}
	out.SuggestedName = qv2ImportSuggestName(opts, out)
	return qv2ApplyParsedBankLayout(out, opts.BankName, opts.ChunkSize, opts.StripLeadNumber), nil
}

// qv2ImportSourceType reports what the bank was imported from.
//
// qv2ImportSourceType 报告题库的导入来源。
func qv2ImportSourceType(opts qv2ImportParseOpts, format string) string {
	if hint := strings.ToLower(strings.TrimSpace(opts.SourceHint)); hint == "fojiao" || hint == "file" || hint == "text" {
		return hint
	}
	if format == "json" && strings.HasSuffix(strings.ToLower(opts.Filename), ".q") {
		return "fojiao"
	}
	if strings.TrimSpace(opts.Filename) != "" {
		return "file"
	}
	return "text"
}

// qv2ImportSuggestName derives a bank name from the file name or the payload itself.
//
// qv2ImportSuggestName 从文件名或载荷本身推导题库名。
func qv2ImportSuggestName(opts qv2ImportParseOpts, parsed *qv2ParsedCustomBank) string {
	if name := strings.TrimSpace(opts.BankName); name != "" {
		return name
	}
	base := strings.TrimSpace(opts.Filename)
	if base != "" {
		base = strings.ReplaceAll(base, "\\", "/")
		if i := strings.LastIndex(base, "/"); i >= 0 {
			base = base[i+1:]
		}
		for _, suffix := range []string{".xlsx", ".xlsm", ".json", ".jsonl", ".csv", ".tsv", ".txt", ".md", ".q", ".df"} {
			if strings.HasSuffix(strings.ToLower(base), suffix) {
				base = base[:len(base)-len(suffix)]
				break
			}
		}
		if base = strings.TrimSpace(base); base != "" {
			return base
		}
	}
	if parsed != nil && len(parsed.Questions) > 0 {
		for _, q := range parsed.Questions {
			if s := strings.TrimSpace(q.SubjectName); s != "" {
				return s
			}
		}
	}
	return "自定义题库"
}

// qv2ImportUnwrap removes a BOM, a leading binary header and gzip compression.
//
// 佛脚 .q is either raw gzip or one header byte in front of it, so both shapes are accepted.
//
// qv2ImportUnwrap 去掉 BOM、前置二进制头与 gzip 压缩。
//
// 佛脚 .q 要么是裸 gzip，要么在 gzip 前面带一个头字节，两种形态都接受。
func qv2ImportUnwrap(raw []byte) ([]byte, error) {
	body := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	gzipMagic := []byte{0x1f, 0x8b}
	switch {
	case bytes.HasPrefix(body, gzipMagic):
		return qv2ImportGunzip(body)
	case len(body) > 2 && bytes.HasPrefix(body[1:], gzipMagic):
		return qv2ImportGunzip(body[1:])
	case len(body) > 3 && bytes.HasPrefix(body[2:], gzipMagic):
		return qv2ImportGunzip(body[2:])
	}
	return body, nil
}

// qv2ImportGunzip decompresses a gzip stream with the same 20MB ceiling as a download.
//
// qv2ImportGunzip 解压 gzip 流，上限与下载一致为 20MB。
func qv2ImportGunzip(body []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("佛脚题库解压失败：%w", err)
	}
	defer zr.Close()
	out, err := io.ReadAll(io.LimitReader(zr, qv2ImportMaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("佛脚题库解压失败：%w", err)
	}
	if len(out) > qv2ImportMaxBytes {
		return nil, errors.New("题库解压后超过 20MB 上限")
	}
	return out, nil
}

// qv2ImportDetectFormat decides which reader handles the payload. Magic bytes win over hints,
// because a .txt file holding an xlsx is still an xlsx.
//
// qv2ImportDetectFormat 决定用哪个读取器。魔数优先于提示——后缀是 .txt 的 xlsx 仍然是 xlsx。
func qv2ImportDetectFormat(body []byte, opts qv2ImportParseOpts) string {
	trimmed := bytes.TrimSpace(body)
	if bytes.HasPrefix(trimmed, []byte("PK\x03\x04")) {
		return "xlsx"
	}
	if len(trimmed) > 0 && (trimmed[0] == '[' || trimmed[0] == '{') {
		return "json"
	}
	hint := strings.ToLower(strings.TrimSpace(opts.SourceHint))
	name := strings.ToLower(strings.TrimSpace(opts.Filename))
	switch {
	case hint == "xlsx" || strings.HasSuffix(name, ".xlsx") || strings.HasSuffix(name, ".xlsm"):
		return "xlsx"
	case hint == "json" || hint == "fojiao" || strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".jsonl") ||
		strings.HasSuffix(name, ".q") || strings.HasSuffix(name, ".df"):
		return "json"
	case hint == "csv" || strings.HasSuffix(name, ".csv") || strings.HasSuffix(name, ".tsv"):
		return "csv"
	case hint == "txt" || hint == "md" || strings.HasSuffix(name, ".txt") || strings.HasSuffix(name, ".md"):
		return "txt"
	}
	if qv2ImportSniffDelimiter(qv2ImportText(body)) != 0 {
		return "csv"
	}
	return "txt"
}

// qv2ImportText decodes a payload as UTF-8, falling back to GB18030 for WPS/Excel exports.
//
// qv2ImportText 按 UTF-8 解码载荷，失败时回退 GB18030 以兼容 WPS/Excel 导出。
func qv2ImportText(body []byte) string {
	body = bytes.TrimPrefix(body, []byte{0xEF, 0xBB, 0xBF})
	if utf8.Valid(body) {
		return string(body)
	}
	decoded, err := io.ReadAll(transform.NewReader(bytes.NewReader(body), simplifiedchinese.GB18030.NewDecoder()))
	if err != nil {
		return string(body)
	}
	return string(decoded)
}

// qv2ImportSniffDelimiter returns the likely CSV delimiter, or 0 when the text is not tabular.
//
// qv2ImportSniffDelimiter 返回最可能的 CSV 分隔符；文本不像表格时返回 0。
func qv2ImportSniffDelimiter(text string) rune {
	line := ""
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(l) != "" {
			line = l
			break
		}
	}
	if line == "" {
		return 0
	}
	best, bestCount := rune(0), 0
	for _, cand := range []rune{',', '\t', ';'} {
		if n := strings.Count(line, string(cand)); n > bestCount {
			best, bestCount = cand, n
		}
	}
	if bestCount < 2 {
		return 0
	}
	return best
}

// ── JSON ─────────────────────────────────────────────────────────────────────────────────────

// qv2ImportJSONWrapperKeys are the keys whose array value wraps a question list in exported JSON.
//
// qv2ImportJSONWrapperKeys 是导出 JSON 中包裹题目数组的字段名。
var qv2ImportJSONWrapperKeys = map[string]struct{}{
	"fdata": {}, "questions": {}, "data": {}, "rows": {}, "items": {}, "list": {},
}

// qv2ImportParseJSON reads arrays, wrapping objects and JSONL into questions, streaming elements
// and stopping as soon as qv2ImportMaxRows is reached.
//
// qv2ImportParseJSON 把数组、包裹对象与 JSONL 读成题目，逐条流式解码并在达到 qv2ImportMaxRows 时立即停止。
func qv2ImportParseJSON(body []byte, sink *qv2ImportSink) error {
	text := strings.TrimSpace(qv2ImportText(body))
	if text == "" {
		return errors.New("JSON 内容为空")
	}
	switch text[0] {
	case '[':
		return qv2ImportDecodeJSONTopArray(text, sink)
	case '{':
		return qv2ImportDecodeJSONTopObject(text, sink)
	default:
		if json.Valid([]byte(text)) {
			return errors.New("无法识别的 JSON 结构：顶层既不是数组也不是对象")
		}
		return qv2ImportJSONLines(text, sink)
	}
}

func qv2ImportDecodeJSONTopArray(text string, sink *qv2ImportSink) error {
	dec := json.NewDecoder(strings.NewReader(text))
	if _, err := dec.Token(); err != nil {
		return fmt.Errorf("JSON 解析失败：%w", err)
	}
	rows, truncated, err := qv2ImportDecodeJSONArrayItems(dec, sink)
	if err != nil {
		return err
	}
	if truncated {
		return nil
	}
	if _, err := dec.Token(); err != nil {
		return fmt.Errorf("JSON 解析失败：%w", err)
	}
	if rows == 0 {
		return errors.New("JSON 数组中没有题目对象")
	}
	if _, err := dec.Token(); err != io.EOF {
		if err != nil {
			return fmt.Errorf("JSON 解析失败：%w", err)
		}
		return errors.New("JSON 解析失败：顶层数组后存在多余内容")
	}
	return nil
}

func qv2ImportDecodeJSONArrayItems(dec *json.Decoder, sink *qv2ImportSink) (int, bool, error) {
	rows := 0
	for dec.More() {
		if sink.seen >= qv2ImportMaxRows {
			sink.warnings = append(sink.warnings, fmt.Sprintf("题目数超过 %d，其余已忽略", qv2ImportMaxRows))
			return rows, true, nil
		}
		var item any
		if err := dec.Decode(&item); err != nil {
			return rows, false, fmt.Errorf("JSON 解析失败：%w", err)
		}
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		qv2ImportAddJSONRow(qv2ImportNormalizeRow(m), rows, sink)
		rows++
	}
	return rows, false, nil
}

func qv2ImportDecodeJSONTopObject(text string, sink *qv2ImportSink) error {
	origQ, origW, origSkipped, origSeen := len(sink.questions), len(sink.warnings), sink.skipped, sink.seen
	rollback := func() {
		sink.questions = sink.questions[:origQ]
		sink.warnings = sink.warnings[:origW]
		sink.skipped = origSkipped
		sink.seen = origSeen
	}
	dec := json.NewDecoder(strings.NewReader(text))
	if _, err := dec.Token(); err != nil {
		return fmt.Errorf("JSON 解析失败：%w", err)
	}
	singleRow := make(map[string]any)
	streamed := false
	arrayRows := 0
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("JSON 解析失败：%w", err)
		}
		key, ok := keyTok.(string)
		if !ok {
			return errors.New("JSON 解析失败：对象字段名非法")
		}
		valTok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("JSON 解析失败：%w", err)
		}
		if streamed {
			if err := qv2ImportSkipJSONValue(dec, valTok); err != nil {
				return fmt.Errorf("JSON 解析失败：%w", err)
			}
			continue
		}
		normKey := strings.ToLower(strings.TrimSpace(key))
		if _, isWrapper := qv2ImportJSONWrapperKeys[normKey]; isWrapper {
			if delim, ok := valTok.(json.Delim); ok && delim == '[' {
				rows, truncated, err := qv2ImportDecodeJSONArrayItems(dec, sink)
				if err != nil {
					return err
				}
				arrayRows += rows
				if truncated {
					return nil
				}
				if _, err := dec.Token(); err != nil {
					return fmt.Errorf("JSON 解析失败：%w", err)
				}
				streamed = true
				continue
			}
		}
		val, err := qv2ImportDecodeJSONValue(dec, valTok)
		if err != nil {
			return fmt.Errorf("JSON 解析失败：%w", err)
		}
		singleRow[normKey] = val
	}
	if _, err := dec.Token(); err != nil {
		return fmt.Errorf("JSON 解析失败：%w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		if err != nil {
			return fmt.Errorf("JSON 解析失败：%w", err)
		}
		rollback()
		return qv2ImportJSONLines(text, sink)
	}
	if streamed {
		if arrayRows == 0 {
			return errors.New("JSON 数组中没有题目对象")
		}
		return nil
	}
	if sink.seen >= qv2ImportMaxRows {
		sink.warnings = append(sink.warnings, fmt.Sprintf("题目数超过 %d，其余已忽略", qv2ImportMaxRows))
		return nil
	}
	qv2ImportAddJSONRow(qv2ImportNormalizeRow(singleRow), 0, sink)
	return nil
}

// qv2ImportDecodeJSONValue rebuilds a Go value from the token stream, used only for single-object
// fields that are not streamed question arrays.
func qv2ImportDecodeJSONValue(dec *json.Decoder, tok json.Token) (any, error) {
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	switch delim {
	case '{':
		m := make(map[string]any)
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, err
			}
			k, _ := kt.(string)
			vt, err := dec.Token()
			if err != nil {
				return nil, err
			}
			v, err := qv2ImportDecodeJSONValue(dec, vt)
			if err != nil {
				return nil, err
			}
			m[k] = v
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		return m, nil
	case '[':
		arr := make([]any, 0)
		for dec.More() {
			vt, err := dec.Token()
			if err != nil {
				return nil, err
			}
			v, err := qv2ImportDecodeJSONValue(dec, vt)
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		return arr, nil
	}
	return tok, nil
}

// qv2ImportSkipJSONValue consumes the remainder of one JSON value without materializing it.
func qv2ImportSkipJSONValue(dec *json.Decoder, tok json.Token) error {
	delim, ok := tok.(json.Delim)
	if !ok || (delim != '{' && delim != '[') {
		return nil
	}
	depth := 1
	for depth > 0 {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		if d, ok := t.(json.Delim); ok {
			switch d {
			case '{', '[':
				depth++
			case '}', ']':
				depth--
			}
		}
	}
	return nil
}

func qv2ImportAddJSONRow(row map[string]any, idx int, sink *qv2ImportSink) {
	q, reason := qv2ImportQuestionFromRow(row, idx)
	sink.add(q, reason, fmt.Sprintf("第 %d 条", idx+1))
}

// qv2ImportJSONLines reads one JSON object per line, stopping once qv2ImportMaxRows is reached.
//
// qv2ImportJSONLines 按行读取 JSON 对象（JSONL），达到 qv2ImportMaxRows 时立即停止。
func qv2ImportJSONLines(text string, sink *qv2ImportSink) error {
	rest := text
	rows := 0
	for len(rest) > 0 {
		var raw string
		if i := strings.IndexByte(rest, '\n'); i >= 0 {
			raw, rest = rest[:i], rest[i+1:]
		} else {
			raw, rest = rest, ""
		}
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if len(line) > qv2ImportMaxLineBytes {
			return fmt.Errorf("JSON 单行内容超过 %dMB 上限", qv2ImportMaxLineBytes>>20)
		}
		if sink.seen >= qv2ImportMaxRows {
			sink.warnings = append(sink.warnings, fmt.Sprintf("题目数超过 %d，其余已忽略", qv2ImportMaxRows))
			return nil
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			return fmt.Errorf("JSON 解析失败：%w", err)
		}
		qv2ImportAddJSONRow(qv2ImportNormalizeRow(m), rows, sink)
		rows++
	}
	if rows == 0 {
		return errors.New("JSON 中没有任何题目")
	}
	return nil
}

// qv2ImportNormalizeRow lower-cases the keys so every lookup is case-insensitive.
//
// qv2ImportNormalizeRow 把字段名转小写，使每次查找都不区分大小写。
func qv2ImportNormalizeRow(row map[string]any) map[string]any {
	out := make(map[string]any, len(row))
	for k, v := range row {
		out[strings.ToLower(strings.TrimSpace(k))] = v
	}
	return out
}

// qv2ImportQuestionFromRow turns one JSON/CSV row into a question, or explains why it was skipped.
//
// qv2ImportQuestionFromRow 把一行 JSON/CSV 转成题目，或说明为何跳过。
func qv2ImportQuestionFromRow(row map[string]any, idx int) (*qv2ParsedQuestion, string) {
	stem := qv2ImportStringField(row, "stem", "question", "title", "content", "s", "题干", "题目", "问题", "题目内容")
	rawID := qv2ImportStringField(row, "rawid", "id", "题号", "i", "qid")
	typeStr := qv2ImportStringField(row, "typestr", "type", "qtype", "kind", "题型", "题目类型")
	options, fromColumns := qv2ImportRowOptions(row)

	answerNames := []string{"answer", "ans", "correctanswer", "right", "答案", "正确答案", "参考答案"}
	if !fromColumns {
		answerNames = append(answerNames, "a")
	}
	answerRaw := qv2ImportStringField(row, answerNames...)

	fojiao := qv2ImportLooksFojiao(row)
	qMode := qv2ImportQModeFromType(typeStr)
	if qMode == 0 && fojiao {
		qMode = qv2ImportQModeFromFojiaoK(qv2ImportIntField(row, "k"))
	}

	difficultyNames := []string{"difficulty", "level", "难度"}
	if fojiao {
		difficultyNames = append(difficultyNames, "d")
	}

	q := &qv2ParsedQuestion{
		RawID:       rawID,
		SubjectName: qv2ImportStringField(row, "subjectname", "subject", "category", "学科", "科目", "分类"),
		ChapterName: qv2ImportStringField(row, "chaptername", "chapter", "section", "unit", "章节", "单元"),
		TypeStr:     typeStr,
		QMode:       qMode,
		Stem:        stem,
		Options:     options,
		Explanation: qv2ImportStringField(row, "explanation", "explain", "analysis", "m", "e", "p", "解析", "答案解析", "详解"),
		RestoreText: qv2ImportStringField(row, "restoretext", "restore", "考点还原"),
		OutlineText: qv2ImportStringField(row, "outlinetext", "outline", "考试大纲"),
		GroupKey:    qv2ImportStringField(row, "groupkey", "共用病例号", "caseid", "case"),
		SharedStem:  qv2ImportStringField(row, "sharedstem", "共用病例", "casestem"),
		SharedOpts:  qv2ImportOptionsFromValue(qv2ImportPickValue(row, "sharedoptions", "共用备选答案", "sharedopts")),
		Difficulty:  qv2ImportDifficulty(qv2ImportPickValue(row, difficultyNames...), fojiao),
		SortOrder:   idx,
	}
	// 佛脚 exports carry 易错项 separately; it belongs in the explanation so the reader sees it.
	//
	// 佛脚导出把易错项单独放在 f 字段；它属于解析，读者应该在解析里看到。
	if f := qv2ImportStringField(row, "f", "易错项", "易错选项"); f != "" {
		if q.Explanation == "" {
			q.Explanation = "易错项：" + f
		} else if !strings.Contains(q.Explanation, f) {
			q.Explanation += "\n易错项：" + f
		}
	}
	if reason := qv2ImportFinalize(q, answerRaw); reason != "" {
		return nil, reason
	}
	return q, ""
}

// qv2ImportLooksFojiao reports whether a row uses 佛脚's single-letter schema.
//
// qv2ImportLooksFojiao 判断一行是否使用佛脚的单字母字段。
func qv2ImportLooksFojiao(row map[string]any) bool {
	_, hasK := qv2ImportPick(row, "k")
	_, hasStem := qv2ImportPick(row, "s")
	_, hasOpts := qv2ImportPick(row, "o")
	_, hasAnswer := qv2ImportPick(row, "a")
	return hasK && hasStem && (hasOpts || hasAnswer)
}

// qv2ImportPick finds the first non-empty value among case-insensitive aliases.
//
// qv2ImportPick 在一组不区分大小写的别名里找到第一个非空值。
func qv2ImportPick(row map[string]any, names ...string) (any, bool) {
	for _, name := range names {
		v, ok := row[name]
		if !ok || v == nil {
			continue
		}
		if s, isStr := v.(string); isStr && strings.TrimSpace(s) == "" {
			continue
		}
		return v, true
	}
	return nil, false
}

// qv2ImportPickValue is qv2ImportPick without the found flag.
//
// qv2ImportPickValue 是不带 found 标志的 qv2ImportPick。
func qv2ImportPickValue(row map[string]any, names ...string) any {
	if v, ok := qv2ImportPick(row, names...); ok {
		return v
	}
	return nil
}

// qv2ImportStringField reads one field as trimmed text.
//
// qv2ImportStringField 把一个字段读成去空白文本。
func qv2ImportStringField(row map[string]any, names ...string) string {
	return qv2ImportString(qv2ImportPickValue(row, names...))
}

// qv2ImportIntField reads one field as an integer, 0 when absent.
//
// qv2ImportIntField 把一个字段读成整数，缺失时为 0。
func qv2ImportIntField(row map[string]any, names ...string) int {
	n, _ := strconv.Atoi(qv2ImportString(qv2ImportPickValue(row, names...)))
	return n
}

// qv2ImportString renders any JSON scalar as trimmed text.
//
// qv2ImportString 把任意 JSON 标量渲染成去空白文本。
func qv2ImportString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(t)
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		if t == math.Trunc(t) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case json.Number:
		return t.String()
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

// qv2ImportRowOptions reads the option list, preferring explicit A..H columns over a combined cell.
//
// qv2ImportRowOptions 读取选项列表，显式 A..H 分列优先于合并单元格。
func qv2ImportRowOptions(row map[string]any) ([]dto.QuizOptionDTO, bool) {
	base := qv2ImportOptionsFromValue(qv2ImportPickValue(row, "options", "option", "o", "选项", "opts", "choices"))
	cols := qv2ImportColumnOptions(row)
	if len(cols) > 0 {
		return cols, true
	}
	return base, false
}

// qv2ImportColumnOptions collects split option columns A..H / 选项A..H / optA..optH.
//
// Bare A..H columns are only trusted when at least two of them are present, because a lone "a"
// is 佛脚's answer field, not an option.
//
// qv2ImportColumnOptions 收集分列选项 A..H / 选项A..H / optA..optH。
//
// 裸 A..H 列只在至少出现两列时才被采信，因为单独一个 "a" 是佛脚的答案字段而不是选项。
func qv2ImportColumnOptions(row map[string]any) []dto.QuizOptionDTO {
	out := make([]dto.QuizOptionDTO, 0, 8)
	// A 佛脚 row uses a/e/f/k/m/o/s as its own fields, so bare letters are never options there.
	//
	// 佛脚行的 a/e/f/k/m/o/s 是它自己的字段，那里裸字母绝不是选项。
	bare := 0
	if !qv2ImportLooksFojiao(row) {
		for i := 0; i < 8; i++ {
			if _, ok := qv2ImportPick(row, strings.ToLower(string(rune('A'+i)))); ok {
				bare++
			}
		}
		if bare < 2 {
			bare = 0
		}
	}
	for i := 0; i < 8; i++ {
		letter := string(rune('A' + i))
		lower := strings.ToLower(letter)
		names := []string{"选项" + lower, "opt" + lower, "option" + lower}
		if bare > 0 {
			names = append(names, lower)
		}
		if v, ok := qv2ImportPick(row, names...); ok {
			out = append(out, dto.QuizOptionDTO{Key: letter, Text: qv2ImportString(v)})
		}
	}
	return out
}

// qv2ImportOptionsFromValue accepts every option encoding an export uses.
//
// qv2ImportOptionsFromValue 接受导出文件使用的每一种选项编码。
func qv2ImportOptionsFromValue(v any) []dto.QuizOptionDTO {
	switch t := v.(type) {
	case nil:
		return nil
	case string:
		return qv2SplitCombinedOptions(t)
	case []string:
		out := make([]dto.QuizOptionDTO, 0, len(t))
		for i, s := range t {
			out = append(out, qv2ImportStringOption(i, s))
		}
		return out
	case []any:
		out := make([]dto.QuizOptionDTO, 0, len(t))
		for i, item := range t {
			switch o := item.(type) {
			case string:
				out = append(out, qv2ImportStringOption(i, o))
			case map[string]any:
				row := qv2ImportNormalizeRow(o)
				key := strings.ToUpper(qv2ImportStringField(row, "key", "k", "letter", "label", "选项"))
				text := qv2ImportStringField(row, "text", "title", "value", "content", "选项内容")
				if key == "" {
					key = qv2OptionKey(i)
				}
				if text != "" {
					out = append(out, dto.QuizOptionDTO{Key: key, Text: text})
				}
			}
		}
		return out
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]dto.QuizOptionDTO, 0, len(keys))
		for _, k := range keys {
			if text := qv2ImportString(t[k]); text != "" {
				out = append(out, dto.QuizOptionDTO{Key: strings.ToUpper(strings.TrimSpace(k)), Text: text})
			}
		}
		return out
	}
	return nil
}

// qv2ImportStringOption keeps an explicit "A. text" prefix, otherwise assigns the next letter.
//
// qv2ImportStringOption 保留显式的 "A. text" 前缀，否则按顺序分配字母。
func qv2ImportStringOption(i int, s string) dto.QuizOptionDTO {
	if key, text, ok := qv2ImportSplitOptionPrefix(s); ok {
		return dto.QuizOptionDTO{Key: key, Text: text}
	}
	return dto.QuizOptionDTO{Key: qv2OptionKey(i), Text: strings.TrimSpace(s)}
}

// ── combined option strings ─────────────────────────────────────────────────────────────────

// qv2ImportOptionPrefixRe matches one option prefix such as "A." / "A、" / "A:" / "(A)".
//
// qv2ImportOptionPrefixRe 匹配一个选项前缀，如 "A." / "A、" / "A:" / "(A)"。
var qv2ImportOptionPrefixRe = regexp.MustCompile(`^\s*[\(（]?\s*([A-Ha-h])\s*(?:[\)）]\s*[\.、:：]?|[\.、:：])\s*(.+)$`)

// qv2ImportOptionScanRe finds option prefixes anywhere in a line, used for "A. x  B. y".
//
// qv2ImportOptionScanRe 在一行中任意位置查找选项前缀，用于 "A. x  B. y"。
var qv2ImportOptionScanRe = regexp.MustCompile(`(?:^|[\s|;；,，])[\(（]?\s*([A-H])\s*(?:[\)）]\s*[\.、:：]?|[\.、:：])\s*`)

// qv2ImportSplitOptionPrefix splits "A. text" into its letter and text.
//
// qv2ImportSplitOptionPrefix 把 "A. text" 拆成字母与文本。
func qv2ImportSplitOptionPrefix(s string) (string, string, bool) {
	m := qv2ImportOptionPrefixRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return "", "", false
	}
	return strings.ToUpper(m[1]), strings.TrimSpace(m[2]), true
}

// qv2SplitCombinedOptions splits a combined option cell without ever cutting a decimal point.
//
// "A.0.5℃ | B.0.8℃ | C.1℃", "A、x\nB、y" and "A: x; B: y" all become three options; the text
// "36.3~37.2℃" stays intact because only a leading letter followed by a separator is a prefix.
//
// qv2SplitCombinedOptions 切分合并选项单元格，绝不切断小数点。
//
// "A.0.5℃ | B.0.8℃ | C.1℃"、"A、x\nB、y" 与 "A: x; B: y" 都会变成选项；文本
// "36.3~37.2℃" 保持完整，因为只有「行首字母 + 分隔符」才算前缀。
func qv2SplitCombinedOptions(s string) []dto.QuizOptionDTO {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	if s == "" {
		return nil
	}
	if segs := qv2ImportOptionSegments(s); len(segs) >= 2 {
		out := make([]dto.QuizOptionDTO, 0, len(segs))
		ok := true
		for _, seg := range segs {
			key, text, matched := qv2ImportSplitOptionPrefix(seg)
			if !matched || text == "" {
				ok = false
				break
			}
			out = append(out, dto.QuizOptionDTO{Key: key, Text: text})
		}
		if ok && len(out) >= 2 {
			return out
		}
	}
	if out := qv2ImportScanOptions(s); len(out) >= 2 {
		return out
	}
	if key, text, ok := qv2ImportSplitOptionPrefix(s); ok && text != "" {
		return []dto.QuizOptionDTO{{Key: key, Text: text}}
	}
	return nil
}

// qv2ImportOptionSegments splits on the primary delimiter between options: newlines first, then
// pipes, then semicolons, so a semicolon inside a "|"-separated medical option (e.g. t(8;21)
// or Widal titers) is never torn apart.
//
// qv2ImportOptionSegments 按优先级切分选项分隔符：优先换行、其次竖线、最后分号，避免把
// 竖线分隔题里的分号（如 t(8;21) 或肥达反应分号）撕裂。
func qv2ImportOptionSegments(s string) []string {
	var fields []string
	switch {
	case strings.Contains(s, "\n"):
		fields = strings.Split(s, "\n")
	case strings.Contains(s, "|"):
		fields = strings.Split(s, "|")
	case strings.ContainsAny(s, ";；"):
		fields = strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == '；' })
	default:
		return nil
	}
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// qv2ImportScanOptions finds consecutive A, B, C… prefixes inside one line.
//
// The letters must start at A and increase by one, which is what keeps a stray "B." inside a
// sentence from being read as an option list.
//
// qv2ImportScanOptions 在一行内查找连续的 A、B、C… 前缀。
//
// 字母必须从 A 开始且逐一递增，这样句子里偶然出现的 "B." 不会被当成选项列表。
func qv2ImportScanOptions(s string) []dto.QuizOptionDTO {
	matches := qv2ImportOptionScanRe.FindAllStringSubmatchIndex(s, -1)
	if len(matches) < 2 {
		return nil
	}
	out := make([]dto.QuizOptionDTO, 0, len(matches))
	for i, m := range matches {
		key := strings.ToUpper(s[m[2]:m[3]])
		if want := string(rune('A' + i)); key != want {
			return nil
		}
		start := m[1]
		end := len(s)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		text := strings.TrimSpace(strings.Trim(s[start:end], "|;；,， "))
		if text == "" {
			return nil
		}
		out = append(out, dto.QuizOptionDTO{Key: key, Text: text})
	}
	return out
}

// ── type / answer / difficulty ───────────────────────────────────────────────────────────────

// qv2ImportQModeFromType maps a type string onto the four-value q_mode contract.
//
// qv2ImportQModeFromType 把题型字符串映射到四值 q_mode 契约。
func qv2ImportQModeFromType(typeStr string) int {
	t := strings.TrimSpace(typeStr)
	if t == "" {
		return 0
	}
	lower := strings.ToLower(t)
	switch {
	case strings.Contains(t, "判断"), strings.Contains(t, "正误"), strings.Contains(lower, "judge"), strings.Contains(lower, "true/false"):
		return QuizQModeJudge
	case strings.Contains(t, "多选"), strings.Contains(t, "不定项"), strings.Contains(t, "X型"), strings.Contains(t, "x型"),
		strings.Contains(lower, "multi"):
		return QuizQModeMulti
	case strings.Contains(t, "单选"), strings.Contains(t, "A1"), strings.Contains(t, "A2"), strings.Contains(t, "A3"),
		strings.Contains(t, "A4"), strings.Contains(t, "B型"), strings.Contains(t, "B1"), strings.Contains(lower, "single"):
		return QuizQModeSingle
	case strings.Contains(t, "填空"), strings.Contains(t, "名词解释"), strings.Contains(t, "简答"), strings.Contains(t, "论述"),
		strings.Contains(t, "病例"), strings.Contains(t, "问答"), strings.Contains(t, "主观"), strings.Contains(t, "分析"):
		return QuizQModeSubjective
	}
	return 0
}

// qv2ImportQModeFromFojiaoK maps 佛脚's k field: 1 单选, 2 多选, 3 判断, 4 填空, 5 简答, 6 不定项.
//
// qv2ImportQModeFromFojiaoK 映射佛脚的 k 字段：1 单选、2 多选、3 判断、4 填空、5 简答、6 不定项。
func qv2ImportQModeFromFojiaoK(k int) int {
	switch k {
	case 1:
		return QuizQModeSingle
	case 2, 6:
		return QuizQModeMulti
	case 3:
		return QuizQModeJudge
	case 4, 5:
		return QuizQModeSubjective
	}
	return 0
}

// qv2ImportTypeLabel is the default type string for a q_mode.
//
// qv2ImportTypeLabel 是某个 q_mode 的默认题型字符串。
func qv2ImportTypeLabel(qMode int) string {
	switch qMode {
	case QuizQModeSingle:
		return "单选题"
	case QuizQModeMulti:
		return "多选题"
	case QuizQModeJudge:
		return "判断题"
	}
	return "主观题"
}

// qv2ImportJudgeTrue / False mirror the bank builder's JUDGE_TRUE / JUDGE_FALSE sets, so a
// free-text 判断题 answer ("正确", "√", "T") lands on the same option the shipped bank uses.
//
// qv2ImportJudgeTrue / False 与题库构建脚本的 JUDGE_TRUE / JUDGE_FALSE 一致，因此文字答案
// （"正确"、"√"、"T"）会落到与线上题库相同的选项上。
var qv2ImportJudgeTrue = map[string]bool{
	"对": true, "正确": true, "是": true, "√": true, "t": true, "true": true, "y": true, "yes": true, "1": true,
}

var qv2ImportJudgeFalse = map[string]bool{
	"错": true, "错误": true, "否": true, "×": true, "x": true, "f": true, "false": true, "n": true, "no": true, "0": true,
}

// qv2ImportJudgeSide reports 1 for true, -1 for false and 0 for anything else.
//
// qv2ImportJudgeSide 对「对」返回 1，对「错」返回 -1，其余返回 0。
func qv2ImportJudgeSide(s string) int {
	t := strings.ToLower(strings.TrimSpace(s))
	if qv2ImportJudgeTrue[t] {
		return 1
	}
	if qv2ImportJudgeFalse[t] {
		return -1
	}
	return 0
}

// qv2ImportIsJudgePair reports whether two options are the standard 对/错 pair.
//
// qv2ImportIsJudgePair 判断两个选项是否是标准的对/错对。
func qv2ImportIsJudgePair(options []dto.QuizOptionDTO) bool {
	if len(options) != 2 {
		return false
	}
	a, b := qv2ImportJudgeSide(options[0].Text), qv2ImportJudgeSide(options[1].Text)
	return a != 0 && b != 0 && a != b
}

// qv2ImportJudgeOptions is the pair a 判断题 gets when its source carried no options.
//
// qv2ImportJudgeOptions 是判断题在源文件没有选项时补齐的标准选项。
func qv2ImportJudgeOptions() []dto.QuizOptionDTO {
	return []dto.QuizOptionDTO{{Key: "A", Text: "对"}, {Key: "B", Text: "错"}}
}

// qv2ImportOptionKeySet is the set of letters an answer may refer to.
//
// qv2ImportOptionKeySet 是答案可以引用的字母集合。
func qv2ImportOptionKeySet(options []dto.QuizOptionDTO) map[rune]bool {
	set := make(map[rune]bool, len(options))
	for _, o := range options {
		for _, r := range strings.ToUpper(strings.TrimSpace(o.Key)) {
			set[r] = true
		}
	}
	return set
}

// qv2ImportNormalizeAnswer folds a raw answer into the form the judge compares.
//
// qv2ImportNormalizeAnswer 把原始答案折叠成判分器比较的形态。
func qv2ImportNormalizeAnswer(raw string, options []dto.QuizOptionDTO, qMode int) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if qMode == QuizQModeSubjective {
		return raw
	}
	if qMode == QuizQModeJudge {
		if side := qv2ImportJudgeSide(raw); side != 0 {
			for _, o := range options {
				if qv2ImportJudgeSide(o.Text) == side {
					return o.Key
				}
			}
		}
	}
	keys := qv2ImportOptionKeySet(options)
	if letters := qv2Letters(raw); letters != "" {
		filtered := make([]rune, 0, len(letters))
		for _, r := range letters {
			if keys[r] {
				filtered = append(filtered, r)
			}
		}
		if len(filtered) > 0 {
			return string(filtered)
		}
	}
	// The answer may repeat an option's text verbatim ("答案：对" against "A.对").
	//
	// 答案可能原样重复选项文本（"答案：对" 对应 "A.对"）。
	if norm := qv2NormalizeText(raw); norm != "" {
		for _, o := range options {
			if qv2NormalizeText(o.Text) == norm {
				return o.Key
			}
		}
	}
	// A 1-based index is also a common encoding ("答案：2" for B).
	//
	// 从 1 开始的序号也是常见编码（"答案：2" 表示 B）。
	if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= len(options) {
		return options[n-1].Key
	}
	return ""
}

// qv2ImportDifficulty converts a source difficulty into the bank's 0 / 1..5 scale.
//
// 佛脚 uses 0..10, where 0 means unset and 1..2 / 3..4 / 5..6 / 7..8 / 9..10 collapse onto
// 1..5. Other exports already use 1..5 and are only clamped.
//
// qv2ImportDifficulty 把源难度换算到题库的 0 / 1..5 标度。
//
// 佛脚使用 0..10：0 表示未设置，1..2 / 3..4 / 5..6 / 7..8 / 9..10 归并为 1..5。
// 其他导出本来就是 1..5，只做夹取。
func qv2ImportDifficulty(v any, fojiao bool) int {
	n, err := strconv.Atoi(qv2ImportString(v))
	if err != nil || n <= 0 {
		return 0
	}
	if !fojiao {
		return qv2ClampInt(n, 1, 5)
	}
	switch {
	case n <= 2:
		return 1
	case n <= 4:
		return 2
	case n <= 6:
		return 3
	case n <= 8:
		return 4
	}
	return 5
}

// qv2ImportFinalize applies the shared validation and answer rules to one question.
//
// It returns a skip reason, or "" when the question is usable. Objective questions must have
// options and an answer that points inside them; a single/multi question with no options at all
// becomes subjective, which is the safe direction because it can never be silently marked wrong.
//
// qv2ImportFinalize 对一道题应用共用的校验与答案规则。
//
// 返回跳过原因，可用时返回 ""。客观题必须有选项且答案落在选项内；完全没有选项的单选题/多选题
// 转为主观题——这是安全的方向，因为它绝不会被静默判错。
func qv2ImportFinalize(q *qv2ParsedQuestion, answerRaw string) string {
	q.Stem = strings.TrimSpace(q.Stem)
	if q.Stem == "" {
		return "缺少题干"
	}
	if q.QMode == 0 {
		switch {
		case qv2ImportIsJudgePair(q.Options):
			q.QMode = QuizQModeJudge
		case len(q.Options) > 0 && len(qv2Letters(answerRaw)) >= 2:
			q.QMode = QuizQModeMulti
		case len(q.Options) > 0:
			q.QMode = QuizQModeSingle
		default:
			q.QMode = QuizQModeSubjective
		}
	}
	if q.QMode == QuizQModeJudge && len(q.Options) == 0 {
		q.Options = qv2ImportJudgeOptions()
	}
	// A single-choice row whose answer holds several letters is a multi-choice row; keeping it
	// single would make it unanswerable, which is exactly how the bank builder treats it.
	//
	// 答案含多个字母的单选题按多选处理；保留单选会让它无法作答，题库构建脚本也是这么做的。
	if q.QMode == QuizQModeSingle && len(qv2Letters(answerRaw)) >= 2 {
		q.QMode = QuizQModeMulti
	}
	if q.QMode == QuizQModeSingle || q.QMode == QuizQModeMulti {
		if len(q.Options) == 0 {
			q.QMode = QuizQModeSubjective
		}
	}
	if q.TypeStr = strings.TrimSpace(q.TypeStr); q.TypeStr == "" {
		q.TypeStr = qv2ImportTypeLabel(q.QMode)
	}
	if q.QMode == QuizQModeJudge {
		q.TypeStr = "判断题"
	}
	q.Answer = qv2ImportNormalizeAnswer(answerRaw, q.Options, q.QMode)
	if q.QMode == QuizQModeSubjective {
		return ""
	}
	if q.Answer == "" {
		return "答案为空或无法识别"
	}
	keys := qv2ImportOptionKeySet(q.Options)
	for _, r := range q.Answer {
		if !keys[r] {
			return "答案字母不在选项内"
		}
	}
	return ""
}

// qv2ImportAssignGroups numbers shared-stem and shared-option groups in source order.
//
// qv2ImportAssignGroups 按源顺序给共用题干与共用选项题组编号。
func qv2ImportAssignGroups(questions []qv2ParsedQuestion) {
	seq := make(map[string]int, 16)
	next := 0
	for i := range questions {
		q := &questions[i]
		if q.GroupKey == "" && q.SharedStem != "" {
			q.GroupKey = "case:" + qv2ImportShortHash(q.ChapterName+"\x00"+q.SharedStem)
		}
		if q.GroupKey == "" && len(q.SharedOpts) > 0 {
			q.GroupKey = "opts:" + qv2ImportShortHash(q.ChapterName+"\x00"+qv2ImportOptionsFingerprint(q.SharedOpts))
		}
		if q.GroupKey == "" {
			continue
		}
		if q.GroupType == "" {
			if q.SharedStem != "" {
				q.GroupType = "a3"
			} else {
				q.GroupType = "b1"
			}
		}
		if s, ok := seq[q.GroupKey]; ok {
			q.GroupSeq = s
			continue
		}
		next++
		seq[q.GroupKey] = next
		q.GroupSeq = next
	}
}

// qv2ImportOptionsFingerprint is a stable string for a shared option set.
//
// qv2ImportOptionsFingerprint 是共用选项集的稳定指纹。
func qv2ImportOptionsFingerprint(options []dto.QuizOptionDTO) string {
	var b strings.Builder
	for _, o := range options {
		b.WriteString(o.Key)
		b.WriteByte('\x00')
		b.WriteString(o.Text)
		b.WriteByte('\x01')
	}
	return b.String()
}

// qv2ImportShortHash is a short stable hash used for derived group keys.
//
// qv2ImportShortHash 是用于派生题组键的短稳定哈希。
func qv2ImportShortHash(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:])[:10]
}

// ── Excel ───────────────────────────────────────────────────────────────────────────────────

// qv2ImportHeaderAlias maps a header cell onto a canonical field name. Single letters are
// deliberately absent: a header "A" is an option column, never the answer.
//
// qv2ImportHeaderAlias 把表头单元格映射到规范字段名。这里刻意不含单字母：表头 "A" 是选项列，
// 绝不是答案。
var qv2ImportHeaderAlias = map[string]string{
	"题干": "stem", "题目": "stem", "问题": "stem", "题目内容": "stem", "stem": "stem", "question": "stem",
	"title": "stem", "content": "stem",
	"题型": "type", "题目类型": "type", "type": "type", "typestr": "type", "qtype": "type", "kind": "type",
	"选项": "options", "option": "options", "options": "options", "opts": "options", "choices": "options",
	"答案": "answer", "正确答案": "answer", "参考答案": "answer", "answer": "answer", "ans": "answer",
	"correctanswer": "answer", "right": "answer",
	"解析": "explanation", "答案解析": "explanation", "详解": "explanation", "explanation": "explanation",
	"explain": "explanation", "analysis": "explanation",
	"考点还原": "restoretext", "restore": "restoretext", "restoretext": "restoretext",
	"考试大纲": "outlinetext", "outline": "outlinetext", "outlinetext": "outlinetext",
	"学科": "subject", "科目": "subject", "分类": "subject", "subject": "subject", "subjectname": "subject",
	"category": "subject",
	"章节":       "chapter", "单元": "chapter", "chapter": "chapter", "chaptername": "chapter", "section": "chapter",
	"unit":  "chapter",
	"共用病例号": "groupkey", "groupkey": "groupkey", "共用病例": "sharedstem", "sharedstem": "sharedstem",
	"共用备选答案": "sharedoptions", "sharedoptions": "sharedoptions",
	"难度": "difficulty", "difficulty": "difficulty", "level": "difficulty",
	"题号": "rawid", "id": "rawid", "rawid": "rawid", "qid": "rawid",
}

// qv2ImportOptionColumnHeaderRe matches a split option header such as 选项A / optB / optionC.
//
// qv2ImportOptionColumnHeaderRe 匹配分列选项表头，如 选项A / optB / optionC。
var qv2ImportOptionColumnHeaderRe = regexp.MustCompile(`^(?:选项|opt(?:ion)?)\s*([a-h])$`)

// qv2ImportHeaderKey canonicalises one header cell.
//
// qv2ImportHeaderKey 规范化一个表头单元格。
func qv2ImportHeaderKey(cell string) string {
	key := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(cell, "\uFEFF")))
	key = strings.TrimSuffix(key, "*")
	if m := qv2ImportOptionColumnHeaderRe.FindStringSubmatch(key); m != nil {
		return "col:" + strings.ToUpper(m[1])
	}
	if len(key) == 1 && key[0] >= 'a' && key[0] <= 'h' {
		return "col:" + strings.ToUpper(key)
	}
	return qv2ImportHeaderAlias[key]
}

// qv2ImportHeaderMap locates the header row and maps columns onto canonical fields.
//
// qv2ImportHeaderMap 定位表头行并把列映射到规范字段。
func qv2ImportHeaderMap(rows [][]string) (int, map[int]string) {
	limit := len(rows)
	if limit > 8 {
		limit = 8
	}
	for i := 0; i < limit; i++ {
		cols := make(map[int]string, len(rows[i]))
		hasStem := false
		for c, cell := range rows[i] {
			key := qv2ImportHeaderKey(cell)
			if key == "" {
				continue
			}
			cols[c] = key
			if key == "stem" {
				hasStem = true
			}
		}
		if hasStem {
			return i, cols
		}
	}
	return -1, nil
}

// qv2ImportRowFromCells builds a row map from a header map and one row of cells.
//
// qv2ImportRowFromCells 用表头映射与一行单元格构造行映射。
func qv2ImportRowFromCells(cols map[int]string, cells []string) map[string]any {
	row := make(map[string]any, len(cols))
	for c, key := range cols {
		if c >= len(cells) {
			continue
		}
		v := strings.TrimSpace(cells[c])
		if v == "" {
			continue
		}
		if strings.HasPrefix(key, "col:") {
			row[strings.ToLower(key[4:])] = v
			continue
		}
		row[key] = v
	}
	return row
}

// qv2ImportParseXLSX reads every non-empty sheet of a workbook.
//
// A sheet without 学科/章节 columns contributes its own name as the chapter when the workbook
// has more than one sheet, which is how a per-chapter export is usually organised.
//
// qv2ImportParseXLSX 读取工作簿的每个非空 Sheet。
//
// 当工作簿有多个 Sheet 且行内没有学科/章节列时，以 Sheet 名作为章节——按章导出通常就是这样组织的。
func qv2ImportParseXLSX(body []byte, sink *qv2ImportSink) error {
	f, err := excelize.OpenReader(bytes.NewReader(body), excelize.Options{
		UnzipSizeLimit:    64 << 20,
		UnzipXMLSizeLimit: 16 << 20,
	})
	if err != nil {
		return fmt.Errorf("Excel 文件打开失败：%w", err)
	}
	defer f.Close()
	allSheets := f.GetSheetList()
	multiSheet := len(allSheets) > 1
	sheets := allSheets
	if len(sheets) > qv2ImportXLSXMaxSheets {
		sink.warnings = append(sink.warnings, fmt.Sprintf("Sheet 数量超过 %d，其余已忽略", qv2ImportXLSXMaxSheets))
		sheets = sheets[:qv2ImportXLSXMaxSheets]
	}
	parsed := 0
	for _, sheet := range sheets {
		stop, err := qv2ImportParseXLSXSheet(f, sheet, multiSheet, sink, &parsed)
		if err != nil {
			return err
		}
		if stop {
			return nil
		}
	}
	if sink.seen == 0 {
		return errors.New("Excel 中没有找到可解析的题目")
	}
	return nil
}

func qv2ImportParseXLSXSheet(f *excelize.File, sheet string, multiSheet bool,
	sink *qv2ImportSink, parsed *int) (bool, error) {
	rows, err := f.Rows(sheet)
	if err != nil {
		return false, nil
	}
	defer func() { _ = rows.Close() }()
	headerRow := -1
	var cols map[int]string
	rowIdx := 0
	sawRow := false
	for rows.Next() {
		if headerRow >= 0 && sink.seen >= qv2ImportMaxRows {
			sink.warnings = append(sink.warnings, fmt.Sprintf("题目数超过 %d，其余已忽略", qv2ImportMaxRows))
			return true, nil
		}
		cells, err := rows.Columns()
		if err != nil {
			cells = nil
		}
		if len(cells) > 0 {
			sawRow = true
		}
		if headerRow < 0 {
			if rowIdx < 8 {
				if hr, c := qv2ImportHeaderMap([][]string{cells}); hr == 0 {
					headerRow = rowIdx
					cols = c
				}
			}
			rowIdx++
			if headerRow < 0 && rowIdx >= 8 {
				break
			}
			continue
		}
		if len(cells) > 0 {
			row := qv2ImportRowFromCells(cols, cells)
			if len(row) > 0 {
				if multiSheet {
					if _, ok := row["chapter"]; !ok {
						row["chapter"] = sheet
					}
				}
				q, reason := qv2ImportQuestionFromRow(row, *parsed)
				sink.add(q, reason, fmt.Sprintf("Sheet「%s」第 %d 行", sheet, rowIdx+1))
				(*parsed)++
			}
		}
		rowIdx++
	}
	if headerRow < 0 && sawRow {
		sink.warnings = append(sink.warnings, fmt.Sprintf("Sheet「%s」未找到题干表头，已跳过", sheet))
	}
	return false, nil
}

// ── CSV / TSV ──────────────────────────────────────────────────────────────────────────────

// qv2ImportParseCSV reads a delimited file, decoding GBK when it is not valid UTF-8.
//
// qv2ImportParseCSV 读取分隔文本文件，非合法 UTF-8 时按 GBK 解码。
func qv2ImportParseCSV(body []byte, opts qv2ImportParseOpts, sink *qv2ImportSink) error {
	text := qv2ImportText(body)
	delim := qv2ImportSniffDelimiter(text)
	if delim == 0 {
		if strings.HasSuffix(strings.ToLower(opts.Filename), ".tsv") {
			delim = '\t'
		} else {
			delim = ','
		}
	}
	reader := csv.NewReader(strings.NewReader(text))
	reader.Comma = delim
	reader.LazyQuotes = true
	reader.FieldsPerRecord = -1
	reader.TrimLeadingSpace = true
	headerRow := -1
	var cols map[int]string
	recordIdx := 0
	parsed := 0
	sawRecord := false
	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("CSV 解析失败：%w", err)
		}
		sawRecord = true
		if headerRow < 0 {
			if recordIdx < 8 {
				if hr, c := qv2ImportHeaderMap([][]string{record}); hr == 0 {
					headerRow = recordIdx
					cols = c
				}
			}
			recordIdx++
			if headerRow < 0 && recordIdx >= 8 {
				break
			}
			continue
		}
		if sink.seen >= qv2ImportMaxRows {
			sink.warnings = append(sink.warnings, fmt.Sprintf("题目数超过 %d，其余已忽略", qv2ImportMaxRows))
			break
		}
		row := qv2ImportRowFromCells(cols, record)
		if len(row) > 0 {
			q, reason := qv2ImportQuestionFromRow(row, parsed)
			sink.add(q, reason, fmt.Sprintf("第 %d 行", recordIdx+1))
			parsed++
		}
		recordIdx++
	}
	if !sawRecord {
		return errors.New("CSV 内容为空")
	}
	if headerRow < 0 {
		return errors.New("CSV 表头缺少题干列（题干 / 题目 / stem / question）")
	}
	if sink.seen == 0 {
		return errors.New("CSV 中没有找到可解析的题目")
	}
	return nil
}

// ── plain text / Markdown ──────────────────────────────────────────────────────────────────

// qv2ImportHeadingRe matches a Markdown heading.
//
// qv2ImportHeadingRe 匹配 Markdown 标题。
var qv2ImportHeadingRe = regexp.MustCompile(`^(#{1,6})\s+(.+)$`)

// qv2ImportBracketHeadingRe matches a standalone 【章节】 line.
//
// qv2ImportBracketHeadingRe 匹配独立的【章节】行。
var qv2ImportBracketHeadingRe = regexp.MustCompile(`^【([^】]{1,24})】$`)

// qv2ImportQuestionStartRe matches the numbering that starts a text question.
//
// qv2ImportQuestionStartRe 匹配文本题目的起始编号。
var qv2ImportQuestionStartRe = regexp.MustCompile(`^(?:第\s*\d+\s*题|[(（]\s*\d+\s*[)）]|\d{1,4}\s*[\.、\)）])\s*`)

// qv2ImportAnswerRe matches an answer line.
//
// qv2ImportAnswerRe 匹配答案行。
var qv2ImportAnswerRe = regexp.MustCompile(`^(?:【\s*(?:正确)?答案\s*】|(?:正确)?答案\s*[:：])\s*(.*)$`)

// qv2ImportExplainRe matches an explanation line.
//
// qv2ImportExplainRe 匹配解析行。
var qv2ImportExplainRe = regexp.MustCompile(`^(?:【\s*(?:答案解析|解析)\s*】|(?:答案解析|解析|详解)\s*[:：])\s*(.*)$`)

// qv2ImportDifficultyRe matches a difficulty line.
//
// qv2ImportDifficultyRe 匹配难度行。
var qv2ImportDifficultyRe = regexp.MustCompile(`^(?:【\s*难度\s*】|难度\s*[:：])\s*(\d{1,2})\s*$`)

// qv2ImportTypeMarkerRe matches a leading 【单选题】 style marker.
//
// qv2ImportTypeMarkerRe 匹配行首的【单选题】式标记。
var qv2ImportTypeMarkerRe = regexp.MustCompile(`^【\s*(单选题?|多选题?|判断题?|不定项(?:选择题)?|填空题?|简答题?|名词解释|论述题?|主观题?|病例分析题?|A[1-4]型题?|B[1]?型题?)\s*】\s*`)

// qv2ImportTypeMarkerAnyRe finds a 【单选题】 marker anywhere in a stem, which is where it lands
// when the source writes "3. 【判断题】…".
//
// qv2ImportTypeMarkerAnyRe 在题干任意位置查找【单选题】标记，源文件写成 "3. 【判断题】…" 时
// 标记就在这里。
var qv2ImportTypeMarkerAnyRe = regexp.MustCompile(`【\s*(单选题?|多选题?|判断题?|不定项(?:选择题)?|填空题?|简答题?|名词解释|论述题?|主观题?|病例分析题?|A[1-4]型题?|B[1]?型题?)\s*】`)

// qv2ImportCheckboxRe matches a Markdown checkbox option.
//
// qv2ImportCheckboxRe 匹配 Markdown 勾选框选项。
var qv2ImportCheckboxRe = regexp.MustCompile(`^[-*+]\s*\[\s*([xX ]?)\s*\]\s*(.+)$`)

// qv2ImportTextBlock is one accumulated question block.
//
// qv2ImportTextBlock 是一个累积起来的题目块。
type qv2ImportTextBlock struct {
	subject string
	chapter string
	lines   []string
}

// qv2ImportParseText reads a numbered or Markdown question bank.
//
// qv2ImportParseText 读取编号式或 Markdown 题库。
func qv2ImportParseText(body []byte, sink *qv2ImportSink) error {
	text := strings.ReplaceAll(qv2ImportText(body), "\r\n", "\n")
	subject, chapter := "", ""
	var cur *qv2ImportTextBlock
	blockIdx := 0
	sawBlock := false
	stop := false
	flush := func() {
		if cur == nil || len(cur.lines) == 0 {
			cur = nil
			return
		}
		block := *cur
		cur = nil
		sawBlock = true
		if stop {
			return
		}
		if sink.seen >= qv2ImportMaxRows {
			sink.warnings = append(sink.warnings, fmt.Sprintf("题目数超过 %d，其余已忽略", qv2ImportMaxRows))
			stop = true
			return
		}
		q, reason := qv2ImportTextBlockQuestion(block, blockIdx)
		sink.add(q, reason, fmt.Sprintf("第 %d 个题块", blockIdx+1))
		blockIdx++
	}
	rest := text
	for len(rest) > 0 && !stop {
		var raw string
		if i := strings.IndexByte(rest, '\n'); i >= 0 {
			raw, rest = rest[:i], rest[i+1:]
		} else {
			raw, rest = rest, ""
		}
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if len(line) > qv2ImportMaxLineBytes {
			return fmt.Errorf("文本单行内容超过 %dMB 上限", qv2ImportMaxLineBytes>>20)
		}
		if line == "---" || line == "***" || line == "___" {
			flush()
			continue
		}
		if kind, title, ok := qv2ImportTextHeading(line); ok {
			flush()
			if stop {
				break
			}
			if kind == "subject" {
				subject, chapter = title, ""
			} else {
				chapter = title
			}
			continue
		}
		if qv2ImportIsQuestionStart(line) {
			flush()
			if stop {
				break
			}
			if sink.seen >= qv2ImportMaxRows {
				sink.warnings = append(sink.warnings, fmt.Sprintf("题目数超过 %d，其余已忽略", qv2ImportMaxRows))
				stop = true
				break
			}
			cur = &qv2ImportTextBlock{subject: subject, chapter: chapter, lines: []string{line}}
			continue
		}
		if cur == nil {
			cur = &qv2ImportTextBlock{subject: subject, chapter: chapter}
		}
		cur.lines = append(cur.lines, line)
	}
	if !stop {
		flush()
	}
	if !sawBlock {
		return errors.New("文本中没有找到题目")
	}
	return nil
}

// qv2ImportTextHeading reports whether a line changes the current subject or chapter.
//
// qv2ImportTextHeading 判断一行是否切换当前学科或章节。
func qv2ImportTextHeading(line string) (string, string, bool) {
	if m := qv2ImportHeadingRe.FindStringSubmatch(line); m != nil {
		title := strings.TrimSpace(m[2])
		if title == "" {
			return "", "", false
		}
		if len(m[1]) == 1 {
			return "subject", title, true
		}
		return "chapter", title, true
	}
	if m := qv2ImportBracketHeadingRe.FindStringSubmatch(line); m != nil {
		title := strings.TrimSpace(m[1])
		if qv2ImportTypeMarkerRe.MatchString(line) || qv2ImportAnswerRe.MatchString(line) ||
			qv2ImportExplainRe.MatchString(line) || qv2ImportDifficultyRe.MatchString(line) {
			return "", "", false
		}
		return "chapter", title, true
	}
	return "", "", false
}

// qv2ImportIsQuestionStart reports whether a line begins a new question.
//
// A number followed by a decimal point ("36.3℃") is content, not numbering, so the character
// after the separator must not be a digit.
//
// qv2ImportIsQuestionStart 判断一行是否开始一道新题。
//
// 数字后跟小数点（"36.3℃"）是内容而不是编号，因此分隔符后面不能紧跟数字。
func qv2ImportIsQuestionStart(line string) bool {
	m := qv2ImportQuestionStartRe.FindString(line)
	if m == "" {
		return false
	}
	rest := line[len(m):]
	if rest == "" {
		return false
	}
	if strings.HasSuffix(m, ".") && rest[0] >= '0' && rest[0] <= '9' {
		return false
	}
	return true
}

// qv2ImportTextBlockQuestion turns one text block into a question.
//
// qv2ImportTextBlockQuestion 把一个文本块转成题目。
func qv2ImportTextBlockQuestion(block qv2ImportTextBlock, idx int) (*qv2ParsedQuestion, string) {
	q := &qv2ParsedQuestion{
		SubjectName: block.subject,
		ChapterName: block.chapter,
		SortOrder:   idx,
	}
	var stemLines []string
	var checked []string
	answerRaw, typeHint := "", ""
	for _, line := range block.lines {
		if m := qv2ImportAnswerRe.FindStringSubmatch(line); m != nil {
			answerRaw = strings.TrimSpace(m[1])
			continue
		}
		if m := qv2ImportExplainRe.FindStringSubmatch(line); m != nil {
			if text := strings.TrimSpace(m[1]); text != "" {
				q.Explanation = text
			}
			continue
		}
		if m := qv2ImportDifficultyRe.FindStringSubmatch(line); m != nil {
			q.Difficulty = qv2ImportDifficulty(m[1], false)
			continue
		}
		if m := qv2ImportTypeMarkerRe.FindStringSubmatch(line); m != nil {
			if typeHint == "" {
				typeHint = m[1]
			}
			line = strings.TrimSpace(line[len(m[0]):])
			if line == "" {
				continue
			}
		}
		if m := qv2ImportCheckboxRe.FindStringSubmatch(line); m != nil {
			selected := strings.EqualFold(m[1], "x")
			key, text, ok := qv2ImportSplitOptionPrefix(m[2])
			if !ok {
				key, text = qv2OptionKey(len(q.Options)), strings.TrimSpace(m[2])
			}
			q.Options = append(q.Options, dto.QuizOptionDTO{Key: key, Text: text})
			if selected {
				checked = append(checked, key)
			}
			continue
		}
		if opts := qv2SplitCombinedOptions(line); len(opts) > 0 {
			q.Options = append(q.Options, opts...)
			continue
		}
		stemLines = append(stemLines, line)
	}
	q.Stem = strings.TrimSpace(strings.Join(stemLines, "\n"))
	if q.Stem == "" {
		return nil, "缺少题干"
	}
	if typeHint == "" {
		if m := qv2ImportTypeMarkerAnyRe.FindStringSubmatch(q.Stem); m != nil {
			typeHint = m[1]
			q.Stem = strings.TrimSpace(strings.Replace(q.Stem, m[0], "", 1))
		}
	}
	q.TypeStr = strings.TrimSpace(typeHint)
	q.QMode = qv2ImportQModeFromType(q.TypeStr)
	if answerRaw == "" && len(checked) > 0 {
		answerRaw = strings.Join(checked, "")
	}
	if reason := qv2ImportFinalize(q, answerRaw); reason != "" {
		return nil, reason
	}
	return q, ""
}

// ── layout ─────────────────────────────────────────────────────────────────────────────────

// qv2ImportAutoChapterRe matches a chapter name this parser generated.
//
// qv2ImportAutoChapterRe 匹配本解析器自动生成的章节名。
var qv2ImportAutoChapterRe = regexp.MustCompile(`^第\d+章 \(\d+-\d+\)$`)

// qv2ImportLeadNumberRe matches a leading question number.
//
// qv2ImportLeadNumberRe 匹配题干开头的题号。
var qv2ImportLeadNumberRe = regexp.MustCompile(`^(?:第\s*\d+\s*题\s*[\.、:：]?\s*|[(（]\s*\d+\s*[)）]\s*|\d{1,5}\s*[\.、\)）]\s*)`)

// qv2StripLeadNumber removes a leading "1." / "1、" / "(1)" / "第1题" prefix.
//
// A decimal point is never a numbering separator: "36.3℃的口腔温度" keeps its text.
//
// qv2StripLeadNumber 去掉题干开头的 "1." / "1、" / "(1)" / "第1题" 前缀。
//
// 小数点绝不是题号分隔符："36.3℃的口腔温度" 保持原样。
func qv2StripLeadNumber(s string) string {
	trimmed := strings.TrimSpace(s)
	m := qv2ImportLeadNumberRe.FindString(trimmed)
	if m == "" {
		return trimmed
	}
	rest := trimmed[len(m):]
	if rest == "" {
		return trimmed
	}
	if strings.HasSuffix(m, ".") && rest[0] >= '0' && rest[0] <= '9' {
		return trimmed
	}
	return strings.TrimSpace(rest)
}

// qv2ApplyParsedBankLayout deep-copies a parse result and applies the reader's layout choices.
//
// It is a pure function so the commit path can re-lay out a previewed import with a new name or
// chunk size without downloading or re-parsing anything.
//
// Chapters that came from the source are kept; a chapter-less bank is split into
// 第N章 (a-b) blocks of chunkSize questions. Chapters this function generated itself are treated
// as absent, so changing the chunk size re-chunks instead of nesting chapters.
//
// qv2ApplyParsedBankLayout 深拷贝解析结果并应用读者的排版选择。
//
// 它是纯函数，因此提交路径可以用新库名或新分章大小重新排版已预览的导入，而无需重新下载或解析。
//
// 源文件自带的章节保留；无章节的题库按 chunkSize 拆成「第N章 (a-b)」。本函数自己生成的章节会被
// 当作「无章节」，因此修改分章大小是重新分章，而不是套娃。
func qv2ApplyParsedBankLayout(parsed *qv2ParsedCustomBank, bankName string, chunkSize int, stripLead bool) *qv2ParsedCustomBank {
	if parsed == nil {
		return nil
	}
	out := &qv2ParsedCustomBank{
		DetectedFormat: parsed.DetectedFormat,
		SourceType:     parsed.SourceType,
		SourceRef:      parsed.SourceRef,
		TotalParsed:    parsed.TotalParsed,
		SkippedCount:   parsed.SkippedCount,
		Warnings:       append([]string(nil), parsed.Warnings...),
		SuggestedName:  parsed.SuggestedName,
		Questions:      make([]qv2ParsedQuestion, len(parsed.Questions)),
	}
	for i, q := range parsed.Questions {
		cp := q
		cp.Options = append([]dto.QuizOptionDTO(nil), q.Options...)
		cp.SharedOpts = append([]dto.QuizOptionDTO(nil), q.SharedOpts...)
		if stripLead {
			cp.Stem = qv2StripLeadNumber(cp.Stem)
			cp.SharedStem = qv2StripLeadNumber(cp.SharedStem)
		}
		if strings.TrimSpace(cp.RawID) == "" {
			cp.RawID = strconv.Itoa(i + 1)
		}
		cp.SortOrder = i
		out.Questions[i] = cp
	}
	if name := strings.TrimSpace(bankName); name != "" {
		out.SuggestedName = name
	}
	if chunkSize > 0 && qv2ImportNeedsChunk(out.Questions) {
		total := len(out.Questions)
		for i := range out.Questions {
			start := i/chunkSize*chunkSize + 1
			end := start + chunkSize - 1
			if end > total {
				end = total
			}
			out.Questions[i].ChapterName = fmt.Sprintf("第%d章 (%d-%d)", i/chunkSize+1, start, end)
			if strings.TrimSpace(out.Questions[i].ChapterID) == "" {
				out.Questions[i].ChapterID = fmt.Sprintf("chunk-%d", i/chunkSize+1)
			}
		}
	}
	return out
}

// qv2ImportNeedsChunk reports whether no question carries a real source chapter.
//
// qv2ImportNeedsChunk 判断是否没有任何题目带有源文件章节。
func qv2ImportNeedsChunk(questions []qv2ParsedQuestion) bool {
	for _, q := range questions {
		name := strings.TrimSpace(q.ChapterName)
		if name != "" && !qv2ImportAutoChapterRe.MatchString(name) {
			return false
		}
	}
	return true
}

// ── preview samples ───────────────────────────────────────────────────────────────────────

// qv2BuildImportPreviewSamples counts questions per (q_mode, type) and samples up to two real
// question cards of each type, so the preview shows the actual import rather than a summary.
//
// qv2BuildImportPreviewSamples 按 (q_mode, 题型) 统计数量，并为每种题型抽取最多两道真实题目卡片，
// 使预览展示实际导入结果而不是摘要。
func qv2BuildImportPreviewSamples(questions []qv2ParsedQuestion, bankKey string) ([]dto.QuizCustomTypeCountDTO, []dto.QuizQuestionDTO) {
	type key struct {
		qMode   int
		typeStr string
	}
	counts := make([]dto.QuizCustomTypeCountDTO, 0, 8)
	index := make(map[key]int, 8)
	sampled := make(map[key]int, 8)
	samples := make([]dto.QuizQuestionDTO, 0, 16)
	for i, q := range questions {
		k := key{qMode: q.QMode, typeStr: q.TypeStr}
		at, ok := index[k]
		if !ok {
			at = len(counts)
			index[k] = at
			counts = append(counts, dto.QuizCustomTypeCountDTO{QMode: q.QMode, TypeStr: q.TypeStr, Count: 0})
		}
		counts[at].Count++
		if sampled[k] >= 2 {
			continue
		}
		sampled[k]++
		samples = append(samples, qv2ParsedQuestionDTO(q, bankKey, i))
	}
	return counts, samples
}

// qv2ParsedQuestionDTO renders one parsed question exactly as the workbench receives it.
//
// qv2ParsedQuestionDTO 把一道解析出的题渲染成工作台收到的形态。
func qv2ParsedQuestionDTO(q qv2ParsedQuestion, bankKey string, idx int) dto.QuizQuestionDTO {
	rawID := strings.TrimSpace(q.RawID)
	if rawID == "" {
		rawID = strconv.Itoa(idx + 1)
	}
	qid := rawID
	if bankKey = strings.TrimSpace(bankKey); bankKey != "" {
		qid = bankKey + ":" + rawID
	}
	optionsJSON, _ := json.Marshal(qv2OptionsOrEmpty(q.Options))
	row := qv2QuestionRow{
		QID:         qid,
		RawID:       rawID,
		BankKey:     bankKey,
		SubjectID:   q.SubjectID,
		SubjectName: q.SubjectName,
		ChapterID:   q.ChapterID,
		ChapterName: q.ChapterName,
		TypeStr:     q.TypeStr,
		GroupKey:    q.GroupKey,
		Stem:        q.Stem,
		OptionsJSON: string(optionsJSON),
		Answer:      q.Answer,
		Explanation: q.Explanation,
		RestoreText: q.RestoreText,
		OutlineText: q.OutlineText,
		SortOrder:   q.SortOrder,
		QMode:       q.QMode,
		GroupSeq:    q.GroupSeq,
		Difficulty:  q.Difficulty,
	}
	groups := map[string]dto.QuizGroupDTO{}
	if q.GroupKey != "" {
		groups[q.GroupKey] = dto.QuizGroupDTO{
			GroupKey:      q.GroupKey,
			GroupType:     q.GroupType,
			SharedStem:    q.SharedStem,
			SharedOptions: qv2OptionsOrEmpty(q.SharedOpts),
			TotalInGroup:  1,
		}
	}
	return qv2QuestionDTO(row, groups)
}

// ── 佛脚 CDN ─────────────────────────────────────────────────────────────────────────────

// qv2FojiaoCodeRe is the only shape a 佛脚 code may have, which also keeps the URL path safe.
//
// qv2FojiaoCodeRe 是佛脚题库码唯一允许的形态，同时也保证 URL 路径安全。
var qv2FojiaoCodeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{4,32}$`)

// qv2FojiaoUserAgent is a normal Chrome UA: the CDN is a public static host, not an API.
//
// qv2FojiaoUserAgent 是正常的 Chrome UA：该 CDN 是公开静态资源站，不是 API。
const qv2FojiaoUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"

// qv2FetchFojiaoCDN downloads a 佛脚 bank by its share code.
//
// The code is validated before it reaches the URL, the request has a 15s deadline and the body
// is capped at 20MB. 400/404 mean the code is dead, which is a user-facing message rather than
// a transport error.
//
// qv2FetchFojiaoCDN 按分享码下载佛脚题库。
//
// 分享码先校验再拼进 URL，请求 15 秒超时，响应体上限 20MB。400/404 表示题库码已失效，
// 因此返回面向读者的提示而不是传输错误。
func qv2FetchFojiaoCDN(ctx context.Context, code string) ([]byte, error) {
	code = strings.TrimSpace(code)
	if !qv2FojiaoCodeRe.MatchString(code) {
		return nil, errors.New("佛脚题库码格式无效（4-32 位字母、数字、下划线或连字符）")
	}
	client := &http.Client{Timeout: 15 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://f.7-xk.com/shuati/qFile/"+code+".q", nil)
	if err != nil {
		return nil, fmt.Errorf("佛脚题库请求构造失败：%w", err)
	}
	req.Header.Set("User-Agent", qv2FojiaoUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("佛脚题库下载失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotFound {
		return nil, errors.New("佛脚题库码无效或已下线")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("佛脚题库下载失败：HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, qv2ImportMaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("佛脚题库读取失败：%w", err)
	}
	if len(body) > qv2ImportMaxBytes {
		return nil, errors.New("佛脚题库超过 20MB 上限")
	}
	return body, nil
}

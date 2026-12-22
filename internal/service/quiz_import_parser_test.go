package service

// Tests for the custom-bank import parser. Every payload is built in memory, so the suite needs
// no fixture files and no network.
//
// 自定义题库导入解析器的测试。所有载荷都在内存里构造，因此测试不需要样例文件，也不需要网络。

import (
	"bytes"
	"compress/gzip"
	"strconv"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
	"golang.org/x/text/encoding/simplifiedchinese"

	"github.com/haierkeys/fast-note-sync-service/internal/config"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
)

// qv2TestGzip wraps a payload in gzip, optionally behind a binary header byte.
//
// qv2TestGzip 把载荷压成 gzip，可选在前面加一个二进制头字节。
func qv2TestGzip(t *testing.T, payload string, header []byte) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(payload)); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	out := append([]byte{}, header...)
	return append(out, buf.Bytes()...)
}

// qv2ImportTestQuestion finds a parsed question by its raw id.
//
// qv2ImportTestQuestion 按原始题号查找解析结果。
func qv2ImportTestQuestion(t *testing.T, parsed *qv2ParsedCustomBank, rawID string) qv2ParsedQuestion {
	t.Helper()
	for _, q := range parsed.Questions {
		if q.RawID == rawID {
			return q
		}
	}
	t.Fatalf("question %q not found in %d parsed questions", rawID, len(parsed.Questions))
	return qv2ParsedQuestion{}
}

// TestQV2ImportFojiaoQ covers the 佛脚 .q binary: gzip behind a header byte, the k mode map,
// the 0..10 difficulty scale and 易错项 folding.
//
// TestQV2ImportFojiaoQ 覆盖佛脚 .q 二进制：头字节 + gzip、k 模式映射、0..10 难度换算与易错项合并。
func TestQV2ImportFojiaoQ(t *testing.T) {
	payload := `[
		{"i":1,"k":1,"s":"正常口腔温度约为","o":["36.3℃","37.2℃","38.0℃"],"a":"A","m":"正常值为36.3~37.2℃","p":"","d":2,"e":"","f":"B"},
		{"i":2,"k":2,"s":"以下属于牙体硬组织的是","o":["牙釉质","牙本质","牙髓"],"a":"AB","m":"","p":"","d":5,"e":"","f":""},
		{"i":3,"k":3,"s":"龋病是不可逆疾病","o":["对","错"],"a":"A","m":"","p":"","d":10,"e":"","f":"B"},
		{"i":4,"k":4,"s":"牙釉质的主要无机成分是______","o":[],"a":"羟基磷灰石","m":"","p":"","d":0,"e":"","f":""},
		{"i":5,"k":5,"s":"简述龋病的四联因素","o":[],"a":"细菌、食物、宿主、时间","m":"","p":"","d":7,"e":"","f":""},
		{"i":6,"k":6,"s":"不定项选择题","o":["甲","乙","丙"],"a":"AC","m":"","p":"","d":0,"e":"","f":""}
	]`
	raw := qv2TestGzip(t, payload, []byte{0x07})
	parsed, err := qv2ParseCustomBank(raw, qv2ImportParseOpts{SourceHint: "fojiao", Filename: "bank.q"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.DetectedFormat != "json" {
		t.Fatalf("format = %q, want json", parsed.DetectedFormat)
	}
	if len(parsed.Questions) != 6 {
		t.Fatalf("questions = %d, want 6 (warnings: %v)", len(parsed.Questions), parsed.Warnings)
	}

	q1 := qv2ImportTestQuestion(t, parsed, "1")
	if q1.QMode != QuizQModeSingle || q1.Answer != "A" {
		t.Fatalf("q1 mode/answer = %d/%q, want 1/A", q1.QMode, q1.Answer)
	}
	if q1.Difficulty != 1 {
		t.Fatalf("q1 difficulty = %d, want 1 (source d=2)", q1.Difficulty)
	}
	if !strings.Contains(q1.Explanation, "易错项：B") {
		t.Fatalf("q1 explanation = %q, want 易错项 appended", q1.Explanation)
	}
	if len(q1.Options) != 3 || q1.Options[0].Key != "A" || q1.Options[2].Text != "38.0℃" {
		t.Fatalf("q1 options = %+v", q1.Options)
	}

	q2 := qv2ImportTestQuestion(t, parsed, "2")
	if q2.QMode != QuizQModeMulti || q2.Answer != "AB" {
		t.Fatalf("q2 mode/answer = %d/%q, want 2/AB", q2.QMode, q2.Answer)
	}
	if q2.Difficulty != 3 {
		t.Fatalf("q2 difficulty = %d, want 3 (source d=5)", q2.Difficulty)
	}

	q3 := qv2ImportTestQuestion(t, parsed, "3")
	if q3.QMode != QuizQModeJudge || q3.Answer != "A" || q3.TypeStr != "判断题" {
		t.Fatalf("q3 = %+v, want judge/A", q3)
	}
	if len(q3.Options) != 2 || q3.Options[0].Text != "对" || q3.Options[1].Text != "错" {
		t.Fatalf("q3 options = %+v", q3.Options)
	}
	if q3.Difficulty != 5 {
		t.Fatalf("q3 difficulty = %d, want 5 (source d=10)", q3.Difficulty)
	}

	q4 := qv2ImportTestQuestion(t, parsed, "4")
	if q4.QMode != QuizQModeSubjective || q4.Answer != "羟基磷灰石" || q4.Difficulty != 0 {
		t.Fatalf("q4 = %+v, want subjective with d=0", q4)
	}

	q5 := qv2ImportTestQuestion(t, parsed, "5")
	if q5.QMode != QuizQModeSubjective || q5.Difficulty != 4 {
		t.Fatalf("q5 mode/difficulty = %d/%d, want 4/4 (source d=7)", q5.QMode, q5.Difficulty)
	}

	q6 := qv2ImportTestQuestion(t, parsed, "6")
	if q6.QMode != QuizQModeMulti || q6.Answer != "AC" {
		t.Fatalf("q6 mode/answer = %d/%q, want 2/AC", q6.QMode, q6.Answer)
	}
}

// TestQV2ImportFojiaoJSON covers the 佛脚 JSON export: Chinese headers, a combined option cell
// with decimal points, and a multi-choice answer with three letters.
//
// TestQV2ImportFojiaoJSON 覆盖佛脚 JSON 导出：中文表头、带小数点的合并选项单元格、三字母多选答案。
func TestQV2ImportFojiaoJSON(t *testing.T) {
	payload := `[
		{"题号":1,"题型":"单选","题干":"正常腋下体温范围","选项":"A.0.5℃ | B.36.3~37.2℃ | C.1℃","答案":"B","难度":2,"易错项":"A","解析":""},
		{"题号":2,"题型":"多选","题干":"以下属于龋病好发部位的是","选项":"A、窝沟\nB、邻面\nC、牙根","答案":"ABC","难度":3,"解析":"三个部位均好发"}
	]`
	parsed, err := qv2ParseCustomBank([]byte(payload), qv2ImportParseOpts{Filename: "佛脚导出.json"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(parsed.Questions) != 2 {
		t.Fatalf("questions = %d, want 2 (warnings: %v)", len(parsed.Questions), parsed.Warnings)
	}
	q1 := qv2ImportTestQuestion(t, parsed, "1")
	if len(q1.Options) != 3 {
		t.Fatalf("q1 options = %+v, want 3", q1.Options)
	}
	if q1.Options[1].Key != "B" || q1.Options[1].Text != "36.3~37.2℃" {
		t.Fatalf("q1 option B = %+v, want the decimal text intact", q1.Options[1])
	}
	if q1.Answer != "B" || q1.Difficulty != 2 {
		t.Fatalf("q1 answer/difficulty = %q/%d, want B/2", q1.Answer, q1.Difficulty)
	}
	if q1.Explanation != "易错项：A" {
		t.Fatalf("q1 explanation = %q, want 易错项：A", q1.Explanation)
	}

	q2 := qv2ImportTestQuestion(t, parsed, "2")
	if q2.QMode != QuizQModeMulti || q2.Answer != "ABC" {
		t.Fatalf("q2 mode/answer = %d/%q, want 2/ABC", q2.QMode, q2.Answer)
	}
	if len(q2.Options) != 3 || q2.Options[2].Text != "牙根" {
		t.Fatalf("q2 options = %+v", q2.Options)
	}
}

// TestQV2ImportYikaobangJSON covers a wrapping object, split 选项A..C columns and an A3 case
// group shared by two questions.
//
// TestQV2ImportYikaobangJSON 覆盖包裹对象、选项A..C 分列，以及两道题共用的 A3 病例题组。
func TestQV2ImportYikaobangJSON(t *testing.T) {
	payload := `{"questions":[
		{"题号":"c1","题型":"A3型题","共用病例号":"case-1","共用病例":"患者男，28岁，右下后牙疼痛3天。","题干":"最可能的诊断是","选项A":"急性牙髓炎","选项B":"慢性牙髓炎","选项C":"根尖周炎","答案":"A","解析":"自发痛提示急性"},
		{"题号":"c2","题型":"A3型题","共用病例号":"case-1","共用病例":"患者男，28岁，右下后牙疼痛3天。","题干":"进一步检查应首选","选项A":"冷诊","选项B":"热诊","选项C":"叩诊","答案":"BC","解析":""}
	]}`
	parsed, err := qv2ParseCustomBank([]byte(payload), qv2ImportParseOpts{Filename: "医考帮.json"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(parsed.Questions) != 2 {
		t.Fatalf("questions = %d, want 2 (warnings: %v)", len(parsed.Questions), parsed.Warnings)
	}
	q1 := qv2ImportTestQuestion(t, parsed, "c1")
	if len(q1.Options) != 3 || q1.Options[0].Text != "急性牙髓炎" || q1.Answer != "A" {
		t.Fatalf("q1 = %+v", q1)
	}
	q2 := qv2ImportTestQuestion(t, parsed, "c2")
	if q2.QMode != QuizQModeMulti || q2.Answer != "BC" {
		t.Fatalf("q2 mode/answer = %d/%q, want 2/BC", q2.QMode, q2.Answer)
	}
	if q1.GroupKey == "" || q1.GroupKey != q2.GroupKey {
		t.Fatalf("group keys = %q/%q, want the same case key", q1.GroupKey, q2.GroupKey)
	}
	if q1.GroupType != "a3" || q1.SharedStem == "" {
		t.Fatalf("q1 group = %q/%q, want a3 with shared stem", q1.GroupType, q1.SharedStem)
	}
	if q1.GroupSeq != q2.GroupSeq {
		t.Fatalf("group seq = %d/%d, want equal", q1.GroupSeq, q2.GroupSeq)
	}
}

// TestQV2ImportXLSX builds a two-sheet workbook in memory and checks smart header detection
// plus per-sheet chapters.
//
// TestQV2ImportXLSX 在内存里构造双 Sheet 工作簿，验证智能表头识别与按 Sheet 分章。
func TestQV2ImportXLSX(t *testing.T) {
	f := excelize.NewFile()
	first := f.GetSheetName(0)
	if err := f.SetSheetName(first, "龋病"); err != nil {
		t.Fatalf("rename sheet: %v", err)
	}
	header := []interface{}{"题号", "题型", "题干", "选项A", "选项B", "答案", "解析"}
	if err := f.SetSheetRow("龋病", "A1", &header); err != nil {
		t.Fatalf("header: %v", err)
	}
	rows := [][]interface{}{
		{"1", "单选", "牙釉质的主要成分", "羟基磷灰石", "蛋白质", "A", "解析一"},
		{"2", "多选", "龋病的四联因素", "细菌", "食物", "AB", ""},
	}
	for i, r := range rows {
		cell := "A" + strconv.Itoa(i+2)
		if err := f.SetSheetRow("龋病", cell, &r); err != nil {
			t.Fatalf("row %d: %v", i, err)
		}
	}
	if _, err := f.NewSheet("牙周病"); err != nil {
		t.Fatalf("new sheet: %v", err)
	}
	if err := f.SetSheetRow("牙周病", "A1", &header); err != nil {
		t.Fatalf("sheet2 header: %v", err)
	}
	row3 := []interface{}{"3", "判断", "牙龈炎一定进展为牙周炎", "对", "错", "B", ""}
	if err := f.SetSheetRow("牙周病", "A2", &row3); err != nil {
		t.Fatalf("sheet2 row: %v", err)
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatalf("write buffer: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	parsed, err := qv2ParseCustomBank(buf.Bytes(), qv2ImportParseOpts{Filename: "题库.xlsx"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.DetectedFormat != "xlsx" {
		t.Fatalf("format = %q, want xlsx", parsed.DetectedFormat)
	}
	if len(parsed.Questions) != 3 {
		t.Fatalf("questions = %d, want 3 (warnings: %v)", len(parsed.Questions), parsed.Warnings)
	}
	q1 := qv2ImportTestQuestion(t, parsed, "1")
	if q1.ChapterName != "龋病" || q1.Stem != "牙釉质的主要成分" {
		t.Fatalf("q1 = %+v, want chapter 龋病", q1)
	}
	if len(q1.Options) != 2 || q1.Options[1].Key != "B" || q1.Options[1].Text != "蛋白质" {
		t.Fatalf("q1 options = %+v", q1.Options)
	}
	q2 := qv2ImportTestQuestion(t, parsed, "2")
	if q2.QMode != QuizQModeMulti || q2.Answer != "AB" {
		t.Fatalf("q2 mode/answer = %d/%q, want 2/AB", q2.QMode, q2.Answer)
	}
	q3 := qv2ImportTestQuestion(t, parsed, "3")
	if q3.ChapterName != "牙周病" || q3.QMode != QuizQModeJudge || q3.Answer != "B" {
		t.Fatalf("q3 = %+v, want judge/B in 牙周病", q3)
	}
}

// TestQV2ImportGBKCSV covers a GBK-encoded CSV exported by WPS/Excel.
//
// TestQV2ImportGBKCSV 覆盖 WPS/Excel 导出的 GBK 编码 CSV。
func TestQV2ImportGBKCSV(t *testing.T) {
	content := "题号,题型,题干,选项,答案,解析\n1,单选,牙周袋的深度测量, \"A.龈缘至袋底|B.釉牙骨质界至袋底\",A,探诊深度\n"
	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(content))
	if err != nil {
		t.Fatalf("encode GBK: %v", err)
	}
	if bytes.HasPrefix(gbk, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("test payload unexpectedly carries a BOM")
	}
	parsed, err := qv2ParseCustomBank(gbk, qv2ImportParseOpts{Filename: "题库.csv"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(parsed.Questions) != 1 {
		t.Fatalf("questions = %d, want 1 (warnings: %v)", len(parsed.Questions), parsed.Warnings)
	}
	q := parsed.Questions[0]
	if q.Stem != "牙周袋的深度测量" {
		t.Fatalf("stem = %q, want the GBK text decoded", q.Stem)
	}
	if len(q.Options) != 2 || q.Options[0].Text != "龈缘至袋底" || q.Options[1].Text != "釉牙骨质界至袋底" {
		t.Fatalf("options = %+v", q.Options)
	}
	if q.Answer != "A" || q.Explanation != "探诊深度" {
		t.Fatalf("answer/explanation = %q/%q", q.Answer, q.Explanation)
	}
}

// TestQV2ImportText covers Markdown headings, checkbox answers, inline options, a 判断题 and a
// subjective question.
//
// TestQV2ImportText 覆盖 Markdown 标题、勾选答案、同行选项、判断题与主观题。
func TestQV2ImportText(t *testing.T) {
	payload := `# 口腔内科学
## 龋病
1. 牙釉质的主要成分是
A. 羟基磷灰石
B. 蛋白质
C. 脂肪
答案：A
解析：牙釉质以羟基磷灰石为主。

2. 以下属于龋病好发部位的是
- [x] 窝沟
- [x] 邻面
- [ ] 牙根
答案：AB

3. 【判断题】龋病是不可逆疾病
答案：对

4. 【名词解释】龋病
答案：牙体硬组织慢性进行性破坏
`
	parsed, err := qv2ParseCustomBank([]byte(payload), qv2ImportParseOpts{Filename: "题库.md"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.DetectedFormat != "txt" {
		t.Fatalf("format = %q, want txt", parsed.DetectedFormat)
	}
	if len(parsed.Questions) != 4 {
		t.Fatalf("questions = %d, want 4 (warnings: %v)", len(parsed.Questions), parsed.Warnings)
	}
	q1 := parsed.Questions[0]
	if q1.SubjectName != "口腔内科学" || q1.ChapterName != "龋病" {
		t.Fatalf("q1 subject/chapter = %q/%q", q1.SubjectName, q1.ChapterName)
	}
	if q1.QMode != QuizQModeSingle || q1.Answer != "A" || len(q1.Options) != 3 {
		t.Fatalf("q1 = %+v, want single/A with 3 options", q1)
	}
	if q1.Explanation != "牙釉质以羟基磷灰石为主。" {
		t.Fatalf("q1 explanation = %q", q1.Explanation)
	}

	q2 := parsed.Questions[1]
	if q2.QMode != QuizQModeMulti || q2.Answer != "AB" {
		t.Fatalf("q2 mode/answer = %d/%q, want 2/AB", q2.QMode, q2.Answer)
	}
	if len(q2.Options) != 3 || q2.Options[2].Text != "牙根" {
		t.Fatalf("q2 options = %+v", q2.Options)
	}

	q3 := parsed.Questions[2]
	if q3.QMode != QuizQModeJudge || q3.Answer != "A" || len(q3.Options) != 2 {
		t.Fatalf("q3 = %+v, want judge/A with the standard pair", q3)
	}
	if q3.Options[0].Text != "对" || q3.Options[1].Text != "错" {
		t.Fatalf("q3 options = %+v", q3.Options)
	}

	q4 := parsed.Questions[3]
	if q4.QMode != QuizQModeSubjective || q4.Answer != "牙体硬组织慢性进行性破坏" {
		t.Fatalf("q4 = %+v, want subjective with the reference answer", q4)
	}
}

// TestQV2ImportLayoutAndSamples covers stripping lead numbers, chunking, re-chunking and the
// per-type preview sampling.
//
// TestQV2ImportLayoutAndSamples 覆盖去题号、分章、重新分章与按题型抽样预览。
func TestQV2ImportLayoutAndSamples(t *testing.T) {
	base := &qv2ParsedCustomBank{
		DetectedFormat: "json",
		SuggestedName:  "原始题库",
		SourceType:     "text",
		Questions:      make([]qv2ParsedQuestion, 0, 120),
	}
	for i := 0; i < 120; i++ {
		q := qv2ParsedQuestion{
			RawID:       "r" + strconv.Itoa(i),
			Stem:        strconv.Itoa(i+1) + ". 题目 " + strconv.Itoa(i+1),
			QMode:       QuizQModeSingle,
			TypeStr:     "单选题",
			Options:     []dto.QuizOptionDTO{{Key: "A", Text: "甲"}, {Key: "B", Text: "乙"}},
			Answer:      "A",
			ChapterName: "",
		}
		if i%40 == 0 {
			q.QMode = QuizQModeMulti
			q.TypeStr = "多选题"
			q.Answer = "AB"
		}
		if i%40 == 1 {
			q.QMode = QuizQModeJudge
			q.TypeStr = "判断题"
			q.Options = []dto.QuizOptionDTO{{Key: "A", Text: "对"}, {Key: "B", Text: "错"}}
			q.Answer = "B"
		}
		base.Questions = append(base.Questions, q)
	}

	out := qv2ApplyParsedBankLayout(base, "新题库", 50, true)
	if out.SuggestedName != "新题库" {
		t.Fatalf("name = %q, want 新题库", out.SuggestedName)
	}
	if out.Questions[0].Stem != "题目 1" {
		t.Fatalf("stem = %q, want the lead number stripped", out.Questions[0].Stem)
	}
	if base.Questions[0].Stem != "1. 题目 1" {
		t.Fatalf("source stem mutated: %q", base.Questions[0].Stem)
	}
	wantChapters := []string{"第1章 (1-50)", "第1章 (1-50)", "第2章 (51-100)", "第3章 (101-120)", "第3章 (101-120)"}
	checkpoints := []int{0, 49, 50, 119, 100}
	for i, at := range checkpoints {
		if got := out.Questions[at].ChapterName; got != wantChapters[i] {
			t.Fatalf("question %d chapter = %q, want %q", at, got, wantChapters[i])
		}
	}

	// Re-laying out with a bigger chunk size must re-chunk, not nest chapters.
	//
	// 用更大的分章大小重新排版必须重新分章，而不是套娃。
	again := qv2ApplyParsedBankLayout(out, "", 100, false)
	if got := again.Questions[0].ChapterName; got != "第1章 (1-100)" {
		t.Fatalf("re-chunk chapter = %q, want 第1章 (1-100)", got)
	}
	if got := again.Questions[119].ChapterName; got != "第2章 (101-120)" {
		t.Fatalf("re-chunk last chapter = %q, want 第2章 (101-120)", got)
	}
	if again.SuggestedName != "新题库" {
		t.Fatalf("empty name reset the bank name: %q", again.SuggestedName)
	}

	counts, samples := qv2BuildImportPreviewSamples(out.Questions, "custom:demo")
	if len(counts) != 3 {
		t.Fatalf("type breakdown = %+v, want 3 rows", counts)
	}
	total := 0
	for _, c := range counts {
		total += c.Count
	}
	if total != 120 {
		t.Fatalf("breakdown total = %d, want 120", total)
	}
	if len(samples) != 6 {
		t.Fatalf("samples = %d, want 2 per type (6)", len(samples))
	}
	for _, s := range samples {
		if !strings.HasPrefix(s.QID, "custom:demo:") {
			t.Fatalf("sample qid = %q, want the bank prefix", s.QID)
		}
		if s.Options == nil {
			t.Fatalf("sample %q has nil options", s.QID)
		}
	}
}

// TestQV2ImportSkipsAndQuota covers skip reasons and the configurable custom-bank quota.
//
// TestQV2ImportSkipsAndQuota 覆盖跳过原因与可配置的自定义题库配额。
func TestQV2ImportSkipsAndQuota(t *testing.T) {
	payload := `[
		{"题号":"1","题干":"","题型":"单选","选项":"A.甲|B.乙","答案":"A"},
		{"题号":"2","题干":"没有答案的题","题型":"单选","选项":"A.甲|B.乙","答案":""},
		{"题号":"3","题干":"答案越界","题型":"单选","选项":"A.甲|B.乙","答案":"D"},
		{"题号":"4","题干":"正常题","题型":"单选","选项":"A.甲|B.乙","答案":"B"}
	]`
	parsed, err := qv2ParseCustomBank([]byte(payload), qv2ImportParseOpts{})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(parsed.Questions) != 1 || parsed.Questions[0].RawID != "4" {
		t.Fatalf("questions = %+v, want only #4", parsed.Questions)
	}
	if parsed.SkippedCount != 3 || parsed.TotalParsed != 4 {
		t.Fatalf("skipped/total = %d/%d, want 3/4", parsed.SkippedCount, parsed.TotalParsed)
	}
	if len(parsed.Warnings) != 3 {
		t.Fatalf("warnings = %v, want 3 reasons", parsed.Warnings)
	}

	if got := (config.BlogConfig{}).EffectiveQuizCustomBankLimit(); got != 50000 {
		t.Fatalf("default limit = %d, want 50000", got)
	}
	negative := -1
	if got := (config.BlogConfig{QuizCustomBankLimit: &negative}).EffectiveQuizCustomBankLimit(); got != 0 {
		t.Fatalf("negative limit = %d, want 0", got)
	}
	explicit := 1200
	if got := (config.BlogConfig{QuizCustomBankLimit: &explicit}).EffectiveQuizCustomBankLimit(); got != 1200 {
		t.Fatalf("explicit limit = %d, want 1200", got)
	}
}

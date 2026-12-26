package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/dto"
)

// TestQuizV2AnnotationsBindingOverlapPatchDeleteAndPrompt covers #6 end to end at the service
// layer: the two anchor tracks stay isolated, overlapping ranges are refused, PATCH/DELETE are
// profile-scoped, and annotations plus the question note reach the AI diagnosis prompt.
//
// TestQuizV2AnnotationsBindingOverlapPatchDeleteAndPrompt 在服务层端到端覆盖 #6：两条锚点轨道保持
// 隔离、重叠区间被拒绝、PATCH/DELETE 按档案隔离，且批注与题目笔记会进入 AI 错因诊断 Prompt。
func TestQuizV2AnnotationsBindingOverlapPatchDeleteAndPrompt(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t, "alpha", "beta")
	ctx := context.Background()

	// A stem annotation tries to spoof anchorKey as the group key; the server must force it to qid.
	// 题干批注试图把 anchorKey 伪造成题组键；服务端必须强制绑定到 qid。
	stem, err := svc.UpsertQuizAnnotation(ctx, "p1", dto.QuizAnnotationUpsertReq{
		AnchorKey: "g-a34", QID: "q5", GroupKey: "g-a34", Field: "stem",
		Line: 0, StartRune: 0, EndRune: 2, Quote: "该患", Tail: "者", Color: "n1", Note: "题干划词笔记",
	})
	if err != nil {
		t.Fatalf("upsert stem annotation: %v", err)
	}
	if stem.AnchorKey != "q5" {
		t.Fatalf("stem anchorKey = %q, want q5 (must not bind to groupKey)", stem.AnchorKey)
	}

	// A case annotation tries to spoof anchorKey as the qid; the server must force it to groupKey.
	// 共用病例批注试图把 anchorKey 伪造成 qid；服务端必须强制绑定到 groupKey。
	caseAnn, err := svc.UpsertQuizAnnotation(ctx, "p1", dto.QuizAnnotationUpsertReq{
		AnchorKey: "q5", QID: "q5", GroupKey: "g-a34", Field: "case",
		Line: 0, StartRune: 0, EndRune: 2, Quote: "患者", Tail: "男", Color: "n2", Note: "病例划词笔记",
	})
	if err != nil {
		t.Fatalf("upsert case annotation: %v", err)
	}
	if caseAnn.AnchorKey != "g-a34" {
		t.Fatalf("case anchorKey = %q, want g-a34 (must bind to groupKey)", caseAnn.AnchorKey)
	}

	// Overlapping range on the same anchor/field/line is refused with the exact message.
	// 同一锚点/字段/行上的重叠区间会以精确消息被拒绝。
	_, err = svc.UpsertQuizAnnotation(ctx, "p1", dto.QuizAnnotationUpsertReq{
		QID: "q5", GroupKey: "g-a34", Field: "stem",
		Line: 0, StartRune: 1, EndRune: 3, Quote: "患者", Note: "重叠",
	})
	if !errors.Is(err, ErrQuizAnnotationOverlap) {
		t.Fatalf("overlap error = %v, want ErrQuizAnnotationOverlap", err)
	}
	if err.Error() != "该文本范围已存在高亮，不支持重叠划词" {
		t.Fatalf("overlap message = %q", err.Error())
	}

	// An adjacent range (end == existing start) is not an overlap and must succeed.
	// 相邻区间（end == 已有 start）不算重叠，必须成功。
	adjacent, err := svc.UpsertQuizAnnotation(ctx, "p1", dto.QuizAnnotationUpsertReq{
		QID: "q5", GroupKey: "g-a34", Field: "stem",
		Line: 0, StartRune: 2, EndRune: 4, Quote: "最可", Note: "相邻",
	})
	if err != nil {
		t.Fatalf("adjacent annotation must be allowed: %v", err)
	}
	if err := svc.DeleteQuizAnnotation(ctx, "p1", adjacent.ID); err != nil {
		t.Fatalf("delete adjacent annotation: %v", err)
	}

	// Track isolation in reads: q5 returns only stem marks, g-a34 returns only case marks, and
	// asking for both merges them into one Items array.
	// 读取时的轨道隔离：q5 只返回题干标记，g-a34 只返回病例标记，同时请求两者会合并进一个 Items 数组。
	byQID, err := svc.ListQuizAnnotations(ctx, "p1", []string{"q5"})
	if err != nil {
		t.Fatalf("list by qid: %v", err)
	}
	if byQID.AnchorKey != "q5" || len(byQID.Items) != 1 || byQID.Items[0].ID != stem.ID {
		t.Fatalf("list by qid = %+v", byQID)
	}
	byGroup, err := svc.ListQuizAnnotations(ctx, "p1", []string{"g-a34"})
	if err != nil {
		t.Fatalf("list by group: %v", err)
	}
	if byGroup.AnchorKey != "g-a34" || len(byGroup.Items) != 1 || byGroup.Items[0].ID != caseAnn.ID {
		t.Fatalf("list by group = %+v", byGroup)
	}
	both, err := svc.ListQuizAnnotations(ctx, "p1", []string{"q5", "g-a34"})
	if err != nil {
		t.Fatalf("list both: %v", err)
	}
	if both.AnchorKey != "" || len(both.Items) != 2 {
		t.Fatalf("list both = %+v", both)
	}

	// PATCH updates color and/or note and returns the fresh DTO.
	// PATCH 更新 color 与/或 note 并返回最新 DTO。
	newColor, newNote := "n3", "更新后的病例笔记"
	patched, err := svc.PatchQuizAnnotation(ctx, "p1", caseAnn.ID, &newColor, &newNote)
	if err != nil {
		t.Fatalf("patch annotation: %v", err)
	}
	if patched.Color != newColor || patched.Note != newNote || patched.UpdatedAt < caseAnn.UpdatedAt {
		t.Fatalf("patched = %+v", patched)
	}

	// Another profile cannot read, patch or delete p1's annotations.
	// 另一个档案无法读取、修改或删除 p1 的批注。
	if resp, err := svc.ListQuizAnnotations(ctx, "p2", []string{"q5", "g-a34"}); err != nil || len(resp.Items) != 0 {
		t.Fatalf("p2 must see no annotations: resp=%+v err=%v", resp, err)
	}
	if _, err := svc.PatchQuizAnnotation(ctx, "p2", caseAnn.ID, &newColor, nil); !errors.Is(err, ErrQuizAnnotationNotFound) {
		t.Fatalf("p2 patch error = %v, want ErrQuizAnnotationNotFound", err)
	}
	if err := svc.DeleteQuizAnnotation(ctx, "p2", caseAnn.ID); err != nil {
		t.Fatalf("p2 delete must be idempotent: %v", err)
	}
	if resp, err := svc.ListQuizAnnotations(ctx, "p1", []string{"g-a34"}); err != nil || len(resp.Items) != 1 {
		t.Fatalf("p1 annotation was deleted by p2: resp=%+v err=%v", resp, err)
	}

	// The annotations and quiz_user_state.note_text must reach the diagnosis prompt.
	// 批注与 quiz_user_state.note_text 必须进入错因诊断 Prompt。
	if _, err := svc.SubmitAnswer(ctx, "p1", dto.QuizAnswerReq{
		QID: "q5", Choice: "C", ElapsedMs: 4200,
	}); err != nil {
		t.Fatalf("submit answer: %v", err)
	}
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	if _, err := db.Exec(`UPDATE quiz_user_state SET note_text = ? WHERE profile_id = ? AND qid = ?`,
		"题目总笔记", "p1", "q5"); err != nil {
		t.Fatalf("set note_text: %v", err)
	}
	q, err := svc.GetQuestionByIDForProfile(ctx, "p1", "q5")
	if err != nil {
		t.Fatalf("load q5: %v", err)
	}
	att, err := svc.qv2LoadDiagnosisAttempt(ctx, "p1", "q5", "")
	if err != nil || att == nil {
		t.Fatalf("load attempt: att=%+v err=%v", att, err)
	}
	ev := svc.qv2DiagnosisEvidenceOf(ctx, "p1", q, att)
	prompt := svc.qv2BuildAIDiagnosisPrompt(ctx, "p1", q, att, ev)
	for _, want := range []string{
		"【用户划词标记与笔记】", "题干划词笔记", "更新后的病例笔记", "题目总笔记", "该患", "患者",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("diagnosis prompt missing %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "无可用过程事实") {
		t.Fatalf("diagnosis prompt must not fall back to empty facts:\n%s", prompt)
	}

	// DELETE removes the row scoped by (id, profile_id).
	// DELETE 按 (id, profile_id) 删除该行。
	if err := svc.DeleteQuizAnnotation(ctx, "p1", caseAnn.ID); err != nil {
		t.Fatalf("delete annotation: %v", err)
	}
	if resp, err := svc.ListQuizAnnotations(ctx, "p1", []string{"g-a34"}); err != nil || len(resp.Items) != 0 {
		t.Fatalf("deleted annotation still listed: resp=%+v err=%v", resp, err)
	}
}

// TestQuizV2DiagnosisEvidenceNoExclusionAndRetractedFiltered pins #5.5: a first or second wrong
// answer with no [×] elimination still produces objective process facts (never the empty-facts
// fallback), and retracted review rows are excluded from attempt loading, history and statistics.
//
// TestQuizV2DiagnosisEvidenceNoExclusionAndRetractedFiltered 钉住 #5.5：第 1/2 次做错且没有 [×]
// 排除时仍产出客观过程事实（绝不落入无事实兜底），且被撤回的复习行会从作答加载、历史与统计中排除。
func TestQuizV2DiagnosisEvidenceNoExclusionAndRetractedFiltered(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()
	now := time.Now().Unix()

	q5, err := svc.GetQuestionByID(ctx, "q5")
	if err != nil {
		t.Fatalf("load q5: %v", err)
	}
	qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
		QID: "q5", At: now - 300, Grade: GradeAgain, UserChoice: "A", ElapsedMs: 3000, AttemptID: "att-1",
	})
	qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
		QID: "q5", At: now - 200, Grade: GradeAgain, UserChoice: "C", ElapsedMs: 5000, AttemptID: "att-2",
	})
	qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
		QID: "q5", At: now - 100, Grade: GradeAgain, UserChoice: "C", ElapsedMs: 9000, AttemptID: "att-ret",
	})
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	if _, err := db.Exec(`UPDATE quiz_review_log SET retracted = 1
	                         WHERE profile_id = ? AND qid = ? AND attempt_id = ?`,
		"p1", "q5", "att-ret"); err != nil {
		t.Fatalf("mark retracted: %v", err)
	}

	// The newest retracted row must not be loaded as the attempt to diagnose.
	// 最新的一条被撤回行绝不能被加载为待诊断作答。
	att, err := svc.qv2LoadDiagnosisAttempt(ctx, "p1", "q5", "")
	if err != nil || att == nil {
		t.Fatalf("load attempt: att=%+v err=%v", att, err)
	}
	if att.AttemptID != "att-2" || att.UserChoice != "C" {
		t.Fatalf("loaded attempt = %+v, want att-2/C (retracted row must be skipped)", att)
	}

	ev := svc.qv2DiagnosisEvidenceOf(ctx, "p1", q5, att)
	if len(ev.Features) == 0 {
		t.Fatal("second wrong answer without [×] must still produce process facts")
	}
	for _, want := range []string{
		"该题累计作答 2 次", "第1次耗时 3.0 秒选 A(错)", "本次(第2次)耗时 5.0 秒选 C(错)",
		"未执行选项[×]排除操作",
	} {
		if !qv2HasFeature(ev.Features, want) {
			t.Fatalf("features missing %q: %+v", want, ev.Features)
		}
	}
	if qv2HasFeature(ev.Features, "累计作答 3 次") || qv2HasFeature(ev.Features, "9.0 秒") {
		t.Fatalf("retracted row leaked into process facts: %+v", ev.Features)
	}
	prompt := svc.qv2BuildAIDiagnosisPrompt(ctx, "p1", q5, att, ev)
	if strings.Contains(prompt, "无可用过程事实") {
		t.Fatalf("prompt degraded to the empty-facts fallback:\n%s", prompt)
	}
	for _, want := range []string{"【过程事实】", "该题累计作答 2 次", "未执行选项[×]排除操作"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}

	// Statistics also exclude the retracted row.
	// 统计同样排除被撤回行。
	total, wrong, same, err := svc.qv2DiagnosisChoiceHistory(ctx, "p1", "q5", "C")
	if err != nil {
		t.Fatalf("choice history: %v", err)
	}
	if total != 2 || wrong != 2 || same != 1 {
		t.Fatalf("choice history = total=%d wrong=%d same=%d, want 2/2/1", total, wrong, same)
	}
	tau, err := svc.qv2PlainTextTauHistory(ctx, "p1")
	if err != nil {
		t.Fatalf("tau history: %v", err)
	}
	if len(tau) != 2 {
		t.Fatalf("tau history len = %d, want 2 (retracted row excluded)", len(tau))
	}

	// A first wrong answer (total == 1) with no exclusion must also be non-empty.
	// 第 1 次做错（累计 1 次）且无排除时同样必须非空。
	q6, err := svc.GetQuestionByID(ctx, "q6")
	if err != nil {
		t.Fatalf("load q6: %v", err)
	}
	qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
		QID: "q6", At: now - 50, Grade: GradeAgain, UserChoice: "A", ElapsedMs: 2500, AttemptID: "att-q6-1",
	})
	firstAtt, err := svc.qv2LoadDiagnosisAttempt(ctx, "p1", "q6", "")
	if err != nil || firstAtt == nil {
		t.Fatalf("load q6 attempt: att=%+v err=%v", firstAtt, err)
	}
	firstEv := svc.qv2DiagnosisEvidenceOf(ctx, "p1", q6, firstAtt)
	if len(firstEv.Features) == 0 {
		t.Fatal("first wrong answer without [×] must produce process facts")
	}
	for _, want := range []string{"该题累计作答 1 次", "本次(第1次)耗时 2.5 秒选 A(错)", "未执行选项[×]排除操作"} {
		if !qv2HasFeature(firstEv.Features, want) {
			t.Fatalf("first-attempt features missing %q: %+v", want, firstEv.Features)
		}
	}
	firstPrompt := svc.qv2BuildAIDiagnosisPrompt(ctx, "p1", q6, firstAtt, firstEv)
	if strings.Contains(firstPrompt, "无可用过程事实") {
		t.Fatalf("first-attempt prompt degraded to empty facts:\n%s", firstPrompt)
	}
}

// qv2AnnotationSSEServer serves a scripted OpenAI-compatible SSE stream.
//
// qv2AnnotationSSEServer 提供脚本化的 OpenAI 兼容 SSE 流。
func qv2AnnotationSSEServer(t *testing.T, chunks []map[string]any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, delta := range chunks {
			b, _ := json.Marshal(map[string]any{
				"choices": []any{map[string]any{"delta": delta}},
			})
			_, _ = io.WriteString(w, "data: "+string(b)+"\n\n")
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestQuizV2ThinkStrippingAcrossChunksAndStreams pins #5.6: <think> and <|thought|> blocks split
// across stream chunks are stripped from deltas and stored content, and raw reasoning_content is
// never forwarded as diagnosis text.
//
// TestQuizV2ThinkStrippingAcrossChunksAndStreams 钉住 #5.6：跨分片切开的 <think> 与 <|thought|>
// 块会从增量与落库正文中剥离，且原始 reasoning_content 绝不会作为诊断正文转发。
func TestQuizV2ThinkStrippingAcrossChunksAndStreams(t *testing.T) {
	// Direct filter check with tags split across chunks.
	// 直接验证跨分片切开的标签过滤器。
	var filtered strings.Builder
	filter := newQv2ThinkStreamFilter(func(s string) { filtered.WriteString(s) })
	for _, chunk := range []string{
		"<thi", "nk>English scratchpad", "</th", "ink>### 出题人和教材在考什么\n",
		"<|thou", "ght|>hidden reason<|/thought|>", "纯净中文诊断",
	} {
		filter.Feed(chunk)
	}
	filter.Flush()
	const wantFiltered = "### 出题人和教材在考什么\n纯净中文诊断"
	if filtered.String() != wantFiltered {
		t.Fatalf("filtered stream = %q, want %q", filtered.String(), wantFiltered)
	}
	if got := qv2StripThinkingBlocks("前<think>secret</think>后<|thought|>hidden<|/thought|>"); got != "前后" {
		t.Fatalf("strip complete blocks = %q, want 前后", got)
	}

	env := qv2NewTestEnv(t)
	svc := env.service(t)
	ctx := context.Background()
	now := time.Now().Unix()
	qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
		QID: "q5", At: now, Grade: GradeAgain, UserChoice: "C", ElapsedMs: 4200, AttemptID: "att-stream",
	})

	srv := qv2AnnotationSSEServer(t, []map[string]any{
		{"reasoning_content": "English internal reasoning"},
		{"content": "<thi"},
		{"content": "nk>secret english</th"},
		{"content": "ink>### 你这次可能卡在哪\n"},
		{"content": "<|thought|>hidden<|/thought|>"},
		{"content": "推测混淆点在 {{OPT:B}} 与 {{OPT:C}} 之间。"},
	})
	routes := []AskRoute{{
		Name: "think-mock", BaseURL: srv.URL, APIKey: "sk-test", Model: "deepseek-chat", Timeout: 5 * time.Second,
	}}

	var delta strings.Builder
	var rawReasonLeaked bool
	resp, err := svc.StreamQuestionAIDiagnosis(ctx, routes, "p1", dto.QuizAIDiagnosisReq{
		QID: "q5", AttemptID: "att-stream",
	}, func(ev QuizAIExplainEvent) {
		switch ev.Type {
		case "delta":
			delta.WriteString(ev.Text)
		case "thinking":
			if strings.Contains(ev.Text, "English internal reasoning") {
				rawReasonLeaked = true
			}
		}
	})
	if err != nil {
		t.Fatalf("stream diagnosis: %v", err)
	}
	const wantContent = "### 你这次可能卡在哪\n推测混淆点在 {{OPT:B}} 与 {{OPT:C}} 之间。"
	if resp.Content != wantContent {
		t.Fatalf("diagnosis content = %q, want %q", resp.Content, wantContent)
	}
	if delta.String() != wantContent {
		t.Fatalf("streamed deltas = %q, want %q", delta.String(), wantContent)
	}
	if rawReasonLeaked {
		t.Fatal("raw reasoning_content leaked into a thinking event")
	}
	for _, forbidden := range []string{"secret english", "hidden", "<think>", "<|thought|>", "English internal reasoning"} {
		if strings.Contains(delta.String(), forbidden) || strings.Contains(resp.Content, forbidden) {
			t.Fatalf("forbidden %q leaked into diagnosis output: delta=%q content=%q",
				forbidden, delta.String(), resp.Content)
		}
	}
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	var stored string
	if err := db.QueryRow(`SELECT content FROM quiz_question_ai_diagnosis
	                        WHERE profile_id = ? AND qid = ? AND attempt_id = ?`,
		"p1", "q5", "att-stream").Scan(&stored); err != nil {
		t.Fatalf("load stored diagnosis: %v", err)
	}
	if stored != wantContent {
		t.Fatalf("stored diagnosis = %q, want %q", stored, wantContent)
	}
	if !strings.Contains(qv2AIDiagnosisSystem, "Simplified Chinese") {
		t.Fatal("diagnosis system prompt must ask for English thinking and Simplified Chinese output")
	}
	for _, want := range []string{
		"{{OPT:A}}",
		"### 为什么选 {{OPT:C}} 而不是 {{OPT:X}}",
		"### 为什么稳选 {{OPT:C}}（排除易混项）",
		"### 核心采分点与作答逻辑",
		"### 出题人和教材在考什么",
		"### 你这次可能卡在哪",
		"### 下次怎么一眼避坑",
		"<user_stuck_point>",
		"1.",
	} {
		if !strings.Contains(qv2AIDiagnosisSystem, want) {
			t.Fatalf("diagnosis system prompt missing %q", want)
		}
	}
	for _, forbidden := range []string{"若实际为手滑误触可忽略此行为推论", "### 一、过程事实", "### 四、其余选项"} {
		if strings.Contains(qv2AIDiagnosisSystem, forbidden) {
			t.Fatalf("diagnosis system prompt still carries old boilerplate %q", forbidden)
		}
	}
	for _, want := range []string{
		"Simplified Chinese",
		"### 为什么选 X（排除易混项）",
		"### 核心采分点与作答逻辑",
		"### 出题人和教材在考什么",
		"### 常见误区与避坑抓手",
		"1.",
	} {
		if !strings.Contains(qv2AIExplainStage1System, want) {
			t.Fatalf("explain stage1 system prompt missing %q", want)
		}
	}
	for _, want := range []string{"<audit>", "<final>", "Simplified Chinese", "###", "1."} {
		if !strings.Contains(qv2AIExplainVerifyPrompt, want) {
			t.Fatalf("explain verify prompt missing %q", want)
		}
	}

	// The shared explanation stream uses the same filter.
	// 共享讲解流使用同一过滤器。
	explainSrv := qv2AnnotationSSEServer(t, []map[string]any{
		{"content": "<think>scratch</think>### 为什么选 A（排除易混项）\n"},
		{"content": "纯净讲解正文"},
	})
	explainRoutes := []AskRoute{{
		Name: "explain-think-mock", BaseURL: explainSrv.URL, APIKey: "sk-test", Model: "deepseek-chat", Timeout: 5 * time.Second,
	}}
	q := &dto.QuizQuestionDTO{
		QID: "q1", TypeStr: "单选题", Stem: "牙冠最外层的组织是？",
		Options: []dto.QuizOptionDTO{{Key: "A", Text: "牙釉质"}, {Key: "B", Text: "牙本质"}},
		Answer:  "A", Explanation: "牙釉质覆盖牙冠表面。",
	}
	var explainDelta strings.Builder
	explainContent, _, _, err := GenerateQuestionAIExplainStream(ctx, explainRoutes, q, false, func(ev QuizAIExplainEvent) {
		if ev.Type == "delta" {
			explainDelta.WriteString(ev.Text)
		}
	})
	if err != nil {
		t.Fatalf("generate explain stream: %v", err)
	}
	const wantExplain = "### 为什么选 A（排除易混项）\n纯净讲解正文"
	if explainContent != wantExplain || explainDelta.String() != wantExplain {
		t.Fatalf("explain content=%q delta=%q, want %q", explainContent, explainDelta.String(), wantExplain)
	}
}

// TestQuizV2DiagnosisExplainLabelAndNilCanonicalize pins two Wave 2a fixes: an annotation on the
// explanation track is labelled 「解析」 (not 「题干」), and canonicalizing with a nil question is
// a safe no-op instead of a panic.
//
// TestQuizV2DiagnosisExplainLabelAndNilCanonicalize 钉住 Wave 2a 的两处修复：解析轨道的批注标为
// 「解析」（而不是「题干」），且题目为 nil 时占位符规范化安全返回而不 panic。
func TestQuizV2DiagnosisExplainLabelAndNilCanonicalize(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t, "alpha")
	ctx := context.Background()

	if _, err := svc.UpsertQuizAnnotation(ctx, "p1", dto.QuizAnnotationUpsertReq{
		QID: "q5", GroupKey: "g-a34", Field: "explain",
		Line: 0, StartRune: 0, EndRune: 2, Quote: "结合", Tail: "影像", Color: "n1", Note: "解析笔记",
	}); err != nil {
		t.Fatalf("upsert explain annotation: %v", err)
	}
	q, err := svc.GetQuestionByIDForProfile(ctx, "p1", "q5")
	if err != nil {
		t.Fatalf("load q5: %v", err)
	}
	userCtx := svc.qv2LoadDiagnosisUserContext(ctx, "p1", q)
	if !strings.Contains(userCtx, "[解析] 高亮「结合」") || !strings.Contains(userCtx, "解析笔记") {
		t.Fatalf("explain annotation must be labelled 解析: %q", userCtx)
	}
	if strings.Contains(userCtx, "[题干] 高亮「结合」") {
		t.Fatalf("explain annotation was mislabelled as 题干: %q", userCtx)
	}

	if got := qv2CanonicalizeDiagnosisOptRefs("选 C 不选 A", nil); got != "选 C 不选 A" {
		t.Fatalf("nil question canonicalize = %q, want original text", got)
	}
	if got := qv2CanonicalizeDiagnosisOptRefs("", nil); got != "" {
		t.Fatalf("nil question empty canonicalize = %q, want empty", got)
	}
}

// TestQuizV2DiagnosisAttemptFiltersNonAnswerAndFlashback pins the review-log filters: retracted
// rows and non-answer sources (adjust/retract/undo_learned) never become the attempt to diagnose
// nor enter history/statistics, and flashback rows are excluded only when attemptID is empty.
//
// TestQuizV2DiagnosisAttemptFiltersNonAnswerAndFlashback 钉住复习日志过滤：被撤回行与非作答来源
// （adjust/retract/undo_learned）绝不成为待诊断作答，也不进入历史/统计；仅当 attemptID 为空时才过滤回闪行。
func TestQuizV2DiagnosisAttemptFiltersNonAnswerAndFlashback(t *testing.T) {
	env := qv2NewTestEnv(t)
	svc := env.service(t, "alpha")
	ctx := context.Background()
	now := time.Now().Unix()

	qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
		QID: "q5", At: now - 500, Grade: GradeAgain, UserChoice: "A", ElapsedMs: 3000, AttemptID: "att-answer-1",
	})
	qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
		QID: "q5", At: now - 400, Grade: GradeAgain, UserChoice: "C", ElapsedMs: 5000, AttemptID: "att-adjust",
	})
	qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
		QID: "q5", At: now - 300, Grade: GradeAgain, UserChoice: "C", ElapsedMs: 5000, AttemptID: "att-retract",
	})
	qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
		QID: "q5", At: now - 200, Grade: GradeAgain, UserChoice: "C", ElapsedMs: 5000, AttemptID: "att-undo",
	})
	qv2SeedReviewLog(t, svc, "p1", qv2SeedLogRow{
		QID: "q5", At: now - 100, Grade: GradeAgain, UserChoice: "C", ElapsedMs: 5000, AttemptID: "att-flash", IsFlashback: true,
	})
	db, err := svc.writeDB()
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	for attemptID, source := range map[string]string{
		"att-adjust":  "adjust",
		"att-retract": "retract",
		"att-undo":    "undo_learned",
	} {
		if _, err := db.Exec(`UPDATE quiz_review_log SET source = ? WHERE profile_id = ? AND qid = ? AND attempt_id = ?`,
			source, "p1", "q5", attemptID); err != nil {
			t.Fatalf("set source %s: %v", source, err)
		}
	}

	// Empty attemptID: newest non-flashback answer row wins; flashback and non-answer sources are skipped.
	att, err := svc.qv2LoadDiagnosisAttempt(ctx, "p1", "q5", "")
	if err != nil || att == nil {
		t.Fatalf("load attempt: att=%+v err=%v", att, err)
	}
	if att.AttemptID != "att-answer-1" || att.UserChoice != "A" {
		t.Fatalf("loaded attempt = %+v, want att-answer-1/A", att)
	}
	// Explicit attemptID may target a flashback row, but still rejects non-answer sources.
	flash, err := svc.qv2LoadDiagnosisAttempt(ctx, "p1", "q5", "att-flash")
	if err != nil || flash == nil || flash.AttemptID != "att-flash" {
		t.Fatalf("explicit flashback attempt = %+v err=%v, want att-flash", flash, err)
	}
	for _, skipped := range []string{"att-adjust", "att-retract", "att-undo"} {
		if got, err := svc.qv2LoadDiagnosisAttempt(ctx, "p1", "q5", skipped); err != nil || got != nil {
			t.Fatalf("non-answer source %s must be skipped: got=%+v err=%v", skipped, got, err)
		}
	}

	history, err := svc.qv2DiagnosisAttemptHistory(ctx, "p1", "q5")
	if err != nil {
		t.Fatalf("attempt history: %v", err)
	}
	if len(history) != 1 || history[0].AttemptID != "att-answer-1" {
		t.Fatalf("history = %+v, want only att-answer-1", history)
	}
	tau, err := svc.qv2PlainTextTauHistory(ctx, "p1")
	if err != nil {
		t.Fatalf("tau history: %v", err)
	}
	if len(tau) != 1 {
		t.Fatalf("tau history len = %d, want 1 (non-answer sources excluded)", len(tau))
	}
}

package service

// Quiz v2: the shared AI explanation of a question.
//
// This engine deliberately does not recall notes. A question's explanation is a property of the
// question, and the only sources it is allowed to lean on are the question itself, its given
// answer and its original explanation. Retrieval would add a second, unrelated failure mode to a
// feature whose whole point is that the answer is already known.
//
// Two stages:
//
//   Stage 1  attributes the given answer to a few closed facts, then writes a draft.
//   Stage 2  audits the draft sentence by sentence against those facts, deletes anything that
//            conflicts with the given answer, and emits the clean text inside <final>.
//
// 刷题 v2：题目的共享 AI 讲解。
//
// 这个引擎刻意不做笔记召回。一道题的讲解属于题目本身，它唯一允许依赖的来源是题面、给定答案与原解析。
// 检索只会给一个「答案已经确定」的功能再加一条无关的失败路径。
//
// 两段式：
//
//   第一段  把给定答案归因到少数几个封闭事实上，然后写初稿。
//   第二段  逐句对照这些事实审校初稿，删掉一切与给定答案冲突的内容，并把纯净正文放进 <final>。

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/haierkeys/fast-note-sync-service/internal/dto"
)

// Token budgets and temperatures. Stage 1 is allowed to think out loud, so it gets a slightly
// warmer temperature; stage 2 only judges, so it stays nearly deterministic.
//
// Token 预算与温度。第一段允许展开推理，因此温度略高；第二段只做审校，因此几乎确定。
const (
	qv2AIExplainStage1Tokens = 4096
	qv2AIExplainStage2Tokens = 6144
	qv2AIExplainStage1Temp   = 0.15
	qv2AIExplainStage2Temp   = 0.05
)

// qv2AIExplainStage1System is the drafting contract. Every rule exists because a model left to
// itself will happily "correct" a given answer it disagrees with, which is the one failure this
// feature cannot afford.
//
// qv2AIExplainStage1System 是初稿契约。每一条规则都有理由：放任不管时，模型会热心地「纠正」它并不同意的
// 给定答案，而这正是这个功能唯一不能承受的失败。
const qv2AIExplainStage1System = `你是口腔医学考试题的资深讲题老师。你的讲解必须能回溯到题目给出的正确答案，任何情况下都不得与给定答案冲突。

规则：
1. 【答案优先】所有讲解必须能回溯到【给定正确答案】。你可以调用自身医学知识解释答案，但一旦自身知识与给定答案冲突，无条件以给定答案为准，并显式写明「根据题目给定答案」。
2. 【先归因再讲解】必须先做「答案归因」再生成讲解：在「### 一、答案归因」中用紧凑条目列出最小事实锚点（1–3 条）、给定答案对应哪条锚点，以及【题目原解析】提供了什么推理线索（反向切分考点，收敛在封闭锚点上）。
3. 【原解析是推理种子】把【题目原解析】当作推理种子而不是复述文本：先判断原解析的推理完整度——若已覆盖关键步骤，讲解聚焦每一步为什么成立；若原解析空缺或存在逻辑跳跃，必须用「> 【给定解答未覆盖的中间步骤，以下为模型推断】」块显式隔离推断内容。
4. 【区分确定性层级】明确标明哪些是【题目直接给出】（题干/给定答案/原解析），哪些是【模型补充的背景关联】（辅助理解的医学机制或鉴别点），严禁无依据臆测。
5. 【固定结构】按以下顺序输出 Markdown：
   ### 一、答案归因
   ### 二、核心解题思路
   ### 三、选项逐项辨析（主观题改为「### 三、答题要点拆解」）
   ### 四、易混点提示
不要寒暄、不要复述整道题、不要输出与题目无关的内容。`

// qv2AIExplainVerifyPrompt turns the model into an auditor of its own draft. The <audit> block is
// discarded; only <final> reaches a reader.
//
// qv2AIExplainVerifyPrompt 让模型成为自己初稿的审校者。<audit> 块会被丢弃，只有 <final> 会到达读者。
const qv2AIExplainVerifyPrompt = `你是严格的医学命题审校者。请审校上一轮给出的讲解初稿。

步骤：
1. 在 <audit>...</audit> 中用极简编号核对初稿关键句（不必抄录整句原文，控制在 300 字以内），逐条标注为：
   A.[有答案依据] —— 能直接回溯到题干、给定答案或原解析；
   B.[来自自身知识且不与答案冲突] —— 模型补充的背景关联，且与给定答案一致；
   C.[与答案冲突或无依据的推测] —— 与给定答案矛盾，或没有任何依据（注明需删改处）。
2. 在 <final>...</final> 中输出最终面向考生的纯净 Markdown 讲解：
   - 直接删除所有 C 类句子；
   - 修正任何与给定答案冲突之处；
   - 保留「答案归因、确定性层级区分、缺失步骤模型推断标注」的结构；
   - 严禁把 <audit> 内容或 A/B/C 审校标签泄漏到 <final> 中；
   - 不要寒暄，不要提及审校过程。

只输出 <audit> 与 <final> 两个块。`

// buildQuestionAIExplainPrompt renders one question as the single user message both stages see.
// Options come from the question, falling back to the group's shared set: a B1 shared-option
// question carries them on the group, while an A3/A4 question carries its own.
//
// buildQuestionAIExplainPrompt 把一道题渲染成两段共用的唯一 user 消息。选项优先取题目自身的，
// 缺失时回退到题组的共用选项：B1 共用选项题把选项放在题组上，而 A3/A4 题目自带选项。
func buildQuestionAIExplainPrompt(q *dto.QuizQuestionDTO) string {
	if q == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "题型：%s\n", qv2FirstNonEmpty(strings.TrimSpace(q.TypeStr), "未标注"))
	if q.Group != nil {
		if stem := strings.TrimSpace(q.Group.SharedStem); stem != "" {
			fmt.Fprintf(&b, "共用病例：%s\n", stem)
		}
	}
	fmt.Fprintf(&b, "题干：%s\n", strings.TrimSpace(q.Stem))

	options := q.Options
	if len(options) == 0 && q.Group != nil {
		options = q.Group.SharedOptions
	}
	if len(options) == 0 {
		b.WriteString("选项：（主观题，无选项）\n")
	} else {
		b.WriteString("选项：\n")
		for _, o := range options {
			fmt.Fprintf(&b, "%s. %s\n", o.Key, o.Text)
		}
	}

	fmt.Fprintf(&b, "【给定正确答案】%s\n", qv2FirstNonEmpty(strings.TrimSpace(q.Answer), "（未提供）"))
	explanation := strings.TrimSpace(q.Explanation)
	if explanation == "" {
		explanation = "（无原解析）"
	}
	fmt.Fprintf(&b, "【题目原解析】%s\n", explanation)
	if restore := strings.TrimSpace(q.RestoreText); restore != "" {
		fmt.Fprintf(&b, "考点还原：%s\n", restore)
	}
	return b.String()
}

// extractVerifiedExplain pulls the clean text out of a stage-2 reply. Anything outside <final> is
// dropped, and a residual <audit> block inside it is removed as well: a leaked audit trail is
// worse than no verification at all, because it shows the reader the machinery instead of the
// lesson.
//
// extractVerifiedExplain 从第二段回复中取出纯净正文。final 之外的一切都被丢弃，final 内部残留的
// <audit> 块也会被移除：泄漏的审校记录比没有自验证更糟，因为它给读者看的是机器而不是讲解。
func extractVerifiedExplain(raw string) (finalText string, ok bool) {
	text := raw
	if start := strings.Index(text, "<final>"); start >= 0 {
		text = text[start+len("<final>"):]
		if end := strings.Index(text, "</final>"); end >= 0 {
			text = text[:end]
		}
	} else {
		return "", false
	}
	text = qv2StripTaggedBlock(text, "audit")
	text = strings.ReplaceAll(text, "<final>", "")
	text = strings.ReplaceAll(text, "</final>", "")
	text = strings.TrimSpace(text)
	if text == "" {
		return "", false
	}
	return text, true
}

// qv2StripTaggedBlock removes every <tag>...</tag> block, including an unterminated trailing one.
//
// qv2StripTaggedBlock 删除每一个 <tag>...</tag> 块，包括末尾未闭合的那一个。
func qv2StripTaggedBlock(text, tag string) string {
	open, close := "<"+tag+">", "</"+tag+">"
	for {
		start := strings.Index(text, open)
		if start < 0 {
			return text
		}
		rest := text[start:]
		end := strings.Index(rest, close)
		if end < 0 {
			return text[:start]
		}
		text = text[:start] + rest[end+len(close):]
	}
}

// QuizAIExplainEvent is one Server-Sent Event frame emitted while generating a question's AI
// explanation.
//
// QuizAIExplainEvent 是生成题目 AI 讲解期间发出的一帧 SSE 事件。
type QuizAIExplainEvent struct {
	Type    string                         `json:"type"`
	Icon    string                         `json:"icon,omitempty"`
	Stage   string                         `json:"stage,omitempty"`
	Text    string                         `json:"text,omitempty"`
	Resp    *dto.QuizQuestionAIExplainResp `json:"resp,omitempty"`
	Message string                         `json:"message,omitempty"`
}

const qv2FinalTailBufferBytes = 10

type qv2FinalParseState int

const (
	qv2ParseBeforeFinal qv2FinalParseState = iota
	qv2ParseInFinal
	qv2ParseInFinalAudit
	qv2ParseAfterFinal
)

// qv2FinalStreamParser incrementally strips <audit>...</audit> and forwards only the clean text
// inside <final>...</final>, holding a 10-byte sliding tail buffer so split closing or nested
// tags never leak into delta events.
//
// qv2FinalStreamParser 增量剥离 <audit>...</audit> 并只转发 <final>...</final> 内的纯净正文，
// 使用 10 字节滑动尾部缓冲防止被 chunk 切开的标签泄漏进 delta 事件。
type qv2FinalStreamParser struct {
	state          qv2FinalParseState
	buf            string
	leadingTrimmed bool
	onEmit         func(string)
}

func newQv2FinalStreamParser(onEmit func(string)) *qv2FinalStreamParser {
	return &qv2FinalStreamParser{
		state:  qv2ParseBeforeFinal,
		onEmit: onEmit,
	}
}

func (p *qv2FinalStreamParser) emitText(s string) {
	if s != "" && p.onEmit != nil {
		p.onEmit(s)
	}
}

func (p *qv2FinalStreamParser) Feed(chunk string) {
	if chunk == "" || p.state == qv2ParseAfterFinal {
		return
	}
	p.buf += chunk
	for {
		switch p.state {
		case qv2ParseAfterFinal:
			p.buf = ""
			return

		case qv2ParseBeforeFinal:
			idx := strings.Index(p.buf, "<final>")
			if idx >= 0 {
				p.buf = p.buf[idx+len("<final>"):]
				p.state = qv2ParseInFinal
				p.leadingTrimmed = false
				continue
			}
			// Retain enough tail bytes to catch "<final>" split across chunks.
			if len(p.buf) > qv2FinalTailBufferBytes {
				p.buf = p.buf[len(p.buf)-qv2FinalTailBufferBytes:]
			}
			return

		case qv2ParseInFinalAudit:
			idx := strings.Index(p.buf, "</audit>")
			if idx >= 0 {
				p.buf = p.buf[idx+len("</audit>"):]
				p.state = qv2ParseInFinal
				continue
			}
			if len(p.buf) > qv2FinalTailBufferBytes {
				p.buf = p.buf[len(p.buf)-qv2FinalTailBufferBytes:]
			}
			return

		case qv2ParseInFinal:
			if !p.leadingTrimmed {
				p.buf = strings.TrimLeft(p.buf, " \t\r\n")
				if p.buf == "" {
					return
				}
				if !strings.HasPrefix(p.buf, "<") || len(p.buf) >= len("<audit>") {
					p.leadingTrimmed = true
				}
			}

			endIdx := strings.Index(p.buf, "</final>")
			auditIdx := strings.Index(p.buf, "<audit>")
			if auditIdx >= 0 && (endIdx < 0 || auditIdx < endIdx) {
				if auditIdx > 0 {
					p.emitText(p.buf[:auditIdx])
				}
				p.buf = p.buf[auditIdx+len("<audit>"):]
				p.state = qv2ParseInFinalAudit
				continue
			}
			if endIdx >= 0 {
				tail := strings.TrimRight(p.buf[:endIdx], " \t\r\n")
				p.emitText(tail)
				p.buf = ""
				p.state = qv2ParseAfterFinal
				return
			}

			if len(p.buf) > qv2FinalTailBufferBytes {
				cut := len(p.buf) - qv2FinalTailBufferBytes
				for cut > 0 && !utf8.RuneStart(p.buf[cut]) {
					cut--
				}
				if cut > 0 {
					p.emitText(p.buf[:cut])
					p.buf = p.buf[cut:]
				}
			}
			return
		}
	}
}

func (p *qv2FinalStreamParser) Flush() {
	if p.state != qv2ParseInFinal {
		p.buf = ""
		return
	}
	rem := qv2StripTaggedBlock(p.buf, "audit")
	if !p.leadingTrimmed {
		rem = strings.TrimLeft(rem, " \t\r\n")
	}
	rem = strings.TrimRight(rem, " \t\r\n")
	p.emitText(rem)
	p.buf = ""
	p.state = qv2ParseAfterFinal
}

// GenerateQuestionAIExplain drafts an explanation of one question and, when selfVerify is set,
// audits it with a second pass. A failed second pass falls back to the draft with verified=false:
// the reader already waited for it, and an honest unverified answer beats an error.
//
// GenerateQuestionAIExplain 为一道题起草讲解，并在 selfVerify 开启时用第二段审校它。
// 第二段失败会回退到初稿并标记 verified=false：读者已经等到了这份正文，诚实的未验证答案好过报错。
func GenerateQuestionAIExplain(ctx context.Context, routes []AskRoute, q *dto.QuizQuestionDTO, selfVerify bool) (content string, verified bool, model string, err error) {
	return GenerateQuestionAIExplainStream(ctx, routes, q, selfVerify, nil)
}

// GenerateQuestionAIExplainStream is the streaming variant of GenerateQuestionAIExplain. It emits
// progress stages, reasoning tokens, and live explanation deltas as the upstream produces them.
//
// GenerateQuestionAIExplainStream 是 GenerateQuestionAIExplain 的流式版本，在上游输出时实时推送
// 阶段提示、思考片段与正文增量。
func GenerateQuestionAIExplainStream(ctx context.Context, routes []AskRoute, q *dto.QuizQuestionDTO, selfVerify bool, emit func(QuizAIExplainEvent)) (content string, verified bool, model string, err error) {
	if q == nil {
		return "", false, "", ErrQuizQuestionNotFound
	}
	prompt := buildQuestionAIExplainPrompt(q)
	if strings.TrimSpace(prompt) == "" {
		return "", false, "", fmt.Errorf("quiz v2: question prompt is empty")
	}

	send := func(ev QuizAIExplainEvent) {
		if emit != nil {
			emit(ev)
		}
	}

	send(QuizAIExplainEvent{
		Type:  "stage",
		Icon:  "search",
		Stage: "正在归因考点与答案…",
	})

	stage1Temp := qv2AIExplainStage1Temp
	draftingAnnounced := false
	draft, model, err := AskDirectChatStream(ctx, routes, []AskDirectMessage{
		{Role: "system", Content: qv2AIExplainStage1System},
		{Role: "user", Content: prompt},
	}, qv2AIExplainStage1Tokens, &stage1Temp, func(chunk string) {
		if !draftingAnnounced {
			draftingAnnounced = true
			send(QuizAIExplainEvent{
				Type:  "stage",
				Icon:  "pencil",
				Stage: "正在起草解析…",
			})
		}
		if !selfVerify {
			send(QuizAIExplainEvent{Type: "delta", Text: chunk})
		}
	}, func(reason string) {
		send(QuizAIExplainEvent{Type: "thinking", Text: reason})
	})
	if err != nil {
		return "", false, "", err
	}
	draft = strings.TrimSpace(draft)
	if draft == "" {
		return "", false, model, fmt.Errorf("quiz v2: AI returned an empty explanation")
	}
	if !selfVerify {
		return draft, false, model, nil
	}

	send(QuizAIExplainEvent{
		Type:  "stage",
		Icon:  "shield",
		Stage: "正在执行答案一致性自验证…",
	})

	streamedFromFinal := false
	parser := newQv2FinalStreamParser(func(txt string) {
		streamedFromFinal = true
		send(QuizAIExplainEvent{Type: "delta", Text: txt})
	})

	stage2Temp := qv2AIExplainStage2Temp
	raw, verifyModel, err := AskDirectChatStream(ctx, routes, []AskDirectMessage{
		{Role: "system", Content: qv2AIExplainStage1System},
		{Role: "user", Content: prompt},
		{Role: "assistant", Content: draft},
		{Role: "user", Content: qv2AIExplainVerifyPrompt},
	}, qv2AIExplainStage2Tokens, &stage2Temp, func(chunk string) {
		parser.Feed(chunk)
	}, func(reason string) {
		send(QuizAIExplainEvent{Type: "thinking", Text: reason})
	})
	if err != nil {
		if !streamedFromFinal {
			send(QuizAIExplainEvent{Type: "delta", Text: draft})
		}
		return draft, false, model, nil
	}
	parser.Flush()

	final, ok := extractVerifiedExplain(raw)
	if !ok {
		if !streamedFromFinal {
			send(QuizAIExplainEvent{Type: "delta", Text: draft})
		}
		return draft, false, model, nil
	}
	if strings.TrimSpace(verifyModel) != "" {
		model = verifyModel
	}
	return final, true, model, nil
}

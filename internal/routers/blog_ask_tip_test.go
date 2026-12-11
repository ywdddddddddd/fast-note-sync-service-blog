package routers

import (
	"regexp"
	"strings"
	"testing"
)

// extractAskTipCSS extracts the CSS payload injected by ask-tip-style in blogAskScript.
//
// extractAskTipCSS 从 blogAskScript 提取 ask-tip-style 注入的纯 CSS 文本，
// 供大括号配平、零 rgba / 零 --line 与三轨暗黑孪生守卫检查。
func extractAskTipCSS(t *testing.T) string {
	t.Helper()
	start := strings.Index(blogAskScript, "tipStyle.textContent =")
	end := strings.Index(blogAskScript, "document.head.appendChild(tipStyle)")
	if start < 0 || end < 0 || end < start {
		t.Fatal("blogAskScript 里找不到 ask-tip-style 的样式块")
	}
	re := regexp.MustCompile(`'([^']*)'`)
	matches := re.FindAllStringSubmatch(blogAskScript[start:end], -1)
	if len(matches) == 0 {
		t.Fatal("ask-tip-style 样式块里没有提取到任何 CSS 字符串片段")
	}
	var b strings.Builder
	for _, m := range matches {
		b.WriteString(m[1])
	}
	return b.String()
}

// TestBlogAskTipModalContract pins the site-wide Ask AI first-use notice and tipping modal contract.
//
// TestBlogAskTipModalContract 钉住全站「问道 AI」首次提醒与微信赞赏弹窗的产品契约。
func TestBlogAskTipModalContract(t *testing.T) {
	for _, want := range []string{
		"fns_ai_tip_seen_v1",
		"window.fnsOpenAITipModal = openTipModal",
		"关于本站 AI 功能",
		"AI 对话调用的是 DeepSeek 官方接口，每次提问都在消耗站主的钱包。请按需使用、不要滥用；如果它真的帮到了你，欢迎微信扫码随缘赞赏，支持这份 AI 功能继续免费运行。",
		`src="/blog/ai-tip-qr.jpg"`,
		`alt="微信赞赏码"`,
		"qrImg.onerror",
		"qrBox.hidden = true",
		"知道了，继续使用 AI",
		"赞赏支持",
		"openTipModal(open)",
		"openTipModal(null)",
	} {
		if !strings.Contains(blogAskScript, want) {
			t.Errorf("blogAskScript 缺少关键契约内容：%q", want)
		}
	}

	// Ensure no literal HTML closing tags or backticks sneak into the script.
	lower := strings.ToLower(blogAskScript)
	for _, bad := range []string{"</script", "</style", "`"} {
		if strings.Contains(lower, bad) {
			t.Errorf("blogAskScript 出现了禁用片段 %q", bad)
		}
	}

	// Ensure zero color emoji codepoints anywhere in blogAskScript.
	for _, r := range blogAskScript {
		if (r >= 0x1F300 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x26FF) || (r >= 0x2700 && r <= 0x27BF) {
			t.Errorf("blogAskScript 出现了彩色/符号 Emoji 码位 U+%04X (%q)", r, string(r))
		}
	}
}

// TestBlogAskTipCSSGuards pins CSS hygiene and three-track dark mode parity for the AI tip modal.
//
// TestBlogAskTipCSSGuards 校验弹窗样式的大括号配平、零 rgba、零 --line、44px 主按钮、
// 缓动曲线以及 html.dark / prefers-color-scheme:dark 孪生三轨一致性。
func TestBlogAskTipCSSGuards(t *testing.T) {
	css := extractAskTipCSS(t)

	// 1. Balanced braces.
	depth := 0
	for i := 0; i < len(css); i++ {
		switch css[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth < 0 {
				t.Fatalf("ask-tip-style 出现多余的 } (offset %d)", i)
			}
		}
	}
	if depth != 0 {
		t.Fatalf("ask-tip-style 大括号未闭合，剩余 %d 个 {", depth)
	}

	// 2. Forbidden tokens.
	for _, bad := range []string{"rgba(", "--line", "scale("} {
		if strings.Contains(css, bad) {
			t.Errorf("ask-tip-style 禁止出现 %q", bad)
		}
	}

	// 3. Required visual & accessibility tokens.
	for _, want := range []string{
		"min-height:44px",
		"cubic-bezier(.22,1,.36,1)",
		"color-mix(",
		"var(--card)",
		"var(--foreground)",
		"var(--muted-foreground)",
		"var(--primary)",
		"prefers-reduced-motion:reduce",
		".ask-tip-qr-box[hidden]{display:none}",
		".ask-tip-wrap[hidden]{display:none}",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("ask-tip-style 缺少必要规则：%q", want)
		}
	}

	// 4. Every html.dark selector must have a matching html:not(.light) twin inside prefers-color-scheme:dark.
	mediaIdx := strings.Index(css, "@media (prefers-color-scheme:dark){")
	if mediaIdx < 0 {
		t.Fatal("ask-tip-style 缺少 @media (prefers-color-scheme:dark) 第三轨")
	}
	darks := cssSelectorsWithPrefix(css, "html.dark ")
	if len(darks) == 0 {
		t.Fatal("ask-tip-style 未找到任何 html.dark 规则")
	}
	twins := cssSelectorsWithPrefix(css[mediaIdx:], "html:not(.light) ")
	for sel := range darks {
		if !twins[sel] {
			t.Errorf("ask-tip-style 中 `html.dark %s` 缺少 @media (prefers-color-scheme:dark) 内的孪生规则 `html:not(.light) %s`", sel, sel)
		}
	}
}

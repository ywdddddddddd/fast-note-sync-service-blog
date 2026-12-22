package service

import (
	"strings"
	"testing"

	gast "github.com/yuin/goldmark/ast"
)

// TestSlugifyHeadingIDMatchesGenerate pins the two implementations to each other.
//
// The link rewriter predicts a heading's id with slugifyHeadingID; the renderer assigns it with
// Generate. One character of disagreement turns `[[文章#标题]]` into a link that scrolls nowhere,
// so the two are compared on the same inputs rather than trusted to stay in sync.
//
// TestSlugifyHeadingIDMatchesGenerate 把两处实现钉在一起。
//
// 链接改写器用 slugifyHeadingID 预测标题 id；渲染器用 Generate 分配它。只要差一个字符，
// `[[文章#标题]]` 就会变成滚不到任何地方的链接，因此这里在同一组输入上直接比较两者，
// 而不是指望它们自觉保持一致。
func TestSlugifyHeadingIDMatchesGenerate(t *testing.T) {
	for _, in := range []string{
		"测试标题", "1. 根管", "Hello 世界", "根管  冲洗", "a-b_c",
		" 前后空白 ", "A.B C", "切牙组综述", "!!!", "", "---",
	} {
		want := string(newBlogHeadingIDs().Generate([]byte(in), gast.KindHeading))
		got := slugifyHeadingID(in)
		if got == "" {
			// Generate substitutes its own fallback for text with no usable characters;
			// slugifyHeadingID reports the emptiness instead of inventing an id.
			// Generate 对没有可用字符的文本会用自己的兜底值；slugifyHeadingID 则如实返回空。
			if want != "heading" {
				t.Errorf("slugifyHeadingID(%q) = \"\"，但 Generate = %q", in, want)
			}
			continue
		}
		if got != want {
			t.Errorf("slugifyHeadingID(%q) = %q，Generate = %q", in, got, want)
		}
	}
}

// TestBlockIDMovesMarkerToElementID is the core of the block-reference feature: the trailing
// marker disappears from the text and reappears as the element id the link points at.
//
// TestBlockIDMovesMarkerToElementID 是块引用功能的核心：行尾标记从文本里消失，
// 并以链接所指向的元素 id 的形式重新出现。
func TestBlockIDMovesMarkerToElementID(t *testing.T) {
	md := newTestMarkdown()
	got := render(t, md, "根管治疗分三步。 ^step-1\n")

	if !strings.Contains(got, `<p id="b-step-1">`) {
		t.Fatalf("段落没有带上块 id:\n%s", got)
	}
	if strings.Contains(got, "^step-1") {
		t.Fatalf("行尾标记没有被移除:\n%s", got)
	}
	if !strings.Contains(got, "根管治疗分三步。") {
		t.Fatalf("正文被改动:\n%s", got)
	}
}

// TestBlockIDOnTightListItem lands the id on the list item, because a tight list item's body is a
// TextBlock and goldmark renders that as bare inline content with no tag to hang an attribute on.
//
// TestBlockIDOnTightListItem 把 id 放在列表项上：紧凑列表项的正文是 TextBlock，
// 而 goldmark 把它渲染成没有标签的裸行内内容，属性无处可挂。
func TestBlockIDOnTightListItem(t *testing.T) {
	md := newTestMarkdown()
	got := render(t, md, "- 第一项内容 ^item-1\n- 第二项\n")

	if !strings.Contains(got, `<li id="b-item-1">`) {
		t.Fatalf("列表项没有带上块 id:\n%s", got)
	}
	if strings.Contains(got, "^item-1") {
		t.Fatalf("行尾标记没有被移除:\n%s", got)
	}
}

// TestBlockIDInsideBlockquote covers the container case: a callout is a blockquote, and a block id
// inside one must still resolve.
//
// TestBlockIDInsideBlockquote 覆盖容器情形：callout 就是引用块，其中的块 id 仍然必须可用。
func TestBlockIDInsideBlockquote(t *testing.T) {
	md := newTestMarkdown()
	got := render(t, md, "> 引用里的内容 ^quote-1\n")

	if !strings.Contains(got, `<p id="b-quote-1">`) {
		t.Fatalf("引用块里的段落没有带上块 id:\n%s", got)
	}
	if strings.Contains(got, "^quote-1") {
		t.Fatalf("行尾标记没有被移除:\n%s", got)
	}
}

// TestBlockIDIgnoresMath protects formulas written as plain text.
//
// `x^2` has no whitespace before the caret, and an inline formula ends with "$", so neither can be
// mistaken for a block reference. This is the case a naive "strip everything after ^" pass would
// destroy.
//
// TestBlockIDIgnoresMath 保护以纯文本写成的公式。
//
// `x^2` 的脱字符前没有空白，行内公式又以 "$" 结尾，两者都不可能被当成块引用。
// 这正是「把 ^ 之后的内容一律剥掉」的粗暴做法会毁掉的情形。
func TestBlockIDIgnoresMath(t *testing.T) {
	md := newTestMarkdown()

	cases := []struct{ name, src, keep string }{
		{"行内公式", "面积是 $x^2$", "$x^2$"},
		{"行内公式后有文字", "面积是 $x^2$ 平方", "$x^2$"},
		{"纯文本指数", "速度 v^2 与加速度", "v^2"},
		{"独立公式", "$$\nx^2\n$$", "x^2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := render(t, md, c.src+"\n")
			if strings.Contains(got, `id="b-`) {
				t.Fatalf("公式被误判为块引用: %q\n%s", c.src, got)
			}
			if !strings.Contains(got, c.keep) {
				t.Fatalf("公式内容被改动，缺少 %s: %q\n%s", c.keep, c.src, got)
			}
		})
	}
}

// TestBlockIDIgnoresCode keeps `^id` inside code literal. A pre-pass over the raw Markdown would
// eat it; the AST transformer must not, because there it is content the reader has to see.
//
// Only real code is protected: an inline span and a fenced block. A line indented by four spaces
// is a paragraph in this renderer (see TestIndentedCodeBlockDisabled in blog_syntax_test.go),
// so a trailing `^id` there is a block reference like any other paragraph's, and it is asserted
// separately below rather than silently dropped from the table.
//
// TestBlockIDIgnoresCode 让代码里的 `^id` 保持字面。对原始 Markdown 做预处理会把它吃掉；
// AST 转换器不能这么做，因为在那里它是读者必须看见的内容。
//
// 只有真正的代码受保护：行内代码与围栏代码块。本渲染器里缩进四空格的行是段落
// （见 blog_syntax_test.go 的 TestIndentedCodeBlockDisabled），因此那里的行尾 `^id`
// 与任何段落的块引用一样生效；这一点在下面单独断言，而不是从表里悄悄删掉。
func TestBlockIDIgnoresCode(t *testing.T) {
	md := newTestMarkdown()

	cases := []struct{ name, src, marker string }{
		{"行内代码", "调用 `fn ^code-1` 即可\n", "^code-1"},
		{"围栏代码块", "```\nvalue ^fence-1\n```\n", "^fence-1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := render(t, md, c.src)
			if strings.Contains(got, `id="b-`) {
				t.Fatalf("代码被误判为块引用:\n%s", got)
			}
			if !strings.Contains(got, c.marker) {
				t.Fatalf("代码内容被改动，缺少 %s:\n%s", c.marker, got)
			}
		})
	}

	// The indented line is no longer code: four leading spaces do not open a code block in this
	// renderer, so the line is a paragraph and its trailing `^indent-1` is a block reference.
	// Binding the id is the correct outcome here, not a misjudgement.
	//
	// 缩进行不再是代码：本渲染器里行首四个空格不会打开代码块，因此该行是段落，
	// 行尾的 `^indent-1` 就是块引用。这里绑定 id 是正确结果，而不是误判。
	t.Run("缩进四空格是段落而非代码块", func(t *testing.T) {
		got := render(t, md, "    value ^indent-1\n")
		if !strings.Contains(got, `id="b-indent-1"`) {
			t.Fatalf("缩进段落应支持绑定块 id:\n%s", got)
		}
		if strings.Contains(got, "<pre>") || strings.Contains(got, "<code") {
			t.Fatalf("缩进段落不得渲染为代码块:\n%s", got)
		}
	})
}

// TestBlockIDOnLongLine guards the tail budget: a single line longer than the scan window must
// still be scanned, because that is exactly where a paragraph's trailing marker lives.
//
// TestBlockIDOnLongLine 守护回看预算：比扫描窗口更长的单行仍然必须被扫描，
// 因为段落末尾的标记恰恰就在那里。
func TestBlockIDOnLongLine(t *testing.T) {
	md := newTestMarkdown()
	long := strings.Repeat("很长的正文句子。", 40) // 320 bytes, well past blogBlockIDMaxTail
	got := render(t, md, long+" ^long-1\n")

	if !strings.Contains(got, `<p id="b-long-1">`) {
		t.Fatalf("长行末尾的块 id 没有被识别:\n%s", got)
	}
	if strings.Contains(got, "^long-1") {
		t.Fatalf("行尾标记没有被移除:\n%s", got)
	}
}

// TestBlockIDOnHeading documents the trade-off: a heading that carries a block id is addressed by
// that id. The outline reads the id back out of the rendered HTML, so it still links to the right
// element — the heading simply answers to the block id instead of its own slug.
//
// TestBlockIDOnHeading 记录这项取舍：带块 id 的标题按块 id 寻址。大纲是从渲染后的 HTML 里
// 回读 id 的，因此它仍然链到正确的元素——只是这个标题改用块 id 而不是自身 slug 来应答。
func TestBlockIDOnHeading(t *testing.T) {
	md := newTestMarkdown()
	got := render(t, md, "## 标题 ^sec-1\n")

	if !strings.Contains(got, `<h2 id="b-sec-1">`) {
		t.Fatalf("标题没有带上块 id:\n%s", got)
	}
	if strings.Contains(got, "^sec-1") {
		t.Fatalf("行尾标记没有被移除:\n%s", got)
	}
}

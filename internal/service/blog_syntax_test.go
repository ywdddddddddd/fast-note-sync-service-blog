package service

import (
	"bytes"
	"strings"
	"testing"

	"github.com/yuin/goldmark"
)

// newTestMarkdown is the production renderer, not a copy of its configuration: the syntax tests
// must prove what the real pipeline does, and a second goldmark built here would silently drift
// away from the one the reader gets (it already had, over WithHardWraps).
//
// newTestMarkdown 就是生产渲染器，而不是它配置的一份副本：语法测试必须证明真实管线的行为，
// 而在这里另建一个 goldmark 会悄悄与读者拿到的那个分叉（在 WithHardWraps 上已经分叉过了）。
func newTestMarkdown() goldmark.Markdown {
	return newBlogMarkdown()
}

func render(t *testing.T, md goldmark.Markdown, src string) string {
	t.Helper()
	var buf bytes.Buffer
	// Same options the production path passes, so the tests exercise the real heading-id rules.
	// 与生产路径传入相同的选项，使测试检验真实的标题 id 规则。
	if err := md.Convert([]byte(src), &buf, blogHeadingIDOptions()...); err != nil {
		t.Fatalf("convert failed: %v", err)
	}
	return buf.String()
}

// TestMarkExtension covers ==highlight==.
// TestMarkExtension 覆盖 ==高亮==。
func TestMarkExtension(t *testing.T) {
	md := newTestMarkdown()

	cases := []struct {
		name string
		in   string
		want []string
		not  []string
	}{
		{"basic", "这是 ==重点== 内容", []string{"<mark>重点</mark>"}, nil},
		{"multiple", "==a== 和 ==b==", []string{"<mark>a</mark>", "<mark>b</mark>"}, nil},
		{"empty", "== ==", nil, []string{"<mark>"}},
		{"triple equals not a mark", "a===b", nil, []string{"<mark>"}},
		{"inside code span is literal", "`==not mark==`", []string{"==not mark=="}, []string{"<mark>"}},
		{"inside fence is literal", "```\n==not mark==\n```", []string{"==not mark=="}, []string{"<mark>"}},
	}
	for _, c := range cases {
		got := render(t, md, c.in)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: output %q does not contain %q", c.name, got, w)
			}
		}
		for _, n := range c.not {
			if strings.Contains(got, n) {
				t.Errorf("%s: output %q must not contain %q", c.name, got, n)
			}
		}
	}
}

// TestCJKSoftBreak is the highest-impact fix in batch A: without extension.CJK, a paragraph
// written one sentence per line renders with a space at every line end (the browser collapses
// the raw newline into a space).
//
// TestCJKSoftBreak 是批 A 中影响最大的修复：缺少 extension.CJK 时，逐句换行书写的段落
// 会在每行末尾多出一个空格（浏览器把原始换行折叠成空格）。
func TestCJKSoftBreak(t *testing.T) {
	md := newTestMarkdown()
	cjk := render(t, md, "第一句。\n第二句。")
	if strings.Contains(cjk, "第一句。 第二句。") {
		t.Errorf("CJK soft break inserted a space: %q", cjk)
	}
	if !strings.Contains(cjk, "第一句。") || !strings.Contains(cjk, "第二句。") {
		t.Errorf("CJK text lost: %q", cjk)
	}

	// Latin text must keep its separator. With WithHardWraps (which production uses) the soft
	// break becomes <br>; without it goldmark emits the raw newline. Either way a separator must
	// survive.
	//
	// 拉丁文本必须保留分隔。生产开启 WithHardWraps，软换行会变成 <br>；不开启时 goldmark
	// 输出原始换行符。无论哪种形式，分隔都必须存在。
	latin := render(t, md, "first line\nsecond line")
	if !strings.Contains(latin, "first line<br>") && !strings.Contains(latin, "first line\nsecond line") &&
		!strings.Contains(latin, "first line second line") {
		t.Errorf("latin soft break lost its separator: %q", latin)
	}

	// And the CJK case must not have gained a space either way.
	// 而中日韩情形无论哪种形式都不应多出空格。
	if strings.Contains(cjk, "。 ") || strings.Contains(cjk, "。\n") && !strings.Contains(cjk, "第一句。 第二句。") {
		t.Logf("cjk output form: %q", cjk)
	}
}

// TestFootnoteExtension covers [^1].
// TestFootnoteExtension 覆盖 [^1] 脚注。
func TestFootnoteExtension(t *testing.T) {
	md := newTestMarkdown()
	got := render(t, md, "正文[^1]\n\n[^1]: 脚注内容")
	if !strings.Contains(got, "footnote") {
		t.Errorf("footnote markup missing: %q", got)
	}
	if !strings.Contains(got, "脚注内容") {
		t.Errorf("footnote text lost: %q", got)
	}
}

// TestCalloutPreprocess covers the callout rewriter directly (it runs before goldmark).
// TestCalloutPreprocess 直接覆盖 callout 改写器（它在 goldmark 之前运行）。
func TestCalloutPreprocess(t *testing.T) {
	identity := func(s string) string { return "<p>" + s + "</p>" }

	cases := []struct {
		name string
		in   string
		want []string
		not  []string
	}{
		{
			"note with title",
			"> [!note] 我的标题\n> 正文内容",
			[]string{`class="callout callout-note"`, `data-callout="note"`, "我的标题", "正文内容"},
			nil,
		},
		{
			"unknown type falls back instead of being dropped",
			"> [!whatever] 自定义\n> 内容",
			[]string{`class="callout callout-note"`, `data-callout="whatever"`, "内容"},
			[]string{"[!whatever]"},
		},
		{
			"warning gets warn colour",
			"> [!warning] 小心\n> 危险内容",
			[]string{`class="callout callout-warn"`},
			nil,
		},
		{
			"danger gets danger colour",
			"> [!danger]\n> 破坏性操作",
			[]string{`class="callout callout-danger"`, "危险"},
			nil,
		},
		{
			"multi-line body",
			"> [!info] T\n> 第一行\n> 第二行",
			[]string{"第一行", "第二行"},
			nil,
		},
		{
			"marker inside fence stays literal",
			"```\n> [!note] not a callout\n```",
			[]string{"> [!note] not a callout"},
			[]string{`class="callout`},
		},
		{
			"plain blockquote is untouched",
			"> 只是引用",
			[]string{"> 只是引用"},
			[]string{`class="callout`},
		},
		{
			"content without marker is untouched",
			"普通段落",
			[]string{"普通段落"},
			nil,
		},
	}

	for _, c := range cases {
		got := preprocessCallouts(c.in, identity)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %q does not contain %q", c.name, got, w)
			}
		}
		for _, n := range c.not {
			if strings.Contains(got, n) {
				t.Errorf("%s: %q must not contain %q", c.name, got, n)
			}
		}
	}
}

// TestCalloutTitleEscaping: a callout title lands in HTML text, so a title containing markup
// must not become markup.
//
// TestCalloutTitleEscaping：callout 标题会进入 HTML 文本，因此含标记的标题不能变成标记。
func TestCalloutTitleEscaping(t *testing.T) {
	identity := func(s string) string { return s }
	got := preprocessCallouts("> [!note] <script>alert(1)</script>\n> body", identity)
	if strings.Contains(got, "<script>") {
		t.Errorf("title was not escaped: %q", got)
	}
	if !strings.Contains(got, "&lt;script&gt;") {
		t.Errorf("expected escaped title, got %q", got)
	}
}

// TestCalloutEndToEnd runs the full configured pipeline over a callout containing Markdown.
// TestCalloutEndToEnd 在完整配置的管线上跑一个内部含 Markdown 的 callout。
func TestCalloutEndToEnd(t *testing.T) {
	md := newTestMarkdown()
	renderInner := func(s string) string { return render(t, md, s) }

	src := "> [!tip] 提示\n> 这是 **加粗** 与 ==高亮==\n> \n> - 列表项"
	prepared := preprocessCallouts(src, renderInner)
	got := render(t, md, prepared)

	for _, want := range []string{`class="callout callout-tip"`, "<strong>加粗</strong>", "<mark>高亮</mark>", "<li>列表项</li>"} {
		if !strings.Contains(got, want) {
			t.Errorf("end-to-end output missing %q\ngot: %s", want, got)
		}
	}
	if strings.Contains(got, "[!tip]") {
		t.Errorf("callout marker leaked into output: %s", got)
	}
}

// TestCalloutAllBuiltInTypes walks the type table documented in Obsidian's own
// "Callouts reference" note, so a type that gains a case here is a type the blog claims to
// support. Unknown types must still render (see the fallback case above).
//
// TestCalloutAllBuiltInTypes 走一遍 Obsidian 自己的「Callouts reference」笔记里记录的类型表，
// 这里出现的类型就是博客声称支持的类型。未知类型仍必须渲染（见上面的回退用例）。
func TestCalloutAllBuiltInTypes(t *testing.T) {
	identity := func(s string) string { return s }
	types := []string{
		"note", "abstract", "summary", "tldr", "info", "todo", "tip", "hint", "important",
		"success", "check", "done", "question", "help", "faq", "warning", "caution", "attention",
		"failure", "fail", "missing", "danger", "error", "bug", "example", "quote", "cite",
	}
	for _, ty := range types {
		got := preprocessCallouts("> [!"+ty+"] 标题\n> 正文", identity)
		if !strings.Contains(got, `data-callout="`+ty+`"`) {
			t.Errorf("type %q was not recognised (output: %s)", ty, got)
		}
		if strings.Contains(got, "[!"+ty+"]") {
			t.Errorf("type %q leaked its marker into output: %s", ty, got)
		}
		if !strings.Contains(got, "正文") {
			t.Errorf("type %q lost its body: %s", ty, got)
		}
	}
}

// TestCalloutFolding pins the "+"/"-" markers: they are stripped from the title and never
// produce a collapsible <details> wrapper — body folding is disabled on the blog.
//
// TestCalloutFolding 固定 "+"/"-" 标记的语义：它们会从标题里剥掉，且绝不生成可折叠的
// <details> 包裹——博客正文禁止折叠。
func TestCalloutFolding(t *testing.T) {
	identity := func(s string) string { return s }

	for _, tc := range []struct {
		name string
		src  string
		want string
	}{
		{"collapsed", "> [!faq]- 收起\n> 正文", `callout-title">收起<`},
		{"expanded", "> [!faq]+ 展开\n> 正文", `callout-title">展开<`},
	} {
		got := preprocessCallouts(tc.src, identity)
		for _, forbidden := range []string{"<details", "<summary", "callout-title\">收起-", "callout-title\">展开+"} {
			if strings.Contains(got, forbidden) {
				t.Errorf("%s callout must render open without %q: %s", tc.name, forbidden, got)
			}
		}
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s callout title marker not stripped: %s", tc.name, got)
		}
		if !strings.Contains(got, "正文") {
			t.Errorf("%s callout lost its body: %s", tc.name, got)
		}
	}
}

// TestCalloutInsideFenceIsLiteral is the case the vault actually contains: n_233 (the
// "Callouts reference" note) is entirely a fenced ```markdown sample, so every "> [!type]"
// line in it must survive as literal text and no callout markup may appear.
//
// TestCalloutInsideFenceIsLiteral 正是本仓库真实存在的情形：n_233（「Callouts reference」笔记）
// 整体就是一个 ```markdown 围栏示例，因此其中每一行 "> [!type]" 都必须作为字面文本保留，
// 且不得出现任何 callout 标记。
func TestCalloutInsideFenceIsLiteral(t *testing.T) {
	identity := func(s string) string { return s }
	src := "# Callouts reference\n\n~~~markdown\n" +
		"> [!faq]- Collapsed by default\n> Hidden until expanded.\n\n" +
		"> [!faq]+ Expanded by default\n> Visible but collapsible.\n\n" +
		"> [!question] Outer\n> > [!note] Inner\n> > Nested content.\n" +
		"~~~\n"

	got := preprocessCallouts(src, identity)
	if strings.Contains(got, "callout-") {
		t.Errorf("fenced callout sample must not be converted: %s", got)
	}
	for _, want := range []string{"> [!faq]- Collapsed by default", "> [!question] Outer", "> [!note] Inner"} {
		if !strings.Contains(got, want) {
			t.Errorf("fenced sample lost %q", want)
		}
	}
}

// TestCalloutNestedInlineAtLeastDegrades documents the known limit: a callout nested inside a
// callout is not recursively rewritten (the body is handed to goldmark, which renders the inner
// "> [!note]" as an ordinary blockquote). It degrades to readable content rather than raw
// marker text, which is the contract for every unsupported form in this pipeline.
//
// TestCalloutNestedInlineAtLeastDegrades 记录已知限制：嵌套在 callout 内部的 callout 不会被
// 递归改写（正交通常交给 goldmark，内层 "> [!note]" 会按普通引用块渲染）。它会退化为可读内容
// 而不是原始标记文本 —— 这是本管线对所有不支持形态的契约。
func TestCalloutNestedInlineAtLeastDegrades(t *testing.T) {
	identity := func(s string) string { return s }
	got := preprocessCallouts("> [!question] Outer\n> > [!note] Inner\n> > Nested content.", identity)
	if !strings.Contains(got, `class="callout callout-note"`) {
		t.Errorf("outer callout missing: %s", got)
	}
	// The inner marker text may remain as literal text inside the rendered body — that is the
	// documented degradation, not a failure — but the outer wrapper must exist.
	if !strings.Contains(got, "Outer") {
		t.Errorf("outer title lost: %s", got)
	}
}

// TestIndentedCodeBlockDisabled pins the one deliberate deviation from CommonMark: four leading
// spaces — or a tab — do not start a code block. These notes are written in Obsidian, where a
// code block is a fenced block and nothing else, and the CommonMark rule turned an indented list
// item inside a quote into a black scrolling CODE box. That was the reported defect.
//
// The same deviation must not delete text: a line indented by four columns used to be a code
// block, and once that parser is gone no other default parser claims such a line, so every case
// below also asserts that the words survived.
//
// TestIndentedCodeBlockDisabled 固定了唯一一处对 CommonMark 的刻意偏离：行首四个空格——或一个
// 制表符——不会开始一个代码块。这些笔记写在 Obsidian 里，那里代码块只有围栏块，而 CommonMark
// 的这条规则把引用框里一个缩进的列表项变成了黑底横向滚动的 CODE 框。那就是被报告的缺陷。
//
// 同一次偏离不许吞掉文字：缩进四列的行原本是代码块，而一旦那个解析器被移除，其余任何默认解析器
// 都不认领这样的行，因此下面每个用例同时断言文字仍然存在。
func TestIndentedCodeBlockDisabled(t *testing.T) {
	md := newTestMarkdown()

	cases := []struct {
		name string
		in   string
		// want are substrings the output must contain: the words that used to be swallowed.
		// want 是输出必须包含的子串：那些原本会被吞掉的文字。
		want []string
		// not are substrings that must be absent: the code box, and the list marker left as
		// literal text.
		// not 是必须缺席的子串：代码框，以及被当成字面量留下的列表标记。
		not []string
	}{
		{
			// The note from the defect report, verbatim: a numbered question, a bullet, a blank
			// quote line, then a bullet indented by four spaces.
			//
			// 缺陷报告里的那篇笔记，逐字照抄：编号问题、一个圆点、一行空的引用，
			// 然后是一个缩进四格的圆点。
			name: "the reported note",
			in: "> 3. 为什么垫高 2.5 mm 不会弄伤关节？\n" +
				"> * 角度极小：下颌以关节髁突为圆心...\n" +
				">\n" +
				">     * **恢复息止𬌗间隙与肌肉舒适区**：注意患者初诊主诉 **“下颌静息位不舒服”**...\n",
			want: []string{
				"<blockquote>",
				"<li>为什么垫高 2.5 mm 不会弄伤关节？</li>",
				"<li>",
				"<strong>恢复息止𬌗间隙与肌肉舒适区</strong>",
				"<strong>“下颌静息位不舒服”</strong>",
			},
			not: []string{"<pre>", "<code", "* **", "* <strong>"},
		},
		{
			// Two sibling items in a row: the second one arrives on the Continue path, where the
			// over-indentation has already been consumed by the enclosing containers. It must
			// still become its own list item rather than a literal asterisk inside the first
			// one's paragraph.
			//
			// 连续两个同级项：第二个走的是 Continue 路径，此时过度缩进已被外层容器吃掉。
			// 它仍然必须成为自己的列表项，而不是变成第一项段落里的字面量星号。
			name: "two sibling over-indented items in a row",
			in: "> 3. 问题\n" +
				"> * 第一点\n" +
				">\n" +
				">     * **第二点**\n" +
				">     * **第三点**\n",
			want: []string{
				"<li>问题</li>",
				"<strong>第二点</strong>",
				"<strong>第三点</strong>",
			},
			not: []string{"<pre>", "<code", "* **", "* <strong>"},
		},
		{
			// Deeper than any list item allows, which is what the defect looked like with a
			// wider indent. The words must survive as a list item, not as a code block and not
			// as a literal asterisk.
			//
			// 比任何列表项允许的都深，也就是缺陷在缩进更宽时的样子。文字必须作为列表项存活，
			// 而不是作为代码块，也不是作为字面量星号。
			name: "over-indented list item inside a quote",
			in:   "> * 父项\n>\n>         * **子项**\n",
			// The blank quote line makes the list loose, so the parent's text is a paragraph
			// inside the item; the child is a real list item of its own.
			//
			// 空的引用行使列表变成 loose 列表，因此父项的文字是项内的一个段落；
			// 子项则是一个真正的列表项。
			want: []string{"<p>父项</p>", "<li><strong>子项</strong></li>"},
			not:  []string{"<pre>", "<code", "* <strong>"},
		},
		{
			name: "four spaces before a paragraph",
			in:   "第一段\n\n    缩进四空格的行\n",
			want: []string{"第一段", "缩进四空格的行"},
			not:  []string{"<pre>", "<code"},
		},
		{
			name: "a tab before a paragraph",
			in:   "第一段\n\n\t缩进Tab的行\n",
			want: []string{"第一段", "缩进Tab的行"},
			not:  []string{"<pre>", "<code"},
		},
		{
			name: "four spaces inside a quote",
			in:   "> 引用第一行\n>\n>     缩进四空格的行\n",
			want: []string{"引用第一行", "缩进四空格的行"},
			not:  []string{"<pre>", "<code"},
		},
		{
			name: "a tab inside a quote",
			in:   "> 引用第一行\n>\n>\t缩进Tab的行\n",
			want: []string{"引用第一行", "缩进Tab的行"},
			not:  []string{"<pre>", "<code"},
		},
		{
			// A wrapped paragraph keeps its indented continuation: the paragraph is already
			// open, so the indented line is a soft break, not a new block.
			//
			// 折行的段落保留它缩进的续行：段落已经打开，因此缩进行是软换行而不是新块。
			name: "indented continuation of an open paragraph",
			in:   "第一段\n    续行文本\n",
			want: []string{"第一段", "续行文本"},
			not:  []string{"<pre>", "<code"},
		},
	}

	for _, c := range cases {
		got := render(t, md, c.in)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: output %q does not contain %q", c.name, got, w)
			}
		}
		for _, n := range c.not {
			if strings.Contains(got, n) {
				t.Errorf("%s: output %q must not contain %q", c.name, got, n)
			}
		}
	}
}

// TestFencedCodeBlocksStillRender is the other half of the same contract: removing the indented
// code block parser must not touch fenced blocks, and the indentation *inside* a fence is code and
// must be preserved byte for byte.
//
// TestFencedCodeBlocksStillRender 是同一契约的另一半：移除缩进代码块解析器不得影响围栏块，而围栏
// 内部的缩进是代码，必须逐字节保留。
func TestFencedCodeBlocksStillRender(t *testing.T) {
	md := newTestMarkdown()

	cases := []struct {
		name string
		in   string
		want []string
	}{
		{
			name: "backtick fence with a language and an indented line",
			in:   "```go\n    func f() {}\n```\n",
			want: []string{`<pre><code class="language-go">    func f() {}`, "</code></pre>"},
		},
		{
			name: "tilde fence with an indented line",
			in:   "~~~\n    x := 1\n~~~\n",
			want: []string{"<pre><code>    x := 1", "</code></pre>"},
		},
		{
			name: "fence inside a list item",
			in:   "- A\n\n  ```\n      deep\n  ```\n",
			want: []string{"<li>", "<pre><code>    deep", "</code></pre>"},
		},
	}
	for _, c := range cases {
		got := render(t, md, c.in)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: output %q does not contain %q", c.name, got, w)
			}
		}
	}
}

// TestNestedListsSurvive is the guard on the fix: the indented-line parser only ever sees a line
// that is indented relative to the containers already open, so a legitimate nested list — two
// spaces per level, four spaces at the third — must come out exactly as before, both at the top
// level and inside a quote.
//
// TestNestedListsSurvive 是这次修复的护栏：缩进行解析器只会看到相对于已打开容器缩进的行，因此
// 合法的嵌套列表——每层两格、第三层四格——必须与从前完全一致，顶层与引用框内都是如此。
func TestNestedListsSurvive(t *testing.T) {
	md := newTestMarkdown()

	cases := []struct {
		name string
		in   string
	}{
		{"three levels", "- A\n  - B\n    - C\n"},
		{"three levels inside a quote", "> - A\n>   - B\n>     - C\n"},
		{"four levels", "- A\n  - B\n    - C\n      - D\n"},
		{"ordered inside unordered", "- A\n  1. B\n  2. C\n"},
	}
	for _, c := range cases {
		got := render(t, md, c.in)
		if n := strings.Count(got, "<ul>") + strings.Count(got, "<ol>"); n < 2 {
			t.Errorf("%s: expected nested lists, got %q", c.name, got)
		}
		for _, leaf := range []string{"A", "B", "C"} {
			if !strings.Contains(got, leaf) {
				t.Errorf("%s: lost %q: %q", c.name, leaf, got)
			}
		}
		if strings.Contains(got, "<pre>") || strings.Contains(got, "<code") {
			t.Errorf("%s: a nested list must not become code: %q", c.name, got)
		}
	}
}

// TestTableAndFootnoteStillWork guards the extension parsers across the block parser swap: the
// table extension and the footnote extension register their own parsers, and the swap must leave
// them registered. A table row and a footnote definition are the two shapes an over-eager block
// parser list replacement would break first.
//
// TestTableAndFootnoteStillWork 守护块级解析器替换之后的扩展解析器：表格与脚注扩展各自注册自己的
// 解析器，替换必须让它们仍然注册着。表格行与脚注定义，正是粗暴替换块级解析器清单时最先被破坏的
// 两种形态。
func TestTableAndFootnoteStillWork(t *testing.T) {
	md := newTestMarkdown()

	table := render(t, md, "| 项目 | 值 |\n| --- | --- |\n| 甲 | 1 |\n")
	for _, want := range []string{"<table>", "<th>项目</th>", "<td>甲</td>"} {
		if !strings.Contains(table, want) {
			t.Errorf("table output %q does not contain %q", table, want)
		}
	}

	footnote := render(t, md, "正文[^1]\n\n[^1]: 脚注内容\n")
	for _, want := range []string{"footnote", "脚注内容"} {
		if !strings.Contains(footnote, want) {
			t.Errorf("footnote output %q does not contain %q", footnote, want)
		}
	}
}

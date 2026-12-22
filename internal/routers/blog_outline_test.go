package routers

import (
	"bytes"
	"fmt"
	"html/template"
	"strings"
	"testing"
)

// TestExtractTOCItemsKeepsHierarchy pins the two fields the folded outline renders from.
//
// ParentID is what lets the template group an h3/h4 under the h2 it belongs to, and the grouping
// falls back to "nearest preceding h2" when it is missing — so a wrong ParentID would not fail
// loudly, it would silently file a section under the wrong chapter.
//
// TestExtractTOCItemsKeepsHierarchy 钉住折叠大纲渲染所依赖的两个字段。
//
// ParentID 正是模板把 h3/h4 归到所属 h2 之下的依据，而缺少它时分组会退回「最近的前一个 h2」——
// 因此错误的 ParentID 不会大声失败，它只会静默地把一节归到错的章节下面。
func TestExtractTOCItemsKeepsHierarchy(t *testing.T) {
	body := `<h2 id="第一章">第一章 绪论</h2>` +
		`<h3 id="1-1-历史">1.1 历史</h3>` +
		`<h4 id="1-1-1-起源">1.1.1 起源</h4>` +
		`<h2 id="第二章">第二章 接诊</h2>` +
		`<h3 id="2-1-问诊">2.1 问诊</h3>`

	items, html := extractTOCItems(body)
	if html != body {
		t.Errorf("正文被改写了\n  实际: %s\n  期望: %s", html, body)
	}
	want := []struct {
		id, parent string
		level      int
	}{
		{"第一章", "", 2},
		{"1-1-历史", "第一章", 3},
		// h4 hangs under the nearest h3, not under the h2: three levels are a real hierarchy in a
		// lecture note, and filing 1.1.1 beside 1.1 is what made the outline lose its structure.
		//
		// h4 挂在最近的 h3 下面、而不是 h2 下面：讲义笔记里的三层是真实的层级，
		// 把 1.1.1 归到 1.1 旁边正是大纲丢掉结构的原因。
		{"1-1-1-起源", "1-1-历史", 4},
		{"第二章", "", 2},
		{"2-1-问诊", "第二章", 3},
	}
	if len(items) != len(want) {
		t.Fatalf("条目数 = %d，期望 %d: %+v", len(items), len(want), items)
	}
	for i, w := range want {
		if items[i].ID != w.id || items[i].ParentID != w.parent || items[i].Level != w.level {
			t.Errorf("第 %d 条 = {%s parent=%q level=%d}，期望 {%s parent=%q level=%d}",
				i+1, items[i].ID, items[i].ParentID, items[i].Level, w.id, w.parent, w.level)
		}
	}
}

// TestExtractTOCNoCap: the old regex was capped at 80 headings, which silently truncated exactly
// the long lecture notes an outline exists for.
//
// The count is deliberately well past 80 and includes h4s, so a future cap of any of the plausible
// sizes fails here rather than on a reader's screen.
//
// TestExtractTOCNoCap：旧正则限制在 80 个标题，而这恰好会静默截断大纲存在的理由——长讲义。
//
// 数量刻意远超 80，并包含 h4，使任何可能的新上限都在这里失败，而不是在读者的屏幕上。
func TestExtractTOCNoCap(t *testing.T) {
	var b strings.Builder
	const n = 120
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, `<h2 id="s-%d">第%d节</h2>`, i, i+1)
		fmt.Fprintf(&b, `<h4 id="s-%d-1">第%d节的小点</h4>`, i, i+1)
	}
	items, _ := extractTOCItems(b.String())
	if len(items) != n*2 {
		t.Fatalf("条目数 = %d，期望 %d（%d 个 h2 + %d 个 h4）", len(items), n*2, n, n)
	}
	if items[len(items)-1].ID != fmt.Sprintf("s-%d-1", n-1) {
		t.Errorf("末条 = %q，期望最后一个小节", items[len(items)-1].ID)
	}
}

// TestExtractTOCRefsSectionIsSingleLastItem: the reference block collapses to one entry and nothing
// after it enters the outline — but its HTML still has to render.
//
// The failure this guards against is visible only on long notes: the outline's last third becomes a
// list of link names, and the reader loses the shape of the argument they were following.
//
// TestExtractTOCRefsSectionIsSingleLastItem：参考区收敛成一条，其后的任何标题都不进大纲——
// 但它的 HTML 仍然必须渲染。
//
// 它守卫的故障只在长笔记上可见：大纲最后三分之一变成一串链接名，读者丢失了他正在跟的那条论证的形状。
func TestExtractTOCRefsSectionIsSingleLastItem(t *testing.T) {
	body := `<h2 id="正文一">正文一</h2>` +
		`<p>正文</p>` +
		`<h2 id="refs">📚 延伸串联与站内参考</h2>` +
		`<h3 id="ref-a">另一篇笔记</h3>` +
		`<h3 id="ref-b">还有一篇</h3>` +
		`<h4 id="ref-c">更深一层</h4>`

	items, html := extractTOCItems(body)
	if html != body {
		t.Errorf("正文被改写了，参考区之后的内容也应当原样保留\n  实际: %s", html)
	}
	if len(items) != 2 {
		t.Fatalf("条目数 = %d，期望 2（正文一 + 参考区）: %+v", len(items), items)
	}
	if !items[1].IsRefsSection {
		t.Errorf("末条 IsRefsSection = false，期望 true: %+v", items[1])
	}
	if items[0].IsRefsSection {
		t.Errorf("正文小节被标成了参考区: %+v", items[0])
	}
	if items[1].ID != "refs" {
		t.Errorf("末条 = %q，期望 refs", items[1].ID)
	}
}

// TestExtractTOCRefsSectionMatchesDecoratedTitle: the marker is a substring because the author
// decorates the heading, and an exact match would miss it by one emoji.
//
// TestExtractTOCRefsSectionMatchesDecoratedTitle：标记按子串匹配，因为作者会装饰标题，
// 精确匹配会因为一个 emoji 而错过它。
func TestExtractTOCRefsSectionMatchesDecoratedTitle(t *testing.T) {
	for _, title := range []string{
		"延伸串联与站内参考",
		"📚 延伸串联与站内参考",
		"## 延伸串联与站内参考（自动生成）",
	} {
		body := `<h2 id="refs">` + title + `</h2><h3 id="after">之后</h3>`
		items, _ := extractTOCItems(body)
		if len(items) != 1 || !items[0].IsRefsSection {
			t.Errorf("%q: 大纲 = %+v，期望只有一条且标为参考区", title, items)
		}
	}
}

// TestTOCShouldFold pins the hierarchy-based fold rule (Req 4): flat outlines never fold
// regardless of length, whereas any outline with nested child headings folds to the highest level.
//
// TestTOCShouldFold 钉住基于层级的折叠规则（需求 4）：无论篇幅多长，只有单一平级标题时都不折叠；
// 只要存在嵌套子标题层级就折叠到最高标题层级。
func TestTOCShouldFold(t *testing.T) {
	mkFlat := func(n int) []tocItem {
		out := make([]tocItem, n)
		for i := range out {
			out[i] = tocItem{ID: fmt.Sprintf("s-%d", i), Text: "小节", Level: 2}
		}
		return out
	}
	if tocShouldFold(mkFlat(5)) {
		t.Error("五行平级大纲不该折叠")
	}
	if tocShouldFold(mkFlat(26)) {
		t.Error("平级无子标题的大纲（26 行）也不该折叠")
	}
	if tocShouldFold(mkFlat(120)) {
		t.Error("全为 H2 无子标题的长讲义没有可折叠子级")
	}
	withSubH2 := []tocItem{
		{ID: "c1", Text: "章", Level: 2},
		{ID: "c1-1", Text: "节", Level: 3, ParentID: "c1"},
	}
	if !tocShouldFold(withSubH2) {
		t.Error("包含 H2->H3 子标题时必须折叠")
	}
	withSubH3 := []tocItem{
		{ID: "s1", Text: "节", Level: 3},
		{ID: "s1-1", Text: "点", Level: 4, ParentID: "s1"},
	}
	if !tocShouldFold(withSubH3) {
		t.Error("最高级为 H3 且有 H4 子级时也必须折叠")
	}
}

// TestExtractTOCKeepsHeadingIDsAfterWidening: the h4 support must not have broken the anchors the
// existing tests pin — the ids are read back out of the body, never recomputed.
//
// TestExtractTOCKeepsHeadingIDsAfterWidening：h4 支持不能破坏既有测试钉住的锚点——
// id 是从正文里回读的，从不重新计算。
func TestExtractTOCKeepsHeadingIDsAfterWidening(t *testing.T) {
	body := `<h2 id="1-牙发育异常">1. 牙发育异常</h2><p>正文</p>` +
		`<h3 id="b-step-1">步骤</h3><p>更多</p>` +
		`<h4 id="deep">更深</h4>` +
		`<h2 id="s-9">已经是兜底形态的标题</h2>`

	toc, html := extractTOC(body)
	if html != body {
		t.Errorf("正文被改写了: %s", html)
	}
	want := []string{"1-牙发育异常", "b-step-1", "deep", "s-9"}
	if len(toc) != len(want) {
		t.Fatalf("大纲条目数 = %d，期望 %d: %+v", len(toc), len(want), toc)
	}
	for i, id := range want {
		if toc[i].ID != id {
			t.Errorf("第 %d 条锚点 = %q，期望 %q", i+1, toc[i].ID, id)
		}
	}
	if toc[2].Level != 4 {
		t.Errorf("h4 的层级 = %d，期望 4", toc[2].Level)
	}
}

// TestBlogTOCGroupsThreeLevels pins the recursive outline: an h4 lives under its h3, and an h3
// with no h4 has no children — which is the condition the template uses to decide whether to draw
// a fold caret. A leaf that still renders a caret is a button that folds nothing.
//
// TestBlogTOCGroupsThreeLevels 钉住递归大纲：h4 挂在它的 h3 下，而没有 h4 的 h3 没有子节点——
// 这正是模板用来判断是否画折叠箭的条件。一个仍然画箭头的叶子，就是一个什么都不折的按钮。
func TestBlogTOCGroupsThreeLevels(t *testing.T) {
	body := `<h2 id="a">A</h2>` +
		`<h3 id="a1">A1</h3>` +
		`<h4 id="a1x">A1x</h4>` +
		`<h3 id="a2">A2</h3>` +
		`<h3 id="a3">A3</h3>` +
		`<h4 id="a3x">A3x</h4>`

	items, _ := extractTOCItems(body)
	groups := blogTOCGroups(items)
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want 1", len(groups))
	}
	top := groups[0]
	if len(top.Children) != 3 {
		t.Fatalf("h2 children = %d, want 3 h3s", len(top.Children))
	}

	a1, a2, a3 := top.Children[0], top.Children[1], top.Children[2]
	if a1.Entry.ID != "a1" || len(a1.Children) != 1 || a1.Children[0].Entry.ID != "a1x" {
		t.Errorf("a1 subtree = %+v, want one child a1x", a1.Children)
	}
	if len(a2.Children) != 0 {
		t.Errorf("a2 is a leaf h3 but has %d children (would draw an empty caret)", len(a2.Children))
	}
	if len(a3.Children) != 1 || a3.Children[0].Entry.ID != "a3x" {
		t.Errorf("a3 subtree = %+v, want one child a3x", a3.Children)
	}

	// The template view carries the panel's fold state, because a {{define}}d template cannot see
	// `$`. Folded renders every branch closed; unfolded renders every branch open.
	//
	// 模板视图携带面板的折叠状态，因为 {{define}} 模板看不到 `$`。折叠时每枝渲染为收起，
	// 未折叠时每枝渲染为展开。
	folded := tocNodeViews(blogTOCTree(items), false)
	if folded[0].Open || folded[0].Children[0].Open || folded[0].Children[0].Children[0].Open {
		t.Error("folded view rendered a branch open")
	}
	open := tocNodeViews(blogTOCTree(items), true)
	if !open[0].Open || !open[0].Children[0].Open {
		t.Error("unfolded view rendered a branch closed")
	}
}

// TestExtractTOCUnescapesEntitiesOnce guards the Stage 2 browser report: Goldmark escapes quotes
// inside heading text (" becomes &quot;), and extractTOCItems used to keep that entity in Text.
// html/template then escaped the ampersand a second time, so the outline showed a literal
// `&quot;` instead of a quotation mark. The fix is to unescape once in the extractor so the
// template's escaping is the only one the page ever applies.
//
// TestExtractTOCUnescapesEntitiesOnce 守住 Stage 2 浏览器实测的反馈：Goldmark 会转义标题文本里的
// 引号（" 变成 &quot;），而 extractTOCItems 曾把那个实体留在 Text 里。html/template 随后把 & 再转义
// 一次，于是大纲显示的是字面量 `&quot;` 而不是引号。修法是在提取器里反转义一次，使模板的转义成为
// 页面唯一施加的那一次。
func TestExtractTOCUnescapesEntitiesOnce(t *testing.T) {
	body := `<h2 id="a">A</h2><h3 id="s1">1. 摊开&quot;检测面&quot;</h3>`
	items, _ := extractTOCItems(body)
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	if items[1].Text != `1. 摊开"检测面"` {
		t.Fatalf("heading text = %q, want unescaped quotes", items[1].Text)
	}

	var buf bytes.Buffer
	if err := blogPostTmpl.Execute(&buf, blogPostView{
		Title:     "t",
		SiteName:  "s",
		PostTitle: "标题",
		Body:      template.HTML(`<div class="post-body">` + body + `</div>`),
		TOC:       items,
		TOCGroups: blogTOCGroups(items),
	}); err != nil {
		t.Fatalf("template render failed: %v", err)
	}
	out := buf.String()
	if strings.Contains(out, "&amp;quot;") {
		t.Error("outline double-escaped the heading quotes (&amp;quot;)")
	}
	// html/template renders the quote as &#34; (or a raw quote in text context); either way the
	// visible text must be the quotation mark, not an entity name.
	// html/template 把引号渲染成 &#34;（或文本上下文里的裸引号）；无论哪种，可见文本必须是引号本身，
	// 而不是实体名。
	if !strings.Contains(out, "1. 摊开&#34;检测面&#34;") && !strings.Contains(out, `1. 摊开"检测面"`) {
		t.Errorf("rendered outline does not contain the heading with quotes; got snippet around s1")
	}
}

// TestBlogTOCLeadingOrphanH3StaysTopLevel guards the outline tree when an article opens with an
// H3 before its first H2: the orphan stays a top-level row, and the later H2 still becomes a
// second top-level row with its own children.
//
// TestBlogTOCLeadingOrphanH3StaysTopLevel 守住「首个 H2 之前先出现孤立 H3」的大纲树：
// 孤立 H3 留在顶层，后面的 H2 仍成为第二个顶层项并拥有自己的子级。
func TestBlogTOCLeadingOrphanH3StaysTopLevel(t *testing.T) {
	items := []tocEntry{
		{ID: "a", Text: "先出现的三级标题", Level: 3},
		{ID: "b", Text: "二级标题", Level: 2},
		{ID: "b1", Text: "三级小节", Level: 3, ParentID: "b"},
		{ID: "b1x", Text: "四级小节", Level: 4, ParentID: "b1"},
	}
	groups := blogTOCGroups(items)
	if len(groups) != 2 {
		t.Fatalf("groups = %d, want 2", len(groups))
	}
	if groups[0].Entry.ID != "a" || len(groups[0].Children) != 0 {
		t.Errorf("orphan H3 group = %+v, want top-level leaf a", groups[0])
	}
	if groups[1].Entry.ID != "b" || len(groups[1].Children) != 1 || groups[1].Children[0].Entry.ID != "b1" {
		t.Errorf("H2 group = %+v, want b with child b1", groups[1])
	}
	if len(groups[1].Children[0].Children) != 1 || groups[1].Children[0].Children[0].Entry.ID != "b1x" {
		t.Errorf("b1 children = %+v, want b1x", groups[1].Children[0].Children)
	}
	if !blogTOCShouldFold(items) {
		t.Error("outline with sub-headings should fold")
	}
}

// TestBlogTOCH3HighestLevel guards an article whose highest heading is H3: every H3 becomes a
// top-level root and its H4s fold underneath it.
//
// TestBlogTOCH3HighestLevel 守住最高标题只有 H3 的文章：每个 H3 都是顶层根，H4 收在它下面。
func TestBlogTOCH3HighestLevel(t *testing.T) {
	items := []tocEntry{
		{ID: "a", Text: "第一节", Level: 3},
		{ID: "a1", Text: "小节一", Level: 4, ParentID: "a"},
		{ID: "b", Text: "第二节", Level: 3},
		{ID: "b1", Text: "小节二", Level: 4, ParentID: "b"},
	}
	groups := blogTOCGroups(items)
	if len(groups) != 2 {
		t.Fatalf("groups = %d, want 2 top-level H3s", len(groups))
	}
	for i, want := range []struct{ id, child string }{{"a", "a1"}, {"b", "b1"}} {
		g := groups[i]
		if g.Entry.ID != want.id || len(g.Children) != 1 || g.Children[0].Entry.ID != want.child {
			t.Errorf("group %d = %+v, want %s with child %s", i, g, want.id, want.child)
		}
	}
	if !blogTOCShouldFold(items) {
		t.Error("H3-highest-level outline with H4 children should fold")
	}
}

// TestBlogTOCShouldFoldShortWithSubheadings pins the hierarchy-based fold rule: even a short
// outline folds when it has sub-headings, while a long flat outline has nothing to fold.
//
// TestBlogTOCShouldFoldShortWithSubheadings 固定基于层级的折叠规则：短大纲只要有子标题就折叠，
// 而很长的扁平大纲无物可折。
func TestBlogTOCShouldFoldShortWithSubheadings(t *testing.T) {
	short := []tocEntry{
		{ID: "a", Text: "一", Level: 2},
		{ID: "a1", Text: "1.1", Level: 3, ParentID: "a"},
	}
	if !blogTOCShouldFold(short) {
		t.Error("short outline with a sub-heading should fold")
	}
	flat := []tocEntry{
		{ID: "a", Text: "一", Level: 2},
		{ID: "b", Text: "二", Level: 2},
		{ID: "c", Text: "三", Level: 2},
	}
	if blogTOCShouldFold(flat) {
		t.Error("flat outline has nothing to fold")
	}
}

// TestBlogTOCH3FirstWithTrailingH2Refs pins articles whose main sections are H3s while only a
// closing reference heading uses H2: sibling H3s before the H2 must remain separate top-level items
// instead of nesting under the first H3, and any H4s still nest cleanly under their owning H3.
func TestBlogTOCH3FirstWithTrailingH2Refs(t *testing.T) {
	items := []tocEntry{
		{ID: "s1", Text: "第一步", Level: 3},
		{ID: "s1a", Text: "1.1 检查", Level: 4, ParentID: "s1"},
		{ID: "s2", Text: "第二步", Level: 3},
		{ID: "s3", Text: "第三步", Level: 3},
		{ID: "refs", Text: "📚 延伸串联与站内参考", Level: 2, IsRefsSection: true},
	}
	tree := blogTOCTree(items)
	if len(tree) != 4 {
		t.Fatalf("top roots = %d, want 4 (s1, s2, s3, refs): %+v", len(tree), tree)
	}
	if tree[0].Entry.ID != "s1" || len(tree[0].Children) != 1 || tree[0].Children[0].Entry.ID != "s1a" {
		t.Fatalf("s1 children = %+v, want only [s1a]", tree[0].Children)
	}
	if tree[1].Entry.ID != "s2" || len(tree[1].Children) != 0 {
		t.Fatalf("s2 = %+v, want leaf top-level item", tree[1])
	}
	if tree[2].Entry.ID != "s3" || tree[3].Entry.ID != "refs" {
		t.Fatalf("trailing order = %s, %s, want s3, refs", tree[2].Entry.ID, tree[3].Entry.ID)
	}
	if !blogTOCShouldFold(items) {
		t.Error("expected fold=true when s1 owns H4 child s1a")
	}
	flatWithRefs := []tocEntry{
		{ID: "s1", Text: "第一步", Level: 3},
		{ID: "s2", Text: "第二步", Level: 3},
		{ID: "refs", Text: "📚 延伸串联与站内参考", Level: 2, IsRefsSection: true},
	}
	if blogTOCShouldFold(flatWithRefs) {
		t.Error("sibling H3s + trailing H2 without deeper children should not fold")
	}
}

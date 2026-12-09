package routers

import (
	"fmt"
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
		{"1-1-1-起源", "第一章", 4},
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

// TestTOCShouldFold pins the threshold's two sides, because both mistakes are cheap to make and
// both are visible: folding a five-row outline hides what was already on screen, and never folding
// a long one pushes the article below the fold.
//
// TestTOCShouldFold 钉住阈值两侧，因为两种错误都很容易犯、也都很显眼：
// 折叠一份五行的大纲会把本来就在屏幕上的东西藏起来，而永不折叠长大纲会把正文挤到首屏之外。
func TestTOCShouldFold(t *testing.T) {
	mk := func(n int) []tocItem {
		out := make([]tocItem, n)
		for i := range out {
			out[i] = tocItem{ID: fmt.Sprintf("s-%d", i), Text: "小节", Level: 2}
		}
		return out
	}
	if tocShouldFold(mk(5)) {
		t.Error("五行的大纲不该折叠")
	}
	if tocShouldFold(mk(25)) {
		t.Error("正好 25 行不该折叠（阈值是「超过」）")
	}
	if !tocShouldFold(mk(26)) {
		t.Error("26 行应当折叠")
	}
	if !tocShouldFold(mk(120)) {
		t.Error("长讲义必须折叠")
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

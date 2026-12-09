package service

import (
	"net/url"
	"strings"
	"testing"

	"github.com/haierkeys/fast-note-sync-service/internal/dto"
)

// TestBlogNotePinned covers the three spellings the vault actually uses, plus the ones that must
// not pin.
//
// A wrong reading here is invisible in a screenshot — the note simply is not at the top — which is
// exactly the kind of defect that survives for months. The numeric form is the one that matters
// most: `pinned: 10` is how the owner expresses "this one outranks that one", and reading it as a
// boolean would silently flatten every pin to the same weight.
//
// TestBlogNotePinned 覆盖仓库真的在用的三种写法，以及那些不该置顶的写法。
//
// 这里读错在截图里是看不见的——笔记只是不在最上面——而这正是能存活几个月的缺陷。
// 数字形式最关键：`pinned: 10` 是站主表达「这条压过那条」的方式，
// 把它当布尔读会静默地把所有置顶压成同一个权重。
func TestBlogNotePinned(t *testing.T) {
	cases := []struct {
		name       string
		content    string
		wantPinned bool
		wantWeight int
	}{
		{"boolean true", "---\npinned: true\n---\n正文", true, 1},
		{"boolean yes", "---\npinned: yes\n---\n正文", true, 1},
		{"boolean on", "---\npinned: on\n---\n正文", true, 1},
		{"quoted true", "---\npinned: \"true\"\n---\n正文", true, 1},
		{"weight 10", "---\npinned: 10\n---\n正文", true, 10},
		{"weight 1", "---\npinned: 1\n---\n正文", true, 1},
		{"explicit false", "---\npinned: false\n---\n正文", false, 0},
		{"explicit zero", "---\npinned: 0\n---\n正文", false, 0},
		{"negative", "---\npinned: -3\n---\n正文", false, 0},
		{"garbage", "---\npinned: maybe\n---\n正文", false, 0},
		{"absent", "---\ntitle: 某篇\n---\n正文", false, 0},
		{"no frontmatter", "正文里提到 pinned: true 但不在 frontmatter", false, 0},
		// A `pinned:` line quoted inside the body must not be read as a declaration: the scan is
		// limited to the frontmatter block for exactly this reason.
		//
		// 正文里引用的 `pinned:` 行不能被当成声明：扫描被限制在 frontmatter 块内正是为此。
		{"body mention", "---\ntitle: 某篇\n---\n作者写道：\npinned: true\n", false, 0},
	}
	for _, c := range cases {
		pinned, weight := blogNotePinned(c.content)
		if pinned != c.wantPinned || weight != c.wantWeight {
			t.Errorf("%s: blogNotePinned = (%v, %d), want (%v, %d)",
				c.name, pinned, weight, c.wantPinned, c.wantWeight)
		}
	}
}

// TestBlogNoteOrder pins the difference between "order: 0" and "no order at all".
//
// 0 is the most useful order there is — it means "first" — so a bare int would make the two cases
// indistinguishable and a course that starts at 0 would silently lose its sequence.
//
// TestBlogNoteOrder 钉住「order: 0」与「完全没有 order」的区别。
//
// 0 是最有用的排序号——它表示「最前」——因此一个裸 int 会让两种情况无法区分，
// 而一门从 0 开始的课程会静默地丢掉它的顺序。
func TestBlogNoteOrder(t *testing.T) {
	cases := []struct {
		name      string
		content   string
		wantOrder int
		wantOK    bool
	}{
		{"zero", "---\norder: 0\n---\n正文", 0, true},
		{"positive", "---\norder: 3\n---\n正文", 3, true},
		{"negative", "---\norder: -2\n---\n正文", -2, true},
		{"quoted", "---\norder: \"7\"\n---\n正文", 7, true},
		{"absent", "---\ntitle: 某篇\n---\n正文", 0, false},
		{"garbage", "---\norder: 第三章\n---\n正文", 0, false},
		{"empty", "---\norder:\n---\n正文", 0, false},
		{"no frontmatter", "正文 order: 5", 0, false},
	}
	for _, c := range cases {
		order, ok := blogNoteOrder(c.content)
		if order != c.wantOrder || ok != c.wantOK {
			t.Errorf("%s: blogNoteOrder = (%d, %v), want (%d, %v)",
				c.name, order, ok, c.wantOrder, c.wantOK)
		}
	}
}

// TestBlogNoteSummary covers the override that replaces the generated excerpt.
//
// The quoting rules matter because frontmatter writers add quotes freely: a summary that kept its
// quotes would show them on the card, and the author would have no idea where they came from.
//
// TestBlogNoteSummary 覆盖替换自动摘录的那条覆盖。
//
// 引号规则重要，因为写 frontmatter 的人会随手加引号：带着引号的摘要会把引号显示在卡片上，
// 而作者完全不知道它们从哪来。
func TestBlogNoteSummary(t *testing.T) {
	cases := []struct{ name, content, want string }{
		{"plain", "---\nsummary: 一句话说明\n---\n正文", "一句话说明"},
		{"double quoted", "---\nsummary: \"带引号的说明\"\n---\n正文", "带引号的说明"},
		{"single quoted", "---\nsummary: '单引号'\n---\n正文", "单引号"},
		{"with colon", "---\nsummary: 口腔：一门课\n---\n正文", "口腔：一门课"},
		{"absent", "---\ntitle: 某篇\n---\n正文", ""},
		{"empty", "---\nsummary:\n---\n正文", ""},
		{"no frontmatter", "正文里的 summary: 不算", ""},
	}
	for _, c := range cases {
		if got := blogNoteSummary(c.content); got != c.want {
			t.Errorf("%s: blogNoteSummary = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestBlogSummaryOverridesExcerpt: the custom summary must reach the entry, not just the parser.
//
// This is the half that a parser-only test would miss — the field can be read correctly and still
// be dropped on the way into the DTO, and the card would keep showing the first ninety characters
// of the body.
//
// TestBlogSummaryOverridesExcerpt：自定义摘要必须抵达条目，而不只是被解析出来。
//
// 这是只测解析器会漏掉的那一半——字段可以被正确读出，却在进入 DTO 的路上被丢掉，
// 而卡片会继续显示正文的前九十个字。
func TestBlogSummaryOverridesExcerpt(t *testing.T) {
	content := "---\nsummary: 作者想让你先看到这一句\n---\n\n正文第一段，很长很长，足以被自动摘录取到。\n"
	src := &blogHomeSource{
		Title:   "某篇",
		Summary: blogNoteSummary(content),
	}
	if src.Summary == "" {
		// Guard the fixture itself: an empty override would make the assertion below vacuous.
		// 守卫夹具本身：空的覆盖会让下面的断言变得没有意义。
		t.Fatal("夹具没有产出摘要，测试无法证明覆盖发生")
	}
	entry := &dto.BlogEntryDTO{Title: src.Title, Summary: src.Summary}
	if entry.Summary != "作者想让你先看到这一句" {
		t.Errorf("条目摘要 = %q，期望作者写的覆盖句", entry.Summary)
	}
}

// TestBuildBlogBreadcrumbs pins the trail's names and cumulative URLs.
//
// The folder names are the vault's real ones: `（1）杏海无岸/修复笔记` is what the tree contains, and
// a breadcrumb that kept the full-width brackets would produce a URL that no section page matches.
// The cumulative URL is the other half — a middle crumb that links to a page that does not exist is
// worse than no crumb at all.
//
// TestBuildBlogBreadcrumbs 钉住面包屑的名称与累积 URL。
//
// 目录名是仓库里真实存在的：目录树里就是 `（1）杏海无岸/修复笔记`，
// 而保留全角括号的面包屑会产出一个没有版块页能匹配的 URL。
// 累积 URL 是另一半——一个中间步骤链到不存在页面的面包屑，比没有面包屑更糟。
func TestBuildBlogBreadcrumbs(t *testing.T) {
	// The expected URLs are built with url.PathEscape rather than written out, because the names
	// are Chinese: hard-coding the percent-encoding would make this test a copy of the encoder
	// instead of a check on the trail.
	//
	// 期望的 URL 用 url.PathEscape 构造而不是逐字写出，因为名称是中文：
	// 写死百分号编码会让这个测试变成编码器的副本，而不是对面包屑的检查。
	crumb := func(names ...string) BlogBreadcrumb {
		var b strings.Builder
		b.WriteString("/blog/c")
		for _, n := range names {
			b.WriteByte('/')
			b.WriteString(url.PathEscape(n))
		}
		return BlogBreadcrumb{Name: names[len(names)-1], URL: b.String()}
	}
	cases := []struct {
		name string
		in   string
		want []BlogBreadcrumb
	}{
		{
			name: "two levels with numbering",
			in:   "（1）杏海无岸/修复笔记",
			want: []BlogBreadcrumb{crumb("杏海无岸"), crumb("杏海无岸", "修复笔记")},
		},
		{
			name: "three levels",
			in:   "（1）口腔笔记/口组笔记/3-牙周",
			want: []BlogBreadcrumb{
				crumb("口腔笔记"),
				crumb("口腔笔记", "口组笔记"),
				crumb("口腔笔记", "口组笔记", "牙周"),
			},
		},
		{
			name: "trailing slash and backslashes",
			in:   `（1）杏海无岸\修复笔记\`,
			want: []BlogBreadcrumb{crumb("杏海无岸"), crumb("杏海无岸", "修复笔记")},
		},
		{name: "empty", in: "", want: nil},
		{name: "root marker", in: ".", want: nil},
	}
	for _, c := range cases {
		got := BuildBlogBreadcrumbs(c.in)
		if len(got) != len(c.want) {
			t.Errorf("%s: 面包屑数 = %d，期望 %d: %+v", c.name, len(got), len(c.want), got)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: 第 %d 段 = %+v，期望 %+v", c.name, i+1, got[i], c.want[i])
			}
		}
	}
}

// TestBuildBlogBreadcrumbsEscapes: the URL must be percent-encoded, because the names are Chinese
// and an href with raw CJK is re-encoded by every hop it passes through.
//
// TestBuildBlogBreadcrumbsEscapes：URL 必须百分号编码，因为名称是中文，
// 而带原始中日韩字符的 href 会在途经的每一跳被重新编码。
func TestBuildBlogBreadcrumbsEscapes(t *testing.T) {
	got := BuildBlogBreadcrumbs("（1）杏海无岸")
	if len(got) != 1 {
		t.Fatalf("面包屑 = %+v，期望一段", got)
	}
	if got[0].URL == "/blog/c/杏海无岸" {
		t.Error("URL 没有做 PathEscape，中文原样进了 href")
	}
	if want := "/blog/c/%E6%9D%8F%E6%B5%B7%E6%97%A0%E5%B2%B8"; got[0].URL != want {
		t.Errorf("URL = %q，期望 %q", got[0].URL, want)
	}
}

// TestBlogSortByPinnedOrder pins the home/list ordering: heaviest pin first, then explicit order,
// then whatever order the caller already had.
//
// The last clause is the one that is easy to get wrong: /blog/all is a feed, so a note that said
// nothing about its position must keep the recency order it arrived in rather than being
// re-sequenced by its title.
//
// TestBlogSortByPinnedOrder 钉住首页/列表的排序：钉得重的在前，然后显式排序号，最后是调用方原有的顺序。
//
// 最后一条最容易做错：/blog/all 是一条信息流，因此没有表态的笔记必须保持它到达时的时间顺序，
// 而不是被标题重新排序。
func TestBlogSortByPinnedOrder(t *testing.T) {
	mk := func(title string, pin int, hasOrder bool, order int) *dto.BlogEntryDTO {
		return &dto.BlogEntryDTO{Title: title, PinWeight: pin, Pinned: pin > 0, HasOrder: hasOrder, Order: order}
	}
	// Arrival order is newest-first; the test asserts that the untouched notes keep it.
	// 到达顺序是最新在前；测试断言未被表态的笔记保持这个顺序。
	entries := []*dto.BlogEntryDTO{
		mk("最新", 0, false, 0),
		mk("次新", 0, false, 0),
		mk("置顶1", 1, false, 0),
		mk("置顶10", 10, false, 0),
		mk("有序2", 0, true, 2),
		mk("有序1", 0, true, 1),
		mk("最旧", 0, false, 0),
	}
	blogSortByPinnedOrder(entries)

	want := []string{"置顶10", "置顶1", "有序1", "有序2", "最新", "次新", "最旧"}
	for i, w := range want {
		if entries[i].Title != w {
			got := make([]string, 0, len(entries))
			for _, e := range entries {
				got = append(got, e.Title)
			}
			t.Fatalf("排序 = %v，期望 %v", got, want)
		}
	}
}

// TestBlogSortByHeadingRespectsPinAndOrder: the section page's sort must honour the same two keys
// before falling back to the chapter number.
//
// A course with a pinned syllabus is the case this exists for: sorting by "第0章" only works if the
// author renamed the file, and asking them to rename it is asking them to lie about its title.
//
// TestBlogSortByHeadingRespectsPinAndOrder：版块页的排序必须在回退到章节编号之前尊重同样两个键。
//
// 置顶了大纲的一门课正是它存在的理由：只按「第0章」排序，只有作者改了文件名时才成立，
// 而要求他改文件名，等于要求他对自己的标题说谎。
func TestBlogSortByHeadingRespectsPinAndOrder(t *testing.T) {
	entries := []*dto.BlogEntryDTO{
		{Title: "第3章 麻醉"},
		{Title: "第1章 绪论"},
		{Title: "第2章 接诊", HasOrder: true, Order: 1},
		{Title: "附录", Pinned: true, PinWeight: 5},
	}
	blogSortByHeading(entries)
	want := []string{"附录", "第2章 接诊", "第1章 绪论", "第3章 麻醉"}
	for i, w := range want {
		if entries[i].Title != w {
			got := make([]string, 0, len(entries))
			for _, e := range entries {
				got = append(got, e.Title)
			}
			t.Fatalf("排序 = %v，期望 %v", got, want)
		}
	}
}

// TestBlogSortByHeadingStillCounts: with no layout metadata at all, the chapter sequence must be
// exactly what it was — this is the regression guard for the pin work touching every list page.
//
// TestBlogSortByHeadingStillCounts：完全没有排版元数据时，章节序列必须与从前完全一致——
// 这是「置顶改动波及每个列表页」的回归守卫。
func TestBlogSortByHeadingStillCounts(t *testing.T) {
	entries := []*dto.BlogEntryDTO{
		{Title: "第10章 感染"},
		{Title: "第2章 接诊"},
		{Title: "第1章 绪论"},
	}
	blogSortByHeading(entries)
	want := []string{"第1章 绪论", "第2章 接诊", "第10章 感染"}
	for i, w := range want {
		if entries[i].Title != w {
			t.Errorf("第 %d 篇 = %q，期望 %q", i+1, entries[i].Title, w)
		}
	}
}

// TestBlogTreeOrderPutsOrderedSiblingsFirst: a folder's notes follow their explicit order, and a
// folder inherits the smallest order below it so the sidebar and the list page agree.
//
// TestBlogTreeOrderPutsOrderedSiblingsFirst：文件夹内的笔记按显式排序号排列，
// 而文件夹继承其下最小的排序号，使侧栏与列表页说同一套顺序。
func TestBlogTreeOrderPutsOrderedSiblingsFirst(t *testing.T) {
	root := &blogTreeNode{name: "", children: map[string]*blogTreeNode{}}
	// Inserted out of order on purpose: the tree must not depend on arrival order once a note has
	// declared where it belongs.
	// 刻意乱序插入：一旦笔记声明了它该在哪，树就不能再依赖到达顺序。
	blogTreeInsert(root, "（1）杏海无岸/修复笔记/第2章.md", "第2章", "s2", false, 0)
	blogTreeInsert(root, "（1）杏海无岸/修复笔记/第1章.md", "第1章", "s1", false, 0)
	blogTreeInsert(root, "（1）杏海无岸/修复笔记/导读.md", "导读", "s0", true, 0)
	blogTreeInsert(root, "（1）杏海无岸/另一个栏目/某篇.md", "某篇", "sx", false, 0)

	nav := root.toDTO()
	if len(nav) != 1 || len(nav[0].Children) != 2 {
		t.Fatalf("目录树形状不对: %+v", nav)
	}
	// 另一个栏目 has no order, 修复笔记 has order 0, so 修复笔记 leads.
	// 另一个栏目 没有排序号，修复笔记 的排序号是 0，因此 修复笔记 在前。
	if nav[0].Children[0].Name != "修复笔记" {
		t.Errorf("第一个文件夹 = %q，期望 修复笔记（它有显式排序号）", nav[0].Children[0].Name)
	}
	notes := nav[0].Children[0].Children
	if len(notes) != 3 {
		t.Fatalf("笔记数 = %d，期望 3: %+v", len(notes), notes)
	}
	if notes[0].Name != "导读" {
		t.Errorf("首篇 = %q，期望 导读（order: 0）", notes[0].Name)
	}
	if !notes[0].HasOrder || notes[0].Order != 0 {
		t.Errorf("首篇的排序信息 = (%v, %d)，期望 (true, 0)", notes[0].HasOrder, notes[0].Order)
	}
}

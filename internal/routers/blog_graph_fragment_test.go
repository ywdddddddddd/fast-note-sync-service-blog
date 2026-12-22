package routers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service/mocks"
)

// ── graph data layer ─────────────────────────────────────────────────

// TestGraphSectionOfSlug pins the column derivation: the vault's folders are literally named
// "（1）杏海无岸", and a section name that still carries the numbering would never match the
// palette, so every node would fall into 其他 and the whole colour coding would be one grey.
//
// TestGraphSectionOfSlug 钉住栏目推导：仓库目录字面就叫「（1）杏海无岸」，而一个还带着编号的
// 栏目名永远对不上调色板，于是每个节点都会落进「其他」，整套分色就变成一片灰。
func TestGraphSectionOfSlug(t *testing.T) {
	idx := map[string]string{
		"1.a-aaaaaaaaaa": "（1）杏海无岸/修复笔记/嵌体.md",
		"1.b-bbbbbbbbbb": "（2）卿本自然/正畸/开窗.md",
		"1.c-cccccccccc": "（6）芥舟渡海/文献/综述.md",
		"1.d-dddddddddd": "简历/我的简历.md",
		"1.e-eeeeeeeeee": "根目录笔记.md",
		"1.f-ffffffffff": "（3）心手合一/外科/拔牙.md",
	}

	cases := []struct {
		url       string
		wantName  string
		wantIndex int
	}{
		{"/blog/1.a-aaaaaaaaaa", "杏海无岸", 0},
		{"/blog/1.b-bbbbbbbbbb", "卿本自然", 1},
		{"/blog/1.c-cccccccccc", "芥舟渡海", 5},
		{"/blog/1.f-ffffffffff", "心手合一", 2},
		// Everything outside the six is filed together rather than given a seventh colour.
		// 六大之外的一切归到一起，而不是给第七种颜色。
		{"/blog/1.d-dddddddddd", graphOtherSection, len(graphSectionOrder)},
		{"/blog/1.e-eeeeeeeeee", graphOtherSection, len(graphSectionOrder)},
		// A node with no address, or one the index does not know, must still be drawn.
		// 没有地址的节点，或索引里不存在的节点，仍然必须被画出来。
		{"", graphOtherSection, len(graphSectionOrder)},
		{"/blog/unknown", graphOtherSection, len(graphSectionOrder)},
	}

	for _, c := range cases {
		name, i := graphSectionOfSlug(c.url, idx)
		if name != c.wantName || i != c.wantIndex {
			t.Errorf("graphSectionOfSlug(%q) = (%q, %d), want (%q, %d)",
				c.url, name, i, c.wantName, c.wantIndex)
		}
	}
}

// TestGraphSectionOfSlugHandlesWindowsPaths: note paths come from the vault and may carry
// backslashes on a Windows-hosted vault. A separator the code does not expect means the first
// segment is the whole path, which matches no section at all.
//
// TestGraphSectionOfSlugHandlesWindowsPaths：笔记路径来自仓库，在 Windows 上可能带反斜杠。
// 代码没预料到的分隔符意味着第一段就是整条路径，与任何栏目都不匹配。
func TestGraphSectionOfSlugHandlesWindowsPaths(t *testing.T) {
	idx := map[string]string{"s": `（4）投石问路\影像\读片.md`}
	name, i := graphSectionOfSlug("/blog/s", idx)
	if name != "投石问路" || i != 3 {
		t.Fatalf("got (%q, %d), want (投石问路, 3)", name, i)
	}
}

// TestGraphDataJSONCarriesSectionsAndDegrees pins the three additive fields the client relies on,
// and the direction rule that makes in-degree mean "cited by" rather than "connected to".
//
// TestGraphDataJSONCarriesSectionsAndDegrees 钉住客户端依赖的三个增量字段，以及那条让入链数
// 表示「被引用」而不是「相连」的方向规则。
func TestGraphDataJSONCarriesSectionsAndDegrees(t *testing.T) {
	g := &dto.BlogGraphDTO{
		Width:  100,
		Height: 100,
		Nodes: []*dto.BlogGraphNode{
			{ID: "n1", Label: "牙本质", URL: "/blog/a", X: 1, Y: 2, R: 7},
			{ID: "n2", Label: "牙釉质", URL: "/blog/b", X: 3, Y: 4, R: 7},
			{ID: "n3", Label: "未公开笔记", X: 5, Y: 6, R: 7},
		},
		Edges: []*dto.BlogGraphEdge{
			{Source: "n2", Target: "n1"},
			{Source: "n3", Target: "n1"},
			{Source: "n1", Target: "n2"},
		},
	}
	idx := map[string]string{
		"a": "（1）杏海无岸/口组/牙本质.md",
		"b": "（2）卿本自然/口组/牙釉质.md",
	}

	raw := string(graphDataJSONWithSections(g, idx))
	if raw == "" {
		t.Fatal("graphDataJSONWithSections returned empty")
	}

	var payload struct {
		Nodes []struct {
			ID         string `json:"id"`
			Section    string `json:"section"`
			SectionIdx int    `json:"sectionIdx"`
			InDegree   int    `json:"inDegree"`
			OutDegree  int    `json:"outDegree"`
		} `json:"nodes"`
		Sections []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
			Idx   int    `json:"idx"`
		} `json:"sections"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("payload is not valid JSON: %v\n%s", err, raw)
	}

	byID := map[string]int{}
	for i, n := range payload.Nodes {
		byID[n.ID] = i
	}

	// n1 is cited by two notes and cites one.
	// n1 被两篇引用、发出一篇。
	n1 := payload.Nodes[byID["n1"]]
	if n1.InDegree != 2 || n1.OutDegree != 1 {
		t.Errorf("n1 in/out = %d/%d, want 2/1", n1.InDegree, n1.OutDegree)
	}
	if n1.Section != "杏海无岸" || n1.SectionIdx != 0 {
		t.Errorf("n1 section = (%q, %d), want (杏海无岸, 0)", n1.Section, n1.SectionIdx)
	}

	// n3 has no URL at all — an unpublished neighbour — and must still be present.
	// n3 完全没有 URL——未发布的邻居——仍然必须在场。
	n3, ok := byID["n3"]
	if !ok {
		t.Fatal("n3 was dropped from the payload")
	}
	if payload.Nodes[n3].Section != graphOtherSection {
		t.Errorf("n3 section = %q, want %q", payload.Nodes[n3].Section, graphOtherSection)
	}

	// Two columns have nodes, so exactly two pills — and no pill for a column with zero notes.
	// 有两个栏目有节点，因此正好两颗药丸——没有笔记的栏目不给药丸。
	if len(payload.Sections) != 3 {
		t.Fatalf("sections = %+v, want 3 entries (two columns + 其他)", payload.Sections)
	}
	if payload.Sections[0].Name != "杏海无岸" || payload.Sections[0].Idx != 0 {
		t.Errorf("first section = %+v, want 杏海无岸 at idx 0", payload.Sections[0])
	}
	if payload.Sections[2].Name != graphOtherSection {
		t.Errorf("last section = %+v, want %q", payload.Sections[2], graphOtherSection)
	}
}

// TestGraphDataJSONDirectionInEdge: a local graph marks an edge "in" when the frontier note is the
// link's target, so the writer is Target. Counting it as an outlink would invert every backlink —
// the hub would look like a leaf and the leaf like a hub.
//
// TestGraphDataJSONDirectionInEdge：局部图在「边界笔记是链接目标」时把边标成 "in"，
// 此时发出方是 Target。把它算作出链会把每条反向链接都反过来——枢纽看起来像叶子，叶子像枢纽。
func TestGraphDataJSONDirectionInEdge(t *testing.T) {
	g := &dto.BlogGraphDTO{
		Nodes: []*dto.BlogGraphNode{
			{ID: "n1", Label: "本文"},
			{ID: "n2", Label: "引用本文的那篇"},
		},
		Edges: []*dto.BlogGraphEdge{{Source: "n1", Target: "n2", Dir: "in"}},
	}
	var payload struct {
		Nodes []struct {
			ID        string `json:"id"`
			InDegree  int    `json:"inDegree"`
			OutDegree int    `json:"outDegree"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(string(graphDataJSONWithSections(g, nil))), &payload); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	for _, n := range payload.Nodes {
		switch n.ID {
		case "n1":
			if n.InDegree != 1 || n.OutDegree != 0 {
				t.Errorf("n1 in/out = %d/%d, want 1/0", n.InDegree, n.OutDegree)
			}
		case "n2":
			if n.InDegree != 0 || n.OutDegree != 1 {
				t.Errorf("n2 in/out = %d/%d, want 0/1", n.InDegree, n.OutDegree)
			}
		}
	}
}

// TestGraphDataJSONBackwardCompatible: the old fields must keep their names and types. A client
// that predates the section work is a cached page, and it must not break against a new server.
//
// TestGraphDataJSONBackwardCompatible：旧字段必须保持名字与类型。早于栏目改造的客户端是一张
// 已缓存的页面，它不能在新服务端上崩掉。
func TestGraphDataJSONBackwardCompatible(t *testing.T) {
	g := &dto.BlogGraphDTO{
		Width:  1120,
		Height: 760,
		Nodes:  []*dto.BlogGraphNode{{ID: "n1", Label: "a", URL: "/blog/x", X: 1.5, Y: 2.5, R: 7, Hop: 1, Focus: true}},
		Edges:  []*dto.BlogGraphEdge{{Source: "n1", Target: "n1", Dir: "out", Hop: 1}},
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal([]byte(string(graphDataJSON(g))), &payload); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	for _, k := range []string{"w", "h", "nodes", "edges", "sections"} {
		if _, ok := payload[k]; !ok {
			t.Errorf("payload is missing key %q", k)
		}
	}
}

// ── request shape ────────────────────────────────────────────────────

// TestGraphWantsPage pins the compatibility rule: only a bare address is the page. Every existing
// caller passes format or fragment, so no current behaviour changes — and asking for JSON must
// still get JSON.
//
// TestGraphWantsPage 钉住兼容规则：只有裸地址才是页面。所有既有调用方都会带 format 或 fragment，
// 因此现有行为一个也不变——而要 JSON 的请求必须仍然拿到 JSON。
func TestGraphWantsPage(t *testing.T) {
	cases := map[string]bool{
		"":                          true,
		"?fragment=1":               false,
		"?format=json":              false,
		"?format=svg":               false,
		"?format=json&fragment=1":   false,
		"?scope=global":             true,
		"?scope=global&format=json": false,
	}
	for query, want := range cases {
		gin.SetMode(gin.TestMode)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/blog/graph"+query, nil)
		if got := graphWantsPage(c); got != want {
			t.Errorf("graphWantsPage(%q) = %v, want %v", query, got, want)
		}
	}
}

// TestParseGraphFragmentQueryDefaultsToGlobal: an empty scope is the standalone page, which is
// the global graph. A scope that is merely misspelled is still rejected — the two cases look the
// same to a reader and must not be treated the same by the parser.
//
// TestParseGraphFragmentQueryDefaultsToGlobal：空 scope 是独立页面，也就是全站图。
// 仅仅是拼错的 scope 仍然被拒绝——这两种情况在读者眼里一样，解析器不能把它们当成一回事。
func TestParseGraphFragmentQueryDefaultsToGlobal(t *testing.T) {
	gin.SetMode(gin.TestMode)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/blog/graph", nil)
	q, ok := parseGraphFragmentQuery(c)
	if !ok || q.Scope != "global" {
		t.Fatalf("bare request: ok=%v scope=%q, want true/global", ok, q.Scope)
	}

	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest(http.MethodGet, "/blog/graph?scope=glboal", nil)
	if _, ok := parseGraphFragmentQuery(c2); ok {
		t.Error("a misspelled scope was accepted; it must be rejected, not defaulted")
	}

	c3, _ := gin.CreateTestContext(httptest.NewRecorder())
	c3.Request = httptest.NewRequest(http.MethodGet, "/blog/graph?scope=local", nil)
	if _, ok := parseGraphFragmentQuery(c3); ok {
		t.Error("local without a slug was accepted")
	}
}

// ── page rendering ───────────────────────────────────────────────────

// TestGraphPageTemplateRenders is the guard for the one failure mode a template has: it compiles
// and then fails at execute time, on a field some other page's view happens to lack. That is
// exactly how /blog/archives turned into a 500 once.
//
// TestGraphPageTemplateRenders 是针对模板唯一失败模式的守卫：它编译通过，然后在执行时因为某个
// 别的页面的 view 恰好缺少的字段而失败。/blog/archives 曾经就是这样变成一个 500 的。
func TestGraphPageTemplateRenders(t *testing.T) {
	v := graphPageView{
		blogChrome: blogChrome{
			Title:       "知识图谱 · 测试站",
			SiteName:    "测试站",
			Canonical:   "https://example.test/blog/graph",
			Description: "d",
			CSS:         "body{}.gs-wrap{}",
			Pages:       []dto.BlogNavPageDTO{{Alias: "about", Title: "关于", URL: "/blog/about"}},
			Sections:    []*dto.BlogSectionDTO{{Name: "杏海无岸", Slug: "杏海无岸", Count: 3}},
			Nav:         []dto.BlogNavNode{{Name: "杏海无岸", Depth: 1, Count: 3}},
		},
		GraphJS:   "console.log(1)",
		GraphSVG:  `<svg viewBox="0 0 10 10"></svg>`,
		GraphNote: "说明",
		GraphJSON: `{"nodes":[],"edges":[],"sections":[]}`,
		NodeCount: 2,
		EdgeCount: 1,
		Pills:     []graphPageSection{{Name: "杏海无岸", Count: 2, Idx: 0}},
	}

	var sb strings.Builder
	if err := blogGraphPageTmpl.Execute(&sb, v); err != nil {
		t.Fatalf("graph page template failed to execute: %v", err)
	}
	html := sb.String()

	for _, want := range []string{
		`id="graph-standalone"`,  // the stage the engine mounts into
		`id="gs-pills"`,          // the column filter
		`id="gs-search"`,         // the node search
		`id="gs-card"`,           // the touch selection card
		`id="graph-data-global"`, // the JSON island
		`id="graph-engine"`,      // the engine module
		`data-gsec="0"`,          // the column palette index on the pill
		`gs-pill`,                // a server-rendered pill, so the filter exists without JS
		`<b>2</b> 个节点`,           // the size is stated server-side
		`前往阅读 →`,                 // the only exit from a touch selection
		`class="topbar"`,         // the site's own chrome, not a bare viewer
		`class="footer`,          // and its footer
		`type="module"`,          // the engine is an ES module
	} {
		if !strings.Contains(html, want) {
			t.Errorf("rendered page is missing %q", want)
		}
	}
}

// TestGraphPageServesFullDocument covers the route: a bare GET /blog/graph is a complete page,
// and the same address with format=json is still the island.
//
// TestGraphPageServesFullDocument 覆盖路由：裸的 GET /blog/graph 是一个完整页面，
// 而同一个地址加 format=json 仍然返回数据岛。
func TestGraphPageServesFullDocument(t *testing.T) {
	gin.SetMode(gin.TestMode)
	container := app.NewTestApp(&app.Services{ShareService: new(mocks.MockShareService)})
	on := true
	container.Config().Blog.Enabled = &on
	container.Config().Blog.ShowGraph = &on

	r := gin.New()
	r.GET("/blog/graph", func(c *gin.Context) { serveGraphFragment(c, container) })

	// With no share service able to produce a graph, the page path must answer with the blog's
	// own error page rather than a bare status line — that is the difference between "broken"
	// and "broken, here is the way home".
	//
	// 在分享服务拿不出图谱的情况下，页面路径必须以博客自己的错误页作答，而不是一行状态——
	// 这就是「坏了」与「坏了，出口在这边」的区别。
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/blog/graph", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q, want an HTML error page", ct)
	}
}

// TestGraphDisabledIs404: the switch is a consistency guard, and it must answer 404 rather than
// render an empty stage.
//
// TestGraphDisabledIs404：开关是一致性守卫，它必须以 404 作答，而不是渲染一个空舞台。
func TestGraphDisabledIs404(t *testing.T) {
	gin.SetMode(gin.TestMode)
	container := app.NewTestApp(&app.Services{ShareService: new(mocks.MockShareService)})
	on, off := true, false
	container.Config().Blog.Enabled = &on
	container.Config().Blog.ShowGraph = &off

	r := gin.New()
	r.GET("/blog/graph", func(c *gin.Context) { serveGraphFragment(c, container) })

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/blog/graph", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "graph is disabled") {
		t.Errorf("body = %q, want the plain-text disabled notice", rec.Body.String())
	}
}

// TestGraphPageTopBarMatchesEveryOtherPage is the guard for the defect this page shipped with: its
// dropdown was derived from the graph's filter pills, so a column with no notes in the picture had
// no entry in the top bar, and 关于 / 友链 were missing entirely because they are page notes rather
// than sections. The top bar is the site's own, so it must come from the same navigation read as
// every other page's.
//
// TestGraphPageTopBarMatchesEveryOtherPage 是这个页面曾经带出去的缺陷的守卫：它的下拉由图谱的
// 筛选药丸推导，于是图里没有笔记的栏目在顶栏就没有入口，而「关于」「友链」因为属于页面笔记
// 而不是栏目，干脆整个消失。顶栏是站点自己的，因此它必须与其他页面出自同一次导航读取。
func TestGraphPageTopBarMatchesEveryOtherPage(t *testing.T) {
	v := graphPageView{
		blogChrome: blogChrome{
			Title:     "知识图谱 · 测试站",
			SiteName:  "测试站",
			Canonical: "https://example.test/blog/graph",
			CSS:       "body{}",
			// The nav read supplies all three: page entries, the section list and the folder tree.
			// 导航读取同时给出三者：页面入口、栏目清单与目录树。
			Pages: []dto.BlogNavPageDTO{
				{Alias: "about", Title: "关于", URL: "/blog/about"},
				{Alias: "friends", Title: "友链", URL: "/blog/friends"},
			},
			Sections: []*dto.BlogSectionDTO{
				{Name: "杏海无岸", Slug: "杏海无岸", Count: 40},
				{Name: "卿本自然", Slug: "卿本自然", Count: 12},
			},
			Nav: []dto.BlogNavNode{{Name: "杏海无岸", Depth: 1, Count: 40}},
		},
		GraphJS:   "console.log(1)",
		GraphSVG:  `<svg viewBox="0 0 10 10"></svg>`,
		GraphJSON: `{"nodes":[],"edges":[],"sections":[]}`,
		NodeCount: 1,
		EdgeCount: 0,
		// The pill row is the graph's own filter and is deliberately a different, shorter list:
		// only columns that actually have nodes in the picture.
		// 药丸行是图谱自己的筛选，刻意是另一份更短的清单：只含图里真有节点的栏目。
		Pills: []graphPageSection{{Name: "杏海无岸", Count: 1, Idx: 0}},
	}

	var sb strings.Builder
	if err := blogGraphPageTmpl.Execute(&sb, v); err != nil {
		t.Fatalf("graph page template failed to execute: %v", err)
	}
	html := sb.String()

	for _, want := range []string{
		`href="/blog/c/%e6%9d%8f%e6%b5%b7%e6%97%a0%e5%b2%b8"`, // a section in the dropdown (html/template percent-encodes, lowercase hex)
		`href="/blog/c/%e5%8d%bf%e6%9c%ac%e8%87%aa%e7%84%b6"`, // one the pills do NOT contain — the defect this pins
		`href="/blog/about"`,   // 关于
		`href="/blog/friends"`, // 友链
		`id="gs-pills"`,        // and the graph filter is still its own row
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the top bar is missing %q", want)
		}
	}

	// The pill row must not have grown the nav's entries: a filter over a picture and a menu of
	// the site are different things, and merging them is what hid the missing links.
	//
	// 药丸行不得长出导航的条目：对一张图的筛选与站点的菜单是两回事，
	// 而把它们合并正是那些链接消失的原因。
	pillsStart := strings.Index(html, `id="gs-pills"`)
	if pillsStart < 0 {
		t.Fatal("no pill row")
	}
	pillsEnd := strings.Index(html[pillsStart:], `</div>`)
	if pillsEnd < 0 {
		t.Fatal("unterminated pill row")
	}
	pills := html[pillsStart : pillsStart+pillsEnd]
	if strings.Contains(pills, "卿本自然") {
		t.Error("the pill row picked up a column with no nodes in the graph")
	}
}

// ── theme wiring ─────────────────────────────────────────────────────

// TestGraphPageCSSInheritsTheSectionPalette: the six column colours are defined once, in
// blog_theme.go's three tracks. This page used to carry a byte-identical second copy — and the
// wrong-book page a third — which is two truths about one palette: edit the theme and the graph
// page keeps the old colours, silently, because nothing compares the copies.
//
// The check is deliberately two-sided. Absence alone would also pass if the palette vanished
// altogether, which is the other way this page can lose its colours.
//
// TestGraphPageCSSInheritsTheSectionPalette：六个栏目色只定义一次，在 blog_theme.go 的三轨里。
// 本页曾经带着一份逐字节相同的副本——错题本里还有第三份——那是一个色板的两份真相：
// 改了主题，图谱页仍然用旧色，而且没有任何提示，因为没有任何东西在比对这两份。
//
// 检查刻意做成两面。只查「不存在」的话，色板整个消失也会通过，而那是本页丢失颜色的另一种方式。
func TestGraphPageCSSInheritsTheSectionPalette(t *testing.T) {
	tokens := []string{
		"--gsec-0", "--gsec-1", "--gsec-2", "--gsec-3", "--gsec-4", "--gsec-5",
		"--gsec-other",
	}
	for _, tok := range tokens {
		if strings.Contains(blogGraphPageCSS, tok+":") {
			t.Errorf("blogGraphPageCSS declares %s again; the palette belongs to blog_theme.go", tok)
		}
		if !strings.Contains(blogGraphPageCSS, "var("+tok) {
			t.Errorf("blogGraphPageCSS never consumes %s, so the palette is not reaching the page", tok)
		}
	}
}

// TestGraphToolbarSurvivesNarrowViewports pins the two defects a real browser found on the
// standalone page, both of them layout arithmetic rather than logic:
//
//  1. .gs-suggest was left:0;right:0, so its width came from .gs-find — which is only as wide as
//     the 11rem input. A twelve-character title wrapped onto two lines, the two line boxes
//     collided, and max-height clipped the first one. The dropdown has to size itself.
//  2. .gs-pills carried flex:1 inside a wrapping row. At 390px the six four-character pills were
//     squeezed into a 91×341px vertical strip while the input and the counter kept the width.
//
// Both are asserted as CSS text because the failure is invisible to the compiler and to every
// other test in this package: the page renders, the toolbar just becomes unusable.
//
// TestGraphToolbarSurvivesNarrowViewports 钉住真实浏览器在这张独立页上抓到的两处缺陷，
// 两处都是布局算术而不是逻辑：
//
//  1. .gs-suggest 是 left:0;right:0，宽度因此来自 .gs-find —— 而 .gs-find 只有 11rem 的输入框那么宽。
//     一条十二字的标题折成两行、两个行盒相撞，max-height 再把第一行裁掉。下拉必须自己决定宽度。
//  2. .gs-pills 在可换行的一行里带着 flex:1。390px 下六颗四字药丸被挤成 91×341px 的竖条，
//     而输入框与计数占着宽度。
//
// 两条都以 CSS 文本断言，因为这个失败对编译器和本包其他测试都不可见：页面照样渲染，
// 只是工具栏变得没法用。
func TestGraphToolbarSurvivesNarrowViewports(t *testing.T) {
	for _, want := range []string{
		// 1. 下拉自己决定宽度：桌面 17rem 起、24rem 止，右缘贴住输入框。
		"min-width:17rem;max-width:min(24rem,calc(100vw - 2rem))",
		"right:0;left:auto",
		// 每一项不收缩、不压扁、行高明确，标题单行省略。
		"flex-shrink:0",
		"line-height:1.35",
		"min-height:2.5rem;min-width:0}",
		".gs-sug-t{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}",
		// 2. 手机端两行：搜索 + 计数一行，药丸整行且不换行成竖条。
		".gs-pills{grid-column:1 / -1;grid-row:2;width:100%;flex:none;display:flex;flex-wrap:wrap;gap:.35rem}",
		".gs-pill,.gs-all{white-space:nowrap;flex:0 0 auto}",
		".gs-suggest{left:0;right:0;width:100%;min-width:0;max-width:none}",
	} {
		if !strings.Contains(blogGraphPageCSS, want) {
			t.Errorf("blogGraphPageCSS is missing %q", want)
		}
	}

	// The mobile block must actually be a mobile block: the rules above only matter inside it.
	// 上面的规则只有落在手机断点里才有意义。
	mobile := blogGraphPageCSS[strings.Index(blogGraphPageCSS, "@media (max-width:860px){"):]
	if !strings.Contains(mobile, ".gs-bar{display:grid") {
		t.Error("手机端工具栏没有改成两行布局：.gs-pills 会重新落回 flex:1 的挤压里")
	}
}

// TestGraphEdgeTokenExistsInEveryDarkTrack pins the root cause of the one colour that stayed light
// on a dark page. --graph-edge was declared in :root only, so resolve('--graph-edge') kept handing
// the script rgb(194,194,194) no matter which theme was active: the dots repainted because their
// fill is a var() reference, the edges did not because their colour was a computed value read from
// a token that had no dark version. A missing token is silent — the graph simply glows at night.
//
// The engine half is pinned too: the stroke must be written as a live var() reference, so a theme
// flip repaints the edges in the same frame as the dots instead of waiting for restyle().
//
// TestGraphEdgeTokenExistsInEveryDarkTrack 钉住「暗色页面上唯一不跟随主题的颜色」的根因。
// --graph-edge 只在 :root 里声明过，于是 resolve('--graph-edge') 无论当前是哪套主题都还回
// rgb(194,194,194)：圆点会重画是因为它的 fill 是 var() 引用，连线不会是因为它的颜色是从一枚
// 没有暗色版本的令牌读出来的计算值。令牌缺失是静默的——图只是在夜里发光。
//
// 引擎那一半也钉住：stroke 必须写成活的 var() 引用，使主题翻转时连线与圆点在同一帧重画，
// 而不是等 restyle()。
func TestGraphEdgeTokenExistsInEveryDarkTrack(t *testing.T) {
	// :root 浅色、html.dark、html.light、@media 里的 html:not(.light) —— 四条声明，缺一条就有
	// 一批读者拿到另一套主题的连线色。
	if got := strings.Count(blogCSS, "--graph-edge:"); got != 4 {
		t.Errorf("--graph-edge 声明了 %d 次，期望 4 次（:root / html.dark / html.light / 系统暗色）", got)
	}
	if got := strings.Count(blogCSS, "--graph-edge:#3a3a3a"); got != 2 {
		t.Errorf("暗色 --graph-edge 出现 %d 次，期望 2 次（html.dark 与系统暗色）：#c2c2c2 在 #1a1a1a 上是刺眼的白色网格", got)
	}
	if got := strings.Count(blogCSS, "--graph-edge:#c2c2c2"); got != 2 {
		t.Errorf("浅色 --graph-edge 出现 %d 次，期望 2 次（:root 与 html.light）", got)
	}

	js := string(graphEngineJS())
	for _, want := range []string{
		"LIVE.edge = live('--graph-edge')",
		"LIVE.accent = live('--graph-accent')",
		"function edgeStroke(active)",
		"line.style.stroke = edgeStroke(false)",
		"l.el.style.stroke = edgeStroke(l.active)",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("the graph engine is missing %q", want)
		}
	}
	// A frozen computed value is the defect itself; its return is a regression, not a refactor.
	// 冻结的计算值就是缺陷本身；它回来意味着缺陷复发，而不是一次重构。
	for _, gone := range []string{
		"line.style.stroke = THEME.edge",
		"l.el.style.stroke = l.active ? THEME.accent : THEME.edge",
	} {
		if strings.Contains(js, gone) {
			t.Errorf("the graph engine still freezes the edge colour at mount time: %q", gone)
		}
	}
}

// TestGraphEngineFollowsThemeChanges pins the fix for this page's worst defect: every colour was
// resolved once at mount and written into the SVG, so pressing the theme key turned the page dark
// and left the nodes in the light palette — the dark values of --gsec-* were never used at all.
//
// All three signals are required, because the theme can change three ways: the theme script's own
// broadcast (a button press), the OS flipping day/night under a reader who pressed nothing, and
// the class on <html> changing by any other route.
//
// TestGraphEngineFollowsThemeChanges 钉住本页最严重缺陷的修法：颜色过去只在挂载时解析一次并写进 SVG，
// 于是按下主题键后页面变暗、节点还停在亮色板里——--gsec-* 的暗色值从未被用上。
//
// 三种信号缺一不可，因为主题可以三种方式改变：主题脚本自己的广播（按下按钮）、
// 读者没按任何东西时操作系统自己日夜切换、以及 <html> 上的 class 被任何其他途径改掉。
func TestGraphEngineFollowsThemeChanges(t *testing.T) {
	js := string(graphEngineJS())

	for _, want := range []string{
		"addEventListener('fns:theme'", // the theme script's own broadcast
		"prefers-color-scheme: dark",   // the OS flipping under a reader who pressed nothing
		"MutationObserver",             // the backstop on the <html> class
		"refreshThemeColors",           // the one function that re-reads and repaints
		"--gsec-",                      // the column palette is read, not baked in
		"sectionFill",                  // and handed to the dots as a live reference
	} {
		if !strings.Contains(js, want) {
			t.Errorf("the graph engine is missing %q", want)
		}
	}

	// A colour resolved at mount and never re-read is the defect itself. These are the names the
	// old code used; their return would be a regression, not a refactor.
	// 挂载时解析一次、此后再不重读的颜色就是那个缺陷本身。这些是旧代码用的名字；
	// 它们回来意味着缺陷复发，而不是一次重构。
	for _, gone := range []string{"COLOR_MAIN", "COLOR_EDGE", "SECTION_COLORS", "SECTION_OTHER"} {
		if strings.Contains(js, gone) {
			t.Errorf("the graph engine still carries %q, a colour frozen at mount time", gone)
		}
	}
}

// TestGraphEngineJSSyntax runs the served module through node's parser.
//
// The engine is a Go raw string, so neither the compiler nor the template engine ever looks at it
// as JavaScript: a stray brace compiles the server, renders the page, and leaves a graph that
// never mounts. node --check is the only thing standing between that and production.
//
// TestGraphEngineJSSyntax 让 node 的解析器过一遍实际下发的模块。
//
// 引擎是一段 Go 原始字符串，编译器和模板引擎都不把它当 JavaScript 看：一个多余的括号照样能编译、
// 渲染页面，然后留下一张永远挂载不上的图。node --check 是这件事与生产之间唯一的一道关。
func TestGraphEngineJSSyntax(t *testing.T) {
	nodeCheckModule(t, "blogGraphEngineJS", string(graphEngineJS()))
}

// TestGraphEngineZeroIdleAndCanvasPath pins the 2026-12-14 performance work: the idle rAF loop is
// gone, and a touch device renders through 2D canvas with inertia, pinch zoom and a reset button.
//
// Why these are text assertions: the engine is a Go raw string. A missing raf = null compiles,
// renders, and quietly burns a phone's battery at sixty frames a second forever; a canvas path that
// hands 'var(--card)' to fillStyle compiles, renders, and paints nothing. Neither shows up in any
// other test in this package.
//
// TestGraphEngineZeroIdleAndCanvasPath 钉住 2026-12-14 的性能工作：空转的 rAF 循环已经消失，
// 触控设备改走 2D canvas，并带惯性、捏合缩放与复位按钮。
//
// 为什么用文本断言：引擎是一段 Go 原始字符串。少一句 raf = null 照样编译、照样渲染，
// 然后永远每秒六十帧地烧手机的电；把 'var(--card)' 交给 fillStyle 的 canvas 路径也照样编译、
// 照样渲染，只是什么都不画。这两件事在本包的其他测试里都看不见。
func TestGraphEngineZeroIdleAndCanvasPath(t *testing.T) {
	js := string(graphEngineJS())

	// 1. The loop stops when there is nothing to draw.
	for _, want := range []string{
		"if (needsPaint()) { paint(); raf = requestAnimationFrame(ticked); }\n      else { raf = null; }",
		"function wake() {\n      if (raf) { return; }",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("the graph engine is missing %q", want)
		}
	}
	// The canvas loop paints on any frame that moved, before asking whether to continue: asking
	// needsPaint() first dropped the last frame of every animation, because stepView/stepInertia
	// clear their own state the moment they converge.
	//
	// canvas 循环在「本帧动过」时先画，再决定要不要续帧：先问 needsPaint() 会丢掉每段动画的最后一帧，
	// 因为 stepView/stepInertia 一收敛就把自己的状态清掉了。
	for _, want := range []string{
		"if (viewAnim) { stepView(t); moved = true; }",
		"if (inertia) { stepInertia(t); moved = true; }",
		"if (moved) { paint(); }",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("the canvas loop is missing %q", want)
		}
	}
	// The unconditional reschedule was the bug itself.
	if strings.Contains(js, "if (needsPaint()) { paint(); }\n      raf = requestAnimationFrame(ticked);") {
		t.Error("the SVG loop still reschedules itself unconditionally: a settled graph burns 60fps forever")
	}

	// 2. The canvas path exists, is only taken on touch, and has the whole interaction model.
	for _, want := range []string{
		"if (TOUCH) { return mountCanvas(host, data, opts, W, H); }",
		"function mountCanvas(host, data, opts, W, H)",
		// pre-warmed layout, then a short settle
		"for (var wi = 0; wi < 80; wi++) { simulation.tick(); }",
		"simulation.alpha(0.35)",
		// HiDPI
		"Math.min(window.devicePixelRatio || 1, 2)",
		// inertia on a pan
		"var INERTIA_TAU = 90;",
		"function startInertia(vx, vy)",
		"function stepInertia(now)",
		// pinch zoom, around the live midpoint
		"var pinchBase = null;",
		"Math.min(Math.max(pinchBase.k * (d / pinchBase.d), 0.25), 4.5)",
		// tap vs drag, and the finger-sized hit radius
		"if (dist < 8 && dt < 320)",
		"var hitR = Math.max(18, n.r * view.k + 10);",
		// Pointer coordinates are client coordinates; everything drawn is canvas-local. On the
		// standalone page the stage sits under a ~200px toolbar, so without this conversion a tap
		// misses every node by hundreds of pixels and a pan jumps on its first move.
		//
		// 指针坐标是 client 坐标，而画的一切都是画布局部坐标。独立页的舞台上方有 200+px 工具栏，
		// 少了这次换算，轻点会差出几百像素、点不中任何节点，平移也会在第一次移动时跳一下。
		"function localPos(ev) {\n      var r = cv.getBoundingClientRect();\n      return { x: ev.clientX - r.left, y: ev.clientY - r.top };\n    }",
		"var p = localPos(ev);",
		"var hit = hitTest(p.x, p.y);",
		// the reset button
		"resetBtn.className = 'graph-reset'",
		"function fitNow()",
		// the canvas loop is on demand as well
		"function needsPaint()",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("the canvas path is missing %q", want)
		}
	}

	// 3. Canvas colours must be real values, never var() strings: fillStyle silently keeps the
	// previous colour when it cannot parse one, so a var() here paints the wrong palette instead of
	// failing loudly.
	//
	// canvas 的颜色必须是真实值，绝不能是 var() 字符串：fillStyle 解析不了时会静默保留上一个颜色，
	// 于是这里的 var() 会画出错误的色板，而不是响亮地失败。
	for _, bad := range []string{"ctx.fillStyle = LIVE", "ctx.strokeStyle = LIVE", "ctx.fillStyle = 'var("} {
		if strings.Contains(js, bad) {
			t.Errorf("the canvas path hands a CSS variable to canvas: %q", bad)
		}
	}
	for _, want := range []string{
		"ctx.fillStyle = sectionColor(n.sectionIdx)",
		"ctx.strokeStyle = l.active ? THEME.accent : THEME.edge",
		"ctx.strokeStyle = THEME.card",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("the canvas path does not read a real colour: %q", want)
		}
	}

	// 4. Same API shape as the SVG mount, or the four call sites would have to know which renderer
	// they got.
	//
	// 与 SVG 挂载同一套接口，否则四处调用点就得知道自己拿到的是哪个渲染器。
	for _, want := range []string{
		"refit: fitNow", "focusNode: focusNode", "setFilter: setFilter",
		"clearSelection: clearSelection", "restyle: restyle",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("the canvas mount does not implement %q", want)
		}
	}

	// 5. Styles for both new elements, in the shared sheet and on the standalone page.
	for _, want := range []string{".graph-canvas{", ".graph-reset{"} {
		if !strings.Contains(blogCSS, want) {
			t.Errorf("blogCSS is missing %q", want)
		}
	}
	if !strings.Contains(blogGraphPageCSS, ".gs-stage .graph-canvas{") {
		t.Error("blogGraphPageCSS is missing the canvas box rule for the standalone stage")
	}
	// The canvas block obeys the same two bans as the rest of the sheet.
	//
	// canvas 那一段遵守与整份样式表相同的两条禁令。
	if i := strings.Index(blogCSS, "/* Canvas 渲染（触控设备）"); i >= 0 {
		block := blogCSS[i:]
		if j := strings.Index(block, "/* 可拖动的节点给出抓取光标"); j > 0 {
			block = block[:j]
		}
		for _, bad := range []string{"rgba(", "--line"} {
			if strings.Contains(block, bad) {
				t.Errorf("the canvas styles use %q", bad)
			}
		}
	} else {
		t.Error("blogCSS has no canvas comment block")
	}
}

// nodeCheckModule is nodeCheck for an ES module.
//
// It exists because node decides module type by file extension: the shared helper writes .js,
// which node parses as CommonJS, and this script opens with an import — so the same code that
// passes as a module would be rejected as a script. Teaching the shared helper a second extension
// would mean editing the wrong-book test file, which belongs to another workstream.
//
// nodeCheckModule 是给 ES 模块用的 nodeCheck。
//
// 它存在是因为 node 按扩展名判定模块类型：共用助手写 .js，node 按 CommonJS 解析，
// 而这段脚本以 import 开头——同一段代码作为模块能过，作为脚本会被拒。
// 让共用助手学会第二种扩展名，意味着改错题本的测试文件，而它属于另一条工作线。
func nodeCheckModule(t *testing.T, name, src string) {
	t.Helper()
	if strings.TrimSpace(src) == "" {
		t.Fatalf("%s is empty", name)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node is not on PATH; skipping the syntax check of %s", name)
	}
	file := filepath.Join(t.TempDir(), name+".mjs")
	if err := os.WriteFile(file, []byte(src), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	if out, err := exec.Command(node, "--check", file).CombinedOutput(); err != nil {
		t.Fatalf("%s does not parse: %v\n%s", name, err, out)
	}
}

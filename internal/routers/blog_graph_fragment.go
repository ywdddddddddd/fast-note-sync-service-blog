package routers

import (
	"bytes"
	"html/template"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
)

// Graph endpoint.
//
// The full graph is ~113 nodes; inlining it into every article page would add roughly 45 KB per
// response for a component most readers never open. This endpoint hands it out on demand instead,
// which is also what makes the depth slider practical: each depth is a separate request rather
// than three pre-rendered copies in the document.
//
// It answers three shapes from one address:
//
//   - GET /blog/graph                  the standalone page: full chrome, toolbar, stage
//   - GET /blog/graph?fragment=1       a fragment, injected into an existing document
//   - GET /blog/graph?format=json|svg  the data island / the server-rendered picture
//
// The fragment path has no layout, no navigation and no error page — on failure it answers with
// a plain text status, because there is no page to render an error into. The page path does have
// one, and uses the blog's own error page.
//
// 图谱端点。
//
// 全站图谱约 113 个节点；把它内联进每个文章页，会为大多数读者从不打开的一个组件
// 在每次响应里多塞约 45 KB。本端点改为按需发放；这也是深度滑块可行的前提：
// 每个深度是一次独立请求，而不是在文档里预渲染三份副本。
//
// 同一个地址给出三种形态：
//
//   - GET /blog/graph                  独立一级页面：完整外壳、工具栏、舞台
//   - GET /blog/graph?fragment=1       片段，由调用方注入既有文档
//   - GET /blog/graph?format=json|svg  数据岛 / 服务端渲染好的图
//
// 片段路径没有布局、没有导航、也没有错误页——失败时以纯文本状态作答，因为没有可渲染错误页的容器。
// 页面路径有，并且用的是博客自己的错误页。

// graphFragmentQuery is the parsed, validated request.
// graphFragmentQuery 是解析并校验后的请求。
type graphFragmentQuery struct {
	Scope string
	Slug  string
	Depth int
}

// parseGraphFragmentQuery validates the request parameters.
//
// An empty scope means the standalone page, which is the global graph — defaulting it there is
// not the same as defaulting a typo. Unknown scopes are still rejected: silently answering a
// misspelling with the global graph would look like it worked while doing the wrong thing.
//
// parseGraphFragmentQuery 校验请求参数。
//
// 空的 scope 表示独立页面，也就是全站图——把它默认成 global 与「把拼错的值默认成 global」
// 不是一回事。未知的 scope 仍然被拒绝：把拼错的值静默当作全站图，会让它看起来正常工作，
// 实际做的却是另一件事。
func parseGraphFragmentQuery(c *gin.Context) (graphFragmentQuery, bool) {
	q := graphFragmentQuery{
		Scope: strings.ToLower(strings.TrimSpace(c.Query("scope"))),
		Slug:  strings.TrimSpace(c.Query("slug")),
		Depth: 1,
	}
	if q.Scope == "" {
		q.Scope = "global"
	}
	switch q.Scope {
	case "global":
	case "local":
		if q.Slug == "" {
			return q, false
		}
		if d := c.Query("depth"); d != "" {
			n := 0
			for _, r := range d {
				if r < '0' || r > '9' {
					return q, false
				}
				n = n*10 + int(r-'0')
				if n > 100 {
					return q, false
				}
			}
			if n > 0 {
				q.Depth = n
			}
		}
	default:
		return q, false
	}
	return q, true
}

// graphWantsPage reports whether this request is the standalone page rather than a fragment.
//
// The rule is deliberately narrow: only a bare GET /blog/graph is the page. Every existing caller
// passes either format or fragment, so no current behaviour changes — and a link that asked for
// JSON still gets JSON even if someone later adds a query parameter to it.
//
// graphWantsPage 判断这次请求要的是独立页面而不是片段。
//
// 规则刻意收窄：只有裸的 GET /blog/graph 才是页面。所有既有调用方都会带 format 或 fragment，
// 因此现有行为一个也不变——而一个要 JSON 的链接，即使日后被人加上别的查询参数，仍然拿到 JSON。
func graphWantsPage(c *gin.Context) bool {
	if c.Query("format") != "" {
		return false
	}
	if c.Query("fragment") != "" {
		return false
	}
	return true
}

// serveGraphFragment answers the graph request.
//
// serveGraphFragment 响应图谱请求。
func serveGraphFragment(c *gin.Context, appContainer *app.App) {
	cfg, ok := blogEnabled(c, appContainer)
	if !ok {
		return
	}
	// The endpoint is only meaningful when the graph is enabled. When it is off, the page never
	// renders the buttons that would call it, so this is a consistency guard rather than a
	// user-visible state.
	//
	// 该端点只在图谱开启时有意义。关闭时页面根本不会渲染出调用它的按钮，
	// 因此这里是致性守卫，而不是用户可见的状态。
	if !cfg.ShowGraph {
		c.String(http.StatusNotFound, "graph is disabled")
		return
	}

	shareSvc := appContainer.ShareService
	if shareSvc == nil {
		c.String(http.StatusServiceUnavailable, "share service unavailable")
		return
	}

	q, valid := parseGraphFragmentQuery(c)
	if !valid {
		c.String(http.StatusBadRequest, "invalid graph query")
		return
	}

	// The fragment depends only on the query, the site configuration and the published set, so
	// it is served from the same render cache as the pages and dropped by the same write-path
	// invalidation. It used to answer no-store, which meant every slider drag and every open of
	// the fullscreen layer rebuilt the whole-site graph.
	//
	// 片段只取决于查询、站点配置与已发布集合，因此它与页面共用同一份渲染缓存，并由同一条写入
	// 路径失效。它过去回 no-store，意味着每次拖动滑块、每次打开全屏浮层都重建全站图谱。
	uid := blogUID(cfg.UID)
	key := blogPageCacheKey("graph", q.Scope, q.Slug, q.Depth,
		c.Query("format"), c.Query("fragment"), blogBaseURL(c, appContainer), cfg)
	blogServeCached(c, uid, key, func() {
		serveGraphFragmentUncached(c, appContainer, shareSvc, cfg, q)
	})
}

func serveGraphFragmentUncached(c *gin.Context, appContainer *app.App, shareSvc service.ShareService, cfg *blogRuntimeConfig, q graphFragmentQuery) {
	maxNodes := cfg.MaxGraphNodes
	if maxNodes <= 0 {
		maxNodes = 120
	}

	var graph *dto.BlogGraphDTO
	switch q.Scope {
	case "global":
		publishedOnly := !strings.EqualFold(strings.TrimSpace(cfg.GraphScope), "all")
		g, err := service.LoadGlobalBlogGraph(shareSvc, c.Request.Context(), blogUID(cfg.UID), publishedOnly, maxNodes)
		if err != nil {
			graphUnavailable(c, appContainer)
			return
		}
		graph = g
	case "local":
		g, err := shareSvc.GetLocalGraph(c.Request.Context(), q.Slug, q.Depth, maxNodes)
		if err != nil {
			graphUnavailable(c, appContainer)
			return
		}
		graph = g
	}
	if graph == nil || len(graph.Nodes) == 0 {
		graphUnavailable(c, appContainer)
		return
	}

	// renderGraphSVG already returns trusted markup produced from server-side data.
	// renderGraphSVG 返回的是由服务端数据生成的可信标记。
	svg, note := renderGraphSVG(graph)
	pathIndex := graphPathIndex(c, shareSvc, cfg)
	graphJSON := graphDataJSONWithSections(graph, pathIndex)

	// format=json hands back the island the client simulation reads, instead of a rendered SVG.
	//
	// The fullscreen layer needs the full-site graph, and inlining that into every article would
	// cost every reader ~45 KB for a view most never open. Requesting it here keeps the page small
	// and the layer instant after its first open. The card's own three local islands stay inline
	// because they are small and the slider must feel immediate.
	//
	// format=json 返回客户端模拟读取的数据岛，而不是渲染好的 SVG。
	//
	// 全屏浮层需要全站图，而把它内联进每篇文章会让每个读者为大多数人不打开的视图付约 45 KB。
	// 在这里按需请求既保持页面小，又让浮层在首次打开后立刻可用。
	// 卡片自身的三份局部数据岛仍然内联，因为它们很小，而且滑块必须跟手。
	switch strings.ToLower(strings.TrimSpace(c.Query("format"))) {
	case "json":
		c.Header("Content-Type", "application/json; charset=utf-8")
		c.Header("Cache-Control", "public, max-age=120")
		c.Status(http.StatusOK)
		_, _ = c.Writer.WriteString(string(graphJSON))
		return
	case "svg":
		c.Header("Content-Type", "image/svg+xml; charset=utf-8")
		c.Header("Cache-Control", "public, max-age=120")
		c.Status(http.StatusOK)
		_, _ = c.Writer.WriteString(string(svg))
		return
	}

	if graphWantsPage(c) {
		serveGraphPage(c, appContainer, cfg, graph, svg, note, graphJSON, pathIndex)
		return
	}

	body := `<div class="graph-frag">` + string(svg) +
		`<p class="graph-note">` + template.HTMLEscapeString(note) + `</p></div>`

	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("Cache-Control", "public, max-age=120")
	c.Status(http.StatusOK)
	_, _ = c.Writer.WriteString(body)
}

// graphUnavailable answers a failed graph request in whichever shape the caller asked for.
//
// A fragment cannot render an error page — it is injected into someone else's document — so it
// gets a status line. The standalone page is a real page and gets the blog's own error page,
// which is the difference between "this link is broken" and "this link is broken, here is the
// way home".
//
// graphUnavailable 按调用方要的形态回答一次失败的图谱请求。
//
// 片段无法渲染错误页——它被注入别人的文档——因此只给一行状态。独立页面是真正的页面，
// 拿到博客自己的错误页；这就是「这个链接坏了」与「这个链接坏了，出口在这边」的区别。
func graphUnavailable(c *gin.Context, appContainer *app.App) {
	if graphWantsPage(c) {
		blogErrorPage(c, appContainer, http.StatusNotFound, "知识图谱",
			"图谱暂时画不出来",
			"站点还没有可用的笔记关联，或者图谱正在重建。",
			[]string{"回到首页看看有没有已发布的笔记。", "图谱会在第一篇笔记分享之后出现。"})
		return
	}
	c.String(http.StatusNotFound, "graph is empty")
}

// graphPathIndex builds the slug→vault-path index the section derivation needs.
//
// It is one extra listing call per cache miss, and it is the only way to answer "which column is
// this note in" without widening the graph DTO — which belongs to another workstream. A failure
// here is not fatal: every node simply files under 其他, and the graph still draws.
//
// graphPathIndex 构建推导栏目所需的 slug→仓库路径索引。
//
// 这是每次缓存未命中时多一次清单调用，也是在不拓宽图谱 DTO（它属于另一条工作线）的前提下
// 回答「这篇在哪一栏」的唯一办法。这里失败不致命：所有节点归入「其他」，图照常画出来。
func graphPathIndex(c *gin.Context, shareSvc service.ShareService, cfg *blogRuntimeConfig) map[string]string {
	if shareSvc == nil {
		return nil
	}
	entries, err := shareSvc.ListBlogEntries(c.Request.Context(), blogUID(cfg.UID))
	if err != nil || len(entries) == 0 {
		return nil
	}
	out := make(map[string]string, len(entries))
	for _, e := range entries {
		if e == nil || e.Slug == "" || e.Path == "" {
			continue
		}
		out[e.Slug] = e.Path
	}
	return out
}

// ── standalone page ──────────────────────────────────────────────────

// graphPageView is the standalone page's data. It embeds blogChrome so the head, the top bar and
// the footer are the same partials every other page uses — a second copy of the chrome is how
// four pages ended up with four different head blocks in the previous design.
//
// graphPageView 是独立页面的数据。它内嵌 blogChrome，因此 head、顶栏与页脚与其他页面用的是
// 同一批片段——上一版设计里四个页面长出四份不同的 head，正是复制外壳的结果。
type graphPageView struct {
	blogChrome
	// GraphCSS and GraphJS are page-specific and injected as trusted values: html/template would
	// otherwise escape them inside their style/script contexts and break them.
	//
	// GraphCSS 与 GraphJS 是页面专属的，以可信值注入：否则 html/template 会在 style/script
	// 上下文里转义它们并破坏代码。
	GraphJS   template.JS
	GraphSVG  template.HTML
	GraphNote string
	GraphJSON template.JS
	// NodeCount and EdgeCount are rendered server-side so the page states its own size before
	// any script runs.
	//
	// NodeCount 与 EdgeCount 由服务端渲染，使页面在任何脚本运行之前就能说出自己的规模。
	NodeCount int
	EdgeCount int
	// Pills is the column filter row, server-rendered so the filter exists without JavaScript.
	//
	// It is deliberately not called Sections: blogChrome already owns that name for the top
	// bar's dropdown, and an outer field of the same name silently shadows the embedded one —
	// which is how the nav dropdown ended up trying to render a filter pill as a folder.
	//
	// Pills 是栏目筛选行，服务端渲染，使筛选在没有 JavaScript 时也存在。
	//
	// 它刻意不叫 Sections：blogChrome 已经用那个名字表示顶栏下拉，而外层同名字段会静默
	// 遮蔽内嵌的那个——顶栏下拉因此会试图把一颗筛选药丸当成文件夹渲染。
	Pills []graphPageSection
}

// graphPageSection is one pill. Idx is the palette index and must match the JSON island's
// sectionIdx, or a pill would filter a different column than the one it names.
//
// graphPageSection 是一颗药丸。Idx 是调色板下标，必须与 JSON 数据岛的 sectionIdx 一致，
// 否则药丸筛掉的会是另一栏。
type graphPageSection struct {
	Name  string
	Count int
	Idx   int
}

func serveGraphPage(c *gin.Context, appContainer *app.App, cfg *blogRuntimeConfig, graph *dto.BlogGraphDTO, svg template.HTML, note string, graphJSON template.JS, pathIndex map[string]string) {
	siteTitle := blogSiteTitle(cfg.Title)
	icp, mps, mpCode := blogFiling(cfg)
	base := strings.TrimRight(blogBaseURL(c, appContainer), "/")
	pageURL := base + "/blog/graph"

	// The top bar needs the same folder tree, section dropdown and page links every other page
	// has — 关于 and 友链 included. A failure is survivable: the page still draws, it just has a
	// shorter nav.
	//
	// 顶栏需要与其他页面相同的目录树、栏目下拉与页面入口——包括「关于」与「友链」。
	// 失败可以承受：页面照常画出来，只是导航短一些。
	var pages []dto.BlogNavPageDTO
	var sections []*dto.BlogSectionDTO
	var nav []dto.BlogNavNode
	if appContainer.ShareService != nil {
		if n, err := appContainer.ShareService.GetBlogNav(c.Request.Context(), blogUID(cfg.UID)); err == nil && n != nil {
			pages, sections, nav = n.Pages, n.Sections, n.Tree
		}
	}

	// The pill row is derived from the graph itself rather than from the folder tree: a column
	// with no notes in the picture must not offer a pill that filters down to nothing.
	//
	// 药丸行由图谱自身推导而不是取自目录树：图里没有笔记的栏目不该给出一颗筛成空白的药丸。
	counts := make([]int, len(graphSectionOrder)+1)
	for _, n := range graph.Nodes {
		_, i := graphSectionOfSlug(n.URL, pathIndex)
		counts[i]++
	}
	pills := make([]graphPageSection, 0, len(graphSectionOrder)+1)
	for i, name := range graphSectionOrder {
		if counts[i] > 0 {
			pills = append(pills, graphPageSection{Name: name, Count: counts[i], Idx: i})
		}
	}
	if counts[len(graphSectionOrder)] > 0 {
		pills = append(pills, graphPageSection{
			Name: graphOtherSection, Count: counts[len(graphSectionOrder)], Idx: len(graphSectionOrder),
		})
	}

	// The dropdown is the site's own section list, taken from the same navigation read as the
	// folder tree and the page entries. It is deliberately not derived from the pills: a pill is a
	// filter over the picture, so a column with no notes in the graph has no pill — but it is
	// still a real column of the site, and the top bar must offer it. Deriving the two from one
	// source is what made this page's nav shorter than every other page's.
	//
	// 下拉用的是站点自己的栏目清单，与目录树、页面入口出自同一次导航读取。它刻意不由药丸推导：
	// 药丸是对这张图的筛选，图里没有笔记的栏目就没有药丸——但它仍是站点真实存在的栏目，顶栏必须给出。
	// 让两者同源，正是这个页面的导航此前比其它页面短一截的原因。
	//
	// The pill row still shares the section slug with the dropdown, because a section's slug is
	// its cleaned name (see buildBlogSections), so a pill and its dropdown entry point at the same
	// /blog/c/<section> and the two views of a column cannot disagree about where it lives.
	//
	// 药丸行仍与下拉共用版块 slug：版块的 slug 就是它归一化后的名字（见 buildBlogSections），
	// 因此药丸与下拉项指向同一个 /blog/c/<版块>，同一栏的两种视图不会对「它在哪」产生矛盾。

	desc := "全站知识图谱：按栏目分色，按被引用次数缩放，可筛选、可搜索。"
	var buf bytes.Buffer
	if err := blogGraphPageTmpl.Execute(&buf, graphPageView{
		blogChrome: blogChrome{
			Title:       "知识图谱 · " + siteTitle,
			SiteName:    siteTitle,
			ICP:         icp,
			MPS:         mps,
			MPSCode:     mpCode,
			Indexable:   blogIndexable(cfg.Indexable),
			Canonical:   pageURL,
			Description: desc,
			FeedURL:     base + "/blog/rss.xml",
			OGImage:     blogDefaultOGImage(base),
			// The page's own rules ride along in the shared stylesheet rather than in a second
			// style element: they are all gs- prefixed and page-scoped, and a style tag at the end
			// of the body would let the stage paint unstyled for one frame.
			//
			// 页面自己的规则随共用样式表一起下发，而不是单开一个 style 元素：它们都以 gs- 为前缀、
			// 属于本页，而放在 body 末尾的 style 会让舞台先以无样式状态画出一帧。
			CSS:      template.CSS(blogCSSServed() + blogGraphPageCSS),
			Pages:    pages,
			HasShelf: shelfHasBooks(),
			Sections: sections,
			Nav:      nav,
		},
		GraphJS:   graphEngineJS(),
		GraphSVG:  svg,
		GraphNote: note,
		GraphJSON: graphJSON,
		NodeCount: len(graph.Nodes),
		EdgeCount: len(graph.Edges),
		Pills:     pills,
	}); err != nil {
		blogFail(c, appContainer, err.Error())
		return
	}
	writeBlogHTML(c, buf.Bytes())
}

// blogGraphPageCSS is the standalone page's own stylesheet, appended after the shared one.
//
// It is page-scoped rather than folded into blogCSS on purpose: the theme file is shared by every
// page and belongs to another workstream, and these rules are only ever needed where a
// full-viewport graph is drawn. Everything here is prefixed gs- (graph standalone) so it cannot
// collide with a rule that already exists.
//
// blogGraphPageCSS 是独立页面自己的样式表，接在共用样式表之后。
//
// 它刻意做成页面级而不是并进 blogCSS：主题文件被所有页面共用、且属于另一条工作线，
// 而这些规则只在画满屏图谱的地方才需要。这里的一切都以 gs-（graph standalone）为前缀，
// 因此不可能与已有规则撞名。
const blogGraphPageCSS = `
/* ── 栏目调色板：只消费，不定义 ─────────────────────────────────────────
   六个顶层栏目各一种色，其余一种中性色。日间是宣纸底上的青瓷/竹绿/赭石/黛蓝/绛紫/琥珀，
   夜间同色相提亮，使它们在深墨底上仍然彼此可分——这一条比「好看」重要：
   图谱的全部意义就是让人一眼分出栏目。

   这一段曾经把同一组颜色又写了一遍（:root / html.dark / html.light / @media 四轨），
   于是同一份真相有了两个副本：主题里改一处，图谱页仍是旧色，而错题本里还有第三份。
   现在 --gsec-0..5 与 --gsec-other 只由 blog_theme.go 的三轨定义一次，这里只引用。
   本文件里再出现任何 --gsec-* 的字面值，都是那次复制又长回来了。 */

/* 舞台。高度用 dvh 而不是 vh：移动端浏览器地址栏收起时 vh 不变，舞台会在底部留一条空白。 */
.gs-wrap{flex:1;width:100%;max-width:1440px;margin:0 auto;padding:1.4rem var(--layout-pad) 2.5rem;
  display:flex;flex-direction:column;min-height:0}
.gs-head{display:flex;align-items:baseline;gap:.6rem;flex-wrap:wrap;margin:0 0 .9rem}
.gs-h1{font-size:1.5rem;font-weight:700;letter-spacing:-.02em;margin:0}
.gs-sub{font-size:.8125rem;color:var(--muted-foreground);margin:0}
.gs-sub b{font-variant-numeric:tabular-nums;color:var(--foreground);font-weight:600}

/* 工具栏：半透明 + 毛玻璃，压在舞台上沿而不是浮在图中间——
   浮在中间会盖住顶部节点的圆点与标签，这个坑在停靠卡片上已经踩过一次。
   圆角 1.15rem 而不是 999px：栏目多时 flex-wrap 会把这行折成两行，
   而一个两行高的 999px 盒子两侧会变成半圆。1.15rem 与 .graph-panel 同档。 */
.gs-bar{position:relative;z-index:2;display:flex;align-items:center;gap:.5rem;flex-wrap:wrap;
  padding:.45rem .6rem;margin:0 0 .7rem;border:1px solid var(--border);border-radius:1.15rem;
  background:color-mix(in srgb,var(--card) 82%,transparent);
  backdrop-filter:blur(10px);-webkit-backdrop-filter:blur(10px);
  box-shadow:var(--shadow-sm)}
.gs-pills{display:flex;align-items:center;gap:.35rem;flex-wrap:wrap;min-width:0;flex:1}
.gs-pill,.gs-all{appearance:none;display:inline-flex;align-items:center;gap:.4rem;
  font:inherit;font-size:.75rem;line-height:1;padding:.5rem .7rem;border-radius:999px;
  border:1px solid var(--border);background:transparent;color:var(--muted-foreground);
  cursor:pointer;transition:background .16s,border-color .16s,color .16s,opacity .16s;
  min-height:2.75rem}
.gs-pill:hover,.gs-all:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent);color:var(--foreground)}
.gs-pill[data-on="1"],.gs-all[data-on="1"]{color:var(--foreground);border-color:color-mix(in srgb,var(--foreground) 26%,transparent);
  background:color-mix(in srgb,var(--card) 90%,transparent);box-shadow:var(--shadow-sm)}
/* 关掉的栏目：透明度 .72 + 虚线边框。
   曾经是 opacity:.45 —— 带文字的药丸被压到 45%，--muted-foreground 在 #fff 上本来只有 3.74:1，
   再乘 0.45 约 1.6:1，暗底上几乎看不见。主题只在纯图标上做低透明度，从不这样对待文字。 */
.gs-pill[data-on="0"]{opacity:.72;border-style:dashed}
.gs-pill b{font-variant-numeric:tabular-nums;font-weight:600;opacity:.6}
.gs-pill-dot{width:.5rem;height:.5rem;border-radius:50%;flex:0 0 .5rem;background:var(--gsec-other)}
.gs-pill-dot[data-gsec="0"]{background:var(--gsec-0)}
.gs-pill-dot[data-gsec="1"]{background:var(--gsec-1)}
.gs-pill-dot[data-gsec="2"]{background:var(--gsec-2)}
.gs-pill-dot[data-gsec="3"]{background:var(--gsec-3)}
.gs-pill-dot[data-gsec="4"]{background:var(--gsec-4)}
.gs-pill-dot[data-gsec="5"]{background:var(--gsec-5)}
.gs-all{font-weight:600}
.gs-count{font-size:.75rem;color:var(--muted-foreground);font-variant-numeric:tabular-nums;white-space:nowrap}

/* 搜索。下拉挂在输入框下方而不是替换工具栏：读者要一边看命中一边读原词。 */
.gs-find{position:relative;display:flex;align-items:center;gap:.3rem;min-width:0}
.gs-input{font:inherit;font-size:.8125rem;width:11rem;padding:.5rem .7rem;border-radius:999px;
  border:1px solid var(--border);background:transparent;color:inherit;min-height:2.75rem}
.gs-input::placeholder{color:var(--muted-foreground)}
/* 下拉与主题的 .dd-body 同一套语言：12px 圆角、92% 卡片底 + 12px 毛玻璃、令牌阴影。
   它此前是第二套下拉（不透明底 + 一次性大阴影），同一个控件在站内长出两种材质。

   宽度：桌面按内容给足 17rem、最宽 24rem，并让右缘贴住输入框右缘（right:0;left:auto）。
   曾经是 left:0;right:0 —— 也就是跟着 .gs-find 走，而 .gs-find 只由 11rem 的输入框撑开：
   一条十几个字的笔记标题被压成两行，行高相撞，顶部那行还会被 max-height 裁掉。
   宽度必须由下拉自己决定，而不是由它挂靠的输入框决定。 */
.gs-suggest{position:absolute;top:calc(100% + .35rem);right:0;left:auto;z-index:5;
  min-width:17rem;max-width:min(24rem,calc(100vw - 2rem));
  display:flex;flex-direction:column;padding:.25rem;border:1px solid var(--border);border-radius:12px;
  background:color-mix(in srgb,var(--card) 92%,transparent);
  backdrop-filter:blur(12px);-webkit-backdrop-filter:blur(12px);
  box-shadow:var(--shadow-md);max-height:16rem;overflow-y:auto;overflow-x:hidden}
.gs-suggest[hidden]{display:none}
/* 每一项：不收缩、不压扁、单行省略。
   flex-shrink:0 是这一条的关键——下拉是纵向 flex，项默认 min-height:auto 会被压到比内容更矮，
   而标题的 nowrap 又让它横向溢出到上一项，两者叠在一起就是「顶部文字被裁掉」的那一幕。
   min-height:2.5rem 保住 40px 的点击高度，line-height:1.35 让单行文字在 40px 里垂直居中。 */
.gs-sug{appearance:none;display:flex;align-items:center;gap:.45rem;flex-shrink:0;
  font:inherit;font-size:.8125rem;line-height:1.35;text-align:left;
  padding:.5rem .75rem;border:0;border-radius:.5rem;background:transparent;
  color:inherit;cursor:pointer;height:auto;min-height:2.5rem;min-width:0}
/* 标题本体：干净的尾部省略。flex:1 让它吃掉圆点之后的全部宽度，min-width:0 是省略号生效的前提
   ——flex 项的 min-width 默认是 auto（内容宽度），不归零就永远不会缩，ellipsis 也就永远不出现。 */
.gs-sug-t{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.gs-sug:hover{background:var(--accent)}

/* 舞台。touch-action:none 是硬要求：不加它，手指在图谱上滑动会把外层抽屉一起拖着滚，
   而读者以为自己只是在看一张图。 */
.gs-stage{position:relative;flex:1;min-height:min(72dvh,44rem);
  border:1px solid var(--border);border-radius:1rem;overflow:hidden;
  background:color-mix(in srgb,var(--background) 96%,var(--muted));
  /* 与 .graphlayer-panel 同一层阴影。--shadow-md 是给 1px 小卡片的一档，
     配在 min-height:72dvh 的舞台上几乎不可见。 */
  box-shadow:0 24px 64px -12px #00000040,0 4px 16px -4px #00000026}
.gs-stage .graph-svg{display:block;width:100%;height:100%;touch-action:none;user-select:none;-webkit-user-select:none}
/* Canvas 渲染（触控设备）。与 .graph-svg 同一套盒子规则：引擎在手机上换 canvas、在电脑上继续用
   SVG，两个元素的尺寸必须一致，否则同一页在两种设备上会得到两个高度。
   touch-action:none 同样是硬要求——手指在图谱上滑动不该把外层抽屉一起拖着滚。 */
.gs-stage .graph-canvas{display:block;width:100%;height:100%;touch-action:none;
  user-select:none;-webkit-user-select:none}
.gs-stage svg:not(.graph-svg){display:block;width:100%;height:auto}
.gs-empty{display:flex;flex-direction:column;align-items:center;justify-content:center;
  gap:.5rem;font-size:.875rem;color:var(--muted-foreground);text-align:center;
  padding:2rem 1rem 0;line-height:1.8}
.gs-empty[hidden]{display:none}

/* 图例与说明：一行，压在舞台下方。 */
.gs-note{display:flex;align-items:center;gap:.5rem;flex-wrap:wrap;
  font-size:.75rem;color:var(--muted-foreground);margin:.6rem .2rem 0;line-height:1.6}

/* 选中卡片。移动端是唯一的出口——轻点只选中，不跳转——因此它必须够大、够近、够明确。
   bottom 抬到 4.6rem（与 --fab-stack-2 同档）并让开安全区：本页目前不渲染底部胶囊，
   但卡片与 .dock 在同一条水平中线上，任何一天有人把胶囊加回来，1.1rem 会让两者完全重叠；
   而 1.1rem 也不够 iPhone 的 home indicator 高度。 */
.gs-card{position:fixed;left:50%;bottom:calc(4.6rem + env(safe-area-inset-bottom,0px));transform:translateX(-50%);
  z-index:35;width:min(92vw,26rem);
  display:flex;align-items:center;gap:.7rem;padding:.7rem .8rem;
  border:1px solid var(--border);border-radius:1rem;background:var(--card);
  box-shadow:0 22px 60px -14px #00000059;
  animation:gs-card-in .34s cubic-bezier(.22,1,.36,1) both}
.gs-card[hidden]{display:none}
@keyframes gs-card-in{from{opacity:0;translate:0 10px}to{opacity:1;translate:0 0}}
.gs-card-dot{width:.6rem;height:.6rem;border-radius:50%;flex:0 0 .6rem;background:var(--gsec-other)}
.gs-card-dot[data-gsec="0"]{background:var(--gsec-0)}
.gs-card-dot[data-gsec="1"]{background:var(--gsec-1)}
.gs-card-dot[data-gsec="2"]{background:var(--gsec-2)}
.gs-card-dot[data-gsec="3"]{background:var(--gsec-3)}
.gs-card-dot[data-gsec="4"]{background:var(--gsec-4)}
.gs-card-dot[data-gsec="5"]{background:var(--gsec-5)}
.gs-card-body{min-width:0;flex:1}
.gs-card-title{font-size:.875rem;font-weight:600;line-height:1.35;
  overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.gs-card-meta{font-size:.75rem;color:var(--muted-foreground);font-variant-numeric:tabular-nums}
/* .55rem 与主题的关闭钮同一刻度（.ask-close / .graphlayer-close / .table-full-close）。 */
.gs-card-go,.gs-card-close{appearance:none;font:inherit;border-radius:.55rem;cursor:pointer;
  display:inline-flex;align-items:center;justify-content:center;min-height:2.75rem}
.gs-card-go{padding:0 .9rem;font-size:.8125rem;font-weight:600;border:1px solid color-mix(in srgb,var(--foreground) 22%,transparent);
  background:color-mix(in srgb,var(--foreground) 7%,transparent);color:var(--foreground);white-space:nowrap}
.gs-card-go[hidden]{display:none}
.gs-card-go:hover{background:color-mix(in srgb,var(--foreground) 12%,transparent)}
.gs-card-close{width:2.75rem;border:0;background:transparent;color:var(--muted-foreground);font-size:1rem}
.gs-card-close:hover{background:var(--accent);color:var(--foreground)}

@media (max-width:860px){
  .gs-wrap{padding:1rem var(--layout-pad) 1.6rem}
  .gs-h1{font-size:1.25rem}
  /* 工具栏改成两行：第一行搜索 + 计数，第二行药丸整行。
     曾经是一行 flex-wrap，而 .gs-pills 带 flex:1：390px 宽的屏幕上它被挤成 91px 宽、341px 高
     的竖条（六颗药丸各占一行），搜索框与计数反而吃掉了剩下的宽度。
     这里用 grid 而不是 flex-direction:column：计数与搜索框在 DOM 里是平级兄弟，
     column 会把它们拆成两行，于是「双行」变成三行、工具栏又高回去。
     药丸 white-space:nowrap + flex:0 0 auto，使 6 颗四字栏目 + 「全部」在 345px 内容宽上
     整齐地折成几行紧凑横行，而不是被压扁成一列 341px 高的竖条。
     （一颗带圆点、四字名与计数的药丸约 106px，345px 一行放得下三颗，因此实际是 3 行约 140px；
     要压到 2 行只能去掉计数或把高度降到 44px 触控下限以下，两者都不划算。） */
  .gs-bar{display:grid;grid-template-columns:minmax(0,1fr) auto;align-items:center;
    gap:.55rem .5rem;padding:.65rem .75rem}
  .gs-find{grid-column:1;grid-row:1;width:100%;min-width:0}
  .gs-input{width:auto;flex:1;min-width:0}
  .gs-count{grid-column:2;grid-row:1;justify-self:end;white-space:nowrap}
  .gs-pills{grid-column:1 / -1;grid-row:2;width:100%;flex:none;display:flex;flex-wrap:wrap;gap:.35rem}
  .gs-pill,.gs-all{white-space:nowrap;flex:0 0 auto}
  /* 手机上下拉铺满搜索框：输入框已是整行宽，再给 17rem 的下限只会顶出视口。 */
  .gs-suggest{left:0;right:0;width:100%;min-width:0;max-width:none}
  .gs-stage{min-height:min(66dvh,30rem)}
}
@media (prefers-reduced-motion:reduce){
  .gs-card{animation:none}
  .gs-pill,.gs-all,.gs-sug,.gs-card-go,.gs-card-close{transition:none;animation:none}
}
@media print{.gs-bar,.gs-card,.gs-note{display:none}}
`

// blogGraphPage is the standalone page. It carries the shared chrome partials, so it is a first-
// class page of the site rather than a viewer bolted onto one.
//
// blogGraphPage 是独立页面。它带着共用的外壳片段，因此它是站点的一级页面，而不是挂在某处的一个查看器。
const blogGraphPage = `{{template "bloghead" .}}
<body class="is-graph">
<div class="backdrop"></div>
<div class="shell">
{{template "blogtopbar" .}}

<main class="gs-wrap">
  <div class="gs-head">
    <h1 class="gs-h1">知识图谱</h1>
    <p class="gs-sub"><b>{{.NodeCount}}</b> 个节点 · <b>{{.EdgeCount}}</b> 条关联 · 颜色即栏目，圆点大小即被引用次数</p>
  </div>

  <div class="gs-bar" role="group" aria-label="图谱筛选与搜索">
    <div class="gs-pills" id="gs-pills">
      <button type="button" class="gs-all" id="gs-all" data-on="1" aria-pressed="true">全部</button>
      {{range .Pills}}<button type="button" class="gs-pill" data-idx="{{.Idx}}" data-on="1" aria-pressed="true"><i class="gs-pill-dot" data-gsec="{{.Idx}}"></i>{{.Name}}<b>{{.Count}}</b></button>{{end}}
    </div>
    <div class="gs-find">
      <input class="gs-input" id="gs-search" type="search" autocomplete="off" spellcheck="false"
             placeholder="搜节点名…" aria-label="搜索节点">
      <div class="gs-suggest" id="gs-suggest" hidden></div>
    </div>
    <span class="gs-count" id="gs-count">全部 {{.NodeCount}} 个节点</span>
  </div>

  <div class="gs-stage" id="graph-standalone">{{.GraphSVG}}</div>
  <div class="gs-empty" id="gs-empty" hidden>
    <p>这张图还是空的。</p>
    <p>分享第一篇笔记之后，它就会长出来。</p>
  </div>

  <p class="gs-note">{{.GraphNote}}　悬停或轻点节点可高亮一跳邻居；拖动节点、滚轮缩放。</p>
</main>

<div class="gs-card" id="gs-card" role="dialog" aria-label="节点信息" hidden>
  <span class="gs-card-dot" id="gs-card-dot"></span>
  <div class="gs-card-body">
    <div class="gs-card-title" id="gs-card-title"></div>
    <div class="gs-card-meta" id="gs-card-meta"></div>
  </div>
  <a class="gs-card-go" id="gs-card-go" href="#">前往阅读 →</a>
  <button type="button" class="gs-card-close" id="gs-card-close" aria-label="关闭">✕</button>
</div>

{{template "blogfooter" .}}
</div>
<script type="application/json" id="graph-data-global">{{.GraphJSON}}</script>
<script type="module" id="graph-engine">{{.GraphJS}}</script>
</body>
</html>`

var blogGraphPageTmpl = template.Must(template.New("blog-graph-page").Funcs(blogAssetFuncs).Parse(blogFooterLegal + blogChromePartials + blogGraphPage))

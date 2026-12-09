package routers

import (
	"bytes"
	"context"
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
)

// Whole-site search: one JSON endpoint for the Spotlight panel and one server-rendered page for
// everyone else.
//
// The page exists because the panel is a convenience, not the feature. A reader who bookmarks a
// search, who has JavaScript off, or who arrives from a shared link must still get results — so
// `/blog/search?q=` renders the same hits server-side, in the same chrome as the list pages.
//
// 全站搜索：一个给 Spotlight 浮窗用的 JSON 端点，以及一个服务端渲染的结果页。
//
// 结果页之所以存在，是因为浮窗只是便利而不是功能本身。收藏了某次搜索的读者、关掉 JavaScript 的
// 读者、从分享链接进来的读者，都必须能看到结果——因此 `/blog/search?q=` 用与列表页相同的外壳
// 在服务端渲染同一批命中。

// blogSearchView is /blog/search.
//
// Hits carry pre-escaped SnippetHTML, so the template inserts them as HTML rather than as text.
// Everything else on a hit is a plain string and is escaped by html/template as usual.
//
// blogSearchView 是 /blog/search。
//
// 命中携带的是已转义的 SnippetHTML，因此模板把它当 HTML 而不是文本插入。命中上的其它字段都是
// 普通字符串，由 html/template 照常转义。
type blogSearchView struct {
	blogChrome
	Query    string
	Section  string
	Kicker   string
	Items    []*blogSearchHitView
	Total    int
	Examples []string
	// QueryEscaped is the query as it appears in a link. It is the raw text, not a pre-escaped
	// one: html/template already percent-encodes a value placed in an href, and pre-escaping it
	// would encode the percent signs themselves (%E6 became %25E6).
	//
	// QueryEscaped 是链接里出现的查询串。它是原文而不是预先转义过的：
	// html/template 已经会对放进 href 的值做百分号编码，再预转义一次会把百分号本身也编码
	// （%E6 变成 %25E6）。
	QueryEscaped string
	Chips        []blogSearchChipView
	// Filtered marks that a section filter is active, so the page can offer "clear filter"
	// without guessing from an empty string.
	//
	// Filtered 标记栏目筛选生效，使页面能提供「清除筛选」而不必从空串去猜。
	Filtered   bool
	DockJS     template.JS
	AskEnabled bool
}

// blogSearchChipView is one section filter chip.
// blogSearchChipView 是栏目筛选块里的一枚芯片。
type blogSearchChipView struct {
	Name        string
	SlugEscaped string
	Count       int
	Active      bool
}

// blogSearchHitView is one result row on the page.
// blogSearchHitView 是页面上的一行结果。
type blogSearchHitView struct {
	Title        string
	SectionName  string
	Breadcrumb   string
	HeadingTitle string
	TargetURL    string
	UpdatedAt    string
	Snippet      template.HTML
}

// blogSearchPageTmpl is the results page.
//
// It reuses the shared chrome partials (head, top bar, footer, nav dock) rather than a copy of
// them: the top bar is the only way back to the rest of the blog, and a second copy of it is how
// the four older templates drifted apart.
//
// blogSearchPageTmpl 是结果页。
//
// 它复用共用的外壳片段（head、顶栏、页脚、底部胶囊）而不是复制一份：顶栏是回到博客其它地方的
// 唯一入口，而第二份拷贝正是旧版四个模板彼此漂移的原因。
var blogSearchPageTmpl = template.Must(template.New("blog-search").Funcs(blogAssetFuncs).Parse(blogFooterLegal + blogChromePartials + `
{{template "bloghead" .}}
<body class="is-list">
<div class="backdrop"></div>
<div class="shell">
{{template "blogtopbar" .}}

<div class="list-wrap">
  <main class="list-main">
    <h1 class="list-kicker">{{.Kicker}}{{if .Total}}<span class="list-count">{{.Total}}</span>{{end}}</h1>

    <form class="search-form" method="get" action="/blog/search" role="search">
      <input class="search-input" type="search" name="q" value="{{.Query}}" placeholder="搜索标题、正文或 #小节…" maxlength="100" aria-label="搜索全站" autofocus>
      {{if .Section}}<input type="hidden" name="section" value="{{.Section}}">{{end}}
      <button class="search-go" type="submit" aria-label="搜索">搜索</button>
    </form>

    {{if .Chips}}
    <nav class="search-filters" aria-label="按栏目筛选">
      <a class="search-chip{{if not .Filtered}} is-on{{end}}" href="/blog/search?q={{.QueryEscaped}}">全部</a>
      {{range .Chips}}<a class="search-chip{{if .Active}} is-on{{end}}" href="/blog/search?q={{$.QueryEscaped}}&amp;section={{.SlugEscaped}}">{{.Name}}<span class="search-chip-n">{{.Count}}</span></a>{{end}}
    </nav>
    {{end}}

    {{if .Items}}
    <ul class="search-list">
      {{range .Items}}
      <li class="search-hit">
        <a class="search-hit-link" href="{{.TargetURL}}">
          <span class="search-hit-top">
            {{if .SectionName}}<span class="search-hit-sec">{{.SectionName}}</span>{{end}}
            <span class="search-hit-title">{{.Title}}</span>
            {{if .HeadingTitle}}<span class="search-hit-sep" aria-hidden="true">›</span><span class="search-hit-head">#{{.HeadingTitle}}</span>{{end}}
          </span>
          {{if .Snippet}}<span class="search-hit-snip">{{.Snippet}}</span>{{end}}
          {{if .Breadcrumb}}<span class="search-hit-path">{{.Breadcrumb}}{{if .UpdatedAt}} · {{.UpdatedAt}}{{end}}</span>{{else if .UpdatedAt}}<span class="search-hit-path">{{.UpdatedAt}}</span>{{end}}
        </a>
      </li>
      {{end}}
    </ul>
    {{else if .Query}}
    <div class="search-empty">
      <p class="search-empty-t">没有找到与「{{.Query}}」相关的笔记。</p>
      <p class="search-empty-x">换个说法试试，或者只输入一个关键词。已发布笔记里没有的内容，这里也不会凭空出现。</p>
    </div>
    {{else}}
    <div class="search-empty">
      <p class="search-empty-t">输入关键词开始搜索</p>
      <p class="search-empty-x">任意页面上按 <kbd>⌘</kbd><kbd>K</kbd>（Windows 为 <kbd>Ctrl</kbd><kbd>K</kbd>）或 <kbd>/</kbd> 可直接呼出搜索浮窗。</p>
      <div class="search-samples">
        {{range .Examples}}<a class="search-chip" href="/blog/search?q={{.}}">{{.}}</a>{{end}}
      </div>
    </div>
    {{end}}
  </main>

  <aside class="list-rail">
    <div class="card card-rail">
      <h2 class="rail-title">搜索提示</h2>
      <ul class="search-tips">
        <li>命中某个小节时，链接会直接跳到那一节。</li>
        <li>标题与小节名命中排在正文命中之前。</li>
        <li>只搜索已发布的笔记。</li>
      </ul>
    </div>
  </aside>
</div>

{{template "blogfooter" .}}
</div>
{{template "navdock" .}}
{{if .DockJS}}<script>{{.DockJS}}</script>{{end}}
<script src="/blog/feed.js?v={{assetVer}}" defer></script>
<script src="/blog/lightbox.js?v={{assetVer}}" defer></script>
<!-- 版本令牌必须是 {{searchAssetVer}}（即 blogSearchAssetVer），不是 {{assetVer}}。
     后者是进程启动时刻，每次重启 URL 都变，search.js 那一年的 immutable 缓存永远命中不了。
     共用 head 片段与两个阅读模板都走同一个函数，这里也一样。 -->
<script src="/blog/search.js?v={{searchAssetVer}}" defer></script>
</body>
</html>
`))

// blogSearchExamples are the words the empty state offers.
//
// They are the vault's own vocabulary rather than generic placeholders: a reader who sees 根管治疗
// learns in one glance that this searches dental notes, which is the only thing an empty state has
// to teach.
//
// blogSearchExamples 是空态提供的示例词。
//
// 它们取自仓库自己的词汇而不是通用占位：看到「根管治疗」的读者一眼就知道这里搜的是口腔笔记，
// 而这是空态唯一需要教会的事。
var blogSearchExamples = []string{"根管治疗", "牙周炎", "上颌第一磨牙", "种植", "拔牙 并发症", "修复"}

// blogSearchCapable is the narrow capability the router needs.
//
// It is a type assertion rather than a method on service.ShareService on purpose: the interface
// file belongs to another workstream, and widening it here would mean every mock in the tree has
// to grow a method that only these three handlers ever call. A service that does not implement it
// gets a clear 503 instead of a nil-pointer panic.
//
// blogSearchCapable 是路由层需要的窄能力。
//
// 用类型断言而不是给 service.ShareService 加方法是有意的：接口文件属于另一条工作线，在这里拓宽它
// 意味着树里每个 mock 都要长出一个只有这三个处理器会调用的方法。未实现它的服务得到明确的 503，
// 而不是一次空指针崩溃。
type blogSearchCapable interface {
	SearchBlog(ctx context.Context, uid int64, query, section string, limit int) (*service.BlogSearchResult, error)
}

// blogSearchOf resolves the capability once per request.
// blogSearchOf 每个请求解析一次该能力。
func blogSearchOf(svc service.ShareService) (blogSearchCapable, bool) {
	searchable, ok := svc.(blogSearchCapable)
	return searchable, ok
}

// blogSearchAssetVer is the one token every template puts in the search script URL.
//
// It is a hand-bumped literal rather than blogAssetVer (the process start time) because the two
// files are invalidated by different events. The theme and reader scripts are compiled into the
// binary, so any deploy changes their bytes and the process start time is a correct token for
// them. search.js is also compiled in, but its year-long immutable cache is only worth breaking
// when its bytes change, and a token that moves on every restart would make every reader
// re-download it after every deploy that touched nothing in it.
//
// The single source of truth is this constant: the shared head partial and both reading
// templates render it through the `searchAssetVer` template function, and the handler below
// compares the request against it. Bumping it here therefore invalidates every stale URL the
// moment it is deployed, with no second file to remember. That is the whole point — before this
// was wired through, three templates pinned `?v=s1` by hand and the constant could not move
// without silently leaving them behind on a year-long cache.
//
// blogSearchAssetVer 是全站模板写进搜索脚本 URL 的唯一令牌。
//
// 它是手工递增的字面量而不是 blogAssetVer（进程启动时刻），因为两个文件被不同的事件失效。
// 主题与阅读脚本编译在二进制里，任何部署都会改变它们的字节，因此进程启动时刻对它们是正确的令牌。
// search.js 同样编译在二进制里，但它那一年的 immutable 缓存只在字节真的变化时才值得打破，
// 而一个每次重启都变的令牌，会让读者在每次「根本没碰它」的部署之后重新下载一遍。
//
// 唯一真相就是下面这个常量：共用 head 片段与两个阅读模板都通过 `searchAssetVer` 模板函数渲染它，
// 处理器则拿请求与它比对。因此在这里递增，就会在部署的那一刻让所有陈旧 URL 失效，不需要记得去改
// 第二个文件。这正是重点所在——在把它接通之前，三个模板各自手写 `?v=s1`，常量一动就会把它们
// 悄悄留在一年缓存上。
// s2: the Spotlight panel's horizontal scrollbar fix. The bytes changed, so the token has to.
//
// s2：Spotlight 面板横向滚动条的修复。字节变了，令牌就必须跟着变。
const blogSearchAssetVer = "s2"

// blogSearchAssetCacheControl returns the cache header for one request.
//
// blogSearchAssetCacheControl 返回单个请求的缓存头。
func blogSearchAssetCacheControl(requested string) string {
	if strings.TrimSpace(requested) == blogSearchAssetVer {
		return blogAssetCacheControl
	}
	// No token, or a token from an older deploy: the bytes may already differ from what this
	// process serves, so they must not be pinned for a year.
	//
	// 没有令牌，或令牌来自旧部署：字节可能已与本进程发出的不同，因此不能钉一年。
	return "no-cache"
}

// registerBlogSearchRoutes wires the search endpoint, its page and its script.
//
// The router is a gin.IRouter rather than *gin.Engine: the mount point is the blog group, which
// carries the visit recorder and keeps every blog path in one place. Both *gin.Engine and
// *gin.RouterGroup satisfy IRouter, so either call site compiles — and the group's empty prefix
// means the paths below are the same ones an engine-level mount would produce.
//
// registerBlogSearchRoutes 挂上搜索端点、它的结果页与脚本。
//
// 参数是 gin.IRouter 而不是 *gin.Engine：挂载点是博客分组，它带着访问记录器，并把所有博客路径
// 收在一处。*gin.Engine 与 *gin.RouterGroup 都满足 IRouter，因此两种调用点都能编译——
// 而该分组的空前缀意味着下面这些路径与挂在 engine 上完全一致。
func registerBlogSearchRoutes(r gin.IRouter, appContainer *app.App) {
	shareSvc := appContainer.ShareService
	if shareSvc == nil {
		return
	}
	searchSvc, searchable := blogSearchOf(shareSvc)

	// The JSON endpoint the Spotlight panel reads. It answers an empty array for an empty query
	// rather than an error: the panel opens before anyone has typed, and a 400 on open would show
	// up in the console on every page view.
	//
	// Spotlight 浮窗读取的 JSON 端点。空查询返回空数组而不是错误：浮窗在任何人输入之前就打开了，
	// 而一打开就 400 会让每次页面浏览都在控制台留下一条报错。
	r.GET("/api/blog/search", func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		uid := blogUID(appContainer.Config().Blog.UID)

		if !searchable {
			c.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "搜索服务不可用"})
			return
		}

		limit := blogSearchLimitParam(c.Query("limit"))
		result, err := searchSvc.SearchBlog(c.Request.Context(), uid, c.Query("q"), c.Query("section"), limit)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "搜索失败：" + err.Error()})
			return
		}
		// Short-lived: a note edited now must show up on the next keystroke, and the response is
		// a few kilobytes.
		//
		// 短缓存：刚编辑过的笔记必须在下一次按键就出现，而响应只有几 KB。
		c.Header("Cache-Control", "public, max-age=15")
		c.JSON(http.StatusOK, result)
	})

	// The page. HEAD is registered separately because gin does not route it to GET.
	// 结果页。HEAD 单独注册，因为 gin 不会把它路由到 GET。
	r.GET("/blog/search", func(c *gin.Context) { serveBlogSearch(c, appContainer, shareSvc) })
	r.HEAD("/blog/search", func(c *gin.Context) { serveBlogSearch(c, appContainer, shareSvc) })

	// The panel. Gated by the blog switch only — it decorates pages that already exist and needs
	// no upstream configuration, so tying it to the Q&A flag would make search vanish whenever the
	// model was off.
	//
	// 浮窗脚本。只受博客总开关约束——它装饰的是本来就存在的页面，不需要任何上游配置，
	// 把它绑到问答开关上会导致模型一关、搜索就消失。
	search := func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		c.Header("Content-Type", "application/javascript; charset=utf-8")
		c.Header("Cache-Control", blogSearchAssetCacheControl(c.Query("v")))
		c.String(http.StatusOK, blogSearchScript)
	}
	r.GET("/blog/search.js", search)
	r.HEAD("/blog/search.js", search)
}

// blogSearchLimitParam clamps the requested page size.
//
// A non-numeric or non-positive value means "the default", not an error: the panel always sends a
// number, so a bad one can only come from a hand-written URL.
//
// blogSearchLimitParam 夹取请求的条数。
//
// 非数字或非正数表示「用默认值」而不是错误：浮窗总是发数字，因此坏值只可能来自手写 URL。
func blogSearchLimitParam(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return 0 // the service applies its own default
	}
	if n > 40 {
		return 40
	}
	return n
}

// serveBlogSearch renders /blog/search.
// serveBlogSearch 渲染 /blog/search。
func serveBlogSearch(c *gin.Context, appContainer *app.App, shareSvc service.ShareService) {
	cfg, ok := blogEnabled(c, appContainer)
	if !ok {
		return
	}
	searchSvc, searchable := blogSearchOf(shareSvc)
	if !searchable {
		blogErrorPage(c, appContainer, http.StatusServiceUnavailable, "搜索",
			"搜索暂不可用",
			"这个部署没有提供全站搜索能力。",
			[]string{"回到全部笔记。"},
		)
		return
	}
	siteTitle := blogSiteTitle(cfg.Title)
	icp, mps, mpCode := blogFiling(cfg)
	uid := blogUID(cfg.UID)
	base := blogBaseURL(c, appContainer)
	publishedOnly := !strings.EqualFold(strings.TrimSpace(cfg.GraphScope), "all")

	query := strings.TrimSpace(c.Query("q"))
	section := strings.TrimSpace(c.Query("section"))

	result, err := searchSvc.SearchBlog(c.Request.Context(), uid, query, section, 40)
	if err != nil {
		blogFail(c, appContainer, err.Error())
		return
	}

	// The top bar's page entries and the section chips come from one navigation read, which is a
	// map copy over the cached source list rather than another pass over the notes.
	//
	// 顶栏的页面入口与栏目筛选块来自同一次导航读取——它对缓存好的来源清单做一次映射拷贝，
	// 而不是又扫一遍笔记。
	pages, nav := []dto.BlogNavPageDTO(nil), []dto.BlogNavNode(nil)
	sections := []*dto.BlogSectionDTO(nil)
	if n, nerr := shareSvc.GetBlogNav(c.Request.Context(), uid); nerr == nil && n != nil {
		pages = n.Pages
		nav = n.Tree
	}
	if home, herr := shareSvc.GetBlogHome(c.Request.Context(), uid, base, publishedOnly, 0); herr == nil && home != nil {
		sections = home.Sections
	}

	items := make([]*blogSearchHitView, 0, len(result.Items))
	for _, it := range result.Items {
		if it == nil {
			continue
		}
		items = append(items, &blogSearchHitView{
			Title:        it.Title,
			SectionName:  it.SectionName,
			Breadcrumb:   it.Breadcrumb,
			HeadingTitle: it.HeadingTitle,
			TargetURL:    it.TargetURL,
			UpdatedAt:    it.UpdatedAt,
			// Already escaped by the service, which is the only place that knows where the match
			// offsets are. See blogSearchSnippet.
			//
			// 已由服务层转义，因为只有那里知道命中位置。见 blogSearchSnippet。
			Snippet: template.HTML(it.SnippetHTML),
		})
	}

	kicker := "搜索"
	switch {
	case query != "" && section != "":
		kicker = "在「" + section + "」中搜索"
	case query != "":
		kicker = "搜索结果"
	}

	chips := make([]blogSearchChipView, 0, len(sections))
	for _, sec := range sections {
		if sec == nil {
			continue
		}
		chips = append(chips, blogSearchChipView{
			Name:        sec.Name,
			SlugEscaped: sec.Slug,
			Count:       sec.Count,
			Active:      sec.Name == section || sec.Slug == section,
		})
	}

	canonical := strings.TrimRight(base, "/") + "/blog/search"
	desc := siteTitle + " — 全站搜索"
	if query != "" {
		desc = "搜索「" + query + "」的结果 — " + siteTitle
	}

	var buf bytes.Buffer
	if err := blogSearchPageTmpl.Execute(&buf, blogSearchView{
		blogChrome: blogChrome{
			Title:    kicker + " · " + siteTitle,
			SiteName: siteTitle,
			ICP:      icp,
			MPS:      mps,
			MPSCode:  mpCode,
			// A query page is a generated view of the same content: indexing every phrase a
			// reader typed would fill a crawler's index with duplicates. The bare landing page
			// stays indexable when the blog allows it.
			//
			// 带查询的页面是同一份内容的生成视图：把读者输入的每个短语都收录，只会让爬虫索引里
			// 塞满重复项。无查询的落地页在博客允许收录时仍然可收录。
			Indexable:   blogIndexable(cfg.Indexable) && query == "",
			Canonical:   canonical,
			Description: desc,
			FeedURL:     strings.TrimRight(base, "/") + "/blog/rss.xml",
			OGImage:     blogDefaultOGImage(base),
			// The page's own stylesheet is inlined with the theme, not injected by search.js.
			//
			// 页面样式与主题一起内联，而不是等 search.js 注入：
			// .search-form / .search-input / .search-chip / .search-hit* / .search-empty* 全部定义在
			// blogSearchCSS 里，而唯一的另一条投递路径是 /blog/search.js 执行到一半时 createElement('style')。
			// 那意味着每次打开结果页都先画出一帧完全无样式的裸列表再突然变成卡片（全站唯一还有 FOUC 的页面），
			// 而且脚本被拦、被 CSP 挡、或读者禁用 JS 时，搜索页永久无样式。
			// blogWrongBook.go:102 与 blog_graph_fragment.go:422 已经是这个写法，搜索页是三个新增页里唯一漏掉的。
			//
			// blogSearchCSS 同时含 .sp-*（浮窗）与 .search-*（结果页）。内联后 .sp-* 会进入每个含搜索脚本的
			// 页面——这是可接受的（.sp-root{display:none} 直到 .is-open），且脚本在注入自己那一份之前会
			// 先探测规则是否已经生效，因此这里内联不会变成两份重复规则。
			CSS:      template.CSS(blogCSSServed() + blogSearchCSS),
			Pages:    pages,
			HasShelf: shelfHasBooks(),
			Sections: sections,
			Nav:      nav,
			TintJS:   template.JS(blogTintJS()),
		},
		Query:        query,
		Section:      section,
		Kicker:       kicker,
		Items:        items,
		Total:        result.Total,
		Examples:     blogSearchExamples,
		QueryEscaped: query,
		Chips:        chips,
		Filtered:     section != "",
		DockJS:       template.JS(blogNavDockJS()),
		AskEnabled:   blogAskEnabled(appContainer),
	}); err != nil {
		blogFail(c, appContainer, err.Error())
		return
	}

	c.Header("Content-Type", "text/html; charset=utf-8")
	// Shorter than a list page: the result of a search is the one page where a note edited a
	// minute ago must appear.
	//
	// 比列表页更短：搜索结果正是「一分钟前刚改过的笔记必须出现」的那一页。
	c.Header("Cache-Control", "public, max-age=15")
	c.Status(http.StatusOK)
	_, _ = c.Writer.Write(buf.Bytes())
}

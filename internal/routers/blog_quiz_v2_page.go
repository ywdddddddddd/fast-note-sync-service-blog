package routers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"html/template"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
)

// The exercise workbench pages.
//
// Two addresses, one page: /blog/quiz opens the plan view, /blog/quiz/wrong-book opens the wrong
// book. They share a template, a stylesheet and a script because they are the same application —
// the second address exists so an old bookmark, or a link from an article, lands on the view it
// names instead of on a hub the reader then has to navigate.
//
// The workbench itself is rendered client-side into #fns-quiz-app. The server sends the chrome,
// the stylesheet and the script, and nothing else: the question bank is 35k rows and must never
// be part of a page response, both because of its size and because a page response is the one
// thing a crawler can read.
//
// 刷题工作台的两个页面。
//
// 两个地址、一个页面：/blog/quiz 打开计划视图，/blog/quiz/wrong-book 打开错题本。它们共用一份模板、
// 一份样式与一份脚本，因为它们是同一个应用——第二个地址存在的意义是让旧书签或文章里的链接落到
// 它所指的那个视图，而不是落到一个还得再点一次的中枢页。
//
// 工作台本身由客户端渲染进 #fns-quiz-app。服务端只发外壳、样式与脚本，别的什么都不发：
// 题库有三万五千行，绝不能成为页面响应的一部分——既因为体积，也因为页面响应是爬虫唯一读得到的东西。

// quizPageView is the workbench page's data.
//
// InitialTab is the view the script opens first; GateEnabled tells it whether a logout entry is
// meaningful (there is nothing to log out of when the site has no passphrase configured).
//
// quizPageView 是工作台页面的数据。
//
// InitialTab 是脚本首先打开的视图；GateEnabled 告诉它「退出」入口是否有意义
// （站点没配口令时没有可退出的东西）。
type quizPageView struct {
	blogChrome
	InitialTab  string
	GateEnabled bool
	// IsGuest 标记当前响应是否为免口令本地游客模式外壳（/blog/quiz/guest）。
	IsGuest bool
}

// quizAssetHash builds a short content-addressed version token for one workbench asset.
//
// quizAssetHash 为一份工作台静态资源生成短内容哈希版本令牌。
func quizAssetHash(prefix string, body []byte) string {
	sum := sha256.Sum256(body)
	return prefix + "-" + hex.EncodeToString(sum[:4])
}

var (
	quizJSBytesOnce    = sync.OnceValue(func() []byte { return []byte(blogQuizV2Script) })
	quizGuestBytesOnce = sync.OnceValue(func() []byte { return []byte(blogQuizV2GuestScript) })
	quizCSSBytesOnce   = sync.OnceValue(func() []byte { return []byte(minifyCSS(blogQuizV2CSS)) })

	quizJSGzipOnce    sync.Once
	quizJSGzipBody    []byte
	quizGuestGzipOnce sync.Once
	quizGuestGzipBody []byte
	quizCSSGzipOnce   sync.Once
	quizCSSGzipBody   []byte

	blogQuizV2AssetVer string
	quizGuestAssetVer  string
	quizCSSVer         string
)

func init() {
	blogQuizV2AssetVer = quizAssetHash("q26", quizJSBytesOnce())
	quizGuestAssetVer = quizAssetHash("q26", quizGuestBytesOnce())
	quizCSSVer = quizAssetHash("q26", quizCSSBytesOnce())
}

func quizJSBytes() []byte    { return quizJSBytesOnce() }
func quizGuestBytes() []byte { return quizGuestBytesOnce() }
func quizCSSBytes() []byte   { return quizCSSBytesOnce() }

func quizJSGzip() []byte    { return blogGzipOf(&quizJSGzipOnce, &quizJSGzipBody, quizJSBytes()) }
func quizGuestGzip() []byte { return blogGzipOf(&quizGuestGzipOnce, &quizGuestGzipBody, quizGuestBytes()) }
func quizCSSGzip() []byte   { return blogGzipOf(&quizCSSGzipOnce, &quizCSSGzipBody, quizCSSBytes()) }

func quizETagMatches(header, etag string) bool {
	for _, part := range strings.Split(header, ",") {
		p := strings.TrimSpace(part)
		if p == "*" || p == etag {
			return true
		}
		if strings.HasPrefix(p, "W/") && strings.TrimPrefix(p, "W/") == etag {
			return true
		}
	}
	return false
}

// serveQuizAsset writes one immutable workbench asset with precompressed gzip, ETag/304 and
// zero-copy HEAD handling.
//
// serveQuizAsset 下发一份 immutable 工作台静态资源：预压缩 gzip、ETag/304 与零拷贝 HEAD。
func serveQuizAsset(c *gin.Context, contentType, cacheControl, ver string, body, compressed []byte) {
	c.Header("Content-Type", contentType)
	c.Header("Cache-Control", cacheControl)
	c.Header("Vary", "Accept-Encoding")
	useGzip := len(compressed) > 0 && strings.Contains(c.GetHeader("Accept-Encoding"), "gzip")
	etag := `"` + ver + `"`
	if useGzip {
		etag = `"` + ver + `-gz"`
	}
	c.Header("ETag", etag)
	if inm := c.GetHeader("If-None-Match"); inm != "" && quizETagMatches(inm, etag) {
		c.Status(http.StatusNotModified)
		return
	}
	payload := body
	if useGzip {
		c.Header("Content-Encoding", "gzip")
		payload = compressed
	}
	c.Header("Content-Length", strconv.Itoa(len(payload)))
	if c.Request.Method == http.MethodHead {
		c.Status(http.StatusOK)
		return
	}
	c.Status(http.StatusOK)
	_, _ = c.Writer.Write(payload)
}

// blogNavCacheEntry is one short-lived in-process GetBlogNav result.
//
// blogNavCacheEntry 是一条短 TTL 进程内 GetBlogNav 缓存。
type blogNavCacheEntry struct {
	nav *dto.BlogNavDTO
	at  time.Time
}

const blogNavCacheTTL = 30 * time.Second

var (
	blogNavCacheMu sync.Mutex
	blogNavCache   = map[int64]blogNavCacheEntry{}
)

func cachedBlogNav(ctx context.Context, appContainer *app.App, uid int64) *dto.BlogNavDTO {
	now := time.Now()
	blogNavCacheMu.Lock()
	if e, ok := blogNavCache[uid]; ok && now.Sub(e.at) < blogNavCacheTTL {
		nav := e.nav
		blogNavCacheMu.Unlock()
		return nav
	}
	blogNavCacheMu.Unlock()
	n, err := appContainer.ShareService.GetBlogNav(ctx, uid)
	if err != nil || n == nil {
		return nil
	}
	blogNavCacheMu.Lock()
	blogNavCache[uid] = blogNavCacheEntry{nav: n, at: now}
	blogNavCacheMu.Unlock()
	return n
}

// registerBlogQuizV2PageRoutes wires the two pages and the workbench script.
//
// Every path here is a literal segment, so all three must be registered before "/blog/:slug" —
// otherwise "quiz" would be read as a note whose slug happens to be "quiz".
//
// registerBlogQuizV2PageRoutes 挂上两个页面与工作台脚本。
//
// 这里的每个路径都是字面段，因此三者都必须在 "/blog/:slug" 之前注册——
// 否则 "quiz" 会被当成一篇 slug 恰好叫 quiz 的笔记。
func registerBlogQuizV2PageRoutes(r gin.IRoutes, appContainer *app.App) {
	quiz := func(c *gin.Context) {
		serveBlogQuizPage(c, appContainer, "plan", "/blog/quiz")
	}
	r.GET("/blog/quiz", quiz)
	r.HEAD("/blog/quiz", quiz)

	wrong := func(c *gin.Context) {
		serveBlogQuizPage(c, appContainer, "wrong", "/blog/quiz/wrong-book")
	}
	r.GET("/blog/quiz/wrong-book", wrong)
	r.HEAD("/blog/quiz/wrong-book", wrong)

	// 本地游客模式独立外壳：不走口令 Cookie 门禁，仍挂 private/no-store 防止共享缓存错混。
	guest := func(c *gin.Context) {
		serveBlogQuizPageMode(c, appContainer, "plan", "/blog/quiz/guest", true)
	}
	r.GET("/blog/quiz/guest", guest)
	r.HEAD("/blog/quiz/guest", guest)

	// The workbench logic. It is the only asset under this prefix that is not behind the gate:
	// the gate page itself needs no script, and a browser that is about to be shown the unlock
	// page has no use for 200 KB of answering UI. Serving it publicly also means the long
	// immutable cache below is honest — the bytes contain no question and no reader state.
	//
	// 工作台逻辑。它是这个前缀下唯一不在门禁之后的资源：解锁页本身不需要脚本，
	// 而一个即将看到解锁页的浏览器也用不上 200 KB 的答题界面。公开提供它同时让下面那条
	// 一年 immutable 缓存变得诚实——这些字节里没有题目，也没有任何读者状态。
	script := func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		serveQuizAsset(c, "application/javascript; charset=utf-8",
			"public, max-age=31536000, immutable", blogQuizV2AssetVer, quizJSBytes(), quizJSGzip())
	}
	r.GET("/blog/quiz.js", script)
	r.HEAD("/blog/quiz.js", script)

	// 游客本地适配器脚本：公开、长缓存，必须先于 quiz.js 执行以挂接 __qzGuestFetch。
	guestScript := func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		serveQuizAsset(c, "application/javascript; charset=utf-8",
			"public, max-age=31536000, immutable", quizGuestAssetVer, quizGuestBytes(), quizGuestGzip())
	}
	r.GET("/blog/quiz-guest.js", guestScript)
	r.HEAD("/blog/quiz-guest.js", guestScript)

	// 工作台本体样式：外链 immutable CSS，避免把 141KB 样式内联进每个页面响应。
	//
	// Workbench stylesheet: external immutable CSS instead of inlining 141 KB into every page.
	css := func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		serveQuizAsset(c, "text/css; charset=utf-8",
			"public, max-age=31536000, immutable", quizCSSVer, quizCSSBytes(), quizCSSGzip())
	}
	r.GET("/blog/quiz.css", css)
	r.HEAD("/blog/quiz.css", css)

	// Static tip QR image shared by the blog Q&A panel ("问道 AI") and the quiz AI coach card.
	// Public by design — it carries no reader state and must remain visible on unlocked blog pages.
	//
	// 全站博客「问道 AI」与刷题 AI 诊断共用的赞赏二维码静态端点。
	// 不走口令门禁，按配置路径实时读取并附带一天公开缓存。
	tipQR := func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		p := appContainer.Config().Blog.AITipQRFile()
		st, err := os.Stat(p)
		if err != nil || st.IsDir() {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		c.Header("Cache-Control", "public, max-age=86400")
		c.Header("Content-Type", quizTipQRContentType(p))
		c.File(p)
	}
	r.GET("/blog/ai-tip-qr.jpg", tipQR)
	r.HEAD("/blog/ai-tip-qr.jpg", tipQR)
}

func quizTipQRContentType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	default:
		return "image/jpeg"
	}
}

// serveBlogQuizPage renders one workbench view, or the unlock page in front of it.
//
// The gate is checked before anything is rendered, and the page it sends is the same one the
// shelf uses: one passphrase, one cookie, one unlock page. When no passphrase is configured the
// gate is skipped entirely, which is what keeps a self-hosted deployment working unchanged.
//
// serveBlogQuizPage 渲染一个工作台视图，或者在它前面渲染解锁页。
//
// 门禁在任何渲染之前检查，它发出的页面与书架用的是同一个：一个口令、一个 Cookie、一个解锁页。
// 未配置口令时门禁被完全跳过，这正是自托管部署保持原样的原因。
func serveBlogQuizPage(c *gin.Context, appContainer *app.App, initialTab, next string) {
	serveBlogQuizPageMode(c, appContainer, initialTab, next, false)
}

func serveBlogQuizPageMode(c *gin.Context, appContainer *app.App, initialTab, next string, isGuest bool) {
	cfg, ok := blogEnabled(c, appContainer)
	if !ok {
		return
	}
	gateEnabled := false
	if !isGuest {
		svc := quizV2Service(appContainer)
		gateEnabled = svc != nil && svc.GateEnabled()
		if gateEnabled {
			if _, authed := resolveStudyProfile(c, svc); !authed {
				renderStudyGatePage(c, appContainer, next, "刷题")
				return
			}
		}
	}

	siteTitle := blogSiteTitle(cfg.Title)
	icp, mps, mpCode := blogFiling(cfg)

	// The top bar carries the same entries as every other page. A missing service means no
	// navigation, not a failed page.
	//
	// 顶栏携带与其它页面相同的入口。服务缺失只意味着没有导航，而不是页面失败。
	var pages []dto.BlogNavPageDTO
	var sections []*dto.BlogSectionDTO
	var nav []dto.BlogNavNode
	if appContainer.ShareService != nil {
		if n := cachedBlogNav(c.Request.Context(), appContainer, blogUID(cfg.UID)); n != nil {
			pages, sections, nav = n.Pages, n.Sections, n.Tree
		}
	}

	var buf bytes.Buffer
	if err := blogQuizV2PageTmpl.Execute(&buf, quizPageView{
		blogChrome: blogChrome{
			Title:    "刷题 · " + siteTitle,
			SiteName: siteTitle,
			ICP:      icp,
			MPS:      mps,
			MPSCode:  mpCode,
			// The workbench is per-reader state behind a passphrase; there is nothing for a
			// crawler to index and nothing for a search result to promise.
			//
			// 工作台是门禁之后的逐读者状态；没有东西给爬虫收录，也没有东西可以许诺给搜索结果。
			Indexable:   false,
			Description: "口腔医考刷题工作台：计划复习、章节刷题、模拟考场、专项搜题、错题本与收藏夹。",
			CSS:         template.CSS(blogCSSServed()),
			Pages:       pages,
			HasShelf:    shelfHasBooks(),
			Sections:    sections,
			Nav:         nav,
		},
		InitialTab:  initialTab,
		GateEnabled: gateEnabled,
		IsGuest:     isGuest,
	}); err != nil {
		blogFail(c, appContainer, err.Error())
		return
	}

	// Inject the external quiz stylesheet before </head> so it blocks first paint (zero FOUC)
	// without touching the shared bloghead partial.
	//
	// 把外链刷题样式插在 </head> 之前，首屏阻塞加载、零 FOUC，同时不改共用 bloghead 片段。
	htmlBytes := bytes.Replace(buf.Bytes(), []byte("</head>"),
		[]byte(`<link rel="stylesheet" href="/blog/quiz.css?v=`+quizCSSVer+`">`+"\n</head>"), 1)

	c.Header("Content-Type", "text/html; charset=utf-8")
	// Never public: the response is only reachable with a cookie, so a shared cache holding it
	// would hand one reader's unlocked page to the next visitor.
	//
	// 绝不 public：这份响应只可能带着 Cookie 到达，共享缓存一旦持有它，
	// 就会把某位读者已解锁的页面交给下一位访客。
	studyPrivateHeaders(c)
	c.Status(http.StatusOK)
	_, _ = c.Writer.Write(htmlBytes)
}

// blogQuizV2Page is the workbench shell.
//
// The mount point is exactly the one the script looks for: #fns-quiz-app with data-initial-tab
// and data-gate-enabled. Everything the reader sees is built inside it, so this template is the
// contract between the router and the frontend and must not grow a second source of truth.
//
// The script is deferred and versioned by quizAssetVer (blogQuizV2AssetVer): one constant to bump,
// and every cached copy of the old bytes stops being requested.
//
// blogQuizV2Page 是工作台外壳。
//
// 挂载点正是脚本寻找的那一个：#fns-quiz-app 带 data-initial-tab 与 data-gate-enabled。
// 读者看到的一切都在它内部构建，因此这份模板是路由与前端之间的契约，不得长出第二个真相源。
//
// 脚本以 defer 加载，并由 quizAssetVer（blogQuizV2AssetVer）打版本：递增一个常量，
// 所有缓存着旧字节的副本就不再被请求。
const blogQuizV2Page = `{{template "bloghead" .}}
<body class="is-quiz">
<div class="backdrop"></div>
<div class="shell">
{{template "blogtopbar" .}}

<main id="fns-quiz-app" class="fns-quiz quiz-app" data-initial-tab="{{.InitialTab}}" data-gate-enabled="{{if .GateEnabled}}1{{else}}0{{end}}"{{if .IsGuest}} data-mode="guest"{{end}}>
  <noscript>
    <div class="qz-card">
      <h1 class="qz-h">刷题工作台需要 JavaScript</h1>
      <p class="qz-sub">题库与作答都在浏览器里完成，请打开 JavaScript 后刷新本页。</p>
    </div>
  </noscript>
</main>

{{template "blogfooter" .}}
</div>
{{if .IsGuest}}<script defer src="/blog/quiz-guest.js?v={{quizGuestAssetVer}}"></script>
{{end}}<script defer src="/blog/quiz.js?v={{quizAssetVer}}"></script>
</body>
</html>`

// quizAssetFuncs adds the workbench's own token to the shared function map.
//
// It is a separate map rather than a key on blogAssetFuncs because the token belongs to another
// file's constant: keeping the dependency here means a build without the workbench fails in one
// place, and every other page keeps rendering.
//
// quizAssetFuncs 把工作台自己的令牌加进共用函数表。
//
// 它是独立的一张表而不是 blogAssetFuncs 上的一个键，因为那个令牌属于另一个文件的常量：
// 把依赖收在这里，意味着没有工作台的构建只在一个地方失败，而其它每个页面照常渲染。
var quizAssetFuncs = template.FuncMap{
	"quizAssetVer":      func() string { return blogQuizV2AssetVer },
	"quizGuestAssetVer": func() string { return quizGuestAssetVer },
	"quizCSSVer":        func() string { return quizCSSVer },
}

var blogQuizV2PageTmpl = template.Must(
	template.New("blog-quiz-v2").Funcs(blogAssetFuncs).Funcs(quizAssetFuncs).
		Parse(blogFooterLegal + blogChromePartials + blogQuizV2Page),
)

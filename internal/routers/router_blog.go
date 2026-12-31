package routers

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"math/big"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"

	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/middleware"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	"go.uber.org/zap"
)

// Built-in blog pages.
//
// They publish the very same shares that /share/<resID>/<token> exposes, but server-rendered:
// the layout mirrors the native share page's design language (warm-grey palette, translucent
// borders, 1.75 line-height, frosted sticky bar) while every page stays readable and indexable
// without JavaScript.
//
// 内置博客页面。
//
// 发布与 /share/<resID>/<token> 完全相同的分享内容，但改为服务端渲染：布局沿用原生分享页的
// 设计语言（暖灰配色、半透明边框、1.75 行高、粘性毛玻璃顶栏），同时每个页面在无 JavaScript
// 的环境下依然可读、可被搜索引擎收录。
//
// Routes:
//
//	GET /blog        home: dashboard stats, tag cloud, knowledge graph, note list
//	GET /blog/<slug> article: three-column reading view with an in-page outline
//
// 路由：
//
//	GET /blog        首页：仪表盘统计、标签云、知识图谱、笔记列表
//	GET /blog/<slug> 文章页：三栏阅读视图，带本页目录
//
// Enable with:
//
//	blog:
//	  enabled: true
//	  title: "我的笔记"

// sortedDepths returns the depths present in the data, ascending.
//
// The slider's range comes from this rather than from a constant, so a graph that does not reach
// depth 3 does not offer a control position that renders nothing.
//
// sortedDepths 返回数据中实际存在的深度，升序。
//
// 滑块的范围取自它而不是常量，因此一个到不了深度 3 的图，不会提供一个渲染出空白的位置。
func sortedDepths(m map[int]template.JS) []int {
	out := make([]int, 0, len(m))
	for d := range m {
		out = append(out, d)
	}
	sort.Ints(out)
	return out
}

// Local graph depth range. These mirror the limits the management API enforces on the same
// setting; they are repeated here because that package is not importable from this one.
//
// 局部图深度范围。它们与管理接口对同一设置所施加的限制一致；
// 这里重复一份是因为那个包无法从本包导入。
const (
	blogLocalDepthMin = 1
	blogLocalDepthMax = 3

	// blogPublicMaxBodyBytes caps unauthenticated JSON write bodies on /blog/visit and /blog/react.
	// Both endpoints accept only a tiny JSON object; anything larger is abusive.
	//
	// blogPublicMaxBodyBytes 限制 /blog/visit 与 /blog/react 匿名 JSON 写请求体大小。
	// 这两个接口只接受很小一段 JSON 对象，更大载荷属于滥用。
	blogPublicMaxBodyBytes = 16 << 10
)

// blogMaxBodyMiddleware wraps the request body with http.MaxBytesReader so oversized payloads fail
// with *http.MaxBytesError instead of being read unbounded into memory, and rejects known oversized
// Content-Length requests immediately with HTTP 413.
//
// blogMaxBodyMiddleware 用 http.MaxBytesReader 包装请求体，使超大载荷返回 *http.MaxBytesError
// 而不是被无界读入内存；已知 Content-Length 超限时直接返回 HTTP 413。
func blogMaxBodyMiddleware(limit int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request == nil || c.Request.Body == nil || limit <= 0 {
			c.Next()
			return
		}
		if c.Request.ContentLength > limit {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "request body too large"})
			c.Abort()
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Next()
	}
}

func registerBlogRoutes(r *gin.Engine, appContainer *app.App) {
	shareSvc := appContainer.ShareService
	if shareSvc == nil {
		return
	}

	// Same resolver the Q&A endpoints use, built from the same startup configuration.
	// 与问答端点同一套解析器，取自同一份启动期配置。
	ident := newClientIdentityResolver(appContainer.Config().Server.TrustedProxies)

	var log *zap.Logger
	if appContainer != nil {
		log = appContainer.Logger()
	}
	if log == nil {
		log = zap.NewNop()
	}

	// Sites values are re-read per request, so toggling blog.enabled from the plugin's
	// settings tab takes effect immediately without restarting the service.
	// 站点配置按请求读取，因此从插件设置页切换 blog.enabled 会立即生效，无需重启服务。

	// The public pages are registered on the engine, not on the API group, so the visit log needs
	// its own middleware here. Group with an empty prefix keeps every route path unchanged while
	// attaching the recorder only to the blog's own handlers.
	//
	// 公开页面注册在 engine 上而不是 API 组上，因此访问日志需要在这里有自己的中间件。
	// 空前缀的组保持所有路由路径不变，同时把记录器只挂到博客自身的处理器上。
	blog := r.Group("", middleware.RecoveryWithLogger(log), middleware.BlogVisitRecorder(func(method, path string, status int, ms int64, ip, client string) {
		shareSvc.RecordBlogAccess(method, path, status, ms, ip, client)
	}))

	// Page views are reported by the page itself, after it has painted, rather than counted
	// inside the render. A synchronous counter write was the one thing that made an article page
	// impossible to cache: every request mutated the file the page had just been rendered from.
	//
	// Registered on the engine rather than on the blog group: the group carries the access
	// recorder, and a beacon that appears in the visit log as its own page view would double
	// every reader in the log and pollute the "top paths" list with /blog/visit.
	//
	// 页面浏览由页面自己在绘制完成后上报，而不是在渲染过程中计数。同步的计数写入正是让文章页
	// 无法缓存的那一件事：每个请求都在改页面刚刚据以渲染的那个文件。
	//
	// 注册在 engine 而不是博客组上：那个组带着访问记录器，而一个以自身页面浏览身份出现在访问日志里的
	// 信标，会让日志里每个读者都变成两条，并把 /blog/visit 塞进「热门路径」列表。
	r.POST("/blog/visit", middleware.RecoveryWithLogger(log), blogMaxBodyMiddleware(blogPublicMaxBodyBytes), func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		if !blogGuardInstance.allowVisit(ident.identity(c)) {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "操作太频繁，请稍后再试"})
			return
		}
		slug := strings.TrimSpace(c.Query("slug"))
		if slug == "" {
			var in struct {
				Slug string `json:"slug"`
			}
			if err := c.ShouldBindJSON(&in); err == nil {
				slug = strings.TrimSpace(in.Slug)
			} else {
				var maxBytesErr *http.MaxBytesError
				if errors.As(err, &maxBytesErr) {
					c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "request body too large"})
					return
				}
			}
		}
		// A visit is a page view, not a note lookup: the slug is only used to keep the
		// per-page dedup key distinct, so an unknown slug is counted rather than rejected.
		//
		// 访问是页面浏览而不是笔记查找：slug 只用于区分逐页去重键，因此未知 slug 照常计数。
		c.JSON(http.StatusOK, gin.H{"ok": true, "visits": service.QueueBlogVisit(slug, ident.identity(c))})
	})

	// The exercise workbench's JSON API. Registered on the engine rather than on the blog group
	// for the same reason as the beacon above: a workbench sends one request per answered
	// question, and letting those into the visit log would bury the site's real page views and
	// push the actual popular paths out of the report.
	//
	// 刷题工作台的 JSON 接口。与上面的信标同理注册在 engine 而不是博客分组上：
	// 工作台每答一题就发一次请求，让它们进入访问日志会把站点真实的页面浏览埋掉，
	// 并把真正的热门路径挤出报告。
	registerBlogQuizV2APIRoutes(r, appContainer)

	// The default share card, generated once at startup. Registered before "/blog/:slug" so the
	// literal segment wins.
	//
	// 默认分享卡，启动时生成一次。注册在 "/blog/:slug" 之前，使字面段优先。
	registerBlogOGDefaultRoute(blog, appContainer)

	// Reactions. Public by design: a reader who can read the page is allowed to react to it, and
	// requiring a token would mean the button only works for the author's own devices.
	//
	// The endpoint returns the note's new tally so the button can show the authoritative number
	// rather than the client's guess — two tabs reacting at once then agree instead of drifting.
	//
	// 反应接口。刻意公开：能读到页面的读者就可以对它作出反应，而要求 token 意味着这个按钮
	// 只在作者自己的设备上有效。
	//
	// 接口返回该笔记的新计数，使按钮显示权威数字而不是客户端的猜测——两个标签页同时反应时会一致，
	// 而不是各自漂移。
	blog.POST("/blog/react", blogMaxBodyMiddleware(blogPublicMaxBodyBytes), func(c *gin.Context) {
		cfg, ok := blogEnabled(c, appContainer)
		if !ok {
			return
		}
		var in struct {
			Slug  string `json:"slug"`
			Kind  string `json:"kind"`
			Delta int64  `json:"delta"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "request body too large"})
				return
			}
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		_ = cfg

		// Rate limiting only, applied after the body is parsed because the vote key needs the
		// slug and kind. The limits themselves are generous enough that a reader who misclicks
		// and corrects themselves never notices them; they exist to stop a loop, not a person.
		//
		// 只做限流，放在解析请求体之后，因为去重键需要 slug 与 kind。
		// 限制本身足够宽松，点错又改回来的读者不会察觉；它们是为了挡住循环，不是挡人。
		switch blogGuardInstance.allowReact(ident.identity(c), in.Slug, in.Kind, in.Delta) {
		case reactTooFrequent:
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "操作太频繁，请稍后再试"})
			return
		case reactAlreadyVoted:
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "今天已经对这篇笔记表过态了"})
			return
		}

		tally, err := shareSvc.ReactBlogNote(in.Slug, in.Kind, in.Delta)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, tally)
	})

	// Friend applications: the one public write that reaches the database rather than a counter.
	// Registered before "/blog/:slug" like every other literal endpoint.
	//
	// 友链申请：唯一一个会写数据库而不是改计数器的公开写接口。
	// 与其它字面端点一样，注册在 "/blog/:slug" 之前。
	registerBlogFriendApplyRoutes(blog, appContainer, ident)

	// The friends page animation bundle and the avatar proxy behind its planet texture.
	// 友链页动画包，以及它星球贴图背后的头像代理。
	registerBlogFlightRoutes(blog, appContainer)

	// Lottie assets for the three-state theme button. Registered before "/blog/:slug" for the same
	// literal-segment reason as the feed: "lottie.js" is a file, not a note.
	//
	// 三态主题按钮的 Lottie 资源。和订阅源同理，注册在 "/blog/:slug" 之前：
	// lottie.js 是一个文件，不是一篇笔记。
	blog.GET("/blog/lottie.js", serveLottiePlayer)

	// The exercise workbench: /blog/quiz, /blog/quiz/wrong-book and /blog/quiz.js. All three are
	// literal segments, so they must be registered before "/blog/:slug" — otherwise "quiz" would
	// be read as a note whose slug happens to be "quiz".
	//
	// 刷题工作台：/blog/quiz、/blog/quiz/wrong-book 与 /blog/quiz.js。三者都是字面段，
	// 因此必须注册在 "/blog/:slug" 之前——否则 "quiz" 会被当成一篇 slug 恰好叫 quiz 的笔记。
	registerBlogQuizV2PageRoutes(blog, appContainer)

	// Site search (Worker 2A). Its page (/blog/search), its JSON endpoint and its script all live
	// under literal segments, so they must be registered before the "/blog/:slug" catch-all —
	// otherwise "search" would be read as a note whose slug happens to be "search".
	//
	// 站内搜索（Worker 2A）。它的页面（/blog/search）、JSON 端点与脚本全在字面段下，
	// 因此必须注册在 "/blog/:slug" 通配之前——否则 "search" 会被当成一篇 slug 恰好叫 search 的笔记。
	registerBlogSearchRoutes(blog, appContainer)
	registerBlogChangelogRoutes(blog, appContainer, shareSvc)
	registerBlogSnowRoutes(blog, appContainer)
	registerBlogFireworksRoutes(blog, appContainer)
	// Reading audio. Registered before "/blog/:slug" for the same literal-segment reason as
	// the feed: /blog/audio.js and /blog/audio/<file> are endpoints, not notes.
	//
	// 朗读音频。与订阅源同理注册在 "/blog/:slug" 之前：/blog/audio.js 与 /blog/audio/<file>
	// 是接口，不是笔记。
	registerBlogAudioRoutes(blog, appContainer, shareSvc)
	// 分享卡上的二维码。同样必须在 "/blog/:slug" 之前注册，否则会被当成一篇笔记的 slug。
	//
	// 分享卡的二维码。同理，先于 "/blog/:slug" 注册。
	registerBlogQRRoutes(blog)
	blog.GET("/blog/lottie/:name", serveLottieIcon)

	// RSS feed. Registered before any "/blog/:slug" style route so the literal path wins.
	// RSS 订阅源。在任何 "/blog/:slug" 形式的路由之前注册，确保字面路径优先。
	blog.GET("/blog/rss.xml", func(c *gin.Context) {
		serveBlogFeed(c, appContainer, "")
	})
	blog.HEAD("/blog/rss.xml", func(c *gin.Context) {
		serveBlogFeed(c, appContainer, "")
	})

	// Per-section feed. Every top-level section gets one automatically — the address is
	// derived from the same taxonomy as /blog/c/<section>, so a folder appearing in the vault
	// makes its feed exist with no configuration. The static "rss.xml" segment wins over the
	// ":seg" parameter that serves pages and page numbers at the same depth.
	//
	// 分栏目订阅源。每个顶层栏目自动拥有一份——地址与 /blog/c/<section> 同源同构，
	// 仓库里多出一个文件夹，它的源就自动存在，无需任何配置。静态段 "rss.xml" 与
	// 同深度的 ":seg" 参数（页面/页码）共存，静态段优先。
	blog.GET("/blog/c/:section/rss.xml", func(c *gin.Context) {
		serveBlogFeed(c, appContainer, c.Param("section"))
	})
	blog.HEAD("/blog/c/:section/rss.xml", func(c *gin.Context) {
		serveBlogFeed(c, appContainer, c.Param("section"))
	})

	// Graph fragment, loaded on demand by the article page's graph controls.
	// Registered before "/blog/:slug" for the same reason as the feed.
	// 图谱片段，由文章页的图谱控件按需加载。
	// 与订阅源同理，注册在 "/blog/:slug" 之前。
	blog.GET("/blog/graph", func(c *gin.Context) {
		serveGraphFragment(c, appContainer)
	})
	blog.HEAD("/blog/graph", func(c *gin.Context) {
		serveGraphFragment(c, appContainer)
	})

	// The materials shelf: a folder of PDFs, read one server-rendered page at a time.
	// Registered before "/blog/:slug" for the same reason as the feed — "shelf" is a literal
	// segment and must not be mistaken for a note slug.
	//
	// 资料书架：一叠 PDF，一次读一页服务端渲染的结果。
	// 与订阅源同理，注册在 "/blog/:slug" 之前——"shelf" 是一个字面段，
	// 不能被当成某篇笔记的 slug。
	registerBlogShelfRoutes(blog, appContainer)

	// Random walk: pick one published note and redirect straight to it.
	//
	// Why a server route instead of "go home, then let the home page pick": that was the old
	// behaviour (location.href = "/blog#walk"), and it cost two full navigations — one to render
	// the entire home page, another to leave it. On a slow phone the reader sees the home page
	// flash and concludes the button did nothing. A 302 is one visible navigation: the address
	// goes straight from the current article to the next one, and the warp transition still runs
	// because the click handler navigates here.
	//
	// Registered before "/blog/:slug" for the same literal-segment reason as the feed.
	//
	// 随机漫游：挑一篇已发布笔记直接 302 跳过去。
	//
	// 为什么是服务端路由，而不是「先回首页、再由首页挑一篇」：后者是旧做法
	// （location.href = "/blog#walk"），代价是两次完整导航——先渲染整个首页，再离开它。
	// 在慢一点的手机上，读者会看到首页闪一下，然后以为什么都没发生。
	// 302 只有一次可见导航：地址栏从当前文章直接到下一篇；穿越特效照常播放，
	// 因为点击处理器仍然会先播动画再导航到这里。
	//
	// 与订阅源同理，注册在 "/blog/:slug" 之前，避免 "walk" 被当作笔记 slug。
	blog.GET("/blog/walk", func(c *gin.Context) {
		serveBlogWalk(c, appContainer, shareSvc)
	})

	homeHandler := func(c *gin.Context) {
		cfg, ok := blogEnabled(c, appContainer)
		if !ok {
			return
		}
		siteTitle := blogSiteTitle(cfg.Title)
		icp, mps, mpCode := blogFiling(cfg)
		uid := blogUID(cfg.UID)
		base := blogBaseURL(c, appContainer)

		blogServeCached(c, uid, blogPageCacheKey("home", base, cfg), func() {

			publishedOnly := !strings.EqualFold(strings.TrimSpace(cfg.GraphScope), "all")
			maxNodes := cfg.MaxGraphNodes
			if maxNodes <= 0 {
				maxNodes = 120
			}

			home, err := shareSvc.GetBlogHome(c.Request.Context(), uid, base, publishedOnly, maxNodes)
			if err != nil {
				blogFail(c, appContainer, err.Error())
				return
			}

			// The portrait chain has three levels: the résumé note's own avatar, then the friends
			// page's site.avatar, then the embedded asset. The middle level is only consulted when the
			// note declares nothing, so a page with its own portrait never pays for the extra lookup.
			// The last level lives here rather than in the parser because the parser only knows the
			// note, while the embedded URL is a router-owned asset.
			//
			// 头像链条有三档：简历笔记自己的 avatar → 友链页的 site.avatar → 内嵌图片。
			// 只有笔记什么都没声明时才查中间一档，因此自带头像的页面不必付这次额外查找的代价。
			// 最后一档放在这里而不是解析器里，因为解析器只认识笔记，而内嵌 URL 是路由层自己的资源。
			if home.Profile != nil && home.Profile.Avatar == "" {
				siteAvatar := ""
				if site, err := shareSvc.GetBlogSiteInfo(c.Request.Context(), uid); err == nil && site != nil {
					siteAvatar = site.Avatar
				}
				home.Profile.Avatar = blogProfileAvatar(home.Profile.Avatar, siteAvatar)
			}

			// Reaction tallies are no longer read here: the card page shows no like count and its
			// recommendation sheet shows folders, not articles.
			//
			// 这里不再读取反应计数：名片页不显示赞数，它的推荐面板展示的是文件夹而不是文章。

			// Page entry points come from the home assembly itself. They used to be re-fetched from
			// GetBlogNav because Nav.Pages arrived empty — the cause was GetBlogHome replacing the
			// whole Nav struct after filling Pages, and that is now fixed at the source.
			//
			// 页面入口直接取首页自己的组装结果。它此前要从 GetBlogNav 重新取一次，因为 Nav.Pages
			// 到手时是空的——原因是 GetBlogHome 在填好 Pages 之后又把整个 Nav 结构体替换掉了，
			// 现在已在源头修好。

			// The card page carries no graph, no particle field and no article list, so the graph SVG,
			// the particle configuration and the entries JSON are no longer assembled here. What is
			// left is identity, statistics, heat and the capsule.
			//
			// 名片页没有图谱、没有粒子场、没有文章列表，因此图谱 SVG、粒子配置与条目 JSON 都不再在这里组装。
			// 剩下的是身份、统计、热力图与胶囊。
			homeURL := strings.TrimRight(base, "/") + "/blog"
			homeDesc := fmt.Sprintf("%s — 共 %d 篇公开笔记。", siteTitle, len(home.Entries))
			feedURL := homeURL + "/rss.xml"

			card := blogCardView{
				blogChrome: blogChrome{
					Title:       siteTitle,
					SiteName:    siteTitle,
					ICP:         icp,
					MPS:         mps,
					MPSCode:     mpCode,
					Indexable:   blogIndexable(cfg.Indexable),
					Canonical:   homeURL,
					Description: homeDesc,
					FeedURL:     feedURL,
					OGImage:     blogDefaultOGImage(base),
					JSONLD:      blogHomeJSONLD(siteTitle, homeURL, homeDesc, len(home.Entries)),
					CSS:         template.CSS(blogCSSServed()),
					Pages:       home.Nav.Pages,
					HasShelf:    shelfHasBooks(),
					Sections:    home.Sections,
					Nav:         home.Nav.Tree,
					TintJS:      template.JS(blogTintJS()),
					WarpJS:      "", // 已改由 head 的 inkjs 注入；字段留下只为不惊动五个 view 结构体。
					WaveJS:      template.JS(blogWaveJS),
				},
				Stats:      home.Stats,
				Profile:    home.Profile,
				Pills:      home.Pills,
				Latest:     blogLatestEntries(home.Entries, 3),
				Activity:   home.Activity,
				DockJS:     template.JS(blogDockJS()),
				AskEnabled: blogAskEnabled(appContainer),
			}

			// Render into memory first: a mid-template error would otherwise leave a half-written page
			// and the error invisible.
			// 先渲染到内存：模板中途出错会留下半截页面，而且错误看不到。
			var buf bytes.Buffer
			if err := blogCardTmpl.Execute(&buf, card); err != nil {
				blogFail(c, appContainer, err.Error())
				return
			}

			c.Header("Content-Type", "text/html; charset=utf-8")
			c.Header("Cache-Control", "public, max-age=60, s-maxage=120")
			c.Status(http.StatusOK)
			_, _ = c.Writer.Write(buf.Bytes())
		})
	}
	blog.GET("/blog", homeHandler)
	// HEAD is registered explicitly: gin does not answer a HEAD request from a GET route, so
	// without this a head request to the origin port fell through to the API group's JSON 404.
	//
	// HEAD 显式注册：gin 不会用 GET 路由回答 HEAD 请求，因此缺了它，直接访问源站端口的
	// HEAD 请求会掉进 API 组的 JSON 404。
	blog.HEAD("/blog", homeHandler)

	// ── List, section and archive pages ──
	// ── 列表、版块与归档页 ──
	//
	// Registered before "/blog/:slug" so the static segments are unmistakably intended: gin prefers
	// a static child over a parameter either way, but the order documents that /blog/all is a page
	// and not a note whose slug happens to be "all".
	//
	// 注册在 "/blog/:slug" 之前，使这些静态段的意图不会含糊：gin 无论如何都优先静态子节点，
	// 但顺序说明了 /blog/all 是一个页面，而不是一篇 slug 恰好叫 all 的笔记。
	blog.GET("/blog/all", func(c *gin.Context) {
		serveBlogListCached(c, appContainer, shareSvc, "", "", 1)
	})
	blog.HEAD("/blog/all", func(c *gin.Context) {
		serveBlogListCached(c, appContainer, shareSvc, "", "", 1)
	})
	blog.GET("/blog/all/:page", func(c *gin.Context) {
		if n, ok := blogPageParam(c, appContainer, "全部笔记"); ok {
			serveBlogListCached(c, appContainer, shareSvc, "", "", n)
		}
	})
	blog.HEAD("/blog/all/:page", func(c *gin.Context) {
		if n, ok := blogPageParam(c, appContainer, "全部笔记"); ok {
			serveBlogListCached(c, appContainer, shareSvc, "", "", n)
		}
	})
	blog.GET("/blog/c/:section", func(c *gin.Context) {
		serveBlogListCached(c, appContainer, shareSvc, c.Param("section"), "", 1)
	})
	blog.HEAD("/blog/c/:section", func(c *gin.Context) {
		serveBlogListCached(c, appContainer, shareSvc, c.Param("section"), "", 1)
	})
	// The second segment after /blog/c/<section> is either a page number or a sub-section name.
	//
	// Both live at the same depth, so one pattern has to serve them and the handler decides. The
	// alternative — /blog/s/<section>/<sub> for sub-sections — buys an unambiguous route tree at
	// the cost of a second prefix for the same taxonomy, and a reader who has learned
	// /blog/c/口腔笔记 would then have to learn a second address for its children.
	//
	// /blog/c/<版块> 之后的第二段，要么是页码，要么是二级栏目名。
	//
	// 两者处在同一深度，因此必须由同一个模式服务、由处理函数来分辨。另一种做法是为二级栏目
	// 另开 /blog/s/<版块>/<二级>：换来一棵不会有歧义的路由树，代价是同一套分类多一个前缀，
	// 而一个已经记住 /blog/c/口腔笔记 的读者，还得再记住它的子目录的第二个地址。
	blog.GET("/blog/c/:section/:seg", func(c *gin.Context) {
		section, seg := c.Param("section"), c.Param("seg")
		if n, err := strconv.Atoi(seg); err == nil {
			if n < 1 {
				blogPageParam(c, appContainer, "版块")
				return
			}
			serveBlogListCached(c, appContainer, shareSvc, section, "", n)
			return
		}
		serveBlogListCached(c, appContainer, shareSvc, section, seg, 1)
	})
	blog.HEAD("/blog/c/:section/:seg", func(c *gin.Context) {
		section, seg := c.Param("section"), c.Param("seg")
		if n, err := strconv.Atoi(seg); err == nil {
			if n < 1 {
				blogPageParam(c, appContainer, "版块")
				return
			}
			serveBlogListCached(c, appContainer, shareSvc, section, "", n)
			return
		}
		serveBlogListCached(c, appContainer, shareSvc, section, seg, 1)
	})
	blog.GET("/blog/c/:section/:seg/:page", func(c *gin.Context) {
		if n, ok := blogPageParam(c, appContainer, c.Param("seg")); ok {
			serveBlogListCached(c, appContainer, shareSvc, c.Param("section"), c.Param("seg"), n)
		}
	})
	blog.HEAD("/blog/c/:section/:seg/:page", func(c *gin.Context) {
		if n, ok := blogPageParam(c, appContainer, c.Param("seg")); ok {
			serveBlogListCached(c, appContainer, shareSvc, c.Param("section"), c.Param("seg"), n)
		}
	})
	blog.GET("/blog/archives", func(c *gin.Context) {
		serveBlogArchivesCached(c, appContainer, shareSvc)
	})
	blog.HEAD("/blog/archives", func(c *gin.Context) {
		serveBlogArchivesCached(c, appContainer, shareSvc)
	})

	// Page aliases. Registered before the :slug catch-all for readability; gin's tree prefers a
	// static segment over a parameter either way, so /blog/about can never be mistaken for a note
	// whose slug happens to be "about".
	//
	// 页面别名。注册在 :slug 通配之前是为了可读性；gin 的路由树无论如何都优先匹配静态段，
	// 因此 /blog/about 绝不会被误认成一篇 slug 恰好叫 about 的笔记。
	for _, alias := range blogPageRouteAliases() {
		alias := alias
		blog.GET("/blog/"+alias, func(c *gin.Context) {
			serveBlogPageCached(c, appContainer, shareSvc, alias)
		})
		blog.HEAD("/blog/"+alias, func(c *gin.Context) {
			serveBlogPageCached(c, appContainer, shareSvc, alias)
		})
	}

	postHandler := func(c *gin.Context) {
		cfg, ok := blogEnabled(c, appContainer)
		if !ok {
			return
		}
		siteTitle := blogSiteTitle(cfg.Title)
		icp, mps, mpCode := blogFiling(cfg)
		uid := blogUID(cfg.UID)
		// baseURL is needed again, but for a different reason than before: canonical / og:url /
		// JSON-LD / the feed link must all be absolute. The article page still does not assemble
		// any home-page datasets.
		// 再次需要 baseURL，但理由与从前不同：canonical / og:url / JSON-LD / 订阅源链接都必须
		// 是绝对地址。文章页依然不组装任何首页数据集。
		base := blogBaseURL(c, appContainer)
		slug := c.Param("slug")

		blogServeCached(c, uid, blogPageCacheKey("post", slug, base, cfg), func() {

			post, err := shareSvc.RenderBlogBySlug(c.Request.Context(), slug)
			if err != nil {
				// The service distinguishes "never existed / not a note" (code.ErrorShareNotFound)
				// from "revoked or expired" (domain.ErrShareCancelled). That distinction is useful in
				// the server log and must not reach the visitor: telling a stranger whether a note
				// exists-but-is-unpublished or never existed turns the blog into an enumeration
				// oracle for the vault's note names.
				//
				// 服务端区分「从未存在 / 不是笔记」（code.ErrorShareNotFound）与「已撤销或已过期」
				// （domain.ErrShareCancelled）。这个区分对服务端日志有用，但绝不能传给访客：
				// 告诉陌生人某篇笔记是「存在但未公开」还是「从未存在」，
				// 会把博客变成探测仓库笔记名的枚举器。
				blogErrorPage(c, appContainer, http.StatusNotFound, "无法访问",
					"这个链接不可用",
					"这篇笔记不存在、已被取消分享，或链接已失效。",
					[]string{"确认地址完整：短链形如 /s/1.12-682acdc4e9，文章页形如 /blog/1.12-682acdc4e9。"},
				)
				return
			}

			// The visit is no longer counted here. It used to be a synchronous file write on the
			// render path, which made the page uncacheable; the page now reports its own view with a
			// beacon after it paints (see the article template), and /blog/visit batches the write.
			//
			// 访问不再在这里计数。它过去是渲染路径上的一次同步文件写入，使页面无法缓存；
			// 现在由页面在绘制完成后用信标自行上报（见文章模板），由 /blog/visit 批量落盘。

			// Reactions for the interaction bar. Read once per render: the article view needs this
			// note's tally, and reading the whole file is the only shape the store offers.
			//
			// 互动条所需的反应计数。每次渲染读一次：文章页需要这一篇的计数，
			// 而整份读取是这个存储唯一提供的形状。
			reactions := shareSvc.GetBlogReactions()
			tally := reactions.Notes[slug]
			if tally == nil {
				tally = &dto.BlogReactionTallyDTO{}
			}

			// Serialised with encoding/json rather than concatenated in the template, because the
			// slug is a string that arrived in the URL: a stray quote in one would otherwise break
			// the script that reads this island.
			//
			// 用 encoding/json 序列化，而不是在模板里拼装，因为 slug 是一个从 URL 到达的字符串：
			// 其中一个游离的引号就会破坏读取这块 JSON 的脚本。
			reactionCfg, _ := json.Marshal(map[string]any{
				"slug":         slug,
				"count":        blogParticleCount(appContainer),
				"dislikeBurst": blogDislikeBurst(appContainer),
			})

			// 站外链接新标签打开；服务端无法提供的本地图片降级为提示；本页目录由标题提取而来。
			body := sanitizeImages(externalizeLinks(post.HTML))
			// The outline and the headings come out of one pass, so the anchor a link names and the
			// anchor a heading carries cannot disagree. See blog_outline.go for what that fixed.
			//
			// 大纲与标题由同一遍产出，因此链接所指的锚点与标题所带的锚点不可能不一致。
			// 这一改动修好了什么，见 blog_outline.go。
			toc, body := extractTOC(body)

			// The article view reuses the same navigation tree as the home page, but asks for the
			// tree only. It used to call GetBlogHome(…, publishedOnly=false, maxNodes=0) and read
			// Nav.Tree out of the result, which meant every article view re-ran the whole home
			// assembly — two N+1 passes, the force-directed layout, the heat map and the tag cloud —
			// and minted anonymous nodes for unpublished notes on a page that renders no graph.
			//
			// 文章页复用与首页相同的导航树，但只索取这棵树。此前它调用
			// GetBlogHome(…, publishedOnly=false, maxNodes=0) 再从结果里读出 Nav.Tree，
			// 于是每次打开文章都会重跑整套首页组装——两轮 N+1、力导向布局、热力图与标签云——
			// 并且在一个不渲染图谱的页面上为未发布笔记铸造匿名节点。
			nav := []dto.BlogNavNode{}
			pages := []dto.BlogNavPageDTO{}
			if navDTO, err := shareSvc.GetBlogNav(c.Request.Context(), uid); err == nil && navDTO != nil {
				nav = navDTO.Tree
				pages = navDTO.Pages
				// Flag the current page on the node itself. Recursive {{template}} calls reset $ to
				// the node being rendered, so the template cannot reach a root-level ActiveSlug —
				// carrying the flag in the data keeps the template trivial.
				// 在节点自身标记当前页。递归 {{template}} 调用会把 $ 重置为当前渲染的节点，
				// 模板无法再访问根级的 ActiveSlug；把标记放进数据里可以让模板保持极简。
				markActiveNav(nav, slug)
			}

			// Previous / next in the sidebar's own order. GetBlogNav has just been called for the tree,
			// so the data is already in hand; this only flattens it and looks at the neighbours.
			// 侧栏顺序里的上一篇 / 下一篇。目录树刚由 GetBlogNav 取到，数据已在手上，
			// 这里只把它摊平并取邻居。
			prevPost, nextPost := blogNavSiblings(nav, slug)

			// The meta line under the title: published, and — when the text really changed on another
			// day — modified.
			//
			// Two sources, and each says exactly one thing:
			//   post.CreatedAt  the share record's date, which is what "published" has always meant here;
			//   post.ChangedAt  Note.ContentChangedAt, advanced only on a content-hash change, and empty
			//                   when it falls on the same day as CreatedAt.
			//
			// 标题下的那一行：发布于，以及正文确实在另一天变过时的「修改于」。
			//
			// 两个来源各说一件事：
			//   post.CreatedAt  分享记录的日期，也是这里「发布于」一贯的含义；
			//   post.ChangedAt  Note.ContentChangedAt，只在内容哈希变化时推进，与发布日期同一天时为空。
			//
			// The vault path used to be the third item. It moved out: a raw filesystem path in the meta
			// line told the reader a fact about the disk and gave them nothing to click, while the same
			// information as a breadcrumb is both readable and navigable. See blogPostView.Breadcrumbs.
			//
			// 仓库路径原本是第三项。它被移出去了：meta 行里的一段原始文件路径告诉读者一个磁盘事实，
			// 却没给任何可点的东西；同样的信息做成面包屑之后既可读也可导航。见 blogPostView.Breadcrumbs。
			meta := []string{}
			if post.CreatedAt != "" {
				meta = append(meta, "发布于 "+post.CreatedAt)
			}
			if post.ChangedAt != "" {
				meta = append(meta, "修改于 "+post.ChangedAt)
			}

			// Breadcrumbs from the note's folder. The last crumb is the article itself, appended here
			// with no URL: the template renders a crumb without a URL as plain text, so the reader is
			// never offered a link to the page they are already on.
			//
			// A note at the vault root has no folder, so the trail would be the title alone — which the
			// <h1> already says one line below. It gets no trail at all rather than a duplicate.
			//
			// 目录生成的面包屑。最后一级是本文本身，在这里追加且不带 URL：模板把没有 URL 的一级渲染成纯文本，
			// 读者因此永远不会看到一个「通往脚下这一页」的链接。
			//
			// 位于仓库根目录的笔记没有目录，面包屑就只剩标题——而标题就在下面一行的 <h1> 里。
			// 它干脆不渲染面包屑，而不是重复一遍。
			crumbs := service.BuildBlogBreadcrumbs(blogFolderOf(post.Path))
			if len(crumbs) > 0 && post.Title != "" {
				crumbs = append(crumbs, service.BlogBreadcrumb{Name: post.Title})
			}

			// Same in-memory rendering as the home page, so a template error surfaces instead of
			// producing a silently truncated article.
			// 与首页相同的内存渲染：模板出错会显式暴露，而不是产出一篇被静默截断的文章。
			// Local graph. Gated by the same switch as the home graph, and it never fails the page:
			// if the sub-graph cannot be built, the card is simply omitted.
			//
			// 局部图。与首页图谱受同一开关控制；它绝不会让页面失败：
			// 若子图无法构建，则直接省略该卡片。
			var localSVG template.HTML
			var localNote string
			// One data island per depth, so the slider swaps between them without a request.
			//
			// The alternative was an endpoint the client calls on every slider move. Three islands
			// cost about 10 KB of markup on an article that already renders at ~120 KB, and they buy
			// three things a round-trip cannot: the interaction is instant, it works with the page
			// cached, and depth 2 and 3 are already present when the reader first drags the control.
			//
			// 每个深度一份数据岛，使滑块在它们之间切换而无需请求。
			//
			// 另一种做法是让客户端在每次拖动滑块时请求一个端点。三份数据岛在一篇本就约 120 KB 的
			// 文章上多出约 10 KB 标记，却换来往返做不到的三件事：交互是即时的、页面被缓存时依然可用、
			// 并且读者第一次拖动滑块时深度 2 与 3 的数据已经就位。
			localGraphData := map[int]template.JS{}
			localDepth := blogLocalGraphDepth(cfg)
			showLocal := cfg.ShowGraph
			// One index load for the whole article page. The three graph depths and the hover-card
			// previews used to load the published-note index four times; the bundle loads it once
			// and derives all four results from it.
			//
			// 整个文章页只加载一次索引。三个图深度与悬停卡片预览过去会加载四次已发布笔记索引；
			// 这个 bundle 只加载一次，并从它派生出全部四个结果。
			depths := []int{}
			if showLocal {
				depths = []int{blogLocalDepthMin, 2, blogLocalDepthMax}
			}
			previewSlugs := blogLinkSlugs(body)
			var graphBundle *service.BlogArticleGraphBundle
			if len(depths) > 0 || len(previewSlugs) > 0 {
				graphBundle, _ = service.LoadBlogArticleGraphs(shareSvc, c.Request.Context(), uid, slug, depths, cfg.MaxGraphNodes, previewSlugs)
			}
			if graphBundle != nil && showLocal {
				for _, d := range depths {
					graph := graphBundle.Graphs[d]
					if graph == nil || len(graph.Nodes) <= 1 {
						// A graph of one node is the article itself — nothing to show.
						// 只有一个节点的图就是文章本身——没有可展示的内容。
						if d == localDepth {
							showLocal = false
						}
						continue
					}
					// The static SVG and the interactive canvas are two renderings of one value, so
					// they can never disagree about the graph.
					// 静态 SVG 与交互画布是同一个值的两种渲染，因此它们永远不会对这张图给出不同说法。
					if d == localDepth {
						localSVG, localNote = renderGraphSVG(graph)
					}
					localGraphData[d] = graphDataJSON(graph)
				}
				if len(localGraphData) == 0 {
					showLocal = false
				}
			}
			previewJSON := template.JS("")
			if graphBundle != nil {
				previewJSON = linkPreviewJSONFrom(graphBundle.Previews)
			}

			postURL := strings.TrimRight(base, "/") + "/blog/" + slug
			// The article description falls back to the title when the note has no summary text,
			// so the meta tag is never an empty string (some crawlers treat that as a missing tag).
			// 文章摘要为空时回退为标题，使 meta 标签永远不是空串
			// （部分爬虫会把空串当作标签缺失处理）。
			postDesc := post.Title
			if s := blogPlainTextFromHTML(body); s != "" {
				postDesc = s
			}

			// The share card portrait follows the site identity: site.avatar declared on the friends
			// page wins over the embedded asset, so the image the owner edits in Obsidian is the one a
			// shared article previews. A missing friends page or an invalid avatar falls through to the
			// embedded portrait inside blogShareData.
			//
			// 分享卡头像跟随站点身份：友链页声明的 site.avatar 优先于内嵌图，站主在 Obsidian 里改的
			// 那张就是文章被分享时预览到的那张。友链页缺失或头像非法时，回退发生在 blogShareData 内部。
			siteAvatar := ""
			if site, serr := shareSvc.GetBlogSiteInfo(c.Request.Context(), uid); serr == nil && site != nil {
				siteAvatar = site.Avatar
			}

			// Every article gets the entry; if no audio exists yet, the player asks for one on the
			// first click and the server generates it then.
			//
			// 每篇文章都有入口；还没有音频时，播放器在首次点击后请求服务端生成。
			audioView := blogAudioViewForArticle(appContainer, slug)
			postCSS := blogCSSServed() + blogAudioCSS

			var pbuf bytes.Buffer
			if perr := blogPostTmpl.Execute(&pbuf, blogPostView{
				Title:       post.Title + " · " + siteTitle,
				SiteName:    siteTitle,
				ICP:         icp,
				MPS:         mps,
				MPSCode:     mpCode,
				Indexable:   blogIndexable(cfg.Indexable),
				Canonical:   postURL,
				Description: postDesc,
				FeedURL:     strings.TrimRight(base, "/") + "/blog/rss.xml",
				JSONLD:      blogPostJSONLD(siteTitle, post.Title, postURL, postDesc, post.CreatedAt),
				OGImage:     blogOGImageOr(base, post.Cover),
				CSS:         template.CSS(postCSS),
				Nav:         nav,
				Pages:       pages,
				HasShelf:    shelfHasBooks(),
				Like:        tally.Like,
				Dislike:     tally.Dislike,
				Visits:      reactions.Visits,
				ReactionJS:  template.JS(blogReactionJS()),
				ReactionCfg: template.JS(reactionCfg),
				WarpJS:      "", // 已改由 head 的 inkjs 注入；字段留下只为不惊动五个 view 结构体。
				ActiveSlug:  slug,
				PostTitle:   post.Title,
				PostPath:    post.Path,
				Audio:       audioView,
				PostCover:   post.Cover,
				PostMeta:    meta,
				Body:        template.HTML(body), //nolint:gosec // rendered by goldmark from the user's own notes
				TOC:         toc,
				TOCGroups:   blogTOCGroups(toc),
				TOCFold:     blogTOCShouldFold(toc),
				Breadcrumbs: crumbs,
				AskEnabled:  blogAskEnabled(appContainer),
				Prev:        prevPost,
				Next:        nextPost,
				ShareData:   template.JS(blogShareData(post, postDesc, siteTitle, siteAvatar)),
				ShareJS:     template.JS(blogShareJS()),

				HasMath:          service.HasMathMarkup(body),
				ShowLocalGraph:   showLocal,
				LocalGraphSVG:    localSVG,
				LocalGraphNote:   localNote,
				LocalGraphDepth:  localDepth,
				GraphEngineJS:    graphEngineJS(), //nolint:gosec // static constant with an asset fingerprint
				GraphDataByDepth: localGraphData,
				GraphDepths:      sortedDepths(localGraphData),
				PreviewJSON:      previewJSON,
				PreviewJS:        template.JS(blogLinkPreviewJS),
			}); perr != nil {
				blogFail(c, appContainer, perr.Error())
				return
			}

			c.Header("Content-Type", "text/html; charset=utf-8")
			c.Header("Cache-Control", "public, max-age=60, s-maxage=120")
			c.Status(http.StatusOK)
			_, _ = c.Writer.Write(pbuf.Bytes())
		})
	}
	blog.GET("/blog/:slug", postHandler)
	blog.HEAD("/blog/:slug", postHandler)
}

// serveBlogListCached runs the list page behind the render cache.
//
// The wrapper exists so the page handler keeps its shape: it still calls blogEnabled and writes
// its own errors, and the cache only decides whether that work runs at all.
//
// serveBlogListCached 在渲染缓存之后运行列表页。
//
// 这层包装让页面处理函数保持原形：它照旧调用 blogEnabled 并写出自己的错误，缓存只决定这些工作
// 是否真的执行。
func serveBlogListCached(c *gin.Context, appContainer *app.App, shareSvc service.ShareService, section, sub string, page int) {
	cfg, ok := blogEnabled(c, appContainer)
	if !ok {
		return
	}
	blogServeCached(c, blogUID(cfg.UID), blogPageCacheKey("list", section, sub, page, blogBaseURL(c, appContainer), cfg), func() {
		serveBlogList(c, appContainer, shareSvc, section, sub, page)
	})
}

// serveBlogArchivesCached runs the archive page behind the render cache.
// serveBlogArchivesCached 在渲染缓存之后运行归档页。
func serveBlogArchivesCached(c *gin.Context, appContainer *app.App, shareSvc service.ShareService) {
	cfg, ok := blogEnabled(c, appContainer)
	if !ok {
		return
	}
	blogServeCached(c, blogUID(cfg.UID), blogPageCacheKey("archives", blogBaseURL(c, appContainer), cfg), func() {
		serveBlogArchives(c, appContainer, shareSvc)
	})
}

// serveBlogPageCached runs a page-note alias behind the render cache.
// serveBlogPageCached 在渲染缓存之后运行页面笔记别名。
func serveBlogPageCached(c *gin.Context, appContainer *app.App, shareSvc service.ShareService, alias string) {
	cfg, ok := blogEnabled(c, appContainer)
	if !ok {
		return
	}
	blogServeCached(c, blogUID(cfg.UID), blogPageCacheKey("page", alias, blogBaseURL(c, appContainer), cfg), func() {
		serveBlogPage(c, appContainer, shareSvc, alias)
	})
}

// blogLatestEntries returns up to limit of the newest published entries, or nil when every date
// is missing or limit is not positive.
//
// Comparing the rendered date strings rather than parsing them is deliberate: they are
// already "2006-01-02", which sorts lexicographically the same way it sorts chronologically,
// and a parse would have to invent a policy for the empty case anyway. The sort is stable, so
// entries sharing a date keep the caller's order — which is the order the home page already
// presents them in.
//
// blogLatestEntries 返回最多 limit 篇最近创建的已发布条目；所有日期都缺失或 limit 不为正时返回 nil。
//
// 这里直接比较渲染好的日期字符串而不是解析它们：格式已经是 2006-01-02，字典序与时间序一致，
// 而解析反而要为"空日期"另立一条规则。排序是稳定的，相同日期的条目保持调用方顺序，
// 也就是首页原本呈现它们的顺序。
func blogLatestEntries(entries []*dto.BlogEntryDTO, limit int) []*dto.BlogEntryDTO {
	if limit <= 0 {
		return nil
	}
	valid := make([]*dto.BlogEntryDTO, 0, len(entries))
	for _, e := range entries {
		if e == nil || e.CreatedAt == "" {
			continue
		}
		valid = append(valid, e)
	}
	if len(valid) == 0 {
		return nil
	}
	sort.SliceStable(valid, func(i, j int) bool {
		return valid[i].CreatedAt > valid[j].CreatedAt
	})
	if len(valid) > limit {
		valid = valid[:limit]
	}
	return valid
}

// blogShareData 组装分享卡需要的字段，序列化后塞进页面。
//
// 放在服务端组装而不是让前端从 DOM 里抓，是因为 DOM 里的东西是给读者看的——标题带
// 站点后缀、日期带装饰、摘要可能被折叠。卡片要的是干净的原值，从渲染结果反推会一路
// 踩到这些装饰上。
//
// blogShareData assembles what the share cards need. Building it here rather than scraping
// the DOM matters because the DOM holds presentation: the title carries a site suffix, the
// date carries decoration, and the summary may be clamped.
//
// avatar is the site.avatar resolved by the caller; an empty value means "no site identity
// declared" and falls back to the embedded portrait. The fallback lives here so every caller gets
// the same guarantee without repeating it.
//
// blogShareData 组装分享卡需要的字段。放在服务端组装而不是让前端从 DOM 里抓，是因为 DOM 里的
// 东西是给读者看的——标题带站点后缀、日期带装饰、摘要可能被折叠。卡片要的是干净的原值，
// 从渲染结果反推会一路踩到这些装饰上。
//
// avatar 是调用方解析出的 site.avatar；空值表示「没有声明站点身份」，回退到内嵌头像。
// 兜底放在这里，使每个调用方都得到同样的保证而不必各写一遍。
func blogShareData(post *dto.BlogPostDTO, desc, author, avatar string) string {
	if post == nil {
		return ""
	}
	cover := ""
	if post.Cover != nil {
		cover = post.Cover.URL
	}
	if avatar == "" {
		avatar = blogAvatarURL
	}
	payload := map[string]string{
		"title":   post.Title,
		"date":    post.CreatedAt,
		"summary": desc,
		"words":   shareWordCount(post.HTML),
		"section": shareSection(post.Path),
		"cover":   cover,
		"avatar":  avatar,
		"author":  author,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	return string(raw)
}

// shareWordCount 数正文的字数，显示成「1871 字」。
func shareWordCount(html string) string {
	// 不能复用 blogPlainTextFromHTML：它给摘要用，会截到 140 字并加省略号，
	// 拿它数字数会得到「141 字」这种对所有文章都一样的结果。
	plain := blogStripTagsForCount(html)
	n := len([]rune(strings.TrimSpace(plain)))
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n) + " 字"
}

// blogFolderOf returns the folder part of a vault path, in the form the breadcrumb builder wants.
//
// The note's own filename is dropped, and separators are normalised to `/`. A note at the vault
// root has no folder, which BuildBlogBreadcrumbs turns into an empty trail — the article then shows
// its title alone rather than a crumb pointing at a section that does not exist.
//
// blogFolderOf 取仓库路径中的目录部分，形式正是面包屑构建器要的那种。
//
// 笔记自己的文件名被去掉，分隔符统一成 `/`。位于仓库根目录的笔记没有目录，
// BuildBlogBreadcrumbs 会把它变成一条空面包屑——文章于是只显示标题，
// 而不是一个指向不存在版块的面包屑。
func blogFolderOf(path string) string {
	p := strings.ReplaceAll(path, "\\", "/")
	p = strings.Trim(p, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[:i]
	}
	return ""
}

// shareSection 从笔记路径取顶层目录名，去掉「（5）」这类排序前缀。
func shareSection(path string) string {
	if path == "" {
		return ""
	}
	seg := strings.SplitN(strings.ReplaceAll(path, "\\", "/"), "/", 2)[0]
	seg = strings.TrimSpace(seg)
	if i := strings.Index(seg, "）"); i == 0 {
		seg = ""
	} else if i > 0 && strings.HasPrefix(seg, "（") {
		seg = strings.TrimSpace(seg[i+len("）"):])
	}
	return seg
}

// blogStripTagsForCount 去标签但**不截断**，专供字数统计。
//
// 摘要用的 blogPlainTextFromHTML 会在 140 字处截断并补省略号，那对摘要是对的，
// 对字数是错的——每篇文章都会数出同一个数字。
func blogStripTagsForCount(html string) string {
	var b strings.Builder
	depth := 0
	for _, r := range html {
		switch r {
		case '<':
			depth++
		case '>':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// markActiveNav sets Active on the node whose slug matches the page being rendered.
// markActiveNav 把与当前页面 slug 匹配的节点标记为 Active。
func markActiveNav(nodes []dto.BlogNavNode, slug string) {
	for i := range nodes {
		n := &nodes[i]
		if n.Slug != "" && n.Slug == slug {
			n.Active = true
		}
		if len(n.Children) > 0 {
			markActiveNav(n.Children, slug)
		}
	}
}

// blogEnabled resolves the request-scoped blog configuration, writing the 404 itself when the
// blog is switched off.
// blogEnabled 读取本次请求的博客配置；当博客已关闭时直接写出 404。
// blogPageRouteAliases lists the page aliases this router registers a route for.
//
// It reads from the service package's whitelist rather than repeating the names, so a route can
// never exist for an alias the filter does not recognise — that combination is the one that would
// take a note out of the article list and give the reader nowhere to land.
//
// blogPageRouteAliases 列出本路由为其注册路由的页面别名。
//
// 它读取服务端包里的白名单，而不是重抄一遍名字，因此绝不会出现「有路由但过滤器不认」的别名——
// 那种组合会把一篇笔记从文章列表里拿走，却不给读者任何落脚点。
func blogPageRouteAliases() []string {
	return service.BlogPageAliases()
}

// blogFriendCopyText builds the six-field card behind the friends page's copy button.
//
// The field order is fixed — 站名 / 简述 / 邮箱 / 链接 / 订阅 / 标识 — because the point of this
// text is to be pasted into someone else's note verbatim, and a card whose lines move around is
// harder to compare with the one you received. Optional lines are omitted entirely rather than
// rendered empty: "邮箱：" with nothing after it is worse than no line at all.
//
// 站名、链接与订阅 come from the server (config title, request base URL and the feed route), so the
// card can never disagree with the page it was copied from. 简述、邮箱与标识 come from the note's
// site: block and are optional.
//
// blogFriendCopyText 组装友链页复制按钮背后的六字段卡。
//
// 字段顺序固定——站名 / 简述 / 邮箱 / 链接 / 订阅 / 标识——因为这段文本的用途是原样粘贴进
// 对方的笔记，行序会变的卡片更难与收到的那张对照。可选行整行省略而不是留空值：
// 「邮箱：」后面什么都没有，比没有这一行更糟。
//
// 站名、链接与订阅由服务端提供（配置标题、请求基地址与订阅源路由），因此这张卡不可能与
// 它复制自的那个页面说法不一致。简述、邮箱与标识来自笔记的 site: 块，均可选。
func blogFriendCopyText(siteTitle, base string, site *dto.BlogSiteInfoDTO) string {
	base = strings.TrimRight(base, "/")
	lines := []string{"站名：" + siteTitle}
	if site != nil {
		if v := blogCopyLine(site.Desc); v != "" {
			lines = append(lines, "简述："+v)
		}
		if v := blogCopyLine(site.Email); v != "" {
			lines = append(lines, "邮箱："+v)
		}
	}
	lines = append(lines,
		"链接："+base+"/blog",
		"订阅："+base+"/blog/rss.xml",
	)
	if site != nil {
		if v := blogCopyLine(site.Avatar); v != "" {
			lines = append(lines, "标识："+v)
		}
	}
	return strings.Join(lines, "\n")
}

// blogCopyLine makes one optional value safe to sit on a single line of the copy card.
//
// YAML permits a folded or literal scalar to carry newlines, and pasting such a value into the
// card would break its one-field-per-line shape. Newlines and tabs are collapsed to spaces;
// everything else is left as the owner wrote it.
//
// blogCopyLine 让一个可选值能安全地占复制卡的一行。
//
// YAML 允许折叠或字面量标量携带换行；把这样的值粘进卡片会破坏「一行一项」的形状。
// 换行与制表符压成空格，其余内容保持站主写下的样子。
func blogCopyLine(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	return strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\t", " ").Replace(v)
}

// blogProfileAvatar applies the card page's portrait fallback chain: the résumé note's own avatar,
// then the friends page's site.avatar, then the embedded asset.
//
// The order is deliberate: a portrait declared on the résumé is the most specific statement about
// whose page this is; site.avatar is the site-wide identity used on the friends copy card; the
// embedded image is the last resort that guarantees a portrait always exists.
//
// blogProfileAvatar 应用名片页头像的三级兜底：简历笔记自己的 avatar → 友链页的 site.avatar →
// 内嵌图片。
//
// 顺序是有意的：简历上声明的头像是对「这是谁的名片」最具体的表述；site.avatar 是友链复制卡
// 上的站点身份；内嵌图是最后一级，保证永远有一张头像可用。
func blogProfileAvatar(noteAvatar, siteAvatar string) string {
	if noteAvatar != "" {
		return noteAvatar
	}
	if siteAvatar != "" {
		return siteAvatar
	}
	return blogAvatarURL
}

// serveBlogPage renders a page note at its alias route.
//
// A missing page is a 404 with the same wording as a missing article. Saying "this alias has no
// note" separately would announce which aliases exist, and the alias set is small enough that
// enumerating it is trivial.
//
// serveBlogPage 在别名路由上渲染页面笔记。
//
// 页面不存在时是一个 404，措辞与文章缺失时一致。单独说「这个别名没有对应笔记」会泄露哪些别名存在，
// 而别名集合小到可以被轻易枚举。
func serveBlogPage(c *gin.Context, appContainer *app.App, shareSvc service.ShareService, alias string) {
	cfg, ok := blogEnabled(c, appContainer)
	if !ok {
		return
	}
	siteTitle := blogSiteTitle(cfg.Title)
	icp, mps, mpCode := blogFiling(cfg)
	uid := blogUID(cfg.UID)
	base := blogBaseURL(c, appContainer)

	page, err := shareSvc.RenderBlogPage(c.Request.Context(), uid, alias)
	if err != nil {
		blogErrorPage(c, appContainer, http.StatusNotFound, "无法访问",
			"这个页面不存在",
			"还没有笔记声明这个页面。",
			[]string{"在笔记的 frontmatter 里写 page: " + alias + " 就会把它当作这个页面发布。"},
		)
		return
	}

	// Same single pass as the article page, for the same reason: a page note has headings too.
	// 与文章页同一遍处理，理由相同：页面笔记也有标题。
	toc, pageHTML := extractTOC(page.HTML)
	pageTitle := page.Title
	if pageTitle == "" {
		// The alias label is a fallback, not the preferred title: an author who wrote a title in
		// frontmatter or as the first heading gets that, and one who did neither still gets a
		// page that is not headed "about".
		//
		// 别名标签是回退值，不是首选标题：在 frontmatter 或首个标题里写了标题的作者用自己写的，
		// 两者都没写的作者也仍然得到一个不是以「about」为标题的页面。
		pageTitle = page.Alias
	}
	pageURL := strings.TrimRight(base, "/") + "/blog/" + alias
	desc := fmt.Sprintf("%s — %s", siteTitle, pageTitle)

	// The page route shows the same top bar as the article route, so it needs the same page-note
	// entries. They come from GetBlogNav rather than RenderBlogPage because the latter knows only
	// about the single page it was asked to render. The alias being viewed right now is dropped:
	// a top bar whose only item points at the page you are already standing on is not a way out.
	//
	// 页面路由与文章路由显示同一个顶栏，因此需要同一份页面笔记入口。它们取自 GetBlogNav
	// 而不是 RenderBlogPage，因为后者只认识被索取渲染的那一个页面。当前正在看的别名会被剔除：
	// 一个只有「指向你脚下」的入口的顶栏，不是一条去路。
	pages := []dto.BlogNavPageDTO{}
	if navDTO, err := shareSvc.GetBlogNav(c.Request.Context(), uid); err == nil && navDTO != nil {
		for _, p := range navDTO.Pages {
			if p.Alias != alias {
				pages = append(pages, p)
			}
		}
	}

	// The friends grid and the copy payload are assembled only for the friends page. The template
	// already gates the whole block on the alias; doing it here as well keeps every other page's
	// view free of fields that would always be empty.
	//
	// 友链网格与复制内容只为友链页组装。模板已经按别名把整块圈起来了；这里再做一次，
	// 是为了让其它页面的视图不携带永远为空的字段。
	friendGroups := blogFriendGroups(page.Friends)
	friendsCopy := ""
	if page.Alias == "friends" {
		// The site block is optional: a missing or broken one degrades the card to the three lines
		// the server can fill by itself. A lookup failure must not fail the page for the same reason.
		//
		// site 块是可选的：缺失或损坏时，卡片退化为服务端自己能填的三行。查找失败同样不能让
		// 页面失败，理由相同。
		site, _ := shareSvc.GetBlogSiteInfo(c.Request.Context(), uid)
		friendsCopy = blogFriendCopyText(siteTitle, base, site)
	}

	var buf bytes.Buffer
	if err := blogPageTmpl.Execute(&buf, blogPageView{
		Title:           pageTitle,
		SiteName:        siteTitle,
		ICP:             icp,
		MPS:             mps,
		MPSCode:         mpCode,
		Indexable:       blogIndexable(cfg.Indexable),
		Canonical:       pageURL,
		Description:     desc,
		FeedURL:         strings.TrimRight(base, "/") + "/blog/rss.xml",
		JSONLD:          blogPostJSONLD(siteTitle, pageTitle, pageURL, desc, page.UpdatedAt),
		OGImage:         blogDefaultOGImage(base),
		CSS:             template.CSS(blogCSSServed()),
		PageTitle:       pageTitle,
		PageAlias:       page.Alias,
		Pages:           pages,
		HasShelf:        shelfHasBooks(),
		Avatar:          page.Avatar,
		UpdatedAt:       page.UpdatedAt,
		Path:            page.Path,
		Body:            template.HTML(pageHTML),
		TOC:             toc,
		TOCGroups:       blogTOCGroups(toc),
		TOCFold:         blogTOCShouldFold(toc),
		HasMath:         strings.Contains(page.HTML, "math-inline") || strings.Contains(page.HTML, "math-block"),
		WarpJS:          "", // 已改由 head 的 inkjs 注入；字段留下只为不惊动五个 view 结构体。
		WaveJS:          template.JS(blogWaveJS),
		AskEnabled:      blogAskEnabled(appContainer),
		FriendGroups:    friendGroups,
		FriendsCopyText: friendsCopy,
	}); err != nil {
		blogFail(c, appContainer, err.Error())
		return
	}

	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("Cache-Control", "public, max-age=60, s-maxage=120")
	c.Status(http.StatusOK)
	_, _ = c.Writer.Write(buf.Bytes())
}

// blogEnabled reports whether the blog is switched on, writing the refusal page when it is not.
// blogEnabled 报告博客是否开启，未开启时写出拒绝页。
func blogEnabled(c *gin.Context, appContainer *app.App) (*blogRuntimeConfig, bool) {
	raw := &appContainer.Config().Blog
	if raw.Enabled == nil || !*raw.Enabled {
		// The blog switch is global state, so naming it leaks nothing about any note.
		// 博客开关是全局状态，说明它不会泄露任何单篇笔记的信息。
		blogErrorPage(c, appContainer, http.StatusNotFound, "站点未开启",
			"站点当前未开放",
			"这个博客当前是关闭状态。",
			[]string{"如果你在 Obsidian 里关闭了博客，重新打开后此地址立即恢复。", "博客开关每次请求实时生效，无需重启服务。"},
		)
		return nil, false
	}
	return &blogRuntimeConfig{
		Title:           raw.Title,
		UID:             raw.UID,
		Indexable:       raw.Indexable,
		GraphScope:      raw.GraphScope,
		MaxGraphNodes:   raw.MaxGraphNodes,
		ShowGraph:       raw.ShowGraph != nil && *raw.ShowGraph,
		LocalGraphDepth: blogClampDepth(raw.LocalGraphDepth),
		ICP:             raw.ICP,
		MPS:             raw.MPS,
		MPSCode:         raw.MPSCode,

		FeedMode:       raw.FeedMode,
		FeedRecentDays: raw.FeedRecentDays,
		FeedMaxItems:   raw.FeedMaxItems,
	}, true
}

// blogRuntimeConfig mirrors the fields the templates need, decoupled from the config struct.
// blogRuntimeConfig 汇总模板需要的配置字段，与配置结构解耦。
type blogRuntimeConfig struct {
	Title         string
	UID           int64
	Indexable     *bool
	GraphScope    string
	MaxGraphNodes int
	ShowGraph     bool
	// LocalGraphDepth is the starting depth of the in-article graph. Depth is a viewing
	// preference rather than a per-article fact, so it lives with the other switches.
	// LocalGraphDepth 是文章内图谱的起始深度。深度是「查看偏好」而不是每篇文章的事实，
	// 因此它与其它开关放在一起。
	LocalGraphDepth int

	// Feed settings for the RSS document (mode / window / entry cap), clamped at use.
	// RSS 文档的订阅源设置（模式 / 时间窗 / 条数上限），使用处再夹取。
	FeedMode       string
	FeedRecentDays int
	FeedMaxItems   int

	// Filing numbers for the footer. Empty means "render nothing", so an open-source
	// deployment without them simply has no filing line. See config.BlogConfig.ICP.
	// 页脚备案号。空表示不渲染，开源部署没有它们时就不会多出那一行。
	ICP     string
	MPS     string
	MPSCode string
}

func blogSiteTitle(v string) string {
	if t := strings.TrimSpace(v); t != "" {
		return t
	}
	return "Notes"
}

func blogIndexable(v *bool) bool { return v == nil || *v }

// blogLocalGraphDepth reads the in-article graph depth from config, clamped to the range the
// slider exposes. Depth is a viewing preference rather than a per-article fact, so it lives with
// the other blog switches instead of on the post.
//
// blogLocalGraphDepth 从配置读取文章内图谱的深度，并夹到滑块暴露的区间内。
// 深度是「查看偏好」而不是每篇文章的事实，因此它与其它博客开关放在一起，而不挂在文章上。
func blogLocalGraphDepth(cfg *blogRuntimeConfig) int {
	if cfg == nil {
		return 1
	}
	return blogClampDepth(cfg.LocalGraphDepth)
}

// blogClampDepth keeps the depth inside the range the slider exposes (1–3). The config file is
// hand-editable, so a value outside the range must not reach the graph builder.
//
// blogClampDepth 把深度夹在滑块暴露的区间内（1–3）。配置文件可手工编辑，
// 因此越界值不得传到图构建器。
func blogClampDepth(d int) int {
	if d < 1 {
		return 1
	}
	if d > 3 {
		return 3
	}
	return d
}

// blogPageCacheKey builds the render-cache key for one page.
//
// The base URL is part of it because the same process can serve several hostnames, and every
// page embeds its own absolute canonical address. The config fingerprint covers the switches a
// page renders differently; a settings change also flushes the cache, so the fingerprint is a
// second line of defence for a config edited on disk and reloaded.
//
// blogPageCacheKey 构建单个页面的渲染缓存键。
//
// base URL 是键的一部分，因为同一进程可能服务多个域名，而每个页面都内嵌自己的绝对 canonical 地址。
// 配置指纹覆盖页面渲染时会不同的开关；设置变更本身也会刷新缓存，因此指纹只是「配置在磁盘上被改
// 并重新加载」时的第二道防线。
// blogServeCached runs a page handler behind the shared SSR render cache.
//
// The cache itself lives in the service package because the invalidation hook is installed
// there; this thin alias keeps the router's call sites readable and gives the router one place
// to change if the cache ever moves.
//
// blogServeCached 在共用的 SSR 渲染缓存之后运行页面处理函数。
//
// 缓存本身位于 service 包，因为失效钩子装在那里；这层薄别名让路由层的调用点保持可读，
// 并在缓存将来迁移时只留一处需要改。
func blogServeCached(c *gin.Context, uid int64, cacheKey string, render func()) {
	service.ServeBlogCachedOrRender(c, uid, cacheKey, render)
}

func blogPageCacheKey(kind string, parts ...any) string {
	var b strings.Builder
	b.WriteString(kind)
	for _, p := range parts {
		b.WriteByte('|')
		switch v := p.(type) {
		case string:
			b.WriteString(v)
		case *blogRuntimeConfig:
			b.WriteString(blogConfigFingerprint(v))
		default:
			b.WriteString(fmt.Sprintf("%v", v))
		}
	}
	return b.String()
}

func blogConfigFingerprint(cfg *blogRuntimeConfig) string {
	if cfg == nil {
		return ""
	}
	return fmt.Sprintf("%s|%t|%s|%d|%t|%d|%s|%d|%d|%s|%s|%s",
		cfg.Title, blogIndexable(cfg.Indexable), cfg.GraphScope, cfg.MaxGraphNodes,
		cfg.ShowGraph, cfg.LocalGraphDepth, cfg.FeedMode, cfg.FeedRecentDays, cfg.FeedMaxItems,
		cfg.ICP, cfg.MPS, cfg.MPSCode)
}

// blogLinkSlugs pulls the internal article slugs out of a rendered body, capped and de-duplicated.
//
// It is the extraction half of the hover-card island, split out so the article page can hand the
// same list to the one bundle call that also builds the graphs.
//
// blogLinkSlugs 从已渲染正文中取出内部文章 slug，去重并限流。
//
// 它是悬停卡片数据岛的提取部分，拆出来是为了让文章页把同一份清单交给同时构建图谱的那一次
// bundle 调用。
func blogLinkSlugs(body string) []string {
	if body == "" {
		return nil
	}
	seen := make(map[string]struct{}, 16)
	slugs := make([]string, 0, 16)
	for _, m := range blogLinkHrefRegex.FindAllStringSubmatch(body, -1) {
		if len(m) < 2 {
			continue
		}
		slug := m[1]
		if _, dup := seen[slug]; dup {
			continue
		}
		seen[slug] = struct{}{}
		slugs = append(slugs, slug)
		if len(slugs) >= blogPreviewMaxLinks {
			break
		}
	}
	return slugs
}

// blogFiling trims the configured filing numbers and returns the footer values.
//
// 空值就返回空字符串，模板据此决定不渲染那一行 —— 开源仓库的默认配置里没有备案号，
// 只有部署者在 config.yaml 里填了才会出现。
func blogFiling(cfg *blogRuntimeConfig) (icp, mps, code string) {
	return strings.TrimSpace(cfg.ICP),
		strings.TrimSpace(cfg.MPS),
		strings.TrimSpace(cfg.MPSCode)
}

func blogUID(v int64) int64 {
	if v <= 0 {
		return 1
	}
	return v
}

// serveBlogWalk redirects to one randomly chosen published note.
//
// The pick is uniformly random over the published set. Using a fresh random source per request
// is fine here: the endpoint exists so a reader can wander, and "which note" has no correctness
// requirement beyond being published and reachable.
//
// If there is nothing published, it falls back to the index rather than showing an error —
// the reader asked to wander, and an empty blog's only honest destination is the empty index.
//
// serveBlogWalk 重定向到随机挑中的一篇已发布笔记。
//
// 在已发布集合上均匀随机。每次请求现取随机源即可：这个端点是为了让读者随便逛，
// 「挑中哪一篇」除了必须已发布、可达之外没有任何正确性要求。
//
// 若一篇都没发布，退回索引页而不是报错——读者想逛，而空博客唯一诚实的去处就是那个空索引。
func serveBlogWalk(c *gin.Context, appContainer *app.App, shareSvc service.ShareService) {
	cfg, ok := blogEnabled(c, appContainer)
	if !ok {
		return
	}
	uid := blogUID(cfg.UID)

	entries, err := shareSvc.ListBlogEntries(c.Request.Context(), uid)
	if err != nil || len(entries) == 0 {
		c.Redirect(http.StatusFound, "/blog")
		return
	}

	// crypto-free randomness is deliberate: nothing here is a secret, and math/rand avoids
	// paying for an entropy syscall on a path a reader may hit repeatedly.
	// 刻意不用密码学随机：这里没有秘密，而且这条路径可能被连续点击，
	// 用 math/rand 不必为一次熵调用付费。
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(entries))))
	if err != nil || n == nil {
		c.Redirect(http.StatusFound, "/blog/"+entries[0].Slug)
		return
	}
	c.Redirect(http.StatusFound, "/blog/"+entries[n.Int64()].Slug)
}

// blogShareImage is the absolute address of the picture a link preview should show for an article,
// or "" when it has none a preview tool can use.
//
// The fetcher is a server somewhere else, given only this string: it resolves a root-relative
// address against its own origin, so the base is always prepended. Only still images qualify — a
// video cover has no still behind its address, and a preview tool that receives a video where it
// asked for a picture shows nothing at all.
//
// blogShareImage 是文章在链接预览里应显示的图片的绝对地址；文章没有预览工具可用的图片时为 ""。
//
// 取图的是别处的一台服务器，手里只有这个字符串：它会把根相对地址按自己的域名解析，
// 所以总是要补上基础地址。只有静态图片算数——视频封面的地址背后没有静止画面，
// 而预览工具在要图片时收到一个视频，就什么也不显示。
func blogShareImage(base string, cover *dto.BlogCoverDTO) string {
	if cover == nil || cover.Kind != "image" || cover.URL == "" {
		return ""
	}
	if strings.HasPrefix(cover.URL, "/") {
		return strings.TrimRight(base, "/") + cover.URL
	}
	return cover.URL
}

// blogBaseURL resolves the externally reachable base address, mirroring getShareBaseUrl.
// blogBaseURL 解析对外可访问的基础地址，与 getShareBaseUrl 保持一致。
func blogBaseURL(c *gin.Context, appContainer *app.App) string {
	if v := strings.TrimRight(appContainer.Config().Server.ExtApiUrl, "/"); v != "" {
		return v
	}
	scheme := "http"
	if c.Request.TLS != nil || c.GetHeader("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + c.Request.Host
}

// blogErrorPage renders the shared error page.
//
// It re-reads the site title from config instead of taking one, because two of its three call
// sites sit in configuration helpers that never resolved a title.
//
// blogErrorPage 渲染公共错误页。
// 它自行从配置读取站点标题，而不是接收一个——因为三处调用点里有六处在配置辅助函数中，
// 那些位置从来没有解析过标题。
func blogErrorPage(c *gin.Context, appContainer *app.App, status int, crumb, heading, message string, hints []string) {
	cfg := &appContainer.Config().Blog
	siteTitle := blogSiteTitle(cfg.Title)
	// 错误页不经过 blogEnabled，所以这里直接取三个值，不走 blogRuntimeConfig。
	icp, mps, mpCode := strings.TrimSpace(cfg.ICP), strings.TrimSpace(cfg.MPS), strings.TrimSpace(cfg.MPSCode)

	var buf bytes.Buffer
	if err := blogErrorTmpl.Execute(&buf, blogErrorView{
		Title:    crumb + " · " + siteTitle,
		SiteName: siteTitle,
		ICP:      icp,
		MPS:      mps,
		MPSCode:  mpCode,
		CSS:      template.CSS(blogCSSServed()),
		Code:     status,
		Heading:  heading,
		Message:  message,
		Hints:    hints,
	}); err != nil {
		// Fall back to plain text rather than serve a half-written page.
		// 退化为纯文本，而不是提供一个写到一半的页面。
		c.String(status, "%s", heading)
		return
	}

	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("Cache-Control", "no-cache")
	c.Status(status)
	_, _ = c.Writer.Write(buf.Bytes())
}

// blogFail reports a render failure. The detailed message goes to the server log only: it is
// internal error text and must not be handed to a visitor.
//
// blogFail 上报渲染失败。详细信息只写服务端日志：它是内部错误文本，不应交给访客。
func blogFail(c *gin.Context, appContainer *app.App, msg string) {
	if lg := appContainer.Logger(); lg != nil {
		lg.Error("blog render failed",
			zap.String("path", c.Request.URL.Path),
			zap.String("error", msg))
	}
	blogErrorPage(c, appContainer, http.StatusInternalServerError, "页面出错",
		"页面生成时出错",
		"服务端在生成这个页面时遇到了问题。",
		[]string{"稍后刷新重试。", "如果持续出现，请查看服务端日志中的 blog render failed 条目。"},
	)
}

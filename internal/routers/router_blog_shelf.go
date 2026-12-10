package routers

import (
	"bytes"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
)

// The shelf routes. There is deliberately no route that returns a PDF: the only thing a visitor
// can ask for is one rendered page at a time, or the cover. That absence is the mechanism, not an
// oversight — do not add a "download original" convenience without deciding, explicitly, to give
// up the property this whole design exists for.
//
// 书架路由。这里刻意没有任何返回 PDF 的路由：访问者能索取到的只有一次一页的渲染结果，或者封面。
// 这个「没有」本身就是机制，不是疏漏——要加「下载原件」这种便利，就得明确决定放弃整套设计
// 存在的那个属性。
func registerBlogShelfRoutes(blog *gin.RouterGroup, appContainer *app.App) {
	blog.GET("/blog/reader.js", func(c *gin.Context) {
		c.Header("Cache-Control", "no-cache")
		c.Data(http.StatusOK, "application/javascript; charset=utf-8", []byte(blogReaderJS))
	})

	shelfHandler := func(c *gin.Context) {
		cfg, ok := blogEnabled(c, appContainer)
		if !ok {
			return
		}
		// The shelf is behind the same passphrase as the workbench, and the check comes before
		// any book is read: an unauthenticated visitor must not be able to tell an empty shelf
		// from a full one, and a 404 for a missing book would be exactly that oracle.
		//
		// 书架与工作台共用同一个口令，而检查发生在读任何书之前：未认证的访客不该能分辨空书架与满书架，
		// 而「书不存在」的 404 正是那个预言机。
		gated := studyGateActive(appContainer)
		if studyGateBlocks(c, appContainer) {
			renderStudyGatePage(c, appContainer, "/blog/shelf", "资料")
			return
		}
		siteTitle := blogSiteTitle(cfg.Title)
		icp, mps, mpCode := blogFiling(cfg)
		base := strings.TrimRight(blogBaseURL(c, appContainer), "/")

		books := shelfBooks()
		cards := make([]shelfCard, 0, len(books))
		for _, b := range books {
			// A book whose file is missing or unreadable is left off the wall entirely. Listing it
			// would produce a card that opens onto nothing, which is worse than not offering it.
			//
			// 文件缺失或读不出来的书直接不上墙。列出来会得到一张点开什么都没有的卡片，
			// 比不给这个入口更糟。
			n := shelfPageCountMode(c.Request.Context(), b)
			if n <= 0 {
				continue
			}
			cards = append(cards, shelfCard{
				ID:       b.ID,
				Title:    b.Title,
				Author:   b.Author,
				Note:     b.Note,
				Tags:     b.Tags,
				Added:    b.Added,
				Pages:      n,
				CoverURL:   "/blog/shelfcover/" + b.ID + "?v=" + shelfCoverVersion(b),
				Collection: b.Collection,
			})
		}

		// 按栏目分组，保持书目里首次出现的顺序——分组顺序应当由 shelf.json 决定，
		// 而不是由 map 的迭代顺序决定。
		//
		// Group into rails, preserving first-appearance order: the section order should come
		// from shelf.json, not from map iteration order.
		cols := make([]shelfCollection, 0, 4)
		index := map[string]int{}
		for _, c := range cards {
			name := c.Collection
			if name == "" {
				name = "其它资料"
			}
			if i, ok := index[name]; ok {
				cols[i].Cards = append(cols[i].Cards, c)
				continue
			}
			index[name] = len(cols)
			cols = append(cols, shelfCollection{Name: name, Cards: []shelfCard{c}})
		}

		shelfURL := base + "/blog/shelf"
		desc := fmt.Sprintf("%s — %d 份文档，可在线阅读。", siteTitle, len(cards))

		var buf bytes.Buffer
		if err := blogShelfTmpl.Execute(&buf, shelfView{
			Title:       "资料 · " + siteTitle,
			SiteName:    siteTitle,
			ICP:         icp,
			MPS:         mps,
			MPSCode:     mpCode,
			Indexable:   blogIndexable(cfg.Indexable) && !gated,
			CSS:         template.CSS(blogCSSServed()),
			Cards:       cards,
			Collections: cols,
			Count:       len(cards),
			Canonical:   shelfURL,
			Description: desc,
			FeedURL:     base + "/blog/rss.xml",
			JSONLD:      blogPostJSONLD(siteTitle, "资料", shelfURL, desc, ""),
		}); err != nil {
			blogFail(c, appContainer, err.Error())
			return
		}
		if gated {
			writeBlogHTMLPrivate(c, buf.Bytes())
		} else {
			writeBlogHTML(c, buf.Bytes())
		}
	}
	// HEAD is registered explicitly: gin does not answer a HEAD request from a GET route, and a
	// link checker asks the same address with the other method.
	//
	// HEAD 显式注册：gin 不会用 GET 路由回答 HEAD 请求，而链接检查器会用另一种方法问同一个地址。
	blog.GET("/blog/shelf", shelfHandler)
	blog.HEAD("/blog/shelf", shelfHandler)

	bookHandler := func(c *gin.Context) {
		cfg, ok := blogEnabled(c, appContainer)
		if !ok {
			return
		}
		gated := studyGateActive(appContainer)
		// Validate the id before it can become a redirect target, then gate. The unlock page's
		// next value is "/blog/shelf/<id>", and an id that could never name a book must not be
		// handed back to the reader as a destination.
		//
		// 在 id 成为跳转目标之前先校验它，然后再过门禁。解锁页的 next 是 "/blog/shelf/<id>"，
		// 一个不可能指向任何书的 id 不该作为目的地回给读者。
		id := c.Param("id")
		if !shelfIDPattern.MatchString(id) {
			blogErrorPage(c, appContainer, http.StatusNotFound, "无法访问",
				"没有这份文档", "书架上找不到这本书。",
				[]string{"回到 /blog/shelf 看看架上有什么。"})
			return
		}
		if studyGateBlocks(c, appContainer) {
			renderStudyGatePage(c, appContainer, "/blog/shelf/"+id, "资料")
			return
		}
		siteTitle := blogSiteTitle(cfg.Title)
		icp, mps, mpCode := blogFiling(cfg)
		base := strings.TrimRight(blogBaseURL(c, appContainer), "/")

		book, found := shelfBookByID(id)
		if !found {
			blogErrorPage(c, appContainer, http.StatusNotFound, "无法访问",
				"没有这份文档", "书架上找不到这本书。",
				[]string{"回到 /blog/shelf 看看架上有什么。"})
			return
		}
		pages := shelfPageCountMode(c.Request.Context(), book)
		if pages <= 0 {
			blogErrorPage(c, appContainer, http.StatusNotFound, "无法访问",
				"这份文档打不开", "文件存在，但读不出页数。",
				[]string{"可能是 PDF 损坏，或者服务器上的 pdfinfo 读不了它。"})
			return
		}

		bookURL := base + "/blog/shelf/" + book.ID
		desc := book.Title
		if book.Author != "" {
			desc += " · " + book.Author
		}
		if book.Note != "" {
			desc += " — " + book.Note
		}

		var buf bytes.Buffer
		if err := blogReaderTmpl.Execute(&buf, readerView{
			Title:       book.Title + " · " + siteTitle,
			SiteName:    siteTitle,
			ICP:         icp,
			MPS:         mps,
			MPSCode:     mpCode,
			Indexable:   blogIndexable(cfg.Indexable) && !gated,
			CSS:         template.CSS(blogCSSServed()),
			ID:          book.ID,
			BookTitle:   book.Title,
			Author:      book.Author,
			Note:        book.Note,
			PageCount:   pages,
			Version:     shelfAssetVersion(book),
			FirstPage:   "/blog/shelfimg/" + book.ID + "/1?v=" + shelfAssetVersion(book),
			Canonical:   bookURL,
			Description: desc,
			FeedURL:     base + "/blog/rss.xml",
			JSONLD:      blogPostJSONLD(siteTitle, book.Title, bookURL, desc, book.Added),
		}); err != nil {
			blogFail(c, appContainer, err.Error())
			return
		}
		if gated {
			writeBlogHTMLPrivate(c, buf.Bytes())
		} else {
			writeBlogHTML(c, buf.Bytes())
		}
	}
	blog.GET("/blog/shelf/:id", bookHandler)
	blog.HEAD("/blog/shelf/:id", bookHandler)

	blog.GET("/blog/shelfimg/:id/:n", func(c *gin.Context) {
		if !blogOn(appContainer) {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		// A page image is the book's content, so it is behind the same door. 401 rather than the
		// unlock page: an <img> handed a page of markup shows as a broken image, and the reader
		// has no way to act on it from there.
		//
		// 页图就是书的内容，因此它也在同一扇门后面。这里回 401 而不是解锁页：
		// 一个 <img> 收到一页标记只会显示为裂图，读者在那里无从处理。
		gated := studyGateActive(appContainer)
		if studyGateBlocks(c, appContainer) {
			c.Header("Cache-Control", "private, no-store")
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		book, found := shelfBookByID(c.Param("id"))
		if !found {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		// The URL carries no extension: a pages-mode book stores .avif, a pdf-mode book produces
		// .jpg, and the reader should not have to know which kind it is looking at.
		//
		// URL 不带扩展名：pages 模式存的是 .avif，pdf 模式产出 .jpg，
		// 阅读器不该需要知道自己在看哪一种。
		raw := c.Param("n")
		if i := strings.LastIndex(raw, "."); i > 0 {
			raw = raw[:i]
		}
		page, err := strconv.Atoi(raw)
		if err != nil || page < 1 {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		total := shelfPageCountMode(c.Request.Context(), book)
		if total <= 0 || page > total {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}

		if shelfIsPages(book) {
			p := shelfPageFile(book, page)
			if p == "" {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			serveShelfImage(c, p, gated)
			return
		}

		path, err := shelfRenderPage(c.Request.Context(), book, page)
		if err != nil {
			// Renders fail for reasons the visitor cannot act on (a corrupt source file, a
			// saturated rasteriser). 503 on the image keeps the reader usable — the surrounding
			// page stays, and it can retry by turning back to this page.
			//
			// 渲染失败的原因访问者无从处理（源文件损坏、光栅化器饱和）。图片这里回 503 能让
			// 阅读器继续可用——外层页面还在，翻回这一页就能重试。
			c.AbortWithStatus(http.StatusServiceUnavailable)
			return
		}
		serveShelfImage(c, path, gated)
	})

	blog.GET("/blog/shelfcover/:id", func(c *gin.Context) {
		if !blogOn(appContainer) {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		// The cover is drawn from the book itself, so it leaks the same thing a page does.
		// 封面取自书本身，因此它与页图泄露的是同一件事。
		gated := studyGateActive(appContainer)
		if studyGateBlocks(c, appContainer) {
			c.Header("Cache-Control", "private, no-store")
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		book, found := shelfBookByID(c.Param("id"))
		if !found {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		// A hand-made cover wins: a scan of the real jacket looks far better on a wall of covers
		// than page one of a textbook, which is usually a title page or a half-title.
		//
		// 手做封面优先：一面封面墙上，扫描的真实书封比教材第一页好看得多，
		// 而教材第一页通常是扉页或书名页。
		if book.Cover != "" {
			if p := filepath.Join(shelfRoot, "covers", book.Cover); shelfCoverNameOK(book.Cover) {
				if st, err := os.Stat(p); err == nil && st.Size() > 0 {
					serveShelfImage(c, p, gated)
					return
				}
			}
		}
		if shelfIsPages(book) {
			if p := shelfPageFile(book, 1); p != "" {
				serveShelfImage(c, p, gated)
				return
			}
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		path := shelfRenderCover(c.Request.Context(), book)
		if path == "" {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		serveShelfImage(c, path, gated)
	})
}

// serveShelfImage hands out one cacheable JPEG. The cache name carries the source PDF's stamp, so
// a rendered page is immutable for its URL and the response can be cached for a month without any
// revalidation machinery.
//
// The one exception is a gated deployment. There the page belongs to one unlocked reader, so the
// response is private and its lifetime is a day rather than a month: a shared cache must never
// hold it, and a private one that does should not hold it for a year.
//
// serveShelfImage 交付一张可缓存的 JPEG。缓存文件名带着源 PDF 的时间戳，
// 所以对给定的 URL 来说页图是不变的，响应可以缓存一个月而不需要任何校验机制。
//
// 唯一的例外是启用了门禁的部署。那里页图属于某一位已解锁的读者，因此响应是私有的，
// 寿命是一天而不是一个月：共享缓存绝不能持有它，而私有的那一层即使持有也不该持有一年。
func serveShelfImage(c *gin.Context, path string, private bool) {
	if private {
		c.Header("Cache-Control", "private, max-age=86400")
	} else {
		c.Header("Cache-Control", "public, max-age=2592000")
	}
	c.Header("X-Content-Type-Options", "nosniff")
	// image/avif is not in Go's built-in mime table on some toolchains; set it explicitly rather
	// than relying on the browser to sniff.
	//
	// image/avif 在某些工具链里不在 Go 内置 mime 表；显式设置，不靠浏览器嗅探。
	switch strings.ToLower(filepath.Ext(path)) {
	case ".avif":
		c.Header("Content-Type", "image/avif")
	case ".webp":
		c.Header("Content-Type", "image/webp")
	case ".png":
		c.Header("Content-Type", "image/png")
	case ".jpg", ".jpeg":
		c.Header("Content-Type", "image/jpeg")
	}
	// c.File sets Content-Type from the extension and honours Range/If-Modified-Since.
	// c.File 按扩展名设置 Content-Type，并处理 Range 与 If-Modified-Since。
	c.File(path)
}

// blogOn is the cheap half of blogEnabled for routes that must not answer with an HTML error page
// — an image request handed a page of markup shows as a broken image, not as an explanation.
//
// blogOn 是 blogEnabled 的轻量版，供那些不能拿 HTML 错误页作答的路由使用——
// 一个图片请求收到一页标记，表现出来是裂图，而不是一句解释。
func blogOn(appContainer *app.App) bool {
	raw := &appContainer.Config().Blog
	return raw.Enabled != nil && *raw.Enabled
}

// writeBlogHTML is the shared response shape for the two shelf pages: rendered into memory first,
// no-cache, and the same headers the other blog pages use.
//
// writeBlogHTML 是书架两个页面共用的响应形态：先渲染到内存、no-cache，
// 以及与其它博客页面相同的响应头。
func writeBlogHTML(c *gin.Context, body []byte) {
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("Cache-Control", "public, max-age=60, s-maxage=120")
	c.Status(http.StatusOK)
	_, _ = c.Writer.Write(body)
}

// writeBlogHTMLPrivate is the same response shape for a page behind the study gate.
//
// It is a second function rather than a flag on the first because writeBlogHTML is shared with
// pages that have no gate at all: a boolean threaded through it would be a parameter every other
// caller has to pass and none of them can get wrong.
//
// writeBlogHTMLPrivate 是学习门禁之后页面所用的同一响应形态。
//
// 它是第二个函数而不是第一个函数上的一个开关，因为 writeBlogHTML 与完全没有门禁的页面共用：
// 给它加一个布尔参数，意味着每个其它调用方都得传一个自己不可能传错的值。
func writeBlogHTMLPrivate(c *gin.Context, body []byte) {
	c.Header("Content-Type", "text/html; charset=utf-8")
	studyPrivateHeaders(c)
	c.Status(http.StatusOK)
	_, _ = c.Writer.Write(body)
}

package routers

import (
	"encoding/xml"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
)

// The two files every crawler looks for at the root of a domain.
//
// Until now both fell through to the API's 404 body — a 53-byte JSON document — so the site told
// search engines nothing about where its pages were: the published notes were discoverable only
// through RSS and through links from other sites.
//
// 域名根下每个爬虫都会来找的两个文件。
//
// 此前两者都落到接口的 404 响应体——一份 53 字节的 JSON——于是站点对搜索引擎说不清自己的页面在哪：
// 已发布的笔记只能靠 RSS 和站外链接被发现。

// registerBlogCrawlerRoutes mounts /sitemap.xml and /robots.txt on the engine, ahead of NoRoute.
//
// They are deliberately not on the blog group: its visit recorder exists for readers, and a
// crawler fetching robots.txt every few minutes would add a row each time to a log the home page
// shows.
//
// registerBlogCrawlerRoutes 把 /sitemap.xml 与 /robots.txt 挂到 engine 上，先于 NoRoute。
//
// 它们刻意不挂在博客分组上：那个分组的访问记录是给读者准备的，
// 而一个每隔几分钟取一次 robots.txt 的爬虫会给首页展示的那份日志一行一行地添记录。
func registerBlogCrawlerRoutes(r *gin.Engine, appContainer *app.App) {
	r.GET("/sitemap.xml", func(c *gin.Context) { serveBlogSitemap(c, appContainer) })
	r.GET("/robots.txt", func(c *gin.Context) { serveBlogRobots(c, appContainer) })
}

// sitemapURLSet and sitemapURL are the sitemap protocol's two elements as encoding/xml sees them.
// sitemapURLSet 与 sitemapURL 是 sitemap 协议里那两个元素在 encoding/xml 眼中的样子。
type sitemapURLSet struct {
	XMLName xml.Name     `xml:"urlset"`
	XMLNS   string       `xml:"xmlns,attr"`
	URLs    []sitemapURL `xml:"url"`
}

type sitemapURL struct {
	Loc     string `xml:"loc"`
	Lastmod string `xml:"lastmod,omitempty"`
}

// serveBlogSitemap writes the list of addresses a search engine may send a reader to.
//
// A site that asked not to be indexed gets a 404 rather than an empty document, for the same
// reason the feed does: an empty sitemap is a valid document that says "this site has no pages".
//
// serveBlogSitemap 写出搜索引擎可以把读者带去的地址清单。
//
// 要求不被收录的站点得到的是 404 而不是一份空文档，理由与订阅源相同：
// 一份空的 sitemap 是合法文档，而它说的是「这个站点没有页面」。
func serveBlogSitemap(c *gin.Context, appContainer *app.App) {
	cfg, ok := blogEnabled(c, appContainer)
	if !ok {
		return
	}
	if !blogIndexable(cfg.Indexable) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	shareSvc := appContainer.ShareService
	if shareSvc == nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}

	base := strings.TrimRight(blogBaseURL(c, appContainer), "/")
	entries, err := shareSvc.GetBlogSitemap(c.Request.Context(), blogUID(cfg.UID), base)
	if err != nil {
		c.String(http.StatusInternalServerError, "sitemap unavailable")
		return
	}
	// The shelf is the one public page that is not a note, so the service cannot know about it.
	// 书架是唯一一个不是笔记的公开页面，所以服务层不知道它。
	if shelfHasBooks() {
		entries = append(entries, service.BlogSitemapEntry{Loc: base + "/blog/shelf"})
	}

	urls := make([]sitemapURL, 0, len(entries))
	for _, e := range entries {
		urls = append(urls, sitemapURL{Loc: e.Loc, Lastmod: e.Lastmod})
	}
	// Marshalled rather than concatenated: a section name is a folder name from the vault and can
	// carry any character, including the ones that would end a <loc> element early.
	//
	// 用编组而不是拼接来生成：栏目名是仓库里的文件夹名，可以带任何字符，
	// 包括会提前结束一个 <loc> 元素的那些。
	body, err := xml.Marshal(sitemapURLSet{XMLNS: "http://www.sitemaps.org/schemas/sitemap/0.9", URLs: urls})
	if err != nil {
		c.String(http.StatusInternalServerError, "sitemap unavailable")
		return
	}

	c.Header("Content-Type", "application/xml; charset=utf-8")
	c.Header("Cache-Control", "public, max-age=3600")
	c.Status(http.StatusOK)
	_, _ = c.Writer.Write(append([]byte(xml.Header), body...))
}

// blogRobotsNotIndexed is the whole of robots.txt for a site that does not want to be crawled.
// blogRobotsNotIndexed 是一个不想被抓取的站点的 robots.txt 全文。
const blogRobotsNotIndexed = "User-agent: *\nDisallow: /\n"

// blogOffLimits lists what is under /blog and still not for crawlers: the question box (each
// request to it costs an AI call), the reading audio (megabytes of sound a crawler cannot read),
// the graph's data endpoint, and the random-article redirect, which a crawler would follow
// forever without ever seeing a new address.
//
// blogOffLimits 列出 /blog 之下仍不该给爬虫的东西：提问框（每次请求都是一次 AI 调用）、
// 朗读音频（爬虫读不了的几兆字节声音）、图谱的数据接口，以及随机跳转——爬虫会永远跟下去，
// 却永远见不到新地址。
var blogOffLimits = []string{"/blog/ask", "/blog/audio/", "/blog/graph", "/blog/walk"}

// blogRobots is robots.txt for a site that wants its blog indexed.
//
// The blog lives under /blog of a domain that also hosts the sync service's own interface and
// API, so the rules are "the blog, and only the parts of it a reader can read": allow /blog, allow
// the one API path the articles depend on (their images), and disallow everything else. Under the
// protocol the longest matching rule wins, which is what lets the short Allow lines and the
// longer Disallow lines below coexist.
//
// blogRobots 是一个希望博客被收录的站点的 robots.txt。
//
// 博客位于一个域名下的 /blog，而同一域名还承载着同步服务自己的界面与接口，
// 所以规则是「博客，且只是其中读者能读的部分」：允许 /blog，允许文章依赖的那一个接口路径（正文图片），
// 其余一律不允许。按协议，匹配最长的规则胜出，这正是下面较短的 Allow 行与较长的 Disallow 行得以共存的原因。
func blogRobots(base string) string {
	var b strings.Builder
	b.WriteString("User-agent: *\n")
	b.WriteString("Allow: /blog\n")
	b.WriteString("Allow: /api/share/file\n")
	b.WriteString("Allow: /sitemap.xml\n")
	b.WriteString("Disallow: /\n")
	for _, path := range blogOffLimits {
		b.WriteString("Disallow: " + path + "\n")
	}
	b.WriteString("\nSitemap: " + strings.TrimRight(base, "/") + "/sitemap.xml\n")
	return b.String()
}

// serveBlogRobots writes robots.txt.
//
// The file is always served, switched on or off: a closed blog is still a domain answering
// requests, and "stay away" is the right thing for it to say.
//
// serveBlogRobots 写出 robots.txt。
//
// 这个文件始终提供，无论博客开没开：一个关闭的博客仍是一个在应答请求的域名，
// 而对它来说「别来」正是该说的话。
func serveBlogRobots(c *gin.Context, appContainer *app.App) {
	indexable := blogOn(appContainer) && blogIndexable(appContainer.Config().Blog.Indexable)
	body := blogRobotsNotIndexed
	if indexable {
		body = blogRobots(blogBaseURL(c, appContainer))
	}
	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.Header("Cache-Control", "public, max-age=3600")
	c.Status(http.StatusOK)
	_, _ = c.Writer.WriteString(body)
}

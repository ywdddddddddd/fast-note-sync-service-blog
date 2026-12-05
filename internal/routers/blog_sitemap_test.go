package routers

import (
	"bytes"
	"encoding/xml"
	"html/template"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	"github.com/haierkeys/fast-note-sync-service/internal/service/mocks"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/mock"
)

// robotsAllows applies the protocol's rule by hand, so the test does not share its logic with the
// code under test: of the rules whose path is a prefix of the address, the longest wins, and a tie
// goes to Allow.
//
// robotsAllows 手工套用协议的规则，使测试不与被测代码共用逻辑：
// 路径是该地址前缀的规则里，最长的胜出，等长时 Allow 胜出。
func robotsAllows(body, path string) bool {
	best, allowed := -1, true
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		var rule string
		var ok bool
		switch {
		case strings.HasPrefix(line, "Allow:"):
			rule, ok = strings.TrimSpace(line[len("Allow:"):]), true
		case strings.HasPrefix(line, "Disallow:"):
			rule, ok = strings.TrimSpace(line[len("Disallow:"):]), false
		default:
			continue
		}
		if rule == "" || !strings.HasPrefix(path, rule) {
			continue
		}
		if len(rule) > best || (len(rule) == best && ok) {
			best, allowed = len(rule), ok
		}
	}
	return allowed
}

// TestBlogRobotsLetsTheBlogBeRead: everything a reader can open must be crawlable — the pages,
// the thumbnails and the body images they are made of — and everything else on the domain, which
// belongs to the sync service rather than the blog, must not.
//
// TestBlogRobotsLetsTheBlogBeRead：读者能打开的都必须可抓取——页面、缩略图，以及构成页面的正文图片——
// 而域名下其余属于同步服务而不属于博客的东西，都必须不可抓取。
func TestBlogRobotsLetsTheBlogBeRead(t *testing.T) {
	body := blogRobots("https://example.test/")

	for _, p := range []string{
		"/blog", "/blog/all", "/blog/all/2", "/blog/archives", "/blog/1.a-aaaaaaaaaa",
		"/blog/c/%E7%89%99%E4%BD%93%E7%89%99%E9%AB%93", "/blog/shelf", "/blog/shelf/some-book",
		"/blog/icon.svg", "/blog/apple-touch-icon.png",
		"/blog/thumb?id=3388&share_token=T",
		"/api/share/file?id=3388&share_token=T",
		"/blog/audio.js", "/blog/rss.xml", "/sitemap.xml",
	} {
		if !robotsAllows(body, p) {
			t.Errorf("%s is blocked, and a page cannot be rendered without it", p)
		}
	}
	for _, p := range []string{
		"/blog/ask", "/blog/ask.js", "/blog/audio/a210.mp3", "/blog/audio/status", "/blog/graph", "/blog/walk",
		"/", "/webgui/", "/docs/", "/openapi.json", "/attachments/1/2/x.png",
		"/api/note/list", "/api/blog/ask",
	} {
		if robotsAllows(body, p) {
			t.Errorf("%s is allowed, and it is not something a reader reads", p)
		}
	}

	if want := "Sitemap: https://example.test/sitemap.xml"; !strings.Contains(body, want) {
		t.Errorf("robots.txt does not name the sitemap; want the line %q in:\n%s", want, body)
	}
}

// TestBlogRobotsWhenNotIndexed: a site that asked not to be indexed says so to crawlers too, and
// does not hand out a map of itself.
//
// TestBlogRobotsWhenNotIndexed：要求不被收录的站点对爬虫也这么说，并且不交出自己的地图。
func TestBlogRobotsWhenNotIndexed(t *testing.T) {
	if robotsAllows(blogRobotsNotIndexed, "/blog") || robotsAllows(blogRobotsNotIndexed, "/") {
		t.Error("a site that asked not to be indexed lets crawlers in")
	}
	if strings.Contains(blogRobotsNotIndexed, "Sitemap:") {
		t.Error("a site that asked not to be indexed still names a sitemap")
	}
}

func newCrawlerTestApp(svc *mocks.MockShareService) *app.App {
	container := app.NewTestApp(&app.Services{ShareService: svc})
	on := true
	container.Config().Blog.Enabled = &on
	container.Config().Blog.Indexable = &on
	container.Config().Server.ExtApiUrl = "https://example.test/"
	return container
}

// TestBlogSitemapIsServed: a well-formed document whose addresses are escaped — a section is a
// folder name from the vault and may contain any character.
//
// TestBlogSitemapIsServed：一份格式正确、地址被转义的文档——栏目是仓库里的文件夹名，可以带任何字符。
func TestBlogSitemapIsServed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := new(mocks.MockShareService)
	container := newCrawlerTestApp(svc)
	svc.On("GetBlogSitemap", mock.Anything, int64(1), "https://example.test").Return([]service.BlogSitemapEntry{
		{Loc: "https://example.test/blog"},
		{Loc: "https://example.test/blog/c/a&b", Lastmod: "2026-12-05T04:00:00Z"},
	}, nil)

	r := gin.New()
	registerBlogCrawlerRoutes(r, container)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	want := xml.Header + `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` +
		`<url><loc>https://example.test/blog</loc></url>` +
		`<url><loc>https://example.test/blog/c/a&amp;b</loc><lastmod>2026-12-05T04:00:00Z</lastmod></url></urlset>`
	if body != want {
		t.Errorf("document:\n  got  %s\n  want %s", body, want)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/xml; charset=utf-8" {
		t.Errorf("Content-Type %q", got)
	}

	// And it parses back.
	// 并且能解析回去。
	var doc struct {
		URLs []struct {
			Loc     string `xml:"loc"`
			Lastmod string `xml:"lastmod"`
		} `xml:"url"`
	}
	if err := xml.Unmarshal([]byte(strings.TrimPrefix(body, xml.Header)), &doc); err != nil {
		t.Fatalf("the document does not parse: %v", err)
	}
	if len(doc.URLs) != 2 || doc.URLs[1].Loc != "https://example.test/blog/c/a&b" || doc.URLs[1].Lastmod != "2026-12-05T04:00:00Z" {
		t.Errorf("parsed back as %+v", doc.URLs)
	}
}

// TestBlogSitemapNotIndexed: the same 404 the feed gives a site that asked not to be indexed, and
// no list is built for it.
//
// TestBlogSitemapNotIndexed：与订阅源一样，对要求不被收录的站点回 404，并且不为它构建清单。
func TestBlogSitemapNotIndexed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := new(mocks.MockShareService)
	container := newCrawlerTestApp(svc)
	off := false
	container.Config().Blog.Indexable = &off

	r := gin.New()
	registerBlogCrawlerRoutes(r, container)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil))

	if rec.Code != http.StatusNotFound {
		t.Errorf("status %d, want 404", rec.Code)
	}
	svc.AssertNotCalled(t, "GetBlogSitemap", mock.Anything, mock.Anything, mock.Anything)

	// robots.txt is still answered, and says to stay away.
	// robots.txt 仍然应答，内容是别来。
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/robots.txt", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != blogRobotsNotIndexed {
		t.Errorf("robots.txt: status %d, body %q", rec.Code, rec.Body.String())
	}
}

// TestAppleTouchIconIsAnOpaquePNG: iOS takes a home-screen icon only as a PNG, shows black through
// a transparent one, and ignores the tag for any other size than the one it asked for.
//
// TestAppleTouchIconIsAnOpaquePNG：iOS 只认 PNG 形式的主屏幕图标，透明的会显成黑色，
// 尺寸不对时则忽略这个标签。
func TestAppleTouchIconIsAnOpaquePNG(t *testing.T) {
	img, err := png.Decode(bytes.NewReader(blogTouchIconPNG))
	if err != nil {
		t.Fatalf("the embedded icon is not a PNG: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 180 || b.Dy() != 180 {
		t.Errorf("icon is %d×%d, want 180×180", b.Dx(), b.Dy())
	}
	// image.Image has no opacity query of its own; every type the PNG decoder returns does.
	// image.Image 自身没有不透明度查询；PNG 解码器返回的每种类型都有。
	opaque, canTell := img.(interface{ Opaque() bool })
	if !canTell || !opaque.Opaque() {
		t.Errorf("icon has transparent pixels (%T); iOS would show them black", img)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	registerBlogIconRoute(r, newCrawlerTestApp(nil))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, blogTouchIconURL, nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rec.Body.Bytes(), blogTouchIconPNG) {
		t.Errorf("GET %s: status %d, type %q, %d bytes", blogTouchIconURL, rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
	}

	// Every page head points at it, and none at the SVG any more.
	// 每个页面 head 都指向它，不再有谁指向那个 SVG。
	const want = `<link rel="apple-touch-icon" sizes="180x180" href="/blog/apple-touch-icon.png">`
	for _, c := range []struct{ name, src string }{
		{"home/list/archive (blogChromePartials)", blogChromePartials},
		{"post", blogPostTmpl.Tree.Root.String()},
		{"page", blogPageTmpl.Tree.Root.String()},
		{"error", blogErrorTmpl.Tree.Root.String()},
		{"shelf", blogShelfTmpl.Tree.Root.String()},
		{"reader", blogReaderTmpl.Tree.Root.String()},
	} {
		if !strings.Contains(c.src, want) {
			t.Errorf("%s does not link the PNG icon", c.name)
		}
		if strings.Contains(c.src, `apple-touch-icon" href="/blog/icon.svg"`) {
			t.Errorf("%s still hands iOS an SVG", c.name)
		}
	}
}

// TestBlogShareImage: the address must be absolute, because the preview fetcher is somewhere else
// and resolves a bare path against its own origin; and a video is not a picture.
//
// TestBlogShareImage：地址必须是绝对的，因为取图的预览工具在别处，会把裸路径按自己的域名解析；视频不是图片。
func TestBlogShareImage(t *testing.T) {
	const thumb = "/blog/thumb?id=3388&share_token=T"
	for _, c := range []struct {
		name  string
		cover *dto.BlogCoverDTO
		want  string
	}{
		{"no cover", nil, ""},
		{"video cover", &dto.BlogCoverDTO{URL: "https://cdn.example/a.mp4", Kind: "video"}, ""},
		{"empty address", &dto.BlogCoverDTO{Kind: "image"}, ""},
		{"local attachment cover", &dto.BlogCoverDTO{URL: thumb, Kind: "image"}, "https://example.test" + thumb},
		{"absolute cover", &dto.BlogCoverDTO{URL: "https://cdn.example/a.jpg", Kind: "image"}, "https://cdn.example/a.jpg"},
	} {
		if got := blogShareImage("https://example.test/", c.cover); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// TestShareImageFollowsTheCover: the meta tag and the large card follow the image — a
// summary_large_image without an image is a card with a blank panel. Checked on rendered pages
// rather than on the template text, because the HTML escaper rewrites the template's actions the
// first time a page is rendered, and what another test leaves behind must not decide the result.
//
// TestShareImageFollowsTheCover：meta 标签与大图卡片跟着图片走——没有图片的 summary_large_image 是一张带空白面板的卡片。
// 检查的是渲染出的页面而不是模板文本，因为 HTML 转义器会在页面第一次渲染时改写模板里的动作，
// 别的测试留下了什么不该决定这里的结果。
func TestShareImageFollowsTheCover(t *testing.T) {
	// In the attribute the ampersand is written as an entity; every reader of the tag decodes it.
	// 属性里的 & 写成实体；读这个标签的一方都会把它解码回去。
	const image = "https://example.test/blog/thumb?id=3388&share_token=T"
	const tag = `<meta property="og:image" content="https://example.test/blog/thumb?id=3388&amp;share_token=T">`

	var with, without bytes.Buffer
	if err := blogPostTmpl.Execute(&with, blogPostView{Title: "t · s", SiteName: "s", OGImage: image}); err != nil {
		t.Fatalf("article template: %v", err)
	}
	if err := blogPostTmpl.Execute(&without, blogPostView{Title: "t · s", SiteName: "s"}); err != nil {
		t.Fatalf("article template: %v", err)
	}
	for _, want := range []string{tag, `<meta name="twitter:card" content="summary_large_image">`} {
		if !strings.Contains(with.String(), want) {
			t.Errorf("an article with a cover does not render %s", want)
		}
	}
	if got := without.String(); strings.Contains(got, "og:image") || !strings.Contains(got, `<meta name="twitter:card" content="summary">`) {
		t.Error("an article without a usable cover must stay on a small card")
	}

	// The shared head of the home, list and archive pages carries the same two lines, ready for
	// the day those pages get a picture.
	//
	// 首页、列表页与归档页共用的 head 带着同样两行，等这些页面哪天有了图就能用。
	head := template.Must(template.New("head-check").Funcs(blogAssetFuncs).Parse(blogFooterLegal + blogChromePartials + `{{template "bloghead" .}}`))
	var buf bytes.Buffer
	if err := head.Execute(&buf, blogChrome{Title: "t", SiteName: "s", Description: "d", OGImage: image}); err != nil {
		t.Fatalf("shared head: %v", err)
	}
	if got := buf.String(); !strings.Contains(got, tag) || !strings.Contains(got, `<meta name="twitter:card" content="summary_large_image">`) {
		t.Error("the shared head does not carry a share image")
	}
}

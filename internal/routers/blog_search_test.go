package routers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	"github.com/haierkeys/fast-note-sync-service/internal/service/mocks"
)

// searchStub is a ShareService that also carries the search capability.
//
// It embeds the generated mock so the three dozen interface methods the router might ask for are
// already answered, and adds only the two the search handlers actually call. That keeps this test
// about the handlers rather than about standing up a repository.
//
// searchStub 是一个同时携带搜索能力的 ShareService。
//
// 它内嵌生成的 mock，使路由可能问到的三十几个接口方法都已有实现，只额外提供搜索处理器真正调用的
// 那两个。这让本测试关注处理器本身，而不是去搭一套仓库。
type searchStub struct {
	*mocks.MockShareService
	result *service.BlogSearchResult
	err    error
	// gotQuery and gotSection record what the handler passed through, so a test can prove the
	// query reached the service rather than being dropped on the way.
	//
	// gotQuery 与 gotSection 记下处理器透传了什么，使测试能证明查询真的抵达了服务层，
	// 而不是在路上被丢掉。
	gotQuery   string
	gotSection string
	gotLimit   int
}

func (s *searchStub) SearchBlog(_ context.Context, _ int64, query, section string, limit int) (*service.BlogSearchResult, error) {
	s.gotQuery, s.gotSection, s.gotLimit = query, section, limit
	if s.err != nil {
		return nil, s.err
	}
	if s.result != nil {
		return s.result, nil
	}
	return &service.BlogSearchResult{Query: query, Section: section, Items: []*service.BlogSearchItem{}}, nil
}

func (s *searchStub) GetBlogNav(context.Context, int64) (*dto.BlogNavDTO, error) {
	return &dto.BlogNavDTO{Pages: []dto.BlogNavPageDTO{{Alias: "about", Title: "关于", URL: "/blog/about"}}}, nil
}

func (s *searchStub) GetBlogHome(context.Context, int64, string, bool, int) (*dto.BlogHomeDTO, error) {
	return &dto.BlogHomeDTO{
		Nav:      &dto.BlogNavDTO{Pages: []dto.BlogNavPageDTO{}},
		Sections: []*dto.BlogSectionDTO{{Name: "口腔笔记", Slug: "口腔笔记", Count: 12}},
	}, nil
}

// newSearchTestApp builds a container with the blog switched on and a search-capable service.
//
// newSearchTestApp 构造一个博客已开启、且服务具备搜索能力的容器。
func newSearchTestApp(svc service.ShareService) *app.App {
	container := app.NewTestApp(&app.Services{ShareService: svc})
	on := true
	container.Config().Blog.Enabled = &on
	container.Config().AI.Enabled = &on
	return container
}

// TestBlogSearchAPIReturnsJSON pins the endpoint the Spotlight panel reads: a 200 with the
// documented shape, and an empty array (not null) for an empty query.
//
// TestBlogSearchAPIReturnsJSON 钉住 Spotlight 浮窗读取的端点：200 与文档化的形态，
// 空查询得到空数组而不是 null。
func TestBlogSearchAPIReturnsJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &searchStub{MockShareService: new(mocks.MockShareService)}
	container := newSearchTestApp(stub)

	r := gin.New()
	registerBlogSearchRoutes(r, container)

	// Empty query: the panel opens before anyone has typed.
	req := httptest.NewRequest(http.MethodGet, "/api/blog/search?q=", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("empty query: status %d, body %q", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("empty query must answer an empty array, got %q", rec.Body.String())
	}

	// A real query, with a section and a limit.
	stub.result = &service.BlogSearchResult{
		Query: "干槽症",
		Total: 1,
		Items: []*service.BlogSearchItem{{
			Slug:         "1.7-abcdefghij",
			Title:        "第4章：牙及牙槽外科",
			SectionName:  "口腔笔记",
			HeadingTitle: "2. 拔牙的并发症",
			AnchorID:     "2-拔牙的并发症",
			TargetURL:    "/blog/1.7-abcdefghij#2-%E6%8B%94%E7%89%99",
			SnippetHTML:  "术中出血与<mark>干槽症</mark>。",
		}},
	}
	req = httptest.NewRequest(http.MethodGet, "/api/blog/search?q=%E5%B9%B2%E6%A7%BD%E7%97%87&section=%E5%8F%A3%E8%85%94%E7%AC%94%E8%AE%B0&limit=5", nil)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("Content-Type = %q", ct)
	}

	var got service.BlogSearchResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("response is not JSON: %v (%q)", err, rec.Body.String())
	}
	if got.Total != 1 || len(got.Items) != 1 {
		t.Fatalf("decoded %+v", got)
	}
	if got.Items[0].AnchorID != "2-拔牙的并发症" {
		t.Fatalf("anchor lost in transit: %+v", got.Items[0])
	}
	// The <mark> must survive as markup once decoded: the panel inserts snippetHtml as HTML.
	// gin's JSON encoder escapes "<" to \u003c for transport safety, which decodes back to the
	// same character — the assertion is therefore on the decoded value, not on the wire bytes.
	//
	// 解码之后 <mark> 必须以标记形态存留：浮窗是把 snippetHtml 当 HTML 插入的。
	// gin 的 JSON 编码器把 "<" 转义成 \u003c 以保证传输安全，解码后仍是同一个字符——
	// 因此断言落在解码后的值上，而不是网线上的字节。
	if !strings.Contains(got.Items[0].SnippetHTML, "<mark>") {
		t.Fatalf("highlight was escaped in the decoded JSON: %q", got.Items[0].SnippetHTML)
	}

	if stub.gotQuery != "干槽症" || stub.gotSection != "口腔笔记" || stub.gotLimit != 5 {
		t.Fatalf("handler passed through query=%q section=%q limit=%d", stub.gotQuery, stub.gotSection, stub.gotLimit)
	}
}

// TestBlogSearchAPILimitClamp keeps one request from asking for the whole vault.
//
// TestBlogSearchAPILimitClamp 防止一次请求要走整个仓库。
func TestBlogSearchAPILimitClamp(t *testing.T) {
	cases := map[string]int{
		"":     0,  // no value: the service applies its own default
		"0":    0,  // non-positive means default, not an error
		"-3":   0,  // same
		"abc":  0,  // hand-written URL
		"7":    7,  // in range
		"5000": 40, // above the cap
	}
	for raw, want := range cases {
		if got := blogSearchLimitParam(raw); got != want {
			t.Errorf("blogSearchLimitParam(%q) = %d, want %d", raw, got, want)
		}
	}
}

// TestBlogSearchScriptIsSelfContained pins the two halves of the panel's contract with the top
// bar: the script is served with a year of immutable freshness, and it binds every entry point by
// attribute so the template only has to render `[data-search-trigger]` and the tag.
//
// TestBlogSearchScriptIsSelfContained 钉住浮窗与顶栏契约的两半：脚本以一年 immutable 的新鲜度
// 发出，且它按属性绑定每个入口，因此模板只需要渲染 `[data-search-trigger]` 与那个标签。
func TestBlogSearchScriptIsSelfContained(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &searchStub{MockShareService: new(mocks.MockShareService)}
	container := newSearchTestApp(stub)

	r := gin.New()
	registerBlogSearchRoutes(r, container)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, "/blog/search.js?v="+blogSearchAssetVer, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s /blog/search.js: status %d", method, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != blogAssetCacheControl {
			t.Fatalf("%s: Cache-Control %q, want %q", method, got, blogAssetCacheControl)
		}
	}

	// A stale or missing token must not be pinned for a year: the bytes behind it may already
	// differ from what this process serves.
	//
	// 陈旧或缺失的令牌不能被钉一年：它背后的字节可能已与本进程发出的不同。
	for _, v := range []string{"", "?v=s0", "?v=old"} {
		req := httptest.NewRequest(http.MethodGet, "/blog/search.js"+v, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("%q: Cache-Control %q, want no-cache", v, got)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/blog/search.js?v="+blogSearchAssetVer, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	body := rec.Body.String()

	// Every trigger the brief promises, and the two keyboard shortcuts.
	for _, want := range []string{
		"data-search-trigger",
		"'k'",
		"'/'",
		"/api/blog/search",
		"/blog/search?q=",
		"visualViewport",
		"ArrowDown",
		"ArrowUp",
		"Escape",
		"150",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the panel script is missing %q", want)
		}
	}

	// The stylesheet must travel with the script: blog_theme.go is off limits for this workstream,
	// so a panel that depended on it would render unstyled.
	//
	// 样式必须随脚本一起走：blog_theme.go 对这条工作线是禁区，因此依赖它的浮窗会渲染成裸样式。
	if !strings.Contains(body, ".sp-panel") {
		t.Error("the panel stylesheet was not inlined into the script")
	}
	// The theme's own variables, not literal colours — that is what makes day/night free.
	//
	// 用主题自己的变量而不是写死颜色——这正是日夜切换免费的原因。
	for _, v := range []string{"var(--card)", "var(--foreground)", "var(--border)", "var(--primary)"} {
		if !strings.Contains(body, v) {
			t.Errorf("the stylesheet does not use the theme variable %s", v)
		}
	}
	// A literal palette would defeat the point.
	if strings.Contains(body, "#ffffff") || strings.Contains(body, "#000000") {
		t.Error("the panel stylesheet hard-codes a colour instead of using the theme variables")
	}
}

// TestBlogSearchPageRendersHits pins the server-rendered page: the same hits, the section anchor
// in the link, and the highlight inserted as markup.
//
// TestBlogSearchPageRendersHits 钉住服务端渲染的结果页：同一批命中、链接里的栏目锚点，
// 以及作为标记插入的高亮。
func TestBlogSearchPageRendersHits(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &searchStub{
		MockShareService: new(mocks.MockShareService),
		result: &service.BlogSearchResult{
			Query: "干槽症",
			Total: 1,
			Items: []*service.BlogSearchItem{{
				Slug:         "1.7-abcdefghij",
				Title:        "第4章：牙及牙槽外科",
				SectionName:  "口腔笔记",
				Breadcrumb:   "口腔笔记 / 口外笔记",
				HeadingTitle: "2. 拔牙的并发症",
				AnchorID:     "2-拔牙的并发症",
				TargetURL:    "/blog/1.7-abcdefghij#2-%E6%8B%94%E7%89%99",
				SnippetHTML:  "术中出血与<mark>干槽症</mark>。",
				UpdatedAt:    "2026-01-02",
			}},
		},
	}
	container := newSearchTestApp(stub)

	r := gin.New()
	registerBlogSearchRoutes(r, container)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, "/blog/search?q=%E5%B9%B2%E6%A7%BD%E7%97%87", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d, body %q", method, rec.Code, firstRunes(rec.Body.String(), 200))
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Fatalf("%s: Content-Type %q", method, ct)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/blog/search?q=%E5%B9%B2%E6%A7%BD%E7%97%87", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	body := rec.Body.String()

	for _, want := range []string{
		`href="/blog/1.7-abcdefghij#2-%E6%8B%94%E7%89%99"`, // the anchor survives into the link
		"<mark>干槽症</mark>",                                 // the highlight is markup, not escaped text
		"第4章：牙及牙槽外科",
		"#2. 拔牙的并发症",
		"口腔笔记",
		`/blog/search.js?v=`, // the panel is loaded on its own page too
		`class="topbar"`,     // the shared chrome is present (from the blogtopbar partial)
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page is missing %q", want)
		}
	}
	if strings.Contains(body, "&lt;mark&gt;") {
		t.Error("the highlight was escaped instead of inserted as markup")
	}
}

// TestBlogSearchPageEmptyState is the guidance a reader gets before typing: the shortcut, an
// example term, and no fabricated results.
//
// TestBlogSearchPageEmptyState 是读者输入之前得到的引导：快捷键、一个示例词，以及不编造结果。
func TestBlogSearchPageEmptyState(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &searchStub{MockShareService: new(mocks.MockShareService)}
	container := newSearchTestApp(stub)

	r := gin.New()
	registerBlogSearchRoutes(r, container)

	req := httptest.NewRequest(http.MethodGet, "/blog/search", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()

	for _, want := range []string{
		"输入关键词开始搜索",
		"⌘",
		"Ctrl",
		"根管治疗", // an example term from the vault's own vocabulary
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the empty state is missing %q", want)
		}
	}
}

// TestBlogSearchPageChipsLinkBackCorrectly pins the section chips' hrefs.
//
// The failure this guards is subtle and was real: the query was pre-escaped with url.QueryEscape
// *and then* placed in an href, where html/template escapes it again. The link still worked — a
// browser decodes %25E6 into the literal text "%E6" — so the chip silently searched for the
// percent signs instead of the words.
//
// TestBlogSearchPageChipsLinkBackCorrectly 钉住栏目筛选块的 href。
//
// 它守的失败很隐蔽而且真实存在过：查询先用 url.QueryEscape 预转义，*然后*放进 href，
// 而 html/template 又转义了一次。链接仍然能用——浏览器把 %25E6 解码成字面文字 "%E6"——
// 于是这枚芯片静默地去搜百分号，而不是那几个字。
func TestBlogSearchPageChipsLinkBackCorrectly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &searchStub{MockShareService: new(mocks.MockShareService)}
	container := newSearchTestApp(stub)

	r := gin.New()
	registerBlogSearchRoutes(r, container)

	req := httptest.NewRequest(http.MethodGet,
		"/blog/search?q=%E6%8B%94%E7%89%99&section=%E5%8F%A3%E8%85%94%E7%AC%94%E8%AE%B0", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	body := rec.Body.String()

	if strings.Contains(body, "%25") {
		t.Fatalf("the chip hrefs are double-escaped (%%25 present): %s",
			firstRunes(body[strings.Index(body, "search-chip"):], 400))
	}
	if !strings.Contains(body, "q=%e6%8b%94%e7%89%99") && !strings.Contains(body, "q=%E6%8B%94%E7%89%99") {
		t.Fatal("the chip hrefs do not carry the query")
	}
	// The active chip must be the requested section, not "全部".
	if !strings.Contains(body, `class="search-chip is-on"`) {
		t.Fatal("no chip is marked active")
	}
}

// TestBlogSearchPageEscapesAuthorText is the page-level XSS guard.
//
// The snippet is inserted as HTML because it carries <mark>; every other field is a plain string.
// A note title containing a script tag must therefore arrive escaped, and the escaping must happen
// in html/template rather than by hand.
//
// TestBlogSearchPageEscapesAuthorText 是页面级的 XSS 防线。
//
// 摘录因为携带 <mark> 而被当作 HTML 插入；其它字段都是普通字符串。因此一个含 script 标签的笔记
// 标题必须以转义形态抵达，且转义要由 html/template 完成而不是手工拼接。
func TestBlogSearchPageEscapesAuthorText(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &searchStub{
		MockShareService: new(mocks.MockShareService),
		result: &service.BlogSearchResult{
			Query: "x",
			Total: 1,
			Items: []*service.BlogSearchItem{{
				Slug:        "1.1-aaaaaaaaaa",
				Title:       `<script>alert("title")</script>`,
				SectionName: `<img src=x onerror=alert(1)>`,
				TargetURL:   "/blog/1.1-aaaaaaaaaa",
				SnippetHTML: "正文",
			}},
		},
	}
	container := newSearchTestApp(stub)

	r := gin.New()
	registerBlogSearchRoutes(r, container)

	req := httptest.NewRequest(http.MethodGet, "/blog/search?q=x", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	body := rec.Body.String()

	if strings.Contains(body, `<script>alert("title")</script>`) {
		t.Fatal("the note title was inserted as markup")
	}
	if strings.Contains(body, "<img src=x onerror=alert(1)>") {
		t.Fatal("the section name was inserted as markup")
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Fatal("expected the title to be escaped rather than dropped")
	}
}

// TestBlogSearchRoutesRequireBlogEnabled keeps the switch honest: with the blog off, the endpoint
// must not answer as if it were on.
//
// TestBlogSearchRoutesRequireBlogEnabled 让开关保持诚实：博客关闭时，端点不能像开着一样作答。
func TestBlogSearchRoutesRequireBlogEnabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &searchStub{MockShareService: new(mocks.MockShareService)}
	container := app.NewTestApp(&app.Services{ShareService: stub})
	off := false
	container.Config().Blog.Enabled = &off

	r := gin.New()
	registerBlogSearchRoutes(r, container)

	req := httptest.NewRequest(http.MethodGet, "/api/blog/search?q=x", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatalf("the endpoint answered 200 with the blog switched off: %q", firstRunes(rec.Body.String(), 120))
	}
	if stub.gotQuery != "" {
		t.Fatal("the service was queried even though the blog is off")
	}
}

// TestBlogSearchRoutesTolerateServiceWithoutSearch covers the deployment where the share service
// does not carry the capability: a clear 503 rather than a panic.
//
// TestBlogSearchRoutesTolerateServiceWithoutSearch 覆盖「分享服务不携带该能力」的部署：
// 明确的 503 而不是崩溃。
func TestBlogSearchRoutesTolerateServiceWithoutSearch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	container := newSearchTestApp(new(mocks.MockShareService))

	r := gin.New()
	registerBlogSearchRoutes(r, container)

	req := httptest.NewRequest(http.MethodGet, "/api/blog/search?q=x", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/blog/search?q=x", nil)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("page status %d, want 503", rec.Code)
	}
}

// TestSearchPageInlinesItsOwnStylesheet is the wiring guard for the one page in the site that
// still had a flash of unstyled content.
//
// The failure it pins was a pure wiring mistake with a visible cost: `.search-form`,
// `.search-chip`, `.search-hit*` and `.search-empty*` are all defined in blogSearchCSS, whose only
// delivery path was the panel script injecting a <style> element at runtime. So every visit to
// /blog/search painted one frame of a bare <ul> with blue underlined links before the cards
// appeared — and with JavaScript off, blocked, or blocked by CSP, that page never got styled at
// all. blogWrongBook.go and blog_graph_fragment.go already inlined their page CSS with the theme;
// search was the only one of the three new pages that forgot.
//
// The assertion is on the rendered HTML rather than on the Go expression because that is what the
// reader's browser actually receives: a future refactor may reach the same result another way, and
// this test should not care how.
//
// TestSearchPageInlinesItsOwnStylesheet 是「全站唯一还有 FOUC 的那一页」的接线守卫。
//
// 它钉住的失败是一次纯接线错误，代价却看得见：`.search-form`、`.search-chip`、`.search-hit*`
// 与 `.search-empty*` 全部定义在 blogSearchCSS 里，而它唯一的投递路径是浮窗脚本在运行时注入
// 一个 <style>。因此每次打开 /blog/search 都先画出一帧裸 <ul> 与蓝色下划线链接，卡片随后才
// 突然出现——而关掉 JavaScript、脚本被拦或被 CSP 挡住时，那一页永远没有样式。
// blogWrongBook.go 与 blog_graph_fragment.go 早就把页面 CSS 与主题一起内联了，搜索页是三个
// 新增页里唯一漏掉的那个。
//
// 断言落在渲染出的 HTML 上而不是 Go 表达式上，因为那才是读者浏览器真正收到的东西：
// 将来若有别的写法能达到同样结果，这条测试不该在意方式。
func TestSearchPageInlinesItsOwnStylesheet(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &searchStub{MockShareService: new(mocks.MockShareService)}
	container := newSearchTestApp(stub)

	r := gin.New()
	registerBlogSearchRoutes(r, container)

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/blog/search", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	body := rec.Body.String()

	// The rules must be inside the page's own <style>, i.e. present in the first paint. Their
	// presence anywhere in the body would not be enough: the script's copy arrives later.
	//
	// 这些规则必须在页面自己的 <style> 里，也就是首屏就在；只出现在 body 的某处不够——
	// 脚本那一份是后来才到的。
	styleAt := strings.Index(body, "<style>")
	styleEnd := strings.Index(body, "</style>")
	if styleAt < 0 || styleEnd < styleAt {
		t.Fatal("the page has no inlined <style> block")
	}
	inlined := body[styleAt:styleEnd]
	for _, sel := range []string{".search-hit-link", ".search-form", ".search-chip", ".search-empty"} {
		if !strings.Contains(inlined, sel) {
			t.Errorf("the inlined stylesheet is missing %s; the page will paint one unstyled frame", sel)
		}
	}

	// And the script must not be asked for under the process-start token: search.js carries a
	// hand-bumped one precisely so its year-long immutable cache survives restarts.
	//
	// 且脚本不能用进程启动时刻那个令牌请求：search.js 携带手工递增的令牌，正是为了让那一年
	// 的 immutable 缓存活过重启。
	if !strings.Contains(body, "/blog/search.js?v="+blogSearchAssetVer) {
		t.Errorf("the page does not request /blog/search.js?v=%s", blogSearchAssetVer)
	}
}

// TestSearchStylesheetKeepsTheThemeSemantics pins the three colour decisions in blogSearchCSS that
// a later edit is most likely to undo, because each one looks locally reasonable:
//
//  1. the scrim is mixed from --foreground, never from black. A black veil at 34% over #1a1a1a is
//     about #111 — indistinguishable from the page, so a night reader sees the panel floating on
//     the text with no scrim at all;
//  2. <mark> is the theme's one warm yellow, in all three dark tracks. A single `html.dark` rule
//     would leave every reader who follows the OS in the light-mode highlight;
//  3. no literal palette. The variables are what make day/night switching free.
//
// TestSearchStylesheetKeepsTheThemeSemantics 钉住 blogSearchCSS 里三个最容易被后续修改推翻的
// 颜色决定，因为每一个单看都很合理：
//
//  1. 遮罩由 --foreground 混合，绝不用黑色。#000 34% 叠在 #1a1a1a 上约等于 #111——与页面
//     底色不可分，夜间读者看到的是浮窗直接浮在正文上，根本没有遮罩；
//  2. <mark> 是主题那唯一一支暖黄，且三条暗色路径都要写。只写 `html.dark` 会让每个「跟随
//     系统」的读者停在亮色高亮上；
//  3. 不写死调色板。变量正是日夜切换免费的原因。
func TestSearchStylesheetKeepsTheThemeSemantics(t *testing.T) {
	css := blogSearchCSS

	// 1. The scrim.
	if strings.Contains(css, "#000") {
		t.Error("blogSearchCSS hard-codes a black scrim; it must mix from var(--foreground)")
	}
	if !strings.Contains(css, ".sp-veil{position:absolute;inset:0;background:color-mix(in srgb,var(--foreground) 34%,transparent)") {
		t.Error("the Spotlight scrim is not color-mix(in srgb,var(--foreground) 34%,transparent)")
	}

	// 2. <mark>, in all three tracks.
	if !strings.Contains(css, ".search-hit-snip mark,.sp-hit-snip mark{") {
		t.Error("the highlight rule does not cover both the page and the panel")
	}
	if strings.Contains(css, ".search-panel") {
		t.Error("blogSearchCSS still carries the dead .search-panel selector")
	}
	for track, want := range map[string]string{
		"html.dark":                         "html.dark .search-hit-snip mark",
		"html.light":                        "html.light .search-hit-snip mark",
		"@media(prefers-color-scheme:dark)": "html:not(.light) .search-hit-snip mark",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("the %s track of the <mark> override is missing (%q)", track, want)
		}
	}
	if !strings.Contains(css, "#f5d76e") {
		t.Error("the highlight does not reuse the theme's warm yellow")
	}

	// 3. Component language, not a parallel one.
	for _, want := range []string{
		"border-radius:1rem",    // the card scale, not the 8px control scale
		"border-radius:1.15rem", // the floating-panel scale, shared with .graph-panel / .ask-panel
		"background:var(--card)",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("blogSearchCSS is missing %q", want)
		}
	}
	// The fourth glass recipe and the one-off 14px radius are gone.
	if strings.Contains(css, "backdrop-filter:blur(18px)") {
		t.Error("the panel still carries its own backdrop-filter; .ask-panel and .graph-panel have none")
	}
	if strings.Contains(css, "border-radius:14px") {
		t.Error("the panel still uses 14px, which is on no step of the radius scale")
	}
	// The selected chip is a tint, not a solid block.
	if strings.Contains(css, ".search-chip.is-on{background:var(--primary)") {
		t.Error("the selected chip is still a solid fill; every other 'selected' in the theme is a tint")
	}
}

// TestSearchAssetsHaveNoBackticks guards the mistake this package has made four times: a backtick
// inside a Go raw string truncates the constant, and the compiler reports it as an unrelated syntax
// error far from the real line. blog_search_assets.go splices its stylesheet into a JavaScript
// template literal, so the temptation to write one is real.
//
// TestSearchAssetsHaveNoBackticks 守住这个包已经犯过四次的错误：Go 原始字符串里的一个反引号会
// 截断常量，而编译器会在离真正那一行很远的地方报一个不相干的语法错误。
// blog_search_assets.go 要把样式表拼进一个 JavaScript 模板字面量，因此写下反引号的诱惑是真实的。
func TestSearchAssetsHaveNoBackticks(t *testing.T) {
	for name, src := range map[string]string{
		"blogSearchCSS":        blogSearchCSS,
		"blogSearchScriptHead": blogSearchScriptHead,
		"blogSearchScriptTail": blogSearchScriptTail,
	} {
		if strings.Contains(src, "`") {
			t.Errorf("%s contains a backtick", name)
		}
	}
}

// TestSearchAssetVerIsTheSingleSourceOfTruth is the guard for the cache hazard this constant was
// created to close: three templates used to pin `?v=s1` by hand, so bumping blogSearchAssetVer
// would have left every one of them pointing at a year-long immutable cache for the old bytes.
//
// It checks the two halves that must agree — the templates must render the token through the
// `searchAssetVer` function, and the handler must hand out the long cache for exactly that token —
// and then proves the wiring by rendering a page and reading the URL back out of it.
//
// TestSearchAssetVerIsTheSingleSourceOfTruth 是这个常量为关闭缓存隐患而设的守卫：
// 三个模板曾各自手写 `?v=s1`，于是递增 blogSearchAssetVer 会把它们全部留在旧字节的一年缓存上。
//
// 它检查必须一致的两半——模板必须通过 `searchAssetVer` 函数渲染令牌，处理器必须只为该令牌
// 发放长缓存——然后通过渲染一个页面并把 URL 读回来，证明这条线真的接通了。
func TestSearchAssetVerIsTheSingleSourceOfTruth(t *testing.T) {
	// Half one: no template may pin the token by hand any more.
	//
	// The check matches the *shape* of a hand-pinned version, not one particular literal. Matching
	// `?v=s1` is what made the old guard go stale the moment the constant moved: it kept passing
	// while a hand-written `?v=s2` would have sailed straight through. Whatever follows `?v=` must
	// be the template action.
	//
	// 第一半：任何模板都不许再手写令牌。
	//
	// 这里匹配的是「手写版本号」这个形态，而不是某一个字面量。匹配 `?v=s1` 正是旧守卫在常量一动
	// 之后就失效的原因：它会继续通过，而手写的 `?v=s2` 会一路溜过去。`?v=` 后面必须是模板动作。
	pinned := regexp.MustCompile(`search\.js\?v=([^"'\s>]*)`)
	for name, src := range map[string]string{
		"bloghead":       blogChromePartials,
		"blogPostTmpl":   blogPostTmpl.Tree.Root.String(),
		"blogPageTmpl":   blogPageTmpl.Tree.Root.String(),
		"blogSearchPage": blogSearchPageTmpl.Tree.Root.String(),
	} {
		if !strings.Contains(src, "search.js?v=") {
			t.Errorf("%s does not load the search script at all", name)
			continue
		}
		for _, m := range pinned.FindAllStringSubmatch(src, -1) {
			if !strings.HasPrefix(m[1], "{{") {
				t.Errorf("%s pins search.js?v=%s by hand; it must go through searchAssetVer", name, m[1])
			}
		}
	}

	// Half two: the handler's idea of "current" is the same constant the templates render.
	//
	// 第二半：处理器认为的「当前」与模板渲染的是同一个常量。
	if got := blogSearchAssetCacheControl(blogSearchAssetVer); got != blogAssetCacheControl {
		t.Errorf("current token got Cache-Control %q, want %q", got, blogAssetCacheControl)
	}
	if got := blogSearchAssetCacheControl(blogSearchAssetVer + "x"); got != "no-cache" {
		t.Errorf("a near-miss token got Cache-Control %q, want no-cache", got)
	}

	// And the wiring, proved by rendering: the URL in the page carries this process's token, so a
	// bump of the constant really does change what every reader requests.
	//
	// 以及接线本身，用渲染来证明：页面里的 URL 带着本进程的令牌，因此递增常量确实会改变
	// 每个读者请求的地址。
	gin.SetMode(gin.TestMode)
	stub := &searchStub{MockShareService: new(mocks.MockShareService)}
	container := newSearchTestApp(stub)
	r := gin.New()
	registerBlogSearchRoutes(r, container)

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/blog/search", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	want := "/blog/search.js?v=" + blogSearchAssetVer
	if !strings.Contains(rec.Body.String(), want) {
		t.Errorf("the rendered page does not request %q", want)
	}
}

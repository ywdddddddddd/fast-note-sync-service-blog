package routers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	"github.com/haierkeys/fast-note-sync-service/internal/service/mocks"
)

// changelogStub provides the nav/home data the changelog page needs.
type changelogStub struct {
	*mocks.MockShareService
}

func (s *changelogStub) GetBlogHome(context.Context, int64, string, bool, int) (*dto.BlogHomeDTO, error) {
	return &dto.BlogHomeDTO{
		Nav: &dto.BlogNavDTO{
			Pages: []dto.BlogNavPageDTO{{Alias: "about", Title: "关于", URL: "/blog/about"}},
			Tree:  []dto.BlogNavNode{{Name: "口腔笔记", Count: 12, Slug: "1.1-aaaaaaaaaa"}},
		},
		Sections: []*dto.BlogSectionDTO{{Name: "口腔笔记", Slug: "口腔笔记", Count: 12}},
	}, nil
}

func newChangelogTestApp(svc service.ShareService) *app.App {
	container := app.NewTestApp(&app.Services{ShareService: svc})
	on := true
	container.Config().Blog.Enabled = &on
	container.Config().AI.Enabled = &on
	return container
}

func TestBlogChangelogPageRenders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service.InvalidateBlogCaches(1)
	stub := &changelogStub{MockShareService: new(mocks.MockShareService)}
	container := newChangelogTestApp(stub)

	r := gin.New()
	registerBlogChangelogRoutes(r, container, stub)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, "/blog/changelog", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s /blog/changelog: status %d, body %q", method, rec.Code, firstRunes(rec.Body.String(), 200))
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Fatalf("%s: Content-Type %q", method, ct)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/blog/changelog", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	body := rec.Body.String()

	for _, want := range []string{
		"更新记录",
		"2026-10-19",
		"2026-12-31",
		"31 条",
		"记一下这个站从 2026 年 10 月开始改过什么。",
		"始于",
		"最近更新",
		`data-filter="all"`,
		`data-filter="site"`,
		`data-filter="quiz"`,
		`data-filter="ai"`,
		`data-filter="fix"`,
		"只看大改动",
		"倒序 ↓",
		`id="timeline-root"`,
		`/blog/changelog.js?v=` + blogChangelogAssetVer,
		`class="topbar"`,
		`class="footer`,
		`.tl-item`,
		`.toolbar`,
		`.fpill`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("changelog page is missing %q", want)
		}
	}

	for _, bad := range []string{
		"Git 提交 157 次",
		"343,826",
		"代码还没提交",
		"待提交",
		"预览更新弹窗",
		`id="theme-toggle"`,
	} {
		if strings.Contains(body, bad) {
			t.Errorf("changelog page must not contain %q", bad)
		}
	}
	if n := strings.Count(body, `id="fns-theme"`); n != 1 {
		t.Errorf("changelog page has %d theme buttons, want exactly 1 (from blogtopbar)", n)
	}

	// Extract the embedded ENTRIES JSON and confirm all 31 entries survived intact.
	const marker = "var ENTRIES = "
	start := strings.Index(body, marker)
	if start < 0 {
		t.Fatal("changelog page does not embed var ENTRIES")
	}
	start += len(marker)
	end := strings.Index(body[start:], ";\n")
	if end < 0 {
		t.Fatal("could not find end of embedded ENTRIES JSON")
	}
	var got []blogChangelogEntry
	if err := json.Unmarshal([]byte(body[start:start+end]), &got); err != nil {
		t.Fatalf("embedded ENTRIES is not valid JSON: %v", err)
	}
	if len(got) != 31 {
		t.Fatalf("embedded ENTRIES has %d entries, want 31", len(got))
	}
	if !reflect.DeepEqual(got, blogChangelogEntries) {
		t.Errorf("embedded ENTRIES differs from blogChangelogEntries")
	}
}

func TestBlogChangelogScriptServesAndCaches(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service.InvalidateBlogCaches(1)
	stub := &changelogStub{MockShareService: new(mocks.MockShareService)}
	container := newChangelogTestApp(stub)

	r := gin.New()
	registerBlogChangelogRoutes(r, container, stub)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, "/blog/changelog.js?v="+blogChangelogAssetVer, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s /blog/changelog.js: status %d", method, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/javascript") {
			t.Fatalf("%s: Content-Type %q", method, ct)
		}
		if got := rec.Header().Get("Cache-Control"); got != blogAssetCacheControl {
			t.Fatalf("%s: Cache-Control %q, want %q", method, got, blogAssetCacheControl)
		}
	}

	for _, v := range []string{"", "?v=c0", "?v=old", "?v=" + blogChangelogAssetVer + "x"} {
		req := httptest.NewRequest(http.MethodGet, "/blog/changelog.js"+v, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("%q: Cache-Control %q, want no-cache", v, got)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/blog/changelog.js?v="+blogChangelogAssetVer, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	body := rec.Body.String()

	for _, want := range []string{
		"最近有更新",
		"2026-12-31",
		"顶栏飘雪旁新增 2027 跨年烟花彩蛋（开启自动切黑夜）",
		"服务端与 Obsidian 插件跟进上游 3.7.2 / 2.5.3，修补多处双端同步细节",
		"3 天内",
		"知道了",
		"查看完整记录",
		"/blog/changelog",
		"ywd_changelog_seen_",
		"fns-chg-style",
		"aria-modal",
		"Escape",
		"sessionStorage",
		"Date.now() + 8 * 3600000",
		"86400000",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("popup script is missing %q", want)
		}
	}
	for _, bad := range []string{
		"切换亮 / 暗",
		"仅在 3 天内",
		"chg-hint",
		"__CHANGELOG_",
	} {
		if strings.Contains(body, bad) {
			t.Errorf("popup script must not contain %q", bad)
		}
	}
}

func TestBlogChangelogRoutesRequireBlogEnabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &changelogStub{MockShareService: new(mocks.MockShareService)}
	container := app.NewTestApp(&app.Services{ShareService: stub})
	off := false
	container.Config().Blog.Enabled = &off

	r := gin.New()
	registerBlogChangelogRoutes(r, container, stub)

	for _, path := range []string{"/blog/changelog", "/blog/changelog.js"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			t.Errorf("%s answered 200 with the blog switched off", path)
		}
	}
}

func TestBlogChangelogAssetVerSingleSourceOfTruth(t *testing.T) {
	pinned := regexp.MustCompile(`changelog\.js\?v=([^"'\s>]*)`)
	for name, src := range map[string]string{
		"bloghead":     blogChromePartials,
		"blogPostTmpl": blogPostTmpl.Tree.Root.String(),
		"blogPageTmpl": blogPageTmpl.Tree.Root.String(),
	} {
		if !strings.Contains(src, "changelog.js?v=") {
			t.Errorf("%s does not load changelog.js", name)
			continue
		}
		for _, m := range pinned.FindAllStringSubmatch(src, -1) {
			if !strings.HasPrefix(m[1], "{{") {
				t.Errorf("%s pins changelog.js?v=%s by hand; it must go through changelogAssetVer", name, m[1])
			}
		}
	}

	if got := blogChangelogAssetCacheControl(blogChangelogAssetVer); got != blogAssetCacheControl {
		t.Errorf("current token got Cache-Control %q, want %q", got, blogAssetCacheControl)
	}
	if got := blogChangelogAssetCacheControl(blogChangelogAssetVer + "x"); got != "no-cache" {
		t.Errorf("near-miss token got Cache-Control %q, want no-cache", got)
	}

	// Navigation entries: dropdown, mobile menu and footer all carry 更新记录.
	if n := strings.Count(blogChromePartials, `<a href="/blog/changelog">更新记录</a>`); n < 3 {
		t.Errorf("blogChromePartials has %d 更新记录 links, want at least 3", n)
	}
}

func TestBlogChangelogCSSParityAndBalance(t *testing.T) {
	checkBalance := func(name, css string) {
		t.Helper()
		noStrings := cssStringRe.ReplaceAllString(stripCSSCommentsForTest(css), `"s"`)
		depth := 0
		for i := 0; i < len(noStrings); i++ {
			switch noStrings[i] {
			case '{':
				depth++
			case '}':
				depth--
				if depth < 0 {
					t.Fatalf("%s: closing brace without opening at byte %d", name, i)
				}
			}
		}
		if depth != 0 {
			t.Fatalf("%s: %d blocks left open", name, depth)
		}
	}

	checkParity := func(name, css string, vars []string) {
		t.Helper()
		tracks := []struct{ label, sel string }{
			{"root", ":root"},
			{"dark", "html.dark"},
			{"light", "html.light"},
			{"system", "html:not(.light)"},
		}
		got := map[string]map[string]string{}
		for _, tr := range tracks {
			body, ok := cssRuleBody(css, tr.sel)
			if !ok {
				t.Fatalf("%s: missing %s track (%s{...})", name, tr.label, tr.sel)
			}
			got[tr.label] = map[string]string{}
			for _, v := range vars {
				val := cssVarValue(body, v)
				if val == "" {
					t.Errorf("%s: %s track missing %s", name, tr.label, v)
					continue
				}
				got[tr.label][v] = val
			}
		}
		for _, v := range vars {
			light := got["root"][v]
			dark := got["dark"][v]
			if light != "" && light == dark {
				t.Errorf("%s: %s is identical in light and dark (%q)", name, v, light)
			}
			if got["light"][v] != light {
				t.Errorf("%s: html.light %s = %q, want :root %q", name, v, got["light"][v], light)
			}
			if got["system"][v] != dark {
				t.Errorf("%s: html:not(.light) %s = %q, want html.dark %q", name, v, got["system"][v], dark)
			}
		}
	}

	checkBalance("blogChangelogPageCSS", blogChangelogPageCSS)
	checkParity("blogChangelogPageCSS", blogChangelogPageCSS, []string{"--cl-border-soft"})
	for _, tok := range []string{
		"var(--foreground)", "var(--card)", "var(--muted)", "var(--muted-foreground)",
		"var(--border)", "var(--primary)", "var(--primary-foreground)", "var(--accent)",
		"var(--gsec-0)", "var(--gsec-1)", "var(--gsec-2)", "var(--gsec-3)", "var(--shadow-sm)",
	} {
		if !strings.Contains(blogChangelogPageCSS, tok) {
			t.Errorf("blogChangelogPageCSS does not reuse main-site token %s", tok)
		}
	}

	checkBalance("blogChangelogPopupCSS", blogChangelogPopupCSS)
	checkParity("blogChangelogPopupCSS", blogChangelogPopupCSS, []string{"--chg-border-soft", "--chg-dot-ring"})
	for _, tok := range []string{
		"var(--card)", "var(--foreground)", "var(--muted)", "var(--muted-foreground)",
		"var(--border)", "var(--primary)", "var(--primary-foreground)", "var(--gsec-1)", "var(--shadow-md)",
	} {
		if !strings.Contains(blogChangelogPopupCSS, tok) {
			t.Errorf("blogChangelogPopupCSS does not reuse main-site token %s", tok)
		}
	}
	if strings.Contains(blogChangelogPopupCSS, ".chg-hint") {
		t.Error("blogChangelogPopupCSS must not contain .chg-hint")
	}
	if strings.Contains(blogChangelogPopupCSS, "align-items:flex-end") {
		t.Error("blogChangelogPopupCSS must not contain align-items:flex-end")
	}
	mobileStart := strings.Index(blogChangelogPopupCSS, "@media (max-width:560px){")
	if mobileStart < 0 {
		t.Fatal("blogChangelogPopupCSS is missing @media (max-width:560px)")
	}
	mobileBlock := blogChangelogPopupCSS[mobileStart:]
	if !strings.Contains(mobileBlock, ".chg-scrim{align-items:center;") {
		t.Errorf("blogChangelogPopupCSS mobile rule must center .chg-scrim, got: %s", mobileBlock)
	}
}

func TestBlogChangelogDayDiffBoundaries(t *testing.T) {
	latest, err := time.Parse("2006-01-02", blogChangelogLatestDate)
	if err != nil {
		t.Fatalf("parse latest date: %v", err)
	}
	cases := []struct {
		offset int
		show   bool
	}{
		{-1, false},
		{0, true},
		{1, true},
		{3, true},
		{4, false},
	}
	for _, tc := range cases {
		today := latest.AddDate(0, 0, tc.offset).Format("2006-01-02")
		diff, ok := blogChangelogDayDiff(today, blogChangelogLatestDate)
		if !ok {
			t.Fatalf("blogChangelogDayDiff(%q, %q) not ok", today, blogChangelogLatestDate)
		}
		if diff != tc.offset {
			t.Errorf("offset %d: diff = %d, want %d", tc.offset, diff, tc.offset)
		}
		if got := blogChangelogPopupActive(diff); got != tc.show {
			t.Errorf("offset %d: active = %v, want %v", tc.offset, got, tc.show)
		}
	}
	if _, ok := blogChangelogDayDiff("bad", blogChangelogLatestDate); ok {
		t.Error("invalid date should not be ok")
	}
}

func TestBlogChangelogEntriesIntegrity(t *testing.T) {
	if len(blogChangelogEntries) != 31 {
		t.Fatalf("len(blogChangelogEntries) = %d, want 31", len(blogChangelogEntries))
	}
	if len(blogChangelogPopupItems) != 4 {
		t.Fatalf("len(blogChangelogPopupItems) = %d, want 4", len(blogChangelogPopupItems))
	}
	if blogChangelogEntries[0].Date != blogChangelogFirstDate {
		t.Errorf("first entry date = %q, want %q", blogChangelogEntries[0].Date, blogChangelogFirstDate)
	}
	if blogChangelogEntries[len(blogChangelogEntries)-1].Date != blogChangelogLatestDate {
		t.Errorf("last entry date = %q, want %q", blogChangelogEntries[len(blogChangelogEntries)-1].Date, blogChangelogLatestDate)
	}
	validTags := map[string]bool{"site": true, "quiz": true, "ai": true, "fix": true}
	for i, e := range blogChangelogEntries {
		if !strings.HasPrefix(e.Date, e.Month+"-") {
			t.Errorf("entry %d: date %q does not match month %q", i, e.Date, e.Month)
		}
		if i > 0 && e.Date <= blogChangelogEntries[i-1].Date {
			t.Errorf("entry %d: date %q is not after %q", i, e.Date, blogChangelogEntries[i-1].Date)
		}
		if strings.ContainsAny(e.Text, "!！") {
			t.Errorf("entry %d contains an exclamation mark: %q", i, e.Text)
		}
		for _, tag := range e.Tags {
			if !validTags[tag] {
				t.Errorf("entry %d has unknown tag %q", i, tag)
			}
		}
	}
	for _, bad := range []string{"Git 提交 157 次", "343,826", "代码还没提交", "待提交"} {
		for i, e := range blogChangelogEntries {
			if strings.Contains(e.Text, bad) {
				t.Errorf("entry %d contains forbidden text %q", i, bad)
			}
		}
	}
}

func TestBlogChangelogPopupPausedFlag(t *testing.T) {
	if blogChangelogAssetVer != "c7" {
		t.Errorf("blogChangelogAssetVer = %q, want c7", blogChangelogAssetVer)
	}
	if blogChangelogPopupPaused {
		t.Fatal("blogChangelogPopupPaused = true, want false")
	}
	src := blogChangelogPopupScript()
	for _, want := range []string{
		"var PAUSED = false;",
		"if (PAUSED) return;",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("popup script is missing %q", want)
		}
	}
	if strings.Contains(src, "__CHANGELOG_") {
		t.Error("popup script still contains unresolved __CHANGELOG_ placeholder")
	}

	orig := blogChangelogPopupPaused
	defer func() { blogChangelogPopupPaused = orig }()
	blogChangelogPopupPaused = true
	if got := blogChangelogPopupScript(); !strings.Contains(got, "var PAUSED = true;") {
		t.Error("popup script should emit var PAUSED = true; when paused is true")
	}
}

func TestBlogChangelogPopupPollsForInkOverlay(t *testing.T) {
	src := blogChangelogPopupScript()
	for _, want := range []string{
		"POLL_MS = 200",
		"POLL_MAX = 30",
		"function hasInkOverlay",
		".fns-ink",
		"function hasOpenModal",
		"function waitForInk",
		"window.setTimeout(waitForInk, POLL_MS)",
		"window.setTimeout(tryShow, POLL_MS)",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("popup script is missing %q", want)
		}
	}
}

func TestBlogChangelogButtonsInheritFont(t *testing.T) {
	for _, tc := range []struct{ name, css, sel string }{
		{"page .fpill", blogChangelogPageCSS, ".fpill"},
		{"page .tb-btn", blogChangelogPageCSS, ".tb-btn"},
		{"page empty-state button", blogChangelogPageCSS, ".cl-wrap .empty-state button"},
		{"popup .chg-btn", blogChangelogPopupCSS, ".chg-btn"},
		{"popup .chg-x", blogChangelogPopupCSS, ".chg-x"},
	} {
		body, ok := cssRuleBody(tc.css, tc.sel)
		if !ok {
			t.Errorf("%s: rule not found", tc.name)
			continue
		}
		if !strings.Contains(body, "font-family:inherit") && !strings.Contains(body, "font-family:var(--font-sans)") {
			t.Errorf("%s does not inherit font-family: %s", tc.name, body)
		}
	}
	card, ok := cssRuleBody(blogChangelogPopupCSS, ".chg-card")
	if !ok {
		t.Error("popup .chg-card rule not found")
	} else if !strings.Contains(card, "font-family:var(--font-sans)") {
		t.Errorf("popup .chg-card does not fallback to var(--font-sans): %s", card)
	}
}

func TestBlogChangelogScriptsCompileAndSafe(t *testing.T) {
	scripts := []struct {
		name string
		src  string
	}{
		{"blogChangelogPageJS", blogChangelogPageJS},
		{"blogChangelogPopupJS", blogChangelogPopupScript()},
	}
	node, nodeErr := exec.LookPath("node")
	for _, sc := range scripts {
		if strings.TrimSpace(sc.src) == "" {
			t.Errorf("%s is empty", sc.name)
			continue
		}
		if strings.Contains(sc.src, "`") {
			t.Errorf("%s contains a backtick", sc.name)
		}
		if strings.Contains(sc.src, "innerHTML") {
			t.Errorf("%s must not use innerHTML", sc.name)
		}
		lower := strings.ToLower(sc.src)
		for _, tag := range []string{"</script", "</style"} {
			if strings.Contains(lower, tag) {
				t.Errorf("%s contains literal %q", sc.name, tag)
			}
		}
		if nodeErr == nil {
			cmd := exec.Command(node, "-e", "new (require('vm').Script)(require('fs').readFileSync(0,'utf8'))")
			cmd.Stdin = strings.NewReader(sc.src)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s does not compile as JavaScript: %v\n%s", sc.name, err, out)
			}
			continue
		}
		if !jsBracesBalanced(sc.src) {
			t.Errorf("%s has unbalanced braces/parens (node unavailable)", sc.name)
		}
	}
}

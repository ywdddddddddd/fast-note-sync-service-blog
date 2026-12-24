package routers

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/service/mocks"
)

func TestBlogSnowScriptServesAndCaches(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &changelogStub{MockShareService: new(mocks.MockShareService)}
	container := newChangelogTestApp(stub)

	r := gin.New()
	registerBlogSnowRoutes(r, container)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, "/blog/snow.js?v="+blogSnowAssetVer, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s /blog/snow.js: status %d", method, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/javascript") {
			t.Fatalf("%s: Content-Type %q", method, ct)
		}
		if got := rec.Header().Get("Cache-Control"); got != blogAssetCacheControl {
			t.Fatalf("%s: Cache-Control %q, want %q", method, got, blogAssetCacheControl)
		}
	}

	for _, v := range []string{"", "?v=c0", "?v=old", "?v=" + blogSnowAssetVer + "x"} {
		req := httptest.NewRequest(http.MethodGet, "/blog/snow.js"+v, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("%q: Cache-Control %q, want no-cache", v, got)
		}
	}

	if got := blogSnowAssetCacheControl(blogSnowAssetVer); got != blogAssetCacheControl {
		t.Errorf("current token got Cache-Control %q, want %q", got, blogAssetCacheControl)
	}
	if got := blogSnowAssetCacheControl(blogSnowAssetVer + "x"); got != "no-cache" {
		t.Errorf("near-miss token got Cache-Control %q, want no-cache", got)
	}
}

func TestBlogSnowRoutesRequireBlogEnabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &changelogStub{MockShareService: new(mocks.MockShareService)}
	container := app.NewTestApp(&app.Services{ShareService: stub})
	off := false
	container.Config().Blog.Enabled = &off

	r := gin.New()
	registerBlogSnowRoutes(r, container)

	req := httptest.NewRequest(http.MethodGet, "/blog/snow.js", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Errorf("/blog/snow.js answered 200 with the blog switched off")
	}
}

func TestBlogSnowBtnPartial(t *testing.T) {
	for _, want := range []string{
		`id="fns-snow"`,
		`class="snow-btn"`,
		`data-snow="off"`,
		`aria-pressed="false"`,
		`aria-label="切换全站飘雪"`,
		`title="飘雪主题：关"`,
		`<svg`,
		`</svg>`,
		`</button>`,
	} {
		if !strings.Contains(blogSnowBtnPartial, want) {
			t.Errorf("blogSnowBtnPartial is missing %q", want)
		}
	}
	for _, r := range blogSnowBtnPartial {
		if r >= 0x1F000 || (r >= 0x2600 && r <= 0x27BF) || unicode.Is(unicode.So, r) {
			t.Errorf("blogSnowBtnPartial contains emoji/symbol rune %U", r)
		}
	}
}

func TestBlogSnowScriptContractAndSafe(t *testing.T) {
	for _, want := range []string{
		"fns:theme",
		"visibilitychange",
		"prefers-reduced-motion",
		"fns:snow",
		"#dbeafe",
		"#7c98b6",
		"/blog/christmas",
		"fns-snow-canvas",
		"is-burst",
		"requestAnimationFrame",
	} {
		if !strings.Contains(blogSnowScript, want) {
			t.Errorf("blogSnowScript is missing %q", want)
		}
	}
	if strings.Contains(blogSnowScript, "`") {
		t.Error("blogSnowScript contains a backtick")
	}
	if strings.Contains(blogSnowScript, "innerHTML") {
		t.Error("blogSnowScript must not use innerHTML")
	}
	lower := strings.ToLower(blogSnowScript)
	for _, tag := range []string{"</script", "</style"} {
		if strings.Contains(lower, tag) {
			t.Errorf("blogSnowScript contains literal %q", tag)
		}
	}
}

func TestBlogSnowScriptNodeCheck(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH; skipping the syntax check of blogSnowScript")
	}
	file := t.TempDir() + "/snow.js"
	if err := os.WriteFile(file, []byte(blogSnowScript), 0o600); err != nil {
		t.Fatalf("write temp script: %v", err)
	}
	if out, err := exec.Command(node, "--check", file).CombinedOutput(); err != nil {
		t.Fatalf("blogSnowScript fails node --check: %v\n%s", err, out)
	}
}

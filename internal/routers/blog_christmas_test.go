package routers

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
)

func newChristmasTestApp(enabled bool) *app.App {
	container := app.NewTestApp(&app.Services{})
	container.Config().Blog.Enabled = &enabled
	return container
}

func TestBlogChristmasPageAndAssetsRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	container := newChristmasTestApp(true)

	r := gin.New()
	registerBlogChristmasRoutes(r, container)

	// 贺卡主页面：GET/HEAD 均返回原样 HTML 与 300 秒缓存。
	for _, path := range []string{"/blog/christmas", "/blog/christmas/"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			req := httptest.NewRequest(method, path, nil)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s: status %d, want 200", method, path, rec.Code)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
				t.Fatalf("%s %s: Content-Type %q, want text/html", method, path, ct)
			}
			if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=300" {
				t.Fatalf("%s %s: Cache-Control %q, want public, max-age=300", method, path, cc)
			}
			if method == http.MethodGet {
				if rec.Body.Len() != len(christmasCardHTML) {
					t.Fatalf("%s %s: body length %d, want %d", method, path, rec.Body.Len(), len(christmasCardHTML))
				}
				if !bytes.Equal(rec.Body.Bytes(), christmasCardHTML) {
					t.Fatalf("%s %s: body bytes differ from christmasCardHTML", method, path)
				}
			}
		}
	}

	// 验证原样保留关键能力：URL Hash 自定义、历史替换与自定义/分享面板。
	for _, want := range []string{
		"encodeHash",
		"history.replaceState",
		`data-sheet="custom"`,
		`data-sheet="share"`,
	} {
		if !bytes.Contains(christmasCardHTML, []byte(want)) {
			t.Errorf("christmasCardHTML is missing %q", want)
		}
	}

	// 分享图：GET/HEAD 均返回原样 JPEG 与 86400 秒缓存。
	for _, path := range []string{"/blog/christmas/og-image.jpg", "/blog/og-image.jpg"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			req := httptest.NewRequest(method, path, nil)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s: status %d, want 200", method, path, rec.Code)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "image/jpeg") {
				t.Fatalf("%s %s: Content-Type %q, want image/jpeg", method, path, ct)
			}
			if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=86400" {
				t.Fatalf("%s %s: Cache-Control %q, want public, max-age=86400", method, path, cc)
			}
			if method == http.MethodGet {
				if rec.Body.Len() != len(christmasCardOG) {
					t.Fatalf("%s %s: body length %d, want %d", method, path, rec.Body.Len(), len(christmasCardOG))
				}
				if !bytes.Equal(rec.Body.Bytes(), christmasCardOG) {
					t.Fatalf("%s %s: body bytes differ from christmasCardOG", method, path)
				}
			}
		}
	}

	// 弹窗脚本：带当前版本号返回 immutable 缓存，不带版本号返回 no-cache。
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, "/blog/christmas-popup.js?v="+blogChristmasAssetVer, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s /blog/christmas-popup.js?v=%s: status %d, want 200", method, blogChristmasAssetVer, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/javascript") {
			t.Fatalf("%s: Content-Type %q, want application/javascript", method, ct)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != blogAssetCacheControl {
			t.Fatalf("%s: Cache-Control %q, want %q", method, cc, blogAssetCacheControl)
		}
	}

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, "/blog/christmas-popup.js", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s /blog/christmas-popup.js: status %d, want 200", method, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Fatalf("%s: Cache-Control %q, want no-cache", method, cc)
		}
	}
}

func TestBlogChristmasRoutesRequireBlogEnabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	container := newChristmasTestApp(false)

	r := gin.New()
	registerBlogChristmasRoutes(r, container)

	for _, path := range []string{
		"/blog/christmas",
		"/blog/christmas/",
		"/blog/christmas/og-image.jpg",
		"/blog/og-image.jpg",
		"/blog/christmas-popup.js",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			t.Errorf("%s answered 200 with the blog switched off", path)
		}
	}
}

func TestBlogChristmasPopupCSSAndScript(t *testing.T) {
	if !strings.Contains(blogChristmasPopupCSS, "align-items:center") {
		t.Error("blogChristmasPopupCSS must use align-items:center")
	}
	if strings.Contains(blogChristmasPopupCSS, "align-items:flex-end") {
		t.Error("blogChristmasPopupCSS must not contain align-items:flex-end")
	}
	for _, tok := range []string{
		"var(--card)",
		"var(--foreground)",
		"var(--muted)",
		"var(--muted-foreground)",
		"var(--border)",
		"var(--font-sans)",
		"var(--shadow-md)",
		"var(--primary)",
		"var(--primary-foreground)",
		"var(--gsec-1)",
		"aspect-ratio:16/9",
		"object-fit:cover",
		"max-width:440px",
		"prefers-reduced-motion:reduce",
	} {
		if !strings.Contains(blogChristmasPopupCSS, tok) {
			t.Errorf("blogChristmasPopupCSS is missing %q", tok)
		}
	}

	src := blogChristmasPopupScript()
	for _, want := range []string{
		"if (!ENABLED) return;",
		"ywd_christmas_seen_2026",
		"/blog/christmas",
		"/blog/quiz",
		"/blog/christmas/og-image.jpg",
		"拆开 3D 贺卡",
		"先逛逛",
		"×",
		"Escape",
		".fns-ink",
		`[aria-modal="true"]`,
		"POLL_MS = 200",
		"POLL_MAX = 30",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("blogChristmasPopupScript is missing %q", want)
		}
	}
	if strings.Contains(src, "__CHRISTMAS_") {
		t.Error("blogChristmasPopupScript still contains unreplaced placeholder")
	}
	if strings.Contains(src, "`") {
		t.Error("blogChristmasPopupScript must not contain literal backticks")
	}
	lower := strings.ToLower(src)
	for _, tag := range []string{"</script", "</style"} {
		if strings.Contains(lower, tag) {
			t.Errorf("blogChristmasPopupScript must not contain literal %q", tag)
		}
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable; skipping syntax check")
	}
	scriptPath := filepath.Join(t.TempDir(), "christmas-popup.js")
	if err := os.WriteFile(scriptPath, []byte(src), 0o600); err != nil {
		t.Fatalf("write temp script: %v", err)
	}
	cmd := exec.Command(node, "--check", scriptPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node --check failed: %v\n%s", err, out)
	}
}

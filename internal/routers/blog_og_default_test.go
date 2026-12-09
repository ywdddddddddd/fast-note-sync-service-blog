package routers

import (
	"bytes"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service/mocks"
)

// TestBlogOGDefaultImageIsA1200x630PNG pins the two facts a link-preview crawler depends on: the
// bytes are a real PNG, and the picture is the size every social card expects (1.91:1). A wrong
// size is not a rendering bug — the crawler simply crops or refuses the image.
//
// TestBlogOGDefaultImageIsA1200x630PNG 钉住链接预览爬虫依赖的两个事实：字节是真的 PNG，
// 且尺寸是每张社交卡期望的 1.91:1。尺寸错了不是渲染缺陷——爬虫只会裁掉它或拒绝它。
func TestBlogOGDefaultImageIsA1200x630PNG(t *testing.T) {
	body := blogOGDefaultPNG()
	if len(body) == 0 {
		t.Fatal("generated card is empty")
	}
	img, err := png.Decode(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("generated card is not a decodable PNG: %v", err)
	}
	b := img.Bounds()
	if b.Dx() != blogOGDefaultWidth || b.Dy() != blogOGDefaultHeight {
		t.Fatalf("card is %dx%d, want %dx%d", b.Dx(), b.Dy(), blogOGDefaultWidth, blogOGDefaultHeight)
	}
}

// TestBlogOGDefaultImageIsStable pins that the card is generated once: two reads must return the
// same bytes, which is what lets the route serve it with a week-long cache.
//
// TestBlogOGDefaultImageIsStable 钉住卡片只生成一次：两次读取必须返回相同字节，
// 这正是路由能以一周缓存提供它的原因。
func TestBlogOGDefaultImageIsStable(t *testing.T) {
	a := blogOGDefaultPNG()
	b := blogOGDefaultPNG()
	if !bytes.Equal(a, b) {
		t.Fatal("two reads produced different bytes; the card must be generated once")
	}
}

// TestBlogOGDefaultRouteServesPNGWithLongCache covers the route itself, including HEAD.
//
// TestBlogOGDefaultRouteServesPNGWithLongCache 覆盖路由本身，包括 HEAD。
func TestBlogOGDefaultRouteServesPNGWithLongCache(t *testing.T) {
	gin.SetMode(gin.TestMode)
	container := app.NewTestApp(&app.Services{ShareService: new(mocks.MockShareService)})
	on := true
	container.Config().Blog.Enabled = &on

	r := gin.New()
	registerBlogOGDefaultRoute(&r.RouterGroup, container)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, blogOGDefaultPath, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d, want 200", method, rec.Code)
		}
		if got := rec.Header().Get("Content-Type"); got != "image/png" {
			t.Fatalf("%s: Content-Type %q, want image/png", method, got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "public, max-age=604800" {
			t.Fatalf("%s: Cache-Control %q", method, got)
		}
		if method == http.MethodGet && rec.Body.Len() == 0 {
			t.Fatal("GET returned an empty body")
		}
	}
}

// TestBlogOGImageFallsBackToDefault pins the fallback chain: a cover wins, and no cover (or a
// video cover, which has no still) falls back to the generated card.
//
// TestBlogOGImageFallsBackToDefault 钉住回退链：有封面用封面，没有封面（或只有视频封面，
// 它没有静帧）回退到生成的卡片。
func TestBlogOGImageFallsBackToDefault(t *testing.T) {
	const base = "https://example.com"
	if got, want := blogOGImageOr(base, nil), base+blogOGDefaultPath; got != want {
		t.Fatalf("no cover: got %q, want %q", got, want)
	}
	if got, want := blogOGImageOr(base, &dto.BlogCoverDTO{Kind: "video", URL: "/v.mp4"}), base+blogOGDefaultPath; got != want {
		t.Fatalf("video cover: got %q, want %q", got, want)
	}
	if got, want := blogOGImageOr(base, &dto.BlogCoverDTO{Kind: "image", URL: "/c.png"}), base+"/c.png"; got != want {
		t.Fatalf("image cover: got %q, want %q", got, want)
	}
}

package routers

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/service/mocks"

	"github.com/gin-gonic/gin"
)

// TestBlogScriptsAreVersionedAndImmutable locks the two halves of the deal that lets a browser keep
// the scripts for a year: every script tag carries ?v=<process start>, and every script handler
// answers with immutable. Either half alone is wrong — immutable without the version strands
// readers on yesterday's script after a deploy, and the version without immutable saves nothing
// (which was the situation until 2026-12-05: versioned URLs answered with no-cache and no validator).
//
// TestBlogScriptsAreVersionedAndImmutable 锁住「让浏览器把脚本存一年」所依赖的两半：
// 每个脚本标签都带 ?v=<进程启动时刻>，每个脚本处理函数都回 immutable。缺任何一半都不对——
// 只有 immutable 没有版本号，部署后读者会停在昨天的脚本上；只有版本号没有 immutable，什么也省不下
// （2026-12-05 之前正是如此：带版本的 URL 回的是 no-cache，而且没有验证器）。
func TestBlogScriptsAreVersionedAndImmutable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	container := app.NewTestApp(&app.Services{ShareService: new(mocks.MockShareService)})
	on := true
	container.Config().Blog.Enabled = &on
	container.Config().AI.Enabled = &on

	r := gin.New()
	registerBlogAskRoutes(r, container)
	registerBlogAudioRoutes(&r.RouterGroup, container, container.ShareService)

	const prefix = "/blog/"
	scripts := []string{"ask.js", "code.js", "lightbox.js", "feed.js", "views.js", "sheet.js", "audio.js"}
	for _, name := range scripts {
		req := httptest.NewRequest(http.MethodGet, prefix+name+"?v=test", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status %d, want 200 (body starts %q)", name, rec.Code, firstRunes(rec.Body.String(), 60))
			continue
		}
		if got := rec.Header().Get("Cache-Control"); got != blogAssetCacheControl {
			t.Errorf("%s: Cache-Control %q, want %q", name, got, blogAssetCacheControl)
		}
	}

	// The other half, in the templates: a reference to one of these scripts that does not carry
	// the version would pin the URL for a year, deploy after deploy.
	//
	// 另一半在模板里：这些脚本的引用若不带版本号，同一个 URL 就会年复一年地钉在旧字节上。
	ref := regexp.MustCompile(`/blog/(?:ask|code|lightbox|feed|views|sheet|audio)\.js([^"\s{}]*)`)
	total := 0
	for _, c := range []struct{ name, src string }{
		{"home/list/archive (blogChromePartials)", blogChromePartials},
		{"card", blogCardTmpl.Tree.Root.String()},
		{"list", blogListTmpl.Tree.Root.String()},
		{"archives", blogArchivesTmpl.Tree.Root.String()},
		{"post", blogPostTmpl.Tree.Root.String()},
		{"page", blogPageTmpl.Tree.Root.String()},
		{"shelf", blogShelfTmpl.Tree.Root.String()},
		{"reader", blogReaderTmpl.Tree.Root.String()},
	} {
		for _, m := range ref.FindAllStringSubmatch(c.src, -1) {
			total++
			if m[1] != "?v=" {
				t.Errorf("%s references %s without the version (suffix %q): after a deploy readers would keep the old script for a year", c.name, m[0][:len(m[0])-len(m[1])], m[1])
			}
		}
	}
	// The templates carry well over a dozen such references; finding next to none would mean the
	// pattern no longer sees them, and the check above would pass without checking anything.
	//
	// 模板里的这类引用远不止十几个；几乎一个都没找到，说明模式已经看不到它们，上面的检查就成了空转。
	if total < 10 {
		t.Fatalf("found only %d script references in the templates; the version check above checked nothing", total)
	}
}

func firstRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

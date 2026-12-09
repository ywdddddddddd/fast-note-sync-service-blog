package routers

import (
	"strings"
	"testing"
)

// TestSanitizeImagesKeepsBlogImg pins the regression that made every body image on the live blog
// render as «图片未同步到服务端»: the P0 pipeline rewrites body images to /blog/img, and the
// whitelist here has to accept that prefix or it throws away the work.
func TestSanitizeImagesKeepsBlogImg(t *testing.T) {
	in := `<p><img src="/blog/img?id=3175&share_token=abc&v=1&w=1600" data-origin-src="/api/share/file?id=3175&share_token=abc&v=1" alt="图 1"></p>`
	got := sanitizeImages(in)
	if strings.Contains(got, "img-missing") {
		t.Fatalf("a /blog/img source must survive sanitizeImages, got: %s", got)
	}
	if !strings.Contains(got, `src="/blog/img?id=3175`) {
		t.Fatalf("src was rewritten: %s", got)
	}
	if !strings.Contains(got, `data-origin-src="/api/share/file?id=3175`) {
		t.Fatalf("data-origin-src was rewritten: %s", got)
	}
}

// TestSanitizeImagesStillDropsLocalPaths keeps the original purpose of the function honest: a
// path that never reached the server must still be degraded.
func TestSanitizeImagesStillDropsLocalPaths(t *testing.T) {
	in := `<img src="/Users/a1-6/Library/Containers/com.kingsoft.wpsoffice.mac/temp.png">`
	got := sanitizeImages(in)
	if !strings.Contains(got, "img-missing") {
		t.Fatalf("a local absolute path must be degraded, got: %s", got)
	}
	if strings.Contains(got, "<img") {
		t.Fatalf("the img tag should have been replaced, got: %s", got)
	}
}

// TestSanitizeImagesKeepsAbsoluteAndData keeps the sources that were always allowed.
func TestSanitizeImagesKeepsAbsoluteAndData(t *testing.T) {
	for _, src := range []string{
		"https://cdn.example.com/a.png",
		"http://cdn.example.com/a.png",
		"data:image/png;base64,AAAA",
		"/api/share/file?id=1",
		"/static/a.png",
		"/assets/a.png",
	} {
		in := `<img src="` + src + `">`
		if got := sanitizeImages(in); strings.Contains(got, "img-missing") {
			t.Fatalf("%s should be kept, got: %s", src, got)
		}
	}
}

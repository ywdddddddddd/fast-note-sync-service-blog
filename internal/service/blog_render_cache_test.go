package service

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// newTestGinContext returns a context backed by a recorder, for the cache's write path.
func newTestGinContext() (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/blog", nil)
	return c, rec
}

// TestBlogRenderCacheServesSecondRequestFromMemory pins the whole point of the cache: the second
// request for the same key must not render again, and it must carry the same ETag.
func TestBlogRenderCacheServesSecondRequestFromMemory(t *testing.T) {
	cache := newBlogRenderCache(8, time.Minute)
	renders := 0
	render := func() ([]byte, string, string, int) {
		renders++
		return []byte("<html>one</html>"), "text/html; charset=utf-8", "public, max-age=60", http.StatusOK
	}

	c1, rec1 := newTestGinContext()
	cache.ServeCachedOrRender(c1, 7, "home", render)
	if rec1.Code != http.StatusOK || rec1.Body.String() != "<html>one</html>" {
		t.Fatalf("first response = %d %q", rec1.Code, rec1.Body.String())
	}
	etag := rec1.Header().Get("ETag")
	if etag == "" {
		t.Fatal("first response has no ETag")
	}

	c2, rec2 := newTestGinContext()
	cache.ServeCachedOrRender(c2, 7, "home", render)
	if renders != 1 {
		t.Fatalf("render ran %d times, want 1 (second request must be a hit)", renders)
	}
	if rec2.Header().Get("ETag") != etag {
		t.Fatalf("ETag changed between identical responses: %q vs %q", rec2.Header().Get("ETag"), etag)
	}
}

// TestBlogRenderCacheAnswersIfNoneMatchWith304 pins the conditional-GET half: a client that
// already has the bytes must get a body-less 304.
func TestBlogRenderCacheAnswersIfNoneMatchWith304(t *testing.T) {
	cache := newBlogRenderCache(8, time.Minute)
	render := func() ([]byte, string, string, int) {
		return []byte("body"), "text/html; charset=utf-8", "public, max-age=60", http.StatusOK
	}

	c1, rec1 := newTestGinContext()
	cache.ServeCachedOrRender(c1, 7, "home", render)
	etag := rec1.Header().Get("ETag")

	c2, rec2 := newTestGinContext()
	c2.Request.Header.Set("If-None-Match", "W/"+etag)
	cache.ServeCachedOrRender(c2, 7, "home", render)
	if rec2.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304", rec2.Code)
	}
	if rec2.Body.Len() != 0 {
		t.Fatalf("304 carried a body: %q", rec2.Body.String())
	}
}

// TestBlogRenderCacheSeparatesUsers is the privacy half: one user's cached page must never be
// served to another, even under the same page key.
func TestBlogRenderCacheSeparatesUsers(t *testing.T) {
	cache := newBlogRenderCache(8, time.Minute)
	renderFor := func(body string) func() ([]byte, string, string, int) {
		return func() ([]byte, string, string, int) {
			return []byte(body), "text/html; charset=utf-8", "public, max-age=60", http.StatusOK
		}
	}

	c1, rec1 := newTestGinContext()
	cache.ServeCachedOrRender(c1, 1, "home", renderFor("user-one"))
	c2, rec2 := newTestGinContext()
	cache.ServeCachedOrRender(c2, 2, "home", renderFor("user-two"))

	if rec1.Body.String() != "user-one" || rec2.Body.String() != "user-two" {
		t.Fatalf("users shared a cache entry: %q / %q", rec1.Body.String(), rec2.Body.String())
	}
}

// TestBlogRenderCacheInvalidateUIDDropsOnlyThatUser pins the invalidation scope: the write path
// names one user, and the other user's pages must survive.
func TestBlogRenderCacheInvalidateUIDDropsOnlyThatUser(t *testing.T) {
	cache := newBlogRenderCache(8, time.Minute)
	renders := map[int64]int{}
	renderFor := func(uid int64) func() ([]byte, string, string, int) {
		return func() ([]byte, string, string, int) {
			renders[uid]++
			return []byte("body"), "text/html; charset=utf-8", "public, max-age=60", http.StatusOK
		}
	}

	for _, uid := range []int64{1, 2} {
		c, _ := newTestGinContext()
		cache.ServeCachedOrRender(c, uid, "home", renderFor(uid))
	}

	cache.invalidateUID(1)

	c1, _ := newTestGinContext()
	cache.ServeCachedOrRender(c1, 1, "home", renderFor(1))
	c2, _ := newTestGinContext()
	cache.ServeCachedOrRender(c2, 2, "home", renderFor(2))

	if renders[1] != 2 {
		t.Fatalf("uid 1 rendered %d times, want 2 (its entry must have been dropped)", renders[1])
	}
	if renders[2] != 1 {
		t.Fatalf("uid 2 rendered %d times, want 1 (its entry must have survived)", renders[2])
	}
}

// TestBlogRenderCacheEvictsOldestInsertion pins the bound: a pathological URL set must not grow
// the map forever, and the oldest insertion is the one to go.
func TestBlogRenderCacheEvictsOldestInsertion(t *testing.T) {
	cache := newBlogRenderCache(2, time.Minute)
	render := func() ([]byte, string, string, int) {
		return []byte("b"), "text/html; charset=utf-8", "public, max-age=60", http.StatusOK
	}
	for _, key := range []string{"a", "b", "c"} {
		c, _ := newTestGinContext()
		cache.ServeCachedOrRender(c, 1, key, render)
	}
	if got := len(cache.entries); got != 2 {
		t.Fatalf("cache holds %d entries, want 2", got)
	}
	if cache.get(1, "a") != nil {
		t.Fatal("oldest entry survived eviction")
	}
	if cache.get(1, "c") == nil {
		t.Fatal("newest entry was evicted")
	}
}

// TestBlogRenderCacheExpiresAfterTTL pins the fallback: even with no invalidation, a page older
// than the TTL is re-rendered.
func TestBlogRenderCacheExpiresAfterTTL(t *testing.T) {
	cache := newBlogRenderCache(8, time.Minute)
	now := time.Unix(1_800_000_000, 0)
	cache.now = func() time.Time { return now }

	renders := 0
	render := func() ([]byte, string, string, int) {
		renders++
		return []byte("b"), "text/html; charset=utf-8", "public, max-age=60", http.StatusOK
	}

	c1, _ := newTestGinContext()
	cache.ServeCachedOrRender(c1, 1, "home", render)
	now = now.Add(2 * time.Minute)
	c2, _ := newTestGinContext()
	cache.ServeCachedOrRender(c2, 1, "home", render)

	if renders != 2 {
		t.Fatalf("render ran %d times, want 2 after TTL expiry", renders)
	}
}

// TestBlogRenderCacheDoesNotCacheErrors pins that a 404 or a 500 is never remembered: a slug that
// is published a minute later must not be stuck on yesterday's error page.
func TestBlogRenderCacheDoesNotCacheErrors(t *testing.T) {
	cache := newBlogRenderCache(8, time.Minute)
	renders := 0
	render := func() ([]byte, string, string, int) {
		renders++
		return nil, "text/html; charset=utf-8", "no-cache", http.StatusNotFound
	}
	for i := 0; i < 2; i++ {
		c, rec := newTestGinContext()
		cache.ServeCachedOrRender(c, 1, "post|missing", render)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
	}
	if renders != 2 {
		t.Fatalf("render ran %d times, want 2 (errors must not be cached)", renders)
	}
}

// TestBlogRenderCacheStatusZeroMeansAlreadyWritten pins the contract with the buffered writer: a
// handler that wrote its own error page returns status 0 and is replayed, not cached.
func TestBlogRenderCacheStatusZeroMeansAlreadyWritten(t *testing.T) {
	cache := newBlogRenderCache(8, time.Minute)
	renders := 0
	render := func() ([]byte, string, string, int) {
		renders++
		return nil, "", "", 0
	}
	c, _ := newTestGinContext()
	cache.ServeCachedOrRender(c, 1, "post|missing", render)
	if renders != 1 {
		t.Fatalf("render ran %d times, want 1", renders)
	}
	if len(cache.entries) != 0 {
		t.Fatal("a status-0 render was cached")
	}
}

// TestBlogETagMatches covers the header forms real clients send.
func TestBlogETagMatches(t *testing.T) {
	cases := []struct {
		header string
		etag   string
		want   bool
	}{
		{"", `"abc"`, false},
		{`"abc"`, `"abc"`, true},
		{`W/"abc"`, `"abc"`, true},
		{`"x", W/"abc"`, `"abc"`, true},
		{"*", `"abc"`, true},
		{`"other"`, `"abc"`, false},
	}
	for _, c := range cases {
		if got := blogETagMatches(c.header, c.etag); got != c.want {
			t.Errorf("blogETagMatches(%q, %q) = %v, want %v", c.header, c.etag, got, c.want)
		}
	}
}

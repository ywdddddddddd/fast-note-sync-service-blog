package service

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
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

// TestBlogRenderCacheCoalescesConcurrentMisses pins singleflight coalescing: concurrent misses
// for the same key must execute renderFn once and every waiter must get the rendered response.
// TestBlogRenderCacheCoalescesConcurrentMisses 钉住 singleflight 合并：同一键的并发未命中只执行一次
// renderFn，且每个等待者都拿到渲染后的响应。
func TestBlogRenderCacheCoalescesConcurrentMisses(t *testing.T) {
	cache := newBlogRenderCache(8, time.Minute)
	const workers = 8

	var renders int32
	started := make(chan struct{})
	release := make(chan struct{})
	render := func() ([]byte, string, string, int) {
		if atomic.AddInt32(&renders, 1) == 1 {
			close(started)
			<-release
		}
		return []byte("<html>shared</html>"), "text/html; charset=utf-8", "public, max-age=60", http.StatusOK
	}

	ctxs := make([]*gin.Context, workers)
	recs := make([]*httptest.ResponseRecorder, workers)
	for i := 0; i < workers; i++ {
		ctxs[i], recs[i] = newTestGinContext()
	}

	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			cache.ServeCachedOrRender(ctxs[i], 7, "home", render)
		}(i)
	}
	<-started
	time.Sleep(100 * time.Millisecond)
	close(release)
	wg.Wait()

	if got := atomic.LoadInt32(&renders); got != 1 {
		t.Fatalf("render ran %d times, want 1", got)
	}
	etag := recs[0].Header().Get("ETag")
	for i := 0; i < workers; i++ {
		if recs[i].Code != http.StatusOK || recs[i].Body.String() != "<html>shared</html>" {
			t.Fatalf("worker %d response = %d %q", i, recs[i].Code, recs[i].Body.String())
		}
		if etag == "" || recs[i].Header().Get("ETag") != etag {
			t.Fatalf("worker %d ETag = %q, want %q", i, recs[i].Header().Get("ETag"), etag)
		}
	}
}

// TestBlogRenderCacheInvalidationDuringRenderSkipsStaleWriteback pins that an in-flight render
// started before invalidation is served to its caller but never written back to the cache.
// TestBlogRenderCacheInvalidationDuringRenderSkipsStaleWriteback 钉住：失效前开始的在途渲染照常服务当前请求，
// 但绝不写回缓存。
func TestBlogRenderCacheInvalidationDuringRenderSkipsStaleWriteback(t *testing.T) {
	cache := newBlogRenderCache(8, time.Minute)
	var renders int32
	started := make(chan struct{})
	release := make(chan struct{})
	render := func() ([]byte, string, string, int) {
		n := atomic.AddInt32(&renders, 1)
		if n == 1 {
			close(started)
			<-release
			return []byte("stale"), "text/html; charset=utf-8", "public, max-age=60", http.StatusOK
		}
		return []byte("fresh"), "text/html; charset=utf-8", "public, max-age=60", http.StatusOK
	}

	c1, rec1 := newTestGinContext()
	done := make(chan struct{})
	go func() {
		defer close(done)
		cache.ServeCachedOrRender(c1, 7, "home", render)
	}()
	<-started
	cache.invalidateUID(7)
	close(release)
	<-done

	if rec1.Body.String() != "stale" {
		t.Fatalf("inflight response = %q, want stale", rec1.Body.String())
	}
	if e := cache.get(7, "home"); e != nil {
		t.Fatalf("stale render was cached: %+v", e)
	}

	c2, rec2 := newTestGinContext()
	cache.ServeCachedOrRender(c2, 7, "home", render)
	if rec2.Body.String() != "fresh" {
		t.Fatalf("next response = %q, want fresh", rec2.Body.String())
	}
	if got := atomic.LoadInt32(&renders); got != 2 {
		t.Fatalf("render ran %d times, want 2", got)
	}
}

// TestBlogRenderCacheServesOversizedEntryWithoutCaching pins the per-entry byte cap: an oversized
// 200 response is served intact but not stored in the cache.
// TestBlogRenderCacheServesOversizedEntryWithoutCaching 钉住单条字节上限：超大 200 响应完整输出但不进缓存。
func TestBlogRenderCacheServesOversizedEntryWithoutCaching(t *testing.T) {
	cache := newBlogRenderCache(8, time.Minute)
	big := bytes.Repeat([]byte("x"), blogRenderCacheMaxEntryBytes+1)
	render := func() ([]byte, string, string, int) {
		return big, "text/html; charset=utf-8", "public, max-age=60", http.StatusOK
	}
	c, rec := newTestGinContext()
	cache.ServeCachedOrRender(c, 1, "huge", render)
	if rec.Code != http.StatusOK || rec.Body.Len() != len(big) {
		t.Fatalf("response = %d len=%d, want 200 len=%d", rec.Code, rec.Body.Len(), len(big))
	}
	if cache.get(1, "huge") != nil || len(cache.entries) != 0 {
		t.Fatal("oversized response was cached")
	}
}

// TestBlogRenderCacheEvictsByTotalBytes pins the total cached byte budget.
// TestBlogRenderCacheEvictsByTotalBytes 钉住缓存总字节预算。
func TestBlogRenderCacheEvictsByTotalBytes(t *testing.T) {
	cache := newBlogRenderCache(16, time.Minute)
	cache.maxBytes = 10
	renderFor := func(body string) func() ([]byte, string, string, int) {
		return func() ([]byte, string, string, int) {
			return []byte(body), "text/html; charset=utf-8", "public, max-age=60", http.StatusOK
		}
	}
	for _, item := range []struct{ key, body string }{{"a", "aaaa"}, {"b", "bbbb"}, {"c", "cccc"}} {
		c, _ := newTestGinContext()
		cache.ServeCachedOrRender(c, 1, item.key, renderFor(item.body))
	}
	if cache.get(1, "a") != nil {
		t.Fatal("oldest entry survived byte-budget eviction")
	}
	if cache.get(1, "b") == nil || cache.get(1, "c") == nil {
		t.Fatal("newer entries were evicted unexpectedly")
	}
	if cache.totalBytes != 8 {
		t.Fatalf("totalBytes = %d, want 8", cache.totalBytes)
	}
}

// TestBlogBufferedWriterStreamsOverCapWithoutTruncation pins the capture boundary: crossing
// maxCacheBufBytes switches to direct streaming without growing the buffer or losing bytes.
// TestBlogBufferedWriterStreamsOverCapWithoutTruncation 钉住捕获边界：超过 maxCacheBufBytes 后转为直接流式输出，
// 既不增长缓冲区也不丢失字节。
func TestBlogBufferedWriterStreamsOverCapWithoutTruncation(t *testing.T) {
	c, rec := newTestGinContext()
	bw := newBlogBufferedWriter(c.Writer)
	chunk := bytes.Repeat([]byte("a"), 64<<10)
	total := 0
	for total < maxCacheBufBytes+2*len(chunk) {
		n, err := bw.Write(chunk)
		if err != nil {
			t.Fatalf("write: %v", err)
		}
		total += n
	}
	if !bw.streaming {
		t.Fatal("writer did not switch to streaming above maxCacheBufBytes")
	}
	if bw.body.Len() != 0 {
		t.Fatalf("buffer retained %d bytes after streaming", bw.body.Len())
	}
	if rec.Body.Len() != total {
		t.Fatalf("streamed body length = %d, want %d", rec.Body.Len(), total)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

// TestBlogRenderCacheSingleflightSharesErrorResponse pins that waiters joined to a non-200
// singleflight render still receive the status and replayable body.
// TestBlogRenderCacheSingleflightSharesErrorResponse 钉住：等待非 200 单次渲染的其他请求仍拿到状态码与可重放正文。
func TestBlogRenderCacheSingleflightSharesErrorResponse(t *testing.T) {
	cache := newBlogRenderCache(8, time.Minute)
	var renders int32
	started := make(chan struct{})
	release := make(chan struct{})
	render := func() ([]byte, string, string, int) {
		if atomic.AddInt32(&renders, 1) == 1 {
			close(started)
			<-release
		}
		return []byte("not found page"), "text/html; charset=utf-8", "no-cache", http.StatusNotFound
	}

	c1, rec1 := newTestGinContext()
	c2, rec2 := newTestGinContext()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		cache.ServeCachedOrRender(c1, 7, "post|missing", render)
	}()
	<-started
	go func() {
		defer wg.Done()
		cache.ServeCachedOrRender(c2, 7, "post|missing", render)
	}()
	time.Sleep(100 * time.Millisecond)
	close(release)
	wg.Wait()

	if got := atomic.LoadInt32(&renders); got != 1 {
		t.Fatalf("render ran %d times, want 1", got)
	}
	for i, rec := range []*httptest.ResponseRecorder{rec1, rec2} {
		if rec.Code != http.StatusNotFound || rec.Body.String() != "not found page" {
			t.Fatalf("response %d = %d %q, want 404 %q", i, rec.Code, rec.Body.String(), "not found page")
		}
	}
}

// TestBlogRenderCacheStreamFallbackForConcurrentWaiter pins that when the leader streams a >4MB
// response directly (returning status 0), a concurrent waiter joined on singleflight falls back to
// rendering its own response instead of returning an empty 200.
// TestBlogRenderCacheStreamFallbackForConcurrentWaiter 钉住：当 leader 直接流式输出超大响应（status=0）时，
// singleflight 等待者会回退自行渲染，绝不返回空 200。
func TestBlogRenderCacheStreamFallbackForConcurrentWaiter(t *testing.T) {
	cache := newBlogRenderCache(8, time.Minute)
	started := make(chan struct{})
	release := make(chan struct{})
	var renders int32
	payload := bytes.Repeat([]byte("z"), maxCacheBufBytes+4096)

	runForCtx := func(c *gin.Context) {
		cache.ServeCachedOrRender(c, 9, "feed|big", func() ([]byte, string, string, int) {
			n := atomic.AddInt32(&renders, 1)
			if n == 1 {
				close(started)
				<-release
			}
			bw := newBlogBufferedWriter(c.Writer)
			bw.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = bw.Write(payload)
			if !bw.streaming {
				t.Errorf("expected streaming over maxCacheBufBytes")
			}
			return nil, "", "", 0
		})
	}

	c1, rec1 := newTestGinContext()
	c2, rec2 := newTestGinContext()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		runForCtx(c1)
	}()
	<-started
	go func() {
		defer wg.Done()
		runForCtx(c2)
	}()
	time.Sleep(100 * time.Millisecond)
	close(release)
	wg.Wait()

	if got := atomic.LoadInt32(&renders); got != 2 {
		t.Fatalf("renders = %d, want 2 (waiter fallback)", got)
	}
	for i, rec := range []*httptest.ResponseRecorder{rec1, rec2} {
		if rec.Code != http.StatusOK || rec.Body.Len() != len(payload) {
			t.Fatalf("response %d = status %d len=%d, want 200 len=%d", i, rec.Code, rec.Body.Len(), len(payload))
		}
	}
}

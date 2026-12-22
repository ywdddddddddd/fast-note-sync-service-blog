package service

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/singleflight"
)

// Process-wide SSR render cache.
//
// The blog used to rebuild every page from the database on every request: the card page, each
// list page, each article and each feed. Once the source list itself was cached, the remaining
// cost was template execution, graph layout and the per-article link work — still hundreds of
// milliseconds on a warm process, and seconds on a cold one. Pages change only when a note or a
// setting changes, so caching the rendered bytes and dropping them on the write paths is both
// cheaper and fresher than a short TTL alone.
//
// The cache is deliberately process-local. A second replica would have its own copy, which is
// fine: every replica also receives the same note writes through the same service, so each one
// invalidates its own copy. Nothing here needs to coordinate across processes.
//
// 进程内的 SSR 渲染缓存。
//
// 博客过去每次请求都从数据库重建整页：名片页、每个列表页、每篇文章与每份订阅源。来源清单本身
// 缓存之后，剩下的成本是模板执行、图谱布局与逐篇文章的链接处理——热进程也要几百毫秒，冷进程
// 以秒计。页面只在笔记或设置变化时才变，因此缓存渲染后的字节、并在写入路径上丢弃它，既比单纯
// 依赖短 TTL 更省，也更新鲜。
//
// 这份缓存刻意是进程内的。第二个副本会有自己的一份，这没有问题：每个副本都通过同一个服务收到
// 同一批笔记写入，因此各自失效自己的副本。这里没有任何东西需要跨进程协调。

const (
	// blogRenderCacheMaxEntries bounds the cache. 512 entries is several times the number of
	// pages a blog of this shape can produce (one card page, one page per section and
	// sub-section, one per article, two feeds), so the bound only stops a pathological URL set
	// from growing the map forever.
	//
	// blogRenderCacheMaxEntries 限制缓存条数。512 条是本形态博客可能产生的页面数的数倍
	// （一张名片页、每个版块与二级栏目各一页、每篇文章一页、两份订阅源），
	// 因此这个上限只是防止病态的 URL 集合把 map 无限撑大。
	blogRenderCacheMaxEntries = 512

	// blogRenderCacheMaxBytes caps the total cached response bytes across all entries.
	// blogRenderCacheMaxBytes 限制所有缓存条目的响应字节总量。
	blogRenderCacheMaxBytes = 32 << 20

	// blogRenderCacheMaxEntryBytes caps one cached response; larger pages are served without caching.
	// blogRenderCacheMaxEntryBytes 限制单条缓存响应；更大的页面照常输出但不缓存。
	blogRenderCacheMaxEntryBytes = 4 << 20

	// maxCacheBufBytes is the capture limit of blogBufferedWriter before it flushes and streams.
	// maxCacheBufBytes 是 blogBufferedWriter 在冲刷并转为流式输出前的捕获上限。
	maxCacheBufBytes = 4 << 20

	// blogRenderCacheTTL is the fallback lifetime. Active invalidation is the primary mechanism;
	// the TTL only bounds staleness if a write path is ever missed, and it also releases memory
	// for pages nobody visits any more.
	//
	// blogRenderCacheTTL 是兜底有效期。主动失效才是主要机制；TTL 只在一处写入路径被漏掉时
	// 限制陈旧程度，同时也为不再有人访问的页面释放内存。
	blogRenderCacheTTL = 10 * time.Minute
)

// BlogRenderEntry is one cached response.
//
// ETag is derived from the body, so it changes exactly when the bytes change. CacheControl is
// stored rather than recomputed at serve time because the article, list and feed pages carry
// different freshness policies.
//
// BlogRenderEntry 是一份缓存的响应。
//
// ETag 由正文推导，因此它恰好在字节变化时变化。CacheControl 被存下来而不是在输出时重算，
// 因为文章页、列表页与订阅源携带不同的新鲜度策略。
type BlogRenderEntry struct {
	Body         []byte
	ContentType  string
	ETag         string
	CacheControl string
	CreatedAt    time.Time
}

// blogRenderCache is a small, mutex-guarded, insertion-ordered cache.
//
// Eviction is "drop the oldest insertion" rather than true LRU: a hit does not reorder the
// entry. That is enough here because the entries are pages, not a working set of keys — a page
// that keeps being requested is re-inserted on the next miss after it ages out, and the cost of
// that miss is one render. True LRU would add a list and a move on every hit to save at most one
// render per ten minutes.
//
// blogRenderCache 是一个互斥锁保护、按插入顺序淘汰的小缓存。
//
// 淘汰策略是「丢弃最早插入的」而不是真正的 LRU：命中不会重排条目。这在这里足够了，因为条目
// 是页面而不是一个键的工作集——持续被请求的页面在过期后的下一次未命中时会被重新插入，而那次
// 未命中的代价只是一次渲染。真正的 LRU 要在每次命中时维护链表并移动节点，最多每十分钟省下一次渲染。
type blogRenderCache struct {
	mu         sync.Mutex
	max        int
	maxBytes   int64
	ttl        time.Duration
	now        func() time.Time
	entries    map[string]*BlogRenderEntry
	order      []string
	totalBytes int64
	genByUID   map[int64]uint64
	group      singleflight.Group
}

func newBlogRenderCache(max int, ttl time.Duration) *blogRenderCache {
	if max <= 0 {
		max = blogRenderCacheMaxEntries
	}
	if ttl <= 0 {
		ttl = blogRenderCacheTTL
	}
	return &blogRenderCache{
		max:      max,
		maxBytes: blogRenderCacheMaxBytes,
		ttl:      ttl,
		now:      time.Now,
		entries:  make(map[string]*BlogRenderEntry, max),
		genByUID: make(map[int64]uint64),
	}
}

// blogRenderCacheInstance is the process-wide cache the public pages share.
// blogRenderCacheInstance 是公开页面共用的进程级缓存。
var blogRenderCacheInstance = newBlogRenderCache(blogRenderCacheMaxEntries, blogRenderCacheTTL)

func blogRenderCacheKey(uid int64, cacheKey string) string {
	return strconv.FormatInt(uid, 10) + "|" + cacheKey
}

// get returns a fresh entry, or nil. An expired entry is removed on the way out.
// get 返回仍然新鲜的条目，否则返回 nil。过期条目在返回前被删除。
func (c *blogRenderCache) get(uid int64, cacheKey string) *BlogRenderEntry {
	key := blogRenderCacheKey(uid, cacheKey)
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[key]
	if e == nil {
		return nil
	}
	if c.now().Sub(e.CreatedAt) >= c.ttl {
		delete(c.entries, key)
		c.totalBytes -= int64(len(e.Body))
		if c.totalBytes < 0 {
			c.totalBytes = 0
		}
		c.removeOrderLocked(key)
		return nil
	}
	return e
}

// uidGen snapshots one user's invalidation generation.
// uidGen 快照某个用户的失效代次。
func (c *blogRenderCache) uidGen(uid int64) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.genByUID[uid]
}

// put inserts or replaces one entry and evicts the oldest insertions beyond the cap.
// put 插入或替换一条记录，并在超出上限时淘汰最早的插入。
func (c *blogRenderCache) put(uid int64, cacheKey string, e *BlogRenderEntry) {
	if e == nil {
		return
	}
	key := blogRenderCacheKey(uid, cacheKey)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.putLocked(key, e)
}

// putIfGen stores an entry only if the user was not invalidated since gen was captured.
// putIfGen 仅在用户自捕获 gen 以来未被失效时才写入条目。
func (c *blogRenderCache) putIfGen(uid int64, cacheKey string, e *BlogRenderEntry, gen uint64) bool {
	if e == nil {
		return false
	}
	key := blogRenderCacheKey(uid, cacheKey)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.genByUID[uid] != gen {
		return false
	}
	c.putLocked(key, e)
	return true
}

func (c *blogRenderCache) putLocked(key string, e *BlogRenderEntry) {
	if len(e.Body) > blogRenderCacheMaxEntryBytes {
		return
	}
	if old, exists := c.entries[key]; exists {
		c.totalBytes -= int64(len(old.Body))
	} else {
		c.order = append(c.order, key)
	}
	c.entries[key] = e
	c.totalBytes += int64(len(e.Body))

	maxBytes := c.maxBytes
	if maxBytes <= 0 {
		maxBytes = blogRenderCacheMaxBytes
	}
	for (len(c.entries) > c.max || c.totalBytes > maxBytes) && len(c.order) > 0 {
		oldest := c.order[0]
		c.order = c.order[1:]
		if old, ok := c.entries[oldest]; ok {
			c.totalBytes -= int64(len(old.Body))
			delete(c.entries, oldest)
		}
	}
	if c.totalBytes < 0 {
		c.totalBytes = 0
	}
	if len(c.order) == 0 {
		c.order = nil
	}
}

// invalidateUID drops every entry belonging to one user.
//
// The uid prefix is what makes this a single pass: entries are keyed "<uid>|<page key>", so the
// flush never has to parse a page key or know which routes exist.
//
// invalidateUID 丢弃某个用户的全部条目。
//
// uid 前缀让这一步只需一遍扫描：键是 "<uid>|<页面键>"，因此刷新时不必解析页面键，也不必知道
// 有哪些路由。
func (c *blogRenderCache) invalidateUID(uid int64) {
	prefix := strconv.FormatInt(uid, 10) + "|"
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.genByUID == nil {
		c.genByUID = make(map[int64]uint64)
	}
	c.genByUID[uid]++
	kept := c.order[:0]
	for _, key := range c.order {
		if strings.HasPrefix(key, prefix) {
			if e, ok := c.entries[key]; ok {
				c.totalBytes -= int64(len(e.Body))
			}
			delete(c.entries, key)
			continue
		}
		kept = append(kept, key)
	}
	c.order = kept
	if c.totalBytes < 0 {
		c.totalBytes = 0
	}
	if len(c.order) == 0 {
		c.order = nil
	}
}

func (c *blogRenderCache) removeOrderLocked(key string) {
	for i, k := range c.order {
		if k == key {
			c.order = append(c.order[:i], c.order[i+1:]...)
			return
		}
	}
}

type blogRenderSharedResult struct {
	entry        *BlogRenderEntry
	body         []byte
	contentType  string
	cacheControl string
	status       int
	leaderCtx    *gin.Context
}

// ServeCachedOrRender serves a cached response, or calls renderFn and caches its result.
//
// A render that returns status 0 is treated as "the renderer already wrote the response"
// (typically an error page) and is not cached. Only 200 responses are cached: a 404 for a slug
// that may be published a minute later must not be remembered.
//
// On a hit, If-None-Match is compared against the stored ETag and answered with 304, which is
// what makes a browser revalidation cost zero bytes.
//
// ServeCachedOrRender 输出缓存响应，或调用 renderFn 并缓存其结果。
//
// 返回状态 0 的渲染被视为「渲染器已经写出了响应」（通常是错误页），不会被缓存。只有 200 响应
// 会被缓存：一个可能在一分钟后才发布的 slug 的 404 不能被记住。
//
// 命中时会把 If-None-Match 与存储的 ETag 比较并以 304 作答，这正是浏览器重新验证零字节的原因。
func (c *blogRenderCache) ServeCachedOrRender(
	ctx *gin.Context,
	uid int64,
	cacheKey string,
	renderFn func() (body []byte, contentType string, cacheControl string, status int),
) {
	if e := c.get(uid, cacheKey); e != nil {
		c.writeEntry(ctx, e)
		return
	}

	key := blogRenderCacheKey(uid, cacheKey)
	v, _, _ := c.group.Do(key, func() (any, error) {
		if e := c.get(uid, cacheKey); e != nil {
			return &blogRenderSharedResult{entry: e, status: http.StatusOK}, nil
		}
		return c.renderAndCache(ctx, uid, cacheKey, renderFn), nil
	})
	if v == nil {
		return
	}
	res := v.(*blogRenderSharedResult)
	if res.status == 0 {
		// Leader streamed/wrote directly to its own ctx.Writer; any joined waiter must fall back
		// to rendering for its own response rather than emitting an empty 200.
		if res.leaderCtx != nil && res.leaderCtx != ctx {
			c.serveSharedResult(ctx, c.renderAndCache(ctx, uid, cacheKey, renderFn))
		}
		return
	}
	c.serveSharedResult(ctx, res)
}

func (c *blogRenderCache) renderAndCache(
	ctx *gin.Context,
	uid int64,
	cacheKey string,
	renderFn func() (body []byte, contentType string, cacheControl string, status int),
) *blogRenderSharedResult {
	startGen := c.uidGen(uid)
	body, contentType, cacheControl, status := renderFn()
	if status == 0 {
		return &blogRenderSharedResult{status: 0, leaderCtx: ctx}
	}
	if status != http.StatusOK {
		return &blogRenderSharedResult{
			body:         body,
			contentType:  contentType,
			cacheControl: cacheControl,
			status:       status,
		}
	}
	e := &BlogRenderEntry{
		Body:         body,
		ContentType:  contentType,
		ETag:         blogRenderETag(body),
		CacheControl: cacheControl,
		CreatedAt:    c.now(),
	}
	if len(body) <= blogRenderCacheMaxEntryBytes {
		c.putIfGen(uid, cacheKey, e, startGen)
	}
	return &blogRenderSharedResult{entry: e, status: http.StatusOK}
}

func (c *blogRenderCache) serveSharedResult(ctx *gin.Context, res *blogRenderSharedResult) {
	if res == nil || res.status == 0 {
		return
	}
	if res.entry != nil {
		c.writeEntry(ctx, res.entry)
		return
	}
	if res.contentType != "" {
		ctx.Header("Content-Type", res.contentType)
	}
	if res.cacheControl != "" {
		ctx.Header("Cache-Control", res.cacheControl)
	}
	ctx.Status(res.status)
	if len(res.body) > 0 {
		_, _ = ctx.Writer.Write(res.body)
		return
	}
	ctx.Writer.WriteHeaderNow()
}

func (c *blogRenderCache) writeEntry(ctx *gin.Context, e *BlogRenderEntry) {
	ctx.Header("ETag", e.ETag)
	if e.CacheControl != "" {
		ctx.Header("Cache-Control", e.CacheControl)
	}
	if blogETagMatches(ctx.GetHeader("If-None-Match"), e.ETag) {
		ctx.Status(http.StatusNotModified)
		ctx.Writer.WriteHeaderNow()
		return
	}
	if e.ContentType != "" {
		ctx.Header("Content-Type", e.ContentType)
	}
	ctx.Status(http.StatusOK)
	_, _ = ctx.Writer.Write(e.Body)
}

func blogRenderETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:8]) + `"`
}

// blogETagMatches compares an If-None-Match header against an ETag with weak comparison, so both
// the W/ prefix and comma-separated lists from various clients match.
// blogETagMatches 用弱比较把 If-None-Match 头与 ETag 对比，W/ 前缀与逗号分隔列表都能命中。
func blogETagMatches(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "" {
		return false
	}
	if header == "*" {
		return true
	}
	bare := strings.TrimPrefix(etag, "W/")
	for _, part := range strings.Split(header, ",") {
		if strings.TrimPrefix(strings.TrimSpace(part), "W/") == bare {
			return true
		}
	}
	return false
}

// ServeBlogCachedOrRender runs a handler behind the process-wide render cache.
//
// The handler keeps writing to gin.Context as before; a buffering ResponseWriter captures its
// status, headers and body. That keeps the caching decision in one place instead of asking every
// page handler to return a byte slice, and it means an error page written by blogFail/blogErrorPage
// is replayed untouched and never cached.
//
// ServeBlogCachedOrRender 把处理函数放到进程级渲染缓存之后运行。
//
// 处理函数照旧写 gin.Context；一个缓冲的 ResponseWriter 捕获它的状态、头与正文。这让缓存决定
// 集中在一处，而不必让每个页面处理函数都返回字节切片；也意味着 blogFail/blogErrorPage 写出的
// 错误页会原样重放，且永远不会被缓存。
func ServeBlogCachedOrRender(ctx *gin.Context, uid int64, cacheKey string, render func()) {
	blogRenderCacheInstance.ServeCachedOrRender(ctx, uid, cacheKey, func() ([]byte, string, string, int) {
		bw := newBlogBufferedWriter(ctx.Writer)
		ctx.Writer = bw
		func() {
			// Restore the real writer even if the handler panics: gin's recovery middleware then
			// writes its 500 to the real response instead of to a detached buffer.
			//
			// 即使处理函数 panic 也要恢复真实 writer：gin 的恢复中间件随后会把 500 写到真实响应，
			// 而不是写进一块已脱钩的缓冲区。
			defer func() { ctx.Writer = bw.orig }()
			render()
		}()

		if bw.streaming {
			return nil, "", "", 0
		}
		if bw.Status() != http.StatusOK {
			return bw.body.Bytes(), bw.Header().Get("Content-Type"), bw.Header().Get("Cache-Control"), bw.Status()
		}
		return bw.body.Bytes(), bw.Header().Get("Content-Type"), bw.Header().Get("Cache-Control"), http.StatusOK
	})
}

// blogBufferedWriter captures a handler's response without sending it.
//
// Header() deliberately returns the real writer's header map: gin's Context.Header writes there,
// and headers are not sent until WriteHeader, so capturing the body is enough. Everything not
// overridden (Flush, Hijack, CloseNotify, Pusher) is inherited from the real writer.
//
// blogBufferedWriter 在不发送的情况下捕获处理函数的响应。
//
// Header() 刻意返回真实 writer 的头映射：gin 的 Context.Header 写在那里，而头在 WriteHeader
// 之前不会发出，因此只捕获正文就够了。未覆盖的方法（Flush、Hijack、CloseNotify、Pusher）
// 继承自真实 writer。
type blogBufferedWriter struct {
	gin.ResponseWriter
	orig      gin.ResponseWriter
	body      bytes.Buffer
	status    int
	written   bool
	size      int
	streaming bool
}

func newBlogBufferedWriter(orig gin.ResponseWriter) *blogBufferedWriter {
	return &blogBufferedWriter{ResponseWriter: orig, orig: orig}
}

func (w *blogBufferedWriter) Header() http.Header {
	return w.orig.Header()
}

func (w *blogBufferedWriter) WriteHeader(code int) {
	if w.written {
		return
	}
	w.status = code
	w.written = true
}

func (w *blogBufferedWriter) WriteHeaderNow() {
	if !w.written {
		w.WriteHeader(http.StatusOK)
	}
}

func (w *blogBufferedWriter) Write(b []byte) (int, error) {
	if !w.written {
		w.WriteHeader(http.StatusOK)
	}
	if w.streaming {
		n, err := w.orig.Write(b)
		w.size += n
		return n, err
	}
	if w.size+len(b) > maxCacheBufBytes {
		w.startStreaming()
		n, err := w.orig.Write(b)
		w.size += n
		return n, err
	}
	n, err := w.body.Write(b)
	w.size += n
	return n, err
}

// startStreaming flushes everything captured so far and switches to direct streaming.
// startStreaming 冲刷已捕获内容并切换为直接流式输出。
func (w *blogBufferedWriter) startStreaming() {
	if w.streaming {
		return
	}
	w.streaming = true
	w.orig.WriteHeader(w.Status())
	w.orig.WriteHeaderNow()
	if w.body.Len() > 0 {
		_, _ = w.orig.Write(w.body.Bytes())
	}
	w.body = bytes.Buffer{}
}

func (w *blogBufferedWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

func (w *blogBufferedWriter) Status() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

func (w *blogBufferedWriter) Size() int {
	return w.size
}

func (w *blogBufferedWriter) Written() bool {
	return w.written
}

// replay sends the captured response to the real writer.
// replay 把捕获的响应发送给真实 writer。
func (w *blogBufferedWriter) replay() {
	if w.streaming {
		return
	}
	w.orig.WriteHeader(w.Status())
	if w.body.Len() > 0 {
		_, _ = w.orig.Write(w.body.Bytes())
	} else {
		w.orig.WriteHeaderNow()
	}
}

// InvalidateBlogCaches drops every blog cache for one user.
//
// It is the single hook the note and share write paths call. It flushes the rendered pages, the
// loaded source list and the Q&A corpus together, because a note edit changes all three: the
// page bytes, the summaries/tags the source list derived from the note, and the text the Q&A
// index answers from. Flushing only one would leave the other two serving the old note.
//
// InvalidateBlogCaches 丢弃某个用户的全部博客缓存。
//
// 它是笔记与分享写入路径调用的唯一钩子。它同时刷新渲染页面、已加载的来源清单与问答语料，
// 因为一次笔记编辑会改变这三者：页面字节、来源清单从笔记推导出的摘要/标签、以及问答索引
// 用来作答的文本。只刷新其中一个，另外两个就会继续提供旧笔记。
func InvalidateBlogCaches(uid int64) {
	if uid <= 0 {
		return
	}
	blogRenderCacheInstance.invalidateUID(uid)
	invalidateBlogSourceCaches(uid)
	invalidateAskCorpus(uid)
}

func init() {
	RegisterBlogCacheInvalidator(InvalidateBlogCaches)
}

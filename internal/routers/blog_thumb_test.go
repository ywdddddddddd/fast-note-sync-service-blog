package routers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	pkgapp "github.com/haierkeys/fast-note-sync-service/pkg/app"
	"github.com/stretchr/testify/assert"
)

// ── Cache keys ────────────────────────────────────────────────────────────────────────────

// TestCacheKeyPartRejectsTraversal is the reason the keys are sanitised at all: they are built
// from query parameters, and a cache file name is a path.
//
// TestCacheKeyPartRejectsTraversal 正是键需要清洗的理由：它们由查询参数拼成，而缓存文件名就是一个路径。
func TestCacheKeyPartRejectsTraversal(t *testing.T) {
	cases := []struct{ in, want string }{
		{"1700000000000", "1700000000000"},
		{"abc-DEF_123", "abc-DEF_123"},
		{"../../etc/passwd", "etcpasswd"},
		{"a/b\\c", "abc"},
		{"v=1&w=2", "v1w2"},
		{"中文", ""},
		{"", ""},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, cacheKeyPart(tc.in), "input %q", tc.in)
	}
}

// TestCacheKeyPartIsBounded pins the length cap: an unbounded key would let a caller choose a
// file name longer than the filesystem allows, turning a cache miss into a 500.
//
// TestCacheKeyPartIsBounded 钉住长度上限：无界的键会让调用方选出一个超过文件系统限制的文件名，
// 把一次缓存未命中变成 500。
func TestCacheKeyPartIsBounded(t *testing.T) {
	long := ""
	for i := 0; i < 200; i++ {
		long += "a"
	}
	assert.LessOrEqual(t, len(cacheKeyPart(long)), 32)
}

// ── Negative cache ───────────────────────────────────────────────────────────────────────

// TestNegativeCacheRemembersThenForgets pins both halves of the negative cache: a failure is
// remembered (so a broken image does not spawn a Python process per request), and the memory
// expires (so fixing the cause takes effect without a restart).
//
// TestNegativeCacheRemembersThenForgets 钉住负缓存的两半：失败会被记住（坏图不会每次请求都启动
// 一个 Python 进程），记忆也会过期（修好原因后无需重启即可生效）。
func TestNegativeCacheRemembersThenForgets(t *testing.T) {
	key := "test:negative:" + time.Now().Format(time.RFC3339Nano)
	assert.False(t, recentlyFailed(key), "an unseen key has not failed")

	rememberFailure(key)
	assert.True(t, recentlyFailed(key), "a recorded failure must be remembered")

	// Age the entry past the TTL rather than sleeping for ten minutes.
	// 把条目改老到超过 TTL，而不是真的睡十分钟。
	failedConversions.mu.Lock()
	failedConversions.when[key] = time.Now().Add(-cacheNegativeTTL - time.Second)
	failedConversions.mu.Unlock()

	assert.False(t, recentlyFailed(key), "the memory must expire")
}

// TestNegativeCacheIsSharedAcrossRequests pins that the cache is process-wide: the whole point is
// that the second request does not repeat the first one's work.
//
// TestNegativeCacheIsSharedAcrossRequests 钉住缓存是进程级的：它的全部意义就在于第二个请求
// 不重复第一个请求的工作。
func TestNegativeCacheIsSharedAcrossRequests(t *testing.T) {
	key := "test:shared:" + time.Now().Format(time.RFC3339Nano)
	rememberFailure(key)
	// A different caller, same process.
	// 另一个调用方，同一个进程。
	assert.True(t, recentlyFailed(key))
}

// ── Formats that must not be re-encoded ──────────────────────────────────────────────────

// TestMayReencode pins the two formats that lose everything if converted: a GIF its animation,
// an SVG its sharpness at any size.
//
// TestMayReencode 钉住两种一转换就失去全部的格式：GIF 失去动画，SVG 失去任意尺寸下的清晰。
func TestMayReencode(t *testing.T) {
	cases := []struct {
		contentType string
		want        bool
	}{
		{"image/jpeg", true},
		{"image/png", true},
		{"image/webp", true},
		{"IMAGE/JPEG", true},
		{"image/svg+xml", false},
		{"image/gif", false},
		{"  image/gif  ", false},
		{"", true},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, mayReencode(tc.contentType), "content type %q", tc.contentType)
	}
}

// ── Cache directory ─────────────────────────────────────────────────────────────────────

// TestBlogImageCacheDirUsesStoragePath is the fix for the cache that vanished on every restart:
// it must live under the configured storage directory, not under the platform's temp directory.
//
// TestBlogImageCacheDirUsesStoragePath 是「每次重启缓存都消失」的修复：它必须位于配置的存储目录下，
// 而不是平台的临时目录。
func TestBlogImageCacheDirUsesStoragePath(t *testing.T) {
	got := blogImageCacheDirFor(filepath.Join("var", "uploads"))
	assert.Equal(t, filepath.Join("var", "uploads", "blog-img-cache"), got)
	assert.NotContains(t, got, os.TempDir())
}

// TestBlogImageCacheDirFallsBack pins the fallback when no storage path is configured: a relative
// directory inside the working directory, still never the temp directory.
//
// TestBlogImageCacheDirFallsBack 钉住未配置存储路径时的兜底：工作目录内的相对路径，仍然绝不是临时目录。
func TestBlogImageCacheDirFallsBack(t *testing.T) {
	assert.Equal(t, filepath.Join("storage", "blog-img-cache"), blogImageCacheDirFor(""))
	assert.Equal(t, filepath.Join("storage", "blog-img-cache"), blogImageCacheDirFor("   "))
	// A container that was never initialised must not panic: App.Config() dereferences the
	// embedded Infra pointer, and a zero-value App has it nil.
	//
	// 从未初始化的容器不得 panic：App.Config() 会解引用内嵌的 Infra 指针，而零值的 App 里它是 nil。
	assert.Equal(t, filepath.Join("storage", "blog-img-cache"), blogImageCacheDir(nil))
	assert.Equal(t, filepath.Join("storage", "blog-img-cache"), blogImageCacheDir(&app.App{}))
}

// ── Routes ──────────────────────────────────────────────────────────────────────────────

// TestBlogThumbRoutesRegisterHeadAndGet pins the two route pairs. HEAD is not decoration: a
// browser that already has the image revalidates with HEAD, and without a route it would get a
// 404 and re-download the whole file.
//
// TestBlogThumbRoutesRegisterHeadAndGet 钉住两对路由。HEAD 不是装饰：已经拥有该图片的浏览器会用
// HEAD 重新校验，没有路由时它会拿到 404 并重新下载整个文件。
func TestBlogThumbRoutesRegisterHeadAndGet(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	registerBlogThumbRoute(r, nil)

	registered := make(map[string]bool)
	for _, rt := range r.Routes() {
		registered[rt.Method+" "+rt.Path] = true
	}

	for _, want := range []string{
		"GET /blog/thumb", "HEAD /blog/thumb",
		"GET /blog/img", "HEAD /blog/img",
	} {
		assert.True(t, registered[want], "route %s must be registered", want)
	}
}

// TestServeBlogImgRejectsMissingParams pins the two parameters the route cannot work without.
// A request without them is not a cache miss; it is a request for nothing.
//
// TestServeBlogImgRejectsMissingParams 钉住该路由离不开的两个参数。缺少它们的请求不是缓存未命中，
// 而是一个什么也不要的请求。
func TestServeBlogImgRejectsMissingParams(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []string{
		"/blog/img",
		"/blog/img?id=1",
		"/blog/img?share_token=bf1.1.2.3.x",
		"/blog/img?id=notanumber&share_token=bf1.1.2.3.x",
	}

	for _, target := range cases {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, target, nil)

		// No application container: the blog switch cannot be consulted, so the handler answers
		// before reaching the parameter checks. What matters is that it does not panic and does
		// not serve a file.
		//
		// 没有应用容器：博客开关无从查询，因此处理器在参数检查之前就已作答。要紧的是它不 panic，
		// 也不投递任何文件。
		serveBlogImg(c, nil)

		// Status() rather than the recorder's Code: gin buffers the status until something is
		// written, and a handler that refuses writes no body at all.
		//
		// 用 Status() 而不是 recorder 的 Code：gin 会把状态缓冲到有内容写出为止，
		// 而拒绝的处理器根本不写正文。
		assert.NotEqual(t, http.StatusOK, c.Writer.Status(), "target %q", target)
		assert.Zero(t, w.Body.Len(), "target %q must not write a body", target)
	}
}

// TestClampBlogImgWidth pins the clamp rather than a rejection: a client asking for 4000 gets the
// largest usable width, and a client asking for 12 gets the floor — never an error page inside an
// <img>.
//
// TestClampBlogImgWidth 钉住夹取而不是拒绝：要求 4000 的客户端得到最大可用宽度，要求 12 的得到下界
// ——绝不会是一个出现在 <img> 里的错误页。
func TestClampBlogImgWidth(t *testing.T) {
	assert.Equal(t, blogImgMinWidth, clampBlogImgWidth(12))
	assert.Equal(t, blogImgMinWidth, clampBlogImgWidth(0))
	assert.Equal(t, blogImgMinWidth, clampBlogImgWidth(-5))
	assert.Equal(t, 400, clampBlogImgWidth(400))
	assert.Equal(t, blogImgMaxWidth, clampBlogImgWidth(4000))
	assert.Equal(t, blogImgDefaultWidth, clampBlogImgWidth(blogImgDefaultWidth))
}

// TestBlogImgTokenAuthorizes pins the check that keeps a cache hit from bypassing authorization.
//
// The cache is keyed by file id and revision, not by token, so a made-up token would otherwise
// read whatever is cached for a guessed id — a cache hit never reaches the origin that would have
// refused it. A token minted for a different file must not open this one either.
//
// TestBlogImgTokenAuthorizes 钉住那道「缓存命中不得绕过授权」的检查。
//
// 缓存按文件 id 与版本建键而不是按令牌，因此一个编造的令牌否则就能读到某个猜来的 id 所缓存的内容
// ——缓存命中根本不会到达那个本会拒绝他的源站。为别的文件签发的令牌同样不得打开这一个。
func TestBlogImgTokenAuthorizes(t *testing.T) {
	secret := "share-secret"
	good := pkgapp.GenerateStableBlogFileToken(42, 7, 3388, pkgapp.BlogFileTokenSecret(secret))
	otherFile := pkgapp.GenerateStableBlogFileToken(42, 7, 9999, pkgapp.BlogFileTokenSecret(secret))

	// No container: nothing can be verified, so nothing is authorized.
	// 没有容器：什么都无法校验，因此什么都不授权。
	assert.False(t, blogImgTokenAuthorizes(nil, good, 3388))
	assert.False(t, blogImgTokenAuthorizes(&app.App{}, good, 3388))

	container := app.NewTestApp(&app.Services{})
	container.Config().Security.ShareTokenKey = secret

	assert.True(t, blogImgTokenAuthorizes(container, good, 3388), "a token for this file must authorize it")
	assert.False(t, blogImgTokenAuthorizes(container, otherFile, 3388), "a token for another file must not")
	assert.False(t, blogImgTokenAuthorizes(container, "", 3388))
	assert.False(t, blogImgTokenAuthorizes(container, "bf1.42.7.3388.forged", 3388))
	assert.False(t, blogImgTokenAuthorizes(container, good, 9999), "the id in the query must match the token")

	// Rotating the key must invalidate every token minted before it.
	// 轮换密钥必须使此前签发的每个令牌失效。
	container.Config().Security.ShareTokenKey = "rotated-secret"
	assert.False(t, blogImgTokenAuthorizes(container, good, 3388))
}

// TestServeCachedFileReportsMiss 钉住未命中路径：不在那里的文件必须被报告为不存在，使调用方去转换它，
// 而不是作为一个空的 200 投递。
func TestServeCachedFileReportsMiss(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/blog/img?id=1", nil)

	dir := t.TempDir()

	assert.False(t, serveCachedFile(c, filepath.Join(dir, "missing.webp"), "image/webp", cacheControlImmutable))

	empty := filepath.Join(dir, "empty.webp")
	assert.NoError(t, os.WriteFile(empty, nil, 0o644))
	assert.False(t, serveCachedFile(c, empty, "image/webp", cacheControlImmutable), "a zero-byte cache file is a miss")
}

// TestServeCachedFileIsImmutable pins the header that makes the year-long cache honest: the URL
// carries the revision, so the body can never be stale for that URL.
//
// TestServeCachedFileIsImmutable 钉住让「一年缓存」诚实的那个响应头：地址里带着版本，因此对那个地址
// 而言内容永远不会过时。
func TestServeCachedFileIsImmutable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/blog/img?id=1", nil)

	dst := filepath.Join(t.TempDir(), "hit.webp")
	assert.NoError(t, os.WriteFile(dst, []byte("RIFF"), 0o644))

	assert.True(t, serveCachedFile(c, dst, "image/webp", cacheControlImmutable))
	assert.Equal(t, "public, max-age=31536000, immutable", w.Header().Get("Cache-Control"))
	assert.Equal(t, "image/webp", w.Header().Get("Content-Type"))
}

// TestServeCachedFileLegacyIsNotImmutable pins the honesty of the other half: a URL without a
// revision must not claim immutability, because it does not know which version it describes.
//
// TestServeCachedFileLegacyIsNotImmutable 钉住另一半的诚实：不带版本号的地址不得声称不可变，
// 因为它不知道自己描述的是哪个版本。
func TestServeCachedFileLegacyIsNotImmutable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/blog/thumb?id=1", nil)

	dst := filepath.Join(t.TempDir(), "hit.jpg")
	assert.NoError(t, os.WriteFile(dst, []byte("JFIF"), 0o644))

	assert.True(t, serveCachedFile(c, dst, "image/jpeg", cacheControlLegacy))
	assert.NotContains(t, w.Header().Get("Cache-Control"), "immutable")
	assert.Equal(t, "public, max-age=604800", w.Header().Get("Cache-Control"))
}

// TestServeBlogThumbRejectsUnauthorizedTokenBeforeCache pins that a cached thumbnail cannot be
// served without a valid stable token for that exact file: both a forged legacy token and a
// forged bf1 token must get 404 with an empty body, while a genuinely signed token serves the
// cached file.
//
// TestServeBlogThumbRejectsUnauthorizedTokenBeforeCache 钉住缓存缩略图在缺少对应文件的真实令牌时
// 不得投递：伪造的旧版令牌与伪造的 bf1 令牌都必须返回 404 且正文为空，而真实签名的令牌可以命中缓存。
func TestServeBlogThumbRejectsUnauthorizedTokenBeforeCache(t *testing.T) {
	gin.SetMode(gin.TestMode)
	secret := "share-secret"
	container := app.NewTestApp(&app.Services{})
	container.Config().Security.ShareTokenKey = secret
	enabled := true
	container.Config().Blog.Enabled = &enabled
	container.Config().Storage.LocalFS.SavePath = t.TempDir()

	const fileID int64 = 42
	const rev = "1700000000000"
	idStr := strconv.FormatInt(fileID, 10)
	cacheDir := blogImageCacheDir(container)
	assert.NoError(t, os.MkdirAll(cacheDir, 0o755))
	dst := filepath.Join(cacheDir, fmt.Sprintf("%s_%s_w%d_q%d.jpg", cacheKeyPart(idStr), rev, blogThumbWidth, blogThumbQuality))
	assert.NoError(t, os.WriteFile(dst, []byte("cached-thumb"), 0o644))

	for _, token := range []string{"legacy-forged-token", "bf1.42.7.42.forged"} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/blog/thumb?id="+idStr+"&v="+rev+"&share_token="+url.QueryEscape(token), nil)
		serveBlogThumb(c, container)
		assert.Equal(t, http.StatusNotFound, c.Writer.Status(), "token %q", token)
		assert.Zero(t, w.Body.Len(), "token %q must not leak cached bytes", token)
	}

	good := pkgapp.GenerateStableBlogFileToken(42, 7, fileID, pkgapp.BlogFileTokenSecret(secret))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/blog/thumb?id="+idStr+"&v="+rev+"&share_token="+url.QueryEscape(good), nil)
	serveBlogThumb(c, container)
	assert.Equal(t, http.StatusOK, c.Writer.Status())
	assert.Equal(t, "cached-thumb", w.Body.String())
}

package routers

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	pkgapp "github.com/haierkeys/fast-note-sync-service/pkg/app"
)

// Card covers are original files: one list page referenced a 10.96 MB PNG and a 4.69 MB JPEG, and
// on a link measured at 20–80 KB/s that is a minute of waiting for images that render at 516×168.
//
// These routes make them affordable without touching how files are stored: they ask the existing
// share-file endpoint for the original, shrink it once with Pillow, and serve the result from a
// disk cache keyed by file id and revision. The second reader of the same image downloads ~150 KB
// instead of ~11 MB.
//
// 卡片封面用的是原图：一个列表页同时引用了 10.96 MB 的 PNG 与 4.69 MB 的 JPEG，
// 而在实测 20–80 KB/s 的链路上，为几张显示尺寸只有 516×168 的图要等一分钟。
//
// 这两条路由让它们变得可负担，同时不改文件的存储方式：向既有的分享文件端点要原图，
// 用 Pillow 缩一次，之后按文件 id 与版本从磁盘缓存提供。同一张图的第二个读者拿到的是约 150 KB，
// 而不是约 11 MB。
//
// Two routes, two jobs:
//
//	/blog/thumb  516×168 cards — 1200px JPEG q82, unchanged behaviour, now revision-keyed.
//	/blog/img    article bodies — up to 1600px WebP q85, the fast copy the lightbox swaps away from.
//
// 两条路由，两件事：
//
//	/blog/thumb  516×168 的卡片 —— 1200px JPEG q82，行为不变，缓存键现在带版本。
//	/blog/img    文章正文 —— 最长 1600px 的 WebP q85，也就是灯箱会换掉的那张快图。

const (
	blogThumbWidth   = 1200
	blogThumbQuality = 82

	// blogImgDefaultWidth is what a body image is resized to when the URL does not say.
	// blogImgDefaultWidth 是 URL 未指定时正文图片缩放到的宽度。
	blogImgDefaultWidth = 1600
	// blogImgMinWidth and blogImgMaxWidth bound the `w=` parameter. The floor keeps a hostile
	// caller from asking for a thousand 1-pixel variants of the same file and filling the disk;
	// the ceiling is the largest width the article column can use.
	//
	// blogImgMinWidth 与 blogImgMaxWidth 界定 `w=` 参数。下界防止恶意调用方为同一个文件索要
	// 上千个 1 像素宽的变体把磁盘填满；上界是文章内容列能用到的最大宽度。
	blogImgMinWidth = 200
	blogImgMaxWidth = 1600
	blogImgQuality  = 85

	// cacheNegativeTTL is how long a failed conversion is remembered. Ten minutes is long enough
	// that a page with fifteen broken images does not spawn fifteen Python processes on every
	// reload, and short enough that fixing the cause takes effect without a restart.
	//
	// cacheNegativeTTL 是失败转换被记住的时长。十分钟足够让一个含十五张坏图的页面在每次刷新时
	// 不再启动十五个 Python 进程，又足够短，修好原因后无需重启即可生效。
	cacheNegativeTTL = 10 * time.Minute
)

// thumbOrigin is the loopback origin used to fetch the original file.
//
// It must not be derived from the request: a public Host would send the server out through the
// reverse proxy and back, doubling latency for a file it already has on disk. The port is
// overridable because the local test site listens on 9100 while production listens on 9000.
//
// thumbOrigin 是取原图时使用的回环地址。
//
// 它不能从请求推导：用一个公网 Host 会让服务器绕出反向代理再回来，为一个本地已有文件的请求
// 付两倍延迟。端口可覆盖，因为本地测试站监听 9100，而线上是 9000。
func thumbOrigin() string {
	if v := os.Getenv("FNS_BLOG_THUMB_ORIGIN"); v != "" {
		return v
	}
	return "http://127.0.0.1:9000"
}

// blogImageCacheDir is where converted images live.
//
// It used to be os.TempDir(), which on a container is a tmpfs the platform may clear at any time
// — so the cache was rebuilt from scratch after every restart, and on a small tmpfs it competed
// for RAM with the process itself. The storage directory is the one place this deployment has
// already declared it can write a lot of bytes to.
//
// blogImageCacheDir 是转换后的图片所在目录。
//
// 它原先是 os.TempDir()，而在容器里那是一个平台随时可以清空的 tmpfs——于是每次重启缓存都从零
// 重建，在小 tmpfs 上还要与进程本身抢内存。存储目录才是这个部署已经声明过「可以写很多字节」的地方。
func blogImageCacheDir(appContainer *app.App) string {
	// Infra is the embedded pointer that holds the config; a zero-value App has it nil, and
	// App.Config() would dereference it. Checking it here is what lets the route be called with a
	// container that was never initialised.
	//
	// Infra 是持有配置的那个内嵌指针；零值的 App 里它是 nil，而 App.Config() 会解引用它。
	// 在这里检查它，才使路由可以在一个从未初始化的容器上被调用。
	if appContainer != nil && appContainer.Infra != nil {
		if cfg := appContainer.Config(); cfg != nil {
			return blogImageCacheDirFor(cfg.Storage.LocalFS.SavePath)
		}
	}
	return blogImageCacheDirFor("")
}

// blogImageCacheDirFor is the pure half of blogImageCacheDir: given a configured storage path, it
// returns where the cache lives. Split out so the decision can be tested without an application
// container — the container needs a database, and this decision needs a string.
//
// blogImageCacheDirFor 是 blogImageCacheDir 的纯函数部分：给定配置的存储路径，返回缓存所在位置。
// 拆出来是为了让这个决定可以在没有应用容器时被测试——容器需要一个数据库，而这个决定只需要一个字符串。
func blogImageCacheDirFor(savePath string) string {
	if p := strings.TrimSpace(savePath); p != "" {
		return filepath.Join(p, "blog-img-cache")
	}
	return filepath.Join("storage", "blog-img-cache")
}

// ── Negative cache ──────────────────────────────────────────────────────────────────────────
// ── 负缓存 ────────────────────────────────────────────────────────────────────────────────

// failedConversions remembers which cache keys failed recently, and when the memory expires.
//
// Without it, a file Pillow cannot open — a CMYK JPEG, an AVIF, a truncated upload — costs one
// `python3` process per request, forever. That is the difference between a page that is merely
// slow and a page that pins a CPU core.
//
// failedConversions 记住哪些缓存键最近失败过，以及这条记忆何时过期。
//
// 没有它，一个 Pillow 打不开的文件——CMYK 的 JPEG、AVIF、被截断的上传——每次请求都要一个
// `python3` 进程，永远如此。这正是「页面只是慢」与「页面钉住一个 CPU 核」的区别。
var failedConversions = struct {
	mu   sync.Mutex
	when map[string]time.Time
}{when: make(map[string]time.Time)}

// recentlyFailed reports whether key failed within the last cacheNegativeTTL.
// recentlyFailed 判断 key 是否在最近 cacheNegativeTTL 内失败过。
func recentlyFailed(key string) bool {
	failedConversions.mu.Lock()
	defer failedConversions.mu.Unlock()
	at, ok := failedConversions.when[key]
	if !ok {
		return false
	}
	if time.Since(at) > cacheNegativeTTL {
		delete(failedConversions.when, key)
		return false
	}
	return true
}

// rememberFailure records a failed conversion for key.
//
// The map is pruned when it grows, rather than on a timer: a timer would be a goroutine and a
// lifecycle to own, for a map that only ever holds the handful of files currently broken.
//
// rememberFailure 为 key 记下一次失败的转换。
//
// 表在变大时清理，而不是靠定时器：定时器意味着一个协程和一套生命周期，而这张表里永远只有当前
// 坏掉的那几个文件。
func rememberFailure(key string) {
	failedConversions.mu.Lock()
	defer failedConversions.mu.Unlock()
	if len(failedConversions.when) > 4096 {
		for k, at := range failedConversions.when {
			if time.Since(at) > cacheNegativeTTL {
				delete(failedConversions.when, k)
			}
		}
	}
	failedConversions.when[key] = time.Now()
}

// ── Shared plumbing ────────────────────────────────────────────────────────────────────────

// cacheKeyPart keeps a value safe to embed in a cache file name: only letters, digits, dash and
// underscore survive, and the result is bounded.
//
// It matters because the key is built from query parameters. A raw `v=../../etc/passwd` would
// otherwise name a path outside the cache directory.
//
// cacheKeyPart 让一个值可以安全地嵌进缓存文件名：只保留字母、数字、连字符与下划线，并限长。
//
// 这很重要，因为键由查询参数拼成。未经处理的 `v=../../etc/passwd` 否则会指向缓存目录之外的路径。
func cacheKeyPart(v string) string {
	var b strings.Builder
	for _, r := range v {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		}
		if b.Len() >= 32 {
			break
		}
	}
	return b.String()
}

// cacheControlImmutable is the header for a URL that carries a revision: the bytes behind that
// exact URL can never change, so the browser may keep them for a year without asking again.
//
// cacheControlImmutable 是携带版本号的地址所用的响应头：那个确切地址背后的字节永远不会变，
// 因此浏览器可以保留一年而不再询问。
const cacheControlImmutable = "public, max-age=31536000, immutable"

// cacheControlLegacy is the header for a URL without a revision — the ones already in the wild
// from before `v` existed. It cannot promise immutability, because it does not know which version
// it is describing, so it keeps the week-long cache those URLs have always had.
//
// cacheControlLegacy 是不带版本号的地址所用的响应头——也就是 `v` 出现之前已经在外的那些。
// 它无法承诺不可变，因为它不知道自己描述的是哪个版本，因此保持这些地址一直以来的「一周」缓存。
const cacheControlLegacy = "public, max-age=604800"

// serveCachedFile answers with a file from the cache, or reports that it is not there.
// serveCachedFile 从缓存返回文件，或报告它不在那里。
func serveCachedFile(c *gin.Context, dst, contentType, cacheControl string) bool {
	st, err := os.Stat(dst)
	if err != nil || st.Size() == 0 {
		return false
	}
	if contentType != "" {
		c.Header("Content-Type", contentType)
	}
	c.Header("Cache-Control", cacheControl)
	c.File(dst)
	return true
}

// fetchOriginal downloads the original file to a temporary path inside the cache directory.
//
// It returns the response's Content-Type so the caller can decide whether the format may be
// re-encoded at all, and the temp path so the caller can hand it to Pillow. The temp file is the
// caller's to remove.
//
// fetchOriginal 把原图下载到缓存目录内的临时路径。
//
// 它返回响应的 Content-Type，使调用方可以判断该格式能否重新编码，以及临时路径，供调用方交给
// Pillow。临时文件由调用方删除。
func fetchOriginal(original, cacheDir string) (tmpPath, contentType string, err error) {
	client := &http.Client{Timeout: 90 * time.Second}
	resp, err := client.Get(thumbOrigin() + original)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("origin status %d", resp.StatusCode)
	}

	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", "", err
	}
	// Same volume as the cache, so the rename Pillow's output goes through is atomic.
	// 与缓存同一卷，Pillow 的输出所走的 rename 才是原子的。
	tmp, err := os.CreateTemp(cacheDir, "src-*")
	if err != nil {
		return "", "", err
	}
	tmpPath = tmp.Name()
	if _, err := io.Copy(tmp, resp.Body); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return "", "", err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return "", "", err
	}
	return tmpPath, resp.Header.Get("Content-Type"), nil
}

// mayReencode reports whether a fetched file should be handed to Pillow.
//
// An animated GIF re-encoded as a still WebP loses everything that made it a GIF, and an SVG is
// already smaller and sharper than any raster of it. Both are served as they are.
//
// mayReencode 判断取回的文件是否应当交给 Pillow。
//
// 被重新编码成静态 WebP 的动图 GIF 会失去它作为 GIF 的一切，而 SVG 已经比它的任何栅格版本都更小、
// 更清晰。两者都原样投递。
func mayReencode(contentType string) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if strings.HasPrefix(ct, "image/svg") || strings.HasPrefix(ct, "image/gif") {
		return false
	}
	return true
}

// runPillow runs a Pillow script with the given arguments.
// runPillow 以给定参数运行一段 Pillow 脚本。
func runPillow(script string, args ...string) error {
	out, err := exec.Command("python3", append([]string{"-c", script}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("pillow: %v: %s", err, string(out))
	}
	return nil
}

// ── Routes ────────────────────────────────────────────────────────────────────────────────

// registerBlogThumbRoute serves downscaled covers and article body images.
//
// Both GET and HEAD are registered for each path. HEAD is not decoration: a browser that already
// has the image revalidates with HEAD, and without a route it would get a 404 and re-download
// the full file.
//
// registerBlogThumbRoute 投递缩放后的封面与文章正文图片。
//
// 两条路径都同时注册 GET 与 HEAD。HEAD 不是装饰：已经拥有该图片的浏览器会用 HEAD 重新校验，
// 没有路由时它会拿到 404 并重新下载整个文件。
func registerBlogThumbRoute(r *gin.Engine, appContainer *app.App) {
	thumb := func(c *gin.Context) { serveBlogThumb(c, appContainer) }
	img := func(c *gin.Context) { serveBlogImg(c, appContainer) }
	r.GET("/blog/thumb", thumb)
	r.HEAD("/blog/thumb", thumb)
	r.GET("/blog/img", img)
	r.HEAD("/blog/img", img)
}

// blogIsEnabled is blogEnabled with the container's absence tolerated.
//
// blogEnabled answers by writing a refusal page, and it dereferences the container's config to do
// so. That is right for a route and wrong for these two handlers, which are also called directly
// by tests: a nil container must answer "not enabled" rather than panic.
//
// blogIsEnabled 是容忍容器缺失的 blogEnabled。
//
// blogEnabled 通过写一个拒绝页来作答，为此要解引用容器的配置。对路由来说这是对的，对这两个处理器
// 来说不对——它们也会被测试直接调用：容器为 nil 时必须回答「未开启」而不是 panic。
func blogIsEnabled(c *gin.Context, appContainer *app.App) bool {
	if appContainer == nil || appContainer.Infra == nil || appContainer.Config() == nil {
		c.Status(http.StatusNotFound)
		return false
	}
	_, ok := blogEnabled(c, appContainer)
	return ok
}

// serveBlogThumb serves a downscaled cover.
// serveBlogThumb 投递缩放后的封面。
func serveBlogThumb(c *gin.Context, appContainer *app.App) {
	if !blogIsEnabled(c, appContainer) {
		return
	}
	id := strings.TrimSpace(c.Query("id"))
	token := strings.TrimSpace(c.Query("share_token"))
	if id == "" || token == "" {
		c.Status(http.StatusNotFound)
		return
	}
	fileID, err := strconv.ParseInt(id, 10, 64)
	if err != nil || fileID <= 0 {
		c.Status(http.StatusNotFound)
		return
	}
	// A stable token is verified before the cache is consulted, for the same reason as on
	// /blog/img: the cache is keyed by file id, so a cache hit would otherwise never reach the
	// origin that would have refused a forged token.
	//
	// A legacy share token is left to the origin, exactly as before: this route has served those
	// since before the stable tokens existed, and the loopback fetch still authorizes them.
	//
	// 稳定令牌在查缓存之前校验，理由与 /blog/img 相同：缓存按文件 id 建键，因此缓存命中否则
	// 永远不会到达那个本会拒绝伪造令牌的源站。
	//
	// 旧版分享令牌仍交给源站，与从前完全一致：这条路由在稳定令牌出现之前就在服务它们，
	// 而回环取图仍会为它们授权。
	if isStableBlogFileToken(token) && !blogImgTokenAuthorizes(appContainer, token, fileID) {
		c.Status(http.StatusNotFound)
		return
	}
	// The revision is part of the cache key. Without it a re-uploaded cover kept serving the old
	// thumbnail for a week — the cache was keyed by id alone, and the id does not change.
	//
	// 版本号是缓存键的一部分。没有它，重新上传的封面会继续投递旧缩略图整整一周——
	// 缓存只按 id 建键，而 id 不会变。
	rev := cacheKeyPart(c.Query("v"))
	if rev == "" {
		rev = "0"
	}
	// Only a URL that names its revision may be cached for a year. One without `v` is a URL from
	// before this change: it does not say which version it describes, so it keeps the week it
	// always had rather than a promise the route cannot keep.
	//
	// 只有指明了版本号的地址才可以缓存一年。不带 `v` 的地址来自本次改动之前：它没有说明自己描述
	// 的是哪个版本，因此保持它一直以来的「一周」，而不是一个路由无法兑现的承诺。
	cacheControl := cacheControlLegacy
	if cacheKeyPart(c.Query("v")) != "" {
		cacheControl = cacheControlImmutable
	}

	// The original URL is what the browser would have used; it is also the fallback whenever
	// downscaling is impossible, so the page never ends up with a hole where a cover was.
	//
	// 原图 URL 是浏览器本来会用的地址，也是缩略失败时的兜底，
	// 这样页面上永远不会出现一个本该有封面却被挖空的洞。
	original := "/api/share/file?id=" + url.QueryEscape(id) + "&share_token=" + url.QueryEscape(token)
	if v := c.Query("v"); v != "" {
		original += "&v=" + url.QueryEscape(v)
	}

	cacheDir := blogImageCacheDir(appContainer)
	dst := filepath.Join(cacheDir, fmt.Sprintf("%s_%s_w%d_q%d.jpg", cacheKeyPart(id), rev, blogThumbWidth, blogThumbQuality))
	if serveCachedFile(c, dst, "image/jpeg", cacheControl) {
		return
	}

	key := "thumb:" + cacheKeyPart(id) + ":" + rev
	if recentlyFailed(key) {
		c.Redirect(http.StatusFound, original)
		return
	}

	if err := buildThumb(original, dst, cacheDir); err != nil {
		// Downscaling is an optimisation; failing it must not fail the image.
		// 缩略是优化项；它失败不能让图片失败。
		rememberFailure(key)
		c.Redirect(http.StatusFound, original)
		return
	}
	serveCachedFile(c, dst, "image/jpeg", cacheControl)
}

// buildThumb downloads the original and writes a downscaled JPEG to dst.
// buildThumb 下载原图并向 dst 写出缩放后的 JPEG。
func buildThumb(original, dst, cacheDir string) error {
	tmpPath, _, err := fetchOriginal(original, cacheDir)
	if err != nil {
		return err
	}
	defer os.Remove(tmpPath)

	// Pillow rather than hand-written Go scaling: the server has Pillow 13 and the standard
	// library's nearest-neighbour resize would visibly alias a photograph.
	//
	// 用 Pillow 而不是手写 Go 缩放：服务器上有 Pillow 13，
	// 而标准库的最近邻缩放会让照片出现可见锯齿。
	const script = `import sys
from PIL import Image, ImageOps
src, dst, w, q = sys.argv[1], sys.argv[2], int(sys.argv[3]), int(sys.argv[4])
im = ImageOps.exif_transpose(Image.open(src))
im = im.convert("RGB")
im.thumbnail((w, w * 10), Image.LANCZOS)
im.save(dst, "JPEG", quality=q, optimize=True)
`
	if err := runPillow(script, tmpPath, dst, fmt.Sprint(blogThumbWidth), fmt.Sprint(blogThumbQuality)); err != nil {
		return err
	}
	if st, err := os.Stat(dst); err != nil || st.Size() == 0 {
		return fmt.Errorf("thumb not written")
	}
	return nil
}

// isStableBlogFileToken reports whether a token is one of the blog's stable file tokens rather
// than a legacy share token. The two need different treatment here: a stable token can be verified
// locally before the cache, a share token only by the origin.
//
// isStableBlogFileToken 判断令牌是博客的稳定文件令牌还是旧版分享令牌。两者在这里需要不同处理：
// 稳定令牌可以在查缓存之前本地验签，分享令牌只能交给源站。
func isStableBlogFileToken(token string) bool {
	return strings.HasPrefix(token, "bf1.")
}

// blogImgTokenAuthorizes reports whether token was minted by this deployment for this exact file.
//
// It is a signature check and nothing more: the share's status, expiry and password are checked by
// the origin the loopback fetch goes through, which is the same code path every other share URL
// uses. What must happen here is only the part a cache hit would otherwise skip — proving the
// caller holds a token for this file at all.
//
// blogImgTokenAuthorizes 判断令牌是否由本部署为这个确切文件签发。
//
// 它只做验签：分享的状态、有效期与密码由回环取图所经过的源站校验，那是每条分享地址都在用的
// 同一条代码路径。这里必须做的只是缓存命中会跳过的那部分——证明调用方确实持有这个文件的令牌。
func blogImgTokenAuthorizes(appContainer *app.App, token string, fileID int64) bool {
	if appContainer == nil || appContainer.Infra == nil || appContainer.Config() == nil {
		return false
	}
	secret := pkgapp.BlogFileTokenSecret(appContainer.Config().Security.ShareTokenKey)
	_, _, tokFileID, ok := pkgapp.ParseStableBlogFileToken(token, secret)
	return ok && tokFileID == fileID
}

// serveBlogImg serves one article body image as a 1600px q85 WebP.
//
// The query parameters are the ones the article page emits: id, share_token (a stable blog file
// token), v (the file's revision) and w (the requested maximum width). Everything about the
// response is derived from them and from the file on disk — nothing is read from the session,
// which is what lets the answer be cached for a year.
//
// serveBlogImg 把一张文章正文图片投递为 1600px q85 的 WebP。
//
// 查询参数就是文章页所发出的那些：id、share_token（稳定博客文件令牌）、v（文件版本）与 w
// （请求的最大宽度）。响应的全部内容都由它们和磁盘上的文件决定——不读任何会话状态，
// 这正是答案可以被缓存一年的原因。
func serveBlogImg(c *gin.Context, appContainer *app.App) {
	if !blogIsEnabled(c, appContainer) {
		return
	}
	id := strings.TrimSpace(c.Query("id"))
	token := strings.TrimSpace(c.Query("share_token"))
	if id == "" || token == "" {
		c.Status(http.StatusNotFound)
		return
	}
	fileID, err := strconv.ParseInt(id, 10, 64)
	if err != nil || fileID <= 0 {
		c.Status(http.StatusNotFound)
		return
	}
	// A stable token is verified before the cache is consulted, for the same reason as on
	// /blog/img: the cache is keyed by file id, so a cache hit would otherwise never reach the
	// origin that would have refused a forged token.
	//
	// A legacy share token is left to the origin, exactly as before: this route has served those
	// since before the stable tokens existed, and the loopback fetch still authorizes them.
	//
	// 稳定令牌在查缓存之前校验，理由与 /blog/img 相同：缓存按文件 id 建键，因此缓存命中否则
	// 永远不会到达那个本会拒绝伪造令牌的源站。
	//
	// 旧版分享令牌仍交给源站，与从前完全一致：这条路由在稳定令牌出现之前就在服务它们，
	// 而回环取图仍会为它们授权。
	if isStableBlogFileToken(token) && !blogImgTokenAuthorizes(appContainer, token, fileID) {
		c.Status(http.StatusNotFound)
		return
	}

	// The token is verified here, before the cache is consulted, and this is not redundant with
	// the loopback fetch.
	//
	// The cache is keyed by file id and revision — not by token — because the same file may
	// legitimately be referenced from several shares and one cached conversion should serve them
	// all. That key would also let anyone who guessed a file id read a cached image with a made-up
	// token, since a cache hit never reaches the origin that would have refused it. Verifying the
	// signature first closes exactly that: a token that was not minted by this deployment for
	// this exact file cannot reach the cache at all.
	//
	// 令牌在查缓存之前校验，这与回环取图并不重复。
	//
	// 缓存按文件 id 与版本建键——不按令牌——因为同一个文件可以合法地被多条分享引用，而一份缓存
	// 转换应当服务它们全部。但那个键也会让任何猜到文件 id 的人用一个编造的令牌读到缓存里的图片，
	// 因为缓存命中根本不会到达那个本会拒绝他的源站。先验签正好堵住这一点：
	// 不是本部署为这个确切文件签发的令牌，根本到不了缓存。
	if !blogImgTokenAuthorizes(appContainer, token, fileID) {
		c.Status(http.StatusNotFound)
		return
	}

	// w is clamped rather than rejected: a client asking for 4000 gets 1600, which is the largest
	// the column can use, and a client asking for 12 gets 200 rather than a 400 error page inside
	// an <img>.
	//
	// w 是夹取而不是拒绝：要求 4000 的客户端得到 1600——内容列能用到的最大值——要求 12 的得到 200，
	// 而不是一个出现在 <img> 里的 400 错误页。
	w := blogImgDefaultWidth
	if raw := strings.TrimSpace(c.Query("w")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			w = clampBlogImgWidth(n)
		}
	}

	rev := cacheKeyPart(c.Query("v"))
	if rev == "" {
		rev = "0"
	}
	cacheControl := cacheControlLegacy
	if cacheKeyPart(c.Query("v")) != "" {
		cacheControl = cacheControlImmutable
	}
	original := "/api/share/file?id=" + url.QueryEscape(id) + "&share_token=" + url.QueryEscape(token)
	if v := c.Query("v"); v != "" {
		original += "&v=" + url.QueryEscape(v)
	}

	cacheDir := blogImageCacheDir(appContainer)
	dst := filepath.Join(cacheDir, fmt.Sprintf("%s_%s_w%d_q%d.webp", cacheKeyPart(id), rev, w, blogImgQuality))
	if serveCachedFile(c, dst, "image/webp", cacheControl) {
		return
	}

	key := "img:" + cacheKeyPart(id) + ":" + rev + fmt.Sprintf(":w%d", w)
	if recentlyFailed(key) {
		c.Redirect(http.StatusFound, original)
		return
	}

	if err := buildBodyImage(original, dst, cacheDir, w); err != nil {
		rememberFailure(key)
		c.Redirect(http.StatusFound, original)
		return
	}
	serveCachedFile(c, dst, "image/webp", cacheControl)
}

// clampBlogImgWidth bounds a requested body-image width.
//
// It clamps rather than rejects: a client asking for 4000 gets the largest width the article
// column can use, and a client asking for 12 gets the floor — never an error page inside an <img>.
//
// clampBlogImgWidth 为一个请求的正文图片宽度夹上下界。
//
// 它夹取而不是拒绝：要求 4000 的客户端得到内容列能用到的最大宽度，要求 12 的得到下界——
// 绝不会是一个出现在 <img> 里的错误页。
func clampBlogImgWidth(w int) int {
	if w < blogImgMinWidth {
		return blogImgMinWidth
	}
	if w > blogImgMaxWidth {
		return blogImgMaxWidth
	}
	return w
}

// buildBodyImage downloads the original and writes a q85 WebP no wider than w to dst.
//
// The "never upscale" rule is the whole point of the width parameter: an image narrower than w is
// converted as it is, because enlarging it would produce a larger file that is not any clearer.
//
// buildBodyImage 下载原图并向 dst 写出宽度不超过 w 的 q85 WebP。
//
// 「绝不放大」正是宽度参数的全部意义：比 w 窄的图片原样转换，因为放大只会得到一个更大、
// 却并没有更清晰的文件。
func buildBodyImage(original, dst, cacheDir string, w int) error {
	tmpPath, contentType, err := fetchOriginal(original, cacheDir)
	if err != nil {
		return err
	}
	defer os.Remove(tmpPath)

	if !mayReencode(contentType) {
		// Signalled to the caller as a plain failure, which redirects to the original — exactly
		// the right answer for a GIF or an SVG.
		//
		// 以普通失败告知调用方，调用方随即重定向到原图——对 GIF 或 SVG 来说这正是正确答案。
		return fmt.Errorf("format %q is passed through", contentType)
	}

	// Alpha is preserved: a diagram with a transparent background is common in these notes, and
	// flattening it onto black would be a visible defect on a dark theme.
	//
	// 保留透明通道：这类笔记里带透明背景的示意图很常见，把它压到黑色上会在深色主题上成为可见缺陷。
	const script = `import sys
from PIL import Image, ImageOps
src, dst, w, q = sys.argv[1], sys.argv[2], int(sys.argv[3]), int(sys.argv[4])
im = ImageOps.exif_transpose(Image.open(src))
im.load()
has_alpha = im.mode in ("RGBA", "LA") or (im.mode == "P" and "transparency" in im.info)
im = im.convert("RGBA" if has_alpha else "RGB")
if im.width > w:
    h = max(1, round(im.height * w / im.width))
    im = im.resize((w, h), Image.LANCZOS)
im.save(dst, "WEBP", quality=q, method=6)
`
	if err := runPillow(script, tmpPath, dst, fmt.Sprint(w), fmt.Sprint(blogImgQuality)); err != nil {
		return err
	}
	if st, err := os.Stat(dst); err != nil || st.Size() == 0 {
		return fmt.Errorf("body image not written")
	}
	return nil
}

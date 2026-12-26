package routers

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
)

// The friends page's flight animation and the assets it needs.
//
// 友链页的飞行动画及它依赖的资产。
//
// The animation is a self-contained IIFE that drives a three.js r170 scene extracted from
// ocean-terminus: a seaside terminus, a train that runs in over the water, and a 3.8-second
// cinematic that ends on the station name board of the site being visited. The runtime is split
// from the scene so neither has to be re-downloaded when the other changes:
//
//	/blog/assets/warp-flight.js        the director plus the scene code, about 130 KB
//	/blog/assets/three-ocean.min.js    the tree-shaken three.js runtime, about 532 KB / 136 KB gzipped
//	/blog/assets/ocean/*.webp          sky clouds, sea ripples, caustic rays
//
// All five are content-hashed, long-cacheable (one year, immutable), and only requested after a
// card is clicked or hovered with intent — a reader who never interacts with a friend never
// downloads any of them.
//
// 动画是一个自包含的 IIFE，驱动一套从 ocean-terminus 抽出的 three.js r170 场景：海边终点站、
// 压着海面进站的列车，以及一段 3.8 秒、最后定格在目标站点名站牌上的运镜。
// 运行时与场景分开，改哪一半都不必让读者重下另一半：
//
//	/blog/assets/warp-flight.js        导演 + 场景代码，约 130 KB
//	/blog/assets/three-ocean.min.js    tree-shaking 后的 three.js 运行时，约 532 KB / gzip 后 136 KB
//	/blog/assets/ocean/*.webp          天空云层、海面波纹、焦散光线
//
// 五份都按内容哈希长缓存（一年、immutable），且只在卡片被点击或明确意图悬停后才请求——
// 从不点友链的读者一份都不会下载。
//
//go:embed assets/warp_flight.js
var blogWarpFlightJS []byte

//go:embed assets/three_ocean.min.js
var blogThreeOceanJS []byte

// The three textures were base64 blobs inside the original single-file demo. Pulling them out and
// re-encoding them as WebP cut 2.31 MB of payload down to 372 KB, and it lets them be cached
// separately from the code that samples them.
//
// 这三张贴图原本是单文件 demo 里的 base64 内嵌串。抽出来重新压成 WebP 后，2.31 MB 的负载降到
// 372 KB，而且它们可以与采样它们的代码分开缓存。
//
//go:embed assets/ocean_clouds.webp
var blogOceanClouds []byte

//go:embed assets/ocean_sea.webp
var blogOceanSea []byte

//go:embed assets/ocean_rays.webp
var blogOceanRays []byte

// The JavaScript bundles are a few hundred kilobytes uncompressed. Compressing each once at first
// request and keeping the result in memory still turns every later transfer into roughly a quarter,
// and it costs one pass at startup rather than one per reader. BestCompression rather than the
// default level: the input never changes, so the extra CPU is paid once.
//
// 两个 JS 包未压缩都有几百 KB。首次请求时各压缩一次并把结果留在内存，仍能让之后每次传输约为四分之一，
// 代价是启动时一遍压缩而不是每个读者一遍。用 BestCompression 而不是默认级别：
// 输入永不变化，因此多出的 CPU 只付一次。
var (
	blogWarpGzipOnce  sync.Once
	blogWarpGzipBody  []byte
	blogThreeGzipOnce sync.Once
	blogThreeGzipBody []byte
)

// blogGzipOf compresses src once and caches the result in dst.
// blogGzipOf 把 src 压缩一次并把结果缓存在 dst 里。
func blogGzipOf(once *sync.Once, dst *[]byte, src []byte) []byte {
	once.Do(func() {
		var buf bytes.Buffer
		zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		if err != nil {
			return
		}
		if _, err := zw.Write(src); err != nil {
			_ = zw.Close()
			return
		}
		if err := zw.Close(); err != nil {
			return
		}
		*dst = buf.Bytes()
	})
	return *dst
}

func blogWarpFlightGzip() []byte {
	return blogGzipOf(&blogWarpGzipOnce, &blogWarpGzipBody, blogWarpFlightJS)
}

func blogThreeOceanGzip() []byte {
	return blogGzipOf(&blogThreeGzipOnce, &blogThreeGzipBody, blogThreeOceanJS)
}

// blogAssetHash returns the first 10 hex characters of the SHA-256 digest of body.
// blogAssetHash 返回正文字节 SHA-256 摘要的前 10 位十六进制字符，作为内容哈希版本号。
func blogAssetHash(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])[:10]
}

// Content-hash version tokens computed once at process start. They change only when the embedded
// bytes change, so a year-long immutable cache is safe without tying URLs to process restarts.
//
// 启动时按嵌入字节计算的内容哈希版本号。只有字节真正变化时版本号才会变，
// 因此一年 immutable 缓存是安全的，也不再绑定进程启动时刻。
var (
	blogWarpFlightVer  = blogAssetHash(blogWarpFlightJS)
	blogThreeOceanVer  = blogAssetHash(blogThreeOceanJS)
	blogOceanCloudsVer = blogAssetHash(blogOceanClouds)
	blogOceanSeaVer    = blogAssetHash(blogOceanSea)
	blogOceanRaysVer   = blogAssetHash(blogOceanRays)
)

const (
	blogWarpFlightURL  = "/blog/assets/warp-flight.js"
	blogThreeOceanURL  = "/blog/assets/three-ocean.min.js"
	blogOceanCloudsURL = "/blog/assets/ocean/clouds.webp"
	blogOceanSeaURL    = "/blog/assets/ocean/sea.webp"
	blogOceanRaysURL   = "/blog/assets/ocean/rays.webp"
)

func blogAssetETag(ver string) string {
	return `"` + ver + `"`
}

func blogAssetGzipETag(ver string) string {
	return `"` + ver + `-gzip"`
}

// blogIfNoneMatch reports whether an If-None-Match header matches etag using weak comparison.
// blogIfNoneMatch 按弱比较规则判断 If-None-Match 是否命中当前 ETag。
func blogIfNoneMatch(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "" {
		return false
	}
	if header == "*" {
		return true
	}
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		part = strings.TrimPrefix(part, "W/")
		if part == etag || part == "*" {
			return true
		}
	}
	return false
}

// blogServeJSScript writes one of the animation bundles.
//
// The URL carries a content hash, so the response is immutable for one year. ETag/If-None-Match
// and HEAD are supported, and gzip is served only when the client advertises it.
//
// blogServeJSScript 下发其中一个动画包。
//
// URL 携带内容哈希，因此可按一年 immutable 缓存；支持 ETag/If-None-Match 与 HEAD，
// 且仅在客户端声明支持 gzip 时下发预压缩体。
func blogServeJSScript(c *gin.Context, body, compressed []byte, ver string) {
	useGzip := strings.Contains(c.GetHeader("Accept-Encoding"), "gzip") && len(compressed) > 0
	etag := blogAssetETag(ver)
	if useGzip {
		etag = blogAssetGzipETag(ver)
	}
	c.Header("Content-Type", "application/javascript; charset=utf-8")
	c.Header("Cache-Control", blogAssetCacheControl)
	c.Header("Vary", "Accept-Encoding")
	c.Header("ETag", etag)
	if blogIfNoneMatch(c.GetHeader("If-None-Match"), etag) {
		c.Status(http.StatusNotModified)
		return
	}
	payload := body
	if useGzip {
		c.Header("Content-Encoding", "gzip")
		payload = compressed
	}
	if c.Request.Method == http.MethodHead {
		c.Header("Content-Length", strconv.Itoa(len(payload)))
		c.Status(http.StatusOK)
		return
	}
	c.Status(http.StatusOK)
	_, _ = c.Writer.Write(payload)
}

// blogServeWebP writes one of the scene textures.
//
// No gzip: WebP is already entropy-coded, so re-compressing it would spend CPU per request to make
// the payload slightly larger.
//
// blogServeWebP 下发其中一张场景贴图。
//
// 不走 gzip：WebP 本身已是熵编码，再压一次只会每个请求白花 CPU、还把体积略微变大。
func blogServeWebP(c *gin.Context, body []byte, ver string) {
	etag := blogAssetETag(ver)
	c.Header("Content-Type", "image/webp")
	c.Header("Cache-Control", blogAssetCacheControl)
	c.Header("ETag", etag)
	if blogIfNoneMatch(c.GetHeader("If-None-Match"), etag) {
		c.Status(http.StatusNotModified)
		return
	}
	if c.Request.Method == http.MethodHead {
		c.Header("Content-Length", strconv.Itoa(len(body)))
		c.Status(http.StatusOK)
		return
	}
	c.Status(http.StatusOK)
	_, _ = c.Writer.Write(body)
}

// registerBlogFlightRoutes serves the animation bundles and the scene textures.
//
// Every route lives in the blog group so the visit recorder sees it; all of them are behind the
// blog switch, so turning the blog off also stops the animation being fetchable.
//
// registerBlogFlightRoutes 提供动画包与场景贴图。
//
// 所有路由都在博客组里，因此访问记录器能看到它们；它们都受博客开关约束，
// 关闭博客也就关闭了动画的可取性。
func registerBlogFlightRoutes(r *gin.RouterGroup, appContainer *app.App) {
	jsAssets := []struct {
		path       string
		body       []byte
		compressed []byte
		ver        string
	}{
		{blogWarpFlightURL, blogWarpFlightJS, blogWarpFlightGzip(), blogWarpFlightVer},
		{blogThreeOceanURL, blogThreeOceanJS, blogThreeOceanGzip(), blogThreeOceanVer},
	}
	for _, asset := range jsAssets {
		asset := asset
		handler := func(c *gin.Context) {
			if _, ok := blogEnabled(c, appContainer); !ok {
				return
			}
			blogServeJSScript(c, asset.body, asset.compressed, asset.ver)
		}
		r.GET(asset.path, handler)
		r.HEAD(asset.path, handler)
	}

	webpAssets := []struct {
		path string
		body []byte
		ver  string
	}{
		{blogOceanCloudsURL, blogOceanClouds, blogOceanCloudsVer},
		{blogOceanSeaURL, blogOceanSea, blogOceanSeaVer},
		{blogOceanRaysURL, blogOceanRays, blogOceanRaysVer},
	}
	for _, asset := range webpAssets {
		asset := asset
		handler := func(c *gin.Context) {
			if _, ok := blogEnabled(c, appContainer); !ok {
				return
			}
			blogServeWebP(c, asset.body, asset.ver)
		}
		r.GET(asset.path, handler)
		r.HEAD(asset.path, handler)
	}
}

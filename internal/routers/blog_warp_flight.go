package routers

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"net/http"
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
//	/blog/assets/warp-flight.js        the director plus the scene code, about 135 KB
//	/blog/assets/three-ocean.min.js    the three.js runtime, about 705 KB / 175 KB gzipped
//	/blog/assets/ocean/*.webp          sky clouds, sea ripples, caustic rays
//
// All five are long-cacheable and only requested after a card is clicked — a reader who never
// clicks a friend never downloads any of them.
//
// 动画是一个自包含的 IIFE，驱动一套从 ocean-terminus 抽出的 three.js r170 场景：海边终点站、
// 压着海面进站的列车，以及一段 3.8 秒、最后定格在目标站点名站牌上的运镜。
// 运行时与场景分开，改哪一半都不必让读者重下另一半：
//
//	/blog/assets/warp-flight.js        导演 + 场景代码，约 135 KB
//	/blog/assets/three-ocean.min.js    three.js 运行时，约 705 KB / gzip 后 175 KB
//	/blog/assets/ocean/*.webp          天空云层、海面波纹、焦散光线
//
// 五份都可长缓存，且只在卡片被点击后才请求——从不点友链的读者一份都不会下载。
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

const (
	blogWarpFlightURL  = "/blog/assets/warp-flight.js"
	blogThreeOceanURL  = "/blog/assets/three-ocean.min.js"
	blogOceanCloudsURL = "/blog/assets/ocean/clouds.webp"
	blogOceanSeaURL    = "/blog/assets/ocean/sea.webp"
	blogOceanRaysURL   = "/blog/assets/ocean/rays.webp"
)

// blogServeJSScript writes one of the animation bundles.
//
// The page appends ?v=<process start> to these URLs, so a deployment can be cached as immutable
// without ever serving yesterday's bundle after a restart.
//
// blogServeJSScript 下发其中一个动画包。
//
// 页面会在这些 URL 后追加 ?v=<进程启动时刻>，因此部署后可以按 immutable 缓存，
// 重启后也绝不会继续提供昨天的包。
func blogServeJSScript(c *gin.Context, body, compressed []byte) {
	c.Header("Content-Type", "application/javascript; charset=utf-8")
	c.Header("Cache-Control", "public, max-age=604800, immutable")
	c.Header("Vary", "Accept-Encoding")
	if strings.Contains(c.GetHeader("Accept-Encoding"), "gzip") && len(compressed) > 0 {
		c.Header("Content-Encoding", "gzip")
		c.Status(http.StatusOK)
		_, _ = c.Writer.Write(compressed)
		return
	}
	c.Status(http.StatusOK)
	_, _ = c.Writer.Write(body)
}

// blogServeWebP writes one of the scene textures.
//
// No gzip: WebP is already entropy-coded, so re-compressing it would spend CPU per request to make
// the payload slightly larger.
//
// blogServeWebP 下发其中一张场景贴图。
//
// 不走 gzip：WebP 本身已是熵编码，再压一次只会每个请求白花 CPU、还把体积略微变大。
func blogServeWebP(c *gin.Context, body []byte) {
	c.Header("Content-Type", "image/webp")
	c.Header("Cache-Control", "public, max-age=604800, immutable")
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
	r.GET(blogWarpFlightURL, func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		blogServeJSScript(c, blogWarpFlightJS, blogWarpFlightGzip())
	})

	r.GET(blogThreeOceanURL, func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		blogServeJSScript(c, blogThreeOceanJS, blogThreeOceanGzip())
	})

	for _, asset := range []struct {
		path string
		body []byte
	}{
		{blogOceanCloudsURL, blogOceanClouds},
		{blogOceanSeaURL, blogOceanSea},
		{blogOceanRaysURL, blogOceanRays},
	} {
		asset := asset
		r.GET(asset.path, func(c *gin.Context) {
			if _, ok := blogEnabled(c, appContainer); !ok {
				return
			}
			blogServeWebP(c, asset.body)
		})
	}
}

package routers

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"net/http"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
)

// The default share card.
//
// Every page used to share without a picture when the note declared no cover: the meta tag was
// simply absent, and a link to the site rendered as a grey rectangle in every chat client. A
// generated card fixes that without asking the owner to design one, and without a font file:
// the drawing is pure geometry, so it renders identically on every platform and cannot fail on
// a host with no fonts installed.
//
// 默认分享卡。
//
// 过去笔记没有声明封面时，每个页面分享出去都没有图：meta 标签干脆缺席，站点链接在任何聊天
// 客户端里都渲染成一块灰矩形。一张生成的卡片解决了这个问题，既不需要站主去设计一张，也不需要
// 字体文件：画面是纯几何，因此在每个平台上渲染一致，也不会在没有安装字体的主机上失败。

const (
	blogOGDefaultPath   = "/blog/og-default.png"
	blogOGDefaultWidth  = 1200
	blogOGDefaultHeight = 630
)

// Palette: rice-paper warm white, ink blue-grey, and a muted seal red.
//
// 配色：宣纸暖白、墨青灰、以及一枚低饱和的印章红。
var (
	blogOGPaper = color.RGBA{R: 0xF7, G: 0xF4, B: 0xEC, A: 0xFF}
	blogOGInk   = color.RGBA{R: 0x2C, G: 0x3A, B: 0x3B, A: 0xFF}
	blogOGSeal  = color.RGBA{R: 0xA8, G: 0x3A, B: 0x2C, A: 0xFF}
	blogOGMist  = color.RGBA{R: 0xDE, G: 0xDA, B: 0xCE, A: 0xFF}
)

var (
	blogOGOnce sync.Once
	blogOGPNG  []byte
)

// blogOGDefaultPNG returns the generated card, building it on first use.
// blogOGDefaultPNG 返回生成的卡片，首次使用时构建。
func blogOGDefaultPNG() []byte {
	blogOGOnce.Do(func() {
		img := renderBlogOGDefault()
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			// A PNG encoder failure on an in-memory RGBA image is not a realistic state, but
			// returning an empty body is still better than panicking at startup.
			// 对一张内存里的 RGBA 图，PNG 编码失败不是现实状态，但返回空正文仍比在启动时 panic 好。
			return
		}
		blogOGPNG = buf.Bytes()
	})
	return blogOGPNG
}

// renderBlogOGDefault draws the card: a rice-paper field, an ink frame, an enso circle and a
// seal-like square. No text is drawn — text would need a font, and a font would make the output
// depend on the host.
//
// renderBlogOGDefault 绘制卡片：宣纸底、墨青边框、一笔圆相与印章感的方块。不绘制文字——
// 文字需要字体，而字体会让输出依赖主机。
func renderBlogOGDefault() *image.RGBA {
	w, h := blogOGDefaultWidth, blogOGDefaultHeight
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: blogOGPaper}, image.Point{}, draw.Src)

	// Paper grain: one very faint horizontal line every six pixels. At this contrast it reads as
	// texture rather than as stripes, and it costs one pass over the image at startup.
	//
	// 纸纹：每六像素一条极淡的横线。在这个对比度下它读作纹理而不是条纹，代价是启动时扫一遍图。
	grain := color.RGBA{R: 0xEE, G: 0xEA, B: 0xDF, A: 0xFF}
	for y := 0; y < h; y += 6 {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, grain)
		}
	}

	// Double frame, inset from the edge. The outer line is heavier; the inner one is a hairline
	// and does not meet the corners, which is what gives the card its printed, mounted look.
	//
	// 双线边框，从边缘向内收。外线重，内线细且不与四角相接——这正是卡片那种装裱过的印刷感。
	drawRectOutline(img, 48, 48, w-48, h-48, 3, blogOGInk)
	drawRectOutline(img, 64, 64, w-64, h-64, 1, blogOGMist)

	// The enso: an open circle drawn as a thick stroke with a deliberate gap at the top right.
	// A closed circle reads as a logo; an open one reads as a brush mark.
	//
	// 圆相：一个在右上方刻意留缺口的粗圆。闭合的圆读作标志，开口的圆读作一笔。
	drawEnso(img, 820, 300, 168, 5, blogOGInk)

	// The seal: a small red square with two crossing bars, placed on the lower left like a
	// collector's stamp. It is geometry, not a glyph, so it carries no meaning that could be
	// misread in another language.
	//
	// 印章：一枚小红方，内含两道交叉短线，放在左下角如同藏印。它是几何而不是字形，
	// 因此不会在另一种语言里被误读。
	sealX, sealY, sealSize := 140, 400, 104
	draw.Draw(img, image.Rect(sealX, sealY, sealX+sealSize, sealY+sealSize),
		&image.Uniform{C: blogOGSeal}, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(sealX+8, sealY+8, sealX+sealSize-8, sealY+sealSize-8),
		&image.Uniform{C: blogOGPaper}, image.Point{}, draw.Src)
	drawRectOutline(img, sealX+8, sealY+8, sealX+sealSize-8, sealY+sealSize-8, 4, blogOGSeal)
	// Two bars: a vertical and a horizontal, both stopping short of the frame.
	//
	// 两道短线：一竖一横，都不触到内框。
	draw.Draw(img, image.Rect(sealX+sealSize/2-4, sealY+26, sealX+sealSize/2+4, sealY+sealSize-26),
		&image.Uniform{C: blogOGSeal}, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(sealX+26, sealY+sealSize/2-4, sealX+sealSize-26, sealY+sealSize/2+4),
		&image.Uniform{C: blogOGSeal}, image.Point{}, draw.Src)

	// A short rule under the circle, the visual equivalent of a caption line without text.
	//
	// 圆下方的一道短线，相当于没有文字的说明行。
	draw.Draw(img, image.Rect(652, 500, 988, 503), &image.Uniform{C: blogOGInk}, image.Point{}, draw.Src)

	return img
}

// drawRectOutline draws a rectangle border of the given thickness inside the given bounds.
// drawRectOutline 在给定边界内绘制指定粗细的矩形边框。
func drawRectOutline(img *image.RGBA, x0, y0, x1, y1, thickness int, c color.RGBA) {
	if thickness < 1 {
		thickness = 1
	}
	uniform := &image.Uniform{C: c}
	draw.Draw(img, image.Rect(x0, y0, x1, y0+thickness), uniform, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(x0, y1-thickness, x1, y1), uniform, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(x0, y0, x0+thickness, y1), uniform, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(x1-thickness, y0, x1, y1), uniform, image.Point{}, draw.Src)
}

// drawEnso draws a circle stroke with a gap between roughly 20° and 55°, measured clockwise from
// the top. Points are tested by distance rather than by a line algorithm so the stroke keeps an
// even width in every direction.
//
// drawEnso 绘制一段带缺口的圆形笔画，缺口约在从正上方顺时针 20° 到 55° 之间。
// 用距离判定而不是画线算法，使笔画在每个方向上都保持均匀宽度。
func drawEnso(img *image.RGBA, cx, cy, radius, thickness int, c color.RGBA) {
	outer := radius + thickness/2
	inner := radius - thickness/2
	outer2, inner2 := outer*outer, inner*inner
	for y := cy - outer; y <= cy+outer; y++ {
		for x := cx - outer; x <= cx+outer; x++ {
			dx, dy := x-cx, y-cy
			d2 := dx*dx + dy*dy
			if d2 > outer2 || d2 < inner2 {
				continue
			}
			// atan2 with screen coordinates: 0° points right, 90° points down. The gap is placed
			// at the top right, which is where a brush lifts.
			// 屏幕坐标下的 atan2：0° 朝右，90° 朝下。缺口放在右上方，也就是笔锋提起的位置。
			angle := math.Atan2(float64(dy), float64(dx)) * 180 / math.Pi
			if angle >= -70 && angle <= -35 {
				continue
			}
			img.SetRGBA(x, y, c)
		}
	}
}

// blogDefaultOGImage is the absolute address of the generated card.
// blogDefaultOGImage 是生成卡片的绝对地址。
func blogDefaultOGImage(base string) string {
	return strings.TrimRight(base, "/") + blogOGDefaultPath
}

// blogOGImageOr returns the article's own cover when it has a usable still image, else the
// site's generated card.
//
// blogOGImageOr 在文章有可用静图时返回它自己的封面，否则返回站点生成的卡片。
func blogOGImageOr(base string, cover *dto.BlogCoverDTO) string {
	if img := blogShareImage(base, cover); img != "" {
		return img
	}
	return blogDefaultOGImage(base)
}

// registerBlogOGDefaultRoute serves the generated card, with HEAD registered explicitly because
// gin does not answer HEAD from a GET route.
//
// registerBlogOGDefaultRoute 提供生成的卡片；HEAD 显式注册，因为 gin 不会用 GET 路由回答 HEAD。
func registerBlogOGDefaultRoute(r *gin.RouterGroup, appContainer *app.App) {
	serve := func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		body := blogOGDefaultPNG()
		if len(body) == 0 {
			c.Status(http.StatusInternalServerError)
			return
		}
		c.Header("Content-Type", "image/png")
		c.Header("Cache-Control", "public, max-age=604800")
		c.Status(http.StatusOK)
		_, _ = c.Writer.Write(body)
	}
	r.GET(blogOGDefaultPath, serve)
	r.HEAD(blogOGDefaultPath, serve)
}

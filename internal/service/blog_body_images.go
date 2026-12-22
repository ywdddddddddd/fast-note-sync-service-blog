package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What a body image looks like today, measured on a published article:
//
//	<img src="/api/share/file?id=3388&share_token=…" alt="…" width="391" />
//
// The author wrote a width and nothing states the height, so until the file arrives the image is
// 391 × 0 and everything under it moves down when it does. That article embeds fifteen images.
// All fifteen are also fetched at load, though a reader who leaves after the second paragraph
// never sees the other thirteen.
//
// This file supplies the three things an <img> needs for that: loading="lazy" below the first
// image, decoding="async", and a width/height pair a browser can derive an aspect ratio from.
// The author's own numbers always win; the file only supplies what is missing.
//
// 现在正文图片的样子，在一篇已发布文章上实测：
//
//	<img src="/api/share/file?id=3388&share_token=…" alt="…" width="391" />
//
// 作者写了宽度，而没有任何地方说明高度，于是在文件到达之前这张图是 391 × 0，
// 文件一到，它下面的内容整体下移。那篇文章嵌了十五张图。
// 这十五张也全都在加载时请求，尽管读到第二段就离开的读者永远不会看到后十三张。
//
// 本文件提供 <img> 为此需要的三样东西：首图之后的 loading="lazy"、decoding="async"，
// 以及一对能让浏览器推出宽高比的 width/height。作者自己写的数字永远优先，这里只补缺的。

// sharedFileURLPrefix is how every rewriter in GetSharedNote addresses a body image. It is what
// tells a body image apart from the site's own <img> tags (the brand mark, friend avatars).
//
// blogImageURLPrefix is the same thing for the blog's double track: the <img> an article carries
// points at /blog/img (the cached 1600px WebP) and keeps the untouched original in
// data-origin-src. Both prefixes are body images, and both need the same width/height/lazy
// treatment — a body image that skipped it would be the one that shifts the page.
//
// sharedFileURLPrefix 是 GetSharedNote 里每个改写函数引用正文图片的固定前缀。
// 正文图片与站点自己的 <img>（品牌标记、友链头像）靠它区分。
//
// blogImageURLPrefix 是博客双轨上的同一件事：文章携带的 <img> 指向 /blog/img（缓存的 1600px WebP），
// 并把未处理的原图放在 data-origin-src 里。两个前缀都是正文图片，都需要同样的
// 宽/高/懒加载处理——漏掉的那一张正好就是会让页面抖动的。
const (
	sharedFileURLPrefix = "/api/share/file?id="
	blogImageURLPrefix  = "/blog/img?id="
)

// imageDims is a pixel size as a browser shows it.
// imageDims 是浏览器显示时的像素尺寸。
type imageDims struct{ W, H int }

// sane reports whether the size is one a picture can have. A header past the limit is a corrupt
// file, and a corrupt file must not reserve a box on the page.
//
// sane 回答这是不是一张图片可能有的尺寸。超出上限的文件头是损坏文件，而损坏文件不该在页面上占位。
func (d imageDims) sane() bool {
	return d.W > 0 && d.H > 0 && d.W <= imageDimMax && d.H <= imageDimMax
}

// How much of a file is read before giving up on finding its size. A JPEG keeps its frame header
// after the EXIF block and colour profile, and a camera profile with an embedded preview can run
// to tens of kilobytes, so the first round is a header's worth and the later ones exist for the odd
// file that keeps going. A file smaller than a round ends the search: there is nothing left to read.
//
// 为找出尺寸最多读文件的多少。JPEG 的帧头在 EXIF 与色彩配置文件之后，
// 而带内嵌预览的相机配置文件可达几十 KB，所以第一轮只读一个头部的大小，后面几轮是为个别更长的文件准备的。
// 文件比一轮还小就意味着搜索结束：没有剩下可读的了。
const (
	imageHeaderFirst = 64 << 10
	imageHeaderMore  = 1 << 20
	imageHeaderMax   = 32 << 20

	// imageDimMax is the largest width or height believed from a header.
	// imageDimMax 是从文件头里愿意相信的最大边长。
	imageDimMax = 100000
)

// decodeImageDims reads the pixel size out of an image header without decoding a pixel. ok is
// false for whatever it does not know — an SVG, an AVIF, a truncated file — and the caller then
// leaves that image as it is today.
//
// decodeImageDims 从图片头里读出像素尺寸，不解码任何一个像素。对它不认识的东西（SVG、AVIF、被截断的文件）
// 返回 ok=false，调用方于是让那张图保持现状。
func decodeImageDims(b []byte) (imageDims, bool) {
	// WebP and BMP have no decoder in the standard library; both keep the size in a fixed spot.
	// WebP 与 BMP 标准库里没有解码器，但两者的尺寸都在固定位置。
	if d, ok := webpDims(b); ok {
		return d, d.sane()
	}
	if d, ok := bmpDims(b); ok {
		return d, d.sane()
	}

	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return imageDims{}, false
	}
	d := imageDims{cfg.Width, cfg.Height}
	if !d.sane() {
		return imageDims{}, false
	}
	// A browser turns a JPEG by its EXIF orientation before showing it, so the size a page should
	// keep free is the turned one. A phone held sideways stores landscape pixels and says so here.
	//
	// 浏览器展示 JPEG 之前会按 EXIF 方向把它转正，所以页面该留出的尺寸是转正后的。
	// 横握手机拍的照片以横向像素存储，并在这里注明。
	if jpegExifRotated(b) {
		d.W, d.H = d.H, d.W
	}
	return d, true
}

// readImageDims opens path and finds the size of the image in it.
// readImageDims 打开 path，找出其中图片的尺寸。
func readImageDims(path string) (imageDims, bool) {
	f, err := os.Open(path)
	if err != nil {
		return imageDims{}, false
	}
	defer f.Close()

	var buf []byte
	for _, limit := range []int64{imageHeaderFirst, imageHeaderMore, imageHeaderMax} {
		// The file position carries over, so each round reads only what the last one did not.
		// 文件位置是延续的，每一轮只读上一轮没读到的部分。
		chunk, err := io.ReadAll(io.LimitReader(f, limit-int64(len(buf))))
		buf = append(buf, chunk...)
		if d, ok := decodeImageDims(buf); ok {
			return d, true
		}
		if err != nil || int64(len(buf)) < limit {
			return imageDims{}, false
		}
	}
	return imageDims{}, false
}

// webpDims reads the canvas size out of a WebP header (RFC 9649, §2). All three layouts put it
// within the first thirty bytes; everything after that is compressed data.
//
// webpDims 从 WebP 文件头读出画布尺寸（RFC 9649 §2）。三种布局都把它放在前三十字节内，
// 之后全是压缩数据。
func webpDims(b []byte) (imageDims, bool) {
	// 12 bytes of RIFF header, then the first chunk's four-character type.
	// RIFF 头 12 字节，之后是第一个块的四字符类型。
	if len(b) < 16 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		return imageDims{}, false
	}
	one := func(lo, mid, hi byte) int { return 1 + int(lo) + int(mid)<<8 + int(hi)<<16 }
	switch string(b[12:16]) {
	case "VP8X": // extended: flags, reserved, then width-1 and height-1 as 24-bit little-endian
		if len(b) < 30 {
			return imageDims{}, false
		}
		return imageDims{one(b[24], b[25], b[26]), one(b[27], b[28], b[29])}, true
	case "VP8 ": // lossy: a three-byte frame tag, the start code, then two 14-bit sizes
		if len(b) < 30 || b[23] != 0x9d || b[24] != 0x01 || b[25] != 0x2a {
			return imageDims{}, false
		}
		return imageDims{
			int(binary.LittleEndian.Uint16(b[26:28]) & 0x3fff),
			int(binary.LittleEndian.Uint16(b[28:30]) & 0x3fff),
		}, true
	case "VP8L": // lossless: a signature byte, then width-1 and height-1 as two 14-bit fields
		if len(b) < 25 || b[20] != 0x2f {
			return imageDims{}, false
		}
		bits := binary.LittleEndian.Uint32(b[21:25])
		return imageDims{1 + int(bits&0x3fff), 1 + int((bits>>14)&0x3fff)}, true
	}
	return imageDims{}, false
}

// bmpDims reads the size out of a BMP header. The height is signed: negative means the rows are
// stored top-down, and the magnitude is still the height.
//
// bmpDims 从 BMP 文件头读出尺寸。高度是带符号的：负数表示行是从上往下存的，其绝对值仍是高度。
func bmpDims(b []byte) (imageDims, bool) {
	if len(b) < 26 || b[0] != 'B' || b[1] != 'M' {
		return imageDims{}, false
	}
	le := binary.LittleEndian
	// BITMAPCOREHEADER (12 bytes) counts in 16 bits; every later header starts with 32-bit fields.
	// BITMAPCOREHEADER（12 字节）用 16 位计数；之后的所有头部都以 32 位字段开始。
	if le.Uint32(b[14:18]) < 40 {
		return imageDims{int(le.Uint16(b[18:20])), int(le.Uint16(b[20:22]))}, true
	}
	w, h := int32(le.Uint32(b[18:22])), int32(le.Uint32(b[22:26]))
	if h < 0 {
		h = -h
	}
	return imageDims{int(w), int(h)}, true
}

// jpegExifRotated reports whether a JPEG's EXIF orientation says the stored pixels must be turned
// a quarter turn to display. Orientation 5 to 8 is a quarter or three-quarter turn; 2 to 4 are
// mirrors and a half turn, which keep the width and the height.
//
// Anything unparsed reads as "not rotated": the fallback is the size as stored, which is what
// every image without an EXIF block gets anyway.
//
// jpegExifRotated 回答 JPEG 的 EXIF 方向是否说明存储的像素需要转四分之一圈才能展示。
// 方向 5 到 8 是转四分之一圈或四分之三圈；2 到 4 是镜像与转半圈，宽高不变。
//
// 解析不出来的一律按「未旋转」处理：兜底值就是存储时的尺寸，也是所有不带 EXIF 的图片本来得到的值。
func jpegExifRotated(b []byte) bool {
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return false
	}
	for i := 2; i+4 <= len(b); {
		if b[i] != 0xFF {
			return false
		}
		marker := b[i+1]
		// Standalone markers carry no length field: fill bytes, RSTn, TEM.
		// 独立标记没有长度字段：填充字节、RSTn、TEM。
		if marker == 0xFF || marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			i += 2
			continue
		}
		// The scan data has begun, or the file has ended: no EXIF is coming after this.
		// 扫描数据已经开始，或者文件已结束：这之后不会再有 EXIF。
		if marker == 0xDA || marker == 0xD9 {
			return false
		}
		size := int(b[i+2])<<8 | int(b[i+3])
		if size < 2 {
			return false
		}
		end := i + 2 + size
		if end > len(b) {
			end = len(b)
		}
		// The header read stops wherever the file does, so a segment can be cut off anywhere,
		// including inside its own length field.
		//
		// 读文件头的操作停在文件停下的地方，所以一段可以在任何位置被截断，包括它自己的长度字段内部。
		if end < i+4 {
			return false
		}
		if marker == 0xE1 && bytes.HasPrefix(b[i+4:end], []byte("Exif\x00\x00")) {
			return exifOrientationRotated(b[i+10 : end])
		}
		i += 2 + size
	}
	return false
}

// exifOrientationRotated reads orientation tag 0x0112 out of the first IFD of a TIFF structure.
//
// exifOrientationRotated 从 TIFF 结构的第一个 IFD 里读方向标签 0x0112。
func exifOrientationRotated(tiff []byte) bool {
	if len(tiff) < 8 {
		return false
	}
	var bo binary.ByteOrder
	switch string(tiff[0:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return false
	}
	if bo.Uint16(tiff[2:4]) != 42 {
		return false
	}
	// Offsets count from the start of the TIFF header, not from the start of the file.
	// 偏移量从 TIFF 头的开头算起，而不是从文件开头。
	off := int(bo.Uint32(tiff[4:8]))
	if off < 8 || off+2 > len(tiff) {
		return false
	}
	n := int(bo.Uint16(tiff[off : off+2]))
	if n > 512 {
		return false
	}
	for k := 0; k < n; k++ {
		e := off + 2 + k*12
		if e+12 > len(tiff) {
			return false
		}
		if bo.Uint16(tiff[e:e+2]) != 0x0112 {
			continue
		}
		// A SHORT with count 1 is stored in the first two bytes of the four-byte value field.
		// 计数为 1 的 SHORT 存在四字节值域的前两个字节里。
		o := int(bo.Uint16(tiff[e+8 : e+10]))
		return o >= 5 && o <= 8
	}
	return false
}

// bodyImageEntry is what is remembered about one image file between two renders.
// bodyImageEntry 是两次渲染之间记住的关于一个图片文件的信息。
type bodyImageEntry struct {
	savePath string
	size     int64
	modTime  time.Time
	dims     imageDims
	// known is false for a file whose size could not be read — an SVG, an AVIF — and is
	// remembered too, so an unsupported file is not reopened on every render.
	//
	// 读不出尺寸的文件（SVG、AVIF）known 为 false，并且同样被记住，
	// 这样不支持的文件不会在每次渲染时被重新打开。
	known bool
}

// bodyImageCache is zero-value usable: the service is built field by field in the unit tests.
// bodyImageCache 零值即可用：单元测试里服务是逐个字段拼出来的。
type bodyImageCache struct {
	mu    sync.Mutex
	known map[int64]*bodyImageEntry
	order []int64
}

const bodyImageCacheMaxEntries = 8192

// bodyImageDims returns the size a page should keep free for the file behind a share-file URL.
//
// A warm render costs one os.Stat per image, no database round trip. The stat is what keeps the
// answer honest: the size is measured again as soon as the file on disk is not the one that was
// measured, so a re-uploaded picture never keeps the box of the old one.
//
// bodyImageDims 返回页面应为分享文件 URL 背后那个文件留出的尺寸。
//
// 热渲染每张图只花一次 os.Stat，不走数据库。这次 stat 是答案可靠的原因：
// 磁盘上的文件一旦不是量过的那个，就重新量，所以重新上传的图片不会沿用旧图的占位。
func (s *shareService) bodyImageDims(ctx context.Context, uid, id int64) (imageDims, bool) {
	c := &s.bodyImages
	c.mu.Lock()
	e := c.known[id]
	c.mu.Unlock()

	if e != nil {
		st, err := os.Stat(e.savePath)
		if err != nil {
			// Still missing. Nothing new can be learned about it without asking the database on
			// every render, and a file that is not there is a broken image either way.
			//
			// 仍然不存在。不在每次渲染时问数据库就无从得知新情况，
			// 而一个不在那儿的文件反正都是一张裂图。
			return e.dims, e.known
		}
		if st.Size() == e.size && st.ModTime().Equal(e.modTime) {
			return e.dims, e.known
		}
		// Changed on disk: measure it again.
		// 磁盘上变了：重新量。
	}

	file, err := s.fileRepo.GetByID(ctx, id, uid)
	if err != nil || file == nil || file.SavePath == "" {
		// Nothing to remember from a failed lookup: the row may simply not be committed yet.
		// 查询失败就没有可记住的东西：那一行可能只是还没提交。
		return imageDims{}, false
	}
	e = &bodyImageEntry{savePath: file.SavePath}
	if st, err := os.Stat(file.SavePath); err == nil {
		e.size, e.modTime = st.Size(), st.ModTime()
		e.dims, e.known = readImageDims(file.SavePath)
	}

	c.mu.Lock()
	if c.known == nil {
		c.known = make(map[int64]*bodyImageEntry)
	}
	if _, exists := c.known[id]; !exists {
		c.order = append(c.order, id)
	}
	c.known[id] = e
	for len(c.known) > bodyImageCacheMaxEntries {
		if len(c.order) > 0 {
			oldest := c.order[0]
			c.order = c.order[1:]
			delete(c.known, oldest)
			continue
		}
		for k := range c.known {
			delete(c.known, k)
			break
		}
	}
	if len(c.order) == 0 {
		c.order = nil
	}
	c.mu.Unlock()
	return e.dims, e.known
}

// tuneBodyImages is the rendering-side half: it walks the finished body and hands each body image
// its attributes.
//
// It runs on HTML rather than on the Markdown, because an image reaches the body by three
// different syntaxes — ![[x.jpg|600]], ![600](x.jpg), and an <img> the author wrote — and after
// rendering they are all the same tag.
//
// It accepts both of the URLs the pipeline emits: /api/share/file (the share page) and /blog/img
// (the article's cached WebP). The second one is what makes the article's images measurable at
// all, and it is also the one that must keep its data-origin-src untouched — that attribute is
// the lightbox's source for the full-quality file, not the browser's.
//
// tuneBodyImages 是渲染侧的那一半：走一遍生成好的正文，把属性交给每张正文图片。
//
// 它作用在 HTML 而不是 Markdown 上，因为图片进入正文有三种不同写法——![[x.jpg|600]]、![600](x.jpg)
// 以及作者自己写的 <img>——渲染之后它们都是同一种标签。
//
// 它接受管线发出的两种地址：/api/share/file（分享页）与 /blog/img（文章的缓存 WebP）。
// 后者才是文章的图片能被量出尺寸的原因，也正是必须原样保留 data-origin-src 的那一种——
// 那个属性是灯箱取全画质文件的来源，不是浏览器的。
func (s *shareService) tuneBodyImages(ctx context.Context, uid int64, html string) string {
	// A service with no file repository (the unit tests) has nothing to look sizes up with, and a
	// body without a body image has nothing to tune: both are returned untouched.
	//
	// 没有文件仓库的服务（单元测试）无从查尺寸，没有正文图片的正文也没有可调的：两者都原样返回。
	if s.fileRepo == nil || !hasBodyImage(html) {
		return html
	}
	return tuneBodyImageTags(html, func(id int64) (imageDims, bool) {
		return s.bodyImageDims(ctx, uid, id)
	})
}

// hasBodyImage reports whether html references a body image at all.
// hasBodyImage 回答 html 是否引用了任何正文图片。
func hasBodyImage(html string) bool {
	return strings.Contains(html, sharedFileURLPrefix) || strings.Contains(html, blogImageURLPrefix)
}

// tuneBodyImageTags adds loading, decoding and the missing size to every share-file <img> in html.
// html is returned as it is — the same string, not a copy — when there is nothing to change.
//
// tuneBodyImageTags 给 html 里每个指向分享文件的 <img> 加上 loading、decoding 与缺的尺寸。
// 没有需要改的地方时 html 原样返回——是同一个字符串，不是副本。
func tuneBodyImageTags(html string, dims func(id int64) (imageDims, bool)) string {
	if !hasBodyImage(html) {
		return html
	}
	var b strings.Builder
	b.Grow(len(html) + 128)
	// ordinal is the position among the body's own images, in document order; copied is the offset
	// up to which html is already in b.
	//
	// ordinal 是这张图在正文图片里按文档顺序的序号；copied 是 html 已经写进 b 的位置。
	ordinal, copied := 0, 0
	for i := 0; ; {
		start := strings.IndexByte(html[i:], '<')
		if start < 0 {
			break
		}
		start += i
		if !isImgStart(html, start) {
			i = start + 1
			continue
		}
		end := htmlTagEnd(html, start)
		if end < 0 {
			break
		}
		tag := html[start:end]
		tuned, isBody := tuneImageTag(tag, ordinal, dims)
		if isBody {
			ordinal++
		}
		if tuned != tag {
			b.WriteString(html[copied:start])
			b.WriteString(tuned)
			copied = end
		}
		i = end
	}
	if copied == 0 {
		return html
	}
	b.WriteString(html[copied:])
	return b.String()
}

// isImgStart reports whether an "<img" tag opens at html[at].
// isImgStart 回答 html[at] 处是否开始了一个「<img」标签。
func isImgStart(html string, at int) bool {
	if at+4 > len(html) || !strings.EqualFold(html[at:at+4], "<img") {
		return false
	}
	// "<image>" is not an <img>; neither is anything else with a longer name.
	// 「<image>」不是 <img>，任何名字更长的也都不是。
	return at+4 == len(html) || !isHTMLLetter(html[at+4])
}

// htmlTagEnd returns the offset just past the ">" that closes the tag opening at start, or -1.
// A ">" inside a quoted attribute value — an alt text of "a > b" — does not close the tag.
//
// htmlTagEnd 返回闭合 start 处标签的「>」之后的位置，找不到则返回 -1。
// 带引号属性值里的「>」——比如图注「a > b」——不闭合标签。
func htmlTagEnd(html string, start int) int {
	var quote byte
	for i := start + 1; i < len(html); i++ {
		c := html[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return i + 1
		}
	}
	return -1
}

// tuneImageTag returns tag with the attributes a body image is missing. isBody says whether the
// tag is a body image at all; a tag that is not one is returned untouched.
//
// tuneImageTag 返回 tag 补上正文图片所缺属性后的样子。isBody 说明这个标签是否是正文图片；
// 不是的原样返回。
func tuneImageTag(tag string, ordinal int, dims func(id int64) (imageDims, bool)) (string, bool) {
	inner := tag[4 : len(tag)-1]
	selfClosing := strings.HasSuffix(inner, "/")
	if selfClosing {
		inner = inner[:len(inner)-1]
	}
	names, values := parseImgTag(inner)
	get := func(name string) (string, bool) {
		for i, n := range names {
			if n == name {
				return values[i], true
			}
		}
		return "", false
	}

	src, _ := get("src")
	id, ok := sharedFileID(src)
	if !ok {
		return tag, false
	}

	var add strings.Builder
	// The first image loads as before: it is the one image likely to be what the visitor is
	// waiting to see. Every image after it waits until the reader scrolls towards it.
	//
	// 第一张图照旧加载：它最可能是访客正在等的那一张。它之后的每张都等到读者滚向它时再取。
	if ordinal > 0 {
		if _, has := get("loading"); !has {
			add.WriteString(` loading="lazy"`)
		}
	}
	if _, has := get("decoding"); !has {
		add.WriteString(` decoding="async"`)
	}
	if w, known := dims(id); known {
		add.WriteString(missingImageSize(get, w))
	}
	if add.Len() == 0 {
		return tag, true
	}
	if selfClosing {
		// The author's spacing before the slash is kept: "… />" stays "… />".
		// 作者写在斜杠前的空白保留：「… />」仍是「… />」。
		head := strings.TrimRight(tag[:len(tag)-2], " \t\n\r\f")
		return head + add.String() + tag[len(head):len(tag)-2] + "/>", true
	}
	return tag[:len(tag)-1] + add.String() + ">", true
}

// sharedFileID reads the file id out of a URL the rewriters emit: /api/share/file?id=N&share_token=…
// or /blog/img?id=N&share_token=…&v=…&w=1600.
//
// Both are body images and both carry the id first, so one reader serves them; the difference
// between them is the caching policy of the route, not the identity of the file.
//
// sharedFileID 从改写函数生成的 URL（/api/share/file?id=N&share_token=… 或
// /blog/img?id=N&share_token=…&v=…&w=1600）里读出文件 id。
//
// 两者都是正文图片，且都把 id 放在最前，因此一个读取函数服务两者；它们的区别在路由的缓存策略，
// 而不在文件的身份。
func sharedFileID(src string) (int64, bool) {
	var rest string
	switch {
	case strings.HasPrefix(src, sharedFileURLPrefix):
		rest = src[len(sharedFileURLPrefix):]
	case strings.HasPrefix(src, blogImageURLPrefix):
		rest = src[len(blogImageURLPrefix):]
	default:
		return 0, false
	}
	end := strings.IndexByte(rest, '&')
	if end < 0 {
		end = len(rest)
	}
	id, err := strconv.ParseInt(rest[:end], 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// missingImageSize is the width/height attributes the tag lacks, or "" when it should get none.
//
// The rule is that the author's numbers stand and the file only fills the gap:
//
//   - nothing written — the image's own width and height;
//   - a width only (an attribute, or the style the numeric-alt convention writes) — the height
//     that keeps the picture's proportions at that width, and vice versa;
//   - both written — nothing.
//
// A width or height that is not a whole number of pixels (a percentage, a calc) is left alone with
// no partner: a partner computed against it would be a guess.
//
// missingImageSize 是这个标签缺的 width/height 属性，不该加时返回 ""。
//
// 规则是作者的数字算数，文件只补空缺：
//
//   - 都没写 —— 图片自己的宽与高；
//   - 只写了宽（属性，或数字图注约定写进 style 的那个）—— 按图片比例对应这个宽度的高度；只写了高则反之；
//   - 都写了 —— 什么都不加。
//
// 不是整像素数的宽或高（百分比、calc）原样保留且不配对：对着它算出来的搭档只是猜的。
func missingImageSize(get func(string) (string, bool), natural imageDims) string {
	widthAttr, hasWidth := get("width")
	heightAttr, hasHeight := get("height")
	if (hasWidth && pixelCount(widthAttr) == 0) || (hasHeight && pixelCount(heightAttr) == 0) {
		return ""
	}

	// The obsidian-adjustable-media convention puts the size in the style attribute, because
	// Markdown image syntax has nowhere else for it. See rewriteMarkdownImageLinks.
	//
	// obsidian-adjustable-media 约定把尺寸放在 style 属性里，因为 Markdown 图片语法没有别处可放。
	// 见 rewriteMarkdownImageLinks。
	cssWidth, cssHeight := 0, 0
	if style, ok := get("style"); ok {
		cssWidth = cssPixelDecl(style, "width")
		cssHeight = cssPixelDecl(style, "height")
	}

	aw, ah := pixelCount(widthAttr), pixelCount(heightAttr)
	if hasHeight && ah > 0 {
		// A height and no width: the width follows from the height, and the file's width is not
		// used — a picture displayed narrower than its pixels is the normal case, not an error.
		//
		// 有高没有宽：宽由高推出，不用文件自己的宽度——显示得比像素窄是常态，不是错误。
		if hasWidth {
			return ""
		}
		return ` width="` + itoa(widthForHeight(ah, natural.W, natural.H)) + `"`
	}
	if cssHeight > 0 {
		// The width × height form of the convention already pins both in CSS.
		// 该约定的「宽 x 高」写法已经在 CSS 里把两者都钉住了。
		return ""
	}

	out := ""
	w := aw
	if w == 0 {
		// No width attribute: either the style names one, or the image is shown at its own size.
		// 没有 width 属性：要么 style 里写了，要么图片按自身尺寸显示。
		w = cssWidth
		if w == 0 {
			w = natural.W
		}
		out += ` width="` + itoa(int64(w)) + `"`
	}
	return out + ` height="` + itoa(heightForWidth(w, natural.W, natural.H)) + `"`
}

// heightForWidth is how tall a naturalW × naturalH picture is when shown w pixels wide.
// heightForWidth 是一张 naturalW × naturalH 的图显示为 w 像素宽时的高度。
func heightForWidth(w, naturalW, naturalH int) int64 {
	return scaled(w, naturalH, naturalW)
}

// widthForHeight is how wide a naturalW × naturalH picture is when shown h pixels tall.
// widthForHeight 是一张 naturalW × naturalH 的图显示为 h 像素高时的宽度。
func widthForHeight(h, naturalW, naturalH int) int64 {
	return scaled(h, naturalW, naturalH)
}

// scaled is to × num / den, rounded, and never less than one pixel.
// scaled 是 to × num / den，取整，且不小于一像素。
func scaled(to, num, den int) int64 {
	n := int64(float64(to)*float64(num)/float64(den) + 0.5)
	if n < 1 {
		return 1
	}
	return n
}

// pixelCount reads a width or height attribute that is a whole number of pixels; anything else is 0.
// pixelCount 读取值为整像素数的 width 或 height 属性；其它任何写法都返回 0。
func pixelCount(v string) int {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n <= 0 || n > imageDimMax {
		return 0
	}
	return n
}

// cssPixelDecl reads a `prop: Npx` declaration out of a style attribute; 0 when there is none, or
// when the value is not a plain pixel count (`height:auto` is not).
//
// cssPixelDecl 从 style 属性里读出「prop: Npx」声明；没有、或值不是纯像素数（`height:auto` 不是）时返回 0。
func cssPixelDecl(style, prop string) int {
	for _, decl := range strings.Split(style, ";") {
		name, val, found := strings.Cut(decl, ":")
		if !found || !strings.EqualFold(strings.TrimSpace(name), prop) {
			continue
		}
		val = strings.TrimSpace(val)
		if !strings.HasSuffix(val, "px") {
			return 0
		}
		n, err := strconv.Atoi(strings.TrimSuffix(val, "px"))
		if err != nil || n <= 0 || n > imageDimMax {
			return 0
		}
		return n
	}
	return 0
}

// parseImgTag splits the inside of a tag into attributes, by lower-cased name. A valueless
// attribute has an empty value.
//
// parseImgTag 把标签内部拆成属性，名字统一小写。没有值的属性值为空串。
func parseImgTag(inner string) (names, values []string) {
	skipSpace := func(i int) int {
		for i < len(inner) && isHTMLSpace(inner[i]) {
			i++
		}
		return i
	}
	for i := 0; i < len(inner); {
		i = skipSpace(i)
		if i >= len(inner) {
			break
		}
		if inner[i] == '/' {
			i++
			continue
		}
		start := i
		for i < len(inner) && !isHTMLSpace(inner[i]) && inner[i] != '=' && inner[i] != '/' {
			i++
		}
		name := strings.ToLower(inner[start:i])
		i = skipSpace(i)
		val := ""
		if i < len(inner) && inner[i] == '=' {
			i = skipSpace(i + 1)
			// An unquoted value ends at whitespace: a URL such as /api/share/file?id=1 is full of
			// characters that would otherwise look like punctuation.
			//
			// 不带引号的值到空白为止：像 /api/share/file?id=1 这样的 URL 里全是否则会被当成标点的字符。
			if i < len(inner) && (inner[i] == '"' || inner[i] == '\'') {
				quote := inner[i]
				i++
				vs := i
				for i < len(inner) && inner[i] != quote {
					i++
				}
				val = inner[vs:i]
				if i < len(inner) {
					i++
				}
			} else {
				vs := i
				for i < len(inner) && !isHTMLSpace(inner[i]) {
					i++
				}
				val = inner[vs:i]
			}
		}
		names = append(names, name)
		values = append(values, val)
	}
	return names, values
}

func isHTMLSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func isHTMLLetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/internal/domain/mocks"
	"github.com/stretchr/testify/mock"
)

// writeImage writes a w × h picture in the given format and returns its path.
// writeImage 按给定格式写一张 w × h 的图，返回它的路径。
func writeImage(t *testing.T, dir, format string, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var buf bytes.Buffer
	var err error
	switch format {
	case "png":
		err = png.Encode(&buf, img)
	case "jpeg":
		err = jpeg.Encode(&buf, img, nil)
	case "gif":
		err = gif.Encode(&buf, img, nil)
	}
	if err != nil {
		t.Fatalf("encode %s: %v", format, err)
	}
	path := filepath.Join(dir, "pic."+format)
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestReadImageDimsRealFiles: files produced by real encoders, read back at the size they were
// written with.
//
// TestReadImageDimsRealFiles：真实编码器产出的文件，读回的尺寸与写入时一致。
func TestReadImageDimsRealFiles(t *testing.T) {
	for _, format := range []string{"png", "jpeg", "gif"} {
		path := writeImage(t, t.TempDir(), format, 320, 200)
		if d, ok := readImageDims(path); !ok || d != (imageDims{320, 200}) {
			t.Errorf("%s: got %d×%d (known=%v), want 320×200", format, d.W, d.H, ok)
		}
	}
}

// webpHeader builds the first bytes of a WebP file of the given layout. Only the header is real:
// the compressed data is left out, which is all readImageDims is supposed to need.
//
// webpHeader 按给定布局拼出一个 WebP 文件的起始字节。只有文件头是真的：压缩数据被省略了，
// 而 readImageDims 应当只需要文件头。
func webpHeader(layout string, w, h int) []byte {
	b := append([]byte(nil), "RIFF\x00\x00\x00\x00WEBP"...)
	switch layout {
	case "VP8X":
		b = append(b, "VP8X"...)
		b = append(b, 10, 0, 0, 0) // chunk size
		b = append(b, 0, 0, 0, 0)  // flags, reserved
		b = append(b, byte(w-1), byte((w-1)>>8), byte((w-1)>>16))
		b = append(b, byte(h-1), byte((h-1)>>8), byte((h-1)>>16))
		b = append(b, 0) // pad to an even chunk size
	case "VP8 ":
		b = append(b, "VP8 "...)
		b = append(b, 10, 0, 0, 0)
		b = append(b, 0x10, 0x02, 0x00) // frame tag
		b = append(b, 0x9d, 0x01, 0x2a) // start code
		b = append(b, byte(w), byte(w>>8), byte(h), byte(h>>8))
	case "VP8L":
		b = append(b, "VP8L"...)
		b = append(b, 5, 0, 0, 0)
		bits := uint32(w-1) | uint32(h-1)<<14
		b = append(b, 0x2f, byte(bits), byte(bits>>8), byte(bits>>16), byte(bits>>24))
	}
	return b
}

// bmpHeader builds a BMP file header around the given DIB header.
// bmpHeader 用给定的 DIB 头拼一个 BMP 文件头。
func bmpHeader(dib []byte) []byte {
	b := []byte{'B', 'M', 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	return append(b, dib...)
}

func bmpDIB(w, h int32) []byte {
	dib := make([]byte, 40)
	binary.LittleEndian.PutUint32(dib[0:4], 40)
	binary.LittleEndian.PutUint32(dib[4:8], uint32(w))
	binary.LittleEndian.PutUint32(dib[8:12], uint32(h))
	return dib
}

// TestDecodeImageDimsWebPAndBMP covers the two formats that have no decoder in the standard
// library, one case per layout they can take.
//
// TestDecodeImageDimsWebPAndBMP 覆盖标准库里没有解码器的两种格式，每种布局一个用例。
func TestDecodeImageDimsWebPAndBMP(t *testing.T) {
	cases := []struct {
		name string
		b    []byte
		want imageDims
	}{
		{"webp extended", webpHeader("VP8X", 1920, 1080), imageDims{1920, 1080}},
		{"webp lossy", webpHeader("VP8 ", 640, 480), imageDims{640, 480}},
		{"webp lossless", webpHeader("VP8L", 800, 600), imageDims{800, 600}},
		{"bmp bottom-up", bmpHeader(bmpDIB(1024, 768)), imageDims{1024, 768}},
		{"bmp top-down", bmpHeader(bmpDIB(1024, -768)), imageDims{1024, 768}},
		{"bmp core header", bmpHeader([]byte{12, 0, 0, 0, 0x20, 3, 0x58, 2, 0, 0, 0, 0}), imageDims{800, 600}},
	}
	for _, c := range cases {
		if d, ok := decodeImageDims(c.b); !ok || d != c.want {
			t.Errorf("%s: got %v %v, want %v", c.name, d.W, d.H, c.want)
		}
	}
}

// TestDecodeImageDimsRefuses: what must come back as "no size" rather than as a wrong one.
//
// TestDecodeImageDimsRefuses：哪些情况必须返回「没有尺寸」，而不是一个错的。
func TestDecodeImageDimsRefuses(t *testing.T) {
	dir := t.TempDir()
	svg := filepath.Join(dir, "a.svg")
	if err := os.WriteFile(svg, []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>`), 0o644); err != nil {
		t.Fatal(err)
	}
	png := writeImage(t, dir, "png", 64, 64)
	full, err := os.ReadFile(png)
	if err != nil {
		t.Fatal(err)
	}
	truncated := filepath.Join(dir, "cut.png")
	if err := os.WriteFile(truncated, full[:12], 0o644); err != nil {
		t.Fatal(err)
	}
	avif := filepath.Join(dir, "a.avif")
	if err := os.WriteFile(avif, []byte("\x00\x00\x00\x1cftypavif\x00\x00\x00\x00avifmif1miaf"), 0o644); err != nil {
		t.Fatal(err)
	}

	// An SVG has a size in its markup; an AVIF keeps it in a box structure neither the standard
	// library nor this file reads. Both are honest "no size" answers.
	//
	// SVG 的尺寸写在标记里；AVIF 的尺寸放在一种标准库与本文件都不读的盒子结构里。
	// 两者都是如实的「没有尺寸」。
	for _, path := range []string{svg, truncated, avif, filepath.Join(dir, "missing.png")} {
		if d, ok := readImageDims(path); ok {
			t.Errorf("%s: got %d×%d, want no size", filepath.Base(path), d.W, d.H)
		}
	}

	// A header that claims an impossible size is a corrupt file.
	// 声称了不可能尺寸的文件头是损坏文件。
	if _, ok := decodeImageDims(bmpHeader(bmpDIB(1<<30, 1<<30))); ok {
		t.Error("a 1 MP×1 MP bitmap was believed")
	}
}

// jpegWithExif returns a real JPEG with an APP1 segment carrying the given orientation. The
// segment goes in right after the start-of-image marker, where a camera puts it.
//
// jpegWithExif 返回一张带 APP1 段的真实 JPEG，段里写着给定的方向。
// 这一段紧跟在文件起始标记之后，也就是相机放它的位置。
func jpegWithExif(t *testing.T, w, h, orientation int, byteOrder string) []byte {
	t.Helper()
	var body bytes.Buffer
	if err := jpeg.Encode(&body, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}

	var bo binary.ByteOrder = binary.LittleEndian
	magic := "II"
	if byteOrder == "MM" {
		bo, magic = binary.BigEndian, "MM"
	}
	tiff := []byte(magic)
	put16 := func(v uint16) {
		var b [2]byte
		bo.PutUint16(b[:], v)
		tiff = append(tiff, b[:]...)
	}
	put32 := func(v uint32) {
		var b [4]byte
		bo.PutUint32(b[:], v)
		tiff = append(tiff, b[:]...)
	}
	put16(42)
	put32(8) // the first directory follows the header
	put16(1) // one entry
	put16(0x0112)
	put16(3) // SHORT
	put32(1)
	put16(uint16(orientation))
	put16(0) // the value field is four bytes wide
	put32(0) // no further directory

	exif := append([]byte("Exif\x00\x00"), tiff...)
	seg := []byte{0xFF, 0xE1, byte((len(exif) + 2) >> 8), byte(len(exif) + 2)}
	seg = append(seg, exif...)
	return append(append([]byte(nil), body.Bytes()[:2]...), append(seg, body.Bytes()[2:]...)...)
}

// TestJPEGExifOrientation: a phone held sideways stores landscape pixels and records the turn in
// EXIF; browsers honour it, so the size reserved for the image must be the turned one.
//
// TestJPEGExifOrientation：横握的手机以横向像素存储，并在 EXIF 里记下要转的角度；
// 浏览器会照做，所以为图片留出的尺寸必须是转正后的。
func TestJPEGExifOrientation(t *testing.T) {
	for _, order := range []string{"II", "MM"} {
		for _, c := range []struct {
			orientation int
			rotated     bool
		}{
			{1, false}, {2, false}, {3, false}, {4, false},
			{5, true}, {6, true}, {7, true}, {8, true},
		} {
			got, ok := decodeImageDims(jpegWithExif(t, 320, 200, c.orientation, order))
			want := imageDims{320, 200}
			if c.rotated {
				want = imageDims{200, 320}
			}
			if !ok || got != want {
				t.Errorf("%s orientation %d: got %d×%d (known=%v), want %d×%d", order, c.orientation, got.W, got.H, ok, want.W, want.H)
			}
		}
	}
}

// TestReadImageDimsFindsHeaderPastFirstChunk: a JPEG whose EXIF block runs longer than the first
// read. The size sits behind it, so the first read comes up empty and the second one must follow.
//
// TestReadImageDimsFindsHeaderPastFirstChunk：EXIF 块比第一次读取还长的 JPEG。
// 尺寸在它后面，所以第一次读取一无所获，第二次必须跟上。
func TestReadImageDimsFindsHeaderPastFirstChunk(t *testing.T) {
	var body bytes.Buffer
	if err := jpeg.Encode(&body, image.NewRGBA(image.Rect(0, 0, 320, 200)), nil); err != nil {
		t.Fatal(err)
	}
	img := body.Bytes()
	out := append([]byte(nil), img[:2]...)
	// Two comment segments, together wider than the first read. Each stays under the 64 KB a
	// segment length field can express.
	//
	// 两个注释段，合起来比第一次读取还宽。每一段都不超过段长度字段能表达的 64 KB。
	for i := 0; i < 2; i++ {
		n := 60000
		out = append(out, 0xFF, 0xFE, byte(n>>8), byte(n))
		out = append(out, bytes.Repeat([]byte("x"), n-2)...)
	}
	out = append(out, img[2:]...)

	path := filepath.Join(t.TempDir(), "long-exif.jpg")
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
	if d, ok := readImageDims(path); !ok || d != (imageDims{320, 200}) {
		t.Errorf("got %d×%d (known=%v), want 320×200", d.W, d.H, ok)
	}
}

// TestTuneBodyImageTags is the rulebook of the tag pass, one case per decision.
//
// TestTuneBodyImageTags 是这一遍标签处理的规则册，每个决定一个用例。
func TestTuneBodyImageTags(t *testing.T) {
	natural := imageDims{320, 200}
	known := func(int64) (imageDims, bool) { return natural, true }
	const src = `src="/api/share/file?id=7&share_token=T"`

	cases := []struct {
		name string
		in   string
		want string
	}{
		{"first image loads at once", `<img ` + src + ` alt="a">`, `<img ` + src + ` alt="a" decoding="async" width="320" height="200">`},
		{"later images wait", `<img ` + src + `><img ` + src + `>`, `<img ` + src + ` decoding="async" width="320" height="200"><img ` + src + ` loading="lazy" decoding="async" width="320" height="200">`},

		// The shape measured on the live site: the author wrote a width and nothing else.
		// 线上实测到的形态：作者只写了一个宽度。
		{"author width, self-closing", `<img ` + src + ` alt="x.jpg" width="391" />`, `<img ` + src + ` alt="x.jpg" width="391" decoding="async" height="244" />`},
		{"author height only", `<img ` + src + ` height="100">`, `<img ` + src + ` height="100" decoding="async" width="160">`},
		{"author fixed both", `<img ` + src + ` width="620" height="999">`, `<img ` + src + ` width="620" height="999" decoding="async">`},

		// The numeric-alt convention writes its width into the style attribute.
		// 数字图注约定把宽度写进 style 属性。
		{"numeric alt, width form", `<img ` + src + ` alt="" style="width:634px;max-width:100%;height:auto" />`, `<img ` + src + ` alt="" style="width:634px;max-width:100%;height:auto" decoding="async" width="634" height="396" />`},
		{"numeric alt, width x height form", `<img ` + src + ` alt="" style="width:634px;height:480px;max-width:100%" />`, `<img ` + src + ` alt="" style="width:634px;height:480px;max-width:100%" decoding="async" />`},

		// A size that is not a whole number of pixels is the author's and gets no partner.
		// 不是整像素数的尺寸是作者写的，不给它配对。
		{"percentage width", `<img ` + src + ` width="100%">`, `<img ` + src + ` width="100%" decoding="async">`},

		// The author's loading hints stand.
		// 作者写的加载提示保持原样。
		{"author chose eager", `<img ` + src + `><img ` + src + ` loading="eager">`, `<img ` + src + ` decoding="async" width="320" height="200"><img ` + src + ` loading="eager" decoding="async" width="320" height="200">`},
		{"author chose sync decoding", `<img ` + src + ` decoding="sync">`, `<img ` + src + ` decoding="sync" width="320" height="200">`},

		// The site's own images are not body images and do not count as one.
		// 站点自己的图片不是正文图片，也不计入序号。
		{"other images left alone", `<img src="/blog/icon-mark.svg" alt="" width="34" height="34"><img src="https://example.com/a.png"><img ` + src + `>`, `<img src="/blog/icon-mark.svg" alt="" width="34" height="34"><img src="https://example.com/a.png"><img ` + src + ` decoding="async" width="320" height="200">`},

		// Syntax the pass must survive without cutting the tag in the wrong place.
		// 这一遍必须安然度过、且不会把标签切错位置的写法。
		{"greater-than inside a quoted alt", `<img ` + src + ` alt="a > b"><p>after</p>`, `<img ` + src + ` alt="a > b" decoding="async" width="320" height="200"><p>after</p>`},
		{"upper-case tag and names", `<IMG ` + src + ` WIDTH="391">`, `<IMG ` + src + ` WIDTH="391" decoding="async" height="244">`},
		{"unquoted src", `<img src=/api/share/file?id=7&share_token=T>`, `<img src=/api/share/file?id=7&share_token=T decoding="async" width="320" height="200">`},
		{"ampersand written as an entity", `<img src="/api/share/file?id=7&amp;share_token=T" alt="cap">`, `<img src="/api/share/file?id=7&amp;share_token=T" alt="cap" decoding="async" width="320" height="200">`},
		{"image tag is not an img", `<image ` + src + `><img ` + src + `>`, `<image ` + src + `><img ` + src + ` decoding="async" width="320" height="200">`},
	}
	for _, c := range cases {
		if got := tuneBodyImageTags(c.in, known); got != c.want {
			t.Errorf("%s:\n  got  %s\n  want %s", c.name, got, c.want)
		}
	}

	// Nothing to look up: the tag still gets its loading hints and simply has no size.
	// 查不到尺寸：标签仍然得到加载提示，只是没有尺寸。
	in := `<img ` + src + `><img ` + src + ` width="391">`
	want := `<img ` + src + ` decoding="async"><img ` + src + ` width="391" loading="lazy" decoding="async">`
	if got := tuneBodyImageTags(in, func(int64) (imageDims, bool) { return imageDims{}, false }); got != want {
		t.Errorf("unknown size:\n  got  %s\n  want %s", got, want)
	}

	// A body with no body image is handed back as the same string.
	// 没有正文图片的正文原字符串返回。
	body := `<p>text</p><img src="/blog/icon-mark.svg">`
	if got := tuneBodyImageTags(body, known); got != body {
		t.Errorf("body without body images was rewritten: %s", got)
	}

	// The id reaches the lookup, one lookup per tag, in document order.
	// id 会传到查询函数，每个标签一次，按文档顺序。
	var ids []int64
	tuneBodyImageTags(`<img `+src+`><img src="/x"><img src="/api/share/file?id=9&share_token=T">`, func(id int64) (imageDims, bool) {
		ids = append(ids, id)
		return imageDims{}, false
	})
	if len(ids) != 2 || ids[0] != 7 || ids[1] != 9 {
		t.Errorf("lookups: %v, want [7 9]", ids)
	}
}

// TestTuneBodyImagesAfterRendering runs the pass over what the Markdown renderer makes of an
// image, since that — not a hand-written tag — is what it meets in production.
//
// TestTuneBodyImagesAfterRendering 在 Markdown 渲染器产出的图片标签上跑这一遍，
// 因为线上遇到的正是它，而不是手写的标签。
func TestTuneBodyImagesAfterRendering(t *testing.T) {
	md := newTestMarkdown()
	html := render(t, md, `before ![图 1](/api/share/file?id=7&share_token=T) after`)

	got := strings.TrimSpace(tuneBodyImageTags(html, func(int64) (imageDims, bool) { return imageDims{320, 200}, true }))
	want := `<p>before <img src="/api/share/file?id=7&amp;share_token=T" alt="图 1" decoding="async" width="320" height="200"> after</p>`
	if got != want {
		t.Errorf("\n  got  %s\n  want %s", got, want)
	}
}

// TestTuneBodyImagesWithoutFileRepo: the unit-test service has no file repository, and a body
// with images must still come through it untouched rather than panic.
//
// TestTuneBodyImagesWithoutFileRepo：单元测试用的服务没有文件仓库，
// 带图片的正文经过它仍须原样通过，而不是 panic。
func TestTuneBodyImagesWithoutFileRepo(t *testing.T) {
	in := `<img src="/api/share/file?id=7&share_token=T" alt="a">`
	if got := (&shareService{}).tuneBodyImages(context.Background(), 1, in); got != in {
		t.Errorf("got %s, want the body unchanged", got)
	}
}

// TestSharedFileIDReadsBothBodyImageURLs pins the two prefixes the tuner accepts. The blog's
// <img> points at /blog/img; the share page's points at /api/share/file. A tuner that only knew
// the second would leave every article image with no width or height — the exact defect this
// file exists to prevent, on the one page that has fifteen of them.
//
// TestSharedFileIDReadsBothBodyImageURLs 钉住调优器接受的两种前缀。博客的 <img> 指向 /blog/img；
// 分享页的指向 /api/share/file。只认识后者的调优器会让每张文章图片都没有宽高——正是本文件
// 存在所要防止的那个缺陷，而且发生在有十五张图的那个页面上。
func TestSharedFileIDReadsBothBodyImageURLs(t *testing.T) {
	cases := []struct {
		src  string
		want int64
		ok   bool
	}{
		{"/api/share/file?id=3388&share_token=T", 3388, true},
		{"/blog/img?id=3388&share_token=T&v=1&w=1600", 3388, true},
		{"/blog/img?id=3388", 3388, true},
		{"/blog/img?id=0&share_token=T", 0, false},
		{"/blog/img?id=abc&share_token=T", 0, false},
		{"/blog/thumb?id=3388&share_token=T", 0, false},
		{"https://example.com/a.png", 0, false},
		{"", 0, false},
	}
	for _, tc := range cases {
		id, ok := sharedFileID(tc.src)
		if ok != tc.ok || id != tc.want {
			t.Errorf("sharedFileID(%q) = (%d, %v), want (%d, %v)", tc.src, id, ok, tc.want, tc.ok)
		}
	}
}

// TestTuneBodyImageTagsHandlesBlogURL pins the whole treatment on a blog image: the size is
// looked up, the lazy/async hints are added, and data-origin-src is left exactly as it was —
// it is the lightbox's source, not the browser's, and rewriting it would break full resolution.
//
// TestTuneBodyImageTagsHandlesBlogURL 钉住博客图片上的整套处理：尺寸被查出、懒加载/异步提示被加上，
// 而 data-origin-src 原样保留——它是灯箱的来源而不是浏览器的，改写它会毁掉全画质。
func TestTuneBodyImageTagsHandlesBlogURL(t *testing.T) {
	in := `<p><img src="/blog/img?id=7&share_token=T&v=1&w=1600" data-origin-src="/api/share/file?id=7&share_token=T&v=1" alt="图 1"></p>`

	got := tuneBodyImageTags(in, func(id int64) (imageDims, bool) {
		if id != 7 {
			return imageDims{}, false
		}
		return imageDims{W: 320, H: 200}, true
	})

	for _, want := range []string{
		`width="320"`,
		`height="200"`,
		`decoding="async"`,
		`data-origin-src="/api/share/file?id=7&share_token=T&v=1"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("got %s, want it to contain %s", got, want)
		}
	}
}

// TestBodyImageDimsRemembersByFileState: the database is asked once per image, and asked again
// only when the file on disk is no longer the one that was measured.
//
// TestBodyImageDimsRemembersByFileState：每张图只问数据库一次，
// 只有当磁盘上的文件不再是量过的那个时才再问。
func TestBodyImageDimsRemembersByFileState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "stored")
	png := writeImage(t, dir, "png", 320, 200)
	if err := os.WriteFile(path, mustRead(t, png), 0o644); err != nil {
		t.Fatal(err)
	}

	repo := new(mocks.MockFileRepository)
	repo.On("GetByID", mock.Anything, int64(42), int64(7)).Return(&domain.File{ID: 42, SavePath: path}, nil)
	s := &shareService{fileRepo: repo}
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		if d, ok := s.bodyImageDims(ctx, 7, 42); !ok || d != (imageDims{320, 200}) {
			t.Fatalf("call %d: got %v %v, want 320×200", i+1, d, ok)
		}
	}
	repo.AssertNumberOfCalls(t, "GetByID", 1)

	// The picture is replaced by a taller one: a different file must not keep the old box.
	// 图片换成了一张更高的：不同的文件不得沿用旧的占位。
	other := writeImage(t, dir, "png", 200, 400)
	if err := os.WriteFile(path, mustRead(t, other), 0o644); err != nil {
		t.Fatal(err)
	}
	if d, ok := s.bodyImageDims(ctx, 7, 42); !ok || d != (imageDims{200, 400}) {
		t.Fatalf("after replacement: got %v %v, want 200×400", d, ok)
	}
	repo.AssertNumberOfCalls(t, "GetByID", 2)
}

// TestBodyImageDimsRemembersWhatItCannotRead: an image with no readable size and an image that is
// not on disk are both remembered, so neither costs a database row on every render. A failed
// lookup is the exception — that one is not remembered, because the row may simply not exist yet.
//
// TestBodyImageDimsRemembersWhatItCannotRead：读不出尺寸的图片与不在磁盘上的图片都会被记住，
// 所以两者都不在每次渲染时花一行数据库查询。查询失败是例外——那一次不记，因为那一行可能只是还没出现。
func TestBodyImageDimsRemembersWhatItCannotRead(t *testing.T) {
	dir := t.TempDir()
	svg := filepath.Join(dir, "a.svg")
	if err := os.WriteFile(svg, []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), 0o644); err != nil {
		t.Fatal(err)
	}

	repo := new(mocks.MockFileRepository)
	repo.On("GetByID", mock.Anything, int64(1), int64(7)).Return(&domain.File{ID: 1, SavePath: svg}, nil)
	repo.On("GetByID", mock.Anything, int64(2), int64(7)).Return(&domain.File{ID: 2, SavePath: filepath.Join(dir, "gone.png")}, nil)
	repo.On("GetByID", mock.Anything, int64(3), int64(7)).Return(nil, errors.New("db is away"))
	s := &shareService{fileRepo: repo}
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		for _, id := range []int64{1, 2} {
			if _, ok := s.bodyImageDims(ctx, 7, id); ok {
				t.Errorf("file %d reported a size", id)
			}
		}
		if _, ok := s.bodyImageDims(ctx, 7, 3); ok {
			t.Error("a failed lookup reported a size")
		}
	}
	repo.AssertNumberOfCalls(t, "GetByID", 4) // 1 and 2 once each, 3 twice
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestTuneBodyImageTagsLeavesRestAlone: whatever surrounds an image must come through byte for
// byte — the pass is allowed to touch the tag and nothing else.
//
// TestTuneBodyImageTagsLeavesRestAlone：图片周围的一切都必须逐字节通过——这一遍只许动标签，别的都不许。
func TestTuneBodyImageTagsLeavesRestAlone(t *testing.T) {
	body := `<h2 id="s-1">标题</h2><p>a &lt;img src="/api/share/file?id=1&amp;share_token=T"&gt; in code</p>` +
		`<pre><code>&lt;img src="/api/share/file?id=2&amp;share_token=T"&gt;</code></pre><p>end</p>`
	if got := tuneBodyImageTags(body, func(int64) (imageDims, bool) { return imageDims{}, false }); got != body {
		t.Errorf("escaped text was rewritten:\n  got  %s", got)
	}

	// An unterminated tag: nothing after it is touched either, rather than guessing where it ends.
	// 没有闭合的标签：它之后的内容同样不动，而不是去猜它在哪里结束。
	open := `<p>a</p><img src="/api/share/file?id=1&share_token=T" alt="never closed<p>b</p>`
	if got := tuneBodyImageTags(open, func(int64) (imageDims, bool) { return imageDims{}, false }); got != open {
		t.Errorf("an unterminated tag was rewritten:\n  got  %s", got)
	}
	if !strings.Contains(open, "never closed") {
		t.Fatal("test input lost its unterminated tag")
	}
}

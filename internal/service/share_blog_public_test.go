// Package service implements the business logic layer.
// Package service 实现业务逻辑层。
package service

import (
	"strings"
	"testing"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	pkgapp "github.com/haierkeys/fast-note-sync-service/pkg/app"
	"github.com/stretchr/testify/assert"
)

// ── Publication rule ────────────────────────────────────────────────────────────────────────
// ── 发布规则 ──────────────────────────────────────────────────────────────────────────────

// TestIsBlogPublicShareExcludesPasswordShares is the security boundary of this whole change.
//
// A password-protected share is a private page: its reader proved knowledge of a password. The
// blog is unauthenticated, so such a share must be invisible there — not locked, not listed,
// not rendered, not even named. Every public read path asks this one function, which is what
// makes the guarantee checkable rather than a claim about a dozen call sites.
//
// TestIsBlogPublicShareExcludesPasswordShares 是本次改动整体的安全边界。
//
// 带密码的分享是私密页面：它的读者证明过自己知道密码。博客无认证，因此这类分享在博客上必须不可见
// ——不上锁、不列出、不渲染，连名字都不出现。每一条公开读取路径都问这一个函数，这条保证因此是
// 可检查的，而不是关于十几个调用点的口头声明。
func TestIsBlogPublicShareExcludesPasswordShares(t *testing.T) {
	now := time.Now()

	cases := []struct {
		name string
		sh   *domain.UserShare
		want bool
	}{
		{"nil", nil, false},
		{"active, no password", &domain.UserShare{Status: domain.UserShareStatusActive}, true},
		{"active, empty password", &domain.UserShare{Status: domain.UserShareStatusActive, Password: ""}, true},
		{"active, whitespace password", &domain.UserShare{Status: domain.UserShareStatusActive, Password: "  \t "}, true},
		{"active, bcrypt password", &domain.UserShare{Status: domain.UserShareStatusActive, Password: "$2a$10$abcdefghij"}, false},
		{"active, legacy md5 password", &domain.UserShare{Status: domain.UserShareStatusActive, Password: "5f4dcc3b5aa765d61d8327deb882cf99"}, false},
		{"revoked, no password", &domain.UserShare{Status: domain.UserShareStatusRevoked}, false},
		{"expired, no password", &domain.UserShare{Status: domain.UserShareStatusActive, ExpiresAt: now.Add(-time.Hour)}, false},
		{"expires in the future", &domain.UserShare{Status: domain.UserShareStatusActive, ExpiresAt: now.Add(time.Hour)}, true},
		{"never expires", &domain.UserShare{Status: domain.UserShareStatusActive, ExpiresAt: time.Time{}}, true},
	}

	for _, tc := range cases {
		assert.Equal(t, tc.want, isBlogPublicShare(tc.sh), tc.name)
	}
}

// TestIsShareUsableIgnoresPassword pins that the two rules are separate: usability is about the
// record's status, publication is about its audience. Collapsing them would make a password
// share unusable on /share/..., where it is exactly the point.
//
// TestIsShareUsableIgnoresPassword 钉住两条规则彼此独立：可用性是记录的状态，发布是它的受众。
// 把两者合并会让带密码的分享在 /share/... 上不可用，而那里正是它的用途。
func TestIsShareUsableIgnoresPassword(t *testing.T) {
	sh := &domain.UserShare{Status: domain.UserShareStatusActive, Password: "$2a$10$abcdefghij"}
	assert.True(t, isShareUsable(sh), "a password share is still a usable share")
	assert.False(t, isBlogPublicShare(sh), "but it is not a public one")
}

// ── Cache invalidation hook ───────────────────────────────────────────────────────────────

// TestTriggerBlogCacheInvalidateForwards pins the contract the router relies on: the hook is
// called with the uid whose cache went stale, and an uninstalled hook is not a crash.
//
// TestTriggerBlogCacheInvalidateForwards 钉住路由层所依赖的契约：钩子被以缓存失效的 uid 调用，
// 而未安装钩子不是一次崩溃。
func TestTriggerBlogCacheInvalidateForwards(t *testing.T) {
	prev := blogCacheInvalidator
	t.Cleanup(func() { blogCacheInvalidator = prev })

	// No hook installed: must be a no-op rather than a nil call.
	// 未安装钩子：必须是空操作，而不是一次 nil 调用。
	RegisterBlogCacheInvalidator(nil)
	triggerBlogCacheInvalidate(7)

	var got []int64
	RegisterBlogCacheInvalidator(func(uid int64) { got = append(got, uid) })
	triggerBlogCacheInvalidate(7)
	triggerBlogCacheInvalidate(9)

	assert.Equal(t, []int64{7, 9}, got)
}

// ── Short link signatures ─────────────────────────────────────────────────────────────────

// newShortLinkService builds the minimum service the signature helpers need: a config with the
// two keys. Nothing else on the struct is touched by these paths.
//
// newShortLinkService 构造签名辅助函数所需的最小服务：带两个密钥的配置。这些路径不碰结构体上的
// 任何其它字段。
func newShortLinkService(currentKey, legacyKey string, legacyMaxSID int64) *shareService {
	return &shareService{config: &ServiceConfig{
		App: AppServiceConfig{
			ShortLink: ShortLinkServiceConfig{
				SigKey:           currentKey,
				LegacySigKey:     legacyKey,
				LegacyMaxShareID: legacyMaxSID,
			},
		},
	}}
}

// TestParseLocalShortLinkAcceptsCurrentKey is the baseline: a slug signed with the live key
// resolves, and it resolves to the ids it carries.
//
// TestParseLocalShortLinkAcceptsCurrentKey 是基线：用当前密钥签名的 slug 可以解析，
// 且解析出它携带的 id。
func TestParseLocalShortLinkAcceptsCurrentKey(t *testing.T) {
	s := newShortLinkService("strong-key", "", 0)
	slug := s.BuildLocalShortLink(1, 135)

	uid, sid, err := s.parseLocalShortLink(slug)
	assert.NoError(t, err)
	assert.Equal(t, int64(1), uid)
	assert.Equal(t, int64(135), sid)
}

// TestParseLocalShortLinkAcceptsLegacyKey is the reason the fallback exists: rotating the key
// must not 404 the links already handed out. This vault alone has 127 published articles, every
// one of them with a slug in the wild.
//
// TestParseLocalShortLinkAcceptsLegacyKey 正是回退存在的理由：轮换密钥不得让已经分发出去的链接 404。
// 仅本仓库就有 127 篇已发布文章，每一篇都有一个在外的 slug。
func TestParseLocalShortLinkAcceptsLegacyKey(t *testing.T) {
	old := newShortLinkService("old-key", "", 0)
	slug := old.BuildLocalShortLink(1, 135)

	// The key was rotated: the same slug must still resolve, now through the fallback.
	// 密钥已轮换：同一个 slug 必须仍能解析，此时走的是回退。
	rotated := newShortLinkService("new-key", "old-key", 200)
	uid, sid, err := rotated.parseLocalShortLink(slug)
	assert.NoError(t, err, "a slug signed before the rotation must keep resolving")
	assert.Equal(t, int64(1), uid)
	assert.Equal(t, int64(135), sid)
}

// TestParseLocalShortLinkLegacyFallbackIsBounded pins the half of the fallback that keeps a
// leaked old key from protecting new shares: past the bound, only the live key counts.
//
// TestParseLocalShortLinkLegacyFallbackIsBounded 钉住回退中「旧密钥泄露也不保护新分享」的那一半：
// 超过上界之后，只有当前密钥算数。
func TestParseLocalShortLinkLegacyFallbackIsBounded(t *testing.T) {
	old := newShortLinkService("old-key", "", 0)

	inside := old.BuildLocalShortLink(1, 200)  // at the bound
	outside := old.BuildLocalShortLink(1, 201) // one past it

	rotated := newShortLinkService("new-key", "old-key", 200)

	_, _, err := rotated.parseLocalShortLink(inside)
	assert.NoError(t, err, "sid == bound is inside the legacy window")

	_, _, err = rotated.parseLocalShortLink(outside)
	assert.Error(t, err, "a share created after the rotation must not be protected by the old key")
}

// TestParseLocalShortLinkRejectsWithoutLegacyKey pins that the fallback is opt-in: a deployment
// that never configured a legacy key accepts only the live one.
//
// TestParseLocalShortLinkRejectsWithoutLegacyKey 钉住回退是显式开启的：从未配置旧密钥的部署
// 只接受当前密钥。
func TestParseLocalShortLinkRejectsWithoutLegacyKey(t *testing.T) {
	old := newShortLinkService("old-key", "", 0)
	slug := old.BuildLocalShortLink(1, 135)

	rotated := newShortLinkService("new-key", "", 0)
	_, _, err := rotated.parseLocalShortLink(slug)
	assert.Error(t, err, "with no legacy key configured, an old slug must be rejected")
}

// TestParseLocalShortLinkRejectsMalformed covers the shapes a hostile caller sends. Each is a
// different way to reach the parser, and all of them must come back as the same not-found error
// the router turns into a 404.
//
// TestParseLocalShortLinkRejectsMalformed 覆盖恶意调用方会发来的形态。每一种都是到达解析器的
// 不同方式，且都必须返回路由器会变成 404 的那个 not-found 错误。
func TestParseLocalShortLinkRejectsMalformed(t *testing.T) {
	s := newShortLinkService("strong-key", "old-key", 0)
	good := s.BuildLocalShortLink(1, 135)
	idx := strings.LastIndex(good, "-")
	payload := good[:idx]

	cases := []struct {
		name string
		slug string
	}{
		{"empty", ""},
		{"no dash", "1.135"},
		{"dash first", "-abcdefghij"},
		{"dash last", "1.135-"},
		{"short signature", payload + "-abc"},
		{"long signature", payload + "-abcdefghijk"},
		{"swapped signature", payload + "-0123456789"},
		{"path characters", "1/135-0123456789"},
		{"query characters", "1?135-0123456789"},
		{"three parts", "1.135.7-0123456789"},
		{"non-numeric uid", "one.135-0123456789"},
		{"non-numeric sid", "1.one-0123456789"},
		{"zero uid", "0.135-0123456789"},
		{"negative sid", "1.-135-0123456789"},
	}

	for _, tc := range cases {
		_, _, err := s.parseLocalShortLink(tc.slug)
		assert.Error(t, err, tc.name)
	}
}

// TestLocalShortLinkSigWithMatchesLiveDerivation pins that the two derivations agree. If they ever
// drifted, the fallback would silently stop working — and it would only show up on old links.
//
// TestLocalShortLinkSigWithMatchesLiveDerivation 钉住两种派生方式一致。一旦它们漂移，回退会静默
// 失效——而且只在旧链接上显现。
func TestLocalShortLinkSigWithMatchesLiveDerivation(t *testing.T) {
	s := newShortLinkService("shared-key", "", 0)
	payload := "1.135"
	assert.Equal(t, s.localShortLinkSig(payload), localShortLinkSigWith("shared-key", payload))
}

// ── Embed options ─────────────────────────────────────────────────────────────────────────

// TestParseWikiEmbedOptions pins the five forms that actually occur in the vault.
//
// The ambiguity is real and unavoidable: `![[img.png|400]]` is a width to Obsidian and a caption
// to a human, and both readings are present in the notes. The rule that separates them is what
// can be true — a number in a plausible width range is a size, anything else is a caption.
//
// TestParseWikiEmbedOptions 钉住仓库里实际出现的五种形态。
//
// 这个歧义是真实且无法消除的：`![[img.png|400]]` 对 Obsidian 是宽度，对人却是图注，而两种解读
// 都存在于笔记里。区分它们的规则是「什么可能为真」——落在合理宽度区间内的数字是尺寸，
// 其它一切都是图注。
func TestParseWikiEmbedOptions(t *testing.T) {
	cases := []struct {
		in   string
		want wikiEmbedOptions
	}{
		{"", wikiEmbedOptions{}},
		{"400", wikiEmbedOptions{Width: 400}},
		{"400x300", wikiEmbedOptions{Width: 400, Height: 300}},
		{"图注文字", wikiEmbedOptions{Caption: "图注文字"}},
		{"图注文字|400", wikiEmbedOptions{Caption: "图注文字", Width: 400}},
		{"400|图注文字", wikiEmbedOptions{Caption: "图注文字", Width: 400}},
		{" 图注文字 | 400 ", wikiEmbedOptions{Caption: "图注文字", Width: 400}},
		// A year-shaped number is a caption, not a width: 2026 is far past the column.
		// 年份形态的数字是图注而不是宽度：2026 远大于内容列。
		{"2026", wikiEmbedOptions{Caption: "2026"}},
		// Two sizes cannot both be true; the first one wins and the second is dropped rather than
		// silently becoming a caption — a caption reading "600" under a picture would be a
		// stranger artefact than ignoring it.
		//
		// 两个尺寸不可能同时为真；第一个生效，第二个被丢弃而不是悄悄变成图注——
		// 图片下方出现一个写着「600」的图注，比忽略它更像一个 bug。
		{"400|600", wikiEmbedOptions{Width: 400}},
	}

	for _, tc := range cases {
		assert.Equal(t, tc.want, parseWikiEmbedOptions(tc.in), "options %q", tc.in)
	}
}

// ── Body image URLs ───────────────────────────────────────────────────────────────────────

// TestBlogBodyImagesEmitsDoubleTrack pins the shape of the two URLs an article carries: a cached
// 1600px WebP for display, and the untouched original for the lightbox, both on a stable token.
//
// TestBlogBodyImagesEmitsDoubleTrack 钉住文章携带的两个地址的形态：显示用缓存的 1600px WebP，
// 灯箱用未处理的原图，两者都基于稳定令牌。
func TestBlogBodyImagesEmitsDoubleTrack(t *testing.T) {
	b := &blogBodyImages{sid: 42, uid: 7, secret: "test-secret"}
	file := &domain.File{ID: 3388, Path: "assets/plate.png", Mtime: 1700000000000}

	src := b.srcURL(file)
	origin := b.originURL(file)

	assert.True(t, strings.HasPrefix(src, "/blog/img?id=3388&share_token="), src)
	assert.Contains(t, src, "&v=1700000000000", "the revision must bust the cache when the file changes")
	assert.Contains(t, src, "&w=1600")

	assert.True(t, strings.HasPrefix(origin, "/api/share/file?id=3388&share_token="), origin)
	assert.Contains(t, origin, "&v=1700000000000")
	assert.NotContains(t, origin, "&w=", "the original is never resized")

	// Both must carry the same stable token, and it must verify.
	// 两者必须携带同一个稳定令牌，且它必须能验签。
	token := b.token(file)
	assert.Contains(t, src, token)
	assert.Contains(t, origin, token)
	_, _, fileID, ok := parseStableTokenForTest(token, b.secret)
	assert.True(t, ok)
	assert.Equal(t, int64(3388), fileID)
}

// TestBlogBodyImagesPassesThroughAnimationAndVector pins the two formats that must never be
// re-encoded: a GIF loses its animation, an SVG loses the property that makes it worth using.
//
// TestBlogBodyImagesPassesThroughAnimationAndVector 钉住两种绝不能重新编码的格式：
// GIF 会失去动画，SVG 会失去它值得使用的那个性质。
func TestBlogBodyImagesPassesThroughAnimationAndVector(t *testing.T) {
	b := &blogBodyImages{sid: 1, uid: 2, secret: "s"}
	for _, path := range []string{"a.gif", "a.GIF", "a.svg", "a.SVG"} {
		file := &domain.File{ID: 5, Path: path, Mtime: 1}
		assert.Equal(t, b.originURL(file), b.srcURL(file), "%s must be served as it is", path)
		assert.NotContains(t, b.srcURL(file), "/blog/img", "%s must not go through the converter", path)
	}
}

// TestBlogBodyImagesRevisionFallsBackToHash pins the cache-busting value when a file has no
// mtime: a content hash is still a revision, and an empty one would let a stale cache live
// forever.
//
// TestBlogBodyImagesRevisionFallsBackToHash 钉住文件没有 mtime 时的缓存击穿值：内容哈希仍然是版本，
// 而空值会让陈旧缓存永远活着。
func TestBlogBodyImagesRevisionFallsBackToHash(t *testing.T) {
	b := &blogBodyImages{}
	assert.Equal(t, "", b.revision(nil))
	assert.Equal(t, "1700000000000", b.revision(&domain.File{Mtime: 1700000000000}))
	assert.Equal(t, "abcdef0123456789", b.revision(&domain.File{ContentHash: "abcdef0123456789fedcba"}))
	assert.Equal(t, "", b.revision(&domain.File{}))
}

// ── Attachment rewriting ────────────────────────────────────────────────────────────────

// TestRewriteWikiAttachmentEmbedsRendersCaption pins the figure form: a caption becomes both the
// alt text and a visible <figcaption>, inside <figure class="post-fig">.
//
// TestRewriteWikiAttachmentEmbedsRendersCaption 钉住 figure 形态：图注同时成为 alt 文本与可见的
// <figcaption>，并包在 <figure class="post-fig"> 里。
func TestRewriteWikiAttachmentEmbedsRendersCaption(t *testing.T) {
	fileRefs := map[string]*domain.File{
		"assets/plate.png": {ID: 3388, Path: "assets/plate.png"},
	}

	got := rewriteWikiAttachmentEmbeds("![[assets/plate.png|图注文字|400]]", fileRefs, "tok", "", nil)

	assert.Contains(t, got, `<figure class="post-fig">`)
	assert.Contains(t, got, `<figcaption>图注文字</figcaption>`)
	assert.Contains(t, got, `alt="图注文字"`)
	assert.Contains(t, got, `width="400"`)
	assert.Contains(t, got, `/api/share/file?id=3388&share_token=tok`)
}

// TestRewriteWikiAttachmentEmbedsEscapesCaption is the XSS guard: a caption is author-controlled
// text that lands in an attribute and in a text node, so both must be escaped.
//
// TestRewriteWikiAttachmentEmbedsEscapesCaption 是 XSS 防线：图注是作者可控的文本，且同时落在
// 属性与文本节点里，因此两处都必须转义。
func TestRewriteWikiAttachmentEmbedsEscapesCaption(t *testing.T) {
	fileRefs := map[string]*domain.File{"a.png": {ID: 1, Path: "a.png"}}

	got := rewriteWikiAttachmentEmbeds(`![[a.png|<script>alert("x")</script>]]`, fileRefs, "t", "", nil)

	assert.NotContains(t, got, "<script>", "a caption must never become markup")
	assert.Contains(t, got, "&lt;script&gt;")
	assert.Contains(t, got, "&quot;x&quot;")
}

// TestRewriteWikiAttachmentEmbedsWithoutCaptionKeepsBareImg pins that a plain embed stays a plain
// image: wrapping every image in a figure would change the layout of every article.
//
// TestRewriteWikiAttachmentEmbedsWithoutCaptionKeepsBareImg 钉住无图注的嵌入仍是普通图片：
// 给每张图都套 figure 会改变每篇文章的版式。
func TestRewriteWikiAttachmentEmbedsWithoutCaptionKeepsBareImg(t *testing.T) {
	fileRefs := map[string]*domain.File{"a.png": {ID: 1, Path: "a.png"}}

	got := rewriteWikiAttachmentEmbeds("![[a.png]]", fileRefs, "t", "", nil)

	assert.NotContains(t, got, "<figure")
	assert.NotContains(t, got, "<figcaption")
	assert.Contains(t, got, `<img src="/api/share/file?id=1&share_token=t"`)
}

// TestRewriteWikiAttachmentEmbedsUsesBlogTrack pins that the same embed renders differently on
// the blog: the double track, with the original kept for the lightbox.
//
// TestRewriteWikiAttachmentEmbedsUsesBlogTrack 钉住同一个嵌入在博客上渲染不同：双轨，且为灯箱
// 保留原图。
func TestRewriteWikiAttachmentEmbedsUsesBlogTrack(t *testing.T) {
	fileRefs := map[string]*domain.File{"a.png": {ID: 3388, Path: "a.png", Mtime: 99}}
	urls := func(f *domain.File) (string, string) {
		return "/blog/img?id=3388&w=1600", "/api/share/file?id=3388"
	}

	got := rewriteWikiAttachmentEmbeds("![[a.png|图注]]", fileRefs, "t", "", urls)

	assert.Contains(t, got, `src="/blog/img?id=3388&w=1600"`)
	assert.Contains(t, got, `data-origin-src="/api/share/file?id=3388"`)
	assert.Contains(t, got, `<figcaption>图注</figcaption>`)
}

// TestRewriteWikiAttachmentEmbedsLeavesUnknownFiles pins that an embed with no resolved file is
// left exactly as written: the note may simply reference something outside the vault.
//
// TestRewriteWikiAttachmentEmbedsLeavesUnknownFiles 钉住未解析到文件的嵌入原样保留：
// 笔记可能只是引用了仓库之外的东西。
func TestRewriteWikiAttachmentEmbedsLeavesUnknownFiles(t *testing.T) {
	got := rewriteWikiAttachmentEmbeds("![[missing.png|400]]", map[string]*domain.File{}, "t", "", nil)
	assert.Equal(t, "![[missing.png|400]]", got)
}

// parseStableTokenForTest is a thin wrapper so this file does not need the app package's import
// in every test that only wants to know whether a token verifies.
//
// parseStableTokenForTest 是一层薄包装，使本文件里只想确认令牌能否验签的测试不必处处引入 app 包。
func parseStableTokenForTest(token, secret string) (sid, uid, fileID int64, ok bool) {
	return pkgapp.ParseStableBlogFileToken(token, secret)
}

// TestBlogCoverThumbUsesStableToken pins that list/archive covers built from blogBodyImages.originURL
// rewrite cleanly to /blog/thumb with an intact bf1. stable file token and cache-busting revision.
func TestBlogCoverThumbUsesStableToken(t *testing.T) {
	b := &blogBodyImages{sid: 42, uid: 7, secret: "test-secret"}
	file := &domain.File{ID: 3388, Path: "assets/cover.png", Mtime: 1700000000000}
	dtoCov := blogCoverDTO(&blogCover{URL: b.originURL(file), Kind: "image"})
	if dtoCov == nil {
		t.Fatal("expected non-nil cover DTO")
	}
	assert.True(t, strings.HasPrefix(dtoCov.URL, "/blog/thumb?id=3388&share_token=bf1."), dtoCov.URL)
	assert.Contains(t, dtoCov.URL, "&v=1700000000000")
	tok := b.token(file)
	assert.Contains(t, dtoCov.URL, tok)
	_, _, fid, ok := parseStableTokenForTest(tok, b.secret)
	assert.True(t, ok)
	assert.Equal(t, int64(3388), fid)
}

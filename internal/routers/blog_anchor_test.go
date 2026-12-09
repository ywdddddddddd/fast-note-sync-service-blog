package routers

import (
	"html/template"
	"strings"
	"testing"
)

// TestExtractTOCKeepsHeadingIDs is the regression test for the outline's anchors.
//
// The outline used to renumber every heading to "s-1", "s-2"… so that its href and the element id
// agreed. That made the in-page jump work and broke every link written against the heading itself:
// `[[文章#标题]]` resolves to the heading's own slug, which no longer existed. Keeping the id the
// heading already carries makes both work, because there is only one anchor.
//
// TestExtractTOCKeepsHeadingIDs 是大纲锚点的回归测试。
//
// 大纲以前会把每个标题重编号为 "s-1"、"s-2"……，好让 href 与元素 id 对上。这让页内跳转可用，
// 却破坏了所有针对标题本身写下的链接：`[[文章#标题]]` 解析到标题自身的 slug，而它已不存在。
// 保留标题本来就携带的 id 让两者同时成立，因为锚点只有一个。
func TestExtractTOCKeepsHeadingIDs(t *testing.T) {
	body := `<h2 id="1-牙发育异常">1. 牙发育异常</h2><p>正文</p>` +
		`<h3 id="b-step-1">步骤</h3><p>更多</p>` +
		`<h2 id="s-9">已经是兜底形态的标题</h2>`

	toc, html := extractTOC(body)

	want := []string{"1-牙发育异常", "b-step-1", "s-9"}
	if len(toc) != len(want) {
		t.Fatalf("大纲条目数 = %d，期望 %d: %+v", len(toc), len(want), toc)
	}
	for i, id := range want {
		if toc[i].ID != id {
			t.Errorf("第 %d 条锚点 = %q，期望 %q", i+1, toc[i].ID, id)
		}
	}
	if toc[1].Level != 3 {
		t.Errorf("h3 的层级 = %d，期望 3", toc[1].Level)
	}
	if html != body {
		t.Errorf("正文被改写了，标题 id 应当原样保留\n  实际: %s\n  期望: %s", html, body)
	}
}

// TestExtractTOCSkipsEmptyHeadings pins the rule that a heading with no visible text never becomes
// an outline entry — and therefore never gets an anchor the outline cannot reach.
//
// TestExtractTOCSkipsEmptyHeadings 钉住这条规则：没有可见文本的标题不会成为大纲条目，
// 因此也不会得到一个大纲到不了的锚点。
func TestExtractTOCSkipsEmptyHeadings(t *testing.T) {
	body := `<h2 id="empty"></h2><h2 id="real">有文字</h2>`
	toc, html := extractTOC(body)
	if len(toc) != 1 || toc[0].ID != "real" {
		t.Fatalf("大纲 = %+v，期望只含 real", toc)
	}
	if html != body {
		t.Errorf("正文被改写了: %s", html)
	}
}

// TestBlogLinkHrefRegexAcceptsFragment: a deep link must still produce a card, and the fragment is
// now part of the captured target rather than something to throw away.
//
// The two are not in conflict. A fragment says where inside the article the reader lands, not which
// article it is — so the share is resolved from the slug half alone (service.shareIDFromSlug strips
// the fragment before parsing) while the fragment half is what lets the card describe the section
// instead of only the article. Dropping it here would make the precise card impossible to build
// without a second pass over the body.
//
// TestBlogLinkHrefRegexAcceptsFragment：深链接仍然必须能出卡片，而片段现在是被捕获的目标的一部分，
// 而不是要丢掉的东西。
//
// 两者并不冲突。片段说明的是读者落到文章里的哪个位置，而不是这是哪一篇文章——
// 因此分享是从 slug 那一半解析出来的（service.shareIDFromSlug 在解析前会剥掉片段），
// 而片段那一半正是让卡片能描述小节、而不只是描述文章的依据。
// 在这里丢掉它，就等于让精确的那张卡片必须再扫一遍正文才能建出来。
func TestBlogLinkHrefRegexAcceptsFragment(t *testing.T) {
	body := `<a href="/blog/1.135-94e527cec3#b-step-1">甲</a>` +
		`<a href="/blog/1.137-99975c2826">乙</a>` +
		`<a href="/blog/1.139-abcdef1234#%E7%89%99%E6%A0%B9">丙</a>`

	ms := blogLinkHrefRegex.FindAllStringSubmatch(body, -1)
	if len(ms) != 3 {
		t.Fatalf("匹配到 %d 条链接，期望 3 条: %+v", len(ms), ms)
	}
	want := []string{
		"1.135-94e527cec3#b-step-1",
		"1.137-99975c2826",
		"1.139-abcdef1234#%E7%89%99%E6%A0%B9",
	}
	for i, slug := range want {
		if ms[i][1] != slug {
			t.Errorf("第 %d 条的目标 = %q，期望 %q", i+1, ms[i][1], slug)
		}
	}
}

// TestBlogLinkPreviewJSStripsFragment keeps the script and the island in agreement: the island is
// keyed by `slug#anchor`, so the lookup tries the exact key first and only then the bare slug.
//
// The old script stripped the fragment unconditionally, which was right when the island was keyed by
// slug alone. It is now wrong in the other direction: stripping first would make every section card
// fall back to the article card, and the precise preview would never appear.
//
// TestBlogLinkPreviewJSStripsFragment 让脚本与数据岛保持一致：数据岛按 `slug#anchor` 索引，
// 因此查表先试精确键，之后才试裸 slug。
//
// 旧脚本无条件剥离片段，在数据岛只按 slug 索引时是对的。现在它错在另一个方向：
// 先剥离会让每张小节卡都回退成文章卡，精确预览永远不会出现。
func TestBlogLinkPreviewJSStripsFragment(t *testing.T) {
	if !strings.Contains(blogLinkPreviewJS, "split('#')") {
		t.Fatal("悬停预览脚本没有从 href 里分出片段，精确键无从查起")
	}
	if !strings.Contains(blogLinkPreviewJS, "data[t.bare]") {
		t.Fatal("悬停预览脚本没有裸 slug 兜底，没有小节信息的链接会完全没有卡片")
	}
}

// TestBlogThemeTargetAnchorCSS pins the three style rules the anchors need: a scroll margin on
// every addressable element, a soft :target highlight, and a still version for readers who asked
// for reduced motion.
//
// TestBlogThemeTargetAnchorCSS 钉住锚点需要的三条样式：每个可定位元素都有的滚动留白、
// 柔和的 :target 高亮，以及为要求减少动效的读者准备的静态版本。
func TestBlogThemeTargetAnchorCSS(t *testing.T) {
	for _, want := range []string{
		".post-body [id]{scroll-margin-top:7rem}",
		"@keyframes fns-target-flash",
		".post-body :target{animation:fns-target-flash 2.2s ease-out 1",
		"prefers-reduced-motion:reduce",
	} {
		if !strings.Contains(blogCSS, want) {
			t.Errorf("blogCSS 缺少关键规则：%s", want)
		}
	}

	// The reduced-motion branch must switch the animation off rather than merely shorten it.
	// 减少动效分支必须关掉动画，而不是仅仅缩短它。
	idx := strings.Index(blogCSS, "@keyframes fns-target-flash")
	if idx < 0 {
		t.Fatal("找不到定位高亮的 keyframes")
	}
	tail := blogCSS[idx:]
	if !strings.Contains(tail, "animation:none") {
		t.Error("减少动效时定位高亮没有退化为静态")
	}
}

// TestTOCTemplatesDecodeFragment: the template percent-encodes the fragment because the heading
// ids are Chinese, so both scroll-spy scripts have to decode it before getElementById.
//
// TestTOCTemplatesDecodeFragment：标题 id 是中文，模板因此会对片段做百分号编码，
// 所以两处滚动高亮脚本都必须在 getElementById 之前解码。
func TestTOCTemplatesDecodeFragment(t *testing.T) {
	cases := []struct {
		name string
		tmpl *template.Template
	}{
		{"文章页", blogPostTmpl},
		{"通用页", blogPageTmpl},
	}
	for _, c := range cases {
		if c.tmpl == nil || c.tmpl.Tree == nil {
			t.Fatalf("%s: 模板没有解析结果", c.name)
		}
		if body := c.tmpl.Tree.Root.String(); !strings.Contains(body, "decodeURIComponent") {
			t.Errorf("%s: 目录滚动高亮没有解码片段，中文锚点将永远匹配不到", c.name)
		}
	}
}

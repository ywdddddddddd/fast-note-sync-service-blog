package routers

import (
	"bytes"
	"html/template"
	"strings"
	"testing"

	"github.com/haierkeys/fast-note-sync-service/internal/service"
)

// TestBlogCSSBalanced 校验 blogCSS 的大括号配平。
//
// 为什么需要这条看起来多余的测试：2026-10-26 的一次样式改动漏了一个右括号，
// 于是 .dock-thumb.is-live 这条规则把**它之后的所有 CSS 都当成了嵌套**（Chrome 支持
// CSS Nesting，不会报错，只会让后面的选择器全部匹配不到）。后果是：
//   - 两个悬浮钮的 display:none 失效，移动端同时出现胶囊和悬浮钮
//   - 抽屉的面板过滤失效，热门与活跃两个面板叠在一起显示
//   - 该位置之后的其它样式也一并失效
//
// 编译通过、单元测试通过、页面也能正常打开 —— 只有肉眼能看出来。
// 这类错误必须在构建期拦住，所以用一条纯文本的配平检查兜底。
//
// TestBlogCSSBalanced guards brace balance in blogCSS. A single missing closing brace makes
// every following rule nest inside the previous one; Chrome accepts that silently, so the
// styles simply stop applying with no error anywhere.
func TestBlogCSSBalanced(t *testing.T) {
	css := blogCSS

	// 去掉注释再数，否则注释里的括号会误判。
	var b strings.Builder
	inComment := false
	for i := 0; i < len(css); i++ {
		c := css[i]
		if inComment {
			if c == '*' && i+1 < len(css) && css[i+1] == '/' {
				inComment = false
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(css) && css[i+1] == '*' {
			inComment = true
			i++
			continue
		}
		b.WriteByte(c)
	}
	body := b.String()

	if inComment {
		t.Fatalf("blogCSS 结束时仍在注释里：缺少 */")
	}

	depth := 0
	line := 1
	for i := 0; i < len(body); i++ {
		switch body[i] {
		case '\n':
			line++
		case '{':
			depth++
		case '}':
			depth--
			if depth < 0 {
				t.Fatalf("blogCSS 第 %d 行出现多余的 }", line)
			}
		}
	}
	if depth != 0 {
		t.Fatalf("blogCSS 大括号不配平，结尾还剩 %d 个未闭合的 {；"+
			"多出的一个 { 会让它之后的所有规则被当成嵌套，静默失效", depth)
	}
}

// TestBlogCSSHidesMobileFabs 确认移动端隐藏悬浮钮的规则确实存在。
// 这不是重复 TestBlogCSSBalanced：那条测结构，这条测「具体某条语义规则还在」。
// 两者曾经同时被同一个括号错误绕过 —— 结构坏了，语义规则就整块消失。
func TestBlogCSSHidesMobileFabs(t *testing.T) {
	for _, want := range []string{
		"body.is-post .graph-fab",
		"body.is-post .ask-fab",
		"body.is-home .ask-fab",
		"body.drawer-live .layout-home .rail>.panel:not(.act){display:none}",
	} {
		if !strings.Contains(blogCSS, want) {
			t.Errorf("blogCSS 缺少关键规则：%s", want)
		}
	}
}

// TestBlogCSSTableLayout pins the 2026-12-09 table repair.
//
// The bug was one declaration: `.post-body table{display:block}` turned every table into a block
// box, so the browser stopped aligning columns. The 18 anatomy comparison tables in this vault are
// read column by column — a 牙位 row has to line up with the same 牙位 in the header — and block
// layout destroyed exactly that. Nothing errored; the pages still rendered, just wrong.
//
// TestBlogCSSTableLayout 锁住 2026-12-09 的表格修复。
//
// 缺陷就是一行声明：`.post-body table{display:block}` 把每张表变成块级盒子，浏览器于是不再对齐列。
// 这个仓库里的 18 张解剖对比表是按列读的——一个牙位行必须与表头里的同一个牙位对齐——
// 而块级布局恰好毁掉了这件事。它不报错，页面照常渲染，只是错了。
func TestBlogCSSTableLayout(t *testing.T) {
	if strings.Contains(blogCSS, ".post-body table{\r\n  display:block") {
		t.Error("表格又回到 display:block：列宽会被压扁，对比表无法逐列对照")
	}
	for _, want := range []string{
		// The table itself keeps native layout and takes its content width.
		"display:table;width:max-content;min-width:100%",
		// The scroll shell carries the overflow, the shadows and the fullscreen button.
		".table-wrap-outer{",
		"overscroll-behavior-x:contain",
		"touch-action:pan-x pan-y",
		".table-wrap-outer.can-scroll-l::before{opacity:1}",
		".table-wrap-outer.can-scroll-r::after{opacity:1}",
		// Fullscreen comparison view with a sticky header.
		".table-full-panel{",
		"width:94vw;height:88dvh",
		".table-full-body thead th{",
		"position:sticky;top:0",
	} {
		if !strings.Contains(blogCSS, want) {
			t.Errorf("blogCSS 缺少宽表规则：%s", want)
		}
	}
	// The enhancement script is what wraps the tables; without it the CSS above does nothing.
	for _, want := range []string{"table-wrap-outer", "can-scroll-r", "table-full-layer"} {
		if !strings.Contains(blogPostEnhanceJS, want) {
			t.Errorf("blogPostEnhanceJS 缺少：%s", want)
		}
	}
}

// TestBlogCSSMobileErgonomics pins the five mobile items from 交接-29.
//
// Each of these is a small rule with a specific failure behind it: a capsule that covered the line
// being read, a 36px pager on a touch screen, a 15px layout jump between a short page and a long one.
//
// TestBlogCSSMobileErgonomics 锁住交接-29 里的五项手机端打磨。
//
// 每一条都对应一个具体的故障：遮住正在读的那一行的胶囊、触摸屏上 36px 的分页链接、
// 短页面与长页面之间 15px 的版面跳动。
func TestBlogCSSMobileErgonomics(t *testing.T) {
	for _, want := range []string{
		// 1. The capsule leaves on the way down, driven by a body-level state.
		"body.dock-hidden .dock{",
		"translateY(calc(100% + 2.5rem))",
		// 2. 44px hit areas on the phone.
		".dock-b{width:44px;height:44px}",
		".pg{min-width:44px;height:44px}",
		// 4. No layout jump when the scrollbar appears.
		"scrollbar-gutter:stable",
		// 5. The pinned seal and the cross-section neighbour.
		".card-pin{",
		".sib-cross{",
		// The citation card and the figure caption.
		".post-refs-card{",
		".post-body figure.post-fig figcaption{",
		// The breadcrumb that replaced the raw path.
		".post-crumbs{",
	} {
		if !strings.Contains(blogCSS, want) {
			t.Errorf("blogCSS 缺少移动端/阅读体验规则：%s", want)
		}
	}
}

// TestBlogTOCGroups guards the outline fold.
//
// The outline arrives flat; the panel needs h2 branches to draw a caret and collapse a whole
// subtree. A heading deeper than h2 with no parent must still land somewhere — dropping it would
// silently shorten the outline of a long lecture.
//
// TestBlogTOCGroups 守住目录折叠。
//
// 大纲是扁平的，而面板需要 h2 分支才能画折叠箭、整枝收起。
// 一个没有父级的深层标题仍然必须落到某处——把它丢掉会让一篇长讲义的大纲悄悄变短。
func TestBlogTOCGroups(t *testing.T) {
	items := []tocEntry{
		{ID: "a", Text: "第一节", Level: 2},
		{ID: "a1", Text: "小节一", Level: 3, ParentID: "a"},
		{ID: "a2", Text: "小节二", Level: 4, ParentID: "a"},
		{ID: "b", Text: "第二节", Level: 2},
		// No ParentID and no preceding h2 of its own: it must attach to 第二节, not vanish.
		{ID: "b1", Text: "小节三", Level: 3},
		{ID: "refs", Text: "## 📚 延伸串联与站内参考", Level: 2},
	}
	groups := blogTOCGroups(items)
	if len(groups) != 3 {
		t.Fatalf("分组数 = %d，期望 3（两个 h2 加一个参考区）", len(groups))
	}
	if len(groups[0].Children) != 2 {
		t.Errorf("第一节应有 2 个子项，得到 %d", len(groups[0].Children))
	}
	if len(groups[1].Children) != 1 {
		t.Errorf("无父级的 h3 应挂到最近的 h2 下，得到 %d 个子项", len(groups[1].Children))
	}
	if !groups[2].Entry.IsRefsSection {
		t.Error("「延伸串联与站内参考」没有被识别为参考区")
	}
	if !blogTOCShouldFold(items) == false {
		// Six entries is short: folding it would cost a click to see what was already visible.
		t.Error("六条大纲不应默认折叠")
	}
	long := make([]tocEntry, 30)
	for i := range long {
		long[i] = tocEntry{ID: "x", Text: "节", Level: 2}
	}
	if !blogTOCShouldFold(long) {
		t.Error("三十条大纲应默认折叠")
	}
}

// TestBlogPostTemplateCarriesTheEnhancements checks the wiring the CSS and scripts depend on.
//
// A rule that no template ever matches is worse than no rule: it reads as "done" in the stylesheet
// while the page stays as it was.
//
// TestBlogPostTemplateCarriesTheEnhancements 检查样式与脚本所依赖的接线。
//
// 一条永远匹配不到任何模板的规则比没有规则更糟：它在样式表里读起来像「已完成」，
// 而页面还是老样子。
// TestBlogPostTemplateRendersNewFields executes the article template with the fields added on
// 2026-12-09. html/template resolves fields at execution time, so a missing one is a 500 on the live
// site rather than a compile error — the same way /blog/archives turned into a 500 once.
//
// TestBlogPostTemplateRendersNewFields 用 2026-12-09 新增的字段执行一遍文章模板。
// html/template 在执行时才解析字段，因此缺一个字段不是编译错误，而是线上一个 500——
// /blog/archives 就曾这样坏过。
func TestBlogPostTemplateRendersNewFields(t *testing.T) {
	toc := []tocEntry{
		{ID: "a", Text: "第一节", Level: 2},
		{ID: "a1", Text: "小节", Level: 3, ParentID: "a"},
		{ID: "refs", Text: "延伸串联与站内参考", Level: 2, IsRefsSection: true},
	}
	var buf bytes.Buffer
	err := blogPostTmpl.Execute(&buf, blogPostView{
		Title:       "t · s",
		SiteName:    "s",
		PostTitle:   "标题",
		ActiveSlug:  "slug",
		Body:        template.HTML(`<div class="post-body"><h2 id="a">第一节</h2></div>`),
		TOC:         toc,
		TOCGroups:   blogTOCGroups(toc),
		TOCFold:     true,
		Breadcrumbs: []service.BlogBreadcrumb{{Name: "杏海无岸", URL: "/blog/c/x"}, {Name: "标题"}},
		Prev:        &blogSibling{Title: "上一篇", Slug: "p"},
		Next:        &blogSibling{Title: "下一篇", Slug: "n", IsCrossSection: true, SectionName: "口腔修复学"},
	})
	if err != nil {
		t.Fatalf("文章模板执行失败：%v", err)
	}
	out := buf.String()
	for _, want := range []string{
		"post-crumbs",
		"/blog/c/x",
		"data-toc-fold=\"1\"",
		"toc-grp has-sub",
		"sib-cross",
		"口腔修复学",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("渲染结果缺少 %q", want)
		}
	}
	// The raw vault path must be gone from the meta line.
	if strings.Contains(out, `<span>3-口腔修复学/`) {
		t.Error("meta 行仍然直接暴露仓库路径")
	}
}

func TestBlogPostTemplateCarriesTheEnhancements(t *testing.T) {
	post := blogPostTmpl.Tree.Root.String()
	for _, want := range []string{
		"data-toc-fold",
		"toc-fold",
		"data-level",
		"post-crumbs",
		"postenhance",
		"nav-search-btn",
		// Only the prefix is asserted here. html/template rewrites a parsed tree in place the
		// first time it executes — every action gains an escaper pipe — so the exact
		// `{{searchAssetVer}}` form is only stable in the raw source strings, which
		// TestSearchAssetVerIsTheSingleSourceOfTruth checks. What matters on this parsed tree is
		// that the tag is versioned at all and that the old hand-pinned literal is gone.
		//
		// 这里只断言前缀。html/template 在首次执行时会就地改写解析树——每个动作都长出一条
		// 转义管道——因此 `{{searchAssetVer}}` 的精确形态只在原始字符串里稳定，
		// 而那由 TestSearchAssetVerIsTheSingleSourceOfTruth 检查。在这棵解析树上要紧的是：
		// 这个标签确实带了版本，且旧的写死字面量已经消失。
		"search.js?v=",
	} {
		if !strings.Contains(post, want) {
			t.Errorf("文章模板缺少 %q", want)
		}
	}
	if strings.Contains(post, "search.js?v=s1") {
		t.Error("文章模板仍然写死 search.js?v=s1，改 blogSearchAssetVer 不会让它的缓存失效")
	}
	if !strings.Contains(blogPostEnhanceJS, "延伸串联与站内参考") {
		t.Error("文章增强脚本没有识别文末参考区的标题")
	}
	if !strings.Contains(blogPostEnhanceJS, "refs-more") {
		t.Error("文章增强脚本没有渲染展开按钮")
	}
	// The same trap as blog_injected_test: this constant is injected inside a script element, so a
	// literal closing tag anywhere in it — even in a comment — is markup to the HTML parser.
	//
	// 与 blog_injected_test 同一个坑：这个常量被注入到 script 元素里，
	// 因此它内部任何位置的字面结束标签——哪怕在注释里——对 HTML 解析器都是标记。
	lower := strings.ToLower(blogPostEnhanceJS)
	for _, tag := range []string{"</script", "</style"} {
		if strings.Contains(lower, tag) {
			t.Errorf("blogPostEnhanceJS 里出现了字面量 %q", tag)
		}
	}
	if strings.Contains(blogPostEnhanceJS, "`") {
		t.Error("blogPostEnhanceJS 里出现了反引号：Go 原始字符串会被提前结束")
	}
}

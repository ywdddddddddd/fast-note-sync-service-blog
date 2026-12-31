package routers

import (
	"bytes"
	"html/template"
	"os/exec"
	"regexp"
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
	// It lives in blogTableEnhanceJS now: the table shell is injected into the page-note template
	// as well, because a wide table in a page note used to be clipped by html overflow-x:clip.
	//
	// 增强脚本负责包装表格；没有它上面的 CSS 什么都不做。它现在在 blogTableEnhanceJS 里：
	// 表格外壳也注入页面笔记模板，因为页面笔记里的宽表曾被 html 的 overflow-x:clip 裁掉。
	for _, want := range []string{"table-wrap-outer", "can-scroll-r", "table-full-layer"} {
		if !strings.Contains(blogTableEnhanceJS, want) {
			t.Errorf("blogTableEnhanceJS 缺少：%s", want)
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
	if !blogTOCShouldFold(items) {
		t.Error("带子标题的大纲应默认折叠到最高层级")
	}
	flat := make([]tocEntry, 30)
	for i := range flat {
		flat[i] = tocEntry{ID: "x", Text: "节", Level: 2}
	}
	if blogTOCShouldFold(flat) {
		t.Error("三十条扁平 h2 大纲没有子级，不应默认折叠")
	}
	shortWithSub := []tocEntry{
		{ID: "a", Text: "第一节", Level: 2},
		{ID: "a1", Text: "小节", Level: 3, ParentID: "a"},
	}
	if !blogTOCShouldFold(shortWithSub) {
		t.Error("短文章只要有子标题也应默认折叠")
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
	// The outline rows are rendered by the recursive tocnode template now, which is an associated
	// template rather than part of the root tree; its attributes are still part of what the
	// article page ships, so they are checked on that template.
	//
	// 大纲行现在由递归的 tocnode 模板渲染，它是关联模板而不是根树的一部分；它的属性仍然是文章页
	// 发出的内容，因此在那个模板上检查。
	if tn := blogPostTmpl.Lookup("tocnode"); tn != nil && tn.Tree != nil {
		post += tn.Tree.Root.String()
	}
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
	// Same shape check as TestSearchAssetVerIsTheSingleSourceOfTruth: match a hand-written version,
	// not one particular literal, so bumping blogSearchAssetVer never turns this guard into a
	// tautology that passes while a hand-pinned `?v=s2` ships.
	//
	// 与 TestSearchAssetVerIsTheSingleSourceOfTruth 同一个形态检查：匹配手写的版本号，而不是某个
	// 特定字面量，这样递增 blogSearchAssetVer 永远不会把这条守卫变成一句空话——空到让手写的
	// `?v=s2` 照样上线。
	for _, m := range regexp.MustCompile(`search\.js\?v=([^"'\s>]*)`).FindAllStringSubmatch(post, -1) {
		if !strings.HasPrefix(m[1], "{{") {
			t.Errorf("文章模板仍然写死 search.js?v=%s，改 blogSearchAssetVer 不会让它的缓存失效", m[1])
		}
	}
	if !strings.Contains(blogPostEnhanceJS, "延伸串联与站内参考") {
		t.Error("文章增强脚本没有识别文末参考区的标题")
	}
	if strings.Contains(blogPostEnhanceJS, "refs-more") || strings.Contains(blogPostEnhanceJS, "is-folded") {
		t.Error("文章增强脚本不应再折叠文末参考列表")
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

// ── WP-D 守卫：全站唯一真相令牌、第三轨、顶栏三件套、图片圆角、动效总闸 ──────

// cssRuleBody returns the declaration block of the first rule whose selector is exactly sel.
//
// Brace-matched rather than "up to the next closing brace": a rule nested inside @media would
// otherwise be truncated at the inner brace and the assertion would silently pass on half a block.
//
// cssRuleBody 返回第一条选择器恰为 sel 的规则的声明块内容。
// 用花括号配对而不是「找到下一个右括号」：@media 里嵌套的规则会让后者提前收尾，
// 断言于是只检查了半块内容还照样通过。
func cssRuleBody(css, sel string) (string, bool) {
	at := strings.Index(css, sel+"{")
	if at < 0 {
		return "", false
	}
	open := at + len(sel)
	depth := 0
	for i := open; i < len(css); i++ {
		switch css[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return css[open+1 : i], true
			}
		}
	}
	return "", false
}

// cssRuleBodyContaining is cssRuleBody for a selector that appears more than once: it returns the
// first block that also contains marker.
//
// A selector legitimately appears twice in this stylesheet — once in the shared 44px hit-area list
// (which only sets position:relative) and once as its own appearance rule. Reading the first match
// would assert against the wrong block and pass on nothing.
//
// cssRuleBodyContaining 是给「选择器出现不止一次」的情况用的 cssRuleBody：返回第一块同时包含
// marker 的声明块。
//
// 同一个选择器在本样式表里合法地出现两次——一次在共用的 44px 热区清单里（只设 position:relative），
// 一次是它自己的外观规则。读第一处会断言错块，且什么也没验证到。
func cssRuleBodyContaining(css, sel, marker string) (string, bool) {
	for i := 0; ; {
		at := strings.Index(css[i:], sel+"{")
		if at < 0 {
			return "", false
		}
		at += i
		body, ok := cssRuleBody(css[at:], sel)
		if ok && strings.Contains(body, marker) {
			return body, true
		}
		i = at + len(sel) + 1
	}
}

// cssVarValue reads one custom property out of a declaration block.
// cssVarValue 从声明块里取一个自定义属性的值。
func cssVarValue(body, name string) string {
	i := strings.Index(body, name+":")
	if i < 0 {
		return ""
	}
	rest := body[i+len(name)+1:]
	if j := strings.IndexAny(rest, ";}"); j >= 0 {
		rest = rest[:j]
	}
	return strings.TrimSpace(rest)
}

// cssSelectorsWithPrefix collects every selector that begins with prefix, whitespace-normalised.
//
// Normalised because a selector may be wrapped across lines; comparing raw text would then report
// a formatting difference as a missing twin.
//
// cssSelectorsWithPrefix 收集所有以 prefix 开头的选择器，并把空白归一化。
// 归一化是因为选择器可能跨行书写，直接比原文会把一处排版差异报成「缺少孪生规则」。
func cssSelectorsWithPrefix(src, prefix string) map[string]bool {
	out := map[string]bool{}
	for i := 0; ; {
		at := strings.Index(src[i:], prefix)
		if at < 0 {
			break
		}
		at += i
		i = at + len(prefix)
		open := strings.Index(src[i:], "{")
		if open < 0 {
			break
		}
		open += i
		sel := src[i:open]
		if strings.ContainsAny(sel, ";}") {
			continue
		}
		out[strings.Join(strings.Fields(sel), " ")] = true
	}
	return out
}

// TestBlogCSSColumnPaletteHasThreeTracks pins the one thing every page now depends on: the six
// column colours are declared in blog_theme.go, and in all of its theme tracks.
//
// Why this is not cosmetic. The palette used to exist twice — a byte-identical copy in
// blog_graph_fragment.go and another in blog_wrong_book.go — because each page file was written
// by a different workstream. Two copies of "which colour is 口腔修复学" is how the same column ends
// up two different colours on two pages, and the reader has to memorise two legends.
//
// The three-track part is the failure this repository keeps re-learning: a rule written only under
// html.dark never applies to a reader who has not touched the theme button, and that is almost
// everybody. The system track is html:not(.light) inside the media query.
//
// TestBlogCSSColumnPaletteHasThreeTracks 钉住所有页面现在都依赖的一件事：
// 六个栏目色声明在 blog_theme.go 里，且在它的每一条主题轨道上。
//
// 为什么这不是装饰问题。这份色板曾经有两份——blog_graph_fragment.go 一份、blog_wrong_book.go
// 一份，逐字节相同——因为两个页面文件属于两条工作线。「口腔修复学是哪种颜色」有两个副本，
// 就是同一个栏目在两个页面上是两种颜色的起点，而读者得记住两套图例。
//
// 三轨那一半是这个仓库反复重新学到的故障：只写在 html.dark 下的规则，对从没点过主题键的读者
// 永远不生效，而那是绝大多数人。系统轨道是媒体查询里的 html:not(.light)。
func TestBlogCSSColumnPaletteHasThreeTracks(t *testing.T) {
	tracks := []struct{ name, sel string }{
		{"浅色 :root", ":root"},
		{"显式深色 html.dark", "html.dark"},
		{"显式亮色 html.light", "html.light"},
		{"跟随系统 html:not(.light)", "html:not(.light)"},
	}
	tokens := []string{
		"--gsec-0", "--gsec-1", "--gsec-2", "--gsec-3", "--gsec-4", "--gsec-5", "--gsec-other",
	}

	got := map[string]map[string]string{}
	for _, tr := range tracks {
		body, ok := cssRuleBody(blogCSS, tr.sel)
		if !ok {
			t.Fatalf("%s：blogCSS 里找不到这条规则", tr.name)
		}
		got[tr.name] = map[string]string{}
		for _, tok := range tokens {
			v := cssVarValue(body, tok)
			if v == "" {
				t.Errorf("%s 缺少 %s：栏目色板必须四条轨道齐全，"+
					"只写 html.dark 的覆盖对「跟随系统」的读者永远不生效", tr.name, tok)
				continue
			}
			got[tr.name][tok] = v
		}
	}

	// 「齐全」不能只是把同一组值抄四遍：浅色与深色必须真的不同，否则夜间节点会糊成一片暗块，
	// 而「颜色即栏目」正是这张图的全部意义。
	light := got["浅色 :root"]["--gsec-0"]
	dark := got["显式深色 html.dark"]["--gsec-0"]
	if light != "" && light == dark {
		t.Errorf("--gsec-0 在浅色与深色下同为 %q：深色轨道必须提亮，否则节点在深墨底上分不开", light)
	}
	if sys := got["跟随系统 html:not(.light)"]["--gsec-0"]; sys != dark {
		t.Errorf("跟随系统的 --gsec-0 = %q，显式深色 = %q：两条暗色轨道必须同值，"+
			"否则点过主题键与没点过的人看到两种夜间配色", sys, dark)
	}
	if lit := got["显式亮色 html.light"]["--gsec-0"]; lit != light {
		t.Errorf("显式亮色的 --gsec-0 = %q，:root = %q：两条亮色轨道必须同值", lit, light)
	}
}

// TestBlogCSSEveryDarkRuleHasASystemTwin is the recurrence guard from the audit's appendix:
// every `html.dark X` selector in the stylesheet must have an `html:not(.light) X` twin.
//
// This is the single most repeated bug in this file. `html.dark` matches only readers who pressed
// the theme button; the default state adds no class at all, so a dark-only override is invisible
// to the majority. Two of them shipped in the list page (the pinned seal and the cover opacity)
// and were caught by hand.
//
// TestBlogCSSEveryDarkRuleHasASystemTwin 是审计附录里那条防复发守卫：
// 样式表里每个 `html.dark X` 选择器都必须有一个 `html:not(.light) X` 的孪生兄弟。
//
// 这是本文件里复发次数最多的缺陷。`html.dark` 只匹配按过主题键的读者；默认状态一个类都不加，
// 因此只写暗色的覆盖对大多数人是不可见的。列表页曾经同时出现两处（置顶印章与封面不透明度），
// 是靠人工发现的。
func TestBlogCSSEveryDarkRuleHasASystemTwin(t *testing.T) {
	src := stripCSSCommentsForTest(blogCSS)

	darks := cssSelectorsWithPrefix(src, "html.dark ")
	if len(darks) == 0 {
		t.Fatal("一条 html.dark 组件规则都没找到：这条守卫会永远通过，等于没有")
	}
	twins := cssSelectorsWithPrefix(src, "html:not(.light) ")

	for sel := range darks {
		if twins[sel] {
			continue
		}
		t.Errorf("`html.dark %s` 没有孪生兄弟 `html:not(.light) %s`：\n"+
			"  只写 html.dark 的覆盖对「跟随系统」的读者永远不生效——而那是不点主题键的绝大多数人。\n"+
			"  补一条 @media (prefers-color-scheme:dark){ html:not(.light) %s{…} }。",
			sel, sel, sel)
	}
}

// TestBlogCSSDarkThirdTrack pins the two component-level third tracks by name, on top of the
// general twin guard above: the general guard proves *a* twin exists, these prove the twin says
// what the design says.
//
// TestBlogCSSDarkThirdTrack 在上面的通用守卫之外，按名字钉住两处组件级第三轨：
// 通用守卫只证明「有孪生规则」，这里证明孪生规则写的是设计要求的那些值。
func TestBlogCSSDarkThirdTrack(t *testing.T) {
	for _, want := range []struct{ sel, why string }{
		{"html:not(.light) .card-pin{",
			"跟随系统的暗色下，置顶印章仍是亮色版的 22% / 7%，与「置顶」这个语义不匹配"},
		{"html:not(.light) .post-card .cover{opacity:.52}",
			"跟随系统的暗色下，封面仍是亮色版的 .60 —— 正是注释里判定为越过那条线的那一档"},
		{"html:not(.light) .post-card:hover .cover{opacity:.62}",
			"悬停档也要跟着走，否则指针一过封面就跳回亮色值"},
	} {
		if !strings.Contains(blogCSS, want.sel) {
			t.Errorf("blogCSS 缺少 %q：%s", want.sel, want.why)
		}
	}
	// 孪生规则不能取代原规则：显式深色仍然要命中。
	for _, want := range []string{
		"html.dark .card-pin{",
		"html.dark .post-card .cover{opacity:.52}",
		"html.dark .post-card:hover .cover{opacity:.62}",
	} {
		if !strings.Contains(blogCSS, want) {
			t.Errorf("blogCSS 缺少 %q：补第三轨不等于可以删掉显式深色那一轨", want)
		}
	}
}

// TestBlogThemeScriptBroadcastsTheme pins the contract WP-B and WP-C build on: apply() announces
// the new theme on document as `fns:theme`.
//
// Without it, any component that resolves CSS variables into JS constants at mount time keeps
// painting the old theme's colours. The graph engine is exactly that component: it writes node
// fills as SVG attributes, so after a theme switch the page turns dark while every node stays a
// colour tuned for white paper — and the darkened palette is never read.
//
// TestBlogThemeScriptBroadcastsTheme 钉住 WP-B 与 WP-C 依赖的契约：apply() 在 document 上广播
// `fns:theme`。
//
// 没有它，任何在挂载时把 CSS 变量解析成 JS 常量的组件都会继续画旧主题的颜色。图谱引擎正是
// 这样一个组件：节点填充写成 SVG 属性，因此切主题后页面变暗、而每个节点仍是「为白纸调的」颜色，
// 暗色版色板永远不会被读到。
func TestBlogThemeScriptBroadcastsTheme(t *testing.T) {
	want := "document.dispatchEvent(new CustomEvent('fns:theme', { detail: { mode: m } }))"
	if !strings.Contains(blogThemeScript, want) {
		t.Fatalf("blogThemeScript 没有广播 fns:theme：找不到 %q", want)
	}

	// 广播必须在类落定之后。写在前面的话，监听者读到的还是上一套类。
	cls := strings.Index(blogThemeScript, "h.classList.add('dark')")
	ev := strings.Index(blogThemeScript, "CustomEvent('fns:theme'")
	if cls < 0 || ev < 0 || ev < cls {
		t.Errorf("fns:theme 的广播位置（%d）不在主题类落定（%d）之后：监听者会读到上一套类", ev, cls)
	}

	// 「跟随系统」的读者不会点主题键，他们的主题变化来自操作系统。那条路径也必须广播。
	if !strings.Contains(blogThemeScript, "prefers-color-scheme:dark") {
		t.Error("blogThemeScript 没有监听 prefers-color-scheme:dark：跟随系统的读者永远不会收到 fns:theme")
	}
	if !strings.Contains(blogThemeScript, "apply('system')") {
		t.Error("系统主题变化时没有重跑 apply('system')：内联底色与主题键标题都会停在旧值")
	}
}

// TestBlogThemeBtnInPostAndPageTemplates 验证文章页与页面笔记都补齐独立 #fns-theme 按钮，
// 且共用常量 blogThemeBtnPartial 拼入共享外壳与独立模板解析器。
func TestBlogThemeBtnInPostAndPageTemplates(t *testing.T) {
	if !strings.Contains(blogChromePartials, blogThemeBtnPartial) {
		t.Error("blogChromePartials must embed blogThemeBtnPartial")
	}
	var postBuf, pageBuf bytes.Buffer
	if err := blogPostTmpl.Execute(&postBuf, blogPostView{Title: "t · s", SiteName: "s", PostTitle: "标题", ActiveSlug: "slug"}); err != nil {
		t.Fatalf("execute blogPostTmpl: %v", err)
	}
	if err := blogPageTmpl.Execute(&pageBuf, blogPageView{PageTitle: "友链", SiteName: "s", PageAlias: "friends"}); err != nil {
		t.Fatalf("execute blogPageTmpl: %v", err)
	}
	if !strings.Contains(postBuf.String(), `id="fns-theme"`) {
		t.Error("article page missing independent #fns-theme button")
	}
	if !strings.Contains(pageBuf.String(), `id="fns-theme"`) {
		t.Error("page note missing independent #fns-theme button")
	}
	if !strings.Contains(blogThemeScript, "getElementById('fns-theme')") ||
		!strings.Contains(blogThemeScript, "b.addEventListener('click'") {
		t.Error("blogThemeScript must bind click handler on #fns-theme")
	}
	for _, want := range []string{
		"function setInert(",
		"function setHidden(",
		"function focusDrawer(",
		"window.addEventListener('resize'",
		"syncMobileClosed()",
	} {
		if !strings.Contains(postBuf.String(), want) {
			t.Errorf("article page drawer script missing %q", want)
		}
	}
}

// TestBlogSnowBtnWiring 验证飘雪开关按钮与脚本接入全站：共享外壳、文章页、页面笔记都包含
// #fns-snow 与 snow.js，且样式表包含 .snow-btn 规则。
func TestBlogSnowBtnWiring(t *testing.T) {
	if !strings.Contains(blogChromePartials, blogSnowBtnPartial) {
		t.Error("blogChromePartials must embed blogSnowBtnPartial")
	}
	if n := strings.Count(blogThemeBtnPartial, `id="fns-theme"`); n != 1 {
		t.Errorf("blogThemeBtnPartial has %d #fns-theme buttons, want 1", n)
	}
	if !strings.Contains(blogThemeBtnPartial, `id="fns-snow"`) {
		t.Error("blogThemeBtnPartial must include #fns-snow next to #fns-theme")
	}
	for _, want := range []string{
		`src="/blog/snow.js?v={{snowAssetVer}}"`,
	} {
		if !strings.Contains(blogChromePartials, want) {
			t.Errorf("blogChromePartials missing %q", want)
		}
	}

	var postBuf, pageBuf bytes.Buffer
	if err := blogPostTmpl.Execute(&postBuf, blogPostView{Title: "t · s", SiteName: "s", PostTitle: "标题", ActiveSlug: "slug"}); err != nil {
		t.Fatalf("execute blogPostTmpl: %v", err)
	}
	if err := blogPageTmpl.Execute(&pageBuf, blogPageView{PageTitle: "友链", SiteName: "s", PageAlias: "friends"}); err != nil {
		t.Fatalf("execute blogPageTmpl: %v", err)
	}
	for name, out := range map[string]string{
		"article page": postBuf.String(),
		"page note":    pageBuf.String(),
	} {
		for _, want := range []string{
			`id="fns-snow"`,
			"/blog/snow.js?v=" + blogSnowAssetVer,
		} {
			if !strings.Contains(out, want) {
				t.Errorf("%s missing %q", name, want)
			}
		}
	}

	for _, want := range []string{
		".snow-btn{",
		".snow-ico{",
		`.snow-btn[data-snow="on"]`,
		"@keyframes fns-snow-spin",
		"@keyframes fns-snow-pop",
		"prefers-reduced-motion:reduce",
	} {
		if !strings.Contains(blogCSS, want) {
			t.Errorf("blogCSS missing %q", want)
		}
	}
}

// TestBlogFireworksBtnWiring 验证跨年烟花开关按钮与脚本接入全站：共享外壳、文章页、页面笔记都包含
// #fns-fireworks 与 fireworks.js，且样式表包含 .fw-btn 规则。
func TestBlogFireworksBtnWiring(t *testing.T) {
	if !strings.Contains(blogChromePartials, blogFireworksBtnPartial) {
		t.Error("blogChromePartials must embed blogFireworksBtnPartial")
	}
	if n := strings.Count(blogThemeBtnPartial, `id="fns-theme"`); n != 1 {
		t.Errorf("blogThemeBtnPartial has %d #fns-theme buttons, want 1", n)
	}
	if !strings.Contains(blogThemeBtnPartial, `id="fns-fireworks"`) {
		t.Error("blogThemeBtnPartial must include #fns-fireworks next to #fns-snow")
	}
	for _, want := range []string{
		`src="/blog/fireworks.js?v={{fireworksAssetVer}}"`,
	} {
		if !strings.Contains(blogChromePartials, want) {
			t.Errorf("blogChromePartials missing %q", want)
		}
	}

	var postBuf, pageBuf bytes.Buffer
	if err := blogPostTmpl.Execute(&postBuf, blogPostView{Title: "t · s", SiteName: "s", PostTitle: "标题", ActiveSlug: "slug"}); err != nil {
		t.Fatalf("execute blogPostTmpl: %v", err)
	}
	if err := blogPageTmpl.Execute(&pageBuf, blogPageView{PageTitle: "友链", SiteName: "s", PageAlias: "friends"}); err != nil {
		t.Fatalf("execute blogPageTmpl: %v", err)
	}
	for name, out := range map[string]string{
		"article page": postBuf.String(),
		"page note":    pageBuf.String(),
	} {
		for _, want := range []string{
			`id="fns-fireworks"`,
			"/blog/fireworks.js?v=" + blogFireworksAssetVer,
		} {
			if !strings.Contains(out, want) {
				t.Errorf("%s missing %q", name, want)
			}
		}
	}

	for _, want := range []string{
		".fw-btn{",
		".fw-ico{",
		`.fw-btn[data-fireworks="on"]`,
		"@keyframes fns-fw-sparkle",
		"@keyframes fns-fw-pulse",
		"@keyframes fns-fw-pop",
		"prefers-reduced-motion:reduce",
	} {
		if !strings.Contains(blogCSS, want) {
			t.Errorf("blogCSS missing %q", want)
		}
	}
}

// TestBlogRailPanelNotInRiseOrReveal 验证右侧 .rail>.panel 不再参与 fns-rise 延迟入场，
// 也不在 .reveal 选择器中（首屏立即可见，不闪烁）。
func TestBlogRailPanelNotInRiseOrReveal(t *testing.T) {
	riseBody, ok := cssRuleBody(blogCSS, ".stats .stat,\n.list .item")
	if !ok {
		t.Fatal("找不到 fns-rise 入场规则")
	}
	if !strings.Contains(riseBody, "animation:fns-rise") {
		t.Fatalf("fns-rise 规则内容异常：%s", riseBody)
	}
	if strings.Contains(riseBody, ".rail>.panel") {
		t.Error("fns-rise 规则仍包含 .rail>.panel")
	}
	for _, bad := range []string{
		".rail>.panel:nth-child(1)",
		".rail>.panel:nth-child(2)",
		".rail>.panel:nth-child(3)",
	} {
		if strings.Contains(blogCSS, bad) {
			t.Errorf("blogCSS 仍保留右侧栏延迟规则 %s", bad)
		}
	}
	if strings.Contains(blogThemeScript, ".aside, .rail, .footer") {
		t.Error("blogThemeScript 的 .reveal 选择器仍包含 .rail")
	}
	if !strings.Contains(blogThemeScript, ".aside, .footer") {
		t.Error("blogThemeScript 的 .reveal 选择器缺少 .aside/.footer 基线")
	}
}

// TestBlogThemeScriptResizeObserverUsesRAFAndHysteresis 验证两处 ResizeObserver 均通过
// requestAnimationFrame 合并执行以规避 loop 告警，且顶栏 is-scrolled 使用 24/8 迟滞阈值。
func TestBlogThemeScriptResizeObserverUsesRAFAndHysteresis(t *testing.T) {
	if !strings.Contains(blogThemeScript, "new ResizeObserver(scheduleMeasure).observe(docEl)") {
		t.Error("docEl ResizeObserver 未走 requestAnimationFrame 合并回调")
	}
	if !strings.Contains(blogTableEnhanceJS, "new ResizeObserver(scheduleSync).observe(wrap)") {
		t.Error("table-wrap ResizeObserver 未走 requestAnimationFrame 合并回调")
	}
	for _, want := range []string{
		"window.requestAnimationFrame(function () {",
		"if (!barScrolled && y > 24)",
		"else if (barScrolled && y < 8)",
	} {
		if !strings.Contains(blogThemeScript, want) {
			t.Errorf("blogThemeScript 缺少 %q", want)
		}
	}
	for _, bad := range []string{
		"new ResizeObserver(measure)",
		"new ResizeObserver(sync)",
	} {
		if strings.Contains(blogThemeScript, bad) || strings.Contains(blogTableEnhanceJS, bad) {
			t.Errorf("仍存在同步 ResizeObserver 回调：%s", bad)
		}
	}
}

// TestBlogCSSNavSearchBtnMatchesTopbar pins the top-bar three-piece alignment.
//
// The search button used to be 28px tall with an 8.8px radius and a 12px label, sitting between a
// 32px theme button and a 36px burger: a visible three-step staircase on the right of the bar, and
// the only top-bar control the 44px hit-area rule did not catch.
//
// TestBlogCSSNavSearchBtnMatchesTopbar 钉住顶栏三件套的对齐。
//
// 搜索钮曾经是 28px 高、8.8px 圆角、12px 字号，夹在 32px 的主题键与 36px 的汉堡之间：
// 顶栏右侧一条肉眼可见的三级阶梯，而且它是 44px 热区规则唯一没接住的顶栏控件。
func TestBlogCSSNavSearchBtnMatchesTopbar(t *testing.T) {
	// .nav-search-btn 出现两次：一次在 44px 热区的选择器清单里（只有 position:relative），
	// 一次是它自己的外观规则。这里要的是后者，所以取第一块含 min-height 的。
	body, ok := cssRuleBodyContaining(blogCSS, ".nav-search-btn", "min-height:32px")
	if !ok {
		t.Fatal("blogCSS 里找不到 .nav-search-btn 的外观规则（含 min-height:32px）")
	}
	for _, want := range []string{
		"min-height:32px",    // 与 .theme-btn 同高
		"border-radius:8px",  // 与 .theme-btn 同圆角
		"font-size:.8125rem", // 与 .topnav a 同字号
		"padding:.34rem .55rem",
	} {
		if !strings.Contains(body, want) {
			t.Errorf(".nav-search-btn 缺少 %q：顶栏右侧会出现「搜索 / 主题 / 汉堡」三级阶梯", want)
		}
	}
	// 44px 热区：它必须被那条统一规则接住，否则它是顶栏里唯一点不中的控件。
	if !strings.Contains(blogCSS, ".nav-search-btn::after") {
		t.Error("blogCSS 没有把 .nav-search-btn 纳入 44px 触控热区规则")
	}
}

// TestBlogAskNewHasNoPressScale pins the three defects fixed on the 新对话 button.
//
//   - Two `margin-left:auto` in one flex row make flexbox split the free space between them, so
//     the button drifts to the middle of the title bar instead of sitting next to 关闭.
//   - `:active{transform:scale(.97)}` is the exact bug the theme's own comment (see
//     .graphcard-icon) calls out: the button shrinks under the pointer, the pointer ends up
//     outside the shrunken box, and the browser decides it was never a click.
//   - 44px of visual height makes the title bar 13px taller, and on a phone that 13px comes out of
//     the conversation area, because the panel's height is min(92vh, …).
//
// TestBlogAskNewHasNoPressScale 钉住「新对话」上修掉的三个缺陷。
//
//   - 同一 flex 行里两个 `margin-left:auto` 会让 flexbox 把剩余空间均分，按钮于是飘到标题栏
//     中段，而不是紧挨着「关闭」。
//   - `:active{transform:scale(.97)}` 正是主题自己那条注释（见 .graphcard-icon）点名的 bug：
//     按钮在指针下缩小，指针落到缩小后的盒子之外，浏览器判定这从来不是一次点击。
//   - 44px 的视觉高度把标题栏撑高 13px，而手机上那 13px 是从对话区里扣的——
//     面板高度是 min(92vh, …)。
func TestBlogAskNewHasNoPressScale(t *testing.T) {
	// 整块样式从 st.textContent 开始：.ask-head-acts（动作组）声明在 .ask-new 之前，
	// 只从 .ask-new{ 起截会漏掉它，而「双 margin-left:auto」正是要在这块里数的。
	start := strings.Index(blogAskScript, "st.textContent =")
	end := strings.Index(blogAskScript, "document.head.appendChild(st)")
	if start < 0 || end < 0 || end < start {
		t.Fatal("blogAskScript 里找不到 .ask-new 的样式块")
	}
	// 只数真正会进样式表的行：注释里提到 margin-left:auto 是在解释这条规则，
	// 把它算进去会让守卫在「已经修好」的代码上报错。
	var css strings.Builder
	for _, line := range strings.Split(blogAskScript[start:end], "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") {
			continue
		}
		css.WriteString(line)
		css.WriteString("\n")
	}
	block := css.String()

	if strings.Contains(block, "scale(") {
		t.Error(".ask-new 的样式块里出现了 scale(：按下缩放会让指针落到缩小后的区域之外，" +
			"浏览器判定这不是一次 click ——「按下去有动效、功能没反应」")
	}
	if !strings.Contains(block, "min-height:1.9rem") {
		t.Error(".ask-new 没有改成 min-height:1.9rem：44px 会把标题栏撑高 13px，从手机对话区里扣")
	}
	if !strings.Contains(block, "inset:-7px") {
		t.Error(".ask-new 没有用 ::after{inset:-7px} 补 44px 热区：视觉高度降下来之后热区必须补回去")
	}
	if !strings.Contains(block, ".ask-head-acts{") {
		t.Error(".ask-new 没有包进 .ask-head-acts 动作组：margin-left:auto 会与 .ask-close 的那个均分空间")
	}
	if n := strings.Count(block, "margin-left:auto"); n != 1 {
		t.Errorf(".ask-new 样式块里 margin-left:auto 出现 %d 次，应当只有外层动作组那一次；"+
			"同一 flex 行里两个 auto 左边距会把按钮推到标题栏中段", n)
	}
	if !strings.Contains(block, "prefers-reduced-motion:reduce") {
		t.Error(".ask-new 没有 prefers-reduced-motion 降级：它的 .18s 过渡会照常执行")
	}
}

// TestBlogCSSImageRadiusAndScrims pins the P2 tidy-up: two image radii instead of four, tokenised
// scrims instead of hard-coded black, dvh instead of a vh max-height that fights it, and the
// reduced-motion tail gate.
//
// TestBlogCSSImageRadiusAndScrims 钉住 P2 的收口：图片圆角两档而不是四档、遮罩走令牌而不是硬编码
// 黑色、用 dvh 而不是与它打架的 vh max-height、以及减少动效的收尾总闸。
func TestBlogCSSImageRadiusAndScrims(t *testing.T) {
	// 正文插图与图注图同一档。
	if !strings.Contains(blogCSS, "img{max-width:100%;height:auto;border-radius:.6rem}") {
		t.Error("全局 img 圆角不是 .6rem：正文插图与图注图会差 1.6px，同一页里出现两种角")
	}
	if !strings.Contains(blogCSS, ".post-body figure.post-fig img{margin:0;border-radius:.6rem}") {
		t.Error("图注图圆角不是 .6rem：与正文插图不一致")
	}
	// 封面两处同一档：桌面 16px，移动端也必须 16px。
	if !strings.Contains(blogCSS, ".hero-img{border-radius:16px}") {
		t.Error("移动端 .hero-img 圆角不是 16px：与 .post-card .cover 的 16px 不一致")
	}
	if strings.Contains(blogCSS, ".hero-img{border-radius:12px}") {
		t.Error("移动端 .hero-img 又回到 12px")
	}

	// 全屏对照层：dvh 与 vh 混用会让移动端地址栏收起时的结果被 max-height 顶回去。
	panel, ok := cssRuleBody(blogCSS, ".table-full-panel")
	if !ok {
		t.Fatal("blogCSS 里找不到 .table-full-panel")
	}
	if !strings.Contains(panel, "max-height:88dvh") {
		t.Error(".table-full-panel 的 max-height 不是 88dvh：vh 会在地址栏收起时把 dvh 的结果顶回去")
	}
	if strings.Contains(panel, "88vh") {
		t.Error(".table-full-panel 仍然写着 88vh")
	}

	// 遮罩：全站一律基于 --foreground，夜间提亮而不是压暗。
	layer, ok := cssRuleBody(blogCSS, ".table-full-layer")
	if !ok {
		t.Fatal("blogCSS 里找不到 .table-full-layer")
	}
	if !strings.Contains(layer, "color-mix(in srgb,var(--foreground) 38%,transparent)") {
		t.Error(".table-full-layer 的遮罩不是基于 var(--foreground)：硬编码黑色在深色页面上等于没有遮罩")
	}
	if strings.Contains(layer, "#141310") {
		t.Error(".table-full-layer 仍然硬编码 #141310")
	}

	// 已读的四级标题：.92 与 .6 叠乘后是 .552，淡到几乎看不见。
	if !strings.Contains(blogCSS, ".toc a.readed.toc-h4{opacity:.75}") {
		t.Error("缺少 .toc a.readed.toc-h4{opacity:.75}：已读的 h4 会淡到接近不可见")
	}

	// 减少动效的收尾总闸。
	for _, want := range []string{
		".post-crumbs a,.nav-search-btn,",
		".table-full{transition:none;animation:none}",
	} {
		if !strings.Contains(blogCSS, want) {
			t.Errorf("prefers-reduced-motion 收尾总闸缺少 %q", want)
		}
	}
}

// TestBlogInlineScriptsCompile guards the failure that shipped in Stage 2: removing the old table
// block from blogPostEnhanceJS left its outer IIFE unclosed, and every article page threw
// "Uncaught SyntaxError: Unexpected end of input" at </script>. A string that merely looks like
// JavaScript passes any substring check; only a parser catches an unclosed function expression.
//
// The test compiles each embedded script with node when it is available (it is on the dev and CI
// hosts), and falls back to a bracket-balance check when it is not — so the guard still runs in a
// bare environment.
//
// TestBlogInlineScriptsCompile 守住 Stage 2 上线的那次故障：从 blogPostEnhanceJS 拆走旧宽表代码时，
// 外层 IIFE 的闭合漏掉了，于是每篇文章页都在 </script> 处抛出
// "Uncaught SyntaxError: Unexpected end of input"。只是「看起来像 JS」的字符串能通过任何子串检查；
// 只有解析器能抓到未闭合的函数表达式。
//
// 测试在 node 可用时用它编译每段内嵌脚本（开发机与 CI 上都有），不可用时退回括号配平检查——
// 因此在裸环境里这条守卫仍然生效。
func TestBlogInlineScriptsCompile(t *testing.T) {
	scripts := []struct {
		name string
		src  string
	}{
		{"blogThemeScript", blogThemeScript},
		{"blogPostEnhanceJS", blogPostEnhanceJS},
		{"blogTableEnhanceJS", blogTableEnhanceJS},
		{"blogImageLoaderJS", blogImageLoaderJS},
		{"blogDockAwayJS", blogDockAwayJS},
		{"blogReadProgJS", blogReadProgJS},
		{"blogAudioScript", blogAudioScript},
	}

	node, nodeErr := exec.LookPath("node")
	for _, sc := range scripts {
		if strings.TrimSpace(sc.src) == "" {
			t.Errorf("%s is empty", sc.name)
			continue
		}
		if nodeErr == nil {
			// `node --check` reads a file; -e runs it. new Function(src) compiles without running,
			// which is exactly what a syntax check needs — no DOM, no side effects.
			// `node --check` 读文件；-e 直接执行。new Function(src) 只编译不运行，正是语法检查需要的
			// ——不需要 DOM，也没有副作用。
			cmd := exec.Command(node, "-e", "new Function(require('fs').readFileSync(0,'utf8'))")
			cmd.Stdin = strings.NewReader(sc.src)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s does not compile as JavaScript: %v\n%s", sc.name, err, out)
			}
			continue
		}
		if !jsBracesBalanced(sc.src) {
			t.Errorf("%s has unbalanced braces/parens (and node is unavailable for a full parse)", sc.name)
		}
	}
}

// jsBracesBalanced is the node-less fallback: it counts (), {} and [] outside strings, comments
// and regex literals. It is deliberately simple — it only has to catch an unclosed IIFE, which is
// a depth that never returns to zero.
//
// jsBracesBalanced 是无 node 时的兜底：统计字符串、注释与正则字面量之外的 ()、{}、[]。
// 它刻意简单——只需要抓到未闭合的 IIFE，也就是一个再没回到零的深度。
func jsBracesBalanced(src string) bool {
	var stack []byte
	match := func(open byte) byte {
		switch open {
		case '(':
			return ')'
		case '{':
			return '}'
		case '[':
			return ']'
		}
		return 0
	}
	inStr := byte(0)
	inLineComment, inBlockComment := false, false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if inLineComment {
			if c == '\n' {
				inLineComment = false
			}
			continue
		}
		if inBlockComment {
			if c == '*' && i+1 < len(src) && src[i+1] == '/' {
				inBlockComment = false
				i++
			}
			continue
		}
		if inStr != 0 {
			if c == '\\' {
				i++
				continue
			}
			if c == inStr {
				inStr = 0
			}
			continue
		}
		if c == '/' && i+1 < len(src) {
			if src[i+1] == '/' {
				inLineComment = true
				i++
				continue
			}
			if src[i+1] == '*' {
				inBlockComment = true
				i++
				continue
			}
		}
		if c == '\'' || c == '"' || c == '`' {
			inStr = c
			continue
		}
		switch c {
		case '(', '{', '[':
			stack = append(stack, match(c))
		case ')', '}', ']':
			if len(stack) == 0 || stack[len(stack)-1] != c {
				return false
			}
			stack = stack[:len(stack)-1]
		}
	}
	return len(stack) == 0 && inStr == 0 && !inBlockComment
}

package routers

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/haierkeys/fast-note-sync-service/internal/dto"
)

// TestBlogLinkPreviewJSContracts pins the four behaviours the script is responsible for, because
// each of them fails silently in a browser and none of them is caught by a Go compile.
//
// The assertions are on substrings rather than on a parsed script: the point is not to test
// JavaScript, it is to make a future edit that removes one of these behaviours fail here instead of
// on a phone.
//
// TestBlogLinkPreviewJSContracts 钉住脚本负责的四项行为，因为每一项在浏览器里都是静默失败，
// 而 Go 编译一个都抓不到。
//
// 断言针对子串而不是解析脚本：目的不是测试 JavaScript，而是让日后删掉其中某项行为的修改
// 在这里失败，而不是在手机上失败。
func TestBlogLinkPreviewJSContracts(t *testing.T) {
	cases := []struct{ name, want, why string }{
		{
			name: "mobile override style",
			want: "fns-lpreview-enh",
			why:  "样式必须由脚本自己注入，否则 ≤860px 下 blog_theme.go 的 .lpreview{display:none} 会盖掉底部预览卡",
		},
		{
			name: "mobile breakpoint",
			want: "@media (max-width:860px){.lpreview.lpsheet{display:block}}",
			why:  "手机端必须显式覆盖主题里的 display:none，否则预览卡永远不会出现",
		},
		{
			name: "bottom sheet role",
			want: `setAttribute('role', 'dialog')`,
			why:  "底部预览卡是对话框，读屏软件需要这个角色",
		},
		{
			name: "safe area",
			want: "env(safe-area-inset-bottom)",
			why:  "底部预览卡与回溯胶囊都必须让开 iPhone 的 Home 指示条",
		},
		{
			name: "touch target",
			want: "min-height:44px",
			why:  "跳转与关闭按钮的热区必须 ≥44px",
		},
		{
			name: "exact key first",
			want: "data[t.bare + '#' + t.decoded]",
			why:  "精确的 slug#anchor 键必须优先，否则小节预览永远用不上",
		},
		{
			name: "bare slug fallback",
			want: "return data[t.bare] || null;",
			why:  "精确键未命中时必须回退到裸 slug，否则没有小节信息的链接会完全没有卡片",
		},
		{
			name: "trail key",
			want: "fns_link_trail_v1",
			why:  "跨篇回溯栈的键是契约的一部分，改名会让旧标签页的回溯失效",
		},
		{
			name: "restore key",
			want: "fns_restore_scroll_v1",
			why:  "滚动恢复记录的键同样是契约",
		},
		{
			name: "trail depth",
			want: "TRAIL_MAX = 5",
			why:  "栈深最多五层，否则来回跳几次就会攒出一串无用记录",
		},
		{
			name: "trail expiry",
			want: "TRAIL_TTL = 30 * 60 * 1000",
			why:  "超过三十分钟的记录必须过期，否则第二天打开页面会看到昨晚的返回提示",
		},
		{
			name: "scroll restore",
			want: "window.scrollTo(0, y)",
			why:  "返回原处必须真的恢复滚动位置，否则胶囊只是把人送回文章顶部",
		},
		{
			name: "escape closes",
			want: "ev.key === 'Escape'",
			why:  "Esc 必须能收起预览卡，否则键盘用户会被困住",
		},
		{
			name: "body only",
			want: "a.closest('.post-body')",
			why:  "只拦截正文，否则点侧栏与分页器也会弹预览卡",
		},
		{
			name: "second tap navigates",
			want: "if (sheetAnchor === a) { ev.preventDefault(); navigate(a); return; }",
			why:  "再次轻点同一条链接必须直接跳转（同标签、带回溯记录），否则读者要点两次才走得掉",
		},
		{
			name: "desktop untouched",
			want: "if (MOBILE.matches || COARSE.matches) { return; }",
			why:  "桌面悬停卡片不能被手机逻辑接管",
		},
		{
			name: "sheet breakpoint is the stylesheet's own",
			want: "window.matchMedia('(max-width: 860px)')",
			why:  "底部抽屉的触发条件必须与 CSS 的 @media (max-width:860px) 用同一个查询；(min-width:861px) 取反在 860.5px 的小数视口下与它不等价",
		},
		{
			name: "coarse pointer opens the sheet",
			want: "window.matchMedia('(pointer: coarse)')",
			why:  "触屏笔记本（hover:hover + pointer:coarse）第一次轻点也必须先预览而不是直接跳走",
		},
		{
			name: "sheet trigger matches the breakpoint",
			want: "var touch = MOBILE.matches || COARSE.matches;",
			why:  "拦截点击的判断与样式表断点必须同源，否则会出现「卡片被样式表隐藏、点击却被拦下」的死点",
		},
	}
	for _, c := range cases {
		if !strings.Contains(blogLinkPreviewJS, c.want) {
			t.Errorf("预览脚本缺少「%s」：找不到 %q\n  原因：%s", c.name, c.want, c.why)
		}
	}
}

// TestBlogLinkHrefRegexCapturesFragment: the island is keyed by `slug#anchor`, so the href scan has
// to keep the fragment. Dropping it here would make every deep link resolve to the article card and
// the section preview impossible to build without a second pass over the body.
//
// TestBlogLinkHrefRegexCapturesFragment：数据岛按 `slug#anchor` 索引，因此 href 扫描必须保留片段。
// 在这里丢掉它会让每条深链接都解析到文章卡片，而小节预览必须再扫一遍正文才能建出来。
func TestBlogLinkHrefRegexCapturesFragment(t *testing.T) {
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
	for i, w := range want {
		if ms[i][1] != w {
			t.Errorf("第 %d 条 = %q，期望 %q", i+1, ms[i][1], w)
		}
	}
}

// TestLinkPreviewJSONFromEmitsObjectWhenEmpty: the island must exist even on an article that links
// nowhere, because the same script carries the back-trail capsule and the mobile sheet.
//
// An empty island would make the template skip the whole script — the template guards on the
// island being non-empty — and an article with no outlinks would lose the way back.
//
// TestLinkPreviewJSONFromEmitsObjectWhenEmpty：即使一篇文章没有任何外链，数据岛也必须存在，
// 因为同一个脚本还承载回溯胶囊与手机端预览卡。
//
// 空岛会让模板整段跳过脚本——模板以岛非空为守卫——而一篇没有外链的文章就会丢掉回去的路。
func TestLinkPreviewJSONFromEmitsObjectWhenEmpty(t *testing.T) {
	for name, in := range map[string]map[string]*dto.BlogPreviewDTO{
		"nil":   nil,
		"empty": {},
	} {
		got := string(linkPreviewJSONFrom(in))
		if got != "{}" {
			t.Errorf("%s: 岛 = %q，期望 {}", name, got)
		}
		if !json.Valid([]byte(got)) {
			t.Errorf("%s: 岛不是合法 JSON: %q", name, got)
		}
	}
}

// TestLinkPreviewJSONFromCarriesSectionFields: the section-level fields have to survive
// serialisation, since the client reads them by name.
//
// TestLinkPreviewJSONFromCarriesSectionFields：小节级字段必须挺过序列化，因为客户端是按名字读它们的。
func TestLinkPreviewJSONFromCarriesSectionFields(t *testing.T) {
	in := map[string]*dto.BlogPreviewDTO{
		"1.94-690a504f02#病因": {
			Slug:    "1.94-690a504f02",
			Title:   "修复笔记",
			Path:    "（1）杏海无岸/修复笔记.md",
			Vault:   "口腔",
			Section: "杏海无岸 · 修复笔记",
			Heading: "病因",
			Excerpt: "龋病是主要原因。",
			Anchor:  "病因",
		},
	}
	raw := string(linkPreviewJSONFrom(in))
	var back map[string]struct {
		Section string `json:"section"`
		Heading string `json:"heading"`
		Excerpt string `json:"excerpt"`
		Anchor  string `json:"anchor"`
	}
	if err := json.Unmarshal([]byte(raw), &back); err != nil {
		t.Fatalf("岛不是合法 JSON: %v\n%s", err, raw)
	}
	got, ok := back["1.94-690a504f02#病因"]
	if !ok {
		t.Fatalf("岛里没有锚点键: %s", raw)
	}
	if got.Section != "杏海无岸 · 修复笔记" || got.Heading != "病因" ||
		got.Excerpt != "龋病是主要原因。" || got.Anchor != "病因" {
		t.Errorf("小节字段在序列化中丢失: %+v", got)
	}
}

// TestBlogLinkPreviewSheetMatchesThemeLanguage pins the bottom sheet to the theme's own sheet
// language, and the trail capsule away from the dock.
//
// Two of these are P0. The scrim was hard-coded `#0000003d`, which on a #1a1a1a page is
// indistinguishable from no scrim at all — the preview card looked pasted onto the article it was
// covering. And the trail capsule sat at the same bottom offset as the five-key dock, centred the
// same way, with a higher z-index: on a phone it covered the middle two keys (漫游, 问道), and the
// reader could not see that anything was underneath.
//
// The rest is the "same gesture, two speeds" problem: a card rising from the bottom at .24s with a
// 1rem radius and a 35% black shadow reads as a different kind of object than every other bottom
// sheet on the site (.42s, 1.35rem, 20% black).
//
// TestBlogLinkPreviewSheetMatchesThemeLanguage 把底部预览卡钉在主题自己的 sheet 语言上，
// 并把回溯胶囊从胶囊（dock）的位置上挪开。
//
// 其中两条是 P0。遮罩硬编码 `#0000003d`，在 #1a1a1a 页面上与「没有遮罩」无法区分——
// 预览卡看起来是贴在被它盖住的正文上的。而回溯胶囊与底部五点胶囊同一个 bottom 偏移、
// 同样水平居中、z-index 更高：手机上它盖住中间两格（漫游、问道），读者也看不到下面还有东西。
//
// 其余是「同一个手势两种速度」：一张从底部升起、.24s、1rem 圆角、35% 黑阴影的卡片，
// 读起来与全站其它底部面板（.42s、1.35rem、20% 黑）是两种东西。
func TestBlogLinkPreviewSheetMatchesThemeLanguage(t *testing.T) {
	cases := []struct{ name, want, why string }{
		{
			name: "sheet radius",
			want: "border-radius:1.35rem 1.35rem 0 0",
			why:  "全站底部抽屉（.aside / .rail / .graph-panel 移动端）都是 1.35rem，1rem 比它们方 5.6px",
		},
		{
			name: "sheet timing",
			want: "transition:transform .42s cubic-bezier(.22,1,.36,1)",
			why:  ".42s 是权威值；.24s 快 43%，同一个手势用两种速度会被读成「这张卡是别的东西」",
		},
		{
			name: "sheet shadow",
			want: "box-shadow:0 -16px 48px rgba(0,0,0,.2)",
			why:  "主题的底部抽屉是 20% 黑；35% 在亮色下明显更重",
		},
		{
			name: "button radius",
			want: "border-radius:.5rem;border:1px solid var(--border)",
			why:  "同一「操作按钮」语义应择一：.errbtn / .table-full 都是 .5rem",
		},
		{
			name: "scrim is a token",
			want: "background:color-mix(in srgb,var(--foreground) 26%,transparent)",
			why:  "全站遮罩一律基于 --foreground：亮色下压暗、暗色下提亮。硬编码黑色在夜间等于没有遮罩",
		},
		{
			name: "trail clears the dock",
			want: ".lptrail{bottom:calc(5.2rem + env(safe-area-inset-bottom,0px))}",
			why:  "手机端回溯胶囊原本与底部五点胶囊完全重叠，而它 z-index 更高，中间两格点不到；4.6rem 只留 1.5px 间隙，5.2rem 才是 ~11px 的呼吸间距",
		},
		{
			name: "trail follows the dock down",
			want: "body.dock-hidden .lptrail{bottom:calc(1.05rem + env(safe-area-inset-bottom,0px))}",
			why:  "胶囊自己下滚让位时，回溯胶囊跟着落到它原来的位置，两者永远不同时占同一块像素",
		},
	}
	for _, c := range cases {
		if !strings.Contains(blogLinkPreviewJS, c.want) {
			t.Errorf("预览样式缺少「%s」：找不到 %q\n  原因：%s", c.name, c.want, c.why)
		}
	}

	// 硬编码黑遮罩必须彻底消失，而不是「新规则写在旧规则后面」。
	if strings.Contains(blogLinkPreviewJS, "#0000003d") {
		t.Error("预览脚本仍然硬编码 #0000003d：深色页面上它等于没有遮罩")
	}
	// 关闭延时必须与过渡时长一致，否则卡片会在升到一半时被 display:none 掐掉。
	if strings.Contains(blogLinkPreviewJS, "setTimeout(done, 240)") {
		t.Error("关闭延时仍是 240ms，而过渡已是 420ms：卡片会在升到一半时消失")
	}
	if !strings.Contains(blogLinkPreviewJS, "setTimeout(done, 420)") {
		t.Error("关闭延时不等于过渡时长 420ms")
	}
	// 新增的 bottom 过渡也要进减少动效的降级块。
	if !strings.Contains(blogLinkPreviewJS, ".lpsheet-scrim,.lptrail{transition:none}") {
		t.Error(".lptrail 的 bottom 过渡没有进 prefers-reduced-motion 降级块")
	}
}

// TestBlogLinkPreviewKeepsInternalLinksInThisTab is the regression guard for the bug a real browser
// found in production: every in-body wikilink opened a new tab, so the mobile sheet never appeared
// and the target page never showed 「↩ 返回原处」.
//
// Two independent causes are pinned here, because either one alone brings the bug back:
//
//  1. The old `a.target !== ''` early return. A server-stamped target="_blank" made the handler
//     stand down, and the browser opened a tab whose trail stack was empty.
//  2. The listener phase. The transition script is injected from <head> and registers its own
//     document click listener first; it opens in-body links in a new tab and calls preventDefault.
//     A bubble-phase listener here only ever saw an event that was already spoken for, so the
//     routing has to run in the capture phase.
//
// TestBlogLinkPreviewKeepsInternalLinksInThisTab 是真实浏览器在生产里抓到的 bug 的防复发守卫：
// 正文里每条双链都开新标签，于是手机端预览卡从不出现，目标页也从不显示「↩ 返回原处」。
//
// 这里钉住两个彼此独立的原因，任意一个回来 bug 就回来：
//
//  1. 旧的 `a.target !== ''` 提前返回。服务端盖上的 target="_blank" 会让处理器让位，
//     浏览器于是开出一个回溯栈为空的新标签。
//  2. 监听阶段。<head> 里注入的转场脚本先注册了自己的 document 点击监听；它把正文链接开进
//     新标签并调用 preventDefault，于是这里的冒泡监听只能看到一个已被认领的事件——
//     所以路由必须跑在捕获阶段。
func TestBlogLinkPreviewKeepsInternalLinksInThisTab(t *testing.T) {
	js := blogLinkPreviewJS

	// Cause 1: the attribute must not be able to switch the handler off.
	//
	// 原因一：这个属性不能再把处理器关掉。
	if strings.Contains(js, "a.target && a.target !==") {
		t.Error("点击处理仍然因 a.target 提前 return：带 target=\"_blank\" 的站内双链会绕过预览卡与回溯栈")
	}

	// Cause 2: capture phase. Slice the routing block so another listener's `true` cannot satisfy
	// this by accident.
	//
	// 原因二：捕获阶段。切出路由那一段，免得别的监听器的 `true` 蒙混过关。
	at := strings.Index(js, "// ── click routing")
	if at < 0 {
		t.Fatal("预览脚本里找不到 click routing 段")
	}
	block := js[at:]
	end := strings.Index(block, "}, true);")
	if end < 0 {
		t.Fatal("click routing 不是捕获阶段（找不到 `}, true);`）：<head> 的转场脚本会先抢走正文链接")
	}
	block = block[:end]

	for _, c := range []struct{ name, want, why string }{
		{
			name: "modifier keys still open a new tab",
			want: "ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey",
			why:  "Cmd/Ctrl+Click 与中键必须仍然能原生开新标签，那是读者主动要新标签的唯一方式",
		},
		{
			name: "desktop stays in this tab",
			want: "ev.preventDefault();\n      navigate(a);",
			why:  "桌面端普通左键必须在当前标签页跳转并先写回溯记录；交给浏览器就会让 target=\"_blank\" 再开一个空栈新标签",
		},
		{
			name: "mobile first tap opens the sheet",
			want: "ev.preventDefault();\n    openSheet(a, item, t);",
			why:  "手机端首次轻点必须先弹底部预览卡，带 target=\"_blank\" 也一样",
		},
		{
			name: "mobile second tap navigates",
			want: "if (sheetAnchor === a) { ev.preventDefault(); navigate(a); return; }",
			why:  "第二次轻点必须同标签跳转并带回溯记录",
		},
		{
			name: "body only",
			want: "if (!a.closest('.post-body')) { return; }",
			why:  "只拦截正文，侧栏、顶栏与分页器照旧直接导航",
		},
	} {
		if !strings.Contains(block, c.want) {
			t.Errorf("点击路由缺少「%s」：找不到 %q\n  原因：%s", c.name, c.want, c.why)
		}
	}

	// The sheet's own button is the other way into the article, and it carries the same obligation:
	// same tab, trail written first.
	//
	// 预览卡自己的按钮是进入文章的另一条路，义务相同：同一标签，先写回溯记录。
	goAt := strings.Index(js, "sheet.querySelector('.lpsheet-go').addEventListener")
	if goAt < 0 {
		t.Fatal("预览脚本里找不到 .lpsheet-go 的点击处理")
	}
	goBlock := js[goAt:]
	if i := strings.Index(goBlock, "\n    });"); i >= 0 {
		goBlock = goBlock[:i]
	}
	if !strings.Contains(goBlock, "ev.preventDefault();") {
		t.Error(".lpsheet-go 没有 preventDefault：转场脚本会把它开进一个回溯栈为空的新标签")
	}
	if !strings.Contains(goBlock, "navigate(a);") {
		t.Error(".lpsheet-go 没有走 navigate()：同标签跳转与回溯记录都丢了")
	}

	// navigate() is the single place that writes the trail, and it must write before it moves —
	// a navigation that starts first can reach the target page with nothing in sessionStorage.
	//
	// navigate() 是写回溯记录的唯一位置，必须先写再移动——先开始的导航会让目标页读到一个空的
	// sessionStorage。
	navAt := strings.Index(js, "function navigate(a) {")
	if navAt < 0 {
		t.Fatal("预览脚本里找不到 navigate()")
	}
	navBlock := js[navAt:]
	if i := strings.Index(navBlock, "\n  }"); i >= 0 {
		navBlock = navBlock[:i]
	}
	rememberAt := strings.Index(navBlock, "remember();")
	hrefAt := strings.Index(navBlock, "window.location.href = a.href;")
	if rememberAt < 0 || hrefAt < 0 || rememberAt > hrefAt {
		t.Error("navigate() 没有先 remember() 再 window.location.href = a.href：目标页收不到回溯栈")
	}
	if strings.Contains(js, "window.open(") {
		t.Error("预览脚本出现了 window.open：站内双链必须同标签跳转")
	}
}

// TestBlogLinkPreviewSheetCarriesEveryBlockItFills is the guard for a production TypeError the
// browser found the moment the capture-phase fix let the sheet open: buildSheet()'s innerHTML
// omitted .lpreview-path, fill() queried it, got null, and assigned to its textContent —
// "Cannot set properties of null" — so the bottom sheet never appeared at all.
//
// The real invariant is not "the string contains lpreview-path", it is "the sheet carries every
// block the card carries". The two fragments are separate string literals, so a class added to one
// and forgotten in the other is invisible until a phone taps a link. That is what this compares.
//
// TestBlogLinkPreviewSheetCarriesEveryBlockItFills 是生产里那个 TypeError 的守卫——捕获阶段修好、
// 预览卡终于有机会弹出时，浏览器当场就撞上了它：buildSheet() 的 innerHTML 漏了 .lpreview-path，
// fill() 查到 null 再给它赋 textContent——"Cannot set properties of null"——底部预览卡于是
// 根本弹不出来。
//
// 真正的不变量不是「字符串里有 lpreview-path」，而是「卡片有的每一块，预览卡都有」。两段 HTML 是
// 各自独立的字符串字面量，一处加了、另一处忘了，在手机上轻点一条链接之前完全看不出来。
// 这条测试比较的就是这个。
func TestBlogLinkPreviewSheetCarriesEveryBlockItFills(t *testing.T) {
	js := blogLinkPreviewJS

	// Collect the lpreview-* blocks each builder writes into its innerHTML.
	//
	// 收集两个构建函数各自写进 innerHTML 的 lpreview-* 块。
	blocks := func(fn string) map[string]bool {
		at := strings.Index(js, "function "+fn+"(")
		if at < 0 {
			t.Fatalf("预览脚本里找不到 %s()", fn)
		}
		seg := js[at:]
		if i := strings.Index(seg, "\n  }\n"); i >= 0 {
			seg = seg[:i]
		}
		out := map[string]bool{}
		for _, m := range regexp.MustCompile(`class="(lpreview-[a-z-]+)"`).FindAllStringSubmatch(seg, -1) {
			out[m[1]] = true
		}
		return out
	}

	card := blocks("build")
	sheet := blocks("buildSheet")
	if len(card) == 0 {
		t.Fatal("桌面卡片的 HTML 里没有 lpreview-* 块，测试已失去意义")
	}
	for name := range card {
		if !sheet[name] {
			t.Errorf("底部预览卡的 HTML 缺少 %q：fill() 会写入它，查询返回 null 就抛 TypeError，卡片弹不出来", name)
		}
	}
	if !sheet["lpreview-path"] {
		t.Error("底部预览卡缺少 .lpreview-path：fill() 的 metaEl 会是 null")
	}

	// Every lookup in fill() must be guarded. The divergence above is exactly how the unguarded
	// version shipped; these assertions keep the next fragment change from becoming a second
	// TypeError.
	//
	// fill() 里每次查询都必须带守卫。上面那处分歧正是无守卫版本上线的方式；这几条断言让下一次
	// 片段改动不会变成第二个 TypeError。
	for _, want := range []string{
		"if (!el) { return; }",
		"if (secEl) { secEl.textContent = sec; secEl.hidden = !sec; }",
		"if (titleEl) { titleEl.textContent = title; }",
		"if (exEl) { exEl.textContent = ex; exEl.hidden = !ex; }",
		"if (metaEl) { metaEl.textContent = ex ? '' : meta; metaEl.hidden = !!ex; }",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("fill() 缺少空值守卫：找不到 %q", want)
		}
	}

	// A target with no island entry still gets a label: the link's own text, then 站内文章.
	//
	// 数据岛里没有条目的目标仍然要有标题：先是链接自身的文字，再退到「站内文章」。
	if !strings.Contains(js, "|| '站内文章'") {
		t.Error("标题没有兜底：数据岛没有条目时预览卡会是一片空白")
	}
	if !strings.Contains(js, "anchor.textContent.trim()") {
		t.Error("标题没有回退到链接自身的文字：无条目时卡片只剩「站内文章」")
	}
}

package routers

import (
	"encoding/json"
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
			want: "if (sheetAnchor === a) { navigate(a); return; }",
			why:  "再次轻点同一条链接必须直接跳转，否则读者要点两次才走得掉",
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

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
			want: "if (!DESKTOP.matches || COARSE.matches) { return; }",
			why:  "桌面悬停卡片不能被手机逻辑接管",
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

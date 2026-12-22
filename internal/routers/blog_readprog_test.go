package routers

import (
	"strings"
	"testing"
)

// TestReadProgAndBackToTop pins the owner's 2026-12-14 decision, which replaced the 2026-12-05 one:
// the reading-progress ring and the bottom-right circle are gone, and the only back-to-top control
// is one semi-transparent frosted arrow at the TOP CENTRE of the viewport, on phone and desktop
// alike. The ring sat directly above the capsule and covered the last line of the text being read;
// "how much is left" was worth less to the reader than "take me back".
//
// What is asserted here is the wiring that makes that possible:
//
//  1. the capsule's fns:dock-away signal is still the one place that decides "away", and the button
//     follows it;
//  2. the button appears past the first screenful (y > 260) and hides again at the top;
//  3. the position is the top centre on both sides: .55rem below the safe area on a phone, 4.85rem
//     (just under the sticky .topbar) on a desktop;
//  4. while the button is on, "away" may only dim it — never hide it, never disable its clicks,
//     never move it. The earlier build had opacity:0 + pointer-events:none + translateY(-12px)
//     there, and the live QA run found the arrow both invisible and unclickable after scrolling
//     down, with -12px having pushed it up into the top bar.
//
// TestReadProgAndBackToTop 锁住站主 2026-12-14 的决定，它取代了 2026-12-05 那一版：
// 阅读进度环与右下角圆钮都已撤掉，唯一的回顶控件是一枚停在视口顶部正中央的半透明磨砂箭头，
// 手机与电脑一致。那枚环就排在胶囊正上方，压着正在读的最后一行字；
// 而「还剩多少」对读者远不如「把我送回去」有用。
//
// 这里断言的是让这件事成立的接线：
//
//  1. 「让位」仍由胶囊派发的 fns:dock-away 一处决定，按钮只跟随；
//  2. 按钮在滑过首屏之后出现（y > 260），回到顶部再隐去；
//  3. 两端位置都是顶部正中：手机在安全区下方 .55rem，电脑在吸顶 .topbar 正下方 4.85rem；
//  4. 按钮处于 is-on 时，「让位」只允许降不透明度——不隐藏、不禁用点击、不上移。
//     早先那版在这里写了 opacity:0 + pointer-events:none + translateY(-12px)，
//     线上 QA 实测下滑之后箭头既隐身又点不到，而 -12px 还把它推进了顶栏里。
func TestReadProgAndBackToTop(t *testing.T) {
	// The shared signal: the capsule dispatches it, the button listens for it.
	if !strings.Contains(blogDockAwayJS, "fns:dock-away") {
		t.Error("胶囊没有派发 fns:dock-away：回顶按钮无从跟随")
	}
	if !strings.Contains(blogReadProgJS, "fns:dock-away") {
		t.Error("回顶按钮没有订阅 fns:dock-away：它会与胶囊各自判断方向")
	}
	// The button itself: one element, three states, all driven from this file.
	for _, want := range []string{
		"document.getElementById('fns-top')",
		"classList.toggle('is-on'",
		"classList.toggle('is-away'",
		"y > 260 && span > 0",
		"prefers-reduced-motion",
	} {
		if !strings.Contains(blogReadProgJS, want) {
			t.Errorf("blogReadProgJS 缺少 %q", want)
		}
	}
	// The ring is gone from the script as well as from the template: a reference left behind is a
	// control that silently does nothing.
	//
	// 环从脚本里也一起撤掉：模板删了、脚本还引用着，等于一个静默失效的控件。
	for _, gone := range []string{"fns-prog", "rp-bar", "is-woken"} {
		if strings.Contains(blogReadProgJS, gone) {
			t.Errorf("blogReadProgJS 仍引用已撤掉的进度环：%q", gone)
		}
	}

	// The stylesheet: top centre, frosted, and the two breakpoint positions.
	css := blogCSS
	for _, want := range []string{
		".to-top{\n  display:inline-flex;\n  position:fixed;left:50%;top:calc(.55rem + env(safe-area-inset-top,0px));z-index:62;",
		"background:color-mix(in srgb,var(--card) 58%,transparent)",
		"backdrop-filter:blur(14px) saturate(1.4)",
		"transform:translate(-50%,-8px) scale(.92)",
		".to-top.is-on{opacity:.78;pointer-events:auto;transform:translate(-50%,0) scale(1)}",
		// 让位只降不透明度：位置、尺寸与可点击性全不变。
		".to-top.is-on.is-away{opacity:.52;pointer-events:auto;transform:translate(-50%,0) scale(1)}",
		".to-top:hover,.to-top:focus-visible,\n.to-top.is-on.is-away:hover,.to-top.is-on.is-away:focus-visible{opacity:1;color:var(--foreground)}",
		// 40px is under the 44px touch floor; the hot area is grown by 4px on each side.
		".to-top::after{content:\"\";position:absolute;inset:-4px;border-radius:50%}",
		"@media (min-width:861px){\n  .to-top{top:4.85rem}",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("样式表缺少 %q", want)
		}
	}
	// The old controls must not come back: the ring covered the last line, and a bottom-right
	// circle next to the capsule is the same defect one step later.
	//
	// 旧控件不许回来：环压着最后一行，而胶囊旁边的右下角圆钮是同一个缺陷的下一步。
	for _, gone := range []string{".read-prog", "readProgWake", "fns-prog"} {
		if strings.Contains(css, gone) {
			t.Errorf("样式表仍带着已撤掉的旧控件：%q", gone)
		}
	}
	// No rgba() and no --line anywhere in the new block: hex-with-alpha is this file's standard,
	// and --line does not exist in the three-track palette.
	//
	// 新规则里不许出现 rgba() 与 --line：带透明度的十六进制是本文件的既有标准，
	// 而 --line 在三轨色板里根本不存在。
	if i := strings.Index(css, "/* 回顶按钮：顶部正中央"); i >= 0 {
		block := css[i:]
		if j := strings.Index(block, "@keyframes dockWake"); j > 0 {
			block = block[:j]
		}
		for _, bad := range []string{"rgba(", "--line"} {
			if strings.Contains(block, bad) {
				t.Errorf("回顶按钮的样式里出现了 %q", bad)
			}
		}
	} else {
		t.Error("样式表里找不到回顶按钮的注释块")
	}
	// The reverse assertion, and the reason this test exists at all: while the button is on, "away"
	// must not be able to hide it or swallow its clicks. The live QA run of the earlier build found
	// exactly that — the arrow went fully transparent and unclickable after scrolling down, and its
	// -12px offset had pushed it up into the top bar.
	//
	// 反向断言，也正是这个测试存在的理由：按钮处于 is-on 时，「让位」不能把它藏起来、
	// 也不能吞掉它的点击。早先那版的线上 QA 实测正是如此——下滑之后箭头全透明且点不到，
	// 而它的 -12px 偏移还把它推进了顶栏里。
	for _, gone := range []string{
		".to-top.is-away{opacity:0",
		".to-top.is-on.is-away{opacity:0",
		".to-top.is-on.is-away{opacity:0;pointer-events:none",
		"translate(-50%,-12px) scale(.9)",
	} {
		if strings.Contains(css, gone) {
			t.Errorf("让位态又把按钮藏起来或禁用了：%q", gone)
		}
	}
	// And the desktop offset has to clear the measured 64.888px .topbar: 4.15rem (66.4px) left
	// 1.5px and read as "stuck to the bar".
	//
	// 桌面偏移必须让开实测 64.888px 的 .topbar：4.15rem（66.4px）只剩 1.5px，看起来就是贴着顶栏。
	if strings.Contains(css, ".to-top{top:4.15rem}") {
		t.Error("桌面回顶按钮仍停在 4.15rem：实测顶栏 64.888px，间距只剩 1.5px")
	}

	// And every reading template that renders the button also runs the shared script.
	// html/template rewrites an action on first Execute, so match the action name rather than the
	// full "{{readprogjs}}".
	//
	// 每个渲染回顶按钮的阅读模板也要运行共用脚本。html/template 首次执行时会改写动作，
	// 因此匹配动作名而不是完整的 "{{readprogjs}}"。
	post := blogPostTmpl.Tree.Root.String()
	if !strings.Contains(post, "readprogjs") {
		t.Error("文章模板没有注入 readprogjs：回顶按钮不会动")
	}
	if !strings.Contains(post, "fns-top") {
		t.Error("文章模板没有渲染回顶按钮 #fns-top")
	}
	if strings.Contains(post, "fns-prog") {
		t.Error("文章模板仍在渲染已撤掉的进度环 #fns-prog")
	}

	// The page-note template renders the same button and runs the same script: a long page note
	// needs the same way back, and a second copy of the behaviour is how the two drift apart.
	//
	// 页面笔记模板渲染同一枚按钮、运行同一份脚本：长页面笔记同样需要回去的路，
	// 而第二份行为副本正是两者开始漂移的地方。
	page := blogPageTmpl.Tree.Root.String()
	if !strings.Contains(page, "readprogjs") {
		t.Error("页面笔记模板没有注入 readprogjs：回顶按钮不会动")
	}
	if !strings.Contains(page, "fns-top") {
		t.Error("页面笔记模板没有渲染回顶按钮 #fns-top")
	}
}

// TestScriptConstantsAreRawStringSafe guards the trap that broke the build on 2026-12-05: a single
// backtick anywhere inside one of these Go raw strings ends it early, and the next line of JavaScript
// becomes a Go declaration ("unexpected name ... after top level declaration").
//
// The comment in the previous version said `hasDock`, with backticks, inside a raw string.
//
// TestScriptConstantsAreRawStringSafe 守住 2026-12-05 弄坏构建的那个坑：
// 这些 Go 原始字符串里出现任何一个反引号都会提前结束它，
// 下一行 JavaScript 就成了 Go 声明（报错原文 "unexpected name ... after top level declaration"）。
// 上一版的注释里写了带反引号的 `hasDock`。
func TestScriptConstantsAreRawStringSafe(t *testing.T) {
	for name, src := range map[string]string{
		"blogDockAwayJS":  blogDockAwayJS,
		"blogReadProgJS":  blogReadProgJS,
		"blogNavDockJS":   blogNavDockJS(),
		"blogDockJS":      blogDockJS(),
		"blogWarpScript":  blogWarpScript,
		"blogThemeScript": blogThemeScript,
	} {
		if i := strings.IndexByte(src, '`'); i >= 0 {
			lo := i - 50
			if lo < 0 {
				lo = 0
			}
			hi := i + 50
			if hi > len(src) {
				hi = len(src)
			}
			t.Fatalf("%s 第 %d 字节出现反引号，Go 原始字符串会被截断：%q", name, i, src[lo:hi])
		}
	}
}

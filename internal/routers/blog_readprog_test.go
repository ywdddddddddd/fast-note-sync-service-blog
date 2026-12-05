package routers

import (
	"strings"
	"testing"
)

// TestReadProgAndBackToTop pins the owner's three requirements of 2026-12-05, plus the wiring that
// makes them possible:
//
//  1. the ring stays visible (it is not a hide-on-scroll control) but it is hidden and woken like
//     the capsule — the two must move together, driven by one signal;
//  2. it sits centred and semi-transparent on mobile, so it does not cut the end of a line;
//  3. the desktop gets its own back-to-top button, since the ring is mobile-only.
//
// TestReadProgAndBackToTop 锁住站主 2026-12-05 的三条要求，以及让它们成立的接线：
//
//  1. 进度环保持可见（它不随滚动消失），但与胶囊一样有「隐藏-唤醒」，两者必须一起动、由一个信号驱动；
//  2. 移动端居中、半透明，免得切掉行尾；
//  3. 桌面有自己的回顶按钮——环只在移动端。
func TestReadProgAndBackToTop(t *testing.T) {
	// The shared signal: the capsule dispatches it, the ring listens for it.
	if !strings.Contains(blogDockAwayJS, "fns:dock-away") {
		t.Error("胶囊没有派发 fns:dock-away：进度环与回顶按钮无从跟随")
	}
	if !strings.Contains(blogReadProgJS, "fns:dock-away") {
		t.Error("进度环没有订阅 fns:dock-away：它会与胶囊各自判断方向")
	}
	// Wake-up animation, on both sides.
	for _, want := range []string{"is-waking", "classList.remove('is-waking')"} {
		if !strings.Contains(blogDockAwayJS, want) {
			t.Errorf("胶囊缺少唤醒动效的接线：%s", want)
		}
	}
	if !strings.Contains(blogReadProgJS, "is-woken") {
		t.Error("进度环没有唤醒动效的接线")
	}
	// The ring must not be display:none'd on mobile, and must be centred there.
	css := blogCSS
	if strings.Contains(css, "@media (max-width:860px){.read-prog{display:none}}") {
		t.Error("移动端的进度环被 display:none 掉了")
	}
	for _, want := range []string{
		".read-prog{\n  --rp-size:48px;",
		"left:50%",
		"translate(-50%,8px) scale(.94)",
		"background:color-mix(in srgb,var(--card) 55%,transparent)",
		"@keyframes readProgWake",
		"@keyframes dockWake",
		".to-top{",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("样式表缺少 %q", want)
		}
	}
	// Desktop gets the button; mobile does not.
	if !strings.Contains(css, "@media (min-width:861px){\n  .to-top{display:inline-flex}") {
		t.Error("桌面上没有回顶按钮")
	}
	// And every reading template that renders the ring also runs the shared script.
	// html/template rewrites an action on first Execute, so match the action name rather than the
	// full "{{readprogjs}}".
	//
	// 每个渲染进度环的阅读模板也要运行共用脚本。html/template 首次执行时会改写动作，
	// 因此匹配动作名而不是完整的 "{{readprogjs}}"。
	post := blogPostTmpl.Tree.Root.String()
	if !strings.Contains(post, "readprogjs") {
		t.Error("文章模板没有注入 readprogjs：进度环与回顶按钮都不会动")
	}
	if !strings.Contains(post, "fns-top") {
		t.Error("文章模板没有渲染回顶按钮 #fns-top")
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

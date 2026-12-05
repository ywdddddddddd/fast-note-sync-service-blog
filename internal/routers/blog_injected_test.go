package routers

import (
	"bytes"
	"strings"
	"testing"
)

// TestInjectedScriptsHaveNoClosingTags guards a defect that costs 178 KB of the first paint.
//
// Every script on this site is shipped as a Go string injected inside a <script> element. An HTML
// parser does not read JavaScript, so a literal closing tag anywhere in that string — even inside
// a JavaScript comment — is markup to it. Measured on 2026-12-05: the theme script's comment
// spelled out a stylesheet closing tag, the parser took it as the end of the page's <style>
// element, and the following 178 KB of JavaScript was consumed as CSS. The page still rendered,
// which is why this could sit unnoticed; the cost was all in the first paint.
//
// TestInjectedScriptsHaveNoClosingTags 守住一个让首屏多付 178 KB 的缺陷。
//
// 本站每个脚本都是作为 Go 字符串注入进 <script> 元素的。HTML 解析器不读 JavaScript，
// 因此那个字符串里任何位置的结束标签——哪怕在 JS 注释里——对它来说都是标记。
// 2026-12-05 实测：主题脚本的注释里写了一个样式表结束标签，解析器把它当成页面 <style> 元素的结尾，
// 后面 178 KB 的 JavaScript 于是被当作 CSS 吃掉。页面仍然能渲染，所以这可以一直不被发现；
// 代价全在首屏上。
func TestInjectedScriptsHaveNoClosingTags(t *testing.T) {
	scripts := map[string]string{
		"blogThemeScript":   blogThemeScript,
		"blogThemeLottieJS": blogThemeLottieJS,
		"blogWarpScript":    blogWarpScript,
		"blogDockAwayJS":    blogDockAwayJS,
		"blogReadProgJS":    blogReadProgJS,
		"blogNavDockJS":     blogNavDockJS(),
		"blogDockJS":        blogDockJS(),
		"blogTintJS":        blogTintJS(),
		"blogMailPillJS":    blogMailPillJS(),
	}
	for name, src := range scripts {
		lower := strings.ToLower(src)
		for _, tag := range []string{"</script", "</style"} {
			if i := strings.Index(lower, tag); i >= 0 {
				lo := i - 70
				if lo < 0 {
					lo = 0
				}
				hi := i + 70
				if hi > len(src) {
					hi = len(src)
				}
				t.Errorf("%s 里出现了字面量 %q：HTML 解析器会把它当成标记，吞掉后面的内容\n  …%s…",
					name, tag, src[lo:hi])
			}
		}
	}
}

// TestHomePageSizeBudget keeps the first paint honest.
//
// The home page is 314 KB of HTML of which about 6 KB is content: the rest is the inlined
// stylesheet and the scripts. That is a deliberate trade (one round trip instead of six on a slow
// link), but it is also the reason a first visit takes seconds on a slow connection, so it needs a
// ceiling that fails loudly when something starts shipping more.
//
// TestHomePageSizeBudget 给首屏一个上限。
//
// 首页 314 KB 的 HTML 里只有约 6 KB 是内容，其余是内联样式表与脚本。这是有意的取舍
// （慢链路上一次往返胜过六次），但它也正是首次访问要等几秒的原因，所以需要一个会在有人开始多塞东西时
// 直接报错的上限。
func TestHomePageSizeBudget(t *testing.T) {
	var buf bytes.Buffer
	if err := blogHomeTmpl.Execute(&buf, blogCardView{}); err != nil {
		t.Skipf("home template needs view data: %v", err)
	}
	const budget = 340 << 10 // bytes
	if buf.Len() > budget {
		t.Errorf("首页 HTML %d 字节，超过 %d 字节的上限：首次进入的下载与解析都在这一份里", buf.Len(), budget)
	}
}

package routers

import (
	"strings"
	"sync"
)

// blogCSSServed is what the pages actually inline: blogCSS with its comments and redundant
// whitespace removed. The constant stays as written — readable, searchable, and what the tests
// assert against — and the served copy is derived from it once per process.
//
// Worth doing on every page, first visit included: the stylesheet is inlined into six page
// templates, 41.7% of it is comments, and on the real stylesheet this takes the CSS's share of the
// gzipped HTML from 76 KB down to 24 KB.
//
// blogCSSServed 是页面实际内联的那一份：去掉注释与多余空白后的 blogCSS。常量保持原样——
// 可读、可检索、也是测试断言的对象——发出去的那份由它在进程内推导一次。
//
// 每一页都值得这么做，首访也不例外：这份样式表内联在六个页面模板里，其中 41.7% 是注释；
// 在真实的样式表上，它让 CSS 在 gzip 后的 HTML 里占的体积从 76 KB 降到 24 KB。
var blogCSSServed = sync.OnceValue(func() string { return minifyCSS(blogCSS) })

// minifyCSS strips /* comments */ and collapses whitespace, conservatively.
//
// What it will not touch: the inside of "…" and '…' (a colon or a space in a content: string is
// data), an unquoted url(…) token, a backslash escape, and the spaces around + - * / (dropping one
// inside calc() changes the number). Whitespace goes only next to { } ; : , > ~, and never in front
// of a colon: `.a :hover` and `.a:hover` select different elements.
//
// minifyCSS 去掉 /* 注释 */ 并压掉多余空白，做法刻意保守。
//
// 不碰的东西："…" 与 '…' 的内部（content: 字符串里的冒号和空格是数据）、不带引号的 url(…) 记号、
// 反斜杠转义、以及 + - * / 两侧的空格（在 calc() 里去掉一个就换了个数）。
// 只有紧挨着 { } ; : , > ~ 的空白才去掉，且冒号前的一律保留：`.a :hover` 与 `.a:hover` 选中的不是同一批元素。
func minifyCSS(src string) string {
	out := make([]byte, 0, len(src)*2/3)
	i, n := 0, len(src)

	// Whitespace is not written out when it is seen: whether it is needed depends on what comes
	// next, so the decision waits for the next significant character.
	//
	// 空白不是一看到就写出：需不需要它取决于后面是什么，所以把决定推迟到下一个有意义的字符。
	pendingSpace := false
	flush := func(next byte) {
		if !pendingSpace {
			return
		}
		pendingSpace = false
		if len(out) == 0 {
			return
		}
		prev := out[len(out)-1]
		if isCssPunct(prev) || (isCssPunct(next) && next != ':') {
			return
		}
		out = append(out, ' ')
	}

	for i < n {
		c := src[i]
		switch {
		case isCssSpace(c):
			pendingSpace = true
			i++
		case c == '/' && i+1 < n && src[i+1] == '*':
			// A comment can stand where two tokens need telling apart — `a/**/b` is a descendant
			// selector — so it counts as whitespace rather than as nothing.
			//
			// 注释可能正好站在需要把两个记号分开的位置——`a/**/b` 是后代选择器——所以按空白处理，而不是当作不存在。
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				i = n
			} else {
				i += end + 4
			}
			pendingSpace = true
		case c == '"' || c == '\'':
			flush(c)
			start := i
			i++
			for i < n && src[i] != c {
				if src[i] == '\\' {
					i++
				}
				i++
			}
			if i < n {
				i++
			}
			out = append(out, src[start:i]...)
		case c == '\\':
			flush(c)
			out = append(out, c)
			i++
			if i < n {
				// The escaped character travels with its backslash, verbatim.
				// 被转义的字符跟着它的反斜杠一起原样走。
				out = append(out, src[i])
				i++
			}
		case (c == 'u' || c == 'U') && i+3 < n && strings.EqualFold(src[i:i+4], "url("):
			// Everything up to the closing parenthesis is one token, quoted or not.
			// 到右括号为止是一个记号，带不带引号都一样。
			flush(c)
			start := i
			i += 4
			for i < n && src[i] != ')' {
				if src[i] == '\\' {
					i++
				}
				i++
			}
			if i < n {
				i++
			}
			out = append(out, src[start:i]...)
		default:
			flush(c)
			out = append(out, c)
			i++
		}
	}
	return string(out)
}

func isCssSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

// isCssPunct reports whether whitespace next to c can go without changing the grammar.
// isCssPunct 回答紧挨着 c 的空白能否去掉而不改变语法。
func isCssPunct(c byte) bool {
	return c == '{' || c == '}' || c == ';' || c == ':' || c == ',' || c == '>' || c == '~'
}

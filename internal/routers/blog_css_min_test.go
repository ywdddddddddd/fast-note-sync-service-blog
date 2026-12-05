package routers

import (
	"regexp"
	"strings"
	"testing"
)

// TestMinifyCSSKeepsMeaning: hand-written cases, each one a construct where a careless collapse
// changes what the rule says.
//
// TestMinifyCSSKeepsMeaning：手写的用例，每一条都是「随手一压就会改变规则含义」的构造。
func TestMinifyCSSKeepsMeaning(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"comments and blank lines", "a {\n  /* note */\n  color: red;\n}\n", "a{color:red;}"},
		{"comment as separator", "a/**/b{color:red}", "a b{color:red}"},
		{"string keeps colon and spaces", `a::before{content: "a : b /* not a comment */";}`, `a::before{content:"a : b /* not a comment */";}`},
		{"single-quoted string untouched", `a::before{content: 'x  y'}`, `a::before{content:'x  y'}`},
		{"calc keeps operator spaces", "a{width: calc(100% - 20px)}", "a{width:calc(100% - 20px)}"},
		{"descendant combinator kept", ".a .b { }", ".a .b{}"},
		{"space before a colon kept", ".a :hover { }", ".a :hover{}"},
		{"pseudo-class joined", ".a:hover { }", ".a:hover{}"},
		{"media query", "@media screen and (max-width: 860px) {\n  .a { color: red; }\n}", "@media screen and (max-width:860px){.a{color:red;}}"},
		{"quoted url untouched", `a{background:url("x y.png")}`, `a{background:url("x y.png")}`},
		{"unquoted url untouched", "a{background:url( data:image/svg+xml;base64,AA== )}", "a{background:url( data:image/svg+xml;base64,AA== )}"},
		{"escape kept", `.a\:b { color: red }`, `.a\:b{color:red}`},
		{"important with a space", "a{color: red ! important}", "a{color:red ! important}"},
		{"keyframes", "@keyframes x{\n 0%{opacity:0}\n 100%{opacity:1}\n}", "@keyframes x{0%{opacity:0}100%{opacity:1}}"},
		{"unterminated comment", "a{color:red} /* runs to the end", "a{color:red}"},
	}
	for _, c := range cases {
		if got := minifyCSS(c.in); got != c.want {
			t.Errorf("%s:\n  got  %q\n  want %q", c.name, got, c.want)
		}
	}
}

// cssStringRe finds string literals without knowing anything about the minifier's scanner.
// cssStringRe 找出字符串字面量，不依赖压缩器自己的扫描逻辑。
var cssStringRe = regexp.MustCompile(`"[^"\\]*(?:\\.[^"\\]*)*"|'[^'\\]*(?:\\.[^'\\]*)*'`)

// stripCSSCommentsForTest removes comments while leaving strings alone. It is written separately
// from the minifier on purpose: the comments in this stylesheet are full of apostrophes and
// quotation marks, which would otherwise pair up wrongly inside cssStringRe.
//
// stripCSSCommentsForTest 去掉注释、不动字符串。它刻意与压缩器分开写：这份样式表的注释里满是撇号和引号，
// 不先去掉的话，cssStringRe 会把它们错误地配成对。
func stripCSSCommentsForTest(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			j := strings.Index(s[i+2:], "*/")
			if j < 0 {
				i = len(s)
			} else {
				i += j + 4
			}
			b.WriteByte(' ')
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(s) && s[j] != c {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			if j < len(s) {
				j++
			}
			b.WriteString(s[i:j])
			i = j
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// TestBlogCSSServedMatchesSource checks the real stylesheet: the served copy must be the source
// with nothing but comments and whitespace removed.
//
// The whitespace itself is not compared here — that is what the unit cases and a real browser are
// for. What this rules out is any other kind of slip: a swallowed brace, a truncated string, a
// character changed on the way through.
//
// TestBlogCSSServedMatchesSource 检查真实的样式表：发出去的那份必须等于源文件只去掉注释与空白。
//
// 空白本身不在这里比——那是上面那些用例和真实浏览器的事。这里排除的是其它任何一种闪失：
// 吞掉一个花括号、截断一个字符串、某个字符在半路上被改掉。
func TestBlogCSSServedMatchesSource(t *testing.T) {
	raw := blogCSS
	src, served := stripCSSCommentsForTest(raw), blogCSSServed()

	// Comments are 41.7% of the stylesheet; a served copy anywhere near the source size means
	// they are not being removed.
	//
	// 注释占这份样式表的 41.7%；发出去的那份若与源文件大小相近，就是注释没被去掉。
	if len(served) >= len(raw)*3/4 {
		t.Fatalf("served CSS is %d bytes of a %d-byte source: the comments are not being removed", len(served), len(raw))
	}
	if got := minifyCSS(served); got != served {
		t.Error("minifying twice changes the result: the first pass left something behind")
	}

	// Same strings, in the same order.
	srcStrings := cssStringRe.FindAllString(src, -1)
	servedStrings := cssStringRe.FindAllString(served, -1)
	if len(srcStrings) != len(servedStrings) {
		t.Fatalf("source has %d strings, served copy has %d", len(srcStrings), len(servedStrings))
	}
	for i := range srcStrings {
		if srcStrings[i] != servedStrings[i] {
			t.Fatalf("string %d differs:\n  source %q\n  served %q", i, srcStrings[i], servedStrings[i])
		}
	}

	// With the strings set aside, both must reduce to the same characters once whitespace is gone.
	stripped := func(s string) string {
		s = cssStringRe.ReplaceAllString(s, `"s"`)
		return strings.Map(func(r rune) rune {
			if strings.ContainsRune(" \t\n\r\f\v", r) {
				return -1
			}
			return r
		}, s)
	}
	a, b := stripped(src), stripped(served)
	if a != b {
		i := 0
		for i < len(a) && i < len(b) && a[i] == b[i] {
			i++
		}
		lo, hi := i-60, i+60
		if lo < 0 {
			lo = 0
		}
		if hi > len(a) {
			hi = len(a)
		}
		if hi > len(b) {
			hi = len(b)
		}
		t.Fatalf("served CSS is not the source minus comments and whitespace; first difference at %d:\n  source …%s…\n  served …%s…", i, a[lo:hi], b[lo:hi])
	}

	// And the served copy must parse as nested blocks: never a closing brace too many, none left
	// open. Braces inside strings do not count, so the strings are set aside first.
	//
	// 发出去的那份还必须能按嵌套块解析：右括号绝不多出一个，也没有没闭合的。字符串里的花括号不算，所以先把字符串放到一边。
	depth, noStrings := 0, cssStringRe.ReplaceAllString(served, `"s"`)
	for i := 0; i < len(noStrings); i++ {
		switch noStrings[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth < 0 {
				t.Fatalf("closing brace without an opening one at byte %d", i)
			}
		}
	}
	if depth != 0 {
		t.Fatalf("%d blocks left open in the served CSS", depth)
	}
}

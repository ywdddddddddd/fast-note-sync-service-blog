package service

import (
	"regexp"
	"strings"
)

// Math support (Obsidian's $inline$ and $$display$$).
//
// Why the server does not typeset the formulas: there is no production-grade TeX→HTML renderer
// in the Go ecosystem (KaTeX and MathJax are JavaScript). Embedding a browser would be a much
// larger dependency than the feature justifies.
//
// So the server does the part it can do reliably — recognise the math, keep its source intact,
// and mark it up so it can be laid out — and the article page loads MathJax only when that
// markup is present. Without JavaScript the LaTeX source is still on the page and readable;
// nothing is faked and nothing is dropped.
//
// 数学公式支持（Obsidian 的 $行内$ 与 $$独立$$）。
//
// 服务端为什么不排版公式：Go 生态没有生产级的 TeX→HTML 渲染器（KaTeX 与 MathJax 都是
// JavaScript）。为此内嵌一个浏览器，依赖体量远超这项功能本身的正当性。
//
// 因此服务端只做它能可靠完成的部分——识别公式、原样保留其源码、加上标记以便排版——而文章页
// 仅在出现该标记时才加载 MathJax。没有 JavaScript 时，LaTeX 源码仍然在页面上且可读：
// 不伪造任何东西，也不丢弃任何东西。

// mathFenceRegex spots a fenced code block start/end so "$" inside a code sample is untouched.
// mathFenceRegex 识别围栏代码块的起始/结束，使代码示例里的 "$" 不被处理。
var mathFenceRegex = regexp.MustCompile("^\\s*(```|~~~)")

// mathMaxPlaceholders caps math rewrites per note so pathological inputs degrade gracefully
// instead of allocating unboundedly.
// mathMaxPlaceholders 限制单篇笔记改写公式的次数，使病态输入可优雅降级而不无限分配。
const mathMaxPlaceholders = 10000

// mathInlineRegex matches an inline formula.
//
// The rules mirror what Obsidian accepts, which is also what keeps prices out of it:
//   - the opening "$" must not itself be preceded by "$" or an ASCII alphanumeric, so the first
//     "$" of a "$$" pair and the tail of "US$5" are not openers. CJK characters are deliberately
//     allowed: "中文$\rightarrow$中文" is how these notes normally write inline math, and the
//     earlier \p{L} class treated the preceding Chinese character as a word character, leaving
//     the dollars visible on the page;
//   - the opening "$" must be followed by a non-space, so "$ 100" is not math;
//   - the closing "$" must be preceded by a non-space, so "100 $" is not math — and, critically,
//     this is a mandatory character rather than an optional one, because an optional trailing
//     class accepts an empty match and turns "$5 到 $10" into a formula reading "5 到 ";
//   - the body may not contain "$" or a newline;
//   - the body is length-capped at ~1000 characters (Go's regexp repeat limit), and the
//     optional tail means a single-character body such as "$a$" still matches (an earlier
//     version required two characters and silently dropped every one-character formula). The
//     cap used to be 498, which left a real 690-character formula on the server as visible
//     source.
//
// mathInlineRegex 匹配行内公式。
//
// 规则与 Obsidian 接受的一致，这也是把价格排除在外的原因：
//   - 起始 "$" 之前不得紧邻 "$" 或 ASCII 字母数字，因此 "$$" 对的第一个 "$" 与 "US$5" 的尾部
//     都不算起始。中文刻意允许：这些笔记的正常写法就是「中文$\rightarrow$中文」，而原来的
//     \p{L} 会把前一个汉字当成单词字符，导致页面把美元符号原样留下；
//   - 起始 "$" 之后必须是非空白，因此 "$ 100" 不是公式；
//   - 结束 "$" 之前必须是非空白，因此 "100 $" 不是公式——关键在于这是一个**必需**字符而不是
//     可选字符，因为可选的尾部字符类会接受空匹配，把 "$5 到 $10" 变成正文为 "5 到 " 的公式；
//   - 公式体内不得包含 "$" 或换行；
//   - 公式体长度上限约 1000 字（Go regexp 的重复上限），避免正文里一个孤立的 "$" 吞掉半个
//     段落。原来的上限是 498 字，服务器上一篇真实笔记里 690 字的公式因此一直以源码形态显示。
var mathInlineRegex = regexp.MustCompile(`(^|[^$A-Za-z0-9])\$([^\s$](?:[^$\n]{0,996}[^\s$])?)\$`)

// mathPlaceholderPrefix marks a region that must not be re-scanned for inline math (a display
// formula, or an inline code span).
//
// Using a placeholder rather than an HTML tag keeps this function independent of the renderer:
// the placeholder is swapped back before goldmark sees the text.
//
// mathPlaceholderPrefix 标记一块不应再次扫描行内公式的区域（独立公式或行内代码）。
//
// 用占位符而不是 HTML 标签，使本函数不依赖渲染器：占位符在交给 goldmark 之前会被换回。
const mathPlaceholderPrefix = "\x00math:"

// mathBlockPrefix marks an extracted display formula placeholder.
// mathBlockPrefix 标记已提取独立公式的占位符。
const mathBlockPrefix = "\x00mathblock:"

// preprocessMath rewrites $…$ and $$…$$ into elements the page can typeset.
//
// It runs before Markdown conversion. Fenced blocks and inline code spans are protected first,
// because a shell command or a code sample containing "$" must survive untouched.
//
// preprocessMath 把 $…$ 与 $$…$$ 改写为页面可以排版的元素。
//
// 它在 Markdown 转换之前运行。围栏代码块与行内代码片段会先被保护起来，
// 因为包含 "$" 的 shell 命令或代码示例必须原样保留。
func preprocessMath(content string) string {
	if !strings.Contains(content, "$") {
		return content
	}

	budget := mathMaxPlaceholders
	blocks := make([]string, 0, 8)
	lines := strings.Split(content, "\n")
	out := make([]string, 0, len(lines))
	pending := make([]string, 0, 16)
	inFence := false
	fenceMark := ""

	flushPending := func() {
		if len(pending) == 0 {
			return
		}
		segment := strings.Join(pending, "\n")
		pending = pending[:0]
		segment = extractMathBlocks(segment, &blocks, &budget)
		segLines := strings.Split(segment, "\n")
		for i := range segLines {
			segLines[i] = replaceMathOutsideCodeWithBudget(segLines[i], &budget)
		}
		out = append(out, segLines...)
	}

	for _, line := range lines {
		if m := mathFenceRegex.FindStringSubmatch(line); m != nil {
			if !inFence {
				flushPending()
				inFence, fenceMark = true, strings.TrimSpace(m[1])
			} else if strings.HasPrefix(strings.TrimSpace(line), fenceMark) {
				inFence, fenceMark = false, ""
			}
			out = append(out, line)
			continue
		}
		if inFence {
			out = append(out, line)
			continue
		}
		pending = append(pending, line)
	}
	flushPending()

	joined := strings.Join(out, "\n")
	if len(blocks) > 0 {
		replacements := make([]string, len(blocks))
		for i, body := range blocks {
			replacements[i] = "<div class=\"math-block\" role=\"math\">" + htmlEscapeText(body) + "</div>"
		}
		joined = restorePlaceholders(joined, mathBlockPrefix, replacements)
	}
	return joined
}

// extractMathBlocks replaces $$…$$ display formulas outside fenced blocks and inline code spans
// with placeholders, returning the rewritten segment.
// extractMathBlocks 将围栏代码块与行内代码之外的 $$…$$ 独立公式替换为占位符并返回改写后的片段。
func extractMathBlocks(segment string, blocks *[]string, budget *int) string {
	if !strings.Contains(segment, "$$") || *budget <= 0 {
		return segment
	}

	var out strings.Builder
	out.Grow(len(segment))
	for i := 0; i < len(segment); {
		if *budget <= 0 {
			out.WriteString(segment[i:])
			break
		}
		if segment[i] == '`' {
			if end := inlineCodeSpanEnd(segment, i); end > i {
				out.WriteString(segment[i:end])
				i = end
				continue
			}
			out.WriteByte('`')
			i++
			continue
		}
		if segment[i] == '$' && i+1 < len(segment) && segment[i+1] == '$' {
			closing := findDisplayMathClose(segment, i+2)
			if closing < 0 {
				out.WriteString(segment[i:])
				break
			}
			body := strings.TrimSpace(segment[i+2 : closing])
			if body == "" {
				out.WriteString(segment[i : closing+2])
				i = closing + 2
				continue
			}
			*blocks = append(*blocks, body)
			*budget = *budget - 1
			out.WriteString("\n")
			out.WriteString(mathBlockPrefix)
			out.WriteString(itoaSmall(len(*blocks) - 1))
			out.WriteByte('\x00')
			out.WriteString("\n")
			i = closing + 2
			continue
		}
		out.WriteByte(segment[i])
		i++
	}
	return out.String()
}

// inlineCodeSpanEnd returns the end offset after a single-line `code span` starting at open,
// or -1 when open does not begin one.
// inlineCodeSpanEnd 返回从 open 开始的单行 `行内代码` 结束后的偏移，若不是则返回 -1。
func inlineCodeSpanEnd(s string, open int) int {
	j := open + 1
	for j < len(s) && s[j] != '`' && s[j] != '\n' {
		j++
	}
	if j < len(s) && s[j] == '`' && j > open+1 {
		return j + 1
	}
	return -1
}

// findDisplayMathClose finds the closing "$$" for a display formula whose body begins at start.
// It skips inline code spans and requires at least one body byte, matching the old regex's "$$(.+?)$$".
// findDisplayMathClose 查找从 start 开始的公式体对应的结束 "$$"；会跳过行内代码并要求公式体至少一个字节。
func findDisplayMathClose(s string, start int) int {
	for k := start; k+1 < len(s); {
		if s[k] == '`' {
			if end := inlineCodeSpanEnd(s, k); end > k {
				k = end
				continue
			}
		}
		if k > start && s[k] == '$' && s[k+1] == '$' {
			return k
		}
		k++
	}
	return -1
}

// restorePlaceholders expands numeric placeholders with the given prefix in one pass.
// restorePlaceholders 单遍展开带指定前缀的数字占位符。
func restorePlaceholders(s, prefix string, replacements []string) string {
	if len(replacements) == 0 || !strings.Contains(s, prefix) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	pos := 0
	for pos < len(s) {
		rel := strings.Index(s[pos:], prefix)
		if rel < 0 {
			b.WriteString(s[pos:])
			break
		}
		idx := pos + rel
		b.WriteString(s[pos:idx])
		start := idx + len(prefix)
		end := start
		n := 0
		valid := true
		for end < len(s) && s[end] >= '0' && s[end] <= '9' {
			n = n*10 + int(s[end]-'0')
			if n >= len(replacements) {
				valid = false
				break
			}
			end++
		}
		if valid && end == start {
			valid = false
		}
		if !valid || end >= len(s) || s[end] != '\x00' {
			b.WriteString(s[idx : idx+len(prefix)])
			pos = idx + len(prefix)
			continue
		}
		b.WriteString(replacements[n])
		pos = end + 1
	}
	return b.String()
}

// replaceMathOutsideCode handles one line: inline code spans are protected, then inline math is
// rewritten.
//
// replaceMathOutsideCode 处理单行：先保护行内代码片段，再改写行内公式。
func replaceMathOutsideCode(line string) string {
	budget := mathMaxPlaceholders
	return replaceMathOutsideCodeWithBudget(line, &budget)
}

func replaceMathOutsideCodeWithBudget(line string, budget *int) string {
	if !strings.Contains(line, "$") || *budget <= 0 {
		return line
	}

	// Protect `code spans` so their "$" is inert.
	// 保护 `行内代码`，使其中的 "$" 不参与匹配。
	protected := make([]string, 0, 4)
	line = inlineCodeRegex.ReplaceAllStringFunc(line, func(m string) string {
		if *budget <= 0 {
			return m
		}
		*budget = *budget - 1
		protected = append(protected, m)
		return mathPlaceholderPrefix + itoaSmall(len(protected)-1) + "\x00"
	})

	if *budget > 0 {
		line = mathInlineRegex.ReplaceAllStringFunc(line, func(m string) string {
			if *budget <= 0 {
				return m
			}
			// Group 1 is the required non-dollar prefix (possibly empty at line start); the body is
			// everything between the two "$" that follow it.
			//
			// 第 1 组是必需的「非 $」前缀（行首时为空）；公式体是其后两个 "$" 之间的内容。
			sub := mathInlineRegex.FindStringSubmatch(m)
			if sub == nil {
				return m
			}
			prefix, body := sub[1], sub[2]
			if strings.TrimSpace(body) == "" {
				return m
			}
			*budget = *budget - 1
			return prefix + "<span class=\"math-inline\" role=\"math\">" + htmlEscapeText(body) + "</span>"
		})
	}

	// Restore the protected code spans.
	// 还原被保护的行内代码。
	if len(protected) > 0 {
		line = restorePlaceholders(line, mathPlaceholderPrefix, protected)
	}
	return line
}

// inlineCodeRegex matches a `code span` (single backticks, no newline).
// inlineCodeRegex 匹配 `行内代码`（单反引号、无换行）。
var inlineCodeRegex = regexp.MustCompile("`[^`\n]+`")

// htmlEscapeText escapes the characters that would otherwise be interpreted as markup.
//
// The math body is emitted as raw HTML (the surrounding document is rendered with
// html.WithUnsafe), so "<" and "&" must be escaped here — a formula such as a < b would
// otherwise open a tag.
//
// htmlEscapeText 转义会被解释为标记的字符。
//
// 公式体作为原始 HTML 输出（外围文档用 html.WithUnsafe 渲染），因此这里的 "<" 与 "&"
// 必须转义——否则像 a < b 这样的公式会打开一个标签。
func htmlEscapeText(s string) string {
	if !strings.ContainsAny(s, `<>&`) {
		return s
	}
	return mathHTMLEscaper.Replace(s)
}

var mathHTMLEscaper = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
)

// HasMathMarkup reports whether rendered article HTML contains any formula, so the article page
// only does work for formulas when there is something to typeset.
//
// It is exported because the template layer needs it: the decision belongs next to the markup
// that produces those class names, not duplicated in the router.
//
// HasMathMarkup 判断已渲染的文章 HTML 中是否含公式，使文章页只在确实有东西需要排版时才做事。
//
// 之所以导出，是因为模板层需要它：这个判断应当与产出这些类名的标记放在一起，
// 而不是在路由里重复一遍。
func HasMathMarkup(html string) bool {
	return strings.Contains(html, `class="math-block"`) || strings.Contains(html, `class="math-inline"`)
}

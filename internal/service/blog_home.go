package service

import (
	"context"
	"html"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/pkg/code"
	"github.com/haierkeys/fast-note-sync-service/pkg/util"
)

// blogMaxShares bounds how many share records one blog request reads.
//
// The index list and the home page used to use different caps (500 vs 1000), which silently
// degraded wiki links to plain text for notes ranked 501-1000: their targets were missing from
// the link map, so the renderer could not resolve them.
//
// blogMaxShares 限制单次博客请求读取的分享记录数。
// 索引列表与首页此前用了不同的上限（500 与 1000），导致排名 501-1000 的笔记里，
// [[内链]] 被静默降级为纯文本——它们的目标不在链接映射表里，渲染器无法解析。
const blogMaxShares = 1000

// Blog home data assembly: dashboard statistics, tag extraction, folder navigation tree and
// the knowledge graph. All of it is derived from the user's own notes at request time, so the
// page always reflects the current state with no build step.
//
// 博客首页数据组装：仪表盘统计、标签提取、目录导航树与知识图谱。
// 全部数据在请求时从用户自己的笔记实时推导，因此页面永远反映当前状态，无需构建步骤。

var (
	// Fenced code blocks: tags inside them must not be treated as tags.
	// 围栏代码块：其中的 # 不应被当成标签。
	fenceRegex = regexp.MustCompile("(?s)```.*?```")

	// Frontmatter block at the very beginning of a note.
	// 笔记开头的 frontmatter 块。
	frontmatterRegex = regexp.MustCompile(`(?s)\A\s*---\r?\n.*?\r?\n---\r?\n?`)

	// Markdown noise used when building a plain-text excerpt.
	// 生成纯文本摘录时要清理的 Markdown 噪声。
	mdHeadingRegex = regexp.MustCompile(`(?m)^\s{0,3}#{1,6}\s*`)
	mdQuoteRegex   = regexp.MustCompile(`(?m)^\s{0,3}>\s?`)
	mdListRegex    = regexp.MustCompile(`(?m)^\s{0,3}(?:[-*+]|\d+\.)\s+`)
	mdImageRegex   = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	mdEmbedRegex   = regexp.MustCompile(`!\[\[[^\]]*\]\]`)
	mdLinkRegex    = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	mdWikiRegex    = regexp.MustCompile(`\[\[([^\]\|]+)(?:\|([^\]]*))?\]\]`)
	mdEmphRegex    = regexp.MustCompile("[*_~`]{1,3}")
	mdHRRegex      = regexp.MustCompile(`(?m)^\s{0,3}(?:---+|\*\*\*+|___+)\s*$`)

	// Obsidian-specific noise that must not reach an excerpt or a feed description.
	//
	// Each of these is markup a reader never sees in Obsidian: a callout marker is replaced by
	// the callout's title, a block id is an invisible anchor, a task box is drawn as a checkbox,
	// a footnote marker is a superscript, and math delimiters are consumed by the renderer. In a
	// plain-text excerpt they would appear literally, which is how the home page ended up
	// advertising "[!NOTE]" and "^p-3f2a" as if they were words.
	//
	// Obsidian 专有噪声，绝不能进入摘要或订阅源描述。
	//
	// 这些都是读者在 Obsidian 里看不到的标记：callout 标记会被标题取代，块 ID 是不可见的锚点，
	// 任务框会画成复选框，脚注标记是上标，公式定界符会被渲染器吃掉。在纯文本摘录里它们会原样出现，
	// 首页曾经把「[!NOTE]」和「^p-3f2a」当作正文词展示，就是这么来的。
	mdCalloutRegex  = regexp.MustCompile(`(?i)\[![A-Za-z]+\][+-]?`)
	mdTaskRegex     = regexp.MustCompile(`(?m)^\s{0,3}(?:[-*+]|\d+\.)\s+\[[ xX]\]\s*`)
	mdFootnoteRegex = regexp.MustCompile(`\[\^[^\]]*\]`)
	mdBlockIDRegex  = regexp.MustCompile(`(?m)\s+\^p-[0-9A-Za-z-]+\s*$`)
	// Math delimiters are stripped but the formula text is kept: a reader who sees "$x^2$" in
	// an excerpt sees markup, while "x^2" at least reads as the formula the author wrote.
	// 公式定界符被去掉，但公式文本保留：摘录里看到 "$x^2$" 是标记，而 "x^2" 至少还是作者写的公式。
	mdMathBlockRegex  = regexp.MustCompile(`(?s)\$\$(.*?)\$\$`)
	mdMathInlineRegex = regexp.MustCompile(`\$(\S(?:[^$\n]*\S)?)\$`)

	// Raw HTML leaks into excerpts unless it is stripped: a note may *start* with a table, so the
	// excerpt showed the literal text "&lt;table&gt;&lt;thead&gt;…" once Go escaped it. Nine of the
	// 146 published notes were doing exactly that on the home page.
	//
	// 原始 HTML 不清洗就会漏进摘要：有的笔记正文就以表格开头，摘录于是在 Go 转义之后变成
	// 字面量 "&lt;table&gt;&lt;thead&gt;…"。146 篇里恰好有 9 篇在首页显示成这个样子。
	//
	// The tag pattern requires a letter after "<" so that prose like "a < b" survives.
	// 标签模式要求 "<" 后面跟字母，"a < b" 这类正文才不会被误删。
	htmlCommentRegex = regexp.MustCompile(`(?s)<!--.*?-->`)
	htmlTagRegex     = regexp.MustCompile(`(?s)</?[A-Za-z][^>]*>`)
)

// stripHTML removes markup, resolves entities, then removes markup again.
//
// Twice is deliberate: an excerpt can already be escaped in the source ("&lt;table&gt;"), and
// unescaping turns it back into something the tag pattern recognises. One pass leaves the tag
// body behind as visible text.
//
// stripHTML 去标记、解实体、再去一次标记。
//
// 去两遍是有意的：源文里可能本身就是转义过的（"&lt;table&gt;"），解实体之后它又恢复成标签形状，
// 只走一遍会把标签体当作正文留下来。
func stripHTML(s string) string {
	s = htmlCommentRegex.ReplaceAllString(s, " ")
	s = htmlTagRegex.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return htmlTagRegex.ReplaceAllString(s, " ")
}

// blogCountText renders a character count for the single-line status strip.
//
// Only "万" is used: 828335 characters reads as "82.8万", which fits the strip; "828.3千" would
// be wrong usage in Chinese and "828335" defeats the purpose of the strip.
//
// blogCountText 把字数渲染成单行状态条用的形式。
//
// 只用「万」：828335 字读作「82.8万」，塞得进那一行；「828.3千」在中文里不是说法，
// 而「828335」又让这一行失去意义。
func blogCountText(n int) string {
	if n < 10000 {
		return strconv.Itoa(n)
	}
	s := strconv.FormatFloat(float64(n)/10000, 'f', 1, 64)
	return strings.TrimSuffix(s, ".0") + "万"
}

// blogPlainText converts note content into a single-line plain-text excerpt.
// blogPlainText 把笔记正文转换成单行纯文本摘录。
func blogPlainText(content string, limit int) string {
	s := fenceRegex.ReplaceAllString(content, " ")
	s = frontmatterRegex.ReplaceAllString(s, "")
	// Before the markdown rules, not after: HTML blocks may wrap markdown-looking text, and the
	// heading/list rules would then edit the inside of a tag pair.
	// 放在 markdown 规则之前而不是之后：HTML 块可能包着看起来像 markdown 的文字，
	// 先跑 heading/list 规则会改到标签对内部。
	s = stripHTML(s)
	s = mdHRRegex.ReplaceAllString(s, " ")
	s = mdEmbedRegex.ReplaceAllString(s, " ")
	s = mdImageRegex.ReplaceAllString(s, " ")
	s = mdWikiRegex.ReplaceAllStringFunc(s, blogWikiDisplayText)
	s = mdLinkRegex.ReplaceAllString(s, "$1")
	s = mdHeadingRegex.ReplaceAllString(s, "")
	s = mdQuoteRegex.ReplaceAllString(s, "")
	s = mdCalloutRegex.ReplaceAllString(s, "")
	s = mdTaskRegex.ReplaceAllString(s, "")
	s = mdFootnoteRegex.ReplaceAllString(s, "")
	s = mdBlockIDRegex.ReplaceAllString(s, " ")
	s = mdMathBlockRegex.ReplaceAllString(s, "$1")
	s = mdMathInlineRegex.ReplaceAllString(s, "$1")
	s = mdListRegex.ReplaceAllString(s, "")
	s = mdEmphRegex.ReplaceAllString(s, "")
	s = strings.Join(strings.Fields(s), " ")
	if limit > 0 {
		r := []rune(s)
		if len(r) > limit {
			s = strings.TrimRight(string(r[:limit]), " ，,。.") + "…"
		}
	}
	return s
}

// blogWikiDisplayText reduces one [[target|alias]] to the text a reader should see.
//
// The old substitution was `$1$2`, which concatenated the path and the alias: a link written as
// [[（1）口腔笔记/口组笔记/3.2牙本质（Dentin）|牙本质]] rendered as
// "（1）口腔笔记/口组笔记/3.2牙本质（Dentin）牙本质" — the vault path, followed by the word it
// already ended with. That string then appeared verbatim in the home page excerpt and in the
// feed's description, where it reads as corruption rather than as a link.
//
// Three cases, in order of how much the author told us:
//   - an alias exists: the alias is exactly what the author wanted displayed;
//   - no alias: the last path segment is the note's name, which is what the author typed;
//   - a bare [[note]]: the target is already the name.
//
// blogWikiDisplayText 把一个 [[目标|别名]] 归约为读者应该看到的文字。
//
// 旧的替换是 `$1$2`，它把路径和别名拼接起来：写成
// [[（1）口腔笔记/口组笔记/3.2牙本质（Dentin）|牙本质]] 的链接会渲染成
// 「（1）口腔笔记/口组笔记/3.2牙本质（Dentin）牙本质」——仓库路径，跟上它本已包含的那个词。
// 这串文字随后原样出现在首页摘要和订阅源描述里，读起来像数据损坏而不是一个链接。
//
// 三种情况，按作者告诉我们的信息量排序：
//   - 有别名：别名正是作者想显示的文字；
//   - 无别名：路径最后一段就是笔记名，也就是作者写下的东西；
//   - 光秃秃的 [[笔记]]：目标本身就是名字。
func blogWikiDisplayText(m string) string {
	sub := mdWikiRegex.FindStringSubmatch(m)
	if sub == nil {
		return m
	}
	if len(sub) > 2 {
		if alias := strings.TrimSpace(sub[2]); alias != "" {
			return alias
		}
	}
	target := strings.TrimSpace(sub[1])
	if i := strings.LastIndex(target, "/"); i >= 0 {
		target = target[i+1:]
	}
	// A heading anchor ("note#section") is not part of the note's name.
	// 标题锚点（"note#section"）不是笔记名的一部分。
	if i := strings.Index(target, "#"); i >= 0 {
		target = target[:i]
	}
	return target
}

// blogCountChars counts visible characters (CJK-aware) excluding whitespace and markup noise.
// blogCountChars 统计可见字符数（按 Unicode 计），排除空白与标记噪声。
func blogCountChars(content string) int {
	s := fenceRegex.ReplaceAllString(content, " ")
	s = frontmatterRegex.ReplaceAllString(s, "")
	s = mdEmphRegex.ReplaceAllString(s, "")
	return len([]rune(strings.Join(strings.Fields(s), "")))
}

// Page-note markers. A note carrying `page: about` is a *page*, not an article: it renders at an
// alias route, and it is excluded from everything whose meaning is "an article" — the home entry
// list, the word count, the activity heat map, the folder tree, the knowledge graph, and the feed.
//
// The marker is read only from inside the frontmatter block. Scanning the whole document would
// treat a `page: about` line quoted inside a note's prose as a declaration.
//
// 页面笔记标记。带 `page: about` 的笔记是一张「页面」而不是一篇文章：
// 它渲染在别名路由上，并被排除在所有「文章」含义之外——首页条目列表、字数统计、
// 活跃度热力图、目录树、知识图谱与订阅源。
//
// 标记只从 frontmatter 块内读取。扫描整篇文档会把正文里引用的 `page: about` 当成声明。
var (
	fmPageRegex   = regexp.MustCompile(`(?mi)^page:[ \t]*([A-Za-z][A-Za-z0-9_-]*)[ \t]*$`)
	fmAvatarRegex = regexp.MustCompile(`(?mi)^avatar:[ \t]*(.+?)[ \t]*$`)
	fmTitleRegex  = regexp.MustCompile(`(?mi)^title:[ \t]*(.+?)[ \t]*$`)

	// Cover keys. Anchored so `cover:` cannot match `cover-focus:` — the short key must not
	// swallow its own modifier.
	//
	// 封面的三个键。锚定写法使 `cover:` 不会命中 `cover-focus:` ——
	// 主键不能吞掉自己的修饰键。
	fmCoverRegex      = regexp.MustCompile(`(?mi)^cover:[ \t]*(.+?)[ \t]*$`)
	fmCoverFocusRegex = regexp.MustCompile(`(?mi)^cover-focus:[ \t]*(.+?)[ \t]*$`)
	fmCoverZoomRegex  = regexp.MustCompile(`(?mi)^cover-zoom:[ \t]*(.+?)[ \t]*$`)

	// Layout keys. `pinned` accepts a boolean or a number, `order` a signed integer, and
	// `summary` a free line of text; all three are read from the frontmatter block only.
	//
	// The two numeric keys are deliberately separate rather than one `weight:`: pinning answers
	// "which one first", ordering answers "in what sequence", and a note can want either without
	// the other. Folding them into one number would make an ordered course impossible to pin.
	//
	// 排版键。`pinned` 接受布尔值或数字，`order` 接受带符号整数，`summary` 是一行自由文本；
	// 三者都只从 frontmatter 块里读取。
	//
	// 两个数值键刻意分开而不是合成一个 `weight:`：置顶回答「谁在最前」，排序回答「按什么顺序」，
	// 一篇笔记可能只要其中一个。合成一个数字会让一门有顺序的课程无法置顶。
	fmPinnedRegex  = regexp.MustCompile(`(?mi)^pinned:[ \t]*(.*?)[ \t]*$`)
	fmOrderRegex   = regexp.MustCompile(`(?mi)^order:[ \t]*(.*?)[ \t]*$`)
	fmSummaryRegex = regexp.MustCompile(`(?mi)^summary:[ \t]*(.*?)[ \t]*$`)
)

// blogPageAliases is the whitelist of page aliases this server actually renders a route for.
//
// It is a whitelist rather than "whatever the note declares" on purpose: an unknown value must not
// silently mint a route nobody registered. A typo like `page: abuot` then simply leaves the note
// as an ordinary one, which is visible, instead of creating a page that is reachable only by
// guessing its URL.
//
// `friends` is registered as well. A friends page is an ordinary page note whose frontmatter
// carries the card list the page template renders; the route is the reader's landing place. A
// "blogroll" — the automatic discovery/aggregation feature — is still on hold, but it is not a
// prerequisite for a hand-curated friends page: the note is the only source, and there is no
// second notion of membership to build.
//
// blogPageAliases 是本服务端真正为其渲染路由的页面别名白名单。
//
// 用白名单而不是「笔记声明什么就是什么」是有意的：未知取值不可静默地造出一条没人注册过的路由。
// 写成 `page: abuot` 这样的错字，结果是这篇笔记仍是普通笔记——这是看得见的；
// 而造出一条只能靠猜 URL 才到达的页面，是看不见的。
//
// `friends` 同样已注册。友链页就是一篇普通页面笔记，卡片列表写在它的 frontmatter 里，
// 由页面模板渲染；路由给了读者落点。「博客圈」——那种自动发现与聚合的功能——仍在搁置，
// 但它不是手工维护友链页的前提：数据只来自笔记本身，不存在第二套「成员」定义。
var blogPageAliases = map[string]string{
	"about":   "关于",
	"friends": "友链",
}

// BlogPageAliases returns the page aliases in a stable order.
//
// The router registers exactly these routes, and it asks for them rather than repeating the names.
// Two lists would eventually disagree, and the failure mode of that disagreement is the bad one:
// a route for an alias the filter does not recognise, which removes a note from the article list
// and gives the reader nowhere to land.
//
// BlogPageAliases 以稳定顺序返回页面别名。
//
// 路由注册的正是这些别名，它来取而不是重抄一遍名字。两份名单早晚会不一致，而不一致的失败形态
// 恰恰是坏的那一个：出现「有路由但过滤器不认」的别名，把笔记从文章列表里拿走却不给读者落点。
func BlogPageAliases() []string {
	out := make([]string, 0, len(blogPageAliases))
	for k := range blogPageAliases {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// blogNotePage returns the declared page alias, or "" for an ordinary note.
// blogNotePage 返回声明的页面别名；普通笔记返回空串。
func blogNotePage(content string) string {
	block := frontmatterRegex.FindString(content)
	if block == "" {
		return ""
	}
	m := fmPageRegex.FindStringSubmatch(block)
	if m == nil {
		return ""
	}
	alias := strings.ToLower(strings.TrimSpace(m[1]))
	if _, ok := blogPageAliases[alias]; !ok {
		return ""
	}
	return alias
}

// blogNoteAvatar returns the avatar path declared in frontmatter, or "".
// blogNoteAvatar 返回 frontmatter 声明的头像路径，没有则为空串。
func blogNoteAvatar(content string) string {
	block := frontmatterRegex.FindString(content)
	if block == "" {
		return ""
	}
	m := fmAvatarRegex.FindStringSubmatch(block)
	if m == nil {
		return ""
	}
	return strings.Trim(strings.TrimSpace(m[1]), `"'`)
}

// blogNoteTitle returns the frontmatter `title`, or fallback when there is none.
//
// Only page notes consult this. Article titles keep coming from the file name, which is the
// behaviour every published note already has; switching articles over as well would retitle the 132
// notes in this vault that carry a `title:` field, and that is a visible change to someone else's
// site rather than part of adding a page. It belongs in its own decision.
//
// A page is different because its title is a name a reader sees as a heading — "关于" — while its
// file name is whatever the author called the file. Requiring the two to match would be asking the
// author to rename a file to control a heading.
//
// blogNoteTitle 返回 frontmatter 里的 `title`，没有时返回 fallback。
//
// 只有页面笔记会用它。文章标题仍取自文件名，也就是所有已发布笔记既有的一致行为；
// 把文章也一并改掉会让本仓库里 132 篇带 `title:` 字段的笔记换掉标题，
// 那是对别人站点的可见改动，而不是「加一个页面」的一部分。它应当单独决定。
//
// 页面不同：它的标题是读者当作标题看的名字——比如「关于」——而文件名只是作者当初给文件起的名字。
// 要求两者一致，等于让作者为了控制一个标题去改文件名。
func blogNoteTitle(content, fallback string) string {
	block := frontmatterRegex.FindString(content)
	if block == "" {
		return fallback
	}
	m := fmTitleRegex.FindStringSubmatch(block)
	if m == nil {
		return fallback
	}
	// Quotes are stripped because frontmatter writers add them freely and they are not part of
	// the title.
	//
	// 去掉引号：写 frontmatter 的人会随手加上它们，而它们不属于标题本身。
	t := strings.Trim(strings.TrimSpace(m[1]), `"'`)
	if t == "" {
		return fallback
	}
	return t
}

// blogNotePinned reads the `pinned:` key out of a note's frontmatter.
//
// Three spellings mean the same thing to an author and all three are accepted: a bare boolean
// (`pinned: true`), a number (`pinned: 10`, which pins harder than `pinned: 1`), and the YAML
// spellings people actually type (`yes`, `on`). A value that is none of those is treated as "not
// pinned" rather than as an error: layout metadata must never be able to break a page, and a
// typo'd pin is a missing pin, not a missing article.
//
// blogNotePinned 从笔记 frontmatter 里读出 `pinned:` 键。
//
// 作者眼里同一个意思有三种写法，三种都接受：裸布尔（`pinned: true`）、数字
// （`pinned: 10` 比 `pinned: 1` 钉得更硬），以及人们真的会敲的 YAML 写法（`yes`、`on`）。
// 三者都不是的值按「未置顶」处理而不是报错：排版元数据绝不能让页面出错，
// 而写错的置顶就是没有置顶，不是没有文章。
func blogNotePinned(content string) (pinned bool, weight int) {
	block := frontmatterRegex.FindString(content)
	if block == "" {
		return false, 0
	}
	raw := strings.Trim(strings.TrimSpace(frontmatterValue(block, fmPinnedRegex)), `"'`)
	if raw == "" {
		return false, 0
	}
	switch strings.ToLower(raw) {
	case "false", "no", "off", "0":
		return false, 0
	case "true", "yes", "on":
		return true, 1
	}
	if n, err := strconv.Atoi(raw); err == nil {
		if n > 0 {
			return true, n
		}
		return false, 0
	}
	return false, 0
}

// blogNoteOrder reads the `order:` key out of a note's frontmatter.
//
// ok is separate from the value because 0 is a perfectly good order — "put this first" — and a
// bare int cannot tell that apart from "this note declared nothing". A non-numeric value is
// ignored for the same reason a bad `pinned:` is: metadata must not be able to fail a render.
//
// blogNoteOrder 从笔记 frontmatter 里读出 `order:` 键。
//
// ok 与值分开返回，因为 0 是完全合法的排序号——「把它放最前」——而一个裸 int 无法把这种
// 情况与「这篇什么都没声明」区分开。非数字值被忽略，理由与写错的 `pinned:` 相同：
// 元数据不该有能力让一次渲染失败。
func blogNoteOrder(content string) (order int, ok bool) {
	block := frontmatterRegex.FindString(content)
	if block == "" {
		return 0, false
	}
	raw := strings.Trim(strings.TrimSpace(frontmatterValue(block, fmOrderRegex)), `"'`)
	if raw == "" {
		return 0, false
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false
	}
	return n, true
}

// blogNoteSummary reads the `summary:` key out of a note's frontmatter.
//
// A non-empty result replaces the generated excerpt everywhere the entry is used — the list card,
// the home entry, the archive, and the article's own preview — because those all read the same
// Summary field. The author wrote that line precisely because the first ninety characters of the
// body were not the sentence they wanted a reader to see.
//
// blogNoteSummary 从笔记 frontmatter 里读出 `summary:` 键。
//
// 非空结果会替换自动生成的摘录，作用于条目出现的每一处——列表卡片、首页条目、归档，
// 以及文章自己的预览——因为它们读的是同一个 Summary 字段。
// 作者写下那一行，正是因为正文的前九十个字不是他想让读者看到的那句话。
func blogNoteSummary(content string) string {
	block := frontmatterRegex.FindString(content)
	if block == "" {
		return ""
	}
	raw := strings.TrimSpace(frontmatterValue(block, fmSummaryRegex))
	if raw == "" {
		return ""
	}
	// Quoted values are unquoted, unquoted values are taken as written. Frontmatter writers add
	// quotes freely and they are not part of the sentence.
	//
	// 带引号的值去掉引号，不带引号的按原样使用。写 frontmatter 的人会随手加引号，
	// 而引号不属于那句话。
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		if unquoted, err := strconv.Unquote(raw); err == nil {
			return strings.TrimSpace(unquoted)
		}
	}
	if len(raw) >= 2 && raw[0] == '\'' && raw[len(raw)-1] == '\'' {
		return strings.TrimSpace(strings.ReplaceAll(raw[1:len(raw)-1], "''", "'"))
	}
	return raw
}

// BlogBreadcrumb is one step of the folder trail an article sits under.
//
// URL is cumulative: the second crumb of `（1）杏海无岸/修复笔记` points at
// /blog/c/杏海无岸/修复笔记, not at /blog/c/修复笔记. A breadcrumb whose middle step links to a
// page that does not exist is worse than no breadcrumb at all.
//
// BlogBreadcrumb 是文章所在目录链上的一步。
//
// URL 是累积的：`（1）杏海无岸/修复笔记` 的第二段指向 /blog/c/杏海无岸/修复笔记，
// 而不是 /blog/c/修复笔记。一个中间步骤链到不存在页面的面包屑，比没有面包屑更糟。
type BlogBreadcrumb struct {
	Name string
	URL  string
}

// BuildBlogBreadcrumbs turns a folder path into clickable crumbs.
//
// Each segment is normalized with blogSectionName, so the numbering people put in front of folder
// names (`（1）`, `3-`) is stripped exactly once, in the same place the section pages strip it. The
// URL is therefore the same string the section page matches on — a crumb cannot 404 while the
// section it names exists.
//
// blogSectionName never returns an empty string (it falls back to 未分类), so a folder named only
// `（1）` still produces a crumb that resolves.
//
// BuildBlogBreadcrumbs 把目录路径变成可点击的面包屑。
//
// 每一段都用 blogSectionName 归一化，因此人们写在目录名前的编号（`（1）`、`3-`）只被剥一次，
// 而且剥在版块页剥它的同一个地方。于是 URL 与版块页匹配的字符串完全一致——
// 只要它指名的版块存在，面包屑就不可能 404。
//
// blogSectionName 从不返回空串（会回退到「未分类」），因此一个只叫 `（1）` 的目录
// 仍然产出一个能解析到的面包屑。
func BuildBlogBreadcrumbs(folderPath string) []BlogBreadcrumb {
	p := strings.ReplaceAll(folderPath, "\\", "/")
	p = strings.Trim(p, "/")
	if p == "" || p == "." {
		return nil
	}
	segs := strings.Split(p, "/")
	out := make([]BlogBreadcrumb, 0, len(segs))
	names := make([]string, 0, len(segs))
	for _, seg := range segs {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		names = append(names, blogSectionName(seg))
		var b strings.Builder
		b.WriteString("/blog/c")
		for _, name := range names {
			b.WriteByte('/')
			b.WriteString(url.PathEscape(name))
		}
		out = append(out, BlogBreadcrumb{Name: names[len(names)-1], URL: b.String()})
	}
	return out
}

// BlogSectionDisplayName normalizes one folder name the way the section pages do.
//
// It exists so the routers package can label a section without re-implementing the numbering
// rules: two copies of that regex set would eventually disagree, and the visible symptom would be
// a "next section" label that names a section the URL does not open.
//
// BlogSectionDisplayName 按版块页的方式归一化单个目录名。
//
// 它存在是为了让 routers 包不必重新实现编号规则就能给栏目起名：两份正则早晚会不一致，
// 而可见的症状会是「下一栏目」的名字指向一个 URL 打不开的栏目。
func BlogSectionDisplayName(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return blogRootSectionLabel
	}
	return blogSectionName(raw)
}

// blogNavName renders a folder path into a short group label.
// blogNavName 把目录路径渲染成简短的导航分组名。
func blogNavName(dir string) string {
	if dir == "" || dir == "." || dir == "/" {
		return "根目录"
	}
	return filepath.Base(dir)
}

// blogNaturalLess compares two labels with numeric awareness, so "9." sorts before "10."
// instead of after it. Plain lexicographic order puts "10." before "2." — which is exactly the
// ordering bug seen in the sidebar.
//
// blogNaturalLess 按自然顺序比较两个标题，使「9.」排在「10.」之前而不是之后。
// 纯字典序会把「10.」排在「2.」前面，这正是侧栏里出现的排序问题。
func blogNaturalLess(a, b string) bool {
	ra, rb := []rune(a), []rune(b)
	i, j := 0, 0
	for i < len(ra) && j < len(rb) {
		ca, cb := ra[i], rb[j]
		if unicode.IsDigit(ca) && unicode.IsDigit(cb) {
			si, sj := i, j
			for i < len(ra) && unicode.IsDigit(ra[i]) {
				i++
			}
			for j < len(rb) && unicode.IsDigit(rb[j]) {
				j++
			}
			na := strings.TrimLeft(string(ra[si:i]), "0")
			nb := strings.TrimLeft(string(rb[sj:j]), "0")
			// Fewer digits after stripping leading zeros ⇒ smaller number.
			// 去掉前导零后位数少的一侧数值更小。
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			continue
		}
		if ca != cb {
			return ca < cb
		}
		i++
		j++
	}
	return (len(ra) - i) < (len(rb) - j)
}

// blogHomeSource is the intermediate view of one published note.
// blogHomeSource 单篇已发布笔记的中间视图。
type blogHomeSource struct {
	NoteID    int64
	VaultID   int64
	Vault     string
	Path      string
	PathHash  string
	Title     string
	Slug      string
	Content   string
	MTime     int64
	CreatedAt string
	Summary   string
	Words     int
	// Page is the page alias this note declares ("about" / "friends"), or "" for an article.
	// The list is built once and then filtered — it is not dropped here — because transclusion
	// must still be able to embed a page into another note.
	//
	// Page 是这篇笔记声明的页面别名（"about" / "friends"），文章为空串。
	// 在这里只是标记而不是剔除：转写仍需要能把一张页面嵌入到别的笔记里。
	Page string
	// Avatar is the frontmatter avatar path; only meaningful for pages.
	// Avatar 是 frontmatter 里声明的头像路径，仅对页面有意义。
	Avatar string
	// Cover is the author-declared cover, already resolved to a served URL, or nil when the note
	// declares none or the file cannot be found.
	//
	// Cover 是作者声明的封面，已经解析为可访问的 URL；没有声明或文件找不到时为 nil。
	Cover *blogCover
	// Locked records that the share is password-protected. Such a share must never reach a public
	// page; loadBlogSources already drops it, and this field lets each consumer re-check the
	// invariant on its own instead of trusting the loader.
	//
	// Locked 记录该分享受密码保护。这类分享绝不能进入公开页面；loadBlogSources 已经丢弃它，
	// 而这个字段让每个消费者可以自行复查这条不变量，而不是信任加载器。
	Locked bool
	// Pinned / PinWeight / HasOrder / Order are the author's layout controls, parsed once here so
	// the home page, the list pages and the folder tree all read the same numbers.
	//
	// 排版控制：Pinned / PinWeight / HasOrder / Order。在这里解析一次，
	// 使首页、列表页与目录树读到的是同一组数字。
	Pinned    bool
	PinWeight int
	HasOrder  bool
	Order     int
}

// loadBlogSources resolves every published note the blog may render.
//
// Shared by the home page and the article page: both need the same source list (path, title,
// slug, summary, tags), and duplicating the filter/dedup rules in two places is how the two
// pages would eventually disagree about what is published.
//
// loadBlogSources 解析博客可渲染的全部已发布笔记。
// 首页与文章页共用：两者都需要同一份来源清单（路径、标题、slug、摘要、标签），
// 而把过滤与去重规则抄两份，正是两个页面日后对「什么算已发布」产生分歧的原因。
func (s *shareService) loadBlogSources(ctx context.Context, uid int64) ([]*blogHomeSource, map[string]int, error) {
	shares, err := s.repo.ListByUID(ctx, uid, "created_at", "desc", 0, blogMaxShares)
	if err != nil {
		return nil, nil, err
	}

	vaultNames := make(map[int64]string)
	sources := make([]*blogHomeSource, 0, len(shares))
	seenPath := make(map[string]struct{})
	// tagCount is kept in the signature because the source cache and every caller read it, but
	// nothing fills it any more: the tag cloud was removed from every template, and parsing
	// frontmatter plus inline #tags for every note was a measurable slice of the cold render.
	//
	// tagCount 保留在签名里，因为来源缓存与每个调用方都会读它，但已经没有任何东西填充它：
	// 标签云已从所有模板移除，而为每篇笔记解析 frontmatter 与行内 #标签 在冷渲染里占了可观的一块。
	tagCount := make(map[string]int)

	for _, sh := range shares {
		// A password-protected share is a private single-page share: its reader proved they know
		// the password. The blog is unauthenticated by definition, so such a share must never be
		// listed or rendered here — not even as a title. The check is written out explicitly
		// rather than delegated to a helper so this file on its own guarantees zero leakage.
		//
		// 带密码的分享是私密的单页分享：它的读者证明过自己知道密码。博客按定义是无认证的，
		// 因此这类分享绝不能在这里被列出或渲染——连标题都不行。这里把判断直接写出来而不是
		// 委托给辅助函数，使这个文件本身就能保证零泄露。
		if !s.isShareUsable(sh) || sh.ResType != "note" || strings.TrimSpace(sh.Password) != "" {
			continue
		}
		note, err := s.noteRepo.GetByID(ctx, sh.ResID, uid)
		if err != nil || note == nil || note.Action == "delete" {
			continue
		}
		// A `_栏目说明.md` is metadata for its folder, not an article. It is normally unshared;
		// this guard keeps an accidental folder-level share from turning it into a card.
		//
		// `_栏目说明.md` 是目录的元数据，不是文章。它通常不分享；这道守卫防止
		// 「分享整个文件夹」把它变成一张卡片。
		if blogIsSectionNote(note.Path) {
			continue
		}
		// Same de-duplication rule as the index list: one entry per source path.
		// 与索引列表相同的去重规则：同一来源路径只保留一条。
		if _, dup := seenPath[note.Path]; dup {
			continue
		}
		seenPath[note.Path] = struct{}{}

		name, ok := vaultNames[note.VaultID]
		if !ok {
			if v, e := s.vaultRepo.GetByID(ctx, note.VaultID, uid); e == nil && v != nil {
				name = v.Name
			} else {
				name = "默认仓库"
			}
			vaultNames[note.VaultID] = name
		}

		// The entry list renders a per-note date, and CreatedAt is the one field the home page
		// never populated: the template guards the date span with {{if .CreatedAt}}, so the
		// date was silently absent from every entry while the index list showed it correctly.
		//
		// 条目列表会渲染每篇笔记的日期，而 CreatedAt 正是首页唯一从未填充的字段：
		// 模板用 {{if .CreatedAt}} 守卫日期标签，因此该日期在每条记录上都静默缺失，
		// 而索引列表却显示正常。
		createdAt := ""
		if !sh.CreatedAt.IsZero() {
			createdAt = sh.CreatedAt.Format("2006-01-02")
		}

		// Layout metadata is read before the source is built so the summary override can replace
		// the generated excerpt in one place. Everything downstream — the card, the home entry,
		// the archive, the preview — reads this one Summary field.
		//
		// 排版元数据在构建来源之前读出，摘要覆盖因此只发生在一处。下游的卡片、首页条目、
		// 归档与预览读的都是这同一个 Summary 字段。
		pinned, pinWeight := blogNotePinned(note.Content)
		order, hasOrder := blogNoteOrder(note.Content)
		summary := blogPlainText(note.Content, 90)
		if custom := blogNoteSummary(note.Content); custom != "" {
			summary = custom
		}

		src := &blogHomeSource{
			NoteID:   note.ID,
			VaultID:  note.VaultID,
			Vault:    name,
			Path:     note.Path,
			PathHash: note.PathHash,
			Title:    strings.TrimSuffix(filepath.Base(note.Path), ".md"),
			Slug:     s.BuildLocalShortLink(uid, sh.ID),
			Content:  note.Content,
			// MTime is the best file timestamp available, used as the date fallback when the
			// share record carries no CreatedAt (see blogNoteDate): CreatedAt — the share's own
			// date — is the article date the entries, the about card and the heat map all show,
			// while a note without one is attributed to the day its file was created (Ctime),
			// then last modified (Mtime), then imported (updated_timestamp).
			//
			// Not every note has a usable file time: updated_timestamp is written by the sync
			// pipeline and can collapse onto the days the vault was first ingested, which is why
			// it is the last resort rather than the first.
			//
			// MTime 是可用的最佳文件时间戳，仅在分享记录没有 CreatedAt 时作为日期回退
			// （见 blogNoteDate）：CreatedAt——分享记录自带的日期——才是条目、关于卡与热力图
			// 统一显示的文章日期；没有它的笔记则归到文件创建日（Ctime），
			// 其次最后修改日（Mtime），最后才是导入日（updated_timestamp）。
			//
			// 并非每条记录都有可用的文件时间：updated_timestamp 由同步管线写入，
			// 可能坍缩到仓库首次导入的那几天，所以它只作最后的兜底。
			MTime:     firstNonZero(note.Ctime, note.Mtime, note.UpdatedTimestamp),
			CreatedAt: createdAt,
			Summary:   summary,
			Words:     blogCountChars(note.Content),
			Page:      blogNotePage(note.Content),
			Avatar:    blogNoteAvatar(note.Content),
			Locked:    strings.TrimSpace(sh.Password) != "",
			Pinned:    pinned,
			PinWeight: pinWeight,
			HasOrder:  hasOrder,
			Order:     order,
		}

		// Cover resolution is deliberately best-effort and silent: a note whose cover points at
		// a deleted file renders exactly like a note that never had one. Making this fatal would
		// let a stray frontmatter line take the whole home page down.
		//
		// 封面解析刻意是尽力而为且静默的：封面指向一个已删除文件的笔记，表现与从未设置封面的
		// 笔记完全相同。让这里变成致命错误，等于允许一行手滑的 frontmatter 打掉整个首页。
		if ref, cover := parseBlogCover(note.Content, note.Path); cover != nil {
			if file, cerr := s.resolveBlogCoverFile(ctx, uid, note.VaultID, note.Path, ref); cerr == nil && file != nil {
				if s.ensureCoverResource(ctx, uid, sh, file) {
					if token, terr := s.tokenManager.ShareGenerate(sh.ID, uid, sh.Resources); terr == nil {
						cover.URL = buildSharedFileAPIURL(file.ID, token, "")
						src.Cover = cover
					}
				}
			}
		}

		sources = append(sources, src)
	}

	return sources, tagCount, nil
}

// articlesOnly drops page notes from a source list.
//
// Every "an article" question in this file — the entry list, the word count, the activity heat map,
// the folder tree, the graph, and (through home.Entries) the feed — is derived from this list, so
// filtering here is what keeps them consistent. Filtering at each consumer instead would be nine
// places to forget, and the symptom of forgetting one is a résumé appearing where an article
// belongs.
//
// 从来源清单里剔除页面笔记。
//
// 本文件里每一处「一篇文章」的问题——条目列表、字数统计、活跃度热力图、目录树、图谱，
// 以及（经由 home.Entries）订阅源——都从这份清单派生，因此在这一处过滤就是它们保持一致的原因。
// 改成在每个消费处各自过滤，等于留下九处会被忘掉的地方，而忘掉一处的表现是
// 简历出现在了本该是文章的位置上。
func articlesOnly(sources []*blogHomeSource) []*blogHomeSource {
	out := make([]*blogHomeSource, 0, len(sources))
	for _, src := range sources {
		if src.Page != "" {
			continue
		}
		out = append(out, src)
	}
	return out
}

// pageNote returns the single published note carrying the given page alias.
//
// More than one note may declare the same alias. The most recently modified one wins, and the
// caller is told how many others exist so the settings page can say so — silently picking one is
// how an author edits the wrong file and sees nothing change.
//
// pageNote 返回带有指定页面别名的那一篇已发布笔记。
//
// 可能有不止一篇笔记声明同一个别名。此时取最近修改的那一篇，并把其余的篇数回报给调用者，
// 以便设置页说明这件事——静默取一篇，正是作者改了另一篇却看不到任何变化的原因。
func pageNote(sources []*blogHomeSource, alias string) (*blogHomeSource, int) {
	var best *blogHomeSource
	count := 0
	for _, src := range sources {
		if src.Page != alias {
			continue
		}
		count++
		if best == nil || src.MTime > best.MTime {
			best = src
		}
	}
	return best, count
}

// GetBlogHome assembles every dataset the blog home page renders.
//
// It no longer builds the knowledge graph or the tag cloud. The card page renders neither, and
// both were the expensive half of the assembly: one outlink query per published note plus a
// 1100-iteration force layout, and a frontmatter/inline-tag parse per note. The graph now lives
// behind GetGlobalBlogGraph, which only /blog/graph?scope=global calls.
//
// publishedOnly and maxNodes are kept in the signature because the ShareService interface and
// its callers still pass them; this function ignores both. Removing them is a separate change
// that would touch the interface file owned by another workstream.
//
// GetBlogHome 组装博客首页所需的全部数据。
//
// 它不再构建知识图谱或标签云。名片页两者都不渲染，而它们正是这套组装里昂贵的另一半：
// 每篇已发布笔记一次出链查询加 1100 轮力导向布局，以及每篇笔记一次 frontmatter/行内标签解析。
// 图谱现在住在 GetGlobalBlogGraph 后面，只有 /blog/graph?scope=global 会调用它。
//
// publishedOnly 与 maxNodes 保留在签名里，因为 ShareService 接口与它的调用方仍在传；
// 本函数忽略两者。移除它们是一次单独的改动，会触及其他工作线拥有的接口文件。
func (s *shareService) GetBlogHome(ctx context.Context, uid int64, baseURL string, publishedOnly bool, maxNodes int) (*dto.BlogHomeDTO, error) {
	_ = publishedOnly
	_ = maxNodes
	all, _, err := s.blogSources(ctx, uid)
	if err != nil {
		return nil, err
	}
	// Page notes are pages, not articles: they leave the entry list, the word count, the folder
	// tree and the heat map here, and the feed follows because it is built from Entries. They
	// remain reachable at their alias route.
	//
	// The knowledge graph is deliberately not assembled here any more. It needed one outlink
	// query per published note (125 on the reference vault) and a 1100-iteration force layout,
	// and the card page renders neither: it is a name card, not a dashboard. The graph now lives
	// behind GetGlobalBlogGraph, which only /blog/graph?scope=global calls.
	//
	// 页面笔记是「页面」而不是「文章」：它们在这里离开条目列表、字数统计、目录树与热力图，
	// 而订阅源因为是按 Entries 构建的，也随之排除。它们仍可在别名路由上访问。
	//
	// 知识图谱刻意不再在这里组装。它需要为每篇已发布笔记发一次出链查询（参照仓库上是 125 次）
	// 并做 1100 轮力导向布局，而名片页两者都不渲染：它是一张名片，不是仪表盘。
	// 图谱现在住在 GetGlobalBlogGraph 后面，只有 /blog/graph?scope=global 会调用它。
	sources := articlesOnly(all)

	home := &dto.BlogHomeDTO{
		HomeURL: strings.TrimRight(baseURL, "/") + "/blog",
		// Nav.Pages is filled from `all`, not from the filtered `sources`: the top bar's page
		// entries are exactly the notes that the article list just dropped.
		//
		// Nav.Pages 取自 `all` 而不是过滤后的 `sources`：顶栏的页面入口，
		// 正是文章列表刚刚剔除掉的那些笔记。
		Nav: &dto.BlogNavDTO{
			Tree:  []dto.BlogNavNode{},
			Total: len(sources),
			Pages: blogPageLinks(all),
		},
		Entries: make([]*dto.BlogEntryDTO, 0, len(sources)),
		// Tags are no longer derived on the read path. The tag cloud was removed from every
		// template, and parsing frontmatter plus inline #tags for every note was a measurable
		// slice of the cold render. The DTO field stays for compatibility and is empty.
		//
		// 标签不再在读取路径上推导。标签云已从所有模板移除，而为每篇笔记解析 frontmatter 与
		// 行内 #标签 在冷渲染里占了可观的一块。DTO 字段为兼容保留，值为空。
		Tags:  []*dto.BlogTagDTO{},
		Stats: &dto.BlogStatsDTO{Notes: len(sources)},
	}

	// ── Entries, folder tree, activity heat map, stats ──
	// ── 条目、目录树、活跃度热力图、统计 ──
	root := &blogTreeNode{name: "", children: map[string]*blogTreeNode{}}
	// Per-article dates — the hero's "last updated", the about card's date, the day counts and the
	// heat map — are the article date (CreatedAt, see blogNoteDate), not the file's mtime. That is
	// what keeps one note from appearing under two dates on one page.
	//
	// The day counter is the exception, deliberately: it measures blog history, so it starts from
	// the earliest file timestamp (earliestMTime), not from the share record. Share records only
	// begin when the site went live, while the vault's files reach further back.
	//
	// 逐篇日期——hero 的「最后更新」、关于卡的日期、按天计数与热力图——取文章日期
	// （CreatedAt，见 blogNoteDate），而不是文件 mtime；同一篇笔记才不会在同一页上出现两个日期。
	//
	// 站龄是刻意的例外：它度量的是博客历史，因此从最早的文件时间戳（earliestMTime）起算，
	// 而不是从分享记录起算——分享记录从站点上线才开始，而仓库文件的历史更早。
	var earliestDate, latestDate string
	var earliestMTime int64
	dayCount := map[string]int{}

	for _, src := range sources {
		initial, hue := blogEntryInitial(src.Title)
		home.Entries = append(home.Entries, &dto.BlogEntryDTO{
			Slug:       src.Slug,
			Title:      src.Title,
			Path:       src.Path,
			Summary:    src.Summary,
			Words:      src.Words,
			CreatedAt:  src.CreatedAt,
			Vault:      src.Vault,
			Cover:      blogCoverDTO(src.Cover),
			Initial:    initial,
			InitialHue: hue,
			Pinned:     src.Pinned,
			PinWeight:  src.PinWeight,
			HasOrder:   src.HasOrder,
			Order:      src.Order,
		})
		home.Stats.Words += src.Words
		if src.MTime > 0 && (earliestMTime == 0 || src.MTime < earliestMTime) {
			earliestMTime = src.MTime
		}
		if date := blogNoteDate(src.CreatedAt, src.MTime); date != "" {
			dayCount[date]++
			if earliestDate == "" || date < earliestDate {
				earliestDate = date
			}
			if date > latestDate {
				latestDate = date
			}
		}

		// Insert the note into the folder tree one path segment at a time, so the sidebar can
		// render genuine nesting instead of a flat list of top-level groups.
		// 按路径逐级插入目录树，让侧栏能渲染真正的层级嵌套，而不是平铺的一层分组。
		blogTreeInsert(root, src.Path, src.Title, src.Slug, src.HasOrder, src.Order)
	}

	// Only the tree is written back here. The constructor above already filled Nav.Pages from
	// `all`; replacing the whole struct discarded them, which is why the home page's top bar had
	// no page entries while the article page — which reads GetBlogNav — had them.
	//
	// 这里只写回目录树。上面构造时已经从 `all` 填好了 Nav.Pages；
	// 整个替换结构体会把它们丢掉——这正是首页顶栏没有页面入口、
	// 而文章页（读的是 GetBlogNav）却有的原因。
	//
	// The entry list is ordered by the author's own controls before it leaves this function: the
	// list pages slice this slice directly, so sorting here is what makes a pinned note lead
	// /blog/all and a section page without re-sorting in three callers. The sort is stable and
	// only compares pin weight and explicit order, so everything else keeps the recency order the
	// share list arrived in — which is what the card page's "latest" strip and the feed rely on.
	//
	// 条目清单在离开本函数之前先按作者的控制排一次：列表页直接切这份切片，
	// 因此在这里排序就让置顶笔记领衔 /blog/all 与版块页，而不必在三个调用方各排一遍。
	// 排序是稳定的，且只比较置顶权重与显式排序号，其余条目保持分享列表到达时的先后，
	// 而这正是名片页「最新」条与订阅源所依赖的顺序。
	blogSortByPinnedOrder(home.Entries)

	home.Nav.Tree = root.toDTO()
	home.Nav.Total = len(sources)
	// The heat map windows on the earliest article date, parsed back into a midnight timestamp in
	// Local — the same wall clock its labels are formatted in. This is deliberately different from
	// the day counter above: the day counter measures file history (earliestMTime), while the
	// calendar measures article dates shared with the entry and about cards.
	//
	// 热力图以最早的文章日期定窗口，并解析回本地时区的零点时间戳——
	// 与它标签格式化所用的同一套壁钟时间。这与上面的站龄刻意不同：
	// 站龄看文件历史（earliestMTime），日历看与条目卡、关于卡共用的文章日期。
	earliestMS := int64(0)
	if earliestDate != "" {
		if d, err := time.ParseInLocation("2006-01-02", earliestDate, time.Local); err == nil {
			earliestMS = d.UnixMilli()
		}
	}
	home.Activity = buildActivity(dayCount, earliestMS, 14, 53)

	// ── Sections, card identity, day counter ──
	// ── 版块、名片身份、天数 ──
	//
	// Sections come from the tree that was just built, so the dropdown, the rail and the sidebar
	// all describe the same taxonomy by construction.
	//
	// 版块取自刚刚建好的这棵树，因此下拉、右栏与侧栏在构造上就描述同一套分类。
	home.Sections = buildBlogSections(home.Nav.Tree)

	// Recommendations: folders ranked by recent change, not articles ranked by likes.
	//
	// The card page stands at the top of the taxonomy, so it recommends first-level sections. The
	// rail then steps down with the reader: /blog/c/<section> asks for that section's children.
	// Both come from the same aggregator, so the two levels cannot disagree about what exists.
	//
	// 推荐：按最近变更排序的文件夹，而不是按点赞排序的文章。
	//
	// 名片页站在分类的顶层，因此它推荐一级版块。右栏随读者逐级下降：
	// /blog/c/<版块> 要的是那个版块的子目录。两者出自同一个聚合函数，
	// 因此这两层对「存在什么」不会各说一套。
	//
	// Descriptions come from the vault, not from a map in this package: every folder may carry
	// its own `_栏目说明.md`, which is also what the Obsidian command edits.
	//
	// 说明来自仓库，而不是本包里的 map：每个目录都可以带自己的 `_栏目说明.md`，
	// 也就是 Obsidian 命令编辑的那份笔记。
	home.SectionDescs = s.loadBlogSectionDescs(ctx, uid)
	home.Recs = blogAggregateSections(home.Entries, "", 1, blogRecLimit, home.SectionDescs)

	// The day counter is blog history, not share history: it starts from the earliest file
	// timestamp, because share records only begin when the site went live while the vault's files
	// reach further back. Article dates still drive Stats.Updated, the day counts and the heat map.
	//
	// 站龄是博客的历史，不是分享的历史：起点取最早的文件时间戳，
	// 因为分享记录从站点上线才开始，而仓库文件的历史更早。
	// 文章日期仍用于 Stats.Updated、按天计数与热力图。
	if earliestMTime > 0 {
		start := time.UnixMilli(earliestMTime)
		home.Stats.Since = start.Format("2006-01-02")
		home.Stats.DaysOnline = int(time.Since(start).Hours() / 24)
	}

	// The card page identity is parsed out of the résumé page note. A missing note leaves Profile
	// nil and the template omits the whole block rather than rendering an empty shell.
	//
	// 名片身份从简历页笔记解析。缺这篇笔记时 Profile 为 nil，模板整块省略，而不是渲染一个空壳。
	// The card page identity is parsed out of the résumé page note. It must look in `all`, not in
	// `sources`: the line above deliberately drops page notes from the article set, so the filtered
	// slice can never contain the note this is looking for. A missing note leaves Profile nil and
	// the template omits the whole block rather than rendering an empty shell.
	//
	// 名片身份从简历页笔记解析。它必须在 `all` 里找，而不是 `sources`：上一行有意把页面笔记
	// 从文章集合里剔掉，因此过滤后的切片永远不可能包含它要找的那篇笔记。
	// 缺这篇笔记时 Profile 为 nil，模板整块省略，而不是渲染一个空壳。
	if about, _ := pageNote(all, "about"); about != nil {
		home.Profile = parseBlogProfile(about.Content)
		feed := strings.TrimRight(baseURL, "/") + "/blog/rss.xml"
		home.Pills = blogProfilePills(home.Profile, feed)
	}

	home.Stats.Folders = root.folderCount()
	home.Stats.WordsText = blogCountText(home.Stats.Words)
	if home.Stats.Notes > 0 {
		home.Stats.AvgWords = home.Stats.Words / home.Stats.Notes
	}
	if latestDate != "" {
		home.Stats.Updated = latestDate
	}

	return home, nil
}

// GetGlobalBlogGraph builds the whole-site knowledge graph.
//
// It is the only caller of the per-note outlink query and the force layout now that the card
// page no longer assembles a graph. /blog/graph?scope=global asks for it on demand, and the
// result is cached by the router's render cache, so the cost is paid when a reader actually
// opens the graph layer rather than on every visit to the home page.
//
// publishedOnly keeps the graph scoped to notes that are themselves published; when it is
// false, links to unpublished notes become anonymous nodes so connectivity is visible without
// leaking a title.
//
// GetGlobalBlogGraph 构建全站知识图谱。
//
// 名片页不再组装图谱之后，它是逐篇出链查询与力导向布局的唯一调用方。
// /blog/graph?scope=global 按需索取，结果由路由层的渲染缓存缓存，因此代价只在读者真正打开
// 图谱浮层时支付，而不是每次访问首页都支付。
//
// publishedOnly 把图谱限制在本身已发布的笔记上；为 false 时，指向未发布笔记的链接会变成
// 匿名节点，使连接关系可见而不泄露标题。
func (s *shareService) GetGlobalBlogGraph(ctx context.Context, uid int64, publishedOnly bool, maxNodes int) (*dto.BlogGraphDTO, error) {
	all, _, err := s.blogSources(ctx, uid)
	if err != nil {
		return nil, err
	}
	sources := articlesOnly(all)

	byHash := make(map[string]*blogHomeSource, len(sources))
	for _, src := range sources {
		if src.PathHash != "" {
			byHash[src.PathHash] = src
		}
		// A wiki link is usually written as `[[note]]` or `[[folder/note]]` rather than as
		// the full vault path, and it never carries the .md extension. The link table stores
		// that raw text, so matching on src.PathHash alone resolved almost nothing — measured
		// on this vault, 13 of 4666 link rows. Indexing every suffix variation lets a link
		// resolve regardless of how much of the path its author typed.
		//
		// wiki 链接通常写成 `[[笔记]]` 或 `[[文件夹/笔记]]`，而不是完整仓库路径，并且从不
		// 带 .md 后缀。链接表存的就是这段原始文本，所以只按 src.PathHash 匹配几乎解析不出
		// 任何东西——实测本仓库 4666 条链接里只有 13 条。把每个后缀变体都索引进去，作者
		// 写了多少层路径都能解析到同一篇笔记。
		for _, variation := range util.GeneratePathVariations(src.Path) {
			h := util.EncodeHash32(variation)
			if h == "" {
				continue
			}
			if _, exists := byHash[h]; !exists {
				byHash[h] = src
			}
		}
	}

	graphEdges := make([]*dto.BlogGraphEdge, 0, 256)
	graphNodes := make(map[int64]*dto.BlogGraphNode, len(sources))
	extras := make(map[string]*dto.BlogGraphNode)

	for _, src := range sources {
		graphNodes[src.NoteID] = &dto.BlogGraphNode{
			ID:    "n" + itoa(src.NoteID),
			Label: src.Title,
			URL:   "/blog/" + src.Slug,
			Lit:   true,
		}
	}

	for _, src := range sources {
		if s.noteLinkRepo == nil {
			break
		}
		out, err := s.noteLinkRepo.GetOutlinks(ctx, src.NoteID, uid)
		if err != nil {
			continue
		}
		seenTargets := make(map[string]struct{}, len(out))
		for _, l := range out {
			if l.IsEmbed {
				continue // 嵌入不算知识关联 / embeds are not knowledge links
			}
			target, ok := byHash[l.TargetPathHash]
			var targetID string
			if ok {
				if target.NoteID == src.NoteID {
					continue // 自链不计入图谱边 / skip self-links
				}
				targetID = "n" + itoa(target.NoteID)
				if _, dup := seenTargets[targetID]; dup {
					continue
				}
				seenTargets[targetID] = struct{}{}
			} else if publishedOnly {
				continue // 目标未发布：不出现在公开图谱里 / target not published
			} else {
				// Unpublished neighbour: keep the node anonymous (label withheld) so the
				// graph shows connectivity without leaking any unshared title.
				// 未发布的邻居：保留为匿名节点（不给标题），让图谱体现连接关系但不泄露未分享标题。
				key := "x_" + l.TargetPathHash
				if _, seen := extras[key]; !seen {
					extras[key] = &dto.BlogGraphNode{
						ID:  "x" + l.TargetPathHash,
						Lit: false,
						Deg: 0,
						URL: "",
					}
					extras[key].Label = "未公开笔记"
				}
				targetID = extras[key].ID
				if _, dup := seenTargets[targetID]; dup {
					continue
				}
				seenTargets[targetID] = struct{}{}
			}
			graphEdges = append(graphEdges, &dto.BlogGraphEdge{
				Source: "n" + itoa(src.NoteID),
				Target: targetID,
			})
		}
	}

	nodes := make([]*dto.BlogGraphNode, 0, len(graphNodes)+len(extras))
	for _, n := range graphNodes {
		nodes = append(nodes, n)
	}
	if !publishedOnly {
		for _, n := range extras {
			nodes = append(nodes, n)
		}
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })

	truncated := false
	if maxNodes > 0 && len(nodes) > maxNodes {
		nodes = nodes[:maxNodes]
		truncated = true
		keep := make(map[string]struct{}, len(nodes))
		for _, n := range nodes {
			keep[n.ID] = struct{}{}
		}
		kept := graphEdges[:0]
		for _, e := range graphEdges {
			if _, a := keep[e.Source]; !a {
				continue
			}
			if _, b := keep[e.Target]; !b {
				continue
			}
			kept = append(kept, e)
		}
		graphEdges = kept
	}

	deg := make(map[string]int, len(nodes))
	for _, e := range graphEdges {
		deg[e.Source]++
		deg[e.Target]++
	}
	for _, n := range nodes {
		n.Deg = deg[n.ID]
	}

	// A roomier canvas than the first pass used: captions need horizontal room, and the
	// three-column layout gives the graph roughly this aspect ratio.
	// 画布比初版更宽敞：标签需要横向空间，三栏布局给图谱的也正是这个比例。
	const gw, gh = 1120, 760
	// Guard: maxNodes == 0 means the caller supplied no budget. Without this check a caller
	// that only wants the page to render still pays for an O(n²) relaxation across every node
	// in the vault — including the anonymous nodes minted for unpublished neighbours.
	//
	// 守护：maxNodes == 0 表示调用方没有给出预算。缺少这道判断，只想把页面渲染出来的调用方
	// 仍会为仓库中每个节点（含为未发布邻居铸造的匿名节点）付一次 O(n²) 松弛的代价。
	if maxNodes > 0 {
		layoutGraph(nodes, graphEdges, gw, gh, 1100)
	}

	return &dto.BlogGraphDTO{
		Nodes:         nodes,
		Edges:         graphEdges,
		Width:         gw,
		Height:        gh,
		Truncated:     truncated,
		PublishedOnly: publishedOnly,
	}, nil
}

// LoadGlobalBlogGraph is the router-facing bridge to GetGlobalBlogGraph.
//
// The router holds a ShareService interface value, and the interface file belongs to another
// workstream in this change, so the method is reached through a type assertion here instead of
// widening the interface for one caller.
//
// LoadGlobalBlogGraph 是路由层调用 GetGlobalBlogGraph 的桥。
//
// 路由层持有 ShareService 接口值，而接口文件属于本次改动中的另一条工作线，因此这里用类型断言
// 触达方法，而不是为一个调用方拓宽接口。
func LoadGlobalBlogGraph(svc ShareService, ctx context.Context, uid int64, publishedOnly bool, maxNodes int) (*dto.BlogGraphDTO, error) {
	s, ok := svc.(*shareService)
	if !ok || s == nil {
		return nil, code.ErrorShareNotFound
	}
	return s.GetGlobalBlogGraph(ctx, uid, publishedOnly, maxNodes)
}

// GetBlogNav returns only the folder navigation tree.
//
// The article page renders the same sidebar as the home page but none of its other datasets.
// It used to call GetBlogHome with maxNodes=0 and publishedOnly=false purely to reach Nav.Tree,
// which meant every article view re-ran the full home assembly: two N+1 query passes (note
// lookups and per-note outlinks), the force-directed layout, the heat map and the tag cloud —
// and it built anonymous nodes for unpublished notes even though the page shows no graph.
//
// GetBlogNav 只返回目录导航树。
// 文章页渲染的侧栏与首页相同，但不需要首页的其它数据集。此前它调用 GetBlogHome
// 并传 maxNodes=0、publishedOnly=false，只为拿到 Nav.Tree —— 于是每次打开文章都会重跑一遍
// 完整的首页组装：两轮 N+1 查询（笔记查找与逐篇出链）、力导向布局、热力图与标签云；
// 并且即使该页根本不显示图谱，也会为未发布笔记创建匿名节点。
func (s *shareService) GetBlogNav(ctx context.Context, uid int64) (*dto.BlogNavDTO, error) {
	all, _, err := s.blogSources(ctx, uid)
	if err != nil {
		return nil, err
	}
	// The nav tree is a table of contents for articles, so page notes stay out of it.
	// 目录树是文章的目录，因此页面笔记不进其中。
	sources := articlesOnly(all)
	root := &blogTreeNode{name: "", children: map[string]*blogTreeNode{}}
	for _, src := range sources {
		blogTreeInsert(root, src.Path, src.Title, src.Slug, src.HasOrder, src.Order)
	}
	tree := root.toDTO()
	return &dto.BlogNavDTO{
		Tree:  tree,
		Total: len(sources),
		// Pages ride along because this function has already read every published note: listing
		// them here costs nothing extra, while a separate call would re-read the whole set on
		// every article view just to find out whether a résumé exists.
		//
		// 页面入口随它一起返回，因为这个函数已经读过全部已发布笔记：在这里列出它们不额外花钱，
		// 而单独再查一次，会在每次文章浏览时为「有没有简历」这件事把整份清单重读一遍。
		Pages: blogPageLinks(all),
		// Sections are derived from the tree that was just built, exactly as GetBlogHome does it.
		// That is what keeps the top bar's dropdown and the mobile drawer describing one taxonomy:
		// a caller that assembles its own list from a different source can offer a folder the tree
		// does not have, and the two views then disagree about what the site contains.
		//
		// Sections 由刚刚建好的这棵树推导，与 GetBlogHome 完全一致。这正是让顶栏下拉与移动端抽屉
		// 描述同一套分类的原因：从另一个来源自建清单的调用方，会给出一个树里并不存在的文件夹，
		// 两种视图于是对「站点里有什么」各说一套。
		Sections: buildBlogSections(tree),
	}, nil
}

// blogPageLinks turns the page notes in a source list into top-bar entries.
//
// A page is offered only when one actually exists: a link that 404s is worse than no link, and
// the alias whitelist means the set is known in advance rather than discovered by trying.
//
// blogPageLinks 把来源清单里的页面笔记转成顶栏入口。
//
// 只有页面确实存在时才给出入口：一个 404 的链接比没有链接更糟，
// 而别名白名单意味着这个集合是预先知道的，不必靠试。
func blogPageLinks(sources []*blogHomeSource) []dto.BlogNavPageDTO {
	out := make([]dto.BlogNavPageDTO, 0, len(blogPageAliases))
	for _, alias := range BlogPageAliases() {
		src, _ := pageNote(sources, alias)
		if src == nil {
			continue
		}
		title := blogNoteTitle(src.Content, blogPageAliases[alias])
		out = append(out, dto.BlogNavPageDTO{
			Alias: alias,
			Title: title,
			URL:   "/blog/" + alias,
		})
	}
	return out
}

// itoa is a tiny helper so graph ids stay allocation-light.
// itoa 是生成图谱 id 的小工具。
func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// firstNonZero returns the first positive value, used to pick the best available timestamp
// from the several candidates the note table carries.
// firstNonZero 返回第一个正值，用于在笔记表的多个候选时间戳中挑一个可用的。
func firstNonZero(vals ...int64) int64 {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
}

// ── Folder tree ──────────────────────────────────────────────────────

// blogTreeNode is the mutable tree built while folding note paths into a hierarchy.
// blogTreeNode 是把笔记路径折叠成层级结构时构建的可变树节点。
type blogTreeNode struct {
	name     string
	slug     string // non-empty ⇒ this node is a note // 非空表示这是笔记节点
	children map[string]*blogTreeNode
	order    []string // insertion order, keeps output stable // 插入顺序，保证输出稳定

	// hasOrder / customOrder carry the author's `order:` down to the sort. A folder has no
	// frontmatter of its own, so its position is decided by the smallest explicit order among the
	// notes it contains: that is the only ordering the vault actually declares, and inventing a
	// second one for folders would let the sidebar disagree with the list page.
	//
	// hasOrder / customOrder 把作者的 `order:` 带到排序处。文件夹自己没有 frontmatter，
	// 因此它的位置由它内部笔记中最小的显式排序号决定：那是仓库唯一真正声明过的顺序，
	// 为文件夹另造一套只会让侧栏与列表页互相矛盾。
	hasOrder    bool
	customOrder int
}

func (n *blogTreeNode) child(name string) *blogTreeNode {
	if n.children == nil {
		n.children = map[string]*blogTreeNode{}
	}
	if c, ok := n.children[name]; ok {
		return c
	}
	c := &blogTreeNode{name: name}
	n.children[name] = c
	n.order = append(n.order, name)
	return c
}

func (n *blogTreeNode) addNote(title, slug string, hasOrder bool, order int) {
	if n.children == nil {
		n.children = map[string]*blogTreeNode{}
	}
	if _, ok := n.children[title]; ok {
		return
	}
	n.children[title] = &blogTreeNode{name: title, slug: slug, hasOrder: hasOrder, customOrder: order}
	n.order = append(n.order, title)
}

// noteOrder records an explicit order on a folder node, keeping the smallest one seen.
//
// The smallest rather than the first: a folder whose notes say 3, 4, 5 belongs where a folder
// whose notes say 1, 2 does not, and a folder whose notes say 1, 9 still starts at 1.
//
// noteOrder 在文件夹节点上记录一个显式排序号，保留见过的最小值。
//
// 取最小而不是第一个：笔记写着 3、4、5 的文件夹，位置不该和写着 1、2 的一样；
// 而写着 1、9 的文件夹仍然从 1 开始。
func (n *blogTreeNode) noteOrder(order int) {
	if !n.hasOrder || order < n.customOrder {
		n.hasOrder = true
		n.customOrder = order
	}
}

// blogTreeInsert folds one note's vault path into the tree, recording the author's order on the
// note and on every folder above it.
//
// The insertion lives in one function because the home page and the article page both build this
// tree: two copies of the loop is how the sidebar of one page drifts away from the sidebar of the
// other, and the drift is invisible until a reader notices the same note in two places.
//
// blogTreeInsert 把一篇笔记的仓库路径折进目录树，并把作者的排序号记在笔记与它上面的每一层目录上。
//
// 插入只写一处，因为首页与文章页都会建这棵树：两份循环正是两个页面侧栏走散的方式，
// 而这种走散在读者发现同一篇笔记出现在两个位置之前都是看不见的。
func blogTreeInsert(root *blogTreeNode, vaultPath, title, slug string, hasOrder bool, order int) {
	if root == nil {
		return
	}
	segs := strings.Split(filepath.ToSlash(vaultPath), "/")
	node := root
	for i, seg := range segs {
		if i == len(segs)-1 {
			node.addNote(title, slug, hasOrder, order)
			return
		}
		if seg == "" {
			continue
		}
		node = node.child(seg)
		if hasOrder {
			node.noteOrder(order)
		}
	}
}

// toDTO converts the tree into the template-facing shape: folders first, notes after, with
// numeric-aware ordering inside each group so "9." precedes "10.".
// toDTO 把树转换成模板使用的结构：文件夹在前、笔记在后，组内按数字感知的自然顺序排列，
// 使「9.」排在「10.」之前。
func (n *blogTreeNode) toDTO() []dto.BlogNavNode {
	return n.toDTOAt(1)
}

// toDTOAt is toDTO with the current folder depth, so the template can decide which folders start
// expanded. Depth is carried in the data rather than counted in the template because Go templates
// have no counter that survives recursion, and because the value belongs to the tree.
//
// toDTOAt 是带当前文件夹深度的 toDTO，使模板能决定哪些文件夹默认展开。
// 深度写在数据里而不是在模板里数：Go 模板没有能跨递归存活的计数器，而且这个值本就属于这棵树。
func (n *blogTreeNode) toDTOAt(depth int) []dto.BlogNavNode {
	out := make([]dto.BlogNavNode, 0, len(n.order))
	for _, key := range n.order {
		c, ok := n.children[key]
		if !ok {
			continue
		}
		node := dto.BlogNavNode{Name: c.name, Slug: c.slug, Depth: depth}
		if len(c.children) > 0 {
			node.Children = c.toDTOAt(depth + 1)
			for _, ch := range node.Children {
				node.Count += ch.Count
				// A folder inherits the smallest explicit order below it, so an ordered course
				// moves its whole folder with it instead of leaving the folder where it was.
				//
				// 文件夹继承其下最小的显式排序号，于是一门有顺序的课程会连文件夹一起移动，
				// 而不是把文件夹留在原地。
				if ch.HasOrder && (!node.HasOrder || ch.Order < node.Order) {
					node.HasOrder, node.Order = true, ch.Order
				}
			}
		} else {
			node.Count = 1
			node.HasOrder, node.Order = c.hasOrder, c.customOrder
		}
		out = append(out, node)
	}
	// Folders first (the sidebar's shape), then the author's explicit order, then the existing
	// numeric-aware name order. The order key sits between the two because it is a stronger
	// statement than a name: a note that says `order: 1` asked to be first in its folder, while a
	// name that starts with 1 merely happens to sort first.
	//
	// 文件夹在前（侧栏的形状），然后是作者的显式排序号，最后是既有的数字感知名称序。
	// 排序号夹在两者之间，因为它比名字是更强的声明：写着 `order: 1` 的笔记要求排在自己
	// 文件夹的最前，而以 1 开头的名字只是恰好排在最前。
	sort.SliceStable(out, func(i, j int) bool {
		fi, fj := len(out[i].Children) > 0, len(out[j].Children) > 0
		if fi != fj {
			return fi
		}
		if out[i].HasOrder != out[j].HasOrder {
			return out[i].HasOrder
		}
		if out[i].HasOrder && out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return blogNaturalLess(out[i].Name, out[j].Name)
	})
	return out
}

func (n *blogTreeNode) folderCount() int {
	total := 0
	for _, c := range n.children {
		if len(c.children) > 0 {
			total += 1 + c.folderCount()
		}
	}
	return total
}

// ── Activity heat map ────────────────────────────────────────────────

// blogNoteDate resolves the date the home page attributes a note to.
//
// CreatedAt — the share record's own date — is the article date shown by the entry cards, the
// about card and the heat map alike. A note whose share record has no date falls back to its file
// timestamp (MTime, already Ctime-first) so it still lands somewhere on the calendar; a note with
// neither has no date and is omitted from the day counts.
//
// blogNoteDate 解析首页给一篇笔记归属的日期。
//
// CreatedAt——分享记录自带的日期——就是条目卡、关于卡与热力图共同显示的文章日期。
// 分享记录没有日期时回退到文件时间戳（MTime，本身已优先 Ctime），因此它仍会落在日历上；
// 两者都没有的笔记没有日期，不参与按天计数。
func blogNoteDate(createdAt string, mtime int64) string {
	if createdAt != "" {
		return createdAt
	}
	if mtime > 0 {
		return time.UnixMilli(mtime).Format("2006-01-02")
	}
	return ""
}

// buildActivity aggregates article dates into a GitHub-style heat map.
//
// The window adapts to the corpus: it always covers at least minWeeks and at most maxWeeks,
// stretching so the earliest published article is visible. A fixed trailing window was the wrong
// shape here — the vault's history reaches back more than a year, so most of it fell outside a
// four-month strip and the map looked nearly empty.
//
// What this is: one date per article, not an edit log. The date is the same CreatedAt the entry
// cards and about card show (see blogNoteDate), so the calendar and the lists cannot disagree.
//
// buildActivity 把文章日期聚合成 GitHub 风格的热力图。
//
// 窗口随语料自适应：至少 minWeeks 周、至多 maxWeeks 周，并拉伸到能看见最早一篇已发布文章。
// 固定回溯窗口在这里是错的形状——仓库历史超过一年，大部分内容会落在四个月的色带之外，
// 整张图近乎空白。
//
// 它是「每篇文章一个日期」，而非编辑日志。日期与条目卡、关于卡显示的是同一个 CreatedAt
// （见 blogNoteDate），因此日历与列表不可能各说一套。
func buildActivity(dayCount map[string]int, earliestMS int64, minWeeks, maxWeeks int) *dto.BlogActivityDTO {
	return buildActivityAt(dayCount, earliestMS, minWeeks, maxWeeks, time.Now())
}

// buildActivityAt is buildActivity with an injected clock, so the month columns can be asserted
// against a fixed calendar instead of whatever day the test happens to run on.
//
// buildActivityAt 是注入了时钟的 buildActivity，使月份列可以针对固定日历断言，
// 而不依赖测试恰好运行在哪一天。
func buildActivityAt(dayCount map[string]int, earliestMS int64, minWeeks, maxWeeks int, now time.Time) *dto.BlogActivityDTO {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

	// A week column starts on Sunday, so the first column is aligned back to the containing week.
	// 每列以周日开头，因此首列要对齐到最早那天所属的那一周。
	spanDays := 0
	if earliestMS > 0 {
		ed := time.UnixMilli(earliestMS)
		ed = time.Date(ed.Year(), ed.Month(), ed.Day(), 0, 0, 0, 0, now.Location())
		spanDays = int(today.Sub(ed).Hours() / 24)
	}
	weeks := minWeeks
	if spanDays > 0 {
		need := (spanDays+int(today.Weekday()))/7 + 1
		if need > weeks {
			weeks = need
		}
	}
	if weeks > maxWeeks {
		weeks = maxWeeks
	}

	start := today.AddDate(0, 0, -int(today.Weekday())-(weeks-1)*7)

	days := make([]dto.BlogDayDTO, 0, weeks*7)
	maxCount, noteDays := 0, 0
	seenMonth := map[string]bool{}
	months := make([]string, 0, 6)
	// MonthCols carries the 1-based week column of each label. The first column names the month
	// the window opens in; every later month is placed on the week that contains its 1st, so a
	// label sits above its own week. Auto-flow columns used to pack the labels side by side,
	// which put all of them in the middle of the strip.
	//
	// MonthCols 存每个标签所在的周列（1-based）。首列标出窗口起始日所在的月份；
	// 之后的月份落在包含当月 1 号的那一周，因此标签正好在自己那一周的上方。
	// 过去的自动流列会把标签挤成一排，全部落在色带中间。
	monthCols := make([]int, 0, 6)
	if weeks > 0 {
		mk := start.Format("1月")
		seenMonth[mk] = true
		months = append(months, mk)
		monthCols = append(monthCols, 1)
	}

	for w := 0; w < weeks; w++ {
		for d := 0; d < 7; d++ {
			day := start.AddDate(0, 0, w*7+d)
			if day.After(today) {
				continue
			}
			if day.Day() == 1 {
				if mk := day.Format("1月"); !seenMonth[mk] {
					seenMonth[mk] = true
					months = append(months, mk)
					monthCols = append(monthCols, w+1)
				}
			}
			key := day.Format("2006-01-02")
			c := dayCount[key]
			if c > maxCount {
				maxCount = c
			}
			if c > 0 {
				noteDays++
			}
			lvl := c
			if lvl > 4 {
				lvl = 4
			}
			days = append(days, dto.BlogDayDTO{Date: key, Count: c, Week: w, Dow: d, Lvl: lvl})
		}
	}
	return &dto.BlogActivityDTO{Days: days, Weeks: weeks, NoteDays: noteDays, Max: maxCount, Months: months, MonthCols: monthCols}
}

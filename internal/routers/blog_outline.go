package routers

import (
	stdhtml "html"
	"regexp"
	"strconv"
	"strings"
)

// The outline and the headings have to agree on their anchors, so they are produced together.
//
// Doing it in two passes is how they drifted apart in the first place: the headings keep whatever
// id goldmark generated from the heading text — Chinese, in this vault — while the template
// percent-encodes the same characters inside an href, and `#1-%e7%89%99...` matches no element
// called `1-牙发育异常...`. A fragment that matches nothing is a no-op, so the outline's links did
// nothing and the scroll-spy never found an element to mark.
//
// The fix is not to renumber the headings. It is to read the id the heading already carries and
// put that same id in the outline: one anchor, used by both sides, so there is nothing to encode
// twice and nothing that can disagree. That also keeps every deep link written against a heading
// — `[[文章#标题]]` resolves to exactly this id — working.
//
// 大纲与标题必须在锚点上一致，因此一起产出。
//
// 分两遍做正是它们当初走散的方式：标题保留 goldmark 依标题文本生成的 id——在这个仓库里是中文——
// 而模板会把 href 里同样的字符做百分号编码，于是 `#1-%e7%89%99...` 匹配不到任何叫
// `1-牙发育异常...` 的元素。匹配不到任何元素的片段是空操作，所以大纲的链接什么也没做，
// 滚动高亮也永远找不到可标记的元素。
//
// 修法不是把标题重编号，而是读出标题本来就携带的 id，再把同一个 id 放进大纲：
// 一个锚点、两边共用，没有东西需要编码两次，也没有东西可以走散。
// 这也让所有针对标题写下的深链接继续有效——`[[文章#标题]]` 解析到的正是这个 id。

// headingIDAttrRegex matches an id attribute on an h2/h3/h4 opening tag, including its quotes, so
// a single replacement can swap the whole attribute without disturbing the rest of the tag.
//
// h4 is included because the outline now covers it: a long lecture note nests three levels deep,
// and a heading the outline lists but whose tag cannot be given an id would be an entry point that
// scrolls nowhere.
//
// headingIDAttrRegex 匹配 h2/h3/h4 开标签上的 id 属性（含引号），使一次替换就能换掉整个属性，
// 而不动标签的其余部分。
//
// 之所以包含 h4：大纲现在覆盖它。一篇长讲义会嵌到三层，而一个大纲列出了、标签却加不上 id 的
// 标题，就是一个滚不到任何地方的入口。
var headingIDAttrRegex = regexp.MustCompile(`(?i)(<h[234]\b[^>]*?)\s+id="[^"]*"`)

// outlineHeadingRegex captures <h2|h3|h4 id="...">text</h2|h3|h4> for the outline.
//
// It is deliberately separate from headingRegex (blog_templates.go) rather than an edit to it:
// that one is also used by code outside the outline, and widening it there would change what those
// callers match. Go's regexp (RE2) has no backreferences, so the closing tag is matched with a
// character class rather than `\1` — the same trade the older pattern makes.
//
// outlineHeadingRegex 捕获用于生成大纲的 <h2|h3|h4 id="...">文本</h2|h3|h4>。
//
// 它刻意与 headingRegex（blog_templates.go）分开，而不是去改那一条：那一条也被大纲之外的代码
// 使用，在那里放宽会改变那些调用方匹配到的东西。Go 的正则（RE2）不支持反向引用，
// 因此闭合标签用字符类匹配而不是 `\1`——与旧模式做的是同一笔交易。
var outlineHeadingRegex = regexp.MustCompile(`(?is)<h([234])\b[^>]*\bid="([^"]+)"[^>]*>(.*?)</h[234]>`)

// tocItem is the outline entry, named for the contract while pointing at the type the templates
// already render.
//
// It is an alias rather than a second struct on purpose: the outline's element type is declared in
// blog_templates.go (another workstream's file) and has grown ParentID and IsRefsSection there, so
// a parallel struct would need a conversion at every boundary and the two would drift the first
// time one of them gained a field.
//
// tocItem 是大纲条目，按契约命名，但指向模板已经在渲染的那个类型。
//
// 用别名而不是第二个结构体是有意的：大纲的元素类型声明在 blog_templates.go（另一条工作线的文件）
// 且已经在那里长出 ParentID 与 IsRefsSection，并行的结构体会在每个边界上都需要转换，
// 而且两者会在其中一方新增字段的那一刻开始走散。
type tocItem = tocEntry

// tocRefsMarker is the heading text that ends the outline.
//
// Matched as a substring rather than as an exact title because the author decorates it: this vault
// writes 「📚 延伸串联与站内参考」, and an exact match would have missed it by one emoji.
//
// tocRefsMarker 是结束大纲的那个标题文本。
//
// 按子串而不是精确标题匹配，因为作者会装饰它：这个仓库写的是「📚 延伸串联与站内参考」，
// 精确匹配会因为一个 emoji 而错过它。
const tocRefsMarker = "延伸串联与站内参考"

// tocShouldFold reports whether an outline is long enough that the template should fold it.
//
// It defers to blogTOCShouldFold (blog_templates.go) rather than repeating the threshold: the
// template decides folding from that function, and two copies of "25" would eventually disagree —
// the visible symptom being an outline that is folded but has no caret to unfold it.
//
// tocShouldFold 报告大纲是否长到应当由模板折叠。
//
// 它转交给 blogTOCShouldFold（blog_templates.go）而不是重抄那个阈值：模板正是用那个函数决定折叠，
// 而两份「25」早晚会不一致——可见的症状会是一份折叠起来、却没有箭头可以展开的大纲。
func tocShouldFold(items []tocItem) bool {
	return blogTOCShouldFold(items)
}

// extractTOCItems collects the outline, keeping each heading's own id as its anchor.
//
// There is no cap. The old 80-heading limit silently truncated long lecture notes — the outline
// simply ended, with nothing saying it had — and the notes that hit it were exactly the ones a
// reader most needs an outline for.
//
// Headings with no visible text are skipped, and their id is left as generated: the outline would
// have nothing to show for them, so giving them an anchor would create an entry point that is not
// in the outline.
//
// Once the reference section's heading is seen it is kept as a single last entry and every heading
// after it is ignored — but its HTML is still copied through, because the article body must render
// in full even where the outline stops.
//
// extractTOCItems 收集大纲，并把每个标题自身的 id 保留为锚点。
//
// 没有上限。旧的 80 条限制会静默截断长讲义——大纲就那么结束了，没有任何说明——
// 而撞上这个限制的笔记，恰恰是读者最需要大纲的那些。
//
// 没有可见文本的标题被跳过，其 id 保持原样：大纲对它们无话可写，
// 给它们一个锚点只会造出一个不在大纲里的入口。
//
// 一旦看到参考区的标题，它作为唯一的末项保留，其后的所有标题都被忽略——
// 但它们的 HTML 仍被原样复制，因为即使大纲到此为止，正文也必须完整渲染。
func extractTOCItems(html string) ([]tocItem, string) {
	ms := outlineHeadingRegex.FindAllStringSubmatchIndex(html, -1)
	if len(ms) == 0 {
		return nil, html
	}
	out := make([]tocItem, 0, len(ms))
	var b strings.Builder
	b.Grow(len(html) + 64)
	lastEnd := 0
	lastH2 := ""
	lastH3 := ""
	refsSeen := false

	for _, m := range ms {
		// Submatch indices: m[0:2] = whole, m[2:4] = level, m[4:6] = id, m[6:8] = text.
		// 子匹配下标：m[0:2] 整体、m[2:4] 级别、m[4:6] 的 id、m[6:8] 的文本。
		fullStart, fullEnd := m[0], m[1]
		level := html[m[2]:m[3]]
		// Goldmark escapes quotes and ampersands inside heading text (" becomes &quot;). Stripping
		// the tags alone leaves that entity in the outline entry, and html/template then escapes
		// the ampersand a second time: the reader sees a literal &quot;. Unescape once here so the
		// template's own escaping is the only one the page ever applies.
		//
		// Goldmark 会把标题文本里的引号与 & 转义（" 变成 &quot;）。只去标签会把那个实体留在
		// 大纲条目里，随后 html/template 再把 & 转义一次：读者看到的就是字面量 &quot;。
		// 在这里反转义一次，使模板自己的转义成为页面唯一施加的那一次。
		text := strings.TrimSpace(stdhtml.UnescapeString(tagStripRe.ReplaceAllString(html[m[6]:m[7]], "")))
		if text == "" {
			continue
		}
		lvl := 2
		switch level {
		case "3":
			lvl = 3
		case "4":
			lvl = 4
		}
		// Keep the id the heading already carries. It is the anchor the body was rendered with —
		// the stable slug generated from the heading text, or a block id when the author put one
		// on the heading — and therefore the anchor every `[[文章#标题]]` link resolves to.
		// Renumbering it to "s-N" made the outline agree with the body at the price of breaking
		// every link that was written against the heading's own id.
		//
		// 保留标题原本携带的 id。它是正文渲染时就已经使用的锚点——由标题文本生成的稳定 slug，
		// 或者作者写在标题上的块 id——因此也是每一个 `[[文章#标题]]` 链接所解析到的锚点。
		// 把它重编号为 "s-N" 确实能让大纲与正文对上，代价是破坏所有按标题自身 id 写下的链接。
		anchor := html[m[4]:m[5]]
		if anchor == "" {
			// Fallback for a heading tag that carries no id at all. outlineHeadingRegex requires
			// one, so this only guards against that regex changing; the outline must never link to
			// an anchor that does not exist.
			//
			// 完全没有 id 属性的标题标签的兜底。outlineHeadingRegex 要求必须有 id，
			// 所以这里只是防止那条正则将来改动；大纲绝不能链到不存在的锚点。
			anchor = "s-" + strconv.Itoa(len(out)+1)
		}

		// Copy everything up to this heading, then the heading itself.
		// 先复制到这个标题之前的内容，再写入标题本身。
		b.WriteString(html[lastEnd:fullStart])
		tag := html[fullStart:fullEnd]
		if anchor != html[m[4]:m[5]] {
			replaced := headingIDAttrRegex.ReplaceAllString(tag, "${1} id=\""+anchor+"\"")
			if replaced == tag {
				// The tag has no id attribute at all. Add one after the tag name so the anchor
				// still exists — otherwise the outline would link to a heading that cannot be
				// reached.
				//
				// 标签完全没有 id 属性。在标签名之后补一个，使锚点仍然存在——
				// 否则大纲会链到一个无法到达的标题。
				replaced = regexp.MustCompile(`(?i)^<h([234])`).ReplaceAllString(tag, "<h$1 id=\""+anchor+"\"")
			}
			tag = replaced
		}
		b.WriteString(tag)
		lastEnd = fullEnd

		if refsSeen {
			// The reference block is closed: its sub-headings are link names, not sections.
			// 参考区已收束：它的子标题是链接名，不是小节。
			continue
		}
		// Three levels, one anchor each: an h2 opens a section, h3s hang under it, h4s hang under the
		// nearest h3. Before this, every heading below h2 took the h2 as its parent, so an h4 that
		// belonged to an h3 was drawn beside it and the outline lost the structure of a lecture note
		// that nests three deep.
		//
		// 三层、一个锚点：h2 开启一节，h3 挂在它下面，h4 挂在最近的 h3 下面。在此之前，h2 以下的
		// 每个标题都拿 h2 当父级，于是本该属于某个 h3 的 h4 被画在它旁边，一篇嵌到三层的讲义笔记
		// 在大纲里丢掉了结构。
		parent := ""
		switch lvl {
		case 2:
			lastH2 = anchor
			lastH3 = ""
		case 3:
			parent = lastH2
			lastH3 = anchor
		case 4:
			if lastH3 != "" {
				parent = lastH3
			} else {
				parent = lastH2
			}
		}
		isRefs := strings.Contains(text, tocRefsMarker)
		out = append(out, tocItem{
			ID:            anchor,
			Text:          text,
			Level:         lvl,
			ParentID:      parent,
			IsRefsSection: isRefs,
		})
		if isRefs {
			refsSeen = true
		}
	}
	b.WriteString(html[lastEnd:])
	return out, b.String()
}

// extractTOC builds the right-hand outline from rendered HTML.
//
// It is the same pass as extractTOCItems: the name is kept because every caller and test already
// uses it, and a second implementation is exactly how the outline would start disagreeing with
// itself.
//
// extractTOC 从渲染后的 HTML 中提取右侧大纲。
//
// 它与 extractTOCItems 是同一遍：名字保留是因为所有调用方与测试都在用它，
// 而第二份实现正是大纲开始与自己意见不合的方式。
func extractTOC(html string) ([]tocEntry, string) {
	return extractTOCItems(html)
}

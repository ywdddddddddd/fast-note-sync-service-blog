package routers

import (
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

// headingIDAttrRegex matches an id attribute on an h2/h3 opening tag, including its quotes, so a
// single replacement can swap the whole attribute without disturbing the rest of the tag.
//
// headingIDAttrRegex 匹配 h2/h3 开标签上的 id 属性（含引号），使一次替换就能换掉整个属性，
// 而不动标签的其余部分。
var headingIDAttrRegex = regexp.MustCompile(`(?i)(<h[23]\b[^>]*?)\s+id="[^"]*"`)

// extractTOC collects the outline, keeping each heading's own id as its anchor.
//
// Headings with no visible text are skipped, and their id is left as generated: the outline would
// have nothing to show for them, so giving them an anchor would create an entry point that is not
// in the outline.
//
// extractTOC 收集大纲，并把每个标题自身的 id 保留为锚点。
//
// 没有可见文本的标题被跳过，其 id 保持原样：大纲对它们无话可写，
// 给它们一个锚点只会造出一个不在大纲里的入口。
func extractTOC(html string) ([]tocEntry, string) {
	ms := headingRegex.FindAllStringSubmatchIndex(html, 80)
	if len(ms) == 0 {
		return nil, html
	}
	out := make([]tocEntry, 0, len(ms))
	var b strings.Builder
	b.Grow(len(html) + 64)
	lastEnd := 0

	for _, m := range ms {
		// Submatch indices: m[0:2] = whole, m[2:4] = level, m[4:6] = id, m[6:8] = text.
		// 子匹配下标：m[0:2] 整体、m[2:4] 级别、m[4:6] 的 id、m[6:8] 的文本。
		fullStart, fullEnd := m[0], m[1]
		level := html[m[2]:m[3]]
		text := strings.TrimSpace(tagStripRe.ReplaceAllString(html[m[6]:m[7]], ""))
		if text == "" {
			continue
		}
		lvl := 2
		if level == "3" {
			lvl = 3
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
			// Fallback for a heading tag that carries no id at all. headingRegex requires one, so
			// this only guards against that regex changing; the outline must never link to an
			// anchor that does not exist.
			//
			// 完全没有 id 属性的标题标签的兜底。headingRegex 要求必须有 id，
			// 所以这里只是防止那条正则将来改动；大纲绝不能链到不存在的锚点。
			anchor = "s-" + strconv.Itoa(len(out)+1)
		}
		out = append(out, tocEntry{ID: anchor, Text: text, Level: lvl})

		// Copy everything up to this heading, then the heading itself.
		// 先复制到这个标题之前的内容，再写入标题本身。
		b.WriteString(html[lastEnd:fullStart])
		tag := html[fullStart:fullEnd]
		if anchor != html[m[4]:m[5]] {
			replaced := headingIDAttrRegex.ReplaceAllString(tag, "${1} id=\""+anchor+"\"")
			if replaced == tag {
				// The tag has no id attribute at all. Add one after the tag name so the anchor still
				// exists — otherwise the outline would link to a heading that cannot be reached.
				//
				// 标签完全没有 id 属性。在标签名之后补一个，使锚点仍然存在——
				// 否则大纲会链到一个无法到达的标题。
				replaced = regexp.MustCompile(`(?i)^<h([23])`).ReplaceAllString(tag, "<h$1 id=\""+anchor+"\"")
			}
			tag = replaced
		}
		b.WriteString(tag)
		lastEnd = fullEnd
	}
	b.WriteString(html[lastEnd:])
	return out, b.String()
}

package service

import (
	"strings"
	"testing"
)

// TestSplitPreviewKey pins the two shapes a preview key can have.
//
// The anchor is returned undecoded on purpose: the map key has to match the href the client read,
// and decoding happens in the extraction step. A split that decoded here would make the exact-key
// lookup miss on every Chinese anchor — the failure being a card that silently shows the article
// instead of the section.
//
// TestSplitPreviewKey 钉住预览键的两种形状。
//
// 锚点刻意按未解码返回：map 的键必须与客户端读到的 href 一致，解码发生在提取步骤。
// 在这里解码会让每一次中文锚点的精确查表都落空——而故障表现为卡片静默地显示文章而不是小节。
func TestSplitPreviewKey(t *testing.T) {
	cases := []struct{ in, wantSlug, wantAnchor string }{
		{"1.94-690a504f02", "1.94-690a504f02", ""},
		{"1.94-690a504f02#b-step-1", "1.94-690a504f02", "b-step-1"},
		{"1.94-690a504f02#%E7%89%99%E6%A0%B9", "1.94-690a504f02", "%E7%89%99%E6%A0%B9"},
		{"1.94-690a504f02#", "1.94-690a504f02", ""},
		{"#b-step-1", "", "b-step-1"},
		{"", "", ""},
	}
	for _, c := range cases {
		slug, anchor := splitPreviewKey(c.in)
		if slug != c.wantSlug || anchor != c.wantAnchor {
			t.Errorf("splitPreviewKey(%q) = (%q, %q), want (%q, %q)",
				c.in, slug, anchor, c.wantSlug, c.wantAnchor)
		}
	}
}

// TestShareIDFromSlugStripsFragment: the slug parser must accept the anchored form, because that is
// what the href regex now captures.
//
// Without this, every deep link would resolve to no share at all and the section preview would be
// impossible to build — the link would simply have no card.
//
// TestShareIDFromSlugStripsFragment：slug 解析器必须接受带锚点的形式，因为 href 正则现在捕获的就是它。
//
// 少了这一条，每条深链接都解析不到任何分享，小节预览也就无从构建——那条链接干脆没有卡片。
func TestShareIDFromSlugStripsFragment(t *testing.T) {
	cases := []struct {
		in     string
		want   int64
		wantOK bool
	}{
		{"1.94-690a504f02#b-step-1", 94, true},
		{"1.94-690a504f02#%E7%89%99%E6%A0%B9", 94, true},
		{"1.94-690a504f02#", 94, true},
		{"1.94-690a504f02", 94, true},
	}
	for _, c := range cases {
		got, ok := shareIDFromSlug(c.in)
		if got != c.want || ok != c.wantOK {
			t.Errorf("shareIDFromSlug(%q) = (%d, %v), want (%d, %v)",
				c.in, got, ok, c.want, c.wantOK)
		}
	}
}

// TestBlogPreviewSection pins the column label the card puts above the title.
//
// The vault's folders are literally named `（1）杏海无岸`, and the label has to be the clean form:
// the numbering is a reading order, not part of the name, and the section pages strip it too.
//
// TestBlogPreviewSection 钉住卡片标题上方那一行栏目名。
//
// 仓库的目录字面就叫 `（1）杏海无岸`，而标签必须是干净形式：编号是阅读顺序，不是名字的一部分，
// 版块页也剥掉它。
func TestBlogPreviewSection(t *testing.T) {
	cases := []struct{ in, want string }{
		{"（1）杏海无岸/修复笔记/某篇.md", "杏海无岸 · 修复笔记"},
		{"（1）口腔笔记/口组笔记/3-牙周/牙周炎.md", "口腔笔记 · 口组笔记 · 牙周"},
		{`（1）杏海无岸\修复笔记\某篇.md`, "杏海无岸 · 修复笔记"},
		{"某篇.md", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := blogPreviewSection(c.in); got != c.want {
			t.Errorf("blogPreviewSection(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// note is a small Markdown fixture with the two anchor shapes the vault produces.
//
// It carries a fenced code block containing a `# comment` on purpose: a heading scan that does not
// track fences would treat that line as a section and quote the wrong body.
//
// note 是一份小的 Markdown 夹具，含仓库会产出的两种锚点形状。
//
// 它刻意带一个包含 `# comment` 的围栏代码块：不跟踪围栏的标题扫描会把那一行当成小节，
// 从而引用错的正文。
const note = `---
title: 修复笔记
---

## 第一节 牙体缺损

牙体缺损是指牙体硬组织不同程度的质地和生理解剖外形的损坏或异常。它表现为牙体形态、
咬合及邻接关系的破坏，对咀嚼功能的影响最大。

### 小节一：病因

龋病是主要原因，其次是外伤与磨损。 ^p-3f2a

## 第二节 修复原则

修复原则包括恢复形态与功能、维护组织健康、合乎生理要求。

` + "```bash\n# 这行不是标题\n```\n" + `
## 📚 延伸串联与站内参考

- [[另一篇笔记]]
`

// TestBlogMarkdownAnchorExcerptHeading covers the heading form: `#小节` must resolve to that
// section's own text, not to the article's opening paragraph.
//
// The last assertion is the one that matters: the excerpt must stop at the next heading. A card
// that quotes the following section is worse than one that quotes nothing, because it looks right.
//
// TestBlogMarkdownAnchorExcerptHeading 覆盖标题形式：`#小节` 必须解析到那一节自己的正文，
// 而不是文章的开头段落。
//
// 最后一条断言最关键：摘录必须在下一个标题处停止。引用了下一节的卡片比什么都不引用更糟，
// 因为它看起来是对的。
func TestBlogMarkdownAnchorExcerptHeading(t *testing.T) {
	heading, excerpt := blogMarkdownAnchorExcerpt(note, "第一节-牙体缺损")
	if heading != "第一节 牙体缺损" {
		t.Errorf("heading = %q，期望 第一节 牙体缺损", heading)
	}
	if !strings.Contains(excerpt, "牙体硬组织") {
		t.Errorf("excerpt = %q，期望含该小节正文", excerpt)
	}
	if strings.Contains(excerpt, "修复原则") {
		t.Errorf("excerpt = %q，越界引用了下一节", excerpt)
	}
	if strings.Contains(excerpt, "这行不是标题") {
		t.Errorf("excerpt = %q，把围栏代码里的 # 当成了标题", excerpt)
	}
}

// TestBlogMarkdownAnchorExcerptSubHeading: an h3 anchor resolves to the sub-section, and its body
// stops at the next heading of the same or a higher level.
//
// TestBlogMarkdownAnchorExcerptSubHeading：h3 锚点解析到子小节，正文在下一个同级或更高级标题处停止。
func TestBlogMarkdownAnchorExcerptSubHeading(t *testing.T) {
	heading, excerpt := blogMarkdownAnchorExcerpt(note, "小节一-病因")
	if heading != "小节一：病因" {
		t.Errorf("heading = %q，期望 小节一：病因", heading)
	}
	if !strings.Contains(excerpt, "龋病") {
		t.Errorf("excerpt = %q，期望含病因正文", excerpt)
	}
	// The trailing block id is invisible in Obsidian, so it must not appear on the card.
	// 行尾块 id 在 Obsidian 里是不可见的，因此不能出现在卡片上。
	if strings.Contains(excerpt, "^p-3f2a") {
		t.Errorf("excerpt = %q，把块 id 当成了正文", excerpt)
	}
}

// TestBlogMarkdownAnchorExcerptBlock: a `b-<id>` anchor quotes the paragraph carrying that block id
// and reports the section it sits in.
//
// The block id is written at the end of the block it names, so finding the paragraph means scanning
// back to the previous blank line — a forward-only scan would quote the paragraph after it.
//
// TestBlogMarkdownAnchorExcerptBlock：`b-<id>` 锚点引用携带该块 id 的那一段，并报告它所在的小节。
//
// 块 id 写在它所命名的块末尾，因此找到段落意味着向前回扫到上一个空行——
// 只向前扫会引用它后面那一段。
func TestBlogMarkdownAnchorExcerptBlock(t *testing.T) {
	heading, excerpt := blogMarkdownAnchorExcerpt(note, "b-p-3f2a")
	if heading != "小节一：病因" {
		t.Errorf("heading = %q，期望所在小节 小节一：病因", heading)
	}
	if !strings.Contains(excerpt, "龋病是主要原因") {
		t.Errorf("excerpt = %q，期望含该段正文", excerpt)
	}
	if strings.Contains(excerpt, "修复原则") || strings.Contains(excerpt, "牙体缺损是指") {
		t.Errorf("excerpt = %q，引用了相邻段落", excerpt)
	}
}

// TestBlogMarkdownAnchorExcerptPercentEncoded: the href carries the fragment percent-encoded
// because the ids are Chinese, so the comparison has to happen on the decoded form.
//
// TestBlogMarkdownAnchorExcerptPercentEncoded：href 里的片段是百分号编码的（id 是中文），
// 因此比较必须在解码后的形式上做。
func TestBlogMarkdownAnchorExcerptPercentEncoded(t *testing.T) {
	heading, excerpt := blogMarkdownAnchorExcerpt(note, "%E7%AC%AC%E4%B8%80%E8%8A%82-%E7%89%99%E4%BD%93%E7%BC%BA%E6%8D%9F")
	if heading != "第一节 牙体缺损" {
		t.Errorf("heading = %q，期望解码后匹配到 第一节 牙体缺损", heading)
	}
	if excerpt == "" {
		t.Error("excerpt 为空，百分号编码的锚点没有解析到小节")
	}
}

// TestBlogMarkdownAnchorExcerptUnknown: an anchor that matches nothing yields empty strings, so the
// caller keeps the article-level card instead of showing an empty section card.
//
// TestBlogMarkdownAnchorExcerptUnknown：匹配不到任何东西的锚点返回空串，
// 使调用方保留文章级卡片，而不是显示一张空的小节卡。
func TestBlogMarkdownAnchorExcerptUnknown(t *testing.T) {
	for _, anchor := range []string{"", "不存在的标题", "b-不存在的块", "b-"} {
		heading, excerpt := blogMarkdownAnchorExcerpt(note, anchor)
		if heading != "" || excerpt != "" {
			t.Errorf("anchor %q: (%q, %q)，期望都是空串", anchor, heading, excerpt)
		}
	}
}

// TestBlogMarkdownAnchorExcerptDedupedHeading: goldmark appends `-1` to a heading whose slug is
// already taken, so a note with two 「小结」 sections has ids `小结` and `小结-1`.
//
// Matching only the bare slug would resolve the second link to the first section — the wrong one,
// silently. This test pins the suffix rule.
//
// TestBlogMarkdownAnchorExcerptDedupedHeading：goldmark 会给 slug 已被占用的标题追加 `-1`，
// 因此一篇有两个「小结」的笔记得到 `小结` 与 `小结-1`。
//
// 只匹配裸 slug 会把第二条链接解析到第一节——错的那个，而且是静默的。这个测试钉住后缀规则。
func TestBlogMarkdownAnchorExcerptDedupedHeading(t *testing.T) {
	dup := "## 小结\n\n第一节的正文。\n\n## 小结\n\n第二节的正文。\n"
	_, first := blogMarkdownAnchorExcerpt(dup, "小结")
	if !strings.Contains(first, "第一节的正文") {
		t.Errorf("小结: excerpt = %q，期望第一节正文", first)
	}
	_, second := blogMarkdownAnchorExcerpt(dup, "小结-1")
	if !strings.Contains(second, "第二节的正文") {
		t.Errorf("小结-1: excerpt = %q，期望第二节正文", second)
	}
}

// TestBlogMarkdownAnchorExcerptLength: the excerpt is bounded, because the card is a hint and not a
// second copy of the article.
//
// TestBlogMarkdownAnchorExcerptLength：摘录有上限，因为卡片是提示，不是文章的第二份拷贝。
func TestBlogMarkdownAnchorExcerptLength(t *testing.T) {
	long := "## 长小节\n\n" + strings.Repeat("这是一句很长的正文。", 60) + "\n"
	_, excerpt := blogMarkdownAnchorExcerpt(long, "长小节")
	if excerpt == "" {
		t.Fatal("excerpt 为空")
	}
	if n := len([]rune(excerpt)); n > previewExcerptChars+1 {
		t.Errorf("摘录 %d 字，超过上限 %d", n, previewExcerptChars)
	}
	if !strings.HasSuffix(excerpt, "…") {
		t.Errorf("摘录 = %q，期望被截断并以省略号结尾", excerpt)
	}
}

// TestPreviewAnchorContentLimitIsSane pins the read cap, so a future edit cannot quietly turn one
// article render into a whole-vault read.
//
// TestPreviewAnchorContentLimitIsSane 把正文读取上限钉在一个合理量级，
// 使未来的修改无法悄悄把一次文章渲染变成全仓库读取。
func TestPreviewAnchorContentLimitIsSane(t *testing.T) {
	if previewAnchorContentLimit < 4 {
		t.Errorf("previewAnchorContentLimit = %d 太小，一篇讲义通常深链进好几个小节", previewAnchorContentLimit)
	}
	if previewAnchorContentLimit > previewSlugLimit {
		t.Errorf("previewAnchorContentLimit = %d 大于 slug 上限 %d，多出来的读取永远不会发生",
			previewAnchorContentLimit, previewSlugLimit)
	}
}

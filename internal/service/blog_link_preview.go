package service

import (
	"context"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/haierkeys/fast-note-sync-service/internal/dto"
)

// Link previews.
//
// A reader hovering an internal link should learn what is on the other side without leaving the
// page. The data is assembled on the server and handed to the page as a small JSON island,
// rather than fetched on hover, for two reasons:
//
//   - Hover is the wrong place to start a network round trip. The card must appear within a
//     frame or two, which is only possible if the data is already there.
//   - The page only needs the notes it actually links to — typically a handful — so the island
//     stays small. Inlining previews for every note in the vault would be the wrong trade, which
//     is why the caller passes the list of targets it found in the rendered body.
//
// 链接预览。
//
// 读者悬停在内部链接上时，应当不必离开当前页面就能知道对面是什么。数据在服务端组装成一小块
// JSON 交给页面，而不是在悬停时才去取，原因有两点：
//
//   - 悬停不是发起网络往返的时机。卡片必须在两三帧内出现，这只有在数据已经在手边时才可能。
//   - 页面只需要它真正链接到的那些笔记——通常屈指可数——因此这块 JSON 保持很小。
//     为仓库中每一篇笔记内联预览是错误的取舍，这正是调用方传入「在已渲染正文中找到的目标」
//     这份清单的原因。

// previewSlugLimit bounds how many targets are looked up in one call. A page linking to hundreds
// of notes would otherwise turn one article render into a full-vault scan.
//
// previewSlugLimit 限制单次调用查询多少个目标。否则一个链接到数百篇笔记的页面会把一次文章渲染
// 变成全仓库扫描。
const previewSlugLimit = 60

// previewAnchorContentLimit bounds how many target notes are read for section-level excerpts.
//
// A section preview needs the target's Markdown, which the metadata index deliberately does not
// hold — so each anchored target costs one content read. The cap keeps a page that deep-links into
// forty sections from turning one render into forty file reads; beyond it, those links simply get
// the article-level card, which is the same degradation as a link whose target has no preview.
//
// previewAnchorContentLimit 限制为小节级摘录读取多少篇目标笔记。
//
// 小节预览需要目标的 Markdown，而元数据索引刻意不存正文——因此每个带锚点的目标都要付一次
// 正文读取。上限让一个深链进四十个小节的页面不会把一次渲染变成四十次文件读取；
// 超出之后那些链接只是拿到文章级卡片，与「目标没有预览」是同一种降级。
const previewAnchorContentLimit = 24

// previewExcerptChars is how much of a section is quoted on the card.
//
// 110 characters is about three lines at the card's width: enough to recognise the section, short
// enough that the card never becomes a second copy of the article.
//
// previewExcerptChars 是卡片上引用多少字的小节正文。
//
// 110 字在卡片宽度下约三行：够认出那一节，又短到卡片永远不会变成文章的第二份拷贝。
const previewExcerptChars = 110

// GetLinkPreviews returns preview metadata for the given targets, skipping anything that is not a
// published note.
//
// A target may be a bare slug or `slug#anchor`. The anchored form is what a deep link
// (`/blog/<slug>#小节`) asks for: the same article, plus the heading and the opening lines of the
// section the reader would land in. Both forms are answered — the bare slug is always included as
// a fallback, because the client looks up the exact key first and falls back to the article card
// when the section could not be described.
//
// Only published notes are returned: a preview is a second way to leak a title, so it follows the
// same rule as the graph and the index. A slug that is unknown simply has no entry, and the
// client then shows no card.
//
// GetLinkPreviews 返回给定目标的预览元数据，跳过所有不是已发布笔记的目标。
//
// 目标可以是裸 slug，也可以是 `slug#anchor`。带锚点的形式正是深链接
// （`/blog/<slug>#小节`）所要求的：同一篇文章，外加读者将要落到的那一节的标题与开头几行。
// 两种形式都会得到回答——裸 slug 始终作为兜底附带，因为客户端先查精确键，
// 在无法描述小节时回退到文章卡片。
//
// 只返回已发布笔记：预览是泄露标题的第二条途径，因此它遵循与图谱、索引相同的规则。
// 未知的 slug 干脆没有条目，客户端便不显示卡片。
func (s *shareService) GetLinkPreviews(ctx context.Context, uid int64, slugs []string) (map[string]*dto.BlogPreviewDTO, error) {
	out := make(map[string]*dto.BlogPreviewDTO, len(slugs))
	if len(slugs) == 0 {
		return out, nil
	}

	// Deduplicate and cap. Order is not preserved because the result is a map anyway; sorting is
	// only for determinism of the lookup set.
	//
	// 去重并限流。结果本身是 map，因此不保留顺序；排序只是为了让查询集合是确定的。
	uniq := make(map[string]struct{}, len(slugs))
	for _, s0 := range slugs {
		if s0 != "" {
			uniq[s0] = struct{}{}
		}
	}
	ordered := make([]string, 0, len(uniq))
	for s0 := range uniq {
		ordered = append(ordered, s0)
	}
	sort.Strings(ordered)
	if len(ordered) > previewSlugLimit {
		ordered = ordered[:previewSlugLimit]
	}

	// Nothing parseable means nothing to look up: return before loading the index, which is
	// what keeps a body full of hand-written /blog/ links from costing a share-list read.
	//
	// 没有任何可解析目标就意味着无需查询：在加载索引之前返回，这正是正文里满是手写
	// /blog/ 链接时不会多付一次分享列表读取的原因。
	parseable := false
	for _, key := range ordered {
		if _, ok := shareIDFromSlug(key); ok {
			parseable = true
			break
		}
	}
	if !parseable {
		return out, nil
	}

	idx, err := s.localGraphIndex(ctx, uid)
	if err != nil {
		return nil, err
	}
	return s.linkPreviewsFromIndex(ctx, uid, idx, ordered), nil
}

// splitPreviewKey separates `slug#anchor` into its two halves.
//
// The anchor is returned exactly as it arrived (still percent-encoded, if it was): the map key
// must match the href the client read, and decoding is the extraction step's job. A key with no
// '#' is an article-level target and yields an empty anchor.
//
// splitPreviewKey 把 `slug#anchor` 拆成两半。
//
// 锚点按到达时的原样返回（如果它是百分号编码的，就仍是编码态）：map 的键必须与客户端读到的
// href 一致，解码是提取步骤的事。不含 '#' 的键是文章级目标，锚点为空。
func splitPreviewKey(key string) (slug, anchor string) {
	if i := strings.IndexByte(key, '#'); i >= 0 {
		return key[:i], key[i+1:]
	}
	return key, ""
}

// previewAnchorRequest is one `slug#anchor` target waiting for its note's content.
// previewAnchorRequest 是一个等待目标笔记正文的 `slug#anchor` 目标。
type previewAnchorRequest struct {
	key    string
	slug   string
	anchor string
	node   *localGraphNode
	noteID int64
}

// linkPreviewsFromIndex builds the preview map from an already-loaded index.
//
// The article page loads the index once for its graphs and hands the same one here, so previews
// cost no second share-list read. The public behaviour is unchanged: only published notes get an
// entry, and an unknown slug simply has none.
//
// linkPreviewsFromIndex 从已加载的索引构建预览映射。
//
// 文章页为图谱加载一次索引，并把同一份传到这里，因此预览不需要第二次读分享列表。
// 公开行为不变：只有已发布笔记有条目，未知 slug 干脆没有。
func (s *shareService) linkPreviewsFromIndex(ctx context.Context, uid int64, idx *localGraphIndex, ordered []string) map[string]*dto.BlogPreviewDTO {
	out := make(map[string]*dto.BlogPreviewDTO, len(ordered))
	if idx == nil {
		return out
	}

	// shareID → every key the page asked about, so one index entry can answer both the bare slug
	// and any number of anchored variants of the same note.
	//
	// shareID → 页面问到的每一个键，使一条索引记录能同时回答裸 slug 与同一篇笔记的任意多个锚点变体。
	want := make(map[int64][]string, len(ordered))
	for _, key := range ordered {
		slug, _ := splitPreviewKey(key)
		if slug == "" {
			continue
		}
		sid, ok := shareIDFromSlug(slug)
		if !ok {
			continue
		}
		want[sid] = append(want[sid], key)
	}
	if len(want) == 0 {
		return out
	}

	// Vault names are resolved at most once per vault for this call. A page whose links all live
	// in one vault would otherwise issue one vault query per link.
	//
	// 仓库名在本次调用中每个仓库最多解析一次。否则一个所有链接都在同一仓库的页面会为每条链接
	// 发一次仓库查询。
	vaultNames := map[int64]string{}
	nameFor := func(vaultID int64) string {
		if name, ok := vaultNames[vaultID]; ok {
			return name
		}
		name := vaultLabelFor(s, ctx, uid, vaultID)
		vaultNames[vaultID] = name
		return name
	}

	base := make(map[string]*dto.BlogPreviewDTO, len(want))
	anchors := make([]previewAnchorRequest, 0, 8)
	for noteID, shareID := range idx.published {
		keys, ok := want[shareID]
		if !ok {
			continue
		}
		node := idx.byNoteID[noteID]
		if node == nil {
			continue
		}
		section := blogPreviewSection(node.Path)
		vault := nameFor(node.VaultID)
		for _, key := range keys {
			slug, anchor := splitPreviewKey(key)
			if anchor != "" {
				anchors = append(anchors, previewAnchorRequest{
					key: key, slug: slug, anchor: anchor, node: node, noteID: noteID,
				})
				continue
			}
			entry := &dto.BlogPreviewDTO{
				Slug:    slug,
				Title:   node.Title,
				Path:    node.Path,
				Vault:   vault,
				Section: section,
			}
			out[key] = entry
			base[slug] = entry
		}
	}

	// A note that was only asked about with an anchor still needs its bare-slug entry: the client
	// falls back to it whenever the section could not be described, and a link whose card is
	// missing entirely reads as a broken link rather than as a deep one.
	//
	// 只被带锚点问到的笔记仍然需要它的裸 slug 条目：客户端在无法描述小节时会回退到它，
	// 而一张彻底缺失的卡片读起来像坏链，而不是一条深链接。
	for _, req := range anchors {
		if _, ok := base[req.slug]; ok {
			continue
		}
		entry := &dto.BlogPreviewDTO{
			Slug:    req.slug,
			Title:   req.node.Title,
			Path:    req.node.Path,
			Vault:   nameFor(req.node.VaultID),
			Section: blogPreviewSection(req.node.Path),
		}
		base[req.slug] = entry
		out[req.slug] = entry
	}

	// Section-level entries. The content read is cached per note, so a page deep-linking into six
	// sections of one article pays for that article once.
	//
	// 小节级条目。正文按笔记缓存，因此一个深链进同一篇文章六个小节的页面只为那篇文章付一次代价。
	contents := make(map[int64]string, 4)
	reads := 0
	for _, req := range anchors {
		content, cached := contents[req.noteID]
		if !cached {
			if reads >= previewAnchorContentLimit {
				continue
			}
			reads++
			content = s.previewNoteContent(ctx, uid, req.noteID)
			contents[req.noteID] = content
		}
		if content == "" {
			continue
		}
		heading, excerpt := blogMarkdownAnchorExcerpt(content, req.anchor)
		if excerpt == "" {
			continue
		}
		parent := base[req.slug]
		if parent == nil {
			continue
		}
		entry := *parent
		entry.Anchor = req.anchor
		entry.Heading = heading
		entry.Excerpt = excerpt
		out[req.key] = &entry
	}
	return out
}

// previewNoteContent reads one target note's Markdown for section extraction.
//
// A missing repository or a read error yields an empty string rather than an error: a hover card
// is a convenience, and it must never be able to break the article it decorates. The caller then
// simply has no section entry for that target.
//
// previewNoteContent 读取一篇目标笔记的 Markdown 用于小节提取。
//
// 仓储缺失或读取失败返回空串而不是错误：悬停卡片是一种便利，它绝不能破坏它所装饰的文章。
// 调用方于是只是没有那个目标的小节条目。
func (s *shareService) previewNoteContent(ctx context.Context, uid, noteID int64) string {
	if s.noteRepo == nil || noteID == 0 {
		return ""
	}
	note, err := s.noteRepo.GetByID(ctx, noteID, uid)
	if err != nil || note == nil {
		return ""
	}
	return note.Content
}

// blogPreviewSection renders the column a note lives in the way the card shows it.
//
// `（1）杏海无岸/修复笔记/某篇.md` becomes `杏海无岸 · 修复笔记`: every folder on the way, numbering
// stripped by the same rule the section pages use, joined with the separator the card already
// prints elsewhere. A root-level note has no column, and an empty string is the honest answer —
// the card then omits the line instead of inventing one.
//
// blogPreviewSection 按卡片展示的方式渲染笔记所在的栏目。
//
// `（1）杏海无岸/修复笔记/某篇.md` 变成 `杏海无岸 · 修复笔记`：路径上的每一层目录，
// 按版块页的规则剥掉编号，用卡片别处已经在用的分隔符连起来。
// 根目录的笔记没有栏目，空串就是诚实的答案——卡片会省略那一行，而不是编一个。
func blogPreviewSection(notePath string) string {
	p := strings.ReplaceAll(notePath, "\\", "/")
	dir := path.Dir(p)
	if dir == "." || dir == "/" || dir == "" {
		return ""
	}
	segs := strings.Split(strings.Trim(dir, "/"), "/")
	names := make([]string, 0, len(segs))
	for _, seg := range segs {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		names = append(names, blogSectionName(seg))
	}
	return strings.Join(names, " · ")
}

// Markdown scanning for section-level excerpts.
//
// The target is Markdown, not HTML: the preview is built from the note's source because the
// rendered HTML of every linked note is not in hand, and re-rendering one note per link would cost
// far more than reading it. The scan is line-based and deliberately small — it needs headings,
// fenced-code awareness and Obsidian's trailing block ids, and nothing else.
//
// 小节级摘录的 Markdown 扫描。
//
// 目标是 Markdown 而不是 HTML：预览从笔记源文构建，因为手边没有每篇被链笔记的渲染结果，
// 而为每条链接重新渲染一篇笔记的代价远高于读它。扫描按行进行且刻意很小——
// 它只需要标题、围栏代码感知与 Obsidian 的行尾块 id，别的都不需要。
var (
	// blogMDHeadingRegex matches an ATX heading line and captures its level and text.
	// blogMDHeadingRegex 匹配 ATX 标题行并捕获级别与文本。
	blogMDHeadingRegex = regexp.MustCompile(`^(#{1,6})[ \t]+(.*?)[ \t]*#*[ \t]*$`)

	// blogMDFenceRegex matches a fenced-code delimiter, which toggles "inside code".
	// blogMDFenceRegex 匹配围栏代码分隔符，用于切换「在代码里」状态。
	blogMDFenceRegex = regexp.MustCompile("^[ \t]*(```|~~~)")

	// blogMDBlockTail matches Obsidian's trailing block id (`… ^p-3f2a`).
	// blogMDBlockTail 匹配 Obsidian 的行尾块 id（`… ^p-3f2a`）。
	blogMDBlockTail = regexp.MustCompile(`[ \t]+\^([A-Za-z0-9_-]+)[ \t]*$`)
)

// blogMarkdownAnchorExcerpt resolves one fragment against a note's Markdown.
//
// Two anchor shapes are understood, because the vault produces two:
//
//   - `b-<id>` is a block reference. The paragraph carrying `^<id>` is quoted, and the heading is
//     the section it sits in (「对应段落」 when the paragraph precedes any heading).
//   - anything else is a heading anchor. The heading whose slug matches is found, its body up to
//     the next heading of the same or a higher level is quoted, and the heading text is returned
//     as the title.
//
// An anchor that matches nothing yields empty strings: the caller then keeps the article-level
// card rather than showing a section card with no section in it.
//
// blogMarkdownAnchorExcerpt 把一个片段解析到笔记的 Markdown 上。
//
// 认识两种锚点形状，因为仓库会产出两种：
//
//   - `b-<id>` 是块引用。引用携带 `^<id>` 的那一段，标题取它所在的小节
//     （该段在任何标题之前时为「对应段落」）。
//   - 其它都是标题锚点。找到 slug 匹配的那个标题，引用它到下一个同级或更高级标题之前的正文，
//     并把标题文本作为标题返回。
//
// 匹配不到任何东西的锚点返回空串：调用方于是保留文章级卡片，
// 而不是显示一张里面没有小节的「小节卡」。
func blogMarkdownAnchorExcerpt(content, anchor string) (heading, excerpt string) {
	anchor = strings.TrimSpace(anchor)
	if anchor == "" {
		return "", ""
	}
	// The href carries the fragment percent-encoded (the ids are Chinese), so the comparison has
	// to happen on the decoded form. A malformed escape is left as-is rather than dropped: an
	// anchor that cannot be decoded is still worth a literal comparison.
	//
	// href 里的片段是百分号编码的（id 是中文），因此比较必须在解码后的形式上做。
	// 畸形的转义原样保留而不是丢弃：解不开的锚点仍然值得做一次字面比较。
	if decoded, err := url.PathUnescape(anchor); err == nil && decoded != "" {
		anchor = decoded
	}
	if strings.HasPrefix(anchor, "b-") {
		return blogMarkdownBlockExcerpt(content, strings.TrimPrefix(anchor, "b-"))
	}
	return blogMarkdownHeadingExcerpt(content, anchor)
}

// blogMarkdownBodyLines splits a note into lines with the frontmatter removed.
// blogMarkdownBodyLines 把笔记切成行，并去掉 frontmatter。
func blogMarkdownBodyLines(content string) []string {
	body := frontmatterRegex.ReplaceAllString(content, "")
	body = strings.ReplaceAll(body, "\r\n", "\n")
	return strings.Split(body, "\n")
}

// blogMDHeading is one heading found while scanning.
// blogMDHeading 是扫描到的一个标题。
type blogMDHeading struct {
	line  int
	level int
	text  string
	id    string
}

// blogMarkdownHeadings collects the ATX headings of a note, skipping fenced code.
//
// Fenced code is skipped because a `# comment` inside a shell snippet is not a heading, and
// matching it would quote the wrong fifty lines.
//
// blogMarkdownHeadings 收集笔记里的 ATX 标题，跳过围栏代码。
//
// 跳过围栏代码是因为 shell 片段里的 `# comment` 不是标题，匹配到它会引用错的五十行。
func blogMarkdownHeadings(lines []string) []blogMDHeading {
	out := make([]blogMDHeading, 0, 16)
	// seen mirrors goldmark's id generator: a slug already used gets `-1`, `-2`… appended, so the
	// second 「小结」 in a note really is `小结-1` and a link to it carries that suffix. Without
	// this the scan would give both headings the same id and resolve the second link to the first
	// section — silently, and wrong.
	//
	// seen 复现 goldmark 的 id 生成器：已被占用的 slug 会被追加 `-1`、`-2`……，
	// 因此笔记里的第二个「小结」真的是 `小结-1`，指向它的链接也带着那个后缀。
	// 少了这一步，扫描会给两个标题同一个 id，把第二条链接静默地解析到第一节——而且解析错。
	seen := make(map[string]bool, 16)
	inFence := false
	for i, line := range lines {
		if blogMDFenceRegex.MatchString(line) {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		m := blogMDHeadingRegex.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		text := blogPlainText(m[2], 0)
		if text == "" {
			continue
		}
		id := slugifyHeadingID(text)
		if id == "" {
			id = "heading"
		}
		if seen[id] {
			for n := 1; ; n++ {
				candidate := id + "-" + strconv.Itoa(n)
				if !seen[candidate] {
					id = candidate
					break
				}
			}
		}
		seen[id] = true
		out = append(out, blogMDHeading{
			line:  i,
			level: len(m[1]),
			text:  text,
			id:    id,
		})
	}
	return out
}

// blogAnchorMatchesHeading compares a fragment against a heading id.
//
// The suffix form is accepted because goldmark's id generator appends `-1`, `-2`… to a heading
// whose slug is already taken: a note with two 「小结」 sections has ids `小结` and `小结-1`, and a
// link to the second one carries the suffix. Matching only the bare slug would resolve that link
// to the first section — the wrong one, silently.
//
// blogAnchorMatchesHeading 把一个片段与标题 id 比较。
//
// 接受后缀形式，因为 goldmark 的 id 生成器会给 slug 已被占用的标题追加 `-1`、`-2`……：
// 一篇有两个「小结」的笔记得到 `小结` 与 `小结-1`，指向第二节的链接带的就是后缀。
// 只匹配裸 slug 会把那条链接解析到第一节——错的那个，而且是静默的。
func blogAnchorMatchesHeading(anchor, id string) bool {
	if id == "" {
		return false
	}
	if anchor == id {
		return true
	}
	if !strings.HasPrefix(anchor, id+"-") {
		return false
	}
	if _, err := strconv.Atoi(strings.TrimPrefix(anchor, id+"-")); err == nil {
		return true
	}
	return false
}

// blogMarkdownHeadingExcerpt quotes the body of the section a heading anchor names.
// blogMarkdownHeadingExcerpt 引用标题锚点所指那一节的正文。
func blogMarkdownHeadingExcerpt(content, anchor string) (string, string) {
	lines := blogMarkdownBodyLines(content)
	heads := blogMarkdownHeadings(lines)

	// Exact id first, suffix second. The order matters: `小结-1` starts with `小结-`, so a single
	// pass would resolve a link to the second 「小结」 against the first one — the same silent
	// wrong-section bug the suffix rule exists to avoid, just in the other direction.
	//
	// 先精确 id，再后缀。顺序很重要：`小结-1` 以 `小结-` 开头，因此单遍扫描会把指向第二个
	// 「小结」的链接解析到第一个——正是后缀规则想要避免的「静默指错小节」，只是方向相反。
	match := -1
	for i, h := range heads {
		if h.id == anchor {
			match = i
			break
		}
	}
	if match < 0 {
		for i, h := range heads {
			if blogAnchorMatchesHeading(anchor, h.id) {
				match = i
				break
			}
		}
	}
	if match < 0 {
		return "", ""
	}

	h := heads[match]
	end := len(lines)
	for j := match + 1; j < len(heads); j++ {
		if heads[j].level <= h.level {
			end = heads[j].line
			break
		}
	}
	body := strings.Join(lines[h.line+1:end], "\n")
	return h.text, blogPlainText(body, previewExcerptChars)
}

// blogMarkdownBlockExcerpt quotes the paragraph a block id names.
//
// A block id sits at the end of the block it names, so the paragraph is found by scanning back to
// the previous blank line or heading. The heading reported is the section the paragraph lives in,
// which is what a reader wants to see above the quote; a paragraph before any heading reports
// 「对应段落」 rather than an empty title.
//
// blogMarkdownBlockExcerpt 引用块 id 所指的那一段。
//
// 块 id 写在它所命名的块末尾，因此段落通过向前扫到上一个空行或标题来找到。
// 报告的标题是该段所在的小节，那正是读者想在引文上方看到的东西；
// 位于任何标题之前的段落报告「对应段落」，而不是一个空标题。
func blogMarkdownBlockExcerpt(content, id string) (string, string) {
	if id == "" {
		return "", ""
	}
	lines := blogMarkdownBodyLines(content)
	inFence := false
	blockStart := 0
	lastHeading := ""
	for i, line := range lines {
		if blogMDFenceRegex.MatchString(line) {
			inFence = !inFence
			blockStart = i + 1
			continue
		}
		if inFence {
			continue
		}
		if m := blogMDHeadingRegex.FindStringSubmatch(line); m != nil {
			lastHeading = blogPlainText(m[2], 0)
			blockStart = i + 1
			continue
		}
		if strings.TrimSpace(line) == "" {
			blockStart = i + 1
			continue
		}
		m := blogMDBlockTail.FindStringSubmatch(line)
		if m == nil || m[1] != id {
			continue
		}
		text := strings.Join(lines[blockStart:i+1], " ")
		text = blogMDBlockTail.ReplaceAllString(text, "")
		heading := lastHeading
		if heading == "" {
			heading = "对应段落"
		}
		return heading, blogPlainText(text, previewExcerptChars)
	}
	return "", ""
}

// shareIDFromSlug extracts the share id from a blog slug of the form "<uid>.<sid>-<hmac>".
//
// The signature is not verified here: the slug came from a link this service itself rendered, and
// resolving it through the published set is what actually authorises the preview. Parsing is only
// a way to line the target up with the index.
//
// A fragment is stripped first: `slug#anchor` names the same share as `slug`, and the anchor is
// where inside the article the reader lands, not which article it is.
//
// shareIDFromSlug 从形如 "<uid>.<sid>-<hmac>" 的博客 slug 中取出分享 id。
//
// 这里不校验签名：该 slug 来自本服务自己渲染出的链接，而真正决定是否授权预览的是
// 「能否在已发布集合中找到它」。解析只是把目标与索引对齐的手段。
//
// 先剥掉片段：`slug#anchor` 与 `slug` 指的是同一条分享，锚点说明的是读者落到文章里的哪个位置，
// 而不是这是哪一篇文章。
func shareIDFromSlug(slug string) (int64, bool) {
	if i := strings.IndexByte(slug, '#'); i >= 0 {
		slug = slug[:i]
	}
	dot := strings.IndexByte(slug, '.')
	if dot < 0 {
		return 0, false
	}
	rest := slug[dot+1:]
	dash := strings.IndexByte(rest, '-')
	if dash > 0 {
		rest = rest[:dash]
	}
	if rest == "" {
		return 0, false
	}
	n := int64(0)
	for _, r := range rest {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int64(r-'0')
		if n > 1<<40 {
			return 0, false
		}
	}
	return n, true
}

// vaultLabelFor resolves a vault's display name, with the same fallback the index uses.
//
// vaultLabelFor 解析仓库显示名，使用与索引相同的回退值。
func vaultLabelFor(s *shareService, ctx context.Context, uid, vaultID int64) string {
	if s.vaultRepo == nil {
		return ""
	}
	v, err := s.vaultRepo.GetByID(ctx, vaultID, uid)
	if err != nil || v == nil {
		return ""
	}
	return v.Name
}

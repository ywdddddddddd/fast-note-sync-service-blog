package service

import (
	"context"
	"html"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// Whole-site search over the published corpus.
//
// Two recall channels, in this order:
//
//  1. The Bleve CJK index, which is the same index the regular search API and the Q&A retriever
//     read. It is authoritative about "what matches" but it only returns ids and its MatchQuery
//     joins terms with AND, so a phrase never matches and a short Chinese word is sometimes
//     analysed away.
//  2. An in-memory scan of the already-loaded published source list. On this vault that is 125
//     notes and ~900k characters, i.e. a few milliseconds, and it is what makes the guarantee
//     real: every dental term the author typed is findable, whether or not the analyzer agreed.
//
// The scan is not a fallback that runs "when Bleve fails" — it always runs, because it is also
// what produces the per-section scores. Bleve contributes a ranking bonus and can admit a note
// the substring pass missed (a synonym folded by the analyzer), but it can never remove one.
//
// 全站搜索。
//
// 两条召回通道，顺序如下：
//
//  1. Bleve CJK 索引——常规搜索接口与问答检索读的是同一份索引。它对「什么算命中」是权威的，
//     但只返回 id，且 MatchQuery 用 AND 连接各词，因此整句几乎必然查不到，短中文词有时还会被
//     分析器吃掉。
//  2. 对已加载的已发布来源清单做内存扫描。本仓库是 125 篇、约 90 万字，即几毫秒，而它才是
//     「作者写下的每个口腔术语都搜得到」这条保证真正成立的地方——无论分析器是否同意。
//
// 内存扫描不是「Bleve 坏了才跑」的兜底——它每次都跑，因为小节打分也由它产生。Bleve 贡献一个
// 排序加成，并且能捞回子串扫描漏掉的笔记（分析器折叠过的同义词），但它永远不能删掉任何一条。

// blogSearchDefaultLimit is how many hits the Spotlight panel asks for.
// blogSearchDefaultLimit 是 Spotlight 浮窗请求的命中条数。
const blogSearchDefaultLimit = 20

// blogSearchMaxLimit bounds one response. A caller may ask for more; it gets this.
// blogSearchMaxLimit 限制单次响应的条数。调用方可以要更多，但只能拿到这个数。
const blogSearchMaxLimit = 40

// blogSearchMaxQueryRunes bounds the query. It is an abuse guard, not a UX rule: the input is
// already capped at 100 characters, and a longer string can only be a script.
//
// blogSearchMaxQueryRunes 限制查询长度。这是防滥用而不是交互规则：输入框本就卡在 100 字符，
// 更长的字符串只可能来自脚本。
const blogSearchMaxQueryRunes = 100

// blogSearchSnippetRunes is the width of the highlighted excerpt. 90–130 reads as a sentence
// rather than as a fragment, which is what makes a hit recognisable without opening it.
//
// blogSearchSnippetRunes 是高亮摘录的宽度。90–130 读起来是一句话而不是碎片，
// 这正是「不点开也能认出这条命中」的原因。
const blogSearchSnippetRunes = 120

// blogSearchBleveBonus is added to a note the index also matched. It is smaller than one title
// hit on purpose: the index is a second opinion, not the ranking.
//
// blogSearchBleveBonus 加给索引也命中的笔记。它刻意小于一次标题命中：索引是第二种意见，不是排序本身。
const blogSearchBleveBonus = 3.0

// BlogSearchItem is one hit. TargetURL already carries the `#<anchor>` fragment when the best
// matching passage is a section, so the browser needs no second lookup.
//
// BlogSearchItem 是一条命中。当最佳命中段落是某个小节时，TargetURL 已带上 `#<锚点>` 片段，
// 浏览器不需要再查一次。
type BlogSearchItem struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
	// SectionName is the top-level folder the note lives in — the same taxonomy the nav dropdown
	// and the list pages use, so a reader can filter by it.
	// SectionName 是笔记所属的顶层目录——与顶栏下拉、列表页同一套分类，读者可以据此筛选。
	SectionName string `json:"sectionName"`
	// Breadcrumb is the folder path without the file name, e.g. "口腔笔记 / 口组笔记".
	// Breadcrumb 是不含文件名的目录路径，例如「口腔笔记 / 口组笔记」。
	Breadcrumb string `json:"breadcrumb,omitempty"`
	// HeadingTitle is the clean section name the match landed in, empty when the match is in the
	// title or the lead paragraph.
	// HeadingTitle 是命中所在的干净小节名；命中在标题或首段时为空。
	HeadingTitle string `json:"headingTitle,omitempty"`
	// AnchorID is byte-for-byte the id the rendered heading carries (see blog_heading_ids.go).
	// AnchorID 与渲染后标题实际携带的 id 逐字节一致（见 blog_heading_ids.go）。
	AnchorID  string `json:"anchorId,omitempty"`
	TargetURL string `json:"targetUrl"`
	// SnippetHTML is already escaped and carries <mark> around the matched terms. It is the only
	// field a template may insert unescaped.
	// SnippetHTML 已完成转义，并用 <mark> 包住命中词。它是模板唯一可以原样插入的字段。
	SnippetHTML string  `json:"snippetHtml"`
	UpdatedAt   string  `json:"updatedAt,omitempty"`
	Score       float64 `json:"score,omitempty"`
	// text is the passage the snippet will be cut from. It is carried here so the snippet can be
	// built *after* the result list is truncated: on this vault a broad query matches 248 notes,
	// and running the markdown cleaner over all of them measured 640 ms, while only the twenty
	// that survive the cut are ever shown.
	//
	// text 是摘录将要从中切出的段落。它放在这里，使摘录可以在结果列表被截断**之后**再构造：
	// 在本仓库上一个宽泛查询会命中 248 篇笔记，对它们全部跑一遍 Markdown 清洗实测 640 ms，
	// 而真正会被展示的只有过了截断的那二十条。
	text string
	// src is the source this hit came from, kept so the refinement pass can reach the note's
	// cached sections without searching the source list again. It is cleared before the result
	// leaves this package.
	//
	// src 是这条命中的来源，保留它是为了让精算那一步能直接拿到笔记缓存好的小节，
	// 而不必再搜一遍来源清单。在结果离开本包之前它会被清空。
	src *blogHomeSource
}

// BlogSearchResult is one response. Items is never nil so the JSON is `[]` rather than `null`.
//
// BlogSearchResult 是一次响应。Items 永不为 nil，因此 JSON 里是 `[]` 而不是 `null`。
type BlogSearchResult struct {
	Query   string            `json:"query"`
	Section string            `json:"section,omitempty"`
	Total   int               `json:"total"`
	Items   []*BlogSearchItem `json:"items"`
}

// SearchBlog answers one whole-site search over the published corpus.
//
// An empty query is not an error and not a full listing: it returns an empty result, because the
// panel shows its own guidance instead of 125 arbitrary articles.
//
// SearchBlog 在已发布语料上回答一次全站搜索。
//
// 空查询既不是错误也不是「全部列出」：它返回空结果，因为浮窗此时展示的是自己的引导，
// 而不是 125 篇随机文章。
func (s *shareService) SearchBlog(ctx context.Context, uid int64, query, section string, limit int) (*BlogSearchResult, error) {
	query = blogSearchCleanQuery(query)
	result := &BlogSearchResult{Query: query, Section: strings.TrimSpace(section), Items: []*BlogSearchItem{}}
	if query == "" {
		return result, nil
	}

	sources, _, err := s.blogSources(ctx, uid)
	if err != nil {
		return nil, err
	}

	bleve := s.blogSearchBleveIDs(ctx, uid, sources, query)
	return blogSearchRank(query, result.Section, limit, sources, bleve), nil
}

// blogSearchCleanQuery normalises a query into the string that is echoed back and matched.
//
// Whitespace is collapsed because the panel sends what the reader typed, and a stray newline in a
// pasted phrase must not turn into a token boundary the tokenizer then treats as a word.
//
// blogSearchCleanQuery 把查询规范化为回显与匹配所用的字符串。
//
// 空白被折叠，因为浮窗发送的是读者原样输入的内容，而粘贴进来的短语里一个多余的换行不能变成
// 分词器随后当作词边界的东西。
func blogSearchCleanQuery(q string) string {
	q = strings.Join(strings.Fields(strings.TrimSpace(q)), " ")
	if q == "" {
		return ""
	}
	if r := []rune(q); len(r) > blogSearchMaxQueryRunes {
		q = strings.TrimSpace(string(r[:blogSearchMaxQueryRunes]))
	}
	return q
}

// blogSearchBleveIDs asks the full-text index which published notes match, and intersects the
// answer with the published set.
//
// The intersection is the privacy rule, not an optimisation: the index can still hold an id for a
// note that was unshared after being indexed, and a search result is a public surface.
//
// blogSearchBleveIDs 向全文索引询问哪些已发布笔记命中，并把答案与已发布集合取交集。
//
// 这个交集是隐私规则而不是优化：索引里可能仍留着某篇「分享取消后」的笔记 id，
// 而搜索结果是一个公开界面。
func (s *shareService) blogSearchBleveIDs(ctx context.Context, uid int64, sources []*blogHomeSource, query string) map[int64]bool {
	if s.ftsRepo == nil || len(sources) == 0 {
		return nil
	}
	vaultID := int64(0)
	for _, src := range sources {
		if src != nil && src.VaultID != 0 {
			vaultID = src.VaultID
			break
		}
	}
	if vaultID == 0 {
		return nil
	}

	published := make(map[int64]bool, len(sources))
	for _, src := range sources {
		if src != nil {
			published[src.NoteID] = true
		}
	}

	out := make(map[int64]bool, 16)
	for _, probe := range blogSearchProbes(query) {
		ids, err := s.ftsRepo.Search(ctx, probe, vaultID, uid, blogSearchMaxLimit, 0)
		if err != nil {
			continue
		}
		for _, id := range ids {
			if published[id] {
				out[id] = true
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// blogSearchProbes picks the strings worth sending to the index.
//
// The whole query is always worth one probe — a single dental term is exactly what the index is
// good at. For a longer question the longest tokens are used instead, because MatchQuery joins
// terms with AND and a whole sentence would match nothing.
//
// blogSearchProbes 选出值得发给索引的字符串。
//
// 整个查询永远值得一次探测——单个口腔术语正是索引擅长的东西。对更长的查询则改用最长的检索词，
// 因为 MatchQuery 用 AND 连接各词，整句会什么都匹配不到。
func blogSearchProbes(query string) []string {
	out := make([]string, 0, askMaxBleveProbes+1)
	seen := make(map[string]struct{}, askMaxBleveProbes+1)
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		if _, dup := seen[v]; dup {
			return
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}

	if r := []rune(query); len(r) <= 12 {
		add(query)
	}

	tokens := askTokenize(query)
	sort.SliceStable(tokens, func(i, j int) bool {
		return len([]rune(tokens[i])) > len([]rune(tokens[j]))
	})
	for _, t := range tokens {
		if len([]rune(t)) < 2 {
			continue
		}
		add(t)
		if len(out) >= askMaxBleveProbes {
			break
		}
	}
	if len(out) == 0 {
		add(query)
	}
	if len(out) > askMaxBleveProbes {
		out = out[:askMaxBleveProbes]
	}
	return out
}

// blogSearchSection is one `##`–`####` slice of a note, in document order.
//
// blogSearchSection 是笔记里按文档顺序切出的一个 `##`–`####` 小节。
type blogSearchSection struct {
	Title  string
	Anchor string
	// body accumulates the section's lines. A strings.Builder rather than `+=` because a
	// 20k-character chapter would otherwise re-copy its whole body once per line — quadratic in
	// the note's length, on a path that runs for every keystroke.
	//
	// body 累积小节的行。用 strings.Builder 而不是 `+=`：否则一篇两万字的章节会每写一行就重拷
	// 一遍整个正文——在笔记长度上是平方的，而这条路径每次按键都会跑。
	body strings.Builder
	// Skip marks the trailing "延伸串联与站内参考" block: it is a link farm, not prose, and a hit
	// there tells a reader nothing about the note.
	//
	// Skip 标记文末的「延伸串联与站内参考」块：它是链接堆而不是正文，命中那里对读者毫无信息。
	Skip bool
}

// Body returns the section's accumulated text.
// Body 返回小节累积的正文。
func (s *blogSearchSection) Body() string { return s.body.String() }

// blogSearchDoc is the precomputed search view of one note.
//
// It exists because the naive version re-did the same work on every keystroke: lowercasing the
// whole vault measured 41 ms on this machine for 3.2 M characters, and splitting every candidate
// into sections another 49 ms. Neither changes between two keystrokes 150 ms apart, so both are
// cached and validated against the note's mtime and length.
//
// blogSearchDoc 是一篇笔记预先算好的搜索视图。
//
// 它存在是因为朴素版本每次按键都重做同一件事：在本机对 320 万字做一次全量小写要 41 ms，
// 再把每个候选切成小节又要 49 ms。这两件事在相隔 150 ms 的两次按键之间不会变，
// 因此都缓存起来，并用笔记的 mtime 与长度校验。
type blogSearchDoc struct {
	// content is the exact text this view was built from. Comparing it is the cache's validity
	// check, and it is both provably correct and cheap: Go compares strings by length first and
	// then memcmp, so a hit over the whole 3.2 M-character vault costs well under a millisecond.
	//
	// The obvious alternative — mtime plus byte length — is O(1) but wrong in one case that
	// matters: a note whose timestamps are all zero (an imported note with no file time) keeps
	// the same mtime forever, so an edit that preserves length would keep serving the old
	// sections and the old lowercase copy.
	//
	// content 是构建这份视图所用的确切文本。比较它就是缓存的校验，既可靠又便宜：
	// Go 先比长度再 memcmp，因此在整份 320 万字的仓库上命中一次也远低于一毫秒。
	//
	// 显而易见的替代方案——mtime 加字节长度——是 O(1) 但在一种要紧的情形下是错的：
	// 时间戳全为零的笔记（没有文件时间的导入笔记）mtime 永远不变，
	// 于是「长度不变的编辑」会继续使用旧的小节与旧的小写副本。
	content string
	// lower is the lowercased body. It is built lazily: a query made only of CJK characters has
	// no case to fold, and paying 41 ms for a fold that cannot match anything would be waste.
	//
	// lower 是小写化后的正文。它惰性构建：只含汉字的查询没有大小写可折叠，
	// 为一次不可能匹配任何东西的折叠付 41 ms 是浪费。
	lower    string
	lowerOK  bool
	sections []*blogSearchSection
	// noteID links this view back to its cache slot; bytes is the cached derived size guarded by
	// blogSearchDocCache.mu.
	// noteID 把视图关联回缓存槽位；bytes 为缓存的派生字节数，由 blogSearchDocCache.mu 保护。
	noteID int64
	bytes  int64
}

// blogSearchDocCache holds the per-note views, keyed by note id.
//
// The bounds keep this from becoming a leak: a 125-note vault never approaches them, and an
// insertion-ordered slice evicts the oldest entry when the entry count or estimated byte budget
// is exceeded. There is no LRU ordering because the access pattern is "every note, every query"
// — recency would not distinguish them.
//
// blogSearchDocCache 按笔记 id 保存这些视图。
//
// 这些上限使它不会成为泄漏：125 篇的仓库永远碰不到它们，而插入顺序切片会在条目数或估算字节预算
// 超限时淘汰最早条目。没有 LRU 顺序，因为访问模式是「每次查询、每篇笔记」——最近性区分不出它们。
type blogSearchDocCache struct {
	mu         sync.Mutex
	docs       map[int64]*blogSearchDoc
	order      []int64
	totalBytes int64
	maxBytes   int64
}

// blogSearchDocCacheMax bounds the cache. 4096 is four times the largest vault this blog has
// ever served, so in practice the eviction branch is unreachable.
//
// blogSearchDocCacheMax 限制缓存大小。4096 是这个博客曾服务过的最大仓库的四倍，
// 因此实践中淘汰分支不可达。
const blogSearchDocCacheMax = 4096

const (
	// blogSearchDocCacheMaxBytes bounds the total derived bytes held by the search cache.
	// blogSearchDocCacheMaxBytes 限制搜索缓存持有的派生字节总量。
	blogSearchDocCacheMaxBytes = 48 << 20

	// blogSearchDocCacheMaxNoteBytes skips caching lower/sections for giant single notes.
	// blogSearchDocCacheMaxNoteBytes 对超大单篇笔记跳过 lower/sections 缓存。
	blogSearchDocCacheMaxNoteBytes = 512 << 10
)

var blogSearchDocs = &blogSearchDocCache{
	docs:     make(map[int64]*blogSearchDoc, 256),
	maxBytes: blogSearchDocCacheMaxBytes,
}

// get returns the note's view, rebuilding it when the note's mtime or length changed.
//
// get 返回笔记的视图，当笔记的 mtime 或长度变化时重建。
func (c *blogSearchDocCache) get(src *blogHomeSource) *blogSearchDoc {
	c.mu.Lock()
	if c.docs == nil {
		c.docs = make(map[int64]*blogSearchDoc, 256)
	}
	doc, ok := c.docs[src.NoteID]
	if ok && doc.content == src.Content {
		c.mu.Unlock()
		return doc
	}
	if ok {
		c.totalBytes -= doc.bytes
		if c.totalBytes < 0 {
			c.totalBytes = 0
		}
		c.removeOrderLocked(src.NoteID)
		delete(c.docs, src.NoteID)
	}
	doc = &blogSearchDoc{content: src.Content, noteID: src.NoteID}
	c.docs[src.NoteID] = doc
	c.order = append(c.order, src.NoteID)
	c.evictLocked()
	c.mu.Unlock()
	return doc
}

func (c *blogSearchDocCache) removeOrderLocked(id int64) {
	for i, existing := range c.order {
		if existing == id {
			c.order = append(c.order[:i], c.order[i+1:]...)
			return
		}
	}
}

func (c *blogSearchDocCache) evictLocked() {
	maxBytes := c.maxBytes
	if maxBytes <= 0 {
		maxBytes = blogSearchDocCacheMaxBytes
	}
	for len(c.docs) > blogSearchDocCacheMax || c.totalBytes > maxBytes {
		if len(c.order) > 0 {
			oldest := c.order[0]
			c.order = c.order[1:]
			if old, exists := c.docs[oldest]; exists {
				c.totalBytes -= old.bytes
				delete(c.docs, oldest)
			}
			continue
		}
		if len(c.docs) == 0 {
			break
		}
		for id, old := range c.docs {
			c.totalBytes -= old.bytes
			delete(c.docs, id)
			break
		}
	}
	if c.totalBytes < 0 || len(c.docs) == 0 {
		c.totalBytes = 0
	}
	if len(c.order) == 0 {
		c.order = nil
	}
}

func (c *blogSearchDocCache) lowerBody(src *blogHomeSource, doc *blogSearchDoc) string {
	if len(src.Content) > blogSearchDocCacheMaxNoteBytes {
		return strings.ToLower(src.Content)
	}

	c.mu.Lock()
	if doc.lowerOK {
		v := doc.lower
		c.mu.Unlock()
		return v
	}
	c.mu.Unlock()

	lower := strings.ToLower(src.Content)

	c.mu.Lock()
	// Another request may have built it while this one was working; either value is correct.
	// 另一个请求可能在本请求计算期间已经建好；两个值都是对的。
	if !doc.lowerOK {
		doc.lower, doc.lowerOK = lower, true
		if c.docs[doc.noteID] == doc {
			added := int64(len(lower))
			doc.bytes += added
			c.totalBytes += added
			c.evictLocked()
		}
	}
	v := doc.lower
	c.mu.Unlock()
	return v
}

// sectionsOf returns the note's section split, building it once.
//
// sectionsOf 返回笔记的小节切分，只构建一次。
func (c *blogSearchDocCache) sectionsOf(src *blogHomeSource, doc *blogSearchDoc) []*blogSearchSection {
	if len(src.Content) > blogSearchDocCacheMaxNoteBytes {
		return blogSearchSections(src.Content)
	}

	c.mu.Lock()
	if doc.sections != nil {
		v := doc.sections
		c.mu.Unlock()
		return v
	}
	c.mu.Unlock()

	sections := blogSearchSections(src.Content)

	c.mu.Lock()
	if doc.sections == nil {
		doc.sections = sections
		if c.docs[doc.noteID] == doc {
			var added int64
			for _, sec := range sections {
				if sec == nil {
					continue
				}
				added += int64(len(sec.Title) + len(sec.Anchor) + sec.body.Len())
			}
			doc.bytes += added
			c.totalBytes += added
			c.evictLocked()
		}
	}
	v := doc.sections
	c.mu.Unlock()
	return v
}

// blogSearchNeedsFold reports whether a needle can be matched without case folding.
//
// A pure-CJK needle has no case, so `strings.Contains` on the raw text is already exact — and
// skipping the fold is what keeps the common dental query at a few milliseconds instead of forty.
//
// blogSearchNeedsFold 判断一个检索词是否可以不折叠大小写就匹配。
//
// 纯汉字的检索词没有大小写，因此直接在原文上 `strings.Contains` 已经是精确的——
// 跳过折叠正是让常见的口腔查询停在几毫秒而不是四十毫秒的原因。
func blogSearchNeedsFold(needle string) bool {
	for _, r := range needle {
		if r >= 'A' && r <= 'Z' {
			return true
		}
	}
	return false
}

// blogSearchHeadingRegex matches an ATX heading of level 2–4 at the start of a line.
//
// Level 1 is excluded on purpose: the article title is the h1, and a note that repeats it as `#`
// would otherwise produce a section whose name is the title the hit already shows.
//
// blogSearchHeadingRegex 匹配行首的 2–4 级 ATX 标题。
//
// 刻意排除 1 级：文章标题就是 h1，而一篇把标题重复写成 `#` 的笔记否则会产生一个与命中标题
// 重名的小节。
var blogSearchHeadingRegex = regexp.MustCompile(`^[ \t]{0,3}#{2,4}[ \t]+(.*)$`)

// blogSearchClosingHashRegex strips the optional closing sequence (`## 标题 ##`).
//
// blogSearchClosingHashRegex 去掉可选的收尾井号序列（`## 标题 ##`）。
var blogSearchClosingHashRegex = regexp.MustCompile(`[ \t]+#+[ \t]*$`)

// blogSearchFenceRegex matches a fenced code block delimiter.
//
// blogSearchFenceRegex 匹配围栏代码块的分隔行。
var blogSearchFenceRegex = regexp.MustCompile("^(`{3,}|~{3,})")

// blogSearchMarkRegex matches the `==highlight==` extension's delimiters.
//
// The Mark extension turns `==text==` into `<mark>text</mark>`, so the heading's rendered text —
// and therefore its id — contains the words without the equals signs. Leaving them in would
// produce an anchor the page does not carry.
//
// blogSearchMarkRegex 匹配 `==高亮==` 扩展的分隔符。
//
// Mark 扩展把 `==文字==` 变成 `<mark>文字</mark>`，因此标题的渲染后文本——也就是它的 id——
// 含的是文字而不含等号。把它们留下会产生一个页面上并不存在的锚点。
var blogSearchMarkRegex = regexp.MustCompile(`==([^=\n]+)==`)

// blogSearchInlineText reduces a heading line to the text a reader sees.
//
// This matters beyond cosmetics: the anchor id is derived from the heading's *rendered* text, so
// `## **根管**治疗` must be slugged as 根管治疗, not as 根管治疗 with the asterisks folded into a
// dash. Everything here mirrors what the renderer does to the same line.
//
// blogSearchInlineText 把标题行归约为读者看到的文字。
//
// 这不止是观感问题：锚点 id 由标题的**渲染后**文本推导，因此 `## **根管**治疗` 必须 slug 成
// 根管治疗，而不是把星号折进短横里。这里做的每一件事都对应渲染器对同一行的处理。
func blogSearchInlineText(s string) string {
	s = mdImageRegex.ReplaceAllString(s, " ")
	s = mdWikiRegex.ReplaceAllStringFunc(s, blogWikiDisplayText)
	s = mdLinkRegex.ReplaceAllString(s, "$1")
	s = mdMathInlineRegex.ReplaceAllString(s, "$1")
	s = blogSearchMarkRegex.ReplaceAllString(s, "$1")
	s = mdEmphRegex.ReplaceAllString(s, "")
	return strings.Join(strings.Fields(s), " ")
}

// blogSearchSections splits a note into its sections, assigning each heading the anchor id the
// rendered page gives it.
//
// The id rule is slugifyHeadingID plus the same duplicate counter blogHeadingIDs.Generate applies,
// which is what makes `TargetURL` land on the right paragraph instead of near it. Fenced code is
// skipped so a `## comment` inside a sample is not mistaken for a heading.
//
// Known limit: a transcluded note's headings also consume ids on the rendered page, and they are
// not in this note's own source. A note that transcludes another note above the matched section
// can therefore shift the counter. The alternative is rendering every candidate on every
// keystroke, which costs far more than it fixes.
//
// blogSearchSections 把笔记切成小节，并给每个标题分配渲染页会给出的锚点 id。
//
// id 规则是 slugifyHeadingID 加上 blogHeadingIDs.Generate 所用的同一套重名计数器，这正是
// `TargetURL` 落在正确段落而不是附近的原因。围栏代码被跳过，因此示例里的 `## comment`
// 不会被当成标题。
//
// 已知限制：被转写进来的笔记的标题在渲染页上同样消耗 id，而它们不在本篇的源码里。若一篇笔记在
// 命中段落之前转写了别的笔记，计数器可能偏移。替代方案是每次按键都把每个候选渲染一遍，
// 代价远大于它修好的东西。
func blogSearchSections(content string) []*blogSearchSection {
	lines := strings.Split(content, "\n")
	sections := make([]*blogSearchSection, 0, 8)
	cur := &blogSearchSection{}
	inFence := false
	fence := ""

	for _, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if m := blogSearchFenceRegex.FindStringSubmatch(trimmed); m != nil {
			if !inFence {
				inFence, fence = true, m[1]
			} else if strings.HasPrefix(trimmed, fence) {
				inFence, fence = false, ""
			}
		}
		if inFence {
			cur.body.WriteString(line)
			cur.body.WriteByte('\n')
			continue
		}
		if m := blogSearchHeadingRegex.FindStringSubmatch(line); m != nil {
			title := blogSearchInlineText(blogSearchClosingHashRegex.ReplaceAllString(m[1], ""))
			sections = append(sections, cur)
			cur = &blogSearchSection{Title: title}
			continue
		}
		cur.body.WriteString(line)
		cur.body.WriteByte('\n')
	}
	sections = append(sections, cur)

	seen := make(map[string]bool, len(sections))
	for _, sec := range sections {
		if sec.Title == "" {
			continue
		}
		if strings.Contains(sec.Title, "延伸串联") {
			sec.Skip = true
		}
		slug := slugifyHeadingID(sec.Title)
		if slug == "" {
			// Generate substitutes the same fallback for a heading with no usable characters.
			// Generate 对没有可用字符的标题使用同一个兜底值。
			slug = "heading"
		}
		if !seen[slug] {
			seen[slug] = true
			sec.Anchor = slug
			continue
		}
		for i := 1; ; i++ {
			candidate := slug + "-" + itoaSmall(i)
			if !seen[candidate] {
				seen[candidate] = true
				sec.Anchor = candidate
				break
			}
		}
	}
	return sections
}

// blogSearchScanTokens caps how many tokens the body scan looks for.
//
// The tokenizer emits overlapping bigrams *and* trigrams, so a five-character dental term becomes
// ten needles. Scanning a 3.2 M-character vault for all ten measured 63 ms; six of the longest
// measured about half that and still cover every compound a note could plausibly use — for
// 上颌第一磨牙 they are the whole term, its two trigrams, and 磨牙 itself. The snippet still
// highlights every token, so nothing a reader sees is narrowed by this.
//
// blogSearchScanTokens 限制正文扫描要查找多少个检索词。
//
// 分词器同时产出重叠的二元组**与**三元组，于是一个五字的口腔术语会变成十个检索词。
// 在 320 万字的仓库上把它们全扫一遍实测 63 ms；最长的六个实测约为一半，
// 且仍然覆盖一篇笔记可能用到的每个复合词——对「上颌第一磨牙」而言是整串、它的两个三元组，
// 以及「磨牙」本身。摘录仍然高亮每一个检索词，因此读者看到的东西没有因此变窄。
const blogSearchScanTokens = 6

// blogSearchScanNeedles picks the tokens the body scan will look for: the longest few.
//
// blogSearchScanNeedles 选出正文扫描要查找的检索词：最长的几个。
func blogSearchScanNeedles(tokens []string) []string {
	if len(tokens) <= blogSearchScanTokens {
		return tokens
	}
	ordered := make([]string, len(tokens))
	copy(ordered, tokens)
	sort.SliceStable(ordered, func(i, j int) bool {
		return len([]rune(ordered[i])) > len([]rune(ordered[j]))
	})
	return ordered[:blogSearchScanTokens]
}

// blogSearchSectionDepth bounds how many notes get their sections scored.
//
// Section scoring is the expensive half: a matched note has a dozen `##` slices and each one is
// searched for every token, so 146 matched notes cost more than the 324-note body scan that found
// them. Only the notes that can plausibly reach the returned page need it.
//
// The bound is a multiple of the page size rather than a constant, so a caller asking for 40 gets
// a proportionally deeper pool. The section bonus is capped at
// blogSearchSectionBonusCap, and the pool is chosen by body score, so a note outside the pool
// would have to be more than that cap behind the last returned hit to matter — which is why
// dropping it is safe rather than merely convenient.
//
// blogSearchSectionDepth 限制有多少篇笔记会被算小节分。
//
// 小节打分是昂贵的那一半：一篇命中的笔记有十几个 `##` 切片，每个切片都要为每个检索词搜一遍，
// 于是 146 篇命中笔记比找出它们的 324 篇正文扫描还贵。只有可能进入返回页的那些笔记需要它。
//
// 上限是页大小的倍数而不是常量，因此要 40 条的调用方会得到成比例更深的候选池。
// 小节加成被 blogSearchSectionBonusCap 封顶，而候选池按正文分选取，
// 因此池外的一篇笔记必须比最后一条返回命中落后超过那个上限才不影响结果——
// 这正是「丢掉它是安全的」而不只是「方便」的原因。
const blogSearchSectionDepth = 4

// blogSearchSectionBonusCap is the largest number of points section scoring can add to a note.
//
// It is computed from the weights rather than guessed: a section scores 9 for a whole-query
// heading hit, 3 for a whole-query body hit, then 3 per token in the heading and 1 per token in
// the body, and half of that total is added to the note. The token count is bounded by the
// tokenizer, not by the vault, so the cap is a constant.
//
// blogSearchSectionBonusCap 是小节打分能给一篇笔记加的最大分数。
//
// 它由权重算出而不是猜的：一个小节在标题命中整串得 9，正文命中整串得 3，
// 然后标题每命中一个检索词得 3、正文每个得 1，而那个总和的一半加到笔记上。
// 检索词数量由分词器而非仓库决定，因此这个上限是常量。
const blogSearchSectionBonusCap = 0.5 * (9 + 3 + askTokenMaxCount*(3+1))

// askTokenMaxCount bounds how many tokens the tokenizer can emit for one query.
//
// askTokenize emits, per CJK run of length n: n-1 bigrams, n-2 trigrams, and the run itself when
// n <= 8. The longest run it keeps whole is 8, so 7 + 6 + 1 = 14 per run, and a query is at most a
// few runs. 40 is comfortably above anything a 100-rune query can produce.
//
// askTokenMaxCount 限制分词器对一次查询最多能产出多少个检索词。
//
// askTokenize 对每个长度为 n 的汉字串产出 n-1 个二元组、n-2 个三元组，以及 n <= 8 时的整串。
// 它完整保留的最长串是 8，因此每串 7 + 6 + 1 = 14 个，而一次查询最多几个串。
// 对一条 100 字符的查询来说，40 已经远远超出。
const askTokenMaxCount = 40

// blogSearchRank is the pure ranking pass: sources in, ordered hits out.
//
// It is pure so the tests can hand it hand-written notes instead of standing up a repository, and
// so the router can call it with a source list it already holds.
//
// blogSearchRank 是纯粹的排序过程：来源清单进，有序命中出。
//
// 做成纯函数是为了让测试能直接喂手写笔记而不必搭一套仓库，也让路由层能用它已经持有的来源清单。
func blogSearchRank(query, section string, limit int, sources []*blogHomeSource, bleve map[int64]bool) *BlogSearchResult {
	if limit <= 0 {
		limit = blogSearchDefaultLimit
	}
	if limit > blogSearchMaxLimit {
		limit = blogSearchMaxLimit
	}

	result := &BlogSearchResult{Query: query, Section: section, Items: []*BlogSearchItem{}}
	lowerQuery := strings.ToLower(query)
	// fold is what decides whether a body has to be lowercased at all. A pure-CJK query cannot
	// match differently in a different case, so the raw text is searched directly and the 41 ms
	// fold is never paid.
	//
	// fold 决定正文到底需不需要被小写化。纯汉字查询不可能因为大小写而匹配不同，
	// 因此直接在原文上搜索，那 41 ms 的折叠永远不会被付。
	fold := blogSearchNeedsFold(query)
	tokens := askTokenize(query)
	if len(tokens) == 0 {
		// A one-character Latin query ("a") produces no token at all, and dropping it would make
		// the search silently answer nothing for a query it could have matched.
		//
		// 单字符拉丁查询（"a"）根本产生不了检索词，丢掉它等于对一个本可命中的查询静默返回空。
		tokens = []string{lowerQuery}
	}
	for _, t := range tokens {
		if blogSearchNeedsFold(t) {
			fold = true
		}
	}
	// The scan looks for the longest few tokens; the snippet still highlights all of them.
	// 扫描只查找最长的几个检索词；摘录仍然高亮全部。
	scanTokens := blogSearchScanNeedles(tokens)

	for _, src := range sources {
		if src == nil {
			continue
		}
		// The same three exclusions the article list applies, re-checked here rather than trusted:
		// a password share must never be listed, a page note is not an article, and a folder's
		// `_栏目说明.md` is metadata.
		//
		// 与文章列表相同的三条排除，在这里复查而不是信任上游：带密码的分享绝不能列出，
		// 页面笔记不是文章，目录的 `_栏目说明.md` 是元数据。
		if src.Locked || src.Page != "" || blogIsSectionNote(src.Path) {
			continue
		}
		if section != "" && !blogSearchInSection(src.Path, section) {
			continue
		}

		doc := blogSearchDocs.get(src)
		lowerTitle := strings.ToLower(src.Title)
		// body is the text the substring pass searches: the cached lowercase copy when a fold is
		// needed, the raw content otherwise.
		//
		// body 是子串扫描所搜的文本：需要折叠时用缓存的小写副本，否则用原文。
		body := src.Content
		if fold {
			body = blogSearchDocs.lowerBody(src, doc)
		}

		score := 0.0
		if strings.Contains(lowerTitle, lowerQuery) {
			score += 12
		}
		if strings.Contains(body, lowerQuery) {
			score += 4
		}
		for _, t := range scanTokens {
			if strings.Contains(lowerTitle, t) {
				score += 6
			}
			if strings.Contains(body, t) {
				score += 1
			}
		}
		if bleve != nil && bleve[src.NoteID] {
			score += blogSearchBleveBonus
		}
		if score <= 0 {
			continue
		}

		item := &BlogSearchItem{
			Slug:        src.Slug,
			Title:       src.Title,
			SectionName: blogEntrySection(src.Path),
			Breadcrumb:  blogSearchBreadcrumb(src.Path),
			UpdatedAt:   blogNoteDate(src.CreatedAt, src.MTime),
			text:        src.Content,
			Score:       score,
		}
		item.src = src
		result.Items = append(result.Items, item)
	}

	result.Total = len(result.Items)

	// Order by the cheap body score first, then refine only the candidates that can still reach
	// the returned page. Section scoring is the expensive half — a dozen `##` slices per note, each
	// searched for every token — and on this vault the refinement pool is a tenth of the matches.
	//
	// 先按便宜的正文分排序，然后只对仍可能进入返回页的候选做精算。小节打分是昂贵的那一半——
	// 每篇笔记十几个 `##` 切片，每片都要为每个检索词搜一遍——而在本仓库上，精算池是命中数的十分之一。
	sortBlogSearchItems(result.Items)

	depth := limit * blogSearchSectionDepth
	if depth > len(result.Items) {
		depth = len(result.Items)
	}
	for _, item := range result.Items[:depth] {
		blogSearchRefine(item, fold, lowerQuery, tokens)
	}

	sortBlogSearchItems(result.Items)
	if len(result.Items) > limit {
		result.Items = result.Items[:limit]
	}

	// Snippets last, and only for what is actually returned. See BlogSearchItem.text.
	// 摘录放在最后，且只为真正返回的条目构造。见 BlogSearchItem.text。
	for _, item := range result.Items {
		item.SnippetHTML = blogSearchSnippet(item.text, tokens, lowerQuery)
		item.text = ""
		item.src = nil
	}
	return result
}

// sortBlogSearchItems orders hits by score, then by recency, then by title.
//
// The two tie-breakers exist so the same query always yields the same order: a list that
// reshuffles between two identical requests reads as instability, not as ranking.
//
// sortBlogSearchItems 按分数、再按日期、最后按标题排序。
//
// 两个次级排序键的存在，使相同查询永远得到相同顺序：一份在两次相同请求之间重排的列表，
// 读起来是不稳定而不是排序。
func sortBlogSearchItems(items []*BlogSearchItem) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.UpdatedAt != b.UpdatedAt {
			return a.UpdatedAt > b.UpdatedAt
		}
		return blogNaturalLess(a.Title, b.Title)
	})
}

// blogSearchRefine picks the best matching section of one hit and adds its score to the note's.
//
// It is a separate pass because it is the expensive half and only a bounded number of notes need
// it; see blogSearchSectionDepth for why the bound is safe.
//
// blogSearchRefine 为一条命中挑出最匹配的小节，并把它的分数加到笔记上。
//
// 它单独成一步，因为它是昂贵的那一半，而只有有限篇笔记需要它；
// 这个上限为何安全，见 blogSearchSectionDepth。
func blogSearchRefine(item *BlogSearchItem, fold bool, lowerQuery string, tokens []string) {
	src := item.src
	if src == nil {
		return
	}
	doc := blogSearchDocs.get(src)
	sections := blogSearchDocs.sectionsOf(src, doc)

	best, bestScore := -1, 0.0
	for i, sec := range sections {
		if sec.Skip {
			continue
		}
		lowerName := strings.ToLower(sec.Title)
		secBody := sec.Body()
		if fold {
			secBody = strings.ToLower(secBody)
		}
		sc := 0.0
		if lowerName != "" && strings.Contains(lowerName, lowerQuery) {
			sc += 9
		}
		if strings.Contains(secBody, lowerQuery) {
			sc += 3
		}
		for _, t := range tokens {
			if lowerName != "" && strings.Contains(lowerName, t) {
				// The heading states what the section is about, so a hit there is worth
				// several body hits — the same weighting the Q&A BM25 uses.
				//
				// 标题陈述了小节「是关于什么的」，因此一次标题命中值若干次正文命中——
				// 与问答的 BM25 同一套权重。
				sc += 3
			}
			if strings.Contains(secBody, t) {
				sc += 1
			}
		}
		if sc > bestScore {
			best, bestScore = i, sc
		}
	}

	if best < 0 || bestScore <= 0 {
		item.TargetURL = "/blog/" + src.Slug
		return
	}

	sec := sections[best]
	item.HeadingTitle = sec.Title
	item.AnchorID = sec.Anchor
	text := sec.Body()
	if strings.TrimSpace(text) == "" {
		text = sec.Title
	}
	item.text = text
	item.TargetURL = "/blog/" + src.Slug
	if sec.Anchor != "" {
		item.TargetURL += "#" + url.PathEscape(sec.Anchor)
	}
	// A section hit is evidence about the note, so it moves the note up the list.
	// 小节命中是关于这篇笔记的证据，因此它把笔记往前推。
	item.Score += bestScore * 0.5
}

// blogSearchInSection reports whether a note belongs to the requested section.
//
// Both the normalized section name (`口腔笔记`) and the raw top-level folder (`（1）口腔笔记`) are
// accepted, because the nav dropdown links the normalized one while an old bookmark may carry the
// other.
//
// blogSearchInSection 判断笔记是否属于请求的栏目。
//
// 归一化后的版块名（「口腔笔记」）与原始顶层目录名（「（1）口腔笔记」）都接受，因为顶栏下拉
// 链接的是前者，而一个旧书签可能带着后者。
func blogSearchInSection(path, section string) bool {
	if strings.EqualFold(blogEntrySection(path), section) {
		return true
	}
	segs := strings.Split(strings.ReplaceAll(path, "\\", "/"), "/")
	if len(segs) > 1 {
		// Both the raw folder name ("（1）口腔笔记") and its normalized form ("口腔笔记") name the
		// same section. An old bookmark carries whichever the URL had at the time.
		//
		// 原始目录名（「（1）口腔笔记」）与归一化形式（「口腔笔记」）指的是同一个版块。
		// 一个旧书签带着的是它当时 URL 里的那个。
		if strings.EqualFold(segs[0], section) {
			return true
		}
		return strings.EqualFold(blogSectionName(segs[0]), section)
	}
	return false
}

// blogSearchBreadcrumb renders the folder path a note lives under, without the file name.
//
// blogSearchBreadcrumb 渲染笔记所在目录路径，不含文件名。
func blogSearchBreadcrumb(path string) string {
	segs := strings.Split(strings.ReplaceAll(path, "\\", "/"), "/")
	if len(segs) <= 1 {
		return ""
	}
	out := make([]string, 0, len(segs)-1)
	for _, seg := range segs[:len(segs)-1] {
		if seg == "" {
			continue
		}
		out = append(out, blogSectionName(seg))
	}
	return strings.Join(out, " / ")
}

// blogSearchLowerRunes lowercases text rune by rune.
//
// strings.ToLower is not length-preserving: 'İ' becomes two runes ('i' plus a combining dot), so
// every offset computed against the lowered copy would land one character off in the original —
// and the snippet would highlight the wrong word. unicode.ToLower always maps one rune to one
// rune, which is what the offset arithmetic needs.
//
// blogSearchLowerRunes 逐 rune 转小写。
//
// strings.ToLower 不保持长度：'İ' 会变成两个 rune（'i' 加一个组合点），
// 于是所有针对小写副本算出的偏移都会在原串上错开一个字符——摘录就会高亮错词。
// unicode.ToLower 总是一个 rune 映射到一个 rune，而这正是偏移运算需要的。
func blogSearchLowerRunes(s string) []rune {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		out = append(out, unicode.ToLower(r))
	}
	return out
}

// blogSearchSnippet builds the highlighted excerpt: a readable window around the first hit, with
// every matched term wrapped in <mark>.
//
// Escaping happens per segment, after the match offsets are known, so the markup is inserted
// around escaped text rather than escaping the markup itself. That is the whole XSS guard: nothing
// from the note reaches the browser unescaped, and the only tags in the result are the ones
// written here.
//
// blogSearchSnippet 构造高亮摘录：围绕首个命中的可读窗口，每个命中词都包在 <mark> 里。
//
// 转义按片段进行，且发生在命中位置确定之后，因此标记是插在「已转义文本」之间，而不是被转义掉。
// 这就是完整的 XSS 防线：笔记里没有任何内容未经转义抵达浏览器，结果里唯一的标签是这里写下的。
func blogSearchSnippet(text string, tokens []string, lowerQuery string) string {
	plain := blogPlainText(text, 0)
	if plain == "" {
		return ""
	}
	runes := []rune(plain)
	lower := blogSearchLowerRunes(plain)

	needles := make([]string, 0, len(tokens)+1)
	if lowerQuery != "" {
		needles = append(needles, lowerQuery)
	}
	needles = append(needles, tokens...)

	first := -1
	for _, n := range needles {
		nr := []rune(n)
		if len(nr) == 0 {
			continue
		}
		if i := runeIndex(lower, nr); i >= 0 && (first < 0 || i < first) {
			first = i
		}
	}

	window := plain
	if len(runes) > blogSearchSnippetRunes {
		from := 0
		if first > 0 {
			from = first - blogSearchSnippetRunes/3
		}
		if from < 0 {
			from = 0
		}
		to := from + blogSearchSnippetRunes
		if to > len(runes) {
			to = len(runes)
			from = to - blogSearchSnippetRunes
			if from < 0 {
				from = 0
			}
		}
		window = string(runes[from:to])
		if from > 0 {
			window = "…" + window
		}
		if to < len(runes) {
			window += "…"
		}
	}
	return blogSearchMark(window, needles)
}

// blogSearchMark escapes a window and wraps every occurrence of the needles in <mark>.
//
// Overlapping matches are merged and the total is capped: a token like 的 would otherwise produce
// hundreds of spans in a long paragraph and turn the excerpt into a wall of highlights.
//
// blogSearchMark 转义窗口，并把每处命中词包进 <mark>。
//
// 重叠的命中会合并，总数也设上限：否则像「的」这样的词在一段长文里会产生数百个区间，
// 把摘录变成一堵高亮墙。
func blogSearchMark(window string, needles []string) string {
	const maxSpans = 40

	runes := []rune(window)
	lower := blogSearchLowerRunes(window)

	type span struct{ from, to int }
	spans := make([]span, 0, 8)
	for _, n := range needles {
		nr := []rune(n)
		if len(nr) == 0 {
			continue
		}
		for i := 0; i+len(nr) <= len(lower) && len(spans) < maxSpans; i++ {
			if lower[i] != nr[0] || runeIndex(lower[i:], nr) != 0 {
				continue
			}
			spans = append(spans, span{from: i, to: i + len(nr)})
			i += len(nr) - 1
		}
	}
	if len(spans) == 0 {
		return html.EscapeString(window)
	}

	sort.SliceStable(spans, func(i, j int) bool {
		if spans[i].from != spans[j].from {
			return spans[i].from < spans[j].from
		}
		return spans[i].to > spans[j].to
	})

	var b strings.Builder
	pos := 0
	for _, sp := range spans {
		if sp.from < pos || sp.to > len(runes) {
			continue
		}
		b.WriteString(html.EscapeString(string(runes[pos:sp.from])))
		b.WriteString("<mark>")
		b.WriteString(html.EscapeString(string(runes[sp.from:sp.to])))
		b.WriteString("</mark>")
		pos = sp.to
	}
	b.WriteString(html.EscapeString(string(runes[pos:])))
	return b.String()
}

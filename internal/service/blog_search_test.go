package service

import (
	"strconv"
	"strings"
	"testing"
)

// newSearchSource builds one published note for the ranking tests.
//
// It fills only the fields the search reads, so a test that breaks because of an unrelated field
// is impossible: the fixture cannot express one.
//
// newSearchSource 为排序测试构造一篇已发布笔记。
//
// 它只填搜索会读的字段，因此「因为某个无关字段而失败的测试」不可能存在：夹具根本无法表达它。
func newSearchSource(id int64, path, content string) *blogHomeSource {
	title := path
	if i := strings.LastIndex(path, "/"); i >= 0 {
		title = path[i+1:]
	}
	title = strings.TrimSuffix(title, ".md")
	return &blogHomeSource{
		NoteID:    id,
		VaultID:   1,
		Path:      path,
		Title:     title,
		Slug:      "1." + strconv.FormatInt(id, 10) + "-abcdefghij",
		Content:   content,
		CreatedAt: "2026-01-02",
		MTime:     1_700_000_000_000,
		Summary:   blogPlainText(content, 90),
	}
}

// TestBlogSearchSectionsAnchorMatchesRenderer is the contract that makes a section hit land where
// it says it does.
//
// The expected ids are not hand-written: they come from rendering the same Markdown through the
// production goldmark configuration and reading the ids back out of the HTML. If slugifyHeadingID
// or the duplicate counter ever drifts, this test fails on the drift rather than on a stale
// literal.
//
// TestBlogSearchSectionsAnchorMatchesRenderer 是「小节命中真的落在它声称的位置」这条契约。
//
// 期望的 id 不是手写的：它们来自把同一段 Markdown 过一遍生产 goldmark 配置、再从 HTML 里读回
// id。一旦 slugifyHeadingID 或重名计数器漂移，这个测试会在漂移上失败，而不是在一个过期的字面量上。
func TestBlogSearchSectionsAnchorMatchesRenderer(t *testing.T) {
	md := newTestMarkdown()

	src := "# 第4章：牙及牙槽外科\n\n" +
		"## 1. 拔牙的适应证\n\n适应证正文。\n\n" +
		"## 2. 拔牙的并发症\n\n并发症正文，出血与干槽症。\n\n" +
		"### 2.1 干槽症\n\n干槽症正文。\n\n" +
		"## 2. 拔牙的并发症\n\n重复同名小节，必须拿到 -1 后缀。\n\n" +
		"```go\n## 这不是标题\n```\n\n" +
		"## 📚 延伸串联与站内参考\n\n- [[别的笔记]]\n"

	html := render(t, md, src)
	sections := blogSearchSections(src)

	// Every section with a title must carry an id that appears verbatim in the rendered page.
	for _, sec := range sections {
		if sec.Title == "" {
			continue
		}
		want := `id="` + sec.Anchor + `"`
		if !strings.Contains(html, want) {
			t.Errorf("section %q got anchor %q, which the rendered page does not carry", sec.Title, sec.Anchor)
		}
	}

	// And the specific cases this vault actually contains. Only the *first* occurrence of a
	// duplicated heading is checked: the second one legitimately carries the `-1` suffix.
	//
	// 以及本仓库真实存在的具体情形。只检查重名标题的**首次**出现：第二次出现理应携带 `-1` 后缀。
	cases := map[string]string{
		"1. 拔牙的适应证": "1-拔牙的适应证",
		"2. 拔牙的并发症": "2-拔牙的并发症",
		"2.1 干槽症":   "2-1-干槽症",
	}
	for title, want := range cases {
		for _, sec := range sections {
			if sec.Title != title {
				continue
			}
			if sec.Anchor != want {
				t.Errorf("section %q anchor = %q, want %q", title, sec.Anchor, want)
			}
			break
		}
	}

	// The duplicate heading must not collide with the first one.
	seen := map[string]int{}
	for _, sec := range sections {
		if sec.Title == "2. 拔牙的并发症" {
			seen[sec.Anchor]++
		}
	}
	if len(seen) != 2 {
		t.Fatalf("the duplicated heading produced %d distinct anchors, want 2: %v", len(seen), seen)
	}

	// The fenced sample must not become a section.
	for _, sec := range sections {
		if strings.Contains(sec.Title, "这不是标题") {
			t.Fatalf("a heading inside a fenced code block became a section: %q", sec.Title)
		}
	}

	// The trailing link farm is marked so ranking skips it.
	for _, sec := range sections {
		if strings.Contains(sec.Title, "延伸串联") && !sec.Skip {
			t.Fatalf("the trailing reference block must be marked Skip, got %+v", sec)
		}
	}
}

// TestBlogSearchRankPrefersSectionAndBuildsAnchor pins the user-visible promise: searching a term
// that only appears under a `###` returns a link that opens that section, not the article top.
//
// TestBlogSearchRankPrefersSectionAndBuildsAnchor 钉住读者可见的承诺：搜索一个只出现在 `###`
// 下的词，返回的链接打开那一节，而不是文章顶部。
func TestBlogSearchRankPrefersSectionAndBuildsAnchor(t *testing.T) {
	content := "# 第4章：牙及牙槽外科\n\n" +
		"## 1. 拔牙的适应证\n\n血压过高不宜拔牙。\n\n" +
		"## 2. 拔牙的并发症\n\n术中出血、术后感染与干槽症。\n\n" +
		"## 3. 各类牙拔除术\n\n上颌第一磨牙的三根分叉。\n"

	sources := []*blogHomeSource{newSearchSource(7, "（1）口腔笔记/第4章：牙及牙槽外科.md", content)}

	got := blogSearchRank("干槽症", "", 20, sources, nil)
	if got.Total != 1 || len(got.Items) != 1 {
		t.Fatalf("want exactly one hit, got %+v", got)
	}
	item := got.Items[0]
	if item.HeadingTitle != "2. 拔牙的并发症" {
		t.Errorf("HeadingTitle = %q, want the section that contains the term", item.HeadingTitle)
	}
	if item.AnchorID != "2-拔牙的并发症" {
		t.Errorf("AnchorID = %q, want the rendered heading id", item.AnchorID)
	}
	wantURL := "/blog/" + sources[0].Slug + "#2-%E6%8B%94%E7%89%99%E7%9A%84%E5%B9%B6%E5%8F%91%E7%97%87"
	if item.TargetURL != wantURL {
		t.Errorf("TargetURL = %q, want %q", item.TargetURL, wantURL)
	}
	if !strings.Contains(item.SnippetHTML, "<mark>干槽症</mark>") {
		t.Errorf("snippet does not highlight the term: %q", item.SnippetHTML)
	}
}

// TestBlogSearchRankTitleOnlyHasNoAnchor: a hit in the article title is not a hit in a section,
// and pointing at a random `##` would be worse than pointing at the top.
//
// TestBlogSearchRankTitleOnlyHasNoAnchor：命中在文章标题里不是命中在某个小节里，
// 指向一个随便的 `##` 比指向顶部更糟。
func TestBlogSearchRankTitleOnlyHasNoAnchor(t *testing.T) {
	sources := []*blogHomeSource{newSearchSource(3, "（1）口腔笔记/牙周炎.md", "## 病因\n\n菌斑。\n")}

	got := blogSearchRank("牙周炎", "", 20, sources, nil)
	if len(got.Items) != 1 {
		t.Fatalf("want one hit, got %+v", got)
	}
	if got.Items[0].AnchorID != "" || got.Items[0].HeadingTitle != "" {
		t.Errorf("a title-only hit must not claim a section: %+v", got.Items[0])
	}
	if got.Items[0].TargetURL != "/blog/"+sources[0].Slug {
		t.Errorf("TargetURL = %q, want the article itself", got.Items[0].TargetURL)
	}
}

// TestBlogSearchRankExcludesNonPublicNotes is the privacy and taxonomy boundary in one place.
//
// Three kinds of source must never appear: a password-protected share (private by definition), a
// page note (`page: about` / `page: friends` — a page, not an article), and a folder's
// `_栏目说明.md` (metadata). Each is a different reason and each has leaked somewhere before.
//
// TestBlogSearchRankExcludesNonPublicNotes 在一处守住隐私与分类的边界。
//
// 三类来源绝不能出现：带密码的分享（按定义是私密的）、页面笔记（`page: about` / `page: friends`
// ——那是页面不是文章）、目录的 `_栏目说明.md`（元数据）。三者理由各不相同，且各自都曾泄漏过。
func TestBlogSearchRankExcludesNonPublicNotes(t *testing.T) {
	locked := newSearchSource(1, "（1）口腔笔记/加密笔记.md", "## 根管治疗\n\n根管治疗正文。")
	locked.Locked = true

	about := newSearchSource(2, "（1）口腔笔记/关于我.md", "## 根管治疗\n\n关于页正文。")
	about.Page = "about"

	friends := newSearchSource(3, "（1）口腔笔记/友链.md", "## 根管治疗\n\n友链页正文。")
	friends.Page = "friends"

	section := newSearchSource(4, "（1）口腔笔记/_栏目说明.md", "## 根管治疗\n\n栏目说明。")

	ok := newSearchSource(5, "（1）口腔笔记/根管治疗.md", "## 根管治疗\n\n正常文章。")

	got := blogSearchRank("根管治疗", "", 20,
		[]*blogHomeSource{locked, about, friends, section, ok}, nil)

	if got.Total != 1 || len(got.Items) != 1 {
		t.Fatalf("only the ordinary article may be returned, got %d: %+v", got.Total, got.Items)
	}
	if got.Items[0].Slug != ok.Slug {
		t.Fatalf("returned %q, want the ordinary article %q", got.Items[0].Slug, ok.Slug)
	}
}

// TestBlogSearchRankEscapesSnippet is the XSS guard.
//
// A note's own text reaches the browser through SnippetHTML, which the template inserts
// unescaped because it carries <mark>. Everything except those tags must therefore already be
// escaped by the time it leaves the service — including a script tag the author typed, and
// including one that arrives through a heading.
//
// TestBlogSearchRankEscapesSnippet 是 XSS 防线。
//
// 笔记自己的文字经由 SnippetHTML 抵达浏览器，而模板因为要保留 <mark> 而原样插入它。因此除了那些
// 标签之外的一切，在离开服务层时就必须已经转义——包括作者亲手敲下的 script 标签，
// 也包括经由标题进来的那一个。
func TestBlogSearchRankEscapesSnippet(t *testing.T) {
	// The note text deliberately contains a bare "<" that survives plain-text cleaning (the tag
	// pattern requires a letter after "<", so "a < b" is prose, not markup) alongside a real tag
	// that the cleaner strips. Both halves matter: the tag must not survive, and the surviving
	// angle bracket must arrive escaped.
	//
	// 笔记正文刻意同时包含一个能穿过纯文本清洗的裸 "<"（标签模式要求 "<" 后跟字母，
	// 因此 "a < b" 是正文而不是标记）与一个会被清洗器剥掉的真实标签。两半都要紧：
	// 标签不能存活，而存活下来的尖括号必须以转义形态抵达。
	content := "## 根管治疗 <script>alert('x')</script>\n\n" +
		"正文里也有 a < b 与根管治疗。\n"

	sources := []*blogHomeSource{newSearchSource(9, "（1）口腔笔记/根管治疗.md", content)}
	got := blogSearchRank("根管治疗", "", 20, sources, nil)
	if len(got.Items) != 1 {
		t.Fatalf("want one hit, got %+v", got)
	}
	snippet := got.Items[0].SnippetHTML

	for _, bad := range []string{"<script", "alert('x')"} {
		if strings.Contains(snippet, bad) {
			t.Errorf("snippet contains raw markup %q: %q", bad, snippet)
		}
	}
	if !strings.Contains(snippet, "&lt;") {
		t.Errorf("expected the surviving angle bracket to be escaped in %q", snippet)
	}
	// The highlight itself must survive: escaping the whole thing would be safe and useless.
	if !strings.Contains(snippet, "<mark>") {
		t.Errorf("highlight was lost to escaping: %q", snippet)
	}
}

// TestSearchBlogEmptyQueryIsEmptyResult pins the panel's opening state: no query means no hits,
// not the whole vault.
//
// TestSearchBlogEmptyQueryIsEmptyResult 钉住浮窗刚打开时的状态：没有查询就是没有命中，
// 而不是整个仓库。
func TestSearchBlogEmptyQueryIsEmptyResult(t *testing.T) {
	s := &shareService{}
	got, err := s.SearchBlog(nil, 1, "   ", "", 20) //nolint:staticcheck // nil ctx is fine: the early return precedes any use
	if err != nil {
		t.Fatalf("empty query must not error: %v", err)
	}
	if got.Total != 0 || len(got.Items) != 0 {
		t.Fatalf("empty query returned %d hits", got.Total)
	}
	if got.Items == nil {
		t.Fatal("Items must be an empty slice, not nil: the JSON must be [] rather than null")
	}
}

// TestBlogSearchCleanQueryBoundsInput pins the abuse guard: the echoed query is also the string
// that gets tokenised, so an unbounded one is unbounded work.
//
// TestBlogSearchCleanQueryBoundsInput 钉住防滥用上限：回显的查询同时也是被分词的字符串，
// 因此无界的输入就是无界的工作量。
func TestBlogSearchCleanQueryBoundsInput(t *testing.T) {
	long := strings.Repeat("牙", 400)
	got := blogSearchCleanQuery(long)
	if n := len([]rune(got)); n != blogSearchMaxQueryRunes {
		t.Fatalf("query truncated to %d runes, want %d", n, blogSearchMaxQueryRunes)
	}
	if got := blogSearchCleanQuery("  根管\n\t治疗  "); got != "根管 治疗" {
		t.Fatalf("whitespace not collapsed: %q", got)
	}
	if got := blogSearchCleanQuery("   "); got != "" {
		t.Fatalf("blank query became %q", got)
	}
}

// TestBlogSearchRankSectionFilter keeps the section chips honest: a filter that returns hits from
// other sections is worse than no filter, because the reader believes it.
//
// TestBlogSearchRankSectionFilter 让栏目筛选块保持诚实：一个返回其它栏目命中的筛选比没有筛选更糟，
// 因为读者会相信它。
func TestBlogSearchRankSectionFilter(t *testing.T) {
	oral := newSearchSource(1, "（1）口腔笔记/根管治疗.md", "## 根管治疗\n\n正文。")
	life := newSearchSource(2, "（2）健康生活/根管治疗.md", "## 根管治疗\n\n正文。")

	got := blogSearchRank("根管治疗", "口腔笔记", 20, []*blogHomeSource{oral, life}, nil)
	if got.Total != 1 || got.Items[0].Slug != oral.Slug {
		t.Fatalf("section filter returned %+v", got.Items)
	}

	// The raw folder name must work too: an old bookmark may carry it.
	got = blogSearchRank("根管治疗", "（1）口腔笔记", 20, []*blogHomeSource{oral, life}, nil)
	if got.Total != 1 || got.Items[0].Slug != oral.Slug {
		t.Fatalf("raw folder name filter returned %+v", got.Items)
	}
}

// TestBlogSearchRankOrdersTitleAboveBody pins the ranking rule a reader relies on: a note whose
// title is the query outranks a note that merely mentions it.
//
// TestBlogSearchRankOrdersTitleAboveBody 钉住读者依赖的排序规则：标题就是查询词的笔记，
// 排在仅仅提到它的笔记之前。
func TestBlogSearchRankOrdersTitleAboveBody(t *testing.T) {
	title := newSearchSource(1, "（1）口腔笔记/根管治疗.md", "## 概述\n\n一段无关的话。\n")
	body := newSearchSource(2, "（1）口腔笔记/杂记.md", "## 概述\n\n今天复习了根管治疗。\n")

	got := blogSearchRank("根管治疗", "", 20, []*blogHomeSource{body, title}, nil)
	if len(got.Items) < 2 {
		t.Fatalf("want both notes, got %+v", got.Items)
	}
	if got.Items[0].Slug != title.Slug {
		t.Fatalf("title hit ranked second: %+v", got.Items)
	}
}

// TestBlogSearchRankLimitClamp keeps one request from returning the whole vault.
//
// TestBlogSearchRankLimitClamp 防止一次请求返回整个仓库。
func TestBlogSearchRankLimitClamp(t *testing.T) {
	sources := make([]*blogHomeSource, 0, 60)
	for i := 0; i < 60; i++ {
		sources = append(sources, newSearchSource(int64(i+1), "（1）口腔笔记/根管治疗"+strconv.Itoa(i)+".md", "## 根管治疗\n\n正文。"))
	}
	got := blogSearchRank("根管治疗", "", 1000, sources, nil)
	if len(got.Items) != blogSearchMaxLimit {
		t.Fatalf("returned %d items, want the cap %d", len(got.Items), blogSearchMaxLimit)
	}
	if got.Total != 60 {
		t.Fatalf("Total = %d, want the full match count 60", got.Total)
	}
}

// TestBlogSearchProbesBounded keeps one search from issuing an unbounded number of index queries.
//
// TestBlogSearchProbesBounded 防止一次搜索发出无上限次数的索引查询。
func TestBlogSearchProbesBounded(t *testing.T) {
	probes := blogSearchProbes("上颌第一磨牙的牙冠形态与下颌第一磨牙的区别是什么")
	if len(probes) == 0 {
		t.Fatal("no probes produced")
	}
	if len(probes) > askMaxBleveProbes {
		t.Fatalf("%d probes, want at most %d", len(probes), askMaxBleveProbes)
	}
	for _, p := range probes {
		if strings.TrimSpace(p) == "" {
			t.Fatalf("empty probe in %v", probes)
		}
	}
	// A short single term must be sent whole: that is the case the index is best at.
	short := blogSearchProbes("干槽症")
	if len(short) == 0 || short[0] != "干槽症" {
		t.Fatalf("a short term must be probed whole, got %v", short)
	}
}

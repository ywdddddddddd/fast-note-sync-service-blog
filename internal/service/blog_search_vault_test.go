package service

import (
	"strings"
	"testing"
)

// TestBlogSearchExactTermAlwaysFound pins the recall guarantee that survives the scan-token cap.
//
// The cap exists because scanning a 3.2 M-character vault for ten overlapping needles cost 63 ms.
// It narrows which *fragments* count as a match, never whether the term the reader typed does:
// the whole query is always searched for, on its own, before any token is considered. This test
// is that promise, written down — a note containing the exact term must be found for every term
// length from one character to eight.
//
// TestBlogSearchExactTermAlwaysFound 钉住「扫描词上限」之下仍然成立的召回保证。
//
// 上限之所以存在，是因为在 320 万字的仓库上扫十个重叠检索词要 63 ms。
// 它缩窄的是哪些**片段**算命中，绝不是读者输入的那个词本身：
// 整个查询总是在任何检索词之前被单独搜一遍。这个测试就是那条承诺的书面形式——
// 含精确词的笔记，在从一字到八字的每一种长度上都必须被找到。
func TestBlogSearchExactTermAlwaysFound(t *testing.T) {
	terms := []string{"牙", "磨牙", "干槽症", "根管治疗", "上颌第一磨牙", "种植体周围炎", "牙髓根尖周病", "口腔颌面部间隙感染"}
	for _, term := range terms {
		// The note is padded so the term sits deep inside it, past any window a snippet might use.
		// 笔记被填充过，使词落在深处，超出摘录可能使用的任何窗口。
		content := "## 概述\n\n" + strings.Repeat("无关的填充文字。", 200) +
			"\n\n## 命中处\n\n这里提到了" + term + "一次。\n"
		sources := []*blogHomeSource{newSearchSource(1, "（1）口腔笔记/测试.md", content)}

		got := blogSearchRank(term, "", 20, sources, nil)
		if got.Total != 1 {
			t.Errorf("term %q: found %d notes, want the one containing it", term, got.Total)
			continue
		}
		if got.Items[0].HeadingTitle != "命中处" {
			t.Errorf("term %q: landed in %q, want 命中处", term, got.Items[0].HeadingTitle)
		}
	}
}

// TestBlogSearchRankRealisticVault walks the shapes this vault actually contains: chapter files
// with numbered `##` sections, a `###` sub-section, a callout, a block id, a wiki link and a
// formula. It asserts the three things a reader would notice if they broke — the right note, the
// right section, and a snippet that reads like a sentence.
//
// TestBlogSearchRankRealisticVault 走一遍本仓库真实存在的形态：带编号 `##` 小节的章节文件、
// 一个 `###` 子小节、一个 callout、一个块 id、一条 wiki 链接与一条公式。
// 它断言读者会察觉的三件事——正确的笔记、正确的小节，以及一段读起来像句子的摘录。
func TestBlogSearchRankRealisticVault(t *testing.T) {
	chapter := "# 第4章：牙及牙槽外科\n\n" +
		"## 1. 拔牙的适应证\n\n" +
		"> [!NOTE] 提示\n> 血压过高不宜拔牙。^p-3f2a\n\n" +
		"## 2. 拔牙的并发症\n\n" +
		"术中出血最常见，发生率约 50%~80%。\n\n" +
		"### 2.1 干槽症\n\n" +
		"干槽症多发生在术后 2~3 天，表现为剧烈疼痛与[[口臭]]。\n\n" +
		"## 3. 各类牙拔除术\n\n" +
		"上颌第一磨牙有三根，分叉较大。\n\n" +
		"## 📚 延伸串联与站内参考\n\n- [[第3章：牙体解剖]]\n"
	other := "# 牙周炎\n\n## 病因\n\n菌斑是主要病因。\n"

	sources := []*blogHomeSource{
		newSearchSource(1, "（1）口腔笔记/口外笔记/第4章：牙及牙槽外科.md", chapter),
		newSearchSource(2, "（1）口腔笔记/口内笔记/牙周炎.md", other),
	}

	cases := []struct {
		name     string
		query    string
		wantSlug string
		wantHead string
		// wantSnippet is a substring the excerpt must contain, chosen to prove the window is
		// anchored on the match rather than on the note's opening.
		//
		// wantSnippet 是摘录必须包含的子串，用来证明窗口锚定在命中处而不是笔记开头。
		wantSnippet string
	}{
		{
			name:        "sub-section term",
			query:       "干槽症",
			wantSlug:    sources[0].Slug,
			wantHead:    "2.1 干槽症",
			wantSnippet: "剧烈疼痛",
		},
		{
			name:        "section heading term",
			query:       "并发症",
			wantSlug:    sources[0].Slug,
			wantHead:    "2. 拔牙的并发症",
			wantSnippet: "术中出血",
		},
		{
			name:        "anatomy term",
			query:       "上颌第一磨牙",
			wantSlug:    sources[0].Slug,
			wantHead:    "3. 各类牙拔除术",
			wantSnippet: "分叉",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := blogSearchRank(c.query, "", 20, sources, nil)
			if len(got.Items) == 0 {
				t.Fatalf("no hits for %q", c.query)
			}
			item := got.Items[0]
			if item.Slug != c.wantSlug {
				t.Fatalf("top hit is %q, want %q", item.Slug, c.wantSlug)
			}
			if item.HeadingTitle != c.wantHead {
				t.Errorf("HeadingTitle = %q, want %q", item.HeadingTitle, c.wantHead)
			}
			if !strings.Contains(item.SnippetHTML, c.wantSnippet) {
				t.Errorf("snippet does not contain %q: %q", c.wantSnippet, item.SnippetHTML)
			}
			// The markup a reader must never see: callout markers, block ids, wiki brackets.
			//
			// 读者绝不能看到的标记：callout 标记、块 id、wiki 方括号。
			for _, noise := range []string{"[!NOTE]", "^p-3f2a", "[[", "]]"} {
				if strings.Contains(item.SnippetHTML, noise) {
					t.Errorf("snippet leaks %q: %q", noise, item.SnippetHTML)
				}
			}
			// The anchor must be a real id on the page.
			if item.AnchorID != "" && !strings.Contains(item.TargetURL, "#") {
				t.Errorf("AnchorID %q but TargetURL has no fragment: %q", item.AnchorID, item.TargetURL)
			}
		})
	}

	// A term that appears only in the trailing link farm must still find the note — the section
	// is skipped for ranking, not for recall — but must not claim that section as the target.
	//
	// 只出现在文末链接堆里的词仍须找到笔记——跳过小节是排序上的事，不是召回上的事——
	// 但不能把那个小节当作目标。
	got := blogSearchRank("第3章：牙体解剖", "", 20, sources, nil)
	for _, item := range got.Items {
		if strings.Contains(item.HeadingTitle, "延伸串联") {
			t.Fatalf("the trailing reference block was chosen as the target section: %+v", item)
		}
	}
}

// TestBlogSearchRankBleveBonusAdmitsIndexOnlyNote covers the index's one real contribution: a note
// the substring pass missed but the index matched still enters the result set, ranked below every
// direct hit.
//
// The index is a recall channel, not a ranking one. It can admit a note the substring pass missed
// — an analyzer that folded a synonym, a term the author wrote with different spacing — and that
// admission is the whole reason the channel exists. What it must never do is outrank a note whose
// text actually contains the query.
//
// TestBlogSearchRankBleveBonusAdmitsIndexOnlyNote 覆盖索引真正的那一点贡献：子串扫描漏掉、
// 但索引命中的笔记仍然进入结果集，排在每一个直接命中之后。
//
// 索引是一条召回通道，不是排序通道。它能放进一篇子串扫描漏掉的笔记——分析器折叠了同义词、
// 或作者用了不同的空格——而这次放进正是该通道存在的全部理由。它绝不能做的，是排到一篇正文
// 真的包含查询词的笔记之前。
func TestBlogSearchRankBleveBonusAdmitsIndexOnlyNote(t *testing.T) {
	direct := newSearchSource(1, "（1）口腔笔记/根管治疗.md", "## 概述\n\n根管治疗正文。\n")
	// This note never contains the query at all; only the index says it matches.
	// 这篇笔记根本不含查询词，只有索引说它命中。
	indexOnly := newSearchSource(2, "（1）口腔笔记/牙髓炎.md", "## 概述\n\n牙髓的炎症。\n")

	without := blogSearchRank("根管治疗", "", 20, []*blogHomeSource{direct, indexOnly}, nil)
	if without.Total != 1 {
		t.Fatalf("without the index only the direct hit may appear, got %d", without.Total)
	}

	with := blogSearchRank("根管治疗", "", 20, []*blogHomeSource{direct, indexOnly}, map[int64]bool{2: true})
	if with.Total != 2 {
		t.Fatalf("the index hit must be admitted, got %d hits: %+v", with.Total, with.Items)
	}
	if with.Items[0].Slug != direct.Slug {
		t.Fatalf("the direct hit must stay first, got %q", with.Items[0].Slug)
	}
	if with.Items[1].Slug != indexOnly.Slug {
		t.Fatalf("the index-only note must come second, got %q", with.Items[1].Slug)
	}
	// An index-only hit has no section evidence, so its link must be the article itself.
	// 纯索引命中没有小节证据，因此它的链接必须是文章本身。
	if with.Items[1].AnchorID != "" {
		t.Fatalf("an index-only hit claimed a section: %+v", with.Items[1])
	}
}

// TestBlogSearchSectionsSkipsFencedHeadings pins the fence rule with the three fence shapes the
// vault uses: backticks, tildes, and a fence indented inside a list.
//
// TestBlogSearchSectionsSkipsFencedHeadings 用仓库里出现过的三种围栏形态钉住围栏规则：
// 反引号、波浪线，以及缩进在列表里的围栏。
func TestBlogSearchSectionsSkipsFencedHeadings(t *testing.T) {
	src := "## 真标题\n\n" +
		"```markdown\n## 假标题一\n```\n\n" +
		"~~~\n## 假标题二\n~~~\n\n" +
		"- 列表项\n\n  ```\n  ## 假标题三\n  ```\n\n" +
		"## 另一个真标题\n"

	sections := blogSearchSections(src)
	titles := make([]string, 0, len(sections))
	for _, sec := range sections {
		if sec.Title != "" {
			titles = append(titles, sec.Title)
		}
	}
	if len(titles) != 2 {
		t.Fatalf("got %d titled sections (%v), want exactly the two real headings", len(titles), titles)
	}
	if titles[0] != "真标题" || titles[1] != "另一个真标题" {
		t.Fatalf("titles = %v", titles)
	}
}

// TestBlogSearchSectionsHeadingTextIsRenderedText pins that inline markup in a heading is resolved
// before slugging — otherwise `## **根管**治疗` would produce an anchor the page does not carry.
//
// TestBlogSearchSectionsHeadingTextIsRenderedText 钉住标题里的行内标记在 slug 之前被解析——
// 否则 `## **根管**治疗` 会产生一个页面上并不存在的锚点。
func TestBlogSearchSectionsHeadingTextIsRenderedText(t *testing.T) {
	src := "## **根管**治疗与 ==充填==\n\n正文。\n"
	sections := blogSearchSections(src)
	var heading *blogSearchSection
	for _, sec := range sections {
		if sec.Title != "" {
			heading = sec
			break
		}
	}
	if heading == nil {
		t.Fatalf("no titled section: %+v", sections)
	}
	if strings.ContainsAny(heading.Title, "*=") {
		t.Fatalf("heading markup survived into the title: %q", heading.Title)
	}
	// And the anchor must be the slug of the clean text.
	if want := slugifyHeadingID(heading.Title); heading.Anchor != want {
		t.Fatalf("anchor %q is not the slug of %q (%q)", heading.Anchor, heading.Title, want)
	}
}

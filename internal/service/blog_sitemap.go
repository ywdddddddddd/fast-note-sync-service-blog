package service

import (
	"context"
	"net/url"
	"strings"
	"time"
)

// BlogSitemapEntry is one <url> of /sitemap.xml.
// BlogSitemapEntry 是 /sitemap.xml 里的一个 <url>。
type BlogSitemapEntry struct {
	// Loc is an absolute address.
	// Loc 是绝对地址。
	Loc string
	// Lastmod is a W3C datetime. It is empty for an address whose content has no date of its own,
	// which is what a list page is: its date is the newest of its articles, and a sitemap that
	// said "today" for every list would send crawlers back daily for nothing.
	//
	// Lastmod 是 W3C 日期时间。内容没有自身日期的地址为空，列表页正是如此：
	// 它的日期是其下最新那篇文章的日期，而一份对每个列表都写「今天」的 sitemap 只会让爬虫每天白跑一趟。
	Lastmod string
}

// GetBlogSitemap lists every address a search engine may send a reader to: the site's own pages,
// the section lists, the page notes and the articles.
//
// It reads the same source list as the feed and the home page — see GetBlogFeed for why that
// matters — but renders nothing. A sitemap is addresses and dates; a crawler that fetches it
// every hour should not cost a Markdown render per article.
//
// The dates are the notes' modification times. lastmod is how a search engine decides whether an
// article it already indexed has to be read again, and an article's creation date would tell it
// that an edited article never changed.
//
// GetBlogSitemap 列出搜索引擎可以把读者带去的每一个地址：站点自己的页面、栏目列表、页面笔记与文章。
//
// 它与订阅源、首页读同一份来源清单——原因见 GetBlogFeed——但不渲染任何东西。
// sitemap 就是地址和日期；每小时取一次的爬虫不该让每篇文章花一次 Markdown 渲染。
//
// 日期取笔记的修改时间。lastmod 是搜索引擎判断「已收录的文章要不要重读」的依据，
// 而文章的创建日期会告诉它：一篇改过的文章从未变过。
func (s *shareService) GetBlogSitemap(ctx context.Context, uid int64, baseURL string) ([]BlogSitemapEntry, error) {
	all, _, err := s.blogSources(ctx, uid)
	if err != nil {
		return nil, err
	}
	return sitemapFromSources(baseURL, all), nil
}

// sitemapFromSources is the list itself, apart from how the sources are loaded.
// sitemapFromSources 是清单本身，与来源是怎么加载的无关。
func sitemapFromSources(baseURL string, all []*blogHomeSource) []BlogSitemapEntry {
	home := strings.TrimRight(baseURL, "/") + "/blog"
	out := []BlogSitemapEntry{{Loc: home}, {Loc: home + "/all"}, {Loc: home + "/archives"}}

	// A section list is written when its first article is met, so the sitemap cannot name a
	// section that /blog/c/ would answer 404 for, and the order is the notes' own.
	//
	// 栏目列表在遇到它的第一篇文章时写入，所以 sitemap 不会列出一个 /blog/c/ 要回 404 的栏目，
	// 顺序也跟着笔记自己的顺序。
	seen := map[string]bool{}
	for _, src := range all {
		if src.Page != "" {
			out = append(out, BlogSitemapEntry{Loc: home + "/" + src.Page, Lastmod: sitemapDate(src.MTime)})
			continue
		}
		if section := blogEntrySection(src.Path); section != "" && !seen[section] {
			seen[section] = true
			out = append(out, BlogSitemapEntry{Loc: home + "/c/" + url.PathEscape(section)})
		}
		out = append(out, BlogSitemapEntry{Loc: home + "/" + src.Slug, Lastmod: sitemapDate(src.MTime)})
	}
	return out
}

// sitemapDate is a millisecond Unix time as the W3C datetime a sitemap carries; "" when there is none.
// sitemapDate 把毫秒 Unix 时间写成 sitemap 使用的 W3C 日期时间；没有时间时为 ""。
func sitemapDate(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

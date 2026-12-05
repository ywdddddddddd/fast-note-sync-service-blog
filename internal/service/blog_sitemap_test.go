package service

import (
	"strings"
	"testing"
)

// TestSitemapFromSources: the site's own pages first, then every note in the source order, with a
// section list written once at its first article and a page note addressed by its alias.
//
// TestSitemapFromSources：先是站点自己的页面，然后按来源顺序列出每篇笔记，
// 栏目列表在遇到它的第一篇文章时写一次，页面笔记按别名寻址。
func TestSitemapFromSources(t *testing.T) {
	in := []*blogHomeSource{
		{Slug: "1.a-aaaaaaaaaa", Path: "牙体牙髓/双腭根.md", MTime: 1796169600000},
		{Slug: "1.b-bbbbbbbbbb", Path: "牙体牙髓/另一篇.md", MTime: 1796256000123},
		{Slug: "1.c-cccccccccc", Path: "口腔外科/某篇.md"},
		{Page: "about", Path: "about.md", MTime: 1796083200000},
	}

	got := sitemapFromSources("https://example.test/", in)
	const home = "https://example.test/blog"
	wantLocs := []string{
		home, home + "/all", home + "/archives",
		home + "/c/" + "%E7%89%99%E4%BD%93%E7%89%99%E9%AB%93", // 牙体牙髓
		home + "/1.a-aaaaaaaaaa",
		home + "/1.b-bbbbbbbbbb",
		home + "/c/" + "%E5%8F%A3%E8%85%94%E5%A4%96%E7%A7%91", // 口腔外科
		home + "/1.c-cccccccccc",
		home + "/about",
	}
	wantDates := []string{"", "", "", "", "2026-12-02T00:00:00Z", "2026-12-03T00:00:00Z", "", "", "2026-12-01T00:00:00Z"}

	if len(got) != len(wantLocs) {
		t.Fatalf("got %d entries, want %d:\n%v", len(got), len(wantLocs), got)
	}
	for i := range wantLocs {
		if got[i].Loc != wantLocs[i] || got[i].Lastmod != wantDates[i] {
			t.Errorf("entry %d: got %q %q, want %q %q", i, got[i].Loc, got[i].Lastmod, wantLocs[i], wantDates[i])
		}
	}
	for _, e := range got {
		// A sitemap loc is a full address; a crawler cannot resolve a path against anything.
		// sitemap 的 loc 是完整地址；爬虫无从把一个路径解析成地址。
		if !strings.HasPrefix(e.Loc, "https://") {
			t.Errorf("%q is not an absolute address", e.Loc)
		}
	}
}

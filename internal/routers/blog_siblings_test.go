package routers

import (
	"testing"

	"github.com/haierkeys/fast-note-sync-service/internal/dto"
)

// flat is a small nav tree: two top-level folders and one article at the root.
//
// The order below is what toDTOAt produces (folders first, then blogNaturalLess on the name), so
// this fixture is the sequence a reader actually sees in the sidebar, not one invented for the test.
//
// flat 是一棵小目录树：两个顶层文件夹，外加根目录下的一篇文章。
//
// 下面的顺序就是 toDTOAt 产出的顺序（文件夹在前，然后按名字自然排序），
// 因此这份数据是读者在侧栏里真正看到的序列，不是为测试编出来的。
func flat() []dto.BlogNavNode {
	return []dto.BlogNavNode{
		{Name: "口腔笔记", Depth: 1, Children: []dto.BlogNavNode{
			{Name: "第1章", Slug: "1.a-aaaaaaaaaa", Depth: 2},
			{Name: "第2章", Slug: "1.b-bbbbbbbbbb", Depth: 2},
		}},
		{Name: "技术实践", Depth: 1, Children: []dto.BlogNavNode{
			{Name: "某篇", Slug: "1.c-cccccccccc", Depth: 2},
		}},
		{Name: "根目录的一篇", Slug: "1.d-dddddddddd", Depth: 1},
	}
}

// TestBlogNavSiblingsOrder: the neighbours are the tree's own neighbours, folder boundaries do not
// interrupt the sequence, and the two ends stay empty.
//
// TestBlogNavSiblingsOrder：邻居就是目录树里的邻居，跨文件夹不打断序列，两端为空。
func TestBlogNavSiblingsOrder(t *testing.T) {
	nav := flat()
	cases := []struct{ slug, wantPrev, wantNext string }{
		{"1.a-aaaaaaaaaa", "", "1.b-bbbbbbbbbb"},
		{"1.b-bbbbbbbbbb", "1.a-aaaaaaaaaa", "1.c-cccccccccc"},
		{"1.c-cccccccccc", "1.b-bbbbbbbbbb", "1.d-dddddddddd"},
		{"1.d-dddddddddd", "1.c-cccccccccc", ""},
	}
	for _, c := range cases {
		prev, next := blogNavSiblings(nav, c.slug)
		gotPrev, gotNext := "", ""
		if prev != nil {
			gotPrev = prev.Slug
		}
		if next != nil {
			gotNext = next.Slug
		}
		if gotPrev != c.wantPrev || gotNext != c.wantNext {
			t.Errorf("%s: got prev=%q next=%q, want prev=%q next=%q", c.slug, gotPrev, gotNext, c.wantPrev, c.wantNext)
		}
	}
}

// TestBlogNavSiblingsCarriesFolder: the folder name travels with the neighbour, for a caller that
// wants to say where the next note lives.
// TestBlogNavSiblingsCarriesFolder：文件夹名跟着邻居一起带上，供调用方说明下一篇在哪。
func TestBlogNavSiblingsCarriesFolder(t *testing.T) {
	prev, _ := blogNavSiblings(flat(), "1.c-cccccccccc")
	if prev == nil || prev.Folder != "口腔笔记" {
		t.Fatalf("prev = %+v, want folder 口腔笔记", prev)
	}
}

// TestBlogNavSiblingsEdges: unknown slug, empty slug, empty tree, and a single-article tree all
// answer "no neighbours" rather than guessing or wrapping.
//
// TestBlogNavSiblingsEdges：未知 slug、空 slug、空树、只有一篇的树，一律回答「没有邻居」，
// 既不猜也不环绕。
func TestBlogNavSiblingsEdges(t *testing.T) {
	for name, tc := range map[string]struct {
		nav  []dto.BlogNavNode
		slug string
	}{
		"unknown slug": {flat(), "9.z-zzzzzzzzzz"},
		"empty slug":   {flat(), ""},
		"empty tree":   {nil, "1.a-aaaaaaaaaa"},
		"single note":  {[]dto.BlogNavNode{{Name: "only", Slug: "1.a-aaaaaaaaaa"}}, "1.a-aaaaaaaaaa"},
	} {
		if prev, next := blogNavSiblings(tc.nav, tc.slug); prev != nil || next != nil {
			t.Errorf("%s: got prev=%+v next=%+v, want both nil", name, prev, next)
		}
	}
}

// TestBlogNavSiblingsSkipsEmptyFolders: a folder node with no slug and no children is not a readable
// article and must not become a neighbour.
//
// TestBlogNavSiblingsSkipsEmptyFolders：没有 slug、也没有子节点的文件夹节点不是一篇能读的文章，
// 不能成为邻居。
func TestBlogNavSiblingsSkipsEmptyFolders(t *testing.T) {
	nav := []dto.BlogNavNode{
		{Name: "空文件夹", Depth: 1},
		{Name: "真文章", Slug: "1.a-aaaaaaaaaa", Depth: 1},
	}
	prev, next := blogNavSiblings(nav, "1.a-aaaaaaaaaa")
	if prev != nil || next != nil {
		t.Errorf("空文件夹成了邻居：prev=%+v next=%+v", prev, next)
	}
}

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

// TestBlogNavSiblingsStaysInsideTheFolder is the regression test for the silent border crossing.
//
// The old implementation flattened the whole sidebar and took the neighbours of the match, so the
// last chapter of a course was followed by the first article of the next subject with nothing
// saying so. That is the defect this test exists for: prev must never leave the folder, and next
// may only leave it while flagging that it did.
//
// TestBlogNavSiblingsStaysInsideTheFolder 是「静默越界」的回归测试。
//
// 旧实现把整个侧栏摊平再取匹配项的前后，于是读到最后篇的读者会被下一篇带进另一个学科的第一篇，
// 而没有任何提示。这个测试正是为那个缺陷而存在：prev 绝不能离开目录，
// 而 next 只有在标明它离开了的时候才可以离开。
func TestBlogNavSiblingsStaysInsideTheFolder(t *testing.T) {
	nav := flat()
	cases := []struct {
		slug               string
		wantPrev, wantNext string
		wantNextCross      bool
		wantNextSection    string
		why                string
	}{
		{
			slug: "1.a-aaaaaaaaaa", wantPrev: "", wantNext: "1.b-bbbbbbbbbb",
			wantNextSection: "口腔笔记",
			why:             "文件夹首篇：没有上一篇，下一篇就在同一目录内",
		},
		{
			slug: "1.b-bbbbbbbbbb", wantPrev: "1.a-aaaaaaaaaa", wantNext: "1.c-cccccccccc",
			wantNextCross: true, wantNextSection: "技术实践",
			why: "文件夹末篇：下一篇跨目录，且必须标出来",
		},
		{
			slug: "1.c-cccccccccc", wantPrev: "", wantNext: "1.d-dddddddddd",
			wantNextCross: true, wantNextSection: "根目录",
			why: "第二个文件夹的唯一一篇：prev 不得退回上一个学科，next 跨到根目录",
		},
		{
			slug: "1.d-dddddddddd", wantPrev: "", wantNext: "",
			why: "最后一篇：没有下一篇，也不环绕",
		},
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
			t.Errorf("%s: prev=%q next=%q，期望 prev=%q next=%q  [%s]",
				c.slug, gotPrev, gotNext, c.wantPrev, c.wantNext, c.why)
			continue
		}
		if next != nil {
			if next.IsCrossSection != c.wantNextCross {
				t.Errorf("%s: next.IsCrossSection = %v，期望 %v  [%s]",
					c.slug, next.IsCrossSection, c.wantNextCross, c.why)
			}
			if next.SectionName != c.wantNextSection {
				t.Errorf("%s: next.SectionName = %q，期望 %q  [%s]",
					c.slug, next.SectionName, c.wantNextSection, c.why)
			}
		}
	}
}

// TestBlogNavSiblingsPrevNeverCrosses: stated on its own because it is the rule the change was made
// for, and a table row is easy to read past.
//
// TestBlogNavSiblingsPrevNeverCrosses：单独断言，因为它是这次改动所依据的规则，
// 而表格里的一行很容易被读过去。
func TestBlogNavSiblingsPrevNeverCrosses(t *testing.T) {
	nav := flat()
	// 1.c is the only article in 技术实践, so its prev must be nil even though 1.b exists before it.
	// 1.c 是技术实践里唯一的一篇，因此它的 prev 必须是 nil，即使 1.b 就在它前面。
	prev, _ := blogNavSiblings(nav, "1.c-cccccccccc")
	if prev != nil {
		t.Fatalf("prev = %+v，期望 nil：往回走绝不能离开读者所在的那门课", prev)
	}
}

// TestBlogNavSiblingsCarriesSectionName: the label a cross-section jump shows has to be the clean
// name, not the raw folder name — `（1）技术实践` in a 「前往下一专栏」 line is a defect, not a
// detail.
//
// TestBlogNavSiblingsCarriesSectionName：跨栏目跳转显示的标签必须是干净名称，而不是原始目录名——
// 在「前往下一专栏」那一行里出现 `（1）技术实践` 是缺陷，不是细节。
func TestBlogNavSiblingsCarriesSectionName(t *testing.T) {
	nav := []dto.BlogNavNode{
		{Name: "（1）口腔笔记", Depth: 1, Children: []dto.BlogNavNode{
			{Name: "第1章", Slug: "1.a-aaaaaaaaaa", Depth: 2},
		}},
		{Name: "（2）技术实践", Depth: 1, Children: []dto.BlogNavNode{
			{Name: "某篇", Slug: "1.b-bbbbbbbbbb", Depth: 2},
		}},
	}
	_, next := blogNavSiblings(nav, "1.a-aaaaaaaaaa")
	if next == nil {
		t.Fatal("期望跨栏目的下一篇，得到 nil")
	}
	if next.SectionName != "技术实践" {
		t.Errorf("SectionName = %q，期望 技术实践（编号应被剥掉）", next.SectionName)
	}
	if !next.IsCrossSection {
		t.Error("IsCrossSection = false，期望 true")
	}
}

// TestBlogNavSiblingsWithinFolderIsNotCross: a jump that stays inside the course must not be
// labelled as leaving it, or the template would print 「本专栏已读完」 halfway through.
//
// TestBlogNavSiblingsWithinFolderIsNotCross：留在本栏目内的跳转不能被标成离开，
// 否则模板会在读到一半时印出「本专栏已读完」。
func TestBlogNavSiblingsWithinFolderIsNotCross(t *testing.T) {
	_, next := blogNavSiblings(flat(), "1.a-aaaaaaaaaa")
	if next == nil {
		t.Fatal("期望同栏目的下一篇，得到 nil")
	}
	if next.IsCrossSection {
		t.Errorf("IsCrossSection = true，期望 false: %+v", next)
	}
	if next.SectionName != "口腔笔记" {
		t.Errorf("SectionName = %q，期望 口腔笔记", next.SectionName)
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
			t.Errorf("%s: prev=%+v next=%+v，期望都是 nil", name, prev, next)
		}
	}
}

// TestBlogNavSiblingsSkipsEmptyFolders: a folder node with no slug and no children is not a
// readable article and must not become a neighbour.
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

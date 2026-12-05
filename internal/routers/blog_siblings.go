package routers

import "github.com/haierkeys/fast-note-sync-service/internal/dto"

// blogSibling is one neighbour of the article being read.
// blogSibling 是正在阅读的这篇文章的一个邻居。
type blogSibling struct {
	Title  string
	Slug   string
	Folder string
}

// blogNavSiblings finds the previous and next article in the order the sidebar shows them.
//
// The order is the tree's own: folders first, then `blogNaturalLess` on the name (see
// blogTreeNode.toDTOAt). Flattening that tree depth-first and keeping only the leaves gives
// exactly the sequence a reader sees when they scroll the outline from top to bottom, so
// "previous" and "next" mean the same thing to them as "up" and "down" in that list.
//
// Deliberately no wrap-around: the first article has no previous and the last has no next. A
// reader at the end of a series should be told there is nothing after it, not silently sent back
// to the start — that reads as a loop and hides the fact that they finished.
//
// blogNavSiblings 按侧栏展示的顺序找出上一篇与下一篇。
//
// 顺序就是目录树自己的：文件夹在前，然后按名字做自然排序（见 blogTreeNode.toDTOAt）。
// 深度优先摊平并只保留叶子，得到的正是读者从上往下来回滚动目录时看到的那串，
// 因此「上一篇 / 下一篇」对他们来说与那份清单里的「上一条 / 下一条」是同一件事。
//
// 刻意不环绕：第一篇没有上一篇，最后一篇没有下一篇。读到系列末尾的读者应当被告知后面没有了，
// 而不是被悄悄送回开头——那读起来像一个循环，还把「你已经读完了」这件事藏了起来。
func blogNavSiblings(nav []dto.BlogNavNode, slug string) (prev, next *blogSibling) {
	if slug == "" || len(nav) == 0 {
		return nil, nil
	}

	// Flatten first, then look at the neighbours of the match. Doing it in one pass would need
	// the index of the current leaf before it is known to be a leaf.
	// 先摊平再找匹配项的前后。一遍走完需要先知道当前叶子在序列里的位置，而那时它还没被确认为叶子。
	leaves := make([]blogSibling, 0, 64)
	var walk func(nodes []dto.BlogNavNode, folder string)
	walk = func(nodes []dto.BlogNavNode, folder string) {
		for _, n := range nodes {
			if len(n.Children) > 0 {
				walk(n.Children, n.Name)
				continue
			}
			if n.Slug == "" {
				// A folder with no articles renders as a node without a slug; skipping it keeps
				// the sequence free of entries a reader cannot open.
				// 没有文章的文件夹会渲染成没有 slug 的节点；跳过它，序列里就不会出现点不开的项。
				continue
			}
			leaves = append(leaves, blogSibling{Title: n.Name, Slug: n.Slug, Folder: folder})
		}
	}
	walk(nav, "")

	for i := range leaves {
		if leaves[i].Slug != slug {
			continue
		}
		if i > 0 {
			p := leaves[i-1]
			prev = &p
		}
		if i+1 < len(leaves) {
			n := leaves[i+1]
			next = &n
		}
		return prev, next
	}
	return nil, nil
}

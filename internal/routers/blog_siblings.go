package routers

import (
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
)

// blogSibling is one neighbour of the article being read.
// blogSibling 是正在阅读的这篇文章的一个邻居。
type blogSibling struct {
	Title  string
	Slug   string
	Folder string

	// IsCrossSection marks a `next` that leaves the current folder for the first article of the
	// following one. It exists so the template can say 「本专栏已读完 · 前往下一专栏」 instead of
	// presenting the jump as an ordinary "next page": a reader who has just finished a course
	// should be told they finished it, not quietly walked into a different subject.
	//
	// IsCrossSection 标记一个离开当前目录、指向下一目录首篇的 `next`。
	// 它的存在是为了让模板说出「本专栏已读完 · 前往下一专栏」，而不是把这个跳转当作普通的
	// 「下一篇」：刚读完一门课的读者应当被告知他读完了，而不是被悄悄带进另一个学科。
	IsCrossSection bool

	// SectionName is the clean display name of the section this neighbour belongs to (numbering
	// stripped the same way the section pages strip it), so the template never has to normalize a
	// folder name itself.
	//
	// SectionName 是这个邻居所属栏目的干净显示名（按版块页同样的规则剥掉编号），
	// 模板因此不必自己去归一化目录名。
	SectionName string
}

// blogNavSiblings finds the previous and next article inside the article's own folder.
//
// The rule changed deliberately. It used to flatten the whole sidebar and take the neighbours of
// the match, which meant the last article of a course was followed by the first article of the
// next subject with no indication that anything had happened. A reader working through 修复笔记
// would tap 「下一篇」 on its last chapter and land in a different course, believing they were
// still in the sequence — and the 「上一篇」 of that first chapter pointed back across the same
// invisible border, so the two directions disagreed about where the boundary was.
//
// Now:
//
//   - prev is the previous article in the same folder, or nil at the folder's first article. It
//     never crosses a folder, so going back can never leave the course the reader is in.
//   - next is the next article in the same folder; at the folder's last article it is the first
//     article of the next folder, flagged IsCrossSection with that folder's clean name. The flag
//     is what lets the template say the course is finished instead of pretending the jump is a
//     continuation.
//
// Deliberately no wrap-around: the last article of the last folder has no next. A reader at the
// end should be told there is nothing after it, not silently sent back to the start — that reads
// as a loop and hides the fact that they finished.
//
// blogNavSiblings 在文章自己所属的目录内找出上一篇与下一篇。
//
// 这条规则是刻意改过的。它以前把整个侧栏摊平再取匹配项的前后，于是读到最后篇的读者会被
// 下一篇带进另一个学科的第一篇，而没有任何提示。正在读「修复笔记」的人点下最后一章的
// 「下一篇」，会落进另一门课，却以为自己还在那条序列里——而那一篇的「上一篇」又跨过同一条
// 看不见的边界指回来，两个方向对边界在哪各说一套。
//
// 现在：
//
//   - prev 是同一目录内的上一篇，目录首篇时为 nil。它绝不跨目录，因此往回走永远不会离开
//     读者正在读的那门课。
//   - next 是同一目录内的下一篇；在目录末篇时，它是下一目录的首篇，带上 IsCrossSection 标记
//     与该目录的干净名称。这个标记让模板可以说出「本专栏已读完」，而不是假装这次跳转是延续。
//
// 刻意不环绕：最后一个目录的最后一篇没有下一篇。读到末尾的读者应当被告知后面没有了，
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

	idx := -1
	for i := range leaves {
		if leaves[i].Slug == slug {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, nil
	}
	current := leaves[idx]

	// prev: the nearest earlier leaf in the same folder. Scanning rather than taking i-1 is what
	// makes "same folder" a real constraint instead of an accident of the tree's shape.
	//
	// prev：同一目录内最近的、更早的那个叶子。用扫描而不是直接取 i-1，
	// 才让「同一目录」成为真正的约束，而不是树形恰好如此的结果。
	for i := idx - 1; i >= 0; i-- {
		if leaves[i].Folder != current.Folder {
			continue
		}
		p := leaves[i]
		p.SectionName = service.BlogSectionDisplayName(p.Folder)
		prev = &p
		break
	}

	// next: the same folder first; only when that folder is finished does the sequence step into
	// the next one, and then it says so.
	//
	// next：先看同一目录；只有那个目录读完了，序列才踏进下一个，而且它会明说这件事。
	for i := idx + 1; i < len(leaves); i++ {
		if leaves[i].Folder != current.Folder {
			continue
		}
		n := leaves[i]
		n.SectionName = service.BlogSectionDisplayName(n.Folder)
		return prev, &n
	}
	for i := idx + 1; i < len(leaves); i++ {
		if leaves[i].Folder == current.Folder {
			continue
		}
		n := leaves[i]
		n.IsCrossSection = true
		n.SectionName = service.BlogSectionDisplayName(n.Folder)
		return prev, &n
	}
	return prev, nil
}

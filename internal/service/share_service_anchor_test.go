package service

import (
	"strings"
	"testing"
)

// TestRewriteWikiLinkSyntaxAnchors covers every anchor form Obsidian can write.
//
// The four shapes are the cross product of "same note / another note" and "heading / block", and
// each has to produce a fragment the rendered page can actually resolve. Before this change the
// "#" and "^" halves were cut off and thrown away, so every deep link in the vault landed at the
// top of the article — the reader had to find the section by scrolling.
//
// TestRewriteWikiLinkSyntaxAnchors 覆盖 Obsidian 能写出的每一种锚点形式。
//
// 四种形态是「同篇 / 跨篇」与「标题 / 块」的叉积，每一种都必须产出渲染后的页面真能解析的片段。
// 在这次修改之前，"#" 与 "^" 两半被切掉丢弃，于是仓库里每一个深链接都只落在文章顶部——
// 读者只能自己滚动去找那一节。
func TestRewriteWikiLinkSyntaxAnchors(t *testing.T) {
	byPath := map[string]string{
		"（1）口腔笔记/口解笔记/牙体解剖与口腔功能/3、前磨牙": "1.135-94e527cec3",
	}
	byName := map[string]string{
		"5、下颌第一磨牙": "1.137-99975c2826",
	}

	const (
		note = `/blog/1.137-99975c2826`
		// url.PathEscape("牙根") — the heading slug is Chinese, so the fragment is percent-encoded.
		// url.PathEscape("牙根")——标题 slug 是中文，因此片段做了百分号编码。
		heading = `#%E7%89%99%E6%A0%B9`
	)

	cases := []struct {
		name string
		in   string
		want string
	}{
		{"跨篇标题带别名", `[[5、下颌第一磨牙#牙根|牙根解剖]]`, `<a href="` + note + heading + `">牙根解剖</a>`},
		{"跨篇标题无别名", `[[5、下颌第一磨牙#牙根]]`, `<a href="` + note + heading + `">5、下颌第一磨牙 · 牙根</a>`},
		{"同篇标题带别名", `[[#牙根|看这里]]`, `<a href="` + heading + `">看这里</a>`},
		{"同篇标题无别名", `[[#牙根]]`, `<a href="` + heading + `">牙根</a>`},
		{"跨篇块带别名", `[[5、下颌第一磨牙#^step-1|第一步]]`, `<a href="` + note + `#b-step-1">第一步</a>`},
		{"跨篇块无别名", `[[5、下颌第一磨牙#^step-1]]`, `<a href="` + note + `#b-step-1">5、下颌第一磨牙 · step-1</a>`},
		{"同篇块带别名", `[[#^step-1|第一步]]`, `<a href="#b-step-1">第一步</a>`},
		{"同篇块无别名", `[[#^step-1]]`, `<a href="#b-step-1">step-1</a>`},
		{"全路径带锚点", `[[（1）口腔笔记/口解笔记/牙体解剖与口腔功能/3、前磨牙#牙根|对照]]`, `<a href="/blog/1.135-94e527cec3` + heading + `">对照</a>`},
		{"不带井号的裸块引用", `[[5、下颌第一磨牙^step-1|第一步]]`, `<a href="` + note + `#b-step-1">第一步</a>`},
		{".md 后缀与锚点并存", `[[5、下颌第一磨牙.md#牙根|对照]]`, `<a href="` + note + heading + `">对照</a>`},
		{"未分享的目标带锚点降级为别名", `[[不存在的笔记#牙根|别名]]`, `别名`},
		{"未分享的目标带锚点无别名", `[[不存在的笔记#牙根]]`, `不存在的笔记 · 牙根`},
		{"非法块 id 不生成锚点", `[[5、下颌第一磨牙#^bad id|看这里]]`, `<a href="` + note + `">看这里</a>`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := rewriteWikiLinkSyntax(tc.in, byPath, byName, testLabel)
			if got != tc.want {
				t.Fatalf("输入 %s\n  实际: %s\n  期望: %s", tc.in, got, tc.want)
			}
		})
	}
}

// TestRewriteWikiLinkSyntaxAnchorEscapesLabel keeps the anchor case from reopening the injection
// hole the alias rule closes: the display text still lands in an HTML context.
//
// TestRewriteWikiLinkSyntaxAnchorEscapesLabel 确保带锚点的分支不会重新打开别名规则已经堵上的
// 注入漏洞：显示文本仍然落在 HTML 上下文里。
func TestRewriteWikiLinkSyntaxAnchorEscapesLabel(t *testing.T) {
	byName := map[string]string{"目标": "1.1-abc"}
	got := rewriteWikiLinkSyntax(`[[目标#标题|<img src=x onerror=alert(1)>]]`, nil, byName, testLabel)
	if strings.Contains(got, "<img") {
		t.Fatalf("别名未被转义，可能注入 HTML: %s", got)
	}
	if !strings.Contains(got, `href="/blog/1.1-abc#`) {
		t.Fatalf("锚点 href 丢失: %s", got)
	}
}

// TestSplitWikiLinkAnchor pins the split itself, including the "no anchor" case that must leave
// the note name untouched.
//
// TestSplitWikiLinkAnchor 钉住拆分本身，包括「没有锚点」这一必须原样保留笔记名的情况。
func TestSplitWikiLinkAnchor(t *testing.T) {
	cases := []struct{ in, note, anchor string }{
		{"文章#标题", "文章", "标题"},
		{"#标题", "", "标题"},
		{"文章#^step-1", "文章", "^step-1"},
		{"#^step-1", "", "^step-1"},
		{"文章^step-1", "文章", "^step-1"},
		{"文章", "文章", ""},
		{"  文章 # 标题  ", "文章", "标题"},
	}
	for _, c := range cases {
		note, anchor := splitWikiLinkAnchor(c.in)
		if note != c.note || anchor != c.anchor {
			t.Errorf("splitWikiLinkAnchor(%q) = (%q, %q), want (%q, %q)", c.in, note, anchor, c.note, c.anchor)
		}
	}
}

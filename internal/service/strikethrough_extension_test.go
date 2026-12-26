package service

import (
	"strings"
	"testing"
)

func renderBlogMarkdown(t *testing.T, src string) string {
	t.Helper()
	var b strings.Builder
	if err := newBlogMarkdown().Convert([]byte(src), &b); err != nil {
		t.Fatalf("convert: %v", err)
	}
	return b.String()
}

// TestDoubleStrikethroughSingleTildeIsNotDelimiter 单个波浪线不是删除线定界符。
// 「1~2mm」「约 3~5 天，严重者 7~10 天」这类范围写法在正文里很常见，不能被配成 <del>。
func TestDoubleStrikethroughSingleTildeIsNotDelimiter(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"数值范围", "1~2mm，2~3mm"},
		{"天数范围", "约 3~5 天，严重者 7~10 天"},
		{"字母波浪混排", "a~b~c"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := renderBlogMarkdown(t, tc.src)
			if strings.Contains(got, "<del") {
				t.Fatalf("single '~' produced a strikethrough:\n  src=%q\n  html=%s", tc.src, got)
			}
		})
	}
}

// TestDoubleStrikethroughStillRenders 双波浪线仍然渲染 <del>，包括中文与标点边界。
func TestDoubleStrikethroughStillRenders(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"纯中文", "~~已删除内容~~", "<del>已删除内容</del>"},
		{"中文夹标点", "中文~~删除内容~~，继续", "<del>删除内容</del>"},
		{"括号内容", "~~（括号内）~~", "<del>（括号内）</del>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := renderBlogMarkdown(t, tc.src)
			if !strings.Contains(got, tc.want) {
				t.Fatalf("'~~' did not render %s:\n  src=%q\n  html=%s", tc.want, tc.src, got)
			}
		})
	}
}

// TestDoubleStrikethroughCodeAndFenceSafe 代码片段、围栏代码块与数学内容不受影响。
func TestDoubleStrikethroughCodeAndFenceSafe(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"行内代码", "`~~code~~`"},
		{"反引号围栏", "```\n~~fence~~\n```"},
		{"波浪线围栏", "~~~\nfoo\n~~~"},
		{"数学内容", "$a~b$"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := renderBlogMarkdown(t, tc.src)
			if strings.Contains(got, "<del") {
				t.Fatalf("code/fence/math produced a strikethrough:\n  src=%q\n  html=%s", tc.src, got)
			}
		})
	}
}

// TestDoubleStrikethroughTripleTildeRejected 三波浪线不误触发删除线。
func TestDoubleStrikethroughTripleTildeRejected(t *testing.T) {
	got := renderBlogMarkdown(t, "~~~三波浪~~~")
	if strings.Contains(got, "<del") {
		t.Fatalf("'~~~' produced a strikethrough: %s", got)
	}
}

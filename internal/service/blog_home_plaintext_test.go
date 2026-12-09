package service

import (
	"strings"
	"testing"
)

// TestBlogPlainTextStripsObsidianNoise pins the excerpt cleaning rules.
//
// Every case below is markup a reader never sees in Obsidian, and every one of them used to reach
// the home page excerpt or the feed description literally: the card advertised "[!NOTE]" and
// "^p-3f2a" as if they were words. The expected values are what a reader would read, not a
// particular regex's output.
//
// TestBlogPlainTextStripsObsidianNoise 钉住摘录清洗规则。
//
// 下面每一条都是读者在 Obsidian 里看不到的标记，而它们过去都原样进入了首页摘要或订阅源描述：
// 名片把「[!NOTE]」和「^p-3f2a」当作正文词展示。期望值是读者会读到的内容，而不是某个正则的输出。
func TestBlogPlainTextStripsObsidianNoise(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "callout markers",
			in:   "> [!NOTE] 这是一个提示\n> [!TIP]- 可折叠\n> [!WARNING] 注意\n正文",
			want: "这是一个提示 可折叠 注意 正文",
		},
		{
			name: "block ids",
			in:   "第一段 ^p-3f2a\n第二段 ^p-9c1b\n",
			want: "第一段 第二段",
		},
		{
			name: "task boxes",
			in:   "- [ ] 未完成\n- [x] 已完成\n- [X] 也完成\n",
			want: "未完成 已完成 也完成",
		},
		{
			name: "footnote markers",
			in:   "正文里有一个脚注[^1]，还有命名脚注[^note]。",
			want: "正文里有一个脚注，还有命名脚注。",
		},
		{
			name: "block math",
			in:   "公式如下：\n$$\nE = mc^2\n$$\n结束",
			want: "公式如下： E = mc^2 结束",
		},
		{
			name: "inline math",
			in:   "质能方程 $E = mc^2$ 很著名。",
			want: "质能方程 E = mc^2 很著名。",
		},
		{
			name: "mixed",
			in:   "> [!NOTE] 提示\n- [ ] 任务 ^p-1a2b\n行内 $x^2$ 与脚注[^2]",
			want: "提示 任务 行内 x^2 与脚注",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := blogPlainText(c.in, 0); got != c.want {
				t.Fatalf("blogPlainText() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestBlogPlainTextKeepsOrdinaryDollarSigns guards the obvious over-correction: a price is not a
// formula, and a lone dollar sign must survive.
//
// TestBlogPlainTextKeepsOrdinaryDollarSigns 守住明显的过度清洗：价格不是公式，单独的美元符号必须保留。
func TestBlogPlainTextKeepsOrdinaryDollarSigns(t *testing.T) {
	cases := []struct{ in, want string }{
		{"价格是 $100 左右。", "价格是 $100 左右。"},
		{"两个符号 $ 与 $ 之间没有内容。", "两个符号 $ 与 $ 之间没有内容。"},
	}
	for _, c := range cases {
		if got := blogPlainText(c.in, 0); got != c.want {
			t.Errorf("blogPlainText(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestBlogPlainTextStillTruncates keeps the original contract intact: the excerpt is one line and
// the limit still applies.
//
// TestBlogPlainTextStillTruncates 保持原有契约：摘录是单行，且上限仍然生效。
func TestBlogPlainTextStillTruncates(t *testing.T) {
	got := blogPlainText(strings.Repeat("字", 200), 90)
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("long excerpt does not end with an ellipsis: %q", got)
	}
	if n := len([]rune(got)); n != 91 {
		t.Fatalf("excerpt length = %d, want 91 (90 runes plus the ellipsis)", n)
	}
}

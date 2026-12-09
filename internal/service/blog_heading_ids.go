package service

import (
	"regexp"
	"strings"
	"sync"
	"unicode"

	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Heading id generation.
//
// goldmark's built-in generator drops every multi-byte character:
//
//	for i := 0; i < len(value); {
//	    v := value[i]
//	    l := util.UTF8Len(v)
//	    i += int(l)
//	    if l != 1 { continue }   // ← every CJK / accented character is skipped here
//	    ...
//	}
//
// Consequences on a Chinese-language vault:
//
//	## 测试标题   → id="heading"
//	## 第二标题   → id="heading-1"
//	## 1. 根管    → id="1-"
//
// So every heading id degenerates into "heading" plus a running counter. Adding or removing one
// heading renumbers all the later ones, which breaks every external deep link and any bookmark
// a reader saved. The in-page outline still works (extractTOC reads the ids back out of the
// rendered HTML), which is exactly why the defect stayed invisible.
//
// 标题 id 生成。
//
// goldmark 内置生成器会丢弃每一个多字节字符：
//
//	for i := 0; i < len(value); {
//	    v := value[i]
//	    l := util.UTF8Len(v)
//	    i += int(l)
//	    if l != 1 { continue }   // ← 所有中日韩 / 带重音字符都在这里被跳过
//	    ...
//	}
//
// 在一个中文仓库里后果是：
//
//	## 测试标题   → id="heading"
//	## 第二标题   → id="heading-1"
//	## 1. 根管    → id="1-"
//
// 于是所有标题 id 都退化成 "heading" 加一个递增序号。增删任意一个标题都会让之后的所有
// 标题重新编号，从而破坏所有外部深链接以及读者保存的书签。本页目录仍然「看起来正常」
// （extractTOC 是从渲染后的 HTML 里回读 id 的），这正是该缺陷长期不可见的原因。

type blogHeadingIDs struct {
	mu     sync.Mutex
	values map[string]bool
}

func newBlogHeadingIDs() *blogHeadingIDs {
	return &blogHeadingIDs{values: make(map[string]bool, 256)}
}

// Generate implements parser.IDs.
//
// It keeps every Unicode letter and digit (CJK included), folds whitespace and the joining
// punctuation "-"/"_" into a single "-", lowercases ASCII, and drops everything else. The result
// is stable: the same heading text always produces the same id, and a heading that moves does
// not renumber its neighbours.
//
// Generate 实现 parser.IDs。
//
// 它保留所有 Unicode 字母与数字（含中日韩），把空白以及与连接有关的标点 "-"/"_" 折叠为单个
// "-"，对 ASCII 转小写，其余字符丢弃。结果是稳定的：相同标题文本永远产生相同 id，
// 而某个标题移动时不会让相邻标题重新编号。
func (s *blogHeadingIDs) Generate(value []byte, kind gast.NodeKind) []byte {
	result := slugifyHeadingID(string(value))
	if result == "" {
		if kind == gast.KindHeading {
			result = "heading"
		} else {
			result = "id"
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.values[result] {
		s.values[result] = true
		return []byte(result)
	}
	for i := 1; ; i++ {
		candidate := result + "-" + itoaSmall(i)
		if !s.values[candidate] {
			s.values[candidate] = true
			return []byte(candidate)
		}
	}
}

// slugifyHeadingID normalises heading text into the anchor id a heading will carry.
//
// It is the exact rule Generate applies, lifted into a pure function so the link rewriter can
// predict a heading's id without rendering the document first. The two must agree byte for byte:
// `[[文章#标题]]` is rewritten to `#<slug>` before the page is rendered, and the heading element
// carries `id="<slug>"` afterwards. If they drifted apart the link would scroll nowhere.
//
// An empty result means the text has no usable characters (punctuation only, or nothing at all).
// Generate substitutes its own fallback for that; callers that build links have nothing sensible
// to point at and should drop the anchor instead.
//
// 把标题文本规范化为该标题将携带的锚点 id。
//
// 它与 Generate 使用完全相同的规则，抽成纯函数是为了让链接改写器在渲染之前就能算出某个标题
// 会得到什么 id。两者必须逐字节一致：`[[文章#标题]]` 在渲染之前被改写成 `#<slug>`，
// 标题元素在渲染之后携带 `id="<slug>"`。一旦分叉，链接就会滚到空处。
//
// 空结果表示这段文本没有可用字符（只有标点，或者什么都没有）。Generate 会用自己的兜底值替代；
// 而构造链接的调用方没有可指向的目标，应当直接放弃锚点。
func slugifyHeadingID(raw string) string {
	value := util.TrimLeftSpace([]byte(raw))
	value = util.TrimRightSpace(value)

	var b strings.Builder
	pendingDash := false
	for _, r := range string(value) {
		switch {
		case r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '-' || r == '_':
			// Collapse runs of separators into one dash, and never emit a leading dash.
			// 把连续分隔符合并成一个短横，且不输出前导短横。
			if b.Len() > 0 {
				pendingDash = true
			}
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if pendingDash {
				b.WriteByte('-')
				pendingDash = false
			}
			b.WriteRune(unicode.ToLower(r))
		default:
			// Punctuation and symbols are dropped, but they do not join words: "a.b" and
			// "a b" must not collapse onto the same id.
			// 标点与符号被丢弃，但不连接词："a.b" 与 "a b" 不应塌成同一个 id。
			pendingDash = b.Len() > 0
		}
	}

	return b.String()
}

// Put implements parser.IDs.
func (s *blogHeadingIDs) Put(value []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[string(value)] = true
}

// itoaSmall renders a small positive int without pulling in strconv.
// itoaSmall 渲染一个小的正整数，避免引入 strconv。
func itoaSmall(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 && i > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// blogHeadingIDOptions returns the per-conversion parse options that install the id generator
// above.
//
// These must be passed to Markdown.Convert, not to goldmark.WithParserOptions: WithContext
// returns a parser.ParseOption (func(*ParseConfig)), while WithParserOptions requires a
// parser.Option (an interface with SetParserOption(*Config)). The two are not interchangeable,
// and passing the former there does not compile.
//
// Going through Convert is also what makes each document start from a fresh table, since
// Convert builds a new ParseConfig per call.
//
// blogHeadingIDOptions 返回安装上述 id 生成器的「每次转换」解析选项。
//
// 它们必须传给 Markdown.Convert，而不是 goldmark.WithParserOptions：WithContext 返回
// parser.ParseOption（func(*ParseConfig)），而 WithParserOptions 要求 parser.Option
// （带 SetParserOption(*Config) 的接口）。两者不可互换，把前者传进去无法通过编译。
//
// 走 Convert 还带来另一个好处：Convert 每次调用都会新建 ParseConfig，
// 因此每篇文档都从一张全新的表开始。
func blogHeadingIDOptions() []parser.ParseOption {
	return []parser.ParseOption{
		parser.WithContext(parser.NewContext(parser.WithIDs(newBlogHeadingIDs()))),
	}
}

// Obsidian block references.
//
// A block id is written at the end of the block it names:
//
//	根管治疗的三个步骤…… ^step-1
//
// Obsidian hides that marker and makes the block addressable as `[[note#^step-1]]`. The blog has
// to do both halves of that, or every block link in the vault scrolls nowhere and every such
// paragraph ends with a stray `^step-1` on the page.
//
// 块引用。
//
// 块 id 写在它所命名的块末尾：
//
//	根管治疗的三个步骤…… ^step-1
//
// Obsidian 会隐藏这个标记，并让该块可以按 `[[笔记#^step-1]]` 寻址。博客必须把这两半都做到，
// 否则仓库里每一个块链接都滚不到任何地方，而且每一段这样的正文末尾都会在页面上残留一个
// `^step-1`。

// blogBlockIDRegex matches the trailing marker, including the whitespace that separates it from
// the text. The leading whitespace is required: without it `x^2` — an exponent, not a reference —
// would be stripped out of every formula written as plain text.
//
// blogBlockIDRegex 匹配行尾标记，连同上文与它之间的空白。前导空白是必需的：
// 少了它，`x^2`（指数，而不是引用）就会被从每一处纯文本公式里剥掉。
var blogBlockIDRegex = regexp.MustCompile(`[ \t]+\^([A-Za-z0-9_-]+)$`)

// blogBlockIDs turns trailing `^id` markers into element ids.
//
// It runs as an AST transformer rather than a text pre-pass because the marker has to be removed
// from the node that owns it: a pre-pass over the raw Markdown would also eat `^id` inside fenced
// code, indented code and inline code spans, where it is content the reader must see.
//
// blogBlockIDs 把行尾的 `^id` 标记变成元素 id。
//
// 它以 AST 转换器而不是文本预处理的形式运行，因为标记必须从拥有它的节点上移除：
// 对原始 Markdown 做预处理会连围栏代码块、缩进代码块与行内代码里的 `^id` 一起吃掉，
// 而那些地方它是读者必须看见的内容。
type blogBlockIDs struct{}

func newBlogBlockIDs() *blogBlockIDs { return &blogBlockIDs{} }

// Transform implements parser.ASTTransformer.
//
// Only block nodes are inspected, and only the plain text at their very end. That is what keeps
// the scan away from code: a paragraph made of a code span has a CodeSpan at its end, and a
// fenced block is not a paragraph at all.
//
// The marker is matched against the source slice covered by the trailing run of text siblings
// rather than against a single node, because the Typographer extension splits a text node at
// every "-" it meets: `^ref-1` arrives as two nodes, `"… ^ref"` and `"-1"`. Looking at one node
// would miss every block id that contains a hyphen — which is most of them.
//
// Transform 实现 parser.ASTTransformer。
//
// 它只检查块级节点，且只看它们最末尾的纯文本。这正是扫描不会碰到代码的原因：
// 由行内代码构成的段落，末尾是 CodeSpan；而围栏代码块根本不是段落。
//
// 标记是拿「末尾连续若干个文本兄弟节点所覆盖的源码区间」去匹配的，而不是拿单个节点，
// 因为 Typographer 扩展会在遇到的每个 "-" 处切开文本节点：`^ref-1` 到达时是两个节点，
// `"… ^ref"` 与 `"-1"`。只看一个节点会漏掉所有带短横的块 id——也就是绝大多数。
func (t *blogBlockIDs) Transform(doc *gast.Document, reader text.Reader, pc parser.Context) {
	source := reader.Source()
	_ = gast.Walk(doc, func(n gast.Node, entering bool) (gast.WalkStatus, error) {
		if !entering {
			return gast.WalkContinue, nil
		}
		switch n.Kind() {
		case gast.KindParagraph, gast.KindTextBlock, gast.KindHeading:
		default:
			return gast.WalkContinue, nil
		}

		run := trailingTextNodes(n)
		if len(run) == 0 {
			return gast.WalkContinue, nil
		}

		// The element that will carry the id. A tight list item's body is an ast.TextBlock, and
		// goldmark renders a TextBlock as bare inline content — no tag, so nowhere to put an
		// attribute. The list item itself is the block in that case, and it does render a tag.
		//
		// 承载 id 的元素。紧凑列表项的正文是 ast.TextBlock，而 goldmark 把 TextBlock 渲染成
		// 裸的行内内容——没有标签，也就没有地方放属性。这种情况下块就是列表项本身，
		// 而它会渲染出标签。
		target := n
		if n.Kind() == gast.KindTextBlock {
			parent := n.Parent()
			if parent == nil || parent.Kind() != gast.KindListItem {
				return gast.WalkContinue, nil
			}
			target = parent
		}

		start := run[0].Segment.Start
		end := run[len(run)-1].Segment.Stop
		if end <= start || end > len(source) {
			return gast.WalkContinue, nil
		}
		// Only the tail of the run needs scanning: the marker is a few bytes, and a paragraph of
		// ordinary prose must not be re-sliced in full. The clamp may land inside a node, which is
		// fine — cut is an absolute offset and the truncation below works node by node.
		//
		// 只需要扫描这段连续节点的末尾：标记只有几个字节，一整段普通正文不必被整体重新切片。
		// 截断点可能落在某个节点内部，这没关系——cut 是绝对偏移，下面的截断是按节点做的。
		if end-start > blogBlockIDMaxTail {
			start = end - blogBlockIDMaxTail
		}
		value := source[start:end]
		m := blogBlockIDRegex.FindSubmatchIndex(value)
		if m == nil {
			return gast.WalkContinue, nil
		}

		// m[0] is where the separating whitespace starts, so cutting there removes the marker
		// and the space before it in one step, leaving the sentence untouched.
		// m[0] 是分隔空白开始的位置，从这里截断就一步去掉了标记与它前面的空格，
		// 句子本身不受影响。
		cut := start + m[0]
		for i := len(run) - 1; i >= 0; i-- {
			node := run[i]
			if node.Segment.Start >= cut {
				parent := node.Parent()
				parent.RemoveChild(parent, node)
				continue
			}
			if node.Segment.Stop > cut {
				node.Segment = node.Segment.WithStop(cut)
			}
			break
		}

		target.SetAttributeString("id", []byte("b-"+string(value[m[2]:m[3]])))
		return gast.WalkContinue, nil
	})
}

// blogBlockIDMaxTail bounds how much source text the scan may look at. A marker is a few bytes;
// the bound only exists so a paragraph of ordinary prose is never re-sliced in full.
//
// blogBlockIDMaxTail 限制扫描可回看的源码长度。标记只有几个字节；这个上限只是为了让
// 一整段普通正文永远不必被整体重新切片。
const blogBlockIDMaxTail = 128

// blogBlockIDMaxTailNodes bounds how many siblings the run may contain, so a paragraph made of
// hundreds of typographer-split fragments cannot turn the scan into a full traversal.
//
// blogBlockIDMaxTailNodes 限制这段连续节点的个数，使一个被 Typographer 切成上百片的段落
// 不会把扫描变成整段遍历。
const blogBlockIDMaxTailNodes = 32

// trailingTextNodes returns the run of plain-text siblings at the end of a block, in document
// order.
//
// trailingTextNodes 返回一个块末尾连续纯文本兄弟节点（按文档顺序）。
func trailingTextNodes(n gast.Node) []*gast.Text {
	run := make([]*gast.Text, 0, 4)
	for c := n.LastChild(); c != nil && len(run) < blogBlockIDMaxTailNodes; c = c.PreviousSibling() {
		t, ok := c.(*gast.Text)
		if !ok || t.IsRaw() {
			break
		}
		run = append(run, t)
	}
	for i, j := 0, len(run)-1; i < j; i, j = i+1, j-1 {
		run[i], run[j] = run[j], run[i]
	}
	return run
}

// blogBlockIDPriority runs the block-id scan after every built-in transformer.
//
// goldmark sorts transformers ascending by priority and runs them in that order; the built-ins top
// out at 1000 (the attribute pass). A larger number therefore means "the document is fully
// parsed", which is what this scan needs: it must see the final inline children, including the
// ones the built-in passes inserted.
//
// blogBlockIDPriority 让块 id 扫描在所有内置转换器之后运行。
//
// goldmark 按优先级升序排序并依次执行；内置的最高是 1000（属性处理）。因此更大的数字意味着
// 「文档已完全解析」，这正是本扫描需要的：它必须看到最终的行内子节点，
// 包括内置处理插入的那些。
const blogBlockIDPriority = 9999

// blogBlockIDOptions returns the parser option that installs the block-id transformer.
//
// 返回安装块 id 转换器的解析选项。
func blogBlockIDOptions() parser.Option {
	return parser.WithASTTransformers(util.Prioritized(newBlogBlockIDs(), blogBlockIDPriority))
}

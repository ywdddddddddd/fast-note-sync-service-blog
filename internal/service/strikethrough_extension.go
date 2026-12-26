package service

import (
	"github.com/yuin/goldmark"
	gast "github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Obsidian strikethrough syntax: ~~deleted text~~  →  <del>deleted text</del>
//
// goldmark's built-in Strikethrough extension (part of GFM) scans with a minimum run length of 1,
// which makes a single "~" a valid delimiter. Prose is full of single tildes — "1~2mm",
// "约 3~5 天，严重者 7~10 天", "a~b~c" — so two of them on one line were paired and everything
// between them rendered as <del>. This extension keeps the upstream AST node
// (extension/ast Strikethrough) and <del> rendering, but requires the delimiter to be exactly
// two consecutive "~", so a single "~" is just a tilde.
//
// Obsidian 的删除线语法：~~删除文本~~  →  <del>删除文本</del>
//
// goldmark 自带的 Strikethrough 扩展（GFM 的一部分）以最小连续长度 1 扫描，于是单个 "~"
// 也是合法定界符。正文里到处是单波浪线 —— 「1~2mm」「约 3~5 天，严重者 7~10 天」「a~b~c」——
// 一行里出现两个就会被配成一对，中间的一切渲染成 <del>。本扩展沿用上游 AST 节点
// （extension/ast 的 Strikethrough）与 <del> 渲染，但要求定界符必须恰好是两个连续的 "~"，
// 单个 "~" 就只是一个波浪线。

type doubleStrikethroughDelimiterProcessor struct{}

func (p *doubleStrikethroughDelimiterProcessor) IsDelimiter(b byte) bool { return b == '~' }

func (p *doubleStrikethroughDelimiterProcessor) CanOpenCloser(opener, closer *parser.Delimiter) bool {
	return opener.Char == closer.Char
}

func (p *doubleStrikethroughDelimiterProcessor) OnMatch(consumes int) gast.Node {
	return extast.NewStrikethrough()
}

var defaultDoubleStrikethroughDelimiterProcessor = &doubleStrikethroughDelimiterProcessor{}

type doubleStrikethroughParser struct{}

var defaultDoubleStrikethroughParser = &doubleStrikethroughParser{}

func (s *doubleStrikethroughParser) Trigger() []byte { return []byte{'~'} }

func (s *doubleStrikethroughParser) Parse(parent gast.Node, block text.Reader, pc parser.Context) gast.Node {
	before := block.PrecendingCharacter()
	line, segment := block.PeekLine()

	// The third argument is the minimum run length, and it must be 2: "~~" opens and closes a
	// strikethrough, "~" is just a range separator or an approximation sign.
	//
	// 第三个参数是最小连续长度，必须是 2："~~" 开合删除线，"~" 只是一个范围分隔符或约等号。
	node := parser.ScanDelimiter(line, before, 2, defaultDoubleStrikethroughDelimiterProcessor)
	// OriginalLength > 2 rejects "~~~" (a fenced code delimiter and a common typo); a preceding
	// "~" rejects the tail of a longer run such as "a~~~b".
	// OriginalLength > 2 会拒绝 "~~~"（围栏代码块分隔符，也是常见误输入）；前置的 "~" 会拒绝
	// "a~~~b" 这类更长连续波浪线的尾部。
	if node == nil || node.OriginalLength > 2 || before == '~' {
		return nil
	}

	node.Segment = segment.WithStop(segment.Start + node.OriginalLength)
	block.Advance(node.OriginalLength)
	pc.PushDelimiter(node)
	return node
}

func (s *doubleStrikethroughParser) CloseBlock(parent gast.Node, pc parser.Context) {}

// doubleStrikethroughHTMLRenderer renders Strikethrough nodes as <del>.
// doubleStrikethroughHTMLRenderer 把 Strikethrough 节点渲染为 <del>。
type doubleStrikethroughHTMLRenderer struct {
	html.Config
}

func newDoubleStrikethroughHTMLRenderer(opts ...html.Option) renderer.NodeRenderer {
	r := &doubleStrikethroughHTMLRenderer{Config: html.NewConfig()}
	for _, opt := range opts {
		opt.SetHTMLOption(&r.Config)
	}
	return r
}

func (r *doubleStrikethroughHTMLRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(extast.KindStrikethrough, r.renderStrikethrough)
}

func (r *doubleStrikethroughHTMLRenderer) renderStrikethrough(
	w util.BufWriter, source []byte, n gast.Node, entering bool) (gast.WalkStatus, error) {
	if entering {
		if n.Attributes() != nil {
			_, _ = w.WriteString("<del")
			html.RenderAttributes(w, n, html.GlobalAttributeFilter)
			_ = w.WriteByte('>')
		} else {
			_, _ = w.WriteString("<del>")
		}
	} else {
		_, _ = w.WriteString("</del>")
	}
	return gast.WalkContinue, nil
}

// doubleStrikethroughExtension wires the parser and renderer into a goldmark instance.
// doubleStrikethroughExtension 把解析器与渲染器接入 goldmark 实例。
type doubleStrikethroughExtension struct{}

// DoubleStrikethrough is the ~~strikethrough~~ extension that only accepts exactly two "~".
// DoubleStrikethrough 是只接受恰好两个 "~" 的 ~~删除线~~ 扩展。
var DoubleStrikethrough = &doubleStrikethroughExtension{}

func (e *doubleStrikethroughExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(parser.WithInlineParsers(
		util.Prioritized(defaultDoubleStrikethroughParser, 500),
	))
	m.Renderer().AddOptions(renderer.WithNodeRenderers(
		util.Prioritized(newDoubleStrikethroughHTMLRenderer(), 500),
	))
}

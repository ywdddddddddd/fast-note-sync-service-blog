package routers

import (
	"encoding/json"
	"html/template"
	"regexp"
	"strings"

	"github.com/haierkeys/fast-note-sync-service/internal/dto"
)

// Interactive knowledge graph.
//
// Rewritten after reading the reference implementation
// (obsidian-digital-garden, src/site/_includes/components/graphScript.njk) instead of guessing
// from screenshots. What that reading changed:
//
//   - Physics is d3-force, not hand-rolled: forceManyBody + forceCenter + forceLink +
//     forceCollide + forceRadial, with the reference's constants.
//   - Drag is d3-drag with the fx/fy + alphaTarget pattern, and a click is told apart from a drag
//     by time and distance (dt < 500ms && dist < 5px).
//   - Zoom is d3-zoom with scaleExtent [0.25, 4], followed by a zoom-to-fit once the layout
//     settles.
//   - Labels start at alpha 0 and fade in with zoom: alpha = max((k-1)/3.75, 0). The reference
//     does this because a permanently visible caption per node is unreadable at rest — which was
//     the original complaint that started this rewrite.
//   - Hover drives an alpha hierarchy (nodes 1/0.1, links 0.8/0.05) smoothed by a per-frame lerp
//     of 0.15, and gives active links the accent colour. That, not any single effect, is what
//     reads as "graceful".
//   - The reference's current node carries an extra r+1.5 ring.
//
// Three deliberate departures from the reference are marked where they occur: the renderer is SVG
// on a pointer device and 2D canvas on a touch device, rather than PixiJS everywhere; the graph is
// docked rather than placed in a sidebar; and node radius is fixed rather than degree-derived, so
// that distance — not size — encodes how closely a note is related.
//
// 交互式知识图谱。
//
// 本文件在读完参考实现（obsidian-digital-garden 的 graphScript.njk）之后重写，而不再凭截图猜测。
//
// 三处对参考实现的有意偏离在各自位置标注：渲染用 SVG 而不是 PixiJS；图谱停靠在页面上而不是放进侧栏；
// 节点半径固定而不是按度数推导，使「距离」而不是「大小」编码关联的紧密程度。

// graphEngineJS returns the engine script with its asset version substituted.
//
// The module's import specifier lives inside a Go raw string, so it cannot interpolate a
// constant. Substituting the fingerprint on the way out keeps the version in one place and makes
// a stale cached bundle impossible rather than merely unlikely.
//
// graphEngineJS 返回替换过资源版本的引擎脚本。
//
// 模块的 import 说明符位于 Go 原始字符串内，无法插值一个常量。
// 在输出时替换指纹把版本集中在一处，并使「读者拿到过期缓存」从不太可能变成不可能。
func graphEngineJS() template.JS {
	return template.JS(strings.Replace(blogGraphEngineJS, "__D3V__", d3GraphAssetVersion, 1))
}

// graphDataJSON serialises the graph for the client simulation.
//
// graphDataJSON 把图谱序列化给客户端模拟使用。
func graphDataJSON(g *dto.BlogGraphDTO) template.JS {
	return graphDataJSONWithSections(g, nil)
}

// graphDataJSONWithSections is graphDataJSON plus the per-node column and degree fields.
//
// The column is derived from the note's vault path, which the graph DTO does not carry: a node
// knows its slug, not where it lives. The caller therefore hands over the slug→path index it
// already has, and a node whose slug is missing from it is filed under 其他 rather than dropped —
// a graph must never lose a node because one lookup missed.
//
// inDegree and outDegree are counted over the edge set the client is about to receive, not over
// the whole vault: a node's size has to describe the picture on screen, or a filtered view would
// keep drawing hubs that are no longer hubs.
//
// graphDataJSONWithSections 是 graphDataJSON 加上逐节点的栏目与出入链数。
//
// 栏目由笔记的仓库路径推导，而图谱 DTO 并不携带它：节点只知道自己的 slug，不知道自己在哪。
// 因此调用方把它已经拿到的 slug→path 索引交进来，索引里查不到的节点归入「其他」而不是被丢弃——
// 图谱绝不能因为一次查找未命中就少掉一个节点。
//
// inDegree 与 outDegree 是在客户端即将收到的这份边集上数的，而不是整个仓库：
// 节点的大小必须描述屏幕上这张图，否则筛选之后图里还画着已经不成立的枢纽。
func graphDataJSONWithSections(g *dto.BlogGraphDTO, pathBySlug map[string]string) template.JS {
	if g == nil || len(g.Nodes) == 0 {
		return template.JS("")
	}

	type node struct {
		ID    string  `json:"id"`
		Label string  `json:"label"`
		URL   string  `json:"url,omitempty"`
		X     float64 `json:"x"`
		Y     float64 `json:"y"`
		R     float64 `json:"r"`
		Hop   int     `json:"hop"`
		Focus bool    `json:"focus,omitempty"`
		// Section is the top-level column this note lives in, and SectionIdx its stable index.
		// Both are additive: a client that ignores them renders exactly what it rendered before.
		//
		// Section 是这篇笔记所在的顶层栏目，SectionIdx 是它的稳定下标。两者都是增量字段：
		// 忽略它们的客户端画出来的东西与之前完全一样。
		Section    string `json:"section,omitempty"`
		SectionIdx int    `json:"sectionIdx"`
		InDegree   int    `json:"inDegree"`
		OutDegree  int    `json:"outDegree"`
	}
	type edge struct {
		Source string `json:"source"`
		Target string `json:"target"`
		Dir    string `json:"dir,omitempty"`
		Hop    int    `json:"hop"`
	}
	// section is one entry of the top-level summary the toolbar builds its pills from.
	// section 是顶层汇总的一项，工具栏据此生成筛选药丸。
	type section struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
		Idx   int    `json:"idx"`
	}
	payload := struct {
		Width    int       `json:"w"`
		Height   int       `json:"h"`
		Nodes    []node    `json:"nodes"`
		Edges    []edge    `json:"edges"`
		Sections []section `json:"sections"`
	}{
		Width:    g.Width,
		Height:   g.Height,
		Nodes:    make([]node, 0, len(g.Nodes)),
		Edges:    make([]edge, 0, len(g.Edges)),
		Sections: make([]section, 0, len(graphSectionOrder)+1),
	}

	// Degrees first: the node list below reads them, and an edge whose endpoint was dropped by
	// the node budget simply contributes nothing.
	// 先数度数：下面的节点列表要读它，而端点被节点预算丢掉的边自然不贡献任何计数。
	inDeg := make(map[string]int, len(g.Nodes))
	outDeg := make(map[string]int, len(g.Nodes))
	for _, e := range g.Edges {
		if e == nil {
			continue
		}
		// A local graph marks the edge "in" when the frontier note is the link's target, so the
		// writer is Target rather than Source. Global edges carry no direction because they are
		// always written source → target.
		//
		// 局部图在「边界笔记是链接目标」时把边标成 "in"，此时发出方是 Target 而不是 Source。
		// 全站图不带方向，因为它永远是 source → target。
		if e.Dir == "in" {
			inDeg[e.Source]++
			outDeg[e.Target]++
			continue
		}
		outDeg[e.Source]++
		inDeg[e.Target]++
	}

	counts := make([]int, len(graphSectionOrder)+1)
	for _, n := range g.Nodes {
		name, idx := graphSectionOfSlug(n.URL, pathBySlug)
		counts[idx]++
		payload.Nodes = append(payload.Nodes, node{
			ID: n.ID, Label: n.Label, URL: n.URL,
			X: n.X, Y: n.Y, R: n.R, Hop: n.Hop, Focus: n.Focus,
			Section: name, SectionIdx: idx,
			InDegree: inDeg[n.ID], OutDegree: outDeg[n.ID],
		})
	}
	for _, e := range g.Edges {
		if e == nil {
			continue
		}
		payload.Edges = append(payload.Edges, edge{
			Source: e.Source, Target: e.Target, Dir: e.Dir, Hop: e.Hop,
		})
	}

	// Empty columns are left out: a pill reading "0" filters the picture down to nothing, which
	// is a control that only ever does harm.
	// 空栏目不列出：一颗写着「0」的药丸会把图筛成空白，那是一个只会帮倒忙的控件。
	for i, name := range graphSectionOrder {
		if counts[i] > 0 {
			payload.Sections = append(payload.Sections, section{Name: name, Count: counts[i], Idx: i})
		}
	}
	if counts[len(graphSectionOrder)] > 0 {
		payload.Sections = append(payload.Sections, section{
			Name: graphOtherSection, Count: counts[len(graphSectionOrder)], Idx: len(graphSectionOrder),
		})
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return template.JS("")
	}
	return template.JS(raw)
}

// graphSectionOrder is the six top-level columns, in reading order. The order is the vault's own
// numbering and is deliberately hard-coded: it is the shelf's spine, not a derived fact, and a
// palette index has to stay stable across requests or a reader's filter would change meaning
// between two page loads.
//
// graphSectionOrder 是六大顶层栏目，按阅读顺序。这个顺序刻意写死：它是书架的脊梁而不是推导出来的
// 事实，而调色板下标必须在请求之间保持稳定，否则读者的筛选会在两次打开之间换掉含义。
var graphSectionOrder = []string{"杏海无岸", "卿本自然", "心手合一", "投石问路", "羁行散记", "芥舟渡海"}

// graphOtherSection collects everything outside those six: 简历, 其它, the vault root, and any
// folder added later. Filing them together is honest — the alternative is a seventh colour that
// means "miscellaneous" and grows a legend nobody reads.
//
// graphOtherSection 收纳六大栏目之外的一切：简历、其它、仓库根目录，以及以后新增的目录。
// 把它们归到一起是诚实的做法——另一种选择是给「杂项」一种第七个颜色，长出一条没人看的图例。
const graphOtherSection = "其他"

// graphSectionNoise strips the reading-order numbering people put in front of folder names, the
// same three rules the section pages use (see blogSectionNoise in the service package). Duplicated
// here rather than exported because the router must not depend on a service-internal detail.
//
// The rules are anchored on a bracket or a separator on purpose: a bare leading number is part of
// the name more often than not ("2024 年总结" is a title, not folder 2024), so stripping digits
// alone would rename real folders.
//
// graphSectionNoise 剥掉人们写在目录名前的阅读顺序编号，与版块页同三条规则
// （见 service 包的 blogSectionNoise）。在这里重写而不是导出，因为路由层不该依赖 service 的内部细节。
//
// 这三条规则刻意锚定在括号或分隔符上：裸的开头数字多半是名字的一部分
// （「2024 年总结」是一个标题，不是 2024 号目录），只剥数字会把真实目录改名。
var graphSectionNoise = []*regexp.Regexp{
	regexp.MustCompile(`^\s*[（(]\s*\d+\s*[）)]\s*`),
	regexp.MustCompile(`[（(]\s*\d+\s*[）)]\s*$`),
	regexp.MustCompile(`^\s*\d+\s*[-_.、]\s*`),
}

// graphSectionClean applies the three rules above.
//
// graphSectionClean 应用上面三条规则。
func graphSectionClean(raw string) string {
	s := strings.TrimSpace(raw)
	for _, re := range graphSectionNoise {
		s = re.ReplaceAllString(s, "")
	}
	return strings.TrimSpace(s)
}

// graphSectionOfSlug resolves a node's column from its URL.
//
// graphSectionOfSlug 从节点 URL 解析它所属的栏目。
func graphSectionOfSlug(url string, pathBySlug map[string]string) (string, int) {
	slug := strings.TrimPrefix(url, "/blog/")
	if slug == url || slug == "" {
		return graphOtherSection, len(graphSectionOrder)
	}
	p, ok := pathBySlug[slug]
	if !ok || p == "" {
		return graphOtherSection, len(graphSectionOrder)
	}
	p = strings.ReplaceAll(p, "\\", "/")
	p = strings.TrimPrefix(p, "/")
	seg := p
	if i := strings.Index(p, "/"); i > 0 {
		seg = p[:i]
	}
	seg = graphSectionClean(seg)
	for i, name := range graphSectionOrder {
		if seg == name {
			return name, i
		}
	}
	return graphOtherSection, len(graphSectionOrder)
}

// blogGraphEngineJS is the graph's client behaviour: d3 physics, d3 drag, d3 zoom, SVG paint,
// the depth slider, and the fullscreen layer.
//
// Why one script owns all of it: an earlier version had a second script that re-fetched a
// server-rendered SVG and assigned it with container.innerHTML. That assignment destroyed the
// elements the simulation was drawing into, so the graph went motionless, the zoom binding died
// with the replaced subtree, and the depth control appeared to do nothing but replace the picture.
// Nothing in a second script could have fixed that; the fix is that exactly one script owns the
// container.
//
// No backticks appear below — this is a Go raw string.
//
// blogGraphEngineJS 是图谱的客户端行为：d3 物理、d3 拖动、d3 缩放、SVG 绘制、深度滑块与全屏浮层。
//
// 为什么由一个脚本统管全部：早先的版本有第二个脚本，它会重新取一份服务端渲染的 SVG
// 并用 container.innerHTML 赋值。那次赋值销毁了模拟正在绘制的元素，
// 于是图失去动作、缩放绑定随被替换的子树一起死掉，而深度控件看起来只是换了一张图。
// 第二个脚本里没有任何改法能解决这件事；正确的修法是让容器只有一个属主。
//
// 下面没有反引号——这是 Go 原始字符串。
const blogGraphEngineJS string = `import { forceSimulation, forceManyBody, forceCenter, forceLink, forceCollide, forceRadial, drag, zoom, zoomIdentity, select } from '/static/js/d3-graph.min.js?v=__D3V__';
(function(){
  'use strict';

  var NS = 'http://www.w3.org/2000/svg';
  var STILL = window.matchMedia('(prefers-reduced-motion: reduce)').matches;

  var root = document.getElementById('graph-root');
  // The standalone page mounts the same engine into a full-viewport stage and carries its own
  // toolbar. It has no dock, no depth slider and no fullscreen layer, so everything below that
  // belongs to the dock is guarded rather than assumed.
  //
  // 独立页把同一套引擎挂进满屏舞台，并自带工具栏。它没有停靠区、没有深度滑块、没有全屏浮层，
  // 因此下面属于停靠区的一切都是「有则用」而不是「假定存在」。
  var standalone = document.getElementById('graph-standalone');
  if (!root && !standalone) { return; }
  var fab = document.getElementById('graph-fab');
  var panel = document.getElementById('graph-panel');
  var backdrop = document.getElementById('graph-backdrop');
  var collapseBtn = document.getElementById('gc-collapse');
  var canvas = document.getElementById('graph-canvas');
  var slider = document.getElementById('gc-depth');
  var depthOut = document.getElementById('gc-depth-v');
  var btnFull = document.getElementById('gc-full');
  var btnExpand = document.getElementById('gc-expand');
  var layer = document.getElementById('graph-layer');
  var layerTitle = document.getElementById('graph-layer-title');
  var layerBody = document.getElementById('graph-layer-body');
  var layerClose = document.getElementById('graph-layer-close');

  // ── colours ────────────────────────────────────────────────────────
  // Two kinds of colour, deliberately kept apart:
  //
  //   LIVE.*   a var() reference. Written into an inline style, the browser re-resolves it on the
  //            very next paint when the theme flips — no script, no frame of stale colour.
  //   THEME.*  the computed value, read through a probe so calc()/color-mix() work. Needed where
  //            the script itself has to know the colour, and as the fallback when a token is
  //            absent.
  //
  // The split is the fix for this page's worst defect. It used to resolve every colour once at
  // mount and write the result into the SVG, so a reader who pressed the theme key got a dark page
  // carrying light-theme dots — the dark values of --gsec-* were never used. "Colour is the
  // column" is the whole point of this graph; a palette that stops following the theme deletes it.
  //
  // 两种颜色，刻意分开：
  //
  //   LIVE.*   var() 引用。写进内联样式后，主题一翻浏览器就在下一帧重新解析——不经脚本，没有一帧旧色。
  //   THEME.*  经探针解析出的计算值。脚本自己需要知道颜色时用它，也是令牌缺失时的兜底。
  //
  // 这个区分正是本页最严重缺陷的修法：它过去在挂载时把所有颜色解析一次并写进 SVG，
  // 于是按下主题键的读者得到一张深色页面配亮色主题的圆点——--gsec-* 的暗色值从未被用上。
  // 「颜色即栏目」是这张图的全部意义，一套不再跟随主题的色板等于把意义删掉。
  var probe = document.createElement('div');
  probe.style.display = 'none';
  document.body.appendChild(probe);
  function resolve(name, fallback) {
    var raw = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
    if (!raw) { return fallback; }
    // Reset first: an unparsable value would otherwise leave the probe on the previous colour and
    // hand back a stale answer that looks perfectly valid.
    // 先清空：一个解析不了的值会让探针停在上一个颜色上，回传一个看起来完全正常的旧答案。
    probe.style.color = '';
    probe.style.color = raw;
    var got = getComputedStyle(probe).color;
    return got || fallback;
  }
  // live asks whether the token exists at all. var(--x) with nothing behind it resolves to the
  // guaranteed-invalid value and paints as nothing, so a missing palette would give an invisible
  // graph rather than a wrong-coloured one. Returning an empty string here makes the caller fall
  // back to the computed value, so the picture stays legible while the theme file remains the one
  // place the palette is defined.
  //
  // live 先问令牌到底存不存在。没有定义的 var(--x) 解析为无效值、画出来什么都没有，
  // 于是「色板丢了」会表现为一张看不见的图，而不是一张颜色不对的图。
  // 这里返回空串，让调用方退回计算值，因此图在主题文件仍是色板唯一定义处的前提下保持可读。
  function live(name) {
    var raw = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
    return raw ? 'var(' + name + ')' : '';
  }
  var SECTION_FALLBACK = ['#5f8f8b', '#6f9b5e', '#b07a4e', '#5c7ba0', '#8f6b8e', '#b8913c'];
  var OTHER_FALLBACK = '#9a9a9a';
  var THEME = {
    sections: [], other: '', main: '', edge: '', accent: '', label: '',
    foreground: '', muted: '', border: '', card: ''
  };
  // Only the column palette and the two link colours are painted through live references. The rest
  // of what the script paints is a computed value, because the script needs the colour itself (a
  // caption's halo is the page background at a known opacity, for instance).
  //
  // 只有栏目色板与两种连线颜色经活引用绘制。脚本画的其余颜色是计算值，因为脚本自己需要那个颜色
  // （例如标签的描边光晕就是页面底色加一个已知不透明度）。
  var LIVE = { sections: [], other: '', edge: '', accent: '' };

  // readTheme takes one snapshot of the palette. Every token the picture depends on is here, in
  // one place, so no call site has to guess which variable it should be reading — and so a theme
  // switch has exactly one thing to re-read. The tokens the page CSS paints (main / label, and
  // the four chrome ones) are part of it too: the snapshot is the whole palette, not the half this
  // file happens to draw.
  //
  // readTheme 取一次色板快照。图依赖的每个令牌都在这里、只在一处，
  // 因此没有哪个调用点需要猜自己该读哪个变量，而一次主题切换也只有一个东西要重读。
  // 四个界面令牌（foreground / muted / border / card）也在里面，因为工具栏与选中卡片是由页面 CSS
  // 从它们画出来的：快照是整套色板，而不是 SVG 恰好画到的那一半。
  function readTheme() {
    THEME.sections = [];
    LIVE.sections = [];
    for (var i = 0; i < SECTION_FALLBACK.length; i++) {
      THEME.sections.push(resolve('--gsec-' + i, SECTION_FALLBACK[i]));
      LIVE.sections.push(live('--gsec-' + i));
    }
    THEME.other = resolve('--gsec-other', OTHER_FALLBACK);
    LIVE.other = live('--gsec-other');
    THEME.main = resolve('--graph-main', '#4b7a43');
    THEME.edge = resolve('--graph-edge', '#c2c2c2');
    THEME.accent = resolve('--graph-accent', '#4b7a43');
    // The links are the one thing the script paints that used to be a frozen computed value, and
    // that is exactly why they were the one thing that stayed light-grey on a dark page: --graph-edge
    // had no dark value at all, so resolve() kept handing back the light #c2c2c2 every time restyle()
    // ran. Both halves are fixed: the token now exists in all three dark tracks (blog_theme.go), and
    // the value written onto a line is a live var() reference, so a theme flip repaints the edges in
    // the same frame as the dots instead of waiting for this script to be told.
    //
    // 连线是脚本画的唯一一处过去被冻成计算值的颜色，这也正是它成为「暗色页面上唯一停在浅灰」的
    // 那个东西的原因：--graph-edge 根本没有暗色值，于是 restyle() 每次跑，resolve() 都还回浅色的
    // #c2c2c2。两半都修了：令牌现在在三条暗色轨道里都存在（blog_theme.go），而写到线上的值是活的
    // var() 引用——主题一翻，连线与圆点在同一帧重画，不必等这个脚本被告知。
    LIVE.edge = live('--graph-edge');
    LIVE.accent = live('--graph-accent');
    THEME.label = resolve('--graph-label', '#8e8e90');
    THEME.foreground = resolve('--foreground', '#34322d');
    THEME.muted = resolve('--muted-foreground', '#858481');
    THEME.border = resolve('--border', 'rgba(0,0,0,.12)');
    THEME.card = resolve('--card', '#fff');
  }

  // sectionFill returns a live reference, not a colour: assigning it to an inline fill means the
  // browser repaints the dots the instant the palette changes, without waiting for this script.
  //
  // sectionFill 返回的是活引用而不是颜色：把它赋给内联 fill，意味着色板一变浏览器就重画圆点，
  // 不必等这个脚本。
  function sectionFill(idx) {
    if (idx == null || idx < 0 || idx >= THEME.sections.length) {
      return LIVE.other || THEME.other;
    }
    return LIVE.sections[idx] || THEME.sections[idx];
  }
  // edgeStroke picks between the two link colours. The choice is this script's — only it knows
  // whether a link is active — but the value behind each choice stays a var() reference, so the
  // browser re-resolves it on the next paint when the theme flips. A var() reference expresses a
  // choice perfectly well; what it cannot do is compute one, and nothing here needs it to.
  //
  // edgeStroke 在两种连线颜色之间选。选择权属于本脚本——只有它知道一条边是否活跃——但每种选择
  // 背后的值仍是 var() 引用，因此主题翻转时浏览器在下一帧重新解析它。var() 引用完全能表达一次
  // 选择；它做不到的是计算出一个选择，而这里没有任何地方需要它计算。
  function edgeStroke(active) {
    if (active) { return LIVE.accent || THEME.accent; }
    return LIVE.edge || THEME.edge;
  }
  readTheme();

  // ── theme changes ──────────────────────────────────────────────────
  // Three signals, because the theme can change three ways and any one alone leaves a reader
  // holding a picture in the old palette:
  //
  //   fns:theme         the theme script's own broadcast, fired synchronously inside apply() —
  //                     the zero-frame path for a button press;
  //   matchMedia        the OS flipping day/night under a reader who pressed nothing;
  //   MutationObserver  the class on <html> changing by any other route. The backstop, and the
  //                     one signal a later edit to the theme script cannot forget to send.
  //
  // 三种信号，因为主题可以三种方式改变，只挂一种都会让读者手里留下一张旧色板的图：
  //
  //   fns:theme         主题脚本自己在 apply() 里同步广播——按下按钮的零帧路径；
  //   matchMedia        读者没按任何东西时，操作系统自己日夜切换；
  //   MutationObserver  <html> 上的 class 被任何其他途径改掉。兜底，也是主题脚本日后被改动时
  //                     唯一不可能忘记发出的信号。
  var mounts = [];

  function refreshThemeColors() {
    readTheme();
    for (var i = 0; i < mounts.length; i++) {
      if (mounts[i] && mounts[i].restyle) { mounts[i].restyle(); }
    }
  }

  document.addEventListener('fns:theme', refreshThemeColors);

  var darkQuery = window.matchMedia ? window.matchMedia('(prefers-color-scheme: dark)') : null;
  if (darkQuery) {
    if (darkQuery.addEventListener) { darkQuery.addEventListener('change', refreshThemeColors); }
    else if (darkQuery.addListener) { darkQuery.addListener(refreshThemeColors); }
  }

  var themeObserver = null;
  if (window.MutationObserver) {
    themeObserver = new MutationObserver(refreshThemeColors);
    themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] });
  }

  // The listeners are document-scoped, so their honest end is the document — not a mount: the
  // card mount is destroyed and rebuilt on every depth change, and unhooking the theme there would
  // leave the rebuilt graph in the palette of the one before it. pagehide is that end, and it is
  // also what stops a bfcache-restored page from running two sets of them.
  //
  // 监听器属于文档，因此它们真正的终点是文档而不是某次挂载：卡片挂载会随每次深度变化被销毁重建，
  // 在那里解绑会让重建后的图停在上一张的色板上。pagehide 才是那个终点，
  // 它同时避免从 bfcache 恢复的页面跑着两套监听。
  function releaseThemeListeners() {
    document.removeEventListener('fns:theme', refreshThemeColors);
    if (darkQuery) {
      if (darkQuery.removeEventListener) { darkQuery.removeEventListener('change', refreshThemeColors); }
      else if (darkQuery.removeListener) { darkQuery.removeListener(refreshThemeColors); }
    }
    if (themeObserver) { themeObserver.disconnect(); themeObserver = null; }
  }
  window.addEventListener('pagehide', function (ev) {
    if (ev && ev.persisted) { return; }
    releaseThemeListeners();
  });

  // ── data islands ───────────────────────────────────────────────────
  function readIsland(id) {
    var el = document.getElementById(id);
    if (!el) { return null; }
    try { return JSON.parse(el.textContent || 'null'); } catch (e) { return null; }
  }

  var islands = {};
  (function collect() {
    var ids = document.querySelectorAll('[id^="graph-data-"]');
    for (var i = 0; i < ids.length; i++) {
      var id = ids[i].id;
      var d = id.replace('graph-data-', '');
      if (d === 'global') { continue; }
      var data = readIsland(id);
      if (data && data.nodes && data.nodes.length) { islands[d] = data; }
    }
  })();

  // The slider's range comes from the data actually present, so a graph that stops at depth 2
  // does not offer a third position that renders nothing.
  //
  // 滑块范围取自真实存在的数据，因此一个只到深度 2 的图不会提供一个渲染出空白的第三档。
  var DEPTHS = Object.keys(islands).map(Number).sort(function(a, b){ return a - b; });
  if (standalone) { mountStandalone(); return; }
  if (!DEPTHS.length) { return; }
  var depth = DEPTHS.indexOf(parseInt(slider && slider.value, 10)) >= 0
    ? parseInt(slider.value, 10) : DEPTHS[DEPTHS.length - 1];
  if (slider) {
    slider.min = DEPTHS[0];
    slider.max = DEPTHS[DEPTHS.length - 1];
    slider.value = depth;
    slider.disabled = DEPTHS.length < 2;
  }
  if (depthOut) { depthOut.textContent = depth; }

  var globalData = null;       // fetched on first use // 首次使用时获取
  var globalFetching = false;
  var globalCallbacks = [];

  function withGlobalData(cb) {
    if (globalData) { cb(globalData); return; }
    globalCallbacks.push(cb);
    if (globalFetching) { return; }
    globalFetching = true;
    fetch('/blog/graph?scope=global&format=json', { credentials: 'same-origin' })
      .then(function (r) { return r.ok ? r.json() : null; })
      .then(function (data) {
        globalData = data;
        var waiting = globalCallbacks; globalCallbacks = [];
        waiting.forEach(function (fn) { fn(data); });
      })
      .catch(function () {
        var waiting = globalCallbacks; globalCallbacks = [];
        waiting.forEach(function (fn) { fn(null); });
      });
  }

  // ── mount ──────────────────────────────────────────────────────────
  // One function builds a complete, independent graph in a container. The card and the fullscreen
  // layer are two mounts of the same code, so they cannot drift apart in behaviour — and only the
  // fixed fullscreen mount needs a resize listener.
  //
  // 一个函数在容器里构建一幅完整且独立的图。卡片与全屏浮层是同一段代码的两次挂载，
  // 因此它们的行为不会各自漂移；只有尺寸固定的浮层挂载需要 resize 监听。
  function mountGraph(host, data, opts) {
    opts = opts || {};
    if (!host || !data || !data.nodes || !data.nodes.length) { return null; }
    var W = host.clientWidth || 0;
    var H = host.clientHeight || 0;
    // Width is a hard requirement — without it there is no horizontal space to lay anything out.
    // Height falls back rather than refusing: a flex child can legitimately report 0 while its
    // parent is still settling, and refusing there is what left the fullscreen layer empty.
    //
    // 宽度是硬条件——没有它就没有横向空间可布局。
    // 高度改为回退而不是拒绝：flex 子项在父级尚未稳定时确实可能报 0，
    // 而在这里拒绝正是让全屏浮层空着的原因。
    if (W < 40) { return null; }
    if (H < 40) {
      var ph = host.parentElement ? host.parentElement.clientHeight : 0;
      H = ph > 80 ? ph : 380;
    }

    // Touch is decided once per mount, not per event: the pointer type of the first tap is a
    // reliable signal, while a hybrid laptop reports a mouse on one event and a finger on the
    // next and would otherwise flip the whole interaction model mid-gesture.
    //
    // 触控在每次挂载时判定一次，而不是逐事件判定：第一次按下的指针类型是可靠信号，
    // 而混合设备会在一个事件上报鼠标、下一个事件上报手指，逐事件判定会让整套交互模型在
    // 一个手势中途翻转。
    var TOUCH = opts.touch != null ? !!opts.touch
      : (window.matchMedia('(pointer: coarse)').matches || window.innerWidth <= 860);

    while (host.firstChild) { host.removeChild(host.firstChild); }

    // Touch devices get the canvas renderer; a pointer device keeps the SVG one, unchanged.
    // The split is here, at the top, so the two renderers cannot share half a mount: everything
    // below this line is the SVG path and nothing of it runs on a phone.
    //
    // 触控设备走 canvas 渲染；指针设备保留原来的 SVG，一行不动。
    // 分叉放在这里、放在最上面，两个渲染器就不可能共用半次挂载：下面全部是 SVG 路径，
    // 手机上没有任何一行会跑到。
    if (TOUCH) { return mountCanvas(host, data, opts, W, H); }

    var svg = document.createElementNS(NS, 'svg');
    svg.setAttribute('viewBox', '0 0 ' + W + ' ' + H);
    svg.setAttribute('role', 'img');
    svg.setAttribute('aria-label', '知识图谱');
    svg.classList.add('graph-svg');
    // Forced inline, not left to the stylesheet.
    //
    // touch-action:none is what stops a finger dragged across the graph from scrolling the drawer
    // behind it — the reader believes they are looking at a picture, and the page moving under
    // their hand is the single most confusing thing this component can do. user-select:none keeps
    // a long press from starting a text selection over the captions.
    //
    // The two rules exist in the shared stylesheet for the dock and the layer, but this element is
    // also mounted on the standalone page, and the theme file belongs to another workstream. Inline
    // style is the one place that covers all three mounts without editing it.
    //
    // 强制内联，而不是交给样式表。
    //
    // touch-action:none 是「手指在图谱上滑动不会把后面的抽屉一起滚」的那一条——读者以为自己只是在看一张图，
    // 而页面在手下移动是这个组件能犯的最令人困惑的错误。user-select:none 让长按不会在标签上开始选中文本。
    //
    // 这两条规则在共用样式表里已经为停靠区与浮层写过，但这个元素也会挂在独立页上，而主题文件属于
    // 另一条工作线。内联样式是唯一能同时覆盖三处挂载而不改它的地方。
    svg.style.touchAction = 'none';
    svg.style.userSelect = 'none';
    svg.style.webkitUserSelect = 'none';
    var gLinks = document.createElementNS(NS, 'g');
    gLinks.setAttribute('class', 'g-edges');
    var gNodes = document.createElementNS(NS, 'g');
    gNodes.setAttribute('class', 'g-nodes');
    svg.appendChild(gLinks);
    svg.appendChild(gNodes);
    host.appendChild(svg);

    // Project the server's coordinates into this container so the first frame is already
    // sensible and matches the no-JavaScript picture.
    // 把服务端坐标投影到本容器，使第一帧就已合理，且与无 JavaScript 的图一致。
    var pj = project(data, W, H);
    var sc = pj.sc, ox = pj.ox, oy = pj.oy;

    var nodes = data.nodes.map(function (n) {
      return {
        id: n.id, label: n.label, url: n.url || '', r: hubRadius(n),
        hop: n.hop || 0, focus: !!n.focus,
        section: n.section || '', sectionIdx: (n.sectionIdx == null ? -1 : n.sectionIdx),
        inDegree: n.inDegree || 0, outDegree: n.outDegree || 0,
        hidden: false,
        x: (n.x || 0) * sc + ox, y: (n.y || 0) * sc + oy,
        el: null, body: null, dot: null, labelEl: null,
        baseAlpha: 1, targetAlpha: 1, curAlpha: 1, active: false
      };
    });
    var byId = {};
    nodes.forEach(function (n) { byId[n.id] = n; });

    var links = data.edges.map(function (e) {
      var line = document.createElementNS(NS, 'line');
      line.setAttribute('class', 'g-edge');
      // A live var() reference, not a resolved colour. The script still chooses which of the two
      // tokens a link uses (see edgeStroke), but the colour behind the token is the browser's to
      // re-resolve — so a theme switch repaints every edge without this script being involved, and
      // restyle() remains the repair pass for a mount whose token was missing.
      //
      // 活 var() 引用，而不是解析好的颜色。用哪个令牌仍由脚本选择（见 edgeStroke），
      // 但令牌背后的颜色交给浏览器重新解析——于是主题切换时每条边都重画，不经这个脚本；
      // restyle() 仍然是「挂载时令牌缺失」的修复遍。
      line.style.stroke = edgeStroke(false);
      gLinks.appendChild(line);
      return {
        source: e.source, target: e.target, dir: e.dir || '', hop: e.hop || 1,
        el: line, baseAlpha: 0.4, targetAlpha: 0.4, curAlpha: 0.4, active: false
      };
    }).filter(function (l) { return byId[l.source] && byId[l.target]; });

    nodes.forEach(function (n) {
      var g = document.createElementNS(NS, 'g');
      g.setAttribute('class', 'g-node' + (n.focus ? ' focus' : ''));
      // Identity lives on the element so hover never has to search an array. The array search was
      // the original approach and it failed invisibly: the event arrived, closest() resolved, and
      // the loop still matched nothing.
      // 身份写在元素上，使悬停无需搜索数组。那个搜索是原本的做法，它以完全不可见的方式失败了：
      // 事件到了、closest() 解析成功，循环却什么都没匹配上。
      g.setAttribute('data-node-id', n.id);

      if (n.url && !TOUCH) {
        var a = document.createElementNS(NS, 'a');
        a.setAttribute('href', n.url);
        a.appendChild(g);
        n.el = a;
      } else {
        // On touch there is deliberately no anchor at all. A first tap must select and reveal
        // neighbours, never navigate; the only way out is the card's own button, which is 44px
        // tall. Leaving the anchor in place was the whole "tapping a dot jumps away" defect.
        //
        // 触控下刻意不包 anchor。第一次轻点必须只选中并展示邻居，绝不跳转；唯一出口是卡片自己
        // 那颗 44px 高的按钮。留着 anchor 正是「点一下就跳走」的全部原因。
        n.el = g;
      }
      n.body = g;

      // Transparent hit target larger than the dot: the dot is ~13px across, and the caption
      // above it is pointer-events:none, so the area a reader most naturally aims at would
      // otherwise do nothing.
      // 透明的命中区比圆点大：圆点直径约 13px，而它上方的标签是 pointer-events:none，
      // 否则读者最自然会指向的区域毫无反应。
      var hit = document.createElementNS(NS, 'circle');
      hit.setAttribute('r', n.r + 6);
      hit.setAttribute('class', 'g-node-hit');
      g.appendChild(hit);

      var c = document.createElementNS(NS, 'circle');
      c.setAttribute('r', n.r);
      c.setAttribute('class', 'g-node-dot');
      n.dot = c;
      // The dot's colour is its column, set as an inline style rather than as an attribute: the
      // shared stylesheet already colours every .g-node circle, and a presentation attribute
      // loses to a stylesheet rule. Inline style is the only way to win without editing the
      // theme file, which belongs to another workstream.
      //
      // The value is a var() reference, not a resolved colour. That is what makes a theme switch
      // instant: the browser re-resolves it on the next paint, so the dots are already the dark
      // palette's values in the same frame the page turns dark — no event, no listener, no lag.
      //
      // 圆点颜色即栏目，用内联样式而不是属性：共用样式表已经给每个 .g-node circle 上了色，
      // 而表现属性会输给样式表规则。不改主题文件（它属于另一条工作线）的前提下，内联样式是唯一能赢的写法。
      //
      // 值是 var() 引用而不是解析好的颜色。这正是主题切换瞬时完成的原因：浏览器在下一帧重新解析它，
      // 于是页面变暗的同一帧里圆点已经是暗色板的值——不需要事件、不需要监听、没有延迟。
      c.style.fill = sectionFill(n.sectionIdx);
      var t = document.createElementNS(NS, 'title');
      t.textContent = n.label;
      c.appendChild(t);
      g.appendChild(c);

      if (n.focus) {
        var ring = document.createElementNS(NS, 'circle');
        ring.setAttribute('r', n.r + 1.5);
        ring.setAttribute('class', 'g-node-ring');
        g.insertBefore(ring, c);
      }

      // Labels start hidden and fade in with zoom, as the reference does.
      // 标签初始隐藏，随缩放渐显，与参考实现一致。
      var lb = document.createElementNS(NS, 'text');
      lb.setAttribute('class', 'g-node-label');
      lb.setAttribute('text-anchor', 'middle');
      lb.setAttribute('opacity', '0');
      lb.textContent = n.label.length > 14 ? n.label.slice(0, 14) + '…' : n.label;
      g.appendChild(lb);
      n.labelEl = lb;

      gNodes.appendChild(n.el);
    });

    // ── focus ────────────────────────────────────────────────────────
    // One-hop neighbourhood highlight, driven by hover on a pointer device and by a single tap on
    // touch. Both paths call the same function, so the two cannot describe different graphs.
    //
    // 一跳邻居高亮：指针设备由悬停驱动，触控设备由单次轻点驱动。两条路径调同一个函数，
    // 因此它们不可能描述出两张不同的图。
    var hovered = null;
    var selected = null;
    function setHover(id) {
      hovered = id;
      var near = {};
      if (id !== null) {
        near[id] = true;
        links.forEach(function (l) {
          if (l.source === id || l.target === id) { near[l.source] = true; near[l.target] = true; }
        });
      }
      links.forEach(function (l) {
        l.active = id !== null && (l.source === id || l.target === id);
        // Colour follows activity: a hovered note's links light up and the rest recede. Opacity
        // alone reads as "fading out", which is half the message. Set here rather than in paint()
        // because activity only ever changes on this path — paint() runs sixty times a second and
        // was rewriting the same stroke attribute on every frame.
        //
        // 颜色跟随活跃状态：被悬停笔记的链接亮起，其余退开。只改不透明度读起来是「正在淡出」，那是半个信息。
        // 写在这里而不是 paint()：活跃状态只在这条路径上变，而 paint() 每秒跑六十次，
        // 每帧都在重写同一个 stroke 属性。
        l.el.style.stroke = edgeStroke(l.active);
        var a = byId[l.source], b = byId[l.target];
        // A filtered-out column stays out, even while something else is highlighted: letting a
        // hidden node reappear at 14% would make the filter look like it only dims.
        //
        // 被筛掉的栏目在高亮别的节点时仍然不在场：让隐藏节点以 14% 重新出现，会让筛选看起来只是变淡了。
        if ((a && a.hidden) || (b && b.hidden)) { l.targetAlpha = 0; return; }
        l.targetAlpha = id === null ? l.baseAlpha : (l.active ? 0.8 : 0.05);
      });
      nodes.forEach(function (n) {
        if (n.hidden) { n.targetAlpha = 0; return; }
        n.active = id !== null && !!near[n.id] && n.id !== id;
        n.targetAlpha = id === null ? n.baseAlpha : (near[n.id] ? 1 : 0.14);
        // A neighbour's name is the point of highlighting it: "these notes are related" is
        // useless if the reader cannot tell which notes they are.
        //
        // 邻居的名字正是高亮它的意义：如果读者看不出这些是哪几篇，「它们相关」这句话就是空的。
        if (n.labelEl) {
          if (id === null) { n.labelEl.setAttribute('opacity', labelAlphaFor(currentTransform.k)); }
          else if (near[n.id]) { n.labelEl.setAttribute('opacity', '1'); }
          else { n.labelEl.setAttribute('opacity', '0'); }
        }
      });
      if (opts.onFocus) { opts.onFocus(id, near); }
      wake();
    }

    // labelAlphaFor is the zoom-driven caption rule, shared by applyZoom and setHover so the two
    // cannot disagree about what a node's caption should be right now.
    // labelAlphaFor 是缩放驱动的标签规则，applyZoom 与 setHover 共用，使两者不会对「此刻标签该多亮」
    // 产生分歧。
    function labelAlphaFor(k) {
      if (!k || k < 1) { return '0.000'; }
      return Math.max((k - 1) / 3.75, 0).toFixed(3);
    }

    function nodeIdFrom(ev) {
      var el = ev.target;
      if (!el || !el.closest) { return null; }
      var g = el.closest('.g-node');
      return g ? g.getAttribute('data-node-id') : null;
    }

    function onOver(ev) {
      if (TOUCH) { return; }
      var id = nodeIdFrom(ev);
      if (id) { setHover(id); }
    }
    function onOut(ev) {
      if (TOUCH) { return; }
      var to = ev.relatedTarget;
      if (to && to.closest && to.closest('.g-node')) { return; }
      setHover(null);
    }
    svg.addEventListener('pointerover', onOver, true);
    svg.addEventListener('pointerout', onOut, true);

    // ── tap to select (touch) ───────────────────────────────────────
    // A tap selects and highlights; it never navigates. The card's button is the only exit, and
    // it is 44px tall so it can be hit without aiming.
    //
    // 轻点只选中并高亮，绝不跳转。卡片上的按钮是唯一出口，它高 44px，不需要瞄准。
    function clearSelection() {
      if (selected === null) { return; }
      selected = null;
      setHover(null);
      if (opts.onSelect) { opts.onSelect(null, null); }
    }

    function selectNode(id) {
      var n = byId[id];
      if (!n) { return; }
      selected = id;
      setHover(id);
      if (opts.onSelect) { opts.onSelect(n, neighboursOf(id)); }
    }

    function neighboursOf(id) {
      var out = [];
      links.forEach(function (l) {
        if (l.source === id) { out.push(byId[l.target]); }
        else if (l.target === id) { out.push(byId[l.source]); }
      });
      return out.filter(Boolean);
    }

    svg.addEventListener('click', function (ev) {
      if (moved) { ev.preventDefault(); ev.stopPropagation(); moved = false; return; }
      var id = nodeIdFrom(ev);
      if (!id) {
        // A press on empty canvas restores the full picture. On touch that is the second way
        // back, the first being the card's own close.
        // 在空白画布上按下恢复全景。触控下这是第二条退路，第一条是卡片自己的关闭。
        clearSelection();
        return;
      }
      if (TOUCH) {
        ev.preventDefault();
        selectNode(id);
      }
    }, true);

    // Exposed so the standalone toolbar's search can centre a node and light its neighbours.
    // 暴露给独立页工具栏的搜索：居中一个节点并点亮它的邻居。
    function focusNode(id) {
      var s = simById[id];
      if (!s) { return false; }
      selected = id;
      setHover(id);
      if (opts.onSelect) { opts.onSelect(byId[id], neighboursOf(id)); }
      // Two and a half times the current scale, clamped to the behaviour's own extent. Centring
      // without zooming is useless on a 120-node graph: the node is one dot among many.
      //
      // 当前缩放的两倍半，夹在行为自身的范围内。在 120 个节点的图上只居中不缩放毫无意义：
      // 那个节点只是众多圆点之一。
      var k = Math.min(Math.max(currentTransform.k * 2.5, 1.4), 4);
      var target = zoomIdentity.translate(W / 2 - s.x * k, H / 2 - s.y * k).scale(k);
      animateTo(target);
      return true;
    }

    function animateTo(target) {
      var start = currentTransform;
      var t0 = (window.performance && performance.now) ? performance.now() : Date.now();
      var dur = STILL ? 0 : 520;
      if (dur === 0) { select(svg).call(zoomBehavior.transform, target); return; }
      var step = function (now) {
        var p = Math.min((now - t0) / dur, 1);
        var e = 1 - Math.pow(1 - p, 3);
        var k = start.k + (target.k - start.k) * e;
        var x = start.x + (target.x - start.x) * e;
        var y = start.y + (target.y - start.y) * e;
        select(svg).call(zoomBehavior.transform, zoomIdentity.translate(x, y).scale(k));
        if (p < 1) { window.requestAnimationFrame(step); }
      };
      window.requestAnimationFrame(step);
    }

    // ── physics ──────────────────────────────────────────────────────
    // charge / link distance / radial strength / collide iterations follow the reference. The one
    // addition is that a link's rest length grows with hop, so a deeper relationship settles
    // further out — the requirement this graph has and the reference does not.
    // charge / 链接距离 / 径向强度 / collide 迭代次数取自参考实现。
    // 唯一增加的是边的静止长度随 hop 增长，使关系越深落得越远——
    // 这是本图有、而参考实现没有的需求。
    var LINK_BASE = opts.linkBase || 46;
    var LINK_PER_HOP = 34;
    var simNodes = nodes.map(function (n) {
      return { id: n.id, x: n.x, y: n.y, r: n.r, node: n };
    });
    var simById = {};
    simNodes.forEach(function (s) { simById[s.id] = s; });
    var simLinks = links.map(function (l) {
      return {
        source: l.source, target: l.target,
        distance: LINK_BASE + Math.max(0, l.hop - 1) * LINK_PER_HOP,
        link: l
      };
    });

    var radius = Math.min(W, H) / 3;
    var simulation = forceSimulation(simNodes)
      .force('charge', forceManyBody().strength(-170))
      .force('center', forceCenter(W / 2, H / 2).strength(0.5))
      .force('link', forceLink(simLinks).id(function (d) { return d.id; })
        .distance(function (l) { return l.distance; }))
      .force('collide', forceCollide(function (d) { return d.r + 3; }).iterations(3))
      .force('radial', forceRadial(radius, W / 2, H / 2).strength(0.05))
      .stop();

    // The simulation always runs. It used to be pre-run to rest under prefers-reduced-motion,
    // which meant the graph appeared already settled and nothing ever moved — the exact behaviour
    // reported as "still static". The force layout is not decoration: it shows which notes belong
    // together, so removing the motion removes the feature. The reference does not check the
    // setting at all.
    //
    // 模拟始终运行。它原先在 prefers-reduced-motion 下预先跑到静止，
    // 于是图一出现就是收敛后的样子、什么都不动——正是被报告为「一直静态」的那个表现。
    // 力导向布局不是装饰：它展示哪些笔记彼此相关，去掉动效等于去掉功能。
    // 参考实现完全不检查这个设置。

    // ── paint ────────────────────────────────────────────────────────
    var SMOOTH = 0.15;
    var raf = null;
    // Declared here, above the loop that reads them: var hoisting would otherwise leave them
    // undefined until their own line runs, which is fine for a boolean but not for reasoning about
    // when the loop may first see them.
    // 声明在读取它们的循环之前：否则 var 提升会让它们在自己的那一行执行前保持 undefined，
    // 对布尔值虽无碍，但不利于判断循环第一次看到它们时是什么状态。
    var fitted = false;
    var fitInFlight = false;

    // "Is the simulation still moving?" must consider alphaTarget as well as alpha: while a node
    // is held, alphaTarget is 1 and the graph is deliberately at full energy, so testing alpha
    // alone could report quiet and let the loop skip repaints in the middle of a drag.
    //
    // 「模拟是否仍在运动」必须同时看 alphaTarget 与 alpha：节点被按住时 alphaTarget 为 1，
    // 图被刻意保持在满能量，只看 alpha 可能报告为已静默，使循环在拖动途中跳过重绘。
    function needsPaint() {      if (simulation.alphaTarget() > 0 || simulation.alpha() > simulation.alphaMin()) { return true; }
      for (var i = 0; i < nodes.length; i++) {
        if (Math.abs(nodes[i].curAlpha - nodes[i].targetAlpha) > 0.002) { return true; }
      }
      for (var j = 0; j < links.length; j++) {
        if (Math.abs(links[j].curAlpha - links[j].targetAlpha) > 0.002) { return true; }
      }
      return false;
    }

    function paint() {
      for (var i = 0; i < nodes.length; i++) {
        var n = nodes[i];
        var s = simById[n.id];
        if (!s) { continue; }
        n.curAlpha += (n.targetAlpha - n.curAlpha) * SMOOTH;
        n.body.setAttribute('transform', 'translate(' + s.x.toFixed(2) + ',' + s.y.toFixed(2) + ')');
        n.body.setAttribute('opacity', n.curAlpha.toFixed(3));
        if (n.labelEl) {
          n.labelEl.setAttribute('x', '0');
          n.labelEl.setAttribute('y', (-n.r - 4).toFixed(2));
        }
      }
      for (var j = 0; j < links.length; j++) {
        var l = links[j];
        var a = simById[l.source], b = simById[l.target];
        if (!a || !b) { continue; }
        l.curAlpha += (l.targetAlpha - l.curAlpha) * SMOOTH;
        var ux = b.x - a.x, uy = b.y - a.y;
        var d = Math.sqrt(ux * ux + uy * uy) || 1;
        var trim = Math.min(b.r, d - 1);
        l.el.setAttribute('x1', a.x.toFixed(2));
        l.el.setAttribute('y1', a.y.toFixed(2));
        l.el.setAttribute('x2', (b.x - ux / d * trim).toFixed(2));
        l.el.setAttribute('y2', (b.y - uy / d * trim).toFixed(2));
        l.el.setAttribute('stroke-opacity', l.curAlpha.toFixed(3));
      }
    }

    // The loop advances the simulation itself.
    //
    // It was created with .stop(), which disables d3's internal timer on purpose so a render loop
    // can own the timing — but the loop then only called paint(), which reads coordinates and
    // never changes them, so positions stayed at their server values forever and the graph was
    // motionless while repainting sixty times a second.
    //
    // 循环自己推进模拟。
    //
    // 模拟以 .stop() 创建，刻意关掉 d3 的内部定时器，好让渲染循环掌握时序——
    // 但循环随后只调 paint()，而它读坐标、从不改坐标，于是位置永远停在服务端给的值上，
    // 图在每秒六十次重绘的同时纹丝不动。
    function ticked() {
      if (simulation.alphaTarget() > 0 || simulation.alpha() > simulation.alphaMin()) {
        simulation.tick();
      }
      // Fit once the layout is close enough to its final shape.
      //
      // Waiting for alpha to fall all the way to alphaMin took about eight seconds in practice —
      // the loop advances the simulation one tick per frame, so the wait stretches with whatever
      // the frame rate happens to be. For those eight seconds the nodes keep drifting, and then
      // the view abruptly reframes around wherever they ended up. Fitting at a small threshold
      // instead makes the change land while the layout is already visually settled, and the
      // remaining drift is a few pixels that nobody notices.
      //
      // 在布局足够接近最终形态时就适配。
      //
      // 等 alpha 一路降到 alphaMin，实测要八秒左右——循环每帧只推进一次模拟，
      // 于是等待时长会随帧率伸缩。这八秒里节点持续漂移，然后视图突然按它们最终的位置重新取景。
      // 改成在一个很小的阈值处适配，这次变化就发生在布局视觉上已经安定时，
      // 残留的漂移只有几个像素，没人会察觉。
      if (!fitted && !fitInFlight && simulation.alpha() <= 0.02) {
        fitted = true;
        fitInFlight = true;
        animateFit();
      }
      // Nothing left to draw: stop the loop outright instead of asking for another frame.
      //
      // The unconditional reschedule at the end of this function was the graph's idle bug: a
      // settled graph — the state a reader is in for most of the time they look at it — kept
      // waking the main thread sixty times a second to paint nothing. wake() restarts the loop the
      // moment anything moves, so stopping here costs no responsiveness.
      //
      // 没有东西要画了：直接停掉循环，而不是再要一帧。
      //
      // 这个函数末尾那句无条件重排正是这张图的空转缺陷：一张已经静止的图——
      // 读者看着它的大部分时间都处于这个状态——每秒把主线程叫醒六十次，只为什么都不画。
      // 任何东西一动 wake() 就会重启循环，因此在这里停下不会损失任何响应性。
      if (needsPaint()) { paint(); raf = requestAnimationFrame(ticked); }
      else { raf = null; }
    }

    function wake() {
      if (raf) { return; }
      raf = requestAnimationFrame(ticked);
    }

    paint();
    // Give the layout a moment of real physics before it settles.
    // 让布局先跑一小段真实物理再自行收敛。
    // A one-shot alpha for the opening run, and alphaTarget only for the drag.
    //
    // Both forms were measured. A one-shot alpha decays on its own, so the opening animation
    // settles by itself — which is what should happen. alphaTarget is different: it pulls alpha
    // toward a fixed level every tick, so setting it here as well would keep the graph in motion
    // forever and it would never come to rest. The reference uses alphaTarget only for the drag
    // (graphScript.njk:318 for start, :332 for end) and lets the initial run decay naturally.
    //
    // 开场用一次性的 alpha，alphaTarget 只用于拖动。
    //
    // 两种写法都实测过。一次性 alpha 会自行衰减，开场动画自己收敛下来——这本来就该发生。
    // alphaTarget 不同：它每帧把 alpha 拉向一个固定值，所以在这里一并设置会让图永远处于运动状态、
    // 永不静止。参考实现只在拖动时用 alphaTarget（graphScript.njk:318 开始、:332 结束），
    // 初始运行则交由自然衰减。
    simulation.alpha(0.9);
    wake();

    // ── zoom ─────────────────────────────────────────────────────────
    var currentTransform = zoomIdentity;

    // applyLabelOpacity is the caption rule, in one place: the zoom decides how bright a caption
    // is when nothing is highlighted, and the highlight owns the captions while something is.
    // applyZoom and restyle both call it, so a theme switch that lands mid-hover cannot drop the
    // highlight's own rule and leave every caption at the zoom's value.
    //
    // applyLabelOpacity 是标签规则的唯一一处：没有高亮时由缩放决定标签多亮，有高亮时标签归高亮掌握。
    // applyZoom 与 restyle 都调它，因此落在悬停途中的一次主题切换不会把高亮规则丢掉、
    // 让所有标签退回缩放的值。
    function applyLabelOpacity() {
      var labelAlpha = labelAlphaFor(currentTransform.k);
      nodes.forEach(function (n) {
        if (!n.labelEl) { return; }
        if (hovered !== null) {
          var near = n.id === hovered || n.active;
          n.labelEl.setAttribute('opacity', near ? '1' : '0');
          return;
        }
        n.labelEl.setAttribute('opacity', labelAlpha);
      });
    }

    function applyZoom(t) {
      currentTransform = t;
      gLinks.setAttribute('transform', 'translate(' + t.x + ',' + t.y + ') scale(' + t.k + ')');
      gNodes.setAttribute('transform', 'translate(' + t.x + ',' + t.y + ') scale(' + t.k + ')');
      applyLabelOpacity();
    }

    // Zoom owns pan; the node drag below owns node dragging.
    //
    // These two gestures share mousedown, so something has to decide between them. The decision
    // belongs to the drag filter, not to the zoom filter: d3-zoom's filter runs first and, when it
    // returns false, d3-zoom calls stopImmediatePropagation — which also silences the drag handler
    // registered on the same element. Filtering nodes out of zoom therefore disabled both gestures
    // at once. Zoom is left with its default filter and simply never sees a node press because the
    // drag handler stops propagation on the way.
    //
    // 缩放负责平移，下面的节点拖动负责拖节点。
    //
    // 两者共用 mousedown，必须有东西在它们之间做决断。这个决断属于拖动的 filter，不属于缩放的 filter：
    // d3-zoom 的 filter 先执行，而它返回 false 时会调用 stopImmediatePropagation ——
    // 这同时会掐掉注册在同一元素上的拖动处理器。把节点从缩放里排除，等于一次禁掉了两种手势。
    // 因此让缩放沿用默认 filter；节点按下时由拖动处理器在传播途中截住，缩放根本不会看到它。
    var zoomBehavior = zoom()
      .extent([[0, 0], [W, H]])
      .scaleExtent([0.25, 4])
      .on('zoom', function (ev) { applyZoom(ev.transform); });

    select(svg).call(zoomBehavior);

    // ── drag ─────────────────────────────────────────────────────────
    // Bound to each node group, not to the svg.
    //
    // The reference binds it the same way. Bound to the container, d3-drag receives every
    // pointerdown on the surface; the filter keeps non-node drags out of the node logic, but the
    // zoom listener on the same element still sees the event and pans. Per-node binding also
    // gives each node the correct subject without a closest() lookup.
    //
    // 绑定在每个节点组上，而不是 svg。
    //
    // 参考实现也是这么绑的。绑在容器上时，d3-drag 会收到整个平面上的每一次 pointerdown；
    // filter 虽能把非节点的拖动挡在节点逻辑之外，但同一元素上的 zoom 监听器仍然会收到事件并平移。
    // 逐节点绑定还让每个节点自带正确的 subject，无需 closest() 查找。
    var dragStartTime = 0, dragStartPos = null, moved = false;
    // Pointer samples for the last fraction of a second, used only to carry a flick past the
    // release. A window rather than a smoothed instantaneous velocity — see the note in the drag
    // handler for why the smoothed version measured zero.
    // 最近一小段时间的指针采样，仅用于把「甩」延续到松手之后。
    // 用窗口而不是平滑后的瞬时速度——平滑版本为什么测出零速，见 drag 处理里的说明。
    var velSamples = [];
    // The subject captured at dragstart.
    //
    // end cannot rely on ev.subject. Measured: the bound d3-drag build hands back a null subject on
    // end for this binding, so the handler returned at its first line every time — the whole
    // release path (the flick carry, and even clearing alphaTarget) never ran. That is why a flick
    // stopped dead and the graph kept re-balancing for a second afterwards.
    //
    // 在拖拽开始时捕获的 subject。
    //
    // end 不能依赖 ev.subject。实测：这个版本 d3-drag 在这个绑定上于 end 阶段回传 null subject，
    // 于是处理函数每次都在第一行返回——整条松手路径（甩动的滑行，甚至 alphaTarget 的复位）
    // 从未执行过。这正是甩动戛然而止、而图随后还会重新平衡一秒的原因。
    var dragSubject = null;

    var dragBehavior = drag()
      .container(function () { return svg; })
      .subject(function (ev) {
        // Resolve the node from the bound element, not from the event.
        //
        // d3 passes the native mousedown to subject, so the obvious implementation reads
        // ev.target.closest('.g-node') — and that is what this used to do. It never worked. The
        // bundled d3 build hands subject an internal object whose type is literally "beforestart",
        // with no target, no view and no path: measured, the event subject received was
        //   {type: "beforestart", tag: undefined, hasClosest: false, hasView: false}
        // so closest() was a no-op and subject returned null every time. d3 treats a null subject
        // as "this element is not draggable" and dispatches no start at all, which is why dragging a
        // node did nothing and only the force simulation was ever seen moving.
        //
        // The bound element is where d3 stores the node, so reading the id from it is both
        // correct and independent of what the event carries.
        //
        // 从 this 解析节点，而不是从事件。
        //
        // d3 会把原生 mousedown 传给 subject，于是最自然的写法就是读 ev.target.closest('.g-node')
        // —— 这里原本正是这么写的，而它从未生效过。随包发布的 d3 构建传给 subject 的是一个内部
        // 对象，其 type 字面上就是 "beforestart"，没有 target、没有 view、没有 path：
        // 实测 subject 收到的事件对象为
        //   {type: "beforestart", tag: undefined, hasClosest: false, hasView: false}
        // 于是 closest() 形同虚设，subject 每次都返回 null。d3 把 null subject 理解为
        // 「这个元素不可拖」，连 start 都不派发——这就是拖动节点毫无反应、
        // 只有力模拟自己在动的原因。
        //
        // this 是行为绑定的那个元素（d3 用绑定节点调用 subject），
        // 从它读 id 既正确，也不依赖事件携带了什么。
        var self = this;
        var id = self && self.getAttribute ? self.getAttribute('data-node-id') : null;
        if (!id) {
          // Fallback for any build that does hand back a real event.
          // 兜底：某些构建确实会回传真实事件。
          var t = ev && ev.target;
          var g = t && t.closest ? t.closest('.g-node') : null;
          id = g ? g.getAttribute('data-node-id') : null;
        }
        var s = id ? simById[id] : null;
        if (!s) { return null; }
        return {
          x: s.x * currentTransform.k + currentTransform.x,
          y: s.y * currentTransform.k + currentTransform.y,
          sim: s, node: s.node
        };
      })
        .on('start', function (ev) {
          dragSubject = ev.subject;
          if (!ev.subject) { return; }
          // Keep the press from also reaching the zoom behaviour on the svg.
          //
          // d3-drag stops immediate propagation, which suppresses other listeners on the same
          // element — but it does not stop bubbling, so the svg's zoom/mousedown still fires and
          // pans while a node is being dragged. That is the "it just slides around" behaviour.
          // Stopping propagation here, on the node, is what separates the two gestures.
          //
          // 阻止这次按下继续传到 svg 上的缩放行为。
          //
          // d3-drag 会 stopImmediatePropagation，它压掉同一元素上的其他监听器，
          // 但不阻止冒泡 —— 于是 svg 的 zoom/mousedown 照样触发，拖节点时整张图跟着平移。
          // 这就是"图在滑动"的观感。在节点这一层截住传播，两种手势才分得开。
          if (ev.sourceEvent && ev.sourceEvent.stopPropagation) { ev.sourceEvent.stopPropagation(); }
          ev.subject.sim.fx = ev.subject.sim.x;
          ev.subject.sim.fy = ev.subject.sim.y;
          dragStartTime = Date.now();
          dragStartPos = { x: ev.x, y: ev.y };
          moved = false;
          velSamples.length = 0;
          velSamples.push({ t: dragStartTime, x: ev.x, y: ev.y });
          // Hold the simulation at full energy for the whole drag, as the reference does.
          // A one-shot alpha() here decayed away mid-drag, after which the rest of the graph
          // stopped responding to the node being moved.
          //
          // 在整段拖动期间把模拟保持在满能量，与参考实现一致。
          // 这里用一次性的 alpha() 会在拖动途中衰减掉，此后图的其余部分不再对被拖动的节点做出反应。
          simulation.alphaTarget(1);
          wake();
        })
        .on('drag', function (ev) {
          if (!ev.subject) { return; }          ev.subject.sim.fx = (ev.x - currentTransform.x) / currentTransform.k;
          ev.subject.sim.fy = (ev.y - currentTransform.y) / currentTransform.k;
          // Keep the last ~140ms of pointer positions so a flick can be carried into the release.
          //
          // This replaced a smoothed instantaneous velocity, and the replacement is the fix for a
          // real defect rather than a preference. That version read
          //     vel = vel * 0.4 + ((x - lastX) / dt) * 0.6
          // which treats every drag event as an equal vote. Dragging emits a stream of events and
          // the tail of that stream is often several at the same position — the pointer is held
          // still for the last few frames before release, or the browser coalesces moves into one.
          // Each of those votes multiplies the running value by 0.4, so ten stationary events leave
          // 0.4^10 ≈ 1e-4 of the original speed. Measured: the release velocity came out at
          // 0.0012px/ms and the glide advanced 0.02px per frame — invisible, which is exactly what
          // "the flick does nothing" looks like.
          //
          // A window has no such memory. It asks one question — where was the pointer 140ms ago
          // versus now — so a stream of identical samples contributes zero displacement instead of
          // voting away the motion that came before it. It also makes holding still before release
          // mean what it should: no displacement in the window, no glide.
          //
          // 保留最近约 140ms 的指针位置，使「甩」能延续到松手之后。
          //
          // 这里替换掉了平滑后的瞬时速度，而这次替换修的是一个真实缺陷，不是口味问题。旧写法是
          //     vel = vel * 0.4 + ((x - lastX) / dt) * 0.6
          // 它把每一个拖拽事件当成等值的一票。拖动会发出一串事件，而这串事件的尾部常常是几个
          // 位置相同的事件——指针在松手前几帧本来就停着，或者浏览器把多次移动合并成一次。
          // 每一票都把累计值乘 0.4，于是十个静止事件之后只剩原来的 0.4^10 ≈ 1e-4。
          // 实测：松手速度算成 0.0012px/ms，滑行每帧推进 0.02px —— 看不见，
          // 而「甩了一下什么也没发生」看起来正是这样。
          //
          // 窗口没有这种记忆。它只问一件事——140ms 前指针在哪、现在在哪——所以一串相同的采样
          // 贡献的是零位移，而不是把之前的运动投票抹平。它同时让「松手前停住」有了应有的含义：
          // 窗口里没有位移，就没有滑行。
          var now = Date.now();
          var s = velSamples[velSamples.length - 1];
          if (!s || now > s.t || s.x !== ev.x || s.y !== ev.y) {
            velSamples.push({ t: now, x: ev.x, y: ev.y });
          }
          while (velSamples.length > 2 && now - velSamples[0].t > 140) { velSamples.shift(); }
          moved = true;
        })
        .on('end', function (ev) {
          // ev.subject first, the captured one as fallback — see dragSubject above for why.
          // 优先用 ev.subject，取不到时用捕获的那个——原因见上面的 dragSubject。
          var subject = ev.subject || dragSubject;
          dragSubject = null;
          if (!subject) { return; }
          var sim = subject.sim;
          var k = currentTransform.k || 1;

          // Hand the flick to the node before releasing it.
          //
          // With fx/fy cleared outright, a flick stops dead: the node is let go at zero velocity
          // and the layout simply re-balances around where it happened to be. Continuity of motion
          // is what makes a drag read as physical rather than as teleporting a dot.
          //
          // 松手前把甩的动量交给节点。
          //
          // 直接清掉 fx/fy 时，一次甩动会戛然而止：节点以零速度被放开，布局只是在它恰好停下的
          // 位置重新平衡。运动的连续性才让拖动读起来像物理动作，而不是把一个小圆点瞬移过去。
          //
          // This carried a bug that made the whole branch a no-op. The step used to be
          //     sim.fx = sim.x + v * (carry / 1000) * 0.35
          // where v is in units per millisecond. (carry/1000)*0.35 is a constant ~0.119, so each
          // frame advanced the node by about an eighth of a unit and the total glide came to well
          // under a pixel — measured 0.7px over 400ms with the node then jumping 37px because the
          // force simulation, not the flick, had pulled it. A velocity has to be multiplied by the
          // frame's duration to become a displacement; there is no way to express that with a fixed
          // coefficient.
          //
          // 这段曾经有个让整条分支形同虚设的 bug：步长写成
          //     sim.fx = sim.x + v * (carry / 1000) * 0.35
          // 而 v 的单位是「模拟单位每毫秒」。(carry/1000)*0.35 是个常量约 0.119，于是每帧只推进
          // 约八分之一个单位，整段滑行不到一个像素 —— 实测 400ms 只挪了 0.7px，随后跳了 37px，
          // 那是力模型在拉它，不是甩动。速度必须乘以这一帧的时长才成为位移，这件事没法用一个
          // 固定系数表达。
          // Release velocity from the two ends of the window: displacement over elapsed time.
          // A window shorter than one frame cannot describe a direction, so it contributes none —
          // that is the case of a press-and-release with no movement, which must not glide.
          //
          // 松手速度取窗口两端的位移除以时间。不足一帧的窗口描述不了方向，因此不贡献速度——
          // 那正是「按一下没动就松开」的情形，它不该滑行。
          var vX = 0, vY = 0;
          if (velSamples.length >= 2) {
            var first = velSamples[0], last = velSamples[velSamples.length - 1];
            var winMs = last.t - first.t;
            if (winMs >= 24) {
              vX = (last.x - first.x) / winMs / k;
              vY = (last.y - first.y) / winMs / k;
            }
          }
          velSamples.length = 0;

          // Cap the flick. A hard throw across the card would otherwise sling the node far outside
          // a 360px-wide canvas, and the reader would read the empty frame as the graph breaking.
          // 给甩动设上限。一次用力的横甩会把节点抛出这块 360px 宽的画布，而读者看到空框只会
          // 以为图坏了。
          var MAX_SPEED = 2.4;   // 模拟单位 / 毫秒 // sim units per ms
          var speed = Math.sqrt(vX * vX + vY * vY);
          if (speed > MAX_SPEED) {
            var scale = MAX_SPEED / speed;
            vX *= scale; vY *= scale; speed = MAX_SPEED;
          }

          // Exponential, not linear, decay. A flicked object does not brake evenly to zero — it
          // sheds most of its speed early and then trails off, and linear decay reads as a robot
          // arm retracting. tau is the time constant: after 90ms about a third of the speed is
          // left, which puts a normal flick's glide at roughly 80–130px.
          //
          // 指数衰减而不是线性。被甩出去的东西不会匀速刹车到零 —— 它前期掉速快、尾巴拖得长，
          // 而线性衰减读起来像一条机械臂在收回。tau 是时间常数：90ms 后还剩约三分之一速度，
          // 一次普通的甩动大约滑行 80–130px。
          var TAU = 90;          // ms
          var MIN_SPEED = 0.03;  // 低于它就没有甩动，直接放开 // below this there was no flick
          var carryMs = STILL ? 0 : 700;

          if (carryMs > 0 && speed > MIN_SPEED) {
            // Pin the node to the pointer's last position for the first frame, then advance it.
            // 第一帧先把节点固定在指针的最后位置，之后开始推进。
            sim.fx = (ev.x - currentTransform.x) / k;
            sim.fy = (ev.y - currentTransform.y) / k;
            simulation.alphaTarget(0.35);
            wake();

            var t0 = Date.now(), lastT = t0;
            var carryTick = function () {
              var now = Date.now();
              if (now - t0 >= carryMs || Math.sqrt(vX * vX + vY * vY) < MIN_SPEED) {
                sim.fx = null; sim.fy = null;
                simulation.alphaTarget(0);
                return;
              }
              // Clamp the frame: returning to a background tab hands us a dt of seconds, and
              // multiplying by that would teleport the node in one step.
              // 夹住帧长：从后台标签页切回来时 dt 是秒级的，乘上去等于一步把节点瞬移出去。
              var dt = now - lastT;
              if (dt > 48) { dt = 48; }
              lastT = now;
              var decay = Math.exp(-dt / TAU);
              vX *= decay; vY *= decay;
              sim.fx = sim.x + vX * dt;
              sim.fy = sim.y + vY * dt;
              wake();
              window.requestAnimationFrame(carryTick);
            };
            window.requestAnimationFrame(carryTick);
          } else {
            sim.fx = null; sim.fy = null;
            simulation.alphaTarget(0);
          }
          var dt = Date.now() - dragStartTime;
          var dx = ev.x - dragStartPos.x, dy = ev.y - dragStartPos.y;
          // A press-and-release on a node navigates on a pointer device. On touch it must not:
          // the tap is how a reader selects, and the only exit is the card's own button. This
          // branch is the second half of the "tapping a dot jumps away" defect — the anchor was
          // the first half, and guarding only one of them would still navigate.
          //
          // 指针设备上「按一下节点就松开」会跳转。触控下不行：轻点就是选中的方式，唯一出口是卡片
          // 自己的按钮。这条分支是「点一下就跳走」缺陷的后一半——anchor 是前一半，只堵一处仍然会跳。
          if (!TOUCH && dt < 500 && Math.sqrt(dx * dx + dy * dy) < 5 && subject.node.url) {
            window.location = subject.node.url;
          }
        });

    // One binding per node. See the note above on why this is not a container binding.
    // 逐节点各绑一次。为何不是容器绑定，见上。
    nodes.forEach(function (n) { select(n.body).call(dragBehavior); });

    // ── zoom to fit ──────────────────────────────────────────────────
    function fitTarget() {
      var minX = Infinity, maxX = -Infinity, minY = Infinity, maxY = -Infinity;
      simNodes.forEach(function (s) {
        if (s.x == null) { return; }
        minX = Math.min(minX, s.x); maxX = Math.max(maxX, s.x);
        minY = Math.min(minY, s.y); maxY = Math.max(maxY, s.y);
      });
      if (minX === Infinity) { return null; }
      var pad = opts.fitPad || 56;
      var gw = (maxX - minX) + pad * 2, gh = (maxY - minY) + pad * 2;
      var k = Math.min(W / gw, H / gh, 2);
      var cx = (minX + maxX) / 2, cy = (minY + maxY) / 2;
      return zoomIdentity.translate(W / 2 - cx * k, H / 2 - cy * k).scale(k);
    }

    // Fit by interpolating the transform frame by frame, not by assigning it once.
    //
    // Assigning it once is what produced the reported jump: zoomBehavior.transform applies the new
    // scale immediately, so the graph snapped to a different size with no motion at all, and the
    // snap arrived a fixed 3.2s after the graph appeared — unrelated to when the layout actually
    // settled. Both halves were wrong. The target is now taken once the simulation has come to
    // rest, and it is approached over ~600ms so the change reads as the view settling rather than
    // as a glitch.
    //
    // Driving it through zoomBehavior.transform every frame (rather than writing the transform
    // straight onto the groups) keeps d3-zoom's internal state in step, so a reader who scrolls
    // immediately afterwards continues from where the fit left off instead of from the stale
    // pre-fit scale.
    //
    // 逐帧插值完成适配，而不是一次性赋值。
    //
    // 一次性赋值正是被报告的那次跳变：zoomBehavior.transform 立刻套用新缩放，
    // 图毫无过渡地换了个大小；而且它固定在图出现后 3.2 秒到达，与布局真正收敛的时刻无关。
    // 两头都不对。现在目标值在模拟静止后才取，并用约 600ms 逼近，
    // 于是这次变化读起来是视图安定下来，而不是一次故障。
    //
    // 每帧经由 zoomBehavior.transform 驱动（而不是直接把 transform 写到分组上），
    // 是为了让 d3-zoom 的内部状态同步；这样读者紧接着滚动时，会从适配结束的位置继续，
    // 而不是从一个过期的适配前缩放继续。
    function animateFit() {
      var target = fitTarget();
      if (!target) { fitInFlight = false; return; }
      var start = currentTransform;
      var t0 = (window.performance && performance.now) ? performance.now() : Date.now();
      var dur = STILL ? 0 : 600;
      if (dur === 0) {
        select(svg).call(zoomBehavior.transform, target);
        fitInFlight = false;
        return;
      }
      var step = function (now) {
        var p = Math.min((now - t0) / dur, 1);
        var e = 1 - Math.pow(1 - p, 3);   // easeOutCubic // 三次缓出
        var k = start.k + (target.k - start.k) * e;
        var x = start.x + (target.x - start.x) * e;
        var y = start.y + (target.y - start.y) * e;
        select(svg).call(zoomBehavior.transform, zoomIdentity.translate(x, y).scale(k));
        if (p < 1) { window.requestAnimationFrame(step); }
        else { fitInFlight = false; }
      };
      window.requestAnimationFrame(step);
    }

    // Public: the fullscreen mount refits on resize.
    function fitNow() { animateFit(); }

    // ── section filter ──────────────────────────────────────────────
    // Hiding a column is a view operation, not a data one: the simulation keeps every node so
    // that re-enabling a column does not reshuffle the layout under the reader's hands.
    //
    // 隐藏一个栏目是视图操作而不是数据操作：模拟保留全部节点，因此重新启用一个栏目不会在读者手下
    // 把布局重新洗一遍。
    function setFilter(keep) {
      var any = false;
      if (keep) { for (var k in keep) { if (keep[k]) { any = true; break; } } }
      nodes.forEach(function (n) {
        n.hidden = !!keep && any && !keep[n.sectionIdx];
        var s = simById[n.id];
        if (s) { s.hidden = n.hidden; }
        n.targetAlpha = n.hidden ? 0 : n.baseAlpha;
        if (n.body) { n.body.style.pointerEvents = n.hidden ? 'none' : ''; }
      });
      links.forEach(function (l) {
        var a = byId[l.source], b = byId[l.target];
        l.targetAlpha = (a && a.hidden) || (b && b.hidden) ? 0 : l.baseAlpha;
      });
      // Re-apply the highlight on top of the new visibility: the two are independent views of the
      // same picture, and leaving a stale highlight would draw a neighbour at full opacity inside
      // a column the reader just switched off.
      //
      // 在新的可见性之上重新应用高亮：两者是同一张图的两个独立视图，留着旧高亮会在读者刚关掉的栏目里
      // 把一个邻居画成完全不透明。
      if (hovered !== null) { setHover(hovered); }
      wake();
      return nodes.filter(function (n) { return !n.hidden; }).length;
    }

    // restyle repaints every colour the script itself computed, and re-asserts the two that are
    // live references. The dots and the edges are var() references, so the browser has already
    // repainted those on a theme flip; what is left is the caption opacity, which is a value only
    // the script knows (it depends on the current zoom and highlight). Re-assigning the references
    // here is the repair pass for a mount built while a token was missing and had to fall back to a
    // literal — the one case where the browser has nothing to re-resolve.
    //
    // restyle 重画脚本自己算出来的每一处颜色，并把两个活引用再声明一次。圆点与连线是 var() 引用，
    // 主题翻转时浏览器已经重画过它们；剩下的是标签不透明度——只有脚本知道的值（取决于当前缩放与高亮）。
    // 在这里再赋一次引用，是给「挂载时令牌缺失、只能退回字面值」的那种挂载做修复遍——
    // 那是浏览器唯一没有东西可重新解析的情况。
    function restyle() {
      // currentColor inside the SVG follows the page's ink: the <title> fallback, and any later
      // marker that inherits rather than declares a colour, would otherwise keep the mount-time one.
      //
      // SVG 内部的 currentColor 跟随页面的墨色：<title> 的兜底、以及日后任何继承而不声明颜色的标记，
      // 否则会停在挂载时的那一个。
      svg.style.color = THEME.foreground;
      links.forEach(function (l) {
        if (l.el) { l.el.style.stroke = edgeStroke(l.active); }
      });
      // The dots' fill is assigned again, not because it is stale — var() already repainted it —
      // but because this is the pass that repairs a mount whose token was missing when it was
      // built and had to fall back to a literal.
      //
      // 圆点的 fill 再赋一次，不是因为它是旧色——var() 已经重画过——而是因为这一遍负责修复
      // 挂载时令牌缺失、只能退回字面值的挂载。
      nodes.forEach(function (n) {
        if (n.dot) { n.dot.style.fill = sectionFill(n.sectionIdx); }
      });
      applyLabelOpacity();
    }

    var api = {
      // Exposed so the shell can drive the depth slider without rebuilding the container.
      // 暴露给外壳，使深度滑块无需重建容器即可驱动它。
      destroy: function () {
        if (raf) { cancelAnimationFrame(raf); raf = null; }
        simulation.stop();
        select(svg).on('.zoom', null).on('.drag', null);
        while (host.firstChild) { host.removeChild(host.firstChild); }
        // Leave the registry. A destroyed mount that stayed in it would be restyled forever, and
        // the simulation it holds would never be collectable.
        //
        // 退出登记表。留在里面的已销毁挂载会被永远重画，而它持有的模拟也永远无法回收。
        for (var i = mounts.length - 1; i >= 0; i--) {
          if (mounts[i] === api) { mounts.splice(i, 1); }
        }
      },
      refit: fitNow,
      focusNode: focusNode,
      setFilter: setFilter,
      clearSelection: clearSelection,
      restyle: restyle,
      // nodes is exposed for the toolbar's search index: it needs labels, and rebuilding that
      // list from the JSON would duplicate the id mapping.
      // nodes 暴露给工具栏的搜索索引：它需要标签，而从 JSON 重建那份列表等于把 id 映射再写一遍。
      nodes: nodes
    };
    mounts.push(api);
    // One pass at mount, so a graph built while the page is already dark starts in step instead of
    // waiting for the next theme change to happen to it.
    // 挂载时跑一遍，使一张在深色页面上建起来的图从一开始就是对的，而不是等下一次主题切换轮到它。
    restyle();
    return api;
  }

  // project maps the server's coordinates into a container of W x H, so the first frame is already
  // sensible and matches the no-JavaScript picture. Shared by both renderers: the two must start
  // from the same place or the phone and the desktop would open on two different pictures.
  //
  // project 把服务端坐标投影到 W x H 的容器里，使第一帧就已合理、且与无 JavaScript 的图一致。
  // 两个渲染器共用它：起点不一致，手机与电脑就会打开在同一张图的两个不同位置上。
  function project(data, W, H) {
    var sc = 1;
    if (data.w > 0 && data.h > 0) { sc = Math.min(W / data.w, H / data.h); }
    return { sc: sc, ox: (W - data.w * sc) / 2, oy: (H - data.h * sc) / 2 };
  }

  // hubRadius: a note many others point at is a concept worth seeing first, so radius grows with
  // in-degree on a log scale and is clamped. log2 rather than linear because the distribution is
  // long-tailed — a linear map would turn the top three notes into balloons.
  //
  // hubRadius：被很多笔记指向的概念值得先被看到，因此半径按入链数对数增长并夹取上限。
  // 用 log2 而不是线性，因为分布是长尾的——线性映射会把前三名吹成气球。
  function hubRadius(n) {
    var base = n.r || 7;
    var r = base + 2.6 * Math.log2(1 + (n.inDegree || 0));
    if (r < base) { r = base; }
    var cap = base * 2.4;
    if (r > cap) { r = cap; }
    return r;
  }

  // ── canvas mount (touch) ──────────────────────────────────────────
  // The same graph, drawn with 2D canvas instead of SVG on a touch device.
  //
  // Why a second renderer at all: a 120-node SVG puts one <g>, two <circle> and a <text> per node
  // into the DOM, and every frame rewrites attributes on all of them. On a phone that is the
  // difference between a graph that follows the finger and one that lags behind it. The desktop
  // keeps SVG: there the DOM cost is invisible and d3-zoom / d3-drag already work well.
  //
  // What is deliberately identical: the physics constants, the one-hop highlight, the alpha
  // hierarchy, the zoom-driven captions, and the public API — so the dock, the article card, the
  // fullscreen layer and the standalone page call one function and cannot drift apart.
  //
  // 同一张图，在触控设备上改用 2D canvas 绘制。
  //
  // 为什么要有第二个渲染器：120 个节点的 SVG 会往 DOM 里放每节点一个 <g>、两个 <circle> 和一个
  // <text>，而每一帧都要重写它们全部属性。在手机上，这就是「图跟着手指走」与「图拖在后面」的区别。
  // 桌面继续用 SVG：那里的 DOM 开销看不见，而 d3-zoom / d3-drag 本来就好用。
  //
  // 刻意保持一致的部分：物理常数、一跳高亮、透明度层级、随缩放渐显的标签，以及对外接口——
  // 于是停靠区、文章卡片、全屏浮层与独立页调的是同一个函数，不可能各自漂移。
  function mountCanvas(host, data, opts, W, H) {
    opts = opts || {};
    // The reset button is positioned against this box, so it has to be a containing block.
    // 复位按钮相对这个盒子定位，因此它必须是包含块。
    if (!host.style.position) { host.style.position = 'relative'; }
    while (host.firstChild) { host.removeChild(host.firstChild); }

    var cv = document.createElement('canvas');
    cv.className = 'graph-canvas';
    cv.setAttribute('role', 'img');
    cv.setAttribute('aria-label', '知识图谱');
    // Inline, not left to the stylesheet: this element is also mounted on the standalone page and
    // inside the fullscreen layer, and the stylesheet belongs to another workstream.
    //
    // 强制内联而不是交给样式表：这个元素也会挂在独立页与全屏浮层里，而样式表属于另一条工作线。
    cv.style.touchAction = 'none';
    cv.style.userSelect = 'none';
    cv.style.webkitUserSelect = 'none';
    host.appendChild(cv);

    var ctx = cv.getContext ? cv.getContext('2d') : null;
    if (!ctx) { return null; }

    // The one permanent control on the canvas. A gesture can pan the picture off the screen and a
    // pinch can leave it at 4.5x on an empty corner; without this button there is no way back.
    //
    // 画布上唯一的常驻控件。手势能把图平移出屏幕，捏合也能把它留在 4.5 倍的空白角落；
    // 没有这枚按钮就没有回来的路。
    var resetBtn = document.createElement('button');
    resetBtn.type = 'button';
    resetBtn.className = 'graph-reset';
    resetBtn.setAttribute('aria-label', '复位图谱视角');
    resetBtn.setAttribute('title', '复位视角');
    resetBtn.innerHTML = '<svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M8 2.6a5.4 5.4 0 1 0 5.32 6.3h-1.6A3.8 3.8 0 1 1 8 4.2c.9 0 1.72.31 2.37.83L8.8 6.6h4.6V2l-1.53 1.53A5.37 5.37 0 0 0 8 2.6Z"/></svg>';
    host.appendChild(resetBtn);

    var pj = project(data, W, H);
    var nodes = data.nodes.map(function (n) {
      return {
        id: n.id, label: n.label, url: n.url || '', r: hubRadius(n),
        hop: n.hop || 0, focus: !!n.focus,
        section: n.section || '', sectionIdx: (n.sectionIdx == null ? -1 : n.sectionIdx),
        inDegree: n.inDegree || 0, outDegree: n.outDegree || 0,
        hidden: false,
        x: (n.x || 0) * pj.sc + pj.ox, y: (n.y || 0) * pj.sc + pj.oy,
        baseAlpha: 1, targetAlpha: 1, curAlpha: 1, active: false
      };
    });
    var byId = {};
    nodes.forEach(function (n) { byId[n.id] = n; });

    var links = data.edges.map(function (e) {
      return {
        source: e.source, target: e.target, dir: e.dir || '', hop: e.hop || 1,
        baseAlpha: 0.4, targetAlpha: 0.4, curAlpha: 0.4, active: false
      };
    }).filter(function (l) { return byId[l.source] && byId[l.target]; });

    var LINK_BASE = opts.linkBase || 46;
    var LINK_PER_HOP = 34;
    var simNodes = nodes.map(function (n) {
      return { id: n.id, x: n.x, y: n.y, r: n.r, node: n };
    });
    var simById = {};
    simNodes.forEach(function (s) { simById[s.id] = s; });
    var simLinks = links.map(function (l) {
      return {
        source: l.source, target: l.target,
        distance: LINK_BASE + Math.max(0, l.hop - 1) * LINK_PER_HOP,
        link: l
      };
    });

    var radius = Math.min(W, H) / 3;
    var simulation = forceSimulation(simNodes)
      .force('charge', forceManyBody().strength(-170))
      .force('center', forceCenter(W / 2, H / 2).strength(0.5))
      .force('link', forceLink(simLinks).id(function (d) { return d.id; })
        .distance(function (l) { return l.distance; }))
      .force('collide', forceCollide(function (d) { return d.r + 3; }).iterations(3))
      .force('radial', forceRadial(radius, W / 2, H / 2).strength(0.05))
      .stop();

    // Pre-warm the layout before the first frame.
    //
    // On a phone the per-frame loop is the expensive part: left to decay on its own, alpha takes
    // about eight seconds to reach alphaMin, and for those eight seconds the CPU is busy and the
    // picture is still drifting. Eighty synchronous ticks settle the shape in a few milliseconds of
    // blocking time, and the small alpha left afterwards is what the reader sees as a short, calm
    // settle instead of a long shiver.
    //
    // 第一帧之前先把布局预热。
    //
    // 手机上贵的是逐帧循环：让 alpha 自己衰减要八秒才到 alphaMin，这八秒里 CPU 一直忙、画面还在漂。
    // 八十次同步 tick 只用几毫秒的阻塞时间就把形状定下来，剩下的那点 alpha 在读者眼里是一段短而
    // 安静的落定，而不是长时间的抖动。
    for (var wi = 0; wi < 80; wi++) { simulation.tick(); }
    simulation.alpha(0.35);

    // view is the canvas's own zoom/pan state: { k, x, y } maps graph units to CSS pixels, exactly
    // like the SVG's transform="translate(x,y) scale(k)".
    //
    // view 是 canvas 自己的缩放/平移状态：{ k, x, y } 把图坐标映射到 CSS 像素，
    // 与 SVG 的 transform="translate(x,y) scale(k)" 完全等价。
    var view = { k: 1, x: 0, y: 0 };
    var VW = W, VH = H;
    // HiDPI: the backing store is dpr times the CSS box, and every draw is expressed in CSS pixels.
    // Capped at 2 — a 3x phone spends nine times the fill rate for a difference nobody can see.
    //
    // HiDPI：后备缓冲是 CSS 盒子的 dpr 倍，而每次绘制都以 CSS 像素为单位表达。
    // 上限取 2——3 倍的手机要付九倍的填充率，换来的差别没人看得见。
    var dpr = Math.min(window.devicePixelRatio || 1, 2);

    function resize() {
      VW = host.clientWidth || W;
      VH = host.clientHeight || H;
      cv.width = Math.max(1, Math.round(VW * dpr));
      cv.height = Math.max(1, Math.round(VH * dpr));
    }
    resize();

    // Colours come from THEME, never from a var() string: a canvas fillStyle cannot resolve
    // 'var(--card)', it silently keeps the previous colour. readTheme() has already turned every
    // token into a real rgb() value through the probe, and restyle() repaints after a theme flip.
    //
    // 颜色一律取自 THEME，绝不传 var() 字符串：canvas 的 fillStyle 解析不了 'var(--card)'，
    // 它会静默保留上一个颜色。readTheme() 已经通过探针把每个令牌变成真实的 rgb() 值，
    // 而 restyle() 在主题翻转之后重画一帧。
    function sectionColor(idx) {
      if (idx == null || idx < 0 || idx >= THEME.sections.length) { return THEME.other; }
      return THEME.sections[idx];
    }

    var TAU = Math.PI * 2;
    var SMOOTH = 0.15;

    function clock() {
      return (window.performance && performance.now) ? performance.now() : Date.now();
    }

    // labelAlphaFor is the zoom-driven caption rule. Below 1.1x every caption is off: at 1x the
    // graph is a picture of the whole vault and 120 captions on top of it is a wall of text.
    //
    // labelAlphaFor 是缩放驱动的标签规则。1.1 倍以下一律不画：1 倍时这张图是整个仓库的缩略，
    // 在上面叠 120 条标签就是一面字墙。
    function labelAlphaFor(k) {
      if (!k || k < 1.1) { return 0; }
      return Math.min(Math.max((k - 1.1) / 2.4, 0), 1);
    }

    var hovered = null;
    var selected = null;

    function neighboursOf(id) {
      var out = [];
      links.forEach(function (l) {
        if (l.source === id) { out.push(byId[l.target]); }
        else if (l.target === id) { out.push(byId[l.source]); }
      });
      return out.filter(Boolean);
    }

    // applyHighlight is the one-hop rule, and it is the only thing that ever changes an alpha:
    // the selected note and its neighbours stay at full strength, everything else recedes to 14%.
    //
    // applyHighlight 是一跳规则，也是唯一会改动透明度的地方：
    // 选中的笔记与它的邻居保持全强度，其余退到 14%。
    function applyHighlight(id) {
      hovered = id;
      var near = {};
      if (id !== null) {
        near[id] = true;
        links.forEach(function (l) {
          if (l.source === id || l.target === id) { near[l.source] = true; near[l.target] = true; }
        });
      }
      links.forEach(function (l) {
        l.active = id !== null && (l.source === id || l.target === id);
        var a = byId[l.source], b = byId[l.target];
        // A filtered-out column stays out, even while something else is highlighted: letting a
        // hidden node reappear at 5% would make the filter look like it only dims.
        //
        // 被筛掉的栏目在高亮别的节点时仍然不在场：让隐藏节点以 5% 重新出现，会让筛选看起来只是变淡。
        if ((a && a.hidden) || (b && b.hidden)) { l.targetAlpha = 0; return; }
        l.targetAlpha = id === null ? l.baseAlpha : (l.active ? 0.8 : 0.05);
      });
      nodes.forEach(function (n) {
        if (n.hidden) { n.targetAlpha = 0; return; }
        n.active = id !== null && !!near[n.id] && n.id !== id;
        n.targetAlpha = id === null ? n.baseAlpha : (near[n.id] ? 1 : 0.14);
      });
      if (opts.onFocus) { opts.onFocus(id, near); }
      wake();
    }

    function selectNode(id) {
      var n = byId[id];
      if (!n) { return; }
      selected = id;
      applyHighlight(id);
      if (opts.onSelect) { opts.onSelect(n, neighboursOf(id)); }
    }

    function clearSelection() {
      if (selected === null && hovered === null) { return; }
      selected = null;
      applyHighlight(null);
      if (opts.onSelect) { opts.onSelect(null, null); }
    }

    // ── paint ────────────────────────────────────────────────────────
    // One pass, back to front: links, dots, captions. Nothing is cached between frames — a canvas
    // frame is cheap precisely because it is thrown away — and every colour is read from THEME at
    // the moment it is used, which is what makes a theme flip land in the next frame.
    //
    // 一遍，从后往前：连线、圆点、标签。帧与帧之间不缓存任何东西——canvas 的一帧之所以便宜，
    // 正因为它用完就丢——而每个颜色都在用到的那一刻从 THEME 读取，这正是主题翻转能落在下一帧的原因。
    function paint() {
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, VW, VH);
      ctx.save();
      ctx.translate(view.x, view.y);
      ctx.scale(view.k, view.k);

      for (var j = 0; j < links.length; j++) {
        var l = links[j];
        var a = simById[l.source], b = simById[l.target];
        if (!a || !b) { continue; }
        l.curAlpha += (l.targetAlpha - l.curAlpha) * SMOOTH;
        if (l.curAlpha < 0.012) { continue; }
        var ux = b.x - a.x, uy = b.y - a.y;
        var d = Math.sqrt(ux * ux + uy * uy) || 1;
        var trim = Math.min(b.r, d - 1);
        ctx.globalAlpha = l.curAlpha;
        ctx.strokeStyle = l.active ? THEME.accent : THEME.edge;
        // Line width is divided by the zoom so a link stays one pixel wide at every scale, the way
        // a 1px SVG stroke does.
        //
        // 线宽除以缩放，使连线在任何比例下都是一像素宽，与 SVG 的 1px 描边一致。
        ctx.lineWidth = (l.active ? 1.6 : 1) / view.k;
        ctx.beginPath();
        ctx.moveTo(a.x, a.y);
        ctx.lineTo(b.x - ux / d * trim, b.y - uy / d * trim);
        ctx.stroke();
      }

      for (var i = 0; i < nodes.length; i++) {
        var n = nodes[i];
        var s = simById[n.id];
        if (!s) { continue; }
        n.curAlpha += (n.targetAlpha - n.curAlpha) * SMOOTH;
        if (n.curAlpha < 0.012) { continue; }
        ctx.globalAlpha = n.curAlpha;
        ctx.beginPath();
        ctx.arc(s.x, s.y, n.r, 0, TAU);
        ctx.fillStyle = sectionColor(n.sectionIdx);
        ctx.fill();
        // The current note and its neighbours carry a ring, as the reference does: colour says
        // which column, the ring says "this is what you touched".
        //
        // 当前笔记与它的邻居带一圈描边，与参考实现一致：颜色说栏目，圈说「你碰的是这个」。
        if (n.focus || n.active) {
          ctx.lineWidth = 1.5 / view.k;
          ctx.strokeStyle = THEME.foreground;
          ctx.stroke();
        }
      }

      var labelAlpha = labelAlphaFor(view.k);
      if (labelAlpha > 0.02 || hovered !== null) {
        ctx.textAlign = 'center';
        ctx.textBaseline = 'bottom';
        ctx.font = '10px ui-sans-serif,system-ui,-apple-system,sans-serif';
        // The halo is the page background, so a caption over a dense cluster stays readable
        // without a box behind it. strokeText first, fillText on top.
        //
        // 光晕就是页面底色：压在密集节点上的标签不必加底框也能读清。先 strokeText，再 fillText。
        ctx.lineWidth = 3 / view.k;
        ctx.strokeStyle = THEME.card;
        for (var m = 0; m < nodes.length; m++) {
          var nd = nodes[m];
          var sd = simById[nd.id];
          if (!sd || nd.curAlpha < 0.012) { continue; }
          var la = hovered !== null ? (nd.id === hovered || nd.active ? 1 : 0) : labelAlpha;
          if (la <= 0.02) { continue; }
          var text = nd.label.length > 14 ? nd.label.slice(0, 14) + '…' : nd.label;
          var ty = sd.y - nd.r - 4;
          ctx.globalAlpha = la * nd.curAlpha;
          ctx.strokeText(text, sd.x, ty);
          ctx.fillStyle = THEME.label;
          ctx.fillText(text, sd.x, ty);
        }
      }

      ctx.restore();
      ctx.globalAlpha = 1;
    }

    // ── view animation and inertia ───────────────────────────────────
    var viewAnim = null;

    function stepView(now) {
      if (!viewAnim) { return; }
      var p = Math.min((now - viewAnim.t0) / viewAnim.dur, 1);
      var e = 1 - Math.pow(1 - p, 3);   // easeOutCubic // 三次缓出
      view.k = viewAnim.from.k + (viewAnim.to.k - viewAnim.from.k) * e;
      view.x = viewAnim.from.x + (viewAnim.to.x - viewAnim.from.x) * e;
      view.y = viewAnim.from.y + (viewAnim.to.y - viewAnim.from.y) * e;
      if (p >= 1) { viewAnim = null; }
    }

    function animateView(to, dur) {
      if (STILL) {
        view.k = to.k; view.x = to.x; view.y = to.y;
        viewAnim = null;
        paint();
        return;
      }
      viewAnim = { from: { k: view.k, x: view.x, y: view.y }, to: to, t0: clock(), dur: dur || 520 };
      wake();
    }

    // A flick should keep going. The velocity is measured over a ~120ms window rather than a
    // smoothed instantaneous value, for the reason spelled out in the SVG drag handler: a stream of
    // identical samples at the end of a gesture votes a smoothed value down to nothing.
    //
    // 甩动应该继续走。速度取约 120ms 的窗口，而不是平滑后的瞬时值，原因在 SVG 的拖动处理器里写过：
    // 手势尾部那一串相同的采样会把平滑值投票抹成零。
    var velSamples = [];
    var inertia = null;
    var INERTIA_TAU = 90;      // ms
    var INERTIA_MIN = 0.02;    // px per ms

    function sample(x, y) {
      var now = Date.now();
      var last = velSamples[velSamples.length - 1];
      if (!last || now > last.t || last.x !== x || last.y !== y) {
        velSamples.push({ t: now, x: x, y: y });
      }
      while (velSamples.length > 2 && now - velSamples[0].t > 120) { velSamples.shift(); }
    }

    function releaseVelocity() {
      var v = { x: 0, y: 0 };
      if (velSamples.length >= 2) {
        var first = velSamples[0], last = velSamples[velSamples.length - 1];
        var win = last.t - first.t;
        if (win >= 24) {
          v.x = (last.x - first.x) / win;
          v.y = (last.y - first.y) / win;
        }
      }
      velSamples.length = 0;
      return v;
    }

    function startInertia(vx, vy) {
      if (STILL || Math.sqrt(vx * vx + vy * vy) < INERTIA_MIN) { inertia = null; return; }
      inertia = { vx: vx, vy: vy, last: clock() };
      wake();
    }

    function stepInertia(now) {
      if (!inertia) { return; }
      var dt = now - inertia.last;
      if (dt > 48) { dt = 48; }
      inertia.last = now;
      var decay = Math.exp(-dt / INERTIA_TAU);
      inertia.vx *= decay;
      inertia.vy *= decay;
      view.x += inertia.vx * dt;
      view.y += inertia.vy * dt;
      if (Math.sqrt(inertia.vx * inertia.vx + inertia.vy * inertia.vy) < INERTIA_MIN) {
        inertia = null;
      }
    }

    // glideNode carries a flicked node for a short while before handing it back to the layout.
    // Clearing fx/fy outright makes a flick stop dead: the node is released at zero velocity and
    // the layout simply re-balances around wherever it happened to be.
    //
    // glideNode 把被甩出的节点带着走一小段，再交回布局。
    // 直接清掉 fx/fy 会让甩动戛然而止：节点以零速度被放开，布局只是在它恰好停下的位置重新平衡。
    function glideNode(sim, v) {
      var speed = Math.sqrt(v.x * v.x + v.y * v.y);
      if (STILL || speed < INERTIA_MIN) {
        sim.fx = null; sim.fy = null;
        simulation.alphaTarget(0);
        return;
      }
      var vx = v.x / view.k, vy = v.y / view.k;
      simulation.alphaTarget(0.35);
      var t0 = clock(), last = t0;
      var step = function () {
        var now = clock();
        if (now - t0 >= 520 || Math.sqrt(vx * vx + vy * vy) < INERTIA_MIN) {
          sim.fx = null; sim.fy = null;
          simulation.alphaTarget(0);
          wake();
          return;
        }
        var dt = now - last;
        if (dt > 48) { dt = 48; }
        last = now;
        var decay = Math.exp(-dt / INERTIA_TAU);
        vx *= decay; vy *= decay;
        sim.fx = sim.x + vx * dt;
        sim.fy = sim.y + vy * dt;
        wake();
        window.requestAnimationFrame(step);
      };
      window.requestAnimationFrame(step);
    }

    // ── gestures ─────────────────────────────────────────────────────
    // One pointer model for three gestures, decided by how many fingers are down and where the
    // first one landed:
    //
    //   one finger on empty space   pan, with an inertial glide on release
    //   two fingers                 pinch zoom around the live midpoint, and pan with it
    //   one finger on a node        drag the node (fx/fy + alphaTarget), or tap to select
    //
    // 一个指针模型管三种手势，由「几根手指」与「第一根落在哪里」决定：
    //
    //   单指落在空白   平移，松手后惯性滑行
    //   双指           以两指实时中心捏合缩放，并随之平移
    //   单指落在节点   拖动节点（fx/fy + alphaTarget），或轻点选中
    var pointers = {};
    var mode = null;          // null | 'pan' | 'pinch' | 'node'
    var panBase = null;       // pointer minus view at press
    var pinchBase = null;     // { d, cx, cy, k, x, y }
    var dragNode = null;      // { sim, node }
    var press = null;         // { x, y, t, node }

    function countPointers() {
      var n = 0;
      for (var id in pointers) { if (pointers[id]) { n++; } }
      return n;
    }

    function firstPointer() {
      for (var id in pointers) { if (pointers[id]) { return pointers[id]; } }
      return null;
    }

    function twoPointers() {
      var a = null, b = null;
      for (var id in pointers) {
        if (!pointers[id]) { continue; }
        if (!a) { a = pointers[id]; } else if (!b) { b = pointers[id]; }
      }
      return (a && b) ? [a, b] : null;
    }

    // localPos converts a pointer event to the canvas's own coordinate space.
    //
    // Everything this renderer draws is relative to the canvas's top-left corner: view.x/view.y and
    // s.x * view.k + view.x are local pixels, not client pixels. On the standalone page the stage
    // sits under a ~200px toolbar, and in the docked card it sits inside a panel — so feeding
    // ev.clientX straight into hitTest() missed every node by hundreds of pixels, and a pan jumped
    // by the canvas's offset on the first move. One conversion, at the boundary, for all three
    // handlers.
    //
    // localPos 把指针事件换成画布自己的坐标系。
    //
    // 这个渲染器画的一切都相对画布左上角：view.x/view.y 与 s.x * view.k + view.x 是局部像素，
    // 不是 client 像素。独立页的舞台上方有 200+px 的工具栏，停靠卡片里的舞台又在一个面板内——
    // 因此直接把 ev.clientX 交给 hitTest() 会差出几百像素、点不中任何节点，
    // 而平移到第一次移动就会按画布的偏移跳一下。在边界处统一转一次，三个处理器共用。
    function localPos(ev) {
      var r = cv.getBoundingClientRect();
      return { x: ev.clientX - r.left, y: ev.clientY - r.top };
    }

    function toGraph(cx, cy) {
      return { x: (cx - view.x) / view.k, y: (cy - view.y) / view.k };
    }

    // A finger is not a cursor: the hit radius is at least 18px on screen and grows with the dot,
    // so a hub is as easy to hit as a small note.
    //
    // 手指不是光标：命中半径在屏幕上至少 18px，并随圆点变大，使枢纽与小笔记一样好按。
    function hitTest(cx, cy) {
      var best = null, bestD = Infinity;
      for (var i = 0; i < nodes.length; i++) {
        var n = nodes[i];
        if (n.hidden) { continue; }
        var s = simById[n.id];
        if (!s) { continue; }
        var dx = (s.x * view.k + view.x) - cx;
        var dy = (s.y * view.k + view.y) - cy;
        var d = Math.sqrt(dx * dx + dy * dy);
        var hitR = Math.max(18, n.r * view.k + 10);
        if (d <= hitR && d < bestD) { best = n; bestD = d; }
      }
      return best;
    }

    function onDown(ev) {
      if (ev.pointerType === 'mouse' && ev.button !== 0) { return; }
      if (ev.preventDefault) { ev.preventDefault(); }
      var p = localPos(ev);
      pointers[ev.pointerId] = p;
      if (cv.setPointerCapture) { try { cv.setPointerCapture(ev.pointerId); } catch (e) {} }
      // Any touch cancels a running animation or glide: the reader has taken over.
      // 任何一次触摸都取消正在跑的动画或滑行：读者已经接管了。
      inertia = null;
      viewAnim = null;

      if (countPointers() === 1) {
        var hit = hitTest(p.x, p.y);
        press = { x: p.x, y: p.y, t: clock(), node: hit };
        velSamples.length = 0;
        sample(p.x, p.y);
        if (hit) {
          mode = 'node';
          var s = simById[hit.id];
          dragNode = { sim: s, node: hit };
          if (s) { s.fx = s.x; s.fy = s.y; }
          // Hold the layout at high energy while a node is held, otherwise the rest of the graph
          // does not react and the drag looks like moving a sticker.
          //
          // 按住节点时把布局保持在较高能量，否则图的其余部分不会作出反应，拖动看起来像在挪一张贴纸。
          simulation.alphaTarget(0.8);
          wake();
        } else {
          mode = 'pan';
          panBase = { px: p.x - view.x, py: p.y - view.y };
        }
        return;
      }

      // A second finger cancels any node drag: two fingers mean "look at the whole picture", and a
      // node left pinned under one of them would fight the pinch.
      //
      // 第二根手指落下时取消节点拖动：两根手指的意思是「看整张图」，
      // 而被其中一根按住的节点会和捏合互相拉扯。
      if (dragNode && dragNode.sim) { dragNode.sim.fx = null; dragNode.sim.fy = null; }
      dragNode = null;
      simulation.alphaTarget(0);
      var pair = twoPointers();
      if (!pair) { return; }
      mode = 'pinch';
      var dx = pair[1].x - pair[0].x, dy = pair[1].y - pair[0].y;
      pinchBase = {
        d: Math.max(1, Math.sqrt(dx * dx + dy * dy)),
        cx: (pair[0].x + pair[1].x) / 2, cy: (pair[0].y + pair[1].y) / 2,
        k: view.k, x: view.x, y: view.y
      };
      wake();
    }

    function onMove(ev) {
      if (!pointers[ev.pointerId]) { return; }
      var p = localPos(ev);
      pointers[ev.pointerId] = p;

      if (mode === 'pan' && panBase) {
        view.x = p.x - panBase.px;
        view.y = p.y - panBase.py;
        sample(p.x, p.y);
        wake();
        return;
      }

      if (mode === 'pinch' && pinchBase) {
        var pair = twoPointers();
        if (!pair) { return; }
        var dx = pair[1].x - pair[0].x, dy = pair[1].y - pair[0].y;
        var d = Math.max(1, Math.sqrt(dx * dx + dy * dy));
        var k = Math.min(Math.max(pinchBase.k * (d / pinchBase.d), 0.25), 4.5);
        var cx = (pair[0].x + pair[1].x) / 2, cy = (pair[0].y + pair[1].y) / 2;
        // Keep the graph point that was under the pinch's midpoint under it still:
        //   gx = (cx0 - x0) / k0   then   x = cx - gx * k
        //
        // 让捏合开始时位于两指中点下的那个图点始终留在中点下。
        var gx = (pinchBase.cx - pinchBase.x) / pinchBase.k;
        var gy = (pinchBase.cy - pinchBase.y) / pinchBase.k;
        view.k = k;
        view.x = cx - gx * k;
        view.y = cy - gy * k;
        wake();
        return;
      }

      if (mode === 'node' && dragNode && dragNode.sim) {
        var g = toGraph(p.x, p.y);
        dragNode.sim.fx = g.x;
        dragNode.sim.fy = g.y;
        sample(p.x, p.y);
        wake();
      }
    }

    function onUp(ev) {
      if (!pointers[ev.pointerId]) { return; }
      delete pointers[ev.pointerId];
      if (cv.releasePointerCapture) { try { cv.releasePointerCapture(ev.pointerId); } catch (e) {} }
      var left = countPointers();
      var p = localPos(ev);

      if (mode === 'node' && dragNode) {
        var dt = clock() - (press ? press.t : 0);
        var dx = press ? p.x - press.x : 99;
        var dy = press ? p.y - press.y : 99;
        var dist = Math.sqrt(dx * dx + dy * dy);
        var v = releaseVelocity();
        if (dist < 8 && dt < 320) {
          // A tap selects and highlights one hop; it never navigates. The card's own button is the
          // only exit, and it is 44px tall so it can be hit without aiming.
          //
          // 轻点只选中并高亮一跳，绝不跳转。唯一的出口是卡片自己的按钮，它高 44px，不需要瞄准。
          if (dragNode.sim) { dragNode.sim.fx = null; dragNode.sim.fy = null; }
          simulation.alphaTarget(0);
          selectNode(dragNode.node.id);
        } else if (dragNode.sim) {
          glideNode(dragNode.sim, v);
        }
        dragNode = null;
        mode = null;
        press = null;
        wake();
        return;
      }

      if (mode === 'pan') {
        if (left === 0) {
          var pv = releaseVelocity();
          var pdx = press ? p.x - press.x : 99;
          var pdy = press ? p.y - press.y : 99;
          if (Math.sqrt(pdx * pdx + pdy * pdy) < 8 && clock() - (press ? press.t : 0) < 320) {
            // A tap on empty canvas restores the full picture.
            // 空白处轻点恢复全景。
            clearSelection();
          } else {
            startInertia(pv.x, pv.y);
          }
          mode = null;
          press = null;
          panBase = null;
        }
        return;
      }

      if (mode === 'pinch') {
        pinchBase = null;
        if (left === 0) { mode = null; return; }
        // One finger left: continue as a pan from where it is, instead of jumping.
        // 只剩一根手指：就地接着平移，而不是跳一下。
        var rest = firstPointer();
        if (rest) {
          mode = 'pan';
          panBase = { px: rest.x - view.x, py: rest.y - view.y };
          velSamples.length = 0;
        }
      }
    }

    // ── fit ──────────────────────────────────────────────────────────
    function fitTarget() {
      var minX = Infinity, maxX = -Infinity, minY = Infinity, maxY = -Infinity;
      simNodes.forEach(function (s) {
        if (s.x == null) { return; }
        minX = Math.min(minX, s.x); maxX = Math.max(maxX, s.x);
        minY = Math.min(minY, s.y); maxY = Math.max(maxY, s.y);
      });
      if (minX === Infinity) { return null; }
      var pad = opts.fitPad || 56;
      var gw = (maxX - minX) + pad * 2, gh = (maxY - minY) + pad * 2;
      var k = Math.min(VW / gw, VH / gh, 2);
      var cx = (minX + maxX) / 2, cy = (minY + maxY) / 2;
      return { k: k, x: VW / 2 - cx * k, y: VH / 2 - cy * k };
    }

    function fitNow() {
      var target = fitTarget();
      if (target) { animateView(target, 600); }
    }

    function focusNode(id) {
      var s = simById[id];
      if (!s) { return false; }
      selected = id;
      applyHighlight(id);
      if (opts.onSelect) { opts.onSelect(byId[id], neighboursOf(id)); }
      // Two and a half times the current scale, clamped to the behaviour's own extent. Centring
      // without zooming is useless on a 120-node graph: the node is one dot among many.
      //
      // 当前缩放的两倍半，夹在行为自身的范围内。在 120 个节点的图上只居中不缩放毫无意义：
      // 那个节点只是众多圆点之一。
      var k = Math.min(Math.max(view.k * 2.5, 1.4), 4);
      animateView({ k: k, x: VW / 2 - s.x * k, y: VH / 2 - s.y * k }, 520);
      return true;
    }

    // ── filter / restyle ─────────────────────────────────────────────
    function setFilter(keep) {
      var any = false;
      if (keep) { for (var k in keep) { if (keep[k]) { any = true; break; } } }
      nodes.forEach(function (n) {
        n.hidden = !!keep && any && !keep[n.sectionIdx];
        var s = simById[n.id];
        if (s) { s.hidden = n.hidden; }
        n.targetAlpha = n.hidden ? 0 : n.baseAlpha;
      });
      links.forEach(function (l) {
        var a = byId[l.source], b = byId[l.target];
        l.targetAlpha = (a && a.hidden) || (b && b.hidden) ? 0 : l.baseAlpha;
      });
      // Re-apply the highlight on top of the new visibility: the two are independent views of the
      // same picture, and a stale highlight would draw a neighbour at full opacity inside a column
      // the reader just switched off.
      //
      // 在新的可见性之上重新应用高亮：两者是同一张图的两个独立视图，
      // 留着旧高亮会在读者刚关掉的栏目里把一个邻居画成完全不透明。
      if (hovered !== null) { applyHighlight(hovered); }
      wake();
      return nodes.filter(function (n) { return !n.hidden; }).length;
    }

    function restyle() {
      // A repaint is the whole job on canvas: every colour is read from THEME inside paint(), and
      // readTheme() has already refreshed the snapshot before this is called.
      //
      // canvas 上「重画一帧」就是全部工作：每个颜色都在 paint() 里从 THEME 读取，
      // 而 readTheme() 已经在这之前刷新过快照。
      paint();
      wake();
    }

    // ── loop ─────────────────────────────────────────────────────────
    // Zero idle cost: the loop asks for another frame only while something is actually moving —
    // the simulation, an alpha transition, a view animation, or a finger/inertia glide. A graph at
    // rest costs nothing, which is the state a reader is in for most of the time.
    //
    // 静止零开销：只有确实有东西在动时才再要一帧——模拟、透明度过渡、视角动画，或手指/惯性滑行。
    // 一张静止的图不花任何代价，而读者看着它的大部分时间都处于这个状态。
    var raf = null;
    var fitted = false;
    // A tick must not schedule a second frame for itself. fitNow() and applyHighlight() both end
    // in wake(), and both are called from inside a tick — without this flag the loop would end up
    // with two pending frames and run at double speed.
    //
    // 一次 tick 不能为自己再排一帧。fitNow() 与 applyHighlight() 都以 wake() 收尾，
    // 而两者都会在 tick 里被调用——少了这个标记，循环会留下两个待执行的帧，以双倍速度跑。
    var inTick = false;

    function needsPaint() {
      if (simulation.alphaTarget() > 0 || simulation.alpha() > simulation.alphaMin()) { return true; }
      if (inertia || viewAnim) { return true; }
      for (var i = 0; i < nodes.length; i++) {
        if (Math.abs(nodes[i].curAlpha - nodes[i].targetAlpha) > 0.002) { return true; }
      }
      for (var j = 0; j < links.length; j++) {
        if (Math.abs(links[j].curAlpha - links[j].targetAlpha) > 0.002) { return true; }
      }
      return false;
    }

    function ticked(now) {
      raf = null;
      inTick = true;
      var t = (now == null) ? clock() : now;
      var moved = false;
      if (simulation.alphaTarget() > 0 || simulation.alpha() > simulation.alphaMin()) {
        simulation.tick();
        moved = true;
      }
      if (viewAnim) { stepView(t); moved = true; }
      if (inertia) { stepInertia(t); moved = true; }
      // One refit once the pre-warmed layout has finished its short settle, so the picture ends up
      // framed rather than wherever the projection happened to leave it.
      //
      // 预热过的布局结束那段落定时适配一次，使画面最终是被取景好的，
      // 而不是停在投影恰好留下的位置。
      if (!fitted && simulation.alpha() <= 0.02) {
        fitted = true;
        fitNow();
      }
      inTick = false;
      // Anything that moved gets painted this frame, unconditionally.
      //
      // Asking needsPaint() first dropped the last frame of every animation: stepView and
      // stepInertia clear their own state the moment they converge, so on the very frame that
      // lands the final position needsPaint() already reported "nothing left to do" and the
      // picture stayed one frame short — a view that stops a few pixels from its target, an
      // inertia glide that ends visibly early.
      //
      // 本帧有任何东西动过，就无条件画一次。
      //
      // 先问 needsPaint() 会丢掉每段动画的最后一帧：stepView 与 stepInertia 一收敛就把自己的状态清掉，
      // 于是在精确落位的那一帧，needsPaint() 已经报告「没有东西要做」，画面就少了一帧——
      // 视角停在离目标几个像素的地方，惯性滑行看起来提前结束。
      if (moved) { paint(); }
      // Then decide whether another frame is worth asking for. A settled graph asks for none.
      // 然后再决定要不要再要一帧。静止的图不要。
      if (needsPaint()) {
        if (!moved) { paint(); }
        raf = requestAnimationFrame(ticked);
      }
    }

    function wake() {
      if (raf || inTick) { return; }
      raf = requestAnimationFrame(ticked);
    }

    function onResize() {
      resize();
      paint();
      wake();
    }

    cv.addEventListener('pointerdown', onDown, { passive: false });
    cv.addEventListener('pointermove', onMove, { passive: false });
    cv.addEventListener('pointerup', onUp);
    cv.addEventListener('pointercancel', onUp);
    window.addEventListener('resize', onResize);
    resetBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      fitNow();
    });

    var api = {
      destroy: function () {
        if (raf) { cancelAnimationFrame(raf); raf = null; }
        simulation.stop();
        window.removeEventListener('resize', onResize);
        cv.removeEventListener('pointerdown', onDown);
        cv.removeEventListener('pointermove', onMove);
        cv.removeEventListener('pointerup', onUp);
        cv.removeEventListener('pointercancel', onUp);
        while (host.firstChild) { host.removeChild(host.firstChild); }
        // Leave the registry: a destroyed mount that stayed in it would be restyled forever, and
        // the simulation it holds would never be collectable.
        //
        // 退出登记表。留在里面的已销毁挂载会被永远重画，而它持有的模拟也永远无法回收。
        for (var i = mounts.length - 1; i >= 0; i--) {
          if (mounts[i] === api) { mounts.splice(i, 1); }
        }
      },
      refit: fitNow,
      focusNode: focusNode,
      setFilter: setFilter,
      clearSelection: clearSelection,
      restyle: restyle,
      nodes: nodes
    };
    mounts.push(api);

    // The first frame is already framed: the layout is pre-warmed, so its bounding box is known
    // before anything is drawn.
    //
    // 第一帧就已经取好景：布局预热过了，因此在画任何东西之前就知道它的包围盒。
    var first = fitTarget();
    if (first) { view = first; }
    paint();
    wake();
    return api;
  }

  // ── standalone page ───────────────────────────────────────────────
  // The full-site graph as its own first-class page. It mounts the same engine as the dock and
  // the fullscreen layer, so the three cannot drift; what it adds is the toolbar above the stage:
  // column pills, a fuzzy node search, and the touch selection card.
  //
  // 全站图谱作为自己的一级页面。它挂载与停靠区、全屏浮层同一套引擎，因此三者不会各自漂移；
  // 它额外有的是舞台上方的工具栏：栏目药丸、节点模糊搜索，以及触控选中卡片。
  function mountStandalone() {
    var data = readIsland('graph-data-global');
    if (!data || !data.nodes || !data.nodes.length) {
      var empty = document.getElementById('gs-empty');
      if (empty) { empty.hidden = false; }
      return;
    }

    var pills = document.getElementById('gs-pills');
    var allBtn = document.getElementById('gs-all');
    var countOut = document.getElementById('gs-count');
    var search = document.getElementById('gs-search');
    var suggest = document.getElementById('gs-suggest');
    var card = document.getElementById('gs-card');
    var cardDot = document.getElementById('gs-card-dot');
    var cardTitle = document.getElementById('gs-card-title');
    var cardMeta = document.getElementById('gs-card-meta');
    var cardGo = document.getElementById('gs-card-go');
    var cardClose = document.getElementById('gs-card-close');

    // keep is keyed by section index. An empty object means "everything", which is the state the
    // page opens in: a filter that starts applied would hide notes from a reader who never asked.
    //
    // keep 以栏目下标为键。空对象表示「全部」，也是页面打开时的状态：一开始就生效的筛选会把笔记
    // 藏给一个从未提出这个要求的读者。
    var keep = {};
    var chosen = null;

    function selectedCount() {
      var n = 0;
      for (var k in keep) { if (keep[k]) { n++; } }
      return n;
    }

    function paintPills() {
      if (!pills) { return; }
      var on = selectedCount();
      var kids = pills.querySelectorAll('.gs-pill');
      for (var i = 0; i < kids.length; i++) {
        var idx = parseInt(kids[i].getAttribute('data-idx'), 10);
        var active = on === 0 || !!keep[idx];
        kids[i].setAttribute('data-on', active ? '1' : '0');
        kids[i].setAttribute('aria-pressed', active ? 'true' : 'false');
      }
      if (allBtn) { allBtn.setAttribute('data-on', on === 0 ? '1' : '0'); }
    }

    function applyFilter() {
      var n = selectedCount();
      var visible = mount.setFilter(n === 0 ? null : keep);
      paintPills();
      if (countOut) {
        countOut.textContent = n === 0
          ? '全部 ' + visible + ' 个节点'
          : visible + ' / ' + data.nodes.length + ' 个节点';
      }
    }

    if (pills) {
      // The pills are already in the HTML — the server renders them so the filter exists without
      // JavaScript. The script therefore adopts them rather than building a second row: appending
      // a copy would give every column two buttons, one of which does nothing.
      //
      // 药丸已经在 HTML 里了——服务端渲染它们，使筛选在没有 JavaScript 时也存在。因此脚本接管它们，
      // 而不是再建一行：追加副本会让每个栏目长出两颗按钮，其中一颗什么也不做。
      var existing = pills.querySelectorAll('.gs-pill');
      if (existing.length) {
        for (var pi = 0; pi < existing.length; pi++) {
          (function (btn) {
            var idx = parseInt(btn.getAttribute('data-idx'), 10);
            if (isNaN(idx)) { return; }
            btn.addEventListener('click', function () {
              if (keep[idx]) { delete keep[idx]; } else { keep[idx] = true; }
              applyFilter();
            });
          })(existing[pi]);
        }
      } else {
        var list = data.sections || [];
        list.forEach(function (s) {
          var b = document.createElement('button');
          b.type = 'button';
          b.className = 'gs-pill';
          b.setAttribute('data-idx', String(s.idx));
          b.setAttribute('data-on', '1');
          b.setAttribute('aria-pressed', 'true');
          var dot = document.createElement('i');
          dot.className = 'gs-pill-dot';
          dot.setAttribute('data-gsec', String(s.idx));
          b.appendChild(dot);
          b.appendChild(document.createTextNode(s.name));
          var n = document.createElement('b');
          n.textContent = String(s.count);
          b.appendChild(n);
          b.addEventListener('click', function () {
            if (keep[s.idx]) { delete keep[s.idx]; } else { keep[s.idx] = true; }
            applyFilter();
          });
          pills.appendChild(b);
        });
      }
    }
    if (allBtn) {
      allBtn.addEventListener('click', function () { keep = {}; applyFilter(); });
    }

    // ── selection card ─────────────────────────────────────────────
    function hideCard() {
      if (card) { card.hidden = true; }
    }

    function showCard(n) {
      if (!card || !n) { hideCard(); return; }
      chosen = n;
      if (cardDot) { cardDot.setAttribute('data-gsec', String(n.sectionIdx)); }
      if (cardTitle) { cardTitle.textContent = n.label; }
      if (cardMeta) {
        cardMeta.textContent = (n.section ? n.section + ' · ' : '') +
          '入链 ' + n.inDegree + ' · 出链 ' + n.outDegree;
      }
      if (cardGo) {
        // A node with no address has nothing to open. The button is hidden rather than disabled:
        // a disabled button in a card that exists to offer one action is just an apology.
        //
        // 没有地址的节点没有可打开的东西。按钮直接隐藏而不是置灰：一张只为提供一个动作而存在的卡片里，
        // 置灰的按钮只是一句道歉。
        if (n.url) { cardGo.hidden = false; cardGo.setAttribute('href', n.url); }
        else { cardGo.hidden = true; cardGo.removeAttribute('href'); }
      }
      card.hidden = false;
    }

    if (cardGo) {
      cardGo.addEventListener('click', function (ev) {
        if (!chosen || !chosen.url) { ev.preventDefault(); }
      });
    }
    if (cardClose) {
      cardClose.addEventListener('click', function () {
        hideCard();
        mount.clearSelection();
      });
    }

    // ── search ─────────────────────────────────────────────────────
    // Substring match over the label, case-folded. Chinese has no word boundaries, so a prefix
    // match would miss the common case — the concept the reader remembers is in the middle of
    // the title.
    //
    // 在标题上做大小写折叠的子串匹配。中文没有词边界，前缀匹配会漏掉最常见的情形——
    // 读者记得的那个概念就在标题中间。
    var pool = data.nodes.map(function (n) {
      return { id: n.id, label: n.label, url: n.url || '', section: n.section || '',
               sectionIdx: n.sectionIdx == null ? -1 : n.sectionIdx,
               inDegree: n.inDegree || 0, outDegree: n.outDegree || 0 };
    });

    function matches(q) {
      q = String(q || '').trim().toLowerCase();
      if (!q) { return []; }
      var out = [];
      for (var i = 0; i < pool.length && out.length < 8; i++) {
        if (pool[i].label.toLowerCase().indexOf(q) >= 0) { out.push(pool[i]); }
      }
      return out;
    }

    function goTo(n) {
      if (!n) { return; }
      if (suggest) { suggest.hidden = true; suggest.innerHTML = ''; }
      // A node hidden by the current filter cannot be centred: it would fly the viewport to a
      // point that draws nothing. Clearing the filter is the honest answer, and the toolbar says
      // so by repainting the pills.
      //
      // 被当前筛选隐藏的节点无法居中：视口会飞到一个什么都不画的位置。清掉筛选是诚实的做法，
      // 工具栏会通过重画药丸把这件事说出来。
      if (keep[n.sectionIdx]) { keep = {}; applyFilter(); }
      mount.focusNode(n.id);
      showCard(n);
    }

    if (search) {
      search.addEventListener('input', function () {
        if (!suggest) { return; }
        var hits = matches(search.value);
        suggest.innerHTML = '';
        if (!hits.length) { suggest.hidden = true; return; }
        hits.forEach(function (h) {
          var b = document.createElement('button');
          b.type = 'button';
          b.className = 'gs-sug';
          var dot = document.createElement('i');
          dot.className = 'gs-pill-dot';
          dot.setAttribute('data-gsec', String(h.sectionIdx));
          b.appendChild(dot);
          // The label is a span, not a bare text node: only an element can carry the
          // overflow/ellipsis/min-width:0 trio that turns a long title into one clean line. A text
          // node inherits the button's box and wraps instead, which is what pushed the first row
          // out of the dropdown's padding and got its top clipped.
          //
          // 标题是 span 而不是裸文本节点：只有元素才能带上 overflow/ellipsis/min-width:0 这三件套，
          // 把长标题收成干净的一行。文本节点只能继承按钮的盒子并换行——那正是第一行被顶出下拉的
          // 内边距、顶部被裁掉的原因。
          var label = document.createElement('span');
          label.className = 'gs-sug-t';
          label.textContent = h.label;
          b.appendChild(label);
          b.addEventListener('click', function () { search.value = h.label; goTo(h); });
          suggest.appendChild(b);
        });
        suggest.hidden = false;
      });
      search.addEventListener('keydown', function (ev) {
        if (ev.key === 'Escape') {
          if (suggest) { suggest.hidden = true; }
          search.blur();
          return;
        }
        if (ev.key !== 'Enter') { return; }
        ev.preventDefault();
        var hits = matches(search.value);
        if (hits.length) { search.value = hits[0].label; goTo(hits[0]); }
      });
      document.addEventListener('click', function (ev) {
        if (suggest && !suggest.hidden && !suggest.contains(ev.target) && ev.target !== search) {
          suggest.hidden = true;
        }
      });
    }

    var mount = mountGraph(document.getElementById('graph-standalone'), data, {
      linkBase: 64,
      fitPad: 90,
      onSelect: function (n) { if (n) { showCard(n); } else { hideCard(); } },
      onFocus: function (id) { if (id === null) { hideCard(); } }
    });
    if (!mount) {
      var empty2 = document.getElementById('gs-empty');
      if (empty2) { empty2.hidden = false; }
      return;
    }
    applyFilter();

    // The stage is sized by the viewport, so a resize invalidates the fit.
    // 舞台尺寸由视口决定，因此尺寸变化会让适配失效。
    window.addEventListener('resize', function () { mount.refit(); });
  }

  // ── card mount, driven by the depth slider ─────────────────────────
  var cardMount = null;

  function mountCard() {
    if (cardMount) { cardMount.destroy(); cardMount = null; }
    var data = islands[String(depth)];
    if (!data) { return; }
    if (canvas) { canvas.hidden = false; }
    cardMount = mountGraph(canvas, data, {});
  }

  var mountTimer = null;
  function scheduleMountCard() {
    // Rebuilding on every input event would rebuild the whole simulation dozens of times during a
    // single drag. Debouncing keeps the control responsive without that waste.
    // 每次 input 都重建会在一次拖动中重建整场模拟几十次。防抖让控件保持跟手而不浪费。
    if (mountTimer) { clearTimeout(mountTimer); }
    mountTimer = setTimeout(mountCard, 120);
  }

  if (slider) {
    slider.addEventListener('input', function () {
      depth = parseInt(slider.value, 10) || DEPTHS[DEPTHS.length - 1];
      if (depthOut) { depthOut.textContent = String(depth); }
      scheduleMountCard();
    });
    slider.addEventListener('change', function () {
      depth = parseInt(slider.value, 10) || DEPTHS[DEPTHS.length - 1];
      if (depthOut) { depthOut.textContent = String(depth); }
      scheduleMountCard();
    });
  }

  // ── fullscreen layer ───────────────────────────────────────────────
  var layerMount = null;
  var lastFocus = null;

  function openLayer(kind) {
    if (!layer) { return; }
    lastFocus = document.activeElement;
    layer.hidden = false;
    if (layerTitle) {
      layerTitle.textContent = kind === 'global' ? '全站图谱' : '本文关联';
    }
    if (layerBody) {
      layerBody.innerHTML = '<div class="graphlayer-loading">正在生成图谱…</div>';
    }
    if (!STILL) {
      layer.classList.remove('is-in');
      void layer.offsetWidth;
      layer.classList.add('is-in');
    }
    openPanel();

    function draw(data) {
      if (!layerBody) { return; }
      if (!data || !data.nodes || !data.nodes.length) {
        layerBody.innerHTML = '<div class="graphlayer-error">图谱暂时无法加载。</div>';
        return;
      }
      layerBody.innerHTML = '';
      var host = document.createElement('div');
      host.className = 'graphlayer-host';
      layerBody.appendChild(host);
      // Two frames: the layer was display:none until a moment ago, so its container has no
      // measurable height yet and the mount guard would refuse. Measured before this fix: the
      // layer opened with nodes=0 because the guard saw a zero-sized host.
      //
      // 过两帧：浮层在此前是 display:none，容器还没有可测量的高度，挂载守卫会拒绝。
      // 修复前实测：浮层打开后 nodes=0，因为守卫看到的容器尺寸为零。
      requestAnimationFrame(function () { requestAnimationFrame(function () {
        if (layerBody.firstChild !== host) { return; }
        layerMount = mountGraph(host, data, { linkBase: 80, fitPad: 80 });
      }); });
    }

    if (kind === 'global') {
      withGlobalData(draw);
    } else {
      draw(islands[String(depth)]);
    }
  }

  function closeLayer() {
    if (!layer || layer.hidden) { return; }
    layer.hidden = true;
    layer.classList.remove('is-in');
    if (layerMount) { layerMount.destroy(); layerMount = null; }
    if (layerBody) { layerBody.innerHTML = ''; }
    if (lastFocus && lastFocus.focus) { lastFocus.focus(); }
  }

  if (btnFull) { btnFull.addEventListener('click', function () { openLayer('global'); }); }
  if (btnExpand) { btnExpand.addEventListener('click', function () { openLayer('local'); }); }
  if (layerClose) { layerClose.addEventListener('click', closeLayer); }
  if (layer) {
    layer.addEventListener('click', function (ev) { if (ev.target === layer) { closeLayer(); } });
  }
  // The fullscreen layer used to be desktop-only, and this handler closed it on the way down
  // across 861px because its own close button had no styling there — leaving it open was a trap.
  // Now that the layer is styled at every width (see the .graphlayer block in the stylesheet,
  // which is no longer wrapped in a media query), there is no breakpoint to cross out of: the
  // layer scales with the viewport instead of disappearing with it.
  //
  // 全屏浮层曾经只在桌面端可用，这条处理器负责在跨过 861px 向下时把它关掉 ——
  // 因为那时它的关闭按钮在窄屏上没有样式，留着它就是陷阱。
  // 现在浮层在每个宽度都有完整样式（见样式表里不再包在媒体查询中的 .graphlayer 区块），
  // 也就没有可跨出的断点了：浮层随视口缩放，而不是随视口消失。

  // ── panel open / close ─────────────────────────────────────────────
  // A copy of the ask panel's open/close, including the two-frame trick and the guarded
  // transitionend: the panel is laid out with hidden=false first, then gr-on hides the pill, and
  // only after two animation frames does gr-in start the transition — adding it in the same frame
  // would animate from a state the browser never painted.
  //
  // 提问面板 open/close 的复制，连双帧技巧与带兜底的 transitionend 一起：
  // 先 hidden=false 让面板完成布局，再由 gr-on 隐藏胶囊，只有过了两帧才加 gr-in 启动过渡——
  // 在同一帧里加，动画会从一个浏览器从未绘制过的状态开始。
  var OPEN = false;

  // The scrim covers the page on every width, and it is not a defect.
  //
  // It states that the panel has the reader's attention for as long as it is open, and one press on
  // it puts the panel away — that is the second way out, the collapse button being the first. It was
  // briefly made mobile-only while chasing a report that "nothing can be clicked"; that report turned
  // out to be about the three toolbar buttons, whose presses were being stolen by the sheet-drag
  // gesture (see onDown in blog_sheet_assets.go). The scrim was innocent, and hiding it on desktop
  // removed the only way to dismiss the panel by clicking outside it.
  //
  // 遮罩在所有宽度上都盖住页面，这不是缺陷。
  //
  // 它说明「面板开着的时候，注意力在面板上」；按它一下就把面板收起来——这是第二条退出路径，
  // 第一条是收起按钮。曾经为了追一个「点什么都没反应」的报告而把它改成只在移动端出现；
  // 那个报告实际说的是工具条上那三颗按钮，它们的按压被抽屉拖拽手势抢走了
  // （见 blog_sheet_assets.go 的 onDown）。遮罩是无辜的，
  // 而在桌面上藏起它，等于拿掉了唯一一个「点面板外面就关掉」的入口。

  function openPanel() {
    if (OPEN || !root || !panel) { return; }
    OPEN = true;
    if (backdrop) { backdrop.hidden = false; }
    panel.hidden = false;
    fab.setAttribute('aria-expanded', 'true');
    root.classList.add('gr-on');
    requestAnimationFrame(function () { requestAnimationFrame(function () {
      root.classList.add('gr-in');
      // The card was display:none until this moment, so it measured 0x0 and nothing could be
      // drawn. Now that it is laid out, build it.
      // 卡片在此刻之前是 display:none，量到 0x0，什么都画不出来。现在它已布局，构建它。
      if (!cardMount) { mountCard(); }
    }); });
    // 告诉问答与抽屉：我开了。它们各自收自己，不需要知道我是谁。
    try {
      document.dispatchEvent(new CustomEvent('fns:panel-open', { detail: { who: 'graph' } }));
    } catch (e) {}
  }

  function closePanel() {
    if (!OPEN || !panel) { return; }
    OPEN = false;
    root.classList.remove('gr-in');
    fab.setAttribute('aria-expanded', 'false');
    var settled = false;
    var guard = 0;
    var onEnd = function (ev) {
      // Only the panel's own exit counts. transitionend bubbles, so a hover fade on one of the
      // toolbar icons or on the depth slider thumb — and the pointer is necessarily over the
      // button the reader just pressed — would otherwise land here and finish the close after
      // 180ms instead of 440ms. The panel then vanishes mid-slide, which reads as a control
      // that either fired late or not at all.
      //
      // 只认面板自己的退场。transitionend 会冒泡：工具条图标或深度滑块拇指的悬停淡入
      // （读者的指针此刻必然停在刚按下的那颗按钮上）也会落到这里，于是关闭在 180ms 就收尾，
      // 而不是 440ms —— 面板在半途消失，读起来像一个要么迟了、要么根本没响应的控件。
      if (ev && ev.target !== panel) { return; }
      done();
    };
    var done = function () {
      if (settled) { return; }
      settled = true;
      clearTimeout(guard);
      panel.hidden = true;
      if (backdrop) { backdrop.hidden = true; }
      root.classList.remove('gr-on');
      panel.removeEventListener('transitionend', onEnd);
    };
    if (STILL) { done(); return; }
    guard = setTimeout(done, 520);
    panel.addEventListener('transitionend', onEnd);
  }

  // The dock's own handlers. Every one of them is guarded because the standalone page mounts the
  // same engine with no dock at all: an unguarded listener registration on a null element throws
  // and takes the whole module down with it, which would leave the page with a still picture.
  //
  // 停靠区自己的处理器。每一个都有守卫，因为独立页在完全没有停靠区的情况下挂载同一套引擎：
  // 在 null 上直接注册监听会抛错，并连带整个模块挂掉，页面就只剩一张不动的图。
  if (fab) { fab.addEventListener('click', function () { if (OPEN) { closePanel(); } else { openPanel(); } }); }
  if (collapseBtn) { collapseBtn.addEventListener('click', closePanel); }
  if (backdrop) { backdrop.addEventListener('click', closePanel); }

  // 与问答、抽屉互斥：任一方开都广播 fns:panel-open，这里收到就收自己。
  // 与「二次点击收回」是同一条需求的两面 —— 都要有一个明确的「谁现在开着」。
  document.addEventListener('fns:panel-open', function (ev) {
    var who = ev && ev.detail ? ev.detail.who : '';
    if (who === 'graph') { return; }
    if (OPEN) { closePanel(); }
  });

  // One Escape handler for both layers, in priority order.
  //
  // Two separate handlers both firing on the same keydown is a real defect, not a tidiness
  // question: the layer's handler ran first and set layer.hidden = true, and the panel's handler
  // — whose guard was "close only if no layer is open" — then read that freshly-updated state as
  // "no layer is open" and closed the panel too. Measured consequence: a single Escape closed
  // both, leaving the panel's own buttons unreachable and looking like broken controls.
  //
  // 浮层与面板共用同一个 Escape 处理器，按优先级处理。
  //
  // 两个独立处理器在同一次 keydown 上都触发，这是真实缺陷而不是整洁问题：
  // 浮层处理器先跑并把 layer.hidden 置为 true，而面板处理器的守卫是「没有浮层打开时才关闭」——
  // 它随即把刚被更新的状态读成「没有浮层打开」，于是连面板一起关掉。
  // 实测后果：一次 Escape 关掉两者，面板自己的按钮随即不可达，看起来像控件坏了。
  document.addEventListener('keydown', function (ev) {
    if (ev.key !== 'Escape') { return; }
    if (layer && !layer.hidden) { closeLayer(); return; }
    if (OPEN) { closePanel(); }
  });

  // The fullscreen mount has a fixed size only after the layer is visible; refit on resize.
  // 浮层挂载只有在浮层可见后才有确定尺寸；尺寸变化时重新适配。
  window.addEventListener('resize', function () {
    if (layerMount) { layerMount.refit(); }
  });
})();`

package routers

import (
	"fmt"
	"html/template"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
)

// 静态脚本的版本号：进程启动时刻，36 进制。
//
// 为什么必须让 URL 变化：脚本编译在二进制里，字节只在部署时才会变，而部署必然重启进程，
// 所以「进程启动时刻」恰好对应一份固定的字节。URL 带上它，响应就能按 immutable 缓存
// （见 blogAssetCacheControl），任何缓存层都绕不过去——包括并不总遵守响应头的微信 webview：
// 部署之后 URL 一变，谁也不会继续跑旧脚本。代价只是每次重启多发一个 query。
var blogAssetVer = strconv.FormatInt(time.Now().Unix(), 36)

// blogAssetCacheControl is what every /blog/*.js handler sends. These scripts are compiled into
// the binary, so their bytes change only with a deploy — and a deploy restarts the process, which
// changes blogAssetVer, which changes the URL. The versioned URL is what makes a year of freshness
// safe. Until 2026-12-05 the same URLs were sent with no-cache and no validator, which the spec
// turns into a full re-download on every page view: about 41 KB gzip in five requests.
//
// blogAssetCacheControl 是每个 /blog/*.js 处理函数发出的缓存头。这些脚本编译在二进制里，
// 字节只随部署变化——而部署会重启进程，blogAssetVer 随之改变，URL 也随之改变。
// 有了带版本的 URL，缓存一年才是安全的。2026-12-05 之前，同样的 URL 发的是 no-cache 且没有验证器，
// 按规范等于每次页面浏览都整份重下：五个请求、约 41 KB gzip。
const blogAssetCacheControl = "public, max-age=31536000, immutable"

// blogAssetFuncs 供模板把版本号拼进 src 属性。
var blogAssetFuncs = template.FuncMap{
	"assetVer": func() string { return blogAssetVer },
	// searchAssetVer is the search script's own token, and it is a second function rather than a
	// reuse of assetVer because the two files are invalidated by different events: the theme and
	// the reader scripts are compiled into the binary and change with every deploy (assetVer is
	// the process start time), while search.js carries a hand-bumped token so its year-long
	// immutable cache is only broken when its bytes actually change. The shared head partial and
	// the two reading templates all ask for it here, which is what makes one constant enough.
	//
	// searchAssetVer 是搜索脚本自己的令牌。它是第二个函数而不是复用 assetVer，因为两个文件被
	// 不同的事件失效：主题与阅读脚本编译在二进制里、随每次部署改变（assetVer 是进程启动时刻），
	// 而 search.js 携带手工递增的令牌，使那一年的 immutable 缓存只在字节真的变化时才被打破。
	// 共用 head 片段与两个阅读模板都从这里取它，这正是「一个常量就够」的原因。
	"searchAssetVer":    func() string { return blogSearchAssetVer },
	"changelogAssetVer": func() string { return blogChangelogAssetVer },
	"snowAssetVer":      func() string { return blogSnowAssetVer },
	"fireworksAssetVer": func() string { return blogFireworksAssetVer },
	// The theme script is a template function rather than a field on every view: there are six
	// separate <head> blocks across four files, and adding a field would have meant touching six
	// view structs — every one of which could be forgotten, leaving that page stuck in light mode
	// after the reader had chosen dark.
	//
	// 主题脚本做成模板函数而不是每个 view 的字段：四个文件里有六个独立 <head>，
	// 加字段意味着改六个 view 结构体——而其中任何一个都可能被漏掉，
	// 那一页就会在读者选了暗色之后依然停在亮色。
	// dockaway is the scroll-away rule for the reading pages' capsule. It is a template function
	// because those two templates carry their capsule script inline (the article page's row has a
	// different set of keys from the page-note one), and an inline script cannot call a Go constant.
	// The list/archive and card capsules get the same text from blogDockAwayJS, so all four
	// variants share one rule instead of drifting.
	//
	// dockaway 是阅读页胶囊的滚动让位规则。做成模板函数，是因为那两个模板把胶囊脚本内联在自己身上
	// （文章页那一排键与页面笔记的不同），而内联脚本调不到 Go 常量。
	// 列表/归档页与名片页的胶囊从 blogDockAwayJS 拿到同一段文本，四种胶囊因此共用一条规则而不会各走一套。
	"dockaway": func() template.JS { return template.JS(blogDockAwayJS) },
	// readprogjs drives the progress ring and the back-to-top button. It must run on every reading
	// template (article and page note) and it is harmless where neither control exists.
	//
	// readprogjs 驱动进度环与回顶按钮。它要在每个阅读模板上运行（文章页与页面笔记），
	// 两个控件都不存在的页面上它什么也不做。
	"readprogjs": func() template.JS { return template.JS(blogReadProgJS) },
	// postenhance is the article page's own enhancement: the closing citation card and the wide-table
	// shell. It is a template function rather than a view field because only one template needs it,
	// and a field would have to be threaded through every caller that builds a blogPostView.
	//
	// postenhance 是文章页自己的增强：文末引文卡与宽表外壳。做成模板函数而不是 view 字段，
	// 因为只有一个模板需要它，而字段意味着每个构造 blogPostView 的调用方都得把它穿进去。
	"postenhance": func() template.JS { return template.JS(blogPostEnhanceJS) },
	// tocnodes hands the outline tree to the recursive tocnode template together with the panel's
	// fold state. A {{define}}d template cannot see `$`, so the one value the recursion needs from
	// the page has to travel inside the data.
	//
	// tocnodes 把大纲树与面板的折叠状态一起交给递归的 tocnode 模板。{{define}} 模板看不到 `$`，
	// 因此递归需要的那个来自页面的值必须随数据一起传。
	"tocnodes": func(groups []tocGroup, folded bool) []*tocNodeView {
		roots := make([]*tocGroup, len(groups))
		for i := range groups {
			roots[i] = &groups[i]
		}
		return tocNodeViews(roots, !folded)
	},
	// tablesjs is the table shell: horizontal scroll for wide tables, wrapping for narrow ones, and
	// the fullscreen comparison layer. It is its own script because page notes have tables too and
	// the article page's citation card has nothing to do with them.
	//
	// tablesjs 是表格外壳：宽表横滚、窄表折行，以及全屏对照层。它单独成脚本，因为页面笔记也有表格，
	// 而文章页的引文卡与它们毫无关系。
	"tablesjs": func() template.JS { return template.JS(blogTableEnhanceJS) },
	"themejs": func() template.JS {
		// Both halves travel together: the loader exists only to drive the three-state button that
		// the first half owns. Splitting them would put a 164 KB downloader on pages that never
		// render a button.
		//
		// 两半一起走：加载器的唯一用途是驱动前半段拥有的那个三态按钮。
		// 把它们拆开，会让从不渲染按钮的页面也背上 164 KB 的下载器。
		return template.JS(blogThemeScript + blogThemeLottieJS + blogImageLoaderJS)
	},
	// inkjs is the loading overlay, and it belongs in <head> rather than at the end of <body>.
	//
	// It is a separate function from themejs because the two have different audiences: themejs runs
	// on the error page too (it needs the theme, it has no top bar), while the overlay is deliberately
	// absent there — a loading screen in front of a 404 is pure delay. Only the five reading templates
	// call this one.
	//
	// Why <head> at all: the overlay has to be on screen at the first painted frame. Injected at the
	// end of <body> it arrives after the browser has already painted the bare page, which is what the
	// owner reported as "no loading animation on entry" — the animation existed, it simply started
	// a second and a half too late to be seen behind a white page.
	//
	// inkjs 是加载遮罩，它属于 <head> 而不是 <body> 末尾。
	//
	// 它与 themejs 分成两个函数，因为两者的受众不同：themejs 在错误页上也要跑
	// （它需要主题，但没有顶栏），而遮罩在那里是刻意缺席的 —— 在 404 前面放加载画面是纯粹的拖延。
	// 只有五个阅读模板会调用这一个。
	//
	// 为什么要放进 <head>：遮罩必须在第一个被绘制的帧上就在屏幕上。
	// 注入到 <body> 末尾时，它抵达的时候浏览器已经把光秃秃的页面画出来了，
	// 而那正是站主报的「入站时没有加载动画」—— 动画本身存在，只是晚了一秒半才出现，
	// 完全被一张白页挡住。
	"inkjs": func() template.JS {
		return template.JS(blogWarpJS())
	},
	// mailjs drives the 邮箱 pill: hover shows the address, click copies it.
	//
	// A template function for the same reason as themejs — it is needed by exactly one template
	// today, but a second page that shows contact pills must not need a new view field to get it.
	// It is separate from inkjs because it is page-specific: the article page has no pills.
	//
	// mailjs 驱动「邮箱」药丸：悬停显示地址，点击复制。
	//
	// 做成模板函数的原因与 themejs 相同——今天只有一个模板需要它，但以后第二个展示联系药丸的页面
	// 不该为了它新增一个 view 字段。它与 inkjs 分开，因为它是页面专属的：文章页没有药丸。
	"mailjs": func() template.JS {
		return template.JS(blogMailPillJS())
	},
	// 友链 3D 动画五份资产的内容哈希版本号与完整 URL。
	"warpFlightVer":       func() string { return blogWarpFlightVer },
	"threeOceanVer":       func() string { return blogThreeOceanVer },
	"oceanCloudsVer":      func() string { return blogOceanCloudsVer },
	"oceanSeaVer":         func() string { return blogOceanSeaVer },
	"oceanRaysVer":        func() string { return blogOceanRaysVer },
	"warpFlightAssetURL":  func() template.JS { return template.JS(strconv.Quote(blogWarpFlightURL + "?v=" + blogWarpFlightVer)) },
	"threeOceanAssetURL":  func() template.JS { return template.JS(strconv.Quote(blogThreeOceanURL + "?v=" + blogThreeOceanVer)) },
	"oceanCloudsAssetURL": func() template.JS { return template.JS(strconv.Quote(blogOceanCloudsURL + "?v=" + blogOceanCloudsVer)) },
	"oceanSeaAssetURL":    func() template.JS { return template.JS(strconv.Quote(blogOceanSeaURL + "?v=" + blogOceanSeaVer)) },
	"oceanRaysAssetURL":   func() template.JS { return template.JS(strconv.Quote(blogOceanRaysURL + "?v=" + blogOceanRaysVer)) },
}

// Blog templates. Everything is rendered on the server, so the pages work with JavaScript
// disabled and are indexable — the opposite trade-off from the native share page, which is a
// client-rendered SPA.
//
// 博客模板。全部内容在服务端渲染，因此页面在禁用 JavaScript 时依然可用、并能被搜索引擎收录
// ——这与原生分享页（客户端渲染的 SPA）正好相反。

// tocEntry is one heading in the right-hand outline.
// tocEntry 右侧大纲中的一个标题。
type tocEntry struct {
	// ID is the anchor the heading element itself carries: the stable slug generated from its
	// text (`1-牙发育异常`), or `b-<id>` when the author put a block id on the heading.
	//
	// It is read back out of the rendered HTML rather than recomputed, so the outline and the
	// body cannot disagree. The characters are Chinese here, and html/template percent-encodes
	// them inside the href (`#1-%e7%89%99...`); the browser decodes the fragment before matching
	// it against the element, and the scroll-spy decodes it explicitly before calling
	// getElementById. Both sides therefore address the same element.
	//
	// ID 是标题元素自身携带的锚点：由标题文本生成的稳定 slug（`1-牙发育异常`），
	// 或者作者在标题上写了块 id 时的 `b-<id>`。
	//
	// 它是从渲染后的 HTML 里回读的，而不是重新计算，因此大纲与正文不可能不一致。
	// 这里的字符是中文，html/template 会在 href 里把它们百分号编码（`#1-%e7%89%99...`）；
	// 浏览器在匹配元素之前会解码片段，而滚动高亮在调用 getElementById 之前显式解码。
	// 于是两侧指向的是同一个元素。
	ID    string
	Text  string
	Level int
	// ParentID is the anchor of the enclosing h2. Empty when the heading is a top-level one, or
	// when the outline was produced before parents were tracked — the grouping below falls back to
	// "nearest preceding h2" in that case, so the outline never loses a heading.
	//
	// ParentID 是所属 h2 的锚点。顶层标题为空；大纲在还没有父级信息时产出也为空——
	// 下面的分组会退回「最近的前一个 h2」，因此大纲不会漏掉任何标题。
	ParentID string
	// IsRefsSection marks the closing 延伸串联与站内参考 heading. The outline draws it apart from
	// the body's own sections, and the article script turns its list into a citation card.
	//
	// IsRefsSection 标记文末的「延伸串联与站内参考」。大纲把它与正文自己的小节区分开，
	// 文章脚本则把它后面的列表变成一张引文卡。
	IsRefsSection bool
}

// blogTOCShouldFold reports whether an outline has nested sub-headings that should start folded.
//
// Folding is now keyed to heading hierarchy rather than a length threshold: whenever the outline
// produces at least one group with children, the TOC starts folded to the highest heading level.
// Flat outlines (no sub-headings) have nothing to fold and stay open.
//
// blogTOCShouldFold 判断大纲是否存在需要默认折叠的子标题层级。
//
// 折叠现在取决于标题层级而非长度阈值：只要大纲产生至少一个带子级的组，目录就默认折叠到最高标题层级。
// 扁平大纲（没有子标题）无物可折，保持展开。
func blogTOCShouldFold(items []tocEntry) bool {
	for _, g := range blogTOCTree(items) {
		if len(g.Children) > 0 {
			return true
		}
	}
	return false
}

// tocGroup is one heading with the headings that belong under it.
//
// It is recursive: an h2 owns its h3s, and an h3 owns its h4s. A leaf has no Children, which is
// exactly the condition the template uses to decide whether to draw a fold caret — an empty caret
// that folds nothing is worse than no caret at all.
//
// tocGroup 是一个标题以及属于它下面的标题。
//
// 它是递归的：h2 拥有它的 h3，h3 拥有它的 h4。叶子没有 Children，这正是模板用来判断是否画折叠箭的
// 条件——一个什么都不折的空箭头，比没有箭头更糟。
type tocGroup struct {
	Entry    tocEntry
	Children []*tocGroup
}

// blogTOCGroups folds a flat outline into a tree.
//
// The outline arrives flat because that is what a scroll-spy wants. The panel, however, has to
// show a caret per section and collapse a whole branch at once, which needs the nesting. Doing it
// here rather than in the template keeps the markup to one recursive loop and makes the fallback
// testable.
//
// A heading deeper than h2 attaches to ParentID when that anchor is known, and otherwise to the
// nearest preceding h2 — a heading with no parent is still shown, never dropped.
//
// The nodes are heap-allocated rather than taken as addresses inside a slice: appending to a
// slice reallocates it, and every pointer stored in byID would then point at a stale copy of the
// node it claims to name. That bug shows up as an outline that silently loses its third level.
//
// blogTOCGroups 把扁平大纲折成树。
//
// 大纲是扁平的，因为滚动高亮需要的正是扁平列表；而面板要给每个小节一个折叠箭、并且整枝收起，
// 这需要层级。放在这里而不是模板里，使标记只剩一个递归循环，也让兜底逻辑可以被测试。
//
// 比 h2 更深的标题在父锚点已知时挂到 ParentID 上，否则挂到最近的前一个 h2——
// 没有父级的标题仍然显示，绝不会被丢掉。
//
// 节点在堆上单独分配，而不是取切片内元素的地址：向切片追加会重新分配，那时 byID 里存的每个指针
// 都指向它声称指向的节点的陈旧副本。那个 bug 的表现是大纲静静地丢掉第三层。
// tocNodeView is one outline node dressed for the template: the entry, its children, and the
// fold state it should be rendered with.
//
// It exists because a {{define}}d template loses `$`: the recursive loop cannot reach the page's
// TOCFold flag, and smuggling it through a global would make two panels on one page share a state
// they do not share. The conversion happens once, in Go, where both values are in scope.
//
// tocNodeView 是给模板用的一个目录节点：条目、子节点，以及它该以什么折叠状态渲染。
//
// 之所以需要它，是因为 {{define}} 的模板会丢掉 `$`：递归循环拿不到页面的 TOCFold 标志，
// 而用全局变量夹带它，会让同一页上的两个面板共享一个它们并不共享的状态。转换在 Go 里一次完成，
// 两个值都在作用域内。
type tocNodeView struct {
	Entry    tocEntry
	Children []*tocNodeView
	Open     bool
}

// tocNodeViews converts the outline tree for rendering. open is !TOCFold: a folded outline renders
// every branch closed, an unfolded one renders every branch open.
//
// tocNodeViews 把大纲树转换为渲染用的形式。open 即 !TOCFold：折叠的大纲每枝都渲染为收起，
// 未折叠的每枝都渲染为展开。
func tocNodeViews(groups []*tocGroup, open bool) []*tocNodeView {
	if len(groups) == 0 {
		return nil
	}
	out := make([]*tocNodeView, 0, len(groups))
	for _, g := range groups {
		if g == nil {
			continue
		}
		out = append(out, &tocNodeView{
			Entry:    g.Entry,
			Children: tocNodeViews(g.Children, open),
			Open:     open,
		})
	}
	return out
}

func blogTOCGroups(items []tocEntry) []tocGroup {
	roots := blogTOCTree(items)
	if len(roots) == 0 {
		return nil
	}
	// The top level is returned by value so the view structs keep a plain slice; the children stay
	// pointers because the tree is recursive and a value slice cannot hold itself.
	//
	// 顶层按值返回，使视图结构体保持一个普通切片；子节点仍是指针，因为树是递归的、值切片装不下自己。
	out := make([]tocGroup, len(roots))
	for i, r := range roots {
		out[i] = *r
	}
	return out
}

// blogTOCTree is the recursive builder behind blogTOCGroups.
// blogTOCTree 是 blogTOCGroups 背后的递归构造器。
func blogTOCTree(items []tocEntry) []*tocGroup {
	if len(items) == 0 {
		return nil
	}
	// Determine the highest heading level actually present (capped at 2 so an H1 in the body
	// still treats H2 as a top-level section). Every heading at that level becomes a top-level
	// root: an article whose highest heading is H3 keeps all its H3s at top level with their H4s
	// folded underneath, and an orphan leading H3 before the first H2 still stays visible.
	//
	// 先找出大纲里实际出现的最高标题层级（封顶为 2，使正文里的 H1 仍让 H2 作为顶层小节）。
	// 该层级的每个标题都成为顶层根：最高只有 H3 的文章会把全部 H3 留在顶层、H4 收在下面；
	// 首个 H2 之前孤立的 H3 也仍然可见。
	minLevel := 0
	for _, it := range items {
		if it.Level <= 2 {
			minLevel = 2
			break
		}
		if minLevel == 0 || it.Level < minLevel {
			minLevel = it.Level
		}
	}
	if minLevel == 0 {
		minLevel = 2
	}

	groups := make([]*tocGroup, 0, len(items))
	byID := make(map[string]*tocGroup, len(items))
	stack := make([]*tocGroup, 0, 4)

	attach := func(parent *tocGroup, it tocEntry) *tocGroup {
		n := &tocGroup{Entry: it}
		parent.Children = append(parent.Children, n)
		if it.ID != "" {
			byID[it.ID] = n
		}
		return n
	}

	for _, it := range items {
		// The closing reference section is recognised by its text, not by a flag the outline may or
		// may not have set: the heading is authored in the note, so the text is the only thing that
		// is always present. A flag from the outline wins when it is there.
		//
		// 文末参考区按文字识别，而不是靠大纲可能设也可能没设的标记：那个标题是作者写在笔记里的，
		// 文字是唯一一定存在的东西。大纲给了标记时以标记为准。
		if !it.IsRefsSection && strings.Contains(it.Text, "延伸串联与站内参考") {
			it.IsRefsSection = true
		}
		for len(stack) > 0 && stack[len(stack)-1].Entry.Level >= it.Level {
			stack = stack[:len(stack)-1]
		}
		if it.Level <= minLevel {
			n := &tocGroup{Entry: it}
			groups = append(groups, n)
			if it.ID != "" {
				byID[it.ID] = n
			}
			stack = append(stack, n)
			continue
		}
		var parentNode *tocGroup
		if it.ParentID != "" {
			if p, ok := byID[it.ParentID]; ok && p.Entry.Level < it.Level {
				parentNode = p
			}
		}
		if parentNode == nil && len(stack) > 0 && stack[len(stack)-1].Entry.Level < it.Level {
			parentNode = stack[len(stack)-1]
		}
		if parentNode == nil {
			n := &tocGroup{Entry: it}
			groups = append(groups, n)
			if it.ID != "" {
				byID[it.ID] = n
			}
			stack = append(stack, n)
			continue
		}
		n := attach(parentNode, it)
		stack = append(stack, n)
	}
	return groups
}

// blogHomeView is the data bound to the blog home template.
// blogHomeView 绑定到博客首页模板的数据。
type blogHomeView struct {
	Title     string
	SiteName  string
	Indexable bool
	CSS       template.CSS
	Stats     *dto.BlogStatsDTO
	Tags      []*dto.BlogTagDTO
	Entries   []*dto.BlogEntryDTO
	Nav       []dto.BlogNavNode
	// Page-note entry points for the top bar. See blogPostView.Pages.
	// 顶栏的页面笔记入口。说明见 blogPostView.Pages。
	Pages []dto.BlogNavPageDTO
	// HasShelf shows the 资料 entry. True only when the shelf manifest lists something: an entry
	// leading to an empty shelf is the same apology an empty 热门 block would be.
	//
	// HasShelf 决定是否显示「资料」入口。只有在书目里确实有东西时为真：
	// 一个通往空书架的入口，与一个空的「热门」区块是同一种道歉。
	HasShelf   bool
	ActiveSlug string
	GraphSVG   template.HTML
	GraphNote  string
	Truncated  bool
	Activity   *dto.BlogActivityDTO
	ShowGraph  bool
	AskEnabled bool
	// Visits is the run-total visit count, shown as the dashboard's seventh figure.
	// Visits 是累计访问次数，作为仪表盘的第七个数字显示。
	Visits int64
	// Hot is the popular list: articles with at least one like, most-liked first, five at most.
	// It is empty when nothing has been liked, and the template omits the block entirely then.
	//
	// Hot 是热门列表：至少有一个赞的文章，赞多的在前，最多五条。
	// 没有任何赞时它是空的，此时模板整块省略。
	Hot []*dto.BlogHotItemDTO
	// ReactionJS carries the count-up for the dashboard's seven figures. The interaction-bar half
	// of the script returns early on this page, because there is no bar here.
	//
	// ReactionJS 承载仪表盘七个数字的滚动。脚本里属于互动条的那一半在这个页面上会提前返回，
	// 因为这里没有互动条。
	ReactionJS template.JS
	// EntriesJSON carries the same entries as a compact JSON array, for the two client-rendered
	// views. The cover grid and the wheel need the same fields the list already renders, and
	// rendering that markup twice would add roughly 200 KB to a page that is already 446 KB;
	// this array is about 30 KB.
	//
	// EntriesJSON 以紧凑 JSON 数组承载同一批条目，供两个客户端渲染的视图使用。
	// 封面网格与同心轮需要的字段和列表已经渲染的完全一样，而把那套标记再渲染一遍，
	// 会让一个本已 446 KB 的页面再长出约 200 KB；这个数组只有约 30 KB。
	EntriesJSON template.JS
	// WarpJS carries the warp transition. The home page uses it to leave; every page uses it to
	// fade in when it was reached through the warp.
	//
	// WarpJS 承载穿越过渡。首页用它离开；每个页面用它在自己是经由穿越抵达时渐显。
	WarpJS template.JS
	// ParticlesJS is the ambient field behind the home page, and ParticlesCfg its configuration.
	//
	// The count in that configuration is the number of published notes: the field is a picture of
	// how much is in the blog, and it changes when a note is shared or unshared. It is serialised
	// with encoding/json rather than assembled in the template, for the same reason the reaction
	// config is.
	//
	// ParticlesJS 是首页背后的环境粒子场，ParticlesCfg 是它的配置。
	//
	// 配置里的数量等于已发布笔记数：这片场是「博客里有多少东西」的一张图，
	// 它会随着分享或取消分享而变化。它用 encoding/json 序列化而不是在模板里拼装，
	// 理由与互动条的配置相同。
	ParticlesJS  template.JS
	ParticlesCfg template.JS

	// Discovery / SEO. Canonical and FeedURL are absolute URLs; JSONLD is serialised by the
	// caller so the template performs no encoding of its own.
	// 发现能力 / SEO。Canonical 与 FeedURL 是绝对地址；JSONLD 由调用方序列化，
	// 模板自身不做任何编码。
	Canonical   string
	Description string
	FeedURL     string
	JSONLD      template.JS
	// OGImage is the absolute address of the link-preview picture. Every page now has one: when
	// the note declares no cover, the site's generated brand card stands in.
	//
	// OGImage 是链接预览图片的绝对地址。现在每个页面都有：笔记没有声明封面时，由站点生成的
	// 品牌卡替代。
	OGImage string
	// 备案号：空表示不渲染那一行。见 config.BlogConfig.ICP。
	ICP     string
	MPS     string
	MPSCode string
}

// blogPostView is the data bound to the article template.
// blogPostView 绑定到文章模板的数据。
type blogPostView struct {
	Title     string
	SiteName  string
	Indexable bool
	CSS       template.CSS
	Nav       []dto.BlogNavNode
	// Pages are the page-note entry points shown in the top bar. They are not part of Nav
	// because the tree is the folder structure of articles, and a page has no folder position.
	//
	// Pages 是顶栏里的页面笔记入口。它们不属于 Nav，因为目录树是文章按文件夹的组织方式，
	// 而页面不属于任何文件夹位置。
	Pages []dto.BlogNavPageDTO
	// HasShelf shows the 资料 entry. See blogHomeView.HasShelf.
	// HasShelf 决定是否显示「资料」入口。见 blogHomeView.HasShelf。
	HasShelf   bool
	ActiveSlug string
	PostTitle  string
	PostPath   string
	// PostCover is the article hero, filled only for absolute cover references. See
	// dto.BlogPostDTO.Cover for why a local attachment is not resolved here.
	//
	// PostCover 是文章 hero，仅对绝对的封面引用填充。
	// 本地附件为何不在这里解析，见 dto.BlogPostDTO.Cover。
	PostCover *dto.BlogCoverDTO
	PostMeta  []string
	// Audio is non-nil when this article has a generated reading. The template renders the
	// one-line entry; the player fetches the sentence timings on first click.
	//
	// Audio 非空表示这篇文章已有生成好的朗读。模板只渲染那一行入口；逐句时间轴由播放器在
	// 首次点击时按需拉取。
	Audio *blogPostAudioView
	Body  template.HTML
	TOC   []tocEntry
	// TOCGroups is the same outline folded into h2 branches, for the panel that draws a caret per
	// section. TOCFold says whether that panel starts with the h3/h4 rows collapsed.
	//
	// TOCGroups 是同一份大纲折成的 h2 分支，供带折叠箭的面板使用。
	// TOCFold 说明那个面板是否默认把 h3/h4 收起。
	TOCGroups []tocGroup
	TOCFold   bool
	// Breadcrumbs replaces the raw vault path in the article head. It is built from the folder
	// path and always ends with this article, so the last crumb is not a link.
	//
	// Breadcrumbs 取代文章头部直接暴露的仓库路径。它由目录路径生成，末尾总是本文，
	// 因此最后一级不是链接。
	Breadcrumbs []service.BlogBreadcrumb
	Tags        []string
	AskEnabled  bool

	// Prev / Next are the neighbouring articles in the sidebar's own order. Nil at the two ends,
	// on purpose — see blogNavSiblings. A `Next` that leaves the folder carries IsCrossSection and
	// SectionName, so the template can say the section is finished instead of presenting the jump
	// as an ordinary "next page".
	//
	// Prev / Next 是侧栏顺序里的前后两篇。两端为空是刻意的——见 blogNavSiblings。
	// 一个离开本目录的 `Next` 带着 IsCrossSection 与 SectionName，模板因此能说「本专栏读完了」，
	// 而不是把这次跳转当作普通的「下一篇」。
	Prev *blogSibling
	Next *blogSibling

	// Discovery / SEO. Canonical and FeedURL are absolute URLs; JSONLD is serialised by the
	// caller so the template performs no encoding of its own.
	// 发现能力 / SEO。Canonical 与 FeedURL 是绝对地址；JSONLD 由调用方序列化，
	// 模板自身不做任何编码。
	Canonical   string
	Description string
	FeedURL     string
	JSONLD      template.JS
	// OGImage is the absolute address of the picture a link preview shows. It is never empty:
	// an article without a cover falls back to the site's generated card.
	//
	// OGImage 是链接预览所示图片的绝对地址。它永不为空：没有封面的文章回退到站点生成的卡片。
	OGImage string

	// HasMath is true when the rendered body contains a formula. MathJax is a ~200 KB script,
	// so it is only referenced from articles that actually need it.
	// HasMath 在渲染后的正文含公式时为真。MathJax 是约 200 KB 的脚本，
	// 因此只从真正需要的文章里引入。
	HasMath bool

	// Local neighbourhood graph. ShowLocalGraph is false when the graph is disabled, when the
	// note has no neighbours, or when the article is not in the published set — the card is
	// then omitted entirely rather than shown empty.
	// 局部邻域图。ShowLocalGraph 在图谱被关闭、该笔记没有邻居、或文章不在已发布集合中时为假——
	// 此时整个卡片被省略，而不是显示一个空壳。
	ShowLocalGraph  bool
	LocalGraphSVG   template.HTML
	LocalGraphNote  string
	LocalGraphDepth int

	// GraphDataByDepth holds one data island per local depth, keyed by depth. The slider swaps
	// between them; none of them needs a request.
	// GraphDataByDepth 按深度保存局部数据岛。滑块在它们之间切换，都不需要请求。
	GraphDataByDepth map[int]template.JS
	// GraphDepths lists the depths actually present, in order, so the slider's range reflects
	// what exists rather than a constant that a sparse graph might not fill.
	// GraphDepths 按顺序列出实际存在的深度，使滑块的范围反映真实存在的数据，
	// 而不是一个稀疏图可能填不满的常量。
	GraphDepths []int
	// The fullscreen layer's data is fetched from /blog/graph?scope=global&format=json on demand
	// rather than inlined, so there is no field for it here.
	// 浮层的数据按需从 /blog/graph?scope=global&format=json 获取而不是内联，因此这里没有对应字段。
	// GraphEngineJS is injected as template.JS: html/template would otherwise escape it in a
	// JavaScript context and break the code. It is the only script that touches the canvas — an
	// earlier second script replaced the canvas contents and destroyed the simulation's DOM.
	// GraphEngineJS 以 template.JS 注入：否则 html/template 会在 JavaScript 上下文中转义它并破坏代码。
	// 它是唯一接触画布的脚本——早先的第二个脚本会替换画布内容并摧毁模拟所在的 DOM。
	GraphEngineJS template.JS

	// PreviewJSON is a JSON island: the hover cards' data, already on the page so that a hover
	// never waits on the network. It is injected as template.JS because html/template would
	// otherwise escape the JSON into a string.
	// PreviewJSON 是一块 JSON 岛：悬停卡片的数据，已在页面上，因此悬停从不需要等网络。
	// 它以 template.JS 注入，否则 html/template 会把 JSON 转义成一个字符串。
	PreviewJSON template.JS
	PreviewJS   template.JS

	// ── Interaction bar ──────────────────────────────────────────────────────────────────
	// ── 互动条 ────────────────────────────────────────────────────────────────────────────
	// Like and Dislike are the stored tallies, and both are shown. The user asked for the dislike
	// count to be public; a count that is collected but withheld is worse than either alternative,
	// because it takes the signal and gives nothing back.
	//
	// Like 与 Dislike 是已存储的计数，两者都显示。用户要求把踩数公开；
	// 一个「收集了却扣着不给」的计数比两种做法都糟，因为它拿走了信号，什么也没给回来。
	Like    int64
	Dislike int64
	// Visits is the run-total for the whole blog, shown with the same count-up motion the
	// dashboard uses. It is deliberately not "this article's views": per-article view counts are
	// not stored, and deriving one from the access log would present a 30-day window as a total.
	//
	// Because the page itself is cached, this figure can lag by up to one cache period (ten
	// minutes) or until the next note write. That is the honest trade for a cacheable article:
	// the alternative was a synchronous counter write on every render, which made the page
	// uncacheable. The label already says 访问次数 rather than 阅读量 for the same reason — it
	// is a site-wide tally, not a live per-page meter.
	//
	// Visits 是整个博客的累计访问次数，以与仪表盘相同的数字滚动呈现。
	// 它刻意不是「本文浏览量」：逐篇浏览数并未存储，而从访问日志推导一个，
	// 等于把一个 30 天的窗口当作总数展示。
	//
	// 因为页面本身被缓存，这个数字最多滞后一个缓存周期（十分钟），或直到下一次笔记写入。
	// 这是一篇可缓存文章所付的诚实代价：另一种做法是每次渲染同步写一次计数，那会让页面无法缓存。
	// 标签写「访问次数」而不是「阅读量」也是同一理由——它是全站合计，不是逐页实时仪表。
	Visits int64
	// ReactionJS is the particle engine plus the interaction bar's behaviour, injected as
	// template.JS so html/template does not escape it.
	//
	// ReactionJS 是粒子引擎加互动条的行为，以 template.JS 注入以免 html/template 转义。
	ReactionJS template.JS
	// ReactionCfg is the script's configuration, serialised by the caller with encoding/json
	// rather than assembled in the template.
	//
	// Assembling it in the template would mean interpolating a slug — a string that comes from
	// the URL — into a JSON document by concatenation, which is how a quote in the wrong place
	// turns into broken JavaScript. encoding/json escapes it correctly for free.
	//
	// ReactionCfg 是脚本的配置，由调用方用 encoding/json 序列化，而不是在模板里拼装。
	//
	// 在模板里拼装意味着把一个来自 URL 的 slug 用字符串连接塞进 JSON 文档，
	// 而一个位置不对的引号就是这样变成坏掉的 JavaScript 的。
	ReactionCfg template.JS
	// ShareData is the JSON blob the share cards are drawn from, and ShareJS is the drawing
	// code. They are separate fields because the data has to be serialised by the caller
	// (the template must not re-encode it), while the script is one constant string.
	//
	// ShareData 是画分享卡用的 JSON，ShareJS 是绘制代码。两者分开：数据必须由调用方
	// 序列化（模板不该再做一次编码），而脚本是一个常量字符串。
	ShareData template.JS
	ShareJS   template.JS
	// DislikeBurst enables the dislike particle burst; ParticleCount is how many particles one
	// burst spawns. Both are settings because this blog gets opened in meetings and while
	// screen-sharing, where a brown burst is not always wanted.
	//
	// DislikeBurst 启用点踩的粒子喷发；ParticleCount 是一次喷发产生的粒子数。
	// 两者都是配置项，因为这个博客会在会议与投屏时被打开，那时棕色喷发并非总是合适。
	DislikeBurst  bool
	ParticleCount int
	// WarpJS carries the arriving half of the warp transition, which every page needs because a
	// reader may land on any of them after leaving the home page.
	//
	// WarpJS 承载穿越过渡中「抵达」的那一半；每个页面都需要它，
	// 因为读者离开首页后可能落到其中任何一个。
	WarpJS template.JS
	// 备案号：空表示不渲染那一行。见 config.BlogConfig.ICP。
	ICP     string
	MPS     string
	MPSCode string
}

// The sidebar renders a recursive folder tree using native <details>/<summary>. That gives
// collapse/expand and real nesting with no JavaScript at all, and the open state survives
// nothing — which is fine for a reading view.
//
// 侧栏用原生 <details>/<summary> 递归渲染目录树：无需任何 JavaScript 即可获得折叠/展开与
// 真正的层级嵌套。
// topnav renders the page-note entry points.
//
// It renders nothing at all when there is no page note — an empty <nav> would still take part in
// the flex layout and shift the breadcrumb.
//
// The "about" entry carries: that is what the warp transition binds its departing
// half to. It moved here from the right-hand card, which is gone — the top bar is now the only
// way into the résumé, so the transition follows the entry rather than the other way round.
//
// topnav 渲染页面笔记的入口。
//
// 没有页面笔记时它什么都不输出：一个空的 <nav> 仍会参与弹性布局，把面包屑挤偏。
//
// "about" 那一条带：穿越过渡的「出发」那一半绑的就是它。
// 它从右栏那张卡片迁到这里，卡片已经撤掉——顶栏现在是通往简历的唯一入口，
// 所以过渡跟着入口走，而不是让入口迁就过渡。
// The subscribe entry sits after the shelf link, per the owner's call that function entries come
// last. It is conditional on the same two fields the <link rel="alternate"> uses, because
// blog.indexable=false makes /blog/rss.xml answer 404 — an entry point that leads to an error page
// is worse than no entry point.
//
// The icon is inlined rather than referenced, so the mobile variant (icon only) needs no extra
// request and no font.
//
// 订阅入口排在资料之后，遵循「功能入口放在最后」的决定。它依赖与 <link rel="alternate">
// 相同的两个字段，因为 blog.indexable=false 会让 /blog/rss.xml 返回 404 ——
// 一个通往错误页的入口比没有入口更糟。
//
// 图标内联而不是引用，使移动端的纯图标形态不需要额外请求，也不需要字体。
const blogTopNav = `
{{define "topnav"}}{{if or .Pages .HasShelf .FeedURL}}<nav class="topnav">{{/* 图谱是一级入口，与「关于」「资料」并列，并且排在最前：
    读者打开一条顶栏时，先想知道的是这些笔记怎么连在一起。
    The graph is a first-class entry beside the page notes and comes first: the question a reader
    arrives with is how these notes connect. */}}<a href="/blog/graph">图谱</a><a href="/blog/quiz">刷题</a>{{range .Pages}}<a href="{{.URL}}"{{if eq .Alias "about"}}{{end}}>{{.Title}}</a>{{end}}{{if .HasShelf}}<a href="/blog/shelf">资料</a>{{end}}{{if and .Indexable .FeedURL}}<button type="button" class="topnav-feed" data-feed="{{.FeedURL}}" aria-label="订阅《{{.SiteName}}》"><svg class="topnav-feed-icon" width="14" height="14" viewBox="0 0 16 16" aria-hidden="true" focusable="false"><path d="M2.002 2.725a.75.75 0 0 1 .797-.699C8.79 2.42 13.58 7.21 13.974 13.201a.75.75 0 0 1-1.497.098 10.502 10.502 0 0 0-9.776-9.776.747.747 0 0 1-.7-.798ZM2.84 7.05h-.002a7.002 7.002 0 0 1 6.113 6.111.75.75 0 0 1-1.49.178 5.503 5.503 0 0 0-4.8-4.8.75.75 0 0 1 .179-1.489ZM2 13a1 1 0 1 1 2 0 1 1 0 0 1-2 0Z"/></svg><span class="topnav-feed-text">订阅</span></button>{{end}}</nav>{{end}}{{end}}`

// blogFooterLegal is the shared filing-number block.
//
// 备案号来自配置（blog.icp / blog.mps），空值渲染为空字符串 ——
// 开源仓库里不带任何真实备案号，部署者在 config.yaml 填自己的。
//
// 链接说明：ICP 指向工信部备案系统；公安备案指向官方查询页，带 code 时直接定位到本站记录。
const blogFooterLegal = `
{{define "footer-legal"}}{{if .ICP}}<div class="footer-legal"><a href="https://beian.miit.gov.cn/" target="_blank" rel="noopener noreferrer nofollow">{{.ICP}}</a></div>{{end}}{{if .MPS}}<div class="footer-legal"><a href="https://beian.mps.gov.cn/#/query/webSearch{{if .MPSCode}}?code={{.MPSCode}}{{end}}" target="_blank" rel="noopener noreferrer nofollow">{{.MPS}}</a></div>{{end}}{{end}}`

const blogNavTree = `
{{define "navnode"}}{{if .Children}}<details class="nav-folder"{{if le .Depth 1}} open{{end}}>
<summary class="nav-head">
<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4 20h16a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13c0 1.1.9 2 2 2Z"/></svg>
<span class="nav-name">{{.Name}}</span><span class="count">{{.Count}}</span>
</summary>
<div class="nav-children">{{range .Children}}{{template "navnode" .}}{{end}}</div>
</details>{{else}}<a class="nav-item{{if .Active}} on{{end}}" href="/blog/{{.Slug}}" title="{{.Name}}">{{.Name}}</a>{{end}}{{end}}`

// blogNavPartial is the sidebar shell; the tree inside is rendered by the "navnode" template.
// blogNavPartial 是侧栏外壳，其中的树由 "navnode" 模板递归渲染。
const blogNavPartial = `
<aside class="panel sticky nav aside">
  <div class="nav-title">目录</div>
  <!-- 图谱是一级入口，与文章树并列。
       它排在最上面而不是最下面：读者打开这张抽屉时，第一个想问的是「这些笔记怎么连在一起」，
       而一列文章标题回答不了这个问题。

       The graph is a first-class entry beside the article tree. It sits at the top because the first
       question a reader has when opening this drawer is how the notes connect, and a column of
       article titles does not answer it. -->
  <a class="nav-graph" href="/blog/graph"><svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="m7.775 3.275 1.25-1.25a3.5 3.5 0 1 1 4.95 4.95l-2.5 2.5a3.5 3.5 0 0 1-4.95 0 .751.751 0 0 1 .018-1.042.751.751 0 0 1 1.042-.018 1.998 1.998 0 0 0 2.83 0l2.5-2.5a2.002 2.002 0 0 0-2.83-2.83l-1.25 1.25a.751.751 0 0 1-1.042-.018.751.751 0 0 1-.018-1.042Zm-4.69 9.64a1.998 1.998 0 0 0 2.83 0l1.25-1.25a.751.751 0 0 1 1.042.018.751.751 0 0 1 .018 1.042l-1.25 1.25a3.5 3.5 0 1 1-4.95-4.95l2.5-2.5a3.5 3.5 0 0 1 4.95 0 .751.751 0 0 1-.018 1.042.751.751 0 0 1-1.042.018 1.998 1.998 0 0 0-2.83 0l-2.5 2.5a1.998 1.998 0 0 0 0 2.83Z"/></svg><span>图谱</span></a>
  {{if .Nav}}
    {{range .Nav}}{{template "navnode" .}}{{end}}
  {{else}}
    <div class="nav-empty">还没有公开的笔记</div>
  {{end}}
</aside>
<script>
/* 记住目录树的展开状态。

   服务端把前两级默认展开（见 BlogNavNode.Depth），那是无 JavaScript 时的行为。
   这段脚本在此之上只做一件事：把读者显式改动过的文件夹存下来，下次导航时还原。
   于是「展开某个栏目 -> 点进文章 -> 返回」之后，那个栏目仍然是展开的。

   只存读者改过的那些，不存整棵树的快照：新增的文件夹仍按默认展开，
   不会被一份陈旧快照错误地保持折叠。

   标识用 DOM 位置（所有 .nav-folder 的出现序号），不用文件夹名 ——
   同名文件夹在不同层级很常见，用名字会互相串改。 */
(function () {
  var KEY = 'fns:nav:state';
  var folders = document.querySelectorAll('.nav-folder');
  if (!folders.length) { return; }

  var saved = {};
  try { saved = JSON.parse(localStorage.getItem(KEY) || '{}') || {}; } catch (e) { saved = {}; }

  var write = function () {
    try { localStorage.setItem(KEY, JSON.stringify(saved)); } catch (e) { /* 存不下就算了 */ }
  };

  Array.prototype.forEach.call(folders, function (el, i) {
    var k = String(i);
    // 还原读者上次的选择。没有记录时保留服务端给的默认。
    if (Object.prototype.hasOwnProperty.call(saved, k)) {
      el.open = saved[k] === 1;
    }
    el.addEventListener('toggle', function () {
      saved[k] = el.open ? 1 : 0;
      write();
    });
  });
})();
</script>`

// blogHomeTmpl is the card page. Its markup lives in blog_templates_redesign.go so the three
// redesigned pages share one set of partials instead of three copies of the same head.
//
// blogHomeTmpl 是名片页。它的标记放在 blog_templates_redesign.go 里，
// 使三个改版页面共用一套片段，而不是三份相同的 head。
var blogHomeTmpl = blogCardTmpl

var blogPostTmpl = template.Must(template.New("blog-post").Funcs(blogAssetFuncs).Parse(blogFooterLegal + `{{define "tocnode"}}<div class="toc-grp{{if .Children}} has-sub{{if .Open}} is-open{{end}}{{end}}" data-grp="{{.Entry.ID}}">{{if .Children}}<button type="button" class="toc-fold" data-toc-fold-btn aria-expanded="{{if .Open}}true{{else}}false{{end}}" aria-label="展开或收起「{{.Entry.Text}}」的小节"><svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M6.4 4.4a.75.75 0 0 1 1.06 0L11.6 8.6a.75.75 0 0 1 0 1.06l-4.14 4.14a.75.75 0 1 1-1.06-1.06L9.9 9.13 6.4 5.46a.75.75 0 0 1 0-1.06Z"/></svg></button>{{end}}<a href="#{{.Entry.ID}}" class="toc-h{{.Entry.Level}}{{if .Entry.IsRefsSection}} toc-refs{{end}}" data-level="{{.Entry.Level}}"{{if .Entry.ParentID}} data-parent="{{.Entry.ParentID}}"{{end}}{{if .Entry.IsRefsSection}} data-refs="1"{{end}}><span class="t">{{.Entry.Text}}</span></a>{{if .Children}}<div class="toc-sub">{{range .Children}}{{template "tocnode" .}}{{end}}</div>{{end}}</div>{{end}}<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<link rel="icon" type="image/svg+xml" href="/blog/icon.svg">
<link rel="apple-touch-icon" sizes="180x180" href="/blog/apple-touch-icon.png">
<script>{{themejs}}</script>
<script>{{inkjs}}</script>
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}}</title>
{{if not .Indexable}}<meta name="robots" content="noindex, nofollow">{{end}}
<meta name="theme-color" content="#eae9e3">
<meta name="description" content="{{.Description}}">
{{if .Canonical}}<link rel="canonical" href="{{.Canonical}}">{{end}}
{{if and .Indexable .FeedURL}}<link rel="alternate" type="application/rss+xml" title="{{.SiteName}}" href="{{.FeedURL}}">{{end}}
<meta property="og:title" content="{{.PostTitle}}">
<meta property="og:site_name" content="{{.SiteName}}">
<meta property="og:description" content="{{.Description}}">
<meta property="og:type" content="article">
{{if .Canonical}}<meta property="og:url" content="{{.Canonical}}">{{end}}
{{if .OGImage}}<meta property="og:image" content="{{.OGImage}}">{{end}}
<meta name="twitter:card" content="{{if .OGImage}}summary_large_image{{else}}summary{{end}}">
<meta name="twitter:title" content="{{.PostTitle}}">
<meta name="twitter:description" content="{{.Description}}">
{{if .OGImage}}<meta name="twitter:image" content="{{.OGImage}}">{{end}}
{{if .JSONLD}}<script type="application/ld+json">{{.JSONLD}}</script>{{end}}
{{if .HasMath}}<!-- Formulas stay readable as LaTeX without JavaScript; KaTeX replaces them only when
     this article actually carries math. The assets are shipped in the binary under
     /static/katex, so there is no external CDN dependency. -->
<link rel="stylesheet" href="/static/katex/katex.min.css?v=0.16.11">
<script defer src="/static/katex/katex.min.js?v=0.16.11"></script>
<script defer src="/static/katex/render.js?v=0.16.11"></script>{{end}}
<style>{{.CSS}}</style>
<noscript><style>
/* 无 JavaScript 时目录全部展开、折叠箭隐藏。
   服务端已经把长大纲的子树标成收起（data-toc-ready），而收起是脚本驱动的；
   脚本不跑时若不把这两条撑回来，一篇长讲义的后半段就从目录里消失了。

   Without JavaScript every subtree is expanded and the carets are hidden: the collapse is
   script-driven, and leaving it on would delete the second half of a long lecture from the outline. */
.toc-grp>.toc-sub{display:block!important}
.toc-fold{display:none!important}
/* 无 JavaScript 时宽表退回自己横滚。
   脚本会把每张表包进 .table-wrap（外层承载横滚与阴影）；没有脚本时表格仍是 .post-body 的直接子元素，
   而它的单元格最小宽度加起来可能超过卡片宽度。不退回横滚的话，html 的 overflow-x:clip
   会把右侧列直接裁掉——那正是 2026-12 之前的问题。 */
.post-body>table{display:block;overflow-x:auto}
</style></noscript>
</head>
<body class="is-post">
<div class="backdrop"></div>
<div class="shell">
  <header class="topbar"><div class="topbar-inner">
    <div class="brand">
      <a class="brand-mark" href="/blog" title="返回首页"><img src="/blog/icon-mark.svg" alt="" width="34" height="34"></a>
      <div style="min-width:0">
        <a class="brand-name" href="/blog">{{.SiteName}}</a>
        <div class="brand-sub">笔记</div>
      </div>
    </div>
    <div class="topbar-spacer"></div>
    {{template "topnav" .}}
    <button type="button" class="nav-search-btn" data-search-trigger aria-label="站内搜索">
      <svg class="nav-search-ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" aria-hidden="true"><circle cx="7" cy="7" r="4.4"/><path d="m10.4 10.4 3.1 3.1"/></svg>
      <span class="nav-search-k">⌘K</span>
    </button>
    ` + blogThemeBtnPartial + `
    <nav class="crumb"><a href="/blog">首页</a><span>/</span><b>{{.PostTitle}}</b></nav>
  </div></header>

  <div class="layout layout-post">
  <div class="fns-scrim" id="fns-scrim" hidden></div>
    {{template "nav" .}}
    <main class="content">
      <article class="card post">
        <a class="back-pill" href="/blog/all"><svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M7.78 12.53a.75.75 0 0 1-1.06 0L2.47 8.28a.75.75 0 0 1 0-1.06l4.25-4.25a.751.751 0 0 1 1.042.018.751.751 0 0 1 .018 1.042L4.81 7h7.44a.75.75 0 0 1 0 1.5H4.81l2.97 2.97a.75.75 0 0 1 0 1.06Z"/></svg>返回全部笔记</a>
        {{/* 正文页不渲染封面。封面只用于分享卡与列表卡片：文章页顶部那张大图是
                整页最重的视觉元素，而它出现在读者已经点进来之后——此时读者要的是正文，
                一张横幅只会把标题推下去。 */}}
        <h1 class="pt">{{.PostTitle}}</h1>
        {{if .Breadcrumbs}}
        <!-- Where this note lives, as a trail rather than as a raw vault path.
             The path used to sit in the meta line as plain text ("3-口腔修复学/第6章…"), which told
             the reader a filesystem fact and gave them nothing to click. The trail says the same
             thing in the site's own vocabulary and every level above the article is a link.

             这篇笔记在哪，用一条面包屑而不是一段原始仓库路径。
             那段路径以前作为纯文本摆在 meta 行里（「3-口腔修复学/第6章…」）：它告诉读者一个文件系统
             事实，却没给任何可点的东西。面包屑用站点自己的词汇说同一件事，且本文之上的每一级都是链接。 -->
        <nav class="post-crumbs" aria-label="位置">
          {{range .Breadcrumbs}}{{if .URL}}<a href="{{.URL}}">{{.Name}}</a><span class="pc-sep" aria-hidden="true">›</span>{{else}}<b>{{.Name}}</b>{{end}}{{end}}
        </nav>
        {{end}}
        <div class="post-meta">
          {{range .PostMeta}}<span>{{.}}</span>{{end}}
        </div>
        {{if .Audio}}
        <button type="button" class="listen-line" id="fns-listen" data-slug="{{.Audio.Slug}}" data-ready="{{if .Audio.Ready}}1{{else}}0{{end}}" data-src="{{.Audio.Src}}" data-timings="{{.Audio.Timings}}" data-text-hash="{{.Audio.TextHash}}">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 14v-2a8 8 0 0 1 16 0v2"/><path d="M4 14a2 2 0 0 1 2-2h1v6H6a2 2 0 0 1-2-2Z"/><path d="M20 14a2 2 0 0 0-2-2h-1v6h1a2 2 0 0 0 2-2Z"/></svg>
          <span>听全文</span>
        </button>
        {{end}}
        <div class="post-body">{{.Body}}</div>
        <!-- 正文增强：文末引文卡与宽对比表的外壳。
             放在正文之后、互动条之前，脚本在解析到这一行时就执行——不等到 DOMContentLoaded，
             因为那时正文已经画过一帧，卡片与横滚外壳的插入会被看成一整段跳动。

             Body enhancement: the closing citation card and the wide-table shell. It sits directly
             after the body so it runs while the parser is still here, not at DOMContentLoaded —
             by then the article has painted a frame and the insertion reads as a jump. -->
        <script>{{postenhance}}</script>
    <script>{{tablesjs}}</script>

        <!-- Interaction bar.
             Server-rendered, so the counts are in the page before any script runs and a reader
             without JavaScript still sees real numbers. The script only adds the burst, the
             count-up and the click behaviour.

             互动条。
             服务端渲染，因此计数在任何脚本运行之前就在页面里，没有 JavaScript 的读者看到的也是真实数字。
             脚本只增加粒子喷发、数字滚动与点击行为。 -->
        <div class="react" id="fns-react">
          <button type="button" class="react-btn" data-act="like" aria-pressed="false">
            <span class="react-ico" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M7 22V12l4.5-9a2.5 2.5 0 0 1 3.5 3l-1.2 4H19a2 2 0 0 1 2 2.4l-1.4 6A2 2 0 0 1 17.6 22Z"/><path d="M2 22V12h5"/></svg></span>
            <span class="react-n" data-n="like">{{.Like}}</span>
          </button>
          <button type="button" class="react-btn" data-act="dislike" aria-pressed="false">
            <span class="react-ico" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M17 2v10l-4.5 9a2.5 2.5 0 0 1-3.5-3l1.2-4H5a2 2 0 0 1-2-2.4l1.4-6A2 2 0 0 1 6.4 2Z"/><path d="M22 2v10h-5"/></svg></span>
            <span class="react-n" data-n="dislike">{{.Dislike}}</span>
          </button>
          <button type="button" class="react-btn react-share" data-act="share">
            <span class="react-ico" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 12v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8"/><path d="M16 6l-4-4-4 4"/><path d="M12 2v13"/></svg></span>
            <span data-label>分享</span>
          </button>
          <span class="react-spacer"></span>
          <span class="react-visits">
            <span class="react-visits-n" data-countup="{{.Visits}}">{{.Visits}}</span>
            <span class="react-visits-t">次访问</span>
          </span>
        </div>
        <script type="application/json" id="fns-react-cfg">{{.ReactionCfg}}</script>

        {{if or .Prev .Next}}
        <!-- Neighbouring notes, in the order the sidebar shows them. Two plain links: the
             departure transition's click interceptor picks them up, so they navigate in place.
             Rendered only when at least one neighbour exists, so a one-article blog does not
             carry an empty nav.

             相邻笔记，顺序与侧栏一致。两个普通链接：离场转场的点击拦截会接手，原地跳转。
             只在至少有一边存在时渲染，只有一篇文章的博客不会拖着一条空的导航。 -->
        <nav class="post-sib" aria-label="相邻笔记">
          {{if .Prev}}<a class="sib sib-prev" href="/blog/{{.Prev.Slug}}"><span class="sib-k">上一篇</span><strong class="sib-t">{{.Prev.Title}}</strong></a>{{else}}<span class="sib sib-empty" aria-hidden="true"></span>{{end}}
          {{if .Next}}<a class="sib sib-next{{if .Next.IsCrossSection}} sib-cross{{end}}" href="/blog/{{.Next.Slug}}"><span class="sib-k">{{if .Next.IsCrossSection}}本专栏已读完 · 前往下一专栏《{{.Next.SectionName}}》首篇{{else}}下一篇{{end}}</span><strong class="sib-t">{{.Next.Title}}</strong></a>{{else}}<span class="sib sib-empty" aria-hidden="true"></span>{{end}}
        </nav>
        {{end}}

        {{if .ShareData}}<script id=fns-share-data type=application/json>{{.ShareData}}</script>{{end}}
        <script>{{.ShareJS}}</script>
      </article>

      {{if .ShowLocalGraph}}
      <!-- Graph dock, collapsed by default.

           The open/close behaviour is a deliberate copy of the ask panel's, down to the
           timings: the pill fades out with scale(.9) translateY(6px) while the panel comes in
           from translateY(16px) scale(.975) over .44s cubic-bezier(.22,1,.36,1) with its
           transform-origin at the bottom-right, and the two cross over rather than swapping
           instantly. Consistency between two floating panels on the same page matters more than
           inventing a second motion vocabulary for the same gesture.

           图谱停靠区，默认收起。

           开合行为是对提问面板的刻意复制，连时序一起：胶囊以 scale(.9) translateY(6px) 淡出，
           同时面板以 translateY(16px) scale(.975) 在 .44s cubic-bezier(.22,1,.36,1) 内进场，
           变换原点在右下角，两者交叠而不是瞬间互换。
           同一页面上两个浮动面板保持一致，比给同一个手势发明第二套动效语言更重要。 -->
      <div id="graph-root">
        <button type="button" class="graph-fab" id="graph-fab" aria-expanded="false" aria-controls="graph-panel">
          <span class="graph-fab-ico" aria-hidden="true">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><circle cx="5" cy="6" r="2"/><circle cx="19" cy="6" r="2"/><circle cx="5" cy="18" r="2"/><circle cx="19" cy="18" r="2"/><path d="M7 7.5 10 10"/><path d="m14 10 3-2.5"/><path d="M7 16.5 10 14"/><path d="m14 14 3 2.5"/></svg>
          </span>
          <span class="graph-fab-txt">知识图谱</span>
        </button>

        <div class="graph-backdrop" id="graph-backdrop" hidden></div>

        <section class="graph-panel" id="graph-panel" role="dialog" aria-modal="false" aria-label="知识图谱" hidden>
          <div class="graphcard-tools">
            <label class="graphcard-depth" for="gc-depth">
              <span class="graphcard-depth-t">深度 <b id="gc-depth-v">{{.LocalGraphDepth}}</b></span>
              <input id="gc-depth" class="graphcard-slider" type="range" min="1" max="3" step="1"
                     value="{{.LocalGraphDepth}}" data-slug="{{.ActiveSlug}}"
                     aria-label="图谱深度" disabled>
            </label>
            <div class="graphcard-acts">
              <button type="button" class="graphcard-icon" id="gc-full" aria-label="全屏查看" title="全屏查看">
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><path d="M2 12h20"/><path d="M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10z"/></svg>
              </button>
              <button type="button" class="graphcard-icon" id="gc-expand" aria-label="放大" title="放大">
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M15 3h6v6"/><path d="M9 21H3v-6"/><path d="M21 3l-7 7"/><path d="M3 21l7-7"/></svg>
              </button>
              <button type="button" class="graphcard-icon" id="gc-collapse" aria-label="收起" title="收起">
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="m6 9 6 6 6-6"/></svg>
              </button>
            </div>
          </div>
          <div class="graph-wrap" id="graph-canvas">{{.LocalGraphSVG}}</div>
          <p class="graph-note">{{.LocalGraphNote}}</p>
        </section>

        <!-- Fullscreen layer. Its scale-in, backdrop blur and focus handling come from the
             existing .graphlayer rules, which were verified in an earlier stage; only the
             contents change — a second, larger d3 mount rather than a server SVG swap.

             全屏浮层。它的缩放进入、背景模糊与焦点处理沿用既有的 .graphlayer 规则
             （已在先前阶段验证过）；变的只是内容——第二次更大的 d3 挂载，而不是替换服务端 SVG。 -->
        <div class="graphlayer" id="graph-layer" hidden>
          <div class="graphlayer-panel">
            <div class="graphlayer-head">
              <span class="graphlayer-title" id="graph-layer-title">知识图谱</span>
              <button type="button" class="graphlayer-close" id="graph-layer-close" aria-label="关闭">
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>
              </button>
            </div>
            <div class="graphlayer-body" id="graph-layer-body"></div>
          </div>
        </div>
      </div>
      {{end}}
    </main>
{{if .ShowLocalGraph}}{{range $d := .GraphDepths}}<script type="application/json" id="graph-data-{{$d}}">{{index $.GraphDataByDepth $d}}</script>
{{end}}<script type="module" id="graph-engine">{{.GraphEngineJS}}</script>{{end}}
{{if .PreviewJSON}}<script type="application/json" id="link-previews">{{.PreviewJSON}}</script>
<script>{{.PreviewJS}}</script>{{end}}
{{if .ReactionJS}}<script>{{.ReactionJS}}</script>{{end}}

    <aside class="rail">
      <div class="panel sticky toc"{{if .TOCFold}} data-toc-fold="1"{{end}} data-toc-ready="1">
        <div class="nav-title">本页目录</div>
        {{if .TOCGroups}}
          <!-- One group per h2, with its h3/h4 rows inside. The caret is a sibling of the link rather
               than a child: a button inside an anchor is two controls in one hit area, and the anchor's
               own overflow:hidden would clip the caret anyway.

               每个 h2 一组，h3/h4 收在组里。折叠箭是链接的兄弟而不是子元素：
               把按钮放进锚点等于一个命中区里两个控件，而且锚点自己的 overflow:hidden 本来就会把它裁掉。 -->
          {{range tocnodes .TOCGroups .TOCFold}}{{template "tocnode" .}}{{end}}
        {{else}}
          <div class="toc-empty">本文无小节标题</div>
        {{end}}
      </div>
    </aside>
  </div>

  <footer class="footer">
    <div>由 <a href="https://obsidian.md" target="_blank" rel="noopener noreferrer">Obsidian</a> 提供内容支持</div>
    {{template "footer-legal" .}}
  </footer>
</div>
<!-- 回顶只有这一枚：顶部正中央、半透明磨砂的向上箭头。
     底部胶囊正上方那枚圆形进度环已按站主 2026-12-14 的决定彻底取消——它挡着正文最后一行字，
     而「读了多少」对读者没有「回到顶部」有用。 -->
<button type="button" class="to-top" id="fns-top" aria-label="回到顶部">
  <svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M8 3.5 3.5 8l.9.9L7.5 5.8V13h1V5.8l3.1 3.1.9-.9Z"/></svg>
</button>
<script>
/* 目录滚动高亮 —— 渐进增强：脚本不执行时目录链接仍可点击跳转。

   这里原有一段「图谱拖拽平移 + 滚轮缩放」的代码，它对本页容器里的 svg 施加 style.transform
   并自行接管 wheel 与 mousedown。它与 d3-zoom 抢同一组手势，而且 draw() 直接改 style.transform，
   会把 d3 的缩放抹掉 —— 读者拖动或滚动时，图看起来"卡住"或跳回原状。
   图谱的平移与缩放现在由 d3-zoom 独家负责（见 graph-engine）；这段代码已删除。 */
(function () {
  var toc = document.querySelector('.toc');
  var links = document.querySelectorAll('.toc a[href^="#"]');
  if (!links.length) { return; }
  var pairs = [];
  Array.prototype.forEach.call(links, function (a) {
    // The template percent-encodes the fragment (the headings are Chinese), so it has to be
    // decoded before it can be used as an element id. Without this every lookup missed and the
    // outline never highlighted anything.
    //
    // 模板对片段做了百分号编码（标题是中文），因此必须先解码才能当作元素 id 使用。
    // 少了这一步，每次查表都落空，目录永远不会高亮任何条目。
    var id = a.getAttribute('href').slice(1);
    try { id = decodeURIComponent(id); } catch (e) {}
    var el = document.getElementById(id);
    if (el) {
      pairs.push({ a: a, el: el, grp: a.closest ? a.closest('.toc-grp') : null });
    }
  });
  if (!pairs.length) { return; }

  // ── 顶栏两态 + 目录已读 ──────────────────────────────────────────
  //
  // 一个滚动监听同时喂三件事：顶栏进入「浮动」态、目录的已读标记、当前分支的展开。
  // 分成多个监听会让同一帧里读多次布局，而且判断阈值必须一致才有意义。
  //
  // 回顶按钮不在这里：它由 blogReadProgJS 统一驱动（含出现、让位与唤醒），
  // 那份脚本四种页面共用，并且和胶囊吃同一个 fns:dock-away 信号。
  //
  // One scroll listener feeds three things: the bar's floating state, the outline's read marks, and
  // which branch is open. Several listeners would read layout several times a frame, and the
  // thresholds have to agree for any of it to mean anything.
  //
  // The back-to-top button is NOT here: blogReadProgJS drives it (including appear, hide-and-wake),
  // is shared by all four page kinds, and follows the same fns:dock-away signal the capsule
  // dispatches.
  var bar = document.querySelector('.topbar');

  // The outline scrolls inside its own column, never with the document. Finding that box once is
  // what makes the follow-scroll below safe: the reader is scrolling the article, and the outline
  // must not move the page under their finger.
  //
  // The search starts at the panel itself, not at its parent: the .toc panel carries the sticky and
  // overflow rules, so it is the box that actually scrolls. In the mobile drawer those rules are
  // dropped and the walk continues up to .rail, which is then the scroller.
  //
  // 大纲在自己的那一栏里滚动，从不跟随文档。先找到那个盒子，下面的跟随滚动才是安全的：
  // 读者滚的是正文，大纲绝不能在他的手指下面挪动页面。
  //
  // 查找从面板本身开始，而不是从它的父节点：.toc 自己带着 sticky 与 overflow，
  // 因此真正滚动的就是它。在移动端抽屉里这些规则被撤掉，循环会继续走到 .rail，那时它才是滚动容器。
  function scrollBox(el) {
    var p = el;
    while (p && p.nodeType === 1 && p !== document.body) {
      var cs = window.getComputedStyle(p);
      if ((cs.overflowY === 'auto' || cs.overflowY === 'scroll') && p.scrollHeight > p.clientHeight + 2) {
        return p;
      }
      p = p.parentNode;
    }
    return null;
  }
  var box = toc ? scrollBox(toc) : null;
  // 脚本接手了折叠，才让 CSS 开始收起子树。
  // 在此之前（脚本未执行、或执行失败）全部展开，目录至少是完整的。
  //
  // The CSS only starts folding once the script is running: before that — and if it fails — every
  // subtree stays open, so the outline is at least complete.
  if (toc) { toc.setAttribute('data-toc-ready', '1'); }

  function setOpen(grp, on) {
    if (!grp) { return; }
    grp.classList.toggle('is-open', on);
    // 只看自己的直接子按钮：嵌套之后 querySelector 会抓到深层组的按钮，
    // 于是收一个 h2 组会把里面 h3 组的箭头也一起翻面。
    //
    // Only the group's own direct button: after nesting, querySelector would find a deeper
    // group's button and flip its caret along with the outer group's.
    var btn = grp.querySelector(':scope > [data-toc-fold-btn]');
    if (!btn) {
      var kids = grp.children || [];
      for (var i = 0; i < kids.length; i++) {
        if (kids[i].hasAttribute && kids[i].hasAttribute('data-toc-fold-btn')) { btn = kids[i]; break; }
      }
    }
    if (btn) { btn.setAttribute('aria-expanded', on ? 'true' : 'false'); }
  }

  // 手工折叠。选择记在组上（data-manual），滚动高亮因此不会把读者亲手展开的那一枝再收回去。
  // A manual choice is remembered on the group, so the scroll spy never overrules it.
  if (toc) {
    Array.prototype.forEach.call(toc.querySelectorAll('[data-toc-fold-btn]'), function (btn) {
      btn.addEventListener('click', function (ev) {
        ev.preventDefault();
        ev.stopPropagation();
        var grp = btn.closest ? btn.closest('.toc-grp') : null;
        if (!grp) { return; }
        grp.setAttribute('data-manual', '1');
        setOpen(grp, !grp.classList.contains('is-open'));
      });
    });
  }

  // 默认折叠：服务端对任何带子标题的大纲写 data-toc-fold，目录默认只显示最高层级标题。
  // Folding is driven by heading hierarchy: the server writes data-toc-fold whenever the outline
  // has nested sub-headings, so the TOC starts folded to the highest heading level.
  var foldable = !!(toc && toc.getAttribute('data-toc-fold') === '1');
  var activeGrp = null;

  // 祖先链：一个 h4 行被滚动高亮时，它上面每一层 h3/h2 组都必须保持展开，
  // 否则高亮的那一行被藏在一个收起的子树里，目录看起来什么都没选中。
  //
  // The ancestor chain: when an h4 row is the active one, every h3/h2 group above it has to stay
  // open, or the highlighted row sits inside a collapsed subtree and the outline looks like it
  // selected nothing at all.
  function ancestorsOf(grp) {
    var out = [];
    var p = grp && grp.parentElement ? grp.parentElement.closest('.toc-grp') : null;
    while (p) {
      out.push(p);
      p = p.parentElement ? p.parentElement.closest('.toc-grp') : null;
    }
    return out;
  }

  // 自动展开只作用于读者没有亲手钉过的组；手工折叠过的组保持读者选择。
  //
  // Auto-expand only touches groups the reader has not manually pinned.
  function setAutoOpen(grp, on) {
    if (!grp || grp.getAttribute('data-manual') === '1') { return; }
    setOpen(grp, on);
  }

  function follow(grp) {
    if (!foldable || !grp || grp === activeGrp) { return; }
    activeGrp = grp;
    var chain = [grp].concat(ancestorsOf(grp));
    Array.prototype.forEach.call(toc.querySelectorAll('.toc-grp.has-sub'), function (g) {
      setAutoOpen(g, chain.indexOf(g) >= 0);
    });
  }

  // 自动滚动居中：只动大纲自己的 scrollTop。
  // Centre the active row inside the outline's own scroll box — never window.scrollTo.
  function reveal(a) {
    if (!box) { return; }
    var r = a.getBoundingClientRect(), b = box.getBoundingClientRect();
    var pad = 24;
    if (r.top >= b.top + pad && r.bottom <= b.bottom - pad) { return; }
    var target = box.scrollTop + (r.top - b.top) - (b.height - r.height) / 2;
    if (target < 0) { target = 0; }
    var max = box.scrollHeight - box.clientHeight;
    if (target > max) { target = max; }
    try { box.scrollTo({ top: target, behavior: 'smooth' }); }
    catch (e) { box.scrollTop = target; }
  }

  var lastCur = -2;
  var userScrolled = false;
  function onScroll() {
    var y = window.scrollY || document.documentElement.scrollTop || 0;
    if (bar) { bar.classList.toggle('is-scrolled', y > 8); }

    var probe = y + 130, cur = -1;
    for (var i = 0; i < pairs.length; i++) {
      if (pairs[i].el.getBoundingClientRect().top + y <= probe) { cur = i; }
    }
    for (var j = 0; j < pairs.length; j++) {
      var on = j === cur;
      pairs[j].a.classList.toggle('on', on);
      pairs[j].a.classList.toggle('readed', j < cur);
      if (on) { pairs[j].a.setAttribute('aria-current', 'location'); }
      else { pairs[j].a.removeAttribute('aria-current'); }
    }
    if (cur < 0) { return; }
    // 初次进入页面（停在顶部、读者尚未滚动）不得让 follow 立刻展开第一枝：
    // 只有读者真正滚动或页面已因锚点滚离顶部时才自动展开。
    //
    // Do not let follow() open the first branch on initial page load at the top: only expand
    // once the reader has actually scrolled (or the page loaded scrolled to an anchor).
    if (userScrolled || y > 8) { follow(pairs[cur].grp); }
    if (cur !== lastCur) {
      lastCur = cur;
      reveal(pairs[cur].a);
    }
  }

  window.addEventListener('scroll', function () { userScrolled = true; onScroll(); }, { passive: true });
  window.addEventListener('resize', onScroll, { passive: true });
  onScroll();
})();
</script>
<script>{{readprogjs}}</script>
{{if .AskEnabled}}
<div id="ask-root"></div>
<script src="/blog/ask.js?v={{assetVer}}" defer></script>
<script src="/blog/sheet.js?v={{assetVer}}" defer></script>
{{end}}
<script src="/blog/feed.js?v={{assetVer}}" defer></script>
<script src="/blog/lightbox.js?v={{assetVer}}" defer></script>
<script src="/blog/code.js?v={{assetVer}}" defer></script>
{{if .Audio}}<script src="/blog/audio.js?v={{assetVer}}" defer></script>{{end}}
<!-- 站内搜索（Worker 2A）。文章页与页面笔记都不走 bloghead 片段，因此各自带上这一行。
     Site search. Neither the article page nor a page note uses the shared head partial, so they
     each carry their own line. The token is searchAssetVer (blogSearchAssetVer), so bumping
     that one constant changes every page's URL at once. -->
<script defer src="/blog/search.js?v={{searchAssetVer}}"></script>
<script defer src="/blog/changelog.js?v={{changelogAssetVer}}"></script>
<script defer src="/blog/snow.js?v={{snowAssetVer}}"></script>
<script defer src="/blog/fireworks.js?v={{fireworksAssetVer}}"></script>

  <!-- Mobile edge tabs and their drawers.
       Only rendered on reading pages: the home page has no in-page outline, and its side columns
       are content rather than something a reader wants to move out of the way.

       The two side columns are turned into drawers by CSS alone — no content is duplicated here.
       Copying the tree into a second container would mean two places to keep in sync, and the
       server already rendered exactly one.

       移动端边缘书签与抽屉。
       只在阅读页渲染:首页没有本页目录,而它的侧栏是内容本身,
       不是读者会想暂时让开的东西。

       两个侧栏由 CSS 直接变成抽屉,这里没有复制任何内容。
       把目录树复制进第二个容器意味着两处要同步,而服务端已经恰好渲染了一份。 -->

  <!-- 阅读页的五点胶囊：山（全局目录）· 图谱 · 首页 · 漫游 · 问道。
       左书签撤掉了 —— 全局目录的入口在这里的「山」上，同一个页面不需要两个通往目录的入口。
       右书签保留，它管的是本页大纲，与全局目录不是一件事。 -->
  <div class="dock dock-collapsible" id="fns-dock" role="group" aria-label="阅读页入口" data-slot="0">
    <button type="button" class="dock-orb" id="fns-orb" aria-label="展开页面入口" aria-expanded="false">
      <span class="taiji-lottie" data-lottie="code">
        <svg class="taiji" viewBox="0 0 24 24" aria-hidden="true">
        <circle cx="12" cy="12" r="9.1" fill="none" stroke="currentColor" stroke-width="1.35"/>
        <path d="M12 2.9a4.55 4.55 0 0 1 0 9.1 4.55 4.55 0 0 0 0 9.1" fill="currentColor"/>
        <circle cx="12" cy="7.45" r="1.3" fill="var(--card)"/>
        <circle cx="12" cy="16.55" r="1.3" fill="currentColor"/>
      </svg>
      </span>
    </button>
    <span class="dock-thumb" aria-hidden="true"></span>
    <button type="button" class="dock-b" data-i="0" id="dock-nav" aria-label="目录" aria-expanded="false">
      <svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M0 1.75A.75.75 0 0 1 .75 1h4.253c1.227 0 2.317.59 3 1.501A3.743 3.743 0 0 1 11.006 1h4.245a.75.75 0 0 1 .75.75v10.5a.75.75 0 0 1-.75.75h-4.507a2.25 2.25 0 0 0-1.591.659l-.622.621a.75.75 0 0 1-1.06 0l-.622-.621A2.25 2.25 0 0 0 5.258 13H.75a.75.75 0 0 1-.75-.75Zm7.251 10.324.004-5.073-.002-2.253A2.25 2.25 0 0 0 5.003 2.5H1.5v9h3.757a3.75 3.75 0 0 1 1.994.574ZM8.755 4.75l-.004 7.322a3.752 3.752 0 0 1 1.992-.572H14.5v-9h-3.495a2.25 2.25 0 0 0-2.25 2.25Z"/></svg>
    </button>
    <button type="button" class="dock-b" data-i="1" id="dock-graph" aria-label="知识图谱">
      <svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="m7.775 3.275 1.25-1.25a3.5 3.5 0 1 1 4.95 4.95l-2.5 2.5a3.5 3.5 0 0 1-4.95 0 .751.751 0 0 1 .018-1.042.751.751 0 0 1 1.042-.018 1.998 1.998 0 0 0 2.83 0l2.5-2.5a2.002 2.002 0 0 0-2.83-2.83l-1.25 1.25a.751.751 0 0 1-1.042-.018.751.751 0 0 1-.018-1.042Zm-4.69 9.64a1.998 1.998 0 0 0 2.83 0l1.25-1.25a.751.751 0 0 1 1.042.018.751.751 0 0 1 .018 1.042l-1.25 1.25a3.5 3.5 0 1 1-4.95-4.95l2.5-2.5a3.5 3.5 0 0 1 4.95 0 .751.751 0 0 1-.018 1.042.751.751 0 0 1-1.042.018 1.998 1.998 0 0 0-2.83 0l-2.5 2.5a1.998 1.998 0 0 0 0 2.83Z"/></svg>
    </button>
    <button type="button" class="dock-b" data-i="2" id="dock-home" aria-label="回首页">
      <svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M6.906.664a1.749 1.749 0 0 1 2.187 0l5.25 4.2c.415.332.657.835.657 1.367v7.019A1.75 1.75 0 0 1 13.25 15h-3.5a.75.75 0 0 1-.75-.75V9H7v5.25a.75.75 0 0 1-.75.75h-3.5A1.75 1.75 0 0 1 1 13.25V6.23c0-.531.242-1.034.657-1.366l5.25-4.2Zm1.25 1.171a.25.25 0 0 0-.312 0l-5.25 4.2a.25.25 0 0 0-.094.196v7.019c0 .138.112.25.25.25H5.5V8.25a.75.75 0 0 1 .75-.75h3.5a.75.75 0 0 1 .75.75v5.25h2.75a.25.25 0 0 0 .25-.25V6.23a.25.25 0 0 0-.094-.195Z"/></svg>
    </button>
    <button type="button" class="dock-b" data-i="3" id="dock-toc" aria-label="本页大纲" aria-expanded="false">
      <svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M5.75 2.5h8.5a.75.75 0 0 1 0 1.5h-8.5a.75.75 0 0 1 0-1.5Zm0 5h8.5a.75.75 0 0 1 0 1.5h-8.5a.75.75 0 0 1 0-1.5Zm0 5h8.5a.75.75 0 0 1 0 1.5h-8.5a.75.75 0 0 1 0-1.5ZM2 14a1 1 0 1 1 0-2 1 1 0 0 1 0 2Zm1-6a1 1 0 1 1-2 0 1 1 0 0 1 2 0ZM2 4a1 1 0 1 1 0-2 1 1 0 0 1 0 2Z"/></svg>
    </button>
    <button type="button" class="dock-b" data-i="4" id="dock-ask" aria-label="问道 · 向知识库提问" aria-expanded="false" data-ask-open>
      <svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M1.75 1h8.5c.966 0 1.75.784 1.75 1.75v5.5A1.75 1.75 0 0 1 10.25 10H7.061l-2.574 2.573A1.458 1.458 0 0 1 2 11.543V10h-.25A1.75 1.75 0 0 1 0 8.25v-5.5C0 1.784.784 1 1.75 1ZM1.5 2.75v5.5c0 .138.112.25.25.25h1a.75.75 0 0 1 .75.75v2.19l2.72-2.72a.749.749 0 0 1 .53-.22h3.5a.25.25 0 0 0 .25-.25v-5.5a.25.25 0 0 0-.25-.25h-8.5a.25.25 0 0 0-.25.25Zm13 2a.25.25 0 0 0-.25-.25h-.5a.75.75 0 0 1 0-1.5h.5c.966 0 1.75.784 1.75 1.75v5.5A1.75 1.75 0 0 1 14.25 12H14v1.543a1.458 1.458 0 0 1-2.487 1.03L9.22 12.28a.749.749 0 0 1 .326-1.275.749.749 0 0 1 .734.215l2.22 2.22v-2.19a.75.75 0 0 1 .75-.75h1a.25.25 0 0 0 .25-.25Z"/></svg>
    </button>
  </div>

  <script>
  /* 阅读页的入口接线。

     一、两条抽屉：山 → 全局目录（左），右书签 → 本页大纲（右）。
     互斥不靠两个必须互相协调的布尔值，而靠「任何时候 body 上只有一个 drawer class」。

     二、图谱与问道不在这里实现逻辑。图谱直接点原来的那个按钮，
     问了走 ask 脚本的 data-ask-open 约定 —— 只是把入口搬到胶囊上，不复制功能。

     三、首页与漫游是跳转：等滑块走完（300ms）再走，期间先 prefetch 目标文档。
     漫游交给首页处理，因为只有首页手上有 146 张卡可以随机挑。 */
  (function () {
    var b = document.body;
    var dock = document.getElementById('fns-dock');
// Collapsed capsule, same behaviour as the card page: one round key until asked, and it closes
// again the moment a click lands outside it.
// 收起的胶囊，与名片页同一套行为：在读者要之前只是一个圆键，而任何落在它外面的点击都会让它收回。
(function () {
  var orb = document.getElementById('fns-orb');
  if (!dock || !orb) { return; }
  function setOpen(on) {
    dock.classList.toggle('is-open', on);
    orb.setAttribute('aria-expanded', on ? 'true' : 'false');
    if (on) {
      orb.inert = true;
      orb.setAttribute('inert', '');
      orb.setAttribute('tabindex', '-1');
    } else {
      orb.inert = false;
      orb.removeAttribute('inert');
      orb.removeAttribute('tabindex');
    }
    Array.prototype.forEach.call(dock.querySelectorAll('.dock-b'), function (btn) {
      if (on) {
        btn.inert = false;
        btn.removeAttribute('inert');
        btn.removeAttribute('tabindex');
      } else {
        btn.inert = true;
        btn.setAttribute('inert', '');
        btn.setAttribute('tabindex', '-1');
      }
    });
  }
  setOpen(false);
  orb.addEventListener('click', function (ev) {
    ev.stopPropagation();
    var opening = !dock.classList.contains('is-open');
    // Expanding announces itself first: the orb plays once, then the dock opens. A second press
    // while it plays is dropped rather than queued.
    //
    // 展开先自我通报：球播一遍，然后胶囊打开。播放期间的第二次按压直接丢弃，而不是排队。
    if (opening && window.fnsOrbPlay) {
      if (orb.getAttribute('data-playing') === '1') { return; }
      orb.setAttribute('data-playing', '1');
      window.fnsOrbPlay(function () {
        orb.removeAttribute('data-playing');
        setOpen(true);
      });
      return;
    }
    setOpen(!dock.classList.contains('is-open'));
  });
  document.addEventListener('click', function (ev) {
    if (dock.classList.contains('is-open') && !dock.contains(ev.target)) { setOpen(false); }
  });
  Array.prototype.forEach.call(dock.querySelectorAll('.dock-b'), function (b) {
    b.addEventListener('click', function () { setOpen(false); });
  });
})();
{{dockaway}}
    var tabToc = document.getElementById('dock-toc');
    var scrim = document.getElementById('fns-scrim');
    if (!dock || !tabToc || !scrim) return;

    var NAV = 'drawer-nav', TOC = 'drawer-toc';
    var navBtn = document.getElementById('dock-nav');
    var aside = document.querySelector('.aside');
    var rail = document.querySelector('.rail');
    var lastMode = null;
    var lastTrigger = null;
    var lastMobile = (window.innerWidth || 0) <= 860;

    function setInert(el, on) {
      if (!el) { return; }
      el.inert = !!on;
      if (on) { el.setAttribute('inert', ''); }
      else { el.removeAttribute('inert'); }
    }
    function setHidden(el, hidden) {
      if (!el) { return; }
      if (hidden) { el.setAttribute('aria-hidden', 'true'); }
      else { el.setAttribute('aria-hidden', 'false'); }
    }
    function clearHidden(el) {
      if (!el) { return; }
      el.removeAttribute('aria-hidden');
    }
    function focusDrawer(panel) {
      if (!panel) { return; }
      if (!panel.hasAttribute('tabindex')) { panel.setAttribute('tabindex', '-1'); }
      try { panel.focus(); } catch (e) {}
    }
    function clearAllInert() {
      setInert(dock, false); clearHidden(dock);
      setInert(aside, false); clearHidden(aside);
      setInert(rail, false); clearHidden(rail);
    }
    function syncMobileClosed() {
      var mobile = (window.innerWidth || 0) <= 860;
      lastMobile = mobile;
      if (mobile) {
        if (!lastMode) {
          setInert(aside, true); setHidden(aside, true);
          setInert(rail, true); setHidden(rail, true);
          setInert(dock, false); clearHidden(dock);
        }
      } else {
        clearAllInert();
      }
    }
    // 跨页进来时让胶囊自己重组一次：读者因此知道这一条的顺序与上一页不同。
    // 只在站内导航时播；首屏进入网站不播，那会显得页面一直在加载。
    (function () {
      var ref = document.referrer || '';
      var sameSite = ref && ref.indexOf(location.protocol + '//' + location.host) === 0;
      /* 必须比 pathname 全等，不能用子串包含：
       从 /blog/about 回 /blog 时，referrer 里同样含 "/blog"，
       子串判断会把这次真实跨页当成"同页刷新"，整段动画不播。
       （/blog 是 /blog/about 的前缀，任何这种前缀关系都会误判。） */
    var samePage = false;
    try { samePage = new URL(ref).pathname === location.pathname; } catch (e) { samePage = false; }
      var reduce = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
      if (!sameSite || samePage || reduce) { return; }
      /* 先量出自然宽度，再交给动画当终点。
         量的时候 --dock-w 还没写，.dock 的宽度是 auto，量到的就是真实值；
         先写再量会把宽度锁成上一次的值。 */
      dock.style.setProperty('--dock-w', dock.offsetWidth + 'px');
      dock.classList.add('is-in');
      setTimeout(function () { dock.classList.remove('is-in'); }, 900);
    })();
    var SLIDE = 300;

    function set(mode) {
      var wasOpen = !!lastMode;
      var opening = !!mode;
      if (opening && !lastMode) {
        var active = document.activeElement;
        if (active && active !== b && active !== document.documentElement) {
          lastTrigger = active;
        } else {
          lastTrigger = mode === NAV ? navBtn : tabToc;
        }
      }
      b.classList.remove(NAV, TOC);
      if (mode) b.classList.add(mode);
      scrim.hidden = !mode;
      if (tabToc) tabToc.setAttribute('aria-expanded', mode === TOC ? 'true' : 'false');
      if (navBtn) navBtn.setAttribute('aria-expanded', mode === NAV ? 'true' : 'false');
      // 抽屉打开时锁住身后页面。否则在遮罩上滑动会滚动下面的正文，
      // 看起来像抽屉在滑，而不是页面停在原地。
      b.style.overflow = mode ? 'hidden' : '';
      if (opening) {
        var panel = mode === NAV ? aside : rail;
        var other = mode === NAV ? rail : aside;
        // 顺序：先把焦点移入抽屉，再给背景胶囊设 inert / aria-hidden。
        focusDrawer(panel);
        setInert(dock, true); setHidden(dock, true);
        setInert(panel, false); setHidden(panel, false);
        setInert(other, true); setHidden(other, true);
        lastMode = mode;
        // 告诉问答与图谱：我开了。
        try { document.dispatchEvent(new CustomEvent('fns:panel-open', { detail: { who: 'drawer' } })); } catch (e) {}
      } else {
        // 关闭：先撤销面板与背景的 inert / aria-hidden，再把焦点还给触发按钮。
        setInert(dock, false); clearHidden(dock);
        setInert(aside, false); clearHidden(aside);
        setInert(rail, false); clearHidden(rail);
        var restore = lastTrigger;
        if (!restore || !restore.isConnected) { restore = lastMode === NAV ? navBtn : tabToc; }
        lastMode = null;
        lastTrigger = null;
        if (wasOpen && restore && typeof restore.focus === 'function') {
          try { restore.focus(); } catch (e) {}
        }
        syncMobileClosed();
      }
    }
    function slide(i) { dock.style.setProperty('--slot', i); ripple(); }
    function ripple() {
      var thumb = dock && dock.querySelector('.dock-thumb');
      if (thumb) { thumb.classList.add('is-live'); }
    }
    function hum(ms) { if (navigator.vibrate) { try { navigator.vibrate(ms); } catch (e) {} } }
    function prefetch(href) {
      try { fetch(href, { credentials: 'same-origin' }).catch(function () {}); } catch (e) {}
    }
    // 穿越的包装：脚本没就绪或用户要减少动效时，退回普通跳转。
  // 直接调 window.fnsWarp 会在它尚未定义时抛错，按钮就变成"点了没反应"——
  // 这正是这次要修的问题，不能再用一个可能不存在的函数去修它。
  function warp(url) {
    if (!url) { return; }
    if (typeof window.fnsWarp === 'function') { window.fnsWarp(url); return; }
    location.href = url;
  }
  function bind(id, slot, action) {
      var el = document.getElementById(id);
      if (!el) return;
      el.addEventListener('click', function (e) {
        slide(slot); hum(10);
        if (action) action(e);
      });
    }

    bind('dock-nav', 0, function () { set(b.classList.contains(NAV) ? null : NAV); });
    bind('dock-graph', 1, function () {
      var fab = document.getElementById('graph-fab');
      if (fab) fab.click();
    });
    bind('dock-home', 2, function () {
      warp('/blog');
    });

    // 问道由 ask 脚本的 data-ask-open 接管，这里只管滑块与震动。
    bind('dock-ask', 4, null);

    tabToc.addEventListener('click', function () {
      set(b.classList.contains(TOC) ? null : TOC);
    });
  // 别人打开了，我收自己。
  document.addEventListener('fns:panel-open', function (ev) {
    var who = ev && ev.detail ? ev.detail.who : '';
    if (who === 'drawer') { return; }
    if (b.classList.contains('drawer-toc') || b.classList.contains('drawer-nav')) { set(null); }
  });
    scrim.addEventListener('click', function () { set(null); });
    document.addEventListener('keydown', function (e) {
      if (e.key === 'Escape') set(null);
    });
    // 点抽屉里的链接后关闭它。否则目标内容落在遮罩后面，
    // 读者得去关一个他并没有打开的东西。
    var links = document.querySelectorAll('.aside a[href], .rail a[href]');
    Array.prototype.forEach.call(links, function (a) {
      a.addEventListener('click', function () { setTimeout(function () { set(null); }, 60); });
    });

    syncMobileClosed();
    window.addEventListener('resize', function () {
      var mobile = (window.innerWidth || 0) <= 860;
      if (mobile === lastMobile) { return; }
      lastMobile = mobile;
      if (mobile) {
        if (!lastMode) { syncMobileClosed(); }
      } else {
        clearAllInert();
        if (lastMode) {
          b.classList.remove(NAV, TOC);
          scrim.hidden = true;
          if (tabToc) tabToc.setAttribute('aria-expanded', 'false');
          if (navBtn) navBtn.setAttribute('aria-expanded', 'false');
          b.style.overflow = '';
          lastMode = null;
          lastTrigger = null;
        }
      }
    }, { passive: true });
  })();
  </script>
<script>
/* 访问计数由页面自己上报。渲染路径不再写文件，页面才能被缓存；信标在绘制完成后发出，
   失败也不影响阅读。 */
(function(){
  try {
    var slug = {{.ActiveSlug}};
    var url = '/blog/visit?slug=' + encodeURIComponent(slug || '');
    if (navigator.sendBeacon) { navigator.sendBeacon(url); return; }
    fetch(url, { method: 'POST', keepalive: true });
  } catch (e) {}
})();
</script>
</body>
</html>
{{define "nav"}}` + blogNavPartial + `{{end}}` + blogNavTree + blogTopNav))

// blogFriendCardView is one card in the friends grid.
//
// Initial is precomputed because a Go template cannot take the first character of a string
// without a helper, and registering a helper would put it in every template's function map for a
// single page's benefit.
//
// blogFriendCardView 是友链网格里的一张卡片。
//
// Initial 预先算好，因为 Go 模板无法在不加辅助函数的情况下取字符串的首个字符，
// 而注册一个辅助函数，会让它仅为一个页面的用途出现在所有模板的函数表里。
type blogFriendCardView struct {
	dto.BlogFriendDTO
	Initial string
}

// blogFriendGroupView is one section of the friends grid.
//
// An empty Title is the ungrouped bucket: the template renders its entries but omits the heading.
// That is how a note with no `group` at all becomes a single flat grid — same markup, one less
// element — rather than needing a second rendering path that would drift from the grouped one.
//
// blogFriendGroupView 是友链网格里的一个区块。
//
// Title 为空表示「未分组」这一桶：模板照常渲染其中的条目，只是不渲染标题。
// 于是一篇完全没有 `group` 的笔记就是一张平铺网格——同样的标记，少一个元素——
// 而不需要第二条会与分组路径渐渐走样的渲染分支。
type blogFriendGroupView struct {
	Title   string
	Friends []blogFriendCardView
}

// blogFriendGroups groups entries by Group, preserving the order in which each group first
// appears. Ungrouped entries go first and keep their relative order.
//
// Group titles are compared after trimming, which parseBlogFriends already did. Two entries with
// the same title share one section; a title that differs only by surrounding spaces cannot happen
// here because the parser trims both.
//
// blogFriendGroups 按 Group 分组，并保持每个分组首次出现的顺序。未分组条目排在最前，
// 组内保持原有相对顺序。
//
// 分组标题比较的是 parseBlogFriends 已去空白的值。同一标题的两条共用一个区块；
// 只差首尾空格的标题在这里不会出现，因为解析器已经把两边都修剪过。
func blogFriendGroups(friends []dto.BlogFriendDTO) []blogFriendGroupView {
	if len(friends) == 0 {
		return nil
	}
	groups := make([]blogFriendGroupView, 0, 4)
	index := make(map[string]int, 4)
	ungrouped := make([]blogFriendCardView, 0, len(friends))
	for _, f := range friends {
		card := blogFriendCardView{BlogFriendDTO: f, Initial: blogFriendInitial(f.Name)}
		if f.Group == "" {
			ungrouped = append(ungrouped, card)
			continue
		}
		i, ok := index[f.Group]
		if !ok {
			groups = append(groups, blogFriendGroupView{Title: f.Group})
			i = len(groups) - 1
			index[f.Group] = i
		}
		groups[i].Friends = append(groups[i].Friends, card)
	}
	if len(ungrouped) == 0 && len(groups) > 0 {
		return groups
	}
	out := make([]blogFriendGroupView, 0, len(groups)+1)
	out = append(out, blogFriendGroupView{Friends: ungrouped})
	return append(out, groups...)
}

// blogFriendInitial returns the fallback letter shown when a friend has no avatar, or whose avatar
// fails to load. It is the first rune, not byte, so a Chinese name yields its first character
// rather than a broken fragment. An empty name falls back to a middle dot so the circle is never
// blank.
//
// blogFriendInitial 返回友链没有头像、或头像加载失败时显示的首字母占位。
// 取的是首个 rune 而不是字节，因此中文名得到的是第一个汉字，而不是一个碎掉的字节。
// 空名字退化为中点，使圆形色块不会是空白。
func blogFriendInitial(name string) string {
	for _, r := range strings.TrimSpace(name) {
		return strings.ToUpper(string(r))
	}
	return "·"
}

// blogPageView is the data for a page note (about).
//
// It deliberately carries no graph, no link previews and no local-neighbourhood card. A page is a
// destination rather than a stopping point on the way to other notes, so none of those have
// anything to say on it.
//
// blogPageView 是页面笔记（关于）的数据。
//
// 它刻意不携带图谱、链接预览与局部邻域卡片。页面本身是终点，而不是通往其它笔记的中转站，
// 因此这些在它上面都无事可做。
type blogPageView struct {
	Title     string
	SiteName  string
	Indexable bool
	CSS       template.CSS
	PageTitle string
	PageAlias string
	// Pages are the page-note entry points shown in the top bar, with this page's own alias
	// already removed by the caller. Same meaning as blogPostView.Pages.
	//
	// Pages 是顶栏里的页面笔记入口，调用方已剔除本页自己的别名。含义同 blogPostView.Pages。
	Pages []dto.BlogNavPageDTO
	// HasShelf shows the 资料 entry. See blogHomeView.HasShelf.
	// HasShelf 决定是否显示「资料」入口。见 blogHomeView.HasShelf。
	HasShelf  bool
	Avatar    string
	UpdatedAt string
	Path      string
	Body      template.HTML
	TOC       []tocEntry
	// TOCGroups / TOCFold mirror the article page: a page note can be a long document too, and the
	// outline panel is the same component. See blogPostView.TOCGroups.
	//
	// TOCGroups / TOCFold 与文章页一致：页面笔记也可能是一份长文档，而大纲面板是同一个组件。
	// 见 blogPostView.TOCGroups。
	TOCGroups  []tocGroup
	TOCFold    bool
	AskEnabled bool

	// FriendGroups is the friends page card list, already grouped. Nil for every other alias, and
	// for a friends page whose frontmatter produced no valid entries; the template then renders
	// only the "copy site info" block.
	//
	// FriendGroups 是已分组的友链卡片列表。其它别名、以及 frontmatter 没有合法条目的友链页均为 nil；
	// 此时模板只渲染「复制本站信息」区块。
	FriendGroups []blogFriendGroupView
	// FriendsCopyText is the payload of the copy button. It is set only on the friends page, which
	// is also the only page the template renders that button on.
	//
	// FriendsCopyText 是复制按钮的内容。只有友链页会赋值，而模板也只在友链页渲染这个按钮。
	FriendsCopyText string

	// Canonical and FeedURL are absolute; JSONLD is serialised by the caller.
	// Canonical 与 FeedURL 是绝对地址；JSONLD 由调用方序列化。
	Canonical   string
	Description string
	FeedURL     string
	JSONLD      template.JS
	// OGImage is the absolute address of the link-preview picture. Every page now has one: when
	// the note declares no cover, the site's generated brand card stands in.
	//
	// OGImage 是链接预览图片的绝对地址。现在每个页面都有：笔记没有声明封面时，由站点生成的
	// 品牌卡替代。
	OGImage string

	// HasMath mirrors the article page: MathJax is only referenced where a formula exists.
	// HasMath 与文章页一致：只有存在公式时才引入 MathJax。
	HasMath bool
	// WarpJS is the arriving half of the warp transition. See blogPostView.WarpJS.
	// WarpJS 是穿越过渡中「抵达」的那一半。见 blogPostView.WarpJS。
	WarpJS template.JS
	// WaveJS is the dot-grid wave background. Only the card page and page notes carry it — see
	// blogWaveJS for why a list page does not.
	// WaveJS 是点阵波纹背景。只有名片页与页面笔记带它——列表页为何不带，见 blogWaveJS。
	WaveJS template.JS
	// 备案号：空表示不渲染那一行。见 config.BlogConfig.ICP。
	ICP     string
	MPS     string
	MPSCode string
}

// blogPageTmpl renders a page note at its alias route.
//
// It shares the skeleton with the home and article templates — same backdrop, topbar, footer and
// design tokens — so an alias reads as part of the site. Two things differ, both deliberate:
//
//  1. It does not invoke the "nav" template, so the folder tree is absent and the middle column
//     gets the width instead. The tree is an entry point to articles; a page is where a reader
//     arrives to read one thing.
//  2. The middle column carries .layout-page, which is what the print stylesheet keys on to drop
//     the furniture and lay the page out as a document.
//
// blogPageTmpl 在别名路由上渲染页面笔记。
//
// 它与首页、文章页模板共用骨架——同样的点阵背景、顶栏、页脚与设计令牌——因此别名页读起来
// 仍是本站的一部分。有两处不同，都是有意的：
//
//  1. 不调用 "nav" 模板，因此没有目录树，宽度归中栏。目录树是通往文章的入口，
//     而页面是读者专程来读一件事的地方。
//  2. 中栏带 .layout-page，打印样式表以此为据去掉页面家具、把内容按文档排版。
var blogPageTmpl = template.Must(template.New("blog-page").Funcs(blogAssetFuncs).Parse(blogFooterLegal + `{{define "tocnode"}}<div class="toc-grp{{if .Children}} has-sub{{if .Open}} is-open{{end}}{{end}}" data-grp="{{.Entry.ID}}">{{if .Children}}<button type="button" class="toc-fold" data-toc-fold-btn aria-expanded="{{if .Open}}true{{else}}false{{end}}" aria-label="展开或收起「{{.Entry.Text}}」的小节"><svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M6.4 4.4a.75.75 0 0 1 1.06 0L11.6 8.6a.75.75 0 0 1 0 1.06l-4.14 4.14a.75.75 0 1 1-1.06-1.06L9.9 9.13 6.4 5.46a.75.75 0 0 1 0-1.06Z"/></svg></button>{{end}}<a href="#{{.Entry.ID}}" class="toc-h{{.Entry.Level}}{{if .Entry.IsRefsSection}} toc-refs{{end}}" data-level="{{.Entry.Level}}"{{if .Entry.ParentID}} data-parent="{{.Entry.ParentID}}"{{end}}{{if .Entry.IsRefsSection}} data-refs="1"{{end}}><span class="t">{{.Entry.Text}}</span></a>{{if .Children}}<div class="toc-sub">{{range .Children}}{{template "tocnode" .}}{{end}}</div>{{end}}</div>{{end}}<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<link rel="icon" type="image/svg+xml" href="/blog/icon.svg">
<link rel="apple-touch-icon" sizes="180x180" href="/blog/apple-touch-icon.png">
<script>{{themejs}}</script>
<script>{{inkjs}}</script>
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.PageTitle}} · {{.SiteName}}</title>
{{if not .Indexable}}<meta name="robots" content="noindex, nofollow">{{end}}
<meta name="theme-color" content="#eae9e3">
<meta name="description" content="{{.Description}}">
{{if .Canonical}}<link rel="canonical" href="{{.Canonical}}">{{end}}
{{if and .Indexable .FeedURL}}<link rel="alternate" type="application/rss+xml" title="{{.SiteName}}" href="{{.FeedURL}}">{{end}}
<meta property="og:title" content="{{.PageTitle}}">
<meta property="og:site_name" content="{{.SiteName}}">
<meta property="og:description" content="{{.Description}}">
<meta property="og:type" content="profile">
{{if .Canonical}}<meta property="og:url" content="{{.Canonical}}">{{end}}
{{if .OGImage}}<meta property="og:image" content="{{.OGImage}}">{{end}}
<meta name="twitter:card" content="{{if .OGImage}}summary_large_image{{else}}summary{{end}}">
<meta name="twitter:title" content="{{.PageTitle}}">
<meta name="twitter:description" content="{{.Description}}">
{{if .OGImage}}<meta name="twitter:image" content="{{.OGImage}}">{{end}}
{{if .JSONLD}}<script type="application/ld+json">{{.JSONLD}}</script>{{end}}
{{if .HasMath}}<link rel="stylesheet" href="/static/katex/katex.min.css?v=0.16.11">
<script defer src="/static/katex/katex.min.js?v=0.16.11"></script>
<script defer src="/static/katex/render.js?v=0.16.11"></script>{{end}}
<style>{{.CSS}}</style>
<noscript><style>
/* 无 JavaScript 时目录全部展开、折叠箭隐藏。见文章页同一段注释。
   Without JavaScript every subtree is expanded and the carets are hidden. */
.toc-grp>.toc-sub{display:block!important}
.toc-fold{display:none!important}
/* 无 JavaScript 时宽表退回自己横滚。见文章页同一段注释。 */
.post-body>table{display:block;overflow-x:auto}
</style></noscript>
</head>
<body class="is-page">
<div class="backdrop"></div>
<div class="shell">
  <header class="topbar"><div class="topbar-inner">
    <div class="brand">
      <a class="brand-mark" href="/blog" title="返回首页"><img src="/blog/icon-mark.svg" alt="" width="34" height="34"></a>
      <div style="min-width:0">
        <a class="brand-name" href="/blog">{{.SiteName}}</a>
        <div class="brand-sub">笔记</div>
      </div>
    </div>
    <div class="topbar-spacer"></div>
    {{template "topnav" .}}
    <button type="button" class="nav-search-btn" data-search-trigger aria-label="站内搜索">
      <svg class="nav-search-ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" aria-hidden="true"><circle cx="7" cy="7" r="4.4"/><path d="m10.4 10.4 3.1 3.1"/></svg>
      <span class="nav-search-k">⌘K</span>
    </button>
    ` + blogThemeBtnPartial + `
    <nav class="crumb"><a href="/blog">首页</a><span>/</span><b>{{.PageTitle}}</b></nav>
  </div></header>

  <div class="layout layout-page{{if not .TOC}} layout-page-single{{end}}">
  <div class="fns-scrim" id="fns-scrim" hidden></div>
    <main class="content">
      <article class="card page">
        {{if .Avatar}}<div class="page-avatar"><img src="{{.Avatar}}" alt="" loading="lazy" decoding="async"></div>{{end}}
        <h1 class="pt">{{.PageTitle}}</h1>
        {{if .UpdatedAt}}<div class="page-meta"><span>最后更新 {{.UpdatedAt}}</span></div>{{end}}
        <div class="page-body post-body">{{.Body}}</div>
        <!-- 页面笔记也是正文：表格外壳在这里同样生效。
             原先宽表外壳只随文章页注入，页面笔记里的宽表因此被 html 的
             overflow-x:clip 直接裁掉右侧列——这是 #18 报告的那个 bug。 -->
        <script>{{tablesjs}}</script>
        {{if eq .PageAlias "friends"}}
        <div class="friends">
          {{range .FriendGroups}}
          <section class="friends-group">
            {{if .Title}}<h2 class="friends-group-title">{{.Title}}</h2>{{end}}
            <div class="friends-grid">
              {{range .Friends}}
              <a class="friend-card" href="{{.URL}}" target="_blank" rel="noopener noreferrer nofollow" data-name="{{.Name}}" data-avatar="{{.Avatar}}">
                <span class="friend-avatar" aria-hidden="true"><span class="friend-initial">{{.Initial}}</span>{{if .Avatar}}<img src="{{.Avatar}}" alt="" loading="lazy" decoding="async" referrerpolicy="no-referrer" onerror="this.remove()">{{end}}</span>
                <span class="friend-main">
                  <span class="friend-name">{{.Name}}</span>
                  {{if .Desc}}<span class="friend-desc">{{.Desc}}</span>{{end}}
                </span>
              </a>
              {{end}}
            </div>
          </section>
          {{end}}
          <div class="friends-apply">
            <button type="button" class="friends-copy" data-copy="{{.FriendsCopyText}}">复制本站信息</button>
            <span class="friends-hint">复制本站信息，可添加友链</span>
          </div>
          <script>
          /* 「复制本站信息」：优先用 Clipboard API，被拒绝或不可用时退回 execCommand。
             两种都失败时按钮短暂显示「复制失败」——读者按了按钮，答案必须出现在同一个地方。
             这段脚本只服务于友链页，所以跟着那个区块一起渲染，而不是进全局脚本。 */
          (function () {
            var btn = document.querySelector('.friends-copy');
            if (!btn) return;
            var label = btn.textContent;
            var timer = null;
            function restore() {
              btn.textContent = label;
              btn.classList.remove('is-done');
            }
            function flash(text, cls) {
              btn.textContent = text;
              btn.classList.add(cls);
              if (timer) window.clearTimeout(timer);
              timer = window.setTimeout(restore, 1600);
            }
            function fallback(text) {
              var ta = document.createElement('textarea');
              ta.value = text;
              ta.setAttribute('readonly', '');
              ta.style.position = 'fixed';
              ta.style.left = '-9999px';
              document.body.appendChild(ta);
              ta.select();
              var ok = false;
              try { ok = document.execCommand('copy'); } catch (e) { ok = false; }
              document.body.removeChild(ta);
              if (ok) flash('已复制', 'is-done'); else flash('复制失败', 'is-fail');
            }
            btn.addEventListener('click', function () {
              var text = btn.getAttribute('data-copy') || '';
              if (!text) return;
              if (navigator.clipboard && navigator.clipboard.writeText) {
                navigator.clipboard.writeText(text).then(function () {
                  flash('已复制', 'is-done');
                }, function () {
                  fallback(text);
                });
              } else {
                fallback(text);
              }
            });
          })();
          </script>

          <div class="friends-form-wrap">
            <form class="friends-form" id="friends-apply" novalidate>
              <h2 class="friends-form-title">申请友链</h2>
              <div class="friends-form-grid">
                <label class="friends-field"><span class="friends-field-label">站名 <em>*</em></span><input type="text" name="name" maxlength="60" required autocomplete="organization"></label>
                <label class="friends-field"><span class="friends-field-label">链接 <em>*</em></span><input type="url" name="url" maxlength="300" required inputmode="url" autocomplete="url" placeholder="https://"></label>
                <label class="friends-field"><span class="friends-field-label">头像</span><input type="url" name="avatar" maxlength="300" inputmode="url" placeholder="https://"></label>
                <label class="friends-field"><span class="friends-field-label">描述</span><input type="text" name="desc" maxlength="120"></label>
                <label class="friends-field"><span class="friends-field-label">邮箱</span><input type="email" name="email" maxlength="120" autocomplete="email"></label>
                <label class="friends-field"><span class="friends-field-label">订阅</span><input type="url" name="feed" maxlength="300" inputmode="url" placeholder="https://"></label>
                <label class="friends-field friends-field-wide"><span class="friends-field-label">留言</span><textarea name="message" rows="3" maxlength="300"></textarea></label>
              </div>
              <div class="friends-form-foot">
                <button type="submit" class="friends-submit">提交申请</button>
                <span class="friends-form-msg" id="friends-apply-msg" role="status" aria-live="polite"></span>
              </div>
            </form>
            <p class="friends-form-done" id="friends-apply-done" hidden>已收到你的申请，通过后会出现在上面。</p>
          </div>

          <script>
          /* 友链申请：提交 JSON，成功就地把表单换成一句话；错误用服务端返回的中文消息。
             只服务于友链页，因此跟着区块一起渲染，与复制按钮同一风格。 */
          (function () {
            var form = document.getElementById('friends-apply');
            if (!form) return;
            var done = document.getElementById('friends-apply-done');
            var msg = document.getElementById('friends-apply-msg');
            var btn = form.querySelector('.friends-submit');
            var label = btn ? btn.textContent : '';
            var FIELDS = ['name', 'url', 'avatar', 'desc', 'email', 'feed', 'message'];

            function setMsg(text, bad) {
              if (!msg) return;
              msg.textContent = text || '';
              msg.classList.toggle('is-error', !!bad);
            }

            function payload() {
              var out = {};
              Array.prototype.forEach.call(FIELDS, function (key) {
                var el = form.elements[key];
                out[key] = el && el.value ? el.value.trim() : '';
              });
              return out;
            }

            function busy(on) {
              if (!btn) return;
              btn.disabled = !!on;
              btn.textContent = on ? '提交中…' : label;
            }

            form.addEventListener('submit', function (ev) {
              ev.preventDefault();
              setMsg('');
              busy(true);
              fetch('/blog/friends/apply', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify(payload())
              }).then(function (res) {
                return res.text().then(function (text) {
                  var data = null;
                  try { data = text ? JSON.parse(text) : null; } catch (e) { data = null; }
                  return { ok: res.ok, data: data };
                });
              }).then(function (res) {
                busy(false);
                if (res.ok) {
                  form.hidden = true;
                  if (done) done.hidden = false;
                  return;
                }
                setMsg((res.data && res.data.error) || '提交失败，请稍后再试', true);
              }, function () {
                busy(false);
                setMsg('网络异常，请稍后再试', true);
              });
            });
          })();
          </script>
        </div>

        <!-- 遮罩运行时由脚本挂到 document.body：页面「穿越抵达」的缩放 transform 留在
             .shell 上，而 fixed 元素在带 transform 的祖先里会锚到该祖先（只剩文章列宽）。
             先挂 body 再取消 hidden，量到的才是视口尺寸。 -->
        <div class="warp-flight" id="warp-flight" hidden aria-hidden="true">
          <div class="warp-flight-wait" id="warp-flight-wait">
            <span class="warp-flight-spin" aria-hidden="true"></span>
            <div class="warp-flight-meta">
              <div class="warp-flight-label">正在前往友链站</div>
              <div class="warp-flight-target" id="warp-flight-target"></div>
            </div>
          </div>
          <div class="warp-flight-stage" id="warp-flight-stage"></div>
          <button type="button" class="warp-flight-skip" id="warp-flight-skip" aria-label="跳过动画并前往站点">跳过</button>
        </div>
        <script>
        /* 点击友链卡片 → 播放「海上列车疾驰进站」→ 结束后在新标签打开对方站点。
           页面只负责遮罩与加载器；动画本体在 /blog/assets/warp-flight.js，
           它自己再去拉 three-ocean.min.js 与三张海面贴图。
           任何一步失败都直接跳转：过渡是锦上添花，不能成为去不了对方站点的原因。
           reduced-motion 直接跳转，不下载约 840 KB 的动画与贴图。

           为什么结束才开新标签：站主要的是「去别人家但别丢掉自己这一页」。窗口拦截器只认
           用户激活后的几秒，而这段飞行是 3.8 秒——Chrome 的窗口刚好 5 秒，Safari 更短，
           所以被拦是常态而不是意外。被拦时退回同标签跳转：人是要求去那一页的，
           停在原地比换标签更糟。onDone 回调让动画脚本把「结束」交回这里，
           否则它自己去 location.href，这一页就会被覆盖。 */
        (function () {
          var still = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
          var saveData = !!(navigator.connection && navigator.connection.saveData);
          var noPreload = still || saveData;
          var overlay = document.getElementById('warp-flight');
          var stage = document.getElementById('warp-flight-stage');
          var skipBtn = document.getElementById('warp-flight-skip');
          var targetEl = document.getElementById('warp-flight-target');
          var cards = document.querySelectorAll('.friend-card');
          if (!overlay || !stage || !cards.length) return;

          var ASSET_VER = '{{warpFlightVer}}';
          var FLIGHT_SRC = {{warpFlightAssetURL}};
          var THREE_SRC = {{threeOceanAssetURL}};
          var TEX_SRCS = [
            {{oceanCloudsAssetURL}},
            {{oceanSeaAssetURL}},
            {{oceanRaysAssetURL}}
          ];
          var loading = false, failed = false, current = null, flying = false;
          var loadTimer = null;
          var flightWaiters = [];
          var texPromises = null;
          var threeP = null;
          var warmTimer = 0, warmed = false;
          function clearLoadTimer() {
            if (loadTimer) { window.clearTimeout(loadTimer); loadTimer = null; }
          }
          // Every flight gets a sequence number. A reader who presses 「跳过」 while the bundle is
          // still downloading goes straight to the site — and that load then completes with a live
          // callback pointing at a flight nobody is watching. Without this guard it replayed the
          // animation over the page the reader had already left and opened the tab a second time.
          //
          // 每趟飞行都有一个序号。读者在动画包还在下载时按「跳过」，会直接去对方站点——
          // 而那次加载随后完成，带着一个指向「已经没人看的飞行」的回调。
          // 少了这道守卫，它会在读者已经离开的页面上重播动画，并再开一次窗口。
          var seq = 0;

          /* 开新标签：只有 window.open 抛错（被直接拒绝）才在这里导航。
             返回值 null 不是被拦截的证据——Chrome 拦截时返回 null，内嵌 webview 成功开标签
             也返回 null 且焦点不动，这一页实测过。站主的规则是「不要覆盖当前页」，
             所以读不到结果时按已打开处理：文章不能被替换，读者可以再点一次。 */
          function openTab(url) {
            var w = null;
            try { w = window.open(url, '_blank'); } catch (e) { return false; }
            if (w) { try { w.opener = null; } catch (e) {} }
            return true;
          }

          function go(url) {
            if (!url) return;
            if (openTab(url) === false) window.location.href = url;
          }

          function lock(on) { document.body.classList.toggle('warp-flight-lock', !!on); }

          /* 把遮罩与 body 的锁一起复位。动画结束、读者跳过、以及任何一步失败都走这里——
             否则遮罩与锁会留在原地，读者回来时看到一张盖住的页面。 */
          function reset() {
            clearLoadTimer();
            overlay.classList.remove('is-on');
            overlay.classList.remove('is-3d-ready');
            overlay.hidden = true;
            overlay.setAttribute('aria-hidden', 'true');
            overlay.style.backgroundColor = '';
            lock(false);
            flying = false;
            seq++;
          }

          /* 跳过。飞行中交给动画脚本自己收尾（它会触发 onDone），
             还没开始或加载失败时直接复位并前往目标——跳过永远要有个去处。 */
          function skip() {
            if (window.__WFLIGHT && window.__WFLIGHT.skip) { window.__WFLIGHT.skip(); return; }
            var url = current;
            reset();
            go(url);
          }

          /* 同轮并行：三张贴图通过 <img> 立即并发拉取并解码，结果作为 texPromises 交给动画脚本复用。 */
          function startTexLoad() {
            if (texPromises) return texPromises;
            texPromises = TEX_SRCS.map(function (src) {
              return new Promise(function (resolve, reject) {
                var img = new Image();
                img.decoding = 'async';
                img.onload = function () {
                  if (img.decode) {
                    img.decode().then(function () { resolve(img); }, function () { resolve(img); });
                  } else {
                    resolve(img);
                  }
                };
                img.onerror = function () { reject(new Error('texture load failed')); };
                img.src = src;
              });
            });
            for (var i = 0; i < texPromises.length; i++) {
              texPromises[i].catch(function () {});
            }
            return texPromises;
          }

          /* 同轮并行：three-ocean.min.js 与 warp-flight.js、三张 WebP 同时发起请求。 */
          function ensureThree() {
            if (window.__OCEAN_THREE) return Promise.resolve(true);
            if (threeP) return threeP;
            threeP = new Promise(function (resolve) {
              var s = document.createElement('script');
              s.src = THREE_SRC;
              s.async = true;
              s.onload = function () {
                if (!window.__OCEAN_THREE) threeP = null;
                resolve(!!window.__OCEAN_THREE);
              };
              s.onerror = function () {
                threeP = null;
                resolve(false);
              };
              document.head.appendChild(s);
            });
            threeP.catch(function () {});
            return threeP;
          }

          function ensureFlight(cb) {
            if (window.__WFLIGHT) { cb(true); return; }
            if (failed) { cb(false); return; }
            flightWaiters.push(cb);
            if (loading) return;
            loading = true;
            var s = document.createElement('script');
            s.src = FLIGHT_SRC;
            s.async = true;
            s.onload = function () {
              loading = false;
              var ok = !!window.__WFLIGHT;
              var ws = flightWaiters; flightWaiters = [];
              for (var i = 0; i < ws.length; i++) { try { ws[i](ok); } catch (e) {} }
            };
            s.onerror = function () {
              failed = true; loading = false;
              var ws = flightWaiters; flightWaiters = [];
              for (var i = 0; i < ws.length; i++) { try { ws[i](false); } catch (e) {} }
            };
            document.head.appendChild(s);
          }

          /* 主题在点击那一刻读一次：读者可能刚在页头切过明暗，动画必须跟着变。
             顺序与动画脚本一致：<html class="dark"> 优先，没有 light 类时才看系统偏好。 */
          function currentTheme() {
            var de = document.documentElement;
            if (de && de.classList) {
              if (de.classList.contains('dark')) return 'dark';
              if (de.classList.contains('light')) return 'light';
            }
            if (window.matchMedia && window.matchMedia('(prefers-color-scheme:dark)').matches) return 'dark';
            return 'light';
          }

          function fly(card) {
            var url = card.getAttribute('href') || '';
            if (!url) return;
            // A flight already in progress: the overlay covers the page, so a second click can
            // only be a stray tap on the animation. Ignoring it is what the reader expects —
            // and it is also what keeps two flights from sharing one canvas.
            //
            // 已经在飞行中：遮罩盖着页面，第二次点击只可能是误触。忽略它正是读者的预期，
            // 也是防止两趟飞行共用一块画布的那道门。
            if (flying) return;
            var name = card.getAttribute('data-name') || '';
            var host = '';
            try { host = new URL(url, location.href).host; } catch (e) { host = url; }
            if (still) { go(url); return; }
            current = url;
            flying = true;
            var flightSeq = ++seq;
            clearLoadTimer();
            if (targetEl) { targetEl.textContent = name || host; }
            /* .shell 上可能残留「穿越抵达」的缩放 transform。带 transform 的祖先会让
               position:fixed 锚到祖先而不是视口，遮罩会缩成文章列宽、艺术字被裁掉。
               先挂到 body，再取消 hidden / 开始测量，遮罩才是整屏。 */
            if (overlay.parentNode !== document.body) document.body.appendChild(overlay);
            overlay.classList.remove('is-3d-ready');
            overlay.hidden = false;
            overlay.setAttribute('aria-hidden', 'false');
            overlay.classList.add('is-on');
            lock(true);
            /* 4 秒安全超时：脚本或 3D 场景迟迟不就绪时，不让读者卡在加载遮罩上。 */
            loadTimer = window.setTimeout(function () {
              if (flying && flightSeq === seq) {
                if (window.__WFLIGHT && window.__WFLIGHT.skip) { try { window.__WFLIGHT.skip(); } catch (e) {} }
                reset();
                go(url);
              }
            }, 4000);
            // 同轮全并行发起：warp-flight.js、three-ocean.min.js 与三张 WebP 同时开始加载。
            var texP = startTexLoad();
            var threeReady = ensureThree();
            ensureFlight(function (ok) {
              // Skipped, or a newer flight took over while this one was loading: do nothing at all.
              // 已跳过，或加载期间已有新一趟飞行接手：什么都不做。
              if (!flying || flightSeq !== seq) { return; }
              if (!ok) { clearLoadTimer(); reset(); go(url); return; }
              try {
                /* onDone 交回本页面：动画脚本自己会在没有 onDone 时用 location.href 覆盖当前页，
                   而这里要的是「这一页留着，对方站点去新标签」。回调里先复位遮罩状态再开窗，
                   否则遮罩与 body 的锁会留在原地，回来时看到一张盖住的页面。

                   flying 也必须在这里复位：源页现在会留下来，不复位的话第二次点击会被
                   上面那道守卫永久吞掉——那会把「能播一次」变成「只能播一次」。 */
                window.__WFLIGHT.start({
                  name: name, url: url,
                  theme: currentTheme(), assetVer: ASSET_VER,
                  threeSrc: THREE_SRC,
                  threePromise: threeReady,
                  texUrls: TEX_SRCS,
                  texPromises: texP,
                  onReady: function () {
                    if (flying && flightSeq === seq) {
                      clearLoadTimer();
                      overlay.classList.add('is-3d-ready');
                    }
                  },
                  onDone: function () {
                    clearLoadTimer();
                    reset();
                    go(url);
                  }
                });
              } catch (e) {
                // reset(), not just flying = false: a throw here left the black overlay covering the
                // page with no way to dismiss it.
                //
                // 调 reset() 而不是只把 flying 置回 false：这里抛错会把黑色遮罩留在页面上、关不掉。
                reset();
                go(url);
              }
            });
          }

          Array.prototype.forEach.call(cards, function (card) {
            card.addEventListener('click', function (ev) {
              if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
              if (!card.getAttribute('href')) return;
              ev.preventDefault();
              fly(card);
            });
            card.addEventListener('pointerenter', function (ev) {
              if (ev && ev.pointerType === 'touch') return;
              scheduleWarmup();
            });
            card.addEventListener('pointerleave', function () { cancelWarmup(); });
            card.addEventListener('pointercancel', function () { cancelWarmup(); });
            card.addEventListener('touchstart', function () {
              cancelWarmup();
              warmup();
            }, { passive: true });
          });

          /* 右上角那枚显式按钮：按下它不能被遮罩的点击处理器再算一次，因此截住传播。 */
          if (skipBtn) {
            skipBtn.addEventListener('click', function (ev) {
              ev.stopPropagation();
              skip();
            });
          }

          /* Escape 是键盘用户的跳过键，只在遮罩打开时生效。 */
          document.addEventListener('keydown', function (ev) {
            if (ev.key !== 'Escape' || overlay.hidden) return;
            ev.preventDefault();
            skip();
          });

          /* 点击画面随时跳过；skip 在 start 之前调用也安全——
             动画脚本会看到 SKIPPED，并在 init 完成时直接触发完成回调。 */
          overlay.addEventListener('click', function () { skip(); });

          /* 从浏览器往返缓存（BFCache）返回时复位遮罩，避免残留旧状态。 */
          window.addEventListener('pageshow', function (ev) {
            if (ev && ev.persisted) { reset(); }
          });

          /* 克制意图预热：桌面端悬停 150ms 防抖（离开取消），移动端 touchstart 立即预热。
             仅预热 HTTP 缓存与图片解码，不执行脚本、不建 WebGL 上下文；
             prefers-reduced-motion 与 saveData 省流模式绝不预拉。 */
          function prefetch(as, href) {
            var link = document.createElement('link');
            link.rel = 'prefetch';
            link.as = as;
            link.href = href;
            document.head.appendChild(link);
          }
          function warmup() {
            if (noPreload || warmed || window.__WFLIGHT || failed) return;
            warmed = true;
            prefetch('script', FLIGHT_SRC);
            prefetch('script', THREE_SRC);
            startTexLoad();
          }
          function scheduleWarmup() {
            if (noPreload || warmed || flying) return;
            if (warmTimer) return;
            warmTimer = window.setTimeout(function () {
              warmTimer = 0;
              warmup();
            }, 150);
          }
          function cancelWarmup() {
            if (warmTimer) { window.clearTimeout(warmTimer); warmTimer = 0; }
          }
        })();
        </script>
        {{end}}
      </article>
    </main>

{{if .TOC}}
    <aside class="rail">
      <div class="panel sticky toc"{{if .TOCFold}} data-toc-fold="1"{{end}} data-toc-ready="1">
        <div class="nav-title">本页目录</div>
        {{if .TOCGroups}}
          {{range tocnodes .TOCGroups .TOCFold}}{{template "tocnode" .}}{{end}}
        {{else}}
          {{range .TOC}}<a href="#{{.ID}}" class="toc-h{{.Level}}"><span class="t">{{.Text}}</span></a>{{end}}
        {{end}}
      </div>
    </aside>
{{end}}
  </div>

  <footer class="footer">
    <div>由 <a href="https://obsidian.md" target="_blank" rel="noopener noreferrer">Obsidian</a> 提供内容支持</div>
    {{template "footer-legal" .}}
  </footer>
</div>
{{if .WaveJS}}<script>{{.WaveJS}}</script>{{end}}
{{if .TOC}}<script>
/* 目录滚动高亮 —— 与文章页同一段渐进增强；脚本不执行时目录链接仍可点击跳转。
   层级折叠、aria-current 与自动居中跟随也与文章页一致，只是这里更紧凑：
   页面笔记的目录很少长到需要展开/收起子树，但同一个组件不该在两处表现不同。

   The same enhancement as the article page: folding, aria-current and the centred follow-scroll.
   Written compactly because a page note's outline is rarely long enough to fold, but the same
   component must not behave differently in two places. */
(function () {
  var toc = document.querySelector('.toc');
  var links = document.querySelectorAll('.toc a[href^="#"]');
  if (!links.length) return;
  var pairs = [];
  Array.prototype.forEach.call(links, function (a) {
    // Same decoding as the article page: the fragment is percent-encoded by the template.
    // 与文章页相同的解码：片段被模板做过百分号编码。
    var id = a.getAttribute('href').slice(1);
    try { id = decodeURIComponent(id); } catch (e) {}
    var el = document.getElementById(id);
    if (el) pairs.push({ a: a, el: el, grp: a.closest ? a.closest('.toc-grp') : null });
  });
  if (!pairs.length) return;

  function scrollBox(el) {
    var p = el;
    while (p && p.nodeType === 1 && p !== document.body) {
      var cs = window.getComputedStyle(p);
      if ((cs.overflowY === 'auto' || cs.overflowY === 'scroll') && p.scrollHeight > p.clientHeight + 2) return p;
      p = p.parentNode;
    }
    return null;
  }
  var box = toc ? scrollBox(toc) : null;
  // 脚本接手了折叠，才让 CSS 开始收起子树。
  // 在此之前（脚本未执行、或执行失败）全部展开，目录至少是完整的。
  //
  // The CSS only starts folding once the script is running: before that — and if it fails — every
  // subtree stays open, so the outline is at least complete.
  if (toc) { toc.setAttribute('data-toc-ready', '1'); }

  function setOpen(grp, on) {
    if (!grp) return;
    grp.classList.toggle('is-open', on);
    var btn = grp.querySelector(':scope > [data-toc-fold-btn]');
    if (!btn) {
      var kids = grp.children || [];
      for (var i = 0; i < kids.length; i++) {
        if (kids[i].hasAttribute && kids[i].hasAttribute('data-toc-fold-btn')) { btn = kids[i]; break; }
      }
    }
    if (btn) btn.setAttribute('aria-expanded', on ? 'true' : 'false');
  }

  if (toc) {
    Array.prototype.forEach.call(toc.querySelectorAll('[data-toc-fold-btn]'), function (btn) {
      btn.addEventListener('click', function (ev) {
        ev.preventDefault();
        ev.stopPropagation();
        var grp = btn.closest ? btn.closest('.toc-grp') : null;
        if (!grp) return;
        grp.setAttribute('data-manual', '1');
        setOpen(grp, !grp.classList.contains('is-open'));
      });
    });
  }

  var foldable = !!(toc && toc.getAttribute('data-toc-fold') === '1');
  var activeGrp = null;
  function ancestorsOf(grp) {
    var out = [];
    var p = grp && grp.parentElement ? grp.parentElement.closest('.toc-grp') : null;
    while (p) {
      out.push(p);
      p = p.parentElement ? p.parentElement.closest('.toc-grp') : null;
    }
    return out;
  }
  function setAutoOpen(grp, on) {
    if (!grp || grp.getAttribute('data-manual') === '1') return;
    setOpen(grp, on);
  }
  function follow(grp) {
    if (!foldable || !grp || grp === activeGrp) return;
    activeGrp = grp;
    var chain = [grp].concat(ancestorsOf(grp));
    Array.prototype.forEach.call(toc.querySelectorAll('.toc-grp.has-sub'), function (g) {
      setAutoOpen(g, chain.indexOf(g) >= 0);
    });
  }

  function reveal(a) {
    if (!box) return;
    var r = a.getBoundingClientRect(), b = box.getBoundingClientRect();
    if (r.top >= b.top + 24 && r.bottom <= b.bottom - 24) return;
    var target = box.scrollTop + (r.top - b.top) - (b.height - r.height) / 2;
    if (target < 0) target = 0;
    var max = box.scrollHeight - box.clientHeight;
    if (target > max) target = max;
    try { box.scrollTo({ top: target, behavior: 'smooth' }); } catch (e) { box.scrollTop = target; }
  }

  var lastCur = -2;
  var userScrolled = false;
  var spy = function () {
    var y = window.scrollY || document.documentElement.scrollTop || 0;
    var probe = y + 130, cur = -1;
    for (var i = 0; i < pairs.length; i++) {
      if (pairs[i].el.getBoundingClientRect().top + y <= probe) cur = i;
    }
    for (var j = 0; j < pairs.length; j++) {
      var on = j === cur;
      pairs[j].a.classList.toggle('on', on);
      if (on) pairs[j].a.setAttribute('aria-current', 'location');
      else pairs[j].a.removeAttribute('aria-current');
    }
    if (cur < 0) return;
    if (userScrolled || y > 8) follow(pairs[cur].grp);
    if (cur !== lastCur) { lastCur = cur; reveal(pairs[cur].a); }
  };
  window.addEventListener('scroll', function () { userScrolled = true; spy(); }, { passive: true });
  spy();
})();
</script>{{end}}
{{if .AskEnabled}}
<div id="ask-root"></div>
<script src="/blog/ask.js?v={{assetVer}}" defer></script>
<script src="/blog/sheet.js?v={{assetVer}}" defer></script>
{{end}}
<script src="/blog/feed.js?v={{assetVer}}" defer></script>
<script src="/blog/lightbox.js?v={{assetVer}}" defer></script>
<script src="/blog/code.js?v={{assetVer}}" defer></script>
<!-- 站内搜索（Worker 2A）。页面笔记不走 bloghead 片段，因此自己带上这一行。
     Site search. A page note does not use the shared head partial, so it carries its own line.
     The token is searchAssetVer too, the same constant bloghead and the article page use. -->
<script defer src="/blog/search.js?v={{searchAssetVer}}"></script>
<script defer src="/blog/changelog.js?v={{changelogAssetVer}}"></script>
<script defer src="/blog/snow.js?v={{snowAssetVer}}"></script>
<script defer src="/blog/fireworks.js?v={{fireworksAssetVer}}"></script>

  <!-- Mobile edge tabs and their drawers.
       Only rendered on reading pages: the home page has no in-page outline, and its side columns
       are content rather than something a reader wants to move out of the way.

       The two side columns are turned into drawers by CSS alone — no content is duplicated here.
       Copying the tree into a second container would mean two places to keep in sync, and the
       server already rendered exactly one.

       移动端边缘书签与抽屉。
       只在阅读页渲染:首页没有本页目录,而它的侧栏是内容本身,
       不是读者会想暂时让开的东西。

       两个侧栏由 CSS 直接变成抽屉,这里没有复制任何内容。
       把目录树复制进第二个容器意味着两处要同步,而服务端已经恰好渲染了一份。 -->
  <!-- 页面笔记是终点，不是中转站：全局目录在这里本来就不存在，
       所以只留一个本页大纲的书签。 -->

  <!-- 页面笔记的三点胶囊：首页 · 漫游 · 问道。
       比阅读页少两格，因为这两种东西在这一页上不存在 —— 全局目录没有（页面是终点），
       局部图谱也没有（本页不携带图谱）。少两格比给对方一个点了没反应的键诚实。 -->
  <div class="dock dock-collapsible" id="fns-dock" role="group" aria-label="页面入口" data-slot="0" style="--dock-n:{{if .TOC}}3{{else}}2{{end}}">
    <button type="button" class="dock-orb" id="fns-orb" aria-label="展开页面入口" aria-expanded="false">
      <span class="taiji-lottie" data-lottie="code">
        <svg class="taiji" viewBox="0 0 24 24" aria-hidden="true">
        <circle cx="12" cy="12" r="9.1" fill="none" stroke="currentColor" stroke-width="1.35"/>
        <path d="M12 2.9a4.55 4.55 0 0 1 0 9.1 4.55 4.55 0 0 0 0 9.1" fill="currentColor"/>
        <circle cx="12" cy="7.45" r="1.3" fill="var(--card)"/>
        <circle cx="12" cy="16.55" r="1.3" fill="currentColor"/>
      </svg>
      </span>
    </button>
    <span class="dock-thumb" aria-hidden="true"></span>
    {{if .TOC}}<button type="button" class="dock-b" data-i="0" id="dock-toc" aria-label="本页大纲" aria-expanded="false">
      <svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M5.75 2.5h8.5a.75.75 0 0 1 0 1.5h-8.5a.75.75 0 0 1 0-1.5Zm0 5h8.5a.75.75 0 0 1 0 1.5h-8.5a.75.75 0 0 1 0-1.5Zm0 5h8.5a.75.75 0 0 1 0 1.5h-8.5a.75.75 0 0 1 0-1.5ZM2 14a1 1 0 1 1 0-2 1 1 0 0 1 0 2Zm1-6a1 1 0 1 1-2 0 1 1 0 0 1 2 0ZM2 4a1 1 0 1 1 0-2 1 1 0 0 1 0 2Z"/></svg>
    </button>{{end}}
    <button type="button" class="dock-b" data-i="1" id="dock-home" aria-label="回首页">
      <svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M6.906.664a1.749 1.749 0 0 1 2.187 0l5.25 4.2c.415.332.657.835.657 1.367v7.019A1.75 1.75 0 0 1 13.25 15h-3.5a.75.75 0 0 1-.75-.75V9H7v5.25a.75.75 0 0 1-.75.75h-3.5A1.75 1.75 0 0 1 1 13.25V6.23c0-.531.242-1.034.657-1.366l5.25-4.2Zm1.25 1.171a.25.25 0 0 0-.312 0l-5.25 4.2a.25.25 0 0 0-.094.196v7.019c0 .138.112.25.25.25H5.5V8.25a.75.75 0 0 1 .75-.75h3.5a.75.75 0 0 1 .75.75v5.25h2.75a.25.25 0 0 0 .25-.25V6.23a.25.25 0 0 0-.094-.195Z"/></svg>
    </button>
    <button type="button" class="dock-b" data-i="2" id="dock-ask" aria-label="问道 · 向知识库提问" aria-expanded="false" data-ask-open>
      <svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M1.75 1h8.5c.966 0 1.75.784 1.75 1.75v5.5A1.75 1.75 0 0 1 10.25 10H7.061l-2.574 2.573A1.458 1.458 0 0 1 2 11.543V10h-.25A1.75 1.75 0 0 1 0 8.25v-5.5C0 1.784.784 1 1.75 1ZM1.5 2.75v5.5c0 .138.112.25.25.25h1a.75.75 0 0 1 .75.75v2.19l2.72-2.72a.749.749 0 0 1 .53-.22h3.5a.25.25 0 0 0 .25-.25v-5.5a.25.25 0 0 0-.25-.25h-8.5a.25.25 0 0 0-.25.25Zm13 2a.25.25 0 0 0-.25-.25h-.5a.75.75 0 0 1 0-1.5h.5c.966 0 1.75.784 1.75 1.75v5.5A1.75 1.75 0 0 1 14.25 12H14v1.543a1.458 1.458 0 0 1-2.487 1.03L9.22 12.28a.749.749 0 0 1 .326-1.275.749.749 0 0 1 .734.215l2.22 2.22v-2.19a.75.75 0 0 1 .75-.75h1a.25.25 0 0 0 .25-.25Z"/></svg>
    </button>
  </div>
  <script>
  (function () {
    var b = document.body;
    var dock = document.getElementById('fns-dock');
    var tabToc = document.getElementById('dock-toc');
    var scrim = document.getElementById('fns-scrim');
    if (!dock || !scrim) return;

    var TOC = 'drawer-toc';
// Collapsed capsule, same behaviour as the card page: one round key until asked, and it closes
// again the moment a click lands outside it.
// 收起的胶囊，与名片页同一套行为：在读者要之前只是一个圆键，而任何落在它外面的点击都会让它收回。
(function () {
  var orb = document.getElementById('fns-orb');
  if (!dock || !orb) { return; }
  function setOpen(on) {
    dock.classList.toggle('is-open', on);
    orb.setAttribute('aria-expanded', on ? 'true' : 'false');
    if (on) {
      orb.inert = true;
      orb.setAttribute('inert', '');
      orb.setAttribute('tabindex', '-1');
    } else {
      orb.inert = false;
      orb.removeAttribute('inert');
      orb.removeAttribute('tabindex');
    }
    Array.prototype.forEach.call(dock.querySelectorAll('.dock-b'), function (btn) {
      if (on) {
        btn.inert = false;
        btn.removeAttribute('inert');
        btn.removeAttribute('tabindex');
      } else {
        btn.inert = true;
        btn.setAttribute('inert', '');
        btn.setAttribute('tabindex', '-1');
      }
    });
  }
  setOpen(false);
  orb.addEventListener('click', function (ev) {
    ev.stopPropagation();
    var opening = !dock.classList.contains('is-open');
    // Expanding announces itself first: the orb plays once, then the dock opens. A second press
    // while it plays is dropped rather than queued.
    //
    // 展开先自我通报：球播一遍，然后胶囊打开。播放期间的第二次按压直接丢弃，而不是排队。
    if (opening && window.fnsOrbPlay) {
      if (orb.getAttribute('data-playing') === '1') { return; }
      orb.setAttribute('data-playing', '1');
      window.fnsOrbPlay(function () {
        orb.removeAttribute('data-playing');
        setOpen(true);
      });
      return;
    }
    setOpen(!dock.classList.contains('is-open'));
  });
  document.addEventListener('click', function (ev) {
    if (dock.classList.contains('is-open') && !dock.contains(ev.target)) { setOpen(false); }
  });
  Array.prototype.forEach.call(dock.querySelectorAll('.dock-b'), function (b) {
    b.addEventListener('click', function () { setOpen(false); });
  });
})();
{{dockaway}}
    var SLIDE = 300;
    // 跨页进来时让胶囊自己重组一次：读者因此知道这一条的顺序与上一页不同。
    // 只在站内导航时播；首屏进入网站不播，那会显得页面一直在加载。
    (function () {
      var ref = document.referrer || '';
      var sameSite = ref && ref.indexOf(location.protocol + '//' + location.host) === 0;
      /* 必须比 pathname 全等，不能用子串包含：
       从 /blog/about 回 /blog 时，referrer 里同样含 "/blog"，
       子串判断会把这次真实跨页当成"同页刷新"，整段动画不播。
       （/blog 是 /blog/about 的前缀，任何这种前缀关系都会误判。） */
    var samePage = false;
    try { samePage = new URL(ref).pathname === location.pathname; } catch (e) { samePage = false; }
      var reduce = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
      if (!sameSite || samePage || reduce) { return; }
      /* 先量出自然宽度，再交给动画当终点。
         量的时候 --dock-w 还没写，.dock 的宽度是 auto，量到的就是真实值；
         先写再量会把宽度锁成上一次的值。 */
      dock.style.setProperty('--dock-w', dock.offsetWidth + 'px');
      dock.classList.add('is-in');
      setTimeout(function () { dock.classList.remove('is-in'); }, 900);
    })();

    function slide(i) { if (dock) { dock.style.setProperty('--slot', i); ripple(); } }
    function ripple() {
      var thumb = dock && dock.querySelector('.dock-thumb');
      if (thumb) { thumb.classList.add('is-live'); }
    }
    function hum(ms) { if (navigator.vibrate) { try { navigator.vibrate(ms); } catch (e) {} } }
    function prefetch(href) {
      try { fetch(href, { credentials: 'same-origin' }).catch(function () {}); } catch (e) {}
    }
    // 穿越的包装：脚本没就绪或用户要减少动效时，退回普通跳转。
    // 直接调 window.fnsWarp 会在它尚未定义时抛错，按钮就变成"点了没反应"——
    // 这正是这次要修的问题，不能再用一个可能不存在的函数去修它。
    function warp(url) {
      if (!url) { return; }
      if (typeof window.fnsWarp === 'function') { window.fnsWarp(url); return; }
      location.href = url;
    }
    function bind(id, slot, fn) {
      var el = document.getElementById(id);
      if (!el) return;
      el.addEventListener('click', function (e) {
        slide(slot); hum(10);
        if (fn) fn(e);
      });
    }
    bind('dock-home', 1, function () {
      warp('/blog');
    });

    // 问道由 ask 脚本的 data-ask-open 接管，这里只管滑块与震动。
    bind('dock-ask', 2, null);

    var rail = document.querySelector('.rail');
    var lastMode = null;
    var lastTrigger = null;
    var lastMobile = (window.innerWidth || 0) <= 860;

    function setInert(el, on) {
      if (!el) { return; }
      el.inert = !!on;
      if (on) { el.setAttribute('inert', ''); }
      else { el.removeAttribute('inert'); }
    }
    function setHidden(el, hidden) {
      if (!el) { return; }
      if (hidden) { el.setAttribute('aria-hidden', 'true'); }
      else { el.setAttribute('aria-hidden', 'false'); }
    }
    function clearHidden(el) {
      if (!el) { return; }
      el.removeAttribute('aria-hidden');
    }
    function focusDrawer(panel) {
      if (!panel) { return; }
      if (!panel.hasAttribute('tabindex')) { panel.setAttribute('tabindex', '-1'); }
      try { panel.focus(); } catch (e) {}
    }
    function clearAllInert() {
      setInert(dock, false); clearHidden(dock);
      setInert(rail, false); clearHidden(rail);
    }
    function syncMobileClosed() {
      var mobile = (window.innerWidth || 0) <= 860;
      lastMobile = mobile;
      if (mobile) {
        if (!lastMode) {
          setInert(rail, true); setHidden(rail, true);
          setInert(dock, false); clearHidden(dock);
        }
      } else {
        clearAllInert();
      }
    }

    function set(open) {
      var wasOpen = !!lastMode;
      var opening = !!open;
      if (opening && !lastMode) {
        var active = document.activeElement;
        if (active && active !== b && active !== document.documentElement) {
          lastTrigger = active;
        } else {
          lastTrigger = tabToc;
        }
      }
      b.classList.remove(TOC);
      if (open) b.classList.add(TOC);

      scrim.hidden = !open;
      if (tabToc) tabToc.setAttribute('aria-expanded', open ? 'true' : 'false');

      // Lock the page behind the drawer. Without it a swipe on the scrim scrolls the article
      // underneath, which reads as the drawer sliding rather than the page staying put.
      //
      // 抽屉打开时锁住身后的页面。否则在遮罩上滑动会滚动下面的正文,
      // 看起来像抽屉在滑,而不是页面停在原地。
      b.style.overflow = open ? 'hidden' : '';
      if (opening) {
        // 顺序：先把焦点移入抽屉，再给背景胶囊设 inert / aria-hidden。
        focusDrawer(rail);
        setInert(dock, true); setHidden(dock, true);
        setInert(rail, false); setHidden(rail, false);
        lastMode = TOC;
        // 告诉问答与图谱：我开了。
        try { document.dispatchEvent(new CustomEvent('fns:panel-open', { detail: { who: 'drawer' } })); } catch (e) {}
      } else {
        // 关闭：先撤销面板与背景的 inert / aria-hidden，再把焦点还给触发按钮。
        setInert(dock, false); clearHidden(dock);
        setInert(rail, false); clearHidden(rail);
        var restore = lastTrigger;
        if (!restore || !restore.isConnected) { restore = tabToc; }
        lastMode = null;
        lastTrigger = null;
        if (wasOpen && restore && typeof restore.focus === 'function') {
          try { restore.focus(); } catch (e) {}
        }
        syncMobileClosed();
      }
    }

    if (tabToc) {
      tabToc.addEventListener('click', function () {
        set(!b.classList.contains(TOC));
      });
    }
  // 别人打开了，我收自己。
  document.addEventListener('fns:panel-open', function (ev) {
    var who = ev && ev.detail ? ev.detail.who : '';
    if (who === 'drawer') { return; }
    if (b.classList.contains('drawer-toc') || b.classList.contains('drawer-nav')) { set(null); }
  });
    scrim.addEventListener('click', function () { set(null); });

    // Escape closes. A drawer that covers the page and ignores the keyboard is a trap.
    // Escape 关闭。一个盖住页面又不响应键盘的抽屉是一个陷阱。
    document.addEventListener('keydown', function (e) {
      if (e.key === 'Escape') set(null);
    });

    // Following a link inside a drawer closes it. Without this the target lands behind the scrim
    // and the reader has to dismiss something they never opened.
    //
    // 点击抽屉里的链接后关闭它。否则目标内容落在遮罩后面,
    // 读者得去关一个他并没有打开的东西。
    var links = document.querySelectorAll('.aside a[href], .rail a[href]');
    Array.prototype.forEach.call(links, function (a) {
      a.addEventListener('click', function () { setTimeout(function () { set(null); }, 60); });
    });

    syncMobileClosed();
    window.addEventListener('resize', function () {
      var mobile = (window.innerWidth || 0) <= 860;
      if (mobile === lastMobile) { return; }
      lastMobile = mobile;
      if (mobile) {
        if (!lastMode) { syncMobileClosed(); }
      } else {
        clearAllInert();
        if (lastMode) {
          b.classList.remove(TOC);
          scrim.hidden = true;
          if (tabToc) tabToc.setAttribute('aria-expanded', 'false');
          b.style.overflow = '';
          lastMode = null;
          lastTrigger = null;
        }
      }
    }, { passive: true });
  })();
  </script>
<!-- 回顶按钮：与文章页同一枚、同一位置（顶部正中央）。页面笔记也是长文，读者滚到深处同样需要
     一条回去的路；脚本就是共用的那一份 blogReadProgJS，因此这里不会长出第二套行为。
     底部胶囊正上方那枚进度环在文章页已经撤掉，这一页从来没有过——两页现在一致。 -->
<button type="button" class="to-top" id="fns-top" aria-label="回到顶部">
  <svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M8 3.5 3.5 8l.9.9L7.5 5.8V13h1V5.8l3.1 3.1.9-.9Z"/></svg>
</button>
<script>{{readprogjs}}</script>
</body>
</html>` + blogTopNav))

// blogErrorView is the data for the shared error page (404 / not published / blog disabled
// / render failure). It deliberately carries no navigation tree: an error page must not cost
// another full query pass to render.
//
// blogErrorView 是公共错误页（404 / 未公开 / 博客关闭 / 渲染失败）的数据。
// 它刻意不携带导航树：错误页不应为了渲染再付一次完整查询的代价。
type blogErrorView struct {
	Title    string
	SiteName string
	CSS      template.CSS
	Code     int
	Heading  string
	Message  string
	Hints    []string
	// 备案号：空表示不渲染那一行。见 config.BlogConfig.ICP。
	ICP     string
	MPS     string
	MPSCode string
}

// blogErrorTmpl renders the shared error page. Same skeleton as the home and article
// templates (backdrop / topbar / footer, same design tokens) so a dead link lands on a page
// that still looks like the site rather than on a bare line of text.
//
// blogErrorTmpl 渲染公共错误页。骨架与首页、文章页模板相同（点阵背景 / 顶栏 / 页脚，
// 同一套设计令牌），使失效链接落在一个仍然像本站的页面上，而不是一行裸文本。
var blogErrorTmpl = template.Must(template.New("blog-error").Funcs(blogAssetFuncs).Parse(blogFooterLegal + `{{define "tocnode"}}<div class="toc-grp{{if .Children}} has-sub{{if .Open}} is-open{{end}}{{end}}" data-grp="{{.Entry.ID}}">{{if .Children}}<button type="button" class="toc-fold" data-toc-fold-btn aria-expanded="{{if .Open}}true{{else}}false{{end}}" aria-label="展开或收起「{{.Entry.Text}}」的小节"><svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M6.4 4.4a.75.75 0 0 1 1.06 0L11.6 8.6a.75.75 0 0 1 0 1.06l-4.14 4.14a.75.75 0 1 1-1.06-1.06L9.9 9.13 6.4 5.46a.75.75 0 0 1 0-1.06Z"/></svg></button>{{end}}<a href="#{{.Entry.ID}}" class="toc-h{{.Entry.Level}}{{if .Entry.IsRefsSection}} toc-refs{{end}}" data-level="{{.Entry.Level}}"{{if .Entry.ParentID}} data-parent="{{.Entry.ParentID}}"{{end}}{{if .Entry.IsRefsSection}} data-refs="1"{{end}}><span class="t">{{.Entry.Text}}</span></a>{{if .Children}}<div class="toc-sub">{{range .Children}}{{template "tocnode" .}}{{end}}</div>{{end}}</div>{{end}}<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<link rel="icon" type="image/svg+xml" href="/blog/icon.svg">
<link rel="apple-touch-icon" sizes="180x180" href="/blog/apple-touch-icon.png">
<script>{{themejs}}</script>
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}}</title>
<meta name="robots" content="noindex, nofollow">
<meta name="theme-color" content="#eae9e3">
<style>{{.CSS}}</style>
</head>
<body class="is-error">
<div class="backdrop"></div>
<div class="shell">
  <header class="topbar"><div class="topbar-inner">
    <div class="brand">
      <a class="brand-mark" href="/blog" title="返回首页"><img src="/blog/icon-mark.svg" alt="" width="34" height="34"></a>
      <div style="min-width:0">
        <a class="brand-name" href="/blog">{{.SiteName}}</a>
        <div class="brand-sub">笔记</div>
      </div>
    </div>
    <div class="topbar-spacer"></div>
    <nav class="crumb"><a href="/blog">首页</a></nav>
  </div></header>

  <main class="errwrap">
    <section class="card errcard">
      <div class="errcode">{{.Code}}</div>
      <h1 class="errtitle">{{.Heading}}</h1>
      <p class="errmsg">{{.Message}}</p>
      {{if .Hints}}
      <ul class="errhints">{{range .Hints}}<li>{{.}}</li>{{end}}</ul>
      {{end}}
      <div class="erracts"><a class="errbtn" href="/blog">返回首页</a></div>
    </section>
  </main>

  <footer class="footer">
    <div>由 <a href="https://obsidian.md" target="_blank" rel="noopener noreferrer">Obsidian</a> 提供内容支持</div>
    {{template "footer-legal" .}}
  </footer>
</div>
</body>
</html>`))

// ── SVG helpers ──────────────────────────────────────────────────────

// graphLabelMinDegree is the degree above which a node earns a visible caption.
//
// Two is the point where a note stops being a leaf: it links out and is linked to, so it is part
// of the graph's skeleton rather than an endpoint. A leaf is still clickable and still named on
// hover — it simply does not get to cover its neighbours with text.
//
// graphLabelMinDegree 是节点获得可见标签所需的度数下限。
//
// 2 是笔记不再是叶子节点的分界：它既有出链也有入链，因此属于图的骨架而不是端点。
// 叶子节点仍可点击、悬停时仍显示名称——它只是不再用文字盖住邻居。
const graphLabelMinDegree = 3

// renderGraphSVG emits the knowledge graph as a self-contained SVG.
//
// Doing the layout on the server means the graph is visible with JavaScript disabled, is part
// of the HTML for indexing, and costs the reader no extra download.
//
// renderGraphSVG 把知识图谱输出为自包含的 SVG。
// 在服务端完成布局，意味着禁用 JavaScript 时图谱依然可见、内容进入 HTML 可被索引，
// 同时读者不需要下载任何额外脚本。
func renderGraphSVG(g *dto.BlogGraphDTO) (template.HTML, string) {
	if g == nil || len(g.Nodes) == 0 {
		if g != nil && g.PublishedOnly {
			return template.HTML(`<p style="padding:2rem 0;text-align:center;color:var(--muted-foreground);font-size:.8125rem">还没有已公开的笔记，图谱会在你分享第一篇笔记后出现。</p>`), ""
		}
		return template.HTML(`<p style="padding:2rem 0;text-align:center;color:var(--muted-foreground);font-size:.8125rem">暂无数据</p>`), ""
	}

	pos := make(map[string]*dto.BlogGraphNode, len(g.Nodes))
	for _, n := range g.Nodes {
		pos[n.ID] = n
	}

	var b strings.Builder
	fmt.Fprintf(&b, `<svg viewBox="0 0 %d %d" role="img" aria-label="知识图谱，%d 个节点、%d 条链接">`,
		g.Width, g.Height, len(g.Nodes), len(g.Edges))

	// One arrowhead per direction, defined once. `marker-end` on the line is what turns a bare
	// line into a statement about which note points at which; the marker is small and shares the
	// line's colour so it reads as an arrowhead rather than as a second element.
	//
	// 每个方向一个箭头，只定义一次。线上的 marker-end 把一条裸线变成「哪篇指向哪篇」的陈述；
	// 箭头很小且与线同色，因此看起来是线头而不是第二个元素。
	b.WriteString(`<defs>` +
		`<marker id="garrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">` +
		`<path class="g-arrow" d="M0,1 L9,5 L0,9 z"/>` +
		`</marker></defs>`)

	// Edges first so nodes paint on top.
	// 先画边，节点才能压在上面。
	b.WriteString(`<g class="g-edges">`)
	for _, e := range g.Edges {
		a, ok1 := pos[e.Source]
		c, ok2 := pos[e.Target]
		if !ok1 || !ok2 {
			continue
		}
		// The line is shortened by the target's radius so the arrowhead lands on the circle's
		// edge rather than under it.
		//
		// 线按目标半径缩短，使箭头落在圆周上而不是被圆盖住。
		x1, y1 := a.X, a.Y
		x2, y2 := c.X, c.Y
		if dx, dy := x2-x1, y2-y1; dx != 0 || dy != 0 {
			d := math.Sqrt(dx*dx + dy*dy)
			if d > c.R+2 {
				shrink := (d - (c.R + 2)) / d
				x2 = x1 + dx*shrink
				y2 = y1 + dy*shrink
			}
		}
		fmt.Fprintf(&b, `<line class="g-edge" x1="%.2f" y1="%.2f" x2="%.2f" y2="%.2f" marker-end="url(#garrow)"/>`,
			x1, y1, x2, y2)
	}
	b.WriteString(`</g><g class="g-nodes">`)

	for i, n := range g.Nodes {
		cls := "g-node"
		if n.Lit {
			cls += " lit"
		}
		if n.Focus {
			cls += " focus"
		}
		// Stagger the entrance so the graph assembles instead of snapping in at once.
		// 错开入场时机，让图谱「生长」出来而不是整体闪现。
		b.WriteString(`<g class="` + cls + `" style="animation-delay:` + fmt.Sprint(i*14) + `ms">`)
		if n.URL != "" {
			b.WriteString(`<a href="` + template.HTMLEscapeString(n.URL) + `">`)
		}
		fmt.Fprintf(&b, `<circle cx="%.2f" cy="%.2f" r="%.2f"><title>%s</title></circle>`,
			n.X, n.Y, n.R, template.HTMLEscapeString(n.Label))
		// Labels are drawn only for nodes that carry the graph's structure.
		//
		// Measured: with 112 nodes, drawing every caption produced 34 overlapping pairs — at that
		// density most labels are unreadable, and the useful signal (where the hubs are) is lost
		// in the noise. Every node still carries a <title>, so hovering any of them names it.
		//
		// 只为承载图结构的节点画标签。
		//
		// 实测：112 个节点时全部标注产生 34 对重叠——在这个密度下多数标签已不可读，
		// 而真正有用的信息（枢纽在哪里）被噪声淹没。每个节点仍带 <title>，
		// 因此悬停任意节点都能看到它的名称。
		if n.Label != "" && n.Deg >= graphLabelMinDegree {
			// 标签放在圆形正下方；过长标题会被截断，避免压到相邻节点。
			label := n.Label
			if r := []rune(label); len(r) > 10 {
				label = string(r[:10]) + "…"
			}
			// A caption below a node near the bottom edge would fall outside the viewBox and be
			// clipped — measured: two labels at the bottom of the 112-node graph were cut in half.
			// Flipping the caption above the node keeps it inside the canvas, which is what every
			// charting library does at the boundary.
			//
			// 靠近底边的节点，其下方标签会落到 viewBox 之外被裁掉——实测：112 节点图底部有两个
			// 标签被切掉一半。把标签翻到节点上方即可留在画布内，这也是所有图表库在边界处的做法。
			labelY := n.Y + n.R + 12
			if labelY > float64(g.Height)-6 {
				labelY = n.Y - n.R - 6
			}
			fmt.Fprintf(&b, `<text x="%.2f" y="%.2f" text-anchor="middle">%s</text>`,
				n.X, labelY, template.HTMLEscapeString(label))
		}
		if n.URL != "" {
			b.WriteString(`</a>`)
		}
		b.WriteString(`</g>`)
	}
	b.WriteString(`</g></svg>`)

	// The wording has to describe what the graph actually does. It used to say "the larger the
	// circle, the more links it has", which stopped being true the moment node size became fixed
	// — and distance, not size, took over the job of expressing how closely a note is related.
	// A caption that describes a previous design is worse than no caption.
	//
	// 文案必须描述图谱实际做的事。它曾写着「圆越大代表连接越多」，
	// 而在节点尺寸固定的那一刻这句话就不成立了——表达「关联有多近」的职责改由距离承担。
	// 一句描述旧设计的说明比没有说明更糟。
	note := fmt.Sprintf("共 %d 个节点、%d 条链接。离中心越近的代表关联越紧密，深色节点是当前笔记，可以点击进入。",
		len(g.Nodes), len(g.Edges))
	if !g.PublishedOnly {
		note += "浅色节点是尚未公开的笔记，仅用于体现连接关系，不显示标题。"
	}
	return template.HTML(b.String()), note
}

// ── Post-processors ──────────────────────────────────────────────────

// headingRegex captures <h2|h3 id="...">text</h2|h3> for the outline.
// Go's regexp (RE2) has no backreferences, so the closing tag is matched with a character
// class rather than `\1`.
// headingRegex 捕获用于生成大纲的 <h2|h3 id="...">文本</h2|h3>。
// Go 的正则（RE2）不支持反向引用，因此闭合标签用字符类匹配，而不是 `\1`。
var (
	headingRegex = regexp.MustCompile(`(?is)<h([23])\b[^>]*\bid="([^"]+)"[^>]*>(.*?)</h[23]>`)
	tagStripRe   = regexp.MustCompile(`<[^>]+>`)
	anchorRegex  = regexp.MustCompile(`(?is)<a\s+([^>]*?)href="(https?:)?//([^"]+)"([^>]*)>`)
)

// extractTOC builds the right-hand outline from rendered HTML.
// extractTOC 从渲染后的 HTML 中提取右侧大纲。
// externalizeLinks makes every off-site link open in a new tab with a safe rel attribute.
// Internal /blog/ links are left untouched so in-site navigation stays in the same tab.
//
// externalizeLinks 让所有站外链接在新标签页打开，并补上安全的 rel 属性；
// 站内的 /blog/ 链接保持原样，站内跳转仍在本标签进行。
func externalizeLinks(html string) string {
	return anchorRegex.ReplaceAllStringFunc(html, func(m string) string {
		if strings.Contains(m, `target=`) {
			return m
		}
		// Insert the attributes right after the opening tag name.
		// 在开标签名之后插入属性。
		return strings.Replace(m, "<a ", `<a target="_blank" rel="noopener noreferrer" `, 1)
	})
}

// imgTagRegex captures a whole <img …> tag together with its src.
// imgTagRegex 捕获完整的 <img …> 标签及其 src。
var imgTagRegex = regexp.MustCompile(`(?is)<img\b[^>]*?>`)

// sanitizeImages degrades images the server cannot serve.
//
// Notes pasted from WPS/Word routinely embed absolute local paths such as
// /Users/xxx/Library/Containers/com.kingsoft.wpsoffice.mac/…/temp.png. Those files never
// reach the server, so the browser renders a broken-image icon followed by the raw path —
// which is exactly what the tables were showing. A short inline notice is honest and far
// tidier.
//
// Only server-servable sources are kept: site-absolute asset routes (/api/, /static/,
// /assets/, /blog/), absolute http(s) URLs, and data: URIs. Everything else is replaced.
//
// /blog/ matters as much as the other three: the blog's own body images are rewritten to
// /blog/img (the cached WebP) before this runs, so a whitelist that omits it would degrade
// every image the P0 pipeline just produced — the page would show «图片未同步到服务端» for
// pictures the server is in fact holding.
//
// sanitizeImages 降级「服务端无法提供」的图片。
//
// 从 WPS/Word 粘贴的笔记常内嵌绝对本地路径（如
// /Users/xxx/Library/Containers/com.kingsoft.wpsoffice.mac/…/temp.png）。这些文件从未上传到
// 服务端，浏览器只会渲染出破图图标加一串原始路径——表格里显示的就是这个。
// 换一句简短的行内提示既诚实又整洁得多。
//
// 只保留服务端可提供的来源：站内资源路径（/api/、/static/、/assets/、/blog/）、绝对 http(s)
// 地址以及 data: URI，其余一律替换。
//
// /blog/ 与前三个同等重要：博客自己的正文图片在走到这里之前已被改写成 /blog/img（缓存 WebP），
// 白名单漏掉它就会把 P0 管线刚产出的每一张图都降级成「图片未同步到服务端」——而服务端其实
// 正握着这些图。
func sanitizeImages(html string) string {
	return imgTagRegex.ReplaceAllStringFunc(html, func(tag string) string {
		m := imgSrcAttrRegex.FindStringSubmatch(tag)
		if len(m) < 2 {
			return tag // 没有 src，交给浏览器处理 / no src: leave as-is
		}
		src := strings.TrimSpace(m[1])
		ok := strings.HasPrefix(src, "/api/") ||
			strings.HasPrefix(src, "/static/") ||
			strings.HasPrefix(src, "/assets/") ||
			strings.HasPrefix(src, "/blog/") ||
			strings.HasPrefix(src, "http://") ||
			strings.HasPrefix(src, "https://") ||
			strings.HasPrefix(src, "data:")
		if ok {
			return tag
		}
		return `<span class="img-missing">图片未同步到服务端（原路径 ` +
			template.HTMLEscapeString(src) + `）</span>`
	})
}

// imgSrcAttrRegex extracts the src attribute value from an img tag.
// imgSrcAttrRegex 从 img 标签中取出 src 属性值。
var imgSrcAttrRegex = regexp.MustCompile(`(?is)\bsrc\s*=\s*"([^"]*)"`)

package routers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
)

// Changelog page (/blog/changelog) and its 3-day auto-update popup script (/blog/changelog.js).
//
// 更新记录页（/blog/changelog）与三天内自动更新弹窗脚本（/blog/changelog.js）。

const (
	blogChangelogAssetVer   = "c7"
	blogChangelogLatestDate = "2026-12-31"
	blogChangelogFirstDate  = "2026-10-19"
)

// The 3-day update popup is active again after the holiday card popup was taken down.
// Set to true to temporarily pause the 3-day update popup.
// 下线圣诞卡片弹窗后恢复三天内更新弹窗；改为 true 可临时暂停三天内更新弹窗。
var blogChangelogPopupPaused = false

// blogChangelogEntry is one timeline row.
// blogChangelogEntry 是时间轴上的一条记录。
type blogChangelogEntry struct {
	Date  string   `json:"date"`
	Range string   `json:"range,omitempty"`
	Month string   `json:"month"`
	Text  string   `json:"text"`
	Tags  []string `json:"tags"`
	Major bool     `json:"major"`
}

// blogChangelogPopupItem is one compact summary row in the popup modal.
// blogChangelogPopupItem 是弹窗里的一条精简摘要。
type blogChangelogPopupItem struct {
	Date string `json:"date"`
	Text string `json:"text"`
}

// blogChangelogView is /blog/changelog.
// blogChangelogView 是 /blog/changelog 的视图数据。
type blogChangelogView struct {
	blogChrome
	EntriesJSON template.JS
	Total       int
	FirstDate   string
	LatestDate  string
	DockJS      template.JS
	AskEnabled  bool
}

// blogChangelogEntries is the full changelog history, from 2026-10-19 to 2026-12-31.
// blogChangelogEntries 是 2026-10-19 至 2026-12-31 的完整更新记录。
var blogChangelogEntries = []blogChangelogEntry{
	{
		Date: "2026-10-19", Month: "2026-10", Tags: []string{"site", "fix"}, Major: true,
		Text: "第一版上线：笔记服务端渲染、暖灰主题、图谱、RSS、点赞和粒子背景；修了图片与高亮。",
	},
	{
		Date: "2026-10-22", Month: "2026-10", Tags: []string{"ai", "fix"}, Major: false,
		Text: "AI 问答接入混合检索，补回图谱丢失连线。",
	},
	{
		Date: "2026-10-23", Month: "2026-10", Tags: []string{"site", "ai", "fix"}, Major: false,
		Text: "加图片灯箱，字体压到 1MB 内，挂备案号与限流；修了取消公开未及时剔除和表格双链。",
	},
	{
		Date: "2026-10-24", Month: "2026-10", Tags: []string{"site", "fix"}, Major: true,
		Text: "资料书架上线（PDF 转图在线看）；修了顶栏断点和文字配色。",
	},
	{
		Date: "2026-10-25", Month: "2026-10", Tags: []string{"site", "ai", "fix"}, Major: false,
		Text: "书架补翻页箭头与进度条，AI 加思考步骤，手机底栏改五点胶囊；修了微信键盘遮挡。",
	},
	{
		Date: "2026-10-26", Month: "2026-10", Tags: []string{"ai", "fix"}, Major: false,
		Text: "AI 问答改流式输出；修了思考模式崩溃、末段不渲染和样式漏括号。",
	},
	{
		Date: "2026-10-28", Month: "2026-10", Tags: []string{"site", "fix"}, Major: false,
		Text: "RSS 改全文并加顶栏入口，备案号走配置；收紧代理 IP 信任。",
	},
	{
		Date: "2026-11-03", Month: "2026-11", Tags: []string{"site"}, Major: true,
		Text: "重写主站界面：版块、归档、名片页、阅读进度环与三态主题。",
	},
	{
		Date: "2026-11-04", Month: "2026-11", Tags: []string{"site", "fix"}, Major: false,
		Text: "重做代码块、封面缩略缓存（17MB→1.1MB）、Lottie 主题按钮和三级栏目；修了图谱拖拽失效。",
	},
	{
		Date: "2026-11-05", Month: "2026-11", Tags: []string{"site", "fix"}, Major: false,
		Text: "打磨卡片倾斜、抽屉回弹、顶栏浮起等细节；修了遮罩吞点击与边缘抖动。",
	},
	{
		Date: "2026-11-06", Month: "2026-11", Tags: []string{"quiz", "site", "fix"}, Major: true,
		Text: "口腔笔记试加章末练习、钢笔手写过场、二维码和划词分享；修了交卷报错和摘要截断。",
	},
	{
		Date: "2026-11-07", Month: "2026-11", Tags: []string{"site", "fix"}, Major: true,
		Text: "友链页上线（申请推送 + 飞行动画），再分享保留原链接与点赞，RSS 支持分栏目；修了遮罩裁切和按钮字体。",
	},
	{
		Date: "2026-11-08", Month: "2026-11", Tags: []string{"site", "ai", "quiz", "fix"}, Major: false,
		Text: "缓存头对齐反代，收紧 AI 限流超时，练习改为后端重算分。",
	},
	{
		Date: "2026-11-09", Month: "2026-11", Tags: []string{"site", "fix"}, Major: false,
		Text: "首页收紧、字库重新子集化；修了返回后链接失灵和日期口径。",
	},
	{
		Date: "2026-11-10", Month: "2026-11", Tags: []string{"site"}, Major: false,
		Text: "栏目说明改为读取 `_栏目说明.md`。",
	},
	{
		Date: "2026-11-16", Range: "11-16 – 11-18", Month: "2026-11", Tags: []string{"site", "fix"}, Major: true,
		Text: "「听全文」语音朗读上线，公式换自托管 KaTeX；修了时间轴对齐、深色高亮和长公式上限。",
	},
	{
		Date: "2026-11-20", Month: "2026-11", Tags: []string{"site", "fix"}, Major: false,
		Text: "邮箱悬停复制，分享卡改 JPEG 与系统分享，外链开新标签；修了划词条跑飞和友链二次黑屏。",
	},
	{
		Date: "2026-12-05", Month: "2026-12", Tags: []string{"site", "fix"}, Major: false,
		Text: "首访首页手写过场，文章加目录顺序上下篇；过场收窄至首页；修了 `</style>` 注释吞掉 JS、白屏与热区偏小。",
	},
	{
		Date: "2026-12-09", Month: "2026-12", Tags: []string{"site", "fix"}, Major: false,
		Text: "双链支持标题/块锚点高亮，重做图片与页面渲染缓存；修了图谱漏边和插图误过滤。",
	},
	{
		Date: "2026-12-10", Month: "2026-12", Tags: []string{"site", "ai", "fix"}, Major: false,
		Text: "支持章节搜索、图谱着色、多轮 AI 问答，统一全站双色令牌；修了暗色连线、弹窗溢出和预览缺路径。",
	},
	{
		Date: "2026-12-11", Month: "2026-12", Tags: []string{"quiz", "ai", "fix"}, Major: true,
		Text: "独立刷题工作台上线，扩至 6 库三级目录、共享病例与共享 AI 解析；修了移动端溢出和趋势图标签重叠。",
	},
	{
		Date: "2026-12-12", Month: "2026-12", Tags: []string{"quiz", "ai"}, Major: false,
		Text: "加计划首页、凌晨 2 点换日、行为统计、累计榜单与流式 AI 轨迹。",
	},
	{
		Date: "2026-12-13", Month: "2026-12", Tags: []string{"quiz"}, Major: true,
		Text: "调度切为 FSRS-5 单引擎，补防作弊校验与回闪选项乱序。",
	},
	{
		Date: "2026-12-14", Month: "2026-12", Tags: []string{"quiz", "ai"}, Major: false,
		Text: "刷题「问 AI」改为错因诊断，拆出独立自定义题库管理，新增离线算法模拟工具。",
	},
	{
		Date: "2026-12-15", Month: "2026-12", Tags: []string{"site"}, Major: true,
		Text: "友链跳转动画换成 Three.js 海上终点站列车过场。",
	},
	{
		Date: "2026-12-16", Month: "2026-12", Tags: []string{"site", "fix"}, Major: false,
		Text: "加平滑停机排空与语音更新挂钩。当晚超大队列撞上并发导致短暂宕机。",
	},
	{
		Date: "2026-12-17", Month: "2026-12", Tags: []string{"site", "quiz", "fix"}, Major: true,
		Text: "修复超大队列引发的超时与宕机，补齐限流、超时、口令会话与缓存安全；题型筛选细到科目/章节，划词批注改为侧边便利贴，正文取消折叠只留目录折叠，列车加载前换黑白圆圈。",
	},
	{
		Date: "2026-12-22", Month: "2026-12", Tags: []string{"quiz", "ai", "site", "fix"}, Major: true,
		Text: "刷题新增重复题标记与相似题跳过、快斩模式、AI 诊断支持填卡点、加练一组、超百题续拉、缓坡重启和免口令游客模式；调整 3D 列车镜头，修了 iOS 划词冲突和几处移动端排版问题。",
	},
	{
		Date: "2026-12-24", Month: "2026-12", Tags: []string{"site", "quiz", "fix"}, Major: true,
		Text: "上线更新记录页与新域名直连；新增 3D 圣诞贺卡和可叠加日夜的全站飘雪开关，上架五科期末考点题库，修了移动端弹窗居中位置。",
	},
	{
		Date: "2026-12-27", Month: "2026-12", Tags: []string{"quiz", "site", "fix"}, Major: true,
		Text: "全面优化刷题读写、缓存与前端渲染速度，拆出刷题样式表预压缩并修复游客做题顶栏遮挡；主站波浪线改为仅双波浪线划线（不再误伤 1~2mm 数值范围）；精简友链 3D 列车脚本并改并行加载与显存回收；下线圣诞贺卡，保留飘雪开关。",
	},
	{
		Date: "2026-12-31", Month: "2026-12", Tags: []string{"site", "fix"}, Major: true,
		Text: "同步内核跟进上游最新稳定版（服务端 3.7.2、Obsidian 插件 2.5.3），保留全部博客与刷题定制并修补了几处双端同步细节；顶栏飘雪旁新增 2027 跨年烟花彩蛋（仅暗色模式生效，点开自动切黑夜）。",
	},
}

// blogChangelogPopupItems is the compact summary shown in the 3-day update popup.
// blogChangelogPopupItems 是三天内更新弹窗展示的精简摘要。
var blogChangelogPopupItems = []blogChangelogPopupItem{
	{Date: "12-31", Text: "顶栏飘雪旁新增 2027 跨年烟花彩蛋（开启自动切黑夜）"},
	{Date: "12-31", Text: "服务端与 Obsidian 插件跟进上游 3.7.2 / 2.5.3，修补多处双端同步细节"},
	{Date: "12-27", Text: "全面优化刷题前后端与游客模式速度，修了游客做题顶栏遮挡"},
	{Date: "12-27", Text: "主站改为仅双波浪线触发删除线，优化友链 3D 列车加载与显存"},
}

// blogChangelogAssetCacheControl returns the cache header for one script request.
// blogChangelogAssetCacheControl 返回单个脚本请求的缓存头。
func blogChangelogAssetCacheControl(requested string) string {
	if strings.TrimSpace(requested) == blogChangelogAssetVer {
		return blogAssetCacheControl
	}
	return "no-cache"
}

// blogChangelogDayDiff returns the whole-day difference between today and latestDate.
// Both dates are YYYY-MM-DD; positive means today is after latestDate.
// blogChangelogDayDiff 返回今天与 latestDate 之间的整日差。
func blogChangelogDayDiff(today, latestDate string) (int, bool) {
	t, err1 := time.Parse("2006-01-02", strings.TrimSpace(today))
	l, err2 := time.Parse("2006-01-02", strings.TrimSpace(latestDate))
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return int(t.Sub(l) / (24 * time.Hour)), true
}

// blogChangelogPopupActive reports whether the popup should show for the given day difference.
// blogChangelogPopupActive 判断给定日差下是否应弹出更新提示。
func blogChangelogPopupActive(diff int) bool {
	return diff >= 0 && diff <= 3
}

// blogChangelogPopupScript builds /blog/changelog.js with embedded latest date, items and CSS.
// blogChangelogPopupScript 构造 /blog/changelog.js，内嵌最新日期、条目与样式。
func blogChangelogPopupScript() string {
	latestJSON, _ := json.Marshal(blogChangelogLatestDate)
	itemsJSON, _ := json.Marshal(blogChangelogPopupItems)
	cssJSON, _ := json.Marshal(blogChangelogPopupCSS)
	pausedJSON, _ := json.Marshal(blogChangelogPopupPaused)
	s := blogChangelogPopupJS
	s = strings.Replace(s, "__CHANGELOG_PAUSED__", string(pausedJSON), 1)
	s = strings.Replace(s, "__CHANGELOG_LATEST__", string(latestJSON), 1)
	s = strings.Replace(s, "__CHANGELOG_ITEMS__", string(itemsJSON), 1)
	s = strings.Replace(s, "__CHANGELOG_CSS__", string(cssJSON), 1)
	return s
}

// registerBlogChangelogRoutes wires /blog/changelog and /blog/changelog.js.
// registerBlogChangelogRoutes 挂上 /blog/changelog 与 /blog/changelog.js。
func registerBlogChangelogRoutes(r gin.IRouter, appContainer *app.App, shareSvc service.ShareService) {
	if shareSvc == nil {
		return
	}
	page := func(c *gin.Context) {
		cfg, ok := blogEnabled(c, appContainer)
		if !ok {
			return
		}
		blogServeCached(c, blogUID(cfg.UID), blogPageCacheKey("changelog", blogBaseURL(c, appContainer), cfg), func() {
			serveBlogChangelog(c, appContainer, shareSvc)
		})
	}
	r.GET("/blog/changelog", page)
	r.HEAD("/blog/changelog", page)

	script := func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		c.Header("Content-Type", "application/javascript; charset=utf-8")
		c.Header("Cache-Control", blogChangelogAssetCacheControl(c.Query("v")))
		c.String(http.StatusOK, blogChangelogPopupScript())
	}
	r.GET("/blog/changelog.js", script)
	r.HEAD("/blog/changelog.js", script)
}

// serveBlogChangelog renders /blog/changelog.
// serveBlogChangelog 渲染 /blog/changelog。
func serveBlogChangelog(c *gin.Context, appContainer *app.App, shareSvc service.ShareService) {
	cfg, ok := blogEnabled(c, appContainer)
	if !ok {
		return
	}
	siteTitle := blogSiteTitle(cfg.Title)
	icp, mps, mpCode := blogFiling(cfg)
	uid := blogUID(cfg.UID)
	base := blogBaseURL(c, appContainer)
	publishedOnly := !strings.EqualFold(strings.TrimSpace(cfg.GraphScope), "all")

	pages := []dto.BlogNavPageDTO(nil)
	sections := []*dto.BlogSectionDTO(nil)
	nav := []dto.BlogNavNode(nil)
	home, err := shareSvc.GetBlogHome(c.Request.Context(), uid, base, publishedOnly, 0)
	if err != nil {
		blogFail(c, appContainer, err.Error())
		return
	}
	if home != nil {
		sections = home.Sections
		if home.Nav != nil {
			pages = home.Nav.Pages
			nav = home.Nav.Tree
		}
	}

	canonical := strings.TrimRight(base, "/") + "/blog/changelog"
	desc := fmt.Sprintf("更新记录 — %s 从 %s 开始的更新日志。", siteTitle, blogChangelogFirstDate)

	entriesJSON, err := json.Marshal(blogChangelogEntries)
	if err != nil {
		blogFail(c, appContainer, err.Error())
		return
	}

	var buf bytes.Buffer
	if err := blogChangelogTmpl.Execute(&buf, blogChangelogView{
		blogChrome: blogChrome{
			Title:       "更新记录 · " + siteTitle,
			SiteName:    siteTitle,
			ICP:         icp,
			MPS:         mps,
			MPSCode:     mpCode,
			Indexable:   blogIndexable(cfg.Indexable),
			Canonical:   canonical,
			Description: desc,
			FeedURL:     strings.TrimRight(base, "/") + "/blog/rss.xml",
			OGImage:     blogDefaultOGImage(base),
			CSS:         template.CSS(blogCSSServed() + blogChangelogPageCSS),
			Pages:       pages,
			HasShelf:    shelfHasBooks(),
			Sections:    sections,
			Nav:         nav,
			WarpJS:      "",
		},
		EntriesJSON: template.JS(entriesJSON),
		Total:       len(blogChangelogEntries),
		FirstDate:   blogChangelogFirstDate,
		LatestDate:  blogChangelogLatestDate,
		DockJS:      template.JS(blogNavDockJS()),
		AskEnabled:  blogAskEnabled(appContainer),
	}); err != nil {
		blogFail(c, appContainer, err.Error())
		return
	}

	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("Cache-Control", "public, max-age=60, s-maxage=120")
	c.Status(http.StatusOK)
	_, _ = c.Writer.Write(buf.Bytes())
}

// blogChangelogPageCSS is the page-scoped stylesheet for /blog/changelog.
// It reuses the main-site CSS variables and keeps full 3-track light/dark/system parity.
// blogChangelogPageCSS 是 /blog/changelog 的页面样式，复用主站变量并保持亮/暗/系统三轨一致。
const blogChangelogPageCSS = `
:root{--cl-border-soft:#00000012}
html.dark{--cl-border-soft:#ffffff12}
html.light{--cl-border-soft:#00000012}
@media (prefers-color-scheme:dark){html:not(.light){--cl-border-soft:#ffffff12}}
.cl-wrap{flex:1;width:100%;max-width:900px;margin:0 auto;padding:2.75rem var(--layout-pad) 4.5rem}
.page-head{margin-bottom:1.5rem}
.cl-wrap .list-kicker{margin:0;display:flex;align-items:baseline;gap:.65rem;flex-wrap:wrap;font-size:1.75rem;font-weight:700;letter-spacing:-.02em;line-height:1.25}
.cl-wrap .list-count{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:.8125rem;font-weight:400;color:var(--muted-foreground);font-variant-numeric:tabular-nums}
.page-sub{margin:.5rem 0 0;font-size:.9375rem;color:var(--muted-foreground);line-height:1.68}
.cl-stats{margin:.7rem 0 0;display:flex;flex-wrap:wrap;align-items:center;gap:.45rem .65rem;font-size:.8125rem;color:var(--muted-foreground);font-variant-numeric:tabular-nums}
.cl-stats b{color:var(--foreground);font-weight:600}
.cl-dot{opacity:.45}
.toolbar{display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:.6rem 1rem;margin-bottom:1.85rem;padding:.65rem 0;border-top:1px solid var(--border);border-bottom:1px solid var(--border)}
.filter-pills{display:flex;align-items:center;gap:.25rem;overflow-x:auto;max-width:100%;scrollbar-width:none}
.filter-pills::-webkit-scrollbar{display:none}
.fpill{display:inline-flex;align-items:center;gap:.35rem;flex:0 0 auto;height:30px;padding:0 .68rem;border:1px solid transparent;border-radius:999px;background:transparent;color:var(--muted-foreground);font-family:inherit;font-size:.8125rem;font-weight:500;cursor:pointer;white-space:nowrap;transition:background-color .16s ease,color .16s ease,border-color .16s ease}
.fpill:hover{color:var(--foreground);background:var(--accent)}
.fpill.is-on{color:var(--foreground);background:color-mix(in srgb,var(--foreground) 8%,transparent);border-color:var(--border);font-weight:600}
.fpill-dot{width:6px;height:6px;border-radius:50%;flex:0 0 6px}
.toolbar-right{display:flex;align-items:center;gap:.45rem;flex:0 0 auto;flex-wrap:wrap}
.month-jumps{display:inline-flex;align-items:center;gap:.15rem}
.mjump{padding:.2rem .45rem;border-radius:6px;font-size:.75rem;color:var(--muted-foreground);font-variant-numeric:tabular-nums}
.mjump:hover{color:var(--foreground);background:var(--muted)}
.tb-sep{width:1px;height:14px;background:var(--border);margin:0 .1rem}
.tb-btn{display:inline-flex;align-items:center;gap:.3rem;height:28px;padding:0 .58rem;border:1px solid var(--border);border-radius:7px;background:var(--card);color:var(--muted-foreground);font-family:inherit;font-size:.75rem;cursor:pointer;white-space:nowrap;transition:color .16s ease,background-color .16s ease,border-color .16s ease}
.tb-btn:hover{color:var(--foreground);background:var(--muted)}
.tb-btn[aria-pressed="true"]{color:var(--primary-foreground);background:var(--primary);border-color:var(--primary)}
.arc-month{position:relative;padding:2.2rem 0 1.25rem;border-top:1px solid var(--border);scroll-margin-top:calc(var(--topbar-h,58px) + 1rem)}
.arc-month:first-of-type{border-top:0;padding-top:1.6rem}
.cl-wrap .arc-wm{position:absolute;inset-inline-start:-.2rem;top:-.25rem;z-index:0;margin:0;font-size:clamp(54px,9vw,104px);line-height:1;font-weight:700;letter-spacing:-.04em;font-variant-numeric:tabular-nums;color:var(--foreground);opacity:.065;pointer-events:none;user-select:none}
.cl-wrap .arc-head{position:relative;z-index:1;display:flex;align-items:baseline;gap:.6rem;margin-bottom:1rem;font-size:inherit;font-weight:inherit}
.cl-wrap .arc-head h2{margin:0;font-size:1.0625rem;font-weight:600;letter-spacing:-.01em}
.cl-wrap .arc-n{font-size:.75rem;color:var(--muted-foreground);font-variant-numeric:tabular-nums}
.tl{position:relative;z-index:1;list-style:none;margin:0;padding:0}
.tl::before{content:"";position:absolute;left:3px;top:.7rem;bottom:.85rem;width:1px;background:var(--border)}
.tl-item{position:relative;display:grid;grid-template-columns:88px minmax(0,1fr);gap:.25rem 1.15rem;padding:.58rem 0 .78rem 1.45rem;border-bottom:1px solid var(--cl-border-soft)}
.tl-item:last-child{border-bottom:0;padding-bottom:.2rem}
.tl-node{position:absolute;left:0;top:.96rem;width:7px;height:7px;border-radius:50%;background:var(--card);border:1.5px solid var(--muted-foreground);transition:background-color .18s ease,border-color .18s ease,transform .18s ease}
.tl-item.is-major .tl-node{background:var(--foreground);border-color:var(--foreground);box-shadow:0 0 0 3px color-mix(in srgb,var(--foreground) 10%,transparent)}
.tl-item:hover .tl-node{background:var(--foreground);border-color:var(--foreground);transform:scale(1.18)}
.tl-date{display:block;padding-top:.1rem;font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:.8125rem;font-weight:500;color:var(--muted-foreground);font-variant-numeric:tabular-nums;line-height:1.5}
.tl-item.is-major .tl-date{color:var(--foreground);font-weight:600}
.tl-body{min-width:0}
.tl-row{display:flex;align-items:baseline;flex-wrap:wrap;gap:.25rem .45rem}
.tl-text{margin:0;font-size:.9375rem;line-height:1.72;color:var(--foreground)}
.tl-text code{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:.84em;padding:.05rem .28rem;border-radius:4px;background:var(--muted);border:1px solid var(--cl-border-soft)}
.tl-tags{display:inline-flex;align-items:center;gap:.3rem;margin-top:.32rem;flex-wrap:wrap}
.cl-wrap .tag{display:inline-flex;align-items:center;gap:.25rem;padding:.04rem .42rem;border-radius:999px;font-size:.75rem;line-height:1.45;font-weight:500;border:1px solid var(--border)}
.cl-wrap .tag::before{content:"";width:5px;height:5px;border-radius:50%;background:currentColor}
.cl-wrap .tag-site{color:var(--gsec-0);border-color:color-mix(in srgb,var(--gsec-0) 32%,transparent);background:color-mix(in srgb,var(--gsec-0) 9%,transparent)}
.cl-wrap .tag-quiz{color:var(--gsec-1);border-color:color-mix(in srgb,var(--gsec-1) 32%,transparent);background:color-mix(in srgb,var(--gsec-1) 9%,transparent)}
.cl-wrap .tag-fix{color:var(--gsec-2);border-color:color-mix(in srgb,var(--gsec-2) 32%,transparent);background:color-mix(in srgb,var(--gsec-2) 9%,transparent)}
.cl-wrap .tag-ai{color:var(--gsec-3);border-color:color-mix(in srgb,var(--gsec-3) 32%,transparent);background:color-mix(in srgb,var(--gsec-3) 9%,transparent)}
.cl-wrap .empty-state{margin:2.5rem 0;padding:2rem 1.25rem;text-align:center;border:1px dashed var(--border);border-radius:1rem;background:color-mix(in srgb,var(--card) 75%,transparent);color:var(--muted-foreground);font-size:.9375rem;box-shadow:var(--shadow-sm)}
.cl-wrap .empty-state button{margin-top:.75rem;padding:.35rem .8rem;border:1px solid var(--border);border-radius:8px;background:var(--card);color:var(--foreground);font-family:inherit;font-size:.8125rem;cursor:pointer}
@media (max-width:860px){
  .cl-wrap{padding:2rem 1.1rem 3.5rem}
  .month-jumps,.tb-sep{display:none}
}
@media (max-width:560px){
  .tl-item{grid-template-columns:1fr;gap:.12rem;padding:.58rem 0 .75rem 1.35rem}
  .cl-wrap .list-kicker{font-size:1.5rem}
  .cl-wrap .arc-wm{font-size:clamp(46px,15vw,70px);top:-.05rem}
}
@media (prefers-reduced-motion:reduce){
  .fpill,.tb-btn,.mjump,.tl-node{transition:none;animation:none}
  .tl-item:hover .tl-node{transform:none}
}
`

// blogChangelogPageJS renders the timeline, filters, month jumps and sort controls.
// blogChangelogPageJS 渲染时间轴、筛选、月份跳转与排序控件。
const blogChangelogPageJS = `
(function () {
  'use strict';

  var TAG_META = {
    site: { label: '主站', cls: 'tag-site' },
    quiz: { label: '刷题', cls: 'tag-quiz' },
    ai:   { label: 'AI',   cls: 'tag-ai' },
    fix:  { label: '修复', cls: 'tag-fix' }
  };

  var MONTH_INFO = {
    '2026-12': { wm: '2026.12', label: '2026 年 12 月', short: '12 月' },
    '2026-11': { wm: '2026.11', label: '2026 年 11 月', short: '11 月' },
    '2026-10': { wm: '2026.10', label: '2026 年 10 月', short: '10 月' }
  };

  var BT = String.fromCharCode(96);
  var state = { filter: 'all', majorOnly: false, asc: false };

  function el(tag, cls, text) {
    var node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text != null) node.textContent = text;
    return node;
  }

  function appendRichText(parent, raw) {
    var parts = String(raw).split(BT);
    for (var i = 0; i < parts.length; i++) {
      if (!parts[i]) continue;
      if (i % 2 === 1) parent.appendChild(el('code', '', parts[i]));
      else parent.appendChild(document.createTextNode(parts[i]));
    }
  }

  function render() {
    var root = document.getElementById('timeline-root');
    var jumps = document.getElementById('month-jumps');
    var countEl = document.getElementById('visible-count');
    if (!root || !jumps || !countEl) return;
    root.textContent = '';
    jumps.textContent = '';

    var filtered = ENTRIES.filter(function (e) {
      if (state.majorOnly && !e.major) return false;
      if (state.filter !== 'all' && e.tags.indexOf(state.filter) === -1) return false;
      return true;
    });
    filtered.sort(function (a, b) {
      return state.asc ? a.date.localeCompare(b.date) : b.date.localeCompare(a.date);
    });

    countEl.textContent = filtered.length + ' 条';

    if (!filtered.length) {
      var empty = el('div', 'empty-state');
      empty.appendChild(el('p', '', '当前筛选下没有记录。'));
      var resetBtn = el('button', '', '显示全部');
      resetBtn.type = 'button';
      resetBtn.addEventListener('click', function () {
        state.filter = 'all';
        state.majorOnly = false;
        syncToolbar();
        render();
      });
      empty.appendChild(resetBtn);
      root.appendChild(empty);
      return;
    }

    var groups = [];
    var groupMap = {};
    filtered.forEach(function (e) {
      if (!groupMap[e.month]) { groupMap[e.month] = []; groups.push(e.month); }
      groupMap[e.month].push(e);
    });

    groups.forEach(function (m) {
      var info = MONTH_INFO[m] || { wm: m.replace('-', '.'), label: m.replace('-', ' 年 ') + ' 月', short: parseInt(m.slice(5), 10) + ' 月' };
      var a = el('a', 'mjump', info.short);
      a.href = '#m-' + m;
      jumps.appendChild(a);

      var sec = el('section', 'arc-month');
      sec.id = 'm-' + m;
      var wm = el('div', 'arc-wm', info.wm);
      wm.setAttribute('aria-hidden', 'true');
      sec.appendChild(wm);

      var head = el('div', 'arc-head');
      head.appendChild(el('h2', '', info.label));
      head.appendChild(el('span', 'arc-n', groupMap[m].length + ' 条'));
      sec.appendChild(head);

      var ul = el('ul', 'tl');
      groupMap[m].forEach(function (e) {
        var li = el('li', 'tl-item' + (e.major ? ' is-major' : ''));
        var node = el('span', 'tl-node');
        node.setAttribute('aria-hidden', 'true');
        li.appendChild(node);

        var time = el('time', 'tl-date', e.range || e.date.slice(5));
        time.setAttribute('datetime', e.date);
        li.appendChild(time);

        var body = el('div', 'tl-body');
        var p = el('p', 'tl-text');
        appendRichText(p, e.text);
        body.appendChild(p);

        if (e.tags && e.tags.length) {
          var tags = el('div', 'tl-tags');
          e.tags.forEach(function (t) {
            var tm = TAG_META[t];
            if (tm) tags.appendChild(el('span', 'tag ' + tm.cls, tm.label));
          });
          body.appendChild(tags);
        }

        li.appendChild(body);
        ul.appendChild(li);
      });

      sec.appendChild(ul);
      root.appendChild(sec);
    });
  }

  function syncToolbar() {
    var pills = document.querySelectorAll('#filter-pills .fpill');
    for (var i = 0; i < pills.length; i++) {
      pills[i].classList.toggle('is-on', pills[i].dataset.filter === state.filter);
    }
    var majorBtn = document.getElementById('major-toggle');
    if (majorBtn) majorBtn.setAttribute('aria-pressed', state.majorOnly ? 'true' : 'false');
    var orderBtn = document.getElementById('order-toggle');
    if (orderBtn) {
      orderBtn.setAttribute('aria-pressed', state.asc ? 'true' : 'false');
      orderBtn.textContent = state.asc ? '正序 ↑' : '倒序 ↓';
    }
  }

  var pillsEl = document.getElementById('filter-pills');
  if (pillsEl) {
    pillsEl.addEventListener('click', function (ev) {
      var btn = ev.target && ev.target.closest ? ev.target.closest('.fpill') : null;
      if (!btn) return;
      state.filter = btn.dataset.filter || 'all';
      syncToolbar();
      render();
    });
  }
  var majorEl = document.getElementById('major-toggle');
  if (majorEl) {
    majorEl.addEventListener('click', function () {
      state.majorOnly = !state.majorOnly;
      syncToolbar();
      render();
    });
  }
  var orderEl = document.getElementById('order-toggle');
  if (orderEl) {
    orderEl.addEventListener('click', function () {
      state.asc = !state.asc;
      syncToolbar();
      render();
    });
  }

  render();
})();
`

// blogChangelogTmpl is the /blog/changelog page template.
// blogChangelogTmpl 是 /blog/changelog 的页面模板。
var blogChangelogTmpl = template.Must(template.New("blog-changelog").Funcs(blogAssetFuncs).Parse(blogFooterLegal + blogChromePartials + `
{{template "bloghead" .}}
<body class="is-changelog">
<div class="backdrop"></div>
<div class="shell">
{{template "blogtopbar" .}}

<main class="arc-wrap cl-wrap">
  <header class="page-head cl-head">
    <h1 class="list-kicker">更新记录<span class="list-count" id="visible-count">{{.Total}} 条</span></h1>
    <p class="page-sub">记一下这个站从 2026 年 10 月开始改过什么。</p>
    <p class="cl-stats">
      <span>始于 <b>{{.FirstDate}}</b></span>
      <span class="cl-dot" aria-hidden="true">·</span>
      <span>最近更新 <b>{{.LatestDate}}</b></span>
    </p>
  </header>

  <div class="toolbar" role="region" aria-label="筛选与排序">
    <div class="filter-pills" id="filter-pills" role="group" aria-label="按模块筛选">
      <button type="button" class="fpill is-on" data-filter="all">全部</button>
      <button type="button" class="fpill" data-filter="site"><span class="fpill-dot" style="background:var(--gsec-0)"></span>主站</button>
      <button type="button" class="fpill" data-filter="quiz"><span class="fpill-dot" style="background:var(--gsec-1)"></span>刷题</button>
      <button type="button" class="fpill" data-filter="ai"><span class="fpill-dot" style="background:var(--gsec-3)"></span>AI</button>
      <button type="button" class="fpill" data-filter="fix"><span class="fpill-dot" style="background:var(--gsec-2)"></span>修复</button>
    </div>
    <div class="toolbar-right">
      <nav class="month-jumps" id="month-jumps" aria-label="跳到月份"></nav>
      <span class="tb-sep" aria-hidden="true"></span>
      <button type="button" class="tb-btn" id="major-toggle" aria-pressed="false">只看大改动</button>
      <button type="button" class="tb-btn" id="order-toggle" aria-pressed="false">倒序 ↓</button>
    </div>
  </div>

  <div id="timeline-root" aria-live="polite"></div>
</main>

{{template "blogfooter" .}}
</div>
{{template "navdock" .}}
{{if .DockJS}}<script>{{.DockJS}}</script>{{end}}
<script src="/blog/feed.js?v={{assetVer}}" defer></script>
<script src="/blog/lightbox.js?v={{assetVer}}" defer></script>
<script>
var ENTRIES = {{.EntriesJSON}};
` + blogChangelogPageJS + `
</script>
<script>
/* 名片页同样异步上报一次访问；空 slug 表示这是站点首页而不是某篇文章。 */
(function(){
  try {
    var url = '/blog/visit?slug=';
    if (navigator.sendBeacon) { navigator.sendBeacon(url); return; }
    fetch(url, { method: 'POST', keepalive: true });
  } catch (e) {}
})();
</script>
</body>
</html>
`))

// blogChangelogPopupCSS is injected once by /blog/changelog.js with 3-track dark mode parity.
// blogChangelogPopupCSS 由 /blog/changelog.js 注入一次，保持亮/暗/系统三轨一致。
const blogChangelogPopupCSS = `
:root{--chg-border-soft:#00000012;--chg-dot-ring:color-mix(in srgb,var(--gsec-1) 18%,transparent)}
html.dark{--chg-border-soft:#ffffff12;--chg-dot-ring:color-mix(in srgb,var(--gsec-1) 24%,transparent)}
html.light{--chg-border-soft:#00000012;--chg-dot-ring:color-mix(in srgb,var(--gsec-1) 18%,transparent)}
@media (prefers-color-scheme:dark){html:not(.light){--chg-border-soft:#ffffff12;--chg-dot-ring:color-mix(in srgb,var(--gsec-1) 24%,transparent)}}
.chg-scrim{position:fixed;inset:0;z-index:80;display:flex;align-items:center;justify-content:center;padding:1.15rem;background:color-mix(in srgb,var(--foreground) 34%,transparent);-webkit-backdrop-filter:blur(6px);backdrop-filter:blur(6px);opacity:0;visibility:hidden;pointer-events:none;transition:opacity .2s ease,visibility 0s linear .2s}
.chg-scrim.is-open{opacity:1;visibility:visible;pointer-events:auto;transition:opacity .2s ease,visibility 0s}
.chg-card{position:relative;width:100%;max-width:460px;max-height:min(82vh,560px);display:flex;flex-direction:column;background:var(--card);color:var(--foreground);font-family:var(--font-sans);border:1px solid var(--border);border-radius:1rem;box-shadow:var(--shadow-md);overflow:hidden;transform:translateY(10px) scale(.98);transition:transform .22s cubic-bezier(.22,1,.36,1)}
.chg-scrim.is-open .chg-card{transform:none}
.chg-head{display:flex;align-items:flex-start;justify-content:space-between;gap:1rem;padding:1.1rem 1.25rem .8rem;border-bottom:1px solid var(--chg-border-soft)}
.chg-title-row{display:flex;align-items:center;gap:.5rem;flex-wrap:wrap}
.chg-dot{width:7px;height:7px;border-radius:50%;background:var(--gsec-1);box-shadow:0 0 0 3px var(--chg-dot-ring);flex:0 0 7px}
.chg-title{margin:0;font-size:1rem;font-weight:700;letter-spacing:-.01em;line-height:1.35}
.chg-date{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:.75rem;color:var(--muted-foreground);font-variant-numeric:tabular-nums;margin-top:.2rem;display:block}
.chg-x{display:inline-flex;align-items:center;justify-content:center;width:30px;height:30px;flex:0 0 30px;border:0;border-radius:8px;background:transparent;color:var(--muted-foreground);font-family:inherit;cursor:pointer;font-size:18px;line-height:1;transition:background-color .15s ease,color .15s ease}
.chg-x:hover{background:var(--muted);color:var(--foreground)}
.chg-body{padding:.95rem 1.25rem 1.05rem;overflow-y:auto}
.chg-list{list-style:none;margin:0;padding:0;display:flex;flex-direction:column;gap:.58rem}
.chg-item{position:relative;padding-left:1rem;font-size:.875rem;line-height:1.68;color:var(--foreground)}
.chg-item::before{content:"";position:absolute;left:.15rem;top:.68em;width:5px;height:5px;border-radius:50%;background:var(--muted-foreground);opacity:.7}
.chg-item-date{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:.75rem;color:var(--muted-foreground);margin-right:.4rem;font-variant-numeric:tabular-nums}
.chg-foot{display:flex;align-items:center;justify-content:flex-end;gap:.5rem;padding:.85rem 1.25rem 1.05rem;border-top:1px solid var(--chg-border-soft);background:color-mix(in srgb,var(--muted) 32%,var(--card))}
.chg-btn{display:inline-flex;align-items:center;justify-content:center;height:34px;padding:0 .9rem;border-radius:8px;border:1px solid var(--border);font-size:.8125rem;font-weight:500;cursor:pointer;background:var(--card);color:var(--foreground);text-decoration:none;font-family:inherit;transition:background-color .15s ease,border-color .15s ease,opacity .15s ease}
.chg-btn:hover{background:var(--muted)}
.chg-btn-primary{background:var(--primary);color:var(--primary-foreground);border-color:var(--primary)}
.chg-btn-primary:hover{background:var(--primary);opacity:.88}
@media (max-width:560px){
  .chg-scrim{align-items:center;padding:.85rem}
  .chg-card{max-width:100%;border-radius:1rem}
}
@media (prefers-reduced-motion:reduce){
  .chg-scrim,.chg-card,.chg-x,.chg-btn{transition:none;animation:none}
}
`

// blogChangelogPopupJS is the 3-day auto-update popup. Placeholders are filled by
// blogChangelogPopupScript with JSON-encoded values.
// blogChangelogPopupJS 是三天内自动更新弹窗脚本，占位符由 blogChangelogPopupScript 填充。
const blogChangelogPopupJS = `
(function () {
  'use strict';
  var PAUSED = __CHANGELOG_PAUSED__;
  var LATEST = __CHANGELOG_LATEST__;
  var ITEMS = __CHANGELOG_ITEMS__;
  var CSS = __CHANGELOG_CSS__;
  var SEEN_PREFIX = 'ywd_changelog_seen_';
  var SEEN_KEY = SEEN_PREFIX + LATEST;
  var STYLE_ID = 'fns-chg-style';
  var MODAL_ID = 'fns-chg-modal';

  var path = (window.location && window.location.pathname) || '';
  if (path === '/blog/changelog' || path.indexOf('/blog/changelog/') === 0) return;
  if (path === '/blog/quiz' || path.indexOf('/blog/quiz/') === 0) return;

  function shanghaiToday() {
    return new Date(Date.now() + 8 * 3600000).toISOString().slice(0, 10);
  }

  function diffDays(today, latest) {
    var t = String(today || '').split('-');
    var l = String(latest || '').split('-');
    if (t.length !== 3 || l.length !== 3) return NaN;
    var tUtc = Date.UTC(+t[0], +t[1] - 1, +t[2]);
    var lUtc = Date.UTC(+l[0], +l[1] - 1, +l[2]);
    if (isNaN(tUtc) || isNaN(lUtc)) return NaN;
    return Math.round((tUtc - lUtc) / 86400000);
  }

  if (PAUSED) return;

  var diff = diffDays(shanghaiToday(), LATEST);
  if (!(diff >= 0 && diff <= 3)) return;

  function alreadySeen() {
    try {
      return !!(window.sessionStorage && window.sessionStorage.getItem(SEEN_KEY) === '1');
    } catch (e) {
      return false;
    }
  }
  function markSeen() {
    try {
      if (window.sessionStorage) window.sessionStorage.setItem(SEEN_KEY, '1');
    } catch (e) {}
  }
  if (alreadySeen()) return;

  function ensureStyle() {
    if (document.getElementById(STYLE_ID)) return;
    var style = document.createElement('style');
    style.id = STYLE_ID;
    style.textContent = CSS;
    (document.head || document.documentElement).appendChild(style);
  }

  function hasInkOverlay() {
    var ink = document.querySelector('.fns-ink');
    if (!ink) return false;
    if (ink.classList && ink.classList.contains('is-done')) return false;
    if (ink.hidden) return false;
    var st = window.getComputedStyle ? window.getComputedStyle(ink) : null;
    if (st && (st.display === 'none' || st.visibility === 'hidden' || st.opacity === '0')) return false;
    return true;
  }

  function hasOpenModal() {
    var modals = document.querySelectorAll('[aria-modal="true"]');
    for (var i = 0; i < modals.length; i++) {
      var m = modals[i];
      if (m.id === MODAL_ID) continue;
      if (m.hidden) continue;
      if (m.classList && m.classList.contains('is-open')) return true;
      var st = window.getComputedStyle ? window.getComputedStyle(m) : null;
      if (st && st.display !== 'none' && st.visibility !== 'hidden' && st.opacity !== '0') return true;
    }
    return false;
  }

  function el(tag, cls, text) {
    var node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text != null) node.textContent = text;
    return node;
  }

  function showModal() {
    if (!document.body || document.getElementById(MODAL_ID)) return;
    ensureStyle();

    var scrim = el('div', 'chg-scrim');
    scrim.id = MODAL_ID;
    scrim.setAttribute('role', 'dialog');
    scrim.setAttribute('aria-modal', 'true');
    scrim.setAttribute('aria-labelledby', 'fns-chg-title');

    var card = el('div', 'chg-card');

    var head = el('div', 'chg-head');
    var headText = el('div', '');
    var titleRow = el('div', 'chg-title-row');
    var dot = el('span', 'chg-dot');
    dot.setAttribute('aria-hidden', 'true');
    var title = el('h2', 'chg-title', '最近有更新');
    title.id = 'fns-chg-title';
    titleRow.appendChild(dot);
    titleRow.appendChild(title);
    var date = el('span', 'chg-date', LATEST + ' · 3 天内');
    headText.appendChild(titleRow);
    headText.appendChild(date);
    var closeBtn = el('button', 'chg-x', '×');
    closeBtn.type = 'button';
    closeBtn.setAttribute('aria-label', '关闭');
    head.appendChild(headText);
    head.appendChild(closeBtn);
    card.appendChild(head);

    var body = el('div', 'chg-body');
    var list = el('ul', 'chg-list');
    for (var i = 0; i < ITEMS.length; i++) {
      var item = ITEMS[i];
      if (!item) continue;
      var li = el('li', 'chg-item');
      li.appendChild(el('span', 'chg-item-date', item.date));
      li.appendChild(document.createTextNode(item.text));
      list.appendChild(li);
    }
    body.appendChild(list);
    card.appendChild(body);

    var foot = el('div', 'chg-foot');
    var okBtn = el('button', 'chg-btn', '知道了');
    okBtn.type = 'button';
    var moreLink = el('a', 'chg-btn chg-btn-primary', '查看完整记录');
    moreLink.href = '/blog/changelog';
    foot.appendChild(okBtn);
    foot.appendChild(moreLink);
    card.appendChild(foot);

    scrim.appendChild(card);

    function close() {
      markSeen();
      document.removeEventListener('keydown', onKey);
      if (scrim.parentNode) scrim.parentNode.removeChild(scrim);
    }
    function onKey(e) {
      if (e.key === 'Escape' || e.key === 'Esc') close();
    }

    closeBtn.addEventListener('click', close);
    okBtn.addEventListener('click', close);
    moreLink.addEventListener('click', function () { close(); });
    scrim.addEventListener('click', function (e) {
      if (e.target === scrim) close();
    });
    document.addEventListener('keydown', onKey);

    document.body.appendChild(scrim);
    void scrim.offsetWidth;
    scrim.classList.add('is-open');
    try { moreLink.focus(); } catch (e) {}
  }

  var POLL_MS = 200;
  var POLL_MAX = 30;
  var POLL_COUNT = 0;

  function tryShow() {
    if (alreadySeen()) return;
    if (hasOpenModal()) return;
    showModal();
  }

  function waitForInk() {
    if (alreadySeen()) return;
    if (hasInkOverlay()) {
      if (POLL_COUNT >= POLL_MAX) return;
      POLL_COUNT++;
      window.setTimeout(waitForInk, POLL_MS);
      return;
    }
    window.setTimeout(tryShow, POLL_MS);
  }

  function scheduleShow() {
    if (document.readyState === 'loading') {
      document.addEventListener('DOMContentLoaded', waitForInk);
    } else {
      waitForInk();
    }
  }

  scheduleShow();
})();
`

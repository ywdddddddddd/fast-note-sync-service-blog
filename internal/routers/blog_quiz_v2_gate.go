package routers

import (
	"bytes"
	"html/template"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
)

// The study gate: one passphrase, two doors.
//
// The exercise workbench (/blog/quiz*) and the materials shelf (/blog/shelf*) are the same
// readership and the same secret. A reader who unlocks one has unlocked the other, because the
// alternative — two passphrases, two cookies, two unlock pages — is a second thing to remember
// for no gain, and it would let a reader who was trusted with the textbook pages be locked out of
// the questions that go with them.
//
// The gate is deliberately a page rather than a 401 body. A bare 401 in front of a browser gives
// the reader an empty screen with no way forward; the page explains what it wants, keeps the
// site's own chrome, and posts to one endpoint that both doors share.
//
// 学习口令门禁：一个口令，两扇门。
//
// 刷题工作台（/blog/quiz*）与教材书架（/blog/shelf*）是同一批读者、同一个秘密。解锁一个就等于
// 解锁另一个——另一种做法（两个口令、两个 Cookie、两个解锁页）只会多出一件要记的事，却毫无收益，
// 并且会让「被允许看教材」的读者恰好进不去配套的题目。
//
// 门禁刻意是一个页面而不是一个 401 响应体：浏览器前面的裸 401 只会给读者一张空屏和一条走不通的路。
// 这个页面说清它要什么、保留站点自己的外壳，并提交到两扇门共用的那一个端点。

const (
	// quizSessionCookieName is the one cookie both doors read.
	//
	// 两扇门共读的那一个 Cookie。
	quizSessionCookieName = "fns_study_sess"

	// quizSessionCookieMaxAge is 180 days, in seconds. Long enough that a reader on their own
	// phone is not asked again every term; short enough that a shared laptop does not stay
	// unlocked forever.
	//
	// quizSessionCookieMaxAge 是 180 天（秒）。足够长，使读者在自己的手机上不会每学期被问一次；
	// 也足够短，使一台共用的笔记本不会永远处于解锁状态。
	quizSessionCookieMaxAge = 180 * 24 * 60 * 60

	// Brute-force limits. The auth limit counts failures only, so a reader who mistypes once and
	// then gets it right is never locked out; the write limit is generous enough that a normal
	// answering session (one request per question, plus a few meta writes) never reaches it.
	//
	// 防爆破限制。口令限制只统计失败，因此打错一次又改对的读者永远不会被锁；
	// 写操作限制足够宽松，正常作答（每题一次请求，外加几次元数据写入）永远碰不到它。
	quizAuthFailWindow = 5 * time.Minute
	quizAuthFailLimit  = 10
	quizWriteWindow    = time.Minute
	quizWriteLimit     = 120

	// quizLimiterMaxKeys bounds the two maps below.
	//
	// A window keyed by address is a map that grows with every address the process ever sees, and
	// a server that runs for months would turn a brute-force defence into a slow leak. Past this
	// many entries the map is dropped whole: the per-address limit still applies from that moment,
	// and the alternative — an eviction policy — would be more machinery than the threat needs.
	//
	// quizLimiterMaxKeys 限定下面两张表的大小。
	//
	// 按地址分窗的表会随进程见过的每个地址增长，而一个跑上几个月的服务会把防爆破机制变成一处缓慢泄漏。
	// 超过这个条目数就整张丢掉：按地址的限制从那一刻起照常生效，而另一种做法（淘汰策略）
	// 会比这个威胁本身需要更多机械。
	quizLimiterMaxKeys = 4096
)

// quizRateLimiter is the in-memory sliding window behind both limits.
//
// In memory rather than in the database on purpose: it is a defence against a script, and a
// script that can restart the process has already won. Storing failure timestamps on disk would
// mean a write per wrong guess, which is the amplification an attacker wants.
//
// quizRateLimiter 是两条限制背后的内存滑动窗。
//
// 放在内存而不是数据库里是有意的：它防的是脚本，而能重启进程的脚本早就赢了。
// 把失败时间戳落盘意味着每猜错一次就写一次盘，那正是攻击者想要的放大。
type quizRateLimiter struct {
	mu     sync.Mutex
	auth   map[string][]time.Time
	writes map[string][]time.Time
	now    func() time.Time
}

var quizGateLimiter = newQuizRateLimiter()

func newQuizRateLimiter() *quizRateLimiter {
	return &quizRateLimiter{
		auth:   map[string][]time.Time{},
		writes: map[string][]time.Time{},
		now:    time.Now,
	}
}

// pruneWindow drops the stamps that fell out of the window. The slice is kept in arrival order,
// so one forward scan is enough.
//
// pruneWindow 丢弃滑出窗口的时间戳。切片按到达顺序保存，因此一次前向扫描就够。
func pruneWindow(stamps []time.Time, now time.Time, window time.Duration) []time.Time {
	cut := now.Add(-window)
	i := 0
	for i < len(stamps) && !stamps[i].After(cut) {
		i++
	}
	if i == 0 {
		return stamps
	}
	return stamps[i:]
}

// authBlocked reports whether this address has used up its wrong guesses.
// authBlocked 报告这个地址是否已用完猜错次数。
func (l *quizRateLimiter) authBlocked(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	kept := pruneWindow(l.auth[ip], now, quizAuthFailWindow)
	if len(kept) == 0 {
		delete(l.auth, ip)
	} else {
		l.auth[ip] = kept
	}
	return len(kept) >= quizAuthFailLimit
}

// noteAuthFailure records one wrong guess.
// noteAuthFailure 记录一次猜错。
func (l *quizRateLimiter) noteAuthFailure(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.auth) > quizLimiterMaxKeys {
		l.auth = map[string][]time.Time{}
	}
	l.auth[ip] = append(pruneWindow(l.auth[ip], now, quizAuthFailWindow), now)
}

// clearAuth forgets an address's failures after a correct passphrase, so a reader who mistyped
// nine times and then remembered the password starts the next five minutes clean.
//
// clearAuth 在口令正确后忘掉该地址的失败记录，使打错九次又想起密码的读者从下一个五分钟重新开始。
func (l *quizRateLimiter) clearAuth(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.auth, ip)
}

// allowWrite counts one mutating request against the per-minute budget.
// allowWrite 把一次写请求计入每分钟预算。
func (l *quizRateLimiter) allowWrite(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.writes) > quizLimiterMaxKeys {
		l.writes = map[string][]time.Time{}
	}
	kept := pruneWindow(l.writes[ip], now, quizWriteWindow)
	if len(kept) >= quizWriteLimit {
		l.writes[ip] = kept
		return false
	}
	l.writes[ip] = append(kept, now)
	return true
}

// reset empties both windows. It exists for the tests: the limiter is package state, and a test
// that exhausts the auth budget would otherwise decide the outcome of the next one.
//
// reset 清空两个窗口。它服务于测试：限制器是包级状态，一条耗尽口令预算的测试否则会决定下一条的结局。
func (l *quizRateLimiter) reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.auth = map[string][]time.Time{}
	l.writes = map[string][]time.Time{}
}

// quizV2Service returns the exercise service, or nil when this deployment has none.
//
// Nil is a supported state, not an error: the blog predates the workbench, and a build without a
// question bank must still serve every page it served before.
//
// quizV2Service 返回刷题服务；本部署没有时返回 nil。
//
// nil 是受支持的状态而不是错误：博客早于工作台存在，而一个没有题库的构建仍须提供它此前提供的每个页面。
func quizV2Service(appContainer *app.App) *service.QuizV2Service {
	if appContainer == nil {
		return nil
	}
	return appContainer.QuizV2Service()
}

// resolveStudyProfile answers "who is this reader, and did they unlock the door".//
// The service owns the cookie format and the passphrase-to-profile mapping; this function only
// carries the cookie across. A nil service is "not authenticated" rather than a panic, because
// every caller treats the two the same way.
//
// resolveStudyProfile 回答「这位读者是谁，他解锁了吗」。
//
// Cookie 格式与「口令到 profile」的映射归服务所有；这个函数只负责把 Cookie 送过去。
// nil 服务表示「未认证」而不是 panic，因为每个调用方对两者的处理相同。
func resolveStudyProfile(c *gin.Context, svc *service.QuizV2Service) (string, bool) {
	if svc == nil {
		return "", false
	}
	cookieVal, err := c.Cookie(quizSessionCookieName)
	if err != nil {
		cookieVal = ""
	}
	return svc.EffectiveProfileID(cookieVal)
}

// IsOwnerProfile reports whether a profile unlocked with an owner passphrase (#2).
//
// It delegates to the service, which compares derived profile ids in constant time without ever
// touching the passphrase itself. A nil service is never an owner.
//
// IsOwnerProfile 报告一个档案是否用站主口令解锁（#2）。
//
// 它委托给服务层，后者以恒定时间比较派生出的 profile id，从不碰口令本身。nil 服务永远不是站主。
func IsOwnerProfile(svc *service.QuizV2Service, profileID string) bool {
	if svc == nil {
		return false
	}
	return svc.IsOwnerProfile(profileID)
}

// studyGateActive reports whether this deployment has a passphrase at all.
//
// It answers a different question from studyGateBlocks, and the two are used together: the first
// decides whether a response may be cached publicly, the second decides whether it may be sent.
//
// studyGateActive 报告本部署是否配置了口令。
//
// 它回答的问题与 studyGateBlocks 不同，而两者总是一起使用：前者决定响应能否被公开缓存，
// 后者决定响应能否被发出。
func studyGateActive(appContainer *app.App) bool {
	svc := quizV2Service(appContainer)
	return svc != nil && svc.GateEnabled()
}

// studyGateBlocks reports whether this request must be answered with the unlock page (or a 401,
// for a route that cannot render one).
//
// A deployment with no passphrase never blocks: that is the backwards-compatibility clause, and
// it is what lets a self-hosted blog keep serving its shelf exactly as it did before the gate
// existed.
//
// studyGateBlocks 报告这个请求是否必须用解锁页（或对无法渲染页面的路由用 401）来回答。
//
// 未配置口令的部署永不拦截：这是向后兼容条款，也正是它让自托管博客的书架与门禁出现之前完全一样。
func studyGateBlocks(c *gin.Context, appContainer *app.App) bool {
	svc := quizV2Service(appContainer)
	if svc == nil || !svc.GateEnabled() {
		return false
	}
	_, ok := resolveStudyProfile(c, svc)
	return !ok
}

// quizCookieSecure decides the Secure flag from the request rather than from configuration.
// A self-hosted blog is reached over plain HTTP on a LAN often enough that pinning Secure would
// break it, while a reverse proxy terminating TLS must still get Secure. Both facts are in the
// request, so both are read from it.
//
// quizCookieSecure 从请求而不是配置决定 Secure 标志。
//
// 自托管博客经局域网明文 HTTP 访问的情况足够常见，写死 Secure 会弄坏它；而终止 TLS 的反向代理
// 又必须拿到 Secure。两个事实都在请求里，因此都从请求里读。
func quizCookieSecure(c *gin.Context) bool {
	if c.Request != nil && c.Request.TLS != nil {
		return true
	}
	return strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https")
}

// isSafeNextPath reports whether next is a same-site address this gate is allowed to return to.
//
// The check is an allow-list, not a deny-list. A gate that redirects wherever it is told is an
// open redirect: a link to /blog/quiz?next=//evil.example would turn the site into a credible
// springboard. Only the two prefixes this gate owns are accepted, and only when the character
// after the prefix is a separator — otherwise "/blog/quizzy" would pass as "/blog/quiz".
//
// isSafeNextPath 报告 next 是否是本门禁允许返回的站内地址。
//
// 这是白名单而不是黑名单。一个「让它跳哪就跳哪」的门禁就是开放重定向：
// 一条 /blog/quiz?next=//evil.example 的链接会把本站变成可信的跳板。
// 只接受本门禁拥有的两个前缀，且前缀之后必须是分隔符——否则 "/blog/quizzy" 会被当成 "/blog/quiz"。
func isSafeNextPath(next string) bool {
	next = strings.TrimSpace(next)
	if next == "" || !strings.HasPrefix(next, "/") {
		return false
	}
	// "//" is a protocol-relative URL; a backslash is normalised to a slash by several browsers,
	// and CR/LF are header-injection material. None of the three can appear in a path we wrote.
	//
	// "//" 是协议相对 URL；反斜杠会被若干浏览器归一化成斜杠；CR/LF 是响应头注入的原料。
	// 三者都不可能出现在我们自己写下的路径里。
	if strings.Contains(next, "//") || strings.Contains(next, "\\") ||
		strings.ContainsAny(next, "\r\n") {
		return false
	}
	for _, base := range []string{"/blog/quiz", "/blog/shelf"} {
		if next == base {
			return true
		}
		if strings.HasPrefix(next, base) {
			switch next[len(base)] {
			case '/', '?', '#':
				return true
			}
		}
	}
	return false
}

// safeStudyNext is isSafeNextPath with the documented fallback.
// safeStudyNext 是带兜底的 isSafeNextPath。
func safeStudyNext(next string) string {
	if isSafeNextPath(next) {
		return next
	}
	return "/blog/quiz"
}

// studyPrivateHeaders marks a response as belonging to one unlocked reader.
//
// Both headers matter and for different readers of the response: Cache-Control keeps a reverse
// proxy or CDN from handing an unlocked page to the next visitor, and X-Robots-Tag keeps a
// crawler from indexing a page it could only have reached with a cookie.
//
// studyPrivateHeaders 把响应标记为属于某一位已解锁的读者。
//
// 两个响应头服务于不同的读取方：Cache-Control 阻止反向代理或 CDN 把已解锁页面交给下一位访客，
// X-Robots-Tag 阻止爬虫收录一个它只可能带着 Cookie 才到达的页面。
func studyPrivateHeaders(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Robots-Tag", "noindex, nofollow")
}

// studyGateView is the unlock page's data.
//
// Next travels as an attribute rather than as an inline JSON blob: html/template escapes an
// attribute correctly for free, while a hand-built JS string is exactly where a quote in the wrong
// place becomes a broken page.
//
// studyGateView 是解锁页的数据。
//
// Next 以属性而不是内联 JSON 传递：html/template 会免费且正确地转义属性，
// 而手工拼装的 JS 字符串正是「一个位置不对的引号变成一张坏页面」的地方。
type studyGateView struct {
	blogChrome
	Next           string
	Label          string
	Heading        string
	Lead           string
	Hint           string
	ShowMigrate    bool
	ShowGuestEntry bool
}

// renderStudyGatePage writes the unlock page for one target address.
//
// label is the reader-facing name of what is behind the door ("资料" / "刷题"); it is used in the
// heading and in the form's accessible name, so a reader who followed a link to the shelf is told
// about the shelf rather than about a generic "restricted area".
//
// renderStudyGatePage 为某一个目标地址写出解锁页。
//
// label 是门后内容对读者可见的名字（「资料」/「刷题」）；它出现在标题与表单的可访问名称里，
// 因此从书架链接进来的读者被告知的是书架，而不是笼统的「受限区域」。
func renderStudyGatePage(c *gin.Context, appContainer *app.App, next, label string) {
	next = safeStudyNext(next)
	cfg := &appContainer.Config().Blog
	siteTitle := blogSiteTitle(cfg.Title)
	icp := strings.TrimSpace(cfg.ICP)
	mps := strings.TrimSpace(cfg.MPS)
	mpCode := strings.TrimSpace(cfg.MPSCode)
	// The top bar is the site's own, so the gate is a page of the blog rather than a tool that
	// happens to share the domain. A missing service simply means no navigation.
	//
	// 顶栏用站点自己的，因此这个门禁是博客的一页，而不是恰好共用域名的工具。
	// 服务缺失只意味着没有导航。
	var pages []dto.BlogNavPageDTO
	var sections []*dto.BlogSectionDTO
	var nav []dto.BlogNavNode
	if appContainer.ShareService != nil {
		if n, err := appContainer.ShareService.GetBlogNav(c.Request.Context(), blogUID(cfg.UID)); err == nil && n != nil {
			pages, sections, nav = n.Pages, n.Sections, n.Tree
		}
	}

	heading := "输入学习口令 · 进入刷题与教材资料"
	if strings.HasPrefix(next, "/blog/shelf") {
		heading = "输入学习口令 · 解锁教材资料与题库"
	}

	view := studyGateView{
		blogChrome: blogChrome{
			Title:    "学习口令 · " + siteTitle,
			SiteName: siteTitle,
			ICP:      icp,
			MPS:      mps,
			MPSCode:  mpCode,
			// A gate page has nothing to index and nothing to promise a search result.
			//
			// 门禁页没有东西可被收录，也没有东西可以许诺给搜索结果。
			Indexable:   false,
			Description: "输入学习口令后即可访问" + label + "。",
			CSS:         template.CSS(blogCSSServed() + blogStudyGateCSS + blogStudyGateShellCSS),
			Pages:       pages,
			HasShelf:    shelfHasBooks(),
			Sections:    sections,
			Nav:         nav,
		},
		Next:        next,
		Label:       label,
		Heading:     heading,
		Lead:        "一次输入，刷题与教材资料双端自动解锁并云端同步进度。",
		Hint:        "口令由站主分发，输入一次后本机会记住 180 天。",
		ShowMigrate:    strings.HasPrefix(next, "/blog/quiz/wrong-book"),
		ShowGuestEntry: strings.HasPrefix(next, "/blog/quiz"),
	}

	var buf bytes.Buffer
	if err := blogStudyGateTmpl.Execute(&buf, view); err != nil {
		blogFail(c, appContainer, err.Error())
		return
	}

	c.Header("Content-Type", "text/html; charset=utf-8")
	studyPrivateHeaders(c)
	c.Status(http.StatusOK)
	_, _ = c.Writer.Write(buf.Bytes())
}

// blogStudyGateShellCSS is the unlock page's own layout, on top of blogStudyGateCSS.
//
// The shared gate stylesheet draws a standalone full-viewport card, because it was written for a
// page with no chrome. This page keeps the site's top bar and footer — a reader who arrived from
// a link should still be able to leave — so three things are overridden: the card no longer
// claims the whole viewport, the field grows to 16px on a phone (anything smaller makes iOS zoom
// the page as soon as it is focused), and the legacy-book note gets a shape.
//
// Only overrides live here. Every colour still comes from blogStudyGateCSS and blog_theme.go, so
// there is exactly one place where "what the gate looks like" is decided.
//
// blogStudyGateShellCSS 是解锁页在 blogStudyGateCSS 之上的自有布局。
//
// 共用门禁样式表画的是一张占满视口的独立卡片，因为它面向一个没有外壳的页面。本页保留站点的顶栏与页脚——
// 从链接进来的读者仍应能离开——因此只覆盖三件事：卡片不再占满视口；输入框在手机上放大到 16px
// （更小的字号会让 iOS 一聚焦就缩放整页）；旧错题本提示得到一个形状。
//
// 这里只有覆盖。所有颜色仍来自 blogStudyGateCSS 与 blog_theme.go，因此「门禁长什么样」只有一个决定处。
const blogStudyGateShellCSS = `
.is-gate .fns-gate{min-height:0;flex:1;padding:2.2rem 1.15rem 3.2rem}
.gate-label{position:absolute;width:1px;height:1px;margin:-1px;padding:0;overflow:hidden;
  clip-path:inset(50%);white-space:nowrap;border:0}
.gate-input-row{display:flex;align-items:stretch;gap:.5rem;width:100%}
.gate-input-row .gate-input{flex:1 1 auto;min-width:0;width:auto;min-height:44px}
.gate-paste{
  flex:0 0 auto;appearance:none;white-space:nowrap;min-height:44px;padding:0 .85rem;
  border-radius:.625rem;border:1px solid var(--border);background:var(--background);
  color:var(--foreground);font:inherit;font-size:.875rem;font-weight:500;cursor:pointer;
  transition:border-color .16s ease,background .16s ease,color .16s ease;
}
.gate-paste:hover{
  border-color:color-mix(in srgb,var(--primary) 45%,var(--border));
  background:color-mix(in srgb,var(--primary) 8%,var(--background));
  color:var(--primary);
}
.gate-paste:focus-visible{
  outline:2px solid color-mix(in srgb,var(--primary) 55%,transparent);
  outline-offset:2px;
}
.gate-mig{margin:1rem 0 0;padding-top:.9rem;border-top:1px dashed var(--border);text-align:left}
.gate-mig summary{cursor:pointer;font-size:.8125rem;font-weight:600}
.gate-mig p{margin:.5rem 0 0;font-size:.75rem;line-height:1.8;color:var(--muted-foreground)}
.gate-guest-btn{
  display:flex;align-items:center;justify-content:center;width:100%;min-height:44px;
  margin:1rem 0 0;padding:.65rem .9rem;border-radius:999px;text-decoration:none;
  border:1.5px solid color-mix(in srgb,var(--primary) 55%,var(--border));
  background:color-mix(in srgb,var(--primary) 10%,var(--background));
  color:var(--primary);font-size:.9375rem;font-weight:600;line-height:1.4;
  transition:border-color .16s ease,background .16s ease,color .16s ease,translate .2s cubic-bezier(.22,1,.36,1);
}
.gate-guest-btn:hover{
  border-color:var(--primary);
  background:color-mix(in srgb,var(--primary) 16%,var(--background));
  translate:0 -1px;
}
.gate-guest-btn:focus-visible{
  outline:2px solid color-mix(in srgb,var(--primary) 55%,transparent);
  outline-offset:2px;
}
.gate-guest-warn{
  display:flex;align-items:flex-start;gap:.6rem;margin:.85rem 0 0;padding:.85rem .95rem;
  border-radius:.75rem;border:1.5px solid #d45d2a;
  background:color-mix(in srgb,#d45d2a 10%,var(--card));
  color:#9a3412;font-size:1.125rem;font-weight:700;line-height:1.55;text-align:left;
}
.gate-guest-warn-ico{flex:0 0 auto;width:1.375rem;height:1.375rem;margin-top:.15rem;color:currentColor}
.gate-guest-warn-body{margin:0;flex:1 1 auto;min-width:0}
.gate-guest-warn strong{font-weight:800}
html.dark .gate-guest-warn{
  border-color:#f08a5d;
  background:color-mix(in srgb,#f08a5d 14%,var(--card));
  color:#ffd8c2;
}
@media (prefers-color-scheme:dark){
  html:not(.light) .gate-guest-warn{
    border-color:#f08a5d;
    background:color-mix(in srgb,#f08a5d 14%,var(--card));
    color:#ffd8c2;
  }
}
@media (max-width:860px){
  .is-gate .fns-gate{padding:1.4rem 1rem 2.4rem}
  .is-gate .gate-input{font-size:1rem}
  .is-gate .gate-paste{min-height:44px;padding:0 .8rem;font-size:.875rem}
}
@media (prefers-reduced-motion:reduce){
  .gate-paste,.gate-guest-btn{transition:none}
  .gate-guest-btn:hover{translate:none}
}
`

// blogStudyGatePage is the unlock page's markup.
//
// The script is inline rather than a separate request: the page exists to be answered, and a
// reader on a slow phone should not wait for a second round trip before the field works. It
// carries no backticks — it is a Go raw string — and it degrades to a plain form post if the
// script never runs, because the form's action is the same endpoint.
//
// The next address travels as a data attribute rather than as an inline JSON blob: html/template
// escapes an attribute correctly for free, while a hand-built JS string is exactly where a quote
// in the wrong place becomes a broken page.
//
// blogStudyGatePage 是解锁页的标记。
//
// 脚本内联而不是另发一次请求：这个页面存在的意义就是被回答，而慢速手机上的读者不该在输入框可用
// 之前再等一次往返。它不含反引号（它是 Go 原始字符串）；即使脚本从未运行，表单也会退化为普通提交，
// 因为表单的 action 就是同一个端点。
//
// 目标地址以 data 属性而不是内联 JSON 传递：html/template 会免费且正确地转义属性，
// 而手工拼装的 JS 字符串正是「一个位置不对的引号变成一张坏页面」的地方。
const blogStudyGatePage = `{{template "bloghead" .}}
<body class="is-gate">
<div class="backdrop"></div>
<div class="shell">
{{template "blogtopbar" .}}

<main class="fns-gate">
  <div class="gate-card">
    <div class="gate-lock" aria-hidden="true">
      <svg viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="10" width="16" height="10" rx="2.5"/><path d="M8 10V7a4 4 0 0 1 8 0v3"/></svg>
    </div>
    <h1 class="gate-title">{{.Heading}}</h1>
    <p class="gate-sub">{{.Lead}}</p>
    <form class="gate-form" id="sg-form" method="post" action="/api/blog/quiz/auth" data-next="{{.Next}}">
      <label class="gate-label" for="sg-pass">学习口令</label>
      <div class="gate-input-row">
        <input class="gate-input" id="sg-pass" name="passphrase" type="text" required autofocus
               autocomplete="off" autocapitalize="none" autocorrect="off" inputmode="text"
               spellcheck="false" enterkeyhint="go"
               placeholder="输入或粘贴学习口令" aria-describedby="sg-hint">
        <button class="gate-paste" id="sg-paste" type="button">粘贴口令</button>
      </div>
      <button class="gate-btn" type="submit">解锁{{.Label}}</button>
      <p class="gate-err" id="sg-error" role="alert"></p>
    </form>
    <p class="gate-foot" id="sg-hint">{{.Hint}}</p>
    {{if .ShowGuestEntry}}
    <a class="gate-guest-btn" href="/blog/quiz/guest">我没有身份令牌，进入本地游客模式</a>
    <div class="gate-guest-warn" role="note" aria-label="本地游客数据防丢提醒">
      <svg class="gate-guest-warn-ico" viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M10.29 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z"/><line x1="12" y1="9" x2="12" y2="13"/><line x1="12" y1="17" x2="12.01" y2="17"/></svg>
      <p class="gate-guest-warn-body"><strong>重要提醒：</strong>本地游客模式的刷题记录、闪卡进度与错题本仅保存在当前浏览器。清理浏览器缓存、切换设备/浏览器，或苹果手机长期未打开（Safari 策略），数据都会永久丢失且无法找回！</p>
    </div>
    {{end}}
    {{if .ShowMigrate}}
    <details class="gate-mig">
      <summary>本机有旧错题本？</summary>
      <p>输入口令后可一键迁移本机旧错题并跨端同步。旧记录保存在这台设备的浏览器里（fns_wrong_book_v1），
        解锁后工作台会检测到它并提示合并，不需要手工抄写。</p>
    </details>
    {{end}}
  </div>
</main>

{{template "blogfooter" .}}
</div>
<script>
(function () {
  var form = document.getElementById('sg-form');
  if (!form) { return; }
  var input = document.getElementById('sg-pass');
  var pasteBtn = document.getElementById('sg-paste');
  var err = document.getElementById('sg-error');
  var btn = form.querySelector('.gate-btn');

  function cleanPass(s) {
    return String(s || '').replace(/[\r\n\t]+/g, '').trim();
  }

  function fail(msg) {
    if (err) { err.textContent = msg; }
    if (btn) { btn.disabled = false; }
    if (input) { input.focus(); input.select(); }
  }

  function pasteFallback() {
    if (err) { err.textContent = '请长按上方输入框选择粘贴'; }
    if (input) { input.focus(); }
  }

  if (input) {
    input.addEventListener('paste', function () {
      setTimeout(function () {
        input.value = cleanPass(input.value);
      }, 0);
    });
  }

  if (pasteBtn) {
    pasteBtn.addEventListener('click', function () {
      if (!navigator.clipboard || typeof navigator.clipboard.readText !== 'function') {
        pasteFallback();
        return;
      }
      navigator.clipboard.readText().then(function (txt) {
        if (input) {
          input.value = cleanPass(txt);
          input.focus();
        }
        if (err) { err.textContent = ''; }
      }).catch(function () {
        pasteFallback();
      });
    });
  }

  form.addEventListener('submit', function (ev) {
    ev.preventDefault();
    var pass = cleanPass(input ? input.value : '');
    if (!pass) { fail('请输入学习口令'); return; }
    if (err) { err.textContent = ''; }
    if (btn) { btn.disabled = true; }

    fetch('/api/blog/quiz/auth', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        passphrase: pass,
        next: form.getAttribute('data-next') || '/blog/quiz'
      })
    }).then(function (res) {
      return res.json().catch(function () { return {}; }).then(function (body) {
        return { ok: res.ok, status: res.status, body: body || {} };
      });
    }).then(function (out) {
      if (out.ok && out.body.ok) {
        location.replace(out.body.next || form.getAttribute('data-next') || '/blog/quiz');
        return;
      }
      if (out.status === 429) {
        fail(out.body.error || '口令尝试过于频繁，请 5 分钟后再试');
        return;
      }
      fail(out.body.error || '口令不正确');
    }).catch(function () {
      fail('网络异常，请稍后重试');
    });
  });
})();
</script>
</body>
</html>`

var blogStudyGateTmpl = template.Must(template.New("blog-study-gate").Funcs(blogAssetFuncs).Parse(blogFooterLegal + blogChromePartials + blogStudyGatePage))

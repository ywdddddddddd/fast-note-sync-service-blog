package routers

import (
	"container/list"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/middleware"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	"go.uber.org/zap"
)

const (
	// guestLimiterMaxKeys 硬限制所有游客限流器与日预算表的最大 key 数（LRU 淘汰），
	// 防止爬虫扫描 IP 段导致内存膨胀，拖死同机的 Obsidian Sync 服务。
	guestLimiterMaxKeys = 10000

	guestBodyLimit       = int64(64 << 10) // 游客 POST 请求体上限 64KB
	guestImportBodyLimit = int64(10 << 20) // P2 游客进度导入请求体上限 10MB
	guestTreeCacheTTL    = 10 * time.Minute
	guestTreeCacheMax    = 2 // 最多仅缓存 2 个白名单题库

	guestDefaultQueueSize = 20
	guestMaxListParam     = 100
	guestQueueDailyCap    = 600
	guestCardsDailyCap    = 1200

	guestTreeRateLimit   = 30
	guestFacetsRateLimit = 30
	guestQueueRateLimit  = 60
	guestCardsRateLimit  = 60
	guestEvalRateLimit   = 120
	guestImportRateLimit = 3

	guestForbiddenMsg = "游客模式仅开放考研考点题库与执业医师题库"
)

// guestBudgetLoc 固定使用东八区（UTC+8）按自然日分桶，避免最小化容器缺少 tzdata。
var guestBudgetLoc = time.FixedZone("CST", 8*3600)

// ── 有界 LRU 滑动窗限流器 ────────────────────────────────────────────────────

type guestRateEntry struct {
	key       string
	stamps    []time.Time
	expiresAt time.Time
}

// guestLRURateLimiter 使用 container/list + map 实现带 TTL 清理与容量上限（LRU 淘汰）的滑动窗限流器。
type guestLRURateLimiter struct {
	mu      sync.Mutex
	maxKeys int
	window  time.Duration
	limit   int
	items   map[string]*list.Element
	order   *list.List // front = 最近使用，back = 最久未用
	now     func() time.Time
}

func newGuestLRURateLimiter(maxKeys int, window time.Duration, limit int) *guestLRURateLimiter {
	if maxKeys <= 0 {
		maxKeys = guestLimiterMaxKeys
	}
	return &guestLRURateLimiter{
		maxKeys: maxKeys,
		window:  window,
		limit:   limit,
		items:   make(map[string]*list.Element),
		order:   list.New(),
		now:     time.Now,
	}
}

// compactWindow 丢弃窗口外时间戳并前移元素，防止活跃 key 的底层切片持续膨胀。
func compactWindow(stamps []time.Time, now time.Time, window time.Duration) []time.Time {
	cut := now.Add(-window)
	i := 0
	for i < len(stamps) && !stamps[i].After(cut) {
		i++
	}
	if i == 0 {
		return stamps
	}
	n := copy(stamps, stamps[i:])
	return stamps[:n]
}

func (l *guestLRURateLimiter) evictExpiredLocked(now time.Time) {
	for el := l.order.Back(); el != nil; {
		prev := el.Prev()
		e := el.Value.(*guestRateEntry)
		if !e.expiresAt.After(now) {
			l.order.Remove(el)
			delete(l.items, e.key)
			el = prev
			continue
		}
		break
	}
}

func (l *guestLRURateLimiter) allow(key string) bool {
	if l.limit <= 0 || l.window <= 0 {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	if el, ok := l.items[key]; ok {
		l.order.MoveToFront(el)
		e := el.Value.(*guestRateEntry)
		kept := compactWindow(e.stamps, now, l.window)
		if len(kept) >= l.limit {
			e.stamps = kept
			e.expiresAt = kept[len(kept)-1].Add(l.window)
			return false
		}
		e.stamps = append(kept, now)
		e.expiresAt = now.Add(l.window)
		return true
	}

	l.evictExpiredLocked(now)
	for l.order.Len() >= l.maxKeys {
		oldest := l.order.Back()
		if oldest == nil {
			break
		}
		oe := oldest.Value.(*guestRateEntry)
		l.order.Remove(oldest)
		delete(l.items, oe.key)
	}
	e := &guestRateEntry{
		key:       key,
		stamps:    []time.Time{now},
		expiresAt: now.Add(l.window),
	}
	l.items[key] = l.order.PushFront(e)
	return true
}

func (l *guestLRURateLimiter) len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.items)
}

func (l *guestLRURateLimiter) reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.items = make(map[string]*list.Element)
	l.order.Init()
}

// ── 有界 LRU 每日返回题数预算器 ──────────────────────────────────────────────

type guestBudgetEntry struct {
	key    string
	dayYmd string
	used   int
}

// guestLRUDailyBudget 按 YYYY-MM-DD 日桶累计单 IP 返回题数，跨日自动重置并由 LRU 限制容量上限。
type guestLRUDailyBudget struct {
	mu         sync.Mutex
	maxKeys    int
	dailyLimit int
	items      map[string]*list.Element
	order      *list.List // front = 最近使用，back = 最久未用
	now        func() time.Time
}

func newGuestLRUDailyBudget(maxKeys, dailyLimit int) *guestLRUDailyBudget {
	if maxKeys <= 0 {
		maxKeys = guestLimiterMaxKeys
	}
	return &guestLRUDailyBudget{
		maxKeys:    maxKeys,
		dailyLimit: dailyLimit,
		items:      make(map[string]*list.Element),
		order:      list.New(),
		now:        time.Now,
	}
}

func (b *guestLRUDailyBudget) todayKey(now time.Time) string {
	return now.In(guestBudgetLoc).Format("2006-01-02")
}

func (b *guestLRUDailyBudget) evictStaleLocked(today string) {
	for el := b.order.Back(); el != nil; {
		prev := el.Prev()
		e := el.Value.(*guestBudgetEntry)
		if e.dayYmd != today {
			b.order.Remove(el)
			delete(b.items, e.key)
			el = prev
			continue
		}
		break
	}
}

// hasRemaining 判断当前 key 在当日是否仍有剩余题数预算；不预先占位，避免查库为空或失败误扣额度。
func (b *guestLRUDailyBudget) hasRemaining(key string) bool {
	if b.dailyLimit <= 0 {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	today := b.todayKey(b.now())
	el, ok := b.items[key]
	if !ok {
		return true
	}
	b.order.MoveToFront(el)
	e := el.Value.(*guestBudgetEntry)
	if e.dayYmd != today {
		e.dayYmd = today
		e.used = 0
		return true
	}
	return e.used < b.dailyLimit
}

// consume 按实际返回题数扣减当日预算。
func (b *guestLRUDailyBudget) consume(key string, count int) {
	if count <= 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	today := b.todayKey(b.now())
	if el, ok := b.items[key]; ok {
		b.order.MoveToFront(el)
		e := el.Value.(*guestBudgetEntry)
		if e.dayYmd != today {
			e.dayYmd = today
			e.used = count
			return
		}
		e.used += count
		return
	}

	b.evictStaleLocked(today)
	for b.order.Len() >= b.maxKeys {
		oldest := b.order.Back()
		if oldest == nil {
			break
		}
		oe := oldest.Value.(*guestBudgetEntry)
		b.order.Remove(oldest)
		delete(b.items, oe.key)
	}
	e := &guestBudgetEntry{
		key:    key,
		dayYmd: today,
		used:   count,
	}
	b.items[key] = b.order.PushFront(e)
}

func (b *guestLRUDailyBudget) len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.items)
}

func (b *guestLRUDailyBudget) reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.items = make(map[string]*list.Element)
	b.order.Init()
}

// ── /guest/tree 10 分钟进程内响应缓存（最多 2 个白名单库） ───────────────────

type guestTreeCacheEntry struct {
	raw       []byte
	expiresAt time.Time
}

type guestTreeCache struct {
	mu      sync.RWMutex
	ttl     time.Duration
	maxKeys int
	items   map[string]guestTreeCacheEntry
	now     func() time.Time
}

func newGuestTreeCache(maxKeys int, ttl time.Duration) *guestTreeCache {
	return &guestTreeCache{
		ttl:     ttl,
		maxKeys: maxKeys,
		items:   make(map[string]guestTreeCacheEntry, maxKeys),
		now:     time.Now,
	}
}

func (c *guestTreeCache) get(bank string) ([]byte, bool) {
	c.mu.RLock()
	e, ok := c.items[bank]
	now := c.now()
	c.mu.RUnlock()
	if !ok || !e.expiresAt.After(now) {
		return nil, false
	}
	return e.raw, true
}

func (c *guestTreeCache) set(bank string, raw []byte) {
	if !service.IsQuizGuestAllowedBank(bank) || len(raw) == 0 {
		return
	}
	cp := make([]byte, len(raw))
	copy(cp, raw)

	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for k, e := range c.items {
		if !e.expiresAt.After(now) {
			delete(c.items, k)
		}
	}
	if _, exists := c.items[bank]; !exists && len(c.items) >= c.maxKeys {
		return
	}
	c.items[bank] = guestTreeCacheEntry{
		raw:       cp,
		expiresAt: now.Add(c.ttl),
	}
}

func (c *guestTreeCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = make(map[string]guestTreeCacheEntry, c.maxKeys)
}

// ── 包级限流器与缓存实例 ─────────────────────────────────────────────────────

var (
	guestTreeLimiter      = newGuestLRURateLimiter(guestLimiterMaxKeys, time.Minute, guestTreeRateLimit)
	guestFacetsLimiter    = newGuestLRURateLimiter(guestLimiterMaxKeys, time.Minute, guestFacetsRateLimit)
	guestQueueLimiter     = newGuestLRURateLimiter(guestLimiterMaxKeys, time.Minute, guestQueueRateLimit)
	guestCardsLimiter     = newGuestLRURateLimiter(guestLimiterMaxKeys, time.Minute, guestCardsRateLimit)
	guestEvalLimiter      = newGuestLRURateLimiter(guestLimiterMaxKeys, time.Minute, guestEvalRateLimit)
	guestImportLimiter    = newGuestLRURateLimiter(guestLimiterMaxKeys, time.Hour, guestImportRateLimit)
	guestQueueDailyBudget = newGuestLRUDailyBudget(guestLimiterMaxKeys, guestQueueDailyCap)
	guestCardsDailyBudget = newGuestLRUDailyBudget(guestLimiterMaxKeys, guestCardsDailyCap)
	guestTreeRespCache    = newGuestTreeCache(guestTreeCacheMax, guestTreeCacheTTL)
)

func resetGuestAPIState() {
	guestTreeLimiter.reset()
	guestFacetsLimiter.reset()
	guestQueueLimiter.reset()
	guestCardsLimiter.reset()
	guestEvalLimiter.reset()
	guestImportLimiter.reset()
	guestQueueDailyBudget.reset()
	guestCardsDailyBudget.reset()
	guestTreeRespCache.reset()
}

// ── 独立游客 API 路由注册（无口令 Cookie 门禁） ───────────────────────────────

// registerBlogQuizV2GuestAPIRoutes 在 gin.Engine 上挂载游客专用的 5 条只读/无状态路由。
// 严禁挂接 AI、导入、批注、纠错、排行榜、导出或搜索等高级功能路由。
func registerBlogQuizV2GuestAPIRoutes(r *gin.Engine, appContainer *app.App) {
	h := quizAPI{app: appContainer}
	lg := zap.NewNop()
	if appContainer != nil && appContainer.Logger() != nil {
		lg = appContainer.Logger()
	}

	guest := r.Group("/api/blog/quiz/guest")
	guest.Use(middleware.RecoveryWithLogger(lg))
	guest.Use(middleware.ContextTimeout(10 * time.Second))

	guest.GET("/tree", h.guestTree)
	guest.GET("/facets", h.guestFacets)
	guest.GET("/queue", h.guestQueue)

	guestPost := guest.Group("")
	guestPost.Use(quizMaxBodyMiddleware(guestBodyLimit))
	guestPost.POST("/cards-fetch", h.guestCardsFetch)
	guestPost.POST("/eval", h.guestEval)
}

func (h quizAPI) guestTree(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	if !guestTreeLimiter.allow(c.ClientIP()) {
		quizFail(c, http.StatusTooManyRequests, "操作过于频繁，请稍后再试")
		return
	}
	bank := strings.TrimSpace(c.Query("bank"))
	if !service.IsQuizGuestAllowedBank(bank) {
		quizFail(c, http.StatusForbidden, guestForbiddenMsg)
		return
	}
	if cached, hit := guestTreeRespCache.get(bank); hit {
		c.Header("Cache-Control", "private, no-store")
		c.Data(http.StatusOK, "application/json; charset=utf-8", cached)
		return
	}
	out, err := svc.GuestGetTree(c.Request.Context(), bank)
	if err != nil {
		if errors.Is(err, service.ErrGuestForbidden) {
			quizFail(c, http.StatusForbidden, guestForbiddenMsg)
			return
		}
		h.internal(c, "guest/tree", err)
		return
	}
	raw, err := json.Marshal(out)
	if err != nil {
		h.internal(c, "guest/tree/marshal", err)
		return
	}
	guestTreeRespCache.set(bank, raw)
	c.Header("Cache-Control", "private, no-store")
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}

func (h quizAPI) guestFacets(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	if !guestFacetsLimiter.allow(c.ClientIP()) {
		quizFail(c, http.StatusTooManyRequests, "操作过于频繁，请稍后再试")
		return
	}
	bank := strings.TrimSpace(c.Query("bank"))
	if !service.IsQuizGuestAllowedBank(bank) {
		quizFail(c, http.StatusForbidden, guestForbiddenMsg)
		return
	}
	subjectID := strings.TrimSpace(c.Query("subjectId"))
	chapterID := strings.TrimSpace(c.Query("chapterId"))
	out, err := svc.GuestGetFacets(c.Request.Context(), bank, subjectID, chapterID)
	if err != nil {
		if errors.Is(err, service.ErrGuestForbidden) {
			quizFail(c, http.StatusForbidden, guestForbiddenMsg)
			return
		}
		h.internal(c, "guest/facets", err)
		return
	}
	if out.Years == nil {
		out.Years = []string{}
	}
	quizJSON(c, http.StatusOK, out)
}

func (h quizAPI) guestQueue(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	ip := c.ClientIP()
	if !guestQueueLimiter.allow(ip) {
		quizFail(c, http.StatusTooManyRequests, "操作过于频繁，请稍后再试")
		return
	}
	bank := strings.TrimSpace(c.Query("bank"))
	if !service.IsQuizGuestAllowedBank(bank) {
		quizFail(c, http.StatusForbidden, guestForbiddenMsg)
		return
	}
	if !guestQueueDailyBudget.hasRemaining(ip) {
		quizFail(c, http.StatusTooManyRequests, "今日游客队列拉取额度已用完（600 题/天），请明日再试或联系站长获取口令")
		return
	}
	chapterID := strings.TrimSpace(c.Query("chapterId"))
	cursor := strings.TrimSpace(c.Query("cursor"))
	size := quizIntParam(c.Query("size"))
	if size <= 0 {
		size = guestDefaultQueueSize
	} else if size > guestMaxListParam {
		size = guestMaxListParam
	}
	exclude := quizQIDList(c.Query("exclude"), guestMaxListParam)

	out, err := svc.GuestQueue(c.Request.Context(), bank, chapterID, cursor, size, exclude)
	if err != nil {
		if errors.Is(err, service.ErrGuestForbidden) {
			quizFail(c, http.StatusForbidden, guestForbiddenMsg)
			return
		}
		if strings.Contains(err.Error(), "invalid cursor") {
			quizFail(c, http.StatusBadRequest, "游标参数不正确")
			return
		}
		h.internal(c, "guest/queue", err)
		return
	}
	if out.Questions == nil {
		out.Questions = []dto.QuizQuestionDTO{}
	}
	guestQueueDailyBudget.consume(ip, len(out.Questions))
	quizJSON(c, http.StatusOK, out)
}

func (h quizAPI) guestCardsFetch(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	ip := c.ClientIP()
	if !guestCardsLimiter.allow(ip) {
		quizFail(c, http.StatusTooManyRequests, "操作过于频繁，请稍后再试")
		return
	}
	if !guestCardsDailyBudget.hasRemaining(ip) {
		quizFail(c, http.StatusTooManyRequests, "今日游客题目卡片额度已用完（1200 题/天），请明日再试或联系站长获取口令")
		return
	}
	var in dto.QuizGuestCardsFetchReq
	if !bindQuizJSON(c, &in, false) {
		return
	}
	if len(in.QIDs) > guestMaxListParam {
		quizFail(c, http.StatusBadRequest, "单次最多拉取 100 道题")
		return
	}
	questions, err := svc.GuestFetchCards(c.Request.Context(), in.QIDs)
	if err != nil {
		if errors.Is(err, service.ErrGuestForbidden) {
			quizFail(c, http.StatusForbidden, guestForbiddenMsg)
			return
		}
		h.internal(c, "guest/cards-fetch", err)
		return
	}
	if questions == nil {
		questions = []dto.QuizQuestionDTO{}
	}
	guestCardsDailyBudget.consume(ip, len(questions))
	quizJSON(c, http.StatusOK, gin.H{"questions": questions})
}

func (h quizAPI) guestEval(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	if !guestEvalLimiter.allow(c.ClientIP()) {
		quizFail(c, http.StatusTooManyRequests, "操作过于频繁，请稍后再试")
		return
	}
	var in dto.QuizGuestEvalReq
	if !bindQuizJSON(c, &in, false) {
		return
	}
	if strings.TrimSpace(in.QID) == "" {
		quizFail(c, http.StatusBadRequest, "缺少题目编号")
		return
	}
	out, err := svc.GuestEvalAnswer(c.Request.Context(), in)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrGuestForbidden):
			quizFail(c, http.StatusForbidden, guestForbiddenMsg)
		case errors.Is(err, service.ErrQuizQuestionNotFound):
			quizFail(c, http.StatusNotFound, "题目不存在")
		default:
			h.internal(c, "guest/eval", err)
		}
		return
	}
	quizJSON(c, http.StatusOK, out)
}

// ── P2 已鉴权游客进度导入处理器 ──────────────────────────────────────────────

func (h quizAPI) importGuestProgress(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	if !guestImportLimiter.allow(profileID) {
		quizFail(c, http.StatusTooManyRequests, "游客进度导入过于频繁，每小时最多 3 次，请稍后再试")
		return
	}
	var in dto.QuizGuestImportReq
	if !bindQuizJSON(c, &in, false) {
		return
	}
	out, err := svc.ImportGuestProgress(c.Request.Context(), profileID, in)
	if err != nil {
		if strings.Contains(err.Error(), "import exceeds limit") {
			quizFail(c, http.StatusBadRequest, "导入数据超过单次上限（最多 50000 张卡片与 50000 条状态）")
			return
		}
		h.internal(c, "import-guest-progress", err)
		return
	}
	quizJSON(c, http.StatusOK, out)
}

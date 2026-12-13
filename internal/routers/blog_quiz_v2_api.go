package routers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	"go.uber.org/zap"
)

// The exercise workbench's JSON API.
//
// Two rules shape this file.
//
// First, these routes are registered on the engine, not on the blog group. The blog group carries
// BlogVisitRecorder, and a workbench makes one request per answered question: leaving them on the
// recorded group would bury the site's real page views under tens of thousands of /api/blog/quiz
// rows and push the actual popular paths out of the report. /blog/visit is mounted the same way
// for the same reason.
//
// Second, every response is private. These endpoints only answer a request that carried the
// reader's cookie, so nothing here may be cached by a proxy, and the 401 body must not be cached
// either — a cached "please enter the passphrase" is harmless, but a cached success is not.
//
// 刷题工作台的 JSON 接口。
//
// 两条规则塑造了这个文件。
//
// 第一，这些路由注册在 engine 上而不是博客分组上。博客分组带着 BlogVisitRecorder，
// 而工作台每答一题就发一次请求：把它们留在被记录的分组里，会把站点真实的页面浏览埋进数万条
// /api/blog/quiz 记录之下，并把真正的热门路径挤出报告。/blog/visit 出于同样的理由用同样的方式挂载。
//
// 第二，每个响应都是私有的。这些端点只回答携带读者 Cookie 的请求，因此这里没有任何东西可以被代理缓存，
// 401 的响应体也不行——缓存一句「请输入学习口令」无害，缓存一次成功则不然。

// quizAPI carries the container the handlers need.
//
// A struct rather than a closure per route: nineteen handlers sharing one resolution path is what
// keeps the auth check from being forgotten on the twentieth.
//
// quizAPI 携带处理器需要的容器。
//
// 用结构体而不是每条路由一个闭包：十九个处理器共用同一条解析路径，正是它让第二十个处理器不会漏掉鉴权。
type quizAPI struct {
	app *app.App
}

// registerBlogQuizV2APIRoutes mounts the workbench API on the engine.
//
// The engine is passed as *gin.Engine rather than gin.IRouter on purpose: this file must not be
// mountable on the recorded blog group, and the type is the enforcement.
//
// registerBlogQuizV2APIRoutes 把工作台接口挂在 engine 上。
//
// 参数刻意是 *gin.Engine 而不是 gin.IRouter：这个文件不允许被挂到带访问记录器的博客分组上，
// 而类型就是那条约束。
func registerBlogQuizV2APIRoutes(r *gin.Engine, appContainer *app.App) {
	h := quizAPI{app: appContainer}
	api := r.Group("/api/blog/quiz")

	// Authentication. Public by definition — it is the door.
	// 认证。按定义就是公开的——它就是那扇门。
	api.POST("/auth", h.auth)
	api.POST("/logout", h.logout)

	// Reading.
	// 读取。
	api.GET("/bootstrap", h.bootstrap)
	api.GET("/tree", h.tree)
	api.GET("/questions", h.questions)
	api.POST("/random", h.randomQuestions)

	// Shared AI explanations and the cross-profile leaderboard.
	// 共享 AI 讲解与跨档案排行榜。
	api.GET("/questions/ai-explain", h.getQuestionAIExplain)
	api.POST("/questions/ai-explain", h.generateQuestionAIExplain)
	api.GET("/leaderboard", h.leaderboard)

	// Answering.
	// 作答。
	api.POST("/answer", h.answer)
	api.POST("/srs/adjust", h.adjustSRS)
	api.GET("/srs/:qid", h.srsDetail)
	api.POST("/meta", h.meta)
	api.POST("/prefs", h.prefs)

	// Plans.
	// 计划。
	api.GET("/plans", h.listPlans)
	api.POST("/plans", h.upsertPlan)
	api.DELETE("/plans/:id", h.deletePlan)
	api.POST("/plans/:id/activate", h.activatePlan)
	api.POST("/plans/estimate", h.estimatePlan)
	api.GET("/plans/:id/queue", h.planQueue)
	api.GET("/plans/:id/analytics", h.planAnalytics)
	api.POST("/plans/:id/ai-advice", h.planAIAdvice)
	api.POST("/plans/:id/defer", h.deferPlanOverflow)
	api.GET("/plans/:id/forecast", h.planForecast)

	// Mock exams.
	// 模拟考场。
	api.POST("/exam/start", h.startExam)
	api.POST("/exam/submit", h.submitExam)
	api.GET("/exam/history", h.examHistory)

	// Legacy migration and export.
	// 旧数据迁移与导出。
	api.POST("/migrate-local", h.migrateLocal)
	api.GET("/export/markdown", h.exportMarkdown)
}

// quizJSON writes one private JSON response.
// quizJSON 写出一个私有 JSON 响应。
func quizJSON(c *gin.Context, status int, payload any) {
	c.Header("Cache-Control", "private, no-store")
	c.JSON(status, payload)
}

// quizFail writes one private error response.
// quizFail 写出一个私有错误响应。
func quizFail(c *gin.Context, status int, msg string) {
	quizJSON(c, status, gin.H{"error": msg})
}

// service resolves the workbench service, answering 503 when this deployment has none.
// service 解析工作台服务，本部署没有时回答 503。
func (h quizAPI) service(c *gin.Context) (*service.QuizV2Service, bool) {
	if !blogOn(h.app) {
		quizFail(c, http.StatusNotFound, "站点未开启")
		return nil, false
	}
	svc := quizV2Service(h.app)
	if svc == nil {
		quizFail(c, http.StatusServiceUnavailable, "刷题服务未启用")
		return nil, false
	}
	return svc, true
}

// profile resolves the reader behind the cookie, answering 401 when the door is still shut.
// profile 解析 Cookie 背后的读者，门还关着时回答 401。
func (h quizAPI) profile(c *gin.Context, svc *service.QuizV2Service) (string, bool) {
	profileID, ok := resolveStudyProfile(c, svc)
	if !ok {
		quizFail(c, http.StatusUnauthorized, "请先输入学习口令")
		return "", false
	}
	return profileID, true
}

// writeAllowed applies the per-address write budget.
//
// It is checked before the handler does any work, because the thing it defends against is a loop
// that would otherwise reach the database on every iteration.
//
// writeAllowed 应用按地址的写预算。
//
// 它在处理器做任何工作之前检查，因为它防的是一个否则每次迭代都会打到数据库的循环。
func (h quizAPI) writeAllowed(c *gin.Context) bool {
	if quizGateLimiter.allowWrite(c.ClientIP()) {
		return true
	}
	quizFail(c, http.StatusTooManyRequests, "操作过于频繁，请稍后再试")
	return false
}

// internal logs a service failure and answers with a message that says nothing about the inside
// of the process. The detail belongs in the server log; handing it to a reader would leak paths
// and SQL.
//
// internal 记录服务失败，并回答一条不透露进程内部的消息。细节属于服务端日志；
// 交给读者会泄露路径与 SQL。
func (h quizAPI) internal(c *gin.Context, endpoint string, err error) {
	if lg := h.app.Logger(); lg != nil {
		lg.Error("quiz api failed",
			zap.String("endpoint", endpoint),
			zap.String("error", err.Error()))
	}
	quizFail(c, http.StatusInternalServerError, "服务端处理失败，请稍后重试")
}

// auth verifies the passphrase and issues the shared cookie.
//
// The body is JSON rather than a form post because the unlock page submits it with fetch: a
// reader who mistypes should see the message in place instead of losing the page.
//
// auth 校验口令并签发共用 Cookie。
//
// 请求体是 JSON 而不是表单，因为解锁页用 fetch 提交它：打错的读者应当就地看着提示，而不是丢掉页面。
func (h quizAPI) auth(c *gin.Context) {
	var in struct {
		Passphrase string `json:"passphrase"`
		Next       string `json:"next"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		quizFail(c, http.StatusBadRequest, "请求格式不正确")
		return
	}
	next := safeStudyNext(in.Next)

	svc := quizV2Service(h.app)
	if svc == nil {
		quizFail(c, http.StatusServiceUnavailable, "刷题服务未启用")
		return
	}
	if !svc.GateEnabled() {
		// No passphrase configured: there is nothing to unlock, and issuing a cookie would
		// invent a session the deployment does not have.
		//
		// 未配置口令：没有东西需要解锁，而签发一个 Cookie 等于凭空造出一个本部署没有的会话。
		quizJSON(c, http.StatusOK, gin.H{"ok": true, "next": next})
		return
	}

	ip := c.ClientIP()
	if quizGateLimiter.authBlocked(ip) {
		quizFail(c, http.StatusTooManyRequests, "口令尝试过于频繁，请 5 分钟后再试")
		return
	}

	profileID, ok := svc.VerifyPassphrase(strings.TrimSpace(in.Passphrase))
	if !ok {
		quizGateLimiter.noteAuthFailure(ip)
		quizFail(c, http.StatusUnauthorized, "口令不正确")
		return
	}
	quizGateLimiter.clearAuth(ip)

	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(
		quizSessionCookieName,
		svc.IssueSessionCookieValue(profileID),
		quizSessionCookieMaxAge,
		"/",
		"",
		quizCookieSecure(c),
		true,
	)
	quizJSON(c, http.StatusOK, gin.H{"ok": true, "next": next})
}

// logout clears the shared cookie so a reader can switch passphrases.
// logout 清除共用 Cookie，使读者可以切换口令。
func (h quizAPI) logout(c *gin.Context) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(quizSessionCookieName, "", -1, "/", "", quizCookieSecure(c), true)
	quizJSON(c, http.StatusOK, gin.H{"ok": true})
}

// bootstrap returns everything the workbench needs to paint its first frame.
// bootstrap 返回工作台绘制第一帧所需的一切。
func (h quizAPI) bootstrap(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	out, err := svc.Bootstrap(c.Request.Context(), profileID)
	if err != nil {
		h.internal(c, "bootstrap", err)
		return
	}
	quizJSON(c, http.StatusOK, out)
}

// tree returns one bank's two-level table of contents with per-node progress.
// tree 返回一个库的两级目录与逐节点进度。
func (h quizAPI) tree(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	out, err := svc.GetTree(c.Request.Context(), profileID, strings.TrimSpace(c.Query("bank")))
	if err != nil {
		h.internal(c, "tree", err)
		return
	}
	quizJSON(c, http.StatusOK, out)
}

// questions is the one query endpoint: every mode narrows the same request.
//
// The query parameters are snake_case while the JSON bodies are camelCase, and that asymmetry is
// deliberate: these names are already in the frontend's URLs and in the specification, and
// renaming them would break a contract that is written down in two places.
//
// questions 是唯一的取题端点：每种模式都在收窄同一个请求。
//
// 查询参数是 snake_case，而 JSON 请求体是 camelCase，这个不对称是有意的：这些名字已经写在前端的 URL
// 与规格书里，改名会破坏一份写在两处的契约。
func (h quizAPI) questions(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	req := dto.QuizQueryReq{
		Mode:       strings.TrimSpace(c.Query("mode")),
		Bank:       strings.TrimSpace(c.Query("bank")),
		SubjectID:  strings.TrimSpace(c.Query("subject_id")),
		ChapterID:  strings.TrimSpace(c.Query("chapter_id")),
		Status:     strings.TrimSpace(c.Query("status")),
		Query:      strings.TrimSpace(c.Query("q")),
		ScopeKey:   strings.TrimSpace(c.Query("scope_key")),
		QModes:     quizIntList(c.Query("q_modes")),
		TypeStrs:   quizStringList(c.Query("type_strs")),
		Difficulty: quizIntParam(c.Query("difficulty")),
		Limit:      quizIntParam(c.Query("limit")),
		Offset:     quizIntParam(c.Query("offset")),
	}
	out, err := svc.QueryQuestions(c.Request.Context(), profileID, req)
	if err != nil {
		h.internal(c, "questions", err)
		return
	}
	quizJSON(c, http.StatusOK, out)
}

// answer records one objective judgement or one subjective self-rating.
// answer 记录一次客观判分或一次主观自评。
func (h quizAPI) answer(c *gin.Context) {
	if !h.writeAllowed(c) {
		return
	}
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	var in dto.QuizAnswerReq
	if err := c.ShouldBindJSON(&in); err != nil {
		quizFail(c, http.StatusBadRequest, "请求格式不正确")
		return
	}
	out, err := svc.SubmitAnswer(c.Request.Context(), profileID, in)
	if err != nil {
		h.internal(c, "answer", err)
		return
	}
	quizJSON(c, http.StatusOK, out)
}

// adjustSRS applies one "too easy" / "guessed it" nudge to a card that was just answered.
// adjustSRS 对刚答对的卡片应用一次「太简单」/「蒙对的」微调。
func (h quizAPI) adjustSRS(c *gin.Context) {
	if !h.writeAllowed(c) {
		return
	}
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	var in dto.QuizSRSAdjustReq
	if err := c.ShouldBindJSON(&in); err != nil {
		quizFail(c, http.StatusBadRequest, "请求格式不正确")
		return
	}
	out, err := svc.AdjustSRS(c.Request.Context(), profileID, in)
	if err != nil {
		h.internal(c, "srs/adjust", err)
		return
	}
	quizJSON(c, http.StatusOK, out)
}

// srsDetail returns one card together with the review history behind it.
//
// The history is what makes the next date explainable: a reader who is told "8 天后" and nothing
// else has no way to tell a scheduling bug from their own answer, and the factor list is computed
// per request rather than stored, so it can never drift from the card.
//
// srsDetail 返回一张卡片及其背后的复习历史。
//
// 历史正是「下次日期可解释」的来源：一个只被告知「8 天后」的读者，无法分辨那是调度出错还是
// 自己答成这样；而因子列表按请求计算、不落库，因此永远不会与卡片本身不一致。
func (h quizAPI) srsDetail(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	out, err := svc.GetSRSDetail(c.Request.Context(), profileID, c.Param("qid"))
	if err != nil {
		h.internal(c, "srs/detail", err)
		return
	}
	quizJSON(c, http.StatusOK, out)
}

// meta updates the three per-question switches: favourite, wrong book, private note.
// meta 更新每题的三个开关：收藏、错题本、私人笔记。
func (h quizAPI) meta(c *gin.Context) {
	if !h.writeAllowed(c) {
		return
	}
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	var in dto.QuizMetaReq
	if err := c.ShouldBindJSON(&in); err != nil {
		quizFail(c, http.StatusBadRequest, "请求格式不正确")
		return
	}
	out, err := svc.UpdateMeta(c.Request.Context(), profileID, in)
	if err != nil {
		h.internal(c, "meta", err)
		return
	}
	quizJSON(c, http.StatusOK, out)
}

// prefs saves the reader's synced preferences.
//
// The whole blob is forwarded as it arrived: every preference lives in one JSON column, so a new
// field (retention target, interval fuzz, flashback shuffle, study-day timezone, …) is saved by the
// browser and read back by the scheduler without this handler ever learning its name. Field-level
// validation belongs to the service, which is the only place that knows the legal ranges.
//
// prefs 保存读者跨端同步的偏好。
//
// 整块原样转发：所有偏好都存在同一个 JSON 列里，因此一个新字段（目标保持率、间隔浮动、回闪乱序、
// 学习日时区……）由浏览器写入、由调度器读回，这个处理器从不需要知道它的名字。逐字段校验属于
// 服务层——只有那里知道合法区间。
func (h quizAPI) prefs(c *gin.Context) {
	if !h.writeAllowed(c) {
		return
	}
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	var in dto.QuizUserPrefs
	if err := c.ShouldBindJSON(&in); err != nil {
		quizFail(c, http.StatusBadRequest, "请求格式不正确")
		return
	}
	if err := svc.SavePrefs(c.Request.Context(), profileID, in); err != nil {
		h.internal(c, "prefs", err)
		return
	}
	quizJSON(c, http.StatusOK, gin.H{"ok": true})
}

// listPlans returns every plan for this profile.
//
// A nil slice is normalised to an empty one: `{"items":null}` and `{"items":[]}` mean the same
// thing to Go and different things to a script that calls .map().
//
// listPlans 返回该 profile 的全部计划。
//
// nil 切片被归一化成空切片：对 Go 来说 `{"items":null}` 与 `{"items":[]}` 同义，
// 对一个调用 .map() 的脚本则不同。
func (h quizAPI) listPlans(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	plans, err := svc.ListPlans(c.Request.Context(), profileID)
	if err != nil {
		h.internal(c, "plans", err)
		return
	}
	if plans == nil {
		plans = []dto.QuizPlanDTO{}
	}
	quizJSON(c, http.StatusOK, gin.H{"items": plans})
}

// upsertPlan creates or edits one plan.
// upsertPlan 新建或编辑一个计划。
func (h quizAPI) upsertPlan(c *gin.Context) {
	if !h.writeAllowed(c) {
		return
	}
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	var in dto.QuizPlanUpsertReq
	if err := c.ShouldBindJSON(&in); err != nil {
		quizFail(c, http.StatusBadRequest, "请求格式不正确")
		return
	}
	out, err := svc.UpsertPlan(c.Request.Context(), profileID, in)
	if err != nil {
		h.internal(c, "plans/upsert", err)
		return
	}
	quizJSON(c, http.StatusOK, out)
}

// deletePlan removes one plan.
// deletePlan 删除一个计划。
func (h quizAPI) deletePlan(c *gin.Context) {
	if !h.writeAllowed(c) {
		return
	}
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	rawReset := strings.TrimSpace(c.Query("reset_srs"))
	resetSRS := rawReset == "1" || strings.EqualFold(rawReset, "true")
	if err := svc.DeletePlan(c.Request.Context(), profileID, c.Param("id"), resetSRS); err != nil {
		h.internal(c, "plans/delete", err)
		return
	}
	quizJSON(c, http.StatusOK, gin.H{"ok": true})
}

// activatePlan makes one plan the active one.
// activatePlan 把某个计划设为当前计划。
func (h quizAPI) activatePlan(c *gin.Context) {
	if !h.writeAllowed(c) {
		return
	}
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	if err := svc.SetActivePlan(c.Request.Context(), profileID, c.Param("id")); err != nil {
		h.internal(c, "plans/activate", err)
		return
	}
	quizJSON(c, http.StatusOK, gin.H{"ok": true})
}

// estimatePlan counts the questions a scope would cover, so the plan dialog can show "共 X 题"
// while the reader is still ticking boxes.
//
// estimatePlan 统计一个范围覆盖的题数，使计划弹窗能在读者还在勾选时就显示「共 X 题」。
func (h quizAPI) estimatePlan(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	if _, ok := h.profile(c, svc); !ok {
		return
	}
	var in struct {
		Scope    dto.QuizPlanScope `json:"scope"`
		QModes   []int             `json:"qModes"`
		TypeStrs []string          `json:"typeStrs"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		quizFail(c, http.StatusBadRequest, "请求格式不正确")
		return
	}
	count, err := svc.EstimatePlanScope(c.Request.Context(), in.Scope, in.QModes, in.TypeStrs)
	if err != nil {
		h.internal(c, "plans/estimate", err)
		return
	}
	quizJSON(c, http.StatusOK, gin.H{"count": count})
}

// planQueue returns today's queue for one plan.
//
// The optional ?kind= parameter narrows it to one pile: "new" for a session that must not show a
// single review, "review" for the due pile alone, "all" (the default) for the historical mix of
// both. A flashcard-style home screen has two buttons, and each one must hand out exactly its own
// pile or the number printed on it stops meaning anything.
//
// planQueue 返回某个计划今日的队列。
//
// 可选的 ?kind= 参数把它收窄到一堆："new" 用于一次不允许出现任何复习的新学，"review" 只给到期堆，
// "all"（默认）保持历史的混合。背单词式主页有两个按钮，每个都必须只发出自己那一堆，
// 否则它上面印的数字就不再有任何意义。
func (h quizAPI) planQueue(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	out, err := svc.GetPlanQueueByKind(c.Request.Context(), profileID, c.Param("id"), c.Query("kind"))
	if err != nil {
		h.internal(c, "plans/queue", err)
		return
	}
	quizJSON(c, http.StatusOK, out)
}

// randomQuestions draws N random questions within the requested scope and mode filter.
//
// randomQuestions 按指定范围与题型随机抽取 N 题（默认 20 题，优先未做题）。
func (h quizAPI) randomQuestions(c *gin.Context) {
	if !h.writeAllowed(c) {
		return
	}
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	in := dto.QuizRandomConfig{
		Count:        20,
		PreferUndone: true,
	}
	if err := c.ShouldBindJSON(&in); err != nil && !errors.Is(err, io.EOF) {
		quizFail(c, http.StatusBadRequest, "请求格式不正确")
		return
	}
	out, err := svc.RandomQuestions(c.Request.Context(), profileID, in)
	if err != nil {
		h.internal(c, "random", err)
		return
	}
	quizJSON(c, http.StatusOK, out)
}

// planAnalytics returns the four-chart analytics dashboard for one study plan.
//
// planAnalytics 返回某个学习任务的四图数据分析仪表盘与今日 AI 诊断缓存状态。
func (h quizAPI) planAnalytics(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	out, err := svc.GetPlanAnalytics(c.Request.Context(), profileID, c.Param("id"))
	if err != nil {
		if errors.Is(err, service.ErrQuizPlanNotFound) {
			quizFail(c, http.StatusNotFound, "学习计划不存在")
			return
		}
		h.internal(c, "plans/analytics", err)
		return
	}
	out.AIEnabled = len(quizAIRoutes(h.app)) > 0
	quizJSON(c, http.StatusOK, out)
}

// The forecast horizon the home screen asks for by default, and the widest one it may ask for.
// The clamp lives here rather than in the service because it protects the query, not the schedule:
// a hand-written ?days=100000 is a way to make the server count a hundred thousand days.
//
// 首页默认索取的预测区间，以及它最多能索取多宽。夹取放在这里而不是服务层，因为它保护的是查询
// 而不是调度：一个手写的 ?days=100000 就是让服务端去数十万天的方法。
const (
	quizForecastDefaultDays = 14
	quizForecastMaxDays     = 30
)

// deferPlanOverflow pushes today's overflow to tomorrow and answers with the refreshed plan.
//
// The body is optional on purpose. The home screen's button sends nothing at all — "defer the
// overflow" is a complete instruction — so an empty request must succeed rather than 400. A reader
// who wants to keep a few cards for today sends {"keep":N} and the service honours it.
//
// deferPlanOverflow 把今日溢出的复习顺延到明天，并回答刷新后的计划。
//
// 请求体刻意可选。首页那个按钮什么都不发——「把溢出顺延」本身就是一句完整的指令——因此空请求
// 必须成功而不是 400。想留几张在今天做的读者发 {"keep":N}，服务层照办。
func (h quizAPI) deferPlanOverflow(c *gin.Context) {
	if !h.writeAllowed(c) {
		return
	}
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	var in dto.QuizPlanDeferReq
	if err := c.ShouldBindJSON(&in); err != nil && !errors.Is(err, io.EOF) {
		quizFail(c, http.StatusBadRequest, "请求格式不正确")
		return
	}
	out, err := svc.DeferPlanOverflow(c.Request.Context(), profileID, c.Param("id"), in.Keep)
	if err != nil {
		h.internal(c, "plans/defer", err)
		return
	}
	quizJSON(c, http.StatusOK, out)
}

// planForecast returns the day-by-day review load of one plan, ?days= wide (default 14, capped 30).
//
// planForecast 返回某个计划逐日的复习负荷，宽度由 ?days= 决定（默认 14，上限 30）。
func (h quizAPI) planForecast(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	days := quizIntParam(c.Query("days"))
	if days <= 0 {
		days = quizForecastDefaultDays
	}
	if days > quizForecastMaxDays {
		days = quizForecastMaxDays
	}
	out, err := svc.GetPlanForecast(c.Request.Context(), profileID, c.Param("id"), days)
	if err != nil {
		h.internal(c, "plans/forecast", err)
		return
	}
	quizJSON(c, http.StatusOK, out)
}

// quizAIAdviceLimiter protects the LLM-backed diagnosis endpoint with an independent per-IP
// sliding window (3 requests / minute), keeping it isolated from normal answer writes.
//
// quizAIAdviceLimiter 为 AI 学习诊断端点提供独立的按 IP 限流（每分钟 3 次），防止刷接口。
const (
	quizAIAdviceWindow = time.Minute
	quizAIAdviceLimit  = 3
)

// quizQuestionAIExplainWindow/Limit keep the explanation endpoint on its own budget: one
// explanation is a two-stage model call, so it must not share the diagnosis window.
//
// quizQuestionAIExplainWindow/Limit 让讲解端点使用自己的预算：一次讲解是两段模型调用，
// 不能与诊断共用同一个窗口。
const (
	quizQuestionAIExplainWindow = time.Minute
	quizQuestionAIExplainLimit  = 3
)

type quizAdviceRateLimiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
	now  func() time.Time

	// window and limit override the diagnosis defaults, so one implementation serves both
	// AI endpoints without either of them silently inheriting the other's budget.
	//
	// window 与 limit 覆盖诊断的默认值，使同一份实现服务两个 AI 端点，而两者都不会静默继承对方的预算。
	window time.Duration
	limit  int
}

var quizAIAdviceLimiter = &quizAdviceRateLimiter{
	hits: map[string][]time.Time{},
	now:  time.Now,
}

var quizQuestionAILimiter = &quizAdviceRateLimiter{
	hits:   map[string][]time.Time{},
	now:    time.Now,
	window: quizQuestionAIExplainWindow,
	limit:  quizQuestionAIExplainLimit,
}

func (l *quizAdviceRateLimiter) allow(ip string) bool {
	window, limit := l.window, l.limit
	if window <= 0 {
		window = quizAIAdviceWindow
	}
	if limit <= 0 {
		limit = quizAIAdviceLimit
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.hits) > quizLimiterMaxKeys {
		l.hits = map[string][]time.Time{}
	}
	kept := pruneWindow(l.hits[ip], now, window)
	if len(kept) >= limit {
		l.hits[ip] = kept
		return false
	}
	l.hits[ip] = append(kept, now)
	return true
}

func (l *quizAdviceRateLimiter) reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.hits = map[string][]time.Time{}
}

// quizAIRoutes returns usable OpenAI-compatible routes from config.AI.
//
// quizAIRoutes 从全局 AI 配置构造可用线路列表。
func quizAIRoutes(appContainer *app.App) []service.AskRoute {
	if appContainer == nil || appContainer.Config() == nil {
		return nil
	}
	aiCfg := appContainer.Config().AI
	if aiCfg.Enabled != nil && !*aiCfg.Enabled {
		return nil
	}
	return buildAskRoutes(aiCfg)
}

const quizAIAdviceSystemPrompt = `你是口腔执业医师及口腔考研刷题学习教练。请严格依据用户提供的学习计划统计数据，输出 3 至 5 条简明、可立刻执行的中文学习诊断建议。

规则：
1. 直接输出 3–5 条编号要点，不要寒暄、不要自我介绍、不要复述原始表格。
2. 优先指出正确率偏低或错题集中的口腔医学薄弱章节，并给出针对性复盘策略（如错题回炉、易混知识点对比、病例题干抓关键词等）。
3. 结合明日及未来 7 天的 FSRS 复习负荷，给出合理的新学/复习配比建议，避免复习堆积。
4. 控制在 260–420 字以内，语气务实克制。`

// buildQuizAIAdvicePrompt formats one plan's analytics into a compact Chinese summary for the LLM.
//
// buildQuizAIAdvicePrompt 将计划分析数据压缩为紧凑的中文诊断摘要。
func buildQuizAIAdvicePrompt(a *dto.QuizPlanAnalyticsDTO) string {
	var b strings.Builder
	fmt.Fprintf(&b, "学习计划：%s（每日新学 %d / 每日复习上限 %d，首学做对跳过明日：%v）\n",
		a.Plan.Name, a.Plan.DailyNew, a.Plan.DailyReview, a.Plan.SkipTomorrowOnFirstRight)
	fmt.Fprintf(&b, "范围进度：总计 %d 题，已做 %d 题，总体正确率 %.1f%%，范围错题本 %d 题，连续学习 %d 天，近14天活跃日均 %.1f 题，预计完成剩余新题需 %d 天。\n",
		a.Mastery.Total, a.Summary.TotalDone, a.Summary.OverallAccuracy, a.Summary.WrongBookInScope,
		a.Summary.StreakDays, a.Summary.AvgDaily, a.Summary.EstimatedFinishDays)
	fmt.Fprintf(&b, "掌握度分布：未学 %d / 学习中 %d / 复习中 %d / 已掌握 %d。\n",
		a.Mastery.Unlearned, a.Mastery.Learning, a.Mastery.Reviewing, a.Mastery.Mastered)
	fmt.Fprintf(&b, "学习行为分布：不会 %d 次、部分会 %d 次、蒙对 %d 次、直接掌握 %d 次。\n",
		a.Behavior.DontKnowCount, a.Behavior.PartialCount, a.Behavior.GuessedCount, a.Behavior.DirectMasterCount)

	if len(a.Forecast7d) > 0 {
		parts := make([]string, 0, len(a.Forecast7d))
		for _, f := range a.Forecast7d {
			parts = append(parts, fmt.Sprintf("%s %d题", f.Label, f.DueCount))
		}
		fmt.Fprintf(&b, "未来7天到期负荷：%s。\n", strings.Join(parts, "、"))
	}

	recent7New, recent7Rev, recent7Correct, recent7Wrong := 0, 0, 0, 0
	startIdx := len(a.Trend14d) - 7
	if startIdx < 0 {
		startIdx = 0
	}
	for _, d := range a.Trend14d[startIdx:] {
		recent7New += d.NewDone
		recent7Rev += d.ReviewDone
		recent7Correct += d.CorrectDone
		recent7Wrong += d.WrongDone
	}
	fmt.Fprintf(&b, "近7天完成：新学 %d 题、复习 %d 题、答对 %d 次、答错 %d 次。\n",
		recent7New, recent7Rev, recent7Correct, recent7Wrong)

	if len(a.WeakNodes) > 0 {
		b.WriteString("薄弱章节排行（按正确率从低到高）：\n")
		for i, n := range a.WeakNodes {
			fmt.Fprintf(&b, "%d. %s：已做 %d/%d 题，正确 %d，错 %d，正确率 %.1f%%\n",
				i+1, n.Title, n.DoneCount, n.TotalCount, n.CorrectCount, n.WrongCount, n.Accuracy)
		}
	} else {
		b.WriteString("薄弱章节：暂无足够做题数据，请结合当前起步进度给出开局节奏建议。\n")
	}
	return b.String()
}

// planAIAdvice serves today's cached AI study diagnosis or generates a fresh one via configured AI routes.
//
// planAIAdvice 返回今日缓存的 AI 学习诊断，或在刷新/无缓存时调用已配置的 AI 线路生成并落盘缓存。
func (h quizAPI) planAIAdvice(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	var in dto.QuizPlanAIAdviceReq
	if err := c.ShouldBindJSON(&in); err != nil && !errors.Is(err, io.EOF) {
		quizFail(c, http.StatusBadRequest, "请求格式不正确")
		return
	}
	if !quizAIAdviceLimiter.allow(c.ClientIP()) {
		quizFail(c, http.StatusTooManyRequests, "AI 诊断请求过于频繁，请稍后再试")
		return
	}

	planID := strings.TrimSpace(c.Param("id"))
	ctx := c.Request.Context()
	analytics, err := svc.GetPlanAnalytics(ctx, profileID, planID)
	if err != nil {
		if errors.Is(err, service.ErrQuizPlanNotFound) {
			quizFail(c, http.StatusNotFound, "学习计划不存在")
			return
		}
		h.internal(c, "plans/ai-advice", err)
		return
	}

	today := svc.StudyDayYmd(ctx, profileID)
	if !in.Refresh {
		if cached, model, found, cacheErr := svc.GetPlanAIAdviceCache(ctx, profileID, planID, today); cacheErr == nil && found {
			quizJSON(c, http.StatusOK, dto.QuizPlanAIAdviceResp{
				Advice: cached,
				DayYmd: today,
				Cached: true,
				Model:  model,
			})
			return
		}
	}

	routes := quizAIRoutes(h.app)
	if len(routes) == 0 {
		quizFail(c, http.StatusServiceUnavailable, "AI 线路尚未配置")
		return
	}

	start := time.Now()
	callCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	advice, model, err := service.AskDirectCompletion(callCtx, routes,
		quizAIAdviceSystemPrompt, buildQuizAIAdvicePrompt(analytics), 2048)
	if err != nil {
		if lg := h.app.Logger(); lg != nil {
			lg.Warn("quiz ai advice failed",
				zap.String("plan", planID), zap.String("error", err.Error()))
		}
		quizFail(c, http.StatusBadGateway, "AI 诊断生成失败，请稍后重试")
		return
	}

	if err := svc.SavePlanAIAdviceCache(ctx, profileID, planID, today, advice, model); err != nil {
		if lg := h.app.Logger(); lg != nil {
			lg.Warn("quiz ai advice cache save failed",
				zap.String("plan", planID), zap.String("error", err.Error()))
		}
	}

	quizJSON(c, http.StatusOK, dto.QuizPlanAIAdviceResp{
		Advice:    advice,
		DayYmd:    today,
		Cached:    false,
		Model:     model,
		ElapsedMs: time.Since(start).Milliseconds(),
	})
}

// getQuestionAIExplain serves the shared explanation of one question and never calls a model.
// A miss is a normal 200 with cached=false: the workbench then offers to generate it.
//
// getQuestionAIExplain 提供某道题的共享讲解，绝不调用模型。未命中是正常的 200 与 cached=false：
// 工作台随后提示可以生成。
func (h quizAPI) getQuestionAIExplain(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	if _, ok := h.profile(c, svc); !ok {
		return
	}
	qid := strings.TrimSpace(c.Query("qid"))
	if qid == "" {
		quizFail(c, http.StatusBadRequest, "缺少题目 ID")
		return
	}
	resp, found, err := svc.GetQuestionAIExplain(c.Request.Context(), qid)
	if err != nil {
		h.internal(c, "questions/ai-explain", err)
		return
	}
	if !found {
		quizJSON(c, http.StatusOK, gin.H{"qid": qid, "cached": false})
		return
	}
	quizJSON(c, http.StatusOK, resp)
}

// generateQuestionAIExplain generates and persists the shared explanation of one question.
//
// The cache is consulted before the rate limiter on purpose: a hit costs no tokens, so the
// second reader of a question must never be told to wait for the first reader's budget.
//
// generateQuestionAIExplain 生成并落盘某道题的共享讲解。
//
// 缓存先于限流检查是有意的：命中不消耗 token，因此同一道题的第二位读者绝不该因为第一位读者的预算而被要求等待。
func (h quizAPI) generateQuestionAIExplain(c *gin.Context) {
	if !h.writeAllowed(c) {
		return
	}
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	var in dto.QuizQuestionAIExplainReq
	if err := c.ShouldBindJSON(&in); err != nil {
		quizFail(c, http.StatusBadRequest, "请求格式不正确")
		return
	}
	qid := strings.TrimSpace(in.QID)
	if qid == "" {
		quizFail(c, http.StatusBadRequest, "缺少题目 ID")
		return
	}

	rawStream := strings.TrimSpace(c.Query("stream"))
	wantStream := rawStream == "1" || strings.EqualFold(rawStream, "true") ||
		strings.Contains(strings.ToLower(c.GetHeader("Accept")), "text/event-stream")

	writeSSE := func(writeMu *sync.Mutex) func(service.QuizAIExplainEvent) {
		flusher, canFlush := c.Writer.(http.Flusher)
		w := c.Writer
		return func(ev service.QuizAIExplainEvent) {
			payload, err := json.Marshal(ev)
			if err != nil {
				return
			}
			writeMu.Lock()
			_, _ = w.Write([]byte("data: "))
			_, _ = w.Write(payload)
			_, _ = w.Write([]byte("\n\n"))
			if canFlush {
				flusher.Flush()
			}
			writeMu.Unlock()
		}
	}
	startSSEHeaders := func() {
		c.Header("Content-Type", "text/event-stream; charset=utf-8")
		c.Header("Cache-Control", "no-store")
		c.Header("X-Accel-Buffering", "no")
		c.Status(http.StatusOK)
	}

	ctx := c.Request.Context()
	if cached, found, err := svc.GetQuestionAIExplain(ctx, qid); err != nil {
		h.internal(c, "questions/ai-explain", err)
		return
	} else if found {
		if wantStream {
			var writeMu sync.Mutex
			startSSEHeaders()
			emit := writeSSE(&writeMu)
			emit(service.QuizAIExplainEvent{Type: "done", Resp: cached})
			return
		}
		quizJSON(c, http.StatusOK, cached)
		return
	}

	if !quizQuestionAILimiter.allow(c.ClientIP()) {
		quizFail(c, http.StatusTooManyRequests, "AI 讲解请求过于频繁，请稍后再试")
		return
	}
	routes := quizAIRoutes(h.app)
	if len(routes) == 0 {
		quizFail(c, http.StatusServiceUnavailable, "AI 线路尚未配置")
		return
	}

	selfVerify := true
	if cfg := h.app.Config(); cfg != nil {
		selfVerify = cfg.Blog.QuizAISelfVerifyEnabled()
	}
	callCtx, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()

	if wantStream {
		if _, err := svc.GetQuestionByID(ctx, qid); err != nil {
			if errors.Is(err, service.ErrQuizQuestionNotFound) {
				quizFail(c, http.StatusNotFound, "题目不存在")
				return
			}
			h.internal(c, "questions/ai-explain", err)
			return
		}
		var writeMu sync.Mutex
		startSSEHeaders()
		emit := writeSSE(&writeMu)
		if _, err := svc.GetOrGenerateQuestionAIExplainStream(callCtx, routes, qid, profileID, selfVerify, emit); err != nil {
			if lg := h.app.Logger(); lg != nil {
				lg.Warn("quiz ai explain stream failed",
					zap.String("qid", qid), zap.String("error", err.Error()))
			}
			emit(service.QuizAIExplainEvent{Type: "error", Message: "AI 讲解生成失败，请稍后重试"})
		}
		return
	}

	resp, err := svc.GetOrGenerateQuestionAIExplain(callCtx, routes, qid, profileID, selfVerify)
	if err != nil {
		if errors.Is(err, service.ErrQuizQuestionNotFound) {
			quizFail(c, http.StatusNotFound, "题目不存在")
			return
		}
		if lg := h.app.Logger(); lg != nil {
			lg.Warn("quiz ai explain failed",
				zap.String("qid", qid), zap.String("error", err.Error()))
		}
		quizFail(c, http.StatusBadGateway, "AI 讲解生成失败，请稍后重试")
		return
	}
	quizJSON(c, http.StatusOK, resp)
}

// leaderboard returns the cross-profile ranking. range and sort are validated by the service,
// which normalises anything else to all/done.
//
// leaderboard 返回跨档案排行榜。range 与 sort 由服务层校验，其余取值归一为 all/done。
func (h quizAPI) leaderboard(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	resp, err := svc.GetLeaderboard(c.Request.Context(), profileID, c.Query("range"), c.Query("sort"))
	if err != nil {
		h.internal(c, "leaderboard", err)
		return
	}
	quizJSON(c, http.StatusOK, resp)
}

// startExam builds one mock paper.
// startExam 生成一份模拟试卷。
func (h quizAPI) startExam(c *gin.Context) {
	if !h.writeAllowed(c) {
		return
	}
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	var in dto.QuizExamStartReq
	if err := c.ShouldBindJSON(&in); err != nil {
		quizFail(c, http.StatusBadRequest, "请求格式不正确")
		return
	}
	out, err := svc.StartExam(c.Request.Context(), profileID, in)
	if err != nil {
		h.internal(c, "exam/start", err)
		return
	}
	quizJSON(c, http.StatusOK, out)
}

// submitExam judges the whole paper and stores the report.
// submitExam 统一判分并保存报告。
func (h quizAPI) submitExam(c *gin.Context) {
	if !h.writeAllowed(c) {
		return
	}
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	var in dto.QuizExamSubmitReq
	if err := c.ShouldBindJSON(&in); err != nil {
		quizFail(c, http.StatusBadRequest, "请求格式不正确")
		return
	}
	out, err := svc.SubmitExam(c.Request.Context(), profileID, in)
	if err != nil {
		h.internal(c, "exam/submit", err)
		return
	}
	quizJSON(c, http.StatusOK, out)
}

// examHistory returns the recent mock-exam reports.
// examHistory 返回近期的模考报告。
func (h quizAPI) examHistory(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	limit := quizIntParam(c.Query("limit"))
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	items, err := svc.ListExamHistory(c.Request.Context(), profileID, limit)
	if err != nil {
		h.internal(c, "exam/history", err)
		return
	}
	if items == nil {
		items = []dto.QuizExamSessionDTO{}
	}
	quizJSON(c, http.StatusOK, gin.H{"items": items})
}

// migrateLocal merges the browser's old wrong book into the cloud profile.
// migrateLocal 把浏览器里的旧错题本并入云端 profile。
func (h quizAPI) migrateLocal(c *gin.Context) {
	if !h.writeAllowed(c) {
		return
	}
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	var in struct {
		Items []dto.QuizLocalMigrateItem `json:"items"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		quizFail(c, http.StatusBadRequest, "请求格式不正确")
		return
	}
	out, err := svc.MigrateLocalWrongBook(c.Request.Context(), profileID, in.Items)
	if err != nil {
		h.internal(c, "migrate-local", err)
		return
	}
	quizJSON(c, http.StatusOK, out)
}

// exportMarkdown streams one Markdown review file.
//
// The filename travels twice: an ASCII fallback for clients that ignore RFC 5987, and the UTF-8
// form for every browser made this decade. The Chinese name is the point — a reader who exports
// three of these should be able to tell them apart in a downloads folder.
//
// exportMarkdown 输出一份 Markdown 复盘文件。
//
// 文件名走两遍：给忽略 RFC 5987 的客户端一份 ASCII 兜底，再给这十年内的每个浏览器一份 UTF-8 形态。
// 中文名才是重点——导出三份的读者应当能在下载文件夹里分辨它们。
func (h quizAPI) exportMarkdown(c *gin.Context) {
	svc, ok := h.service(c)
	if !ok {
		return
	}
	profileID, ok := h.profile(c, svc)
	if !ok {
		return
	}
	tab := strings.TrimSpace(c.Query("tab"))
	if tab == "" {
		tab = "wrong"
	}
	// The service returns the file name first and the body second; the router only decides how to
	// ship them.
	//
	// 服务先返回文件名、再返回正文；路由只决定如何下发。
	name, body, err := svc.ExportMarkdown(c.Request.Context(), profileID, tab)
	if err != nil {
		h.internal(c, "export/markdown", err)
		return
	}
	if strings.TrimSpace(name) == "" {
		name = "quiz-" + tab + ".md"
	}
	c.Header("Content-Type", "text/markdown; charset=utf-8")
	c.Header("Content-Disposition", quizAttachment(name))
	studyPrivateHeaders(c)
	c.String(http.StatusOK, body)
}

// quizAttachment builds the Content-Disposition value for one download.
//
// The name travels twice because two generations of clients read it differently: the plain
// filename= parameter is what an old client uses, and filename*=UTF-8” is what every browser
// made this decade uses. The plain one is stripped to printable ASCII rather than hard-coded, so
// the two never disagree about what was downloaded.
//
// quizAttachment 构造一次下载的 Content-Disposition 值。
//
// 名字写两遍，因为两代客户端读它的方式不同：旧的客户端用 filename= 那个参数，
// 而这十年内的每个浏览器用 filename*=UTF-8”。前者被剥成可打印 ASCII 而不是写死，
// 使两者永远不会对「下载了什么」给出不同说法。
func quizAttachment(name string) string {
	escaped := strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
	return `attachment; filename="` + quizASCIIFileName(name) + `"; filename*=UTF-8''` + escaped
}

// quizASCIIFileName reduces a download name to something safe inside a quoted header value.
//
// A quote or a backslash would end the parameter early, and a non-ASCII byte inside filename= is
// not portable — that is exactly what the filename* form is for.
//
// quizASCIIFileName 把下载名收窄成引号内安全的东西。
//
// 一个引号或反斜杠会提前结束参数，而 filename= 里的非 ASCII 字节不可移植——
// 那正是 filename* 形态存在的理由。
func quizASCIIFileName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r >= 32 && r < 127 && r != '"' && r != '\\' {
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" || out == ".md" {
		return "quiz-export.md"
	}
	return out
}

// quizIntParam parses one optional integer query parameter; anything unparsable means "default".
//
// A bad value is not an error here: every one of these parameters is optional, the frontend
// always sends numbers, and a 400 on a hand-edited URL would only make the workbench look broken.
//
// quizIntParam 解析一个可选整数查询参数；无法解析即表示「用默认值」。
//
// 坏值在这里不是错误：这些参数每一个都是可选的，前端总是发数字，
// 而对手改的 URL 回 400 只会让工作台显得坏掉。
func quizIntParam(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0
	}
	return n
}

// quizIntList parses a comma-separated list of integers, dropping anything unparsable.
// quizIntList 解析逗号分隔的整数列表，丢弃无法解析的项。
func quizIntList(raw string) []int {
	out := make([]int, 0, 4)
	for _, part := range strings.Split(raw, ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(part)); err == nil {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// quizStringList parses a comma-separated list of strings, dropping empty items.
// quizStringList 解析逗号分隔的字符串列表，丢弃空项。
func quizStringList(raw string) []string {
	out := make([]string, 0, 4)
	for _, part := range strings.Split(raw, ",") {
		if v := strings.TrimSpace(part); v != "" {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

package routers

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	gosqlite "github.com/glebarez/sqlite"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	"github.com/haierkeys/fast-note-sync-service/internal/service/mocks"
	"github.com/stretchr/testify/mock"
	"go.uber.org/zap"
)

// The workbench's regression suite.
//
// Three things are pinned here, and they are the three that cannot be checked by reading a diff:
//
//  1. The gate. One passphrase must open the questions and the textbooks together, a wrong one
//     must not, and the pages behind it must never be cacheable in public — a proxy that hands an
//     unlocked shelf page to the next visitor is the failure this whole design exists to prevent.
//  2. The stylesheets and the script. They are Go raw strings, so the compiler cannot see inside
//     them; a stray backtick or a dark rule without its system twin ships silently.
//  3. The two entries and the three capsule keys. The workbench is reachable from the top bar and
//     the mobile drawer, and the capsule still has exactly three keys.
//
// 工作台的回归测试。
//
// 这里钉住三件事，而它们正是读 diff 检查不出来的三件事：
//
//  1. 门禁。一个口令必须同时打开题目与教材，错的口令不能，而门后的页面绝不能被公开缓存——
//     一个把已解锁书架页交给下一位访客的代理，正是整套设计要防的事故。
//  2. 样式与脚本。它们是 Go 原始字符串，编译器看不进去；一个游离的反引号或一条没有系统孪生的
//     暗色规则会无声上线。
//  3. 两个入口与三个胶囊键。工作台可以从顶栏与移动抽屉到达，而胶囊仍然恰好三个键。

const quizTestPassphrase = "study-pass"

// newQuizTestEngine mounts the three route sets the workbench owns.
//
// It mounts them the way registerBlogRoutes does — pages on a group, API on the engine — because
// the split is part of the contract: the API must not sit behind the visit recorder.
//
// newQuizTestEngine 挂上工作台拥有的三组路由。
//
// 挂法与 registerBlogRoutes 一致——页面挂在分组上、接口挂在 engine 上——因为这条分界本身就是契约的一部分：
// 接口不得位于访问记录器之后。
func newQuizTestEngine(t *testing.T, passphrases []string) (*gin.Engine, *service.QuizV2Service) {
	r, svc, _ := newQuizTestServer(t, passphrases, "")
	return r, svc
}

// newQuizTestServer is the one setup path. newQuizTestEngine is the common case — no bank at all —
// while the queue-kind test needs a real bank and the user database path, so that it can move a
// card's due date the way only the passage of time otherwise would.
//
// newQuizTestServer 是唯一的搭建路径。newQuizTestEngine 是常见情形——完全没有题库——
// 而队列分流测试需要一个真实题库与用户库路径，以便像时间流逝那样拨动一张卡片的到期时间。
func newQuizTestServer(t *testing.T, passphrases []string, bankPath string) (*gin.Engine, *service.QuizV2Service, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	share := new(mocks.MockShareService)
	// The pages ask for the folder tree so their top bar carries the same links as every other
	// page. An empty answer is the honest stub: this suite is about the gate and the markup.
	//
	// 页面会索取目录树，使顶栏与其它页面带着同样的链接。空回答在这里是诚实的桩：
	// 这套测试关心的是门禁与标记。
	share.On("GetBlogNav", mock.Anything, mock.Anything).Return(nil, nil)

	svcs := &app.Services{ShareService: share}
	container := app.NewTestApp(svcs)
	enabled := true
	container.Config().Blog.Enabled = &enabled

	cfg := &container.Config().Blog
	cfg.QuizPassphrases = passphrases
	// Both databases live in the test's own directory: the bank is absent on purpose (the gate
	// must work without one), and the user database must never be written into the repository.
	//
	// 两个数据库都放在测试自己的目录里：题库刻意缺席（门禁必须在没有题库时也能工作），
	// 而用户库绝不能被写进仓库。
	if bankPath == "" {
		bankPath = filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	}
	cfg.QuizBankPath = bankPath
	userPath := filepath.Join(t.TempDir(), "quiz-user.sqlite3")
	cfg.QuizUserDBPath = userPath

	svc := service.NewQuizV2Service(cfg, "quiz-test-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	svcs.QuizV2Service = svc

	r := gin.New()
	blog := r.Group("")
	registerBlogShelfRoutes(blog, container)
	registerBlogQuizV2PageRoutes(blog, container)
	registerBlogQuizV2APIRoutes(r, container)
	return r, svc, userPath
}

// quizDo performs one request and returns the recorder.
// quizDo 执行一次请求并返回记录器。
func quizDo(r http.Handler, method, path string, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

// quizSessionCookie finds the gate cookie in one response.
// quizSessionCookie 在一次响应里找到门禁 Cookie。
func quizSessionCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == quizSessionCookieName {
			return c
		}
	}
	t.Fatalf("response carries no %s cookie", quizSessionCookieName)
	return nil
}

// TestStudyGateLocksBothDoorsUntilUnlocked is the core contract: with a passphrase configured,
// every content route answers with the unlock page (or a 401 for the routes that cannot render
// one) and never with a publicly cacheable response.
//
// TestStudyGateLocksBothDoorsUntilUnlocked 是核心契约：配置口令之后，每条内容路由都用解锁页
// （或对无法渲染页面的路由用 401）回答，且绝不发出可被公开缓存的响应。
func TestStudyGateLocksBothDoorsUntilUnlocked(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)

	r, _ := newQuizTestEngine(t, []string{quizTestPassphrase})

	pages := []struct {
		path string
		want string
	}{
		{"/blog/quiz", "进入刷题与教材资料"},
		{"/blog/quiz/wrong-book", "本机有旧错题本"},
		{"/blog/shelf", "解锁教材资料与题库"},
		{"/blog/shelf/demo", "解锁教材资料与题库"},
	}
	for _, tc := range pages {
		rec := quizDo(r, http.MethodGet, tc.path, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200 (the unlock page)", tc.path, rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, `class="gate-card"`) || !strings.Contains(body, `id="sg-form"`) {
			t.Fatalf("GET %s did not render the unlock card", tc.path)
		}
		if !strings.Contains(body, tc.want) {
			t.Fatalf("GET %s does not mention %q", tc.path, tc.want)
		}
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
			t.Fatalf("GET %s Cache-Control = %q, want private and no-store", tc.path, cc)
		}
		if xr := rec.Header().Get("X-Robots-Tag"); !strings.Contains(xr, "noindex") {
			t.Fatalf("GET %s X-Robots-Tag = %q, want noindex", tc.path, xr)
		}
	}

	// The shelf detail page must offer the address the reader actually asked for, so that the
	// unlock lands them on the book rather than on the wall.
	detail := quizDo(r, http.MethodGet, "/blog/shelf/demo", "", nil).Body.String()
	if !strings.Contains(detail, `data-next="/blog/shelf/demo"`) {
		t.Error("the unlock page for a book does not carry that book as its next address")
	}

	// Images cannot render a page, so they answer 401 — and still must not be cached publicly.
	for _, path := range []string{"/blog/shelfimg/demo/1", "/blog/shelfcover/demo"} {
		rec := quizDo(r, http.MethodGet, path, "", nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET %s = %d, want 401", path, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
			t.Fatalf("GET %s Cache-Control = %q, want private and no-store", path, cc)
		}
	}

	// The API answers JSON, not a page.
	rec := quizDo(r, http.MethodGet, "/api/blog/quiz/bootstrap", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bootstrap = %d, want 401", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "请先输入学习口令") {
		t.Fatalf("bootstrap body = %q, want the passphrase message", rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "private") {
		t.Fatalf("bootstrap Cache-Control = %q, want private", cc)
	}

	// The script itself is public: it carries no question and no reader state, and the unlock
	// page must not have to wait for a gated asset.
	//
	// 脚本本身是公开的：它不含题目也不含读者状态，而解锁页不该为了一个受门禁保护的资源再等一次。
	js := quizDo(r, http.MethodGet, "/blog/quiz.js", "", nil)
	if js.Code != http.StatusOK {
		t.Fatalf("GET /blog/quiz.js = %d, want 200", js.Code)
	}
	if ct := js.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("quiz.js Content-Type = %q", ct)
	}
	if cc := js.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("quiz.js Cache-Control = %q, want immutable", cc)
	}
}

// TestStudyGateUnlocksBothDoorsWithOneCookie is the "one passphrase, two doors" promise: the
// cookie issued for the workbench also opens the shelf, because they are the same secret.
//
// TestStudyGateUnlocksBothDoorsWithOneCookie 是「一个口令、两扇门」的承诺：为工作台签发的 Cookie
// 也能打开书架，因为它们是同一个秘密。
func TestStudyGateUnlocksBothDoorsWithOneCookie(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)

	r, _ := newQuizTestEngine(t, []string{quizTestPassphrase})

	rec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth",
		`{"passphrase":"`+quizTestPassphrase+`","next":"/blog/shelf"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var auth struct {
		OK   bool   `json:"ok"`
		Next string `json:"next"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &auth); err != nil {
		t.Fatalf("auth body is not JSON: %v", err)
	}
	if !auth.OK || auth.Next != "/blog/shelf" {
		t.Fatalf("auth = %+v, want ok with next /blog/shelf", auth)
	}
	cookie := quizSessionCookie(t, rec)
	if !cookie.HttpOnly {
		t.Error("the session cookie is not HttpOnly")
	}
	if cookie.Path != "/" {
		t.Errorf("the session cookie Path = %q, want /", cookie.Path)
	}

	quizPage := quizDo(r, http.MethodGet, "/blog/quiz", "", cookie)
	if quizPage.Code != http.StatusOK {
		t.Fatalf("unlocked /blog/quiz = %d, want 200", quizPage.Code)
	}
	if !strings.Contains(quizPage.Body.String(), `id="fns-quiz-app"`) {
		t.Fatal("the unlocked page did not render the workbench mount point")
	}
	if !strings.Contains(quizPage.Body.String(), `data-initial-tab="plan"`) {
		t.Fatal("the workbench page did not open the plan view")
	}
	if cc := quizPage.Header().Get("Cache-Control"); !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
		t.Fatalf("unlocked /blog/quiz Cache-Control = %q, want private and no-store", cc)
	}

	wrongPage := quizDo(r, http.MethodGet, "/blog/quiz/wrong-book", "", cookie)
	if wrongPage.Code != http.StatusOK || !strings.Contains(wrongPage.Body.String(), `data-initial-tab="wrong"`) {
		t.Fatalf("unlocked /blog/quiz/wrong-book = %d, want the wrong-book view", wrongPage.Code)
	}

	shelf := quizDo(r, http.MethodGet, "/blog/shelf", "", cookie)
	if shelf.Code != http.StatusOK {
		t.Fatalf("unlocked /blog/shelf = %d, want 200", shelf.Code)
	}
	if strings.Contains(shelf.Body.String(), `class="gate-card"`) {
		t.Fatal("the same cookie did not unlock the shelf")
	}
	if cc := shelf.Header().Get("Cache-Control"); !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
		t.Fatalf("unlocked /blog/shelf Cache-Control = %q, want private and no-store", cc)
	}

	// The API is behind the same cookie. A missing question bank is not a gate failure: the
	// service answers 200 with available:false, which is exactly what the workbench shows a
	// reader while the bank file is being uploaded.
	//
	// 接口在同一枚 Cookie 之后。题库缺失不是门禁失败：服务回 200 且 available:false，
	// 这正是题库文件还在上传时工作台展示给读者的状态。
	boot := quizDo(r, http.MethodGet, "/api/blog/quiz/bootstrap", "", cookie)
	if boot.Code != http.StatusOK {
		t.Fatalf("unlocked bootstrap = %d, want 200: %s", boot.Code, boot.Body.String())
	}
	if !strings.Contains(boot.Body.String(), `"available"`) {
		t.Fatalf("bootstrap body = %q", boot.Body.String())
	}

	// Logging out closes both doors again.
	//
	// 退出登录会把两扇门重新关上。
	out := quizDo(r, http.MethodPost, "/api/blog/quiz/logout", "", cookie)
	if out.Code != http.StatusOK {
		t.Fatalf("logout = %d, want 200", out.Code)
	}
	cleared := quizSessionCookie(t, out)
	if cleared.Value != "" || cleared.MaxAge >= 0 {
		t.Fatalf("logout did not clear the cookie: %+v", cleared)
	}
}

// TestStudyGateRejectsWrongPassphraseAndThenRateLimits pins both halves of the brute-force
// defence: a wrong passphrase is a 401, and the eleventh wrong guess in five minutes is a 429.
//
// TestStudyGateRejectsWrongPassphraseAndThenRateLimits 钉住防爆破的两半：错口令是 401，
// 而五分钟内第十一次猜错是 429。
func TestStudyGateRejectsWrongPassphraseAndThenRateLimits(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)

	r, _ := newQuizTestEngine(t, []string{quizTestPassphrase})

	first := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"nope"}`, nil)
	if first.Code != http.StatusUnauthorized {
		t.Fatalf("wrong passphrase = %d, want 401", first.Code)
	}
	if !strings.Contains(first.Body.String(), "口令不正确") {
		t.Fatalf("wrong passphrase body = %q", first.Body.String())
	}

	for i := 1; i < quizAuthFailLimit; i++ {
		quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"nope"}`, nil)
	}
	blocked := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"nope"}`, nil)
	if blocked.Code != http.StatusTooManyRequests {
		t.Fatalf("the %dth wrong passphrase = %d, want 429", quizAuthFailLimit+1, blocked.Code)
	}
	if !strings.Contains(blocked.Body.String(), "口令尝试过于频繁") {
		t.Fatalf("rate-limited body = %q", blocked.Body.String())
	}

	// Even the right passphrase is refused while the window is full: otherwise the limit would
	// only slow a script down by ten guesses per five minutes, which is not a limit at all.
	//
	// 窗口满时连正确的口令也被拒绝：否则这条限制只是把脚本拖慢到每五分钟十次，那根本不叫限制。
	stillBlocked := quizDo(r, http.MethodPost, "/api/blog/quiz/auth",
		`{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if stillBlocked.Code != http.StatusTooManyRequests {
		t.Fatalf("correct passphrase while blocked = %d, want 429", stillBlocked.Code)
	}
}

// TestStudyGateOffKeepsTheSiteOpen is the backwards-compatibility clause: a deployment that never
// configured a passphrase serves the same pages it always did, with the same public cache.
//
// TestStudyGateOffKeepsTheSiteOpen 是向后兼容条款：从未配置口令的部署照旧提供它一直提供的页面，
// 连公开缓存也照旧。
func TestStudyGateOffKeepsTheSiteOpen(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)

	r, svc := newQuizTestEngine(t, nil)
	if svc.GateEnabled() {
		t.Fatal("a service built without passphrases reports the gate as enabled")
	}

	quizPage := quizDo(r, http.MethodGet, "/blog/quiz", "", nil)
	if quizPage.Code != http.StatusOK || !strings.Contains(quizPage.Body.String(), `id="fns-quiz-app"`) {
		t.Fatalf("ungated /blog/quiz = %d, want the workbench shell", quizPage.Code)
	}
	if !strings.Contains(quizPage.Body.String(), `data-gate-enabled="0"`) {
		t.Fatal("the workbench page does not tell the script that the gate is off")
	}

	shelf := quizDo(r, http.MethodGet, "/blog/shelf", "", nil)
	if shelf.Code != http.StatusOK {
		t.Fatalf("ungated /blog/shelf = %d, want 200", shelf.Code)
	}
	if strings.Contains(shelf.Body.String(), `class="gate-card"`) {
		t.Fatal("an ungated deployment still rendered the unlock page")
	}
	if cc := shelf.Header().Get("Cache-Control"); !strings.Contains(cc, "public") {
		t.Fatalf("ungated /blog/shelf Cache-Control = %q, want the public cache", cc)
	}
}

// TestStudyNextPathIsAnAllowList guards the one redirect this gate performs.
//
// A gate that returns wherever it is told is an open redirect, and the sites that get used for
// phishing are exactly the ones with a trusted domain and a helpful "next" parameter.
//
// TestStudyNextPathIsAnAllowList 守住这个门禁唯一的一次跳转。
//
// 一个「让它跳哪就跳哪」的门禁就是开放重定向，而被用来钓鱼的站点，恰恰是那些域名可信、
// 又贴心地提供一个 next 参数的站点。
func TestStudyNextPathIsAnAllowList(t *testing.T) {
	allowed := []string{
		"/blog/quiz",
		"/blog/quiz/wrong-book",
		"/blog/quiz?tab=wrong",
		"/blog/shelf",
		"/blog/shelf/demo",
	}
	for _, p := range allowed {
		if !isSafeNextPath(p) {
			t.Errorf("%q was rejected, want accepted", p)
		}
	}
	rejected := []string{
		"",
		"//evil.example",
		"https://evil.example",
		"/blog/quizzy",
		"/blog/shelfx",
		"/etc/passwd",
		"/blog/shelf\\demo",
		"/blog/quiz\r\nSet-Cookie: x=1",
		"blog/quiz",
	}
	for _, p := range rejected {
		if isSafeNextPath(p) {
			t.Errorf("%q was accepted, want rejected", p)
		}
	}
	if got := safeStudyNext("//evil.example"); got != "/blog/quiz" {
		t.Errorf("safeStudyNext fell back to %q, want /blog/quiz", got)
	}
}

// TestQuizV2StylesFollowTheThemeRules is the same guard the article stylesheet has, applied to the
// two new sheets: every dark rule needs its system twin, and no page may invent a variable, an
// accent colour or a light-only rgba fill.
//
// TestQuizV2StylesFollowTheThemeRules 是文章样式表已有的那条守卫，用在两份新样式上：
// 每条暗色规则都需要系统孪生，且任何页面都不得自造变量、强调色或只对白底成立的 rgba。
func TestQuizV2StylesFollowTheThemeRules(t *testing.T) {
	sheets := map[string]string{
		"blogQuizV2CSS":         blogQuizV2CSS,
		"blogStudyGateCSS":      blogStudyGateCSS,
		"blogStudyGateShellCSS": blogStudyGateShellCSS,
	}
	for name, src := range sheets {
		if strings.TrimSpace(src) == "" {
			t.Fatalf("%s is empty", name)
		}
		for _, banned := range []struct{ token, why string }{
			{"--line", "no such variable exists in blog_theme.go"},
			{"#a4703c", "a fourth accent colour; the site has --primary and --graph-accent"},
			{"rgba(", "hard-coded light-only fills; use color-mix over var(--foreground)"},
		} {
			if strings.Contains(src, banned.token) {
				t.Errorf("%s contains %q: %s", name, banned.token, banned.why)
			}
		}
		for _, decl := range []string{"--gsec-0:", "--gsec-1:", "--gsec-other:"} {
			if strings.Contains(src, decl) {
				t.Errorf("%s re-declares %q; the palette belongs to blog_theme.go", name, decl)
			}
		}

		clean := stripCSSCommentsForTest(src)
		darks := cssSelectorsWithPrefix(clean, "html.dark ")
		twins := cssSelectorsWithPrefix(clean, "html:not(.light) ")
		for sel := range darks {
			if !twins[sel] {
				t.Errorf("%s: `html.dark %s` has no `html:not(.light) %s` twin", name, sel, sel)
			}
		}
	}

	// The workbench stylesheet must be scoped to the mount point, or its rules leak into every
	// other page that happens to use a class called .card.
	//
	// 工作台样式必须限定在挂载点之下，否则它的规则会漏进其它恰好用了 .card 这个类名的页面。
	if !strings.Contains(blogQuizV2CSS, ".fns-quiz") {
		t.Error("blogQuizV2CSS is not scoped to .fns-quiz")
	}
}

// TestQuizV2ScriptHasNoBackticksAndParses guards the mistake this package has made more than once:
// a backtick inside a Go raw string truncates the constant, and the compiler reports it far from
// the real line. The parser check is the other half — a stray brace ships as a page where every
// button does nothing.
//
// TestQuizV2ScriptHasNoBackticksAndParses 守住这个包犯过不止一次的错误：Go 原始字符串里的一个反引号
// 会截断常量，而编译器会在离真正那一行很远的地方报错。解析检查是另一半——一个多余的括号会以
// 「页面上每个按钮都失效」的形式上线。
func TestQuizV2ScriptHasNoBackticksAndParses(t *testing.T) {
	if strings.Contains(blogQuizV2Script, "`") {
		t.Fatal("blogQuizV2Script contains a backtick")
	}
	if strings.TrimSpace(blogQuizV2Script) == "" {
		t.Fatal("blogQuizV2Script is empty")
	}
	// The script and the router must agree on the mount point and on at least one endpoint; a
	// rename on either side is otherwise only discoverable in a browser.
	//
	// 脚本与路由必须就挂载点和至少一个端点达成一致；否则任一侧改名都只能在浏览器里被发现。
	for _, want := range []string{"fns-quiz-app", "/api/blog/quiz/"} {
		if !strings.Contains(blogQuizV2Script, want) {
			t.Errorf("blogQuizV2Script never mentions %q", want)
		}
	}
	nodeCheckModule(t, "blogQuizV2Script", blogQuizV2Script)
}

// TestWorkbenchHasTwoEntriesAndTheCapsuleKeepsThree pins the navigation change: the workbench is
// reachable from the desktop top bar and the mobile drawer, and the capsule is untouched.
//
// TestWorkbenchHasTwoEntriesAndTheCapsuleKeepsThree 钉住这次导航改动：工作台可从桌面顶栏与
// 移动抽屉到达，而胶囊没有被碰过。
func TestWorkbenchHasTwoEntriesAndTheCapsuleKeepsThree(t *testing.T) {
	var buf strings.Builder
	err := blogCardTmpl.Execute(&buf, blogCardView{
		blogChrome: blogChrome{
			Title:    "问道漫步",
			SiteName: "问道漫步",
			Pages:    []dto.BlogNavPageDTO{{Alias: "about", Title: "关于我", URL: "/blog/about"}},
		},
		DockJS: "void 0;",
	})
	if err != nil {
		t.Fatalf("render card page: %v", err)
	}
	out := buf.String()

	// Exactly two: one in .topnav, one in .mnav. A third would mean the entry leaked into the
	// capsule or the footer, both of which were explicitly out of scope.
	//
	// 恰好两个：.topnav 一个、.mnav 一个。第三个意味着入口漏进了胶囊或页脚，而两者都明确不在范围内。
	if n := strings.Count(out, `<a href="/blog/quiz">刷题</a>`); n != 2 {
		t.Fatalf("the card page carries %d workbench entries, want 2 (top nav + mobile drawer)", n)
	}
	if n := strings.Count(out, `class="dock-b"`); n != 3 {
		t.Fatalf("the capsule has %d keys, want 3", n)
	}
	if !strings.Contains(out, "--dock-n:3") {
		t.Fatal("the capsule no longer declares --dock-n:3")
	}

	// The article page has its own top bar, and it must offer the same way in.
	//
	// 文章页有它自己的顶栏，而它也必须提供同一个入口。
	var page strings.Builder
	if err := blogPageTmpl.Execute(&page, blogPageView{
		SiteName: "test",
		Pages:    []dto.BlogNavPageDTO{{Alias: "about", Title: "关于我", URL: "/blog/about"}},
	}); err != nil {
		t.Fatalf("render page note: %v", err)
	}
	if !strings.Contains(page.String(), `<a href="/blog/quiz">刷题</a>`) {
		t.Fatal("the article/page top bar has no workbench entry")
	}
}

// TestArticlePageNoLongerCarriesTheExerciseCard is the other half of the retirement: the old
// chapter-end card is gone from the article template, so no reader is offered a dead panel.
//
// TestArticlePageNoLongerCarriesTheExerciseCard 是退役的另一半：旧的章末练习卡已从文章模板中移除，
// 因此不会有读者被给到一个失效的面板。
func TestArticlePageNoLongerCarriesTheExerciseCard(t *testing.T) {
	src := blogPostTmpl.Tree.Root.String()
	for _, gone := range []string{`id="fns-quiz"`, "章末练习", ".Quiz", "quiz-stage"} {
		if strings.Contains(src, gone) {
			t.Errorf("the article template still contains %q", gone)
		}
	}
}

// TestQuizV2MobileLayoutCannotOverflow pins the four rules that keep the workbench inside a
// 390px viewport. Each one is a separate way the page grew past the screen in the shipped build:
//
//  1. .fns-quiz had `margin:0 auto` inside a flex column, which cancels stretch and leaves the
//     element at its max-content width — 638.71px on a 390px phone.
//  2. .qz-tabs and the view host had no min-width:0, so one nowrap row could widen the page.
//  3. .qz-mig carried display:flex, which beats the browser's [hidden]{display:none}: an empty
//     green capsule sat under the tabs on every view.
//  4. .qz-select hid the native arrow with appearance:none and drew its own out of two
//     linear-gradients. Two hand-drawn halves read as two arrows, and any engine that ignores
//     appearance:none (a WebView may) paints the native one beside them.
//
// TestQuizV2MobileLayoutCannotOverflow 钉住四条把工作台关在 390px 视口里的规则。每一条都是
// 上线版本里页面撑出屏幕的一种独立方式：
//
//  1. .fns-quiz 在 flex column 里带 margin:0 auto，会取消 stretch，元素停在 max-content 宽度——
//     390px 手机上就是 638.71px。
//  2. .qz-tabs 与视图宿主没有 min-width:0，一行 nowrap 就能把页面推宽。
//  3. .qz-mig 带 display:flex，盖过浏览器的 [hidden]{display:none}：每个视图的页签下都挂着
//     一条空绿胶囊。
//  4. .qz-select 用 appearance:none 抹掉原生箭头、再用两层 linear-gradient 手拼一个：两半
//     三角本身就像两个箭头，而不认 appearance:none 的引擎（WebView 可能如此）会把原生箭头
//     画在旁边。
func TestQuizV2MobileLayoutCannotOverflow(t *testing.T) {
	css := blogQuizV2CSS

	// ── 1. The root is exactly as wide as its container, never its max-content ──────────
	root, ok := cssRuleBody(css, ".fns-quiz")
	if !ok {
		t.Fatal("stylesheet has no .fns-quiz rule")
	}
	for _, want := range []string{"width:100%", "min-width:0", "max-width:1080px"} {
		if !strings.Contains(root, want) {
			t.Errorf(".fns-quiz is missing %q; a flex-column auto margin cancels stretch and the page grows to max-content", want)
		}
	}

	// ── 2. The two hosts that carried the overflow ──────────────────────────────────────
	if !strings.Contains(css, "#qz-view{min-width:0;max-width:100%}") {
		t.Error("#qz-view must be pinned to min-width:0;max-width:100%")
	}
	mobile, ok := cssRuleBody(css, "@media (max-width:860px)")
	if !ok {
		t.Fatal("stylesheet has no mobile media query")
	}
	for _, want := range []string{
		".qz-tabs{flex:1 1 100%;order:2;width:100%;max-width:100%;overflow-x:auto}",
		".qz-tools{order:1;margin-left:auto;flex:1 1 100%;justify-content:flex-end}",
		"overflow-wrap:anywhere",
	} {
		if !strings.Contains(mobile, want) {
			t.Errorf("the mobile media query is missing %q", want)
		}
	}

	// ── 3. An empty or hidden migration banner must not paint ───────────────────────────
	if !strings.Contains(css, ".qz-mig[hidden],.qz-mig:empty{display:none!important}") {
		t.Error(".qz-mig[hidden] and .qz-mig:empty must be display:none!important")
	}

	// ── 4. Exactly one arrow, and it is the browser's ─────────────────────────────────
	// The previous fix hid the native arrow with appearance:none and drew a caret out of
	// two linear-gradients. Two hand-drawn halves read as two arrows, and any engine that
	// ignores appearance:none (Android WebView does) paints the native one beside them.
	// So the contract is now the opposite: never hide the native arrow, never draw one.
	sel, ok := cssRuleBody(css, ".qz-select")
	if !ok {
		t.Fatal("stylesheet has no .qz-select rule")
	}
	for _, bad := range []string{"appearance:none", "-webkit-appearance:none", "-moz-appearance:none", "linear-gradient"} {
		if strings.Contains(sel, bad) {
			t.Errorf(".qz-select must not hide or hand-draw the arrow; found %q", bad)
		}
	}
	for _, want := range []string{"padding-right:2rem", "color-scheme:light"} {
		if !strings.Contains(sel, want) {
			t.Errorf(".qz-select is missing %q", want)
		}
	}
	// The native arrow is drawn by the UA, so its colour comes from color-scheme. Without the
	// dark tracks a night-coloured page gets a black arrow on a black field.
	for _, want := range []string{
		"html.dark .qz-select{color-scheme:dark}",
		"@media (prefers-color-scheme:dark){html:not(.light) .qz-select{color-scheme:dark}}",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("the stylesheet is missing %q", want)
		}
	}

	// ── 5. The year pills wrap instead of being cut in half ─────────────────────────────
	if !strings.Contains(css, ".qz-wrap-x{flex-wrap:wrap;overflow-x:visible;padding-right:0}") {
		t.Error(".qz-wrap-x must wrap instead of clipping the last year pill")
	}
	if !strings.Contains(blogQuizV2Script, "qz-scroll-x qz-wrap-x") {
		t.Error("the school-exam year row must carry qz-wrap-x")
	}

	// ── 6. q6 visual polish invariants: mobile home tabs wrap, restrained <mark>, dark inputs ──
	if !strings.Contains(mobile, ".qz-home .qz-tabs{flex:0 0 auto;order:0;flex-wrap:wrap;justify-content:center;gap:.35rem .9rem;overflow:visible}") {
		t.Error("mobile .qz-home .qz-tabs must wrap centered so 收藏夹 is never clipped at 390px")
	}
	for _, want := range []string{
		".fns-quiz mark,#qz-imm mark,.qz-float mark{",
		".qz-input,.qz-textarea{color-scheme:light}",
		"html.dark .qz-input{color-scheme:dark}",
		"html.dark .qz-textarea{color-scheme:dark}",
		"html:not(.light) .qz-input{color-scheme:dark}",
		"html:not(.light) .qz-textarea{color-scheme:dark}",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("the stylesheet is missing q6 polish rule %q", want)
		}
	}
}

// ── Plan queue kinds over HTTP ──────────────────────────────────────────────────────────────

// quizTestBankSchema is the part of the real bank schema the queue endpoint reads. The service
// suite pins the whole schema; this one only has to be real enough to build a plan queue and to
// keep a shared-stem group adjacent.
//
// quizTestBankSchema 是队列端点读取的那部分真实题库表结构。完整表结构由 service 包的测试钉住；
// 这里只需要真实到足以构建一个计划队列、并让一个共用题干题组保持相邻。
var quizTestBankSchema = []string{
	`CREATE TABLE quiz_questions (
		qid              TEXT PRIMARY KEY,
		raw_id           TEXT,
		bank_key         TEXT,
		subject_id       TEXT,
		subject_name     TEXT,
		chapter_id       TEXT,
		chapter_name     TEXT,
		sort_order       INTEGER,
		q_mode           INTEGER,
		type_str         TEXT,
		group_key        TEXT,
		group_seq        INTEGER,
		stem             TEXT,
		options_json     TEXT,
		answer           TEXT,
		explanation      TEXT,
		restore_text     TEXT,
		outline_text     TEXT,
		difficulty       INTEGER,
		exam_year        TEXT,
		school_name      TEXT,
		dup_fingerprint  TEXT,
		dup_school_count INTEGER,
		dup_schools_json TEXT)`,
	`CREATE TABLE quiz_groups (
		group_key           TEXT PRIMARY KEY,
		bank_key            TEXT,
		chapter_id          TEXT,
		group_type          TEXT,
		shared_stem         TEXT,
		shared_options_json TEXT,
		sort_order          INTEGER)`,
}

// quizTestQuestion is one row of the seeded bank.
//
// quizTestQuestion 是种子题库的一行。
type quizTestQuestion struct {
	qid, chapterID, groupKey, stem, answer string
	sortOrder, groupSeq                    int
}

// quizTestDSN builds the same file: URI the service uses, so a test connection and the service
// connection open the very same file the very same way.
//
// quizTestDSN 构造与服务相同的 file: URI，使测试连接与服务连接以同样的方式打开同一个文件。
func quizTestDSN(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	return "file:///" + strings.TrimPrefix(filepath.ToSlash(abs), "/") + "?_pragma=busy_timeout(5000)"
}

// quizTestSeedBank writes four questions, two of them a shared-stem group, into a fresh file.
//
// quizTestSeedBank 把四道题写进一个新文件，其中两道构成一个共用题干题组。
func quizTestSeedBank(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open(gosqlite.DriverName, quizTestDSN(path))
	if err != nil {
		t.Fatalf("open test bank: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, stmt := range quizTestBankSchema {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("install test bank schema: %v", err)
		}
	}
	if _, err := db.Exec(`INSERT INTO quiz_groups
		(group_key, bank_key, chapter_id, group_type, shared_stem, shared_options_json, sort_order)
		VALUES ('g1', 'oral', 'C1', 'A3A4', '共用题干', '[]', 1)`); err != nil {
		t.Fatalf("insert test group: %v", err)
	}
	rows := []quizTestQuestion{
		{qid: "bq1", chapterID: "C1", groupKey: "g1", groupSeq: 1, sortOrder: 1, stem: "第一题", answer: "A"},
		{qid: "bq2", chapterID: "C1", groupKey: "g1", groupSeq: 2, sortOrder: 2, stem: "第二题", answer: "B"},
		{qid: "bq3", chapterID: "C2", sortOrder: 3, stem: "第三题", answer: "C"},
		{qid: "bq4", chapterID: "C2", sortOrder: 4, stem: "第四题", answer: "D"},
	}
	for _, r := range rows {
		if _, err := db.Exec(`INSERT INTO quiz_questions
			(qid, raw_id, bank_key, subject_id, subject_name, chapter_id, chapter_name, sort_order,
			 q_mode, type_str, group_key, group_seq, stem, options_json, answer, explanation,
			 restore_text, outline_text, difficulty, exam_year, school_name, dup_fingerprint,
			 dup_school_count, dup_schools_json)
			VALUES (?, ?, 'oral', 'S1', '口腔修复学', ?, '第一章', ?, 1, '单选题', ?, ?, ?, '[]', ?,
			        '', '', '', 2, '', '', ?, 0, '[]')`,
			r.qid, r.qid, r.chapterID, r.sortOrder, r.groupKey, r.groupSeq, r.stem, r.answer,
			"fp-"+r.qid); err != nil {
			t.Fatalf("insert test question %s: %v", r.qid, err)
		}
	}
}

// TestQuizV2PlanQueueKindOverHTTP pins the query parameter a flashcard-style home screen uses:
// ?kind=new and ?kind=review must each answer normally and hand out only their own pile, and the
// plan body must carry the two remaining badges those buttons print.
//
// TestQuizV2PlanQueueKindOverHTTP 钉住背单词式主页使用的查询参数：?kind=new 与 ?kind=review
// 都必须正常作答且只发出自己那一堆，计划体里必须带着那两个按钮印的剩余角标。
func TestQuizV2PlanQueueKindOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)
	r, _, userPath := newQuizTestServer(t, []string{quizTestPassphrase}, bankPath)

	rec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth",
		`{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	cookie := quizSessionCookie(t, rec)

	// The whole-bank daily plan the home screen's "start without a plan" button creates. No pseudo
	// plan id is invented: an empty scope is the whole bank, and the row is real.
	//
	// 主页「没有计划也能开始」按钮创建的全库每日计划。不发明伪计划 id：空范围就是整个题库，
	// 而这一行是真实数据。
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/plans",
		`{"name":"全库每日计划","scope":{"banks":[],"subjects":[],"chapters":[]},`+
			`"dailyNew":2,"dailyReview":2,"setActive":true}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("create plan = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var plan dto.QuizPlanDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatalf("decode plan: %v", err)
	}
	if plan.PlanID == "" || plan.TotalInScope != 4 {
		t.Fatalf("plan = %+v, want a real id and 4 questions in scope", plan)
	}
	if plan.TodayRemNew != 2 || plan.TodayRemReview != 0 {
		t.Fatalf("plan badges = new %d review %d, want 2/0", plan.TodayRemNew, plan.TodayRemReview)
	}

	queuePath := "/api/blog/quiz/plans/" + plan.PlanID + "/queue"
	rec = quizDo(r, http.MethodGet, queuePath+"?kind=new", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("queue kind=new = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var newQueue dto.QuizPlanQueueResp
	if err := json.Unmarshal(rec.Body.Bytes(), &newQueue); err != nil {
		t.Fatalf("decode new queue: %v", err)
	}
	if newQueue.ReviewCount != 0 || newQueue.NewCount != 2 || len(newQueue.Questions) != 2 {
		t.Fatalf("kind=new queue = %d questions, %d new, %d reviews, want 2/2/0",
			len(newQueue.Questions), newQueue.NewCount, newQueue.ReviewCount)
	}
	for _, q := range newQueue.Questions {
		if q.SRS != nil {
			t.Fatalf("kind=new handed out %s, which already has a card", q.QID)
		}
	}

	// Nothing is due yet, so the review pile is empty rather than an error.
	//
	// 此刻没有到期卡片，因此复习堆是空的，而不是一个错误。
	rec = quizDo(r, http.MethodGet, queuePath+"?kind=review", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("queue kind=review = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var reviewQueue dto.QuizPlanQueueResp
	if err := json.Unmarshal(rec.Body.Bytes(), &reviewQueue); err != nil {
		t.Fatalf("decode review queue: %v", err)
	}
	if reviewQueue.NewCount != 0 || reviewQueue.ReviewCount != 0 || len(reviewQueue.Questions) != 0 {
		t.Fatalf("kind=review queue = %d questions, want none before any answer",
			len(reviewQueue.Questions))
	}

	// Learn one question through the API, then move its card into the past: no endpoint can
	// schedule a card as already due, and the passage of time is the only other way.
	//
	// 通过接口学一道题，再把卡片拨到过去：没有任何端点能把卡片排成已到期，时间流逝是唯一的
	// 另一种办法。
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/answer",
		`{"qid":"bq1","choice":"A","planId":"`+plan.PlanID+`"}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("answer = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	userDB, err := sql.Open(gosqlite.DriverName, quizTestDSN(userPath))
	if err != nil {
		t.Fatalf("open user db: %v", err)
	}
	t.Cleanup(func() { _ = userDB.Close() })
	if _, err := userDB.Exec(`UPDATE quiz_srs_cards SET due_at = ?`, time.Now().Unix()-60); err != nil {
		t.Fatalf("force due: %v", err)
	}

	rec = quizDo(r, http.MethodGet, queuePath+"?kind=review", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("queue kind=review after answer = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	reviewQueue = dto.QuizPlanQueueResp{}
	if err := json.Unmarshal(rec.Body.Bytes(), &reviewQueue); err != nil {
		t.Fatalf("decode review queue again: %v", err)
	}
	if reviewQueue.NewCount != 0 || reviewQueue.ReviewCount != 1 || len(reviewQueue.Questions) != 1 {
		t.Fatalf("kind=review queue = %d questions, %d new, %d reviews, want 1/0/1",
			len(reviewQueue.Questions), reviewQueue.NewCount, reviewQueue.ReviewCount)
	}
	due := reviewQueue.Questions[0]
	if due.QID != "bq1" {
		t.Fatalf("kind=review handed out %q, want bq1", due.QID)
	}
	if due.SRS == nil || due.SRS.DueAt > time.Now().Unix() {
		t.Fatalf("kind=review handed out a card that is not due: %+v", due.SRS)
	}
	if reviewQueue.Plan.TodayRemReview != 1 || reviewQueue.Plan.TodayRemNew != 1 {
		t.Fatalf("badges after one answer = new %d review %d, want 1/1",
			reviewQueue.Plan.TodayRemNew, reviewQueue.Plan.TodayRemReview)
	}

	rec = quizDo(r, http.MethodGet, queuePath+"?kind=new", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("queue kind=new after answer = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	newQueue = dto.QuizPlanQueueResp{}
	if err := json.Unmarshal(rec.Body.Bytes(), &newQueue); err != nil {
		t.Fatalf("decode new queue again: %v", err)
	}
	if newQueue.ReviewCount != 0 || newQueue.NewCount != 1 || len(newQueue.Questions) != 1 {
		t.Fatalf("kind=new queue = %d questions, %d new, %d reviews, want 1/1/0",
			len(newQueue.Questions), newQueue.NewCount, newQueue.ReviewCount)
	}
	if newQueue.Questions[0].QID == "bq1" {
		t.Fatal("kind=new handed out bq1, which the reader has already learned")
	}

	// No kind at all keeps the historical mixed queue, so an old client is unaffected.
	//
	// 完全不传 kind 时保持历史的混合队列，旧客户端因此不受影响。
	rec = quizDo(r, http.MethodGet, queuePath, "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("queue without kind = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var mixed dto.QuizPlanQueueResp
	if err := json.Unmarshal(rec.Body.Bytes(), &mixed); err != nil {
		t.Fatalf("decode mixed queue: %v", err)
	}
	if mixed.NewCount != 1 || mixed.ReviewCount != 1 || len(mixed.Questions) != 2 {
		t.Fatalf("mixed queue = %d questions, %d new, %d reviews, want 2/1/1",
			len(mixed.Questions), mixed.NewCount, mixed.ReviewCount)
	}
}

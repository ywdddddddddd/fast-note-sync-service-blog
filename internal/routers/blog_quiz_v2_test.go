package routers

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	gosqlite "github.com/glebarez/sqlite"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/config"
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

// TestBlogQuizV2AITipQRRoute verifies the public /blog/ai-tip-qr.jpg endpoint: 404 when absent,
// 200 with public 1-day cache and extension-derived Content-Type when present (both GET and HEAD),
// and never blocked by the passphrase gate.
func TestBlogQuizV2AITipQRRoute(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)

	gin.SetMode(gin.TestMode)
	share := new(mocks.MockShareService)
	share.On("GetBlogNav", mock.Anything, mock.Anything).Return(nil, nil)

	svcs := &app.Services{ShareService: share}
	container := app.NewTestApp(svcs)
	enabled := true
	container.Config().Blog.Enabled = &enabled
	container.Config().Blog.QuizPassphrases = []string{quizTestPassphrase}
	dir := t.TempDir()
	container.Config().Blog.QuizBankPath = filepath.Join(dir, "quiz-bank.sqlite3")
	container.Config().Blog.QuizUserDBPath = filepath.Join(dir, "quiz-user.sqlite3")
	missingQR := filepath.Join(dir, "missing-qr.jpg")
	container.Config().Blog.AITipQRPath = missingQR

	svc := service.NewQuizV2Service(&container.Config().Blog, "quiz-test-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	svcs.QuizV2Service = svc

	r := gin.New()
	blog := r.Group("")
	registerBlogQuizV2PageRoutes(blog, container)

	// Missing file => 404.
	rec := quizDo(r, http.MethodGet, "/blog/ai-tip-qr.jpg", "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing QR GET = %d, want 404", rec.Code)
	}

	// Test jpg, png, webp extensions publicly (without passphrase cookie!) on both GET and HEAD.
	cases := []struct {
		file string
		mime string
	}{
		{"tip.jpg", "image/jpeg"},
		{"tip.png", "image/png"},
		{"tip.webp", "image/webp"},
	}
	for _, tc := range cases {
		p := filepath.Join(dir, tc.file)
		if err := os.WriteFile(p, []byte("fake-image-bytes-"+tc.file), 0o644); err != nil {
			t.Fatalf("write %s: %v", tc.file, err)
		}
		container.Config().Blog.AITipQRPath = p

		for _, method := range []string{http.MethodGet, http.MethodHead} {
			resp := quizDo(r, method, "/blog/ai-tip-qr.jpg", "", nil)
			if resp.Code != http.StatusOK {
				t.Fatalf("%s %s = %d, want 200", method, tc.file, resp.Code)
			}
			if cc := resp.Header().Get("Cache-Control"); cc != "public, max-age=86400" {
				t.Fatalf("%s %s Cache-Control = %q, want public, max-age=86400", method, tc.file, cc)
			}
			if ct := resp.Header().Get("Content-Type"); !strings.HasPrefix(ct, tc.mime) {
				t.Fatalf("%s %s Content-Type = %q, want %q", method, tc.file, ct, tc.mime)
			}
			if method == http.MethodGet && resp.Body.String() != "fake-image-bytes-"+tc.file {
				t.Fatalf("GET %s body mismatch: %q", tc.file, resp.Body.String())
			}
		}
	}
}

// TestBlogQuizV2RandomAnalyticsAndAIAdviceOverHTTP exercises the three new API endpoints end to
// end over HTTP: auth gating, random sampling + group adjacency, skip-tomorrow & rating=5 adjust,
// four-chart analytics, 503 when AI is unconfigured, cached 0-token hit, refresh, ExtraBody
// passthrough, and the independent 3/min/IP rate limiter.
func TestBlogQuizV2RandomAnalyticsAndAIAdviceOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	quizAIAdviceLimiter.reset()
	t.Cleanup(func() {
		quizGateLimiter.reset()
		quizAIAdviceLimiter.reset()
	})

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)

	gin.SetMode(gin.TestMode)
	share := new(mocks.MockShareService)
	share.On("GetBlogNav", mock.Anything, mock.Anything).Return(nil, nil)

	svcs := &app.Services{ShareService: share}
	container := app.NewTestApp(svcs)
	enabled := true
	container.Config().Blog.Enabled = &enabled
	container.Config().Blog.QuizPassphrases = []string{quizTestPassphrase}
	container.Config().Blog.QuizBankPath = bankPath
	container.Config().Blog.QuizUserDBPath = filepath.Join(t.TempDir(), "quiz-user.sqlite3")

	svc := service.NewQuizV2Service(&container.Config().Blog, "quiz-test-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	svcs.QuizV2Service = svc

	r := gin.New()
	registerBlogQuizV2APIRoutes(r, container)

	// Unauthenticated calls must all be 401.
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/blog/quiz/random"},
		{http.MethodGet, "/api/blog/quiz/plans/missing/analytics"},
		{http.MethodPost, "/api/blog/quiz/plans/missing/ai-advice"},
	} {
		rec := quizDo(r, tc.method, tc.path, "{}", nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("unauth %s %s = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}

	// Authenticate.
	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth",
		`{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d: %s", authRec.Code, authRec.Body.String())
	}
	cookie := quizSessionCookie(t, authRec)

	// POST /api/blog/quiz/random with default payload.
	randRec := quizDo(r, http.MethodPost, "/api/blog/quiz/random", `{}`, cookie)
	if randRec.Code != http.StatusOK {
		t.Fatalf("random = %d: %s", randRec.Code, randRec.Body.String())
	}
	var randResp dto.QuizRandomResp
	if err := json.Unmarshal(randRec.Body.Bytes(), &randResp); err != nil {
		t.Fatalf("decode random resp: %v", err)
	}
	if randResp.TotalInScope != 4 || randResp.Count != 4 || len(randResp.Questions) != 4 {
		t.Fatalf("random resp = %+v, want 4/4/4", randResp)
	}
	pos := map[string]int{}
	for i, q := range randResp.Questions {
		pos[q.QID] = i
	}
	if pos["bq2"]-pos["bq1"] != 1 {
		t.Fatalf("group g1 not adjacent in random response: bq1=%d bq2=%d", pos["bq1"], pos["bq2"])
	}

	// Create plan (defaults SkipTomorrowOnFirstRight=true).
	planRec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans",
		`{"name":"全库冲刺","scope":{"banks":["oral"],"subjects":[],"chapters":[]},"dailyNew":2,"dailyReview":5,"setActive":true}`, cookie)
	if planRec.Code != http.StatusOK {
		t.Fatalf("create plan = %d: %s", planRec.Code, planRec.Body.String())
	}
	var plan dto.QuizPlanDTO
	if err := json.Unmarshal(planRec.Body.Bytes(), &plan); err != nil {
		t.Fatalf("decode plan: %v", err)
	}
	if !plan.SkipTomorrowOnFirstRight {
		t.Fatal("new plan must default skipTomorrowOnFirstRight=true")
	}

	// First right answer skips tomorrow. The exact interval belongs to the scheduler — FSRS-5
	// derives it from S0 and the profile's retention target — so this pins the rule rather than
	// the number: the card must land at least two days out and must never say 明天复习.
	//
	// 第一次答对会跳过明天。确切的间隔属于调度器——FSRS-5 由 S0 与档案的目标保持率算出——因此这里
	// 钉的是规则而不是那个数字：卡片必须落在至少两天之后，且绝不能是「明天复习」。
	ansRec := quizDo(r, http.MethodPost, "/api/blog/quiz/answer",
		`{"qid":"bq1","choice":"A","planId":"`+plan.PlanID+`"}`, cookie)
	if ansRec.Code != http.StatusOK {
		t.Fatalf("answer bq1 = %d: %s", ansRec.Code, ansRec.Body.String())
	}
	var ans dto.QuizAnswerResp
	_ = json.Unmarshal(ansRec.Body.Bytes(), &ans)
	if ans.SRS == nil {
		t.Fatalf("first right answer carried no card: %s", ansRec.Body.String())
	}
	if gap := ans.SRS.DueAt - ans.SRS.LastReviewAt; gap < 2*24*3600 {
		t.Fatalf("first right answer scheduled %d seconds out (%q), want at least two days",
			gap, ans.SRS.NextLabel)
	}
	if ans.SRS.NextLabel == "明天复习" {
		t.Fatalf("first right answer still says 明天复习; skipTomorrowOnFirstRight was not applied")
	}

	// rating=5 graduates the card. The wording belongs to the scheduler ("已掌握，不再推送" in the
	// v1 rollback, "已毕业，约 10 年后复习" under FSRS-5), so this pins the graduation itself.
	//
	// rating=5 让卡片毕业。措辞属于调度器（v1 回滚是「已掌握，不再推送」，FSRS-5 是
	// 「已毕业，约 10 年后复习」），因此这里钉的是「已毕业」这件事本身。
	adjRec := quizDo(r, http.MethodPost, "/api/blog/quiz/srs/adjust",
		`{"qid":"bq2","rating":5}`, cookie)
	if adjRec.Code != http.StatusOK {
		t.Fatalf("adjust rating=5 = %d: %s", adjRec.Code, adjRec.Body.String())
	}
	var card dto.QuizSRSCardDTO
	_ = json.Unmarshal(adjRec.Body.Bytes(), &card)
	if card.State != 4 && !strings.Contains(card.NextLabel, "已掌握") && !strings.Contains(card.NextLabel, "已毕业") {
		t.Fatalf("adjust rating=5 label = %q (state %d), want a graduated card", card.NextLabel, card.State)
	}

	// Analytics before AI is configured => aiEnabled=false, ai-advice => 503.
	anRec := quizDo(r, http.MethodGet, "/api/blog/quiz/plans/"+plan.PlanID+"/analytics", "", cookie)
	if anRec.Code != http.StatusOK {
		t.Fatalf("analytics = %d: %s", anRec.Code, anRec.Body.String())
	}
	var an dto.QuizPlanAnalyticsDTO
	if err := json.Unmarshal(anRec.Body.Bytes(), &an); err != nil {
		t.Fatalf("decode analytics: %v", err)
	}
	if an.AIEnabled {
		t.Fatal("aiEnabled should be false when no AI route is configured")
	}
	if an.Mastery.Total != 4 || len(an.Trend14d) != 14 || len(an.Forecast7d) != 7 {
		t.Fatalf("analytics shape invalid: mastery=%+v trend=%d forecast=%d", an.Mastery, len(an.Trend14d), len(an.Forecast7d))
	}

	unconfRec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans/"+plan.PlanID+"/ai-advice", `{}`, cookie)
	if unconfRec.Code != http.StatusServiceUnavailable || !strings.Contains(unconfRec.Body.String(), "AI 线路尚未配置") {
		t.Fatalf("unconfigured ai-advice = %d %s, want 503 AI 线路尚未配置", unconfRec.Code, unconfRec.Body.String())
	}

	// Reset limiter and wire a mock AI upstream checking ExtraBody reasoning_effort=medium.
	quizAIAdviceLimiter.reset()
	var upstreamCalls int32
	var gotEffort string
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		atomic.AddInt32(&upstreamCalls, 1)
		raw, _ := io.ReadAll(req.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		if v, ok := body["reasoning_effort"].(string); ok {
			gotEffort = v
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"1. 保持当前节奏，优先巩固错题。\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer mockAI.Close()

	aiOn := true
	container.Config().AI = config.AISettings{
		Enabled: &aiOn,
		Routes: []config.AIRouteSetting{
			{
				Name:      "deepseek-mock",
				BaseURL:   mockAI.URL,
				APIKey:    "sk-test",
				Model:     "deepseek-chat",
				ExtraBody: map[string]any{"reasoning_effort": "medium"},
			},
		},
	}

	// Analytics now reports aiEnabled=true.
	anRec2 := quizDo(r, http.MethodGet, "/api/blog/quiz/plans/"+plan.PlanID+"/analytics", "", cookie)
	var an2 dto.QuizPlanAnalyticsDTO
	_ = json.Unmarshal(anRec2.Body.Bytes(), &an2)
	if !an2.AIEnabled {
		t.Fatal("aiEnabled should be true after configuring AI route")
	}

	// 1st call: generates fresh advice (cached=false, calls=1).
	adv1Rec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans/"+plan.PlanID+"/ai-advice", `{}`, cookie)
	if adv1Rec.Code != http.StatusOK {
		t.Fatalf("ai-advice 1 = %d: %s", adv1Rec.Code, adv1Rec.Body.String())
	}
	var adv1 dto.QuizPlanAIAdviceResp
	_ = json.Unmarshal(adv1Rec.Body.Bytes(), &adv1)
	if adv1.Cached || adv1.Model != "deepseek-chat" || !strings.Contains(adv1.Advice, "保持当前节奏") {
		t.Fatalf("adv1 = %+v", adv1)
	}
	if gotEffort != "medium" || atomic.LoadInt32(&upstreamCalls) != 1 {
		t.Fatalf("upstream effort=%q calls=%d, want medium/1", gotEffort, upstreamCalls)
	}

	// 2nd call without refresh: returns today's cache (cached=true, 0 upstream calls).
	adv2Rec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans/"+plan.PlanID+"/ai-advice", `{"refresh":false}`, cookie)
	if adv2Rec.Code != http.StatusOK {
		t.Fatalf("ai-advice 2 = %d: %s", adv2Rec.Code, adv2Rec.Body.String())
	}
	var adv2 dto.QuizPlanAIAdviceResp
	_ = json.Unmarshal(adv2Rec.Body.Bytes(), &adv2)
	if !adv2.Cached || adv2.Advice != adv1.Advice || atomic.LoadInt32(&upstreamCalls) != 1 {
		t.Fatalf("adv2 should hit cache without calling upstream: %+v calls=%d", adv2, upstreamCalls)
	}

	// 3rd call with refresh=true: bypasses cache and hits upstream again (calls=2).
	adv3Rec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans/"+plan.PlanID+"/ai-advice", `{"refresh":true}`, cookie)
	if adv3Rec.Code != http.StatusOK {
		t.Fatalf("ai-advice 3 = %d: %s", adv3Rec.Code, adv3Rec.Body.String())
	}
	var adv3 dto.QuizPlanAIAdviceResp
	_ = json.Unmarshal(adv3Rec.Body.Bytes(), &adv3)
	if adv3.Cached || atomic.LoadInt32(&upstreamCalls) != 2 {
		t.Fatalf("adv3 should regenerate: %+v calls=%d", adv3, upstreamCalls)
	}

	// 4th call within 1 minute hits independent 3/min/IP rate limit => 429.
	adv4Rec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans/"+plan.PlanID+"/ai-advice", `{}`, cookie)
	if adv4Rec.Code != http.StatusTooManyRequests {
		t.Fatalf("4th ai-advice = %d, want 429: %s", adv4Rec.Code, adv4Rec.Body.String())
	}

	// Analytics now returns the cached advice too.
	anRec3 := quizDo(r, http.MethodGet, "/api/blog/quiz/plans/"+plan.PlanID+"/analytics", "", cookie)
	var an3 dto.QuizPlanAnalyticsDTO
	_ = json.Unmarshal(anRec3.Body.Bytes(), &an3)
	if an3.CachedAdvice == "" || an3.AdviceDayYmd == "" {
		t.Fatalf("analytics missing cachedAdvice after generation: %+v", an3)
	}
}

// TestBlogQuizV2AIExplainAndLeaderboardOverHTTP exercises the two new read endpoints and the
// cached generation path over HTTP: the gate, a cache miss that returns no content, a shared hit
// that costs no rate budget, the 503 when no AI route is configured, and a leaderboard whose Me
// row survives an empty board.
//
// TestBlogQuizV2AIExplainAndLeaderboardOverHTTP 通过 HTTP 覆盖两个新的读接口与缓存生成路径：
// 门禁、不返回正文的未命中、不消耗限流预算的共享命中、未配置 AI 线路时的 503，
// 以及空榜单下仍然保留 Me 的排行榜。
func TestBlogQuizV2AIExplainAndLeaderboardOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	quizAIAdviceLimiter.reset()
	quizQuestionAILimiter.reset()
	t.Cleanup(func() {
		quizGateLimiter.reset()
		quizAIAdviceLimiter.reset()
		quizQuestionAILimiter.reset()
	})

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)

	gin.SetMode(gin.TestMode)
	share := new(mocks.MockShareService)
	share.On("GetBlogNav", mock.Anything, mock.Anything).Return(nil, nil)

	svcs := &app.Services{ShareService: share}
	container := app.NewTestApp(svcs)
	enabled := true
	container.Config().Blog.Enabled = &enabled
	container.Config().Blog.QuizPassphrases = []string{quizTestPassphrase, "second-pass"}
	container.Config().Blog.QuizBankPath = bankPath
	container.Config().Blog.QuizUserDBPath = filepath.Join(t.TempDir(), "quiz-user.sqlite3")

	svc := service.NewQuizV2Service(&container.Config().Blog, "quiz-test-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	svcs.QuizV2Service = svc

	r := gin.New()
	registerBlogQuizV2APIRoutes(r, container)

	// Every new endpoint is behind the gate.
	// 每个新接口都在门禁之后。
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/blog/quiz/questions/ai-explain?qid=bq1"},
		{http.MethodPost, "/api/blog/quiz/questions/ai-explain"},
		{http.MethodGet, "/api/blog/quiz/leaderboard"},
	} {
		if rec := quizDo(r, tc.method, tc.path, "{}", nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("unauth %s %s = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}

	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth",
		`{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d: %s", authRec.Code, authRec.Body.String())
	}
	cookie := quizSessionCookie(t, authRec)

	// Miss: 200 with cached=false and no content field.
	// 未命中：200、cached=false，且没有 content 字段。
	miss := quizDo(r, http.MethodGet, "/api/blog/quiz/questions/ai-explain?qid=bq1", "", cookie)
	if miss.Code != http.StatusOK {
		t.Fatalf("ai-explain miss = %d: %s", miss.Code, miss.Body.String())
	}
	var missBody map[string]any
	if err := json.Unmarshal(miss.Body.Bytes(), &missBody); err != nil {
		t.Fatalf("decode miss: %v", err)
	}
	if missBody["cached"] != false || missBody["qid"] != "bq1" {
		t.Fatalf("miss body = %v", missBody)
	}
	if _, has := missBody["content"]; has {
		t.Fatalf("miss must not carry content: %v", missBody)
	}

	// Seed the shared cache directly: this app has no AI route, which is exactly the state a
	// reader of another profile's explanation should still be served from.
	// 直接写入共享缓存：这个应用没有 AI 线路，而这正是「仍应读到别人生成的讲解」的状态。
	if _, err := svc.SaveQuestionAIExplain(context.Background(), "bq1",
		"### 一、答案归因\n共享讲解正文", true, "deepseek-chat", "seed"); err != nil {
		t.Fatalf("seed explanation: %v", err)
	}

	hit := quizDo(r, http.MethodGet, "/api/blog/quiz/questions/ai-explain?qid=bq1", "", cookie)
	if hit.Code != http.StatusOK {
		t.Fatalf("ai-explain hit = %d: %s", hit.Code, hit.Body.String())
	}
	var hitResp dto.QuizQuestionAIExplainResp
	if err := json.Unmarshal(hit.Body.Bytes(), &hitResp); err != nil {
		t.Fatalf("decode hit: %v", err)
	}
	if !hitResp.Cached || !hitResp.Verified || hitResp.Content == "" || hitResp.CreatedAt == 0 {
		t.Fatalf("hit response = %+v", hitResp)
	}

	// POST on a cached question answers immediately, without an AI route and without spending
	// the rate budget.
	// 已缓存题目的 POST 立刻回答，既不需要 AI 线路，也不消耗限流预算。
	postHit := quizDo(r, http.MethodPost, "/api/blog/quiz/questions/ai-explain", `{"qid":"bq1"}`, cookie)
	if postHit.Code != http.StatusOK {
		t.Fatalf("ai-explain POST hit = %d: %s", postHit.Code, postHit.Body.String())
	}
	var postResp dto.QuizQuestionAIExplainResp
	if err := json.Unmarshal(postHit.Body.Bytes(), &postResp); err != nil {
		t.Fatalf("decode POST hit: %v", err)
	}
	if !postResp.Cached || postResp.Content != hitResp.Content {
		t.Fatalf("POST hit = %+v, want the cached text", postResp)
	}

	// A cold POST with no AI route configured is a 503, not a model call.
	// 未配置 AI 线路的冷 POST 是 503，而不是模型调用。
	cold := quizDo(r, http.MethodPost, "/api/blog/quiz/questions/ai-explain", `{"qid":"bq2"}`, cookie)
	if cold.Code != http.StatusServiceUnavailable {
		t.Fatalf("cold POST = %d, want 503: %s", cold.Code, cold.Body.String())
	}

	// Empty board: no items, but Me is present with the masked passphrase.
	// 空榜单：没有条目，但 Me 存在并带着脱敏口令。
	boardRec := quizDo(r, http.MethodGet, "/api/blog/quiz/leaderboard?range=bogus&sort=bogus", "", cookie)
	if boardRec.Code != http.StatusOK {
		t.Fatalf("leaderboard = %d: %s", boardRec.Code, boardRec.Body.String())
	}
	var board dto.QuizLeaderboardResp
	if err := json.Unmarshal(boardRec.Body.Bytes(), &board); err != nil {
		t.Fatalf("decode leaderboard: %v", err)
	}
	if board.Range != "all" || board.Sort != "done" || board.MinAccuracyDone != 20 {
		t.Fatalf("leaderboard meta = %+v", board)
	}
	if len(board.Items) != 0 || board.TotalActive != 0 {
		t.Fatalf("empty board = %+v", board)
	}
	if board.Me == nil || !board.Me.IsMe || board.Me.Rank != 0 || board.Me.Slot != 1 {
		t.Fatalf("empty board Me = %+v", board.Me)
	}
	if strings.Contains(board.Me.MaskedKey, quizTestPassphrase) {
		t.Fatalf("leaderboard leaked the passphrase: %q", board.Me.MaskedKey)
	}

	// One correct answer puts this profile on the board.
	// 一次正确作答把本档案送上榜单。
	answerRec := quizDo(r, http.MethodPost, "/api/blog/quiz/answer", `{"qid":"bq1","choice":"A"}`, cookie)
	if answerRec.Code != http.StatusOK {
		t.Fatalf("answer = %d: %s", answerRec.Code, answerRec.Body.String())
	}
	boardRec = quizDo(r, http.MethodGet, "/api/blog/quiz/leaderboard?range=all&sort=accuracy", "", cookie)
	var ranked dto.QuizLeaderboardResp
	if err := json.Unmarshal(boardRec.Body.Bytes(), &ranked); err != nil {
		t.Fatalf("decode ranked leaderboard: %v", err)
	}
	if len(ranked.Items) != 1 || ranked.TotalActive != 1 {
		t.Fatalf("ranked board = %+v", ranked)
	}
	got := ranked.Items[0]
	if !got.IsMe || got.DoneCount != 1 || got.CorrectCount != 1 || got.Accuracy != 1 {
		t.Fatalf("ranked item = %+v", got)
	}
	if got.Qualified || got.Rank != 0 {
		t.Fatalf("one answer must not qualify for accuracy ranking: %+v", got)
	}
	if ranked.Me == nil || !ranked.Me.IsMe || ranked.Me.DoneCount != 1 {
		t.Fatalf("ranked Me = %+v", ranked.Me)
	}
}

// TestBlogQuizV2StreamExplainResetSRSAndLeaderboardFields exercises the new HTTP contracts:
// - DELETE /api/blog/quiz/plans/:id?reset_srs=1 clears SRS cards in scope while keeping user state
// - POST /api/blog/quiz/answer supports action & isFlashback
// - GET /api/blog/quiz/leaderboard includes totalAttempts and todayPlan* fields
// - POST /api/blog/quiz/questions/ai-explain?stream=1 streams SSE events and caches for subsequent hits
func TestBlogQuizV2StreamExplainResetSRSAndLeaderboardFields(t *testing.T) {
	quizGateLimiter.reset()
	quizAIAdviceLimiter.reset()
	quizQuestionAILimiter.reset()
	t.Cleanup(func() {
		quizGateLimiter.reset()
		quizAIAdviceLimiter.reset()
		quizQuestionAILimiter.reset()
	})

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)

	gin.SetMode(gin.TestMode)
	share := new(mocks.MockShareService)
	share.On("GetBlogNav", mock.Anything, mock.Anything).Return(nil, nil)

	svcs := &app.Services{ShareService: share}
	container := app.NewTestApp(svcs)
	enabled := true
	container.Config().Blog.Enabled = &enabled
	container.Config().Blog.QuizPassphrases = []string{quizTestPassphrase}
	container.Config().Blog.QuizBankPath = bankPath
	container.Config().Blog.QuizUserDBPath = filepath.Join(t.TempDir(), "quiz-user.sqlite3")

	var upstreamCalls int32
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		n := atomic.AddInt32(&upstreamCalls, 1)
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"分析中\"}}]}\n\n")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"初稿\"}}]}\n\n")
		} else {
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"自验证中\"}}]}\n\n")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"<audit>A</audit><final>流式自验证讲解正文</final>\"}}]}\n\n")
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer mockAI.Close()

	aiOn := true
	container.Config().AI = config.AISettings{
		Enabled: &aiOn,
		Routes: []config.AIRouteSetting{
			{Name: "stream-mock", BaseURL: mockAI.URL, APIKey: "sk-test", Model: "deepseek-chat"},
		},
	}

	svc := service.NewQuizV2Service(&container.Config().Blog, "quiz-test-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	svcs.QuizV2Service = svc

	r := gin.New()
	registerBlogQuizV2APIRoutes(r, container)

	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth",
		`{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d", authRec.Code)
	}
	cookie := quizSessionCookie(t, authRec)

	// 1. Create active plan, answer with action=dont_know, flashback, and check leaderboard fields.
	planRec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans",
		`{"name":"全库","scope":{"banks":["oral"]},"dailyNew":2,"dailyReview":2,"setActive":true}`, cookie)
	if planRec.Code != http.StatusOK {
		t.Fatalf("create plan = %d: %s", planRec.Code, planRec.Body.String())
	}
	var plan dto.QuizPlanDTO
	_ = json.Unmarshal(planRec.Body.Bytes(), &plan)

	dkRec := quizDo(r, http.MethodPost, "/api/blog/quiz/answer",
		`{"qid":"bq1","choice":"A","action":"dont_know","planId":"`+plan.PlanID+`"}`, cookie)
	if dkRec.Code != http.StatusOK {
		t.Fatalf("dont_know answer = %d: %s", dkRec.Code, dkRec.Body.String())
	}
	var dkResp dto.QuizAnswerResp
	_ = json.Unmarshal(dkRec.Body.Bytes(), &dkResp)
	if dkResp.Correct || dkResp.UserState.DontKnowCount != 1 {
		t.Fatalf("dont_know resp = %+v", dkResp)
	}

	fbRec := quizDo(r, http.MethodPost, "/api/blog/quiz/answer",
		`{"qid":"bq1","choice":"A","isFlashback":true,"planId":"`+plan.PlanID+`"}`, cookie)
	if fbRec.Code != http.StatusOK {
		t.Fatalf("flashback answer = %d: %s", fbRec.Code, fbRec.Body.String())
	}
	var fbResp dto.QuizAnswerResp
	_ = json.Unmarshal(fbRec.Body.Bytes(), &fbResp)
	if !fbResp.Correct || fbResp.UserState.AttemptCount != 1 || fbResp.UserState.StreakCorrect != 0 {
		t.Fatalf("flashback resp = %+v", fbResp)
	}

	lbRec := quizDo(r, http.MethodGet, "/api/blog/quiz/leaderboard?range=all&sort=done", "", cookie)
	if lbRec.Code != http.StatusOK {
		t.Fatalf("leaderboard = %d: %s", lbRec.Code, lbRec.Body.String())
	}
	var lb dto.QuizLeaderboardResp
	_ = json.Unmarshal(lbRec.Body.Bytes(), &lb)
	if lb.Me == nil || !lb.Me.HasActivePlan || lb.Me.TotalAttempts != 1 || lb.Me.TodayPlanDone != 1 || lb.Me.TodayPlanTarget != 2 {
		t.Fatalf("leaderboard Me = %+v", lb.Me)
	}

	// 2. DeletePlan with reset_srs=1 clears SRS card while keeping user state.
	delRec := quizDo(r, http.MethodDelete, "/api/blog/quiz/plans/"+plan.PlanID+"?reset_srs=1", "", cookie)
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete reset_srs=1 = %d: %s", delRec.Code, delRec.Body.String())
	}

	// 3. SSE streaming AI explain (?stream=1) + cached SSE hit.
	sseRec := quizDo(r, http.MethodPost, "/api/blog/quiz/questions/ai-explain?stream=1", `{"qid":"bq1"}`, cookie)
	if sseRec.Code != http.StatusOK {
		t.Fatalf("sse ai-explain = %d: %s", sseRec.Code, sseRec.Body.String())
	}
	if ct := sseRec.Header().Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("sse Content-Type = %q", ct)
	}
	if cc := sseRec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("sse Cache-Control = %q", cc)
	}
	if xab := sseRec.Header().Get("X-Accel-Buffering"); xab != "no" {
		t.Fatalf("sse X-Accel-Buffering = %q", xab)
	}
	sseBody := sseRec.Body.String()
	for _, want := range []string{`"type":"stage"`, `"type":"thinking"`, `"type":"delta"`, `"type":"done"`, "流式自验证讲解正文"} {
		if !strings.Contains(sseBody, want) {
			t.Fatalf("sse body missing %s:\n%s", want, sseBody)
		}
	}
	if strings.Contains(sseBody, "<audit>") || strings.Contains(sseBody, "</final>") {
		t.Fatalf("sse body leaked XML tag:\n%s", sseBody)
	}

	// Subsequent SSE request hits cache immediately without calling upstream again.
	hitRec := quizDo(r, http.MethodPost, "/api/blog/quiz/questions/ai-explain?stream=1", `{"qid":"bq1"}`, cookie)
	if hitRec.Code != http.StatusOK {
		t.Fatalf("sse cache hit = %d", hitRec.Code)
	}
	if atomic.LoadInt32(&upstreamCalls) != 2 {
		t.Fatalf("cache hit should not call upstream again: calls=%d", upstreamCalls)
	}
	if !strings.Contains(hitRec.Body.String(), `"cached":true`) || !strings.Contains(hitRec.Body.String(), `"type":"done"`) {
		t.Fatalf("sse cache hit body = %s", hitRec.Body.String())
	}
}

// ── SRS detail, overflow deferral and the load forecast ─────────────────────────────────────

// quizTestDueAt reads one card's due date straight from the user database.
//
// The only way to observe "GET /plans did not move this card" is to look at the row itself: a
// handler that silently rewrote due_at would still answer 200 with a plausible plan body.
//
// quizTestDueAt 直接从用户库里读一张卡片的到期时间。
//
// 「GET /plans 没有动这张卡」唯一可观察的方式就是看那一行本身：一个悄悄改写 due_at 的处理器
// 依然会带着一份看起来合理的计划体回答 200。
func quizTestDueAt(t *testing.T, userPath, qid string) int64 {
	t.Helper()
	db, err := sql.Open(gosqlite.DriverName, quizTestDSN(userPath))
	if err != nil {
		t.Fatalf("open user db: %v", err)
	}
	defer func() { _ = db.Close() }()
	var due int64
	if err := db.QueryRow(`SELECT due_at FROM quiz_srs_cards WHERE qid = ?`, qid).Scan(&due); err != nil {
		t.Fatalf("read due_at for %s: %v", qid, err)
	}
	return due
}

// TestBlogQuizV2SRSDetailDeferAndForecastOverHTTP pins the three routes this round added and the
// two answer fields that make them meaningful.
//
// What is asserted, and why each one is a real defect if it regresses:
//
//  1. GET /srs/:qid answers with a card and the history behind it. Without the history the next
//     date is unexplainable, and the reader cannot tell a scheduling bug from their own answer.
//  2. POST /plans/:id/defer accepts an EMPTY body. The home screen's button sends nothing at all,
//     so a 400 here would make the deferral button dead on the one screen that needs it.
//  3. GET /plans/:id/forecast clamps ?days= into 1..30 and defaults to 14.
//  4. GET /plans does not silently rewrite due_at. A list endpoint that "tidies" the schedule is
//     the failure mode this whole round exists to prevent.
//  5. /answer accepts elapsedMs and flashbackSeq, and /srs/adjust accepts the semantic action.
//
// TestBlogQuizV2SRSDetailDeferAndForecastOverHTTP 钉住这一轮新增的三条路由，以及让它们有意义的
// 两个作答字段。
//
// 每一条断言都对应一个真实的缺陷：
//
//  1. GET /srs/:qid 回答一张卡片及其背后的历史。没有历史，下次日期就无法解释，读者也分不清
//     那是调度出错还是自己答成这样。
//  2. POST /plans/:id/defer 接受**空请求体**。首页那个按钮什么都不发，因此这里一旦 400，
//     顺延按钮就会在唯一需要它的那一屏上失效。
//  3. GET /plans/:id/forecast 把 ?days= 夹进 1..30，默认 14。
//  4. GET /plans 不会悄悄改写 due_at。一个「顺手整理调度」的列表端点，正是这一轮要防的事故。
//  5. /answer 接受 elapsedMs 与 flashbackSeq，/srs/adjust 接受语义化的 action。
func TestBlogQuizV2SRSDetailDeferAndForecastOverHTTP(t *testing.T) {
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

	// Every one of these routes is private: without the cookie they must all answer 401 rather
	// than leaking a card or a schedule to an anonymous caller.
	//
	// 这些路由全部是私有的：没有 Cookie 时它们必须一律回答 401，而不是把卡片或调度泄露给匿名调用者。
	for _, probe := range []struct{ method, path string }{
		{http.MethodGet, "/api/blog/quiz/srs/bq1"},
		{http.MethodGet, "/api/blog/quiz/plans/whatever/forecast"},
		{http.MethodPost, "/api/blog/quiz/plans/whatever/defer"},
	} {
		anon := quizDo(r, probe.method, probe.path, "", nil)
		if anon.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without a cookie = %d, want 401", probe.method, probe.path, anon.Code)
		}
	}

	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/plans",
		`{"name":"记忆详情计划","scope":{"banks":[],"subjects":[],"chapters":[]},`+
			`"dailyNew":4,"dailyReview":1,"setActive":true}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("create plan = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var plan dto.QuizPlanDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatalf("decode plan: %v", err)
	}
	if plan.PlanID == "" {
		t.Fatalf("plan has no id: %s", rec.Body.String())
	}

	// One scheduled review, carrying the two fields the workbench now sends.
	// 一次计划内复习，带上工作台现在会发的两个字段。
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/answer",
		`{"qid":"bq1","choice":"A","planId":"`+plan.PlanID+`","isSrs":true,`+
			`"elapsedMs":2600,"flashbackSeq":0}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("answer = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var ans dto.QuizAnswerResp
	if err := json.Unmarshal(rec.Body.Bytes(), &ans); err != nil {
		t.Fatalf("decode answer: %v", err)
	}
	if !ans.Correct || ans.SRS == nil {
		t.Fatalf("answer = %+v, want a correct verdict with a card", ans)
	}
	if ans.NeedsRating || ans.FlashbackRejected {
		t.Fatalf("answer = %+v, want neither needsRating nor flashbackRejected on a plain answer", ans)
	}

	// 1. The card plus its history.
	rec = quizDo(r, http.MethodGet, "/api/blog/quiz/srs/bq1", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("srs detail = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var detail dto.QuizSRSDetailDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode srs detail: %v", err)
	}
	if detail.Card == nil || detail.Card.QID != "bq1" {
		t.Fatalf("srs detail card = %+v, want bq1", detail.Card)
	}
	if detail.CurrentR <= 0 || detail.CurrentR > 1 {
		t.Errorf("currentR = %v, want a retrievability in (0,1]", detail.CurrentR)
	}
	if len(detail.Logs) == 0 {
		t.Errorf("srs detail carries no review log; the history is what makes the next date explainable")
	}

	// 2. The deferral, with an empty body — the home screen's button sends nothing.
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/plans/"+plan.PlanID+"/defer", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("defer with an empty body = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var deferred dto.QuizPlanDeferResp
	if err := json.Unmarshal(rec.Body.Bytes(), &deferred); err != nil {
		t.Fatalf("decode defer: %v", err)
	}
	if deferred.PlanID != plan.PlanID {
		t.Fatalf("defer planId = %q, want %q", deferred.PlanID, plan.PlanID)
	}
	if deferred.DeferredCount < 0 {
		t.Fatalf("defer deferredCount = %d, want >= 0", deferred.DeferredCount)
	}

	// An explicit keep is honoured, and a malformed body is still a 400.
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/plans/"+plan.PlanID+"/defer", `{"keep":0}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("defer with keep=0 = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/plans/"+plan.PlanID+"/defer", `{"keep":`, cookie)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("defer with a truncated body = %d, want 400: %s", rec.Code, rec.Body.String())
	}

	// 3. The forecast, its default and its clamp.
	rec = quizDo(r, http.MethodGet, "/api/blog/quiz/plans/"+plan.PlanID+"/forecast", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("forecast = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var forecast dto.QuizPlanForecastResp
	if err := json.Unmarshal(rec.Body.Bytes(), &forecast); err != nil {
		t.Fatalf("decode forecast: %v", err)
	}
	if forecast.Days != quizForecastDefaultDays {
		t.Fatalf("forecast days = %d, want the %d-day default", forecast.Days, quizForecastDefaultDays)
	}
	if forecast.PlanID != plan.PlanID {
		t.Fatalf("forecast planId = %q, want %q", forecast.PlanID, plan.PlanID)
	}
	rec = quizDo(r, http.MethodGet, "/api/blog/quiz/plans/"+plan.PlanID+"/forecast?days=99", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("forecast days=99 = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	forecast = dto.QuizPlanForecastResp{}
	if err := json.Unmarshal(rec.Body.Bytes(), &forecast); err != nil {
		t.Fatalf("decode clamped forecast: %v", err)
	}
	if forecast.Days != quizForecastMaxDays {
		t.Fatalf("forecast days=99 = %d, want the %d-day cap", forecast.Days, quizForecastMaxDays)
	}

	// 4. Listing the plans must not move a single card.
	// 4. 列出计划不该移动任何一张卡片。
	before := quizTestDueAt(t, userPath, "bq1")
	rec = quizDo(r, http.MethodGet, "/api/blog/quiz/plans", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("list plans = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if after := quizTestDueAt(t, userPath, "bq1"); after != before {
		t.Fatalf("GET /plans moved due_at from %d to %d; listing a plan must never reschedule", before, after)
	}

	// 5. The semantic adjust the three SRS keys send.
	// 5. 三个 SRS 键发出的语义化调整。
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/srs/adjust",
		`{"qid":"bq1","planId":"`+plan.PlanID+`","action":"guess","rating":2}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("srs adjust action=guess = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var card dto.QuizSRSCardDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &card); err != nil {
		t.Fatalf("decode adjusted card: %v", err)
	}
	if card.QID != "bq1" {
		t.Fatalf("adjusted card qid = %q, want bq1", card.QID)
	}
}

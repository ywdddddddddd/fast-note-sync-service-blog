package routers

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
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
	quizAIExplainLimiter.reset()
	quizQuestionAILimiter.reset()
	t.Cleanup(func() {
		quizGateLimiter.reset()
		quizAIAdviceLimiter.reset()
		quizAIExplainLimiter.reset()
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
	quizAIExplainLimiter.reset()
	quizQuestionAILimiter.reset()
	t.Cleanup(func() {
		quizGateLimiter.reset()
		quizAIAdviceLimiter.reset()
		quizAIExplainLimiter.reset()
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

// TestBlogQuizV2ForecastQuotaAndDiagnosisOverHTTP pins the four routes this round added and the
// widened forecast horizon.
//
// What is asserted, and why each one is a real defect if it regresses:
//
//  1. GET /plans/:id/forecast?days=60 answers with a 60-day horizon, three branches and the
//     observation flag. The clamp used to stop at 30, which made a quarter-long preview impossible.
//  2. A missing ?days= is decided by the service (60 days without a deadline), not by the router.
//  3. POST /plans/:id/quota/apply refuses more than 30% of daily_new and accepts exactly 30%,
//     storing the previous pair so the undo can be exact.
//  4. POST /plans/:id/quota/undo is idempotent: the second press succeeds and changes nothing.
//  5. POST /questions/ai-diagnosis is private, refuses an attempt that does not exist, refuses a
//     clean answer, and answers a wrong one — over JSON and over SSE.
//
// TestBlogQuizV2ForecastQuotaAndDiagnosisOverHTTP 钉住这一轮新增的四条路由与放宽后的预测窗口。
//
// 每一条断言都对应一个真实的缺陷：
//
//  1. GET /plans/:id/forecast?days=60 回答 60 天窗口、三条分支与观察期标志。夹取过去停在 30，
//     使一个季度长的预览根本不可能。
//  2. 缺失的 ?days= 由服务层决定（无截止日时 60 天），而不是由路由决定。
//  3. POST /plans/:id/quota/apply 拒绝超过 daily_new 30% 的调整、接受恰好 30%，并存下旧的配额对，
//     使撤销可以精确。
//  4. POST /plans/:id/quota/undo 是幂等的：第二次按下成功且什么都不改。
//  5. POST /questions/ai-diagnosis 是私有的，拒绝不存在的作答、拒绝干净答对，并对答错的作答作答——
//     JSON 与 SSE 两种形态都要。
func TestBlogQuizV2ForecastQuotaAndDiagnosisOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	quizAIExplainLimiter.reset()
	quizQuestionAILimiter.reset()
	t.Cleanup(func() {
		quizGateLimiter.reset()
		quizAIExplainLimiter.reset()
		quizQuestionAILimiter.reset()
	})

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)

	// The container is built here rather than through newQuizTestServer because this test has to
	// configure the AI routes *after* the service exists: the diagnosis endpoint reads its route
	// list from the container on every request.
	//
	// 这里不用 newQuizTestServer，而是在此直接建容器：本测试需要在服务存在之后再配置 AI 线路，
	// 因为诊断端点在每次请求时从容器读取它的路由列表。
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

	// 5. Private by definition: without the gate cookie every new route answers 401.
	// 5. 按定义就是私有的：没有门禁 Cookie 时每条新路由都回答 401。
	for _, probe := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/blog/quiz/plans/whatever/quota/apply", `{"deltaNew":1}`},
		{http.MethodPost, "/api/blog/quiz/plans/whatever/quota/undo", ""},
		{http.MethodPost, "/api/blog/quiz/questions/ai-diagnosis", `{"qid":"bq1"}`},
	} {
		if anon := quizDo(r, probe.method, probe.path, probe.body, nil); anon.Code != http.StatusUnauthorized {
			t.Fatalf("unauth %s %s = %d, want 401", probe.method, probe.path, anon.Code)
		}
	}

	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth",
		`{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d: %s", authRec.Code, authRec.Body.String())
	}
	cookie := quizSessionCookie(t, authRec)

	createRec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans",
		`{"name":"反压计划","scope":{"banks":[],"subjects":[],"chapters":[]},`+
			`"dailyNew":4,"dailyReview":1,"setActive":true}`, cookie)
	if createRec.Code != http.StatusOK {
		t.Fatalf("create plan = %d: %s", createRec.Code, createRec.Body.String())
	}
	var plan dto.QuizPlanDTO
	if err := json.Unmarshal(createRec.Body.Bytes(), &plan); err != nil {
		t.Fatalf("decode plan: %v", err)
	}

	// 1. The 60-day horizon, its branches and the observation flag.
	rec := quizDo(r, http.MethodGet, "/api/blog/quiz/plans/"+plan.PlanID+"/forecast?days=60", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("forecast days=60 = %d: %s", rec.Code, rec.Body.String())
	}
	var forecast dto.QuizPlanForecastResp
	if err := json.Unmarshal(rec.Body.Bytes(), &forecast); err != nil {
		t.Fatalf("decode forecast: %v", err)
	}
	if forecast.Days != 60 || forecast.HorizonDays != 60 || len(forecast.Items) != 60 {
		t.Fatalf("forecast shape = days %d, horizon %d, items %d",
			forecast.Days, forecast.HorizonDays, len(forecast.Items))
	}
	if !forecast.InObservationPeriod || len(forecast.Presets) != 3 {
		t.Fatalf("a fresh profile must be in the observation period with three presets: %+v", forecast)
	}
	if forecast.Branches == nil || len(forecast.Branches.Base) != 60 ||
		len(forecast.Branches.Optimistic) != 60 || len(forecast.Branches.Stress) != 60 {
		t.Fatalf("forecast branches = %+v", forecast.Branches)
	}

	// 2. No ?days= travels as 0 and the service decides.
	rec = quizDo(r, http.MethodGet, "/api/blog/quiz/plans/"+plan.PlanID+"/forecast", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("forecast default = %d: %s", rec.Code, rec.Body.String())
	}
	forecast = dto.QuizPlanForecastResp{}
	if err := json.Unmarshal(rec.Body.Bytes(), &forecast); err != nil {
		t.Fatalf("decode default forecast: %v", err)
	}
	if forecast.Days != quizForecastDefaultDays {
		t.Fatalf("default forecast days = %d, want %d", forecast.Days, quizForecastDefaultDays)
	}

	// The widened clamp: 200 is cut to 90, not to 30.
	rec = quizDo(r, http.MethodGet, "/api/blog/quiz/plans/"+plan.PlanID+"/forecast?days=200", "", cookie)
	forecast = dto.QuizPlanForecastResp{}
	if err := json.Unmarshal(rec.Body.Bytes(), &forecast); err != nil {
		t.Fatalf("decode clamped forecast: %v", err)
	}
	if forecast.Days != quizForecastMaxDays || quizForecastMaxDays != 90 {
		t.Fatalf("clamped forecast days = %d, want %d", forecast.Days, quizForecastMaxDays)
	}

	// 3. The 30% damping ceiling: 4 * 30% = 1, so 2 is refused and 1 is accepted.
	overRec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans/"+plan.PlanID+"/quota/apply",
		`{"deltaNew":2,"deltaReview":3}`, cookie)
	if overRec.Code != http.StatusBadRequest {
		t.Fatalf("over-limit quota = %d, want 400: %s", overRec.Code, overRec.Body.String())
	}
	applyRec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans/"+plan.PlanID+"/quota/apply",
		`{"deltaNew":1,"deltaReview":3,"reason":"测试反压"}`, cookie)
	if applyRec.Code != http.StatusOK {
		t.Fatalf("quota apply = %d: %s", applyRec.Code, applyRec.Body.String())
	}
	var applied dto.QuizQuotaApplyResp
	if err := json.Unmarshal(applyRec.Body.Bytes(), &applied); err != nil {
		t.Fatalf("decode apply: %v", err)
	}
	if applied.Plan.DailyNew != plan.DailyNew-1 || applied.Plan.DailyReview != plan.DailyReview+3 {
		t.Fatalf("applied plan = %+v", applied.Plan)
	}
	if applied.Plan.PrevQuota == nil || applied.Plan.PrevQuota.DailyNew != plan.DailyNew {
		t.Fatalf("apply must store the previous quota: %+v", applied.Plan.PrevQuota)
	}

	// 4. The undo restores the pair, and a second undo is a no-op.
	undoRec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans/"+plan.PlanID+"/quota/undo", "", cookie)
	if undoRec.Code != http.StatusOK {
		t.Fatalf("quota undo = %d: %s", undoRec.Code, undoRec.Body.String())
	}
	var undone dto.QuizQuotaApplyResp
	if err := json.Unmarshal(undoRec.Body.Bytes(), &undone); err != nil {
		t.Fatalf("decode undo: %v", err)
	}
	if !undone.Undone || undone.Plan.DailyNew != plan.DailyNew || undone.Plan.DailyReview != plan.DailyReview {
		t.Fatalf("undo = %+v", undone)
	}
	againRec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans/"+plan.PlanID+"/quota/undo", "", cookie)
	if againRec.Code != http.StatusOK {
		t.Fatalf("second undo = %d: %s", againRec.Code, againRec.Body.String())
	}
	var again dto.QuizQuotaApplyResp
	if err := json.Unmarshal(againRec.Body.Bytes(), &again); err != nil {
		t.Fatalf("decode second undo: %v", err)
	}
	if again.Undone || again.Plan.DailyNew != plan.DailyNew {
		t.Fatalf("second undo must be a no-op: %+v", again)
	}

	// 5. The diagnosis: a wrong answer makes one diagnosable attempt, and without an AI route the
	// call is a 503 — the deployment fact comes before the business check.
	// 5. 诊断：一次答错产生一个可诊断的作答；未配置 AI 线路时调用是 503——部署事实先于业务检查。
	answerRec := quizDo(r, http.MethodPost, "/api/blog/quiz/answer",
		`{"qid":"bq1","choice":"B","elapsedMs":4200}`, cookie)
	if answerRec.Code != http.StatusOK {
		t.Fatalf("answer = %d: %s", answerRec.Code, answerRec.Body.String())
	}
	var answer dto.QuizAnswerResp
	if err := json.Unmarshal(answerRec.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode answer: %v", err)
	}
	if answer.Correct {
		t.Fatalf("bq1's answer is A, so choosing B must be wrong: %+v", answer)
	}
	noRoute := quizDo(r, http.MethodPost, "/api/blog/quiz/questions/ai-diagnosis",
		`{"qid":"bq1"}`, cookie)
	if noRoute.Code != http.StatusServiceUnavailable {
		t.Fatalf("diagnosis without an AI route = %d, want 503: %s", noRoute.Code, noRoute.Body.String())
	}

	// Wire a mock upstream and ask again: JSON first, then the cached SSE variant.
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"### 一、过程事实\n推测混淆点在牙釉质与牙本质之间。"}}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer mockAI.Close()
	aiOn := true
	container.Config().AI = config.AISettings{
		Enabled: &aiOn,
		Routes: []config.AIRouteSetting{
			{Name: "diagnosis-mock", BaseURL: mockAI.URL, APIKey: "sk-test", Model: "deepseek-chat"},
		},
	}

	// A question with no attempt at all is a 400 with an actionable message: the reader has to
	// answer it before there is anything to diagnose.
	// 根本没有作答的题目是 400，并给出可行动的消息：读者必须先作答，才有东西可诊断。
	noAttempt := quizDo(r, http.MethodPost, "/api/blog/quiz/questions/ai-diagnosis",
		`{"qid":"bq4"}`, cookie)
	if noAttempt.Code != http.StatusBadRequest {
		t.Fatalf("diagnosis without an attempt = %d, want 400: %s", noAttempt.Code, noAttempt.Body.String())
	}

	diagRec := quizDo(r, http.MethodPost, "/api/blog/quiz/questions/ai-diagnosis",
		`{"qid":"bq1"}`, cookie)
	if diagRec.Code != http.StatusOK {
		t.Fatalf("diagnosis = %d: %s", diagRec.Code, diagRec.Body.String())
	}
	var diag dto.QuizAIDiagnosisResp
	if err := json.Unmarshal(diagRec.Body.Bytes(), &diag); err != nil {
		t.Fatalf("decode diagnosis: %v", err)
	}
	if diag.Cached || diag.Content == "" || diag.AttemptID == "" || diag.CreatedAt == 0 {
		t.Fatalf("diagnosis = %+v", diag)
	}

	// The SSE variant of the same attempt is a cache hit: one done frame, no second model call.
	streamRec := quizDo(r, http.MethodPost, "/api/blog/quiz/questions/ai-diagnosis?stream=1",
		`{"qid":"bq1"}`, cookie)
	if streamRec.Code != http.StatusOK {
		t.Fatalf("stream diagnosis = %d: %s", streamRec.Code, streamRec.Body.String())
	}
	if ct := streamRec.Header().Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("stream diagnosis content type = %q", ct)
	}
	if body := streamRec.Body.String(); !strings.Contains(body, "data: ") || !strings.Contains(body, "\"done\"") {
		t.Fatalf("stream diagnosis body = %q", body)
	}

	// A clean answer on the same question is refused: there is no mistake to diagnose.
	// The AI budget is three requests a minute and the probes above already spent it, so it is reset
	// here rather than pretending the endpoint has no limiter.
	//
	// 同一道题上的干净答对被拒绝：没有错误可诊断。AI 预算为每分钟三次，上面的探针已经用完，
	// 因此这里重置它，而不是假装端点没有限流。
	quizQuestionAILimiter.reset()
	cleanRec := quizDo(r, http.MethodPost, "/api/blog/quiz/answer",
		`{"qid":"bq2","choice":"B","elapsedMs":4200}`, cookie)
	if cleanRec.Code != http.StatusOK {
		t.Fatalf("clean answer = %d: %s", cleanRec.Code, cleanRec.Body.String())
	}
	refused := quizDo(r, http.MethodPost, "/api/blog/quiz/questions/ai-diagnosis",
		`{"qid":"bq2"}`, cookie)
	if refused.Code != http.StatusBadRequest {
		t.Fatalf("diagnosis of a clean answer = %d, want 400: %s", refused.Code, refused.Body.String())
	}
}

// TestBlogQuizV2RelatedNotesAndPrefsOverHTTP 覆盖：
//  1. Bootstrap 默认下发 relatedNotesEnabled=false，开启 quiz-related-notes 后为 true；
//  2. GET /api/blog/quiz/questions/:qid/related-notes 受门禁保护，关闭时返回 200 {qid, enabled:false, items:[]}，不存在题目返回 404；
//  3. PUT /api/blog/quiz/prefs 读写 autoNextDelayMs（含合法值、0 保留、越界 clamp）与 autoExpandExplain（false 持久与缺省 nil 兼容）。
func TestBlogQuizV2RelatedNotesAndPrefsOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)

	r, _, _ := newQuizTestServer(t, []string{quizTestPassphrase}, bankPath)

	// 1. 门禁保护：未登录返回 401。
	if rec := quizDo(r, http.MethodGet, "/api/blog/quiz/questions/bq1/related-notes", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth related-notes = %d, want 401", rec.Code)
	}
	if rec := quizDo(r, http.MethodPut, "/api/blog/quiz/prefs", `{"autoNextDelayMs":800}`, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth PUT /prefs = %d, want 401", rec.Code)
	}

	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d: %s", authRec.Code, authRec.Body.String())
	}
	cookie := quizSessionCookie(t, authRec)

	// 2. Bootstrap 默认 RelatedNotesEnabled=false。
	bootRec := quizDo(r, http.MethodGet, "/api/blog/quiz/bootstrap", "", cookie)
	if bootRec.Code != http.StatusOK {
		t.Fatalf("bootstrap = %d: %s", bootRec.Code, bootRec.Body.String())
	}
	var boot dto.QuizBootstrapDTO
	if err := json.Unmarshal(bootRec.Body.Bytes(), &boot); err != nil {
		t.Fatalf("decode bootstrap: %v", err)
	}
	if boot.RelatedNotesEnabled {
		t.Fatalf("bootstrap RelatedNotesEnabled = true, want false")
	}

	// 3. related-notes：关闭时返回 200 {qid, enabled:false, items:[]}，不存在题目返回 404。
	relRec := quizDo(r, http.MethodGet, "/api/blog/quiz/questions/bq1/related-notes", "", cookie)
	if relRec.Code != http.StatusOK {
		t.Fatalf("related-notes = %d: %s", relRec.Code, relRec.Body.String())
	}
	if !strings.Contains(relRec.Body.String(), `"items":[]`) {
		t.Fatalf("related-notes items must serialize as [], got %s", relRec.Body.String())
	}
	var rel dto.QuizRelatedNotesResp
	if err := json.Unmarshal(relRec.Body.Bytes(), &rel); err != nil {
		t.Fatalf("decode related-notes: %v", err)
	}
	if rel.QID != "bq1" || rel.Enabled || rel.Items == nil || len(rel.Items) != 0 {
		t.Fatalf("related-notes = %+v", rel)
	}
	missingRec := quizDo(r, http.MethodGet, "/api/blog/quiz/questions/no-such-qid/related-notes", "", cookie)
	if missingRec.Code != http.StatusNotFound {
		t.Fatalf("missing qid related-notes = %d, want 404: %s", missingRec.Code, missingRec.Body.String())
	}

	// 4. PUT /api/blog/quiz/prefs 读写 autoNextDelayMs 与 autoExpandExplain。
	for _, tc := range []struct {
		name       string
		body       string
		wantDelay  int
		wantExpand *bool
	}{
		{
			name:       "valid-and-false",
			body:       `{"autoNext":true,"autoNextDelayMs":1500,"autoExpandExplain":false}`,
			wantDelay:  1500,
			wantExpand: func() *bool { v := false; return &v }(),
		},
		{
			name:       "clamp-low-and-omit-expand",
			body:       `{"autoNext":true,"autoNextDelayMs":50}`,
			wantDelay:  200,
			wantExpand: nil,
		},
		{
			name:       "clamp-high",
			body:       `{"autoNext":true,"autoNextDelayMs":12000,"autoExpandExplain":true}`,
			wantDelay:  5000,
			wantExpand: func() *bool { v := true; return &v }(),
		},
		{
			name:       "zero-delay",
			body:       `{"autoNext":true,"autoNextDelayMs":0}`,
			wantDelay:  0,
			wantExpand: nil,
		},
	} {
		putRec := quizDo(r, http.MethodPut, "/api/blog/quiz/prefs", tc.body, cookie)
		if putRec.Code != http.StatusOK {
			t.Fatalf("%s PUT /prefs = %d: %s", tc.name, putRec.Code, putRec.Body.String())
		}
		bRec := quizDo(r, http.MethodGet, "/api/blog/quiz/bootstrap", "", cookie)
		if bRec.Code != http.StatusOK {
			t.Fatalf("%s bootstrap = %d: %s", tc.name, bRec.Code, bRec.Body.String())
		}
		var b dto.QuizBootstrapDTO
		if err := json.Unmarshal(bRec.Body.Bytes(), &b); err != nil {
			t.Fatalf("%s decode bootstrap: %v", tc.name, err)
		}
		if b.Prefs.AutoNextDelayMs != tc.wantDelay {
			t.Fatalf("%s AutoNextDelayMs = %d, want %d", tc.name, b.Prefs.AutoNextDelayMs, tc.wantDelay)
		}
		if tc.wantExpand == nil {
			if b.Prefs.AutoExpandExplain != nil {
				t.Fatalf("%s AutoExpandExplain = %v, want nil", tc.name, *b.Prefs.AutoExpandExplain)
			}
		} else if b.Prefs.AutoExpandExplain == nil || *b.Prefs.AutoExpandExplain != *tc.wantExpand {
			t.Fatalf("%s AutoExpandExplain = %v, want %v", tc.name, b.Prefs.AutoExpandExplain, *tc.wantExpand)
		}
	}

	// 5. 配置 quiz-related-notes: true 时 Bootstrap 与接口返回 enabled=true。
	gin.SetMode(gin.TestMode)
	share := new(mocks.MockShareService)
	share.On("GetBlogNav", mock.Anything, mock.Anything).Return(nil, nil)
	svcsOn := &app.Services{ShareService: share}
	containerOn := app.NewTestApp(svcsOn)
	siteOn := true
	relNotesOn := true
	containerOn.Config().Blog.Enabled = &siteOn
	containerOn.Config().Blog.QuizRelatedNotes = &relNotesOn
	containerOn.Config().Blog.QuizPassphrases = []string{quizTestPassphrase}
	containerOn.Config().Blog.QuizBankPath = bankPath
	containerOn.Config().Blog.QuizUserDBPath = filepath.Join(t.TempDir(), "quiz-user-on.sqlite3")
	svcOn := service.NewQuizV2Service(&containerOn.Config().Blog, "quiz-test-secret", zap.NewNop())
	t.Cleanup(func() { _ = svcOn.Close() })
	svcsOn.QuizV2Service = svcOn

	rOn := gin.New()
	registerBlogQuizV2APIRoutes(rOn, containerOn)
	authOn := quizDo(rOn, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	cookieOn := quizSessionCookie(t, authOn)

	bootOnRec := quizDo(rOn, http.MethodGet, "/api/blog/quiz/bootstrap", "", cookieOn)
	if bootOnRec.Code != http.StatusOK {
		t.Fatalf("enabled bootstrap = %d: %s", bootOnRec.Code, bootOnRec.Body.String())
	}
	var bootOn dto.QuizBootstrapDTO
	if err := json.Unmarshal(bootOnRec.Body.Bytes(), &bootOn); err != nil {
		t.Fatalf("decode enabled bootstrap: %v", err)
	}
	if !bootOn.RelatedNotesEnabled {
		t.Fatal("enabled bootstrap RelatedNotesEnabled = false, want true")
	}
	relOnRec := quizDo(rOn, http.MethodGet, "/api/blog/quiz/questions/bq1/related-notes", "", cookieOn)
	if relOnRec.Code != http.StatusOK {
		t.Fatalf("enabled related-notes = %d: %s", relOnRec.Code, relOnRec.Body.String())
	}
	var relOn dto.QuizRelatedNotesResp
	if err := json.Unmarshal(relOnRec.Body.Bytes(), &relOn); err != nil {
		t.Fatalf("decode enabled related-notes: %v", err)
	}
	if !relOn.Enabled || relOn.Items == nil || len(relOn.Items) != 0 {
		t.Fatalf("enabled related-notes = %+v", relOn)
	}
}

// TestBlogQuizV2CustomBanksAndDiagSSEOverHTTP 覆盖：
//  1. /custom-banks 系列路由未鉴权返回 401，登录后支持 JSON 与 multipart 文件预览、导入、列表、超额拦截与删除释放额度；
//  2. PUT /prefs 持久化 autoScrollToExplain=false 并随 Bootstrap 下发；
//  3. 自定义题目触发二选一惜败作答后，POST /questions/ai-diagnosis?stream=1 返回 SSE done 帧且携带 diag.isTwoChoiceMiss 与 diag.features。
func TestBlogQuizV2CustomBanksAndDiagSSEOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	quizAIExplainLimiter.reset()
	quizQuestionAILimiter.reset()
	t.Cleanup(quizGateLimiter.reset)
	t.Cleanup(quizAIExplainLimiter.reset)
	t.Cleanup(quizQuestionAILimiter.reset)

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)

	gin.SetMode(gin.TestMode)
	share := new(mocks.MockShareService)
	share.On("GetBlogNav", mock.Anything, mock.Anything).Return(nil, nil)
	svcs := &app.Services{ShareService: share}
	container := app.NewTestApp(svcs)
	enabled := true
	limit := 3
	container.Config().Blog.Enabled = &enabled
	container.Config().Blog.QuizPassphrases = []string{quizTestPassphrase, "ywd-second-test-key"}
	container.Config().Blog.QuizBankPath = bankPath
	container.Config().Blog.QuizUserDBPath = filepath.Join(t.TempDir(), "quiz-user.sqlite3")
	container.Config().Blog.QuizCustomBankLimit = &limit
	svc := service.NewQuizV2Service(&container.Config().Blog, "quiz-test-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	svcs.QuizV2Service = svc

	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"依据你排除 C 项的轨迹，推测混淆在 A 与 B 之间。"}}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer mockAI.Close()
	aiOn := true
	container.Config().AI = config.AISettings{
		Enabled: &aiOn,
		Routes: []config.AIRouteSetting{
			{Name: "diag-mock", BaseURL: mockAI.URL, APIKey: "sk-test", Model: "deepseek-chat"},
		},
	}

	r := gin.New()
	registerBlogQuizV2APIRoutes(r, container)

	// 1. Unauthenticated access must fail with 401.
	if rec := quizDo(r, http.MethodGet, "/api/blog/quiz/custom-banks", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth custom-banks = %d, want 401", rec.Code)
	}

	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d: %s", authRec.Code, authRec.Body.String())
	}
	cookie := quizSessionCookie(t, authRec)

	// 2. Multipart preview upload (CSV with 2 questions) + commit.
	var mbuf bytes.Buffer
	mw := multipart.NewWriter(&mbuf)
	fw, err := mw.CreateFormFile("file", "custom.csv")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	_, _ = fw.Write([]byte("题型,题干,选项,答案,解析\n单选,自定义测试第一题?,A.甲 | B.乙 | C.丙,A,测试解析\n判断,牙釉质最硬?,A.对 | B.错,对,\n"))
	_ = mw.WriteField("name", "测试CSV库")
	_ = mw.WriteField("chunkSize", "50")
	_ = mw.Close()

	req, _ := http.NewRequest(http.MethodPost, "/api/blog/quiz/custom-banks/preview", &mbuf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(cookie)
	prevRec := httptest.NewRecorder()
	r.ServeHTTP(prevRec, req)
	if prevRec.Code != http.StatusOK {
		t.Fatalf("multipart preview = %d: %s", prevRec.Code, prevRec.Body.String())
	}
	var prev dto.QuizCustomImportPreviewResp
	if err := json.Unmarshal(prevRec.Body.Bytes(), &prev); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	if prev.PreviewToken == "" || prev.ValidCount != 2 || prev.WouldExceed {
		t.Fatalf("unexpected preview: %+v", prev)
	}

	commitRec := quizDo(r, http.MethodPost, "/api/blog/quiz/custom-banks/import",
		`{"previewToken":"`+prev.PreviewToken+`","name":"测试CSV库","chunkSize":50}`, cookie)
	if commitRec.Code != http.StatusOK {
		t.Fatalf("commit = %d: %s", commitRec.Code, commitRec.Body.String())
	}
	var committed dto.QuizCustomImportCommitResp
	if err := json.Unmarshal(commitRec.Body.Bytes(), &committed); err != nil {
		t.Fatalf("decode commit: %v", err)
	}
	if !strings.HasPrefix(committed.Bank.BankKey, "c_") || committed.Quota.Used != 2 || committed.Quota.Remaining != 1 {
		t.Fatalf("unexpected commit: %+v", committed)
	}

	// 3. Over-quota preview + commit blocked.
	overPrevRec := quizDo(r, http.MethodPost, "/api/blog/quiz/custom-banks/preview",
		`{"source":"text","name":"超额","rawText":"1. Q1\nA. x\nB. y\n答案：A\n\n2. Q2\nA. x\nB. y\n答案：B\n"}`, cookie)
	if overPrevRec.Code != http.StatusOK {
		t.Fatalf("over preview = %d: %s", overPrevRec.Code, overPrevRec.Body.String())
	}
	var overPrev dto.QuizCustomImportPreviewResp
	_ = json.Unmarshal(overPrevRec.Body.Bytes(), &overPrev)
	if !overPrev.WouldExceed {
		t.Fatalf("expected WouldExceed=true, got %+v", overPrev)
	}
	overCommit := quizDo(r, http.MethodPost, "/api/blog/quiz/custom-banks/import",
		`{"previewToken":"`+overPrev.PreviewToken+`"}`, cookie)
	if overCommit.Code == http.StatusOK {
		t.Fatalf("expected over-quota commit to fail, got 200")
	}

	// 4. Prefs AutoScrollToExplain persistence & Bootstrap.
	putPref := quizDo(r, http.MethodPut, "/api/blog/quiz/prefs", `{"autoScrollToExplain":false}`, cookie)
	if putPref.Code != http.StatusOK {
		t.Fatalf("PUT /prefs = %d: %s", putPref.Code, putPref.Body.String())
	}
	bootRec := quizDo(r, http.MethodGet, "/api/blog/quiz/bootstrap", "", cookie)
	var boot dto.QuizBootstrapDTO
	_ = json.Unmarshal(bootRec.Body.Bytes(), &boot)
	if boot.Prefs.AutoScrollToExplain == nil || *boot.Prefs.AutoScrollToExplain {
		t.Fatalf("AutoScrollToExplain = %v, want false", boot.Prefs.AutoScrollToExplain)
	}
	if boot.CustomBankQuota == nil || boot.CustomBankQuota.Used != 2 || boot.CustomBankQuota.Limit != 3 {
		t.Fatalf("bootstrap customBankQuota = %+v", boot.CustomBankQuota)
	}

	// 5. Custom question two-choice near-miss answer + SSE AI diagnosis emits done.diag.
	qPageRec := quizDo(r, http.MethodGet, "/api/blog/quiz/questions?bank="+committed.Bank.BankKey, "", cookie)
	var qPage dto.QuizQuestionsResp
	_ = json.Unmarshal(qPageRec.Body.Bytes(), &qPage)
	if len(qPage.Questions) != 2 {
		t.Fatalf("custom questions len = %d, want 2", len(qPage.Questions))
	}
	customQID := qPage.Questions[0].QID
	ansRec := quizDo(r, http.MethodPost, "/api/blog/quiz/answer",
		`{"qid":"`+customQID+`","choice":"B","elapsedMs":4500,"attemptId":"att-custom-1","finalExcluded":["C"],"excludedTrace":[{"opt":"C","disp":"C","t":1200,"act":"ex"}]}`, cookie)
	if ansRec.Code != http.StatusOK {
		t.Fatalf("custom answer = %d: %s", ansRec.Code, ansRec.Body.String())
	}
	sseRec := quizDo(r, http.MethodPost, "/api/blog/quiz/questions/ai-diagnosis?stream=1",
		`{"qid":"`+customQID+`","attemptId":"att-custom-1"}`, cookie)
	if sseRec.Code != http.StatusOK {
		t.Fatalf("SSE diagnosis = %d: %s", sseRec.Code, sseRec.Body.String())
	}
	sseBody := sseRec.Body.String()
	if !strings.Contains(sseBody, `"diag"`) || !strings.Contains(sseBody, `"isTwoChoiceMiss":true`) || !strings.Contains(sseBody, `"features"`) {
		t.Fatalf("SSE done frame missing diag two-choice fields: %s", sseBody)
	}

	// 6. Delete custom bank frees quota.
	delRec := quizDo(r, http.MethodDelete, "/api/blog/quiz/custom-banks/"+committed.Bank.BankKey, "", cookie)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE custom bank = %d: %s", delRec.Code, delRec.Body.String())
	}
	var delResp dto.QuizCustomBankDeleteResp
	_ = json.Unmarshal(delRec.Body.Bytes(), &delResp)
	if delResp.FreedCount != 2 || delResp.Quota.Used != 0 || delResp.Quota.Remaining != 3 {
		t.Fatalf("unexpected delete resp: %+v", delResp)
	}
}

// TestBlogQuizV2RenameCustomBankOverHTTP covers the rename route end to end: a PATCH renames an
// imported bank and the new name is what the list returns afterwards, PUT does the same for the
// older client, and a blank name or a shipped bank key is refused with 400 without touching the
// stored name.
//
// TestBlogQuizV2RenameCustomBankOverHTTP 端到端覆盖改名路由：PATCH 重命名一个已导入题库，之后列表
// 返回的就是新名字；对旧客户端 PUT 做同一件事；而空白名字或随包题库键被 400 拒绝，且不动已存的名字。
func TestBlogQuizV2RenameCustomBankOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)

	r, _ := newQuizTestEngine(t, []string{quizTestPassphrase})

	// 1. The route is behind the gate like every other private route.
	if rec := quizDo(r, http.MethodPatch, "/api/blog/quiz/custom-banks/c_0123456789", `{"name":"无名"}`, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth rename = %d, want 401", rec.Code)
	}

	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d: %s", authRec.Code, authRec.Body.String())
	}
	cookie := quizSessionCookie(t, authRec)

	// 2. Import one bank to rename.
	prevRec := quizDo(r, http.MethodPost, "/api/blog/quiz/custom-banks/preview",
		`{"source":"text","name":"待改名题库","rawText":"1. 改名题一？\nA. 甲\nB. 乙\n答案：A\n\n2. 改名题二？\nA. 甲\nB. 乙\n答案：B\n"}`, cookie)
	if prevRec.Code != http.StatusOK {
		t.Fatalf("preview = %d: %s", prevRec.Code, prevRec.Body.String())
	}
	var prev dto.QuizCustomImportPreviewResp
	if err := json.Unmarshal(prevRec.Body.Bytes(), &prev); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	commitRec := quizDo(r, http.MethodPost, "/api/blog/quiz/custom-banks/import",
		`{"previewToken":"`+prev.PreviewToken+`","name":"待改名题库"}`, cookie)
	if commitRec.Code != http.StatusOK {
		t.Fatalf("commit = %d: %s", commitRec.Code, commitRec.Body.String())
	}
	var committed dto.QuizCustomImportCommitResp
	if err := json.Unmarshal(commitRec.Body.Bytes(), &committed); err != nil {
		t.Fatalf("decode commit: %v", err)
	}
	bankKey := committed.Bank.BankKey
	renamePath := "/api/blog/quiz/custom-banks/" + bankKey

	// 3. PATCH renames it. The tab and the surrounding spaces arrive from a paste and are gone
	// from the stored name.
	//
	// PATCH 完成改名。制表符与首尾空格来自粘贴，存下来的名字里没有它们。
	renameRec := quizDo(r, http.MethodPatch, renamePath, `{"name":"  改 名\t后  "}`, cookie)
	if renameRec.Code != http.StatusOK {
		t.Fatalf("PATCH rename = %d: %s", renameRec.Code, renameRec.Body.String())
	}
	var renamed dto.QuizCustomBankRenameResp
	if err := json.Unmarshal(renameRec.Body.Bytes(), &renamed); err != nil {
		t.Fatalf("decode rename: %v", err)
	}
	if renamed.Bank.Name != "改 名 后" || renamed.Bank.BankKey != bankKey || !renamed.Bank.IsCustom {
		t.Fatalf("unexpected rename response: %+v", renamed.Bank)
	}

	// 4. The new name is what the list hands back, so a reload shows it.
	listRec := quizDo(r, http.MethodGet, "/api/blog/quiz/custom-banks", "", cookie)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list = %d: %s", listRec.Code, listRec.Body.String())
	}
	var list dto.QuizCustomBankListResp
	if err := json.Unmarshal(listRec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Banks) != 1 || list.Banks[0].BankKey != bankKey || list.Banks[0].Name != "改 名 后" {
		t.Fatalf("list after rename = %+v", list.Banks)
	}

	// 5. PUT is the same edit for the older client.
	putRec := quizDo(r, http.MethodPut, renamePath, `{"name":"PUT 改名"}`, cookie)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT rename = %d: %s", putRec.Code, putRec.Body.String())
	}

	// 6. Refusals: a blank name, a shipped bank key, and a custom key that is not this profile's.
	for _, c := range []struct {
		name string
		path string
		body string
	}{
		{"blank name", renamePath, `{"name":"  \t "}`},
		{"shipped bank", "/api/blog/quiz/custom-banks/oral", `{"name":"偷改官方"}`},
		{"unknown custom key", "/api/blog/quiz/custom-banks/c_0000000000", `{"name":"无中生有"}`},
		{"malformed body", renamePath, `{"name":`},
	} {
		if rec := quizDo(r, http.MethodPatch, c.path, c.body, cookie); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: rename = %d, want 400 (%s)", c.name, rec.Code, rec.Body.String())
		}
	}

	// 7. None of the refusals wrote anything: the name from step 5 is still there.
	afterRec := quizDo(r, http.MethodGet, "/api/blog/quiz/custom-banks", "", cookie)
	var after dto.QuizCustomBankListResp
	if err := json.Unmarshal(afterRec.Body.Bytes(), &after); err != nil {
		t.Fatalf("decode list after refusals: %v", err)
	}
	if len(after.Banks) != 1 || after.Banks[0].Name != "PUT 改名" {
		t.Fatalf("a refused rename changed the stored name: %+v", after.Banks)
	}
}

// TestBlogQuizV2MisclickOverHTTP pins the retraction route end to end: one POST to
// /answer/misclick takes back the wrong answer that was just submitted, and the response carries
// the refreshed state and the (now removed) card.
//
// TestBlogQuizV2MisclickOverHTTP 端到端钉住撤回路由：一次发往 /answer/misclick 的 POST 收回刚刚提交的
// 错答，响应带着刷新后的状态与（已被移除的）卡片。
func TestBlogQuizV2MisclickOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)
	r, _, _ := newQuizTestServer(t, []string{quizTestPassphrase}, bankPath)

	rec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth",
		`{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	cookie := quizSessionCookie(t, rec)

	// bq1's answer is A, so picking B is a wrong answer that creates a card.
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/answer",
		`{"qid":"bq1","choice":"B","elapsedMs":9000,"attemptId":"http-att-1"}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("answer = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var answered dto.QuizAnswerResp
	if err := json.Unmarshal(rec.Body.Bytes(), &answered); err != nil {
		t.Fatalf("decode answer: %v", err)
	}
	if answered.Correct || answered.UserState.WrongCount != 1 {
		t.Fatalf("the seed answer must be wrong: %+v", answered)
	}

	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/answer/misclick",
		`{"qid":"bq1","attemptId":"http-att-1"}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("misclick = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var undone dto.QuizMisclickResp
	if err := json.Unmarshal(rec.Body.Bytes(), &undone); err != nil {
		t.Fatalf("decode misclick: %v", err)
	}
	if !undone.Reverted {
		t.Fatal("the wrong answer must be retracted")
	}
	if undone.QID != "bq1" {
		t.Fatalf("misclick response qid = %q, want bq1", undone.QID)
	}
	if undone.SRS != nil {
		t.Fatalf("the first answer created the card, so it must be gone: %+v", undone.SRS)
	}
	if undone.UserState.MisclickCount != 1 || undone.UserState.AttemptCount != 0 {
		t.Fatalf("state after retraction = %+v, want misclick 1 and 0 attempts", undone.UserState)
	}
	if undone.UserState.Status != 0 || undone.UserState.IsWrongBook {
		t.Fatalf("the question must look untouched again: %+v", undone.UserState)
	}

	// A second click finds nothing to retract and still answers 200, so the workbench never has to
	// treat "already undone" as an error.
	// 再点一次找不到可撤回的东西，仍然返回 200，使工作台无需把「已撤销」当成错误。
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/answer/misclick", `{"qid":"bq1"}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("second misclick = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var again dto.QuizMisclickResp
	if err := json.Unmarshal(rec.Body.Bytes(), &again); err != nil {
		t.Fatalf("decode second misclick: %v", err)
	}
	if again.Reverted {
		t.Fatal("there is no answer left to retract")
	}

	// A malformed body is a 400, and a missing qid is refused rather than guessed.
	// 格式错误的请求体是 400，缺失的 qid 被拒绝而不是去猜。
	if rec = quizDo(r, http.MethodPost, "/api/blog/quiz/answer/misclick", `{`, cookie); rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed body = %d, want 400", rec.Code)
	}
}

// TestBlogQuizV2APIRejectsOversizedBody pins the 2MB body cap on standard quiz routes: an
// oversized JSON payload must be refused with 413 before any service work.
//
// TestBlogQuizV2APIRejectsOversizedBody 钉住标准刷题路由的 2MB 请求体上限：超限 JSON 载荷必须
// 在任何服务处理前返回 413。
func TestBlogQuizV2APIRejectsOversizedBody(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)

	r, _ := newQuizTestEngine(t, nil)

	oversized := `{"scope":{},"qModes":[],"typeStrs":[],"padding":"` + strings.Repeat("x", (2<<20)+1024) + `"}`
	rec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans/estimate", oversized, nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body = %d, want 413: %s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
		t.Fatalf("413 Cache-Control = %q, want private and no-store", cc)
	}
}

// TestBlogQuizV2APIRoutesRecoverFromPanic verifies the quiz API group mounts Recovery with a
// non-nil logger fallback: a handler panic is converted to the unified error response instead of
// crashing the process, and a container with a nil logger does not panic inside the recovery path.
//
// TestBlogQuizV2APIRoutesRecoverFromPanic 验证刷题接口分组挂载了带空日志回退的 Recovery：
// 处理器 panic 会被转换为统一错误响应而不是崩进程，空日志容器也不会在恢复路径再次 panic。
func TestBlogQuizV2APIRoutesRecoverFromPanic(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// Infra has a nil logger and nil config: Logger() returns nil (exercising the nop fallback),
	// and Config() returns nil so blogOn dereferences it and panics inside the handler.
	//
	// Infra 的 logger 与 config 均为 nil：Logger() 返回 nil（覆盖 nop 回退），Config() 返回 nil，
	// 使处理器内的 blogOn 解引用触发 panic。
	empty := &app.App{Infra: &app.Infra{}}
	r := gin.New()
	registerBlogQuizV2APIRoutes(r, empty)

	rec := quizDo(r, http.MethodGet, "/api/blog/quiz/bootstrap", "", nil)
	var body struct {
		Code    int    `json:"code"`
		Status  bool   `json:"status"`
		Details string `json:"details"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("recovered response is not JSON: %v (%s)", err, rec.Body.String())
	}
	if body.Code != 300 || body.Status {
		t.Fatalf("recovered body = %+v, want internal error code 300 with status false", body)
	}
	if !strings.Contains(body.Details, "nil pointer") {
		t.Fatalf("recovered details = %q, want the panic detail", body.Details)
	}
}

// TestBlogQuizV2APIStdRouteHas25sDeadline verifies the standard route group sets a 25-second
// context timeout on the request, so ordinary handlers cannot hang indefinitely.
//
// TestBlogQuizV2APIStdRouteHas25sDeadline 验证标准路由组为请求设置了 25 秒上下文超时，
// 普通处理器无法无限期挂起。
func TestBlogQuizV2APIStdRouteHas25sDeadline(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)
	gin.SetMode(gin.TestMode)

	svcs := &app.Services{}
	container := app.NewTestApp(svcs)
	enabled := true
	container.Config().Blog.Enabled = &enabled
	cfg := &container.Config().Blog
	cfg.QuizBankPath = filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	cfg.QuizUserDBPath = filepath.Join(t.TempDir(), "quiz-user.sqlite3")
	quizTestSeedBank(t, cfg.QuizBankPath)
	svc := service.NewQuizV2Service(cfg, "quiz-test-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	svcs.QuizV2Service = svc

	var (
		hasDeadline  bool
		deadlineLeft time.Duration
	)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		started := time.Now()
		c.Next()
		if dl, ok := c.Request.Context().Deadline(); ok {
			hasDeadline = true
			deadlineLeft = dl.Sub(started)
		}
	})
	registerBlogQuizV2APIRoutes(r, container)

	rec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans/estimate", `{}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("estimate = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if !hasDeadline {
		t.Fatal("standard quiz route has no context deadline")
	}
	if deadlineLeft < 24*time.Second || deadlineLeft > 26*time.Second {
		t.Fatalf("standard quiz route deadline = %v, want ~25s", deadlineLeft)
	}
}

// TestBlogQuizV2OwnerOnlyGateAndFeedbackAdmin pins P0/P1-8 over HTTP: with only an owner
// passphrase configured the gate is enabled, the owner cookie survives to /feedback?scope=admin,
// and a reader cookie cannot pass as the owner.
//
// TestBlogQuizV2OwnerOnlyGateAndFeedbackAdmin 通过 HTTP 固定 P0/P1-8：仅配置站主口令时门禁开启，
// 站主 Cookie 可通过 /feedback?scope=admin，而读者 Cookie 不能冒充站主。
func TestBlogQuizV2OwnerOnlyGateAndFeedbackAdmin(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)
	gin.SetMode(gin.TestMode)
	enabled := true

	share := new(mocks.MockShareService)
	share.On("GetBlogNav", mock.Anything, mock.Anything).Return(nil, nil)
	svcs := &app.Services{ShareService: share}
	container := app.NewTestApp(svcs)
	container.Config().Blog.Enabled = &enabled
	container.Config().Blog.QuizPassphrases = nil
	container.Config().Blog.QuizOwnerPassphrases = []string{"own"}
	container.Config().Blog.QuizBankPath = filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	container.Config().Blog.QuizUserDBPath = filepath.Join(t.TempDir(), "quiz-user.sqlite3")
	svc := service.NewQuizV2Service(&container.Config().Blog, "quiz-test-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	svcs.QuizV2Service = svc
	r := gin.New()
	registerBlogQuizV2APIRoutes(r, container)

	if !svc.GateEnabled() {
		t.Fatal("owner-only config must enable the gate")
	}
	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"own"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("owner auth = %d: %s", authRec.Code, authRec.Body.String())
	}
	ownerCookie := quizSessionCookie(t, authRec)
	rec := quizDo(r, http.MethodGet, "/api/blog/quiz/feedback?scope=admin", "", ownerCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("owner feedback admin = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// A cookie signed for a reader profile is cryptographically valid but not backed by any
	// configured passphrase in an owner-only deployment, so it must not reach the admin inbox.
	readerCookie := &http.Cookie{
		Name:  quizSessionCookieName,
		Value: svc.IssueSessionCookieValue("reader-profile"),
	}
	rec = quizDo(r, http.MethodGet, "/api/blog/quiz/feedback?scope=admin", "", readerCookie)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("reader cookie on owner-only feedback admin = %d, want 401: %s", rec.Code, rec.Body.String())
	}

	// With both lists configured, a real reader authenticates as reader (403 on admin scope)
	// while the owner succeeds.
	share2 := new(mocks.MockShareService)
	share2.On("GetBlogNav", mock.Anything, mock.Anything).Return(nil, nil)
	svcs2 := &app.Services{ShareService: share2}
	container2 := app.NewTestApp(svcs2)
	container2.Config().Blog.Enabled = &enabled
	container2.Config().Blog.QuizPassphrases = []string{"reader"}
	container2.Config().Blog.QuizOwnerPassphrases = []string{"owner"}
	container2.Config().Blog.QuizBankPath = filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	container2.Config().Blog.QuizUserDBPath = filepath.Join(t.TempDir(), "quiz-user.sqlite3")
	svc2 := service.NewQuizV2Service(&container2.Config().Blog, "quiz-test-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc2.Close() })
	svcs2.QuizV2Service = svc2
	r2 := gin.New()
	registerBlogQuizV2APIRoutes(r2, container2)

	readerAuth := quizDo(r2, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"reader"}`, nil)
	if readerAuth.Code != http.StatusOK {
		t.Fatalf("reader auth = %d: %s", readerAuth.Code, readerAuth.Body.String())
	}
	readerSession := quizSessionCookie(t, readerAuth)
	rec = quizDo(r2, http.MethodGet, "/api/blog/quiz/feedback?scope=admin", "", readerSession)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("reader feedback admin = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	ownerAuth := quizDo(r2, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"owner"}`, nil)
	if ownerAuth.Code != http.StatusOK {
		t.Fatalf("owner auth (both) = %d: %s", ownerAuth.Code, ownerAuth.Body.String())
	}
	ownerSession := quizSessionCookie(t, ownerAuth)
	rec = quizDo(r2, http.MethodGet, "/api/blog/quiz/feedback?scope=admin", "", ownerSession)
	if rec.Code != http.StatusOK {
		t.Fatalf("owner feedback admin (both) = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

// TestBlogQuizV2CustomPreviewRateLimitAndOversizedText covers P0-5: previewCustomBank honors
// the write budget and rejects >25MB pasted text with 413 before parsing.
//
// TestBlogQuizV2CustomPreviewRateLimitAndOversizedText 覆盖 P0-5：previewCustomBank 遵守写预算，
// 并在解析前以 413 拒绝超过 25MB 的粘贴文本。
func TestBlogQuizV2CustomPreviewRateLimitAndOversizedText(t *testing.T) {
	t.Run("write_allowed", func(t *testing.T) {
		quizGateLimiter.reset()
		t.Cleanup(quizGateLimiter.reset)
		r, _ := newQuizTestEngine(t, []string{quizTestPassphrase})
		authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
		cookie := quizSessionCookie(t, authRec)
		for i := 0; i < quizWriteLimit; i++ {
			rec := quizDo(r, http.MethodPost, "/api/blog/quiz/custom-banks/preview", `{}`, cookie)
			if rec.Code == http.StatusTooManyRequests {
				t.Fatalf("preview request %d unexpectedly rate limited: %s", i+1, rec.Body.String())
			}
		}
		rec := quizDo(r, http.MethodPost, "/api/blog/quiz/custom-banks/preview", `{}`, cookie)
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("preview over write budget = %d, want 429: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("oversized_raw_text_json", func(t *testing.T) {
		quizGateLimiter.reset()
		t.Cleanup(quizGateLimiter.reset)
		r, _ := newQuizTestEngine(t, []string{quizTestPassphrase})
		authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
		cookie := quizSessionCookie(t, authRec)
		body := `{"source":"text","rawText":"` + strings.Repeat("x", quizCustomUploadLimit+1) + `"}`
		rec := quizDo(r, http.MethodPost, "/api/blog/quiz/custom-banks/preview", body, cookie)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("oversized rawText preview = %d, want 413: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "题库内容超过 25MB 上限") {
			t.Fatalf("oversized rawText body = %s, want size limit message", rec.Body.String())
		}
	})
}

// TestBlogQuizV2PlanEstimateScopeReportOverHTTP 验证 /plans/estimate 返回完整范围报告：
// 即使传入 typeStrs 过滤，byTypeBreakdown 仍覆盖整个范围的全部题型，并携带 count 与 scopeHintCode。
func TestBlogQuizV2PlanEstimateScopeReportOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)
	r, _, _ := newQuizTestServer(t, []string{quizTestPassphrase}, bankPath)

	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d: %s", authRec.Code, authRec.Body.String())
	}
	cookie := quizSessionCookie(t, authRec)

	// 匹配题型：count=4，byTypeBreakdown 含 4 道单选题，小范围提示 low_scope_volume。
	rec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans/estimate",
		`{"scope":{"banks":["oral"],"subjects":[],"chapters":[]},"qModes":[1],"typeStrs":["单选题"]}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("plans/estimate = %d: %s", rec.Code, rec.Body.String())
	}
	var matched dto.QuizPlanEstimateResp
	if err := json.Unmarshal(rec.Body.Bytes(), &matched); err != nil {
		t.Fatalf("decode estimate: %v", err)
	}
	if matched.Count != 4 || matched.TotalInScope != 4 || matched.Unlearned != 4 {
		t.Fatalf("matched estimate counts = %+v, want 4/4/4", matched)
	}
	if len(matched.ByTypeBreakdown) != 1 || matched.ByTypeBreakdown[0].TypeStr != "单选题" ||
		matched.ByTypeBreakdown[0].QMode != 1 || matched.ByTypeBreakdown[0].Count != 4 {
		t.Fatalf("matched byTypeBreakdown = %+v, want 4 单选题", matched.ByTypeBreakdown)
	}
	if matched.ScopeHintCode != "low_scope_volume" {
		t.Fatalf("matched scopeHintCode = %q, want low_scope_volume", matched.ScopeHintCode)
	}

	// 不匹配题型：count=0 且提示 filtered_by_type，但 byTypeBreakdown 仍完整列出范围内的 4 道单选题。
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/plans/estimate",
		`{"scope":{"banks":["oral"],"subjects":[],"chapters":[]},"qModes":[1],"typeStrs":["简答题"]}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("filtered plans/estimate = %d: %s", rec.Code, rec.Body.String())
	}
	var filtered dto.QuizPlanEstimateResp
	if err := json.Unmarshal(rec.Body.Bytes(), &filtered); err != nil {
		t.Fatalf("decode filtered estimate: %v", err)
	}
	if filtered.Count != 0 || filtered.TotalInScope != 0 {
		t.Fatalf("filtered estimate counts = %+v, want 0/0", filtered)
	}
	if len(filtered.ByTypeBreakdown) != 1 || filtered.ByTypeBreakdown[0].TypeStr != "单选题" ||
		filtered.ByTypeBreakdown[0].Count != 4 {
		t.Fatalf("filtered byTypeBreakdown = %+v, want complete scope breakdown of 4 单选题", filtered.ByTypeBreakdown)
	}
	if filtered.ScopeHintCode != "filtered_by_type" {
		t.Fatalf("filtered scopeHintCode = %q, want filtered_by_type", filtered.ScopeHintCode)
	}
}

// TestBlogQuizV2QuestionFacetsOverHTTP 验证 /questions/facets：
// mode=wrong 只返回错题本子集分面，mode=chapter 返回整章分面。
func TestBlogQuizV2QuestionFacetsOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	quizFacetsLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)
	t.Cleanup(quizFacetsLimiter.reset)

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)
	r, _, _ := newQuizTestServer(t, []string{quizTestPassphrase}, bankPath)

	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d: %s", authRec.Code, authRec.Body.String())
	}
	cookie := quizSessionCookie(t, authRec)

	// bq1 正确答案为 A，选 B 答错，进入错题状态。
	rec := quizDo(r, http.MethodPost, "/api/blog/quiz/answer", `{"qid":"bq1","choice":"B"}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("answer = %d: %s", rec.Code, rec.Body.String())
	}

	// mode=wrong 仅包含错题子集（bq1：S1 / C1 / 单选题 各 1 题）。
	rec = quizDo(r, http.MethodGet, "/api/blog/quiz/questions/facets?mode=wrong", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("facets mode=wrong = %d: %s", rec.Code, rec.Body.String())
	}
	var wrong dto.QuizQuestionFacetsResp
	if err := json.Unmarshal(rec.Body.Bytes(), &wrong); err != nil {
		t.Fatalf("decode wrong facets: %v", err)
	}
	if len(wrong.Subjects) != 1 || wrong.Subjects[0].ID != "S1" || wrong.Subjects[0].Count != 1 {
		t.Fatalf("wrong subjects = %+v, want S1 count 1", wrong.Subjects)
	}
	if len(wrong.Chapters) != 1 || wrong.Chapters[0].ID != "C1" || wrong.Chapters[0].Count != 1 {
		t.Fatalf("wrong chapters = %+v, want C1 count 1", wrong.Chapters)
	}
	if len(wrong.Types) != 1 || wrong.Types[0].TypeStr != "单选题" || wrong.Types[0].Count != 1 {
		t.Fatalf("wrong types = %+v, want 单选题 count 1", wrong.Types)
	}

	// mode=chapter 返回全范围分面：S1 共 4 题，章节 C1/C2 各 2 题，题型单选题 4 题。
	rec = quizDo(r, http.MethodGet, "/api/blog/quiz/questions/facets?mode=chapter", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("facets mode=chapter = %d: %s", rec.Code, rec.Body.String())
	}
	var chapter dto.QuizQuestionFacetsResp
	if err := json.Unmarshal(rec.Body.Bytes(), &chapter); err != nil {
		t.Fatalf("decode chapter facets: %v", err)
	}
	if len(chapter.Subjects) != 1 || chapter.Subjects[0].ID != "S1" || chapter.Subjects[0].Count != 4 {
		t.Fatalf("chapter subjects = %+v, want S1 count 4", chapter.Subjects)
	}
	chapterCounts := make(map[string]int, len(chapter.Chapters))
	for _, ch := range chapter.Chapters {
		chapterCounts[ch.ID] = ch.Count
	}
	if len(chapter.Chapters) != 2 || chapterCounts["C1"] != 2 || chapterCounts["C2"] != 2 {
		t.Fatalf("chapter breakdown = %+v, want C1=2 and C2=2", chapter.Chapters)
	}
	if len(chapter.Types) != 1 || chapter.Types[0].TypeStr != "单选题" || chapter.Types[0].Count != 4 {
		t.Fatalf("chapter types = %+v, want 单选题 count 4", chapter.Types)
	}

	// 验证按 IP 限流（quizFacetsLimiter 每分钟上限 120 次）：第 121 次起返回 429。
	for i := 2; i < 120; i++ {
		rec = quizDo(r, http.MethodGet, "/api/blog/quiz/questions/facets?mode=chapter", "", cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("call %d before limit = %d, want 200", i+1, rec.Code)
		}
	}
	rec = quizDo(r, http.MethodGet, "/api/blog/quiz/questions/facets?mode=chapter", "", cookie)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("call past facets limit = %d, want 429: %s", rec.Code, rec.Body.String())
	}
}

// TestBlogQuizV2ExamStartScopeAndTypeStrsOverHTTP 验证 /exam/start 支持 scope 与 typeStrs 过滤。
func TestBlogQuizV2ExamStartScopeAndTypeStrsOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)
	r, _, _ := newQuizTestServer(t, []string{quizTestPassphrase}, bankPath)

	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d: %s", authRec.Code, authRec.Body.String())
	}
	cookie := quizSessionCookie(t, authRec)

	// scope 限定章节 C1（2 题），不连带勾选整库 oral（scope 各字段为并集），typeStrs 匹配单选题，应组出 2 题试卷。
	rec := quizDo(r, http.MethodPost, "/api/blog/quiz/exam/start",
		`{"title":"范围模考","mode":"exam","scope":{"banks":[],"subjects":[],"chapters":["C1"]},"typeStrs":["单选题"],"count":10,"durationMin":30}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("exam/start = %d: %s", rec.Code, rec.Body.String())
	}
	var paper dto.QuizExamStartResp
	if err := json.Unmarshal(rec.Body.Bytes(), &paper); err != nil {
		t.Fatalf("decode exam paper: %v", err)
	}
	if paper.TotalCount != 2 || len(paper.Questions) != 2 {
		t.Fatalf("exam paper = %d questions (total %d), want 2", len(paper.Questions), paper.TotalCount)
	}
	for _, q := range paper.Questions {
		if q.ChapterID != "C1" || q.TypeStr != "单选题" {
			t.Fatalf("exam question %s = chapter %q type %q, want C1/单选题", q.QID, q.ChapterID, q.TypeStr)
		}
	}

	// typeStrs 不匹配任何题时，应返回空试卷而不是忽略题型过滤。
	rec = quizDo(r, http.MethodPost, "/api/blog/quiz/exam/start",
		`{"scope":{"chapters":["C1"]},"typeStrs":["简答题"],"count":10}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("filtered exam/start = %d: %s", rec.Code, rec.Body.String())
	}
	var empty dto.QuizExamStartResp
	if err := json.Unmarshal(rec.Body.Bytes(), &empty); err != nil {
		t.Fatalf("decode filtered exam paper: %v", err)
	}
	if empty.TotalCount != 0 || len(empty.Questions) != 0 {
		t.Fatalf("filtered exam paper = %d questions (total %d), want 0", len(empty.Questions), empty.TotalCount)
	}
}

// TestBlogQuizV2AnnotationExplainFieldOverHTTP 验证批注接口接受 field="explain" 并可回读。
func TestBlogQuizV2AnnotationExplainFieldOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)

	r, _ := newQuizTestEngine(t, []string{quizTestPassphrase})
	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d: %s", authRec.Code, authRec.Body.String())
	}
	cookie := quizSessionCookie(t, authRec)

	rec := quizDo(r, http.MethodPost, "/api/blog/quiz/annotations",
		`{"qid":"bq1","field":"explain","line":2,"startRune":0,"endRune":4,"quote":"解析","color":"n1","note":"重点"}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("annotations upsert explain = %d: %s", rec.Code, rec.Body.String())
	}
	var saved dto.QuizAnnotationDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode annotation: %v", err)
	}
	if saved.ID <= 0 || saved.Field != "explain" || saved.QID != "bq1" || saved.Quote != "解析" {
		t.Fatalf("saved explain annotation = %+v", saved)
	}

	rec = quizDo(r, http.MethodGet, "/api/blog/quiz/annotations?qids=bq1", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("annotations list = %d: %s", rec.Code, rec.Body.String())
	}
	var listed dto.QuizAnnotationsResp
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode listed annotations: %v", err)
	}
	if len(listed.Items) != 1 || listed.Items[0].Field != "explain" || listed.Items[0].ID != saved.ID {
		t.Fatalf("listed annotations = %+v, want the explain annotation", listed.Items)
	}
}

// ── Wave 2b: dup meta, queue exclude, extra group, ramp restart, analytics window, stuck point ──

// quizTestSeedExtraQuestions inserts bq5..bq<last> into a seeded bank so a queue test can cross
// the 100-item single-page cap and observe hasMore / totalRemaining.
//
// quizTestSeedExtraQuestions 向已建好的题库插入 bq5..bq<last>，使队列测试能越过单页 100 题上限，
// 从而观察 hasMore / totalRemaining。
func quizTestSeedExtraQuestions(t *testing.T, path string, last int) {
	t.Helper()
	db, err := sql.Open(gosqlite.DriverName, quizTestDSN(path))
	if err != nil {
		t.Fatalf("open test bank: %v", err)
	}
	defer func() { _ = db.Close() }()
	for i := 5; i <= last; i++ {
		qid := "bq" + strconv.Itoa(i)
		if _, err := db.Exec(`INSERT INTO quiz_questions
			(qid, raw_id, bank_key, subject_id, subject_name, chapter_id, chapter_name, sort_order,
			 q_mode, type_str, group_key, group_seq, stem, options_json, answer, explanation,
			 restore_text, outline_text, difficulty, exam_year, school_name, dup_fingerprint,
			 dup_school_count, dup_schools_json)
			VALUES (?, ?, 'oral', 'S1', '口腔修复学', 'C2', '第一章', ?, 1, '单选题', '', 0, ?, '[]', 'A',
			        '', '', '', 2, '', '', ?, 0, '[]')`,
			qid, qid, i, "扩展题"+strconv.Itoa(i), "fp-"+qid); err != nil {
			t.Fatalf("insert extra question %s: %v", qid, err)
		}
	}
}

// TestBlogQuizV2MetaDupStatesAndMarkedDupOverHTTP pins the three-state duplicate marker over
// HTTP: isDup=true sets 1 with dupOf, isDup=false clears both, simDupAllow=true sets -1 (dedup
// whitelist, never hidden), and status=markeddup|mydup lists only manually marked rows.
//
// TestBlogQuizV2MetaDupStatesAndMarkedDupOverHTTP 通过 HTTP 钉住三态重复标记：
// isDup=true 置 1 并带 dupOf，isDup=false 清空两者，simDupAllow=true 置 -1（去重白名单，永不被隐藏），
// 而 status=markeddup|mydup 只列出手动标重复的题。
func TestBlogQuizV2MetaDupStatesAndMarkedDupOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)
	r, _, _ := newQuizTestServer(t, []string{quizTestPassphrase}, bankPath)

	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d: %s", authRec.Code, authRec.Body.String())
	}
	cookie := quizSessionCookie(t, authRec)

	dupRec := quizDo(r, http.MethodPost, "/api/blog/quiz/meta",
		`{"qid":"bq1","isDup":true,"dupOf":"bq2"}`, cookie)
	if dupRec.Code != http.StatusOK {
		t.Fatalf("meta isDup=true = %d: %s", dupRec.Code, dupRec.Body.String())
	}
	var dupState dto.QuizUserStateDTO
	if err := json.Unmarshal(dupRec.Body.Bytes(), &dupState); err != nil {
		t.Fatalf("decode meta isDup=true: %v", err)
	}
	if dupState.IsDup != 1 || dupState.DupOf != "bq2" {
		t.Fatalf("meta isDup=true state = %+v, want isDup=1 dupOf=bq2", dupState)
	}
	if !strings.Contains(dupRec.Body.String(), `"isDup":1`) || !strings.Contains(dupRec.Body.String(), `"dupOf":"bq2"`) {
		t.Fatalf("meta isDup=true body = %s", dupRec.Body.String())
	}

	for _, status := range []string{"markeddup", "mydup"} {
		rec := quizDo(r, http.MethodGet, "/api/blog/quiz/questions?status="+status, "", cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("questions status=%s = %d: %s", status, rec.Code, rec.Body.String())
		}
		var page dto.QuizQuestionsResp
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatalf("decode questions status=%s: %v", status, err)
		}
		if page.Total != 1 || len(page.Questions) != 1 || page.Questions[0].QID != "bq1" || page.Questions[0].IsDup != 1 {
			t.Fatalf("questions status=%s = %+v, want only marked bq1", status, page)
		}
	}

	clearRec := quizDo(r, http.MethodPost, "/api/blog/quiz/meta", `{"qid":"bq1","isDup":false}`, cookie)
	if clearRec.Code != http.StatusOK {
		t.Fatalf("meta isDup=false = %d: %s", clearRec.Code, clearRec.Body.String())
	}
	var clearState dto.QuizUserStateDTO
	if err := json.Unmarshal(clearRec.Body.Bytes(), &clearState); err != nil {
		t.Fatalf("decode meta isDup=false: %v", err)
	}
	if clearState.IsDup != 0 || clearState.DupOf != "" {
		t.Fatalf("meta isDup=false state = %+v, want isDup=0 dupOf empty", clearState)
	}
	afterClear := quizDo(r, http.MethodGet, "/api/blog/quiz/questions?status=markeddup", "", cookie)
	var clearedPage dto.QuizQuestionsResp
	if err := json.Unmarshal(afterClear.Body.Bytes(), &clearedPage); err != nil {
		t.Fatalf("decode cleared markeddup: %v", err)
	}
	if clearedPage.Total != 0 || len(clearedPage.Questions) != 0 {
		t.Fatalf("markeddup after isDup=false = %+v, want empty", clearedPage)
	}

	allowRec := quizDo(r, http.MethodPost, "/api/blog/quiz/meta", `{"qid":"bq2","simDupAllow":true}`, cookie)
	if allowRec.Code != http.StatusOK {
		t.Fatalf("meta simDupAllow=true = %d: %s", allowRec.Code, allowRec.Body.String())
	}
	var allowState dto.QuizUserStateDTO
	if err := json.Unmarshal(allowRec.Body.Bytes(), &allowState); err != nil {
		t.Fatalf("decode meta simDupAllow=true: %v", err)
	}
	if allowState.IsDup != -1 {
		t.Fatalf("meta simDupAllow=true state = %+v, want isDup=-1", allowState)
	}
	if !strings.Contains(allowRec.Body.String(), `"isDup":-1`) {
		t.Fatalf("meta simDupAllow=true body = %s", allowRec.Body.String())
	}
	stillEmpty := quizDo(r, http.MethodGet, "/api/blog/quiz/questions?status=markeddup", "", cookie)
	var stillEmptyPage dto.QuizQuestionsResp
	_ = json.Unmarshal(stillEmpty.Body.Bytes(), &stillEmptyPage)
	if stillEmptyPage.Total != 0 {
		t.Fatalf("simDupAllow must not enter markeddup: %+v", stillEmptyPage)
	}
	allRec := quizDo(r, http.MethodGet, "/api/blog/quiz/questions", "", cookie)
	var allPage dto.QuizQuestionsResp
	_ = json.Unmarshal(allRec.Body.Bytes(), &allPage)
	foundBQ2 := false
	for _, q := range allPage.Questions {
		if q.QID == "bq2" {
			foundBQ2 = true
			if q.IsDup != -1 {
				t.Fatalf("bq2 IsDup = %d, want -1", q.IsDup)
			}
		}
	}
	if !foundBQ2 {
		t.Fatalf("simDupAllow question bq2 must remain visible in normal questions: %+v", allPage)
	}
}

// TestBlogQuizV2PlanQueueExcludeOverHTTP covers GET /plans/:id/queue?kind=new&exclude=...:
// the first page stops at 100 items with hasMore/totalRemaining, exclude trims/dedupes/filters
// qids out of the queue, and excluding enough unlearned questions clears hasMore.
//
// TestBlogQuizV2PlanQueueExcludeOverHTTP 覆盖 GET /plans/:id/queue?kind=new&exclude=...：
// 首屏停在 100 题并带 hasMore/totalRemaining，exclude 去空白去重并把 qid 从队列过滤掉，
// 排除足够多未学题后 hasMore 归零。
func TestBlogQuizV2PlanQueueExcludeOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)
	quizTestSeedExtraQuestions(t, bankPath, 109)
	r, _, _ := newQuizTestServer(t, []string{quizTestPassphrase}, bankPath)

	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d: %s", authRec.Code, authRec.Body.String())
	}
	cookie := quizSessionCookie(t, authRec)

	planRec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans",
		`{"name":"续拉队列","scope":{"banks":[],"subjects":[],"chapters":[]},"dailyNew":105,"dailyReview":5,"setActive":true}`, cookie)
	if planRec.Code != http.StatusOK {
		t.Fatalf("create plan = %d: %s", planRec.Code, planRec.Body.String())
	}
	var plan dto.QuizPlanDTO
	if err := json.Unmarshal(planRec.Body.Bytes(), &plan); err != nil {
		t.Fatalf("decode plan: %v", err)
	}
	if plan.TotalInScope != 109 || plan.TodayRemNew != 105 {
		t.Fatalf("plan = total %d todayRemNew %d, want 109/105", plan.TotalInScope, plan.TodayRemNew)
	}

	queuePath := "/api/blog/quiz/plans/" + plan.PlanID + "/queue?kind=new"
	firstRec := quizDo(r, http.MethodGet, queuePath, "", cookie)
	if firstRec.Code != http.StatusOK {
		t.Fatalf("queue = %d: %s", firstRec.Code, firstRec.Body.String())
	}
	var first dto.QuizPlanQueueResp
	if err := json.Unmarshal(firstRec.Body.Bytes(), &first); err != nil {
		t.Fatalf("decode queue: %v", err)
	}
	if first.NewCount != 100 || len(first.Questions) != 100 || !first.HasMore || first.TotalRemaining != 5 || first.RemainingNew != 5 {
		t.Fatalf("first queue = new %d questions %d hasMore %v totalRemaining %d remNew %d, want 100/100/true/5/5",
			first.NewCount, len(first.Questions), first.HasMore, first.TotalRemaining, first.RemainingNew)
	}

	exclRec := quizDo(r, http.MethodGet, queuePath+"&exclude=%20bq3%20,,bq4,bq3", "", cookie)
	if exclRec.Code != http.StatusOK {
		t.Fatalf("queue exclude = %d: %s", exclRec.Code, exclRec.Body.String())
	}
	var excl dto.QuizPlanQueueResp
	if err := json.Unmarshal(exclRec.Body.Bytes(), &excl); err != nil {
		t.Fatalf("decode excluded queue: %v", err)
	}
	if excl.NewCount != 100 || len(excl.Questions) != 100 || !excl.HasMore || excl.TotalRemaining != 3 || excl.RemainingNew != 3 {
		t.Fatalf("excluded queue = new %d questions %d hasMore %v totalRemaining %d remNew %d, want 100/100/true/3/3",
			excl.NewCount, len(excl.Questions), excl.HasMore, excl.TotalRemaining, excl.RemainingNew)
	}
	for _, q := range excl.Questions {
		if q.QID == "bq3" || q.QID == "bq4" {
			t.Fatalf("excluded qid %s was handed out", q.QID)
		}
	}

	wideRec := quizDo(r, http.MethodGet, queuePath+"&exclude=bq3,bq4,bq5,bq6,bq7,bq8,bq9,bq10,bq11,bq12", "", cookie)
	if wideRec.Code != http.StatusOK {
		t.Fatalf("wide exclude = %d: %s", wideRec.Code, wideRec.Body.String())
	}
	var wide dto.QuizPlanQueueResp
	if err := json.Unmarshal(wideRec.Body.Bytes(), &wide); err != nil {
		t.Fatalf("decode wide queue: %v", err)
	}
	if wide.HasMore || wide.TotalRemaining != 0 || wide.NewCount != 99 || len(wide.Questions) != 99 {
		t.Fatalf("wide queue = new %d questions %d hasMore %v totalRemaining %d, want 99/99/false/0",
			wide.NewCount, len(wide.Questions), wide.HasMore, wide.TotalRemaining)
	}

	parts := make([]string, 0, 130)
	for i := 0; i < 130; i++ {
		parts = append(parts, "q"+strconv.Itoa(i))
	}
	parsed := quizQIDList(" "+strings.Join(parts, ",")+",q0,,"+strings.Repeat("x", 200), quizQueueExcludeMax)
	if len(parsed) != quizQueueExcludeMax {
		t.Fatalf("quizQIDList len = %d, want %d", len(parsed), quizQueueExcludeMax)
	}
	if parsed[0] != "q0" || parsed[1] != "q1" {
		t.Fatalf("quizQIDList head = %v", parsed[:2])
	}
}

// TestBlogQuizV2PlanExtraGroupOverHTTP pins GET /plans/:id/extra-group: ?size=5 draws an extra
// group with isExtraGroup=true and hasMore=false, and non-numeric/non-positive size falls back
// to the service's preference default.
//
// TestBlogQuizV2PlanExtraGroupOverHTTP 钉住 GET /plans/:id/extra-group：?size=5 抽取加餐组并带
// isExtraGroup=true 与 hasMore=false，非数字或非正的 size 回退服务端偏好默认值。
func TestBlogQuizV2PlanExtraGroupOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)
	r, _, _ := newQuizTestServer(t, []string{quizTestPassphrase}, bankPath)

	if rec := quizDo(r, http.MethodGet, "/api/blog/quiz/plans/whatever/extra-group", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth extra-group = %d, want 401", rec.Code)
	}

	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d: %s", authRec.Code, authRec.Body.String())
	}
	cookie := quizSessionCookie(t, authRec)

	planRec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans",
		`{"name":"加餐计划","scope":{"banks":[],"subjects":[],"chapters":[]},"dailyNew":1,"dailyReview":1,"setActive":true}`, cookie)
	if planRec.Code != http.StatusOK {
		t.Fatalf("create plan = %d: %s", planRec.Code, planRec.Body.String())
	}
	var plan dto.QuizPlanDTO
	_ = json.Unmarshal(planRec.Body.Bytes(), &plan)

	for _, query := range []string{"?size=5", "?size=abc", "?size=-3", ""} {
		rec := quizDo(r, http.MethodGet, "/api/blog/quiz/plans/"+plan.PlanID+"/extra-group"+query, "", cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("extra-group%s = %d: %s", query, rec.Code, rec.Body.String())
		}
		var resp dto.QuizPlanQueueResp
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode extra-group%s: %v", query, err)
		}
		if !resp.IsExtraGroup || resp.HasMore || resp.NewCount != 4 || len(resp.Questions) != 4 || resp.ReviewCount != 0 {
			t.Fatalf("extra-group%s = isExtraGroup %v hasMore %v new %d questions %d review %d, want true/false/4/4/0",
				query, resp.IsExtraGroup, resp.HasMore, resp.NewCount, len(resp.Questions), resp.ReviewCount)
		}
		body := rec.Body.String()
		if !strings.Contains(body, `"hasMore":false`) || !strings.Contains(body, `"isExtraGroup":true`) {
			t.Fatalf("extra-group%s body missing flags: %s", query, body)
		}
	}
}

// TestBlogQuizV2PlanRampRestartOverHTTP pins POST /plans/:id/ramp-restart: days=3 redistributes
// overdue cards across a three-day ramp, and cancel=true clears the ramp flags.
//
// TestBlogQuizV2PlanRampRestartOverHTTP 钉住 POST /plans/:id/ramp-restart：days=3 把逾期卡片匀散到
// 三天缓坡，cancel=true 清除缓坡标记。
func TestBlogQuizV2PlanRampRestartOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)
	r, _, userPath := newQuizTestServer(t, []string{quizTestPassphrase}, bankPath)

	if rec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans/whatever/ramp-restart", `{"days":3}`, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth ramp-restart = %d, want 401", rec.Code)
	}

	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d: %s", authRec.Code, authRec.Body.String())
	}
	cookie := quizSessionCookie(t, authRec)

	planRec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans",
		`{"name":"缓坡计划","scope":{"banks":[],"subjects":[],"chapters":[]},"dailyNew":4,"dailyReview":4,"setActive":true}`, cookie)
	if planRec.Code != http.StatusOK {
		t.Fatalf("create plan = %d: %s", planRec.Code, planRec.Body.String())
	}
	var plan dto.QuizPlanDTO
	_ = json.Unmarshal(planRec.Body.Bytes(), &plan)

	for _, body := range []string{
		`{"qid":"bq1","choice":"B","planId":"` + plan.PlanID + `"}`,
		`{"qid":"bq2","choice":"A","planId":"` + plan.PlanID + `"}`,
		`{"qid":"bq3","choice":"A","planId":"` + plan.PlanID + `"}`,
	} {
		rec := quizDo(r, http.MethodPost, "/api/blog/quiz/answer", body, cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("answer %s = %d: %s", body, rec.Code, rec.Body.String())
		}
	}

	userDB, err := sql.Open(gosqlite.DriverName, quizTestDSN(userPath))
	if err != nil {
		t.Fatalf("open user db: %v", err)
	}
	t.Cleanup(func() { _ = userDB.Close() })
	if _, err := userDB.Exec(`UPDATE quiz_srs_cards SET due_at = ?`, time.Now().Unix()-3600); err != nil {
		t.Fatalf("force overdue: %v", err)
	}

	rampPath := "/api/blog/quiz/plans/" + plan.PlanID + "/ramp-restart"
	startRec := quizDo(r, http.MethodPost, rampPath, `{"days":3}`, cookie)
	if startRec.Code != http.StatusOK {
		t.Fatalf("ramp-restart days=3 = %d: %s", startRec.Code, startRec.Body.String())
	}
	var started dto.QuizPlanRampRestartResp
	if err := json.Unmarshal(startRec.Body.Bytes(), &started); err != nil {
		t.Fatalf("decode ramp-restart: %v", err)
	}
	if !started.Plan.RampEnabled || started.Plan.RampDays != 3 || started.Plan.RampDailyReviewCap != 5 || started.Plan.RampEndYmd == "" {
		t.Fatalf("started ramp plan = %+v, want enabled/3/5/end", started.Plan)
	}
	if started.Redistributed != 2 || len(started.PerDay) != 3 || started.PerDay[0] != 1 || started.PerDay[1] != 1 || started.PerDay[2] != 1 {
		t.Fatalf("started ramp = redistributed %d perDay %v, want 2/[1 1 1]", started.Redistributed, started.PerDay)
	}

	cancelRec := quizDo(r, http.MethodPost, rampPath, `{"cancel":true}`, cookie)
	if cancelRec.Code != http.StatusOK {
		t.Fatalf("ramp-restart cancel = %d: %s", cancelRec.Code, cancelRec.Body.String())
	}
	var cancelled dto.QuizPlanRampRestartResp
	if err := json.Unmarshal(cancelRec.Body.Bytes(), &cancelled); err != nil {
		t.Fatalf("decode ramp cancel: %v", err)
	}
	if cancelled.Redistributed != 0 || cancelled.Plan.RampEnabled || cancelled.Plan.RampDailyReviewCap != 0 || cancelled.Plan.RampEndYmd != "" {
		t.Fatalf("cancelled ramp = redistributed %d plan %+v, want 0/disabled", cancelled.Redistributed, cancelled.Plan)
	}
}

// TestBlogQuizV2PlanAnalyticsWindowOverHTTP pins GET /plans/:id/analytics?days=:
// days=0 returns the all-history window (windowDays + earliestDayYmd), the default is 14,
// days=30 is 30, and invalid/negative values fall back to 14.
//
// TestBlogQuizV2PlanAnalyticsWindowOverHTTP 钉住 GET /plans/:id/analytics?days=：
// days=0 返回全部历史窗口（windowDays + earliestDayYmd），默认 14，days=30 为 30，
// 非法或负值回退 14。
func TestBlogQuizV2PlanAnalyticsWindowOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	t.Cleanup(quizGateLimiter.reset)

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)
	r, _, _ := newQuizTestServer(t, []string{quizTestPassphrase}, bankPath)

	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d: %s", authRec.Code, authRec.Body.String())
	}
	cookie := quizSessionCookie(t, authRec)

	planRec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans",
		`{"name":"窗口计划","scope":{"banks":[],"subjects":[],"chapters":[]},"dailyNew":2,"dailyReview":2,"setActive":true}`, cookie)
	if planRec.Code != http.StatusOK {
		t.Fatalf("create plan = %d: %s", planRec.Code, planRec.Body.String())
	}
	var plan dto.QuizPlanDTO
	_ = json.Unmarshal(planRec.Body.Bytes(), &plan)

	ansRec := quizDo(r, http.MethodPost, "/api/blog/quiz/answer",
		`{"qid":"bq1","choice":"B","planId":"`+plan.PlanID+`"}`, cookie)
	if ansRec.Code != http.StatusOK {
		t.Fatalf("answer = %d: %s", ansRec.Code, ansRec.Body.String())
	}

	cases := []struct {
		query      string
		wantWindow int
	}{
		{"?days=0", 1},
		{"", 14},
		{"?days=14", 14},
		{"?days=30", 30},
		{"?days=abc", 14},
		{"?days=-5", 14},
	}
	for _, tc := range cases {
		rec := quizDo(r, http.MethodGet, "/api/blog/quiz/plans/"+plan.PlanID+"/analytics"+tc.query, "", cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("analytics%s = %d: %s", tc.query, rec.Code, rec.Body.String())
		}
		var an dto.QuizPlanAnalyticsDTO
		if err := json.Unmarshal(rec.Body.Bytes(), &an); err != nil {
			t.Fatalf("decode analytics%s: %v", tc.query, err)
		}
		if an.WindowDays != tc.wantWindow || len(an.Trend14d) != tc.wantWindow {
			t.Fatalf("analytics%s = windowDays %d trend %d, want %d/%d",
				tc.query, an.WindowDays, len(an.Trend14d), tc.wantWindow, tc.wantWindow)
		}
		if tc.query == "?days=0" {
			if an.EarliestDayYmd == "" || len(an.EarliestDayYmd) != 10 {
				t.Fatalf("analytics?days=0 earliestDayYmd = %q, want YYYY-MM-DD", an.EarliestDayYmd)
			}
		}
	}
	if rec := quizDo(r, http.MethodGet, "/api/blog/quiz/plans/missing/analytics?days=0", "", cookie); rec.Code != http.StatusNotFound {
		t.Fatalf("missing analytics = %d, want 404", rec.Code)
	}
}

// TestBlogQuizV2AIDiagnosisStuckPointOverHTTP pins stuckPoint passthrough on both the JSON and
// SSE branches of POST /questions/ai-diagnosis: a non-empty stuck point reaches the prompt,
// bypasses the baseline cache read and write, and never overwrites the stored baseline.
//
// TestBlogQuizV2AIDiagnosisStuckPointOverHTTP 钉住 POST /questions/ai-diagnosis 的 JSON 与 SSE
// 两条分支都透传 stuckPoint：非空卡点进入 Prompt、跳过基准缓存的读写，且绝不覆盖已存基准诊断。
func TestBlogQuizV2AIDiagnosisStuckPointOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	quizAIExplainLimiter.reset()
	quizQuestionAILimiter.reset()
	t.Cleanup(func() {
		quizGateLimiter.reset()
		quizAIExplainLimiter.reset()
		quizQuestionAILimiter.reset()
	})

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)

	var (
		mu       sync.Mutex
		bodies   []string
		upstream int32
	)
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		n := atomic.AddInt32(&upstream, 1)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		payload, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{
				"delta": map[string]any{"content": "### 错因诊断\n诊断正文#" + strconv.Itoa(int(n))},
			}},
		})
		_, _ = w.Write([]byte("data: " + string(payload) + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer mockAI.Close()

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
	aiOn := true
	container.Config().AI = config.AISettings{
		Enabled: &aiOn,
		Routes: []config.AIRouteSetting{
			{Name: "diag-stuck-mock", BaseURL: mockAI.URL, APIKey: "sk-test", Model: "deepseek-chat"},
		},
	}
	svc := service.NewQuizV2Service(&container.Config().Blog, "quiz-test-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	svcs.QuizV2Service = svc
	r := gin.New()
	registerBlogQuizV2APIRoutes(r, container)

	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d: %s", authRec.Code, authRec.Body.String())
	}
	cookie := quizSessionCookie(t, authRec)

	ansRec := quizDo(r, http.MethodPost, "/api/blog/quiz/answer",
		`{"qid":"bq1","choice":"B","elapsedMs":4200}`, cookie)
	if ansRec.Code != http.StatusOK {
		t.Fatalf("answer = %d: %s", ansRec.Code, ansRec.Body.String())
	}

	lastUserPrompt := func() string {
		mu.Lock()
		defer mu.Unlock()
		if len(bodies) == 0 {
			return ""
		}
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal([]byte(bodies[len(bodies)-1]), &req); err != nil {
			return ""
		}
		for i := len(req.Messages) - 1; i >= 0; i-- {
			if req.Messages[i].Role == "user" {
				return req.Messages[i].Content
			}
		}
		return ""
	}
	diagPath := "/api/blog/quiz/questions/ai-diagnosis"

	stuck1 := quizDo(r, http.MethodPost, diagPath,
		`{"qid":"bq1","stuckPoint":"分不清牙釉质与牙本质"}`, cookie)
	if stuck1.Code != http.StatusOK {
		t.Fatalf("stuck diagnosis = %d: %s", stuck1.Code, stuck1.Body.String())
	}
	var d1 dto.QuizAIDiagnosisResp
	if err := json.Unmarshal(stuck1.Body.Bytes(), &d1); err != nil {
		t.Fatalf("decode stuck diagnosis: %v", err)
	}
	if d1.Cached || !strings.Contains(d1.Content, "诊断正文#1") {
		t.Fatalf("stuck diagnosis = %+v, want uncached 诊断正文#1", d1)
	}
	if atomic.LoadInt32(&upstream) != 1 || !strings.Contains(lastUserPrompt(), "<user_stuck_point>") || !strings.Contains(lastUserPrompt(), "分不清牙釉质与牙本质") {
		t.Fatalf("stuck diagnosis upstream calls=%d prompt=%s", upstream, lastUserPrompt())
	}

	plain1 := quizDo(r, http.MethodPost, diagPath, `{"qid":"bq1"}`, cookie)
	if plain1.Code != http.StatusOK {
		t.Fatalf("plain diagnosis = %d: %s", plain1.Code, plain1.Body.String())
	}
	var d2 dto.QuizAIDiagnosisResp
	_ = json.Unmarshal(plain1.Body.Bytes(), &d2)
	if d2.Cached || !strings.Contains(d2.Content, "诊断正文#2") || atomic.LoadInt32(&upstream) != 2 {
		t.Fatalf("plain diagnosis = %+v calls=%d, want uncached 诊断正文#2 / 2", d2, upstream)
	}
	if strings.Contains(lastUserPrompt(), "<user_stuck_point>") {
		t.Fatalf("plain diagnosis prompt unexpectedly carried a stuck point: %s", lastUserPrompt())
	}

	plainHit := quizDo(r, http.MethodPost, diagPath, `{"qid":"bq1"}`, cookie)
	var d3 dto.QuizAIDiagnosisResp
	_ = json.Unmarshal(plainHit.Body.Bytes(), &d3)
	if !d3.Cached || !strings.Contains(d3.Content, "诊断正文#2") || atomic.LoadInt32(&upstream) != 2 {
		t.Fatalf("plain cache hit = %+v calls=%d, want cached 诊断正文#2 / 2", d3, upstream)
	}

	stuck2 := quizDo(r, http.MethodPost, diagPath,
		`{"qid":"bq1","stuckPoint":"总把选项B和A搞混"}`, cookie)
	var d4 dto.QuizAIDiagnosisResp
	_ = json.Unmarshal(stuck2.Body.Bytes(), &d4)
	if d4.Cached || !strings.Contains(d4.Content, "诊断正文#3") || atomic.LoadInt32(&upstream) != 3 {
		t.Fatalf("second stuck diagnosis = %+v calls=%d, want uncached 诊断正文#3 / 3", d4, upstream)
	}
	if !strings.Contains(lastUserPrompt(), "总把选项B和A搞混") {
		t.Fatalf("second stuck diagnosis prompt missing stuck point: %s", lastUserPrompt())
	}
	plainAgain := quizDo(r, http.MethodPost, diagPath, `{"qid":"bq1"}`, cookie)
	var d5 dto.QuizAIDiagnosisResp
	_ = json.Unmarshal(plainAgain.Body.Bytes(), &d5)
	if !d5.Cached || !strings.Contains(d5.Content, "诊断正文#2") || atomic.LoadInt32(&upstream) != 3 {
		t.Fatalf("baseline after stuck diagnosis = %+v calls=%d, want cached 诊断正文#2 / 3", d5, upstream)
	}

	quizQuestionAILimiter.reset()
	streamStuck := quizDo(r, http.MethodPost, diagPath+"?stream=1",
		`{"qid":"bq1","stuckPoint":"牙本质小管方向记反了"}`, cookie)
	if streamStuck.Code != http.StatusOK {
		t.Fatalf("stream stuck diagnosis = %d: %s", streamStuck.Code, streamStuck.Body.String())
	}
	if ct := streamStuck.Header().Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("stream stuck diagnosis content type = %q", ct)
	}
	sb := streamStuck.Body.String()
	if !strings.Contains(sb, `"type":"done"`) || !strings.Contains(sb, `"cached":false`) || !strings.Contains(sb, "诊断正文#4") {
		t.Fatalf("stream stuck diagnosis body = %s", sb)
	}
	if atomic.LoadInt32(&upstream) != 4 || !strings.Contains(lastUserPrompt(), "牙本质小管方向记反了") {
		t.Fatalf("stream stuck diagnosis calls=%d prompt=%s", upstream, lastUserPrompt())
	}

	streamHit := quizDo(r, http.MethodPost, diagPath+"?stream=1", `{"qid":"bq1"}`, cookie)
	if streamHit.Code != http.StatusOK {
		t.Fatalf("stream plain diagnosis = %d: %s", streamHit.Code, streamHit.Body.String())
	}
	hb := streamHit.Body.String()
	if !strings.Contains(hb, `"type":"done"`) || !strings.Contains(hb, `"cached":true`) || !strings.Contains(hb, "诊断正文#2") {
		t.Fatalf("stream plain cache hit body = %s", hb)
	}
	if atomic.LoadInt32(&upstream) != 4 {
		t.Fatalf("stream plain cache hit called upstream: calls=%d", upstream)
	}
}

// TestBlogQuizV2AIExplainAndDiagnosisLimiterIndependentOverHTTP pins the split between the
// explanation and diagnosis rate limiters: exhausting one endpoint's 3/min budget must never
// cause the other endpoint to answer 429.
//
// TestBlogQuizV2AIExplainAndDiagnosisLimiterIndependentOverHTTP 钉住讲解与诊断限流器的拆分：
// 耗尽任一端点每分钟 3 次的预算，绝不应让另一端点回答 429。
func TestBlogQuizV2AIExplainAndDiagnosisLimiterIndependentOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	quizAIExplainLimiter.reset()
	quizQuestionAILimiter.reset()
	t.Cleanup(func() {
		quizGateLimiter.reset()
		quizAIExplainLimiter.reset()
		quizQuestionAILimiter.reset()
	})

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)
	r, _, _ := newQuizTestServer(t, []string{quizTestPassphrase}, bankPath)

	authRec := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth = %d: %s", authRec.Code, authRec.Body.String())
	}
	cookie := quizSessionCookie(t, authRec)

	explainPath := "/api/blog/quiz/questions/ai-explain"
	diagPath := "/api/blog/quiz/questions/ai-diagnosis"

	for i := 0; i < quizQuestionAIExplainLimit; i++ {
		rec := quizDo(r, http.MethodPost, explainPath, `{"qid":"bq1"}`, cookie)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("explain call %d = %d, want 503: %s", i+1, rec.Code, rec.Body.String())
		}
	}
	if rec := quizDo(r, http.MethodPost, explainPath, `{"qid":"bq1"}`, cookie); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("explain over budget = %d, want 429: %s", rec.Code, rec.Body.String())
	}
	if rec := quizDo(r, http.MethodPost, diagPath, `{"qid":"bq1"}`, cookie); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("diagnosis after explain exhausted = %d, want 503 (independent limiter): %s", rec.Code, rec.Body.String())
	}

	quizAIExplainLimiter.reset()
	quizQuestionAILimiter.reset()
	for i := 0; i < quizQuestionAIExplainLimit; i++ {
		rec := quizDo(r, http.MethodPost, diagPath, `{"qid":"bq1"}`, cookie)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("diagnosis call %d = %d, want 503: %s", i+1, rec.Code, rec.Body.String())
		}
	}
	if rec := quizDo(r, http.MethodPost, diagPath, `{"qid":"bq1"}`, cookie); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("diagnosis over budget = %d, want 429: %s", rec.Code, rec.Body.String())
	}
	if rec := quizDo(r, http.MethodPost, explainPath, `{"qid":"bq1"}`, cookie); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("explain after diagnosis exhausted = %d, want 503 (independent limiter): %s", rec.Code, rec.Body.String())
	}
}

// TestBlogQuizV2CustomBankAIExplainProfileScopeOverHTTP pins custom-bank AI explanations over
// HTTP: GET never serves a shared cache row for c_* questions, POST generates only for the owner
// without writing the shared cache, and another profile gets 404 on both JSON and SSE.
//
// TestBlogQuizV2CustomBankAIExplainProfileScopeOverHTTP 通过 HTTP 钉住自定义题库 AI 讲解：
// GET 绝不为 c_* 题返回共享缓存，POST 只为题目主人生成且不写共享缓存，其他档案在 JSON 与 SSE
// 两条路径都得到 404。
func TestBlogQuizV2CustomBankAIExplainProfileScopeOverHTTP(t *testing.T) {
	quizGateLimiter.reset()
	quizAIExplainLimiter.reset()
	quizQuestionAILimiter.reset()
	t.Cleanup(func() {
		quizGateLimiter.reset()
		quizAIExplainLimiter.reset()
		quizQuestionAILimiter.reset()
	})

	bankPath := filepath.Join(t.TempDir(), "quiz-bank.sqlite3")
	quizTestSeedBank(t, bankPath)

	var upstream int32
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		atomic.AddInt32(&upstream, 1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"自定义题库讲解正文"}}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer mockAI.Close()

	gin.SetMode(gin.TestMode)
	share := new(mocks.MockShareService)
	share.On("GetBlogNav", mock.Anything, mock.Anything).Return(nil, nil)
	svcs := &app.Services{ShareService: share}
	container := app.NewTestApp(svcs)
	enabled := true
	limit := 3
	selfVerify := false
	container.Config().Blog.Enabled = &enabled
	container.Config().Blog.QuizPassphrases = []string{quizTestPassphrase, "second-pass"}
	container.Config().Blog.QuizBankPath = bankPath
	container.Config().Blog.QuizUserDBPath = filepath.Join(t.TempDir(), "quiz-user.sqlite3")
	container.Config().Blog.QuizCustomBankLimit = &limit
	container.Config().Blog.QuizAISelfVerify = &selfVerify
	aiOn := true
	container.Config().AI = config.AISettings{
		Enabled: &aiOn,
		Routes: []config.AIRouteSetting{
			{Name: "custom-explain-mock", BaseURL: mockAI.URL, APIKey: "sk-test", Model: "deepseek-chat"},
		},
	}
	svc := service.NewQuizV2Service(&container.Config().Blog, "quiz-test-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	svcs.QuizV2Service = svc
	r := gin.New()
	registerBlogQuizV2APIRoutes(r, container)

	auth1 := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"`+quizTestPassphrase+`"}`, nil)
	if auth1.Code != http.StatusOK {
		t.Fatalf("auth1 = %d: %s", auth1.Code, auth1.Body.String())
	}
	cookie1 := quizSessionCookie(t, auth1)
	auth2 := quizDo(r, http.MethodPost, "/api/blog/quiz/auth", `{"passphrase":"second-pass"}`, nil)
	if auth2.Code != http.StatusOK {
		t.Fatalf("auth2 = %d: %s", auth2.Code, auth2.Body.String())
	}
	cookie2 := quizSessionCookie(t, auth2)

	prevRec := quizDo(r, http.MethodPost, "/api/blog/quiz/custom-banks/preview",
		`{"source":"text","name":"私有题库","rawText":"1. 自定义题一？\nA. 甲\nB. 乙\n答案：A\n\n2. 自定义题二？\nA. 甲\nB. 乙\n答案：B\n"}`, cookie1)
	if prevRec.Code != http.StatusOK {
		t.Fatalf("preview = %d: %s", prevRec.Code, prevRec.Body.String())
	}
	var prev dto.QuizCustomImportPreviewResp
	if err := json.Unmarshal(prevRec.Body.Bytes(), &prev); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	commitRec := quizDo(r, http.MethodPost, "/api/blog/quiz/custom-banks/import",
		`{"previewToken":"`+prev.PreviewToken+`","name":"私有题库"}`, cookie1)
	if commitRec.Code != http.StatusOK {
		t.Fatalf("commit = %d: %s", commitRec.Code, commitRec.Body.String())
	}
	var committed dto.QuizCustomImportCommitResp
	if err := json.Unmarshal(commitRec.Body.Bytes(), &committed); err != nil {
		t.Fatalf("decode commit: %v", err)
	}
	qPageRec := quizDo(r, http.MethodGet, "/api/blog/quiz/questions?bank="+committed.Bank.BankKey, "", cookie1)
	var qPage dto.QuizQuestionsResp
	if err := json.Unmarshal(qPageRec.Body.Bytes(), &qPage); err != nil {
		t.Fatalf("decode custom questions: %v", err)
	}
	if len(qPage.Questions) != 2 {
		t.Fatalf("custom questions len = %d, want 2", len(qPage.Questions))
	}
	customQID := qPage.Questions[0].QID
	if !strings.HasPrefix(customQID, "c_") {
		t.Fatalf("custom qid = %q, want c_ prefix", customQID)
	}

	for _, ck := range []*http.Cookie{cookie1, cookie2} {
		rec := quizDo(r, http.MethodGet, "/api/blog/quiz/questions/ai-explain?qid="+customQID, "", ck)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET custom ai-explain = %d: %s", rec.Code, rec.Body.String())
		}
		var miss struct {
			QID     string `json:"qid"`
			Cached  bool   `json:"cached"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &miss); err != nil {
			t.Fatalf("decode custom GET miss: %v", err)
		}
		if miss.QID != customQID || miss.Cached || miss.Content != "" {
			t.Fatalf("custom GET ai-explain = %+v, want cached=false without content", miss)
		}
	}

	postRec := quizDo(r, http.MethodPost, "/api/blog/quiz/questions/ai-explain",
		`{"qid":"`+customQID+`"}`, cookie1)
	if postRec.Code != http.StatusOK {
		t.Fatalf("POST custom ai-explain = %d: %s", postRec.Code, postRec.Body.String())
	}
	var explained dto.QuizQuestionAIExplainResp
	if err := json.Unmarshal(postRec.Body.Bytes(), &explained); err != nil {
		t.Fatalf("decode custom explain: %v", err)
	}
	if explained.Content != "自定义题库讲解正文" || explained.Cached || explained.QID != customQID {
		t.Fatalf("custom explain = %+v", explained)
	}
	if atomic.LoadInt32(&upstream) != 1 {
		t.Fatalf("custom explain upstream calls = %d, want 1", upstream)
	}

	streamRec := quizDo(r, http.MethodPost, "/api/blog/quiz/questions/ai-explain?stream=1",
		`{"qid":"`+customQID+`"}`, cookie1)
	if streamRec.Code != http.StatusOK {
		t.Fatalf("stream custom ai-explain = %d: %s", streamRec.Code, streamRec.Body.String())
	}
	if !strings.Contains(streamRec.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream custom ai-explain content type = %q", streamRec.Header().Get("Content-Type"))
	}
	if body := streamRec.Body.String(); !strings.Contains(body, `"type":"done"`) || !strings.Contains(body, "自定义题库讲解正文") {
		t.Fatalf("stream custom ai-explain body = %s", body)
	}
	if atomic.LoadInt32(&upstream) != 2 {
		t.Fatalf("stream custom explain upstream calls = %d, want 2", upstream)
	}

	quizAIExplainLimiter.reset()
	for _, query := range []string{"", "?stream=1"} {
		rec := quizDo(r, http.MethodPost, "/api/blog/quiz/questions/ai-explain"+query,
			`{"qid":"`+customQID+`"}`, cookie2)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("foreign custom ai-explain%s = %d, want 404: %s", query, rec.Code, rec.Body.String())
		}
	}
	if atomic.LoadInt32(&upstream) != 2 {
		t.Fatalf("foreign profile must not call upstream: calls = %d, want 2", upstream)
	}
}

// TestQuizV2StaticAssetsPrecompressedAndExternalCSS pins the static-asset contract:
// quiz.css / quiz.js / quiz-guest.js are content-hashed, gzip-precompressed, ETag/304 capable,
// zero-copy on HEAD, and the workbench HTML links quiz.css from <head> instead of inlining 141 KB.
//
// TestQuizV2StaticAssetsPrecompressedAndExternalCSS 钉住静态资源契约：内容哈希、预压缩 gzip、
// ETag/304、HEAD 零拷贝，以及工作台 HTML 外链 quiz.css 而不再内联 141KB 样式。
func TestQuizV2StaticAssetsPrecompressedAndExternalCSS(t *testing.T) {
	quizGateLimiter.reset()
	r, _ := newQuizTestEngine(t, nil)

	assets := []struct {
		path  string
		ctype string
		ver   string
		raw   []byte
	}{
		{"/blog/quiz.css", "text/css", quizCSSVer, []byte(minifyCSS(blogQuizV2CSS))},
		{"/blog/quiz.js", "javascript", blogQuizV2AssetVer, []byte(blogQuizV2Script)},
		{"/blog/quiz-guest.js", "javascript", quizGuestAssetVer, []byte(blogQuizV2GuestScript)},
	}
	for _, a := range assets {
		req := httptest.NewRequest(http.MethodGet, a.path, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", a.path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, a.ctype) {
			t.Errorf("GET %s Content-Type = %q, want %q", a.path, ct, a.ctype)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
			t.Errorf("GET %s Cache-Control = %q", a.path, cc)
		}
		if vary := strings.ToLower(rec.Header().Get("Vary")); !strings.Contains(vary, "accept-encoding") {
			t.Errorf("GET %s Vary = %q, want Accept-Encoding", a.path, rec.Header().Get("Vary"))
		}
		if ce := rec.Header().Get("Content-Encoding"); ce != "gzip" {
			t.Errorf("GET %s Content-Encoding = %q, want gzip", a.path, ce)
		}
		etag := rec.Header().Get("ETag")
		if etag == "" || !strings.Contains(etag, a.ver) {
			t.Errorf("GET %s ETag = %q, want it to carry %s", a.path, etag, a.ver)
		}
		zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
		if err != nil {
			t.Fatalf("GET %s gzip reader: %v", a.path, err)
		}
		plain, err := io.ReadAll(zr)
		_ = zr.Close()
		if err != nil {
			t.Fatalf("GET %s gunzip: %v", a.path, err)
		}
		if !bytes.Equal(plain, a.raw) {
			t.Errorf("GET %s gunzipped body differs from source (%d vs %d bytes)", a.path, len(plain), len(a.raw))
		}
		if len(rec.Body.Bytes()) >= len(a.raw) {
			t.Errorf("GET %s gzip body %d is not smaller than raw %d", a.path, rec.Body.Len(), len(a.raw))
		}
		t.Logf("%s raw=%d gzip=%d", a.path, len(a.raw), rec.Body.Len())

		req304 := httptest.NewRequest(http.MethodGet, a.path, nil)
		req304.Header.Set("Accept-Encoding", "gzip")
		req304.Header.Set("If-None-Match", etag)
		rec304 := httptest.NewRecorder()
		r.ServeHTTP(rec304, req304)
		if rec304.Code != http.StatusNotModified {
			t.Errorf("GET %s If-None-Match = %d, want 304", a.path, rec304.Code)
		}
		if rec304.Body.Len() != 0 {
			t.Errorf("GET %s 304 body = %d bytes, want 0", a.path, rec304.Body.Len())
		}

		reqHead := httptest.NewRequest(http.MethodHead, a.path, nil)
		reqHead.Header.Set("Accept-Encoding", "gzip")
		recHead := httptest.NewRecorder()
		r.ServeHTTP(recHead, reqHead)
		if recHead.Code != http.StatusOK {
			t.Errorf("HEAD %s = %d, want 200", a.path, recHead.Code)
		}
		if recHead.Body.Len() != 0 {
			t.Errorf("HEAD %s body = %d bytes, want zero-copy 0", a.path, recHead.Body.Len())
		}
		if cl := recHead.Header().Get("Content-Length"); cl != strconv.Itoa(rec.Body.Len()) {
			t.Errorf("HEAD %s Content-Length = %q, want %d", a.path, cl, rec.Body.Len())
		}
		if headETag := recHead.Header().Get("ETag"); headETag != etag {
			t.Errorf("HEAD %s ETag = %q, want %q", a.path, headETag, etag)
		}
	}

	page := quizDo(r, http.MethodGet, "/blog/quiz", "", nil)
	if page.Code != http.StatusOK {
		t.Fatalf("GET /blog/quiz = %d, want 200", page.Code)
	}
	body := page.Body.String()
	link := `<link rel="stylesheet" href="/blog/quiz.css?v=` + quizCSSVer + `">`
	linkIdx := strings.Index(body, link)
	headEnd := strings.Index(body, "</head>")
	if linkIdx < 0 || headEnd < 0 || linkIdx > headEnd {
		t.Fatalf("workbench page must link quiz.css before </head> (link=%d headEnd=%d)", linkIdx, headEnd)
	}
	for _, inlineMarker := range []string{".qz-imm-top{", ".qz-tree{", ".qz-sheetp{"} {
		if strings.Contains(body, inlineMarker) {
			t.Errorf("workbench page still inlines quiz CSS marker %q", inlineMarker)
		}
	}
	if !strings.Contains(body, `<script defer src="/blog/quiz.js?v=`+blogQuizV2AssetVer+`"></script>`) {
		t.Errorf("workbench page does not carry the content-hashed quiz.js URL")
	}
}

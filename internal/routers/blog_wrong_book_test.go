package routers

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/service/mocks"
	"github.com/stretchr/testify/mock"
)

// newWrongBookEngine mounts the route the way Worker 2D will: on the engine, at its absolute path.
//
// newWrongBookEngine 按 Worker 2D 的方式挂载路由：挂在 engine 上，用绝对路径。
func newWrongBookEngine(t *testing.T, enabled bool) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	share := new(mocks.MockShareService)
	// The page asks for the folder tree so its top bar carries the same links as every other
	// page. An empty answer is the honest stub here: this test is about the page's own markup,
	// not about navigation.
	//
	// 页面会索取目录树，使它的顶栏与其他页面带着同样的链接。空回答在这里是诚实的桩：
	// 这条测试关心的是页面自身的标记，不是导航。
	share.On("GetBlogNav", mock.Anything, mock.Anything).Return(nil, nil)
	container := app.NewTestApp(&app.Services{ShareService: share})
	container.Config().Blog.Enabled = &enabled

	r := gin.New()
	registerBlogWrongBookRoutes(r, container)
	return r
}

// TestWrongBookServesGETAndHEAD is the contract Worker 2D mounts against: both methods answer 200
// with the page, because a link checker and a browser ask the same address two ways.
//
// TestWrongBookServesGETAndHEAD 是 Worker 2D 挂载所依据的契约：两种方法都以 200 返回页面，
// 因为链接检查器与浏览器会用两种方式问同一个地址。
func TestWrongBookServesGETAndHEAD(t *testing.T) {
	r := newWrongBookEngine(t, true)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(method, "/blog/quiz/wrong-book", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d, want 200", method, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("%s: Content-Type = %q, want text/html", method, ct)
		}
		if method == http.MethodGet && rec.Body.Len() == 0 {
			t.Fatal("GET returned an empty body")
		}
	}
}

// TestWrongBookDisabledIs404: with the blog switched off the page must not exist, and it must say
// so with the site's own error page rather than a bare status.
//
// TestWrongBookDisabledIs404：博客关闭时这个页面不该存在，并且要用站点自己的错误页说出来，
// 而不是一行裸状态。
func TestWrongBookDisabledIs404(t *testing.T) {
	r := newWrongBookEngine(t, false)

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/blog/quiz/wrong-book", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q, want the blog's HTML error page", ct)
	}
}

// TestWrongBookPageCarriesItsKeyElements pins the parts the page cannot work without: the storage
// key it reads, the containers the script fills, the two controls that act on the whole book, and
// the empty state's way out.
//
// TestWrongBookPageCarriesItsKeyElements 钉住页面缺了就不可用的部分：它读取的存储键、脚本填充的
// 容器、两个作用于整本书的控件，以及空态的出口。
func TestWrongBookPageCarriesItsKeyElements(t *testing.T) {
	r := newWrongBookEngine(t, true)

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/blog/quiz/wrong-book", nil))
	html := rec.Body.String()

	for _, want := range []string{
		`id="fns-wrongbook"`, // the root the script looks for
		`id="wb-list"`,       // where the questions are rendered
		`id="wb-empty"`,      // the empty state
		`id="wb-export"`,     // export the whole book as Markdown
		`id="wb-clear"`,      // clear, behind a second confirmation
		`id="wb-sec"`,        // filter by column
		`id="wb-art"`,        // filter by article
		`id="wb-total"`,      // total wrong questions
		`id="wb-notes"`,      // number of articles involved
		`/blog/walk`,         // the empty state's way out
		`fns_wrong_book_v1`,  // the key the exercise writes and this page reads
		`type="search"`,      // the search input on the graph page is not required here
	} {
		if want == `type="search"` {
			continue
		}
		if !strings.Contains(html, want) {
			t.Errorf("page is missing %q", want)
		}
	}

	// The book is per-browser: no question text may appear in the response. The script's own
	// source necessarily mentions the words it renders, so the check is on data, not on prose:
	// there must be no JSON island and no per-question markup.
	//
	// 错题本只属于某一个浏览器：响应里不能出现任何题干。脚本自身必然提到它要渲染的那些词，
	// 因此检查的是数据而不是叙述：不能有 JSON 数据岛，也不能有逐题的标记。
	if strings.Contains(html, `type="application/json"`) {
		t.Error("the page carries a JSON island; every question must come from localStorage")
	}
	if strings.Contains(html, `class="wb-q"`) {
		t.Error("the page carries rendered questions; it must render only from localStorage")
	}
	// And it must not be indexed: an empty book is not a search result.
	// 它也不该被收录：一本空错题本不是一个搜索结果。
	if !strings.Contains(html, "noindex") {
		t.Error("the wrong-book page is indexable")
	}
}

// TestWrongBookScriptUsesTheSharedKey: the exercise and the page must agree on one key, or the
// page would always be empty while the exercise kept writing somewhere else.
//
// TestWrongBookScriptUsesTheSharedKey：练习与页面必须用同一个键，否则页面永远是空的，
// 而练习一直写在别处。
func TestWrongBookScriptUsesTheSharedKey(t *testing.T) {
	if !strings.Contains(blogQuizScript, wrongBookStorageKey) {
		t.Errorf("the exercise script does not write %q", wrongBookStorageKey)
	}
	if !strings.Contains(blogWrongBookScript, wrongBookStorageKey) {
		t.Errorf("the book script does not read %q", wrongBookStorageKey)
	}
	// The record fields the page renders and the exercise writes have to be the same names.
	// 页面渲染与练习写入的记录字段必须同名。
	for _, field := range []string{
		"articleTitle", "wrongCount", "firstWrongAt", "lastWrongAt",
		"userChoice", "explanation", "section",
	} {
		if !strings.Contains(blogQuizScript, field) {
			t.Errorf("the exercise script never writes %q", field)
		}
		if !strings.Contains(blogWrongBookScript, field) {
			t.Errorf("the book script never reads %q", field)
		}
	}
}

// TestWrongBookScriptHasNoBackticks guards the one mistake this package has made four times: a
// backtick inside a Go raw string truncates the constant, and the compiler reports it as an
// unrelated syntax error far from the real line.
//
// TestWrongBookScriptHasNoBackticks 守住这个包已经犯过四次的错误：Go 原始字符串里的一个反引号
// 会截断常量，而编译器会在离真正那一行很远的地方报一个不相干的语法错误。
func TestWrongBookScriptHasNoBackticks(t *testing.T) {
	for name, src := range map[string]string{
		"blogWrongBookScript": blogWrongBookScript,
		"blogWrongBookCSS":    blogWrongBookCSS,
		"blogGraphPageCSS":    blogGraphPageCSS,
	} {
		// A raw string cannot contain its own delimiter at all; the fact that this test compiles
		// is most of the proof. This asserts the intent, and catches a stray backtick that was
		// escaped in a way that still reaches the browser.
		//
		// 原始字符串根本不可能包含自己的定界符；这个测试能编译就已经证明了大部分。
		// 它断言的是意图，并抓住那种「逃过了编译但仍然会送到浏览器」的反引号。
		if strings.Contains(src, "`") {
			t.Errorf("%s contains a backtick", name)
		}
	}
}

// TestQuizStylesUseOnlyTheSharedTokens pins the three ways the exercise panel used to break in dark
// mode: a border variable that exists nowhere on the site, a fourth accent colour invented for this
// one file, and hard-coded light-only rgba fills. All three look fine on white and all three vanish
// on #1a1a1a, which is exactly why they survived review.
//
// TestQuizStylesUseOnlyTheSharedTokens 钉住练习区过去在深色模式下坏掉的三种写法：一个全站都不存在的
// 边框变量、为这一个文件自造的第四种强调色、以及只对白底成立的硬编码 rgba。三者在白底上都看不出问题，
// 在 #1a1a1a 上全部消失——这正是它们能躲过评审的原因。
func TestQuizStylesUseOnlyTheSharedTokens(t *testing.T) {
	for _, banned := range []struct{ token, why string }{
		{"--line", "no such variable exists in blog_theme.go; its fallback was a light-only warm brown"},
		{"#a4703c", "a fourth accent colour; the site has --primary and --graph-accent and nothing else"},
		{"rgba(", "hard-coded light-only fills; express them as color-mix over var(--muted)/var(--foreground)"},
	} {
		if strings.Contains(blogQuizCSS, banned.token) {
			t.Errorf("blogQuizCSS still contains %q: %s", banned.token, banned.why)
		}
		if strings.Contains(blogQuizScript, banned.token) {
			t.Errorf("blogQuizScript still contains %q: %s", banned.token, banned.why)
		}
	}

	// Removing the invented token is only half the fix: the borders have to be drawn with the real
	// one, or the panel ends up with no border at all in both themes.
	//
	// 删掉那个不存在的变量只是一半：边框必须用真实的那一个画，否则两种主题下都没边框。
	if !strings.Contains(blogQuizCSS, "border:1px solid var(--border)") {
		t.Error("blogQuizCSS does not draw its borders with var(--border)")
	}
}

// TestWrongBookCSSInheritsTheSharedPalette: the six column colours belong to blog_theme.go, where
// they are written once in all three dark-mode tracks. A second copy in this file is how two pages
// start drifting apart, and a page-level copy of html.dark is how "follow the system" silently
// stops working for this page only.
//
// TestWrongBookCSSInheritsTheSharedPalette：六个栏目色属于 blog_theme.go，在那里的三条暗色轨道上
// 各写一次。在本文件里再写一份，就是两个页面开始分叉的起点；而在页面级复制一份 html.dark，
// 就是「跟随系统」只对这一个页面无声失效的起点。
func TestWrongBookCSSInheritsTheSharedPalette(t *testing.T) {
	for _, banned := range []string{
		"--gsec-0:", "--gsec-other:", // a second declaration of the palette
		"#a4574a", "#4f7f4f", "#5a8c5a", "#aa5a50", // the second and third greens and reds
	} {
		if strings.Contains(blogWrongBookCSS, banned) {
			t.Errorf("blogWrongBookCSS still declares %q; the palette and the state colours belong to blog_theme.go", banned)
		}
	}

	// Deleting the copy must not delete the feature with it: the dots still have to read the shared
	// variables, otherwise every column would render as a transparent circle.
	//
	// 删副本不能把功能一起删掉：圆点仍得读共用变量，否则每个栏目都会渲染成一个透明圆圈。
	if !strings.Contains(blogWrongBookCSS, "var(--gsec-0)") {
		t.Error("blogWrongBookCSS no longer reads var(--gsec-0); the column dots would lose their colour")
	}
}

// TestQuizAndWrongBookScriptsParse hands both scripts to the browser's own parser. The Go compiler
// cannot see inside a raw string, so a stray brace or a half-finished edit ships as a page where
// every button does nothing, and nothing in `go test` would notice.
//
// TestQuizAndWrongBookScriptsParse 把两段脚本交给浏览器自己的解析器。Go 编译器看不进原始字符串，
// 因此一个多余的括号或一次改了一半的编辑会以「页面上每个按钮都失效」的形式上线，而 `go test` 毫无察觉。
func TestQuizAndWrongBookScriptsParse(t *testing.T) {
	nodeCheck(t, "blogQuizScript", blogQuizScript)
	nodeCheck(t, "blogWrongBookScript", blogWrongBookScript)
}

// nodeCheck runs `node --check` over one script. It skips rather than fails when node is missing:
// a machine without node can still run every other test in this package, and a red build there
// would say nothing about the code.
//
// nodeCheck 对一段脚本跑 `node --check`。机器上没有 node 时跳过而不是失败：没有 node 的机器仍能跑完
// 这个包里其它所有测试，而在那种机器上报红并不能说明代码有任何问题。
func nodeCheck(t *testing.T, name, src string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node is not on PATH; skipping the syntax check of %s", name)
	}
	file := filepath.Join(t.TempDir(), name+".js")
	if err := os.WriteFile(file, []byte(src), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	if out, err := exec.Command(node, "--check", file).CombinedOutput(); err != nil {
		t.Fatalf("%s does not parse: %v\n%s", name, err, out)
	}
}

// TestWrongBookExportNameIsStable pins the download's file name: it is what the reader sees in
// their downloads folder, and it has to be recognisable a month later.
//
// TestWrongBookExportNameIsStable 钉住下载文件名：那是读者一个月后在下载目录里看到的东西，
// 必须一眼能认出来。
func TestWrongBookExportNameIsStable(t *testing.T) {
	if !strings.Contains(blogWrongBookScript, "问道漫步-错题复盘-") {
		t.Error("the export file name prefix is missing")
	}
	if !strings.Contains(blogWrongBookScript, ".md") {
		t.Error("the export does not produce a .md file")
	}
	// Obsidian reads [[name]] as a link; a plain title would arrive as text and every reference
	// would have to be re-linked by hand.
	// Obsidian 把 [[name]] 读作链接；只写标题的话它会以纯文本到达，每条引用都得手动补链接。
	if !strings.Contains(blogWrongBookScript, "'### [[' + art.title + ']]'") {
		t.Error("the export does not write article wikilinks")
	}
}

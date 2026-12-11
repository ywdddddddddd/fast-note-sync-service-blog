package routers

// The HTTP-level regression against the real question bank.
//
// The service test proves QueryQuestions understands a tree node id. This one proves the whole
// wire path does: the browser's exact query string, the handler's parsing, the JSON shape the
// workbench reads, and the asset version on the page. That is the layer the shipped defect lived
// in — every unit was correct, and the reader still saw 「正在取题…」 forever.
//
// 对真实题库的 HTTP 层回归。
//
// 服务层测试证明 QueryQuestions 认得目录节点 id；这个证明整条线上路径都认得：浏览器发出的确切
// query string、处理器的解析、工作台读取的 JSON 形状，以及页面上引用的资源版本。
// 线上缺陷正是活在这一层——每个单元都对，读者却永远停在「正在取题…」。

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	"github.com/haierkeys/fast-note-sync-service/internal/service/mocks"
	"github.com/stretchr/testify/mock"
	"go.uber.org/zap"
)

// quizRealBankPath is the shipped bank, relative to internal/routers.
//
// quizRealBankPath 是上线题库的位置，相对于 internal/routers。
const quizRealBankPath = "../../storage/database/quiz-bank.sqlite3"

// newQuizRealBankEngine mounts the workbench routes against the real bank, with the gate off.
//
// The gate is off on purpose: this suite is about the query contract, and a cookie would only add
// a step that cannot fail in a way this test is meant to catch.
//
// newQuizRealBankEngine 用真实题库挂上工作台路由，门禁关闭。
//
// 门禁刻意关闭：这套测试关心的是查询契约，Cookie 只会多出一步，而它失败的方式并不是这个测试要抓的。
func newQuizRealBankEngine(t *testing.T) *gin.Engine {
	t.Helper()
	if _, err := os.Stat(quizRealBankPath); err != nil {
		t.Skipf("real bank not present at %s: %v", quizRealBankPath, err)
	}
	gin.SetMode(gin.TestMode)

	share := new(mocks.MockShareService)
	share.On("GetBlogNav", mock.Anything, mock.Anything).Return(nil, nil)

	svcs := &app.Services{ShareService: share}
	container := app.NewTestApp(svcs)
	enabled := true
	container.Config().Blog.Enabled = &enabled

	cfg := &container.Config().Blog
	cfg.QuizPassphrases = nil
	cfg.QuizBankPath = quizRealBankPath
	cfg.QuizUserDBPath = filepath.Join(t.TempDir(), "quiz-user.sqlite3")

	svc := service.NewQuizV2Service(cfg, "quiz-test-secret", zap.NewNop())
	t.Cleanup(func() { _ = svc.Close() })
	svcs.QuizV2Service = svc

	r := gin.New()
	blog := r.Group("")
	registerBlogQuizV2PageRoutes(blog, container)
	registerBlogQuizV2APIRoutes(r, container)
	return r
}

// TestQuizV2ChapterQuestionsOverHTTP is the exact request the workbench sends when a reader taps a
// chapter, for all three banks, plus the plan estimate and the asset version.
//
// TestQuizV2ChapterQuestionsOverHTTP 是读者点开章节时工作台发出的那个请求，覆盖三个库，
// 外加计划预估与资源版本。
func TestQuizV2ChapterQuestionsOverHTTP(t *testing.T) {
	r := newQuizRealBankEngine(t)

	// ── 1. mode=chapter with a tree node id returns questions, in every bank ─────────────
	// ── 1. mode=chapter 带目录节点 id，三个库都必须返回题目 ─────────────────────────────
	cases := []struct {
		bank    string
		chapter string
	}{
		{"kaoyan", "kaoyan:c:66002"},
		{"school", "school:c:15001"},
		{"assistant", "assistant:c:7001"},
	}
	for _, c := range cases {
		path := "/api/blog/quiz/questions?mode=chapter&bank=" + c.bank +
			"&chapter_id=" + c.chapter + "&limit=50&offset=0"
		rec := quizDo(r, http.MethodGet, path, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s answered %d: %s", path, rec.Code, rec.Body.String())
		}
		var out dto.QuizQuestionsResp
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: decode: %v", path, err)
		}
		if out.Total == 0 || len(out.Questions) == 0 {
			t.Errorf("%s returned total=%d questions=%d, want non-empty",
				path, out.Total, len(out.Questions))
		}
	}

	// ── 2. The plan estimate accepts a node id and counts the subject, not the bank ──────
	// ── 2. 计划预估接受节点 id，并且算的是学科而不是整库 ────────────────────────────────
	rec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans/estimate",
		`{"scope":{"subjects":["kaoyan:s:66"]}}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("estimate answered %d: %s", rec.Code, rec.Body.String())
	}
	var est struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &est); err != nil {
		t.Fatalf("estimate decode: %v", err)
	}
	if est.Count != 328 {
		t.Errorf("estimate {subjects:[kaoyan:s:66]} = %d, want 328", est.Count)
	}

	// ── 3. The page references the bumped, immutable-cached script ──────────────────────
	// ── 3. 页面引用的是递增后的、带 immutable 缓存的脚本 ────────────────────────────────
	page := quizDo(r, http.MethodGet, "/blog/quiz", "", nil)
	if page.Code != http.StatusOK {
		t.Fatalf("/blog/quiz answered %d", page.Code)
	}
	// 版本令牌从常量读，不写死：升版时只改一个地方。
	if want := "/blog/quiz.js?v=" + blogQuizV2AssetVer; !strings.Contains(page.Body.String(), want) {
		t.Errorf("/blog/quiz does not reference %s", want)
	}
}

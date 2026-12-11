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

	// ── 1b. The three new banks answer a level-3 chapter with its exact count ─────────────
	// ── 1b. 三个新库对 Level-3 章节返回确切题数 ────────────────────────────────────────
	//
	// The three banks added with the 150k library are three levels deep, so their chapters are
	// grandchildren of a root. Exact totals are pinned rather than "non-empty": a wrong
	// expansion (a level-2 node treated as a chapter, or a chapter value matched in the wrong
	// bank) still returns rows, and only the number catches it.
	//
	// 随 15 万题库一起加进来的三个库有三层，它们的章节是根节点的孙节点。这里钉确切题数而不是
	// 「非空」：错误的展开（把 Level-2 节点当成章节，或在错误的库里匹配章节值）仍会返回行，
	// 只有数字能抓住它。
	exact := []struct {
		bank, chapter string
		want          int
	}{
		{"final", "final:c:y1-3fae5d-45000", 18},
		{"practitioner", "practitioner:c:skill-1db16f-4001", 22},
		{"attending", "attending:c:basic-623155-3001", 96},
	}
	for _, c := range exact {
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
		if out.Total != c.want {
			t.Errorf("%s total = %d, want %d", c.chapter, out.Total, c.want)
		}
		for _, q := range out.Questions {
			if q.BankKey != c.bank {
				t.Errorf("%s returned %s from bank %q", c.chapter, q.QID, q.BankKey)
				break
			}
		}
	}

	// ── 1c. 整科 / 整年: a node with children is a whole range ───────────────────────────
	// ── 1c. 整科 / 整年：有子节点的节点就是一整个范围 ────────────────────────────────────
	//
	// openNode() sends only subject_id for a node that has children. That node has no column
	// of its own in quiz_questions, so the page can only be right if the server expands it.
	//
	// openNode() 对有子节点的节点只发 subject_id。这种节点在 quiz_questions 里没有自己的列，
	// 因此只有服务端把它展开，页面才可能对。
	whole := []struct {
		bank, subject string
		want          int
	}{
		{"final", "final:s:y1-cec62705", 780},
		{"practitioner", "practitioner:s:year-2008", 165},
		{"attending", "attending:s:basic-cced8ec5", 276},
	}
	for _, c := range whole {
		path := "/api/blog/quiz/questions?mode=chapter&bank=" + c.bank +
			"&subject_id=" + c.subject + "&limit=50&offset=0"
		rec := quizDo(r, http.MethodGet, path, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s answered %d: %s", path, rec.Code, rec.Body.String())
		}
		var out dto.QuizQuestionsResp
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: decode: %v", path, err)
		}
		if out.Total != c.want {
			t.Errorf("whole %s total = %d, want %d", c.subject, out.Total, c.want)
		}
		if len(out.Questions) == 0 {
			t.Errorf("whole %s returned no questions", c.subject)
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

	// ── 2b. A node id is a bank-scoped range at every level ──────────────────────────────
	// ── 2b. 节点 id 在每一层都是带库的范围 ──────────────────────────────────────────────
	//
	// The 124 chapter values that exist in two banks are what the node-id expansion exists for:
	// 7001 holds 191 questions in assistant and 71 in school, so a scope that strips the prefix
	// counts 262 and a scope that resolves the node counts one bank. The three-level rows prove
	// the same for a whole year and for a level-3 chapter.
	//
	// 在两个库里都存在的 124 个章节值，正是节点 id 展开存在的理由：7001 在 assistant 有 191 题、
	// 在 school 有 71 题，因此剥掉前缀的范围计 262，而解析节点的范围只计一个库。
	// 三层的那几行对整年与 Level-3 章节证明同一件事。
	estimates := []struct {
		name  string
		scope string
		want  int
	}{
		{"practitioner whole year", `{"scope":{"subjects":["practitioner:s:year-2008"]}}`, 165},
		{"final level-2 paper", `{"scope":{"chapters":["final:s:y1-cec62705"]}}`, 780},
		{"attending level-3 chapter", `{"scope":{"chapters":["attending:c:basic-623155-3001"]}}`, 96},
		{"assistant:c:7001", `{"scope":{"chapters":["assistant:c:7001"]}}`, 191},
		{"school:c:7001", `{"scope":{"chapters":["school:c:7001"]}}`, 71},
		{"bare 7001 keeps the legacy union", `{"scope":{"chapters":["7001"]}}`, 262},
	}
	for _, c := range estimates {
		rec := quizDo(r, http.MethodPost, "/api/blog/quiz/plans/estimate", c.scope, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("estimate %s answered %d: %s", c.name, rec.Code, rec.Body.String())
		}
		var got struct {
			Count int `json:"count"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("estimate %s decode: %v", c.name, err)
		}
		if got.Count != c.want {
			t.Errorf("estimate %s = %d, want %d", c.name, got.Count, c.want)
		}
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

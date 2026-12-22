package routers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/service/mocks"
)

// newBlogHardeningTestEngine mounts the public blog routes on a fresh test container with blog
// enabled and isolates the process-wide visit rate limiter.
//
// newBlogHardeningTestEngine 在启用博客的新测试容器上挂载公开博客路由，并隔离进程级访问限流器。
func newBlogHardeningTestEngine(t *testing.T) (*gin.Engine, *app.App) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	container := app.NewTestApp(&app.Services{ShareService: new(mocks.MockShareService)})
	on := true
	container.Config().Blog.Enabled = &on

	origGuard := blogGuardInstance
	blogGuardInstance = newBlogGuard()
	t.Cleanup(func() { blogGuardInstance = origGuard })

	r := gin.New()
	registerBlogRoutes(r, container)
	return r, container
}

// TestBlogPublicRoutesRecovery verifies that panics inside both the /blog group and the
// unrecorded /blog/visit route are caught by RecoveryWithLogger rather than escaping.
//
// TestBlogPublicRoutesRecovery 验证 /blog 分组与未入访问日志的 /blog/visit 处理器内的 panic
// 会被 RecoveryWithLogger 捕获，而不是崩溃或断开连接。
func TestBlogPublicRoutesRecovery(t *testing.T) {
	r, container := newBlogHardeningTestEngine(t)

	// Removing the embedded Infra makes blogEnabled's appContainer.Config() dereference nil,
	// producing a real panic inside each registered handler.
	origInfra := container.Infra
	container.Infra = nil
	defer func() { container.Infra = origInfra }()

	cases := []struct {
		name   string
		method string
		path   string
	}{
		{name: "/blog group route", method: http.MethodGet, path: "/blog"},
		{name: "/blog/visit route", method: http.MethodPost, path: "/blog/visit"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			// RecoveryWithLogger writes the unified error envelope via
			// app.NewResponse(c).ToResponse(code.ErrorServerInternal), whose StatusCode() is 200.
			// Accepting 500 as well keeps this test valid if the middleware later emits HTTP 500.
			if rec.Code != http.StatusOK && rec.Code != http.StatusInternalServerError {
				t.Fatalf("panic not recovered cleanly: status = %d, body = %s", rec.Code, rec.Body.String())
			}
			var env struct {
				Code   int  `json:"code"`
				Status bool `json:"status"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatalf("panic response is not a JSON envelope: %v (body=%q)", err, rec.Body.String())
			}
			if env.Code != 300 || env.Status {
				t.Fatalf("panic response envelope = {code:%d status:%v}, want {code:300 status:false}; body=%s",
					env.Code, env.Status, rec.Body.String())
			}
		})
	}
}

// TestBlogPublicRoutesRejectOversizedBody verifies that /blog/react and /blog/visit reject bodies
// larger than blogPublicMaxBodyBytes with HTTP 413 while still accepting normal small JSON.
//
// TestBlogPublicRoutesRejectOversizedBody 验证 /blog/react 与 /blog/visit 对超过
// blogPublicMaxBodyBytes 的请求体返回 HTTP 413，同时正常的小 JSON 仍可成功。
func TestBlogPublicRoutesRejectOversizedBody(t *testing.T) {
	r, _ := newBlogHardeningTestEngine(t)

	oversized := `{"slug":"` + strings.Repeat("a", blogPublicMaxBodyBytes+64) + `"}`
	cases := []struct {
		name    string
		path    string
		chunked bool
	}{
		{name: "/blog/react known content-length", path: "/blog/react"},
		{name: "/blog/react unknown content-length", path: "/blog/react", chunked: true},
		{name: "/blog/visit known content-length", path: "/blog/visit"},
		{name: "/blog/visit unknown content-length", path: "/blog/visit", chunked: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(oversized))
			req.Header.Set("Content-Type", "application/json")
			if tc.chunked {
				req.ContentLength = -1
			}
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("%s: status = %d, want 413; body = %s", tc.path, rec.Code, rec.Body.String())
			}
		})
	}

	// A normal small body on /blog/visit still succeeds.
	req := httptest.NewRequest(http.MethodPost, "/blog/visit", strings.NewReader(`{"slug":"normal"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("normal /blog/visit: status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
}

// TestBlogPublicRoutesVisitRateLimit verifies that /blog/visit allows a generous burst per
// visitor, rejects the next request with HTTP 429, and keeps other visitors unaffected.
//
// TestBlogPublicRoutesVisitRateLimit 验证 /blog/visit 对单个访客允许宽松突发、超出后返回 HTTP 429，
// 且不影响其他访客。
func TestBlogPublicRoutesVisitRateLimit(t *testing.T) {
	r, _ := newBlogHardeningTestEngine(t)
	fixedNow := time.Unix(1_700_000_000, 0)
	blogGuardInstance.resetForTest(func() time.Time { return fixedNow })

	doVisit := func(remoteAddr string) int {
		req := httptest.NewRequest(http.MethodPost, "/blog/visit?slug=rate-limit", nil)
		req.RemoteAddr = remoteAddr
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec.Code
	}

	const clientIP = "203.0.113.10:40001"
	for i := 0; i < blogVisitBurst; i++ {
		if code := doVisit(clientIP); code != http.StatusOK {
			t.Fatalf("request %d/%d: status = %d, want 200", i+1, blogVisitBurst, code)
		}
	}
	if code := doVisit(clientIP); code != http.StatusTooManyRequests {
		t.Fatalf("burst + 1: status = %d, want 429", code)
	}
	if code := doVisit("203.0.113.11:40002"); code != http.StatusOK {
		t.Fatalf("different visitor: status = %d, want 200", code)
	}
}

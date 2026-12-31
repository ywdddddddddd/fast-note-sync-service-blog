package api_router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	svcmocks "github.com/haierkeys/fast-note-sync-service/internal/service/mocks"
	pkgapp "github.com/haierkeys/fast-note-sync-service/pkg/app"
	"github.com/haierkeys/fast-note-sync-service/pkg/code"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func newShareTestContext(method, url, body string, uid int64) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, url, nil)
	}

	c, _ := gin.CreateTestContext(w)
	c.Request = req
	if uid > 0 {
		c.Set("user_token", &pkgapp.UserEntity{UID: uid})
	}
	return c, w
}

type mockTokenManager struct {
	mock.Mock
}

func (m *mockTokenManager) Generate(uid int64, nickname, ip string, tokenID int64, nonce string) (string, error) {
	args := m.Called(uid, nickname, ip, tokenID, nonce)
	return args.String(0), args.Error(1)
}
func (m *mockTokenManager) Parse(token string) (*pkgapp.UserEntity, error) {
	args := m.Called(token)
	return args.Get(0).(*pkgapp.UserEntity), args.Error(1)
}
func (m *mockTokenManager) ShareGenerate(shareID int64, uid int64, resources map[string][]string) (string, error) {
	args := m.Called(shareID, uid, resources)
	return args.String(0), args.Error(1)
}
func (m *mockTokenManager) ShareParse(token string) (*pkgapp.ShareEntity, error) {
	args := m.Called(token)
	return args.Get(0).(*pkgapp.ShareEntity), args.Error(1)
}
func (m *mockTokenManager) Validate(token string) error {
	return m.Called(token).Error(0)
}
func (m *mockTokenManager) GetSecretKey() string {
	return m.Called().String(0)
}

func newTestShareHandler(shareSvc *svcmocks.MockShareService, tm *mockTokenManager) *ShareHandler {
	testApp := app.NewTestApp(&app.Services{
		ShareService: shareSvc,
	})
	if tm != nil {
		testApp.TokenManager = tm
	}
	wss := pkgapp.NewWebsocketServer(pkgapp.WSConfig{}, testApp)
	return NewShareHandler(testApp, wss)
}

func TestShareHandler_Create_Success(t *testing.T) {
	mockSvc := new(svcmocks.MockShareService)

	mockData := &dto.ShareCreateResponse{
		ID:    1,
		Token: "share_token",
	}

	mockSvc.On("ShareGenerate", mock.Anything, int64(1), "main", "test.md", "hash_123", "", int64(0)).
		Return(mockData, nil)

	handler := newTestShareHandler(mockSvc, nil)
	body := `{"vault":"main", "path":"test.md", "pathHash":"hash_123", "password":""}`
	c, w := newShareTestContext("POST", "/api/share", body, 1)

	handler.Create(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.Success.Code())
	mockSvc.AssertExpectations(t)
}

func TestShareHandler_NoteGet_Success(t *testing.T) {
	mockSvc := new(svcmocks.MockShareService)

	mockData := &dto.NoteDTO{
		ID:   1,
		Path: "test.md",
	}

	mockSvc.On("GetSharedNote", mock.Anything, "token_123", int64(1), "").
		Return(mockData, nil)

	handler := newTestShareHandler(mockSvc, nil)
	c, w := newShareTestContext("GET", "/api/share/note?id=1", "", 1)
	c.Set("share_token", "token_123")

	handler.NoteGet(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.Success.Code())
	mockSvc.AssertExpectations(t)
}

func TestShareHandler_Query_Success(t *testing.T) {
	mockSvc := new(svcmocks.MockShareService)
	mockTM := new(mockTokenManager)

	shareData := &domain.UserShare{
		ID: 1,
		Resources: map[string][]string{
			"note": {"1"},
		},
	}

	mockSvc.On("GetShareByPath", mock.Anything, int64(1), "main", "hash_123").
		Return(shareData, nil)

	mockTM.On("ShareGenerate", int64(1), int64(1), map[string][]string{"note": {"1"}}).
		Return("generated_token_123", nil)

	handler := newTestShareHandler(mockSvc, mockTM)
	c, w := newShareTestContext("GET", "/api/share?vault=main&path=test.md&pathHash=hash_123", "", 1)

	handler.Query(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.Success.Code())
	mockSvc.AssertExpectations(t)
	mockTM.AssertExpectations(t)
}

func TestShareHandler_Cancel_Success(t *testing.T) {
	mockSvc := new(svcmocks.MockShareService)

	mockSvc.On("StopShare", mock.Anything, int64(1), int64(1)).Return(nil)

	handler := newTestShareHandler(mockSvc, nil)
	body := `{"id":1, "vault":"main"}`
	c, w := newShareTestContext("DELETE", "/api/share", body, 1)

	handler.Cancel(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.Success.Code())
	mockSvc.AssertExpectations(t)
}

func TestShareHandler_UpdatePassword_Success(t *testing.T) {
	mockSvc := new(svcmocks.MockShareService)

	mockSvc.On("UpdateSharePassword", mock.Anything, int64(1), "main", "test.md", "hash_123", "new_pwd", int64(0)).Return(nil)

	handler := newTestShareHandler(mockSvc, nil)
	body := `{"vault":"main", "path":"test.md", "pathHash":"hash_123", "password":"new_pwd"}`
	c, w := newShareTestContext("POST", "/api/share/password", body, 1)

	handler.UpdatePassword(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.Success.Code())
	mockSvc.AssertExpectations(t)
}

func TestShareHandler_List_Success(t *testing.T) {
	mockSvc := new(svcmocks.MockShareService)

	mockData := []*dto.ShareListItem{
		{ID: 1, VaultName: "main", NotePath: "test.md"},
	}

	// No filters: the call must look exactly like the one every existing client makes.
	// 不带过滤：这次调用必须与每个既有客户端所发的完全一致。
	mockSvc.On("ListShares", mock.Anything, int64(1), "created_at", "desc", "", false, mock.AnythingOfType("*app.Pager"), "").
		Return(mockData, 1, nil)

	handler := newTestShareHandler(mockSvc, nil)
	c, w := newShareTestContext("GET", "/api/shares?sort_by=created_at&sort_order=desc", "", 1)

	handler.List(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.Success.Code())
	mockSvc.AssertExpectations(t)
}

// TestShareHandler_List_ForwardsFilters pins that the two optional query parameters reach the
// service unchanged. A filter accepted by the route and dropped before the query would return
// every share while looking like it worked.
//
// TestShareHandler_List_ForwardsFilters 钉住两个可选查询参数原样到达服务层。被路由接受却在查询前
// 丢弃的过滤，会看起来工作正常地返回全部分享。
func TestShareHandler_List_ForwardsFilters(t *testing.T) {
	mockSvc := new(svcmocks.MockShareService)

	mockSvc.On("ListShares", mock.Anything, int64(1), "", "", "main", true, mock.AnythingOfType("*app.Pager"), "").
		Return([]*dto.ShareListItem{}, 0, nil)

	handler := newTestShareHandler(mockSvc, nil)
	c, w := newShareTestContext("GET", "/api/shares?vault=main&include_revoked=1", "", 1)

	handler.List(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.Success.Code())
	mockSvc.AssertExpectations(t)
}

// #458：受限令牌（只允许 B 库）请求分享列表，服务层必须收到白名单参数，
// 由服务层过滤掉其它库的分享，不能整库返回。
func TestShareHandler_List_RestrictedTokenPassesAllowlist(t *testing.T) {
	mockSvc := new(svcmocks.MockShareService)

	mockData := []*dto.ShareListItem{
		{ID: 1, VaultName: "B", NotePath: "b.md"},
	}

	mockSvc.On("ListShares", mock.Anything, int64(1), "created_at", "desc", "", false, mock.AnythingOfType("*app.Pager"), "B").
		Return(mockData, 1, nil)

	handler := newTestShareHandler(mockSvc, nil)
	c, w := newShareTestContext("GET", "/api/shares?sort_by=created_at&sort_order=desc", "", 1)
	c.Set("vaults", "B")

	handler.List(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.Success.Code())
	mockSvc.AssertExpectations(t)
}

// TestShareHandler_List_BlogURLIsAbsolute pins the one field the management client needs to offer
// "open the article": a slug becomes an absolute address, and a share without one stays empty.
//
// TestShareHandler_List_BlogURLIsAbsolute 钉住管理端提供「打开文章」所需的那一个字段：
// slug 变成绝对地址，而没有 slug 的分享保持为空。
func TestShareHandler_List_BlogURLIsAbsolute(t *testing.T) {
	mockSvc := new(svcmocks.MockShareService)

	mockData := []*dto.ShareListItem{
		{ID: 1, BlogSlug: "1.135-abcdef0123"},
		{ID: 2, IsPassword: true},
	}
	mockSvc.On("ListShares", mock.Anything, int64(1), "", "", "", false, mock.AnythingOfType("*app.Pager"), "").
		Return(mockData, 2, nil)

	handler := newTestShareHandler(mockSvc, nil)
	c, w := newShareTestContext("GET", "/api/shares", "", 1)

	handler.List(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "/blog/1.135-abcdef0123")
	mockSvc.AssertExpectations(t)
}

// TestParseBoolQuery pins the accepted spellings. The direction of the default matters: a typo
// must read as "false", because wrongly widening a management view is worse than wrongly
// narrowing it.
//
// TestParseBoolQuery 钉住接受的写法。默认值的方向很重要：拼错必须读作「假」，因为错误地放宽
// 管理视图比错误地收窄更糟。
func TestParseBoolQuery(t *testing.T) {
	for _, in := range []string{"1", "true", "TRUE", "yes", "on", " 1 "} {
		assert.True(t, parseBoolQuery(in), "input %q", in)
	}
	for _, in := range []string{"", "0", "false", "no", "off", "2", "ture", "y"} {
		assert.False(t, parseBoolQuery(in), "input %q", in)
	}
}

// TestIsStableBlogFileToken pins the prefix test the caching policy rests on. It is deliberately
// not a signature check: that happens in the service, against the deployment's secret.
//
// TestIsStableBlogFileToken 钉住缓存策略所依赖的前缀判断。它刻意不是验签：
// 验签在服务层对着部署的密钥完成。
func TestIsStableBlogFileToken(t *testing.T) {
	assert.True(t, isStableBlogFileToken("bf1.42.7.3388.sig"))
	assert.False(t, isStableBlogFileToken(""))
	assert.False(t, isStableBlogFileToken("bf2.42.7.3388.sig"))
	assert.False(t, isStableBlogFileToken("AAAAALAAAAAAAAAAAQAAAABrCSdop1vbgRtM14RAaPWRq7m5Cw"))
}

// #458：受限令牌（只允许 B 库）按 ID 撤销 A 库的分享，必须先校验分享所属库，拒绝且不执行撤销。
func TestShareHandler_Cancel_RestrictedTokenOtherVaultRejected(t *testing.T) {
	mockSvc := new(svcmocks.MockShareService)
	vaultSvc := new(svcmocks.MockVaultService)

	// A 库的分享（share id=10）
	mockSvc.On("GetShareVaultName", mock.Anything, int64(1), int64(10)).
		Return("A", nil)

	testApp := app.NewTestApp(&app.Services{ShareService: mockSvc, VaultService: vaultSvc})
	handler := NewShareHandler(testApp, pkgapp.NewWebsocketServer(pkgapp.WSConfig{}, testApp))
	body := `{"id":10, "vault":"B"}`
	c, w := newShareTestContext("DELETE", "/api/share", body, 1)
	c.Set("vaults", "B")

	handler.Cancel(c)

	assertResponseCode(t, w, code.ErrorAuthTokenScopeRestricted.Code())
	mockSvc.AssertNotCalled(t, "StopShare", mock.Anything, mock.Anything, mock.Anything)
}

// #458：受限令牌按 ID 撤销自己允许库（B 库）的分享，放行。
func TestShareHandler_Cancel_RestrictedTokenAllowedVaultAccepted(t *testing.T) {
	mockSvc := new(svcmocks.MockShareService)
	vaultSvc := new(svcmocks.MockVaultService)

	mockSvc.On("GetShareVaultName", mock.Anything, int64(1), int64(10)).
		Return("B", nil)
	mockSvc.On("StopShare", mock.Anything, int64(1), int64(10)).Return(nil)

	testApp := app.NewTestApp(&app.Services{ShareService: mockSvc, VaultService: vaultSvc})
	handler := NewShareHandler(testApp, pkgapp.NewWebsocketServer(pkgapp.WSConfig{}, testApp))
	body := `{"id":10, "vault":"B"}`
	c, w := newShareTestContext("DELETE", "/api/share", body, 1)
	c.Set("vaults", "B")

	handler.Cancel(c)

	assertResponseCode(t, w, code.Success.Code())
	mockSvc.AssertExpectations(t)
}

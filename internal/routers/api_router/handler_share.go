package api_router

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/routers/websocket_router"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/middleware"
	pkgapp "github.com/haierkeys/fast-note-sync-service/pkg/app"
	"github.com/haierkeys/fast-note-sync-service/pkg/code"
	"github.com/haierkeys/fast-note-sync-service/pkg/util"
	"go.uber.org/zap"
)

// ShareHandler share API router handler
// ShareHandler 分享 API 路由处理器
type ShareHandler struct {
	*Handler
}

// NewShareHandler creates ShareHandler instance with WebSocket server
// NewShareHandler 创建带 WebSocket 服务的 ShareHandler 实例
func NewShareHandler(app *app.App, wss *pkgapp.WebsocketServer) *ShareHandler {
	return &ShareHandler{
		Handler: NewHandlerWithWSS(app, wss),
	}
}

// Create creates a share
// @Summary Create resource share
// @Description Create a share token for a specific note or attachment, automatically resolve attachment references and authorize
// @Tags Share
// @Security UserAuthToken
// @Accept json
// @Produce json
// @Param params body dto.ShareCreateRequest true "Share Parameters"
// @Success 200 {object} pkgapp.Res{data=dto.ShareCreateResponse} "Success"
// @Router /api/share [post]
func (h *ShareHandler) Create(c *gin.Context) {
	response := pkgapp.NewResponse(c)
	params := &dto.ShareCreateRequest{}

	// Parameter binding and validation
	// 参数绑定和验证
	valid, errs := pkgapp.BindAndValid(c, params)
	if !valid {
		response.ToResponse(code.ErrorInvalidParams.WithDetails(errs.ErrorsToString()).WithData(errs.MapsToString()))
		return
	}

	uid := pkgapp.GetUID(c)
	ctx := c.Request.Context()

	// Call service layer to generate Token (automatically identify type and resolve associated resources)
	// 调用服务层生成 Token (自动识别类型及解析关联资源)
	shareRes, err := h.App.ShareService.ShareGenerate(ctx, uid, params.Vault, params.Path, params.PathHash, params.Password, params.ExpireAt)
	if err != nil {
		if cObj, ok := err.(*code.Code); ok {
			response.ToResponse(cObj)
		} else {
			response.ToResponse(code.Failed.WithDetails(err.Error()))
		}
		return
	}

	shareRes.BaseUrl = h.getShareBaseUrl(c)
	response.ToResponse(code.Success.WithData(shareRes))
	h.WSS.BroadcastToUser(uid, code.Success.WithVault(params.Vault), websocket_router.ShareSyncRefresh)
}

// @Summary Get shared note details
// @Description Get specific note content (restricted read-only access) via share token
// @Tags Share
// @Security ShareAuthToken
// @Param Share-Token header string true "Auth Token"
// @Produce json
// @Param params query dto.ShareResourceRequest true "Get Parameters"
// @Success 200 {object} pkgapp.Res{data=dto.NoteDTO} "Success"
// @Router /api/share/note [get]
func (h *ShareHandler) NoteGet(c *gin.Context) {
	response := pkgapp.NewResponse(c)
	params := &dto.ShareResourceRequest{}

	// Parameter binding and validation
	// 参数绑定和验证
	valid, errs := pkgapp.BindAndValid(c, params)
	if !valid {
		response.ToResponse(code.ErrorInvalidParams.WithDetails(errs.ErrorsToString()).WithData(errs.MapsToString()))
		return
	}

	// Get authorization Token
	// 获取授权 Token
	token, _ := c.Get("share_token")
	shareToken, _ := token.(string)
	if shareToken == "" {
		response.ToResponse(code.ErrorInvalidAuthToken)
		return
	}

	ctx := c.Request.Context()
	noteDTO, err := h.App.ShareService.GetSharedNote(ctx, shareToken, params.ID, params.Password)
	if err != nil {
		if cObj, ok := err.(*code.Code); ok {
			response.ToResponse(cObj)
		} else {
			h.logError(ctx, "ShareHandler.NoteGet", err)
			response.ToResponse(code.Failed.WithDetails(err.Error()))
		}
		return
	}

	response.ToResponse(code.Success.WithData(noteDTO))
}

// GetSharedContent retrieves shared file content
// @Summary Get shared attachment content
// @Description Get raw binary data of a specific attachment via share token
// @Tags Share
// @Security ShareAuthToken
// @Param Share-Token header string true "Auth Token"
// @Produce octet-stream
// @Param params query dto.ShareResourceRequest true "Get Parameters"
// @Success 200 {file} binary "Success"
// @Router /api/share/file [get]
func (h *ShareHandler) FileGet(c *gin.Context) {
	response := pkgapp.NewResponse(c)
	params := &dto.ShareResourceRequest{}

	// Parameter binding and validation
	valid, errs := pkgapp.BindAndValid(c, params)
	if !valid {
		response.ToResponse(code.ErrorInvalidParams.WithDetails(errs.ErrorsToString()).WithData(errs.MapsToString()))
		return
	}

	// Get authorization Token
	token, _ := c.Get("share_token")
	shareToken, _ := token.(string)
	if shareToken == "" {
		response.ToResponse(code.ErrorInvalidAuthToken)
		return
	}

	ctx := c.Request.Context()
	savePath, contentType, mtime, etag, fileName, err := h.App.ShareService.GetSharedFileInfo(ctx, shareToken, params.ID, params.Password)

	if err != nil {
		if cObj, ok := err.(*code.Code); ok {
			response.ToResponse(cObj)
		} else {
			h.logError(ctx, "ShareHandler.FileGet", err)
			response.ToResponse(code.Failed.WithDetails(err.Error()))
		}
		return
	}

	// Open file for zero-copy serving
	file, err := os.Open(savePath)
	if err != nil {
		h.logError(ctx, "ShareHandler.FileGet.Open", err)
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	defer file.Close()

	// Set response headers and output content
	if contentType != "" {
		c.Header("Content-Type", contentType)
	}

	// A stable blog file token names one immutable revision of one file, so the response can be
	// cached for a year and revalidated never. A share token cannot say that: it is a live
	// credential, and a URL that carries one may point at a file the owner replaces tomorrow.
	// The `v=` revision is what makes the strong claim true — the URL changes when the bytes do.
	//
	// 稳定博客文件令牌指向某个文件的某个不可变版本，因此响应可以缓存一年且永不重新校验。
	// 分享令牌说不出这句话：它是活凭据，携带它的地址明天可能指向所有者换掉的文件。
	// 正是 `v=` 版本号让这个强断言为真——字节一变，地址就变。
	if isStableBlogFileToken(shareToken) && c.Query("v") != "" {
		c.Header("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		c.Header("Cache-Control", "public, s-maxage=31536000, max-age=31536000, must-revalidate")
	}
	if etag != "" {
		c.Header("ETag", etag)
	}

	http.ServeContent(c.Writer, c.Request, fileName, time.UnixMilli(mtime), file)
}

// isStableBlogFileToken reports whether a token is one of the blog's stable file tokens rather
// than a share token.
//
// The check is a prefix test on purpose: the signature is verified where it matters — the service,
// against the configured secret — and a handler that tried to verify it too would need the same
// secret and could disagree with it. Here the only question is which caching policy to send.
//
// isStableBlogFileToken 判断令牌是博客的稳定文件令牌而不是分享令牌。
//
// 这里刻意只做前缀判断：签名在真正要紧的地方校验——服务层，对着配置的密钥——而处理器若也验一遍，
// 就需要同一个密钥，并且可能与它产生分歧。这里唯一的问题是发哪一条缓存策略。
func isStableBlogFileToken(token string) bool {
	return strings.HasPrefix(token, "bf1.")
}

// Query queries a share by path
// @Summary Query share by path
// @Description Get share token and info by vault and path
// @Tags Share
// @Security UserAuthToken
// @Param params query dto.ShareQueryRequest true "Query Parameters"
// @Success 200 {object} pkgapp.Res{data=dto.ShareCreateResponse} "Success"
// @Router /api/share [get]
func (h *ShareHandler) Query(c *gin.Context) {
	response := pkgapp.NewResponse(c)
	params := &dto.ShareQueryRequest{}

	if valid, errs := pkgapp.BindAndValid(c, params); !valid {
		response.ToResponse(code.ErrorInvalidParams.WithDetails(errs.ErrorsToString()).WithData(errs.MapsToString()))
		return
	}

	uid := pkgapp.GetUID(c)
	ctx := c.Request.Context()

	share, err := h.App.ShareService.GetShareByPath(ctx, uid, params.Vault, params.PathHash)
	if err != nil {
		if cObj, ok := err.(*code.Code); ok {
			response.ToResponse(cObj)
		} else {
			response.ToResponse(code.Failed.WithDetails(err.Error()))
		}
		return
	}

	// Generate Token again (since it's not stored in DB, we use the SID encryption scheme)
	token, err := h.App.TokenManager.ShareGenerate(share.ID, uid, share.Resources)
	if err != nil {
		response.ToResponse(code.Failed.WithDetails(err.Error()))
		return
	}

	// Determine main ID and type for response
	var mainID int64
	var mainType string
	if ids, ok := share.Resources["note"]; ok && len(ids) > 0 {
		mainID, _ = strconv.ParseInt(ids[0], 10, 64)
		mainType = "note"
	} else if ids, ok := share.Resources["file"]; ok && len(ids) > 0 {
		mainID, _ = strconv.ParseInt(ids[0], 10, 64)
		mainType = "file"
	}

	response.ToResponse(code.Success.WithData(&dto.ShareCreateResponse{
		ID:         mainID,
		Type:       mainType,
		Token:      token,
		ExpiresAt:  share.ExpiresAt,
		ShortLink:  share.ShortLink,
		IsPassword: share.Password != "",
		BaseUrl:    h.getShareBaseUrl(c),
	}))
}

// Cancel cancels a share by ID or path
// @Summary Cancel share
// @Description Cancel a share by ID or path parameters
// @Tags Share
// @Security UserAuthToken
// @Accept json
// @Produce json
// @Param params body dto.ShareCancelRequest true "Cancel Parameters"
// @Success 200 {object} pkgapp.Res "Success"
// @Router /api/share [delete]
func (h *ShareHandler) Cancel(c *gin.Context) {
	response := pkgapp.NewResponse(c)
	params := &dto.ShareCancelRequest{}

	if valid, errs := pkgapp.BindAndValid(c, params); !valid {
		response.ToResponse(code.ErrorInvalidParams.WithDetails(errs.ErrorsToString()).WithData(errs.MapsToString()))
		return
	}

	uid := pkgapp.GetUID(c)
	ctx := c.Request.Context()

	var err error
	if params.ID > 0 {
		// 受限令牌：按 ID 撤销时请求里的 vault 不可信（ID 与 vault 可不一致），
		// 必须按分享记录实际所属的库对照白名单（#458）
		// Restricted token: when cancelling by ID the request vault is not trustworthy
		// (ID and vault may not match), so check the share's actual vault against the allowlist (#458)
		if allowedVaults := tokenVaults(c); allowedVaults != "" {
			shareVault, err := h.App.ShareService.GetShareVaultName(ctx, uid, params.ID)
			if err != nil {
				if cObj, ok := err.(*code.Code); ok {
					response.ToResponse(cObj)
				} else {
					response.ToResponse(code.Failed.WithDetails(err.Error()))
				}
				return
			}
			if !util.VerifyVaultAccess(allowedVaults, shareVault) {
				response.ToResponse(code.ErrorAuthTokenScopeRestricted.WithDetails("Vault access restricted: " + shareVault))
				return
			}
		}
		err = h.App.ShareService.StopShare(ctx, uid, params.ID)
	} else if params.Vault != "" && params.PathHash != "" {
		err = h.App.ShareService.StopShareByPath(ctx, uid, params.Vault, params.PathHash)
	} else {
		response.ToResponse(code.ErrorInvalidParams.WithDetails("Either ID or Vault + PathHash must be provided"))
		return
	}

	if err != nil {
		if cObj, ok := err.(*code.Code); ok {
			response.ToResponse(cObj)
		} else {
			response.ToResponse(code.Failed.WithDetails(err.Error()))
		}
		return
	}

	response.ToResponse(code.Success)
	h.WSS.BroadcastToUser(uid, code.Success.WithVault(params.Vault), websocket_router.ShareSyncRefresh)
}

// UpdatePassword updates share password and expiration time
// @Summary Update share password
// @Description Set or update password and expiration time for a share record
// @Tags Share
// @Security UserAuthToken
// @Accept json
// @Produce json
// @Param params body dto.SharePasswordUpdateRequest true "Update Parameters"
// @Success 200 {object} pkgapp.Res "Success"
// @Router /api/share/password [post]
func (h *ShareHandler) UpdatePassword(c *gin.Context) {
	response := pkgapp.NewResponse(c)
	params := &dto.SharePasswordUpdateRequest{}

	if valid, errs := pkgapp.BindAndValid(c, params); !valid {
		response.ToResponse(code.ErrorInvalidParams.WithDetails(errs.ErrorsToString()).WithData(errs.MapsToString()))
		return
	}

	uid := pkgapp.GetUID(c)
	ctx := c.Request.Context()

	err := h.App.ShareService.UpdateSharePassword(ctx, uid, params.Vault, params.Path, params.PathHash, params.Password, params.ExpireAt)
	if err != nil {
		if cObj, ok := err.(*code.Code); ok {
			response.ToResponse(cObj)
		} else {
			response.ToResponse(code.Failed.WithDetails(err.Error()))
		}
		return
	}

	response.ToResponse(code.Success)
}

// CreateShortLink creates a short link for an existing share
// @Summary Create short link for share
// @Description Call sink.cool API to generate a short link for a given share record
// @Tags Share
// @Security UserAuthToken
// @Accept json
// @Produce json
// @Param params body dto.ShareShortLinkCreateRequest true "Short Link Parameters"
// @Success 200 {object} pkgapp.Res{data=string} "Success"
// @Router /api/share/short_link [post]
func (h *ShareHandler) CreateShortLink(c *gin.Context) {
	response := pkgapp.NewResponse(c)
	params := &dto.ShareShortLinkCreateRequest{}

	if valid, errs := pkgapp.BindAndValid(c, params); !valid {
		response.ToResponse(code.ErrorInvalidParams.WithDetails(errs.ErrorsToString()).WithData(errs.MapsToString()))
		return
	}

	uid := pkgapp.GetUID(c)
	ctx := c.Request.Context()

	// Only compute baseURL when client did not provide the full share URL.
	// Reuse the shared base-URL resolution (share-base-url -> ext-api-url -> dynamic Host) so
	// that a short link generated from e.g. the local WebGUI still points at the public entry.
	// 仅在客户端未提供完整分享地址时才自行推导 baseURL；这里复用统一的地址解析顺序
	// （share-base-url -> ext-api-url -> 动态 Host），确保从本机 WebGUI 生成的短链也指向公网入口。
	baseURL := ""
	if params.URL == "" {
		baseURL = h.getShareBaseUrl(c)
	}

	shortURL, err := h.App.ShareService.CreateShortLink(ctx, uid, params.Vault, params.Path, params.PathHash, baseURL, params.URL, params.IsForce)
	if err != nil {
		if cObj, ok := err.(*code.Code); ok {
			response.ToResponse(cObj)
		} else {
			response.ToResponse(code.Failed.WithDetails(err.Error()))
		}
		return
	}

	response.ToResponse(code.Success.WithData(shortURL))
}

// List lists all shares of a user
// @Summary List shares
// @Description Get all active and inactive shares of the user, supports sorting and pagination
// @Tags Share
// @Security UserAuthToken
// @Param sort_by query string false "Sort field: created_at, updated_at, expires_at (default: created_at)"
// @Param sort_order query string false "Sort direction: asc or desc (default: desc)"
// @Param vault query string false "Only shares whose resource lives in this vault"
// @Param include_revoked query string false "1/true to also return cancelled shares"
// @Param page query int false "Page number"
// @Param pageSize query int false "Page size"
// @Produce json
// @Success 200 {object} pkgapp.Res{data=pkgapp.ListRes{list=[]dto.ShareListItem}} "Success"
// @Router /api/shares [get]
func (h *ShareHandler) List(c *gin.Context) {
	response := pkgapp.NewResponse(c)
	params := &dto.ShareListRequest{}

	if valid, errs := pkgapp.BindAndValid(c, params); !valid {
		response.ToResponse(code.ErrorInvalidParams.WithDetails(errs.ErrorsToString()).WithData(errs.MapsToString()))
		return
	}

	uid := pkgapp.GetUID(c)
	ctx := c.Request.Context()
	pager := pkgapp.NewPager(c)

	// The two filters are optional and default to "everything, active only", so a client that
	// never sends them gets the list it always got.
	//
	// 两个过滤都是可选的，默认「全部、仅有效」，因此从不传它们的客户端拿到的仍是它一贯的列表。
	includeRevoked := parseBoolQuery(params.IncludeRevoked)

	// 受限令牌：把令牌的笔记库白名单传给服务层过滤，其它库的分享不返回（#458）
	// Restricted token: pass the token's vault allowlist to the service layer so
	// shares of other vaults are filtered out (#458)
	items, count, err := h.App.ShareService.ListShares(ctx, uid, params.SortBy, params.SortOrder, params.Vault, includeRevoked, pager, tokenVaults(c))
	if err != nil {
		response.ToResponse(code.Failed.WithDetails(err.Error()))
		return
	}

	baseUrl := h.getShareBaseUrl(c)
	for i := range items {
		items[i].BaseUrl = baseUrl
		// blog_url is relative so the management client can use it against whatever host it is
		// already talking to; the absolute form is the base URL the rest of the response uses.
		//
		// blog_url 是相对地址，使管理端可以对着它本来就在访问的主机使用；绝对形式由响应其余部分
		// 所用的 base URL 拼出。
		if items[i].BlogSlug != "" {
			items[i].BlogURL = baseUrl + "/blog/" + items[i].BlogSlug
		}
	}

	response.ToResponseList(code.Success, items, count)
}

// parseBoolQuery reads a boolean out of a query-string value.
//
// Only the spellings a browser or a script actually produces are accepted, and anything else is
// false — including a typo. That is the safe direction for this flag: "include revoked" being
// wrongly false shows fewer rows, while being wrongly true would widen a management view without
// the caller asking.
//
// parseBoolQuery 从查询串的取值里读出布尔值。
//
// 只接受浏览器或脚本实际会产生的写法，其它一律为假——包括拼错。对这个开关来说这是安全的方向：
// 「包含已撤销」错误地为假只是少显示几行，错误地为真则会在调用方没要求时放宽管理视图。
func parseBoolQuery(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// NoteSharePaths returns active shared note paths for a vault
// NoteSharePaths 返回指定 vault 下有效分享的笔记路径列表，供前端懒加载分享图标
// @Summary Get active shared note paths
// @Tags Share
// @Security UserAuthToken
// @Param vault query string true "Vault name"
// @Success 200 {object} pkgapp.Res{data=[]string} "Success"
// @Router /api/notes/share-paths [get]
func (h *ShareHandler) NoteSharePaths(c *gin.Context) {
	response := pkgapp.NewResponse(c)
	vault := c.Query("vault")
	if vault == "" {
		response.ToResponse(code.ErrorInvalidParams)
		return
	}

	uid := pkgapp.GetUID(c)
	ctx := c.Request.Context()

	paths, err := h.App.ShareService.GetActiveNotePathsByVault(ctx, uid, vault)
	if err != nil {
		if cObj, ok := err.(*code.Code); ok {
			response.ToResponse(cObj)
		} else {
			response.ToResponse(code.Failed.WithDetails(err.Error()))
		}
		return
	}

	response.ToResponse(code.Success.WithData(paths))
}

// logError records error log, including Trace ID
// logError 记录错误日志，包含 Trace ID
func (h *ShareHandler) logError(ctx context.Context, method string, err error) {
	traceID := middleware.GetTraceID(ctx)
	h.App.Logger().Error(method,
		zap.Error(err),
		zap.String("traceId", traceID),
	)
}
func (h *ShareHandler) getShareBaseUrl(c *gin.Context) string {
	cfg := h.App.Config().Server
	if cfg.WebGuiPort != "" && cfg.SharePort != "" {
		if cfg.ShareBaseUrl != "" {
			return cfg.ShareBaseUrl
		}
	}

	// Priority 1: ExtApiUrl
	if cfg.ExtApiUrl != "" {
		return cfg.ExtApiUrl
	}

	// Priority 2: Dynamic construction
	scheme := "http"
	if c.Request.TLS != nil || c.GetHeader("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}

	return fmt.Sprintf("%s://%s", scheme, c.Request.Host)
}

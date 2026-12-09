package domain

import (
	"context"
	"errors"
	"time"
)

var (
	ErrShareCancelled        = errors.New("share has been cancelled")
	ErrShareExpired          = errors.New("share has expired")
	ErrSharePasswordRequired = errors.New("share password required")
	ErrSharePasswordInvalid  = errors.New("share password invalid")
)

const (
	UserShareStatusActive  int64 = 1 // 有效
	UserShareStatusRevoked int64 = 2 // 已撤销
)

// UserShare 笔记分享领域模型
type UserShare struct {
	ID           int64               `json:"id"`
	UID          int64               `json:"uid"`            // 创建者 ID
	ResType      string              `json:"res_type"`       // 资源类型: note, file
	ResID        int64               `json:"res_id"`         // 资源 ID (note.id 或 file.id)
	Resources    map[string][]string `json:"res"`            // 资源授权列表 (JSON: {"note":["id1"],"file":["id2"]})
	Status       int64               `json:"status"`         // 状态: 1-有效, 2-已撤销
	ViewCount    int64               `json:"view_count"`     // 统计：访问次数
	LastViewedAt time.Time           `json:"last_viewed_at"` // 统计：最后访问时间
	ExpiresAt    time.Time           `json:"expires_at"`     // 过期时间
	Password     string              `json:"-"`              // 分享密码 (MD5)
	ShortLink    string              `json:"short_link"`     // 短链接
	CreatedAt    time.Time           `json:"created_at"`
	UpdatedAt    time.Time           `json:"updated_at"`
}

// UserShareRepository 用户分享持久化接口
type UserShareRepository interface {
	Create(ctx context.Context, uid int64, share *UserShare) error
	GetByID(ctx context.Context, uid int64, id int64) (*UserShare, error)
	GetByPath(ctx context.Context, uid int64, vaultID int64, pathHash string) (*UserShare, error)
	GetByRes(ctx context.Context, uid int64, resType string, resID int64) (*UserShare, error)

	// GetByResAnyStatus returns the latest share record of a resource regardless of status
	// (revoked rows included), newest first. Together with ReviveShare it lets re-sharing
	// reuse the original row so the slug (uid.sid-hmac) survives a cancel → re-share cycle.
	// GetByResAnyStatus 返回某资源最新一条分享记录（不限状态，含已撤销），按 id 取最新。
	// 与 ReviveShare 配合实现「再次分享复用原记录」，保证取消→再分享后 slug（uid.sid-hmac）不变。
	GetByResAnyStatus(ctx context.Context, uid int64, resType string, resID int64) (*UserShare, error)

	// ReviveShare re-activates a share row in place: status back to active, expiry reset to
	// the new request's value, password cleared (a re-share means "publish publicly"), and
	// updated_at bumped — a single-column Update does not touch timestamps.
	// ReviveShare 原地复活一条分享记录：状态改回有效，有效期按新请求重置，清空密码
	//（再次分享=公开语义），并同步 updated_at——单列 Update 不会触发时间戳更新。
	ReviveShare(ctx context.Context, uid int64, id int64, expiresAt time.Time) error

	UpdateResources(ctx context.Context, uid int64, id int64, resources map[string][]string) error
	UpdateStatus(ctx context.Context, uid int64, id int64, status int64) error
	UpdateStatusByRes(ctx context.Context, uid int64, resType string, resID int64, status int64) error
	UpdateViewStats(ctx context.Context, uid int64, id int64, viewCountIncr int64, lastViewedAt time.Time) error
	UpdatePassword(ctx context.Context, uid int64, id int64, password string) error
	UpdateExpiresAt(ctx context.Context, uid int64, id int64, expiresAt time.Time) error
	UpdateShortLink(ctx context.Context, uid int64, id int64, shortLink string) error
	ListByUID(ctx context.Context, uid int64, sortBy string, sortOrder string, offset, limit int) ([]*UserShare, error)
	CountByUID(ctx context.Context, uid int64) (int64, error)

	// ListByUIDFiltered lists a user's shares with the two filters the management API exposes.
	//
	// vault, when not empty, keeps only shares whose resource lives in that vault: a note share
	// whose note is in the vault, or a file share whose file is in it. includeRevoked widens the
	// status filter from "active only" to "active and revoked", which is what a management view
	// needs in order to show — and re-publish — a cancelled share.
	//
	// page is 1-based; pageSize <= 0 means "no limit", matching ListByUID's limit convention.
	// Rows are ordered newest first (created_at DESC, id DESC); the filtered list deliberately
	// has no caller-chosen sort, because the plugin that consumes it never asks for another one.
	//
	// ListByUIDFiltered 按管理接口暴露的两个条件列出用户的分享。
	//
	// vault 非空时只保留资源位于该仓库的分享：笔记分享看笔记所属仓库，文件分享看文件所属仓库。
	// includeRevoked 把状态过滤从「仅有效」放宽到「有效 + 已撤销」，管理视图需要它才能看到
	// ——并重新发布——一条已取消的分享。
	//
	// page 从 1 开始；pageSize <= 0 表示不限条数，与 ListByUID 的 limit 约定一致。
	// 结果按创建时间倒序（created_at DESC, id DESC）；该过滤列表刻意不提供调用方指定排序，
	// 因为消费它的插件从不要求别的排序。
	ListByUIDFiltered(ctx context.Context, uid int64, vault string, includeRevoked bool, page, pageSize int) ([]*UserShare, error)

	// CountByUIDFiltered counts the rows ListByUIDFiltered would return for the same filters.
	// CountByUIDFiltered 统计 ListByUIDFiltered 在相同过滤条件下会返回的行数。
	CountByUIDFiltered(ctx context.Context, uid int64, vault string, includeRevoked bool) (int64, error)
	// ListActiveNoteResIDs returns note res_ids for all active shares of a user
	// ListActiveNoteResIDs 返回该用户所有有效分享中 res_type='note' 的 res_id 列表
	ListActiveNoteResIDs(ctx context.Context, uid int64) ([]int64, error)

	// ListChangedNoteResIDs returns res_ids of note shares whose status changed after since,
	// split into active (added) and revoked (removed) slices.
	// ListChangedNoteResIDs 返回 updated_at > since 的 note 分享记录的 res_id，
	// 按状态分为 active（新增）和 revoked（取消）两组。
	ListChangedNoteResIDs(ctx context.Context, uid int64, since time.Time) (active []int64, revoked []int64, err error)
	// MigrateResID updates res_id and resources JSON for a share when a note/file is renamed.
	// MigrateResID 在笔记/文件重命名时更新分享记录的资源 ID 和资源列表。
	MigrateResID(ctx context.Context, uid int64, oldResID int64, newResID int64) error

	// DeleteByVaultID deletes all shares belonging to a vault (notes/files in that vault)
	// DeleteByVaultID 删除属于该仓库的所有分享记录（仓库下的笔记或文件）
	DeleteByVaultID(ctx context.Context, vaultID, uid int64) error
}

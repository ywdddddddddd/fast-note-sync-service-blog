package app

import (
	"strings"

	"github.com/haierkeys/fast-note-sync-service/internal/service"
	"go.uber.org/zap"
	"path/filepath"
)

// Services encapsulates all business service instances
type Services struct {
	VaultService       service.VaultService
	NoteService        service.NoteService
	UserService        service.UserService
	TokenService       service.TokenService
	FileService        service.FileService
	SettingService     service.SettingService
	NoteHistoryService service.NoteHistoryService
	ConflictService    service.ConflictService
	ShareService       service.ShareService
	NoteLinkService    service.NoteLinkService
	FolderService      service.FolderService
	StorageService     service.StorageService
	BackupService      service.BackupService
	GitSyncService     service.GitSyncService
	CloudflareService  service.CloudflareService
	SyncLogService     service.SyncLogService
	OIDCService        service.OIDCService
	FriendApplyService service.FriendApplyService
}

// shortLinkSigKey returns the key that signs built-in short link slugs: short-link.sig-key when
// set, otherwise security.share-token-key. Keeping the fallback means an existing deployment that
// never set sig-key keeps signing exactly what it always did.
//
// shortLinkSigKey 返回内置短链 slug 的签名密钥：short-link.sig-key 有值时用它，否则用
// security.share-token-key。保留回退意味着从未设置过 sig-key 的既有部署，签名行为与从前完全一致。
func shortLinkSigKey(cfg *AppConfig) string {
	if k := strings.TrimSpace(cfg.ShortLink.SigKey); k != "" {
		return k
	}
	return cfg.Security.ShareTokenKey
}

// initServices initializes all services
func initServices(cfg *AppConfig, infra *Infra, repos *Repositories, logger *zap.Logger) *Services {
	// Visit files live next to the text log, so the existing backup scripts and the operator's
	// mental model both already cover them.
	//
	// 访问文件与文本日志放在一起，因此既有备份脚本与运维人员的认知模型都已覆盖它们。
	accessLogDir := ""
	if cfg.Log.File != "" {
		accessLogDir = filepath.Dir(cfg.Log.File)
	}

	svcConfig := &service.ServiceConfig{
		BlogAccessLogDir: accessLogDir,
		User: service.UserServiceConfig{
			RegisterIsEnable: cfg.User.RegisterIsEnable,
			AdminUID:         cfg.User.AdminUID,
		},
		Token: service.TokenServiceConfig{
			WebGUILoginTokenExpiry: cfg.Security.WebGUILoginTokenExpiry,
			WebGUILoginTokenBindIP: *cfg.Security.WebGUILoginTokenBindIP,
		},
		App: service.AppServiceConfig{
			SoftDeleteRetentionTime: cfg.App.SoftDeleteRetentionTime,
			HistoryKeepVersions:     cfg.App.HistoryKeepVersions,
			HistorySaveDelay:        cfg.App.HistorySaveDelay,
			ShareTokenExpiry:        cfg.Security.ShareTokenExpiry,
			ShortLink: service.ShortLinkServiceConfig{
				Mode:     cfg.ShortLink.Mode,
				BaseURL:  cfg.ShortLink.BaseURL,
				APIKey:   cfg.ShortLink.APIKey,
				Password: cfg.ShortLink.Password,
				Cloaking: cfg.ShortLink.Cloaking,
				SigKey:   shortLinkSigKey(cfg),
				// The rotated-away key is passed through so slugs issued before the rotation
				// keep resolving; it is never used to sign.
				//
				// 轮换掉的旧密钥透传下去，使轮换前发出的 slug 继续可解析；它永远不会用于签发。
				LegacySigKey:     cfg.ShortLink.LegacySigKey,
				LegacyMaxShareID: cfg.ShortLink.LegacyMaxShareID,
			},
		},
	}

	s := &Services{}
	s.VaultService = service.NewVaultService(
		repos.VaultRepo,
		repos.NoteRepo,
		repos.FileRepo,
		repos.FolderRepo,
		repos.SyncLogRepo,
		repos.NoteHistoryRepo,
		repos.NoteLinkRepo,
		repos.SettingRepo,
		repos.NoteFTSRepo,
		repos.ShareRepo,
		repos.GitSyncRepo,
		repos.BackupRepo,
		logger,
	)
	s.StorageService = service.NewStorageService(repos.StorageRepo, &cfg.Storage)
	s.BackupService = service.NewBackupService(repos.BackupRepo, repos.NoteRepo, repos.FolderRepo, repos.FileRepo, repos.VaultRepo, s.StorageService, &cfg.Storage, cfg.App.TempPath, logger)
	s.GitSyncService = service.NewGitSyncService(repos.GitSyncRepo, repos.NoteRepo, repos.FolderRepo, repos.FileRepo, repos.VaultRepo, repos.SettingRepo, &cfg.Git, logger)

	// Initialize SyncLogService first, as NoteService/FileService/SettingService depend on it
	// SyncLogService 必须最先初始化，因为其他服务依赖它
	s.SyncLogService = service.NewSyncLogService(repos.SyncLogRepo, logger)

	s.FolderService = service.NewFolderService(repos.FolderRepo, repos.NoteRepo, repos.FileRepo, s.VaultService, s.BackupService, s.GitSyncService, s.SyncLogService, infra.workerPool)
	s.NoteService = service.NewNoteService(repos.UserRepo, repos.NoteRepo, repos.NoteLinkRepo, repos.FileRepo, repos.ShareRepo, repos.NoteHistoryRepo, s.VaultService, s.FolderService, s.BackupService, s.GitSyncService, s.SyncLogService, svcConfig)
	s.TokenService = service.NewTokenService(repos.AuthTokenRepo, repos.AuthTokenLogRepo, infra.TokenManager, logger, svcConfig.Token)
	s.UserService = service.NewUserService(repos.UserRepo, infra.TokenManager, s.TokenService, logger, svcConfig)
	s.OIDCService = service.NewOIDCService(repos.UserRepo, repos.OIDCIdentityRepo, s.TokenService)
	s.FileService = service.NewFileService(repos.UserRepo, repos.FileRepo, repos.NoteRepo, s.VaultService, s.FolderService, s.BackupService, s.GitSyncService, s.SyncLogService, svcConfig)
	s.SettingService = service.NewSettingService(repos.SettingRepo, s.VaultService, s.SyncLogService, svcConfig)
	s.NoteHistoryService = service.NewNoteHistoryService(repos.NoteHistoryRepo, repos.NoteRepo, repos.UserRepo, s.VaultService, s.FolderService, s.NoteService, s.BackupService, s.GitSyncService, logger, &svcConfig.App)
	s.ConflictService = service.NewConflictService(repos.NoteRepo, s.VaultService, logger)
	s.ShareService = service.NewShareService(repos.ShareRepo, infra.TokenManager, repos.NoteRepo, repos.NoteLinkRepo, repos.FileRepo, repos.VaultRepo, repos.NoteFTSRepo, logger, svcConfig)
	// Friend applications use the blog section directly rather than a copy in ServiceConfig:
	// the only values they need are the Bark key and server, both of which live there.
	//
	// 友链申请直接使用 blog 配置段，而不是在 ServiceConfig 里再抄一份：
	// 它只需要 Bark key 与服务器地址，两者都在那里。
	s.FriendApplyService = service.NewFriendApplyService(repos.FriendApplyRepo, logger, &cfg.Blog)
	s.NoteLinkService = service.NewNoteLinkService(repos.NoteLinkRepo, repos.NoteRepo, s.VaultService)
	s.CloudflareService = service.NewCloudflareService(logger)

	return s
}

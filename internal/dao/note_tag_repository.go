package dao

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/internal/model"
	"gorm.io/gorm"
)

type noteTagRepository struct {
	dao *Dao
	// migrated tracks the *gorm.DB instance that has already run AutoMigrate("NoteTag")
	// for each uid, so repeated calls do not issue DDL checks on every read/write, while
	// still re-running AutoMigrate if the connection cache evicts and rebuilds the DB.
	// migrated 缓存每个 uid 已完成 AutoMigrate("NoteTag") 的 *gorm.DB 实例，避免每次调用
	// 重复执行 DDL 检查；若连接池驱逐后重建了新的 *gorm.DB，指针变化会触发重新迁移。
	migrated  sync.Map // map[int64]*gorm.DB
	migrateMu sync.Mutex
}

// NewNoteTagRepository creates a NoteTagRepository backed by the per-user database.
// NewNoteTagRepository 创建基于用户库的 NoteTagRepository。
func NewNoteTagRepository(dao *Dao) domain.NoteTagRepository {
	return &noteTagRepository{dao: dao}
}

// GetKey returns the per-user database key shared with noteRepository, so note_tag
// writes are serialized on the same per-user write queue as note writes.
// GetKey 返回与 noteRepository 相同的用户库键，使 note_tag 写入与 note 写入共用同一个
// per-user 写队列串行化。
func (r *noteTagRepository) GetKey(uid int64) string {
	return "user_" + strconv.FormatInt(uid, 10)
}

func (r *noteTagRepository) db(uid int64) (*gorm.DB, error) {
	d := r.dao.ResolveDB(r.GetKey(uid))
	if d == nil {
		return nil, gorm.ErrInvalidDB
	}

	if cached, ok := r.migrated.Load(uid); ok && cached.(*gorm.DB) == d {
		return d, nil
	}

	r.migrateMu.Lock()
	defer r.migrateMu.Unlock()
	if cached, ok := r.migrated.Load(uid); ok && cached.(*gorm.DB) == d {
		return d, nil
	}
	if err := model.AutoMigrate(d, "NoteTag"); err != nil {
		return nil, err
	}
	r.migrated.Store(uid, d)
	return d, nil
}

// executeWrite runs a note_tag write through the per-user write queue when a queue
// manager is injected (same key as noteRepository), falling back to a direct write
// with retry when no queue manager exists (e.g. during upgrade/migration).
// executeWrite 在注入写队列管理器时通过 per-user 写队列执行 note_tag 写入（与
// noteRepository 同 key）；升级/迁移阶段 Dao 未注入写队列管理器时回退为带重试的直接写入。
func (r *noteTagRepository) executeWrite(ctx context.Context, uid int64, fn func(d *gorm.DB) error) error {
	if r.dao.WriteQueueManager() != nil {
		return r.dao.ExecuteWriteWithRetry(ctx, uid, r, func(d *gorm.DB) error {
			if _, err := r.db(uid); err != nil {
				return err
			}
			return fn(d)
		})
	}
	return r.dao.WithRetry(func() error {
		d, err := r.db(uid)
		if err != nil {
			return err
		}
		return fn(d.WithContext(ctx))
	})
}

func (r *noteTagRepository) ReplaceForNote(ctx context.Context, noteID int64, tags []string, vaultID, uid int64, source string) error {
	tags = normalizeTags(tags)
	return r.executeWrite(ctx, uid, func(d *gorm.DB) error {
		d = d.WithContext(ctx)
		return d.Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("note_id = ? AND uid = ?", noteID, uid).
				Delete(&model.NoteTag{}).Error; err != nil {
				return err
			}
			if len(tags) == 0 {
				return nil
			}
			rows := make([]*model.NoteTag, 0, len(tags))
			for _, tag := range tags {
				rows = append(rows, &model.NoteTag{
					NoteID:  noteID,
					Tag:     tag,
					VaultID: vaultID,
					UID:     uid,
					Source:  source,
				})
			}
			return tx.CreateInBatches(rows, 200).Error
		})
	})
}

func (r *noteTagRepository) DeleteByNoteID(ctx context.Context, noteID, uid int64) error {
	return r.executeWrite(ctx, uid, func(d *gorm.DB) error {
		return d.WithContext(ctx).Where("note_id = ? AND uid = ?", noteID, uid).
			Delete(&model.NoteTag{}).Error
	})
}

func (r *noteTagRepository) DeleteByVaultID(ctx context.Context, vaultID, uid int64) error {
	return r.executeWrite(ctx, uid, func(d *gorm.DB) error {
		return d.WithContext(ctx).Where("vault_id = ? AND uid = ?", vaultID, uid).
			Delete(&model.NoteTag{}).Error
	})
}

func (r *noteTagRepository) ListByVault(ctx context.Context, vaultID, uid int64, prefix, scope string, limit int) ([]*domain.TagCount, error) {
	d, err := r.db(uid)
	if err != nil {
		return nil, err
	}
	type row struct {
		Tag   string
		Count int
	}
	var rows []row
	q := d.WithContext(ctx).Model(&model.NoteTag{}).
		Select("tag, COUNT(DISTINCT note_id) AS count").
		Where("vault_id = ? AND uid = ?", vaultID, uid)
	if p := strings.TrimSpace(prefix); p != "" {
		q = q.Where("LOWER(tag) LIKE ?", strings.ToLower(p)+"%")
	}
	// scope: 'frontmatter' keeps frontmatter-only tags, 'inline' keeps inline-only
	// ones, 'all'/empty keeps every source. A tag seen in both places is counted
	// under both scopes, so the two lists are not a partition of 'all'.
	// scope：frontmatter 只看仅在 frontmatter 出现的标签，inline 只看仅内联出现的，
	// all/空 看全部来源。两处都出现的标签会同时计入两个 scope，因此两者不是 all 的划分。
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "frontmatter":
		q = q.Where("source = ?", TagSourceFrontmatter)
	case "inline":
		q = q.Where("source = ?", TagSourceInline)
	}
	q = q.Group("tag").Order("count DESC, tag ASC")
	if limit > 0 {
		q = q.Limit(limit)
	}
	if err := q.Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]*domain.TagCount, 0, len(rows))
	for _, r := range rows {
		out = append(out, &domain.TagCount{Tag: r.Tag, Count: r.Count})
	}
	return out, nil
}

func (r *noteTagRepository) GetTagsByNoteID(ctx context.Context, noteID, uid int64) ([]string, error) {
	d, err := r.db(uid)
	if err != nil {
		return nil, err
	}
	var tags []string
	if err := d.WithContext(ctx).Model(&model.NoteTag{}).
		Where("note_id = ? AND uid = ?", noteID, uid).
		Order("tag ASC").Pluck("tag", &tags).Error; err != nil {
		return nil, err
	}
	return tags, nil
}

func (r *noteTagRepository) RebuildForVault(ctx context.Context, vaultID, uid int64) (int, error) {
	d, err := r.db(uid)
	if err != nil {
		return 0, err
	}
	var notes []*model.Note
	if err := d.WithContext(ctx).Select("id", "content").
		Where("vault_id = ? AND action <> ?", vaultID, "delete").
		Find(&notes).Error; err != nil {
		return 0, err
	}
	if err := r.DeleteByVaultID(ctx, vaultID, uid); err != nil {
		return 0, err
	}
	written := 0
	for _, n := range notes {
		// Note bodies live in files; the column only holds bodies not yet moved to one.
		// 笔记正文存于文件；数据库列仅保留尚未迁移到文件的正文。
		content, exists, err := r.dao.LoadContentFromFile(r.dao.GetNoteFolderPath(uid, n.ID), "content.txt")
		if err != nil || !exists {
			content = n.Content
		}
		tags, source := ExtractTags(content)
		if len(tags) == 0 {
			continue
		}
		if err := r.ReplaceForNote(ctx, n.ID, tags, vaultID, uid, source); err != nil {
			return written, err
		}
		written += len(tags)
	}
	return written, nil
}

// normalizeTags reuses the shared tag grammar: trim '#', drop blanks, de-dupe
// case-insensitively (original casing preserved), then sort for stable output.
// normalizeTags 复用统一的标签规则：去掉 '#'、剔除空值、忽略大小写去重（保留原始大小写），再排序以稳定输出。
func normalizeTags(tags []string) []string {
	out := dedupeTags(tags)
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out
}

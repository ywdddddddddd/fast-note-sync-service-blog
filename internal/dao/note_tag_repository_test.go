package dao

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	glebarezsqlite "github.com/glebarez/sqlite"
	"github.com/haierkeys/fast-note-sync-service/internal/config"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/internal/model"
	"github.com/haierkeys/fast-note-sync-service/pkg/util"
	"github.com/haierkeys/fast-note-sync-service/pkg/writequeue"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type tagCountPair struct {
	Tag   string
	Count int
}

func toTagCounts(tags []*domain.TagCount) []tagCountPair {
	out := make([]tagCountPair, 0, len(tags))
	for _, t := range tags {
		out = append(out, tagCountPair{Tag: t.Tag, Count: t.Count})
	}
	return out
}

func newNoteTagTestDao(t *testing.T, enableQueue bool, wqm *writequeue.Manager) (*Dao, *gorm.DB) {
	t.Helper()
	t.Chdir(t.TempDir())
	dbPath := filepath.Join("storage", "database", "db.sqlite3")
	require.NoError(t, os.MkdirAll(filepath.Dir(dbPath), 0755))

	db, err := gorm.Open(glebarezsqlite.Open(dbPath), &gorm.Config{})
	require.NoError(t, err)

	cfg := &config.DatabaseConfig{
		Type:             "sqlite",
		Path:             dbPath,
		EnableWriteQueue: util.Ptr(enableQueue),
	}
	opts := []DaoOption{
		WithConfig(cfg),
		WithUserDatabaseConfig(cfg),
		WithLogger(zap.NewNop()),
	}
	if wqm != nil {
		opts = append(opts, WithWriteQueueManager(wqm))
	}
	d := New(db, context.Background(), opts...)

	t.Cleanup(func() {
		d.CleanupConnections(-time.Second)
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return d, db
}

func TestNoteTagRepository_CRUDAndRebuild(t *testing.T) {
	d, _ := newNoteTagTestDao(t, false, nil)
	ctx := context.Background()
	repo := NewNoteTagRepository(d).(*noteTagRepository)

	require.Equal(t, "user_1", repo.GetKey(1))

	// ReplaceForNote normalizes and replaces tags for a note.
	require.NoError(t, repo.ReplaceForNote(ctx, 101, []string{"Go", "#SQL", "go", "  "}, 1, 1, TagSourceFrontmatter))
	require.NoError(t, repo.ReplaceForNote(ctx, 102, []string{"SQL"}, 1, 1, TagSourceInline))

	tags, err := repo.GetTagsByNoteID(ctx, 101, 1)
	require.NoError(t, err)
	require.Equal(t, []string{"Go", "SQL"}, tags)

	counts, err := repo.ListByVault(ctx, 1, 1, "", "", 0)
	require.NoError(t, err)
	require.Equal(t, []tagCountPair{{Tag: "SQL", Count: 2}, {Tag: "Go", Count: 1}}, toTagCounts(counts))

	// Scope and prefix filters.
	fmCounts, err := repo.ListByVault(ctx, 1, 1, "", "frontmatter", 0)
	require.NoError(t, err)
	require.Equal(t, []tagCountPair{{Tag: "Go", Count: 1}, {Tag: "SQL", Count: 1}}, toTagCounts(fmCounts))

	inlineCounts, err := repo.ListByVault(ctx, 1, 1, "", "inline", 0)
	require.NoError(t, err)
	require.Equal(t, []tagCountPair{{Tag: "SQL", Count: 1}}, toTagCounts(inlineCounts))

	prefixCounts, err := repo.ListByVault(ctx, 1, 1, "s", "", 0)
	require.NoError(t, err)
	require.Equal(t, []tagCountPair{{Tag: "SQL", Count: 2}}, toTagCounts(prefixCounts))

	// DeleteByNoteID removes one note's tags only.
	require.NoError(t, repo.DeleteByNoteID(ctx, 101, 1))
	tags, err = repo.GetTagsByNoteID(ctx, 101, 1)
	require.NoError(t, err)
	require.Empty(t, tags)
	tags, err = repo.GetTagsByNoteID(ctx, 102, 1)
	require.NoError(t, err)
	require.Equal(t, []string{"SQL"}, tags)

	// DeleteByVaultID clears the whole vault.
	require.NoError(t, repo.DeleteByVaultID(ctx, 1, 1))
	counts, err = repo.ListByVault(ctx, 1, 1, "", "", 0)
	require.NoError(t, err)
	require.Empty(t, counts)

	// RebuildForVault scans live notes (skipping deleted rows and other vaults) and
	// prefers content.txt over the DB content column.
	userDB := d.ResolveDB("user_1")
	require.NotNil(t, userDB)
	require.NoError(t, model.AutoMigrate(userDB, "Note"))
	require.NoError(t, userDB.Create([]*model.Note{
		{ID: 1, VaultID: 1, Path: "a.md", PathHash: "a", Action: "create", Content: "#file"},
		{ID: 2, VaultID: 1, Path: "b.md", PathHash: "b", Action: "create", Content: "---\ntags: [fm]\n---\n#inline"},
		{ID: 3, VaultID: 1, Path: "c.md", PathHash: "c", Action: "delete", Content: "#deleted"},
		{ID: 4, VaultID: 2, Path: "d.md", PathHash: "d", Action: "create", Content: "#othervault"},
		{ID: 5, VaultID: 1, Path: "e.md", PathHash: "e", Action: "create", Content: "#fromdb"},
	}).Error)
	folder := d.GetNoteFolderPath(1, 5)
	require.NoError(t, d.SaveContentToFile(folder, "content.txt", "#fromfile"))

	written, err := repo.RebuildForVault(ctx, 1, 1)
	require.NoError(t, err)
	require.Equal(t, 4, written)

	counts, err = repo.ListByVault(ctx, 1, 1, "", "", 0)
	require.NoError(t, err)
	require.Equal(t, []tagCountPair{
		{Tag: "file", Count: 1},
		{Tag: "fm", Count: 1},
		{Tag: "fromfile", Count: 1},
		{Tag: "inline", Count: 1},
	}, toTagCounts(counts))

	// AutoMigrate cache is keyed by (uid, *gorm.DB) and refreshes after connection eviction.
	db1, err := repo.db(1)
	require.NoError(t, err)
	cached, ok := repo.migrated.Load(int64(1))
	require.True(t, ok)
	require.Equal(t, db1, cached.(*gorm.DB))

	d.CleanupConnections(-time.Second)
	db2 := d.ResolveDB("user_1")
	require.NotNil(t, db2)
	require.NotEqual(t, db1, db2)

	db3, err := repo.db(1)
	require.NoError(t, err)
	require.Equal(t, db2, db3)
	cached, ok = repo.migrated.Load(int64(1))
	require.True(t, ok)
	require.Equal(t, db2, cached.(*gorm.DB))
}

func TestNoteTagRepository_ConcurrentWritesWithQueue(t *testing.T) {
	wqm := writequeue.New(&writequeue.Config{
		QueueCapacity: 200,
		WriteTimeout:  10 * time.Second,
		IdleTimeout:   time.Minute,
	}, zap.NewNop())
	t.Cleanup(func() {
		_ = wqm.Shutdown(context.Background())
	})

	d, _ := newNoteTagTestDao(t, true, wqm)
	require.Equal(t, wqm, d.WriteQueueManager())

	ctx := context.Background()
	repo := NewNoteTagRepository(d)

	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers*3)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			noteID := int64(i + 1)
			if err := repo.ReplaceForNote(ctx, noteID, []string{"shared", fmt.Sprintf("tag-%02d", i)}, 1, 1, TagSourceInline); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	counts, err := repo.ListByVault(ctx, 1, 1, "", "", 0)
	require.NoError(t, err)
	require.Len(t, counts, workers+1)
	byTag := map[string]int{}
	for _, c := range counts {
		byTag[c.Tag] = c.Count
	}
	require.Equal(t, workers, byTag["shared"])
	for i := 0; i < workers; i++ {
		require.Equal(t, 1, byTag[fmt.Sprintf("tag-%02d", i)])
	}

	// Concurrent replace on the same note IDs must not lose updates or error.
	var wg2 sync.WaitGroup
	errs2 := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg2.Add(1)
		go func(i int) {
			defer wg2.Done()
			if err := repo.ReplaceForNote(ctx, int64(i+1), []string{"shared2"}, 1, 1, TagSourceInline); err != nil {
				errs2 <- err
			}
		}(i)
	}
	wg2.Wait()
	close(errs2)
	for err := range errs2 {
		require.NoError(t, err)
	}

	counts, err = repo.ListByVault(ctx, 1, 1, "", "", 0)
	require.NoError(t, err)
	require.Equal(t, []tagCountPair{{Tag: "shared2", Count: workers}}, toTagCounts(counts))

	// RebuildForVault with the write queue injected must not deadlock.
	userDB := d.ResolveDB("user_1")
	require.NoError(t, model.AutoMigrate(userDB, "Note"))
	require.NoError(t, userDB.Create(&model.Note{
		ID: 900, VaultID: 1, Path: "q.md", PathHash: "q", Action: "create", Content: "#queued",
	}).Error)

	rebuildCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	written, err := repo.RebuildForVault(rebuildCtx, 1, 1)
	require.NoError(t, err)
	require.Equal(t, 1, written)
}

func TestNoteTagRepository_WriteFallbackWithoutQueueManager(t *testing.T) {
	// Mirrors upgrade/migration: EnableWriteQueue defaults to true, but the Dao used
	// by MigrationManager has no write queue manager injected.
	d, _ := newNoteTagTestDao(t, true, nil)
	require.Nil(t, d.WriteQueueManager())

	ctx := context.Background()
	repo := NewNoteTagRepository(d)

	require.NoError(t, repo.ReplaceForNote(ctx, 1, []string{"fallback"}, 1, 1, TagSourceInline))
	require.NoError(t, repo.DeleteByNoteID(ctx, 1, 1))
	require.NoError(t, repo.DeleteByVaultID(ctx, 1, 1))

	userDB := d.ResolveDB("user_1")
	require.NoError(t, model.AutoMigrate(userDB, "Note"))
	require.NoError(t, userDB.Create(&model.Note{
		ID: 1, VaultID: 1, Path: "a.md", PathHash: "a", Action: "create", Content: "#upgrade",
	}).Error)

	written, err := repo.RebuildForVault(ctx, 1, 1)
	require.NoError(t, err)
	require.Equal(t, 1, written)
}

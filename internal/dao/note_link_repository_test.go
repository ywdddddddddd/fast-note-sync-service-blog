package dao

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/haierkeys/fast-note-sync-service/internal/config"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/pkg/util"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func TestNoteLinkRepository_ListSourceNoteIDsWithAnchorLinks(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "fast-note-sync-service-notelink-test-*")
	require.NoError(t, err)
	origWd, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(tempDir))
	defer func() {
		_ = os.Chdir(origWd)
		_ = os.RemoveAll(tempDir)
	}()

	require.NoError(t, os.MkdirAll(filepath.Join("storage", "database"), 0755))
	dbPath := filepath.Join("storage", "database", "db.sqlite3")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	require.NoError(t, err)
	defer func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	}()

	dbCfg := &config.DatabaseConfig{
		Type:             "sqlite",
		Path:             dbPath,
		EnableWriteQueue: util.Ptr(false),
	}
	daoInst := New(db, context.Background(),
		WithConfig(dbCfg),
		WithUserDatabaseConfig(dbCfg),
		WithLogger(zap.NewNop()),
	)
	repo := NewNoteLinkRepository(daoInst)

	ctx := context.Background()
	const uid = int64(1)

	// Empty table -> 0 results.
	ids, err := repo.ListSourceNoteIDsWithAnchorLinks(ctx, uid)
	require.NoError(t, err)
	require.Empty(t, ids)

	// Seed clean + '#' + '^' + duplicate source_note_id rows.
	require.NoError(t, repo.CreateBatch(ctx, []*domain.NoteLink{
		{SourceNoteID: 10, TargetPath: "放下#一", TargetPathHash: util.EncodeHash32("放下#一"), VaultID: 1},
		{SourceNoteID: 10, TargetPath: "放下#^p-1", TargetPathHash: util.EncodeHash32("放下#^p-1"), VaultID: 1},
		{SourceNoteID: 20, TargetPath: "第3章-1^b2", TargetPathHash: util.EncodeHash32("第3章-1^b2"), VaultID: 1},
		{SourceNoteID: 30, TargetPath: "干净笔记", TargetPathHash: util.EncodeHash32("干净笔记"), VaultID: 1},
	}, uid))

	ids, err = repo.ListSourceNoteIDsWithAnchorLinks(ctx, uid)
	require.NoError(t, err)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	require.Equal(t, []int64{10, 20}, ids)

	// Replace dirty links with clean normalized links -> 0 results (idempotent).
	require.NoError(t, repo.DeleteBySourceNoteID(ctx, 10, uid))
	require.NoError(t, repo.CreateBatch(ctx, []*domain.NoteLink{
		{SourceNoteID: 10, TargetPath: "放下", TargetPathHash: util.EncodeHash32("放下"), VaultID: 1},
	}, uid))
	require.NoError(t, repo.DeleteBySourceNoteID(ctx, 20, uid))

	ids, err = repo.ListSourceNoteIDsWithAnchorLinks(ctx, uid)
	require.NoError(t, err)
	require.Empty(t, ids)
}

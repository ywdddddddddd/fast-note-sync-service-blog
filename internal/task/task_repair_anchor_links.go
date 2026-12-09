package task

import (
	"context"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"go.uber.org/zap"
)

// RepairAnchorNoteLinksTask runs once at startup to rebuild legacy note_link rows whose
// target_path still includes unnormalized '#' or '^' anchor fragments. When no dirty rows
// exist it returns immediately without rewriting any note.
// RepairAnchorNoteLinksTask 启动时一次性检查并修复 note_link 中残留的带 '#' / '^' 锚点旧记录；
// 无脏数据时立即跳过。
type RepairAnchorNoteLinksTask struct {
	app    *app.App
	logger *zap.Logger
}

func (t *RepairAnchorNoteLinksTask) Name() string {
	return "RepairAnchorNoteLinks"
}

func (t *RepairAnchorNoteLinksTask) LoopInterval() time.Duration {
	return 0
}

func (t *RepairAnchorNoteLinksTask) IsStartupRun() bool {
	return true
}

func (t *RepairAnchorNoteLinksTask) Run(ctx context.Context) error {
	if t.app == nil || t.app.UserRepo == nil || t.app.NoteService == nil {
		return nil
	}
	uids, err := t.app.UserRepo.GetAllUIDs(ctx)
	if err != nil {
		t.logger.Error("RepairAnchorNoteLinksTask: failed to get all user UIDs", zap.Error(err))
		return err
	}

	var totalNotes, totalBefore, totalAfter int
	for _, uid := range uids {
		repaired, before, after, err := t.app.NoteService.RepairAnchorNoteLinks(ctx, uid)
		if err != nil {
			t.logger.Warn("RepairAnchorNoteLinksTask: failed for user",
				zap.Int64("uid", uid),
				zap.Error(err))
			continue
		}
		if repaired > 0 {
			totalNotes += repaired
			totalBefore += before
			totalAfter += after
			t.logger.Warn("RepairAnchorNoteLinksTask: rebuilt anchor note_link index for user",
				zap.Int64("uid", uid),
				zap.Int("repairedNotes", repaired),
				zap.Int("beforeLinks", before),
				zap.Int("afterLinks", after))
		}
	}

	if totalNotes > 0 {
		t.logger.Warn("RepairAnchorNoteLinksTask: completed",
			zap.Int("repairedNotes", totalNotes),
			zap.Int("beforeLinks", totalBefore),
			zap.Int("afterLinks", totalAfter))
	} else {
		t.logger.Info("RepairAnchorNoteLinksTask: no unnormalized anchor links found, skipped")
	}
	return nil
}

func NewRepairAnchorNoteLinksTask(appContainer *app.App) (Task, error) {
	return &RepairAnchorNoteLinksTask{
		app:    appContainer,
		logger: appContainer.Logger(),
	}, nil
}

func init() {
	RegisterWithApp(func(appContainer *app.App) (Task, error) {
		return NewRepairAnchorNoteLinksTask(appContainer)
	})
}

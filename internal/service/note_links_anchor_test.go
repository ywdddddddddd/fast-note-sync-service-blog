package service

import (
	"context"
	"strings"
	"testing"

	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	domainmocks "github.com/haierkeys/fast-note-sync-service/internal/domain/mocks"
	"github.com/haierkeys/fast-note-sync-service/pkg/util"
	"github.com/stretchr/testify/mock"
)

// inMemoryNoteLinkRepo implements domain.NoteLinkRepository for testing UpdateNoteLinks and
// RepairAnchorNoteLinks end-to-end (including idempotency) without SQLite boilerplate.
type inMemoryNoteLinkRepo struct {
	bySource map[int64][]*domain.NoteLink
}

func newInMemoryNoteLinkRepo() *inMemoryNoteLinkRepo {
	return &inMemoryNoteLinkRepo{bySource: make(map[int64][]*domain.NoteLink)}
}

func (r *inMemoryNoteLinkRepo) CreateBatch(_ context.Context, links []*domain.NoteLink, _ int64) error {
	for _, l := range links {
		cp := *l
		r.bySource[l.SourceNoteID] = append(r.bySource[l.SourceNoteID], &cp)
	}
	return nil
}

func (r *inMemoryNoteLinkRepo) DeleteBySourceNoteID(_ context.Context, sourceNoteID, _ int64) error {
	delete(r.bySource, sourceNoteID)
	return nil
}

func (r *inMemoryNoteLinkRepo) GetBacklinks(_ context.Context, targetPathHash string, vaultID, _ int64) ([]*domain.NoteLink, error) {
	return r.GetBacklinksByHashes(context.Background(), []string{targetPathHash}, vaultID, 0)
}

func (r *inMemoryNoteLinkRepo) GetBacklinksByHashes(_ context.Context, targetPathHashes []string, vaultID, _ int64) ([]*domain.NoteLink, error) {
	want := make(map[string]struct{}, len(targetPathHashes))
	for _, h := range targetPathHashes {
		want[h] = struct{}{}
	}
	seen := make(map[int64]bool)
	var out []*domain.NoteLink
	for srcID, list := range r.bySource {
		for _, l := range list {
			if l.VaultID != vaultID {
				continue
			}
			if _, ok := want[l.TargetPathHash]; ok && !seen[srcID] {
				seen[srcID] = true
				cp := *l
				out = append(out, &cp)
			}
		}
	}
	return out, nil
}

func (r *inMemoryNoteLinkRepo) GetOutlinks(_ context.Context, sourceNoteID, _ int64) ([]*domain.NoteLink, error) {
	list := r.bySource[sourceNoteID]
	out := make([]*domain.NoteLink, 0, len(list))
	for _, l := range list {
		cp := *l
		out = append(out, &cp)
	}
	return out, nil
}

func (r *inMemoryNoteLinkRepo) DeleteByVaultID(_ context.Context, vaultID, _ int64) error {
	for srcID, list := range r.bySource {
		var kept []*domain.NoteLink
		for _, l := range list {
			if l.VaultID != vaultID {
				kept = append(kept, l)
			}
		}
		if len(kept) == 0 {
			delete(r.bySource, srcID)
		} else {
			r.bySource[srcID] = kept
		}
	}
	return nil
}

func (r *inMemoryNoteLinkRepo) ListSourceNoteIDsWithAnchorLinks(_ context.Context, _ int64) ([]int64, error) {
	var ids []int64
	for srcID, list := range r.bySource {
		for _, l := range list {
			if strings.Contains(l.TargetPath, "#") || strings.Contains(l.TargetPath, "^") {
				ids = append(ids, srcID)
				break
			}
		}
	}
	return ids, nil
}

func (r *inMemoryNoteLinkRepo) ListByVault(_ context.Context, vaultID, _ int64, limit int) ([]*domain.NoteLink, error) {
	var out []*domain.NoteLink
	for _, list := range r.bySource {
		for _, l := range list {
			if l.VaultID != vaultID {
				continue
			}
			cp := *l
			out = append(out, &cp)
			if limit > 0 && len(out) >= limit {
				return out, nil
			}
		}
	}
	return out, nil
}

func TestUpdateNoteLinks_NormalizesAnchorsAndDeduplicates(t *testing.T) {
	repo := newInMemoryNoteLinkRepo()
	svc := &noteService{noteLinkRepo: repo}

	content := strings.Join([]string{
		"参考 [[5、下颌第一磨牙#牙根|牙根解剖]] 和 [[5、下颌第一磨牙#牙冠|牙冠]]",
		"还有块引用 [[5、下颌第一磨牙#^p-1]]、裸块引用 [[5、下颌第一磨牙^p-2]] 以及 [[5、下颌第一磨牙.md#咬合面]]",
		"同篇跳转 [[#本节标题]] [[#^local-1]] [[^local-2]] [[ .md#空 ]]",
		"嵌套路径 [[（1）口腔笔记\\口解笔记\\3、前磨牙.md#形态]]",
		"嵌入同一目标 ![[5、下颌第一磨牙#牙根]]",
	}, "\n")

	svc.UpdateNoteLinks(context.Background(), 42, content, 1, 1)

	got, err := repo.GetOutlinks(context.Background(), 42, 1)
	if err != nil {
		t.Fatalf("GetOutlinks error: %v", err)
	}
	// Expect exactly 3 records:
	//   1) 5、下颌第一磨牙 (IsEmbed=false, deduplicated across 5 anchor variants)
	//   2) （1）口腔笔记/口解笔记/3、前磨牙 (IsEmbed=false)
	//   3) 5、下颌第一磨牙 (IsEmbed=true)
	if len(got) != 3 {
		t.Fatalf("got %d links, want 3: %+v", len(got), got)
	}

	wantNormalA := util.EncodeHash32("5、下颌第一磨牙")
	wantNormalB := util.EncodeHash32("（1）口腔笔记/口解笔记/3、前磨牙")
	var foundA, foundB, foundEmbedA bool
	for _, l := range got {
		if strings.Contains(l.TargetPath, "#") || strings.Contains(l.TargetPath, "^") {
			t.Errorf("unnormalized anchor leaked into TargetPath: %q", l.TargetPath)
		}
		switch {
		case !l.IsEmbed && l.TargetPath == "5、下颌第一磨牙" && l.TargetPathHash == wantNormalA:
			foundA = true
		case !l.IsEmbed && l.TargetPath == "（1）口腔笔记/口解笔记/3、前磨牙" && l.TargetPathHash == wantNormalB:
			foundB = true
		case l.IsEmbed && l.TargetPath == "5、下颌第一磨牙" && l.TargetPathHash == wantNormalA:
			foundEmbedA = true
		default:
			t.Errorf("unexpected link record: %+v", l)
		}
	}
	if !foundA || !foundB || !foundEmbedA {
		t.Errorf("missing expected links: foundA=%v foundB=%v foundEmbedA=%v", foundA, foundB, foundEmbedA)
	}
}

func TestUpdateNoteLinks_OnlySameNoteAnchorsSkipsCreateBatch(t *testing.T) {
	linkRepo := new(domainmocks.MockNoteLinkRepository)
	linkRepo.On("DeleteBySourceNoteID", mock.Anything, int64(7), int64(1)).Return(nil)

	svc := &noteService{noteLinkRepo: linkRepo}
	svc.UpdateNoteLinks(context.Background(), 7, "仅同篇 [[#标题]] 与 [[#^p-1]]", 1, 1)

	linkRepo.AssertCalled(t, "DeleteBySourceNoteID", mock.Anything, int64(7), int64(1))
	linkRepo.AssertNotCalled(t, "CreateBatch", mock.Anything, mock.Anything, mock.Anything)
}

func TestRepairAnchorNoteLinks_RebuildsDirtyNotesAndIsIdempotent(t *testing.T) {
	linkRepo := newInMemoryNoteLinkRepo()
	noteRepo := new(domainmocks.MockNoteRepository)

	// Seed legacy dirty rows:
	// - Note 10: two dirty anchor links pointing to the same target + one clean link
	// - Note 11: only same-note anchor link (should end up with 0 links)
	// - Note 12: soft-deleted note with stale dirty link (should be purged)
	// - Note 13: already clean note (must NOT be touched)
	_ = linkRepo.CreateBatch(context.Background(), []*domain.NoteLink{
		{SourceNoteID: 10, TargetPath: "放下#一", TargetPathHash: util.EncodeHash32("放下#一"), VaultID: 1},
		{SourceNoteID: 10, TargetPath: "放下#^p-2", TargetPathHash: util.EncodeHash32("放下#^p-2"), VaultID: 1},
		{SourceNoteID: 10, TargetPath: "第3章-1", TargetPathHash: util.EncodeHash32("第3章-1"), VaultID: 1},
		{SourceNoteID: 11, TargetPath: "#小节", TargetPathHash: util.EncodeHash32("#小节"), VaultID: 1},
		{SourceNoteID: 12, TargetPath: "旧目标^b1", TargetPathHash: util.EncodeHash32("旧目标^b1"), VaultID: 1},
		{SourceNoteID: 13, TargetPath: "干净目标", TargetPathHash: util.EncodeHash32("干净目标"), VaultID: 1},
	}, 1)

	noteRepo.On("GetByID", mock.Anything, int64(10), int64(1)).Return(&domain.Note{
		ID:      10,
		VaultID: 1,
		Action:  domain.NoteActionModify,
		Content: "[[放下#一]] [[放下#^p-2]] [[第3章-1]]",
	}, nil)
	noteRepo.On("GetByID", mock.Anything, int64(11), int64(1)).Return(&domain.Note{
		ID:      11,
		VaultID: 1,
		Action:  domain.NoteActionModify,
		Content: "[[#小节]]",
	}, nil)
	noteRepo.On("GetByID", mock.Anything, int64(12), int64(1)).Return(&domain.Note{
		ID:      12,
		VaultID: 1,
		Action:  domain.NoteActionDelete,
		Content: "[[旧目标^b1]]",
	}, nil)

	svc := &noteService{noteRepo: noteRepo, noteLinkRepo: linkRepo}

	// First run: repairs notes 10, 11, 12; leaves note 13 untouched.
	repaired, before, after, err := svc.RepairAnchorNoteLinks(context.Background(), 1)
	if err != nil {
		t.Fatalf("first RepairAnchorNoteLinks error: %v", err)
	}
	if repaired != 3 || before != 5 || after != 2 {
		t.Fatalf("first run = (repaired=%d, before=%d, after=%d), want (3, 5, 2)", repaired, before, after)
	}

	// Verify rebuilt links for note 10 match normalized hashes.
	n10Links, _ := linkRepo.GetOutlinks(context.Background(), 10, 1)
	if len(n10Links) != 2 {
		t.Fatalf("note 10 links = %d, want 2: %+v", len(n10Links), n10Links)
	}
	// Verify note 11 and note 12 now have 0 links, and note 13 was untouched.
	if l11, _ := linkRepo.GetOutlinks(context.Background(), 11, 1); len(l11) != 0 {
		t.Errorf("note 11 links = %d, want 0", len(l11))
	}
	if l12, _ := linkRepo.GetOutlinks(context.Background(), 12, 1); len(l12) != 0 {
		t.Errorf("note 12 links = %d, want 0", len(l12))
	}
	if l13, _ := linkRepo.GetOutlinks(context.Background(), 13, 1); len(l13) != 1 || l13[0].TargetPath != "干净目标" {
		t.Errorf("note 13 should be untouched, got %+v", l13)
	}
	noteRepo.AssertNotCalled(t, "GetByID", mock.Anything, int64(13), int64(1))

	// Second run: strictly idempotent (0 notes touched, 0 links).
	repaired2, before2, after2, err2 := svc.RepairAnchorNoteLinks(context.Background(), 1)
	if err2 != nil {
		t.Fatalf("second RepairAnchorNoteLinks error: %v", err2)
	}
	if repaired2 != 0 || before2 != 0 || after2 != 0 {
		t.Fatalf("second run = (%d, %d, %d), want (0, 0, 0)", repaired2, before2, after2)
	}
}

func TestAskExpandLinks_MatchesShortNameBacklink(t *testing.T) {
	basePath := "（4）其它/随笔/放下.md"
	shortHash := util.EncodeHash32("放下")

	links := new(domainmocks.MockNoteLinkRepository)
	links.On("GetOutlinks", mock.Anything, int64(209), int64(1)).Return([]*domain.NoteLink{}, nil)
	links.On("GetBacklinksByHashes", mock.Anything, mock.MatchedBy(func(hs []string) bool {
		for _, h := range hs {
			if h == shortHash {
				return true
			}
		}
		return false
	}), int64(2), int64(1)).Return([]*domain.NoteLink{
		{SourceNoteID: 102, TargetPath: "放下", TargetPathHash: shortHash, IsEmbed: false},
	}, nil)

	s := &shareService{noteLinkRepo: links}
	baseNote := &askNote{ID: 209, VaultID: 2, Path: basePath, Hash: util.EncodeHash32(basePath), Title: "放下"}
	srcNote := &askNote{ID: 102, VaultID: 2, Path: "（4）其它/生前我须久睡（3）.md", Title: "生前我须久睡（3）"}
	corpus := &askCorpus{
		notes:  []*askNote{baseNote, srcNote},
		byHash: map[string]*askNote{shortHash: baseNote},
		byID:   map[int64]*askNote{209: baseNote, 102: srcNote},
	}

	expanded := askExpandLinks(context.Background(), s, 1, corpus, []*askHit{{note: baseNote, score: 10}}, 5)
	if len(expanded) != 2 || expanded[1].note.ID != 102 {
		t.Fatalf("expected backlink note 102 to be expanded, got %+v", expanded)
	}
	links.AssertExpectations(t)
}

package routers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/pkg/code"
	"github.com/stretchr/testify/assert"
)

func newBlogAudioTestApp(t *testing.T) *app.App {
	t.Helper()
	container := app.NewTestApp(&app.Services{})
	container.Config().Storage.LocalFS.SavePath = filepath.Join(t.TempDir(), "uploads")
	if err := os.MkdirAll(blogAudioDir(container), 0o755); err != nil {
		t.Fatalf("mkdir audio dir: %v", err)
	}
	return container
}

// TestBlogAudioFileRouteRejectsManifestAndMatchesManifest pins that GET /blog/audio/:file
// never serves audio.json or unreferenced/mismatched files, and only serves <slug>.mp3 /
// <slug>.timings.json when audio.json currently references them.
//
// TestBlogAudioFileRouteRejectsManifestAndMatchesManifest 钉住 GET /blog/audio/:file 绝不提供
// audio.json 或未被清单引用的文件，并且只在 audio.json 当前引用时提供 <slug>.mp3 与
// <slug>.timings.json。
func TestBlogAudioFileRouteRejectsManifestAndMatchesManifest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	container := newBlogAudioTestApp(t)
	audioDir := blogAudioDir(container)

	if err := blogAudioManifestApply(container, func(m *blogAudioManifest) {
		m.Items["demo-123"] = blogAudioManifestEntry{
			File:     "demo-123.mp3",
			Timings:  "demo-123.timings.json",
			TextHash: "abc123456789",
			Path:     "notes/demo.md",
		}
	}); err != nil {
		t.Fatalf("seed manifest: %v", err)
	}
	for name, content := range map[string]string{
		"demo-123.mp3":          "mp3-bytes",
		"demo-123.timings.json": `{"version":1}`,
		"unlisted.mp3":          "orphan-mp3",
		"other.timings.json":    `{"version":1}`,
		"demo-123.json":         `{"bad":true}`,
	} {
		if err := os.WriteFile(filepath.Join(audioDir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	serve := func(file string) (int, *httptest.ResponseRecorder) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "file", Value: file}}
		c.Request = httptest.NewRequest(http.MethodGet, "/blog/audio/"+url.PathEscape(file), nil)
		serveBlogAudioFile(c, container)
		return c.Writer.Status(), w
	}

	rejected := []string{
		"audio.json",
		"demo-123.json",
		"../audio.json",
		"demo-123..mp3",
		"unlisted.mp3",
		"other.timings.json",
		"demo-123.mp3.tmp",
		"sources.json",
		"",
	}
	for _, file := range rejected {
		status, w := serve(file)
		assert.Equal(t, http.StatusNotFound, status, "file %q must be rejected", file)
		assert.Zero(t, w.Body.Len(), "file %q must return an empty body", file)
	}

	mp3Status, mp3 := serve("demo-123.mp3")
	assert.Equal(t, http.StatusOK, mp3Status)
	assert.Equal(t, "audio/mpeg", mp3.Header().Get("Content-Type"))
	assert.Equal(t, "mp3-bytes", mp3.Body.String())

	timingsStatus, timings := serve("demo-123.timings.json")
	assert.Equal(t, http.StatusOK, timingsStatus)
	assert.Equal(t, "application/json; charset=utf-8", timings.Header().Get("Content-Type"))
	assert.Equal(t, `{"version":1}`, timings.Body.String())

	// Legacy manifest entries omitting timings still resolve <slug>.timings.json.
	if err := blogAudioManifestApply(container, func(m *blogAudioManifest) {
		m.Items["legacy-slug"] = blogAudioManifestEntry{
			File: "legacy-slug.mp3",
			Path: "notes/demo.md",
		}
	}); err != nil {
		t.Fatalf("seed legacy manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(audioDir, "legacy-slug.mp3"), []byte("legacy-mp3"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(audioDir, "legacy-slug.timings.json"), []byte(`{"version":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	legacyMP3Status, legacyMP3 := serve("legacy-slug.mp3")
	assert.Equal(t, http.StatusOK, legacyMP3Status)
	assert.Equal(t, "legacy-mp3", legacyMP3.Body.String())
	legacyTimingsStatus, legacyTimings := serve("legacy-slug.timings.json")
	assert.Equal(t, http.StatusOK, legacyTimingsStatus)
	assert.Equal(t, `{"version":1}`, legacyTimings.Body.String())

	// A manifest row whose File does not match its own slug must not authorize either name.
	if err := blogAudioManifestApply(container, func(m *blogAudioManifest) {
		m.Items["mismatch-slug"] = blogAudioManifestEntry{
			File:    "demo-123.mp3",
			Timings: "demo-123.timings.json",
			Path:    "notes/demo.md",
		}
	}); err != nil {
		t.Fatalf("seed mismatch manifest: %v", err)
	}
	mismatchMP3Status, _ := serve("mismatch-slug.mp3")
	mismatchTimingsStatus, _ := serve("mismatch-slug.timings.json")
	assert.Equal(t, http.StatusNotFound, mismatchMP3Status)
	assert.Equal(t, http.StatusNotFound, mismatchTimingsStatus)
}

// TestBlogAudioWriteAtomicUniqueTempAndCleanup pins that atomic writes use unique temporary
// files, leave no .tmp debris on success or rename failure, preserve 0o644 permissions, and
// survive concurrent writers without colliding.
//
// TestBlogAudioWriteAtomicUniqueTempAndCleanup 钉住原子写入使用唯一临时文件：成功或重命名失败后
// 都不遗留 .tmp 文件，保持 0o644 权限，并能承受并发写入而不互相冲突。
func TestBlogAudioWriteAtomicUniqueTempAndCleanup(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "demo.mp3")
	timingsDst := filepath.Join(dir, "demo.timings.json")

	const workers = 12
	const rounds = 8
	var wg sync.WaitGroup
	errCh := make(chan error, workers*2)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			targetMP3 := dst
			targetTimings := timingsDst
			if runtime.GOOS == "windows" {
				// Windows MoveFileEx rejects concurrent replace-rename onto the exact same path.
				targetMP3 = filepath.Join(dir, fmt.Sprintf("demo-%d.mp3", idx))
				targetTimings = filepath.Join(dir, fmt.Sprintf("demo-%d.timings.json", idx))
			}
			for r := 0; r < rounds; r++ {
				payload := []byte(fmt.Sprintf("mp3-%d-%d", idx, r))
				if err := blogAudioWriteAtomic(targetMP3, payload); err != nil {
					errCh <- fmt.Errorf("write mp3: %w", err)
					return
				}
				if err := blogAudioWriteBytesAtomic(targetTimings, []byte(fmt.Sprintf(`{"r":%d}`, r))); err != nil {
					errCh <- fmt.Errorf("write timings: %w", err)
					return
				}
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Errorf("concurrent atomic write failed: %v", err)
	}

	entries, err := os.ReadDir(dir)
	assert.NoError(t, err)
	for _, e := range entries {
		assert.False(t, strings.HasSuffix(e.Name(), ".tmp"), "leftover temp file %q", e.Name())
	}
	checkDst := dst
	if runtime.GOOS == "windows" {
		checkDst = filepath.Join(dir, "demo-0.mp3")
	}
	st, err := os.Stat(checkDst)
	assert.NoError(t, err)
	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(0o644), st.Mode().Perm())
	}
	data, err := os.ReadFile(checkDst)
	assert.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(data), "mp3-"), "unexpected payload %q", string(data))

	// Renaming onto a directory fails; the temporary file must still be cleaned up.
	blocked := filepath.Join(dir, "blocked.mp3")
	assert.NoError(t, os.Mkdir(blocked, 0o755))
	assert.Error(t, blogAudioWriteAtomic(blocked, []byte("x")))
	entries, err = os.ReadDir(dir)
	assert.NoError(t, err)
	for _, e := range entries {
		assert.False(t, strings.HasSuffix(e.Name(), ".tmp"), "temp file %q leaked after rename error", e.Name())
	}
}

// TestBlogAudioManifestConcurrentApplyPreservesPathAndStale pins that manifest updates under
// blogAudioManifestApply never drop sibling rows, preserve Path so blogAudioMarkStalePath can
// match subsequent note edits, and clear Stale on regeneration.
//
// TestBlogAudioManifestConcurrentApplyPreservesPathAndStale 钉住 blogAudioManifestApply 下的清单更新
// 绝不丢失兄弟条目，保留 Path 以便后续笔记修改触发 blogAudioMarkStalePath，并在重生成时清除 Stale。
func TestBlogAudioManifestConcurrentApplyPreservesPathAndStale(t *testing.T) {
	container := newBlogAudioTestApp(t)

	var wg sync.WaitGroup
	errCh := make(chan error, 4)
	for _, pair := range [][2]string{
		{"slug-a", "notes/a.md"},
		{"slug-b", "notes/b.md"},
		{"slug-c", "notes/c.md"},
	} {
		wg.Add(1)
		go func(slug, notePath string) {
			defer wg.Done()
			err := blogAudioManifestApply(container, func(m *blogAudioManifest) {
				m.Items[slug] = blogAudioManifestEntry{
					File:     slug + ".mp3",
					Timings:  slug + ".timings.json",
					Path:     strings.TrimSpace(" " + notePath + " "),
					TextHash: "h-" + slug,
					Stale:    false,
				}
			})
			if err != nil {
				errCh <- err
			}
		}(pair[0], pair[1])
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent manifest apply failed: %v", err)
	}

	m := blogAudioManifestFresh(container)
	for _, want := range [][2]string{
		{"slug-a", "notes/a.md"},
		{"slug-b", "notes/b.md"},
		{"slug-c", "notes/c.md"},
	} {
		e, ok := m.Items[want[0]]
		assert.True(t, ok, "manifest row %s was lost", want[0])
		assert.Equal(t, want[1], e.Path)
		assert.False(t, e.Stale)
	}

	assert.True(t, blogAudioMarkStalePath(container, " notes/a.md "))
	m = blogAudioManifestFresh(container)
	assert.True(t, m.Items["slug-a"].Stale)
	assert.False(t, m.Items["slug-b"].Stale)
	assert.Equal(t, "notes/a.md", m.Items["slug-a"].Path)

	// Regeneration clears Stale while retaining Path for future invalidations.
	assert.NoError(t, blogAudioManifestApply(container, func(manifest *blogAudioManifest) {
		manifest.Items["slug-a"] = blogAudioManifestEntry{
			File:     "slug-a.mp3",
			Timings:  "slug-a.timings.json",
			TextHash: "h-slug-a-v2",
			UID:      blogAudioOwnerUID(container),
			Path:     strings.TrimSpace(" notes/a.md "),
			Stale:    false,
		}
	}))
	m = blogAudioManifestFresh(container)
	assert.False(t, m.Items["slug-a"].Stale)
	assert.Equal(t, "notes/a.md", m.Items["slug-a"].Path)
	assert.True(t, blogAudioMarkStalePath(container, "notes/a.md"))
}

// TestBlogAudioEnsureTextOnlyDropsOnUnpublished pins that transient render errors leave the
// manifest row and audio files intact for retry, while unpublished/missing-note errors drop the
// manifest row and its files.
//
// TestBlogAudioEnsureTextOnlyDropsOnUnpublished 钉住：瞬时渲染错误保留清单行与音频文件以便重试，
// 而取消发布/笔记不存在的错误才删除清单行及其文件。
func TestBlogAudioEnsureTextOnlyDropsOnUnpublished(t *testing.T) {
	container := newBlogAudioTestApp(t)
	seed := func(slug string) {
		t.Helper()
		assert.NoError(t, blogAudioManifestApply(container, func(m *blogAudioManifest) {
			m.Items[slug] = blogAudioManifestEntry{
				File:     slug + ".mp3",
				Timings:  slug + ".timings.json",
				TextHash: "h1",
				Path:     "notes/" + slug + ".md",
			}
		}))
		for _, name := range []string{slug + ".mp3", slug + ".timings.json"} {
			assert.NoError(t, os.WriteFile(filepath.Join(blogAudioDir(container), name), []byte("data"), 0o644))
		}
	}
	assertKept := func(t *testing.T, slug string) {
		t.Helper()
		m := blogAudioManifestFresh(container)
		e, ok := m.Items[slug]
		assert.True(t, ok, "manifest row %s must remain", slug)
		assert.Equal(t, "notes/"+slug+".md", e.Path)
		for _, name := range []string{slug + ".mp3", slug + ".timings.json"} {
			_, err := os.Stat(filepath.Join(blogAudioDir(container), name))
			assert.NoError(t, err, "%s must remain", name)
		}
	}
	assertDropped := func(t *testing.T, slug string) {
		t.Helper()
		m := blogAudioManifestFresh(container)
		_, ok := m.Items[slug]
		assert.False(t, ok, "manifest row %s must be dropped", slug)
		for _, name := range []string{slug + ".mp3", slug + ".timings.json"} {
			_, err := os.Stat(filepath.Join(blogAudioDir(container), name))
			assert.True(t, os.IsNotExist(err), "%s must be removed", name)
		}
	}

	// Transient errors must not drop the manifest or delete existing audio files.
	for _, transient := range []error{
		context.DeadlineExceeded,
		errors.New("database is locked"),
		fmt.Errorf("render failed: %w", errors.New("temporary template error")),
	} {
		const slug = "slug-transient"
		seed(slug)
		g := &blogAudioGen{
			app: container,
			render: func(ctx context.Context, s string) (*dto.BlogPostDTO, error) {
				return nil, transient
			},
		}
		err := g.ensureText(&blogAudioJob{Slug: slug})
		assert.Error(t, err)
		assert.NotContains(t, err.Error(), "no longer published")
		assertKept(t, slug)
	}

	// Genuinely unpublished/missing errors drop the manifest row and files.
	for _, unavailable := range []error{
		code.ErrorShareNotFound,
		code.ErrorNoteNotFound,
		fmt.Errorf("wrapped: %w", domain.ErrShareCancelled),
	} {
		const slug = "slug-unpublished"
		seed(slug)
		g := &blogAudioGen{
			app: container,
			render: func(ctx context.Context, s string) (*dto.BlogPostDTO, error) {
				return nil, unavailable
			},
		}
		err := g.ensureText(&blogAudioJob{Slug: slug})
		assert.ErrorContains(t, err, "article is no longer published")
		assertDropped(t, slug)
	}

	assert.False(t, isBlogAudioUnpublishedErr(nil))
	assert.False(t, isBlogAudioUnpublishedErr(errors.New("boom")))
	assert.True(t, isBlogAudioUnpublishedErr(code.ErrorShareNotFound))
	assert.True(t, isBlogAudioUnpublishedErr(fmt.Errorf("wrap: %w", code.ErrorNoteNotFound)))
}

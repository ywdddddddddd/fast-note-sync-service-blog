package routers

// Blog audio ("听全文") plumbing: the manifest the article page reads, the public sources list
// the local bulk generator matches against, the on-demand prepare/status endpoints, and the
// byte route that serves the MP3s.
//
// The article page always renders the entry. If audio.json has no entry yet, the player offers
// to generate it after showing an estimate; the TTS sidecar does the work and the manifest is
// updated, so the next visitor (and the current one) can play immediately.
//
// 博客「听全文」的服务端部分：文章页读取的清单、本地批量生成器用来匹配的公开来源表、按需
// prepare/status 端点，以及提供 MP3 字节的下载路由。
//
// 文章页始终渲染入口。audio.json 还没有条目时，播放器先显示预计时间，确认后由 TTS sidecar 生成
// 并更新清单，因此下一位访客（以及当前访客）随后都能直接播放。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	"github.com/haierkeys/fast-note-sync-service/pkg/util"
)

// blogPostAudioView is what the article template needs to render the one-line entry.
// Everything else (sentence timings) is fetched by the player on first click, so an article
// that has audio does not grow by the size of its transcript.
//
// blogPostAudioView 是文章模板渲染那一行入口所需的全部数据。
// 其余内容（句子时间轴）由播放器在首次点击时按需拉取，因此有音频的文章不会因为逐句时间轴
// 而变重。
type blogPostAudioView struct {
	Slug     string
	Src      string
	Timings  string
	TextHash string
	Ready    bool
}

type blogAudioManifestEntry struct {
	File     string `json:"file"`
	Timings  string `json:"timings,omitempty"`
	TextHash string `json:"textHash"`
	Duration int64  `json:"duration"`
	Voice    string `json:"voice"`

	// UID scopes the row to a blog owner. It is what lets the sweep of unpublished articles
	// touch only this owner's rows; a row without it (written before this field existed) is never
	// swept, which is the conservative direction.
	//
	// UID 把行限定到某个博客所有者。正是它让「不再公开的文章」的清理只碰自己的行；没有它的行
	// （本字段存在之前写入的）永不清理，这是保守的方向。
	UID int64 `json:"uid,omitempty"`
	// Path is the source note path, so a note write can invalidate its audio row without listing
	// every share first.
	//
	// Path 是来源笔记路径，使一次笔记写入无需先列举所有分享就能失效它自己的音频行。
	Path string `json:"path,omitempty"`
	// Stale records that the article changed after this audio was generated. It is persisted
	// before the (debounced) job is enqueued, so a restart inside that window still knows the
	// audio is out of date — that is the whole reason it is a field and not a memory flag.
	//
	// Stale 记录这份音频生成之后文章变过。它在（防抖后的）任务入队之前就已持久化，因此在该窗口内
	// 重启仍知道音频过期——这正是它是字段而不是内存标记的全部原因。
	Stale bool `json:"stale,omitempty"`
	// Chunks is the ordered list of segment hashes this MP3 was concatenated from. It is the
	// mark set of the orphan sweep: a segment is kept exactly as long as some entry names it.
	//
	// Chunks 是这份 MP3 拼接时用的有序分片哈希列表。它就是孤儿清理的标记集：只要还有条目点名，
	// 分片就会被保留。
	Chunks []string `json:"chunks,omitempty"`
}

// blogAudioManifestWriteMu serialises every read-modify-write of audio.json.
//
// There are three writers now — the generator, the stale marker on the note-write path, and the
// sweep of unpublished rows — and each of them does fresh/read-modify/store. Without one lock the
// last writer wins and a generation can silently erase the Stale flag of a note saved while it
// ran (and the reverse).
//
// blogAudioManifestWriteMu 串行化 audio.json 的每一次读-改-写。
//
// 现在有三个写入方——生成器、笔记写入路径上的失效标记、不再公开行的清理——每个都是
// fresh/读-改-/store。没有单一锁，最后一个写入方赢，一次生成可能静静抹掉它运行期间保存的笔记的
// Stale 标记（反之亦然）。
var blogAudioManifestWriteMu sync.Mutex

// blogAudioManifestApply runs fn against a freshly read manifest and stores the result.
//
// blogAudioManifestApply 对刚读出的清单执行 fn，并把结果存回。
func blogAudioManifestApply(a *app.App, fn func(*blogAudioManifest)) error {
	blogAudioManifestWriteMu.Lock()
	defer blogAudioManifestWriteMu.Unlock()
	m := blogAudioManifestFresh(a)
	fn(m)
	return blogAudioManifestStore(a, m)
}

// blogAudioMarkStalePath marks the row whose source path matches. It reports whether a row
// matched; no match is normal (most notes have no audio) and costs one file read.
//
// blogAudioMarkStalePath 标记来源路径匹配的那一行。它报告是否有行命中；没有命中是常态
// （大部分笔记没有音频），代价是一次文件读。
func blogAudioMarkStalePath(a *app.App, notePath string) bool {
	notePath = strings.TrimSpace(notePath)
	if notePath == "" {
		return false
	}
	if _, err := os.Stat(blogAudioManifestPath(a)); err != nil {
		return false
	}
	hit := false
	_ = blogAudioManifestApply(a, func(m *blogAudioManifest) {
		for slug, e := range m.Items {
			if e.Path != notePath || e.Stale {
				continue
			}
			e.Stale = true
			m.Items[slug] = e
			hit = true
		}
	})
	return hit
}

// blogAudioMarkStaleSlugs marks the named rows stale.
// blogAudioMarkStaleSlugs 把指名行标记为过期。
func blogAudioMarkStaleSlugs(a *app.App, slugs []string) {
	if len(slugs) == 0 {
		return
	}
	if _, err := os.Stat(blogAudioManifestPath(a)); err != nil {
		return
	}
	want := make(map[string]struct{}, len(slugs))
	for _, s := range slugs {
		want[s] = struct{}{}
	}
	_ = blogAudioManifestApply(a, func(m *blogAudioManifest) {
		for slug, e := range m.Items {
			if _, ok := want[slug]; !ok || e.Stale {
				continue
			}
			e.Stale = true
			m.Items[slug] = e
		}
	})
}

// blogAudioManifestDrop removes one row, files included.
//
// The MP3 and its timeline are deleted too: leaving them would keep an article that is no longer
// public downloadable by URL.
//
// blogAudioManifestDrop 删掉一行，连同文件。
//
// MP3 与它的时间轴也一并删掉：留着它们等于让一篇不再公开的文章仍可按 URL 下载。
func blogAudioManifestDrop(a *app.App, slug string) error {
	if !blogAudioSlugRe.MatchString(slug) {
		return fmt.Errorf("invalid slug")
	}
	err := blogAudioManifestApply(a, func(m *blogAudioManifest) {
		delete(m.Items, slug)
	})
	for _, name := range []string{slug + ".mp3", slug + ".timings.json"} {
		_ = os.Remove(filepath.Join(blogAudioDir(a), name))
	}
	return err
}

// blogAudioManifestDropUnpublished removes this owner's rows whose slug is no longer published.
//
// It is the other half of the publication trigger: revoking a share, deleting a note or locking
// one behind a password all mean "this audio may no longer be served", and the manifest is the
// only place that still knows the slug.
//
// blogAudioManifestDropUnpublished 删掉该所有者名下、slug 已不再公开的行。
//
// 它是发布触发器的另一半：撤销分享、删除笔记或加密码上锁，都意味着「这份音频不能再被提供」，
// 而清单是唯一还记得 slug 的地方。
func blogAudioManifestDropUnpublished(a *app.App, uid int64, live map[string]struct{}) int {
	if _, err := os.Stat(blogAudioManifestPath(a)); err != nil {
		return 0
	}
	dropped := make([]string, 0, 4)
	_ = blogAudioManifestApply(a, func(m *blogAudioManifest) {
		for slug, e := range m.Items {
			if e.UID != uid || e.UID == 0 {
				continue
			}
			if _, ok := live[slug]; ok {
				continue
			}
			delete(m.Items, slug)
			dropped = append(dropped, slug)
		}
	})
	for _, slug := range dropped {
		for _, name := range []string{slug + ".mp3", slug + ".timings.json"} {
			_ = os.Remove(filepath.Join(blogAudioDir(a), name))
		}
	}
	return len(dropped)
}

type blogAudioManifest struct {
	Version int                               `json:"version"`
	Items   map[string]blogAudioManifestEntry `json:"items"`
}

type blogAudioStatusResponse struct {
	Status      string `json:"status"`
	EstimateSec int64  `json:"estimateSec,omitempty"`
	Error       string `json:"error,omitempty"`
	Src         string `json:"src,omitempty"`
	Timings     string `json:"timings,omitempty"`
	TextHash    string `json:"textHash,omitempty"`
}

var (
	blogAudioManifestMu  sync.Mutex
	blogAudioManifestVal *blogAudioManifest
	blogAudioManifestAt  int64
)

var blogAudioFileRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// blogAudioDir lives next to the upload directory rather than inside it: uploads are sync
// payloads, while these files are generated assets with a different lifecycle.
//
// blogAudioDir 与上传目录平级而不是在其内部：uploads 是同步载荷，这些是生命周期不同的生成资源。
func blogAudioDir(appContainer *app.App) string {
	save := appContainer.Config().Storage.LocalFS.SavePath
	if save == "" {
		save = "storage/uploads"
	}
	return filepath.Join(filepath.Dir(save), "blog-audio")
}

func blogAudioManifestPath(appContainer *app.App) string {
	return filepath.Join(blogAudioDir(appContainer), "audio.json")
}

// blogAudioManifestCached returns the manifest, reloading it when the file's mtime changes.
// The generator rewrites it on every run, and re-reading a small JSON file on each article
// render would be wasted work.
//
// blogAudioManifestCached 返回清单，并在文件 mtime 变化时重载。生成器每次运行都会重写它，
// 而每次渲染文章都重读一个小 JSON 是白费工。
func blogAudioManifestCached(appContainer *app.App) *blogAudioManifest {
	p := blogAudioManifestPath(appContainer)
	st, err := os.Stat(p)
	if err != nil {
		return nil
	}

	blogAudioManifestMu.Lock()
	if blogAudioManifestVal != nil && blogAudioManifestAt == st.ModTime().UnixNano() {
		m := blogAudioManifestVal
		blogAudioManifestMu.Unlock()
		return m
	}
	blogAudioManifestMu.Unlock()

	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var m blogAudioManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil
	}

	blogAudioManifestMu.Lock()
	blogAudioManifestVal = &m
	blogAudioManifestAt = st.ModTime().UnixNano()
	blogAudioManifestMu.Unlock()
	return &m
}

// blogAudioViewForArticle always returns a view so the entry exists on every article. Ready is
// false when audio.json has no usable entry yet; the player then asks the server to generate.
//
// blogAudioViewForArticle 总是返回一个视图，使每篇文章都有入口。audio.json 还没有可用条目时
// Ready 为 false，播放器随后请求服务端生成。
func blogAudioViewForArticle(appContainer *app.App, slug string) *blogPostAudioView {
	v := &blogPostAudioView{
		Slug:    slug,
		Src:     "/blog/audio/" + slug + ".mp3",
		Timings: "/blog/audio/" + slug + ".timings.json",
	}
	m := blogAudioManifestCached(appContainer)
	if m == nil {
		return v
	}
	e, ok := m.Items[slug]
	if !ok || e.File == "" {
		return v
	}
	q := ""
	if h := strings.TrimSpace(e.TextHash); h != "" {
		q = "?v=" + blogAudioHashPrefix(h)
	}
	timings := e.Timings
	if timings == "" {
		timings = strings.TrimSuffix(e.File, filepath.Ext(e.File)) + ".timings.json"
	}
	v.Ready = true
	v.Src = "/blog/audio/" + e.File + q
	v.Timings = "/blog/audio/" + timings + q
	v.TextHash = e.TextHash
	return v
}

// blogAudioReady returns a ready response only when the manifest entry exists and its MP3 is
// actually on disk. A manifest row whose file was deleted must not claim readiness.
//
// blogAudioReady 只在清单条目存在且 MP3 真在磁盘上时返回 ready。文件被删掉的清单行不能声称就绪。
func blogAudioReady(appContainer *app.App, slug string) *blogAudioStatusResponse {
	m := blogAudioManifestCached(appContainer)
	if m == nil {
		return nil
	}
	e, ok := m.Items[slug]
	if !ok || e.File == "" {
		return nil
	}
	st, err := os.Stat(filepath.Join(blogAudioDir(appContainer), e.File))
	if err != nil || st.IsDir() {
		return nil
	}
	timings := e.Timings
	if timings == "" {
		timings = strings.TrimSuffix(e.File, filepath.Ext(e.File)) + ".timings.json"
	}
	q := ""
	if h := strings.TrimSpace(e.TextHash); h != "" {
		q = "?v=" + blogAudioHashPrefix(h)
	}
	return &blogAudioStatusResponse{
		Status:   blogAudioReadyStatus,
		Src:      "/blog/audio/" + e.File + q,
		Timings:  "/blog/audio/" + timings + q,
		TextHash: e.TextHash,
	}
}

// registerBlogAudioRoutes wires the audio surfaces. All of them must be registered before the
// "/blog/:slug" catch-all, for the same reason as the feed and the shelf: these are endpoints,
// not notes.
//
// registerBlogAudioRoutes 注册音频入口。和其它字面端点一样，必须排在 "/blog/:slug" 之前：
// 这些是接口，不是笔记。
func registerBlogAudioRoutes(r *gin.RouterGroup, appContainer *app.App, shareSvc service.ShareService) {
	gen := blogAudioGenFor(appContainer)
	// Background jobs render the note themselves, through the same share service the reader's
	// page uses. A slug that no longer resolves is exactly how "the article stopped being public"
	// reaches the generator.
	//
	// 后台任务自己通过读者页面用的同一个分享服务渲染笔记。slug 解析不到，正是「文章不再公开」
	// 传到生成器的方式。
	gen.render = func(ctx context.Context, slug string) (*dto.BlogPostDTO, error) {
		return shareSvc.RenderBlogBySlug(ctx, slug)
	}
	// The upload-triggered lane: note writes and publication changes land here.
	// 上传触发的通道：笔记写入与发布状态变更都落在这里。
	blogAudioSyncHubFor(appContainer, gen, shareSvc.ListBlogEntries)

	// The player bundle. Immutable like the other /blog/*.js files: the tag carries
	// ?v=<process start> and the bundle is compiled into the binary, so a deploy changes the URL
	// and nobody keeps yesterday's player. (no-cache bought nothing here: the response had no
	// validator, so every page re-downloaded the bundle.)
	//
	// 播放器脚本。与其余 /blog/*.js 一样按 immutable 缓存：标签带 ?v=<进程启动时刻>，
	// 而脚本编译在二进制里，部署后 URL 就变了，没人会继续用昨天的播放器。
	// （no-cache 在这里什么都换不来：响应没有验证器，每个页面都要重下整份脚本。）
	r.GET("/blog/audio.js", func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		c.Header("Content-Type", "application/javascript; charset=utf-8")
		c.Header("Cache-Control", blogAssetCacheControl)
		c.String(http.StatusOK, blogAudioScript)
	})

	// First click on an article without audio asks the server to build it. The handler renders
	// the note once to know the current text hash, so a stale manifest entry is detected and a
	// changed article is regenerated instead of playing the previous voice.
	//
	// 第一次点击没有音频的文章时，请求服务端生成。处理器渲染一次笔记以取得当前正文哈希，
	// 因此过期的清单条目会被发现，改过的文章会重新生成而不是播放旧嗓音。
	r.POST("/blog/audio/prepare", func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		var req struct {
			Slug string `json:"slug"`
		}
		// The body is one short slug; anything larger is not a client this endpoint serves.
		// 请求体只有一个短 slug；比这更大的都不属于这个端点要服务的客户端。
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		slug := strings.TrimSpace(req.Slug)
		if !blogAudioSlugRe.MatchString(slug) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid slug"})
			return
		}
		post, err := shareSvc.RenderBlogBySlug(c.Request.Context(), slug)
		if err != nil {
			// Never distinguish "never existed" from "unpublished" for a public caller.
			// 对公开调用者绝不区分「从未存在」与「已取消发布」。
			c.JSON(http.StatusNotFound, gin.H{"error": "not available"})
			return
		}
		body := sanitizeImages(externalizeLinks(post.HTML))
		_, body = extractTOC(body)
		fullText, sentences, blocks := blogAudioExtractBlocks(body)
		if strings.TrimSpace(fullText) == "" {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "no speakable text"})
			return
		}
		textHash := blogAudioTextHash(fullText)

		// A job already in flight wins over the manifest. During a regeneration the old row is
		// still on disk; reporting it as ready is exactly what made the player accept the
		// previous, shorter audio and skip the job it had just requested.
		//
		// 正在进行的任务优先于清单。重生成期间旧条目仍在磁盘上；把它报告为 ready 正是播放器
		// 接受上一版更短音频、把它刚请求的任务晾在一边的原因。
		if st := gen.status(slug); st != nil {
			switch st.Status {
			case blogAudioQueued, blogAudioGenerating:
				c.JSON(http.StatusOK, blogAudioStatusResponse{
					Status:      st.Status,
					EstimateSec: st.Estimate,
				})
				return
			}
		}

		if ready := blogAudioReady(appContainer, slug); ready != nil && ready.TextHash == textHash {
			c.JSON(http.StatusOK, ready)
			return
		}

		estimate := blogAudioEstimate(fullText)
		job := &blogAudioJob{
			Slug:      slug,
			TextHash:  textHash,
			Text:      fullText,
			Sentences: sentences,
			Blocks:    blocks,
			Path:      post.Path,
			Voice:     blogAudioDefaultVoice,
			Estimate:  estimate,
		}
		status, est, ok := gen.enqueue(job)
		if !ok {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "生成队列已满，请稍后再试"})
			return
		}
		if status == blogAudioReadyStatus {
			// enqueue only returns ready after checking the manifest and the file. Return the
			// real URLs instead of a bare status, which the client cannot play.
			//
			// enqueue 只有在核对过清单与文件后才返回 ready。这里返回真实 URL，而不是客户端无法
			// 播放的裸状态。
			if ready := blogAudioReady(appContainer, slug); ready != nil {
				c.JSON(http.StatusOK, ready)
				return
			}
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "生成状态已失效，请重试"})
			return
		}
		c.JSON(http.StatusOK, blogAudioStatusResponse{Status: status, EstimateSec: est})
	})

	// Poll target while a job is running. no-store: this is per-request state, never a cache
	// candidate.
	//
	// 生成期间的轮询目标。no-store：这是逐请求状态，绝不能进缓存。
	r.GET("/blog/audio/status", func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		slug := strings.TrimSpace(c.Query("slug"))
		if !blogAudioSlugRe.MatchString(slug) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid slug"})
			return
		}
		c.Header("Cache-Control", "no-store")

		// Job state first. A stale manifest row exists throughout a regeneration, and reading it
		// before the queue is how polling used to stop at "ready" with the old audio.
		//
		// 先看任务状态。重生成全程旧清单行都在，先读清单再读队列正是轮询拿着旧音频停在
		// "ready" 的原因。
		if st := gen.status(slug); st != nil {
			switch st.Status {
			case blogAudioQueued, blogAudioGenerating:
				c.JSON(http.StatusOK, blogAudioStatusResponse{
					Status:      st.Status,
					EstimateSec: st.Estimate,
				})
				return
			case blogAudioFailed:
				c.JSON(http.StatusOK, blogAudioStatusResponse{
					Status: blogAudioFailed,
					Error:  st.Error,
				})
				return
			case blogAudioReadyStatus:
				if ready := blogAudioReady(appContainer, slug); ready != nil && ready.TextHash == st.TextHash {
					c.JSON(http.StatusOK, ready)
					return
				}
				// The state outlived its files or the manifest was replaced. Let the client
				// ask for a fresh generation instead of offering a URL that 404s.
				//
				// 状态比文件活得久，或清单已被替换。让客户端重新请求生成，而不是给出会 404 的 URL。
				c.JSON(http.StatusOK, blogAudioStatusResponse{Status: "missing"})
				return
			}
		}

		if ready := blogAudioReady(appContainer, slug); ready != nil {
			c.JSON(http.StatusOK, ready)
			return
		}
		c.JSON(http.StatusOK, blogAudioStatusResponse{Status: "missing"})
	})

	r.GET("/blog/audio/:file", func(c *gin.Context) {
		cfg, ok := blogEnabled(c, appContainer)
		if !ok {
			return
		}
		name := c.Param("file")

		// The source table is public by design: it contains only the path hash (not the path)
		// and the already-public slug of notes that are currently shared. The local bulk
		// generator needs it to know which of its `audio: true` notes are actually published.
		//
		// 来源表是刻意公开的：它只包含路径哈希（不是路径）和当前已分享笔记的公开 slug。
		if name == "sources.json" {
			uid := blogUID(cfg.UID)
			entries, err := shareSvc.ListBlogEntries(c.Request.Context(), uid)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "sources unavailable"})
				return
			}
			type source struct {
				Hash string `json:"h"`
				Slug string `json:"s"`
			}
			out := make([]source, 0, len(entries))
			seen := make(map[string]struct{}, len(entries))
			for _, e := range entries {
				if !strings.HasSuffix(strings.ToLower(e.Path), ".md") {
					continue
				}
				h := util.EncodeHash32(e.Path)
				if _, dup := seen[h]; dup {
					continue
				}
				seen[h] = struct{}{}
				out = append(out, source{Hash: h, Slug: e.Slug})
			}
			c.Header("Cache-Control", "public, max-age=60")
			c.JSON(http.StatusOK, gin.H{"version": 1, "items": out})
			return
		}

		serveBlogAudioFile(c, appContainer)
	})
}

// serveBlogAudioFile serves a flat generated audio asset (<slug>.mp3 or
// <slug>.timings.json) only when audio.json currently references it.
//
// serveBlogAudioFile 仅当 audio.json 当前引用了该条目时，提供扁平的生成音频资源
// （<slug>.mp3 或 <slug>.timings.json）。
func serveBlogAudioFile(c *gin.Context, appContainer *app.App) {
	name := c.Param("file")
	// Only flat, generated names referenced by the manifest. Explicitly reject the manifest
	// itself, path traversal, and any suffix other than .mp3 / .timings.json.
	//
	// 只接受被清单引用的扁平生成文件名。显式拒绝清单文件本身、路径穿越以及 .mp3 / .timings.json 以外的后缀。
	if name == "audio.json" || strings.Contains(name, "..") || !blogAudioFileRe.MatchString(name) {
		c.Status(http.StatusNotFound)
		return
	}
	var slug string
	var isMP3 bool
	switch {
	case strings.HasSuffix(name, ".mp3"):
		slug = strings.TrimSuffix(name, ".mp3")
		isMP3 = true
	case strings.HasSuffix(name, ".timings.json"):
		slug = strings.TrimSuffix(name, ".timings.json")
	default:
		c.Status(http.StatusNotFound)
		return
	}
	if !blogAudioSlugRe.MatchString(slug) || strings.Contains(slug, "..") {
		c.Status(http.StatusNotFound)
		return
	}

	m := blogAudioManifestFresh(appContainer)
	entry, ok := m.Items[slug]
	if !ok || entry.File == "" {
		c.Status(http.StatusNotFound)
		return
	}
	if isMP3 {
		if entry.File != name {
			c.Status(http.StatusNotFound)
			return
		}
	} else {
		timings := entry.Timings
		if timings == "" {
			timings = strings.TrimSuffix(entry.File, filepath.Ext(entry.File)) + ".timings.json"
		}
		if timings != name {
			c.Status(http.StatusNotFound)
			return
		}
	}

	p := filepath.Join(blogAudioDir(appContainer), name)
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		c.Status(http.StatusNotFound)
		return
	}

	if isMP3 {
		// Immutable: the URL carries the first ten characters of the text hash, so a
		// regenerated article gets a new URL and never serves a stale voice.
		//
		// 不可变：URL 带有正文哈希前 10 位，重新生成的文章会得到新 URL。
		c.Header("Content-Type", "audio/mpeg")
		c.Header("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		c.Header("Content-Type", "application/json; charset=utf-8")
		c.Header("Cache-Control", "public, max-age=60")
	}

	// ServeFile, not c.FileFromFS: the former implements Range, which every mobile audio
	// element needs to seek without downloading the whole file again.
	//
	// 用 ServeFile 而不是 c.FileFromFS：前者实现 Range。
	http.ServeFile(c.Writer, c.Request, p)
}

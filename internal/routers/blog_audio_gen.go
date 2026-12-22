package routers

// On-demand reading audio: extract the same speakable text the browser player sees, ask the
// local TTS sidecar for an MP3, map word boundaries onto sentences, and publish the files
// through the existing /blog/audio route.
//
// The sidecar (tts_server.py, bound to loopback) owns edge-tts and the Python runtime. The Go
// service never spawns a process: it POSTs JSON with the text and two output paths. That keeps
// the service binary free of an exec surface and lets the TTS runtime be restarted, upgraded or
// replaced (for example by an Azure voice) without touching the blog binary.
//
// This is deliberately a single-worker queue. TTS is network-bound and concurrent generation
// would only make every request slower; the queue cap turns load into a clear "busy" response.
//
// 按需朗读：提取与浏览器播放器一致的可朗读文本，向本地 TTS sidecar 要一份 MP3，把词边界映射到
// 句子，再通过既有 /blog/audio 路由发布。
//
// sidecar（tts_server.py，只听 loopback）拥有 edge-tts 与 Python 运行时；Go 服务不启动任何进程，
// 只 POST 一份带文本和两个输出路径的 JSON。二进制因此没有 exec 面，TTS 运行时也可以独立重启、
// 升级或替换（例如换成 Azure 音色）而不动博客二进制。
//
// 刻意单工作协程：TTS 网络密集，并发生成只会让每个请求都更慢；队列上限把过载变成明确的「忙」。

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	stdhtml "html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	"github.com/haierkeys/fast-note-sync-service/pkg/code"
)

const blogAudioDefaultVoice = "zh-CN-XiaoxiaoNeural"

// Loopback only. The sidecar is a local capability, not a public endpoint.
// 仅 loopback。sidecar 是本地能力，不是公开端点。
const blogAudioTTSURL = "http://127.0.0.1:8765/synthesize"

var blogAudioSlugRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,120}$`)

const (
	blogAudioQueued      = "queued"
	blogAudioGenerating  = "generating"
	blogAudioReadyStatus = "ready"
	blogAudioFailed      = "failed"
)

// Incremental synthesis constants.
//
// Every number here is a property of the audio format or of the contract with the sidecar, not a
// tuning knob. blogAudioFrameBytes and blogAudioBytesPerSecond are derived: MPEG-2 Layer III at
// 24 kHz and 48 kbps has frames of 72*48000/24000 = 144 bytes and carries 6000 bytes per second.
// That is why a chunk's byte length converts to milliseconds exactly, with no accumulating error.
//
// 增量合成的常量。这里的每个数字都是音频格式或与 sidecar 的契约的属性，不是调参旋钮。
// blogAudioFrameBytes 与 blogAudioBytesPerSecond 是推导出来的：24 kHz / 48 kbps 的 MPEG-2 Layer III
// 帧长 72*48000/24000 = 144 字节，每秒承载 6000 字节。正因如此，分片的字节长度才能精确换算成毫秒、
// 不累积误差。
const (
	blogAudioFrameBytes     = 144
	blogAudioBytesPerSecond = 6000

	// blogAudioChunkTargetRunes is the size one synthesized segment aims for. Around 180 Han
	// characters is roughly twenty seconds of speech: small enough that an interactive job can
	// slip between two bulk segments, large enough that a twenty-minute article is not split into
	// hundreds of requests.
	//
	// blogAudioChunkTargetRunes 是单个合成分片的目标长度。180 个汉字约二十秒语音：小到一个交互任务
	// 能插进两个批量分片之间，大到一篇二十分钟的文章不会被切成几百次请求。
	blogAudioChunkTargetRunes = 180
	// blogAudioChunkRetries is how many extra attempts one segment gets when its MP3 fails the
	// frame scan. One retry, then the article falls back to whole-text synthesis: a sidecar that
	// produced two bad segments in a row is not going to produce a third good one.
	//
	// blogAudioChunkRetries 是一个分片的 MP3 帧扫描失败后额外重试的次数。一次，然后整篇退回全文合成：
	// 连续产出两个坏分片的 sidecar 不会产出第三个好的。
	blogAudioChunkRetries = 1
	// blogAudioBulkQueueCap bounds the low-priority lane.
	// blogAudioBulkQueueCap 限制低优先通道的长度。
	blogAudioBulkQueueCap = 32
	// blogAudioGCTimeout is the orphan grace period. A segment younger than this is never swept:
	// it may belong to a job that is still running and has not written its manifest row yet.
	//
	// blogAudioGCTimeout 是孤儿宽限期。比它新的分片永不被清理：它可能属于一个还在跑、尚未写入清单
	// 行的任务。
	blogAudioGCTimeout = time.Hour
	// blogAudioSyncDebounce is the quiet period after a note write before the background job is
	// enqueued. An editor saves a note many times in a minute; synthesizing on each save would
	// spend the sidecar on text nobody will ever read.
	//
	// blogAudioSyncDebounce 是笔记写入后、后台任务入队前的静默期。编辑器一分钟内会保存很多次；
	// 每次保存都合成，只会把 sidecar 花在没人会听的正文上。
	blogAudioSyncDebounce = 45 * time.Second
)

type blogAudioBound struct {
	T string `json:"t"`
	O int64  `json:"o"`
	D int64  `json:"d"`
}

type blogAudioSentence struct {
	S int64  `json:"s"`
	E int64  `json:"e"`
	T string `json:"t"`
}

type blogAudioTimingsDoc struct {
	Version   int                 `json:"version"`
	TextHash  string              `json:"textHash"`
	Voice     string              `json:"voice"`
	Duration  int64               `json:"duration"`
	Sentences []blogAudioSentence `json:"sentences"`
}

type blogAudioJob struct {
	Slug      string
	TextHash  string
	Text      string
	Sentences []string
	// Blocks are the natural paragraphs the text was extracted from. Chunk planning works per
	// block, so an edit inside one paragraph only invalidates that paragraph's segments.
	//
	// Blocks 是提取出这段正文的自然段。分片按块规划，因此只改一个段时只有那个段的分片失效。
	Blocks   []string
	Path     string
	Voice    string
	Estimate int64
}

type blogAudioJobState struct {
	Status   string
	Estimate int64
	Error    string
	// TextHash identifies which version of the article this job produced. A "ready" state from
	// an older hash must not satisfy a prepare for the current text: that is how the player used
	// to accept the previous, shorter audio and skip the regeneration it had just requested.
	//
	// TextHash 标识这个任务产出的是哪一版正文。旧哈希的 ready 状态不能当作当前正文已就绪——
	// 播放器曾经因此接受上一版更短的音频，把它刚请求的重生成晾在一边。
	TextHash string
}

type blogAudioGen struct {
	app *app.App
	// render returns the article body HTML for a slug, or an error when the note is no longer
	// published. Background jobs have no request and therefore no text: they render it here,
	// through the same share service the reader's page uses, so what gets read aloud is exactly
	// what is on the page.
	//
	// render 返回 slug 的正文 HTML；笔记不再公开时返回错误。后台任务没有请求，也就没有正文：
	// 它在这里通过读者页面用的同一个分享服务渲染，因此朗读的正是页面上有的东西。
	render func(ctx context.Context, slug string) (*dto.BlogPostDTO, error)

	mu    sync.Mutex
	jobs  map[string]*blogAudioJobState
	queue chan *blogAudioJob // interactive, capacity 4
	// bulk is the low-priority lane: upload-triggered regeneration waits here and never takes a
	// slot from a reader who just pressed play. The interactive lane is drained first, which is
	// all "插队" needs when one worker serves both.
	//
	// bulk 是低优先通道：上传触发的重生成在这里排队，绝不占用刚按下播放的读者的位置。
	// 交互通道先被取走——一个协程服务两条队列时，「插队」需要的就这么多。
	bulk chan *blogAudioJob
	// tts serialises the sidecar. Two lanes, one synthesizer: edge-tts is network-bound and
	// concurrent requests only make every one of them slower.
	//
	// tts 串行化 sidecar。两条队列、一个合成器：edge-tts 受网络限制，并发请求只会让每个都更慢。
	tts *sync.Mutex

	// running is the per-slug singleflight set: a bulk regeneration never starts a second copy of
	// a job an interactive request already began.
	//
	// running 是按 slug 的 singleflight 集合：批量重生成不会把交互请求已经开始的任务再跑一遍。
	running map[string]bool

	// stop is closed by the process drain signal so the worker leaves its select instead of
	// waiting for a job that will never come. A job interrupted this way keeps Stale=true in the
	// manifest, which is what makes the next start resume it.
	//
	// stop 由进程排水信号关闭，使协程离开 select，而不是等一个永不会来的任务。这样被打断的任务
	// 在清单里保留 Stale=true，下次启动就会续跑。
	stop <-chan struct{}
}

func newBlogAudioGen(a *app.App) *blogAudioGen {
	g := &blogAudioGen{
		app:     a,
		jobs:    make(map[string]*blogAudioJobState),
		queue:   make(chan *blogAudioJob, 4),
		bulk:    make(chan *blogAudioJob, blogAudioBulkQueueCap),
		tts:     &sync.Mutex{},
		running: make(map[string]bool),
		stop:    blogAudioDrainSignal(),
	}
	go g.worker()
	return g
}

// blogAudioGenFor returns the one generator for this container.
//
// It is a per-container singleton rather than a value built by each router: the API server, the
// share server and the upload-triggered notifier must all talk to the same queue and the same
// job table, or "already generating" answers would be invisible to the reader who asked for the
// generation. Keyed by the container pointer, which lives exactly as long as the process.
//
// blogAudioGenFor 返回该容器唯一的生成器。
//
// 它按容器单例，而不是每个路由各建一份：API 服务器、分享服务器与上传触发的通知器必须共用同一条
// 队列和同一张任务表，否则「正在生成」对一个刚请求生成的读者是看不见的。按容器指针作键，
// 它与进程同寿。
var (
	blogAudioGensMu sync.Mutex
	blogAudioGens   = make(map[*app.App]*blogAudioGen)
)

func blogAudioGenFor(a *app.App) *blogAudioGen {
	blogAudioGensMu.Lock()
	defer blogAudioGensMu.Unlock()
	if g := blogAudioGens[a]; g != nil {
		return g
	}
	g := newBlogAudioGen(a)
	blogAudioGens[a] = g
	return g
}

func (g *blogAudioGen) status(slug string) *blogAudioJobState {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.jobs[slug]
	if st == nil {
		return nil
	}
	copied := *st
	return &copied
}

func (g *blogAudioGen) enqueue(job *blogAudioJob) (string, int64, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if st := g.jobs[job.Slug]; st != nil {
		switch st.Status {
		case blogAudioQueued, blogAudioGenerating:
			// A request for the same text is already in flight; report it instead of adding a
			// duplicate. A different hash while one job runs is rare (the article changed during
			// generation); the next page load will ask again, so do not complicate the queue.
			//
			// 同一正文已在队列/生成中：直接报告状态，不重复入队。生成期间正文变了属于罕见情况，
			// 下一次打开页面会重新请求，不必为此复杂化队列。
			return st.Status, st.Estimate, true
		case blogAudioReadyStatus:
			// The state says ready, but that is only trustworthy if the manifest entry still
			// exists, its file is on disk, and it belongs to the same text. A deleted manifest
			// row or an edited article must fall through to a new job rather than handing the
			// caller an empty "ready".
			//
			// 状态说 ready，但只有清单条目仍在、文件在磁盘上、且属于同一正文时才可信。清单被删
			// 或正文已改时必须落到新任务，而不是把一个空的 "ready" 交给调用者。
			if st.TextHash == job.TextHash {
				if ready := blogAudioReady(g.app, job.Slug); ready != nil && ready.TextHash == job.TextHash {
					return blogAudioReadyStatus, 0, true
				}
			}
		}
	}
	select {
	case g.queue <- job:
		g.jobs[job.Slug] = &blogAudioJobState{Status: blogAudioQueued, Estimate: job.Estimate, TextHash: job.TextHash}
		return blogAudioQueued, job.Estimate, true
	default:
		return "", 0, false
	}
}

// enqueueBulk adds a background job (upload-triggered regeneration).
//
// It never blocks: a full bulk lane drops the job, and the next start reparses anyway because
// the manifest entry stays Stale. Dropping is the right answer, not queueing without bound — a
// backlog of article syntheses is worth less than a process that stays responsive.
//
// enqueueBulk 加入后台任务（上传触发的重生成）。
//
// 它从不阻塞：批量通道满就丢掉任务，下次启动仍会重跑，因为清单条目仍是 Stale。丢弃是正确答案，
// 而不是无上限排队——一堆文章合成的积压，没有保持进程响应更值钱。
func (g *blogAudioGen) enqueueBulk(job *blogAudioJob) bool {
	g.mu.Lock()
	if st := g.jobs[job.Slug]; st != nil {
		if st.Status == blogAudioQueued || st.Status == blogAudioGenerating {
			g.mu.Unlock()
			return true
		}
	}
	g.jobs[job.Slug] = &blogAudioJobState{Status: blogAudioQueued, TextHash: job.TextHash}
	g.mu.Unlock()

	select {
	case g.bulk <- job:
		return true
	default:
		g.mu.Lock()
		delete(g.jobs, job.Slug)
		g.mu.Unlock()
		return false
	}
}

func (g *blogAudioGen) setState(slug, textHash, status string, estimate int64, errMsg string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.jobs[slug]
	if st == nil {
		st = &blogAudioJobState{}
		g.jobs[slug] = st
	}
	st.Status = status
	st.Estimate = estimate
	st.Error = errMsg
	st.TextHash = textHash
}

// beginRunning claims the slug for one job. It is the singleflight the two lanes share.
// beginRunning 为单个任务占住 slug；这是两条队列共用的 singleflight。
func (g *blogAudioGen) beginRunning(slug string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.running == nil {
		g.running = make(map[string]bool)
	}
	if g.running[slug] {
		return false
	}
	g.running[slug] = true
	return true
}

func (g *blogAudioGen) endRunning(slug string) {
	g.mu.Lock()
	delete(g.running, slug)
	g.mu.Unlock()
}

// draining reports whether the process has begun shutting down.
// draining 报告进程是否已开始停机。
func (g *blogAudioGen) draining() bool {
	if g.stop == nil {
		return false
	}
	select {
	case <-g.stop:
		return true
	default:
		return false
	}
}

// worker serves both lanes, interactive first.
//
// The first select is the priority: if an interactive job is waiting it is taken before the
// worker even looks at the bulk lane. Both arms of the second select are the same call, so there
// is no second code path to keep in step.
//
// worker 服务两条队列，交互优先。
//
// 第一个 select 就是优先级：只要有交互任务在等，协程甚至不会去看批量通道。第二个 select 的两个
// 分支调用同一段代码，因此不存在需要同步维护的第二条路径。
func (g *blogAudioGen) worker() {
	for {
		if g.draining() {
			return
		}
		select {
		case job := <-g.queue:
			g.run(job)
			continue
		default:
		}
		select {
		case job := <-g.queue:
			g.run(job)
		case job := <-g.bulk:
			g.run(job)
		case <-g.stop:
			return
		}
	}
}

// run executes one job under the per-slug singleflight and records its terminal state.
// run 在按 slug 的 singleflight 下执行一个任务，并记录它的终态。
func (g *blogAudioGen) run(job *blogAudioJob) {
	if !g.beginRunning(job.Slug) {
		return
	}
	defer g.endRunning(job.Slug)

	g.setState(job.Slug, job.TextHash, blogAudioGenerating, job.Estimate, "")
	if err := g.generate(job); err != nil {
		// An interrupted job is not a failure the reader should see: the process is going down
		// and the manifest already says Stale, so the next start resumes it.
		//
		// 被打断不是读者该看到的失败：进程正在退出，清单已标记 Stale，下次启动会续跑。
		if g.draining() {
			g.setState(job.Slug, job.TextHash, blogAudioQueued, job.Estimate, "")
			return
		}
		g.setState(job.Slug, job.TextHash, blogAudioFailed, job.Estimate, err.Error())
		return
	}
	g.setState(job.Slug, job.TextHash, blogAudioReadyStatus, 0, "")
}

func blogAudioVoiceAllowed(voice string) bool {
	switch voice {
	case blogAudioDefaultVoice, "zh-CN-YunxiNeural", "zh-CN-YunyangNeural", "zh-CN-XiaoyiNeural":
		return true
	}
	return false
}

// generate produces the article's audio: incremental chunks first, one-shot synthesis as the
// fallback.
//
// generate 产出文章音频：优先分段增量合成，失败时退回一次性合成。
func (g *blogAudioGen) generate(job *blogAudioJob) error {
	if !blogAudioSlugRe.MatchString(job.Slug) {
		return fmt.Errorf("invalid slug")
	}
	if !blogAudioVoiceAllowed(job.Voice) {
		return fmt.Errorf("unsupported voice")
	}
	if err := g.ensureText(job); err != nil {
		return err
	}
	if err := g.generateIncremental(job); err != nil {
		if g.draining() {
			return err
		}
		// One unrepairable chunk must not cost the article its audio: fall back to a single
		// request for the whole text, which is what this code did before chunking existed.
		//
		// 一个修不好的分片不该让文章失去音频：退回对全文的单次请求，也就是分段存在之前的行为。
		if derr := g.generateWhole(job); derr != nil {
			return fmt.Errorf("incremental: %v; whole-article fallback: %w", err, derr)
		}
		return nil
	}
	// Mark-and-sweep runs after a successful write, when the new chunk list is already in the
	// manifest: at that instant the referenced set is exactly right, so nothing in flight is at
	// risk beyond the grace period the sweep applies.
	//
	// Mark-and-sweep 在写入成功后跑，此时新分片清单已经在 audio.json 里：这一刻引用集合恰好正确，
	// 在宽限期之外不会有正在合成的东西被误删。
	if n, err := blogAudioGCChunks(g.app, time.Now()); err == nil && n > 0 {
		return nil
	}
	return nil
}

// ensureText fills in the job's text from the article when the job did not carry it.
//
// Interactive jobs come with text (prepare already rendered the note to hash it). Background
// jobs cannot: they are triggered by a note write, not by a page, so the worker renders here —
// through the same share service and the same extraction the page uses, which is what keeps the
// transcript and the highlight in agreement.
//
// ensureText 在任务未携带正文时从文章补全。
//
// 交互任务自带正文（prepare 为了取哈希已经渲染过一次）。后台任务不能带：它们由一次笔记写入触发，
// 不是由页面触发，因此由协程在这里渲染——走页面用的同一个分享服务与同一套提取，
// 这正是转写与高亮保持一致的原因。
func (g *blogAudioGen) ensureText(job *blogAudioJob) error {
	if strings.TrimSpace(job.Text) != "" && len(job.Sentences) > 0 && len(job.Blocks) > 0 {
		return nil
	}
	if g.render == nil {
		return fmt.Errorf("no renderer for background job")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	post, err := g.render(ctx, job.Slug)
	if err != nil {
		// The note is no longer public. Drop its manifest row: keeping it would leave an audio
		// entry for an article the blog refuses to show. Transient errors (context timeout, DB
		// error, render failure) must leave the manifest and files untouched so the job can retry.
		//
		// 笔记已不再公开。删掉它的清单行：留着它等于给一篇博客拒绝展示的文章保留音频条目。
		// 瞬时错误（上下文超时、数据库异常、渲染失败）不得改动清单和文件，以便任务重试。
		if isBlogAudioUnpublishedErr(err) {
			if rmErr := blogAudioManifestDrop(g.app, job.Slug); rmErr == nil {
				return fmt.Errorf("article is no longer published")
			}
		}
		return fmt.Errorf("render %s: %w", job.Slug, err)
	}
	body := sanitizeImages(externalizeLinks(post.HTML))
	_, body = extractTOC(body)
	fullText, sentences, blocks := blogAudioExtractBlocks(body)
	if strings.TrimSpace(fullText) == "" {
		return fmt.Errorf("no speakable text")
	}
	job.Text = fullText
	job.Sentences = sentences
	job.Blocks = blocks
	job.Path = post.Path
	job.TextHash = blogAudioTextHash(fullText)
	if job.Voice == "" {
		job.Voice = blogAudioDefaultVoice
	}
	if job.Estimate == 0 {
		job.Estimate = blogAudioEstimate(fullText)
	}
	return nil
}

// isBlogAudioUnpublishedErr reports whether err means the note or its share no longer exists
// publicly, as opposed to a transient rendering/database failure.
//
// isBlogAudioUnpublishedErr 判断 err 是否表示笔记或其分享不再公开，而非瞬时渲染/数据库故障。
func isBlogAudioUnpublishedErr(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, code.ErrorShareNotFound) ||
		errors.Is(err, code.ErrorNoteNotFound) ||
		errors.Is(err, domain.ErrShareCancelled) ||
		errors.Is(err, domain.ErrShareExpired)
}

// generateIncremental builds the article from per-block MP3 segments.
//
// Only the blocks whose hash is not already on disk are synthesized, so editing one paragraph
// of a twenty-minute article costs one paragraph of TTS, not twenty minutes of it. Each segment
// is validated at the frame level before it is appended; the timeline is advanced by the byte
// length of what was appended, which is what makes the sentence windows stay aligned no matter
// how many segments the article has.
//
// generateIncremental 用逐自然块的 MP3 分片拼出文章。
//
// 只合成散列不在磁盘上的块，因此改一篇二十分钟文章的一个段，代价是一个段的 TTS，而不是二十分钟。
// 每个分片在拼接前做帧级校验；时间轴按已拼接内容的字节长度推进，这正是无论文章有多少分片，
// 句子时间窗都不会跑偏的原因。
func (g *blogAudioGen) generateIncremental(job *blogAudioJob) error {
	dir := blogAudioDir(g.app)
	outDir := filepath.Join(dir, "out")
	chunkDir := blogAudioChunkDir(g.app)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("create audio dir: %w", err)
	}
	if err := os.MkdirAll(chunkDir, 0o755); err != nil {
		return fmt.Errorf("create chunk dir: %w", err)
	}

	chunks := blogAudioPlanChunks(job.Voice, job.Blocks, job.Sentences)
	if len(chunks) == 0 {
		return fmt.Errorf("no speakable blocks")
	}

	audio := make([]byte, 0, 1<<20)
	hashes := make([]string, 0, len(chunks))
	sentences := make([]blogAudioSentence, 0, len(job.Sentences))
	var baseMs int64
	for i, ch := range chunks {
		if g.draining() {
			return fmt.Errorf("shutting down after %d/%d chunks", i, len(chunks))
		}
		seg, doc, err := g.ensureChunk(chunkDir, job.Voice, ch)
		if err != nil {
			return err
		}
		if err := blogAudioValidateMP3(seg); err != nil {
			return fmt.Errorf("chunk %s: %w", blogAudioShortHash(ch.Hash), err)
		}
		for _, s := range doc.Sentences {
			sentences = append(sentences, blogAudioSentence{S: s.S + baseMs, E: s.E + baseMs, T: s.T})
		}
		audio = append(audio, seg...)
		hashes = append(hashes, ch.Hash)
		// Zero drift: the offset of the next chunk is the number of bytes already written, and at
		// 48 kbps mono one millisecond is exactly six bytes. No accumulation of rounding.
		//
		// 零漂移：下一片的偏移就是已写入的字节数，而 48kbps 单声道下 1 毫秒恰好是 6 字节。
		// 没有舍入误差的累积。
		baseMs += int64(len(seg)) * 1000 / blogAudioBytesPerSecond
	}

	duration := baseMs
	doc := blogAudioTimingsDoc{
		Version:   1,
		TextHash:  job.TextHash,
		Voice:     job.Voice,
		Duration:  duration,
		Sentences: sentences,
	}
	timingsBytes, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("marshal timings: %w", err)
	}
	if err := blogAudioWriteAtomic(filepath.Join(dir, job.Slug+".timings.json"), timingsBytes); err != nil {
		return fmt.Errorf("write timings: %w", err)
	}
	finalMP3 := filepath.Join(dir, job.Slug+".mp3")
	if err := blogAudioWriteBytesAtomic(finalMP3, audio); err != nil {
		return fmt.Errorf("write mp3: %w", err)
	}

	if err := blogAudioManifestApply(g.app, func(manifest *blogAudioManifest) {
		manifest.Items[job.Slug] = blogAudioManifestEntry{
			File:     job.Slug + ".mp3",
			Timings:  job.Slug + ".timings.json",
			TextHash: job.TextHash,
			Duration: duration,
			Voice:    job.Voice,
			UID:      blogAudioOwnerUID(g.app),
			Path:     strings.TrimSpace(job.Path),
			Chunks:   hashes,
			Stale:    false,
		}
	}); err != nil {
		return fmt.Errorf("write manifest: %w", err)
	}
	return nil
}

// generateWhole is the pre-chunking behaviour, kept as the fallback: one request for the whole
// transcript, one MP3, no segments recorded in the manifest.
//
// generateWhole 是分段之前的行为，作为兜底保留：全文一次请求、一个 MP3、清单不记录分片。
func (g *blogAudioGen) generateWhole(job *blogAudioJob) error {
	dir := blogAudioDir(g.app)
	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("create audio dir: %w", err)
	}
	audioName, boundsName, err := g.postTTS(job.Text, job.Voice)
	if err != nil {
		return err
	}
	audioPath := filepath.Join(outDir, audioName)
	boundsPath := filepath.Join(outDir, boundsName)
	defer os.Remove(boundsPath)
	defer os.Remove(audioPath)
	boundsBytes, err := os.ReadFile(boundsPath)
	if err != nil {
		return fmt.Errorf("read bounds: %w", err)
	}
	var bounds []blogAudioBound
	if err := json.Unmarshal(boundsBytes, &bounds); err != nil {
		return fmt.Errorf("parse bounds: %w", err)
	}

	timed, duration := blogAudioBuildTimings(job.Text, job.Sentences, bounds)
	doc := blogAudioTimingsDoc{
		Version:   1,
		TextHash:  job.TextHash,
		Voice:     job.Voice,
		Duration:  duration,
		Sentences: timed,
	}
	timingsBytes, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("marshal timings: %w", err)
	}
	if err := blogAudioWriteAtomic(filepath.Join(dir, job.Slug+".timings.json"), timingsBytes); err != nil {
		return fmt.Errorf("write timings: %w", err)
	}

	finalMP3 := filepath.Join(dir, job.Slug+".mp3")
	if err := os.Rename(audioPath, finalMP3); err != nil {
		return fmt.Errorf("move mp3: %w", err)
	}

	if err := blogAudioManifestApply(g.app, func(manifest *blogAudioManifest) {
		manifest.Items[job.Slug] = blogAudioManifestEntry{
			File:     job.Slug + ".mp3",
			Timings:  job.Slug + ".timings.json",
			TextHash: job.TextHash,
			Duration: duration,
			Voice:    job.Voice,
			UID:      blogAudioOwnerUID(g.app),
			Path:     strings.TrimSpace(job.Path),
			Stale:    false,
		}
	}); err != nil {
		return fmt.Errorf("write manifest: %w", err)
	}
	return nil
}

// ensureChunk returns one validated segment, synthesizing it only when the cache does not
// already hold an acceptable copy.
//
// A cached pair that fails validation is regenerated rather than trusted: a truncated MP3 left by
// a crashed run must not be spliced into every future article that shares this block.
//
// ensureChunk 返回一个已校验的分片，只在缓存里没有可用副本时才合成。
//
// 校验失败的缓存对被重新生成而不是信任：一次崩溃留下的截断 MP3 不该被拼进以后每一个含这个块的
// 文章里。
func (g *blogAudioGen) ensureChunk(chunkDir, voice string, ch blogAudioChunk) ([]byte, *blogAudioTimingsDoc, error) {
	mp3Path := filepath.Join(chunkDir, ch.Hash+".mp3")
	timingsPath := filepath.Join(chunkDir, ch.Hash+".timings.json")
	if seg, doc, err := blogAudioReadChunkPair(mp3Path, timingsPath); err == nil {
		return seg, doc, nil
	}

	var lastErr error
	for attempt := 0; attempt <= blogAudioChunkRetries; attempt++ {
		if g.draining() {
			return nil, nil, fmt.Errorf("shutting down before chunk %s", blogAudioShortHash(ch.Hash))
		}
		audioName, boundsName, err := g.postTTS(ch.Text, voice)
		if err != nil {
			lastErr = err
			continue
		}
		seg, doc, err := g.storeChunk(chunkDir, mp3Path, timingsPath, ch, audioName, boundsName)
		if err == nil {
			return seg, doc, nil
		}
		lastErr = err
	}
	return nil, nil, fmt.Errorf("chunk %s failed after %d attempts: %w", blogAudioShortHash(ch.Hash), blogAudioChunkRetries+1, lastErr)
}

// storeChunk reads the sidecar's output, builds the segment's local timeline and publishes both
// files atomically.
//
// storeChunk 读取 sidecar 产物、构建该分片的局部时间轴，并原子地发布两个文件。
func (g *blogAudioGen) storeChunk(chunkDir, mp3Path, timingsPath string, ch blogAudioChunk, audioName, boundsName string) ([]byte, *blogAudioTimingsDoc, error) {
	outDir := filepath.Join(filepath.Dir(chunkDir), "out")
	audioPath := filepath.Join(outDir, audioName)
	boundsPath := filepath.Join(outDir, boundsName)
	defer os.Remove(audioPath)
	defer os.Remove(boundsPath)

	seg, err := os.ReadFile(audioPath)
	if err != nil {
		return nil, nil, fmt.Errorf("read chunk mp3: %w", err)
	}
	if err := blogAudioValidateMP3(seg); err != nil {
		return nil, nil, fmt.Errorf("invalid chunk mp3: %w", err)
	}

	boundsBytes, err := os.ReadFile(boundsPath)
	if err != nil {
		return nil, nil, fmt.Errorf("read chunk bounds: %w", err)
	}
	var bounds []blogAudioBound
	if err := json.Unmarshal(boundsBytes, &bounds); err != nil {
		return nil, nil, fmt.Errorf("parse chunk bounds: %w", err)
	}

	timed, _ := blogAudioBuildTimings(ch.Text, ch.Sentences, bounds)
	doc := blogAudioTimingsDoc{
		Version:   1,
		TextHash:  ch.Hash,
		Voice:     "",
		Duration:  int64(len(seg)) * 1000 / blogAudioBytesPerSecond,
		Sentences: timed,
	}
	timingsBytes, err := json.Marshal(doc)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal chunk timings: %w", err)
	}
	if err := blogAudioWriteAtomic(timingsPath, timingsBytes); err != nil {
		return nil, nil, fmt.Errorf("write chunk timings: %w", err)
	}
	if err := blogAudioWriteBytesAtomic(mp3Path, seg); err != nil {
		return nil, nil, fmt.Errorf("write chunk mp3: %w", err)
	}
	return seg, &doc, nil
}

// postTTS sends one block to the sidecar and returns the temporary file names it created.
//
// postTTS 把一段文本发给 sidecar，返回它创建的临时文件名。
func (g *blogAudioGen) postTTS(text, voice string) (string, string, error) {
	payload, err := json.Marshal(map[string]string{"text": text, "voice": voice})
	if err != nil {
		return "", "", fmt.Errorf("encode job: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	if g.stop != nil {
		// A shutdown must abort the request instead of letting it hold the exit for twenty
		// minutes. The goroutine ends with the context either way.
		//
		// 停机必须中止请求，而不是让它把退出拖住二十分钟。两种情况下协程都随上下文结束。
		go func() {
			select {
			case <-g.stop:
				cancel()
			case <-ctx.Done():
			}
		}()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, blogAudioTTSURL, bytes.NewReader(payload))
	if err != nil {
		return "", "", fmt.Errorf("build tts request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	// One synthesizer at a time, across both lanes. A chunk is small enough that holding the lock
	// for exactly one request lets an interactive job start between two bulk chunks.
	//
	// 两条队列共用一个合成器，一次只跑一个。分片足够小，只在一个请求期间持锁，让交互任务能在两个
	// 批量分片之间插进去。
	if g.tts != nil {
		g.tts.Lock()
		defer g.tts.Unlock()
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("tts sidecar unreachable: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))

	var result struct {
		OK     bool   `json:"ok"`
		Audio  string `json:"audio"`
		Bounds string `json:"bounds"`
		Error  string `json:"error"`
	}
	_ = json.Unmarshal(body, &result)
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(result.Error)
		if msg == "" {
			msg = strings.TrimSpace(string(body))
		}
		return "", "", fmt.Errorf("tts sidecar %s: %s", resp.Status, msg)
	}
	if !result.OK || !blogAudioFileRe.MatchString(result.Audio) || !blogAudioFileRe.MatchString(result.Bounds) {
		return "", "", fmt.Errorf("tts sidecar returned an invalid job result")
	}
	return result.Audio, result.Bounds, nil
}

func blogAudioManifestFresh(a *app.App) *blogAudioManifest {
	b, err := os.ReadFile(blogAudioManifestPath(a))
	if err != nil {
		return &blogAudioManifest{Version: 1, Items: make(map[string]blogAudioManifestEntry)}
	}
	var m blogAudioManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return &blogAudioManifest{Version: 1, Items: make(map[string]blogAudioManifestEntry)}
	}
	if m.Items == nil {
		m.Items = make(map[string]blogAudioManifestEntry)
	}
	return &m
}

func blogAudioManifestStore(a *app.App, m *blogAudioManifest) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return blogAudioWriteAtomic(blogAudioManifestPath(a), b)
}

func blogAudioWriteAtomic(path string, data []byte) error {
	return blogAudioWriteBytesAtomic(path, data)
}

func blogAudioEstimate(text string) int64 {
	chars := int64(utf8.RuneCountInString(text))
	sec := 15 + chars/70
	if sec < 20 {
		sec = 20
	}
	return sec
}

// blogAudioExtract mirrors the browser's buildArticleText: h2/h3/h4/p/li blocks, own text
// (child blocks skipped), math and code-block subtrees excluded, prose inside table cells
// included, whitespace collapsed.
//
// The walk must not stop at a block element. Obsidian renders a list item with a nested
// paragraph as <li><p>…</p></li>; the browser's querySelectorAll sees both the empty <li> and
// the <p>, while an early return here saw only the <li> and dropped the text. That made the
// transcript shorter than the page, changed textHash, and the player then refused to paint any
// highlight — the "highlight is completely broken" report. Descending after a block keeps the
// two extractors identical.
//
// blogAudioExtract 与浏览器 buildArticleText 一致：h2/h3/h4/p/li 块、取自身文本（跳过子块）、
// 排除公式与代码块子树、包含表格单元格里的段落、折叠空白。
//
// 遍历不能在块元素处停止。Obsidian 会把「列表项里的段落」渲染成 <li><p>…</p></li>；浏览器的
// querySelectorAll 同时看到空的 <li> 和 <p>，而这里提前 return 只看到 <li>，正文因此丢失。
// 后果是转写文本比页面短、textHash 不一致，播放器于是拒绝画高亮——正是「高亮完全失效」的
// 报告。块处理完继续下探，两边才会逐字一致。
func blogAudioExtract(body string) (string, []string) {
	full, sentences, _ := blogAudioExtractBlocks(body)
	return full, sentences
}

// blogAudioExtractBlocks is blogAudioExtract plus the natural blocks themselves, which the
// incremental planner needs: a segment boundary that follows a paragraph boundary is what makes
// one edited paragraph cost one paragraph of synthesis.
//
// blogAudioExtractBlocks 是 blogAudioExtract 加上自然块本身，增量规划需要它们：跟随段落边界的
// 分片边界，正是「改一个段只花一个段的合成」的来源。
func blogAudioExtractBlocks(body string) (string, []string, []string) {
	nodes, err := html.ParseFragment(strings.NewReader(body), &html.Node{
		Type:     html.ElementNode,
		Data:     "div",
		DataAtom: atom.Div,
	})
	if err != nil {
		return "", nil, nil
	}

	var blocks []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if blogAudioSkipSubtree(n) {
				return
			}
			switch strings.ToLower(n.Data) {
			case "h2", "h3", "h4", "p", "li":
				text := strings.Join(strings.Fields(blogAudioOwnText(n)), " ")
				if text != "" {
					blocks = append(blocks, text)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	for _, n := range nodes {
		walk(n)
	}
	if len(blocks) == 0 {
		return "", nil, nil
	}
	return strings.Join(blocks, "\n"), blogAudioSplitSentences(blocks), blocks
}

// blogAudioSkipSubtree is the Go counterpart of the browser's el.closest(...) guard. Math is
// excluded as a whole: reading the LaTeX source aloud ("backslash rightarrow") is never what
// the note means, and leaving it in the transcript would only make the two sides disagree once
// KaTeX has replaced the source with its rendering.
//
// Tables are not skipped as a whole. Several anatomy notes use a table as a two-column layout,
// and their entire prose lives in <td><p>…</p></td>; skipping the table made those articles
// "no speakable text". The walk still only selects h2/h3/h4/p/li, so a data-only cell with
// bare text is not read — prose paragraphs inside cells are.
//
// blogAudioSkipSubtree 是浏览器 el.closest(...) 判断的 Go 版本。公式整棵排除：把 LaTeX 源码
// 读成「反斜杠 rightarrow」从来不是笔记的意思；KaTeX 用排版结果替换源码后，留在转写里也只会
// 让两边对不上。
//
// 表格不再整棵跳过。几篇解剖笔记用表格做两栏排版，全部正文都在 <td><p>…</p></td> 里；整表跳过
// 使这些文章变成「no speakable text」。遍历仍只选 h2/h3/h4/p/li，因此只有裸文本的数据单元格
// 不会被朗读，单元格里的段落会被朗读。
func blogAudioSkipSubtree(n *html.Node) bool {
	switch strings.ToLower(n.Data) {
	case "pre", "code", "figure":
		return true
	}
	for _, cls := range strings.Fields(blogAudioClass(n)) {
		switch cls {
		case "quiz", "fns-quiz", "fns-graph", "fns-audio-ignore",
			"math", "math-inline", "math-block", "katex":
			return true
		}
	}
	return false
}

func blogAudioInlineSkip(n *html.Node) bool {
	for _, cls := range strings.Fields(blogAudioClass(n)) {
		switch cls {
		case "math", "math-inline", "math-block", "katex", "fns-audio-ignore":
			return true
		}
	}
	return false
}

func blogAudioClass(n *html.Node) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, "class") {
			return a.Val
		}
	}
	return ""
}

func blogAudioOwnText(n *html.Node) string {
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch c.Type {
		case html.TextNode:
			b.WriteString(c.Data)
		case html.ElementNode:
			tag := strings.ToLower(c.Data)
			switch tag {
			case "ul", "ol", "pre", "table", "figure", "blockquote", "p", "h1", "h2", "h3", "h4", "h5", "h6", "div", "hr":
				continue
			}
			if blogAudioInlineSkip(c) {
				continue
			}
			b.WriteString(blogAudioOwnText(c))
		}
	}
	return b.String()
}

func blogAudioSplitSentences(blocks []string) []string {
	var out []string
	for _, block := range blocks {
		for _, s := range blogAudioSplitBlock(block) {
			out = append(out, s)
		}
	}
	return out
}

func blogAudioSplitBlock(text string) []string {
	var raw []string
	var b strings.Builder
	flush := func() {
		s := strings.TrimSpace(b.String())
		if s != "" {
			raw = append(raw, s)
		}
		b.Reset()
	}
	for _, r := range text {
		if r == '\n' {
			flush()
			continue
		}
		b.WriteRune(r)
		switch r {
		case '。', '！', '？', '!', '?', '；', ';':
			flush()
		}
	}
	flush()

	var out []string
	for _, s := range raw {
		rs := []rune(s)
		for len(rs) > 120 {
			cut := -1
			for i := 80; i < len(rs) && i < 120; i++ {
				if rs[i] == '，' || rs[i] == ',' || rs[i] == '、' {
					cut = i
				}
			}
			if cut < 0 {
				cut = 110
			}
			out = append(out, strings.TrimSpace(string(rs[:cut+1])))
			rs = []rune(strings.TrimSpace(string(rs[cut+1:])))
		}
		if len(rs) > 0 {
			out = append(out, string(rs))
		}
	}
	return out
}

// blogAudioBuildTimings maps edge-tts word boundaries back onto the source sentences.
//
// Matching happens on a whitespace-free copy of both sides. Boundary text is not a clean slice
// of the input: edge-tts reports SSML-escaped fragments (">" arrives as "&gt;" and can be split
// into "&", "g", …), joins punctuation from both sides of a block break ("）\n缺"), and carries
// spaces the source may not have. An exact byte search therefore fails on a large part of a
// long article. Worse, a fragment like "的" would still match somewhere far ahead, moving the
// cursor past the real position; every remaining boundary then fails and the interpolator
// stretches the tail beyond the audio.
//
// So: unescape, remove whitespace, and only accept a match inside a small window after the
// previous one. A miss does not move the cursor. Sentences without any matched word are then
// filled from their neighbours, proportionally to their length, instead of being appended after
// the previous estimate. Duration is the last real word end — never an extrapolated one.
//
// blogAudioBuildTimings 把 edge-tts 词边界映射回源句子。
//
// 匹配在「去掉空白」的副本上进行。边界文本并不是输入的干净切片：edge-tts 会报告 SSML 转义后
// 的碎片（">" 以 "&gt;" 到达，还可能拆成 "&"、"g"……），跨块断行时把两侧标点连在一起
// （"）\n缺"），并带上原文没有的空格。因此在长文里逐字节搜索会大量失败；更糟的是 "的" 这种
// 碎片总能在很远的地方命中，游标被推过真实位置，其后所有边界都失败，插值把尾部拉得比音频还长。
//
// 因此：先反转义、去空白，并且只接受上一次命中之后一个小窗口内的匹配；未命中不移动游标。
// 没有任何词命中的句子由相邻已知句按长度比例补全，而不是接在上一句的估算后面。时长取最后一个
// 真实词边界的结束，绝不使用外推值。
func blogAudioBuildTimings(full string, sentences []string, bounds []blogAudioBound) ([]blogAudioSentence, int64) {
	nfull := blogAudioNormalizeTiming(full)

	type span struct {
		start, end int
		ok         bool
	}
	spans := make([]span, len(sentences))
	cursor := 0
	for i, s := range sentences {
		needle := blogAudioNormalizeTiming(s)
		if len(needle) == 0 {
			continue
		}
		limit := cursor + len(needle) + 32
		if limit > len(nfull) {
			limit = len(nfull)
		}
		idx := blogAudioIndexRunes(nfull, needle, cursor, limit)
		if idx < 0 {
			// A sentence is a substring of full by construction; the wider search is only a
			// guard against an unexpected normalization edge.
			//
			// 句子按构造就是 full 的子串；放宽搜索只是对意外归一化边界的兜底。
			idx = blogAudioIndexRunes(nfull, needle, 0, len(nfull))
		}
		if idx < 0 {
			continue
		}
		spans[i] = span{start: idx, end: idx + len(needle), ok: true}
		cursor = idx + len(needle)
	}

	type word struct {
		start, end int
		o, d       int64
	}
	words := make([]word, 0, len(bounds))
	cursor = 0
	for _, b := range bounds {
		if b.T == "" {
			continue
		}
		needle := blogAudioNormalizeTiming(stdhtml.UnescapeString(b.T))
		if len(needle) == 0 {
			continue
		}
		limit := cursor + len(needle) + 160
		if limit > len(nfull) {
			limit = len(nfull)
		}
		idx := blogAudioIndexRunes(nfull, needle, cursor, limit)
		if idx < 0 {
			// A fragment of an escaped entity or a normalization difference. Skipping it
			// without moving the cursor lets the next real word land in the right place.
			//
			// 转义实体的碎片或归一化差异。跳过且不移动游标，下一个真实词仍能落回正确位置。
			continue
		}
		words = append(words, word{start: idx, end: idx + len(needle), o: b.O, d: b.D})
		cursor = idx + len(needle)
	}

	out := make([]blogAudioSentence, len(sentences))
	for i, s := range sentences {
		out[i] = blogAudioSentence{T: s}
	}
	seen := make([]bool, len(sentences))
	si := 0
	for _, w := range words {
		for si < len(spans) && (!spans[si].ok || w.start >= spans[si].end) {
			si++
		}
		if si >= len(spans) || !spans[si].ok || w.start < spans[si].start {
			continue
		}
		if !seen[si] {
			out[si].S = w.o
			seen[si] = true
		}
		out[si].E = w.o + w.d
	}

	var duration int64
	for _, w := range words {
		if e := w.o + w.d; e > duration {
			duration = e
		}
	}

	lens := make([]int, len(sentences))
	var totalLen int64
	for i, s := range sentences {
		lens[i] = utf8.RuneCountInString(s)
		totalLen += int64(lens[i])
	}

	if len(words) == 0 {
		// No usable boundary at all: fall back to a length-based estimate. duration stays 0 so
		// the caller can still publish a document; the player will simply have coarse windows.
		//
		// 完全拿不到可用边界时退回按长度估算；duration 保持 0，播放器只会得到较粗的时间窗。
		var prev int64
		for i := range out {
			dur := 1200 + int64(lens[i])*160
			out[i].S = prev
			out[i].E = prev + dur
			prev = out[i].E
		}
		return out, prev
	}

	var known []int
	for i := range seen {
		if seen[i] {
			known = append(known, i)
		}
	}
	if len(known) == 0 {
		var prev int64
		for i := range out {
			dur := 1200 + int64(lens[i])*160
			out[i].S = prev
			out[i].E = prev + dur
			prev = out[i].E
		}
		return out, prev
	}

	// fill distributes [start,end) across sentences [from,to), proportionally to their length.
	// 按长度比例把 [start,end) 分配给 [from,to) 之间的句子。
	fill := func(from, to int, start, end int64) {
		if from >= to {
			return
		}
		if end <= start {
			end = start + int64(to-from)*300
		}
		window := end - start
		var part int64
		if total := func() int64 {
			var n int64
			for i := from; i < to; i++ {
				n += int64(lens[i])
			}
			return n
		}(); total > 0 {
			part = total
		} else {
			part = int64(to - from)
		}
		cur := start
		for i := from; i < to; i++ {
			var share int64
			if part > 0 {
				share = window * int64(lens[i]) / part
			}
			if share <= 0 {
				share = window / int64(to-from)
			}
			if share <= 0 {
				share = 1
			}
			out[i].S = cur
			out[i].E = cur + share
			cur += share
		}
		out[to-1].E = end
	}

	if known[0] > 0 {
		fill(0, known[0], 0, out[known[0]].S)
	}
	for k := 0; k+1 < len(known); k++ {
		fill(known[k]+1, known[k+1], out[known[k]].E, out[known[k+1]].S)
	}

	last := known[len(known)-1]
	if last+1 < len(out) {
		rate := float64(0)
		if spanDur := out[last].E - out[last].S; spanDur > 0 && lens[last] > 0 {
			rate = float64(spanDur) / float64(lens[last])
		} else if duration > 0 && totalLen > 0 {
			rate = float64(duration) / float64(totalLen)
		}
		if rate <= 0 {
			rate = 160
		}
		cur := out[last].E
		for i := last + 1; i < len(out); i++ {
			dur := int64(float64(lens[i]) * rate)
			if dur < 300 {
				dur = 300
			}
			out[i].S = cur
			out[i].E = cur + dur
			cur = out[i].E
		}
		// Compress the tail if the estimate runs past the real audio; a window that can never
		// be reached is worse than a short one.
		//
		// 估算越过真实音频时压缩尾部；永远到不了的时间窗比短一点更糟。
		if duration > 0 && cur > duration {
			start := out[last].E
			avail := duration - start
			if avail <= 0 {
				for i := last + 1; i < len(out); i++ {
					out[i].S = duration
					out[i].E = duration + 1
				}
			} else {
				scale := float64(avail) / float64(cur-start)
				cur = start
				for i := last + 1; i < len(out); i++ {
					dur := int64(float64(out[i].E-out[i].S) * scale)
					if dur < 1 {
						dur = 1
					}
					out[i].S = cur
					out[i].E = cur + dur
					cur = out[i].E
				}
			}
		}
	}

	var prev int64
	for i := range out {
		if out[i].S < prev {
			out[i].S = prev
		}
		if out[i].E <= out[i].S {
			out[i].E = out[i].S + 300
		}
		prev = out[i].E
	}
	if duration <= 0 {
		duration = prev
	}
	if len(out) > 0 && out[len(out)-1].E < duration {
		out[len(out)-1].E = duration
	}
	return out, duration
}

// blogAudioNormalizeTiming removes whitespace. Punctuation and case are kept: they are the
// characters that make one boundary distinguishable from another.
//
// blogAudioNormalizeTiming 去掉空白。保留标点与大小写：它们正是区分相邻边界的字符。
func blogAudioNormalizeTiming(s string) []rune {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if !unicode.IsSpace(r) {
			out = append(out, r)
		}
	}
	return out
}

// blogAudioIndexRunes finds needle in hay[from:to]. The explicit window is what stops a common
// short token from matching far ahead of the spoken position.
//
// blogAudioIndexRunes 在 hay[from:to] 中查找 needle。显式窗口阻止常见短词在朗读位置之前很远
// 的地方命中。
func blogAudioIndexRunes(hay, needle []rune, from, to int) int {
	if from < 0 {
		from = 0
	}
	if to > len(hay) {
		to = len(hay)
	}
	if from >= to || len(needle) == 0 || len(needle) > to-from {
		return -1
	}
	first := needle[0]
	for i := from; i <= to-len(needle); i++ {
		if hay[i] != first {
			continue
		}
		ok := true
		for j := 1; j < len(needle); j++ {
			if hay[i+j] != needle[j] {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

func blogAudioTextHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func blogAudioHashPrefix(h string) string {
	if len(h) > 10 {
		return h[:10]
	}
	return h
}

// ── Incremental segmentation ─────────────────────────────────────────────────────────────────
// ── 增量分段 ─────────────────────────────────────────────────────────────────────────────────

// blogAudioChunk is one synthesized segment: the text sent to the sidecar, the sentences it
// covers, and the hash that names its files.
//
// blogAudioChunk 是一个合成分片：发给 sidecar 的文本、它覆盖的句子，以及为它的文件命名的哈希。

type blogAudioChunk struct {
	Hash      string
	Text      string
	Sentences []string
}

// blogAudioChunkDir holds the segments, next to the published MP3s rather than inside out/.
//
// out/ belongs to the sidecar and is swept by it; chunks/ belongs to this service and is swept by
// the mark-and-sweep below. Two owners, two directories.
//
// blogAudioChunkDir 存放分片，与已发布的 MP3 平级而不是放在 out/ 里。
//
// out/ 属于 sidecar、由它清理；chunks/ 属于本服务、由下面的 mark-and-sweep 清理。两个所有者，
// 两个目录。
func blogAudioChunkDir(a *app.App) string {
	return filepath.Join(blogAudioDir(a), "chunks")
}

// blogAudioOwnerUID is the uid audio entries are tagged with.
//
// It is the configured blog owner, the same value every other blog surface is scoped to. Tagging
// entries is what lets the sweep of unpublished articles stay inside one owner's rows instead of
// deleting another owner's audio on a multi-tenant host.
//
// blogAudioOwnerUID 是音频条目绑定到的 uid。
//
// 它是配置的博客所有者，与其它博客面使用的是同一个值。给条目打标签，是为了让「不再公开的文章」
// 的清理只在自己的行内进行，而不会在多租户主机上删掉别人的音频。
func blogAudioOwnerUID(a *app.App) int64 {
	return blogUID(a.Config().Blog.UID)
}

// blogAudioNewChunk builds a segment from a run of sentences.
//
// The sentences are joined with a newline rather than a space: the sidecar reads a paragraph break
// as a slightly longer pause, which is what the source block meant.
//
// blogAudioNewChunk 用一串句子构建分片。
//
// 句子之间用换行而不是空格连接：sidecar 把段落断行读成稍长的停顿，正是源块的意思。
func blogAudioNewChunk(voice string, sentences []string) blogAudioChunk {
	text := strings.Join(sentences, "\n")
	return blogAudioChunk{
		Hash:      blogAudioChunkHash(voice, text),
		Text:      text,
		Sentences: sentences,
	}
}

// blogAudioChunkHash is sha256 over the voice and the whitespace-normalised block text.
//
// Including the voice is what stops a segment synthesized with one voice from being spliced into
// an article read with another: the audio would be correct for the text and wrong for the
// listener. Normalising whitespace means re-flowing a paragraph (Obsidian hard-wraps on save)
// does not throw away a segment that sounds identical.
//
// blogAudioChunkHash 是对音色与去空白后的块文本做 sha256。
//
// 把音色算进去，是为了阻止用一个音色合成的分片被拼进另一音色朗读的文章：那段音频对文本正确、
// 对听众错误。归一化空白，意味着把一个段落重新排版（Obsidian 保存时会硬换行）不会丢掉一段听起来
// 完全一样的分片。
func blogAudioChunkHash(voice, text string) string {
	return blogAudioTextHash(voice + "|" + blogAudioNormalizeChunkText(text))
}

func blogAudioNormalizeChunkText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func blogAudioShortHash(h string) string { return blogAudioHashPrefix(h) }

// blogAudioPlanChunks splits the article into synthesizable segments.
//
// Boundaries are natural blocks first (a paragraph never spans two segments) and the target size
// second. Both matter: block boundaries are what make an edit local, and the target size is what
// keeps one request from lasting twenty minutes and holding the synthesizer.
//
// blogAudioPlanChunks 把文章切成可合成的分片。
//
// 边界首先是自然块（一个段落绝不跨两个分片），其次是目标长度。两者都重要：块边界让一次修改只影响
// 局部，目标长度则避免一个请求持续二十分钟、一直占着合成器。
func blogAudioPlanChunks(voice string, blocks, sentences []string) []blogAudioChunk {
	var out []blogAudioChunk
	acc := make([]string, 0, 4)
	runes := 0
	flush := func() {
		if len(acc) == 0 {
			return
		}
		out = append(out, blogAudioNewChunk(voice, acc))
		acc = make([]string, 0, 4)
		runes = 0
	}
	add := func(text string) {
		n := utf8.RuneCountInString(text)
		if runes > 0 && runes+n > blogAudioChunkTargetRunes {
			flush()
		}
		acc = append(acc, text)
		runes += n
	}

	if len(blocks) > 0 {
		for _, block := range blocks {
			// Planning from the block's own sentence split reproduces job.Sentences exactly,
			// which is what keeps the final transcript identical to the one the page builds.
			//
			// 从块自己的句子切分出发，能精确复现 job.Sentences，这正是最终转写与页面构建的
			// 那份完全一致的原因。
			for _, s := range blogAudioSplitBlock(block) {
				add(s)
			}
			flush()
		}
		flush()
		return out
	}

	// No blocks (a caller built the job from sentences only): fall back to the same greedy rule.
	// 没有块（调用方只用句子构建了任务）：退回同一套贪心规则。
	for _, s := range sentences {
		add(s)
	}
	flush()
	return out
}

// ── MPEG frame validation & atomic writes ───────────────────────────────────────────────────
// ── MPEG 帧校验与原子写入 ───────────────────────────────────────────────────────────────────

// blogAudioValidateMP3 rejects anything that is not a clean run of MPEG-2 24 kHz / 48 kbps mono
// frames.
//
// The check exists because concatenation is only lossless when every input has the same frame
// geometry: one 44.1 kHz or stereo segment anywhere in the chain shifts every following frame
// boundary, and the offsets computed from byte counts then point at the wrong audio. It also
// rejects the container headers a normal encoder would put at the start (ID3) or the end (TAG),
// and the Xing/Info frame header — none of which may appear in the middle of a concatenation.
//
// The Xing/Info scan is limited to the first frame on purpose: a whole-file substring search for
// four ASCII bytes inside compressed audio produces false positives (one chance in ~4 billion per
// offset is not small in a 20 MB file). Those tags only ever live at the start.
//
// blogAudioValidateMP3 拒绝一切不是干净的 MPEG-2 24 kHz / 48 kbps 单声道帧序列的东西。
//
// 之所以要这道检查：只有每段输入帧几何相同，拼接才是无损的——链中任何一段是 44.1 kHz 或立体声，
// 其后每个帧边界都会错位，而按字节数算出的偏移就指向了错误的音频。它同时拒绝正常编码器会放在
// 开头（ID3）或结尾（TAG）的容器头，以及 Xing/Info 帧头——这些都不能出现在拼接的中间。
//
// Xing/Info 的扫描刻意限定在第一帧：在压缩音频里全文搜四个 ASCII 字节会产生误报
// （每个偏移约四十亿分之一的概率，在 20MB 文件里并不算小）。那些标签只会出现在开头。
func blogAudioValidateMP3(data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("empty mp3")
	}
	if len(data)%blogAudioFrameBytes != 0 {
		return fmt.Errorf("length %d is not a multiple of %d", len(data), blogAudioFrameBytes)
	}
	if len(data) >= 3 && string(data[:3]) == "ID3" {
		return fmt.Errorf("starts with an ID3 tag")
	}
	if len(data) >= 128 && string(data[len(data)-128:len(data)-125]) == "TAG" {
		return fmt.Errorf("ends with an ID3v1 TAG")
	}
	first := data[:blogAudioFrameBytes]
	if bytes.Contains(first, []byte("Xing")) || bytes.Contains(first, []byte("Info")) {
		return fmt.Errorf("first frame carries a Xing/Info header")
	}
	for off := 0; off < len(data); off += blogAudioFrameBytes {
		h := data[off : off+4]
		// FF F3: MPEG-2 Layer III. 0x64: bitrate index 6 (48 kbps), sample-rate index 1 (24 kHz),
		// no padding. The top two bits of the fourth byte are the channel mode; 3 is mono.
		//
		// FF F3：MPEG-2 Layer III。0x64：码率索引 6（48 kbps）、采样率索引 1（24 kHz）、无填充。
		// 第四字节高两位是声道模式；3 为单声道。
		if h[0] != 0xFF || h[1] != 0xF3 || h[2] != 0x64 {
			return fmt.Errorf("frame at %d has header %02X %02X %02X, want FF F3 64", off, h[0], h[1], h[2])
		}
		if h[3]>>6 != 3 {
			return fmt.Errorf("frame at %d is not mono (byte 4 = %02X)", off, h[3])
		}
	}
	return nil
}

// blogAudioReadChunkPair loads a cached (mp3, timings) pair and validates both.
//
// A pair that fails validation is not an error the caller should report: it is a cache miss, and
// the caller regenerates. Returning that as an error is what makes a corrupted segment heal
// instead of poisoning every article that shares the block.
//
// blogAudioReadChunkPair 读取缓存的 (mp3, timings) 对并校验两者。
//
// 校验失败的对不是调用方该报告的错误：它是一次缓存未命中，调用方会重建。把它当错误返回，
// 正是让一个损坏分片自愈、而不是毒害每个共用该块的文章的原因。
func blogAudioReadChunkPair(mp3Path, timingsPath string) ([]byte, *blogAudioTimingsDoc, error) {
	seg, err := os.ReadFile(mp3Path)
	if err != nil {
		return nil, nil, err
	}
	if err := blogAudioValidateMP3(seg); err != nil {
		return nil, nil, err
	}
	b, err := os.ReadFile(timingsPath)
	if err != nil {
		return nil, nil, err
	}
	var doc blogAudioTimingsDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, nil, err
	}
	if len(doc.Sentences) == 0 {
		return nil, nil, fmt.Errorf("chunk timings carry no sentences")
	}
	return seg, &doc, nil
}

// blogAudioWriteBytesAtomic writes data to path through a temporary file in the same directory.
//
// The rename is what makes a crash safe: readers either see the previous complete file or the new
// complete file, never a half-written one. The temporary name ends in .tmp so the sweep skips it.
//
// blogAudioWriteBytesAtomic 通过与目标同目录的临时文件写入 path。
//
// 原子重命名正是崩溃安全的来源：读者要么看到上一份完整文件，要么看到新的完整文件，绝不会看到写了一半的。
// 临时名以 .tmp 结尾，清理会跳过它。
func blogAudioWriteBytesAtomic(path string, data []byte) error {
	tmpFile, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	// os.CreateTemp creates 0o600; static audio/timings files need 0o644 for readers.
	//
	// os.CreateTemp 创建的文件权限为 0o600；供读者读取的静态音频/时间轴文件需要 0o644。
	if err := os.Chmod(tmp, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// blogAudioGCChunks is the mark-and-sweep pass over the segment directory.
//
// Mark: every chunk hash referenced by any audio.json entry. Sweep: every chunk file that is not
// referenced AND whose mtime is older than the grace period. The age test is the whole safety
// argument — a segment written by a running job is referenced only after that job finishes, so
// "unreferenced" alone would delete work in progress.
//
// blogAudioGCChunks 是分片目录上的 mark-and-sweep。
//
// Mark：被任何 audio.json 条目引用的分片哈希。Sweep：既未被引用、且 mtime 早于宽限期的分片文件。
// 年龄判断是全部安全论证——正在运行的任务写下的分片要到它结束后才被引用，因此只看「未被引用」
// 会删掉正在做的事。
func blogAudioGCChunks(a *app.App, now time.Time) (int, error) {
	referenced := make(map[string]struct{})
	if m := blogAudioManifestCached(a); m != nil {
		for _, it := range m.Items {
			for _, h := range it.Chunks {
				referenced[h] = struct{}{}
			}
		}
	}
	return blogAudioSweepChunks(blogAudioChunkDir(a), referenced, now)
}

// blogAudioSweepChunks is the sweep itself, separated from the manifest read so the rule can be
// tested against a temporary directory instead of a whole application container.
//
// blogAudioSweepChunks 是清理本身，从清单读取中分离出来，使这条规则能在临时目录上被测试，
// 而不是需要一个完整的应用容器。
func blogAudioSweepChunks(dir string, referenced map[string]struct{}, now time.Time) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	if referenced == nil {
		referenced = make(map[string]struct{})
	}

	removed := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasSuffix(name, ".tmp") {
			// A write is either in progress or was interrupted; the sweep leaves it alone. A
			// crashed .tmp is bounded in count and will be replaced by the next write.
			//
			// 写入正在进行或被中断；清理不碰它。崩溃留下的 .tmp 数量有界，下次写入会替换它。
			continue
		}
		hash := strings.TrimSuffix(strings.TrimSuffix(name, ".mp3"), ".timings.json")
		if _, ok := referenced[hash]; ok {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) < blogAudioGCTimeout {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			continue
		}
		removed++
	}
	return removed, nil
}

// ── Process drain signal ─────────────────────────────────────────────────────────────────────
// ── 进程排水信号 ─────────────────────────────────────────────────────────────────────────

var (
	blogAudioDrainMu sync.Mutex
	blogAudioDrainCh <-chan struct{}
)

// SetBlogDrainSignal installs the process-wide drain channel. Called once, by run_server, from
// the safe_close instance that owns the two-phase shutdown.
//
// It is a package-level setter rather than a field threaded through six constructors because the
// generator is created deep inside route registration, where the shutdown owner is not in scope.
//
// SetBlogDrainSignal 装进程级排水通道。由 run_server 从拥有两阶段停机的 safe_close 实例调用一次。
//
// 它是包级 setter，而不是穿过六个构造函数传下去的字段：生成器在路由注册的深处创建，那里拿不到
// 停机的所有者。
func SetBlogDrainSignal(ch <-chan struct{}) {
	blogAudioDrainMu.Lock()
	blogAudioDrainCh = ch
	blogAudioDrainMu.Unlock()
}

func blogAudioDrainSignal() <-chan struct{} {
	blogAudioDrainMu.Lock()
	defer blogAudioDrainMu.Unlock()
	return blogAudioDrainCh
}

// ── Upload-triggered regeneration ─────────────────────────────────────────────────────────
// ── 上传触发的重生成 ───────────────────────────────────────────────────────────────────────

// blogAudioSyncHub turns note writes into background audio jobs.
//
// Two delays with two different jobs:
//
//   - the Stale flag is written as soon as the write happens (a manifest read-modify-write), so
//     a restart inside the debounce window still knows the audio is out of date;
//   - the job itself is enqueued only after blogAudioSyncDebounce of quiet, because an editor
//     saves a note many times a minute and each save would otherwise pay for a synthesis.
//
// blogAudioSyncHub 把笔记写入变成后台音频任务。
//
// 两个延迟、两件不同的事：
//
//   - Stale 标记在写入发生时就落下（一次清单读-改-写），因此即使在防抖窗口内重启，也仍知道音频过期；
//   - 任务本身只在静默 blogAudioSyncDebounce 之后入队，因为编辑器一分钟会保存很多次，否则每次保存
//     都要付一次合成的钱。
type blogAudioSyncHub struct {
	gen  *blogAudioGen
	list func(ctx context.Context, uid int64) ([]*dto.BlogEntryDTO, error)

	mu     sync.Mutex
	timers map[int64]*time.Timer
	paths  map[int64]map[string]struct{}
}

var (
	blogAudioHubMu sync.Mutex
	blogAudioHubs  = make(map[*app.App]*blogAudioSyncHub)
)

// blogAudioSyncHubFor returns the hub for this container, installing the service-layer hook.
//
// The hook is registered here — once per container — rather than in each router: a second
// registration would overwrite the first with an equivalent closure, and the point of the
// registry is that the queue is shared.
//
// blogAudioSyncHubFor 返回该容器的 hub，并装入服务层钩子。
//
// 钩子在这里按容器注册一次，而不是每个路由都注册：第二次注册会用等价的闭包覆盖第一次，而这个注册表
// 的意义就在于队列是共用的。
func blogAudioSyncHubFor(a *app.App, gen *blogAudioGen, list func(ctx context.Context, uid int64) ([]*dto.BlogEntryDTO, error)) *blogAudioSyncHub {
	blogAudioHubMu.Lock()
	defer blogAudioHubMu.Unlock()
	if h := blogAudioHubs[a]; h != nil {
		return h
	}
	h := &blogAudioSyncHub{
		gen:    gen,
		list:   list,
		timers: make(map[int64]*time.Timer),
		paths:  make(map[int64]map[string]struct{}),
	}
	blogAudioHubs[a] = h
	service.RegisterBlogArticleChangeNotifier(h.notify)
	// Resume anything a restart left stale, after the HTTP surface has had a moment to come up.
	// 重启留下的 Stale 条目在 HTTP 面起来一会儿之后再续跑。
	go func() {
		time.Sleep(15 * time.Second)
		h.resumeStale()
	}()
	return h
}

// resumeStale re-enqueues the articles whose audio was left stale by a restart inside the debounce
// window, or by a synthesis interrupted by the last shutdown.
//
// Each job re-renders its note, so a note that changed again (or stopped being public) while the
// process was down is handled by the same path as a live edit.
//
// resumeStale 重新入队那些因防抖窗口内重启、或因上次停机打断合成而留下 Stale 的文章。
//
// 每个任务都会重新渲染它的笔记，因此在进程停机期间又改过（或不再公开）的笔记，走的是与实时编辑
// 同一条路径。
func (h *blogAudioSyncHub) resumeStale() {
	if h == nil || h.gen == nil || h.gen.draining() {
		return
	}
	m := blogAudioManifestCached(h.gen.app)
	if m == nil {
		return
	}
	owner := blogAudioOwnerUID(h.gen.app)
	for slug, e := range m.Items {
		if !e.Stale || e.UID != owner || e.UID == 0 {
			continue
		}
		h.gen.enqueueBulk(&blogAudioJob{
			Slug:  slug,
			Path:  e.Path,
			Voice: blogAudioDefaultVoice,
		})
	}
}

// notify receives one note write (notePath set) or one publication change (notePath empty).
//
// notify 接收一次笔记写入（带 notePath）或一次发布状态变更（notePath 为空）。
func (h *blogAudioSyncHub) notify(uid int64, notePath string) {
	if h == nil || h.gen == nil {
		return
	}
	uid = blogUID(uid)
	path := strings.TrimSpace(notePath)

	h.mu.Lock()
	set := h.paths[uid]
	if set == nil {
		set = make(map[string]struct{})
		h.paths[uid] = set
	}
	if path != "" {
		set[path] = struct{}{}
	}
	if t := h.timers[uid]; t != nil {
		t.Stop()
	}
	h.timers[uid] = time.AfterFunc(blogAudioSyncDebounce, func() { h.flush(uid) })
	h.mu.Unlock()

	if path != "" {
		// O(1) in the number of published notes: the manifest row carries the note path, so this
		// is a file read-modify-write rather than a listing of every share.
		//
		// 复杂度与已发布笔记数无关：清单行带着笔记路径，因此这是一次文件读-改-写，而不是列举所有分享。
		blogAudioMarkStalePath(h.gen.app, path)
		return
	}
	go h.markAllStale(uid)
}

// markAllStale persists the invalidation for every published note of uid. Used by the
// publication-change trigger, where the write does not name a single note.
//
// markAllStale 为 uid 的每篇已发布笔记持久化失效标记。供发布状态变更使用——那种写入不指名某篇笔记。
func (h *blogAudioSyncHub) markAllStale(uid int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	entries, err := h.list(ctx, uid)
	if err != nil {
		return
	}
	slugs := make([]string, 0, len(entries))
	for _, e := range entries {
		if e != nil {
			slugs = append(slugs, e.Slug)
		}
	}
	blogAudioMarkStaleSlugs(h.gen.app, slugs)
}

// flush turns the debounced writes into bulk jobs.
//
// flush 把防抖后的写入变成批量任务。
func (h *blogAudioSyncHub) flush(uid int64) {
	h.mu.Lock()
	paths := h.paths[uid]
	delete(h.paths, uid)
	delete(h.timers, uid)
	h.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	entries, err := h.list(ctx, uid)
	if err != nil {
		// The Stale flags stay where they are, so the next write — or the next start — retries.
		// Stale 标记留在原处，下一次写入——或下次启动——会重试。
		return
	}

	live := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		if e != nil {
			live[e.Slug] = struct{}{}
		}
	}

	all := len(paths) == 0
	selected := make([]*dto.BlogEntryDTO, 0, len(entries))
	slugs := make([]string, 0, len(entries))
	for _, e := range entries {
		if e == nil {
			continue
		}
		if !all {
			if _, ok := paths[e.Path]; !ok {
				continue
			}
		}
		selected = append(selected, e)
		slugs = append(slugs, e.Slug)
	}
	blogAudioMarkStaleSlugs(h.gen.app, slugs)
	if all {
		// A publication change can also mean an article stopped being public; its audio must
		// not stay on the site (or in the manifest) as if it were still published.
		//
		// 发布状态变更也可能是某篇文章不再公开；它的音频不能还像已发布一样留在站点上（或清单里）。
		blogAudioManifestDropUnpublished(h.gen.app, blogAudioOwnerUID(h.gen.app), live)
	}

	for _, e := range selected {
		h.gen.enqueueBulk(&blogAudioJob{
			Slug:  e.Slug,
			Path:  e.Path,
			Voice: blogAudioDefaultVoice,
		})
	}
}

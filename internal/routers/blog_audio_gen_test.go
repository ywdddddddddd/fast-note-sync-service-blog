package routers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestBlogAudioExtractNestedBlocks is the regression test for the highlight outage: Obsidian
// renders list items as <li><p>…</p></li>, and an extractor that stops at the <li> loses half
// the article. The expected text is the browser's buildArticleText output for the same body.
//
// TestBlogAudioExtractNestedBlocks 是这次高亮失效的回归测试：Obsidian 把列表项渲染成
// <li><p>…</p></li>，在 <li> 处停下的提取器会丢掉半个正文。期望值就是浏览器 buildArticleText
// 对同一段 HTML 的输出。
func TestBlogAudioExtractNestedBlocks(t *testing.T) {
	body := `<p>开头</p>
<ul>
  <li><p>列表里的段落</p></li>
  <li>列表直属文本</li>
</ul>
<blockquote><p>引用里的段落</p></blockquote>
<table><tr><td><p>表格里的段落</p></td><td>表格数据</td></tr></table>
<p>公式 <span class="math-inline">\rightarrow</span> 之后</p>
<pre><code>代码不能朗读</code></pre>`

	full, sentences := blogAudioExtract(body)
	want := "开头\n列表里的段落\n列表直属文本\n引用里的段落\n表格里的段落\n公式 之后"
	if full != want {
		t.Fatalf("extracted text mismatch:\n got: %q\nwant: %q", full, want)
	}
	if len(sentences) < 6 {
		t.Fatalf("sentences = %d, want at least 6: %#v", len(sentences), sentences)
	}
	for _, s := range sentences {
		if strings.Contains(s, "rightarrow") || strings.Contains(s, "代码不能朗读") || strings.Contains(s, "表格数据") {
			t.Errorf("excluded content leaked into transcript: %q", s)
		}
	}
}

// TestBlogAudioBuildTimingsEntityFragments covers the failure that stretched 1.203's timeline
// to 28 minutes for a 22-minute MP3: edge-tts reports ">" as SSML pieces ("&", "g", …), an exact
// search misses them, and the old sequential interpolator pushed every later sentence forward.
//
// TestBlogAudioBuildTimingsEntityFragments 覆盖 1.203 时间轴被拉到 28 分钟（音频只有 22 分钟）
// 的故障：edge-tts 把 ">" 报告成 SSML 碎片（"&"、"g"……），逐字搜索匹配不到，旧的顺序插值把
// 其后每一句都往后推。
func TestBlogAudioBuildTimingsEntityFragments(t *testing.T) {
	full := "甲乙丙丁 从 A>B 再到 C。\n随后是结尾。"
	sentences := []string{"甲乙丙丁 从 A>B 再到 C", "随后是结尾"}
	bounds := []blogAudioBound{
		{T: "甲乙丙丁", O: 100, D: 300},
		{T: "从", O: 500, D: 100},
		{T: "A", O: 700, D: 100},
		{T: "&", O: 800, D: 50},
		{T: "g", O: 850, D: 50},
		{T: "B", O: 950, D: 100},
		{T: "再到", O: 1100, D: 200},
		{T: "C", O: 1400, D: 100},
		{T: "随后", O: 1600, D: 200},
		{T: "是", O: 1900, D: 100},
		{T: "结尾", O: 2100, D: 300},
	}
	out, duration := blogAudioBuildTimings(full, sentences, bounds)
	if len(out) != 2 {
		t.Fatalf("sentences = %d", len(out))
	}
	if out[0].S != 100 || out[0].E != 1500 {
		t.Errorf("first sentence = [%d,%d], want [100,1500]", out[0].S, out[0].E)
	}
	if out[1].S < 1500 || out[1].E != 2400 {
		t.Errorf("second sentence = [%d,%d], want start>=1500 end=2400", out[1].S, out[1].E)
	}
	if duration != 2400 {
		t.Errorf("duration = %d, want last real word end 2400", duration)
	}
}

// TestBlogAudioBuildTimingsInterpolatesGap makes sure an unmatched sentence between two matched
// ones is placed inside the real interval, not appended after the previous estimate.
//
// TestBlogAudioBuildTimingsInterpolatesGap 确认两句已匹配之间的未匹配句落在真实区间内，而不是
// 接在上一句估算之后。
// TestBlogAudioEnqueueReplacesStaleReady is the state-machine half of the 1.203 report: a
// "ready" state from the previous text must not satisfy a job for the current text, otherwise
// prepare answers with the old audio and the regeneration never starts.
//
// TestBlogAudioEnqueueReplacesStaleReady 是 1.203 报告的状态机部分：上一版正文的 ready 状态不能
// 满足当前正文的任务，否则 prepare 会拿旧音频作答，重生成永远不会开始。
func TestBlogAudioEnqueueReplacesStaleReady(t *testing.T) {
	g := &blogAudioGen{
		jobs: map[string]*blogAudioJobState{
			"s": {Status: blogAudioReadyStatus, TextHash: "old"},
		},
		queue: make(chan *blogAudioJob, 4),
	}
	status, _, ok := g.enqueue(&blogAudioJob{Slug: "s", TextHash: "new", Estimate: 12})
	if !ok || status != blogAudioQueued {
		t.Fatalf("enqueue = (%q,%v), want queued,true", status, ok)
	}
	st := g.status("s")
	if st.Status != blogAudioQueued || st.TextHash != "new" {
		t.Fatalf("state = %+v, want queued/new", st)
	}
	if len(g.queue) != 1 {
		t.Fatalf("queue length = %d, want 1", len(g.queue))
	}
}

// TestBlogAudioEnqueueDeduplicatesQueued: polling prepare while the same job waits must not
// fill the small queue with duplicates.
//
// TestBlogAudioEnqueueDeduplicatesQueued：任务等待期间反复 prepare 不能把小队列塞满重复项。
func TestBlogAudioEnqueueDeduplicatesQueued(t *testing.T) {
	g := &blogAudioGen{
		jobs: map[string]*blogAudioJobState{
			"s": {Status: blogAudioQueued, Estimate: 7, TextHash: "same"},
		},
		queue: make(chan *blogAudioJob, 4),
	}
	status, est, ok := g.enqueue(&blogAudioJob{Slug: "s", TextHash: "same", Estimate: 99})
	if !ok || status != blogAudioQueued || est != 7 {
		t.Fatalf("enqueue = (%q,%d,%v), want queued,7,true", status, est, ok)
	}
	if len(g.queue) != 0 {
		t.Fatalf("queue length = %d, want 0", len(g.queue))
	}
}

func TestBlogAudioBuildTimingsInterpolatesGap(t *testing.T) {
	full := "第一句。\n中间没有边界。\n最后一句。"
	sentences := []string{"第一句", "中间没有边界", "最后一句"}
	bounds := []blogAudioBound{
		{T: "第一句", O: 100, D: 300},
		{T: "最后一句", O: 3000, D: 300},
	}
	out, duration := blogAudioBuildTimings(full, sentences, bounds)
	if out[1].S < out[0].E || out[1].E > out[2].S {
		t.Errorf("middle sentence [%d,%d] outside [%d,%d]", out[1].S, out[1].E, out[0].E, out[2].S)
	}
	if duration != 3300 {
		t.Errorf("duration = %d, want 3300", duration)
	}
	if out[2].S != 3000 || out[2].E != 3300 {
		t.Errorf("last sentence = [%d,%d], want [3000,3300]", out[2].S, out[2].E)
	}
}

// blogAudioTestFrame is one MPEG-2 24 kHz / 48 kbps mono frame: 144 bytes, header FF F3 64, and a
// fourth byte whose top two bits say "mono". The body bytes are irrelevant to the validator —
// which is exactly the point: it never decodes audio, it checks frame geometry.
//
// blogAudioTestFrame 是一帧 MPEG-2 24 kHz / 48 kbps 单声道帧：144 字节、帧头 FF F3 64，
// 第四字节高两位表示单声道。正文字节与校验器无关——这正是关键：它不解码音频，只检查帧几何。
func blogAudioTestFrame(n int) []byte {
	out := make([]byte, 0, n*blogAudioFrameBytes)
	for i := 0; i < n; i++ {
		frame := make([]byte, blogAudioFrameBytes)
		frame[0] = 0xFF
		frame[1] = 0xF3
		frame[2] = 0x64
		frame[3] = 0xC4
		out = append(out, frame...)
	}
	return out
}

// TestBlogAudioValidateMP3 covers the frame scan that runs before any concatenation. Every case
// here is a real failure mode: a different sample rate shifts every following frame boundary, an
// ID3 header at the start would be replayed mid-file, and a Xing header cannot appear anywhere but
// the first frame of the published file.
//
// TestBlogAudioValidateMP3 覆盖拼接前的帧扫描。每一个用例都是真实的失败模式：采样率不同会使其后
// 每个帧边界错位，开头的 ID3 头会在文件中间被回放，而 Xing 头只能出现在发布文件的第一帧。
func TestBlogAudioValidateMP3(t *testing.T) {
	if err := blogAudioValidateMP3(blogAudioTestFrame(4)); err != nil {
		t.Fatalf("clean frames rejected: %v", err)
	}

	cases := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"partial frame", blogAudioTestFrame(2)[:250]},
		{"mpeg-1 header", func() []byte {
			b := blogAudioTestFrame(2)
			b[blogAudioFrameBytes+1] = 0xFB
			return b
		}()},
		{"stereo frame", func() []byte {
			b := blogAudioTestFrame(2)
			b[blogAudioFrameBytes+3] = 0x44
			return b
		}()},
		{"id3 prefix", append([]byte("ID3"), blogAudioTestFrame(2)...)},
		{"id3v1 trailer", append(blogAudioTestFrame(2), append(make([]byte, 125), []byte("TAG")...)...)},
		{"xing in first frame", func() []byte {
			b := blogAudioTestFrame(2)
			copy(b[40:], []byte("Xing"))
			return b
		}()},
	}
	for _, c := range cases {
		if err := blogAudioValidateMP3(c.data); err == nil {
			t.Errorf("%s: accepted, want rejected", c.name)
		}
	}

	// Xing in a later frame is legitimate audio data, not a header: a whole-file substring search
	// would reject a perfectly good segment roughly one time in a few hundred megabytes, which is
	// why the scan is limited to the first frame.
	//
	// 后面帧里的 Xing 是正常的音频数据、不是头：全文搜索会把一段完全正常的分片按几百 MB 一次的
	// 概率误判，因此扫描限定在第一帧。
	late := blogAudioTestFrame(3)
	copy(late[blogAudioFrameBytes+40:], []byte("Xing"))
	if err := blogAudioValidateMP3(late); err != nil {
		t.Fatalf("Xing-shaped audio in a later frame rejected: %v", err)
	}
}

// TestBlogAudioPlanChunksIsCompleteAndLocal is the two properties the whole incremental design
// rests on:
//
//	completeness — the segments' sentences are exactly the article's sentences, in order, so the
//	                transcript the player highlights is the one the page extracts;
//	locality     — editing one block changes only that block's segment hashes, which is what makes
//	                an edit cost one paragraph of synthesis instead of the whole article's.
//
// TestBlogAudioPlanChunksIsCompleteAndLocal 是整套增量设计赖以成立的两条性质：
//
//	完整性——各分片的句子恰好就是文章的句子，顺序一致，因此播放器高亮的转写就是页面提取的那份；
//	局部性——改一个块只改变那个块的分片哈希，这正是「一次修改的代价是一个段落的合成」的来源。
func TestBlogAudioPlanChunksIsCompleteAndLocal(t *testing.T) {
	long := strings.Repeat("这是一段足够长的正文用来撑开一个分片。", 12)
	blocks := []string{
		"第一段很短。",
		long,
		"第三段也很短，但它足够独立。",
	}
	wantSentences := blogAudioSplitSentences(blocks)
	chunks := blogAudioPlanChunks(blogAudioDefaultVoice, blocks, wantSentences)
	if len(chunks) < 3 {
		t.Fatalf("chunks = %d, want at least one per paragraph", len(chunks))
	}

	var got []string
	for _, c := range chunks {
		if c.Hash == "" {
			t.Fatal("chunk has no hash")
		}
		got = append(got, c.Sentences...)
	}
	if strings.Join(got, "|") != strings.Join(wantSentences, "|") {
		t.Fatalf("chunk sentences are not the article's sentences:\n got %d\nwant %d", len(got), len(wantSentences))
	}

	// Same voice + same text ⇒ same hash. Whitespace re-flow must not invalidate a segment: the
	// editor hard-wraps on save, and re-wrapping a paragraph does not change a spoken syllable.
	//
	// 音色与文本相同 ⇒ 哈希相同。重新换行不得使分片失效：编辑器保存时会硬换行，而把一个段落重新换行
	// 不会改变任何一个读音。
	reflowed := strings.Join(strings.Fields(long), " ")
	if blogAudioChunkHash(blogAudioDefaultVoice, long) != blogAudioChunkHash(blogAudioDefaultVoice, reflowed) {
		t.Error("re-wrapping a paragraph changed its chunk hash")
	}
	// A different voice is a different segment, even for identical text.
	// 不同音色就是不同分片，即使文本相同。
	if blogAudioChunkHash(blogAudioDefaultVoice, long) == blogAudioChunkHash("zh-CN-YunxiNeural", long) {
		t.Error("a different voice produced the same chunk hash")
	}

	before := map[string]struct{}{}
	for _, c := range chunks {
		before[c.Hash] = struct{}{}
	}
	edited := []string{
		"第一段很短。",
		long,
		"第三段也被改过了。",
	}
	editedSentences := blogAudioSplitSentences(edited)
	after := map[string]struct{}{}
	for _, c := range blogAudioPlanChunks(blogAudioDefaultVoice, edited, editedSentences) {
		after[c.Hash] = struct{}{}
	}
	var reused int
	for h := range before {
		if _, ok := after[h]; ok {
			reused++
		}
	}
	if reused < 2 {
		t.Errorf("editing the last paragraph invalidated %d of %d chunks; only that paragraph should change",
			len(before)-reused, len(before))
	}
}

// TestBlogAudioSweepChunksKeepsGracePeriod is the mark-and-sweep rule: delete a segment only when it
// is referenced by no manifest row AND older than the grace period. The age half is the safety
// argument — a segment produced by a running job is unreferenced until that job finishes.
//
// TestBlogAudioSweepChunksKeepsGracePeriod 是 mark-and-sweep 的规则：只删除既未被任何清单行引用、
// 又早于宽限期的分片。年龄那一半正是安全论证——正在运行的任务产出的分片，要等它结束后才被引用。
func TestBlogAudioSweepChunksKeepsGracePeriod(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old := now.Add(-2 * time.Hour)
	fresh := now.Add(-2 * time.Minute)

	write := func(name string, at time.Time) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
		return p
	}

	keepReferenced := write("aaa.mp3", old)
	keepReferencedJSON := write("aaa.timings.json", old)
	dropOld := write("bbb.mp3", old)
	dropOldJSON := write("bbb.timings.json", old)
	keepFresh := write("ccc.mp3", fresh)
	keepTemp := write("ddd.mp3.tmp", old)

	referenced := map[string]struct{}{"aaa": {}}
	removed, err := blogAudioSweepChunks(dir, referenced, now)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 {
		t.Fatalf("removed = %d, want 2 (one orphan pair)", removed)
	}
	for _, p := range []string{keepReferenced, keepReferencedJSON, keepFresh, keepTemp} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was removed but must be kept", filepath.Base(p))
		}
	}
	for _, p := range []string{dropOld, dropOldJSON} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s survived the sweep", filepath.Base(p))
		}
	}

	// A missing directory is normal (no audio ever generated) and must not be an error.
	// 目录不存在是常态（从未生成过音频），不得当作错误。
	if n, err := blogAudioSweepChunks(filepath.Join(dir, "absent"), nil, now); n != 0 || err != nil {
		t.Errorf("absent dir = (%d,%v), want (0,nil)", n, err)
	}
}

// TestBlogAudioExtractOfPlainSectionHashesStable is the guard for the reading player: the body
// no longer folds h3 sections, and wrapping a section in a manual <details> must not change the
// extracted text, because textHash is computed from it and a changed hash makes the player
// refuse to paint any highlight.
//
// TestBlogAudioExtractOfPlainSectionHashesStable 是朗读播放器的护栏：正文不再折叠 h3 小节，
// 且手动包一层 <details> 不得改变提取出的文本，因为 textHash 由它算出，而哈希一变，
// 播放器就拒绝画任何高亮。
func TestBlogAudioExtractOfPlainSectionHashesStable(t *testing.T) {
	plain := `<h2 id="s">小节一</h2>
<h3 id="a">三级标题</h3>
<p>第一段正文。</p>
<ul><li>条目</li></ul>`
	withDetails := `<h2 id="s">小节一</h2>
<h3 id="a">三级标题</h3>
<details open><p>第一段正文。</p><ul><li>条目</li></ul></details>`

	fullPlain, _ := blogAudioExtract(plain)
	fullDetails, _ := blogAudioExtract(withDetails)
	if fullPlain != fullDetails {
		t.Fatalf("details wrapper changed the transcript:\n plain: %q\ndetails: %q", fullPlain, fullDetails)
	}
	if blogAudioTextHash(fullPlain) != blogAudioTextHash(fullDetails) {
		t.Fatal("details wrapper changed textHash, which would kill every highlight in the article")
	}
}

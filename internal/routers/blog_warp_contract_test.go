package routers

import (
	"strings"
	"testing"
)

// TestWarpScriptContract 锁住过渡脚本的契约。
//
// 三代实现，每一代都是站主验收退回后重写的：
//
//	星空（2026-10 之前）→ 只有「关于我」一条入口
//	星空 + 事件委托（2026-10-28）→ 覆盖所有文章链接
//	钢笔手写 + 遮罩常驻（2026-11-06）→ 覆盖所有站内导航，遮罩在每一页都预先存在
//
// 第三代是站主用录屏退回三次具体失败之后写的，因此这里的断言直接对应那三条：
// 入站要有动画、返回不能全白、动画播完不能还在读条。
//
// 第四代（2026-12-05）只翻转了第一条：站主决定「去掉入场，只留离场转场」—— 不透明的入场遮罩
// 至少挡 2.4 秒，还要等所有非懒加载的图片到齐。手写的那一遍从此只在点击时播放。
// 另两条原样保留。
//
// 第五代（2026-12-05，同日）：站主说「过场动画有点拖沓」，把它的生效范围收窄为只在跨过首页这条边界时
// 播放——首页 → 其它页面、其它页面 → 首页；两侧内部的移动（列表 → 文章等）立刻完成，不再播那一遍。
func TestWarpScriptContract(t *testing.T) {
	js := blogWarpJS()

	// ① 胶囊里的漫游/回首页是按钮而不是链接，委托拦不到，必须有一个可调用的出口。
	if !strings.Contains(js, "window.fnsWarp = function") {
		t.Error("缺少 window.fnsWarp 出口：胶囊的 JS 跳转将无法播放过渡")
	}

	// ② 站内链接靠委托 —— 图谱节点与目录树是后插入的，遍历时还不存在。
	if !strings.Contains(js, "document.addEventListener('click'") {
		t.Error("缺少点击委托：站内链接不会触发过渡")
	}

	// ③ 只拦普通左键。Ctrl/⌘/中键表示「在别处打开」。
	for _, guard := range []string{"ev.button !== 0", "ev.metaKey", "ev.ctrlKey"} {
		if !strings.Contains(js, guard) {
			t.Errorf("缺少修饰键/按键守卫：%s", guard)
		}
	}

	// ④ 减少动效时不建遮罩，导航类链接原地跳转。
	//
	// 注意这里守的是「导航」而不是「全部」：正文内链接即使减少动效也仍然新标签打开，
	// 因为那条规则（不覆盖读者正在读的页面）与动画偏好无关。
	//
	// Note the guard is about navigation, not everything: a body link still opens its own tab
	// even under reduced motion, because that rule — do not replace the page being read — is
	// separate from a preference about animation.
	if !strings.Contains(js, "if (!newTab && STILL) { location.href = url; return; }") {
		t.Error("减少动效时导航没有退化成普通跳转")
	}
	if !strings.Contains(js, "if (STILL) { return; }") {
		t.Error("减少动效时仍然创建遮罩")
	}

	// ④b 正文内链接在播完后新标签打开，被拦截才退回同标签。
	//
	// 失败形态（改之前）：正文里的站内链接走 location.href，读者点一条引用就丢掉了正在读的
	// 那篇文章，滚动位置与播放进度全部归零。
	//
	// The failure this forbids: a body link used to navigate in place, so a reader who followed
	// one reference lost the article they were reading, along with its scroll position.
	if !strings.Contains(js, "function isReadLink") {
		t.Error("缺少正文链接判定：正文里的站内链接仍会覆盖当前页")
	}
	if !strings.Contains(js, "a.closest('.post-body')") {
		t.Error("正文链接判定没有限定在 .post-body 内")
	}
	if !strings.Contains(js, "function openTab") {
		t.Error("缺少新标签出口：播完后无法在新标签打开")
	}
	// openTab 只在 window.open 抛错时算失败 —— 返回值不可信。本站实测：内嵌浏览器开了新标签
	// 却返回 null 且焦点不动，与真实 Chrome「null = 被拦截」无法区分。把 null 当失败会连源页
	// 一起导航，读者既得一个标签又丢了文章。站主的规则「不要覆盖当前页」从这里推出：
	// 读不到结果时按已打开处理。
	//
	// openTab counts only a thrown error as failure; the return value cannot be trusted. Measured
	// on this site: an embedded browser opened the tab and returned null with no focus change,
	// indistinguishable from Chrome's "null = blocked". Treating null as failure navigates the
	// source page too. The owner's rule — never replace the page — follows from that: an unreadable
	// result counts as opened.
	if !strings.Contains(js, "catch (e) { return false; }") {
		t.Error("openTab 没有把抛错与被拦截区分开：缺少唯一可信的失败信号")
	}
	if strings.Contains(js, "return null;") {
		t.Error("openTab 仍返回 null 让调用方判断：实测无法与成功区分，会把源页一起导航")
	}
	if !strings.Contains(js, "function openThen") {
		t.Error("缺少 openThen：截断的判定散落在三处调用点")
	}
	// 且不能把 'noopener' 写进特性串 —— 那样成功也返回 null。
	//
	// And 'noopener' must not go into the feature string: then success also returns null.
	if strings.Contains(js, "'_blank', 'noopener'") {
		t.Error("noopener 写进了 window.open 特性串：成功时也返回 null，拦截无法判断")
	}
	// 新标签路径必须收尾遮罩，否则读者回来时看到的是一张盖住的页面。
	//
	// The new-tab path must finish the overlay, or a returning reader finds the page still
	// covered.
	if !strings.Contains(js, "departing = false;\n          finish();") {
		t.Error("新标签路径没有 finish()：遮罩会留在原处，后续点击被吞")
	}

	// ── 以下四条对应站主三次退回的具体失败 ──────────────────────────────

	// ⑤ 入站不播遮罩（站主 2026-12-04 的决定：去掉入场，只留离场转场）。
	//
	// 抵达时留下的只有 .shell 的渐显：fns-arrived 由 <head> 里的脚本在第一个被绘制的帧之前
	// 加上，700 ms 后摘掉。晚于首帧再加，页面会先画出来一次、再闪回透明。
	//
	// No entry overlay (the owner's 2026-12-04 decision: no entry, keep the departure transition).
	// What remains on arrival is the .shell fade-in: fns-arrived is added from <head>, before the
	// first painted frame, and removed 700 ms later.
	if !strings.Contains(js, "document.documentElement.classList.add('fns-arrived');\n  window.setTimeout(function () {\n    document.documentElement.classList.remove('fns-arrived');\n  }, 700);") {
		t.Error("抵达渐显缺失：fns-arrived 没有在 <head> 里加上、700 ms 后摘掉")
	}
	// 失败形态（2026-12-05 修掉，站主原话「过一段时间在新界面重刷新」）：抵达页上仍留着入场轮询，
	// 导航开始 2.4 秒后调用 finish()，把 fns-arrived 重新加回去 —— 读者已经在看的整页淡出再淡入。
	//
	// The failure this forbids (fixed 2026-12-05): an arrival poll outlived the entry overlay and
	// called finish() 2.4 s after navigation start, re-adding fns-arrived — the whole page the reader
	// was already looking at faded out and back in.
	for _, leftover := range []string{"revealWhenReady", "function documentSettled", "function imagesSettled"} {
		if strings.Contains(js, leftover) {
			t.Errorf("入场轮询回来了（%s）：抵达页会在 2.4 秒后把抵达渐显重播一遍", leftover)
		}
	}
	// start() 有两个合法调用点：离场（depart）与首次进站（Entry 的首页首访）。
	// 多了说明有第三处偷偷播；少了说明首次进站那一段被删了。
	//
	// start() has exactly two legal call sites: departure (depart) and the first visit of the home
	// page (Entry). More means a third place plays it; fewer means the first-visit pass is gone.
	if n := strings.Count(js, "\n    start();\n"); n != 2 {
		t.Errorf("start() 应在 depart() 与首次进站各调用一次（共 2 次），实际 %d 次", n)
	}
	// 首次进站那一段必须按「真实进站」判定，而不是只看路径：
	// 从搜索点进文章、站内跳转都不该被 2.4 秒遮罩挡住。
	//
	// The first-visit block must key on a real entry, not just the path.
	for _, want := range []string{
		"nav.type === 'navigate' && !document.referrer",
		"location.pathname !== '/blog' && location.pathname !== '/blog/'",
		"fns:ink-entered",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("首次进站的判定缺少 %q（会把站内跳转或文章直达也挡上遮罩）", want)
		}
	}
	// 旧的「不要播放」标记已经没有读者，不得再写。
	//
	// The old "do not replay" marker has no reader left and must not be written any more.
	if strings.Contains(js, "sessionStorage.setItem(KEY_QUIET") {
		t.Error("仍在写「不要播放」标记：已经没有代码读它")
	}
	if strings.Contains(js, "if (arrived)") {
		t.Error("仍以 sessionStorage 标记作为创建遮罩的条件")
	}

	// ⑥ 每一次导航播完整的一遍，且不继承相位。
	//
	// 失败形态：相位写进 sessionStorage 并在目标页累加，值越滚越大；
	// 实测第二次跳转读到 phase=12997，从 (12997 % 2900) ≈ 1400ms 处开始，557ms 就结束 ——
	// 站主原话「动画一闪而过」。现在时钟属于本文档，从零开始。
	if !strings.Contains(js, "var startedAt = 0") {
		t.Error("缺少每文档的起始时刻：动画会继承上一页的相位")
	}
	if strings.Contains(js, "fns:ink-phase") {
		t.Error("仍有跨文档相位交接：多次导航后动画会从半途开始")
	}
	// 播完整的一遍才起跳。（断言看的是 watch() 里的真实条件：此前匹配的 "elapsedNow() >= PASS_MS"
	// 其实只出现在入场轮询里，靠它过关是巧合——那段轮询 2026-12-05 删掉了。）
	//
	// Leave only after one whole pass. The assertion names watch()'s real condition: the string it
	// used to match, "elapsedNow() >= PASS_MS", only ever occurred in the entry poll, so passing was
	// a coincidence — that poll was removed on 2026-12-05.
	if !strings.Contains(js, "var el = elapsedNow();") ||
		!strings.Contains(js, "if (el >= PASS_MS && (ready || el >= PASS_MS + GRACE_MS)) { leave(); return; }") {
		t.Error("起跳条件没有要求播完一整遍：笔会被从字母中间拽走")
	}
	// 且必须同时等到目标页落地（或播完后再给一小段宽限）。
	if !strings.Contains(js, "warmDestination(url).then(function () { ready = true; })") {
		t.Error("没有等目标页落地就起跳：下一页会在自己的遮罩里继续等")
	}
	if !strings.Contains(js, "GRACE_MS") {
		t.Error("缺少宽限期：慢封面会把「播完就进」变成「等封面加载完」")
	}
	// 出发时不能立刻导航 —— 那会把文档在笔画半途拆掉。
	if strings.Contains(js, "if (view) { setHint('LOADING'); }\n    location.href = url;") {
		t.Error("depart 仍立刻跳转：动画来不及播，只看到一闪")
	}

	// ⑦ 返回不是抵达：pageshow 的 persisted 分支直接显示，不重播。
	if !strings.Contains(js, "ev.persisted") {
		t.Error("pageshow 没有处理 bfcache 恢复：按返回会全白")
	}
	if !strings.Contains(js, "classList.remove('fns-warping', 'fns-arrived')") {
		t.Error("恢复时没有摘掉 fns-warping：返回得到一张白页")
	}
	// 返回后 departing 必须复位。
	//
	// 失败形态：离开时 departing=true 被 bfcache 原样带回；不复位时点击委托先
	// preventDefault，再进 depart() 会被 `if (departing) { return; }` 吞掉，
	// 页面上所有站内链接都「点了没反应」，刷新才恢复。
	// 只在 persisted 分支内找：文件开头的变量声明里也有 departing = false。
	persistedAt := strings.Index(js, "if (ev.persisted) {")
	if persistedAt < 0 {
		t.Error("找不到 pageshow 的 persisted 分支")
	} else {
		branch := js[persistedAt:]
		end := strings.Index(branch, "return;")
		if end < 0 {
			t.Error("persisted 分支没有 return")
		} else if !strings.Contains(branch[:end], "departing = false") {
			t.Error("bfcache 恢复分支没有复位 departing：返回后站内链接全部失效")
		}
	}

	// ⑧ 出发时要预热目标页，并且等图片，而不只是发起请求。
	//
	// 失败形态：栏目页十几张封面每张约 700ms，只等文档会让读者进了下一页还在看转圈。
	// （抵达页的「就绪判定」随入场遮罩一起删除了——没有遮罩可等，见 ⑤。）
	//
	// The departure warms the destination up and waits for its images, not just for the document:
	// a section page carries a dozen covers at roughly 700 ms each. (The arriving page's own
	// readiness check went away with the entry overlay — nothing left to wait for; see ⑤.)
	if !strings.Contains(js, "warmDestination") {
		t.Error("缺少目标页预热：出发时不会预取下一屏的封面")
	}
	// 预热必须等图片，而不是只发起请求。
	if !strings.Contains(js, "im.onload = one") {
		t.Error("预热只发起请求不等完成：后续页仍会读条")
	}

	// ⑧ 笔必须与字形重合：每笔一条子路径。
	//
	// 失败形态：示例把「s」与「B」各折成一条含两个子路径的 path，
	// getPointAtLength 会在子路径之间跳 —— 实测「B」的接缝处笔一步走了 127 单位，
	// 于是笔飘在字形外面。
	if n := strings.Count(js, "M 798,165"); n != 1 {
		t.Errorf("B 的主干路径应只出现一次，实际 %d", n)
	}
	if strings.Contains(js, "M 698,198 C 696,208 692,220 687,228 M 698,280") {
		t.Error("s 仍是单条含两个子路径的 path：笔会跳到下一段")
	}
	if strings.Contains(js, "M 798,165 C 794,180 782,235 778,295 C 776,306 768,308 762,300 M 788,178") {
		t.Error("B 仍是单条含两个子路径的 path：笔会跳到下一段")
	}

	// ⑨ 遮罩挂 html 下。挂 body 下会被出发时的 transform 钉在文档顶部。
	if !strings.Contains(js, "document.documentElement.appendChild(view.root)") {
		t.Error("遮罩没有挂到 html 下：页面的 transform 会把它钉在文档顶部")
	}
	if strings.Contains(js, "document.body.appendChild(view.root)") {
		t.Error("遮罩被挂到了 body 下：页面 transform 会捕获它")
	}

	// ⑩ 错误页不装遮罩。
	if !strings.Contains(js, "location.pathname.indexOf('/blog') !== 0") {
		t.Error("缺少非博客页守卫：404 前面会挡一层加载画面")
	}

	// ⑪ 过场只跨首页边界（站主 2026-12-05：「过场动画有点拖沓」，只在首页进出时生效）。
	//
	// 失败形态（改之前）：每一次站内导航都播完整一遍 2.4 秒——列表 → 文章、文章 → 列表、
	// 归档 → 文章，全部都要等一遍播完才起跳。站主读文章时最常做的就是这些移动。
	//
	// The failure this forbids: every in-site move played the whole 2.4-second pass — list→article,
	// article→list, archive→article — and the reader had to wait for it each time.
	if !strings.Contains(js, "function playsPass(fromPath, toPath) { return isHomePath(fromPath) !== isHomePath(toPath); }") {
		t.Error("缺少跨首页边界的判定：站内任意两页之间都会播一遍过场")
	}
	if !strings.Contains(js, "function isHomePath(p) { return p === '/blog' || p === '/blog/'; }") {
		t.Error("首页判定不全（应同时认 /blog 与 /blog/）：带斜杠的首页会被当成普通页面")
	}
	// 闸门必须放在 depart() 里，而不是点击处理里：胶囊的「回首页 / 漫游」按钮直接调 fnsWarp，
	// 只在点击处理里拦，那两个按钮就会继续播。
	//
	// The gate must sit in depart(), not in the click handler: the dock's 回首页/漫游 buttons call
	// fnsWarp directly and would keep playing the pass if the check lived only in the handler.
	gateAt := strings.Index(js, "if (!playsPass(location.pathname, toPath)) {")
	departAt := strings.Index(js, "function depart(url, newTab) {")
	startAt := strings.Index(js, "    departing = true;")
	if gateAt < 0 {
		t.Error("depart() 里没有跨首页边界的闸门：站内移动仍会播一遍过场")
	} else if departAt < 0 || departAt > gateAt || gateAt > startAt {
		t.Error("闸门位置不对：必须在 depart() 内、且早于 departing = true（否则遮罩已经建起来了）")
	}
	// 不播过场时必须立刻导航，而不是把点击吞掉。
	//
	// A move without the pass must navigate at once, not swallow the click.
	if !strings.Contains(js, "      if (newTab) { openThen(url); return; }\n      location.href = url;\n      return;") {
		t.Error("闸门后面没有立刻导航：不播过场时点击会变成「点了没反应」")
	}
	// 正文链接仍然新标签打开（与动画偏好、与过场范围都无关）。
	//
	// A body link still opens its own tab, regardless of the pass or of reduced motion.
	if !strings.Contains(js, "if (newTab) { openThen(url); return; }") {
		t.Error("闸门吞掉了正文链接的新标签规则：读者会丢掉正在读的文章")
	}
}

// TestInkScriptIsInHead 守一条站主直接报过的缺陷，理由在 2026-12-05 换了一次。
//
// 当先是遮罩必须由 <head> 里的脚本创建，否则页面先画出来、加载画面晚一拍才出现
// —— 站主的原话是「入站时没有加载动画」。
//
// 现在入站没有遮罩了，但脚本仍必须在 <head>：抵达渐显的 fns-arrived 要在第一个被绘制的帧之前
// 就挂在 <html> 上，晚一步页面就会先画出来、再闪回透明。
//
// 这条测试断言的是模板接线，而不是脚本内容：五个阅读模板的 head 里都要有 inkjs，
// 且没有任何一处仍在 body 末尾塞 WarpJS。
func TestInkScriptIsInHead(t *testing.T) {
	// Each of the five reading templates must inject {{inkjs}} from its own <head>.
	// 五个阅读模板各自都要在自己的 <head> 里注入 {{inkjs}}。
	cases := []struct {
		name string
		src  string
	}{
		{"home/list/archive (blogChromePartials)", blogChromePartials},
		{"post", blogPostTmpl.Tree.Root.String()},
		{"page", blogPageTmpl.Tree.Root.String()},
		{"shelf", blogShelfPage},
		{"reader", blogReaderPage},
	}
	for _, c := range cases {
		// Match on the action name, not the full "{{inkjs}}": html/template rewrites a Tree in
		// place when it is first executed, turning the action into "{{inkjs | ...escaper}}". A
		// full-string match therefore passes when this test runs alone and fails as soon as any
		// other test has rendered the template — which is exactly what happened.
		// 匹配动作名而不是完整的 "{{inkjs}}"：html/template 在首次执行时会就地改写 Tree，
		// 把动作变成 "{{inkjs | ...escaper}}"。所以整串匹配在单独跑时通过，
		// 一旦别的测试渲染过这个模板就失败 —— 之前正是这样。
		if !strings.Contains(c.src, "{{inkjs") {
			t.Errorf("%s 的 head 没有注入 inkjs：这一页的抵达渐显会晚于首帧（先画出来再闪回透明）", c.name)
		}
	}

	// The error page deliberately has none: a loading screen in front of a 404 is pure delay.
	// 错误页刻意没有：在 404 前面放加载画面是纯粹的拖延。
	if strings.Contains(blogErrorTmpl.Tree.Root.String(), "{{inkjs") {
		t.Error("错误页注入了 inkjs：404 前面会挡一层加载画面")
	}

	// And nothing may still inject WarpJS at the end of <body>, which is what made the overlay
	// arrive a beat after the page had already been painted.
	// 也不能再有任何模板在 body 末尾注入 WarpJS —— 那正是遮罩晚于页面绘制一步出现的原因。
	for _, tmpl := range []string{
		blogPostTmpl.Tree.Root.String(),
		blogPageTmpl.Tree.Root.String(),
		blogCardTmpl.Tree.Root.String(),
		blogListTmpl.Tree.Root.String(),
		blogErrorTmpl.Tree.Root.String(),
	} {
		if strings.Contains(tmpl, "{{.WarpJS}}") {
			t.Error("仍有模板在 body 里注入 WarpJS：遮罩会晚一步出现")
		}
	}
}

// TestWarpScriptIsRawStringSafe 守一条踩过四次的坑。
//
// blogWarpScript 是 Go 原始字符串（反引号定界）。正文里出现任何一个反引号 ——
// 包括注释里为了排版而写的 —— 都会提前结束这个字符串，
// 编译时报 unexpected name after top level declaration。
func TestWarpScriptIsRawStringSafe(t *testing.T) {
	js := blogWarpJS()
	if i := strings.IndexByte(js, '`'); i >= 0 {
		lo := i - 60
		if lo < 0 {
			lo = 0
		}
		hi := i + 60
		if hi > len(js) {
			hi = len(js)
		}
		t.Fatalf("脚本正文第 %d 字节出现反引号，Go 原始字符串会被提前截断：%q", i, js[lo:hi])
	}
}

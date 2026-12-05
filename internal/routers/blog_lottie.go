package routers

import (
	_ "embed"
	"net/http"

	"github.com/gin-gonic/gin"
)

// The three theme icons are real Lottie animations, not hand-drawn approximations of one.
//
// They come from useAnimations (MIT, attribution optional) as 32x32 artboards at 30fps, 40 frames
// — 1.33s each. The owner's instruction was to fetch the actual files rather than redraw something
// lighter in CSS, so these are the upstream bytes, unmodified.
//
// All three are drawn in pure black. That is what makes the theme-aware tinting honest: the
// stylesheet inverts them in dark mode instead of the Go side rewriting colour keyframes, so there
// is exactly one copy of each animation and the colour lives in CSS where the theme already lives.
//
// 三个主题图标是真的 Lottie 动画，不是用 CSS 手绘一个近似物。
//
// 来自 useAnimations（MIT，署名非必需），32x32 画板、30fps、40 帧 —— 每个 1.33 秒。
// 站主要求取真实文件而不是用 CSS 重画一个更轻的东西，所以这里是上游字节，未作改动。
//
// 三个都是纯黑描边。这正是配色得以诚实的原因：暗色模式下由样式表反相，
// 而不是让 Go 侧去改写颜色关键帧 —— 于是每个动画只有一份，颜色留在主题本来就在的 CSS 里。
var (
	//go:embed assets/lottie_light.min.js
	lottiePlayerJS []byte

	//go:embed assets/lottie-moon.json
	lottieMoonJSON []byte

	//go:embed assets/lottie-sun.json
	lottieSunJSON []byte

	//go:embed assets/lottie-smartphone.json
	lottieSmartphoneJSON []byte

	//go:embed assets/code.json
	lottieCodeJSON []byte
)

// lottieIcons maps the theme states and the mobile orb onto their artwork.
// lottieIcons 把主题状态与移动端收起球映射到各自的图。
var lottieIcons = map[string][]byte{
	"moon.json":       lottieMoonJSON,
	"sun.json":        lottieSunJSON,
	"smartphone.json": lottieSmartphoneJSON,
	"code.json":       lottieCodeJSON,
}

// serveLottiePlayer serves the lottie-web runtime.
//
// It is served rather than inlined into the page because it is 164 KB: as a separate file it is
// fetched once and then cached across every page and every visit, while inlining would put it in
// the HTML of every page that carries a theme button.
//
// serveLottiePlayer 提供 lottie-web 运行时。
//
// 用独立文件而不是内联进页面，因为它有 164 KB：独立文件只取一次，之后跨页面、跨访问都命中缓存；
// 内联则会出现在每一个带主题按钮的页面的 HTML 里。
func serveLottiePlayer(c *gin.Context) {
	c.Header("Content-Type", "application/javascript; charset=utf-8")
	c.Header("Cache-Control", "public, max-age=604800, immutable")
	c.Status(http.StatusOK)
	_, _ = c.Writer.Write(lottiePlayerJS)
}

// serveLottieIcon serves one animation's JSON.
//
// Name is validated against the map rather than against a path shape: the request never reaches the
// filesystem, so an unknown name is a 404 from a closed set instead of a path that has to be proven
// safe.
//
// serveLottieIcon 提供某个动画的 JSON。
//
// Name 是拿去查表的，而不是拿去校验路径形状：请求从不落到文件系统，
// 因此未知名字是从一个封闭集合里查不到的 404，而不是一条需要被证明安全的路径。
func serveLottieIcon(c *gin.Context) {
	body, ok := lottieIcons[c.Param("name")]
	if !ok {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Content-Type", "application/json; charset=utf-8")
	c.Header("Cache-Control", "public, max-age=604800, immutable")
	c.Status(http.StatusOK)
	_, _ = c.Writer.Write(body)
}

// blogThemeLottieJS wires the three animations to the theme button.
//
// It is injected by blogThemeScript only after a theme button is found, so a page without one — the
// article page hides the whole top bar — never downloads the 164 KB player. That is the reason this
// is a loader rather than a <script> tag in the head: six heads across four template files would
// each have to remember to include it, and the one that forgot would silently keep a static icon.
//
// The static SVG stays in the markup as the baseline. The animation only replaces it once the
// player has actually drawn a frame, so a page that never loads this file still shows the right
// symbol, and a reader on a slow link does not see the button go blank in the meantime.
//
// When the player is fetched is part of the same decision. It used to be requested as soon as the
// page was interactive, which put 49 KB (gzipped) and four requests in front of the fonts and the
// first image on every first visit — for two icons that were already on screen as static SVG. It
// is now requested after the load event, when the browser is idle; a press on either control
// fetches it at once, and a press made while it is still arriving is played when it gets there.
//
// blogThemeLottieJS 把三个动画接到主题按钮上。
//
// 它由 blogThemeScript 在找到主题按钮之后才注入，因此没有该按钮的页面——文章页把整条顶栏都藏了——
// 永远不会下载那 164 KB 播放器。这也正是它做成加载器而不是 head 里一条 <script> 的原因：
// 四个模板文件里的六个 head 每个都得记得引入它，而漏掉的那一个会安静地停在静态图标上。
//
// 静态 SVG 留在标记里作为基线。动画只在播放器真的画出一帧之后才取代它，
// 于是从不加载这个文件的页面仍然显示正确符号，而慢链路上的读者也不会看到按钮中途变空。
//
// 什么时候取播放器，是同一个决定的一部分。过去页面一可交互就请求，
// 于是每次首访都有 49 KB（gzip 后）加四个请求排在字体与首图前面——而那两个图标早以静态 SVG 显示在屏幕上了。
// 现在改为 load 事件之后、浏览器空闲时才请求；按下任一控件会立刻去取，
// 而播放器还在路上时按下的那一下，会在它到达时补播。
const blogThemeLottieJS = `
(function () {
  var still = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;

  // One player, two customers. The theme button and the mobile orb both need lottie-web, and the
  // file is 164 KB: loading it twice would be the obvious bug of two independent loaders racing to
  // append the same script tag.
  //
  // 一个播放器，两个使用者。主题按钮与移动端收起球都要 lottie-web，而那个文件有 164 KB：
  // 两个各自独立、抢着插入同一个 script 标签的加载器，是最显然的那种 bug。
  var state = 0;           // 0 未请求 / 1 正在加载 / 2 就绪 / 3 失败
  var queue = [];
  var asked = false;       // 下载已经开始：或是空闲时刻到了，或是读者提前碰了控件
  var backstop = 0;

  function flush(ok) {
    var list = queue;
    queue = [];
    for (var i = 0; i < list.length; i++) { list[i](ok); }
  }

  // fetchPlayer starts the download. Every path that can want the player comes through here, so
  // it runs once however many of them fire.
  //
  // fetchPlayer 开始下载。所有可能需要播放器的路径都经过这里，所以无论它们触发多少次，它只跑一次。
  function fetchPlayer() {
    if (asked) { return; }
    asked = true;
    window.clearTimeout(backstop);
    if (window.lottie) { state = 2; flush(true); return; }
    state = 1;
    var s = document.createElement('script');
    s.src = '/blog/lottie.js';
    s.defer = true;
    s.onload = function () {
      state = window.lottie ? 2 : 3;
      flush(state === 2);
    };
    s.onerror = function () { state = 3; flush(false); };
    document.head.appendChild(s);
  }

  function withPlayer(cb) {
    if (window.lottie) { cb(true); return; }
    if (state === 3) { cb(false); return; }
    queue.push(cb);
    // Nothing starts the download here. The page is still assembling when this is first called,
    // and a decorative runtime is not what a reader on a slow link should be waiting behind.
    //
    // 下载不在这里开始。这里第一次被调用时页面还在装配，
    // 而慢链路上的读者不该排在一个装饰性运行时的后面。
  }

  // ── when the player is fetched ──────────────────────────────────────
  //
  // Nothing on the page waits for this file: the theme button and the orb both show a static icon
  // until a frame has been drawn. So the download is not started while the page is still loading.
  // It starts once the load event has fired and the browser then has a moment to spare.
  //
  // A reader who reaches for either control before that starts it at once (see the pointer
  // listener below): their press matters more than a clean resource timeline. And a page whose
  // load event is held up by one slow resource is not left without its animations for good —
  // after fifteen seconds the player is fetched whatever the page is doing.
  //
  // 页面上没有任何东西在等这个文件：主题按钮与收起球在画出一帧之前都显示静态图标。
  // 所以页面还在加载时不开始下载，而是等到 load 事件触发、浏览器随后有空闲的那一刻。
  //
  // 读者在那之前就碰了这两个控件之一，则立刻开始（见下面的 pointer 监听）：
  // 他们那一下比一条干净的资源时间线更重要。而 load 事件被某个慢资源拖住的页面，
  // 也不会永远没有动画——十五秒后无论页面在做什么都开始取。
  function idleLoad() {
    var go = function () {
      if ('requestIdleCallback' in window) {
        window.requestIdleCallback(fetchPlayer, { timeout: 4000 });
      } else {
        window.setTimeout(fetchPlayer, 2000);
      }
    };
    if (document.readyState === 'complete') {
      go();
    } else {
      window.addEventListener('load', go, { once: true });
    }
    backstop = window.setTimeout(fetchPlayer, 15000);
  }

  // ── theme button ────────────────────────────────────────────────────
  function bootTheme() {
    var btn = document.getElementById('fns-theme');
    if (!btn || btn.getAttribute('data-lottie') === 'off') { return; }
    var els = btn.querySelectorAll('.tl');
    if (!els.length) { return; }

    var anims = {};
    var pressedAt = 0;      // a press that landed before there was anything to play it on

    // The theme script switches data-mode in its own click handler. Which of the two handlers runs
    // first is an accident of load order, so the icon is chosen a tick later, when both have run.
    //
    // 主题脚本在它自己的点击处理里切换 data-mode。两个处理谁先运行取决于加载顺序，
    // 所以推迟一拍再选图标，那时两者都已运行完。
    btn.addEventListener('click', function () {
      if (still) { return; }
      fetchPlayer();
      window.setTimeout(function () {
        var a = anims[btn.getAttribute('data-mode')];
        if (a) { a.goToAndPlay(0, true); } else { pressedAt = Date.now(); }
      }, 0);
    });

    withPlayer(function (ok) {
      if (!ok) { btn.setAttribute('data-lottie', 'off'); return; }
      var waiting = els.length;

      function done() {
        waiting--;
        if (waiting > 0) { return; }
        btn.classList.add('has-lottie');
        var cur = anims[btn.getAttribute('data-mode')];
        if (!cur) { return; }
        // Freeze on the first frame of the state the page loaded in: the animation answers a
        // press, it is not an idle loop. Unless a press is waiting for it — one made while the
        // player was still arriving plays as soon as there is something to play it on, so long as
        // it is still recent enough to feel like an answer.
        //
        // 停在页面载入时那个状态的第一帧：动画是回应一次按压的，不是待机循环。
        // 除非有一次按压正在等它——播放器还在路上时按下的那一下，一旦有东西可播就立刻播，
        // 只要它还近得像一次回应。
        if (!still && Date.now() - pressedAt < 900) { cur.goToAndPlay(0, true); }
        else { cur.goToAndStop(0, true); }
      }

      for (var i = 0; i < els.length; i++) {
        (function (el) {
          var path = el.getAttribute('data-src');
          var st = el.getAttribute('data-state');
          if (!path) { done(); return; }
          var a = lottie.loadAnimation({
            container: el,
            renderer: 'svg',
            loop: false,
            autoplay: false,
            path: path,
            rendererSettings: { progressiveLoad: true, hideOnTransparent: true }
          });
          a.addEventListener('DOMLoaded', done);
          a.addEventListener('data_failed', function () {
            btn.setAttribute('data-lottie', 'off');
            btn.classList.remove('has-lottie');
            done();
          });
          anims[st] = a;
        })(els[i]);
      }
    });
  }

  // ── mobile orb ──────────────────────────────────────────────────────
  //
  // The orb only exists on reading pages, and only in its collapsed form. It plays once when the
  // dock is about to open, then the dock opens — the animation is the announcement, not decoration.
  //
  // The static taiji stays inside the wrapper and is hidden only after a frame has actually been
  // drawn. A page whose player never loads keeps a working orb with the original symbol; the worse
  // outcome — an empty circle that still opens the dock — never happens.
  //
  // 收起球只存在于阅读页，且只有收起形态。它在胶囊即将展开时播一遍，然后展开——
  // 这段动画是「要开了」的告知，不是装饰。
  //
  // 静态太极留在包裹层里，只有在真的画出一帧之后才隐藏。
  // 播放器从未加载的页面仍然有一个能用、且显示原符号的球；
  // 更糟的那个结果——一个空白圆圈照样能展开——不会发生。
  function bootOrb() {
    var wraps = document.querySelectorAll('.taiji-lottie');
    if (!wraps.length) { return; }

    withPlayer(function (ok) {
      if (!ok) { return; }
      var anims = [];
      var waiting = wraps.length;

      function ready() {
        waiting--;
        if (waiting > 0) { return; }
        for (var i = 0; i < wraps.length; i++) {
          var btn = wraps[i].closest('.dock-orb');
          if (btn) { btn.classList.add('has-lottie'); }
        }
      }

      for (var i = 0; i < wraps.length; i++) {
        (function (el) {
          var a = lottie.loadAnimation({
            container: el,
            renderer: 'svg',
            loop: false,
            autoplay: false,
            path: '/blog/lottie/code.json',
            rendererSettings: { progressiveLoad: true, hideOnTransparent: true }
          });
          a.addEventListener('DOMLoaded', function () {
            a.goToAndStop(0, true);
            ready();
          });
          a.addEventListener('data_failed', ready);
          anims.push(a);
        })(wraps[i]);
      }

      // Called by the dock script when the dock is about to open.
      //
      // It starts the animation and returns immediately. The first version held the dock back until
      // the animation finished — 1.13 seconds of waiting before a menu opened, which the owner
      // correctly called sluggish. A one-second gesture in front of a control is not an announcement,
      // it is a delay. So the icon now reacts and the dock opens in the same moment; the animation
      // plays underneath while the capsule grows over it and the orb fades out.
      //
      // 由胶囊脚本在即将展开时调用。
      //
      // 它启动动画后立刻返回。第一版是等动画播完再开胶囊——为了打开一个菜单而等 1.13 秒，
      // 站主说得对，那叫拖沓。一个控件前面压着一秒的手势不是「告知」，是「延误」。
      // 现在图标立刻响应、胶囊同一瞬间打开，动画在底下继续播，
      // 而胶囊在它上面长出来、球随之淡出。
      window.fnsOrbPlay = function (done) {
        var a = anims[0];
        if (a && !still) {
          try { a.goToAndPlay(0, true); } catch (e) {}
        }
        done();
      };
    });
  }

  function init() {
    bootTheme();
    bootOrb();
    // Only a page that has something to animate pays for the player; queue is empty otherwise.
    // 只有确实有东西要动的页面才为播放器付出代价；否则队列是空的。
    if (queue.length) { idleLoad(); }

    // Reaching for either control is a better reason to fetch the player than any timer.
    // 碰到这两个控件之一，是比任何定时器都更好的取播放器的理由。
    document.addEventListener('pointerdown', function (e) {
      var t = e.target;
      if (t && t.closest && (t.closest('#fns-theme') || t.closest('.dock-orb'))) { fetchPlayer(); }
    }, true);
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
`

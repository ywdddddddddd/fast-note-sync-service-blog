package routers

// The card page's two scripts live here rather than inside the template so the markup stays
// readable: the dock wiring alone is a hundred lines of state machine, and inlining it pushed the
// page template past the point where the HTML could be scanned.
//
// 名片页的两个脚本放在这里而不是模板里，是为了让标记保持可读：
// 单是胶囊接线就有一百行状态机，内联它会把页面模板推到 HTML 无法扫读的长度。

// blogDockAwayJS is the scroll-away rule shared by both capsule variants.
//
// The row sits over the lines a phone reader is reading. On the way down it gets out of the way;
// on the way up, or near the top, it comes back. Pure state, no timer: the hidden state changes
// only through the three cases below, which is what keeps it from "popping back after a moment".
// Both callers append it, so the list/archive capsule and the card capsule cannot drift apart.
//
// blogDockAwayJS 是两种胶囊共用的一条滚动让位规则。
//
// 手机屏幕上这排键压着的正是读者在读的那几行。往下读时它退场，往上带或靠近顶部时回来。
// 纯状态、没有定时器：隐藏态只由下面三种情况之一改变，这才使它不会「过一会儿自己弹回来」。
// 两种胶囊都附加它，列表页/归档页与名片页因此不会各走一套。
const blogDockAwayJS = `
  (function () {
    var lastY = window.scrollY || window.pageYOffset || 0;
    var away = false;
    function hide(on) {
      if (on === away) { return; }
      away = on;
      // 隐藏态写在 body 上，而不是胶囊自己身上。
      // 理由：胶囊只是那条栏里的一个盒子，而「读者正在往下读」是一个页面级事实——
      // 进度环、图谱钮、问答钮吃的是同一个事实，挂在 body 上才能让它们读到同一份状态。
      //
      // The hidden state lives on body rather than on the capsule: the capsule is one box in the
      // row, while "the reader is scrolling down" is a page-level fact that the progress ring and
      // the two corner buttons also act on.
      document.body.classList.toggle('dock-hidden', on);
      // Every floating control in the bottom corner(s) goes with the row. The graph and question
      // keys sit over the same lines; one leaving while the other stays reads as a stuck control.
      // The progress ring is driven by the same signal — see blogReadProgJS.
      //
      // 底部角落里的每个浮钮都跟着这一排走。图谱与问答压在同样的那几行上，
      // 一个退场另一个留着，读起来像一个卡住的控件。进度环吃同一个信号，见 blogReadProgJS。
      var floats = document.querySelectorAll('.ask-fab, .graph-fab');
      for (var i = 0; i < floats.length; i++) { floats[i].classList.toggle('is-away', on); }
      // A wake-up gesture, not a state swap: the row rises back with a short overshoot, and the
      // transition is retriggered by removing and re-adding the class on the next frame. Without
      // that, a return within the same transition window shows nothing and reads as "it just
      // appeared" — which is the one thing the reader needs to notice.
      //
      // 唤醒要有一个「手势感」，而不是状态切换：让位/回来的过渡在回来这一侧带一点过冲，
      // 并且靠下一帧移除再重加类来重新触发动画。不这样做的话，短时间内反复让位/回来
      // 会看不出任何变化，读起来像「凭空出现」——而读者最需要注意到的正是这一次出现。
      if (!on) {
        dock.classList.remove('is-waking');
        void dock.offsetWidth;
        dock.classList.add('is-waking');
        window.setTimeout(function () { dock.classList.remove('is-waking'); }, 620);
      }
      try { document.dispatchEvent(new CustomEvent('fns:dock-away', { detail: { away: on } })); } catch (e) {}
    }
    var ticking = false;
    function onScroll() {
      // rAF 节流：滚动事件每帧可能来好几次，而这里要读三个值（scrollY、innerHeight、
      // scrollHeight）。不节流的话，这些读取会把一次滚动拆成多次强制布局。
      //
      // rAF-throttled: a scroll burst can fire several times per frame, and this reads three values
      // (scrollY, innerHeight, scrollHeight). Unthrottled, those reads force layout more than once
      // per frame for a decision that only changes at most once.
      if (ticking) { return; }
      ticking = true;
      window.requestAnimationFrame(function () {
        ticking = false;
        // iOS 的橡皮筋会把 scrollY 拉成负数：按 0 处理，否则顶部附近会被当成「在上滚」。
        // iOS rubber-banding makes scrollY negative; clamp it or the top of the page reads as
        // "scrolling up".
        var y = Math.max(0, window.scrollY || window.pageYOffset || 0);
        var vh = window.innerHeight || 0;
        var doc = document.documentElement;
        var room = (doc.scrollHeight || 0) - y - vh;
        var narrow = !window.matchMedia || window.matchMedia('(max-width:860px)').matches;
        var drawer = document.body.classList.contains('drawer-nav') ||
                     document.body.classList.contains('drawer-toc');
        if (drawer || dock.classList.contains('is-open')) {
          hide(false);              // 抽屉打开：一定出现
        } else if (!narrow) {
          // 桌面：胶囊本身不显示，但两个角落浮钮吃同一个信号，阈值保持原样。
          // Desktop: the capsule is hidden by CSS, but the two corner buttons follow the same
          // signal, so their thresholds stay as they were.
          if (y < 80) { hide(false); }
          else if (y > lastY + 6 && y > 160) { hide(true); }
          else if (y < lastY - 6) { hide(false); }
        } else if (y < 120) {
          hide(false);              // 还在首屏：一定出现
        } else if (room < 80) {
          hide(false);              // 到底了：正文已经读完，该把入口还给他
        } else if (y > lastY + 12) {
          hide(true);               // 明确在下滚
        } else if (y < lastY - 8) {
          hide(false);              // 向上轻滑
        }
        lastY = y;
      });
    }
    // passive 是硬要求：这个监听从不阻止默认行为，但浏览器不知道；
    // 非 passive 的滚动监听会让移动端滚动卡顿（Chrome 会警告 non-passive listener）。
    window.addEventListener('scroll', onScroll, { passive: true });
    document.addEventListener('fns:panel-open', onScroll);

    // 打开的那一刻必须回来。只靠 scroll 事件不够：胶囊在收起态是 pointer-events:none，
    // 读者碰不到它；而一旦它被打开（键盘、脚本、或以别的方式），再等一次滚动才显示
    // 会留下「点了却什么都没发生」的一段空窗。
    // 用 MutationObserver 盯 is-open 而不是在 setOpen 里回调：四个模板各有一份打开逻辑
    // （列表/归档、名片页、文章页、页面笔记），逐个改等于给同一条规则留四个漏点。
    //
    // Coming back on open cannot wait for a scroll event: the collapsed capsule is
    // pointer-events:none, and whatever opens it (keyboard, script) must see it appear at once.
    // Watching the class rather than hooking setOpen covers all four templates at once.
    try {
      new MutationObserver(function () {
        if (dock.classList.contains('is-open')) { hide(false); }
      }).observe(dock, { attributes: true, attributeFilter: ['class'] });
    } catch (e) {}

    // 藏起来之后怎么再拿到它：在屏幕底部那一条上碰一下。
    // 上下滚都能叫回，但读者在文章深处往往既不想滚、也不想找——一条贴着屏幕底边的
    // 窄带（含胶囊自己原来的位置）是最省事的召回动作，而且它不影响正文的点击：
    // 只认「这一下从底部 96px 内开始、且没落在任何链接/按钮/浮钮上」的触摸。
    //
    // Getting the row back once it is away: touch the strip along the bottom edge. A reader deep
    // in an article often does not want to scroll or hunt; a narrow band along the bottom
    // (including where the capsule itself used to sit) is the cheapest recall, and it does not
    // steal body clicks: it only counts a touch that starts within 96px of the bottom edge and
    // lands on no link, button or floating control.
    document.addEventListener('pointerdown', function (ev) {
      if (!away) { return; }
      if (ev.clientY < window.innerHeight - 96) { return; }
      var t = ev.target;
      if (t && t.closest && t.closest('a,button,.ask-fab,.graph-fab,.read-prog')) { return; }
      hide(false);
    }, { passive: true });
  })();
`

// blogReadProgJS is the reading-progress ring (and the desktop back-to-top button).
//
// Two controls, one signal. Both live in the bottom-right column; both fade out on the way down
// and rise back on the way up, driven by the same `fns:dock-away` event the capsule dispatches, so
// they can never disagree with the row about whether the reader is reading or browsing. They are
// separate elements because the desktop one is a labelled button in the top bar's reach while the
// mobile one is a thumb-reachable circle above the capsule.
//
// On mobile the ring is CENTRED, 48px, semi-transparent and animated (the owner's 2026-12-05
// request): centred so it does not cover the end of a line, above the capsule so the two never
// touch, and hidden-then-woken on scroll so it is not a permanent dot in the reader's field.
//
// blogReadProgJS 是阅读进度环（以及桌面端的回顶按钮）。
//
// 两个控件，一个信号。它们都在右下那一列；都随下滚淡出、上滚升回，吃的是胶囊派发的同一个
// `fns:dock-away` 事件，因此不可能和胶囊对「读者是在读还是在逛」产生分歧。
// 做成两个元素，是因为桌面那个要能被顶栏一带够到，移动端那个要是拇指够得到的圆钮。
//
// 移动端按站主 2026-12-05 的要求：居中、48px、半透明、带动效——居中是为了不挡住一行的行尾，
// 排在胶囊上方是为了两者永不接触，隐藏-唤醒是为了它不成为视野里一颗常驻的点。
const blogReadProgJS = `
  (function () {
    var prog = document.getElementById('fns-prog');
    var top = document.getElementById('fns-top');
    if (!prog && !top) { return; }

    var away = false;
    var span = 1;

    // The dash array has to be set before any progress can be drawn: the ring's circumference is
    // what strokeDashoffset is measured against. The template only ships the two circles, so this
    // script owns the setup — leaving it to the template is how the ring silently stayed at
    // opacity 0 in the first version of this file.
    //
    // 画进度之前必须先设好 dash 数组：strokeDashoffset 是相对周长算的。模板只给两个圆，
    // 初始化由这份脚本负责——把它留给模板，正是这个文件第一版里进度环一直停在 opacity 0 的原因。
    if (prog) {
      var circle = prog.querySelector('.rp-bar');
      if (circle) {
        var R = parseFloat(circle.getAttribute('r')) || 18;
        var C = 2 * Math.PI * R;
        circle.style.strokeDasharray = C.toFixed(2);
        circle.style.strokeDashoffset = C.toFixed(2);
      }
    }

    function ring(y) {
      // The ring only appears once the reader has committed to reading; showing it on the first
      // screenful puts a control over the title for no reason.
      // 环形只在读者真的读进去了之后出现；在第一屏就挂上去，等于无缘无故压着标题。
      var on = y > 240 && span > 0;
      prog.classList.toggle('is-on', on);
      if (!on && !away) { prog.classList.remove('is-woken'); }
      if (top) { top.classList.toggle('is-on', y > 600 && span > 0); }
    }

    function paint(y) {
      if (!prog) { return; }
      var bar = prog.querySelector('.rp-bar');
      if (!bar) { return; }
      var p = Math.min(1, Math.max(0, y / Math.max(1, span)));
      var C = parseFloat(bar.style.strokeDasharray || '0');
      if (C > 0) { bar.style.strokeDashoffset = (C * (1 - p)).toFixed(2); }
    }

    function measure() {
      span = document.documentElement.scrollHeight - window.innerHeight;
    }

    function onScroll() {
      // 与胶囊同一条夹紧：iOS 橡皮筋会把 scrollY 拉成负数。
      // Same clamp as the capsule: iOS rubber-banding makes scrollY negative.
      var y = Math.max(0, window.scrollY || document.documentElement.scrollTop || 0);
      ring(y);
      paint(y);
    }

    // The capsule owns the away decision (direction, thresholds, drawer state). The ring and the
    // back-to-top button just follow it, so there is exactly one place that decides.
    //
    // 让位由胶囊决定（方向、阈值、抽屉状态）。环与回顶按钮只跟随它，于是「谁来判定」只有一处。
    document.addEventListener('fns:dock-away', function (ev) {
      away = !!(ev && ev.detail && ev.detail.away);
      if (!prog) { return; }
      prog.classList.toggle('is-away', away);
      // Wake-up: the same overshoot-and-settle the capsule gets, so the two movements read as one
      // gesture rather than two controls independently deciding to reappear.
      //
      // 唤醒：与胶囊同一套过冲-回落，两次动作读起来是一个手势，而不是两个控件各自决定重新出现。
      if (!away && prog.classList.contains('is-on')) {
        prog.classList.remove('is-woken');
        void prog.offsetWidth;
        prog.classList.add('is-woken');
        window.setTimeout(function () { prog.classList.remove('is-woken'); }, 620);
      }
    });

    window.addEventListener('scroll', onScroll, { passive: true });
    window.addEventListener('resize', function () { measure(); onScroll(); }, { passive: true });
    measure();
    onScroll();

    function toTop() {
      var reduce = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
      window.scrollTo({ top: 0, behavior: reduce ? 'auto' : 'smooth' });
    }
    if (prog) { prog.addEventListener('click', toTop); }
    if (top) { top.addEventListener('click', toTop); }

    // The scroll timeline: the capsule's logic runs on scroll, but it may not be on this page
    // (the article page has one; a page note does too; the 404 does not). When there is no
    // capsule, this file still has to keep the controls honest about direction, so it repeats the
    // same three rules. hasDock decides which of the two owns the state.
    //
    // 滚动时间线：胶囊的逻辑跑在 scroll 上，但它不一定在这一页（文章页与页面笔记有，
    // 404 没有）。没有胶囊时，本文件仍要让两个控件按方向正确出现，于是复述同样三条规则。
    // hasDock 决定由谁拥有状态。
    var hasDock = !!document.getElementById('fns-dock');
    if (!hasDock) {
      var lastY = window.scrollY || 0;
      window.addEventListener('scroll', function () {
        var y = Math.max(0, window.scrollY || 0);
        var on;
        if (y < 80) { on = false; }
        else if (y > lastY + 6 && y > 160) { on = true; }
        else if (y < lastY - 6) { on = false; }
        else { on = away; }
        lastY = y;
        if (on !== away) {
          away = on;
          if (prog) {
            prog.classList.toggle('is-away', on);
            if (!on && prog.classList.contains('is-on')) {
              prog.classList.remove('is-woken');
              void prog.offsetWidth;
              prog.classList.add('is-woken');
              window.setTimeout(function () { prog.classList.remove('is-woken'); }, 620);
            }
          }
        }
      }, { passive: true });
    }
  })();
`

// blogNavDockJS is the capsule used on the list and archive pages.
//
// Those pages have no sheets to open — the folder tree, the recommendations and the heat map all
// live on the card page — so their keys are plain links back to the places those things actually
// are. It is honest about it: the labels say where they go, and there is no key that pretends to
// open something on a page that does not contain it.
//
// blogNavDockJS 是列表页与归档页使用的胶囊。
//
// 这两页没有可打开的面板——目录树、推荐、热力图都在名片页——因此它们的键是普通链接，
// 指回那些东西真正所在的地方。这一点是诚实的：标签写着它们去哪，
// 也没有任何一个键假装在这一页上打开一个它并不包含的东西。
func blogNavDockJS() string {
	return `(function () {
  var dock = document.getElementById('fns-dock');
  if (!dock) { return; }
  var orb = document.getElementById('fns-orb');
  function setOpen(on) {
    dock.classList.toggle('is-open', on);
    if (orb) { orb.setAttribute('aria-expanded', on ? 'true' : 'false'); }
  }
  if (orb) {
    orb.addEventListener('click', function (ev) {
      ev.stopPropagation();
      var opening = !dock.classList.contains('is-open');
      // Expanding announces itself first: the orb plays once, then the dock opens. The animation is
      // the announcement, not decoration.
      //
      // A second press while it plays is dropped rather than queued. Two presses must not leave the
      // dock in a state the reader did not ask for, and they must not stack two callbacks onto one
      // animation.
      //
      // 展开先自我通报：球播一遍，然后胶囊打开。这段动画是告知，不是装饰。
      //
      // 播放期间的第二次按压直接丢弃，而不是排队。两次按压不该把胶囊留在一个读者没要求的状态里，
      // 也不该在同一个动画上叠两个回调。
      if (opening && window.fnsOrbPlay) {
        if (orb.getAttribute('data-playing') === '1') { return; }
        orb.setAttribute('data-playing', '1');
        window.fnsOrbPlay(function () {
          orb.removeAttribute('data-playing');
          setOpen(true);
        });
        return;
      }
      setOpen(!dock.classList.contains('is-open'));
    });
  }
  document.addEventListener('click', function (ev) {
    if (dock.classList.contains('is-open') && !dock.contains(ev.target)) { setOpen(false); }
  });
  Array.prototype.forEach.call(dock.querySelectorAll('a.dock-b'), function (a) {
    a.addEventListener('click', function () { setOpen(false); });
  });

  var toastTimer = 0;
  function toast(msg) {
    var el = document.getElementById('fns-dock-toast');
    if (!el) {
      el = document.createElement('div');
      el.id = 'fns-dock-toast';
      el.className = 'dock-toast';
      el.setAttribute('role', 'status');
      document.body.appendChild(el);
    }
    el.textContent = msg;
    el.classList.add('is-on');
    if (toastTimer) { clearTimeout(toastTimer); }
    toastTimer = setTimeout(function () { el.classList.remove('is-on'); }, 2800);
  }
  var ask = document.getElementById('dock-ask');
  if (ask && ask.hasAttribute('data-ask-off')) {
    ask.addEventListener('click', function () {
      toast(ask.getAttribute('title') || '问答未启用');
    });
  }

  // Cover spinners: hidden as soon as each image resolves. An error counts as resolved too — a
  // broken cover should stop spinning, not advertise itself forever.
  //
  // 封面指示器：每张图一解析就隐藏。加载失败也算作已解析——坏掉的封面应该停止转动，
  // 而不是永远宣称自己在加载。
  Array.prototype.forEach.call(document.querySelectorAll('.post-card'), function (card) {
    var img = card.querySelector('img.cover, video.cover');
    if (!img) { return; }
    var done = function () { card.classList.add('is-cover-ready'); };
    if (img.tagName === 'IMG') {
      if (img.complete && img.naturalWidth > 0) { done(); return; }
      img.addEventListener('load', done);
      img.addEventListener('error', done);
    } else {
      img.addEventListener('loadeddata', done);
      img.addEventListener('error', done);
    }
  });
` + blogDockAwayJS + `})();`
}

// blogDockJS wires the three-key capsule on the card page.
//
// The capsule keeps only the keys this page can actually act on:
//
//  1. 目录 opens the site navigation as a bottom sheet, because this page has no rail to borrow.
//  2. 漫游 navigates to /blog/walk — there are no cards here to pick from.
//  3. 问道 opens the knowledge-base panel when AI is enabled.
//
// 推荐 and 活跃度 are deliberately absent: the recommendation block belongs to the list rail, and
// the heat map is already a card on this page. A key that opens a sheet with the same content, or
// scrolls to a block the reader can see, is a second control for one thing.
//
// blogDockJS 接线名片页的三键胶囊。
//
// 只保留这一页真能行动的键：
//
//  1. 目录 以底部面板打开全站导航——这一页没有右栏可借。
//  2. 漫游 跳到 /blog/walk——这里没有卡片可挑。
//  3. 问道 在 AI 启用时打开知识库面板。
//
// 有意去掉 推荐 与 活跃度：推荐本属于列表页右栏，热力图本来就是这一页的一张卡。
// 一个打开同样内容的面板、或滚动到读者已经看得见的一块，等于给同一件事配了第二个控件。
func blogDockJS() string {
	return `(function () {
  var dock = document.getElementById('fns-dock');
  if (!dock) { return; }
  var scrim = document.getElementById('fns-scrim');
  var SLIDE = 300;
  var open = null;
  var sheetIds = { nav: 'dock-nav' };

  function hum(ms) { if (navigator.vibrate) { try { navigator.vibrate(ms); } catch (e) {} } }
  function slide(i) { dock.style.setProperty('--slot', i); }

  // One transient line above the capsule. It exists because the capsule has a fixed shape but not
  // every key can always act, and "nothing happened" is the worst possible answer.
  // 胶囊上方的一行临时提示。它存在的原因是：胶囊形状固定，但并非每个键随时都能行动，
  // 而「什么都没发生」是最糟的答复。
  var toastTimer = 0;
  function toast(msg) {
    var el = document.getElementById('fns-dock-toast');
    if (!el) {
      el = document.createElement('div');
      el.id = 'fns-dock-toast';
      el.className = 'dock-toast';
      el.setAttribute('role', 'status');
      document.body.appendChild(el);
    }
    el.textContent = msg;
    el.classList.add('is-on');
    if (toastTimer) { clearTimeout(toastTimer); }
    toastTimer = setTimeout(function () { el.classList.remove('is-on'); }, 2800);
  }

  function close() {
    document.body.classList.remove('drawer-nav');
    if (scrim) { scrim.hidden = true; }
    for (var k in sheetIds) {
      if (Object.prototype.hasOwnProperty.call(sheetIds, k)) {
        var b = document.getElementById(sheetIds[k]);
        if (b) { b.setAttribute('aria-expanded', 'false'); }
      }
    }
    open = null;
  }

  function openSheet(name) {
    if (open === name) { close(); return; }
    var was = open;
    close();
    var go = function () {
      document.body.classList.add('drawer-' + name);
      if (scrim) { scrim.hidden = false; }
      var b = document.getElementById(sheetIds[name]);
      if (b) { b.setAttribute('aria-expanded', 'true'); }
      open = name;
      try { document.dispatchEvent(new CustomEvent('fns:panel-open', { detail: { who: 'drawer' } })); } catch (e) {}
    };
    // 换面板时先收再开，两条抽屉同时平移会让人分不清哪条是刚打开的。
    if (was) { setTimeout(go, SLIDE); } else { go(); }
  }

  function bind(id, slot, action) {
    var b = document.getElementById(id);
    if (!b) { return; }
    b.addEventListener('click', function (e) {
      slide(slot);
      hum(10);
      if (action) { action(e); }
    });
  }

  bind('dock-nav', 0, function () { openSheet('nav'); });
  bind('dock-walk', 1, function () { location.href = '/blog/walk'; });

  // 问道：只有 AI 真的启用时才有挂载点与脚本。
  // 未启用时按钮仍然存在（胶囊形状固定），但点它必须给出解释——
  // 一个按下毫无反应的键，读者只会以为站点坏了。
  //
  // 问道 only works when AI is enabled: only then are the mount point and the script rendered.
  // The key stays (the capsule has a fixed shape), but pressing it has to explain itself —
  // a key that does nothing reads as a broken site.
  var ask = document.getElementById('dock-ask');
  if (ask && ask.hasAttribute('data-ask-off')) {
    ask.addEventListener('click', function () {
      toast(ask.getAttribute('title') || '问答未启用');
    });
  } else {
    bind('dock-ask', 4, null);
  }

  // Collapsed capsule: one round key until the reader asks for the row.
  //
  // It starts collapsed on every load and collapses again as soon as a click lands outside it. Both
  // rules come from the same observation: a five-key bar parked over the bottom of a phone screen
  // is a permanent obstruction for the moments when none of the five is wanted.
  //
  // 收起的胶囊：在读者要那一排之前，它只是一个圆键。
  //
  // 每次载入都从收起态开始，并且任何落在它外面的点击都会让它重新收起。两条规则出自同一个观察：
  // 一条常驻在手机屏幕底部的五键栏，在五个键都用不上的时候就是一种长期遮挡。
  var orb = document.getElementById('fns-orb');
  var collapsible = dock.classList.contains('dock-collapsible');
  function setDockOpen(on) {
    dock.classList.toggle('is-open', on);
    if (orb) { orb.setAttribute('aria-expanded', on ? 'true' : 'false'); }
  }
  if (collapsible && orb) {
    orb.addEventListener('click', function (ev) {
      ev.stopPropagation();
      var opening = !dock.classList.contains('is-open');
      // Expanding announces itself first: the orb plays once, then the dock opens. The animation is
      // the announcement, not decoration.
      //
      // A second press while it plays is dropped rather than queued: two presses must not stack two
      // callbacks onto one animation, nor leave the dock in a state nobody asked for.
      //
      // 展开先自我通报：球播一遍，然后胶囊打开。这段动画是告知，不是装饰。
      //
      // 播放期间的第二次按压直接丢弃，而不是排队：两次按压不该在同一个动画上叠两个回调，
      // 也不该把胶囊留在一个没人要求的状态里。
      if (opening && window.fnsOrbPlay) {
        if (orb.getAttribute('data-playing') === '1') { return; }
        orb.setAttribute('data-playing', '1');
        window.fnsOrbPlay(function () {
          orb.removeAttribute('data-playing');
          setDockOpen(true);
        });
        return;
      }
      setDockOpen(!dock.classList.contains('is-open'));
    });
    document.addEventListener('click', function (ev) {
      if (!dock.classList.contains('is-open')) { return; }
      if (dock.contains(ev.target)) { return; }
      setDockOpen(false);
    });
    // Any key that opens a sheet closes the capsule behind it: leaving the row open under an open
    // sheet means the reader has to dismiss two things to get back to the page.
    //
    // 任何打开面板的键都在身后把胶囊收起：在面板打开时还让这一排留在原地，
    // 意味着读者要关两次才能回到页面。
    Array.prototype.forEach.call(dock.querySelectorAll('.dock-b'), function (b) {
      b.addEventListener('click', function () {
        if (b.hasAttribute('data-ask-off') || b.hasAttribute('data-ask-open')) { return; }
        setDockOpen(false);
      });
    });
  }

  if (scrim) { scrim.addEventListener('click', close); }
  document.addEventListener('keydown', function (e) { if (e.key === 'Escape') { close(); } });
  document.addEventListener('fns:panel-open', function (ev) {
    var who = ev && ev.detail ? ev.detail.who : '';
    if (who !== 'drawer' && open) { close(); }
  });
  var sheet = document.querySelectorAll('.card-sheet a');
  Array.prototype.forEach.call(sheet, function (a) {
    a.addEventListener('click', function () { close(); });
  });
` + blogDockAwayJS + `})();`
}

// blogTintJS paints each card's hover tint from its own cover.
//
// The reference site extracts a dominant colour at build time and injects two CSS variables. This
// site has no build step, so the extraction happens in the browser: one 1×1 canvas draw per cover,
// on the frame after the image decodes. A 1×1 draw is the cheapest possible sampler — the browser
// does the averaging for us, and we never hold the full bitmap.
//
// If the image fails, is a video, or the canvas is tainted, the card simply keeps the neutral tint
// the stylesheet already provides. That is why nothing here throws: a card without its own colour
// is a normal card, not a broken one.
//
// blogTintJS 从每张卡片自己的封面取色，画它的悬停色调。
//
// 参照站在构建期抽主色并注入两个 CSS 变量。本站没有构建步骤，所以抽取发生在浏览器里：
// 每张封面在解码后的那一帧画一次 1×1 canvas。1×1 是最便宜的取样方式——求平均由浏览器完成，
// 我们从不持有完整位图。
//
// 图片失败、是视频、或 canvas 被污染时，卡片就保留样式表已经给出的中性色。
// 这也是这里什么都不抛错的原因：一张没有自己颜色的卡片是一张正常卡片，不是一张坏卡片。
func blogTintJS() string {
	return `(function () {
  var cards = document.querySelectorAll('.post-card');
  if (!cards.length) { return; }
  var canvas = document.createElement('canvas');
  canvas.width = 1; canvas.height = 1;
  var ctx = canvas.getContext && canvas.getContext('2d', { willReadFrequently: true });
  if (!ctx) { return; }

  function tint(img) {
    if (!img.complete || !img.naturalWidth) { return; }
    if ((img.currentSrc || img.src || '').indexOf('data:') === 0) { return; }
    try {
      ctx.clearRect(0, 0, 1, 1);
      ctx.drawImage(img, 0, 0, 1, 1);
      var d = ctx.getImageData(0, 0, 1, 1).data;
      if (!d || d[3] < 8) { return; }
      var card = img.closest('.post-card');
      if (!card) { return; }
      card.style.setProperty('--tint-r', d[0]);
      card.style.setProperty('--tint-g', d[1]);
      card.style.setProperty('--tint-b', d[2]);
      card.classList.add('has-tint');
    } catch (e) { /* 污染或跨域：保留中性色 */ }
  }

  function watch(card) {
    var img = card.querySelector('img.cover');
    if (!img) { return; }
    if (img.complete) { tint(img); return; }
    img.addEventListener('load', function () { tint(img); }, { once: true });
  }

  if ('IntersectionObserver' in window) {
    var io = new IntersectionObserver(function (entries) {
      entries.forEach(function (en) {
        if (!en.isIntersecting) { return; }
        io.unobserve(en.target);
        watch(en.target);
      });
    }, { rootMargin: '200px' });
    Array.prototype.forEach.call(cards, function (c) { io.observe(c); });
  } else {
    Array.prototype.forEach.call(cards, watch);
  }
})();`
}

// blogMailPillJS drives the 邮箱 pill on the card page.
//
// Why the pill is not a mailto: link any more. A reader wrote in: clicking 邮箱 launched Outlook,
// an app they had not used in months and whose linked Gmail still needed re-verification. They
// tried to finish the verification, the 继续 button in the browser would not respond, the browser
// froze, and they closed the site and Outlook and left. The address itself was what they wanted —
// they would have written the mail in Gmail in a tab they already had open.
//
// So the pill now does two things, neither of which launches anything: hover reveals the address,
// click copies it. A reader who does want a mail client has the address on screen and can hand it
// to whatever they prefer; a reader who lives in a browser tab is done in one click.
//
// The hover half is desktop-only by nature (a phone has no hover), which is why the click half is
// the primary action and not a secondary one: on touch, the tap is the whole interaction.
//
// blogMailPillJS 驱动名片页的「邮箱」药丸。
//
// 为什么这枚药丸不再是一个 mailto: 链接。有读者写信反馈：点「邮箱」拉起的是 Outlook——
// 一个几个月没用、里面绑定的 Gmail 仍需重新验证的应用。他试着完成验证，浏览器里的「继续」
// 按钮没有反应，浏览器卡死，于是他关掉网站和 Outlook 走了。他真正想要的是地址本身——
// 他会用已经开着的 Gmail 标签页写那封信。
//
// 因此这枚药丸现在做两件事，都不启动任何程序：悬停显示地址，点击复制。想用邮件客户端的读者
// 地址就在屏幕上，交给任何客户端都可以；在浏览器里写邮件的读者一次点击就结束了。
//
// 悬停这一半天然只属于桌面（手机没有悬停），所以点击才是主操作而不是补充：在触摸设备上，
// 那一次点按就是全部交互。
func blogMailPillJS() string {
	return `(function () {
  var pills = document.querySelectorAll('[data-copy-pill]');
  if (!pills.length) { return; }

  var toastEl = null, toastTimer = 0;
  function toast(msg) {
    if (!toastEl) {
      toastEl = document.createElement('div');
      toastEl.className = 'pill-toast';
      toastEl.setAttribute('role', 'status');
      document.body.appendChild(toastEl);
    }
    toastEl.textContent = msg;
    toastEl.classList.add('is-on');
    if (toastTimer) { clearTimeout(toastTimer); }
    toastTimer = setTimeout(function () { toastEl.classList.remove('is-on'); }, 1900);
  }

  // copyText never throws: the async clipboard API is unavailable outside a secure context and
  // refuses without a user gesture, so the textarea route is not a legacy fallback — it is the
  // path that works on the plain-http case other people's servers still run.
  //
  // copyText 从不抛错：异步剪贴板 API 在非安全上下文里不存在、在没有用户手势时会拒绝，
  // 所以 textarea 那条路不是历史包袱——在别人的服务器仍然跑着的纯 http 上，它能用。
  function copyText(text, done) {
    function fallback() {
      var ta = document.createElement('textarea');
      ta.value = text;
      ta.setAttribute('readonly', '');
      ta.style.cssText = 'position:fixed;top:0;left:-9999px;opacity:0';
      document.body.appendChild(ta);
      ta.select();
      ta.setSelectionRange(0, text.length);
      var ok = false;
      try { ok = document.execCommand('copy'); } catch (e) { ok = false; }
      ta.remove();
      done(ok);
    }
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(function () { done(true); }, fallback);
      return;
    }
    fallback();
  }

  Array.prototype.forEach.call(pills, function (wrap) {
    var btn = wrap.querySelector('[data-copy]');
    if (!btn) { return; }
    var addr = btn.getAttribute('data-copy') || '';
    if (!addr) { return; }
    btn.addEventListener('click', function () {
      copyText(addr, function (ok) {
        toast(ok ? ('邮箱已复制　' + addr) : ('复制失败，请手动选择：' + addr));
        if (ok) { btn.classList.add('is-copied'); setTimeout(function () { btn.classList.remove('is-copied'); }, 1200); }
      });
    });
  });
})();`
}

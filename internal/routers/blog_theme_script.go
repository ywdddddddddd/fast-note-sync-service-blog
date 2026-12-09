package routers

// blogThemeScript is the shared head script: theme application (before first paint), the blog
// dropdown and the mobile menu. It lives in one constant because six separate <head> blocks across
// four template files need it, and a copy per file would drift the moment one of them is edited.
//
// blogThemeScript 是共用的 head 脚本：主题应用（首屏之前）、博客下拉与移动菜单。
// 它放在一个常量里，因为四个模板文件里有六个独立 <head> 需要它，
// 而每处一份副本会在任何一处被修改时开始漂移。
const blogThemeScript = `
/* Theme, applied before the stylesheet is parsed.
   Reading localStorage and pinning html.dark/html.light here — in the head, synchronously — is
   the only way to avoid the white flash a deferred script causes: by the time a deferred script
   runs, the browser has already painted one frame of the wrong background.

   主题，在样式表解析之前应用。
   在 head 里同步读取 localStorage 并钉住 html.dark/html.light，是避免白闪的唯一办法：
   延迟脚本运行的时候，浏览器已经画了一帧错误的底色。 */
(function () {
  var KEY = 'fns:theme';
  function mode() { try { return localStorage.getItem(KEY) || 'system'; } catch (e) { return 'system'; } }
  function darkNow(m) {
    return m === 'dark' || (m === 'system' && window.matchMedia && window.matchMedia('(prefers-color-scheme:dark)').matches);
  }
  function apply(m) {
    var h = document.documentElement;
    h.classList.remove('dark', 'light');
    if (m === 'dark') { h.classList.add('dark'); }
    else if (m === 'light') { h.classList.add('light'); }
    // The page's own background, written inline on <html> the moment this script runs.
    //
    // Why it cannot wait for the stylesheet: this script sits in the head BEFORE the stylesheet
    // element that follows it. Between the document committing and that sheet being parsed the
    // browser paints one frame with its own defaults — a white page. On an in-site navigation that
    // frame is what the reader sees the instant the departure overlay goes away: the old document
    // is gone and the new one has no background yet.
    //
    // The two values are the stylesheet's own --background (#fff / #1a1a1a); the second line below
    // is what keeps them from drifting: the sheet's value wins the moment it is parsed, and this
    // only has to cover the gap before that.
    //
    // 页面自己的底色，在这个脚本运行的那一刻内联写到 html 元素上。
    //
    // 为什么不能等样式表：这段脚本在 head 里、位于后面那个样式表元素之前。
    // 从文档提交到那张表被解析之间，浏览器会用自身默认样式画一帧——一张白页。站内跳转时，
    // 读者看到的正是这一帧：旧文档已经没了，新文档还没有底色。
    //
    // 两个值是样式表自己的 --background（#fff / #1a1a1a）；样式表一被解析就接管，
    // 这里只负责盖住它之前的那段空隙。
    //
    // NOTE: this comment must never spell out a literal closing tag. The whole block is a Go raw
    // string injected inside a script element, and while an HTML parser ends a script only at a
    // script closer, it takes an earlier stylesheet closer elsewhere in the document as ending the
    // page's stylesheet — measured on 2026-12-05: writing one here made the browser swallow the
    // following 178 KB of JavaScript as CSS, because the real style element then ran to the next
    // closer it could find. Keep tag names in prose, never as markup.
    //
    // 注意：这段注释里绝不能写出一个真实的结束标签。整块是注入在 script 元素里的 Go 原始字符串，
    // HTML 解析器只在 script 结束标记处结束脚本，但会把文档别处更早出现的样式表结束标记当作
    // 页面样式表的结尾——2026-12-05 实测：在这里写出一个，浏览器就把后面 178 KB 的 JavaScript
    // 当 CSS 吃掉了，因为真正的样式元素一路延伸到它能找到的下一个结束标记。
    // 标签名只写在说明里，不写成标记。
    h.style.backgroundColor = darkNow(m) ? '#1a1a1a' : '#fff';
    var meta = document.querySelector('meta[name="theme-color"]');
    if (meta) { meta.setAttribute('content', darkNow(m) ? '#1a1a1a' : '#eae9e3'); }
    var b = document.getElementById('fns-theme');
    if (b) {
      b.setAttribute('data-mode', m);
      b.setAttribute('title', m === 'system' ? '主题：跟随系统' : (m === 'dark' ? '主题：暗色' : '主题：亮色'));
    }
    // 广播。切换主题只改了根元素上的类，而任何在挂载时把 CSS 变量解析成 JS 常量的脚本
    // （图谱引擎正是如此）都读不到这个变化：它画在 SVG 属性上的填充色是旧主题的，
    // 深色底上会糊成一片暗块，而暗色版的 --gsec-* 永远不会被用上。
    //
    // 事件在最后一步发出：监听者读到的一定是已经落定的类与内联底色，不需要自己等一帧。
    // detail 带上模式，是因为「跟随系统」时根本没有任何类可读 —— 只能靠这个值判断。
    //
    // Broadcast. A theme switch only flips a class on the root element, so any script that
    // resolved CSS variables into JS constants at mount time never learns about it — the graph
    // engine paints its fills as SVG attributes, so it would keep the light-theme colours on a
    // dark page. Dispatched last, so a listener always reads settled classes.
    try { document.dispatchEvent(new CustomEvent('fns:theme', { detail: { mode: m } })); } catch (e) {}
  }
  window.fnsApplyTheme = apply;
  apply(mode());
  document.addEventListener('DOMContentLoaded', function () {
    var b = document.getElementById('fns-theme');
    if (b) {
      b.addEventListener('click', function () {
        var order = ['system', 'dark', 'light'];
        var next = order[(order.indexOf(mode()) + 1) % 3];
        try { localStorage.setItem(KEY, next); } catch (e) {}
        apply(next);
      });
    }
    apply(mode());

    // Blog dropdown: click to open, click outside or Esc to close. It is a button rather than a
    // <details> element because details cannot animate its close — the content is display:none the
    // instant it is toggled, so the panel would vanish instead of retracting.
    //
    // 博客下拉：点击展开，点外部或 Esc 收起。用按钮而不是 <details>，
    // 因为 details 的收起无法做动画——切换那一刻内容就是 display:none，
    // 面板会瞬间消失而不是收回。
    var dd = document.getElementById('fns-dd');
    var ddBtn = document.getElementById('fns-dd-btn');
    if (dd && ddBtn) {
      ddBtn.addEventListener('click', function (ev) {
        ev.stopPropagation();
        var on = dd.classList.toggle('is-open');
        ddBtn.setAttribute('aria-expanded', on ? 'true' : 'false');
      });
      document.addEventListener('click', function (ev) {
        if (dd.classList.contains('is-open') && !dd.contains(ev.target)) {
          dd.classList.remove('is-open');
          ddBtn.setAttribute('aria-expanded', 'false');
        }
      });
      document.addEventListener('keydown', function (ev) {
        if (ev.key === 'Escape') {
          dd.classList.remove('is-open');
          ddBtn.setAttribute('aria-expanded', 'false');
        }
      });
    }

    // Mobile menu. The panel is a sibling of the bar and opened by a body class, so the same
    // click also has to close it — a menu whose only exit is reloading the page is a trap.
    //
    // 移动菜单。面板是顶栏的兄弟节点、由 body 类控制开合，因此同一次点击也要能关掉它——
    // 一个只能靠刷新退出的菜单是陷阱。
    var burger = document.getElementById('fns-burger');    if (burger) {
      burger.addEventListener('click', function () {
        var on = document.body.classList.toggle('mnav-open');
        burger.setAttribute('aria-expanded', on ? 'true' : 'false');
      });
      var panel = document.getElementById('fns-mnav');
      if (panel) {
        panel.addEventListener('click', function (ev) {
          if (ev.target && ev.target.closest && ev.target.closest('a')) {
            document.body.classList.remove('mnav-open');
            burger.setAttribute('aria-expanded', 'false');
          }
        });
      }
      document.addEventListener('keydown', function (ev) {
        if (ev.key === 'Escape') {
          document.body.classList.remove('mnav-open');
          burger.setAttribute('aria-expanded', 'false');
        }
      });
    }

    // ── 滚动三件套：底部进度条、顶栏浮起、站名回顶 ─────────────────────
    //
    // 一个 scroll 监听同时喂这三件事。它们都以同一个 scrollY 为准，
    // 拆成三个监听会在同一帧里读三次布局，而且阈值一旦不一致就会互相打脸
    // （条子走了一半、顶栏却还没浮起来）。
    //
    // One scroll listener feeds all three. They all read the same scrollY; three listeners would
    // read layout three times per frame, and the moment the thresholds disagreed the page would
    // contradict itself — a bar at fifty percent over a bar that has not lifted yet.
    (function () {
      var reduce = !!(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);
      var docEl = document.documentElement;
      var topbar = document.querySelector('.topbar');

      // The bar is created here rather than in six template files: every page that can scroll needs
      // it, and six copies of the same tag is six places to forget.
      //
      // 这条进度条在这里创建，而不是写进六个模板：每个能滚动的页面都需要它，
      // 而同一段标记抄六遍就是六个会被忘掉的地方。
      var bar = document.createElement('div');
      bar.className = 'read-bar';
      bar.setAttribute('aria-hidden', 'true');
      bar.appendChild(document.createElement('i'));
      document.body.appendChild(bar);

      var span = 0;
      function measure() {
        span = Math.max(0, docEl.scrollHeight - window.innerHeight);
        update();
      }

      function update() {
        var y = window.scrollY || docEl.scrollTop || 0;

        // Progress is meaningless on a page that does not scroll, so it stays hidden there.
        // 页面本身不能滚动时进度没有意义，那里就保持隐藏。
        var p = span > 0 ? Math.min(1, Math.max(0, y / span)) : 0;
        bar.style.setProperty('--p', p.toFixed(4));
        bar.classList.toggle('is-on', p > 0.002);

        if (topbar) {
          var e = Math.min(1, Math.max(0, (y - 8) / 56));
          topbar.style.setProperty('--tb-e', e.toFixed(3));
          topbar.classList.toggle('is-scrolled', y > 8);
        }
      }

      // The scroll position of a document that is still loading is not the scroll position of the
      // document the reader gets: images, fonts and the graph all change the height after load.
      // Re-measure whenever the document resizes instead of trusting the first reading.
      //
      // 还在加载中的文档的滚动位置，并不是读者最后拿到的那个文档的滚动位置：
      // 图片、字体、图谱都会在 load 之后改变高度。所以不该相信第一次读数，
      // 而是只要文档尺寸变了就重量一次。
      window.addEventListener('scroll', update, { passive: true });
      window.addEventListener('resize', measure, { passive: true });
      window.addEventListener('load', measure);
      if (window.ResizeObserver) {
        try { new ResizeObserver(measure).observe(docEl); } catch (e) {}
      }
      measure();

      // 站名：不在顶部时回顶，已经在顶部时照常跳首页。
      //
      // 这让一个链接的行为随滚动位置变化，所以只在 y 超过 8px 时才接管；
      // 8px 以内一律放行，保证「想回首页」这个最常做的事永远不会被截住。
      //
      // The wordmark scrolls to the top when the page is scrolled, and behaves as a plain link to
      // the home page when it is not. That does make a link's behaviour depend on scroll position,
      // which is why the override starts only past 8px: inside that band the link is always a link,
      // and "go home" — the most common thing anyone wants from it — can never be intercepted.
      var brandName = document.querySelector('.brand-name');
      if (brandName) {
        brandName.addEventListener('click', function (ev) {
          var y = window.scrollY || docEl.scrollTop || 0;
          if (y <= 8) { return; }
          ev.preventDefault();
          window.scrollTo({ top: 0, behavior: reduce ? 'auto' : 'smooth' });
        });
      }
    })();

    // ── 模糊进入 ───────────────────────────────────────────────────────
    //
    // 容器不是「淡入」而是「从模糊里聚焦出来」：opacity 与 filter 一起走完，
    // 读到的是东西正在成形，而不是一块半透明的方块在变亮。
    //
    // The reveal is a focus pull, not a fade: opacity and filter finish together, so what the reader
    // sees is something coming into focus rather than a translucent box getting brighter.
    //
    // Two rules keep this from becoming a bug:
    //   - The class is applied by script only. Without JavaScript nothing is ever hidden, so a page
    //     that fails to run this still shows every word.
    //   - filter is removed entirely (not left at blur(0)) once the reveal is done: a non-none filter
    //     makes the element a containing block for fixed descendants and breaks sticky children
    //     inside it.
    //
    // 两条规则让它不至于变成 bug：
    //   - 这个类只由脚本添加。没有 JavaScript 时什么都从未被隐藏，
    //     因此一段没能执行到这里的页面仍然把每个字都显示出来。
    //   - 浮现结束后把 filter 整个去掉（而不是留在 blur(0)）：
    //     非 none 的 filter 会成为其内部 fixed 后代的包含块，并破坏内部的 sticky 子元素。
    (function () {
      var reduce = !!(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);
      if (reduce) { return; }

      // The list pages put their cards inside .cards, the article page is a single .card, and the
      // shelf has its own column class. Selecting element names instead of roles would have missed
      // all of them — this list is the actual markup, checked against the rendered DOM rather than
      // guessed from CSS.
      //
      // 列表页的卡片在 .cards 里，文章页是一整块 .card，资料页有它自己的列类名。
      // 凭角色去猜元素名会全部落空——这份清单来自实际渲染出来的 DOM，不是从 CSS 推的。
      var SEL = '.cards > *, .post-card, .card, .post-body, .page-body, .aside, .rail, .footer,' +
                ' .shelf-col, .shelf-card';
      var nodes = Array.prototype.slice.call(document.querySelectorAll(SEL));
      if (!nodes.length) { return; }

      var vh = window.innerHeight || 800;
      var io = null;
      if (window.IntersectionObserver) {
        io = new IntersectionObserver(function (entries) {
          for (var i = 0; i < entries.length; i++) {
            if (!entries[i].isIntersecting) { continue; }
            entries[i].target.classList.add('is-in');
            io.unobserve(entries[i].target);
          }
        }, { rootMargin: '0px 0px -8% 0px', threshold: 0.01 });
      }

      var above = 0;
      for (var i = 0; i < nodes.length; i++) {
        var el = nodes[i];
        if (el.classList.contains('reveal')) { continue; }
        el.classList.add('reveal');
        var r = el.getBoundingClientRect();
        // A zero-sized box means the container is display:none right now — the card lives inside a
        // drawer that has not been opened yet. Its rect reports 0,0, which the first-screen test
        // reads as "above the fold" and reveals instantly, so the card would already be settled by
        // the time the drawer opened and the reader would never see it arrive. Observing instead
        // lets it animate at the moment the drawer actually shows it.
        //
        // 盒子尺寸为零说明容器此刻是 display:none —— 卡片躺在还没打开的抽屉里。
        // 它的 rect 会报 0,0，而「是否在首屏」的判断会把 0 当成「在顶上」，于是立刻标成已浮现，
        // 等抽屉真的打开时它早已落定，读者永远看不到它进场。改成交给观察器，
        // 让它在抽屉把这张卡片显示出来的那一刻播放。
        if (r.width === 0 && r.height === 0) {
          if (io) { io.observe(el); } else { el.classList.add('is-in'); }
          continue;
        }
        // First screen: stagger by order so the page assembles rather than appearing all at once.
        // 首屏：按顺序错开，页面是「组装起来」的，不是一瞬间全出现。
        if (r.top < vh * 0.92) {
          el.style.transitionDelay = Math.min(above * 60, 240) + 'ms';
          above++;
          (function (node) {
            window.requestAnimationFrame(function () {
              window.requestAnimationFrame(function () { node.classList.add('is-in'); });
            });
          })(el);
        } else if (io) {
          io.observe(el);
        } else {
          el.classList.add('is-in');
        }
      }

      // The delay is a one-shot; leaving it on would also delay hover transitions on that element.
      // 这个延迟只用于这一次进场；留着它会给该元素之后的悬停过渡也加上延迟。
      document.addEventListener('transitionend', function (ev) {
        if (ev.propertyName === 'translate' && ev.target && ev.target.classList) {
          ev.target.style.transitionDelay = '';
        }
      });
    })();

    // ── 资料页书架接滚轮 ───────────────────────────────────────────────
    //
    // 书架是一条横向轨道，而鼠标只有竖向滚轮。不加这段，读者看到一排书，
    // 却只能去拖那条又细又难抓的横滚动条。
    //
    // 到两端就把滚动交还给页面：如果在这里继续吞掉 wheel，读者会被书架困住——
    // 想看下一页，滚动条却只在书架里打转。
    //
    // The shelf is a horizontal track and a mouse has only a vertical wheel. Without this the reader
    // sees a row of books and has to hunt for a thin scrollbar.
    //
    // At either end the wheel is handed back to the page. Swallowing it there would trap the reader
    // in the shelf: they want the rest of the page, but the wheel only circles inside the rail.
    Array.prototype.forEach.call(document.querySelectorAll('.shelf-rail'), function (rail) {
      rail.addEventListener('wheel', function (ev) {
        if (ev.ctrlKey) { return; }
        // A trackpad's horizontal gesture already belongs to the rail; only vertical intent is
        // translated.
        // 触控板的横向手势本来就归这条轨道；这里只翻译竖向意图。
        if (Math.abs(ev.deltaY) <= Math.abs(ev.deltaX)) { return; }
        var max = rail.scrollWidth - rail.clientWidth;
        if (max <= 1) { return; }
        var before = rail.scrollLeft;
        var next = before + ev.deltaY;
        if (next < 0) { next = 0; }
        if (next > max) { next = max; }
        if (next === before) { return; }
        ev.preventDefault();
        rail.scrollLeft = next;
      }, { passive: false });
    });

    // ── 卡片 3D 倾斜 ───────────────────────────────────────────────────
    //
    // 8° 上限、封面 6px 反向位移、光标处一层柔光。只在能悬停的精确指针上跑：
    // 触屏没有 hover，倾斜会卡在最后一次触碰的位置不动。
    //
    // 选卡片而不是选角色：列表页是 .post-card，资料页是 .shelf-card，
    // 而文章页那个 .card 装的是整篇正文——把正文整块倾斜会让人反胃。
    // 所以 .card 只在它内部真的有封面时才参与。
    //
    // 8 degrees, a 6px counter-move on the cover, and a soft light that follows the pointer. Only on
    // a hovering fine pointer: a touch screen has no hover, so the tilt would freeze wherever the
    // last touch left it.
    //
    // Cards are selected by class rather than by role: the list uses .post-card, the shelf uses
    // .shelf-card, and the article's own .card holds the entire essay — tilting that would make
    // people queasy. So .card joins only when it actually contains a cover.
    (function () {
      var fine = window.matchMedia && window.matchMedia('(hover:hover) and (pointer:fine)');
      if (!fine || !fine.matches) { return; }
      if (window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches) { return; }

      var MAX_DEG = 8;
      var PARALLAX = 7;

      var list = Array.prototype.slice.call(
        document.querySelectorAll('.post-card, .sectioncard, .shelf-card'));
      Array.prototype.forEach.call(document.querySelectorAll('.card'), function (el) {
        if (el.querySelector('.cover')) { list.push(el); }
      });

      function clamp(v) { return v < -1 ? -1 : (v > 1 ? 1 : v); }

      // Boundary rules, one line each. Each of these was a way the tilt could misbehave at an edge:
      //
      //   B1 enter        respond on the first frame, no easing (the geometry is written per frame)
      //   B2 leave        wait 70ms before resetting; a re-enter inside that window cancels it
      //   B3 between cards the gap is 14px wide; B2 means crossing it never resets anything
      //   B4 card edge    clamp the normalised position to the inner 85%, so the outer band holds
      //                   the maximum angle. Without this the card rotates, its hit area moves,
      //                   the pointer falls out, the card resets, the pointer is inside again —
      //                   a feedback loop that reads as shuddering right at the border
      //   B5 scroll       the card moved under a stationary pointer, so the cached rect and the
      //                   angle are both stale: drop the rect and settle the card
      //   B6 window blur  the pointer is gone without a pointerleave; settle everything
      //   B7 tiny card    below 120px the parallax budget exceeds the card itself; skip it
      //
      // 边界规则，一条一行。下面每一条都对应一次「在边上出问题」的可能：
      //
      //   B1 进入     第一帧就响应，不做缓动（几何是逐帧写入的）
      //   B2 离开     等 70ms 再复位；这期间重新进入就取消复位
      //   B3 卡片之间 间隙 14px；有 B2 在，跨过间隙不会触发任何复位
      //   B4 卡片边缘 把归一化坐标钳在内侧 85%，让外侧那一条保持在最大角度。
      //               少了这一条，卡片一转、命中区跟着动、指针就掉出去、卡片复位、指针又进来了——
      //               一个反馈环，读起来就是在边界上发抖
      //   B5 滚动     卡片在静止的指针下面移动了，缓存的矩形与角度都失效：作废矩形并让卡片落定
      //   B6 窗口失焦 指针消失但没有 pointerleave；让所有卡片落定
      //   B7 过小的卡 窄于 120px 时，视差预算比卡片本身还大；跳过
      var INNER = 0.85;
      var LEAVE_DELAY = 70;
      var MIN_W = 120;
      var ENTER_MS = 130;

      var cards = [];

      function reset(slot) {
        if (slot.timer) { window.clearTimeout(slot.timer); slot.timer = 0; }
        slot.r = null;
        slot.pending = null;
        slot.enterAt = 0;
        if (slot.raf) { window.cancelAnimationFrame(slot.raf); slot.raf = 0; }
        slot.card.classList.remove('is-tilting');
        slot.card.style.setProperty('--ry', '0deg');
        slot.card.style.setProperty('--rx', '0deg');
        slot.card.style.setProperty('--px', '0px');
        slot.card.style.setProperty('--py', '0px');
      }

      function resetAll() {
        for (var k = 0; k < cards.length; k++) { reset(cards[k]); }
      }

      // B5 / B6: both boundaries mean the same thing — we no longer know where the pointer is
      // relative to the card, so the honest answer is "settle".
      // B5 / B6 是同一种边界：我们已经不知道指针相对卡片在哪，诚实的答案就是「落定」。
      window.addEventListener('scroll', resetAll, { passive: true });
      window.addEventListener('resize', resetAll, { passive: true });
      window.addEventListener('blur', resetAll);

      for (var i = 0; i < list.length; i++) {
        (function (card) {
          if (card.classList.contains('tilt')) { return; }

          // B7: a card narrower than the parallax budget has no room to move in.
          // B7：窄于视差预算的卡片没有可移动的余地。
          var box = card.getBoundingClientRect();
          if (box.width && box.width < MIN_W) { return; }

          card.classList.add('tilt');

          var sheen = document.createElement('span');
          sheen.className = 'tilt-sheen';
          sheen.setAttribute('aria-hidden', 'true');
          card.appendChild(sheen);

          var slot = { card: card, r: null, pending: null, raf: 0, timer: 0, enterAt: 0 };
          cards.push(slot);

          function apply() {
            slot.raf = 0;
            var ev = slot.pending;
            var r = slot.r;
            if (!ev || !r || !r.width || !r.height) { return; }

            // B8 enter ramp. The first frame already moves — there is no delay — but the amplitude
            // eases in over 130ms. Without it, entering a card at its edge snapped straight to the
            // maximum 8 degrees in one frame, and the text layer jumped from scale 1 to 1.03 at the
            // same instant. A single-frame jump of that size is what reads as a flash.
            //
            // B8 入场渐入。第一帧就开始动——没有延迟——但幅度在 130ms 内渐入。
            // 没有它的时候，从卡片边缘进入会在同一帧里直接到 8° 上限，
            // 文字层也在同一瞬间从 1.0 跳到 1.03；这种一帧之内的跳变，眼睛读到的就是闪。
            var now = performance.now();
            var t = slot.enterAt ? Math.min(1, (now - slot.enterAt) / ENTER_MS) : 1;
            var k = t * t * (3 - 2 * t);           // smoothstep
            card.style.setProperty('--k', k.toFixed(3));

            var nx = clamp(((ev.clientX - r.left) / r.width - 0.5) * 2 / INNER) * k;
            var ny = clamp(((ev.clientY - r.top) / r.height - 0.5) * 2 / INNER) * k;
            card.style.setProperty('--ry', (nx * MAX_DEG).toFixed(2) + 'deg');
            card.style.setProperty('--rx', (-ny * MAX_DEG).toFixed(2) + 'deg');
            card.style.setProperty('--px', (-nx * PARALLAX).toFixed(2) + 'px');
            card.style.setProperty('--py', (-ny * PARALLAX).toFixed(2) + 'px');
            card.style.setProperty('--mx', ((nx * 0.5 + 0.5) * 100).toFixed(1) + '%');
            card.style.setProperty('--my', ((ny * 0.5 + 0.5) * 100).toFixed(1) + '%');

            if (t < 1) { slot.raf = window.requestAnimationFrame(apply); }
          }

          // B1: respond on the first frame.
          // B1：第一帧就响应。
          card.addEventListener('pointerenter', function (ev) {
            if (ev.pointerType !== 'mouse') { return; }
            // B2: a re-enter inside the leave window cancels the pending reset instead of starting
            // from a half-settled state.
            // B2：在离开窗口内重新进入，取消待执行的复位，而不是从一个半落定的状态重新开始。
            if (slot.timer) { window.clearTimeout(slot.timer); slot.timer = 0; }
            slot.r = card.getBoundingClientRect();
            slot.pending = ev;
            if (!card.classList.contains('is-tilting')) { slot.enterAt = performance.now(); }
            card.classList.add('is-tilting');
            if (!slot.raf) { slot.raf = window.requestAnimationFrame(apply); }
          });

          card.addEventListener('pointermove', function (ev) {
            if (ev.pointerType !== 'mouse') { return; }
            if (!slot.r) { slot.r = card.getBoundingClientRect(); }
            slot.pending = ev;
            if (!slot.raf) { slot.raf = window.requestAnimationFrame(apply); }
          });

          // B2: leaving is deferred. The pointer crossing the 14px gap between two cards fires
          // leave-then-enter within a few milliseconds, and resetting on the leave frame made the
          // two cards animate against each other.
          // B2：离开是延迟的。指针跨过两张卡之间 14px 的间隙时，leave 与 enter 会在几毫秒内先后到达；
          // 在 leave 那一帧就复位，会让两张卡对着彼此做动画。
          card.addEventListener('pointerleave', function () {
            if (slot.timer) { window.clearTimeout(slot.timer); }
            slot.timer = window.setTimeout(function () { reset(slot); }, LEAVE_DELAY);
          });
        })(list[i]);
      }
    })();
  });
  // 系统主题变化：只有「跟随系统」的读者需要跟随，手动选过的那批人被自己的选择钉住。
  // 这里重跑 apply('system') 而不是直接广播 —— apply 会重写内联底色、同步主题键的标题，
  // 并顺带发出 fns:theme，画布组件因此 0ms 跟着变色，不需要各自再听一次媒体查询。
  //
  // A system change only matters to readers on 'system'; anyone who picked a mode is pinned by
  // that choice. Re-running apply('system') rewrites the inline background, resyncs the theme
  // button's title, and emits fns:theme as a side effect — so canvas components follow at once
  // instead of each one listening to the media query itself.
  if (window.matchMedia) {
    var darkMQ = window.matchMedia('(prefers-color-scheme:dark)');
    var onSystemTheme = function () { if (mode() === 'system') { apply('system'); } };
    if (darkMQ.addEventListener) { darkMQ.addEventListener('change', onSystemTheme); }
    else if (darkMQ.addListener) { darkMQ.addListener(onSystemTheme); }
  }
})();
`

// blogPostEnhanceJS is the article page's own progressive enhancement: the closing citation card and
// the wide comparison tables. Both are structural rewrites of server-rendered HTML, so they run once,
// immediately, before the first paint of the body — a card that appears a frame late reads as a jump.
//
// Neither half is required for reading: without JavaScript the reference list stays a plain list and
// a wide table keeps its own horizontal scroll. That is the whole point of doing it here rather than
// in the renderer — the server output is already correct, this only makes it more comfortable.
//
// blogPostEnhanceJS 是文章页自己的渐进增强：文末引文卡与宽对比表。
// 两半都是对服务端渲染结果的「结构改写」，因此只跑一次、立即执行、在正文首次绘制之前——
// 一张晚一帧才出现的卡片，读起来就是一次跳动。
//
// 两半都不是阅读的必需品：没有 JavaScript 时参考列表仍是一个普通列表，宽表也仍有自己的横向滚动。
// 这正是把它放在这里而不是渲染器里的理由——服务端输出本来就是对的，这里只负责让它更舒服。
const blogPostEnhanceJS = `
(function () {
  var body = document.querySelector('.post-body');
  if (!body) { return; }

  // ── 1. 文末引文卡 ─────────────────────────────────────────────────────
  // 找文本含「延伸串联与站内参考」的 h2，把它与紧随的列表包进一张学术引文卡。
  // 条目超过 6 条时默认折叠，底部给一个 ≥44px 的展开按钮。
  //
  // The closing reference section is a citation block, not a body section: it gets its own paper
  // tint, a hairline border and tighter leading, so the eye reads it as apparatus rather than prose.
  (function () {
    var heads = body.querySelectorAll('h2');
    var head = null;
    for (var i = 0; i < heads.length; i++) {
      var txt = heads[i].textContent || '';
      if (txt.indexOf('延伸串联与站内参考') >= 0) { head = heads[i]; break; }
    }
    if (!head) { return; }

    var list = head.nextElementSibling;
    while (list && list.nodeType === 1 && !/^(OL|UL)$/.test(list.tagName)) {
      // 遇到另一个标题说明这一段没有列表，不硬包。
      if (/^H[1-6]$/.test(list.tagName)) { list = null; break; }
      list = list.nextElementSibling;
    }

    var card = document.createElement('section');
    card.className = 'post-refs-card';
    head.parentNode.insertBefore(card, head);
    card.appendChild(head);
    if (list) { card.appendChild(list); }

    var items = list ? list.children : [];
    if (items.length <= 6) { return; }

    // 从站内搜索跳过来、或 hash 指向该区时，读者要的正是那几条，不折叠。
    var open = false;
    if (location.hash) {
      var id = location.hash.slice(1);
      try { id = decodeURIComponent(id); } catch (e) {}
      var target = document.getElementById(id);
      if (target && card.contains(target)) { open = true; }
    }
    if (!open && /[?&](q|from=search)/.test(location.search)) { open = true; }
    if (!open && document.referrer && document.referrer.indexOf('/blog/search') >= 0) { open = true; }
    if (open) { return; }

    card.classList.add('is-folded');
    var more = document.createElement('button');
    more.type = 'button';
    more.className = 'refs-more';
    more.setAttribute('aria-expanded', 'false');
    more.textContent = '展开全部 ' + items.length + ' 条站内串联参考';
    card.appendChild(more);
    more.addEventListener('click', function () {
      var on = !card.classList.contains('is-folded');
      card.classList.toggle('is-folded', on);
      more.setAttribute('aria-expanded', on ? 'false' : 'true');
      more.textContent = on
        ? '展开全部 ' + items.length + ' 条站内串联参考'
        : '收起站内串联参考';
    });
  })();

  // ── 2. 宽对比表 ────────────────────────────────────────────────────────
  // 每张表包进 .table-wrap-outer > .table-wrap，由外层承载横滚与阴影提示。
  // 表格本身恢复 display:table，列宽才不会被「块级表格」压扁。
  //
  // Each table gets a scroll shell. The table keeps its native layout; the shell owns the horizontal
  // scroll, the edge shadows that say "there are more columns", and the fullscreen control.
  (function () {
    var tables = body.querySelectorAll('table');
    if (!tables.length) { return; }

    var layer = null;
    function closeFull() {
      if (!layer) { return; }
      layer.hidden = true;
      document.documentElement.classList.remove('table-full-open');
      document.body.style.overflow = '';
    }
    function openFull(src) {
      if (!layer) {
        layer = document.createElement('div');
        layer.className = 'table-full-layer';
        layer.id = 'fns-table-full';
        layer.hidden = true;
        layer.innerHTML = '<div class="table-full-panel" role="dialog" aria-modal="true" aria-label="宽表对照">' +
          '<div class="table-full-head"><span class="table-full-title">对比表 · 全屏对照</span>' +
          '<button type="button" class="table-full-close" aria-label="关闭全屏对照">✕</button></div>' +
          '<div class="table-full-body"></div></div>';
        document.body.appendChild(layer);
        layer.addEventListener('click', function (ev) {
          if (ev.target === layer) { closeFull(); }
        });
        layer.querySelector('.table-full-close').addEventListener('click', closeFull);
        document.addEventListener('keydown', function (ev) {
          if (ev.key === 'Escape') { closeFull(); }
        });
      }
      var holder = layer.querySelector('.table-full-body');
      holder.innerHTML = '';
      var clone = src.cloneNode(true);
      clone.removeAttribute('style');
      holder.appendChild(clone);
      layer.hidden = false;
      document.documentElement.classList.add('table-full-open');
      document.body.style.overflow = 'hidden';
      layer.querySelector('.table-full-close').focus();
    }

    Array.prototype.forEach.call(tables, function (table) {
      var parent = table.parentNode;
      if (parent && parent.classList && parent.classList.contains('table-wrap')) { return; }

      var outer = document.createElement('div');
      outer.className = 'table-wrap-outer';
      var wrap = document.createElement('div');
      wrap.className = 'table-wrap';
      parent.insertBefore(outer, table);
      outer.appendChild(wrap);
      wrap.appendChild(table);

      var btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'table-full';
      btn.setAttribute('aria-label', '全屏展开这张对比表');
      btn.textContent = '⤢ 全屏展开';
      btn.hidden = true;
      btn.addEventListener('click', function () { openFull(table); });
      outer.appendChild(btn);

      // 阴影只在真的有东西可滚的那一侧出现，用伪元素画，不占布局。
      // A shadow appears only on a side that actually has more to scroll.
      function sync() {
        var max = wrap.scrollWidth - wrap.clientWidth;
        outer.classList.toggle('can-scroll-l', wrap.scrollLeft > 2);
        outer.classList.toggle('can-scroll-r', max > 2 && wrap.scrollLeft < max - 2);
        btn.hidden = !(max > 8);
      }
      wrap.addEventListener('scroll', sync, { passive: true });
      if (window.ResizeObserver) {
        try { new ResizeObserver(sync).observe(wrap); } catch (e) {}
      }
      window.addEventListener('resize', sync, { passive: true });
      // 图片落地会改变列宽，量两次：一次立即，一次在 load 之后。
      sync();
      window.addEventListener('load', sync);
    });
  })();
})();
`

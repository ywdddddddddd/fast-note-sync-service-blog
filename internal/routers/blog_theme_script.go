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
      var barScrolled = !!(topbar && topbar.classList.contains('is-scrolled'));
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
          // 迟滞区间：向下超过 24px 才浮起，回到 8px 以内才落下。
          // 避免在 8px 临界处来回抖动时每帧反复切换类名。
          if (!barScrolled && y > 24) {
            barScrolled = true;
            topbar.classList.add('is-scrolled');
          } else if (barScrolled && y < 8) {
            barScrolled = false;
            topbar.classList.remove('is-scrolled');
          }
        }
      }

      // The scroll position of a document that is still loading is not the scroll position of the
      // document the reader gets: images, fonts and the graph all change the height after load.
      // Re-measure whenever the document resizes instead of trusting the first reading.
      //
      // 还在加载中的文档的滚动位置，并不是读者最后拿到的那个文档的滚动位置：
      // 图片、字体、图谱都会在 load 之后改变高度。所以不该相信第一次读数，
      // 而是只要文档尺寸变了就重量一次。
      var measureRaf = 0;
      function scheduleMeasure() {
        if (measureRaf) { return; }
        if (!window.requestAnimationFrame) { measure(); return; }
        measureRaf = window.requestAnimationFrame(function () {
          measureRaf = 0;
          measure();
        });
      }

      window.addEventListener('scroll', update, { passive: true });
      window.addEventListener('resize', measure, { passive: true });
      window.addEventListener('load', measure);
      if (window.ResizeObserver) {
        try { new ResizeObserver(scheduleMeasure).observe(docEl); } catch (e) {}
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
      var SEL = '.cards > *, .post-card, .card, .post-body, .page-body, .aside, .footer,' +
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
  // 参考列表始终全部展开，不做折叠。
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
  })();

  // ── 2. 正文折叠一律禁用 ───────────────────────────────────────────────
  // 作者手写的 <details> 也强制展开：博客正文不允许任何折叠区块。
  //
  // Any author-written <details> in the body is forced open too: body folding is disabled.
  var dets = body.querySelectorAll('details');
  for (var di = 0; di < dets.length; di++) { dets[di].open = true; }

  // ── 3. 宽对比表 → blogTableEnhanceJS ──────────────────────────────────
  // 表格外壳现在由 blogTableEnhanceJS 统一负责：文章页与页面笔记都需要它，而原先这一段只跑在
  // 文章页上，于是页面笔记里的宽表被 html 的 overflow-x:clip 直接裁掉右侧列。
  //
  // The table shell moved to blogTableEnhanceJS: both the article page and the page notes need
  // it, and this copy only ran on the article page, which is why a wide table in a page note was
  // clipped by html overflow-x:clip.
})();
`

// blogTableEnhanceJS is the table shell for every reading page.
//
// Three jobs, one pass:
//
//  1. a scroll shell for tables too wide for the column, with an edge shadow that appears only on
//     the side that actually has more to scroll;
//  2. wrapping mode for tables that DO fit — a two-column table that has to be dragged sideways on
//     a phone is a punishment, since its content already fits;
//  3. the fullscreen comparison layer, with its own wrap toggle, for the 8–10 column parameter
//     tables that never fit anywhere.
//
// The fit test is a width estimate, not a measurement of the scroll box: a wrapped table *always*
// fits its box (it wraps), so measuring it would answer "fits" for every table, including the ten
// column one that must keep scrolling.
//
// blogTableEnhanceJS 是所有阅读页共用的表格外壳。
//
// 一趟做三件事：
//
//  1. 为放不下的宽表加滚动外壳，边缘阴影只出现在真能滚的那一侧；
//  2. 为确实放得下的表加折行模式——两列表在手机上还要横向拖，是在惩罚读者，因为内容本来就放得下；
//  3. 全屏对照层（自带折行开关），给那些在哪都放不下的 8~10 列参数表。
//
// 判定用的是宽度估算，而不是量滚动盒子的宽度：折行后的表永远「放得下」（它折了），量它会给每张表
// 都回答「放得下」，包括那张必须保持横滚的十列表。
const blogTableEnhanceJS = `
(function () {
  var body = document.querySelector('.post-body');
  if (!body) { return; }

  // 正文禁止折叠：作者手写的 <details> 也强制展开（文章页与页面笔记共用这段脚本）。
  //
  // Body folding is disabled: force any author-written <details> open on both reading pages.
  var dets = body.querySelectorAll('details');
  for (var di = 0; di < dets.length; di++) { dets[di].open = true; }

  // 一列可读宽度的估值（正文 14px 字号下的中文字宽 + 内边距）。
  // 用于「折行还是横滚」这一个判断：n * 51.2 <= 正文栏宽 就折行。
  var COL_PX = 51.2;
  // 超过这个列数一律保持横滚：把 10 列压成每格一两个字，比横向滚动难读得多。
  var MAX_FIT_COLS = 6;

  function columnCount(table) {
    var max = 0;
    var rows = table.rows || [];
    for (var i = 0; i < rows.length && i < 32; i++) {
      var n = 0;
      var cells = rows[i].cells || [];
      for (var j = 0; j < cells.length; j++) {
        n += cells[j].colSpan || 1;
      }
      if (n > max) { max = n; }
    }
    return max;
  }

  var layer = null, holder = null, wrapBtn = null;

  function setFullWrap(on) {
    if (!holder || !wrapBtn) { return; }
    holder.classList.toggle('is-wrap', on);
    wrapBtn.setAttribute('aria-pressed', on ? 'true' : 'false');
    wrapBtn.textContent = on ? '⇤ 取消折行' : '⇥ 一键折行';
  }

  function closeFull() {
    if (!layer) { return; }
    layer.hidden = true;
    document.documentElement.classList.remove('table-full-open');
    document.body.style.overflow = '';
  }

  function ensureLayer() {
    if (layer) { return; }
    layer = document.createElement('div');
    layer.className = 'table-full-layer';
    layer.id = 'fns-table-full';
    layer.hidden = true;
    layer.innerHTML = '<div class="table-full-panel" role="dialog" aria-modal="true" aria-label="宽表对照">' +
      '<div class="table-full-head"><span class="table-full-title">对比表 · 全屏对照</span>' +
      '<button type="button" class="table-full-wrap" aria-pressed="false">⇥ 一键折行</button>' +
      '<button type="button" class="table-full-close" aria-label="关闭全屏对照">✕</button></div>' +
      '<div class="table-full-body"></div></div>';
    document.body.appendChild(layer);
    holder = layer.querySelector('.table-full-body');
    wrapBtn = layer.querySelector('.table-full-wrap');
    wrapBtn.addEventListener('click', function () {
      setFullWrap(!holder.classList.contains('is-wrap'));
    });
    layer.querySelector('.table-full-close').addEventListener('click', closeFull);
    layer.addEventListener('click', function (ev) {
      if (ev.target === layer) { closeFull(); }
    });
    document.addEventListener('keydown', function (ev) {
      if (ev.key === 'Escape') { closeFull(); }
    });
  }

  function openFull(src) {
    ensureLayer();
    holder.innerHTML = '';
    var clone = src.cloneNode(true);
    clone.removeAttribute('style');
    clone.classList.remove('table-fit');
    holder.appendChild(clone);
    // 窄屏默认折行：在 390px 上横滚一张参数表，读者只能看到半列。
    setFullWrap(window.innerWidth <= 860);
    holder.scrollLeft = 0;
    layer.hidden = false;
    document.documentElement.classList.add('table-full-open');
    document.body.style.overflow = 'hidden';
    layer.querySelector('.table-full-close').focus();
  }

  function enhance(table) {
    var wrap = table.parentNode;
    var outer = null;
    if (wrap && wrap.classList && wrap.classList.contains('table-wrap')) {
      outer = wrap.parentNode && wrap.parentNode.classList.contains('table-wrap-outer') ? wrap.parentNode : null;
    }
    if (!outer) {
      outer = document.createElement('div');
      outer.className = 'table-wrap-outer';
      wrap = document.createElement('div');
      wrap.className = 'table-wrap';
      table.parentNode.insertBefore(outer, table);
      outer.appendChild(wrap);
      wrap.appendChild(table);
    }

    var btn = outer.querySelector(':scope > .table-full');
    if (!btn) {
      btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'table-full';
      btn.setAttribute('aria-label', '全屏展开这张对比表');
      btn.textContent = '⤢ 全屏展开';
      btn.hidden = true;
      btn.addEventListener('click', function () { openFull(table); });
      outer.appendChild(btn);
    }

    function sync() {
      var n = columnCount(table);
      var room = body.clientWidth || 0;
      var fits = n > 0 && n <= MAX_FIT_COLS && n * COL_PX <= room;
      table.classList.toggle('table-fit', fits);
      // 量在切类之后：读 scrollWidth 会强制一次重排，拿到的就是折行后的宽度。
      var max = wrap.scrollWidth - wrap.clientWidth;
      outer.classList.toggle('can-scroll-l', wrap.scrollLeft > 2);
      outer.classList.toggle('can-scroll-r', max > 2 && wrap.scrollLeft < max - 2);
      btn.hidden = !(max > 8);
    }

    var syncRaf = 0;
    function scheduleSync() {
      if (syncRaf) { return; }
      if (!window.requestAnimationFrame) { sync(); return; }
      syncRaf = window.requestAnimationFrame(function () {
        syncRaf = 0;
        sync();
      });
    }

    wrap.addEventListener('scroll', sync, { passive: true });
    if (window.ResizeObserver) {
      try { new ResizeObserver(scheduleSync).observe(wrap); } catch (e) {}
    }
    window.addEventListener('resize', sync, { passive: true });
    // 图片落地、Callout 或手写 details 展开都会改变列宽，量两次：现在一次，load 之后再一次。
    window.addEventListener('load', sync);
    // <details> 默认收起时内部表格宽度为 0；第一次展开后必须重算，否则它永远停在「放不下」。
    document.addEventListener('toggle', sync, true);
    sync();
  }

  var tables = body.querySelectorAll('table');
  for (var i = 0; i < tables.length; i++) { enhance(tables[i]); }
})();
`

// blogImageLoaderJS is the site-wide image loader: a procedural halftone field that reveals each
// image while it is still downloading, then hands the box back to the photo.
//
// Why WebGL and not a canvas filter: the field is per-pixel math (rotated grid, two travelling
// diagonal wavefronts, chromatic dispersion between three dot grids), which a 2D context cannot do
// without a lookup table per frame or a shader. It is also why this must never touch the image
// itself: the source bitmap is NOT uploaded with texImage2D, so no cross-origin fetch happens, no
// canvas is tainted, and a CDN-hosted cover cannot raise SecurityError. The shader owns every pixel
// it draws.
//
// One offscreen GL canvas is shared by every slot, capped at 512px per side. Per slot the drawing
// buffer is resized to that slot's real CSS size times min(dpr, 2), so a 90px thumbnail does not pay
// for 512px of fragment work; the result is copied into the slot's own 2D canvas inside a try, so a
// failed copy falls back to the CSS transition instead of leaving a broken slot.
//
// blogImageLoaderJS 是全站图片加载动效：一层程序化网点场，在图片还在下载时铺满盒子，下载完成后
// 把盒子交还给照片。
//
// 为什么用 WebGL 而不是 2D 滤镜：网点场是逐像素的数学（旋转网格、两条对角行波、三色网点之间的
// 色散），2D 上下文要么每帧查表、要么做不到。也正因如此，它绝不碰图片本身：源位图不会用
// texImage2D 上传，因此不发生任何跨域抓取、没有画布被污染，CDN 上的封面也不可能抛出
// SecurityError。每一像素都由着色器自己画。
//
// 所有槽位共用一个离屏 GL 画布，每边上限 512px。每个槽位的绘制缓冲按它真实的 CSS 尺寸乘
// min(dpr,2) 重设，因此 90px 的缩略图不必为 512px 的逐片元计算买单；结果在 try 里拷进该槽位
// 自己的 2D 画布，拷贝失败就退回纯 CSS 过渡，而不是留下一个坏掉的槽位。
const blogImageLoaderJS = `
(function () {
  if (window.__fnsImgLoader) { return; }
  window.__fnsImgLoader = 1;

  // 减少动效：根本不调 getContext('webgl')，直接静态占位。
  // 这不只是省电：某些低端设备上创建 GL 上下文本身就要几十毫秒，只在真要画的时候才付。
  var mq = window.matchMedia ? window.matchMedia('(prefers-reduced-motion: reduce)') : null;
  if (mq && mq.matches) { return; }

  var MAX_SIDE = 512;
  var FRAME_BUDGET = 3;       // 每帧最多处理 3 张
  var SLOT_TIMEOUT = 8000;    // 超过 8s 立即退出该槽位
  var CACHE_GRACE = 80;       // 80ms 内已就绪的缓存图不启动闪烁

  var glCanvas = null, gl = null, prog = null, uni = {};
  var slots = [];
  var raf = 0;
  var lightMode = 0;

  function readLightMode() {
    var root = document.documentElement;
    var cls = root.className || '';
    if (/(^|\s)dark(\s|$)/.test(cls)) { return 0; }
    if (/(^|\s)light(\s|$)/.test(cls)) { return 1; }
    return (mqDark && mqDark.matches) ? 0 : 1;
  }
  var mqDark = window.matchMedia ? window.matchMedia('(prefers-color-scheme: dark)') : null;
  lightMode = readLightMode();

  // 主题三路监听：站内自定义事件、<html class> 变化、系统偏好变化。
  // 三条路都接上，是因为读者可能点站内主题键（第一条）、页面可能在首帧前由内联脚本改类（第二条），
  // 也可能什么都不点而只改系统设置（第三条）。少接一条，就会有一批人停在错误的明暗档上。
  window.addEventListener('fns:theme', function () { lightMode = readLightMode(); });
  if (window.MutationObserver) {
    try {
      new MutationObserver(function () { lightMode = readLightMode(); })
        .observe(document.documentElement, { attributes: true, attributeFilter: ['class'] });
    } catch (e) {}
  }
  if (mqDark) {
    if (mqDark.addEventListener) { mqDark.addEventListener('change', function () { lightMode = readLightMode(); }); }
    else if (mqDark.addListener) { mqDark.addListener(function () { lightMode = readLightMode(); }); }
  }

  var VERT = 'attribute vec2 a;void main(){gl_Position=vec4(a,0.0,1.0);}';

  // 网点场。u_density=80、u_dispersion=1.00、u_intensity=1.40 是站主在设计稿上定下的三档，
  // 不是可以随手调的旋钮：密度决定网点在 512px 下约 6px 一格，正好在视网膜屏上看得见颗粒、
  // 又不会密到糊成一片；色散 1.00 时三色分离约 0.06 个网格，是「银彩」而不是「故障」。
  var FRAG = [
    'precision mediump float;',
    'uniform vec2 u_res;',
    'uniform float u_time;',
    'uniform float u_progress;',
    'uniform float u_lightMode;',
    'uniform float u_density;',
    'uniform float u_dispersion;',
    'uniform float u_intensity;',
    'float dotAt(vec2 g, float radius, float soft){',
    '  vec2 c = fract(g) - 0.5;',
    '  float d = length(c);',
    '  return 1.0 - smoothstep(radius - soft, radius + soft, d);',
    '}',
    'void main(){',
    '  vec2 uv = gl_FragCoord.xy / u_res;',
    '  float t = u_time;',
    // 对角旅行双波：一正一斜两条波前，方向相反
    '  float w1 = sin((uv.x + uv.y) * 6.2831 - t * 1.1);',
    '  float w2 = sin((uv.x - uv.y) * 4.7124 + t * 0.8);',
    '  float wave = 0.5 + 0.25 * (w1 + w2);',
    '  float travel = 0.55 + 0.45 * wave;',
    // 旋转 45 度的网格
    '  vec2 g = vec2(uv.x + uv.y, uv.y - uv.x) * 0.7071 * u_density;',
    '  float disp = (1.0 - u_progress) * u_dispersion * 0.06;',
    '  float rad = 0.30 * travel * u_intensity;',
    '  float r = dotAt(g + vec2(disp, disp), rad, 0.18);',
    '  float m = dotAt(g, rad, 0.18);',
    '  float b = dotAt(g - vec2(disp, disp), rad, 0.18);',
    '  vec2 p = (gl_FragCoord.xy / u_res) - 0.5;',
    '  p.x *= u_res.x / max(u_res.y, 1.0);',
    '  float edgeSoft = 0.22;',
    '  float reveal = clamp(u_progress * (1.0 + edgeSoft) - length(p) * 0.55 / edgeSoft, 0.0, 1.0);',
    '  vec3 dots = vec3(r, m, b) * vec3(0.86, 0.90, 0.98);',
    '  vec3 darkBg = vec3(0.078, 0.078, 0.086);',
    '  vec3 lightBg = vec3(0.941, 0.933, 0.937);',
    '  float lm = clamp(u_lightMode, 0.0, 1.0);',
    '  vec3 bg = mix(darkBg, lightBg, lm);',
    '  float amt = mix(1.0, 0.34, lm);',
    '  vec3 col = bg + dots * amt * reveal * 1.15;',
    // topLip：顶边一条极淡的高光，模拟纸卡的上沿
    '  float lip = smoothstep(0.05, 0.0, uv.y) * (1.0 - lm);',
    '  col += vec3(0.10, 0.12, 0.16) * lip * 0.8;',
    '  gl_FragColor = vec4(col, 1.0);',
    '}'
  ].join('\n');

  function compile(kind, src) {
    var sh = gl.createShader(kind);
    gl.shaderSource(sh, src);
    gl.compileShader(sh);
    if (!gl.getShaderParameter(sh, gl.COMPILE_STATUS)) { return null; }
    return sh;
  }

  function ensureGL() {
    if (gl !== null) { return !!gl; }
    glCanvas = document.createElement('canvas');
    glCanvas.width = MAX_SIDE;
    glCanvas.height = MAX_SIDE;
    try {
      gl = glCanvas.getContext('webgl', { alpha: false, antialias: false, depth: false, preserveDrawingBuffer: true }) ||
           glCanvas.getContext('experimental-webgl', { preserveDrawingBuffer: true });
    } catch (e) { gl = null; }
    if (!gl) { return false; }

    var vs = compile(gl.VERTEX_SHADER, VERT);
    var fs = compile(gl.FRAGMENT_SHADER, FRAG);
    if (!vs || !fs) { gl = null; return false; }
    prog = gl.createProgram();
    gl.attachShader(prog, vs);
    gl.attachShader(prog, fs);
    gl.linkProgram(prog);
    if (!gl.getProgramParameter(prog, gl.LINK_STATUS)) { gl = null; return false; }
    gl.useProgram(prog);

    var buf = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, buf);
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW);
    var loc = gl.getAttribLocation(prog, 'a');
    gl.enableVertexAttribArray(loc);
    gl.vertexAttribPointer(loc, 2, gl.FLOAT, false, 0, 0);

    uni.res = gl.getUniformLocation(prog, 'u_res');
    uni.time = gl.getUniformLocation(prog, 'u_time');
    uni.progress = gl.getUniformLocation(prog, 'u_progress');
    uni.light = gl.getUniformLocation(prog, 'u_lightMode');
    uni.density = gl.getUniformLocation(prog, 'u_density');
    uni.dispersion = gl.getUniformLocation(prog, 'u_dispersion');
    uni.intensity = gl.getUniformLocation(prog, 'u_intensity');
    gl.uniform1f(uni.density, 80.0);
    gl.uniform1f(uni.dispersion, 1.00);
    gl.uniform1f(uni.intensity, 1.40);
    return true;
  }

  function dpr() { return Math.min(window.devicePixelRatio || 1, 2); }

  function drawSlot(s, now) {
    var w = Math.max(1, Math.round(s.cssW * dpr()));
    var h = Math.max(1, Math.round(s.cssH * dpr()));
    var scale = Math.min(1, MAX_SIDE / Math.max(w, h));
    w = Math.max(1, Math.round(w * scale));
    h = Math.max(1, Math.round(h * scale));
    if (glCanvas.width !== w || glCanvas.height !== h) {
      glCanvas.width = w;
      glCanvas.height = h;
    }
    gl.viewport(0, 0, w, h);
    gl.uniform2f(uni.res, w, h);
    gl.uniform1f(uni.time, now * 0.001);
    gl.uniform1f(uni.progress, s.progress);
    gl.uniform1f(uni.light, lightMode);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
    gl.finish();
    try {
      s.ctx.clearRect(0, 0, s.canvas.width, s.canvas.height);
      s.ctx.drawImage(glCanvas, 0, 0, s.canvas.width, s.canvas.height);
    } catch (e) {
      // 拷贝失败（极少数驱动/隐私模式）：立刻把槽位交给 CSS 过渡，不留一块空白。
      // A failed copy (some drivers, some privacy modes): hand the slot back to the CSS
      // transition immediately instead of leaving a blank rectangle.
      finish(s, true);
    }
  }

  function finish(s, immediate) {
    if (!s || s.closed) { return; }
    s.closed = true;
    var card = s.card;
    if (card) { card.classList.add('is-cover-ready'); }
    if (s.wrap) { s.wrap.classList.add('is-ready'); }
    if (immediate) {
      if (s.canvas && s.canvas.parentNode) { s.canvas.parentNode.removeChild(s.canvas); }
      return;
    }
    var c = s.canvas;
    if (!c) { return; }
    c.style.opacity = '0';
    setTimeout(function () {
      if (c.parentNode) { c.parentNode.removeChild(c); }
    }, 320);
  }

  function frame(now) {
    raf = 0;
    var drawn = 0;
    var i = 0;
    while (i < slots.length) {
      var s = slots[i];
      if (!s || s.closed) { slots.splice(i, 1); continue; }
      // 视口外的槽位不画：IntersectionObserver 还没回话时 visible 是 undefined，按可见处理。
      if (s.visible === false) { i++; continue; }
      if (s.ready || s.failed || now - s.t0 > SLOT_TIMEOUT) {
        finish(s, false);
        slots.splice(i, 1);
        continue;
      }
      // 逐帧收敛到 1：网点的色散在前 600ms 内收拢，之后是稳定的银彩颗粒，直到图片落地。
      s.progress = Math.min(1, s.progress + 0.055);
      if (drawn < FRAME_BUDGET) {
        drawSlot(s, now);
        drawn++;
      }
      i++;
    }
    if (slots.length) { raf = requestAnimationFrame(frame); }
  }

  function kick() {
    if (!raf && slots.length) { raf = requestAnimationFrame(frame); }
  }

  function makeCanvas(wrap) {
    var c = document.createElement('canvas');
    c.className = 'cover-gl';
    c.setAttribute('aria-hidden', 'true');
    var ctx = c.getContext('2d');
    if (!ctx) { return null; }
    return { canvas: c, ctx: ctx };
  }

  function slotFor(img) {
    var card = img.closest ? img.closest('.post-card') : null;
    var wrap = null;
    var full = img.closest ? img.closest('a, .shelf-cover') : null;
    if (!card && img.parentNode) { wrap = img.parentNode; }

    if (card && !full) { return null; }

    var made;
    if (card) {
      made = makeCanvas(card);
      if (!made) { return null; }
      // 封面画布插在链接里、img 之后：几何完全复用 .post-card .cover 的 60% 宽与遮罩。
      (full || card).appendChild(made.canvas);
    } else {
      // 正文插图：外层 span 按原图 width/height 算 aspect-ratio，零 CLS。
      var span = document.createElement('span');
      span.className = 'img-gl';
      var aw = parseInt(img.getAttribute('width') || '0', 10);
      var ah = parseInt(img.getAttribute('height') || '0', 10);
      if (aw > 0 && ah > 0) { span.style.aspectRatio = aw + ' / ' + ah; }
      img.parentNode.insertBefore(span, img);
      span.appendChild(img);
      made = makeCanvas(span);
      if (!made) { span.parentNode.insertBefore(img, span); span.parentNode.removeChild(span); return null; }
      made.canvas.removeAttribute('class');
      span.appendChild(made.canvas);
      wrap = span;
    }

    var box = made.canvas.getBoundingClientRect();
    var cssW = box.width || 0;
    var cssH = box.height || 0;
    if (!cssW || !cssH) {
      made.canvas.parentNode.removeChild(made.canvas);
      if (wrap && wrap.classList.contains('img-gl')) {
        wrap.parentNode.insertBefore(img, wrap);
        wrap.parentNode.removeChild(wrap);
      }
      return null;
    }
    made.canvas.width = Math.max(1, Math.round(cssW * dpr()));
    made.canvas.height = Math.max(1, Math.round(cssH * dpr()));

    return {
      img: img,
      canvas: made.canvas,
      ctx: made.ctx,
      card: card,
      wrap: wrap && wrap.classList.contains('img-gl') ? wrap : null,
      cssW: cssW,
      cssH: cssH,
      t0: performance.now ? performance.now() : Date.now(),
      progress: 0,
      ready: false,
      failed: false,
      closed: false
    };
  }

  function attach(img) {
    if (!img || img.getAttribute('data-gl-loader') === '1') { return; }
    img.setAttribute('data-gl-loader', '1');
    if (img.tagName !== 'IMG') { return; }

    var done = function () {
      var card = img.closest ? img.closest('.post-card') : null;
      if (card) { card.classList.add('is-cover-ready'); }
      // 图片已在浏览器缓存里（80ms 内就绪）：不启动闪烁动效，直接交还。
      // 这不是优化，是正确性：一张已经解码完的图，读者看到的第一帧就该是图。
      // The image is already decoded: skip the animation entirely.
      for (var i = 0; i < slots.length; i++) {
        if (slots[i].img === img) { slots[i].ready = true; kick(); return; }
      }
      if (card) { card.classList.add('is-cover-ready'); }
    };
    if (img.complete && img.naturalWidth > 0) {
      var card0 = img.closest ? img.closest('.post-card') : null;
      if (card0) { card0.classList.add('is-cover-ready'); }
      return;
    }
    img.addEventListener('load', done);
    img.addEventListener('error', function () { img.setAttribute('data-gl-loader-failed', '1'); done(); }, { once: true });
  }

  function scan() {
    if (!ensureGL()) { return; }
    var list = document.querySelectorAll('.post-card img.cover, .shelf-cover img, .post-body img');
    var cands = [];
    for (var i = 0; i < list.length; i++) {
      var img = list[i];
      if (cands.indexOf(img) < 0) { cands.push(img); }
    }
    for (var k = 0; k < cands.length; k++) {
      var im = cands[k];
      if (im.getAttribute('data-gl-loader') === '1') { continue; }
      attach(im);
      if (im.complete && im.naturalWidth > 0) { continue; }
      if (im.getAttribute('data-gl-loader-failed') === '1') { continue; }
      var s = slotFor(im);
      if (s) { slots.push(s); }
    }
    // IntersectionObserver：只画视口内的槽位。没有它，一个 40 篇文章的列表会在首帧给 40 张图
    // 同时开着 rAF —— 每一张都在算 1280×800 个片元的网点场。
    if (slots.length && window.IntersectionObserver) {
      try {
        var io = new IntersectionObserver(function (entries) {
          for (var j = 0; j < entries.length; j++) {
            var e = entries[j];
            for (var m = 0; m < slots.length; m++) {
              if (slots[m].canvas === e.target) {
                slots[m].visible = e.isIntersecting;
              }
            }
          }
        }, { rootMargin: '120px' });
        for (var n = 0; n < slots.length; n++) { io.observe(slots[n].canvas); }
      } catch (err) {}
    }
    kick();
  }

  var GRACE = CACHE_GRACE;
  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', function () { setTimeout(scan, GRACE); });
  } else {
    setTimeout(scan, GRACE);
  }
  // 站内导航（搜索面板、图谱面板里的图）会在首帧之后插入图片；一次 MutationObserver 覆盖它们，
  // 而不是让每个组件各自记得调用加载动效。
  if (window.MutationObserver) {
    try {
      var pending = 0;
      new MutationObserver(function () {
        if (pending) { return; }
        pending = setTimeout(function () { pending = 0; scan(); }, 400);
      }).observe(document.body, { childList: true, subtree: true });
    } catch (e) {}
  }
})();
`

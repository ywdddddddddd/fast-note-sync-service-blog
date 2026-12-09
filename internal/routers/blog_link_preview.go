package routers

import (
	"encoding/json"
	"html/template"
	"regexp"

	"github.com/haierkeys/fast-note-sync-service/internal/dto"
)

// Link preview assembly for the article page.
//
// The page already links to other articles; hovering one should say what is behind it. The data
// is collected here, at render time, and written into the document as a JSON island — see
// service.GetLinkPreviews for why this is not fetched on hover.
//
// 文章页的链接预览组装。
//
// 页面本身已经链接到其它文章；悬停其中一条应当说明它背后是什么。数据在这里、在渲染时收集，
// 并以 JSON 岛写入文档——为什么不在悬停时获取，见 service.GetLinkPreviews。

// blogLinkHrefRegex pulls the target out of an internal article link in the rendered body.
//
// It matches the href this service itself emits (`/blog/<uid>.<sid>-<hmac>`), so there is no
// guessing about link shapes written by hand. The fragment is part of the captured target on
// purpose: `/blog/<slug>#小节` and `/blog/<slug>` are two different previews — one describes the
// section the reader lands in, the other only the article — and dropping the fragment here would
// make the precise one impossible to build without another pass over the body.
//
// The slug parser (service.shareIDFromSlug) strips the fragment before parsing, so a captured
// `slug#anchor` still resolves to the right share.
//
// blogLinkHrefRegex 从已渲染正文里的内部文章链接中取出目标。
//
// 它匹配的是本服务自己输出的 href 形态（`/blog/<uid>.<sid>-<hmac>`），因此不需要猜测手写的
// 链接形态。片段刻意包含在被捕获的目标里：`/blog/<slug>#小节` 与 `/blog/<slug>` 是两种不同的
// 预览——一个描述读者落到的小节，另一个只描述文章——在这里丢掉片段，
// 就等于让精确的那种必须再扫一遍正文才能建出来。
//
// slug 解析器（service.shareIDFromSlug）在解析前会剥掉片段，因此捕获到的 `slug#anchor`
// 仍然解析到正确的分享。
var blogLinkHrefRegex = regexp.MustCompile(`href="/blog/(\d+\.\d+-[0-9a-fA-F]{4,}(?:#[^"]*)?)"`)

// blogPreviewMaxLinks bounds how many link targets a single page will resolve.
//
// The island must stay small enough to be worth inlining. A page that links to more than this
// many notes gets previews for the first ones it links to and plain links for the rest — the
// degradation is invisible and costs nothing.
//
// blogPreviewMaxLinks 限制单个页面解析多少个链接目标。
//
// 这块 JSON 必须小到值得内联。链接笔记数超过此值的页面，靠前的目标有预览、其余只是普通链接——
// 这种降级不可见，也不产生代价。
const blogPreviewMaxLinks = 40

// linkPreviewJSONFrom serialises an already-resolved preview map into the page's JSON island.
//
// An empty map still produces `{}` rather than an empty island. The template only emits the
// script when the island is non-empty, and the script is no longer only about hover cards: it also
// carries the cross-article trail capsule and the mobile bottom sheet, both of which must work on
// an article that happens to link nowhere. Emitting `{}` is what keeps that behaviour without
// touching the template, which belongs to another workstream.
//
// Every failure path returns an empty island rather than an error: a hover card is a convenience,
// and it must never be able to break the article it decorates.
//
// linkPreviewJSONFrom 把已解析的预览映射序列化为页面的 JSON 岛。
//
// 空映射仍然产出 `{}` 而不是空岛。模板只在岛非空时才输出脚本，而脚本已经不只是悬停卡片：
// 它还承载跨篇回溯胶囊与手机端底部预览卡，两者在一篇恰好没有外链的文章上也必须工作。
// 输出 `{}` 就是不动模板（那是另一条工作线的文件）而保住这个行为的办法。
//
// 所有失败路径都返回空岛而不是错误：悬停卡片是一种便利，它绝不能破坏它所装饰的文章。
func linkPreviewJSONFrom(previews map[string]*dto.BlogPreviewDTO) template.JS {
	if len(previews) == 0 {
		// json.Marshal escapes <, > and & by default, so the payload cannot close the surrounding
		// <script> element. That is the reason no manual escaping appears here.
		//
		// json.Marshal 默认转义 <、> 与 &，因此该载荷无法闭合外层的 <script> 元素。
		// 这就是这里没有手写转义的原因。
		return template.JS("{}")
	}
	payload, err := json.Marshal(previews)
	if err != nil {
		return template.JS("{}")
	}
	return template.JS(payload)
}

// blogLinkPreviewJS renders the hover card, the mobile section sheet and the back-trail capsule.
//
// Behaviour, in one place because the three pieces share the same island and the same link scan:
//
//   - Desktop (≥861px): hovering an internal link shows a card with the target's column, its title
//     plus `› #小节` when the link is a deep link, and that section's own opening lines.
//   - Mobile (≤860px, or any coarse pointer): the first tap on an in-body internal link is
//     intercepted and opens a bottom sheet with the same information plus a 44px 「前往该小节 →」
//     button. A second tap on the same link, or the button, navigates. The sheet closes on the
//     scrim, on 「关闭」, or on Escape — it never traps the reader.
//   - Both: an internal article link moves in the current tab whatever target attribute the server
//     stamped on it, and the click listener runs in the capture phase so the transition script's
//     "a body link opens its own tab" rule cannot claim the link first.
//   - Both: following an internal link pushes {fromUrl, fromTitle, scrollY, ts} onto a five-deep
//     sessionStorage stack, and the target page shows a translucent 「↩ 来自《原文章》· 返回原处」
//     capsule. Following it pops the entry, records the scroll offset, and the source page restores
//     that offset on load.
//
// No backticks appear below because this is a Go raw string. No JavaScript means the links still
// work (they are ordinary anchors) and reduced motion means everything appears without a
// transition.
//
// blogLinkPreviewJS 渲染悬停卡片、手机端小节预览卡与跨篇回溯胶囊。
//
// 行为写在一处，因为三块共用同一个数据岛与同一次链接扫描：
//
//   - 桌面端（≥861px）：悬停站内链接显示卡片，含目标栏目、标题（深链接时加 `› #小节`）
//     以及该小节自己的开头几行。
//   - 手机端（≤860px 或任意粗指针）：首次轻点正文内站内链接会被拦截，弹出底部预览卡，
//     信息相同，另有 44px 高的「前往该小节 →」。再次点击同一条链接或按该按钮才跳转。
//     点遮罩、「关闭」或按 Esc 收起——它绝不困住读者。
//   - 双端：站内文章链接一律在当前标签页移动，不论服务端给它盖了什么 target 属性；点击监听跑在
//     捕获阶段，因此转场脚本那条「正文链接开自己的标签」的规则抢不走它。
//   - 双端：通过站内链接跳转时把 {fromUrl, fromTitle, scrollY, ts} 压入五层深的 sessionStorage 栈，
//     目标页浮现半透明胶囊「↩ 来自《原文章》· 返回原处」。点击它会弹出栈顶、记下滚动位置，
//     源文章加载时再恢复那个位置。
//
// 下面没有反引号，因为这是 Go 原始字符串。没有 JavaScript 时链接照常工作（它们本来就是普通锚点），
// 减少动效时所有东西直接出现、没有过渡。
const blogLinkPreviewJS string = `(function(){
  'use strict';

  var island = document.getElementById('link-previews');
  var data = {};
  if (island) {
    try { data = JSON.parse(island.textContent || '{}') || {}; } catch (e) { data = {}; }
  }
  if (!data || typeof data !== 'object') { data = {}; }

  // MOBILE is the stylesheet's own breakpoint, not the negation of a min-width query. The two are
  // not identical at fractional viewport widths: at 860.5px (a zoomed page, a half-pixel ratio)
  // (min-width:861px) is false while (max-width:860px) is also false — so the old negation opened
  // the bottom sheet exactly where the CSS still drew the floating card. One query, one breakpoint.
  //
  // MOBILE 用的是样式表自己的断点，而不是把 min-width 查询取反。两者在小数视口宽度下并不等价：
  // 860.5px（页面缩放过、或设备像素比是半像素）时 (min-width:861px) 为假，而 (max-width:860px)
  // 同样为假——于是旧的取反写法正好在 CSS 仍画浮动卡的地方弹出底部抽屉。一个查询，一个断点。
  var MOBILE = window.matchMedia('(max-width: 860px)');
  // Coarse pointer, not (hover: none): a phone reports both, but a touchscreen laptop with a mouse
  // reports hover:hover and pointer:coarse — and that reader still expects a tap to preview rather
  // than to navigate away on the first touch.
  //
  // 粗指针，而不是 (hover: none)：手机两者都成立，而带鼠标的触屏笔记本报的是 hover:hover 配
  // pointer:coarse——那位读者同样期待第一次轻点先预览，而不是直接跳走。
  var COARSE = window.matchMedia('(pointer: coarse)');
  var STILL = window.matchMedia('(prefers-reduced-motion: reduce)');

  var TRAIL_KEY = 'fns_link_trail_v1';
  var RESTORE_KEY = 'fns_restore_scroll_v1';
  var TRAIL_TTL = 30 * 60 * 1000;
  var TRAIL_MAX = 5;

  // ── styles ───────────────────────────────────────────────────────────
  // Injected from here rather than added to blog_theme.go: the theme is another workstream's
  // file, and these rules are only meaningful together with this script.
  //
  // 样式从这里注入而不是加进 blog_theme.go：主题属于另一条工作线，
  // 而这些规则只有和本脚本在一起才有意义。
  function injectStyle() {
    if (document.getElementById('fns-lpreview-enh')) { return; }
    var css = [
      '.lpreview-sec{font-size:.625rem;letter-spacing:.09em;color:var(--muted-foreground);margin-bottom:.15rem}',
      '.lpreview-head{margin-top:.2rem;font-size:.75rem;font-weight:600;color:var(--foreground);line-height:1.4}',
      '.lpreview-ex{display:block;margin-top:.35rem;font-size:.75rem;line-height:1.6;color:var(--muted-foreground);',
      'display:-webkit-box;-webkit-line-clamp:3;-webkit-box-orient:vertical;overflow:hidden}',
      // 圆角、阴影、时长三项与主题的底部抽屉（.aside / .rail / .graph-panel 的移动端形态）
      // 完全同值：同一个手势（从底部升起一张卡）用两种速度、两种圆角，读者会读成「这张卡是别的东西」。
      '.lpreview.lpsheet{position:fixed;left:0;right:0;bottom:0;top:auto;width:auto;max-width:none;z-index:80;',
      'pointer-events:auto;padding:.9rem 1rem calc(.9rem + env(safe-area-inset-bottom));',
      'border:1px solid var(--border);border-bottom:0;border-radius:1.35rem 1.35rem 0 0;background:var(--card);',
      'box-shadow:0 -16px 48px rgba(0,0,0,.2);transform:translateY(102%);opacity:1;',
      'transition:transform .42s cubic-bezier(.22,1,.36,1)}',
      '.lpreview.lpsheet.is-in{transform:translateY(0)}',
      '.lpreview.lpsheet[hidden]{display:none}',
      // 遮罩必须基于 --foreground，不是黑色：亮色下它压暗，暗色下它提亮。
      // 硬编码的 24% 纯黑在 #1a1a1a 页面上等于没有遮罩，预览卡会看起来直接贴在正文上。
      '.lpsheet-scrim{position:fixed;left:0;right:0;top:0;bottom:0;z-index:79;',
      'background:color-mix(in srgb,var(--foreground) 26%,transparent);',
      'opacity:0;transition:opacity .2s ease}',
      '.lpsheet-scrim.is-in{opacity:1}',
      '.lpsheet-scrim[hidden]{display:none}',
      '.lpsheet-acts{display:flex;gap:.5rem;margin-top:.85rem}',
      '.lpsheet-btn{flex:1 1 auto;display:inline-flex;align-items:center;justify-content:center;',
      'min-height:44px;padding:.55rem .9rem;border-radius:.5rem;border:1px solid var(--border);',
      'background:var(--accent);color:var(--foreground);font:inherit;font-size:.8125rem;font-weight:600;',
      'text-decoration:none;cursor:pointer}',
      '.lpsheet-go{background:var(--primary);color:var(--primary-foreground);border-color:transparent}',
      // 位置：桌面贴底（那里没有胶囊），手机上抬到胶囊之上。
      // 胶囊是 bottom:1.05rem、高约 3rem 的一条药丸，而回溯胶囊原本也落在 1rem ——
      // 两者同一水平居中、同一高度带，而回溯胶囊 z-index 78 压在胶囊 59 之上：
      // 手机上它正好盖住底部五点胶囊的中间两格（漫游、问道），那两个入口点不到。
      '.lptrail{position:fixed;left:50%;transform:translateX(-50%);',
      'bottom:calc(1rem + env(safe-area-inset-bottom,0px));z-index:78;display:flex;align-items:center;',
      'padding:.2rem .2rem .2rem .8rem;border:1px solid var(--border);border-radius:999px;',
      'background:var(--card);box-shadow:0 10px 30px -10px #00000040;opacity:.95;max-width:92vw;',
      'transition:bottom .32s cubic-bezier(.22,1,.36,1)}',
      '.lptrail[hidden]{display:none}',
      '.lptrail-go{display:inline-flex;align-items:center;min-height:44px;padding:0 .4rem;',
      'font-size:.75rem;color:var(--foreground);text-decoration:none;white-space:nowrap;',
      'overflow:hidden;text-overflow:ellipsis}',
      '.lptrail-x{display:inline-flex;align-items:center;justify-content:center;min-width:44px;',
      'min-height:44px;border:0;background:transparent;color:var(--muted-foreground);',
      'font-size:1rem;line-height:1;cursor:pointer;border-radius:999px}',
      '@media (max-width:860px){.lpreview.lpsheet{display:block}}',
      // 5.2rem 而不是 4.6rem（= --fab-stack-2）：胶囊在 1.05rem 处、含边框高约 3.15rem，
      // 4.6rem 只给两者之间留下约 1.5px —— 实测上缘几乎贴在一起，读起来像同一条被切成两段的东西。
      // 5.2rem 让出约 11px 的清晰呼吸间隙，同时仍远低于正文可读区。
      // 胶囊自己下滚让位时（body.dock-hidden，由 blogDockAwayJS 写在 body 上），
      // 回溯胶囊跟着落到胶囊原来的位置 —— 两者永远不同时占同一块像素，
      // 而读者也不会看到一条悬在空中的胶囊。
      '@media (max-width:860px){',
      '.lptrail{bottom:calc(5.2rem + env(safe-area-inset-bottom,0px))}',
      'body.dock-hidden .lptrail{bottom:calc(1.05rem + env(safe-area-inset-bottom,0px))}}',
      '@media (prefers-reduced-motion:reduce){.lpreview.lpsheet,.lpsheet-scrim,.lptrail{transition:none}}',
      '@media print{.lpsheet,.lpsheet-scrim,.lptrail{display:none!important}}'
    ].join('');
    var el = document.createElement('style');
    el.id = 'fns-lpreview-enh';
    el.appendChild(document.createTextNode(css));
    (document.head || document.documentElement).appendChild(el);
  }

  // ── target parsing ───────────────────────────────────────────────────
  function targetOf(a) {
    var href = a.getAttribute('href') || '';
    if (href.indexOf('/blog/') !== 0) { return null; }
    var rest = href.slice('/blog/'.length);
    var bare = rest.split('#')[0];
    if (!bare) { return null; }
    var at = rest.indexOf('#');
    var hash = at >= 0 ? rest.slice(at + 1) : '';
    var decoded = hash;
    if (hash) { try { decoded = decodeURIComponent(hash); } catch (e) { decoded = hash; } }
    return { bare: bare, hash: hash, decoded: decoded };
  }

  function lookup(t) {
    if (!t) { return null; }
    if (t.decoded) {
      var exact = data[t.bare + '#' + t.decoded];
      if (!exact && t.hash && t.hash !== t.decoded) { exact = data[t.bare + '#' + t.hash]; }
      if (exact) { return exact; }
    }
    return data[t.bare] || null;
  }

  function labelFor(item, t) {
    var title = (item && item.title) || '';
    if (!title) { return ''; }
    if (item && item.heading) { return title + ' › #' + item.heading; }
    if (t && t.decoded) { return title + ' › #' + t.decoded; }
    return title;
  }

  // ── desktop card ─────────────────────────────────────────────────────
  var card = null, hideTimer = null, showTimer = null, current = null;

  function build() {
    card = document.createElement('div');
    card.className = 'lpreview';
    card.setAttribute('role', 'tooltip');
    card.hidden = true;
    card.innerHTML =
      '<div class="lpreview-sec"></div>' +
      '<div class="lpreview-title"></div>' +
      '<div class="lpreview-ex"></div>' +
      '<div class="lpreview-path"></div>';
    document.body.appendChild(card);
  }

  // fill writes one preview into a card or a sheet. Every lookup is guarded: the desktop card and
  // the bottom sheet are two different HTML fragments, and a class that exists in one but not the
  // other used to throw right here — a null .lpreview-path in the sheet killed the whole click, so
  // the sheet never opened. A missing node must cost one line of the preview, never the
  // interaction.
  //
  // The title also has a last resort: when the island has no entry for the target (an unpublished
  // note, a link the resolver skipped), the link's own text is a better label than an empty card,
  // and 站内文章 is better than nothing at all.
  //
  // fill 把一条预览写进卡片或预览卡。每次查询都带守卫：桌面卡片与底部预览卡是两段不同的 HTML，
  // 某个 class 只存在于其中一段时，这里曾经抛错——预览卡里 .lpreview-path 为 null 直接掐掉了
  // 整次点击，卡片根本没弹出来。缺少一个节点只该让预览少一行，绝不该让交互失败。
  //
  // 标题还有最后一道兜底：数据岛里没有这条链接的条目时（未发布的笔记、解析器跳过的链接），
  // 链接自身的文字也比一张空卡片好，而「站内文章」又比什么都没有好。
  function fill(el, item, t, anchor) {
    if (!el) { return; }
    var sec = (item && item.section) || '';
    var secEl = el.querySelector('.lpreview-sec');
    if (secEl) { secEl.textContent = sec; secEl.hidden = !sec; }

    var title = labelFor(item, t);
    if (!title) {
      title = (anchor && anchor.textContent ? anchor.textContent.trim() : '') || '站内文章';
    }
    var titleEl = el.querySelector('.lpreview-title');
    if (titleEl) { titleEl.textContent = title; }

    var ex = (item && item.excerpt) || '';
    var exEl = el.querySelector('.lpreview-ex');
    if (exEl) { exEl.textContent = ex; exEl.hidden = !ex; }

    var meta = (item && item.path) || '';
    if (!ex && item && item.vault) { meta = item.vault + (meta ? ' · ' + meta : ''); }
    var metaEl = el.querySelector('.lpreview-path');
    if (metaEl) { metaEl.textContent = ex ? '' : meta; metaEl.hidden = !!ex; }
  }

  function position(anchor) {
    var r = anchor.getBoundingClientRect();
    var cw = card.offsetWidth || 320;
    var ch = card.offsetHeight || 96;
    var margin = 10;

    // Below the link by default; above it when there is no room, which is what keeps a link in
    // the last paragraph from pushing the card off the bottom of the viewport.
    //
    // 默认在链接下方；空间不足时放到上方——这让最后一段里的链接不会把卡片推出视口底部。
    var top = r.bottom + margin;
    if (top + ch > window.innerHeight - margin) {
      top = r.top - ch - margin;
    }
    if (top < margin) { top = margin; }

    var left = r.left;
    if (left + cw > window.innerWidth - margin) {
      left = window.innerWidth - cw - margin;
    }
    if (left < margin) { left = margin; }

    card.style.top = Math.round(top + window.scrollY) + 'px';
    card.style.left = Math.round(left + window.scrollX) + 'px';
  }

  function show(anchor, item, t) {
    if (MOBILE.matches || COARSE.matches) { return; }
    if (!card) { build(); }
    if (showTimer) { clearTimeout(showTimer); }
    if (hideTimer) { clearTimeout(hideTimer); hideTimer = null; }

    fill(card, item, t, anchor);
    current = anchor;
    // A short delay keeps a card from flashing as the pointer crosses a paragraph of links.
    // 短暂延迟避免指针扫过一整段链接时卡片不断闪出。
    showTimer = setTimeout(function() {
      showTimer = null;
      if (current !== anchor) { return; }
      card.hidden = false;
      position(anchor);
      if (!STILL.matches) {
        card.classList.remove('is-in');
        void card.offsetWidth;
        card.classList.add('is-in');
      }
    }, 90);
  }

  function hide(immediate) {
    if (showTimer) { clearTimeout(showTimer); showTimer = null; }
    if (!card || card.hidden) { return; }
    var doHide = function() {
      if (!card.hidden) {
        card.hidden = true;
        card.classList.remove('is-in');
      }
    };
    if (immediate || STILL.matches) { doHide(); return; }
    hideTimer = setTimeout(doHide, 80);
  }

  document.addEventListener('mouseover', function(e) {
    var a = e.target && e.target.closest ? e.target.closest('a[href^="/blog/"]') : null;
    if (!a) { return; }
    var t = targetOf(a);
    // A link with no entry is not a failure: it points at an unpublished or unknown note, and
    // the correct behaviour is to show nothing at all.
    //
    // 没有条目的链接不是失败：它指向未发布或未知的笔记，正确行为是什么都不显示。
    var item = lookup(t);
    if (!item) { return; }
    show(a, item, t);
  });

  document.addEventListener('mouseout', function(e) {
    var a = e.target && e.target.closest ? e.target.closest('a[href^="/blog/"]') : null;
    if (a) { hide(false); }
  });

  // Scrolling or resizing invalidates the card's coordinates; hiding is simpler and more honest
  // than chasing the anchor.
  // 滚动或缩放会让卡片的坐标失效；隐藏比追着锚点跑更简单也更诚实。
  window.addEventListener('scroll', function() { hide(true); }, { passive: true });
  window.addEventListener('resize', function() { hide(true); });
  if (MOBILE.addEventListener) {
    MOBILE.addEventListener('change', function(e) { if (e.matches) { hide(true); } });
  }

  // ── mobile sheet ─────────────────────────────────────────────────────
  var sheet = null, scrim = null, sheetAnchor = null;

  function buildSheet() {
    if (sheet) { return; }
    scrim = document.createElement('div');
    scrim.className = 'lpsheet-scrim';
    scrim.hidden = true;
    scrim.addEventListener('click', function() { closeSheet(); });
    document.body.appendChild(scrim);

    sheet = document.createElement('div');
    sheet.className = 'lpreview lpsheet';
    sheet.setAttribute('role', 'dialog');
    sheet.setAttribute('aria-modal', 'true');
    sheet.hidden = true;
    // The sheet carries the same four blocks as the desktop card. .lpreview-path is not optional:
    // fill() writes the target's vault/path there, and when this fragment omitted it the lookup
    // returned null and the assignment threw, so the sheet never opened at all.
    //
    // 预览卡与桌面卡片承载同样的四块内容。.lpreview-path 不是可选项：fill() 把目标的库/路径写进
    // 那里，而这段 HTML 漏掉它时查询返回 null、赋值抛错，预览卡于是根本弹不出来。
    sheet.innerHTML =
      '<div class="lpreview-sec"></div>' +
      '<div class="lpreview-title"></div>' +
      '<div class="lpreview-ex"></div>' +
      '<div class="lpreview-path"></div>' +
      '<div class="lpsheet-acts">' +
        '<a class="lpsheet-btn lpsheet-go" href="#"></a>' +
        '<button type="button" class="lpsheet-btn lpsheet-close">关闭</button>' +
      '</div>';
    document.body.appendChild(sheet);

    sheet.querySelector('.lpsheet-close').addEventListener('click', function() { closeSheet(); });
    // The sheet's own 「前往该小节 →」. preventDefault is what keeps the move in this tab: the href
    // is an ordinary /blog/ link, and the transition script in <head> would otherwise open it in a
    // new tab — a tab with an empty trail stack, which is the bug this path exists to avoid.
    // navigate() writes the trail entry first and then moves.
    //
    // 预览卡自己的「前往该小节 →」。preventDefault 是它留在同一标签页的原因：href 是普通的
    // /blog/ 链接，否则 <head> 里的转场脚本会把它开进新标签——一个回溯栈为空的新标签，
    // 正是这条路径要避免的 bug。navigate() 先写回溯记录，再移动。
    sheet.querySelector('.lpsheet-go').addEventListener('click', function(ev) {
      ev.preventDefault();
      var a = sheetAnchor;
      closeSheet();
      if (a) { navigate(a); }
    });
  }

  function openSheet(a, item, t) {
    buildSheet();
    sheetAnchor = a;
    fill(sheet, item, t, a);
    var go = sheet.querySelector('.lpsheet-go');
    go.textContent = t && t.decoded ? '前往该小节 →' : '前往这篇文章 →';
    go.setAttribute('href', a.getAttribute('href') || '#');
    scrim.hidden = false;
    sheet.hidden = false;
    void sheet.offsetWidth;
    scrim.classList.add('is-in');
    sheet.classList.add('is-in');
  }

  function closeSheet() {
    if (!sheet || sheet.hidden) { return; }
    sheet.classList.remove('is-in');
    scrim.classList.remove('is-in');
    sheetAnchor = null;
    var done = function() { sheet.hidden = true; scrim.hidden = true; };
    if (STILL.matches) { done(); return; }
    // 420ms = 上面那条 transform 的时长。写成 240（旧时长）时，卡片会在升到一半时
    // 被 display:none 掐掉，读者看到的是「卡住然后消失」，而不是一次升起。
    setTimeout(done, 420);
  }

  document.addEventListener('keydown', function(ev) {
    if (ev.key === 'Escape' || ev.keyCode === 27) { closeSheet(); }
  });

  // ── trail ────────────────────────────────────────────────────────────
  function here() {
    return location.pathname + location.search + location.hash;
  }

  function readTrail() {
    var list;
    try { list = JSON.parse(sessionStorage.getItem(TRAIL_KEY) || '[]'); } catch (e) { return []; }
    if (!list || typeof list.length !== 'number') { return []; }
    var now = Date.now(), out = [];
    for (var i = 0; i < list.length; i++) {
      var it = list[i];
      if (it && it.fromUrl && it.ts && now - it.ts < TRAIL_TTL) { out.push(it); }
    }
    return out;
  }

  function writeTrail(list) {
    try { sessionStorage.setItem(TRAIL_KEY, JSON.stringify(list.slice(-TRAIL_MAX))); } catch (e) {}
  }

  function remember() {
    var list = readTrail();
    list.push({
      fromUrl: here(),
      fromTitle: document.title,
      scrollY: Math.round(window.scrollY || 0),
      ts: Date.now()
    });
    writeTrail(list);
  }

  function navigate(a) {
    remember();
    window.location.href = a.href;
  }

  function trailTitle(raw) {
    var s = String(raw || '');
    var cut = s.indexOf(' · ');
    if (cut > 0) { s = s.slice(0, cut); }
    return s || '上一页';
  }

  function showTrail() {
    var list = readTrail();
    if (!list.length) { return; }
    var top = list[list.length - 1];
    if (!top || top.fromUrl === here()) { return; }

    var bar = document.createElement('div');
    bar.className = 'lptrail';
    bar.setAttribute('role', 'status');

    var go = document.createElement('a');
    go.className = 'lptrail-go';
    go.setAttribute('href', top.fromUrl);
    go.textContent = '↩ 来自《' + trailTitle(top.fromTitle) + '》· 返回原处';
    go.addEventListener('click', function(ev) {
      ev.preventDefault();
      var cur = readTrail();
      var last = cur.length ? cur[cur.length - 1] : null;
      if (!last) { return; }
      cur.pop();
      writeTrail(cur);
      try {
        sessionStorage.setItem(RESTORE_KEY, JSON.stringify({
          url: last.fromUrl, scrollY: last.scrollY || 0, ts: Date.now()
        }));
      } catch (e) {}
      window.location.href = last.fromUrl;
    });

    var x = document.createElement('button');
    x.type = 'button';
    x.className = 'lptrail-x';
    x.setAttribute('aria-label', '关闭返回提示');
    x.textContent = '×';
    x.addEventListener('click', function() {
      var cur = readTrail();
      cur.pop();
      writeTrail(cur);
      if (bar.parentNode) { bar.parentNode.removeChild(bar); }
    });

    bar.appendChild(go);
    bar.appendChild(x);
    document.body.appendChild(bar);
  }

  function restoreScroll() {
    var raw;
    try { raw = sessionStorage.getItem(RESTORE_KEY); } catch (e) { return; }
    if (!raw) { return; }
    var rec;
    try { rec = JSON.parse(raw); } catch (e) { return; }
    if (!rec || !rec.url || rec.url !== here()) { return; }
    try { sessionStorage.removeItem(RESTORE_KEY); } catch (e) {}
    try { if ('scrollRestoration' in history) { history.scrollRestoration = 'manual'; } } catch (e) {}
    var y = Math.max(0, rec.scrollY || 0);
    var jump = function() { window.scrollTo(0, y); };
    if (document.readyState === 'complete') { jump(); }
    else { window.addEventListener('load', jump); }
    setTimeout(jump, 120);
  }

  // ── click routing ────────────────────────────────────────────────────
  // Capture, not bubble, and that is the whole fix. The transition script is injected from <head>
  // and registers its own document click listener while the head is parsed — before this script
  // exists. Its rule is "a link in the article opens its own tab", and it calls preventDefault
  // before this handler would ever run, so a bubble-phase listener here only ever saw an event
  // that was already spoken for. That is how every in-body wikilink bypassed the mobile sheet and
  // the back-trail capsule. Capturing first makes this handler the one that decides where an
  // internal article link goes; the transition script's own ev.defaultPrevented guard then
  // stands down, because that guard is checked at the top of its listener.
  //
  // 用捕获阶段而不是冒泡，这就是修复本身。转场脚本从 <head> 注入，在解析 head 时就注册了自己的
  // document 点击监听——比本脚本早得多。它的规则是「文章里的链接开自己的标签」，并且会在本处理器
  // 运行之前就 preventDefault，所以这里的冒泡监听永远只能看到一个已经被别人认领的事件。
  // 正文里每条双链绕过手机端预览卡与回溯胶囊，就是这么发生的。先捕获，就由本处理器决定站内文章
  // 链接的去向；转场脚本自己的 ev.defaultPrevented 守卫随后让位，因为那条守卫就在它监听器的开头。
  document.addEventListener('click', function(ev) {
    if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) { return; }
    var a = ev.target && ev.target.closest ? ev.target.closest('a[href^="/blog/"]') : null;
    if (!a) { return; }
    // No target check here. The server may stamp target="_blank" on an in-body link, and a reader
    // who taps a link inside the article still wants the preview first and the trail afterwards;
    // honouring the attribute would open a fresh tab with an empty trail and skip both. Cmd/Ctrl
    // click and the middle button above are how a reader asks for a new tab on purpose.
    //
    // 这里不检查 target。服务端可能给正文链接盖上 target="_blank"，而轻点文章里一条链接的读者
    // 仍然要先看到预览、跳转之后要能回溯；照办这个属性只会开一个回溯栈为空的新标签，两样都跳过。
    // 上面的 Cmd/Ctrl 点击与中键，才是读者有意要新标签的方式。
    if (a.hasAttribute('download')) { return; }
    // Only the article body is intercepted. The sidebar, the top bar and the pager are navigation
    // furniture: a reader tapping 「全部笔记」 wants to go there, not to preview it.
    //
    // 只拦截正文。侧栏、顶栏与分页器是导航家具：读者点「全部笔记」就是想去那里，不是想预览它。
    if (!a.closest('.post-body')) { return; }
    var t = targetOf(a);
    if (!t) { return; }
    var item = lookup(t);
    // The same pair the sheet's own CSS breakpoint uses: a narrow viewport (the stylesheet is in
    // its ≤860px track) or a coarse pointer (a finger, whatever the width).
    //
    // 与底部抽屉样式表断点同一对条件：窄视口（样式表正处在 ≤860px 那一轨）或粗指针（手指，宽度不论）。
    var touch = MOBILE.matches || COARSE.matches;
    if (!touch) {
      // Desktop navigates in this tab, and the trail is written before the move: the target page
      // can only offer the way back if this page recorded where it came from. Letting the browser
      // perform the navigation instead is what made target="_blank" able to skip the record.
      //
      // 桌面端在本标签页跳转，回溯记录在移动之前写好：只有本页记下了来处，目标页才提供得了回去的路。
      // 把导航交给浏览器，正是 target="_blank" 得以跳过这条记录的原因。
      ev.preventDefault();
      navigate(a);
      return;
    }
    if (sheetAnchor === a) { ev.preventDefault(); navigate(a); return; }
    ev.preventDefault();
    openSheet(a, item, t);
  }, true);

  injectStyle();
  restoreScroll();
  showTrail();
})();`

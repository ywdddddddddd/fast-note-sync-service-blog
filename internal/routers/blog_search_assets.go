package routers

// Whole-site search front-end: the styles shared by the results page and the Spotlight panel, and
// the panel itself.
//
// Why one stylesheet for both: the panel and the page render the same rows — section, title,
// `#section`, highlighted excerpt. Two copies of that CSS is how the panel and the page end up
// disagreeing about what a hit looks like, which is the one thing a reader compares directly.
//
// 全站搜索前端：结果页与 Spotlight 浮窗共用的样式，以及浮窗本身。
//
// 为什么两者共用一份样式：浮窗与结果页渲染的是同一种行——栏目、标题、`#小节`、高亮摘录。
// 两份 CSS 正是「浮窗与结果页对一条命中的长相产生分歧」的原因，而那是读者唯一会直接对比的东西。

// blogSearchCSS is written against the theme's own custom properties, never against literal
// colours.
//
// The variable names were read out of blog_theme.go rather than guessed: the palette is
// --background / --foreground / --card / --muted / --muted-foreground / --border / --primary /
// --primary-foreground / --accent, and the dark scheme is a separate rule set on
// `html:not(.light)`. Using those means day/night switching needs no work here at all — the panel
// simply inherits whatever the page already resolved.
//
// blogSearchCSS 只使用主题自己的自定义属性，绝不写死颜色。
//
// 变量名是从 blog_theme.go 里读出来的，不是猜的：调色板是
// --background / --foreground / --card / --muted / --muted-foreground / --border / --primary /
// --primary-foreground / --accent，而暗色是 `html:not(.light)` 上的另一套规则。
// 用这些变量意味着日夜切换在这里不需要任何额外工作——浮窗直接继承页面已经解析好的值。
const blogSearchCSS = `
/* ── 结果页 ───────────────────────────────────────────────────────────── */
.search-form{display:flex;gap:.5rem;margin:0 0 1rem}
.search-input{
  flex:1 1 auto;min-width:0;min-height:44px;padding:.6rem .9rem;
  border:1px solid var(--border);border-radius:var(--radius);
  background:var(--card);color:var(--foreground);font:inherit;font-size:.9375rem;
  transition:border-color .18s ease,box-shadow .18s ease;
}
.search-input::placeholder{color:var(--muted-foreground)}
.search-input:focus{outline:none;border-color:var(--primary);
  box-shadow:0 0 0 3px color-mix(in srgb,var(--primary) 12%,transparent)}
.search-go{
  min-height:44px;padding:0 1.1rem;border:1px solid var(--border);border-radius:var(--radius);
  background:var(--primary);color:var(--primary-foreground);font:inherit;font-size:.875rem;
  font-weight:600;cursor:pointer;transition:opacity .18s ease,transform .18s ease;
}
.search-go:hover{opacity:.88}
.search-go:active{transform:scale(.98)}

.search-filters{display:flex;flex-wrap:wrap;gap:.4rem;margin:0 0 1.25rem}
.search-chip{
  display:inline-flex;align-items:center;gap:.35rem;min-height:34px;padding:.3rem .7rem;
  border:1px solid var(--border);border-radius:999px;
  background:color-mix(in srgb,var(--muted) 45%,transparent);
  color:var(--foreground);font-size:.8125rem;text-decoration:none;
  transition:border-color .18s ease,background .18s ease,color .18s ease;
}
/* 选中 = 淡染，不是实心填充。
   全站「选中」只有一种语言：.nav-item.on 与 .toc a.on 都是「主色 5–8% 的底 + 主色边框」，
   没有一处实心块。搜索筛选块曾经是唯一一枚实心黑药丸，在一行浅色药丸里像一个洞。
   文字保持 --foreground 而不是 --primary-foreground：淡染底上的反白文字在浅色模式下等于不可见。 */
.search-chip:hover{border-color:var(--primary)}
.search-chip.is-on{background:color-mix(in srgb,var(--primary) 8%,transparent);
  border-color:color-mix(in srgb,var(--primary) 45%,transparent);color:var(--foreground)}
.search-chip-n{font-size:.6875rem;color:var(--muted-foreground);font-variant-numeric:tabular-nums}

.search-list{list-style:none;margin:0;padding:0;display:flex;flex-direction:column;gap:.5rem}
.search-hit{margin:0}
.search-hit-link{
  display:flex;flex-direction:column;gap:.35rem;padding:.85rem 1rem;
  /* 1rem 是卡片刻度（.card / .panel / .post-card 都是 16px）。--radius 是控件刻度 8px，
     用在这里会让结果卡比全站任何一张卡都锐一半。 */
  border:1px solid var(--border);border-radius:1rem;background:var(--card);
  text-decoration:none;color:inherit;
  transition:border-color .18s ease,transform .18s ease,background .18s ease;
}
.search-hit-link:hover{border-color:var(--primary);transform:translateY(-1px)}
.search-hit-top{display:flex;align-items:baseline;flex-wrap:wrap;gap:.45rem;min-width:0}
.search-hit-sec{
  flex:0 0 auto;padding:.05rem .45rem;border-radius:.35rem;
  background:color-mix(in srgb,var(--muted) 70%,transparent);
  color:var(--muted-foreground);font-size:.6875rem;font-weight:600;letter-spacing:.02em;
}
.search-hit-title{font-size:.9375rem;font-weight:700;line-height:1.5}
.search-hit-sep{color:var(--muted-foreground);font-size:.8125rem}
.search-hit-head{font-size:.8125rem;color:var(--muted-foreground);font-weight:600}
.search-hit-snip{
  display:block;font-size:.8125rem;line-height:1.75;color:var(--muted-foreground);
  overflow:hidden;text-overflow:ellipsis;
}
/* <mark> 只有一种颜色：正是主题在 blog_theme.go 里写明的「唯一允许使用黄色的位置」。
   同一个语义元素在正文是暖黄、在搜索是主色淡染，是读者最容易发现的那种不一致。
   浅色用主题原值（.post-body mark 的 55% 暖黄）；三条暗色到达路径
   （显式 dark、显式 light、跟随系统）里压成暗底高对比的暖琥珀淡染。 */
.search-hit-snip mark,.sp-hit-snip mark{
  padding:0 .12em;border-radius:.2rem;
  background:color-mix(in srgb,#f5d76e 55%,transparent);
  color:inherit;font-weight:600;
}
html.dark .search-hit-snip mark,html.dark .sp-hit-snip mark{
  background:color-mix(in srgb,#f5d76e 28%,transparent);color:var(--foreground);
}
html.light .search-hit-snip mark,html.light .sp-hit-snip mark{
  background:color-mix(in srgb,#f5d76e 55%,transparent);color:inherit;
}
@media (prefers-color-scheme:dark){
  html:not(.light) .search-hit-snip mark,html:not(.light) .sp-hit-snip mark{
    background:color-mix(in srgb,#f5d76e 28%,transparent);color:var(--foreground);
  }
}
.search-hit-path{font-size:.6875rem;color:var(--muted-foreground);opacity:.85}

.search-empty{padding:2.5rem 0;text-align:center}
.search-empty-t{margin:0 0 .5rem;font-size:.9375rem;font-weight:600}
.search-empty-x{margin:0 0 1rem;font-size:.8125rem;color:var(--muted-foreground);line-height:1.9}
.search-empty-x kbd{
  display:inline-block;min-width:1.35rem;padding:.05rem .3rem;margin:0 .1rem;
  border:1px solid var(--border);border-radius:.3rem;background:var(--muted);
  font-family:inherit;font-size:.75rem;text-align:center;
}
.search-samples{display:flex;flex-wrap:wrap;gap:.4rem;justify-content:center}
.search-tips{list-style:none;margin:0;padding:0;display:flex;flex-direction:column;gap:.5rem;
  font-size:.8125rem;color:var(--muted-foreground);line-height:1.8}

/* 窄屏热区：筛选芯片在手机上是指尖唯一能点的东西，34px 低于 44px 下界。
   输入框与搜索键已经是 44px，这里只补芯片。 */
@media (max-width:860px){
  .search-chip{min-height:44px}
}

/* ── Spotlight 浮窗 ──────────────────────────────────────────────────── */
.sp-root{position:fixed;inset:0;z-index:80;display:none}
.sp-root.is-open{display:block}
/* 遮罩基色是 --foreground，不是黑色。
   全站遮罩（.fns-scrim 26% / .ask-backdrop 22% / .graph-backdrop 34% / .feed-pop-wrap 34%）
   全部基于 --foreground：亮色下它是深褐→压暗，暗色下它是暖白→**提亮**。
   这正是「压下去」在两套主题下都成立的方式；而纯黑 34% 叠在 #1a1a1a 上≈#111，
   与页面底色几乎不可分，浮窗看起来没有遮罩。 */
.sp-veil{position:absolute;inset:0;background:color-mix(in srgb,var(--foreground) 34%,transparent);
  opacity:0;transition:opacity .22s ease;backdrop-filter:blur(2px)}
.sp-root.is-in .sp-veil{opacity:1}
/* 与 .graph-panel / .ask-panel（--ask-r）同一档浮层：圆角 1.15rem、纯 var(--card)、
   同一枚阴影。这两个面板都不做毛玻璃（只有贴底/贴视口的常驻件才做），
   而 14px 落在圆角刻度的任何一档之外。 */
.sp-panel{
  position:absolute;left:50%;top:12vh;transform:translate(-50%,-8px) scale(.99);
  width:min(640px,calc(100vw - 2rem));max-height:min(72vh,34rem);
  display:flex;flex-direction:column;overflow:hidden;
  border:1px solid var(--border);border-radius:1.15rem;
  background:var(--card);
  box-shadow:0 24px 70px rgba(0,0,0,.22);
  opacity:0;transition:opacity .22s ease,transform .3s cubic-bezier(.22,1,.36,1);
}
.sp-root.is-in .sp-panel{opacity:1;transform:translate(-50%,0) scale(1)}
.sp-head{display:flex;align-items:center;gap:.6rem;padding:.7rem .9rem;
  border-bottom:1px solid var(--border)}
.sp-ico{flex:0 0 1rem;width:1rem;height:1rem;color:var(--muted-foreground)}
.sp-ico svg{width:100%;height:100%}
.sp-input{
  flex:1 1 auto;min-width:0;min-height:44px;padding:.35rem 0;
  border:0;background:transparent;color:var(--foreground);font:inherit;font-size:1rem;
  outline:none;
}
.sp-input::placeholder{color:var(--muted-foreground)}
.sp-esc{
  flex:0 0 auto;min-width:44px;min-height:44px;display:inline-flex;align-items:center;justify-content:center;
  border:0;border-radius:.5rem;background:transparent;color:var(--muted-foreground);
  font:inherit;font-size:.6875rem;cursor:pointer;transition:background .16s ease,color .16s ease;
}
.sp-esc:hover{background:var(--accent);color:var(--foreground)}
.sp-body{flex:1 1 auto;min-height:0;overflow-y:auto;overflow-x:hidden;overscroll-behavior:contain;
  padding:.35rem;scrollbar-width:thin}
/* 结果列表：任何横向溢出都在这里截断。
   横向滚动条出现在「长标题 + 长小节标题」同时命中的那一行：.sp-hit-top 是 flex 行，
   而 .sp-hit-title 的 min-width 默认是 auto（内容宽度），nowrap 的标题因此撑破了面板。 */
.sp-list{list-style:none;margin:0;padding:0;max-width:100%;overflow-x:hidden}
.sp-hit{
  display:flex;flex-direction:column;gap:.2rem;padding:.6rem .7rem;border-radius:.6rem;
  cursor:pointer;text-decoration:none;color:inherit;min-width:0;max-width:100%;box-sizing:border-box;
}
.sp-hit.is-on{background:color-mix(in srgb,var(--muted) 80%,transparent)}
.sp-hit-top{display:flex;align-items:baseline;gap:.4rem;min-width:0;max-width:100%}
.sp-hit-sec{
  flex:0 0 auto;padding:.02rem .38rem;border-radius:.3rem;
  background:color-mix(in srgb,var(--muted) 80%,transparent);
  color:var(--muted-foreground);font-size:.625rem;font-weight:600;
}
/* flex:1 1 auto + min-width:0：标题是这一行里唯一该被压缩的东西。
   少了 min-width:0，弹性项的自动最小尺寸等于整条标题的宽度，ellipsis 永远不会出现。 */
.sp-hit-title{flex:1 1 auto;min-width:0;font-size:.875rem;font-weight:600;line-height:1.55;
  overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
/* 小节标题（› #xxx）也要能被压缩：它是 nowrap 文本，一条长标题就足以把它推出面板右缘。 */
.sp-hit-head{flex:0 1 auto;min-width:0;max-width:50%;overflow:hidden;text-overflow:ellipsis;
  white-space:nowrap;font-size:.75rem;color:var(--muted-foreground)}
.sp-hit-snip{
  display:block;max-width:100%;font-size:.75rem;line-height:1.7;color:var(--muted-foreground);
  overflow:hidden;text-overflow:ellipsis;white-space:nowrap;overflow-wrap:anywhere;
}
.sp-hit-path{max-width:100%;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;
  font-size:.625rem;color:var(--muted-foreground);opacity:.8}
.sp-state{padding:1.5rem .9rem;text-align:center;font-size:.8125rem;color:var(--muted-foreground);
  line-height:1.9}
.sp-state b{display:block;margin-bottom:.35rem;font-size:.875rem;color:var(--foreground)}
.sp-state kbd{
  display:inline-block;min-width:1.3rem;padding:.02rem .28rem;margin:0 .08rem;
  border:1px solid var(--border);border-radius:.28rem;background:var(--muted);
  font-family:inherit;font-size:.6875rem;text-align:center;
}
.sp-foot{
  display:flex;align-items:center;gap:.5rem;padding:.55rem .85rem;
  border-top:1px solid var(--border);background:color-mix(in srgb,var(--muted) 30%,transparent);
  font-size:.6875rem;color:var(--muted-foreground);
}
.sp-foot-keys{display:flex;gap:.3rem;flex-wrap:wrap}
.sp-foot-keys span{display:inline-flex;align-items:center;gap:.15rem}
.sp-foot-keys kbd{
  display:inline-block;min-width:1.15rem;padding:0 .24rem;
  border:1px solid var(--border);border-radius:.25rem;background:var(--card);
  font-family:inherit;font-size:.625rem;text-align:center;line-height:1.6;
}
.sp-all{
  /* 44px 热区，手法与主题一致（blog_theme.go:1074-1102）：
     只扩大命中区，不改布局——伪元素从盒子里向外撑出一圈，透明、不占布局，视觉零变化。
     它是页脚里的一枚文字链接，与主题的 .footer a 同类，因此与它们用同一个手法，而不是
     把盒子本身撑高：真盒子会把这个 37px 的页脚撑到 62px，而 44px 是手指的下界，不是文字尺寸。 */
  position:relative;
  margin-left:auto;display:inline-flex;align-items:center;min-height:32px;padding:0 .55rem;
  border-radius:.4rem;color:var(--primary);font-weight:600;text-decoration:none;
  transition:background .16s ease;
}
.sp-all::after{
  content:"";position:absolute;left:-6px;right:-6px;top:50%;height:44px;transform:translateY(-50%);
}
.sp-all:hover{background:var(--accent)}

/* 移动端：贴合视口顶部的全宽面板。
   ≤860px 时不居中悬浮而是铺满宽度并贴顶——手指够不到屏幕中段，而软键盘会把
   居中的浮窗顶到看不见的地方。高度由 JS 按 visualViewport 写入，这里只给兜底。
   上圆角与 .ask-panel 移动端同为 1.25rem 1.25rem 0 0：两个全屏浮层不能一个方角一个圆角。 */
@media (max-width:860px){
  .sp-panel{
    left:0;right:0;top:0;width:100%;max-height:none;height:100%;
    transform:translateY(-10px);border-radius:1.25rem 1.25rem 0 0;border-left:0;border-right:0;
    background:var(--card);
  }
  .sp-root.is-in .sp-panel{transform:none}
  .sp-body{padding:.25rem}
  .sp-hit{padding:.7rem .6rem}
  .sp-hit-title{font-size:.9375rem}
  .sp-hit-snip{white-space:normal;display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical}
  .sp-foot{padding:.5rem .7rem}
}
/* 降级用 transition:none / animation:none，绝不用 duration:0：
   后者会让元素在起点停住一小会儿，那一下空白本身就是一次闪烁。
   结果页与浮窗的每一个过渡都在这里成组列出，而不是只关掉面板那一个。 */
@media (prefers-reduced-motion:reduce){
  .sp-panel,.sp-veil,.sp-hit,.sp-all,.sp-esc,
  .search-input,.search-go,.search-chip,.search-hit-link{transition:none;animation:none}
  .search-go:active,.search-hit-link:hover{transform:none}
}
`

// blogSearchScript is the Spotlight panel.
//
// Design notes:
//   - It mounts itself. The top bar only renders `[data-search-trigger]` and the script tag, so a
//     page that forgets one of them still gets the other half's behaviour instead of a dead button.
//   - It never touches blog_theme.go. Every colour comes from the variables the page already
//     resolved, which is what makes day/night switching free.
//   - The three-way mutual exclusion (graph / Q&A / drawer) is an event, not a shared variable:
//     three scripts cannot agree on load order, but they can all hear `fns:panel-open`.
//
// blogSearchScript 是 Spotlight 浮窗。
//
// 设计要点：
//   - 它自己挂载。顶栏只渲染 `[data-search-trigger]` 与脚本标签，因此漏掉其中一个的页面
//     仍然得到另一半的行为，而不是一个死按钮。
//   - 它绝不触碰 blog_theme.go。每个颜色都取自页面已经解析好的变量，这正是日夜切换免费的原因。
//   - 三方互斥（图谱 / 问答 / 抽屉）用事件而不是共享变量：三个脚本无法就加载顺序达成一致，
//     但它们都能听见 `fns:panel-open`。
//
// blogSearchScriptHead and blogSearchScriptTail bracket the stylesheet, which is spliced in between
// them as a JavaScript template literal. They are two raw Go strings rather than one because a raw
// string cannot contain the backtick that literal needs.
//
// blogSearchScriptHead 与 blogSearchScriptTail 夹住样式表，样式表以 JavaScript 模板字面量的形式
// 拼接在两者之间。它们之所以是两段原始字符串而不是一段，是因为原始字符串装不下那个字面量所需的
// 反引号。
const blogSearchScriptHead = `
(function () {
  'use strict';
  if (!window.fetch || !document.querySelector) return;

  var reduce = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  var MOBILE = 860;
  var DEBOUNCE = 150;
  var OPEN = false, BUSY = false, CTRL = null, TIMER = 0, SEQ = 0;
  var HITS = [], CUR = -1, LASTQ = '';

  // ── Shell ──────────────────────────────────────────────────────────────────
  var root = document.createElement('div');
  root.className = 'sp-root';
  root.setAttribute('role', 'dialog');
  root.setAttribute('aria-modal', 'true');
  root.setAttribute('aria-label', '全站搜索');
  root.innerHTML =
    '<div class="sp-veil" data-sp-close></div>' +
    '<div class="sp-panel">' +
      '<div class="sp-head">' +
        '<span class="sp-ico" aria-hidden="true">' +
          '<svg viewBox="0 0 16 16" fill="currentColor"><path d="M10.68 11.74a6 6 0 0 1-7.922-8.982 6 6 0 0 1 8.982 7.922l3.04 3.04a.749.749 0 0 1-.326 1.275.749.749 0 0 1-.734-.215ZM11.5 7a4.499 4.499 0 1 0-8.997 0A4.499 4.499 0 0 0 11.5 7Z"/></svg>' +
        '</span>' +
        '<input class="sp-input" type="search" placeholder="搜索标题、正文或 #小节…" maxlength="100" ' +
          'aria-label="搜索全站" autocomplete="off" spellcheck="false" enterkeyhint="search">' +
        '<button class="sp-esc" type="button" data-sp-close aria-label="关闭搜索">Esc</button>' +
      '</div>' +
      '<div class="sp-body"><div class="sp-state" data-sp-state></div><ul class="sp-list" hidden></ul></div>' +
      '<div class="sp-foot">' +
        '<span class="sp-foot-keys">' +
          '<span><kbd>↑</kbd><kbd>↓</kbd> 选择</span>' +
          '<span><kbd>Enter</kbd> 打开</span>' +
          '<span><kbd>Esc</kbd> 关闭</span>' +
        '</span>' +
        '<a class="sp-all" href="/blog/search" data-sp-all>查看完整搜索结果页 →</a>' +
      '</div>' +
    '</div>';
  document.body.appendChild(root);

  var veil  = root.querySelector('.sp-veil');
  var panel = root.querySelector('.sp-panel');
  var input = root.querySelector('.sp-input');
  var state = root.querySelector('[data-sp-state]');
  var list  = root.querySelector('.sp-list');
  var allLink = root.querySelector('[data-sp-all]');

  // The stylesheet travels with the script rather than with the page: the panel is injected into
  // pages whose own CSS knows nothing about it, and blog_theme.go is owned by another workstream.
  //
  // 样式随脚本一起走而不是随页面：浮窗被注入到自己的 CSS 完全不了解它的页面里，
  // 而 blog_theme.go 属于另一条工作线。
  //
  // The results page is the exception: it inlines this same stylesheet with the theme (see
  // blog_search.go), so injecting a second copy there would be 4.5 KB of duplicate rules. The
  // probe is the real element rather than the style tag's id, because the inlined copy has no id
  // to look for — what matters is whether the rules are already in effect.
  //
  // 结果页是例外：它把同一份样式表与主题一起内联（见 blog_search.go），在那里再注入一份就是
  // 4.5 KB 的重复规则。探测的是真实元素而不是 style 标签的 id，因为内联的那份没有 id 可找——
  // 要紧的是规则是否已经生效。
  var styled = !!document.getElementById('sp-style') ||
    (window.getComputedStyle && window.getComputedStyle(root).position === 'fixed');
  if (!styled) {
    var style = document.createElement('style');
    style.id = 'sp-style';
    style.textContent = `

// blogSearchScriptTail resumes the script after the spliced-in stylesheet.
// blogSearchScriptTail 在拼接进来的样式表之后继续脚本。
const blogSearchScriptTail = `;
    document.head.appendChild(style);
  }

  // ── Mutual exclusion ──────────────────────────────────────────────────────
  function broadcastOpen(who) {
    try { document.dispatchEvent(new CustomEvent('fns:panel-open', { detail: { who: who } })); } catch (e) {}
  }
  document.addEventListener('fns:panel-open', function (ev) {
    if (!OPEN) return;
    if (ev && ev.detail && ev.detail.who === 'search') return;
    close();
  });

  // ── Mobile viewport ───────────────────────────────────────────────────────
  // On a phone the soft keyboard shrinks the *visual* viewport without touching the layout one,
  // so a panel sized in vh runs underneath the keyboard. visualViewport reports the real box;
  // where it is missing (older WeChat webviews) the panel is already full-height and scrolls
  // internally, which is the honest degradation.
  //
  // 手机上软键盘压缩的是**视觉**视口而不是布局视口，因此按 vh 定尺寸的面板会跑到键盘下面。
  // visualViewport 报告真实盒子；它缺失时（较旧的微信 webview）面板本就是满高且内部滚动，
  // 这是诚实的退化。
  var vv = window.visualViewport;
  function fitViewport() {
    if (!OPEN || window.innerWidth > MOBILE) {
      panel.style.height = '';
      panel.style.top = '';
      return;
    }
    if (!vv) return;
    panel.style.top = Math.max(0, Math.round(vv.offsetTop)) + 'px';
    panel.style.height = Math.round(vv.height) + 'px';
  }
  function bindViewport() {
    if (!vv) return;
    vv.addEventListener('resize', fitViewport);
    vv.addEventListener('scroll', fitViewport);
  }
  function unbindViewport() {
    if (!vv) return;
    vv.removeEventListener('resize', fitViewport);
    vv.removeEventListener('scroll', fitViewport);
  }

  // ── Open / close ──────────────────────────────────────────────────────────
  function open() {
    if (OPEN) return;
    OPEN = true;
    broadcastOpen('search');
    root.classList.add('is-open');
    fitViewport();
    bindViewport();
    if (!reduce) requestAnimationFrame(function () { root.classList.add('is-in'); });
    else root.classList.add('is-in');
    setTimeout(function () { input.focus(); input.select(); }, reduce ? 0 : 90);
    if (input.value.trim()) search(input.value);
    else renderState();
  }

  function close() {
    if (!OPEN) return;
    OPEN = false;
    root.classList.remove('is-in');
    unbindViewport();
    panel.style.height = '';
    panel.style.top = '';
    if (CTRL) { CTRL.abort(); CTRL = null; }
    setTimeout(function () { root.classList.remove('is-open'); }, reduce ? 0 : 180);
  }

  // ── Triggers ──────────────────────────────────────────────────────────────
  // Every entry point is discovered by attribute, so the top bar does not need to know this
  // script exists beyond rendering the button and the tag.
  //
  // 每个入口都按属性发现，因此顶栏除了渲染按钮与标签之外不需要知道这个脚本存在。
  function bindTriggers() {
    var els = document.querySelectorAll('[data-search-trigger]');
    Array.prototype.forEach.call(els, function (el) {
      if (el.__spBound) return;
      el.__spBound = true;
      el.addEventListener('click', function (e) {
        e.preventDefault();
        open();
      });
    });
  }
  bindTriggers();
  // The top bar is server-rendered, so it is already there; a late-injected one (a client-side
  // panel) is picked up by this listener rather than by polling.
  //
  // 顶栏是服务端渲染的，因此它已经在了；一个后注入的入口（客户端面板）由这个监听器接住，
  // 而不是靠轮询。
  document.addEventListener('click', function (e) {
    var t = e.target && e.target.closest && e.target.closest('[data-search-trigger]');
    if (!t) return;
    e.preventDefault();
    open();
  });

  document.addEventListener('keydown', function (e) {
    var key = e.key || '';

    // Cmd+K / Ctrl+K from anywhere, including a focused input: it is the one shortcut that must
    // win over the browser's own (which is why preventDefault is unconditional).
    //
    // Cmd+K / Ctrl+K 在任何位置都生效，包括已聚焦的输入框：它是唯一必须压过浏览器自带行为的
    // 快捷键（因此 preventDefault 是无条件的）。
    if ((e.metaKey || e.ctrlKey) && !e.altKey && (key === 'k' || key === 'K')) {
      e.preventDefault();
      if (OPEN) close(); else open();
      return;
    }

    if (key === '/' && !OPEN) {
      var el = document.activeElement;
      var tag = el && el.tagName ? el.tagName.toLowerCase() : '';
      var typing = tag === 'input' || tag === 'textarea' || tag === 'select' || (el && el.isContentEditable);
      // A slash inside a text field is a slash, not a shortcut.
      // 文本框里的斜杠就是斜杠，不是快捷键。
      if (typing) return;
      e.preventDefault();
      open();
      return;
    }

    if (!OPEN) return;

    if (key === 'Escape') {
      e.preventDefault();
      close();
      return;
    }
    if (key === 'ArrowDown' || key === 'ArrowUp') {
      if (!HITS.length) return;
      e.preventDefault();
      var step = key === 'ArrowDown' ? 1 : -1;
      CUR = (CUR + step + HITS.length) % HITS.length;
      highlight();
      return;
    }
    if (key === 'Enter') {
      if (CUR >= 0 && HITS[CUR]) {
        e.preventDefault();
        go(HITS[CUR].targetUrl);
      }
    }
  });

  root.addEventListener('click', function (e) {
    var t = e.target;
    if (t && t.closest && t.closest('[data-sp-close]')) { close(); return; }
    var hit = t && t.closest && t.closest('.sp-hit');
    if (hit) {
      e.preventDefault();
      go(hit.getAttribute('data-url'));
    }
  });

  // ── Rendering ────────────────────────────────────────────────────────────
  function esc(s) {
    return String(s == null ? '' : s)
      .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
  }

  function renderState() {
    list.hidden = true;
    list.innerHTML = '';
    HITS = [];
    CUR = -1;
    state.hidden = false;
    state.innerHTML =
      '<b>搜索已发布的全部笔记</b>' +
      '输入关键词即可，命中某个小节时结果会直接跳到那一节。<br>' +
      '在任意页面按 <kbd>⌘</kbd><kbd>K</kbd> 或 <kbd>/</kbd> 都能呼出这里。';
    allLink.href = '/blog/search';
  }

  function renderHits(items, query) {
    if (!items || !items.length) {
      list.hidden = true;
      list.innerHTML = '';
      HITS = [];
      CUR = -1;
      state.hidden = false;
      state.innerHTML = '<b>没有找到「' + esc(query) + '」</b>换个说法，或者只输入一个关键词。';
      allLink.href = '/blog/search?q=' + encodeURIComponent(query);
      return;
    }
    state.hidden = true;
    HITS = items;
    CUR = 0;
    var html = items.map(function (it, i) {
      return '<li><a class="sp-hit' + (i === 0 ? ' is-on' : '') + '" href="' + esc(it.targetUrl) + '" ' +
        'data-url="' + esc(it.targetUrl) + '" data-i="' + i + '">' +
        '<span class="sp-hit-top">' +
          (it.sectionName ? '<span class="sp-hit-sec">' + esc(it.sectionName) + '</span>' : '') +
          '<span class="sp-hit-title">' + esc(it.title) + '</span>' +
          (it.headingTitle ? '<span class="sp-hit-head">› #' + esc(it.headingTitle) + '</span>' : '') +
        '</span>' +
        (it.snippetHtml ? '<span class="sp-hit-snip">' + it.snippetHtml + '</span>' : '') +
        (it.breadcrumb ? '<span class="sp-hit-path">' + esc(it.breadcrumb) + '</span>' : '') +
      '</a></li>';
    }).join('');
    list.innerHTML = html;
    list.hidden = false;
    allLink.href = '/blog/search?q=' + encodeURIComponent(query);
    scrollOn();
  }

  function scrollOn() {
    var on = list.querySelector('.sp-hit.is-on');
    if (on && on.scrollIntoView) on.scrollIntoView({ block: 'nearest' });
  }

  function highlight() {
    var els = list.querySelectorAll('.sp-hit');
    Array.prototype.forEach.call(els, function (el, i) {
      el.classList.toggle('is-on', i === CUR);
    });
    scrollOn();
  }

  function go(url) {
    if (!url) return;
    close();
    window.location.href = url;
  }

  // ── Search ──────────────────────────────────────────────────────────────
  // 150 ms of debounce: a fast typist issues one request per pause, not one per keystroke, and
  // the endpoint is cheap enough that the pause is imperceptible.
  //
  // 150 ms 防抖：快手的读者每次停顿发一次请求而不是每次按键一次，而端点足够便宜，
  // 这个停顿察觉不到。
  function search(q) {
    q = String(q || '').trim();
    LASTQ = q;
    if (TIMER) { clearTimeout(TIMER); TIMER = 0; }
    if (!q) { renderState(); return; }
    TIMER = setTimeout(function () { TIMER = 0; request(q); }, DEBOUNCE);
  }

  function request(q) {
    if (CTRL) CTRL.abort();
    CTRL = new AbortController();
    var seq = ++SEQ;
    BUSY = true;
    fetch('/api/blog/search?q=' + encodeURIComponent(q) + '&limit=20', {
      headers: { 'Accept': 'application/json' },
      signal: CTRL.signal
    }).then(function (res) {
      if (!res.ok) throw new Error('HTTP ' + res.status);
      return res.json();
    }).then(function (data) {
      // A slow first request must not overwrite a newer one's results.
      // 慢的旧请求不得覆盖新请求的结果。
      if (seq !== SEQ) return;
      BUSY = false;
      renderHits((data && data.items) || [], q);
    }).catch(function (err) {
      if (err && err.name === 'AbortError') return;
      if (seq !== SEQ) return;
      BUSY = false;
      list.hidden = true;
      state.hidden = false;
      state.innerHTML = '<b>搜索暂时不可用</b>' + esc(err && err.message ? err.message : String(err));
    });
  }

  input.addEventListener('input', function () { search(input.value); });
  input.addEventListener('keydown', function (e) {
    // Enter in the field opens the highlighted hit rather than submitting anything: there is no
    // form here, and a reader who typed a query and pressed Enter wants the first result.
    //
    // 输入框里的 Enter 打开高亮的那条而不是提交什么：这里没有表单，
    // 而打完一个查询按 Enter 的读者要的是第一条结果。
    if (e.key === 'Enter') {
      e.preventDefault();
      if (CUR >= 0 && HITS[CUR]) go(HITS[CUR].targetUrl);
      else if (LASTQ) go('/blog/search?q=' + encodeURIComponent(LASTQ));
    }
  });

  // The page may have been rendered with a query already (a shared /blog/search link). Prefill
  // the field so the panel continues that search instead of starting blank.
  //
  // 页面可能已经带着查询渲染（分享出去的 /blog/search 链接）。预填输入框，使浮窗接着那次搜索，
  // 而不是从空白开始。
  if (window.location.pathname === '/blog/search') {
    var q = new URLSearchParams(window.location.search).get('q');
    if (q) input.value = q;
  }
})();
`

// blogSearchScript is the two halves plus the stylesheet, in the order the browser needs them.
//
// blogSearchScript 是两半加上样式表，顺序就是浏览器需要的顺序。
var blogSearchScript = blogSearchScriptHead + "`" + blogSearchCSS + "`" + blogSearchScriptTail

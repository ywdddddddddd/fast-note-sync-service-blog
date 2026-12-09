package routers

import (
	"bytes"
	"html/template"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
)

// The wrong-question book.
//
// It is a page and nothing else: no endpoint, no table, no account. The reader's mistakes live in
// their own browser under one localStorage key, which the chapter-end exercise writes as they
// answer. That choice is the feature — a wrong-question book that needs a login is a book nobody
// starts, and one that stores answers server-side would have to decide who owns them.
//
// What it costs: the book does not follow the reader to another device, and clearing site data
// clears it. Both are stated on the page rather than discovered later.
//
// 错题本。
//
// 它只是一个页面：没有接口、没有数据表、没有账号。读者的错题存在自己浏览器的同一个 localStorage
// 键下，由章末练习在作答时写入。这个选择本身就是功能——需要登录的错题本没人会开始用，
// 而把答案存在服务端的错题本必须先决定这些答案归谁。
//
// 代价是：错题本不会跟着读者去另一台设备，清除站点数据也会清掉它。这两件事写在页面上，
// 而不是让读者日后自己发现。

// wrongBookStorageKey is the one key the exercise and this page share.
//
// It is versioned because the record shape will change: a reader who answered questions under v1
// must not have their book silently misread by a v2 renderer. A new shape means a new key, and
// the old one is simply left behind.
//
// wrongBookStorageKey 是练习与这个页面共用的唯一键。
//
// 带版本号是因为记录形状会变：在 v1 下答过题的读者，其错题本不该被 v2 的渲染器静默误读。
// 新形状意味着新键，旧键就留在那里。
const wrongBookStorageKey = "fns_wrong_book_v1"

// registerBlogWrongBookRoutes wires GET/HEAD /blog/quiz/wrong-book.
//
// The parameter is gin.IRoutes rather than *gin.Engine or *gin.RouterGroup: both satisfy it, so
// the caller can mount it either on the engine or on the blog group without this file having to
// care which. The path is absolute, so it lands in the same place either way.
//
// registerBlogWrongBookRoutes 挂上 GET/HEAD /blog/quiz/wrong-book。
//
// 参数是 gin.IRoutes 而不是 *gin.Engine 或 *gin.RouterGroup：两者都满足它，因此调用方可以挂在
// engine 上也可以挂在博客组上，而这个文件不必知道是哪一种。路径是绝对的，两种挂法落点相同。
func registerBlogWrongBookRoutes(r gin.IRoutes, appContainer *app.App) {
	handler := func(c *gin.Context) {
		cfg, ok := blogEnabled(c, appContainer)
		if !ok {
			return
		}
		siteTitle := blogSiteTitle(cfg.Title)
		icp, mps, mpCode := blogFiling(cfg)
		base := strings.TrimRight(blogBaseURL(c, appContainer), "/")
		pageURL := base + "/blog/quiz/wrong-book"

		// The top bar is the site's own, so the book is a page of the blog rather than a tool
		// that happens to be served from the same domain.
		//
		// 顶栏用的是站点自己的，因此错题本是博客的一个页面，而不是恰好由同一个域名提供的一个工具。
		var pages []dto.BlogNavPageDTO
		var sections []*dto.BlogSectionDTO
		var nav []dto.BlogNavNode
		if appContainer.ShareService != nil {
			if n, err := appContainer.ShareService.GetBlogNav(c.Request.Context(), blogUID(cfg.UID)); err == nil && n != nil {
				pages, sections, nav = n.Pages, n.Sections, n.Tree
			}
		}

		desc := "免登录的错题本：章末练习答错的题自动收在这里，可自测重刷、可一键导出 Markdown 复盘笔记。"
		var buf bytes.Buffer
		if err := blogWrongBookTmpl.Execute(&buf, wrongBookView{
			blogChrome: blogChrome{
				Title:    "我的错题本 · " + siteTitle,
				SiteName: siteTitle,
				ICP:      icp,
				MPS:      mps,
				MPSCode:  mpCode,
				// The book is per-browser and empty for a first-time visitor, so there is nothing
				// for a crawler to index and nothing for a search result to promise.
				//
				// 错题本只属于某一个浏览器，对第一次来的人是空的，因此没有东西给爬虫收录，
				// 也没有东西让搜索结果去承诺。
				Indexable:   false,
				Canonical:   pageURL,
				Description: desc,
				FeedURL:     base + "/blog/rss.xml",
				// The page's own rules ride along in the shared stylesheet rather than in a second
				// style element at the end of the body: a style tag there lets the page paint
				// unstyled for one frame, and these rules are all wb- prefixed and page-scoped.
				//
				// 页面自己的规则随共用样式表一起下发，而不是在 body 末尾单开一个 style 元素：
				// 放在那里会让页面先以无样式状态画出一帧，而这些规则都以 wb- 为前缀、属于本页。
				CSS:      template.CSS(blogCSSServed() + blogWrongBookCSS),
				Pages:    pages,
				HasShelf: shelfHasBooks(),
				Sections: sections,
				Nav:      nav,
			},
			BookJS: template.JS(blogWrongBookJS()),
			Key:    wrongBookStorageKey,
		}); err != nil {
			blogFail(c, appContainer, err.Error())
			return
		}
		writeBlogHTML(c, buf.Bytes())
	}

	r.GET("/blog/quiz/wrong-book", handler)
	r.HEAD("/blog/quiz/wrong-book", handler)
}

// wrongBookView is the page's data. Everything the reader sees about their own mistakes is
// rendered by the script from localStorage; the server only supplies the shell, so the page is
// identical for every reader and can be cached like any other.
//
// wrongBookView 是页面的数据。读者看到的关于自己错题的一切都由脚本从 localStorage 渲染；
// 服务端只提供外壳，因此这个页面对每个读者都一样，可以像其它页面一样缓存。
type wrongBookView struct {
	blogChrome
	BookJS template.JS
	Key    string
}

// blogWrongBookCSS is the page's stylesheet. It is page-scoped and prefixed wb- so it cannot
// collide with the shared theme, which belongs to another workstream.
//
// blogWrongBookCSS 是页面的样式表。它做成页面级并以 wb- 为前缀，因此不会与属于另一条工作线的
// 共用主题撞名。
const blogWrongBookCSS = `
/* 栏目调色板。与图谱页同一组值——同一个栏目在站点各处必须是同一种颜色，
   否则读者得记住两套图例。 */
:root{
  --gsec-0:#5f8f8b;--gsec-1:#6f9b5e;--gsec-2:#b07a4e;
  --gsec-3:#5c7ba0;--gsec-4:#8f6b8e;--gsec-5:#b8913c;--gsec-other:#9a9a9a;
}
html.dark{
  --gsec-0:#7fb3ae;--gsec-1:#8fbd7e;--gsec-2:#d09a6e;
  --gsec-3:#7c9bc0;--gsec-4:#b08bae;--gsec-5:#d8b15c;--gsec-other:#8c8c8c;
}
html.light{
  --gsec-0:#5f8f8b;--gsec-1:#6f9b5e;--gsec-2:#b07a4e;
  --gsec-3:#5c7ba0;--gsec-4:#8f6b8e;--gsec-5:#b8913c;--gsec-other:#9a9a9a;
}
@media (prefers-color-scheme:dark){
  html:not(.light){
    --gsec-0:#7fb3ae;--gsec-1:#8fbd7e;--gsec-2:#d09a6e;
    --gsec-3:#7c9bc0;--gsec-4:#b08bae;--gsec-5:#d8b15c;--gsec-other:#8c8c8c;
  }
}

.wb-wrap{flex:1;width:100%;max-width:60rem;margin:0 auto;padding:1.6rem var(--layout-pad) 3rem}
.wb-head{display:flex;align-items:baseline;gap:.6rem;flex-wrap:wrap;margin:0 0 .35rem}
.wb-h1{font-size:1.5rem;font-weight:700;letter-spacing:-.02em;margin:0}
.wb-sub{font-size:.8125rem;color:var(--muted-foreground);margin:0 0 1.1rem;line-height:1.7}
.wb-sub code{font-size:.75rem;padding:.1rem .3rem;border-radius:.3rem;background:var(--muted)}

/* 统计栏。三个数字并排，用分隔线而不是卡片：它们是同一句话的三段，不是三张卡。 */
.wb-stats{display:flex;align-items:stretch;gap:0;flex-wrap:wrap;
  border:1px solid var(--border);border-radius:.9rem;background:var(--card);
  box-shadow:var(--shadow-sm);margin:0 0 1rem;overflow:hidden}
.wb-stat{flex:1;min-width:7rem;padding:.85rem 1rem;display:flex;flex-direction:column;gap:.15rem}
.wb-stat+.wb-stat{border-left:1px solid var(--border)}
.wb-stat b{font-size:1.5rem;font-weight:700;font-variant-numeric:tabular-nums;line-height:1.15}
.wb-stat span{font-size:.75rem;color:var(--muted-foreground)}

/* 工具栏。筛选与导出在同一行，因为它们都是「对整本书做一件事」。 */
.wb-bar{display:flex;align-items:center;gap:.5rem;flex-wrap:wrap;margin:0 0 1.1rem}
.wb-select{font:inherit;font-size:.8125rem;padding:.5rem .6rem;border-radius:.6rem;
  border:1px solid var(--border);background:var(--card);color:inherit;min-height:2.75rem;max-width:14rem}
.wb-btn{appearance:none;font:inherit;font-size:.8125rem;font-weight:600;
  display:inline-flex;align-items:center;justify-content:center;gap:.35rem;
  padding:.5rem .9rem;border-radius:.6rem;border:1px solid var(--border);
  background:transparent;color:inherit;cursor:pointer;min-height:2.75rem;
  transition:background .16s,border-color .16s,color .16s}
.wb-btn:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent)}
.wb-btn.primary{border-color:color-mix(in srgb,var(--foreground) 24%,transparent);
  background:color-mix(in srgb,var(--foreground) 8%,transparent)}
.wb-btn.danger{color:#a4574a;border-color:color-mix(in srgb,#a4574a 34%,transparent)}
.wb-btn.danger:hover{background:color-mix(in srgb,#a4574a 10%,transparent)}
.wb-spacer{flex:1}

/* 分组。专栏是一段，文章是段中的一块——与导出 Markdown 的层级一致，
   使「屏幕上看到的」与「导出去的」是同一份结构。 */
.wb-sec{margin:0 0 1.6rem}
.wb-sec-h{display:flex;align-items:baseline;gap:.5rem;margin:0 0 .6rem;
  font-size:.8125rem;font-weight:700;letter-spacing:.02em;color:var(--muted-foreground)}
.wb-sec-h i{width:.55rem;height:.55rem;border-radius:50%;background:var(--gsec-other);display:inline-block}
.wb-sec-h i[data-gsec="0"]{background:var(--gsec-0)}
.wb-sec-h i[data-gsec="1"]{background:var(--gsec-1)}
.wb-sec-h i[data-gsec="2"]{background:var(--gsec-2)}
.wb-sec-h i[data-gsec="3"]{background:var(--gsec-3)}
.wb-sec-h i[data-gsec="4"]{background:var(--gsec-4)}
.wb-sec-h i[data-gsec="5"]{background:var(--gsec-5)}
.wb-sec-h b{color:var(--foreground);font-weight:700}
.wb-sec-h span{font-variant-numeric:tabular-nums;opacity:.7}

.wb-art{margin:0 0 1rem;border:1px solid var(--border);border-radius:.9rem;
  background:var(--card);box-shadow:var(--shadow-sm);overflow:hidden}
.wb-art-h{display:flex;align-items:center;gap:.5rem;padding:.7rem .9rem;
  border-bottom:1px solid var(--border);background:color-mix(in srgb,var(--muted) 30%,transparent)}
.wb-art-h a{font-size:.875rem;font-weight:600;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.wb-art-h a:hover{text-decoration:underline}
.wb-art-n{margin-left:auto;font-size:.75rem;color:var(--muted-foreground);font-variant-numeric:tabular-nums;white-space:nowrap}

.wb-q{padding:.9rem;border-top:1px dashed color-mix(in srgb,var(--foreground) 14%,transparent)}
.wb-q:first-of-type{border-top:0}
.wb-stem{font-size:.9375rem;line-height:1.75;margin:0 0 .7rem;white-space:pre-wrap;word-break:break-word}
.wb-opts{display:flex;flex-direction:column;gap:.4rem;margin:0 0 .6rem}
.wb-opt{appearance:none;text-align:left;font:inherit;font-size:.875rem;line-height:1.6;color:inherit;
  border:1px solid var(--border);border-radius:.6rem;background:transparent;
  padding:.55rem .7rem;cursor:pointer;white-space:pre-wrap;
  transition:background .16s,border-color .16s}
.wb-opt:hover{background:color-mix(in srgb,var(--foreground) 5%,transparent)}
.wb-opt .k{opacity:.5;margin-right:.45rem}
.wb-opt[data-state="ok"]{border-color:color-mix(in srgb,#5a8c5a 60%,transparent);background:color-mix(in srgb,#5a8c5a 11%,transparent)}
.wb-opt[data-state="bad"]{border-color:color-mix(in srgb,#aa5a50 60%,transparent);background:color-mix(in srgb,#aa5a50 10%,transparent)}
.wb-opt[data-state="miss"]{border-color:color-mix(in srgb,#5a8c5a 50%,transparent);border-style:dashed}
.wb-opt[disabled]{cursor:default}

.wb-acts{display:flex;align-items:center;gap:.45rem;flex-wrap:wrap}
.wb-acts .wb-btn{font-size:.75rem;min-height:2.5rem;padding:.4rem .7rem}
.wb-reveal{margin:.6rem 0 0;font-size:.8125rem;line-height:1.8;padding:.7rem .8rem;border-radius:.6rem;
  background:color-mix(in srgb,var(--foreground) 5%,transparent);white-space:pre-wrap;word-break:break-word}
.wb-reveal[hidden]{display:none}
.wb-reveal .wb-k{display:block;font-size:.75rem;color:var(--muted-foreground);margin-bottom:.25rem}
.wb-reveal .wb-ans{color:#4f7f4f;font-weight:600}
.wb-reveal .wb-mine{color:#a4574a;font-weight:600}
.wb-reveal .wb-ex{display:block;margin-top:.4rem;opacity:.9}
.wb-badge{font-size:.6875rem;padding:.15rem .4rem;border-radius:.35rem;
  background:color-mix(in srgb,var(--foreground) 7%,transparent);color:var(--muted-foreground);
  font-variant-numeric:tabular-nums;white-space:nowrap}

/* 空态。它要给出下一步，而不是只宣布「没有」。 */
.wb-empty{padding:3rem 1.2rem;text-align:center;border:1px dashed var(--border);border-radius:1rem;
  background:color-mix(in srgb,var(--muted) 22%,transparent)}
.wb-empty h2{font-size:1rem;font-weight:600;margin:0 0 .4rem}
.wb-empty p{font-size:.8125rem;color:var(--muted-foreground);margin:0 0 1rem;line-height:1.8}
.wb-empty[hidden]{display:none}
.wb-hint{font-size:.75rem;color:var(--muted-foreground);margin:1.2rem 0 0;line-height:1.8}
.wb-toast{position:fixed;left:50%;bottom:1.2rem;transform:translateX(-50%);z-index:60;
  padding:.6rem .9rem;border-radius:.7rem;background:var(--foreground);color:var(--background);
  font-size:.8125rem;box-shadow:0 16px 40px -12px #00000059;animation:wb-in .2s ease both}
.wb-toast[hidden]{display:none}
@keyframes wb-in{from{opacity:0;translate:0 8px}to{opacity:1;translate:0 0}}

@media (max-width:860px){
  .wb-wrap{padding:1.1rem var(--layout-pad) 2.2rem}
  .wb-h1{font-size:1.25rem}
  .wb-stat b{font-size:1.25rem}
  .wb-select{max-width:100%;flex:1}
  .wb-spacer{display:none}
}
@media (prefers-reduced-motion:reduce){.wb-toast{animation:none}}
@media print{.wb-bar,.wb-acts,.wb-hint,.wb-toast{display:none}}
`

// blogWrongBookJS returns the page script.
//
// Written as a function for the same reason as blogQuizJS: the bytes are identical on every
// request, and it is obvious at the call site which template field receives them. It contains no
// backticks — it is a Go raw string.
//
// blogWrongBookJS 返回页面脚本。
//
// 写成函数的原因与 blogQuizJS 相同：每次请求的字节完全一致，并且在调用处一眼能看出它被塞进
// 哪个模板字段。其中没有反引号——它是 Go 原始字符串。
func blogWrongBookJS() string {
	return blogWrongBookScript
}

const blogWrongBookScript = `
(function () {
  'use strict';

  var KEY = 'fns_wrong_book_v1';
  var root = document.getElementById('fns-wrongbook');
  if (!root) { return; }

  var listEl = document.getElementById('wb-list');
  var emptyEl = document.getElementById('wb-empty');
  var secSel = document.getElementById('wb-sec');
  var artSel = document.getElementById('wb-art');
  var statTotal = document.getElementById('wb-total');
  var statNotes = document.getElementById('wb-notes');
  var statWrong = document.getElementById('wb-wrong');
  var btnClear = document.getElementById('wb-clear');
  var btnExport = document.getElementById('wb-export');
  var toast = document.getElementById('wb-toast');

  // ── storage ───────────────────────────────────────────────────────────
  //
  // Every access is wrapped: a browser in private mode throws on setItem, and a book that breaks
  // the page because it could not remember something is worse than a book that forgets.
  //
  // 每一次访问都包在 try 里：隐私模式下的浏览器会在 setItem 抛错，而一个因为「记不住」就把页面
  // 弄坏的错题本，比一个会忘事的错题本更糟。
  function read() {
    try {
      var raw = localStorage.getItem(KEY);
      if (!raw) { return []; }
      var v = JSON.parse(raw);
      return Object.prototype.toString.call(v) === '[object Array]' ? v : [];
    } catch (e) { return []; }
  }

  function write(list) {
    try { localStorage.setItem(KEY, JSON.stringify(list)); } catch (e) {}
  }

  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) { n.className = cls; }
    if (text != null) { n.textContent = text; }
    return n;
  }

  function say(msg) {
    if (!toast) { return; }
    toast.textContent = msg;
    toast.hidden = false;
    clearTimeout(say._t);
    say._t = setTimeout(function () { toast.hidden = true; }, 2200);
  }

  // ── section colour ────────────────────────────────────────────────────
  // The same six names the graph uses, so a column reads the same colour everywhere on the site.
  // A name outside the six gets the neutral dot rather than a hash-derived seventh colour: the
  // palette is a legend, and a legend that grows a new entry per folder is not one.
  //
  // 与图谱相同的六个栏目名，因此同一栏在站点各处都是同一种颜色。六个之外的栏目用中性色，
  // 而不是按名字哈希出第七种：调色板是一份图例，而每多一个目录就长一条的图例不是图例。
  var SEC_ORDER = ['杏海无岸', '卿本自然', '心手合一', '投石问路', '羁行散记', '芥舟渡海'];
  function secIdx(name) {
    for (var i = 0; i < SEC_ORDER.length; i++) { if (SEC_ORDER[i] === name) { return i; } }
    return 6;
  }

  function letters(s) {
    var out = '';
    s = String(s || '').toUpperCase();
    for (var i = 0; i < s.length; i++) {
      var c = s.charAt(i);
      if (c >= 'A' && c <= 'H' && out.indexOf(c) < 0) { out += c; }
    }
    return out.split('').sort().join('');
  }

  // ── render ────────────────────────────────────────────────────────────
  var state = { sec: '', art: '' };

  function filtered(list) {
    return list.filter(function (q) {
      if (state.sec && (q.section || '其他') !== state.sec) { return false; }
      if (state.art && (q.slug || '') !== state.art) { return false; }
      return true;
    });
  }

  function renderStats(list) {
    var notes = {};
    var wrongs = 0;
    for (var i = 0; i < list.length; i++) {
      notes[list[i].slug || list[i].articleTitle || ('#' + i)] = true;
      wrongs += (list[i].wrongCount || 1);
    }
    if (statTotal) { statTotal.textContent = String(list.length); }
    if (statNotes) { statNotes.textContent = String(Object.keys(notes).length); }
    if (statWrong) { statWrong.textContent = String(wrongs); }
  }

  function renderFilters(list) {
    if (!secSel || !artSel) { return; }
    var secs = [];
    var arts = [];
    var seenSec = {};
    var seenArt = {};
    for (var i = 0; i < list.length; i++) {
      var s = list[i].section || '其他';
      if (!seenSec[s]) { seenSec[s] = true; secs.push(s); }
      var slug = list[i].slug || '';
      if (slug && !seenArt[slug]) {
        seenArt[slug] = true;
        arts.push({ slug: slug, title: list[i].articleTitle || slug, section: s });
      }
    }
    secs.sort(function (a, b) { return secIdx(a) - secIdx(b); });

    secSel.innerHTML = '';
    secSel.appendChild(new Option('全部专栏（' + secs.length + '）', ''));
    for (var j = 0; j < secs.length; j++) {
      secSel.appendChild(new Option(secs[j], secs[j]));
    }
    secSel.value = state.sec;

    artSel.innerHTML = '';
    artSel.appendChild(new Option('全部文章（' + arts.length + '）', ''));
    for (var k = 0; k < arts.length; k++) {
      if (state.sec && arts[k].section !== state.sec) { continue; }
      artSel.appendChild(new Option(arts[k].title, arts[k].slug));
    }
    artSel.value = state.art;
  }

  // ── one question ──────────────────────────────────────────────────────
  // A date is only useful as "how long has this been outstanding", so it is printed as the day
  // rather than as a timestamp: the reader is deciding what to revise, not auditing a log.
  //
  // 日期只有作为「这道题拖了多久」才有用，因此打印到天而不是时间戳：读者在决定复习什么，
  // 不是在审计一份日志。
  function day(iso) {
    if (!iso) { return ''; }
    var s = String(iso);
    return s.length >= 10 ? s.slice(0, 10) : s;
  }

  function renderQuestion(q, host) {
    var box = el('div', 'wb-q');
    box.appendChild(el('p', 'wb-stem', q.stem || ''));

    var opts = el('div', 'wb-opts');
    var reveal = el('div', 'wb-reveal');
    reveal.hidden = true;
    var answered = false;

    function paintOptions(mine) {
      var want = letters(q.answer);
      var got = letters(mine);
      var kids = opts.querySelectorAll('.wb-opt');
      for (var i = 0; i < kids.length; i++) {
        var b = kids[i];
        b.disabled = true;
        var L = b.getAttribute('data-letter');
        if (want.indexOf(L) >= 0) { b.setAttribute('data-state', 'ok'); }
        else if (got.indexOf(L) >= 0) { b.setAttribute('data-state', 'bad'); }
      }
    }

    function fillReveal() {
      reveal.innerHTML = '';
      var line = el('span', 'wb-k', '正确答案');
      reveal.appendChild(line);
      reveal.appendChild(el('span', 'wb-ans', q.answer || '—'));
      if (q.userChoice) {
        reveal.appendChild(document.createTextNode('　原误选 '));
        reveal.appendChild(el('span', 'wb-mine', q.userChoice));
      }
      if (q.explanation) {
        reveal.appendChild(el('span', 'wb-ex', q.explanation));
      }
      reveal.hidden = false;
    }

    var raw = q.options || [];
    for (var i = 0; i < raw.length; i++) {
      (function (i, letter) {
        var b = el('button', 'wb-opt');
        b.type = 'button';
        b.setAttribute('data-letter', letter);
        b.appendChild(el('span', 'k', letter + '.'));
        b.appendChild(document.createTextNode(raw[i]));
        b.onclick = function () {
          if (answered) { return; }
          answered = true;
          paintOptions(letter);
          fillReveal();
        };
        opts.appendChild(b);
      })(i, 'ABCDEFGH'.charAt(i));
    }
    if (raw.length) { box.appendChild(opts); }

    var acts = el('div', 'wb-acts');
    var showBtn = el('button', 'wb-btn', '查看答案与解析');
    showBtn.type = 'button';
    showBtn.onclick = function () {
      answered = true;
      paintOptions('');
      fillReveal();
      showBtn.hidden = true;
    };
    acts.appendChild(showBtn);

    var doneBtn = el('button', 'wb-btn', '✓ 已掌握，移出错题本');
    doneBtn.type = 'button';
    doneBtn.onclick = function () {
      var list = read();
      var out = [];
      for (var i = 0; i < list.length; i++) {
        if (list[i] && list[i].id !== q.id) { out.push(list[i]); }
      }
      write(out);
      say('已移出错题本');
      render();
    };
    acts.appendChild(doneBtn);

    if (q.wrongCount > 1) {
      acts.appendChild(el('span', 'wb-badge', '错 ' + q.wrongCount + ' 次'));
    }
    var first = day(q.firstWrongAt);
    var last = day(q.lastWrongAt);
    if (first) {
      acts.appendChild(el('span', 'wb-badge', last && last !== first ? '首错 ' + first + ' · 最近 ' + last : '首错 ' + first));
    }
    box.appendChild(acts);
    box.appendChild(reveal);
    host.appendChild(box);
  }

  // ── the whole book ────────────────────────────────────────────────────
  function render() {
    var all = read();
    renderStats(all);
    renderFilters(all);

    var list = filtered(all);
    if (listEl) { listEl.innerHTML = ''; }

    if (!all.length) {
      if (emptyEl) { emptyEl.hidden = false; }
      if (listEl) { listEl.hidden = true; }
      if (btnExport) { btnExport.disabled = true; }
      if (btnClear) { btnClear.disabled = true; }
      return;
    }
    if (emptyEl) { emptyEl.hidden = true; }
    if (listEl) { listEl.hidden = false; }
    if (btnExport) { btnExport.disabled = false; }
    if (btnClear) { btnClear.disabled = false; }

    if (!list.length) {
      listEl.appendChild(el('p', 'wb-hint', '这个筛选下没有错题。换一个专栏，或者点「全部」。'));
      return;
    }

    // Group by column, then by article — the same two levels the exported Markdown uses.
    // 按专栏分组，再按文章分组——与导出的 Markdown 同样的两层结构。
    var secs = {};
    var secOrder = [];
    for (var i = 0; i < list.length; i++) {
      var q = list[i];
      var s = q.section || '其他';
      if (!secs[s]) { secs[s] = { name: s, arts: {}, order: [] }; secOrder.push(s); }
      var slug = q.slug || '';
      var key = slug || q.articleTitle || '未署名文章';
      if (!secs[s].arts[key]) {
        secs[s].arts[key] = { slug: slug, title: q.articleTitle || key, items: [] };
        secs[s].order.push(key);
      }
      secs[s].arts[key].items.push(q);
    }
    secOrder.sort(function (a, b) { return secIdx(a) - secIdx(b); });

    for (var s = 0; s < secOrder.length; s++) {
      var sec = secs[secOrder[s]];
      var secBox = el('section', 'wb-sec');
      var h = el('div', 'wb-sec-h');
      var dot = el('i');
      dot.setAttribute('data-gsec', String(secIdx(sec.name)));
      h.appendChild(dot);
      h.appendChild(el('b', null, sec.name));
      var n = 0;
      for (var a = 0; a < sec.order.length; a++) { n += sec.arts[sec.order[a]].items.length; }
      h.appendChild(el('span', null, n + ' 题'));
      secBox.appendChild(h);

      for (var a2 = 0; a2 < sec.order.length; a2++) {
        var art = sec.arts[sec.order[a2]];
        var artBox = el('div', 'wb-art');
        var ah = el('div', 'wb-art-h');
        if (art.slug) {
          var link = el('a', null, art.title);
          link.setAttribute('href', '/blog/' + art.slug);
          ah.appendChild(link);
        } else {
          ah.appendChild(el('span', null, art.title));
        }
        ah.appendChild(el('span', 'wb-art-n', art.items.length + ' 题'));
        artBox.appendChild(ah);
        for (var q2 = 0; q2 < art.items.length; q2++) {
          renderQuestion(art.items[q2], artBox);
        }
        secBox.appendChild(artBox);
      }
      listEl.appendChild(secBox);
    }
  }

  // ── export ────────────────────────────────────────────────────────────
  //
  // The Markdown is grouped the way the page is grouped, and each article becomes a wikilink so
  // the file can be dropped straight into the vault the notes came from. A plain title would
  // arrive in Obsidian as text and the reader would have to re-link every one of them by hand.
  //
  // Markdown 的分组与页面一致，每篇文章写成一个 wikilink，因此文件可以直接拖进笔记来源的那个仓库。
  // 只写标题的话，它在 Obsidian 里就是一段纯文本，读者得一条条手动补链接。
  function stamp() {
    var d = new Date();
    var m = d.getMonth() + 1;
    var day = d.getDate();
    return '' + d.getFullYear() + (m < 10 ? '0' : '') + m + (day < 10 ? '0' : '') + day;
  }

  function buildMarkdown(list) {
    var lines = [];
    lines.push('# 问道漫步 · 错题复盘');
    lines.push('');
    lines.push('> 导出时间：' + new Date().toLocaleString());
    lines.push('> 共 ' + list.length + ' 题，来自 ' + countNotes(list) + ' 篇文章。');
    lines.push('');

    var secs = {};
    var secOrder = [];
    for (var i = 0; i < list.length; i++) {
      var q = list[i];
      var s = q.section || '其他';
      if (!secs[s]) { secs[s] = { arts: {}, order: [] }; secOrder.push(s); }
      var key = q.slug || q.articleTitle || '未署名文章';
      if (!secs[s].arts[key]) {
        secs[s].arts[key] = { title: q.articleTitle || key, items: [] };
        secs[s].order.push(key);
      }
      secs[s].arts[key].items.push(q);
    }
    secOrder.sort(function (a, b) { return secIdx(a) - secIdx(b); });

    for (var s = 0; s < secOrder.length; s++) {
      var name = secOrder[s];
      lines.push('## ' + name);
      lines.push('');
      var sec = secs[name];
      for (var a = 0; a < sec.order.length; a++) {
        var art = sec.arts[sec.order[a]];
        lines.push('### [[' + art.title + ']]');
        lines.push('');
        for (var k = 0; k < art.items.length; k++) {
          var q2 = art.items[k];
          lines.push('**' + (k + 1) + '. ' + oneLine(q2.stem) + '**');
          lines.push('');
          var opts = q2.options || [];
          for (var o = 0; o < opts.length; o++) {
            lines.push('- ' + 'ABCDEFGH'.charAt(o) + '. ' + oneLine(opts[o]));
          }
          if (opts.length) { lines.push(''); }
          lines.push('- 正确答案：' + (q2.answer || '—'));
          if (q2.userChoice) { lines.push('- 原误选：' + q2.userChoice); }
          if (q2.wrongCount > 1) { lines.push('- 累计错：' + q2.wrongCount + ' 次'); }
          if (q2.explanation) {
            lines.push('');
            lines.push('> ' + oneLine(q2.explanation));
          }
          lines.push('');
          lines.push('---');
          lines.push('');
        }
      }
    }
    return lines.join('\n');
  }

  function oneLine(s) {
    return String(s || '').replace(/\s*\n+\s*/g, ' ').trim();
  }

  function countNotes(list) {
    var m = {};
    for (var i = 0; i < list.length; i++) { m[list[i].slug || list[i].articleTitle || i] = true; }
    return Object.keys(m).length;
  }

  function download(text, name) {
    // Blob + a synthetic anchor is the only download path that needs no server round trip, which
    // is the whole point: the book never leaves the browser except through this file.
    //
    // Blob 加一个合成 anchor 是唯一不需要服务端往返的下载方式，而这正是重点：
    // 错题本除了通过这个文件之外，从不离开浏览器。
    try {
      var blob = new Blob([text], { type: 'text/markdown;charset=utf-8' });
      var url = URL.createObjectURL(blob);
      var a = document.createElement('a');
      a.href = url;
      a.download = name;
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      setTimeout(function () { URL.revokeObjectURL(url); }, 4000);
      return true;
    } catch (e) { return false; }
  }

  if (btnExport) {
    btnExport.onclick = function () {
      var list = filtered(read());
      if (!list.length) { say('没有可导出的错题'); return; }
      var md = buildMarkdown(list);
      var ok = download(md, '问道漫步-错题复盘-' + stamp() + '.md');
      say(ok ? '已导出 ' + list.length + ' 题' : '导出失败，请换一个浏览器试试');
    };
  }

  if (btnClear) {
    btnClear.onclick = function () {
      // Two steps, and the second one names the count. A single confirm is a button readers learn
      // to dismiss; naming what will be lost is what makes it a decision.
      //
      // 两步，且第二步把数量说出来。一次确认是读者会学会无脑点掉的按钮；
      // 把将失去的东西说出来，它才是一个决定。
      var n = read().length;
      if (!n) { return; }
      if (!window.confirm('确定清空全部 ' + n + ' 道错题？此操作不可撤销。')) { return; }
      write([]);
      state.sec = '';
      state.art = '';
      say('错题本已清空');
      render();
    };
  }

  if (secSel) {
    secSel.onchange = function () {
      state.sec = secSel.value;
      state.art = '';
      render();
    };
  }
  if (artSel) {
    artSel.onchange = function () { state.art = artSel.value; render(); };
  }

  // Another tab may have answered a question while this one was open.
  // 另一个标签页可能在这个页面开着的时候答了题。
  window.addEventListener('storage', function (ev) {
    if (ev.key === KEY) { render(); }
  });

  render();
})();
`

// blogWrongBookPage is the page markup.
//
// Everything below the intro is a container the script fills: the reader's own mistakes are not
// in the HTML, so the response is identical for everyone and carries nothing that could leak
// between readers.
//
// blogWrongBookPage 是页面标记。
//
// 引言之下的一切都是脚本填充的容器：读者自己的错题不在 HTML 里，因此这份响应对每个人都一样，
// 也不可能在读者之间泄露任何东西。
const blogWrongBookPage = `{{template "bloghead" .}}
<body class="is-wrongbook">
<div class="backdrop"></div>
<div class="shell">
{{template "blogtopbar" .}}

<main class="wb-wrap" id="fns-wrongbook">
  <div class="wb-head">
    <h1 class="wb-h1">我的错题本</h1>
  </div>
  <p class="wb-sub">章末练习答错的题会自动收在这里。全部存在你自己的浏览器里（<code>{{.Key}}</code>），
    不上传、不需要登录；换设备或清除站点数据后不会跟过来。</p>

  <div class="wb-stats" role="group" aria-label="错题统计">
    <div class="wb-stat"><b id="wb-total">0</b><span>道错题</span></div>
    <div class="wb-stat"><b id="wb-notes">0</b><span>篇涉及文章</span></div>
    <div class="wb-stat"><b id="wb-wrong">0</b><span>次累计答错</span></div>
  </div>

  <div class="wb-bar">
    <select class="wb-select" id="wb-sec" aria-label="按专栏筛选"><option value="">全部专栏</option></select>
    <select class="wb-select" id="wb-art" aria-label="按文章筛选"><option value="">全部文章</option></select>
    <span class="wb-spacer"></span>
    <button type="button" class="wb-btn primary" id="wb-export">导出 Markdown (.md)</button>
    <button type="button" class="wb-btn danger" id="wb-clear">清空全部</button>
  </div>

  <div class="wb-empty" id="wb-empty" hidden>
    <h2>错题本还是空的</h2>
    <p>去专业课文章的末尾做一次章末练习，答错的题会自动收进来。<br>答对但觉得模糊的题，也可以在解析区手动收藏。</p>
    <a class="wb-btn primary" href="/blog/walk">随机漫游做题 →</a>
  </div>

  <div id="wb-list"></div>

  <p class="wb-hint">自测方式：默认遮住答案与解析，点选项或「查看答案与解析」再对照。
    「✓ 已掌握」会把这道题移出错题本，不会影响其它题。</p>
</main>

<div class="wb-toast" id="wb-toast" role="status" aria-live="polite" hidden></div>

{{template "blogfooter" .}}
</div>
<script>{{.BookJS}}</script>
</body>
</html>`

var blogWrongBookTmpl = template.Must(template.New("blog-wrong-book").Funcs(blogAssetFuncs).Parse(blogFooterLegal + blogChromePartials + blogWrongBookPage))

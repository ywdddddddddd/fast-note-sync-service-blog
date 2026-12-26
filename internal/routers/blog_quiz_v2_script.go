package routers

// 刷题工作台 v2 的前端脚本。
//
// 与本站其它脚本同一套约束：无构建步骤、无框架、无 CDN；脚本是 Go 原始字符串，
// 因此**内部不能出现任何反引号**——一个反引号就会提前结束常量，编译器报
// "unexpected name after top level declaration"。字符串一律用单引号加拼接。
//
// 页面只渲染一个空容器：
//
//	<main id="fns-quiz-app" class="fns-quiz quiz-app"
//	      data-initial-tab="plan" data-gate-enabled="1"></main>
//
// 其余一切由这里建出来。这样做的好处是 /blog/quiz 与 /blog/quiz/wrong-book 共用同一份
// 脚本，两个页面的差别只剩 data-initial-tab 一个属性。
//
// 这一版的三条结构性改动，每一条都对应上一版一个真实缺陷：
//
//	· 焦点主页。打开 /blog/quiz 先看到「今天还剩多少」，而不是六条页签。新学与到期复习
//	  是两个各自只发自己那一堆的按钮（?kind=new / ?kind=review），按钮上的数字来自
//	  服务端的 todayRemNew / todayRemReview，浏览器不再自己算「配额减已完成」。
//	· 沉浸态。进任何队列就给 body 加 .qz-immersive，顶栏与页脚退场；外壳、顶缘进度条与
//	  底部决策栏只建一次，切题只换卡片内容容器——上一版每次切题都整页重建，进度条的
//	  transition 因此从来没有跑过一帧。
//	· 原地反馈。答对答错先乐观上色、解析手风琴原地 0fr→1fr 展开、底部决策栏原地换成
//	  下一组键。整页重建会让读者正在读的那一行跳走，这是这类界面最伤人的一处。
//
// blogQuizV2AssetVer 是脚本 URL 上的内容哈希版本令牌，定义在 blog_quiz_v2_page.go：
// 这份脚本编译在二进制里，immutable 缓存只在字节真的变化时才值得打破。

// blogQuizV2Script 是工作台的全部交互。
//
// 结构：小工具 → 图标 → 状态 → 接口 → 外壳 → 焦点主页 → 计划编辑器 → 章节刷题 →
// 沉浸工作台 → 答题流程 → 答题卡 → 模考 → 搜题 → 错题本 → AI 抽屉 → 键盘手势。
//
// 视图之间只共享 S 里的数据，不共享 DOM；唯一的例外是沉浸工作台：它的外壳、进度条与
// 底栏必须活过整场会话，否则「原地切换」四个字就不成立。
const blogQuizV2Script = `
/* 刷题工作台 v2。
 *
 * 三条设计约束：
 *   1. 题目永远不写进 HTML，只经 /api/blog/quiz/questions 下发；本脚本只负责渲染。
 *   2. 判分以服务端为准。浏览器先判一次是为了即时反馈，/answer 的返回会覆盖它——
 *      两边规则不一致时，读者看到的是「提交后分数变了」，那比慢一点更糟。
 *   3. 任何异步回来时，先确认自己还是当前那一屏。计划复习与考场都会在 600ms 内切题，
 *      一个迟到的响应把上一题的解析画到这一题上，是这类界面最常见的错。
 *
 * 图标：零 emoji。只有 16–18px 单色线性内联 SVG，stroke:currentColor，与主站顶栏同规格。
 */
(function () {
  'use strict';

  var root = document.getElementById('fns-quiz-app');
  if (!root) { return; }

  var API = '/api/blog/quiz';
  var OLD_WB_KEY = 'fns_wrong_book_v1';
  var MIG_KEY = 'fns_quiz_migrated_v1';
  var DRAFT_KEY = 'fns_quiz_draft_v1';
  var AI_TIP_KEY = 'fns_ai_tip_seen_v1';
  var THEME_KEY = 'fns:theme';
  var ASK_SECTION = '杏海无岸';

  /* ── 0. 小工具 ────────────────────────────────────────────────────── */

  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) { n.className = cls; }
    if (text != null) { n.textContent = String(text); }
    return n;
  }
  /* 同一行里逐字相同的徽章只留一个。院校真题库的 subjectName 就是 schoolName、chapterName
     就是 examYear，所以同一道题上会并排两个「新疆医科大学」和两个「2019」——多出来的那个
     看起来就像渲染了两次。seen 按行传入，跨行不共享。 */
  function badgeOnce(host, seen, text) {
    var s = String(text == null ? '' : text).trim();
    if (!s || seen[s]) { return; }
    seen[s] = true;
    host.appendChild(el('span', 'qz-badge', s));
  }
  function qs(sel, host) { return (host || document).querySelector(sel); }
  function qsa(sel, host) {
    return Array.prototype.slice.call((host || document).querySelectorAll(sel));
  }
  function on(node, ev, fn, opt) {
    if (node) { node.addEventListener(ev, fn, opt); }
    return node;
  }
  function clear(node) {
    while (node && node.firstChild) { node.removeChild(node.firstChild); }
    return node;
  }
  function arr(v) { return Object.prototype.toString.call(v) === '[object Array]' ? v : []; }  function num(v, d) { var n = Number(v); return isFinite(n) ? n : (d || 0); }
  function countKeys(o) {
    var n = 0;
    for (var k in (o || {})) {
      if (Object.prototype.hasOwnProperty.call(o, k)) { n++; }
    }
    return n;
  }
  function pick(o, keys, d) {
    if (!o) { return d; }
    for (var i = 0; i < keys.length; i++) {
      var v = o[keys[i]];
      if (v !== undefined && v !== null && v !== '') { return v; }
    }
    return d;
  }
  function pct(a, b) { return b > 0 ? Math.round(a / b * 100) : 0; }
  function fmtNum(n) {
    var s = String(Math.round(num(n, 0)));
    return s.replace(/\B(?=(\d{3})+(?!\d))/g, ',');
  }
  function fmtDec(n) {
    var v = num(n, 0);
    if (!v) { return '0'; }
    return Math.abs(v - Math.round(v)) < 0.05 ? String(Math.round(v)) : v.toFixed(1);
  }
  /* 正确率展示统一入口：分母 <= 0 或无数据一律返回 '—'，绝不显示虚假的 100% 或 0%。
     accFromRatio 用于 0..1 小数（排行榜 / 模考），accFromPct 用于 0..100 百分数（计划分析）。 */
  function accFromCount(a, b) {
    var den = num(b, 0);
    if (!(den > 0)) { return '—'; }
    return Math.round(num(a, 0) / den * 100) + '%';
  }
  function accFromRatio(r, denom) {
    var den = num(denom, 0);
    if (!(den > 0)) { return '—'; }
    if (r === undefined || r === null || r === '') { return '—'; }
    var v = Number(r);
    if (!isFinite(v) || v < 0) { return '—'; }
    return Math.round(Math.max(0, Math.min(1, v)) * 100) + '%';
  }
  function accFromPct(p, denom) {
    var den = num(denom, 0);
    if (!(den > 0)) { return '—'; }
    if (p === undefined || p === null || p === '') { return '—'; }
    var v = Number(p);
    if (!isFinite(v) || v < 0) { return '—'; }
    return Math.round(Math.max(0, Math.min(100, v))) + '%';
  }
  function pad2(n) { return n < 10 ? '0' + n : '' + n; }
  function clock(sec) {
    sec = Math.max(0, Math.round(sec));
    var h = Math.floor(sec / 3600);
    var m = Math.floor((sec % 3600) / 60);
    var s = sec % 60;
    return (h > 0 ? h + ':' + pad2(m) : String(m)) + ':' + pad2(s);
  }
  function debounce(fn, ms) {
    var t = 0;
    return function () {
      var self = this, args = arguments;
      if (t) { clearTimeout(t); }
      t = setTimeout(function () { t = 0; fn.apply(self, args); }, ms);
    };
  }
  function esc(s) {
    return String(s == null ? '' : s)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }
  /* rich 把纯文本变成安全的内联标记。
     顺序是有意的：先转义，再做加粗与对错高亮，最后换行。
     先转义保证题干里的 <0.5mm、<37℃ 这类医学数值符号不会被浏览器当成标签吃掉——
     这是本仓库里真实发生过的缺陷，读者看到的是一段被截断的题干。
     #6：当 richAnnCtx 指向当前题干/病例时，按行与 rune 索引把命中的批注包成
     <mark class="qz-hl qz-hl-n1..n4" data-ann-id="...">；用户高亮优先于加粗与对错。 */
  var ANN_COLORS = ['n1', 'n2', 'n3', 'n4'];
  var richAnnCtx = null;
  var annVer = 0;
  var richCache = {};
  var richCacheOrder = [];
  var RICH_CACHE_MAX = 300;
  function richCacheGet(key) {
    if (!Object.prototype.hasOwnProperty.call(richCache, key)) { return null; }
    var val = richCache[key];
    var at = richCacheOrder.indexOf(key);
    if (at >= 0) { richCacheOrder.splice(at, 1); richCacheOrder.push(key); }
    return val;
  }
  function richCacheSet(key, val) {
    if (Object.prototype.hasOwnProperty.call(richCache, key)) { richCache[key] = val; return; }
    richCache[key] = val;
    richCacheOrder.push(key);
    while (richCacheOrder.length > RICH_CACHE_MAX) {
      var old = richCacheOrder.shift();
      delete richCache[old];
    }
  }
  function annBump() {
    annVer = (annVer + 1) % 1000000;
    richCache = {};
    richCacheOrder = [];
  }

  function annAnchorKey(q, field) {
    if (!q) { return ''; }
    if (field === 'case' && q.groupKey) { return String(q.groupKey); }
    return String(q.qid || '');
  }
  function annItemsFor(q, field) {
    var key = annAnchorKey(q, field);
    var all = (S.ann && S.ann[key]) || [];
    var out = [];
    for (var i = 0; i < all.length; i++) {
      var it = all[i];
      if (!it) { continue; }
      if (String(it.field || 'stem') !== field) { continue; }
      out.push(it);
    }
    return out;
  }
  function annColorIdx(color) {
    var c = String(color || 'n1').toLowerCase();
    if (c === 'n2' || c === 'blue' || c === '2') { return 2; }
    if (c === 'n3' || c === 'green' || c === '3') { return 3; }
    if (c === 'n4' || c === 'pink' || c === 'red' || c === '4') { return 4; }
    return 1;
  }
  function annColorName(idx) {
    return 'n' + (idx >= 1 && idx <= 4 ? idx : 1);
  }
  function annLineText(text, line) {
    var lines = String(text == null ? '' : text).replace(/\r\n|\r/g, '\n').split('\n');
    return lines[num(line, 0)] || '';
  }
  function annMatchesText(item, text) {
    if (!item) { return false; }
    var line = annLineText(text, num(item.line, 0));
    var runes = Array.from(line);
    var start = num(item.startRune, 0);
    var end = num(item.endRune, 0);
    if (start < 0 || end <= start || end > runes.length) { return false; }
    if (runes.slice(start, end).join('') !== String(item.quote || '')) { return false; }
    var tailRunes = Array.from(String(item.tail || ''));
    return runes.slice(end, end + tailRunes.length).join('') === String(item.tail || '');
  }
  function annValidForLine(items, lineIdx, line) {
    var runes = Array.from(line);
    var out = [];
    for (var i = 0; i < items.length; i++) {
      var it = items[i];
      if (num(it.line, 0) !== lineIdx) { continue; }
      var start = num(it.startRune, 0);
      var end = num(it.endRune, 0);
      if (start < 0 || end <= start || end > runes.length) { continue; }
      if (runes.slice(start, end).join('') !== String(it.quote || '')) { continue; }
      var tailRunes = Array.from(String(it.tail || ''));
      if (runes.slice(end, end + tailRunes.length).join('') !== String(it.tail || '')) { continue; }
      out.push({ item: it, start: start, end: end });
    }
    out.sort(function (a, b) { return a.start - b.start || a.end - b.end; });
    var kept = [];
    var lastEnd = -1;
    for (var j = 0; j < out.length; j++) {
      if (out[j].start < lastEnd) { continue; }
      kept.push(out[j]);
      lastEnd = out[j].end;
    }
    return kept;
  }
  function inlineFmt(s) {
    var h = esc(s);
    h = h.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
    h = h.replace(/（([A-E]+)对([^）]*)）/g, '<mark class="qz-ok">（$1对$2）</mark>');
    h = h.replace(/（([A-E]+)错([^）]*)）/g, '<mark class="qz-bad">（$1错$2）</mark>');
    return h;
  }
  /* annAnalyzeInline 把一行原始文本拆成逐 rune 的格式标记：
     · **bold** 的开合星号标 hidden（不显示，但 raw rune 偏移仍占位，历史批注 100% 兼容）；
     · 加粗内容标 bold；
     · （A对…）/（A错…）标 ok / bad。 */
  function annAnalyzeInline(line) {
    var runes = Array.from(String(line == null ? '' : line));
    var n = runes.length;
    var hidden = [], bold = [], sem = [];
    for (var z = 0; z < n; z++) { hidden[z] = false; bold[z] = false; sem[z] = ''; }
    var i = 0;
    while (i < n) {
      if (runes[i] === '*' && runes[i + 1] === '*') {
        var j = i + 2;
        var found = -1;
        while (j < n - 1) {
          if (runes[j] === '*' && runes[j + 1] === '*') { found = j; break; }
          j++;
        }
        if (found > i + 2) {
          var hasStar = false;
          for (var k = i + 2; k < found; k++) {
            if (runes[k] === '*') { hasStar = true; break; }
          }
          if (!hasStar) {
            hidden[i] = true; hidden[i + 1] = true;
            hidden[found] = true; hidden[found + 1] = true;
            for (var b = i + 2; b < found; b++) { bold[b] = true; }
            i = found + 2;
            continue;
          }
        }
      }
      i++;
    }
    var lineStr = runes.join('');
    function markSem(re, cls) {
      re.lastIndex = 0;
      var m;
      while ((m = re.exec(lineStr)) !== null) {
        if (!m[0]) { re.lastIndex++; continue; }
        var s16 = m.index;
        var e16 = m.index + m[0].length;
        var sr = Array.from(lineStr.slice(0, s16)).length;
        var er = Array.from(lineStr.slice(0, e16)).length;
        for (var r = sr; r < er && r < n; r++) {
          if (!sem[r]) { sem[r] = cls; }
        }
      }
    }
    markSem(/（([A-E]+)对([^）]*)）/g, 'ok');
    markSem(/（([A-E]+)错([^）]*)）/g, 'bad');
    return { runes: runes, hidden: hidden, bold: bold, sem: sem };
  }
  function renderRichRange(meta, rs, re) {
    var out = '';
    var i = Math.max(0, rs);
    var end = Math.min(meta.runes.length, re);
    while (i < end) {
      if (meta.hidden[i]) { i++; continue; }
      var b = !!meta.bold[i], s = meta.sem[i] || '';
      var text = meta.runes[i];
      var j = i + 1;
      while (j < end && !meta.hidden[j] && !!meta.bold[j] === b && (meta.sem[j] || '') === s) {
        text += meta.runes[j];
        j++;
      }
      var piece = esc(text);
      if (s === 'ok') { piece = '<mark class="qz-ok">' + piece + '</mark>'; }
      else if (s === 'bad') { piece = '<mark class="qz-bad">' + piece + '</mark>'; }
      if (b) { piece = '<strong>' + piece + '</strong>'; }
      out += piece;
      i = j;
    }
    return out;
  }
  function annBadgeIndex(ctx, item) {
    var list = ctx && ctx.items ? ctx.items : [];
    for (var i = 0; i < list.length; i++) {
      if (list[i] === item || (item && list[i] && item.id != null && String(list[i].id) === String(item.id))) {
        return i + 1;
      }
    }
    return 1;
  }
  function richLine(line, lineIdx, annItems, ctx) {
    var activeCtx = ctx || richAnnCtx;
    var cacheKey = (activeCtx
      ? (String(activeCtx.anchorKey || '') + '|' + String(activeCtx.field || '') + '|' + annVer)
      : 'plain') + '|' + lineIdx + '|' + fnv1a(String(line == null ? '' : line));
    var hit = richCacheGet(cacheKey);
    if (hit !== null) { return hit; }
    var kept = annItems && annItems.length ? annValidForLine(annItems, lineIdx, line) : [];
    if (!kept.length) {
      var fast = inlineFmt(line);
      var fastHtml = activeCtx
        ? ('<span class="qz-ann-ln" data-ann-line="' + lineIdx + '">' + fast + '</span>')
        : fast;
      richCacheSet(cacheKey, fastHtml);
      return fastHtml;
    }
    var meta = annAnalyzeInline(line);
    var out = '';
    var pos = 0;
    for (var i = 0; i < kept.length; i++) {
      var a = kept[i];
      if (a.start > pos) { out += renderRichRange(meta, pos, a.start); }
      var cls = 'qz-hl qz-hl-' + annColorName(annColorIdx(a.item.color));
      var idAttr = (a.item.id != null && a.item.id !== '')
        ? ' data-ann-id="' + esc(String(a.item.id)) + '"' : '';
      var badge = '<sup class="qz-ann-badge">' + annBadgeIndex(activeCtx, a.item) + '</sup>';
      out += '<mark class="' + cls + '"' + idAttr + '>' +
        renderRichRange(meta, a.start, a.end) + badge + '</mark>';
      pos = a.end;
    }
    if (pos < meta.runes.length) { out += renderRichRange(meta, pos, meta.runes.length); }
    var html = activeCtx
      ? ('<span class="qz-ann-ln" data-ann-line="' + lineIdx + '">' + out + '</span>')
      : out;
    richCacheSet(cacheKey, html);
    return html;
  }
  function rich(s) {
    var text = String(s == null ? '' : s).replace(/\r\n|\r/g, '\n');
    var lines = text.split('\n');
    var ctx = richAnnCtx;
    var items = ctx && ctx.items ? ctx.items : null;
    var out = [];
    for (var i = 0; i < lines.length; i++) {
      out.push(richLine(lines[i], i, items, ctx));
    }
    return out.join('<br>');
  }
  function withRichAnn(q, field, fn) {
    var prev = richAnnCtx;
    richAnnCtx = { anchorKey: annAnchorKey(q, field), field: field, items: annItemsFor(q, field) };
    try { return fn(); } finally { richAnnCtx = prev; }
  }
  /* richDoc 在 rich 的安全转义之上补块级标记：### 标题、> 引用、- 列表项与 GFM 表格。
     先按行切分、再逐行交给 rich()，因此行内的加粗与对错高亮照旧，而任何原始 HTML
     都会先被 esc() 转义——AI 返回的文本同样不能直接写进 innerHTML。 */

  /* ── 1.1 块级排版：richDoc 与 richAdvice 共用一份 ────────────────
     两份排版器各写一遍表格解析，是这类 AI 面板最常见的分叉：诊断里的表能横滚，
     学习建议里的表把 390px 撑破。这里只有一个解析器，两个入口只差段落外壳。 */
  function mdCells(line) {
    var t = String(line == null ? '' : line).trim();
    if (t.charAt(0) === '|') { t = t.slice(1); }
    if (t.charAt(t.length - 1) === '|') { t = t.slice(0, -1); }
    var out = [];
    var buf = '';
    for (var i = 0; i < t.length; i++) {
      var c = t.charAt(i);
      /* \| 是 GFM 的转义竖线：它属于单元格内容，不能当成列分隔。 */
      if (c === '\\' && t.charAt(i + 1) === '|') { buf += '|'; i++; continue; }
      if (c === '|') { out.push(buf.trim()); buf = ''; continue; }
      buf += c;
    }
    out.push(buf.trim());
    return out;
  }

  function mdIsSep(line) {
    if (String(line).indexOf('|') < 0) { return false; }
    var cells = mdCells(line);
    if (!cells.length) { return false; }
    for (var i = 0; i < cells.length; i++) {
      if (!/^:?-{2,}:?$/.test(cells[i].replace(/\s+/g, ''))) { return false; }
    }
    return true;
  }

  /* mdTable 包在 .qz-md-table-wrap 里：390px 的窄屏上，一张四列的表只要不横滚
     就会把整页撑宽，而横滚的是一个局部盒子，不是页面。 */
  function mdTable(head, rows) {
    var out = '<div class="qz-md-table-wrap"><table class="qz-md-table"><thead><tr>';
    for (var i = 0; i < head.length; i++) { out += '<th>' + rich(head[i]) + '</th>'; }
    out += '</tr></thead><tbody>';
    for (var r = 0; r < rows.length; r++) {
      out += '<tr>';
      for (var c = 0; c < head.length; c++) {
        out += '<td>' + rich(rows[r][c] === undefined ? '' : rows[r][c]) + '</td>';
      }
      out += '</tr>';
    }
    return out + '</tbody></table></div>';
  }

  /* mdBody 是唯一的块级排版器。advice 为真时段落用 <p>、列表用 <ul>，
     否则是紧凑的 <br> 流——两种外观，一份表格与标题解析。 */
  function mdBody(s, q, advice) {
    var savedAnn = richAnnCtx;
    richAnnCtx = null;
    var text = String(s == null ? '' : s).replace(/\r\n|\r/g, '\n');
    if (q) { text = resolveOptTokens(text, q); }
    var lines = text.split('\n');
    var out = '';
    var quote = [];
    var list = [];

    function flushQuote() {
      if (!quote.length) { return; }
      out += '<blockquote class="qz-ask-quote">' + quote.join('<br>') + '</blockquote>';
      quote = [];
    }
    function flushList() {
      if (!list.length) { return; }
      var body = '';
      for (var i = 0; i < list.length; i++) {
        body += advice ? '<li>' + rich(list[i]) + '</li>'
          : '<div class="qz-ask-li">' + rich(list[i]) + '</div>';
      }
      out += advice ? '<ul>' + body + '</ul>' : body;
      list = [];
    }

    for (var i = 0; i < lines.length; i++) {
      var ln = lines[i];
      /* 表格先于引用/列表判定：一个以 | 开头的行不会是列表项。 */
      if (ln.indexOf('|') >= 0 && i + 1 < lines.length && mdIsSep(lines[i + 1])) {
        flushQuote();
        flushList();
        var head = mdCells(ln);
        var rows = [];
        var j = i + 2;
        while (j < lines.length && lines[j].trim() && lines[j].indexOf('|') >= 0 &&
          !mdIsSep(lines[j])) {
          rows.push(mdCells(lines[j]));
          j++;
        }
        out += mdTable(head, rows);
        i = j - 1;
        continue;
      }
      if (/^>/.test(ln)) { flushList(); quote.push(rich(ln.replace(/^>\s?/, ''))); continue; }
      flushQuote();
      if (/^#{1,4}\s+/.test(ln)) {
        flushList();
        out += '<h3 class="qz-ask-h3">' + rich(ln.replace(/^#{1,4}\s+/, '')) + '</h3>';
      } else if (/^\s*[-*]\s+/.test(ln)) {
        list.push(ln.replace(/^\s*[-*]\s+/, ''));
      } else if (!ln.trim()) {
        flushList();
        if (advice) { continue; }
        out += '<br>';
      } else {
        flushList();
        out += advice ? '<p>' + rich(ln) + '</p>' : rich(ln) + '<br>';
      }
    }
    flushQuote();
    flushList();
    richAnnCtx = savedAnn;
    return out;
  }

  function richDoc(s, q) { return mdBody(s, q, false); }
  function letters(s) {
    var out = '';
    var t = String(s == null ? '' : s).toUpperCase();
    for (var i = 0; i < t.length; i++) {
      var c = t.charAt(i);
      if (c >= 'A' && c <= 'H' && out.indexOf(c) < 0) { out += c; }
    }
    return out.split('').sort().join('');
  }
  function isTyping(node) {
    if (!node) { return false; }
    var tag = (node.tagName || '').toLowerCase();
    if (tag === 'input' || tag === 'textarea' || tag === 'select') { return true; }
    return !!(node.isContentEditable || (node.closest && node.closest('[contenteditable="true"]')));
  }
  /* raf2 连跑两帧再动。首次打开抽屉/弹窗时，浏览器要在插入之后至少画一帧，
     .is-open 的 transition 才会真的从「关」跑到「开」；插进去的同一次任务里加类，
     初始值从未被采样，元素会直接出现在终点。 */
  function raf2(fn) {
    var r = (typeof window !== 'undefined' && window.requestAnimationFrame)
      ? function (f) { window.requestAnimationFrame(f); }
      : function (f) { setTimeout(f, 16); };
    r(function () { r(fn); });
  }

  /* ── 0.1 图标库：单色线性 SVG，与主站顶栏同规格 ──────────────────────
     1.6px 描边、currentColor、圆头圆角。颜色一律继承，浅色/深色/跟随系统三轨都不需要
     额外规则。这里没有 emoji，也没有三角、星形与叉号这类字符符号：它们在不同字体里宽度
     不同，而按钮热区是按 44px 画的。 */
  var ICON_PATHS = {
    back: '<path d="M15 4.5l-7.5 7.5 7.5 7.5"/>',
    next: '<path d="M9 4.5l7.5 7.5-7.5 7.5"/>',
    caret: '<path d="M9.5 5.5l6 6.5-6 6.5"/>',
    star: '<path d="M12 4.6l2.35 4.8 5.2.75-3.8 3.7.95 5.25-4.7-2.45-4.7 2.45.95-5.25-3.8-3.7 5.2-.75z"/>',
    starOn: '<path d="M12 4.6l2.35 4.8 5.2.75-3.8 3.7.95 5.25-4.7-2.45-4.7 2.45.95-5.25-3.8-3.7 5.2-.75z" fill="currentColor"/>',
    search: '<circle cx="10.8" cy="10.8" r="6.2"/><path d="M15.4 15.4L20 20"/>',
    gear: '<path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z"/><circle cx="12" cy="12" r="3"/>',
    close: '<path d="M6.2 6.2l11.6 11.6M17.8 6.2l-11.6 11.6"/>',
    sheet: '<rect x="4.2" y="4.2" width="15.6" height="15.6" rx="2.4"/><path d="M8 9.4h8M8 12.6h8M8 15.8h4.5"/>',
    more: '<circle cx="6.4" cy="12" r="1.15" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.15" fill="currentColor" stroke="none"/><circle cx="17.6" cy="12" r="1.15" fill="currentColor" stroke="none"/>',
    theme: '<circle cx="12" cy="12" r="4.4"/><path d="M12 2.4v2.2M12 19.4v2.2M2.4 12h2.2M19.4 12h2.2M5.2 5.2l1.6 1.6M17.2 17.2l1.6 1.6M18.8 5.2l-1.6 1.6M6.8 17.2l-1.6 1.6"/>',
    flag: '<path d="M6.2 20.4V4.6h11.2l-2.5 4.1 2.5 4.1H8.4"/>',
    check: '<path d="M5 12.4l4.6 4.6 9.4-9.4"/>',
    think: '<path d="M9 18h6M10 21h4M12 3a6 6 0 0 0-3.8 10.6c.7.6 1.2 1.4 1.3 2.4h5c.1-1 .6-1.8 1.3-2.4A6 6 0 0 0 12 3z"/>',
    shield: '<path d="M12 3l7 3v5c0 4.5-3 8.2-7 9.8C8 19.2 5 15.5 5 11V6l7-3z"/><path d="M9 12l2 2 4-4"/>',
    pencil: '<path d="M12 20h9M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4L16.5 3.5z"/>',
    trash: '<path d="M4 7h16M10 11v6M14 11v6M6 7l1 12a2 2 0 0 0 2 2h6a2 2 0 0 0 2-2l1-12M9 7V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v3"/>',
    lock: '<rect x="4.8" y="10.4" width="14.4" height="9.6" rx="2.2"/><path d="M8.4 10.4V8a3.6 3.6 0 0 1 7.2 0v2.4"/>'
  };
  function svg(name) {
    return '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" ' +
      'stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">' +
      (ICON_PATHS[name] || '') + '</svg>';
  }
  function iconBtn(name, label, cls) {
    var b = el('button', 'qz-icon' + (cls ? ' ' + cls : ''));
    b.type = 'button';
    if (label) { b.setAttribute('aria-label', label); b.title = label; }
    b.innerHTML = svg(name);
    return b;
  }
  function iconSpan(name, cls) {
    var s = el('span', cls || 'qz-caret');
    s.innerHTML = svg(name);
    return s;
  }
  function caretBtn(expanded, label) {
    var b = el('button', 'qz-caret qz-caret-btn');
    b.type = 'button';
    b.innerHTML = svg('caret');
    b.setAttribute('aria-expanded', expanded ? 'true' : 'false');
    if (label) { b.setAttribute('aria-label', label); }
    return b;
  }

  /* ── 1. 状态 ──────────────────────────────────────────────────────── */

  function diffLabel(d) {
    var n = num(d, 0);
    switch (n) {
      case 1: return '难度 Ⅰ';
      case 2: return '难度 Ⅱ';
      case 3: return '难度 Ⅲ';
      case 4: return '难度 Ⅳ';
      case 5: return '难度 Ⅴ';
      default: return '';
    }
  }

  var initialTab = String(root.getAttribute('data-initial-tab') || '').trim();
  if (initialTab === 'home' || !/^(plan|chapter|exam|search|wrong|fav|rank)$/.test(initialTab)) { initialTab = 'plan'; }

  var S = {
    /* 'plan' 是默认工作台门户；任何旧 'home' 都归一化为 'plan'。 */
    tab: initialTab,
    view: initialTab,
    gate: root.getAttribute('data-gate-enabled') === '1',
    boot: null,
    prefs: {
      autoNext: false, autoNextDelayMs: 600, autoExpandExplain: true, autoScrollToExplain: true,
      shuffleOptions: false, fontSize: 'md',
      reciteDefault: false, activePlanID: '', themeHint: 'system', nickname: '',
      refreshHour: 2, masterStreakAfterWrong: 4,
      /* 记忆相关的四个偏好。布尔值用「不等于 false」读，因此一个缺字段的旧偏好块
         仍然读作开启——默认值才是多数读者想要的行为，省略该键不该静默关掉它。 */
      rTarget: 0.90, fuzzEnabled: true, shuffleFlashback: true, timezone: 'Asia/Shanghai',
      quickSlashEnabled: false, extraGroupSize: 10,
      expSimDedupEnabled: false, expSimDedupThreshold: 0.85
    },
    recite: false,
    bank: 'kaoyan',
    trees: {},
    open: {},
    filter: '',
    chapterFilter: { bank: '', qModes: {}, typeStrs: {} },
    chapterFacetTypes: [],
    wb: null,
    summary: null,
    detail: {
      planID: '', plan: null, data: null, loading: false, error: '', aiBusy: false, pushed: false,
      days: 14,
      /* forecast 是 GET /plans/:id/forecast 的原始载荷（三分支 + 观察期 + 反压建议），
         preset 是读者在观察期里点中的那一档冷启动基准。两者都不落库：
         预测只是预览与建议，配额永远要读者自己确认。 */
      forecast: null, preset: ''
    },
    search: {
      q: '', bank: '', subjectId: '', chapterId: '', typeStr: '', difficulty: '', status: '', dup: false,
      subjects: [], chapters: [], types: [],
      items: [], total: 0, offset: 0, loading: false, ran: false
    },
    board: {
      tab: 'wrong', items: [], total: 0, offset: 0, loading: false,
      bank: '', subjectId: '', chapterId: '', typeStr: '', status: '',
      subjects: [], chapters: [], types: []
    },
    ask: { open: false, busy: false, qid: '', q: null },
    rank: { range: 'all', sort: 'done', data: null, loading: false, error: '' },
    daily: null,
    /* #6 批注缓存：anchorKey（题干用 qid，病例用 groupKey）-> items[]。 */
    ann: {},
    /* #13 反压弹窗每个计划只弹一次（同一会话内）。 */
    bpShown: {}
  };

  /* 门户底部的 7 项次级纯文字导航条。自定义题库的导入、改名与删除都在最后一页，
     章节刷题因此回到「选一个库开始刷」这一件事上。 */
  var TABS = [
    { id: 'chapter', label: '章节刷题' },
    { id: 'exam', label: '模拟考场' },
    { id: 'search', label: '专项搜题' },
    { id: 'wrong', label: '错题本', count: 'wrongBookCount' },
    { id: 'fav', label: '收藏夹', count: 'favoriteCount' },
    { id: 'rank', label: '排行榜' },
    { id: 'banks', label: '题库管理' }
  ];

  /* 题库里真实出现过的全部 type_str。少一个，计划编辑器与搜题页就永远筛不到那一类题；
     清单来自 storage/database/quiz-bank.sqlite3 的 group by，不是猜的。 */
  var TYPE_STR_CHOICES = [
    'A1型题', 'A2型题', 'A3/A4型题', 'B型题', 'X型题',
    '单选题', '多选题', '判断题',
    '名词解释', '简答题', '填空题', '论述题', '病例分析', '病史采集'
  ];
  /* qMode 是题库冻结的四值契约，与服务端 dto/quiz_v2_dto.go 完全一致：
     1 单选（A1/A2/A3-A4/B型）、2 多选（多选题/X型）、3 判断（对/错）、4 主观（名词解释/简答/
     填空/论述/病例分析/病史采集）。UI 的渲染与提交都只看这一个字段，题型字符串只用来显示标签。 */
  var QMODE_CHOICES = [
    { id: 1, label: '单选' },
    { id: 2, label: '多选' },
    { id: 3, label: '判断' },
    { id: 4, label: '主观' }
  ];
  /* 客观题 = 1/2/3，主观题 = 4。药丸里的「客观 / 主观」是这两个集合的快捷方式，
     它发出去的是 qModes 数组，不是另一个维度。 */
  var OBJECTIVE_MODES = [1, 2, 3];

  /* normBreakdown 把服务端 { qMode, typeStr, count } 列表收敛成稳定数组。
     /tree 的 node.typeBreakdown、/plans/estimate 的 byTypeBreakdown 与
     /questions/facets 的 types 共用这一形状。 */
  function normBreakdown(list) {
    var raw = arr(list);
    var out = [];
    for (var i = 0; i < raw.length; i++) {
      var it = raw[i] || {};
      var ts = String(pick(it, ['typeStr', 'type', 'name'], '') || '').trim();
      if (!ts) { continue; }
      out.push({
        qMode: num(pick(it, ['qMode', 'mode'], 0), 0),
        typeStr: ts,
        count: num(pick(it, ['count'], 0), 0)
      });
    }
    return out;
  }

  /* breakdownByType 按 typeStr 聚合（同一题型若跨 qMode 出现则合并计数），
     已知题型按 TYPE_STR_CHOICES 顺序排，未知题型（如 C型题）保留服务端顺序追加。 */
  function breakdownByType(list) {
    var items = normBreakdown(list);
    var map = {}, order = [];
    for (var i = 0; i < items.length; i++) {
      var it = items[i];
      if (!map[it.typeStr]) {
        map[it.typeStr] = { typeStr: it.typeStr, qMode: it.qMode, count: 0 };
        order.push(it.typeStr);
      }
      map[it.typeStr].count += it.count;
      if (!map[it.typeStr].qMode && it.qMode) { map[it.typeStr].qMode = it.qMode; }
    }
    var rank = {}, idx = {};
    for (var r = 0; r < TYPE_STR_CHOICES.length; r++) { rank[TYPE_STR_CHOICES[r]] = r; }
    for (var j = 0; j < order.length; j++) { idx[order[j]] = j; }
    order.sort(function (a, b) {
      var ra = rank[a] !== undefined ? rank[a] : 1000 + idx[a];
      var rb = rank[b] !== undefined ? rank[b] : 1000 + idx[b];
      return ra - rb;
    });
    return order.map(function (k) { return map[k]; });
  }

  function breakdownSummary(list, maxItems) {
    var items = breakdownByType(list).filter(function (t) { return t.count > 0; });
    if (!items.length) { return ''; }
    var n = maxItems || 3;
    var parts = [];
    for (var i = 0; i < items.length && i < n; i++) {
      parts.push(items[i].typeStr + ' ' + items[i].count);
    }
    return parts.join(' · ') + (items.length > n ? ' 等' : '');
  }

  function breakdownTitle(list) {
    var items = breakdownByType(list).filter(function (t) { return t.count > 0; });
    if (!items.length) { return ''; }
    return '题型分布：' + items.map(function (t) {
      return t.typeStr + ' ' + t.count + ' 题';
    }).join('，');
  }

  /* renderBreakdownPills 是计划编辑器与自定义模考共用的动态细分题型条：
     · 只列出当前范围真实出现（count > 0）的题型，不再写死 14 项；
     · 已勾选但在当前范围为 0 题的旧选项保留为告警药丸「当前范围 0 题」，方便取消；
     · 所属 qMode 未勾选时置灰并标注，避免「勾了细分题型却因大类没勾而 0 题」的困惑。
     breakdown 为 null 时退回固定清单（旧接口缺字段时的兜底）。 */
  function renderBreakdownPills(host, breakdown, selectedMap, qModesMap, onToggle, emptyText) {
    clear(host);
    if (breakdown === null) {
      TYPE_STR_CHOICES.forEach(function (t) {
        var onNow = !!selectedMap[t];
        var b = el('button', 'qz-pill qz-type-pill' + (onNow ? ' is-on' : ''), t);
        b.type = 'button';
        b.setAttribute('data-type', t);
        on(b, 'click', function () {
          selectedMap[t] = !selectedMap[t];
          if (onToggle) { onToggle(t, selectedMap[t]); }
        });
        host.appendChild(b);
      });
      return;
    }
    var items = breakdownByType(breakdown);
    var present = {};
    var shown = 0;
    items.forEach(function (it) {
      if (it.count <= 0) { return; }
      var ts = it.typeStr;
      present[ts] = true;
      shown++;
      /* 填空题跨库语义不同：final 库是 q_mode=1（单选），school 库是 q_mode=4（主观）。
         这里按题型名统一提示语义，不因所属 qMode 未勾选而置灰，避免同一题型在两个库
         一个能点、一个「未选」的割裂显示。 */
      var isFillBlank = ts === '填空题';
      var modeOn = isFillBlank || !qModesMap || !it.qMode || !!qModesMap[it.qMode];
      var onNow = !!selectedMap[ts];
      var b = el('button', 'qz-pill qz-type-pill' + (onNow ? ' is-on' : '') + (!modeOn ? ' is-muted' : ''), ts);
      b.type = 'button';
      b.setAttribute('data-type', ts);
      if (it.qMode) { b.setAttribute('data-qmode', String(it.qMode)); }
      b.appendChild(el('span', 'qz-pill-n', String(it.count)));
      if (isFillBlank) {
        b.setAttribute('data-cross-qmode', '1');
        b.title = '填空题在不同题库可能归属单选或主观，按题型名跨库统一筛选';
      }
      if (!modeOn) {
        var modeLabel = '';
        for (var m = 0; m < QMODE_CHOICES.length; m++) {
          if (QMODE_CHOICES[m].id === it.qMode) { modeLabel = QMODE_CHOICES[m].label; break; }
        }
        b.appendChild(el('span', 'qz-pill-warn', modeLabel ? '（' + modeLabel + '未选）' : '（大类未选）'));
        b.title = '所属大类题型「' + (modeLabel || '未选') + '」未勾选，勾选此细分题型也不会出题';
      }
      on(b, 'click', function () {
        selectedMap[ts] = !selectedMap[ts];
        if (onToggle) { onToggle(ts, selectedMap[ts]); }
      });
      host.appendChild(b);
    });
    var missing = [];
    for (var k in selectedMap) {
      if (Object.prototype.hasOwnProperty.call(selectedMap, k) && selectedMap[k] && !present[k]) {
        missing.push(k);
      }
    }
    missing.forEach(function (ts) {
      shown++;
      var mb = el('button', 'qz-pill qz-type-pill is-on is-zero', ts);
      mb.type = 'button';
      mb.setAttribute('data-type', ts);
      mb.setAttribute('data-zero', '1');
      mb.appendChild(el('span', 'qz-pill-warn', '当前范围 0 题'));
      mb.title = '当前范围没有「' + ts + '」题，点击取消勾选';
      on(mb, 'click', function () {
        selectedMap[ts] = false;
        if (onToggle) { onToggle(ts, false); }
      });
      host.appendChild(mb);
    });
    if (!shown) {
      host.appendChild(el('span', 'qz-dim qz-type-empty', emptyText || '当前范围暂无细分题型'));
    }
  }

  /* fetchFacets 是搜题 / 错题本 / 收藏夹 / 章节页共用的级联分面接口。
     错题本与收藏夹只用它，绝不退回整库 GetTree 的统计口径。 */
  function fetchFacets(mode, bank, subjectId, chapterId) {
    var parts = ['mode=' + encodeURIComponent(String(mode || 'search'))];
    if (bank) { parts.push('bank=' + encodeURIComponent(bank)); }
    if (subjectId) { parts.push('subject_id=' + encodeURIComponent(subjectId)); }
    if (chapterId) { parts.push('chapter_id=' + encodeURIComponent(chapterId)); }
    return apiGet(API + '/questions/facets?' + parts.join('&')).then(function (r) {
      function mapNodes(list, keys) {
        return arr(list).map(function (it) {
          var o = it || {};
          return {
            id: String(pick(o, keys, '') || ''),
            title: String(pick(o, ['title', 'name'], '') || ''),
            count: num(pick(o, ['count'], 0), 0)
          };
        }).filter(function (x) { return !!x.id; });
      }
      var types = normBreakdown(r && r.types).filter(function (t) { return t.count > 0; }).map(function (t) {
        return { id: t.typeStr, typeStr: t.typeStr, qMode: t.qMode, count: t.count };
      });
      return {
        subjects: mapNodes(r && r.subjects, ['id', 'nodeId', 'subjectId']),
        chapters: mapNodes(r && r.chapters, ['id', 'nodeId', 'chapterId']),
        types: types
      };
    });
  }

  function fillFacetSelect(sel, placeholder, items, currentVal) {
    clear(sel);
    var o0 = el('option');
    o0.value = '';
    o0.textContent = placeholder;
    sel.appendChild(o0);
    var seen = {};
    arr(items).forEach(function (it) {
      var id = String(it.id || it.typeStr || '');
      if (!id || seen[id]) { return; }
      seen[id] = true;
      var opt = el('option');
      opt.value = id;
      opt.textContent = String(it.title || it.typeStr || id) + (it.count ? '（' + it.count + '）' : '');
      sel.appendChild(opt);
    });
    if (currentVal && !seen[currentVal]) {
      var extra = el('option');
      extra.value = currentVal;
      extra.textContent = currentVal;
      sel.appendChild(extra);
    }
    sel.value = currentVal || '';
  }

  /* collectTreeTypes 从已加载的目录树节点里汇总 typeBreakdown，作为章节页分面失败时的兜底。 */
  function collectTreeTypes(nodes) {
    var map = {}, order = [];
    (function walk(list) {
      arr(list).forEach(function (n) {
        var tb = normBreakdown(pick(n, ['typeBreakdown'], []));
        for (var i = 0; i < tb.length; i++) {
          var it = tb[i];
          if (it.count <= 0) { continue; }
          if (!map[it.typeStr]) {
            map[it.typeStr] = { id: it.typeStr, typeStr: it.typeStr, qMode: it.qMode, count: it.count };
            order.push(it.typeStr);
          } else if (it.count > map[it.typeStr].count) {
            map[it.typeStr].count = it.count;
          }
        }
        if (arr(n && n.children).length) { walk(n.children); }
      });
    })(nodes);
    var list = order.map(function (k) { return map[k]; });
    var rank = {};
    for (var r = 0; r < TYPE_STR_CHOICES.length; r++) { rank[TYPE_STR_CHOICES[r]] = r; }
    list.sort(function (a, b) {
      var ra = rank[a.typeStr] !== undefined ? rank[a.typeStr] : 1000;
      var rb = rank[b.typeStr] !== undefined ? rank[b.typeStr] : 1000;
      return ra - rb;
    });
    return list;
  }

  /* appendNodeTypes 在树节点行 / 章节行上追加轻量题型分布摘要与完整 tooltip。 */
  function appendNodeTypes(parent, node, maxItems, cls) {
    var tb = normBreakdown(pick(node, ['typeBreakdown'], []));
    if (!tb.length) { return null; }
    var sum = breakdownSummary(tb, maxItems || 3);
    if (!sum) { return null; }
    var badge = el('span', cls || 'qz-node-types', sum);
    badge.title = breakdownTitle(tb);
    parent.appendChild(badge);
    return badge;
  }

  /* ── 2. 接口 ──────────────────────────────────────────────────────── */
  /* 一个薄封装，只做三件事：带 cookie、按 content-type 解 JSON、把非 2xx 变成异常。
     服务端的错误体是 {error}，这里把它原样带进 Error，调用方才能显示人话。 */

  /* ── 2.1 重试白名单（Ops-1 / #5.5） ────────────────────────────────
     只有两种请求可以自动重发：
       1) GET —— 幂等，再读一次没有副作用；
       2) POST /api/blog/quiz/answer —— body 在发出前就冻结，attemptId 原样带回，
          服务端按它去重，因此重发不会把这题算两遍（action: "learned" 也走这一条）。
     其余写请求一律不重试：/feedback、/annotations、/retract、/plans 的保存都是非幂等突变，
     重发会把读者的一次点击变成两次写入。
     5 次共 17 秒：再长读者就该看到一个结论，而不是一个还在转的按钮。 */
  var RETRY_DELAYS = [1000, 2000, 3000, 5000, 6000];
  var retryHintText = '服务更新或网络波动，正在无感重试...';
  var retryNode = null;
  var retryPending = 0;
  var retryClearTimer = 0;

  function delay(ms) {
    return new Promise(function (resolve) { setTimeout(resolve, ms); });
  }

  /* retryHint 是顶部那条微弱提示。它不拦任何操作，也不用对话框：
     一次 502 只值得一行灰字，读者手里这一题不该被打断。 */
  function retryHint(attempt) {
    if (typeof document === 'undefined' || !document.body) { return; }
    if (!retryNode) {
      retryNode = el('div', 'qz-retry-bar qz-float');
      retryNode.id = 'qz-retry-bar';
      retryNode.hidden = true;
      document.body.appendChild(retryNode);
    }
    if (retryClearTimer) { clearTimeout(retryClearTimer); retryClearTimer = 0; }
    retryNode.textContent = retryHintText +
      (num(attempt, 0) > 0 ? '（第 ' + num(attempt, 0) + ' 次）' : '');
    retryNode.hidden = false;
  }

  function retrySettle() {
    if (retryPending > 0) { return; }
    if (!retryNode) { return; }
    retryNode.hidden = true;
    retryClearTimer = setTimeout(function () {
      retryClearTimer = 0;
      if (retryNode && retryNode.parentNode) { retryNode.parentNode.removeChild(retryNode); }
      retryNode = null;
    }, 420);
  }

  function retryableReq(method, path) {
    var m = String(method || 'GET').toUpperCase();
    var p = String(path || '');
    /* 重型聚合接口不做自动重试：/queue、/plans/estimate、/tree 与 /questions/facets 一旦 504，
       重发只会把后端压力放大数倍，也会把读者拖进十几秒的等待。 */
    if (p.indexOf(API + '/plans/') === 0 && p.indexOf('/queue') >= 0) { return false; }
    if (p.indexOf(API + '/plans/') === 0 && p.indexOf('/extra-group') >= 0) { return false; }
    if (p.indexOf(API + '/plans/') === 0 && p.indexOf('/ramp-restart') >= 0) { return false; }
    if (p.indexOf(API + '/plans/') === 0 && p.indexOf('/analytics') >= 0) { return false; }
    if (p.indexOf(API + '/questions/ai-explain') === 0) { return false; }
    if (p.indexOf(API + '/plans/estimate') === 0) { return false; }
    if (p.indexOf(API + '/tree') === 0) { return false; }
    if (p.indexOf(API + '/questions/facets') === 0) { return false; }
    if (p.indexOf(API + '/import-guest-progress') === 0) { return false; }
    if (m === 'GET') { return true; }
    return m === 'POST' && String(path) === API + '/answer';
  }

  /* transientErr 只认「再试一次可能就好了」的失败：网关错误与根本没拿到响应。
     4xx 是服务端明确的拒绝，重试五次只会把同一个错误说五遍。
     主动取消或超时产生的 AbortError 绝不能重试。 */
  function transientErr(err) {
    if (!err) { return false; }
    if (err.name === 'AbortError') { return false; }
    var st = num(err.status, 0);
    if (!st) { return true; }
    return st === 502 || st === 503 || st === 504;
  }

  function req(method, path, body, hooks) {
    if (window.__qzGuestFetch) {
      return window.__qzGuestFetch(method, path, body, hooks);
    }
    var opt = { method: method, credentials: 'same-origin', headers: {} };
    if (body !== undefined && body !== null) {
      opt.headers['Content-Type'] = 'application/json';
      /* 序列化一次就冻结：重发必须是同一串字节，attemptId 也在里面。 */
      opt.body = JSON.stringify(body);
    }
    var allowRetry = retryableReq(method, path);
    var extSignal = (hooks && hooks.signal) ? hooks.signal : null;
    var useTimeout = !(hooks && hooks.noTimeout);
    var chain = false;
    function settle() {
      if (chain) { chain = false; retryPending = Math.max(0, retryPending - 1); }
      retrySettle();
    }
    function send(tryIndex) {
      var timer = 0;
      var ctrl = null;
      var onExtAbort = null;
      function cleanup() {
        if (timer) { clearTimeout(timer); timer = 0; }
        if (onExtAbort && extSignal && typeof extSignal.removeEventListener === 'function') {
          try { extSignal.removeEventListener('abort', onExtAbort); } catch (e0) {}
          onExtAbort = null;
        }
      }
      if (extSignal && extSignal.aborted) {
        var ae = new Error('请求已取消');
        ae.name = 'AbortError';
        settle();
        if (hooks && hooks.onGiveUp) {
          try { hooks.onGiveUp(ae); } catch (e1) {}
        }
        return Promise.reject(ae);
      }
      if (typeof AbortController === 'function') {
        ctrl = new AbortController();
        if (extSignal && typeof extSignal.addEventListener === 'function') {
          onExtAbort = function () {
            try { ctrl.abort(); } catch (e2) {}
          };
          try { extSignal.addEventListener('abort', onExtAbort); } catch (e3) {}
        }
        if (useTimeout) {
          timer = setTimeout(function () {
            timer = 0;
            try { ctrl.abort(); } catch (e4) {}
          }, 25000);
        }
        opt.signal = ctrl.signal;
      } else if (extSignal) {
        opt.signal = extSignal;
      }
      return fetch(path, opt).then(function (res) {
        cleanup();
        var ct = res.headers.get('content-type') || '';
        if (ct.indexOf('application/json') >= 0) {
          return res.json().then(function (data) {
            if (!res.ok) {
              var e = new Error((data && (data.error || data.message)) || ('HTTP ' + res.status));
              e.status = res.status;
              e.data = data;
              throw e;
            }
            return data;
          });
        }
        if (!res.ok) {
          var e2 = new Error('HTTP ' + res.status);
          e2.status = res.status;
          throw e2;
        }
        return res.text();
      }).catch(function (err) {
        cleanup();
        if (allowRetry && tryIndex < RETRY_DELAYS.length && transientErr(err)) {
          if (!chain) { chain = true; retryPending++; }
          retryHint(tryIndex + 1);
          if (hooks && hooks.onRetry) {
            try { hooks.onRetry(tryIndex + 1); } catch (e5) {}
          }
          return delay(RETRY_DELAYS[tryIndex]).then(function () { return send(tryIndex + 1); });
        }
        settle();
        if (hooks && hooks.onGiveUp) {
          try { hooks.onGiveUp(err); } catch (e6) {}
        }
        throw err;
      });
    }
    return send(0).then(function (r) {
      settle();
      return r;
    });
  }
  function apiGet(path, hooks) { return req('GET', path, null, hooks); }
  function apiPost(path, body, hooks) { return req('POST', path, body || {}, hooks); }
  function apiPatch(path, body, hooks) { return req('PATCH', path, body || {}, hooks); }
  function apiDel(path, hooks) { return req('DELETE', path, null, hooks); }

  /* ── 3. 字号、偏好与主题 ──────────────────────────────────────────── */

  /* applyFont 是字号开关唯一的作用点。
     --qz-scale 声明在 :root 上，样式表里四个字号档位全部乘它；这里只改 <html> 上的内联值，
     于是整页（题干、选项、按钮、徽章）一起变，而不是「按钮高亮搬了个家」。
     绝不写任何内联 fontSize：那会把某几个节点钉死在像素上，字号开关从此只影响一半。 */
  function applyFont(size) {
    if (size !== 'sm' && size !== 'lg') { size = 'md'; }
    S.prefs.fontSize = size;
    var scale = size === 'sm' ? '0.9' : (size === 'lg' ? '1.15' : '1');
    var de = document.documentElement;
    if (de) {
      if (de.style && de.style.setProperty) { de.style.setProperty('--qz-scale', scale); }
      if (de.dataset) { de.dataset.qzFont = size; }
    }
    if (root) {
      if (root.dataset) { root.dataset.qzFont = size; }
      root.className = String(root.className || '').replace(/\s*qz-font-(sm|md|lg)/g, '') +
        ' qz-font-' + size;
    }
  }

  function normalizeAutoNextDelay(v) {
    var n = num(v, 600);
    if (n === 300 || n === 600 || n === 1000 || n === 1500 || n === 2000) { return n; }
    return 600;
  }
  function autoNextSecondsText(ms) {
    return (normalizeAutoNextDelay(ms) / 1000).toFixed(1);
  }

  function normalizeExtraGroupSize(v) {
    var n = num(v, 10);
    if (n === 5 || n === 10 || n === 15 || n === 20) { return n; }
    return 10;
  }
  function normalizeSimDedupThreshold(v) {
    var n = num(v, 0.85);
    if (!(n > 0)) { return 0.85; }
    if (n < 0.70) { return 0.70; }
    if (n > 0.98) { return 0.98; }
    return Math.round(n * 100) / 100;
  }

  function mergePrefs(p) {
    S.prefs.autoNext = !!pick(p, ['autoNext'], false);
    S.prefs.autoNextDelayMs = normalizeAutoNextDelay(pick(p, ['autoNextDelayMs'], 600));
    S.prefs.autoExpandExplain = pick(p, ['autoExpandExplain'], undefined) !== false;
    S.prefs.autoScrollToExplain = pick(p, ['autoScrollToExplain'], undefined) !== false;
    S.prefs.shuffleOptions = !!pick(p, ['shuffleOptions'], false);
    S.prefs.fontSize = pick(p, ['fontSize'], 'md');
    S.prefs.reciteDefault = !!pick(p, ['reciteDefault'], false);
    S.prefs.activePlanID = String(pick(p, ['activePlanId', 'activePlanID'], ''));
    S.prefs.themeHint = String(pick(p, ['themeHint'], 'system'));
    S.prefs.nickname = String(pick(p, ['nickname'], ''));
    S.prefs.refreshHour = num(pick(p, ['refreshHour'], 2), 2);
    S.prefs.masterStreakAfterWrong = num(pick(p, ['masterStreakAfterWrong'], 4), 4);
    S.prefs.rTarget = num(pick(p, ['rTarget'], 0.90), 0.90);
    S.prefs.fuzzEnabled = pick(p, ['fuzzEnabled'], undefined) !== false;
    S.prefs.shuffleFlashback = pick(p, ['shuffleFlashback'], undefined) !== false;
    S.prefs.timezone = String(pick(p, ['timezone'], 'Asia/Shanghai'));
    S.prefs.quickSlashEnabled = pick(p, ['quickSlashEnabled'], undefined) === true;
    S.prefs.extraGroupSize = normalizeExtraGroupSize(pick(p, ['extraGroupSize'], 10));
    S.prefs.expSimDedupEnabled = pick(p, ['expSimDedupEnabled'], undefined) === true;
    S.prefs.expSimDedupThreshold = normalizeSimDedupThreshold(pick(p, ['expSimDedupThreshold'], 0.85));
  }

  function savePrefs() {
    return apiPost(API + '/prefs', {
      autoNext: !!S.prefs.autoNext,
      autoNextDelayMs: normalizeAutoNextDelay(S.prefs.autoNextDelayMs),
      autoExpandExplain: S.prefs.autoExpandExplain !== false,
      autoScrollToExplain: S.prefs.autoScrollToExplain !== false,
      shuffleOptions: !!S.prefs.shuffleOptions,
      fontSize: S.prefs.fontSize,
      reciteDefault: !!S.prefs.reciteDefault,
      activePlanId: S.prefs.activePlanID || '',
      themeHint: S.prefs.themeHint || 'system',
      nickname: String(S.prefs.nickname || ''),
      refreshHour: num(S.prefs.refreshHour, 2),
      masterStreakAfterWrong: num(S.prefs.masterStreakAfterWrong, 4),
      rTarget: num(S.prefs.rTarget, 0.90),
      fuzzEnabled: S.prefs.fuzzEnabled !== false,
      shuffleFlashback: S.prefs.shuffleFlashback !== false,
      timezone: String(S.prefs.timezone || 'Asia/Shanghai'),
      quickSlashEnabled: !!S.prefs.quickSlashEnabled,
      extraGroupSize: normalizeExtraGroupSize(S.prefs.extraGroupSize),
      expSimDedupEnabled: !!S.prefs.expSimDedupEnabled,
      expSimDedupThreshold: normalizeSimDedupThreshold(S.prefs.expSimDedupThreshold)
    }).catch(function () {
      toast('设置没能同步到云端，本次仍然生效', true);
    });
  }

  function themeNow() {
    var h = document.documentElement;
    if (h && h.classList) {
      if (h.classList.contains('dark')) { return 'dark'; }
      if (h.classList.contains('light')) { return 'light'; }
    }
    var btn = document.getElementById('fns-theme');
    var dm = btn && btn.getAttribute ? String(btn.getAttribute('data-mode') || '').trim() : '';
    if (dm === 'dark' || dm === 'light' || dm === 'system') { return dm; }
    try {
      var v = String(localStorage.getItem(THEME_KEY) || '').trim();
      if (v === 'dark' || v === 'light' || v === 'system') { return v; }
    } catch (e) {}
    return 'system';
  }
  /* 主题切换先同步写入 localStorage，再交给主站的 window.fnsApplyTheme：
     主站的 fnsApplyTheme 只负责切 <html> 类、内联底色与广播 fns:theme，不写 localStorage
     （只有顶栏按钮的点击监听写）。不在这里先落盘的话，切完深色再打开「更多」浮层时，
     localStorage 里还是旧值，菜单会滞后把上一档标成「当前」，刷新后也会回退。 */
  function applyTheme(mode) {
    if (mode !== 'dark' && mode !== 'light') { mode = 'system'; }
    S.prefs.themeHint = mode;
    try { localStorage.setItem(THEME_KEY, mode); } catch (e) {}
    if (typeof window.fnsApplyTheme === 'function') {
      try { window.fnsApplyTheme(mode); return; } catch (e) {}
    }
    var h = document.documentElement;
    if (!h) { return; }
    h.classList.remove('dark', 'light');
    if (mode === 'dark') { h.classList.add('dark'); }
    else if (mode === 'light') { h.classList.add('light'); }
  }

  /* ── 4. 提示条、加载与空态 ────────────────────────────────────────── */

  var toastNode = null, toastTimer = 0;
  /* Toast 走 .is-open：样式表里它 opacity:0，直接 remove 会让文字在半透明状态被抽走。
     先摘类、等过渡结束再隐藏，读者看到的是淡出而不是闪掉。 */
  function toast(msg, bad) {
    if (!toastNode) {
      toastNode = el('div', 'qz-toast qz-float');
      toastNode.id = 'qz-toast';
      document.body.appendChild(toastNode);
    }
    toastNode.textContent = String(msg);
    toastNode.className = 'qz-toast qz-float' + (bad ? ' is-bad' : '');
    toastNode.hidden = false;
    raf2(function () { if (toastNode) { toastNode.classList.add('is-open'); } });
    if (toastTimer) { clearTimeout(toastTimer); }
    toastTimer = setTimeout(function () {
      toastTimer = 0;
      if (!toastNode) { return; }
      toastNode.classList.remove('is-open');
      setTimeout(function () { if (toastNode && !toastNode.classList.contains('is-open')) { toastNode.hidden = true; } }, 220);
    }, bad ? 4200 : 2400);
  }
  /* toastAction 是带一个动作键的提示。它和 toast 分开，因为 toast 每次用 textContent
     覆盖自己：往里塞一个按钮，下一句话出现的同一刻就被整块抹掉。
     「已会」误按后的撤回窗口就是这 10 秒。 */
  function toastAction(msg, label, onIt, ms) {
    var old = qs('#qz-toast-act', document.body);
    if (old && old.parentNode) { old.parentNode.removeChild(old); }
    var box = el('div', 'qz-toast is-act qz-float');
    box.id = 'qz-toast-act';
    box.appendChild(el('span', 'qz-toast-t', String(msg)));
    var b = el('button', 'qz-toast-b', label);
    b.type = 'button';
    on(b, 'click', function () {
      if (box.parentNode) { box.parentNode.removeChild(box); }
      onIt();
    });
    box.appendChild(b);
    document.body.appendChild(box);
    raf2(function () { if (box.parentNode) { box.classList.add('is-open'); } });
    setTimeout(function () {
      box.classList.remove('is-open');
      setTimeout(function () {
        if (box && box.parentNode) { box.parentNode.removeChild(box); }
      }, 240);
    }, num(ms, 10000));
  }
  function loading(host, text) {
    var box = el('div', 'qz-loading');
    box.appendChild(document.createTextNode(text || '加载中'));
    box.appendChild(el('span', 'qz-dot'));
    box.appendChild(el('span', 'qz-dot'));
    box.appendChild(el('span', 'qz-dot'));
    host.appendChild(box);
    return box;
  }
  function emptyBox(title, text) {
    var box = el('div', 'qz-empty');
    if (title) { box.appendChild(el('b', null, title)); }
    if (text) { box.appendChild(document.createTextNode(text)); }
    return box;
  }
  function barRow(label, value, total) {
    var row = el('div', 'qz-bar-row');
    row.appendChild(el('span', null, label));
    var bar = el('div', 'qz-bar');
    var fill = el('i');
    fill.style.width = pct(value, total) + '%';
    bar.appendChild(fill);
    row.appendChild(bar);
    return row;
  }


  /* ── 5. 外壳与启动 ──────────────────────────────────────────────────
     外壳只有两样东西：#qz-view（视图宿主）与按需插入的迁移横幅。焦点主页自己带顶行，
     所以这里没有全局页签栏——上一版那 6 个页签 + 5 个圆钮在手机上吃掉 24% 的视口，
     而读者进来要做的只有一件事：开始今天的学习。 */

  var viewHost = null;

  function buildShell() {
    clear(root);
    viewHost = el('div');
    viewHost.id = 'qz-view';
    root.appendChild(viewHost);
  }

  function boot() {
    buildShell();
    apiGet(API + '/bootstrap').then(function (d) {
      S.boot = d || {};
      if (S.boot.prefs) { mergePrefs(S.boot.prefs); }
      applyFont(S.prefs.fontSize);
      S.recite = !!S.prefs.reciteDefault;
      if (S.boot.available === false) { paintUnavailable(); return; }
      ensureBank();
      paintView();
      checkMigrate();
    }).catch(function (err) {
      paintFatal(err);
    });
  }

  function refreshBoot() {
    return apiGet(API + '/bootstrap').then(function (d) {
      S.boot = d || {};
      if (S.boot.prefs) { mergePrefs(S.boot.prefs); }
      /* #15 三口径：计划累计与全站累计跟着 bootstrap 一起刷新，
         本场去重由前端自己数（同一个对象在本场里答了三次只算一道）。 */
      if (S.boot.dailyStats) {
        applyDailyStats(S.boot.dailyStats);
      } else {
        var ap = activePlan();
        if (ap) {
          applyDailyStats({
            planTodayUniqueDone: ap.planTodayUniqueDone,
            profileTodayUniqueDone: ap.profileTodayUniqueDone,
            planTodayDone: ap.todayNewDone ? (num(ap.todayNewDone, 0) + num(ap.todayReviewDone, 0)) : 0,
            dayYmd: ap.dayYmd
          });
        }
      }
      return S.boot;
    }).catch(function () { return S.boot; });
  }

  function paintUnavailable() {
    clear(viewHost);
    var card = el('div', 'qz-card');
    card.appendChild(el('h2', 'qz-h', '刷题功能还没有打开'));
    card.appendChild(el('p', 'qz-sub',
      '题库已随站点一起部署，但这个部署没有开启刷题入口。请联系站点管理员。'));
    viewHost.appendChild(card);
  }

  function paintFatal(err) {
    if (!viewHost) { return; }
    clear(viewHost);
    var card = el('div', 'qz-card');
    card.appendChild(el('h2', 'qz-h', '工作台没能加载'));
    card.appendChild(el('p', 'qz-sub',
      (err && err.message ? err.message : '网络或服务异常') + '。刷新页面可以再试一次。'));
    var again = el('button', 'qz-btn is-soft', '重新加载');
    again.type = 'button';
    on(again, 'click', function () { boot(); });
    card.appendChild(again);
    viewHost.appendChild(card);
  }

  function paintView() {
    if (!viewHost) { return; }
    if (S.tab === 'home') { S.tab = 'plan'; }
    S.view = S.tab;
    clear(viewHost);
    var box = el('div', 'qz-view-in');
    viewHost.appendChild(box);
    switch (S.tab) {
      case 'plan': paintPlanView(box); break;
      case 'plan-detail': paintPlanDetail(box); break;
      case 'chapter': paintChapter(box); break;
      case 'exam': paintExam(box); break;
      case 'search': paintSearch(box); break;
      case 'wrong': paintBoard(box, 'wrong'); break;
      case 'fav': paintBoard(box, 'favorite'); break;
      case 'rank': paintLeaderboard(box); break;
      case 'banks': paintBanks(box); break;
      default: paintPlanView(box); break;
    }
  }

  function goTab(id) {
    if (id === 'home' || !id) { id = 'plan'; }
    S.tab = id;
    S.view = id;
    S.wb = null;
    paintView();
    try { window.scrollTo({ top: 0, behavior: 'smooth' }); } catch (e) {
      try { window.scrollTo(0, 0); } catch (e2) {}
    }
  }

  function iconInline(name) {
    var s = el('span');
    s.innerHTML = svg(name);
    return s;
  }

  /* 二级页顶栏：返回 + 标题。默认回今日计划，计划详情页传入返回计划。 */
  function subTop(title, backLabel, onBack) {
    var row = el('div', 'qz-sub-top');
    var back = el('button', 'qz-back');
    back.type = 'button';
    back.appendChild(iconInline('back'));
    back.appendChild(document.createTextNode(backLabel || '返回今日计划'));
    on(back, 'click', function () {
      if (typeof onBack === 'function') { onBack(); } else { goTab('plan'); }
    });
    row.appendChild(back);
    row.appendChild(el('div', 'qz-sub-title', title));
    return row;
  }

  /* ── 6. 焦点主页 ──────────────────────────────────────────────────── */

  function planID(p) { return String(pick(p, ['planId', 'id'], '')); }
  function planName(p) { return String(pick(p, ['name', 'title'], '未命名计划')); }

  /* 6 大题库的兜底顺序与显示名。服务端 S.boot.banks 永远优先；这张表只在首屏还没拿到
     banks、或部署里银行列表缺失时兜底。顺序就是产品口径：期末、考研、院校、助理、执业、
     主治，界面上的题库卡片、范围树与下拉框都按它排。 */
  var BANK_FALLBACK = [
    { id: 'final', name: '口腔专业期末考试题' },
    { id: 'kaoyan', name: '考研考点分类题' },
    { id: 'school', name: '历年考研院校真题' },
    { id: 'assistant', name: '口腔执业助理考试题' },
    { id: 'practitioner', name: '口腔执业医师考试题' },
    { id: 'attending', name: '口腔医学综合主治考试题' }
  ];
  /* 三个老库的规模是已知的真实值，兜底时写死是为了让首屏不至于显示「0 题」——数字对不上
     读者会以为题库没部署成功。final / practitioner / attending 的规模由服务端下发，
     兜底时留空：宁可显示 0，也不编一个数字。 */
  var BANK_FALLBACK_TOTAL = { kaoyan: 2550, school: 24202, assistant: 9032 };

  function bankLabel(id) {
    var banks = arr(S.boot && S.boot.banks);
    for (var i = 0; i < banks.length; i++) {
      var b = banks[i] || {};
      if (String(pick(b, ['bankKey', 'id'], '')) === String(id)) {
        return String(pick(b, ['name', 'title'], id));
      }
    }
    for (var j = 0; j < BANK_FALLBACK.length; j++) {
      if (BANK_FALLBACK[j].id === String(id)) { return BANK_FALLBACK[j].name; }
    }
    return String(id || '');
  }

  /* 范围标签：只报「哪几个库 + 几个学科 + 几个章节」。
     把 637 个章节名全列出来会把这张卡撑成一面墙，而读者扫一眼只需要知道范围有多大。 */
  function scopeTags(scope) {
    var wrap = el('div', 'qz-focus-scope');
    var banks = arr(scope && scope.banks);
    var subjects = arr(scope && scope.subjects);
    var chapters = arr(scope && scope.chapters);
    for (var i = 0; i < banks.length; i++) {
      wrap.appendChild(el('span', 'qz-badge', bankLabel(banks[i])));
    }
    if (subjects.length) { wrap.appendChild(el('span', 'qz-badge', subjects.length + ' 个学科/院校')); }
    if (chapters.length) { wrap.appendChild(el('span', 'qz-badge', chapters.length + ' 个章节/年份')); }
    if (!banks.length && !subjects.length && !chapters.length) {
      wrap.appendChild(el('span', 'qz-badge', '全部题库'));
    }
    return wrap;
  }

  function activePlan() {
    var plans = arr(S.boot && S.boot.plans);
    if (!plans.length) { return null; }
    var want = String(S.prefs.activePlanID || '');
    for (var i = 0; i < plans.length; i++) {
      var p = plans[i] || {};
      if (p.isActive === true || (want && planID(p) === want)) { return p; }
    }
    return plans[0];
  }

  function figure(n, label, cls) {
    var d = el('div', 'qz-figure');
    d.appendChild(el('span', 'qz-figure-n' + (cls ? ' ' + cls : ''), n));
    d.appendChild(el('span', 'qz-figure-l', label));
    return d;
  }

  /* ── 6.0 计划门户（默认主屏） ────────────────────────────────────────── */

  function paintPlanView(host) {
    var wrap = el('div', 'qz-home');
    host.appendChild(wrap);

    var plan = activePlan();
    wrap.appendChild(planTop(plan));
    if (S.summary && S.summary.mode === 'plan') { wrap.appendChild(summaryCard()); }
    if (!plan) { wrap.appendChild(guideCard()); }
    else { wrap.appendChild(focusBlock(plan)); }
    wrap.appendChild(homeTabs());
    /* #13 反压确认弹窗：只在 fixed 模式且未被 7 天静默时弹出。 */
    if (plan) { maybeShowBackpressureModal(plan); }
  }

  function planTop(plan) {
    var row = el('div', 'qz-home-top qz-plan-top');

    var pickBtn = el('button', 'qz-planpick');
    pickBtn.type = 'button';
    pickBtn.title = '切换或新建学习计划';
    pickBtn.appendChild(el('span', null, plan ? planName(plan) : '还没有学习计划'));
    var caret = el('span');
    caret.innerHTML = svg('caret');
    pickBtn.appendChild(caret);
    on(pickBtn, 'click', openPlanPicker);
    row.appendChild(pickBtn);

    var tools = el('div', 'qz-home-tools');
    if (plan) {
      var detailBtn = el('button', 'qz-btn is-sm qz-detail-btn', '详情');
      detailBtn.type = 'button';
      on(detailBtn, 'click', function () { openPlanDetail(plan); });
      tools.appendChild(detailBtn);
      var weeklyBtn = el('button', 'qz-btn is-sm is-soft qz-weekly-btn', '七日课表');
      weeklyBtn.type = 'button';
      on(weeklyBtn, 'click', function () { openWeeklySmartDialog(plan); });
      tools.appendChild(weeklyBtn);
    }
    /* #2 站长入口：只有 Bootstrap.isOwner 为真时才出现「纠错管理」。 */
    if (S.boot && S.boot.isOwner === true) {
      var fbAdmin = el('button', 'qz-btn is-sm is-soft qz-fb-admin-btn', '纠错管理');
      fbAdmin.type = 'button';
      on(fbAdmin, 'click', openFeedbackAdmin);
      tools.appendChild(fbAdmin);
    }
    var gear = iconBtn('gear', '设置');
    on(gear, 'click', openSettings);
    tools.appendChild(gear);
    row.appendChild(tools);
    return row;
  }

  /* 两大主按钮。数字是这一屏唯一的主角：读者扫一眼就知道今天还剩多少。
     两个按钮各自只发自己那一堆（?kind=new / ?kind=review），否则上面印的数字
     与点了之后看到的题量对不上，读者会以为队列丢了题。 */
  function ctaButton(cls, label, n, hint, fn, note) {
    var b = el('button', 'qz-cta-b ' + cls);
    b.type = 'button';
    b.appendChild(el('span', 'qz-cta-h', hint));
    b.appendChild(el('span', 'qz-cta-n', String(n)));
    b.appendChild(el('span', 'qz-cta-l', label));
    /* note 是按钮上的一行小字，说的是「这个数字是怎么算的」。
       新学配额的软溢出（A3）只有一句话能解释：整套病例不会拆到两天。 */
    if (note) { b.appendChild(el('span', 'qz-cta-note', note)); }
    if (!n) { b.disabled = true; }
    on(b, 'click', fn);
    return b;
  }

  function focusBlock(plan) {
    var box = el('div', 'qz-focus');

    var head = el('div', 'qz-focus-head');
    var headL = el('div', 'qz-focus-head-l');
    headL.appendChild(el('span', 'qz-eyebrow', '今日学习'));
    headL.appendChild(el('h1', 'qz-focus-title', planName(plan)));
    headL.appendChild(scopeTags(plan.scope));
    head.appendChild(headL);
    box.appendChild(head);

    var newN = Math.max(0, num(pick(plan, ['todayRemNew'], 0), 0));
    var revN = Math.max(0, num(pick(plan, ['todayRemReview'], 0), 0));
    var doneN = num(pick(plan, ['todayNewDone'], 0), 0) + num(pick(plan, ['todayReviewDone'], 0), 0);
    var total = num(pick(plan, ['totalInScope'], 0), 0);
    var learned = num(pick(plan, ['learnedCount'], 0), 0);
    var qm = String(pick(plan, ['quotaMode'], 'fixed') || 'fixed');
    var unlearned = num(pick(plan, ['unlearned'], -1), -1);
    var learnedInScope = num(pick(plan, ['learnedInScope', 'learnedCount'], learned), learned);
    var totalInScope = num(pick(plan, ['totalInScope'], total), total);
    var batchComplete = plan.batchComplete === true;
    var poolExhausted = plan.poolExhausted === true;
    var batchActiveFb = num(pick(plan, ['batchActiveFlashbacks'], 0), 0);
    var unlimitedSettled = qm === 'unlimited' && (batchComplete || poolExhausted) && batchActiveFb === 0;

    var prog = el('div', 'qz-prog');
    var fill = el('i');
    fill.style.width = Math.min(100, pct(learned, total)) + '%';
    prog.appendChild(fill);
    box.appendChild(prog);

    var figs = el('div', 'qz-figures');
    figs.appendChild(figure(String(doneN), '今日已做', ''));
    figs.appendChild(figure(String(newN), '待新学', newN ? 'is-ok' : ''));
    figs.appendChild(figure(String(revN), '待复习', revN ? 'is-warn' : ''));
    box.appendChild(figs);
    /* #8 无限制模式：首页直显无日限进度，绝不弹定额已满。 */
    if (qm === 'unlimited') {
      var batchDone = num(pick(plan, ['batchDone'], 0), 0);
      var batchTarget = num(pick(plan, ['batchTarget'], 0), 0);
      var ulTxt = '无日限 · ';
      if (batchTarget > 0) {
        ulTxt += '已刷 ' + batchDone + ' / ' + batchTarget + ' 题';
      } else {
        var remainPool = unlearned >= 0 ? unlearned : Math.max(0, total - learned);
        ulTxt += '待刷 ' + remainPool + ' 题';
      }
      box.appendChild(el('p', 'qz-unlimited-line', ulTxt));
    }
    /* #15 三口径：门户首页与结业卡用同一组数字，不把「本场」说成「今日」。 */
    var dailyNow = S.daily || {};
    if (num(dailyNow.planUnique, 0) || num(dailyNow.profileUnique, 0)) {
      box.appendChild(el('p', 'qz-sub qz-home-daily',
        '今日计划去重 ' + num(dailyNow.planUnique, 0) + ' 题 · 今日全站去重 ' +
        num(dailyNow.profileUnique, 0) + ' 题'));
    }

    var cta = el('div', 'qz-cta');
    cta.appendChild(ctaButton('is-new', '开始新学', newN, '今日新学配额',
      function () { startQueue(plan, 'new'); }, '含整套病例会一并学完'));
    cta.appendChild(ctaButton('is-review', '到期复习', revN, '今天到期的卡片',
      function () { startQueue(plan, 'review'); }));
    box.appendChild(cta);

    var rampBar = buildRampBar(plan);
    if (rampBar) { box.appendChild(rampBar); }

    /* 溢出顺延：今日到期的卡片多于每日配额时，把积压如实说出来，并给一个出口。
       把积压藏在配额后面，读者看到的是「今天只有 20 张」，第二天却发现多了 40 张。 */
    var overflow = num(pick(plan, ['overflowDueCount'], 0), 0);
    if (overflow > 0 && qm !== 'unlimited') {
      var deferBar = el('div', 'qz-defer-bar');
      deferBar.appendChild(el('span', null,
        '今日到期 ' + num(pick(plan, ['totalDueInScope'], 0), 0) + ' 张，超出每日配额 ' + overflow + ' 张'));
      var deferBtn = el('button', 'qz-btn is-soft', '延后到明日');
      deferBtn.type = 'button';
      deferBtn.id = 'qz-defer-btn';
      on(deferBtn, 'click', function () { deferPlanOverflow(plan, deferBtn); });
      deferBar.appendChild(deferBtn);
      box.appendChild(deferBar);
    }

    if (unlimitedSettled) {
      var settle = el('div', 'qz-batch-done');
      if (poolExhausted) {
        settle.appendChild(el('b', null, '当前范围已全部学完'));
        settle.appendChild(el('span', null, '这个范围里的题都学完了，可以去错题本巩固。'));
      } else {
        settle.appendChild(el('b', null, '已完成本批，点击开启下一批'));
        var nb = el('button', 'qz-btn is-primary qz-next-batch', '开启下一批');
        nb.type = 'button';
        on(nb, 'click', function () { nextUnlimitedBatch(plan, nb); });
        settle.appendChild(nb);
      }
      box.appendChild(settle);
    }
    if (!newN && !revN && !unlimitedSettled) {
      var done = el('div', 'qz-done');
      if (qm !== 'unlimited' && unlearned === 0) {
        done.className = 'qz-done qz-done-all';
        done.appendChild(el('b', null,
          '范围已全部学完（' + learnedInScope + ' / ' + totalInScope + '）'));
        done.appendChild(el('span', null, '这个计划范围内的题都学完了，可以去错题本巩固。'));
      } else {
        done.appendChild(el('b', null, '今日配额已完成 · 明天再来'));
        done.appendChild(el('span', null,
          '新学与到期复习都清空了。明天再来，或者去错题本把错的再过一遍。'));
        if (qm !== 'unlimited' && unlearned !== 0) {
          var extraBtn = el('button', 'qz-btn is-primary qz-extra-group-btn',
            '再学一组（' + normalizeExtraGroupSize(S.prefs.extraGroupSize) + ' 题）');
          extraBtn.type = 'button';
          on(extraBtn, 'click', function () { startExtraGroup(plan, extraBtn); });
          done.appendChild(extraBtn);
        }
      }
      var go = el('button', 'qz-btn is-soft', '去错题本');
      go.type = 'button';
      on(go, 'click', function () { goTab('wrong'); });
      done.appendChild(go);
      box.appendChild(done);
    }
    return box;
  }

  /* #8 无限制模式：开启下一批。 */
  function nextUnlimitedBatch(plan, btn) {
    var id = planID(plan);
    if (!id) { return; }
    if (btn) { btn.disabled = true; }
    apiPost(API + '/plans/' + encodeURIComponent(id) + '/next-batch', {}).then(function () {
      return refreshBoot();
    }).then(function () {
      paintView();
      toast('已开启下一批');
    }).catch(function (err) {
      if (btn) { btn.disabled = false; }
      toast('开启下一批失败：' + (err.message || '网络异常'), true);
    });
  }

  /* #13 反压确认弹窗：只在 fixed 模式、active 为真、且未被 7 天静默时弹一次。
     缓坡回归进行中时抑制弹出；关闭冷却持久化到 localStorage（按 profile + plan + day/week 分键），
     避免刷新页面后同一天又把同一个提醒弹一遍。 */
  function bpProfileKey() {
    var b = S.boot || {};
    return String(b.profileId || b.profileID || b.profileHint || 'anon');
  }
  function bpCooldownKey(planId, span) {
    return 'fns_quiz_bp_v1:' + bpProfileKey() + ':' + String(planId || '') + ':' + span;
  }
  function readLocalStamp(key) {
    try { return num(localStorage.getItem(key), 0); } catch (e) { return 0; }
  }
  function writeLocalStamp(key, val) {
    try { localStorage.setItem(key, String(val)); } catch (e) {}
  }
  function maybeShowBackpressureModal(plan) {
    if (!plan) { return; }
    if (plan.rampEnabled === true) { return; }
    var qm = String(pick(plan, ['quotaMode'], 'fixed') || 'fixed');
    if (qm === 'deadline' || qm === 'unlimited') { return; }
    var bp = plan.backpressure || null;
    if (!bp || bp.active !== true) { return; }
    var now = Math.floor(Date.now() / 1000);
    var dismissed = num(bp.dismissedAt, num(plan.backpressureDismissedAt, 0));
    if (dismissed > 0 && (now - dismissed) < 7 * 24 * 3600) { return; }
    var id = planID(plan);
    var dayTs = readLocalStamp(bpCooldownKey(id, 'day'));
    if (dayTs > 0 && (now - dayTs) < 24 * 3600) { return; }
    var weekTs = readLocalStamp(bpCooldownKey(id, 'week'));
    if (weekTs > 0 && (now - weekTs) < 7 * 24 * 3600) { return; }
    var key = id + ':' + num(bp.consecutiveDays, 0) + ':' + dismissed;
    if (S.bpShown[key]) { return; }
    S.bpShown[key] = true;
    openBackpressureModal(plan, bp);
  }
  function openBackpressureModal(plan, bp) {
    var id = planID(plan);
    if (!id) { return; }
    var acted = false;
    var body = el('div', 'qz-bp-modal-box');
    body.appendChild(el('p', 'qz-sub',
      '连续 ' + num(bp && bp.consecutiveDays, 3) + ' 天完成量低于当日配额的 80%，要不要下调每日配额？'));
    var ratioRow = el('div', 'qz-bp-ratio-row');
    ratioRow.appendChild(el('span', 'qz-label', '下调成数（1~9 成）'));
    var inp = el('input', 'qz-input');
    inp.type = 'number';
    inp.id = 'qz-bp-ratio';
    inp.min = '1';
    inp.max = '9';
    inp.value = '3';
    ratioRow.appendChild(inp);
    ratioRow.appendChild(el('span', 'qz-sub', '成'));
    body.appendChild(ratioRow);
    var foot = footRow();
    var snooze = el('button', 'qz-btn is-soft qz-bp-dismiss', '暂不调整（7 天静默）');
    snooze.type = 'button';
    var ok = el('button', 'qz-btn is-primary qz-bp-confirm', '确认下调');
    ok.type = 'button';
    foot.appendChild(snooze);
    foot.appendChild(ok);
    var d = dialog('学习节奏提醒', body, foot, function () {
      if (!acted) {
        writeLocalStamp(bpCooldownKey(id, 'day'), Math.floor(Date.now() / 1000));
      }
    });
    on(snooze, 'click', function () {
      snooze.disabled = true;
      acted = true;
      apiPost(API + '/plans/' + encodeURIComponent(id) + '/backpressure', { dismiss: true })
        .then(function () {
          var now = Math.floor(Date.now() / 1000);
          writeLocalStamp(bpCooldownKey(id, 'week'), now);
          writeLocalStamp(bpCooldownKey(id, 'day'), now);
          d.close();
          return refreshBoot();
        })
        .then(function () { paintView(); toast('已静默 7 天'); })
        .catch(function (err) {
          acted = false;
          snooze.disabled = false;
          toast('操作失败：' + (err.message || '网络异常'), true);
        });
    });
    on(ok, 'click', function () {
      var v = Math.max(1, Math.min(9, num(inp.value, 3)));
      ok.disabled = true;
      acted = true;
      apiPost(API + '/plans/' + encodeURIComponent(id) + '/backpressure', { ratio: v / 10 })
        .then(function () { d.close(); return refreshBoot(); })
        .then(function () { paintView(); toast('已按 ' + v + ' 成下调每日配额'); })
        .catch(function (err) {
          acted = false;
          ok.disabled = false;
          toast('操作失败：' + (err.message || '网络异常'), true);
        });
    });
  }

  /* deferPlanOverflow 把今日溢出的复习顺延到明天。
     服务端在同一次往返里返回刷新后的计划，但首页其它数字来自 bootstrap，所以这里仍然重取一次
     再重绘：只改一个数字会让「今日已做 / 待复习」互相矛盾。 */
  function deferPlanOverflow(plan, btn) {
    var id = planID(plan);
    if (!id) { return; }
    if (btn) { btn.disabled = true; }
    apiPost(API + '/plans/' + encodeURIComponent(id) + '/defer', {}).then(function (r) {
      var deferred = num(r && r.deferredCount, 0);
      return refreshBoot().then(function () { return deferred; });
    }).then(function (deferred) {
      paintView();
      toast(deferred > 0 ? '已把 ' + deferred + ' 张顺延到明日' : '今天没有需要顺延的卡片');
    }).catch(function (err) {
      if (btn) { btn.disabled = false; }
      toast('顺延失败：' + (err.message || '未知错误'), true);
    });
  }

  function summaryCard() {
    var wb = S.summary || {};
    var done = num(wb.done, 0);
    var ok = num(wb.correct, 0);
    var box = el('div', 'qz-done');
    var headText = wb.mode === 'plan' ? '今日计划已完成' : '本轮完成';
    box.appendChild(el('b', null, headText));
    box.appendChild(el('span', null,
      '作答 ' + done + ' 题 · 答对 ' + ok + ' 题 · 正确率 ' + accFromCount(ok, done)));
    /* #15 三口径并列：本场去重 / 今日计划累计去重 / 今日全站去重。
       只报「本场 12 题」会让读者以为今天只学了 12 题，而计划累计与全站累计才是今天的真实进度。 */
    var daily = S.daily || {};
    box.appendChild(el('span', 'qz-sum-daily',
      '本场去重 ' + num(wb.uniqueDone, 0) + ' 题 · 今日计划去重 ' +
      num(daily.planUnique, 0) + ' 题 · 今日全站去重 ' + num(daily.profileUnique, 0) + ' 题'));
    if (wb.mode === 'plan' && wb.planID) {
      var pl = null;
      var plans = arr(S.boot && S.boot.plans);
      for (var pi = 0; pi < plans.length; pi++) {
        if (plans[pi] && planID(plans[pi]) === String(wb.planID)) { pl = plans[pi]; break; }
      }
      if (!pl) { pl = { planId: wb.planID, quotaMode: 'fixed' }; }
      var extraBtn = el('button', 'qz-btn is-primary qz-extra-group-btn',
        '再学一组（' + normalizeExtraGroupSize(S.prefs.extraGroupSize) + ' 题）');
      extraBtn.type = 'button';
      on(extraBtn, 'click', function () { startExtraGroup(pl, extraBtn); });
      box.appendChild(extraBtn);
    }
    var close = el('button', 'qz-btn is-soft', '知道了');
    close.type = 'button';
    on(close, 'click', function () { S.summary = null; paintView(); });
    box.appendChild(close);
    return box;
  }

  /* 冷启动：没有任何计划时的温和引导卡。仅保留新建学习计划主入口。 */
  function guideCard() {
    var box = el('div', 'qz-guide');
    box.appendChild(el('b', null, '先建一个学习计划'));
    box.appendChild(el('p', null,
      '计划决定每天学多少新题、复习哪些章节。建好之后，这一屏每天只剩两个按钮：开始新学、到期复习。'));
    var row = el('div', 'qz-guide-row');
    var mk = el('button', 'qz-btn is-primary', '新建学习计划');
    mk.type = 'button';
    on(mk, 'click', function () { openPlanDialog(null); });
    row.appendChild(mk);
    box.appendChild(row);
    return box;
  }

  function homeTabs() {
    var tabs = el('div', 'qz-tabs');
    tabs.setAttribute('role', 'tablist');
    for (var i = 0; i < TABS.length; i++) {
      (function (t) {
        var b = el('button', 'qz-tab');
        b.type = 'button';
        b.setAttribute('role', 'tab');
        b.setAttribute('aria-selected', 'false');
        b.appendChild(document.createTextNode(t.label));
        if (t.count) {
          var n = num(S.boot && S.boot[t.count], 0);
          if (n > 0) { b.appendChild(el('span', 'qz-tab-n', n > 999 ? '999+' : String(n))); }
        }
        on(b, 'click', function () { goTab(t.id); });
        tabs.appendChild(b);
      })(TABS[i]);
    }
    return tabs;
  }

  /* ── 6.0.1 轻量重启 / 缓坡回归 ────────────────────────────────────── */

  function rampEndLabel(ymd) {
    var s = String(ymd || '').trim();
    if (/^\d{4}-\d{2}-\d{2}$/.test(s)) { return s.slice(5).replace('-', '/'); }
    return s || '—';
  }

  function postRampRestart(plan, payload, btn, doneMsg) {
    var id = planID(plan);
    if (!id) { return; }
    if (btn) { btn.disabled = true; }
    apiPost(API + '/plans/' + encodeURIComponent(id) + '/ramp-restart', payload || {}).then(function (r) {
      if (r && r.plan) { adoptPlan(r.plan); }
      return refreshBoot().then(function () { return r; });
    }).then(function (r) {
      var msg = doneMsg || '已开启轻量重启';
      if (r && !(payload && payload.cancel) && num(r.redistributed, 0) > 0) {
        msg = '已开启轻量重启：分摊 ' + num(r.redistributed, 0) + ' 张到 ' + num(payload && payload.days, 5) + ' 天';
      }
      toast(msg);
      if (S.tab === 'plan-detail' && S.detail.planID === id) {
        fetchPlanAnalytics(id, S.detail.days);
      } else {
        paintView();
      }
    }).catch(function (err) {
      if (btn) { btn.disabled = false; }
      toast('轻量重启失败：' + (err.message || '网络异常'), true);
    });
  }

  function buildRampBar(plan) {
    if (!plan) { return null; }
    var id = planID(plan);
    if (!id) { return null; }
    var rampOn = plan.rampEnabled === true;
    var overdue = Math.max(0, num(plan.totalOverdueReview, 0));
    if (!rampOn && overdue <= 0) { return null; }
    var bar = el('div', 'qz-ramp-bar');
    bar.id = 'qz-ramp-bar';
    var main = el('div', 'qz-ramp-main');
    if (rampOn) {
      var cap = num(plan.rampDailyReviewCap, 0);
      main.appendChild(el('b', 'qz-ramp-t', '缓坡回归中 · 至 ' + rampEndLabel(plan.rampEndYmd)));
      main.appendChild(el('span', 'qz-ramp-sub',
        '每日复习上限 ' + (cap > 0 ? cap + ' 题' : '自动') + ' · 已分摊的排期保持不变'));
      var exitBtn = el('button', 'qz-btn is-sm is-soft qz-ramp-cancel', '退出缓坡限流');
      exitBtn.type = 'button';
      on(exitBtn, 'click', function () {
        postRampRestart(plan, { cancel: true }, exitBtn, '已退出缓坡限流，已分摊的排期保持不变');
      });
      bar.appendChild(main);
      bar.appendChild(exitBtn);
    } else {
      main.appendChild(el('b', 'qz-ramp-t', '逾期积压 ' + overdue + ' 张'));
      main.appendChild(el('span', 'qz-ramp-sub', '可开启轻量重启，把逾期匀散到 3 / 5 / 7 天'));
      var openBtn = el('button', 'qz-btn is-sm is-soft qz-ramp-open', '轻量重启');
      openBtn.type = 'button';
      on(openBtn, 'click', function () { openRampRestartDialog(plan); });
      bar.appendChild(main);
      bar.appendChild(openBtn);
    }
    return bar;
  }

  function openRampRestartDialog(plan) {
    var id = planID(plan);
    if (!id) { return; }
    var overdue = Math.max(0, num(plan && plan.totalOverdueReview, 0));
    var days = 5;
    var body = el('div', 'qz-ramp-box');
    body.appendChild(el('p', 'qz-sub',
      '把 ' + overdue + ' 张逾期复习匀散到几天里，避免一次性积压。'));
    var dayRow = el('div', 'qz-scroll-x qz-ramp-days');
    var dayBtns = [];
    var capInp = el('input', 'qz-input');
    capInp.type = 'number';
    capInp.min = '1';
    capInp.id = 'qz-ramp-cap';
    var preview = el('p', 'qz-sub qz-ramp-preview');
    function autoCap() { return Math.max(1, Math.ceil(overdue / Math.max(1, days))); }
    function syncPreview() {
      var cap = num(capInp.value, 0);
      if (cap <= 0) { cap = autoCap(); }
      var perDay = Math.min(cap, autoCap());
      preview.textContent = '预计每天约 ' + perDay + ' 题（每日复习上限 ' + cap + ' 题，共 ' + overdue + ' 张逾期）';
    }
    function setDays(v) {
      days = v;
      dayBtns.forEach(function (b) {
        b.className = 'qz-pill' + (num(b.getAttribute('data-days'), 0) === days ? ' is-on' : '');
      });
      capInp.value = String(autoCap());
      syncPreview();
    }
    [3, 5, 7].forEach(function (d) {
      var b = el('button', 'qz-pill' + (d === days ? ' is-on' : ''), d + ' 天');
      b.type = 'button';
      b.setAttribute('data-days', String(d));
      on(b, 'click', function () { setDays(d); });
      dayBtns.push(b);
      dayRow.appendChild(b);
    });
    body.appendChild(el('span', 'qz-label', '分摊天数'));
    body.appendChild(dayRow);
    body.appendChild(el('span', 'qz-label', '临时每日复习上限（可选，留空自动）'));
    capInp.value = String(autoCap());
    on(capInp, 'input', syncPreview);
    body.appendChild(capInp);
    body.appendChild(preview);
    syncPreview();
    var foot = footRow();
    var cancelBtn = el('button', 'qz-btn', '取消');
    cancelBtn.type = 'button';
    var ok = el('button', 'qz-btn is-primary qz-ramp-confirm', '确认轻量重启');
    ok.type = 'button';
    foot.appendChild(cancelBtn);
    foot.appendChild(ok);
    var dlg = dialog('轻量重启', body, foot);
    on(cancelBtn, 'click', function () { dlg.close(); });
    on(ok, 'click', function () {
      var cap = num(capInp.value, 0);
      if (cap <= 0) { cap = autoCap(); }
      ok.disabled = true;
      dlg.close();
      postRampRestart(plan, { days: days, dailyReviewCap: cap }, ok,
        '已开启轻量重启：分摊 ' + overdue + ' 张到 ' + days + ' 天');
    });
  }

  /* ── 6.1 取今日队列 ──────────────────────────────────────────────── */

  /* queueStarting 防止读者连点「开始新学 / 到期复习」重复拉取队列；
     queueSeq 让迟到的旧响应在序号不匹配时被丢弃。 */
  var queueStarting = false;
  var queueSeq = 0;

  /* notifySimDupSkipped 是实验性相似题干去重的柔和提示：自动跳过不静默，
     给出「恢复」动作把 qid 加入白名单（is_dup=-1），下次队列生效。 */
  function notifySimDupSkipped(skipped) {
    var list = arr(skipped);
    if (!list.length) { return; }
    var first = list[0] || {};
    var preview = String(first.stemPreview || '').trim();
    var msg = '已自动跳过 ' + list.length + ' 道相似题（实验性去重）' +
      (preview ? '：' + preview.slice(0, 24) : '');
    toastAction(msg, '恢复', function () {
      var qids = [];
      list.forEach(function (it) {
        var qid = String((it && it.qid) || '').trim();
        if (qid) { qids.push(qid); }
      });
      if (!qids.length) { return; }
      Promise.all(qids.map(function (qid) {
        return apiPost(API + '/meta', { qid: qid, simDupAllow: true });
      })).then(function () {
        toast('已恢复，下次队列生效');
      }).catch(function (err) {
        toast('恢复失败：' + (err.message || '网络异常'), true);
      });
    }, 12000);
  }

  function startExtraGroup(plan, btn) {
    var id = planID(plan);
    if (!id) { return; }
    var size = normalizeExtraGroupSize(S.prefs.extraGroupSize);
    if (btn) { btn.disabled = true; }
    toast('正在取加练组…');
    apiGet(API + '/plans/' + encodeURIComponent(id) + '/extra-group?size=' + size).then(function (r) {
      var list = arr(r && r.questions);
      notifySimDupSkipped(r && r.simDupSkipped);
      if (!list.length) {
        if (btn) { btn.disabled = false; }
        toast('当前范围暂无可加练的题目');
        return;
      }
      var p = (r && r.plan) || plan;
      var qm = String(pick(p, ['quotaMode'], 'fixed') || 'fixed');
      var isExtra = !(r && r.isExtraGroup === false);
      var hasMore = !isExtra && !!(r && r.hasMore === true);
      openSession({
        title: planName(p) + ' · 加练组',
        mode: 'plan',
        planID: id,
        kind: 'extra',
        scopeKey: 'plan:' + id + ':extra',
        list: list,
        total: list.length,
        hasMore: hasMore,
        isExtraGroup: isExtra,
        remainingNew: 0,
        remainingReview: 0,
        totalRemaining: 0,
        batchSize: num(pick(p, ['batchSize'], 10), 10),
        quotaMode: qm,
        reviewCount: num(r && r.reviewCount, 0),
        newCount: num(r && r.newCount, 0),
        softOverflow: false,
        softOverflowAt: -1
      });
    }).catch(function (err) {
      if (btn) { btn.disabled = false; }
      toast('取加练组失败：' + (err.message || '网络异常'), true);
    });
  }

  function startQueue(plan, kind) {
    var id = planID(plan);
    if (!id) { return; }
    if (queueStarting) { return; }
    queueStarting = true;
    var seq = ++queueSeq;
    var newKind = kind === 'review' ? 'review' : 'new';
    toast(newKind === 'new' ? '正在取新学队列…' : '正在取到期复习…');
    apiGet(API + '/plans/' + encodeURIComponent(id) + '/queue?kind=' + newKind).then(function (r) {
      if (seq !== queueSeq) { return; }
      queueStarting = false;
      var list = arr(r && r.questions);
      notifySimDupSkipped(r && r.simDupSkipped);
      if (!list.length) {
        toast(newKind === 'new' ? '今天的新学配额已经学完了' : '今天没有到期复习的卡片');
        return;
      }
      var p = (r && r.plan) || plan;
      var qm = String(pick(p, ['quotaMode'], 'fixed') || 'fixed');
      var isExtra = !!(r && r.isExtraGroup === true);
      var hasMore = !!(r && r.hasMore === true) && !isExtra;
      var totalRemaining = num(r && r.totalRemaining, 0);
      openSession({
        title: planName(p),
        mode: 'plan',
        planID: id,
        kind: newKind,
        scopeKey: 'plan:' + id + ':' + newKind,
        list: list,
        total: list.length + totalRemaining,
        hasMore: hasMore,
        isExtraGroup: isExtra,
        remainingNew: num(r && r.remainingNew, 0),
        remainingReview: num(r && r.remainingReview, 0),
        totalRemaining: totalRemaining,
        batchSize: num(pick(p, ['batchSize'], 10), 10),
        quotaMode: qm,
        reviewCount: num(r && r.reviewCount, 0),
        newCount: num(r && r.newCount, 0),
        /* softOverflow 是服务端说的「为了不拆散最后一套病例，今日新题越过了配额」（A3）。
           它必须被说出来：读者看到的数字比配额大，而原因不在他。
           softOverflowAt 是「从队列的哪一个下标起才真的越过了定额」：配额内的 A2 单题
           不该看到这句话，否则第 1 题就在喊配额已满。 */
        softOverflow: r && r.softOverflow === true && qm !== 'unlimited',
        softOverflowAt: num(pick(r || {}, ['softOverflowAt'], -1), -1)
      });
    }).catch(function (err) {
      if (seq !== queueSeq) { return; }
      queueStarting = false;
      toast('取队列失败：' + (err.message || '未知错误'), true);
    });
  }

  /* ── 6.2 旧错题本迁移横幅 ────────────────────────────────────────── */

  function readOldBook() {
    try {
      var raw = localStorage.getItem(OLD_WB_KEY);
      if (!raw) { return []; }
      var v = JSON.parse(raw);
      return arr(v);
    } catch (e) { return []; }
  }

  /* 只有真的有旧错题、且读者没忽略过，才创建这个节点。
     上一版把横幅写进外壳再设 hidden，样式表里 .qz-mig 的 display:flex 盖掉了
     浏览器默认的 [hidden]{display:none}——于是没有旧错题的读者在每个页签顶部
     都会看到一条 24px 高的空浅绿胶囊。 */
  function checkMigrate() {
    if (!root || !viewHost) { return; }
    var list = readOldBook();
    var done = false;
    try { done = localStorage.getItem(MIG_KEY) === '1'; } catch (e) {}
    if (!list.length || done) { return; }

    var box = el('div', 'qz-mig');
    box.id = 'qz-mig';
    box.appendChild(el('span', 'qz-mig-t',
      '检测到本机旧错题本有 ' + list.length + ' 条记录。迁移后它们会跟着账号走，换设备也在。'));
    var go = el('button', 'qz-btn is-sm is-soft', '一键迁移上云');
    go.type = 'button';
    on(go, 'click', function () {
      go.disabled = true;
      go.textContent = '迁移中…';
      apiPost(API + '/migrate-local', { items: list }).then(function (r) {
        try { localStorage.setItem(MIG_KEY, '1'); } catch (e) {}
        if (box.parentNode) { box.parentNode.removeChild(box); }
        var msg = '迁移完成：收到 ' + num(r && r.received, list.length) +
          ' 条，匹配 ' + num(r && r.matched, 0) + ' 条';
        if (num(r && r.unmatched, 0) > 0) { msg += '，' + r.unmatched + ' 条题库已无此题'; }
        toast(msg);
        refreshBoot().then(function () { paintView(); });
      }).catch(function (err) {
        go.disabled = false;
        go.textContent = '一键迁移上云';
        toast('迁移失败：' + (err.message || '未知错误'), true);
      });
    });
    box.appendChild(go);

    var skip = el('button', 'qz-mig-x', '忽略');
    skip.type = 'button';
    on(skip, 'click', function () {
      try { localStorage.setItem(MIG_KEY, '1'); } catch (e) {}
      if (box.parentNode) { box.parentNode.removeChild(box); }
    });
    box.appendChild(skip);

    if (root.insertBefore) { root.insertBefore(box, viewHost); } else { root.appendChild(box); }
  }


  /* ── 7. 弹窗 ────────────────────────────────────────────────────────
     .qz-veil 自带 opacity:0，.qz-dialog 自带 translate:0 14px；两者都由 .is-open 推到终点。
     插入的同一次任务里加类，浏览器从未采样过初始值，弹窗会直接出现在终点——所以用 raf2。
     关闭先去类、等过渡结束再摘节点，读者看到的是收回去，而不是消失。 */

  function dialog(title, body, foot, onClose) {
    var veil = el('div', 'qz-veil');
    var box = el('div', 'qz-dialog qz-float');
    box.setAttribute('role', 'dialog');
    box.setAttribute('aria-modal', 'true');

    var head = el('div', 'qz-dialog-h');
    head.appendChild(document.createTextNode(title));
    var x = iconBtn('close', '关闭');
    on(x, 'click', function () { close(); });
    head.appendChild(x);
    box.appendChild(head);

    var bodyNode = el('div', 'qz-dialog-b');
    if (body) { bodyNode.appendChild(body); }
    box.appendChild(bodyNode);

    if (foot) {
      var footNode = el('div', 'qz-dialog-f');
      footNode.appendChild(foot);
      box.appendChild(footNode);
    }

    veil.appendChild(box);
    document.body.appendChild(veil);
    raf2(function () { veil.classList.add('is-open'); });

    var closed = false;
    function close() {
      if (closed) { return; }
      closed = true;
      veil.classList.remove('is-open');
      veil.classList.add('is-leaving');
      document.removeEventListener('keydown', onKey, true);
      if (typeof onClose === 'function') {
        try { onClose(); } catch (e0) {}
      }
      setTimeout(function () {
        if (veil.parentNode) { veil.parentNode.removeChild(veil); }
      }, 210);
    }
    function onKey(e) {
      if (e.key === 'Escape') { e.stopPropagation(); close(); }
    }
    on(veil, 'click', function (e) { if (e.target === veil) { close(); } });
    document.addEventListener('keydown', onKey, true);
    return { node: box, body: bodyNode, close: close };
  }

  function footRow() {
    var foot = el('div');
    foot.className = 'qz-sp';
    return foot;
  }

  /* ── 7.1 设置 ────────────────────────────────────────────────────── */

  function openSettings(onClose) {
    var body = el('div');

    function toggleRow(label, hint, get, set, id) {
      var row = el('label', 'qz-check');
      var cb = el('input');
      cb.type = 'checkbox';
      if (id) { cb.id = id; }
      cb.checked = !!get();
      on(cb, 'change', function () { set(cb.checked); savePrefs(); });
      row.appendChild(cb);
      var t = el('span');
      t.appendChild(document.createTextNode(label));
      if (hint) {
        var h = el('span', 'qz-dim');
        h.textContent = ' ' + hint;
        t.appendChild(h);
      }
      row.appendChild(t);
      return row;
    }

    /* selectRow 是「一个下拉框」的通用写法：标签、id、选项、读值、写值，外加一个改完之后的动作。
       刷新时间、毕业次数、目标保持率与时区共用它——四段几乎逐字相同的建 DOM 代码没有理由存在四份。 */
    function selectRow(label, id, opts, get, set, after) {
      var field = el('div', 'qz-field');
      field.appendChild(el('span', 'qz-label', label));
      var sel = el('select', 'qz-select');
      sel.id = id;
      opts.forEach(function (o) {
        var opt = el('option');
        opt.value = String(o[0]);
        opt.textContent = String(o[1]);
        sel.appendChild(opt);
      });
      sel.value = String(get());
      on(sel, 'change', function () {
        set(sel.value);
        var p = savePrefs();
        if (after) { p.then(after); }
      });
      field.appendChild(sel);
      return field;
    }

    /* 刷新时间、毕业次数、目标保持率都会改变「今天还剩多少」，所以改完要重取 bootstrap 并重绘。 */
    function afterPlanPref() {
      if (S.tab !== 'plan') { return; }
      return refreshBoot().then(function () {
        if (!S.wb && S.tab === 'plan') { paintView(); }
      });
    }

    var autoNextRow = toggleRow('自动跳题',
      '答对后 ' + autoNextSecondsText(S.prefs.autoNextDelayMs) + ' 秒进入下一题',
      function () { return S.prefs.autoNext; },
      function (v) { S.prefs.autoNext = v; paintAutoNextHint(); }, 'qz-auto-next');
    var autoNextHintNode = qs('.qz-dim', autoNextRow);
    body.appendChild(autoNextRow);
    body.appendChild(selectRow('自动跳题间隔', 'qz-autonext-delay',
      [[300, '0.3 秒'], [600, '0.6 秒（默认）'], [1000, '1.0 秒'], [1500, '1.5 秒'], [2000, '2.0 秒']],
      function () { return normalizeAutoNextDelay(S.prefs.autoNextDelayMs); },
      function (v) {
        S.prefs.autoNextDelayMs = normalizeAutoNextDelay(v);
        if (autoNextHintNode) {
          autoNextHintNode.textContent = ' 答对后 ' + autoNextSecondsText(S.prefs.autoNextDelayMs) + ' 秒进入下一题';
        }
        paintAutoNextHint();
      }));
    body.appendChild(toggleRow('做完自动展开解析', '关闭后做完题先收起解析，可点按钮或按空格展开',
      function () { return S.prefs.autoExpandExplain !== false; },
      function (v) { S.prefs.autoExpandExplain = v; }, 'qz-auto-expand-explain'));
    /* 展开解析后自动滑到答案：长题干下答案在屏幕外，读者点开却看不到它，
       只能自己往下找——这个开关就是那一步。 */
    body.appendChild(toggleRow('展开解析后自动滑到答案', '展开解析时自动将答案区滚入视野',
      function () { return S.prefs.autoScrollToExplain !== false; },
      function (v) { S.prefs.autoScrollToExplain = v; }, 'qz-auto-scroll-explain'));
    body.appendChild(toggleRow('选项乱序', '共用备选答案池不参与乱序',
      function () { return S.prefs.shuffleOptions; },
      function (v) { S.prefs.shuffleOptions = v; }));
    body.appendChild(toggleRow('默认背题模式', '进入题目就展开答案与解析',
      function () { return S.prefs.reciteDefault; },
      function (v) { S.prefs.reciteDefault = v; S.recite = v; }));

    body.appendChild(pillField('字号', [['sm', '小'], ['md', '中'], ['lg', '大']],
      function () { return S.prefs.fontSize; },
      function (v) {
        applyFont(v);
        savePrefs();
        if (S.wb) { paintCard(); paintBar(); }
      }));

    body.appendChild(pillField('主题', [['light', '浅色'], ['dark', '深色'], ['system', '跟随系统']],
      function () { return themeNow(); },
      function (v) { applyTheme(v); savePrefs(); }));

    /* 排行榜昵称：留空就显示脱敏口令。写回点有三个——change、失焦与「完成」——
       因为手机上输入完直接点完成时不会先触发 blur。 */
    var nickField = el('div', 'qz-field');
    nickField.appendChild(el('span', 'qz-label', '排行榜昵称'));
    var nickIn = el('input', 'qz-input');
    nickIn.type = 'text';
    nickIn.maxLength = 16;
    nickIn.placeholder = '留空则显示脱敏口令';
    nickIn.value = S.prefs.nickname || '';
    var nickPromise = null;
    function commitNickname() {
      var v = String(nickIn.value || '').trim().slice(0, 16);
      nickIn.value = v;
      if (S.prefs.nickname === v) { return nickPromise; }
      S.prefs.nickname = v;
      nickPromise = savePrefs();
      return nickPromise;
    }
    on(nickIn, 'change', commitNickname);
    on(nickIn, 'blur', commitNickname);
    nickField.appendChild(nickIn);
    body.appendChild(nickField);

    var rhOpts = [];
    for (var rh = 0; rh <= 6; rh++) { rhOpts.push([rh, pad2(rh) + ':00']); }
    body.appendChild(selectRow('每日刷新时间', 'qz-refresh-hour', rhOpts,
      function () { return num(S.prefs.refreshHour, 2); },
      function (v) { S.prefs.refreshHour = num(v, 2); },
      afterPlanPref));

    /* 这里量的是「干净连对」：做错之后连续多少次全对才算真正掌握。标签说清楚它数的是
       什么，读者才知道把它调大意味着更长的巩固期。 */
    body.appendChild(selectRow('干净连对毕业次数', 'qz-master-streak',
      [[2, '2 次'], [3, '3 次'], [4, '4 次'], [5, '5 次'], [7, '7 次'], [10, '10 次']],
      function () { return num(S.prefs.masterStreakAfterWrong, 4); },
      function (v) { S.prefs.masterStreakAfterWrong = num(v, 4); },
      afterPlanPref));

    /* 目标保持率：调度器瞄准的可提取度。越高间隔越短、复习越多，这是读者唯一能直接
       权衡「记得牢」与「每天花多少时间」的旋钮。 */
    body.appendChild(selectRow('目标保持率', 'qz-r-target',
      [['0.80', '80%（间隔最长）'], ['0.85', '85%'], ['0.90', '90%（推荐）'], ['0.95', '95%（最稳）']],
      function () { return num(S.prefs.rTarget, 0.90).toFixed(2); },
      function (v) { S.prefs.rTarget = num(v, 0.90); },
      afterPlanPref));

    /* 学习日的起止由时区决定，不由设备时钟决定：换手机、换时区不该让「今天」跳一天。 */
    body.appendChild(selectRow('学习日时区', 'qz-timezone',
      [['Asia/Shanghai', 'Asia/Shanghai · 北京时间'],
        ['Asia/Tokyo', 'Asia/Tokyo · 东京'],
        ['UTC', 'UTC'],
        ['America/New_York', 'America/New_York · 纽约'],
        ['America/Los_Angeles', 'America/Los_Angeles · 洛杉矶'],
        ['Europe/London', 'Europe/London · 伦敦']],
      function () { return String(S.prefs.timezone || 'Asia/Shanghai'); },
      function (v) { S.prefs.timezone = String(v || 'Asia/Shanghai'); },
      afterPlanPref));

    body.appendChild(toggleRow('复习间隔浮动', '±8% 随机抖动，避免同一天的卡片挤在一起',
      function () { return S.prefs.fuzzEnabled !== false; },
      function (v) { S.prefs.fuzzEnabled = v; }, 'qz-fuzz-enabled'));

    /* 回闪重练时重新排列选项：第二次看到同一道题，读者记住的往往是「第二个是牙釉质」，
       而不是牙釉质本身。关掉它，回闪就只剩位置记忆。 */
    body.appendChild(toggleRow('回闪选项乱序', '回闪重练时重新排列选项，防止记住位置',
      function () { return S.prefs.shuffleFlashback !== false; },
      function (v) {
        S.prefs.shuffleFlashback = v;
        if (S.wb) { S.wb.optPerm = {}; }
      }, 'qz-shuffle-flashback'));

    body.appendChild(toggleRow('快斩模式：首次作答 1.5–5 秒内答对直接掌握（1.5 秒内防误触不触发）',
      '默认关闭，仅对客观题首次作答生效',
      function () { return !!S.prefs.quickSlashEnabled; },
      function (v) { S.prefs.quickSlashEnabled = v; }, 'qz-quick-slash'));

    var simThDirty = false;
    var simThRow = el('div', 'qz-sim-th-row');
    var simThHead = el('div', 'qz-sim-th-head');
    var simThLabel = el('label', 'qz-sim-th-label', '题干相似度阈值');
    simThLabel.setAttribute('for', 'qz-exp-sim-threshold');
    var simThVal = el('span', 'qz-sim-th-val');
    simThVal.id = 'qz-exp-sim-threshold-val';
    simThHead.appendChild(simThLabel);
    simThHead.appendChild(simThVal);
    var simThIn = el('input', 'qz-sim-th-range');
    simThIn.type = 'range';
    simThIn.id = 'qz-exp-sim-threshold';
    simThIn.min = '70';
    simThIn.max = '98';
    simThIn.step = '1';
    var simThPct = Math.round(normalizeSimDedupThreshold(S.prefs.expSimDedupThreshold) * 100);
    simThIn.value = String(simThPct);
    simThVal.textContent = simThPct + '%';
    var simThHint = el('span', 'qz-dim qz-sim-th-hint', '越高越严格，越不容易误跳');
    function syncSimThState() {
      var onNow = !!S.prefs.expSimDedupEnabled;
      simThIn.disabled = !onNow;
      if (onNow) {
        simThRow.classList.remove('is-disabled');
      } else {
        simThRow.classList.add('is-disabled');
      }
    }
    function applySimTh(shouldSave) {
      var pctVal = Math.round(normalizeSimDedupThreshold(Number(simThIn.value) / 100) * 100);
      simThIn.value = String(pctVal);
      simThVal.textContent = pctVal + '%';
      S.prefs.expSimDedupThreshold = normalizeSimDedupThreshold(pctVal / 100);
      if (shouldSave) {
        simThDirty = false;
        savePrefs();
      } else {
        simThDirty = true;
      }
    }
    on(simThIn, 'input', function () { applySimTh(false); });
    on(simThIn, 'change', function () { applySimTh(true); });
    simThRow.appendChild(simThHead);
    simThRow.appendChild(simThIn);
    simThRow.appendChild(simThHint);
    syncSimThState();

    body.appendChild(toggleRow('自动跳过高相似题（实验性，默认关闭）',
      '开启后按题干相似度阈值自动跳过并提示，可在提示里点恢复',
      function () { return !!S.prefs.expSimDedupEnabled; },
      function (v) {
        S.prefs.expSimDedupEnabled = v;
        syncSimThState();
      }, 'qz-exp-sim-dedup'));
    body.appendChild(simThRow);

    body.appendChild(selectRow('加练组题量（5 / 10 / 15 / 20 题）', 'qz-extra-group-size',
      [[5, '5 题'], [10, '10 题（默认）'], [15, '15 题'], [20, '20 题']],
      function () { return normalizeExtraGroupSize(S.prefs.extraGroupSize); },
      function (v) { S.prefs.extraGroupSize = normalizeExtraGroupSize(v); }));

    var hint = el('p', 'qz-sub');
    hint.textContent = '快捷键：1–5 / A–E 选项，Enter 确认或下一题，左右方向键切题，' +
      '空格 展开解析，S 收藏，G 答题卡，Esc 退出。';
    body.appendChild(hint);

    /* 这句话是给「把手机时间调快就能跳过复习」这个念头的一句实话：耗时由服务端记录，
       客户端时钟只影响它自己。 */
    var clockHint = el('p', 'qz-sub');
    clockHint.textContent = '作答时间由服务器记录，修改手机时间无效。';
    body.appendChild(clockHint);

    /* P2：仅正式已登录模式提供游客本地备份 JSON 导入入口。 */
    if (!window.__qzGuestFetch) {
      var impField = el('div', 'qz-field');
      impField.appendChild(el('span', 'qz-label', '游客备份迁移'));
      var impRow = el('div', 'qz-row');
      var impBtn = el('button', 'qz-btn is-soft is-sm', '导入游客本地备份 JSON');
      impBtn.type = 'button';
      impBtn.id = 'qz-import-guest-btn';
      var impIn = el('input');
      impIn.type = 'file';
      impIn.accept = '.json,application/json';
      impIn.hidden = true;
      impIn.id = 'qz-import-guest-file';
      on(impBtn, 'click', function () {
        impIn.value = '';
        if (typeof impIn.click === 'function') { impIn.click(); }
      });
      on(impIn, 'change', function () {
        var file = impIn.files && impIn.files[0];
        if (!file) { return; }
        function sendBackup(text) {
          var parsed = null;
          try {
            parsed = JSON.parse(String(text || ''));
          } catch (e0) {
            toast('导入失败：不是有效的 JSON 文件', true);
            return;
          }
          if (!parsed || typeof parsed !== 'object') {
            toast('导入失败：备份 JSON 格式无效', true);
            return;
          }
          var hasCards = parsed.cards !== undefined && parsed.cards !== null;
          var hasStates = parsed.states !== undefined && parsed.states !== null;
          var cardsIsArr = hasCards && Object.prototype.toString.call(parsed.cards) === '[object Array]';
          var statesIsArr = hasStates && Object.prototype.toString.call(parsed.states) === '[object Array]';
          if ((!hasCards && !hasStates) || (hasCards && !cardsIsArr) || (hasStates && !statesIsArr)) {
            toast('导入失败：备份 JSON 须包含 cards 或 states 数组', true);
            return;
          }
          var cards = cardsIsArr ? parsed.cards : [];
          var states = statesIsArr ? parsed.states : [];
          if (!cards.length && !states.length) {
            toast('导入失败：备份中没有可导入的卡片或状态', true);
            return;
          }
          impBtn.disabled = true;
          apiPost(API + '/import-guest-progress', { cards: cards, states: states }).then(function (r) {
            impBtn.disabled = false;
            var ic = num(r && r.importedCards, 0);
            var is = num(r && r.importedStates, 0);
            var sk = num(r && r.skippedCards, 0) + num(r && r.skippedStates, 0) + num(r && r.rejectedBank, 0);
            toast('已导入 ' + ic + ' 张卡片 / ' + is + ' 条状态，跳过重复或非公开题 ' + sk + ' 条');
          }).catch(function (err) {
            impBtn.disabled = false;
            toast('导入失败：' + ((err && err.message) || '网络异常'), true);
          });
        }
        if (typeof file.text === 'function') {
          file.text().then(sendBackup, function () {
            toast('读取备份文件失败', true);
          });
        } else if (typeof FileReader === 'function') {
          var reader = new FileReader();
          reader.onload = function () { sendBackup(reader.result); };
          reader.onerror = function () { toast('读取备份文件失败', true); };
          reader.readAsText(file);
        } else {
          toast('当前浏览器不支持读取本地文件', true);
        }
      });
      impRow.appendChild(impBtn);
      impRow.appendChild(impIn);
      impField.appendChild(impRow);
      body.appendChild(impField);
    }

    var foot = footRow();
    var out = el('button', 'qz-btn is-danger', '退出切换口令');
    /* 没开口令的部署不需要这个按钮：点了只会把读者送到一个不存在的解锁页。 */
    if (!S.gate) { out.hidden = true; }
    out.type = 'button';
    on(out, 'click', function () {
      out.disabled = true;
      apiPost(API + '/logout', {}).then(function () {
        try { window.location.reload(); } catch (e) {}
      }).catch(function (err) {
        out.disabled = false;
        toast('退出失败：' + (err.message || '未知错误'), true);
      });
    });
    foot.appendChild(out);

    var close = el('button', 'qz-btn is-soft', '完成');
    close.type = 'button';
    foot.appendChild(close);

    var d = dialog('设置', body, foot);
    on(close, 'click', function () {
      var p = commitNickname();
      if (simThDirty) {
        simThDirty = false;
        savePrefs();
      }
      d.close();
      if (typeof onClose === 'function') {
        if (p && typeof p.then === 'function') {
          p.then(onClose, onClose);
        } else {
          onClose();
        }
      }
    });
  }

  /* pillField 是「一行药丸」的通用写法：字号与主题共用它。
     点击后就地改选中态，不重建整块——弹窗里重建会让下面的复选框回到默认值。 */
  function pillField(label, opts, get, set) {
    var field = el('div', 'qz-field');
    field.appendChild(el('span', 'qz-label', label));
    var wrap = el('div', 'qz-scroll-x');
    for (var i = 0; i < opts.length; i++) {
      (function (o) {
        var b = el('button', 'qz-pill' + (get() === o[0] ? ' is-on' : ''), o[1]);
        b.type = 'button';
        on(b, 'click', function () {
          set(o[0]);
          qsa('.qz-pill', wrap).forEach(function (n) { n.className = 'qz-pill'; });
          b.className = 'qz-pill is-on';
        });
        wrap.appendChild(b);
      })(opts[i]);
    }
    field.appendChild(wrap);
    return field;
  }

  /* ── 7.1.1 智能七日课表（#14） ──────────────────────────────────────
     周一到周日显示顺序对应后端 weekday 数组 [1,2,3,4,5,6,0]（0 = 周日）。 */
  var WEEK_ORDER = [1, 2, 3, 4, 5, 6, 0];
  var WEEK_LABELS = ['周一', '周二', '周三', '周四', '周五', '周六', '周日'];
  function weeklyDayTag(day) {
    var active = num(day && day.activeDays, 0);
    if (active <= 0) { return { text: '连续0', cls: 'is-zero' }; }
    if (active < 2) { return { text: '平滑保底', cls: 'is-smooth' }; }
    return { text: '均值', cls: '' };
  }
  function buildWeeklySmartUI(host, planId, data, onSaved) {
    clear(host);
    var d = data || {};
    var unlocked = d.unlocked === true;
    var required = num(d.requiredDays, 21) || 21;
    var activeDays = num(d.activeDays, 0);
    var enabled = d.enabled === true;
    var quotas = arr(d.quotas).slice();
    var weights = arr(d.weights).slice();
    var days = arr(d.days);
    var byWeekday = {};
    for (var i = 0; i < days.length; i++) {
      if (days[i]) { byWeekday[num(days[i].weekday, -1)] = days[i]; }
    }
    function dayOf(wd) {
      if (byWeekday[wd]) { return byWeekday[wd]; }
      return {
        weekday: wd, activeDays: 0, totalDays: 0, avgMinutes: 0,
        weight: num(weights[wd], 1), quota: num(quotas[wd], 0)
      };
    }
    var head = el('div', 'qz-weekly-acts');
    var tog = el('button', 'qz-btn is-sm ' + (enabled ? 'is-primary' : 'is-soft') + ' qz-weekly-toggle',
      enabled ? '智能七日课表：已开启' : '开启智能七日课表');
    tog.type = 'button';
    tog.id = 'qz-weekly-toggle';
    tog.setAttribute('aria-pressed', enabled ? 'true' : 'false');
    tog.disabled = !unlocked;
    head.appendChild(tog);
    host.appendChild(head);
    if (!unlocked) {
      host.appendChild(el('p', 'qz-weekly-note',
        '已累计 ' + activeDays + ' / ' + required + ' 活跃天，满 ' + required + ' 天解锁智能七日课表。'));
      return;
    }
    host.appendChild(el('p', 'qz-weekly-note',
      '按周一至周日展示你最近 8 周的日均学习分钟与建议配额；可手动修改每日题量后确认。'));
    var wrap = el('div', 'qz-weekly-scroll');
    var table = el('table', 'qz-weekly-table');
    var thead = el('thead');
    var hr = el('tr');
    ['星期', '平均分钟', '权重', '样本', '配额'].forEach(function (t) { hr.appendChild(el('th', null, t)); });
    thead.appendChild(hr);
    table.appendChild(thead);
    var tbody = el('tbody');
    for (var wi = 0; wi < WEEK_ORDER.length; wi++) {
      (function (idx, wd) {
        var day = dayOf(wd);
        var tr = el('tr');
        tr.setAttribute('data-weekday', String(wd));
        tr.appendChild(el('td', null, WEEK_LABELS[idx]));
        tr.appendChild(el('td', null, fmtDec(num(day.avgMinutes, 0)) + ' 分'));
        tr.appendChild(el('td', null, fmtDec(num(day.weight, 0))));
        var tag = weeklyDayTag(day);
        var tdTag = el('td');
        tdTag.appendChild(el('span', 'qz-weekly-tag ' + tag.cls, tag.text));
        tr.appendChild(tdTag);
        var tdQ = el('td');
        var inp = el('input', 'qz-input qz-weekly-q');
        inp.type = 'number';
        inp.min = '0';
        inp.max = '999';
        inp.setAttribute('data-weekday', String(wd));
        inp.value = String(num(day.quota, 0));
        on(inp, 'input', function () {
          quotas[wd] = Math.max(0, num(inp.value, 0));
        });
        tdQ.appendChild(inp);
        tr.appendChild(tdQ);
        tbody.appendChild(tr);
      })(wi, WEEK_ORDER[wi]);
    }
    table.appendChild(tbody);
    wrap.appendChild(table);
    host.appendChild(wrap);
    var acts = el('div', 'qz-weekly-acts');
    var saveBtn = el('button', 'qz-btn is-sm is-primary qz-weekly-save', '确认七日课表');
    saveBtn.type = 'button';
    acts.appendChild(saveBtn);
    host.appendChild(acts);

    function postWeekly(payload, okMsg) {
      return apiPost(API + '/plans/' + encodeURIComponent(planId) + '/weekly-smart', payload)
        .then(function (r) {
          toast(okMsg || '七日课表已保存');
          if (onSaved) { onSaved(r || {}); }
          return r;
        }).catch(function (err) {
          toast('保存课表失败：' + (err.message || '网络异常'), true);
          return null;
        });
    }
    on(tog, 'click', function () {
      enabled = !enabled;
      tog.disabled = true;
      postWeekly({ enabled: enabled }, enabled ? '已开启智能七日课表' : '已关闭智能七日课表')
        .then(function () { tog.disabled = false; });
    });
    on(saveBtn, 'click', function () {
      saveBtn.disabled = true;
      var qs = [];
      for (var k = 0; k < 7; k++) {
        qs.push(num(quotas[k], num(dayOf(k).quota, 0)));
      }
      postWeekly({
        weeklyQuotas: qs,
        weeklyWeights: weights,
        weeklyManual: true,
        enabled: true
      }, '七日课表已保存').then(function () { saveBtn.disabled = false; });
    });
  }
  function loadWeeklySmart(planId, host, onSaved) {
    if (!planId) { return; }
    loading(host, '读取七日课表');
    apiGet(API + '/plans/' + encodeURIComponent(planId) + '/weekly-smart').then(function (r) {
      buildWeeklySmartUI(host, planId, r || {}, onSaved);
    }).catch(function (err) {
      clear(host);
      host.appendChild(el('p', 'qz-weekly-note', '七日课表读取失败：' + (err.message || '网络异常')));
    });
  }
  function openWeeklySmartDialog(plan) {
    var id = planID(plan);
    if (!id) { return; }
    var body = el('div', 'qz-weekly-box');
    var d = dialog('智能七日课表', body, null);
    loadWeeklySmart(id, body, function () {
      d.close();
      refreshBoot().then(function () { paintView(); });
    });
  }

  /* ── 7.2 计划切换面板 ────────────────────────────────────────────── */

  function openPlanPicker() {
    var body = el('div');
    var plans = arr(S.boot && S.boot.plans);
    var cur = activePlan();
    var list = el('div', 'qz-plan-list');

    plans.forEach(function (p) {
      var row = el('button', 'qz-plan-row' +
        (cur && planID(cur) === planID(p) ? ' is-on' : ''));
      row.type = 'button';
      row.appendChild(el('span', 'qz-plan-row-t', planName(p)));
      row.appendChild(el('span', 'qz-plan-row-m',
        '新 ' + num(pick(p, ['todayRemNew'], 0), 0) +
        ' · 复习 ' + num(pick(p, ['todayRemReview'], 0), 0)));
      on(row, 'click', function () { d.close(); activatePlan(p); });
      list.appendChild(row);
    });
    if (!plans.length) {
      list.appendChild(emptyBox('还没有计划', '新建一个，今天就能开始。'));
    }
    body.appendChild(list);

    var foot = footRow();
    var mk = el('button', 'qz-btn is-primary', '新建计划');
    mk.type = 'button';
    on(mk, 'click', function () { d.close(); openPlanDialog(null); });
    foot.appendChild(mk);

    var edit = el('button', 'qz-btn', '编辑当前计划');
    edit.type = 'button';
    if (!cur) { edit.hidden = true; }
    on(edit, 'click', function () { d.close(); openPlanDialog(cur); });
    foot.appendChild(edit);

    var del = el('button', 'qz-btn is-danger', '删除');
    del.type = 'button';
    if (!cur) { del.hidden = true; }
    on(del, 'click', function () { d.close(); removePlan(cur); });
    foot.appendChild(del);

    var d = dialog('学习计划', body, foot);
  }

  function activatePlan(plan) {
    var id = planID(plan);
    if (!id) { return; }
    apiPost(API + '/plans/' + encodeURIComponent(id) + '/activate', {}).then(function () {
      S.prefs.activePlanID = id;
      return refreshBoot();
    }).then(function () {
      paintView();
      toast('已切换到「' + planName(plan) + '」');
    }).catch(function (err) {
      toast('切换计划失败：' + (err.message || '未知错误'), true);
    });
  }

  function removePlan(plan) {
    var id = planID(plan);
    if (!id) { return; }
    var body = el('div');
    body.appendChild(el('p', 'qz-sub',
      '删除「' + planName(plan) + '」只删计划本身。已经做过的题、错题本与收藏都还在，' +
      '重新建一个计划不会丢进度。'));
    var resetLbl = el('label', 'qz-check qz-check-block');
    var resetCb = el('input');
    resetCb.type = 'checkbox';
    resetCb.id = 'qz-reset-srs';
    resetCb.checked = true;
    resetLbl.appendChild(resetCb);
    var resetMain = el('span', 'qz-check-main');
    resetMain.appendChild(el('span', 'qz-check-title', '同时清空该计划范围的待复习队列（保留全部做题记录、正确率与错题本）'));
    resetLbl.appendChild(resetMain);
    body.appendChild(resetLbl);

    var foot = footRow();
    var no = el('button', 'qz-btn', '保留');
    var yes = el('button', 'qz-btn is-danger', '确认删除');
    foot.appendChild(no);
    foot.appendChild(yes);
    var d = dialog('删除计划', body, foot);
    on(no, 'click', function () { d.close(); });
    on(yes, 'click', function () {
      yes.disabled = true;
      apiDel(API + '/plans/' + encodeURIComponent(id) + '?reset_srs=' + (resetCb.checked ? '1' : '0')).then(function () {
        d.close();
        if (String(S.prefs.activePlanID) === id) { S.prefs.activePlanID = ''; }
        return refreshBoot();
      }).then(function () {
        paintView();
        toast('计划已删除');
      }).catch(function (err) {
        yes.disabled = false;
        toast('删除失败：' + (err.message || '未知错误'), true);
      });
    });
  }


  /* ── 7.3 计划编辑器：两级勾选器 + 实时估题 ────────────────────────── */

  function emptySel() { return { banks: {}, subjects: {}, chapters: {} }; }

  function selFromScope(scope) {
    var s = emptySel();
    arr(scope && scope.banks).forEach(function (v) { s.banks[String(v)] = true; });
    arr(scope && scope.subjects).forEach(function (v) { s.subjects[String(v)] = true; });
    arr(scope && scope.chapters).forEach(function (v) { s.chapters[String(v)] = true; });
    return s;
  }

  function selToScope(sel) {
    function keys(o) {
      var out = [];
      for (var k in o) { if (Object.prototype.hasOwnProperty.call(o, k) && o[k]) { out.push(k); } }
      return out;
    }
    return { banks: keys(sel.banks), subjects: keys(sel.subjects), chapters: keys(sel.chapters) };
  }

  function openPlanDialog(plan) {
    var editing = plan ? planID(plan) : '';
    var body = el('div');
    var est = el('p', 'qz-est', '正在统计范围…');

    var nameField = el('div', 'qz-field');
    nameField.appendChild(el('span', 'qz-label', '计划名称'));
    var nameInput = el('input', 'qz-input');
    nameInput.type = 'text';
    nameInput.maxLength = 40;
    nameInput.placeholder = '例如：口腔解剖 · 第一轮';
    nameInput.value = plan ? planName(plan) : '';
    nameField.appendChild(nameInput);
    body.appendChild(nameField);

    var scopeField = el('div', 'qz-field');
    scopeField.appendChild(el('span', 'qz-label', '范围（勾选题库，再学科/院校，再章节/年份）'));
    var treeBox = el('div', 'qz-tree');
    loading(treeBox, '读取题库结构');
    scopeField.appendChild(treeBox);
    scopeField.appendChild(est);
    var estWarn = el('div', 'qz-est-warn');
    estWarn.id = 'qz-est-warn';
    estWarn.hidden = true;
    scopeField.appendChild(estWarn);
    body.appendChild(scopeField);

    var sel = plan ? selFromScope(plan.scope) : emptySel();
    var qModes = {};
    var typeStrs = {};
    var baseModes = arr(plan && plan.qModes);
    /* 不选＝全部四种题型。旧版默认 [1,2] 在新契约下只包含单选与多选，
       会把判断题与主观题默默排除在计划之外。 */
    if (!baseModes.length) { baseModes = [1, 2, 3, 4]; }
    baseModes.forEach(function (m) { qModes[Number(m)] = true; });
    arr(plan && plan.typeStrs).forEach(function (t) { typeStrs[String(t)] = true; });

    var modeField = el('div', 'qz-field');
    modeField.appendChild(el('span', 'qz-label', '题型'));
    var modeWrap = el('div', 'qz-scroll-x');
    QMODE_CHOICES.forEach(function (m) {
      var b = el('button', 'qz-pill' + (qModes[m.id] ? ' is-on' : ''), m.label);
      b.type = 'button';
      on(b, 'click', function () {
        qModes[m.id] = !qModes[m.id];
        b.className = 'qz-pill' + (qModes[m.id] ? ' is-on' : '');
        renderPlanTypes();
        runEstimate();
      });
      modeWrap.appendChild(b);
    });
    modeField.appendChild(modeWrap);
    body.appendChild(modeField);

    var typeField = el('div', 'qz-field');
    typeField.appendChild(el('span', 'qz-label', '细分题型（不选＝全部，按当前范围动态列出）'));
    var typeWrap = el('div', 'qz-scroll-x qz-wrap-x');
    typeField.appendChild(typeWrap);
    body.appendChild(typeField);
    /* lastBreakdown 来自 /plans/estimate 的 byTypeBreakdown：它按当前 scope 聚合、
       不按 typeStrs 裁剪，因此勾选一类题型不会让其它题型从列表里消失。 */
    var lastBreakdown = [];
    function renderPlanTypes() {
      renderBreakdownPills(typeWrap, lastBreakdown, typeStrs, qModes, function () {
        renderPlanTypes();
        runEstimate();
      }, '勾选范围后显示当前范围可选题型');
    }
    renderPlanTypes();

    var dailyNew = num(pick(plan, ['dailyNew'], 20), 20);
    var dailyReview = num(pick(plan, ['dailyReview'], 50), 50);
    var quotaMode = String(pick(plan, ['quotaMode'], 'fixed') || 'fixed');
    if (quotaMode !== 'deadline' && quotaMode !== 'unlimited') { quotaMode = 'fixed'; }
    var batchTarget = num(pick(plan, ['batchTarget'], 0), 0);
    var quotaField = el('div', 'qz-field');
    quotaField.appendChild(el('span', 'qz-label', '配额模式'));
    var quotaCards = el('div', 'qz-quota-cards');
    var quotaCardBtns = {};
    [['fixed', '固定每日', '按每日新学题量推进'],
      ['deadline', '按截止日平均', '按剩余天数动态均分'],
      ['unlimited', '无限制', '不设每日上限，按批次刷']].forEach(function (m) {
      var card = el('button', 'qz-quota-card' + (quotaMode === m[0] ? ' is-on' : ''));
      card.type = 'button';
      card.setAttribute('data-mode', m[0]);
      card.appendChild(el('b', null, m[1]));
      card.appendChild(el('span', null, m[2]));
      on(card, 'click', function () {
        quotaMode = m[0];
        syncQuotaUI();
        runEstimate();
      });
      quotaCardBtns[m[0]] = card;
      quotaCards.appendChild(card);
    });
    quotaField.appendChild(quotaCards);
    body.appendChild(quotaField);

    var fixedExtra = el('div', 'qz-quota-extra');
    fixedExtra.appendChild(numPicker('每日新学题量', dailyNew, [10, 20, 30, 50],
      function (v) { dailyNew = v; runEstimate(); }));
    fixedExtra.appendChild(numPicker('每日复习上限', dailyReview, [20, 50, 100],
      function (v) { dailyReview = v; }));
    body.appendChild(fixedExtra);

    var deadlineExtra = el('div', 'qz-quota-extra');
    var deadlineExpiredEl = el('p', 'qz-deadline-expired', '截止日已过，配额已降级按固定每日执行');
    deadlineExpiredEl.id = 'qz-deadline-expired';
    deadlineExpiredEl.hidden = true;
    deadlineExtra.appendChild(deadlineExpiredEl);
    body.appendChild(deadlineExtra);

    var unlimitedExtra = el('div', 'qz-quota-extra');
    unlimitedExtra.appendChild(numPicker('本批题量（0 = 全量）', batchTarget, [0, 50, 100, 200],
      function (v) { batchTarget = v; }, 0, 9999));
    unlimitedExtra.appendChild(el('p', 'qz-sub',
      '0 表示不设批次上限；填正整数则刷满该数量后结算并开启下一批。'));
    body.appendChild(unlimitedExtra);

    /* ── M9 调度设置 ────────────────────────────────────────────────
       这五项只是被存下来的偏好，服务端缺字段时按 balanced / 10 / grouped / [] / 0 读回，
       因此旧客户端写的计划不会因为这里新增了控件而被静默重置。 */
    var scheduleMode = String(pick(plan, ['scheduleMode'], 'balanced') || 'balanced');
    if (scheduleMode !== 'custom') { scheduleMode = 'balanced'; }
    var batchSize = num(pick(plan, ['batchSize'], 10), 10);
    var reviewInterleave = String(pick(plan, ['reviewInterleave'], 'grouped') || 'grouped');
    if (reviewInterleave !== 'full_mix') { reviewInterleave = 'grouped'; }
    var subjectOrder = arr(plan && plan.subjectOrder).map(String);
    var deadlineAt = num(pick(plan, ['deadlineAt'], 0), 0);
    var drawMode = String(pick(plan, ['drawMode'], 'legacy') || 'legacy');
    if (['legacy', 'order', 'reverse', 'order_chap_rand', 'reverse_chap_rand', 'subject_rand'].indexOf(drawMode) < 0) {
      drawMode = 'legacy';
    }
    var drawField = el('div', 'qz-field');
    drawField.appendChild(el('span', 'qz-label', '取题顺序'));
    var drawSel = el('select', 'qz-select');
    drawSel.id = 'qz-draw-mode';
    [['legacy', '沿用旧顺序（legacy）'], ['order', '正序（按阅读顺序）'], ['reverse', '倒序'],
      ['order_chap_rand', '章节内正序随机'], ['reverse_chap_rand', '章节内倒序随机'],
      ['subject_rand', '跨科随机']].forEach(function (o) {
      var opt = el('option');
      opt.value = o[0];
      opt.textContent = o[1];
      drawSel.appendChild(opt);
    });
    drawSel.value = drawMode;
    drawField.appendChild(drawSel);
    body.appendChild(drawField);

    var startPoints = {};
    var initStartPoints = (plan && plan.startPoints) ? plan.startPoints : {};
    for (var spk in initStartPoints) {
      if (Object.prototype.hasOwnProperty.call(initStartPoints, spk) && initStartPoints[spk]) {
        startPoints[spk] = String(initStartPoints[spk]);
      }
    }
    var undoPresetSubjects = {};
    var loadedTrees = [];
    var beforeAction = String(pick(plan, ['beforeAction'], 'master') || 'master');
    if (beforeAction !== 'defer') { beforeAction = 'master'; }
    var startBox = el('div', 'qz-field qz-start-box');
    startBox.id = 'qz-start-box';
    startBox.hidden = !(drawMode === 'order' || drawMode === 'reverse');
    startBox.appendChild(el('span', 'qz-label', '分科起始点（仅正序 / 倒序可用）'));
    var startList = el('div', 'qz-start-list');
    startBox.appendChild(startList);
    startBox.appendChild(pillField('起始点之前的前置题',
      [['master', '前置题预置已掌握'], ['defer', '前置题顺延到本轮末尾']],
      function () { return beforeAction; },
      function (v) { beforeAction = v === 'defer' ? 'defer' : 'master'; }));
    body.appendChild(startBox);
    on(drawSel, 'change', function () {
      drawMode = String(drawSel.value || 'legacy');
      startBox.hidden = !(drawMode === 'order' || drawMode === 'reverse');
      renderStartPoints();
    });

    body.appendChild(pillField('取题模式', [['balanced', '均衡推进'], ['custom', '自定义顺序']],
      function () { return scheduleMode; },
      function (v) {
        scheduleMode = v === 'custom' ? 'custom' : 'balanced';
        orderBox.hidden = scheduleMode !== 'custom';
        renderOrder();
      }));

    body.appendChild(numPicker('微块大小（5–100 题）', batchSize, [5, 10, 20, 50],
      function (v) { batchSize = v; }, 5, 100));

    body.appendChild(pillField('复习聚合', [['grouped', '按科分组'], ['full_mix', '跨科全混']],
      function () { return reviewInterleave; },
      function (v) { reviewInterleave = v === 'full_mix' ? 'full_mix' : 'grouped'; }));

    /* 科目顺序：自定义模式下才展开。勾选决定「激活子集」，上下移决定取题顺序；
       清单本身来自读者在范围树里勾中的节点，因此 6 个库各自的层深都不需要在这里硬编码。 */
    var orderBox = el('div', 'qz-field');
    orderBox.hidden = scheduleMode !== 'custom';
    orderBox.appendChild(el('span', 'qz-label', '科目顺序（自定义模式下生效）'));
    var orderList = el('div', 'qz-subj-order');
    orderList.id = 'qz-subj-order';
    orderBox.appendChild(orderList);
    var orderTip = el('p', 'qz-subj-tip');
    orderTip.id = 'qz-subj-tip';
    orderTip.hidden = true;
    orderBox.appendChild(orderTip);
    body.appendChild(orderBox);

    var orderRows = [];

    /* hasSchoolSubject 决定「按基础到临床」这个快捷按钮出不出现。
       院校真题库的第一层是院校而不是学科，把 41 所院校按基础到临床排序是一句没有意义的话，
       所以那里只按院校列表展示，不给这个按钮、也不做任何映射。 */
    function hasSchoolSubject() {
      for (var i = 0; i < orderRows.length; i++) {
        if (orderRows[i].bank === 'school') { return true; }
      }
      return false;
    }

    /* basicToClinicalRank 只给「按基础到临床预设排序」这一个按钮用，是显示层的排序键：
       它不改服务端任何字段，也不决定取题——取题顺序永远是读者最后看到的那个列表。
       关键词表按「基础到临床」两段排，命中不了的一律落到中间，保持原有相对顺序。 */
    var BASIC_WORDS = ['解剖', '组胚', '组织学', '生理', '生化', '生物化学', '病理', '药理',
      '微生物', '免疫', '细胞生物', '遗传', '预防', '流行病', '卫生'];
    var CLINIC_WORDS = ['内科', '外科', '修复', '正畸', '儿牙', '儿童口腔', '黏膜', '牙体牙髓',
      '牙周', '颌面', '口腔颌面', '影像', '麻醉', '急诊'];

    function basicToClinicalRank(title) {
      var t = String(title || '');
      for (var i = 0; i < BASIC_WORDS.length; i++) {
        if (t.indexOf(BASIC_WORDS[i]) >= 0) { return i; }
      }
      for (var j = 0; j < CLINIC_WORDS.length; j++) {
        if (t.indexOf(CLINIC_WORDS[j]) >= 0) { return 100 + j; }
      }
      return 50;
    }

    function bareNodeId(id) {
      var s = String(id || '');
      var m = s.match(/^[^:]+:[a-z]+:(.+)$/);
      return m ? m[1] : s;
    }

    function initOrder() {
      var all = subjectChoices(sel);
      var seen = {};
      for (var i = 0; i < orderRows.length; i++) { seen[orderRows[i].id] = true; }
      /* 计划里存过的顺序先铺一遍；之后每次范围变化只把新出现的节点追加到末尾，
         已有的顺序与勾选状态一律保留——读者排好的顺序不该被他多勾一个学科打乱。
         空数组不等于「一个都不要」：从没存过顺序的计划，整份勾选都是激活的。 */
      if (!orderRows.length && subjectOrder.length) {
        var pos = {}, barePos = {};
        for (var j = 0; j < subjectOrder.length; j++) {
          var sid = subjectOrder[j];
          pos[sid] = j;
          var b = bareNodeId(sid);
          if (barePos[b] === undefined) { barePos[b] = j; }
        }
        var seeded = [];
        for (var k = 0; k < all.length; k++) {
          var item = all[k];
          var p = pos[item.id];
          if (p === undefined) { p = barePos[bareNodeId(item.id)]; }
          if (p === undefined) { continue; }
          seeded.push({
            id: item.id, title: item.title, bank: item.bank,
            partial: !!item.partial, on: true, _pos: p
          });
        }
        seeded.sort(function (a, b) { return a._pos - b._pos; });
        orderRows = seeded;
        for (var m = 0; m < orderRows.length; m++) { seen[orderRows[m].id] = true; }
      }
      for (var n = 0; n < all.length; n++) {
        if (seen[all[n].id]) { continue; }
        orderRows.push({
          id: all[n].id, title: all[n].title, bank: all[n].bank,
          partial: !!all[n].partial, on: true
        });
      }
      /* 范围里被取消的节点也要从清单里退场，否则「激活子集」会包含一个不在范围内的 id。 */
      var live = {};
      for (var p = 0; p < all.length; p++) { live[all[p].id] = all[p]; }
      orderRows = orderRows.filter(function (r) {
        var cur = live[r.id];
        if (!cur) { return false; }
        r.title = cur.title;
        r.bank = cur.bank;
        r.partial = !!cur.partial;
        return true;
      });
    }

    function currentOrder() {
      var out = [];
      for (var i = 0; i < orderRows.length; i++) {
        if (orderRows[i].on) { out.push(orderRows[i].id); }
      }
      return out;
    }

    function moveRow(at, delta) {
      var to = at + delta;
      if (to < 0 || to >= orderRows.length) { return; }
      var row = orderRows[at];
      orderRows.splice(at, 1);
      orderRows.splice(to, 0, row);
      renderOrder();
    }

    function renderOrder() {
      if (scheduleMode !== 'custom' || orderBox.hidden) {
        clear(orderList);
        var presetHidden = qs('#qz-subj-preset');
        if (presetHidden) { presetHidden.hidden = false; }
        orderTip.hidden = true;
        return;
      }
      initOrder();
      clear(orderList);
      if (!orderRows.length) {
        orderList.appendChild(el('p', 'qz-subj-empty',
          '先在范围里勾选学科或院校，这里就会出现可排序的清单。'));
      }
      orderRows.forEach(function (row, i) {
        var line = el('div', 'qz-subj-row' + (row.on ? ' is-on' : ''));
        var cb = el('input');
        cb.type = 'checkbox';
        cb.checked = row.on;
        cb.setAttribute('aria-label', '激活 ' + row.title);
        on(cb, 'change', function () { row.on = !!cb.checked; renderOrder(); });
        line.appendChild(cb);
        line.appendChild(el('span', 'qz-subj-name', row.title));
        if (row.partial) {
          line.appendChild(el('span', 'qz-subj-part', '部分'));
        }
        var acts = el('div', 'qz-subj-acts');
        var up = el('button', 'qz-subj-btn', '上移');
        up.type = 'button';
        up.disabled = i === 0;
        on(up, 'click', function () { moveRow(i, -1); });
        var dn = el('button', 'qz-subj-btn', '下移');
        dn.type = 'button';
        dn.disabled = i === orderRows.length - 1;
        on(dn, 'click', function () { moveRow(i, 1); });
        acts.appendChild(up);
        acts.appendChild(dn);
        line.appendChild(acts);
        orderList.appendChild(line);
      });

      var school = hasSchoolSubject();
      var preset = qs('#qz-subj-preset');
      if (preset) { preset.hidden = school; }
      orderTip.hidden = !school;
      if (school) { orderTip.textContent = '院校真题库按院校列表排序，不套用基础到临床。'; }
    }

    var presetBtn = el('button', 'qz-btn is-sm is-soft qz-subj-preset', '按基础到临床预设排序');
    presetBtn.type = 'button';
    presetBtn.id = 'qz-subj-preset';
    on(presetBtn, 'click', function () {
      var base = orderRows.slice();
      var idx = {};
      for (var i = 0; i < base.length; i++) { idx[base[i].id] = i; }
      orderRows.sort(function (a, b) {
        var ra = basicToClinicalRank(a.title);
        var rb = basicToClinicalRank(b.title);
        if (ra !== rb) { return ra - rb; }
        return idx[a.id] - idx[b.id];
      });
      renderOrder();
    });
    orderBox.appendChild(presetBtn);

    /* 截止日：日期选择器给出的是本地日历日，转成 Unix 秒交给服务端。
       留空就是 0，预测窗口退回 60 天——「没有截止日」是一个合法答案，不是缺失。 */
    var dlField = el('div', 'qz-field');
    dlField.appendChild(el('span', 'qz-label', '考试截止日（可选）'));
    var dlInput = el('input', 'qz-input');
    dlInput.type = 'date';
    dlInput.id = 'qz-deadline';
    if (deadlineAt > 0) { dlInput.value = ymdOf(deadlineAt); }
    on(dlInput, 'change', function () {
      deadlineAt = dlInput.value ? Math.floor(new Date(dlInput.value + 'T00:00:00').getTime() / 1000) : 0;
      if (!isFinite(deadlineAt) || deadlineAt < 0) { deadlineAt = 0; }
      syncQuotaUI();
    });
    dlField.appendChild(dlInput);
    dlField.appendChild(el('p', 'qz-sub', '留空表示没有截止日，未来负荷按 60 天推演。'));
    deadlineExtra.appendChild(dlField);
    function syncQuotaUI() {
      ['fixed', 'deadline', 'unlimited'].forEach(function (k) {
        if (quotaCardBtns[k]) {
          quotaCardBtns[k].className = 'qz-quota-card' + (quotaMode === k ? ' is-on' : '');
        }
      });
      fixedExtra.hidden = quotaMode !== 'fixed';
      deadlineExtra.hidden = quotaMode !== 'deadline';
      unlimitedExtra.hidden = quotaMode !== 'unlimited';
      if (dlField) { dlField.hidden = quotaMode !== 'deadline'; }
      var expired = !!(plan && plan.deadlineExpired === true);
      if (quotaMode === 'deadline' && deadlineAt > 0 && deadlineAt < Math.floor(Date.now() / 1000)) {
        expired = true;
      }
      deadlineExpiredEl.hidden = !(quotaMode === 'deadline' && expired);
    }
    syncQuotaUI();

    var skipTomorrow = plan ? (pick(plan, ['skipTomorrowOnFirstRight'], true) !== false) : true;
    var skipField = el('div', 'qz-field');
    var skipLbl = el('label', 'qz-check qz-check-block');
    var skipCb = el('input');
    skipCb.type = 'checkbox';
    skipCb.id = 'qz-skip-tomorrow';
    skipCb.checked = skipTomorrow;
    on(skipCb, 'change', function () { skipTomorrow = !!skipCb.checked; });
    skipLbl.appendChild(skipCb);
    var skipMain = el('span', 'qz-check-main');
    skipMain.appendChild(el('span', 'qz-check-title', '首次答对延后复习'));
    skipMain.appendChild(el('span', 'qz-check-sub',
      '首次答对的新题不安排次日复习，按题目难度延后到 6–14 天后巩固；无官方难度标注的题（如部分自定义/佛脚题库）按中等 10 天起步，之后仍按你的真实表现自动收敛'));
    skipLbl.appendChild(skipMain);
    skipField.appendChild(skipLbl);
    body.appendChild(skipField);

    /* #14 正交「开启智能七日课表」开关：满 21 天解锁，可叠用于 fixed/deadline。 */
    var weeklyBox = el('div', 'qz-weekly-box');
    weeklyBox.id = 'qz-weekly-box';
    body.appendChild(weeklyBox);
    if (editing) {
      loadWeeklySmart(editing, weeklyBox, function () {
        loadWeeklySmart(editing, weeklyBox, null);
      });
    } else {
      weeklyBox.appendChild(el('p', 'qz-weekly-note', '保存计划后可开启智能七日课表。'));
    }

    var foot = footRow();
    var cancel = el('button', 'qz-btn', '取消');
    var save = el('button', 'qz-btn is-primary', editing ? '保存修改' : '创建计划');
    foot.appendChild(cancel);
    foot.appendChild(save);

    var d = dialog(editing ? '编辑计划' : '新建计划', body, foot);
    on(cancel, 'click', function () { d.close(); });

    function currentScope() { return selToScope(sel); }
    function currentModes() {
      var out = [];
      for (var k in qModes) { if (qModes[k]) { out.push(Number(k)); } }
      return out;
    }
    function currentTypes() {
      var out = [];
      for (var k in typeStrs) { if (typeStrs[k]) { out.push(k); } }
      return out;
    }

    var estSeq = 0;
    var estTimer = 0;
    var estCtrl = null;
    /* 勾选/输入触发的估算走 220ms 防抖，并取消上一次未完成的请求；
       首次打开弹窗传入 immediate === true，立即发一次免得读者先看到空白。 */
    function runEstimate(immediate) {
      var mine = ++estSeq;
      if (estTimer) { clearTimeout(estTimer); estTimer = 0; }
      if (estCtrl) {
        try { estCtrl.abort(); } catch (e0) {}
        estCtrl = null;
      }
      function fire() {
        if (typeof body !== 'undefined' && body && body.isConnected === false) { return; }
        est.textContent = '正在统计范围…';
        var myCtrl = null;
        if (typeof AbortController === 'function') {
          myCtrl = new AbortController();
        }
        estCtrl = myCtrl;
        var hooks = myCtrl ? { signal: myCtrl.signal } : null;
        apiPost(API + '/plans/estimate', {
          scope: currentScope(), qModes: currentModes(), typeStrs: currentTypes()
        }, hooks).then(function (r) {
          if (mine !== estSeq) { return; }
          if (estCtrl === myCtrl) { estCtrl = null; }
          var n = num(r && r.count, 0);
          var total = num(r && r.totalInScope, n);
          var learnedIn = num(r && r.learnedInScope, 0);
          var unlearned = (r && r.unlearned !== undefined) ? num(r.unlearned, 0) : Math.max(0, total - learnedIn);
          var hint = String((r && r.scopeHintCode) || '');
          clear(est);
          est.appendChild(document.createTextNode('当前范围共 '));
          est.appendChild(el('b', null, String(n)));
          est.appendChild(document.createTextNode(' 题'));
          if (n === 0) { est.appendChild(document.createTextNode('：勾一个学科或章节再试')); }
          var warn = '';
          if (hint === 'exhausted' || (total > 0 && unlearned === 0)) {
            warn = '范围内题目已全部学完（已学 ' + learnedIn + ' / ' + total + ' 题），没有可用的新学题。';
          } else if (hint === 'filtered_by_type') {
            warn = '受细分题型筛选影响，可用新题仅剩 ' + unlearned + ' 题' +
              (unlearned < dailyNew ? '，少于每日新学 ' + dailyNew + ' 题。' : '。');
          } else if (hint === 'low_scope_volume') {
            warn = '当前范围题量较少，可用新题仅剩 ' + unlearned + ' 题' +
              (unlearned < dailyNew ? '，少于每日新学 ' + dailyNew + ' 题。' : '。');
          } else if (unlearned < dailyNew) {
            warn = '可用新题仅剩 ' + unlearned + ' 题，少于每日新学 ' + dailyNew + ' 题。';
          }
          estWarn.textContent = warn;
          estWarn.hidden = !warn;
          lastBreakdown = (r && r.byTypeBreakdown !== undefined) ? normBreakdown(r.byTypeBreakdown) : null;
          renderPlanTypes();
        }).catch(function (err) {
          if (mine !== estSeq) { return; }
          if (estCtrl === myCtrl) { estCtrl = null; }
          if (err && err.name === 'AbortError') { return; }
          est.textContent = '范围统计失败，请稍后重试';
          estWarn.hidden = true;
        });
      }
      if (immediate === true) {
        fire();
        return;
      }
      estTimer = setTimeout(function () {
        estTimer = 0;
        fire();
      }, 220);
    }

    /* #10 分科起始点：只在 order / reverse 下渲染；选章后拉该章题目，选完调 preview-start。 */
    function findNodeInTrees(id) {
      for (var ti = 0; ti < loadedTrees.length; ti++) {
        var found = null;
        (function walk(list) {
          for (var i = 0; i < list.length && !found; i++) {
            if (treeNodeId(list[i]) === id) { found = list[i]; return; }
            if (arr(list[i] && list[i].children).length) { walk(list[i].children); }
          }
        })(arr(loadedTrees[ti].nodes));
        if (found) { return found; }
      }
      return null;
    }
    function previewStartPoint(subjectId, chapterId, qid, previewEl) {
      return apiPost(API + '/plans/preview-start', {
        scope: currentScope(), qModes: currentModes(), typeStrs: currentTypes(),
        drawMode: drawMode, subjectId: subjectId, chapterId: chapterId || '', qid: qid || '',
        direction: drawMode === 'reverse' ? 'desc' : 'asc'
      }).then(function (r) {
        var gotQid = String((r && r.qid) || qid || '');
        if (gotQid) { startPoints[subjectId] = gotQid; }
        var head = String((r && r.stemHead) || '').replace(/\n+/g, ' / ');
        var txt = '起点：' + head + ' · 前置 ' + num(r && r.priorCount, 0) + ' 题';
        if (r && r.alignedToGroup) { txt += ' · 已对齐题组首'; }
        previewEl.textContent = txt;
        previewEl.hidden = false;
        return r;
      }).catch(function (err) {
        previewEl.textContent = '起点预览失败：' + (err.message || '网络异常');
        previewEl.hidden = false;
      });
    }
    function clearStartPoint(subjectId, previewEl) {
      var had = !!startPoints[subjectId];
      delete startPoints[subjectId];
      if (had) { undoPresetSubjects[subjectId] = true; }
      if (previewEl) { previewEl.hidden = true; previewEl.textContent = ''; }
    }
    function renderStartPoints() {
      if (!startList) { return; }
      clear(startList);
      if (!(drawMode === 'order' || drawMode === 'reverse')) { return; }
      var subs = subjectChoices(sel);
      var live = {};
      for (var i = 0; i < subs.length; i++) { live[subs[i].id] = subs[i]; }
      for (var sk in startPoints) {
        if (Object.prototype.hasOwnProperty.call(startPoints, sk) && !live[sk]) {
          delete startPoints[sk];
          undoPresetSubjects[sk] = true;
        }
      }
      if (!subs.length) {
        startList.appendChild(el('p', 'qz-sub', '先在范围里勾选学科，这里就会出现可设起始点的分科清单。'));
        return;
      }
      subs.forEach(function (sub) {
        var row = el('div', 'qz-start-row');
        row.setAttribute('data-subject', sub.id);
        var head = el('div', 'qz-start-row-h');
        head.appendChild(el('span', 'qz-start-name', sub.title));
        if (startPoints[sub.id]) {
          head.appendChild(el('span', 'qz-badge', '当前起点 ' + startPoints[sub.id]));
        }
        row.appendChild(head);
        var node = findNodeInTrees(sub.id);
        var chapters = arr(node && node.children);
        var chapSel = el('select', 'qz-select qz-start-chapter');
        var c0 = el('option');
        c0.value = '';
        c0.textContent = chapters.length ? '选择起始章…' : '此学科没有可选章节';
        chapSel.appendChild(c0);
        chapters.forEach(function (ch) {
          var opt = el('option');
          opt.value = treeNodeId(ch);
          opt.textContent = String(pick(ch, ['title', 'name'], treeNodeId(ch)));
          chapSel.appendChild(opt);
        });
        row.appendChild(chapSel);
        var qSel = el('select', 'qz-select qz-start-qid');
        var q0 = el('option');
        q0.value = '';
        q0.textContent = '选择起始题…';
        qSel.appendChild(q0);
        qSel.hidden = true;
        row.appendChild(qSel);
        var prevEl = el('div', 'qz-start-preview');
        prevEl.hidden = true;
        row.appendChild(prevEl);
        var acts = el('div', 'qz-fb-acts');
        var clr = el('button', 'qz-btn is-sm is-soft qz-start-clear', '清除起点');
        clr.type = 'button';
        on(clr, 'click', function () {
          clearStartPoint(sub.id, prevEl);
          chapSel.value = '';
          qSel.value = '';
          qSel.hidden = true;
          renderStartPoints();
        });
        acts.appendChild(clr);
        row.appendChild(acts);
        on(chapSel, 'change', function () {
          var cid = String(chapSel.value || '');
          clear(qSel);
          var empty = el('option');
          empty.value = '';
          empty.textContent = '选择起始题…';
          qSel.appendChild(empty);
          qSel.hidden = !cid;
          prevEl.hidden = true;
          if (!cid) { return; }
          apiGet(API + '/questions?mode=chapter&chapter_id=' + encodeURIComponent(cid) + '&limit=50')
            .then(function (r) {
              var qs = arr(r && r.questions);
              qs.forEach(function (qq) {
                var opt = el('option');
                opt.value = String(qq.qid || '');
                opt.textContent = String(qq.stem || qq.qid || '').slice(0, 40);
                qSel.appendChild(opt);
              });
              if (qs.length === 1) {
                qSel.value = String(qs[0].qid || '');
                previewStartPoint(sub.id, cid, qSel.value, prevEl);
              }
            }).catch(function () {});
        });
        on(qSel, 'change', function () {
          var qid = String(qSel.value || '');
          if (!qid) {
            clearStartPoint(sub.id, prevEl);
            return;
          }
          previewStartPoint(sub.id, String(chapSel.value || ''), qid, prevEl);
        });
        startList.appendChild(row);
      });
    }

    loadAllTrees().then(function (trees) {
      clear(treeBox);
      loadedTrees = trees;
      trees.forEach(function (t) { S.trees[t.id] = t.nodes; });
      var openState = initTreeOpen(trees, sel);
      /* 科目顺序清单读的是范围树里的节点名，因此它必须在树到位之后再画一次。 */
      buildScopeTree(treeBox, trees, sel, function () { runEstimate(); renderOrder(); renderStartPoints(); }, openState);
      renderOrder();
      renderStartPoints();
      runEstimate(true);
    });

    on(save, 'click', function () {
      var name = (nameInput.value || '').trim();
      if (!name) { nameInput.focus(); toast('先给计划起个名字', true); return; }
      var scope = currentScope();
      if (!scope.banks.length && !scope.subjects.length && !scope.chapters.length) {
        toast('至少勾选一个题库或章节', true);
        return;
      }
      save.disabled = true;
      save.textContent = '保存中…';
      var payload = {
        name: name,
        scope: scope,
        qModes: currentModes(),
        typeStrs: currentTypes(),
        dailyNew: dailyNew,
        dailyReview: dailyReview,
        skipTomorrowOnFirstRight: !!skipTomorrow,
        /* M9 / A5 的调度设置。subjectOrder 只在自定义模式下有意义，
           其它模式一律发空数组：一个不生效的顺序存下来只会在下次打开时误导读者。 */
        scheduleMode: scheduleMode,
        batchSize: batchSize,
        reviewInterleave: reviewInterleave,
        subjectOrder: scheduleMode === 'custom' ? currentOrder() : [],
        deadlineAt: deadlineAt,
        quotaMode: quotaMode,
        batchTarget: quotaMode === 'unlimited' ? batchTarget : 0,
        drawMode: drawMode,
        startPoints: (drawMode === 'order' || drawMode === 'reverse') ? startPoints : {},
        beforeAction: beforeAction,
        undoPresetSubjects: (function () {
          var arrOut = [];
          for (var uk in undoPresetSubjects) {
            if (Object.prototype.hasOwnProperty.call(undoPresetSubjects, uk) && undoPresetSubjects[uk]) {
              arrOut.push(uk);
            }
          }
          return arrOut;
        })(),
        setActive: true
      };
      if (editing) { payload.planId = editing; }
      apiPost(API + '/plans', payload).then(function (r) {
        var id = String(pick(r, ['planId', 'id'], editing));
        if (id) { S.prefs.activePlanID = id; }
        d.close();
        return refreshBoot();
      }).then(function () {
        paintView();
        toast(editing ? '计划已更新' : '计划已创建');
      }).catch(function (err) {
        save.disabled = false;
        save.textContent = editing ? '保存修改' : '创建计划';
        toast('保存失败：' + (err.message || '未知错误'), true);
      });
    });
  }

  /* numPicker 是「一个数字输入 + 几个预设药丸」。min/max 可选：
     微块大小只允许 5..100，而每日题量允许到 999——夹取范围由调用方给，不由这里猜。 */
  function numPicker(label, value, presets, onChange, min, max) {
    var lo = num(min, 1);
    var hi = num(max, 999);
    var field = el('div', 'qz-field');
    field.appendChild(el('span', 'qz-label', label));
    var row = el('div', 'qz-scroll-x');
    var input = el('input', 'qz-input');
    input.type = 'number';
    input.min = String(lo);
    input.max = String(hi);
    input.value = String(value);
    on(input, 'input', function () {
      var v = Math.max(lo, Math.min(hi, num(input.value, value)));
      onChange(v);
    });
    row.appendChild(input);
    presets.forEach(function (n) {
      var b = el('button', 'qz-pill', String(n));
      b.type = 'button';
      on(b, 'click', function () {
        input.value = String(n);
        onChange(n);
        qsa('.qz-pill', row).forEach(function (x) { x.className = 'qz-pill'; });
        b.className = 'qz-pill is-on';
      });
      row.appendChild(b);
    });
    field.appendChild(row);
    return field;
  }

  /* treeInflight 按库名去重在途 /tree 请求：计划编辑器与章节/模考同时要树时只打一次。 */
  var treeInflight = {};

  function loadAllTrees() {
    var banks = arr(S.boot && S.boot.banks);
    var ids = [];
    for (var i = 0; i < banks.length; i++) {
      var id = String(pick(banks[i] || {}, ['bankKey', 'id', 'bank', 'key'], ''));
      if (id) { ids.push(id); }
    }
    if (!ids.length) { ids = BANK_FALLBACK.map(function (b) { return b.id; }); }
    return Promise.all(ids.map(function (id) {
      /* 已有非空节点时直接复用缓存，避免每次打开计划弹窗都把全部题库 /tree 重打一遍。 */
      var cached = S.trees[id];
      if (arr(cached).length) { return Promise.resolve({ id: id, nodes: cached }); }
      return loadTree(id, true).then(function (nodes) {
        return { id: id, nodes: arr(nodes) };
      }).catch(function () { return { id: id, nodes: [] }; });
    }));
  }

  function treeNodeId(n) { return String(pick(n, ['nodeId', 'nodeID', 'id'], '')); }

  /* subjectChoices 把读者勾中的学科/院校（含仅勾部分章节的学科，以及整库勾选下的学科单元）
     翻成「id + 名称 + 是否部分」的清单。目录里找不到的 id 仍然保留。 */
  function subjectChoices(sel) {
    var want = {}, ids = [];
    for (var k in sel.subjects) {
      if (Object.prototype.hasOwnProperty.call(sel.subjects, k) && sel.subjects[k]) {
        want[k] = true;
        ids.push(k);
      }
    }
    function isFinestUnit(node) {
      var kids = arr(node && node.children);
      if (!kids.length) { return false; }
      for (var i = 0; i < kids.length; i++) {
        if (arr(kids[i] && kids[i].children).length) { return false; }
      }
      return true;
    }
    var out = [], seen = {}, expanded = {};
    function walk(bank, list, underSubject, bankWhole) {
      for (var i = 0; i < (list || []).length; i++) {
        var node = list[i] || {};
        var id = treeNodeId(node);
        var title = String(pick(node, ['title', 'name'], id));
        var kids = arr(node.children);
        var isDirect = !!(id && want[id]);
        /* 上层容器节点（如 L1 学科刷题，其子节点仍有章节）：不把容器自身放进顺序列表，
           改为展开到其下全部最细学科单元（或叶子），并记录 expanded 防止兜底循环回填裸 id。 */
        if (isDirect && kids.length > 0 && !isFinestUnit(node)) {
          if (id) { expanded[id] = true; }
          if (!underSubject) {
            walk(bank, kids, false, true);
          }
          continue;
        }
        if (isDirect && !seen[id]) {
          seen[id] = true;
          out.push({ id: id, title: title, bank: bank, partial: false });
        }
        var covered = underSubject || isDirect;
        if (!covered) {
          if (bankWhole) {
            if ((isFinestUnit(node) || !kids.length) && id && !seen[id]) {
              seen[id] = true;
              out.push({ id: id, title: title, bank: bank, partial: false });
              covered = true;
            }
          } else if (isFinestUnit(node) && hasCheckedDescendant(sel, node) && id && !seen[id]) {
            seen[id] = true;
            out.push({ id: id, title: title, bank: bank, partial: true });
            covered = true;
          }
        }
        if (kids.length) {
          walk(bank, kids, covered, bankWhole);
        }
      }
    }
    for (var bank in S.trees) {
      if (Object.prototype.hasOwnProperty.call(S.trees, bank)) {
        walk(bank, S.trees[bank], false, !!(sel.banks && sel.banks[bank]));
      }
    }
    for (var j = 0; j < ids.length; j++) {
      if (!seen[ids[j]] && !expanded[ids[j]]) { out.push({ id: ids[j], title: ids[j], bank: '', partial: false }); }
    }
    return out;
  }

  /* ymdOf 把 Unix 秒折成本地日历日 YYYY-MM-DD，给日期选择器回填用。 */
  function ymdOf(sec) {
    var d = new Date(num(sec, 0) * 1000);
    if (!isFinite(d.getTime())) { return ''; }
    return d.getFullYear() + '-' + pad2(d.getMonth() + 1) + '-' + pad2(d.getDate());
  }

  /* dayLabelOf 把 Unix 秒折成「YYYY-MM-DD HH:MM」，用于轨迹里没有 dayYmd 的旧行。 */
  function dayLabelOf(sec) {
    var d = new Date(num(sec, 0) * 1000);
    if (!isFinite(d.getTime())) { return '—'; }
    return ymdOf(sec) + ' ' + pad2(d.getHours()) + ':' + pad2(d.getMinutes());
  }

  /* gradeLabel 是 FSRS 五档在读者语言里的名字。它只用于展示，
     判分与调度一律走服务端返回的整数档位。 */
  function gradeLabel(g) {
    switch (num(g, 0)) {
      case 1: return '不会';
      case 2: return '蒙对';
      case 3: return '部分会';
      case 4: return '会';
      case 5: return '简单';
      default: return '未评分';
    }
  }

  /* 初始折叠态：6 大题库默认全部收起，任何一支只要下面有已勾选节点，就沿路径逐级展开——
     否则读者打开对话框看不到自己上次选了什么。 */
  function initTreeOpen(trees, sel) {
    var open = { banks: {}, subjects: {} };
    /* 返回「这一支里有没有显式勾选」，顺手把有勾选的分支标成展开。 */
    function walk(node) {
      var id = treeNodeId(node);
      var hit = !!sel.subjects[id] || !!sel.chapters[id];
      var kidHit = false;
      arr(node.children).forEach(function (c) { if (walk(c)) { kidHit = true; } });
      if (kidHit) { open.subjects[id] = true; }
      return hit || kidHit;
    }
    trees.forEach(function (t) {
      var any = false;
      arr(t.nodes).forEach(function (n) { if (walk(n)) { any = true; } });
      open.banks[t.id] = any;
    });
    return open;
  }

  /* 非叶子节点记在 subjects，叶子记在 chapters：服务端只认这两个袋子，
     「有没有 children」是唯一判据。 */
  function selFlagBag(sel, node) {
    return arr(node.children).length ? sel.subjects : sel.chapters;
  }
  function selFlag(sel, node) {
    return !!selFlagBag(sel, node)[treeNodeId(node)];
  }
  function setSelFlag(sel, node, on) {
    var id = treeNodeId(node);
    var bag = selFlagBag(sel, node);
    if (on) { bag[id] = true; } else { delete bag[id]; }
  }
  /* 让一整支进入选中态：只留一个显式条目，后代全部清空。 */
  function markBranch(sel, node) {
    setSelFlag(sel, node, true);
    arr(node.children).forEach(function (c) { clearBranch(sel, c); });
  }
  function clearBranch(sel, node) {
    setSelFlag(sel, node, false);
    arr(node.children).forEach(function (c) { clearBranch(sel, c); });
  }
  /* 把一组兄弟里除 keep 以外的每一支都标上。 */
  function splitSiblings(sel, siblings, keep) {
    siblings.forEach(function (sib) {
      if (sib !== keep) { markBranch(sel, sib); }
    });
  }
  /* 后代里有没有显式勾选：半选态的唯一来源。 */
  function hasCheckedDescendant(sel, node) {
    var kids = arr(node.children);
    for (var i = 0; i < kids.length; i++) {
      if (selFlag(sel, kids[i]) || hasCheckedDescendant(sel, kids[i])) { return true; }
    }
    return false;
  }

  /* #3 跨库同名学科归一化：取「·」后半段、剥掉末尾分值括号、只做显式别名映射。
     口腔解剖学 <-> 口腔解剖生理学 视为同一科；口腔内科学 绝不并到别的科。 */
  var SUBJECT_ALIASES = {
    '口腔解剖学': '口腔解剖生理学',
    '口腔解剖生理学': '口腔解剖生理学'
  };
  function normSubjectName(title) {
    var t = String(title || '').replace(/\u3000/g, ' ').trim();
    var dot = t.lastIndexOf('·');
    if (dot >= 0) { t = t.slice(dot + 1).trim(); }
    t = t.replace(/\s*[（(]\s*\d+\s*分\s*[）)]\s*$/, '').trim();
    if (SUBJECT_ALIASES[t]) { t = SUBJECT_ALIASES[t]; }
    return t;
  }

  /* 任意层级的可折叠勾选器（计划编辑器与随机范围选择器共用）。
     顶层 6 大题库默认全部收起，点击三角 caret 展开/折叠；点击行/标题切换勾选。
     勾题库 = 仅放 scope.banks，非叶子节点 = 仅放 scope.subjects，叶子 = 仅放 scope.chapters，
     绝不越级夹带。取消某学科时扫描其余已选题库中的同名节点并提示联动剔除。 */
  function buildScopeTree(host, trees, sel, changed, openState) {
    var open = openState || initTreeOpen(trees, sel);
    clear(host);
    var ctx = { host: host, trees: trees, sel: sel, changed: changed, open: open, records: [] };

    function syncStates() {
      for (var i = 0; i < ctx.records.length; i++) {
        var rec = ctx.records[i];
        if (rec.isBank) {
          var bChecked = !!sel.banks[rec.bankId];
          rec.cb.checked = bChecked;
          var partial = false;
          if (!bChecked) {
            for (var r = 0; r < rec.roots.length; r++) {
              if (selFlag(sel, rec.roots[r]) || hasCheckedDescendant(sel, rec.roots[r])) { partial = true; break; }
            }
          }
          rec.cb.indeterminate = partial;
        } else {
          var inherited = !!sel.banks[rec.bankId];
          for (var p = 0; p < rec.path.length - 1; p++) {
            if (selFlag(sel, rec.path[p])) { inherited = true; break; }
          }
          var checked = selFlag(sel, rec.node) || inherited;
          rec.cb.checked = checked;
          rec.cb.indeterminate = !checked && hasCheckedDescendant(sel, rec.node);
        }
      }
    }
    function redraw() {
      syncStates();
      changed();
    }

    /* 勾选一个节点 = 「就要这一支」：先把祖先的整支勾选拆成兄弟，再把自己标上、清空后代。
       不拆祖先的话，祖先仍覆盖本支，勾选在界面上等于没点。 */
    function checkNode(bankId, path) {
      delete sel.banks[bankId];
      for (var i = 0; i < path.length - 1; i++) {
        if (!selFlag(sel, path[i])) { continue; }
        setSelFlag(sel, path[i], false);
        splitSiblings(sel, arr(path[i].children), path[i + 1]);
      }
      markBranch(sel, path[path.length - 1]);
    }

    /* 取消一个「由祖先带来的」勾选：找到真正被勾的那一层（整库或某个祖先），把它拆成
       「本分支以外的所有兄弟」，再沿路径逐层拆到本节点，最后不标它。直接删本节点的
       标记是不够的——祖先还在，下一帧又勾回来。 */
    function uncheckNode(bankId, roots, path) {
      var last = path.length - 1;
      var start = sel.banks[bankId] ? -1 : -2;
      if (start === -2) {
        for (var i = 0; i <= last; i++) {
          if (selFlag(sel, path[i])) { start = i; break; }
        }
      }
      if (start === -2) { return; }
      if (start < 0) { delete sel.banks[bankId]; } else { setSelFlag(sel, path[start], false); }
      for (var lv = start; lv < last; lv++) {
        splitSiblings(sel, lv < 0 ? roots : arr(path[lv].children), path[lv + 1]);
      }
      setSelFlag(sel, path[last], false);
    }

    /* 扫描其他已选题库里的同名学科节点。 */
    function findSameNameSelected(title, excludeBank) {
      var want = normSubjectName(title);
      var out = [];
      var seen = {};
      if (!want) { return out; }
      for (var ti = 0; ti < trees.length; ti++) {
        var t = trees[ti];
        if (!t || t.id === excludeBank) { continue; }
        var roots = arr(t.nodes);
        (function walkNodes(list, path) {
          for (var i = 0; i < list.length; i++) {
            var node = list[i] || {};
            var kids = arr(node.children);
            var p = path.concat([node]);
            if (kids.length && normSubjectName(String(pick(node, ['title', 'name'], ''))) === want) {
              var active = !!sel.banks[t.id] || selFlag(sel, node) || hasCheckedDescendant(sel, node);
              var key = t.id + ':' + treeNodeId(node);
              if (active && !seen[key]) {
                seen[key] = true;
                out.push({ bank: t.id, roots: roots, path: p, title: String(pick(node, ['title', 'name'], want)) });
              }
            }
            if (kids.length) { walkNodes(kids, p); }
          }
        })(roots, []);
      }
      return out;
    }

    function promptLinkUncheck(nodeTitle, matches, done) {
      var body = el('div');
      body.appendChild(el('p', 'qz-sub',
        '检测到其他已选题库也包含『' + nodeTitle + '』，是否一并排除？'));
      var foot = footRow();
      var keep = el('button', 'qz-btn', '保留');
      keep.type = 'button';
      var drop = el('button', 'qz-btn is-primary qz-link-uncheck-ok', '一并排除');
      drop.type = 'button';
      foot.appendChild(keep);
      foot.appendChild(drop);
      var d = dialog('跨库同名学科', body, foot);
      on(keep, 'click', function () { d.close(); });
      on(drop, 'click', function () {
        d.close();
        for (var i = 0; i < matches.length; i++) {
          uncheckNode(matches[i].bank, matches[i].roots, matches[i].path);
        }
        done();
        toast('已联动排除其他题库中的同名学科');
      });
    }

    function fillNodeBody(rec) {
      if (!rec || rec.filled || !rec.body) { return; }
      rec.filled = true;
      for (var i = 0; i < rec.kids.length; i++) {
        var c = rec.kids[i];
        appendNode(rec.body, rec.bankId, rec.roots, c, rec.path.concat([c]), rec.depth + 1);
      }
    }

    function fillBankBody(rec) {
      if (!rec || rec.filled || !rec.body) { return; }
      rec.filled = true;
      for (var i = 0; i < rec.roots.length; i++) {
        appendNode(rec.body, rec.bankId, rec.roots, rec.roots[i], [rec.roots[i]], 1);
      }
    }

    function appendNode(parent, bankId, roots, node, path, depth) {
      var id = treeNodeId(node);
      var title = String(pick(node, ['title', 'name'], '未命名'));
      var kids = arr(node.children);
      var row = el('div', 'qz-tree-row is-l' + Math.min(depth + 1, 4));
      var cb = el('input');
      cb.type = 'checkbox';
      cb.setAttribute('aria-label', '勾选 ' + title);
      var inherited = !!sel.banks[bankId];
      for (var i = 0; i < path.length - 1; i++) {
        if (selFlag(sel, path[i])) { inherited = true; break; }
      }
      cb.checked = selFlag(sel, node) || inherited;
      cb.indeterminate = !cb.checked && hasCheckedDescendant(sel, node);
      var cbWrap = el('span', 'qz-tree-cb');
      cbWrap.appendChild(cb);
      row.appendChild(cbWrap);

      var caret = null;
      var box = null;
      var subOpen = !!open.subjects[id];
      if (kids.length) {
        caret = caretBtn(subOpen, '展开下级');
        row.appendChild(caret);
        box = el('div', 'qz-tree-body');
        box.hidden = !subOpen;
      }

      row.appendChild(el('span', 'qz-tree-t', title));
      appendNodeTypes(row, node, 3, 'qz-tree-types');
      var tbTitle = breakdownTitle(pick(node, ['typeBreakdown'], []));
      row.title = tbTitle ? (title + ' · ' + tbTitle) : title;
      row.appendChild(el('span', 'qz-tree-n', num(pick(node, ['questionCount', 'count'], 0), 0) + ' 题'));
      parent.appendChild(row);
      if (box) { parent.appendChild(box); }

      var rec = {
        isBank: false, bankId: bankId, roots: roots, node: node, path: path,
        depth: depth, title: title, kids: kids, row: row, cb: cb,
        caret: caret, body: box, filled: false
      };
      row._qzRec = rec;
      ctx.records.push(rec);
      if (box && subOpen) { fillNodeBody(rec); }
    }

    function toggleNode(rec) {
      if (!rec || !rec.kids.length || !rec.body) { return; }
      var id = treeNodeId(rec.node);
      var next = !!rec.body.hidden;
      open.subjects[id] = next;
      rec.caret.setAttribute('aria-expanded', next ? 'true' : 'false');
      rec.body.hidden = !next;
      if (next) { fillNodeBody(rec); }
    }

    function toggleBank(rec) {
      if (!rec || !rec.body) { return; }
      var next = !!rec.body.hidden;
      open.banks[rec.bankId] = next;
      rec.caret.setAttribute('aria-expanded', next ? 'true' : 'false');
      rec.body.hidden = !next;
      if (next) { fillBankBody(rec); }
    }

    function applyCheck(rec) {
      checkNode(rec.bankId, rec.path);
      redraw();
    }

    function applyUncheck(rec) {
      uncheckNode(rec.bankId, rec.roots, rec.path);
      if (rec.kids.length) {
        var matches = findSameNameSelected(rec.title, rec.bankId);
        redraw();
        if (matches.length) { promptLinkUncheck(rec.title, matches, redraw); }
        return;
      }
      redraw();
    }

    function applyBankSelection(rec, wantOn) {
      if (wantOn) { sel.banks[rec.bankId] = true; } else { delete sel.banks[rec.bankId]; }
      /* 整库勾选覆盖下层，取消整库也连带清掉下层：两种情况下显式条目都只会让
         scope 变大且互相矛盾。 */
      rec.roots.forEach(function (n) { clearBranch(sel, n); });
      redraw();
    }

    ctx.handleClick = function (e) {
      var t = e && e.target ? e.target : null;
      if (!t) { return; }
      var caret = closestEl(t, '.qz-caret-btn');
      if (caret) {
        var rowC = caret.parentNode;
        var recC = rowC && rowC._qzRec;
        if (recC) {
          if (e && e.preventDefault) { e.preventDefault(); }
          if (e && e.stopPropagation) { e.stopPropagation(); }
          if (recC.isBank) { toggleBank(recC); } else { toggleNode(recC); }
        }
        return;
      }
      if (t.tagName && String(t.tagName).toLowerCase() === 'input') { return; }
      var row = closestEl(t, '.qz-tree-row');
      if (!row) { return; }
      var rec = row._qzRec;
      if (!rec) { return; }
      if (rec.isBank) {
        applyBankSelection(rec, !sel.banks[rec.bankId]);
      } else if (rec.cb.checked) {
        applyUncheck(rec);
      } else {
        applyCheck(rec);
      }
    };

    ctx.handleChange = function (e) {
      var t = e && e.target ? e.target : null;
      if (!t || !t.tagName || String(t.tagName).toLowerCase() !== 'input') { return; }
      var row = closestEl(t, '.qz-tree-row');
      var rec = row && row._qzRec;
      if (!rec) { return; }
      if (rec.isBank) {
        applyBankSelection(rec, !!rec.cb.checked);
      } else if (rec.cb.checked) {
        applyCheck(rec);
      } else {
        applyUncheck(rec);
      }
    };

    if (!host._qzTreeBound) {
      host._qzTreeBound = true;
      on(host, 'click', function (e) {
        var c = host._qzTreeCtx;
        if (c && c.handleClick) { c.handleClick(e); }
      });
      on(host, 'change', function (e) {
        var c = host._qzTreeCtx;
        if (c && c.handleChange) { c.handleChange(e); }
      });
    }
    host._qzTreeCtx = ctx;

    trees.forEach(function (t) {
      var roots = arr(t.nodes);
      var group = el('div', 'qz-tree-group');
      var bankOpen = !!open.banks[t.id];
      var bankRow = el('div', 'qz-tree-row is-bank');

      var bankCaret = caretBtn(bankOpen, '展开题库');
      bankRow.appendChild(bankCaret);

      var bankCb = el('input');
      bankCb.type = 'checkbox';
      bankCb.setAttribute('aria-label', '勾选整库 ' + bankLabel(t.id));
      bankCb.checked = !!sel.banks[t.id];
      var hasPartial = false;
      if (!sel.banks[t.id]) {
        roots.forEach(function (n) {
          if (selFlag(sel, n) || hasCheckedDescendant(sel, n)) { hasPartial = true; }
        });
      }
      bankCb.indeterminate = hasPartial;
      var bankCbWrap = el('span', 'qz-tree-cb');
      bankCbWrap.appendChild(bankCb);
      bankRow.appendChild(bankCbWrap);

      bankRow.appendChild(el('span', 'qz-tree-t', bankLabel(t.id)));
      var total = 0;
      roots.forEach(function (n) { total += num(pick(n, ['questionCount', 'count'], 0), 0); });
      bankRow.appendChild(el('span', 'qz-tree-n', total ? total + ' 题' : ''));
      group.appendChild(bankRow);

      var bankBody = el('div', 'qz-tree-body');
      bankBody.hidden = !bankOpen;
      group.appendChild(bankBody);

      var bankRec = {
        isBank: true, bankId: t.id, roots: roots, row: bankRow,
        cb: bankCb, caret: bankCaret, body: bankBody, filled: false
      };
      bankRow._qzRec = bankRec;
      ctx.records.push(bankRec);
      host.appendChild(group);
      if (bankOpen) { fillBankBody(bankRec); }
    });
  }

  function renderPlanTree(host, trees, sel, changed) {
    buildScopeTree(host, trees, sel, changed, initTreeOpen(trees, sel));
  }


  /* ── 8. 章节刷题 ──────────────────────────────────────────────────── */

  function bankMeta() {
    var banks = arr(S.boot && S.boot.banks);
    var out = [];
    if (banks.length) {
      for (var i = 0; i < banks.length; i++) {
        var b = banks[i] || {};
        out.push({
          id: String(pick(b, ['bankKey', 'id'], '')),
          name: String(pick(b, ['name', 'title'], '')),
          total: num(pick(b, ['questionCount', 'total'], 0), 0),
          done: num(pick(b, ['doneCount', 'done'], 0), 0),
          correct: num(pick(b, ['correctCount', 'correct'], 0), 0),
          wrong: num(pick(b, ['wrongCount', 'wrong'], 0), 0),
          isCustom: !!pick(b, ['isCustom'], false)
        });
      }
      return out;
    }
    /* 服务端没给 banks 时的兜底：顺序与显示名取自 BANK_FALLBACK，总量取自
       BANK_FALLBACK_TOTAL，缺的留 0。 */
    return BANK_FALLBACK.map(function (b) {
      return {
        id: b.id, name: b.name,
        total: num(BANK_FALLBACK_TOTAL[b.id], 0),
        done: 0, correct: 0, wrong: 0, isCustom: false
      };
    });
  }

  /* bankOptionLabel：下拉框里只有一行文字，没有位置放徽章，
     「· 自定义」后缀是自定义题库在模拟考场 / 搜题 / 错题本里唯一能被认出来的地方。 */
  function bankOptionLabel(b) {
    return b.name + (b.isCustom ? ' · 自定义' : '');
  }

  /* fillBankSelect 是四个下拉框（模考、搜题、错题本）共用的建项代码。 */
  function fillBankSelect(sel, allLabel) {
    if (allLabel) {
      var all = el('option');
      all.value = '';
      all.textContent = allLabel;
      sel.appendChild(all);
    }
    bankMeta().forEach(function (b) {
      var opt = el('option');
      opt.value = b.id;
      opt.textContent = bankOptionLabel(b);
      sel.appendChild(opt);
    });
    return sel;
  }

  /* 服务端把首库从 kaoyan 换成 final 之后，S.bank 的初值可能已经不在库里：那样章节页会
     对着一个空目录画「读取目录」，而且永远读不到东西。切库与首屏各调一次。 */
  function ensureBank() {
    var banks = bankMeta();
    for (var i = 0; i < banks.length; i++) {
      if (banks[i].id === S.bank) { return; }
    }
    if (banks.length) { S.bank = banks[0].id; }
  }

  function loadTree(bank, force) {
    var key = String(bank || '');
    if (!force && S.trees[key]) { return Promise.resolve(S.trees[key]); }
    if (treeInflight[key]) { return treeInflight[key]; }
    var p = apiGet(API + '/tree?bank=' + encodeURIComponent(key)).then(function (r) {
      var nodes = arr(r && r.nodes);
      S.trees[key] = nodes;
      if (treeInflight[key] === p) { delete treeInflight[key]; }
      return nodes;
    }, function (err) {
      if (treeInflight[key] === p) { delete treeInflight[key]; }
      throw err;
    });
    treeInflight[key] = p;
    return p;
  }

  function paintChapter(host) {
    ensureBank();
    host.appendChild(subTop('章节刷题'));
    var head = el('p', 'qz-sub');
    head.textContent = '按学科与章节推进，或者按院校与年份做整卷。每个章节都记着上次停在第几题。';
    host.appendChild(head);

    /* 这一页只管「选一个库开始刷」：自定义题库的导入、改名与删除都在题库管理页，
       所以它顶部不再挂额度卡。 */
    var banks = bankMeta();
    var grid = el('div', 'qz-banks');
    banks.forEach(function (b) {
      var card = el('button', 'qz-bank' + (S.bank === b.id ? ' is-on' : ''));
      card.type = 'button';
      var title = el('span', 'qz-bank-t');
      title.appendChild(document.createTextNode(b.name));
      /* 自定义题库必须一眼能认出来：它会被删掉、会占额度，而官方库不会。 */
      if (b.isCustom) { title.appendChild(el('span', 'qz-badge qz-bank-custom', '自定义')); }
      card.appendChild(title);
      card.appendChild(el('span', 'qz-bank-n',
        b.done + ' / ' + b.total + ' 题' + (b.done ? ' · 正确率 ' + accFromCount(b.correct, b.done) : '')));
      var bar = el('div', 'qz-bar is-thin');
      var fill = el('i');
      fill.style.width = pct(b.done, b.total) + '%';
      bar.appendChild(fill);
      card.appendChild(bar);
      on(card, 'click', function () {
        if (S.bank === b.id) { return; }
        S.bank = b.id;
        paintView();
      });
      grid.appendChild(card);
    });
    host.appendChild(grid);

    var filterRow = el('div', 'qz-filterbar');
    var input = el('input', 'qz-input');
    input.type = 'search';
    input.placeholder = '过滤学科 / 院校 / 章节名';
    input.value = S.filter;
    on(input, 'input', debounce(function () {
      S.filter = input.value.trim();
      renderAccordion();
    }, 180));
    filterRow.appendChild(input);
    var cur = banks.filter(function (b) { return b.id === S.bank; })[0] || {};
    filterRow.appendChild(el('span', 'qz-dim', '共 ' + num(cur.total, 0) + ' 题'));
    host.appendChild(filterRow);

    /* 章节页刷题前筛选：题型大类 + 当前库真实出现的细分题型。
       选中后点任意章节 / 学科进入 openNode 时自动带上 q_modes / type_strs。 */
    if (!S.chapterFilter || S.chapterFilter.bank !== S.bank) {
      S.chapterFilter = { bank: S.bank, qModes: {}, typeStrs: {} };
      S.chapterFacetTypes = [];
    }
    var chFilterBank = S.bank;
    var chFilterBox = el('div', 'qz-ch-filter');
    var chFilterHead = el('div', 'qz-ch-filter-h');
    chFilterHead.appendChild(el('span', 'qz-label', '刷题前筛选（可选，进入章节时生效）'));
    var chFilterStatus = el('span', 'qz-dim qz-ch-filter-status');
    chFilterHead.appendChild(chFilterStatus);
    var chClearBtn = el('button', 'qz-btn is-sm is-soft qz-ch-filter-clear', '清空筛选');
    chClearBtn.type = 'button';
    chFilterHead.appendChild(chClearBtn);
    chFilterBox.appendChild(chFilterHead);
    var chModeWrap = el('div', 'qz-scroll-x qz-wrap-x');
    chFilterBox.appendChild(chModeWrap);
    var chTypeWrap = el('div', 'qz-scroll-x qz-wrap-x');
    chFilterBox.appendChild(chTypeWrap);
    host.appendChild(chFilterBox);

    function chapterModeMap() {
      var any = false;
      for (var mk in S.chapterFilter.qModes) {
        if (Object.prototype.hasOwnProperty.call(S.chapterFilter.qModes, mk) && S.chapterFilter.qModes[mk]) { any = true; break; }
      }
      return any ? S.chapterFilter.qModes : null;
    }

    function syncChapterFilterStatus() {
      var cf = S.chapterFilter;
      var mCount = 0, tCount = 0;
      for (var mk in cf.qModes) { if (Object.prototype.hasOwnProperty.call(cf.qModes, mk) && cf.qModes[mk]) { mCount++; } }
      for (var tk in cf.typeStrs) { if (Object.prototype.hasOwnProperty.call(cf.typeStrs, tk) && cf.typeStrs[tk]) { tCount++; } }
      chFilterStatus.textContent = (mCount || tCount)
        ? ('已选 ' + (mCount ? mCount + ' 类大题' : '') + (mCount && tCount ? ' · ' : '') + (tCount ? tCount + ' 个细分题型' : ''))
        : '未设置筛选';
      chClearBtn.hidden = !(mCount || tCount);
    }

    function renderChapterModePills() {
      clear(chModeWrap);
      QMODE_CHOICES.forEach(function (m) {
        var onNow = !!S.chapterFilter.qModes[m.id];
        var b = el('button', 'qz-pill qz-type-pill' + (onNow ? ' is-on' : ''), m.label);
        b.type = 'button';
        b.setAttribute('data-qmode', String(m.id));
        on(b, 'click', function () {
          S.chapterFilter.qModes[m.id] = !S.chapterFilter.qModes[m.id];
          b.className = 'qz-pill qz-type-pill' + (S.chapterFilter.qModes[m.id] ? ' is-on' : '');
          renderChapterTypePills();
          syncChapterFilterStatus();
        });
        chModeWrap.appendChild(b);
      });
    }

    function renderChapterTypePills() {
      renderBreakdownPills(chTypeWrap, arr(S.chapterFacetTypes), S.chapterFilter.typeStrs, chapterModeMap(), function () {
        renderChapterTypePills();
        syncChapterFilterStatus();
      }, '目录加载后显示本库可选题型');
    }

    on(chClearBtn, 'click', function () {
      S.chapterFilter.qModes = {};
      S.chapterFilter.typeStrs = {};
      renderChapterModePills();
      renderChapterTypePills();
      syncChapterFilterStatus();
    });

    renderChapterModePills();
    renderChapterTypePills();
    syncChapterFilterStatus();

    /* 分面接口拿本库真实题型；失败或为空时退回目录树 node.typeBreakdown 汇总。 */
    fetchFacets('chapter', S.bank, '', '').then(function (f) {
      if (S.bank !== chFilterBank || !chFilterBox.parentNode) { return; }
      if (arr(f.types).length) {
        S.chapterFacetTypes = f.types;
        renderChapterTypePills();
      }
    }).catch(function () {});

    var accHost = el('div', 'qz-card qz-card-tight');
    accHost.id = 'qz-acc';
    host.appendChild(accHost);

    function toggleAcc(rec) {
      if (!rec || !rec.kids.length) { if (rec) { openNode(rec.node, S.bank); } return; }
      var next = !!rec.box.hidden;
      S.open[rec.nid] = next;
      rec.box.hidden = !next;
      rec.h.setAttribute('aria-expanded', next ? 'true' : 'false');
      if (next) { rec.fill(); }
    }
    function toggleGroup(rec) {
      if (!rec) { return; }
      var next = !!rec.box.hidden;
      S.open[rec.nid] = next;
      rec.box.hidden = !next;
      rec.h.setAttribute('aria-expanded', next ? 'true' : 'false');
      if (next) { rec.fill(); }
    }

    on(accHost, 'click', function (e) {
      var t = e && e.target ? e.target : null;
      if (!t) { return; }
      var act = closestEl(t, '.qz-node-act');
      if (act && act._qzOpenNode) {
        if (e && e.preventDefault) { e.preventDefault(); }
        openNode(act._qzOpenNode.node, S.bank, act._qzOpenNode.parent);
        return;
      }
      var nodeH = closestEl(t, '.qz-node-h');
      if (nodeH) {
        var grp = nodeH.parentNode;
        var grec = grp && grp._qzGroup;
        if (grec) { toggleGroup(grec); }
        return;
      }
      var accH = closestEl(t, '.qz-acc-h');
      if (accH) {
        var wrap = accH.parentNode;
        var arec = wrap && wrap._qzAcc;
        if (arec) { toggleAcc(arec); }
        return;
      }
      var nodeEl = closestEl(t, '.qz-node');
      if (nodeEl && !nodeEl.classList.contains('is-group') && nodeEl._qzOpenNode) {
        openNode(nodeEl._qzOpenNode.node, S.bank, nodeEl._qzOpenNode.parent);
      }
    });

    function renderAccordion() {
      clear(accHost);
      var nodes = S.trees[S.bank];
      if (!nodes) {
        loading(accHost, '读取目录');
        loadTree(S.bank).then(function () { renderAccordion(); }).catch(function (err) {
          clear(accHost);
          accHost.appendChild(emptyBox('目录没能加载', err.message || '稍后重试'));
        });
        return;
      }
      if (!arr(S.chapterFacetTypes).length) {
        var treeTypes = collectTreeTypes(nodes);
        if (treeTypes.length) {
          S.chapterFacetTypes = treeTypes;
          renderChapterTypePills();
        }
      }
      var kw = S.filter.toLowerCase();
      var shown = 0;
      nodes.forEach(function (n) {
        if (!nodeHit(n, kw)) { return; }
        shown++;
        accHost.appendChild(accRow(n, kw));
      });
      if (!shown) {
        accHost.appendChild(emptyBox('没有匹配的章节', '换一个关键词，或者清空过滤框。'));
      }
    }

    /* 过滤命中要递归到最下一层：3 层库的章节名在孙节点上，只看第一层会让
       「按章节名过滤」永远返回空。 */
    function nodeHit(node, kw) {
      if (!kw) { return true; }
      if (String(pick(node, ['title', 'name'], '')).toLowerCase().indexOf(kw) >= 0) { return true; }
      var kids = arr(node.children);
      for (var i = 0; i < kids.length; i++) { if (nodeHit(kids[i], kw)) { return true; } }
      return false;
    }

    function nodeBar(node) {
      var total = num(pick(node, ['questionCount', 'count'], 0), 0);
      var done = num(pick(node, ['doneCount', 'done'], 0), 0);
      var bar = el('div', 'qz-bar is-thin');
      var fill = el('i');
      fill.style.width = pct(done, total) + '%';
      bar.appendChild(fill);
      return bar;
    }

    /* withBadge 区分两处既有排版：一级行用 .qz-badge 药丸，二级行只用裸文字。
       2 层库的渲染效果因此一字不变。 */
    function nodeMeta(node, withBadge) {
      var total = num(pick(node, ['questionCount', 'count'], 0), 0);
      var done = num(pick(node, ['doneCount', 'done'], 0), 0);
      var correct = num(pick(node, ['correctCount', 'correct'], 0), 0);
      var wrong = num(pick(node, ['wrongCount', 'wrong'], 0), 0);
      var meta = el('span', 'qz-node-m');
      meta.appendChild(document.createTextNode(done + '/' + total));
      if (done) {
        meta.appendChild(withBadge
          ? el('span', 'qz-badge is-ok', '正确率 ' + accFromCount(correct, done))
          : el('span', null, '正确率 ' + accFromCount(correct, done)));
      }
      if (wrong) { meta.appendChild(el('span', 'qz-badge is-bad', '错 ' + wrong)); }
      return meta;
    }

    function accRow(node, kw) {
      var nid = treeNodeId(node);
      var kids = arr(node.children).filter(function (c) { return nodeHit(c, kw); });
      var open = !!kw || !!S.open[nid];

      var wrap = el('div', 'qz-acc');
      var h = el('button', 'qz-acc-h');
      h.type = 'button';
      h.setAttribute('aria-expanded', open && kids.length ? 'true' : 'false');
      h.appendChild(iconSpan('caret', 'qz-caret'));
      h.appendChild(el('span', 'qz-node-t', String(pick(node, ['title', 'name'], '未命名'))));
      appendNodeTypes(h, node, 2, 'qz-node-types');
      h.appendChild(nodeMeta(node, true));
      h.appendChild(nodeBar(node));
      wrap.appendChild(h);

      var box = el('div', 'qz-acc-b');
      box.hidden = !open || !kids.length;
      var filled = false;
      function fill() {
        if (filled) { return; }
        filled = true;
        kids.forEach(function (c) { box.appendChild(nodeRow(c, node, kw)); });
      }
      if (open && kids.length) { fill(); }
      wrap.appendChild(box);
      wrap._qzAcc = { node: node, nid: nid, kids: kids, h: h, box: box, fill: fill };
      return wrap;
    }

    /* 目录的第二层。没有 children 就是 2 层库的章节/年份，保持原来的叶子行；
       有 children 就是 3 层库的学科/年份：点行折叠第三层，右侧「整科开刷」直接进整科。 */
    function nodeRow(node, parent, kw) {
      var all = arr(node.children);
      if (!all.length) { return leafRow(node, parent); }
      var kids = all.filter(function (c) { return nodeHit(c, kw); });
      var nid = treeNodeId(node);
      var open = !!kw || !!S.open[nid];

      var group = el('div', 'qz-acc-sub');
      var row = el('div', 'qz-node is-group');
      var h = el('button', 'qz-node-h');
      h.type = 'button';
      h.setAttribute('aria-expanded', open ? 'true' : 'false');
      h.appendChild(iconSpan('caret', 'qz-caret'));
      h.appendChild(el('span', 'qz-node-t', String(pick(node, ['title', 'name'], '未命名'))));
      appendNodeTypes(h, node, 2, 'qz-node-types');
      h.appendChild(nodeBar(node));
      h.appendChild(nodeMeta(node, false));
      row.appendChild(h);

      /* 整科开刷：阻止冒泡，否则点它会先被行自己的折叠处理吃掉。 */
      var act = el('button', 'qz-node-act', '整科开刷');
      act.type = 'button';
      act.setAttribute('aria-label', '整科开刷 ' + String(pick(node, ['title', 'name'], '未命名')));
      act._qzOpenNode = { node: node, parent: parent };
      row.appendChild(act);
      group.appendChild(row);

      var box = el('div', 'qz-acc-b');
      box.hidden = !open;
      var filled = false;
      function fill() {
        if (filled) { return; }
        filled = true;
        kids.forEach(function (c) { box.appendChild(leafRow(c, node)); });
      }
      if (open) { fill(); }
      group.appendChild(box);
      row._qzGroup = { node: node, parent: parent, nid: nid, kids: kids, h: h, box: box, fill: fill };
      return group;
    }

    function leafRow(node, parent) {
      var row = el('button', 'qz-node');
      row.type = 'button';
      row.appendChild(el('span', 'qz-node-t', String(pick(node, ['title', 'name'], '未命名'))));
      appendNodeTypes(row, node, 2, 'qz-node-types');
      row.appendChild(nodeBar(node));
      row.appendChild(nodeMeta(node, false));
      row._qzOpenNode = { node: node, parent: parent };
      return row;
    }

    renderAccordion();
  }

  /* 打开一个目录节点。有下级 = 这是一整科（或一整类），只发 subject_id；叶子才发
     chapter_id，并带上父级 subject_id——服务端只有拿到父级才知道这是哪个院校的哪一年，
     否则「2015 年」会在 41 所学校之间撞车。 */
  function openNode(node, bank, parent) {
    var id = String(pick(node, ['nodeId', 'nodeID', 'id'], ''));
    var params = { mode: 'chapter', bank: bank, limit: 50, offset: 0 };
    if (arr(node.children).length) {
      /* 整科：有 children 的节点本身就是整科范围，再带 chapter_id 会把它缩成某一章。 */
      params.subject_id = id;
    } else {
      var level = num(pick(node, ['level'], parent ? 2 : 1), parent ? 2 : 1);
      if (level >= 2) {
        params.chapter_id = id;
        var pid = String(pick(node, ['parentId', 'parentID'],
          parent ? pick(parent, ['nodeId', 'nodeID', 'id'], '') : ''));
        if (pid) { params.subject_id = pid; }
      } else {
        params.subject_id = id;
      }
    }
    /* 章节页顶部已选的题型筛选在进入任意章节 / 学科时生效。 */
    var cf = (S.chapterFilter && S.chapterFilter.bank === bank) ? S.chapterFilter : null;
    if (cf) {
      var qm = [];
      for (var mk in cf.qModes) { if (Object.prototype.hasOwnProperty.call(cf.qModes, mk) && cf.qModes[mk]) { qm.push(String(mk)); } }
      if (qm.length) { params.q_modes = qm.join(','); }
      var ts = [];
      for (var tk in cf.typeStrs) { if (Object.prototype.hasOwnProperty.call(cf.typeStrs, tk) && cf.typeStrs[tk]) { ts.push(tk); } }
      if (ts.length) { params.type_strs = ts.join(','); }
    }
    var facetTypes = normBreakdown(pick(node, ['typeBreakdown'], []));
    if (!facetTypes.length && parent) { facetTypes = normBreakdown(pick(parent, ['typeBreakdown'], [])); }
    if (!facetTypes.length && cf && arr(S.chapterFacetTypes).length) {
      facetTypes = arr(S.chapterFacetTypes).map(function (t) {
        return { qMode: num(t.qMode, 0), typeStr: t.typeStr || t.id || '', count: num(t.count, 0) };
      });
    }
    var wb = openSession({
      title: String(pick(node, ['title', 'name'], '章节')),
      mode: 'chapter',
      bank: bank,
      params: params,
      scopeKey: 'chapter:' + bank + ':' + id,
      chapterNode: node,
      parentNode: parent || null,
      facetTypes: facetTypes
    });
    if (wb) {
      fetchFacets('chapter', bank, params.subject_id || '', params.chapter_id || '').then(function (f) {
        if (S.wb !== wb) { return; }
        if (arr(f.types).length) { wb.facetTypes = f.types; }
      }).catch(function () {});
    }
  }


  /* ── 8.1 题库管理：额度、导入工作台、改名与删除 ─────────────────────
     自定义题库是读者自己灌进来的题，所以它有三件事必须自己说清楚：
     占了多少额度、导入前能预览成什么样、删掉能释放多少。这三件事连同改名
     全部集中在第 7 个页签「题库管理」，章节刷题只管选库开刷。 */

  var CUSTOM_CHUNK_CHOICES = [
    [0, '按文件原章节（无则整库一章）'],
    [50, '按每 50 题自动分章'],
    [100, '按每 100 题自动分章']
  ];

  function isGuestCustomMode() {
    if (window.__qzGuest && typeof window.__qzGuest.isGuestMode === 'function') {
      return !!window.__qzGuest.isGuestMode();
    }
    if (S.boot && S.boot.isGuest) { return true; }
    return !!window.__qzGuestFetch;
  }

  function customQuota() {
    var q = (S.boot && S.boot.customBankQuota) || {};
    var defLimit = isGuestCustomMode() ? 1000 : 50000;
    var limit = num(pick(q, ['limit'], defLimit), defLimit);
    var used = num(pick(q, ['used'], 0), 0);
    var rest = pick(q, ['remaining'], undefined);
    return {
      used: used,
      limit: limit,
      remaining: rest === undefined ? Math.max(0, limit - used) : num(rest, 0)
    };
  }

  /* customBanks 返回读者自己的库，字段与 bankMeta 一致：两条清单共用同一套字段，
     行渲染就不必为「服务端裸对象」与「归一化对象」各写一份。 */
  function customBanks() {
    return bankMeta().filter(function (b) { return b.isCustom; });
  }

  function customBankName(b) {
    return String(pick(b, ['name', 'title'], '自定义题库'));
  }

  function customBankKey(b) {
    return String(pick(b, ['bankKey', 'id'], ''));
  }

  function customBankCount(b) {
    return num(pick(b, ['questionCount', 'total'], 0), 0);
  }

  /* customQuotaCard 是「题库管理」顶部那条额度卡：额度进度 + 唯一的导入出口。
     章节刷题不再挂它——那一页只负责选库开刷，所以它保持干净。 */
  function customQuotaCard() {
    var quota = customQuota();
    var near = quota.limit > 0 && quota.used >= quota.limit * 0.9;
    var over = quota.limit > 0 && quota.used > quota.limit;
    var card = el('div', 'qz-card qz-card-tight qz-custom');
    card.id = 'qz-custom-bank';

    var row = el('div', 'qz-custom-h');
    row.appendChild(el('span', 'qz-custom-t', '我的自定义题库'));
    row.appendChild(el('span', 'qz-badge qz-custom-quota' + (over ? ' is-bad' : (near ? ' is-warn' : '')),
      '已导入 ' + fmtNum(quota.used) + ' / ' + fmtNum(quota.limit) + ' 题'));
    card.appendChild(row);

    var guestMode = isGuestCustomMode();
    var sub = el('p', 'qz-sub');
    if (over) {
      sub.textContent = guestMode
        ? '超出 ' + fmtNum(quota.limit) + ' 题游客本地额度，请删减旧库或前往正式版。'
        : '超出 ' + fmtNum(quota.limit) + ' 题自定义额度，超出联系站长扩容，或删减旧库。';
    } else {
      sub.textContent = guestMode
        ? '剩余额度 ' + fmtNum(quota.remaining) + ' 题 · 本地累计上限 ' + fmtNum(quota.limit) + ' 题，仅支持 JSON / CSV / TXT 或粘贴文本导入（不上服务器）'
        : '剩余额度 ' + fmtNum(quota.remaining) + ' 题 · 支持 Excel / CSV / JSON / 文本 / 提取码导入';
    }
    card.appendChild(sub);

    var acts = el('div', 'qz-custom-acts');
    var imp = el('button', 'qz-btn is-sm is-primary qz-custom-import', '导入自定义题库');
    imp.type = 'button';
    on(imp, 'click', function () { openCustomImportDialog(); });
    acts.appendChild(imp);
    card.appendChild(acts);
    return card;
  }

  /* bankProgress 是题库行底部那条细进度条：自定义行与官方行共用一份。 */
  function bankProgress(b) {
    var bar = el('div', 'qz-bar is-thin');
    var fill = el('i');
    fill.style.width = pct(b.done, b.total) + '%';
    bar.appendChild(fill);
    return bar;
  }

  /* bankStatLine 是「多少题 · 作答多少 · 正确率多少」这一行，两个清单共用。 */
  function bankStatLine(b) {
    var line = fmtNum(b.total) + ' 题 · 已作答 ' + fmtNum(b.done);
    if (b.done) { line += ' · 正确率 ' + accFromCount(b.correct, b.done); }
    return line;
  }

  /* paintBanks 是第 7 个页签：上半是读者自己的库（可改名、可删），
     下半是官方库（只读）。两条清单的行长得一样，区别只在右侧那一列。 */
  function paintBanks(host) {
    var guestMode = isGuestCustomMode();
    host.appendChild(subTop('题库管理'));
    host.appendChild(el('p', 'qz-sub', guestMode
      ? '游客本地自定义题库仅保存在当前浏览器（累计上限 ' + fmtNum(customQuota().limit) + ' 题），支持 JSON / CSV / TXT 或粘贴文本导入；官方内置题库只读。'
      : '自定义题库可以导入、重命名与删除；官方内置题库只读，在章节刷题里按章节开刷。'));
    host.appendChild(customQuotaCard());

    host.appendChild(el('h3', 'qz-banks-h', '我的自定义题库'));
    var mine = customBanks();
    if (!mine.length) {
      host.appendChild(emptyBox('还没有自定义题库', guestMode
        ? '支持 .json / .csv / .txt 文件或粘贴文本在浏览器本地导入（不上服务器，上限 ' + fmtNum(customQuota().limit) + ' 题）。'
        : '支持 Excel / CSV / JSON / 文本 / 提取码导入，导入后可在章节刷题里按章节开刷。'));
    } else {
      var list = el('div', 'qz-bankrows');
      list.id = 'qz-custom-list';
      mine.forEach(function (b) { list.appendChild(customBankRow(b)); });
      host.appendChild(list);
    }

    host.appendChild(el('h3', 'qz-banks-h', '官方题库'));
    var off = el('div', 'qz-bankrows');
    off.id = 'qz-official-list';
    bankMeta().forEach(function (b) {
      if (!b.isCustom) { off.appendChild(officialBankRow(b)); }
    });
    host.appendChild(off);
  }

  /* customBankRow 是「我的自定义题库」里的一行：左边名字、徽章、题数与进度，
     右边两个动作。两个动作都只作用于这一行，所以不需要先选中这个库。 */
  function customBankRow(b) {
    var row = el('div', 'qz-bankrow');
    row.setAttribute('data-bank-key', customBankKey(b));

    var main = el('div', 'qz-bankrow-main');
    var title = el('div', 'qz-bankrow-t');
    title.appendChild(document.createTextNode(customBankName(b)));
    title.appendChild(el('span', 'qz-badge qz-bank-custom', '自定义'));
    main.appendChild(title);
    main.appendChild(el('div', 'qz-bankrow-n', bankStatLine(b)));
    main.appendChild(bankProgress(b));
    row.appendChild(main);

    var acts = el('div', 'qz-bankrow-acts');
    var ren = el('button', 'qz-btn is-sm is-soft qz-custom-rename-one', '重命名');
    ren.type = 'button';
    on(ren, 'click', function () { openCustomRenameDialog(b); });
    acts.appendChild(ren);

    var del = el('button', 'qz-btn is-sm is-danger qz-custom-del-one', '删除自定义题库');
    del.type = 'button';
    on(del, 'click', function () { confirmDeleteCustomBank(b); });
    acts.appendChild(del);
    row.appendChild(acts);
    return row;
  }

  /* officialBankRow 是官方库的只读行：没有重命名，也没有删除，只有一个只读徽章。 */
  function officialBankRow(b) {
    var row = el('div', 'qz-bankrow');
    row.setAttribute('data-bank-key', b.id);

    var main = el('div', 'qz-bankrow-main');
    main.appendChild(el('div', 'qz-bankrow-t', b.name));
    main.appendChild(el('div', 'qz-bankrow-n', bankStatLine(b)));
    main.appendChild(bankProgress(b));
    row.appendChild(main);

    var ro = el('span', 'qz-bankrow-ro');
    ro.appendChild(iconSpan('lock', 'qz-bankrow-lock'));
    ro.appendChild(document.createTextNode('官方内置 · 不可修改'));
    row.appendChild(ro);
    return row;
  }

  /* openCustomRenameDialog 只改名字：题目、额度与做题记录都不动，
     所以它是一次 PATCH，而不是删了重导。 */
  function openCustomRenameDialog(b) {
    var key = customBankKey(b);
    if (!key) { return; }
    var oldName = customBankName(b);
    var body = el('div');
    var field = el('div', 'qz-field');
    field.appendChild(el('span', 'qz-label', '题库名称'));
    var input = el('input', 'qz-input qz-custom-rename-in');
    input.id = 'qz-custom-rename';
    input.type = 'text';
    input.maxLength = 80;
    input.value = oldName;
    field.appendChild(input);
    field.appendChild(el('p', 'qz-sub', '最多 80 字。改名不影响已导入的题目与做题记录。'));
    body.appendChild(field);

    var foot = footRow();
    var cancel = el('button', 'qz-btn', '取消');
    var ok = el('button', 'qz-btn is-primary qz-custom-rename-ok', '保存名称');
    cancel.type = 'button';
    ok.type = 'button';
    foot.appendChild(cancel);
    foot.appendChild(ok);
    var d = dialog('重命名自定义题库', body, foot);
    on(cancel, 'click', function () { d.close(); });

    function submit() {
      var name = String(input.value || '').trim();
      if (!name) { toast('题库名称不能为空', true); return; }
      if (name.length > 80) { toast('题库名称最多 80 字', true); return; }
      if (name === oldName) { d.close(); return; }
      ok.disabled = true;
      apiPatch(API + '/custom-banks/' + encodeURIComponent(key), { name: name }).then(function () {
        d.close();
        return refreshBoot().then(function () {
          S.tab = 'banks';
          paintView();
          toast('已重命名为《' + name + '》');
        });
      }).catch(function (err) {
        ok.disabled = false;
        toast('重命名失败：' + (err.message || '网络异常'), true);
      });
    }
    on(ok, 'click', submit);
    /* 回车即提交：改名只有一行输入，读者没有理由还要去找按钮。 */
    on(input, 'keydown', function (e) {
      if (e && e.key === 'Enter') {
        if (e.preventDefault) { e.preventDefault(); }
        submit();
      }
    });
  }

  /* confirmDeleteCustomBank 是删库前的二次确认：删库会把做题与记忆记录一起清掉，
     一句「确认删除」不够，所以弹窗里把库名与释放的额度都写出来。 */
  function confirmDeleteCustomBank(b) {
    var key = customBankKey(b);
    if (!key) { return; }
    var body = el('div');
    body.appendChild(el('p', 'qz-sub',
      '删除《' + customBankName(b) + '》并释放 ' + fmtNum(customBankCount(b)) +
      ' 题额度？该库下的做题与记忆记录也会一并清理。'));
    var foot = footRow();
    var cancel = el('button', 'qz-btn', '取消');
    var ok = el('button', 'qz-btn is-danger qz-custom-del-ok', '确认删除');
    cancel.type = 'button';
    ok.type = 'button';
    foot.appendChild(cancel);
    foot.appendChild(ok);
    var d = dialog('删除《' + customBankName(b) + '》', body, foot);
    on(cancel, 'click', function () { d.close(); });
    on(ok, 'click', function () {
      ok.disabled = true;
      apiDel(API + '/custom-banks/' + encodeURIComponent(key)).then(function (r) {
        d.close();
        delete S.trees[key];
        if (S.bank === key) { S.bank = ''; }
        return refreshBoot().then(function () {
          if (S.tab === 'banks' || S.tab === 'chapter') { paintView(); }
          toast('已删除《' + customBankName(b) + '》，释放 ' + fmtNum(num(r && r.freedCount, 0)) + ' 题额度');
        });
      }).catch(function (err) {
        ok.disabled = false;
        toast('删除失败：' + (err.message || '网络异常'), true);
      });
    });
  }

  /* apiCustomPreview 用 FormData 送文件：.xlsx / .q / .df 是二进制，GBK 的 CSV
     也只能原样上传由后端判编码。文本与佛脚码走 JSON。 */
  function apiCustomPreview(p) {
    if (window.__qzGuest && typeof window.__qzGuest.previewCustomBank === 'function') {
      return Promise.resolve().then(function () {
        return window.__qzGuest.previewCustomBank({
          mode: p.source === 'fojiao' ? 'fojiao' : (p.file ? 'file' : 'text'),
          source: p.source || '',
          sourceKind: p.source || '',
          file: p.file || null,
          filename: p.filename || '',
          rawText: p.rawText || '',
          fojiaoCode: p.fojiaoCode || '',
          name: p.name || '',
          subject: p.subject || '',
          chapter: p.chapter || '',
          chunkSize: p.chunkSize,
          stripLeadNumber: !!p.stripLeadNumber
        });
      });
    }
    if (window.__qzGuestBlocked && window.__qzGuestBlocked('custom-bank')) { return Promise.reject(new Error('游客不可用高级功能')); }
    var opt = { method: 'POST', credentials: 'same-origin' };
    if (p.file && typeof FormData !== 'undefined') {
      var fd = new FormData();
      fd.append('source', 'file');
      fd.append('file', p.file, p.filename || 'bank');
      fd.append('name', p.name || '');
      fd.append('chunkSize', String(p.chunkSize));
      fd.append('stripLeadNumber', p.stripLeadNumber ? 'true' : 'false');
      opt.body = fd;
    } else {
      opt.headers = { 'Content-Type': 'application/json' };
      opt.body = JSON.stringify({
        source: p.source, filename: p.filename || '', name: p.name || '',
        rawText: p.rawText || '', fojiaoCode: p.fojiaoCode || '',
        chunkSize: p.chunkSize, stripLeadNumber: p.stripLeadNumber
      });
    }
    return fetch(API + '/custom-banks/preview', opt).then(function (res) {
      var ct = (res.headers && res.headers.get && res.headers.get('content-type')) || '';
      if (ct.indexOf('application/json') >= 0 && res.json) {
        return res.json().then(function (data) {
          if (!res.ok) {
            throw new Error((data && (data.error || data.message)) || ('HTTP ' + res.status));
          }
          return data;
        });
      }
      if (!res.ok) { throw new Error('HTTP ' + res.status); }
      return {};
    });
  }

  /* sampleCard 用与真题卡一致的排版渲染一道样本题：读者在入库前就能看到
     每种题型真正长什么样，而不是只看到一个数字。 */
  function sampleCard(s) {
    var q = s || {};
    var card = el('div', 'qz-card qz-card-tight qz-sample');
    var head = el('div', 'qz-sample-h');
    head.appendChild(el('span', 'qz-badge', String(pick(q, ['typeStr'], '题'))));
    var sub = String(pick(q, ['subjectName'], ''));
    var chap = String(pick(q, ['chapterName'], ''));
    if (sub) { head.appendChild(el('span', 'qz-dim', sub)); }
    if (chap && chap !== sub) { head.appendChild(el('span', 'qz-dim', chap)); }
    card.appendChild(head);

    var stem = el('div', 'qz-sample-stem');
    stem.innerHTML = rich(String(pick(q, ['stem'], '')));
    card.appendChild(stem);

    var mode = num(pick(q, ['qMode'], 1), 1);
    var opts = arr(pick(q, ['options'], []));
    if (opts.length) {
      var list = el('div', 'qz-sample-opts');
      opts.forEach(function (o, i) {
        var row = el('div', 'qz-sample-opt');
        row.appendChild(el('span', 'qz-sample-k', String((o && o.key) || String.fromCharCode(65 + i))));
        var t = el('span', 'qz-sample-t');
        t.innerHTML = rich(String((o && o.text) || ''));
        row.appendChild(t);
        list.appendChild(row);
      });
      card.appendChild(list);
    } else if (mode === 4) {
      card.appendChild(el('p', 'qz-dim', '主观题 · 作答后自评'));
    }

    var ans = String(pick(q, ['answer'], ''));
    var fold = el('div', 'qz-sample-fold');
    var tog = el('button', 'qz-sample-fold-h', '查看预设答案与解析');
    tog.type = 'button';
    tog.setAttribute('aria-expanded', 'false');
    var inner = el('div', 'qz-sample-fold-b');
    inner.hidden = true;
    inner.appendChild(el('p', 'qz-ansline', mode === 4 ? ('参考答案：' + ans) : ('答案：' + (letters(ans) || '—'))));
    var exp = String(pick(q, ['explanation'], ''));
    if (exp) {
      var eb = el('div');
      eb.innerHTML = rich(exp);
      inner.appendChild(eb);
    }
    on(tog, 'click', function () {
      inner.hidden = !inner.hidden;
      tog.setAttribute('aria-expanded', inner.hidden ? 'false' : 'true');
      tog.textContent = inner.hidden ? '查看预设答案与解析' : '收起预设答案与解析';
    });
    fold.appendChild(tog);
    fold.appendChild(inner);
    card.appendChild(fold);
    return card;
  }

  /* openCustomImportDialog 是导入工作台：两个模式、三个可选项、两步提交。
     解析与入库分开，是因为额度是一次性花掉的，读者应该先看到结果再决定。 */
  function openCustomImportDialog() {
    var guestMode = isGuestCustomMode();
    var body = el('div');
    var mode = 'file';
    var picked = null;
    var preview = null;
    var busy = false;

    var modeField = el('div', 'qz-field');
    modeField.appendChild(el('span', 'qz-label', '导入方式'));
    var modeWrap = el('div', 'qz-scroll-x');
    modeField.appendChild(modeWrap);
    body.appendChild(modeField);

    var filePanel = el('div', 'qz-custom-panel');
    var drop = el('label', 'qz-custom-drop');
    var fileIn = el('input', 'qz-custom-file');
    fileIn.type = 'file';
    fileIn.id = 'qz-custom-file';
    fileIn.accept = '.xlsx,.xlsm,.csv,.tsv,.json,.jsonl,.txt,.md,.q,.df';
    drop.appendChild(fileIn);
    drop.appendChild(el('span', 'qz-custom-drop-t', guestMode
      ? '选择文件，或把文件拖到这里 · 游客本地模式仅支持 JSON / CSV / TXT 或粘贴文本导入（不上服务器）'
      : '选择文件，或把文件拖到这里 · Excel / CSV / TSV / JSON / JSONL / TXT / MD / .q / .df'));
    filePanel.appendChild(drop);
    var fileNote = el('span', 'qz-dim qz-custom-file-n', '未选择文件');
    filePanel.appendChild(fileNote);

    var textField = el('div', 'qz-field');
    textField.appendChild(el('span', 'qz-label', '或直接粘贴题库文本 / JSON'));
    var ta = el('textarea', 'qz-textarea qz-custom-text');
    ta.id = 'qz-custom-text';
    ta.placeholder = '粘贴题干与答案文本、JSON 数组或 JSONL，一行一题';
    textField.appendChild(ta);
    filePanel.appendChild(textField);
    body.appendChild(filePanel);

    function takeFile(f) {
      if (!f) { return; }
      picked = f;
      fileNote.textContent = '已选择：' + String(f.name || '文件');
    }
    on(fileIn, 'change', function () {
      takeFile(fileIn.files && fileIn.files[0]);
    });
    on(drop, 'dragover', function (e) { if (e && e.preventDefault) { e.preventDefault(); } });
    on(drop, 'drop', function (e) {
      if (e && e.preventDefault) { e.preventDefault(); }
      takeFile(e && e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files[0]);
    });

    var fjPanel = el('div', 'qz-custom-panel');
    var fjField = el('div', 'qz-field');
    fjField.appendChild(el('span', 'qz-label', '佛脚题库码'));
    var fj = el('input', 'qz-input');
    fj.id = 'qz-custom-fojiao';
    fj.type = 'text';
    fj.placeholder = '输入佛脚刷题 8 位题库码，如 xVoFBRYx';
    fjField.appendChild(fj);
    fjField.appendChild(el('p', 'qz-sub',
      '支持自动从佛脚 CDN 获取并解析为自定义题库，入库前可预览题型渲染。'));
    fjPanel.appendChild(fjField);
    body.appendChild(fjPanel);

    var nameField = el('div', 'qz-field');
    nameField.appendChild(el('span', 'qz-label', '题库名称（可选）'));
    var nameIn = el('input', 'qz-input');
    nameIn.id = 'qz-custom-name';
    nameIn.type = 'text';
    nameIn.placeholder = '留空则使用识别出的题库名';
    nameField.appendChild(nameIn);
    body.appendChild(nameField);

    var chunkField = el('div', 'qz-field');
    chunkField.appendChild(el('span', 'qz-label', '分章方式'));
    var chunkSel = el('select', 'qz-select');
    chunkSel.id = 'qz-custom-chunk';
    CUSTOM_CHUNK_CHOICES.forEach(function (c) {
      var o = el('option');
      o.value = String(c[0]);
      o.textContent = c[1];
      chunkSel.appendChild(o);
    });
    chunkSel.value = '100';
    chunkField.appendChild(chunkSel);
    body.appendChild(chunkField);

    var stripRow = el('label', 'qz-check');
    var stripCb = el('input');
    stripCb.type = 'checkbox';
    stripCb.id = 'qz-custom-strip';
    stripCb.checked = true;
    stripRow.appendChild(stripCb);
    stripRow.appendChild(el('span', null, '清理题干开头的原始题号'));
    body.appendChild(stripRow);

    var previewHost = el('div', 'qz-custom-preview');
    previewHost.id = 'qz-custom-preview';
    previewHost.hidden = true;
    body.appendChild(previewHost);

    var foot = footRow();
    var parseBtn = el('button', 'qz-btn is-primary qz-custom-parse', '解析并预览');
    var commitBtn = el('button', 'qz-btn is-primary qz-custom-commit', '确认导入');
    var closeBtn = el('button', 'qz-btn is-soft', '关闭');
    [parseBtn, commitBtn, closeBtn].forEach(function (b) { b.type = 'button'; });
    commitBtn.hidden = true;
    foot.appendChild(parseBtn);
    foot.appendChild(commitBtn);
    foot.appendChild(closeBtn);

    var d = dialog('导入自定义题库', body, foot);
    on(closeBtn, 'click', function () { d.close(); });

    function syncMode() {
      filePanel.hidden = mode !== 'file';
      fjPanel.hidden = mode !== 'fojiao';
    }
    [['file', '文件 / 文本导入'], ['fojiao', guestMode ? '佛脚题库码获取（游客不可用）' : '佛脚题库码获取']].forEach(function (m) {
      var b = el('button', 'qz-pill' + (m[0] === mode ? ' is-on' : ''), m[1]);
      b.type = 'button';
      b.id = 'qz-custom-mode-' + m[0];
      if (guestMode && m[0] === 'fojiao') {
        b.setAttribute('aria-disabled', 'true');
        b.classList.add('is-guest-disabled');
      }
      on(b, 'click', function () {
        if (guestMode && m[0] === 'fojiao') {
          toast('游客不可用佛脚题库导入', true);
          if (window.__qzGuestBlocked) {
            window.__qzGuestBlocked('custom-bank-fojiao', '游客不可用佛脚题库导入 — 游客本地模式仅支持 .json / .csv / .txt 文件或粘贴文本导入（不上服务器）。');
          }
          return;
        }
        mode = m[0];
        qsa('.qz-pill', modeWrap).forEach(function (n) { n.classList.remove('is-on'); });
        b.classList.add('is-on');
        syncMode();
      });
      modeWrap.appendChild(b);
    });
    syncMode();

    /* collect 是「读者到底想导入什么」的唯一读法：文件优先于粘贴文本，
       因为选文件是一个更明确的意图。 */
    function collect() {
      var out = {
        name: String(nameIn.value || '').trim(),
        chunkSize: num(chunkSel.value, 100),
        stripLeadNumber: !!stripCb.checked
      };
      if (mode === 'fojiao') {
        var code = String(fj.value || '').trim();
        if (!code) { toast('先输入佛脚题库码', true); return null; }
        out.source = 'fojiao';
        out.fojiaoCode = code;
        return out;
      }
      var f = picked || (fileIn.files && fileIn.files[0]);
      if (f) {
        out.source = 'file';
        out.file = f;
        out.filename = String(f.name || '');
        return out;
      }
      var raw = String(ta.value || '').trim();
      if (!raw) { toast('先选择文件或粘贴题库文本', true); return null; }
      out.source = 'text';
      out.rawText = raw;
      return out;
    }

    function paintPreview() {
      clear(previewHost);
      previewHost.hidden = false;
      var p = preview || {};
      var baseQuota = customQuota();
      var quota = p.quota || baseQuota;
      var used = num(pick(quota, ['used'], 0), 0);
      var limit = num(pick(quota, ['limit'], baseQuota.limit), baseQuota.limit);
      var valid = num(pick(p, ['validCount'], 0), 0);

      var sum = el('div', 'qz-custom-sum');
      sum.appendChild(el('span', 'qz-badge is-ok', String(pick(p, ['detectedFormat'], '未知格式'))));
      sum.appendChild(el('span', 'qz-custom-sum-name', String(pick(p, ['suggestedName'], '未命名题库'))));
      sum.appendChild(el('span', 'qz-dim',
        '共解析 ' + fmtNum(num(pick(p, ['totalParsed'], 0), 0)) + ' 题 · 可导入 ' + fmtNum(valid) + ' 题'));
      previewHost.appendChild(sum);

      var skipped = num(pick(p, ['skippedCount'], 0), 0);
      if (skipped > 0) {
        var warn = el('div', 'qz-custom-warn');
        var tog = el('button', 'qz-custom-warn-h', '跳过 ' + fmtNum(skipped) + ' 题 · 查看原因');
        tog.type = 'button';
        tog.setAttribute('aria-expanded', 'false');
        var box = el('div', 'qz-custom-warn-b');
        box.hidden = true;
        arr(pick(p, ['warnings'], [])).forEach(function (w) {
          box.appendChild(el('p', 'qz-dim', String(w)));
        });
        if (!box.firstChild) { box.appendChild(el('p', 'qz-dim', '后端没有给出具体原因。')); }
        on(tog, 'click', function () {
          box.hidden = !box.hidden;
          tog.setAttribute('aria-expanded', box.hidden ? 'false' : 'true');
        });
        warn.appendChild(tog);
        warn.appendChild(box);
        previewHost.appendChild(warn);
      }

      var types = arr(pick(p, ['typeBreakdown'], []));
      if (types.length) {
        var pills = el('div', 'qz-custom-types');
        types.forEach(function (t) {
          pills.appendChild(el('span', 'qz-pill is-on',
            String(pick(t, ['typeStr'], '其它')) + ' ' + fmtNum(num(pick(t, ['count'], 0), 0))));
        });
        previewHost.appendChild(pills);
      }

      var qb = el('div', 'qz-custom-quota-bar' + (p.wouldExceed ? ' is-over' : ''));
      qb.appendChild(el('span', 'qz-custom-quota-t',
        '额度 ' + fmtNum(used) + ' 到 ' + fmtNum(used + valid) + ' / ' + fmtNum(limit) + ' 题'));
      qb.appendChild(el('span', 'qz-dim', p.wouldExceed
        ? (guestMode
          ? '超出 ' + fmtNum(limit) + ' 题游客本地额度，请删减旧库或前往正式版'
          : '超出 ' + fmtNum(limit) + ' 题自定义额度，请联系站长扩容或删减旧库')
        : '导入后剩余 ' + fmtNum(Math.max(0, limit - used - valid)) + ' 题'));
      previewHost.appendChild(qb);

      commitBtn.hidden = false;
      commitBtn.disabled = !!p.wouldExceed;
      commitBtn.textContent = p.wouldExceed ? '额度不足，无法导入' : '确认导入';

      var samples = arr(pick(p, ['samples'], []));
      if (samples.length) {
        var sbox = el('div', 'qz-custom-samples');
        sbox.appendChild(el('span', 'qz-label', '题型渲染预览'));
        samples.forEach(function (s) { sbox.appendChild(sampleCard(s)); });
        previewHost.appendChild(sbox);
      }
    }

    function doPreview() {
      var p = collect();
      if (!p || busy) { return; }
      busy = true;
      parseBtn.disabled = true;
      parseBtn.textContent = '正在解析…';
      commitBtn.hidden = true;
      previewHost.hidden = false;
      clear(previewHost);
      loading(previewHost, '正在解析题库');
      apiCustomPreview(p).then(function (r) {
        busy = false;
        parseBtn.disabled = false;
        parseBtn.textContent = '解析并预览';
        preview = r || {};
        if (!String(nameIn.value || '').trim()) {
          nameIn.value = String(pick(preview, ['suggestedName'], ''));
        }
        paintPreview();
      }).catch(function (err) {
        busy = false;
        parseBtn.disabled = false;
        parseBtn.textContent = '解析并预览';
        clear(previewHost);
        previewHost.appendChild(emptyBox('解析失败', err.message || '网络异常'));
      });
    }

    function doCommit() {
      if (!preview || !preview.previewToken) { toast('先解析并预览', true); return; }
      if (preview.wouldExceed) {
        toast(guestMode ? '超出游客本地额度，请先删减旧库或前往正式版' : '超出自定义额度，请先扩容或删减旧库', true);
        return;
      }
      if (busy) { return; }
      busy = true;
      commitBtn.disabled = true;
      commitBtn.textContent = '正在导入…';
      apiPost(API + '/custom-banks/import', {
        previewToken: String(preview.previewToken),
        name: String(nameIn.value || '').trim(),
        chunkSize: num(chunkSel.value, 100),
        stripLeadNumber: !!stripCb.checked
      }).then(function (r) {
        busy = false;
        var key = String(pick(r && r.bank, ['bankKey'], ''));
        d.close();
        delete S.trees[key];
        return refreshBoot().then(function () {
          if (key) { S.bank = key; }
          /* 导入完成回到题库管理：读者刚多了一个库，下一步通常是改名或直接开刷。 */
          S.tab = 'banks';
          paintView();
          toast('已导入 ' + fmtNum(num(r && r.importedCount, 0)) + ' 题');
        });
      }).catch(function (err) {
        busy = false;
        commitBtn.disabled = false;
        commitBtn.textContent = '确认导入';
        toast('导入失败：' + (err.message || '网络异常'), true);
      });
    }

    on(parseBtn, 'click', doPreview);
    on(commitBtn, 'click', doCommit);
  }


  /* ── 9. 题目形状 ──────────────────────────────────────────────────── */

  /* normQ 把服务端的题目对象收敛成一种形状。
     字段名以 dto/quiz_v2_dto.go 为准（那份文件是冻结的传输契约）：
       qid / bankKey / subjectId / chapterId / typeStr / stem / answer / explanation /
       restoreText / outlineText / examYear / schoolName / qMode / groupSeq / difficulty /
       dupSchoolCount / options[{key,text}] / dupSchools[] / group{groupKey,groupType,
       sharedStem,sharedOptions,totalInGroup} / userState{status,lastChoice,lastCorrect,…}
     收敛放在这里，渲染函数就不必到处写 q.stem || q.question || q.title。 */
  function normOption(op) {
    if (op == null) { return { key: '', text: '' }; }
    if (typeof op === 'string') { return { key: '', text: op }; }
    return {
      key: String(pick(op, ['key', 'letter', 'id'], '')),
      text: String(pick(op, ['text', 'label', 'value', 'content'], ''))
    };
  }

  function normQ(raw) {
    var o = raw || {};
    /* 已经收敛过的题目只浅拷贝一份。搜索结果的「开刷」、错题本的「重刷」、
       成绩报告的「回顾错题」与计划里的错题回炉，都会把 normQ 的产物再交给 openSession；
       再收敛一次会把 optionList 当成不存在的 options，选项因此整块消失，
       客观题在界面上变成「这道题没有选项」。 */
    if (o._norm) {
      var again = {};
      for (var k in o) {
        if (Object.prototype.hasOwnProperty.call(o, k)) { again[k] = o[k]; }
      }
      /* 浅拷贝之后必须把作答态清干净：把 normQ 的产物再交给 openSession 的四个入口
         （搜索结果开刷、错题本重刷、成绩报告回顾、计划错题回炉）会共用同一个对象。 */
      resetAttemptState(again, 'normQ');
      again.correct = undefined;
      again._open = undefined;
      again.revealed = false;
      again._cardEl = null;
      return again;
    }
    var q = {};
    q.qid = String(pick(o, ['qid', 'id'], ''));
    q.typeStr = String(pick(o, ['typeStr', 'typeName'], ''));
    q.qMode = num(pick(o, ['qMode'], 0), 0);
    q.stem = String(pick(o, ['stem', 'question'], ''));
    q.optionList = arr(pick(o, ['options'], [])).map(normOption);
    q.answer = String(pick(o, ['answer'], ''));
    q.explain = String(pick(o, ['explanation', 'explain'], ''));
    q.textbook = String(pick(o, ['restoreText', 'textbook'], ''));
    q.outline = String(pick(o, ['outlineText', 'outline'], ''));
    q.bank = String(pick(o, ['bankKey', 'bank'], ''));
    q.bankName = String(pick(o, ['bankName'], ''));
    q.subjectID = String(pick(o, ['subjectId', 'subjectID'], ''));
    q.subjectName = String(pick(o, ['subjectName'], ''));
    q.chapterID = String(pick(o, ['chapterId', 'chapterID'], ''));
    q.chapterName = String(pick(o, ['chapterName'], ''));
    q.year = String(pick(o, ['examYear', 'year'], ''));
    q.school = String(pick(o, ['schoolName', 'school'], ''));
    q.difficulty = num(pick(o, ['difficulty'], 0), 0);
    q.dupSchoolCount = num(pick(o, ['dupSchoolCount'], 0), 0);
    q.dupSchools = arr(pick(o, ['dupSchools'], []));
    q.hasAiExplain = !!pick(o, ['hasAiExplain'], false);
    q.isDup = num(pick(o, ['isDup'], 0), 0);
    q.simDupOf = String(pick(o, ['simDupOf'], ''));
    q.simDupScore = num(pick(o, ['simDupScore'], 0), 0);

    var g = o.group || null;
    q.group = String(g ? pick(g, ['sharedStem'], '') : pick(o, ['groupStem', 'caseStem'], ''));
    q.groupType = String(g ? pick(g, ['groupType'], '') : pick(o, ['groupType'], ''));
    /* groupKey 是选项排列的种子之一：同一组的几道题必须共用同一套排列，
       否则 B1 的共用备选答案与下面的按钮会各自洗牌、互相错位。 */
    q.groupKey = String(g ? pick(g, ['groupKey'], '') : pick(o, ['groupKey'], ''));
    q.groupIndex = num(pick(o, ['groupSeq', 'groupIndex'], 0), 0);
    q.groupTotal = num(g ? pick(g, ['totalInGroup'], 0) : pick(o, ['groupTotal'], 0), 0);
    q.groupOptions = arr(g ? pick(g, ['sharedOptions'], []) : pick(o, ['groupOptions'], [])).map(normOption);

    /* qMode 是题库冻结的四值契约：1 单选、2 多选、3 判断、4 主观。
       先认 qMode，只有在它缺失（老题库）时才退回题型字符串。 */
    if (q.qMode === 4) { q.kind = 4; }
    else if (q.qMode === 2) { q.kind = 2; }
    else if (q.qMode === 3) { q.kind = 3; }
    else if (q.qMode === 1) { q.kind = 1; }
    else if (/多选|X型/.test(q.typeStr)) { q.kind = 2; }
    else if (/判断/.test(q.typeStr)) { q.kind = 3; }
    else if (/主观|名词|简答|论述|病例分析|问答|填空/.test(q.typeStr)) { q.kind = 4; }
    else { q.kind = 1; }

    /* 判断题在题库里可能只有「对 / 错」两个字，没有选项数组。
       这里补成 A/B 两项并把答案归一，否则这道题在界面上是一个没有按钮的空壳。 */
    if (q.kind === 3 && !q.optionList.length) {
      q.optionList = [{ key: 'A', text: '正确' }, { key: 'B', text: '错误' }];
      var ja = String(q.answer).trim();
      if (/^(对|正确|√|T|TRUE|是)$/i.test(ja)) { q.answer = 'A'; }
      else if (/^(错|错误|×|X|F|FALSE|否)$/i.test(ja)) { q.answer = 'B'; }
    }

    var us = o.userState || null;
    var st = num(us && pick(us, ['status'], 0), 0);
    q.status = st;
    q.done = st !== 0;
    q.wasCorrect = !!(us && pick(us, ['lastCorrect'], false));
    q.lastChoice = String((us && pick(us, ['lastChoice'], '')) || '');
    q.fav = !!(us && pick(us, ['isFavorite'], false));
    q.inWrong = !!(us && pick(us, ['isWrongBook'], false));
    q.wrongCount = num(us && pick(us, ['wrongCount'], 0), 0);
    q.noteText = String((us && pick(us, ['noteText'], '')) || '');
    q.srs = o.srs || null;
    if (!q.isDup && us) { q.isDup = num(pick(us, ['isDup'], 0), 0); }
    q.answered = false;
    q.pending = [];
    q._norm = true;
    return q;
  }

  function isSubjective(q) { return q.kind === 4; }
  function isMulti(q) { return q.kind === 2; }
  function isJudge(q) { return q.kind === 3; }

  function annotate(list) {
    var out = [];
    for (var i = 0; i < list.length; i++) {
      var q = normQ(list[i]);
      q._iid = 'q' + i;
      resetAttemptState(q, 'annotate');
      out.push(q);
    }
    return out;
  }

  function hydrate(wb) {
    for (var i = 0; i < wb.list.length; i++) {
      var q = wb.list[i];
      if (q.fav) { wb.fav[q.qid] = true; }
      if (q.inWrong) { wb.wrong[q.qid] = true; }
      if (q.noteText && !wb.notes[q.qid]) { wb.notes[q.qid] = q.noteText; }
      if (q.srs) {
        wb.srs[q.qid] = q.srs;
        /* #7 今日回闪进度来自服务端卡片：dayReps / dayStreak / flashbackSeq。 */
        q._dayReps = num(q.srs.dayReps, 0);
        q._dayStreak = num(q.srs.dayStreak, 0);
        q._fbSeq = num(q.srs.flashbackSeq, 0);
        if (num(q.srs.dayReps, 0) > num(wb.requeue[q.qid], 0)) {
          wb.requeue[q.qid] = num(q.srs.dayReps, 0);
        }
      }
      if (q.done && !wb.state[q._iid]) {
        wb.state[q._iid] = q.wasCorrect ? 'ok' : 'bad';
      }
    }
  }

  function fetchQuestions(wb, offset, guardGen) {
    var p = wb.params || {};
    var parts = [];
    function add(k, v) {
      if (v === undefined || v === null || v === '') { return; }
      parts.push(encodeURIComponent(k) + '=' + encodeURIComponent(v));
    }
    add('mode', p.mode || wb.mode);
    add('bank', p.bank !== undefined ? p.bank : wb.bank);
    add('subject_id', p.subject_id);
    add('chapter_id', p.chapter_id);
    add('q_modes', p.q_modes);
    add('type_strs', p.type_strs);
    add('difficulty', p.difficulty);
    add('status', p.status);
    add('q', p.q);
    add('limit', p.limit || 50);
    add('offset', offset || 0);
    add('scope_key', wb.scopeKey);

    return apiGet(API + '/questions?' + parts.join('&')).then(function (r) {
      if (guardGen !== undefined &&
        (S.wb !== wb || wb.sessionGen !== guardGen || sessionGen !== guardGen)) {
        return null;
      }
      var items = arr(r && r.questions);
      if (wb._iidSeq === undefined) { wb._iidSeq = wb.list.length; }
      for (var i = 0; i < items.length; i++) {
        var q = normQ(items[i]);
        q._iid = 'q' + (wb._iidSeq++);
        wb.list.push(q);
      }
      wb.total = num(r && r.total, wb.list.length);
      /* 服务端说还有、却一条也不给（筛选条件把它掏空了）时把总数收到实际长度，
         否则「下一题」会在末尾反复请求同一页。 */
      if (!items.length) { wb.total = wb.list.length; }
      wb.offset = num(r && r.offset, offset || 0) + items.length;
      wb.checkpointQID = r && pick(r, ['checkpointQid', 'checkpointQID'], '');
      wb.checkpointIndex = num(r && r.checkpointIndex, 0);
      return r;
    });
  }

  function restoreCheckpoint(wb) {
    if (!wb.checkpointQID || !wb.checkpointIndex) { return; }
    for (var i = 0; i < wb.list.length; i++) {
      if (wb.list[i].qid === String(wb.checkpointQID)) {
        wb.idx = i;
        paintCard();
        paintBar();
        toast('已恢复到上次进度第 ' + (i + 1) + ' 题');
        return;
      }
    }
  }


  /* ── 10. 沉浸工作台 ────────────────────────────────────────────────
     外壳只建一次：#qz-imm 里的顶栏、顶缘进度条、滚动区与底部决策栏都活过整场会话。
     切题只替换 #qz-card-host 里的 .qz-qwrap，底栏只替换 .qz-imm-bar-in。
     上一版每次切题都 clear(viewHost) 整页重建，于是进度条的 transition 从未跑过一帧，
     读者看到的是一条瞬移的线；而正在读的那一行也会跟着跳走。 */

  var imm = null;
  var skipPop = 0;
  var sessionGen = 0;

  function openSession(opts) {
    if (S.wb) { exitSession(false); }
    sessionGen++;
    var gen = sessionGen;
    var wb = {
      title: opts.title || '刷题',
      mode: opts.mode || 'chapter',
      kind: opts.kind || '',
      planID: opts.planID || '',
      scopeKey: opts.scopeKey || '',
      bank: opts.bank || '',
      params: opts.params || null,
      list: [],
      total: num(opts.total, 0),
      hasMore: opts.isExtraGroup === true ? false : !!opts.hasMore,
      isExtraGroup: !!opts.isExtraGroup,
      remainingNew: num(opts.remainingNew, 0),
      remainingReview: num(opts.remainingReview, 0),
      totalRemaining: num(opts.totalRemaining, 0),
      batchSize: num(opts.batchSize, 0),
      _iidSeq: 0,
      _pendingNextIdx: -1,
      _prefetching: false,
      _prefetchTarget: -1,
      _prefetchErr: null,
      sessionGen: gen,
      idx: 0,
      state: {}, answers: {}, marked: {}, drafts: {}, notes: {}, fav: {}, wrong: {}, srs: {},
      startedAt: Date.now(), correct: 0, done: 0,
      reviewCount: num(opts.reviewCount, 0),
      newCount: num(opts.newCount, 0),
      softOverflow: !!opts.softOverflow && opts.quotaMode !== 'unlimited',
      /* softOverflowAt < 0 表示服务端没有给下标：此时不猜，宁可不提示也不误报。 */
      softOverflowAt: num(opts.softOverflowAt, -1),
      quotaMode: opts.quotaMode || 'fixed',
      requeue: {}, autoTimer: 0, busy: false, loadingMore: false,
      /* sessionSeed 每次开场生成一次：同一个读者在同一天连开两场，选项排列不该一模一样，
         但在同一场里必须完全稳定（重绘、回包、展开解析都不能让选项跳位置）。
         optPerm 按 permKey#round 缓存排列，回闪的每一轮各有自己的顺序。 */
      sessionSeed: String(Date.now()) + '-' + String(Math.random()).slice(2, 10),
      optPerm: {},
      exam: opts.exam || null,
      filter: opts.filter || 'all',
      error: '',
      chapterNode: opts.chapterNode || null,
      parentNode: opts.parentNode || null,
      facetTypes: arr(opts.facetTypes),
      pushed: false
    };
    S.wb = wb;
    document.body.classList.add('qz-immersive');
    /* 浏览器后退键必须能退出刷题，而不是把读者带回上一个网站。
       压一条同地址的历史记录，popstate 时收掉沉浸态；主动退出时先拆 DOM 再 back()，
       迟到的 popstate 看到 S.wb 已经是 null，因此不会重复拆一次。 */
    try {
      if (window.history && window.history.pushState) {
        window.history.pushState({ qz: 1 }, '', window.location.href);
        wb.pushed = true;
      }
    } catch (e) {}

    buildImm(wb);

    if (opts.list && opts.list.length) {
      wb.list = annotate(opts.list);
      wb._iidSeq = wb.list.length;
      if (!wb.total) { wb.total = wb.list.length; }
      if (wb.isExtraGroup === true) { wb.hasMore = false; }
      resetListState(wb, 'openSession');
      hydrate(wb);
      var annListP = loadAnnotationsFor(wb);
      paintCard();
      paintBar();
      annListP.then(function (res) {
        if (S.wb === wb && res && res.touchedCurrent) { paintCard(); paintBar(); }
      });
      return wb;
    }
    paintCard();
    paintBar();
    fetchQuestions(wb, 0).then(function () {
      if (S.wb !== wb) { return; }
      hydrate(wb);
      var annFetchP = loadAnnotationsFor(wb);
      paintCard();
      paintBar();
      if (!wb.list.length) { toast('这个范围里没有题', true); }
      else { restoreCheckpoint(wb); }
      return annFetchP.then(function (res) {
        if (S.wb === wb && res && res.touchedCurrent) { paintCard(); paintBar(); }
      });
    }).catch(function (err) {
      if (S.wb !== wb) { return; }
      wb.error = err.message || '题目没能加载';
      paintCard();
      paintBar();
    });
    return wb;
  }

  function bootViewSig() {
    var b = S.boot || {};
    return JSON.stringify([b.plans, b.wrongBookCount, b.favoriteCount, b.totalDone,
      b.totalCorrect, b.todayDone, b.todayCorrect, S.daily]);
  }

  function exitSession(useHistory) {
    var wb = S.wb;
    if (!wb) { return; }
    sessionGen++;
    if (wb.autoTimer) { clearTimeout(wb.autoTimer); wb.autoTimer = 0; }
    if (wb.exam && wb.exam.timer) { clearInterval(wb.exam.timer); wb.exam.timer = 0; }
    flushSticky();
    closeSticky(true);
    removeAnnBubble();
    S.wb = null;
    document.body.classList.remove('qz-immersive');
    closeSheetNow();
    closeMenuNow(true);
    closeAskNow();
    var oldImm = imm && imm.root ? imm.root : null;
    imm = null;
    if (oldImm) {
      oldImm.classList.remove('is-open');
      oldImm.classList.add('is-leaving');
      oldImm.setAttribute('aria-hidden', 'true');
      setTimeout(function () {
        if (oldImm.parentNode) { oldImm.parentNode.removeChild(oldImm); }
      }, 190);
    }
    if (useHistory && wb.pushed) {
      wb.pushed = false;
      skipPop++;
      try { window.history.back(); } catch (e) { skipPop = Math.max(0, skipPop - 1); }
    }
    var tabAtExit = S.tab;
    var sigBefore = bootViewSig();
    paintView();
    refreshBoot().then(function () {
      if (!S.wb && S.tab === tabAtExit && bootViewSig() !== sigBefore) { paintView(); }
    });
  }

  function paintAutoNextHint() {
    var wb = S.wb;
    if (!imm || !imm.autoHint || !imm.autoHintText) { return; }
    var show = !!(wb && S.prefs.autoNext && wb.mode !== 'exam');
    imm.autoHint.hidden = !show;
    if (show) {
      imm.autoHintText.textContent = '已开启自动跳题 · ' + autoNextSecondsText(S.prefs.autoNextDelayMs) + 's';
    }
  }

  function buildImm(wb) {
    qsa('#qz-imm,.qz-imm', document.body).forEach(function (old) {
      if (old.parentNode) { old.parentNode.removeChild(old); }
    });
    var box = el('div', 'qz-float qz-imm');
    box.id = 'qz-imm';

    var top = el('div', 'qz-imm-top');
    var prog = el('div');
    prog.id = 'qz-imm-prog';
    var fill = el('i');
    prog.appendChild(fill);
    top.appendChild(prog);

    var back = iconBtn('back', '退出刷题');
    on(back, 'click', function () { exitSession(true); });
    top.appendChild(back);

    var title = el('div', 'qz-imm-title', wb.title);
    top.appendChild(title);

    if (wb.mode === 'plan') {
      top.appendChild(el('span', 'qz-badge', '复习 ' + wb.reviewCount + ' · 新学 ' + wb.newCount));
    }

    var clockNode = null;
    if (wb.mode === 'exam' && wb.exam) {
      clockNode = el('span', 'qz-imm-clock');
      top.appendChild(clockNode);
    }

    var count = el('button', 'qz-imm-count');
    count.type = 'button';
    count.setAttribute('aria-label', '答题卡');
    on(count, 'click', function () { toggleSheet(); });
    top.appendChild(count);

    var more = iconBtn('more', '更多');
    on(more, 'click', function () { openMenu(more); });
    top.appendChild(more);

    var scroll = el('div', 'qz-imm-scroll');
    /* 软溢出提示挂在滚动区顶部而不是顶栏：顶栏在手机上只有 52px，
       一句话塞进去会把题号挤掉；而这条提示只需要被读到一次。
       节点永远存在、默认 hidden，由 paintCard 按下标开关：配额内的题不该看到它。 */
    var softOverEl = el('div', 'qz-soft-overflow');
    softOverEl.id = 'qz-soft-overflow';
    softOverEl.hidden = true;
    softOverEl.appendChild(el('span', null, '今日新学定额已满，顺手学完这最后一套共用病例'));
    scroll.appendChild(softOverEl);
    var body = el('div', 'qz-imm-body');
    var autoHint = el('div', 'qz-autonext-hint');
    autoHint.id = 'qz-autonext-hint';
    autoHint.hidden = true;
    var autoDot = el('i', 'qz-autonext-dot');
    autoDot.setAttribute('aria-hidden', 'true');
    var autoHintText = el('span');
    autoHint.appendChild(autoDot);
    autoHint.appendChild(autoHintText);
    body.appendChild(autoHint);

    var cardHost = el('div', 'qz-qstage');
    cardHost.id = 'qz-card-host';
    body.appendChild(cardHost);
    scroll.appendChild(body);

    var bar = el('div', 'qz-imm-bar');

    box.appendChild(top);
    box.appendChild(scroll);
    box.appendChild(bar);
    document.body.appendChild(box);

    imm = {
      root: box, prog: prog, fill: fill, title: title, count: count,
      clock: clockNode, scroll: scroll, cardHost: cardHost, bar: bar,
      softOverEl: softOverEl,
      autoHint: autoHint, autoHintText: autoHintText
    };
    raf2(function () { if (imm && imm.root === box) { box.classList.add('is-open'); } });
    paintAutoNextHint();
    paintProg();
    paintCount();
    if (clockNode) { startClock(wb, clockNode); }
  }

  /* 进度条是持久节点：只改 <i> 的 width。新建一个 <i> 再立刻写 width，新元素没有
     「上一帧」，那条 transition 是死代码——这是上一版进度条瞬移的结构性原因。 */
  function paintProg() {
    var wb = S.wb;
    if (!imm || !imm.fill || !wb) { return; }
    imm.fill.style.width = pct(wb.idx + 1, Math.max(1, wb.list.length)) + '%';
    if (sheetNode) { updateSheet(wb); }
  }

  function paintCount() {
    var wb = S.wb;
    if (!imm || !imm.count || !wb) { return; }
    clear(imm.count);
    imm.count.appendChild(document.createTextNode(
      (wb.idx + 1) + ' / ' + Math.max(1, num(wb.total, 0), wb.list.length)));
    var ic = el('span');
    ic.innerHTML = svg('sheet');
    imm.count.appendChild(ic);
  }

  function paintTitle() {
    var wb = S.wb;
    if (!imm || !imm.title || !wb) { return; }
    imm.title.textContent = wb.title;
  }

  /* paintSoftOverflow 是「今日配额已满」的唯一出口。
     它必须等到读者真的走到越过定额的那一题才出现：配额内的 A2 单题属于正常队列，
     在第 1 题就喊配额已满，等于把一条真实信息变成噪音。 */
  function paintSoftOverflow() {
    var wb = S.wb;
    if (!imm || !imm.softOverEl) { return; }
    var showOver = !!(wb && wb.softOverflow && wb.mode === 'plan' &&
      wb.softOverflowAt >= 0 && wb.idx >= wb.softOverflowAt);
    imm.softOverEl.hidden = !showOver;
  }

  /* 考场倒计时。最后 5 分钟变红，归零自动交卷。
     以 exam.startedAt 为基准算剩余，而不是每秒递减一个数：后台标签页里浏览器会把
     setInterval 降到一分钟一次，递减法会因此少算时间，而墙钟不会。 */
  function startClock(wb, node) {
    function paint() {
      if (S.wb !== wb || !wb.exam) { return; }
      var left = wb.exam.durationSec - Math.floor((Date.now() - wb.exam.startedAt) / 1000);
      node.textContent = clock(left);
      node.className = 'qz-imm-clock' + (left <= 300 ? ' is-warn' : '');
      if (left <= 0 && !wb.exam.submitted) { submitExam(true); }
    }
    paint();
    if (wb.exam.timer) { clearInterval(wb.exam.timer); }
    wb.exam.timer = setInterval(paint, 1000);
  }

  function paintCard(dir) {
    var wb = S.wb;
    if (!imm || !wb) { return; }
    var host = imm.cardHost;
    qsa('.qz-qwrap.is-leaving', host).forEach(function (old) {
      if (old.parentNode) { old.parentNode.removeChild(old); }
    });
    var prevWrap = (dir === 'next' || dir === 'prev') ? qs('.qz-qwrap', host) : null;
    if (prevWrap) {
      prevWrap.classList.add('is-leaving');
      prevWrap.classList.remove('is-prev');
      if (dir === 'prev') { prevWrap.classList.add('is-prev'); }
      prevWrap.setAttribute('aria-hidden', 'true');
      setTimeout(function () {
        if (prevWrap.parentNode) { prevWrap.parentNode.removeChild(prevWrap); }
      }, 190);
    }
    var kids = host.children ? Array.prototype.slice.call(host.children) : [];
    for (var i = 0; i < kids.length; i++) {
      if (kids[i] !== prevWrap) { host.removeChild(kids[i]); }
    }
    paintProg();
    paintCount();
    paintTitle();
    paintAutoNextHint();
    paintSoftOverflow();
    if (wb.error) {
      var errCard = el('div', 'qz-card');
      errCard.appendChild(el('h2', 'qz-h', '题目没能加载'));
      errCard.appendChild(el('p', 'qz-sub', wb.error));
      var again = el('button', 'qz-btn is-soft', '重新加载');
      again.type = 'button';
      on(again, 'click', function () { wb.error = ''; openSession({
        title: wb.title, mode: wb.mode, planID: wb.planID, kind: wb.kind,
        scopeKey: wb.scopeKey, bank: wb.bank, params: wb.params,
        quotaMode: wb.quotaMode,
        reviewCount: wb.reviewCount, newCount: wb.newCount
      }); });
      errCard.appendChild(again);
      host.appendChild(errCard);
      return;
    }
    if (!wb.list.length) {
      var lc = el('div', 'qz-card');
      loading(lc, '正在取题');
      host.appendChild(lc);
      return;
    }
    var q = wb.list[wb.idx];
    /* 出题时刻：/answer 的 elapsedMs 由它与提交时刻相减得到，
       服务端据此把「比读完题干还快」的提交当作蒙对。
       _activeSince 是「这一次计时从哪一刻开始」，切后台时被结算进 _activeMs 并清零。
       只在第一次上屏时起表：调字号、开乱序、展开解析、换筛选都会重画这一张卡，
       那些重画不是一次新作答，不能把读者的阅读时间抹掉。 */
    if (!q._shownAt) { startAttemptClock(q); }
    if (!q._attemptId) { q._attemptId = newAttemptId(); }
    var wrap = el('div', 'qz-qwrap' + (dir === 'prev' ? ' is-prev' : ''));
    wrap.appendChild(questionCard(q));
    if (prevWrap && prevWrap.parentNode === host) {
      host.insertBefore(wrap, prevWrap);
    } else {
      host.appendChild(wrap);
    }
    if (explainOpen(q) && relatedEnabled()) { ensureRelated(q); }
    maybeWarmNext(wb);
  }

  function paintBar() {
    var wb = S.wb;
    if (!imm || !wb) { return; }
    clear(imm.bar);
    /* 每次换一组键就换一个 .qz-imm-bar-in：动画挂在它身上，复用同一个节点时
       qzBarSwap 不会重跑，读者看到的是硬切。 */
    var row = el('div', 'qz-imm-bar-in');
    imm.bar.appendChild(row);

    if (wb.error || !wb.list.length) {
      var back = el('button', 'qz-btn is-primary qz-wide', S.tab === 'plan' ? '返回今日计划' : '返回');
      back.type = 'button';
      on(back, 'click', function () { exitSession(true); });
      row.appendChild(back);
      return;
    }

    var q = wb.list[wb.idx];
    var last = wb.idx >= wb.list.length - 1 &&
      !(wb.mode === 'plan' && wb.hasMore === true) &&
      wb.list.length >= wb.total;

    if (wb.mode === 'exam') {
      var prev = iconBtn('back', '上一题');
      prev.disabled = wb.idx === 0;
      on(prev, 'click', function () { go(wb.idx - 1); });
      row.appendChild(prev);

      var flag = el('button', 'qz-btn is-sm' + (wb.marked[q._iid] ? ' is-warn' : ''),
        wb.marked[q._iid] ? '已标记' : '标记存疑');
      flag.type = 'button';
      on(flag, 'click', function () {
        wb.marked[q._iid] = !wb.marked[q._iid];
        paintBar();
      });
      row.appendChild(flag);

      var sheet = el('button', 'qz-btn is-sm', '答题卡');
      sheet.type = 'button';
      on(sheet, 'click', function () { toggleSheet(); });
      row.appendChild(sheet);

      var goNext = el('button', 'qz-btn is-primary', last ? '交卷' : '下一题');
      goNext.type = 'button';
      on(goNext, 'click', function () {
        if (last) { submitExam(false); } else { go(wb.idx + 1); }
      });
      row.appendChild(el('span', 'qz-sp'));
      row.appendChild(goNext);
      return;
    }

    var prevB = iconBtn('back', '上一题');
    prevB.disabled = wb.idx === 0;
    on(prevB, 'click', function () { go(wb.idx - 1); });
    row.appendChild(prevB);

    var onFav = !!wb.fav[q.qid];
    var fav = iconBtn(onFav ? 'starOn' : 'star', onFav ? '取消收藏' : '收藏');
    fav.id = 'qz-fav-btn';
    if (onFav) { fav.classList.add('is-on'); }
    on(fav, 'click', function () { toggleFav(q, fav); });
    row.appendChild(fav);

    /* 主观题：展开之前底部只有一个通栏主按钮。它与解析手风琴是同一件事的两半，
       所以按钮在展开后原地换成三个自评键，而不是再叠一个「已展开」。 */
    if (isSubjective(q) && !q.answered && !q.revealed) {
      var reveal = el('button', 'qz-btn is-primary qz-wide', '查看参考答案与考点还原');
      reveal.type = 'button';
      on(reveal, 'click', function () { revealSubjective(q); });
      row.appendChild(reveal);
      var learnedPre = el('button', 'qz-btn is-sm is-soft qz-learned-btn', '已会');
      learnedPre.type = 'button';
      learnedPre.title = '已会：今日不回闪，入未来复习';
      on(learnedPre, 'click', function () { markLearned(q, learnedPre); });
      row.appendChild(learnedPre);
      return;
    }

    if (isSubjective(q) && !q.answered) {
      var subBar = el('div', 'qz-subjective-bar');
      var decide = el('div', 'qz-decide');
      var opts = [['bad', '不会', 1], ['warn', '模糊', 2], ['ok', '掌握', 4]];
      opts.forEach(function (o) {
        var b = el('button', 'qz-decide-b is-' + o[0], o[1]);
        b.type = 'button';
        on(b, 'click', function () { rateSubjective(q, o[2], o[0]); });
        decide.appendChild(b);
      });
      subBar.appendChild(decide);
      var learnedSub = el('button', 'qz-btn is-sm is-soft qz-learned-btn', '已会');
      learnedSub.type = 'button';
      learnedSub.title = '已会：今日不回闪，入未来复习';
      on(learnedSub, 'click', function () { markLearned(q, learnedSub); });
      subBar.appendChild(learnedSub);
      row.appendChild(subBar);
      return;
    }

    /* 已自评为掌握的主观题：底栏留一枚「已掌握 √」。
       读者点返回上一题时，看到的不该是一个无法收回的决定——再点一次就是取消掌握，
       这道题回到未作答，三个自评键重新出现。 */
    if (isSubjective(q) && q.answered && num(q._selfRating, 0) >= 4) {
      var unSub = el('button', 'qz-btn is-sm is-master is-active qz-subj-unmaster', '已掌握 √');
      unSub.type = 'button';
      unSub.setAttribute('aria-pressed', 'true');
      unSub.title = '再次点击取消掌握，重新自评';
      on(unSub, 'click', function () { unmasterSubjective(q, unSub); });
      row.appendChild(unSub);
    }

    if (!isSubjective(q) && !q.answered) {
      var selfActs = el('div', 'qz-self-acts');
      var btnDK = el('button', 'qz-btn is-sm is-bad qz-self-btn', '不会');
      btnDK.type = 'button';
      on(btnDK, 'click', function () { submitSelfAction(q, 'dont_know'); });
      var btnPart = el('button', 'qz-btn is-sm is-warn qz-self-btn', '部分会');
      btnPart.type = 'button';
      on(btnPart, 'click', function () { submitSelfAction(q, 'partial'); });
      selfActs.appendChild(btnDK);
      selfActs.appendChild(btnPart);
      /* 统一「已会」入口：所有非考场未作答题目（固定/截止日/无限制计划、回闪、错题本、
         搜题、章节）底栏都直接给一枚，触发 10 秒撤回窗口。 */
      var learned = el('button', 'qz-btn is-sm is-soft qz-learned-btn', '已会');
      learned.type = 'button';
      learned.title = '已会：今日不回闪，入未来复习';
      on(learned, 'click', function () { markLearned(q, learned); });
      selfActs.appendChild(learned);
      row.appendChild(selfActs);
    }

    if (isMulti(q) && !q.answered) {
      var n = (q.pending || []).length;
      var confirm = el('button', 'qz-btn is-primary', '确认提交（已选 ' + n + ' 项）');
      confirm.id = 'qz-confirm';
      confirm.type = 'button';
      confirm.disabled = !n;
      on(confirm, 'click', function () { submitMulti(q); });
      row.appendChild(el('span', 'qz-sp'));
      row.appendChild(confirm);
      return;
    }

    /* 第二层 AI 的入口就在底栏：干净答对时它根本不存在，答错 / 蒙对 / 只对一半时
       它出现。已生成过的诊断就地换成「查看」，不再走生成等待。
       卡片里不再有第二个入口——两处入口就是两个「正在诊断…」可以卡住的地方。 */
    if (diagEligible(q)) {
      var diag = el('button', 'qz-btn is-sm is-soft qz-diag-bar-btn' + (q._diag ? ' is-cached' : ''),
        q._diag ? '查看错因分析（已有）' : 'AI 错因分析');
      diag.type = 'button';
      on(diag, 'click', function () { openDiagnosis(q, diag); });
      row.appendChild(diag);
    }

    /* 答错后底栏紧贴一枚「点错 / 看错」：手滑点到隔壁行、或者把题干看反了，
       这一次判定不该留在成绩里。撤回后这道题回到未作答，重新计时。 */
    if (wb.mode !== 'exam' && !S.recite && !isSubjective(q) && q.answered && !q.correct) {
      var mis = el('button', 'qz-btn is-sm is-soft qz-misclick-btn', '点错 / 看错');
      mis.type = 'button';
      mis.title = '这次是误触：撤回错判，重新作答';
      on(mis, 'click', function () { revertMisclick(q, mis); });
      row.appendChild(mis);
    }

    var next = el('button', 'qz-btn is-primary', last ? '完成本轮' : '下一题');
    next.type = 'button';
    on(next, 'click', function () { go(wb.idx + 1); });
    row.appendChild(el('span', 'qz-sp'));
    row.appendChild(next);
    /* 计划模式答对后，这一行是「这道题下次什么时候再见」的唯一出口。
       读者对间隔的直觉比算法准——「没把握」与「运气好」正是算法看不见的两种信息。 */
    if (wb.mode === 'plan' && q.answered && q.correct) {
      row.appendChild(srsBar(q));
    }
  }

  /* srsIsMastered 认三种「这道题不再排队」的说法：状态 4、已掌握/不再推送，以及服务端在
     FSRS-5 下用的「已毕业，约 N 年后复习」。措辞属于服务端，这里只认语义。 */
  function srsIsMastered(s) {
    if (!s) { return false; }
    var lbl = String(pick(s, ['nextLabel', 'label', 'next'], ''));
    return num(s.state, 0) === 4 || /已掌握|不再推送|已毕业/.test(lbl);
  }

  function srsNextLabel(s) {
    var label = s ? String(pick(s, ['nextLabel', 'label', 'next'], '')) : '';
    if (!label) { return '已排入复习'; }
    if (/复习$|已掌握|不再推送/.test(label)) { return label; }
    return label + ' 复习';
  }

  /* srsBar 是「这道题下次什么时候再见」的唯一出口。
     三个键是读者对间隔的直觉，而算法看不见它：
       · 已掌握 —— 真会，直接毕业不再推送；
       · 没把握 —— 会一半，重排间隔并把题拉回来再看一次；
       · 运气好 —— 蒙对的，同样重排并回闪。
     已掌握的卡片只剩后两个：一道毕业的题不该再出现「已掌握」这个键。
     服务端把最近一次复习的调度因子写在 explain 里，点整块或「依据」就地展开，
     读者因此能看到下次日期为何移动，而不是只看到一个数字。 */
  function srsBar(q) {
    var wb = S.wb;
    var row = el('div', 'qz-srsbar');
    var cur = wb.srs[q.qid] || q.srs;
    var text = el('span', 'qz-srs-next');
    var b = el('b', null, srsNextLabel(cur));
    var suf = el('span', null, srsIsMastered(cur) ? '' : ' · 下次复习');
    text.appendChild(b);
    text.appendChild(suf);
    row.appendChild(text);

    /* 因子分解默认收起。为什么「点不动」的旧 bug 在 CSS 里：
       .qz-srs-explain 的 display:flex 盖掉了浏览器对 [hidden] 的默认样式，
       于是它一上来就是展开的，点按钮看起来什么都没发生。 */
    var explain = el('div', 'qz-srs-explain');
    explain.hidden = true;
    row.appendChild(explain);

    function factors(s) {
      var list = arr(s && s.explain);
      clear(explain);
      for (var i = 0; i < list.length; i++) {
        explain.appendChild(el('span', null, String(list[i])));
      }
      if (!list.length) { explain.hidden = true; }
      return list.length > 0;
    }
    /* 三个入口（整块文字、排期依据键）共用同一份状态：hidden、aria-expanded
       与 is-active 必须一起动，否则读屏器与视觉会各说一套。 */
    function syncWhy(open) {
      why.setAttribute('aria-expanded', open ? 'true' : 'false');
      why.className = 'qz-btn is-sm is-soft qz-srs-why' + (open ? ' is-active' : '');
      text.setAttribute('aria-expanded', open ? 'true' : 'false');
    }
    function toggleFactors() {
      if (!explain.firstChild) { return; }
      explain.hidden = !explain.hidden;
      syncWhy(!explain.hidden);
    }
    on(text, 'click', toggleFactors);

    var sp = el('span', 'qz-sp');
    row.appendChild(sp);

    var why = el('button', 'qz-btn is-sm is-soft qz-srs-why', '排期依据');
    why.type = 'button';
    why.hidden = true;
    why.setAttribute('aria-expanded', 'false');
    on(why, 'click', toggleFactors);
    sp.appendChild(why);

    /* 轨迹：这道题的全部复习历史（按学习日折叠同日回闪）。
       「依据」讲的是这一次的调度因子，轨迹讲的是它的一生——两个问题，两个入口。 */
    var traj = el('button', 'qz-btn is-sm is-soft qz-srs-traj', '轨迹');
    traj.type = 'button';
    on(traj, 'click', function () { openSRSDetail(q); });
    sp.appendChild(traj);

    function syncLabel(s) {
      b.textContent = srsNextLabel(s);
      suf.textContent = srsIsMastered(s) ? '' : ' · 下次复习';
      why.hidden = !factors(s);
      if (why.hidden) { syncWhy(false); }
      refreshSrsBadge(q);
    }

    /* 三个键的顺序是刻意的：最左边永远是读者最可能点的那个（真会，即已掌握）。
       已掌握的卡片**不隐藏**这个键：它变成「已掌握 √」，再点一次就是取消掌握。
       一道已经毕业的题如果连收回决定的入口都没有，读者只能去「轨迹」里找后悔药。 */
    function actList(s) {
      var mastered = srsIsMastered(s);
      var acts = [
        { label: '没把握', action: 'partial', rating: 2, cls: 'is-warn', hint: '已重排复习' },
        { label: '运气好', action: 'guess', rating: 2, cls: 'is-guess', hint: '已重排复习' }
      ];
      acts.unshift(mastered
        ? { label: '已掌握 √', action: 'unmaster', rating: 0, cls: 'is-master is-active',
          hint: '已取消掌握', pressed: true, title: '再次点击取消掌握，恢复正常复习' }
        : { label: '已掌握', action: 'master', rating: 5, cls: 'is-master',
          hint: '已掌握，不再推送', pressed: false, title: '真会：不再推送这道题' });
      return acts;
    }

    function renderActs(s) {
      qsa('.qz-srs-act', sp).forEach(function (x) {
        if (x.parentNode) { x.parentNode.removeChild(x); }
      });
      actList(s).forEach(function (a) {
        var btn = el('button', 'qz-srs-act ' + a.cls, a.label);
        btn.type = 'button';
        btn.setAttribute('aria-pressed', a.pressed ? 'true' : 'false');
        if (a.title) { btn.title = a.title; }
        on(btn, 'click', function () {
          var prev = wb.srs[q.qid] || q.srs;
          /* 乐观：先改文案、先取消自动跳题，零等待不重建题卡。 */
          if (wb.autoTimer) { clearTimeout(wb.autoTimer); wb.autoTimer = 0; }
          var optSrs = { nextLabel: a.hint, state: a.action === 'master' ? 4 : 2 };
          wb.srs[q.qid] = optSrs;
          q.srs = optSrs;
          syncLabel(optSrs);
          qsa('.qz-srs-act', sp).forEach(function (x) { x.disabled = true; });
          var token = wb.idx;
          apiPost(API + '/srs/adjust',
            { qid: q.qid, planId: wb.planID, action: a.action, rating: a.rating,
              attemptId: String(q._attemptId || '') })
            .then(function (resp) {
              var nextSrs = resp || optSrs;
              wb.srs[q.qid] = nextSrs;
              q.srs = nextSrs;
              syncLabel(nextSrs);
              renderActs(nextSrs);
              if (a.action === 'unmaster') {
                /* 主观题撤回：后端把它退回待自评，底栏也要退回三键。 */
                if (nextSrs && nextSrs.unmasteredToPending) {
                  resetSubjectivePending(q, nextSrs, !!q.correct);
                  return;
                }
                /* 客观题：卡片还在就是普通复习卡，卡片被删了就彻底回到「没有卡片」。 */
                dropSrsCard(wb, q, nextSrs);
                syncLabel(q.srs);
                renderActs(q.srs);
                toast('已取消掌握，恢复正常复习');
                return;
              }
              if (a.action === 'master') {
                toast('已标记直接掌握，不再推送');
                /* 掌握是这一题在本轮里最后一个动作：短停 260ms 自动接下一题。
                   它与「自动跳题」偏好无关——那个开关讲的是答对后的节奏，
                   而这里读者已经显式宣布这道题会了。守卫用 qToken + wb.idx：
                   手动切过题就不再把人拽走。 */
                setTimeout(function () {
                  if (S.wb !== wb || wb.idx !== token || wb.list[wb.idx] !== q) { return; }
                  go(wb.idx + 1);
                }, 260);
                return;
              }
              /* 「运气好」是蒙对、「没把握」是只对一半：两者都是第二层 AI 的入口，
                 底栏因此要在这一刻就出现「AI 错因分析」，而不是等下一次答错。 */
              if (a.action === 'guess') { q._guess = true; }
              if (a.action === 'partial') { q._selfAction = 'partial'; }
              refreshFold(q);
              paintBar();
              /* 没把握与运气好都要把这道题拉回来再看一次：间隔已由后端重排，但「今天还不会」
                 这件事只有会话内回闪能解决。每题只回闪一次，避免读者在同一个键上被反复打扰。 */
              if (S.wb === wb && wb.mode === 'plan' && !q._guessedRequeued) {
                q._guessedRequeued = true;
                requeueFlashback(q, a.action === 'partial' ? 3 : 2);
              }
            }).catch(function (err) {
              wb.srs[q.qid] = prev;
              q.srs = prev;
              syncLabel(prev);
              renderActs(prev);
              toast('调整失败：' + (err.message || '网络异常'), true);
            });
        });
        sp.appendChild(btn);
      });
    }

    syncLabel(cur);
    renderActs(cur);
    row._qzSync = function (s) { syncLabel(s); renderActs(s); };
    return row;
  }

  function maybeBatchRestHint(wb, n) {
    if (!wb || wb.mode !== 'plan' || wb.isExtraGroup === true) { return; }
    var bs = num(wb.batchSize, 0);
    if (bs < 5 || n <= 0 || n % bs !== 0) { return; }
    toast('已完成一组（' + bs + ' 题），可以休息一下');
  }

  /* loadMorePlanQueue 是计划队列的自动续拉：100 题一批，走到末尾且 hasMore 时
     携带当前未答/待回闪 qid（最多 120 条）向同一 /queue 接口续拉，而不是旧 /questions。
     五项硬防护：① loadingMore 互斥锁；② 按 qid 去重；③ 空数组立即停续拉并收尾；
     ④ 网络/500 只弹错误 toast、保持当前题并允许重试，绝不误调 finishWB；⑤ 列表/进度/答题卡
     全部按 wb.list.length 渲染防越界。 */
  /* planQueuePathFor 构造计划续拉/静默预取共用的 /queue 路径。 */
  function planQueuePathFor(wb, restore) {
    var kind = wb.kind === 'review' ? 'review' : 'new';
    var exclude = [];
    var seenEx = {};
    function addExclude(qid) {
      qid = String(qid || '').trim();
      if (!qid || seenEx[qid] || exclude.length >= 120) { return; }
      seenEx[qid] = true;
      exclude.push(qid);
    }
    if (restore && restore.q && restore.q.qid) { addExclude(restore.q.qid); }
    for (var i = 0; i < wb.list.length; i++) {
      var it = wb.list[i];
      if (!it || !it.qid) { continue; }
      var pendingFb = !!it._isFlashback && !it.answered;
      if (it.answered && !pendingFb) { continue; }
      addExclude(it.qid);
      if (exclude.length >= 120) { break; }
    }
    var path = API + '/plans/' + encodeURIComponent(wb.planID) + '/queue?kind=' + encodeURIComponent(kind);
    if (exclude.length) { path += '&exclude=' + encodeURIComponent(exclude.join(',')); }
    return path;
  }

  /* maybeWarmNext 在批次边界静默拉下一批：只追加 wb.list，不切题不重绘。
     用 wb._prefetching 去重，并用 sessionGen 丢弃切计划/切筛选/退出后的旧响应。 */
  function maybeWarmNext(wb) {
    if (!wb || S.wb !== wb || wb.mode === 'exam') { return; }
    if (wb._prefetching || wb.loadingMore || wb._prefetchErr) { return; }
    if (wb.mode === 'plan') {
      if (wb.hasMore !== true || wb.isExtraGroup === true || !wb.planID) { return; }
      if (wb.list.length - wb.idx > 5) { return; }
      warmPlanBatch(wb);
      return;
    }
    if (wb.list.length < num(wb.total, 0) && wb.list.length - wb.idx <= 10) {
      warmQuestionBatch(wb);
    }
  }

  function appendPlanIncoming(wb, r, reason) {
    var incoming = arr(r && r.questions);
    var seen = {};
    for (var si = 0; si < wb.list.length; si++) {
      if (wb.list[si] && wb.list[si].qid) { seen[wb.list[si].qid] = true; }
    }
    if (wb._iidSeq === undefined) { wb._iidSeq = wb.list.length; }
    var added = 0;
    for (var j = 0; j < incoming.length; j++) {
      var rawQ = incoming[j] || {};
      var qid = String(rawQ.qid || '');
      if (!qid || seen[qid]) { continue; }
      seen[qid] = true;
      var q = normQ(rawQ);
      q._iid = 'q' + (wb._iidSeq++);
      resetAttemptState(q, reason);
      wb.list.push(q);
      added++;
    }
    wb.remainingNew = num(r && r.remainingNew, 0);
    wb.remainingReview = num(r && r.remainingReview, 0);
    wb.totalRemaining = num(r && r.totalRemaining, 0);
    var more = !!(r && r.hasMore === true) && !(r && r.isExtraGroup === true) && added > 0;
    wb.hasMore = more;
    if (added > 0) {
      wb.total = Math.max(num(wb.total, 0), wb.list.length + wb.totalRemaining);
    }
    notifySimDupSkipped(r && r.simDupSkipped);
    return added;
  }

  function warmPlanBatch(wb) {
    var gen = wb.sessionGen;
    wb._prefetching = true;
    var path = planQueuePathFor(wb, null);
    apiGet(path).then(function (r) {
      if (S.wb !== wb || wb.sessionGen !== gen || sessionGen !== gen) {
        wb._prefetching = false;
        return;
      }
      var added = appendPlanIncoming(wb, r, 'prefetch');
      if (!added) { wb.hasMore = false; }
      wb._prefetching = false;
      if (added) { hydrate(wb); }
      var target = num(wb._prefetchTarget, -1);
      wb._prefetchTarget = -1;
      if (target >= 0) {
        if (!added || target >= wb.list.length) { finishWB(); return; }
        wb.idx = target;
        paintCard('next');
        paintBar();
        if (imm && imm.scroll && typeof imm.scroll.scrollTop === 'number') { imm.scroll.scrollTop = 0; }
        maybeBatchRestHint(wb, target);
      }
    }).catch(function (err) {
      if (wb.sessionGen === gen) { wb._prefetching = false; }
      if (S.wb !== wb || wb.sessionGen !== gen || sessionGen !== gen) { return; }
      if (num(wb._prefetchTarget, -1) >= 0) {
        wb._prefetchTarget = -1;
        toast('加载下一批失败：' + ((err && err.message) || '网络异常'), true);
      } else {
        wb._prefetchErr = err || { message: '网络异常' };
      }
    });
  }

  function warmQuestionBatch(wb) {
    var gen = wb.sessionGen;
    var offset = wb.list.length;
    wb._prefetching = true;
    fetchQuestions(wb, offset, gen).then(function (r) {
      if (S.wb !== wb || wb.sessionGen !== gen || sessionGen !== gen) {
        wb._prefetching = false;
        return;
      }
      wb._prefetching = false;
      if (r) { hydrate(wb); }
      var target = num(wb._prefetchTarget, -1);
      wb._prefetchTarget = -1;
      if (target >= 0) {
        if (!r || target >= wb.list.length) { finishWB(); return; }
        wb.idx = target;
        paintCard('next');
        paintBar();
        if (imm && imm.scroll && typeof imm.scroll.scrollTop === 'number') { imm.scroll.scrollTop = 0; }
      }
    }).catch(function (err) {
      if (wb.sessionGen === gen) { wb._prefetching = false; }
      if (S.wb !== wb || wb.sessionGen !== gen || sessionGen !== gen) { return; }
      if (num(wb._prefetchTarget, -1) >= 0) {
        wb._prefetchTarget = -1;
        toast('下一页没取到：' + ((err && err.message) || '网络异常'), true);
      } else {
        wb._prefetchErr = err || { message: '网络异常' };
      }
    });
  }

  function loadMorePlanQueue(wb, targetIdx, restore) {
    if (!wb || wb.mode !== 'plan' || !wb.planID) { return; }
    if (wb.loadingMore) { return; }
    if (wb.isExtraGroup === true) {
      wb.hasMore = false;
      finishWB();
      return;
    }
    wb.loadingMore = true;
    var target = num(targetIdx, wb.idx);
    if (target < 0) { target = wb.idx; }
    wb._pendingNextIdx = target;
    var path = planQueuePathFor(wb, restore);
    apiGet(path).then(function (r) {
      wb.loadingMore = false;
      if (S.wb !== wb) { return; }
      var added = appendPlanIncoming(wb, r, 'loadMore');
      if (!added) {
        wb.hasMore = false;
        wb._pendingNextIdx = -1;
        finishWB();
        return;
      }
      hydrate(wb);
      if (target >= wb.list.length) {
        wb._pendingNextIdx = -1;
        finishWB();
        return;
      }
      wb.idx = target;
      wb._pendingNextIdx = -1;
      paintCard('next');
      paintBar();
      if (imm && imm.scroll && typeof imm.scroll.scrollTop === 'number') { imm.scroll.scrollTop = 0; }
      maybeBatchRestHint(wb, target);
    }).catch(function (err) {
      wb.loadingMore = false;
      wb._pendingNextIdx = -1;
      if (S.wb !== wb) { return; }
      if (restore && restore.q && wb.list.indexOf(restore.q) < 0) {
        var at = Math.max(0, Math.min(num(restore.idx, wb.list.length), wb.list.length));
        wb.list.splice(at, 0, restore.q);
        wb.idx = Math.min(at, wb.list.length - 1);
        wb.total = Math.max(num(wb.total, 0), wb.list.length);
        paintCard();
        paintBar();
      }
      toast('加载下一批失败：' + (err.message || '网络异常'), true);
    });
  }

  function go(n) {
    var wb = S.wb;
    if (!wb) { return; }
    flushSticky();
    closeSticky(true);
    removeAnnBubble();
    if (wb.autoTimer) { clearTimeout(wb.autoTimer); wb.autoTimer = 0; }
    if (n < 0) { return; }
    if (n >= wb.list.length) {
      if (wb.mode === 'plan') {
        if (wb._prefetchErr) {
          var pe = wb._prefetchErr;
          wb._prefetchErr = null;
          toast('加载下一批失败：' + (pe.message || '网络异常'), true);
          return;
        }
        if (wb.hasMore === true) {
          if (wb._prefetching) { wb._prefetchTarget = n; return; }
          if (!wb.loadingMore) { loadMorePlanQueue(wb, n); }
          return;
        }
        finishWB();
        return;
      }
      if (wb._prefetchErr) {
        var qe = wb._prefetchErr;
        wb._prefetchErr = null;
        toast('下一页没取到：' + (qe.message || '网络异常'), true);
        return;
      }
      if (wb._prefetching) { wb._prefetchTarget = n; return; }
      if (wb.list.length < wb.total && !wb.loadingMore) {
        wb.loadingMore = true;
        fetchQuestions(wb, wb.list.length).then(function () {
          wb.loadingMore = false;
          if (S.wb !== wb) { return; }
          hydrate(wb);
          if (n >= wb.list.length) { finishWB(); return; }
          wb.idx = n;
          paintCard('next');
          paintBar();
        }).catch(function (err) {
          wb.loadingMore = false;
          toast('下一页没取到：' + (err.message || '网络异常'), true);
        });
        return;
      }
      finishWB();
      return;
    }
    var dir = n > wb.idx ? 'next' : 'prev';
    wb.idx = n;
    paintCard(dir);
    paintBar();
    if (imm && imm.scroll && typeof imm.scroll.scrollTop === 'number') { imm.scroll.scrollTop = 0; }
    if (dir === 'next') { maybeBatchRestHint(wb, n); }
    maybeWarmNext(wb);
  }

  function finishWB() {
    var wb = S.wb;
    if (!wb) { return; }
    if (wb.mode === 'exam') { submitExam(false); return; }
    S.summary = {
      mode: wb.mode, done: wb.done, correct: wb.correct,
      reviewCount: wb.reviewCount, newCount: wb.newCount,
      planID: wb.planID || '',
      isExtraGroup: !!wb.isExtraGroup,
      /* #15 三口径里的「本场去重」：同一题回闪三次只算一道。 */
      uniqueDone: countKeys(wb.answers)
    };
    /* 计划模式收尾回到计划门户，章节/搜题/错题回到自己那一屏。 */
    if (wb.mode === 'plan') { S.tab = 'plan'; }
    exitSession(true);
  }


  /* ── 11. 题目卡片 ────────────────────────────────────────────────── */

  function activeWrap() {
    var host = imm && imm.cardHost ? imm.cardHost : document;
    var wraps = qsa('.qz-qwrap', host);
    for (var i = 0; i < wraps.length; i++) {
      if (!wraps[i].classList.contains('is-leaving')) { return wraps[i]; }
    }
    return host;
  }

  function cardScope(q) {
    return (q && q._cardEl) ? q._cardEl : activeWrap();
  }

  function relatedEnabled() {
    return !!(S.boot && S.boot.relatedNotesEnabled === true);
  }

  /* skipCurrentQuestion 把已标重复的当前题从会话队列里移除并立刻切到下一题。
     若当前正是最后一题：有 hasMore 就走续拉，没有就 finishWB()，绝不留空卡片。 */
  function skipCurrentQuestion(wb, q) {
    if (!wb || !wb.list || !q) { return; }
    var i = wb.idx;
    if (wb.list[i] !== q) {
      i = -1;
      for (var k = 0; k < wb.list.length; k++) {
        if (wb.list[k] === q) { i = k; break; }
      }
    }
    if (i < 0) { return; }
    wb.list.splice(i, 1);
    if (wb.mode !== 'plan' && num(wb.total, 0) > 0) {
      wb.total = Math.max(wb.list.length, num(wb.total, 0) - 1);
    }
    if (i < wb.idx) { wb.idx = Math.max(0, wb.idx - 1); }
    if (wb.idx > wb.list.length) { wb.idx = wb.list.length; }
    if (!wb.list.length || wb.idx >= wb.list.length) {
      if (wb.mode === 'plan') {
        if (wb.hasMore === true) {
          loadMorePlanQueue(wb, wb.idx, { q: q, idx: i });
          return;
        }
        finishWB();
        return;
      }
      if (wb.list.length < wb.total) {
        var target = wb.idx;
        fetchQuestions(wb, wb.list.length).then(function () {
          if (S.wb !== wb) { return; }
          hydrate(wb);
          if (target >= wb.list.length) { finishWB(); return; }
          wb.idx = target;
          paintCard('next');
          paintBar();
        }).catch(function (err) {
          if (S.wb !== wb) { return; }
          wb.list.splice(Math.min(i, wb.list.length), 0, q);
          wb.idx = Math.min(i, wb.list.length - 1);
          wb.total = Math.max(num(wb.total, 0), wb.list.length);
          paintCard();
          paintBar();
          toast('下一页没取到：' + (err.message || '网络异常'), true);
        });
        return;
      }
      finishWB();
      return;
    }
    paintCard('next');
    paintBar();
    if (imm && imm.scroll && typeof imm.scroll.scrollTop === 'number') { imm.scroll.scrollTop = 0; }
  }

  /* markDupAndSkip 是题卡顶部「标重复」的唯一入口：POST /meta {qid, isDup:true}，
     立即跳过并弹带「撤回」的 toast；撤回发 {qid, isDup:false}。已标重复的题再次点击可取消标记。 */
  function markDupAndSkip(q, btn) {
    var wb = S.wb;
    if (!q || !q.qid) { return; }
    if (btn) { btn.disabled = true; }
    if (num(q.isDup, 0) === 1) {
      apiPost(API + '/meta', { qid: q.qid, isDup: false }).then(function (us) {
        q.isDup = us && us.isDup !== undefined ? num(us.isDup, 0) : 0;
        if (btn) { btn.disabled = false; btn.textContent = '标重复'; btn.title = '标为重复题：立即跳过并从计划队列中排除'; }
        toast('已取消重复标记');
      }).catch(function (err) {
        if (btn) { btn.disabled = false; }
        toast('操作失败：' + (err.message || '网络异常'), true);
      });
      return;
    }
    apiPost(API + '/meta', { qid: q.qid, isDup: true }).then(function (us) {
      q.isDup = us && us.isDup !== undefined ? num(us.isDup, 1) : 1;
      toastAction('已标为重复题并跳过', '撤回', function () {
        apiPost(API + '/meta', { qid: q.qid, isDup: false }).then(function (uu) {
          q.isDup = uu && uu.isDup !== undefined ? num(uu.isDup, 0) : 0;
          toast('已撤回重复标记');
          if (S.wb && S.wb.list && S.wb.list.indexOf(q) >= 0) { paintCard(); paintBar(); }
        }).catch(function (err) {
          toast('撤回失败：' + (err.message || '网络异常'), true);
        });
      }, 10000);
      if (!wb || S.wb !== wb) { return; }
      skipCurrentQuestion(wb, q);
    }).catch(function (err) {
      if (btn) { btn.disabled = false; }
      toast('标记失败：' + (err.message || '网络异常'), true);
    });
  }

  /* restoreDupQuestion 是错题本 / 搜题行内「恢复题目」：把 is_dup 置 0。 */
  function restoreDupQuestion(q, btn, onDone) {
    if (!q || !q.qid) { return; }
    if (btn) { btn.disabled = true; }
    apiPost(API + '/meta', { qid: q.qid, isDup: false }).then(function (us) {
      q.isDup = us && us.isDup !== undefined ? num(us.isDup, 0) : 0;
      toast('已恢复题目');
      if (typeof onDone === 'function') { onDone(us); }
      refreshBoot();
    }).catch(function (err) {
      if (btn) { btn.disabled = false; }
      toast('恢复失败：' + (err.message || '网络异常'), true);
    });
  }

  function questionCard(q) {
    var wb = S.wb;
    var card = el('div', 'qz-card');
    q._cardEl = card;

    var meta = el('div', 'qz-qmeta');
    /* 院校真题库里 subjectName 就是 schoolName（学校），chapterName 就是 examYear（年份）：
       逐字相等时只留一个徽章，否则同一道题上会并排两个「新疆医科大学」和两个「2019」。 */
    var seenMeta = {};
    function badge(text) { badgeOnce(meta, seenMeta, text); }
    if (q.typeStr) { badge(q.typeStr); }
    var bankName = q.bankName || bankLabel(q.bank);
    if (bankName) { badge(bankName); }
    if (q.subjectName) { badge(q.subjectName); }
    if (q.chapterName) { badge(q.chapterName); }
    if (q.school) { badge(q.school); }
    if (q.year) { badge(q.year); }
    /* 难度是可选字段：difficulty <= 0 的题（部分自定义/佛脚题库）没有官方标注，
       这里就不印一个假的罗马数字。宁可少一个徽章，也不要一个编出来的难度。 */
    var dl = diffLabel(q.difficulty);
    if (dl) {
      var d = el('span', 'qz-badge', dl);
      d.title = dl;
      meta.appendChild(d);
    }
    if (q.dupSchoolCount > 1) {
      var dup = el('button', 'qz-badge qz-badge-btn is-hot', q.dupSchoolCount + ' 校考过');
      dup.type = 'button';
      on(dup, 'click', function () {
        var box = qs('#qz-dup', card);
        if (box) { box.hidden = !box.hidden; }
      });
      meta.appendChild(dup);
    }
    if (wb.mode === 'exam') {
      var mark = el('button', 'qz-badge qz-badge-btn' + (wb.marked[q._iid] ? ' is-warn' : ''),
        wb.marked[q._iid] ? '已标记' : '标记存疑');
      mark.type = 'button';
      on(mark, 'click', function () {
        /* 就地改：标记是读者在卷子上画的一笔，不该把整张卡重画一遍，
           否则那道题的入场动画会重跑，正在读的题干会跳一下。 */
        wb.marked[q._iid] = !wb.marked[q._iid];
        mark.textContent = wb.marked[q._iid] ? '已标记' : '标记存疑';
        mark.className = 'qz-badge qz-badge-btn' + (wb.marked[q._iid] ? ' is-warn' : '');
        paintBar();
      });
      meta.appendChild(mark);
    } else {
      var dupMarked = num(q.isDup, 0) === 1;
      var dupBtn = el('button', 'qz-badge qz-badge-btn qz-dup-btn' + (dupMarked ? ' is-warn' : ''),
        dupMarked ? '已标重复' : '标重复');
      dupBtn.type = 'button';
      dupBtn.title = dupMarked ? '再次点击取消重复标记' : '标为重复题：立即跳过并从计划队列中排除';
      on(dupBtn, 'click', function () { markDupAndSkip(q, dupBtn); });
      meta.appendChild(dupBtn);
    }
    card.appendChild(meta);

    if (q.dupSchoolCount > 1 && q.dupSchools.length) {
      var dupBox = el('div', 'qz-pool');
      dupBox.id = 'qz-dup';
      dupBox.hidden = true;
      dupBox.appendChild(el('span', 'qz-pool-h', '命题院校与年份'));
      var list = el('div');
      q.dupSchools.forEach(function (s) {
        var line = '';
        if (typeof s === 'string') { line = s; }
        else {
          line = String(pick(s, ['school', 'name'], ''));
          var y = String(pick(s, ['year'], ''));
          if (y) { line += ' · ' + y; }
        }
        if (line) { list.appendChild(el('div', null, line)); }
      });
      dupBox.appendChild(list);
      card.appendChild(dupBox);
    }

    /* 排列必须先于任何选项渲染算出来：B1 的共用备选答案与普通题的选项行共用同一套
       (permKey, round) 排列，而解析里的答案字母也要靠这两张映射表换算。 */
    applyDispMaps(q, optionRows(q));

    if (q.groupType === 'a3a4' && q.group) { card.appendChild(caseBlock(q)); }
    if (q.groupType === 'b1' && q.groupOptions.length) { card.appendChild(poolBlock(q)); }

    var stem = el('div', 'qz-qstem');
    withRichAnn(q, 'stem', function () { stem.innerHTML = rich(q.stem); });
    bindSelectionAnn(q, 'stem', stem);
    card.appendChild(stem);

    if (!isSubjective(q)) {
      card.appendChild(optionsBlock(q));
    } else {
      card.appendChild(subjectiveBlock(q));
    }

    card.appendChild(explainBlock(q));
    card.appendChild(srsBlock(q));
    if (wb.mode !== 'exam') {
      card.classList.add('has-note-trigger');
      var noteTrig = el('button', 'qz-note-trigger');
      noteTrig.type = 'button';
      noteTrig.setAttribute('aria-label', '整题笔记');
      noteTrig.title = '整题笔记';
      noteTrig.appendChild(iconSpan('pencil', 'qz-note-trigger-ico'));
      noteTrig.appendChild(el('span', 'qz-note-trigger-t', '笔记'));
      var noteDot = el('span', 'qz-note-trigger-dot');
      noteDot.hidden = true;
      noteTrig.appendChild(noteDot);
      on(noteTrig, 'click', function () { openStickyNote(q, { mode: 'note' }); });
      card.appendChild(noteTrig);
      syncNoteTrigger(q);
    }

    if (relatedEnabled()) {
      var rel = el('div', 'qz-rel');
      rel.id = 'qz-rel';
      rel.hidden = true;
      card.appendChild(rel);
    }
    return card;
  }

  /* 共用病例是 A3/A4 的题干。它吸顶（.qz-case 是 position:sticky），
     因为同一组的三问共用它，读者读到第三问时不该已经忘了病例。 */
  function caseBlock(q) {
    var box = el('div', 'qz-case');
    var h = el('button', 'qz-case-h');
    h.type = 'button';
    var open = S.open['case:' + q.qid] !== false;
    h.setAttribute('aria-expanded', open ? 'true' : 'false');
    h.appendChild(iconSpan('caret', 'qz-caret'));
    var label = '共用病例';
    if (q.groupIndex && q.groupTotal) {
      label += ' · 第 ' + q.groupIndex + '/' + q.groupTotal + ' 问';
    }
    h.appendChild(el('span', null, label));
    box.appendChild(h);

    var body = el('div', 'qz-case-b');
    withRichAnn(q, 'case', function () { body.innerHTML = rich(q.group); });
    bindSelectionAnn(q, 'case', body);
    body.hidden = !open;
    box.appendChild(body);

    on(h, 'click', function () {
      var now = body.hidden;
      body.hidden = !now;
      S.open['case:' + q.qid] = now;
      h.setAttribute('aria-expanded', now ? 'true' : 'false');
    });
    return box;
  }

  function poolBlock(q) {
    var box = el('div', 'qz-pool');
    box.appendChild(el('span', 'qz-pool-h', '共用备选答案'));
    var ol = el('ol');
    var rows = optionRows(q);
    for (var i = 0; i < rows.length; i++) {
      var li = el('li');
      li.appendChild(el('span', 'qz-k', rows[i].dispKey + '. '));
      li.appendChild(document.createTextNode(rows[i].text));
      ol.appendChild(li);
    }
    box.appendChild(ol);
    return box;
  }

  /* ── 选项排列：真正重排字母 ────────────────────────────────────────
     上一版打乱的是数组顺序，却把每个选项原来的字母一起搬走，于是画面上出现
     「C. 牙釉质 / A. 牙本质」这种顺序——字母成了标签而不是位置。这一版反过来：
     画面上第 i 行永远显示字母 A+i，文本来自洗牌后的选项，字母跟着位置走。

     排列必须确定：同一道题在同一次会话的同一轮里永远得到同一个顺序，否则收起再展开
     解析、服务端回包后重绘，选项都会跳一次位置。种子是
     permKey + 会话种子 + 回闪轮次，经 FNV-1a 后驱动一个线性同余发生器。 */
  function fnv1a(str) {
    var h = 0x811c9dc5;
    var s = String(str == null ? '' : str);
    for (var i = 0; i < s.length; i++) {
      h ^= s.charCodeAt(i);
      h = (h + ((h << 1) + (h << 4) + (h << 7) + (h << 8) + (h << 24))) >>> 0;
    }
    return h >>> 0;
  }

  /* hasOrderSensitiveOptions 识别「选项文本自己引用了选项位置」的题。
     这类题的答案就是它的编号：「以上均对」「A 和 C 都正确」「BCD 全错」——
     把选项洗一遍，题干里那句判断就变成假的，读者再怎么推理也做不对。
     正则只认真正带批注的说法，不碰专业术语（维生素C / B 超 / C 型题 / III 类 / A 组）。 */
  var ORDER_SENSITIVE_RE = /(以上|上述|下面?|前[两三四五二]?[项个]?|其余|所有选项).*(均|都|全|各)?(对|错|是|否|正确|错误|不对|不是|符合|一致|成立|除外)|选项\s*[A-E]|[A-E]\s*[和与及+、\/]\s*[A-E].*(?:均|都|全|对|错|正确|错误|是)|^[A-E]{2,}(?:均|都)?(?:对|错|正确|错误)?$/i;

  function hasOrderSensitiveOptions(q) {
    if (!q) { return false; }
    if (q._orderSensitive !== undefined) { return !!q._orderSensitive; }
    var lists = [arr(q && q.optionList), arr(q && q.groupOptions)];
    for (var i = 0; i < lists.length; i++) {
      for (var j = 0; j < lists[i].length; j++) {
        var text = String((lists[i][j] && lists[i][j].text) || '').trim();
        if (text && ORDER_SENSITIVE_RE.test(text)) { q._orderSensitive = true; return true; }
      }
    }
    q._orderSensitive = false;
    return false;
  }

  /* permOn：背诵模式下选项就是答案，重排只会让人找不到；判断题只有「对 / 错」两项，
     换位置没有任何意义；自指题（选项文本引用了选项位置）更不能洗——
     它的答案就是编号。除此之外，回闪题由「回闪选项乱序」控制，首次作答由「选项乱序」控制。 */
  function permOn(q) {
    if (S.recite) { return false; }
    if (String(q.typeStr || '').indexOf('判断') >= 0) { return false; }
    if (hasOrderSensitiveOptions(q)) { return false; }
    if (q._isFlashback) { return S.prefs.shuffleFlashback !== false; }
    return !!S.prefs.shuffleOptions;
  }

  function permIndexes(q, n) {
    var idx = [];
    for (var i = 0; i < n; i++) { idx.push(i); }
    if (!permOn(q) || n < 2) { return idx; }
    var wb = S.wb;
    var permKey = String((q.group && q.group.groupKey) || q.groupKey || q.qid);
    var round = num(q._flashRound, 0);
    var cacheKey = permKey + '#' + round;
    if (wb && wb.optPerm && wb.optPerm[cacheKey]) { return wb.optPerm[cacheKey]; }
    var seed = permKey + '|' + (wb && wb.sessionSeed ? wb.sessionSeed : '') + '|' + round;
    var state = fnv1a(seed) || 1;
    for (var j = n - 1; j > 0; j--) {
      state = (state * 1664525 + 1013904223) >>> 0;
      var k = state % (j + 1);
      var t = idx[j];
      idx[j] = idx[k];
      idx[k] = t;
    }
    if (wb && wb.optPerm) { wb.optPerm[cacheKey] = idx; }
    return idx;
  }

  /* optionRows 返回画面上从上到下的选项行：dispKey 是这一行显示的字母，
     origKey 是题库里的原始字母，text 是选项文本。B1 的共用备选答案与普通题的选项
     走同一套排列，因此「A–E 五个备选答案」与下面的按钮永远对得上。 */
  function optionRows(q) {
    var src = (q.groupType === 'b1' && q.groupOptions.length) ? q.groupOptions : arr(q.optionList);
    var cacheKey = String(num(q._flashRound, 0)) + '|' + (S.recite ? 1 : 0) + '|' +
      (S.prefs.shuffleOptions ? 1 : 0) + '|' + (S.prefs.shuffleFlashback !== false ? 1 : 0) + '|' +
      (S.wb && S.wb.sessionSeed ? S.wb.sessionSeed : '') + '|' + src.length;
    if (q._optRowsKey === cacheKey && q._optRowsCache) { return q._optRowsCache; }
    var idx = permIndexes(q, src.length);
    var rows = [];
    for (var i = 0; i < idx.length; i++) {
      var op = src[idx[i]] || {};
      rows.push({
        dispKey: String.fromCharCode(65 + i),
        origKey: String(op.key || String.fromCharCode(65 + idx[i])),
        text: String(op.text == null ? '' : op.text)
      });
    }
    q._optRowsKey = cacheKey;
    q._optRowsCache = rows;
    return rows;
  }

  /* applyDispMaps 把「显示字母」与「原始字母」两张对照表记在题上。
     判分、高亮与解析里的答案字母全部经由它们换算，读者因此不会看到
     「选项是 C，答案却写 A」这种错位。未启用重排时两张表都是恒等映射。 */
  function applyDispMaps(q, rows) {
    var toOrig = {}, toDisp = {};
    for (var i = 0; i < rows.length; i++) {
      toOrig[rows[i].dispKey] = rows[i].origKey;
      toDisp[rows[i].origKey] = rows[i].dispKey;
    }
    q._dispToOrig = toOrig;
    q._origToDisp = toDisp;
  }

  /* dispLetters 把题库里的原始答案字母翻译成屏幕上当前显示的字母。 */
  function dispLetters(q, orig) {
    var map = q._origToDisp || {};
    var t = String(orig == null ? '' : orig);
    var out = '';
    for (var i = 0; i < t.length; i++) {
      var c = t.charAt(i);
      out += (map[c] || c);
    }
    return out;
  }

  /* lettersRemapped 回答「这道题这一次真的重排了吗」。
     没重排时解析里的字母本来就是对的，一个字也不该改。 */
  function lettersRemapped(q) {
    var map = (q && q._origToDisp) || {};
    for (var k in map) {
      if (Object.prototype.hasOwnProperty.call(map, k) && map[k] !== k) { return true; }
    }
    return false;
  }

  /* 解析里的括号批注：（C错）、（A 对，因为…）、（B 为本题正确答案）。 */
  var EXPLAIN_PAREN_REF = /([（(]\s*)([A-E]{1,5})(\s*(?:对|错|正确|错误|均对|均错|为本题正确答案|(?:对|错)[，,][^）)]{0,24})\s*[）)])/g;
  /* 独立选项评注：C 项正确 / D 选项错误 / A 为本题正确答案。 */
  var EXPLAIN_PLAIN_REF = /(^|[^\w\u4e00-\u9fa5A-Za-z])([A-E]{1,5})(\s*(?:为本题正确答案|项正确|项错误|选项正确|选项错误))/g;

  /* translateExplainLetters 把原卷解析里的选项字母换算成当前屏幕上的字母。
     只在真的发生了重排时动手（否则一个字也不改），且只认「明确带批注」的写法：
     维生素C、C 型题、B 超、III 类、A 组这些专业术语必须原封不动。 */
  function translateExplainLetters(html, q) {
    var src = String(html == null ? '' : html);
    if (!src || !lettersRemapped(q)) { return src; }
    function mark(orig) {
      var next = letters(dispLetters(q, orig));
      if (!next || next === orig) { return null; }
      return '<mark class="qz-mapped-ref" data-orig="' + orig + '" title="已按乱序换算（原卷为 ' +
        orig + '）">' + next + '</mark>';
    }
    src = src.replace(EXPLAIN_PAREN_REF, function (all, open, orig, tail) {
      var m = mark(orig);
      return m ? (open + m + tail) : all;
    });
    src = src.replace(EXPLAIN_PLAIN_REF, function (all, lead, orig, tail) {
      var m = mark(orig);
      return m ? (lead + m + tail) : all;
    });
    return src;
  }

  /* explainMapTip 是解析卡片顶部那句安静的小标徽：只确实重排时出现。 */
  function explainMapTip(q) {
    if (!lettersRemapped(q)) { return null; }
    var tip = el('div', 'qz-explain-map-tip', '已按当前乱序画面换算字母');
    tip.title = '解析里的选项字母已按本题当前显示顺序换算，原卷字母保留在悬停提示里';
    return tip;
  }

  function optionState(q, letter) {
    var want = letters(q.correctAnswer || q.answer);
    var got = letters(q.userChoice || '');
    if (S.recite && !q.answered) {
      return want.indexOf(letter) >= 0 ? 'ok' : 'dim';
    }
    if (!q.answered) {
      if (q.pending && q.pending.indexOf(letter) >= 0) { return 'sel'; }
      return '';
    }
    if (want.indexOf(letter) >= 0) {
      return got.indexOf(letter) >= 0 ? 'ok' : 'miss';
    }
    if (got.indexOf(letter) >= 0) { return 'bad'; }
    return 'dim';
  }

  function optionsBlock(q) {
    var opts = el('div', 'qz-opts');
    var rows = optionRows(q);
    if (!rows.length) {
      opts.appendChild(el('div', 'qz-note', '这道题没有选项。'));
      return opts;
    }
    var canExclude = excludeOn(q);
    rows.forEach(function (row) {
      /* 每一行是一个 .qz-opt-row：左边是选项本体（.qz-opt，带 data-letter），
         右边是排除键。两者是兄弟而不是父子——把按钮嵌在按钮里是无效标记，
         而排除键必须能独立接收点击，不能顺手把答案选中。 */
      var line = el('div', 'qz-opt-row');
      var b = el('button', 'qz-opt');
      b.type = 'button';
      /* data-letter 是这一行显示的字母，data-orig 是它对应的题库原始字母：
         前者只用于显示与键盘快捷键，后者才是判分与提交的依据。 */
      b.setAttribute('data-letter', row.dispKey);
      b.setAttribute('data-orig', row.origKey);
      var st = optionState(q, row.origKey);
      if (st) { b.setAttribute('data-state', st); }
      if (q.answered || S.recite) { b.disabled = true; }
      b.appendChild(el('span', 'qz-k', row.dispKey + '.'));
      b.appendChild(el('span', 'qz-ot', row.text));
      on(b, 'click', function (e) { pickOption(q, row.dispKey, b, e); });
      line.appendChild(b);

      if (canExclude) {
        var x = el('button', 'qz-opt-x');
        x.type = 'button';
        x.setAttribute('aria-label', '排除 ' + row.dispKey);
        x.setAttribute('aria-pressed', 'false');
        x.appendChild(iconSpan('close', 'qz-opt-x-ico'));
        on(x, 'click', function (e) {
          if (e && e.stopPropagation) { e.stopPropagation(); }
          if (e && e.preventDefault) { e.preventDefault(); }
          toggleExclude(q, row.origKey, row.dispKey);
        });
        line.appendChild(x);
        bindLongPress(b, q, row);
      }
      opts.appendChild(line);
    });
    applyExcludeStates(q, opts);
    return opts;
  }

  /* excludeOn 是排除交互的题型门控（A2）：
       · 判断题只有「对 / 错」两项，划掉一个等于替读者答题；
       · 背诵模式下选项就是答案，排除态会与「正确答案高亮」打架；
       · 少于三个选项时，排除掉一个就只剩一个，同样没有信息量。
     单选、多选、X 型、C 型都开——它们都有真实的干扰项可排。 */
  function excludeOn(q) {
    if (!q || S.recite) { return false; }
    if (isSubjective(q) || isJudge(q)) { return false; }
    return optionRows(q).length >= 3;
  }

  function excludedOn(q, origKey) {
    return !!(q && q._excluded && q._excluded[String(origKey)]);
  }

  /* recordExclude 记下一次排除/恢复。opt 是题库原始字母，disp 是它此刻在屏幕上的字母：
     选项被重排过时两者不同，而服务端只认前者。 */
  function recordExclude(q, opt, disp, act) {
    q._exTrace = q._exTrace || [];
    q._exTrace.push({ opt: String(opt), disp: String(disp), t: activeElapsed(q), act: act });
  }

  function toggleExclude(q, origKey, dispKey) {
    if (!excludeOn(q) || q.answered) { return; }
    q._excluded = q._excluded || {};
    var key = String(origKey);
    var now = !q._excluded[key];
    if (now) { q._excluded[key] = true; } else { delete q._excluded[key]; }
    recordExclude(q, key, dispKey, now ? 'ex' : 'in');
    applyExcludeStates(q);
    /* 轻微震动是「长按生效了」的唯一非视觉反馈；不可用时静默降级。 */
    if (now && typeof navigator !== 'undefined' && navigator && typeof navigator.vibrate === 'function') {
      try { navigator.vibrate(12); } catch (e) {}
    }
  }

  /* applyExcludeStates 就地改排除态。host 可选：optionsBlock 在节点还没挂上文档时
     就要把「这一项已被划掉」画出来，因此它传自己那棵子树，而不是让这里去查整页。 */
  function applyExcludeStates(q, host) {
    var scope = host || cardScope(q);
    var nodes = qsa('.qz-opt', scope);
    for (var i = 0; i < nodes.length; i++) {
      var orig = nodes[i].getAttribute('data-orig') || '';
      if (excludedOn(q, orig)) { nodes[i].classList.add('is-excluded'); }
      else { nodes[i].classList.remove('is-excluded'); }
    }
    var xs = qsa('.qz-opt-x', scope);
    for (var j = 0; j < xs.length; j++) {
      var row = xs[j].parentNode;
      var opt = row && row.querySelector ? row.querySelector('.qz-opt') : null;
      var on = opt ? excludedOn(q, opt.getAttribute('data-orig') || '') : false;
      if (on) { xs[j].classList.add('is-on'); xs[j].setAttribute('aria-pressed', 'true'); }
      else { xs[j].classList.remove('is-on'); xs[j].setAttribute('aria-pressed', 'false'); }
      xs[j].disabled = !!q.answered;
    }
  }

  /* bindLongPress 是移动端的 280ms 长按排除。
     它只负责在命中选项时起一个计时器：位移超过 12px（也就是一次滑动翻题）或手指抬起，
     计时器立刻拆掉，因此它与 bindSwipe 的左右滑切题互不干扰。
     长按真的触发之后记一个 400ms 的标记，紧接着的那一次 click 被吞掉——
     否则「长按排除」会顺手把答案也选中。 */
  function bindLongPress(node, q, row) {
    var timer = 0, x0 = 0, y0 = 0;
    function stop() {
      if (timer) { clearTimeout(timer); timer = 0; }
    }
    on(node, 'touchstart', function (e) {
      if (!excludeOn(q) || q.answered) { return; }
      if (!e.touches || e.touches.length !== 1) { return; }
      x0 = e.touches[0].clientX;
      y0 = e.touches[0].clientY;
      stop();
      timer = setTimeout(function () {
        timer = 0;
        q._lpFired = true;
        setTimeout(function () { q._lpFired = false; }, 400);
        toggleExclude(q, row.origKey, row.dispKey);
      }, 280);
    }, { passive: true });
    on(node, 'touchmove', function (e) {
      if (!timer) { return; }
      var t = e.touches && e.touches[0];
      if (!t) { stop(); return; }
      if (Math.abs(t.clientX - x0) > 12 || Math.abs(t.clientY - y0) > 12) { stop(); }
    }, { passive: true });
    on(node, 'touchend', stop, { passive: true });
    on(node, 'touchcancel', stop, { passive: true });
  }

  /* 就地重画选项的对错态。这是「乐观反馈」的另一半：服务端回来时如果判得不一样，
     这里再把颜色改过来——而不是整张卡重建，把读者正在读的那一行抽走。 */
  function applyOptionStates(q) {
    var scope = cardScope(q);
    var nodes = qsa('.qz-opt', scope);
    for (var i = 0; i < nodes.length; i++) {
      var orig = nodes[i].getAttribute('data-orig') || nodes[i].getAttribute('data-letter') || '';
      var st = optionState(q, orig);
      if (st) { nodes[i].setAttribute('data-state', st); }
      else { nodes[i].removeAttribute('data-state'); }
      if (q.answered || S.recite) { nodes[i].disabled = true; }
    }
    applyExcludeStates(q, scope);
  }


  /* ── 11.1 主观题草稿 ────────────────────────────────────────────── */

  function subjectiveBlock(q) {
    var wb = S.wb;
    var box = el('div');
    var draftKey = 'sub:' + q.qid;
    var wrap = el('div', 'qz-draft');
    var h = el('div', 'qz-draft-h');
    h.appendChild(document.createTextNode('自测草稿（只存在这台设备上）'));
    wrap.appendChild(h);
    var ta = el('textarea', 'qz-textarea');
    ta.placeholder = '先写下你的要点，再展开参考答案对照。';
    ta.value = (wb.drafts[draftKey] || readDraft(q.qid) || '');
    on(ta, 'input', function () {
      wb.drafts[draftKey] = ta.value;
      saveDraft(q.qid, ta.value);
    });
    wrap.appendChild(ta);
    box.appendChild(wrap);

    if (wb.mode === 'exam') {
      box.appendChild(el('p', 'qz-sub',
        '考场模式不判主观题。交卷后可以在成绩报告里按题型回顾。'));
    }
    return box;
  }

  function readDraft(qid) {
    try {
      var raw = localStorage.getItem(DRAFT_KEY);
      if (!raw) { return ''; }
      var m = JSON.parse(raw);
      return m && m[qid] ? String(m[qid]) : '';
    } catch (e) { return ''; }
  }
  function saveDraft(qid, text) {
    try {
      var raw = localStorage.getItem(DRAFT_KEY);
      var m = raw ? JSON.parse(raw) : {};
      if (!m || typeof m !== 'object') { m = {}; }
      if (text) { m[qid] = text; } else { delete m[qid]; }
      var keys = Object.keys(m);
      if (keys.length > 200) { delete m[keys[0]]; }
      localStorage.setItem(DRAFT_KEY, JSON.stringify(m));
    } catch (e) {}
  }

  /* ── 11.2 解析手风琴 ──────────────────────────────────────────────
     .qz-fold 是 grid-template-rows 从 0fr 到 1fr + opacity。展开只加 .is-open，
     节点本身不动，于是它真的会「长出来」，而不是硬弹一下。
     内容只在展开时填：未作答的题不该把答案先写进 DOM。 */

  function explainOpen(q) {
    var wb = S.wb;
    if (!wb || wb.mode === 'exam') { return false; }
    if (S.recite) { return true; }
    if (q._open !== undefined) { return !!q._open; }
    return (!!q.answered || !!q.revealed) && S.prefs.autoExpandExplain !== false;
  }

  function foldInner(q) {
    var inner = el('div');
    var tip = explainMapTip(q);
    if (tip) { inner.appendChild(tip); }

    var sec = el('div', 'qz-explain-sec is-ans');
    sec.appendChild(el('span', 'qz-explain-h', '答案与解析'));
    if (isSubjective(q)) {
      sec.appendChild(el('p', 'qz-ansline', '参考答案'));
      var ansBody = el('div');
      ansBody.innerHTML = rich(q.answer || '（题库没有附参考答案）');
      sec.appendChild(ansBody);
      if (q.explain) {
        var exBody = el('div', 'qz-explain-ann');
        withRichAnn(q, 'explain', function () {
          exBody.innerHTML = translateExplainLetters(rich(q.explain), q);
        });
        bindSelectionAnn(q, 'explain', exBody);
        sec.appendChild(exBody);
      }
    } else {
      var want = letters(q.correctAnswer || q.answer);
      if (want) {
        /* 答案字母必须换算成屏幕上当前显示的字母：选项被重排后，原始答案 AB 在画面上
           可能是 CD，直接印原始字母会让读者在选项里找不到它。 */
        var line = el('p', 'qz-ansline' +
          (q.answered ? (q.correct ? ' is-ok' : ' is-bad') : ''), '答案：' + dispLetters(q, want));
        sec.appendChild(line);
      }
      if (q._selfAction === 'dont_know') {
        sec.appendChild(el('p', 'qz-dim', '已标记为不会，已记入错题本'));
      } else if (q._selfAction === 'partial') {
        sec.appendChild(el('p', 'qz-dim', '已标记为部分会'));
      } else if (q.answered && q.userChoice) {
        var mine = letters(q.userChoice);
        if (mine && mine !== want) { sec.appendChild(el('p', 'qz-dim', '你的选择：' + dispLetters(q, mine))); }
      }
      if (q.explain) {
        var body = el('div', 'qz-explain-ann');
        withRichAnn(q, 'explain', function () {
          body.innerHTML = translateExplainLetters(rich(q.explain), q);
        });
        bindSelectionAnn(q, 'explain', body);
        sec.appendChild(body);
      } else if (!want) {
        sec.appendChild(el('p', 'qz-dim', '这道题没有附解析。'));
      }
    }
    inner.appendChild(sec);

    if (q.textbook) {
      var tb = el('div', 'qz-explain-sec');
      tb.appendChild(el('span', 'qz-explain-h', '教材考点还原'));
      var tbb = el('div');
      tbb.innerHTML = translateExplainLetters(rich(q.textbook), q);
      tb.appendChild(tbb);
      inner.appendChild(tb);
    }
    if (q.outline) {
      var ol = el('div', 'qz-explain-sec');
      ol.appendChild(el('span', 'qz-explain-h', '考试大纲'));
      var olb = el('div');
      olb.innerHTML = translateExplainLetters(rich(q.outline), q);
      ol.appendChild(olb);
      inner.appendChild(ol);
    }
    /* #2 题目纠错入口 + AI 深度讲解：解析区尾部两枚轻量软键。 */
    var fbActs = el('div', 'qz-fb-acts');
    var aiBtn = el('button', 'qz-btn is-sm is-soft qz-ai-explain-btn' +
      (q._aiExplain && q._aiExplain.content ? ' is-cached' : ''), 'AI 深度讲解');
    aiBtn.type = 'button';
    on(aiBtn, 'click', function () { openAIExplain(q, aiBtn); });
    fbActs.appendChild(aiBtn);
    var fbBtn = el('button', 'qz-btn is-sm is-soft qz-fb-btn', '纠错');
    fbBtn.type = 'button';
    on(fbBtn, 'click', function () { openFeedbackDialog(q); });
    fbActs.appendChild(fbBtn);
    inner.appendChild(fbActs);

    var aiSec = el('div', 'qz-explain-sec qz-ai-explain-sec');
    aiSec.hidden = !(q._aiExplain && q._aiExplain.content);
    aiSec.appendChild(el('span', 'qz-explain-h', 'AI 深度讲解'));
    var aiMeta = el('div', 'qz-ai-explain-meta');
    var aiBody = el('div', 'qz-ai-explain-body');
    if (q._aiExplain && q._aiExplain.content) {
      if (q._aiExplain.verified) { aiMeta.appendChild(el('span', 'qz-badge is-ok', '已自验证')); }
      if (q._aiExplain.cached) { aiMeta.appendChild(el('span', 'qz-badge', '共享缓存')); }
      if (q._aiExplain.model) { aiMeta.appendChild(el('span', 'qz-dim', String(q._aiExplain.model))); }
      aiBody.innerHTML = renderAIExplainHTML(q._aiExplain.content, q);
    }
    aiSec.appendChild(aiMeta);
    aiSec.appendChild(aiBody);
    inner.appendChild(aiSec);
    return inner;
  }

  /* renderAIExplainHTML 渲染共享 AI 深度讲解：先按 GFM 排版并转义，再用
     translateExplainLetters 还原乱序选项字母，最后把 {{OPT:X}} 占位符换算到当前屏幕字母。
     先换算裸字母、后换算占位符，避免占位符换算后的显示字母被二次映射。 */
  function renderAIExplainHTML(text, q) {
    var raw = String(text == null ? '' : text);
    if (!raw) { return ''; }
    var html = mdBody(raw, null, false);
    html = translateExplainLetters(html, q);
    html = resolveOptTokens(html, q);
    return html;
  }

  function aiExplainHosts(q) {
    var scope = cardScope(q);
    return {
      sec: qs('.qz-ai-explain-sec', scope),
      meta: qs('.qz-ai-explain-meta', scope),
      body: qs('.qz-ai-explain-body', scope)
    };
  }

  function paintAIExplain(q) {
    var hosts = aiExplainHosts(q);
    if (!hosts.sec || !hosts.body) { return; }
    var ai = q && q._aiExplain ? q._aiExplain : null;
    if (!ai || !ai.content) { hosts.sec.hidden = true; return; }
    hosts.sec.hidden = false;
    if (hosts.meta) {
      clear(hosts.meta);
      if (ai.verified) { hosts.meta.appendChild(el('span', 'qz-badge is-ok', '已自验证')); }
      if (ai.cached) { hosts.meta.appendChild(el('span', 'qz-badge', '共享缓存')); }
      if (ai.model) { hosts.meta.appendChild(el('span', 'qz-dim', String(ai.model))); }
    }
    hosts.body.innerHTML = renderAIExplainHTML(ai.content, q);
  }

  function streamAIExplain(q, btn) {
    if (window.__qzGuestBlocked && window.__qzGuestBlocked('ai-explain')) { return; }
    if (!q || !q.qid || q._aiExplainBusy) { return; }
    var hosts = aiExplainHosts(q);
    if (!hosts.sec || !hosts.body) { return; }
    q._aiExplainBusy = true;
    if (btn) { btn.disabled = true; }
    hosts.sec.hidden = false;
    clear(hosts.body);
    loading(hosts.body, '正在生成 AI 深度讲解');
    if (hosts.meta) {
      clear(hosts.meta);
      hosts.meta.appendChild(el('span', 'qz-dim', '正在生成…'));
    }
    var qid = q.qid;
    var raw = '';
    var gotDone = false;
    function applyContent(text) {
      var h = aiExplainHosts(q);
      if (!h.sec || !h.body) { return; }
      h.sec.hidden = false;
      h.body.innerHTML = renderAIExplainHTML(text, q);
    }
    function finishAI(resp) {
      q._aiExplainBusy = false;
      if (btn) { btn.disabled = false; btn.classList.add('is-cached'); }
      var content = String((resp && resp.content) || raw || '');
      q._aiExplain = {
        content: content,
        verified: !!(resp && resp.verified),
        cached: !!(resp && resp.cached),
        model: String((resp && resp.model) || '')
      };
      q.hasAiExplain = true;
      paintAIExplain(q);
    }
    function failAI(err) {
      q._aiExplainBusy = false;
      if (btn) { btn.disabled = false; }
      var h = aiExplainHosts(q);
      if (h.body) {
        clear(h.body);
        h.body.appendChild(el('p', 'qz-dim',
          'AI 讲解生成失败：' + ((err && err.message) || '网络异常')));
      }
      toast('AI 讲解生成失败：' + ((err && err.message) || '网络异常'), true);
    }
    fetch(API + '/questions/ai-explain?stream=1', {
      method: 'POST',
      credentials: 'same-origin',
      headers: {
        'Content-Type': 'application/json',
        'Accept': 'text/event-stream'
      },
      body: JSON.stringify({ qid: qid })
    }).then(function (res) {
      var ct = (res.headers && res.headers.get && res.headers.get('content-type')) || '';
      if (!res.ok) {
        if (ct.indexOf('application/json') >= 0 && res.json) {
          return res.json().then(function (d) {
            throw new Error((d && (d.error || d.message)) || ('HTTP ' + res.status));
          });
        }
        throw new Error('HTTP ' + res.status);
      }
      if (ct.indexOf('text/event-stream') >= 0) {
        function handleEvent(ev) {
          if (!ev) { return; }
          var t = ev.type || ev.event || '';
          if (t === 'stage') {
            var stxt = String(ev.stage || ev.text || '').trim();
            if (stxt && hosts.meta) {
              clear(hosts.meta);
              hosts.meta.appendChild(el('span', 'qz-dim', stxt));
            }
            return;
          }
          if (t === 'delta' || t === 'answer' || t === 'content') {
            var chunk = String(ev.text || ev.delta || '');
            if (chunk) { raw += chunk; applyContent(raw); }
            return;
          }
          if (t === 'error') {
            throw new Error(ev.message || ev.error || '生成失败');
          }
          if (t === 'done') {
            gotDone = true;
            var resp = ev.resp || ev.response || ev.data || ev;
            var content = String((resp && resp.content) || raw || '');
            if (content && content !== raw) { raw = content; applyContent(raw); }
            finishAI(resp);
          }
        }
        function processFrames(buf, flushAll) {
          var normalized = String(buf || '').replace(/\r\n/g, '\n');
          var parts = normalized.split('\n\n');
          var rest = flushAll ? '' : parts.pop();
          for (var i = 0; i < parts.length; i++) {
            var lines = parts[i].split('\n');
            var dataLines = [];
            for (var j = 0; j < lines.length; j++) {
              var ln = lines[j].trim();
              if (ln.indexOf('data:') === 0) { dataLines.push(ln.slice(5).trim()); }
            }
            if (!dataLines.length) { continue; }
            var payloadStr = dataLines.join('\n');
            if (payloadStr === '[DONE]') { continue; }
            var ev = null;
            try { ev = JSON.parse(payloadStr); } catch (e) { ev = null; }
            if (ev) { handleEvent(ev); }
          }
          return rest;
        }
        function finalizeStream() {
          if (!gotDone) {
            if (raw) { finishAI({ content: raw }); }
            else { throw new Error('流式响应提前结束'); }
          }
        }
        if (res.body && typeof res.body.getReader === 'function') {
          var reader = res.body.getReader();
          var dec = (typeof TextDecoder !== 'undefined') ? new TextDecoder('utf-8') : null;
          var buf = '';
          return (function pump() {
            return reader.read().then(function (r) {
              if (r && !r.done && r.value !== undefined) {
                var chunkStr = typeof r.value === 'string'
                  ? r.value
                  : (dec ? dec.decode(r.value, { stream: true }) : String(r.value));
                buf += chunkStr;
                buf = processFrames(buf, false);
                return pump();
              }
              if (dec) { buf += dec.decode(); }
              processFrames(buf, true);
              finalizeStream();
            });
          })();
        }
        if (typeof res.text === 'function') {
          return res.text().then(function (txt) {
            processFrames(txt, true);
            finalizeStream();
          });
        }
      }
      return res.json().then(function (r) { finishAI(r); });
    }).catch(failAI);
  }

  /* openAIExplain 先 GET 查共享缓存；命中零等待直接渲染，未命中才经 guardAITip
     进入流式生成（POST ?stream=1）。 */
  function openAIExplain(q, btn) {
    if (!q || !q.qid) { return; }
    if (q._aiExplain && q._aiExplain.content) {
      paintAIExplain(q);
      return;
    }
    if (q._aiExplainBusy) { return; }
    if (btn) { btn.disabled = true; }
    var hosts = aiExplainHosts(q);
    if (hosts.sec) { hosts.sec.hidden = false; }
    if (hosts.meta) {
      clear(hosts.meta);
      hosts.meta.appendChild(el('span', 'qz-dim', '正在查询共享讲解缓存…'));
    }
    apiGet(API + '/questions/ai-explain?qid=' + encodeURIComponent(q.qid)).then(function (r) {
      if (btn) { btn.disabled = false; }
      if (r && r.cached === true && r.content) {
        q._aiExplain = {
          content: String(r.content),
          verified: !!r.verified,
          cached: true,
          model: String(r.model || '')
        };
        q.hasAiExplain = true;
        if (btn) { btn.classList.add('is-cached'); }
        paintAIExplain(q);
        return;
      }
      guardAITip(function () { streamAIExplain(q, btn); });
    }).catch(function (err) {
      if (btn) { btn.disabled = false; }
      toast('查询 AI 讲解失败：' + (err.message || '网络异常'), true);
    });
  }

  /* diagEligible 是第二层 AI 的可见条件：这次作答 correct === false、
     读者自己按了「运气好」（蒙对）或「没把握」（只对一半），或者主观题自评 <= 3。
     干净答对没有错因可诊断，服务端也会以 400 拒绝这类请求，因此按钮根本不该出现。 */
  function diagEligible(q) {
    if (!q || !q.answered) { return false; }
    if (q._selfAction === 'dont_know' || q._selfAction === 'partial') { return true; }
    if (q._guess) { return true; }
    var self = num(q._selfRating, 0);
    if (self > 0 && self <= 3) { return true; }
    return q.correct === false;
  }

  /* paintDiagnosis 画一次诊断。命中「二选一惜败」时首屏是 1v1 鉴别对比：
     读者已经排掉了其余所有干扰项，只在最后两项之间失手——这时候给他一段完整解析
     等于让他重读一遍自己已经会的东西。其余选项的常规解析折叠在下面，随时可展开。 */
  /* resolveOptTokens 把 AI 正文里的 {{OPT:C}} 占位符换成当前屏幕上的字母。
     后端只存原卷字母，读者看到的却是洗过的画面：不换算，诊断里会指着 A 说 C。
     流式时一个占位符可能横跨两个 chunk，因此结尾那半截 {{OPT: 先摘掉，
     等下一个 chunk 补齐再画——绝不能把半截 {{ 切进 DOM。 */
  function resolveOptTokens(text, q) {
    var t = String(text == null ? '' : text);
    if (!t) { return t; }
    t = t.replace(/\{\{\s*OPT\s*:\s*([A-Ea-e,\s]+)\s*\}\}/g, function (all, raw) {
      var up = String(raw).toUpperCase().replace(/[^A-E]/g, '');
      return up ? letters(dispLetters(q, up)) : '';
    });
    /* 结尾那半截占位符先摘掉等下一个 chunk：单个花括号或 {{OPT:A 都可能正好断在边界上，
       半个花括号一旦进了 DOM 就是一个永远补不回来的字符。 */
    return t.replace(/\{(?:\{\s*O(?:P(?:T)?)?(?::[A-Ea-e,\s]*)?)?$/, '');
  }

  function paintDiagnosis(q, body, diagOverride) {
    var d = diagOverride || q._diag || {};
    clear(body);
    if (d.isTwoChoiceMiss) {
      var duel = el('div', 'qz-diag-1v1');
      duel.appendChild(duelSide(q, '你选的', d.confusedChoice, 'is-bad'));
      duel.appendChild(el('span', 'qz-diag-vs', '对'));
      duel.appendChild(duelSide(q, '正确答案', d.correctChoice, 'is-ok'));
      body.appendChild(duel);
    }
    var text = el('div', 'qz-diag-text');
    text.innerHTML = richDoc(resolveOptTokens(String(d.content || ''), q));
    body.appendChild(text);
    if (arr(d.features).length) {
      var feats = el('div', 'qz-diag-feats');
      arr(d.features).forEach(function (f) {
        feats.appendChild(el('span', 'qz-diag-feat', resolveOptTokens(String(f), q)));
      });
      body.appendChild(feats);
    }
    var rest = q.explain || q.textbook || '';
    if (d.isTwoChoiceMiss && rest) { body.appendChild(diagFold(rest, q)); }
  }

  function duelSide(q, label, letter, cls) {
    var side = el('div', 'qz-diag-side ' + cls);
    side.appendChild(el('span', 'qz-diag-side-l', label));
    var key = String(letter || '');
    side.appendChild(el('span', 'qz-diag-side-k', key ? dispLetters(q, key) : '—'));
    var text = optionText(q, key);
    if (text) { side.appendChild(el('span', 'qz-diag-side-t', text)); }
    return side;
  }

  /* optionText 按题库原始字母取选项正文。B1 的共用备选答案与普通选项都在这里查，
     因此 1v1 对比里印出来的永远是读者真正看到过的那一行字。 */
  function optionText(q, letter) {
    var src = (q.groupType === 'b1' && q.groupOptions.length) ? q.groupOptions : arr(q.optionList);
    for (var i = 0; i < src.length; i++) {
      var key = String((src[i] && src[i].key) || String.fromCharCode(65 + i));
      if (key === String(letter)) { return String((src[i] && src[i].text) || ''); }
    }
    return '';
  }

  function diagFold(rest, q) {
    var fold = el('div', 'qz-diag-fold');
    var tog = el('button', 'qz-diag-fold-h', '展开其余选项的常规解析');
    tog.type = 'button';
    tog.setAttribute('aria-expanded', 'false');
    var inner = el('div', 'qz-diag-fold-b');
    inner.hidden = true;
    var body = el('div');
    body.innerHTML = translateExplainLetters(rich(rest), q);
    inner.appendChild(body);
    var tip = explainMapTip(q);
    if (tip) { inner.insertBefore(tip, body); }
    on(tog, 'click', function () {
      inner.hidden = !inner.hidden;
      tog.setAttribute('aria-expanded', inner.hidden ? 'false' : 'true');
      tog.textContent = inner.hidden ? '展开其余选项的常规解析' : '收起其余选项的常规解析';
    });
    fold.appendChild(tog);
    fold.appendChild(inner);
    return fold;
  }

  function syncFoldToggle(q, scope) {
    var wb = S.wb;
    var tog = qs('.qz-fold-toggle', scope);
    if (!tog) { return; }
    var show = !!(wb && wb.mode !== 'exam' && !S.recite && (q.answered || q.revealed));
    tog.hidden = !show;
    if (!show) { return; }
    var isOpen = explainOpen(q);
    tog.setAttribute('aria-expanded', isOpen ? 'true' : 'false');
    var txt = qs('.qz-fold-toggle-t', tog);
    if (txt) { txt.textContent = isOpen ? '收起答案与解析' : '展开答案与解析'; }
  }

  /* scrollExplainIntoView 把答案区（不是折叠容器）滚到视野顶部。
     两个旧缺陷在这里修掉：
       1) 旧条件「目标顶部超过滚动区 45%」在桌面端与矮题干下永远不成立，于是它直接
          不滚——读者点开解析，答案仍在屏幕外。现在只要目标不在理想区域
          （顶部低于 28%、底部被遮、或已经滚到视口上方）就滚，并对齐到顶部 16px。
       2) .qz-fold 是 grid-template-rows 从 0fr 到 1fr 的展开动画，raf2 时高度还没
          长完，量到的位置是错的。首帧量一次，动画结束后（240ms）再校正一次。 */
  function scrollExplainIntoView(scope, fold) {
    if (!imm || !imm.scroll) { return; }
    var target = qs('.qz-explain-sec.is-ans', scope) || qs('.qz-explain', scope) || fold;
    if (!target) { return; }
    var q = S.wb ? S.wb.list[S.wb.idx] : null;
    function align() {
      if (!S.wb || !imm || !imm.scroll) { return; }
      /* 读者已经切题或退出：这一次校正不再属于当前屏幕。 */
      if (q && S.wb.list[S.wb.idx] !== q) { return; }
      var sc = imm.scroll;
      try {
        if (typeof sc.scrollTo === 'function' && typeof sc.getBoundingClientRect === 'function' &&
          typeof target.getBoundingClientRect === 'function') {
          var sr = sc.getBoundingClientRect();
          var tr = target.getBoundingClientRect();
          if (sr && tr) {
            var off = tr.top > sr.top + sr.height * 0.28 ||
              tr.bottom > sr.bottom - 12 || tr.top < sr.top;
            if (off) {
              var nextTop = Math.max(0, num(sc.scrollTop, 0) + (tr.top - sr.top) - 16);
              sc.scrollTo({ top: nextTop, behavior: 'smooth' });
            }
            return;
          }
        }
      } catch (e) {}
      try {
        if (typeof target.scrollIntoView === 'function') {
          target.scrollIntoView({ behavior: 'smooth', block: 'start' });
        }
      } catch (e2) {}
    }
    raf2(align);
    setTimeout(align, 240);
  }

  function explainBlock(q) {
    var wb = S.wb;
    var box = el('div', 'qz-explain');
    if (wb.mode === 'exam') { return box; }

    var tog = el('button', 'qz-fold-toggle');
    tog.type = 'button';
    tog.appendChild(iconSpan('caret', 'qz-caret'));
    tog.appendChild(el('span', 'qz-fold-toggle-t', '展开答案与解析'));
    tog.appendChild(el('span', 'qz-fold-toggle-k', '空格'));
    on(tog, 'click', function () {
      if (!S.wb || S.wb.list[S.wb.idx] !== q) { return; }
      q._open = !explainOpen(q);
      refreshFold(q, true);
    });
    box.appendChild(tog);

    var fold = el('div', 'qz-fold' + (explainOpen(q) ? ' is-open' : ''));
    fold.id = 'qz-fold';
    if (explainOpen(q)) { fold.appendChild(foldInner(q)); }
    box.appendChild(fold);
    syncFoldToggle(q, box);
    return box;
  }

  function refreshFold(q, userTriggered) {
    var wb = S.wb;
    var scope = cardScope(q);
    var fold = qs('#qz-fold', scope);
    if (!fold) { return; }
    var wasOpen = fold.classList.contains('is-open');
    var nowOpen = explainOpen(q);
    syncFoldToggle(q, scope);
    if (nowOpen) {
      clear(fold);
      fold.appendChild(foldInner(q));
      fold.classList.add('is-open');
      if (relatedEnabled()) { ensureRelated(q); }
      if (!wasOpen) {
        var skipAutoNext = !userTriggered && !!(wb && wb.mode !== 'exam' && S.prefs.autoNext && q.answered && q.correct);
        /* 开关关掉就一步也不滚：这个偏好存在的意义就是让读者自己决定要不要被带走。 */
        if (!skipAutoNext && S.prefs.autoScrollToExplain !== false) {
          scrollExplainIntoView(scope, fold);
        }
      }
    } else {
      fold.classList.remove('is-open');
    }
  }

  /* 空格键：主观题第一次按是「展开参考答案」，之后才是收起/展开。
     读者按空格时想要的是看到答案，不是把已经看到的答案藏起来。 */
  function toggleExplain() {
    var wb = S.wb;
    if (!wb || !wb.list.length) { return; }
    var q = wb.list[wb.idx];
    if (isSubjective(q) && !q.revealed && !q.answered) {
      revealSubjective(q);
      return;
    }
    q._open = !explainOpen(q);
    refreshFold(q, true);
  }

  function revealSubjective(q) {
    if (q.revealed || q.answered) { return; }
    q.revealed = true;
    q._open = true;
    refreshFold(q, true);
    paintBar();
  }

  /* ── 11.3 SRS 徽章与私人笔记 ─────────────────────────────────────── */

  function srsBlock(q) {
    var box = el('div', 'qz-srs');
    box.id = 'qz-srs';
    box.hidden = true;
    refreshSrs(q, box);
    return box;
  }

  function refreshSrsBadge(q, host) {
    var wb = S.wb;
    var box = host || qs('#qz-srs', cardScope(q));
    if (!box) { return; }
    clear(box);
    if (!wb || wb.mode !== 'plan' || !q.answered || !q.correct) {
      box.hidden = true;
      return;
    }
    box.hidden = false;
    box.appendChild(el('span', 'qz-srs-badge', srsNextLabel(wb.srs[q.qid] || q.srs)));
  }

  function refreshSrs(q, host) {
    refreshSrsBadge(q, host);
    var wb = S.wb;
    if (!wb || !q) { return; }
    var barRow = imm && imm.bar ? qs('.qz-srsbar', imm.bar) : null;
    if (!barRow) { barRow = qs('.qz-srsbar', document); }
    if (barRow && typeof barRow._qzSync === 'function') {
      barRow._qzSync(wb.srs[q.qid] || q.srs);
    }
  }

  /* ── 11.3.1 单题轨迹（M11） ────────────────────────────────────────
     GET /srs/:qid 返回这张卡片的全部复习日志，服务端已在 Go 侧按账号时区折算 dayYmd，
     并把同日回闪折叠进当日首次作答之下。面板照这个结构渲染：
     一天一个节点，回闪默认收起——一条十年卡片的全部日志平铺出来，读者只会看到一面数字墙。 */

  function openSRSDetail(q) {
    var body = el('div', 'qz-traj');
    loading(body, '读取单题轨迹');
    var d = dialog('单题记忆轨迹', body, null);
    apiGet(API + '/srs/' + encodeURIComponent(q.qid)).then(function (r) {
      clear(body);
      renderTrajectory(body, q, r || {});
    }).catch(function (err) {
      clear(body);
      body.appendChild(el('p', 'qz-sub', '轨迹没能加载：' + (err.message || '网络异常')));
    });
    return d;
  }

  function renderTrajectory(host, q, data) {
    var head = el('div', 'qz-traj-head');
    head.appendChild(el('span', 'qz-traj-t', String(q.stem || '').slice(0, 48)));
    host.appendChild(head);

    var facts = el('div', 'qz-traj-facts');
    var fw = num(data.firstWrongAt, 0);
    facts.appendChild(el('span', 'qz-traj-fact',
      '首次答错 ' + (fw > 0 ? dayLabelOf(fw) : '—')));
    var fg = num(data.firstWrongGrade, 0);
    facts.appendChild(el('span', 'qz-traj-fact', '当时档位 ' + (fg > 0 ? gradeLabel(fg) : '—')));
    facts.appendChild(el('span', 'qz-traj-fact', '回闪 ' + num(data.flashbackCount, 0) + ' 次'));
    facts.appendChild(el('span', 'qz-traj-fact', '干净连对 ' + num(data.cleanStreak, 0)));
    facts.appendChild(el('span', 'qz-traj-fact',
      '当前可提取度 ' + ((data.currentR === undefined || data.currentR === null || data.currentR === '')
        ? '—' : accFromRatio(data.currentR, 1))));
    host.appendChild(facts);

    var logs = arr(data.logs);
    if (!logs.length) {
      host.appendChild(el('p', 'qz-sub', '这张卡片还没有复习记录。'));
      return;
    }
    var days = el('div', 'qz-traj-days');
    for (var i = 0; i < logs.length; i++) { days.appendChild(trajDay(q, logs[i])); }
    host.appendChild(days);
  }

  function trajDay(q, log) {
    var box = el('div', 'qz-traj-day');
    var head = el('div', 'qz-traj-day-h');
    head.appendChild(el('span', 'qz-traj-day-t',
      String(log.dayYmd || dayLabelOf(num(log.at, 0)))));
    head.appendChild(el('span', 'qz-traj-day-s',
      gradeLabel(num(log.grade, 0)) + ' · ' + String(log.source || '复习')));
    box.appendChild(head);
    box.appendChild(trajNode(log));

    var fl = arr(log.flashbacks);
    if (!fl.length) { return box; }
    var tog = el('button', 'qz-traj-flash-h', '同日回闪 ' + fl.length + ' 次');
    tog.type = 'button';
    tog.setAttribute('aria-expanded', 'false');
    var wrap = el('div', 'qz-traj-flash');
    wrap.hidden = true;
    for (var i = 0; i < fl.length; i++) { wrap.appendChild(trajNode(fl[i])); }
    on(tog, 'click', function () {
      wrap.hidden = !wrap.hidden;
      tog.setAttribute('aria-expanded', wrap.hidden ? 'false' : 'true');
    });
    box.appendChild(tog);
    box.appendChild(wrap);
    return box;
  }

  function trajNode(log) {
    var row = el('div', 'qz-traj-node' + (log && log.isFlashback ? ' is-flash' : ''));
    var g = num(log && log.grade, 0);
    row.appendChild(el('span', 'qz-traj-grade is-g' + g, gradeLabel(g)));
    row.appendChild(el('span', 'qz-traj-meta',
      'S ' + fmtDec(num(log && log.stabilityBefore, 0)) + ' 至 ' +
      fmtDec(num(log && log.stabilityAfter, 0)) +
      ' · 间隔 ' + num(log && log.intervalAfter, 0) + ' 天'));
    var ms = num(log && log.elapsedMs, 0);
    if (ms > 0) {
      row.appendChild(el('span', 'qz-traj-ms', clock(Math.round(ms / 1000))));
    }
    /* #5.7 这一行里存下的作答过程：选了哪个、按什么顺序划掉又恢复、提交时还剩哪些被划掉。
       这些证据原文就存在复习日志上，不靠 AI 重新推断；字母一律还原成题库自己的字母。 */
    var picked = letters(String((log && log.userChoice) || ''));
    if (picked) {
      row.appendChild(el('span', 'qz-traj-choice', '选了 ' + picked));
    }
    var trace = arr(log && log.excludedTrace);
    var steps = [];
    for (var i = 0; i < trace.length; i++) {
      var step = trace[i] || {};
      var k = letters(String(step.opt || step.disp || ''));
      if (!k) { continue; }
      /* act 缺省当排除：旧日志只存划过的那一步，没有恢复动作。 */
      steps.push((String(step.act || '') === 'restore' ? '+' : '-') + k);
    }
    if (steps.length) {
      row.appendChild(el('span', 'qz-traj-ex', '排除轨迹 ' + steps.join(' ')));
    }
    var fin = arr(log && log.finalExcluded);
    var rest = [];
    for (var j = 0; j < fin.length; j++) {
      var fk = letters(String(fin[j] || ''));
      if (fk) { rest.push(fk); }
    }
    if (rest.length) {
      row.appendChild(el('span', 'qz-traj-ex is-final', '提交时仍划掉 ' + rest.join(' ')));
    }
    return row;
  }

  /* ── 11.3.2 高亮批注（#6） ───────────────────────────────────────── */
  function annFieldText(q, field) {
    if (field === 'case') { return String(q.group || ''); }
    if (field === 'explain') { return String(q.explain || ''); }
    return String(q.stem || '');
  }
  function annAllForQ(q) {
    var out = [];
    var stemKey = annAnchorKey(q, 'stem');
    var stemItems = (S.ann && S.ann[stemKey]) || [];
    for (var i = 0; i < stemItems.length; i++) {
      var f = String(stemItems[i].field || 'stem');
      if (f === 'stem' || f === 'explain') { out.push(stemItems[i]); }
    }
    if (q.groupType === 'a3a4' && q.group) {
      var caseKey = annAnchorKey(q, 'case');
      var caseItems = (S.ann && S.ann[caseKey]) || [];
      for (var j = 0; j < caseItems.length; j++) {
        if (String(caseItems[j].field || '') === 'case') { out.push(caseItems[j]); }
      }
    }
    return out;
  }
  function annIsStale(q, item) {
    var field = String(item.field || 'stem');
    return !annMatchesText(item, annFieldText(q, field));
  }
  function annUpsertLocal(item, payload) {
    var key = String(item.anchorKey || payload.anchorKey);
    if (!S.ann[key]) { S.ann[key] = []; }
    var list = S.ann[key];
    for (var i = 0; i < list.length; i++) {
      if (String(list[i].id) === String(item.id)) { list[i] = item; annBump(); return item; }
    }
    list.push(item);
    annBump();
    return item;
  }
  function annSaveRemote(payload, cb) {
    return apiPost(API + '/annotations', payload).then(function (r) {
      var item = (r && (r.item || r.annotation)) || r || {};
      if (typeof item !== 'object') { item = {}; }
      if (!item.id && r && r.id) { item.id = r.id; }
      if (!item.id) { item.id = 'local-' + Date.now(); }
      if (!item.anchorKey) { item.anchorKey = payload.anchorKey; }
      if (!item.field) { item.field = payload.field; }
      if (!item.line && item.line !== 0) { item.line = payload.line; }
      if (item.startRune === undefined) { item.startRune = payload.startRune; }
      if (item.endRune === undefined) { item.endRune = payload.endRune; }
      if (!item.quote) { item.quote = payload.quote; }
      if (item.tail === undefined) { item.tail = payload.tail; }
      if (!item.color) { item.color = payload.color; }
      if (item.note === undefined) { item.note = payload.note; }
      if (!item.qid && payload.qid) { item.qid = payload.qid; }
      if (!item.groupKey && payload.groupKey) { item.groupKey = payload.groupKey; }
      annUpsertLocal(item, payload);
      if (cb) { cb(item); }
      return item;
    });
  }
  function annPatchRemote(id, patch, cb) {
    return apiPatch(API + '/annotations/' + encodeURIComponent(String(id)), patch).then(function (r) {
      for (var key in S.ann) {
        if (!Object.prototype.hasOwnProperty.call(S.ann, key)) { continue; }
        var list = S.ann[key];
        for (var i = 0; i < list.length; i++) {
          if (String(list[i].id) === String(id)) {
            if (patch.note !== undefined) { list[i].note = patch.note; }
            if (patch.color !== undefined) { list[i].color = patch.color; }
            if (r && r.item) { list[i] = r.item; }
          }
        }
      }
      annBump();
      if (cb) { cb(r); }
      return r;
    });
  }
  function annDeleteRemote(id, cb) {
    return apiDel(API + '/annotations/' + encodeURIComponent(String(id))).then(function (r) {
      for (var key in S.ann) {
        if (!Object.prototype.hasOwnProperty.call(S.ann, key)) { continue; }
        S.ann[key] = S.ann[key].filter(function (x) { return String(x.id) !== String(id); });
      }
      annBump();
      if (cb) { cb(); }
      return r;
    });
  }
  function loadAnnotationsFor(wb) {
    if (!wb || !wb.list || !wb.list.length) { return Promise.resolve({ touchedCurrent: false, count: 0 }); }
    var qids = [], groupKeys = [], seenQ = {}, seenG = {};
    for (var i = 0; i < wb.list.length; i++) {
      var q = wb.list[i];
      if (!q || !q.qid) { continue; }
      if (!seenQ[q.qid]) { seenQ[q.qid] = true; qids.push(q.qid); }
      if (q.groupKey && !seenG[q.groupKey]) { seenG[q.groupKey] = true; groupKeys.push(q.groupKey); }
    }
    var parts = [];
    if (qids.length) { parts.push('qids=' + encodeURIComponent(qids.join(','))); }
    if (groupKeys.length) { parts.push('groupKeys=' + encodeURIComponent(groupKeys.join(','))); }
    if (!parts.length) { return Promise.resolve({ touchedCurrent: false, count: 0 }); }
    return apiGet(API + '/annotations?' + parts.join('&')).then(function (r) {
      var items = arr(r && r.items);
      var fallbackKey = String((r && r.anchorKey) || '');
      var currentQ = wb.list[wb.idx] || null;
      var curKey = currentQ ? annAnchorKey(currentQ, 'stem') : '';
      var curCaseKey = currentQ ? annAnchorKey(currentQ, 'case') : '';
      var touchedCurrent = false;
      for (var j = 0; j < items.length; j++) {
        var it = items[j];
        if (!it) { continue; }
        var field = String(it.field || 'stem');
        var key = String(it.anchorKey || (field === 'case'
          ? (it.groupKey || fallbackKey) : (it.qid || fallbackKey)));
        if (!key) { continue; }
        if (currentQ && (key === curKey || (curCaseKey && key === curCaseKey) ||
          String(it.qid || '') === String(currentQ.qid || ''))) {
          touchedCurrent = true;
        }
        if (!S.ann[key]) { S.ann[key] = []; }
        var list = S.ann[key];
        var found = false;
        for (var k = 0; k < list.length; k++) {
          if (String(list[k].id) === String(it.id)) { list[k] = it; found = true; break; }
        }
        if (!found) { list.push(it); }
      }
      if (items.length) { annBump(); }
      return { touchedCurrent: touchedCurrent, count: items.length };
    }).catch(function () { return { touchedCurrent: false, count: 0 }; });
  }
  function annOverlaps(q, field, line, start, end) {
    var items = annItemsFor(q, field);
    var out = [];
    for (var i = 0; i < items.length; i++) {
      var it = items[i];
      if (!annMatchesText(it, annFieldText(q, field))) { continue; }
      if (num(it.line, 0) !== line) { continue; }
      var s = num(it.startRune, 0), e = num(it.endRune, 0);
      if (start < e && s < end) { out.push(it); }
    }
    return out;
  }
  var annPendingSel = null;
  var annBubbleSnap = null;
  var annBubbleAtScrollY = 0;
  var bubbleInteracting = false;
  var bubbleInteractTimer = 0;
  var annSelBound = false;
  var annSelTimer = 0;
  var stickyNode = null;
  var stickyState = null;
  var stickyShifted = false;

  function domChildren(n) {
    if (!n) { return []; }
    if (n.childNodes) { return Array.prototype.slice.call(n.childNodes); }
    return n.children || [];
  }
  function closestEl(node, sel) {
    var cur = node && node.nodeType === 1 ? node : (node ? node.parentNode : null);
    while (cur && cur.nodeType === 1) {
      if (cur.matches && cur.matches(sel)) { return cur; }
      if (cur.closest) {
        try {
          var hit = cur.closest(sel);
          if (hit) { return hit; }
        } catch (e) {}
      }
      cur = cur.parentNode;
    }
    return null;
  }
  function isAnnBadgeNode(n) {
    return !!(n && n.nodeType === 1 && n.classList && n.classList.contains('qz-ann-badge'));
  }
  function isMappedRefNode(n) {
    return !!(n && n.nodeType === 1 && n.classList && n.classList.contains('qz-mapped-ref'));
  }
  function displayedLenOfNode(n) {
    if (!n) { return 0; }
    if (n.nodeType === 3) { return Array.from(String(n.textContent || n.nodeValue || '')).length; }
    if (n.nodeType !== 1) { return 0; }
    if (isAnnBadgeNode(n)) { return 0; }
    if (isMappedRefNode(n)) {
      return Array.from(String(n.getAttribute('data-orig') || n.textContent || '')).length;
    }
    var kids = domChildren(n), sum = 0;
    for (var i = 0; i < kids.length; i++) { sum += displayedLenOfNode(kids[i]); }
    return sum;
  }
  function dispBeforeNode(root, target) {
    var acc = 0, found = false;
    function visit(n) {
      if (found) { return; }
      if (n === target) { found = true; return; }
      if (n.nodeType === 3) {
        acc += Array.from(String(n.textContent || n.nodeValue || '')).length;
        return;
      }
      if (n.nodeType !== 1) { return; }
      if (isAnnBadgeNode(n)) { return; }
      if (isMappedRefNode(n)) {
        acc += Array.from(String(n.getAttribute('data-orig') || n.textContent || '')).length;
        return;
      }
      var kids = domChildren(n);
      for (var i = 0; i < kids.length; i++) {
        visit(kids[i]);
        if (found) { return; }
      }
    }
    visit(root);
    return found ? acc : -1;
  }
  function rawDispOffset(lineEl, targetNode, targetOffset, meta) {
    if (!lineEl || !targetNode) { return 0; }
    var mapped = closestEl(targetNode, 'mark.qz-mapped-ref');
    if (mapped && lineEl.contains && lineEl.contains(mapped)) {
      var before = dispBeforeNode(lineEl, mapped);
      if (before < 0) { return 0; }
      var orig = String(mapped.getAttribute('data-orig') || mapped.textContent || '');
      var origLen = Array.from(orig).length;
      var off = 0;
      if (targetNode === mapped) {
        off = targetOffset > 0 ? origLen : 0;
      } else if (targetNode.nodeType === 3) {
        var mtxt = String(targetNode.textContent || targetNode.nodeValue || '');
        off = Array.from(mtxt.slice(0, targetOffset)).length;
      } else {
        off = targetOffset > 0 ? origLen : 0;
      }
      off = Math.max(0, Math.min(origLen, off));
      return before + off;
    }
    var base = dispBeforeNode(lineEl, targetNode);
    if (base < 0) {
      /* 锚点落在容器或 <br> 上时，按行边界估算偏移，避免整段选区被归零。 */
      return targetOffset > 0 ? displayedLenOfNode(lineEl) : 0;
    }
    if (targetNode.nodeType === 3) {
      var txt = String(targetNode.textContent || targetNode.nodeValue || '');
      return base + Array.from(txt.slice(0, targetOffset)).length;
    }
    if (targetNode.nodeType === 1) {
      if (isAnnBadgeNode(targetNode)) { return base; }
      var kids = domChildren(targetNode);
      var add = 0;
      for (var i = 0; i < kids.length && i < targetOffset; i++) { add += displayedLenOfNode(kids[i]); }
      return base + add;
    }
    return base;
  }
  function dispToRawStart(disp, displayToRaw, rawLen) {
    if (!displayToRaw.length) { return 0; }
    if (disp <= 0) { return displayToRaw[0]; }
    if (disp >= displayToRaw.length) { return rawLen; }
    return displayToRaw[disp];
  }
  function dispToRawEnd(disp, displayToRaw, rawLen) {
    if (!displayToRaw.length || disp <= 0) { return 0; }
    var idx = Math.min(disp, displayToRaw.length) - 1;
    return displayToRaw[idx] + 1;
  }
  function annContextFromNode(node) {
    var wb = S.wb;
    if (!wb || !wb.list || !wb.list.length) { return null; }
    var el = closestEl(node, '.qz-qstem,.qz-case-b,.qz-explain-ann');
    if (!el) { return null; }
    var field = 'stem';
    if (el.classList && el.classList.contains('qz-case-b')) { field = 'case'; }
    else if (el.classList.contains('qz-explain-ann')) { field = 'explain'; }
    var card = closestEl(el, '.qz-card');
    if (!card) { return null; }
    var q = null;
    for (var i = 0; i < wb.list.length; i++) {
      if (wb.list[i] && wb.list[i]._cardEl === card) { q = wb.list[i]; break; }
    }
    if (!q) {
      var cur = wb.list[wb.idx];
      if (cur && cur._cardEl === card) { q = cur; }
    }
    if (!q) { return null; }
    if (field === 'case' && !(q.groupType === 'a3a4' && q.group)) { return null; }
    if (field === 'explain' && !q.explain) { return null; }
    if (field === 'stem' && !q.stem) { return null; }
    return { q: q, field: field, node: el };
  }
  function annSnapshotOf(snap) {
    if (!snap) { return null; }
    var q = snap.q || null;
    var field = snap.field === 'case' ? 'case' : (snap.field === 'explain' ? 'explain' : 'stem');
    var start = num(snap.startRune !== undefined ? snap.startRune : snap.start, 0);
    var end = num(snap.endRune !== undefined ? snap.endRune : snap.end, 0);
    var text = String(snap.quote !== undefined ? snap.quote : (snap.text || ''));
    return {
      q: q,
      field: field,
      line: num(snap.line, 0),
      startRune: start,
      endRune: end,
      start: start,
      end: end,
      quote: text,
      text: text,
      tail: String(snap.tail || ''),
      anchorKey: q ? annAnchorKey(q, field) : String(snap.anchorKey || ''),
      rect: snap.rect || null
    };
  }

  /* resolveAnnLine 在 iOS Safari 上选区锚点可能落在容器或 <br> 上时，
     回退解析最近的 .qz-ann-ln 行节点，避免整段划词被直接丢弃。 */
  function resolveAnnLine(container, targetNode, targetOffset) {
    if (!targetNode) { return null; }
    var line = closestEl(targetNode, '.qz-ann-ln');
    if (line && (!container || !container.contains || container.contains(line))) { return line; }
    if (targetNode.nodeType === 1 && typeof targetNode.querySelectorAll === 'function') {
      var inside = targetNode.querySelectorAll('.qz-ann-ln');
      if (inside && inside.length) { return inside[0]; }
    }
    if (targetNode === container && container) {
      var ckids = domChildren(container);
      if (ckids.length) {
        var coff = Math.max(0, Math.min(num(targetOffset, 0), ckids.length - 1));
        var cline = closestEl(ckids[coff], '.qz-ann-ln');
        if (cline) { return cline; }
        for (var ci = coff + 1; ci < ckids.length; ci++) {
          var cn = closestEl(ckids[ci], '.qz-ann-ln');
          if (cn) { return cn; }
        }
        for (var cj = coff - 1; cj >= 0; cj--) {
          var cp = closestEl(ckids[cj], '.qz-ann-ln');
          if (cp) { return cp; }
        }
      }
    }
    var cur = targetNode;
    while (cur && cur !== container) {
      var parent = cur.parentNode;
      if (parent) {
        var sibs = domChildren(parent);
        var idx = sibs.indexOf(cur);
        for (var i = idx + 1; i < sibs.length; i++) {
          var nextLine = closestEl(sibs[i], '.qz-ann-ln');
          if (nextLine && (!container || !container.contains || container.contains(nextLine))) { return nextLine; }
          if (sibs[i] && sibs[i].nodeType === 1 && typeof sibs[i].querySelectorAll === 'function') {
            var nls = sibs[i].querySelectorAll('.qz-ann-ln');
            if (nls && nls.length) { return nls[0]; }
          }
        }
        for (var j = idx - 1; j >= 0; j--) {
          var prevLine = closestEl(sibs[j], '.qz-ann-ln');
          if (prevLine && (!container || !container.contains || container.contains(prevLine))) { return prevLine; }
          if (sibs[j] && sibs[j].nodeType === 1 && typeof sibs[j].querySelectorAll === 'function') {
            var pls = sibs[j].querySelectorAll('.qz-ann-ln');
            if (pls && pls.length) { return pls[pls.length - 1]; }
          }
        }
      }
      cur = parent;
    }
    if (container && typeof container.querySelectorAll === 'function') {
      var all = container.querySelectorAll('.qz-ann-ln');
      if (all && all.length) { return all[all.length - 1]; }
    }
    return null;
  }

  function extractAnnSelection(q, field, node) {
    if (!q || !node) { return null; }
    if (typeof window.getSelection !== 'function') { return null; }
    var sel = null;
    try { sel = window.getSelection(); } catch (e0) { return null; }
    if (!sel || sel.isCollapsed) { return null; }
    var anchorNode = sel.anchorNode || null;
    var focusNode = sel.focusNode || anchorNode;
    if (!anchorNode) { return null; }
    var anchorLine = resolveAnnLine(node, anchorNode, num(sel.anchorOffset, 0));
    if (!anchorLine || (node.contains && !node.contains(anchorLine))) { return null; }
    var lineIdx = num(anchorLine.getAttribute('data-ann-line'), 0);
    var rawText = annFieldText(q, field).replace(/\r\n|\r/g, '\n');
    var lines = rawText.split('\n');
    var lineRaw = lines[lineIdx] || '';
    var meta = annAnalyzeInline(lineRaw);
    var displayToRaw = [];
    for (var r = 0; r < meta.runes.length; r++) {
      if (!meta.hidden[r]) { displayToRaw.push(r); }
    }
    var anchorDisp = rawDispOffset(anchorLine, anchorNode, num(sel.anchorOffset, 0), meta);
    var focusLine = resolveAnnLine(node, focusNode, num(sel.focusOffset, 0));
    var startDisp = 0, endDisp = 0;
    if (focusLine && node.contains && node.contains(focusLine) && focusLine === anchorLine) {
      var focusDisp = rawDispOffset(anchorLine, focusNode, num(sel.focusOffset, 0), meta);
      startDisp = Math.min(anchorDisp, focusDisp);
      endDisp = Math.max(anchorDisp, focusDisp);
    } else if (focusLine && node.contains && node.contains(focusLine)) {
      var focusIdx = num(focusLine.getAttribute('data-ann-line'), 0);
      if (focusIdx > lineIdx) {
        startDisp = anchorDisp;
        endDisp = displayToRaw.length;
      } else if (focusIdx < lineIdx) {
        startDisp = 0;
        endDisp = anchorDisp;
      } else {
        var fDisp = rawDispOffset(anchorLine, focusNode, num(sel.focusOffset, 0), meta);
        startDisp = Math.min(anchorDisp, fDisp);
        endDisp = Math.max(anchorDisp, fDisp);
      }
    } else {
      startDisp = anchorDisp;
      endDisp = displayToRaw.length;
    }
    var start = dispToRawStart(startDisp, displayToRaw, meta.runes.length);
    var end = dispToRawEnd(endDisp, displayToRaw, meta.runes.length);
    while (start < end && /\s/.test(meta.runes[start])) { start++; }
    while (end > start && /\s/.test(meta.runes[end - 1])) { end--; }
    if (end <= start) { return null; }
    if (end - start > 2000) { end = start + 2000; }
    var quote = meta.runes.slice(start, end).join('');
    var tail = meta.runes.slice(end, end + 32).join('');
    var rect = null;
    try {
      if (typeof sel.getRangeAt === 'function' && num(sel.rangeCount, 0) > 0) {
        var rg = sel.getRangeAt(0);
        if (rg && typeof rg.getBoundingClientRect === 'function') {
          rect = rg.getBoundingClientRect();
        }
      }
    } catch (e1) {}
    if (!rect || (!rect.width && !rect.height && !rect.top && !rect.bottom)) {
      if (anchorLine && typeof anchorLine.getBoundingClientRect === 'function') {
        rect = anchorLine.getBoundingClientRect();
      }
    }
    if (!rect) { rect = { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 }; }
    return {
      q: q, field: field, line: lineIdx,
      startRune: start, endRune: end, quote: quote, tail: tail, rect: rect
    };
  }
  function removeAnnBubble() {
    if (bubbleInteractTimer) { clearTimeout(bubbleInteractTimer); bubbleInteractTimer = 0; }
    bubbleInteracting = false;
    annBubbleSnap = null;
    var old = qs('#qz-ann-bubble', document.body);
    if (old && old.parentNode) { old.parentNode.removeChild(old); }
  }
  /* guardAnnSelection 只在按钮上拦 mousedown，避免点击时选区被浏览器清掉；
     绝不在按钮上拦 touchstart——iOS Safari 上拦 touchstart 会阻断后续 click。
     容器非按钮区的默认行为由 annOpenBubble 里的 touchstart 监听单独处理。 */
  function guardAnnSelection(btn) {
    function keepMouse(e) {
      if (e && e.preventDefault) { e.preventDefault(); }
    }
    on(btn, 'mousedown', keepMouse);
  }
  function annPositionBubble(bub, rect) {
    if (!bub) { return; }
    var vv = window.visualViewport;
    var winW = (vv && typeof vv.width === 'number' && vv.width > 0) ? vv.width : num(window.innerWidth, 360);
    var winH = (vv && typeof vv.height === 'number' && vv.height > 0) ? vv.height : num(window.innerHeight, 640);
    var vvLeft = (vv && typeof vv.offsetLeft === 'number') ? vv.offsetLeft : 0;
    var vvTop = (vv && typeof vv.offsetTop === 'number') ? vv.offsetTop : 0;
    var bw = num(bub.offsetWidth, 0) || 280;
    var bh = num(bub.offsetHeight, 0) || 46;
    var r = rect || { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 };
    var left = num(r.left, 0) + num(r.width, 0) / 2 - bw / 2;
    left = Math.max(vvLeft + 8, Math.min(vvLeft + winW - bw - 8, left));
    /* 选区下方 +16px：避开蓝色拖动手柄与上方 iOS 原生黑菜单。 */
    var top = num(r.bottom, 0) + 16;
    var safeTop = vvTop + 8;
    var safeBottom = vvTop + winH - 84;
    if (top + bh > safeBottom) {
      top = num(r.top, 0) - bh - 16;
      if (top < safeTop) { top = safeTop; }
    }
    bub.style.left = Math.round(left) + 'px';
    bub.style.top = Math.round(top) + 'px';
    bub.style.bottom = 'auto';
  }
  function annOpenBubble(snap) {
    if (!snap) { return; }
    removeAnnBubble();
    annBubbleSnap = annSnapshotOf(snap);
    var curSnap = annBubbleSnap;
    annBubbleAtScrollY = num(window.scrollY, num(window.pageYOffset, 0));
    var bub = el('div', 'qz-ann-bubble qz-float');
    bub.id = 'qz-ann-bubble';
    function markBubbleInteracting() {
      bubbleInteracting = true;
      if (bubbleInteractTimer) { clearTimeout(bubbleInteractTimer); bubbleInteractTimer = 0; }
    }
    function releaseBubbleInteracting() {
      if (bubbleInteractTimer) { clearTimeout(bubbleInteractTimer); }
      bubbleInteractTimer = setTimeout(function () {
        bubbleInteractTimer = 0;
        bubbleInteracting = false;
      }, 250);
    }
    on(bub, 'pointerdown', markBubbleInteracting);
    on(bub, 'touchstart', function (e) {
      markBubbleInteracting();
      var t = e && e.target;
      if (t && t.closest && t.closest('button')) { return; }
      if (e && e.preventDefault) { e.preventDefault(); }
    }, { passive: false });
    on(bub, 'click', releaseBubbleInteracting);
    on(bub, 'pointercancel', releaseBubbleInteracting);
    on(bub, 'touchend', releaseBubbleInteracting, { passive: true });
    var pickedColor = 'n1';
    var swRow = el('div', 'qz-ann-bubble-colors');
    ['n1', 'n2', 'n3', 'n4'].forEach(function (c) {
      var sw = el('button', 'qz-ann-swatch qz-ann-bubble-swatch is-' + c + (c === pickedColor ? ' is-on' : ''));
      sw.type = 'button';
      sw.setAttribute('aria-label', '高亮颜色 ' + c);
      guardAnnSelection(sw);
      on(sw, 'click', function () {
        pickedColor = c;
        qsa('.qz-ann-bubble-swatch', bub).forEach(function (x) { x.classList.remove('is-on'); });
        sw.classList.add('is-on');
      });
      swRow.appendChild(sw);
    });
    bub.appendChild(swRow);
    var hl = el('button', 'qz-btn is-sm is-primary qz-ann-bubble-hl', '高亮');
    hl.type = 'button';
    guardAnnSelection(hl);
    on(hl, 'click', function () {
      var chosen = curSnap || annBubbleSnap;
      removeAnnBubble();
      if (chosen) { annCommitSnapshot(chosen, pickedColor, false); }
    });
    var note = el('button', 'qz-btn is-sm is-soft qz-ann-bubble-note', '标注');
    note.type = 'button';
    guardAnnSelection(note);
    on(note, 'click', function () {
      var chosen = curSnap || annBubbleSnap;
      removeAnnBubble();
      if (chosen) { annCommitSnapshot(chosen, pickedColor, true); }
    });
    var x = el('button', 'qz-btn is-sm qz-ann-bubble-x', '取消');
    x.type = 'button';
    guardAnnSelection(x);
    on(x, 'click', function () { removeAnnBubble(); });
    bub.appendChild(hl);
    bub.appendChild(note);
    bub.appendChild(x);
    document.body.appendChild(bub);
    annPositionBubble(bub, curSnap && curSnap.rect ? curSnap.rect : snap.rect);
  }
  function annCommitSnapshot(snap, color, openSticky) {
    var q = snap.q;
    var field = snap.field === 'case' ? 'case' : (snap.field === 'explain' ? 'explain' : 'stem');
    var lineIdx = num(snap.line, 0);
    var start = num(snap.startRune, 0);
    var end = num(snap.endRune, 0);
    var overlaps = annOverlaps(q, field, lineIdx, start, end);
    if (overlaps.length) {
      var body = el('div');
      body.appendChild(el('p', 'qz-sub', '选区与已有高亮重叠，是否替换？'));
      var foot = footRow();
      var keep = el('button', 'qz-btn', '保留');
      keep.type = 'button';
      var rep = el('button', 'qz-btn is-primary', '替换');
      rep.type = 'button';
      foot.appendChild(keep);
      foot.appendChild(rep);
      var d = dialog('高亮重叠', body, foot);
      on(keep, 'click', function () { d.close(); });
      on(rep, 'click', function () {
        d.close();
        var chain = Promise.resolve();
        overlaps.forEach(function (it) {
          chain = chain.then(function () { return annDeleteRemote(it.id); });
        });
        chain.then(function () {
          annCreateAnnotation(snap, color, openSticky);
        }).catch(function (err) {
          toast('替换失败：' + (err.message || '网络异常'), true);
        });
      });
      return;
    }
    annCreateAnnotation(snap, color, openSticky);
  }
  function annCreateAnnotation(snap, color, openSticky) {
    var q = snap.q;
    var field = snap.field === 'case' ? 'case' : (snap.field === 'explain' ? 'explain' : 'stem');
    var anchorKey = String(snap.anchorKey || annAnchorKey(q, field));
    var payload = {
      anchorKey: anchorKey,
      qid: q.qid,
      groupKey: field === 'case' ? String(q.groupKey || '') : '',
      field: field,
      line: num(snap.line, 0),
      startRune: num(snap.startRune, 0),
      endRune: num(snap.endRune, 0),
      quote: String(snap.quote || ''),
      tail: String(snap.tail || ''),
      color: annColorName(annColorIdx(color)),
      note: ''
    };
    var p = annSaveRemote(payload);
    if (openSticky) {
      var placeholder = {
        id: null, anchorKey: anchorKey, qid: q.qid,
        groupKey: payload.groupKey, field: field, line: payload.line,
        startRune: payload.startRune, endRune: payload.endRune,
        quote: payload.quote, tail: payload.tail, color: payload.color, note: ''
      };
      openStickyNote(q, { mode: 'ann', item: placeholder, creatingPromise: p, focus: true });
      p.then(function (item) {
        if (stickyState && stickyState.creatingPromise === p) {
          stickyState.creatingPromise = null;
          stickyState.annId = item && item.id;
          stickyState.item = item || stickyState.item;
        }
        if (S.wb) { paintCard(); }
        syncNoteTrigger(q);
      }).catch(function (err) {
        if (stickyState && stickyState.creatingPromise === p) {
          setStickyStatus('保存高亮失败');
        }
        toast('保存高亮失败：' + (err.message || '网络异常'), true);
      });
    } else {
      p.then(function () {
        toast('已保存高亮');
        if (S.wb) { paintCard(); }
        syncNoteTrigger(q);
      }).catch(function (err) {
        toast('保存高亮失败：' + (err.message || '网络异常'), true);
      });
    }
  }
  function bindSelectionAnn(q, field, node) {
    if (!node) { return; }
    function handle() {
      if (stickyNode) { return; }
      var snap = extractAnnSelection(q, field, node);
      if (!snap) { return; }
      annPendingSel = snap;
      annOpenBubble(snap);
    }
    on(node, 'mouseup', handle);
    on(node, 'touchend', function () {
      setTimeout(function () {
        if (stickyNode) { return; }
        var snap = extractAnnSelection(q, field, node);
        if (!snap) { return; }
        annPendingSel = snap;
        annOpenBubble(snap);
      }, 120);
    }, { passive: true });
    on(node, 'click', function (e) {
      var t = e && e.target;
      var mark = closestEl(t, 'mark.qz-hl');
      if (!mark || (node.contains && !node.contains(mark))) { return; }
      var id = mark.getAttribute('data-ann-id');
      if (!id) { return; }
      var items = annItemsFor(q, field);
      var hit = null;
      for (var i = 0; i < items.length; i++) {
        if (String(items[i].id) === String(id)) { hit = items[i]; break; }
      }
      if (!hit) {
        var all = annAllForQ(q);
        for (var j = 0; j < all.length; j++) {
          if (String(all[j].id) === String(id)) { hit = all[j]; break; }
        }
      }
      if (hit) {
        if (e && e.stopPropagation) { e.stopPropagation(); }
        openStickyNote(q, { mode: 'ann', item: hit });
      }
    });
  }
  function findAnnById(id) {
    for (var key in S.ann) {
      if (!Object.prototype.hasOwnProperty.call(S.ann, key)) { continue; }
      var list = S.ann[key] || [];
      for (var i = 0; i < list.length; i++) {
        if (String(list[i].id) === String(id)) { return list[i]; }
      }
    }
    return null;
  }
  function annRemoveLocal(id) {
    for (var key in S.ann) {
      if (!Object.prototype.hasOwnProperty.call(S.ann, key)) { continue; }
      S.ann[key] = (S.ann[key] || []).filter(function (x) { return String(x.id) !== String(id); });
    }
    annBump();
  }
  function noteHasSignal(q) {
    if (!q) { return false; }
    var wb = S.wb;
    if ((wb && wb.notes && wb.notes[q.qid]) || q.noteText) { return true; }
    return annAllForQ(q).length > 0;
  }
  function syncNoteTrigger(q) {
    if (!q || !q._cardEl) { return; }
    var trig = qs('.qz-note-trigger', q._cardEl);
    if (!trig) { return; }
    var wb = S.wb;
    var hasNote = !!((wb && wb.notes && wb.notes[q.qid]) || q.noteText);
    var all = annAllForQ(q);
    var hasStale = false;
    for (var i = 0; i < all.length; i++) {
      if (annIsStale(q, all[i])) { hasStale = true; break; }
    }
    var hasSignal = hasNote || all.length > 0;
    trig.className = 'qz-note-trigger' + (hasSignal ? ' has-note' : '') + (hasStale ? ' has-stale' : '');
    var dot = qs('.qz-note-trigger-dot', trig);
    if (dot) { dot.hidden = !hasSignal; }
    trig.title = hasNote ? '整题笔记（已记录）' : (all.length ? '整题笔记（含标注）' : '整题笔记');
  }
  function syncStickyShift(open) {
    var shifted = !!open;
    var immEl = qs('#qz-imm', document.body);
    if (immEl) { immEl.classList.toggle('has-sticky-shift', shifted); }
    var body = qs('.qz-imm-body', document.body);
    if (body) { body.classList.toggle('has-sticky-shift', shifted); }
    var rootEl = qs('.fns-quiz', document.body);
    if (rootEl) { rootEl.classList.toggle('has-sticky-shift', shifted); }
    stickyShifted = shifted;
  }
  function positionStickyMobile() {
    if (!stickyNode) { return; }
    var w = num(window.innerWidth, 360);
    if (w <= 860) {
      var vv = window.visualViewport;
      var top = (vv && typeof vv.offsetTop === 'number' ? vv.offsetTop : 0) + 8;
      var h = (vv && typeof vv.height === 'number' ? vv.height : num(window.innerHeight, 640));
      stickyNode.style.top = Math.round(top) + 'px';
      stickyNode.style.maxHeight = Math.round(Math.max(160, Math.min(h * 0.44, h - top - 12))) + 'px';
    } else {
      stickyNode.style.top = '';
      stickyNode.style.maxHeight = '';
    }
  }
  function setStickyStatus(text) {
    if (!stickyState || !stickyState.statusEl) { return; }
    stickyState.statusEl.textContent = String(text || '');
  }
  function flushSticky() {
    var st = stickyState;
    if (!st) { return Promise.resolve(); }
    if (st.timer) { clearTimeout(st.timer); st.timer = 0; }
    if (st.deleted) { return st.saveChain || Promise.resolve(); }
    if (!st.dirty) { return st.saveChain || Promise.resolve(); }
    st.dirty = false;
    var seq = st.saveSeq;
    var text = String(st.text || '');
    var mode = st.mode;
    var q = st.q;
    var qid = st.qid;
    var annId = st.annId;
    var creating = st.creatingPromise;
    st.saveChain = (st.saveChain || Promise.resolve()).then(function () {
      if (creating) {
        return creating.then(function (item) {
          if (item && item.id != null) { annId = st.annId = item.id; }
          st.creatingPromise = null;
          return item;
        }, function () { return null; });
      }
      return null;
    }).then(function () {
      if (st.deleted) { return null; }
      if (mode === 'note') {
        return apiPost(API + '/meta', { qid: qid, noteText: text }).then(function (us) {
          if (q && us) { mergeUserState(q, us); }
          if (S.wb && S.wb.notes) { S.wb.notes[qid] = text; }
          if (q) { q.noteText = text; }
          if (stickyState === st && st.saveSeq === seq) { setStickyStatus('已同步'); }
          syncNoteTrigger(q);
          return us;
        }).catch(function () {
          if (stickyState === st && st.saveSeq === seq) { setStickyStatus('同步失败，稍后重试'); }
          return null;
        });
      }
      if (mode === 'ann') {
        if (annId == null || annId === '') { return null; }
        return annPatchRemote(annId, { note: text }).then(function () {
          var it = findAnnById(annId);
          if (it) { it.note = text; }
          if (stickyState === st && st.saveSeq === seq) { setStickyStatus('已同步'); }
          syncNoteTrigger(q);
          return null;
        }).catch(function () {
          if (stickyState === st && st.saveSeq === seq) { setStickyStatus('同步失败，稍后重试'); }
          return null;
        });
      }
      return null;
    });
    return st.saveChain;
  }
  function closeSticky(skipFlush) {
    if (!skipFlush) { flushSticky(); }
    if (stickyNode && stickyNode.parentNode) { stickyNode.parentNode.removeChild(stickyNode); }
    stickyNode = null;
    stickyState = null;
    syncStickyShift(false);
  }
  function queueStickyColor(color) {
    var st = stickyState;
    if (!st || st.mode !== 'ann') { return; }
    st.color = annColorName(annColorIdx(color));
    var item = st.item || findAnnById(st.annId);
    if (item) { item.color = st.color; }
    if (S.wb) { paintCard(); }
    var seq = ++st.saveSeq;
    var annId = st.annId;
    var creating = st.creatingPromise;
    st.saveChain = (st.saveChain || Promise.resolve()).then(function () {
      if (creating) {
        return creating.then(function (it) {
          if (it && it.id != null) { annId = st.annId = it.id; }
          st.creatingPromise = null;
          return it;
        }, function () { return null; });
      }
      return null;
    }).then(function () {
      if (st.deleted || annId == null || annId === '') { return null; }
      return annPatchRemote(annId, { color: st.color }).then(function () {
        if (stickyState === st && st.saveSeq === seq) { setStickyStatus('已同步'); }
        return null;
      }).catch(function () {
        if (stickyState === st && st.saveSeq === seq) { setStickyStatus('同步失败，稍后重试'); }
        return null;
      });
    });
  }
  function deleteStickyAnn() {
    var st = stickyState;
    if (!st || st.mode !== 'ann') { return; }
    if (st.timer) { clearTimeout(st.timer); st.timer = 0; }
    st.deleted = true;
    var annId = st.annId;
    var creating = st.creatingPromise;
    var q = st.q;
    if (annId != null && annId !== '') { annRemoveLocal(annId); }
    closeSticky(true);
    if (S.wb) { paintCard(); }
    syncNoteTrigger(q);
    var chain = (st.saveChain || Promise.resolve());
    if (creating) {
      chain = chain.then(function () { return creating; }).then(function (item) {
        if ((annId == null || annId === '') && item && item.id != null) {
          annId = item.id;
          annRemoveLocal(annId);
          if (S.wb) { paintCard(); }
        }
        return null;
      }, function () { return null; });
    }
    chain.then(function () {
      if (annId == null || annId === '') { return null; }
      return annDeleteRemote(annId);
    }).then(function () {
      toast('已删除高亮');
      if (S.wb) { paintCard(); }
      syncNoteTrigger(q);
    }).catch(function (err) {
      toast('删除失败：' + (err.message || '网络异常'), true);
    });
  }
  function clearStickyNote() {
    var st = stickyState;
    if (!st || st.mode !== 'note') { return; }
    st.text = '';
    if (st.ta) { st.ta.value = ''; }
    st.dirty = true;
    st.saveSeq++;
    setStickyStatus('正在保存…');
    if (st.q) {
      st.q.noteText = '';
      if (S.wb && S.wb.notes) { S.wb.notes[st.qid] = ''; }
      syncNoteTrigger(st.q);
    }
    flushSticky();
  }
  function openStickyNote(q, opts) {
    if (!q) { return; }
    closeSticky();
    removeAnnBubble();
    var o = opts || {};
    var mode = o.mode === 'ann' ? 'ann' : 'note';
    var item = o.item || null;
    if (mode === 'ann' && !item && o.annId != null) {
      item = findAnnById(o.annId);
    }
    if (mode === 'ann' && !item) { return; }
    var wb = S.wb;
    var text = '';
    if (mode === 'ann') {
      text = String(item.note || '');
    } else {
      text = (wb && wb.notes && wb.notes[q.qid]) || q.noteText || '';
    }
    var st = {
      mode: mode, q: q, qid: String(q.qid || ''),
      anchorKey: mode === 'ann' ? String(item.anchorKey || annAnchorKey(q, item.field || 'stem')) : String(q.qid || ''),
      annId: mode === 'ann' ? item.id : null,
      color: mode === 'ann' ? annColorName(annColorIdx(item.color)) : '',
      item: item,
      text: text, saveSeq: 0, dirty: false, deleted: false,
      creatingPromise: o.creatingPromise || null,
      saveChain: Promise.resolve(), timer: 0,
      ta: null, statusEl: null
    };
    var box = el('div', 'qz-sticky qz-float');
    box.id = 'qz-sticky';
    var head = el('div', 'qz-sticky-h');
    head.appendChild(el('b', 'qz-sticky-title', mode === 'ann' ? '标注' : '整题笔记'));
    if (mode === 'ann') {
      var swRow = el('div', 'qz-ann-swatches qz-sticky-colors');
      ['n1', 'n2', 'n3', 'n4'].forEach(function (c) {
        var sw = el('button', 'qz-ann-swatch is-' + c + (st.color === c ? ' is-on' : ''));
        sw.type = 'button';
        sw.setAttribute('aria-label', '高亮颜色 ' + c);
        on(sw, 'click', function () {
          qsa('.qz-ann-swatch', swRow).forEach(function (x) { x.classList.remove('is-on'); });
          sw.classList.add('is-on');
          queueStickyColor(c);
        });
        swRow.appendChild(sw);
      });
      head.appendChild(swRow);
      var del = iconBtn('trash', '删除标注', 'qz-sticky-del');
      del.id = 'qz-sticky-del';
      on(del, 'click', function () { deleteStickyAnn(); });
      head.appendChild(del);
    } else {
      var clr = iconBtn('trash', '清空整题笔记', 'qz-sticky-clear');
      clr.id = 'qz-sticky-clear';
      on(clr, 'click', function () { clearStickyNote(); });
      head.appendChild(clr);
    }
    var x = iconBtn('close', '关闭笔记', 'qz-sticky-close');
    x.id = 'qz-sticky-close';
    on(x, 'click', function () { closeSticky(); });
    head.appendChild(x);
    box.appendChild(head);

    var body = el('div', 'qz-sticky-b');
    if (mode === 'ann') {
      body.appendChild(el('div', 'qz-sticky-quote', '“' + String(item.quote || '') + '”'));
    }
    var ta = el('textarea', 'qz-textarea qz-sticky-ta');
    ta.maxLength = 4000;
    ta.placeholder = mode === 'ann' ? '写下这条标注的提醒…' : '记下整题的记法、易错点、老师的一句话。';
    ta.value = text;
    body.appendChild(ta);
    var status = el('div', 'qz-sticky-status', '');
    body.appendChild(status);
    st.ta = ta;
    st.statusEl = status;
    if (mode === 'note') {
      function renderStale() {
        var oldBox = qs('.qz-sticky-stale', body);
        if (oldBox && oldBox.parentNode) { oldBox.parentNode.removeChild(oldBox); }
        var stale = annAllForQ(q).filter(function (it) { return annIsStale(q, it); });
        if (!stale.length) { return; }
        var staleBox = el('div', 'qz-sticky-stale');
        staleBox.appendChild(el('div', 'qz-sticky-stale-h', '原文锚点已更新 · 历史批注摘录'));
        stale.forEach(function (it) {
          var row = el('div', 'qz-sticky-stale-row');
          row.appendChild(el('span', null, '“' + String(it.quote || '') + '”' + (it.note ? ' · ' + String(it.note) : '')));
          var db = el('button', 'qz-btn is-sm is-soft qz-sticky-stale-del', '删除');
          db.type = 'button';
          on(db, 'click', function () {
            db.disabled = true;
            annDeleteRemote(it.id).then(function () {
              annRemoveLocal(it.id);
              renderStale();
              syncNoteTrigger(q);
              if (S.wb) { paintCard(); }
              toast('已删除历史批注');
            }).catch(function (err) {
              db.disabled = false;
              toast('删除失败：' + (err.message || '网络异常'), true);
            });
          });
          row.appendChild(db);
          staleBox.appendChild(row);
        });
        body.appendChild(staleBox);
      }
      renderStale();
    }
    box.appendChild(body);
    document.body.appendChild(box);
    stickyNode = box;
    stickyState = st;
    syncStickyShift(true);
    positionStickyMobile();
    on(ta, 'input', function () {
      if (stickyState !== st) { return; }
      st.text = ta.value || '';
      st.dirty = true;
      st.saveSeq++;
      setStickyStatus('正在保存…');
      if (st.timer) { clearTimeout(st.timer); st.timer = 0; }
      st.timer = setTimeout(function () {
        if (stickyState === st) {
          st.timer = 0;
          flushSticky();
        }
      }, 600);
    });
    var coarse = false;
    try {
      if (typeof window.matchMedia === 'function') {
        coarse = !!window.matchMedia('(pointer: coarse)').matches;
      }
    } catch (e0) {}
    var explicitFocus = o.focus === true;
    var shouldFocus = false;
    if (!coarse) {
      if (explicitFocus) { shouldFocus = true; }
      else if (mode === 'note' && !String(text || '').trim()) { shouldFocus = true; }
    }
    if (shouldFocus && typeof ta.focus === 'function') { ta.focus(); }
  }
  function bindStickyEvents() {
    if (annSelBound) { return; }
    annSelBound = true;
    on(document, 'pointerdown', function (e) {
      if (!stickyNode) { return; }
      var t = e && e.target;
      if (t && stickyNode.contains && stickyNode.contains(t)) { return; }
      var bub = qs('#qz-ann-bubble', document.body);
      if (bub && t && bub.contains && bub.contains(t)) { return; }
      closeSticky();
    });
    on(window, 'pagehide', function () { flushSticky(); });
    on(window, 'resize', function () { if (stickyNode) { positionStickyMobile(); } });
    if (window.visualViewport && typeof window.visualViewport.addEventListener === 'function') {
      window.visualViewport.addEventListener('resize', positionStickyMobile);
      window.visualViewport.addEventListener('scroll', positionStickyMobile);
    }
    on(document, 'selectionchange', function () {
      if (annSelTimer) { clearTimeout(annSelTimer); }
      annSelTimer = setTimeout(function () {
        annSelTimer = 0;
        if (!S.wb || stickyNode) { return; }
        var sel = null;
        try { sel = typeof window.getSelection === 'function' ? window.getSelection() : null; } catch (e) {}
        if (!sel || sel.isCollapsed) {
          /* iOS 在点击气泡按钮前会先折叠选区：交互中或 200ms 防抖窗口内绝不提前销毁气泡。 */
          if (bubbleInteracting) { return; }
          if (qs('#qz-ann-bubble', document.body)) { removeAnnBubble(); }
          return;
        }
        var anchorNode = sel.anchorNode || sel.focusNode;
        var ctx = annContextFromNode(anchorNode);
        if (!ctx) { return; }
        var snap = extractAnnSelection(ctx.q, ctx.field, ctx.node);
        if (snap) {
          annPendingSel = snap;
          annOpenBubble(snap);
        }
      }, 200);
    });
    on(window, 'scroll', function () {
      var bub = qs('#qz-ann-bubble', document.body);
      if (!bub || bubbleInteracting) { return; }
      var sy = num(window.scrollY, num(window.pageYOffset, 0));
      /* 纵向位移超过 16px 才隐藏：iOS 橡皮筋或弹键盘造成的 1–2px 微抖不闪没气泡。 */
      if (Math.abs(sy - annBubbleAtScrollY) > 16) { removeAnnBubble(); }
    }, { passive: true });
  }
  /* ── 11.5 题目纠错（#2） ─────────────────────────────────────────── */
  var FB_CATS = [
    ['answer', '答案有误'], ['stem', '题干有误'], ['option', '选项有误'],
    ['explain', '解析有误'], ['other', '其他问题']
  ];
  function isPrivateBank(q) {
    var bk = String((q && (q.bankKey || q.bank)) || '');
    var qid = String((q && q.qid) || '');
    return bk.indexOf('c_') === 0 || qid.indexOf('c_') === 0;
  }
  function openFeedbackDialog(q, opts) {
    if (!q || !q.qid) { return; }
    if (isPrivateBank(q)) {
      toast('私有自定义题库暂不支持向站长报错，可使用下方个人笔记自订', true);
      return;
    }
    var picked = 'answer';
    var body = el('div');
    body.appendChild(el('p', 'qz-sub', '题目：' + String(q.stem || '').slice(0, 80)));
    var cats = el('div', 'qz-fb-cats');
    FB_CATS.forEach(function (c) {
      var b = el('button', 'qz-pill qz-fb-cat' + (c[0] === picked ? ' is-on' : ''), c[1]);
      b.type = 'button';
      b.setAttribute('data-cat', c[0]);
      on(b, 'click', function () {
        picked = c[0];
        qsa('.qz-fb-cat', cats).forEach(function (x) { x.className = 'qz-pill qz-fb-cat'; });
        b.className = 'qz-pill qz-fb-cat is-on';
      });
      cats.appendChild(b);
    });
    body.appendChild(cats);
    var ta = el('textarea', 'qz-textarea qz-fb-detail');
    ta.placeholder = '写下具体问题（例如：答案应为 B，因为…）';
    body.appendChild(ta);
    var foot = footRow();
    var cancel = el('button', 'qz-btn', '取消');
    cancel.type = 'button';
    var send = el('button', 'qz-btn is-primary qz-fb-send', '提交纠错');
    send.type = 'button';
    foot.appendChild(cancel);
    foot.appendChild(send);
    var d = dialog('题目纠错', body, foot);
    on(cancel, 'click', function () { d.close(); });
    on(send, 'click', function () {
      send.disabled = true;
      apiPost(API + '/feedback', {
        qid: q.qid,
        bankId: String(q.bankKey || q.bank || ''),
        category: picked,
        detail: (ta.value || '').trim()
      }).then(function () {
        d.close();
        toast('已提交给站长，感谢反馈');
        if (opts && typeof opts.onSent === 'function') { opts.onSent(); }
      }).catch(function (err) {
        send.disabled = false;
        toast('提交失败：' + (err.message || '网络异常'), true);
      });
    });
  }
  function openFeedbackAdmin() {
    var body = el('div', 'qz-fb-admin');
    loading(body, '读取纠错收件箱');
    var d = dialog('纠错管理', body, null);
    function load() {
      clear(body);
      loading(body, '读取纠错收件箱');
      apiGet(API + '/feedback?scope=admin').then(function (r) {
        clear(body);
        var items = arr(r && r.items);
        var head = el('div', 'qz-row');
        head.appendChild(el('span', 'qz-dim',
          '待处理 ' + num(r && r.openCount, 0) + ' 条 · 共 ' + num(r && r.total, items.length) + ' 条'));
        body.appendChild(head);
        if (!items.length) { body.appendChild(el('p', 'qz-fb-empty', '暂时没有纠错记录')); return; }
        items.forEach(function (it) {
          var row = el('div', 'qz-fb-row');
          var h = el('div', 'qz-fb-row-h');
          var st = String(it.status || 'open');
          h.appendChild(el('span', 'qz-fb-status ' + (st === 'open' ? 'is-open' : 'is-resolved'),
            st === 'open' ? '待处理' : (st === 'ignored' ? '已忽略' : '已处理')));
          h.appendChild(el('span', 'qz-fb-meta',
            '#' + String(it.id) + ' · ' + String(it.category || '') + ' · ' + String(it.bankId || '')));
          row.appendChild(h);
          row.appendChild(el('div', 'qz-fb-stem', String(it.stemSnap || it.qid || '')));
          if (it.detail) { row.appendChild(el('div', 'qz-fb-meta', '反馈：' + String(it.detail))); }
          if (it.resolvedNote) { row.appendChild(el('div', 'qz-fb-meta', '处理备注：' + String(it.resolvedNote))); }
          var acts = el('div', 'qz-fb-acts');
          var ok = el('button', 'qz-btn is-sm is-primary qz-fb-resolve', '标为已处理');
          ok.type = 'button';
          on(ok, 'click', function () {
            ok.disabled = true;
            apiPatch(API + '/feedback/' + encodeURIComponent(String(it.id)),
              { status: 'resolved', resolvedNote: '' }).then(function () {
              toast('已标为已处理');
              load();
            }).catch(function (err) {
              ok.disabled = false;
              toast('操作失败：' + (err.message || '网络异常'), true);
            });
          });
          acts.appendChild(ok);
          var ign = el('button', 'qz-btn is-sm is-soft qz-fb-ignore', '忽略');
          ign.type = 'button';
          on(ign, 'click', function () {
            ign.disabled = true;
            apiPatch(API + '/feedback/' + encodeURIComponent(String(it.id)),
              { status: 'ignored', resolvedNote: '' }).then(function () {
              toast('已忽略');
              load();
            }).catch(function (err) {
              ign.disabled = false;
              toast('操作失败：' + (err.message || '网络异常'), true);
            });
          });
          acts.appendChild(ign);
          row.appendChild(acts);
          body.appendChild(row);
        });
      }).catch(function (err) {
        clear(body);
        body.appendChild(el('p', 'qz-fb-empty', '读取失败：' + (err.message || '网络异常')));
      });
    }
    load();
    return d;
  }

  function mergeUserState(q, us) {
    if (!us || !S.wb) { return; }
    var fav = pick(us, ['isFavorite'], undefined);
    if (fav !== undefined) { q.fav = !!fav; S.wb.fav[q.qid] = q.fav; }
    var wrong = pick(us, ['isWrongBook'], undefined);
    if (wrong !== undefined) { q.inWrong = !!wrong; S.wb.wrong[q.qid] = q.inWrong; }
    var note = pick(us, ['noteText'], undefined);
    if (note !== undefined) { q.noteText = String(note); S.wb.notes[q.qid] = q.noteText; }
    var wc = pick(us, ['wrongCount'], undefined);
    if (wc !== undefined) { q.wrongCount = num(wc, 0); }
    var st = pick(us, ['status'], undefined);
    if (st !== undefined) { q.status = num(st, 0); q.done = q.status !== 0; }
    var dup = pick(us, ['isDup'], undefined);
    if (dup !== undefined) { q.isDup = num(dup, 0); }
  }

  /* ── 11.4 关联本站笔记 ──────────────────────────────────────────── */

  /* plain 把服务端已经转义过的片段还原成纯文本。
     搜索接口的 snippetHtml 只带 <mark>，其余字符已由服务端转义（引号会以 &#34; 出现）。
     先剥标签再解码实体：反过来会把解码出的 < 当成标签吃掉。实体必须包含数字引用，
     否则屏幕上会出现字面的 &#34; —— 这正是读者反馈过的那一条。 */
  function plain(s) {
    var stripped = String(s == null ? '' : s).replace(/<[^>]*>/g, '');
    return stripped.replace(/&(#[0-9]+|#x[0-9a-fA-F]+|[a-zA-Z]+);/g, function (m, body) {
      if (body.charAt(0) === '#') {
        var code = body.charAt(1) === 'x' || body.charAt(1) === 'X'
          ? parseInt(body.slice(2), 16) : parseInt(body.slice(1), 10);
        if (!isFinite(code) || code <= 0 || code > 0x10FFFF) { return m; }
        try { return String.fromCodePoint(code); } catch (e) { return m; }
      }
      switch (body) {
        case 'amp': return '&';
        case 'lt': return '<';
        case 'gt': return '>';
        case 'quot': return '"';
        case 'apos': return "'";
        case 'nbsp': return ' ';
        default: return m;
      }
    });
  }

  function relQuery(q) {
    var parts = [];
    if (q.subjectName) { parts.push(q.subjectName); }
    var s = String(q.stem || '').replace(/[（）()【】\[\]，。、；：？！,.;:?!<>"'&\s]/g, ' ');
    var words = s.split(' ').filter(function (w) { return w.length >= 2; });
    for (var i = 0; i < words.length && i < 2; i++) { parts.push(words[i].slice(0, 12)); }
    return parts.join(' ').trim();
  }

  function searchNotes(kw, q) {
    function fallbackSearch() {
      if (!kw) { return Promise.resolve([]); }
      function one(section) {
        var url = '/api/blog/search?q=' + encodeURIComponent(kw) + '&limit=3';
        if (section) { url += '&section=' + encodeURIComponent(section); }
        return apiGet(url).then(function (r) { return arr(r && r.items); });
      }
      return one(ASK_SECTION).then(function (items) {
        if (items.length) { return items; }
        /* 栏目名对不上（站点改过栏目名）时兜底全站：宁可给三张不那么准的卡片，
           也不要因为一个硬编码的栏目名让「关联笔记」整块消失。 */
        return one('');
      });
    }
    if (q && q.qid) {
      return apiGet(API + '/questions/' + encodeURIComponent(q.qid) + '/related-notes')
        .then(function (r) {
          var items = arr(r && r.items);
          if (items.length) { return items; }
          return fallbackSearch();
        })
        .catch(function () { return fallbackSearch(); });
    }
    return fallbackSearch();
  }

  function ensureRelated(q) {
    var wb = S.wb;
    var host = qs('#qz-rel', cardScope(q));
    if (!relatedEnabled()) {
      if (host) { host.hidden = true; }
      return;
    }
    if (!host) { return; }
    if (q._rel) { renderRel(q, host); return; }
    if (q._relBusy) { return; }
    var kw = relQuery(q);
    if (!kw && !(q && q.qid)) { host.hidden = true; return; }
    q._relBusy = true;
    host.hidden = false;
    clear(host);
    host.appendChild(el('div', 'qz-rel-h', '正在找本站笔记…'));
    searchNotes(kw, q).then(function (items) {
      q._relBusy = false;
      q._rel = items;
      if (S.wb === wb && wb && wb.list[wb.idx] === q) {
        var curHost = qs('#qz-rel', cardScope(q));
        if (curHost) { renderRel(q, curHost); }
      }
    }).catch(function () {
      q._relBusy = false;
      if (S.wb === wb && wb && wb.list[wb.idx] === q) {
        var curHost = qs('#qz-rel', cardScope(q));
        if (curHost) { curHost.hidden = true; }
      }
    });
  }

  function renderRel(q, host) {
    var items = arr(q._rel);
    if (!items.length) { host.hidden = true; return; }
    host.hidden = false;
    clear(host);
    host.appendChild(el('div', 'qz-rel-h', '关联本站笔记'));
    var list = el('div', 'qz-rel-list');
    for (var i = 0; i < items.length && i < 3; i++) {
      var it = items[i] || {};
      var url = String(pick(it, ['targetUrl', 'url', 'href'], ''));
      if (!url) { continue; }
      var a = el('a', 'qz-rel-card');
      a.href = url;
      a.target = '_blank';
      a.rel = 'noopener';
      a.appendChild(el('span', 'qz-rel-t', String(pick(it, ['title', 'name'], '笔记'))));
      var head = String(pick(it, ['headingTitle', 'heading'], ''));
      if (head) { a.appendChild(el('span', 'qz-rel-hd', '# ' + head)); }
      var ex = plain(pick(it, ['snippetHtml', 'excerpt', 'snippet'], ''));
      if (ex) { a.appendChild(el('span', 'qz-rel-s', ex)); }
      list.appendChild(a);
    }
    if (!list.firstChild) { host.hidden = true; return; }
    host.appendChild(list);
  }


  /* ── 12. 作答 ──────────────────────────────────────────────────────
     判分以服务端为准。浏览器先判一次只是为了「点下去立刻有颜色」：
     等 300ms 才变色的按钮，读者会以为没点中，然后再点一次。
     /answer 的返回会覆盖本地判定；两边不一致时读者看到的是颜色改了一次，
     而不是分数莫名其妙地变了。 */

  /* questionTimeCapMs 是前端的分题型超时封顶。
     服务端会清洗异常耗时（M10），但那是事后；读者盯着一个跑了四十分钟的论述题
     应该当场看到封顶后的数字。主观题给得宽，选择题给得紧，A3/A4 的首问带读病例。 */
  function questionTimeCapMs(q) {
    var type = String((q && q.typeStr) || '');
    if (/论述|病例分析|病史采集/.test(type)) { return 300000; }
    if (/简答/.test(type)) { return 240000; }
    if (/名词解释/.test(type)) { return 180000; }
    if (q && q.groupType === 'a3a4') {
      return num(q.groupIndex, 1) <= 1 ? 180000 : 120000;
    }
    return 120000;
  }

  /* activeElapsed 是这道题的净作答毫秒数：切到后台的那段时间不算，
     超过分题型上限的部分也不算。
     读者去回一条消息再回来，不该被判成「读了十分钟」——那会把一次正常作答
     推到 M10 的异常耗时清洗里，连带污染每日时间预算。 */
  function activeElapsed(q) {
    var ms = num(q && q._activeMs, 0);
    if (q && q._activeSince) { ms += Math.max(0, Date.now() - num(q._activeSince, 0)); }
    return Math.min(Math.max(0, Math.round(ms)), questionTimeCapMs(q));
  }

  /* newAttemptId 每次出题生成一次。它是个人错因诊断的缓存键，
     因此同一道题的两轮回闪必须拿到两个不同的 id。 */
  function newAttemptId() {
    return 'a' + Date.now().toString(36) + '-' + String(Math.random()).slice(2, 10);
  }

  /* startAttemptClock 只负责「这一次计时从哪一刻开始」。它和 resetAttemptState 分开，
     因为重画一张题卡不是一次新作答：调字号、开乱序、展开解析都会重画，
     若每次重画都把 _shownAt 拍成「现在」，读了十分钟的题会变成刚翻开，
     elapsedMs 永远接近 0，服务端据此把每一次提交都当成蒙对。 */
  function startAttemptClock(q) {
    if (!q) { return; }
    q._shownAt = Date.now();
    q._activeMs = 0;
    q._activeSince = isFocusActive() ? Date.now() : 0;
  }

  /* resetAttemptState 是「这道题从来没有被答过」的唯一写法。
     重刷、回闪、撤回错判、取消掌握、换筛选、重开一场，六个入口都要把同一组状态清干净：
     少清一个 _attemptId，下一次提交就会撞上上一轮的诊断缓存；
     少清一个 _excluded，读者会在第二遍看到一堆自己没划过的叉。
     reason 只用于排查（谁清的），不参与任何判断。
     计时不在这一组里：它由 paintCard 在「第一次上屏」时起表，重画不动它。 */
  function resetAttemptState(q, reason) {
    if (!q) { return q; }
    q._attemptId = '';
    q._attemptPh = 'idle';
    q._excluded = {};
    q._exTrace = [];
    q._diag = null;
    q._diagBusy = false;
    q.answered = false;
    q.pending = [];
    q._selfAction = '';
    q._guess = false;
    q._sending = false;
    q._shownAt = 0;
    q._activeMs = 0;
    q._activeSince = 0;
    q._resetReason = String(reason || '');
    return q;
  }

  /* resetListState 把一整场题的作答态清回未答。换筛选、重开一场都走这一条，
     这样「这次重刷到底清没清干净」只有一个答案。 */
  function resetListState(wb, reason) {
    var list = (wb && wb.list) || [];
    for (var i = 0; i < list.length; i++) { resetAttemptState(list[i], reason); }
  }

  function copyMap(m) {
    var o = {};
    for (var k in (m || {})) {
      if (Object.prototype.hasOwnProperty.call(m, k)) { o[k] = m[k]; }
    }
    return o;
  }
  function snapQFields(q) {
    return {
      correct: q.correct, answered: q.answered, userChoice: q.userChoice,
      pending: arr(q.pending).slice(), correctAnswer: q.correctAnswer,
      _selfRating: q._selfRating, _open: q._open, revealed: q.revealed,
      _attemptId: q._attemptId, _attemptPh: q._attemptPh, _sending: q._sending,
      _excluded: copyMap(q._excluded), _exTrace: arr(q._exTrace).slice(),
      _diag: q._diag, _diagBusy: q._diagBusy, _shownAt: q._shownAt,
      _activeMs: q._activeMs, _activeSince: q._activeSince,
      _resetReason: q._resetReason, _reverting: q._reverting,
      srs: q.srs, status: q.status, done: q.done, wasCorrect: q.wasCorrect,
      lastChoice: q.lastChoice, fav: q.fav, inWrong: q.inWrong,
      wrongCount: q.wrongCount, noteText: q.noteText
    };
  }
  function restoreQFields(q, f) {
    if (!q || !f) { return; }
    for (var k in f) { if (Object.prototype.hasOwnProperty.call(f, k)) { q[k] = f[k]; } }
  }
  function snapAnswerState(q, wb) {
    return {
      q: snapQFields(q),
      wb: {
        done: wb.done, correct: wb.correct,
        answers: copyMap(wb.answers), state: copyMap(wb.state),
        wrong: copyMap(wb.wrong), srs: copyMap(wb.srs),
        requeue: copyMap(wb.requeue), idx: wb.idx, list: wb.list.slice()
      }
    };
  }
  function restoreAnswerState(q, wb, snap) {
    if (!q || !wb || !snap) { return; }
    var curQ = wb.list[wb.idx] || null;
    restoreQFields(q, snap.q);
    var ws = snap.wb;
    wb.done = ws.done; wb.correct = ws.correct;
    wb.answers = copyMap(ws.answers); wb.state = copyMap(ws.state);
    wb.wrong = copyMap(ws.wrong); wb.srs = copyMap(ws.srs);
    wb.requeue = copyMap(ws.requeue); wb.list = ws.list.slice();
    if (curQ) {
      var at = wb.list.indexOf(curQ);
      if (at >= 0) { wb.idx = at; }
      else { wb.idx = Math.max(0, Math.min(ws.idx, wb.list.length - 1)); }
    } else {
      wb.idx = ws.idx;
    }
  }
  function bumpOpSeq(q) {
    q._opSeq = num(q._opSeq, 0) + 1;
    return q._opSeq;
  }
  function isCurrentCard(wb, q) {
    return !!(wb && S.wb === wb && wb.list[wb.idx] === q);
  }

  function localJudge(q, choice, rating) {
    if (isSubjective(q)) { return num(rating, 0) >= 3; }
    var want = letters(q.answer);
    var got = letters(choice);
    return got !== '' && got === want;
  }

  /* pickOption 拿到的是屏幕上那一行的显示字母，提交给服务端的必须是题库原始字母：
     选项被重排后，画面上第三个按钮可能对应原始答案 B。 */
  function pickOption(q, dispKey, btn, e) {
    var wb = S.wb;
    if (!wb || wb.list[wb.idx] !== q || q.answered || S.recite) { return; }
    if (e && e.isTrusted !== false && wb._swipeBlockClickUntil && Date.now() < wb._swipeBlockClickUntil) { return; }
    /* 长按刚刚排除了这一项：它随后产生的那一次 click 不是「选答案」。 */
    if (q._lpFired) { q._lpFired = false; return; }
    var letter = (q._dispToOrig && q._dispToOrig[dispKey]) || dispKey;

    /* 直接点一个已被划掉的选项：先解除排除，再把它选成答案。
       读者划掉它之后又改主意，这一步必须一次完成——让他先找到那个叉再点正文，
       等于把一次改主意变成两次操作。 */
    if (excludedOn(q, letter)) {
      delete q._excluded[String(letter)];
      recordExclude(q, letter, dispKey, 'in');
      applyExcludeStates(q);
    }

    /* 考场不判分、不展开解析：只记下选择，交卷后统一判。
       在考场里把对错画出来，等于把一场模考变成一次练习。 */
    if (wb.mode === 'exam') {
      q.pending = q.pending || [];
      if (isMulti(q)) {
        var at = q.pending.indexOf(letter);
        if (at >= 0) { q.pending.splice(at, 1); } else { q.pending.push(letter); }
        wb.answers[q.qid] = q.pending.slice().sort().join('');
      } else {
        q.pending = [letter];
        wb.answers[q.qid] = letter;
      }
      applyOptionStates(q);
      paintBar();
      return;
    }

    if (isMulti(q)) {
      q.pending = q.pending || [];
      var i2 = q.pending.indexOf(letter);
      if (i2 >= 0) { q.pending.splice(i2, 1); } else { q.pending.push(letter); }
      applyOptionStates(q);
      paintBar();
      return;
    }

    answerObjective(q, letter);
  }

  function answerObjective(q, letter) {
    var wb = S.wb;
    if (!wb || q._sending) { return; }
    q.userChoice = letter;
    q.pending = [letter];
    q.correctAnswer = q.correctAnswer || q.answer;
    q.correct = localJudge(q, letter, 0);
    q.answered = true;
    applyOptionStates(q);
    refreshFold(q);
    paintBar();
    sendAnswer(q, letter, 0);
  }

  function submitMulti(q) {
    if (!q.pending || !q.pending.length) { toast('先勾选你认为正确的选项'); return; }
    var choice = q.pending.slice().sort().join('');
    q.userChoice = choice;
    q.correctAnswer = q.correctAnswer || q.answer;
    q.correct = localJudge(q, choice, 0);
    q.answered = true;
    applyOptionStates(q);
    refreshFold(q);
    paintBar();
    sendAnswer(q, choice, 0);
  }

  function submitSelfAction(q, action) {
    var wb = S.wb;
    if (!wb || q.answered || q._sending) { return; }
    var act = action === 'partial' ? 'partial' : 'dont_know';
    q._selfAction = act;
    q.userChoice = '';
    q.pending = [];
    q.correctAnswer = q.correctAnswer || q.answer;
    q.correct = false;
    q.answered = true;
    applyOptionStates(q);
    refreshFold(q);
    paintBar();
    if (wb.mode !== 'plan' && act === 'dont_know') { toast('已记入错题本'); }
    sendAnswer(q, '', 0, act);
  }

  /* 主观题自评。三个键是等宽的拇指区，>=48px 高：
     读者是在手机上、用一只手、在走路时点它们。 */
  function rateSubjective(q, rating, cls) {
    var wb = S.wb;
    if (!wb || q.answered) { return; }
    q.answered = true;
    q._selfRating = num(rating, 0);
    q.correct = num(rating, 0) >= 3;
    q.userChoice = '';
    refreshFold(q);
    paintBar();
    sendAnswer(q, '', rating);
    /* 只有计划队列会把错题克隆插入后续回闪。搜题/错题本里的一次自评不进队列。 */
    if (!q.correct && wb.mode !== 'plan') {
      toast('已记入错题本');
    }
    /* 掌握 260ms 必跳：读者已经显式宣布这道题会了，这一步与「自动跳题」偏好无关。
       不会 / 模糊 只在开了自动跳题时才走，节奏由偏好决定——否则一次误触
       就会把还没想完的题抢走。 */
    if (num(rating, 0) >= 4) { scheduleNext(260, q); }
    else if (S.prefs.autoNext && wb.mode !== 'exam') {
      scheduleNext(normalizeAutoNextDelay(S.prefs.autoNextDelayMs), q);
    }
  }

  /* srsCardIsGone 回答「这一次退回之后，这道题还算不算一张记忆卡片」。
     后端会把零稳定度的卡片从 quiz_srs_cards 里删掉：/answer/retract（misclick）回 null，
     /srs/adjust unmaster 回 unmasteredToPending 且 reps/stability/nextIntervalDays 全为 0。
     卡片已经没了却还在 wb.srs 里留着，读者立刻重答时 sendAnswer 会照旧发 isSrs: true，
     新学/复习计数当场错位，SRS 条也会印上一份脏数据。 */
  function srsCardIsGone(nextSrs) {
    if (!nextSrs) { return true; }
    if (!nextSrs.unmasteredToPending) { return false; }
    return !(num(nextSrs.reps, 0) > 0 || num(nextSrs.stability, 0) > 0 ||
      num(nextSrs.nextIntervalDays, 0) > 0);
  }

  function dropSrsCard(wb, q, nextSrs) {
    if (srsCardIsGone(nextSrs)) {
      delete wb.srs[q.qid];
      q.srs = null;
      return;
    }
    wb.srs[q.qid] = nextSrs;
    q.srs = nextSrs;
  }

  /* resetSubjectivePending 把一道主观题退回「未作答、解析仍展开」。
     底栏的「已掌握 √」与 SRS 条的「已掌握 √」是同一个动作的两个入口，因此共用这一份：
     清作答态、退回进度、换新 attemptId 重起表，三个自评键重新出现。 */
  function applySubjectiveUnmaster(q, nextSrs, hadMastered) {
    var wb = S.wb;
    if (!wb || !q) { return; }
    dropSrsCard(wb, q, nextSrs);
    resetAttemptState(q, 'unmaster');
    q._selfRating = 0;
    q.correct = false;
    q.revealed = true;
    q._open = true;
    q.userChoice = '';
    delete wb.state[q._iid];
    delete wb.answers[q.qid];
    delete wb.wrong[q.qid];
    if (wb.done > 0) { wb.done--; }
    if (hadMastered && wb.correct > 0) { wb.correct--; }
    q._attemptId = newAttemptId();
  }

  function resetSubjectivePending(q, nextSrs, hadMastered) {
    var wb = S.wb;
    if (!wb || !q) { return; }
    applySubjectiveUnmaster(q, nextSrs, hadMastered);
    paintCard();
    paintBar();
    toast('已取消掌握，恢复正常复习');
  }

  /* unmasterSubjective 收回一次「掌握」自评：底栏的「已掌握 √」再点一次就是它。 */
  function unmasterSubjective(q, btn) {
    var wb = S.wb;
    if (!wb || !q) { return; }
    if (btn) { btn.disabled = true; }
    var wasCorrect = !!q.correct;
    var attemptId = String(q._attemptId || '');
    var snap = snapAnswerState(q, wb);
    var seq = bumpOpSeq(q);
    applySubjectiveUnmaster(q, null, wasCorrect);
    if (isCurrentCard(wb, q)) {
      paintCard();
      paintBar();
    }
    apiPost(API + '/srs/adjust', {
      qid: q.qid, planId: wb.planID || '', action: 'unmaster', rating: 0,
      attemptId: attemptId
    }).then(function (next) {
      if (S.wb !== wb) { return; }
      if (seq !== q._opSeq) { return; }
      dropSrsCard(wb, q, next);
      if (isCurrentCard(wb, q)) { refreshSrs(q); }
      toast('已取消掌握，恢复正常复习');
    }).catch(function (err) {
      if (seq !== q._opSeq) {
        toast('取消掌握失败：' + (err.message || '网络异常'), true);
        return;
      }
      restoreAnswerState(q, wb, snap);
      if (isCurrentCard(wb, q)) {
        paintCard();
        paintBar();
      }
      toast('取消掌握失败：' + (err.message || '网络异常'), true);
    });
  }

  /* setAttemptPhase 把一次提交的三态画到一个不会消失的地方：
     sending（已发出）-> retryable（网关/网络错，正在无感重试）-> failed（放弃了，给出结论）。
     重试期间绝不能先本地 applyResult：那次作答还没落地，wb.done++ 会让进度条
     比服务端先走一步，而重试失败时它又不会自己退回来。 */
  function setAttemptPhase(q, phase, attempt) {
    if (!q) { return; }
    q._attemptPh = String(phase || '');
    q._attemptRetry = num(attempt, 0);
    var wb = S.wb;
    if (!wb || wb.list[wb.idx] !== q) { return; }
    var host = cardScope(q);
    if (!host) { return; }
    var n = qs('#qz-attempt-ph', host);
    if (!n) {
      n = el('div', 'qz-attempt-ph');
      n.id = 'qz-attempt-ph';
      n.hidden = true;
      host.appendChild(n);
    }
    var txt = '';
    if (q._attemptPh === 'retryable') {
      txt = '网络波动，正在重试（第 ' + num(q._attemptRetry, 1) + ' 次）…';
    } else if (q._attemptPh === 'failed') {
      txt = '这次作答没能同步';
    } else if (q._attemptPh === 'sending') {
      txt = '';
    }
    n.textContent = txt;
    n.hidden = !txt;
  }

  function sendAnswer(q, choice, rating, action, opts) {
    var wb = S.wb;
    if (!wb) { return; }
    var seq = (opts && opts.seq !== undefined) ? opts.seq : bumpOpSeq(q);
    q._sending = true;
    setAttemptPhase(q, 'sending');
    var payload = {
      qid: q.qid,
      choice: choice || '',
      rating: num(rating, 0),
      mode: wb.mode,
      scopeKey: wb.scopeKey || '',
      planId: wb.planID || '',
      index: wb.idx,
      /* isSrs 的意思是「这是一次计划内的复习」，不是「我在计划模式里答题」。
         一道题有没有记忆卡片，才是它属于复习堆还是新题堆的唯一依据；
         整个计划模式都传 true 会让每日新学配额永远不减少。 */
      isSrs: !!q.srs,
      isFlashback: !!q._isFlashback,
      /* flashbackSeq 是这道题在服务端下发的穿插队列中的位置，只用于校验；
         elapsedMs 是净作答耗时（切后台的时间不算），服务端把「比读完题干还快」的提交当作蒙对。
         没有出题时刻（例如直接提交的旧路径）时发 0，而不是一个纪元以来的毫秒数。 */
      flashbackSeq: q._isFlashback ? num(q._fbSeq, num(q._flashRound, 0)) : 0,
      elapsedMs: activeElapsed(q),
      /* attemptId 是这一次作答的唯一标识：个人错因诊断以它为缓存键，
         同一次作答因此绝不会被诊断两次。 */
      attemptId: String(q._attemptId || '')
    };
    if (action) { payload.action = action; }
    /* 排除过程按发生顺序上报，字母已由 perm⁻¹ 还原成题库自己的字母。
       finalExcluded 是提交那一刻仍被划掉的字母——两者合起来才是「读者怎么想的」。 */
    var trace = arr(q._exTrace);
    if (trace.length) { payload.excludedTrace = trace; }
    var stillOut = [];
    for (var exKey in (q._excluded || {})) {
      if (Object.prototype.hasOwnProperty.call(q._excluded, exKey) && q._excluded[exKey]) {
        stillOut.push(exKey);
      }
    }
    if (stillOut.length) { payload.finalExcluded = stillOut; }
    return apiPost(API + '/answer', payload, {
      onRetry: function (n) { setAttemptPhase(q, 'retryable', n); },
      onGiveUp: function () {
        /* 只有「真的重试过又放弃」才说同步失败；4xx 是服务端明确拒绝，那一句由 toast 说。 */
        setAttemptPhase(q, q._attemptPh === 'retryable' ? 'failed' : 'idle');
      }
    }).then(function (r) {
      q._sending = false;
      if (S.wb !== wb) { return r; }
      setAttemptPhase(q, 'done');
      if (seq === q._opSeq) { applyResult(q, r, choice, rating, action, seq); }
      return r;
    }).catch(function (err) {
      q._sending = false;
      if (S.wb !== wb) { return null; }
      if (seq !== q._opSeq) { return null; }
      if (opts && typeof opts.onFail === 'function') {
        opts.onFail(err);
        return null;
      }
      /* 服务端不可达时仍然本地判一次：读者至少能看到对错与解析。
         代价是这一次的进度没上云，所以必须说出来，而不是静静地把分数留在本地。 */
      applyResult(q, null, choice, rating, action, seq);
      toast('这次作答没能同步：' + (err.message || '网络异常'), true);
      return null;
    });
  }

  /* applyDailyStats 只存服务端回来的三口径计数：本场由前端自己数，
     今日计划累计去重与今日全站去重只有服务端知道（跨设备、跨场次）。 */
  function applyDailyStats(d) {
    if (!d) { return; }
    S.daily = {
      dayYmd: String(pick(d, ['dayYmd'], '') || ''),
      planUnique: num(pick(d, ['planTodayUniqueDone'], 0), 0),
      profileUnique: num(pick(d, ['profileTodayUniqueDone'], 0), 0),
      planDone: num(pick(d, ['planTodayDone'], 0), 0),
      profileDone: num(pick(d, ['profileTodayDone'], 0), 0)
    };
  }

  /* markLearned 是「这题我会」的唯一入口。它并不是一个判定：请求走 /answer 的
     action: "learned"，服务端因此仍会记一行日志、把卡片排到毕业，而不是把它从历史里抹掉。
     误按的代价必须在原地就能撤：10 秒内点一处，题回到刚才的样子，并且回到它自己那一题。 */
  function markLearned(q, btn) {
    var wb = S.wb;
    if (!wb || !q || q._sending) { return; }
    if (btn) { btn.disabled = true; }
    var attemptId = String(q._attemptId || '');
    var backIdx = wb.idx;
    var wasAnswered = !!q.answered;
    var snap = snapAnswerState(q, wb);
    var seq = bumpOpSeq(q);
    var isCur = isCurrentCard(wb, q);
    q.correctAnswer = q.correctAnswer || q.answer;
    q.correct = true;
    q.answered = true;
    q.userChoice = '';
    q.pending = [];
    wb.answers[q.qid] = '';
    if (!wasAnswered) { wb.done++; }
    wb.state[q._iid] = 'ok';
    if (isCur) {
      applyOptionStates(q);
      refreshSrs(q);
      paintBar();
      paintProg();
      paintCount();
    }
    sendAnswer(q, '', 0, 'learned', {
      seq: seq,
      onFail: function (err) {
        if (seq !== q._opSeq) {
          toast('操作失败：' + (err.message || '网络异常'), true);
          return;
        }
        restoreAnswerState(q, wb, snap);
        if (isCurrentCard(wb, q)) {
          paintCard();
          paintBar();
        }
        toast('操作失败：' + (err.message || '网络异常'), true);
      }
    }).then(function (r) {
      if (S.wb !== wb) { return; }
      if (!r) { return; }
      applyDailyStats(r.dailyStats);
      toastAction('已标为已会 · 今日不再推送', '撤回', function () {
        retractAnswer(q, attemptId, 'undo_learned', backIdx);
      }, 10000);
    });
  }

  /* markLearnedStandalone 是错题本/搜题行这类「不在沉浸会话里」的已会入口：
     同一条 POST /answer { action: "learned" }，同样带 10 秒撤回。 */
  function markLearnedStandalone(q, btn, onDone) {
    if (!q || !q.qid) { return; }
    var attemptId = newAttemptId();
    if (btn) { btn.disabled = true; }
    var seq = bumpOpSeq(q);
    var snap = snapQFields(q);
    q.status = 4;
    q.done = true;
    q.wasCorrect = true;
    q.answered = true;
    q.correct = true;
    apiPost(API + '/answer', {
      qid: q.qid, choice: '', rating: 0, mode: 'wrong', scopeKey: '', planId: '',
      index: 0, isSrs: !!q.srs, action: 'learned', attemptId: attemptId
    }).then(function (r) {
      if (seq !== q._opSeq) { return; }
      if (r && r.dailyStats) { applyDailyStats(r.dailyStats); }
      if (onDone) { onDone(r, false); }
      toastAction('已标为已会 · 今日不再推送', '撤回', function () {
        apiPost(API + '/answer/retract', {
          qid: q.qid, attemptId: attemptId, reason: 'undo_learned', planId: ''
        }).then(function (rr) {
          if (rr && rr.dailyStats) { applyDailyStats(rr.dailyStats); }
          if (onDone) { onDone(rr, true); }
          toast('已撤回「已会」，这道题回到队列');
        }).catch(function (err) {
          toast('撤回失败：' + (err.message || '网络异常'), true);
        });
      }, 10000);
    }).catch(function (err) {
      if (seq === q._opSeq) {
        restoreQFields(q, snap);
        if (btn) { btn.disabled = false; }
      }
      toast('操作失败：' + (err.message || '网络异常'), true);
    });
  }

  /* retractAnswer 是「撤回一次已记录的作答」的唯一出口。reason 决定标签：
     undo_learned（误按已会）与 misclick（点错行）在服务端是同一套还原，
     因此两个入口共用一个请求形状，差异只在文案与要不要把题退回去。 */
  function retractAnswer(q, attemptId, reason, backIdx) {
    var wb = S.wb;
    if (!wb || !q) { return; }
    var wasCorrect = !!q.correct;
    apiPost(API + '/answer/retract', {
      qid: q.qid,
      attemptId: String(attemptId || ''),
      reason: String(reason || 'misclick'),
      planId: wb.planID || ''
    }).then(function (r) {
      if (S.wb !== wb) { return; }
      var us = (r && (r.restoredUserState || r.userState)) || null;
      resetAttemptState(q, reason);
      q._attemptId = newAttemptId();
      q.correct = false;
      q.userChoice = '';
      q.revealed = false;
      q._selfRating = 0;
      delete wb.state[q._iid];
      delete wb.answers[q.qid];
      if (wb.done > 0) { wb.done--; }
      if (wasCorrect && wb.correct > 0) { wb.correct--; }
      if (us) {
        mergeUserState(q, us);
        if (us.isWrongBook === true) { wb.wrong[q.qid] = true; } else { delete wb.wrong[q.qid]; }
      }
      dropSrsCard(wb, q, r && (r.restoredSrs || r.srs));
      applyDailyStats(r && r.dailyStats);
      if (num(backIdx, -1) >= 0 && num(backIdx, 0) < wb.list.length) { wb.idx = num(backIdx, 0); }
      paintCard();
      paintBar();
      toast(reason === 'undo_learned' ? '已撤回「已会」，这道题回到队列' : '已撤回这次判定，请重新作答');
    }).catch(function (err) {
      toast('撤回失败：' + (err.message || '网络异常'), true);
    });
  }

  function applyResult(q, r, choice, rating, action, seq) {
    var wb = S.wb;
    if (!wb) { return; }
    var isCurrent = (S.wb === wb && wb.list[wb.idx] === q);
    var domOK = isCurrent && (seq === undefined || seq === q._opSeq);
    /* 服务端拒绝一次回闪（序号不符，或耗时不可能）时丢弃这次判定：不判分、不计数，
       并如实告诉读者今天已经回闪够三次，而不是让他对着一个没有反馈的按钮反复点。 */
    if (r && r.flashbackRejected) {
      q._sending = false;
      q.answered = false;
      q.pending = [];
      if (domOK) {
        toast('今日已巩固 6 轮，暂入明日继续复习');
        paintBar();
      }
      return;
    }
    /* #7 服务端说这张卡今日六轮回闪已用完：温和移出今日队列，而不是留在原地反复点。 */
    if (r && r.flashbackCapReached) {
      q._sending = false;
      q._capReached = true;
      if (r.srs) { wb.srs[q.qid] = r.srs; q.srs = r.srs; }
      if (r.dailyStats) { applyDailyStats(r.dailyStats); }
      toast('今日已巩固 6 轮，暂入明日继续复习');
      for (var ci = wb.list.length - 1; ci >= wb.idx; ci--) {
        if (wb.list[ci] && wb.list[ci].qid === q.qid) { wb.list.splice(ci, 1); }
      }
      if (domOK) {
        if (wb.idx >= wb.list.length) { finishWB(); return; }
        paintCard('next');
        paintBar();
      }
      return;
    }
    /* 主观题无法自动判分，服务端要求显式自评：把题退回未答状态并说清楚要做什么，
       而不是留在「已提交」的样子里。 */
    if (r && r.needsRating) {
      q._sending = false;
      q.answered = false;
      q.pending = [];
      if (domOK) {
        toast('请先选择自评档位');
        paintBar();
      }
      return;
    }
    var prevAnswered = !!q.answered;
    var prevCorrect = !!q.correct;
    var prevChoice = String(q.userChoice == null ? '' : q.userChoice);
    var prevAnswer = String(q.correctAnswer || q.answer || '');
    var correct = action ? false : (r ? !!r.correct : localJudge(q, choice, rating));
    /* 「已会」不是一个判定：服务端把卡片推到毕业，这里把这一格涂成已掌握。
       它不计正确率（读者没有作答），也不排回闪。 */
    if (action === 'learned') {
      var learnedWant = r && r.correctAnswer ? String(r.correctAnswer) : q.answer;
      var learnedSame = domOK && prevAnswered && prevCorrect === true &&
        prevChoice === '' && prevAnswer === String(learnedWant || '');
      q.correctAnswer = learnedWant;
      q.correct = true;
      q.answered = true;
      q.userChoice = '';
      q.pending = [];
      wb.answers[q.qid] = '';
      if (!prevAnswered) { wb.done++; }
      wb.state[q._iid] = 'ok';
      if (r && r.userState) { mergeUserState(q, r.userState); }
      if (r && r.srs) { wb.srs[q.qid] = r.srs; q.srs = r.srs; }
      if (r && r.dailyStats) { applyDailyStats(r.dailyStats); }
      if (!domOK) { return; }
      if (learnedSame) {
        refreshSrs(q);
        paintProg();
        paintCount();
        return;
      }
      applyOptionStates(q);
      refreshSrs(q);
      paintBar();
      return;
    }
    var want = r && r.correctAnswer ? String(r.correctAnswer) : q.answer;
    var same = domOK && prevAnswered && prevCorrect === correct &&
      prevChoice === String(choice || '') && prevAnswer === String(want || '');
    q.correctAnswer = want;
    q.correct = correct;
    q.answered = true;
    q.userChoice = choice || '';
    q.pending = [];
    wb.answers[q.qid] = choice || '';
    wb.done++;
    if (correct) { wb.correct++; }

    if (action === 'partial') {
      wb.state[q._iid] = 'warn';
    } else if (action === 'dont_know') {
      wb.state[q._iid] = 'bad';
    } else if (isSubjective(q)) {
      wb.state[q._iid] = correct ? 'ok' : (num(rating, 0) === 2 ? 'warn' : 'bad');
    } else {
      wb.state[q._iid] = correct ? 'ok' : 'bad';
    }

    if (r && r.userState) { mergeUserState(q, r.userState); }
    if (r && r.srs) { wb.srs[q.qid] = r.srs; q.srs = r.srs; }
    if (r && r.dailyStats) { applyDailyStats(r.dailyStats); }
    if (!correct) { wb.wrong[q.qid] = true; }
    if (q._isFlashback) {
      if (correct) {
        q._dayStreak = Math.max(num(q._dayStreak, 0) + 1, num(r && r.srs && r.srs.dayStreak, 0));
      } else {
        q._dayStreak = 0;
      }
    }
    if (wb.mode === 'plan' && !correct) {
      var gap = (action === 'partial' || (isSubjective(q) && num(rating, 0) === 2)) ? 3 : 2;
      requeueFlashback(q, gap);
    }

    if (!domOK) { return; }
    if (same) {
      refreshSrs(q);
      paintProg();
      paintCount();
    } else {
      applyOptionStates(q);
      refreshFold(q);
      refreshSrs(q);
      paintBar();
    }
    if (correct && r && r.quickSlashed === true) {
      var qsAttempt = String(r.attemptId || q._attemptId || '');
      var qsBackIdx = wb.idx;
      toastAction('快斩已掌握（可撤回）', '撤回', function () {
        retractAnswer(q, qsAttempt, 'undo_learned', qsBackIdx);
      }, 10000);
    }
    if (correct && S.prefs.autoNext && wb.mode !== 'exam') {
      scheduleNext(normalizeAutoNextDelay(S.prefs.autoNextDelayMs), q);
    }
  }

  /* 会话内回闪的阶梯：第 1/2/3 次的题距是 2/2/1，时间阈值是 10/5/3 分钟。
     距上一次失败已经超过阈值时立刻出列（下一题就是它），否则按题距插队：
     刚答错就马上重问一遍，读者只会凭短期记忆点对，那不是巩固。
     计划模式里不会/部分会/答错/蒙对的题都会克隆一份插进队列，直到本轮答对过关。
     每题每轮上限 3 次。 */
  var FLASH_GAPS = [2, 5, 10];
  var FLASH_WAIT_MS = [10 * 60 * 1000, 5 * 60 * 1000, 3 * 60 * 1000];
  var FLASH_MAX_ROUNDS = 6;

  function requeueFlashback(q, gap) {
    var wb = S.wb;
    if (!wb) { return; }
    var round = num(wb.requeue[q.qid], 0) + 1;
    if (round > FLASH_MAX_ROUNDS) {
      toast('今日已巩固 6 轮，暂入明日继续复习');
      return;
    }
    wb.requeue[q.qid] = round;
    /* #7 渐进阶梯 [2, 5, 10]：答错传 2 直接回 +2；其余按当日轮次取阶梯。 */
    var ladder = FLASH_GAPS[Math.min(Math.max(round - 1, 0), FLASH_GAPS.length - 1)];
    var gapN = gap === 2 ? 2 : Math.max(2, ladder);
    var clone = {};
    for (var k in q) {
      if (Object.prototype.hasOwnProperty.call(q, k)) { clone[k] = q[k]; }
    }
    clone._iid = q._iid + 'r' + round;
    clone._isFlashback = true;
    /* _parentIid 指向原题：「点错 / 看错」撤回时要靠它找到并拆掉这个克隆。 */
    clone._parentIid = q._iid;
    clone._flashRound = round;
    clone._fbSeq = num(q._fbSeq, num(q.srs && q.srs.flashbackSeq, 0)) + 1;
    clone._dayReps = round;
    clone._dayStreak = 0;
    clone._failedAt = Date.now();
    clone.answered = false;
    clone.picked = '';
    clone.userChoice = '';
    clone.revealed = false;
    clone.correct = false;
    clone._open = undefined;
    clone._rel = null;
    clone._relBusy = false;
    clone._guessedRequeued = false;
    /* 回闪是另一次作答：新的 attemptId、空的排除过程、重新起表的计时。
       把上一轮的排除态带进来，会让读者在第二遍看到一堆自己没划过的叉。
       计时也不在这里起：clone._shownAt 为 0，第一次上屏时由 paintCard 起表。 */
    resetAttemptState(clone, 'flashback');
    clone._lpFired = false;
    clone._cardEl = null;
    /* 距上次失败已经很久，说明这不是「刚问过又错」，而是真的忘了：立刻出列。
       队列末尾余量不足时不再干等空白定时器，直接顺延插到当前队列末尾按序巩固。 */
    var waited = num(q._failedAt, 0) ? (Date.now() - num(q._failedAt, 0)) : 0;
    var waitIdx = Math.min(round - 1, FLASH_WAIT_MS.length - 1);
    var wantAt = waited > FLASH_WAIT_MS[waitIdx] ? wb.idx + 1 : wb.idx + 1 + gapN;
    var insertAt = wantAt < wb.list.length ? wantAt : wb.list.length;
    var isMid = insertAt < wb.list.length;
    wb.list.splice(insertAt, 0, clone);
    /* 队列变长了，顶栏计数与进度条必须当场重算：它们读的是 list.length，
       而这次并没有换题（paintCard 不会被调用）。 */
    paintProg();
    paintCount();
    toast(isMid
      ? '将在 ' + gapN + ' 题后回闪（今日第 ' + round + '/' + FLASH_MAX_ROUNDS + ' 次）'
      : '已排入本轮末回闪');
  }

  /* revertMisclick 是「点错 / 看错」的整个事务：撤回服务端判定、拆掉这次失败插入的回闪克隆、
     把这道题退回未作答。读者手滑点到隔壁行，不该在成绩里留下一条错题，
     也不该在几题之后被一个自己从没真正答过的克隆再问一遍。 */
  function revertMisclick(q, btn) {
    var wb = S.wb;
    if (!wb || !q || q._reverting) { return; }
    var attemptId = String(q._attemptId || '');
    var wasCorrect = !!q.correct;
    var snap = snapAnswerState(q, wb);
    var seq = bumpOpSeq(q);
    q._reverting = true;
    if (btn) { btn.disabled = true; }
    /* 乐观撤回：先拆回闪克隆、退进度、把题退回未作答，请求在后台跑。 */
    for (var i = wb.list.length - 1; i > wb.idx; i--) {
      var it = wb.list[i];
      if (it && it._isFlashback && it._parentIid === q._iid && !it.answered) {
        wb.list.splice(i, 1);
        wb.requeue[q.qid] = Math.max(0, num(wb.requeue[q.qid], 0) - 1);
      }
    }
    if (wb.done > 0) { wb.done--; }
    if (wasCorrect && wb.correct > 0) { wb.correct--; }
    delete wb.state[q._iid];
    delete wb.wrong[q.qid];
    resetAttemptState(q, 'misclick');
    q.correct = false;
    q.userChoice = '';
    q._selfRating = 0;
    q._open = undefined;
    q._attemptId = newAttemptId();
    delete wb.answers[q.qid];
    dropSrsCard(wb, q, null);
    if (isCurrentCard(wb, q)) {
      paintCard();
      paintBar();
    }
    apiPost(API + '/answer/retract', {
      qid: q.qid,
      attemptId: attemptId,
      reason: 'misclick',
      planId: wb.planID || ''
    }).then(function (r) {
      q._reverting = false;
      if (S.wb !== wb) { return; }
      if (seq !== q._opSeq) { return; }
      var us = (r && (r.restoredUserState || r.userState)) || null;
      if (us) { mergeUserState(q, us); }
      if (us && us.isWrongBook === true) { wb.wrong[q.qid] = true; } else { delete wb.wrong[q.qid]; }
      var keptChoice = String((us && us.lastChoice) || '');
      if (keptChoice) { wb.answers[q.qid] = keptChoice; } else { delete wb.answers[q.qid]; }
      dropSrsCard(wb, q, r && (r.restoredSrs || r.srs));
      applyDailyStats(r && r.dailyStats);
      if (isCurrentCard(wb, q)) { refreshSrs(q); }
      toast('已撤回错判，请重新作答');
    }).catch(function (err) {
      if (seq !== q._opSeq) {
        toast('撤回失败：' + (err.message || '网络异常'), true);
        return;
      }
      restoreAnswerState(q, wb, snap);
      q._reverting = false;
      if (isCurrentCard(wb, q)) {
        paintCard();
        paintBar();
      }
      toast('撤回失败：' + (err.message || '网络异常'), true);
    });
  }

  function scheduleNext(delay, qToken) {
    var wb = S.wb;
    if (!wb) { return; }
    if (wb.autoTimer) { clearTimeout(wb.autoTimer); }
    var token = wb.idx;
    var targetQ = qToken || wb.list[wb.idx];
    var ms = num(delay, 600);
    if (ms <= 0) { ms = 600; }
    wb.autoTimer = setTimeout(function () {
      wb.autoTimer = 0;
      /* 手动切过题或题卡已替换就不再自动跳：读者已经用行动表示他要看别的题。 */
      if (S.wb !== wb || wb.idx !== token || wb.list[wb.idx] !== targetQ) { return; }
      go(wb.idx + 1);
    }, ms);
  }

  function toggleFav(q, btn) {
    var wb = S.wb;
    if (!wb) { return; }
    var next = !wb.fav[q.qid];
    wb.fav[q.qid] = next;
    q.fav = next;
    /* 乐观切换：星标先填上，请求在后台跑。等 200ms 再变，读者会以为没点中。 */
    if (btn) {
      btn.innerHTML = svg(next ? 'starOn' : 'star');
      if (next) { btn.classList.add('is-on'); } else { btn.classList.remove('is-on'); }
      btn.setAttribute('aria-label', next ? '取消收藏' : '收藏');
    }
    apiPost(API + '/meta', { qid: q.qid, isFavorite: next }).then(function (us) {
      if (us) { mergeUserState(q, us); }
      toast(next ? '已收藏' : '已取消收藏');
    }).catch(function (err) {
      wb.fav[q.qid] = !next;
      q.fav = !next;
      if (btn) {
        btn.innerHTML = svg(!next ? 'starOn' : 'star');
        if (!next) { btn.classList.add('is-on'); } else { btn.classList.remove('is-on'); }
      }
      toast('收藏失败：' + (err.message || '网络异常'), true);
    });
  }


  /* ── 13. 答题卡 ────────────────────────────────────────────────────
     桌面端默认收起，按 G 或点顶栏计数才从右侧滑出；手机是底部半屏（样式表里
     .qz-sheetp 在 860px 以下换成 bottom 抽屉）。关闭先去 .is-open、等过渡结束再摘节点。 */

  var sheetNode = null;

  function buildSheetGrid(grid, wb) {
    clear(grid);
    for (var i = 0; i < wb.list.length; i++) {
      var q = wb.list[i];
      var b = el('button', 'qz-grid-b', String(i + 1));
      b.type = 'button';
      b.setAttribute('data-idx', String(i));
      b.setAttribute('data-s', wb.state[q._iid] || 'todo');
      if (i === wb.idx) { b.setAttribute('data-cur', '1'); }
      if (wb.marked[q._iid]) { b.setAttribute('data-mark', '1'); }
      grid.appendChild(b);
    }
  }

  function updateSheet(wb) {
    if (!sheetNode || !wb) { return; }
    var badge = qs('.qz-sheetp-h .qz-badge', sheetNode);
    if (badge) { badge.textContent = (wb.idx + 1) + ' / ' + wb.list.length; }
    var grid = qs('.qz-grid', sheetNode);
    if (!grid) { return; }
    if (grid.children.length !== wb.list.length) {
      buildSheetGrid(grid, wb);
      return;
    }
    for (var i = 0; i < wb.list.length; i++) {
      var q = wb.list[i];
      var b = grid.children[i];
      if (!q || !b) { continue; }
      b.setAttribute('data-s', wb.state[q._iid] || 'todo');
      if (i === wb.idx) { b.setAttribute('data-cur', '1'); } else { b.removeAttribute('data-cur'); }
      if (wb.marked[q._iid]) { b.setAttribute('data-mark', '1'); } else { b.removeAttribute('data-mark'); }
    }
  }

  function openSheet() {
    var wb = S.wb;
    if (!wb || sheetNode) { return; }

    var side = el('aside', 'qz-sheetp qz-float');
    side.setAttribute('aria-label', '答题卡');

    var h = el('div', 'qz-sheetp-h');
    h.appendChild(document.createTextNode('答题卡'));
    h.appendChild(el('span', 'qz-badge', (wb.idx + 1) + ' / ' + wb.list.length));
    var x = iconBtn('close', '收起答题卡');
    on(x, 'click', function () { toggleSheet(); });
    h.appendChild(x);
    side.appendChild(h);

    var body = el('div', 'qz-sheetp-b');
    var grid = el('div', 'qz-grid');
    buildSheetGrid(grid, wb);
    on(grid, 'click', function (e) {
      var t = e && e.target ? e.target : null;
      var btn = closestEl(t, '.qz-grid-b');
      if (!btn || !sheetNode || !S.wb) { return; }
      var idx = num(btn.getAttribute('data-idx'), -1);
      if (idx < 0 || idx >= S.wb.list.length) { return; }
      flushSticky();
      closeSticky(true);
      go(idx);
      if (window.innerWidth <= 860) { toggleSheet(); }
    });
    body.appendChild(grid);

    var legend = el('div', 'qz-legend');
    var marks = [['todo', '未做'], ['ok', '答对'], ['bad', '答错'], ['warn', '模糊'], ['cur', '当前']];
    marks.forEach(function (m) {
      var s = el('span');
      var dot = el('i');
      dot.setAttribute('data-s', m[0]);
      s.appendChild(dot);
      s.appendChild(document.createTextNode(m[1]));
      legend.appendChild(s);
    });
    body.appendChild(legend);
    side.appendChild(body);

    document.body.appendChild(side);
    sheetNode = side;
    raf2(function () { if (sheetNode === side) { side.classList.add('is-open'); } });
  }

  function toggleSheet() {
    if (!S.wb) { return; }
    if (sheetNode) {
      var node = sheetNode;
      sheetNode = null;
      node.classList.remove('is-open');
      setTimeout(function () {
        if (node.parentNode) { node.parentNode.removeChild(node); }
      }, 320);
      return;
    }
    openSheet();
  }

  function closeSheetNow() {
    if (!sheetNode) { return; }
    var node = sheetNode;
    sheetNode = null;
    if (node.parentNode) { node.parentNode.removeChild(node); }
  }

  /* ── 14. 顶栏「更多」浮层 ──────────────────────────────────────────
     背题模式、字号、主题、自动跳题、选项乱序、章节内筛题，全部收在这里。
     上一版把这些做成顶栏上 5 个常驻圆钮，手机上它们比题干还占地方。 */

  var menuNode = null;

  function menuItem(label, value, onIt, onNow) {
    var b = el('button', 'qz-menu-b' + (onNow ? ' is-on' : ''));
    b.type = 'button';
    b.appendChild(document.createTextNode(label));
    if (value) { b.appendChild(el('span', 'qz-sp', value)); }
    on(b, 'click', onIt);
    return b;
  }

  function openMenu(anchor) {
    closeMenuNow(true);
    qsa('.qz-menu', document.body).forEach(function (old) {
      if (old.parentNode) { old.parentNode.removeChild(old); }
    });
    var wb = S.wb;
    if (!wb) { return; }

    var menu = el('div', 'qz-menu qz-float');
    menu.setAttribute('role', 'menu');

    menu.appendChild(menuItem('背题模式', S.recite ? '已开' : '关',
      function () {
        S.recite = !S.recite;
        closeMenuNow();
        var q = wb.list[wb.idx];
        if (q) { refreshFold(q); }
        /* 背题模式改的是选项本身：答案直接高亮、选项不可点、排除键整块消失。
           只重画解析与底栏会让这三个变化一个都不发生。 */
        paintCard();
        paintBar();
      }, S.recite));

    menu.appendChild(el('div', 'qz-menu-sep'));

    var sizes = [['sm', '小'], ['md', '中'], ['lg', '大']];
    sizes.forEach(function (s) {
      menu.appendChild(menuItem('字号 · ' + s[1], S.prefs.fontSize === s[0] ? '当前' : '',
        function () {
          applyFont(s[0]);
          savePrefs();
          closeMenuNow();
          var q = wb.list[wb.idx];
          if (q) { refreshFold(q); }
          paintBar();
        }, S.prefs.fontSize === s[0]));
    });

    menu.appendChild(el('div', 'qz-menu-sep'));

    var themes = [['light', '浅色'], ['dark', '深色'], ['system', '跟随系统']];
    var now = themeNow();
    themes.forEach(function (t) {
      menu.appendChild(menuItem('主题 · ' + t[1], now === t[0] ? '当前' : '',
        function () {
          applyTheme(t[0]);
          savePrefs();
          closeMenuNow();
        }, now === t[0]));
    });

    menu.appendChild(el('div', 'qz-menu-sep'));

    menu.appendChild(menuItem('自动跳题',
      S.prefs.autoNext ? ('已开 · ' + autoNextSecondsText(S.prefs.autoNextDelayMs) + 's') : '关',
      function () {
        S.prefs.autoNext = !S.prefs.autoNext;
        paintAutoNextHint();
        savePrefs();
        closeMenuNow();
      }, S.prefs.autoNext));

    menu.appendChild(menuItem('选项乱序', S.prefs.shuffleOptions ? '已开' : '关',
      function () {
        S.prefs.shuffleOptions = !S.prefs.shuffleOptions;
        savePrefs();
        closeMenuNow();
        paintCard();
        paintBar();
      }, S.prefs.shuffleOptions));

    /* 做题时最想改的就是这一项：题干长的时候答案在屏幕外。放进浮层，不进去设置。 */
    menu.appendChild(menuItem('展开滑到答案', S.prefs.autoScrollToExplain !== false ? '已开' : '关',
      function () {
        S.prefs.autoScrollToExplain = S.prefs.autoScrollToExplain === false;
        savePrefs();
        closeMenuNow();
      }, S.prefs.autoScrollToExplain !== false));

    /* 章节内的快捷筛题：它改的是同一个请求上的 status / q_modes / type_strs，
       所以点「多选」不会把「判断」一起选上。 */
    if (wb.mode === 'chapter' && wb.params) {
      menu.appendChild(el('div', 'qz-menu-sep'));
      var filters = [['all', '全部'], ['todo', '未做'], ['wrong', '错题'],
        ['dup', '高频跨校'], ['objective', '客观'], ['subjective', '主观'],
        ['single', '单选'], ['multi', '多选'], ['judge', '判断']];
      filters.forEach(function (f) {
        menu.appendChild(menuItem('筛题 · ' + f[1], wb.filter === f[0] ? '当前' : '',
          function () {
            closeMenuNow();
            applyFilter(f[0]);
          }, wb.filter === f[0]));
      });
      /* 细分题型筛选：按当前章节 / 学科真实出现的题型列出，可多选切换。 */
      var curTypes = wb.params.type_strs ? String(wb.params.type_strs).split(',').filter(Boolean) : [];
      var typeChoices = arr(wb.facetTypes);
      if (!typeChoices.length) {
        typeChoices = TYPE_STR_CHOICES.map(function (t) { return { typeStr: t, count: 0 }; });
      }
      var seenType = {};
      var typeRows = [];
      typeChoices.forEach(function (t) {
        var ts = String(t.typeStr || t.id || '');
        if (!ts || seenType[ts]) { return; }
        seenType[ts] = true;
        typeRows.push({ typeStr: ts, count: num(t.count, 0) });
      });
      curTypes.forEach(function (ts) {
        if (!seenType[ts]) {
          seenType[ts] = true;
          typeRows.push({ typeStr: ts, count: 0 });
        }
      });
      menu.appendChild(el('div', 'qz-menu-sep'));
      menu.appendChild(menuItem('细分题型 · 全部', !curTypes.length ? '当前' : '',
        function () {
          closeMenuNow();
          applyTypeFilter('');
        }, !curTypes.length));
      typeRows.forEach(function (t) {
        var ts = t.typeStr;
        var isCur = curTypes.indexOf(ts) >= 0;
        menu.appendChild(menuItem('题型 · ' + ts + (t.count ? '（' + t.count + '）' : ''), isCur ? '已选' : '',
          function () {
            closeMenuNow();
            applyTypeFilter(ts);
          }, isCur));
      });
    }

    document.body.appendChild(menu);
    var r = anchor && anchor.getBoundingClientRect ? anchor.getBoundingClientRect() : null;
    if (r) {
      menu.style.top = Math.round(r.bottom + 6) + 'px';
      menu.style.right = Math.max(8, Math.round((window.innerWidth || 360) - r.right)) + 'px';
    } else {
      menu.style.top = '56px';
      menu.style.right = '8px';
    }
    menuNode = menu;
    raf2(function () { if (menuNode === menu) { menu.classList.add('is-open'); } });

    function onDoc(e) {
      if (!menuNode) { document.removeEventListener('click', onDoc, false); return; }
      if (menuNode === e.target || (menuNode.contains && menuNode.contains(e.target))) { return; }
      closeMenuNow();
      document.removeEventListener('click', onDoc, false);
    }
    setTimeout(function () { document.addEventListener('click', onDoc, false); }, 0);
  }

  function closeMenuNow(immediate) {
    if (!menuNode) { return; }
    var node = menuNode;
    menuNode = null;
    node.classList.remove('is-open');
    if (immediate) {
      if (node.parentNode) { node.parentNode.removeChild(node); }
      return;
    }
    setTimeout(function () {
      if (node.parentNode) { node.parentNode.removeChild(node); }
    }, 220);
  }

  /* ── 14.1 章节内筛题 ────────────────────────────────────────────── */

  function reloadSessionQuestions(wb) {
    if (!wb) { return; }
    sessionGen++;
    wb.sessionGen = sessionGen;
    wb._prefetching = false;
    wb._prefetchTarget = -1;
    wb._prefetchErr = null;
    wb.loadingMore = false;
    wb.list = [];
    wb.idx = 0;
    wb.total = 0;
    wb.state = {};
    paintCard();
    paintBar();
    fetchQuestions(wb, 0).then(function () {
      if (S.wb !== wb) { return; }
      hydrate(wb);
      /* 换筛选后从服务端拿到的是另一批题；同一次会话里共用过的对象
         必须先退回未答，否则上一轮的选择与排除会跟着出现在新题上。 */
      resetListState(wb, 'applyFilter');
      paintCard();
      paintBar();
      if (!wb.list.length) { toast('这个筛选下没有题了'); }
    }).catch(function (err) {
      if (S.wb !== wb) { return; }
      wb.error = err.message || '题目没能加载';
      paintCard();
      paintBar();
    });
  }

  function applyFilter(id) {
    var wb = S.wb;
    if (!wb || wb.filter === id) { return; }
    wb.filter = id;
    var p = wb.params || {};
    delete p.status;
    delete p.q_modes;
    if (id === 'all') { delete p.type_strs; }
    if (id === 'todo') { p.status = 'todo'; }
    if (id === 'wrong') { p.status = 'wrong'; }
    if (id === 'objective') { p.q_modes = OBJECTIVE_MODES.join(','); }
    if (id === 'single') { p.q_modes = '1'; }
    if (id === 'multi') { p.q_modes = '2'; }
    if (id === 'judge') { p.q_modes = '3'; }
    if (id === 'subjective') { p.q_modes = '4'; }
    /* 「高频跨校」现在是服务端参数：dup_school_count 是题库的一列，
       服务端能跨全库分页并按考过的院校数降序，比先拉 200 条再在浏览器里筛准得多。 */
    if (id === 'dup') { p.status = 'high_freq'; }
    reloadSessionQuestions(wb);
  }

  /* applyTypeFilter 在章节会话内切换细分题型（空串＝清空），保留 status 与 q_modes。 */
  function applyTypeFilter(typeStr) {
    var wb = S.wb;
    if (!wb || !wb.params) { return; }
    var p = wb.params;
    if (!typeStr) {
      delete p.type_strs;
    } else {
      var cur = p.type_strs ? String(p.type_strs).split(',').filter(Boolean) : [];
      var idx = cur.indexOf(typeStr);
      if (idx >= 0) { cur.splice(idx, 1); } else { cur.push(typeStr); }
      if (cur.length) { p.type_strs = cur.join(','); } else { delete p.type_strs; }
    }
    reloadSessionQuestions(wb);
  }


  /* ── 15. 模拟考场 ──────────────────────────────────────────────────
     考场只判客观题（单选 / 多选 / 判断）。主观题请到「章节刷题」里自评：
     把 16,890 道主观题放进一张卷子，它们会被全部计成错。 */

  function paintExam(host) {
    host.appendChild(subTop('模拟考场'));
    if (S.report) { paintReport(host); return; }

    var head = el('p', 'qz-sub');
    head.textContent = '整卷真题按年份成套下发；也可以自己组一套。限时交卷后看分题型的正确率。';
    host.appendChild(head);

    var hero = el('div', 'qz-exam-hero');
    hero.appendChild(examOption('院校真题整卷', '41 校 × 637 套年份卷，按年份整套做（客观题）', openSchoolExam));
    hero.appendChild(examOption('执医历年真题', '1999~2026 年执业医师真题，按年份全套或分单元开考', openPractitionerExam));
    hero.appendChild(examOption('自定义模考', '按题库/学科/章节与题型组卷，自选题量与时长', openCustomExam));
    host.appendChild(hero);

    var histCard = el('div', 'qz-card');
    histCard.appendChild(el('h2', 'qz-h2', '历史模考'));
    var histBox = el('div', 'qz-hist');
    histCard.appendChild(histBox);
    host.appendChild(histCard);
    loadExamHistory(histBox);
  }

  function examOption(title, sub, onClick) {
    var b = el('button', 'qz-exam-opt');
    b.type = 'button';
    b.appendChild(el('b', null, title));
    b.appendChild(el('span', null, sub));
    on(b, 'click', onClick);
    return b;
  }

  function openSchoolExam() {
    var body = el('div');
    var schoolField = el('div', 'qz-field');
    schoolField.appendChild(el('span', 'qz-label', '院校'));
    var schoolSel = el('select', 'qz-select');
    schoolField.appendChild(schoolSel);
    body.appendChild(schoolField);

    var yearField = el('div', 'qz-field');
    yearField.appendChild(el('span', 'qz-label', '年份卷'));
    /* 年份药丸换行而不是横向裁切：桌面端没有可见滚动条，被裁掉的 2017
       看上去就是一个 bug。 */
    var yearBox = el('div', 'qz-scroll-x qz-wrap-x');
    yearField.appendChild(yearBox);
    body.appendChild(yearField);

    var info = el('p', 'qz-est', '');
    body.appendChild(info);
    body.appendChild(el('p', 'qz-sub',
      '模考只判客观题（单选 / 多选 / 判断）；主观题请到「章节刷题」里自评。'));

    var picked = { school: null, year: null };

    var foot = footRow();
    var cancel = el('button', 'qz-btn', '取消');
    var go = el('button', 'qz-btn is-primary', '开始考试');
    foot.appendChild(cancel);
    foot.appendChild(go);

    var d = dialog('院校真题整卷', body, foot);
    on(cancel, 'click', function () { d.close(); });

    loadTree('school').then(function (nodes) {
      if (!nodes.length) {
        info.textContent = '这个部署没有院校卷目录。';
        return;
      }
      nodes.forEach(function (n, i) {
        var opt = el('option');
        opt.value = String(i);
        opt.textContent = String(pick(n, ['title', 'name'], '院校')) +
          '（' + num(pick(n, ['questionCount', 'count'], 0), 0) + ' 题）';
        schoolSel.appendChild(opt);
      });
      on(schoolSel, 'change', function () { pickSchool(nodes[num(schoolSel.value, 0)]); });
      pickSchool(nodes[0]);
    }).catch(function (err) {
      info.textContent = '目录没能加载：' + (err.message || '网络异常');
    });

    function pickSchool(node) {
      picked.school = node;
      picked.year = null;
      clear(yearBox);
      var kids = arr(node && node.children);
      if (!kids.length) {
        info.textContent = '这所院校还没有按年份拆卷，直接整套开考。';
        return;
      }
      kids.forEach(function (c, i) {
        var b = el('button', 'qz-pill' + (i === 0 ? ' is-on' : ''),
          String(pick(c, ['title', 'name'], '年份')));
        b.type = 'button';
        on(b, 'click', function () {
          qsa('.qz-pill', yearBox).forEach(function (n) { n.className = 'qz-pill'; });
          b.className = 'qz-pill is-on';
          picked.year = c;
          info.textContent = '共 ' + num(pick(c, ['questionCount', 'count'], 0), 0) + ' 题';
        });
        yearBox.appendChild(b);
        if (i === 0) {
          picked.year = c;
          info.textContent = '共 ' + num(pick(c, ['questionCount', 'count'], 0), 0) + ' 题';
        }
      });
    }

    on(go, 'click', function () {
      if (!picked.school) { toast('先选一所院校', true); return; }
      var title = String(pick(picked.school, ['title', 'name'], '院校'));
      if (picked.year) { title += ' · ' + String(pick(picked.year, ['title', 'name'], '')); }
      d.close();
      startExam({
        title: title,
        mode: 'school',
        bank: 'school',
        subjectId: String(pick(picked.school, ['nodeId', 'nodeID', 'id'], '')),
        chapterId: picked.year ? String(pick(picked.year, ['nodeId', 'nodeID', 'id'], '')) : '',
        qModes: OBJECTIVE_MODES,
        count: 0,
        durationMin: 120
      });
    });
  }

  /* 执医历年真题：practitioner 库的「年份刷题」是一棵 3 层树（年份到单元），
     年份下拉框读它的直接子节点，单元药丸读孙节点。整年只发 subject_id（chapterId 留空），
     分单元再带 chapter_id；时长 240 / 120 分钟。 */
  function openPractitionerExam() {
    var body = el('div');

    var yearField = el('div', 'qz-field');
    yearField.appendChild(el('span', 'qz-label', '年份'));
    var yearSel = el('select', 'qz-select');
    yearField.appendChild(yearSel);
    body.appendChild(yearField);

    var unitField = el('div', 'qz-field');
    unitField.appendChild(el('span', 'qz-label', '单元'));
    var unitBox = el('div', 'qz-scroll-x qz-wrap-x');
    unitField.appendChild(unitBox);
    body.appendChild(unitField);

    var info = el('p', 'qz-est', '');
    body.appendChild(info);
    body.appendChild(el('p', 'qz-sub',
      '模考只判客观题（单选 / 多选 / 判断）；主观题请到「章节刷题」里自评。'));

    var picked = { year: null, chapterId: '', unitLabel: '', durationMin: 240 };

    var foot = footRow();
    var cancel = el('button', 'qz-btn', '取消');
    var go = el('button', 'qz-btn is-primary', '开始考试');
    foot.appendChild(cancel);
    foot.appendChild(go);

    var d = dialog('执医历年真题', body, foot);
    on(cancel, 'click', function () { d.close(); });

    function nodeCount(n) { return num(pick(n, ['questionCount', 'count'], 0), 0); }

    loadTree('practitioner').then(function (nodes) {
      var yearRoot = null;
      for (var i = 0; i < nodes.length; i++) {
        if (String(pick(nodes[i], ['title', 'name'], '')) === '年份刷题') { yearRoot = nodes[i]; break; }
      }
      if (!yearRoot) { info.textContent = '这个部署还没有执业医师历年真题。'; return; }
      var years = arr(yearRoot.children);
      if (!years.length) { info.textContent = '年份目录还是空的。'; return; }
      years.forEach(function (y, i) {
        var opt = el('option');
        opt.value = String(i);
        opt.textContent = String(pick(y, ['title', 'name'], '年份')) + '（' + nodeCount(y) + ' 题）';
        yearSel.appendChild(opt);
      });
      on(yearSel, 'change', function () { pickYear(years[num(yearSel.value, 0)]); });
      pickYear(years[0]);
    }).catch(function (err) {
      info.textContent = '目录没能加载：' + (err.message || '网络异常');
    });

    function pickYear(node) {
      picked.year = node;
      picked.chapterId = '';
      picked.unitLabel = '';
      picked.durationMin = 240;
      clear(unitBox);
      /* 第一个药丸是整年：chapterId 留空，服务端按 subject_id 下发整卷四单元。 */
      var units = [{ label: '全套 4 单元（整年）', node: null, minutes: 240 }];
      arr(node && node.children).forEach(function (u) {
        units.push({ label: String(pick(u, ['title', 'name'], '单元')), node: u, minutes: 120 });
      });
      units.forEach(function (u, i) {
        var b = el('button', 'qz-pill' + (i === 0 ? ' is-on' : ''), u.label);
        b.type = 'button';
        on(b, 'click', function () {
          qsa('.qz-pill', unitBox).forEach(function (x) { x.className = 'qz-pill'; });
          b.className = 'qz-pill is-on';
          picked.chapterId = u.node ? String(pick(u.node, ['nodeId', 'nodeID', 'id'], '')) : '';
          picked.unitLabel = u.node ? u.label : '';
          picked.durationMin = u.minutes;
          info.textContent = '共 ' + (u.node ? nodeCount(u.node) : nodeCount(node)) + ' 题';
        });
        unitBox.appendChild(b);
      });
      info.textContent = '共 ' + nodeCount(node) + ' 题';
    }

    on(go, 'click', function () {
      if (!picked.year) { toast('先选一个年份', true); return; }
      var title = '执医历年真题 · ' + String(pick(picked.year, ['title', 'name'], ''));
      if (picked.unitLabel) { title += ' · ' + picked.unitLabel; }
      d.close();
      startExam({
        title: title,
        mode: 'practitioner',
        bank: 'practitioner',
        subjectId: String(pick(picked.year, ['nodeId', 'nodeID', 'id'], '')),
        chapterId: picked.chapterId,
        qModes: OBJECTIVE_MODES,
        count: 0,
        durationMin: picked.durationMin
      });
    });
  }

  function openCustomExam() {
    var body = el('div');

    var scopeField = el('div', 'qz-field');
    scopeField.appendChild(el('span', 'qz-label', '范围（勾选题库，再学科/院校，再章节/年份）'));
    var treeBox = el('div', 'qz-tree');
    loading(treeBox, '读取题库结构');
    scopeField.appendChild(treeBox);
    var est = el('p', 'qz-est', '正在统计范围…');
    scopeField.appendChild(est);
    var estWarn = el('div', 'qz-est-warn');
    estWarn.hidden = true;
    scopeField.appendChild(estWarn);
    body.appendChild(scopeField);

    var sel = emptySel();
    /* 默认只考客观题：考场不收集主观题自评。 */
    var modes = { 1: true, 2: true, 3: true, 4: false };
    var typeStrs = {};

    var modeField = el('div', 'qz-field');
    modeField.appendChild(el('span', 'qz-label', '题型'));
    var modeWrap = el('div', 'qz-scroll-x qz-wrap-x');
    QMODE_CHOICES.forEach(function (m) {
      var b = el('button', 'qz-pill' + (modes[m.id] ? ' is-on' : ''), m.label);
      b.type = 'button';
      on(b, 'click', function () {
        modes[m.id] = !modes[m.id];
        b.className = 'qz-pill' + (modes[m.id] ? ' is-on' : '');
        renderExamTypes();
        runEstimate();
      });
      modeWrap.appendChild(b);
    });
    modeField.appendChild(modeWrap);
    body.appendChild(modeField);

    var typeField = el('div', 'qz-field');
    typeField.appendChild(el('span', 'qz-label', '细分题型（不选＝全部，按当前范围动态列出）'));
    var typeWrap = el('div', 'qz-scroll-x qz-wrap-x');
    typeField.appendChild(typeWrap);
    body.appendChild(typeField);
    var lastBreakdown = [];
    function renderExamTypes() {
      renderBreakdownPills(typeWrap, lastBreakdown, typeStrs, modes, function () {
        renderExamTypes();
        runEstimate();
      }, '勾选范围后显示当前范围可选题型');
    }
    renderExamTypes();

    var count = 50;
    body.appendChild(numPicker('题量', count, [20, 50, 100], function (v) { count = v; }));
    var duration = 60;
    body.appendChild(numPicker('时长（分钟）', duration, [30, 60, 120], function (v) { duration = v; }));

    var foot = footRow();
    var cancel = el('button', 'qz-btn', '取消');
    var go = el('button', 'qz-btn is-primary', '开始考试');
    foot.appendChild(cancel);
    foot.appendChild(go);

    var d = dialog('自定义模考', body, foot);

    function currentModes() {
      var out = [];
      for (var k in modes) { if (modes[k]) { out.push(Number(k)); } }
      return out;
    }
    function currentTypes() {
      var out = [];
      for (var k in typeStrs) { if (typeStrs[k]) { out.push(k); } }
      return out;
    }

    var estSeq = 0;
    var estTimer = 0;
    var estCtrl = null;
    function runEstimate(immediate) {
      var mine = ++estSeq;
      if (estTimer) { clearTimeout(estTimer); estTimer = 0; }
      if (estCtrl) {
        try { estCtrl.abort(); } catch (e0) {}
        estCtrl = null;
      }
      function fire() {
        if (typeof body !== 'undefined' && body && body.isConnected === false) { return; }
        est.textContent = '正在统计范围…';
        var myCtrl = null;
        if (typeof AbortController === 'function') { myCtrl = new AbortController(); }
        estCtrl = myCtrl;
        var hooks = myCtrl ? { signal: myCtrl.signal } : null;
        apiPost(API + '/plans/estimate', {
          scope: selToScope(sel), qModes: currentModes(), typeStrs: currentTypes()
        }, hooks).then(function (r) {
          if (mine !== estSeq) { return; }
          if (estCtrl === myCtrl) { estCtrl = null; }
          var n = num(r && r.count, 0);
          var total = num(r && r.totalInScope, n);
          var hint = String((r && r.scopeHintCode) || '');
          clear(est);
          est.appendChild(document.createTextNode('当前范围共 '));
          est.appendChild(el('b', null, String(n)));
          est.appendChild(document.createTextNode(' 题'));
          if (n === 0) { est.appendChild(document.createTextNode('：勾选范围或调整题型再试')); }
          var warn = '';
          if (hint === 'exhausted' || (total > 0 && n === 0)) {
            warn = '当前范围与题型组合下没有可用题目。';
          } else if (hint === 'filtered_by_type') {
            warn = '受细分题型筛选影响，当前仅剩 ' + n + ' 题。';
          } else if (hint === 'low_scope_volume') {
            warn = '当前范围题量较少，仅剩 ' + n + ' 题。';
          }
          estWarn.textContent = warn;
          estWarn.hidden = !warn;
          lastBreakdown = (r && r.byTypeBreakdown !== undefined) ? normBreakdown(r.byTypeBreakdown) : null;
          renderExamTypes();
        }).catch(function (err) {
          if (mine !== estSeq) { return; }
          if (estCtrl === myCtrl) { estCtrl = null; }
          if (err && err.name === 'AbortError') { return; }
          est.textContent = '范围统计失败，请稍后重试';
          estWarn.hidden = true;
        });
      }
      if (immediate === true) { fire(); return; }
      estTimer = setTimeout(function () { estTimer = 0; fire(); }, 220);
    }

    loadAllTrees().then(function (trees) {
      clear(treeBox);
      trees.forEach(function (t) { S.trees[t.id] = t.nodes; });
      var openState = initTreeOpen(trees, sel);
      buildScopeTree(treeBox, trees, sel, function () { runEstimate(); }, openState);
      runEstimate(true);
    });

    on(cancel, 'click', function () {
      if (estTimer) { clearTimeout(estTimer); estTimer = 0; }
      if (estCtrl) { try { estCtrl.abort(); } catch (e1) {} estCtrl = null; }
      d.close();
    });
    on(go, 'click', function () {
      var scope = selToScope(sel);
      if (!scope.banks.length && !scope.subjects.length && !scope.chapters.length) {
        toast('至少勾选一个题库或章节', true);
        return;
      }
      var list = currentModes();
      if (!list.length) { toast('至少选一种题型', true); return; }
      var types = currentTypes();
      var title = '自定义模考';
      if (scope.chapters.length) {
        title += ' · ' + scope.chapters.length + ' 章';
      } else if (scope.subjects.length) {
        title += ' · ' + scope.subjects.length + ' 科';
      } else if (scope.banks.length) {
        title += ' · ' + bankLabel(scope.banks[0]);
      }
      if (estTimer) { clearTimeout(estTimer); estTimer = 0; }
      if (estCtrl) { try { estCtrl.abort(); } catch (e2) {} estCtrl = null; }
      d.close();
      startExam({
        title: title,
        mode: 'custom',
        bank: scope.banks[0] || '',
        subjectId: scope.subjects[0] || '',
        chapterId: scope.chapters[0] || '',
        scope: scope,
        qModes: list,
        typeStrs: types,
        count: count,
        durationMin: duration
      });
    });
  }

  function startExam(payload) {
    toast('正在组卷…');
    apiPost(API + '/exam/start', payload).then(function (r) {
      var list = arr(r && r.questions);
      if (!list.length) { toast('这个范围组不出卷子', true); return; }
      openSession({
        title: String(pick(r, ['title'], payload.title || '模拟考场')),
        mode: 'exam',
        list: list,
        exam: {
          seed: pick(r, ['sessionSeed'], ''),
          title: String(pick(r, ['title'], payload.title || '模拟考场')),
          durationSec: num(pick(r, ['durationSec'], payload.durationMin * 60), payload.durationMin * 60),
          startedAt: Date.now(),
          submitted: false,
          timer: 0
        }
      });
    }).catch(function (err) {
      toast('组卷失败：' + (err.message || '网络异常'), true);
    });
  }

  function submitExam(auto) {
    var wb = S.wb;
    if (!wb || !wb.exam || wb.exam.submitted) { return; }
    if (auto) { doSubmit(wb); return; }

    var answered = 0;
    for (var k in wb.answers) {
      if (wb.answers[k]) { answered++; }
    }
    var body = el('div');
    body.appendChild(el('p', 'qz-sub',
      '已作答 ' + answered + ' / ' + wb.list.length + ' 题。交卷后答案与解析才会显示，' +
      '未作答的题按错计。'));
    var foot = footRow();
    var no = el('button', 'qz-btn', '继续答题');
    var yes = el('button', 'qz-btn is-primary', '确认交卷');
    foot.appendChild(no);
    foot.appendChild(yes);
    var d = dialog('确认交卷', body, foot);
    on(no, 'click', function () { d.close(); });
    on(yes, 'click', function () { d.close(); doSubmit(wb); });
  }

  function doSubmit(wb) {
    if (!wb.exam || wb.exam.submitted) { return; }
    wb.exam.submitted = true;
    if (wb.exam.timer) { clearInterval(wb.exam.timer); wb.exam.timer = 0; }
    var answers = {};
    for (var i = 0; i < wb.list.length; i++) {
      var q = wb.list[i];
      var v = wb.answers[q.qid];
      if (v) { answers[q.qid] = v; }
    }
    var durationSec = Math.round((Date.now() - wb.exam.startedAt) / 1000);
    toast('正在判卷…');
    apiPost(API + '/exam/submit', {
      title: wb.exam.title || wb.title,
      mode: 'exam',
      durationSec: durationSec,
      answers: answers,
      selfRatings: {},
      /* 把整张卷子的 qid 都发上去：未作答的题必须按错计，
         否则服务端只会看到答过的那几题，正确率会变成「已答题的正确率」。 */
      qids: wb.list.map(function (x) { return x.qid; })
    }).then(function (r) {
      S.report = { res: r, list: wb.list, durationSec: durationSec };
      S.tab = 'exam';
      exitSession(false);
    }).catch(function (err) {
      wb.exam.submitted = false;
      toast('交卷失败：' + (err.message || '网络异常'), true);
    });
  }

  function paintReport(host) {
    var rep = S.report || {};
    var res = rep.res || {};
    var list = arr(rep.list);
    var durationSec = num(rep.durationSec, 0);

    var card = el('div', 'qz-card qz-report');
    /* 服务端不发明「总分」这个字段，它只给正确率。百分制分数就是正确率×100，
       写在这里而不是让服务端多一个字段：分数只是正确率的另一种写法。 */
    var correct = num(pick(res, ['objectiveCorrect', 'correctCount'], 0), 0);
    var total = num(pick(res, ['objectiveCount', 'totalCount'], 0), 0) || list.length;
    var rawRate = pick(res, ['accuracy'], undefined);
    var rateRatio = -1;
    if (total > 0) {
      if (rawRate !== undefined && rawRate !== null && rawRate !== '') {
        var rv = Number(rawRate);
        if (isFinite(rv) && rv >= 0) { rateRatio = rv > 1 ? rv / 100 : rv; }
      }
      if (rateRatio < 0) { rateRatio = correct / total; }
    }
    var scoreText = (total > 0 && rateRatio >= 0)
      ? String(Math.round(Math.max(0, Math.min(1, rateRatio)) * 100)) : '—';

    card.appendChild(el('h2', 'qz-h2', '成绩报告'));
    var scoreRow = el('div', 'qz-report-score');
    scoreRow.appendChild(el('b', null, scoreText));
    scoreRow.appendChild(el('span', null, '/ 100 分'));
    scoreRow.appendChild(el('span', null,
      '客观题 ' + correct + ' / ' + total + ' · 用时 ' + clock(durationSec)));
    card.appendChild(scoreRow);

    var byType = arr(pick(res, ['byType', 'typeStats', 'types', 'sections'], []));
    if (byType.length) {
      var bars = el('div');
      byType.forEach(function (t) {
        var name = String(pick(t, ['typeStr', 'type', 'name', 'label'], '题型'));
        var c = num(pick(t, ['correct', 'correctCount'], 0), 0);
        var n = num(pick(t, ['total', 'totalCount', 'count'], 0), 0);
        var rawR = pick(t, ['rate'], undefined);
        var rRatio = -1;
        if (n > 0) {
          if (rawR !== undefined && rawR !== null && rawR !== '') {
            var rtv = Number(rawR);
            if (isFinite(rtv) && rtv >= 0) { rRatio = rtv > 1 ? rtv / 100 : rtv; }
          }
          if (rRatio < 0) { rRatio = c / n; }
        }
        var row = el('div', 'qz-typebar');
        row.appendChild(el('span', null, name));
        var bar = el('div', 'qz-bar');
        var fill = el('i');
        fill.style.width = (n > 0 && rRatio >= 0
          ? Math.round(Math.max(0, Math.min(1, rRatio)) * 100) : 0) + '%';
        bar.appendChild(fill);
        row.appendChild(bar);
        row.appendChild(el('span', 'qz-typebar-n', c + '/' + n + ' · ' + accFromCount(c, n)));
        bars.appendChild(row);
      });
      card.appendChild(bars);
    }

    var wrongIDs = arr(pick(res, ['wrongQids', 'wrongIDs', 'wrongIds'], []));
    var wrongQs = [];
    if (wrongIDs.length) {
      for (var i = 0; i < list.length; i++) {
        if (wrongIDs.indexOf(list[i].qid) >= 0) { wrongQs.push(list[i]); }
      }
    }

    var acts = el('div', 'qz-row');
    if (wrongQs.length) {
      var review = el('button', 'qz-btn is-primary', '回顾错题（' + wrongQs.length + '）');
      review.type = 'button';
      on(review, 'click', function () {
        openSession({ title: '本卷错题', mode: 'wrong', list: wrongQs });
      });
      acts.appendChild(review);
    }
    var back = el('button', 'qz-btn', '返回考场');
    back.type = 'button';
    on(back, 'click', function () { S.report = null; paintView(); });
    acts.appendChild(back);
    card.appendChild(acts);
    host.appendChild(card);

    var histCard = el('div', 'qz-card');
    histCard.appendChild(el('h2', 'qz-h2', '历史模考'));
    var histBox = el('div', 'qz-hist');
    histCard.appendChild(histBox);
    host.appendChild(histCard);
    loadExamHistory(histBox);
    refreshBoot();
  }

  function loadExamHistory(host) {
    if (!host) { return; }
    clear(host);
    loading(host, '读取历史');
    apiGet(API + '/exam/history').then(function (r) {
      var items = arr(r && r.items);
      clear(host);
      if (!items.length) {
        host.appendChild(emptyBox('还没有模考记录', '开一场，交卷后这里会留下分数与耗时。'));
        return;
      }
      items.forEach(function (it) {
        var row = el('div', 'qz-hist-row');
        row.appendChild(el('span', 'qz-hist-t', String(pick(it, ['title', 'name'], '模考'))));
        var c = num(pick(it, ['correctCount'], 0), 0);
        var n = num(pick(it, ['totalCount'], 0), 0);
        var r = num(pick(it, ['accuracy'], -1), -1);
        if (r > 1) { r = r / 100; }
        var accText = accFromRatio(r >= 0 ? r : (n > 0 ? c / n : -1), n);
        row.appendChild(el('span', 'qz-hist-m', c + '/' + n + ' · ' + accText));
        var dur = num(pick(it, ['durationSec'], 0), 0);
        if (dur) { row.appendChild(el('span', 'qz-hist-m', clock(dur))); }
        /* createdAt 是 Unix 秒，不是 ISO 串：直接切片会得到一个 16 位的数字。 */
        var at = num(pick(it, ['createdAt'], 0), 0);
        if (at > 0) {
          var d2 = new Date(at * 1000);
          row.appendChild(el('span', 'qz-hist-m',
            d2.getFullYear() + '-' + pad2(d2.getMonth() + 1) + '-' + pad2(d2.getDate())));
        }
        host.appendChild(row);
      });
    }).catch(function (err) {
      clear(host);
      host.appendChild(emptyBox('历史没能加载', err.message || ''));
    });
  }


  /* ── 16. 专项搜题 ────────────────────────────────────────────────── */

  function paintSearch(host) {
    host.appendChild(subTop('专项搜题'));
    var head = el('p', 'qz-sub');
    head.textContent = '跨库按关键词与条件筛题。筛完可以直接把结果当成一组题开刷，不必先收藏。';
    host.appendChild(head);

    var filters = el('div', 'qz-filters');

    var qInput = el('input', 'qz-input');
    qInput.type = 'search';
    qInput.placeholder = '关键词，例如「根管 工作长度」';
    qInput.value = S.search.q;
    filters.appendChild(qInput);

    var bankSel = el('select', 'qz-select');
    fillBankSelect(bankSel, '全部题库');
    bankSel.value = S.search.bank;
    filters.appendChild(bankSel);

    var subjectSel = el('select', 'qz-select qz-facet-subject');
    subjectSel.setAttribute('aria-label', '按科目筛选');
    fillFacetSelect(subjectSel, '全部科目', S.search.subjects, S.search.subjectId);
    filters.appendChild(subjectSel);

    var chapterSel = el('select', 'qz-select qz-facet-chapter');
    chapterSel.setAttribute('aria-label', '按章节筛选');
    fillFacetSelect(chapterSel, '全部章节', S.search.chapters, S.search.chapterId);
    filters.appendChild(chapterSel);

    var typeSel = el('select', 'qz-select qz-facet-type');
    typeSel.setAttribute('aria-label', '按题型筛选');
    fillFacetSelect(typeSel, '全部题型', S.search.types, S.search.typeStr);
    filters.appendChild(typeSel);

    var diffSel = el('select', 'qz-select');
    var d0 = el('option');
    d0.value = '';
    d0.textContent = '全部难度';
    diffSel.appendChild(d0);
    for (var i = 1; i <= 5; i++) {
      var opt = el('option');
      opt.value = String(i);
      opt.textContent = diffLabel(i);
      diffSel.appendChild(opt);
    }
    diffSel.value = S.search.difficulty;
    /* 难度是题库的可选字段：自定义/佛脚题库往往没有官方难度标注。
       筛选器必须把这件事说在前面，否则读者会以为筛不出题是搜索坏了。 */
    diffSel.title = '难度来自题库标注；无官方难度标注的题（如部分自定义/佛脚题库）不参与难度筛选，按中等 10 天起步排期';
    filters.appendChild(diffSel);

    var statusSel = el('select', 'qz-select');
    [['', '全部状态'], ['todo', '未做'], ['wrong', '错题'], ['done', '已做'], ['markeddup', '已标重复']].forEach(function (s) {
      var opt = el('option');
      opt.value = s[0];
      opt.textContent = s[1];
      statusSel.appendChild(opt);
    });
    statusSel.value = S.search.status;
    filters.appendChild(statusSel);
    host.appendChild(filters);

    var bar = el('div', 'qz-row');
    var dup = el('label', 'qz-check');
    var dupCb = el('input');
    dupCb.type = 'checkbox';
    dupCb.checked = !!S.search.dup;
    dup.appendChild(dupCb);
    dup.appendChild(document.createTextNode('仅高频跨校'));
    bar.appendChild(dup);
    var sp = el('span', 'qz-sp');
    var run = el('button', 'qz-btn is-sm is-soft', '把筛出结果作为一组题开刷');
    run.type = 'button';
    var go = el('button', 'qz-btn is-primary', '搜索');
    go.type = 'button';
    sp.appendChild(run);
    sp.appendChild(go);
    bar.appendChild(sp);
    host.appendChild(bar);

    var resCard = el('div', 'qz-card qz-card-tight qz-list');
    host.appendChild(resCard);

    function collect() {
      S.search.q = (qInput.value || '').trim();
      S.search.bank = bankSel.value;
      S.search.subjectId = subjectSel.value;
      S.search.chapterId = chapterSel.value;
      S.search.typeStr = typeSel.value;
      S.search.difficulty = diffSel.value;
      S.search.status = statusSel.value;
      S.search.dup = !!dupCb.checked;
    }

    function syncFacetSelects() {
      fillFacetSelect(subjectSel, '全部科目', S.search.subjects, S.search.subjectId);
      fillFacetSelect(chapterSel, '全部章节', S.search.chapters, S.search.chapterId);
      fillFacetSelect(typeSel, '全部题型', S.search.types, S.search.typeStr);
    }

    var facetSeq = 0;
    function refreshFacets() {
      var mine = ++facetSeq;
      fetchFacets('search', S.search.bank, S.search.subjectId, S.search.chapterId).then(function (f) {
        if (mine !== facetSeq) { return; }
        S.search.subjects = f.subjects;
        S.search.chapters = f.chapters;
        S.search.types = f.types;
        if (S.search.typeStr && !f.types.some(function (t) { return t.typeStr === S.search.typeStr; })) {
          S.search.typeStr = '';
        }
        syncFacetSelects();
      }).catch(function () {
        if (mine !== facetSeq) { return; }
        syncFacetSelects();
      });
    }

    function search() {
      collect();
      S.search.loading = true;
      S.search.ran = true;
      clear(resCard);
      loading(resCard, '搜索中');
      var parts = ['mode=search', 'limit=50', 'offset=0'];
      if (S.search.q) { parts.push('q=' + encodeURIComponent(S.search.q)); }
      if (S.search.bank) { parts.push('bank=' + encodeURIComponent(S.search.bank)); }
      if (S.search.subjectId) { parts.push('subject_id=' + encodeURIComponent(S.search.subjectId)); }
      if (S.search.chapterId) { parts.push('chapter_id=' + encodeURIComponent(S.search.chapterId)); }
      if (S.search.typeStr) { parts.push('type_strs=' + encodeURIComponent(S.search.typeStr)); }
      if (S.search.difficulty) { parts.push('difficulty=' + encodeURIComponent(S.search.difficulty)); }
      /* 「仅高频跨校」交给服务端：dup_school_count 是题库的一列，
         服务端能跨全库分页并按考过的院校数降序，不再受一页 50 条的限制。
         它与状态下拉互斥：同一个 status 参数发两次，服务端只会读第一个。 */
      if (S.search.dup) { parts.push('status=high_freq'); }
      else if (S.search.status) { parts.push('status=' + encodeURIComponent(S.search.status)); }
      apiGet(API + '/questions?' + parts.join('&')).then(function (r) {
        S.search.loading = false;
        S.search.items = arr(r && r.questions).map(normQ);
        S.search.total = num(r && r.total, S.search.items.length);
        renderSearchResults(resCard);
      }).catch(function (err) {
        S.search.loading = false;
        clear(resCard);
        resCard.appendChild(emptyBox('搜索失败', err.message || '稍后重试'));
      });
    }

    on(go, 'click', search);
    on(qInput, 'keydown', function (e) {
      if (e.key === 'Enter') { e.preventDefault(); search(); }
    });
    on(bankSel, 'change', function () {
      S.search.bank = bankSel.value;
      S.search.subjectId = '';
      S.search.chapterId = '';
      S.search.typeStr = '';
      S.search.subjects = [];
      S.search.chapters = [];
      S.search.types = [];
      syncFacetSelects();
      refreshFacets();
      if (S.search.ran) { search(); }
    });
    on(subjectSel, 'change', function () {
      S.search.subjectId = subjectSel.value;
      S.search.chapterId = '';
      S.search.typeStr = '';
      S.search.chapters = [];
      S.search.types = [];
      syncFacetSelects();
      refreshFacets();
      if (S.search.ran) { search(); }
    });
    on(chapterSel, 'change', function () {
      S.search.chapterId = chapterSel.value;
      S.search.typeStr = '';
      S.search.types = [];
      syncFacetSelects();
      refreshFacets();
      if (S.search.ran) { search(); }
    });
    on(typeSel, 'change', function () {
      S.search.typeStr = typeSel.value;
      if (S.search.ran) { search(); }
    });
    on(run, 'click', function () {
      collect();
      if (!S.search.items.length) { toast('先搜一次，再把结果开刷'); return; }
      openSession({ title: '专项练习', mode: 'search', list: S.search.items });
    });

    refreshFacets();
    if (S.search.ran) { renderSearchResults(resCard); }
    else {
      resCard.appendChild(emptyBox('输入关键词开始搜题',
        '也可以只设条件、不填关键词，直接筛出某一类题。'));
    }
  }

  function renderSearchResults(host) {
    clear(host);
    var items = S.search.items;
    if (!items.length) {
      host.appendChild(emptyBox('没有匹配的题', '放宽一个条件，或者换一个关键词。'));
      return;
    }
    var head = el('div', 'qz-row');
    head.appendChild(el('span', 'qz-dim', '共 ' + S.search.total + ' 题，显示前 ' + items.length + ' 题'));
    host.appendChild(head);

    items.forEach(function (q, i) {
      var row = el('div', 'qz-res-row');
      row.appendChild(el('span', 'qz-res-n', String(i + 1)));
      var body = el('div', 'qz-res-b');
      var stem = el('span', 'qz-res-t');
      stem.innerHTML = rich(q.stem);
      body.appendChild(stem);

      var meta = el('div', 'qz-res-m');
      var seen = {};
      if (q.typeStr) { badgeOnce(meta, seen, q.typeStr); }
      var bn = q.bankName || bankLabel(q.bank);
      if (bn) { badgeOnce(meta, seen, bn); }
      if (q.subjectName) { badgeOnce(meta, seen, q.subjectName); }
      if (q.year) { badgeOnce(meta, seen, q.year); }
      if (q.school) { badgeOnce(meta, seen, q.school); }
      if (q.dupSchoolCount > 1) {
        meta.appendChild(el('span', 'qz-badge is-hot', q.dupSchoolCount + ' 校考过'));
      }
      if (num(q.isDup, 0) === 1) {
        meta.appendChild(el('span', 'qz-badge is-warn', '已标重复'));
      }
      if (q.answer) {
        meta.appendChild(el('span', 'qz-badge is-ok',
          '答案 ' + (isSubjective(q) ? '见解析' : letters(q.answer))));
      }
      body.appendChild(meta);
      if (q.noteText) { body.appendChild(el('div', 'qz-res-note', q.noteText)); }
      row.appendChild(body);

      var acts = el('div', 'qz-res-a');
      var one = el('button', 'qz-btn is-sm', '开刷');
      one.type = 'button';
      on(one, 'click', function () { openSession({ title: '单题精练', mode: 'search', list: [q] }); });
      acts.appendChild(one);
      if (num(q.isDup, 0) === 1) {
        var restore = el('button', 'qz-btn is-sm is-soft qz-restore-dup-btn', '恢复题目');
        restore.type = 'button';
        on(restore, 'click', function () {
          restoreDupQuestion(q, restore, function () {
            S.search.items = S.search.items.filter(function (x) { return x.qid !== q.qid; });
            S.search.total = Math.max(0, num(S.search.total, 0) - 1);
            renderSearchResults(host);
          });
        });
        acts.appendChild(restore);
      }
      var fav = iconBtn(q.fav ? 'starOn' : 'star', q.fav ? '取消收藏' : '收藏', 'is-on');
      if (!q.fav) { fav.classList.remove('is-on'); }
      on(fav, 'click', function () {
        var next = !q.fav;
        q.fav = next;
        fav.innerHTML = svg(next ? 'starOn' : 'star');
        if (next) { fav.classList.add('is-on'); } else { fav.classList.remove('is-on'); }
        apiPost(API + '/meta', { qid: q.qid, isFavorite: next }).then(function () {
          toast(next ? '已收藏' : '已取消收藏');
        }).catch(function (err) {
          q.fav = !next;
          fav.innerHTML = svg(!next ? 'starOn' : 'star');
          if (!next) { fav.classList.add('is-on'); } else { fav.classList.remove('is-on'); }
          toast('操作失败：' + (err.message || '网络异常'), true);
        });
      });
      acts.appendChild(fav);
      var sfb = el('button', 'qz-btn is-sm is-soft qz-fb-btn', '纠错');
      sfb.type = 'button';
      on(sfb, 'click', function () { openFeedbackDialog(q); });
      acts.appendChild(sfb);
      row.appendChild(acts);
      host.appendChild(row);
    });
  }

  /* ── 17. 错题本 / 收藏夹 ────────────────────────────────────────── */

  function paintBoard(host, tab) {
    var b = S.board;
    b.tab = tab;
    /* 筛选状态不跟着 tab 走：错题本的「未掌握」带到收藏夹里，会变成一组
       界面上看不见、却真的在生效的条件。 */
    b.bank = '';
    b.subjectId = '';
    b.chapterId = '';
    b.typeStr = '';
    b.status = '';
    b.subjects = [];
    b.chapters = [];
    b.types = [];
    b.items = [];
    b.total = 0;
    b.page = 1;
    b.pageSize = 50;
    b.totalPages = 1;
    b.hasMore = false;
    b.snapshotAt = 0;
    b.seen = {};
    b.loadPage = null;

    host.appendChild(subTop(tab === 'wrong' ? '错题本' : '收藏夹'));
    var head = el('p', 'qz-sub');
    head.textContent = tab === 'wrong'
      ? '按库、题型与状态筛选。累计错次与你的口诀都在这里，可以一键导出成 Markdown。'
      : '收藏的题不会因为答对而消失，它是你自己的题库。';
    host.appendChild(head);

    var bar = el('div', 'qz-filterbar');
    var bankSel = el('select', 'qz-select');
    fillBankSelect(bankSel, '全部题库');
    bar.appendChild(bankSel);

    var subjectSel = el('select', 'qz-select qz-facet-subject');
    subjectSel.setAttribute('aria-label', '按科目筛选');
    fillFacetSelect(subjectSel, '全部科目', b.subjects, b.subjectId);
    bar.appendChild(subjectSel);

    var chapterSel = el('select', 'qz-select qz-facet-chapter');
    chapterSel.setAttribute('aria-label', '按章节筛选');
    fillFacetSelect(chapterSel, '全部章节', b.chapters, b.chapterId);
    bar.appendChild(chapterSel);

    var typeSel = el('select', 'qz-select qz-facet-type');
    typeSel.setAttribute('aria-label', '按题型筛选');
    fillFacetSelect(typeSel, '全部题型', b.types, b.typeStr);
    bar.appendChild(typeSel);

    var statusSel = null;
    if (tab === 'wrong') {
      statusSel = el('select', 'qz-select');
      [['', '全部'], ['fuzzy', '模糊'], ['wrong', '错题'], ['markeddup', '已标重复']].forEach(function (s) {
        var opt = el('option');
        opt.value = s[0];
        opt.textContent = s[1];
        statusSel.appendChild(opt);
      });
      bar.appendChild(statusSel);
    }

    var sp = el('span', 'qz-sp');
    var all = el('button', 'qz-btn is-sm is-soft', tab === 'wrong' ? '全部重刷' : '收藏题专项刷');
    all.type = 'button';
    on(all, 'click', function () { boardRunAll(); });
    sp.appendChild(all);
    var exp = el('button', 'qz-btn is-sm', '导出 Markdown');
    exp.type = 'button';
    on(exp, 'click', function () {
      try {
        window.location.href = API + '/export/markdown?tab=' + (tab === 'wrong' ? 'wrong' : 'favorite');
      } catch (e) {}
    });
    sp.appendChild(exp);
    bar.appendChild(sp);
    host.appendChild(bar);

    var listBox = el('div', 'qz-card qz-card-tight qz-list');
    host.appendChild(listBox);

    var facetMode = tab === 'wrong' ? 'wrong' : 'favorite';
    function syncBoardFacets() {
      fillFacetSelect(subjectSel, '全部科目', b.subjects, b.subjectId);
      fillFacetSelect(chapterSel, '全部章节', b.chapters, b.chapterId);
      fillFacetSelect(typeSel, '全部题型', b.types, b.typeStr);
    }
    var facetSeq = 0;
    /* 错题本 / 收藏夹只读 /questions/facets?mode=wrong|favorite 的真实子集，
       绝不退回整库 GetTree 的统计口径。 */
    function refreshBoardFacets() {
      var mine = ++facetSeq;
      fetchFacets(facetMode, b.bank, b.subjectId, b.chapterId).then(function (f) {
        if (mine !== facetSeq) { return; }
        b.subjects = f.subjects;
        b.chapters = f.chapters;
        b.types = f.types;
        if (b.typeStr && !f.types.some(function (t) { return t.typeStr === b.typeStr; })) {
          b.typeStr = '';
        }
        syncBoardFacets();
      }).catch(function () {
        if (mine !== facetSeq) { return; }
        syncBoardFacets();
      });
    }

    on(bankSel, 'change', function () {
      b.bank = bankSel.value;
      b.subjectId = '';
      b.chapterId = '';
      b.typeStr = '';
      b.subjects = [];
      b.chapters = [];
      b.types = [];
      syncBoardFacets();
      refreshBoardFacets();
      loadBoard(1);
    });
    on(subjectSel, 'change', function () {
      b.subjectId = subjectSel.value;
      b.chapterId = '';
      b.typeStr = '';
      b.chapters = [];
      b.types = [];
      syncBoardFacets();
      refreshBoardFacets();
      loadBoard(1);
    });
    on(chapterSel, 'change', function () {
      b.chapterId = chapterSel.value;
      b.typeStr = '';
      b.types = [];
      syncBoardFacets();
      refreshBoardFacets();
      loadBoard(1);
    });
    on(typeSel, 'change', function () { b.typeStr = typeSel.value; loadBoard(1); });
    if (statusSel) {
      on(statusSel, 'change', function () {
        var prev = b.status;
        b.status = statusSel.value;
        if (b.status === 'markeddup' || prev === 'markeddup') {
          loadBoard(1);
          return;
        }
        renderBoardRows(listBox);
      });
    }

    function loadBoard(page) {
      var p = Math.max(1, num(page, 1));
      b.page = p;
      b.loading = true;
      clear(listBox);
      loading(listBox, '读取中');
      var limit = 50;
      var offset = (p - 1) * limit;
      var parts = ['mode=' + (tab === 'wrong' ? 'wrong' : 'favorite'), 'limit=' + limit, 'offset=' + offset];
      /* 错题本本身就是一个桶（mode=wrong 已把它筛好了）。再叠一个 status 会把
         筛选换成「全部未做」或「全部已做」，而不是在这本错题里再分。所以状态
         在浏览器里筛，服务端只负责把错题本发下来。 */
      if (b.bank) { parts.push('bank=' + encodeURIComponent(b.bank)); }
      if (b.subjectId) { parts.push('subject_id=' + encodeURIComponent(b.subjectId)); }
      if (b.chapterId) { parts.push('chapter_id=' + encodeURIComponent(b.chapterId)); }
      if (b.typeStr) { parts.push('type_strs=' + encodeURIComponent(b.typeStr)); }
      /* 已标重复是服务端 status=markeddup 桶：正常状态桶会把 is_dup=1 隐藏掉，
         只有显式带这个 status 才能把已标重复的题拉出来恢复。 */
      if (tab === 'wrong' && b.status === 'markeddup') { parts.push('status=markeddup'); }
      apiGet(API + '/questions?' + parts.join('&')).then(function (r) {
        b.loading = false;
        var raw = arr(r && r.questions).map(normQ);
        if (p === 1) { b.seen = {}; }
        var merged = [];
        for (var i = 0; i < raw.length; i++) {
          if (b.seen[raw[i].qid]) { continue; }
          b.seen[raw[i].qid] = true;
          merged.push(raw[i]);
        }
        b.items = merged;
        b.total = num(r && r.total, merged.length);
        b.pageSize = num(r && r.pageSize, limit);
        b.totalPages = num(r && r.totalPages, Math.max(1, Math.ceil(b.total / Math.max(1, b.pageSize))));
        b.hasMore = r && r.hasMore === true;
        b.snapshotAt = num(r && r.snapshotAt, 0);
        renderBoardRows(listBox);
      }).catch(function (err) {
        b.loading = false;
        clear(listBox);
        listBox.appendChild(emptyBox('没能加载', err.message || '稍后重试'));
      });
    }

    function boardRunAll() {
      if (b.loading) { return; }
      var mode = tab === 'wrong' ? 'wrong' : 'favorite';
      var limit = 200;
      var cap = 600;
      var collected = [];
      var seen = {};
      var offset = 0;
      function step() {
        if (collected.length >= cap) { return Promise.resolve(); }
        var parts = ['mode=' + mode, 'limit=' + limit, 'offset=' + offset];
        if (b.bank) { parts.push('bank=' + encodeURIComponent(b.bank)); }
        if (b.subjectId) { parts.push('subject_id=' + encodeURIComponent(b.subjectId)); }
        if (b.chapterId) { parts.push('chapter_id=' + encodeURIComponent(b.chapterId)); }
        if (b.typeStr) { parts.push('type_strs=' + encodeURIComponent(b.typeStr)); }
        return apiGet(API + '/questions?' + parts.join('&')).then(function (r) {
          var list = arr(r && r.questions);
          for (var i = 0; i < list.length; i++) {
            var q = normQ(list[i]);
            if (!q.qid || seen[q.qid]) { continue; }
            seen[q.qid] = true;
            collected.push(q);
            if (collected.length >= cap) { break; }
          }
          offset += list.length;
          var more = r && r.hasMore === true
            ? true
            : (list.length >= limit && offset < num(r && r.total, 999999));
          if (!list.length || !more) { return; }
          return step();
        });
      }
      step().then(function () {
        if (!collected.length) { toast('列表还是空的'); return; }
        if (collected.length >= cap) {
          toast('已取最新 ' + cap + ' 题（上限 ' + cap + ' 题，建议按章节专项刷）');
        }
        openSession({
          title: tab === 'wrong' ? '错题重刷' : '收藏题专项刷',
          mode: mode,
          list: collected
        });
      }).catch(function (err) {
        toast('读取失败：' + (err.message || '网络异常'), true);
      });
    }

    refreshBoardFacets();
    loadBoard(1);
    b.loadPage = loadBoard;
  }

  function renderBoardRows(host) {
    clear(host);
    var b = S.board;
    /* 状态筛选在浏览器里做：服务端的 status 是「整桶」而不是「在这本错题里再分」，
       叠加它会把错题本换成全部未做题。 */
    var items = b.items;
    if (b.tab === 'wrong' && b.status) {
      if (b.status === 'markeddup') {
        items = items.filter(function (q) { return num(q.isDup, 0) === 1; });
      } else {
        var wantStatus = b.status === 'fuzzy' ? 2 : 3;
        items = items.filter(function (q) { return q.status === wantStatus; });
      }
    }
    if (!items.length) {
      if (!(b.total > 0)) {
        host.appendChild(emptyBox(
          b.tab === 'wrong' ? '错题本是空的' : '收藏夹是空的',
          b.tab === 'wrong' ? '答错一道题，它就会出现在这里。' : '在题目下方点一下星标就能收藏。'));
        return;
      }
    }
    var head = el('div', 'qz-row');
    head.appendChild(el('span', 'qz-dim',
      '共 ' + b.total + ' 题 · 第 ' + b.page + ' / ' + Math.max(1, b.totalPages) + ' 页'));
    host.appendChild(head);

    var baseIdx = (Math.max(1, b.page) - 1) * Math.max(1, b.pageSize);
    items.forEach(function (q, i) {
      var row = el('div', 'qz-res-row');
      row.appendChild(el('span', 'qz-res-n', String(baseIdx + i + 1)));
      var body = el('div', 'qz-res-b');
      var stem = el('span', 'qz-res-t');
      stem.innerHTML = rich(q.stem);
      body.appendChild(stem);

      var meta = el('div', 'qz-res-m');
      var seen = {};
      if (q.typeStr) { badgeOnce(meta, seen, q.typeStr); }
      var bn = q.bankName || bankLabel(q.bank);
      if (bn) { badgeOnce(meta, seen, bn); }
      if (q.subjectName) { badgeOnce(meta, seen, q.subjectName); }
      if (q.year) { badgeOnce(meta, seen, q.year); }
      if (q.school) { badgeOnce(meta, seen, q.school); }
      if (b.tab === 'wrong' && q.wrongCount) {
        meta.appendChild(el('span', 'qz-badge is-bad', '错 ' + q.wrongCount + ' 次'));
      }
      if (num(q.isDup, 0) === 1) {
        meta.appendChild(el('span', 'qz-badge is-warn', '已标重复'));
      }
      if (q.answer) {
        meta.appendChild(el('span', 'qz-badge is-ok',
          '答案 ' + (isSubjective(q) ? '见解析' : letters(q.answer))));
      }
      body.appendChild(meta);
      if (q.noteText) { body.appendChild(el('div', 'qz-res-note', q.noteText)); }
      row.appendChild(body);

      var acts = el('div', 'qz-res-a');
      var one = el('button', 'qz-btn is-sm', '重刷');
      one.type = 'button';
      on(one, 'click', function () {
        openSession({ title: '单题重刷', mode: b.tab === 'wrong' ? 'wrong' : 'favorite', list: [q] });
      });
      acts.appendChild(one);

      if (num(q.isDup, 0) === 1) {
        var restore = el('button', 'qz-btn is-sm is-soft qz-restore-dup-btn', '恢复题目');
        restore.type = 'button';
        on(restore, 'click', function () {
          restoreDupQuestion(q, restore, function () {
            b.items = b.items.filter(function (x) { return x.qid !== q.qid; });
            b.total = Math.max(0, num(b.total, 0) - 1);
            renderBoardRows(host);
          });
        });
        acts.appendChild(restore);
      }

      if (b.tab === 'wrong') {
        var learned = el('button', 'qz-btn is-sm is-soft qz-learned-btn', '已会');
        learned.type = 'button';
        on(learned, 'click', function () {
          markLearnedStandalone(q, learned, function (r, reverted) {
            if (reverted) {
              if (!b.items.some(function (x) { return x.qid === q.qid; })) {
                b.items.push(q);
                b.total += 1;
              }
            } else {
              b.items = b.items.filter(function (x) { return x.qid !== q.qid; });
              b.total = Math.max(0, b.total - 1);
            }
            renderBoardRows(host);
            refreshBoot();
          });
        });
        acts.appendChild(learned);
      }

      var fb = el('button', 'qz-btn is-sm is-soft qz-fb-btn', '纠错');
      fb.type = 'button';
      on(fb, 'click', function () { openFeedbackDialog(q); });
      acts.appendChild(fb);

      var drop = el('button', 'qz-btn is-sm', b.tab === 'wrong' ? '移出错题本' : '取消收藏');
      drop.type = 'button';
      on(drop, 'click', function () {
        drop.disabled = true;
        var payload = b.tab === 'wrong'
          ? { qid: q.qid, isWrongBook: false }
          : { qid: q.qid, isFavorite: false };
        apiPost(API + '/meta', payload).then(function () {
          b.items = b.items.filter(function (x) { return x.qid !== q.qid; });
          b.total = Math.max(0, b.total - 1);
          renderBoardRows(host);
          refreshBoot();
          toast(b.tab === 'wrong' ? '已移出错题本' : '已取消收藏');
        }).catch(function (err) {
          drop.disabled = false;
          toast('操作失败：' + (err.message || '网络异常'), true);
        });
      });
      acts.appendChild(drop);
      row.appendChild(acts);
      host.appendChild(row);
    });

    var pager = el('div', 'qz-pager');
    pager.id = 'qz-board-pager';
    var prev = el('button', 'qz-btn is-sm is-soft qz-pager-prev', '上一页');
    prev.type = 'button';
    prev.disabled = b.page <= 1;
    on(prev, 'click', function () { if (b.loadPage) { b.loadPage(b.page - 1); } });
    pager.appendChild(prev);
    pager.appendChild(el('span', 'qz-pager-info',
      '共 ' + b.total + ' 题 · 第 ' + b.page + ' / ' + Math.max(1, b.totalPages) + ' 页'));
    var next = el('button', 'qz-btn is-sm is-soft qz-pager-next', '下一页');
    next.type = 'button';
    next.disabled = !(b.hasMore || b.page < b.totalPages);
    on(next, 'click', function () { if (b.loadPage) { b.loadPage(b.page + 1); } });
    pager.appendChild(next);
    host.appendChild(pager);
  }


  /* ── 17.5 计划详情四图 SVG 仪表盘与手动 AI 诊断 ────────────────── */

  function openPlanDetail(plan) {
    var id = planID(plan);
    if (!id) { return; }
    S.detail.planID = id;
    S.detail.plan = plan;
    S.detail.data = null;
    S.detail.loading = true;
    S.detail.error = '';
    S.detail.aiBusy = false;
    S.detail.days = 14;
    /* 换一个计划就丢掉上一份预测与预设：拿 A 计划的曲线给 B 计划做预览，
       比什么都不显示更糟。 */
    S.detail.forecast = null;
    S.detail.preset = '';
    S.tab = 'plan-detail';
    S.view = 'plan-detail';
    try {
      if (window.history && window.history.pushState) {
        window.history.pushState({ qzView: 'plan-detail', planId: id }, '', window.location.href);
        S.detail.pushed = true;
      }
    } catch (e) {}
    paintView();
    try { window.scrollTo({ top: 0, behavior: 'smooth' }); } catch (e) {
      try { window.scrollTo(0, 0); } catch (e2) {}
    }
    fetchPlanAnalytics(id);
  }

  function leavePlanDetail(useHistory) {
    var wasPushed = !!S.detail.pushed;
    S.detail.pushed = false;
    S.tab = 'plan';
    S.view = 'plan';
    if (useHistory && wasPushed) {
      skipPop++;
      try { window.history.back(); } catch (e) { skipPop = Math.max(0, skipPop - 1); }
    }
    paintView();
  }

  function fetchPlanAnalytics(id, days) {
    var win = 14;
    if (days === 30 || days === 0 || days === 14) {
      win = days;
    } else if (S.detail.days === 30 || S.detail.days === 0) {
      win = S.detail.days;
    }
    S.detail.days = win;
    S.detail.loading = true;
    S.detail.error = '';
    if (S.tab === 'plan-detail' && S.detail.planID === id) { paintView(); }
    var analyticsPath = API + '/plans/' + encodeURIComponent(id) + '/analytics?days=' + win;
    var forecastPath = API + '/plans/' + encodeURIComponent(id) + '/forecast';
    var pAnalytics = apiGet(analyticsPath);
    var pForecast = S.detail.forecast
      ? Promise.resolve(null)
      : apiGet(forecastPath).catch(function () { return null; });
    Promise.all([pAnalytics, pForecast]).then(function (res) {
      if (S.tab !== 'plan-detail' || S.detail.planID !== id) { return; }
      var r = res[0];
      var fc = res[1];
      S.detail.loading = false;
      S.detail.data = r || {};
      if (r && r.plan) { S.detail.plan = r.plan; }
      if (fc) {
        S.detail.forecast = fc;
        var items = arr(fc && fc.items);
        var out = [];
        for (var i = 0; i < items.length; i++) {
          out.push({ dayOffset: i, label: forecastDayLabel(i), dueCount: num(items[i].dueCount, 0) });
        }
        S.detail.data.forecast7d = out;
      }
      paintView();
    }).catch(function (err) {
      if (S.tab !== 'plan-detail' || S.detail.planID !== id) { return; }
      S.detail.loading = false;
      S.detail.error = (err && err.message) || '分析数据没能加载';
      paintView();
    });
  }

  /* loadPlanForecast 取回预测载荷。days 为 0 表示「宽度由服务层决定」：
     有截止日就取剩余天数（最多 90），否则 60 天。只想要一周的小卡传 7。
     S.detail.forecast 存的是原始载荷——三分支、观察期、反压建议都在里面，
     卡片的每一次重绘（切预设、切宽度）都读它，不再重复请求。 */
  function loadPlanForecast(id, days) {
    var width = num(days, 0);
    var path = API + '/plans/' + encodeURIComponent(id) + '/forecast';
    if (width > 0) { path += '?days=' + width; }
    apiGet(path).then(function (r) {
      if (S.tab !== 'plan-detail' || S.detail.planID !== id) { return; }
      S.detail.forecast = r || null;
      var items = arr(r && r.items);
      var out = [];
      for (var i = 0; i < items.length; i++) {
        out.push({ dayOffset: i, label: forecastDayLabel(i), dueCount: num(items[i].dueCount, 0) });
      }
      if (S.detail.data) { S.detail.data.forecast7d = out; }
      paintView();
    }).catch(function () {});
  }

  function forecastDayLabel(i) {
    if (i === 0) { return '今日'; }
    if (i === 1) { return '明天'; }
    if (i === 2) { return '后天'; }
    return '第' + (i + 1) + '天';
  }

  function paintPlanDetail(host) {
    var d = S.detail;
    var plan = (d.data && d.data.plan) || d.plan || activePlan();
    var title = plan ? planName(plan) : '计划详情';

    var top = subTop(title, '返回计划', function () { leavePlanDetail(true); });
    var tools = el('div', 'qz-home-tools');
    var gear = iconBtn('gear', '设置');
    on(gear, 'click', openSettings);
    tools.appendChild(gear);
    top.appendChild(tools);
    host.appendChild(top);

    if (plan && plan.scope) {
      host.appendChild(scopeTags(plan.scope));
    }

    if (d.loading) {
      var loadCard = el('div', 'qz-card');
      loading(loadCard, '正在整理学习数据');
      host.appendChild(loadCard);
      return;
    }

    if (d.error) {
      var errCard = el('div', 'qz-card');
      errCard.appendChild(el('h2', 'qz-h2', '学习数据没能加载'));
      errCard.appendChild(el('p', 'qz-sub', d.error));
      var retry = el('button', 'qz-btn is-soft', '重新加载');
      retry.type = 'button';
      on(retry, 'click', function () {
        if (d.planID) { paintView(); fetchPlanAnalytics(d.planID); }
      });
      errCard.appendChild(retry);
      host.appendChild(errCard);
      return;
    }

    var data = d.data || {};
    var sum = data.summary || {};
    var mas = data.mastery || {};

    /* 反压确认条必须出现在计划页最顶部：它是一次「要不要改配额」的提问，
       埋在图表下面等于偷偷改。服务端只在最近三个活跃日都显示压力时才给这条建议。 */
    var fc = d.forecast || {};
    var rampBar = buildRampBar(plan);
    if (rampBar) { host.appendChild(rampBar); }
    if (fc.backpressure) { host.appendChild(buildBackpressureBar(plan, fc.backpressure)); }
    var totalM = num(mas.total, 0);
    var masteredM = num(mas.mastered, 0);
    var unlearnedM = num(mas.unlearned, 0);
    var masteryRate = accFromCount(masteredM, totalM);
    var streakDays = num(sum.streakDays, 0);
    var avgDaily = num(sum.avgDaily, 0);
    var estDays = num(sum.estimatedFinishDays, 0);
    var wrongInScope = num(sum.wrongBookInScope, 0);
    var totalDone = num(sum.totalDone, 0);
    var overallAcc = accFromPct(sum.overallAccuracy, totalDone);

    var kpis = el('div', 'qz-kpi-grid');
    function addKpi(label, val, sub, valCls) {
      var c = el('div', 'qz-kpi');
      c.appendChild(el('span', 'qz-kpi-l', label));
      c.appendChild(el('span', 'qz-kpi-v' + (valCls ? ' ' + valCls : ''), val));
      c.appendChild(el('span', 'qz-kpi-s', sub));
      kpis.appendChild(c);
    }
    addKpi('总掌握率', masteryRate, masteredM + ' / ' + totalM + ' 题', totalM > 0 && masteredM > 0 ? 'is-ok' : '');
    addKpi('总体正确率', overallAcc, '累计已做 ' + totalDone + ' 题', '');
    addKpi('连续学习天数', streakDays + ' 天', '日均 ' + fmtDec(avgDaily) + ' 题', '');
    var estText = estDays > 0 ? (estDays + ' 天') : (totalM > 0 && unlearnedM === 0 ? '已完成' : '—');
    addKpi('预计完成天数', estText, '范围内错题 ' + wrongInScope + ' 题', '');
    host.appendChild(kpis);

    var beh = data.behavior || {};
    var behRow = el('div', 'qz-beh-strip');
    behRow.appendChild(el('span', 'qz-beh-item', '不会 ' + fmtNum(num(beh.dontKnowCount, 0))));
    behRow.appendChild(el('span', 'qz-beh-sep', ' · '));
    behRow.appendChild(el('span', 'qz-beh-item', '部分会 ' + fmtNum(num(beh.partialCount, 0))));
    behRow.appendChild(el('span', 'qz-beh-sep', ' · '));
    behRow.appendChild(el('span', 'qz-beh-item', '蒙对 ' + fmtNum(num(beh.guessedCount, 0))));
    behRow.appendChild(el('span', 'qz-beh-sep', ' · '));
    behRow.appendChild(el('span', 'qz-beh-item', '直接掌握 ' + fmtNum(num(beh.directMasterCount, 0))));
    /* 误触撤回次数只在真的发生过时出现：一条恒为 0 的统计只会占位置。 */
    if (num(beh.misclickCount, 0) > 0) {
      behRow.appendChild(el('span', 'qz-beh-sep', ' · '));
      behRow.appendChild(el('span', 'qz-beh-item', '点错/看错 ' + fmtNum(beh.misclickCount)));
    }
    host.appendChild(behRow);

    var grid = el('div', 'qz-dash-grid');
    grid.appendChild(buildMasteryCard(mas));
    grid.appendChild(buildTrendCard(arr(data.trend14d), data));
    grid.appendChild(buildForecastCard(data));
    grid.appendChild(buildWeakCard(arr(data.weakNodes)));
    host.appendChild(grid);

    host.appendChild(buildAIAdviceCard(d.planID, data));
  }

  function buildMasteryCard(mas) {
    var card = el('div', 'qz-card qz-chart-card');
    var head = el('div', 'qz-chart-h');
    head.appendChild(el('h2', 'qz-h2', '掌握度分布'));
    var total = num(mas && mas.total, 0);
    head.appendChild(el('span', 'qz-chart-sub', '范围共 ' + fmtNum(total) + ' 题'));
    card.appendChild(head);

    var mastered = num(mas && mas.mastered, 0);
    var reviewing = num(mas && mas.reviewing, 0);
    var learning = num(mas && mas.learning, 0);
    var unlearned = num(mas && mas.unlearned, 0);
    if (!total) { total = mastered + reviewing + learning + unlearned; }

    var wrap = el('div', 'qz-donut-wrap');
    var box = el('div', 'qz-donut-box');
    var r = 58;
    var C = 2 * Math.PI * r;
    var segs = [
      { key: 'mastered', label: '已掌握', val: mastered, cls: 'qz-seg-mastered', dot: 'is-mastered' },
      { key: 'reviewing', label: '复习中', val: reviewing, cls: 'qz-seg-reviewing', dot: 'is-reviewing' },
      { key: 'learning', label: '学习中', val: learning, cls: 'qz-seg-learning', dot: 'is-learning' },
      { key: 'unlearned', label: '未学', val: unlearned, cls: 'qz-seg-unlearned', dot: 'is-unlearned' }
    ];
    var circles = '<circle cx="80" cy="80" r="' + r + '" class="qz-ring-bg"/>';
    var offset = 0;
    if (total > 0) {
      for (var i = 0; i < segs.length; i++) {
        if (segs[i].val <= 0) { continue; }
        var len = (segs[i].val / total) * C;
        circles += '<circle cx="80" cy="80" r="' + r + '" class="' + segs[i].cls + '" ' +
          'transform="rotate(-90 80 80)" ' +
          'stroke-dasharray="' + len.toFixed(2) + ' ' + C.toFixed(2) + '" ' +
          'stroke-dashoffset="' + (-offset).toFixed(2) + '"/>';
        offset += len;
      }
    }
    var svgBox = el('div', 'qz-donut-svg');
    svgBox.innerHTML = '<svg class="qz-svg-donut" viewBox="0 0 160 160" role="img" aria-label="掌握度分布">' +
      circles + '</svg>';
    box.appendChild(svgBox);

    var center = el('div', 'qz-donut-center');
    center.appendChild(el('strong', 'qz-donut-pct', accFromCount(mastered, total)));
    center.appendChild(el('span', 'qz-donut-sub', '已掌握'));
    box.appendChild(center);
    wrap.appendChild(box);

    var leg = el('div', 'qz-donut-legend');
    segs.forEach(function (s) {
      var row = el('div', 'qz-leg-row');
      row.appendChild(el('i', 'qz-leg-dot ' + s.dot));
      row.appendChild(el('span', 'qz-leg-name', s.label));
      row.appendChild(el('span', 'qz-leg-val', fmtNum(s.val) + ' 题 · ' + accFromCount(s.val, total)));
      leg.appendChild(row);
    });
    wrap.appendChild(leg);
    card.appendChild(wrap);
    return card;
  }

  function buildTrendCard(items, data) {
    var win = S.detail.days === 30 ? 30 : (S.detail.days === 0 ? 0 : 14);
    var title = win === 30 ? '近 30 天学习趋势' : (win === 0 ? '全部历史学习趋势' : '近 14 天学习趋势');
    var card = el('div', 'qz-card qz-chart-card');
    var head = el('div', 'qz-chart-h');
    head.appendChild(el('h2', 'qz-h2', title));
    var leg = el('div', 'qz-chart-leg');
    [['is-new', '新学'], ['is-rev', '复习'], ['is-acc', '正确率']].forEach(function (it) {
      var s = el('span', 'qz-chart-leg-i');
      s.appendChild(el('i', 'qz-chart-leg-dot ' + it[0]));
      s.appendChild(document.createTextNode(it[1]));
      leg.appendChild(s);
    });
    head.appendChild(leg);
    card.appendChild(head);

    var winRow = el('div', 'qz-scroll-x qz-trend-windows');
    [['14', '近14天'], ['30', '近30天'], ['0', '全部']].forEach(function (w) {
      var active = num(w[0], 0) === win;
      var b = el('button', 'qz-pill' + (active ? ' is-on' : ''), w[1]);
      b.type = 'button';
      b.setAttribute('data-days', w[0]);
      on(b, 'click', function () {
        if (num(w[0], 0) === win) { return; }
        fetchPlanAnalytics(S.detail.planID, num(w[0], 0));
      });
      winRow.appendChild(b);
    });
    card.appendChild(winRow);

    if (data && data.hasPreLogHistory === true) {
      var earliest = String(data.earliestDayYmd || '').trim();
      card.appendChild(el('p', 'qz-chart-note qz-trend-note',
        earliest ? ('更早作答仅保留累计状态，逐日曲线自 ' + earliest + ' 起')
          : '更早作答仅保留累计状态，逐日曲线自最早记录日起'));
    }

    var maxDay = 0;
    var sumDone = 0;
    for (var i = 0; i < items.length; i++) {
      var tot = num(items[i].newDone, 0) + num(items[i].reviewDone, 0);
      sumDone += tot;
      if (tot > maxDay) { maxDay = tot; }
    }
    if (!items.length || sumDone === 0) {
      card.appendChild(el('div', 'qz-chart-empty', '开始刷题后这里会记录你每天的节奏'));
      return card;
    }

    var n = items.length;
    var wide = n > 30;
    var H = 196;
    var padL = 32, padR = 34, padT = 18, padB = 30;
    var W = wide ? Math.max(420, Math.round(n * 14 + padL + padR)) : 420;
    var innerW = W - padL - padR;
    var innerH = H - padT - padB;
    var baseY = padT + innerH;
    var step = innerW / Math.max(1, n);
    var barW = Math.max(8, Math.min(18, step * 0.56));
    var yMax = Math.max(4, Math.ceil(maxDay * 1.15));

    var out = [];
    out.push('<line x1="' + padL + '" y1="' + padT + '" x2="' + (W - padR) + '" y2="' + padT + '" class="qz-svg-grid"/>');
    out.push('<line x1="' + padL + '" y1="' + (padT + innerH / 2).toFixed(1) + '" x2="' + (W - padR) + '" y2="' + (padT + innerH / 2).toFixed(1) + '" class="qz-svg-grid"/>');
    out.push('<line x1="' + padL + '" y1="' + baseY + '" x2="' + (W - padR) + '" y2="' + baseY + '" class="qz-svg-axis"/>');

    out.push('<text x="' + (padL - 5) + '" y="' + (padT + 4) + '" text-anchor="end" class="qz-svg-lbl">' + yMax + '</text>');
    out.push('<text x="' + (padL - 5) + '" y="' + (padT + innerH / 2 + 4).toFixed(1) + '" text-anchor="end" class="qz-svg-lbl">' + Math.round(yMax / 2) + '</text>');
    out.push('<text x="' + (padL - 5) + '" y="' + (baseY + 4) + '" text-anchor="end" class="qz-svg-lbl">0</text>');

    out.push('<text x="' + (W - padR + 5) + '" y="' + (padT + 4) + '" text-anchor="start" class="qz-svg-lbl">100%</text>');
    out.push('<text x="' + (W - padR + 5) + '" y="' + (padT + innerH / 2 + 4).toFixed(1) + '" text-anchor="start" class="qz-svg-lbl">50%</text>');

    var lineCmds = [];
    var dots = [];
    var penDown = false;
    var lblStep = wide ? Math.max(1, Math.ceil(n / 10)) : 3;
    for (var j = 0; j < n; j++) {
      var it = items[j] || {};
      var cx = padL + step * (j + 0.5);
      var bx = cx - barW / 2;
      var nd = num(it.newDone, 0);
      var rd = num(it.reviewDone, 0);
      var totalD = nd + rd;
      var hNew = (nd / yMax) * innerH;
      var hRev = (rd / yMax) * innerH;

      if (hNew > 0) {
        var yNew = baseY - hNew;
        out.push('<rect x="' + bx.toFixed(1) + '" y="' + yNew.toFixed(1) + '" width="' + barW.toFixed(1) +
          '" height="' + Math.max(2, hNew).toFixed(1) + '" rx="3" class="qz-bar-new"/>');
      }
      if (hRev > 0) {
        var yRev = baseY - hNew - hRev;
        out.push('<rect x="' + bx.toFixed(1) + '" y="' + yRev.toFixed(1) + '" width="' + barW.toFixed(1) +
          '" height="' + Math.max(2, hRev).toFixed(1) + '" rx="3" class="qz-bar-rev"/>');
      }

      if (totalD > 0) {
        var cw = num(it.correctDone, 0) + num(it.wrongDone, 0);
        var accText = cw > 0 ? accFromCount(num(it.correctDone, 0), cw) : accFromPct(it.accuracy, cw);
        if (accText !== '—') {
          var acc = num(String(accText).replace('%', ''), 0);
          var py = baseY - (Math.max(0, Math.min(100, acc)) / 100) * innerH;
          lineCmds.push((penDown ? 'L' : 'M') + cx.toFixed(1) + ' ' + py.toFixed(1));
          penDown = true;
          dots.push('<circle cx="' + cx.toFixed(1) + '" cy="' + py.toFixed(1) + '" r="3" class="qz-acc-dot"/>');
        } else {
          penDown = false;
        }
      } else {
        penDown = false;
      }

      if ((j % lblStep === 0 && j < n - 2) || j === n - 1) {
        var lbl = esc(String(pick(it, ['label', 'dayYmd'], '')));
        out.push('<text x="' + cx.toFixed(1) + '" y="' + (H - 8) + '" text-anchor="middle" class="qz-svg-lbl">' + lbl + '</text>');
      }
    }

    if (lineCmds.length > 1) {
      out.push('<path d="' + lineCmds.join(' ') + '" class="qz-acc-line"/>');
    }
    for (var k = 0; k < dots.length; k++) { out.push(dots[k]); }

    var wrap = el('div', 'qz-svg-wrap' + (wide ? ' qz-svg-scroll' : ''));
    if (wide) {
      try { wrap.style.overflowX = 'auto'; } catch (e0) {}
      wrap.innerHTML = '<svg class="qz-svg-chart" width="' + W + '" height="' + H +
        '" viewBox="0 0 ' + W + ' ' + H +
        '" role="img" aria-label="' + esc(title) + '">' + out.join('') + '</svg>';
    } else {
      wrap.innerHTML = '<svg class="qz-svg-chart" viewBox="0 0 ' + W + ' ' + H +
        '" role="img" aria-label="' + esc(title) + '">' + out.join('') + '</svg>';
    }
    card.appendChild(wrap);
    return card;
  }

  /* 三分支预测卡（M10）。
     乐观 / 基准 / 承压三条曲线来自服务端的同源推演：每条都是同一窗口上的逐日复习量，
     因此这里只画线，不自己推导任何一点。冷启动（活跃日 < 14 天）时服务端不伪造个人曲线，
     而是给出三档预设；读者点哪一档，对应的那条线被重点突出，其余两条退成参考。
     预设只换参考线，不改配额——配额永远要读者自己确认。 */
  var FORECAST_PRESET_BRANCH = { easy: 'optimistic', standard: 'base', stress: 'stress' };
  var FORECAST_BRANCH_LABEL = { optimistic: '乐观', base: '基准', stress: '承压' };

  function forecastPresetKey(fc) {
    if (S.detail.preset) { return S.detail.preset; }
    var list = arr(fc && fc.presets);
    for (var i = 0; i < list.length; i++) {
      if (list[i] && list[i].selected) { return String(list[i].key || 'standard'); }
    }
    return 'standard';
  }

  function buildForecastCard(data) {
    var fc = S.detail.forecast || {};
    var branches = fc.branches || null;
    var card = el('div', 'qz-card qz-chart-card');
    var head = el('div', 'qz-chart-h');
    head.appendChild(el('h2', 'qz-h2', '未来复习负荷'));
    if (branches) {
      head.appendChild(el('span', 'qz-chart-sub',
        '推演 ' + num(fc.horizonDays, 0) + ' 天 · 乐观 / 基准 / 承压'));
    } else {
      head.appendChild(el('span', 'qz-chart-sub', '按到期卡片统计'));
    }
    card.appendChild(head);

    /* 预测接口失败时退回分析载荷里的逐日到期量：一张只有柱子的旧图，
       也好过一块写着「暂无数据」的空白。 */
    if (!branches) {
      card.appendChild(buildForecastBars(arr(data && data.forecast7d)));
      return card;
    }

    var presetKey = forecastPresetKey(fc);
    var focus = FORECAST_PRESET_BRANCH[presetKey] || 'base';
    var series = [
      { key: 'optimistic', items: arr(branches.optimistic) },
      { key: 'base', items: arr(branches.base) },
      { key: 'stress', items: arr(branches.stress) }
    ];
    var n = 0;
    var yMax = 4;
    for (var s = 0; s < series.length; s++) {
      if (series[s].items.length > n) { n = series[s].items.length; }
      for (var i = 0; i < series[s].items.length; i++) {
        var v = num(series[s].items[i].dueCount, 0);
        if (v > yMax) { yMax = v; }
      }
    }
    if (!n) {
      card.appendChild(el('div', 'qz-chart-empty', '还没有足够的复习记录用于推演'));
      return card;
    }
    yMax = Math.ceil(yMax * 1.15);

    var W = 420, H = 196;
    var padL = 32, padR = 34, padT = 18, padB = 30;
    var innerW = W - padL - padR;
    var innerH = H - padT - padB;
    var baseY = padT + innerH;
    var step = innerW / Math.max(1, n - 1);

    var out = [];
    out.push('<line x1="' + padL + '" y1="' + padT + '" x2="' + (W - padR) + '" y2="' + padT + '" class="qz-svg-grid"/>');
    out.push('<line x1="' + padL + '" y1="' + (padT + innerH / 2).toFixed(1) + '" x2="' + (W - padR) + '" y2="' + (padT + innerH / 2).toFixed(1) + '" class="qz-svg-grid"/>');
    out.push('<line x1="' + padL + '" y1="' + baseY + '" x2="' + (W - padR) + '" y2="' + baseY + '" class="qz-svg-axis"/>');
    out.push('<text x="' + (padL - 5) + '" y="' + (padT + 4) + '" text-anchor="end" class="qz-svg-lbl">' + yMax + '</text>');
    out.push('<text x="' + (padL - 5) + '" y="' + (baseY + 4) + '" text-anchor="end" class="qz-svg-lbl">0</text>');

    for (var t = 0; t < series.length; t++) {
      var cmds = [];
      for (var j = 0; j < series[t].items.length; j++) {
        var x = padL + step * j;
        var y = baseY - (num(series[t].items[j].dueCount, 0) / yMax) * innerH;
        cmds.push((j === 0 ? 'M' : 'L') + x.toFixed(1) + ' ' + y.toFixed(1));
      }
      out.push('<path d="' + cmds.join(' ') + '" class="qz-fc-line is-' + series[t].key +
        (series[t].key === focus ? ' is-focus' : '') + '"/>');
    }

    /* 横轴只标三个点：首日、中点、末日。60 天全标出来是一排糊在一起的字。 */
    var marks = [0];
    if (n > 4) { marks.push(Math.floor((n - 1) / 2)); }
    if (n > 1) { marks.push(n - 1); }
    for (var k = 0; k < marks.length; k++) {
      out.push('<text x="' + (padL + step * marks[k]).toFixed(1) + '" y="' + (H - 8) +
        '" text-anchor="middle" class="qz-svg-lbl">' + esc(forecastDayLabel(marks[k])) + '</text>');
    }

    var wrap = el('div', 'qz-svg-wrap');
    wrap.innerHTML = '<svg class="qz-svg-chart" viewBox="0 0 ' + W + ' ' + H +
      '" role="img" aria-label="未来复习负荷三分支推演">' + out.join('') + '</svg>';
    card.appendChild(wrap);

    var leg = el('div', 'qz-chart-leg');
    for (var q = 0; q < series.length; q++) {
      var item = el('span', 'qz-chart-leg-i' + (series[q].key === focus ? ' is-focus' : ''));
      item.appendChild(el('i', 'qz-fc-dot is-' + series[q].key));
      item.appendChild(document.createTextNode(FORECAST_BRANCH_LABEL[series[q].key]));
      leg.appendChild(item);
    }
    card.appendChild(leg);

    /* 宽度切换：近 7 天是首页小卡要的宽度，全周期交给服务端按截止日决定。 */
    var widths = el('div', 'qz-scroll-x qz-fc-widths');
    [['7', '近 7 天'], ['0', '全周期']].forEach(function (w) {
      var active = (w[0] === '7') === (num(fc.days, 0) === 7);
      var b = el('button', 'qz-pill' + (active ? ' is-on' : ''), w[1]);
      b.type = 'button';
      b.setAttribute('data-days', w[0]);
      on(b, 'click', function () { loadPlanForecast(S.detail.planID, num(w[0], 0)); });
      widths.appendChild(b);
    });
    card.appendChild(widths);

    if (fc.inObservationPeriod) { card.appendChild(buildForecastPresets(fc, presetKey)); }
    return card;
  }

  /* buildForecastPresets 是冷启动的三档基准。服务端只在自己判定「还在观察期」时下发，
     因此这里绝不自己插值出一条假曲线：三档只是三条不同的参考线。 */
  function buildForecastPresets(fc, presetKey) {
    var box = el('div', 'qz-fc-note');
    box.id = 'qz-fc-note';
    box.appendChild(el('b', 'qz-fc-note-t', '前 14 天为数据观察期'));
    box.appendChild(el('span', 'qz-fc-note-s',
      '这段时间还没有你自己的历史分布，曲线按下面这档基准推演。换一档只是换一条参考线，不会改配额。'));
    var list = arr(fc.presets);
    if (!list.length) {
      list = [
        { key: 'easy', label: '轻松', correctRate: 0.8 },
        { key: 'standard', label: '标准', correctRate: 0.65 },
        { key: 'stress', label: '承压', correctRate: 0.5 }
      ];
    }
    var row = el('div', 'qz-scroll-x qz-fc-presets');
    for (var i = 0; i < list.length; i++) {
      (function (p) {
        var key = String((p && p.key) || '');
        var label = String((p && p.label) || key);
        var rateText = accFromRatio(p && p.correctRate, 1);
        var b = el('button', 'qz-pill qz-fc-preset' + (key === presetKey ? ' is-on' : ''),
          label + ' ' + rateText);
        b.type = 'button';
        b.setAttribute('data-preset', key);
        on(b, 'click', function () {
          S.detail.preset = key;
          paintView();
        });
        row.appendChild(b);
      })(list[i]);
    }
    box.appendChild(row);
    return box;
  }

  /* buildForecastBars 是 /forecast 不可达时的退路：只有逐日到期量，没有分支。 */
  function buildForecastBars(items) {
    var list = items.length ? items : [
      { dayOffset: 0, label: '今日', dueCount: 0 },
      { dayOffset: 1, label: '明天', dueCount: 0 },
      { dayOffset: 2, label: '后天', dueCount: 0 },
      { dayOffset: 3, label: '第4天', dueCount: 0 },
      { dayOffset: 4, label: '第5天', dueCount: 0 },
      { dayOffset: 5, label: '第6天', dueCount: 0 },
      { dayOffset: 6, label: '第7天', dueCount: 0 }
    ];
    var maxDue = 0;
    for (var i = 0; i < list.length; i++) {
      var c = num(list[i].dueCount, 0);
      if (c > maxDue) { maxDue = c; }
    }

    var W = 420, H = 196;
    var padL = 16, padR = 16, padT = 26, padB = 30;
    var innerW = W - padL - padR;
    var innerH = H - padT - padB;
    var baseY = padT + innerH;
    var n = list.length;
    var step = innerW / Math.max(1, n);
    var barW = Math.max(18, Math.min(34, step * 0.56));
    var yMax = Math.max(4, Math.ceil(maxDue * 1.18));

    var out = [];
    out.push('<line x1="' + padL + '" y1="' + (padT + innerH / 2).toFixed(1) + '" x2="' + (W - padR) + '" y2="' + (padT + innerH / 2).toFixed(1) + '" class="qz-svg-grid"/>');
    out.push('<line x1="' + padL + '" y1="' + baseY + '" x2="' + (W - padR) + '" y2="' + baseY + '" class="qz-svg-axis"/>');

    for (var j = 0; j < n; j++) {
      var it = list[j] || {};
      var due = num(it.dueCount, 0);
      var cx = padL + step * (j + 0.5);
      var bx = cx - barW / 2;
      var bh = due > 0 ? Math.max(6, (due / yMax) * innerH) : 3;
      var by = baseY - bh;
      var barCls = due === 0 ? 'qz-fbar-zero'
        : ((num(it.dayOffset, j) === 0) ? 'qz-fbar-today' : 'qz-fbar');
      out.push('<rect x="' + bx.toFixed(1) + '" y="' + by.toFixed(1) + '" width="' + barW.toFixed(1) +
        '" height="' + bh.toFixed(1) + '" rx="4" class="' + barCls + '"/>');
      out.push('<text x="' + cx.toFixed(1) + '" y="' + (by - 6).toFixed(1) + '" text-anchor="middle" class="qz-svg-val">' + due + '</text>');
      var lbl = esc(String(pick(it, ['label'], '第' + (j + 1) + '天')));
      out.push('<text x="' + cx.toFixed(1) + '" y="' + (H - 8) + '" text-anchor="middle" class="qz-svg-lbl">' + lbl + '</text>');
    }

    var wrap = el('div', 'qz-svg-wrap');
    wrap.innerHTML = '<svg class="qz-svg-chart" viewBox="0 0 ' + W + ' ' + H +
      '" role="img" aria-label="未来复习负荷预测">' + out.join('') + '</svg>';
    return wrap;
  }

  /* 反压确认条（M10）。它出现在计划页最顶部，因为「要不要改配额」是一个必须被看见的问题。
     调整前后两个数字都印出来：读者看不懂的配额变更，就是读者无法信任的配额变更。 */
  function buildBackpressureBar(plan, advice) {
    var bar = el('div', 'qz-bp-bar');
    bar.id = 'qz-bp-bar';
    var main = el('div', 'qz-bp-main');
    main.appendChild(el('b', 'qz-bp-t', '时间预算建议'));
    main.appendChild(el('span', 'qz-bp-reason',
      String((advice && advice.reason) || '最近几天的完课率显示今日配额偏重。')));

    var dn = num(advice && advice.deltaNew, 0);
    var dr = num(advice && advice.deltaReview, 0);
    var curNew = num(plan && plan.dailyNew, 0);
    var curRev = num(plan && plan.dailyReview, 0);
    var preview = el('div', 'qz-bp-preview');
    preview.appendChild(el('span', 'qz-bp-quota',
      '新题 ' + curNew + ' 改为 ' + Math.max(0, curNew - dn)));
    preview.appendChild(el('span', 'qz-bp-quota',
      '复习 ' + curRev + ' 改为 ' + Math.max(0, curRev + dr)));
    if (num(advice && advice.lambda, 0) > 0) {
      preview.appendChild(el('span', 'qz-bp-quota is-dim',
        '等时长置换 ×' + fmtDec(advice.lambda)));
    }
    main.appendChild(preview);
    bar.appendChild(main);

    var acts = el('div', 'qz-bp-acts');
    var ok = el('button', 'qz-btn is-sm is-primary', '确认调整');
    ok.type = 'button';
    ok.id = 'qz-bp-apply';
    on(ok, 'click', function () { applyBackpressure(plan, advice, ok); });
    acts.appendChild(ok);
    /* 有快照才有撤销：一个从没改过配额的计划不该出现一个永远失败的按钮。 */
    if (plan && plan.prevQuota) {
      var undo = el('button', 'qz-btn is-sm is-soft', '一键撤销上次调整');
      undo.type = 'button';
      undo.id = 'qz-bp-undo';
      on(undo, 'click', function () { undoBackpressure(plan, undo); });
      acts.appendChild(undo);
    }
    bar.appendChild(acts);
    return bar;
  }

  /* adoptPlan 把服务端刚返回的计划写进详情页的两处缓存：
     顶部确认条读 S.detail.plan，图表卡读 S.detail.data.plan。 */
  function adoptPlan(plan) {
    if (!plan) { return; }
    S.detail.plan = plan;
    if (S.detail.data) { S.detail.data.plan = plan; }
  }

  /* 反压只改配额、不改 due_at，而且只在读者按下「确认调整」之后才写库。
     两个按钮共用一次刷新：先取回刷新后的计划，再重取分析载荷，
     否则页面上的 KPI 与曲线会各自说一套。 */
  function applyBackpressure(plan, advice, btn) {
    var id = planID(plan);
    if (!id) { return; }
    if (btn) { btn.disabled = true; }
    apiPost(API + '/plans/' + encodeURIComponent(id) + '/quota/apply', {
      deltaNew: num(advice && advice.deltaNew, 0),
      deltaReview: num(advice && advice.deltaReview, 0),
      reason: String((advice && advice.reason) || '')
    }).then(function (r) {
      adoptPlan(r && r.plan);
      toast('配额已按建议调整');
      return refreshBoot();
    }).then(function () {
      if (S.tab === 'plan-detail' && S.detail.planID === id) { fetchPlanAnalytics(id); }
    }).catch(function (err) {
      if (btn) { btn.disabled = false; }
      toast('调整失败：' + (err.message || '网络异常'), true);
    });
  }

  function undoBackpressure(plan, btn) {
    var id = planID(plan);
    if (!id) { return; }
    if (btn) { btn.disabled = true; }
    apiPost(API + '/plans/' + encodeURIComponent(id) + '/quota/undo', {}).then(function (r) {
      adoptPlan(r && r.plan);
      toast(r && r.undone ? '已撤销上次调整' : '没有可撤销的调整');
      return refreshBoot();
    }).then(function () {
      if (S.tab === 'plan-detail' && S.detail.planID === id) { fetchPlanAnalytics(id); }
    }).catch(function (err) {
      if (btn) { btn.disabled = false; }
      toast('撤销失败：' + (err.message || '网络异常'), true);
    });
  }

  function buildWeakCard(nodes) {
    var card = el('div', 'qz-card qz-chart-card');
    var head = el('div', 'qz-chart-h');
    head.appendChild(el('h2', 'qz-h2', '薄弱章节排行'));
    head.appendChild(el('span', 'qz-chart-sub', '点击直接专项巩固'));
    card.appendChild(head);

    var top = nodes.slice(0, 8);
    if (!top.length) {
      card.appendChild(el('div', 'qz-chart-empty', '暂无薄弱记录，多做几道题后这里会自动定位薄弱章节'));
      return card;
    }

    var list = el('div', 'qz-weak-list');
    top.forEach(function (wn) {
      var done = num(wn.doneCount, 0);
      var correct = num(wn.correctCount, 0);
      var wrong = num(wn.wrongCount, 0);
      var accText = done > 0 ? accFromCount(correct, done) : accFromPct(wn.accuracy, done);
      var acc = accText === '—' ? -1 : num(String(accText).replace('%', ''), 0);
      var tone = acc < 0 ? '' : (acc < 60 ? 'is-bad' : (acc < 80 ? 'is-warn' : 'is-ok'));

      var btn = el('button', 'qz-weak-row');
      btn.type = 'button';

      var rowTop = el('div', 'qz-weak-top');
      /* #16 全称 Tooltip + 点开看全文：两行放不下的章节名在手机上永远读不全。 */
      var weakTitle = el('span', 'qz-weak-t', String(pick(wn, ['title', 'name'], '未命名章节')));
      weakTitle.title = weakTitle.textContent;
      on(weakTitle, 'click', function () { weakTitle.classList.toggle('is-open'); });
      rowTop.appendChild(weakTitle);
      if (wn.bankKey) { rowTop.appendChild(el('span', 'qz-badge', bankLabel(wn.bankKey))); }
      if (wrong > 0) { rowTop.appendChild(el('span', 'qz-badge is-bad', '错 ' + wrong)); }
      rowTop.appendChild(el('span', 'qz-weak-acc ' + tone, accText));
      btn.appendChild(rowTop);

      var barWrap = el('div', 'qz-weak-bar');
      var bar = el('div', 'qz-bar is-thin');
      var fill = el('i', tone === 'is-ok' ? '' : tone);
      fill.style.width = (acc < 0 ? 0 : Math.max(4, acc)) + '%';
      bar.appendChild(fill);
      barWrap.appendChild(bar);
      barWrap.appendChild(el('span', 'qz-weak-go', '专项巩固'));
      btn.appendChild(barWrap);

      on(btn, 'click', function () { startWeakNodePractice(wn); });
      list.appendChild(btn);
    });
    card.appendChild(list);
    return card;
  }

  function startWeakNodePractice(wn) {
    var nid = String(pick(wn, ['nodeId', 'id'], ''));
    var bank = String(pick(wn, ['bankKey', 'bank'], ''));
    var title = String(pick(wn, ['title', 'name'], '薄弱专项'));
    if (!nid) { return; }

    function launchFromTree(nodes) {
      for (var i = 0; i < nodes.length; i++) {
        var n = nodes[i] || {};
        if (treeNodeId(n) === nid) {
          openNode(n, bank, null);
          return;
        }
        var kids = arr(n.children);
        for (var j = 0; j < kids.length; j++) {
          if (treeNodeId(kids[j]) === nid) {
            openNode(kids[j], bank, n);
            return;
          }
        }
      }
      openSession({
        title: title,
        mode: 'chapter',
        bank: bank,
        params: { mode: 'chapter', bank: bank, chapter_id: nid, limit: 50, offset: 0 },
        scopeKey: 'chapter:' + bank + ':' + nid
      });
    }

    if (bank && S.trees[bank]) {
      launchFromTree(S.trees[bank]);
      return;
    }
    if (bank) {
      loadTree(bank).then(launchFromTree).catch(function () { launchFromTree([]); });
      return;
    }
    launchFromTree([]);
  }

  /* richAdvice 与 richDoc 共用 mdBody：学习建议里的表与诊断里的表
     必须是同一份解析器，否则两处会在窄屏上分别胖、瘦一次。 */
  function richAdvice(text, q) {
    return mdBody(text, q, true);
  }

  function buildAIAdviceCard(id, data) {
    var card = el('div', 'qz-card qz-ai-card');
    var head = el('div', 'qz-ai-head');
    head.appendChild(el('h2', 'qz-h2', 'AI 学习诊断建议'));
    if (data && data.adviceDayYmd) {
      head.appendChild(el('span', 'qz-badge', String(data.adviceDayYmd)));
    }

    var acts = el('div', 'qz-ai-acts');
    var tipBtn = el('button', 'qz-tip-link', '赞赏支持');
    tipBtn.type = 'button';
    on(tipBtn, 'click', function () { openAITipDialog(null); });
    acts.appendChild(tipBtn);

    var advice = String((data && data.cachedAdvice) || '').trim();
    var aiEnabled = !data || data.aiEnabled !== false;
    if (advice && aiEnabled) {
      var regen = el('button', 'qz-btn is-sm', '重新生成');
      regen.type = 'button';
      regen.disabled = !!S.detail.aiBusy;
      on(regen, 'click', function () { requestPlanAIAdvice(id, true); });
      acts.appendChild(regen);
    }
    head.appendChild(acts);
    card.appendChild(head);

    var body = el('div', 'qz-ai-body');
    body.id = 'qz-ai-advice-body';
    if (S.detail.aiBusy) {
      loading(body, 'DeepSeek 正在诊断你的学习数据');
    } else if (advice) {
      var prose = el('div', 'qz-ai-prose');
      prose.innerHTML = richAdvice(advice);
      body.appendChild(prose);
      if (data._aiMeta) {
        body.appendChild(el('div', 'qz-ai-meta', data._aiMeta));
      }
    } else if (!aiEnabled) {
      body.appendChild(el('p', 'qz-sub', '当前站点未开启 AI 学习诊断服务。'));
    } else {
      var cta = el('div', 'qz-ai-cta');
      cta.appendChild(el('p', 'qz-sub',
        '结合你的掌握度、近 14 天节奏与薄弱章节生成今日针对性复习建议。仅在你手动点击后才会调用，不会自动扣费。'));
      var askBtn = el('button', 'qz-btn is-primary', '获取 AI 学习诊断建议');
      askBtn.type = 'button';
      on(askBtn, 'click', function () { requestPlanAIAdvice(id, false); });
      cta.appendChild(askBtn);
      body.appendChild(cta);
    }
    card.appendChild(body);
    return card;
  }

  function requestPlanAIAdvice(id, refresh) {
    if (!id || S.detail.aiBusy) { return; }
    guardAITip(function () {
      if (S.tab !== 'plan-detail' || S.detail.planID !== id) { return; }
      S.detail.aiBusy = true;
      paintView();
      apiPost(API + '/plans/' + encodeURIComponent(id) + '/ai-advice', { refresh: !!refresh })
        .then(function (r) {
          S.detail.aiBusy = false;
          if (S.tab !== 'plan-detail' || S.detail.planID !== id) { return; }
          if (!S.detail.data) { S.detail.data = {}; }
          S.detail.data.cachedAdvice = String((r && r.advice) || '');
          if (r && r.dayYmd) { S.detail.data.adviceDayYmd = String(r.dayYmd); }
          var metaParts = [];
          if (r && r.model) { metaParts.push(String(r.model)); }
          if (r && r.cached) { metaParts.push('今日缓存'); }
          else if (r && num(r.elapsedMs, 0) > 0) { metaParts.push((num(r.elapsedMs, 0) / 1000).toFixed(1) + 's'); }
          S.detail.data._aiMeta = metaParts.join(' · ');
          paintView();
        }).catch(function (err) {
          S.detail.aiBusy = false;
          if (S.tab !== 'plan-detail' || S.detail.planID !== id) { return; }
          paintView();
          toast('获取 AI 建议失败：' + ((err && err.message) || '网络异常'), true);
        });
    });
  }

  /* ── 17.6 全站统一首次 AI 打赏提醒弹窗（共享 fns_ai_tip_seen_v1） ── */

  function hasSeenAITip() {
    try { return localStorage.getItem(AI_TIP_KEY) === '1'; } catch (e) { return false; }
  }

  function markAITipSeen() {
    try { localStorage.setItem(AI_TIP_KEY, '1'); } catch (e) {}
  }

  function guardAITip(onProceed) {
    if (hasSeenAITip()) {
      if (typeof onProceed === 'function') { onProceed(); }
      return;
    }
    openAITipDialog(onProceed);
  }

  function openAITipDialog(onProceed) {
    var body = el('div', 'qz-tip-body');
    body.appendChild(el('p', 'qz-tip-msg',
      'AI 功能消耗站主 DeepSeek 钱包，请按需使用不要滥用；欢迎随缘打赏维持免费。'));

    var qrWrap = el('div', 'qz-tip-qr');
    var img = el('img', 'qz-tip-img');
    img.src = '/blog/ai-tip-qr.jpg';
    img.alt = '微信赞赏码';
    on(img, 'error', function () { qrWrap.hidden = true; });
    qrWrap.appendChild(img);
    qrWrap.appendChild(el('span', 'qz-tip-cap', '微信扫码随缘赞赏 · 感谢支持'));
    body.appendChild(qrWrap);

    var foot = footRow();
    var isGuard = typeof onProceed === 'function';
    var d = null;
    if (isGuard) {
      var later = el('button', 'qz-btn', '暂不使用');
      later.type = 'button';
      on(later, 'click', function () { if (d) { d.close(); } });
      foot.appendChild(later);

      var ok = el('button', 'qz-btn is-primary', '知道了，继续使用 AI');
      ok.type = 'button';
      on(ok, 'click', function () {
        markAITipSeen();
        if (d) { d.close(); }
        onProceed();
      });
      foot.appendChild(ok);
    } else {
      var closeBtn = el('button', 'qz-btn is-soft', '关闭');
      closeBtn.type = 'button';
      on(closeBtn, 'click', function () { if (d) { d.close(); } });
      foot.appendChild(closeBtn);
    }

    d = dialog(isGuard ? '关于 AI 功能的温馨提示' : '赞赏支持', body, foot);
  }


  /* ── 17.7 排行榜 ──────────────────────────────────────────────────
     只读服务端聚合出来的名次。两个维度（做题总数 / 正确率）与两个时间范围（全部 / 近 7 天）
     都是查询参数，切换就重拉：浏览器不自己排序，否则两端的口径迟早会分叉。 */

  function rankMe() {
    var d = S.rank.data || {};
    if (d.me && typeof d.me === 'object') { return d.me; }
    var items = arr(d.items);
    for (var i = 0; i < items.length; i++) {
      if (items[i] && items[i].isMe) { return items[i]; }
    }
    return {};
  }

  function rankName(it) {
    return String(pick(it, ['displayName', 'nickname', 'maskedKey'], '匿名读者'));
  }

  /* 有昵称时副行显示脱敏口令：昵称是自选的，口令才是读者能对上号的那个标识。 */
  function rankSub(it) {
    if (!String(pick(it, ['nickname'], '')).trim()) { return ''; }
    return String(pick(it, ['maskedKey'], '')).trim();
  }

  function rankReason(me) {
    var rank = num(pick(me, ['rank'], 0), 0);
    if (rank > 0) { return '第 ' + rank + ' 名'; }
    if (S.rank.sort === 'accuracy' && num(pick(me, ['doneCount', 'done'], 0), 0) < 20) {
      return '满 20 题计入正确率榜';
    }
    return '暂未上榜';
  }

  function rankPlanBadge(it) {
    if (!it || !it.hasActivePlan) {
      return el('span', 'qz-dim', '未设计划');
    }
    var done = num(it.todayPlanDone, 0);
    var target = num(it.todayPlanTarget, 0);
    if (it.todayPlanCompleted) {
      return el('span', 'qz-badge is-ok', '今日已完成 (' + done + '/' + target + ')');
    }
    return el('span', 'qz-badge', '今日 ' + done + '/' + target);
  }

  function rankRow(it) {
    var rank = num(pick(it, ['rank'], 0), 0);
    var row = el('div', 'qz-rank-row' + (it.isMe ? ' is-me' : ''));
    row.appendChild(el('span', 'qz-rank-num' + (rank >= 1 && rank <= 3 ? ' is-top' : ''),
      rank > 0 ? String(rank) : '—'));

    var who = el('div', 'qz-rank-who');
    var line = el('div', 'qz-rank-name');
    line.appendChild(el('span', null, rankName(it)));
    if (it.isMe) { line.appendChild(el('span', 'qz-badge is-ok', '我')); }
    who.appendChild(line);
    var sub = rankSub(it);
    if (sub) { who.appendChild(el('span', 'qz-dim qz-rank-sub', sub)); }
    row.appendChild(who);

    var stats = el('div', 'qz-rank-stat');
    var doneN = num(pick(it, ['doneCount', 'done'], 0), 0);
    stats.appendChild(el('span', null, doneN + ' 题'));
    stats.appendChild(el('span', null,
      '正确率 ' + accFromRatio(pick(it, ['accuracy', 'acc'], undefined), doneN)));
    stats.appendChild(rankPlanBadge(it));
    row.appendChild(stats);
    return row;
  }

  function paintRankList(host) {
    clear(host);
    if (S.rank.loading) { loading(host, '读取排行榜'); return; }
    if (S.rank.error) {
      host.appendChild(emptyBox('排行榜没能加载', S.rank.error));
      var again = el('button', 'qz-btn is-sm is-soft', '重试');
      again.type = 'button';
      on(again, 'click', fetchRank);
      host.appendChild(again);
      return;
    }
    var d = S.rank.data;
    if (!d) { loading(host, '读取排行榜'); return; }
    var items = arr(d.items);
    if (!items.length) {
      host.appendChild(emptyBox('还没有名次', '当前时间范围内还没有作答记录'));
      return;
    }
    var qualified = [], unqualified = [];
    items.forEach(function (it) {
      if (!it) { return; }
      if (it.qualified === false) { unqualified.push(it); } else { qualified.push(it); }
    });
    qualified.forEach(function (it) { host.appendChild(rankRow(it)); });
    /* 正确率榜只收满 20 题的读者；未满的仍然列出来，但用一条分隔线说明它们不计名次。 */
    if (S.rank.sort === 'accuracy' && unqualified.length) {
      host.appendChild(el('div', 'qz-rank-div', '未满 20 题（暂不计入正确率排名）'));
      unqualified.forEach(function (it) { host.appendChild(rankRow(it)); });
    }
  }

  function fetchRank() {
    S.rank.loading = true;
    S.rank.error = '';
    paintView();
    apiGet(API + '/leaderboard?range=' + encodeURIComponent(S.rank.range) +
      '&sort=' + encodeURIComponent(S.rank.sort)).then(function (r) {
      S.rank.loading = false;
      S.rank.data = r || {};
      if (S.tab === 'rank') { paintView(); }
    }).catch(function (err) {
      S.rank.loading = false;
      S.rank.error = (err && err.message) || '网络异常';
      if (S.tab === 'rank') { paintView(); }
    });
  }

  function setRankFilter(key, v) {
    if (S.rank[key] === v) { return; }
    S.rank[key] = v;
    S.rank.data = null;
    S.rank.error = '';
    fetchRank();
  }

  function paintLeaderboard(host) {
    host.appendChild(subTop('排行榜'));

    var me = rankMe();
    var meCard = el('div', 'qz-card qz-rank-me');
    meCard.appendChild(el('span', 'qz-eyebrow', '我的排名'));
    var head = el('div', 'qz-rank-me-top');
    var who = el('div', 'qz-rank-me-who');
    who.appendChild(el('span', 'qz-rank-me-name', rankName(me)));
    var sub = rankSub(me);
    if (sub) { who.appendChild(el('span', 'qz-dim', sub)); }
    head.appendChild(who);
    head.appendChild(el('span', 'qz-rank-me-pos', rankReason(me)));
    meCard.appendChild(head);

    var stats = el('div', 'qz-rank-me-stats');
    var meDone = num(pick(me, ['doneCount', 'done'], 0), 0);
    stats.appendChild(el('span', null, meDone + ' 题'));
    stats.appendChild(el('span', null,
      '正确率 ' + accFromRatio(pick(me, ['accuracy', 'acc'], undefined), meDone)));
    stats.appendChild(rankPlanBadge(me));
    var nick = el('button', 'qz-btn is-sm is-soft', '改昵称');
    nick.type = 'button';
    on(nick, 'click', function () {
      openSettings(function () {
        if (S.tab === 'rank') { S.rank.data = null; paintView(); }
      });
    });
    stats.appendChild(nick);
    meCard.appendChild(stats);
    host.appendChild(meCard);

    var bar = el('div', 'qz-rank-bar');
    bar.appendChild(pillField('排序', [['done', '做题总数'], ['accuracy', '正确率']],
      function () { return S.rank.sort; },
      function (v) { setRankFilter('sort', v); }));
    bar.appendChild(pillField('范围', [['all', '全部'], ['7d', '近 7 天']],
      function () { return S.rank.range; },
      function (v) { setRankFilter('range', v); }));
    host.appendChild(bar);

    var list = el('div', 'qz-card qz-rank-list');
    host.appendChild(list);
    paintRankList(list);

    /* 首屏先画加载态、下一帧再发请求：在 paintView 里面同步再 paintView 一次
       会把正在构建的这棵子树整个换掉。 */
    if (!S.rank.data && !S.rank.loading && !S.rank.error) {
      S.rank.loading = true;
      setTimeout(fetchRank, 0);
    }
  }

  /* ── 18. 个人错因分析抽屉（第二层 AI） ───────────────────────────────
     诊断按「这一次作答」生成（attemptId 是缓存键），因此它只属于本人：抽屉底部是一条
     「仅本人可见」的只读说明，并且彻底关闭了追问。
     入口只有一个——底栏的「AI 错因分析」——所以不存在第二个会把按钮卡在
     「正在诊断…」的地方。桌面从右侧滑出，手机是底部半屏。 */

  var askNode = null;

  function ensureAsk() {
    if (askNode) { return askNode; }
    var drawer = el('div', 'qz-drawer qz-float');
    drawer.id = 'qz-ask';
    drawer.setAttribute('role', 'dialog');
    drawer.setAttribute('aria-label', 'AI 错因分析');

    var h = el('div', 'qz-drawer-h');
    h.appendChild(document.createTextNode('AI 错因分析'));
    var hActs = el('div', 'qz-drawer-h-acts');
    var tipBtn = el('button', 'qz-tip-link', '赞赏支持');
    tipBtn.type = 'button';
    on(tipBtn, 'click', function () { openAITipDialog(null); });
    hActs.appendChild(tipBtn);
    var close = iconBtn('close', '关闭');
    on(close, 'click', function () { closeAsk(); });
    hActs.appendChild(close);
    h.appendChild(hActs);
    drawer.appendChild(h);

    var body = el('div', 'qz-drawer-b');
    body.id = 'qz-ask-body';
    drawer.appendChild(body);

    /* 底部不再只读：可选填卡点，带着自己的卡点重新流式分析；请求期间按钮禁用防连点。 */
    var foot = el('div', 'qz-drawer-f');
    var stuckIn = el('textarea', 'qz-ask-stuck');
    stuckIn.id = 'qz-ask-stuck';
    stuckIn.maxLength = 300;
    stuckIn.placeholder = '可选：说说你卡在哪、为什么选了另一个选项…';
    foot.appendChild(stuckIn);
    var reBtn = el('button', 'qz-btn is-sm is-primary qz-ask-reanalyze', '带着卡点重新分析');
    reBtn.type = 'button';
    reBtn.id = 'qz-ask-reanalyze';
    on(reBtn, 'click', function () {
      var q = S.ask.q || null;
      if (!q || !q.qid || S.ask.busy) { return; }
      var stuck = String(stuckIn.value || '').trim().slice(0, 300);
      loadDiagnosis(q, { stuckPoint: stuck });
    });
    foot.appendChild(reBtn);
    foot.appendChild(el('span', 'qz-ask-foot-note',
      '个人错因分析 · 仅本人可见，基于本次作答轨迹生成'));
    drawer.appendChild(foot);

    document.body.appendChild(drawer);
    askNode = drawer;
    return drawer;
  }

  function setAskBusy(busy) {
    S.ask.busy = !!busy;
    var re = qs('#qz-ask-reanalyze', askNode || document);
    if (re) { re.disabled = !!busy; }
  }

  function closeAskNow() {
    S.ask.open = false;
    setAskBusy(false);
    S.ask.qid = '';
    S.ask.q = null;
    var node = askNode;
    askNode = null;
    if (node && node.parentNode) { node.parentNode.removeChild(node); }
  }

  function closeAsk() {
    if (!askNode) { return; }
    var node = askNode;
    askNode = null;
    node.classList.remove('is-open');
    S.ask.open = false;
    setAskBusy(false);
    /* 抽屉实例被清理，下次打开任何一题都要重新拉取：留着 qid 会让同一个按钮
       第二次打开时对着一个空抽屉直接 return。 */
    S.ask.qid = '';
    S.ask.q = null;
    setTimeout(function () {
      if (node.parentNode) { node.parentNode.removeChild(node); }
    }, 340);
  }

  /* markDiagCached 只改状态，不碰按钮：底栏会由 paintBar() 重建，
     就地改一个马上被换掉的节点没有意义。 */
  function markDiagCached(q) {
    if (q) { q._diagCached = true; }
  }

  /* diagMetaRow 是抽屉顶部那一行事实：它只讲「这份诊断怎么来的」，
     不讲结论。没有「已通过答案一致性自验证」——诊断不是答案。 */
  function diagMetaRow(d, target) {
    var row = target || el('div', 'qz-ask-meta');
    clear(row);
    row.appendChild(el('span', 'qz-badge', '仅本人可见'));
    row.appendChild(el('span', 'qz-badge', d && d.cached ? '本次作答已分析过' : '基于本次作答轨迹'));
    if (d && d.model) { row.appendChild(el('span', 'qz-dim', String(d.model))); }
    return row;
  }

  /* paintDiagnosisDrawer 直接渲染一份已有诊断：命中缓存时零请求、零等待，
     也就没有任何「生成中」的中间态可以残留。 */
  function paintDiagnosisDrawer(q) {
    var body = qs('#qz-ask-body');
    if (!body) { return; }
    clear(body);
    body.appendChild(diagMetaRow(q._diag || {}));
    var box = el('div', 'qz-ask-a qz-ask-fade');
    body.appendChild(box);
    paintDiagnosis(q, box);
    body.scrollTop = 0;
  }

  function diagFail(q, err) {
    var body = qs('#qz-ask-body');
    if (!body) { return; }
    clear(body);
    body.appendChild(el('p', 'qz-dim',
      '错因分析没能生成：' + ((err && err.message) || '网络异常')));
    var retry = el('button', 'qz-btn is-sm is-soft', '重试');
    retry.type = 'button';
    on(retry, 'click', function () { loadDiagnosis(q); });
    body.appendChild(retry);
  }

  /* explainCommitBoundary 找「可以安全提交」的最后一个换行。
     表格行不能当边界：表头与分隔行、分隔行与数据行之间的换行都在同一张表里，
     切在那里会让上半张表先以纯文本上屏、下半张再以表格出现。
     因此只看双换行，单换行只在前瞻不是列表/标题/引用/表格行时才认。 */
  function explainCommitBoundary(text) {
    var t = String(text == null ? '' : text);
    var idx = t.lastIndexOf('\n\n');
    if (idx >= 0) { return idx + 2; }
    var m = /\n(?!\s*[-*]\s|\s*#{1,4}\s|\s*>|\s*\|)/.exec(t);
    if (m) { return m.index + 1; }
    return -1;
  }

  /* explainTailDisplay 画「还没提交的那一截」。它面前有两个坑：
     1) 一截表格行里的竖线直接铺在正文里，读者看到的是栅栏而不是内容；
     2) 一张长表在流式过程中会一直停在尾部，每帧重排整张表会抖。
     因此：竖线一律换成中点，超过 15 行的尾部只留一句「表格整理中...」。 */
  var EXPLAIN_TAIL_TABLE_MAX = 15;

  function explainTailDisplay(s) {
    var t = String(s || '');
    var lines = t.split('\n');
    var tableLines = 0;
    for (var i = 0; i < lines.length; i++) {
      if (lines[i].indexOf('|') >= 0) { tableLines++; }
    }
    if (tableLines > EXPLAIN_TAIL_TABLE_MAX) { return '表格整理中...'; }
    t = t.replace(/^[ \t]*#{1,4}[ \t]+/gm, '')
      .replace(/^[ \t]*[-*][ \t]+/gm, '')
      .replace(/^[ \t]*>[ \t]?/gm, '');
    /* 分隔行（|---|:--:|---|）本身没有内容，流到哪一帧都不该挡在正文里。 */
    t = t.replace(/^[ \t]*\|?[ \t]*:?-{2,}:?[ \t]*(?:\|[ \t]*:?-{2,}:?[ \t]*)*\|?[ \t]*$/gm, '');
    t = t.replace(/\|/g, ' · ');
    return t.replace(/(^|\n)[ \t]*(?:#{1,4}|[-*>])$/, '$1');
  }

  /* feedExplainAnswer 把新到的正文拆成「已提交块」与「游标尾部」。
     force 为真时（SSE done）把尾部也提交：done 之后不会再有下一个 chunk，
     留着一个未闭合的表格在尾部，读者看到的是一行栅栏而不是最后一行数据。 */
  function feedExplainAnswer(ans, st, raw, force) {
    var cut = force ? String(raw || '').length : explainCommitBoundary(raw);
    if (cut > st.committed) {
      var seg = raw.slice(st.committed, cut);
      if (seg.replace(/\s/g, '')) {
        var blk = el('span', 'qz-ask-blk');
        /* 这一截已经过 resolveOptTokens（调用方在喂进来之前就换过字母），
           这里不再传 q：占位符在切块之前就已经是当前屏幕的字母了。 */
        blk.innerHTML = richDoc(seg);
        if (st.tail) { ans.insertBefore(blk, st.tail); } else { ans.appendChild(blk); }
      }
      st.committed = cut;
    }
    var tail = raw.slice(st.committed);
    if (tail) {
      if (!st.tail) {
        st.tail = el('span', 'qz-ask-blk-live');
        ans.appendChild(st.tail);
      }
      st.tail.textContent = explainTailDisplay(tail);
    } else if (st.tail) {
      if (st.tail.parentNode) { st.tail.parentNode.removeChild(st.tail); }
      st.tail = null;
    }
  }

  /* normalizeDiag 把 SSE 的 done 事件、JSON 兜底响应与缓存对象收敛成同一种形状。
     done 事件可能把诊断放在 diag / response / data 里，三者都认。 */
  function normalizeDiag(src, raw) {
    var o = (src && typeof src === 'object') ? src : {};
    var d = (o.diag && typeof o.diag === 'object') ? o.diag
      : ((o.response && typeof o.response === 'object') ? o.response
        : ((o.data && typeof o.data === 'object') ? o.data : o));
    return {
      content: String(pick(d, ['content'], raw || '') || ''),
      features: arr(pick(d, ['features'], [])),
      isTwoChoiceMiss: !!pick(d, ['isTwoChoiceMiss'], false),
      confusedChoice: String(pick(d, ['confusedChoice'], '') || ''),
      correctChoice: String(pick(d, ['correctChoice'], '') || ''),
      model: String(pick(d, ['model'], '') || ''),
      cached: !!pick(d, ['cached'], false),
      attemptId: String(pick(d, ['attemptId'], '') || '')
    };
  }

  /* loadDiagnosis 是唯一发请求的地方：POST /questions/ai-diagnosis?stream=1，
     走 SSE 思维链，并兼容 application/json 兜底。请求发出后按钮就交给
     paintBar() 重建，因此没有任何一个节点会停在「正在诊断…」。 */
  function loadDiagnosis(q, opts) {
    if (window.__qzGuestBlocked && window.__qzGuestBlocked('ai-diagnosis')) { return; }
    if (!q || !q.qid) { return; }
    var body = qs('#qz-ask-body');
    if (!body) { return; }
    var stuckPoint = String((opts && opts.stuckPoint) || '').trim().slice(0, 300);
    var hasStuck = !!stuckPoint;
    clear(body);
    setAskBusy(true);
    q._diagBusy = true;

    var qid = q.qid;

    var trace = el('div', 'qz-ask-trace');
    var sumBtn = el('button', 'qz-ask-trace-sum');
    sumBtn.type = 'button';
    sumBtn.setAttribute('aria-expanded', 'false');
    var sumIco = el('span', 'qz-ask-trace-ico');
    sumIco.innerHTML = svg('think');
    var sumTxt = el('span', 'qz-ask-trace-t', '提取本次作答轨迹…');
    var sumTog = el('span', 'qz-ask-trace-x', '明细');
    sumBtn.appendChild(sumIco);
    sumBtn.appendChild(sumTxt);
    sumBtn.appendChild(sumTog);
    trace.appendChild(sumBtn);

    var fold = el('div', 'qz-ask-fold');
    var foldInner = el('div');
    var stepsBox = el('div', 'qz-ask-steps');
    var thinkBox = el('div', 'qz-ask-think');
    thinkBox.hidden = true;
    foldInner.appendChild(stepsBox);
    foldInner.appendChild(thinkBox);
    fold.appendChild(foldInner);
    trace.appendChild(fold);
    body.appendChild(trace);

    on(sumBtn, 'click', function () {
      var isOpen = trace.classList.toggle('is-open');
      sumBtn.setAttribute('aria-expanded', isOpen ? 'true' : 'false');
      sumTog.textContent = isOpen ? '收起' : '明细';
    });

    var metaBox = el('div', 'qz-ask-meta');
    metaBox.hidden = true;
    body.appendChild(metaBox);

    var ansBox = el('div', 'qz-ask-a');
    body.appendChild(ansBox);

    var lastStepText = '';
    function pushStep(iconName, text) {
      var key = String(text || '').trim();
      if (!key || key === lastStepText) { return; }
      var prev = qs('.qz-ask-step.is-live', stepsBox);
      if (prev) { prev.classList.remove('is-live'); prev.classList.add('is-done'); }
      var row = el('div', 'qz-ask-step is-live');
      var ico = el('span', 'qz-ask-step-ico');
      ico.innerHTML = svg(iconName || 'think');
      row.appendChild(ico);
      row.appendChild(el('span', 'qz-ask-step-t', key));
      stepsBox.appendChild(row);
      lastStepText = key;
    }
    function finishSteps() {
      qsa('.qz-ask-step.is-live', stepsBox).forEach(function (n) {
        n.classList.remove('is-live');
        n.classList.add('is-done');
      });
      trace.classList.add('is-done');
    }
    pushStep('think', '提取本次作答轨迹…');

    /* finish 是两条路径（SSE 与 JSON 兜底）的唯一收口：收起过程动画、
       写入 q._diag、就地重画底栏。因此无论哪条路径回来，读者看到的都是同一张卡。 */
    function finish(d) {
      setAskBusy(false);
      q._diagBusy = false;
      if (S.ask.qid !== qid) { return; }
      if (!hasStuck) {
        q._diag = d || {};
        markDiagCached(q);
      }
      sumTxt.textContent = '错因分析完成';
      pushStep('check', '错因分析完成');
      finishSteps();
      /* 收起过程动画：结论才是读者要读的那一段。 */
      trace.classList.remove('is-open');
      sumBtn.setAttribute('aria-expanded', 'false');
      sumTog.textContent = '明细';
      if (hasStuck) {
        diagMetaRow(d || {}, metaBox);
        metaBox.appendChild(el('span', 'qz-badge is-warn', '已结合卡点重分析'));
        paintDiagnosis(q, ansBox, d || {});
      } else {
        diagMetaRow(q._diag, metaBox);
        paintDiagnosis(q, ansBox);
      }
      metaBox.hidden = false;
      ansBox.className = 'qz-ask-a qz-ask-fade';
      if (!hasStuck && S.wb && S.wb.list[S.wb.idx] === q) { paintBar(); }
    }
    function fail(err) {
      setAskBusy(false);
      q._diagBusy = false;
      if (S.ask.qid !== qid) { return; }
      diagFail(q, err);
    }

    var payload = {
      qid: qid,
      attemptId: String(q._attemptId || ''),
      /* optionOrder 是这道题此刻的显示顺序：后端据此把正文里的 {{OPT:X}}
         占位符与历史裸字母都折算到同一套字母上，跨天复习重新洗牌也不会错位。 */
      optionOrder: optionRows(q).map(function (r) { return r.origKey; })
    };
    if (stuckPoint) { payload.stuckPoint = stuckPoint; }
    fetch(API + '/questions/ai-diagnosis?stream=1', {
      method: 'POST',
      credentials: 'same-origin',
      headers: {
        'Content-Type': 'application/json',
        'Accept': 'text/event-stream'
      },
      body: JSON.stringify(payload)
    }).then(function (res) {
      if (S.ask.qid !== qid) { return null; }
      var ct = (res.headers && res.headers.get && res.headers.get('content-type')) || '';
      if (!res.ok) {
        if (ct.indexOf('application/json') >= 0 && res.json) {
          return res.json().then(function (d) {
            throw new Error((d && (d.error || d.message)) || ('HTTP ' + res.status));
          });
        }
        throw new Error('HTTP ' + res.status);
      }
      if (ct.indexOf('text/event-stream') >= 0) {
        var raw = '';
        var thoughtChars = 0;
        var stream = { committed: 0, tail: null };
        var gotDone = false;

        function handleEvent(ev) {
          if (!ev || S.ask.qid !== qid) { return; }
          var t = ev.type || ev.event || '';
          if (t === 'stage') {
            var stxt = String(ev.stage || ev.text || ev.label || '').trim();
            if (stxt) {
              var ico = /验证/.test(stxt) ? 'shield' : (/写|生成/.test(stxt) ? 'pencil' : 'think');
              sumTxt.textContent = stxt;
              pushStep(ico, stxt);
            }
            return;
          }
          if (t === 'thinking') {
            var dt = String(ev.text || ev.delta || '');
            if (dt) {
              thinkBox.hidden = false;
              thinkBox.textContent += dt;
              thinkBox.scrollTop = thinkBox.scrollHeight;
              thoughtChars += dt.length;
            }
            var shownChars = num(ev.thoughtChars, 0) || thoughtChars;
            sumTxt.textContent = '正在推理 · ' + shownChars + ' 字';
            pushStep('think', '正在推理');
            return;
          }
          if (t === 'verify' || t === 'verifying') {
            var vtxt = String(ev.text || ev.stage || '正在核对作答轨迹…');
            sumTxt.textContent = vtxt;
            pushStep('shield', vtxt);
            return;
          }
          if (t === 'delta' || t === 'answer' || t === 'content') {
            var chunk = String(ev.text || ev.delta || '');
            if (chunk) {
              raw += chunk;
              /* 全量 raw 经 resolveOptTokens 后再排版：占位符跨 chunk 时半截 {{OPT:
                 被摘掉，下一个 chunk 补齐后才画出来。 */
              feedExplainAnswer(ansBox, stream, resolveOptTokens(raw, q));
            }
            return;
          }
          if (t === 'error') {
            throw new Error(ev.error || ev.message || '生成失败');
          }
          if (t === 'done') {
            gotDone = true;
            /* done 之后不会再有 chunk：把尾部一并提交，再整体重画。 */
            feedExplainAnswer(ansBox, stream, resolveOptTokens(raw, q), true);
            finish(normalizeDiag(ev, raw));
          }
        }

        function processFrames(buf, flushAll) {
          var normalized = String(buf || '').replace(/\r\n/g, '\n');
          var parts = normalized.split('\n\n');
          var rest = flushAll ? '' : parts.pop();
          for (var i = 0; i < parts.length; i++) {
            var lines = parts[i].split('\n');
            var dataLines = [];
            for (var j = 0; j < lines.length; j++) {
              var ln = lines[j].trim();
              if (ln.indexOf('data:') === 0) {
                dataLines.push(ln.slice(5).trim());
              }
            }
            if (!dataLines.length) { continue; }
            var payloadStr = dataLines.join('\n');
            if (payloadStr === '[DONE]') { continue; }
            var ev = null;
            try { ev = JSON.parse(payloadStr); } catch (e) { ev = null; }
            if (ev) { handleEvent(ev); }
          }
          return rest;
        }

        function finalizeStream() {
          setAskBusy(false);
          if (S.ask.qid !== qid) { return; }
          if (!gotDone) {
            if (raw) {
              handleEvent({ type: 'done', content: raw, verified: false, cached: false });
            } else {
              throw new Error('流式响应提前结束');
            }
          }
        }

        if (res.body && typeof res.body.getReader === 'function') {
          var reader = res.body.getReader();
          var dec = (typeof TextDecoder !== 'undefined') ? new TextDecoder('utf-8') : null;
          var buf = '';
          return (function pump() {
            return reader.read().then(function (r) {
              if (S.ask.qid !== qid) { return; }
              if (r && !r.done && r.value !== undefined) {
                var chunkStr = typeof r.value === 'string'
                  ? r.value
                  : (dec ? dec.decode(r.value, { stream: true }) : String(r.value));
                buf += chunkStr;
                buf = processFrames(buf, false);
                return pump();
              }
              if (dec) { buf += dec.decode(); }
              processFrames(buf, true);
              finalizeStream();
            });
          })();
        }
        if (typeof res.text === 'function') {
          return res.text().then(function (txt) {
            if (S.ask.qid !== qid) { return; }
            processFrames(txt, true);
            finalizeStream();
          });
        }
      }
      return res.json().then(function (r) { finish(normalizeDiag(r)); });
    }).catch(fail);
  }

  function showDiagnosis(q) {
    ensureAsk();
    raf2(function () { if (askNode) { askNode.classList.add('is-open'); } });
    S.ask.open = true;
    if (S.ask.qid !== q.qid) {
      var stuckIn = qs('#qz-ask-stuck', askNode || document);
      if (stuckIn) { stuckIn.value = ''; }
    }
    S.ask.q = q;
    if (q._diag) {
      /* 命中缓存：零请求、零等待，直接渲染完整诊断。 */
      S.ask.qid = q.qid;
      setAskBusy(false);
      paintDiagnosisDrawer(q);
      return;
    }
    if (S.ask.qid === q.qid && S.ask.busy) { return; }
    S.ask.qid = q.qid;
    loadDiagnosis(q);
  }

  /* openDiagnosis 是底栏唯一的入口。已有诊断不花额度，因此不再弹首次赞赏提示；
     首次生成才需要——这就是 guardAITip 仍然挂在这一层的原因。 */
  function openDiagnosis(q) {
    if (!q || !q.qid) { return; }
    if (q._diag) { showDiagnosis(q); return; }
    guardAITip(function () { showDiagnosis(q); });
  }

  /* ── 19. 键盘与手势 ────────────────────────────────────────────── */

  function clickLetter(letter) {
    var wb = S.wb;
    var q = wb && wb.list ? wb.list[wb.idx] : null;
    var btn = qs('.qz-opt[data-letter="' + letter + '"]', cardScope(q));
    if (btn && !btn.disabled) { btn.click(); }
  }

  function bindKeys() {
    document.addEventListener('keydown', function (e) {
      if (e.metaKey || e.ctrlKey || e.altKey) { return; }
      if (e.key === 'Escape') {
        if (stickyNode) { closeSticky(); return; }
        if (menuNode) { closeMenuNow(); return; }
        if (askNode) { closeAsk(); return; }
        if (sheetNode) { toggleSheet(); return; }
        if (S.wb) { exitSession(true); return; }
      }
      if (!S.wb || !S.wb.list.length) { return; }
      /* 聚焦在输入框里时全部放行：读者在写笔记，按 s 应该打出 s，而不是收藏。 */
      if (isTyping(e.target)) { return; }
      var wb = S.wb;
      var q = wb.list[wb.idx];
      if (!q) { return; }
      var k = e.key;

      if (/^[1-5]$/.test(k)) {
        e.preventDefault();
        clickLetter('ABCDE'.charAt(Number(k) - 1));
        return;
      }
      if (/^[a-eA-E]$/.test(k)) {
        e.preventDefault();
        clickLetter(k.toUpperCase());
        return;
      }
      if (k === 'Enter') {
        e.preventDefault();
        if (isMulti(q) && !q.answered) {
          var cf = qs('#qz-confirm');
          if (cf && !cf.disabled) { cf.click(); }
          return;
        }
        if (isSubjective(q) && !q.answered && !q.revealed) { revealSubjective(q); return; }
        go(wb.idx + 1);
        return;
      }
      if (k === 'ArrowLeft') { e.preventDefault(); go(wb.idx - 1); return; }
      if (k === 'ArrowRight') { e.preventDefault(); go(wb.idx + 1); return; }
      if (k === ' ' || k === 'Spacebar') { e.preventDefault(); toggleExplain(); return; }
      if (k === 's' || k === 'S') { e.preventDefault(); toggleFav(q, qs('#qz-fav-btn')); return; }
      if (k === 'g' || k === 'G') { e.preventDefault(); toggleSheet(); return; }
    });
  }

  function bindSwipe() {
    var x0 = 0, y0 = 0, tracking = false;
    on(document, 'touchstart', function (e) {
      if (S.wb && e && e.touches && e.touches.length === 1) {
        S.wb._swipeBlockClickUntil = 0;
      }
      tracking = false;
      if (!S.wb || !S.wb.list.length) { return; }
      if (!e.touches || e.touches.length !== 1) { return; }
      var t = e.target;
      if (isTyping(t) || stickyNode) { return; }
      if (t && t.closest && t.closest('.qz-ann-bubble,.qz-sticky')) {
        tracking = false;
        return;
      }
      if (t && t.closest && t.closest('.qz-sheetp,.qz-drawer,.qz-veil,.qz-scroll-x,.qz-tabs,.qz-imm-bar')) {
        tracking = false;
        return;
      }
      x0 = e.touches[0].clientX;
      y0 = e.touches[0].clientY;
      tracking = true;
    }, { passive: true });

    on(document, 'touchcancel', function () {
      tracking = false;
    }, { passive: true });

    on(document, 'touchend', function (e) {
      if (!tracking) { return; }
      tracking = false;
      if (stickyNode) { return; }
      try {
        var sel = typeof window.getSelection === 'function' ? window.getSelection() : null;
        if (sel && !sel.isCollapsed) { return; }
      } catch (eSel) {}
      var t = e.changedTouches && e.changedTouches[0];
      if (!t) { return; }
      var dx = t.clientX - x0;
      var dy = t.clientY - y0;
      /* 阈值 60px 且水平位移必须大于垂直的两倍：竖着滑页面时不能顺手翻题。 */
      if (Math.abs(dx) < 60) { return; }
      if (Math.abs(dx) <= Math.abs(dy) * 2) { return; }
      if (!S.wb) { return; }
      S.wb._swipeBlockClickUntil = Date.now() + 320;
      if (dx < 0) { go(S.wb.idx + 1); } else { go(S.wb.idx - 1); }
    }, { passive: true });

    on(document, 'click', function (e) {
      var wb = S.wb;
      if (!wb || !wb._swipeBlockClickUntil) { return; }
      if (e && e.isTrusted !== false && Date.now() < wb._swipeBlockClickUntil) {
        if (e.preventDefault) { e.preventDefault(); }
        if (e.stopPropagation) { e.stopPropagation(); }
      }
    }, true);
  }

  /* bindVisibility 让作答计时在切后台时停表（M10 的耗时清洗要求净作答时长）。
     hidden 时把当前这一段结算进 _activeMs 并清掉起点，visible 时重新起表。
     服务端不信任任何客户端时间戳，这里做的只是「把读者不在屏幕前的时间扣掉」。

     失焦（window.blur）与切后台是同一件事的两种表现：读者去回一条消息，窗口还在但
     已经不在前台。两者走同一个结算函数，因此不存在「切标签页停表、切窗口不停表」的漏洞。 */
  var winFocused = true;

  function isFocusActive() {
    if (!winFocused) { return false; }
    if (document.visibilityState === 'hidden') { return false; }
    return typeof document.hasFocus !== 'function' || document.hasFocus();
  }

  function settleActive(q) {
    if (!q) { return; }
    if (q._activeSince) {
      q._activeMs = num(q._activeMs, 0) + Math.max(0, Date.now() - num(q._activeSince, 0));
      q._activeSince = 0;
    }
  }

  function bindVisibility() {
    function current() {
      var wb = S.wb;
      if (!wb || !wb.list.length) { return null; }
      var q = wb.list[wb.idx];
      return (q && !q.answered) ? q : null;
    }
    on(document, 'visibilitychange', function () {
      var q = current();
      if (!q) { return; }
      if (document.visibilityState === 'hidden') { settleActive(q); }
      else if (!q._activeSince) { q._activeSince = Date.now(); }
    });
    on(window, 'blur', function () {
      winFocused = false;
      settleActive(current());
    });
    on(window, 'focus', function () {
      winFocused = true;
      var q = current();
      if (q && !q._activeSince && isFocusActive()) { q._activeSince = Date.now(); }
    });
  }

  /* ── 20. 启动 ──────────────────────────────────────────────────── */

  /* 浏览器/手机后退键：popstate 时优先收掉沉浸态，其次从计划详情退回计划页。
     主动退出时先计数 skipPop 再 back()，迟到的 popstate 不会把下一层视图也退掉。 */
  if (window.addEventListener) {
    window.addEventListener('popstate', function () {
      if (skipPop > 0) { skipPop--; return; }
      if (S.wb) { exitSession(false); return; }
      if (S.tab === 'plan-detail') { leavePlanDetail(false); }
    });
  }

  /* 先 boot 再绑手势：buildShell 在 boot 的同步段里建出 viewHost，
     顺序反过来时 on(null, …) 会静默什么都不绑，滑动切题从此不生效。 */
  boot();
  bindKeys();
  bindSwipe();
  bindVisibility();
  bindStickyEvents();
})();
`

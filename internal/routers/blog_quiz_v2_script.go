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
// blogQuizV2AssetVer 是脚本 URL 上的版本令牌。手工递增而不是用进程启动时刻：
// 这份脚本编译在二进制里，但它那一年的 immutable 缓存只在字节真的变化时才值得打破，
// 一个每次重启都变的令牌会让读者在「根本没碰它」的部署后重新下载一遍。
const blogQuizV2AssetVer = "q12"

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
  function arr(v) { return Object.prototype.toString.call(v) === '[object Array]' ? v : []; }
  function num(v, d) { var n = Number(v); return isFinite(n) ? n : (d || 0); }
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
  function accPct(v) {
    var r = num(v, 0);
    if (r <= 0) { return 0; }
    if (r <= 1) { return Math.round(r * 100); }
    return Math.min(100, Math.round(r));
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
     这是本仓库里真实发生过的缺陷，读者看到的是一段被截断的题干。 */
  function rich(s) {
    var h = esc(s);
    h = h.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
    h = h.replace(/（([A-E]+)对([^）]*)）/g, '<mark class="qz-ok">（$1对$2）</mark>');
    h = h.replace(/（([A-E]+)错([^）]*)）/g, '<mark class="qz-bad">（$1错$2）</mark>');
    h = h.replace(/\r\n|\r|\n/g, '<br>');
    return h;
  }
  /* richDoc 在 rich 的安全转义之上补三种块级标记：### 标题、> 引用与 - 列表项。
     先按行切分、再逐行交给 rich()，因此行内的加粗与对错高亮照旧，而任何原始 HTML
     都会先被 esc() 转义——AI 返回的文本同样不能直接写进 innerHTML。 */
  function richDoc(s) {
    var lines = String(s == null ? '' : s).replace(/\r\n|\r/g, '\n').split('\n');
    var out = '';
    var quote = [];
    function flushQuote() {
      if (!quote.length) { return; }
      out += '<blockquote class="qz-ask-quote">' + quote.join('<br>') + '</blockquote>';
      quote = [];
    }
    for (var i = 0; i < lines.length; i++) {
      var ln = lines[i];
      if (/^>/.test(ln)) { quote.push(rich(ln.replace(/^>\s?/, ''))); continue; }
      flushQuote();
      if (/^#{1,4}\s+/.test(ln)) {
        out += '<h3 class="qz-ask-h3">' + rich(ln.replace(/^#{1,4}\s+/, '')) + '</h3>';
      } else if (/^\s*[-*]\s+/.test(ln)) {
        out += '<div class="qz-ask-li">' + rich(ln.replace(/^\s*[-*]\s+/, '')) + '</div>';
      } else {
        out += rich(ln) + '<br>';
      }
    }
    flushQuote();
    return out;
  }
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
    pencil: '<path d="M12 20h9M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4L16.5 3.5z"/>'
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
      autoNext: false, shuffleOptions: false, fontSize: 'md',
      reciteDefault: false, activePlanID: '', themeHint: 'system', nickname: '',
      refreshHour: 2, masterStreakAfterWrong: 4,
      /* 记忆相关的四个偏好。布尔值用「不等于 false」读，因此一个缺字段的旧偏好块
         仍然读作开启——默认值才是多数读者想要的行为，省略该键不该静默关掉它。 */
      rTarget: 0.90, fuzzEnabled: true, shuffleFlashback: true, timezone: 'Asia/Shanghai'
    },
    recite: false,
    bank: 'kaoyan',
    trees: {},
    open: {},
    filter: '',
    wb: null,
    summary: null,
    detail: {
      planID: '', plan: null, data: null, loading: false, error: '', aiBusy: false, pushed: false
    },
    search: {
      q: '', bank: '', typeStr: '', difficulty: '', status: '', dup: false,
      items: [], total: 0, offset: 0, loading: false, ran: false
    },
    board: {
      tab: 'wrong', items: [], total: 0, offset: 0, loading: false,
      bank: '', typeStr: '', status: ''
    },
    ask: { open: false, busy: false, qid: '' },
    rank: { range: 'all', sort: 'done', data: null, loading: false, error: '' }
  };

  /* 门户底部的 6 项次级纯文字导航条。 */
  var TABS = [
    { id: 'chapter', label: '章节刷题' },
    { id: 'exam', label: '模拟考场' },
    { id: 'search', label: '专项搜题' },
    { id: 'wrong', label: '错题本', count: 'wrongBookCount' },
    { id: 'fav', label: '收藏夹', count: 'favoriteCount' },
    { id: 'rank', label: '排行榜' }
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

  /* ── 2. 接口 ──────────────────────────────────────────────────────── */
  /* 一个薄封装，只做三件事：带 cookie、按 content-type 解 JSON、把非 2xx 变成异常。
     服务端的错误体是 {error}，这里把它原样带进 Error，调用方才能显示人话。 */
  function req(method, path, body) {
    var opt = { method: method, credentials: 'same-origin', headers: {} };
    if (body !== undefined && body !== null) {
      opt.headers['Content-Type'] = 'application/json';
      opt.body = JSON.stringify(body);
    }
    return fetch(path, opt).then(function (res) {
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
    });
  }
  function apiGet(path) { return req('GET', path); }
  function apiPost(path, body) { return req('POST', path, body || {}); }
  function apiDel(path) { return req('DELETE', path); }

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

  function mergePrefs(p) {
    S.prefs.autoNext = !!pick(p, ['autoNext'], false);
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
  }

  function savePrefs() {
    return apiPost(API + '/prefs', {
      autoNext: !!S.prefs.autoNext,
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
      timezone: String(S.prefs.timezone || 'Asia/Shanghai')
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
  function ctaButton(cls, label, n, hint, fn) {
    var b = el('button', 'qz-cta-b ' + cls);
    b.type = 'button';
    b.appendChild(el('span', 'qz-cta-h', hint));
    b.appendChild(el('span', 'qz-cta-n', String(n)));
    b.appendChild(el('span', 'qz-cta-l', label));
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

    var newN = num(pick(plan, ['todayRemNew'], 0), 0);
    var revN = num(pick(plan, ['todayRemReview'], 0), 0);
    var doneN = num(pick(plan, ['todayNewDone'], 0), 0) + num(pick(plan, ['todayReviewDone'], 0), 0);
    var total = num(pick(plan, ['totalInScope'], 0), 0);
    var learned = num(pick(plan, ['learnedCount'], 0), 0);

    var prog = el('div', 'qz-prog');
    var fill = el('i');
    fill.style.width = pct(learned, total) + '%';
    prog.appendChild(fill);
    box.appendChild(prog);

    var figs = el('div', 'qz-figures');
    figs.appendChild(figure(String(doneN), '今日已做', ''));
    figs.appendChild(figure(String(newN), '待新学', newN ? 'is-ok' : ''));
    figs.appendChild(figure(String(revN), '待复习', revN ? 'is-warn' : ''));
    box.appendChild(figs);

    var cta = el('div', 'qz-cta');
    cta.appendChild(ctaButton('is-new', '开始新学', newN, '今日新学配额',
      function () { startQueue(plan, 'new'); }));
    cta.appendChild(ctaButton('is-review', '到期复习', revN, '今天到期的卡片',
      function () { startQueue(plan, 'review'); }));
    box.appendChild(cta);

    /* 溢出顺延：今日到期的卡片多于每日配额时，把积压如实说出来，并给一个出口。
       把积压藏在配额后面，读者看到的是「今天只有 20 张」，第二天却发现多了 40 张。 */
    var overflow = num(pick(plan, ['overflowDueCount'], 0), 0);
    if (overflow > 0) {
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

    if (!newN && !revN) {
      var done = el('div', 'qz-done');
      done.appendChild(el('b', null, '今日已完成'));
      done.appendChild(el('span', null,
        '新学与到期复习都清空了。明天再来，或者去错题本把错的再过一遍。'));
      var go = el('button', 'qz-btn is-soft', '去错题本');
      go.type = 'button';
      on(go, 'click', function () { goTab('wrong'); });
      done.appendChild(go);
      box.appendChild(done);
    }
    return box;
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
      '作答 ' + done + ' 题 · 答对 ' + ok + ' 题 · 正确率 ' + pct(ok, done) + '%'));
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

  /* ── 6.1 取今日队列 ──────────────────────────────────────────────── */

  function startQueue(plan, kind) {
    var id = planID(plan);
    if (!id) { return; }
    var newKind = kind === 'review' ? 'review' : 'new';
    toast(newKind === 'new' ? '正在取新学队列…' : '正在取到期复习…');
    apiGet(API + '/plans/' + encodeURIComponent(id) + '/queue?kind=' + newKind).then(function (r) {
      var list = arr(r && r.questions);
      if (!list.length) {
        toast(newKind === 'new' ? '今天的新学配额已经学完了' : '今天没有到期复习的卡片');
        return;
      }
      var p = (r && r.plan) || plan;
      openSession({
        title: planName(p),
        mode: 'plan',
        planID: id,
        kind: newKind,
        scopeKey: 'plan:' + id + ':' + newKind,
        list: list,
        reviewCount: num(r && r.reviewCount, 0),
        newCount: num(r && r.newCount, 0)
      });
    }).catch(function (err) {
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

  function dialog(title, body, foot) {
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
      document.removeEventListener('keydown', onKey, true);
      setTimeout(function () {
        if (veil.parentNode) { veil.parentNode.removeChild(veil); }
      }, 240);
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

    body.appendChild(toggleRow('自动跳题', '答对后 0.6 秒进入下一题',
      function () { return S.prefs.autoNext; },
      function (v) { S.prefs.autoNext = v; }));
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

    var hint = el('p', 'qz-sub');
    hint.textContent = '快捷键：1–5 / A–E 选项，Enter 确认或下一题，左右方向键切题，' +
      '空格 展开解析，S 收藏，G 答题卡，Esc 退出。';
    body.appendChild(hint);

    /* 这句话是给「把手机时间调快就能跳过复习」这个念头的一句实话：耗时由服务端记录，
       客户端时钟只影响它自己。 */
    var clockHint = el('p', 'qz-sub');
    clockHint.textContent = '作答时间由服务器记录，修改手机时间无效。';
    body.appendChild(clockHint);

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
        runEstimate();
      });
      modeWrap.appendChild(b);
    });
    modeField.appendChild(modeWrap);
    body.appendChild(modeField);

    var typeField = el('div', 'qz-field');
    typeField.appendChild(el('span', 'qz-label', '细分题型（不选＝全部）'));
    var typeWrap = el('div', 'qz-scroll-x');
    TYPE_STR_CHOICES.forEach(function (t) {
      var b = el('button', 'qz-pill' + (typeStrs[t] ? ' is-on' : ''), t);
      b.type = 'button';
      on(b, 'click', function () {
        typeStrs[t] = !typeStrs[t];
        b.className = 'qz-pill' + (typeStrs[t] ? ' is-on' : '');
        runEstimate();
      });
      typeWrap.appendChild(b);
    });
    typeField.appendChild(typeWrap);
    body.appendChild(typeField);

    var dailyNew = num(pick(plan, ['dailyNew'], 20), 20);
    var dailyReview = num(pick(plan, ['dailyReview'], 50), 50);
    body.appendChild(numPicker('每日新学题量', dailyNew, [10, 20, 30, 50], function (v) { dailyNew = v; }));
    body.appendChild(numPicker('每日复习上限', dailyReview, [20, 50, 100], function (v) { dailyReview = v; }));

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
    skipMain.appendChild(el('span', 'qz-check-title', '一次做对跳过明日复习'));
    skipMain.appendChild(el('span', 'qz-check-sub',
      '首次答对的新题直接排在 4 天后巩固，减轻明日复习压力'));
    skipLbl.appendChild(skipMain);
    skipField.appendChild(skipLbl);
    body.appendChild(skipField);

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
    function runEstimate() {
      var mine = ++estSeq;
      est.textContent = '正在统计范围…';
      apiPost(API + '/plans/estimate', {
        scope: currentScope(), qModes: currentModes(), typeStrs: currentTypes()
      }).then(function (r) {
        if (mine !== estSeq) { return; }
        var n = num(r && r.count, 0);
        clear(est);
        est.appendChild(document.createTextNode('当前范围共 '));
        est.appendChild(el('b', null, String(n)));
        est.appendChild(document.createTextNode(' 题'));
        if (n === 0) { est.appendChild(document.createTextNode('：勾一个学科或章节再试')); }
      }).catch(function () {
        if (mine !== estSeq) { return; }
        est.textContent = '范围统计失败，稍后会自动重试';
      });
    }

    loadAllTrees().then(function (trees) {
      clear(treeBox);
      trees.forEach(function (t) { S.trees[t.id] = t.nodes; });
      var openState = initTreeOpen(trees, sel);
      buildScopeTree(treeBox, trees, sel, runEstimate, openState);
      runEstimate();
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

  function numPicker(label, value, presets, onChange) {
    var field = el('div', 'qz-field');
    field.appendChild(el('span', 'qz-label', label));
    var row = el('div', 'qz-scroll-x');
    var input = el('input', 'qz-input');
    input.type = 'number';
    input.min = '1';
    input.max = '999';
    input.value = String(value);
    on(input, 'input', function () {
      var v = Math.max(1, Math.min(999, num(input.value, value)));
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

  function loadAllTrees() {
    var banks = arr(S.boot && S.boot.banks);
    var ids = [];
    for (var i = 0; i < banks.length; i++) {
      var id = String(pick(banks[i] || {}, ['bankKey', 'id', 'bank', 'key'], ''));
      if (id) { ids.push(id); }
    }
    if (!ids.length) { ids = BANK_FALLBACK.map(function (b) { return b.id; }); }
    return Promise.all(ids.map(function (id) {
      return apiGet(API + '/tree?bank=' + encodeURIComponent(id)).then(function (r) {
        return { id: id, nodes: arr(r && r.nodes) };
      }).catch(function () { return { id: id, nodes: [] }; });
    }));
  }

  function treeNodeId(n) { return String(pick(n, ['nodeId', 'nodeID', 'id'], '')); }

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

  /* 任意层级的可折叠勾选器（计划编辑器与随机范围选择器共用）。
     顶层 6 大题库默认全部收起，点击箭头或库名展开/折叠；勾题库 = 仅放 scope.banks，
     非叶子节点 = 仅放 scope.subjects，叶子 = 仅放 scope.chapters，绝不越级夹带。 */
  function buildScopeTree(host, trees, sel, changed, openState) {
    var open = openState || initTreeOpen(trees, sel);
    clear(host);

    function redraw() {
      buildScopeTree(host, trees, sel, changed, open);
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

    function appendNode(parent, bankId, roots, node, path, depth) {
      var id = treeNodeId(node);
      var title = String(pick(node, ['title', 'name'], '未命名'));
      var kids = arr(node.children);
      var row = el('label', 'qz-tree-row is-l' + Math.min(depth + 1, 4));
      var cb = el('input');
      cb.type = 'checkbox';
      cb.setAttribute('aria-label', '勾选 ' + title);
      var inherited = !!sel.banks[bankId];
      for (var i = 0; i < path.length - 1; i++) {
        if (selFlag(sel, path[i])) { inherited = true; break; }
      }
      cb.checked = selFlag(sel, node) || inherited;
      cb.indeterminate = !cb.checked && hasCheckedDescendant(sel, node);
      row.appendChild(cb);

      var box = null;
      if (kids.length) {
        var caret = iconSpan('caret', 'qz-caret');
        var subOpen = !!open.subjects[id];
        caret.setAttribute('aria-expanded', subOpen ? 'true' : 'false');
        caret.setAttribute('role', 'button');
        caret.setAttribute('aria-label', '展开下级');
        row.appendChild(caret);
        box = el('div', 'qz-tree-body');
        box.hidden = !subOpen;
        kids.forEach(function (c) {
          appendNode(box, bankId, roots, c, path.concat([c]), depth + 1);
        });
        on(caret, 'click', function (e) {
          if (e && e.preventDefault) { e.preventDefault(); }
          if (e && e.stopPropagation) { e.stopPropagation(); }
          open.subjects[id] = !open.subjects[id];
          caret.setAttribute('aria-expanded', open.subjects[id] ? 'true' : 'false');
          box.hidden = !open.subjects[id];
        });
      }

      row.appendChild(el('span', 'qz-tree-t', title));
      row.appendChild(el('span', 'qz-tree-n', num(pick(node, ['questionCount', 'count'], 0), 0) + ' 题'));
      parent.appendChild(row);
      if (box) { parent.appendChild(box); }

      on(cb, 'change', function () {
        if (cb.checked) { checkNode(bankId, path); } else { uncheckNode(bankId, roots, path); }
        redraw();
      });
    }

    trees.forEach(function (t) {
      var roots = arr(t.nodes);
      var group = el('div', 'qz-tree-group');
      var bankOpen = !!open.banks[t.id];
      var bankRow = el('div', 'qz-tree-row is-bank');

      var bankCaret = iconSpan('caret', 'qz-caret');
      bankCaret.setAttribute('aria-expanded', bankOpen ? 'true' : 'false');
      bankCaret.setAttribute('role', 'button');
      bankCaret.setAttribute('aria-label', '展开题库');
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
      on(bankCb, 'click', function (e) {
        if (e && e.stopPropagation) { e.stopPropagation(); }
      });
      bankRow.appendChild(bankCb);

      bankRow.appendChild(el('span', 'qz-tree-t', bankLabel(t.id)));
      var total = 0;
      roots.forEach(function (n) { total += num(pick(n, ['questionCount', 'count'], 0), 0); });
      bankRow.appendChild(el('span', 'qz-tree-n', total ? total + ' 题' : ''));
      group.appendChild(bankRow);

      var bankBody = el('div', 'qz-tree-body');
      bankBody.hidden = !bankOpen;

      function toggleBank(e) {
        if (e && e.target === bankCb) { return; }
        if (e && e.preventDefault) { e.preventDefault(); }
        if (e && e.stopPropagation) { e.stopPropagation(); }
        open.banks[t.id] = !open.banks[t.id];
        bankCaret.setAttribute('aria-expanded', open.banks[t.id] ? 'true' : 'false');
        bankBody.hidden = !open.banks[t.id];
      }
      on(bankRow, 'click', toggleBank);
      on(bankCaret, 'click', toggleBank);

      on(bankCb, 'change', function () {
        if (bankCb.checked) { sel.banks[t.id] = true; } else { delete sel.banks[t.id]; }
        /* 整库勾选覆盖下层，取消整库也连带清掉下层：两种情况下显式条目都只会让
           scope 变大且互相矛盾。 */
        roots.forEach(function (n) { clearBranch(sel, n); });
        redraw();
      });

      roots.forEach(function (n) { appendNode(bankBody, t.id, roots, n, [n], 1); });

      group.appendChild(bankBody);
      host.appendChild(group);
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
          wrong: num(pick(b, ['wrongCount', 'wrong'], 0), 0)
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
        done: 0, correct: 0, wrong: 0
      };
    });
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
    if (!force && S.trees[bank]) { return Promise.resolve(S.trees[bank]); }
    return apiGet(API + '/tree?bank=' + encodeURIComponent(bank)).then(function (r) {
      S.trees[bank] = arr(r && r.nodes);
      return S.trees[bank];
    });
  }

  function paintChapter(host) {
    ensureBank();
    host.appendChild(subTop('章节刷题'));
    var head = el('p', 'qz-sub');
    head.textContent = '按学科与章节推进，或者按院校与年份做整卷。每个章节都记着上次停在第几题。';
    host.appendChild(head);

    var banks = bankMeta();
    var grid = el('div', 'qz-banks');
    banks.forEach(function (b) {
      var card = el('button', 'qz-bank' + (S.bank === b.id ? ' is-on' : ''));
      card.type = 'button';
      card.appendChild(el('span', 'qz-bank-t', b.name));
      card.appendChild(el('span', 'qz-bank-n',
        b.done + ' / ' + b.total + ' 题' + (b.done ? ' · 正确率 ' + pct(b.correct, b.done) + '%' : '')));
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

    var accHost = el('div', 'qz-card qz-card-tight');
    accHost.id = 'qz-acc';
    host.appendChild(accHost);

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
          ? el('span', 'qz-badge is-ok', '正确率 ' + pct(correct, done) + '%')
          : el('span', null, '正确率 ' + pct(correct, done) + '%'));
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
      h.appendChild(nodeMeta(node, true));
      h.appendChild(nodeBar(node));
      wrap.appendChild(h);

      var box = el('div', 'qz-acc-b');
      box.hidden = !open || !kids.length;
      kids.forEach(function (c) { box.appendChild(nodeRow(c, node, kw)); });
      wrap.appendChild(box);

      on(h, 'click', function () {
        if (!kids.length) { openNode(node, S.bank); return; }
        open = !open;
        S.open[nid] = open;
        box.hidden = !open;
        h.setAttribute('aria-expanded', open ? 'true' : 'false');
      });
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
      h.appendChild(nodeBar(node));
      h.appendChild(nodeMeta(node, false));
      row.appendChild(h);

      /* 整科开刷：阻止冒泡，否则点它会先被行自己的折叠处理吃掉。 */
      var act = el('button', 'qz-node-act', '整科开刷');
      act.type = 'button';
      act.setAttribute('aria-label', '整科开刷 ' + String(pick(node, ['title', 'name'], '未命名')));
      on(act, 'click', function (e) {
        if (e && e.preventDefault) { e.preventDefault(); }
        if (e && e.stopPropagation) { e.stopPropagation(); }
        openNode(node, S.bank, parent);
      });
      row.appendChild(act);
      group.appendChild(row);

      var box = el('div', 'qz-acc-b');
      box.hidden = !open;
      kids.forEach(function (c) { box.appendChild(leafRow(c, node)); });
      group.appendChild(box);

      on(h, 'click', function () {
        open = !open;
        S.open[nid] = open;
        box.hidden = !open;
        h.setAttribute('aria-expanded', open ? 'true' : 'false');
      });
      return group;
    }

    function leafRow(node, parent) {
      var row = el('button', 'qz-node');
      row.type = 'button';
      row.appendChild(el('span', 'qz-node-t', String(pick(node, ['title', 'name'], '未命名'))));
      row.appendChild(nodeBar(node));
      row.appendChild(nodeMeta(node, false));
      on(row, 'click', function () { openNode(node, S.bank, parent); });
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
    openSession({
      title: String(pick(node, ['title', 'name'], '章节')),
      mode: 'chapter',
      bank: bank,
      params: params,
      scopeKey: 'chapter:' + bank + ':' + id,
      chapterNode: node,
      parentNode: parent || null
    });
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
      again.answered = false;
      again.pending = [];
      again.correct = undefined;
      again._open = undefined;
      again.revealed = false;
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
    /* 服务端已按题缓存过全站共享解析时下发 hasAiExplain；按钮据此直接显示「查看」。 */
    q.hasAiExplain = !!pick(o, ['hasAiExplain'], false);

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
      if (q.srs) { wb.srs[q.qid] = q.srs; }
      if (q.done && !wb.state[q._iid]) {
        wb.state[q._iid] = q.wasCorrect ? 'ok' : 'bad';
      }
    }
  }

  function fetchQuestions(wb, offset) {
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
      var items = arr(r && r.questions);
      var base = wb.list.length;
      for (var i = 0; i < items.length; i++) {
        var q = normQ(items[i]);
        q._iid = 'q' + (base + i);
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

  function openSession(opts) {
    if (S.wb) { exitSession(false); }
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
      idx: 0,
      state: {}, answers: {}, marked: {}, drafts: {}, notes: {}, fav: {}, wrong: {}, srs: {},
      startedAt: Date.now(), correct: 0, done: 0,
      reviewCount: num(opts.reviewCount, 0),
      newCount: num(opts.newCount, 0),
      requeue: {}, autoTimer: 0, busy: false, loadingMore: false,
      /* sessionSeed 每次开场生成一次：同一个读者在同一天连开两场，选项排列不该一模一样，
         但在同一场里必须完全稳定（重绘、回包、展开解析都不能让选项跳位置）。
         optPerm 按 permKey#round 缓存排列，回闪的每一轮各有自己的顺序。 */
      sessionSeed: String(Date.now()) + '-' + String(Math.random()).slice(2, 10),
      optPerm: {},
      exam: opts.exam || null,
      filter: 'all',
      error: '',
      chapterNode: opts.chapterNode || null,
      parentNode: opts.parentNode || null,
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
      if (!wb.total) { wb.total = wb.list.length; }
      hydrate(wb);
      paintCard();
      paintBar();
      return;
    }
    paintCard();
    paintBar();
    fetchQuestions(wb, 0).then(function () {
      if (S.wb !== wb) { return; }
      hydrate(wb);
      paintCard();
      paintBar();
      if (!wb.list.length) { toast('这个范围里没有题', true); }
      else { restoreCheckpoint(wb); }
    }).catch(function (err) {
      if (S.wb !== wb) { return; }
      wb.error = err.message || '题目没能加载';
      paintCard();
      paintBar();
    });
  }

  function exitSession(useHistory) {
    var wb = S.wb;
    if (!wb) { return; }
    if (wb.autoTimer) { clearTimeout(wb.autoTimer); wb.autoTimer = 0; }
    if (wb.exam && wb.exam.timer) { clearInterval(wb.exam.timer); wb.exam.timer = 0; }
    S.wb = null;
    document.body.classList.remove('qz-immersive');
    closeSheetNow();
    closeMenuNow();
    closeAskNow();
    if (imm && imm.root && imm.root.parentNode) { imm.root.parentNode.removeChild(imm.root); }
    imm = null;
    if (useHistory && wb.pushed) {
      wb.pushed = false;
      skipPop++;
      try { window.history.back(); } catch (e) { skipPop = Math.max(0, skipPop - 1); }
    }
    paintView();
    refreshBoot().then(function () {
      if (!S.wb) { paintView(); }
    });
  }

  function buildImm(wb) {
    var box = el('div', 'qz-float');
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
    var body = el('div', 'qz-imm-body');
    var cardHost = el('div');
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
      clock: clockNode, scroll: scroll, cardHost: cardHost, bar: bar
    };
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
  }

  function paintCount() {
    var wb = S.wb;
    if (!imm || !imm.count || !wb) { return; }
    clear(imm.count);
    imm.count.appendChild(document.createTextNode(
      (wb.idx + 1) + ' / ' + Math.max(1, wb.list.length)));
    var ic = el('span');
    ic.innerHTML = svg('sheet');
    imm.count.appendChild(ic);
  }

  function paintTitle() {
    var wb = S.wb;
    if (!imm || !imm.title || !wb) { return; }
    imm.title.textContent = wb.title;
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
    clear(imm.cardHost);
    paintProg();
    paintCount();
    paintTitle();
    if (wb.error) {
      var errCard = el('div', 'qz-card');
      errCard.appendChild(el('h2', 'qz-h', '题目没能加载'));
      errCard.appendChild(el('p', 'qz-sub', wb.error));
      var again = el('button', 'qz-btn is-soft', '重新加载');
      again.type = 'button';
      on(again, 'click', function () { wb.error = ''; openSession({
        title: wb.title, mode: wb.mode, planID: wb.planID, kind: wb.kind,
        scopeKey: wb.scopeKey, bank: wb.bank, params: wb.params,
        reviewCount: wb.reviewCount, newCount: wb.newCount
      }); });
      errCard.appendChild(again);
      imm.cardHost.appendChild(errCard);
      return;
    }
    if (!wb.list.length) {
      var lc = el('div', 'qz-card');
      loading(lc, '正在取题');
      imm.cardHost.appendChild(lc);
      return;
    }
    var q = wb.list[wb.idx];
    /* 出题时刻：/answer 的 elapsedMs 由它与提交时刻相减得到，
       服务端据此把「比读完题干还快」的提交当作蒙对。 */
    q._shownAt = Date.now();
    var wrap = el('div', 'qz-qwrap' + (dir === 'prev' ? ' is-prev' : ''));
    wrap.appendChild(questionCard(q));
    imm.cardHost.appendChild(wrap);
    if (explainOpen(q)) { ensureRelated(q); }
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
    var last = wb.idx >= wb.list.length - 1 && wb.list.length >= wb.total;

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
      return;
    }

    if (isSubjective(q) && !q.answered) {
      var decide = el('div', 'qz-decide');
      var opts = [['bad', '不会', 1], ['warn', '模糊', 2], ['ok', '掌握', 4]];
      opts.forEach(function (o) {
        var b = el('button', 'qz-decide-b is-' + o[0], o[1]);
        b.type = 'button';
        on(b, 'click', function () { rateSubjective(q, o[2], o[0]); });
        decide.appendChild(b);
      });
      row.appendChild(decide);
      return;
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

    /* 解析全站共享：已经生成过的题直接标「查看」，不再走生成等待；
       首次生成成功后由 markExplainCached 就地换掉这一个按钮。 */
    var ask = el('button', 'qz-btn is-sm is-soft' + (q.hasAiExplain ? ' is-cached' : ''),
      q.hasAiExplain ? '查看 AI 解析（已有）' : '问 AI');
    ask.type = 'button';
    on(ask, 'click', function () { openExplain(q, ask); });
    row.appendChild(ask);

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
    function toggleFactors() {
      if (!explain.firstChild) { return; }
      explain.hidden = !explain.hidden;
      text.setAttribute('aria-expanded', explain.hidden ? 'false' : 'true');
    }
    on(text, 'click', toggleFactors);

    var sp = el('span', 'qz-sp');
    row.appendChild(sp);

    var why = el('button', 'qz-btn is-sm is-soft', '依据');
    why.type = 'button';
    why.hidden = true;
    on(why, 'click', toggleFactors);
    sp.appendChild(why);

    function syncLabel(s) {
      b.textContent = srsNextLabel(s);
      suf.textContent = srsIsMastered(s) ? '' : ' · 下次复习';
      why.hidden = !factors(s);
      refreshSrs(q);
    }

    /* 三个键的顺序是刻意的：最左边永远是读者最可能点的那个（真会，即已掌握）。 */
    function actList(s) {
      var acts = [
        { label: '没把握', action: 'partial', rating: 2, cls: 'is-warn', hint: '已重排复习' },
        { label: '运气好', action: 'guess', rating: 2, cls: 'is-guess', hint: '已重排复习' }
      ];
      if (!srsIsMastered(s)) {
        acts.unshift({ label: '已掌握', action: 'master', rating: 5, cls: 'is-master', hint: '已掌握，不再推送' });
      }
      return acts;
    }

    function renderActs(s) {
      qsa('.qz-srs-act', sp).forEach(function (x) {
        if (x.parentNode) { x.parentNode.removeChild(x); }
      });
      actList(s).forEach(function (a) {
        var btn = el('button', 'qz-srs-act ' + a.cls, a.label);
        btn.type = 'button';
        on(btn, 'click', function () {
          var prev = wb.srs[q.qid] || q.srs;
          /* 乐观：先改文案、先取消自动跳题，零等待不重建题卡。 */
          if (wb.autoTimer) { clearTimeout(wb.autoTimer); wb.autoTimer = 0; }
          var optSrs = { nextLabel: a.hint, state: a.action === 'master' ? 4 : 2 };
          wb.srs[q.qid] = optSrs;
          q.srs = optSrs;
          syncLabel(optSrs);
          qsa('.qz-srs-act', sp).forEach(function (x) { x.disabled = true; });
          apiPost(API + '/srs/adjust',
            { qid: q.qid, planId: wb.planID, action: a.action, rating: a.rating })
            .then(function (resp) {
              var nextSrs = resp || optSrs;
              wb.srs[q.qid] = nextSrs;
              q.srs = nextSrs;
              syncLabel(nextSrs);
              renderActs(nextSrs);
              if (a.action === 'master') {
                toast('已标记直接掌握，不再推送');
                return;
              }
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
    return row;
  }

  function go(n) {
    var wb = S.wb;
    if (!wb) { return; }
    if (wb.autoTimer) { clearTimeout(wb.autoTimer); wb.autoTimer = 0; }
    if (n < 0) { return; }
    if (n >= wb.list.length) {
      if (wb.list.length < wb.total && !wb.loadingMore) {
        wb.loadingMore = true;
        fetchQuestions(wb, wb.list.length).then(function () {
          wb.loadingMore = false;
          if (S.wb !== wb) { return; }
          hydrate(wb);
          if (wb.idx >= wb.list.length) { finishWB(); return; }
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
  }

  function finishWB() {
    var wb = S.wb;
    if (!wb) { return; }
    if (wb.mode === 'exam') { submitExam(false); return; }
    S.summary = {
      mode: wb.mode, done: wb.done, correct: wb.correct,
      reviewCount: wb.reviewCount, newCount: wb.newCount
    };
    /* 计划模式收尾回到计划门户，章节/搜题/错题回到自己那一屏。 */
    if (wb.mode === 'plan') { S.tab = 'plan'; }
    exitSession(true);
  }


  /* ── 11. 题目卡片 ────────────────────────────────────────────────── */

  function questionCard(q) {
    var wb = S.wb;
    var card = el('div', 'qz-card');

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
        var box = qs('#qz-dup');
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
    stem.innerHTML = rich(q.stem);
    card.appendChild(stem);

    if (!isSubjective(q)) {
      card.appendChild(optionsBlock(q));
    } else {
      card.appendChild(subjectiveBlock(q));
    }

    card.appendChild(explainBlock(q));
    card.appendChild(srsBlock(q));
    if (wb.mode !== 'exam') { card.appendChild(noteBlock(q)); }

    var rel = el('div', 'qz-rel');
    rel.id = 'qz-rel';
    rel.hidden = true;
    card.appendChild(rel);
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
    body.innerHTML = rich(q.group);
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

  /* permOn：背诵模式下选项就是答案，重排只会让人找不到；判断题只有「对 / 错」两项，
     换位置没有任何意义。除此之外，回闪题由「回闪选项乱序」控制，首次作答由「选项乱序」控制。 */
  function permOn(q) {
    if (S.recite) { return false; }
    if (String(q.typeStr || '').indexOf('判断') >= 0) { return false; }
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
    rows.forEach(function (row) {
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
      on(b, 'click', function () { pickOption(q, row.dispKey, b); });
      opts.appendChild(b);
    });
    return opts;
  }

  /* 就地重画选项的对错态。这是「乐观反馈」的另一半：服务端回来时如果判得不一样，
     这里再把颜色改过来——而不是整张卡重建，把读者正在读的那一行抽走。 */
  function applyOptionStates(q) {
    var nodes = qsa('.qz-opt');
    for (var i = 0; i < nodes.length; i++) {
      var orig = nodes[i].getAttribute('data-orig') || nodes[i].getAttribute('data-letter') || '';
      var st = optionState(q, orig);
      if (st) { nodes[i].setAttribute('data-state', st); }
      else { nodes[i].removeAttribute('data-state'); }
      if (q.answered || S.recite) { nodes[i].disabled = true; }
    }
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
    if (q._open === true) { return true; }
    if (q._open === false) { return false; }
    return !!q.answered || !!q.revealed;
  }

  function foldInner(q) {
    var inner = el('div');

    var sec = el('div', 'qz-explain-sec is-ans');
    sec.appendChild(el('span', 'qz-explain-h', '答案与解析'));
    if (isSubjective(q)) {
      sec.appendChild(el('p', 'qz-ansline', '参考答案'));
      var ansBody = el('div');
      ansBody.innerHTML = rich(q.answer || '（题库没有附参考答案）');
      sec.appendChild(ansBody);
      if (q.explain) {
        var exBody = el('div');
        exBody.innerHTML = rich(q.explain);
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
        var body = el('div');
        body.innerHTML = rich(q.explain);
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
      tbb.innerHTML = rich(q.textbook);
      tb.appendChild(tbb);
      inner.appendChild(tb);
    }
    if (q.outline) {
      var ol = el('div', 'qz-explain-sec');
      ol.appendChild(el('span', 'qz-explain-h', '考试大纲'));
      var olb = el('div');
      olb.innerHTML = rich(q.outline);
      ol.appendChild(olb);
      inner.appendChild(ol);
    }
    return inner;
  }

  function explainBlock(q) {
    var wb = S.wb;
    var box = el('div', 'qz-explain');
    if (wb.mode === 'exam') { return box; }
    var fold = el('div', 'qz-fold' + (explainOpen(q) ? ' is-open' : ''));
    fold.id = 'qz-fold';
    if (explainOpen(q)) { fold.appendChild(foldInner(q)); }
    box.appendChild(fold);
    return box;
  }

  function refreshFold(q) {
    var fold = qs('#qz-fold');
    if (!fold) { return; }
    clear(fold);
    if (explainOpen(q)) {
      fold.appendChild(foldInner(q));
      fold.classList.add('is-open');
      ensureRelated(q);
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
    refreshFold(q);
  }

  function revealSubjective(q) {
    if (q.revealed || q.answered) { return; }
    q.revealed = true;
    refreshFold(q);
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

  function refreshSrs(q, host) {
    var wb = S.wb;
    var box = host || qs('#qz-srs');
    if (!box) { return; }
    clear(box);
    if (!wb || wb.mode !== 'plan' || !q.answered || !q.correct) {
      box.hidden = true;
      return;
    }
    box.hidden = false;
    box.appendChild(el('span', 'qz-srs-badge', srsNextLabel(wb.srs[q.qid] || q.srs)));
  }

  function noteBlock(q) {
    var wb = S.wb;
    var box = el('div', 'qz-note');
    var h = el('div', 'qz-note-h');
    var btn = el('button', 'qz-btn is-sm', '做题笔记 / 口诀');
    btn.type = 'button';
    h.appendChild(btn);
    var status = el('span', 'qz-sp', '');
    h.appendChild(status);
    box.appendChild(h);

    var ta = el('textarea', 'qz-textarea');
    ta.placeholder = '记下你自己的记法、易错点、老师的一句话。会自动存到云端。';
    ta.value = wb.notes[q.qid] || '';
    ta.hidden = !wb.notes[q.qid];
    box.appendChild(ta);

    var save = debounce(function () {
      var text = ta.value;
      apiPost(API + '/meta', { qid: q.qid, noteText: text }).then(function (us) {
        wb.notes[q.qid] = text;
        if (us) { mergeUserState(q, us); }
        status.textContent = '已云端同步';
        setTimeout(function () {
          if (status.textContent === '已云端同步') { status.textContent = ''; }
        }, 2200);
      }).catch(function () {
        status.textContent = '同步失败，稍后重试';
      });
    }, 600);

    on(ta, 'input', function () {
      status.textContent = '正在保存…';
      save();
    });
    on(btn, 'click', function () {
      ta.hidden = !ta.hidden;
      if (!ta.hidden) { ta.focus(); }
    });
    return box;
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

  function searchNotes(kw) {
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

  function ensureRelated(q) {
    var host = qs('#qz-rel');
    if (!host) { return; }
    if (q._rel) { renderRel(q, host); return; }
    if (q._relBusy) { return; }
    var kw = relQuery(q);
    if (!kw) { host.hidden = true; return; }
    q._relBusy = true;
    host.hidden = false;
    clear(host);
    host.appendChild(el('div', 'qz-rel-h', '正在找本站笔记…'));
    searchNotes(kw).then(function (items) {
      q._relBusy = false;
      q._rel = items;
      if (S.wb && S.wb.list[S.wb.idx] === q) { renderRel(q, host); }
    }).catch(function () {
      q._relBusy = false;
      host.hidden = true;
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

  function localJudge(q, choice, rating) {
    if (isSubjective(q)) { return num(rating, 0) >= 3; }
    var want = letters(q.answer);
    var got = letters(choice);
    return got !== '' && got === want;
  }

  /* pickOption 拿到的是屏幕上那一行的显示字母，提交给服务端的必须是题库原始字母：
     选项被重排后，画面上第三个按钮可能对应原始答案 B。 */
  function pickOption(q, dispKey, btn) {
    var wb = S.wb;
    if (!wb || q.answered || S.recite) { return; }
    var letter = (q._dispToOrig && q._dispToOrig[dispKey]) || dispKey;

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
    q._open = true;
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
    q._open = true;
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
    q._open = true;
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
    q.correct = num(rating, 0) >= 3;
    q.userChoice = '';
    q._open = true;
    refreshFold(q);
    paintBar();
    sendAnswer(q, '', rating);
    /* 只有计划队列会把错题克隆插入后续回闪。搜题/错题本里的一次自评不进队列。 */
    if (!q.correct && wb.mode !== 'plan') {
      toast('已记入错题本');
    }
    /* 掌握 260ms、不会 520ms：先让读者看见自己刚点的那个键变色，再走。 */
    scheduleNext(q.correct ? 260 : 520);
  }

  function sendAnswer(q, choice, rating, action) {
    var wb = S.wb;
    if (!wb) { return; }
    q._sending = true;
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
         elapsedMs 是从出题到提交的耗时，服务端把「比读完题干还快」的提交当作蒙对。
         没有出题时刻（例如直接提交的旧路径）时发 0，而不是一个纪元以来的毫秒数。 */
      flashbackSeq: num(q._flashRound, 0),
      elapsedMs: q._shownAt ? Math.max(0, Date.now() - num(q._shownAt, 0)) : 0
    };
    if (action) { payload.action = action; }
    apiPost(API + '/answer', payload).then(function (r) {
      q._sending = false;
      if (S.wb !== wb) { return; }
      applyResult(q, r, choice, rating, action);
    }).catch(function (err) {
      q._sending = false;
      if (S.wb !== wb) { return; }
      /* 服务端不可达时仍然本地判一次：读者至少能看到对错与解析。
         代价是这一次的进度没上云，所以必须说出来，而不是静静地把分数留在本地。 */
      applyResult(q, null, choice, rating, action);
      toast('这次作答没能同步：' + (err.message || '网络异常'), true);
    });
  }

  function applyResult(q, r, choice, rating, action) {
    var wb = S.wb;
    if (!wb) { return; }
    /* 服务端拒绝一次回闪（序号不符，或耗时不可能）时丢弃这次判定：不判分、不计数，
       并如实告诉读者今天已经回闪够三次，而不是让他对着一个没有反馈的按钮反复点。 */
    if (r && r.flashbackRejected) {
      q._sending = false;
      q.answered = false;
      q.pending = [];
      toast('本题今日已回闪 3 次，明天继续巩固');
      paintBar();
      return;
    }
    /* 主观题无法自动判分，服务端要求显式自评：把题退回未答状态并说清楚要做什么，
       而不是留在「已提交」的样子里。 */
    if (r && r.needsRating) {
      q._sending = false;
      q.answered = false;
      q.pending = [];
      toast('请先选择自评档位');
      paintBar();
      return;
    }
    var correct = action ? false : (r ? !!r.correct : localJudge(q, choice, rating));
    var want = r && r.correctAnswer ? String(r.correctAnswer) : q.answer;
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
    if (r && r.srs) { wb.srs[q.qid] = r.srs; }
    if (!correct) { wb.wrong[q.qid] = true; }
    if (wb.mode === 'plan' && !correct) {
      var gap = (action === 'partial' || (isSubjective(q) && num(rating, 0) === 2)) ? 3 : 2;
      requeueFlashback(q, gap);
    }

    applyOptionStates(q);
    refreshFold(q);
    refreshSrs(q);
    paintBar();
    if (correct && S.prefs.autoNext && wb.mode !== 'exam') { scheduleNext(600); }
  }

  /* 会话内回闪的阶梯：第 1/2/3 次的题距是 2/2/1，时间阈值是 10/5/3 分钟。
     距上一次失败已经超过阈值时立刻出列（下一题就是它），否则按题距插队：
     刚答错就马上重问一遍，读者只会凭短期记忆点对，那不是巩固。
     计划模式里不会/部分会/答错/蒙对的题都会克隆一份插进队列，直到本轮答对过关。
     每题每轮上限 3 次。 */
  var FLASH_GAPS = [2, 2, 1];
  var FLASH_WAIT_MS = [10 * 60 * 1000, 5 * 60 * 1000, 3 * 60 * 1000];

  function requeueFlashback(q, gap) {
    var wb = S.wb;
    if (!wb) { return; }
    var round = num(wb.requeue[q.qid], 0) + 1;
    if (round > FLASH_GAPS.length) {
      toast('本题今日已回闪 3 次，明天继续巩固');
      return;
    }
    wb.requeue[q.qid] = round;
    /* 调用方给的题距是「这一次错得有多重」的提示，阶梯是它的上限。 */
    var gapN = Math.min(gap >= 3 ? 3 : 2, FLASH_GAPS[round - 1]);
    var clone = {};
    for (var k in q) {
      if (Object.prototype.hasOwnProperty.call(q, k)) { clone[k] = q[k]; }
    }
    clone._iid = q._iid + 'r' + round;
    clone._isFlashback = true;
    clone._flashRound = round;
    clone._failedAt = Date.now();
    clone._shownAt = 0;
    clone.answered = false;
    clone.picked = '';
    clone.userChoice = '';
    clone.pending = [];
    clone.revealed = false;
    clone.correct = false;
    clone._open = undefined;
    clone._sending = false;
    clone._rel = null;
    clone._relBusy = false;
    clone._selfAction = '';
    clone._guessedRequeued = false;
    /* 距上次失败已经很久，说明这不是「刚问过又错」，而是真的忘了：立刻出列。 */
    var waited = num(q._failedAt, 0) ? (Date.now() - num(q._failedAt, 0)) : 0;
    var insertAt = waited > FLASH_WAIT_MS[round - 1]
      ? Math.min(wb.list.length, wb.idx + 1)
      : Math.min(wb.list.length, wb.idx + 1 + gapN);
    var isMid = insertAt < wb.list.length;
    wb.list.splice(insertAt, 0, clone);
    /* 队列变长了，顶栏计数与进度条必须当场重算：它们读的是 list.length，
       而这次并没有换题（paintCard 不会被调用）。 */
    paintProg();
    paintCount();
    toast(isMid
      ? '将在 ' + gapN + ' 题后回闪（今日第 ' + round + '/3 次）'
      : '已排入本轮末回闪');
  }

  function scheduleNext(delay) {
    var wb = S.wb;
    if (!wb) { return; }
    if (wb.autoTimer) { clearTimeout(wb.autoTimer); }
    var token = wb.idx;
    wb.autoTimer = setTimeout(function () {
      wb.autoTimer = 0;
      /* 手动切过题就不再自动跳：读者已经用行动表示他要看别的题。 */
      if (S.wb !== wb || wb.idx !== token) { return; }
      go(wb.idx + 1);
    }, delay || 600);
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
    for (var i = 0; i < wb.list.length; i++) {
      (function (i2) {
        var q = wb.list[i2];
        var b = el('button', 'qz-grid-b', String(i2 + 1));
        b.type = 'button';
        var st = wb.state[q._iid] || 'todo';
        b.setAttribute('data-s', st);
        if (i2 === wb.idx) { b.setAttribute('data-cur', '1'); }
        if (wb.marked[q._iid]) { b.setAttribute('data-mark', '1'); }
        on(b, 'click', function () {
          go(i2);
          if (window.innerWidth <= 860) { toggleSheet(); }
        });
        grid.appendChild(b);
      })(i);
    }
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

    menu.appendChild(menuItem('自动跳题', S.prefs.autoNext ? '已开' : '关',
      function () {
        S.prefs.autoNext = !S.prefs.autoNext;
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

    /* 章节内的快捷筛题：它改的是同一个请求上的 status / q_modes，
       所以点「多选」不会把「判断」一起选上。 */
    if (wb.mode === 'chapter' && wb.params) {
      menu.appendChild(el('div', 'qz-menu-sep'));
      var filters = [['all', '全部'], ['todo', '未做'], ['wrong', '错题'],
        ['dup', '高频跨校'], ['objective', '客观'], ['subjective', '主观']];
      filters.forEach(function (f) {
        menu.appendChild(menuItem('筛题 · ' + f[1], wb.filter === f[0] ? '当前' : '',
          function () {
            closeMenuNow();
            applyFilter(f[0]);
          }, wb.filter === f[0]));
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

  function applyFilter(id) {
    var wb = S.wb;
    if (!wb || wb.filter === id) { return; }
    wb.filter = id;
    var p = wb.params || {};
    delete p.status;
    delete p.q_modes;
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
    wb.list = [];
    wb.idx = 0;
    wb.total = 0;
    wb.state = {};
    paintCard();
    paintBar();
    fetchQuestions(wb, 0).then(function () {
      if (S.wb !== wb) { return; }
      hydrate(wb);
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
    hero.appendChild(examOption('自定义模考', '选库、题型、题量与时长，随时开考', openCustomExam));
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

    var bankField = el('div', 'qz-field');
    bankField.appendChild(el('span', 'qz-label', '题库'));
    var bankSel = el('select', 'qz-select');
    bankMeta().forEach(function (b) {
      var opt = el('option');
      opt.value = b.id;
      opt.textContent = b.name;
      bankSel.appendChild(opt);
    });
    bankField.appendChild(bankSel);
    body.appendChild(bankField);

    /* 默认只考客观题：考场不收集主观题自评。 */
    var modes = { 1: true, 2: true, 3: true, 4: false };
    var modeField = el('div', 'qz-field');
    modeField.appendChild(el('span', 'qz-label', '题型'));
    var modeWrap = el('div', 'qz-scroll-x');
    QMODE_CHOICES.forEach(function (m) {
      var b = el('button', 'qz-pill' + (modes[m.id] ? ' is-on' : ''), m.label);
      b.type = 'button';
      on(b, 'click', function () {
        modes[m.id] = !modes[m.id];
        b.className = 'qz-pill' + (modes[m.id] ? ' is-on' : '');
      });
      modeWrap.appendChild(b);
    });
    modeField.appendChild(modeWrap);
    body.appendChild(modeField);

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
    on(cancel, 'click', function () { d.close(); });
    on(go, 'click', function () {
      var list = [];
      for (var k in modes) { if (modes[k]) { list.push(Number(k)); } }
      if (!list.length) { toast('至少选一种题型', true); return; }
      d.close();
      startExam({
        title: '自定义模考 · ' + bankLabel(bankSel.value),
        mode: 'custom',
        bank: bankSel.value,
        subjectId: '',
        chapterId: '',
        qModes: list,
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
    var rate = num(pick(res, ['accuracy'], -1), -1);
    if (rate < 0) { rate = total ? correct / total : 0; }
    if (rate > 1) { rate = rate / 100; }

    card.appendChild(el('h2', 'qz-h2', '成绩报告'));
    var scoreRow = el('div', 'qz-report-score');
    scoreRow.appendChild(el('b', null, String(Math.round(rate * 100))));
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
        var r = num(pick(t, ['rate'], -1), -1);
        if (r < 0) { r = n ? c / n : 0; }
        if (r > 1) { r = r / 100; }
        var row = el('div', 'qz-typebar');
        row.appendChild(el('span', null, name));
        var bar = el('div', 'qz-bar');
        var fill = el('i');
        fill.style.width = Math.round(r * 100) + '%';
        bar.appendChild(fill);
        row.appendChild(bar);
        row.appendChild(el('span', 'qz-typebar-n', c + '/' + n));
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
        if (n) {
          row.appendChild(el('span', 'qz-hist-m',
            c + '/' + n + ' · ' + (r >= 0 ? Math.round(r * 100) : pct(c, n)) + '%'));
        }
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
    var b0 = el('option');
    b0.value = '';
    b0.textContent = '全部题库';
    bankSel.appendChild(b0);
    bankMeta().forEach(function (b) {
      var opt = el('option');
      opt.value = b.id;
      opt.textContent = b.name;
      bankSel.appendChild(opt);
    });
    bankSel.value = S.search.bank;
    filters.appendChild(bankSel);

    var typeSel = el('select', 'qz-select');
    var t0 = el('option');
    t0.value = '';
    t0.textContent = '全部题型';
    typeSel.appendChild(t0);
    TYPE_STR_CHOICES.forEach(function (t) {
      var opt = el('option');
      opt.value = t;
      opt.textContent = t;
      typeSel.appendChild(opt);
    });
    typeSel.value = S.search.typeStr;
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
    filters.appendChild(diffSel);

    var statusSel = el('select', 'qz-select');
    [['', '全部状态'], ['todo', '未做'], ['wrong', '错题'], ['done', '已做']].forEach(function (s) {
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

    var resCard = el('div', 'qz-card qz-card-tight');
    host.appendChild(resCard);

    function collect() {
      S.search.q = (qInput.value || '').trim();
      S.search.bank = bankSel.value;
      S.search.typeStr = typeSel.value;
      S.search.difficulty = diffSel.value;
      S.search.status = statusSel.value;
      S.search.dup = !!dupCb.checked;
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
    on(run, 'click', function () {
      collect();
      if (!S.search.items.length) { toast('先搜一次，再把结果开刷'); return; }
      openSession({ title: '专项练习', mode: 'search', list: S.search.items });
    });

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
    b.typeStr = '';
    b.status = '';
    b.items = [];
    b.total = 0;

    host.appendChild(subTop(tab === 'wrong' ? '错题本' : '收藏夹'));
    var head = el('p', 'qz-sub');
    head.textContent = tab === 'wrong'
      ? '按库、题型与状态筛选。累计错次与你的口诀都在这里，可以一键导出成 Markdown。'
      : '收藏的题不会因为答对而消失，它是你自己的题库。';
    host.appendChild(head);

    var bar = el('div', 'qz-filterbar');
    var bankSel = el('select', 'qz-select');
    var b0 = el('option');
    b0.value = '';
    b0.textContent = '全部题库';
    bankSel.appendChild(b0);
    bankMeta().forEach(function (bk) {
      var opt = el('option');
      opt.value = bk.id;
      opt.textContent = bk.name;
      bankSel.appendChild(opt);
    });
    bar.appendChild(bankSel);

    var typeSel = el('select', 'qz-select');
    var t0 = el('option');
    t0.value = '';
    t0.textContent = '全部题型';
    typeSel.appendChild(t0);
    TYPE_STR_CHOICES.forEach(function (t) {
      var opt = el('option');
      opt.value = t;
      opt.textContent = t;
      typeSel.appendChild(opt);
    });
    bar.appendChild(typeSel);

    var statusSel = null;
    if (tab === 'wrong') {
      statusSel = el('select', 'qz-select');
      [['', '全部'], ['fuzzy', '模糊'], ['wrong', '错题']].forEach(function (s) {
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

    var listBox = el('div', 'qz-card qz-card-tight');
    host.appendChild(listBox);

    on(bankSel, 'change', function () { b.bank = bankSel.value; loadBoard(); });
    on(typeSel, 'change', function () { b.typeStr = typeSel.value; loadBoard(); });
    if (statusSel) {
      on(statusSel, 'change', function () { b.status = statusSel.value; renderBoardRows(listBox); });
    }

    function loadBoard() {
      b.loading = true;
      clear(listBox);
      loading(listBox, '读取中');
      var parts = ['mode=' + (tab === 'wrong' ? 'wrong' : 'favorite'), 'limit=50', 'offset=0'];
      /* 错题本本身就是一个桶（mode=wrong 已把它筛好了）。再叠一个 status 会把
         筛选换成「全部未做」或「全部已做」，而不是在这本错题里再分。所以状态
         在浏览器里筛，服务端只负责把错题本发下来。 */
      if (b.bank) { parts.push('bank=' + encodeURIComponent(b.bank)); }
      if (b.typeStr) { parts.push('type_strs=' + encodeURIComponent(b.typeStr)); }
      apiGet(API + '/questions?' + parts.join('&')).then(function (r) {
        b.loading = false;
        b.items = arr(r && r.questions).map(normQ);
        b.total = num(r && r.total, b.items.length);
        renderBoardRows(listBox);
      }).catch(function (err) {
        b.loading = false;
        clear(listBox);
        listBox.appendChild(emptyBox('没能加载', err.message || '稍后重试'));
      });
    }

    function boardRunAll() {
      if (!b.items.length) { toast('列表还是空的'); return; }
      openSession({
        title: tab === 'wrong' ? '错题重刷' : '收藏题专项刷',
        mode: tab === 'wrong' ? 'wrong' : 'favorite',
        list: b.items
      });
    }

    loadBoard();
  }

  function renderBoardRows(host) {
    clear(host);
    var b = S.board;
    /* 状态筛选在浏览器里做：服务端的 status 是「整桶」而不是「在这本错题里再分」，
       叠加它会把错题本换成全部未做题。 */
    var items = b.items;
    if (b.tab === 'wrong' && b.status) {
      var wantStatus = b.status === 'fuzzy' ? 2 : 3;
      items = items.filter(function (q) { return q.status === wantStatus; });
    }
    if (!items.length) {
      host.appendChild(emptyBox(
        b.tab === 'wrong' ? '错题本是空的' : '收藏夹是空的',
        b.tab === 'wrong' ? '答错一道题，它就会出现在这里。' : '在题目下方点一下星标就能收藏。'));
      return;
    }
    var head = el('div', 'qz-row');
    head.appendChild(el('span', 'qz-dim', '共 ' + items.length + ' 题'));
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
      if (b.tab === 'wrong' && q.wrongCount) {
        meta.appendChild(el('span', 'qz-badge is-bad', '错 ' + q.wrongCount + ' 次'));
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

      var drop = el('button', 'qz-btn is-sm', b.tab === 'wrong' ? '标为已掌握' : '取消收藏');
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

  function fetchPlanAnalytics(id) {
    S.detail.loading = true;
    S.detail.error = '';
    apiGet(API + '/plans/' + encodeURIComponent(id) + '/analytics').then(function (r) {
      if (S.tab !== 'plan-detail' || S.detail.planID !== id) { return; }
      S.detail.loading = false;
      S.detail.data = r || {};
      if (r && r.plan) { S.detail.plan = r.plan; }
      paintView();
      /* 分析载荷里没有预测序列时，用专门的 /forecast 端点补上：
         两张图读的是同一份数据形状，因此这里只做一次形状转换，不另建一套图表。 */
      if (!arr(S.detail.data.forecast7d).length) { loadPlanForecast(id); }
    }).catch(function (err) {
      if (S.tab !== 'plan-detail' || S.detail.planID !== id) { return; }
      S.detail.loading = false;
      S.detail.error = (err && err.message) || '分析数据没能加载';
      paintView();
    });
  }

  /* loadPlanForecast 把 GET /plans/:id/forecast 的逐日结果转成 forecast7d 的形状。
     标签沿用图表既有的措辞，读者在两处看到的是同一套说法。 */
  function loadPlanForecast(id) {
    apiGet(API + '/plans/' + encodeURIComponent(id) + '/forecast?days=7').then(function (r) {
      var items = arr(r && r.items);
      if (!items.length) { return; }
      if (S.tab !== 'plan-detail' || S.detail.planID !== id || !S.detail.data) { return; }
      var out = [];
      for (var i = 0; i < items.length; i++) {
        out.push({ dayOffset: i, label: forecastDayLabel(i), dueCount: num(items[i].dueCount, 0) });
      }
      S.detail.data.forecast7d = out;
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
    var totalM = num(mas.total, 0);
    var masteredM = num(mas.mastered, 0);
    var unlearnedM = num(mas.unlearned, 0);
    var masteryRate = pct(masteredM, totalM);
    var overallAcc = accPct(sum.overallAccuracy);
    var streakDays = num(sum.streakDays, 0);
    var avgDaily = num(sum.avgDaily, 0);
    var estDays = num(sum.estimatedFinishDays, 0);
    var wrongInScope = num(sum.wrongBookInScope, 0);
    var totalDone = num(sum.totalDone, 0);

    var kpis = el('div', 'qz-kpi-grid');
    function addKpi(label, val, sub, valCls) {
      var c = el('div', 'qz-kpi');
      c.appendChild(el('span', 'qz-kpi-l', label));
      c.appendChild(el('span', 'qz-kpi-v' + (valCls ? ' ' + valCls : ''), val));
      c.appendChild(el('span', 'qz-kpi-s', sub));
      kpis.appendChild(c);
    }
    addKpi('总掌握率', masteryRate + '%', masteredM + ' / ' + totalM + ' 题', masteryRate > 0 ? 'is-ok' : '');
    addKpi('总体正确率', overallAcc + '%', '累计已做 ' + totalDone + ' 题', '');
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
    host.appendChild(behRow);

    var grid = el('div', 'qz-dash-grid');
    grid.appendChild(buildMasteryCard(mas));
    grid.appendChild(buildTrendCard(arr(data.trend14d)));
    grid.appendChild(buildForecastCard(arr(data.forecast7d), plan));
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
    center.appendChild(el('strong', 'qz-donut-pct', pct(mastered, total) + '%'));
    center.appendChild(el('span', 'qz-donut-sub', '已掌握'));
    box.appendChild(center);
    wrap.appendChild(box);

    var leg = el('div', 'qz-donut-legend');
    segs.forEach(function (s) {
      var row = el('div', 'qz-leg-row');
      row.appendChild(el('i', 'qz-leg-dot ' + s.dot));
      row.appendChild(el('span', 'qz-leg-name', s.label));
      row.appendChild(el('span', 'qz-leg-val', fmtNum(s.val) + ' 题 · ' + pct(s.val, total) + '%'));
      leg.appendChild(row);
    });
    wrap.appendChild(leg);
    card.appendChild(wrap);
    return card;
  }

  function buildTrendCard(items) {
    var card = el('div', 'qz-card qz-chart-card');
    var head = el('div', 'qz-chart-h');
    head.appendChild(el('h2', 'qz-h2', '近 14 天学习趋势'));
    var leg = el('div', 'qz-chart-leg');
    [['is-new', '新学'], ['is-rev', '复习'], ['is-acc', '正确率']].forEach(function (it) {
      var s = el('span', 'qz-chart-leg-i');
      s.appendChild(el('i', 'qz-chart-leg-dot ' + it[0]));
      s.appendChild(document.createTextNode(it[1]));
      leg.appendChild(s);
    });
    head.appendChild(leg);
    card.appendChild(head);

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

    var W = 420, H = 196;
    var padL = 32, padR = 34, padT = 18, padB = 30;
    var innerW = W - padL - padR;
    var innerH = H - padT - padB;
    var baseY = padT + innerH;
    var n = items.length;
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
        var acc = cw > 0 ? pct(num(it.correctDone, 0), cw) : accPct(it.accuracy);
        var py = baseY - (Math.max(0, Math.min(100, acc)) / 100) * innerH;
        lineCmds.push((penDown ? 'L' : 'M') + cx.toFixed(1) + ' ' + py.toFixed(1));
        penDown = true;
        dots.push('<circle cx="' + cx.toFixed(1) + '" cy="' + py.toFixed(1) + '" r="3" class="qz-acc-dot"/>');
      } else {
        penDown = false;
      }

      if ((j % 3 === 0 && j < n - 2) || j === n - 1) {
        var lbl = esc(String(pick(it, ['label', 'dayYmd'], '')));
        out.push('<text x="' + cx.toFixed(1) + '" y="' + (H - 8) + '" text-anchor="middle" class="qz-svg-lbl">' + lbl + '</text>');
      }
    }

    if (lineCmds.length > 1) {
      out.push('<path d="' + lineCmds.join(' ') + '" class="qz-acc-line"/>');
    }
    for (var k = 0; k < dots.length; k++) { out.push(dots[k]); }

    var wrap = el('div', 'qz-svg-wrap');
    wrap.innerHTML = '<svg class="qz-svg-chart" viewBox="0 0 ' + W + ' ' + H +
      '" role="img" aria-label="近 14 天学习趋势">' + out.join('') + '</svg>';
    card.appendChild(wrap);
    return card;
  }

  function buildForecastCard(items, plan) {
    var card = el('div', 'qz-card qz-chart-card');
    var list = items.length ? items : [
      { dayOffset: 0, label: '今日', dueCount: 0 },
      { dayOffset: 1, label: '明天', dueCount: 0 },
      { dayOffset: 2, label: '后天', dueCount: 0 },
      { dayOffset: 3, label: '第4天', dueCount: 0 },
      { dayOffset: 4, label: '第5天', dueCount: 0 },
      { dayOffset: 5, label: '第6天', dueCount: 0 },
      { dayOffset: 6, label: '第7天', dueCount: 0 }
    ];
    var sumDue = 0;
    var maxDue = 0;
    for (var i = 0; i < list.length; i++) {
      var c = num(list[i].dueCount, 0);
      sumDue += c;
      if (c > maxDue) { maxDue = c; }
    }

    var head = el('div', 'qz-chart-h');
    head.appendChild(el('h2', 'qz-h2', '未来 7 天复习负荷'));
    var subText = '未来 7 天共 ' + fmtNum(sumDue) + ' 题';
    if (plan && pick(plan, ['skipTomorrowOnFirstRight'], true) !== false) {
      subText += ' · 已开跳过明日';
    }
    head.appendChild(el('span', 'qz-chart-sub', subText));
    card.appendChild(head);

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
      '" role="img" aria-label="未来 7 天复习负荷预测">' + out.join('') + '</svg>';
    card.appendChild(wrap);
    return card;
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
      var acc = done > 0 ? pct(correct, done) : accPct(wn.accuracy);
      var tone = acc < 60 ? 'is-bad' : (acc < 80 ? 'is-warn' : 'is-ok');

      var btn = el('button', 'qz-weak-row');
      btn.type = 'button';

      var rowTop = el('div', 'qz-weak-top');
      rowTop.appendChild(el('span', 'qz-weak-t', String(pick(wn, ['title', 'name'], '未命名章节'))));
      if (wn.bankKey) { rowTop.appendChild(el('span', 'qz-badge', bankLabel(wn.bankKey))); }
      if (wrong > 0) { rowTop.appendChild(el('span', 'qz-badge is-bad', '错 ' + wrong)); }
      rowTop.appendChild(el('span', 'qz-weak-acc ' + tone, acc + '%'));
      btn.appendChild(rowTop);

      var barWrap = el('div', 'qz-weak-bar');
      var bar = el('div', 'qz-bar is-thin');
      var fill = el('i', tone === 'is-ok' ? '' : tone);
      fill.style.width = Math.max(4, acc) + '%';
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

  function richAdvice(text) {
    var lines = String(text == null ? '' : text).replace(/\r\n|\r/g, '\n').split('\n');
    var out = [];
    var inList = false;
    function inlineFmt(s) {
      return esc(s).replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
    }
    for (var i = 0; i < lines.length; i++) {
      var ln = lines[i].trim();
      if (!ln) {
        if (inList) { out.push('</ul>'); inList = false; }
        continue;
      }
      var m = ln.match(/^[-*]\s+(.+)$/);
      if (m) {
        if (!inList) { out.push('<ul>'); inList = true; }
        out.push('<li>' + inlineFmt(m[1]) + '</li>');
      } else {
        if (inList) { out.push('</ul>'); inList = false; }
        out.push('<p>' + inlineFmt(ln) + '</p>');
      }
    }
    if (inList) { out.push('</ul>'); }
    return out.join('');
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
    stats.appendChild(el('span', null, num(pick(it, ['doneCount', 'done'], 0), 0) + ' 题'));
    stats.appendChild(el('span', null,
      '正确率 ' + accPct(pick(it, ['accuracy', 'acc'], 0)) + '%'));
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
    stats.appendChild(el('span', null, num(pick(me, ['doneCount', 'done'], 0), 0) + ' 题'));
    stats.appendChild(el('span', null,
      '正确率 ' + accPct(pick(me, ['accuracy', 'acc'], 0)) + '%'));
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

  /* ── 18. 全站共享 AI 解析抽屉 ─────────────────────────────────────
     解析由服务端按题生成一次并全站共享，因此这里彻底关闭了追问：没有输入框、没有发送与
     中止键，抽屉底部只留一条只读说明。额度只花在第一次生成上，之后每个读者拿到的都是
     同一份缓存。桌面从右侧滑出，手机是底部半屏。 */

  var askNode = null;

  function ensureAsk() {
    if (askNode) { return askNode; }
    var drawer = el('div', 'qz-drawer qz-float');
    drawer.id = 'qz-ask';
    drawer.setAttribute('role', 'dialog');
    drawer.setAttribute('aria-label', 'AI 解题思路');

    var h = el('div', 'qz-drawer-h');
    h.appendChild(document.createTextNode('AI 解题思路'));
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

    var foot = el('div', 'qz-drawer-f is-readonly');
    foot.appendChild(el('span', 'qz-ask-foot-note',
      '全站共享解析 · 每题仅首次生成一次，已关闭追问窗口以节省额度'));
    drawer.appendChild(foot);

    document.body.appendChild(drawer);
    askNode = drawer;
    return drawer;
  }

  function closeAskNow() {
    S.ask.open = false;
    S.ask.busy = false;
    S.ask.qid = '';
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
    S.ask.busy = false;
    /* 抽屉实例被清理，下次打开任何一题都要重新拉取：留着 qid 会让同一个按钮
       第二次打开时对着一个空抽屉直接 return。 */
    S.ask.qid = '';
    setTimeout(function () {
      if (node.parentNode) { node.parentNode.removeChild(node); }
    }, 340);
  }

  /* markExplainCached 就地改按钮：首次生成成功后不该整条底栏重建，
     否则读者正在读的解析会跳一下。 */
  function markExplainCached(q, btn) {
    q.hasAiExplain = true;
    if (!btn) { return; }
    btn.textContent = '查看 AI 解析（已有）';
    btn.className = 'qz-btn is-sm is-soft is-cached';
  }

  function askMetaRow(r, target) {
    var row = target || el('div', 'qz-ask-meta');
    clear(row);
    if (r && r.verified) { row.appendChild(el('span', 'qz-badge is-ok', '已通过答案一致性自验证')); }
    row.appendChild(el('span', 'qz-badge',
      r && r.cached ? '全站共享缓存' : '首次生成已全站共享'));
    if (r && r.model) { row.appendChild(el('span', 'qz-dim', String(r.model))); }
    return row;
  }

  function paintExplain(q, btn, r) {
    var body = qs('#qz-ask-body');
    if (!body) { return; }
    clear(body);
    body.appendChild(askMetaRow(r));
    var ans = el('div', 'qz-ask-a qz-ask-fade');
    ans.innerHTML = richDoc(r && r.content);
    body.appendChild(ans);
    body.scrollTop = 0;
    markExplainCached(q, btn);
  }

  function explainFail(q, btn, err) {
    var body = qs('#qz-ask-body');
    if (!body) { return; }
    clear(body);
    body.appendChild(el('p', 'qz-dim',
      '解析没能生成：' + ((err && err.message) || '网络异常')));
    var retry = el('button', 'qz-btn is-sm is-soft', '重试');
    retry.type = 'button';
    on(retry, 'click', function () { loadExplain(q, btn, false); });
    body.appendChild(retry);
  }

  function explainCommitBoundary(text) {
    var idx = text.lastIndexOf('\n\n');
    if (idx >= 0) { return idx + 2; }
    var m = /\n(?!\s*[-*]\s|\s*#{1,4}\s|\s*>)/.exec(text);
    if (m) { return m.index + 1; }
    return -1;
  }

  function explainTailDisplay(s) {
    var t = String(s || '')
      .replace(/^[ \t]*#{1,4}[ \t]+/gm, '')
      .replace(/^[ \t]*[-*][ \t]+/gm, '')
      .replace(/^[ \t]*>[ \t]?/gm, '');
    return t.replace(/(^|\n)[ \t]*(?:#{1,4}|[-*>])$/, '$1');
  }

  function feedExplainAnswer(ans, st, raw) {
    var cut = explainCommitBoundary(raw);
    if (cut > st.committed) {
      var seg = raw.slice(st.committed, cut);
      if (seg.replace(/\s/g, '')) {
        var blk = el('span', 'qz-ask-blk');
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

  /* loadExplain 是唯一发请求的地方。cached 为 true 时先走 GET：已经生成过的题立刻渲染，
     不占生成等待；首次生成走 POST ?stream=1 的 SSE 思维链流，兼容 JSON 兜底。 */
  function loadExplain(q, btn, cached) {
    if (!q || !q.qid) { return; }
    var body = qs('#qz-ask-body');
    if (!body) { return; }
    clear(body);
    S.ask.busy = true;

    var qid = q.qid;
    function done(r) {
      S.ask.busy = false;
      if (S.ask.qid !== qid) { return; }
      if (r && r.cached && r.content) { paintExplain(q, btn, r); return; }
      if (cached) { loadExplain(q, btn, false); return; }
      paintExplain(q, btn, r || {});
    }
    function fail(err) {
      S.ask.busy = false;
      if (S.ask.qid !== qid) { return; }
      explainFail(q, btn, err);
    }
    if (cached) {
      var stage = el('div', 'qz-ask-stage');
      stage.appendChild(el('span', 'qz-dot'));
      stage.appendChild(el('span', 'qz-dot'));
      stage.appendChild(el('span', 'qz-dot'));
      stage.appendChild(document.createTextNode(' 正在读取全站共享解析…'));
      body.appendChild(stage);
      apiGet(API + '/questions/ai-explain?qid=' + encodeURIComponent(qid)).then(done).catch(fail);
      return;
    }

    var trace = el('div', 'qz-ask-trace');
    var sumBtn = el('button', 'qz-ask-trace-sum');
    sumBtn.type = 'button';
    sumBtn.setAttribute('aria-expanded', 'false');
    var sumIco = el('span', 'qz-ask-trace-ico');
    sumIco.innerHTML = svg('think');
    var sumTxt = el('span', 'qz-ask-trace-t', '提取题面与答案归因…');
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
    pushStep('think', '提取题面与答案归因…');

    fetch(API + '/questions/ai-explain?stream=1', {
      method: 'POST',
      credentials: 'same-origin',
      headers: {
        'Content-Type': 'application/json',
        'Accept': 'text/event-stream'
      },
      body: JSON.stringify({ qid: qid })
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
            var vtxt = String(ev.text || ev.stage || '正在执行答案一致性自验证…');
            sumTxt.textContent = vtxt;
            pushStep('shield', vtxt);
            return;
          }
          if (t === 'delta' || t === 'answer' || t === 'content') {
            var chunk = String(ev.text || ev.delta || '');
            if (chunk) {
              raw += chunk;
              feedExplainAnswer(ansBox, stream, raw);
            }
            return;
          }
          if (t === 'error') {
            throw new Error(ev.error || ev.message || '生成失败');
          }
          if (t === 'done') {
            gotDone = true;
            var respObj = (ev.response && typeof ev.response === 'object') ? ev.response
              : ((ev.data && typeof ev.data === 'object') ? ev.data : ev);
            var finalResp = {
              qid: pick(respObj, ['qid'], qid),
              content: String(pick(respObj, ['content'], raw) || raw),
              verified: !!pick(respObj, ['verified'], false),
              cached: !!pick(respObj, ['cached'], false),
              model: String(pick(respObj, ['model'], '') || '')
            };
            var doneLabel = finalResp.verified ? '已完成自验证' : '解析生成完成';
            sumTxt.textContent = doneLabel;
            pushStep(finalResp.verified ? 'shield' : 'check', doneLabel);
            finishSteps();
            askMetaRow(finalResp, metaBox);
            metaBox.hidden = false;
            ansBox.innerHTML = richDoc(finalResp.content);
            ansBox.className = 'qz-ask-a qz-ask-fade';
            markExplainCached(q, btn);
            S.ask.busy = false;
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
          S.ask.busy = false;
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
      return res.json().then(function (r) { done(r); });
    }).catch(fail);
  }

  function doOpenExplain(q, btn) {
    ensureAsk();
    raf2(function () { if (askNode) { askNode.classList.add('is-open'); } });
    S.ask.open = true;
    if (S.ask.qid === q.qid) { return; }
    S.ask.qid = q.qid;
    loadExplain(q, btn, !!q.hasAiExplain);
  }

  function openExplain(q, btn) {
    if (q.hasAiExplain) { doOpenExplain(q, btn); return; }
    guardAITip(function () { doOpenExplain(q, btn); });
  }

  /* ── 19. 键盘与手势 ────────────────────────────────────────────── */

  function clickLetter(letter) {
    var btn = qs('.qz-opt[data-letter="' + letter + '"]');
    if (btn && !btn.disabled) { btn.click(); }
  }

  function bindKeys() {
    document.addEventListener('keydown', function (e) {
      if (e.metaKey || e.ctrlKey || e.altKey) { return; }
      if (e.key === 'Escape') {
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
      if (!S.wb || !S.wb.list.length) { return; }
      if (!e.touches || e.touches.length !== 1) { return; }
      var t = e.target;
      if (isTyping(t)) { return; }
      if (t && t.closest && t.closest('.qz-sheetp,.qz-drawer,.qz-veil,.qz-scroll-x,.qz-tabs,.qz-imm-bar')) {
        return;
      }
      x0 = e.touches[0].clientX;
      y0 = e.touches[0].clientY;
      tracking = true;
    }, { passive: true });

    on(document, 'touchend', function (e) {
      if (!tracking) { return; }
      tracking = false;
      var t = e.changedTouches && e.changedTouches[0];
      if (!t) { return; }
      var dx = t.clientX - x0;
      var dy = t.clientY - y0;
      /* 阈值 60px 且水平位移必须大于垂直的两倍：竖着滑页面时不能顺手翻题。 */
      if (Math.abs(dx) < 60) { return; }
      if (Math.abs(dx) <= Math.abs(dy) * 2) { return; }
      if (!S.wb) { return; }
      if (dx < 0) { go(S.wb.idx + 1); } else { go(S.wb.idx - 1); }
    }, { passive: true });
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
})();
`

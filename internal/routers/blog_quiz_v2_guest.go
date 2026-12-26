package routers

// blogQuizV2GuestScript 是 /blog/quiz/guest 游客本地模式的独立前端适配脚本。
// 它在 blog_quiz_v2_script.go 之前加载，绝不 monkey-patch window.fetch，
// 仅挂接 window.__qzGuestFetch 与 window.__qzGuestBlocked 显式钩子，
// 并使用 IndexedDB（fns_quiz_guest_v1）在浏览器本机持久化刷题进度。
//
// 静态门禁约束（与 blog_quiz_v2_script.go / blog_quiz_v2_css.go 对齐）：
//   - 纯 ES5 语法，不含反引号、</script、emoji/符号区字符
//   - 不使用 style.fontSize、font-size:、rgba(、--line、#a4703c
//   - 注入样式的每一条 html.dark 选择器都配对 html:not(.light) 孪生规则
const blogQuizV2GuestScript = `
(function () {
  'use strict';

  var DB_NAME = 'fns_quiz_guest_v1';
  var DB_VERSION = 2;
  var QUIZ_API = '/api/blog/quiz';
  var GUEST_API = '/api/blog/quiz/guest';
  var MAX_BATCH = 100;
  var CUSTOM_BANK_MAX_QUESTIONS = 1000;
  var CUSTOM_BANK_PREFIX = 'c_local_';
  var DEFAULT_PLAN_ID = 'guest_default_kaoyan';
  var QTY_PRESETS = [10, 20, 30, 50, 100];
  var EXTRA_PRESETS = [5, 10, 15, 20];
  var SYNC_CHANNEL_NAME = 'ywd-quiz-guest-sync';

  var BLOCK_TITLE = '游客不可用高级功能';
  var BLOCK_MESSAGE = '游客不可用高级功能 — 如需 AI 错因解析、云端同步、划词批注与全题库，请联系站长获取身份令牌';
  var SEARCH_BLOCK_MESSAGE = '游客不可用全库搜索 — 如需跨全库关键词检索、AI 错因解析与云端同步，请联系站长获取身份令牌';
  var IDB_BLOCK_MESSAGE = '当前浏览器限制了本地存储，请使用系统浏览器（Safari / Chrome）打开';
  var UNSUPPORTED_FILE_MESSAGE = '游客本地模式仅支持 .json / .csv / .txt 文件或粘贴文本导入（不上服务器）';

  var FEATURE_LABELS = {
    'annotations': '划词批注',
    'ai-explain': 'AI 深度讲解',
    'ai-diagnosis': 'AI 错因分析',
    'ai-advice': 'AI 学习建议',
    'custom-bank': '自定义题库',
    'custom-banks': '自定义题库',
    'fojiao': '佛脚题库导入',
    'custom-bank-fojiao': '佛脚题库导入',
    'feedback': '题目纠错上报',
    'leaderboard': '排行榜',
    'export': '导出 Markdown',
    'exam': '模拟考场',
    'ramp-restart': '积压轻量重启',
    'weekly-smart': '智能七日课表',
    'backpressure': '智能降量提醒',
    'defer': '顺延溢出复习',
    'quota': '配额调整',
    'next-batch': '批次切换',
    'unlimited-batch': '批次切换',
    'preview-start': '起始点预览',
    'random': '随机抽题',
    'search': '全库关键词搜索',
    'bank': '非公开题库',
    'migrate-local': '旧错题本迁移'
  };

  /* 每次刷新网页最多弹 1 次居中受限弹窗，后续触发改用底部轻量 toast。 */
  var blockedModalShown = false;

  /* 预览缓存：仅存当前页面内存，避免重复解析，上限 8 条。 */
  var previewCache = {};
  var previewCacheOrder = [];

  var WHITELIST_BANK_LIST = [
    {
      bankKey: 'kaoyan',
      name: '考研考点分类题',
      subjectLabel: '学科',
      chapterLabel: '章节',
      questionCount: 2550
    },
    {
      bankKey: 'practitioner',
      name: '口腔执业医师考试题',
      subjectLabel: '学科',
      chapterLabel: '章节',
      questionCount: 26041
    }
  ];

  var WHITELIST_BANKS = {
    kaoyan: WHITELIST_BANK_LIST[0],
    practitioner: WHITELIST_BANK_LIST[1]
  };

  var idbState = {
    db: null,
    openPromise: null,
    failed: false,
    errorMsg: '',
    seeded: false,
    seedPromise: null
  };

  /* 内存工作区缓存与并发读去重：避免每次接口调用触发 7 表全量 getAll()。 */
  var workspaceCache = null;
  var workspaceIndexCache = null;
  var workspaceInflight = null;
  var workspaceCacheEpoch = 0;
  var syncChannel = null;
  var syncChannelInit = false;

  /* 内存元信息缓存：拉取题目列表或 eval 返回后暂存 bank/chapter/subject 名称，
     避免状态表缺省时丢失章节归属。 */
  var questionMetaCache = {};

  function hasOwn(obj, key) {
    return Object.prototype.hasOwnProperty.call(obj, key);
  }

  function str(v, fb) {
    if (v === undefined || v === null) { return fb === undefined ? '' : fb; }
    return String(v);
  }

  function num(v, fb) {
    var n = Number(v);
    return isFinite(n) ? n : (fb === undefined ? 0 : fb);
  }

  function arr(v) {
    return Array.isArray(v) ? v : [];
  }

  function cloneObj(src) {
    if (src === null || typeof src !== 'object') { return src; }
    if (Array.isArray(src)) {
      var outArr = [];
      for (var i = 0; i < src.length; i++) {
        outArr.push(cloneObj(src[i]));
      }
      return outArr;
    }
    var out = {};
    for (var k in src) {
      if (hasOwn(src, k)) {
        out[k] = cloneObj(src[k]);
      }
    }
    return out;
  }

  function nowSec() {
    return Math.floor(Date.now() / 1000);
  }

  function pad2(n) {
    var x = Math.floor(Math.abs(num(n, 0)));
    return x < 10 ? '0' + x : String(x);
  }

  /* 按学习日刷新小时折算 YYYY-MM-DD（默认 Asia/Shanghai UTC+8）。 */
  function getDayYmd(ms, refreshHour) {
    var rh = Math.max(0, Math.min(6, num(refreshHour, 2)));
    var ts = num(ms, Date.now());
    /* 先减去刷新小时，再按东八区（+08:00）取自然日。 */
    var shifted = ts - rh * 3600000 + 8 * 3600000;
    var d = new Date(shifted);
    return d.getUTCFullYear() + '-' + pad2(d.getUTCMonth() + 1) + '-' + pad2(d.getUTCDate());
  }

  function addDaysYmd(ymd, delta) {
    var parts = str(ymd, '').split('-');
    if (parts.length !== 3) {
      return getDayYmd(Date.now() + num(delta, 0) * 86400000, 2);
    }
    var utc = Date.UTC(num(parts[0], 2026), num(parts[1], 1) - 1, num(parts[2], 1), 12, 0, 0);
    var next = new Date(utc + num(delta, 0) * 86400000);
    return next.getUTCFullYear() + '-' + pad2(next.getUTCMonth() + 1) + '-' + pad2(next.getUTCDate());
  }

  function ymdLabel(ymd) {
    var parts = str(ymd, '').split('-');
    if (parts.length !== 3) { return str(ymd, ''); }
    return parts[1] + '/' + parts[2];
  }

  function dayStartSec(ymd, refreshHour) {
    var parts = str(ymd, '').split('-');
    if (parts.length !== 3) { return nowSec(); }
    var rh = Math.max(0, Math.min(6, num(refreshHour, 2)));
    var utcMs = Date.UTC(num(parts[0], 2026), num(parts[1], 1) - 1, num(parts[2], 1), 0, 0, 0);
    /* 东八区当日 refreshHour 点对应的 Unix 秒。 */
    return Math.floor((utcMs - 8 * 3600000 + rh * 3600000) / 1000);
  }

  function makeErr(msg, status, data) {
    var e = new Error(str(msg, '请求失败'));
    e.status = num(status, 0);
    if (data !== undefined) { e.data = data; }
    return e;
  }

  function parseQuery(qs) {
    var out = {};
    var raw = str(qs, '');
    if (raw.charAt(0) === '?') { raw = raw.slice(1); }
    if (!raw) { return out; }
    var pairs = raw.split('&');
    for (var i = 0; i < pairs.length; i++) {
      var seg = pairs[i];
      if (!seg) { continue; }
      var eq = seg.indexOf('=');
      var k = eq >= 0 ? seg.slice(0, eq) : seg;
      var v = eq >= 0 ? seg.slice(eq + 1) : '';
      try { k = decodeURIComponent(k.replace(/\+/g, ' ')); } catch (e0) {}
      try { v = decodeURIComponent(v.replace(/\+/g, ' ')); } catch (e1) {}
      out[k] = v;
    }
    return out;
  }

  function parseURL(rawPath) {
    var p = str(rawPath, '');
    var qIdx = p.indexOf('?');
    var hIdx = p.indexOf('#');
    if (hIdx >= 0 && (qIdx < 0 || hIdx < qIdx)) {
      p = p.slice(0, hIdx);
    } else if (hIdx >= 0) {
      p = p.slice(0, hIdx);
    }
    var pathname = p;
    var queryStr = '';
    qIdx = p.indexOf('?');
    if (qIdx >= 0) {
      pathname = p.slice(0, qIdx);
      queryStr = p.slice(qIdx + 1);
    }
    /* 兼容完整 URL（含协议与主机名）。 */
    var schemeIdx = pathname.indexOf('://');
    if (schemeIdx >= 0) {
      var slashIdx = pathname.indexOf('/', schemeIdx + 3);
      pathname = slashIdx >= 0 ? pathname.slice(slashIdx) : '/';
    }
    return { pathname: pathname, query: parseQuery(queryStr) };
  }

  function splitCsv(v) {
    var s = str(v, '').trim();
    if (!s) { return []; }
    var parts = s.split(',');
    var out = [];
    for (var i = 0; i < parts.length; i++) {
      var item = parts[i].trim();
      if (item) { out.push(item); }
    }
    return out;
  }

  function buildQuery(obj) {
    var parts = [];
    for (var k in obj) {
      if (!hasOwn(obj, k)) { continue; }
      var v = obj[k];
      if (v === undefined || v === null || v === '') { continue; }
      parts.push(encodeURIComponent(k) + '=' + encodeURIComponent(String(v)));
    }
    return parts.join('&');
  }

  function featureLabel(feature) {
    var k = str(feature, '').trim();
    if (k && hasOwn(FEATURE_LABELS, k)) {
      return FEATURE_LABELS[k];
    }
    return '该高级功能';
  }

  function isWhitelistBank(bankKey) {
    return hasOwn(WHITELIST_BANKS, str(bankKey, ''));
  }

  function isCustomBankKey(bankKey) {
    return str(bankKey, '').indexOf(CUSTOM_BANK_PREFIX) === 0;
  }

  function isCustomQuestionId(qid) {
    var s = str(qid, '');
    return s.indexOf('cq_' + CUSTOM_BANK_PREFIX) === 0 || s.indexOf(CUSTOM_BANK_PREFIX) === 0;
  }

  function isAllowedBank(bankKey) {
    return isWhitelistBank(bankKey) || isCustomBankKey(bankKey);
  }

  function customQuotaExceededMessage(used) {
    var u = Math.max(0, Math.round(num(used, 0)));
    var rem = Math.max(0, CUSTOM_BANK_MAX_QUESTIONS - u);
    return '游客本地自定义题库累计上限 1,000 题，当前已存 ' + u + ' 题，本次最多还可导入 ' + rem + ' 题';
  }

  function buildCustomQuota(used) {
    var u = Math.max(0, Math.round(num(used, 0)));
    return {
      used: u,
      limit: CUSTOM_BANK_MAX_QUESTIONS,
      remaining: Math.max(0, CUSTOM_BANK_MAX_QUESTIONS - u)
    };
  }

  function normalizeQty(v, fb) {
    var n = num(v, fb === undefined ? 20 : fb);
    var best = QTY_PRESETS[0];
    var bestDiff = Math.abs(n - best);
    for (var i = 1; i < QTY_PRESETS.length; i++) {
      var diff = Math.abs(n - QTY_PRESETS[i]);
      if (diff < bestDiff) {
        best = QTY_PRESETS[i];
        bestDiff = diff;
      }
    }
    return best;
  }

  function normalizeExtraSize(v) {
    var n = num(v, 10);
    for (var i = 0; i < EXTRA_PRESETS.length; i++) {
      if (EXTRA_PRESETS[i] === n) { return n; }
    }
    if (n <= 7) { return 5; }
    if (n <= 12) { return 10; }
    if (n <= 17) { return 15; }
    return 20;
  }

  function defaultPrefs() {
    return {
      autoNext: false,
      autoNextDelayMs: 600,
      autoExpandExplain: true,
      autoScrollToExplain: true,
      shuffleOptions: false,
      fontSize: 'md',
      reciteDefault: false,
      activePlanId: DEFAULT_PLAN_ID,
      themeHint: 'system',
      nickname: '游客',
      refreshHour: 2,
      masterStreakAfterWrong: 4,
      rTarget: 0.90,
      fuzzEnabled: true,
      shuffleFlashback: true,
      timezone: 'Asia/Shanghai',
      quickSlashEnabled: false,
      extraGroupSize: 10,
      expSimDedupEnabled: false,
      expSimDedupThreshold: 0.85
    };
  }

  function normalizePrefs(raw) {
    var base = defaultPrefs();
    var p = raw && typeof raw === 'object' ? raw : {};
    if (hasOwn(p, 'autoNext')) { base.autoNext = !!p.autoNext; }
    if (hasOwn(p, 'autoNextDelayMs')) {
      var dm = num(p.autoNextDelayMs, 600);
      base.autoNextDelayMs = dm <= 0 ? 0 : Math.max(200, Math.min(5000, Math.round(dm)));
    }
    if (hasOwn(p, 'autoExpandExplain')) { base.autoExpandExplain = p.autoExpandExplain !== false; }
    if (hasOwn(p, 'autoScrollToExplain')) { base.autoScrollToExplain = p.autoScrollToExplain !== false; }
    if (hasOwn(p, 'shuffleOptions')) { base.shuffleOptions = !!p.shuffleOptions; }
    if (p.fontSize === 'sm' || p.fontSize === 'md' || p.fontSize === 'lg') { base.fontSize = p.fontSize; }
    if (hasOwn(p, 'reciteDefault')) { base.reciteDefault = !!p.reciteDefault; }
    if (hasOwn(p, 'activePlanId') && p.activePlanId !== undefined) { base.activePlanId = str(p.activePlanId, ''); }
    if (p.themeHint === 'light' || p.themeHint === 'dark' || p.themeHint === 'system') { base.themeHint = p.themeHint; }
    if (hasOwn(p, 'nickname')) { base.nickname = str(p.nickname, '游客'); }
    if (hasOwn(p, 'refreshHour')) {
      base.refreshHour = Math.max(0, Math.min(6, Math.round(num(p.refreshHour, 2))));
    }
    if (hasOwn(p, 'masterStreakAfterWrong')) {
      var ms = Math.round(num(p.masterStreakAfterWrong, 4));
      base.masterStreakAfterWrong = ms <= 0 ? 4 : Math.max(2, Math.min(10, ms));
    }
    if (hasOwn(p, 'rTarget')) {
      var rt = num(p.rTarget, 0.90);
      base.rTarget = rt <= 0 ? 0.90 : Math.max(0.80, Math.min(0.95, rt));
    }
    if (hasOwn(p, 'fuzzEnabled')) { base.fuzzEnabled = p.fuzzEnabled !== false; }
    if (hasOwn(p, 'shuffleFlashback')) { base.shuffleFlashback = p.shuffleFlashback !== false; }
    if (hasOwn(p, 'timezone') && str(p.timezone, '').trim()) { base.timezone = str(p.timezone, 'Asia/Shanghai').trim(); }
    if (hasOwn(p, 'quickSlashEnabled')) { base.quickSlashEnabled = !!p.quickSlashEnabled; }
    if (hasOwn(p, 'extraGroupSize')) { base.extraGroupSize = normalizeExtraSize(p.extraGroupSize); }
    if (hasOwn(p, 'expSimDedupEnabled')) { base.expSimDedupEnabled = !!p.expSimDedupEnabled; }
    if (hasOwn(p, 'expSimDedupThreshold')) {
      var th = num(p.expSimDedupThreshold, 0.85);
      base.expSimDedupThreshold = Math.max(0.70, Math.min(0.98, th));
    }
    return base;
  }

  function defaultPlan() {
    var ts = nowSec();
    return {
      planId: DEFAULT_PLAN_ID,
      name: '考研考点体验计划',
      scope: { banks: ['kaoyan'], subjects: [], chapters: [] },
      qModes: [],
      typeStrs: [],
      dailyNew: 20,
      dailyReview: 20,
      skipTomorrowOnFirstRight: false,
      isActive: true,
      scheduleMode: 'balanced',
      batchSize: 20,
      reviewInterleave: 'grouped',
      subjectOrder: [],
      deadlineAt: 0,
      quotaMode: 'fixed',
      batchTarget: 0,
      unlimitedBatchSeq: 0,
      drawMode: 'order',
      startPoints: {},
      weeklySmartEnabled: false,
      weeklyWeights: [],
      weeklyQuotas: [],
      weeklyManual: false,
      createdAt: ts,
      updatedAt: ts
    };
  }

  function emptyState(qid) {
    return {
      qid: str(qid, ''),
      status: 0,
      lastChoice: '',
      lastCorrect: false,
      attemptCount: 0,
      wrongCount: 0,
      streakCorrect: 0,
      dontKnowCount: 0,
      partialCount: 0,
      guessedCount: 0,
      directMasterCount: 0,
      isWrongBook: false,
      isFavorite: false,
      noteText: '',
      updatedAt: 0,
      bestStreak: 0,
      cleanStreak: 0,
      lastCleanAt: 0,
      isDup: 0,
      dupOf: '',
      bank: '',
      chapter: '',
      subject: '',
      subjectName: '',
      chapterName: ''
    };
  }

  function emptyDailyLog(dayYmd) {
    return {
      dayYmd: str(dayYmd, getDayYmd(Date.now(), 2)),
      newDone: 0,
      reviewDone: 0,
      correctDone: 0,
      wrongDone: 0,
      newQids: [],
      reviewQids: []
    };
  }

  function normLog(raw, dayYmd) {
    var base = emptyDailyLog(dayYmd || (raw && raw.dayYmd));
    if (!raw || typeof raw !== 'object') { return base; }
    base.newQids = dedupeStrings(arr(raw.newQids));
    base.reviewQids = dedupeStrings(arr(raw.reviewQids));
    base.newDone = Math.max(num(raw.newDone, 0), base.newQids.length);
    base.reviewDone = Math.max(num(raw.reviewDone, 0), base.reviewQids.length);
    base.correctDone = Math.max(0, num(raw.correctDone, 0));
    base.wrongDone = Math.max(0, num(raw.wrongDone, 0));
    return base;
  }

  function dedupeStrings(list) {
    var out = [];
    var seen = {};
    for (var i = 0; i < list.length; i++) {
      var s = str(list[i], '').trim();
      if (!s || seen[s]) { continue; }
      seen[s] = true;
      out.push(s);
    }
    return out;
  }

  function hasString(list, target) {
    for (var i = 0; i < list.length; i++) {
      if (str(list[i], '') === target) { return true; }
    }
    return false;
  }

  function unionCount(a, b) {
    var seen = {};
    var n = 0;
    var i;
    var aa = arr(a);
    var bb = arr(b);
    for (i = 0; i < aa.length; i++) {
      var ka = str(aa[i], '');
      if (ka && !seen[ka]) { seen[ka] = true; n++; }
    }
    for (i = 0; i < bb.length; i++) {
      var kb = str(bb[i], '');
      if (kb && !seen[kb]) { seen[kb] = true; n++; }
    }
    return n;
  }

  function cacheQuestionMeta(q) {
    if (!q || !q.qid) { return; }
    var qid = str(q.qid, '');
    var prev = questionMetaCache[qid] || {};
    questionMetaCache[qid] = {
      bank: str(q.bankKey || q.bank || prev.bank, ''),
      subject: str(q.subjectId || q.subject || prev.subject, ''),
      chapter: str(q.chapterId || q.chapter || prev.chapter, ''),
      subjectName: str(q.subjectName || prev.subjectName, ''),
      chapterName: str(q.chapterName || prev.chapterName, '')
    };
  }

  function attachMeta(rec, qid, extra, fallbackA, fallbackB) {
    if (!rec || typeof rec !== 'object') { return rec; }
    var cached = questionMetaCache[str(qid, '')] || {};
    var ex = extra || {};
    var fa = fallbackA || {};
    var fb = fallbackB || {};
    var bank = str(ex.bank || ex.bankKey || rec.bank || rec.bankKey || cached.bank || fa.bank || fa.bankKey || fb.bank || fb.bankKey, '');
    var subject = str(ex.subject || ex.subjectId || rec.subject || rec.subjectId || cached.subject || fa.subject || fa.subjectId || fb.subject || fb.subjectId, '');
    var chapter = str(ex.chapter || ex.chapterId || rec.chapter || rec.chapterId || cached.chapter || fa.chapter || fa.chapterId || fb.chapter || fb.chapterId, '');
    var subjectName = str(ex.subjectName || rec.subjectName || cached.subjectName || fa.subjectName || fb.subjectName, '');
    var chapterName = str(ex.chapterName || rec.chapterName || cached.chapterName || fa.chapterName || fb.chapterName, '');
    rec.bank = bank;
    rec.subject = subject;
    rec.chapter = chapter;
    rec.subjectName = subjectName;
    rec.chapterName = chapterName;
    if (bank || subject || chapter || subjectName || chapterName) {
      questionMetaCache[str(qid, '')] = {
        bank: bank,
        subject: subject,
        chapter: chapter,
        subjectName: subjectName,
        chapterName: chapterName
      };
    }
    return rec;
  }

  function normQuestionDTO(raw, stateRec, cardRec) {
    var q = cloneObj(raw || {});
    q.qid = str(q.qid, '');
    q.options = arr(q.options);
    q.dupSchools = arr(q.dupSchools);
    cacheQuestionMeta(q);
    if (stateRec) {
      q.userState = cloneObj(stateRec);
      if (stateRec.isDup !== undefined) { q.isDup = num(stateRec.isDup, 0); }
    }
    if (cardRec) {
      q.srs = cloneObj(cardRec);
    }
    return q;
  }

  /* -- 1. 原生 fetch 通道（绝不 monkey-patch window.fetch） --------- */

  function realFetch(url, opt) {
    var fn = (typeof window !== 'undefined' && typeof window.fetch === 'function')
      ? window.fetch
      : (typeof fetch === 'function' ? fetch : null);
    if (!fn) {
      return Promise.reject(makeErr('当前环境不支持网络请求', 0));
    }
    return fn.call(typeof window !== 'undefined' ? window : undefined, url, opt);
  }

  function guestBackend(method, subPath, body, hooks) {
    var opt = { method: method, credentials: 'same-origin', headers: {} };
    if (body !== undefined && body !== null) {
      opt.headers['Content-Type'] = 'application/json';
      opt.body = JSON.stringify(body);
    }
    if (hooks && hooks.signal) {
      opt.signal = hooks.signal;
    }
    return realFetch(GUEST_API + subPath, opt).then(function (res) {
      var ct = '';
      if (res && res.headers && typeof res.headers.get === 'function') {
        ct = str(res.headers.get('content-type'), '');
      }
      var isJson = ct.indexOf('application/json') >= 0 || !ct;
      if (isJson && res && typeof res.json === 'function') {
        return res.json().then(function (data) {
          if (!res.ok) {
            throw makeErr((data && (data.error || data.message)) || ('HTTP ' + res.status), res.status, data);
          }
          if (data && Array.isArray(data.questions)) {
            for (var i = 0; i < data.questions.length; i++) {
              cacheQuestionMeta(data.questions[i]);
            }
          }
          return data;
        });
      }
      if (!res || !res.ok) {
        throw makeErr('HTTP ' + (res ? res.status : 0), res ? res.status : 0);
      }
      return typeof res.text === 'function' ? res.text() : {};
    });
  }

  function fetchCardsBatch(qids) {
    var list = dedupeStrings(arr(qids));
    if (!list.length) { return Promise.resolve([]); }
    var chunks = [];
    for (var i = 0; i < list.length; i += MAX_BATCH) {
      chunks.push(list.slice(i, i + MAX_BATCH));
    }
    var collected = [];
    var idx = 0;
    function next() {
      if (idx >= chunks.length) { return Promise.resolve(collected); }
      var part = chunks[idx++];
      return guestBackend('POST', '/cards-fetch', { qids: part }).then(function (r) {
        var qs = arr(r && r.questions);
        for (var j = 0; j < qs.length; j++) {
          collected.push(qs[j]);
        }
        return next();
      });
    }
    return next();
  }

  /* -- 2. IndexedDB 引擎（事务绝不跨 await） ------------------------ */

  function openDB() {
    if (idbState.db) { return Promise.resolve(idbState.db); }
    if (idbState.failed) { return Promise.reject(makeErr(IDB_BLOCK_MESSAGE, 503, { idbBlocked: true })); }
    if (idbState.openPromise) { return idbState.openPromise; }

    var factory = (typeof window !== 'undefined' && window.indexedDB)
      ? window.indexedDB
      : (typeof indexedDB !== 'undefined' ? indexedDB : null);

    if (!factory || typeof factory.open !== 'function') {
      idbState.failed = true;
      idbState.errorMsg = IDB_BLOCK_MESSAGE;
      mountIdbErrorCard();
      return Promise.reject(makeErr(IDB_BLOCK_MESSAGE, 503, { idbBlocked: true }));
    }

    idbState.openPromise = new Promise(function (resolve, reject) {
      var req;
      try {
        req = factory.open(DB_NAME, DB_VERSION);
      } catch (err) {
        idbState.failed = true;
        idbState.errorMsg = IDB_BLOCK_MESSAGE;
        mountIdbErrorCard();
        reject(makeErr(IDB_BLOCK_MESSAGE, 503, { idbBlocked: true, cause: str(err && err.message, '') }));
        return;
      }

      if (!req) {
        idbState.failed = true;
        idbState.errorMsg = IDB_BLOCK_MESSAGE;
        mountIdbErrorCard();
        reject(makeErr(IDB_BLOCK_MESSAGE, 503, { idbBlocked: true }));
        return;
      }

      req.onupgradeneeded = function (ev) {
        var db = (ev && ev.target && ev.target.result) || req.result;
        if (!db) { return; }
        var stores = [
          { name: 'cards', keyPath: 'qid' },
          { name: 'states', keyPath: 'qid' },
          { name: 'daily_logs', keyPath: 'dayYmd' },
          { name: 'cursors', keyPath: 'key' },
          { name: 'meta', keyPath: 'key' },
          { name: 'custom_banks', keyPath: 'bankKey' },
          { name: 'custom_questions', keyPath: 'qid', index: { name: 'by_bank', keyPath: 'bankKey' } }
        ];
        for (var i = 0; i < stores.length; i++) {
          var s = stores[i];
          var storeObj = null;
          if (!db.objectStoreNames || !db.objectStoreNames.contains || !db.objectStoreNames.contains(s.name)) {
            storeObj = db.createObjectStore(s.name, { keyPath: s.keyPath });
          } else if (s.index && req.transaction && typeof req.transaction.objectStore === 'function') {
            try { storeObj = req.transaction.objectStore(s.name); } catch (e0) { storeObj = null; }
          }
          if (s.index && storeObj && typeof storeObj.createIndex === 'function') {
            var hasIdx = storeObj.indexNames && typeof storeObj.indexNames.contains === 'function'
              && storeObj.indexNames.contains(s.index.name);
            if (!hasIdx) {
              try { storeObj.createIndex(s.index.name, s.index.keyPath, { unique: false }); } catch (e1) {}
            }
          }
        }
      };

      req.onsuccess = function (ev) {
        var db = (ev && ev.target && ev.target.result) || req.result;
        if (!db) {
          idbState.failed = true;
          idbState.errorMsg = IDB_BLOCK_MESSAGE;
          mountIdbErrorCard();
          reject(makeErr(IDB_BLOCK_MESSAGE, 503, { idbBlocked: true }));
          return;
        }
        idbState.db = db;
        resolve(db);
      };

      req.onerror = function () {
        idbState.failed = true;
        idbState.errorMsg = IDB_BLOCK_MESSAGE;
        mountIdbErrorCard();
        reject(makeErr(IDB_BLOCK_MESSAGE, 503, { idbBlocked: true }));
      };

      req.onblocked = function () {
        idbState.failed = true;
        idbState.errorMsg = IDB_BLOCK_MESSAGE;
        mountIdbErrorCard();
        reject(makeErr(IDB_BLOCK_MESSAGE, 503, { idbBlocked: true }));
      };
    });

    return idbState.openPromise;
  }

  function idbReadAllFromStore(store, cb) {
    if (typeof store.getAll === 'function') {
      var r = store.getAll();
      r.onsuccess = function () { cb(null, arr(r.result)); };
      r.onerror = function () { cb(r.error || makeErr('IDB 读取失败', 500)); };
      return;
    }
    var out = [];
    var curReq = store.openCursor();
    curReq.onsuccess = function (ev) {
      var cur = (ev && ev.target && ev.target.result) || curReq.result;
      if (cur) {
        out.push(cur.value);
        cur.continue();
      } else {
        cb(null, out);
      }
    };
    curReq.onerror = function () { cb(curReq.error || makeErr('IDB 游标读取失败', 500)); };
  }

  function idbGet(storeName, key) {
    return openDB().then(function (db) {
      return new Promise(function (resolve, reject) {
        var tx;
        try { tx = db.transaction([storeName], 'readonly'); }
        catch (err) { reject(err); return; }
        var r = tx.objectStore(storeName).get(key);
        r.onsuccess = function () { resolve(r.result === undefined ? null : r.result); };
        r.onerror = function () { reject(r.error || makeErr('IDB 读取失败', 500)); };
        tx.onerror = function () { reject(tx.error || makeErr('IDB 事务失败', 500)); };
      });
    });
  }

  function idbGetAll(storeName) {
    return openDB().then(function (db) {
      return new Promise(function (resolve, reject) {
        var tx;
        try { tx = db.transaction([storeName], 'readonly'); }
        catch (err) { reject(err); return; }
        idbReadAllFromStore(tx.objectStore(storeName), function (err, rows) {
          if (err) { reject(err); return; }
          resolve(rows);
        });
      });
    });
  }

  function idbPut(storeName, value) {
    return openDB().then(function (db) {
      return new Promise(function (resolve, reject) {
        var tx;
        try { tx = db.transaction([storeName], 'readwrite'); }
        catch (err) { reject(err); return; }
        var doneVal = value;
        tx.objectStore(storeName).put(value);
        tx.oncomplete = function () { resolve(doneVal); };
        tx.onerror = function () { reject(tx.error || makeErr('IDB 写入失败', 500)); };
        tx.onabort = function () { reject(tx.error || makeErr('IDB 事务中止', 500)); };
      });
    });
  }

  function idbTx(storeNames, mode, worker) {
    return openDB().then(function (db) {
      return new Promise(function (resolve, reject) {
        var tx;
        try { tx = db.transaction(storeNames, mode); }
        catch (err) { reject(err); return; }
        var settled = false;
        var outValue;
        function fail(err) {
          if (settled) { return; }
          settled = true;
          reject(err || makeErr('IDB 事务失败', 500));
        }
        tx.oncomplete = function () {
          if (settled) { return; }
          settled = true;
          resolve(outValue);
        };
        tx.onerror = function () { fail(tx.error); };
        tx.onabort = function () { fail(tx.error || makeErr('IDB 事务中止', 500)); };
        try {
          worker(tx, function (val) { outValue = val; }, fail);
        } catch (err2) {
          try { tx.abort(); } catch (e0) {}
          fail(err2);
        }
      });
    });
  }

  function metaGet(key, fallback) {
    return idbGet('meta', key).then(function (row) {
      if (!row || !hasOwn(row, 'value')) { return fallback; }
      return row.value;
    });
  }

  function metaSet(key, value) {
    return runWritePut('meta', { key: key, value: value }).then(function (res) {
      bumpWorkspaceWriteVersion();
      cacheSetMeta(key, value);
      broadcastWorkspaceInvalidate();
      return res;
    });
  }

  function ensureSeeded() {
    if (idbState.seeded) { return Promise.resolve(); }
    if (idbState.seedPromise) { return idbState.seedPromise; }
    idbState.seedPromise = runWriteTx(['meta'], function (tx, setResult, fail) {
      var store = tx.objectStore('meta');
      var rPrefs = store.get('prefs');
      var rPlans = store.get('plans');
      var done = 0;
      var prefsRow = null;
      var plansRow = null;
      function finish() {
        done++;
        if (done < 2) { return; }
        if (!prefsRow || !hasOwn(prefsRow, 'value')) {
          store.put({ key: 'prefs', value: defaultPrefs() });
        }
        if (!plansRow || !hasOwn(plansRow, 'value') || !Array.isArray(plansRow.value) || !plansRow.value.length) {
          store.put({ key: 'plans', value: [defaultPlan()] });
        }
        setResult(true);
      }
      rPrefs.onsuccess = function () { prefsRow = rPrefs.result || null; finish(); };
      rPrefs.onerror = function () { fail(rPrefs.error); };
      rPlans.onsuccess = function () { plansRow = rPlans.result || null; finish(); };
      rPlans.onerror = function () { fail(rPlans.error); };
    }).then(function () {
      idbState.seeded = true;
      idbState.seedPromise = null;
    }, function (err) {
      idbState.seedPromise = null;
      throw err;
    });
    return idbState.seedPromise;
  }

  function readWorkspace() {
    if (workspaceCache) { return Promise.resolve(workspaceCache); }
    if (workspaceInflight) { return workspaceInflight; }
    var epoch = workspaceCacheEpoch;
    var p = ensureSeeded().then(function () {
      return idbTx(['cards', 'states', 'daily_logs', 'cursors', 'meta', 'custom_banks', 'custom_questions'], 'readonly', function (tx, setResult, fail) {
        var data = {
          cards: [],
          states: [],
          dailyLogs: [],
          cursors: [],
          customBanks: [],
          customQuestions: [],
          prefs: defaultPrefs(),
          plans: [],
          ackWarning: false
        };
        var left = 7;
        function step() {
          left--;
          if (left === 0) {
            data.prefs = normalizePrefs(data.prefs);
            if (!Array.isArray(data.plans) || !data.plans.length) {
              data.plans = [defaultPlan()];
            }
            setResult(data);
          }
        }
        idbReadAllFromStore(tx.objectStore('cards'), function (e, rows) {
          if (e) { fail(e); return; }
          data.cards = rows;
          step();
        });
        idbReadAllFromStore(tx.objectStore('states'), function (e, rows) {
          if (e) { fail(e); return; }
          data.states = rows;
          step();
        });
        idbReadAllFromStore(tx.objectStore('daily_logs'), function (e, rows) {
          if (e) { fail(e); return; }
          data.dailyLogs = rows;
          step();
        });
        idbReadAllFromStore(tx.objectStore('cursors'), function (e, rows) {
          if (e) { fail(e); return; }
          data.cursors = rows;
          step();
        });
        idbReadAllFromStore(tx.objectStore('custom_banks'), function (e, rows) {
          if (e) { fail(e); return; }
          data.customBanks = rows;
          step();
        });
        idbReadAllFromStore(tx.objectStore('custom_questions'), function (e, rows) {
          if (e) { fail(e); return; }
          data.customQuestions = rows;
          step();
        });
        idbReadAllFromStore(tx.objectStore('meta'), function (e, rows) {
          if (e) { fail(e); return; }
          for (var i = 0; i < rows.length; i++) {
            var r = rows[i];
            if (!r) { continue; }
            if (r.key === 'prefs') { data.prefs = r.value; }
            else if (r.key === 'plans') { data.plans = arr(r.value); }
            else if (r.key === 'ackWarning') { data.ackWarning = r.value === true; }
          }
          step();
        });
      });
    }).then(function (data) {
      if (epoch === workspaceCacheEpoch && !workspaceCache) {
        workspaceCache = data;
      }
      if (workspaceInflight === p) { workspaceInflight = null; }
      if (workspaceCache && epoch !== workspaceCacheEpoch) {
        return workspaceCache;
      }
      return data;
    }, function (err) {
      if (workspaceInflight === p) { workspaceInflight = null; }
      throw err;
    });
    workspaceInflight = p;
    return p;
  }

  function indexByKey(list, keyName) {
    var map = {};
    var rows = arr(list);
    for (var i = 0; i < rows.length; i++) {
      var r = rows[i];
      if (!r) { continue; }
      var k = str(r[keyName], '');
      if (k) { map[k] = r; }
    }
    return map;
  }

  /* -- 2.5 工作区内存缓存、跨标签页同步与写入一致性 --------------- */

  function invalidateWorkspaceCache() {
    workspaceCacheEpoch++;
    workspaceCache = null;
    workspaceIndexCache = null;
    workspaceInflight = null;
  }

  function bumpWorkspaceWriteVersion() {
    workspaceCacheEpoch++;
    workspaceInflight = null;
  }

  function getWorkspaceIndexes(ws) {
    if (!ws || typeof ws !== 'object') { return null; }
    if (workspaceCache && ws === workspaceCache && workspaceIndexCache) {
      return workspaceIndexCache;
    }
    var idx = {
      cardsMap: indexByKey(ws.cards, 'qid'),
      statesMap: indexByKey(ws.states, 'qid'),
      logsMap: indexByKey(ws.dailyLogs, 'dayYmd'),
      cursorsMap: indexByKey(ws.cursors, 'key'),
      customBanksMap: indexByKey(ws.customBanks, 'bankKey'),
      customQMap: indexByKey(ws.customQuestions, 'qid')
    };
    if (workspaceCache && ws === workspaceCache) {
      workspaceIndexCache = idx;
    }
    return idx;
  }

  function getSyncChannel() {
    if (syncChannelInit) { return syncChannel; }
    syncChannelInit = true;
    try {
      var BC = (typeof window !== 'undefined' && typeof window.BroadcastChannel === 'function')
        ? window.BroadcastChannel
        : (typeof BroadcastChannel === 'function' ? BroadcastChannel : null);
      if (BC) {
        syncChannel = new BC(SYNC_CHANNEL_NAME);
        var onSyncMsg = function (ev) {
          if (ev && ev.data && ev.data.type === 'invalidate') {
            invalidateWorkspaceCache();
          }
        };
        if (syncChannel && typeof syncChannel.addEventListener === 'function') {
          syncChannel.addEventListener('message', onSyncMsg);
        } else if (syncChannel) {
          syncChannel.onmessage = onSyncMsg;
        }
      }
    } catch (e0) {
      syncChannel = null;
    }
    return syncChannel;
  }

  function broadcastWorkspaceInvalidate() {
    try {
      var ch = getSyncChannel();
      if (ch && typeof ch.postMessage === 'function') {
        ch.postMessage({ type: 'invalidate', ts: Date.now() });
      }
    } catch (e1) {}
  }

  function cacheUpsert(listName, keyName, row) {
    if (!workspaceCache || !row) { return; }
    var list = arr(workspaceCache[listName]);
    var k = str(row[keyName], '');
    if (!k) { return; }
    var found = -1;
    for (var i = 0; i < list.length; i++) {
      if (list[i] && str(list[i][keyName], '') === k) { found = i; break; }
    }
    var copy = cloneObj(row);
    if (found >= 0) { list[found] = copy; }
    else { list.push(copy); }
    workspaceCache[listName] = list;
    workspaceIndexCache = null;
  }

  function cacheDelete(listName, keyName, key) {
    if (!workspaceCache) { return; }
    var list = arr(workspaceCache[listName]);
    var k = str(key, '');
    var next = [];
    for (var i = 0; i < list.length; i++) {
      if (list[i] && str(list[i][keyName], '') === k) { continue; }
      next.push(list[i]);
    }
    workspaceCache[listName] = next;
    workspaceIndexCache = null;
  }

  function cacheSetMeta(key, value) {
    if (!workspaceCache) { return; }
    if (key === 'prefs') { workspaceCache.prefs = cloneObj(value); }
    else if (key === 'plans') { workspaceCache.plans = cloneObj(arr(value)); }
    else if (key === 'ackWarning') { workspaceCache.ackWarning = value === true; }
    workspaceIndexCache = null;
  }

  function runWritePut(storeName, value) {
    return idbPut(storeName, value).then(function (res) {
      return res;
    }, function (err) {
      invalidateWorkspaceCache();
      throw err;
    });
  }

  function runWriteTx(storeNames, worker) {
    return idbTx(storeNames, 'readwrite', worker).then(function (res) {
      return res;
    }, function (err) {
      invalidateWorkspaceCache();
      throw err;
    });
  }

  /* -- 3. 导出 / 导入 / 清空 ---------------------------------------- */

  function exportData() {
    return readWorkspace().then(function (ws) {
      return {
        version: 1,
        exportedAt: new Date().toISOString(),
        cards: cloneObj(ws.cards),
        states: cloneObj(ws.states),
        plans: cloneObj(ws.plans),
        prefs: cloneObj(ws.prefs),
        dailyLogs: cloneObj(ws.dailyLogs),
        customBanks: cloneObj(ws.customBanks),
        customQuestions: cloneObj(ws.customQuestions)
      };
    });
  }

  function importData(payload) {
    if (!payload || typeof payload !== 'object') {
      return Promise.reject(makeErr('导入文件格式无效', 400));
    }
    var cards = arr(payload.cards);
    var states = arr(payload.states);
    var plans = arr(payload.plans);
    var dailyLogs = arr(payload.dailyLogs);
    var customBanks = arr(payload.customBanks);
    var customQuestions = arr(payload.customQuestions);
    var prefs = payload.prefs && typeof payload.prefs === 'object' ? normalizePrefs(payload.prefs) : null;
    if (!cards.length && !states.length && !plans.length && !dailyLogs.length &&
        !customBanks.length && !customQuestions.length && !prefs && num(payload.version, 0) !== 1) {
      return Promise.reject(makeErr('未识别到有效的备份数据', 400));
    }
    var validCustomQs = [];
    var ci;
    for (ci = 0; ci < customQuestions.length; ci++) {
      if (customQuestions[ci] && customQuestions[ci].qid && customQuestions[ci].bankKey) {
        validCustomQs.push(customQuestions[ci]);
      }
    }
    if (validCustomQs.length > CUSTOM_BANK_MAX_QUESTIONS) {
      return Promise.reject(makeErr(customQuotaExceededMessage(0), 400, {
        quota: buildCustomQuota(0),
        wouldExceed: true
      }));
    }
    return runWriteTx(['cards', 'states', 'daily_logs', 'meta', 'custom_banks', 'custom_questions'], function (tx, setResult) {
      var cs = tx.objectStore('cards');
      var ss = tx.objectStore('states');
      var ds = tx.objectStore('daily_logs');
      var ms = tx.objectStore('meta');
      var cbs = tx.objectStore('custom_banks');
      var cqs = tx.objectStore('custom_questions');
      var i;
      var cardCount = 0;
      var stateCount = 0;
      var logCount = 0;
      var bankCount = 0;
      var qCount = 0;
      for (i = 0; i < cards.length; i++) {
        if (cards[i] && cards[i].qid) { cs.put(cards[i]); cardCount++; }
      }
      for (i = 0; i < states.length; i++) {
        if (states[i] && states[i].qid) { ss.put(states[i]); stateCount++; }
      }
      for (i = 0; i < dailyLogs.length; i++) {
        if (dailyLogs[i] && dailyLogs[i].dayYmd) { ds.put(normLog(dailyLogs[i])); logCount++; }
      }
      for (i = 0; i < customBanks.length; i++) {
        if (customBanks[i] && customBanks[i].bankKey && isCustomBankKey(customBanks[i].bankKey)) {
          cbs.put(customBanks[i]);
          bankCount++;
        }
      }
      for (i = 0; i < validCustomQs.length; i++) {
        if (isCustomBankKey(validCustomQs[i].bankKey)) {
          cqs.put(validCustomQs[i]);
          qCount++;
        }
      }
      if (plans.length) {
        ms.put({ key: 'plans', value: plans });
      }
      if (prefs) {
        ms.put({ key: 'prefs', value: prefs });
      }
      setResult({
        ok: true,
        cards: cardCount,
        states: stateCount,
        plans: plans.length,
        dailyLogs: logCount,
        customBanks: bankCount,
        customQuestions: qCount
      });
    }).then(function (res) {
      invalidateWorkspaceCache();
      broadcastWorkspaceInvalidate();
      return res;
    });
  }

  function clearAll() {
    idbState.seeded = false;
    idbState.seedPromise = null;
    questionMetaCache = {};
    previewCache = {};
    previewCacheOrder = [];
    return runWriteTx(['cards', 'states', 'daily_logs', 'cursors', 'meta', 'custom_banks', 'custom_questions'], function (tx, setResult) {
      tx.objectStore('cards').clear();
      tx.objectStore('states').clear();
      tx.objectStore('daily_logs').clear();
      tx.objectStore('cursors').clear();
      tx.objectStore('custom_banks').clear();
      tx.objectStore('custom_questions').clear();
      var ms = tx.objectStore('meta');
      ms.clear();
      ms.put({ key: 'prefs', value: defaultPrefs() });
      ms.put({ key: 'plans', value: [defaultPlan()] });
      setResult({ ok: true });
    }).then(function (r) {
      idbState.seeded = true;
      idbState.seedPromise = null;
      invalidateWorkspaceCache();
      broadcastWorkspaceInvalidate();
      return r;
    });
  }

  function downloadExportJSON() {
    return exportData().then(function (data) {
      if (typeof document === 'undefined' || typeof Blob === 'undefined' || typeof URL === 'undefined') {
        return data;
      }
      var text = JSON.stringify(data, null, 2);
      var blob = new Blob([text], { type: 'application/json;charset=utf-8' });
      var href = URL.createObjectURL(blob);
      var a = document.createElement('a');
      a.href = href;
      a.download = 'fns-quiz-guest-backup-' + getDayYmd(Date.now(), 2) + '.json';
      a.style.display = 'none';
      if (document.body) { document.body.appendChild(a); }
      a.click();
      setTimeout(function () {
        if (a.parentNode) { a.parentNode.removeChild(a); }
        try { URL.revokeObjectURL(href); } catch (e0) {}
      }, 400);
      showMiniToast('已导出本地备份 JSON');
      return data;
    }).catch(function (err) {
      showMiniToast('导出失败：' + str(err && err.message, '未知错误'));
      throw err;
    });
  }

  function triggerImportJSON() {
    if (typeof document === 'undefined' || !document.body) { return; }
    var input = document.createElement('input');
    input.type = 'file';
    input.accept = '.json,application/json';
    input.style.display = 'none';
    input.onchange = function () {
      var file = input.files && input.files[0];
      if (input.parentNode) { input.parentNode.removeChild(input); }
      if (!file || typeof FileReader === 'undefined') { return; }
      var reader = new FileReader();
      reader.onload = function () {
        var parsed;
        try {
          parsed = JSON.parse(str(reader.result, ''));
        } catch (err) {
          showMiniToast('导入失败：JSON 文件格式有误');
          return;
        }
        importData(parsed).then(function (res) {
          showMiniToast('已恢复 ' + res.cards + ' 张卡片与 ' + res.states + ' 条状态，正在刷新');
          setTimeout(function () {
            if (typeof window !== 'undefined' && window.location && typeof window.location.reload === 'function') {
              window.location.reload();
            }
          }, 500);
        }).catch(function (err2) {
          showMiniToast('导入失败：' + str(err2 && err2.message, '未知错误'));
        });
      };
      reader.readAsText(file);
    };
    document.body.appendChild(input);
    input.click();
  }

  /* -- 4. 计划范围判定与统计聚合 ----------------------------------- */

  function sanitizeScope(rawScope) {
    var s = rawScope && typeof rawScope === 'object' ? rawScope : {};
    var banks = dedupeStrings(arr(s.banks));
    var subjects = dedupeStrings(arr(s.subjects));
    var chapters = dedupeStrings(arr(s.chapters));
    var invalidBank = '';
    var validBanks = [];
    for (var i = 0; i < banks.length; i++) {
      if (isAllowedBank(banks[i])) {
        validBanks.push(banks[i]);
      } else if (!invalidBank) {
        invalidBank = banks[i];
      }
    }
    return {
      scope: { banks: validBanks, subjects: subjects, chapters: chapters },
      invalidBank: invalidBank
    };
  }

  function recordMatchesScope(rec, scope) {
    if (!rec || !scope) { return true; }
    var banks = arr(scope.banks);
    var subjects = arr(scope.subjects);
    var chapters = arr(scope.chapters);
    var rBank = str(rec.bank || rec.bankKey, '');
    var rSub = str(rec.subject || rec.subjectId, '');
    var rCh = str(rec.chapter || rec.chapterId, '');
    if (rBank && !isAllowedBank(rBank)) { return false; }
    if (!banks.length && !subjects.length && !chapters.length) { return true; }
    if (chapters.length && rCh && hasString(chapters, rCh)) { return true; }
    if (subjects.length && rSub && hasString(subjects, rSub)) { return true; }
    if (banks.length && rBank && hasString(banks, rBank)) { return true; }
    return false;
  }

  function scopeTotalCount(scope, ws, customMapOverride) {
    var banks = arr(scope && scope.banks);
    var customList = arr(ws && ws.customBanks);
    var customMap = customMapOverride || indexByKey(customList, 'bankKey');
    var i;
    if (!banks.length) {
      var baseSum = WHITELIST_BANKS.kaoyan.questionCount + WHITELIST_BANKS.practitioner.questionCount;
      for (i = 0; i < customList.length; i++) {
        baseSum += num(customList[i] && customList[i].questionCount, 0);
      }
      return baseSum;
    }
    var sum = 0;
    for (i = 0; i < banks.length; i++) {
      if (isWhitelistBank(banks[i])) {
        sum += WHITELIST_BANKS[banks[i]].questionCount;
      } else if (customMap[banks[i]]) {
        sum += num(customMap[banks[i]].questionCount, 0);
      }
    }
    return sum;
  }

  function hydratePlan(rawPlan, ws, now, ctx) {
    var p = cloneObj(rawPlan || defaultPlan());
    var prefs = ws.prefs || defaultPrefs();
    var todayYmd = getDayYmd(now * 1000, prefs.refreshHour);
    var useCtx = ctx || {};
    var logsMap = useCtx.logsMap || indexByKey(ws.dailyLogs, 'dayYmd');
    var todayLog = normLog(logsMap[todayYmd], todayYmd);
    var statesMap = useCtx.statesMap || indexByKey(ws.states, 'qid');
    var activeId = useCtx.activeId !== undefined ? useCtx.activeId : str(prefs.activePlanId, '');
    var customBanksMap = useCtx.customBanksMap || indexByKey(ws.customBanks, 'bankKey');
    var cards = arr(ws.cards);
    var scope = p.scope || { banks: ['kaoyan'], subjects: [], chapters: [] };
    var totalInScope = scopeTotalCount(scope, ws, customBanksMap);
    var learned = 0;
    var dueTotal = 0;
    var dupCount = 0;
    var i;

    for (i = 0; i < ws.states.length; i++) {
      var st = ws.states[i];
      if (!st || !recordMatchesScope(st, scope)) { continue; }
      if (num(st.isDup, 0) === 1) { dupCount++; }
    }

    for (i = 0; i < cards.length; i++) {
      var c = cards[i];
      if (!c) { continue; }
      var stForCard = statesMap[str(c.qid, '')] || null;
      var metaRec = {
        bank: str(c.bank || (stForCard && stForCard.bank), ''),
        subject: str(c.subject || (stForCard && stForCard.subject), ''),
        chapter: str(c.chapter || (stForCard && stForCard.chapter), '')
      };
      if (!recordMatchesScope(metaRec, scope)) { continue; }
      if (stForCard && num(stForCard.isDup, 0) === 1) { continue; }
      learned++;
      if (num(c.dueAt, 0) > 0 && num(c.dueAt, 0) <= now) {
        dueTotal++;
      }
    }

    var effectiveTotal = Math.max(0, totalInScope - dupCount);
    var unlearned = Math.max(0, effectiveTotal - learned);
    var dailyNew = normalizeQty(p.dailyNew, 20);
    var dailyReview = normalizeQty(p.dailyReview, 20);
    var remNew = Math.min(unlearned, Math.max(0, dailyNew - todayLog.newDone));
    var remReview = Math.min(dueTotal, Math.max(0, dailyReview - todayLog.reviewDone));
    var todayUnique = unionCount(todayLog.newQids, todayLog.reviewQids);

    p.dailyNew = dailyNew;
    p.dailyReview = dailyReview;
    p.isActive = p.planId === activeId || !!p.isActive;
    p.totalInScope = effectiveTotal;
    p.learnedCount = learned;
    p.learnedInScope = learned;
    p.unlearned = unlearned;
    p.dueCount = remReview;
    p.totalDueInScope = dueTotal;
    p.totalOverdueReview = dueTotal;
    p.overflowDueCount = Math.max(0, dueTotal - remReview);
    p.todayNewDone = todayLog.newDone;
    p.todayReviewDone = todayLog.reviewDone;
    p.todayCorrect = todayLog.correctDone;
    p.todayWrong = todayLog.wrongDone;
    p.todayRemNew = remNew;
    p.todayRemReview = remReview;
    p.planTodayUniqueDone = todayUnique;
    p.profileTodayUniqueDone = todayUnique;
    p.dupCount = dupCount;
    p.dayYmd = todayYmd;
    p.scheduleMode = str(p.scheduleMode, 'balanced');
    p.batchSize = Math.max(5, Math.min(100, num(p.batchSize, dailyNew)));
    p.reviewInterleave = str(p.reviewInterleave, 'grouped');
    p.subjectOrder = arr(p.subjectOrder);
    p.quotaMode = 'fixed';
    p.drawMode = str(p.drawMode, 'order');
    p.weeklySmartEnabled = false;
    p.weeklyWeights = [];
    p.weeklyQuotas = [];
    p.weeklyManual = false;
    p.rampEnabled = false;
    return p;
  }

  function ensureActivePlans(ws, now, ctx) {
    var list = arr(ws.plans);
    var prefs = ws.prefs || defaultPrefs();
    var activeId = str(prefs.activePlanId, '');
    var foundActive = false;
    var i;
    for (i = 0; i < list.length; i++) {
      if (list[i] && list[i].planId === activeId) {
        foundActive = true;
        break;
      }
    }
    if (!foundActive && list.length) {
      activeId = str(list[0].planId, DEFAULT_PLAN_ID);
    }
    var baseCtx = ctx || {};
    var sharedCtx = {
      statesMap: baseCtx.statesMap || indexByKey(ws.states, 'qid'),
      logsMap: baseCtx.logsMap || indexByKey(ws.dailyLogs, 'dayYmd'),
      customBanksMap: baseCtx.customBanksMap || indexByKey(ws.customBanks, 'bankKey'),
      activeId: activeId
    };
    var out = [];
    for (i = 0; i < list.length; i++) {
      var item = cloneObj(list[i]);
      item.isActive = item.planId === activeId;
      out.push(hydratePlan(item, ws, now, sharedCtx));
    }
    return out;
  }

  function buildDailyStats(logObj, planId) {
    var l = normLog(logObj);
    var u = unionCount(l.newQids, l.reviewQids);
    return {
      dayYmd: l.dayYmd,
      planId: str(planId, ''),
      planTodayUniqueDone: u,
      profileTodayUniqueDone: u,
      planTodayDone: u,
      profileTodayDone: u
    };
  }

  function collectDueReviews(plan, cards, statesMap, excludeSet, maxCount, now) {
    var scope = plan.scope || { banks: ['kaoyan'], subjects: [], chapters: [] };
    var due = [];
    for (var i = 0; i < cards.length; i++) {
      var c = cards[i];
      if (!c || !c.qid) { continue; }
      var qid = str(c.qid, '');
      if (excludeSet[qid]) { continue; }
      var st = statesMap[qid] || null;
      if (st && num(st.isDup, 0) === 1) { continue; }
      var dueAt = num(c.dueAt, 0);
      if (dueAt <= 0 || dueAt > now) { continue; }
      var metaRec = {
        bank: str(c.bank || (st && st.bank), ''),
        subject: str(c.subject || (st && st.subject), ''),
        chapter: str(c.chapter || (st && st.chapter), '')
      };
      if (!recordMatchesScope(metaRec, scope)) { continue; }
      due.push(c);
    }
    due.sort(function (a, b) {
      var da = num(a.dueAt, 0);
      var db = num(b.dueAt, 0);
      if (da !== db) { return da - db; }
      return str(a.qid, '') < str(b.qid, '') ? -1 : 1;
    });
    var limit = Math.max(0, Math.min(MAX_BATCH, num(maxCount, MAX_BATCH)));
    return due.slice(0, limit);
  }

  function planSegments(plan) {
    var scope = plan.scope || {};
    var chapters = arr(scope.chapters);
    var banks = arr(scope.banks);
    var segs = [];
    var i;
    if (chapters.length) {
      var fallbackBank = (banks.length && isAllowedBank(banks[0])) ? banks[0] : 'kaoyan';
      for (i = 0; i < chapters.length; i++) {
        var chId = str(chapters[i], '');
        var segBank = fallbackBank;
        var cPos = chId.indexOf('_c_');
        if (cPos > 0 && isCustomBankKey(chId.slice(0, cPos))) {
          segBank = chId.slice(0, cPos);
        }
        segs.push({ bank: segBank, chapterId: chId });
      }
      return segs;
    }
    if (banks.length) {
      for (i = 0; i < banks.length; i++) {
        if (isAllowedBank(banks[i])) {
          segs.push({ bank: banks[i], chapterId: '' });
        }
      }
    }
    if (!segs.length) {
      segs.push({ bank: 'kaoyan', chapterId: '' });
    }
    return segs;
  }

  function cursorKeyForSeg(seg) {
    return 'bank:' + str(seg.bank, '') + ':ch:' + str(seg.chapterId, '');
  }

  function filterCustomQuestionsForSeg(customQuestions, seg, scope) {
    var list = [];
    var subjects = arr(scope && scope.subjects);
    var all = arr(customQuestions);
    for (var i = 0; i < all.length; i++) {
      var q = all[i];
      if (!q || !q.qid) { continue; }
      if (str(q.bankKey, '') !== seg.bank) { continue; }
      if (seg.chapterId && str(q.chapterId, '') !== seg.chapterId) { continue; }
      if (!seg.chapterId && subjects.length && !hasString(subjects, str(q.subjectId, ''))) { continue; }
      list.push(q);
    }
    list.sort(function (a, b) {
      var oa = num(a.orderIndex, 0);
      var ob = num(b.orderIndex, 0);
      if (oa !== ob) { return oa - ob; }
      return str(a.qid, '') < str(b.qid, '') ? -1 : 1;
    });
    return list;
  }

  /* 沿游标拉取新题并跳过本地已有 cards 或标重复的题，结束后单独开事务写回游标。
     若分段属于本地自定义题库（c_local_*），纯在浏览器本地抽题，绝不发网络请求。 */
  function pullNewQuestions(plan, cardsMap, statesMap, cursorsMap, excludeSet, wantCount, customQuestions) {
    var target = Math.max(0, Math.min(MAX_BATCH, num(wantCount, 20)));
    if (target === 0) {
      return Promise.resolve({ questions: [], hasMore: false, updatedCursors: [] });
    }
    var segs = planSegments(plan);
    var picked = [];
    var pickedSet = {};
    var updated = {};
    var segIdx = 0;
    var rounds = 0;
    var maxRounds = 20;
    var anyMore = false;

    function nextStep() {
      if (picked.length >= target || rounds >= maxRounds) {
        return finish();
      }
      if (segIdx >= segs.length) {
        return finish();
      }
      var seg = segs[segIdx];
      var cKey = cursorKeyForSeg(seg);
      var curRow = updated[cKey] || cloneObj(cursorsMap[cKey] || { key: cKey, cursor: '', exhausted: false });
      if (isCustomBankKey(seg.bank)) {
        var localList = filterCustomQuestionsForSeg(customQuestions, seg, plan.scope);
        var startIdx = Math.max(0, Math.min(localList.length, num(curRow.cursor, 0)));
        var localMore = false;
        var pos = startIdx;
        var li;
        var lq;
        var lqid;
        var lst;
        while (pos < localList.length && picked.length < target) {
          lq = localList[pos++];
          lqid = str(lq.qid, '');
          if (excludeSet[lqid] || pickedSet[lqid] || cardsMap[lqid]) { continue; }
          lst = statesMap[lqid] || null;
          if (lst && num(lst.isDup, 0) === 1) { continue; }
          pickedSet[lqid] = true;
          excludeSet[lqid] = true;
          picked.push(normQuestionDTO(lq, lst, null));
        }
        /* 若游标后段不足，回扫前段避免遗漏取消掌握或新增的未学题。 */
        if (picked.length < target && startIdx > 0) {
          for (li = 0; li < startIdx && picked.length < target; li++) {
            lq = localList[li];
            lqid = str(lq.qid, '');
            if (excludeSet[lqid] || pickedSet[lqid] || cardsMap[lqid]) { continue; }
            lst = statesMap[lqid] || null;
            if (lst && num(lst.isDup, 0) === 1) { continue; }
            pickedSet[lqid] = true;
            excludeSet[lqid] = true;
            picked.push(normQuestionDTO(lq, lst, null));
          }
        }
        /* 检查是否还有剩余未学题。 */
        for (li = 0; li < localList.length; li++) {
          lq = localList[li];
          lqid = str(lq.qid, '');
          if (excludeSet[lqid] || pickedSet[lqid] || cardsMap[lqid]) { continue; }
          lst = statesMap[lqid] || null;
          if (lst && num(lst.isDup, 0) === 1) { continue; }
          localMore = true;
          break;
        }
        curRow.cursor = String(pos);
        curRow.exhausted = !localMore;
        updated[cKey] = curRow;
        if (localMore) { anyMore = true; }
        segIdx++;
        return nextStep();
      }
      if (curRow.exhausted) {
        segIdx++;
        return nextStep();
      }
      rounds++;
      var need = target - picked.length;
      var fetchSize = Math.max(20, Math.min(MAX_BATCH, need + 10));
      var exclList = [];
      for (var ek in excludeSet) {
        if (hasOwn(excludeSet, ek) && excludeSet[ek] && exclList.length < 100) {
          exclList.push(ek);
        }
      }
      var qs = buildQuery({
        bank: seg.bank,
        chapterId: seg.chapterId,
        cursor: str(curRow.cursor, ''),
        size: fetchSize,
        exclude: exclList.join(',')
      });
      return guestBackend('GET', '/queue?' + qs).then(function (r) {
        var qsArr = arr(r && r.questions);
        var nextCursor = str(r && r.nextCursor, '');
        var hasMore = !!(r && r.hasMore === true);
        var advanced = nextCursor !== '' && nextCursor !== str(curRow.cursor, '');
        for (var i = 0; i < qsArr.length; i++) {
          var rawQ = qsArr[i];
          if (!rawQ || !rawQ.qid) { continue; }
          var qid = str(rawQ.qid, '');
          if (excludeSet[qid] || pickedSet[qid]) { continue; }
          if (cardsMap[qid]) { continue; }
          var st = statesMap[qid] || null;
          if (st && num(st.isDup, 0) === 1) { continue; }
          pickedSet[qid] = true;
          excludeSet[qid] = true;
          picked.push(normQuestionDTO(rawQ, st, null));
          if (picked.length >= target) { break; }
        }
        curRow.cursor = nextCursor || str(curRow.cursor, '');
        curRow.exhausted = !hasMore || (!qsArr.length && !advanced);
        updated[cKey] = curRow;
        if (hasMore && !curRow.exhausted) {
          anyMore = true;
        }
        if (curRow.exhausted) {
          segIdx++;
        } else if (!advanced) {
          curRow.exhausted = true;
          segIdx++;
        }
        return nextStep();
      });
    }

    function finish() {
      var rows = [];
      for (var k in updated) {
        if (hasOwn(updated, k)) { rows.push(updated[k]); }
      }
      if (!anyMore) {
        for (var si = 0; si < segs.length; si++) {
          var key = cursorKeyForSeg(segs[si]);
          var c = updated[key] || cursorsMap[key];
          if (!c || !c.exhausted) { anyMore = true; break; }
        }
      }
      if (!rows.length) {
        return Promise.resolve({ questions: picked, hasMore: anyMore, updatedCursors: rows });
      }
      return runWriteTx(['cursors'], function (tx, setResult) {
        var cs = tx.objectStore('cursors');
        for (var i = 0; i < rows.length; i++) {
          cs.put(rows[i]);
        }
        setResult(rows);
      }).then(function () {
        bumpWorkspaceWriteVersion();
        for (var ri = 0; ri < rows.length; ri++) {
          cacheUpsert('cursors', 'key', rows[ri]);
        }
        broadcastWorkspaceInvalidate();
        return { questions: picked, hasMore: anyMore, updatedCursors: rows };
      });
    }

    return nextStep();
  }

  /* -- 4.5 纯浏览器本地自定义题库解析 / 判分 / 轻量 FSRS-5 引擎 ---- */

  function fnv1aHex(text) {
    var s = str(text, '');
    var h = 2166136261;
    for (var i = 0; i < s.length; i++) {
      h ^= s.charCodeAt(i);
      h = (h + (h << 1) + (h << 4) + (h << 7) + (h << 8) + (h << 24)) >>> 0;
    }
    return ('0000000' + h.toString(16)).slice(-8);
  }

  function stripBom(text) {
    var s = str(text, '');
    if (s.charCodeAt(0) === 0xFEFF) { return s.slice(1); }
    return s;
  }

  function fileExtLower(filename) {
    var s = str(filename, '').trim().toLowerCase();
    var dot = s.lastIndexOf('.');
    return dot >= 0 ? s.slice(dot) : '';
  }

  function isOfficeBinaryExt(ext) {
    return ext === '.xlsx' || ext === '.xlsm' || ext === '.xls' || ext === '.docx' || ext === '.doc';
  }

  function baseNameWithoutExt(filename) {
    var s = str(filename, '').trim();
    var slash = Math.max(s.lastIndexOf('/'), s.lastIndexOf('\\'));
    if (slash >= 0) { s = s.slice(slash + 1); }
    var dot = s.lastIndexOf('.');
    if (dot > 0) { s = s.slice(0, dot); }
    return s.trim();
  }

  function stripLeadingQuestionNumber(stem) {
    return str(stem, '')
      .replace(/^\s*(?:第\s*\d+\s*题\s*[:：\.、．]?\s*|\d+\s*[\.、．\)）]\s*|[（(]\s*\d+\s*[)）]\s*)/, '')
      .trim();
  }

  function normalizeJudgeToken(raw) {
    var s = str(raw, '').trim();
    if (/^(对|正确|\u221A|T|TRUE|YES|是|1|A)$/i.test(s)) { return 'A'; }
    if (/^(错|错误|\u00D7|X|F|FALSE|NO|否|0|B)$/i.test(s)) { return 'B'; }
    return s.toUpperCase();
  }

  function extractAnswerLetters(raw) {
    var s = str(raw, '').toUpperCase().replace(/[^A-F]/g, '');
    var seen = {};
    var out = [];
    for (var i = 0; i < s.length; i++) {
      var ch = s.charAt(i);
      if (!seen[ch]) { seen[ch] = true; out.push(ch); }
    }
    out.sort();
    return out.join('');
  }

  function isPureLetterAnswer(raw) {
    var s = str(raw, '').trim().toUpperCase();
    if (!s) { return false; }
    return /^[A-F](?:[\s,，、;；|/]*[A-F])*$/.test(s);
  }

  function normCustomOptions(rawOpts) {
    var out = [];
    var i;
    if (Array.isArray(rawOpts)) {
      for (i = 0; i < rawOpts.length; i++) {
        var op = rawOpts[i];
        if (op === undefined || op === null) { continue; }
        if (typeof op === 'string') {
          var t = op.trim();
          if (!t) { continue; }
          var m = t.match(/^\s*([A-Fa-f])\s*[\.、．:：\)）]\s*(.+)$/);
          if (m) {
            out.push({ key: m[1].toUpperCase(), text: m[2].trim() });
          } else {
            out.push({ key: String.fromCharCode(65 + out.length), text: t });
          }
        } else if (typeof op === 'object') {
          var key = str(op.key || op.letter || op.id, String.fromCharCode(65 + out.length)).trim().toUpperCase();
          var text = str(op.text || op.label || op.value || op.content, '').trim();
          if (text) { out.push({ key: key, text: text }); }
        }
      }
      return out;
    }
    if (rawOpts && typeof rawOpts === 'object') {
      var keys = ['A', 'B', 'C', 'D', 'E', 'F'];
      for (i = 0; i < keys.length; i++) {
        var k = keys[i];
        var val = rawOpts[k] !== undefined ? rawOpts[k] : rawOpts[k.toLowerCase()];
        if (val !== undefined && val !== null && str(val, '').trim() !== '') {
          out.push({ key: k, text: str(val, '').trim() });
        }
      }
    }
    return out;
  }

  function parseInlineOptionsText(text) {
    var s = str(text, '').trim();
    if (!s) { return []; }
    if (s.charAt(0) === '[' || s.charAt(0) === '{') {
      try {
        var parsed = JSON.parse(s);
        var fromJson = normCustomOptions(parsed);
        if (fromJson.length) { return fromJson; }
      } catch (e0) {}
    }
    var parts = s.split(/(?:\r?\n|\||；|;)+/);
    var out = [];
    for (var i = 0; i < parts.length; i++) {
      var seg = parts[i].trim();
      if (!seg) { continue; }
      var m = seg.match(/^([A-Fa-f])\s*[\.、．:：\)）]\s*(.+)$/);
      if (m) {
        out.push({ key: m[1].toUpperCase(), text: m[2].trim() });
      } else {
        out.push({ key: String.fromCharCode(65 + out.length), text: seg });
      }
    }
    return out;
  }

  function pickObjField(obj, names) {
    if (!obj || typeof obj !== 'object') { return undefined; }
    var i;
    for (i = 0; i < names.length; i++) {
      if (hasOwn(obj, names[i]) && obj[names[i]] !== undefined && obj[names[i]] !== null) {
        return obj[names[i]];
      }
    }
    for (var k in obj) {
      if (!hasOwn(obj, k)) { continue; }
      var lk = k.trim().toLowerCase();
      for (i = 0; i < names.length; i++) {
        if (lk === str(names[i], '').toLowerCase()) {
          return obj[k];
        }
      }
    }
    return undefined;
  }

  function inferTypeAndNormalize(rawItem, stripLead) {
    var item = rawItem || {};
    var stem = str(item.stem, '').trim();
    if (stripLead) {
      stem = stripLeadingQuestionNumber(stem);
    }
    if (!stem) { return null; }

    var opts = normCustomOptions(item.options);
    var rawAns = Array.isArray(item.answer) ? item.answer.join('') : str(item.answer, '').trim();
    var typeHint = str(item.typeStr, '').trim();
    var qMode = Math.round(num(item.qMode, 0));

    if (qMode !== 1 && qMode !== 2 && qMode !== 3 && qMode !== 4) {
      if (/多选|X型|不定项/i.test(typeHint)) { qMode = 2; }
      else if (/判断|是非/i.test(typeHint)) { qMode = 3; }
      else if (/主观|名词|简答|论述|病例分析|问答|填空/i.test(typeHint)) { qMode = 4; }
      else if (/单选|A1|A2|A3|A4|B1/i.test(typeHint)) { qMode = 1; }
      else if (/^(对|错|正确|错误|\u221A|\u00D7|T|F|TRUE|FALSE|是|否)$/i.test(rawAns) && opts.length <= 2) { qMode = 3; }
      else if (opts.length >= 2) {
        var ls = isPureLetterAnswer(rawAns) ? extractAnswerLetters(rawAns) : '';
        qMode = ls.length >= 2 ? 2 : 1;
      } else {
        qMode = 4;
      }
    }

    var typeStr = typeHint;
    if (!typeStr) {
      if (qMode === 1) { typeStr = '单选题'; }
      else if (qMode === 2) { typeStr = '多选题'; }
      else if (qMode === 3) { typeStr = '判断题'; }
      else { typeStr = '主观题'; }
    }

    var ans = rawAns;
    if (qMode === 3) {
      if (!opts.length) {
        opts = [
          { key: 'A', text: '正确' },
          { key: 'B', text: '错误' }
        ];
      }
      if (ans) { ans = normalizeJudgeToken(ans); }
    } else if (qMode === 1 || qMode === 2) {
      if (isPureLetterAnswer(ans)) {
        ans = extractAnswerLetters(ans);
      } else {
        ans = ans.trim().toUpperCase();
      }
    }

    return {
      stem: stem,
      options: opts,
      answer: ans,
      explanation: str(item.explanation, '').trim(),
      typeStr: typeStr,
      qMode: qMode,
      subjectName: str(item.subjectName, '').trim(),
      chapterName: str(item.chapterName, '').trim(),
      examYear: str(item.examYear, '').trim(),
      schoolName: str(item.schoolName, '').trim()
    };
  }

  function mapGenericQuestionObject(obj) {
    if (!obj || typeof obj !== 'object') { return null; }
    var stem = pickObjField(obj, ['stem', 'question', 'title', 'content', '题干', '题目', '问题']);
    var optionsRaw = pickObjField(obj, ['options', 'choices', 'opts', '选项']);
    var opts = [];
    if (typeof optionsRaw === 'string') {
      opts = parseInlineOptionsText(optionsRaw);
    } else if (optionsRaw !== undefined) {
      opts = normCustomOptions(optionsRaw);
    }
    if (!opts.length) {
      var letters = ['A', 'B', 'C', 'D', 'E', 'F'];
      for (var i = 0; i < letters.length; i++) {
        var L = letters[i];
        var ov = pickObjField(obj, [
          L, L.toLowerCase(),
          'option' + L, 'opt' + L, 'opt_' + L, 'option_' + L,
          '选项' + L
        ]);
        if (ov !== undefined && str(ov, '').trim() !== '') {
          opts.push({ key: L, text: str(ov, '').trim() });
        }
      }
    }
    return {
      stem: str(stem, ''),
      options: opts,
      answer: pickObjField(obj, ['answer', 'ans', 'correct', 'correctAnswer', 'rightAnswer', '答案', '正确答案', '参考答案']),
      explanation: str(pickObjField(obj, ['explanation', 'explain', 'analysis', 'parse', '解析', '答案解析', '详解']), ''),
      typeStr: str(pickObjField(obj, ['typeStr', 'type', 'typeName', 'questionType', '题型']), ''),
      qMode: num(pickObjField(obj, ['qMode', 'mode']), 0),
      subjectName: str(pickObjField(obj, ['subjectName', 'subject', '学科', '科目']), ''),
      chapterName: str(pickObjField(obj, ['chapterName', 'chapter', '章节', '章']), ''),
      examYear: str(pickObjField(obj, ['examYear', 'year', '年份']), ''),
      schoolName: str(pickObjField(obj, ['schoolName', 'school', '院校', '学校']), '')
    };
  }

  function parseJsonQuestions(text) {
    var trimmed = stripBom(text).trim();
    var suggestedName = '';
    var rawItems = [];
    var warnings = [];
    try {
      var parsed = JSON.parse(trimmed);
      if (Array.isArray(parsed)) {
        rawItems = parsed;
      } else if (parsed && typeof parsed === 'object') {
        suggestedName = str(parsed.name || parsed.title || '', '').trim();
        if (Array.isArray(parsed.questions)) {
          rawItems = parsed.questions;
        } else if (Array.isArray(parsed.items)) {
          rawItems = parsed.items;
        } else if (parsed.stem || parsed.question || parsed['题干']) {
          rawItems = [parsed];
        } else {
          warnings.push('JSON 对象中未找到 questions 数组');
        }
      }
    } catch (e0) {
      /* 尝试 JSONL（每行一个 JSON 对象）。 */
      var lines = trimmed.split(/\r?\n/);
      var okLines = 0;
      for (var i = 0; i < lines.length; i++) {
        var ln = lines[i].trim();
        if (!ln) { continue; }
        try {
          rawItems.push(JSON.parse(ln));
          okLines++;
        } catch (e1) {
          warnings.push('第 ' + (i + 1) + ' 行 JSON 解析失败');
        }
      }
      if (!okLines) {
        return { error: 'JSON 格式解析失败，请检查引号、逗号与括号是否闭合' };
      }
    }
    var mapped = [];
    for (var j = 0; j < rawItems.length; j++) {
      mapped.push(mapGenericQuestionObject(rawItems[j]));
    }
    return { format: 'JSON', suggestedName: suggestedName, items: mapped, warnings: warnings };
  }

  function parseDelimitedRows(text, delim) {
    var s = stripBom(text);
    var rows = [];
    var row = [];
    var field = '';
    var inQuotes = false;
    var i;
    for (i = 0; i < s.length; i++) {
      var ch = s.charAt(i);
      if (inQuotes) {
        if (ch === '"') {
          if (i + 1 < s.length && s.charAt(i + 1) === '"') {
            field += '"';
            i++;
          } else {
            inQuotes = false;
          }
        } else {
          field += ch;
        }
      } else {
        if (ch === '"') {
          inQuotes = true;
        } else if (ch === delim) {
          row.push(field);
          field = '';
        } else if (ch === '\r') {
          if (i + 1 < s.length && s.charAt(i + 1) === '\n') { i++; }
          row.push(field);
          rows.push(row);
          row = [];
          field = '';
        } else if (ch === '\n') {
          row.push(field);
          rows.push(row);
          row = [];
          field = '';
        } else {
          field += ch;
        }
      }
    }
    if (field.length || row.length) {
      row.push(field);
      rows.push(row);
    }
    return rows;
  }

  function parseCsvQuestions(text, ext) {
    var cleaned = stripBom(text);
    var firstLine = (cleaned.split(/\r?\n/)[0] || '');
    var tabs = (firstLine.match(/\t/g) || []).length;
    var commas = (firstLine.match(/,/g) || []).length;
    var delim = (ext === '.tsv' || tabs > commas) ? '\t' : ',';
    var rows = parseDelimitedRows(cleaned, delim);
    if (rows.length < 2) {
      return { error: 'CSV / TSV 至少需要一行表头和一行题目数据' };
    }
    var headers = [];
    var i;
    for (i = 0; i < rows[0].length; i++) {
      headers.push(str(rows[0][i], '').trim());
    }
    var items = [];
    for (i = 1; i < rows.length; i++) {
      var r = rows[i];
      var nonEmpty = false;
      var obj = {};
      for (var c = 0; c < headers.length; c++) {
        var h = headers[c];
        if (!h) { continue; }
        var v = c < r.length ? str(r[c], '').trim() : '';
        if (v) { nonEmpty = true; }
        obj[h] = v;
      }
      if (!nonEmpty) { continue; }
      items.push(mapGenericQuestionObject(obj));
    }
    return { format: delim === '\t' ? 'TSV' : 'CSV', suggestedName: '', items: items, warnings: [] };
  }

  function splitInlineOptionLine(line) {
    var matches = [];
    var re = /(?:^|\s{1,})([A-Fa-f])\s*[\.、．:：\)）]\s*/g;
    var m;
    while ((m = re.exec(line)) !== null) {
      matches.push({ key: m[1].toUpperCase(), start: m.index, textStart: m.index + m[0].length });
    }
    if (matches.length < 2) { return null; }
    if (matches[0].key !== 'A') { return null; }
    var out = [];
    for (var i = 0; i < matches.length; i++) {
      var end = (i + 1 < matches.length) ? matches[i + 1].start : line.length;
      out.push({ key: matches[i].key, text: line.slice(matches[i].textStart, end).trim() });
    }
    return out;
  }

  function isQuestionStartLine(line) {
    return /^\s*(?:第\s*\d+\s*题|(?:\d+)\s*[\.、．\)）]|[（(]\s*\d+\s*[)）])\s*\S/.test(line);
  }

  function isOptionLine(line) {
    return /^\s*([A-Fa-f])\s*[\.、．:：\)）]\s*\S/.test(line);
  }

  function isAnswerLine(line) {
    return /^\s*(?:【?\s*(?:正确|参考)?答案\s*】?|Answer|Ans)\s*[:：]?\s*(.*)$/i.test(line);
  }

  function isExplainLine(line) {
    return /^\s*(?:【?\s*(?:答案)?(?:解析|详解|分析|说明)\s*】?|Explanation|Explain|Analysis)\s*[:：]?\s*(.*)$/i.test(line);
  }

  function parsePlainTextQuestions(text) {
    var lines = stripBom(text).split(/\r?\n/);
    var blocks = [];
    var cur = [];
    var curHasMeta = false;
    var currentChapter = '';
    var i;

    function flush() {
      if (cur.length) {
        blocks.push({ chapter: currentChapter, lines: cur });
        cur = [];
        curHasMeta = false;
      }
    }

    for (i = 0; i < lines.length; i++) {
      var ln = lines[i].replace(/\s+$/, '');
      var trimmed = ln.trim();
      if (!trimmed) {
        /* 仅在下一条非空行是新题头或章节标题时才切块，避免题干与选项间空行误切。 */
        var nextNonEmpty = '';
        for (var j = i + 1; j < lines.length; j++) {
          if (lines[j].trim()) { nextNonEmpty = lines[j].trim(); break; }
        }
        if (nextNonEmpty && !isOptionLine(nextNonEmpty) && !isAnswerLine(nextNonEmpty) && !isExplainLine(nextNonEmpty)) {
          flush();
        }
        continue;
      }
      var chMatch = trimmed.match(/^(?:#{1,3}\s+(.+)|【\s*章节?\s*】\s*[:：]?\s*(.+)|第[一二三四五六七八九十百0-9]+章\s*.+)$/);
      if (chMatch && !isOptionLine(trimmed)) {
        flush();
        currentChapter = str(chMatch[1] || chMatch[2] || trimmed, '').trim();
        continue;
      }
      if (cur.length && isQuestionStartLine(trimmed) && curHasMeta) {
        flush();
      } else if (cur.length && isQuestionStartLine(trimmed) && !isOptionLine(trimmed)) {
        var prevHasStart = isQuestionStartLine(cur[0]);
        if (prevHasStart && cur.length >= 1) {
          flush();
        }
      }
      cur.push(trimmed);
      if (isOptionLine(trimmed) || isAnswerLine(trimmed) || isExplainLine(trimmed)) {
        curHasMeta = true;
      }
    }
    flush();

    var items = [];
    for (i = 0; i < blocks.length; i++) {
      var blk = blocks[i];
      var stemLines = [];
      var opts = [];
      var ans = '';
      var expLines = [];
      var typeStr = '';
      var state = 'stem';
      for (var k = 0; k < blk.lines.length; k++) {
        var line = blk.lines[k];
        var am = line.match(/^\s*(?:【?\s*(?:正确|参考)?答案\s*】?|Answer|Ans)\s*[:：]?\s*(.*)$/i);
        var em = line.match(/^\s*(?:【?\s*(?:答案)?(?:解析|详解|分析|说明)\s*】?|Explanation|Explain|Analysis)\s*[:：]?\s*(.*)$/i);
        if (em) {
          state = 'explain';
          if (em[1] && em[1].trim()) { expLines.push(em[1].trim()); }
          continue;
        }
        if (am) {
          state = 'answer';
          ans = str(am[1], '').trim();
          continue;
        }
        if (state !== 'explain') {
          var multiOpts = splitInlineOptionLine(line);
          if (multiOpts) {
            state = 'option';
            for (var mi = 0; mi < multiOpts.length; mi++) {
              opts.push(multiOpts[mi]);
            }
            continue;
          }
          var om = line.match(/^\s*([A-Fa-f])\s*[\.、．:：\)）]\s*(.+)$/);
          if (om && state !== 'answer') {
            state = 'option';
            opts.push({ key: om[1].toUpperCase(), text: om[2].trim() });
            continue;
          }
        }
        if (state === 'stem') {
          var tm = line.match(/^[【\[（(]\s*(单选题?|多选题?|判断题?|主观题?|简答题?|名词解释|填空题?|X型题?)\s*[】\]）)]\s*(.*)$/);
          if (tm && !typeStr) {
            typeStr = tm[1];
            if (tm[2]) { stemLines.push(tm[2].trim()); }
            continue;
          }
          stemLines.push(line);
        } else if (state === 'explain') {
          expLines.push(line);
        } else if (state === 'option' && opts.length) {
          opts[opts.length - 1].text += ' ' + line;
        } else if (state === 'answer' && !ans) {
          ans = line;
        }
      }
      items.push({
        stem: stemLines.join('\n'),
        options: opts,
        answer: ans,
        explanation: expLines.join('\n'),
        typeStr: typeStr,
        qMode: 0,
        subjectName: '',
        chapterName: blk.chapter
      });
    }
    return { format: 'TXT', suggestedName: '', items: items, warnings: [] };
  }

  function readPayloadText(payload) {
    if (!payload || typeof payload !== 'object') {
      return Promise.reject(makeErr('请提供待导入的题库文件或文本', 400));
    }
    var src = str(payload.source, '').trim().toLowerCase();
    var fjCode = str(payload.fojiaoCode, '').trim();
    if (src === 'fojiao' || fjCode) {
      return handleBlocked('fojiao');
    }
    var filename = str(payload.filename || (payload.file && payload.file.name), '').trim();
    var ext = fileExtLower(filename);
    if (isOfficeBinaryExt(ext)) {
      return Promise.reject(makeErr(UNSUPPORTED_FILE_MESSAGE, 400, { unsupportedFormat: true }));
    }
    if (payload.file) {
      if (typeof payload.file === 'string') {
        return Promise.resolve({ text: payload.file, filename: filename, ext: ext });
      }
      if (typeof payload.file.text === 'function') {
        return payload.file.text().then(function (t) {
          return { text: str(t, ''), filename: filename, ext: ext };
        });
      }
      if (typeof FileReader !== 'undefined') {
        return new Promise(function (resolve, reject) {
          var reader = new FileReader();
          reader.onload = function () {
            resolve({ text: str(reader.result, ''), filename: filename, ext: ext });
          };
          reader.onerror = function () {
            reject(makeErr('文件读取失败，请改用粘贴文本导入', 400));
          };
          reader.readAsText(payload.file, 'utf-8');
        });
      }
      return Promise.reject(makeErr('当前浏览器无法读取所选文件，请改用粘贴文本导入', 400));
    }
    if (Array.isArray(payload.questions)) {
      return Promise.resolve({
        text: JSON.stringify({ name: str(payload.name, ''), questions: payload.questions }),
        filename: filename || 'import.json',
        ext: '.json'
      });
    }
    var rawText = str(payload.rawText !== undefined ? payload.rawText : (payload.text !== undefined ? payload.text : payload.content), '');
    if (!rawText.trim()) {
      return Promise.reject(makeErr('请先选择文件或粘贴题库文本', 400));
    }
    return Promise.resolve({ text: rawText, filename: filename, ext: ext });
  }

  function parseRawCustomBank(text, ext, stripLead) {
    var trimmed = stripBom(text).trim();
    var parsed;
    if (ext === '.json' || ext === '.jsonl' ||
        (!ext && (trimmed.charAt(0) === '[' || trimmed.charAt(0) === '{'))) {
      parsed = parseJsonQuestions(trimmed);
    } else if (ext === '.csv' || ext === '.tsv') {
      parsed = parseCsvQuestions(trimmed, ext);
    } else {
      parsed = parsePlainTextQuestions(trimmed);
    }
    if (parsed.error) {
      return { error: parsed.error };
    }
    var rawItems = arr(parsed.items);
    var valid = [];
    var warnings = arr(parsed.warnings).slice(0);
    var skipped = 0;
    for (var i = 0; i < rawItems.length; i++) {
      var n = inferTypeAndNormalize(rawItems[i], stripLead);
      if (!n) {
        skipped++;
        if (warnings.length < 20) {
          warnings.push('第 ' + (i + 1) + ' 题题干为空，已跳过');
        }
        continue;
      }
      if (!n.answer && warnings.length < 20) {
        warnings.push('第 ' + (i + 1) + ' 题未识别到答案');
      }
      valid.push(n);
    }
    return {
      format: parsed.format || 'TXT',
      suggestedName: str(parsed.suggestedName, ''),
      totalParsed: rawItems.length,
      valid: valid,
      skippedCount: skipped,
      warnings: warnings
    };
  }

  function buildTypeBreakdown(questions) {
    var map = {};
    var out = [];
    for (var i = 0; i < questions.length; i++) {
      var q = questions[i];
      var key = q.qMode + '|' + q.typeStr;
      if (!map[key]) {
        map[key] = { qMode: q.qMode, typeStr: q.typeStr, count: 0 };
        out.push(map[key]);
      }
      map[key].count++;
    }
    return out;
  }

  function buildPreviewSamples(questions) {
    var perType = {};
    var out = [];
    for (var i = 0; i < questions.length; i++) {
      var q = questions[i];
      var k = String(q.qMode);
      perType[k] = num(perType[k], 0);
      if (perType[k] >= 2) { continue; }
      perType[k]++;
      out.push({
        qid: 'preview_' + (i + 1),
        qMode: q.qMode,
        typeStr: q.typeStr,
        stem: q.stem,
        options: cloneObj(q.options),
        answer: q.answer,
        explanation: q.explanation,
        subjectName: q.subjectName || '未分类',
        chapterName: q.chapterName || '默认章节'
      });
      if (out.length >= 8) { break; }
    }
    return out;
  }

  function rememberPreview(entry) {
    var token = 'local_pv_' + Date.now().toString(36) + '_' + Math.floor(Math.random() * 100000);
    previewCache[token] = entry;
    previewCacheOrder.push(token);
    while (previewCacheOrder.length > 8) {
      var old = previewCacheOrder.shift();
      delete previewCache[old];
    }
    return token;
  }

  function countExistingCustomQuestions() {
    return readWorkspace().then(function (ws) {
      return arr(ws.customQuestions).length;
    });
  }

  function materializeCustomQuestions(bankKey, items, chunkSize, stripLead) {
    var cs = Math.max(0, Math.round(num(chunkSize, 100)));
    var list = arr(items);
    var out = [];
    var total = list.length;
    for (var i = 0; i < total; i++) {
      var raw = list[i];
      var stem = stripLead ? stripLeadingQuestionNumber(raw.stem) : str(raw.stem, '').trim();
      var subName = str(raw.subjectName, '').trim() || '自定义学科';
      var chName = str(raw.chapterName, '').trim();
      if (!chName) {
        if (cs > 0) {
          var gIdx = Math.floor(i / cs);
          var gStart = gIdx * cs + 1;
          var gEnd = Math.min(total, (gIdx + 1) * cs);
          chName = '第 ' + (gIdx + 1) + ' 组（' + gStart + '-' + gEnd + '题）';
        } else {
          chName = '全部题目';
        }
      }
      var subId = bankKey + '_s_' + fnv1aHex(subName);
      var chId = bankKey + '_c_' + fnv1aHex(subName + '::' + chName);
      out.push({
        qid: 'cq_' + bankKey + '_' + (i + 1),
        bankKey: bankKey,
        subjectId: subId,
        subjectName: subName,
        chapterId: chId,
        chapterName: chName,
        typeStr: str(raw.typeStr, '单选题'),
        qMode: num(raw.qMode, 1),
        stem: stem,
        options: cloneObj(arr(raw.options)),
        answer: str(raw.answer, ''),
        explanation: str(raw.explanation, ''),
        examYear: str(raw.examYear, ''),
        schoolName: str(raw.schoolName, ''),
        difficulty: 0,
        dupSchoolCount: 0,
        dupSchools: [],
        orderIndex: i
      });
    }
    return out;
  }

  function previewCustomBank(payload) {
    return readPayloadText(payload).then(function (info) {
      var stripLead = payload.stripLeadNumber !== false;
      var chunkSize = Math.max(0, Math.round(num(payload.chunkSize, 100)));
      var parsed = parseRawCustomBank(info.text, info.ext, stripLead);
      if (parsed.error) {
        return Promise.reject(makeErr(parsed.error, 400));
      }
      if (!parsed.valid.length) {
        return Promise.reject(makeErr('未识别到有效题目，请检查文件格式或内容', 400));
      }
      return countExistingCustomQuestions().then(function (used) {
        var quota = buildCustomQuota(used);
        if (used + parsed.valid.length > CUSTOM_BANK_MAX_QUESTIONS) {
          var overMsg = customQuotaExceededMessage(used);
          return Promise.reject(makeErr(overMsg, 400, {
            error: overMsg,
            quota: quota,
            wouldExceed: true
          }));
        }
        var suggested = str(payload.name, '').trim() ||
          str(parsed.suggestedName, '').trim() ||
          baseNameWithoutExt(info.filename) ||
          ('本地自定义题库 ' + getDayYmd(Date.now(), 2));
        var token = rememberPreview({
          format: parsed.format,
          suggestedName: suggested,
          chunkSize: chunkSize,
          stripLeadNumber: stripLead,
          items: parsed.valid
        });
        return {
          previewToken: token,
          detectedFormat: parsed.format,
          suggestedName: suggested,
          sourceType: payload.file ? 'file' : 'text',
          sourceRef: str(info.filename, ''),
          totalParsed: parsed.totalParsed,
          validCount: parsed.valid.length,
          skippedCount: parsed.skippedCount,
          warnings: parsed.warnings,
          typeBreakdown: buildTypeBreakdown(parsed.valid),
          samples: buildPreviewSamples(parsed.valid),
          quota: quota,
          wouldExceed: false
        };
      });
    });
  }

  function buildCustomBankSummary(bank, stats) {
    var s = stats || { done: 0, correct: 0, wrong: 0 };
    return {
      bankKey: str(bank.bankKey, ''),
      name: str(bank.name, '自定义题库'),
      subjectLabel: str(bank.subjectLabel, '学科'),
      chapterLabel: str(bank.chapterLabel, '章节'),
      questionCount: num(bank.questionCount, 0),
      doneCount: num(s.done, 0),
      correctCount: num(s.correct, 0),
      wrongCount: num(s.wrong, 0),
      isCustom: true
    };
  }

  function routeListCustomBanks() {
    return readWorkspace().then(function (ws) {
      var statsMap = {};
      var i;
      for (i = 0; i < ws.states.length; i++) {
        var st = ws.states[i];
        if (!st || num(st.attemptCount, 0) <= 0) { continue; }
        var bk = str(st.bank, '');
        if (!isCustomBankKey(bk)) { continue; }
        if (!statsMap[bk]) { statsMap[bk] = { done: 0, correct: 0, wrong: 0 }; }
        statsMap[bk].done++;
        if (st.lastCorrect === true) { statsMap[bk].correct++; }
        else { statsMap[bk].wrong++; }
      }
      var banks = [];
      for (i = 0; i < ws.customBanks.length; i++) {
        var cb = ws.customBanks[i];
        if (!cb || !cb.bankKey) { continue; }
        banks.push(buildCustomBankSummary(cb, statsMap[cb.bankKey]));
      }
      return {
        banks: banks,
        quota: buildCustomQuota(ws.customQuestions.length)
      };
    });
  }

  function routeCommitCustomBank(body) {
    var payload = body && typeof body === 'object' ? body : {};
    var token = str(payload.previewToken, '').trim();
    var entryPromise;
    if (token && hasOwn(previewCache, token)) {
      entryPromise = Promise.resolve(previewCache[token]);
    } else if (!token && (payload.rawText || payload.text || payload.content || Array.isArray(payload.questions) || payload.file)) {
      entryPromise = previewCustomBank(payload).then(function (pv) {
        token = pv.previewToken;
        return previewCache[token];
      });
    } else {
      return Promise.reject(makeErr('预览结果已过期，请重新解析预览后再确认导入', 400));
    }

    return entryPromise.then(function (entry) {
      var name = str(payload.name, entry.suggestedName || '本地自定义题库').trim() || '本地自定义题库';
      if (name.length > 80) { name = name.slice(0, 80); }
      var chunkSize = hasOwn(payload, 'chunkSize') ? Math.max(0, Math.round(num(payload.chunkSize, 100))) : entry.chunkSize;
      var stripLead = hasOwn(payload, 'stripLeadNumber') ? (payload.stripLeadNumber !== false) : entry.stripLeadNumber;
      var bankKey = CUSTOM_BANK_PREFIX + Date.now().toString(36) + '_' + Math.floor(Math.random() * 10000);
      var finalQs = materializeCustomQuestions(bankKey, entry.items, chunkSize, stripLead);
      var ts = nowSec();
      var bankRec = {
        bankKey: bankKey,
        name: name,
        subjectLabel: '学科',
        chapterLabel: '章节',
        questionCount: finalQs.length,
        isCustom: true,
        detectedFormat: str(entry.format, 'TXT'),
        chunkSize: chunkSize,
        createdAt: ts,
        updatedAt: ts
      };

      return runWriteTx(['custom_banks', 'custom_questions'], function (tx, setResult, fail) {
        var cbs = tx.objectStore('custom_banks');
        var cqs = tx.objectStore('custom_questions');
        idbReadAllFromStore(cqs, function (err, existingRows) {
          if (err) { fail(err); return; }
          var used = existingRows.length;
          if (used + finalQs.length > CUSTOM_BANK_MAX_QUESTIONS) {
            var overMsg = customQuotaExceededMessage(used);
            fail(makeErr(overMsg, 400, {
              error: overMsg,
              quota: buildCustomQuota(used),
              wouldExceed: true
            }));
            return;
          }
          cbs.put(bankRec);
          for (var i = 0; i < finalQs.length; i++) {
            cqs.put(finalQs[i]);
          }
          var newUsed = used + finalQs.length;
          setResult({
            ok: true,
            bank: buildCustomBankSummary(bankRec, { done: 0, correct: 0, wrong: 0 }),
            importedCount: finalQs.length,
            quota: buildCustomQuota(newUsed)
          });
        });
      }).then(function (res) {
        bumpWorkspaceWriteVersion();
        if (workspaceCache) {
          workspaceCache.customBanks = arr(workspaceCache.customBanks).concat([cloneObj(bankRec)]);
          workspaceCache.customQuestions = arr(workspaceCache.customQuestions).concat(cloneObj(finalQs));
          workspaceIndexCache = null;
        }
        broadcastWorkspaceInvalidate();
        if (token && hasOwn(previewCache, token)) {
          delete previewCache[token];
        }
        return res;
      });
    });
  }

  function routeRenameCustomBank(bankKey, body) {
    var key = str(bankKey, '').trim();
    var name = str(body && body.name, '').trim();
    if (!name) { return Promise.reject(makeErr('题库名称不能为空', 400)); }
    if (name.length > 80) { return Promise.reject(makeErr('题库名称最多 80 字', 400)); }
    var updatedBank = null;
    return runWriteTx(['custom_banks', 'states'], function (tx, setResult, fail) {
      var cbs = tx.objectStore('custom_banks');
      var r = cbs.get(key);
      r.onsuccess = function () {
        var bank = r.result;
        if (!bank) {
          fail(makeErr('自定义题库不存在', 404));
          return;
        }
        bank.name = name;
        bank.updatedAt = nowSec();
        cbs.put(bank);
        updatedBank = cloneObj(bank);
        idbReadAllFromStore(tx.objectStore('states'), function (err, states) {
          if (err) { fail(err); return; }
          var stats = { done: 0, correct: 0, wrong: 0 };
          for (var i = 0; i < states.length; i++) {
            var st = states[i];
            if (!st || num(st.attemptCount, 0) <= 0 || str(st.bank, '') !== key) { continue; }
            stats.done++;
            if (st.lastCorrect === true) { stats.correct++; }
            else { stats.wrong++; }
          }
          setResult({ ok: true, bank: buildCustomBankSummary(bank, stats) });
        });
      };
      r.onerror = function () { fail(r.error); };
    }).then(function (res) {
      bumpWorkspaceWriteVersion();
      if (updatedBank) { cacheUpsert('customBanks', 'bankKey', updatedBank); }
      broadcastWorkspaceInvalidate();
      return res;
    });
  }

  function routeDeleteCustomBank(bankKey) {
    var key = str(bankKey, '').trim();
    return runWriteTx(['custom_banks', 'custom_questions', 'cards', 'states', 'cursors', 'meta'], function (tx, setResult, fail) {
      var cbs = tx.objectStore('custom_banks');
      var cqs = tx.objectStore('custom_questions');
      var cs = tx.objectStore('cards');
      var ss = tx.objectStore('states');
      var curS = tx.objectStore('cursors');
      var ms = tx.objectStore('meta');
      var rBank = cbs.get(key);
      rBank.onsuccess = function () {
        if (!rBank.result) {
          fail(makeErr('自定义题库不存在', 404));
          return;
        }
        cbs.delete(key);
        var left = 5;
        var allQs = [];
        var allCards = [];
        var allStates = [];
        var allCursors = [];
        var allMeta = [];
        function done() {
          left--;
          if (left > 0) { return; }
          var deletedQids = {};
          var freed = 0;
          var remainingUsed = 0;
          var i;
          for (i = 0; i < allQs.length; i++) {
            var q = allQs[i];
            if (q && str(q.bankKey, '') === key) {
              deletedQids[str(q.qid, '')] = true;
              delete questionMetaCache[str(q.qid, '')];
              cqs.delete(q.qid);
              freed++;
            } else if (q && q.qid) {
              remainingUsed++;
            }
          }
          for (i = 0; i < allCards.length; i++) {
            var c = allCards[i];
            if (c && (deletedQids[str(c.qid, '')] || str(c.bank, '') === key)) {
              cs.delete(c.qid);
            }
          }
          for (i = 0; i < allStates.length; i++) {
            var st = allStates[i];
            if (st && (deletedQids[str(st.qid, '')] || str(st.bank, '') === key)) {
              ss.delete(st.qid);
            }
          }
          var curPrefix = 'bank:' + key + ':';
          for (i = 0; i < allCursors.length; i++) {
            var cur = allCursors[i];
            if (cur && str(cur.key, '').indexOf(curPrefix) === 0) {
              curS.delete(cur.key);
            }
          }
          for (i = 0; i < allMeta.length; i++) {
            var m = allMeta[i];
            if (!m) { continue; }
            if (m.key === 'lastSnapshot' && m.value && deletedQids[str(m.value.qid, '')]) {
              ms.delete('lastSnapshot');
            }
            if (m.key === 'plans' && Array.isArray(m.value)) {
              var nextPlans = [];
              var subPrefix = key + '_s_';
              var chPrefix = key + '_c_';
              for (var pi = 0; pi < m.value.length; pi++) {
                var pl = cloneObj(m.value[pi]);
                if (pl && pl.scope) {
                  var nb = [];
                  var ns = [];
                  var nc = [];
                  var ob = arr(pl.scope.banks);
                  var os = arr(pl.scope.subjects);
                  var oc = arr(pl.scope.chapters);
                  var j;
                  for (j = 0; j < ob.length; j++) { if (ob[j] !== key) { nb.push(ob[j]); } }
                  for (j = 0; j < os.length; j++) { if (str(os[j], '').indexOf(subPrefix) !== 0) { ns.push(os[j]); } }
                  for (j = 0; j < oc.length; j++) { if (str(oc[j], '').indexOf(chPrefix) !== 0) { nc.push(oc[j]); } }
                  pl.scope.banks = nb;
                  pl.scope.subjects = ns;
                  pl.scope.chapters = nc;
                }
                nextPlans.push(pl);
              }
              ms.put({ key: 'plans', value: nextPlans });
            }
          }
          setResult({
            ok: true,
            deletedBankKey: key,
            bankKey: key,
            freedCount: freed,
            quota: buildCustomQuota(remainingUsed)
          });
        }
        idbReadAllFromStore(cqs, function (e, rows) { if (e) { fail(e); return; } allQs = rows; done(); });
        idbReadAllFromStore(cs, function (e, rows) { if (e) { fail(e); return; } allCards = rows; done(); });
        idbReadAllFromStore(ss, function (e, rows) { if (e) { fail(e); return; } allStates = rows; done(); });
        idbReadAllFromStore(curS, function (e, rows) { if (e) { fail(e); return; } allCursors = rows; done(); });
        idbReadAllFromStore(ms, function (e, rows) { if (e) { fail(e); return; } allMeta = rows; done(); });
      };
      rBank.onerror = function () { fail(rBank.error); };
    }).then(function (res) {
      invalidateWorkspaceCache();
      broadcastWorkspaceInvalidate();
      return res;
    });
  }

  function clampNum(v, lo, hi) {
    return Math.max(lo, Math.min(hi, v));
  }

  /* 纯本地判分与轻量 FSRS-5 风格调度：自定义题库作答绝不触碰任何网络接口。 */
  function evalLocalCustomQuestion(q, req) {
    var now = nowSec();
    var prefs = normalizePrefs(req && req.prefs);
    var dayYmd = getDayYmd(now * 1000, prefs.refreshHour);
    var action = str(req && req.action, '').trim();
    var choice = str(req && req.choice, '').trim();
    var rawRating = Math.round(num(req && req.rating, 0));
    var isFlashback = !!(req && req.isFlashback);
    var elapsedMs = Math.max(0, num(req && req.elapsedMs, 0));
    var prevCard = (req && req.card) ? cloneObj(req.card) : null;
    var prevState = (req && req.state) ? cloneObj(req.state) : emptyState(q.qid);
    var isNew = !prevCard;
    var qMode = num(q.qMode, 1);

    var correct = false;
    var grade = 3;
    var needsRating = false;
    var quickSlashed = false;
    var flashbackCapReached = false;
    var correctAnswer = str(q.answer, '');

    if (action === 'master') {
      correct = true;
      grade = 4;
    } else if (action === 'learned') {
      correct = true;
      grade = 3;
    } else if (action === 'dont_know') {
      correct = false;
      grade = 1;
    } else if (action === 'partial') {
      correct = false;
      grade = 2;
    } else if (action === 'guessed') {
      correct = true;
      grade = 2;
    } else if (qMode === 4) {
      if (rawRating >= 1 && rawRating <= 4) {
        grade = rawRating;
        correct = rawRating >= 3;
      } else {
        needsRating = true;
      }
    } else if (qMode === 3) {
      var jChoice = normalizeJudgeToken(choice);
      var jAns = normalizeJudgeToken(correctAnswer);
      correct = jChoice !== '' && jAns !== '' && jChoice === jAns;
      grade = correct ? 3 : 1;
    } else if (qMode === 2) {
      var mChoice = extractAnswerLetters(choice);
      var mAns = extractAnswerLetters(correctAnswer);
      correct = mChoice !== '' && mAns !== '' && mChoice === mAns;
      grade = correct ? 3 : 1;
    } else {
      var sChoice = isPureLetterAnswer(choice) ? extractAnswerLetters(choice) : choice.toUpperCase();
      var sAns = isPureLetterAnswer(correctAnswer) ? extractAnswerLetters(correctAnswer) : correctAnswer.trim().toUpperCase();
      correct = sChoice !== '' && sAns !== '' && sChoice === sAns;
      grade = correct ? 3 : 1;
    }

    if (needsRating) {
      return {
        qid: q.qid,
        bank: q.bankKey,
        chapter: q.chapterId,
        subject: q.subjectId,
        subjectName: q.subjectName,
        chapterName: q.chapterName,
        correct: false,
        correctAnswer: correctAnswer,
        dayYmd: dayYmd,
        isNewLearned: false,
        quickSlashed: false,
        flashbackRejected: false,
        needsRating: true,
        flashbackCapReached: false,
        nextCard: prevCard,
        nextState: prevState,
        nextIntervalDays: 0,
        nextIntervalLabel: ''
      };
    }

    if (prefs.quickSlashEnabled && correct && !isFlashback && !action && rawRating === 0 &&
        elapsedMs >= 1500 && elapsedMs <= 5000) {
      quickSlashed = true;
      grade = 4;
    }

    if (rawRating >= 1 && rawRating <= 4 && !action && qMode !== 4) {
      grade = rawRating;
    }

    var nextState = cloneObj(prevState);
    nextState.qid = q.qid;
    nextState.status = correct ? 1 : 3;
    nextState.lastChoice = choice;
    nextState.lastCorrect = correct;
    nextState.attemptCount = num(nextState.attemptCount, 0) + 1;
    if (!correct) { nextState.wrongCount = num(nextState.wrongCount, 0) + 1; }
    if (action === 'dont_know') { nextState.dontKnowCount = num(nextState.dontKnowCount, 0) + 1; }
    if (action === 'partial') { nextState.partialCount = num(nextState.partialCount, 0) + 1; }
    if (action === 'guessed') { nextState.guessedCount = num(nextState.guessedCount, 0) + 1; }
    if (action === 'master') {
      nextState.directMasterCount = num(nextState.directMasterCount, 0) + 1;
      nextState.graduatedReason = 'mastered';
    }
    if (correct) {
      nextState.streakCorrect = num(nextState.streakCorrect, 0) + 1;
      nextState.bestStreak = Math.max(num(nextState.bestStreak, 0), nextState.streakCorrect);
      if (action !== 'guessed' && action !== 'partial') {
        nextState.cleanStreak = num(nextState.cleanStreak, 0) + 1;
        nextState.lastCleanAt = now;
      } else {
        nextState.cleanStreak = 0;
      }
    } else {
      nextState.streakCorrect = 0;
      nextState.cleanStreak = 0;
    }
    if (!correct || action === 'dont_know') {
      nextState.isWrongBook = true;
    } else if (num(nextState.cleanStreak, 0) >= num(prefs.masterStreakAfterWrong, 4)) {
      nextState.isWrongBook = false;
    }
    nextState.bank = q.bankKey;
    nextState.subject = q.subjectId;
    nextState.chapter = q.chapterId;
    nextState.subjectName = q.subjectName;
    nextState.chapterName = q.chapterName;
    nextState.updatedAt = now;

    /* 同日回闪：连续答对 3 次后出队并顺延至明天复习。 */
    var fbDay = str(prevState.flashbackDay, '');
    var fbStreak = fbDay === dayYmd ? num(prevState.flashbackStreak, 0) : 0;
    var intervalDays = 0;
    var dueAt = now + 60;
    var nextLabel = '稍后回闪';
    var nextCard = prevCard ? cloneObj(prevCard) : {
      qid: q.qid,
      state: 1,
      stability: 0.4,
      difficulty: 5.0,
      reps: 0,
      lapses: 0,
      dueAt: 0,
      lastReviewAt: 0
    };

    if (isFlashback) {
      nextState.flashbackDay = dayYmd;
      nextState.flashbackCount = num(nextState.flashbackCount, 0) + 1;
      if (correct) {
        fbStreak++;
        nextState.flashbackStreak = fbStreak;
        if (fbStreak >= 3) {
          flashbackCapReached = true;
          intervalDays = 1;
          dueAt = dayStartSec(addDaysYmd(dayYmd, 1), prefs.refreshHour) + 6 * 3600;
          nextLabel = '明天复习';
          nextCard.state = 2;
          nextCard.stability = Math.max(1.2, num(nextCard.stability, 0.8) * 1.4);
        } else {
          intervalDays = 0;
          dueAt = now + 60;
          nextLabel = '稍后回闪';
          nextCard.state = 1;
        }
      } else {
        nextState.flashbackStreak = 0;
        intervalDays = 0;
        dueAt = now + 60;
        nextLabel = '稍后回闪';
        nextCard.state = 3;
        nextCard.lapses = num(nextCard.lapses, 0) + 1;
      }
      nextCard.reps = num(nextCard.reps, 0) + 1;
      nextCard.dueAt = dueAt;
      nextCard.lastReviewAt = now;
    } else {
      nextState.flashbackStreak = 0;
      var S0 = [0.4, 0.9, 2.4, 6.2];
      var rTarget = clampNum(num(prefs.rTarget, 0.90), 0.80, 0.95);
      if (isNew) {
        var initS = S0[clampNum(grade, 1, 4) - 1];
        var initD = clampNum(5.0 - 0.8 * (grade - 3), 1, 10);
        nextCard.stability = Math.round(initS * 100) / 100;
        nextCard.difficulty = Math.round(initD * 100) / 100;
        nextCard.reps = 1;
        nextCard.lapses = grade === 1 ? 1 : 0;
        if (action === 'master') {
          nextCard.state = 2;
          nextCard.stability = 30;
          nextCard.graduatedReason = 'mastered';
          intervalDays = 30;
          dueAt = dayStartSec(addDaysYmd(dayYmd, 30), prefs.refreshHour) + 6 * 3600;
          nextLabel = '30 天后复习';
        } else if (grade === 1) {
          nextCard.state = 1;
          intervalDays = 0;
          dueAt = now + 60;
          nextLabel = '稍后回闪';
        } else {
          nextCard.state = 2;
          intervalDays = grade === 4 ? 4 : 1;
          dueAt = dayStartSec(addDaysYmd(dayYmd, intervalDays), prefs.refreshHour) + 6 * 3600;
          nextLabel = intervalDays === 1 ? '明天复习' : (intervalDays + ' 天后复习');
        }
      } else {
        var curS = Math.max(0.4, num(prevCard.stability, 1.0));
        var curD = clampNum(num(prevCard.difficulty, 5.0), 1, 10);
        var elapsedDays = Math.max(0, (now - num(prevCard.lastReviewAt, now)) / 86400);
        var R = Math.pow(1 + (19 / 81) * (elapsedDays / curS), -0.5);
        var nextD = clampNum(curD - 0.6 * (grade - 3) + 0.05 * (5.0 - curD), 1, 10);
        nextCard.difficulty = Math.round(nextD * 100) / 100;
        nextCard.lastR = Math.round(R * 1000) / 1000;
        nextCard.reps = num(prevCard.reps, 0) + 1;
        if (action === 'master') {
          nextCard.state = 2;
          nextCard.stability = Math.max(30, curS);
          nextCard.graduatedReason = 'mastered';
          intervalDays = 30;
          dueAt = dayStartSec(addDaysYmd(dayYmd, 30), prefs.refreshHour) + 6 * 3600;
          nextLabel = '30 天后复习';
        } else if (grade === 1) {
          var lapseS = clampNum(curS * 0.45, 0.4, Math.max(0.4, curS));
          nextCard.stability = Math.round(lapseS * 100) / 100;
          nextCard.lapses = num(prevCard.lapses, 0) + 1;
          nextCard.state = 3;
          intervalDays = 0;
          dueAt = now + 60;
          nextLabel = '稍后回闪';
        } else {
          var hardPenalty = grade === 2 ? 0.8 : 1.0;
          var easyBonus = grade === 4 ? 1.35 : 1.0;
          var gain = Math.exp(1.1) * (11 - nextD) * Math.pow(curS, -0.18) *
            Math.max(0.08, Math.exp(0.85 * (1 - R)) - 1) * hardPenalty * easyBonus;
          var nextS = clampNum(Math.max(curS * (grade === 2 ? 1.15 : 1.3), curS * (1 + gain)), 0.4, 3650);
          nextCard.stability = Math.round(nextS * 100) / 100;
          nextCard.state = 2;
          intervalDays = Math.max(1, Math.round((81 / 19) * nextS * (Math.pow(rTarget, -2) - 1)));
          if (grade === 4) { intervalDays = Math.max(2, intervalDays); }
          dueAt = dayStartSec(addDaysYmd(dayYmd, intervalDays), prefs.refreshHour) + 6 * 3600;
          nextLabel = intervalDays === 1 ? '明天复习' : (intervalDays + ' 天后复习');
        }
      }
      nextCard.dueAt = dueAt;
      nextCard.lastReviewAt = now;
    }

    nextCard.qid = q.qid;
    nextCard.bank = q.bankKey;
    nextCard.subject = q.subjectId;
    nextCard.chapter = q.chapterId;
    nextCard.subjectName = q.subjectName;
    nextCard.chapterName = q.chapterName;

    return {
      qid: q.qid,
      bank: q.bankKey,
      chapter: q.chapterId,
      subject: q.subjectId,
      subjectName: q.subjectName,
      chapterName: q.chapterName,
      correct: correct,
      correctAnswer: correctAnswer,
      dayYmd: dayYmd,
      isNewLearned: isNew && !isFlashback,
      quickSlashed: quickSlashed,
      nextCard: nextCard,
      nextState: nextState,
      flashbackRejected: false,
      needsRating: false,
      flashbackCapReached: flashbackCapReached,
      nextIntervalDays: intervalDays,
      nextIntervalLabel: nextLabel
    };
  }

  /* -- 5. 路由处理器 ------------------------------------------------ */

  function handleBlocked(feature, customMsg) {
    var label = featureLabel(feature);
    var msg = customMsg || ('游客不可用「' + label + '」— 如需 AI 错因解析、云端同步、划词批注与全题库，请联系站长获取身份令牌');
    if (typeof window !== 'undefined' && typeof window.__qzGuestBlocked === 'function') {
      try { window.__qzGuestBlocked(feature, msg); } catch (e0) {}
    } else {
      showBlockedModal(feature, msg);
    }
    return Promise.reject(makeErr(msg, 403, { error: msg, blocked: true, feature: str(feature, '') }));
  }

  function matchPlanSub(pathname) {
    var m = pathname.match(/^\/api\/blog\/quiz\/plans\/([^\/]+)(?:\/(.+))?$/);
    if (!m) { return null; }
    var id = m[1];
    try { id = decodeURIComponent(id); } catch (e0) {}
    return { planId: id, sub: str(m[2], '') };
  }

  function routeBootstrap() {
    return readWorkspace().then(function (ws) {
      var now = nowSec();
      var todayYmd = getDayYmd(now * 1000, ws.prefs.refreshHour);
      var idx = getWorkspaceIndexes(ws);
      var logsMap = idx.logsMap;
      var todayLog = normLog(logsMap[todayYmd], todayYmd);
      var plans = ensureActivePlans(ws, now, idx);
      var activePlan = plans.length ? plans[0] : null;
      var i;
      for (i = 0; i < plans.length; i++) {
        if (plans[i].isActive) { activePlan = plans[i]; break; }
      }
      var prefsOut = ws.prefs;
      if (activePlan && str(prefsOut.activePlanId, '') !== str(activePlan.planId, '')) {
        prefsOut = cloneObj(prefsOut);
        prefsOut.activePlanId = activePlan.planId;
      }

      var bankStats = {
        kaoyan: { done: 0, correct: 0, wrong: 0 },
        practitioner: { done: 0, correct: 0, wrong: 0 }
      };
      for (i = 0; i < ws.customBanks.length; i++) {
        var cbInit = ws.customBanks[i];
        if (cbInit && cbInit.bankKey) {
          bankStats[cbInit.bankKey] = { done: 0, correct: 0, wrong: 0 };
        }
      }
      var wrongBookCount = 0;
      var favoriteCount = 0;
      var totalDone = 0;
      var totalCorrect = 0;

      for (i = 0; i < ws.states.length; i++) {
        var st = ws.states[i];
        if (!st) { continue; }
        var bk = str(st.bank || st.bankKey, '');
        if (num(st.isDup, 0) !== 1 && st.isWrongBook === true) { wrongBookCount++; }
        if (num(st.isDup, 0) !== 1 && st.isFavorite === true) { favoriteCount++; }
        if (num(st.attemptCount, 0) > 0) {
          totalDone++;
          if (st.lastCorrect === true) { totalCorrect++; }
          if (hasOwn(bankStats, bk)) {
            bankStats[bk].done++;
            if (st.lastCorrect === true) { bankStats[bk].correct++; }
            else { bankStats[bk].wrong++; }
          }
        }
      }

      var banks = [];
      for (i = 0; i < WHITELIST_BANK_LIST.length; i++) {
        var b = WHITELIST_BANK_LIST[i];
        var bs = bankStats[b.bankKey];
        banks.push({
          bankKey: b.bankKey,
          name: b.name,
          subjectLabel: b.subjectLabel,
          chapterLabel: b.chapterLabel,
          questionCount: b.questionCount,
          doneCount: bs.done,
          correctCount: bs.correct,
          wrongCount: bs.wrong,
          isCustom: false
        });
      }
      for (i = 0; i < ws.customBanks.length; i++) {
        var cb = ws.customBanks[i];
        if (!cb || !cb.bankKey) { continue; }
        banks.push(buildCustomBankSummary(cb, bankStats[cb.bankKey]));
      }

      var dailyStats = buildDailyStats(todayLog, activePlan ? activePlan.planId : '');
      var todayDone = unionCount(todayLog.newQids, todayLog.reviewQids);
      return {
        available: true,
        authenticated: true,
        isGuest: true,
        gateEnabled: false,
        relatedNotesEnabled: false,
        profileHint: '游客本地模式',
        banks: banks,
        customBankQuota: buildCustomQuota(ws.customQuestions.length),
        prefs: prefsOut,
        plans: plans,
        wrongBookCount: wrongBookCount,
        favoriteCount: favoriteCount,
        totalDone: totalDone,
        totalCorrect: totalCorrect,
        todayDone: todayDone,
        todayCorrect: todayLog.correctDone,
        isOwner: false,
        profileTodayUniqueDone: todayDone,
        dailyStats: dailyStats,
        daily: dailyStats
      };
    });
  }

  function routePrefs(method, body) {
    if (method === 'GET') {
      if (workspaceCache) { return Promise.resolve(cloneObj(workspaceCache.prefs)); }
      return ensureSeeded().then(function () {
        return metaGet('prefs', defaultPrefs()).then(normalizePrefs);
      });
    }
    var writtenPrefs = null;
    return ensureSeeded().then(function () {
      return runWriteTx(['meta'], function (tx, setResult, fail) {
        var ms = tx.objectStore('meta');
        var r = ms.get('prefs');
        r.onsuccess = function () {
          var cur = (r.result && hasOwn(r.result, 'value')) ? r.result.value : defaultPrefs();
          var merged = cloneObj(cur);
          var patch = body && typeof body === 'object' ? body : {};
          for (var k in patch) {
            if (hasOwn(patch, k)) { merged[k] = patch[k]; }
          }
          var next = normalizePrefs(merged);
          writtenPrefs = next;
          ms.put({ key: 'prefs', value: next });
          setResult({ ok: true, prefs: next });
        };
        r.onerror = function () { fail(r.error); };
      });
    }).then(function (res) {
      bumpWorkspaceWriteVersion();
      if (writtenPrefs) { cacheSetMeta('prefs', writtenPrefs); }
      broadcastWorkspaceInvalidate();
      return res;
    });
  }

  function routeListPlans() {
    return readWorkspace().then(function (ws) {
      return { items: ensureActivePlans(ws, nowSec(), getWorkspaceIndexes(ws)) };
    });
  }

  function routeUpsertPlan(planIdFromUrl, body) {
    var payload = body && typeof body === 'object' ? body : {};
    var checked = sanitizeScope(payload.scope);
    if (checked.invalidBank) {
      return handleBlocked('bank');
    }
    var scope = checked.scope;
    if (!scope.banks.length && !scope.subjects.length && !scope.chapters.length) {
      scope.banks = ['kaoyan'];
    }
    var pid = str(planIdFromUrl || payload.planId, '').trim();
    if (!pid) {
      pid = 'guest_plan_' + Date.now().toString(36) + '_' + Math.floor(Math.random() * 1000);
    }
    var dailyNew = normalizeQty(payload.dailyNew, 20);
    var dailyReview = normalizeQty(payload.dailyReview, 20);
    var setActive = payload.setActive !== false;

    return readWorkspace().then(function (ws) {
      var list = cloneObj(arr(ws.plans));
      var existingIdx = -1;
      for (var i = 0; i < list.length; i++) {
        if (list[i] && list[i].planId === pid) { existingIdx = i; break; }
      }
      var ts = nowSec();
      var base = existingIdx >= 0 ? cloneObj(list[existingIdx]) : defaultPlan();
      base.planId = pid;
      base.name = str(payload.name, base.name || '体验学习计划').trim() || '体验学习计划';
      base.scope = scope;
      base.qModes = arr(payload.qModes);
      base.typeStrs = arr(payload.typeStrs);
      base.dailyNew = dailyNew;
      base.dailyReview = dailyReview;
      base.skipTomorrowOnFirstRight = !!payload.skipTomorrowOnFirstRight;
      base.batchSize = dailyNew;
      base.quotaMode = 'fixed';
      base.drawMode = str(payload.drawMode, base.drawMode || 'order');
      base.updatedAt = ts;
      if (existingIdx < 0) { base.createdAt = ts; }

      if (existingIdx >= 0) { list[existingIdx] = base; }
      else { list.push(base); }

      var nextPrefs = cloneObj(ws.prefs);
      if (setActive || !nextPrefs.activePlanId) {
        nextPrefs.activePlanId = pid;
      }

      return runWriteTx(['meta'], function (tx, setResult) {
        var ms = tx.objectStore('meta');
        ms.put({ key: 'plans', value: list });
        ms.put({ key: 'prefs', value: nextPrefs });
        setResult(base);
      }).then(function () {
        bumpWorkspaceWriteVersion();
        cacheSetMeta('plans', list);
        cacheSetMeta('prefs', nextPrefs);
        broadcastWorkspaceInvalidate();
        base.isActive = base.planId === nextPrefs.activePlanId;
        var viewWs = {
          cards: ws.cards,
          states: ws.states,
          dailyLogs: ws.dailyLogs,
          customBanks: ws.customBanks,
          customQuestions: ws.customQuestions,
          plans: list,
          prefs: nextPrefs
        };
        return hydratePlan(base, viewWs, ts);
      });
    });
  }

  function routeDeletePlan(planId, query) {
    var resetSRS = str(query && query.reset_srs, '') === '1';
    var deletedQids = [];
    var nextPlansRef = null;
    var nextPrefsRef = null;
    return readWorkspace().then(function (ws) {
      var list = [];
      var removed = null;
      for (var i = 0; i < ws.plans.length; i++) {
        var p = ws.plans[i];
        if (p && p.planId === planId) { removed = p; continue; }
        list.push(p);
      }
      var nextPrefs = cloneObj(ws.prefs);
      if (nextPrefs.activePlanId === planId) {
        nextPrefs.activePlanId = list.length ? str(list[0].planId, '') : '';
      }
      nextPlansRef = list;
      nextPrefsRef = nextPrefs;
      return runWriteTx(['meta', 'cards'], function (tx, setResult) {
        var ms = tx.objectStore('meta');
        ms.put({ key: 'plans', value: list });
        ms.put({ key: 'prefs', value: nextPrefs });
        if (resetSRS && removed) {
          var cs = tx.objectStore('cards');
          for (var j = 0; j < ws.cards.length; j++) {
            var c = ws.cards[j];
            if (c && recordMatchesScope(c, removed.scope)) {
              deletedQids.push(c.qid);
              cs.delete(c.qid);
            }
          }
        }
        setResult({ ok: true });
      }).then(function (res) {
        bumpWorkspaceWriteVersion();
        cacheSetMeta('plans', nextPlansRef);
        cacheSetMeta('prefs', nextPrefsRef);
        if (deletedQids.length && workspaceCache) {
          var delSet = {};
          for (var k = 0; k < deletedQids.length; k++) { delSet[str(deletedQids[k], '')] = true; }
          var kept = [];
          var cards = arr(workspaceCache.cards);
          for (var ci = 0; ci < cards.length; ci++) {
            if (cards[ci] && delSet[str(cards[ci].qid, '')]) { continue; }
            kept.push(cards[ci]);
          }
          workspaceCache.cards = kept;
          workspaceIndexCache = null;
        }
        broadcastWorkspaceInvalidate();
        return res;
      });
    });
  }

  function routeActivatePlan(planId) {
    return readWorkspace().then(function (ws) {
      var target = null;
      for (var i = 0; i < ws.plans.length; i++) {
        if (ws.plans[i] && ws.plans[i].planId === planId) {
          target = cloneObj(ws.plans[i]);
          break;
        }
      }
      if (!target) {
        return Promise.reject(makeErr('计划不存在', 404));
      }
      var nextPrefs = cloneObj(ws.prefs);
      nextPrefs.activePlanId = planId;
      return runWritePut('meta', { key: 'prefs', value: nextPrefs }).then(function () {
        bumpWorkspaceWriteVersion();
        cacheSetMeta('prefs', nextPrefs);
        broadcastWorkspaceInvalidate();
        target.isActive = true;
        var viewWs = {
          cards: ws.cards,
          states: ws.states,
          dailyLogs: ws.dailyLogs,
          customBanks: ws.customBanks,
          customQuestions: ws.customQuestions,
          plans: ws.plans,
          prefs: nextPrefs
        };
        return hydratePlan(target, viewWs, nowSec());
      });
    });
  }

  function routePlanEstimate(body) {
    var payload = body && typeof body === 'object' ? body : {};
    var checked = sanitizeScope(payload.scope);
    if (checked.invalidBank) { return handleBlocked('bank'); }
    return readWorkspace().then(function (ws) {
      var total = scopeTotalCount(checked.scope, ws, getWorkspaceIndexes(ws).customBanksMap);
      var learned = 0;
      for (var i = 0; i < ws.cards.length; i++) {
        if (recordMatchesScope(ws.cards[i], checked.scope)) { learned++; }
      }
      var unlearned = Math.max(0, total - learned);
      return {
        count: total,
        totalInScope: total,
        learnedInScope: learned,
        unlearned: unlearned,
        byTypeBreakdown: [],
        scopeHintCode: unlearned === 0 ? 'exhausted' : (total < 30 ? 'low_scope_volume' : '')
      };
    });
  }

  function findPlan(ws, planId, ctx) {
    var plans = ensureActivePlans(ws, nowSec(), ctx);
    var i;
    for (i = 0; i < plans.length; i++) {
      if (plans[i].planId === planId) { return plans[i]; }
    }
    if (plans.length) { return plans[0]; }
    return hydratePlan(defaultPlan(), ws, nowSec(), ctx);
  }

  function fetchMixedCardsBatch(qids, customQMap) {
    var list = dedupeStrings(arr(qids));
    if (!list.length) { return Promise.resolve([]); }
    var localQs = [];
    var remoteQids = [];
    for (var i = 0; i < list.length; i++) {
      var id = list[i];
      if (customQMap && customQMap[id]) {
        localQs.push(cloneObj(customQMap[id]));
      } else if (!isCustomQuestionId(id)) {
        remoteQids.push(id);
      }
    }
    if (!remoteQids.length) {
      return Promise.resolve(localQs);
    }
    return fetchCardsBatch(remoteQids).then(function (remoteQs) {
      return localQs.concat(arr(remoteQs));
    });
  }

  function routePlanQueue(planId, query) {
    var kind = str(query && query.kind, 'all').toLowerCase();
    var exclArr = splitCsv(query && query.exclude);
    var excludeSet = {};
    for (var ei = 0; ei < exclArr.length; ei++) {
      excludeSet[exclArr[ei]] = true;
    }

    return readWorkspace().then(function (ws) {
      var now = nowSec();
      var idx = getWorkspaceIndexes(ws);
      var plan = findPlan(ws, planId, idx);
      var cardsMap = idx.cardsMap;
      var statesMap = idx.statesMap;
      var cursorsMap = idx.cursorsMap;
      var customQMap = idx.customQMap;

      var wantReview = (kind === 'review' || kind === 'all') ? Math.min(MAX_BATCH, plan.todayRemReview || plan.dailyReview) : 0;
      var wantNew = (kind === 'new' || kind === 'all') ? Math.min(MAX_BATCH, plan.todayRemNew || plan.dailyNew) : 0;
      if (kind === 'all' && wantReview + wantNew > MAX_BATCH) {
        wantNew = Math.max(0, MAX_BATCH - wantReview);
      }

      var dueCards = wantReview > 0
        ? collectDueReviews(plan, ws.cards, statesMap, excludeSet, wantReview, now)
        : [];
      var dueQids = [];
      for (var di = 0; di < dueCards.length; di++) {
        dueQids.push(dueCards[di].qid);
        excludeSet[dueCards[di].qid] = true;
      }

      var reviewPromise = dueQids.length ? fetchMixedCardsBatch(dueQids, customQMap) : Promise.resolve([]);
      var newPromise = wantNew > 0
        ? pullNewQuestions(plan, cardsMap, statesMap, cursorsMap, excludeSet, wantNew, ws.customQuestions)
        : Promise.resolve({ questions: [], hasMore: false });

      return Promise.all([reviewPromise, newPromise]).then(function (res) {
        var revRaw = res[0];
        var newRes = res[1];
        var revQs = [];
        for (var i = 0; i < revRaw.length; i++) {
          var rq = revRaw[i];
          if (!rq || !rq.qid) { continue; }
          revQs.push(normQuestionDTO(rq, statesMap[rq.qid] || null, cardsMap[rq.qid] || null));
        }
        var newQs = newRes.questions;
        var combined = revQs.concat(newQs);
        var remReview = Math.max(0, plan.totalDueInScope - revQs.length);
        var remNew = Math.max(0, plan.unlearned - newQs.length);
        var hasMore = (kind === 'review')
          ? remReview > 0 && revQs.length > 0
          : (kind === 'new'
            ? (newRes.hasMore && remNew > 0 && newQs.length > 0)
            : ((remReview > 0 || (newRes.hasMore && remNew > 0)) && combined.length > 0));

        return {
          plan: plan,
          reviewCount: revQs.length,
          newCount: newQs.length,
          questions: combined,
          remainingNew: remNew,
          remainingReview: remReview,
          totalRemaining: remNew + remReview,
          hasMore: hasMore,
          isExtraGroup: false
        };
      });
    });
  }

  function routePlanExtraGroup(planId, query) {
    return readWorkspace().then(function (ws) {
      var now = nowSec();
      var idx = getWorkspaceIndexes(ws);
      var plan = findPlan(ws, planId, idx);
      var size = normalizeExtraSize(query && query.size ? query.size : ws.prefs.extraGroupSize);
      var cardsMap = idx.cardsMap;
      var statesMap = idx.statesMap;
      var cursorsMap = idx.cursorsMap;
      var customQMap = idx.customQMap;
      var excludeSet = {};
      var exclArr = splitCsv(query && query.exclude);
      for (var ei = 0; ei < exclArr.length; ei++) {
        excludeSet[exclArr[ei]] = true;
      }

      return pullNewQuestions(plan, cardsMap, statesMap, cursorsMap, excludeSet, size, ws.customQuestions).then(function (newRes) {
        var list = newRes.questions.slice(0, size);
        var remain = size - list.length;
        if (remain <= 0) {
          return {
            plan: plan,
            reviewCount: 0,
            newCount: list.length,
            questions: list,
            remainingNew: Math.max(0, plan.unlearned - list.length),
            remainingReview: plan.totalDueInScope,
            totalRemaining: Math.max(0, plan.unlearned - list.length) + plan.totalDueInScope,
            hasMore: false,
            isExtraGroup: true
          };
        }
        var dueCards = collectDueReviews(plan, ws.cards, statesMap, excludeSet, remain, now);
        var dueQids = [];
        for (var i = 0; i < dueCards.length; i++) {
          dueQids.push(dueCards[i].qid);
        }
        if (!dueQids.length) {
          return {
            plan: plan,
            reviewCount: 0,
            newCount: list.length,
            questions: list,
            remainingNew: 0,
            remainingReview: 0,
            totalRemaining: 0,
            hasMore: false,
            isExtraGroup: true
          };
        }
        return fetchMixedCardsBatch(dueQids, customQMap).then(function (rawRev) {
          var revQs = [];
          for (var j = 0; j < rawRev.length; j++) {
            var rq = rawRev[j];
            if (!rq || !rq.qid) { continue; }
            revQs.push(normQuestionDTO(rq, statesMap[rq.qid] || null, cardsMap[rq.qid] || null));
          }
          var merged = list.concat(revQs).slice(0, size);
          return {
            plan: plan,
            reviewCount: merged.length - list.length,
            newCount: list.length,
            questions: merged,
            remainingNew: 0,
            remainingReview: Math.max(0, plan.totalDueInScope - revQs.length),
            totalRemaining: Math.max(0, plan.totalDueInScope - revQs.length),
            hasMore: false,
            isExtraGroup: true
          };
        });
      });
    });
  }

  function mergeEvalState(nextState, prevState, qid, extra) {
    var base = prevState ? cloneObj(prevState) : emptyState(qid);
    var incoming = nextState && typeof nextState === 'object' ? cloneObj(nextState) : {};
    for (var k in incoming) {
      if (hasOwn(incoming, k) && incoming[k] !== undefined) {
        base[k] = incoming[k];
      }
    }
    base.qid = str(base.qid || qid, '');
    base.updatedAt = num(base.updatedAt, nowSec());
    return attachMeta(base, qid, extra, prevState, null);
  }

  function mergeEvalCard(nextCard, prevCard, qid, extra, nextIntervalLabel, nextIntervalDays) {
    if (!nextCard || typeof nextCard !== 'object') { return null; }
    var card = cloneObj(nextCard);
    card.qid = str(card.qid || qid, '');
    if (nextIntervalLabel !== undefined && nextIntervalLabel !== null && nextIntervalLabel !== '') {
      card.nextLabel = str(nextIntervalLabel, '');
    }
    if (nextIntervalDays !== undefined && nextIntervalDays !== null) {
      card.nextIntervalDays = num(nextIntervalDays, 0);
    }
    return attachMeta(card, qid, extra, prevCard, null);
  }

  function readAnswerSnapshot(qid) {
    if (workspaceCache) {
      var idx = getWorkspaceIndexes(workspaceCache);
      return Promise.resolve({
        card: cloneObj(idx.cardsMap[qid] || null),
        state: cloneObj(idx.statesMap[qid] || null),
        prefs: cloneObj(workspaceCache.prefs),
        customQ: cloneObj(idx.customQMap[qid] || null)
      });
    }
    return readWorkspace().then(function (ws) {
      var wIdx = getWorkspaceIndexes(ws);
      return {
        card: cloneObj(wIdx.cardsMap[qid] || null),
        state: cloneObj(wIdx.statesMap[qid] || null),
        prefs: cloneObj(ws.prefs),
        customQ: cloneObj(wIdx.customQMap[qid] || null)
      };
    });
  }

  /* 作答流程：先从缓存/单次读取拿前态（含本地 custom_questions 命中检查）->
     自定义题走纯本地判分与轻量 FSRS-5，官方题释放事务后调用 /guest/eval ->
     再开独立 readwrite 事务重读累加写回，成功后同步更新缓存并广播失效。 */
  function routeAnswer(body, hooks) {
    var payload = body && typeof body === 'object' ? body : {};
    var qid = str(payload.qid, '').trim();
    if (!qid) { return Promise.reject(makeErr('缺少题目编号', 400)); }

    return readAnswerSnapshot(qid).then(function (snap) {
      var evalBody = {
        qid: qid,
        choice: str(payload.choice, ''),
        mode: str(payload.mode, ''),
        rating: num(payload.rating, 0),
        action: str(payload.action, ''),
        isFlashback: !!payload.isFlashback,
        flashbackSeq: num(payload.flashbackSeq, 0),
        elapsedMs: num(payload.elapsedMs, 0),
        card: snap.card,
        state: snap.state,
        prefs: snap.prefs
      };
      var evalPromise;
      if (snap.customQ) {
        evalPromise = Promise.resolve(evalLocalCustomQuestion(snap.customQ, evalBody));
      } else if (isCustomQuestionId(qid)) {
        return Promise.reject(makeErr('本地自定义题目不存在或已删除', 404));
      } else {
        evalPromise = guestBackend('POST', '/eval', evalBody, hooks);
      }
      return evalPromise.then(function (res) {
        var targetDay = str(res && res.dayYmd, getDayYmd(Date.now(), snap.prefs.refreshHour));
        var extraMeta = {
          bank: str(res && (res.bank || res.bankKey), ''),
          subject: str(res && (res.subject || res.subjectId), ''),
          chapter: str(res && (res.chapter || res.chapterId), ''),
          subjectName: str(res && res.subjectName, ''),
          chapterName: str(res && res.chapterName, '')
        };
        var writtenCard = null;
        var writtenState = null;
        var writtenLog = null;
        var wroteLog = false;
        var didWrite = false;

        /* 独立 readwrite 事务：重读当前卡片/状态/日日志，避免双开标签页覆盖。 */
        return runWriteTx(['cards', 'states', 'daily_logs', 'meta'], function (tx, setResult, fail) {
          var cs = tx.objectStore('cards');
          var ss = tx.objectStore('states');
          var ds = tx.objectStore('daily_logs');
          var ms = tx.objectStore('meta');
          var rCurCard = cs.get(qid);
          var rCurState = ss.get(qid);
          var rCurLog = ds.get(targetDay);
          var left = 3;
          var curCard = null;
          var curState = null;
          var curLog = null;

          function commit() {
            left--;
            if (left > 0) { return; }
            var logObj = normLog(curLog, targetDay);
            var rejected = !!(res && res.flashbackRejected);
            var needsRating = !!(res && res.needsRating);
            var capReached = !!(res && res.flashbackCapReached);

            if (rejected || needsRating) {
              setResult({
                qid: str(res && res.qid, qid),
                correct: !!(res && res.correct),
                correctAnswer: str(res && res.correctAnswer, ''),
                userState: curState || emptyState(qid),
                srs: curCard || null,
                flashbackRejected: rejected,
                needsRating: needsRating,
                flashbackCapReached: capReached,
                quickSlashed: !!(res && res.quickSlashed),
                attemptId: str(payload.attemptId, ''),
                dailyStats: buildDailyStats(logObj, payload.planId)
              });
              return;
            }

            didWrite = true;
            var lastSnapshot = {
              qid: qid,
              dayYmd: targetDay,
              prevCard: curCard ? cloneObj(curCard) : null,
              prevState: curState ? cloneObj(curState) : null,
              prevLog: cloneObj(logObj),
              attemptId: str(payload.attemptId, ''),
              createdAt: nowSec()
            };
            ms.put({ key: 'lastSnapshot', value: lastSnapshot });

            var nextState = mergeEvalState(res && res.nextState, curState, qid, extraMeta);
            var nextCard = mergeEvalCard(
              res && res.nextCard,
              curCard,
              qid,
              extraMeta,
              res && res.nextIntervalLabel,
              res && res.nextIntervalDays
            );
            /* 若服务端未返回 nextCard 的字段，补齐与 nextState 一致的归属缓存。 */
            if (nextCard) {
              attachMeta(nextCard, qid, nextState, curCard, null);
              cs.put(nextCard);
            }
            if (nextState) {
              attachMeta(nextState, qid, nextCard, curState, null);
              ss.put(nextState);
            }
            writtenCard = nextCard || null;
            writtenState = nextState || null;

            if (!capReached) {
              var seenToday = hasString(logObj.newQids, qid) || hasString(logObj.reviewQids, qid);
              if (!seenToday) {
                if (res && res.isNewLearned === true) {
                  logObj.newQids.push(qid);
                  logObj.newDone = logObj.newQids.length;
                } else {
                  logObj.reviewQids.push(qid);
                  logObj.reviewDone = logObj.reviewQids.length;
                }
                if (str(payload.action, '') !== 'learned') {
                  if (res && res.correct === true) { logObj.correctDone++; }
                  else { logObj.wrongDone++; }
                }
              }
              ds.put(logObj);
              writtenLog = logObj;
              wroteLog = true;
            }

            setResult({
              qid: str(res && res.qid, qid),
              correct: !!(res && res.correct),
              correctAnswer: str(res && res.correctAnswer, ''),
              userState: nextState,
              srs: nextCard || null,
              flashbackRejected: false,
              needsRating: false,
              flashbackCapReached: capReached,
              quickSlashed: !!(res && res.quickSlashed),
              attemptId: str(payload.attemptId, ''),
              dailyStats: buildDailyStats(logObj, payload.planId)
            });
          }

          rCurCard.onsuccess = function () { curCard = rCurCard.result || null; commit(); };
          rCurCard.onerror = function () { fail(rCurCard.error); };
          rCurState.onsuccess = function () { curState = rCurState.result || null; commit(); };
          rCurState.onerror = function () { fail(rCurState.error); };
          rCurLog.onsuccess = function () { curLog = rCurLog.result || null; commit(); };
          rCurLog.onerror = function () { fail(rCurLog.error); };
        }).then(function (out) {
          if (didWrite) {
            bumpWorkspaceWriteVersion();
            if (writtenCard) { cacheUpsert('cards', 'qid', writtenCard); }
            if (writtenState) { cacheUpsert('states', 'qid', writtenState); }
            if (wroteLog && writtenLog) { cacheUpsert('dailyLogs', 'dayYmd', writtenLog); }
            broadcastWorkspaceInvalidate();
          }
          return out;
        });
      });
    });
  }

  /* 撤回：零网络请求，直接用本地 1 步快照回写 IndexedDB。 */
  function routeRetract(body) {
    var payload = body && typeof body === 'object' ? body : {};
    var reqQid = str(payload.qid, '').trim();
    var reason = str(payload.reason, 'misclick');
    var planId = str(payload.planId, '');
    var didRevert = false;
    var revertedSnap = null;
    var restoredLogRef = null;

    return runWriteTx(['cards', 'states', 'daily_logs', 'meta'], function (tx, setResult, fail) {
      var cs = tx.objectStore('cards');
      var ss = tx.objectStore('states');
      var ds = tx.objectStore('daily_logs');
      var ms = tx.objectStore('meta');
      var rSnap = ms.get('lastSnapshot');
      rSnap.onsuccess = function () {
        var snap = (rSnap.result && hasOwn(rSnap.result, 'value')) ? rSnap.result.value : null;
        if (!snap || !snap.qid || (reqQid && snap.qid !== reqQid)) {
          var fallbackQid = reqQid || (snap ? str(snap.qid, '') : '');
          var rCard = fallbackQid ? cs.get(fallbackQid) : null;
          var rState = fallbackQid ? ss.get(fallbackQid) : null;
          if (!rCard || !rState) {
            setResult({
              ok: false,
              qid: fallbackQid,
              reverted: false,
              reason: reason,
              restoredSrs: null,
              restoredUserState: emptyState(fallbackQid)
            });
            return;
          }
          var wait = 2;
          var curC = null;
          var curS = null;
          var doneNo = function () {
            wait--;
            if (wait > 0) { return; }
            setResult({
              ok: false,
              qid: fallbackQid,
              reverted: false,
              reason: reason,
              restoredSrs: curC,
              restoredUserState: curS || emptyState(fallbackQid)
            });
          };
          rCard.onsuccess = function () { curC = rCard.result || null; doneNo(); };
          rCard.onerror = function () { fail(rCard.error); };
          rState.onsuccess = function () { curS = rState.result || null; doneNo(); };
          rState.onerror = function () { fail(rState.error); };
          return;
        }

        if (snap.prevCard) { cs.put(snap.prevCard); }
        else { cs.delete(snap.qid); }

        if (snap.prevState) { ss.put(snap.prevState); }
        else { ss.delete(snap.qid); }

        var restoredLog = snap.prevLog ? normLog(snap.prevLog, snap.dayYmd) : emptyDailyLog(snap.dayYmd);
        if (snap.dayYmd) {
          ds.put(restoredLog);
        }
        ms.delete('lastSnapshot');
        didRevert = true;
        revertedSnap = snap;
        restoredLogRef = restoredLog;

        setResult({
          ok: true,
          qid: snap.qid,
          reverted: true,
          reason: reason,
          restoredSrs: snap.prevCard || null,
          restoredUserState: snap.prevState || emptyState(snap.qid),
          dailyStats: buildDailyStats(restoredLog, planId)
        });
      };
      rSnap.onerror = function () { fail(rSnap.error); };
    }).then(function (res) {
      if (didRevert && revertedSnap) {
        bumpWorkspaceWriteVersion();
        if (revertedSnap.prevCard) { cacheUpsert('cards', 'qid', revertedSnap.prevCard); }
        else { cacheDelete('cards', 'qid', revertedSnap.qid); }
        if (revertedSnap.prevState) { cacheUpsert('states', 'qid', revertedSnap.prevState); }
        else { cacheDelete('states', 'qid', revertedSnap.qid); }
        if (revertedSnap.dayYmd && restoredLogRef) { cacheUpsert('dailyLogs', 'dayYmd', restoredLogRef); }
        broadcastWorkspaceInvalidate();
      }
      return res;
    });
  }

  function routeSRSAdjust(body, hooks) {
    var payload = body && typeof body === 'object' ? body : {};
    var qid = str(payload.qid, '').trim();
    var action = str(payload.action, '').trim();
    var rating = num(payload.rating, 0);
    if (!qid) { return Promise.reject(makeErr('缺少题目编号', 400)); }

    if (action === 'unmaster') {
      var wroteState = null;
      var wroteCard = null;
      var removedCard = false;
      var changed = false;
      return runWriteTx(['cards', 'states'], function (tx, setResult, fail) {
        var cs = tx.objectStore('cards');
        var ss = tx.objectStore('states');
        var rC = cs.get(qid);
        var rS = ss.get(qid);
        var left = 2;
        var curC = null;
        var curS = null;
        function apply() {
          left--;
          if (left > 0) { return; }
          changed = true;
          var stateObj = curS ? cloneObj(curS) : emptyState(qid);
          stateObj.graduatedReason = '';
          stateObj.updatedAt = nowSec();
          attachMeta(stateObj, qid, null, curC, null);
          ss.put(stateObj);
          wroteState = stateObj;

          if (!curC || (num(curC.reps, 0) <= 1 && num(stateObj.directMasterCount, 0) > 0)) {
            if (curC) { cs.delete(qid); removedCard = true; }
            setResult({
              qid: qid,
              state: 0,
              stability: 0,
              difficulty: 0,
              reps: 0,
              lapses: 0,
              dueAt: 0,
              nextLabel: '待自评',
              unmasteredToPending: true
            });
            return;
          }
          var nextC = cloneObj(curC);
          nextC.graduatedReason = '';
          nextC.state = 2;
          nextC.dueAt = nowSec();
          nextC.nextLabel = '今日复习';
          nextC.unmasteredToPending = false;
          attachMeta(nextC, qid, stateObj, null, null);
          cs.put(nextC);
          wroteCard = nextC;
          setResult(nextC);
        }
        rC.onsuccess = function () { curC = rC.result || null; apply(); };
        rC.onerror = function () { fail(rC.error); };
        rS.onsuccess = function () { curS = rS.result || null; apply(); };
        rS.onerror = function () { fail(rS.error); };
      }).then(function (res) {
        if (changed) {
          bumpWorkspaceWriteVersion();
          if (wroteState) { cacheUpsert('states', 'qid', wroteState); }
          if (wroteCard) { cacheUpsert('cards', 'qid', wroteCard); }
          else if (removedCard) { cacheDelete('cards', 'qid', qid); }
          broadcastWorkspaceInvalidate();
        }
        return res;
      });
    }

    return ensureSeeded().then(function () {
      return idbTx(['cards', 'states', 'meta', 'custom_questions'], 'readonly', function (tx, setResult, fail) {
        var rC = tx.objectStore('cards').get(qid);
        var rS = tx.objectStore('states').get(qid);
        var rP = tx.objectStore('meta').get('prefs');
        var rQ = tx.objectStore('custom_questions').get(qid);
        var left = 4;
        var out = { card: null, state: null, prefs: defaultPrefs(), customQ: null };
        function done() {
          left--;
          if (left === 0) { out.prefs = normalizePrefs(out.prefs); setResult(out); }
        }
        rC.onsuccess = function () { out.card = rC.result || null; done(); };
        rC.onerror = function () { fail(rC.error); };
        rS.onsuccess = function () { out.state = rS.result || null; done(); };
        rS.onerror = function () { fail(rS.error); };
        rQ.onsuccess = function () { out.customQ = rQ.result || null; done(); };
        rQ.onerror = function () { fail(rQ.error); };
        rP.onsuccess = function () { out.prefs = (rP.result && rP.result.value) || defaultPrefs(); done(); };
        rP.onerror = function () { fail(rP.error); };
      });
    }).then(function (snap) {
      var evalBody = {
        qid: qid,
        choice: '',
        mode: 'srs',
        rating: rating,
        action: action,
        isFlashback: false,
        flashbackSeq: 0,
        elapsedMs: 0,
        card: snap.card,
        state: snap.state,
        prefs: snap.prefs
      };
      var evalPromise;
      if (snap.customQ) {
        evalPromise = Promise.resolve(evalLocalCustomQuestion(snap.customQ, evalBody));
      } else if (isCustomQuestionId(qid)) {
        return Promise.reject(makeErr('本地自定义题目不存在或已删除', 404));
      } else {
        evalPromise = guestBackend('POST', '/eval', evalBody, hooks);
      }
      return evalPromise.then(function (res) {
        var extraMeta = {
          bank: str(res && (res.bank || res.bankKey), ''),
          subject: str(res && (res.subject || res.subjectId), ''),
          chapter: str(res && (res.chapter || res.chapterId), ''),
          subjectName: str(res && res.subjectName, ''),
          chapterName: str(res && res.chapterName, '')
        };
        var srsWrittenCard = null;
        var srsWrittenState = null;
        var srsDidWrite = false;
        return runWriteTx(['cards', 'states'], function (tx, setResult, fail) {
          var cs = tx.objectStore('cards');
          var ss = tx.objectStore('states');
          var rC = cs.get(qid);
          var rS = ss.get(qid);
          var left = 2;
          var curC = null;
          var curS = null;
          function commit() {
            left--;
            if (left > 0) { return; }
            srsDidWrite = true;
            var nextState = mergeEvalState(res && res.nextState, curS, qid, extraMeta);
            var nextCard = mergeEvalCard(
              res && res.nextCard,
              curC,
              qid,
              extraMeta,
              res && res.nextIntervalLabel,
              res && res.nextIntervalDays
            );
            if (!nextCard) {
              nextCard = curC ? cloneObj(curC) : { qid: qid, state: 2, reps: 1, lapses: 0, dueAt: nowSec() + 86400, nextLabel: '明日复习' };
              attachMeta(nextCard, qid, extraMeta, nextState, curC);
            }
            if (action === 'master') {
              nextCard.graduatedReason = 'mastered';
              nextState.graduatedReason = 'mastered';
              nextState.directMasterCount = num(nextState.directMasterCount, 0) + 1;
            }
            cs.put(nextCard);
            ss.put(nextState);
            srsWrittenCard = nextCard;
            srsWrittenState = nextState;
            setResult(nextCard);
          }
          rC.onsuccess = function () { curC = rC.result || null; commit(); };
          rC.onerror = function () { fail(rC.error); };
          rS.onsuccess = function () { curS = rS.result || null; commit(); };
          rS.onerror = function () { fail(rS.error); };
        }).then(function (out) {
          if (srsDidWrite) {
            bumpWorkspaceWriteVersion();
            if (srsWrittenCard) { cacheUpsert('cards', 'qid', srsWrittenCard); }
            if (srsWrittenState) { cacheUpsert('states', 'qid', srsWrittenState); }
            broadcastWorkspaceInvalidate();
          }
          return out;
        });
      });
    });
  }

  function routeSRSDetail(qid) {
    return idbTx(['cards', 'states'], 'readonly', function (tx, setResult, fail) {
      var rC = tx.objectStore('cards').get(qid);
      var rS = tx.objectStore('states').get(qid);
      var left = 2;
      var card = null;
      var state = null;
      function done() {
        left--;
        if (left > 0) { return; }
        setResult({
          card: card,
          currentR: card ? num(card.lastR, 0.9) : 0,
          cleanStreak: state ? num(state.cleanStreak, 0) : 0,
          graduatedReason: state ? str(state.graduatedReason, '') : '',
          firstWrongAt: state ? num(state.firstWrongAt, 0) : 0,
          firstWrongGrade: state ? num(state.firstWrongGrade, 0) : 0,
          flashbackCount: state ? num(state.flashbackCount, 0) : 0,
          misclickCount: state ? num(state.misclickCount, 0) : 0,
          logs: []
        });
      }
      rC.onsuccess = function () { card = rC.result || null; done(); };
      rC.onerror = function () { fail(rC.error); };
      rS.onsuccess = function () { state = rS.result || null; done(); };
      rS.onerror = function () { fail(rS.error); };
    });
  }

  function routeMeta(body) {
    var payload = body && typeof body === 'object' ? body : {};
    var qid = str(payload.qid, '').trim();
    if (!qid) { return Promise.reject(makeErr('缺少题目编号', 400)); }
    var writtenState = null;

    return runWriteTx(['states', 'cards'], function (tx, setResult, fail) {
      var ss = tx.objectStore('states');
      var cs = tx.objectStore('cards');
      var rS = ss.get(qid);
      var rC = cs.get(qid);
      var left = 2;
      var curS = null;
      var curC = null;
      function commit() {
        left--;
        if (left > 0) { return; }
        var st = curS ? cloneObj(curS) : emptyState(qid);
        if (payload.isFavorite !== undefined && payload.isFavorite !== null) {
          st.isFavorite = !!payload.isFavorite;
        }
        if (payload.isWrongBook !== undefined && payload.isWrongBook !== null) {
          st.isWrongBook = !!payload.isWrongBook;
        }
        if (payload.noteText !== undefined && payload.noteText !== null) {
          st.noteText = str(payload.noteText, '');
        }
        if (payload.simDupAllow === true) {
          st.isDup = -1;
        } else if (payload.isDup === true) {
          st.isDup = 1;
        } else if (payload.isDup === false) {
          st.isDup = 0;
        }
        if (payload.dupOf !== undefined && payload.dupOf !== null) {
          st.dupOf = str(payload.dupOf, '');
        }
        st.updatedAt = nowSec();
        attachMeta(st, qid, null, curC, null);
        ss.put(st);
        writtenState = st;
        setResult(st);
      }
      rS.onsuccess = function () { curS = rS.result || null; commit(); };
      rS.onerror = function () { fail(rS.error); };
      rC.onsuccess = function () { curC = rC.result || null; commit(); };
      rC.onerror = function () { fail(rC.error); };
    }).then(function (res) {
      bumpWorkspaceWriteVersion();
      if (writtenState) { cacheUpsert('states', 'qid', writtenState); }
      broadcastWorkspaceInvalidate();
      return res;
    });
  }

  function routeQuestions(query) {
    var keyword = str(query.q || query.search, '').trim();
    if (keyword) {
      return handleBlocked('search', SEARCH_BLOCK_MESSAGE);
    }
    var bank = str(query.bank, '').trim();
    if (bank && !isAllowedBank(bank)) {
      return handleBlocked('bank');
    }
    var mode = str(query.mode, '').trim().toLowerCase();
    var status = str(query.status, '').trim().toLowerCase();
    var subjectId = str(query.subject_id || query.subjectId, '').trim();
    var chapterId = str(query.chapter_id || query.chapterId, '').trim();
    var limit = Math.max(1, Math.min(200, num(query.limit, 50)));
    var offset = Math.max(0, num(query.offset, 0));

    var isLocalBucket = mode === 'wrong' || mode === 'favorite' ||
      status === 'markeddup' || status === 'wrong' || status === 'done';

    if (isLocalBucket) {
      return readWorkspace().then(function (ws) {
        var idx = getWorkspaceIndexes(ws);
        var cardsMap = idx.cardsMap;
        var customQMap = idx.customQMap;
        var matched = [];
        for (var i = 0; i < ws.states.length; i++) {
          var st = ws.states[i];
          if (!st || !st.qid) { continue; }
          var dup = num(st.isDup, 0);
          if (status === 'markeddup') {
            if (dup !== 1) { continue; }
          } else {
            if (dup === 1) { continue; }
            if (mode === 'wrong' && st.isWrongBook !== true) { continue; }
            if (mode === 'favorite' && st.isFavorite !== true) { continue; }
            if (status === 'wrong' && st.isWrongBook !== true) { continue; }
            if (status === 'done' && num(st.attemptCount, 0) <= 0) { continue; }
          }
          var card = cardsMap[st.qid] || null;
          var cq = customQMap[st.qid] || null;
          var rBank = str(st.bank || (card && card.bank) || (cq && cq.bankKey), '');
          var rSub = str(st.subject || (card && card.subject) || (cq && cq.subjectId), '');
          var rCh = str(st.chapter || (card && card.chapter) || (cq && cq.chapterId), '');
          if (bank && rBank !== bank) { continue; }
          if (subjectId && rSub !== subjectId) { continue; }
          if (chapterId && rCh !== chapterId) { continue; }
          matched.push(st);
        }
        matched.sort(function (a, b) {
          var ua = num(a.updatedAt, 0);
          var ub = num(b.updatedAt, 0);
          if (ua !== ub) { return ub - ua; }
          return str(a.qid, '') < str(b.qid, '') ? -1 : 1;
        });

        var total = matched.length;
        var slice = matched.slice(offset, offset + limit);
        var qids = [];
        var statesMap = indexByKey(slice, 'qid');
        for (var j = 0; j < slice.length; j++) {
          qids.push(slice[j].qid);
        }
        return fetchMixedCardsBatch(qids, customQMap).then(function (rawQs) {
          var qMap = indexByKey(rawQs, 'qid');
          var out = [];
          for (var k = 0; k < qids.length; k++) {
            var qid = qids[k];
            if (!qMap[qid]) { continue; }
            out.push(normQuestionDTO(qMap[qid], statesMap[qid] || null, cardsMap[qid] || null));
          }
          var totalPages = Math.max(1, Math.ceil(total / limit));
          var page = Math.floor(offset / limit) + 1;
          return {
            total: total,
            offset: offset,
            limit: limit,
            checkpointQid: '',
            checkpointIndex: 0,
            questions: out,
            page: page,
            pageSize: limit,
            totalPages: totalPages,
            hasMore: offset + slice.length < total,
            snapshotAt: nowSec()
          };
        });
      });
    }

    var targetBank = bank || 'kaoyan';
    if (isCustomBankKey(targetBank)) {
      return readWorkspace().then(function (ws) {
        var idx = getWorkspaceIndexes(ws);
        var statesMap = idx.statesMap;
        var cardsMap = idx.cardsMap;
        var list = [];
        for (var i = 0; i < ws.customQuestions.length; i++) {
          var cq = ws.customQuestions[i];
          if (!cq || str(cq.bankKey, '') !== targetBank) { continue; }
          if (subjectId && str(cq.subjectId, '') !== subjectId) { continue; }
          if (chapterId && str(cq.chapterId, '') !== chapterId) { continue; }
          var st = statesMap[cq.qid] || null;
          if (st && num(st.isDup, 0) === 1) { continue; }
          list.push(cq);
        }
        list.sort(function (a, b) {
          var oa = num(a.orderIndex, 0);
          var ob = num(b.orderIndex, 0);
          if (oa !== ob) { return oa - ob; }
          return str(a.qid, '') < str(b.qid, '') ? -1 : 1;
        });
        var start = query.cursor !== undefined && query.cursor !== '' ? Math.max(0, num(query.cursor, 0)) : offset;
        var pageLimit = Math.max(1, Math.min(200, limit));
        var slice = list.slice(start, start + pageLimit);
        var out = [];
        for (var j = 0; j < slice.length; j++) {
          var item = slice[j];
          out.push(normQuestionDTO(item, statesMap[item.qid] || null, cardsMap[item.qid] || null));
        }
        var nextPos = start + slice.length;
        var hasMore = nextPos < list.length;
        return {
          total: list.length,
          offset: start,
          limit: pageLimit,
          checkpointQid: '',
          checkpointIndex: 0,
          questions: out,
          page: Math.floor(start / pageLimit) + 1,
          pageSize: pageLimit,
          totalPages: Math.max(1, Math.ceil(list.length / pageLimit)),
          hasMore: hasMore,
          nextCursor: hasMore ? String(nextPos) : '',
          snapshotAt: nowSec()
        };
      });
    }

    /* 普通章节/题库浏览走 /guest/queue。 */
    var pageLimit = Math.max(1, Math.min(MAX_BATCH, limit));
    var qStr = buildQuery({
      bank: targetBank,
      chapterId: chapterId,
      cursor: str(query.cursor, ''),
      size: pageLimit
    });
    return Promise.all([readWorkspace(), guestBackend('GET', '/queue?' + qStr)]).then(function (pair) {
      var ws = pair[0];
      var r = pair[1];
      var idx = getWorkspaceIndexes(ws);
      var statesMap = idx.statesMap;
      var cardsMap = idx.cardsMap;
      var rawQs = arr(r && r.questions);
      var out = [];
      for (var i = 0; i < rawQs.length; i++) {
        var rq = rawQs[i];
        if (!rq || !rq.qid) { continue; }
        var st = statesMap[rq.qid] || null;
        if (st && num(st.isDup, 0) === 1) { continue; }
        out.push(normQuestionDTO(rq, st, cardsMap[rq.qid] || null));
      }
      var hasMore = !!(r && r.hasMore === true);
      var total = hasMore ? offset + out.length + pageLimit : offset + out.length;
      return {
        total: total,
        offset: offset,
        limit: pageLimit,
        checkpointQid: '',
        checkpointIndex: 0,
        questions: out,
        page: Math.floor(offset / pageLimit) + 1,
        pageSize: pageLimit,
        totalPages: Math.max(1, Math.ceil(total / pageLimit)),
        hasMore: hasMore,
        nextCursor: str(r && r.nextCursor, ''),
        snapshotAt: nowSec()
      };
    });
  }

  function enrichTreeNodes(nodes, statsByNode) {
    var out = [];
    var list = arr(nodes);
    for (var i = 0; i < list.length; i++) {
      var n = cloneObj(list[i] || {});
      var children = enrichTreeNodes(n.children, statsByNode);
      var id = str(n.nodeId || n.id || n.identityId, '');
      var own = statsByNode[id] || { done: 0, correct: 0, wrong: 0 };
      var done = own.done;
      var correct = own.correct;
      var wrong = own.wrong;
      if (children.length) {
        var cDone = 0;
        var cCorrect = 0;
        var cWrong = 0;
        for (var j = 0; j < children.length; j++) {
          cDone += num(children[j].doneCount, 0);
          cCorrect += num(children[j].correctCount, 0);
          cWrong += num(children[j].wrongCount, 0);
        }
        if (cDone > done) { done = cDone; correct = cCorrect; wrong = cWrong; }
      }
      n.doneCount = done;
      n.correctCount = correct;
      n.wrongCount = wrong;
      if (children.length) { n.children = children; }
      out.push(n);
    }
    return out;
  }

  function buildLocalBankTree(ws, bankKey) {
    var idx = getWorkspaceIndexes(ws);
    var bankRec = idx.customBanksMap[bankKey] || null;
    if (!bankRec) { return Promise.reject(makeErr('自定义题库不存在', 404)); }
    var statesMap = idx.statesMap;
    var subOrder = [];
    var subNodes = {};
    var bankTotal = 0;
    var bankDone = 0;
    var bankCorrect = 0;
    var bankWrong = 0;
    var i;
    for (i = 0; i < ws.customQuestions.length; i++) {
      var q = ws.customQuestions[i];
      if (!q || str(q.bankKey, '') !== bankKey) { continue; }
      var st = statesMap[q.qid] || null;
      if (st && num(st.isDup, 0) === 1) { continue; }
      bankTotal++;
      var sid = str(q.subjectId, bankKey + '_s_default');
      var sname = str(q.subjectName, '自定义学科');
      var cid = str(q.chapterId, bankKey + '_c_default');
      var cname = str(q.chapterName, '全部题目');
      if (!subNodes[sid]) {
        subNodes[sid] = {
          nodeId: sid,
          title: sname,
          questionCount: 0,
          doneCount: 0,
          correctCount: 0,
          wrongCount: 0,
          children: [],
          _chMap: {}
        };
        subOrder.push(sid);
      }
      var sNode = subNodes[sid];
      if (!sNode._chMap[cid]) {
        var chObj = {
          nodeId: cid,
          title: cname,
          questionCount: 0,
          doneCount: 0,
          correctCount: 0,
          wrongCount: 0
        };
        sNode._chMap[cid] = chObj;
        sNode.children.push(chObj);
      }
      var cNode = sNode._chMap[cid];
      sNode.questionCount++;
      cNode.questionCount++;
      if (st && num(st.attemptCount, 0) > 0) {
        var isOk = st.lastCorrect === true;
        bankDone++;
        sNode.doneCount++;
        cNode.doneCount++;
        if (isOk) {
          bankCorrect++; sNode.correctCount++; cNode.correctCount++;
        } else {
          bankWrong++; sNode.wrongCount++; cNode.wrongCount++;
        }
      }
    }
    var nodes = [];
    for (i = 0; i < subOrder.length; i++) {
      var raw = subNodes[subOrder[i]];
      delete raw._chMap;
      nodes.push(raw);
    }
    return Promise.resolve({
      bank: {
        bankKey: bankKey,
        name: str(bankRec.name, '自定义题库'),
        subjectLabel: str(bankRec.subjectLabel, '学科'),
        chapterLabel: str(bankRec.chapterLabel, '章节'),
        questionCount: bankTotal,
        doneCount: bankDone,
        correctCount: bankCorrect,
        wrongCount: bankWrong,
        isCustom: true
      },
      name: str(bankRec.name, '自定义题库'),
      total: bankTotal,
      nodes: nodes
    });
  }

  function routeTree(query) {
    var bank = str(query.bank, 'kaoyan').trim() || 'kaoyan';
    if (isCustomBankKey(bank)) {
      return readWorkspace().then(function (ws) {
        return buildLocalBankTree(ws, bank);
      });
    }
    if (!isWhitelistBank(bank)) { return handleBlocked('bank'); }
    return Promise.all([
      readWorkspace(),
      guestBackend('GET', '/tree?bank=' + encodeURIComponent(bank))
    ]).then(function (pair) {
      var ws = pair[0];
      var r = pair[1] || {};
      var byNode = {};
      var bankDone = 0;
      var bankCorrect = 0;
      var bankWrong = 0;
      for (var i = 0; i < ws.states.length; i++) {
        var st = ws.states[i];
        if (!st || num(st.attemptCount, 0) <= 0) { continue; }
        if (str(st.bank, '') !== bank) { continue; }
        var isOk = st.lastCorrect === true;
        bankDone++;
        if (isOk) { bankCorrect++; } else { bankWrong++; }
        var ch = str(st.chapter, '');
        if (ch) {
          if (!byNode[ch]) { byNode[ch] = { done: 0, correct: 0, wrong: 0 }; }
          byNode[ch].done++;
          if (isOk) { byNode[ch].correct++; } else { byNode[ch].wrong++; }
        }
        var sub = str(st.subject, '');
        if (sub) {
          if (!byNode[sub]) { byNode[sub] = { done: 0, correct: 0, wrong: 0 }; }
          byNode[sub].done++;
          if (isOk) { byNode[sub].correct++; } else { byNode[sub].wrong++; }
        }
      }
      var nodes = enrichTreeNodes(r.nodes, byNode);
      var meta = WHITELIST_BANKS[bank];
      var total = num(r.total, meta.questionCount);
      var name = str(r.name, meta.name);
      return {
        bank: {
          bankKey: bank,
          name: name,
          subjectLabel: meta.subjectLabel,
          chapterLabel: meta.chapterLabel,
          questionCount: total,
          doneCount: bankDone,
          correctCount: bankCorrect,
          wrongCount: bankWrong
        },
        name: name,
        total: total,
        nodes: nodes
      };
    });
  }

  function routeFacets(query) {
    var mode = str(query.mode, '').trim().toLowerCase();
    var bank = str(query.bank, '').trim();
    var subjectId = str(query.subject_id || query.subjectId, '').trim();
    var chapterId = str(query.chapter_id || query.chapterId, '').trim();

    if (mode === 'wrong' || mode === 'favorite') {
      return readWorkspace().then(function (ws) {
        var subMap = {};
        var chMap = {};
        for (var i = 0; i < ws.states.length; i++) {
          var st = ws.states[i];
          if (!st || num(st.isDup, 0) === 1) { continue; }
          if (mode === 'wrong' && st.isWrongBook !== true) { continue; }
          if (mode === 'favorite' && st.isFavorite !== true) { continue; }
          if (bank && str(st.bank, '') !== bank) { continue; }
          var sub = str(st.subject, '');
          if (sub) {
            if (!subMap[sub]) { subMap[sub] = { id: sub, title: str(st.subjectName, sub), count: 0 }; }
            subMap[sub].count++;
          }
          if (!subjectId || sub === subjectId) {
            var ch = str(st.chapter, '');
            if (ch) {
              if (!chMap[ch]) { chMap[ch] = { id: ch, title: str(st.chapterName, ch), count: 0 }; }
              chMap[ch].count++;
            }
          }
        }
        var subjects = [];
        var chapters = [];
        var k;
        for (k in subMap) { if (hasOwn(subMap, k)) { subjects.push(subMap[k]); } }
        for (k in chMap) { if (hasOwn(chMap, k)) { chapters.push(chMap[k]); } }
        return { subjects: subjects, chapters: chapters, types: [], years: [] };
      });
    }

    if (bank && isCustomBankKey(bank)) {
      return readWorkspace().then(function (ws) {
        var bankMap = getWorkspaceIndexes(ws).customBanksMap;
        if (!bankMap[bank]) { return Promise.reject(makeErr('自定义题库不存在', 404)); }
        var subMap = {};
        var chMap = {};
        var typeMap = {};
        var yearMap = {};
        for (var i = 0; i < ws.customQuestions.length; i++) {
          var q = ws.customQuestions[i];
          if (!q || str(q.bankKey, '') !== bank) { continue; }
          var sub = str(q.subjectId, '');
          if (sub) {
            if (!subMap[sub]) { subMap[sub] = { id: sub, title: str(q.subjectName, sub), count: 0 }; }
            subMap[sub].count++;
          }
          if (!subjectId || sub === subjectId) {
            var ch = str(q.chapterId, '');
            if (ch) {
              if (!chMap[ch]) { chMap[ch] = { id: ch, title: str(q.chapterName, ch), count: 0 }; }
              chMap[ch].count++;
            }
          }
          var ts = str(q.typeStr, '');
          if (ts) {
            if (!typeMap[ts]) { typeMap[ts] = { id: ts, title: ts, typeStr: ts, qMode: num(q.qMode, 1), count: 0 }; }
            typeMap[ts].count++;
          }
          var yr = str(q.examYear, '').trim();
          if (yr) { yearMap[yr] = true; }
        }
        var subjects = [];
        var chapters = [];
        var types = [];
        var years = [];
        var k;
        for (k in subMap) { if (hasOwn(subMap, k)) { subjects.push(subMap[k]); } }
        for (k in chMap) { if (hasOwn(chMap, k)) { chapters.push(chMap[k]); } }
        for (k in typeMap) { if (hasOwn(typeMap, k)) { types.push(typeMap[k]); } }
        for (k in yearMap) { if (hasOwn(yearMap, k)) { years.push(k); } }
        years.sort();
        return { subjects: subjects, chapters: chapters, types: types, years: years };
      });
    }

    if (bank && !isWhitelistBank(bank)) { return handleBlocked('bank'); }
    var targetBank = bank || 'kaoyan';
    var qs = buildQuery({ bank: targetBank, subjectId: subjectId, chapterId: chapterId });
    return guestBackend('GET', '/facets?' + qs).then(function (r) {
      var out = cloneObj(r || {});
      out.subjects = arr(out.subjects);
      out.chapters = arr(out.chapters);
      out.types = arr(out.types);
      out.years = arr(out.years);
      return out;
    });
  }

  function routePlanAnalytics(planId, query) {
    return readWorkspace().then(function (ws) {
      var now = nowSec();
      var rh = ws.prefs.refreshHour;
      var todayYmd = getDayYmd(now * 1000, rh);
      var idx = getWorkspaceIndexes(ws);
      var plan = findPlan(ws, planId, idx);
      var scope = plan.scope || { banks: ['kaoyan'], subjects: [], chapters: [] };
      var cardsMap = idx.cardsMap;
      var logsMap = idx.logsMap;
      var rawDays = str(query && query.days, '');
      var reqDays = rawDays === '' ? 14 : num(rawDays, 14);
      var windowDays = reqDays === 30 ? 30 : (reqDays === 0 ? 14 : 14);

      var earliestDayYmd = '';
      var li;
      for (li = 0; li < ws.dailyLogs.length; li++) {
        var dy = str(ws.dailyLogs[li] && ws.dailyLogs[li].dayYmd, '');
        if (dy && (!earliestDayYmd || dy < earliestDayYmd)) { earliestDayYmd = dy; }
      }
      if (reqDays === 0 && earliestDayYmd) {
        var diffDays = Math.max(1, Math.round((dayStartSec(todayYmd, rh) - dayStartSec(earliestDayYmd, rh)) / 86400) + 1);
        windowDays = Math.min(90, Math.max(14, diffDays));
      }

      var totalPool = Math.max(0, plan.totalInScope);
      var totalDone = 0;
      var totalCorrect = 0;
      var wrongBookInScope = 0;
      var learning = 0;
      var reviewing = 0;
      var mastered = 0;
      var behavior = {
        dontKnowCount: 0,
        partialCount: 0,
        guessedCount: 0,
        directMasterCount: 0,
        misclickCount: 0
      };
      var nodeMap = {};
      var i;

      for (i = 0; i < ws.states.length; i++) {
        var st = ws.states[i];
        if (!st || !st.qid) { continue; }
        var card = cardsMap[st.qid] || null;
        var rec = {
          bank: str(st.bank || (card && card.bank), ''),
          subject: str(st.subject || (card && card.subject), ''),
          chapter: str(st.chapter || (card && card.chapter), '')
        };
        if (!recordMatchesScope(rec, scope)) { continue; }
        if (num(st.isDup, 0) === 1) { continue; }
        if (st.isWrongBook === true) { wrongBookInScope++; }
        behavior.dontKnowCount += num(st.dontKnowCount, 0);
        behavior.partialCount += num(st.partialCount, 0);
        behavior.guessedCount += num(st.guessedCount, 0);
        behavior.directMasterCount += num(st.directMasterCount, 0);
        behavior.misclickCount += num(st.misclickCount, 0);
        if (num(st.attemptCount, 0) > 0) {
          totalDone++;
          if (st.lastCorrect === true) { totalCorrect++; }
          var chId = str(rec.chapter || rec.subject || rec.bank, '');
          if (chId) {
            if (!nodeMap[chId]) {
              nodeMap[chId] = {
                nodeId: chId,
                title: str(st.chapterName || st.subjectName || chId, chId),
                bankKey: rec.bank,
                totalCount: 0,
                doneCount: 0,
                correctCount: 0,
                wrongCount: 0,
                accuracy: 0
              };
            }
            nodeMap[chId].totalCount++;
            nodeMap[chId].doneCount++;
            if (st.lastCorrect === true) { nodeMap[chId].correctCount++; }
            else { nodeMap[chId].wrongCount++; }
          }
        }
      }

      for (i = 0; i < ws.cards.length; i++) {
        var c = ws.cards[i];
        if (!c || !recordMatchesScope(c, scope)) { continue; }
        if (str(c.graduatedReason, '') || num(c.state, 0) >= 4 || num(c.stability, 0) >= 30) {
          mastered++;
        } else if (num(c.reps, 0) <= 1 || num(c.state, 0) <= 1) {
          learning++;
        } else {
          reviewing++;
        }
      }
      var unlearned = Math.max(0, totalPool - learning - reviewing - mastered);

      var trend = [];
      var activeSum = 0;
      var activeDays = 0;
      for (i = windowDays - 1; i >= 0; i--) {
        var dYmd = addDaysYmd(todayYmd, -i);
        var lg = normLog(logsMap[dYmd], dYmd);
        var judged = lg.correctDone + lg.wrongDone;
        var dayTotal = unionCount(lg.newQids, lg.reviewQids);
        if (dayTotal > 0) { activeSum += dayTotal; activeDays++; }
        trend.push({
          dayYmd: dYmd,
          label: ymdLabel(dYmd),
          newDone: lg.newDone,
          reviewDone: lg.reviewDone,
          correctDone: lg.correctDone,
          wrongDone: lg.wrongDone,
          accuracy: judged > 0 ? Math.round((lg.correctDone / judged) * 1000) / 10 : 0
        });
      }

      var streakDays = 0;
      for (i = 0; i < 365; i++) {
        var sYmd = addDaysYmd(todayYmd, -i);
        var sl = normLog(logsMap[sYmd], sYmd);
        if (unionCount(sl.newQids, sl.reviewQids) > 0) {
          streakDays++;
        } else if (i === 0) {
          continue;
        } else {
          break;
        }
      }

      var forecast7d = buildForecastBuckets(ws.cards, scope, todayYmd, rh, 7);
      var weakNodes = [];
      for (var nk in nodeMap) {
        if (!hasOwn(nodeMap, nk)) { continue; }
        var row = nodeMap[nk];
        row.accuracy = row.doneCount > 0 ? Math.round((row.correctCount / row.doneCount) * 1000) / 10 : 0;
        weakNodes.push(row);
      }
      weakNodes.sort(function (a, b) {
        if (a.accuracy !== b.accuracy) { return a.accuracy - b.accuracy; }
        return b.wrongCount - a.wrongCount;
      });
      weakNodes = weakNodes.slice(0, 10);

      var overallAcc = totalDone > 0 ? Math.round((totalCorrect / totalDone) * 1000) / 10 : 0;
      var avgDaily = activeDays > 0 ? Math.round((activeSum / activeDays) * 10) / 10 : 0;
      var estDays = plan.dailyNew > 0 ? Math.ceil(unlearned / plan.dailyNew) : 0;

      return {
        plan: plan,
        summary: {
          totalDone: totalDone,
          overallAccuracy: overallAcc,
          streakDays: streakDays,
          avgDaily: avgDaily,
          estimatedFinishDays: estDays,
          wrongBookInScope: wrongBookInScope
        },
        mastery: {
          unlearned: unlearned,
          learning: learning,
          reviewing: reviewing,
          mastered: mastered,
          total: unlearned + learning + reviewing + mastered
        },
        behavior: behavior,
        trend14d: trend,
        forecast7d: forecast7d,
        weakNodes: weakNodes,
        aiEnabled: false,
        windowDays: windowDays,
        earliestDayYmd: earliestDayYmd,
        earliestStateAt: 0,
        hasPreLogHistory: false
      };
    });
  }

  function buildForecastBuckets(cards, scope, todayYmd, refreshHour, days) {
    var counts = [];
    var i;
    for (i = 0; i < days; i++) { counts.push(0); }
    var todayStart = dayStartSec(todayYmd, refreshHour);
    for (i = 0; i < cards.length; i++) {
      var c = cards[i];
      if (!c || !recordMatchesScope(c, scope)) { continue; }
      var dueAt = num(c.dueAt, 0);
      if (dueAt <= 0) { continue; }
      var off = Math.floor((dueAt - todayStart) / 86400);
      if (off < 0) { off = 0; }
      if (off >= 0 && off < days) {
        counts[off]++;
      }
    }
    var out = [];
    for (i = 0; i < days; i++) {
      var label = i === 0 ? '今日' : (i === 1 ? '明天' : (i === 2 ? '后天' : '第' + (i + 1) + '天'));
      out.push({
        dayOffset: i,
        label: label,
        dayYmd: addDaysYmd(todayYmd, i),
        dueCount: counts[i],
        newAvail: 0
      });
    }
    return out;
  }

  function routePlanForecast(planId, query) {
    return readWorkspace().then(function (ws) {
      var now = nowSec();
      var rh = ws.prefs.refreshHour;
      var todayYmd = getDayYmd(now * 1000, rh);
      var idx = getWorkspaceIndexes(ws);
      var plan = findPlan(ws, planId, idx);
      var scope = plan.scope || { banks: ['kaoyan'], subjects: [], chapters: [] };
      var rawDays = num(query && query.days, 0);
      var days = rawDays > 0 ? Math.max(1, Math.min(90, Math.round(rawDays))) : 7;
      var todayStart = dayStartSec(todayYmd, rh);
      var overdueCount = 0;
      for (var i = 0; i < ws.cards.length; i++) {
        var c = ws.cards[i];
        if (!c || !recordMatchesScope(c, scope)) { continue; }
        var d = num(c.dueAt, 0);
        if (d > 0 && d <= todayStart + 86400) {
          overdueCount++;
        }
      }
      var items = buildForecastBuckets(ws.cards, scope, todayYmd, rh, days);
      var series = [];
      for (var j = 0; j < items.length; j++) {
        series.push({ dayYmd: items[j].dayYmd, dueCount: items[j].dueCount, newAvail: 0 });
      }
      return {
        planId: plan.planId,
        days: days,
        horizonDays: days,
        overdueCount: overdueCount,
        items: series,
        inObservationPeriod: true,
        presets: [
          { key: 'standard', label: '标准', correctRate: 0.65, selected: true }
        ]
      };
    });
  }

  /* -- 6. 显式请求拦截表（window.__qzGuestFetch） ------------------ */

  function guestFetch(method, rawPath, body, hooks) {
    var m = str(method, 'GET').toUpperCase();
    var parsed = parseURL(rawPath);
    var p = parsed.pathname;
    var q = parsed.query;

    /* 后台自动探测请求静默返回空数据，严禁弹窗或弹出错误 toast。 */
    if (m === 'GET' && (p === QUIZ_API + '/annotations' || p.indexOf(QUIZ_API + '/annotations/') === 0)) {
      return Promise.resolve({ items: [], annotations: [] });
    }
    if (m === 'GET' && p === QUIZ_API + '/questions/ai-explain') {
      return Promise.resolve({ cached: false, content: '' });
    }

    var planMatch = matchPlanSub(p);
    if (planMatch) {
      var ps = planMatch.sub;
      if (m === 'GET' && ps === 'backpressure') {
        return Promise.resolve({ active: false });
      }
      if (m === 'GET' && ps === 'weekly-smart') {
        return Promise.resolve({ enabled: false, unlocked: false });
      }
      if (ps === 'ai-advice') { return handleBlocked('ai-advice'); }
      if (ps === 'ramp-restart') { return handleBlocked('ramp-restart'); }
      if (ps === 'weekly-smart') { return handleBlocked('weekly-smart'); }
      if (ps === 'backpressure') { return handleBlocked('backpressure'); }
      if (ps === 'defer') { return handleBlocked('defer'); }
      if (ps === 'next-batch') { return handleBlocked('next-batch'); }
      if (ps.indexOf('quota/') === 0) { return handleBlocked('quota'); }
    }

    /* 佛脚题库码导入在游客模式禁用，绝不联网。 */
    if (p === QUIZ_API + '/custom-banks/fojiao' || p.indexOf(QUIZ_API + '/custom-banks/fojiao/') === 0) {
      return handleBlocked('fojiao');
    }

    /* 统一拦截所有高级/云端路径（用户主动操作才触发受限提示）。 */
    if (p === QUIZ_API + '/questions/ai-explain' || p.indexOf(QUIZ_API + '/questions/ai-explain/') === 0) {
      return handleBlocked('ai-explain');
    }
    if (p === QUIZ_API + '/questions/ai-diagnosis' || p.indexOf(QUIZ_API + '/questions/ai-diagnosis/') === 0) {
      return handleBlocked('ai-diagnosis');
    }
    if (p === QUIZ_API + '/feedback' || p.indexOf(QUIZ_API + '/feedback/') === 0) {
      return handleBlocked('feedback');
    }
    if (p === QUIZ_API + '/annotations' || p.indexOf(QUIZ_API + '/annotations/') === 0) {
      return handleBlocked('annotations');
    }
    if (p === QUIZ_API + '/leaderboard' || p.indexOf(QUIZ_API + '/leaderboard/') === 0) {
      return handleBlocked('leaderboard');
    }
    if (p === QUIZ_API + '/export' || p.indexOf(QUIZ_API + '/export/') === 0) {
      return handleBlocked('export');
    }
    if (p === QUIZ_API + '/exam' || p.indexOf(QUIZ_API + '/exam/') === 0) {
      return handleBlocked('exam');
    }
    if (p === QUIZ_API + '/random') {
      return handleBlocked('random');
    }
    if (p === QUIZ_API + '/migrate-local') {
      return handleBlocked('migrate-local');
    }

    /* 退出动作仅跳回正式入口，绝不删除本地数据。 */
    if (p === QUIZ_API + '/logout' && m === 'POST') {
      return Promise.resolve({ ok: true });
    }

    /* 关联本站笔记在游客模式静默返回空列表，避免干扰正常看题。 */
    if (p.indexOf(QUIZ_API + '/questions/') === 0 && p.slice(-14) === '/related-notes' && m === 'GET') {
      return Promise.resolve({ items: [] });
    }

    if (p === QUIZ_API + '/plans/preview-start') {
      return handleBlocked('preview-start');
    }

    if (p === QUIZ_API + '/questions' && m === 'GET') {
      var kw = str(q.q || q.search, '').trim();
      if (kw) { return handleBlocked('search', SEARCH_BLOCK_MESSAGE); }
    }

    /* 其余本地/混合接口要求 IndexedDB 可用。 */
    return openDB().then(function () {
      if (p === QUIZ_API + '/custom-banks' && m === 'GET') {
        return routeListCustomBanks();
      }
      if (p === QUIZ_API + '/custom-banks/preview' && m === 'POST') {
        return previewCustomBank(body);
      }
      if ((p === QUIZ_API + '/custom-banks/commit' || p === QUIZ_API + '/custom-banks/import') && m === 'POST') {
        return routeCommitCustomBank(body);
      }
      if (p.indexOf(QUIZ_API + '/custom-banks/') === 0) {
        var cbKey = p.slice((QUIZ_API + '/custom-banks/').length);
        try { cbKey = decodeURIComponent(cbKey); } catch (eCb) {}
        if (m === 'DELETE' && cbKey) {
          return routeDeleteCustomBank(cbKey);
        }
        if ((m === 'PATCH' || m === 'PUT') && cbKey) {
          return routeRenameCustomBank(cbKey, body);
        }
        return handleBlocked('custom-bank');
      }
      if (p === QUIZ_API + '/bootstrap' && m === 'GET') {
        return routeBootstrap();
      }
      if (p === QUIZ_API + '/prefs' && (m === 'GET' || m === 'POST' || m === 'PUT')) {
        return routePrefs(m, body);
      }
      if (p === QUIZ_API + '/plans' && m === 'GET') {
        return routeListPlans();
      }
      if (p === QUIZ_API + '/plans' && m === 'POST') {
        return routeUpsertPlan('', body);
      }
      if (p === QUIZ_API + '/plans/estimate' && m === 'POST') {
        return routePlanEstimate(body);
      }
      if (planMatch) {
        if (!planMatch.sub) {
          if (m === 'PUT' || m === 'POST') { return routeUpsertPlan(planMatch.planId, body); }
          if (m === 'DELETE') { return routeDeletePlan(planMatch.planId, q); }
        }
        if (planMatch.sub === 'activate' && m === 'POST') {
          return routeActivatePlan(planMatch.planId);
        }
        if (planMatch.sub === 'queue' && m === 'GET') {
          return routePlanQueue(planMatch.planId, q);
        }
        if (planMatch.sub === 'extra-group' && m === 'GET') {
          return routePlanExtraGroup(planMatch.planId, q);
        }
        if (planMatch.sub === 'analytics' && m === 'GET') {
          return routePlanAnalytics(planMatch.planId, q);
        }
        if (planMatch.sub === 'forecast' && m === 'GET') {
          return routePlanForecast(planMatch.planId, q);
        }
      }
      if (p === QUIZ_API + '/answer' && m === 'POST') {
        return routeAnswer(body, hooks);
      }
      if (p === QUIZ_API + '/answer/retract' && m === 'POST') {
        return routeRetract(body);
      }
      if (p === QUIZ_API + '/srs/adjust' && m === 'POST') {
        return routeSRSAdjust(body, hooks);
      }
      if (p.indexOf(QUIZ_API + '/srs/') === 0 && m === 'GET') {
        var srsQid = p.slice((QUIZ_API + '/srs/').length);
        try { srsQid = decodeURIComponent(srsQid); } catch (e0) {}
        return routeSRSDetail(srsQid);
      }
      if (p === QUIZ_API + '/meta' && m === 'POST') {
        return routeMeta(body);
      }
      if (p === QUIZ_API + '/questions' && m === 'GET') {
        return routeQuestions(q);
      }
      if (p === QUIZ_API + '/tree' && m === 'GET') {
        return routeTree(q);
      }
      if (p === QUIZ_API + '/questions/facets' && m === 'GET') {
        return routeFacets(q);
      }
      return Promise.reject(makeErr('游客模式不支持该接口：' + p, 404, { error: '游客模式不支持该接口', path: p }));
    });
  }

  /* -- 7. 内联 SVG 图标（零 emoji） --------------------------------- */

  function createSvg(paths, size, cls) {
    if (typeof document === 'undefined' || typeof document.createElementNS !== 'function') {
      return null;
    }
    var ns = 'http://www.w3.org/2000/svg';
    var svg = document.createElementNS(ns, 'svg');
    var dim = String(size || 18);
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('width', dim);
    svg.setAttribute('height', dim);
    svg.setAttribute('fill', 'none');
    svg.setAttribute('stroke', 'currentColor');
    svg.setAttribute('stroke-width', '2');
    svg.setAttribute('stroke-linecap', 'round');
    svg.setAttribute('stroke-linejoin', 'round');
    svg.setAttribute('aria-hidden', 'true');
    if (cls) { svg.setAttribute('class', cls); }
    for (var i = 0; i < paths.length; i++) {
      var node = document.createElementNS(ns, 'path');
      node.setAttribute('d', paths[i]);
      svg.appendChild(node);
    }
    return svg;
  }

  function svgWarn(size) {
    return createSvg([
      'M10.29 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z',
      'M12 9v4',
      'M12 17h.01'
    ], size || 18, 'qzg-ico');
  }

  function svgLock(size) {
    return createSvg([
      'M7 11V7a5 5 0 0 1 10 0v4',
      'M5 11h14v10H5z'
    ], size || 22, 'qzg-ico');
  }

  /* -- 8. 主题安全样式与 UI 组件（使用主题变量与 color-mix） ---------- */

  var GUEST_CSS = [
    '.qzg-topbar{',
    '  position:sticky;top:0;z-index:1200;',
    '  display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:.5rem .75rem;',
    '  padding:.55rem 1rem;',
    '  background:color-mix(in srgb,#d97706 14%,var(--card));',
    '  border-bottom:1px solid color-mix(in srgb,#d97706 42%,var(--border));',
    '  color:var(--foreground);',
    '}',
    'html.dark .qzg-topbar{background:color-mix(in srgb,#d97706 20%,var(--card));border-bottom-color:color-mix(in srgb,#f59e0b 45%,var(--border))}',
    'html:not(.light) .qzg-topbar{background:color-mix(in srgb,#d97706 20%,var(--card));border-bottom-color:color-mix(in srgb,#f59e0b 45%,var(--border))}',
    'body.qz-immersive .qzg-topbar{display:none}',
    '.qzg-topbar-lead{display:flex;align-items:center;gap:.45rem;font-weight:600;color:#b45309}',
    'html.dark .qzg-topbar-lead{color:#fbbf24}',
    'html:not(.light) .qzg-topbar-lead{color:#fbbf24}',
    '.qzg-topbar-actions{display:flex;flex-wrap:wrap;align-items:center;gap:.4rem}',
    '.qzg-ico{flex:0 0 auto;display:inline-block;vertical-align:middle}',
    '.qzg-link{',
    '  display:inline-flex;align-items:center;gap:.25rem;padding:.35rem .7rem;border-radius:999px;',
    '  border:1px solid color-mix(in srgb,var(--primary) 38%,var(--border));',
    '  background:var(--background);color:var(--foreground);text-decoration:none;font-weight:600;',
    '}',
    '.qzg-link:hover{background:color-mix(in srgb,var(--foreground) 8%,var(--background))}',
    '.qzg-overlay{',
    '  position:fixed;inset:0;z-index:2000;display:flex;align-items:center;justify-content:center;',
    '  padding:1rem;background:color-mix(in srgb,#000 58%,transparent);',
    '}',
    'html.dark .qzg-overlay{background:color-mix(in srgb,#000 72%,transparent)}',
    'html:not(.light) .qzg-overlay{background:color-mix(in srgb,#000 72%,transparent)}',
    '.qzg-dialog{',
    '  width:100%;max-width:30rem;padding:1.5rem 1.4rem;border-radius:1rem;',
    '  background:var(--card);color:var(--foreground);',
    '  border:2px solid color-mix(in srgb,#dc2626 55%,var(--border));',
    '  box-shadow:var(--shadow-md);',
    '}',
    'html.dark .qzg-dialog{border-color:color-mix(in srgb,#f87171 55%,var(--border))}',
    'html:not(.light) .qzg-dialog{border-color:color-mix(in srgb,#f87171 55%,var(--border))}',
    '.qzg-dialog.is-info{border-color:color-mix(in srgb,#d97706 55%,var(--border))}',
    'html.dark .qzg-dialog.is-info{border-color:color-mix(in srgb,#fbbf24 55%,var(--border))}',
    'html:not(.light) .qzg-dialog.is-info{border-color:color-mix(in srgb,#fbbf24 55%,var(--border))}',
    '.qzg-dialog-head{display:flex;align-items:center;gap:.6rem;margin-bottom:.75rem;color:#dc2626}',
    'html.dark .qzg-dialog-head{color:#f87171}',
    'html:not(.light) .qzg-dialog-head{color:#f87171}',
    '.qzg-dialog.is-info .qzg-dialog-head{color:#b45309}',
    'html.dark .qzg-dialog.is-info .qzg-dialog-head{color:#fbbf24}',
    'html:not(.light) .qzg-dialog.is-info .qzg-dialog-head{color:#fbbf24}',
    '.qzg-warn-box{',
    '  margin:.75rem 0 1rem;padding:.85rem 1rem;border-radius:.75rem;line-height:1.7;font-weight:600;',
    '  background:color-mix(in srgb,#dc2626 10%,var(--background));',
    '  border:1px solid color-mix(in srgb,#dc2626 35%,var(--border));',
    '  color:var(--foreground);',
    '}',
    'html.dark .qzg-warn-box{background:color-mix(in srgb,#dc2626 18%,var(--background))}',
    'html:not(.light) .qzg-warn-box{background:color-mix(in srgb,#dc2626 18%,var(--background))}',
    '.qzg-ack-row{display:flex;align-items:flex-start;gap:.55rem;margin:.9rem 0 1.1rem;cursor:pointer;line-height:1.5;font-weight:600}',
    '.qzg-ack-row input{margin-top:.25rem;width:1.1rem;height:1.1rem;flex:0 0 auto}',
    '.qzg-dialog-foot{display:flex;flex-wrap:wrap;align-items:center;justify-content:flex-end;gap:.6rem}',
    '.qzg-toast{',
    '  position:fixed;bottom:1.25rem;left:50%;translate:-50% 0;z-index:2200;',
    '  padding:.55rem 1rem;border-radius:999px;background:var(--primary);color:var(--primary-foreground);',
    '  box-shadow:var(--shadow-md);max-width:90vw;text-align:center;',
    '}',
    '.qzg-idb-err{',
    '  max-width:32rem;margin:2rem auto;padding:1.5rem 1.4rem;border-radius:1rem;',
    '  background:var(--card);color:var(--foreground);',
    '  border:2px solid color-mix(in srgb,#dc2626 55%,var(--border));',
    '  box-shadow:var(--shadow-md);',
    '}',
    'html.dark .qzg-idb-err{border-color:color-mix(in srgb,#f87171 55%,var(--border))}',
    'html:not(.light) .qzg-idb-err{border-color:color-mix(in srgb,#f87171 55%,var(--border))}'
  ].join('\n');

  function injectStyles() {
    if (typeof document === 'undefined' || !document.head || !document.createElement) { return; }
    if (document.getElementById && document.getElementById('qzg-style')) { return; }
    var style = document.createElement('style');
    style.id = 'qzg-style';
    style.type = 'text/css';
    style.appendChild(document.createTextNode(GUEST_CSS));
    document.head.appendChild(style);
  }

  function makeEl(tag, cls, text) {
    var el = document.createElement(tag);
    if (cls) { el.className = cls; }
    if (text !== undefined && text !== null) { el.textContent = String(text); }
    return el;
  }

  var toastTimer = 0;
  function showMiniToast(msg) {
    if (typeof document === 'undefined' || !document.body) { return; }
    injectStyles();
    var old = document.getElementById && document.getElementById('qzg-toast');
    if (old && old.parentNode) { old.parentNode.removeChild(old); }
    var node = makeEl('div', 'qzg-toast', msg);
    node.id = 'qzg-toast';
    document.body.appendChild(node);
    if (toastTimer) { clearTimeout(toastTimer); }
    toastTimer = setTimeout(function () {
      toastTimer = 0;
      if (node.parentNode) { node.parentNode.removeChild(node); }
    }, 2800);
  }

  function mountIdbErrorCard() {
    if (typeof document === 'undefined' || !document.body) { return null; }
    injectStyles();
    var existing = document.getElementById && document.getElementById('qzg-idb-err');
    if (existing) { return existing; }
    var card = makeEl('div', 'qz-card qzg-idb-err');
    card.id = 'qzg-idb-err';
    card.setAttribute('role', 'alert');
    var head = makeEl('div', 'qzg-dialog-head');
    var ico = svgWarn(24);
    if (ico) { head.appendChild(ico); }
    head.appendChild(makeEl('h2', 'qz-h', '无法启用本地刷题进度'));
    card.appendChild(head);
    card.appendChild(makeEl('p', 'qzg-warn-box', IDB_BLOCK_MESSAGE));
    card.appendChild(makeEl('p', 'qz-sub', '微信/QQ 内置浏览器或无痕模式常会禁止 IndexedDB。切换系统浏览器后再打开，或前往正式版使用口令登录。'));
    var foot = makeEl('div', 'qzg-dialog-foot');
    var link = makeEl('a', 'qzg-link', '前往正式版（需口令）');
    link.href = '/blog/quiz';
    foot.appendChild(link);
    card.appendChild(foot);
    if (document.body.firstChild) {
      document.body.insertBefore(card, document.body.firstChild);
    } else {
      document.body.appendChild(card);
    }
    return card;
  }

  function mountTopBar() {
    if (typeof document === 'undefined' || !document.body) { return null; }
    injectStyles();
    var existing = document.getElementById && document.getElementById('qzg-topbar');
    if (existing) { return existing; }
    var bar = makeEl('div', 'qzg-topbar');
    bar.id = 'qzg-topbar';
    bar.setAttribute('role', 'region');
    bar.setAttribute('aria-label', '游客本地模式状态栏');

    var lead = makeEl('div', 'qzg-topbar-lead');
    var ico = svgWarn(16);
    if (ico) { lead.appendChild(ico); }
    lead.appendChild(makeEl('span', '', '游客本地模式 · 仅存当前浏览器'));
    bar.appendChild(lead);

    var actions = makeEl('div', 'qzg-topbar-actions');
    var btnExport = makeEl('button', 'qz-btn is-sm is-soft', '导出备份 JSON');
    btnExport.type = 'button';
    btnExport.onclick = function () { downloadExportJSON(); };
    actions.appendChild(btnExport);

    var btnImport = makeEl('button', 'qz-btn is-sm is-soft', '导入恢复 JSON');
    btnImport.type = 'button';
    btnImport.onclick = function () { triggerImportJSON(); };
    actions.appendChild(btnImport);

    var linkFull = makeEl('a', 'qzg-link', '已有口令？切换正式版');
    linkFull.href = '/blog/quiz';
    actions.appendChild(linkFull);

    bar.appendChild(actions);
    if (document.body.firstChild) {
      document.body.insertBefore(bar, document.body.firstChild);
    } else {
      document.body.appendChild(bar);
    }
    return bar;
  }

  function showWarningModal() {
    if (typeof document === 'undefined' || !document.body) { return null; }
    injectStyles();
    var existing = document.getElementById && document.getElementById('qzg-warn-overlay');
    if (existing) { return existing; }

    var overlay = makeEl('div', 'qzg-overlay');
    overlay.id = 'qzg-warn-overlay';
    overlay.setAttribute('role', 'dialog');
    overlay.setAttribute('aria-modal', 'true');
    overlay.setAttribute('aria-label', '游客本地模式防丢提醒');

    var dialog = makeEl('div', 'qz-card qzg-dialog');
    var head = makeEl('div', 'qzg-dialog-head');
    var ico = svgWarn(26);
    if (ico) { head.appendChild(ico); }
    head.appendChild(makeEl('h2', 'qz-h', '重要提醒：进度仅存本机'));
    dialog.appendChild(head);

    dialog.appendChild(makeEl(
      'div',
      'qzg-warn-box',
      '清理浏览器缓存、切换设备/浏览器，或苹果手机长期未打开（Safari 策略），刷题进度会永久丢失且无法找回。'
    ));
    dialog.appendChild(makeEl(
      'p',
      'qz-sub',
      '建议定期点击顶部「导出备份 JSON」保存进度；已有身份口令可随时切换至正式版享受云端同步。'
    ));

    var label = makeEl('label', 'qzg-ack-row');
    var cb = makeEl('input', '');
    cb.type = 'checkbox';
    cb.id = 'qzg-ack-cb';
    label.appendChild(cb);
    label.appendChild(makeEl('span', '', '我已知晓进度仅存本机，不会自动云同步'));
    dialog.appendChild(label);

    var foot = makeEl('div', 'qzg-dialog-foot');
    var linkFull = makeEl('a', 'qzg-link', '已有口令？切换正式版');
    linkFull.href = '/blog/quiz';
    foot.appendChild(linkFull);

    var startBtn = makeEl('button', 'qz-btn is-primary', '开始刷题');
    startBtn.type = 'button';
    startBtn.id = 'qzg-ack-start';
    startBtn.disabled = true;
    cb.onchange = function () { startBtn.disabled = !cb.checked; };
    startBtn.onclick = function () {
      if (!cb.checked) { return; }
      startBtn.disabled = true;
      metaSet('ackWarning', true).then(function () {
        if (overlay.parentNode) { overlay.parentNode.removeChild(overlay); }
      }).catch(function () {
        if (overlay.parentNode) { overlay.parentNode.removeChild(overlay); }
      });
    };
    foot.appendChild(startBtn);
    dialog.appendChild(foot);
    overlay.appendChild(dialog);
    document.body.appendChild(overlay);
    return overlay;
  }

  function showBlockedModal(feature, customMsg) {
    var label = featureLabel(feature);
    if (blockedModalShown) {
      showMiniToast('游客不可用「' + label + '」，如需解锁请前往正式版');
      return null;
    }
    blockedModalShown = true;
    if (typeof document === 'undefined' || !document.body) { return null; }
    injectStyles();
    var old = document.getElementById && document.getElementById('qzg-block-overlay');
    if (old && old.parentNode) { old.parentNode.removeChild(old); }

    var overlay = makeEl('div', 'qzg-overlay');
    overlay.id = 'qzg-block-overlay';
    overlay.setAttribute('role', 'dialog');
    overlay.setAttribute('aria-modal', 'true');
    overlay.setAttribute('aria-label', BLOCK_TITLE);

    var dialog = makeEl('div', 'qz-card qzg-dialog is-info');
    var head = makeEl('div', 'qzg-dialog-head');
    var ico = svgLock(22);
    if (ico) { head.appendChild(ico); }
    head.appendChild(makeEl('h2', 'qz-h', BLOCK_TITLE));
    dialog.appendChild(head);

    dialog.appendChild(makeEl('p', 'qz-sub', customMsg || ('游客不可用「' + label + '」— 如需 AI 错因解析、云端同步、划词批注与全题库，请联系站长获取身份令牌')));
    dialog.appendChild(makeEl('p', 'qz-badge is-warn', '当前受限功能：' + label));

    var foot = makeEl('div', 'qzg-dialog-foot');
    var linkFull = makeEl('a', 'qzg-link', '前往正式版');
    linkFull.href = '/blog/quiz';
    foot.appendChild(linkFull);

    var closeBtn = makeEl('button', 'qz-btn is-primary', '我知道了');
    closeBtn.type = 'button';
    closeBtn.onclick = function () {
      if (overlay.parentNode) { overlay.parentNode.removeChild(overlay); }
    };
    foot.appendChild(closeBtn);
    dialog.appendChild(foot);
    overlay.appendChild(dialog);
    overlay.onclick = function (ev) {
      if (ev && ev.target === overlay && overlay.parentNode) {
        overlay.parentNode.removeChild(overlay);
      }
    };
    document.body.appendChild(overlay);
    return overlay;
  }

  /* -- 9. 全局挂接与启动 -------------------------------------------- */

  var guestReady = null;
  function initGuest() {
    if (guestReady) { return guestReady; }
    injectStyles();
    mountTopBar();
    getSyncChannel();
    guestReady = openDB().then(function () {
      return ensureSeeded();
    }).then(function () {
      return metaGet('ackWarning', false);
    }).then(function (acked) {
      if (acked !== true) {
        showWarningModal();
      }
      return true;
    }).catch(function () {
      mountIdbErrorCard();
      return false;
    });
    return guestReady;
  }

  if (typeof window !== 'undefined') {
    window.__qzGuestBlocked = function (feature, customMsg) {
      showBlockedModal(feature, customMsg);
      return true;
    };
    window.__qzGuestFetch = guestFetch;
    window.__qzGuest = {
      DB_NAME: DB_NAME,
      DB_VERSION: DB_VERSION,
      CUSTOM_BANK_MAX_QUESTIONS: CUSTOM_BANK_MAX_QUESTIONS,
      FEATURE_LABELS: cloneObj(FEATURE_LABELS),
      ready: function () { return guestReady || initGuest(); },
      isAvailable: function () { return !idbState.failed; },
      isGuestMode: function () { return true; },
      previewCustomBank: previewCustomBank,
      exportData: exportData,
      importData: importData,
      clearAll: clearAll,
      downloadExportJSON: downloadExportJSON,
      triggerImportJSON: triggerImportJSON,
      showWarningModal: showWarningModal,
      showBlockedModal: showBlockedModal,
      mountTopBar: mountTopBar,
      mountIdbErrorCard: mountIdbErrorCard,
      getDayYmd: getDayYmd
    };
  }

  if (typeof document !== 'undefined') {
    if (document.readyState === 'loading' && typeof document.addEventListener === 'function') {
      document.addEventListener('DOMContentLoaded', function () { initGuest(); });
    } else {
      initGuest();
    }
  }
})();
`

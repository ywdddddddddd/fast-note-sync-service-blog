package routers

// The browser-side smoke test of the workbench script.
//
// TestQuizV2ScriptHasNoBackticksAndParses proves the script parses. This proves it *runs*: a
// minimal DOM and fetch shim boots it, clicks through all six views, renders and submits one
// question of each q_mode, requeues a wrong plan answer, sits a mock exam, streams the AI
// drawer and resolves a related note. The shim is not jsdom on purpose — it supports exactly
// the selectors and properties this script uses, so a new DOM API in the script shows up here
// as a failure rather than as a surprise in a browser.
//
// 工作台脚本的浏览器侧冒烟测试。
//
// TestQuizV2ScriptHasNoBackticksAndParses 证明脚本能解析；这个证明它能跑：一套最小 DOM 与 fetch
// 垫片把它启动起来，点过六个视图，渲染并提交四种 qMode 各一道题，让计划里的错答回炉，坐一场模考，
// 流式接收 AI 抽屉，并解析一条关联笔记。垫片刻意不是 jsdom——它只支持这份脚本真正用到的选择器与
// 属性，因此脚本里新出现一个 DOM API 会在这里失败，而不是在浏览器里变成惊喜。

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// blogQuizV2DOMHarness is the shim plus the drive. It reads the script path from argv[2] so the
// script under test is always the constant above, never a copy that could drift.
//
// blogQuizV2DOMHarness 是垫片加驱动。它从 argv[2] 读取脚本路径，因此被测脚本永远是上面的常量，
// 而不是一份可能漂移的拷贝。
const blogQuizV2DOMHarness = `'use strict';
/* A minimal DOM + fetch shim, just large enough to boot the workbench script and drive it.
   It is deliberately not jsdom: the point is to prove the shipped script runs, not to test a
   browser. Every selector used by the script is supported: #id, .class, tag, [attr="v"], and
   comma lists (closest() uses one). */

const fs = require('fs');
const vm = require('vm');

let failures = 0;
function assert(cond, msg) {
  if (!cond) { failures++; console.error('FAIL: ' + msg); }
  else { console.log('ok: ' + msg); }
}

class TextNode {
  constructor(text) {
    this.nodeType = 3;
    this.text = String(text);
    this.parentNode = null;
  }
  get textContent() { return this.text; }
  set textContent(v) { this.text = String(v); }
  get innerHTML() { return this.text; }
}

class Elem {
  constructor(tag) {
    this.nodeType = 1;
    this.tagName = String(tag).toUpperCase();
    this.children = [];
    this.parentNode = null;
    this.attrs = {};
    this.listeners = {};
    this.style = {};
    this.className = '';
    this.id = '';
    this.hidden = false;
    this.disabled = false;
    this.checked = false;
    this.value = '';
    this._text = '';
    this._html = '';
  }
  get firstChild() { return this.children[0] || null; }
  get classList() {
    const self = this;
    return {
      contains: function (c) { return self.className.split(/\s+/).indexOf(c) >= 0; },
      add: function (c) { if (!this.contains(c)) { self.className = (self.className + ' ' + c).trim(); } },
      remove: function (c) {
        self.className = self.className.split(/\s+/).filter(function (x) { return x && x !== c; }).join(' ');
      }
    };
  }
  get textContent() {
    let out = this._text || '';
    for (let i = 0; i < this.children.length; i++) { out += this.children[i].textContent || ''; }
    if (!out && this._html) { return this._html.replace(/<[^>]*>/g, ''); }
    return out;
  }
  set textContent(v) { this.children = []; this._text = String(v); this._html = ''; }
  get innerHTML() { return this._html || this.textContent; }
  set innerHTML(v) { this.children = []; this._text = ''; this._html = String(v); }
  appendChild(n) { n.parentNode = this; this.children.push(n); return n; }
  removeChild(n) {
    const i = this.children.indexOf(n);
    if (i >= 0) { this.children.splice(i, 1); n.parentNode = null; }
    return n;
  }
  setAttribute(k, v) {
    this.attrs[k] = String(v);
    if (k === 'id') { this.id = String(v); }
    if (k === 'class') { this.className = String(v); }
  }
  getAttribute(k) {
    if (Object.prototype.hasOwnProperty.call(this.attrs, k)) { return this.attrs[k]; }
    if (k === 'id') { return this.id || null; }
    if (k === 'class') { return this.className || null; }
    return null;
  }
  removeAttribute(k) { delete this.attrs[k]; }
  addEventListener(ev, fn) { (this.listeners[ev] = this.listeners[ev] || []).push(fn); }
  removeEventListener(ev, fn) {
    const l = this.listeners[ev] || [];
    const i = l.indexOf(fn);
    if (i >= 0) { l.splice(i, 1); }
  }
  dispatch(ev, arg) {
    const l = (this.listeners[ev] || []).slice();
    for (let i = 0; i < l.length; i++) { l[i].call(this, arg || { target: this }); }
  }
  click() {
    if (this.disabled) { return; }
    this.dispatch('click', { target: this, preventDefault: function () {}, stopPropagation: function () {} });
  }
  focus() {}
  select() {}
  scrollIntoView() {}
  closest(sel) {
    let n = this;
    while (n) {
      if (n.nodeType === 1 && matches(n, sel)) { return n; }
      n = n.parentNode;
    }
    return null;
  }
  matches(sel) { return matches(this, sel); }
  querySelector(sel) { return queryAll(this, sel)[0] || null; }
  querySelectorAll(sel) { return queryAll(this, sel); }
}

function parseSel(sel) {
  return String(sel).split(',').map(function (s) { return s.trim(); }).filter(Boolean);
}

function matchesPart(node, part) {
  if (node.nodeType !== 1) { return false; }
  let rest = part;
  const attrs = [];
  rest = rest.replace(/\[([a-zA-Z0-9_:-]+)(?:="([^"]*)")?\]/g, function (m, k, v) {
    attrs.push([k, v]);
    return '';
  });
  let id = '';
  const idm = rest.match(/#([a-zA-Z0-9_-]+)/);
  if (idm) { id = idm[1]; rest = rest.replace(idm[0], ''); }
  const classes = [];
  rest = rest.replace(/\.([a-zA-Z0-9_-]+)/g, function (m, c) { classes.push(c); return ''; });
  const tag = rest.trim();
  if (tag && node.tagName !== tag.toUpperCase()) { return false; }
  if (id && node.id !== id) { return false; }
  for (let i = 0; i < classes.length; i++) {
    if (!node.classList.contains(classes[i])) { return false; }
  }
  for (let i = 0; i < attrs.length; i++) {
    const got = node.getAttribute(attrs[i][0]);
    if (got === null || got === undefined) { return false; }
    if (attrs[i][1] !== undefined && String(got) !== attrs[i][1]) { return false; }
  }
  return true;
}

function matches(node, sel) {
  const parts = parseSel(sel);
  for (let i = 0; i < parts.length; i++) {
    if (matchesPart(node, parts[i])) { return true; }
  }
  return false;
}

function queryAll(root, sel) {
  const out = [];
  const parts = parseSel(sel);
  function walk(n) {
    const kids = n.children || [];
    for (let i = 0; i < kids.length; i++) {
      const c = kids[i];
      if (c.nodeType === 1) {
        for (let j = 0; j < parts.length; j++) {
          if (matchesPart(c, parts[j])) { out.push(c); break; }
        }
      }
      walk(c);
    }
  }
  walk(root);
  return out;
}

const doc = {
  nodeType: 9,
  listeners: {},
  body: new Elem('body'),
  documentElement: new Elem('html'),
  createElement: function (t) { return new Elem(t); },
  createTextNode: function (t) { return new TextNode(t); },
  getElementById: function (id) { return queryAll(doc.body, '#' + id)[0] || null; },
  querySelector: function (s) { return queryAll(doc.body, s)[0] || null; },
  querySelectorAll: function (s) { return queryAll(doc.body, s); },
  addEventListener: function (ev, fn) { (doc.listeners[ev] = doc.listeners[ev] || []).push(fn); },
  removeEventListener: function (ev, fn) {
    const l = doc.listeners[ev] || [];
    const i = l.indexOf(fn);
    if (i >= 0) { l.splice(i, 1); }
  }
};
doc.documentElement.appendChild(doc.body);

const store = {};
const localStorage = {
  getItem: function (k) { return Object.prototype.hasOwnProperty.call(store, k) ? store[k] : null; },
  setItem: function (k, v) { store[k] = String(v); },
  removeItem: function (k) { delete store[k]; }
};

/* ── fixtures ─────────────────────────────────────────────────────────── */

function opt(k, t) { return { key: k, text: t }; }

const Q1 = {
  qid: 'q1', rawId: 'r1', bankKey: 'kaoyan', subjectId: '63', subjectName: '口腔颌面外科学',
  chapterId: '63001', chapterName: '一、绪论', typeStr: '单选题', qMode: 1,
  stem: '牙冠最外层的组织是？', options: [opt('A', '牙釉质'), opt('B', '牙本质')],
  answer: 'A', explanation: '牙釉质覆盖牙冠表面。', restoreText: '教材原文：牙釉质是全身最硬的组织。',
  outlineText: '牙体解剖（掌握）', examYear: '2019', schoolName: '四川大学',
  sortOrder: 1, groupSeq: 0, difficulty: 2, dupSchoolCount: 3,
  dupSchools: ['四川大学(2019)', '北京大学(2018)', '复旦大学(2017)'],
  optionsList: null, userState: { qid: 'q1', status: 0, isFavorite: false, isWrongBook: false, noteText: '' }
};
const Q2 = {
  qid: 'q2', rawId: 'r2', bankKey: 'kaoyan', subjectId: '63', subjectName: '口腔颌面外科学',
  chapterId: '63001', chapterName: '一、绪论', typeStr: '多选题', qMode: 2,
  stem: '下列属于牙体硬组织的有？',
  options: [opt('A', '牙釉质'), opt('B', '牙本质'), opt('C', '牙髓')],
  answer: 'AB', explanation: '牙髓是软组织。', restoreText: '', outlineText: '',
  sortOrder: 2, groupSeq: 0, difficulty: 3, dupSchoolCount: 1, dupSchools: [],
  userState: { qid: 'q2', status: 0, isFavorite: false, isWrongBook: false, noteText: '' }
};
const Q3 = {
  qid: 'q3', rawId: 'r3', bankKey: 'school', subjectId: '11', subjectName: '安徽医科大学',
  chapterId: '11025', chapterName: '2002', typeStr: '判断题', qMode: 3,
  stem: '牙龈炎一定进展为牙周炎。', options: [opt('A', '对'), opt('B', '错')],
  answer: 'B', explanation: '并非必然进展。', restoreText: '', outlineText: '',
  sortOrder: 3, groupSeq: 0, difficulty: 1, dupSchoolCount: 1, dupSchools: [],
  /* 院校真题库的固定形状：subjectName 就是 schoolName，chapterName 就是 examYear。
     徽章必须去重，否则同一道题上会并排两个「安徽医科大学」与两个「2002」。 */
  schoolName: '安徽医科大学', examYear: '2002',
  userState: { qid: 'q3', status: 0, isFavorite: false, isWrongBook: false, noteText: '' }
};
const Q4 = {
  qid: 'q4', rawId: 'r4', bankKey: 'assistant', subjectId: '302022-4', subjectName: '第4站',
  chapterId: '302022-4015', chapterName: '病例分析（牙体牙髓）', typeStr: '名词解释', qMode: 4,
  stem: '牙周袋', options: [], answer: '牙周袋是龈沟深度超过3mm的病理状态。',
  explanation: '结合探诊深度与附着丧失判断。', restoreText: '教材原文', outlineText: '',
  sortOrder: 4, groupSeq: 0, difficulty: 4, dupSchoolCount: 1, dupSchools: [],
  userState: { qid: 'q4', status: 0, isFavorite: false, isWrongBook: false, noteText: '' }
};

const PLAN = {
  planId: 'plan-1', name: '真实题库 · 跨库计划',
  scope: { banks: ['kaoyan'], subjects: ['63'], chapters: [] },
  qModes: [1, 2, 3, 4], typeStrs: [], dailyNew: 20, dailyReview: 20, isActive: true,
  totalInScope: 716, learnedCount: 0, dueCount: 0, todayNewDone: 0, todayReviewDone: 0,
  todayCorrect: 0, todayWrong: 0, createdAt: 1, updatedAt: 1
};

const BOOT = {
  available: true, gateEnabled: false, profileHint: 'abcdef12',
  banks: [
    { bankKey: 'kaoyan', name: '考研考点题库', subjectLabel: '学科', chapterLabel: '章节', questionCount: 2550, doneCount: 0, correctCount: 0, wrongCount: 0 },
    { bankKey: 'school', name: '院校真题', subjectLabel: '院校', chapterLabel: '年份', questionCount: 24202, doneCount: 0, correctCount: 0, wrongCount: 0 },
    { bankKey: 'assistant', name: '口腔执业助理', subjectLabel: '学科', questionCount: 9032, doneCount: 0, correctCount: 0, wrongCount: 0 }
  ],
  prefs: { autoNext: false, shuffleOptions: false, fontSize: 'md', reciteDefault: false, activePlanId: 'plan-1' },
  plans: [PLAN],
  wrongBookCount: 1, favoriteCount: 2, totalDone: 5, totalCorrect: 4, todayDone: 2, todayCorrect: 2
};

const TREE = {
  bank: BOOT.banks[0],
  nodes: [{
    nodeId: '63', bankKey: 'kaoyan', parentId: '', title: '口腔颌面外科学', identityId: '63',
    level: 1, sortOrder: 1, questionCount: 535, doneCount: 0, correctCount: 0, wrongCount: 0,
    children: [{
      nodeId: '63001', bankKey: 'kaoyan', parentId: '63', title: '一、绪论', identityId: '63001',
      level: 2, sortOrder: 1, questionCount: 12, doneCount: 0, correctCount: 0, wrongCount: 0
    }]
  }]
};

const SEARCH_ITEMS = [{
  slug: 'n1', title: '口腔笔记 · 牙体解剖', sectionName: '口腔笔记',
  headingTitle: '牙釉质', anchorId: 'h1', targetUrl: '/blog/note-1#h1',
  /* 服务端的 snippetHtml 已转义，引号以 &#34; 出现。前端必须解码实体，
     否则屏幕上会出现字面的 &#34;。 */
  snippetHtml: '<mark>牙釉质</mark>是全身最硬的组织，别称&#34;珐琅质&#34;。', updatedAt: '2026-01-01'
}];

const REQUESTS = [];
globalThis.__REQ = REQUESTS;

function json(obj) {
  return {
    ok: true, status: 200,
    headers: { get: function () { return 'application/json; charset=utf-8'; } },
    json: function () { return Promise.resolve(obj); },
    text: function () { return Promise.resolve(JSON.stringify(obj)); }
  };
}
function sse(text) {
  const bytes = new TextEncoder().encode(text);
  let sent = false;
  return {
    ok: true, status: 200,
    headers: { get: function () { return 'text/event-stream; charset=utf-8'; } },
    body: {
      getReader: function () {
        return {
          read: function () {
            if (sent) { return Promise.resolve({ done: true, value: undefined }); }
            sent = true;
            return Promise.resolve({ done: false, value: bytes });
          }
        };
      }
    },
    text: function () { return Promise.resolve(text); }
  };
}

function qsParam(url, key) {
  const at = url.indexOf('?');
  if (at < 0) { return ''; }
  const parts = url.slice(at + 1).split('&');
  for (let i = 0; i < parts.length; i++) {
    const kv = parts[i].split('=');
    if (decodeURIComponent(kv[0]) === key) { return decodeURIComponent(kv[1] || ''); }
  }
  return '';
}

function answerResp(qid, correct, correctAnswer) {
  return {
    qid: qid, correct: correct, correctAnswer: correctAnswer,
    userState: {
      qid: qid, status: correct ? 1 : 3, lastChoice: '', lastCorrect: correct,
      attemptCount: 1, wrongCount: correct ? 0 : 1, streakCorrect: correct ? 1 : 0,
      isWrongBook: !correct, isFavorite: false, noteText: '', updatedAt: 1
    },
    srs: { qid: qid, state: 2, stability: 1, difficulty: 5, reps: 1, lapses: 0, dueAt: 9999999999, lastReviewAt: 1, nextLabel: '明天复习' }
  };
}

function fetchShim(path, opt) {
  const method = (opt && opt.method) || 'GET';
  let body = null;
  if (opt && opt.body) { try { body = JSON.parse(opt.body); } catch (e) { body = opt.body; } }
  REQUESTS.push({ method: method, path: path, body: body });

  if (path.indexOf('/api/blog/quiz/bootstrap') === 0) { return Promise.resolve(json(BOOT)); }
  if (path.indexOf('/api/blog/quiz/tree') === 0) { return Promise.resolve(json(TREE)); }
  if (path.indexOf('/api/blog/quiz/plans/estimate') === 0) { return Promise.resolve(json({ count: 716 })); }
  if (path.indexOf('/api/blog/quiz/plans/') === 0 && path.indexOf('/queue') > 0) {
    return Promise.resolve(json({ plan: PLAN, reviewCount: 0, newCount: 1, questions: [Q1] }));
  }
  if (path.indexOf('/api/blog/quiz/plans') === 0 && method === 'POST') { return Promise.resolve(json(PLAN)); }
  if (path.indexOf('/api/blog/quiz/plans') === 0) { return Promise.resolve(json({ items: [PLAN] })); }
  if (path.indexOf('/api/blog/quiz/questions') === 0) {
    const mode = qsParam(path, 'mode');
    const status = qsParam(path, 'status');
    const qmodes = qsParam(path, 'q_modes');
    let items = [Q1, Q2, Q3, Q4];
    if (status === 'high_freq') { items = [Q1]; }
    else if (mode === 'wrong') { items = [Q3]; }
    else if (mode === 'favorite') { items = [Q1]; }
    else if (qmodes === '2') { items = [Q2]; }
    else if (qmodes === '4') { items = [Q4]; }
    return Promise.resolve(json({ total: items.length, offset: 0, limit: 50, checkpointQid: '', checkpointIndex: 0, questions: items }));
  }
  if (path.indexOf('/api/blog/quiz/answer') === 0) {
    const q = body && body.qid;
    const chosen = (body && body.choice) || '';
    const answer = q === 'q1' ? 'A' : q === 'q2' ? 'AB' : q === 'q3' ? 'B' : '';
    const correct = q === 'q4' ? Number(body.rating) >= 3 : chosen.toUpperCase() === answer;
    return Promise.resolve(json(answerResp(q, correct, answer)));
  }
  if (path.indexOf('/api/blog/quiz/meta') === 0) {
    return Promise.resolve(json({
      qid: body && body.qid, status: 0, lastChoice: '', lastCorrect: false, attemptCount: 0,
      wrongCount: 0, streakCorrect: 0, isWrongBook: false,
      isFavorite: !!(body && body.isFavorite), noteText: (body && body.noteText) || '', updatedAt: 1
    }));
  }
  if (path.indexOf('/api/blog/quiz/srs/adjust') === 0) {
    return Promise.resolve(json({ qid: body && body.qid, state: 2, stability: 4, difficulty: 3.2, reps: 2, lapses: 0, dueAt: 9999999999, lastReviewAt: 1, nextLabel: '4 天后复习' }));
  }
  if (path.indexOf('/api/blog/quiz/prefs') === 0) { return Promise.resolve(json({ ok: true })); }
  if (path.indexOf('/api/blog/quiz/exam/start') === 0) {
    return Promise.resolve(json({
      sessionSeed: 'seed-1', title: '自定义模考 · 考研考点题库', mode: 'exam',
      durationSec: 3600, totalCount: 2, questions: [Q1, Q3]
    }));
  }
  if (path.indexOf('/api/blog/quiz/exam/submit') === 0) {
    return Promise.resolve(json({
      sessionId: 'sess-1', title: '自定义模考', mode: 'exam', totalCount: 2, answeredCount: 2,
      correctCount: 2, wrongCount: 0, objectiveCount: 2, objectiveCorrect: 2, subjectiveCount: 0,
      durationSec: 30, accuracy: 1, wrongQids: [],
      typeStats: [{ typeStr: '单选题', total: 1, correct: 1 }, { typeStr: '判断题', total: 1, correct: 1 }],
      createdAt: 1
    }));
  }
  if (path.indexOf('/api/blog/quiz/exam/history') === 0) {
    return Promise.resolve(json({ items: [{ sessionId: 'sess-1', title: '模考', mode: 'exam', totalCount: 2, answeredCount: 2, correctCount: 2, durationSec: 30, accuracy: 1, createdAt: 1700000000 }] }));
  }
  if (path.indexOf('/api/blog/quiz/export') === 0) { return Promise.resolve(json({})); }
  if (path.indexOf('/api/blog/search') === 0) { return Promise.resolve(json({ query: 'x', total: 1, items: SEARCH_ITEMS })); }
  if (path.indexOf('/api/blog/ask') === 0) {
    return Promise.resolve(sse(
      'data: {"type":"retrieval","sources":[]}\n\n' +
      'data: {"type":"delta","text":"牙釉质是最硬的"}\n\n' +
      'data: {"type":"delta","text":"组织。"}\n\n' +
      'data: {"type":"citations","citations":[{"index":1,"title":"口腔笔记 · 牙体解剖","url":"/blog/note-1#h1"}]}\n\n' +
      'data: {"type":"done"}\n\n'
    ));
  }
  return Promise.resolve(json({ ok: true }));
}

/* ── globals ──────────────────────────────────────────────────────────── */

const root = doc.createElement('main');
root.id = 'fns-quiz-app';
root.className = 'fns-quiz quiz-app';
root.setAttribute('data-initial-tab', 'plan');
root.setAttribute('data-gate-enabled', '0');
doc.body.appendChild(root);

globalThis.document = doc;
globalThis.localStorage = localStorage;
globalThis.fetch = fetchShim;
globalThis.AbortController = class { constructor() { this.signal = {}; } abort() {} };
globalThis.window = {
  innerWidth: 1280,
  scrollTo: function () {},
  location: { href: '', reload: function () {} },
  AbortController: globalThis.AbortController,
  addEventListener: function () {}
};

/* ── helpers ──────────────────────────────────────────────────────────── */

function flush(n) {
  let p = Promise.resolve();
  for (let i = 0; i < (n || 8); i++) {
    p = p.then(function () { return new Promise(function (r) { setTimeout(r, 0); }); });
  }
  return p;
}
function all(sel) { return queryAll(doc.body, sel); }
function text() { return doc.body.textContent; }
function byText(sel, needle) {
  return all(sel).filter(function (n) { return n.textContent.indexOf(needle) >= 0; });
}
function clickText(sel, needle) {
  const list = byText(sel, needle);
  assert(list.length > 0, 'found ' + sel + ' containing ' + needle);
  if (!list.length) { return null; }
  list[0].click();
  return list[0];
}
function lastReq(fragment) {
  for (let i = REQUESTS.length - 1; i >= 0; i--) {
    if (REQUESTS[i].path.indexOf(fragment) >= 0) { return REQUESTS[i]; }
  }
  return null;
}
function count(sel) { return all(sel).length; }
function rowButtons() {
  const out = [];
  all('.qz-res-a').forEach(function (row) {
    const b = row.querySelectorAll('.qz-btn');
    if (b.length) { out.push(b[0]); }
  });
  return out;
}

/* ── the drive ────────────────────────────────────────────────────────── */

(async function main() {
  const scriptPath = process.argv[2];
  const src = fs.readFileSync(scriptPath, 'utf8');
  vm.runInThisContext(src, { filename: 'quiz-v2.js' });
  await flush(12);

  assert(text().indexOf('累计刷题') >= 0, 'plan view renders the overview');
  assert(text().indexOf('真实题库 · 跨库计划') >= 0, 'plan view renders the saved plan');
  assert(doc.body.textContent.indexOf('abcdef12') >= 0, 'bootstrap profile hint is shown');

  // ── six views ──
  clickText('.qz-tab', '章节刷题'); await flush(10);
  assert(text().indexOf('按学科与章节推进') >= 0, 'chapter view renders');
  assert(count('.qz-acc') > 0, 'chapter tree rendered its roots');

  clickText('.qz-tab', '模拟考场'); await flush(10);
  assert(text().indexOf('院校真题整卷') >= 0, 'exam view renders');
  assert(text().indexOf('历史模考') >= 0, 'exam history card renders');

  clickText('.qz-tab', '专项搜题'); await flush(6);
  assert(text().indexOf('跨库按关键词与条件筛题') >= 0, 'search view renders');

  clickText('.qz-tab', '错题本'); await flush(10);
  assert(text().indexOf('错题本') >= 0, 'wrong book view renders');

  clickText('.qz-tab', '收藏夹'); await flush(10);
  assert(text().indexOf('收藏的题不会因为答对而消失') >= 0, 'favourite view renders');

  clickText('.qz-tab', '计划复习'); await flush(6);
  assert(text().indexOf('开始今日学习') >= 0, 'plan view is reachable again');

  // Settings and the plan editor are the two largest dialogs; a dead identifier in either
  // would only show up when a reader opens it.
  clickText('.qz-tool', '设置'); await flush(4);
  assert(text().indexOf('自动跳题') >= 0, 'settings dialog opened');
  clickText('.qz-btn', '完成'); await flush(2);

  clickText('.qz-btn', '编辑'); await flush(10);
  assert(text().indexOf('计划名称') >= 0, 'plan editor opened');
  assert(text().indexOf('当前范围共') >= 0, 'plan editor estimated the scope');
  assert(text().indexOf('口腔颌面外科学') >= 0, 'plan editor rendered the bank tree');

  // Scope serialisation: a single subject must not smuggle the whole bank in. The shipped bug
  // sent banks:['kaoyan'] together with subjects:['kaoyan:s:63'], so the estimate answered 2550
  // (the whole bank) instead of the subject's own count.
  var bankRow = all('.qz-tree-row')[0];
  var bankCb = bankRow.querySelector('input');
  bankCb.checked = false;
  bankCb.dispatch('change', { target: bankCb }); await flush(6);
  var subjectRow = all('.qz-tree-row.is-l2')[0];
  var subjectCb = subjectRow.querySelector('input');
  subjectCb.checked = true;
  subjectCb.dispatch('change', { target: subjectCb }); await flush(6);
  var estReq = lastReq('/plans/estimate');
  assert(estReq && estReq.body && estReq.body.scope, 'the plan editor re-estimated after a tick');
  assert(estReq.body.scope.banks.length === 0, 'a partial subject selection keeps scope.banks empty');
  assert(estReq.body.scope.subjects.length === 1 && estReq.body.scope.subjects[0] === '63',
    'the subject node id is what the estimate receives');
  assert(estReq.body.scope.chapters.length === 0, 'a whole subject clears its explicit chapters');

  clickText('.qz-btn', '取消'); await flush(2);

  clickText('.qz-btn', '删除'); await flush(4);
  assert(text().indexOf('只删计划本身') >= 0, 'delete dialog opened');
  clickText('.qz-btn', '保留'); await flush(2);

  // ── four qModes: render and submit ──
  clickText('.qz-tab', '专项搜题'); await flush(6);
  const searchInput = all('.qz-input')[0];
  searchInput.value = '牙';
  clickText('.qz-btn', '搜索'); await flush(10);
  assert(count('.qz-res-row') === 4, 'search rendered the four qMode rows');
  (function () {
    /* 院校真题库的 subjectName 就是 schoolName，所以搜题结果行曾经并排两个「安徽医科大学」。 */
    var dupes = [];
    all('.qz-res-row').forEach(function (row) {
      var seen = {};
      row.querySelectorAll('.qz-badge').forEach(function (n) {
        var t = n.textContent;
        if (seen[t]) { dupes.push(t); }
        seen[t] = true;
      });
    });
    assert(dupes.length === 0, 'no search row repeats a badge: ' + dupes.join(','));
  })();

  // qMode 1: single choice
  rowButtons()[0].click(); await flush(6);
  assert(count('.qz-opt') === 2, 'qMode 1 renders its two options');
  assert(count('#qz-confirm') === 0, 'qMode 1 has no multi confirm button');
  all('.qz-opt')[0].click(); await flush(8);
  let req = lastReq('/quiz/answer');
  assert(req && req.body.choice === 'A', 'qMode 1 submitted the clicked letter');
  assert(text().indexOf('答案与解析') >= 0, 'qMode 1 revealed the explanation');
  assert(text().indexOf('教材考点还原') >= 0, 'qMode 1 revealed the textbook restore block');
  await flush(8);
  assert(doc.body.textContent.indexOf('口腔笔记 · 牙体解剖') >= 0, 'related notes resolved through /api/blog/search');
  assert(doc.body.textContent.indexOf('别称"珐琅质"') >= 0, 'the snippet entity &#34; is decoded before rendering');
  assert(doc.body.textContent.indexOf('&#34;') < 0, 'no literal entity survives into the page text');
  assert(all('a').filter(function (a) { return a.href === '/blog/note-1#h1'; }).length > 0, 'related note link carries the anchor');

  // AI drawer
  clickText('.qz-btn', '问问道 AI'); await flush(12);
  assert(doc.body.textContent.indexOf('牙釉质是最硬的') >= 0, 'AI drawer streamed the answer');
  assert(all('a').filter(function (a) { return a.href === '/blog/note-1#h1'; }).length > 1, 'AI drawer rendered its citation');
  clickText('.qz-tool', '✕'); await flush(2);

  clickText('.qz-tool', '返回'); await flush(8);

  // qMode 2: multiple choice
  rowButtons()[1].click(); await flush(6);
  assert(count('.qz-opt') === 3, 'qMode 2 renders its three options');
  assert(count('#qz-confirm') === 1, 'qMode 2 has a confirm button');
  assert(all('#qz-confirm')[0].disabled === true, 'qMode 2 confirm starts disabled');
  all('.qz-opt')[0].click();
  all('.qz-opt')[1].click(); await flush(2);
  assert(all('#qz-confirm')[0].disabled === false, 'qMode 2 confirm enables after a selection');
  all('#qz-confirm')[0].click(); await flush(8);
  req = lastReq('/quiz/answer');
  assert(req && req.body.choice === 'AB', 'qMode 2 submitted the sorted letter set');
  clickText('.qz-tool', '返回'); await flush(8);

  // qMode 3: true/false
  rowButtons()[2].click(); await flush(6);
  assert(count('.qz-opt') === 2, 'qMode 3 renders exactly two options');
  (function () {
    var meta = all('.qz-qmeta')[0];
    var labels = meta ? meta.querySelectorAll('.qz-badge').map(function (n) { return n.textContent; }) : [];
    assert(labels.filter(function (t) { return t === '安徽医科大学'; }).length === 1,
      'the school badge is rendered once, not twice');
    assert(labels.filter(function (t) { return t === '2002'; }).length === 1,
      'the exam-year badge is rendered once, not twice');
  })();
  all('.qz-opt')[1].click(); await flush(8);
  req = lastReq('/quiz/answer');
  assert(req && req.body.choice === 'B', 'qMode 3 submitted the chosen side');
  clickText('.qz-tool', '返回'); await flush(8);

  // qMode 4: subjective
  rowButtons()[3].click(); await flush(6);
  assert(count('.qz-opt') === 0, 'qMode 4 renders no options');
  assert(text().indexOf('自测草稿') >= 0, 'qMode 4 renders the self-test draft box');
  var reveals = all('.qz-btn').filter(function (n) { return n.textContent.indexOf('展开参考答案') >= 0; });
  assert(reveals.length === 1, 'the subjective question shows exactly one reveal button');
  clickText('.qz-btn', '展开参考答案'); await flush(4);
  clickText('.qz-btn', '已掌握'); await flush(8);
  req = lastReq('/quiz/answer');
  assert(req && req.body.rating === 4, 'qMode 4 submitted the self-rating');
  assert(text().indexOf('参考答案') >= 0, 'qMode 4 revealed the reference answer');

  // ── plan requeue ──
  clickText('.qz-tab', '计划复习'); await flush(6);
  clickText('.qz-btn', '开始今日学习'); await flush(10);
  assert(text().indexOf('复习 0 · 新学 1') >= 0, 'plan queue opened with its counts');
  all('.qz-opt')[1].click(); await flush(10);
  assert(text().indexOf('1 / 2') >= 0, 'a wrong answer in plan mode requeued the question');

  // ── mock exam: submit and report ──
  clickText('.qz-tab', '模拟考场'); await flush(8);
  clickText('.qz-exam-opt', '自定义模考'); await flush(4);
  clickText('.qz-btn', '开始考试'); await flush(10);
  assert(text().indexOf('⏱') >= 0, 'the exam timer is running');
  clickText('.qz-btn', '下一题'); await flush(4);
  clickText('.qz-btn', '完成本轮'); await flush(4);
  clickText('.qz-btn', '确认交卷'); await flush(12);
  assert(text().indexOf('成绩报告') >= 0, 'the exam report rendered');
  assert(text().indexOf('/ 100 分') >= 0, 'the report shows a score');
  assert(lastReq('/quiz/exam/submit') !== null, 'the paper was submitted');

  console.log('requests: ' + REQUESTS.length);
  if (failures > 0) {
    console.error('DOM SMOKE FAILED: ' + failures + ' assertion(s)');
    process.exit(1);
  }
  console.log('DOM SMOKE PASSED');
})().catch(function (e) {
  console.error('HARNESS ERROR: ' + (e && e.stack ? e.stack : e));
  process.exit(1);
});
`

// TestQuizV2ScriptDrivesARealDOM runs the harness under node.
//
// TestQuizV2ScriptDrivesARealDOM 在 node 下运行垫片。
func TestQuizV2ScriptDrivesARealDOM(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node is not on PATH; skipping the DOM smoke test")
	}
	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "quiz-v2.js")
	harnessPath := filepath.Join(dir, "harness.cjs")
	if err := os.WriteFile(scriptPath, []byte(blogQuizV2Script), 0o600); err != nil {
		t.Fatalf("write script: %v", err)
	}
	if err := os.WriteFile(harnessPath, []byte(blogQuizV2DOMHarness), 0o600); err != nil {
		t.Fatalf("write harness: %v", err)
	}
	cmd := exec.Command(node, harnessPath, scriptPath)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the workbench script failed its DOM smoke test: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "DOM SMOKE PASSED") {
		t.Fatalf("the harness did not report success:\n%s", out)
	}
}

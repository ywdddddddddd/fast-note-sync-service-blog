package routers

// The browser-side smoke test of the workbench script.
//
// TestQuizV2ScriptHasNoBackticksAndParses proves the script parses. This proves it *runs*: a
// minimal DOM and fetch shim boots it, walks the focus home, opens both queue kinds, switches the
// font scale, answers one question of each q_mode, requeues a wrong plan answer, sits a mock exam,
// generates and reads the site-wide shared AI explanation and resolves a related note. The shim is not
// jsdom on purpose — it supports
// exactly the selectors and properties this script uses, so a new DOM API in the script shows up
// here as a failure rather than as a surprise in a browser.
//
// 工作台脚本的浏览器侧冒烟测试。
//
// TestQuizV2ScriptHasNoBackticksAndParses 证明脚本能解析；这个证明它能跑：一套最小 DOM 与 fetch
// 垫片把它启动起来，走一遍焦点主页、两种队列、字号开关，四种 qMode 各答一道题，让计划里的错答回炉，
// 坐一场模考，流式接收 AI 抽屉，并解析一条关联笔记。垫片刻意不是 jsdom——它只支持这份脚本真正用到的
// 选择器与属性，因此脚本里新出现一个 DOM API 会在这里失败，而不是在浏览器里变成惊喜。

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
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
function eq(got, want, msg) {
  assert(String(got) === String(want), msg + ' (got ' + got + ', want ' + want + ')');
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

function makeStyle() {
  const props = {};
  return {
    setProperty: function (k, v) { props[k] = String(v); },
    getPropertyValue: function (k) {
      return Object.prototype.hasOwnProperty.call(props, k) ? props[k] : '';
    },
    removeProperty: function (k) { delete props[k]; }
  };
}

class Elem {
  constructor(tag) {
    this.nodeType = 1;
    this.tagName = String(tag).toUpperCase();
    this.children = [];
    this.parentNode = null;
    this.attrs = {};
    this.listeners = {};
    this.style = makeStyle();
    this.dataset = {};
    this.className = '';
    this.id = '';
    this.hidden = false;
    this.disabled = false;
    this.checked = false;
    this.value = '';
    this.scrollTop = 0;
    this.scrollHeight = 0;
    this._text = '';
    this._html = '';
  }
  get firstChild() { return this.children[0] || null; }
  get classList() {
    const self = this;
    return {
      contains: function (c) { return self.className.split(/\s+/).indexOf(c) >= 0; },
      add: function () {
        for (let i = 0; i < arguments.length; i++) {
          const c = arguments[i];
          if (c && !this.contains(c)) { self.className = (self.className + ' ' + c).trim(); }
        }
      },
      remove: function () {
        const drop = Array.prototype.slice.call(arguments);
        self.className = self.className.split(/\s+/).filter(function (x) { return x && drop.indexOf(x) < 0; }).join(' ');
      },
      toggle: function (c) {
        if (this.contains(c)) { this.remove(c); return false; }
        this.add(c);
        return true;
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
  insertBefore(n, ref) {
    n.parentNode = this;
    const i = this.children.indexOf(ref);
    if (i < 0) { this.children.push(n); } else { this.children.splice(i, 0, n); }
    return n;
  }
  removeChild(n) {
    const i = this.children.indexOf(n);
    if (i >= 0) { this.children.splice(i, 1); n.parentNode = null; }
    return n;
  }
  contains(n) {
    let cur = n;
    while (cur) {
      if (cur === this) { return true; }
      cur = cur.parentNode;
    }
    return false;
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
  getBoundingClientRect() { return { left: 0, right: 0, top: 0, bottom: 0, width: 0, height: 0 }; }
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

/* ── window: history, listeners, rAF, theme ──────────────────────────── */

const winListeners = {};
const history = {
  state: null,
  pushState: function (s) { history.state = s; },
  replaceState: function (s) { history.state = s; },
  back: function () { setTimeout(function () { fireWin('popstate', {}); }, 0); }
};
function fireWin(ev, arg) {
  const l = (winListeners[ev] || []).slice();
  for (let i = 0; i < l.length; i++) { l[i](arg); }
}
const THEMES = [];
const win = {
  innerWidth: 1280,
  scrollTo: function () {},
  location: { href: '/blog/quiz', reload: function () {} },
  AbortController: null,
  history: history,
  requestAnimationFrame: function (fn) { return setTimeout(fn, 0); },
  addEventListener: function (ev, fn) { (winListeners[ev] = winListeners[ev] || []).push(fn); },
  removeEventListener: function (ev, fn) {
    const l = winListeners[ev] || [];
    const i = l.indexOf(fn);
    if (i >= 0) { l.splice(i, 1); }
  },
  fnsApplyTheme: function (mode) {
    THEMES.push(mode);
    doc.documentElement.classList.remove('dark', 'light');
    if (mode === 'dark') { doc.documentElement.classList.add('dark'); }
    if (mode === 'light') { doc.documentElement.classList.add('light'); }
  }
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

/* 新 3 库的 A3/A4 有两种形状：带共用病例前缀的（Q5）和源导出里丢了 group 的（Q6）。
   Q7 是 A2 单题，用来证明那条提示只认 A3/A4。 */
const Q5 = {
  qid: 'q5', rawId: 'r5', bankKey: 'final', subjectId: 'F11', subjectName: '医学细胞生物学',
  chapterId: 'F111', chapterName: '第一章 绪论', typeStr: 'A3/A4型题', qMode: 1,
  stem: '该患者最可能的诊断是？', options: [opt('A', '牙髓炎'), opt('B', '牙周炎')],
  answer: 'A', explanation: '结合病史判断。', restoreText: '', outlineText: '',
  sortOrder: 5, groupSeq: 1, difficulty: 2, dupSchoolCount: 1, dupSchools: [],
  group: {
    groupKey: 'g9', groupType: 'a3a4', sharedStem: '患者男，35 岁，右下后牙痛三天。',
    sharedOptions: [], totalInGroup: 2
  },
  userState: { qid: 'q5', status: 0, isFavorite: false, isWrongBook: false, noteText: '' }
};
const Q6 = {
  qid: 'q6', rawId: 'r6', bankKey: 'final', subjectId: 'F11', subjectName: '医学细胞生物学',
  chapterId: 'F111', chapterName: '第一章 绪论', typeStr: 'A3/A4型题', qMode: 1,
  stem: '该患者下一步应做什么检查？', options: [opt('A', 'X 线片'), opt('B', 'CT')],
  answer: 'A', explanation: '先拍片。', restoreText: '', outlineText: '',
  sortOrder: 6, groupSeq: 0, difficulty: 2, dupSchoolCount: 1, dupSchools: [],
  userState: { qid: 'q6', status: 0, isFavorite: false, isWrongBook: false, noteText: '' }
};
const Q7 = {
  qid: 'q7', rawId: 'r7', bankKey: 'final', subjectId: 'F11', subjectName: '医学细胞生物学',
  chapterId: 'F111', chapterName: '第一章 绪论', typeStr: 'A2型题', qMode: 1,
  stem: '该患者最可能的诊断是？', options: [opt('A', '牙髓炎'), opt('B', '牙周炎')],
  answer: 'A', explanation: 'A2 是单个降级题。', restoreText: '', outlineText: '',
  sortOrder: 7, groupSeq: 0, difficulty: 2, dupSchoolCount: 1, dupSchools: [],
  /* 已生成过全站共享解析的题：按钮直接是「查看」，走 GET 而不是生成等待。 */
  hasAiExplain: true,
  userState: { qid: 'q7', status: 0, isFavorite: false, isWrongBook: false, noteText: '' }
};

const PLAN = {
  planId: 'plan-1', name: '真实题库 · 跨库计划',
  scope: { banks: [], subjects: ['63'], chapters: [] },
  qModes: [1, 2, 3, 4], typeStrs: [], dailyNew: 20, dailyReview: 20,
  skipTomorrowOnFirstRight: true, isActive: true,
  totalInScope: 716, learnedCount: 120, dueCount: 5, todayNewDone: 0, todayReviewDone: 0,
  todayCorrect: 0, todayWrong: 0, todayRemNew: 20, todayRemReview: 5,
  /* 今日到期 37 张、每日配额只放得下 5 张：首页必须把顺延的 32 张说出来。 */
  totalDueInScope: 37, overflowDueCount: 32,
  createdAt: 1, updatedAt: 1
};

const BOOT = {
  available: true, gateEnabled: false, profileHint: 'abcdef12',
  /* 6 大题库，顺序就是产品口径。首库是 final 而不是 kaoyan：S.bank 的初值必须能在
     列表里找到，否则章节页会对着一个不存在的库画「读取目录」。 */
  banks: [
    { bankKey: 'final', name: '口腔专业期末考试题', subjectLabel: '大类', chapterLabel: '章节', questionCount: 1200, doneCount: 80, correctCount: 60, wrongCount: 20 },
    { bankKey: 'kaoyan', name: '考研考点分类题', subjectLabel: '学科', chapterLabel: '章节', questionCount: 2550, doneCount: 0, correctCount: 0, wrongCount: 0 },
    { bankKey: 'school', name: '历年考研院校真题', subjectLabel: '院校', chapterLabel: '年份', questionCount: 24202, doneCount: 0, correctCount: 0, wrongCount: 0 },
    { bankKey: 'assistant', name: '口腔执业助理考试题', subjectLabel: '学科', chapterLabel: '章节', questionCount: 9032, doneCount: 0, correctCount: 0, wrongCount: 0 },
    { bankKey: 'practitioner', name: '口腔执业医师考试题', subjectLabel: '年份', chapterLabel: '单元', questionCount: 6000, doneCount: 0, correctCount: 0, wrongCount: 0 },
    { bankKey: 'attending', name: '口腔医学综合主治考试题', subjectLabel: '学科', chapterLabel: '章节', questionCount: 3000, doneCount: 0, correctCount: 0, wrongCount: 0 }
  ],
  prefs: {
    autoNext: false, shuffleOptions: false, fontSize: 'md', reciteDefault: false, activePlanId: 'plan-1',
    /* 服务端只回这四个旧字段：目标保持率、间隔浮动、回闪乱序与时区在旧偏好块里根本不存在，
       客户端必须把它们读成 0.90 / 开 / 开 / Asia/Shanghai，而不是 undefined。 */
    refreshHour: 2, masterStreakAfterWrong: 4
  },
  plans: [PLAN],
  wrongBookCount: 1, favoriteCount: 2, totalDone: 5, totalCorrect: 4, todayDone: 2, todayCorrect: 2
};

const TREES_BY_BANK = {
  /* 3 层库：大类 → 学科 → 章节。两个学科各两个章节，反选拆分才有兄弟可拆。 */
  final: {
    bank: BOOT.banks[0],
    nodes: [{
      nodeId: 'F1', bankKey: 'final', parentId: '', title: '大一期末', identityId: 'F1',
      level: 1, sortOrder: 1, questionCount: 400, doneCount: 80, correctCount: 60, wrongCount: 20,
      children: [{
        nodeId: 'F11', bankKey: 'final', parentId: 'F1', title: '医学细胞生物学', identityId: 'F11',
        level: 2, sortOrder: 1, questionCount: 200, doneCount: 40, correctCount: 30, wrongCount: 10,
        children: [
          { nodeId: 'F111', bankKey: 'final', parentId: 'F11', title: '第一章 绪论', identityId: 'F111', level: 3, sortOrder: 1, questionCount: 80, doneCount: 0, correctCount: 0, wrongCount: 0 },
          { nodeId: 'F112', bankKey: 'final', parentId: 'F11', title: '第二章 细胞膜', identityId: 'F112', level: 3, sortOrder: 2, questionCount: 120, doneCount: 0, correctCount: 0, wrongCount: 0 }
        ]
      }, {
        nodeId: 'F12', bankKey: 'final', parentId: 'F1', title: '口腔解剖生理学', identityId: 'F12',
        level: 2, sortOrder: 2, questionCount: 200, doneCount: 0, correctCount: 0, wrongCount: 0,
        children: [
          { nodeId: 'F121', bankKey: 'final', parentId: 'F12', title: '第一章 牙体解剖', identityId: 'F121', level: 3, sortOrder: 1, questionCount: 90, doneCount: 0, correctCount: 0, wrongCount: 0 },
          { nodeId: 'F122', bankKey: 'final', parentId: 'F12', title: '第二章 颌面部', identityId: 'F122', level: 3, sortOrder: 2, questionCount: 110, doneCount: 0, correctCount: 0, wrongCount: 0 }
        ]
      }]
    }]
  },
  kaoyan: {
    bank: BOOT.banks[1],
    nodes: [{
      nodeId: '63', bankKey: 'kaoyan', parentId: '', title: '口腔颌面外科学', identityId: '63',
      level: 1, sortOrder: 1, questionCount: 535, doneCount: 0, correctCount: 0, wrongCount: 0,
      children: [{
        nodeId: '63001', bankKey: 'kaoyan', parentId: '63', title: '一、绪论', identityId: '63001',
        level: 2, sortOrder: 1, questionCount: 12, doneCount: 0, correctCount: 0, wrongCount: 0
      }]
    }]
  },
  school: {
    bank: BOOT.banks[2],
    nodes: [{
      nodeId: '11', bankKey: 'school', parentId: '', title: '安徽医科大学', identityId: '11',
      level: 1, sortOrder: 1, questionCount: 120, doneCount: 0, correctCount: 0, wrongCount: 0,
      children: [{
        nodeId: '11025', bankKey: 'school', parentId: '11', title: '2002', identityId: '11025',
        level: 2, sortOrder: 1, questionCount: 30, doneCount: 0, correctCount: 0, wrongCount: 0
      }]
    }]
  },
  assistant: {
    bank: BOOT.banks[3],
    nodes: [{
      nodeId: '302022-4', bankKey: 'assistant', parentId: '', title: '第4站', identityId: '302022-4',
      level: 1, sortOrder: 1, questionCount: 80, doneCount: 0, correctCount: 0, wrongCount: 0,
      children: [{
        nodeId: '302022-4015', bankKey: 'assistant', parentId: '302022-4', title: '病例分析（牙体牙髓）', identityId: '302022-4015',
        level: 2, sortOrder: 1, questionCount: 20, doneCount: 0, correctCount: 0, wrongCount: 0
      }]
    }]
  },
  /* 执医历年真题：年份刷题 → 年份 → 单元。模拟考场按这棵树组整年卷或单单元卷。 */
  practitioner: {
    bank: BOOT.banks[4],
    nodes: [{
      nodeId: 'P1', bankKey: 'practitioner', parentId: '', title: '年份刷题', identityId: 'P1',
      level: 1, sortOrder: 1, questionCount: 1042, doneCount: 0, correctCount: 0, wrongCount: 0,
      children: [{
        nodeId: 'P2025', bankKey: 'practitioner', parentId: 'P1', title: '2025', identityId: 'P2025',
        level: 2, sortOrder: 1, questionCount: 600, doneCount: 0, correctCount: 0, wrongCount: 0,
        children: [
          { nodeId: 'P2025-1', bankKey: 'practitioner', parentId: 'P2025', title: '第一单元', identityId: 'P2025-1', level: 3, sortOrder: 1, questionCount: 150, doneCount: 0, correctCount: 0, wrongCount: 0 },
          { nodeId: 'P2025-2', bankKey: 'practitioner', parentId: 'P2025', title: '第二单元', identityId: 'P2025-2', level: 3, sortOrder: 2, questionCount: 150, doneCount: 0, correctCount: 0, wrongCount: 0 },
          { nodeId: 'P2025-3', bankKey: 'practitioner', parentId: 'P2025', title: '第三单元', identityId: 'P2025-3', level: 3, sortOrder: 3, questionCount: 150, doneCount: 0, correctCount: 0, wrongCount: 0 },
          { nodeId: 'P2025-4', bankKey: 'practitioner', parentId: 'P2025', title: '第四单元', identityId: 'P2025-4', level: 3, sortOrder: 4, questionCount: 150, doneCount: 0, correctCount: 0, wrongCount: 0 }
        ]
      }, {
        nodeId: 'P2024', bankKey: 'practitioner', parentId: 'P1', title: '2024', identityId: 'P2024',
        level: 2, sortOrder: 2, questionCount: 442, doneCount: 0, correctCount: 0, wrongCount: 0,
        children: [
          { nodeId: 'P2024-1', bankKey: 'practitioner', parentId: 'P2024', title: '第一单元', identityId: 'P2024-1', level: 3, sortOrder: 1, questionCount: 110, doneCount: 0, correctCount: 0, wrongCount: 0 },
          { nodeId: 'P2024-2', bankKey: 'practitioner', parentId: 'P2024', title: '第二单元', identityId: 'P2024-2', level: 3, sortOrder: 2, questionCount: 110, doneCount: 0, correctCount: 0, wrongCount: 0 },
          { nodeId: 'P2024-3', bankKey: 'practitioner', parentId: 'P2024', title: '第三单元', identityId: 'P2024-3', level: 3, sortOrder: 3, questionCount: 110, doneCount: 0, correctCount: 0, wrongCount: 0 },
          { nodeId: 'P2024-4', bankKey: 'practitioner', parentId: 'P2024', title: '第四单元', identityId: 'P2024-4', level: 3, sortOrder: 4, questionCount: 112, doneCount: 0, correctCount: 0, wrongCount: 0 }
        ]
      }]
    }]
  },
  attending: {
    bank: BOOT.banks[5],
    nodes: [{
      nodeId: 'A1', bankKey: 'attending', parentId: '', title: '基础知识', identityId: 'A1',
      level: 1, sortOrder: 1, questionCount: 500, doneCount: 0, correctCount: 0, wrongCount: 0,
      children: [{
        nodeId: 'A11', bankKey: 'attending', parentId: 'A1', title: '口腔组织病理学', identityId: 'A11',
        level: 2, sortOrder: 1, questionCount: 200, doneCount: 0, correctCount: 0, wrongCount: 0
      }]
    }]
  }
};

const ANALYTICS = {
  plan: PLAN,
  summary: { totalDone: 160, overallAccuracy: 0.82, streakDays: 7, avgDaily: 22.5, estimatedFinishDays: 27, wrongBookInScope: 14 },
  mastery: { unlearned: 480, learning: 60, reviewing: 80, mastered: 96, total: 716 },
  trend14d: [
    { dayYmd: '2026-11-28', label: '11/28', newDone: 8, reviewDone: 4, correctDone: 10, wrongDone: 2, accuracy: 0.833 },
    { dayYmd: '2026-11-29', label: '11/29', newDone: 10, reviewDone: 5, correctDone: 12, wrongDone: 3, accuracy: 0.8 },
    { dayYmd: '2026-11-30', label: '11/30', newDone: 0, reviewDone: 0, correctDone: 0, wrongDone: 0, accuracy: 0 },
    { dayYmd: '2026-12-01', label: '12/01', newDone: 12, reviewDone: 6, correctDone: 15, wrongDone: 3, accuracy: 0.833 },
    { dayYmd: '2026-12-02', label: '12/02', newDone: 10, reviewDone: 8, correctDone: 14, wrongDone: 4, accuracy: 0.778 },
    { dayYmd: '2026-12-03', label: '12/03', newDone: 14, reviewDone: 6, correctDone: 17, wrongDone: 3, accuracy: 0.85 },
    { dayYmd: '2026-12-04', label: '12/04', newDone: 12, reviewDone: 10, correctDone: 18, wrongDone: 4, accuracy: 0.818 },
    { dayYmd: '2026-12-05', label: '12/05', newDone: 16, reviewDone: 8, correctDone: 20, wrongDone: 4, accuracy: 0.833 },
    { dayYmd: '2026-12-06', label: '12/06', newDone: 10, reviewDone: 8, correctDone: 15, wrongDone: 3, accuracy: 0.833 },
    { dayYmd: '2026-12-07', label: '12/07', newDone: 18, reviewDone: 10, correctDone: 24, wrongDone: 4, accuracy: 0.857 },
    { dayYmd: '2026-12-08', label: '12/08', newDone: 12, reviewDone: 8, correctDone: 16, wrongDone: 4, accuracy: 0.8 },
    { dayYmd: '2026-12-09', label: '12/09', newDone: 15, reviewDone: 10, correctDone: 20, wrongDone: 5, accuracy: 0.8 },
    { dayYmd: '2026-12-10', label: '12/10', newDone: 20, reviewDone: 12, correctDone: 28, wrongDone: 4, accuracy: 0.875 },
    { dayYmd: '2026-12-11', label: '12/11', newDone: 10, reviewDone: 8, correctDone: 15, wrongDone: 3, accuracy: 0.833 }
  ],
  forecast7d: [
    { dayOffset: 0, label: '今日', dueCount: 5 },
    { dayOffset: 1, label: '明天', dueCount: 2 },
    { dayOffset: 2, label: '后天', dueCount: 8 },
    { dayOffset: 3, label: '第4天', dueCount: 18 },
    { dayOffset: 4, label: '第5天', dueCount: 12 },
    { dayOffset: 5, label: '第6天', dueCount: 6 },
    { dayOffset: 6, label: '第7天', dueCount: 4 }
  ],
  weakNodes: [
    { nodeId: '63001', title: '一、绪论', bankKey: 'kaoyan', totalCount: 12, doneCount: 10, correctCount: 5, wrongCount: 5, accuracy: 0.5 },
    { nodeId: '11025', title: '2002', bankKey: 'school', totalCount: 30, doneCount: 10, correctCount: 7, wrongCount: 3, accuracy: 0.7 }
  ],
  behavior: { dontKnowCount: 4, partialCount: 3, guessedCount: 2, directMasterCount: 9 },
  cachedAdvice: '',
  adviceDayYmd: '',
  aiEnabled: true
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
  if (path.indexOf('/api/blog/quiz/tree') === 0) {
    const bk = qsParam(path, 'bank') || 'kaoyan';
    return Promise.resolve(json(TREES_BY_BANK[bk] || TREES_BY_BANK.kaoyan));
  }
  if (path.indexOf('/api/blog/quiz/random') === 0) {
    return Promise.resolve(json({ totalInScope: 35784, count: 2, questions: [Q1, Q2] }));
  }
  if (path.indexOf('/api/blog/quiz/plans/estimate') === 0) { return Promise.resolve(json({ count: 716 })); }
  if (path.indexOf('/api/blog/quiz/plans/') === 0 && path.indexOf('/analytics') > 0) {
    return Promise.resolve(json(ANALYTICS));
  }
  if (path.indexOf('/api/blog/quiz/plans/') === 0 && path.indexOf('/ai-advice') > 0) {
    return Promise.resolve(json({
      advice: '建议优先巩固**一、绪论**中的易错概念。\n- 每天保持 20 题节奏\n- 复习到期题优先清空',
      dayYmd: '2026-12-11',
      cached: !(body && body.refresh),
      model: 'deepseek-chat',
      elapsedMs: 1180
    }));
  }
  if (path.indexOf('/api/blog/quiz/plans/') === 0 && path.indexOf('/defer') > 0) {
    return Promise.resolve(json({ planId: 'plan-1', deferredCount: 32, nextRefresh: 0, plan: PLAN }));
  }
  if (path.indexOf('/api/blog/quiz/plans/') === 0 && path.indexOf('/forecast') > 0) {
    return Promise.resolve(json({
      planId: 'plan-1', days: 7, overdueCount: 0,
      items: [
        { dayYmd: '2026-12-13', dueCount: 5 }, { dayYmd: '2026-12-14', dueCount: 2 },
        { dayYmd: '2026-12-15', dueCount: 8 }, { dayYmd: '2026-12-16', dueCount: 18 },
        { dayYmd: '2026-12-17', dueCount: 12 }, { dayYmd: '2026-12-18', dueCount: 6 },
        { dayYmd: '2026-12-19', dueCount: 4 }
      ]
    }));
  }
  if (path.indexOf('/api/blog/quiz/plans/') === 0 && path.indexOf('/queue') > 0) {
    /* 两个按钮各自只发自己那一堆：?kind=new 只给新题，?kind=review 只给到期复习。 */
    const kind = qsParam(path, 'kind');
    const items = kind === 'review' ? [Q3, Q5, Q6, Q7, Q1] : [Q1];
    return Promise.resolve(json({
      plan: PLAN, reviewCount: kind === 'review' ? 5 : 0, newCount: kind === 'new' ? 1 : 0, questions: items
    }));
  }
  if (path.indexOf('/api/blog/quiz/plans/') === 0 && method === 'DELETE') {
    return Promise.resolve(json({ ok: true }));
  }
  if (path.indexOf('/api/blog/quiz/plans') === 0 && method === 'POST') { return Promise.resolve(json(PLAN)); }
  if (path.indexOf('/api/blog/quiz/plans') === 0) { return Promise.resolve(json({ items: [PLAN] })); }
  if (path.indexOf('/api/blog/quiz/questions/ai-explain') === 0) {
    const qid = method === 'GET' ? qsParam(path, 'qid') : (body && body.qid);
    if (method === 'POST' && path.indexOf('stream=1') >= 0) {
      const frames = [
        'data: ' + JSON.stringify({ type: 'stage', stage: '提取题面与答案归因…' }) + '\n\n',
        'data: ' + JSON.stringify({ type: 'thinking', text: '先对比牙冠表层与深层组织结构。', thoughtChars: 16 }) + '\n\n',
        'data: ' + JSON.stringify({ type: 'delta', text: '### 解题思路\n> 牙釉质覆盖牙冠表面，是全身最硬的组织。\n\n' }) + '\n\n',
        'data: ' + JSON.stringify({ type: 'stage', stage: '正在执行答案一致性自验证…' }) + '\n\n',
        'data: ' + JSON.stringify({ type: 'delta', text: '**A 正确**，其余选项与题干无关。\n- 先看题干限定词\n- 再排除无关选项' }) + '\n\n',
        'data: ' + JSON.stringify({
          type: 'done',
          qid: qid,
          cached: false,
          verified: true,
          model: 'deepseek-chat',
          content: '### 解题思路\n> 牙釉质覆盖牙冠表面，是全身最硬的组织。\n**A 正确**，其余选项与题干无关。\n- 先看题干限定词\n- 再排除无关选项'
        }) + '\n\n'
      ];
      let fi = 0;
      const enc = new TextEncoder();
      return Promise.resolve({
        ok: true,
        status: 200,
        headers: { get: function (k) { return String(k).toLowerCase() === 'content-type' ? 'text/event-stream; charset=utf-8' : ''; } },
        body: {
          getReader: function () {
            return {
              read: function () {
                if (fi < frames.length) {
                  const chunk = enc.encode(frames[fi++]);
                  return Promise.resolve({ done: false, value: chunk });
                }
                return Promise.resolve({ done: true, value: undefined });
              }
            };
          }
        },
        text: function () { return Promise.resolve(frames.join('')); }
      });
    }
    return Promise.resolve(json({
      qid: qid,
      cached: method === 'GET',
      verified: true,
      model: 'deepseek-chat',
      content: '### 解题思路\n> 牙釉质覆盖牙冠表面，是全身最硬的组织。\n**A 正确**，其余选项与题干无关。\n- 先看题干限定词\n- 再排除无关选项'
    }));
  }
  if (path.indexOf('/api/blog/quiz/questions') === 0) {
    const mode = qsParam(path, 'mode');
    const status = qsParam(path, 'status');
    const qmodes = qsParam(path, 'q_modes');
    let items = [Q1, Q2, Q3, Q4];
    /* 章节 final/F111 专门给三条 A3/A4 形状：带病例、丢病例、A2 单题。 */
    if (qsParam(path, 'scope_key') === 'chapter:final:F111') { items = [Q5, Q6, Q7]; }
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
    const rating = body && Number(body.rating);
    if (rating === 5) {
      return Promise.resolve(json({ qid: body && body.qid, state: 4, stability: 999, difficulty: 1, reps: 5, lapses: 0, dueAt: 0, lastReviewAt: 1, nextLabel: '已掌握，不再推送' }));
    }
    if (rating === 2) {
      return Promise.resolve(json({ qid: body && body.qid, state: 2, stability: 0.5, difficulty: 6.5, reps: 1, lapses: 0, dueAt: 9999999999, lastReviewAt: 1, nextLabel: '明天复习' }));
    }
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
  if (path.indexOf('/api/blog/quiz/leaderboard') === 0) {
    const sort = qsParam(path, 'sort');
    const items = [
      { displayName: '读者甲', nickname: '', maskedKey: 'k111', rank: 1, doneCount: 980, accuracy: 0.91, qualified: true, hasActivePlan: true, todayPlanCompleted: true, todayPlanDone: 20, todayPlanTarget: 20 },
      { displayName: '读者乙', nickname: '', maskedKey: 'k222', rank: 2, doneCount: 760, accuracy: 0.88, qualified: true, hasActivePlan: false, todayPlanCompleted: false, todayPlanDone: 0, todayPlanTarget: 0 },
      { displayName: '牙牙', nickname: '牙牙', maskedKey: 'abcd1234', rank: 3, doneCount: 320, accuracy: 0.82, qualified: true, isMe: true, hasActivePlan: true, todayPlanCompleted: false, todayPlanDone: 5, todayPlanTarget: 20 },
      { displayName: '读者丙', nickname: '', maskedKey: 'k333', rank: 4, doneCount: 120, accuracy: 0.79, qualified: true, hasActivePlan: false }
    ];
    if (sort === 'accuracy') {
      items.push({ displayName: '读者丁', nickname: '', maskedKey: 'k444', rank: 0, doneCount: 12, accuracy: 1, qualified: false, hasActivePlan: false });
    }
    return Promise.resolve(json({
      range: qsParam(path, 'range'), sort: sort,
      me: { displayName: '牙牙', nickname: '牙牙', maskedKey: 'abcd1234', rank: 3, doneCount: 320, accuracy: 0.82, isMe: true, hasActivePlan: true, todayPlanCompleted: false, todayPlanDone: 5, todayPlanTarget: 20 },
      items: items
    }));
  }
  if (path.indexOf('/api/blog/quiz/export') === 0) { return Promise.resolve(json({})); }
  if (path.indexOf('/api/blog/search') === 0) { return Promise.resolve(json({ query: 'x', total: 1, items: SEARCH_ITEMS })); }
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
globalThis.window = win;
win.AbortController = globalThis.AbortController;
globalThis.history = history;
globalThis.requestAnimationFrame = win.requestAnimationFrame;
if (typeof TextDecoder !== 'undefined') { globalThis.TextDecoder = TextDecoder; }

/* ── helpers ──────────────────────────────────────────────────────────── */

function flush(n) {
  let p = Promise.resolve();
  for (let i = 0; i < (n || 8); i++) {
    p = p.then(function () { return new Promise(function (r) { setTimeout(r, 0); }); });
  }
  return p;
}
function wait(ms) { return new Promise(function (r) { setTimeout(r, ms); }); }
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
function one(sel) { return all(sel)[0] || null; }
function attr(sel, name) {
  const n = one(sel);
  return n ? n.getAttribute(name) : null;
}
function rowButtons() {
  const out = [];
  all('.qz-res-a').forEach(function (row) {
    const b = row.querySelectorAll('.qz-btn');
    if (b.length) { out.push(b[0]); }
  });
  return out;
}
function iconBtn(label) {
  return all('.qz-icon').filter(function (n) { return n.getAttribute('aria-label') === label; })[0] || null;
}
function menuClick(needle) {
  const items = byText('.qz-menu-b', needle);
  assert(items.length > 0, 'menu has ' + needle);
  if (!items.length) { return; }
  items[items.length - 1].click();
}

/* ── the drive ────────────────────────────────────────────────────────── */

(async function main() {
  const scriptPath = process.argv[2];
  const src = fs.readFileSync(scriptPath, 'utf8');
  vm.runInThisContext(src, { filename: 'quiz-v2.js' });
  await flush(12);

  /* ── 1. plan portal home + mechanical gear icon + 详情 + 6-item bottom nav ── */
  assert(text().indexOf('每日随机') < 0, 'the removed random-20 eyebrow is gone');
  assert(text().indexOf('随机 20 题') < 0, 'the removed random-20 title is gone');
  assert(text().indexOf('全库每日 20 题直接开刷') < 0, 'the removed quickStart CTA is gone');
  assert(text().indexOf('真实题库 · 跨库计划') >= 0, 'the portal renders the active plan name');
  assert(text().indexOf('今日学习') >= 0, 'the portal renders the 今日学习 eyebrow');
  assert(one('.qz-planpick') !== null, 'the portal renders the plan switcher');
  assert(one('.qz-detail-btn') !== null && one('.qz-detail-btn').textContent === '详情',
    'the portal top bar renders 详情 button');
  assert(one('#qz-mig') === null, 'no migration banner is created when there is no old wrong book');
  assert(iconBtn('专项搜题') === null, 'the portal top row omits the duplicate search icon');
  (function () {
    var gear = iconBtn('设置');
    assert(gear !== null, 'the portal top row keeps the settings icon');
    assert(gear.innerHTML.indexOf('M12.22 2h-.44') >= 0 && gear.innerHTML.indexOf('r="3"') >= 0,
      'the gear icon is a 6-tooth mechanical gear SVG');
    assert(gear.innerHTML.indexOf('M12 2.6v3.1') < 0, 'the old sun-ray lines are gone from the gear icon');
  })();
  eq(count('.qz-tab'), 6, 'the portal bottom nav has 6 text items');
  assert(all('.qz-tab')[0].textContent.indexOf('章节刷题') >= 0, '章节刷题 is the first bottom nav item');
  assert(byText('.qz-tab', '计划刷题').length === 0, '计划刷题 is no longer a secondary tab');
  (function () {
    var newBtn = one('.qz-cta-b.is-new');
    var revBtn = one('.qz-cta-b.is-review');
    assert(newBtn && newBtn.textContent.indexOf('开始新学') >= 0, 'the plan portal renders 开始新学');
    assert(newBtn && newBtn.textContent.indexOf('20') >= 0, '开始新学 prints todayRemNew');
    assert(revBtn && revBtn.textContent.indexOf('到期复习') >= 0, 'the plan portal renders 到期复习');
    assert(revBtn && revBtn.textContent.indexOf('5') >= 0, '到期复习 prints todayRemReview');
    assert(count('.qz-figure') === 3, 'the plan portal prints exactly three figures');
    assert(one('.qz-figure-n').textContent === '0', 'the first figure is today done');
  })();

  /* ── 2.5 溢出顺延：今日到期多于每日配额时把积压说出来，并给一个出口 ── */
  (function () {
    var bar = one('.qz-defer-bar');
    assert(bar !== null, 'the portal renders the overflow defer bar');
    assert(bar.textContent.indexOf('今日到期 37 张，超出每日配额 32 张') >= 0,
      'the defer bar states the real backlog instead of hiding it');
    var btn = one('#qz-defer-btn');
    assert(btn !== null && btn.textContent === '延后到明日', 'the defer bar carries a 延后到明日 key');
  })();
  var bootBeforeDefer = REQUESTS.filter(function (r) { return r.path.indexOf('/quiz/bootstrap') >= 0; }).length;
  one('#qz-defer-btn').click(); await flush(12);
  (function () {
    var req = lastReq('/plans/plan-1/defer');
    assert(req && req.method === 'POST', '延后到明日 POSTs /plans/:id/defer');
    assert(req && req.body && typeof req.body === 'object', 'the defer request carries an empty JSON body');
    var bootAfterDefer = REQUESTS.filter(function (r) { return r.path.indexOf('/quiz/bootstrap') >= 0; }).length;
    assert(bootAfterDefer > bootBeforeDefer, 'deferring refreshes the bootstrap counters');
    assert(text().indexOf('已把 32 张顺延到明日') >= 0, 'the reader is told how many cards moved to tomorrow');
  })();

  /* ── 3. settings: font scale + refreshHour + clean-run graduation + memory knobs ── */
  iconBtn('设置').click(); await flush(6);
  assert(text().indexOf('自动跳题') >= 0, 'the settings dialog opened');
  assert(text().indexOf('每日刷新时间') >= 0 && text().indexOf('干净连对毕业次数') >= 0,
    'settings renders refreshHour and the clean-run graduation field');
  assert(text().indexOf('错后连对自动掌握') < 0, 'the old 错后连对自动掌握 label is gone');
  assert(text().indexOf('作答时间由服务器记录，修改手机时间无效') >= 0,
    'settings tells the reader that the elapsed time is recorded server-side');
  clickText('.qz-pill', '大'); await flush(2);
  eq(doc.documentElement.style.getPropertyValue('--qz-scale'), '1.15', 'font lg sets --qz-scale 1.15');
  clickText('.qz-pill', '小'); await flush(2);
  eq(doc.documentElement.style.getPropertyValue('--qz-scale'), '0.9', 'font sm sets --qz-scale 0.9');
  clickText('.qz-pill', '中'); await flush(2);
  eq(doc.documentElement.style.getPropertyValue('--qz-scale'), '1', 'font md sets --qz-scale 1');
  eq(doc.documentElement.dataset.qzFont, 'md', 'the chosen size lands on the html dataset');
  (function () {
    var rh = one('#qz-refresh-hour');
    var ms = one('#qz-master-streak');
    assert(rh !== null && ms !== null, 'refreshHour and clean-run graduation selects exist');
    eq(rh.value, '2', 'refreshHour defaults to 2');
    eq(ms.value, '4', 'the clean-run graduation default is 4');
    eq(one('#qz-master-streak').children.map(function (o) { return o.value; }).join('|'),
      '2|3|4|5|7|10', 'the graduation select offers 2/3/4/5/7/10');
    rh.value = '4';
    rh.dispatch('change', { target: rh });
  })();
  await flush(8);
  (function () {
    var prefReq = lastReq('/quiz/prefs');
    assert(prefReq && prefReq.body && prefReq.body.refreshHour === 4 && prefReq.body.masterStreakAfterWrong === 4,
      'changing refreshHour saves both refreshHour and the graduation threshold to prefs');
    assert(lastReq('/quiz/bootstrap') !== null, 'saving refreshHour on plan view refreshes bootstrap');
  })();
  (function () {
    var ms = one('#qz-master-streak');
    ms.value = '7';
    ms.dispatch('change', { target: ms });
  })();
  await flush(8);
  eq(lastReq('/quiz/prefs').body.masterStreakAfterWrong, 7, 'changing the graduation threshold persists 7');
  /* 记忆相关的四个旋钮：目标保持率、间隔浮动、回闪乱序、学习日时区。 */
  (function () {
    var rt = one('#qz-r-target');
    var fz = one('#qz-fuzz-enabled');
    var sf = one('#qz-shuffle-flashback');
    var tz = one('#qz-timezone');
    assert(rt !== null && fz !== null && sf !== null && tz !== null,
      'settings renders the retention target, fuzz, flashback shuffle and timezone controls');
    eq(rt.value, '0.90', 'the retention target defaults to 0.90');
    eq(one('#qz-r-target').children.map(function (o) { return o.value; }).join('|'), '0.80|0.85|0.90|0.95',
      'the retention target offers 0.80/0.85/0.90/0.95');
    eq(fz.checked, true, 'interval fuzz is on by default');
    eq(sf.checked, true, 'flashback shuffle is on by default');
    eq(tz.value, 'Asia/Shanghai', 'the study-day timezone defaults to Asia/Shanghai');
    eq(one('#qz-timezone').children.length, 6, 'the timezone select offers six zones');
    rt.value = '0.95';
    rt.dispatch('change', { target: rt });
  })();
  await flush(8);
  (function () {
    var b = lastReq('/quiz/prefs').body;
    assert(b.rTarget === 0.95 && b.fuzzEnabled === true && b.shuffleFlashback === true &&
      b.timezone === 'Asia/Shanghai',
      'the memory knobs travel with the prefs blob');
  })();
  (function () {
    var fz = one('#qz-fuzz-enabled');
    fz.checked = false;
    fz.dispatch('change', { target: fz });
  })();
  await flush(8);
  eq(lastReq('/quiz/prefs').body.fuzzEnabled, false, 'turning interval fuzz off persists false');
  clickText('.qz-btn', '完成'); await flush(2);

  /* ── 3.5 章节刷题：6 库顺序 + 3 层目录树 + 整科开刷 ── */
  clickText('.qz-tab', '章节刷题'); await flush(10);
  eq(count('.qz-bank'), 6, '章节刷题 renders all 6 bank cards');
  (function () {
    var names = all('.qz-bank-t').map(function (n) { return n.textContent; });
    eq(names.join('|'),
      '口腔专业期末考试题|考研考点分类题|历年考研院校真题|口腔执业助理考试题|口腔执业医师考试题|口腔医学综合主治考试题',
      'the 6 banks follow the product order');
  })();
  clickText('.qz-bank', '口腔专业期末考试题'); await flush(10);
  assert(one('.qz-bank.is-on').textContent.indexOf('口腔专业期末考试题') >= 0,
    'clicking a bank card selects it');
  (function () {
    var card = byText('.qz-bank', '口腔专业期末考试题')[0];
    assert(card && card.textContent.indexOf('正确率 75%') >= 0,
      'the chapter bank card labels its accuracy explicitly');
    var h = byText('.qz-acc-h', '大一期末')[0];
    assert(h && h.textContent.indexOf('正确率 75%') >= 0,
      'the accordion header labels its accuracy explicitly');
  })();
  (function () {
    var h = byText('.qz-acc-h', '大一期末')[0];
    assert(h !== null, 'the 3-level L1 root renders as an accordion header');
    eq(h.getAttribute('aria-expanded'), 'false', 'the 3-level L1 starts collapsed');
    var body = h.parentNode.querySelector('.qz-acc-b');
    assert(body && body.hidden === true, 'the L1 subtree stays hidden until expanded');
  })();
  byText('.qz-acc-h', '大一期末')[0].click(); await flush(4);
  eq(byText('.qz-acc-h', '大一期末')[0].getAttribute('aria-expanded'), 'true',
    'clicking the L1 header expands it');
  eq(byText('.qz-node-act', '整科开刷').length, 2, 'both L2 subjects carry a 整科开刷 key');
  (function () {
    var sub = byText('.qz-node.is-group', '医学细胞生物学')[0];
    assert(sub !== null, 'the L2 subject renders as its own group row');
    assert(sub.textContent.indexOf('正确率 75%') >= 0,
      'the L2 row labels its accuracy explicitly');
    eq(sub.querySelector('.qz-node-h').getAttribute('aria-expanded'), 'false',
      'the L2 subject starts collapsed');
  })();
  byText('.qz-node.is-group', '医学细胞生物学')[0].querySelector('.qz-node-h').click(); await flush(4);
  eq(byText('.qz-node.is-group', '医学细胞生物学')[0].querySelector('.qz-node-h').getAttribute('aria-expanded'), 'true',
    'clicking the L2 row expands its chapters');
  eq(byText('.qz-node', '第一章 绪论').length, 1, 'the L3 chapter renders as a leaf row');
  clickText('.qz-node', '第一章 绪论'); await flush(12);
  (function () {
    var req = lastReq('/quiz/questions');
    assert(req !== null, 'opening an L3 leaf requested questions');
    eq(qsParam(req.path, 'chapter_id'), 'F111', 'an L3 leaf opens by chapter_id');
    eq(qsParam(req.path, 'subject_id'), 'F11', 'an L3 leaf carries its parent subject_id');
  })();
  /* A3/A4 有共用病例时直接渲染 .qz-case；过时的「无病例」提示已彻底移除。 */
  assert(byText('.qz-case', '患者男，35 岁').length === 1,
    'an A3/A4 question with a shared case renders .qz-case');
  assert(byText('.qz-case-hint', '未含共用病例前缀').length === 0,
    'no stale case hint sits beside a shared case');
  assert(text().indexOf('患者男，35 岁') >= 0, 'the shared case is rendered above the stem');
  clickText('.qz-btn', '下一题'); await flush(8);
  assert(byText('.qz-case-hint', '未含共用病例前缀').length === 0,
    'an A3/A4 question whose export lost the shared case no longer shows the stale hint');
  assert(byText('.qz-case', '共用病例').length === 0,
    'no shared-case block is rendered when the question has no group');
  clickText('.qz-btn', '下一题'); await flush(8);
  assert(byText('.qz-case-hint', '未含共用病例前缀').length === 0,
    'an A2 question never shows the A3/A4 hint');

  /* 已生成过的解析：按钮直接是「查看」，走 GET，且不弹首次打赏提示。 */
  assert(byText('.qz-btn', '查看 AI 解析（已有）').length === 1,
    'a question with hasAiExplain renders 查看 AI 解析（已有）');
  assert(one('.qz-btn.is-cached') !== null, 'the cached key carries is-cached');
  clickText('.qz-btn', '查看 AI 解析（已有）'); await flush(12);
  assert(one('.qz-tip-body') === null, 'opening a cached explanation never shows the tip dialog');
  (function () {
    var req = lastReq('/questions/ai-explain');
    assert(req && req.method === 'GET' && req.path.indexOf('qid=q7') >= 0,
      '查看 AI 解析（已有） reads GET /questions/ai-explain?qid=');
  })();
  assert(text().indexOf('已通过答案一致性自验证') >= 0,
    'the cached explanation renders the verified badge');
  assert(text().indexOf('全站共享缓存') >= 0, 'the cached explanation is marked as shared cache');
  assert(one('.qz-ask-a') !== null && one('.qz-ask-a').textContent.indexOf('牙釉质') >= 0,
    'the cached explanation body renders');
  assert(one('.qz-ask-a').innerHTML.indexOf('qz-ask-h3') >= 0 &&
    one('.qz-ask-a').innerHTML.indexOf('qz-ask-quote') >= 0,
    'the explanation renders ### headings and > quotes safely');
  assert(one('#qz-ask-in') === null, 'the drawer has no follow-up input');
  iconBtn('关闭').click(); await flush(4);
  iconBtn('退出刷题').click(); await flush(10);
  clickText('.qz-node-act', '整科开刷'); await flush(12);
  (function () {
    var req = lastReq('/quiz/questions');
    eq(qsParam(req.path, 'subject_id'), 'F11', '整科开刷 sends the subject id');
    eq(qsParam(req.path, 'chapter_id'), '', '整科开刷 never sends a chapter id');
  })();
  iconBtn('退出刷题').click(); await flush(10);
  clickText('.qz-back', '返回今日计划'); await flush(8);

  /* ── 3.7 排行榜：我的排名 + 今日计划完成度 + 两个维度 × 两个范围 + 昵称 ── */
  clickText('.qz-tab', '排行榜'); await flush(12);
  assert(text().indexOf('我的排名') >= 0, 'the leaderboard renders the 我的排名 card');
  (function () {
    var req = lastReq('/leaderboard');
    assert(req && req.method === 'GET', 'opening 排行榜 requested GET /leaderboard');
    eq(qsParam(req.path, 'range'), 'all', 'the leaderboard defaults to range=all');
    eq(qsParam(req.path, 'sort'), 'done', 'the leaderboard defaults to sort=done');
  })();
  assert(one('.qz-rank-me') !== null, 'the 我的排名 card exists');
  assert(one('.qz-rank-me').textContent.indexOf('第 3 名') >= 0, 'the card prints the current rank');
  assert(one('.qz-rank-me').textContent.indexOf('正确率 82%') >= 0, 'the card prints the accuracy');
  assert(one('.qz-rank-me').textContent.indexOf('今日 5/20') >= 0, 'the card prints today plan progress');
  assert(one('.qz-rank-me').textContent.indexOf('abcd1234') >= 0,
    'the card prints the masked key under the nickname');
  eq(count('.qz-rank-row'), 4, 'the list renders every qualified entry');
  assert(text().indexOf('今日已完成 (20/20)') >= 0, 'leaderboard renders completed today plan badge');
  assert(text().indexOf('未设计划') >= 0, 'leaderboard renders 未设计划 for users without active plan');
  assert(one('.qz-rank-row.is-me') !== null, 'the current reader row carries is-me');
  assert(byText('.qz-badge', '我').length === 1, 'the current reader is marked 我');
  assert(one('.qz-rank-num.is-top') !== null, 'the top three ranks are highlighted');
  assert(byText('.qz-rank-div', '未满 20 题').length === 0,
    'sort=done never shows the accuracy divider');
  clickText('.qz-pill', '正确率'); await flush(12);
  eq(qsParam(lastReq('/leaderboard').path, 'sort'), 'accuracy',
    'the accuracy pill reloads with sort=accuracy');
  assert(byText('.qz-rank-div', '未满 20 题').length === 1,
    'accuracy mode separates the unqualified entries');
  eq(count('.qz-rank-row'), 5, 'accuracy mode still lists the unqualified reader');
  clickText('.qz-pill', '近 7 天'); await flush(12);
  eq(qsParam(lastReq('/leaderboard').path, 'range'), '7d',
    'the range pill reloads with range=7d');
  assert(qsParam(lastReq('/leaderboard').path, 'sort') === 'accuracy',
    'switching the range keeps the chosen sort');

  /* 昵称：设置里可编辑，保存到 prefs，关闭后回到排行榜。 */
  clickText('.qz-btn', '改昵称'); await flush(6);
  assert(text().indexOf('排行榜昵称') >= 0, 'the settings dialog carries the nickname field');
  (function () {
    var inp = all('.qz-input').filter(function (n) {
      return n.placeholder === '留空则显示脱敏口令';
    })[0];
    assert(inp !== null, 'the nickname input has the masked-key placeholder');
    inp.value = ' 牙牙 ';
    inp.dispatch('change', { target: inp });
  })();
  await flush(6);
  (function () {
    var req = lastReq('/quiz/prefs');
    assert(req && req.body && req.body.nickname === '牙牙',
      'the nickname is trimmed and saved to prefs');
  })();
  clickText('.qz-btn', '完成'); await flush(12);
  assert(one('.qz-rank-me') !== null, 'closing 改昵称 lands back on the leaderboard');
  clickText('.qz-back', '返回今日计划'); await flush(8);

  /* ── 5. the plan editor: collapsible tree, scope splitting, skipTomorrowOnFirstRight, delete reset_srs ── */
  one('.qz-planpick').click(); await flush(6);
  assert(text().indexOf('学习计划') >= 0, 'the plan picker opened');
  clickText('.qz-btn', '编辑当前计划'); await flush(10);
  (function () {
    /* PLAN has subjects: ['63'] in kaoyan, so kaoyan (index 1 of the 6 banks) auto-expands
       while the other five stay collapsed. */
    var bankCarets = all('.qz-tree-row.is-bank').map(function (r) { return r.querySelector('.qz-caret'); });
    eq(bankCarets[0].getAttribute('aria-expanded'), 'false', 'the first bank has no selection and stays collapsed');
    eq(bankCarets[1].getAttribute('aria-expanded'), 'true', 'editing plan auto-expands the bank with the selected subject');
    eq(bankCarets[2].getAttribute('aria-expanded'), 'false', 'unrelated bank 3 stays collapsed');
    var skipCb = one('#qz-skip-tomorrow');
    assert(skipCb && skipCb.checked === true, 'edit plan echoes skipTomorrowOnFirstRight true');
  })();
  clickText('.qz-btn', '取消'); await flush(4);

  one('.qz-planpick').click(); await flush(6);
  clickText('.qz-btn', '新建计划'); await flush(10);
  assert(text().indexOf('计划名称') >= 0, 'the plan editor opened');
  assert(text().indexOf('当前范围共') >= 0, 'the plan editor estimated the scope');
  assert(text().indexOf('一次做对跳过明日复习') >= 0, 'the plan editor renders skipTomorrowOnFirstRight toggle');
  assert(one('#qz-skip-tomorrow') && one('#qz-skip-tomorrow').checked === true,
    'new plan defaults skipTomorrowOnFirstRight to true');
  /* 范围树拆分测试：勾 L1 再反选一个 L3 叶子；整库反选单章；整学科反选单章 */
  eq(count('.qz-tree-group'), 6, 'the scope tree renders all 6 banks');
  assert(all('.qz-tree-row.is-bank').every(function (r) {
    return r.querySelector('.qz-caret').getAttribute('aria-expanded') === 'false';
  }), 'every bank starts collapsed in new plan');
  all('.qz-tree-row.is-bank')[0].querySelector('.qz-caret').click(); await flush(2);
  (function () {
    var cb = all('.qz-tree-group')[0].querySelector('.qz-tree-row.is-l2').querySelector('input');
    cb.checked = true;
    cb.dispatch('change', { target: cb });
  })();
  await flush(8);
  (function () {
    var est = lastReq('/plans/estimate');
    eq(est.body.scope.banks.length, 0, 'a partial selection keeps scope.banks empty');
    eq(est.body.scope.subjects.join(','), 'F1', 'the L1 node id lands in scope.subjects');
    eq(all('.qz-tree-row.is-bank')[0].querySelector('input').indeterminate, true,
      'the bank shows a half tick while a descendant is checked');
  })();
  all('.qz-tree-group')[0].querySelector('.qz-tree-row.is-l2').querySelector('.qz-caret').click(); await flush(2);
  (function () {
    var leaf = all('.qz-tree-row.is-l4').filter(function (r) {
      return r.textContent.indexOf('第二章 细胞膜') >= 0;
    })[0];
    var cb = leaf.querySelector('input');
    cb.checked = false;
    cb.dispatch('change', { target: cb });
  })();
  await flush(8);
  (function () {
    var est = lastReq('/plans/estimate');
    eq(est.body.scope.subjects.join(','), 'F12', 'the split keeps the other subject whole');
    eq(est.body.scope.chapters.join(','), 'F111', 'the split keeps the remaining chapter of the same subject');
  })();
  /* 清除刚才的 F12/F111 并改勾 kaoyan subject 63 创建计划 */
  (function () {
    var l1cb = all('.qz-tree-group')[0].querySelector('.qz-tree-row.is-l2').querySelector('input');
    l1cb.checked = true;
    l1cb.dispatch('change', { target: l1cb });
  })();
  await flush(6);
  (function () {
    var l1cb = all('.qz-tree-group')[0].querySelector('.qz-tree-row.is-l2').querySelector('input');
    l1cb.checked = false;
    l1cb.dispatch('change', { target: l1cb });
  })();
  await flush(6);
  var subjectRow = all('.qz-tree-group')[1].querySelector('.qz-tree-row.is-l2');
  var subjectCb = subjectRow.querySelector('input');
  subjectCb.checked = true;
  subjectCb.dispatch('change', { target: subjectCb }); await flush(6);
  var estReq = lastReq('/plans/estimate');
  assert(estReq && estReq.body && estReq.body.scope, 'the plan editor re-estimated after a tick');
  assert(estReq.body.scope.banks.length === 0, 'a partial subject selection keeps scope.banks empty');
  assert(estReq.body.scope.subjects.length === 1 && estReq.body.scope.subjects[0] === '63',
    'the subject node id is what the estimate receives');
  assert(estReq.body.scope.chapters.length === 0, 'a whole subject clears its explicit chapters');
  all('.qz-input')[0].value = '测试新计划';
  clickText('.qz-btn', '创建计划'); await flush(10);
  (function () {
    var saveReq = lastReq('/api/blog/quiz/plans');
    assert(saveReq && saveReq.method === 'POST' && saveReq.body && saveReq.body.skipTomorrowOnFirstRight === true,
      'creating plan submits skipTomorrowOnFirstRight true');
  })();

  /* 删除计划弹窗：默认勾选清空待复习队列 (?reset_srs=1) */
  one('.qz-planpick').click(); await flush(6);
  clickText('.qz-btn', '删除'); await flush(6);
  (function () {
    var cb = one('#qz-reset-srs');
    assert(cb && cb.checked === true, 'delete plan checkbox defaults to checked');
    assert(text().indexOf('同时清空该计划范围的待复习队列') >= 0, 'delete plan shows reset_srs option');
  })();
  clickText('.qz-btn', '确认删除'); await flush(10);
  (function () {
    var delReq = lastReq('/plans/plan-1');
    assert(delReq && delReq.method === 'DELETE' && delReq.path.indexOf('reset_srs=1') >= 0,
      'delete plan sends ?reset_srs=1 when checked');
  })();

  /* ── 6. plan detail 4-chart SVG dashboard + first-time AI tip modal + manual AI advice ── */
  one('.qz-detail-btn').click(); await flush(12);
  assert(lastReq('/plans/plan-1/analytics') !== null, '详情 requested GET /plans/:id/analytics');
  assert(lastReq('/plans/plan-1/ai-advice') === null, 'opening 详情 never auto-calls /ai-advice');
  eq(count('.qz-kpi'), 4, 'plan detail renders 4 KPI metric cards');
  assert(one('.qz-beh-strip') !== null &&
    one('.qz-beh-strip').textContent.indexOf('不会 4') >= 0 &&
    one('.qz-beh-strip').textContent.indexOf('部分会 3') >= 0 &&
    one('.qz-beh-strip').textContent.indexOf('蒙对 2') >= 0 &&
    one('.qz-beh-strip').textContent.indexOf('直接掌握 9') >= 0,
    'plan detail renders the 4 behavior stats strip');
  assert(text().indexOf('总掌握率') >= 0 && text().indexOf('总体正确率') >= 0 &&
    text().indexOf('连续学习天数') >= 0 && text().indexOf('预计完成天数') >= 0,
    'plan detail renders all 4 KPI labels');
  eq(count('.qz-chart-card'), 4, 'plan detail renders 4 dashboard chart cards');
  assert(text().indexOf('掌握度分布') >= 0 && text().indexOf('近 14 天学习趋势') >= 0 &&
    text().indexOf('未来 7 天复习负荷') >= 0 && text().indexOf('薄弱章节排行') >= 0,
    'plan detail renders all 4 chart headings');
  (function () {
    var donutSvg = one('.qz-donut-svg');
    assert(donutSvg && donutSvg.innerHTML.indexOf('<svg') >= 0 && donutSvg.innerHTML.indexOf('qz-seg-mastered') >= 0,
      'mastery donut renders pure SVG ring segments');
    var svgs = all('.qz-svg-wrap');
    eq(svgs.length, 2, 'trend 14d and forecast 7d each render an SVG wrap');
    assert(svgs[0].innerHTML.indexOf('qz-acc-line') >= 0 && svgs[0].innerHTML.indexOf('qz-bar-new') >= 0,
      'trend 14d SVG contains stacked bars and accuracy path');
    var xLbls = [];
    svgs[0].innerHTML.replace(/<text[^>]*text-anchor="middle"[^>]*class="qz-svg-lbl">([^<]+)<\/text>/g, function (_, lbl) {
      xLbls.push(lbl);
      return '';
    });
    eq(xLbls.length, 5, 'trend 14d SVG renders exactly 5 spaced x-axis labels');
    eq(xLbls.join(','), '11/28,12/01,12/04,12/07,12/11',
      'trend 14d x-axis skips index 12 (12/10) to avoid colliding with final day 12/11');
    assert(xLbls.indexOf('12/10') < 0, 'trend 14d x-axis omits penultimate day 12/10');
    assert(svgs[1].innerHTML.indexOf('qz-fbar-today') >= 0 && svgs[1].innerHTML.indexOf('明天') >= 0,
      'forecast 7d SVG contains today highlight and 明天 label');
  })();
  eq(count('.qz-weak-row'), 2, 'weak nodes card renders clickable weak chapter rows');
  /* Clicking a weak node launches focused chapter session and exiting returns to plan-detail. */
  all('.qz-weak-row')[0].click(); await flush(12);
  assert(doc.body.classList.contains('qz-immersive') === true, 'clicking weak node opens immersive session');
  iconBtn('退出刷题').click(); await flush(8);
  assert(doc.body.classList.contains('qz-immersive') === false, 'exiting weak node session closes immersive shell');
  assert(count('.qz-chart-card') === 4, 'exiting weak node session lands back on plan-detail');

  /* Manual AI diagnosis advice: first click pops unified AI tip modal, only calls /ai-advice after confirmation */
  assert(localStorage.getItem('fns_ai_tip_seen_v1') === null, 'fns_ai_tip_seen_v1 starts empty');
  clickText('.qz-btn', '获取 AI 学习诊断建议'); await flush(6);
  assert(text().indexOf('AI 功能消耗站主 DeepSeek 钱包') >= 0, 'first AI click pops the unified tip dialog');
  assert(lastReq('/plans/plan-1/ai-advice') === null, 'AI advice is held until user confirms tip dialog');
  (function () {
    var img = one('.qz-tip-img');
    var qrWrap = one('.qz-tip-qr');
    assert(img && img.src === '/blog/ai-tip-qr.jpg', 'tip dialog points to /blog/ai-tip-qr.jpg');
    img.dispatch('error', { target: img });
    assert(qrWrap && qrWrap.hidden === true, 'QR image error hides the QR frame automatically');
  })();
  clickText('.qz-btn', '知道了，继续使用 AI'); await flush(12);
  eq(localStorage.getItem('fns_ai_tip_seen_v1'), '1', 'confirming tip writes fns_ai_tip_seen_v1 = 1');
  (function () {
    var aiReq = lastReq('/plans/plan-1/ai-advice');
    assert(aiReq !== null && aiReq.body && aiReq.body.refresh === false, 'confirming tip triggers /ai-advice with refresh:false');
    assert(text().indexOf('建议优先巩固') >= 0, 'AI diagnosis advice rendered cleanly');
  })();
  clickText('.qz-btn', '重新生成'); await flush(10);
  (function () {
    var aiReq2 = lastReq('/plans/plan-1/ai-advice');
    assert(aiReq2 && aiReq2.body && aiReq2.body.refresh === true, '重新生成 calls /ai-advice directly without re-showing tip');
  })();
  clickText('.qz-back', '返回计划'); await flush(8);
  assert(one('.qz-cta-b.is-new') !== null, '返回计划 returns to the plan view');

  /* ── 7. 开始新学 -> ?kind=new, 罗马数字难度, 未答不会/部分会, 放大掌握/蒙对+回闪, SSE AI ── */
  one('.qz-cta-b.is-new').click(); await flush(12);
  assert(lastReq('/queue?kind=new') !== null, '开始新学 requested ?kind=new');
  assert(doc.body.classList.contains('qz-immersive') === true, 'entering a session adds body.qz-immersive');
  assert(one('#qz-imm') !== null, 'the immersive shell exists');
  assert(one('#qz-imm').classList.contains('qz-float') === true, 'the immersive shell carries qz-float for semantic color tokens');
  assert(one('#qz-imm-prog') !== null, 'the top-edge progress bar exists');
  assert(text().indexOf('复习 0 · 新学 1') >= 0, 'the plan session shows its counts');
  assert(one('.qz-imm-count').textContent.indexOf('1 / 1') >= 0, 'the answer-sheet key prints 1 / 1');
  assert(byText('.qz-badge', '难度 Ⅱ').length === 1, 'question card renders Roman numeral difficulty 难度 Ⅱ');
  assert(text().indexOf('2 / 5') < 0, 'question card no longer renders 2 / 5 difficulty');
  assert(one('.qz-self-acts') !== null && byText('.qz-self-btn', '不会').length === 1 && byText('.qz-self-btn', '部分会').length === 1,
    'unanswered objective question renders 不会 and 部分会 buttons');
  var progFill = one('#qz-imm-prog') ? one('#qz-imm-prog').firstChild : null;
  assert(progFill && progFill.style.width === '100%', 'the progress bar is a persistent node updated by width');

  /* qMode 1: optimistic paint, the fold opens in place, the bar swaps in place */
  assert(count('.qz-opt') === 2, 'qMode 1 renders its two options');
  all('.qz-opt')[0].click(); await flush(10);
  var req = lastReq('/quiz/answer');
  assert(req && req.body.choice === 'A' && req.body.isFlashback === false,
    'qMode 1 submitted choice A with isFlashback=false');
  assert(one('.qz-self-acts') === null, 'self action buttons hide once answered');
  eq(attr('.qz-opt[data-letter="A"]', 'data-state'), 'ok', 'the correct option is painted ok immediately');
  eq(attr('.qz-opt[data-letter="B"]', 'data-state'), 'dim', 'the other option is dimmed');
  assert(one('#qz-fold') && one('#qz-fold').classList.contains('is-open'),
    'the explanation fold opened in place');
  assert(text().indexOf('答案与解析') >= 0, 'qMode 1 revealed the explanation');
  assert(text().indexOf('教材考点还原') >= 0, 'qMode 1 revealed the textbook restore block');
  assert(one('#qz-srs') && one('#qz-srs').hidden === false, 'the SRS badge is refreshed after answering');
  assert(one('#qz-srs').textContent.indexOf('明天复习') >= 0, 'the SRS badge prints the next interval');
  /* 三个键：已掌握 / 没把握 / 运气好。「4 天后再看」已被终审删除——它既不是「会」，
     也不是「不会」，读者点它只能得到一句「4 天后复习」。 */
  assert(text().indexOf('4 天后再看') < 0, 'the removed 4 天后再看 key is gone');
  assert(text().indexOf('已掌握') >= 0 && text().indexOf('没把握') >= 0 && text().indexOf('运气好') >= 0,
    'an unmastered card shows 已掌握, 没把握 and 运气好');
  assert(one('.qz-srs-act.is-master') !== null && one('.qz-srs-act.is-warn') !== null &&
    one('.qz-srs-act.is-guess') !== null,
    'the three keys carry is-master, is-warn and is-guess');
  eq(count('.qz-srs-act'), 3, 'an unmastered card shows exactly three SRS keys');
  clickText('.qz-srs-act', '已掌握'); await flush(8);
  (function () {
    var adj5 = lastReq('/srs/adjust');
    assert(adj5 && adj5.body && adj5.body.rating === 5 && adj5.body.action === 'master',
      '已掌握 submitted action=master with rating 5');
    assert(one('#qz-srs').textContent.indexOf('已掌握，不再推送') >= 0, 'SRS badge updated to 已掌握，不再推送');
    assert(one('.qz-srsbar').textContent.indexOf('已掌握，不再推送') >= 0, 'SRS bar updated to 已掌握，不再推送');
    assert(one('.qz-srsbar').textContent.indexOf('下次复习') < 0, 'mastered SRS bar omits 下次复习 suffix');
    assert(byText('.qz-srs-act', '已掌握').length === 0, 'a mastered card drops the 已掌握 key');
    eq(count('.qz-srs-act'), 2, 'a mastered card shows exactly two SRS keys');
  })();
  clickText('.qz-srs-act', '没把握'); await flush(10);
  (function () {
    var adj2 = lastReq('/srs/adjust');
    assert(adj2 && adj2.body && adj2.body.rating === 2 && adj2.body.action === 'partial',
      '没把握 submitted action=partial with rating 2');
    assert(one('.qz-imm-count').textContent.indexOf('1 / 2') >= 0, '没把握 triggers a flashback requeue');
    assert(text().indexOf('已排入本轮末回闪') >= 0, '没把握 announces the flashback requeue');
  })();
  clickText('.qz-srs-act', '运气好'); await flush(10);
  (function () {
    var adjG = lastReq('/srs/adjust');
    assert(adjG && adjG.body && adjG.body.rating === 2 && adjG.body.action === 'guess',
      '运气好 submitted action=guess with rating 2');
    assert(one('.qz-imm-count').textContent.indexOf('1 / 2') >= 0,
      '运气好 does not requeue a second time on the same card');
  })();
  await flush(8);
  assert(text().indexOf('口腔笔记 · 牙体解剖') >= 0, 'related notes resolved through /api/blog/search');
  assert(text().indexOf('别称"珐琅质"') >= 0, 'the snippet entity &#34; is decoded before rendering');
  assert(text().indexOf('&#34;') < 0, 'no literal entity survives into the page text');
  assert(all('a').filter(function (a) { return a.href === '/blog/note-1#h1'; }).length > 0,
    'the related note link carries the anchor');

  /* the star is optimistic: one click, filled immediately */
  var fav = one('#qz-fav-btn');
  assert(fav && !fav.classList.contains('is-on'), 'the star starts empty');
  fav.click(); await flush(6);
  var metaReq = lastReq('/quiz/meta');
  assert(metaReq && metaReq.body.isFavorite === true, 'the star submitted isFavorite true');
  assert(one('#qz-fav-btn').classList.contains('is-on'), 'the star filled in place');

  /* the more menu: theme goes through the site's own switch and keeps its active badge in sync */
  localStorage.setItem('fns:theme', 'light');
  doc.documentElement.classList.add('light');
  iconBtn('更多').click(); await flush(4);
  assert(count('.qz-menu') > 0, 'the more menu opened');
  (function () {
    var lightItem = byText('.qz-menu-b', '主题 · 浅色')[0];
    assert(lightItem && lightItem.textContent.indexOf('当前') >= 0 && lightItem.classList.contains('is-on'),
      'the more menu marks 主题 · 浅色 as 当前 when light is active');
  })();
  menuClick('主题 · 深色'); await flush(2);
  assert(THEMES.indexOf('dark') >= 0, 'the theme key calls window.fnsApplyTheme');
  assert(doc.documentElement.classList.contains('dark'), 'the dark track is applied');
  eq(localStorage.getItem('fns:theme'), 'dark', 'applying dark persists fns:theme to localStorage');
  iconBtn('更多').click(); await flush(4);
  (function () {
    var darkItem = byText('.qz-menu-b', '主题 · 深色')[0];
    var lightItem = byText('.qz-menu-b', '主题 · 浅色')[0];
    assert(darkItem && darkItem.textContent.indexOf('当前') >= 0 && darkItem.classList.contains('is-on'),
      'reopening the more menu after switching to dark marks 主题 · 深色 as 当前');
    assert(lightItem && lightItem.textContent.indexOf('当前') < 0 && !lightItem.classList.contains('is-on'),
      '主题 · 浅色 is no longer marked 当前 after switching to dark');
  })();
  menuClick('主题 · 跟随系统'); await flush(2);
  eq(localStorage.getItem('fns:theme'), 'system', 'switching back to system persists fns:theme');
  assert(!doc.documentElement.classList.contains('dark') && !doc.documentElement.classList.contains('light'),
    'system theme removes explicit dark and light classes');
  iconBtn('更多').click(); await flush(4);
  (function () {
    var sysItem = byText('.qz-menu-b', '主题 · 跟随系统')[0];
    assert(sysItem && sysItem.textContent.indexOf('当前') >= 0 && sysItem.classList.contains('is-on'),
      'reopening the more menu after switching to system marks 主题 · 跟随系统 as 当前');
  })();
  menuClick('主题 · 深色'); await flush(2);

  /* AI 解析抽屉：首次生成走 POST ?stream=1 SSE 思维链 + 平滑淡入；抽屉没有追问输入框。 */
  assert(one('#qz-ask-in') === null, 'the AI drawer never renders a follow-up input');
  clickText('.qz-btn', '问 AI'); await flush(14);
  assert(one('.qz-tip-body') === null, 'AI tip modal does not show a second time once fns_ai_tip_seen_v1 is set');
  (function () {
    var req = lastReq('/questions/ai-explain');
    assert(req && req.method === 'POST' && req.path.indexOf('stream=1') >= 0 && req.body && req.body.qid === 'q1',
      'first 问 AI streamed POST /questions/ai-explain?stream=1');
  })();
  assert(lastReq('/api/blog/ask') === null, 'the drawer never calls /api/blog/ask');
  assert(one('.qz-ask-trace') !== null, 'the SSE drawer renders .qz-ask-trace');
  assert(one('.qz-ask-trace-sum') !== null && one('.qz-ask-trace-sum').getAttribute('aria-expanded') === 'false',
    'the trace summary starts collapsed');
  assert(one('.qz-ask-fold') !== null && one('.qz-ask-steps') !== null && one('.qz-ask-think') !== null,
    'the trace contains .qz-ask-fold, .qz-ask-steps, and .qz-ask-think');
  assert(one('.qz-ask-think').textContent.indexOf('先对比牙冠表层与深层组织结构') >= 0,
    'the trace captures streamed thinking tokens');
  assert(one('.qz-ask-trace-sum').textContent.indexOf('已完成自验证') >= 0,
    'the trace summary updates to 已完成自验证 on done');
  one('.qz-ask-trace-sum').click(); await flush(2);
  eq(one('.qz-ask-trace-sum').getAttribute('aria-expanded'), 'true', 'clicking trace summary toggles aria-expanded');
  assert(one('.qz-ask-trace').classList.contains('is-open'), 'clicking trace summary opens .qz-ask-trace');
  assert(text().indexOf('已通过答案一致性自验证') >= 0, 'the drawer renders the verified badge');
  assert(text().indexOf('首次生成已全站共享') >= 0, 'the drawer marks a fresh explanation as shared');
  assert(text().indexOf('全站共享解析') >= 0, 'the drawer footer explains the read-only policy');
  assert(one('.qz-ask-meta') !== null, 'the drawer renders its meta row');
  assert(one('.qz-ask-a.qz-ask-fade') !== null && one('.qz-ask-a').textContent.indexOf('牙釉质') >= 0,
    'the generated explanation body renders with smooth fade class');
  assert(byText('.qz-btn', '查看 AI 解析（已有）').length === 1,
    'the first generation flips the button in place');
  assert(one('.qz-btn.is-cached') !== null, 'the flipped key carries is-cached');
  assert(byText('.qz-tip-link', '赞赏支持').length > 0, 'the AI drawer header provides a subtle 赞赏支持 button');
  byText('.qz-tip-link', '赞赏支持')[0].click(); await flush(4);
  assert(one('.qz-tip-body') !== null, 'clicking 赞赏支持 opens the tip dialog on demand');
  clickText('.qz-btn', '关闭'); await flush(4);
  assert(iconBtn('关闭') !== null, 'the drawer has a close key');
  iconBtn('关闭').click(); await flush(4);

  /* leaving the session must take body.qz-immersive with it and refreshBoot() automatically */
  var bootCountBeforeExit = REQUESTS.filter(function (r) { return r.path.indexOf('/quiz/bootstrap') >= 0; }).length;
  iconBtn('退出刷题').click(); await flush(10);
  var bootCountAfterExit = REQUESTS.filter(function (r) { return r.path.indexOf('/quiz/bootstrap') >= 0; }).length;
  assert(bootCountAfterExit > bootCountBeforeExit, 'exitSession triggers refreshBoot() automatically');
  assert(doc.body.classList.contains('qz-immersive') === false, 'leaving a session removes body.qz-immersive');
  assert(one('#qz-imm') === null, 'the immersive shell is gone');
  assert(text().indexOf('开始新学') >= 0, 'the plan view is back');

  /* ── 到期复习 -> ?kind=review, 不会 (+2) 与部分会 (+3) 插队回闪 ── */
  one('.qz-cta-b.is-review').click(); await flush(12);
  assert(lastReq('/queue?kind=review') !== null, '到期复习 requested ?kind=review');
  assert(text().indexOf('牙龈炎一定进展为牙周炎') >= 0, 'the review queue handed out its own pile');
  assert(one('.qz-imm-count').textContent.indexOf('1 / 5') >= 0, 'review queue starts with 5 questions');
  /* idx 0 (Q3): 点击「不会」-> action=dont_know, 插在 idx 3 (gap=2) */
  clickText('.qz-self-btn', '不会'); await flush(10);
  (function () {
    var reqDK = lastReq('/quiz/answer');
    assert(reqDK && reqDK.body && reqDK.body.action === 'dont_know' && reqDK.body.isFlashback === false,
      '不会 submitted action=dont_know and isFlashback=false');
    assert(one('.qz-imm-count').textContent.indexOf('1 / 6') >= 0, '不会 inserted flashback into queue (1 / 6)');
    assert(text().indexOf('将在 2 题后回闪（今日第 1/3 次）') >= 0, '不会 announces the round-1 gap-2 flashback');
    assert(one('#qz-fold') && one('#qz-fold').classList.contains('is-open'), '不会 opens explanation fold');
  })();
  /* idx 1 (Q5): 点击「部分会」-> action=partial, 阶梯第 1 次仍是 gap 2, 插在 idx 4 */
  clickText('.qz-btn', '下一题'); await flush(6);
  clickText('.qz-self-btn', '部分会'); await flush(10);
  (function () {
    var reqPart = lastReq('/quiz/answer');
    assert(reqPart && reqPart.body && reqPart.body.action === 'partial' && reqPart.body.isFlashback === false,
      '部分会 submitted action=partial and isFlashback=false');
    assert(one('.qz-imm-count').textContent.indexOf('2 / 7') >= 0, '部分会 inserted flashback into queue (2 / 7)');
    assert(text().indexOf('将在 2 题后回闪（今日第 1/3 次）') >= 0,
      'the ladder keeps the round-1 gap at 2 even for 部分会');
  })();
  /* idx 2 (Q6) -> idx 3 (Q3 flashback!) */
  clickText('.qz-btn', '下一题'); await flush(6);
  clickText('.qz-btn', '下一题'); await flush(6);
  assert(text().indexOf('牙龈炎一定进展为牙周炎') >= 0, 'Q3 flashed back at index 3 (gap 2)');
  all('.qz-opt')[0].click(); await flush(10);
  (function () {
    var reqFB = lastReq('/quiz/answer');
    assert(reqFB && reqFB.body && reqFB.body.isFlashback === true, 'answering flashback sends isFlashback=true');
    assert(reqFB && reqFB.body && reqFB.body.flashbackSeq === 1, 'the flashback submission carries its round');
    assert(one('.qz-imm-count').textContent.indexOf('4 / 8') >= 0, 'wrong flashback answer requeued again (4 / 8)');
    assert(text().indexOf('（今日第 2/3 次）') >= 0, 'the second requeue announces round 2 of 3');
  })();
  /* idx 4 (Q5 flashback!)：阶梯第 1 次只隔 2 题，所以它落在 idx 4 而不是 5 */
  clickText('.qz-btn', '下一题'); await flush(6);
  assert(text().indexOf('该患者最可能的诊断是') >= 0, 'Q5 flashed back at index 4 (gap 2)');
  iconBtn('退出刷题').click(); await flush(8);

  /* ── wrong plan answer requeues with gap 2 ── */
  one('.qz-cta-b.is-new').click(); await flush(12);
  assert(one('.qz-imm-count').textContent.indexOf('1 / 1') >= 0, 'a fresh plan queue starts at 1 / 1');
  all('.qz-opt')[1].click(); await flush(12);
  assert(text().indexOf('1 / 2') >= 0, 'a wrong answer in plan mode requeued the question');
  assert(text().indexOf('已排入本轮末回闪') >= 0, 'the reader is told the question will come back at end of round');
  eq(one('#qz-imm-prog').firstChild.style.width, '50%', 'the progress bar re-measured after the requeue');
  iconBtn('退出刷题').click(); await flush(8);

  /* ── 专项搜题 ── */
  clickText('.qz-tab', '专项搜题'); await flush(6);
  assert(text().indexOf('跨库按关键词与条件筛题') >= 0, 'the search view renders');
  assert(text().indexOf('难度 Ⅰ') >= 0 && text().indexOf('难度 Ⅴ') >= 0, 'search difficulty uses Roman numerals 难度 Ⅰ–Ⅴ');
  assert(text().indexOf('1 / 5') < 0, 'search difficulty omits 1 / 5');
  var searchInput = all('.qz-input')[0];
  searchInput.value = '牙';
  clickText('.qz-btn', '搜索'); await flush(10);
  assert(count('.qz-res-row') === 4, 'the search rendered the four qMode rows');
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

  /* qMode 2: multiple choice */
  rowButtons()[1].click(); await flush(8);
  assert(count('.qz-opt') === 3, 'qMode 2 renders its three options');
  assert(one('#qz-confirm').disabled === true, 'qMode 2 confirm starts disabled');
  all('.qz-opt')[0].click();
  all('.qz-opt')[1].click(); await flush(2);
  assert(one('#qz-confirm').disabled === false, 'qMode 2 confirm enables after a selection');
  assert(one('#qz-confirm').textContent.indexOf('已选 2 项') >= 0, 'the confirm button counts the ticks');
  one('#qz-confirm').click(); await flush(10);
  var mreq = lastReq('/quiz/answer');
  assert(mreq && mreq.body.choice === 'AB', 'qMode 2 submitted the sorted letter set');
  assert(one('#qz-fold').classList.contains('is-open'), 'qMode 2 opened the explanation after submitting');
  iconBtn('退出刷题').click(); await flush(8);

  /* qMode 3: true/false, with the school and year badges deduplicated */
  rowButtons()[2].click(); await flush(8);
  assert(count('.qz-opt') === 2, 'qMode 3 renders exactly two options');
  (function () {
    var meta = all('.qz-qmeta')[0];
    var labels = meta ? meta.querySelectorAll('.qz-badge').map(function (n) { return n.textContent; }) : [];
    assert(labels.filter(function (t) { return t === '安徽医科大学'; }).length === 1,
      'the school badge is rendered once, not twice');
    assert(labels.filter(function (t) { return t === '2002'; }).length === 1,
      'the exam-year badge is rendered once, not twice');
  })();
  all('.qz-opt')[1].click(); await flush(10);
  var jreq = lastReq('/quiz/answer');
  assert(jreq && jreq.body.choice === 'B', 'qMode 3 submitted the chosen side');
  iconBtn('退出刷题').click(); await flush(8);

  /* qMode 4: subjective — one reveal key, then three equal decide keys in the same bar */
  rowButtons()[3].click(); await flush(8);
  assert(count('.qz-opt') === 0, 'qMode 4 renders no options');
  assert(text().indexOf('自测草稿') >= 0, 'qMode 4 renders the self-test draft box');
  assert(count('.qz-decide-b') === 0, 'the decide keys are hidden before the answer is revealed');
  var reveal = byText('.qz-btn', '查看参考答案与考点还原');
  assert(reveal.length === 1, 'the subjective question shows exactly one reveal key');
  reveal[0].click(); await flush(4);
  assert(one('#qz-fold').classList.contains('is-open'), 'the reference answer folded open in place');
  assert(text().indexOf('参考答案') >= 0, 'qMode 4 revealed the reference answer');
  assert(count('.qz-decide-b') === 3, 'the bar swapped to three equal decide keys');
  var decideTexts = all('.qz-decide-b').map(function (n) { return n.textContent; }).join(',');
  assert(decideTexts.indexOf('不会') >= 0 && decideTexts.indexOf('模糊') >= 0 && decideTexts.indexOf('掌握') >= 0,
    'the decide keys are 不会 / 模糊 / 掌握');
  clickText('.qz-decide-b', '不会'); await flush(10);
  var sreq = lastReq('/quiz/answer');
  assert(sreq && sreq.body.rating === 1, 'qMode 4 submitted the self-rating');
  assert(text().indexOf('已记入错题本') >= 0, 'a self-rated 不会 is recorded in the wrong book');
  assert(count('.qz-decide-b') === 0, 'the decide keys leave once the rating is in');
  assert(byText('.qz-btn', '完成本轮').length === 1, 'the bar falls back to the next-question key');
  iconBtn('退出刷题').click(); await flush(8);

  /* ── mock exam: no judging until the paper is handed in ── */
  clickText('.qz-back', '返回今日计划'); await flush(6);
  clickText('.qz-tab', '模拟考场'); await flush(8);
  assert(text().indexOf('院校真题整卷') >= 0, 'the exam view renders');
  assert(text().indexOf('历史模考') >= 0, 'the exam history card renders');
  assert(text().indexOf('执医历年真题') >= 0, 'the exam view renders the practitioner paper entry');
  clickText('.qz-exam-opt', '执医历年真题'); await flush(12);
  (function () {
    var dlg = all('.qz-dialog').pop();
    var sel = dlg.querySelector('.qz-select');
    assert(sel !== null, 'the practitioner dialog renders a year select');
    eq(sel.children.length, 2, 'the year select lists both years');
    eq(sel.children[0].textContent, '2025（600 题）', 'the year option prints the year and its count');
    eq(sel.children[1].textContent, '2024（442 题）', 'the older year is listed too');
    eq(dlg.querySelectorAll('.qz-pill').filter(function (n) {
      return n.textContent.indexOf('全套 4 单元（整年）') >= 0;
    }).length, 1, 'the whole-year pill is offered first');
  })();
  (function () {
    var dlg = all('.qz-dialog').pop();
    var go = dlg.querySelectorAll('.qz-btn').filter(function (n) {
      return n.textContent.indexOf('开始考试') >= 0;
    });
    eq(go.length, 1, 'the practitioner dialog has exactly one start key');
    go[0].click();
  })();
  await flush(12);
  (function () {
    var req = lastReq('/quiz/exam/start');
    assert(req !== null, 'the practitioner paper started');
    eq(req.body.mode, 'practitioner', 'the paper starts in practitioner mode');
    eq(req.body.bank, 'practitioner', 'the paper is drawn from the practitioner bank');
    eq(req.body.subjectId, 'P2025', 'the whole-year paper sends the year node as subjectId');
    eq(req.body.chapterId, '', 'the whole-year paper sends no chapterId');
    eq(req.body.durationMin, 240, 'the whole-year paper runs 240 minutes');
  })();
  iconBtn('退出刷题').click(); await flush(10);
  clickText('.qz-exam-opt', '执医历年真题'); await flush(12);
  (function () {
    var dlg = all('.qz-dialog').pop();
    var pills = dlg.querySelectorAll('.qz-pill').filter(function (n) {
      return n.textContent.indexOf('第二单元') >= 0;
    });
    eq(pills.length, 1, 'the default year renders one pill per unit');
    pills[0].click();
  })();
  await flush(4);
  (function () {
    var dlg = all('.qz-dialog').pop();
    var go = dlg.querySelectorAll('.qz-btn').filter(function (n) {
      return n.textContent.indexOf('开始考试') >= 0;
    });
    go[0].click();
  })();
  await flush(12);
  (function () {
    var req = lastReq('/quiz/exam/start');
    eq(req.body.subjectId, 'P2025', 'a single unit still sends its year as subjectId');
    eq(req.body.chapterId, 'P2025-2', 'a single unit sends the unit node as chapterId');
    eq(req.body.durationMin, 120, 'a single unit runs 120 minutes');
  })();
  iconBtn('退出刷题').click(); await flush(10);
  clickText('.qz-exam-opt', '自定义模考'); await flush(4);
  clickText('.qz-btn', '开始考试'); await flush(12);
  assert(doc.body.classList.contains('qz-immersive') === true, 'the exam runs in the immersive shell');
  assert(one('.qz-imm-clock') !== null, 'the exam timer is running');
  assert(one('.qz-imm-clock').textContent.indexOf(':') > 0, 'the timer prints mm:ss');
  assert(count('.qz-opt') === 2, 'the paper carries the first question');
  all('.qz-opt')[0].click(); await flush(2);
  eq(attr('.qz-opt[data-letter="A"]', 'data-state'), 'sel', 'the exam records the choice without judging it');
  clickText('.qz-btn', '下一题'); await flush(6);
  assert(text().indexOf('牙龈炎一定进展为牙周炎') >= 0, 'the second question is on screen');
  clickText('.qz-btn', '交卷'); await flush(4);
  clickText('.qz-btn', '确认交卷'); await flush(14);
  var sub = lastReq('/quiz/exam/submit');
  assert(sub !== null, 'the paper was submitted');
  assert(sub.body.qids.length === 2, 'the whole paper is submitted by qid, not only the answered ones');
  assert(sub.body.answers && sub.body.answers.q1 === 'A', 'the recorded answer travels with the paper');
  assert(doc.body.classList.contains('qz-immersive') === false, 'submitting leaves the immersive shell');
  assert(text().indexOf('成绩报告') >= 0, 'the exam report rendered');
  assert(text().indexOf('/ 100 分') >= 0, 'the report shows a score');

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

// TestQuizV2ScriptHasNoColourEmoji is the automated half of the "zero emoji" rule.
//
// The rule is not cosmetic: every emoji in the old script was a glyph whose advance width
// differs between the fonts a reader may have installed, and the buttons around them are drawn
// at 44px because a thumb needs that much. A colour emoji also ignores the theme, so it stays
// bright on a dark page. The check looks at the UTF-16 code units rather than at a list of
// characters: the surrogate range is where every emoji lives, and the symbol blocks below are
// where the arrows, stars and crosses of the previous version lived.
//
// TestQuizV2ScriptHasNoColourEmoji 是「零 emoji」规则的自动化一半。
//
// 这条规则不是审美问题：旧脚本里每个 emoji 都是一个在不同字体里宽度不同的字形，而它们周围的
// 按钮是按 44px 画的——那是拇指需要的尺寸。彩色 emoji 也不认主题，在深色页面上依然刺眼。
// 检查看的是 UTF-16 码元而不是一张字符表：代理对区间是所有 emoji 的住处，下面几个符号区
// 则是上一版那些箭头、星形与叉号的住处。
func TestQuizV2ScriptHasNoColourEmoji(t *testing.T) {
	units := utf16.Encode([]rune(blogQuizV2Script))
	var hits []string
	for i, u := range units {
		bad := (u >= 0xD800 && u <= 0xDFFF) || // surrogates: every emoji above U+FFFF
			(u >= 0x2190 && u <= 0x21FF) || // arrows
			(u >= 0x2300 && u <= 0x23FF) || // misc technical: hourglass, watch
			(u >= 0x25A0 && u <= 0x27BF) || // geometric shapes, stars, dingbats, crosses
			(u >= 0x2B00 && u <= 0x2BFF) || // extra arrows and stars
			u == 0xFE0F // variation selector: what makes a glyph a colour emoji
		if bad {
			hits = append(hits, fmt.Sprintf("U+%04X@%d", u, i))
		}
	}
	if len(hits) > 0 {
		t.Fatalf("blogQuizV2Script carries %d emoji/symbol code unit(s): %s",
			len(hits), strings.Join(hits[:min(len(hits), 12)], ", "))
	}

	// The two characters that would end the Go raw string or the script element early.
	if strings.Contains(blogQuizV2Script, "</script") {
		t.Fatal("blogQuizV2Script contains a literal script closer")
	}
	if strings.Contains(blogQuizV2Script, "\x60") {
		t.Fatal("blogQuizV2Script contains a backtick")
	}
}

// TestQuizV2ScriptUsesTheFontScaleNotInlineSizes pins the structural fix behind the font switch.
//
// The scale lives on :root and every size in the stylesheet multiplies it, so the only thing the
// script may write is --qz-scale on <html>. Any inline fontSize in the script re-pins a node to
// pixels and the switch silently stops affecting it — which is exactly what the previous version
// did in nine places.
//
// TestQuizV2ScriptUsesTheFontScaleNotInlineSizes 钉住字号开关背后的结构性修法。
//
// 比例尺声明在 :root 上，样式表里每个字号都乘它，因此脚本唯一可以写的是 <html> 上的
// --qz-scale。脚本里任何内联 fontSize 都会把某个节点钉死在像素上，字号开关对它悄悄失效——
// 这正是上一版在九个地方做过的事。
func TestQuizV2ScriptUsesTheFontScaleNotInlineSizes(t *testing.T) {
	for _, bad := range []string{"style.fontSize", "style.fontSize =", "font-size:"} {
		if strings.Contains(blogQuizV2Script, bad) {
			t.Errorf("blogQuizV2Script writes %q; the four sizes must come from --qz-scale", bad)
		}
	}
	for _, want := range []string{
		"setProperty('--qz-scale'",
		"dataset.qzFont",
		"qz-immersive",
		"history.pushState",
		"popstate",
		"kind=",
		"fns_ai_tip_seen_v1",
		"/blog/ai-tip-qr.jpg",
		"skipTomorrowOnFirstRight",
		"/analytics",
		"/ai-advice",
		"requeueFlashback",
		"diffLabel",
		"reset_srs=",
		"refreshHour",
		"masterStreakAfterWrong",
		"ai-explain?stream=1",
		"qz-ask-trace",
	} {
		if !strings.Contains(blogQuizV2Script, want) {
			t.Errorf("blogQuizV2Script never mentions %q", want)
		}
	}
	if blogQuizV2AssetVer != "q12" {
		t.Errorf("blogQuizV2AssetVer = %q, want q12", blogQuizV2AssetVer)
	}
	if strings.Contains(blogQuizV2Script, "M12 2.6v3.1") {
		t.Error("blogQuizV2Script still carries the old sun-ray gear icon path")
	}
}

// TestQuizV2ScriptPinsTheMemoryContract pins the parts of this round that a reader would notice
// immediately if they regressed: the three SRS keys and the absence of the removed fourth one, the
// settings ids the memory panel is driven by, the defer bar's id, and the two endpoints that only
// exist because the home screen needs them.
//
// It also re-runs the two static bans on the new markup: a backtick would truncate the Go raw
// string, and rgba()/--line would break the three-track palette.
//
// TestQuizV2ScriptPinsTheMemoryContract 钉住这一轮里读者一眼就能察觉的部分：SRS 的三个键以及被
// 删掉的第四个键的缺席、记忆面板依赖的设置项 id、顺延条的 id，以及两个只因首页需要才存在的端点。
//
// 它同时对新增标记重跑两条静态禁令：反引号会截断 Go 原始字符串，rgba() 与 --line 会破坏三轨配色。
func TestQuizV2ScriptPinsTheMemoryContract(t *testing.T) {
	for _, want := range []string{
		// 三个键的文案与类名。
		"'已掌握'", "'没把握'", "'运气好'",
		"is-master", "is-warn", "is-guess",
		// 设置面板新增的四项与它们的 id。
		"qz-master-streak", "干净连对毕业次数",
		"qz-r-target", "目标保持率",
		"qz-fuzz-enabled", "复习间隔浮动",
		"qz-shuffle-flashback", "回闪选项乱序",
		"qz-timezone", "学习日时区",
		"作答时间由服务器记录，修改手机时间无效",
		// 首页顺延条与它调用的端点。
		"qz-defer-bar", "qz-defer-btn", "延后到明日", "/defer",
		// 记忆详情与预测。
		"/forecast",
		// 会话内回闪的两项新证据。
		"flashbackSeq", "elapsedMs",
		"qz-srs-explain", "依据",
	} {
		if !strings.Contains(blogQuizV2Script, want) {
			t.Errorf("blogQuizV2Script never mentions %q", want)
		}
	}
	/* 「4 天后再看」是终审删掉的键：它既不是「会」也不是「不会」，读者点它只能得到一句
	   「4 天后复习」，而这句话本来就该由算法自己说。 */
	for _, gone := range []string{"4 天后再看", "题后回闪重练"} {
		if strings.Contains(blogQuizV2Script, gone) {
			t.Errorf("blogQuizV2Script still carries the retired wording %q", gone)
		}
	}
	if strings.Contains(blogQuizV2Script, "optionOrder") {
		t.Error("blogQuizV2Script still shuffles the array and moves the old letters with it")
	}
	for _, want := range []string{"_dispToOrig", "_origToDisp", "dispLetters", "fnv1a", "sessionSeed"} {
		if !strings.Contains(blogQuizV2Script, want) {
			t.Errorf("blogQuizV2Script never mentions %q; the letter remap is missing", want)
		}
	}
	// The two static bans, re-checked on the new markup.
	if strings.Contains(blogQuizV2Script, "\x60") {
		t.Fatal("blogQuizV2Script contains a backtick")
	}
	for _, banned := range []string{"rgba(", "--line"} {
		if strings.Contains(blogQuizV2CSS, banned) {
			t.Errorf("blogQuizV2CSS contains %q", banned)
		}
	}
	for _, want := range []string{".qz-srs-act.is-warn", ".qz-srs-explain", ".qz-defer-bar"} {
		if !strings.Contains(blogQuizV2CSS, want) {
			t.Errorf("blogQuizV2CSS never styles %q", want)
		}
	}
}

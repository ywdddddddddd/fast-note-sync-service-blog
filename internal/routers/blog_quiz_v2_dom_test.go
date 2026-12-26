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
	"regexp"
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
    if (ev === 'change' && this.parentNode && this.parentNode.dispatch) {
      this.parentNode.dispatch(ev, arg || { target: this });
    }
  }
  click() {
    if (this.disabled) { return; }
    let stopped = false;
    const ev = {
      target: this,
      preventDefault: function () {},
      stopPropagation: function () { stopped = true; }
    };
    let cur = this;
    while (cur && cur.dispatch && !stopped) {
      cur.dispatch('click', ev);
      cur = cur.parentNode;
    }
  }
  focus() { if (globalThis.document) { globalThis.document.activeElement = this; } }
  select() {}
  scrollIntoView(opt) { this._scrolled = opt || true; }
  scrollTo(opt) { this._scrollTo = opt || true; if (opt && typeof opt.top === 'number') { this.scrollTop = opt.top; } }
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
  /* visibilityState 是切后台暂停计时（M10）读的那一个属性。
     垫片把它做成可写的普通字段，fireDoc 负责把 visibilitychange 派发出去。 */
  visibilityState: 'visible',
  activeElement: null,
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
function fireDoc(ev, arg) {
  const l = (doc.listeners[ev] || []).slice();
  for (let i = 0; i < l.length; i++) { l[i](arg || { target: doc }); }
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

/* Q8 / Q9 是选项排除（M11/A2）的载体：4 个选项的单选题，
   正好越过「N_opt >= 3 才开启排除」的那条门控。它们只挂在 final/F112 这一个
   章节上，因此不会改变其它队列的题量与回闪位置。 */
const Q8 = {
  qid: 'q8', rawId: 'r8', bankKey: 'final', subjectId: 'F11', subjectName: '医学细胞生物学',
  chapterId: 'F112', chapterName: '第二章 细胞膜', typeStr: '单选题', qMode: 1,
  stem: '细胞膜脂质双层的主要成分是？',
  options: [opt('A', '磷脂'), opt('B', '胆固醇'), opt('C', '糖脂'), opt('D', '甘油三酯')],
  answer: 'A', explanation: '磷脂构成脂质双层的骨架。', restoreText: '', outlineText: '',
  sortOrder: 8, groupSeq: 0, difficulty: 2, dupSchoolCount: 1, dupSchools: [],
  userState: { qid: 'q8', status: 0, isFavorite: false, isWrongBook: false, noteText: '' }
};
const Q9 = {
  qid: 'q9', rawId: 'r9', bankKey: 'final', subjectId: 'F11', subjectName: '医学细胞生物学',
  chapterId: 'F112', chapterName: '第二章 细胞膜', typeStr: '单选题', qMode: 1,
  stem: '细胞膜上负责物质跨膜转运的蛋白是？',
  options: [opt('A', '肌动蛋白'), opt('B', '载体蛋白'), opt('C', '组蛋白'), opt('D', '胶原蛋白')],
  answer: 'B', explanation: '载体蛋白介导易化扩散。', restoreText: '', textbook: '教材原文：载体蛋白具有特异性。',
  outlineText: '',
  sortOrder: 9, groupSeq: 0, difficulty: 3, dupSchoolCount: 1, dupSchools: [],
  userState: { qid: 'q9', status: 0, isFavorite: false, isWrongBook: false, noteText: '' }
};

const Q10 = {
  qid: 'q10', rawId: 'r10', bankKey: 'assistant', subjectId: '302022-4', subjectName: '第4站',
  chapterId: '302022-4015', chapterName: '病例分析（牙体牙髓）', typeStr: '名词解释', qMode: 4,
  stem: '牙石', options: [], answer: '牙石是钙化的菌斑沉积物。',
  explanation: '结合附着部位判断。', restoreText: '', outlineText: '',
  sortOrder: 10, groupSeq: 0, difficulty: 0, dupSchoolCount: 1, dupSchools: [],
  userState: { qid: 'q10', status: 0, isFavorite: false, isWrongBook: false, noteText: '' }
};

/* Q11 / Q12 是选项乱序的两道对照组：
   Q11 的选项文本自己引用了选项位置（「以上均对」），这类题永远不能洗；
   Q12 是普通五选项题，解析里带「（C错）」批注与「维生素C」这种术语，
   用来钉住「字母换算只换批注、不误伤专业术语」。 */
const Q11 = {
  qid: 'q11', rawId: 'r11', bankKey: 'final', subjectId: 'F11', subjectName: '医学细胞生物学',
  chapterId: 'F112', chapterName: '第二章 细胞膜', typeStr: '单选题', qMode: 1,
  stem: '关于细胞膜的结构，下列叙述正确的是？',
  options: [opt('A', '磷脂双分子层构成骨架'), opt('B', '膜蛋白完全不能移动'),
    opt('C', '以上均对'), opt('D', '以上均不对')],
  answer: 'A', explanation: '骨架是磷脂双分子层。', restoreText: '', outlineText: '',
  sortOrder: 11, groupSeq: 0, difficulty: 2, dupSchoolCount: 1, dupSchools: [],
  userState: { qid: 'q11', status: 0, isFavorite: false, isWrongBook: false, noteText: '' }
};
const Q12 = {
  qid: 'q12', rawId: 'r12', bankKey: 'final', subjectId: 'F11', subjectName: '医学细胞生物学',
  chapterId: 'F112', chapterName: '第二章 细胞膜', typeStr: '单选题', qMode: 1,
  stem: '关于跨膜转运，下列说法正确的是？',
  options: [opt('A', '载体蛋白介导易化扩散'), opt('B', '通道蛋白需要 ATP'),
    opt('C', '主动转运不耗能'), opt('D', '维生素C 依赖钠偶联'), opt('E', 'B 超可见转运过程')],
  answer: 'A',
  /* 原卷解析里的选项批注必须按当前画面换算；维生素C / B 超 这类术语一个字也不能动。 */
  explanation: '（C错）主动转运耗能。维生素C 的吸收依赖钠偶联转运体，B 超看不到转运过程。',
  restoreText: '教材原文：载体蛋白具有特异性。', outlineText: '',
  sortOrder: 12, groupSeq: 0, difficulty: 0, dupSchoolCount: 1, dupSchools: [],
  userState: { qid: 'q12', status: 0, isFavorite: false, isWrongBook: false, noteText: '' }
};
const Q13 = {
  qid: 'q13', rawId: 'r13', bankKey: 'kaoyan', subjectId: '63', subjectName: '口腔颌面外科学',
  chapterId: '63001', chapterName: '一、绪论', typeStr: '单选题', qMode: 1,
  stem: '😀**冠最**外\n第二行',
  options: [opt('A', '甲'), opt('B', '乙')],
  answer: 'A',
  explanation: '**牙釉质**与😀（C错）说明。', restoreText: '', outlineText: '',
  sortOrder: 13, groupSeq: 0, difficulty: 2, dupSchoolCount: 1, dupSchools: [],
  userState: { qid: 'q13', status: 0, isFavorite: false, isWrongBook: false, noteText: '' }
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
  /* M9 的调度设置。服务端缺字段时按 balanced / 10 / grouped / [] / 0 读回，
     这里给一份显式值，才能证明编辑器把存下来的东西原样回填。 */
  scheduleMode: 'balanced', batchSize: 10, reviewInterleave: 'grouped',
  subjectOrder: ['63'], deadlineAt: 0,
  /* prevQuota 是上一次反压调整的快照：有计划页「一键撤销」按钮的可见条件。 */
  prevQuota: { dailyNew: 25, dailyReview: 15, savedAt: 1700000000 },
  createdAt: 1, updatedAt: 1
};

const BOOT = {
  available: true, gateEnabled: false, profileHint: 'abcdef12',
  isOwner: false,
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
  wrongBookCount: 1, favoriteCount: 2, totalDone: 5, totalCorrect: 4, todayDone: 2, todayCorrect: 2,
  /* 自定义题库额度：导入工作台与章节页额度卡都读它。
     初始已用 1,200 题：读者已经导入过一个库，额度卡因此不是一排零。 */
  customBankQuota: { used: 1200, limit: 50000, remaining: 48800 }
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
  behavior: { dontKnowCount: 4, partialCount: 3, guessedCount: 2, directMasterCount: 9, misclickCount: 3 },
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

/* ── q19 新功能夹具：错题分页、七日课表、纠错收件箱、批注 ────────────── */
function bigWrongList() {
  const out = [];
  for (let i = 1; i <= 650; i++) {
    out.push({
      qid: 'w' + i, rawId: 'w' + i, bankKey: 'kaoyan', subjectId: '63', subjectName: '口腔颌面外科学',
      chapterId: '63001', chapterName: '一、绪论', typeStr: '单选题', qMode: 1,
      stem: '错题 ' + i + '：牙体解剖要点？', options: [opt('A', '牙釉质'), opt('B', '牙本质')],
      answer: 'A', explanation: '解析 ' + i, restoreText: '', outlineText: '',
      sortOrder: i, groupSeq: 0, difficulty: 2, dupSchoolCount: 1, dupSchools: [],
      userState: { qid: 'w' + i, status: 3, isFavorite: false, isWrongBook: true, noteText: '' }
    });
  }
  return out;
}
const WRONG_BIG = bigWrongList();

const WEEKLY_STATE = {
  unlocked: true, activeDays: 30, requiredDays: 21, enabled: false, manual: false,
  weights: [1, 1, 1, 1, 1, 1, 1], quotas: [22, 20, 20, 20, 20, 20, 20],
  weekday: 5, todayWeight: 1, todayQuota: 20,
  days: [
    { weekday: 0, activeDays: 4, totalDays: 8, avgMinutes: 42, weight: 1.1, quota: 22 },
    { weekday: 1, activeDays: 0, totalDays: 8, avgMinutes: 0, weight: 1, quota: 20 },
    { weekday: 2, activeDays: 1, totalDays: 8, avgMinutes: 18, weight: 1, quota: 20 },
    { weekday: 3, activeDays: 3, totalDays: 8, avgMinutes: 30, weight: 1, quota: 20 },
    { weekday: 4, activeDays: 3, totalDays: 8, avgMinutes: 31, weight: 1, quota: 20 },
    { weekday: 5, activeDays: 3, totalDays: 8, avgMinutes: 32, weight: 1, quota: 20 },
    { weekday: 6, activeDays: 3, totalDays: 8, avgMinutes: 33, weight: 1, quota: 20 }
  ]
};

const FEEDBACK_ITEMS = [
  { id: 7, qid: 'q1', bankId: 'kaoyan', category: 'answer', detail: '答案应为 B',
    stemSnap: '牙冠最外层的组织是？', optionsSnap: 'A.牙釉质 B.牙本质', answerSnap: 'A',
    status: 'open', resolvedBy: '', resolvedNote: '', createdAt: 1700000001, updatedAt: 1700000001 }
];

const ANN_STORE = [
  /* q1 题干：牙冠最外层的组织是？ -> 「牙冠」rune 0..2，tail 最外 */
  { id: 101, anchorKey: 'q1', qid: 'q1', groupKey: '', field: 'stem', line: 0,
    startRune: 0, endRune: 2, quote: '牙冠', tail: '最外', color: 'n2', note: '先看牙冠', createdAt: 1, updatedAt: 1 },
  /* 失配批注：原文已更新，应渲染成只读历史摘录卡 */
  { id: 102, anchorKey: 'q1', qid: 'q1', groupKey: '', field: 'stem', line: 0,
    startRune: 0, endRune: 2, quote: '旧词', tail: 'X', color: 'n1', note: '旧批注', createdAt: 1, updatedAt: 1 },
  /* q5 共用病例：groupKey g9，右下后牙痛 rune 8..13 */
  { id: 103, anchorKey: 'g9', qid: 'q5', groupKey: 'g9', field: 'case', line: 0,
    startRune: 9, endRune: 14, quote: '右下后牙痛', tail: '三天。', color: 'n3', note: '病例关键词', createdAt: 1, updatedAt: 1 }
];
let ANN_SEQ = 200;
const FB_STORE = FEEDBACK_ITEMS.slice();
let FB_SEQ = 20;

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
function errResp(status, msg) {
  const obj = { error: msg || ('HTTP ' + status) };
  return {
    ok: false, status: status,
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
    srs: { qid: qid, state: 2, stability: 1, difficulty: 5, reps: 1, lapses: 0, dueAt: 9999999999, lastReviewAt: 1, nextLabel: '明天复习',
      /* 服务端把最近一次调度的因子分解写在 explain 里：「排期依据」就地展开它。 */
      explain: ['保持率 R 0.90', '难度 D 5.2', 'S 稳定 1.0 天'] }
  };
}

function fetchShim(path, opt) {
  const method = (opt && opt.method) || 'GET';
  let body = null;
  if (opt && opt.body) { try { body = JSON.parse(opt.body); } catch (e) { body = opt.body; } }
  REQUESTS.push({ method: method, path: path, body: body });

  const fail504 = globalThis.__FAIL504;
  if (fail504 && fail504.length) {
    for (let fi = 0; fi < fail504.length; fi++) {
      if (path.indexOf(fail504[fi]) >= 0) {
        return Promise.resolve(errResp(504, 'gateway timeout'));
      }
    }
  }

  if (path.indexOf('/api/blog/quiz/bootstrap') === 0) { return Promise.resolve(json(BOOT)); }
  if (path.indexOf('/api/blog/quiz/tree') === 0) {
    const bk = qsParam(path, 'bank') || 'kaoyan';
    return Promise.resolve(json(TREES_BY_BANK[bk] || TREES_BY_BANK.kaoyan));
  }
  if (path.indexOf('/api/blog/quiz/random') === 0) {
    return Promise.resolve(json({ totalInScope: 35784, count: 2, questions: [Q1, Q2] }));
  }
  if (path.indexOf('/api/blog/quiz/plans/estimate') === 0) {
    if (globalThis.__EST_OVERRIDE) { return Promise.resolve(json(globalThis.__EST_OVERRIDE)); }
    return Promise.resolve(json({ count: 716, totalInScope: 716, learnedInScope: 120, unlearned: 596, byTypeBreakdown: [], scopeHintCode: '' }));
  }
  if (path.indexOf('/api/blog/quiz/plans/preview-start') === 0) {
    const qid = String((body && body.qid) || 'q1');
    return Promise.resolve(json({
      qid: qid, bankKey: 'kaoyan', subjectId: String((body && body.subjectId) || '63'),
      subjectName: '口腔颌面外科学', chapterId: String((body && body.chapterId) || '63001'),
      chapterName: '一、绪论', groupKey: '', stemHead: '牙冠最外层的组织是？\n（第二行预览）',
      sortOrder: 1, priorCount: 12, alignedToGroup: false,
      direction: (body && body.direction) || 'asc'
    }));
  }
  if (path.indexOf('/api/blog/quiz/plans/') === 0 && path.indexOf('/next-batch') > 0) {
    return Promise.resolve(json(Object.assign({}, PLAN, {
      quotaMode: 'unlimited', batchDone: 0, batchComplete: false, poolExhausted: false
    })));
  }
  if (path.indexOf('/api/blog/quiz/plans/') === 0 && path.indexOf('/weekly-smart') > 0) {
    if (method === 'POST') {
      if (body && body.enabled !== undefined) { WEEKLY_STATE.enabled = !!body.enabled; }
      if (body && body.weeklyManual !== undefined) { WEEKLY_STATE.manual = !!body.weeklyManual; }
      if (body && body.weeklyQuotas) {
        WEEKLY_STATE.quotas = body.weeklyQuotas.slice();
        WEEKLY_STATE.days = WEEKLY_STATE.days.map(function (d) {
          return Object.assign({}, d, { quota: Number(body.weeklyQuotas[d.weekday] || 0) });
        });
      }
      if (body && body.weeklyWeights) { WEEKLY_STATE.weights = body.weeklyWeights.slice(); }
    }
    const st = Object.assign({}, WEEKLY_STATE);
    if (globalThis.__WEEKLY_LOCKED) {
      st.unlocked = false; st.activeDays = 9; st.requiredDays = 21;
    }
    return Promise.resolve(json(st));
  }
  if (path.indexOf('/api/blog/quiz/plans/') === 0 && path.indexOf('/backpressure') > 0 && method === 'POST') {
    const ratio = Number((body && body.ratio) || 0);
    const dismiss = !!(body && body.dismiss);
    return Promise.resolve(json({
      ok: true, ratio: ratio, consecutiveDays: 3, dismissedAt: 1766000000,
      plan: Object.assign({}, PLAN, {
        dailyNew: dismiss ? PLAN.dailyNew : Math.round(PLAN.dailyNew * ratio),
        dailyReview: dismiss ? PLAN.dailyReview : Math.round(PLAN.dailyReview * ratio),
        backpressure: { consecutiveDays: 3, dismissedAt: 1766000000, active: false }
      })
    }));
  }
  if (path.indexOf('/api/blog/quiz/plans/') === 0 && path.indexOf('/extra-group') > 0) {
    const size = Number(qsParam(path, 'size') || 10);
    const items = [Q1, Q3].slice(0, Math.max(1, Math.min(2, size)));
    return Promise.resolve(json({
      plan: PLAN, reviewCount: 0, newCount: items.length, questions: items,
      hasMore: false, isExtraGroup: true, remainingNew: 0, remainingReview: 0, totalRemaining: 0,
      softOverflow: false, softOverflowAt: -1
    }));
  }
  if (path.indexOf('/api/blog/quiz/plans/') === 0 && path.indexOf('/ramp-restart') > 0 && method === 'POST') {
    if (body && body.cancel) {
      PLAN.rampEnabled = false;
      PLAN.rampEndYmd = '';
      PLAN.rampDailyReviewCap = 0;
      return Promise.resolve(json({ plan: Object.assign({}, PLAN), redistributed: 0 }));
    }
    const days = Number((body && body.days) || 5);
    const cap = Number((body && body.dailyReviewCap) || 10);
    PLAN.rampEnabled = true;
    PLAN.rampDays = days;
    PLAN.rampEndYmd = '2026-12-24';
    PLAN.rampDailyReviewCap = cap;
    return Promise.resolve(json({
      plan: Object.assign({}, PLAN), redistributed: 30,
      perDay: [cap, cap, Math.max(0, 30 - cap * (days - 1))]
    }));
  }
  if (path.indexOf('/api/blog/quiz/plans/') === 0 && path.indexOf('/analytics') > 0) {
    if (globalThis.__ANALYTICS_OVERRIDE) { return Promise.resolve(json(globalThis.__ANALYTICS_OVERRIDE)); }
    const asked = Number(qsParam(path, 'days') || 14);
    if (asked === 30 || asked === 0) {
      const n = asked === 30 ? 30 : 31;
      const trend = [];
      for (let i = 0; i < n; i++) {
        trend.push({
          dayYmd: '2026-11-' + String((i % 28) + 1).padStart(2, '0'),
          label: String((i % 12) + 1).padStart(2, '0') + '/' + String((i % 28) + 1).padStart(2, '0'),
          newDone: (i % 5) + 1, reviewDone: (i % 3) + 1,
          correctDone: (i % 5) + 1, wrongDone: 1, accuracy: 80
        });
      }
      return Promise.resolve(json(Object.assign({}, ANALYTICS, {
        windowDays: n, trend14d: trend,
        hasPreLogHistory: asked === 0, earliestDayYmd: asked === 0 ? '2026-11-01' : ''
      })));
    }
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
    /* ?days= 缺省时宽度由服务层决定（有截止日取剩余天数，否则 60 天）；
       这里照同一条规则回答，三条分支都按这个宽度给满。 */
    const asked = Number(qsParam(path, 'days') || 0);
    const width = asked > 0 ? asked : 60;
    function branch(peak) {
      const out = [];
      for (let i = 0; i < width; i++) {
        out.push({ dayYmd: '2026-12-' + (13 + i), dueCount: Math.max(0, Math.round(peak * (1 + Math.sin(i / 5)) / 2)) });
      }
      return out;
    }
    const items = [];
    for (let i = 0; i < width; i++) { items.push({ dayYmd: '2026-12-' + (13 + i), dueCount: (i % 5) + 1 }); }
    return Promise.resolve(json({
      planId: 'plan-1', days: width, horizonDays: width, overdueCount: 0, items: items,
      /* 冷启动：活跃日不足 14 天，服务端不插值个人曲线，只给三档预设。 */
      inObservationPeriod: true,
      presets: [
        { key: 'easy', label: '轻松', correctRate: 0.8, selected: false },
        { key: 'standard', label: '标准', correctRate: 0.65, selected: true },
        { key: 'stress', label: '承压', correctRate: 0.5, selected: false }
      ],
      branches: { optimistic: branch(3), base: branch(6), stress: branch(11) },
      backpressure: {
        deltaNew: 6, deltaReview: 9, lambda: 1.5, avgNewMs: 42000, avgRevMs: 28000,
        dailyBudgetP50Ms: 1800000, dailyBudgetP75Ms: 2700000,
        reason: '最近 3 个活跃日完课率低于 70%，建议把 6 道新题换成 9 道复习。'
      }
    }));
  }
  if (path.indexOf('/api/blog/quiz/plans/') === 0 && path.indexOf('/quota/apply') > 0) {
    return Promise.resolve(json({
      plan: Object.assign({}, PLAN, { dailyNew: 14, dailyReview: 29, prevQuota: { dailyNew: 20, dailyReview: 20, savedAt: 1700000001 } })
    }));
  }
  if (path.indexOf('/api/blog/quiz/plans/') === 0 && path.indexOf('/quota/undo') > 0) {
    return Promise.resolve(json({
      plan: Object.assign({}, PLAN, { dailyNew: 20, dailyReview: 20, prevQuota: null }),
      undone: true
    }));
  }
  if (path.indexOf('/api/blog/quiz/plans/') === 0 && path.indexOf('/queue') > 0) {
    /* 两个按钮各自只发自己那一堆：?kind=new 只给新题，?kind=review 只给到期复习。
       新学队列带 softOverflow：今日配额已满，最后一套病例一并学完（A3）。 */
    const ex = qsParam(path, 'exclude');
    if (ex) {
      if (globalThis.__QUEUE_NEXT_FAIL) {
        globalThis.__QUEUE_NEXT_FAIL = false;
        return Promise.resolve(errResp(500, 'server boom'));
      }
      const nextItems = globalThis.__QUEUE_NEXT_EMPTY ? [] : (globalThis.__QUEUE_NEXT_QUESTIONS || [Q2]);
      const nextBody = {
        plan: PLAN, reviewCount: 0, newCount: nextItems.length, questions: nextItems,
        hasMore: false, isExtraGroup: false, remainingNew: 0, remainingReview: 0, totalRemaining: 0,
        softOverflow: false, softOverflowAt: -1
      };
      if (globalThis.__HOLD_QUEUE_NEXT) {
        globalThis.__HOLD_QUEUE_NEXT = false;
        return new Promise(function (resolve) {
          globalThis.__RESOLVE_QUEUE_NEXT = function () { resolve(json(nextBody)); };
        });
      }
      return Promise.resolve(json(nextBody));
    }
    if (globalThis.__QUEUE_OVERRIDE) { return Promise.resolve(json(globalThis.__QUEUE_OVERRIDE)); }
    const kind = qsParam(path, 'kind');
    const items = kind === 'review' ? [Q3, Q5, Q6, Q7, Q1] : [Q1];
    const hasMore = !!globalThis.__QUEUE_HAS_MORE;
    const simSkipped = globalThis.__QUEUE_SIM_SKIPPED || null;
    return Promise.resolve(json({
      plan: PLAN, reviewCount: kind === 'review' ? 5 : 0, newCount: kind === 'new' ? 1 : 0,
      /* softOverflowAt 是「从哪一下标起才真的越过定额」：第 1 题不该看到配额已满。 */
      softOverflow: kind === 'new', softOverflowAt: kind === 'new' ? 1 : -1,
      questions: items,
      hasMore: hasMore, isExtraGroup: false,
      remainingNew: hasMore ? 1 : 0, remainingReview: 0, totalRemaining: hasMore ? 1 : 0,
      simDupSkipped: simSkipped || undefined
    }));
  }
  if (path.indexOf('/api/blog/quiz/plans/') === 0 && method === 'DELETE') {
    return Promise.resolve(json({ ok: true }));
  }
  if (path.indexOf('/api/blog/quiz/plans') === 0 && method === 'POST') { return Promise.resolve(json(PLAN)); }
  if (path.indexOf('/api/blog/quiz/plans') === 0) { return Promise.resolve(json({ items: [PLAN] })); }
  if (path.indexOf('/api/blog/quiz/questions/ai-explain') === 0) {
    const qid = method === 'POST'
      ? String((body && body.qid) || '')
      : String(qsParam(path, 'qid') || '');
    const content = qid === 'q12'
      ? 'AI 深度讲解：{{OPT:C}} 耗能，{{OPT:A}} 正确（C错）。'
      : 'AI 深度讲解：{{OPT:A}} 正确（A错）。';
    if (method === 'POST' && path.indexOf('stream=1') >= 0) {
      const frames = [
        'data: ' + JSON.stringify({ type: 'stage', stage: '正在生成讲解…' }) + '\n\n',
        'data: ' + JSON.stringify({ type: 'delta', text: content.slice(0, 10) }) + '\n\n',
        'data: ' + JSON.stringify({ type: 'done', resp: {
          qid: qid, content: content, verified: true, cached: false, model: 'deepseek-chat', createdAt: 1700000003
        } }) + '\n\n'
      ];
      const enc = new TextEncoder();
      return Promise.resolve({
        ok: true, status: 200,
        headers: { get: function (k) { return String(k).toLowerCase() === 'content-type' ? 'text/event-stream; charset=utf-8' : ''; } },
        body: {
          getReader: function () {
            let fi = 0;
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
    if (globalThis.__AI_EXPLAIN_MISS) {
      return Promise.resolve(json({ qid: qid, cached: false }));
    }
    return Promise.resolve(json({
      qid: qid, content: content, verified: true, cached: true, model: 'deepseek-chat', createdAt: 1700000003
    }));
  }
  if (path.indexOf('/api/blog/quiz/questions/ai-diagnosis') === 0) {
    /* 第二层 AI：按 attemptId 缓存，命中即回同一份正文。
       这次作答是「二选一惜败」——读者排掉了其余所有干扰项，只在最后两项之间失手。 */
    /* 两道题各给一份自己的「二选一惜败」：1v1 对比卡要能印出读者真看到的那一行字。 */
    const stuck = String((body && body.stuckPoint) || '').trim();
    const miss = (body && body.qid) === 'q1'
      ? { confusedChoice: 'B', correctChoice: 'A', content: '你把牙本质排到了最后才划掉，混淆点在于牙冠表层与深层的组织学层次。' }
      : ((body && body.qid) === 'q12'
        /* q12 的正文用 {{OPT:C}} 占位符：后端只存原卷字母，前端必须按当前画面换算。
           最后那个半截 {{OPT: 永远不应出现在 DOM 里。 */
        ? { confusedChoice: 'C', correctChoice: 'A',
          /* 末尾一张没有空行收尾的 GFM 表格：#5.4 要求流式 done 后也能完整渲染，
             而不是把最后一行留在未闭合的尾部里。 */
          content: '你把 {{OPT:C}} 当成了耗能的那一项，真正的答案是 {{OPT:A}}。\n\n| 选项 | 含义 |\n| --- | --- |\n| A | 牙釉质 |\n| C | 耗能项 |' }
        : { confusedChoice: 'C', correctChoice: 'B', content: '根据你划掉 C、D 的轨迹，推测混淆点在于载体蛋白与通道蛋白的分工。' });
    const diag = {
      qid: body && body.qid,
      attemptId: body && body.attemptId,
      content: stuck ? ('结合卡点：' + stuck + '；' + miss.content) : miss.content,
      model: 'deepseek-chat',
      cached: false,
      createdAt: 1700000002,
      features: (body && body.qid) === 'q12'
        ? ['结论落在 {{OPT:C}}', '二选一惜败']
        : ['提交时正确选项仍被划掉', '二选一惜败'],
      isTwoChoiceMiss: true,
      confusedChoice: miss.confusedChoice,
      correctChoice: miss.correctChoice
    };
    if (method === 'POST' && path.indexOf('stream=1') >= 0) {
      const frames = [
        'data: ' + JSON.stringify({ type: 'stage', stage: '提取本次作答轨迹…' }) + '\n\n',
        'data: ' + JSON.stringify({ type: 'thinking', text: '读者先划掉了 C 与 D，再选了 A。', thoughtChars: 18 }) + '\n\n',
        'data: ' + JSON.stringify({ type: 'delta', text: '混淆点在于载体蛋白与通道蛋白的分工。' }) + '\n\n',
        'data: ' + JSON.stringify({ type: 'done', diag: diag }) + '\n\n'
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
    return Promise.resolve(json(diag));
  }
  if (path.indexOf('/api/blog/quiz/questions/') === 0 && path.indexOf('/related-notes') > 0) {
    return Promise.resolve(json({ items: SEARCH_ITEMS }));
  }
  if (path.indexOf('/api/blog/quiz/feedback') === 0) {
    if (method === 'POST') {
      const item = {
        id: ++FB_SEQ, qid: (body && body.qid) || '', bankId: (body && body.bankId) || '',
        category: (body && body.category) || 'other', detail: (body && body.detail) || '',
        stemSnap: '牙冠最外层的组织是？', optionsSnap: '', answerSnap: '',
        status: 'open', resolvedBy: '', resolvedNote: '', createdAt: 1766000000, updatedAt: 1766000000
      };
      FB_STORE.push(item);
      return Promise.resolve(json(item));
    }
    if (method === 'PATCH') {
      const id = Number((path.split('/feedback/')[1] || '').split('?')[0]);
      const hit = FB_STORE.filter(function (x) { return Number(x.id) === id; })[0];
      if (hit) {
        if (body && body.status) { hit.status = String(body.status); }
        if (body && body.resolvedNote !== undefined) { hit.resolvedNote = String(body.resolvedNote); }
        hit.updatedAt = 1766000001;
      }
      return Promise.resolve(json(hit || { ok: true }));
    }
    const openCount = FB_STORE.filter(function (x) { return x.status === 'open'; }).length;
    return Promise.resolve(json({ items: FB_STORE.slice(), total: FB_STORE.length, openCount: openCount }));
  }
  if (path.indexOf('/api/blog/quiz/annotations') === 0) {
    if (method === 'POST') {
      const item = Object.assign({}, body, { id: ++ANN_SEQ, createdAt: 1766000000, updatedAt: 1766000000 });
      ANN_STORE.push(item);
      if (globalThis.__HOLD_ANN_POST) {
        globalThis.__HOLD_ANN_POST = false;
        return new Promise(function (resolve) {
          globalThis.__RESOLVE_ANN_POST = function () { resolve(json(item)); };
        });
      }
      return Promise.resolve(json(item));
    }
    if (method === 'PATCH') {
      const id = Number((path.split('/annotations/')[1] || '').split('?')[0]);
      const hit = ANN_STORE.filter(function (x) { return Number(x.id) === id; })[0];
      if (hit && body) {
        if (body.note !== undefined) { hit.note = String(body.note); }
        if (body.color !== undefined) { hit.color = String(body.color); }
        hit.updatedAt = 1766000001;
      }
      return Promise.resolve(json(hit || { ok: true }));
    }
    if (method === 'DELETE') {
      const id = Number((path.split('/annotations/')[1] || '').split('?')[0]);
      for (let i = ANN_STORE.length - 1; i >= 0; i--) {
        if (Number(ANN_STORE[i].id) === id) { ANN_STORE.splice(i, 1); }
      }
      return Promise.resolve(json({ ok: true }));
    }
    const qids = (qsParam(path, 'qids') || '').split(',').filter(Boolean);
    const gks = (qsParam(path, 'groupKeys') || '').split(',').filter(Boolean);
    let items = ANN_STORE.slice();
    if (qids.length || gks.length) {
      items = items.filter(function (it) {
        return (it.qid && qids.indexOf(it.qid) >= 0) || (it.groupKey && gks.indexOf(it.groupKey) >= 0);
      });
    }
    return Promise.resolve(json({ anchorKey: '', items: items }));
  }
  if (path.indexOf('/api/blog/quiz/questions/facets') === 0) {
    const mode = qsParam(path, 'mode') || 'search';
    const bank = qsParam(path, 'bank') || '';
    const subjectId = qsParam(path, 'subject_id') || '';
    const chapterId = qsParam(path, 'chapter_id') || '';
    let subjects = [
      { id: '63', title: '口腔颌面外科学', count: mode === 'wrong' ? 12 : 3 },
      { id: 'F11', title: '医学细胞生物学', count: 4 }
    ];
    let chapters = [
      { id: '63001', title: '一、绪论', count: 2 },
      { id: 'F111', title: '第一章 绪论', count: 3 }
    ];
    let types = [
      { qMode: 1, typeStr: '单选题', count: 2 },
      { qMode: 2, typeStr: '多选题', count: 1 },
      { qMode: 4, typeStr: '名词解释', count: 1 }
    ];
    if (bank === 'final') {
      subjects = [{ id: 'F11', title: '医学细胞生物学', count: 4 }];
      chapters = [{ id: 'F111', title: '第一章 绪论', count: 3 }, { id: 'F112', title: '第二章 细胞膜', count: 1 }];
      types = [{ qMode: 1, typeStr: '单选题', count: 3 }, { qMode: 1, typeStr: 'A3/A4型题', count: 1 }];
    }
    if (chapterId === 'F111') {
      chapters = [{ id: 'F111', title: '第一章 绪论', count: 3 }];
      types = [{ qMode: 1, typeStr: 'A3/A4型题', count: 2 }, { qMode: 1, typeStr: 'A2型题', count: 1 }];
    }
    if (subjectId && !chapterId) {
      chapters = chapters.filter(function (c) { return c.id.indexOf(subjectId) === 0; });
    }
    return Promise.resolve(json({ subjects: subjects, chapters: chapters, types: types }));
  }
  if (path.indexOf('/api/blog/quiz/questions') === 0) {
    const mode = qsParam(path, 'mode');
    const status = qsParam(path, 'status');
    const qmodes = qsParam(path, 'q_modes');
    let items = [Q1, Q2, Q3, Q4];
    /* 章节 final/F111 专门给三条 A3/A4 形状：带病例、丢病例、A2 单题。
       final/F112 给两道 4 选项单选题：选项排除（M11/A2）只在这种题上开启。 */
    if (qsParam(path, 'scope_key') === 'chapter:final:F111') { items = [Q5, Q6, Q7]; }
    if (qsParam(path, 'scope_key') === 'chapter:final:F112') { items = [Q8, Q9, Q11, Q12]; }
    /* 病例分析章只有两道主观题：验证「掌握 260ms 必跳 + 返回上一题再点一次取消」。 */
    if (qsParam(path, 'scope_key') === 'chapter:assistant:302022-4015') { items = [Q10, Q4]; }
    if (mode === 'search' && qsParam(path, 'q') === '私有题') {
      items = [Object.assign({}, Q1, {
        qid: 'c_priv:1', bankKey: 'c_priv', bankName: '私有题库', stem: '私有自定义题库里的题？'
      })];
    }
    if (mode === 'search' && qsParam(path, 'q') === '映射题') {
      items = [Q13];
    }
    if (status === 'high_freq') { items = [Q1]; }
    else if (status === 'markeddup') {
      items = [Object.assign({}, Q1, {
        isDup: 1,
        userState: Object.assign({}, Q1.userState, { isDup: 1 })
      })];
    }
    else if (mode === 'wrong') { items = WRONG_BIG; }
    else if (mode === 'favorite') {
      items = [Object.assign({}, Q1, {
        userState: Object.assign({}, Q1.userState, { isFavorite: true })
      })];
    }
    else if (qmodes === '2') { items = [Q2]; }
    else if (qmodes === '4') { items = [Q4]; }
    const chapterId = qsParam(path, 'chapter_id');
    if (chapterId === 'F111') { items = [Q5, Q6, Q7]; }
    if (chapterId === 'F112') { items = [Q8, Q9, Q11, Q12]; }
    if (chapterId === '63001') { items = [Q1, Q2]; }
    const limit = Number(qsParam(path, 'limit') || 50);
    const offset = Number(qsParam(path, 'offset') || 0);
    if (mode === 'wrong') {
      const total = items.length;
      const slice = items.slice(offset, offset + limit);
      const totalPages = Math.max(1, Math.ceil(total / limit));
      return Promise.resolve(json({
        total: total, offset: offset, limit: limit, page: Math.floor(offset / limit) + 1,
        pageSize: limit, totalPages: totalPages, hasMore: offset + slice.length < total,
        snapshotAt: 1766000000, checkpointQid: '', checkpointIndex: 0, questions: slice
      }));
    }
    return Promise.resolve(json({
      total: items.length, offset: offset, limit: limit, page: 1, pageSize: limit,
      totalPages: Math.max(1, Math.ceil(items.length / limit)), hasMore: false, snapshotAt: 1766000000,
      checkpointQid: '', checkpointIndex: 0, questions: items
    }));
  }
  if (path.indexOf('/api/blog/quiz/answer/retract') === 0) {
    /* 撤回（#12 + Ops-1）：reason 为 misclick（点错行）或 undo_learned（误按已会）。
       服务端把这一次判定退回去，并告诉前端这道题是否还在错题本里。
       首次答错留下的零稳定度卡片会被删掉，因此 restoredSrs 回 null。 */
    return Promise.resolve(json({
      ok: true,
      qid: body && body.qid,
      reverted: true,
      reason: (body && body.reason) || 'misclick',
      restoredUserState: {
        qid: body && body.qid, status: 0, lastChoice: '', lastCorrect: false,
        attemptCount: 0, wrongCount: 0, streakCorrect: 0, isWrongBook: false,
        isFavorite: false, noteText: '', updatedAt: 2
      },
      restoredSrs: null,
      dailyStats: { dayYmd: '2026-12-11', planId: 'plan-1', planTodayUniqueDone: 4, profileTodayUniqueDone: 6, planTodayDone: 4, profileTodayDone: 7 }
    }));
  }
  if (path.indexOf('/api/blog/quiz/answer') === 0) {
    const q = body && body.qid;
    const chosen = (body && body.choice) || '';
    if (body && body.action === 'learned') {
      const resp = answerResp(q, true, 'A');
      resp.userState.status = 4;
      resp.srs = { qid: q, state: 4, stability: 999, difficulty: 1, reps: 5, lapses: 0, dueAt: 0, lastReviewAt: 1, nextLabel: '已掌握，不再推送', explain: [] };
      resp.dailyStats = { dayYmd: '2026-12-11', planId: 'plan-1', planTodayUniqueDone: 5, profileTodayUniqueDone: 7, planTodayDone: 5, profileTodayDone: 8 };
      if (globalThis.__FAIL_LEARNED) {
        globalThis.__FAIL_LEARNED = false;
        return Promise.resolve(errResp(500, 'learn fail'));
      }
      if (globalThis.__HOLD_LEARNED) {
        globalThis.__HOLD_LEARNED = false;
        return new Promise(function (resolve) {
          globalThis.__RESOLVE_LEARNED = function () { resolve(json(resp)); };
        });
      }
      return Promise.resolve(json(resp));
    }
    if (globalThis.__FLASHBACK_CAP && body && body.isFlashback) {
      globalThis.__FLASHBACK_CAP = false;
      return Promise.resolve(json({
        qid: q, flashbackCapReached: true, correct: false,
        srs: { qid: q, state: 2, stability: 2, difficulty: 5, reps: 2, lapses: 0, dueAt: 9999999999, lastReviewAt: 1, nextLabel: '明天复习', dayReps: 6, dayStreak: 0, flashbackSeq: 6, explain: [] },
        dailyStats: { dayYmd: '2026-12-11', planId: 'plan-1', planTodayUniqueDone: 3, profileTodayUniqueDone: 5, planTodayDone: 3, profileTodayDone: 6 }
      }));
    }
    const answer = q === 'q1' ? 'A' : q === 'q2' ? 'AB' : q === 'q3' ? 'B' : q === 'q8' ? 'A' : q === 'q9' ? 'B' : '';
    const correct = q === 'q4' ? Number(body.rating) >= 3 : chosen.toUpperCase() === answer;
    if (globalThis.__HOLD_NEXT_ANSWER) {
      globalThis.__HOLD_NEXT_ANSWER = false;
      return new Promise(function (resolve) {
        globalThis.__RESOLVE_HELD_ANSWER = function () { resolve(json(answerResp(q, correct, answer))); };
      });
    }
    const resp = answerResp(q, correct, answer);
    if (globalThis.__QUICK_SLASH && correct) { resp.quickSlashed = true; }
    return Promise.resolve(json(resp));
  }
  if (path.indexOf('/api/blog/quiz/meta') === 0) {
    const isDup = body && body.simDupAllow ? -1
      : (body && body.isDup !== undefined ? (body.isDup ? 1 : 0) : 0);
    return Promise.resolve(json({
      qid: body && body.qid, status: 0, lastChoice: '', lastCorrect: false, attemptCount: 0,
      wrongCount: 0, streakCorrect: 0, isWrongBook: !!(body && body.isWrongBook), isDup: isDup,
      isFavorite: !!(body && body.isFavorite), noteText: (body && body.noteText) || '', updatedAt: 1
    }));
  }
  if (path.indexOf('/api/blog/quiz/srs/') === 0 && method === 'GET') {
    /* 单题轨迹：服务端已在 Go 侧按 dayYmd 折叠同日回闪，这里照它的结构回答。 */
    return Promise.resolve(json({
      card: { qid: 'q1', state: 2, stability: 6.2, difficulty: 4.1, reps: 3, lapses: 1, dueAt: 9999999999, lastReviewAt: 1700100000, nextLabel: '6 天后复习' },
      currentR: 0.82,
      cleanStreak: 2,
      graduatedReason: '',
      firstWrongAt: 1700000000,
      firstWrongGrade: 2,
      flashbackCount: 3,
      logs: [
        {
          id: 'l1', at: 1700000000, dayYmd: '2026-11-14', source: 'review', grade: 3, isFlashback: false,
          stateBefore: 1, stabilityBefore: 1, stabilityAfter: 2.4, intervalBefore: 0, intervalAfter: 2,
          elapsedMs: 12000, flags: '', algoVer: 2,
          flashbacks: [
            { id: 'l1f', at: 1700000120, dayYmd: '2026-11-14', source: 'flashback', grade: 4, isFlashback: true, stabilityBefore: 2.4, stabilityAfter: 3.1, intervalAfter: 3, elapsedMs: 9000 }
          ]
        },
        {
          id: 'l2', at: 1700100000, dayYmd: '2026-11-15', source: 'review', grade: 4, isFlashback: false,
          stateBefore: 2, stabilityBefore: 3.1, stabilityAfter: 6.2, intervalBefore: 3, intervalAfter: 6,
          elapsedMs: 8000, flags: '', algoVer: 2
        }
      ]
    }));
  }
  if (path.indexOf('/api/blog/quiz/srs/adjust') === 0) {
    const rating = body && Number(body.rating);
    const factors = ['保持率 R 0.90', '难度 D 6.5', 'S 稳定 0.5 天'];
    if (body && body.action === 'unmaster') {
      /* 主观题撤回：后端把卡片退回待自评（零稳定度，unmasteredToPending）；
         客观题只是回到普通复习卡，卡片还在。 */
      const subjective = body.qid === 'q4' || body.qid === 'q10';
      return Promise.resolve(json(subjective
        ? { qid: body.qid, state: 0, stability: 0, difficulty: 5, reps: 0, lapses: 0, dueAt: 0,
          lastReviewAt: 1, nextLabel: '待自评', unmasteredToPending: true, explain: [] }
        : { qid: body.qid, state: 2, stability: 4, difficulty: 3.2, reps: 2, lapses: 0,
          dueAt: 9999999999, lastReviewAt: 1, nextLabel: '4 天后复习', explain: factors }));
    }
    if (rating === 5) {
      return Promise.resolve(json({ qid: body && body.qid, state: 4, stability: 999, difficulty: 1, reps: 5, lapses: 0, dueAt: 0, lastReviewAt: 1, nextLabel: '已掌握，不再推送', explain: factors }));
    }
    if (rating === 2) {
      return Promise.resolve(json({ qid: body && body.qid, state: 2, stability: 0.5, difficulty: 6.5, reps: 1, lapses: 0, dueAt: 9999999999, lastReviewAt: 1, nextLabel: '明天复习', explain: factors }));
    }
    return Promise.resolve(json({ qid: body && body.qid, state: 2, stability: 4, difficulty: 3.2, reps: 2, lapses: 0, dueAt: 9999999999, lastReviewAt: 1, nextLabel: '4 天后复习', explain: factors }));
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
  if (path.indexOf('/api/blog/quiz/custom-banks/preview') === 0) {
    /* FormData 与 JSON 两条路都认：文件是二进制，只能原样上传。 */
    const fd = (typeof FormData !== 'undefined' && body instanceof FormData) ? body : null;
    const source = fd ? String(fd.get('source') || '') : String((body && body.source) || '');
    const code = fd ? '' : String((body && body.fojiaoCode) || '');
    const fileName = fd ? String((fd.get('file') && fd.get('file').name) || '') : '';
    const over = code === 'OVERLIMIT';
    const fromFile = source === 'file';
    return Promise.resolve(json({
      previewToken: over ? 'tok-over' : 'tok-1',
      detectedFormat: over ? '佛脚题库' : (fromFile ? 'CSV' : 'JSON'),
      suggestedName: over ? '超大题库' : (fromFile ? (fileName || '我的题库') : '佛脚 · 口腔内科 300 题'),
      sourceType: source,
      sourceRef: code || fileName,
      totalParsed: 62, validCount: 60, skippedCount: 2,
      warnings: ['第 3 题缺少题干', '第 9 题答案字母超出选项范围'],
      typeBreakdown: [
        { qMode: 1, typeStr: '单选题', count: 40 },
        { qMode: 2, typeStr: '多选题', count: 12 },
        { qMode: 4, typeStr: '名词解释', count: 8 }
      ],
      samples: [Q1, Q2, Q4],
      quota: { used: 1200, limit: 50000, remaining: 48800 },
      wouldExceed: over
    }));
  }
  if (path.indexOf('/api/blog/quiz/custom-banks/import') === 0) {
    const bank = {
      bankKey: 'mine', name: '佛脚 · 口腔内科 300 题', subjectLabel: '学科', chapterLabel: '章节',
      questionCount: 60, doneCount: 0, correctCount: 0, wrongCount: 0,
      isCustom: true, sourceType: 'fojiao', sourceRef: 'xVoFBRYx'
    };
    if (!BOOT.banks.some(function (b) { return b.bankKey === 'mine'; })) { BOOT.banks.push(bank); }
    BOOT.customBankQuota = { used: 1260, limit: 50000, remaining: 48740 };
    return Promise.resolve(json({
      bank: bank, importedCount: 60,
      quota: { used: 1260, limit: 50000, remaining: 48740 }
    }));
  }
  if (path.indexOf('/api/blog/quiz/custom-banks/') === 0 && method === 'PATCH') {
    /* 改名只换名字：题目、额度与做题记录都不动，所以这里也只改 BOOT 里那一项。 */
    const key = decodeURIComponent((path.split('/custom-banks/')[1] || '').split('?')[0]);
    const nextName = String((body && body.name) || '');
    BOOT.banks = BOOT.banks.map(function (b) {
      return b.bankKey === key ? Object.assign({}, b, { name: nextName }) : b;
    });
    const bank = BOOT.banks.filter(function (b) { return b.bankKey === key; })[0] || null;
    return Promise.resolve(json({ bank: bank }));
  }
  if (path.indexOf('/api/blog/quiz/custom-banks/') === 0 && method === 'DELETE') {
    const key = decodeURIComponent((path.split('/custom-banks/')[1] || '').split('?')[0]);
    BOOT.banks = BOOT.banks.filter(function (b) { return b.bankKey !== key; });
    BOOT.customBankQuota = { used: 1200, limit: 50000, remaining: 48800 };
    return Promise.resolve(json({ deletedBankKey: key, freedCount: 60, quota: BOOT.customBankQuota }));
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
function lastExactReq(exactPath) {
  for (let i = REQUESTS.length - 1; i >= 0; i--) {
    const p = String(REQUESTS[i].path || '').split('?')[0];
    if (p === exactPath) { return REQUESTS[i]; }
  }
  return null;
}
function count(sel) { return all(sel).length; }
/* rawHtml 把垫片里所有「用 innerHTML 写进去的标记」拼起来。
   垫片不解析 HTML（innerHTML 只是一个字符串），因此由 innerHTML 生成的
   <mark class="qz-mapped-ref"> 只能用字符串断言，不能用 querySelector。 */
function rawHtml() {
  const out = [];
  (function walk(n) {
    if (n._html) { out.push(n._html); }
    (n.children || []).forEach(walk);
  })(doc.body);
  return out.join('\n');
}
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
/* expand 只在折叠状态下点一次：章节树会被多次重画，盲目 click 会把已经展开的节点收起来。 */
function expand(node) {
  if (!node) { assert(false, 'expand target exists'); return; }
  if (node.getAttribute('aria-expanded') === 'false') { node.click(); }
}

/* ── 选项排列的固定种子 ────────────────────────────────────────────────
   sessionSeed 由 Date.now() 与 Math.random() 拼成。把它俩固定下来，
   垫片就能算出「这一场会话里第 i 行显示哪个字母」，于是「乱序后的字母换算」
   可以断言到具体字母，而不是「大概洗过了」。 */
const REAL_NOW = Date.now;
const REAL_RANDOM = Math.random;
const FIXED_NOW = 1766000000001;
const FIXED_RANDOM = 0.123456789;
const FIXED_SEED = String(FIXED_NOW) + '-' + String(FIXED_RANDOM).slice(2, 10);

function freezeSeed() {
  Date.now = function () { return FIXED_NOW; };
  Math.random = function () { return FIXED_RANDOM; };
}
function thawSeed() {
  Date.now = REAL_NOW;
  Math.random = REAL_RANDOM;
}

function fnv1a(str) {
  let h = 0x811c9dc5;
  const s = String(str == null ? '' : str);
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = (h + ((h << 1) + (h << 4) + (h << 7) + (h << 8) + (h << 24))) >>> 0;
  }
  return h >>> 0;
}

/* permOrder 复刻脚本里的洗牌：返回「第 i 行显示的是第 idx[i] 个原始选项」。 */
function permOrder(permKey, round, n) {
  const idx = [];
  for (let i = 0; i < n; i++) { idx.push(i); }
  let state = fnv1a(permKey + '|' + FIXED_SEED + '|' + round) || 1;
  for (let j = n - 1; j > 0; j--) {
    state = (state * 1664525 + 1013904223) >>> 0;
    const k = state % (j + 1);
    const t = idx[j];
    idx[j] = idx[k];
    idx[k] = t;
  }
  return idx;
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
  eq(count('.qz-tab'), 7, 'the portal bottom nav has 7 text items');
  assert(all('.qz-tab')[0].textContent.indexOf('章节刷题') >= 0, '章节刷题 is the first bottom nav item');
  eq(all('.qz-tab')[6].textContent, '题库管理', '题库管理 is the 7th bottom nav item');
  assert(byText('.qz-tab', '计划刷题').length === 0, '计划刷题 is no longer a secondary tab');
  (function () {
    var newBtn = one('.qz-cta-b.is-new');
    var revBtn = one('.qz-cta-b.is-review');
    assert(newBtn && newBtn.textContent.indexOf('开始新学') >= 0, 'the plan portal renders 开始新学');
    assert(newBtn && newBtn.textContent.indexOf('含整套病例会一并学完') >= 0,
      'the new-question key says a whole case cluster is finished in one go');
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
  clickText('.qz-btn', '下一题'); await flush(4);
  assert(count('.qz-qwrap.is-leaving') === 1, 'switching question marks old card as is-leaving for crossfade');
  await wait(210);
  assert(count('.qz-qwrap.is-leaving') === 0, 'leaving question card is cleaned up after crossfade');
  assert(byText('.qz-case-hint', '未含共用病例前缀').length === 0,
    'an A3/A4 question whose export lost the shared case no longer shows the stale hint');
  assert(byText('.qz-case', '共用病例').length === 0,
    'no shared-case block is rendered when the question has no group');
  clickText('.qz-btn', '下一题'); await wait(210);
  assert(byText('.qz-case-hint', '未含共用病例前缀').length === 0,
    'an A2 question never shows the A3/A4 hint');

  /* 底栏不再有「问 AI」与「查看 AI 解析（已有）」：第二层 AI 是唯一入口，
     而它在未作答与干净答对时都不出现。 */
  assert(byText('.qz-btn', '问 AI').length === 0, 'the retired 问 AI key is gone from the bottom bar');
  assert(byText('.qz-btn', '查看 AI 解析（已有）').length === 0, 'the retired cached-explain key is gone');
  assert(one('.qz-diag-bar-btn') === null, 'an unanswered question offers no 错因分析 entry');
  assert(one('#qz-diag') === null, 'the card carries no second diagnosis entry');
  assert(one('#qz-ask') === null, 'the diagnosis drawer is not created before anyone asks for it');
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
  assert(text().indexOf('首次答对延后复习') >= 0, 'the plan editor renders skipTomorrowOnFirstRight toggle');
  assert(one('#qz-skip-tomorrow') && one('#qz-skip-tomorrow').checked === true,
    'new plan defaults skipTomorrowOnFirstRight to true');
  /* 范围树拆分测试：勾 L1 再反选一个 L3 叶子；整库反选单章；整学科反选单章 */
  eq(count('.qz-tree-group'), 6, 'the scope tree renders all 6 banks');
  assert(all('.qz-tree-row.is-bank').every(function (r) {
    return r.querySelector('.qz-caret').getAttribute('aria-expanded') === 'false';
  }), 'every bank starts collapsed in new plan');
  /* 折叠态勾选父节点：不创建子节点 DOM，但提交范围必须准确无遗漏。 */
  (function () {
    all('.qz-tree-row.is-bank')[0].querySelector('.qz-tree-t').click();
  })();
  await flush(8);
  await wait(250);
  (function () {
    var est = lastReq('/plans/estimate');
    eq((est.body.scope.banks || []).join(','), 'final',
      'checking a collapsed bank parent submits its bank scope without expanding');
    eq(count('.qz-tree-row.is-l2'), 0, 'collapsed bank creates no child row DOM');
    var bankRow = all('.qz-tree-row.is-bank')[0];
    eq(bankRow.querySelector('input').checked, true, 'collapsed bank checkbox reflects whole-bank selection');
    bankRow.querySelector('.qz-tree-t').click();
  })();
  await flush(8);
  await wait(250);
  (function () {
    var est = lastReq('/plans/estimate');
    eq((est.body.scope.banks || []).length, 0, 'unchecking the collapsed bank clears its scope');
    eq(count('.qz-tree-row.is-l2'), 0, 'collapsed bank still has no child row DOM');
  })();
  all('.qz-tree-row.is-bank')[0].querySelector('.qz-caret').click(); await flush(2);
  (function () {
    var cb = all('.qz-tree-group')[0].querySelector('.qz-tree-row.is-l2').querySelector('input');
    cb.checked = true;
    cb.dispatch('change', { target: cb });
  })();
  await flush(8);
  await wait(250);
  (function () {
    var est = lastReq('/plans/estimate');
    eq(est.body.scope.banks.length, 0, 'a partial selection keeps scope.banks empty');
    eq(est.body.scope.subjects.join(','), 'F1', 'the L1 node id lands in scope.subjects');
    eq(all('.qz-tree-row.is-bank')[0].querySelector('input').indeterminate, true,
      'the bank shows a half tick while a descendant is checked');
  })();
  all('.qz-tree-group')[0].querySelector('.qz-tree-row.is-l2').querySelector('.qz-caret').click(); await flush(2);
  (function () {
    var l3 = all('.qz-tree-group')[0].querySelectorAll('.qz-tree-row.is-l3').filter(function (r) {
      return r.textContent.indexOf('医学细胞生物学') >= 0;
    })[0];
    if (l3) { l3.querySelector('.qz-caret').click(); }
  })();
  await flush(2);
  (function () {
    var leaf = all('.qz-tree-row.is-l4').filter(function (r) {
      return r.textContent.indexOf('第二章 细胞膜') >= 0;
    })[0];
    var cb = leaf.querySelector('input');
    cb.checked = false;
    cb.dispatch('change', { target: cb });
  })();
  await flush(8);
  await wait(250);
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
  all('.qz-tree-row.is-bank')[1].querySelector('.qz-caret').click();
  await flush(2);
  var subjectRow = all('.qz-tree-group')[1].querySelector('.qz-tree-row.is-l2');
  var subjectCb = subjectRow.querySelector('input');
  subjectCb.checked = true;
  subjectCb.dispatch('change', { target: subjectCb }); await flush(6);
  await wait(250);
  var estReq = lastReq('/plans/estimate');
  assert(estReq && estReq.body && estReq.body.scope, 'the plan editor re-estimated after a tick');
  assert(estReq.body.scope.banks.length === 0, 'a partial subject selection keeps scope.banks empty');
  assert(estReq.body.scope.subjects.length === 1 && estReq.body.scope.subjects[0] === '63',
    'the subject node id is what the estimate receives');
  assert(estReq.body.scope.chapters.length === 0, 'a whole subject clears its explicit chapters');
  all('.qz-input')[0].value = '测试新计划';
  clickText('.qz-btn', '创建计划'); await flush(10);
  (function () {
    var saveReq = lastExactReq('/api/blog/quiz/plans');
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

  /* ── 5.5 M9 计划设置：取题模式 / 微块大小 / 复习聚合 / 科目顺序 / 截止日 ── */
  one('.qz-planpick').click(); await flush(6);
  clickText('.qz-btn', '编辑当前计划'); await flush(12);
  (function () {
    assert(byText('.qz-pill', '均衡推进')[0].classList.contains('is-on'),
      'the editor echoes scheduleMode balanced');
    assert(byText('.qz-pill', '自定义顺序')[0] !== undefined, 'the editor offers the custom order mode');
    var batch = byText('.qz-field', '微块大小')[0].querySelector('.qz-input');
    assert(batch !== null, 'the editor renders the micro-batch size field');
    eq(batch.value, '10', 'batchSize is echoed as 10');
    eq(batch.min, '5', 'the micro-batch field is clamped from 5');
    eq(batch.max, '100', 'the micro-batch field is clamped to 100');
    assert(byText('.qz-pill', '按科分组')[0].classList.contains('is-on'),
      'the editor echoes reviewInterleave grouped');
    var dl = one('#qz-deadline');
    assert(dl !== null && dl.value === '', 'a plan without a deadline leaves the date picker empty');
    assert(one('#qz-subj-order') !== null, 'the subject-order list exists');
    eq(count('.qz-subj-row'), 0, 'the order list is not rendered while the mode is balanced');
    assert(one('#qz-subj-preset').hidden === false,
      'a subject plan offers the basic-to-clinic preset');
    assert(one('#qz-subj-order').parentNode.hidden === true,
      'the order list stays folded while the mode is balanced');
  })();
  clickText('.qz-pill', '自定义顺序'); await flush(4);
  assert(one('#qz-subj-order').parentNode.hidden === false,
    'choosing 自定义顺序 unfolds the order list');
  (function () {
    eq(count('.qz-subj-row'), 1, 'the order list holds the one subject the plan already has');
    assert(one('.qz-subj-row').textContent.indexOf('口腔颌面外科学') >= 0,
      'the order list names the subject from the directory, not from a hardcoded table');
  })();
  /* 再勾一个学科：清单必须跟着范围走，而且新来的排在末尾。 */
  expand(all('.qz-tree-row.is-bank')[0].querySelector('.qz-caret')); await flush(4);
  (function () {
    var cb = all('.qz-tree-group')[0].querySelector('.qz-tree-row.is-l2').querySelector('input');
    cb.checked = true;
    cb.dispatch('change', { target: cb });
  })();
  await flush(8);
  eq(count('.qz-subj-row'), 3, 'ticking a 3-layer container node expands its finest subjects into the order list');
  (function () {
    all('.qz-subj-row')[0].querySelectorAll('.qz-subj-btn')[1].click();
  })();
  await flush(4);
  assert(all('.qz-subj-row')[0].textContent.indexOf('医学细胞生物学') >= 0,
    '下移 moves the first subject behind the expanded subject');
  (function () {
    all('.qz-subj-row')[1].querySelectorAll('.qz-subj-btn')[0].click();
  })();
  await flush(4);
  assert(all('.qz-subj-row')[0].textContent.indexOf('口腔颌面外科学') >= 0,
    '上移 puts it back in front');
  clickText('.qz-btn', '按基础到临床预设排序'); await flush(4);
  assert(all('.qz-subj-row')[0].textContent.indexOf('口腔解剖生理学') >= 0 &&
    all('.qz-subj-row')[1].textContent.indexOf('医学细胞生物学') >= 0,
    'the preset ranks the expanded basic subjects ahead of the clinical one');
  /* 院校真题库：按院校列表展示，不给「基础→临床」这个按钮，也不做映射。 */
  expand(all('.qz-tree-row.is-bank')[2].querySelector('.qz-caret')); await flush(4);
  (function () {
    var cb = all('.qz-tree-group')[2].querySelector('.qz-tree-row.is-l2').querySelector('input');
    cb.checked = true;
    cb.dispatch('change', { target: cb });
  })();
  await flush(8);
  assert(byText('.qz-subj-row', '安徽医科大学').length === 1,
    'the school bank is listed as a school, not as a subject');
  assert(one('#qz-subj-preset').hidden === true,
    'a school-bank plan hides the basic-to-clinic preset');
  assert(text().indexOf('院校真题库按院校列表排序') >= 0,
    'the editor explains why the preset is absent');
  (function () {
    var cb = all('.qz-tree-group')[2].querySelector('.qz-tree-row.is-l2').querySelector('input');
    cb.checked = false;
    cb.dispatch('change', { target: cb });
  })();
  await flush(8);
  await wait(250);
  assert(one('#qz-subj-preset').hidden === false, 'the preset comes back once the school bank is gone');
  (function () {
    var batch = byText('.qz-field', '微块大小')[0].querySelector('.qz-input');
    batch.value = '25';
    batch.dispatch('input', { target: batch });
  })();
  clickText('.qz-pill', '跨科全混'); await flush(2);
  (function () {
    var dl = one('#qz-deadline');
    dl.value = '2027-06-07';
    dl.dispatch('change', { target: dl });
  })();
  await flush(2);
  clickText('.qz-btn', '保存修改'); await flush(12);
  (function () {
    var req = lastExactReq('/api/blog/quiz/plans');
    assert(req && req.method === 'POST', 'saving the plan POSTs /plans');
    eq(req.body.scheduleMode, 'custom', 'the plan saves scheduleMode custom');
    eq(req.body.batchSize, 25, 'the plan saves the micro-batch size');
    eq(req.body.reviewInterleave, 'full_mix', 'the plan saves the review interleave');
    eq(req.body.subjectOrder.join(','), 'F12,F11,63', 'the plan saves the ordered active subset');
    eq(req.body.deadlineAt, Math.floor(new Date('2027-06-07T00:00:00').getTime() / 1000),
      'the date picker is converted to Unix seconds');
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
  assert(one('.qz-beh-strip').textContent.indexOf('点错/看错 3') >= 0,
    'the behaviour strip prints the misclick reverts once they exist');
  assert(text().indexOf('总掌握率') >= 0 && text().indexOf('总体正确率') >= 0 &&
    text().indexOf('连续学习天数') >= 0 && text().indexOf('预计完成天数') >= 0,
    'plan detail renders all 4 KPI labels');
  eq(count('.qz-chart-card'), 4, 'plan detail renders 4 dashboard chart cards');
  assert(text().indexOf('掌握度分布') >= 0 && text().indexOf('近 14 天学习趋势') >= 0 &&
    text().indexOf('未来复习负荷') >= 0 && text().indexOf('薄弱章节排行') >= 0,
    'plan detail renders all 4 chart headings');
  (function () {
    var donutSvg = one('.qz-donut-svg');
    assert(donutSvg && donutSvg.innerHTML.indexOf('<svg') >= 0 && donutSvg.innerHTML.indexOf('qz-seg-mastered') >= 0,
      'mastery donut renders pure SVG ring segments');
    var svgs = all('.qz-svg-wrap');
    eq(svgs.length, 2, 'trend 14d and the three-branch forecast each render an SVG wrap');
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
    /* 三分支曲线：乐观 / 基准 / 承压各一条，标准档预设把基准那条点亮。 */
    assert(svgs[1].innerHTML.indexOf('qz-fc-line is-optimistic') >= 0 &&
      svgs[1].innerHTML.indexOf('qz-fc-line is-base') >= 0 &&
      svgs[1].innerHTML.indexOf('qz-fc-line is-stress') >= 0,
      'the forecast card draws the optimistic / base / stress branches');
    assert(svgs[1].innerHTML.indexOf('qz-fc-line is-base is-focus') >= 0,
      'the standard preset focuses the base branch');
    assert(svgs[1].innerHTML.indexOf('qz-fbar-today') < 0,
      'the three-branch card no longer falls back to the 7-day bar chart');
  })();
  /* ── M10：观察期、三档预设、反压确认条与一键撤销 ── */
  assert(one('#qz-fc-note') !== null && text().indexOf('前 14 天为数据观察期') >= 0,
    'the observation period is stated in plain words');
  eq(count('.qz-fc-preset'), 3, 'the observation period offers the three presets');
  (function () {
    var labels = all('.qz-fc-preset').map(function (n) { return n.textContent; });
    eq(labels.join('|'), '轻松 80%|标准 65%|承压 50%', 'the presets print their real correct rates');
    eq(one('.qz-fc-preset.is-on').getAttribute('data-preset'), 'standard',
      'the server-marked preset is the one highlighted');
  })();
  clickText('.qz-fc-preset', '承压'); await flush(8);
  assert(all('.qz-svg-wrap')[1].innerHTML.indexOf('qz-fc-line is-stress is-focus') >= 0,
    'choosing 承压 moves the focus onto the stress branch');
  assert(one('.qz-fc-preset.is-on').getAttribute('data-preset') === 'stress',
    'the chosen preset stays highlighted after the repaint');
  (function () {
    var bar = one('#qz-bp-bar');
    assert(bar !== null, 'the back-pressure confirmation bar renders at the top of the plan page');
    assert(bar.textContent.indexOf('最近 3 个活跃日完课率低于 70%') >= 0,
      'the bar prints the reason it was proposed');
    assert(bar.textContent.indexOf('新题 20 改为 14') >= 0 && bar.textContent.indexOf('复习 20 改为 29') >= 0,
      'the bar previews the quota before and after');
    assert(one('#qz-bp-apply') !== null && one('#qz-bp-apply').textContent === '确认调整',
      'the bar carries an explicit 确认调整 key');
    assert(one('#qz-bp-undo') !== null && one('#qz-bp-undo').textContent === '一键撤销上次调整',
      'a plan with a stored snapshot offers the one-click undo');
  })();
  one('#qz-bp-apply').click(); await flush(14);
  (function () {
    var req = lastReq('/plans/plan-1/quota/apply');
    assert(req && req.method === 'POST', '确认调整 POSTs /plans/:id/quota/apply');
    assert(req && req.body.deltaNew === 6 && req.body.deltaReview === 9,
      'the confirmed adjustment carries the advised deltas');
    assert(req && req.body.reason.indexOf('完课率低于 70%') >= 0,
      'the reason travels with the adjustment so an undo can explain itself');
    assert(text().indexOf('配额已按建议调整') >= 0, 'the reader is told the quota changed');
  })();
  one('#qz-bp-undo').click(); await flush(14);
  (function () {
    assert(lastReq('/plans/plan-1/quota/undo') !== null, '一键撤销 POSTs /plans/:id/quota/undo');
    assert(text().indexOf('已撤销上次调整') >= 0, 'the undo reports itself');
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
  assert(one('#qz-soft-overflow') !== null && one('#qz-soft-overflow').hidden === true,
    'the quota-overflow note exists but stays hidden on question 1 (softOverflowAt = 1)');
  assert(one('#qz-soft-overflow').textContent.indexOf('今日新学定额已满，顺手学完这最后一套共用病例') >= 0,
    'the overflow note states the real reason in one sentence');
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
  assert(one('#qz-rel') === null, 'related notes container is not created when relatedNotesEnabled is false');
  assert(REQUESTS.filter(function (r) {
    return r.path.indexOf('/api/blog/search') === 0 || r.path.indexOf('/related-notes') >= 0;
  }).length === 0, 'related notes fires zero search requests when disabled by default');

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

  /* 第二层 AI 抽屉：底栏入口 + SSE 思维链 + 1v1 对比 + 底栏就地翻转。 */
  assert(one('.qz-diag-bar-btn') !== null && one('.qz-diag-bar-btn').textContent === 'AI 错因分析',
    '运气好 puts the 错因分析 key in the bottom bar');
  assert(one('#qz-ask') === null, 'the drawer is still not created');
  one('.qz-diag-bar-btn').click(); await flush(16);
  assert(one('.qz-tip-body') === null, 'AI tip modal does not show a second time once fns_ai_tip_seen_v1 is set');
  (function () {
    var req = lastReq('/questions/ai-diagnosis');
    assert(req && req.method === 'POST' && req.path.indexOf('stream=1') >= 0,
      'the diagnosis entry streamed POST /questions/ai-diagnosis?stream=1');
    assert(req && req.body && req.body.qid === 'q1' && req.body.attemptId && req.body.attemptId.length > 4,
      'the diagnosis request carries the question id and this attempt id');
  })();
  assert(lastReq('/api/blog/ask') === null, 'the drawer never calls /api/blog/ask');
  assert(text().indexOf('正在诊断') < 0, 'no 正在诊断 residual text is left anywhere');
  assert(one('.qz-ask-trace') !== null, 'the SSE drawer renders .qz-ask-trace');
  assert(one('.qz-ask-fold') !== null && one('.qz-ask-steps') !== null && one('.qz-ask-think') !== null,
    'the trace contains .qz-ask-fold, .qz-ask-steps, and .qz-ask-think');
  assert(one('.qz-ask-think').textContent.indexOf('读者先划掉了 C 与 D') >= 0,
    'the trace captures streamed thinking tokens');
  eq(one('.qz-ask-trace-sum').getAttribute('aria-expanded'), 'false',
    'the trace is collapsed again once the diagnosis lands');
  assert(one('.qz-ask-trace-sum').textContent.indexOf('错因分析完成') >= 0,
    'the trace summary reports 错因分析完成');
  one('.qz-ask-trace-sum').click(); await flush(2);
  eq(one('.qz-ask-trace-sum').getAttribute('aria-expanded'), 'true', 'clicking trace summary toggles aria-expanded');
  one('.qz-ask-trace-sum').click(); await flush(2);
  assert(text().indexOf('个人错因分析 · 仅本人可见，基于本次作答轨迹生成') >= 0,
    'the drawer footer states the diagnosis is private');
  assert(one('.qz-ask-meta') !== null, 'the drawer renders its meta row');
  assert(one('.qz-diag-1v1') !== null, 'a two-choice miss leads with the 1v1 comparison');
  assert(one('.qz-diag-1v1').textContent.indexOf('你选的') >= 0 &&
    one('.qz-diag-1v1').textContent.indexOf('正确答案') >= 0, 'the 1v1 card labels both sides');
  assert(one('.qz-diag-1v1').textContent.indexOf('牙本质') >= 0 &&
    one('.qz-diag-1v1').textContent.indexOf('牙釉质') >= 0,
    'the 1v1 card prints the option text, not just a letter');
  assert(one('.qz-diag-text') !== null && one('.qz-diag-text').textContent.indexOf('混淆点') >= 0,
    'the diagnosis body renders');
  eq(count('.qz-diag-feat'), 2, 'the diagnosis prints both process facts');
  assert(one('.qz-diag-fold') !== null && one('.qz-diag-fold-b').hidden === true,
    'the rest of the explanation is folded away on first paint');
  assert(one('#qz-ask-in') === null, 'the drawer has no old follow-up input');
  assert(one('#qz-ask-stuck') !== null && one('#qz-ask-reanalyze') !== null,
    'the drawer offers optional stuck-point reanalysis');
  assert(one('.qz-drawer-f.is-readonly') === null, 'the drawer footer is no longer read-only');
  assert(byText('.qz-btn', '查看错因分析（已有）').length === 1,
    'the bottom bar flips to 查看错因分析（已有） in place');
  assert(one('.qz-diag-bar-btn.is-cached') !== null, 'the flipped key carries is-cached');
  assert(byText('.qz-tip-link', '赞赏支持').length > 0, 'the drawer header provides a subtle 赞赏支持 button');
  byText('.qz-tip-link', '赞赏支持')[0].click(); await flush(4);
  assert(one('.qz-tip-body') !== null, 'clicking 赞赏支持 opens the tip dialog on demand');
  clickText('.qz-btn', '关闭'); await flush(4);
  assert(iconBtn('关闭') !== null, 'the drawer has a close key');
  iconBtn('关闭').click(); await flush(4);
  /* 关掉再打开：命中缓存，零请求、零等待。 */
  var diagReqs = REQUESTS.filter(function (r) { return r.path.indexOf('/questions/ai-diagnosis') >= 0; }).length;
  one('.qz-diag-bar-btn').click(); await flush(6);
  assert(REQUESTS.filter(function (r) { return r.path.indexOf('/questions/ai-diagnosis') >= 0; }).length === diagReqs,
    'reopening a cached diagnosis sends no request');
  assert(one('.qz-diag-1v1') !== null, 'the cached diagnosis renders immediately');
  iconBtn('关闭').click(); await flush(4);

  /* ── 7.1 已掌握：短停后自动接下一题（与自动跳题偏好无关），返回再点一次取消 ──
     「自动跳题」此刻是关的（BOOT.prefs.autoNext = false）：掌握这一步不归它管。 */
  assert(one('#qz-autonext-hint').hidden === true, 'autoNext is off before the master key is pressed');
  clickText('.qz-srs-act', '已掌握'); await flush(8);
  (function () {
    var adj5 = lastReq('/srs/adjust');
    assert(adj5 && adj5.body && adj5.body.rating === 5 && adj5.body.action === 'master',
      '已掌握 submitted action=master with rating 5');
    assert(adj5.body.attemptId && adj5.body.attemptId.length > 4,
      'the mastery request carries this attempt id');
    assert(one('#qz-srs').textContent.indexOf('已掌握，不再推送') >= 0, 'SRS badge updated to 已掌握，不再推送');
    assert(one('.qz-srsbar').textContent.indexOf('已掌握，不再推送') >= 0, 'SRS bar updated to 已掌握，不再推送');
    assert(one('.qz-srsbar').textContent.indexOf('下次复习') < 0, 'mastered SRS bar omits 下次复习 suffix');
    assert(byText('.qz-srs-act', '已掌握 √').length === 1,
      'a mastered card keeps the key, relabelled 已掌握 √ instead of dropping it');
    assert(one('.qz-srs-act.is-master.is-active') !== null, 'the mastered key carries is-master is-active');
    eq(one('.qz-srs-act.is-master').getAttribute('aria-pressed'), 'true',
      'the mastered key reports aria-pressed=true');
    assert(one('.qz-srs-act.is-master').title.indexOf('取消掌握') >= 0,
      'the mastered key explains that a second click withdraws it');
    eq(count('.qz-srs-act'), 3, 'a mastered card still shows all three SRS keys');
  })();
  await wait(340);
  (function () {
    assert(one('.qz-imm-count').textContent.indexOf('2 / 2') >= 0,
      'mastering short-waits 260ms and then advances on its own, even with autoNext off');
    var over = one('#qz-soft-overflow');
    assert(over !== null && over.hidden === false,
      'the quota-overflow note appears only once the reader is past softOverflowAt');
    assert(over.textContent.indexOf('今日新学定额已满，顺手学完这最后一套共用病例') >= 0,
      'the overflow note states the real reason');
  })();
  /* 返回上一题：刚掌握的题底栏是「已掌握 √」，再点一次就是取消。 */
  iconBtn('上一题').click(); await flush(8);
  (function () {
    assert(one('.qz-imm-count').textContent.indexOf('1 / 2') >= 0, 'going back lands on the mastered card');
    assert(one('.qz-srs-act.is-master.is-active') !== null,
      'returning to a mastered card keeps the key, now as 已掌握 √');
    one('.qz-srs-act.is-master').click();
  })();
  await flush(10);
  (function () {
    var adjU = lastReq('/srs/adjust');
    assert(adjU && adjU.body && adjU.body.action === 'unmaster' && adjU.body.rating === 0,
      'clicking 已掌握 √ submits action=unmaster with rating 0');
    assert(adjU.body.attemptId && adjU.body.attemptId.length > 4,
      'the unmaster request carries this attempt id');
    assert(one('.qz-imm-count').textContent.indexOf('1 / 2') >= 0,
      'unmastering stays on the current card instead of jumping away');
    assert(text().indexOf('已取消掌握，恢复正常复习') >= 0, 'the reader is told the mastery was withdrawn');
    assert(byText('.qz-srs-act', '已掌握 √').length === 0 && byText('.qz-srs-act', '已掌握').length === 1,
      'the key returns to 已掌握 after the withdrawal');
    assert(one('.qz-srs-act.is-master.is-active') === null, 'the withdrawn key drops is-active');
  })();

  /* leaving the session must take body.qz-immersive with it and refreshBoot() automatically */
  var bootCountBeforeExit = REQUESTS.filter(function (r) { return r.path.indexOf('/quiz/bootstrap') >= 0; }).length;
  iconBtn('退出刷题').click(); await flush(6);
  var bootCountAfterExit = REQUESTS.filter(function (r) { return r.path.indexOf('/quiz/bootstrap') >= 0; }).length;
  assert(bootCountAfterExit > bootCountBeforeExit, 'exitSession triggers refreshBoot() automatically');
  assert(doc.body.classList.contains('qz-immersive') === false, 'leaving a session removes body.qz-immersive');
  assert(one('#qz-imm.is-leaving') !== null, 'exitSession applies is-leaving to fade out the immersive shell');
  assert(text().indexOf('开始新学') >= 0, 'the plan view returns immediately without waiting for fade-out');
  await wait(210);
  assert(one('#qz-imm') === null, 'the immersive shell is gone after fade-out');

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
    assert(text().indexOf('将在 2 题后回闪（今日第 1/6 次）') >= 0, '不会 announces the round-1 gap-2 flashback');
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
    assert(text().indexOf('将在 2 题后回闪（今日第 1/6 次）') >= 0,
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
    assert(text().indexOf('（今日第 2/6 次）') >= 0, 'the second requeue announces round 2 of 6');
  })();
  /* idx 4 (Q5 flashback!)：阶梯第 1 次只隔 2 题，所以它落在 idx 4 而不是 5 */
  clickText('.qz-btn', '下一题'); await flush(6);
  assert(text().indexOf('该患者最可能的诊断是') >= 0, 'Q5 flashed back at index 4 (gap 2)');
  iconBtn('退出刷题').click(); await flush(8);

  /* ── wrong plan answer requeues with gap 2，且手滑可以撤回 ── */
  one('.qz-cta-b.is-new').click(); await flush(12);
  assert(one('.qz-imm-count').textContent.indexOf('1 / 1') >= 0, 'a fresh plan queue starts at 1 / 1');
  all('.qz-opt')[1].click(); await flush(12);
  assert(text().indexOf('1 / 2') >= 0, 'a wrong answer in plan mode requeued the question');
  assert(text().indexOf('已排入本轮末回闪') >= 0, 'the reader is told the question will come back at end of round');
  eq(one('#qz-imm-prog').firstChild.style.width, '50%', 'the progress bar re-measured after the requeue');

  /* ── 6.1 点错 / 看错：撤回错判，拆掉回闪克隆，这道题退回未作答 ── */
  (function () {
    var mis = one('.qz-misclick-btn');
    assert(mis !== null && mis.textContent === '点错 / 看错',
      'a wrong answer puts 点错 / 看错 in the bottom bar');
    assert(mis.classList.contains('is-sm') && mis.classList.contains('is-soft'),
      'the misclick key is a small soft key, not a second primary');
    mis.click();
    assert(one('.qz-misclick-btn') === null, 'misclick optimistically restores the unanswered bar');
  })();
  await flush(12);
  (function () {
    var req = lastReq('/answer/retract');
    assert(req && req.method === 'POST', '点错 / 看错 POSTs /answer/retract');
    eq(req.body.qid, 'q1', 'the retract request names the question');
    eq(req.body.reason, 'misclick', 'the retract request says why it is retracted');
    assert(req.body.attemptId && req.body.attemptId.length > 4,
      'the misclick request carries this attempt id');
    eq(req.body.planId, 'plan-1', 'the misclick request carries the plan id');
    assert(one('.qz-imm-count').textContent.indexOf('1 / 1') >= 0,
      'the requeued clone is removed from the queue');
    eq(one('#qz-imm-prog').firstChild.style.width, '100%', 'the progress bar re-measured after the revert');
    assert(text().indexOf('已撤回错判，请重新作答') >= 0, 'the reader is told the verdict was withdrawn');
    assert(one('.qz-misclick-btn') === null, 'the misclick key leaves with the wrong verdict');
    var optA = one('.qz-opt[data-orig="A"]');
    assert(optA && !optA.disabled && !optA.getAttribute('data-state'),
      'the options are selectable again after the revert');
    assert(one('#qz-fold') && !one('#qz-fold').classList.contains('is-open'),
      'the explanation folds back away');
  })();
  /* 重新作答：这次答对，SRS 底栏出现。 */
  one('.qz-opt[data-orig="A"]').click(); await flush(12);
  (function () {
    var again = lastReq('/quiz/answer');
    assert(again.body.isSrs === false,
      'a question whose card was deleted re-answers as a new card (isSrs: false)');
    assert(one('.qz-srsbar') !== null, 'answering again after a revert reaches the SRS bar');
  })();
  iconBtn('退出刷题').click(); await flush(8);

  /* ── 专项搜题 ── */
  clickText('.qz-tab', '专项搜题'); await flush(6);
  assert(text().indexOf('跨库按关键词与条件筛题') >= 0, 'the search view renders');
  assert(text().indexOf('难度 Ⅰ') >= 0 && text().indexOf('难度 Ⅴ') >= 0, 'search difficulty uses Roman numerals 难度 Ⅰ–Ⅴ');
  assert(text().indexOf('1 / 5') < 0, 'search difficulty omits 1 / 5');
  (function () {
    var sel = all('.qz-select').filter(function (n) {
      return n.title && n.title.indexOf('无官方难度标注') >= 0;
    });
    eq(sel.length, 1, 'the difficulty filter explains what an unlabelled question means');
  })();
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
  (function () {
    var q2Stem = one('.qz-qstem').innerHTML;
    assert(q2Stem.indexOf('qz-ann-ln') >= 0 && q2Stem.indexOf('qz-hl') < 0,
      'a line with zero annotations uses the inlineFmt fast path inside .qz-ann-ln');
  })();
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

  /* qMode 4: subjective — one reveal key, then three equal decide keys in the same bar.
     队列里有两道主观题：掌握 260ms 必跳，返回上一题再点一次取消。 */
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

  /* 掌握：260ms 必跳（autoNext 此时是关的）。提交时把墙钟向前跳 400 秒，
     名词解释的净耗时必须封在 180 秒。 */
  (function () {
    var realNow = Date.now;
    Date.now = function () { return realNow() + 400000; };
    clickText('.qz-decide-b', '掌握');
    Date.now = realNow;
  })();
  await flush(10);
  assert(lastReq('/quiz/answer').body.rating === 4, '主观题掌握 submitted rating 4');
  eq(lastReq('/quiz/answer').body.elapsedMs, 180000, 'a term-explanation question caps at 180s');
  await wait(340);
  assert(one('.qz-imm-count') === null || one('#qz-imm') === null || one('#qz-imm').classList.contains('is-leaving'),
    '主观题掌握 short-waits 260ms and then finishes the single-card round');
  await wait(240);
  assert(one('#qz-imm') === null, 'the single-card round closed itself after 掌握');

  /* ── 7.2 主观题的「已掌握 √」与取消：两道主观题的章节，返回上一题再点一次 ── */
  clickText('.qz-back', '返回今日计划'); await flush(8);
  clickText('.qz-tab', '章节刷题'); await flush(10);
  clickText('.qz-bank', '口腔执业助理考试题'); await flush(10);
  expand(byText('.qz-acc-h', '第4站')[0]); await flush(4);
  clickText('.qz-node', '病例分析（牙体牙髓）'); await flush(12);
  assert(one('.qz-imm-count').textContent.indexOf('1 / 2') >= 0, 'the subjective chapter starts with two cards');
  clickText('.qz-btn', '查看参考答案与考点还原'); await flush(4);
  clickText('.qz-decide-b', '掌握'); await flush(10);
  assert(lastReq('/quiz/answer').body.rating === 4, '主观题掌握 submitted rating 4 again');
  await wait(340);
  assert(one('.qz-imm-count').textContent.indexOf('2 / 2') >= 0,
    '主观题掌握 short-waits 260ms and then advances even with autoNext off');
  /* 返回上一题：这题已自评为掌握，底栏是「已掌握 √」，再点一次就是取消。 */
  iconBtn('上一题').click(); await flush(8);
  (function () {
    var un = one('.qz-subj-unmaster');
    assert(one('.qz-imm-count').textContent.indexOf('1 / 2') >= 0, 'going back lands on the mastered subjective card');
    assert(un !== null && un.textContent === '已掌握 √',
      'a self-rated 掌握 card keeps a 已掌握 √ key in the bottom bar');
    assert(un.classList.contains('is-master') && un.classList.contains('is-active'),
      'the subjective mastered key carries is-master is-active');
    eq(un.getAttribute('aria-pressed'), 'true', 'the subjective mastered key reports aria-pressed=true');
    un.click();
  })();
  await flush(12);
  (function () {
    var req = lastReq('/srs/adjust');
    eq(req.body.action, 'unmaster', '主观题撤回 submits action=unmaster');
    eq(req.body.rating, 0, '主观题撤回 sends rating 0');
    eq(req.body.qid, 'q10', 'the subjective withdrawal names the question');
    eq(req.body.planId, '', 'a chapter session sends an empty planId');
    assert(req.body.attemptId && req.body.attemptId.length > 4,
      'the subjective withdrawal carries this attempt id');
    assert(one('.qz-imm-count').textContent.indexOf('1 / 2') >= 0,
      'withdrawing a subjective mastery stays on the current card');
    assert(text().indexOf('已取消掌握，恢复正常复习') >= 0, 'the reader is told the mastery was withdrawn');
    assert(one('.qz-subj-unmaster') === null, 'the 已掌握 √ key leaves with the withdrawal');
    assert(count('.qz-decide-b') === 3, 'the three decide keys come back so the reader can re-rate');
    assert(one('#qz-fold').classList.contains('is-open'),
      'the reference answer stays open after the withdrawal');
  })();

  clickText('.qz-decide-b', '不会'); await flush(10);
  var sreq = lastReq('/quiz/answer');
  assert(sreq && sreq.body.rating === 1, 'qMode 4 submitted the self-rating');
  assert(sreq && sreq.body.isSrs === false,
    'after the mastery is withdrawn the card is gone, so the re-rating sends isSrs: false');
  assert(text().indexOf('已记入错题本') >= 0, 'a self-rated 不会 is recorded in the wrong book');
  assert(count('.qz-decide-b') === 0, 'the decide keys leave once the rating is in');
  assert(byText('.qz-btn', '下一题').length === 1, 'the bar falls back to the next-question key');
  iconBtn('退出刷题').click(); await flush(8);

  /* ── 8. M11：选项排除 + 逆映射上报 + 切后台暂停计时 + 双层 AI + 单题轨迹 ── */
  clickText('.qz-back', '返回今日计划'); await flush(8);
  /* 打开「选项乱序」：只有选项被重排过，perm⁻¹ 的逆映射才有内容可验。 */
  iconBtn('设置').click(); await flush(6);
  (function () {
    var cb = byText('.qz-check', '选项乱序')[0].querySelector('input');
    cb.checked = true;
    cb.dispatch('change', { target: cb });
  })();
  await flush(6);
  clickText('.qz-btn', '完成'); await flush(4);

  clickText('.qz-tab', '章节刷题'); await flush(10);
  clickText('.qz-bank', '口腔专业期末考试题'); await flush(10);
  expand(byText('.qz-acc-h', '大一期末')[0]); await flush(4);
  expand(byText('.qz-node.is-group', '医学细胞生物学')[0].querySelector('.qz-node-h')); await flush(4);
  clickText('.qz-node', '第二章 细胞膜'); await flush(12);
  eq(qsParam(lastReq('/quiz/questions').path, 'chapter_id'), 'F112', 'the exclusion chapter opened');
  eq(count('.qz-opt'), 4, 'Q8 renders four options');
  eq(count('.qz-opt-x'), 4, 'a four-option single choice offers one exclusion key per option');

  /* 切后台暂停计时：hidden 期间的时间不计入 elapsedMs。
     判据是「隐藏窗口的一半」：停表生效时净耗时只剩可见的那点时间（几十到一百多毫秒），
     没生效时它至少等于整段隐藏时间。窗口取 1.2 秒，两边都留足余量——
     垫片里每个 setTimeout(0) 都要花几毫秒，固定阈值会被这些开销顶穿。 */
  var visT0 = Date.now();
  doc.visibilityState = 'hidden';
  fireDoc('visibilitychange');
  await wait(1200);
  doc.visibilityState = 'visible';
  fireDoc('visibilitychange');
  var visHidden = Date.now() - visT0;
  await flush(4);

  /* 排除 D（显示字母可能已被打乱），再点正文：解除排除并选中它。
     这里断言的是契约而不是巧合：上报的 opt 必须是题库字母，disp 必须是它此刻所在的
     那一行——选项乱序把 D 留在第四行时两者相等，挪走了就不等，两种都合法。 */
  var exDisp = '';
  (function () {
    var opt = one('.qz-opt[data-orig="D"]');
    exDisp = opt ? opt.getAttribute('data-letter') : '';
    assert(opt !== null, 'the option carries its bank letter in data-orig');
    opt.parentNode.querySelector('.qz-opt-x').click();
  })();
  await flush(4);
  assert(one('.qz-opt[data-orig="D"]').classList.contains('is-excluded'),
    'the exclusion key marks the row as excluded');
  eq(one('.qz-opt[data-orig="D"]').parentNode.querySelector('.qz-opt-x').getAttribute('aria-pressed'), 'true',
    'the exclusion key reports its pressed state');
  one('.qz-opt[data-orig="D"]').click(); await flush(10);
  (function () {
    var req = lastReq('/quiz/answer');
    assert(req && req.body.choice === 'D', 'clicking an excluded option selects it as the answer');
    eq(req.body.excludedTrace.length, 2, 'the trace records both the exclusion and the restore');
    eq(req.body.excludedTrace[0].opt, 'D', 'the trace reports the bank letter, not the displayed one');
    eq(req.body.excludedTrace[0].disp, exDisp, 'the trace keeps the displayed letter beside it');
    eq(req.body.excludedTrace[0].act, 'ex', 'the first event is an exclusion');
    eq(req.body.excludedTrace[1].act, 'in', 'the second event is a restore');
    assert(req.body.finalExcluded === undefined, 'nothing is still excluded at submit time');
    assert(req.body.elapsedMs < visHidden / 2,
      'the time spent in a hidden tab is not counted (got ' + req.body.elapsedMs +
      ' of ' + visHidden + ' hidden ms)');
    assert(req.body.attemptId && req.body.attemptId.length > 4, 'every attempt carries its own id');
  })();

  /* Q9：长按 280ms 排除 C，紧跟其后的那一次 click 被吞掉（否则长按会顺手选中答案），
     再选 A —— C 仍在排除态，随 finalExcluded 一起上报。 */
  clickText('.qz-btn', '下一题'); await flush(4);
  assert(count('.qz-qwrap.is-leaving') === 1, 'next question keeps leaving wrap during crossfade');
  await wait(210);
  assert(count('.qz-qwrap.is-leaving') === 0, 'leaving wrap removed after crossfade');
  eq(count('.qz-opt-x'), 4, 'Q9 also offers exclusion keys');
  var answersBefore = REQUESTS.filter(function (r) { return r.path.indexOf('/quiz/answer') >= 0; }).length;
  (function () {
    one('.qz-opt[data-orig="C"]').dispatch('touchstart', { touches: [{ clientX: 10, clientY: 10 }] });
  })();
  await wait(320);
  assert(one('.qz-opt[data-orig="C"]').classList.contains('is-excluded'),
    'a 280ms long press excludes the option on touch devices');
  one('.qz-opt[data-orig="C"]').click(); await flush(6);
  eq(REQUESTS.filter(function (r) { return r.path.indexOf('/quiz/answer') >= 0; }).length, answersBefore,
    'the click that follows a long press does not submit an answer');
  assert(one('.qz-opt[data-orig="C"]').classList.contains('is-excluded'),
    'the swallowed click leaves the exclusion in place');
  one('.qz-opt[data-orig="A"]').click(); await flush(10);
  (function () {
    var req = lastReq('/quiz/answer');
    eq(req.body.choice, 'A', 'the answer is the option the reader actually picked');
    eq(req.body.excludedTrace.length, 1, 'a single exclusion is reported once');
    eq(req.body.excludedTrace[0].act, 'ex', 'the only event is an exclusion');
    eq(req.body.finalExcluded.join(','), 'C', 'the option still crossed out travels as finalExcluded');
  })();

  /* 双层 AI：底栏只有一个入口，答错时它立刻出现。 */
  /* 第二层 AI：干净答对时底栏没有它；答错时底栏立刻出现「AI 错因分析」。
     卡片里不再有第二个入口——两处入口就是两个可以卡住的地方。 */
  assert(byText('.qz-btn', '问 AI').length === 0, 'the retired 问 AI key stays gone on a wrong answer');
  assert(one('#qz-diag') === null, 'the card carries no second diagnosis entry');
  assert(one('.qz-diag-bar-btn') !== null && one('.qz-diag-bar-btn').textContent === 'AI 错因分析',
    'a wrong answer puts AI 错因分析 in the bottom bar');
  one('.qz-diag-bar-btn').click(); await flush(16);
  (function () {
    var req = lastReq('/questions/ai-diagnosis');
    assert(req && req.method === 'POST' && req.body.qid === 'q9', 'the diagnosis posts the question id');
    assert(req.body.attemptId && req.body.attemptId.length > 4, 'the diagnosis is keyed by this attempt');
    assert(one('.qz-diag-1v1') !== null, 'a two-choice miss leads with the 1v1 comparison');
    assert(one('.qz-diag-1v1').textContent.indexOf('你选的') >= 0 &&
      one('.qz-diag-1v1').textContent.indexOf('正确答案') >= 0, 'the 1v1 card labels both sides');
    assert(one('.qz-diag-1v1').textContent.indexOf('载体蛋白') >= 0,
      'the 1v1 card prints the option text, not just a letter');
    assert(one('.qz-diag-text').textContent.indexOf('混淆点') >= 0, 'the diagnosis body renders');
    assert(one('.qz-diag-fold') !== null && one('.qz-diag-fold-b').hidden === true,
      'the rest of the explanation is folded away on first paint');
    assert(byText('.qz-btn', '查看错因分析（已有）').length === 1,
      'the bottom bar flips to 查看错因分析（已有） after the diagnosis lands');
  })();
  clickText('.qz-diag-fold-h', '展开其余选项的常规解析'); await flush(2);
  assert(one('.qz-diag-fold-b').hidden === false, 'the folded explanation opens on demand');
  iconBtn('关闭').click(); await flush(4);
  iconBtn('退出刷题').click(); await flush(10);

  /* ── 8.5 选项乱序三件事：自指题不洗、解析字母换算、AI 占位符对齐 ──
     会话种子先冻住，垫片就能算出这一场里每一行显示哪个字母，于是「换算对不对」
     可以断言到具体字母，而不是「大概洗过了」。 */
  clickText('.qz-back', '返回今日计划'); await flush(8);
  clickText('.qz-tab', '章节刷题'); await flush(10);
  clickText('.qz-bank', '口腔专业期末考试题'); await flush(10);
  expand(byText('.qz-acc-h', '大一期末')[0]); await flush(4);
  expand(byText('.qz-node.is-group', '医学细胞生物学')[0].querySelector('.qz-node-h')); await flush(4);
  freezeSeed();
  clickText('.qz-node', '第二章 细胞膜'); await flush(12);
  thawSeed();
  /* 乱序开关在退出上一场时被 refreshBoot 重新读回默认值，这里从「更多」浮层打开它。
     浮层里的切换会就地重画当前题卡，而会话种子不变，因此排列仍可预先算出。 */
  iconBtn('更多').click(); await flush(4);
  (function () {
    var item = byText('.qz-menu-b', '选项乱序')[0];
    assert(item && item.textContent.indexOf('关') >= 0, 'the more menu reports 选项乱序 as 关 before it is turned on');
  })();
  menuClick('选项乱序'); await flush(6);

  /* Q8：普通四选项题，显示字母必须跟着位置走（第 i 行永远是 A+i）。 */
  (function () {
    var order = permOrder('q8', 0, 4);
    eq(count('.qz-opt'), 4, 'Q8 renders four options under shuffle');
    all('.qz-opt').forEach(function (n, i) {
      eq(n.getAttribute('data-letter'), String.fromCharCode(65 + i),
        'row ' + i + ' displays its own position letter');
      eq(n.getAttribute('data-orig'), String.fromCharCode(65 + order[i]),
        'row ' + i + ' carries the bank letter the shuffle put there');
    });
  })();

  /* Q9：把墙钟向前跳 400 秒再提交——单选题的净耗时必须封在 120 秒。 */
  clickText('.qz-btn', '下一题'); await wait(210);
  (function () {
    var realNow = Date.now;
    Date.now = function () { return realNow() + 400000; };
    one('.qz-opt[data-orig="B"]').click();
    Date.now = realNow;
  })();
  await flush(10);
  eq(lastReq('/quiz/answer').body.elapsedMs, 120000, 'a single-choice question caps its elapsed time at 120s');

  /* Q11：选项文本自己引用了选项位置（「以上均对」），这道题永远不能洗。 */
  clickText('.qz-btn', '下一题'); await wait(210);
  (function () {
    eq(count('.qz-opt'), 4, 'Q11 renders four options');
    all('.qz-opt').forEach(function (n, i) {
      eq(n.getAttribute('data-letter'), String.fromCharCode(65 + i),
        'an order-sensitive option keeps its own row letter');
      eq(n.getAttribute('data-orig'), String.fromCharCode(65 + i),
        'an order-sensitive question is never shuffled (row ' + i + ')');
    });
    assert(text().indexOf('以上均对') >= 0, 'the self-referencing option is still readable');
  })();

  /* 失焦停表：window.blur 与切后台走同一条结算，判据同样是「隐藏窗口的一半」。
     这里刻意落在第二道之后：上一张卡是在冻结的墙钟里开的卡（_shownAt 停在 FIXED_NOW），
     而重画不再重置计时——那正是这一轮修掉的缺陷——所以这句要用一张在真实时刻上屏的卡来验。 */
  var blurT0 = Date.now();
  fireWin('blur');
  await wait(1200);
  fireWin('focus');
  var blurAway = Date.now() - blurT0;
  await flush(4);
  one('.qz-opt[data-orig="A"]').click(); await flush(10);
  (function () {
    var req = lastReq('/quiz/answer');
    eq(req.body.choice, 'A', 'the answer travels as the bank letter');
    assert(req.body.elapsedMs < blurAway / 2,
      'the time the window was blurred is not counted (got ' + req.body.elapsedMs +
      ' of ' + blurAway + ' blurred ms)');
  })();

  /* Q12：五选项题，解析里的（C错）必须换算成屏幕上那个字母，维生素C / B 超 一个字不动。 */
  clickText('.qz-btn', '下一题'); await wait(210);
  var q12Order = permOrder('q12', 0, 5);
  (function () {
    eq(count('.qz-opt'), 5, 'Q12 renders five options');
    all('.qz-opt').forEach(function (n, i) {
      eq(n.getAttribute('data-orig'), String.fromCharCode(65 + q12Order[i]),
        'Q12 row ' + i + ' carries the bank letter the shuffle put there');
    });
  })();
  /* 答错一次：解析自动展开，字母换算与 AI 诊断都在这一刻可见。 */
  one('.qz-opt[data-orig="C"]').click(); await flush(12);
  var q12DispC = one('.qz-opt[data-orig="C"]').getAttribute('data-letter');
  var q12DispA = one('.qz-opt[data-orig="A"]').getAttribute('data-letter');
  (function () {
    var tip = one('.qz-explain-map-tip');
    assert(tip !== null && tip.textContent.indexOf('已按当前乱序画面换算字母') >= 0,
      'a quiet badge says the letters were realigned to this shuffle');
    /* 垫片不解析 innerHTML，因此换算后的 <mark> 只能在原始标记串里断言。 */
    var html = rawHtml();
    var marks = html.match(/<mark class="qz-mapped-ref"[^>]*>[A-E]<\/mark>/g) || [];
    eq(marks.length, 1, 'only the explicit （C错） annotation is rewritten');
    assert(marks[0].indexOf('data-orig="C"') >= 0, 'the rewritten annotation remembers the bank letter');
    assert(marks[0].indexOf('>' + q12DispC + '<') >= 0, 'the annotation now names the letter on screen');
    assert(marks[0].indexOf('已按乱序换算') >= 0 && marks[0].indexOf('原卷为 C') >= 0,
      'hovering the rewritten letter still shows the original');
    assert(html.indexOf('维生素C') >= 0, '维生素C is a term, not an option letter');
    assert(html.indexOf('B 超') >= 0, 'B 超 is a term, not an option letter');
  })();

  /* 乱序解析划词：data-orig 规范字母保证 rune 偏移与 quote 不偏斜 */
  (function () {
    var ex = one('.qz-explain-ann');
    assert(ex !== null, 'explain container carries .qz-explain-ann');
    var ln = doc.createElement('span');
    ln.className = 'qz-ann-ln';
    ln.setAttribute('data-ann-line', '0');
    var pre = doc.createTextNode('（');
    var mr = doc.createElement('mark');
    mr.className = 'qz-mapped-ref';
    mr.setAttribute('data-orig', 'C');
    var mt = doc.createTextNode(q12DispC);
    mr.appendChild(mt);
    var post = doc.createTextNode('错）主动转运耗能。维生素C 的吸收依赖钠偶联转运体，B 超看不到转运过程。');
    ln.appendChild(pre); ln.appendChild(mr); ln.appendChild(post);
    ex.appendChild(ln);
    var rect = { left: 120, top: 300, width: 20, height: 20, right: 140, bottom: 320 };
    window.getSelection = function () {
      return {
        isCollapsed: false, rangeCount: 1,
        anchorNode: mt, anchorOffset: 0, focusNode: mt, focusOffset: 1,
        getRangeAt: function () { return { getBoundingClientRect: function () { return rect; } }; }
      };
    };
    ex.dispatch('mouseup', { target: ex });
  })();
  await flush(6);
  one('.qz-ann-bubble-hl').click(); await flush(14);
  var q12AnnId = 0;
  (function () {
    var req = lastReq('/annotations');
    assert(req && req.method === 'POST' && req.body && req.body.field === 'explain' && req.body.anchorKey === 'q12',
      'explain annotation binds to qid as anchorKey with field explain');
    eq(req.body.quote, 'C', 'option-shuffled explain selection reads canonical data-orig letter');
    eq(req.body.startRune, 1, 'explain rune offset uses canonical letter position');
    eq(req.body.endRune, 2, 'explain end offset uses canonical letter position');
    assert(req.body.tail.indexOf('错）') === 0, 'explain tail is captured from raw canonical text');
    q12AnnId = ANN_STORE[ANN_STORE.length - 1].id;
    var html = rawHtml();
    assert(html.indexOf('qz-hl qz-hl-n1') >= 0 && html.indexOf('data-ann-id="' + q12AnnId + '"') >= 0,
      'explain highlight renders in the explanation container');
  })();
  (function () {
    var mk = doc.createElement('mark');
    mk.className = 'qz-hl qz-hl-n1';
    mk.setAttribute('data-ann-id', String(q12AnnId));
    one('.qz-explain-ann').appendChild(mk);
    mk.click();
  })();
  await flush(6);
  one('#qz-sticky-del').click(); await flush(16);
  ANN_SEQ = 200;
  delete window.getSelection;

  /* AI 错因诊断：请求带 optionOrder，正文里的 {{OPT:C}} 实时换算到当前画面。 */
  assert(one('.qz-diag-bar-btn') !== null, 'a wrong answer on the shuffled card offers the diagnosis');
  one('.qz-diag-bar-btn').click(); await flush(16);
  (function () {
    var req = lastReq('/questions/ai-diagnosis');
    assert(req && req.body.optionOrder && req.body.optionOrder.length === 5,
      'the diagnosis request carries this card option order');
    eq(req.body.optionOrder.slice().sort().join(''), 'ABCDE',
      'the option order is the bank letters in display order');
    var body = one('.qz-diag-text').textContent;
    assert(body.indexOf('{{OPT') < 0, 'no raw {{OPT:…}} token reaches the DOM');
    assert(body.indexOf('你把 ' + q12DispC + ' 当成了耗能的那一项，真正的答案是 ' + q12DispA + '。') >= 0,
      'the diagnosis body is realigned to the letters on screen');
    var feat = one('.qz-diag-feat');
    assert(feat !== null && feat.textContent.indexOf('{{OPT') < 0,
      'the process facts are realigned too');
    assert(feat.textContent.indexOf(q12DispC) >= 0, 'the fact names the letter on screen');
    /* #5.4 GFM 表格：末尾那张没有空行收尾的表也要完整渲染，并包在横滚盒子里。
       垫片的 innerHTML 不建子节点，因此直接断言序列化后的标记。 */
    var diagHtml = one('.qz-diag-text').innerHTML;
    assert(diagHtml.indexOf('class="qz-md-table-wrap"') >= 0,
      'the diagnosis renders a GFM table inside .qz-md-table-wrap');
    eq((diagHtml.match(/<th>/g) || []).length, 2, 'the table prints both header cells');
    eq((diagHtml.match(/<td>/g) || []).length, 4, 'the table prints all data cells');
    assert(one('.qz-diag-text').textContent.indexOf('|') < 0,
      'no raw pipe fence survives in the diagnosis body');
  })();
  iconBtn('关闭').click(); await flush(4);
  iconBtn('退出刷题').click(); await flush(10);

  /* 题型门控：2 选项与判断题一律没有排除键，背诵模式下整块消失。 */
  clickText('.qz-back', '返回今日计划'); await flush(8);
  one('.qz-cta-b.is-new').click(); await flush(12);
  eq(count('.qz-opt'), 2, 'the plan queue hands out a two-option question');
  eq(count('.qz-opt-x'), 0, 'a two-option question offers no exclusion key');
  iconBtn('更多').click(); await flush(4);
  menuClick('背题模式'); await flush(6);
  eq(count('.qz-opt-x'), 0, 'recite mode turns the exclusion keys off');
  iconBtn('更多').click(); await flush(4);
  menuClick('背题模式'); await flush(6);
  eq(count('.qz-opt-x'), 0, 'a two-option question still has no exclusion key after leaving recite mode');
  one('.qz-opt[data-orig="A"]').click(); await flush(12);
  assert(one('.qz-srsbar') !== null, 'a correct plan answer renders the SRS bar');
  /* 排期依据：默认收起，点开才展开，aria-expanded 与 is-active 同步。 */
  (function () {
    var why = one('.qz-srs-why');
    var explain = one('.qz-srs-explain');
    assert(why !== null && why.textContent === '排期依据', 'the SRS bar labels its factor key 排期依据');
    assert(why.hidden === false, '排期依据 is offered when the server sent factors');
    assert(explain !== null && explain.hidden === true, '排期依据 starts collapsed');
    eq(why.getAttribute('aria-expanded'), 'false', '排期依据 reports aria-expanded=false while collapsed');
    why.click();
  })();
  await flush(4);
  (function () {
    var why = one('.qz-srs-why');
    var explain = one('.qz-srs-explain');
    assert(explain.hidden === false, 'clicking 排期依据 expands the factor list');
    eq(why.getAttribute('aria-expanded'), 'true', '排期依据 reports aria-expanded=true when open');
    assert(why.classList.contains('is-active'), 'the open 排期依据 key carries is-active');
    assert(explain.textContent.indexOf('保持率 R 0.90') >= 0,
      'the factor list renders the server-side factors');
    why.click();
  })();
  await flush(4);
  assert(one('.qz-srs-explain').hidden === true, 'clicking 排期依据 again collapses the factor list');
  clickText('.qz-srs-traj', '轨迹'); await flush(12);
  (function () {
    assert(lastReq('/srs/q1') !== null, '轨迹 reads GET /srs/:qid');
    eq(count('.qz-traj-day'), 2, 'the trajectory renders one node per study day');
    assert(one('.qz-traj-facts').textContent.indexOf('首次答错') >= 0 &&
      one('.qz-traj-facts').textContent.indexOf('回闪 3 次') >= 0,
      'the trajectory head prints firstWrongAt and flashbackCount');
    assert(one('.qz-traj-flash').hidden === true, 'same-day flashbacks start folded');
  })();
  clickText('.qz-traj-flash-h', '同日回闪 1 次'); await flush(2);
  assert(one('.qz-traj-flash').hidden === false, 'the same-day flashbacks expand on demand');
  eq(count('.qz-traj-node'), 3, 'two study days plus one folded flashback render three nodes');
  iconBtn('关闭').click(); await flush(6);
  iconBtn('退出刷题').click(); await flush(10);

  /* 判断题：两个选项，排除键必须缺席。 */
  one('.qz-cta-b.is-review').click(); await flush(12);
  assert(text().indexOf('牙龈炎一定进展为牙周炎') >= 0, 'the review queue starts on the true/false item');
  eq(count('.qz-opt'), 2, 'the true/false item has two options');
  eq(count('.qz-opt-x'), 0, 'a true/false item offers no exclusion key');
  iconBtn('退出刷题').click(); await flush(10);
  /* 停在一个带「返回今日计划」的二级页上：下一段从那里回门户。 */
  clickText('.qz-tab', '专项搜题'); await flush(8);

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
  clickText('.qz-exam-opt', '自定义模考'); await flush(16);
  (function () {
    var bankRow = all('.qz-tree-row.is-bank')[0];
    bankRow.querySelector('.qz-tree-t').click();
  })();
  await flush(6);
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

  /* ── 9. q15 专项回归：防切题串台、相关笔记开关、自动跳题提醒/延时、解析折叠定位、树形单击展开/勾选独立、不全科目顺序、算法说明 ── */
  clickText('.qz-back', '返回今日计划'); await flush(8);

  /* 9.1 选题库树：整库及有下级节点单点行本体只展开/收起；点独立 input 才勾选且不改展开态；无下级叶子单点行本体直接勾选 */
  one('.qz-planpick').click(); await flush(6);
  clickText('.qz-btn', '新建计划'); await flush(10);
  assert(text().indexOf('按题目难度延后到 6–14 天后巩固') >= 0,
    'plan editor shows the updated 6-14 days FSRS explanation');
  assert(text().indexOf('无官方难度标注的题（如部分自定义/佛脚题库）按中等 10 天起步') >= 0,
    'plan editor says what happens to questions without an official difficulty');
  assert(text().indexOf('直接排在 4 天后巩固') < 0,
    'plan editor no longer shows the obsolete 4-day explanation');
  (function () {
    var bankRow = all('.qz-tree-row.is-bank')[0];
    var bankCaret = bankRow.querySelector('.qz-caret');
    eq(bankCaret.getAttribute('aria-expanded'), 'false', 'scope tree bank starts collapsed');
    assert(bankRow.querySelector('.qz-tree-cb') !== null, 'the checkbox sits in an enlarged hit-area wrapper');
    /* #3：点行/标题切换勾选；展开只归 caret。 */
    bankRow.querySelector('.qz-tree-t').click();
  })();
  await flush(4);
  (function () {
    var bankRow = all('.qz-tree-row.is-bank')[0];
    var bankCaret = bankRow.querySelector('.qz-caret');
    var bankCb = bankRow.querySelector('input');
    eq(bankCaret.getAttribute('aria-expanded'), 'false', 'clicking bank row text does not expand it');
    eq(bankCb.checked, true, 'clicking bank row text checks the whole bank');
    bankRow.querySelector('.qz-tree-t').click();
  })();
  await flush(4);
  (function () {
    var bankRow = all('.qz-tree-row.is-bank')[0];
    var bankCb = bankRow.querySelector('input');
    eq(bankCb.checked, false, 'clicking bank row text again unchecks the bank');
    bankRow.querySelector('.qz-caret').click();
  })();
  await flush(4);
  (function () {
    var bankRow = all('.qz-tree-row.is-bank')[0];
    var bankCaret = bankRow.querySelector('.qz-caret');
    var bankCb = bankRow.querySelector('input');
    eq(bankCaret.getAttribute('aria-expanded'), 'true', 'clicking .qz-caret expands the bank');
    eq(bankCb.checked, false, 'clicking .qz-caret does not toggle selection');
    bankCb.click();
    bankCb.checked = true;
    bankCb.dispatch('change', { target: bankCb });
  })();
  await flush(6);
  (function () {
    var bankRow = all('.qz-tree-row.is-bank')[0];
    var bankCaret = bankRow.querySelector('.qz-caret');
    var bankCb = bankRow.querySelector('input');
    eq(bankCb.checked, true, 'clicking bank checkbox checks the whole bank');
    eq(bankCaret.getAttribute('aria-expanded'), 'true', 'clicking bank checkbox keeps bank expanded');
  })();
  clickText('.qz-pill', '自定义顺序'); await flush(4);
  (function () {
    eq(count('.qz-subj-row'), 2, 'whole bank selection lists its finest subject units in custom order');
    assert(all('.qz-subj-row .qz-subj-part').length === 0, 'whole bank subject units are not marked partial');
    var bankCb = all('.qz-tree-row.is-bank')[0].querySelector('input');
    bankCb.click();
    bankCb.checked = false;
    bankCb.dispatch('change', { target: bankCb });
  })();
  await flush(6);
  (function () {
    var l2Row = all('.qz-tree-group')[0].querySelector('.qz-tree-row.is-l2');
    eq(l2Row.querySelector('.qz-caret').getAttribute('aria-expanded'), 'false', 'L2 node starts collapsed');
    l2Row.querySelector('.qz-caret').click();
  })();
  await flush(4);
  (function () {
    var l2Row = all('.qz-tree-group')[0].querySelector('.qz-tree-row.is-l2');
    eq(l2Row.querySelector('.qz-caret').getAttribute('aria-expanded'), 'true',
      'clicking L2 .qz-caret expands its children');
    eq(l2Row.querySelector('input').checked, false,
      'expanding L2 does not check the L2 node');
    /* 点非叶子标题直接切换勾选，再点一次取消，为叶子勾选腾出干净范围。 */
    l2Row.querySelector('.qz-tree-t').click();
  })();
  await flush(4);
  (function () {
    var l2Row = all('.qz-tree-group')[0].querySelector('.qz-tree-row.is-l2');
    eq(l2Row.querySelector('input').checked, true,
      'clicking L2 row text directly checks the L2 node');
    eq(l2Row.querySelector('.qz-caret').getAttribute('aria-expanded'), 'true',
      'checking a non-leaf node keeps its expanded state');
    l2Row.querySelector('.qz-tree-t').click();
  })();
  await flush(4);
  (function () {
    var l2Row = all('.qz-tree-group')[0].querySelector('.qz-tree-row.is-l2');
    eq(l2Row.querySelector('input').checked, false,
      'clicking L2 row text again unchecks it');
    var l3Row = all('.qz-tree-group')[0].querySelector('.qz-tree-row.is-l3');
    l3Row.querySelector('.qz-caret').click();
  })();
  await flush(4);
  (function () {
    var l3Row = all('.qz-tree-group')[0].querySelector('.qz-tree-row.is-l3');
    eq(l3Row.querySelector('.qz-caret').getAttribute('aria-expanded'), 'true',
      'clicking L3 .qz-caret expands its leaf chapters');
    eq(l3Row.querySelector('input').checked, false,
      'expanding L3 does not check the L3 node');
    var leafRow = all('.qz-tree-group')[0].querySelectorAll('.qz-tree-row.is-l4')[0];
    eq(leafRow.querySelector('.qz-caret'), null, 'leaf node has no caret');
    leafRow.querySelector('.qz-tree-t').click();
  })();
  await flush(8);
  (function () {
    var leafRow = all('.qz-tree-group')[0].querySelectorAll('.qz-tree-row.is-l4')[0];
    eq(leafRow.querySelector('input').checked, true, 'clicking leaf row text directly checks the leaf');
    var rows = all('.qz-subj-row');
    eq(rows.length, 1, 'partial chapter selection surfaces its parent subject in subjectOrder');
    assert(rows[0].querySelector('.qz-subj-name').textContent === '医学细胞生物学',
      'partial subject keeps pure title for basicToClinicalRank');
    assert(rows[0].querySelector('.qz-subj-part') !== null &&
      rows[0].querySelector('.qz-subj-part').textContent === '部分',
      'partial subject renders 部分 badge');
    all('.qz-tree-row.is-bank')[1].querySelector('.qz-caret').click();
  })();
  await flush(4);
  (function () {
    all('.qz-tree-group')[1].querySelector('.qz-tree-row.is-l2').querySelector('.qz-caret').click();
  })();
  await flush(4);
  (function () {
    var kaoyanLeaf = all('.qz-tree-group')[1].querySelector('.qz-tree-row.is-l3');
    kaoyanLeaf.querySelector('.qz-tree-t').click();
  })();
  await flush(8);
  (function () {
    eq(count('.qz-subj-row'), 2, 'two partial subjects appear in custom order');
    assert(all('.qz-subj-part').length === 2, 'both partial subjects display 部分 badge');
    all('.qz-subj-row')[1].querySelectorAll('.qz-subj-btn')[0].click();
  })();
  await flush(4);
  (function () {
    assert(all('.qz-subj-row')[0].querySelector('.qz-subj-name').textContent === '口腔颌面外科学',
      'partial subject can move up in subjectOrder');
    var cb0 = all('.qz-subj-row')[0].querySelector('input');
    cb0.checked = false;
    cb0.dispatch('change', { target: cb0 });
  })();
  await flush(4);
  (function () {
    var cb0 = all('.qz-subj-row')[0].querySelector('input');
    cb0.checked = true;
    cb0.dispatch('change', { target: cb0 });
  })();
  await flush(4);
  all('.qz-input')[0].value = '不全科目顺序测试';
  clickText('.qz-btn', '创建计划'); await flush(10);
  (function () {
    var req = lastExactReq('/api/blog/quiz/plans');
    assert(req && req.method === 'POST', 'creating plan with partial subjects submits POST /plans');
    eq(req.body.subjectOrder.join(','), '63,F11',
      'POST /plans submits reordered partial subject ids in subjectOrder');
  })();

  /* 9.2 设置：自动跳题间隔 (#qz-autonext-delay)、自动展开解析 (#qz-auto-expand-explain)
     与展开后自动滑到答案 (#qz-auto-scroll-explain) */
  iconBtn('设置').click(); await flush(6);
  (function () {
    var delaySel = one('#qz-autonext-delay');
    var expCb = one('#qz-auto-expand-explain');
    var scrollCb = one('#qz-auto-scroll-explain');
    var autoCb = one('#qz-auto-next');
    assert(delaySel !== null && expCb !== null && autoCb !== null && scrollCb !== null,
      'settings renders auto-next toggle, delay select, auto-expand explain and auto-scroll toggles');
    eq(delaySel.value, '600', 'autoNextDelayMs defaults to 600');
    eq(delaySel.children.map(function (o) { return o.value; }).join('|'), '300|600|1000|1500|2000',
      'autoNextDelayMs offers 300/600/1000/1500/2000');
    eq(expCb.checked, true, 'autoExpandExplain defaults to true');
    eq(scrollCb.checked, true, 'autoScrollToExplain defaults to true');
    assert(text().indexOf('展开解析后自动滑到答案') >= 0 &&
      text().indexOf('展开解析时自动将答案区滚入视野') >= 0,
      'the auto-scroll toggle explains itself');
    delaySel.value = '1500';
    delaySel.dispatch('change', { target: delaySel });
    assert(text().indexOf('答对后 1.5 秒进入下一题') >= 0,
      'changing autoNextDelayMs updates the auto-next hint dynamically');
    autoCb.checked = true;
    autoCb.dispatch('change', { target: autoCb });
    expCb.checked = false;
    expCb.dispatch('change', { target: expCb });
    scrollCb.checked = false;
    scrollCb.dispatch('change', { target: scrollCb });
  })();
  await flush(8);
  (function () {
    var b = lastReq('/quiz/prefs').body;
    eq(b.autoNext, true, 'autoNext saved true');
    eq(b.autoNextDelayMs, 1500, 'autoNextDelayMs saved 1500');
    eq(b.autoExpandExplain, false, 'autoExpandExplain saved false');
    eq(b.autoScrollToExplain, false, 'autoScrollToExplain saved false');
  })();
  clickText('.qz-btn', '完成'); await flush(4);

  /* 9.3 做题界面：绿色提醒 #qz-autonext-hint + 更多菜单联动 + 关闭自动展开解析 + 折叠控制条 + 定位滚动 */
  clickText('.qz-tab', '章节刷题'); await flush(10);
  clickText('.qz-bank', '口腔专业期末考试题'); await flush(10);
  expand(byText('.qz-acc-h', '大一期末')[0]); await flush(4);
  expand(byText('.qz-node.is-group', '医学细胞生物学')[0].querySelector('.qz-node-h')); await flush(4);
  clickText('.qz-node', '第二章 细胞膜'); await flush(12);
  (function () {
    var hint = one('#qz-autonext-hint');
    assert(hint !== null && hint.hidden === false, 'auto-next hint is visible when autoNext is enabled');
    assert(hint.textContent.indexOf('已开启自动跳题 · 1.5s') >= 0,
      'auto-next hint prints current autoNextDelayMs in seconds');
  })();
  iconBtn('更多').click(); await flush(4);
  (function () {
    var item = byText('.qz-menu-b', '自动跳题')[0];
    assert(item && item.textContent.indexOf('已开 · 1.5s') >= 0,
      'more menu auto-next item shows 已开 · 1.5s');
  })();
  menuClick('自动跳题'); await flush(6);
  assert(one('#qz-autonext-hint').hidden === true, 'toggling autoNext off hides #qz-autonext-hint immediately');

  /* 9.4 快速切题竞态复现：A 题提交后接口挂起期间切到 B 题，A 回包不得改写 B 题状态或把 B 题自动跳走 */
  iconBtn('更多').click(); await flush(4);
  menuClick('自动跳题'); await flush(4);
  assert(one('#qz-autonext-hint').hidden === false, 'autoNext re-enabled via more menu');
  globalThis.__HOLD_NEXT_ANSWER = true;
  all('.qz-opt[data-orig="A"]')[0].click();
  clickText('.qz-btn', '下一题'); await wait(210);
  assert(text().indexOf('载体蛋白') >= 0, 'switched immediately to Q9 while Q8 answer request is pending');
  if (typeof globalThis.__RESOLVE_HELD_ANSWER === 'function') {
    globalThis.__RESOLVE_HELD_ANSWER();
    globalThis.__RESOLVE_HELD_ANSWER = null;
  }
  await flush(12);
  (function () {
    var q9OptA = one('.qz-opt[data-orig="A"]');
    var q9OptB = one('.qz-opt[data-orig="B"]');
    assert(q9OptA && !q9OptA.disabled && !q9OptA.getAttribute('data-state'),
      'stale Q8 response never marks or disables Q9 option A');
    assert(q9OptB && !q9OptB.disabled && !q9OptB.getAttribute('data-state'),
      'stale Q8 response never marks or disables Q9 option B');
    assert(one('#qz-fold') && !one('#qz-fold').classList.contains('is-open'),
      'stale Q8 response never opens Q9 explanation fold');
    assert(text().indexOf('载体蛋白') >= 0, 'stale Q8 response never triggers autoNext away from Q9');
  })();
  /* 验证 1.6 秒内也不会被 Q8 的定时跳题跳走 */
  await wait(1600);
  assert(text().indexOf('载体蛋白') >= 0, 'Q9 stays on screen after delay when Q8 resolved off-screen');

  /* 9.5 触控横滑切题防滞后误触（touchstart 清窗口 / ghost click 吞掉） */
  fireDoc('touchstart', { touches: [{ clientX: 40, clientY: 120 }], target: doc.body });
  fireDoc('touchend', { changedTouches: [{ clientX: 200, clientY: 120 }] });
  await wait(210);
  assert(text().indexOf('细胞膜脂质双层') >= 0, 'swipe right moved back to Q8');
  /* 紧接着如果发生残留触控 click（未经过新 touchstart），应被吞掉；而真实按下 touchstart 后即可正常点击 */
  fireDoc('touchstart', { touches: [{ clientX: 200, clientY: 120 }], target: doc.body });
  fireDoc('touchend', { changedTouches: [{ clientX: 40, clientY: 120 }] });
  await flush(4);
  assert(text().indexOf('载体蛋白') >= 0, 'swipe left moved forward to Q9');
  var answersBeforeGhost = REQUESTS.filter(function (r) { return r.path.indexOf('/quiz/answer') >= 0; }).length;
  one('.qz-opt[data-orig="B"]').dispatch('click', { target: one('.qz-opt[data-orig="B"]'), isTrusted: true, preventDefault: function () {}, stopPropagation: function () {} });
  await flush(4);
  eq(REQUESTS.filter(function (r) { return r.path.indexOf('/quiz/answer') >= 0; }).length, answersBeforeGhost,
    'residual trusted click right after swipe is swallowed');
  await wait(210);
  fireDoc('touchstart', { touches: [{ clientX: 100, clientY: 200 }], target: one('.qz-opt[data-orig="A"]') });

  /* 9.6 autoExpandExplain: false 时答完题先收起解析；autoScrollToExplain 关掉时展开不滚，
     打开时展开必滚。 */
  iconBtn('更多').click(); await flush(4);
  menuClick('自动跳题'); await flush(4);
  one('.qz-opt[data-orig="A"]').click(); await flush(10);
  (function () {
    var fold = one('#qz-fold');
    var tog = one('.qz-fold-toggle');
    assert(fold && !fold.classList.contains('is-open'),
      'with autoExpandExplain=false, explanation fold stays collapsed after answering');
    assert(tog && tog.hidden === false && tog.textContent.indexOf('展开答案与解析') >= 0,
      'fold toggle button renders 展开答案与解析');
    delete one('.qz-imm-scroll')._scrollTo;
    tog.click();
  })();
  await flush(8);
  (function () {
    var fold = one('#qz-fold');
    var tog = one('.qz-fold-toggle');
    assert(fold && fold.classList.contains('is-open'), 'clicking .qz-fold-toggle opens explanation fold');
    assert(tog && tog.textContent.indexOf('收起答案与解析') >= 0 && tog.getAttribute('aria-expanded') === 'true',
      'fold toggle updates text and aria-expanded on open');
    assert(!one('.qz-imm-scroll')._scrollTo,
      'with autoScrollToExplain=false, expanding never scrolls the answer into view');
    tog.click();
  })();
  await flush(4);
  assert(!one('#qz-fold').classList.contains('is-open'), 'clicking .qz-fold-toggle again collapses explanation');
  /* 更多浮层里的快捷开关：打开它，再展开一次就必须滚。 */
  iconBtn('更多').click(); await flush(4);
  (function () {
    var item = byText('.qz-menu-b', '展开滑到答案')[0];
    assert(item && item.textContent.indexOf('关') >= 0, 'the more menu exposes 展开滑到答案 and reports 关');
  })();
  menuClick('展开滑到答案'); await flush(6);
  eq(lastReq('/quiz/prefs').body.autoScrollToExplain, true,
    'the quick toggle persists autoScrollToExplain true');
  (function () {
    delete one('.qz-imm-scroll')._scrollTo;
    one('.qz-fold-toggle').click();
  })();
  await flush(8);
  assert(one('#qz-fold').classList.contains('is-open'), 'the fold opens again');
  assert(one('.qz-imm-scroll')._scrollTo,
    'with autoScrollToExplain=true, expanding scrolls the answer into view');
  /* 9.7 预留开关：relatedNotesEnabled: true 时优先走 /questions/:qid/related-notes */
  BOOT.relatedNotesEnabled = true;
  iconBtn('退出刷题').click(); await wait(210);
  clickText('.qz-back', '返回今日计划'); await flush(12);
  one('.qz-cta-b.is-new').click(); await flush(12);
  all('.qz-opt')[0].click(); await flush(4);
  one('.qz-fold-toggle').click(); await flush(12);
  (function () {
    var relReq = lastReq('/questions/q1/related-notes');
    assert(relReq !== null && relReq.method === 'GET',
      'when relatedNotesEnabled is true, searchNotes calls /questions/:qid/related-notes');
    assert(text().indexOf('口腔笔记 · 牙体解剖') >= 0, 'related notes render when enabled');
    assert(text().indexOf('别称"珐琅质"') >= 0, 'related note snippet entities are decoded');
    assert(text().indexOf('&#34;') < 0, 'no literal entity survives');
    assert(all('a').filter(function (a) { return a.href === '/blog/note-1#h1'; }).length > 0,
      'related note link preserves anchor');
  })();
  delete BOOT.relatedNotesEnabled;

  /* 9.8 旧格式裸 id 回填兜底：plan.subjectOrder 为 ['63'] 而树节点为 'kaoyan:s:63' */
  iconBtn('退出刷题').click(); await wait(210);
  TREES_BY_BANK.kaoyan.nodes[0].nodeId = 'kaoyan:s:63';
  TREES_BY_BANK.kaoyan.nodes[0].children[0].nodeId = 'kaoyan:c:63001';
  PLAN.scope = { banks: [], subjects: ['kaoyan:s:63'], chapters: [] };
  PLAN.subjectOrder = ['63'];
  one('.qz-planpick').click(); await flush(6);
  clickText('.qz-btn', '编辑当前计划'); await flush(10);
  clickText('.qz-pill', '自定义顺序'); await flush(4);
  (function () {
    eq(count('.qz-subj-row'), 1, 'legacy bare subjectOrder id matches prefixed tree node without duplicating');
    assert(one('.qz-subj-row').querySelector('.qz-subj-name').textContent === '口腔颌面外科学',
      'legacy bare id resolves to prefixed subject title');
  })();
  clickText('.qz-btn', '保存修改'); await flush(10);
  (function () {
    var req = lastReq('/api/blog/quiz/plans');
    eq(req.body.subjectOrder.join(','), 'kaoyan:s:63',
      'saving plan upgrades legacy bare subjectOrder id to live prefixed tree node id');
  })();
  TREES_BY_BANK.kaoyan.nodes[0].nodeId = '63';
  TREES_BY_BANK.kaoyan.nodes[0].children[0].nodeId = '63001';
  PLAN.scope = { banks: [], subjects: ['63'], chapters: [] };
  PLAN.subjectOrder = ['63'];

  /* ── 10. 题库管理：章节刷题回归纯净，导入 / 改名 / 删除都在第 7 个页签 ── */
  clickText('.qz-tab', '章节刷题'); await flush(12);
  (function () {
    /* 需求 2：章节刷题只剩「选一个库开刷」，额度卡、导入键与删除键都不再出现在这里。 */
    assert(one('#qz-custom-bank') === null, '章节刷题 no longer renders the 自定义题库 manager card');
    assert(one('.qz-custom-import') === null, '章节刷题 no longer offers 导入自定义题库');
    assert(one('.qz-custom-del-one') === null, '章节刷题 no longer offers 删除自定义题库');
    assert(one('.qz-banks') !== null && count('.qz-bank') >= 6, '章节刷题 keeps the bank grid');
    assert(one('#qz-acc') !== null, '章节刷题 keeps the chapter accordion tree');
  })();
  clickText('.qz-back', '返回今日计划'); await flush(10);
  clickText('.qz-tab', '题库管理'); await flush(10);
  (function () {
    assert(one('.qz-sub-title') !== null && one('.qz-sub-title').textContent === '题库管理',
      '题库管理 opens its own secondary page');
    var card = one('#qz-custom-bank');
    assert(card !== null, '题库管理 renders the 自定义题库 quota card');
    assert(card.textContent.indexOf('已导入 1,200 / 50,000 题') >= 0,
      'the quota card prints the quota as 已导入 X / 50,000 题');
    assert(card.textContent.indexOf('剩余额度 48,800 题') >= 0, 'the quota card prints the remaining quota');
    assert(card.textContent.indexOf('提取码') >= 0, 'the quota card names 提取码 instead of the 佛脚 brand');
    var imp = one('.qz-custom-import');
    assert(imp !== null && imp.textContent === '导入自定义题库', 'the primary action is 导入自定义题库');
    assert(text().indexOf('佛脚题库码') < 0,
      'the 题库管理 page never prints 佛脚题库码 outside the import dialog');
    assert(one('.qz-empty') !== null && one('.qz-empty').textContent.indexOf('还没有自定义题库') >= 0,
      'an empty 我的自定义题库 shows a friendly empty state');
  })();
  (function () {
    var off = one('#qz-official-list');
    assert(off !== null, '题库管理 lists the official banks');
    eq(off.querySelectorAll('.qz-bankrow').length, 6, 'the official list holds all 6 built-in banks');
    assert(off.textContent.indexOf('口腔专业期末考试题') >= 0, 'the official list names each bank');
    assert(off.textContent.indexOf('官方内置 · 不可修改') >= 0,
      'every official row is marked 官方内置 · 不可修改');
    eq(off.querySelectorAll('.qz-custom-rename-one').length, 0, 'official banks cannot be renamed');
    eq(off.querySelectorAll('.qz-custom-del-one').length, 0, 'official banks cannot be deleted');
  })();
  one('.qz-custom-import').click(); await flush(6);
  (function () {
    assert(one('.qz-dialog-h') !== null && one('.qz-dialog-h').textContent.indexOf('导入自定义题库') >= 0,
      'the import workbench dialog opened');
    assert(one('#qz-custom-mode-file') !== null && one('#qz-custom-mode-fojiao') !== null,
      'the workbench offers both 文件 / 文本导入 and 佛脚题库码获取');
    eq(one('#qz-custom-mode-fojiao').textContent, '佛脚题库码获取',
      'inside the workbench the 佛脚题库码获取 mode keeps its original name');
    assert(text().indexOf('佛脚题库码') >= 0,
      'inside the workbench the 佛脚题库码 label is kept');
    var chunk = one('#qz-custom-chunk');
    assert(chunk !== null, 'the workbench renders the 分章方式 select');
    eq(chunk.value, '100', '分章方式 defaults to 每 100 题');
    eq(chunk.children.map(function (o) { return o.value; }).join('|'), '0|50|100',
      '分章方式 offers 原章节 / 50 / 100');
    eq(one('#qz-custom-strip').checked, true, '清理题干开头的原始题号 defaults to on');
    assert(one('#qz-custom-file') !== null && one('#qz-custom-text') !== null,
      'the file picker and the paste box are both present');
    assert(one('#qz-custom-fojiao').placeholder.indexOf('xVoFBRYx') >= 0,
      'the 佛脚 code input carries the 8-digit example placeholder');
    assert(one('#qz-custom-preview').hidden === true, 'the preview area starts hidden');
    assert(one('.qz-custom-commit').hidden === true, '确认导入 stays hidden until a preview lands');
  })();
  /* Step 1a：粘贴文本预览。 */
  one('#qz-custom-text').value = '[{"stem":"牙冠最外层的组织是？","answer":"A"}]';
  clickText('.qz-btn', '解析并预览'); await flush(10);
  (function () {
    var req = lastReq('/custom-banks/preview');
    assert(req && req.method === 'POST', '解析并预览 POSTs /custom-banks/preview');
    assert(req.body && req.body.source === 'text' && req.body.rawText.indexOf('牙冠最外层') >= 0,
      'the pasted text travels as source=text with rawText');
    assert(req.body.chunkSize === 100 && req.body.stripLeadNumber === true,
      'the preview carries chunkSize and stripLeadNumber');
    var box = one('#qz-custom-preview');
    assert(box !== null && box.hidden === false, 'the preview area opens once the parse lands');
    assert(box.textContent.indexOf('共解析 62 题 · 可导入 60 题') >= 0,
      'the preview summarises 共解析 X 题 · 可导入 Y 题');
    assert(box.textContent.indexOf('跳过 2 题') >= 0, 'the preview states how many questions were skipped');
    eq(one('.qz-custom-types').querySelectorAll('.qz-pill').length, 3, 'the preview lists one pill per question type');
    assert(one('.qz-custom-types').textContent.indexOf('单选题 40') >= 0,
      'the type pills print 题型 + 数量');
    assert(box.textContent.indexOf('额度 1,200 到 1,260 / 50,000 题') >= 0,
      'the preview prints the quota before and after the import');
    eq(count('.qz-sample'), 3, 'the preview renders one sample card per type');
    assert(one('.qz-sample').textContent.indexOf('牙冠最外层的组织是') >= 0,
      'a sample card renders the real stem');
    assert(one('.qz-sample').textContent.indexOf('牙釉质') >= 0, 'a sample card renders its options');
    assert(one('.qz-sample-fold-b').hidden === true, 'the preset answer starts folded');
    assert(one('.qz-custom-commit').hidden === false && one('.qz-custom-commit').disabled === false,
      '确认导入 becomes available once the quota check passes');
  })();
  clickText('.qz-sample-fold-h', '查看预设答案与解析'); await flush(2);
  assert(one('.qz-sample-fold-b').hidden === false, 'the preset answer opens on demand');
  /* Step 1b：文件预览走 FormData（二进制与 GBK CSV 只能原样上传）。 */
  if (typeof File !== 'undefined') {
    (function () {
      var input = one('#qz-custom-file');
      input.files = [new File(['stem,answer\n牙冠最外层,A\n'], 'bank.csv', { type: 'text/csv' })];
      input.dispatch('change', { target: input });
    })();
    await flush(2);
    clickText('.qz-btn', '解析并预览'); await flush(10);
    (function () {
      var req = lastReq('/custom-banks/preview');
      assert(req && req.body instanceof FormData, 'a chosen file is uploaded as multipart FormData');
      eq(req.body.get('source'), 'file', 'the FormData carries source=file');
      eq(req.body.get('file').name, 'bank.csv', 'the FormData carries the file itself');
      assert(one('#qz-custom-preview').textContent.indexOf('CSV') >= 0,
        'the preview reports the detected CSV format');
    })();
  }
  /* Step 1c：佛脚题库码；额度不足时必须拦住确认键。 */
  one('#qz-custom-mode-fojiao').click(); await flush(2);
  one('#qz-custom-fojiao').value = 'OVERLIMIT';
  clickText('.qz-btn', '解析并预览'); await flush(10);
  (function () {
    var req = lastReq('/custom-banks/preview');
    assert(req.body && req.body.source === 'fojiao' && req.body.fojiaoCode === 'OVERLIMIT',
      'the 佛脚 code travels as source=fojiao with fojiaoCode');
    assert(one('.qz-custom-quota-bar').classList.contains('is-over'),
      'an over-quota preview highlights the quota bar');
    assert(one('#qz-custom-preview').textContent.indexOf('超出 50,000 题自定义额度') >= 0,
      'an over-quota preview tells the reader to ask the owner for more room');
    assert(one('.qz-custom-commit').disabled === true &&
      one('.qz-custom-commit').textContent === '额度不足，无法导入',
      'an over-quota preview disables 确认导入');
  })();
  /* Step 2：正常佛脚码，确认导入。 */
  one('#qz-custom-name').value = '';
  one('#qz-custom-fojiao').value = 'xVoFBRYx';
  clickText('.qz-btn', '解析并预览'); await flush(10);
  assert(one('#qz-custom-name').value === '佛脚 · 口腔内科 300 题',
    'the suggested bank name fills the name field when it is empty');
  clickText('.qz-btn', '确认导入'); await flush(14);
  (function () {
    var req = lastReq('/custom-banks/import');
    assert(req && req.method === 'POST', '确认导入 POSTs /custom-banks/import');
    assert(req.body && req.body.previewToken === 'tok-1', 'the commit carries the previewToken');
    assert(req.body.chunkSize === 100 && req.body.stripLeadNumber === true,
      'the commit carries chunkSize and stripLeadNumber');
    assert(one('.qz-veil.is-leaving') !== null, 'the workbench starts fading out after a successful import');
    assert(text().indexOf('已导入 60 题') >= 0, 'the reader is told how many questions landed');
    var card = one('#qz-custom-bank');
    assert(card !== null && card.textContent.indexOf('已导入 1,260 / 50,000 题') >= 0,
      'the quota card refreshes the quota after the import');
    var list = one('#qz-custom-list');
    assert(list !== null, 'the imported bank lands in 我的自定义题库');
    eq(list.querySelectorAll('.qz-bankrow').length, 1, '我的自定义题库 holds exactly the imported bank');
    assert(list.textContent.indexOf('佛脚 · 口腔内科 300 题') >= 0, 'the new row names the imported bank');
    assert(list.textContent.indexOf('60 题') >= 0, 'the new row prints the imported question count');
    var badge = byText('.qz-bank-custom', '自定义');
    eq(badge.length, 1, 'the imported bank carries a 自定义 badge');
  })();
  await wait(240);
  assert(one('.qz-dialog') === null, 'the workbench is gone after its fade-out');
  /* 改名：预填原名，回车提交一次 PATCH，界面同步换名字。 */
  (function () {
    var ren = one('.qz-custom-rename-one');
    assert(ren !== null && ren.textContent === '重命名', 'each custom row offers 重命名');
  })();
  one('.qz-custom-rename-one').click(); await flush(6);
  (function () {
    var input = one('#qz-custom-rename');
    assert(input !== null && input.value === '佛脚 · 口腔内科 300 题',
      'the rename dialog prefills the current name');
  })();
  one('#qz-custom-rename').value = '口腔内科冲刺 300 题';
  one('#qz-custom-rename').dispatch('keydown', { key: 'Enter' }); await flush(14);
  (function () {
    var req = lastReq('/custom-banks/mine');
    assert(req && req.method === 'PATCH', '回车提交 PATCHes /custom-banks/:bankKey');
    assert(req.body && req.body.name === '口腔内科冲刺 300 题', 'the PATCH carries the new name');
    assert(text().indexOf('已重命名为《口腔内科冲刺 300 题》') >= 0, 'the rename reports the new name');
    var list = one('#qz-custom-list');
    assert(list !== null && list.textContent.indexOf('口腔内科冲刺 300 题') >= 0,
      'the custom list shows the new name without a reload');
    assert(text().indexOf('佛脚 · 口腔内科 300 题') < 0, 'the old name is gone from the page');
  })();
  await wait(240);
  /* 删除：一行一个「删除自定义题库」，二次确认后释放额度。 */
  (function () {
    var del = one('.qz-custom-del-one');
    assert(del !== null && del.textContent === '删除自定义题库',
      'the custom row delete button is named 删除自定义题库');
  })();
  one('.qz-custom-del-one').click(); await flush(6);
  (function () {
    assert(text().indexOf('删除《口腔内科冲刺 300 题》并释放 60 题额度') >= 0,
      'the confirmation states the bank name and the quota it frees');
    assert(text().indexOf('该库下的做题与记忆记录也会一并清理') >= 0,
      'the confirmation warns about the records it also clears');
  })();
  one('.qz-custom-del-ok').click(); await flush(14);
  (function () {
    var req = lastReq('/custom-banks/mine');
    assert(req && req.method === 'DELETE', '确认删除 DELETEs /custom-banks/:bankKey');
    assert(text().indexOf('已删除《口腔内科冲刺 300 题》，释放 60 题额度') >= 0,
      'the delete reports the quota it freed');
    assert(one('#qz-custom-bank').textContent.indexOf('已导入 1,200 / 50,000 题') >= 0,
      'the quota card refreshes the quota after the delete');
    assert(one('#qz-custom-list') === null, 'the deleted bank leaves 我的自定义题库');
    eq(byText('.qz-bank-custom', '自定义').length, 0, 'the deleted bank drops its 自定义 badge');
    assert(one('.qz-empty') !== null, '我的自定义题库 falls back to the empty state');
  })();

  /* ══════════════════════════════════════════════════════════════════════════
     q19 新功能回归：#6 批注高亮、#2 纠错、#3/#21 范围树与预警、#8/#9/#10/#13/#14
     计划设置、#7/#12 回闪与已会、#17 错题本分页与全量重刷。
     ══════════════════════════════════════════════════════════════════════════ */
  async function repaintHome() {
    var back = byText('.qz-back', '返回今日计划')[0];
    if (back) { back.click(); await flush(8); return; }
    clickText('.qz-tab', '章节刷题'); await flush(6);
    clickText('.qz-back', '返回今日计划'); await flush(8);
  }

  /* ── q19-A. #6 划词高亮、气泡、便签窗与整题笔记 ── */
  await repaintHome();
  clickText('.qz-tab', '专项搜题'); await flush(6);
  all('.qz-input')[0].value = '牙';
  clickText('.qz-btn', '搜索'); await flush(10);
  rowButtons()[0].click(); await flush(14);
  (function () {
    var stemHtml = one('.qz-qstem').innerHTML;
    assert(stemHtml.indexOf('qz-ann-ln') >= 0, 'stem lines are wrapped in .qz-ann-ln spans');
    assert(stemHtml.indexOf('class="qz-hl qz-hl-n2"') >= 0 && stemHtml.indexOf('data-ann-id="101"') >= 0,
      'valid annotation renders <mark class="qz-hl qz-hl-n2" data-ann-id="101"> in the stem');
    assert(stemHtml.indexOf('qz-ann-badge') >= 0, 'highlight carries a superscript badge');
    assert(stemHtml.indexOf('>牙冠<sup') >= 0, 'the highlighted rune range matches the quote');
    assert(one('.qz-ann-panel') === null && one('.qz-ann-sel') === null && one('.qz-ann-mode-btn') === null,
      'the old inline annotation panel and selection sliders are removed');
    assert(byText('.qz-btn', '划词高亮').length === 0 && byText('.qz-btn', '高亮标记与笔记').length === 0,
      'the old inline highlight buttons are gone');
    var trig = one('.qz-note-trigger');
    assert(trig !== null && trig.classList.contains('has-note'), 'corner 笔记 trigger lights up when annotations exist');
  })();
  /* 整题笔记模式：无颜色点、无引用块；失配批注以紧凑列表出现并可删除 */
  one('.qz-note-trigger').click(); await flush(6);
  (function () {
    var sticky = one('#qz-sticky');
    assert(sticky !== null, 'corner 笔记 opens #qz-sticky');
    assert(one('.qz-sticky-title').textContent === '整题笔记', 'note mode title is 整题笔记');
    assert(sticky.querySelector('.qz-ann-swatch') === null, 'note mode has no colour swatches');
    assert(sticky.querySelector('.qz-sticky-quote') === null, 'note mode has no quote block');
    assert(sticky.textContent.indexOf('写想法') < 0 && sticky.textContent.indexOf('avatar') < 0,
      'sticky note carries no avatar or 写想法 button');
    var stale = one('.qz-sticky-stale');
    assert(stale !== null && stale.textContent.indexOf('原文锚点已更新 · 历史批注摘录') >= 0 &&
      stale.textContent.indexOf('旧批注') >= 0,
      'stale orphaned annotations render in a compact list with delete buttons');
    assert(doc.activeElement === one('.qz-sticky-ta'), 'opening an empty note focuses the textarea');
    var ta = one('.qz-sticky-ta');
    ta.value = '整题记法';
    ta.dispatch('input', { target: ta });
    one('#qz-sticky-close').click();
  })();
  await flush(14);
  (function () {
    var req = lastReq('/meta');
    assert(req && req.method === 'POST' && req.body && req.body.noteText === '整题记法',
      'closing the note flushes noteText to /meta');
    assert(one('#qz-sticky') === null, 'closing removes #qz-sticky');
  })();
  /* 再次打开已有笔记不自动聚焦；清空笔记 */
  one('.qz-note-trigger').click(); await flush(6);
  (function () {
    var ta = one('.qz-sticky-ta');
    eq(ta.value, '整题记法', 'existing note text is echoed in the sticky note');
    assert(doc.activeElement !== ta, 'opening an existing note never pops the keyboard');
    one('#qz-sticky-clear').click();
  })();
  await flush(14);
  (function () {
    var req = lastReq('/meta');
    assert(req && req.body && req.body.noteText === '', 'clear-note icon saves an empty noteText');
    one('.qz-sticky-stale-del').click();
  })();
  await flush(14);
  (function () {
    var req = lastReq('/annotations/102');
    assert(req && req.method === 'DELETE', 'deleting a stale annotation DELETEs /annotations/:id');
    assert(one('.qz-sticky-stale') === null, 'the stale list disappears after deletion');
    one('#qz-sticky-close').click();
  })();
  await flush(8);
  /* 点击已有高亮 mark 打开「标注」模式：无头像/昵称/时间戳，有 4 色点与引用块 */
  (function () {
    var mk = doc.createElement('mark');
    mk.className = 'qz-hl qz-hl-n2';
    mk.setAttribute('data-ann-id', '101');
    one('.qz-qstem').appendChild(mk);
    mk.click();
  })();
  await flush(6);
  (function () {
    var sticky = one('#qz-sticky');
    assert(sticky !== null && one('.qz-sticky-title').textContent === '标注',
      'clicking a highlight opens #qz-sticky in 标注 mode');
    assert(sticky.querySelectorAll('.qz-ann-swatch').length === 4, '标注 mode offers four colour swatches');
    assert(one('.qz-sticky-quote') !== null && one('.qz-sticky-quote').textContent.indexOf('牙冠') >= 0,
      '标注 mode renders the quote block');
    assert(sticky.textContent.indexOf('写想法') < 0 && sticky.textContent.indexOf('2026') < 0,
      '标注 mode carries no timestamp or 写想法 button');
    var ta = one('.qz-sticky-ta');
    eq(ta.value, '先看牙冠', 'annotation note is echoed in the sticky note');
    assert(doc.activeElement !== ta, 'opening an already-written highlight does not focus the textarea');
    var sw = sticky.querySelectorAll('.qz-ann-swatch').filter(function (n) { return n.classList.contains('is-n4'); })[0];
    assert(sw !== null, 'four colour swatches exist in 标注 mode');
    sw.click();
  })();
  await flush(14);
  (function () {
    var req = lastReq('/annotations/101');
    assert(req && req.method === 'PATCH' && req.body && req.body.color === 'n4',
      'clicking a colour swatch live-PATCHes the annotation colour');
    var ta = one('.qz-sticky-ta');
    ta.value = '先看牙冠再排除';
    ta.dispatch('input', { target: ta });
    one('#qz-sticky-close').click();
  })();
  await flush(16);
  (function () {
    var patches = REQUESTS.filter(function (r) { return r.path.indexOf('/annotations/101') >= 0 && r.method === 'PATCH'; });
    var lastPatch = patches[patches.length - 1];
    assert(lastPatch && lastPatch.body && lastPatch.body.note === '先看牙冠再排除',
      'closing 标注 mode auto-saves the edited note via PATCH');
    assert(one('#qz-sticky') === null, 'closing removes the sticky note window');
  })();
  /* 删除高亮：即时取消防抖并 DELETE，随后角标变暗 */
  (function () {
    var mk = doc.createElement('mark');
    mk.className = 'qz-hl qz-hl-n4';
    mk.setAttribute('data-ann-id', '101');
    one('.qz-qstem').appendChild(mk);
    mk.click();
  })();
  await flush(6);
  one('#qz-sticky-del').click();
  await flush(16);
  (function () {
    var req = lastReq('/annotations/101');
    assert(req && req.method === 'DELETE', 'delete-highlight icon DELETEs /annotations/:id');
    assert(rawHtml().indexOf('data-ann-id="101"') < 0, 'the deleted highlight mark leaves the stem');
    var dot = one('.qz-note-trigger-dot');
    assert(dot && dot.hidden === true, 'clearing noteText and deleting annotations dims the corner badge');
  })();
  /* 划词气泡：定位在选区下方，按钮 mousedown preventDefault，高亮与标注快照 */
  function appendMockLine(host, lineIdx, text) {
    var ln = doc.createElement('span');
    ln.className = 'qz-ann-ln';
    ln.setAttribute('data-ann-line', String(lineIdx));
    var tn = doc.createTextNode(text);
    ln.appendChild(tn);
    host.appendChild(ln);
    return { line: ln, text: tn };
  }
  function mockSelection(anchorNode, anchorOffset, focusNode, focusOffset, rect) {
    return {
      isCollapsed: false, rangeCount: 1,
      anchorNode: anchorNode, anchorOffset: anchorOffset,
      focusNode: focusNode, focusOffset: focusOffset,
      getRangeAt: function () {
        return { getBoundingClientRect: function () { return rect; } };
      }
    };
  }
  (function () {
    var host = one('.qz-qstem');
    var m = appendMockLine(host, 0, '牙冠最外层的组织是？');
    var rect = { left: 100, top: 200, width: 80, height: 20, right: 180, bottom: 220 };
    window.getSelection = function () { return mockSelection(m.text, 0, m.text, 2, rect); };
    host.dispatch('mouseup', { target: host });
  })();
  await flush(6);
  (function () {
    var bub = one('#qz-ann-bubble');
    assert(bub !== null, 'mouseup selection opens #qz-ann-bubble');
    assert(bub.style.left !== '' && bub.style.top !== '', 'bubble is positioned fixed near the selection rect');
    assert(parseInt(bub.style.top, 10) >= 228, 'bubble sits right below the selection rect');
    var hl = one('.qz-ann-bubble-hl');
    var prevented = false;
    hl.dispatch('mousedown', { target: hl, preventDefault: function () { prevented = true; } });
    assert(prevented, 'bubble buttons preventDefault on mousedown so selection survives');
    hl.click();
  })();
  await flush(14);
  (function () {
    var req = lastReq('/annotations');
    assert(req && req.method === 'POST', 'bubble 高亮 POSTs /annotations');
    assert(req.body && req.body.anchorKey === 'q1' && req.body.qid === 'q1' && req.body.field === 'stem',
      'stem annotation binds to qid as anchorKey');
    assert(req.body.line === 0 && req.body.startRune === 0 && req.body.endRune === 2,
      'the rune offsets travel with the annotation');
    assert(req.body.quote === '牙冠' && req.body.tail.indexOf('最外') === 0,
      'quote and tail are captured for re-anchoring');
    assert(req.body.color === 'n1' && req.body.note === '', 'pure highlight defaults to n1 with empty note');
    assert(rawHtml().indexOf('qz-hl-n1') >= 0 && rawHtml().indexOf('data-ann-id="201"') >= 0,
      'the saved highlight renders in the stem with its colour class');
  })();
  /* [标注]：创建高亮并立即打开可输入的标注便签；POST 未返回先输入并关闭也不丢 */
  (function () {
    var host = one('.qz-qstem');
    var m = appendMockLine(host, 0, '牙冠最外层的组织是？');
    var rect = { left: 100, top: 200, width: 80, height: 20, right: 180, bottom: 220 };
    window.getSelection = function () { return mockSelection(m.text, 2, m.text, 5, rect); };
    globalThis.__HOLD_ANN_POST = true;
    host.dispatch('mouseup', { target: host });
  })();
  await flush(4);
  one('.qz-ann-bubble-note').click();
  await flush(4);
  (function () {
    var sticky = one('#qz-sticky');
    assert(sticky !== null && one('.qz-sticky-title').textContent === '标注',
      'bubble 标注 opens #qz-sticky in 标注 mode immediately');
    assert(one('.qz-sticky-quote').textContent.indexOf('最外层') >= 0, 'quote block shows the selected text');
    var ta = one('.qz-sticky-ta');
    assert(doc.activeElement === ta, 'newly created 标注 focuses the textarea for typing');
    ta.value = '标注内容';
    ta.dispatch('input', { target: ta });
    one('#qz-sticky-close').click();
  })();
  await flush(8);
  (function () {
    var patches = REQUESTS.filter(function (r) { return r.path.indexOf('/annotations/202') >= 0 && r.method === 'PATCH'; });
    eq(patches.length, 0, 'PATCH waits for the creating POST to return its id');
    assert(typeof globalThis.__RESOLVE_ANN_POST === 'function', 'the held POST resolver exists');
    globalThis.__RESOLVE_ANN_POST();
  })();
  await flush(24);
  (function () {
    var posts = REQUESTS.filter(function (r) { return r.path.indexOf('/annotations') >= 0 && r.method === 'POST'; });
    var lastPost = posts[posts.length - 1];
    assert(lastPost && lastPost.body && lastPost.body.quote === '最外层', '标注 POST carries the selected quote');
    var req = lastReq('/annotations/202');
    assert(req && req.method === 'PATCH' && req.body && req.body.note === '标注内容',
      'the queued PATCH runs after the creating POST resolves');
    assert(one('#qz-sticky') === null, 'sticky note closes cleanly after flush');
  })();
  /* 重叠确认：保留 / 替换 */
  (function () {
    var host = one('.qz-qstem');
    var m = appendMockLine(host, 0, '牙冠最外层的组织是？');
    var rect = { left: 100, top: 200, width: 80, height: 20, right: 180, bottom: 220 };
    window.getSelection = function () { return mockSelection(m.text, 2, m.text, 5, rect); };
    host.dispatch('mouseup', { target: host });
  })();
  await flush(4);
  one('.qz-ann-bubble-hl').click(); await flush(6);
  (function () {
    assert(text().indexOf('选区与已有高亮重叠，是否替换？') >= 0, 'overlapping highlight asks before replacing');
  })();
  var beforeOverlapPosts = REQUESTS.filter(function (r) { return r.path.indexOf('/annotations') >= 0 && r.method === 'POST'; }).length;
  clickText('.qz-btn', '保留'); await flush(6);
  (function () {
    var after = REQUESTS.filter(function (r) { return r.path.indexOf('/annotations') >= 0 && r.method === 'POST'; }).length;
    eq(after, beforeOverlapPosts, 'choosing 保留 does not post a replacement');
  })();
  (function () {
    var host = one('.qz-qstem');
    var m = appendMockLine(host, 0, '牙冠最外层的组织是？');
    var rect = { left: 100, top: 200, width: 80, height: 20, right: 180, bottom: 220 };
    window.getSelection = function () { return mockSelection(m.text, 2, m.text, 5, rect); };
    host.dispatch('mouseup', { target: host });
  })();
  await flush(4);
  one('.qz-ann-bubble-hl').click(); await flush(6);
  clickText('.qz-btn', '替换'); await flush(24);
  (function () {
    var del = lastReq('/annotations/202');
    assert(del && del.method === 'DELETE', 'choosing 替换 deletes the overlapping annotation first');
    var posts = REQUESTS.filter(function (r) { return r.path.indexOf('/annotations') >= 0 && r.method === 'POST' && r.body && r.body.qid === 'q1'; }).length;
    eq(posts, 3, 'choosing 替换 posts the new annotation');
    assert(rawHtml().indexOf('data-ann-id="203"') >= 0, 'the replacement highlight renders');
  })();
  delete window.getSelection;
  iconBtn('退出刷题').click(); await flush(10);
  /* 共用病例批注绑定 groupKey：打开 final/F111 的 Q5，点击 mark 打开标注便签 */
  await repaintHome();
  clickText('.qz-tab', '章节刷题'); await flush(8);
  clickText('.qz-bank', '口腔专业期末考试题'); await flush(8);
  expand(byText('.qz-acc-h', '大一期末')[0]); await flush(4);
  expand(byText('.qz-node.is-group', '医学细胞生物学')[0].querySelector('.qz-node-h')); await flush(4);
  clickText('.qz-node', '第一章 绪论'); await flush(14);
  (function () {
    var caseHtml = one('.qz-case-b').innerHTML;
    assert(caseHtml.indexOf('qz-hl-n3') >= 0 && caseHtml.indexOf('data-ann-id="103"') >= 0,
      'a case annotation binds to groupKey and renders inside the shared case block');
    assert(caseHtml.indexOf('qz-ann-badge') >= 0, 'case highlight carries a superscript badge');
    var mk = doc.createElement('mark');
    mk.className = 'qz-hl qz-hl-n3';
    mk.setAttribute('data-ann-id', '103');
    one('.qz-case-b').appendChild(mk);
    mk.click();
  })();
  await flush(6);
  (function () {
    assert(one('#qz-sticky') !== null && one('.qz-sticky-title').textContent === '标注',
      'clicking a case highlight opens 标注 mode');
    assert(one('.qz-sticky-quote').textContent.indexOf('右下后牙痛') >= 0,
      'case annotation quote appears in the sticky note');
    one('#qz-sticky-close').click();
  })();
  await flush(8);
  iconBtn('退出刷题').click(); await flush(10);
  /* ── q19-B. #2 题目纠错与站长纠错管理 ── */
  await repaintHome();
  clickText('.qz-tab', '专项搜题'); await flush(6);
  all('.qz-input')[0].value = '牙';
  clickText('.qz-btn', '搜索'); await flush(10);
  (function () {
    var fb = all('.qz-res-row')[0].querySelector('.qz-fb-btn');
    assert(fb !== null && fb.textContent === '纠错', 'each search row offers a 纠错 button');
    fb.click();
  })();
  await flush(6);
  (function () {
    assert(text().indexOf('题目纠错') >= 0, 'the feedback dialog opens');
    eq(count('.qz-fb-cat'), 5, 'the feedback dialog offers five categories');
    clickText('.qz-fb-cat', '题干有误');
    one('.qz-fb-detail').value = '题干少了一个字';
    one('.qz-fb-send').click();
  })();
  await flush(12);
  (function () {
    var req = lastReq('/api/blog/quiz/feedback');
    assert(req && req.method === 'POST', 'submitting feedback POSTs /feedback');
    assert(req.body && req.body.qid === 'q1' && req.body.bankId === 'kaoyan' && req.body.category === 'stem',
      'the feedback carries qid, bankId and category');
    eq(req.body.detail, '题干少了一个字', 'the feedback carries the detail');
    assert(text().indexOf('已提交给站长，感谢反馈') >= 0, 'the reader is thanked');
  })();
  /* 私有 c_* 题库硬拦截 */
  (function () {
    all('.qz-input')[0].value = '私有题';
    clickText('.qz-btn', '搜索');
  })();
  await flush(10);
  (function () {
    var before = REQUESTS.filter(function (r) { return r.path.indexOf('/feedback') >= 0 && r.method === 'POST'; }).length;
    var fb = all('.qz-res-row')[0].querySelector('.qz-fb-btn');
    assert(fb !== null, 'the private-bank row also has a 纠错 button');
    fb.click();
    var after = REQUESTS.filter(function (r) { return r.path.indexOf('/feedback') >= 0 && r.method === 'POST'; }).length;
    eq(after, before, 'a private c_* bank never POSTs /feedback');
    assert(text().indexOf('私有自定义题库暂不支持向站长报错') >= 0,
      'private custom banks are intercepted with a clear message');
  })();
  await flush(4);
  /* 站长入口与纠错管理 */
  await repaintHome();
  assert(one('.qz-fb-admin-btn') === null, 'non-owner profiles do not see 纠错管理');
  BOOT.isOwner = true;
  await repaintHome();
  (function () {
    var btn = one('.qz-fb-admin-btn');
    assert(btn !== null && btn.textContent === '纠错管理', 'Bootstrap.isOwner shows the 纠错管理 entry');
    btn.click();
  })();
  await flush(12);
  (function () {
    var req = lastReq('/feedback?scope=admin');
    assert(req && req.method === 'GET', 'the admin inbox GETs /feedback?scope=admin');
    assert(one('.qz-fb-row') !== null && one('.qz-fb-row').textContent.indexOf('答案应为 B') >= 0,
      'the admin inbox renders filed reports');
  })();
  one('.qz-fb-resolve').click(); await flush(14);
  (function () {
    var req = lastReq('/feedback/7');
    assert(req && req.method === 'PATCH', 'resolving a report PATCHes /feedback/:id');
    eq(req.body.status, 'resolved', 'the PATCH marks the report resolved');
    assert(one('.qz-fb-row').textContent.indexOf('已处理') >= 0, 'the row updates to 已处理');
  })();
  iconBtn('关闭').click(); await flush(6);
  BOOT.isOwner = false;
  await repaintHome();
  assert(one('.qz-fb-admin-btn') === null, 'turning isOwner off hides 纠错管理 again');

  /* ── q19-C. #3/#21 范围树整行勾选、跨库同名联动、低题量预警、诚实完成文案 ── */
  TREES_BY_BANK.final.nodes[0].children.push({
    nodeId: 'F13', bankKey: 'final', parentId: 'F1', title: '口腔颌面外科学（120分）', identityId: 'F13',
    level: 2, sortOrder: 3, questionCount: 50, doneCount: 0, correctCount: 0, wrongCount: 0,
    children: [{ nodeId: 'F131', bankKey: 'final', parentId: 'F13', title: '第一章 总论', identityId: 'F131', level: 3, sortOrder: 1, questionCount: 50, doneCount: 0, correctCount: 0, wrongCount: 0 }]
  });
  one('.qz-planpick').click(); await flush(6);
  clickText('.qz-btn', '新建计划'); await flush(12);
  /* 先选 kaoyan 学科 63，再整选 final 库并反选同名学科 F13 */
  (function () {
    all('.qz-tree-row.is-bank')[1].querySelector('.qz-caret').click();
  })();
  await flush(4);
  (function () {
    var kaoyanSub = all('.qz-tree-group')[1].querySelector('.qz-tree-row.is-l2');
    kaoyanSub.querySelector('.qz-tree-t').click();
  })();
  await flush(8);
  (function () {
    var finalBank = all('.qz-tree-row.is-bank')[0];
    finalBank.querySelector('.qz-tree-t').click();
  })();
  await flush(8);
  (function () {
    all('.qz-tree-row.is-bank')[0].querySelector('.qz-caret').click();
  })();
  await flush(4);
  (function () {
    all('.qz-tree-group')[0].querySelector('.qz-tree-row.is-l2').querySelector('.qz-caret').click();
  })();
  await flush(4);
  (function () {
    var f13 = all('.qz-tree-group')[0].querySelectorAll('.qz-tree-row.is-l3').filter(function (r) {
      return r.textContent.indexOf('口腔颌面外科学（120分）') >= 0;
    })[0];
    assert(f13 !== undefined, 'the same-name subject node is rendered');
    f13.querySelector('.qz-tree-t').click();
  })();
  await flush(8);
  (function () {
    assert(text().indexOf('检测到其他已选题库也包含『口腔颌面外科学（120分）』，是否一并排除？') >= 0,
      'unchecking a subject prompts to exclude same-name subjects in other selected banks');
    one('.qz-link-uncheck-ok').click();
  })();
  await flush(10);
  await wait(250);
  (function () {
    var est = lastReq('/plans/estimate');
    var subj = (est.body.scope.subjects || []).slice().sort().join(',');
    eq(subj, 'F11,F12', 'splitSiblings keeps the other subjects of the bank and removes the linked subject');
    eq((est.body.scope.banks || []).join(','), '', 'the whole-bank selection is split into subject entries');
    assert((est.body.scope.subjects || []).indexOf('63') < 0,
      'the same-name subject in the other bank is excluded too');
  })();
  /* 低题量 / 题型筛选黄色预警 */
  globalThis.__EST_OVERRIDE = {
    count: 5, totalInScope: 5, learnedInScope: 0, unlearned: 5,
    byTypeBreakdown: [], scopeHintCode: 'filtered_by_type'
  };
  clickText('.qz-pill', '单选'); await flush(10);
  await wait(250);
  (function () {
    assert(one('#qz-est-warn').hidden === false, 'the estimate warning becomes visible');
    assert(one('#qz-est-warn').textContent.indexOf('受细分题型筛选影响，可用新题仅剩 5 题') >= 0,
      'the yellow warning names the type filter and real remaining count');
    assert(one('#qz-est-warn').textContent.indexOf('少于每日新学 20 题') >= 0,
      'the warning compares against dailyNew');
  })();
  globalThis.__EST_OVERRIDE = null;
  clickText('.qz-pill', '单选'); await flush(10);
  await wait(250);
  assert(one('#qz-est-warn').hidden === true, 'the warning hides when the scope is healthy again');
  clickText('.qz-btn', '取消'); await flush(6);
  /* 首页完成文案：全部学完 vs 今日配额完成 */
  PLAN.todayRemNew = 0;
  PLAN.todayRemReview = 0;
  PLAN.unlearned = 0;
  PLAN.learnedInScope = 716;
  PLAN.totalInScope = 716;
  PLAN.learnedCount = 716;
  PLAN.quotaMode = 'fixed';
  PLAN.overflowDueCount = 0;
  await repaintHome();
  (function () {
    assert(text().indexOf('范围已全部学完（716 / 716）') >= 0, 'home distinguishes an exhausted scope');
    assert(one('.qz-done-all') !== null, 'the exhausted-scope card carries its own class');
    assert(text().indexOf('今日配额已完成 · 明天再来') < 0, 'the quota-done wording is not used when the scope is exhausted');
  })();
  PLAN.unlearned = 100;
  PLAN.learnedInScope = 616;
  await repaintHome();
  (function () {
    assert(text().indexOf('今日配额已完成 · 明天再来') >= 0, 'home says quota completed when unlearned questions remain');
    assert(one('.qz-done-all') === null, 'the exhausted-scope card is absent');
  })();
  PLAN.todayRemNew = 20;
  PLAN.todayRemReview = 5;
  PLAN.unlearned = 596;
  PLAN.learnedInScope = 120;
  PLAN.totalInScope = 716;
  PLAN.learnedCount = 120;
  PLAN.overflowDueCount = 32;

  /* ── q19-D. #8/#9/#10/#14 计划编辑器与首页结算 ── */
  one('.qz-planpick').click(); await flush(6);
  clickText('.qz-btn', '编辑当前计划'); await flush(14);
  (function () {
    eq(count('.qz-quota-card'), 3, 'the quota mode offers three orthogonal cards');
    var fixed = all('.qz-quota-card').filter(function (n) { return n.getAttribute('data-mode') === 'fixed'; })[0];
    assert(fixed && fixed.classList.contains('is-on'), 'fixed is echoed as the default quota mode');
    var extras = all('.qz-quota-extra');
    eq(extras.length, 3, 'fixed / deadline / unlimited each have their own extra block');
    assert(extras[0].hidden === false && extras[1].hidden === true && extras[2].hidden === true,
      'only the fixed block is visible initially');
    var ul = all('.qz-quota-card').filter(function (n) { return n.getAttribute('data-mode') === 'unlimited'; })[0];
    ul.click();
  })();
  await flush(4);
  (function () {
    var extras = all('.qz-quota-extra');
    assert(extras[2].hidden === false && extras[0].hidden === true, 'choosing 无限制 reveals the batch target field');
    var batch = byText('.qz-field', '本批题量')[0].querySelector('.qz-input');
    assert(batch !== null, 'the batch target input exists');
    batch.value = '100';
    batch.dispatch('input', { target: batch });
    var dl = all('.qz-quota-card').filter(function (n) { return n.getAttribute('data-mode') === 'deadline'; })[0];
    dl.click();
  })();
  await flush(4);
  (function () {
    var extras = all('.qz-quota-extra');
    assert(extras[1].hidden === false && extras[2].hidden === true, 'choosing 按截止日平均 reveals the deadline block');
    assert(one('#qz-deadline').hidden === false, 'the deadline picker is visible in deadline mode');
    one('#qz-deadline').value = '2020-01-01';
    one('#qz-deadline').dispatch('change', { target: one('#qz-deadline') });
  })();
  await flush(4);
  assert(one('#qz-deadline-expired').hidden === false, 'a past deadline shows the deadlineExpired warning');
  (function () {
    one('#qz-deadline').value = '';
    one('#qz-deadline').dispatch('change', { target: one('#qz-deadline') });
    var fixed = all('.qz-quota-card').filter(function (n) { return n.getAttribute('data-mode') === 'fixed'; })[0];
    fixed.click();
  })();
  await flush(4);
  assert(one('#qz-deadline-expired').hidden === true, 'the expired warning hides outside deadline mode');
  /* #10 六种排序与分科起始点 */
  (function () {
    var sel = one('#qz-draw-mode');
    assert(sel !== null, 'the draw mode select exists');
    eq(sel.children.map(function (o) { return o.value; }).join('|'),
      'legacy|order|reverse|order_chap_rand|reverse_chap_rand|subject_rand',
      'six draw modes are offered including legacy');
    eq(sel.value, 'legacy', 'legacy is the default read-back');
    assert(one('#qz-start-box').hidden === true, 'start points stay hidden for legacy');
    sel.value = 'order';
    sel.dispatch('change', { target: sel });
  })();
  await flush(8);
  (function () {
    assert(one('#qz-start-box').hidden === false, 'choosing order opens the start-point editor');
    eq(count('.qz-start-row'), 1, 'each selected subject gets a start-point row');
    var chap = one('.qz-start-chapter');
    chap.value = '63001';
    chap.dispatch('change', { target: chap });
  })();
  await flush(12);
  (function () {
    var qsel = one('.qz-start-qid');
    assert(qsel.hidden === false && qsel.children.length === 3, 'choosing a chapter loads its questions');
    qsel.value = 'q1';
    qsel.dispatch('change', { target: qsel });
  })();
  await flush(12);
  (function () {
    var req = lastReq('/plans/preview-start');
    assert(req && req.method === 'POST', 'choosing a start question POSTs /plans/preview-start');
    assert(req.body.subjectId === '63' && req.body.chapterId === '63001' && req.body.qid === 'q1',
      'the preview carries subject, chapter and qid');
    eq(req.body.drawMode, 'order', 'the preview carries the draw mode');
    eq(req.body.direction, 'asc', 'order previews in the asc direction');
    assert(one('.qz-start-preview').hidden === false &&
      one('.qz-start-preview').textContent.indexOf('牙冠最外层的组织是？') >= 0 &&
      one('.qz-start-preview').textContent.indexOf('前置 12 题') >= 0,
      'the preview shows stemHead and priorCount');
    clickText('.qz-pill', '前置题顺延到本轮末尾');
  })();
  await flush(4);
  /* #14 智能七日课表（在编辑器内） */
  (function () {
    var tog = one('#qz-weekly-toggle');
    assert(tog !== null && tog.textContent.indexOf('开启智能七日课表') >= 0 && tog.disabled === false,
      'the weekly smart toggle is unlocked and enabled');
    var rows = one('.qz-weekly-table').querySelectorAll('tr').filter(function (r) {
      return r.getAttribute('data-weekday') !== null;
    });
    eq(rows.length, 7, 'the seven-day table renders seven weekday rows');
    eq(rows[0].getAttribute('data-weekday'), '1', 'Monday maps to backend weekday 1');
    eq(rows[6].getAttribute('data-weekday'), '0', 'Sunday maps to backend weekday 0');
    assert(rows[0].textContent.indexOf('连续0') >= 0, 'a weekday with zero samples is tagged 连续0');
    assert(rows[1].textContent.indexOf('平滑保底') >= 0, 'a sparse weekday is tagged 平滑保底');
    assert(rows[2].textContent.indexOf('均值') >= 0, 'a sampled weekday is tagged 均值');
    eq(all('.qz-weekly-q').length, 7, 'each weekday has an editable quota input');
    var mon = all('.qz-weekly-q').filter(function (n) { return n.getAttribute('data-weekday') === '1'; })[0];
    mon.value = '35';
    mon.dispatch('input', { target: mon });
    one('.qz-weekly-save').click();
  })();
  await flush(14);
  (function () {
    var posts = REQUESTS.filter(function (r) {
      return r.path.indexOf('/plans/plan-1/weekly-smart') >= 0 && r.method === 'POST';
    });
    var req = posts[posts.length - 1];
    assert(req, 'confirming the weekly schedule POSTs /plans/:id/weekly-smart');
    assert(req.body && req.body.weeklyManual === true && req.body.enabled === true,
      'the weekly save marks manual and enabled');
    eq(req.body.weeklyQuotas[1], 35, 'the edited Monday quota travels in weeklyQuotas');
    assert(Array.isArray(req.body.weeklyWeights), 'weeklyWeights travels alongside');
    one('#qz-weekly-toggle').click();
  })();
  await flush(14);
  (function () {
    var posts = REQUESTS.filter(function (r) {
      return r.path.indexOf('/plans/plan-1/weekly-smart') >= 0 && r.method === 'POST';
    });
    var req = posts[posts.length - 1];
    assert(req && req.body && req.body.enabled === false,
      'toggling the weekly switch POSTs enabled:false');
  })();
  /* 保存计划：quotaMode / drawMode / startPoints / beforeAction */
  clickText('.qz-btn', '保存修改'); await flush(14);
  (function () {
    var req = lastExactReq('/api/blog/quiz/plans');
    assert(req && req.method === 'POST', 'saving the edited plan POSTs /plans');
    eq(req.body.quotaMode, 'fixed', 'the plan saves quotaMode');
    eq(req.body.drawMode, 'order', 'the plan saves drawMode');
    eq(req.body.beforeAction, 'defer', 'the plan saves beforeAction');
    eq(req.body.startPoints && req.body.startPoints['63'], 'q1', 'the plan saves startPoints keyed by subjectId');
  })();
  /* 缩回起始点 -> undoPresetSubjects */
  PLAN.startPoints = { '63': 'q1' };
  PLAN.drawMode = 'order';
  one('.qz-planpick').click(); await flush(6);
  clickText('.qz-btn', '编辑当前计划'); await flush(14);
  (function () {
    assert(one('.qz-start-row') !== null, 'an existing start point opens in the editor');
    one('.qz-start-clear').click();
  })();
  await flush(8);
  clickText('.qz-btn', '保存修改'); await flush(14);
  (function () {
    var req = lastExactReq('/api/blog/quiz/plans');
    assert(req && req.body && req.body.undoPresetSubjects &&
      req.body.undoPresetSubjects.join(',') === '63',
      'clearing a start point sends undoPresetSubjects for that subject');
    assert(req.body.startPoints && Object.keys(req.body.startPoints).length === 0,
      'clearing the start point removes it from startPoints');
  })();
  delete PLAN.startPoints;
  delete PLAN.drawMode;
  /* 锁定态：满 21 活跃天解锁 */
  globalThis.__WEEKLY_LOCKED = true;
  one('.qz-planpick').click(); await flush(6);
  clickText('.qz-btn', '编辑当前计划'); await flush(14);
  (function () {
    var tog = one('#qz-weekly-toggle');
    assert(tog !== null && tog.disabled === true, 'the weekly smart toggle is disabled before 21 active days');
    assert(text().indexOf('已累计 9 / 21 活跃天') >= 0, 'the locked note prints activeDays / requiredDays');
  })();
  globalThis.__WEEKLY_LOCKED = false;
  clickText('.qz-btn', '取消'); await flush(6);
  /* 门户七日课表入口 */
  one('.qz-weekly-btn').click(); await flush(14);
  (function () {
    assert(text().indexOf('智能七日课表') >= 0 && one('.qz-weekly-table') !== null,
      'the portal 七日课表 button opens the smart schedule dialog');
  })();
  iconBtn('关闭').click(); await flush(6);
  /* #8 无限制首页与结算 */
  PLAN.quotaMode = 'unlimited';
  PLAN.batchTarget = 100;
  PLAN.batchDone = 30;
  PLAN.batchComplete = false;
  PLAN.poolExhausted = false;
  PLAN.unlearned = 500;
  PLAN.todayRemNew = 0;
  PLAN.todayRemReview = 0;
  PLAN.overflowDueCount = 0;
  await repaintHome();
  (function () {
    assert(one('.qz-unlimited-line') !== null &&
      one('.qz-unlimited-line').textContent.indexOf('无日限 · 已刷 30 / 100 题') >= 0,
      'unlimited mode shows 无日限 · 已刷 X/N');
    assert(text().indexOf('今日新学定额已满') < 0, 'unlimited mode never shows a quota-full warning');
    assert(one('.qz-batch-done') === null, 'no settlement until the batch completes');
  })();
  PLAN.batchComplete = true;
  await repaintHome();
  (function () {
    assert(one('.qz-batch-done') !== null &&
      one('.qz-batch-done').textContent.indexOf('已完成本批，点击开启下一批') >= 0,
      'a completed batch offers the next-batch settlement');
    one('.qz-next-batch').click();
  })();
  await flush(14);
  (function () {
    var req = lastReq('/plans/plan-1/next-batch');
    assert(req && req.method === 'POST', '开启下一批 POSTs /plans/:id/next-batch');
    assert(text().indexOf('已开启下一批') >= 0, 'the reader is told the next batch started');
  })();
  PLAN.batchComplete = false;
  PLAN.poolExhausted = true;
  await repaintHome();
  (function () {
    assert(one('.qz-batch-done') !== null &&
      one('.qz-batch-done').textContent.indexOf('当前范围已全部学完') >= 0,
      'an exhausted pool settles with 当前范围已全部学完');
  })();
  PLAN.quotaMode = 'fixed';
  PLAN.batchTarget = 0;
  PLAN.batchDone = 0;
  PLAN.poolExhausted = false;
  PLAN.unlearned = 596;
  PLAN.todayRemNew = 20;
  PLAN.todayRemReview = 5;
  PLAN.overflowDueCount = 32;
  /* #13 反压确认弹窗 */
  PLAN.backpressure = { consecutiveDays: 3, dismissedAt: 0, active: true };
  PLAN.backpressureDismissedAt = 0;
  await repaintHome();
  (function () {
    assert(text().indexOf('连续 3 天完成量低于当日配额的 80%') >= 0, 'the backpressure modal opens on home');
    assert(one('#qz-bp-ratio') !== null, 'the modal offers a 1~9 成 input');
    one('#qz-bp-ratio').value = '4';
    one('.qz-bp-confirm').click();
  })();
  await flush(14);
  (function () {
    var req = lastReq('/plans/plan-1/backpressure');
    assert(req && req.method === 'POST', 'confirming backpressure POSTs /plans/:id/backpressure');
    eq(req.body.ratio, 0.4, 'the 4 成 input becomes ratio 0.4');
    assert(text().indexOf('已按 4 成下调每日配额') >= 0, 'the reader is told the quota was lowered');
  })();
  PLAN.backpressure = { consecutiveDays: 4, dismissedAt: 0, active: true };
  await repaintHome();
  (function () {
    assert(text().indexOf('连续 4 天完成量低于当日配额的 80%') >= 0, 'a new streak opens the modal again');
    one('.qz-bp-dismiss').click();
  })();
  await flush(14);
  (function () {
    var req = lastReq('/plans/plan-1/backpressure');
    assert(req && req.body && req.body.dismiss === true, '暂不调整 sends dismiss:true');
    assert(text().indexOf('已静默 7 天') >= 0, 'the reader is told the warning is snoozed');
  })();
  PLAN.backpressure = { consecutiveDays: 5, dismissedAt: Math.floor(Date.now() / 1000) - 1000, active: true };
  await repaintHome();
  assert(text().indexOf('连续 5 天完成量低于当日配额的 80%') < 0,
    'a recently dismissed backpressure warning stays silent for 7 days');
  delete PLAN.backpressure;
  delete PLAN.backpressureDismissedAt;

  /* ── q19-E. #7/#12 回闪、已会入口与撤回、#17 错题本分页与全量重刷 ── */
  PLAN.quotaMode = 'unlimited';
  PLAN.batchTarget = 100;
  PLAN.batchDone = 0;
  PLAN.batchComplete = false;
  PLAN.poolExhausted = false;
  PLAN.todayRemNew = 1;
  PLAN.todayRemReview = 0;
  PLAN.overflowDueCount = 0;
  await repaintHome();
  one('.qz-cta-b.is-new').click(); await flush(12);
  (function () {
    var learned = one('.qz-learned-btn');
    assert(learned !== null && learned.textContent === '已会',
      'unlimited mode bottom bar offers the 已会 key');
    learned.click();
    assert(one('.qz-learned-btn') === null, '已会 optimistically removes the 已会 key before the response');
    assert(one('.qz-srsbar') !== null, '已会 optimistically paints the SRS bar');
  })();
  await flush(12);
  (function () {
    var req = lastReq('/quiz/answer');
    assert(req && req.body && req.body.action === 'learned', '已会 sends action:learned');
    assert(one('#qz-toast-act') !== null && one('.qz-toast-b') !== null && one('.qz-toast-b').textContent === '撤回',
      'the 10-second undo toast appears');
    one('.qz-toast-b').click();
  })();
  await flush(14);
  (function () {
    var req = lastReq('/answer/retract');
    assert(req && req.method === 'POST' && req.body.reason === 'undo_learned',
      'undoing 已会 POSTs /answer/retract with undo_learned');
    assert(text().indexOf('已撤回「已会」，这道题回到队列') >= 0, 'the retraction is reported');
  })();
  /* 答题卡不再重复放已会键：统一只留底栏那一枚。 */
  one('.qz-imm-count').click(); await flush(6);
  (function () {
    assert(one('.qz-sheetp-f') === null, 'the answer sheet no longer duplicates the 已会 footer');
    assert(one('.qz-sheetp .qz-learned-btn') === null, 'the answer sheet carries no 已会 key');
  })();
  iconBtn('收起答题卡').click(); await flush(6);
  iconBtn('退出刷题').click(); await flush(10);
  /* 回闪题底栏已会 + flashbackCapReached */
  PLAN.quotaMode = 'fixed';
  PLAN.todayRemNew = 0;
  PLAN.todayRemReview = 5;
  PLAN.overflowDueCount = 0;
  await repaintHome();
  one('.qz-cta-b.is-review').click(); await flush(12);
  all('.qz-opt')[0].click(); await flush(12);
  clickText('.qz-btn', '下一题'); await flush(6);
  clickText('.qz-btn', '下一题'); await flush(6);
  clickText('.qz-btn', '下一题'); await flush(6);
  (function () {
    assert(text().indexOf('牙龈炎一定进展为牙周炎') >= 0, 'reached the flashback clone');
    var learned = one('.qz-learned-btn');
    assert(learned !== null && learned.textContent === '已会',
      'flashback questions offer the 已会 key in the bottom bar');
    learned.click();
  })();
  await flush(12);
  (function () {
    var req = lastReq('/quiz/answer');
    assert(req && req.body.action === 'learned' && req.body.isFlashback === true,
      'flashback 已会 sends action:learned with isFlashback');
    one('.qz-toast-b').click();
  })();
  await flush(14);
  assert(lastReq('/answer/retract').body.reason === 'undo_learned', 'flashback 已会 can be undone');
  globalThis.__FLASHBACK_CAP = true;
  all('.qz-opt')[0].click(); await flush(12);
  (function () {
    assert(text().indexOf('今日已巩固 6 轮，暂入明日继续复习') >= 0,
      'flashbackCapReached reports the six-round cap');
    assert(one('.qz-imm-count').textContent.indexOf('4 / 5') >= 0,
      'the capped card leaves today queue cleanly');
  })();
  iconBtn('退出刷题').click(); await flush(10);
  /* #17 错题本分页与全量重刷 */
  clickText('.qz-tab', '错题本'); await flush(14);
  (function () {
    assert(text().indexOf('共 650 题 · 第 1 / 13 页') >= 0, 'wrong book prints real total and page numbers');
    eq(count('.qz-res-row'), 50, 'page 1 holds 50 rows');
    eq(one('.qz-res-n').textContent, '1', 'row numbering starts at 1 on page 1');
    var firstRow = all('.qz-res-row')[0];
    assert(firstRow.querySelector('.qz-learned-btn') !== null, 'wrong book rows offer 已会');
    assert(firstRow.querySelector('.qz-fb-btn') !== null, 'wrong book rows offer 纠错');
    firstRow.querySelector('.qz-learned-btn').click();
  })();
  await flush(12);
  (function () {
    var req = lastReq('/quiz/answer');
    assert(req && req.body && req.body.action === 'learned' && req.body.qid === 'w1',
      'wrong-book row 已会 sends action:learned for that question');
    one('.qz-toast-b').click();
  })();
  await flush(14);
  (function () {
    var req = lastReq('/answer/retract');
    assert(req && req.body && req.body.reason === 'undo_learned' && req.body.qid === 'w1',
      'wrong-book 已会 can be undone');
    one('.qz-pager-next').click();
  })();
  await flush(14);
  (function () {
    var req = lastReq('/questions');
    assert(req && req.path.indexOf('mode=wrong') >= 0 && req.path.indexOf('offset=50') >= 0 &&
      req.path.indexOf('limit=50') >= 0, 'next page requests offset=50&limit=50');
    assert(text().indexOf('共 650 题 · 第 2 / 13 页') >= 0, 'page 2 prints 第 2 / 13 页');
    eq(one('.qz-res-n').textContent, '51', 'page 2 numbering continues at 51');
    clickText('.qz-btn', '全部重刷');
  })();
  await flush(24);
  (function () {
    var req = lastReq('/questions');
    assert(req && req.path.indexOf('limit=200') >= 0 && req.path.indexOf('offset=400') >= 0,
      '重刷全部 pages serially with limit=200 up to offset 400');
    assert(text().indexOf('已取最新 600 题') >= 0, 'the 600-question safety cap is reported');
    assert(one('.qz-imm-count') !== null && one('.qz-imm-count').textContent.indexOf('1 / 600') >= 0,
      'the session holds exactly 600 deduplicated questions');
  })();
  iconBtn('退出刷题').click(); await flush(10);
  /* 还原计划字段，避免影响后续 */
  PLAN.todayRemNew = 20;
  PLAN.todayRemReview = 5;
  PLAN.unlearned = 596;
  PLAN.overflowDueCount = 32;

  /* ── q20-P0：重型接口 504 不自动重试、startQueue 连点只发 1 次、范围树复用缓存 ── */
  await wait(210);
  await repaintHome();
  globalThis.__FAIL504 = ['/queue', '/plans/estimate', '/tree'];
  var tmpBankKey = '__tmp_tree_504';
  var tmpBank = {
    bankKey: tmpBankKey, name: '临时测试库', subjectLabel: '学科', chapterLabel: '章节',
    questionCount: 10, doneCount: 0, correctCount: 0, wrongCount: 0
  };
  BOOT.banks.push(tmpBank);
  var reqStart504 = REQUESTS.length;
  var queueBefore = REQUESTS.filter(function (r) { return r.path.indexOf('/plans/plan-1/queue') >= 0; }).length;
  var estBefore504 = REQUESTS.filter(function (r) { return r.path.indexOf('/plans/estimate') >= 0; }).length;
  (function () {
    var btn = one('.qz-cta-b.is-new');
    assert(btn !== null && !btn.disabled, 'the new-study CTA is available for the lock test');
    btn.click();
    btn.click();
  })();
  await flush(12);
  eq(REQUESTS.filter(function (r) { return r.path.indexOf('/plans/plan-1/queue') >= 0; }).length,
    queueBefore + 1, 'double-clicking 开始新学 sends only one /queue request while in flight');
  assert(text().indexOf('取队列失败：gateway timeout') >= 0, 'a 504 /queue error surfaces a toast');
  one('.qz-planpick').click(); await flush(6);
  clickText('.qz-btn', '新建计划'); await flush(12);
  await wait(1150);
  eq(REQUESTS.filter(function (r) { return r.path.indexOf('/plans/plan-1/queue') >= 0; }).length,
    queueBefore + 1, 'GET /queue does not auto-retry on 504');
  eq(REQUESTS.filter(function (r) { return r.path.indexOf('/plans/estimate') >= 0; }).length,
    estBefore504 + 1, 'POST /plans/estimate does not auto-retry on 504');
  var treeReqs504 = REQUESTS.slice(reqStart504).filter(function (r) {
    return r.path.indexOf('/api/blog/quiz/tree') >= 0;
  });
  eq(treeReqs504.length, 1, 'cached bank trees are reused and /tree does not auto-retry on 504');
  assert(treeReqs504[0].path.indexOf('bank=' + tmpBankKey) >= 0,
    'only the uncached bank requests /tree when reopening the plan editor');
  globalThis.__FAIL504 = null;
  clickText('.qz-btn', '取消'); await flush(6);
  await wait(230);
  var tmpBankIdx = BOOT.banks.indexOf(tmpBank);
  if (tmpBankIdx >= 0) { BOOT.banks.splice(tmpBankIdx, 1); }

  globalThis.__FAIL504 = ['/questions/facets'];
  var facetsBefore504 = REQUESTS.filter(function (r) { return r.path.indexOf('/questions/facets') >= 0; }).length;
  clickText('.qz-tab', '专项搜题'); await flush(12);
  await wait(1150);
  eq(REQUESTS.filter(function (r) { return r.path.indexOf('/questions/facets') >= 0; }).length,
    facetsBefore504 + 1, 'GET /questions/facets does not auto-retry on 504');
  globalThis.__FAIL504 = null;
  await repaintHome();

  /* ── q20-P0-2：连续切换勾选只发 1 次防抖后的 /plans/estimate ── */
  one('.qz-planpick').click(); await flush(6);
  var estOpenBefore = REQUESTS.filter(function (r) { return r.path.indexOf('/plans/estimate') >= 0; }).length;
  clickText('.qz-btn', '新建计划'); await flush(12);
  eq(REQUESTS.filter(function (r) { return r.path.indexOf('/plans/estimate') >= 0; }).length,
    estOpenBefore + 1, 'opening the plan editor sends the initial estimate immediately');
  all('.qz-tree-row.is-bank')[0].querySelector('.qz-caret').click(); await flush(2);
  var estBeforeToggle = REQUESTS.filter(function (r) { return r.path.indexOf('/plans/estimate') >= 0; }).length;
  (function () {
    var cb = all('.qz-tree-group')[0].querySelector('.qz-tree-row.is-l2').querySelector('input');
    cb.checked = true;
    cb.dispatch('change', { target: cb });
    cb = all('.qz-tree-group')[0].querySelector('.qz-tree-row.is-l2').querySelector('input');
    cb.checked = false;
    cb.dispatch('change', { target: cb });
    cb = all('.qz-tree-group')[0].querySelector('.qz-tree-row.is-l2').querySelector('input');
    cb.checked = true;
    cb.dispatch('change', { target: cb });
  })();
  await flush(2);
  eq(REQUESTS.filter(function (r) { return r.path.indexOf('/plans/estimate') >= 0; }).length,
    estBeforeToggle, 'rapid scope toggles do not fire an immediate estimate request');
  await wait(280);
  eq(REQUESTS.filter(function (r) { return r.path.indexOf('/plans/estimate') >= 0; }).length,
    estBeforeToggle + 1, 'rapid scope toggles coalesce into exactly one debounced /plans/estimate');
  var debEst = lastReq('/plans/estimate');
  assert(debEst && debEst.body && debEst.body.scope &&
    debEst.body.scope.subjects.indexOf('F1') >= 0,
    'the debounced estimate carries the final scope selection');
  clickText('.qz-btn', '取消'); await flush(6);
  await wait(230);

    /* ── q21：动态题型分面、失配 0 题药丸、错题本真实分面、自定义模考 scope/typeStrs ── */
  await repaintHome();
  TREES_BY_BANK.final.nodes[0].typeBreakdown = [{ qMode: 1, typeStr: '单选题', count: 40 }];
  globalThis.__EST_OVERRIDE = {
    count: 10, totalInScope: 10, learnedInScope: 0, unlearned: 10,
    byTypeBreakdown: [
      { qMode: 1, typeStr: '单选题', count: 7 },
      { qMode: 1, typeStr: 'C型题', count: 3 },
      { qMode: 2, typeStr: '多选题', count: 2 }
    ],
    scopeHintCode: ''
  };
  one('.qz-planpick').click(); await flush(6);
  clickText('.qz-btn', '新建计划'); await flush(14);
  (function () {
    var pills = all('.qz-type-pill');
    assert(pills.some(function (n) { return n.getAttribute('data-type') === 'C型题'; }),
      'plan editor renders real byTypeBreakdown types including C型题');
    assert(pills.some(function (n) { return n.getAttribute('data-type') === '单选题'; }),
      'plan editor renders 单选题 from byTypeBreakdown');
    var single = pills.filter(function (n) { return n.getAttribute('data-type') === '单选题'; })[0];
    single.click();
  })();
  await flush(4);
  (function () {
    var cPill = all('.qz-type-pill').filter(function (n) { return n.getAttribute('data-type') === 'C型题'; })[0];
    cPill.click();
  })();
  await flush(4);
  await wait(260);
  (function () {
    var pills = all('.qz-type-pill');
    assert(pills.some(function (n) { return n.getAttribute('data-type') === 'C型题'; }),
      'checking one type never prunes other types from the unpruned byTypeBreakdown');
    var multiMode = all('.qz-pill').filter(function (n) { return n.textContent === '多选'; })[0];
    multiMode.click();
  })();
  await flush(4);
  await wait(260);
  (function () {
    assert(all('.qz-type-pill').some(function (n) { return n.getAttribute('data-type') === '多选题' && n.classList.contains('is-muted'); }),
      'types belonging to unchecked qModes are dimmed with a warning');
    globalThis.__EST_OVERRIDE = {
      count: 7, totalInScope: 7, learnedInScope: 0, unlearned: 7,
      byTypeBreakdown: [{ qMode: 1, typeStr: '单选题', count: 7 }],
      scopeHintCode: ''
    };
    var fixedCard = all('.qz-quota-card').filter(function (n) { return n.getAttribute('data-mode') === 'fixed'; })[0];
    fixedCard.click();
  })();
  await flush(4);
  await wait(260);
  (function () {
    var zero = all('.qz-type-pill.is-zero');
    assert(zero.length === 1 && zero[0].getAttribute('data-type') === 'C型题' &&
      zero[0].textContent.indexOf('当前范围 0 题') >= 0,
      'a previously selected type with 0 count stays visible as a 0-question warning pill');
    zero[0].click();
  })();
  await flush(4);
  await wait(260);
  (function () {
    assert(all('.qz-type-pill.is-zero').length === 0, 'clicking the 0-question pill unchecks it');
    assert(all('.qz-tree-row.is-bank')[0].querySelector('.qz-caret') !== null, 'plan tree bank rows exist');
    all('.qz-tree-row.is-bank')[0].querySelector('.qz-caret').click();
  })();
  await flush(6);
  (function () {
    var badge = all('.qz-tree-types')[0];
    assert(badge !== null && badge.textContent.indexOf('单选题 40') >= 0,
      'scope tree shows lightweight typeBreakdown summary on subject/chapter nodes');
  })();
  clickText('.qz-btn', '取消'); await flush(6);
  await wait(230);
  globalThis.__EST_OVERRIDE = null;
  delete TREES_BY_BANK.final.nodes[0].typeBreakdown;
  /* 错题本：只读 /questions/facets?mode=wrong 真实子集，且按钮改名为 移出错题本 */
  clickText('.qz-tab', '错题本'); await flush(16);
  (function () {
    var req = lastReq('/questions/facets');
    assert(req && req.path.indexOf('mode=wrong') >= 0, 'wrong book requests /questions/facets?mode=wrong');
    assert(byText('.qz-btn', '移出错题本').length > 0, 'wrong book rename: 标为已掌握 -> 移出错题本');
    assert(byText('.qz-btn', '标为已掌握').length === 0, 'the old 标为已掌握 label is gone');
    var bankSel = one('.qz-filterbar').querySelector('.qz-select');
    bankSel.value = 'final';
    bankSel.dispatch('change', { target: bankSel });
  })();
  await flush(16);
  (function () {
    var req = lastReq('/questions/facets');
    assert(req && req.path.indexOf('mode=wrong') >= 0 && req.path.indexOf('bank=final') >= 0,
      'changing bank refreshes wrong-book facets with bank=final');
  })();
  /* 自定义模考：范围树 + 动态题型 + 提交 scope/typeStrs 到 /exam/start */
  await repaintHome();
  clickText('.qz-tab', '模拟考场'); await flush(10);
  (function () {
    var backExam = byText('.qz-btn', '返回考场')[0];
    if (backExam) { backExam.click(); }
  })();
  await flush(10);
  clickText('.qz-exam-opt', '自定义模考'); await flush(16);
  (function () {
    assert(count('.qz-tree-group') === 6, 'custom exam renders the full scope tree');
    all('.qz-tree-row.is-bank')[0].querySelector('.qz-caret').click();
  })();
  await flush(4);
  globalThis.__EST_OVERRIDE = {
    count: 12, totalInScope: 12, learnedInScope: 0, unlearned: 12,
    byTypeBreakdown: [
      { qMode: 1, typeStr: '单选题', count: 9 },
      { qMode: 1, typeStr: 'C型题', count: 3 }
    ],
    scopeHintCode: ''
  };
  (function () {
    var cb = all('.qz-tree-group')[0].querySelector('.qz-tree-row.is-l2').querySelector('input');
    cb.checked = true;
    cb.dispatch('change', { target: cb });
  })();
  await flush(8);
  await wait(260);
  (function () {
    var cPill = all('.qz-type-pill').filter(function (n) { return n.getAttribute('data-type') === 'C型题'; })[0];
    assert(cPill !== null, 'custom exam renders dynamic type pills from byTypeBreakdown');
    cPill.click();
  })();
  await flush(4);
  await wait(260);
  clickText('.qz-btn', '开始考试'); await flush(16);
  (function () {
    var req = lastReq('/exam/start');
    assert(req && req.method === 'POST' && req.body, 'custom exam POSTs /exam/start');
    assert(req.body.scope && req.body.scope.subjects && req.body.scope.subjects.indexOf('F1') >= 0,
      'custom exam sends the selected scope tree to /exam/start');
    assert(req.body.typeStrs && req.body.typeStrs.indexOf('C型题') >= 0,
      'custom exam sends selected typeStrs to /exam/start');
    assert(req.body.qModes && req.body.qModes.length >= 1, 'custom exam sends qModes');
    assert(req.body.count === 50 && req.body.durationMin === 60, 'custom exam sends count and durationMin');
  })();
  globalThis.__EST_OVERRIDE = null;
  iconBtn('退出刷题').click(); await flush(10);
  /* 非 BMP rune + **bold** + 多行夹取：display 偏移与 raw rune 精确对齐 */
  await repaintHome();
  clickText('.qz-tab', '专项搜题'); await flush(6);
  all('.qz-input')[0].value = '映射题';
  clickText('.qz-btn', '搜索'); await flush(10);
  rowButtons()[0].click(); await flush(14);
  (function () {
    var host = one('.qz-qstem');
    var l0 = doc.createElement('span');
    l0.className = 'qz-ann-ln';
    l0.setAttribute('data-ann-line', '0');
    var t0 = doc.createTextNode('😀冠最外');
    l0.appendChild(t0);
    host.appendChild(l0);
    var rect = { left: 80, top: 180, width: 60, height: 20, right: 140, bottom: 200 };
    window.getSelection = function () {
      return {
        isCollapsed: false, rangeCount: 1,
        anchorNode: t0, anchorOffset: 2, focusNode: t0, focusOffset: 4,
        getRangeAt: function () { return { getBoundingClientRect: function () { return rect; } }; }
      };
    };
    host.dispatch('mouseup', { target: host });
  })();
  await flush(4);
  one('.qz-ann-bubble-hl').click(); await flush(14);
  var q13AnnId = 0;
  (function () {
    var req = lastReq('/annotations');
    assert(req && req.method === 'POST' && req.body && req.body.field === 'stem', 'non-BMP stem highlight POSTs');
    eq(req.body.quote, '冠最', 'selection inside **bold** maps to displayed runes with no stray **');
    eq(req.body.startRune, 3, 'non-BMP emoji counts as one rune before the bold text');
    eq(req.body.endRune, 5, 'end rune offset excludes closing ** markers');
    assert(req.body.tail.indexOf('**外') === 0, 'raw tail keeps raw rune compatibility');
    q13AnnId = ANN_STORE[ANN_STORE.length - 1].id;
    var html = one('.qz-qstem').innerHTML;
    assert(html.indexOf('**') < 0, 'rendered highlight has no stray ** markers');
    assert(html.indexOf('qz-hl') >= 0 && html.indexOf('data-ann-id="' + q13AnnId + '"') >= 0,
      'highlight renders with the annotation id');
    assert(html.indexOf('<strong>冠最</strong>') >= 0, 'bold styling survives inside the highlight mark');
  })();
  (function () {
    var mk = doc.createElement('mark');
    mk.className = 'qz-hl';
    mk.setAttribute('data-ann-id', String(q13AnnId));
    one('.qz-qstem').appendChild(mk);
    mk.click();
  })();
  await flush(6);
  one('#qz-sticky-del').click(); await flush(16);
  (function () {
    var host = one('.qz-qstem');
    var l0 = doc.createElement('span');
    l0.className = 'qz-ann-ln';
    l0.setAttribute('data-ann-line', '0');
    var t0 = doc.createTextNode('😀冠最外');
    l0.appendChild(t0);
    var l1 = doc.createElement('span');
    l1.className = 'qz-ann-ln';
    l1.setAttribute('data-ann-line', '1');
    var t1 = doc.createTextNode('第二行');
    l1.appendChild(t1);
    host.appendChild(l0);
    host.appendChild(l1);
    var rect = { left: 80, top: 180, width: 60, height: 20, right: 140, bottom: 200 };
    window.getSelection = function () {
      return {
        isCollapsed: false, rangeCount: 1,
        anchorNode: t0, anchorOffset: 2, focusNode: t1, focusOffset: 2,
        getRangeAt: function () { return { getBoundingClientRect: function () { return rect; } }; }
      };
    };
    host.dispatch('mouseup', { target: host });
  })();
  await flush(4);
  one('.qz-ann-bubble-hl').click(); await flush(14);
  (function () {
    var req = lastReq('/annotations');
    assert(req && req.method === 'POST' && req.body, 'multi-line selection still posts a highlight');
    assert(req.body.quote.indexOf('第二行') < 0 && req.body.quote.indexOf('\n') < 0,
      'multi-line selection clamps cleanly to the anchor line');
    eq(req.body.startRune, 3, 'clamped multi-line start starts at the anchor offset');
    eq(req.body.endRune, 8, 'clamped multi-line end stops at the anchor line end');
  })();
  delete window.getSelection;
  iconBtn('退出刷题').click(); await flush(10);

  /* ══════════════════════════════════════════════════════════════════════
     q23：移动端划词修复、重复题标记、快斩、AI 深度讲解、趋势窗口、
     加练组、自动续拉、轻量重启与 R7 错题/收藏行操作。
     ══════════════════════════════════════════════════════════════════════ */
  await repaintHome();

  /* ── q23-A. 需求 5：iOS Safari / 移动端划词彻底修复 ── */
  clickText('.qz-tab', '专项搜题'); await flush(6);
  all('.qz-input')[0].value = '牙';
  clickText('.qz-btn', '搜索'); await flush(10);
  rowButtons()[1].click(); await flush(14);
  (function () {
    var host = one('.qz-qstem');
    var m = appendMockLine(host, 0, '下列属于牙体硬组织的有？');
    var rect = { left: 100, top: 200, width: 80, height: 20, right: 180, bottom: 220 };
    window.visualViewport = { width: 390, height: 700, offsetLeft: 0, offsetTop: 0 };
    window.getSelection = function () { return mockSelection(m.text, 5, m.text, 7, rect); };
    host.dispatch('touchend', { target: host });
  })();
  await flush(4);
  assert(one('#qz-ann-bubble') === null, 'touchend waits 120ms before opening the bubble');
  await wait(140);
  (function () {
    var bub = one('#qz-ann-bubble');
    assert(bub !== null, 'touchend opens the bubble after 120ms');
    eq(parseInt(bub.style.top, 10), 236, 'bubble uses visualViewport and sits +16px below selection');
    var hl = one('.qz-ann-bubble-hl');
    var prevented = false;
    bub.dispatch('touchstart', { target: hl, preventDefault: function () { prevented = true; } });
    assert(!prevented, 'bubble button touchstart never preventDefaults');
    var bubPrev = false;
    bub.dispatch('touchstart', { target: bub, preventDefault: function () { bubPrev = true; } });
    assert(bubPrev, 'bubble container non-button touchstart prevents default');
    window.getSelection = function () { return { isCollapsed: true, rangeCount: 0, anchorNode: null, focusNode: null }; };
    fireDoc('selectionchange', {});
  })();
  await wait(100);
  assert(one('#qz-ann-bubble') !== null, 'selectionchange collapse waits for the 200ms debounce');
  await wait(140);
  (function () {
    assert(one('#qz-ann-bubble') !== null, 'bubbleInteracting keeps the bubble alive through selection collapse');
    var host = one('.qz-qstem');
    var m2 = appendMockLine(host, 0, '完全不同的一段文字');
    var rect2 = { left: 10, top: 10, width: 20, height: 20, right: 30, bottom: 30 };
    window.getSelection = function () { return mockSelection(m2.text, 0, m2.text, 2, rect2); };
    one('.qz-ann-bubble-hl').click();
  })();
  await flush(14);
  (function () {
    var req = lastReq('/annotations');
    assert(req && req.body && req.body.quote === '体硬' && req.body.startRune === 5 && req.body.endRune === 7,
      'bubble click commits the snapshot captured at open, not a fresh selection');
    delete window.visualViewport;
  })();
  /* 无 visualViewport 时降级到 innerWidth/innerHeight；scroll 微抖不闪没、>16px 才隐藏 */
  (function () {
    var host = one('.qz-qstem');
    var m = appendMockLine(host, 0, '下列属于牙体硬组织的有？');
    var rect = { left: 100, top: 200, width: 80, height: 20, right: 180, bottom: 220 };
    window.scrollY = 100;
    window.getSelection = function () { return mockSelection(m.text, 0, m.text, 2, rect); };
    host.dispatch('mouseup', { target: host });
  })();
  await flush(6);
  (function () {
    var bub = one('#qz-ann-bubble');
    assert(bub !== null && parseInt(bub.style.top, 10) === 236,
      'without visualViewport the bubble falls back to innerWidth/innerHeight');
    window.scrollY = 102;
    fireWin('scroll');
  })();
  await flush(2);
  assert(one('#qz-ann-bubble') !== null, 'a 1-2px scroll jitter does not dismiss the bubble');
  (function () {
    window.scrollY = 130;
    fireWin('scroll');
  })();
  await flush(2);
  assert(one('#qz-ann-bubble') === null, 'a >16px vertical scroll dismisses the bubble');
  delete window.scrollY;
  /* anchorNode 落在 <br> 上时回退解析最近 .qz-ann-ln */
  (function () {
    var host = one('.qz-qstem');
    var m = appendMockLine(host, 0, '下列属于牙体硬组织的有？');
    var br = doc.createElement('br');
    host.appendChild(br);
    var rect = { left: 100, top: 200, width: 80, height: 20, right: 180, bottom: 220 };
    window.getSelection = function () {
      return {
        isCollapsed: false, rangeCount: 1,
        anchorNode: br, anchorOffset: 0, focusNode: m.text, focusOffset: 2,
        getRangeAt: function () { return { getBoundingClientRect: function () { return rect; } }; }
      };
    };
    host.dispatch('mouseup', { target: host });
  })();
  await flush(6);
  one('.qz-ann-bubble-hl').click(); await flush(14);
  (function () {
    var req = lastReq('/annotations');
    assert(req && req.body && req.body.quote === '下列', 'anchorNode on <br> falls back to nearest .qz-ann-ln line');
  })();
  delete window.getSelection;
  iconBtn('退出刷题').click(); await flush(10);
  /* bindSwipe touchcancel 与 .qz-sticky 命中复位 tracking */
  clickText('.qz-btn', '把筛出结果作为一组题开刷'); await flush(12);
  var swipeStem = one('.qz-qstem').textContent;
  fireDoc('touchstart', { touches: [{ clientX: 200, clientY: 120 }], target: doc.body });
  fireDoc('touchcancel', {});
  fireDoc('touchend', { changedTouches: [{ clientX: 40, clientY: 120 }] });
  await flush(4);
  assert(one('.qz-qstem').textContent === swipeStem, 'touchcancel resets swipe tracking');
  one('.qz-note-trigger').click(); await flush(4);
  fireDoc('touchstart', { touches: [{ clientX: 200, clientY: 120 }], target: one('.qz-sticky') });
  fireDoc('touchend', { changedTouches: [{ clientX: 40, clientY: 120 }] });
  await flush(4);
  assert(one('.qz-qstem').textContent === swipeStem, 'touchstart on .qz-sticky resets swipe tracking');
  one('#qz-sticky-close').click(); await flush(6);
  /* 触屏端不自动聚焦便签 textarea */
  window.matchMedia = function () { return { matches: true }; };
  one('.qz-note-trigger').click(); await flush(4);
  assert(one('#qz-sticky') !== null && doc.activeElement !== one('.qz-sticky-ta'),
    'coarse pointer never auto-focuses the sticky textarea');
  one('#qz-sticky-close').click(); await flush(6);
  delete window.matchMedia;
  iconBtn('退出刷题').click(); await flush(10);

  /* ── q25-A. 3 层树（学科刷题 -> 牙体牙髓病学 / 口腔修复学 -> 章节）展开与旧容器 id 兼容 ── */
  (function () {
    TREES_BY_BANK.practitioner.nodes.push({
      nodeId: 'Z1', bankKey: 'practitioner', parentId: '', title: '学科刷题', identityId: 'Z1',
      level: 1, sortOrder: 2, questionCount: 400, doneCount: 0, correctCount: 0, wrongCount: 0,
      children: [{
        nodeId: 'Z11', bankKey: 'practitioner', parentId: 'Z1', title: '牙体牙髓病学', identityId: 'Z11',
        level: 2, sortOrder: 1, questionCount: 200, doneCount: 0, correctCount: 0, wrongCount: 0,
        children: [{ nodeId: 'Z111', bankKey: 'practitioner', parentId: 'Z11', title: '第一章 龋病', identityId: 'Z111', level: 3, sortOrder: 1, questionCount: 200, doneCount: 0, correctCount: 0, wrongCount: 0 }]
      }, {
        nodeId: 'Z12', bankKey: 'practitioner', parentId: 'Z1', title: '口腔修复学', identityId: 'Z12',
        level: 2, sortOrder: 2, questionCount: 200, doneCount: 0, correctCount: 0, wrongCount: 0,
        children: [{ nodeId: 'Z121', bankKey: 'practitioner', parentId: 'Z12', title: '第一章 固定修复', identityId: 'Z121', level: 3, sortOrder: 1, questionCount: 200, doneCount: 0, correctCount: 0, wrongCount: 0 }]
      }]
    });
  })();
  PLAN.scope = { banks: [], subjects: ['Z1', '63'], chapters: [] };
  PLAN.scheduleMode = 'custom';
  PLAN.subjectOrder = ['Z1'];
  await repaintHome();
  one('.qz-planpick').click(); await flush(6);
  clickText('.qz-btn', '编辑当前计划'); await flush(12);
  (function () {
    var names = all('.qz-subj-row').map(function (r) { return r.querySelector('.qz-subj-name').textContent; }).join(',');
    eq(names, '口腔颌面外科学,牙体牙髓病学,口腔修复学', '3-layer container node expands to concrete subjects while 2-layer subject stays intact');
    clickText('.qz-btn', '取消');
  })();
  await wait(220);
  PLAN.scope = { banks: [], subjects: ['63'], chapters: [] };
  PLAN.scheduleMode = 'balanced';
  PLAN.subjectOrder = ['63'];
  TREES_BY_BANK.practitioner.nodes.pop();

  /* ── q23-B. 设置面板新增项：快斩 / 实验去重 + 阈值滑块 / 加练组题量 ── */
  await repaintHome();
  iconBtn('设置').click(); await flush(4);
  (function () {
    assert(one('#qz-quick-slash') !== null && one('#qz-exp-sim-dedup') !== null && one('#qz-extra-group-size') !== null,
      'settings expose quick-slash, experimental sim dedup and extra-group size');
    var thIn = one('#qz-exp-sim-threshold');
    var thRow = one('.qz-sim-th-row');
    var thVal = one('#qz-exp-sim-threshold-val');
    assert(thIn !== null && thRow !== null && thVal !== null, 'settings render the similarity threshold slider');
    eq(thIn.disabled, true, 'similarity threshold slider starts disabled while toggle is off');
    assert(thRow.classList.contains('is-disabled'), 'similarity threshold row starts dimmed while toggle is off');
    eq(thVal.textContent, '85%', 'similarity threshold defaults to 85%');
    var sel = one('#qz-extra-group-size');
    sel.value = '15';
    sel.dispatch('change', { target: sel });
    var qsCb = one('#qz-quick-slash');
    qsCb.checked = true;
    qsCb.dispatch('change', { target: qsCb });
    var expCb = one('#qz-exp-sim-dedup');
    expCb.checked = true;
    expCb.dispatch('change', { target: expCb });
    eq(thIn.disabled, false, 'turning on sim dedup immediately enables the threshold slider');
    assert(!thRow.classList.contains('is-disabled'), 'turning on sim dedup clears the disabled row state');
    thIn.value = '92';
    thIn.dispatch('input', { target: thIn });
    eq(thVal.textContent, '92%', 'dragging the slider updates the percentage label live');
    thIn.dispatch('change', { target: thIn });
  })();
  await flush(8);
  (function () {
    var req = lastReq('/quiz/prefs');
    assert(req && req.body && req.body.quickSlashEnabled === true && req.body.expSimDedupEnabled === true &&
      req.body.extraGroupSize === 15 && req.body.expSimDedupThreshold === 0.92,
      'settings persist quickSlash, expSimDedup, expSimDedupThreshold and extraGroupSize');
    var sel = one('#qz-extra-group-size');
    sel.value = '10'; sel.dispatch('change', { target: sel });
    var qsCb = one('#qz-quick-slash'); qsCb.checked = false; qsCb.dispatch('change', { target: qsCb });
    var expCb = one('#qz-exp-sim-dedup'); expCb.checked = false; expCb.dispatch('change', { target: expCb });
    eq(one('#qz-exp-sim-threshold').disabled, true, 'turning off sim dedup disables the threshold slider again');
    assert(one('.qz-sim-th-row').classList.contains('is-disabled'), 'turning off sim dedup dims the row again');
    var thIn = one('#qz-exp-sim-threshold'); thIn.value = '85'; thIn.dispatch('change', { target: thIn });
    clickText('.qz-btn', '完成');
  })();
  await flush(8);

  /* ── q23-C. 需求 1：标重复 + 撤回 + 最后一题续拉/finishWB + markeddup 恢复 ── */
  globalThis.__QUEUE_OVERRIDE = {
    plan: PLAN, reviewCount: 0, newCount: 2, questions: [Q1, Q2],
    hasMore: false, isExtraGroup: false, remainingNew: 0, remainingReview: 0, totalRemaining: 0,
    softOverflow: false, softOverflowAt: -1
  };
  one('.qz-cta-b.is-new').click(); await flush(12);
  (function () {
    var dup = one('.qz-dup-btn');
    assert(dup !== null && dup.textContent === '标重复', 'question meta row offers 标重复');
    dup.click();
  })();
  await flush(10);
  (function () {
    var req = lastReq('/meta');
    assert(req && req.method === 'POST' && req.body && req.body.qid === 'q1' && req.body.isDup === true,
      '标重复 POSTs /meta {qid,isDup:true}');
    assert(text().indexOf('已标为重复题并跳过') >= 0, '标重复 shows a toast with undo');
    assert(one('.qz-qstem').textContent.indexOf('属于牙体硬') >= 0, 'marking duplicate skips to the next question');
    one('.qz-toast-b').click();
  })();
  await flush(10);
  (function () {
    var req = lastReq('/meta');
    assert(req && req.body && req.body.qid === 'q1' && req.body.isDup === false,
      'undoing 标重复 POSTs /meta {qid,isDup:false}');
    assert(text().indexOf('已撤回重复标记') >= 0, 'undo reports the duplicate mark was reverted');
  })();
  iconBtn('退出刷题').click(); await flush(10);
  /* 最后一题标重复：hasMore 触发续拉 */
  globalThis.__QUEUE_OVERRIDE = {
    plan: PLAN, reviewCount: 0, newCount: 1, questions: [Q1],
    hasMore: true, isExtraGroup: false, remainingNew: 1, remainingReview: 0, totalRemaining: 1,
    softOverflow: false, softOverflowAt: -1
  };
  globalThis.__QUEUE_NEXT_QUESTIONS = [Q2];
  one('.qz-cta-b.is-new').click(); await flush(12);
  one('.qz-dup-btn').click(); await flush(14);
  (function () {
    var req = lastReq('/plans/plan-1/queue');
    assert(req && req.path.indexOf('exclude=') >= 0 && req.path.indexOf('q1') >= 0,
      'skipping the last question with hasMore pulls the next plan queue with exclude');
    assert(one('.qz-qstem') !== null && one('.qz-qstem').textContent.indexOf('属于牙体硬') >= 0,
      'continuation after skipping the last question lands on the next question');
  })();
  iconBtn('退出刷题').click(); await flush(10);
  /* 最后一题标重复：无 hasMore 触发 finishWB */
  globalThis.__QUEUE_OVERRIDE = {
    plan: PLAN, reviewCount: 0, newCount: 1, questions: [Q1],
    hasMore: false, isExtraGroup: false, remainingNew: 0, remainingReview: 0, totalRemaining: 0,
    softOverflow: false, softOverflowAt: -1
  };
  one('.qz-cta-b.is-new').click(); await flush(12);
  one('.qz-dup-btn').click(); await flush(14);
  assert(text().indexOf('今日计划已完成') >= 0, 'skipping the last question without hasMore finishes the session');
  clickText('.qz-btn', '知道了'); await flush(6);
  globalThis.__QUEUE_OVERRIDE = null;
  globalThis.__QUEUE_NEXT_QUESTIONS = null;
  /* markeddup：专项搜题与错题本筛选 + 恢复题目 */
  clickText('.qz-tab', '专项搜题'); await flush(8);
  (function () {
    var statusSel = one('.qz-filters').querySelectorAll('select').filter(function (s) {
      return s.querySelectorAll('option').some(function (o) { return o.value === 'markeddup'; });
    })[0];
    assert(statusSel !== null, 'search status filter offers 已标重复');
    statusSel.value = 'markeddup';
    clickText('.qz-btn', '搜索');
  })();
  await flush(12);
  (function () {
    var req = lastReq('/questions');
    assert(req && req.path.indexOf('status=markeddup') >= 0, 'search sends status=markeddup');
    var restore = one('.qz-restore-dup-btn');
    assert(restore !== null && restore.textContent === '恢复题目', 'markeddup search row offers 恢复题目');
    restore.click();
  })();
  await flush(10);
  (function () {
    var req = lastReq('/meta');
    assert(req && req.body && req.body.qid === 'q1' && req.body.isDup === false,
      '恢复题目 POSTs /meta {qid,isDup:false}');
    assert(one('.qz-res-row') === null, 'restored duplicate leaves the markeddup result list');
  })();
  await repaintHome();
  clickText('.qz-tab', '错题本'); await flush(12);
  (function () {
    var statusSel = one('.qz-filterbar').querySelectorAll('select').filter(function (s) {
      return s.querySelectorAll('option').some(function (o) { return o.value === 'markeddup'; });
    })[0];
    assert(statusSel !== null, 'wrong book status filter offers 已标重复');
    statusSel.value = 'markeddup';
    statusSel.dispatch('change', { target: statusSel });
  })();
  await flush(12);
  (function () {
    var req = lastReq('/questions');
    assert(req && req.path.indexOf('mode=wrong') >= 0 && req.path.indexOf('status=markeddup') >= 0,
      'wrong book markeddup reloads with status=markeddup');
    var restore = one('.qz-restore-dup-btn');
    assert(restore !== null, 'markeddup wrong-book row offers 恢复题目');
    restore.click();
  })();
  await flush(10);
  assert(one('.qz-res-row') === null, 'restored duplicate leaves the wrong-book markeddup list');

  /* ── q23-D. 需求 2：快斩模式 toast + 撤回 ── */
  await repaintHome();
  globalThis.__QUEUE_OVERRIDE = {
    plan: PLAN, reviewCount: 0, newCount: 1, questions: [Q1],
    hasMore: false, isExtraGroup: false, remainingNew: 0, remainingReview: 0, totalRemaining: 0,
    softOverflow: false, softOverflowAt: -1
  };
  globalThis.__QUICK_SLASH = true;
  one('.qz-cta-b.is-new').click(); await flush(12);
  one('.qz-opt[data-orig="A"]').click(); await flush(12);
  (function () {
    assert(text().indexOf('快斩已掌握（可撤回）') >= 0, 'quickSlashed response shows a 快斩 toast');
    assert(one('.qz-toast-b') !== null, '快斩 toast carries an undo action');
    one('.qz-toast-b').click();
  })();
  await flush(14);
  (function () {
    var req = lastReq('/answer/retract');
    assert(req && req.body && req.body.reason === 'undo_learned', '快斩 undo calls /answer/retract');
    globalThis.__QUICK_SLASH = false;
  })();
  iconBtn('退出刷题').click(); await flush(10);
  globalThis.__QUEUE_OVERRIDE = null;

  /* ── q23-E. 需求 3：AI 解析双入口 + 可选卡点输入 ── */
  await repaintHome();
  globalThis.__QUEUE_OVERRIDE = {
    plan: PLAN, reviewCount: 0, newCount: 1, questions: [Q1],
    hasMore: false, isExtraGroup: false, remainingNew: 0, remainingReview: 0, totalRemaining: 0,
    softOverflow: false, softOverflowAt: -1
  };
  one('.qz-cta-b.is-new').click(); await flush(12);
  one('.qz-opt[data-orig="B"]').click(); await flush(12);
  one('.qz-diag-bar-btn').click(); await flush(16);
  (function () {
    assert(one('.qz-diag-text') !== null && one('.qz-diag-text').textContent.indexOf('混淆点') >= 0,
      'baseline diagnosis renders before stuck-point reanalysis');
    var ta = one('#qz-ask-stuck');
    assert(ta !== null && ta.maxLength === 300 && ta.placeholder.indexOf('说说你卡在哪') >= 0,
      'drawer footer offers optional stuck-point input');
    ta.value = '我分不清牙釉质和牙本质';
    one('#qz-ask-reanalyze').click();
    assert(one('#qz-ask-reanalyze').disabled === true,
      'stuck-point reanalysis disables the button while streaming');
  })();
  await flush(16);
  (function () {
    var req = lastReq('/questions/ai-diagnosis');
    assert(req && req.body && req.body.stuckPoint === '我分不清牙釉质和牙本质',
      'stuck-point reanalysis sends stuckPoint');
    assert(one('.qz-diag-text').textContent.indexOf('结合卡点') >= 0,
      'stuck-point diagnosis renders the reanalyzed content');
    assert(one('#qz-ask-reanalyze').disabled === false,
      'stuck-point reanalysis re-enables the button after streaming');
    iconBtn('关闭').click();
  })();
  await flush(6);
  one('.qz-diag-bar-btn').click(); await flush(8);
  (function () {
    assert(one('.qz-diag-text').textContent.indexOf('结合卡点') < 0 &&
      one('.qz-diag-text').textContent.indexOf('混淆点') >= 0,
      'stuck-point reanalysis does not overwrite the baseline cached diagnosis');
    iconBtn('关闭').click();
  })();
  await flush(6);
  /* AI 深度讲解：GET 缓存命中 */
  one('.qz-ai-explain-btn').click(); await flush(12);
  (function () {
    var req = lastReq('/questions/ai-explain');
    assert(req && req.method === 'GET' && req.path.indexOf('qid=q1') >= 0,
      'AI 深度讲解 first checks GET /questions/ai-explain cache');
    var sec = one('.qz-ai-explain-sec');
    assert(sec !== null && sec.hidden === false, 'AI 深度讲解 section becomes visible');
    var body = one('.qz-ai-explain-body');
    assert(body !== null && body.textContent.indexOf('AI 深度讲解') >= 0 && body.textContent.indexOf('{{OPT') < 0,
      'AI 深度讲解 renders cached content with placeholders resolved');
    assert(one('.qz-ai-explain-btn').classList.contains('is-cached'), 'cached AI explain marks the button');
  })();
  iconBtn('退出刷题').click(); await flush(10);
  /* AI 深度讲解：缓存未命中 -> guardAITip -> POST stream=1，乱序字母换算 */
  globalThis.__AI_EXPLAIN_MISS = true;
  globalThis.__QUEUE_OVERRIDE = {
    plan: PLAN, reviewCount: 0, newCount: 1, questions: [Q12],
    hasMore: false, isExtraGroup: false, remainingNew: 0, remainingReview: 0, totalRemaining: 0,
    softOverflow: false, softOverflowAt: -1
  };
  freezeSeed();
  one('.qz-cta-b.is-new').click(); await flush(12);
  iconBtn('更多').click(); await flush(4);
  var shuffleMenu = byText('.qz-menu-b', '选项乱序')[0];
  var shuffleWasOff = shuffleMenu && shuffleMenu.textContent.indexOf('关') >= 0;
  if (shuffleWasOff) { menuClick('选项乱序'); await flush(6); }
  one('.qz-opt[data-orig="B"]').click(); await flush(12);
  var dispA = one('.qz-opt[data-orig="A"]').getAttribute('data-letter');
  one('.qz-ai-explain-btn').click(); await flush(16);
  (function () {
    var req = lastReq('/questions/ai-explain');
    assert(req && req.method === 'POST' && req.path.indexOf('stream=1') >= 0 && req.body && req.body.qid === 'q12',
      'AI 深度讲解 miss streams POST /questions/ai-explain?stream=1');
    var body = one('.qz-ai-explain-body');
    assert(body !== null && body.textContent.indexOf('AI 深度讲解') >= 0 && body.textContent.indexOf('{{OPT') < 0,
      'streamed AI 深度讲解 renders content without raw placeholders');
    var html = body.innerHTML;
    assert(html.indexOf('qz-mapped-ref') >= 0 && html.indexOf('data-orig="C"') >= 0,
      'AI 深度讲解 runs translateExplainLetters on shuffled option letters');
    assert(body.textContent.indexOf(dispA) >= 0, 'AI 深度讲解 shows the shuffled display letter');
    assert(one('.qz-ai-explain-meta').textContent.indexOf('已自验证') >= 0, 'AI 深度讲解 shows verification badge');
  })();
  globalThis.__AI_EXPLAIN_MISS = false;
  if (shuffleWasOff) {
    iconBtn('更多').click(); await flush(4);
    menuClick('选项乱序'); await flush(6);
  }
  iconBtn('退出刷题').click(); await flush(10);
  thawSeed();
  globalThis.__QUEUE_OVERRIDE = null;

  /* ── q23-F. 需求 6/7：趋势窗口切换、hasPreLogHistory、正确率空数据 ── */
  await repaintHome();
  one('.qz-detail-btn').click(); await flush(12);
  (function () {
    var req = lastReq('/plans/plan-1/analytics');
    assert(req && req.path.indexOf('days=14') >= 0, 'plan detail defaults to analytics?days=14');
    assert(text().indexOf('近 14 天学习趋势') >= 0, 'default trend card title is 近 14 天学习趋势');
    var b30 = one('.qz-trend-windows').querySelectorAll('.qz-pill').filter(function (b) { return b.getAttribute('data-days') === '30'; })[0];
    assert(b30 !== null, 'trend card offers 近30天 window button');
    b30.click();
  })();
  await flush(12);
  (function () {
    var req = lastReq('/plans/plan-1/analytics');
    assert(req && req.path.indexOf('days=30') >= 0, 'switching trend window requests days=30');
    assert(text().indexOf('近 30 天学习趋势') >= 0, 'trend title follows the 30-day window');
    var bAll = one('.qz-trend-windows').querySelectorAll('.qz-pill').filter(function (b) { return b.getAttribute('data-days') === '0'; })[0];
    bAll.click();
  })();
  await flush(12);
  (function () {
    var req = lastReq('/plans/plan-1/analytics');
    assert(req && req.path.indexOf('days=0') >= 0, 'switching trend window requests days=0');
    assert(text().indexOf('全部历史学习趋势') >= 0, 'trend title follows the all-history window');
    var note = one('.qz-trend-note');
    assert(note !== null && note.textContent.indexOf('更早作答仅保留累计状态，逐日曲线自 2026-11-01 起') >= 0,
      'hasPreLogHistory shows the honest coverage note');
    assert(one('.qz-svg-scroll') !== null, 'long trend (>30 days) uses a horizontally scrollable SVG wrap');
  })();
  /* accFromPct(1,100) === '1%'；denom===0 返回 '—' */
  globalThis.__ANALYTICS_OVERRIDE = Object.assign({}, ANALYTICS, {
    summary: Object.assign({}, ANALYTICS.summary, { totalDone: 100, overallAccuracy: 1 })
  });
  one('.qz-trend-windows').querySelectorAll('.qz-pill').filter(function (b) { return b.textContent.indexOf('近14天') >= 0; })[0].click(); await flush(12);
  (function () {
    var kpi = byText('.qz-kpi', '总体正确率')[0];
    assert(kpi && kpi.textContent.indexOf('1%') >= 0 && kpi.textContent.indexOf('100%') < 0,
      'accFromPct(1, 100) renders 1%, not 100%');
  })();
  globalThis.__ANALYTICS_OVERRIDE = Object.assign({}, ANALYTICS, {
    summary: Object.assign({}, ANALYTICS.summary, { totalDone: 0, overallAccuracy: 100 })
  });
  one('.qz-trend-windows').querySelectorAll('.qz-pill').filter(function (b) { return b.textContent.indexOf('近30天') >= 0; })[0].click(); await flush(12);
  one('.qz-trend-windows').querySelectorAll('.qz-pill').filter(function (b) { return b.textContent.indexOf('近14天') >= 0; })[0].click(); await flush(12);
  (function () {
    var kpi = byText('.qz-kpi', '总体正确率')[0];
    assert(kpi && kpi.textContent.indexOf('—') >= 0 && kpi.textContent.indexOf('100%') < 0,
      'zero denominator renders — instead of 100% or 0%');
  })();
  globalThis.__ANALYTICS_OVERRIDE = null;
  clickText('.qz-back', '返回计划'); await flush(8);

  /* ── q23-G. 需求 8/10：加练组、轻量重启/缓坡、#13 抑制 ── */
  await repaintHome();
  PLAN.todayRemNew = 0;
  PLAN.todayRemReview = 0;
  PLAN.unlearned = 100;
  PLAN.overflowDueCount = 0;
  await repaintHome();
  (function () {
    var extra = one('.qz-extra-group-btn');
    assert(extra !== null && extra.textContent.indexOf('再学一组（10 题）') >= 0,
      'completed focus block offers 再学一组（10 题）');
    globalThis.__QUEUE_BEFORE_EXTRA = REQUESTS.filter(function (r) {
      return r.path.indexOf('/plans/plan-1/queue') >= 0;
    }).length;
    extra.click();
  })();
  await flush(12);
  (function () {
    var req = lastReq('/plans/plan-1/extra-group');
    assert(req && req.path.indexOf('size=10') >= 0, '再学一组 requests /extra-group?size=10');
    assert(one('.qz-imm-count') !== null && one('.qz-imm-count').textContent.indexOf('1 / 2') >= 0,
      'extra group opens in session with its questions');
    assert(REQUESTS.filter(function (r) {
      return r.path.indexOf('/plans/plan-1/queue') >= 0;
    }).length === globalThis.__QUEUE_BEFORE_EXTRA,
      'extra group does not trigger plan queue continuation');
    clickText('.qz-btn', '下一题');
  })();
  await flush(4);
  (function () {
    var done = byText('.qz-btn', '完成本轮');
    assert(done.length === 1, 'extra group ends with 完成本轮 because hasMore is false');
    done[0].click();
  })();
  await flush(12);
  (function () {
    assert(text().indexOf('今日计划已完成') >= 0, 'extra group finishes to summary card');
    assert(one('.qz-extra-group-btn') !== null, 'summary card also offers 再学一组');
    clickText('.qz-btn', '知道了');
  })();
  await flush(6);
  /* 轻量重启弹窗与取消 */
  PLAN.totalOverdueReview = 30;
  PLAN.rampEnabled = false;
  PLAN.rampEndYmd = '';
  await repaintHome();
  (function () {
    var bar = one('.qz-ramp-bar');
    assert(bar !== null && bar.textContent.indexOf('逾期积压 30 张') >= 0, 'overdue backlog shows 轻量重启 entry');
    one('.qz-ramp-open').click();
  })();
  await flush(6);
  (function () {
    assert(one('.qz-ramp-box') !== null, '轻量重启 opens the ramp dialog');
    var d3 = one('.qz-ramp-days').querySelectorAll('.qz-pill').filter(function (b) { return b.getAttribute('data-days') === '3'; })[0];
    assert(d3 !== null, 'ramp dialog offers 3/5/7 days');
    d3.click();
  })();
  await flush(4);
  (function () {
    assert(one('.qz-ramp-preview').textContent.indexOf('每天约 10 题') >= 0,
      'ramp preview computes ceil(totalOverdueReview/days)');
    one('.qz-ramp-confirm').click();
  })();
  await flush(16);
  (function () {
    var req = lastReq('/plans/plan-1/ramp-restart');
    assert(req && req.body && req.body.days === 3 && req.body.dailyReviewCap === 10,
      'ramp confirm POSTs {days,dailyReviewCap}');
    assert(text().indexOf('已开启轻量重启') >= 0, 'ramp start reports success');
    var bar = one('.qz-ramp-bar');
    assert(bar !== null && bar.textContent.indexOf('缓坡回归中 · 至 12/24') >= 0 &&
      bar.textContent.indexOf('退出缓坡限流') >= 0, 'active ramp bar shows end date and cancel button');
    one('.qz-ramp-cancel').click();
  })();
  await flush(16);
  (function () {
    var req = lastReq('/plans/plan-1/ramp-restart');
    assert(req && req.body && req.body.cancel === true, '退出缓坡限流 POSTs {cancel:true}');
    assert(text().indexOf('已分摊的排期保持不变') >= 0, 'ramp cancel states redistributed schedule stays');
  })();
  PLAN.totalOverdueReview = 0;
  PLAN.rampEnabled = false;
  PLAN.rampEndYmd = '';
  PLAN.rampDailyReviewCap = 0;
  /* #13 在 rampEnabled 时抑制弹出，并清理 localStorage 冷却 */
  localStorage.removeItem('fns_quiz_bp_v1:abcdef12:plan-1:day');
  localStorage.removeItem('fns_quiz_bp_v1:abcdef12:plan-1:week');
  PLAN.rampEnabled = true;
  PLAN.rampEndYmd = '2026-12-24';
  PLAN.backpressure = { consecutiveDays: 3, dismissedAt: 0, active: true };
  await repaintHome();
  assert(one('.qz-bp-modal-box') === null && text().indexOf('连续 3 天完成量低于当日配额的 80%') < 0,
    'rampEnabled suppresses the #13 backpressure modal');
  PLAN.rampEnabled = false;
  PLAN.rampEndYmd = '';
  delete PLAN.backpressure;
  PLAN.todayRemNew = 1;
  PLAN.todayRemReview = 1;
  PLAN.unlearned = 600;
  await repaintHome();

  /* ── q23-H. 需求 9：100 题自动续拉 + 5 项硬防护 ── */
  globalThis.__QUEUE_OVERRIDE = {
    plan: PLAN, reviewCount: 0, newCount: 1, questions: [Q1],
    hasMore: true, isExtraGroup: false, remainingNew: 1, remainingReview: 0, totalRemaining: 1,
    softOverflow: false, softOverflowAt: -1
  };
  globalThis.__QUEUE_NEXT_QUESTIONS = [Q2];
  globalThis.__HOLD_QUEUE_NEXT = true;
  globalThis.__EX_BEFORE = REQUESTS.filter(function (r) {
    return r.path.indexOf('/plans/plan-1/queue') >= 0 && r.path.indexOf('exclude=') >= 0;
  }).length;
  one('.qz-cta-b.is-new').click(); await flush(12);
  (function () {
    assert(one('.qz-imm-count').textContent.indexOf('1 / 2') >= 0, 'hasMore queue starts with 1 / 2');
    var next = byText('.qz-btn', '下一题')[0];
    next.click();
    next.click();
  })();
  await flush(6);
  (function () {
    var exReqs = REQUESTS.filter(function (r) {
      return r.path.indexOf('/plans/plan-1/queue') >= 0 && r.path.indexOf('exclude=') >= 0;
    });
    eq(exReqs.length, globalThis.__EX_BEFORE + 1, 'loadingMore lock prevents concurrent double continuation');
    assert(typeof globalThis.__RESOLVE_QUEUE_NEXT === 'function', 'held queue continuation resolver exists');
    globalThis.__RESOLVE_QUEUE_NEXT();
  })();
  await flush(12);
  (function () {
    assert(one('.qz-qstem').textContent.indexOf('属于牙体硬') >= 0,
      'continuation appends the next question');
    assert(one('.qz-imm-count').textContent.indexOf('2 / 2') >= 0, 'count updates after continuation');
  })();
  iconBtn('退出刷题').click(); await flush(10);
  /* 续拉失败：弹错误 toast、保持当前题、绝不 finishWB；重试成功 */
  globalThis.__QUEUE_OVERRIDE = {
    plan: PLAN, reviewCount: 0, newCount: 1, questions: [Q1],
    hasMore: true, isExtraGroup: false, remainingNew: 1, remainingReview: 0, totalRemaining: 1,
    softOverflow: false, softOverflowAt: -1
  };
  globalThis.__QUEUE_NEXT_FAIL = true;
  one('.qz-cta-b.is-new').click(); await flush(12);
  clickText('.qz-btn', '下一题'); await flush(12);
  (function () {
    assert(text().indexOf('加载下一批失败') >= 0, 'continuation failure shows an error toast');
    assert(one('.qz-qstem') !== null && one('.qz-qstem').textContent.indexOf('最外层') >= 0,
      'continuation failure keeps the current question');
    assert(text().indexOf('今日计划已完成') < 0, 'continuation failure never falsely finishes the session');
    clickText('.qz-btn', '下一题');
  })();
  await flush(12);
  assert(one('.qz-qstem').textContent.indexOf('属于牙体硬') >= 0,
    'retrying continuation after failure loads the next question');
  iconBtn('退出刷题').click(); await flush(10);
  /* 空数组立即停续拉并 finishWB */
  globalThis.__QUEUE_OVERRIDE = {
    plan: PLAN, reviewCount: 0, newCount: 1, questions: [Q1],
    hasMore: true, isExtraGroup: false, remainingNew: 1, remainingReview: 0, totalRemaining: 1,
    softOverflow: false, softOverflowAt: -1
  };
  globalThis.__QUEUE_NEXT_EMPTY = true;
  one('.qz-cta-b.is-new').click(); await flush(12);
  clickText('.qz-btn', '下一题'); await flush(12);
  assert(text().indexOf('今日计划已完成') >= 0, 'empty continuation stops hasMore and finishes cleanly');
  clickText('.qz-btn', '知道了'); await flush(6);
  globalThis.__QUEUE_OVERRIDE = null;
  globalThis.__QUEUE_NEXT_QUESTIONS = null;
  globalThis.__QUEUE_NEXT_EMPTY = false;
  globalThis.__HOLD_QUEUE_NEXT = false;
  globalThis.__QUEUE_NEXT_FAIL = false;

  /* ── q23-I. R7：错题本移出错题本与收藏夹取消收藏真实行操作 ── */
  clickText('.qz-tab', '错题本'); await flush(14);
  (function () {
    var rows = all('.qz-res-row');
    var drop = null;
    for (var i = 0; i < rows.length && !drop; i++) {
      var btns = rows[i].querySelectorAll('.qz-btn');
      for (var j = 0; j < btns.length; j++) {
        if (btns[j].textContent.indexOf('移出错题本') >= 0) { drop = btns[j]; break; }
      }
    }
    assert(drop !== null, 'wrong-book row offers 移出错题本');
    drop.click();
  })();
  await flush(12);
  (function () {
    var req = lastReq('/meta');
    assert(req && req.body && req.body.qid === 'w1' && req.body.isWrongBook === false,
      '移出错题本 POSTs /meta {qid,isWrongBook:false}');
    eq(count('.qz-res-row'), 49, '移出错题本 removes the row');
  })();
  await repaintHome();
  clickText('.qz-tab', '收藏夹'); await flush(12);
  (function () {
    var rows = all('.qz-res-row');
    var drop = null;
    for (var i = 0; i < rows.length && !drop; i++) {
      var btns = rows[i].querySelectorAll('.qz-btn');
      for (var j = 0; j < btns.length; j++) {
        if (btns[j].textContent.indexOf('取消收藏') >= 0) { drop = btns[j]; break; }
      }
    }
    assert(drop !== null, 'favorite row offers 取消收藏');
    drop.click();
  })();
  await flush(12);
  (function () {
    var req = lastReq('/meta');
    assert(req && req.body && req.body.qid === 'q1' && req.body.isFavorite === false,
      '取消收藏 POSTs /meta {qid,isFavorite:false}');
    eq(count('.qz-res-row'), 0, '取消收藏 removes the row');
  })();

  /* ── 已会乐观 UI + 切题防乱序 + 失败回滚不污染当前题 ── */
  await repaintHome();
  clickText('.qz-tab', '章节刷题'); await flush(8);
  clickText('.qz-bank', '口腔专业期末考试题'); await flush(8);
  expand(byText('.qz-acc-h', '大一期末')[0]); await flush(4);
  expand(byText('.qz-node.is-group', '医学细胞生物学')[0].querySelector('.qz-node-h')); await flush(4);
  clickText('.qz-node', '第二章 细胞膜'); await flush(12);
  globalThis.__HOLD_LEARNED = true;
  (function () {
    var learned = one('.qz-learned-btn');
    assert(learned !== null, 'chapter session offers 已会');
    learned.click();
    assert(one('.qz-learned-btn') === null, '已会 optimistically removes the 已会 key before the response');
    assert(byText('.qz-btn', '下一题').length === 1, '已会 optimistically swaps the bar to 下一题');
    clickText('.qz-btn', '下一题');
  })();
  await flush(6);
  assert(one('.qz-qstem').textContent.indexOf('跨膜转运') >= 0, 'switched to Q9 while learned response is pending');
  (function () {
    var r = globalThis.__RESOLVE_LEARNED;
    globalThis.__RESOLVE_LEARNED = null;
    if (r) { r(); }
  })();
  await flush(12);
  (function () {
    var optA = one('.qz-opt[data-orig="A"]');
    var optB = one('.qz-opt[data-orig="B"]');
    assert(optA && !optA.disabled && !optA.getAttribute('data-state'), 'stale learned response never marks Q9 option A');
    assert(optB && !optB.disabled && !optB.getAttribute('data-state'), 'stale learned response never marks Q9 option B');
    assert(one('#qz-fold') && !one('#qz-fold').classList.contains('is-open'), 'stale learned response never opens Q9 fold');
    assert(one('.qz-qstem').textContent.indexOf('跨膜转运') >= 0, 'stale learned response never switches away from Q9');
  })();
  globalThis.__FAIL_LEARNED = true;
  (function () {
    var learned = one('.qz-learned-btn');
    assert(learned !== null, 'Q9 offers 已会');
    learned.click();
    assert(one('.qz-learned-btn') === null, 'Q9 已会 optimistically removes the key');
    clickText('.qz-btn', '下一题');
  })();
  await flush(12);
  (function () {
    assert(text().indexOf('操作失败') >= 0, 'failed 已会 surfaces an error toast');
    assert(one('.qz-qstem').textContent.indexOf('关于细胞膜的结构') >= 0, 'failed 已会 never switches back to Q9');
    var optA = one('.qz-opt[data-orig="A"]');
    assert(optA && !optA.disabled && !optA.getAttribute('data-state'), 'failed 已会 never disables Q11 options');
    iconBtn('上一题').click();
  })();
  await flush(8);
  (function () {
    assert(one('.qz-qstem').textContent.indexOf('跨膜转运') >= 0, 'returning to Q9 shows the rolled-back question');
    assert(one('.qz-learned-btn') !== null, 'failed 已会 rollback restores Q9 已会 key');
    var optA = one('.qz-opt[data-orig="A"]');
    assert(optA && !optA.disabled && !optA.getAttribute('data-state'), 'failed 已会 rollback restores Q9 options');
  })();
  iconBtn('退出刷题').click(); await flush(10);

  /* ── 静默预取：会话代际 sessionGen 丢弃旧批次响应 ── */
  await repaintHome();
  globalThis.__QUEUE_OVERRIDE = {
    plan: PLAN, reviewCount: 0, newCount: 1, questions: [Q1],
    hasMore: true, isExtraGroup: false, remainingNew: 1, remainingReview: 0, totalRemaining: 1,
    softOverflow: false, softOverflowAt: -1
  };
  globalThis.__QUEUE_NEXT_QUESTIONS = [Q2];
  globalThis.__HOLD_QUEUE_NEXT = true;
  one('.qz-cta-b.is-new').click(); await flush(12);
  assert(typeof globalThis.__RESOLVE_QUEUE_NEXT === 'function', 'boundary prefetch is in flight');
  iconBtn('退出刷题').click(); await flush(10);
  globalThis.__QUEUE_OVERRIDE = {
    plan: PLAN, reviewCount: 0, newCount: 1, questions: [Q1],
    hasMore: false, isExtraGroup: false, remainingNew: 0, remainingReview: 0, totalRemaining: 0,
    softOverflow: false, softOverflowAt: -1
  };
  one('.qz-cta-b.is-new').click(); await flush(12);
  (function () {
    var r = globalThis.__RESOLVE_QUEUE_NEXT;
    globalThis.__RESOLVE_QUEUE_NEXT = null;
    if (r) { r(); }
  })();
  await flush(12);
  assert(one('.qz-imm-count').textContent.indexOf('1 / 1') >= 0, 'stale prefetch from old sessionGen is discarded');
  assert(one('.qz-qstem').textContent.indexOf('最外层') >= 0, 'new session stays on its own question');
  iconBtn('退出刷题').click(); await flush(10);
  globalThis.__QUEUE_OVERRIDE = null;
  globalThis.__QUEUE_NEXT_QUESTIONS = null;
  globalThis.__HOLD_QUEUE_NEXT = false;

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

// TestQuizV2ScriptPinsTheSchedulingContract pins the q13 additions: the M9 plan settings, the M10
// three-branch forecast with its back-pressure bar, and the M11 option elimination, personal
// diagnosis and single-card trajectory. It also re-runs the three static bans on the new markup.
//
// TestQuizV2ScriptPinsTheSchedulingContract 钉住 q13 新增的三块：M9 的计划设置、M10 的三分支预测与
// 反压确认条、M11 的选项排除、个人诊断与单题轨迹。它同时对新增标记重跑三条静态禁令。
func TestQuizV2ScriptPinsTheSchedulingContract(t *testing.T) {
	for _, want := range []string{
		// M9：五个调度字段与它们的控件。
		"scheduleMode", "batchSize", "reviewInterleave", "subjectOrder", "deadlineAt",
		"qz-subj-order", "qz-subj-preset", "按基础到临床预设排序",
		"院校真题库按院校列表排序",
		"含整套病例会一并学完", "今日新学定额已满，顺手学完这最后一套共用病例",
		// M10：三分支、观察期、反压与撤销。
		"inObservationPeriod", "horizonDays", "branches", "presets",
		"前 14 天为数据观察期", "qz-fc-line", "qz-bp-bar",
		"/quota/apply", "/quota/undo", "确认调整", "一键撤销上次调整", "prevQuota",
		// M11：排除交互、逆映射上报、净作答计时。
		"qz-opt-x", "is-excluded", "excludedTrace", "finalExcluded", "attemptId",
		"visibilitychange", "visibilityState", "activeElapsed",
		// M11：第二层 AI 与单题轨迹。
		"/questions/ai-diagnosis", "AI 错因分析", "isTwoChoiceMiss", "qz-diag-1v1",
		"qz-traj-day", "dayYmd", "flashbacks", "firstWrongAt", "flashbackCount",
		// 底栏只有一个 AI 入口，且它不再是全站共享解析。
		"qz-diag-bar-btn", "查看错因分析（已有）", "个人错因分析 · 仅本人可见，基于本次作答轨迹生成",
		// q16：AI 错因分析替换「问 AI」、排期依据、展开滑到答案、自定义题库与导入工作台。
		"autoScrollToExplain", "qz-auto-scroll-explain", "展开解析后自动滑到答案",
		"排期依据",
		"customBankQuota", "qz-custom-bank", "已导入 ", "导入自定义题库",
		"/custom-banks/preview", "/custom-banks/import", "previewToken", "wouldExceed",
		"typeBreakdown", "samples", "stripLeadNumber", "chunkSize", "qz-sample",
		"qz-custom-quota", "qz-bank-custom", "超出联系站长扩容",
		// q17：第 7 个页签「题库管理」、重命名 PATCH 与官方库只读清单。
		"qz-banks-h", "qz-bankrow", "qz-custom-rename-one", "删除自定义题库",
		"官方内置 · 不可修改", "apiPatch", "qz-official-list",
		// q14：竞态隔离、相关笔记开关、自动跳题延时/提醒、解析折叠定位、树形分离、触控防误触。
		"autoNextDelayMs", "autoExpandExplain", "relatedNotesEnabled", "/related-notes",
		"qz-autonext-hint", "qz-autonext-delay", "qz-auto-expand-explain",
		"qz-fold-toggle", "qz-caret-btn", "qz-qstage", "is-leaving",
		"_swipeBlockClickUntil", "_cardEl", "cardScope",
		// q15：不全科目顺序与徽标、裸 id 兜底匹配、FSRS-5 M3 跳过明天文案。
		"qz-subj-part", "bareNodeId", "按题目难度延后到 6–14 天后巩固",
	} {
		if !strings.Contains(blogQuizV2Script, want) {
			t.Errorf("blogQuizV2Script never mentions %q", want)
		}
	}
	if strings.Contains(blogQuizV2Script, "直接排在 4 天后巩固") {
		t.Error("blogQuizV2Script still carries the obsolete 4-day explanation")
	}
	/* 选项排除的题型门控：判断题与两个选项的题必须走同一条长度判据，
	   而不是在每个调用点各写一份 if。 */
	if !strings.Contains(blogQuizV2Script, "optionRows(q).length >= 3") {
		t.Error("blogQuizV2Script does not gate option elimination on the option count")
	}
	for _, banned := range []string{"\x60", "rgba(", "--line"} {
		if strings.Contains(blogQuizV2Script, banned) {
			t.Errorf("blogQuizV2Script contains %q", banned)
		}
	}
	for _, banned := range []string{"rgba(", "--line"} {
		if strings.Contains(blogQuizV2CSS, banned) {
			t.Errorf("blogQuizV2CSS contains %q", banned)
		}
	}
	for _, want := range []string{
		".qz-opt-x", ".qz-opt.is-excluded", ".qz-diag-1v1", ".qz-diag-fold",
		".qz-fc-line.is-optimistic", ".qz-fc-line.is-base", ".qz-fc-line.is-stress",
		".qz-bp-bar", ".qz-traj-day", ".qz-subj-row", ".qz-soft-overflow", ".qz-cta-note",
		".qz-autonext-hint", ".qz-fold-toggle", ".qz-caret-btn", ".qz-qstage", ".qz-qwrap.is-leaving",
		".qz-subj-part", ".qz-srs-explain[hidden]{display:none}", ".qz-btn.is-active",
		".qz-custom", ".qz-custom-quota", ".qz-custom-drop", ".qz-custom-quota-bar.is-over",
		".qz-bank-custom", ".qz-sample", ".qz-sample-fold-b[hidden]",
		".qz-bankrow", ".qz-bankrow-ro", ".qz-banks-h",
	} {
		if !strings.Contains(blogQuizV2CSS, want) {
			t.Errorf("blogQuizV2CSS never styles %q", want)
		}
	}
	/* 新增组件只读三轨令牌，因此暗色轨道自动跟随；两处需要「暗底上再压一档」的
	   规则必须同时有 html.dark 与 html:not(.light) 两条孪生声明。 */
	for _, twin := range []string{"html.dark .qz-opt.is-excluded", "html:not(.light) .qz-opt.is-excluded"} {
		if !strings.Contains(blogQuizV2CSS, twin) {
			t.Errorf("blogQuizV2CSS is missing the dark-track twin %q", twin)
		}
	}
}

// TestQuizV2Frontend is this round's gate: it runs the same DOM harness (which now also drives the
// mastery/unmaster pair, the self-referencing option guard, the letter realignment of explanations and
// AI diagnoses, the quota-overflow index, the misclick revert and the focus-aware time caps) and then
// pins the markup and the stylesheet rules those behaviours depend on.
//
// TestQuizV2Frontend 是本轮的闸门：它跑同一套 DOM 垫片（现在还会走一遍掌握/取消掌握、自指选项守卫、
// 解析与 AI 诊断的字母换算、配额溢出下标、误触撤回与失焦停表），再钉住这些行为依赖的标记与样式规则。
func TestQuizV2Frontend(t *testing.T) {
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

	for _, want := range []string{
		// 掌握 / 取消掌握：同一个键的两种状态，以及取消掌握的那一次请求。
		"'已掌握 √'", "is-master is-active", "action: 'unmaster'", "已取消掌握，恢复正常复习",
		"unmasterSubjective", "qz-subj-unmaster",
		// 自指选项不洗、解析字母换算、AI 占位符对齐。
		"hasOrderSensitiveOptions", "ORDER_SENSITIVE_RE", "translateExplainLetters",
		"qz-mapped-ref", "qz-explain-map-tip", "已按当前乱序画面换算字母",
		"resolveOptTokens", "\\{\\{\\s*OPT", "optionOrder",
		// 配额溢出的下标与文案。
		"softOverflowAt", "paintSoftOverflow", "今日新学定额已满，顺手学完这最后一套共用病例",
		// 点错 / 看错。
		"qz-misclick-btn", "/answer/retract", "已撤回错判，请重新作答", "_parentIid",
		// 失焦停表与分题型封顶。
		"isFocusActive", "winFocused", "settleActive", "questionTimeCapMs",
		"300000", "240000", "180000", "120000",
		// 无难度题与筛选说明。
		"无官方难度标注的题（如部分自定义/佛脚题库）按中等 10 天起步",
		// q19：网络 502 白名单重试与 attemptId 统一（Ops-1 + #5.5）。
		"RETRY_DELAYS", "[1000, 2000, 3000, 5000, 6000]", "服务更新或网络波动，正在无感重试...",
		"retryableReq", "transientErr", "resetAttemptState", "startAttemptClock",
		"qz-retry-bar", "qz-attempt-ph", "setAttemptPhase",
		// q19：#5.4 GFM 表格与流式尾部。
		"mdTable", "mdBody", "mdIsSep", "mdCells", "qz-md-table-wrap",
		"explainCommitBoundary", "explainTailDisplay", "表格整理中...",
		// q19：#5.7 单题轨迹里的作答过程。
		"qz-traj-choice", "qz-traj-ex", "excludedTrace", "finalExcluded",
		// q19：#12「已会」与撤回（点错也统一走 /answer/retract）。
		"markLearned", "retractAnswer", "toastAction", "qz-toast-act",
		"/answer/retract", "undo_learned", "'misclick'",
		// q19：#15 三口径与 #16 章节名两行折行。
		"planTodayUniqueDone", "profileTodayUniqueDone", "qz-sum-daily", "qz-home-daily",
		"countKeys", "qz-weak-t", "is-open",
		// q19：#3/#21 范围树整行勾选、跨库同名联动、低题量预警与诚实完成文案。
		"qz-tree-cb", "normSubjectName", "SUBJECT_ALIASES", "口腔解剖生理学",
		"检测到其他已选题库也包含", "一并排除", "qz-link-uncheck-ok",
		"qz-est-warn", "filtered_by_type", "low_scope_volume", "exhausted",
		"范围已全部学完（", "今日配额已完成 · 明天再来", "qz-done-all",
		// q19：#8/#9/#10/#13/#14 计划编辑器与首页。
		"quotaMode", "batchTarget", "qz-quota-cards", "qz-quota-card",
		"qz-deadline-expired", "deadlineExpired", "drawMode",
		"legacy", "order_chap_rand", "reverse_chap_rand", "subject_rand",
		"qz-start-box", "qz-start-chapter", "qz-start-qid", "preview-start",
		"beforeAction", "undoPresetSubjects", "qz-start-preview",
		"qz-unlimited-line", "batchComplete", "poolExhausted", "next-batch",
		"qz-batch-done", "qz-next-batch",
		"backpressure", "qz-bp-ratio", "qz-bp-confirm", "qz-bp-dismiss",
		"weekly-smart", "qz-weekly-toggle", "qz-weekly-table", "qz-weekly-q",
		"WEEK_ORDER", "[1, 2, 3, 4, 5, 6, 0]", "连续0", "平滑保底", "均值",
		"qz-weekly-btn", "openWeeklySmartDialog",
		// q19：#2 题目纠错与站长纠错管理。
		"isOwner", "qz-fb-admin-btn", "纠错管理", "qz-fb-btn", "/feedback",
		"私有自定义题库暂不支持向站长报错", "qz-fb-resolve", "qz-fb-send",
		// q19：#6 划词高亮与批注。
		"annotations", "qz-hl", "qz-hl-n1", "data-ann-id",
		"qz-ann-badge", "qz-ann-ln", "qz-mapped-ref", "qz-ann-bubble",
		"qz-ann-swatch", "getSelection", "annPatchRemote", "annDeleteRemote",
		"annAnchorKey", "annValidForLine", "qz-sticky", "整题笔记", "标注",
		"原文锚点已更新 · 历史批注摘录", "qz-note-trigger", "flushSticky", "selectionchange",
		// q19：#7/#12 回闪阶梯与已会入口。
		"FLASH_GAPS", "[2, 5, 10]", "FLASH_MAX_ROUNDS", "dayReps", "dayStreak",
		"flashbackCapReached", "今日已巩固 6 轮，暂入明日继续复习",
		"已会", "qz-learned-btn", "markLearnedStandalone",
		// q19：#17 错题本分页与重刷全部。
		"qz-pager-prev", "qz-pager-next", "qz-pager-info", "var limit = 200;",
		"已取最新 ", "qz-board-pager",
	} {
		if !strings.Contains(blogQuizV2Script, want) {
			t.Errorf("blogQuizV2Script never mentions %q", want)
		}
	}
	for _, want := range []string{
		".qz-srs-act.is-master.is-active", ".qz-mapped-ref", ".qz-misclick-btn", ".qz-explain-map-tip",
		".qz-btn.is-master.is-active", ".qz-soft-overflow[hidden]{display:none}",
		".qz-retry-bar", ".qz-retry-bar[hidden]{display:none}",
		".qz-attempt-ph", ".qz-attempt-ph[hidden]{display:none}",
		".qz-md-table-wrap", ".qz-md-table",
		".qz-traj-choice", ".qz-traj-ex",
		".qz-toast.is-act", ".qz-toast-b",
		".qz-sum-daily", ".qz-home-daily",
		".qz-weak-t", ".qz-weak-t.is-open",
		".qz-tree-cb", ".qz-est-warn", ".qz-est-warn[hidden]{display:none}",
		".qz-done-all", ".qz-unlimited-line", ".qz-batch-done[hidden]{display:none}",
		".qz-quota-cards", ".qz-quota-card", ".qz-quota-extra[hidden]{display:none}",
		".qz-deadline-expired[hidden]{display:none}",
		".qz-start-box[hidden]{display:none}", ".qz-start-row", ".qz-start-preview[hidden]{display:none}",
		".qz-weekly-box[hidden]{display:none}", ".qz-weekly-table", ".qz-weekly-tag",
		".qz-fb-row", ".qz-fb-status", ".qz-fb-cats",
		".qz-hl", ".qz-hl-n1", ".qz-hl-n4", ".qz-ann-badge",
		".qz-ann-bubble[hidden]{display:none}", ".qz-ann-swatch",
		".qz-sticky", ".qz-sticky[hidden]{display:none}", ".qz-sticky-quote",
		".qz-sticky-stale", ".qz-note-trigger", ".qz-note-trigger-dot[hidden]{display:none}",
		".qz-learned-btn", ".qz-sheetp-f",
		".qz-bp-modal-box[hidden]{display:none}",
		".qz-pager[hidden]{display:none}",
	} {
		if !strings.Contains(blogQuizV2CSS, want) {
			t.Errorf("blogQuizV2CSS never styles %q", want)
		}
	}
	/* 三轨配色：新增规则一律用 color-mix 从令牌派生，不许出现 rgba() 或 --line。 */
	for _, banned := range []string{"rgba(", "--line"} {
		if strings.Contains(blogQuizV2CSS, banned) {
			t.Errorf("blogQuizV2CSS contains %q", banned)
		}
	}
	if strings.Contains(blogQuizV2Script, "\x60") {
		t.Fatal("blogQuizV2Script contains a backtick")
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
		"ai-diagnosis?stream=1",
		"qz-ask-trace",
	} {
		if !strings.Contains(blogQuizV2Script, want) {
			t.Errorf("blogQuizV2Script never mentions %q", want)
		}
	}
	if !regexp.MustCompile(`^q26-[0-9a-f]{8}$`).MatchString(blogQuizV2AssetVer) {
		t.Errorf("blogQuizV2AssetVer = %q, want q26-<8 hex content hash>", blogQuizV2AssetVer)
	}
	if !regexp.MustCompile(`^q26-[0-9a-f]{8}$`).MatchString(quizGuestAssetVer) {
		t.Errorf("quizGuestAssetVer = %q, want q26-<8 hex content hash>", quizGuestAssetVer)
	}
	if !regexp.MustCompile(`^q26-[0-9a-f]{8}$`).MatchString(quizCSSVer) {
		t.Errorf("quizCSSVer = %q, want q26-<8 hex content hash>", quizCSSVer)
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
		"qz-srs-explain", "排期依据",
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
		/* optionOrder 现在是诊断请求里的「这一张卡片的显示顺序」，不是上一版那种
		   「把数组洗一遍、把字母一起搬走」的错。它必须存在，且只出现在请求体里。 */
		if !strings.Contains(blogQuizV2Script, "optionOrder: optionRows(q).map") {
			t.Error("blogQuizV2Script mentions optionOrder but never sends the card option order")
		}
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

// TestQuizV2Q19CSSContracts pins the q19 stylesheet red lines: no rgba()/--line/#a4703c,
// no re-declared --gsec-* custom properties, every html.dark rule has an html:not(.light) twin,
// and every new hidden-capable component explicitly declares [hidden]{display:none}.
//
// TestQuizV2Q19CSSContracts 钉住 q19 样式表红线：无 rgba()/--line/#a4703c，不重声明 --gsec-*，
// 每条 html.dark 都有 html:not(.light) 孪生，所有新依赖 [hidden] 的组件都显式声明 display:none。
func TestQuizV2Q19CSSContracts(t *testing.T) {
	css := blogQuizV2CSS
	for _, banned := range []string{"rgba(", "--line", "#a4703c"} {
		if strings.Contains(css, banned) {
			t.Errorf("blogQuizV2CSS contains banned %q", banned)
		}
	}
	clean := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(css, "")
	lines := strings.Split(clean, "\n")
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "//") || strings.HasPrefix(trim, "*") ||
			strings.HasPrefix(trim, "/*") || strings.HasPrefix(trim, "@media") {
			continue
		}
		if strings.Contains(trim, "--gsec-") {
			t.Errorf("blogQuizV2CSS re-declares or references --gsec-* at line %d: %s", i+1, trim)
		}
		if idx := strings.Index(trim, "html.dark "); idx >= 0 {
			rest := trim[idx+len("html.dark "):]
			if end := strings.Index(rest, "{"); end >= 0 {
				sel := strings.TrimSpace(rest[:end])
				if sel != "" && !strings.Contains(css, "html:not(.light) "+sel) {
					t.Errorf("html.dark %s has no html:not(.light) %s twin", sel, sel)
				}
			}
		}
	}
	for _, cls := range []string{
		".qz-retry-bar", ".qz-attempt-ph", ".qz-est-warn", ".qz-batch-done",
		".qz-quota-extra", ".qz-deadline-expired", ".qz-start-box", ".qz-start-preview",
		".qz-weekly-box", ".qz-sticky", ".qz-sticky-stale", ".qz-ann-bubble",
		".qz-bp-modal-box", ".qz-pager",
	} {
		want := cls + "[hidden]{display:none}"
		if !strings.Contains(css, want) {
			t.Errorf("blogQuizV2CSS is missing the explicit hidden rule %q", want)
		}
	}
}

// TestQuizV2Q19StateMachineContracts pins the q19 state-machine and DOM-safety invariants
// that are easy to regress silently: the single attempt-reset helper is wired into every
// re-entry path, the retry whitelist is limited to GET and POST /answer, the flashback ladder
// is [2, 5, 10], and the annotation code never touches Range APIs the JSDOM shim lacks.
//
// TestQuizV2Q19StateMachineContracts 钉住 q19 的状态机与 DOM 安全不变量：唯一重置助手接入
// 所有重入入口，重试白名单只限 GET 与 POST /answer，回闪阶梯为 [2, 5, 10]，批注代码不碰
// JSDOM 垫片缺少的 Range API。
func TestQuizV2Q19StateMachineContracts(t *testing.T) {
	js := blogQuizV2Script
	if n := strings.Count(js, "resetAttemptState("); n < 8 {
		t.Errorf("resetAttemptState is called only %d times; every re-entry path must use it", n)
	}
	for _, want := range []string{
		"return m === 'POST' && String(path) === API + '/answer';",
		"var RETRY_DELAYS = [1000, 2000, 3000, 5000, 6000];",
		"var FLASH_GAPS = [2, 5, 10];",
		"var FLASH_MAX_ROUNDS = 6;",
		"var WEEK_ORDER = [1, 2, 3, 4, 5, 6, 0];",
		"if (!q._shownAt) { startAttemptClock(q); }",
		"typeof window.getSelection !== 'function'",
		"if (isPrivateBank(q)) {",
		"bk.indexOf('c_') === 0",
		"SUBJECT_ALIASES",
		"'口腔解剖学': '口腔解剖生理学'",
		"splitSiblings(sel, lv < 0 ? roots : arr(path[lv].children), path[lv + 1]);",
		"POST /api/blog/quiz/answer",
		"scope=admin",
		"reason: 'undo_learned'",
		"var limit = 200;",
		"cap = 600",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("blogQuizV2Script is missing q19 invariant %q", want)
		}
	}
	for _, banned := range []string{"createRange", "splitText", "document.createRange"} {
		if strings.Contains(js, banned) {
			t.Errorf("blogQuizV2Script uses %q; the JSDOM shim has no Range API", banned)
		}
	}
}

// TestQuizV2ScriptGuestHooks 验证刷题主脚本只挂载极简游客钩子，并正确排除导入接口重试与拦截三处原始 fetch。
func TestQuizV2ScriptGuestHooks(t *testing.T) {
	js := blogQuizV2Script
	if n := strings.Count(js, "fetch("); n != 4 {
		t.Errorf("blogQuizV2Script raw fetch( count = %d, want 4", n)
	}

	reqIdx := strings.Index(js, "function req(method, path, body, hooks) {")
	if reqIdx < 0 {
		t.Fatal("missing req() declaration")
	}
	reqHead := js[reqIdx : reqIdx+180]
	if !strings.Contains(reqHead, "window.__qzGuestFetch") {
		t.Errorf("req() top missing window.__qzGuestFetch hook: %s", reqHead)
	}

	cpIdx := strings.Index(js, "function apiCustomPreview(p) {")
	if cpIdx < 0 {
		t.Fatal("missing function apiCustomPreview(p) {")
	}
	cpEnd := strings.Index(js[cpIdx:], "var opt =")
	if cpEnd < 0 {
		t.Fatal("missing var opt = inside apiCustomPreview")
	}
	cpHead := js[cpIdx : cpIdx+cpEnd]
	gIdx := strings.Index(cpHead, "window.__qzGuest.previewCustomBank")
	bIdx := strings.Index(cpHead, "window.__qzGuestBlocked('custom-bank')")
	if gIdx < 0 {
		t.Errorf("apiCustomPreview missing window.__qzGuest.previewCustomBank hook: %s", cpHead)
	}
	if bIdx < 0 {
		t.Errorf("apiCustomPreview missing fallback window.__qzGuestBlocked('custom-bank'): %s", cpHead)
	}
	if gIdx >= 0 && bIdx >= 0 && gIdx >= bIdx {
		t.Errorf("apiCustomPreview must check previewCustomBank before __qzGuestBlocked fallback")
	}

	checks := []struct {
		fn      string
		feature string
	}{
		{"function streamAIExplain(q, btn) {", "window.__qzGuestBlocked('ai-explain')"},
		{"function loadDiagnosis(q, opts) {", "window.__qzGuestBlocked('ai-diagnosis')"},
	}
	for _, ck := range checks {
		idx := strings.Index(js, ck.fn)
		if idx < 0 {
			t.Fatalf("missing %s", ck.fn)
		}
		head := js[idx : idx+220]
		if !strings.Contains(head, ck.feature) {
			t.Errorf("%s top missing %s: %s", ck.fn, ck.feature, head)
		}
	}

	for _, want := range []string{
		"if (p.indexOf(API + '/import-guest-progress') === 0) { return false; }",
		"if (!window.__qzGuestFetch)",
		"window.__qzGuest.isGuestMode",
		"佛脚题库码获取（游客不可用）",
		"游客不可用佛脚题库导入",
		"导入游客本地备份 JSON",
		"accept = '.json,application/json'",
		"API + '/import-guest-progress'",
		"跳过重复或非公开题 ",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("blogQuizV2Script missing guest hook/import fragment %q", want)
		}
	}
}

// TestQuizV2GuestPageAndGateRoutes 验证 /blog/quiz/guest、/blog/quiz-guest.js 与刷题门禁页游客入口契约。
func TestQuizV2GuestPageAndGateRoutes(t *testing.T) {
	quizGateLimiter.reset()
	r, _ := newQuizTestEngine(t, []string{"secret-pass"})

	// 1. 无 Cookie 访问 /blog/quiz/guest 应直接 200，且先加载 quiz-guest.js 再加载 quiz.js。
	for _, method := range []string{"GET", "HEAD"} {
		rec := quizDo(r, method, "/blog/quiz/guest", "", nil)
		if rec.Code != 200 {
			t.Fatalf("%s /blog/quiz/guest = %d, want 200", method, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "private, no-store" {
			t.Errorf("%s /blog/quiz/guest Cache-Control = %q, want private, no-store", method, cc)
		}
		if robots := rec.Header().Get("X-Robots-Tag"); robots != "noindex, nofollow" {
			t.Errorf("%s /blog/quiz/guest X-Robots-Tag = %q, want noindex, nofollow", method, robots)
		}
		if method == "GET" {
			body := rec.Body.String()
			for _, want := range []string{
				`data-mode="guest"`,
				`data-gate-enabled="0"`,
				`data-initial-tab="plan"`,
			} {
				if !strings.Contains(body, want) {
					t.Errorf("/blog/quiz/guest body missing %s", want)
				}
			}
			guestTag := `<script defer src="/blog/quiz-guest.js?v=` + quizGuestAssetVer + `"></script>`
			mainTag := `<script defer src="/blog/quiz.js?v=` + blogQuizV2AssetVer + `"></script>`
			gIdx := strings.Index(body, guestTag)
			mIdx := strings.Index(body, mainTag)
			if gIdx < 0 || mIdx < 0 || gIdx >= mIdx {
				t.Errorf("script order invalid: guest=%d main=%d", gIdx, mIdx)
			}
		}
	}

	// 2. /blog/quiz-guest.js 公开且带 immutable 缓存，含 __qzGuestFetch。
	for _, method := range []string{"GET", "HEAD"} {
		rec := quizDo(r, method, "/blog/quiz-guest.js", "", nil)
		if rec.Code != 200 {
			t.Fatalf("%s /blog/quiz-guest.js = %d, want 200", method, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/javascript") {
			t.Errorf("%s /blog/quiz-guest.js Content-Type = %q", method, ct)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
			t.Errorf("%s /blog/quiz-guest.js Cache-Control = %q", method, cc)
		}
		if method == "GET" {
			js := rec.Body.String()
			if !strings.Contains(js, "__qzGuestFetch") || !strings.Contains(js, "__qzGuestBlocked") {
				t.Errorf("/blog/quiz-guest.js missing __qzGuestFetch or __qzGuestBlocked")
			}
		}
	}

	// 3. 刷题门禁页应展示游客入口与大字 inline SVG 防丢警告（零 emoji），书架门禁页不展示。
	gateRec := quizDo(r, "GET", "/blog/quiz", "", nil)
	if gateRec.Code != 200 {
		t.Fatalf("GET /blog/quiz gate = %d, want 200", gateRec.Code)
	}
	gateBody := gateRec.Body.String()
	for _, want := range []string{
		`class="gate-guest-btn" href="/blog/quiz/guest"`,
		"我没有身份令牌，进入本地游客模式",
		`class="gate-guest-warn"`,
		`class="gate-guest-warn-ico"`,
		"重要提醒：",
		"Safari 策略",
		"font-size:1.125rem",
	} {
		if !strings.Contains(gateBody, want) {
			t.Errorf("quiz gate page missing %q", want)
		}
	}
	for i, u := range utf16.Encode([]rune(blogStudyGatePage + blogStudyGateShellCSS)) {
		if (u >= 0x2600 && u <= 0x27BF) || (u >= 0xD83C && u <= 0xDBFF) || u == 0xFE0F {
			t.Fatalf("gate page/css carries emoji/symbol code unit U+%04X@%d", u, i)
		}
	}
	shelfRec := quizDo(r, "GET", "/blog/shelf", "", nil)
	if shelfRec.Code != 200 {
		t.Fatalf("GET /blog/shelf gate = %d, want 200", shelfRec.Code)
	}
	shelfBody := shelfRec.Body.String()
	if strings.Contains(shelfBody, `class="gate-guest-btn"`) ||
		strings.Contains(shelfBody, `class="gate-guest-warn"`) ||
		strings.Contains(shelfBody, `href="/blog/quiz/guest"`) {
		t.Errorf("shelf gate page must not render quiz guest entry")
	}
}

// TestQuizV2PerfContracts pins the performance contracts added in the static-asset / interaction
// optimization round: content-hashed assets, LRU rich-line cache, 0-annotation fast path, optimistic
// op sequence guards, sessionGen prefetch isolation, lazy tree/accordion rendering, and CSS motion
// / mobile GPU rules.
//
// TestQuizV2PerfContracts 钉住本轮静态资源与交互流畅度优化的契约：内容哈希、富文本 LRU 缓存、
// 0 批注快路径、乐观序列号防乱序、sessionGen 预取隔离、折叠树懒渲染与移动端 CSS 动效规则。
func TestQuizV2PerfContracts(t *testing.T) {
	for _, want := range []string{
		"RICH_CACHE_MAX = 300",
		"if (!kept.length)",
		"inlineFmt(line)",
		"q._opSeq",
		"isCurrentCard",
		"sessionGen",
		"_prefetching",
		"function warmPlanBatch",
		"function warmQuestionBatch",
		"function maybeWarmNext",
		"_qzTreeCtx",
		"_qzAcc",
		"_qzGroup",
		"_optRowsKey",
		"_orderSensitive",
	} {
		if !strings.Contains(blogQuizV2Script, want) {
			t.Errorf("blogQuizV2Script is missing perf contract %q", want)
		}
	}
	for _, banned := range []string{"querySelectorAll('input:checked')", "querySelectorAll(\"input:checked\")"} {
		if strings.Contains(blogQuizV2Script, banned) {
			t.Errorf("blogQuizV2Script relies on DOM checked inputs instead of pure memory: %q", banned)
		}
	}
	for _, want := range []string{
		".qz-tree,.qz-acc,.qz-sheetp-b,.qz-list{content-visibility:auto;contain-intrinsic-size:auto 48px}",
		"@keyframes qzFoldIn{from{opacity:0}to{opacity:1}}",
		".qz-fold.is-open{",
		".qz-imm-top{height:52px;padding:0 .35rem;background:var(--background);backdrop-filter:none;-webkit-backdrop-filter:none}",
		".qz-imm-bar{padding:.5rem .6rem calc(.5rem + env(safe-area-inset-bottom,0px));background:var(--background);backdrop-filter:none;-webkit-backdrop-filter:none}",
	} {
		if !strings.Contains(blogQuizV2CSS, want) {
			t.Errorf("blogQuizV2CSS is missing perf rule %q", want)
		}
	}
	foldBody, ok := cssRuleBody(blogQuizV2CSS, ".qz-fold")
	if !ok {
		t.Fatal("blogQuizV2CSS has no .qz-fold rule")
	}
	if strings.Contains(foldBody, "grid-template-rows") {
		t.Errorf(".qz-fold still animates layout with grid-template-rows: %s", foldBody)
	}
}

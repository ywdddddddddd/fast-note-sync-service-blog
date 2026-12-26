package routers

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func extractGuestCSSForTest(t *testing.T, js string) string {
	t.Helper()
	start := strings.Index(js, "var GUEST_CSS = [")
	if start < 0 {
		t.Fatal("cannot find GUEST_CSS in blogQuizV2GuestScript")
	}
	rest := js[start+len("var GUEST_CSS = ["):]
	end := strings.Index(rest, "].join('\\n');")
	if end < 0 {
		t.Fatal("cannot find end of GUEST_CSS in blogQuizV2GuestScript")
	}
	body := rest[:end]
	re := regexp.MustCompile(`'([^']*)'`)
	matches := re.FindAllStringSubmatch(body, -1)
	var b strings.Builder
	for _, m := range matches {
		b.WriteString(m[1])
		b.WriteByte('\n')
	}
	return b.String()
}

func TestQuizV2GuestScriptStaticGate(t *testing.T) {
	src := blogQuizV2GuestScript
	if strings.TrimSpace(src) == "" {
		t.Fatal("blogQuizV2GuestScript is empty")
	}

	// 严禁的字面量/模式。
	lower := strings.ToLower(src)
	for _, banned := range []struct {
		token string
		why   string
	}{
		{"`", "backtick truncates Go raw strings"},
		{"</script", "closes inline script tag prematurely"},
		{"style.fontsize", "must not pin fontSize inline"},
		{"font-size:", "must not hardcode font-size in guest script/CSS"},
		{"rgba(", "hard-coded alpha fill; use color-mix"},
		{"--line", "no such CSS variable exists in blog_theme.go"},
		{"#a4703c", "banned fourth accent colour"},
	} {
		if strings.Contains(lower, banned.token) {
			t.Errorf("blogQuizV2GuestScript contains %q: %s", banned.token, banned.why)
		}
	}

	// 严禁 emoji 与符号区码元（图标必须使用内联 SVG）。
	for idx, r := range src {
		if (r >= 0x2190 && r <= 0x2BFF) ||
			(r >= 0x1F000 && r <= 0x1FFFF) ||
			(r >= 0xFE00 && r <= 0xFE0F) ||
			r == 0x200D {
			t.Errorf("blogQuizV2GuestScript contains forbidden symbol/emoji rune U+%04X at byte %d", r, idx)
			break
		}
	}

	// 严禁 monkey-patch window.fetch / fetch。
	if matched, _ := regexp.MatchString(`\b(?:window\.)?fetch\s*=\s*[^=]`, src); matched {
		t.Error("blogQuizV2GuestScript must not monkey-patch window.fetch")
	}

	// 校验核心显式钩子、数据库名与自定义题库常量存在。
	for _, want := range []string{
		"window.__qzGuestFetch",
		"window.__qzGuestBlocked",
		"fns_quiz_guest_v1",
		"var DB_VERSION = 2;",
		"custom_banks",
		"custom_questions",
		"by_bank",
		"CUSTOM_BANK_MAX_QUESTIONS = 1000",
		"FEATURE_LABELS",
		"previewCustomBank",
		"isGuestMode",
		"/api/blog/quiz/guest",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("blogQuizV2GuestScript missing required contract token %q", want)
		}
	}

	// 校验注入 CSS 中每一条 html.dark 规则都有 html:not(.light) 孪生规则。
	css := extractGuestCSSForTest(t, src)
	darks := cssSelectorsWithPrefix(css, "html.dark ")
	twins := cssSelectorsWithPrefix(css, "html:not(.light) ")
	if len(darks) == 0 {
		t.Fatal("expected GUEST_CSS to include html.dark rules")
	}
	for sel := range darks {
		if !twins[sel] {
			t.Errorf("GUEST_CSS: `html.dark %s` has no `html:not(.light) %s` twin", sel, sel)
		}
	}
	if !strings.Contains(css, "body.qz-immersive .qzg-topbar{display:none}") {
		t.Error("GUEST_CSS must hide .qzg-topbar when body.qz-immersive is active")
	}

	// 语法检查（Node --check）。
	nodeCheckModule(t, "blogQuizV2GuestScript", src)
}

func TestQuizV2GuestAdapterBehavior(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH; skipping guest adapter VM tests")
	}

	dir := t.TempDir()
	guestPath := filepath.Join(dir, "guest.js")
	if err := os.WriteFile(guestPath, []byte(blogQuizV2GuestScript), 0o600); err != nil {
		t.Fatalf("write guest.js: %v", err)
	}

	harness := `
'use strict';
const assert = require('assert');
const fs = require('fs');
const vm = require('vm');

const guestSrc = fs.readFileSync(process.argv[2], 'utf8');

function clone(v) {
  return v === undefined ? undefined : JSON.parse(JSON.stringify(v));
}

function createFakeEl(tag, ns) {
  const el = {
    tagName: String(tag || '').toUpperCase(),
    namespaceURI: ns || '',
    id: '',
    className: '',
    textContent: '',
    href: '',
    type: '',
    checked: false,
    disabled: false,
    style: {},
    attrs: {},
    children: [],
    parentNode: null,
    onclick: null,
    onchange: null,
    setAttribute(k, v) {
      this.attrs[k] = String(v);
      if (k === 'id') this.id = String(v);
      if (k === 'class') this.className = String(v);
    },
    getAttribute(k) { return this.attrs[k] || ''; },
    appendChild(child) {
      if (!child) return child;
      child.parentNode = this;
      this.children.push(child);
      if (child.id) docById[child.id] = child;
      return child;
    },
    insertBefore(child, ref) {
      if (!child) return child;
      child.parentNode = this;
      const idx = this.children.indexOf(ref);
      if (idx >= 0) this.children.splice(idx, 0, child);
      else this.children.unshift(child);
      if (child.id) docById[child.id] = child;
      return child;
    },
    removeChild(child) {
      const idx = this.children.indexOf(child);
      if (idx >= 0) this.children.splice(idx, 1);
      if (child && child.id && docById[child.id] === child) delete docById[child.id];
      if (child) child.parentNode = null;
      return child;
    },
    get firstChild() { return this.children[0] || null; },
    click() { if (this.onclick) this.onclick({ target: this }); }
  };
  return el;
}

let docById = {};
function resetDom() {
  docById = {};
  const head = createFakeEl('head');
  const body = createFakeEl('body');
  const doc = {
    readyState: 'complete',
    head,
    body,
    getElementById(id) {
      if (docById[id]) return docById[id];
      function walk(node) {
        if (!node) return null;
        if (node.id === id) { docById[id] = node; return node; }
        for (const ch of node.children || []) {
          const hit = walk(ch);
          if (hit) return hit;
        }
        return null;
      }
      return walk(body) || walk(head);
    },
    createElement(tag) { return createFakeEl(tag); },
    createElementNS(ns, tag) { return createFakeEl(tag, ns); },
    createTextNode(t) { return { nodeType: 3, textContent: String(t) }; },
    addEventListener() {}
  };
  return doc;
}

function collectText(node) {
  if (!node) return '';
  return String(node.textContent || '') + (node.children || []).map(collectText).join(' ');
}

function createFakeIDB(modeOpts) {
  const opts = modeOpts || {};
  const stores = new Map();
  let dbVersion = opts.initialVersion || 0;
  let activeTxCount = 0;
  const getAllCounts = {};
  let getAllTotal = 0;
  let failWrites = false;
  const txLog = [];

  if (opts.seedStores) {
    for (const [name, def] of Object.entries(opts.seedStores)) {
      const rows = new Map();
      for (const r of (def.rows || [])) {
        rows.set(r[def.keyPath], clone(r));
      }
      stores.set(name, { keyPath: def.keyPath, rows, indexes: new Map() });
    }
  }

  function makeReq() {
    return { result: undefined, error: null, onsuccess: null, onerror: null };
  }

  function open(name, version) {
    if (opts.throwOnOpen) {
      throw new Error('SecurityError: IndexedDB denied');
    }
    const req = { result: null, error: null, transaction: null, onupgradeneeded: null, onsuccess: null, onerror: null, onblocked: null };
    setImmediate(() => {
      if (opts.errorOnOpen) {
        req.error = new Error('QuotaExceededError');
        if (req.onerror) req.onerror({ target: req });
        return;
      }
      const oldVersion = dbVersion;
      const targetVersion = version || (oldVersion || 1);
      const db = {
        name,
        version: targetVersion,
        objectStoreNames: {
          contains(n) { return stores.has(n); }
        },
        createObjectStore(n, cfg) {
          if (!stores.has(n)) {
            stores.set(n, { keyPath: cfg.keyPath, rows: new Map(), indexes: new Map() });
          }
          const st = stores.get(n);
          return {
            indexNames: { contains(idxName) { return st.indexes.has(idxName); } },
            createIndex(idxName, keyPath, idxCfg) {
              st.indexes.set(idxName, { keyPath, options: idxCfg || {} });
              return {};
            }
          };
        },
        transaction(names, mode) {
          activeTxCount++;
          const nameList = Array.isArray(names) ? names.slice() : [names];
          txLog.push({ names: nameList, mode });
          let pending = 0;
          let completed = false;
          const tx = {
            mode,
            error: null,
            oncomplete: null,
            onerror: null,
            onabort: null,
            abort() {
              if (completed) return;
              completed = true;
              activeTxCount--;
              if (tx.onabort) tx.onabort({ target: tx });
            },
            objectStore(storeName) {
              const s = stores.get(storeName);
              if (!s) throw new Error('missing store ' + storeName);
              function schedule(fn) {
                pending++;
                const r = makeReq();
                setImmediate(() => {
                  try {
                    r.result = fn();
                    if (r.onsuccess) r.onsuccess({ target: r });
                  } catch (e) {
                    r.error = e;
                    tx.error = e;
                    if (r.onerror) r.onerror({ target: r });
                    pending--;
                    if (!completed) {
                      completed = true;
                      activeTxCount--;
                      if (tx.onabort) tx.onabort({ target: tx });
                    }
                    return;
                  }
                  pending--;
                  if (pending === 0 && !completed) {
                    completed = true;
                    activeTxCount--;
                    if (tx.oncomplete) tx.oncomplete({ target: tx });
                  }
                });
                return r;
              }
              return {
                indexNames: { contains(idxName) { return s.indexes.has(idxName); } },
                createIndex(idxName, keyPath, idxCfg) {
                  s.indexes.set(idxName, { keyPath, options: idxCfg || {} });
                  return {};
                },
                get(key) {
                  return schedule(() => (s.rows.has(key) ? clone(s.rows.get(key)) : undefined));
                },
                getAll() {
                  return schedule(() => {
                    getAllCounts[storeName] = (getAllCounts[storeName] || 0) + 1;
                    getAllTotal++;
                    return Array.from(s.rows.values()).map(clone);
                  });
                },
                put(val) {
                  return schedule(() => {
                    if (failWrites) {
                      throw new Error('QuotaExceededError: simulated write failure');
                    }
                    const k = val[s.keyPath];
                    s.rows.set(k, clone(val));
                    return k;
                  });
                },
                delete(key) {
                  return schedule(() => { s.rows.delete(key); });
                },
                clear() {
                  return schedule(() => { s.rows.clear(); });
                }
              };
            }
          };
          setImmediate(() => {
            if (pending === 0 && !completed) {
              completed = true;
              activeTxCount--;
              if (tx.oncomplete) tx.oncomplete({ target: tx });
            }
          });
          return tx;
        }
      };
      req.result = db;
      if (targetVersion > oldVersion) {
        req.transaction = {
          objectStore(storeName) {
            const st = stores.get(storeName);
            if (!st) throw new Error('missing store ' + storeName);
            return {
              indexNames: { contains(idxName) { return st.indexes.has(idxName); } },
              createIndex(idxName, keyPath, idxCfg) {
                st.indexes.set(idxName, { keyPath, options: idxCfg || {} });
                return {};
              }
            };
          }
        };
        if (req.onupgradeneeded) req.onupgradeneeded({ target: req, oldVersion, newVersion: targetVersion });
        req.transaction = null;
        dbVersion = targetVersion;
      }
      if (req.onsuccess) req.onsuccess({ target: req });
    });
    return req;
  }

  return {
    indexedDB: { open },
    getVersion() { return dbVersion; },
    hasStore(name) { return stores.has(name); },
    getStoreIndexes(name) {
      const s = stores.get(name);
      return s ? Object.fromEntries(s.indexes.entries()) : {};
    },
    getActiveTxCount() { return activeTxCount; },
    getStoreRows(name) {
      const s = stores.get(name);
      return s ? Array.from(s.rows.values()).map(clone) : [];
    },
    getAllCounts() { return Object.assign({}, getAllCounts); },
    getAllTotal() { return getAllTotal; },
    resetGetAllCounts() {
      for (const k of Object.keys(getAllCounts)) delete getAllCounts[k];
      getAllTotal = 0;
    },
    setFailWrites(v) { failWrites = !!v; },
    getTxLog() { return txLog.map((x) => ({ names: x.names.slice(), mode: x.mode })); },
    resetTxLog() { txLog.length = 0; }
  };
}

function makeJsonRes(obj, status) {
  const st = status || 200;
  return Promise.resolve({
    ok: st >= 200 && st < 300,
    status: st,
    headers: { get(k) { return String(k).toLowerCase() === 'content-type' ? 'application/json; charset=utf-8' : ''; } },
    json() { return Promise.resolve(clone(obj)); },
    text() { return Promise.resolve(JSON.stringify(obj)); }
  });
}

async function runNormalSuite() {
  const doc = resetDom();
  const idb = createFakeIDB();
  const fetchCalls = [];
  let txCountDuringEval = -1;
  let queuePage = 0;

  const bankQuestions = {
    q1: { qid: 'q1', bankKey: 'kaoyan', subjectId: 's1', subjectName: '口腔组织', chapterId: 'c1', chapterName: '牙体', stem: 'Q1 stem', answer: 'A', options: [{ key: 'A', text: 'optA' }] },
    q2: { qid: 'q2', bankKey: 'kaoyan', subjectId: 's1', subjectName: '口腔组织', chapterId: 'c1', chapterName: '牙体', stem: 'Q2 stem', answer: 'B', options: [{ key: 'B', text: 'optB' }] },
    q3: { qid: 'q3', bankKey: 'kaoyan', subjectId: 's1', subjectName: '口腔组织', chapterId: 'c1', chapterName: '牙体', stem: 'Q3 stem', answer: 'C', options: [{ key: 'C', text: 'optC' }] },
    q4: { qid: 'q4', bankKey: 'kaoyan', subjectId: 's1', subjectName: '口腔组织', chapterId: 'c2', chapterName: '牙周', stem: 'Q4 stem', answer: 'D', options: [{ key: 'D', text: 'optD' }] }
  };

  function mockFetch(url, opt) {
    const method = (opt && opt.method) || 'GET';
    const body = opt && opt.body ? JSON.parse(opt.body) : null;
    fetchCalls.push({ method, url, body });

    if (url.startsWith('/api/blog/quiz/guest/tree')) {
      return makeJsonRes({
        bank: 'kaoyan',
        name: '考研考点分类题',
        total: 2550,
        nodes: [{
          nodeId: 's1', title: '口腔组织', questionCount: 100,
          children: [{ nodeId: 'c1', title: '牙体', questionCount: 50 }]
        }]
      });
    }
    if (url.startsWith('/api/blog/quiz/guest/facets')) {
      return makeJsonRes({ subjects: [{ id: 's1', title: '口腔组织', count: 100 }], chapters: [], types: [], years: ['2024'] });
    }
    if (url.startsWith('/api/blog/quiz/guest/queue')) {
      queuePage++;
      if (queuePage === 1) {
        return makeJsonRes({ bank: 'kaoyan', questions: [bankQuestions.q1, bankQuestions.q2], nextCursor: 'cur_2', hasMore: true });
      }
      return makeJsonRes({ bank: 'kaoyan', questions: [bankQuestions.q3, bankQuestions.q4], nextCursor: 'cur_end', hasMore: false });
    }
    if (url === '/api/blog/quiz/guest/cards-fetch') {
      const qs = (body.qids || []).map((id) => bankQuestions[id]).filter(Boolean);
      return makeJsonRes({ questions: qs });
    }
    if (url === '/api/blog/quiz/guest/eval') {
      txCountDuringEval = idb.getActiveTxCount();
      const q = bankQuestions[body.qid] || {};
      const prev = body.state || {};
      const correct = body.action === 'master' ? true : (body.choice === q.answer);
      const isNew = !body.card;
      const nextCard = {
        qid: body.qid,
        state: correct ? 2 : 1,
        stability: correct ? 4.2 : 0.8,
        difficulty: 5,
        reps: ((body.card && body.card.reps) || 0) + 1,
        lapses: ((body.card && body.card.lapses) || 0) + (correct ? 0 : 1),
        dueAt: Math.floor(Date.now() / 1000) + (correct ? 86400 : 60),
        lastReviewAt: Math.floor(Date.now() / 1000)
      };
      const nextState = Object.assign({}, prev, {
        qid: body.qid,
        status: correct ? 1 : 3,
        lastChoice: body.choice || '',
        lastCorrect: correct,
        attemptCount: (prev.attemptCount || 0) + 1,
        wrongCount: (prev.wrongCount || 0) + (correct ? 0 : 1),
        isWrongBook: !correct
      });
      return makeJsonRes({
        qid: body.qid,
        bank: q.bankKey || 'kaoyan',
        chapter: q.chapterId || 'c1',
        subject: q.subjectId || 's1',
        subjectName: q.subjectName || '口腔组织',
        chapterName: q.chapterName || '牙体',
        correct,
        correctAnswer: q.answer || 'A',
        dayYmd: '2026-12-22',
        isNewLearned: isNew && !body.isFlashback,
        quickSlashed: false,
        nextCard,
        nextState,
        flashbackRejected: false,
        needsRating: false,
        flashbackCapReached: false,
        nextIntervalDays: correct ? 1 : 0,
        nextIntervalLabel: correct ? '明天复习' : '稍后回闪'
      });
    }
    throw new Error('unexpected fetch: ' + method + ' ' + url);
  }

  const sandbox = {
    window: null,
    document: doc,
    indexedDB: idb.indexedDB,
    fetch: mockFetch,
    console,
    setTimeout,
    clearTimeout,
    Date,
    Math,
    JSON,
    Promise,
    Error,
    Number,
    String,
    Array,
    Object,
    RegExp,
    encodeURIComponent,
    decodeURIComponent,
    isFinite
  };
  sandbox.window = sandbox;

  vm.runInNewContext(guestSrc, sandbox, { filename: 'blogQuizV2GuestScript' });

  // 1. 绝不 monkey-patch window.fetch。
  assert.strictEqual(sandbox.window.fetch, mockFetch, 'window.fetch must not be monkey-patched');

  await sandbox.window.__qzGuest.ready();

  // 2. 顶部常驻条与首次防丢警告框验证。
  assert.ok(doc.getElementById('qzg-topbar'), 'topbar should be mounted');
  const warnOverlay = doc.getElementById('qzg-warn-overlay');
  assert.ok(warnOverlay, 'warning modal should open on first visit');
  const startBtn = doc.getElementById('qzg-ack-start');
  const cb = doc.getElementById('qzg-ack-cb');
  assert.strictEqual(startBtn.disabled, true, 'start button must stay disabled before ack');
  cb.checked = true;
  cb.onchange();
  assert.strictEqual(startBtn.disabled, false, 'start button unlocks after checkbox');
  startBtn.click();
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.strictEqual(doc.getElementById('qzg-warn-overlay'), null, 'warning modal closes after ack');

  // 3. 后台自动请求静默返回（不弹窗、不出 toast）。
  const silentAnnotations = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/annotations?qids=q1');
  assert.deepStrictEqual(clone(silentAnnotations), { items: [], annotations: [] });
  const silentExplain = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/questions/ai-explain?qid=q1');
  assert.deepStrictEqual(clone(silentExplain), { cached: false, content: '' });
  const silentBp = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/plans/guest_default_kaoyan/backpressure');
  assert.deepStrictEqual(clone(silentBp), { active: false });
  const silentWeekly = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/plans/guest_default_kaoyan/weekly-smart');
  assert.deepStrictEqual(clone(silentWeekly), { enabled: false, unlocked: false });
  assert.strictEqual(doc.getElementById('qzg-block-overlay'), null, 'silent GETs must NOT open blocked modal');
  assert.strictEqual(doc.getElementById('qzg-toast'), null, 'silent GETs must NOT open toast');

  // 高级路径拦截：全中文标签 + 刷新页面仅弹 1 次居中弹窗，第 2 次改 toast。
  const requiredKeys = [
    'annotations', 'ai-explain', 'ai-diagnosis', 'ai-advice', 'custom-bank',
    'fojiao', 'feedback', 'leaderboard', 'export', 'exam', 'ramp-restart',
    'weekly-smart', 'backpressure', 'defer', 'quota', 'next-batch',
    'preview-start', 'random', 'search', 'bank', 'migrate-local'
  ];
  const labels = sandbox.window.__qzGuest.FEATURE_LABELS;
  for (const rk of requiredKeys) {
    assert.ok(labels && typeof labels[rk] === 'string' && labels[rk].length > 0, 'missing FEATURE_LABELS key: ' + rk);
    assert.ok(labels[rk] !== rk, 'FEATURE_LABELS value must be Chinese for key: ' + rk);
  }

  let firstErr = null;
  try { await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/annotations', {}); }
  catch (e) { firstErr = e; }
  assert.ok(firstErr && firstErr.status === 403, 'POST /annotations must be 403');
  const firstModal = doc.getElementById('qzg-block-overlay');
  assert.ok(firstModal, 'first active blocked trigger should open centered modal');
  const firstModalText = collectText(firstModal);
  assert.ok(firstModalText.indexOf('划词批注') >= 0, 'modal must show Chinese label 划词批注, got: ' + firstModalText);
  assert.strictEqual(firstModalText.indexOf('annotations'), -1, 'modal must NOT leak raw key annotations');
  // 模拟关闭首次弹窗。
  if (firstModal.parentNode) firstModal.parentNode.removeChild(firstModal);

  const blockedPaths = [
    ['POST', '/api/blog/quiz/questions/ai-explain?stream=1', 'AI 深度讲解', 'ai-explain'],
    ['POST', '/api/blog/quiz/questions/ai-diagnosis', 'AI 错因分析', 'ai-diagnosis'],
    ['POST', '/api/blog/quiz/plans/guest_default_kaoyan/ai-advice', 'AI 学习建议', 'ai-advice'],
    ['POST', '/api/blog/quiz/custom-banks/fojiao', '佛脚题库导入', 'fojiao'],
    ['POST', '/api/blog/quiz/feedback', '题目纠错上报', 'feedback'],
    ['GET', '/api/blog/quiz/leaderboard', '排行榜', 'leaderboard'],
    ['GET', '/api/blog/quiz/export/markdown', '导出 Markdown', 'export'],
    ['POST', '/api/blog/quiz/exam/start', '模拟考场', 'exam'],
    ['POST', '/api/blog/quiz/plans/guest_default_kaoyan/ramp-restart', '积压轻量重启', 'ramp-restart'],
    ['POST', '/api/blog/quiz/plans/guest_default_kaoyan/weekly-smart', '智能七日课表', 'weekly-smart'],
    ['POST', '/api/blog/quiz/plans/guest_default_kaoyan/backpressure', '智能降量提醒', 'backpressure'],
    ['POST', '/api/blog/quiz/plans/guest_default_kaoyan/defer', '顺延溢出复习', 'defer'],
    ['POST', '/api/blog/quiz/plans/guest_default_kaoyan/next-batch', '批次切换', 'next-batch'],
    ['POST', '/api/blog/quiz/plans/preview-start', '起始点预览', 'preview-start'],
    ['GET', '/api/blog/quiz/random', '随机抽题', 'random'],
    ['POST', '/api/blog/quiz/migrate-local', '旧错题本迁移', 'migrate-local']
  ];
  for (const [m, p, wantLabel, rawKey] of blockedPaths) {
    let caught = null;
    try { await sandbox.window.__qzGuestFetch(m, p, {}); }
    catch (e) { caught = e; }
    assert.ok(caught && caught.status === 403, 'expected 403 for ' + m + ' ' + p);
    assert.strictEqual(doc.getElementById('qzg-block-overlay'), null, 'subsequent blocked trigger must NOT reopen modal: ' + p);
    const toast = doc.getElementById('qzg-toast');
    assert.ok(toast, 'subsequent blocked trigger should show toast: ' + p);
    const toastText = collectText(toast);
    assert.ok(toastText.indexOf(wantLabel) >= 0, 'toast must contain ' + wantLabel + ', got: ' + toastText);
    assert.strictEqual(toastText.indexOf(rawKey), -1, 'toast must NOT leak raw key ' + rawKey);
  }
  // 未知 key 兜底为「该高级功能」。
  sandbox.window.__qzGuestBlocked('mystery-feature-xyz');
  const unknownToastText = collectText(doc.getElementById('qzg-toast'));
  assert.ok(unknownToastText.indexOf('该高级功能') >= 0, 'unknown key should fall back to 该高级功能');
  assert.strictEqual(unknownToastText.indexOf('mystery-feature-xyz'), -1, 'unknown raw key must NOT appear in toast');
  assert.strictEqual(fetchCalls.length, 0, 'blocked routes must not hit backend');

  // 4. bootstrap 返回两白名单库与默认计划。
  const boot = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/bootstrap');
  assert.strictEqual(boot.available, true);
  assert.strictEqual(boot.authenticated, true);
  assert.strictEqual(boot.isGuest, true);
  assert.strictEqual(boot.gateEnabled, false);
  assert.deepStrictEqual(Array.from(boot.banks.map((b) => b.bankKey)), ['kaoyan', 'practitioner']);
  assert.strictEqual(boot.banks[0].questionCount, 2550);
  assert.strictEqual(boot.banks[1].questionCount, 26041);
  assert.ok(boot.plans.length >= 1, 'should seed default plan');

  // 5. 计划接口：拒绝非白名单库，归一化题量。
  let badBankErr = null;
  try {
    await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/plans', { name: '非法库', scope: { banks: ['school'] }, dailyNew: 20 });
  } catch (e) { badBankErr = e; }
  assert.ok(badBankErr && badBankErr.status === 403, 'non-whitelist bank must be blocked');

  const newPlan = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/plans', {
    name: '医师体验', scope: { banks: ['kaoyan'] }, dailyNew: 25, dailyReview: 100
  });
  assert.strictEqual(newPlan.dailyNew, 20, 'dailyNew should snap to allowed preset');
  assert.strictEqual(newPlan.dailyReview, 100);

  // 6. 标记 q2 为重复题，拉取 queue?kind=new 应跳过 q2。
  const dupState = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/meta', { qid: 'q2', isDup: true });
  assert.strictEqual(dupState.isDup, 1);

  const qResp = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/plans/' + newPlan.planId + '/queue?kind=new');
  assert.ok(qResp.questions.some((q) => q.qid === 'q1'), 'q1 should be returned');
  assert.ok(!qResp.questions.some((q) => q.qid === 'q2'), 'dup q2 must be skipped');
  assert.strictEqual(idb.getStoreRows('cursors').length, 1, 'cursor row should be persisted');

  // 7. 作答 q1：验证事务绝不跨 fetch、写 bank/chapter 缓存与 newQids 去重。
  const ans1 = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/answer', {
    qid: 'q1', choice: 'A', mode: 'plan', planId: newPlan.planId, elapsedMs: 3200
  });
  assert.strictEqual(txCountDuringEval, 0, 'NO IDB transaction may stay open during fetch(/guest/eval)');
  assert.strictEqual(ans1.correct, true);
  assert.strictEqual(ans1.userState.bank, 'kaoyan');
  assert.strictEqual(ans1.userState.chapter, 'c1');
  assert.strictEqual(ans1.srs.bank, 'kaoyan');
  assert.strictEqual(ans1.srs.chapter, 'c1');
  assert.strictEqual(ans1.srs.nextLabel, '明天复习');

  // 同日回闪 q1：newDone/reviewDone/correctDone 不虚增。
  await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/answer', {
    qid: 'q1', choice: 'A', mode: 'plan', planId: newPlan.planId, isFlashback: true, elapsedMs: 2500
  });
  const logsAfterFb = idb.getStoreRows('daily_logs');
  const todayLog = logsAfterFb.find((l) => l.dayYmd === '2026-12-22');
  assert.ok(todayLog, 'daily log for 2026-12-22 must exist');
  assert.strictEqual(todayLog.newDone, 1, 'same-day flashback must not inflate newDone');
  assert.strictEqual(todayLog.reviewDone, 0, 'same-day flashback must not inflate reviewDone');
  assert.strictEqual(todayLog.correctDone, 1, 'same-day flashback must not inflate correctDone');
  assert.deepStrictEqual(Array.from(todayLog.newQids), ['q1']);

  // 8. 作答 q3（答错），再 retract 零网络请求回滚。
  const ansWrong = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/answer', {
    qid: 'q3', choice: 'A', mode: 'plan', planId: newPlan.planId, elapsedMs: 2100
  });
  assert.strictEqual(ansWrong.correct, false);
  const fetchBeforeRetract = fetchCalls.length;
  const ret = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/answer/retract', {
    qid: 'q3', reason: 'misclick', planId: newPlan.planId
  });
  assert.strictEqual(fetchCalls.length, fetchBeforeRetract, 'retract must make ZERO network requests');
  assert.strictEqual(ret.ok, true);
  assert.strictEqual(ret.reverted, true);
  const cardsAfterRetract = idb.getStoreRows('cards');
  assert.ok(!cardsAfterRetract.some((c) => c.qid === 'q3'), 'retracted first-answer card must be removed');
  const logAfterRetract = idb.getStoreRows('daily_logs').find((l) => l.dayYmd === '2026-12-22');
  assert.strictEqual(logAfterRetract.newDone, 1, 'retract must roll back daily log');
  assert.strictEqual(logAfterRetract.wrongDone, 0, 'retract must roll back wrongDone');

  // 9. 关键字全库搜索拦截；收藏/已标重复本地筛选。
  let searchErr = null;
  try {
    await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/questions?mode=search&q=' + encodeURIComponent('龋病'));
  } catch (e) { searchErr = e; }
  assert.ok(searchErr && searchErr.status === 403, 'keyword search must be blocked');
  assert.ok(searchErr.message.indexOf('游客不可用全库搜索') >= 0, 'search block message mismatch');

  const favState = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/meta', { qid: 'q1', isFavorite: true });
  assert.strictEqual(favState.isFavorite, true);
  assert.strictEqual(favState.bank, 'kaoyan');
  const favList = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/questions?mode=favorite');
  assert.strictEqual(favList.total, 1);
  assert.strictEqual(favList.questions[0].qid, 'q1');

  const dupList = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/questions?mode=wrong&status=markeddup');
  assert.strictEqual(dupList.total, 1);
  assert.strictEqual(dupList.questions[0].qid, 'q2');

  // 10. extra-group 恒返回 hasMore:false 与 isExtraGroup:true。
  const extra = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/plans/' + newPlan.planId + '/extra-group?size=5');
  assert.strictEqual(extra.hasMore, false);
  assert.strictEqual(extra.isExtraGroup, true);

  // 11. tree 合并本地 doneCount；facets 透传 years。
  const tree = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/tree?bank=kaoyan');
  assert.strictEqual(tree.bank.doneCount, 1);
  assert.strictEqual(tree.nodes[0].doneCount, 1);
  assert.strictEqual(tree.nodes[0].children[0].doneCount, 1);
  const facets = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/questions/facets?bank=kaoyan');
  assert.deepStrictEqual(Array.from(facets.years), ['2024']);

  // 12. analytics 与 forecast 形状完整。
  const analytics = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/plans/' + newPlan.planId + '/analytics?days=14');
  assert.strictEqual(analytics.summary.totalDone, 1);
  assert.strictEqual(analytics.windowDays, 14);
  assert.strictEqual(analytics.trend14d.length, 14);
  assert.strictEqual(analytics.mastery.unlearned + analytics.mastery.learning + analytics.mastery.reviewing + analytics.mastery.mastered, analytics.mastery.total);

  const forecast = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/plans/' + newPlan.planId + '/forecast?days=7');
  assert.strictEqual(forecast.items.length, 7);

  // 13. srs/adjust master/unmaster：已答题取消掌握保留卡片；纯直接掌握题取消掌握退回待自评。
  const adjMaster = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/srs/adjust', { qid: 'q1', action: 'master' });
  assert.strictEqual(adjMaster.graduatedReason, 'mastered');
  const adjUn = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/srs/adjust', { qid: 'q1', action: 'unmaster' });
  assert.strictEqual(adjUn.graduatedReason, '');
  assert.strictEqual(adjUn.unmasteredToPending, false);

  const adjMasterNew = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/srs/adjust', { qid: 'q4', action: 'master' });
  assert.strictEqual(adjMasterNew.graduatedReason, 'mastered');
  const adjUnNew = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/srs/adjust', { qid: 'q4', action: 'unmaster' });
  assert.strictEqual(adjUnNew.unmasteredToPending, true);

  // 14. 导出 JSON schema 兼容 P2 并验证 clearAll + importData 往返。
  const exported = await sandbox.window.__qzGuest.exportData();
  assert.strictEqual(exported.version, 1);
  assert.ok(typeof exported.exportedAt === 'string' && exported.exportedAt.length > 0);
  assert.ok(Array.isArray(exported.cards));
  assert.ok(Array.isArray(exported.states));
  assert.ok(Array.isArray(exported.plans));
  assert.ok(exported.prefs && typeof exported.prefs === 'object');
  assert.ok(Array.isArray(exported.dailyLogs));

  await sandbox.window.__qzGuest.clearAll();
  const emptyAnalytics = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/plans/' + DEFAULT_ID + '/analytics?days=14');
  assert.strictEqual(emptyAnalytics.summary.totalDone, 0);

  const imported = await sandbox.window.__qzGuest.importData(exported);
  assert.strictEqual(imported.ok, true);
  assert.strictEqual(imported.states, exported.states.length);
  const restoredBoot = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/bootstrap');
  assert.strictEqual(restoredBoot.favoriteCount, 1);
}

const DEFAULT_ID = 'guest_default_kaoyan';

async function runCustomBankSuite() {
  const doc = resetDom();
  // 预置 v1 数据库，验证升级至 v2 时不丢失原有数据且新建 custom_banks / custom_questions + by_bank 索引。
  const idb = createFakeIDB({
    initialVersion: 1,
    seedStores: {
      cards: { keyPath: 'qid', rows: [{ qid: 'old_q1', bank: 'kaoyan', state: 2, reps: 2, dueAt: 1700000000 }] },
      states: { keyPath: 'qid', rows: [{ qid: 'old_q1', bank: 'kaoyan', attemptCount: 2, lastCorrect: true, isFavorite: true }] },
      daily_logs: { keyPath: 'dayYmd', rows: [{ dayYmd: '2026-12-20', newDone: 1, reviewDone: 0, correctDone: 1, wrongDone: 0, newQids: ['old_q1'], reviewQids: [] }] },
      cursors: { keyPath: 'key', rows: [{ key: 'bank:kaoyan:ch:', cursor: 'old_cur', exhausted: false }] },
      meta: { keyPath: 'key', rows: [{ key: 'ackWarning', value: true }] }
    }
  });
  const fetchCalls = [];
  function zeroNetworkFetch(url, opt) {
    fetchCalls.push({ url, opt });
    return Promise.reject(new Error('CUSTOM BANK MUST NOT HIT NETWORK: ' + url));
  }
  const sandbox = {
    window: null,
    document: doc,
    indexedDB: idb.indexedDB,
    fetch: zeroNetworkFetch,
    console,
    setTimeout,
    clearTimeout,
    Date,
    Math,
    JSON,
    Promise,
    Error,
    Number,
    String,
    Array,
    Object,
    RegExp,
    encodeURIComponent,
    decodeURIComponent,
    isFinite
  };
  sandbox.window = sandbox;
  vm.runInNewContext(guestSrc, sandbox, { filename: 'blogQuizV2GuestScript' });
  await sandbox.window.__qzGuest.ready();

  // 1. 验证 IndexedDB v1 -> v2 迁移无损。
  assert.strictEqual(idb.getVersion(), 2, 'DB must upgrade to version 2');
  assert.strictEqual(idb.hasStore('custom_banks'), true, 'custom_banks store must exist');
  assert.strictEqual(idb.hasStore('custom_questions'), true, 'custom_questions store must exist');
  assert.ok(idb.getStoreIndexes('custom_questions').by_bank, 'custom_questions must have by_bank index');
  assert.strictEqual(idb.getStoreIndexes('custom_questions').by_bank.keyPath, 'bankKey');
  assert.strictEqual(idb.getStoreRows('cards').length, 1, 'v1 cards row preserved');
  assert.strictEqual(idb.getStoreRows('states').length, 1, 'v1 states row preserved');
  assert.strictEqual(idb.getStoreRows('daily_logs').length, 1, 'v1 daily_logs row preserved');
  assert.strictEqual(idb.getStoreRows('cursors').length, 1, 'v1 cursors row preserved');

  // 2. 验证暴露钩子与佛脚禁用。
  assert.strictEqual(sandbox.window.__qzGuest.isGuestMode(), true);
  assert.strictEqual(typeof sandbox.window.__qzGuest.previewCustomBank, 'function');

  let fjErr1 = null;
  try { await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/custom-banks/fojiao', { code: 'xVoFBRYx' }); }
  catch (e) { fjErr1 = e; }
  assert.ok(fjErr1 && fjErr1.status === 403, 'fojiao route must be blocked');

  let fjErr2 = null;
  try { await sandbox.window.__qzGuest.previewCustomBank({ source: 'fojiao', fojiaoCode: 'xVoFBRYx' }); }
  catch (e) { fjErr2 = e; }
  assert.ok(fjErr2 && fjErr2.status === 403, 'fojiao preview must be blocked');

  // 3. 验证 .xlsx/.xls/.docx/.doc 均被拒绝并返回中文提示。
  for (const ext of ['.xlsx', '.xls', '.docx', '.doc']) {
    let rejErr = null;
    try {
      await sandbox.window.__qzGuest.previewCustomBank({
        filename: 'sample' + ext,
        file: { name: 'sample' + ext, text() { return Promise.resolve('binary'); } }
      });
    } catch (e) { rejErr = e; }
    assert.ok(rejErr && rejErr.status === 400, ext + ' must be rejected');
    assert.ok(rejErr.message.indexOf('.json / .csv / .txt') >= 0, 'unexpected msg for ' + ext + ': ' + rejErr.message);
  }

  // 4. 校验 1,000 题累计硬上限（先导 600，再导 500 必拒）。
  const qs600 = [];
  for (let i = 0; i < 600; i++) {
    qs600.push({ stem: '题目' + (i + 1), A: '甲', B: '乙', answer: 'A', subject: '口腔内科', chapter: '第一章' });
  }
  const pv600 = await sandbox.window.__qzGuest.previewCustomBank({
    filename: 'batch600.json',
    name: '批量600',
    rawText: JSON.stringify({ questions: qs600 })
  });
  assert.strictEqual(pv600.validCount, 600);
  const cm600 = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/custom-banks/commit', {
    previewToken: pv600.previewToken,
    name: '批量600'
  });
  assert.strictEqual(cm600.importedCount, 600);
  assert.strictEqual(cm600.quota.used, 600);
  assert.strictEqual(cm600.quota.remaining, 400);

  const qs500 = [];
  for (let i = 0; i < 500; i++) {
    qs500.push({ stem: '追加' + (i + 1), A: 'X', B: 'Y', answer: 'B' });
  }
  let overErr = null;
  try {
    await sandbox.window.__qzGuest.previewCustomBank({
      filename: 'batch500.json',
      rawText: JSON.stringify({ questions: qs500 })
    });
  } catch (e) { overErr = e; }
  assert.ok(overErr && overErr.status === 400, '600+500 must be rejected');
  assert.ok(overErr.message.indexOf('累计上限 1,000 题') >= 0 && overErr.message.indexOf('已存 600 题') >= 0 && overErr.message.indexOf('最多还可导入 400 题') >= 0,
    'quota error message mismatch: ' + overErr.message);

  // 删除 600 题库并验证释放额度。
  const del600 = await sandbox.window.__qzGuestFetch('DELETE', '/api/blog/quiz/custom-banks/' + encodeURIComponent(cm600.bank.bankKey));
  assert.strictEqual(del600.freedCount, 600);
  assert.strictEqual(del600.quota.used, 0);

  // 5. 导入 JSON（含单选/多选/判断/主观）、CSV、TXT（纯前端解析，零网络请求）。
  const jsonPv = await sandbox.window.__qzGuest.previewCustomBank({
    filename: 'mixed.json',
    name: '混合自建库',
    rawText: JSON.stringify({
      questions: [
        { stem: '1. 单选测试题', options: [{ key: 'A', text: '选项A' }, { key: 'B', text: '选项B' }], answer: 'A', explanation: '解析1', subject: '口腔颌面外科学', chapter: '麻醉' },
        { stem: '2. 多选测试题', options: { A: '一', B: '二', C: '三' }, answer: 'AC', explanation: '解析2', subject: '口腔颌面外科学', chapter: '麻醉' },
        { stem: '3. 判断测试题', type: '判断题', answer: '错', explanation: '解析3', subject: '口腔颌面外科学', chapter: '拔牙' },
        { stem: '4. 主观简答题', type: '简答题', answer: '参考要点', explanation: '解析4', subject: '口腔颌面外科学', chapter: '拔牙' }
      ]
    })
  });
  assert.strictEqual(jsonPv.detectedFormat, 'JSON');
  assert.strictEqual(jsonPv.validCount, 4);
  const jsonCm = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/custom-banks/import', {
    previewToken: jsonPv.previewToken,
    name: '混合自建库'
  });
  const localKey = jsonCm.bank.bankKey;
  assert.ok(localKey.indexOf('c_local_') === 0, 'custom bank key must start with c_local_');

  const csvText = '题干,A,B,C,D,答案,解析,学科,章节\n龋病好发部位,合面窝沟,切缘,龈缘,舌面,A,合面窝沟易滞留食物,牙体牙髓,龋病\n';
  const csvPv = await sandbox.window.__qzGuest.previewCustomBank({
    filename: 'demo.csv',
    file: { name: 'demo.csv', text() { return Promise.resolve(csvText); } }
  });
  assert.strictEqual(csvPv.detectedFormat, 'CSV');
  assert.strictEqual(csvPv.validCount, 1);
  const csvCm = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/custom-banks/commit', {
    previewToken: csvPv.previewToken,
    name: 'CSV 题库'
  });
  assert.strictEqual(csvCm.importedCount, 1);

  const txtRaw = [
    '第一章 牙周病',
    '1. 牙龈炎的主要病因是？',
    'A. 牙菌斑  B. 刷牙太轻  C. 维生素C  D. 饮水',
    '答案：A',
    '解析：菌斑生物膜是始动因子。',
    '',
    '2. 牙周袋探诊检查正确的是？',
    'A. 用尖探针',
    'B. 垂直用力',
    'C. 使用钝头探针',
    '答案：C',
    '解析：轻力钝头。'
  ].join('\n');
  const txtPv = await sandbox.window.__qzGuest.previewCustomBank({ rawText: txtRaw, name: 'TXT 题库' });
  assert.strictEqual(txtPv.detectedFormat, 'TXT');
  assert.strictEqual(txtPv.validCount, 2);
  const txtCm = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/custom-banks/commit', {
    previewToken: txtPv.previewToken,
    name: 'TXT 题库'
  });
  assert.strictEqual(txtCm.importedCount, 2);

  // 6. bootstrap / custom-banks / tree / facets / questions 全部本地响应。
  const listResp = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/custom-banks');
  assert.strictEqual(listResp.banks.length, 3);
  assert.strictEqual(listResp.quota.used, 7);

  const boot = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/bootstrap');
  assert.ok(boot.banks.some((b) => b.bankKey === localKey && b.isCustom === true));
  assert.strictEqual(boot.customBankQuota.used, 7);
  assert.strictEqual(boot.customBankQuota.limit, 1000);

  const tree = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/tree?bank=' + encodeURIComponent(localKey));
  assert.strictEqual(tree.total, 4);
  assert.strictEqual(tree.nodes[0].children.length, 2);

  const facets = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/questions/facets?bank=' + encodeURIComponent(localKey));
  assert.strictEqual(facets.subjects.length, 1);
  assert.strictEqual(facets.types.length, 4);

  // 7. 建计划、抽题、快斩、多选乱序、判断、主观、回闪 3 连对、撤回、错题筛选。
  await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/prefs', { quickSlashEnabled: true });
  const cPlan = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/plans', {
    name: '自建计划', scope: { banks: [localKey] }, dailyNew: 20, dailyReview: 20
  });
  const qResp = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/plans/' + cPlan.planId + '/queue?kind=new');
  assert.strictEqual(qResp.questions.length, 4);
  const qSingle = qResp.questions[0];
  const qMulti = qResp.questions[1];
  const qJudge = qResp.questions[2];
  const qSubj = qResp.questions[3];

  // 单选快斩（1.5-5s）
  const rSingle = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/answer', {
    qid: qSingle.qid, choice: 'A', planId: cPlan.planId, elapsedMs: 2200
  });
  assert.strictEqual(rSingle.correct, true);
  assert.strictEqual(rSingle.quickSlashed, true);
  assert.strictEqual(rSingle.srs.nextIntervalDays, 4);

  // 多选乱序 CA == AC
  const rMulti = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/answer', {
    qid: qMulti.qid, choice: 'CA', planId: cPlan.planId, elapsedMs: 6000
  });
  assert.strictEqual(rMulti.correct, true);

  // 判断题错 == B
  const rJudge = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/answer', {
    qid: qJudge.qid, choice: '错', planId: cPlan.planId, elapsedMs: 6000
  });
  assert.strictEqual(rJudge.correct, true);

  // 主观题未自评返回 needsRating，然后 dont_know 入错题本，然后撤回。
  const rSubjNeed = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/answer', {
    qid: qSubj.qid, choice: '', planId: cPlan.planId, elapsedMs: 6000
  });
  assert.strictEqual(rSubjNeed.needsRating, true);

  const rSubjDk = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/answer', {
    qid: qSubj.qid, action: 'dont_know', planId: cPlan.planId, elapsedMs: 6000
  });
  assert.strictEqual(rSubjDk.correct, false);
  assert.strictEqual(rSubjDk.userState.isWrongBook, true);
  assert.strictEqual(rSubjDk.userState.dontKnowCount, 1);

  const wrongQs = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/questions?mode=wrong&bank=' + encodeURIComponent(localKey));
  assert.strictEqual(wrongQs.total, 1);
  assert.strictEqual(wrongQs.questions[0].qid, qSubj.qid);

  const ret = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/answer/retract', {
    qid: qSubj.qid, reason: 'misclick', planId: cPlan.planId
  });
  assert.strictEqual(ret.reverted, true);

  // partial 与 learned 动作测试
  const rPartial = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/answer', {
    qid: qSubj.qid, action: 'partial', planId: cPlan.planId, elapsedMs: 6000
  });
  assert.strictEqual(rPartial.userState.partialCount, 1);

  // 同日回闪连对 3 次
  const fb1 = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/answer', {
    qid: qSingle.qid, choice: 'A', isFlashback: true, planId: cPlan.planId
  });
  assert.strictEqual(fb1.flashbackCapReached, false);
  const fb2 = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/answer', {
    qid: qSingle.qid, choice: 'A', isFlashback: true, planId: cPlan.planId
  });
  assert.strictEqual(fb2.flashbackCapReached, false);
  const fb3 = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/answer', {
    qid: qSingle.qid, choice: 'A', isFlashback: true, planId: cPlan.planId
  });
  assert.strictEqual(fb3.flashbackCapReached, true);

  // 8. 导出/导入备份包含 customBanks 与 customQuestions。
  const exp = await sandbox.window.__qzGuest.exportData();
  assert.strictEqual(exp.customBanks.length, 3);
  assert.strictEqual(exp.customQuestions.length, 7);
  await sandbox.window.__qzGuest.clearAll();
  const afterClear = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/custom-banks');
  assert.strictEqual(afterClear.banks.length, 0);
  const imp = await sandbox.window.__qzGuest.importData(exp);
  assert.strictEqual(imp.customBanks, 3);
  assert.strictEqual(imp.customQuestions, 7);

  // 9. 删除自定义题库时一并清理题目/卡片/状态/游标。
  await sandbox.window.__qzGuestFetch('DELETE', '/api/blog/quiz/custom-banks/' + encodeURIComponent(localKey));
  assert.ok(!idb.getStoreRows('custom_questions').some((q) => q.bankKey === localKey), 'deleted bank questions removed');
  assert.ok(!idb.getStoreRows('cards').some((c) => c.bank === localKey), 'deleted bank cards removed');
  assert.ok(!idb.getStoreRows('states').some((s) => s.bank === localKey), 'deleted bank states removed');
  assert.ok(!idb.getStoreRows('cursors').some((c) => String(c.key || '').indexOf('bank:' + localKey + ':') === 0), 'deleted bank cursors removed');

  // 整个自定义题库流程必须零网络请求！
  assert.strictEqual(fetchCalls.length, 0, 'custom bank lifecycle must make ZERO network requests');
}

async function runIdbBlockedSuite() {
  const doc = resetDom();
  const idb = createFakeIDB({ throwOnOpen: true });
  const sandbox = {
    window: null,
    document: doc,
    indexedDB: idb.indexedDB,
    fetch() { return Promise.reject(new Error('should not fetch')); },
    console,
    setTimeout,
    clearTimeout,
    Date,
    Math,
    JSON,
    Promise,
    Error,
    Number,
    String,
    Array,
    Object,
    RegExp,
    encodeURIComponent,
    decodeURIComponent,
    isFinite
  };
  sandbox.window = sandbox;
  vm.runInNewContext(guestSrc, sandbox, { filename: 'blogQuizV2GuestScript' });
  const ok = await sandbox.window.__qzGuest.ready();
  assert.strictEqual(ok, false);
  const errCard = doc.getElementById('qzg-idb-err');
  assert.ok(errCard, 'IDB error guidance card must mount when open throws');
  assert.ok(collectText(errCard).indexOf('当前浏览器限制了本地存储，请使用系统浏览器（Safari / Chrome）打开') >= 0);
}

function createFakeBroadcastChannel() {
  const channels = [];
  class FakeBroadcastChannel {
    constructor(name) {
      this.name = name;
      this.listeners = [];
      this.onmessage = null;
      this.posted = [];
      channels.push(this);
    }
    addEventListener(type, fn) {
      if (type === 'message') this.listeners.push(fn);
    }
    postMessage(data) {
      this.posted.push(clone(data));
      for (const ch of channels) {
        if (ch === this || ch.name !== this.name) continue;
        const ev = { data: clone(data) };
        if (ch.onmessage) ch.onmessage(ev);
        for (const fn of ch.listeners) fn(ev);
      }
    }
    close() {}
  }
  return { FakeBroadcastChannel, channels };
}

async function runCacheAndSyncSuite() {
  const doc = resetDom();
  const idb = createFakeIDB();
  const bc = createFakeBroadcastChannel();
  const fetchCalls = [];
  const bankQuestions = {
    q1: { qid: 'q1', bankKey: 'kaoyan', subjectId: 's1', subjectName: '口腔组织', chapterId: 'c1', chapterName: '牙体', stem: 'Q1 stem', answer: 'A', options: [{ key: 'A', text: 'optA' }] },
    q2: { qid: 'q2', bankKey: 'kaoyan', subjectId: 's1', subjectName: '口腔组织', chapterId: 'c1', chapterName: '牙体', stem: 'Q2 stem', answer: 'B', options: [{ key: 'B', text: 'optB' }] }
  };
  function mockFetch(url, opt) {
    const method = (opt && opt.method) || 'GET';
    const body = opt && opt.body ? JSON.parse(opt.body) : null;
    fetchCalls.push({ method, url, body });
    if (url.startsWith('/api/blog/quiz/guest/tree')) {
      return makeJsonRes({
        bank: 'kaoyan', name: '考研考点分类题', total: 2550,
        nodes: [{ nodeId: 's1', title: '口腔组织', questionCount: 100, children: [{ nodeId: 'c1', title: '牙体', questionCount: 50 }] }]
      });
    }
    if (url.startsWith('/api/blog/quiz/guest/facets')) {
      return makeJsonRes({ subjects: [{ id: 's1', title: '口腔组织', count: 100 }], chapters: [], types: [], years: ['2024'] });
    }
    if (url.startsWith('/api/blog/quiz/guest/queue')) {
      return makeJsonRes({ bank: 'kaoyan', questions: [bankQuestions.q1, bankQuestions.q2], nextCursor: 'cur_end', hasMore: false });
    }
    if (url === '/api/blog/quiz/guest/cards-fetch') {
      const qs = (body.qids || []).map((id) => bankQuestions[id]).filter(Boolean);
      return makeJsonRes({ questions: qs });
    }
    if (url === '/api/blog/quiz/guest/eval') {
      const q = bankQuestions[body.qid] || {};
      const prev = body.state || {};
      const correct = body.action === 'master' ? true : (body.choice === q.answer);
      const nextCard = {
        qid: body.qid, state: correct ? 2 : 1, stability: 4.2, difficulty: 5,
        reps: ((body.card && body.card.reps) || 0) + 1,
        lapses: ((body.card && body.card.lapses) || 0) + (correct ? 0 : 1),
        dueAt: Math.floor(Date.now() / 1000) + 86400,
        lastReviewAt: Math.floor(Date.now() / 1000)
      };
      const nextState = Object.assign({}, prev, {
        qid: body.qid, status: correct ? 1 : 3, lastChoice: body.choice || '',
        lastCorrect: correct, attemptCount: (prev.attemptCount || 0) + 1,
        wrongCount: (prev.wrongCount || 0) + (correct ? 0 : 1), isWrongBook: !correct
      });
      return makeJsonRes({
        qid: body.qid, bank: q.bankKey || 'kaoyan', chapter: q.chapterId || 'c1', subject: q.subjectId || 's1',
        subjectName: q.subjectName || '口腔组织', chapterName: q.chapterName || '牙体',
        correct, correctAnswer: q.answer || 'A', dayYmd: '2026-12-22',
        isNewLearned: !body.card && !body.isFlashback, quickSlashed: false,
        nextCard, nextState, flashbackRejected: false, needsRating: false,
        flashbackCapReached: false, nextIntervalDays: 1, nextIntervalLabel: '明天复习'
      });
    }
    throw new Error('unexpected fetch: ' + method + ' ' + url);
  }

  const sandbox = {
    window: null, document: doc, indexedDB: idb.indexedDB, BroadcastChannel: bc.FakeBroadcastChannel,
    fetch: mockFetch, console, setTimeout, clearTimeout, Date, Math, JSON, Promise, Error,
    Number, String, Array, Object, RegExp, encodeURIComponent, decodeURIComponent, isFinite
  };
  sandbox.window = sandbox;
  vm.runInNewContext(guestSrc, sandbox, { filename: 'blogQuizV2GuestScript' });

  // 1. ensureSeeded 并发去重 + readWorkspace inflight 去重。
  const pReady = sandbox.window.__qzGuest.ready();
  const pPrefs = sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/prefs');
  const pBoot1 = sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/bootstrap');
  const pPlans = sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/plans');
  const pBoot2 = sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/bootstrap');
  await Promise.all([pReady, pPrefs, pBoot1, pPlans, pBoot2]);
  const seedTxs = idb.getTxLog().filter((x) => x.mode === 'readwrite' && x.names.length === 1 && x.names[0] === 'meta');
  assert.strictEqual(seedTxs.length, 1, 'concurrent ensureSeeded calls must share one seed tx, got ' + seedTxs.length);
  const fullReadTxs = idb.getTxLog().filter((x) => x.mode === 'readonly' && x.names.length === 7);
  assert.strictEqual(fullReadTxs.length, 1, 'concurrent readWorkspace calls must share one inflight 7-store tx, got ' + fullReadTxs.length);
  assert.strictEqual(idb.getAllTotal(), 7, 'one full readWorkspace should trigger exactly 7 getAll, got ' + idb.getAllTotal());

  // 2. 多次读命中缓存，不重复全表 getAll。
  idb.resetGetAllCounts();
  const bootHit = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/bootstrap');
  assert.strictEqual(bootHit.available, true);
  await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/plans');
  await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/plans/' + DEFAULT_ID + '/analytics?days=14');
  await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/plans/' + DEFAULT_ID + '/forecast?days=7');
  await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/questions?mode=favorite');
  await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/custom-banks');
  await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/tree?bank=kaoyan');
  await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/questions/facets?bank=kaoyan');
  assert.strictEqual(idb.getAllTotal(), 0, 'repeated workspace reads must hit cache with 0 getAll, got ' + idb.getAllTotal());

  // 3. 本地写入同步更新缓存并广播 invalidate。
  const ownChannel = bc.channels.find((ch) => ch.name === 'ywd-quiz-guest-sync');
  assert.ok(ownChannel, 'guest script should open BroadcastChannel on init');
  ownChannel.posted.length = 0;
  const metaResp = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/meta', { qid: 'q1', isFavorite: true });
  assert.strictEqual(metaResp.isFavorite, true);
  assert.ok(ownChannel.posted.some((m) => m && m.type === 'invalidate'), 'local write must broadcast invalidate');
  idb.resetGetAllCounts();
  const bootAfterMeta = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/bootstrap');
  assert.strictEqual(bootAfterMeta.favoriteCount, 1, 'cache should reflect incremented favoriteCount');
  assert.strictEqual(idb.getAllTotal(), 0, 'cache update after write must avoid full reload');

  // 4. 作答热路径：先命中缓存，写回后同步更新缓存并广播。
  ownChannel.posted.length = 0;
  const ans = await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/answer', {
    qid: 'q1', choice: 'A', mode: 'plan', planId: DEFAULT_ID, elapsedMs: 1500
  });
  assert.strictEqual(ans.correct, true);
  assert.ok(ownChannel.posted.some((m) => m && m.type === 'invalidate'), 'answer write must broadcast invalidate');
  idb.resetGetAllCounts();
  const bootAfterAns = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/bootstrap');
  assert.strictEqual(bootAfterAns.totalDone, 1, 'cache should reflect answered question');
  const analyticsAfterAns = await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/plans/' + DEFAULT_ID + '/analytics?days=14');
  assert.strictEqual(analyticsAfterAns.summary.totalDone, 1);
  assert.strictEqual(idb.getAllTotal(), 0, 'answer cache update must avoid full reload');

  // 5. BroadcastChannel 接收其他标签页消息后失效缓存。
  const otherChannel = new bc.FakeBroadcastChannel('ywd-quiz-guest-sync');
  idb.resetGetAllCounts();
  otherChannel.postMessage({ type: 'invalidate', ts: Date.now() });
  await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/bootstrap');
  assert.strictEqual(idb.getAllTotal(), 7, 'BroadcastChannel invalidate must force one full 7-store reload, got ' + idb.getAllTotal());

  // 6. 写入失败立即清空缓存，防止内存与磁盘分叉。
  idb.resetGetAllCounts();
  await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/bootstrap');
  assert.strictEqual(idb.getAllTotal(), 0, 'cache should be warm again');
  idb.setFailWrites(true);
  let writeErr = null;
  try {
    await sandbox.window.__qzGuestFetch('POST', '/api/blog/quiz/meta', { qid: 'q1', isFavorite: false });
  } catch (e) { writeErr = e; }
  idb.setFailWrites(false);
  assert.ok(writeErr, 'write failure must reject');
  idb.resetGetAllCounts();
  await sandbox.window.__qzGuestFetch('GET', '/api/blog/quiz/bootstrap');
  assert.strictEqual(idb.getAllTotal(), 7, 'failed write must clear cache and force full reload, got ' + idb.getAllTotal());

  // 7. ensureSeeded 失败时清空 seedPromise 以便重试（新沙箱）。
  const doc2 = resetDom();
  const idb2 = createFakeIDB();
  idb2.setFailWrites(true);
  const sandbox2 = {
    window: null, document: doc2, indexedDB: idb2.indexedDB, BroadcastChannel: bc.FakeBroadcastChannel,
    fetch: mockFetch, console, setTimeout, clearTimeout, Date, Math, JSON, Promise, Error,
    Number, String, Array, Object, RegExp, encodeURIComponent, decodeURIComponent, isFinite
  };
  sandbox2.window = sandbox2;
  vm.runInNewContext(guestSrc, sandbox2, { filename: 'blogQuizV2GuestScript' });
  const failedReady = await sandbox2.window.__qzGuest.ready();
  assert.strictEqual(failedReady, false, 'ready should fail when seeding write fails');
  idb2.setFailWrites(false);
  const retryPrefs = await sandbox2.window.__qzGuestFetch('GET', '/api/blog/quiz/prefs');
  assert.ok(retryPrefs && typeof retryPrefs === 'object', 'ensureSeeded must allow retry after failure');
}

Promise.resolve()
  .then(runNormalSuite)
  .then(runCustomBankSuite)
  .then(runIdbBlockedSuite)
  .then(runCacheAndSyncSuite)
  .then(() => { console.log('PASS'); })
  .catch((err) => { console.error(err); process.exit(1); });
`

	harnessPath := filepath.Join(dir, "harness.js")
	if err := os.WriteFile(harnessPath, []byte(harness), 0o600); err != nil {
		t.Fatalf("write harness.js: %v", err)
	}

	out, err := exec.Command(node, harnessPath, guestPath).CombinedOutput()
	if err != nil {
		t.Fatalf("guest adapter VM test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "PASS") {
		t.Fatalf("unexpected VM output: %s", string(out))
	}
}

package routers

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/service/mocks"
)

func TestBlogFireworksScriptServesAndCaches(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &changelogStub{MockShareService: new(mocks.MockShareService)}
	container := newChangelogTestApp(stub)

	r := gin.New()
	registerBlogFireworksRoutes(r, container)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, "/blog/fireworks.js?v="+blogFireworksAssetVer, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s /blog/fireworks.js: status %d", method, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/javascript") {
			t.Fatalf("%s: Content-Type %q", method, ct)
		}
		if got := rec.Header().Get("Cache-Control"); got != blogAssetCacheControl {
			t.Fatalf("%s: Cache-Control %q, want %q", method, got, blogAssetCacheControl)
		}
		if got := rec.Header().Get("Vary"); !strings.Contains(got, "Accept-Encoding") {
			t.Fatalf("%s: Vary %q, want Accept-Encoding", method, got)
		}
		etag := rec.Header().Get("ETag")
		if etag == "" {
			t.Fatalf("%s: missing ETag", method)
		}

		// Conditional GET/HEAD with If-None-Match returns 304.
		condReq := httptest.NewRequest(method, "/blog/fireworks.js?v="+blogFireworksAssetVer, nil)
		condReq.Header.Set("If-None-Match", etag)
		condRec := httptest.NewRecorder()
		r.ServeHTTP(condRec, condReq)
		if condRec.Code != http.StatusNotModified {
			t.Fatalf("%s conditional: status %d, want 304", method, condRec.Code)
		}
	}

	// Gzip response when Accept-Encoding: gzip.
	gzReq := httptest.NewRequest(http.MethodGet, "/blog/fireworks.js?v="+blogFireworksAssetVer, nil)
	gzReq.Header.Set("Accept-Encoding", "gzip")
	gzRec := httptest.NewRecorder()
	r.ServeHTTP(gzRec, gzReq)
	if gzRec.Code != http.StatusOK {
		t.Fatalf("gzip GET: status %d", gzRec.Code)
	}
	if ce := gzRec.Header().Get("Content-Encoding"); ce != "gzip" {
		t.Fatalf("gzip GET: Content-Encoding %q, want gzip", ce)
	}
	if !strings.HasSuffix(gzRec.Header().Get("ETag"), `-gz"`) {
		t.Fatalf("gzip GET: ETag %q should end with -gz\"", gzRec.Header().Get("ETag"))
	}
	zr, err := gzip.NewReader(gzRec.Body)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	plain, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gzip read: %v", err)
	}
	_ = zr.Close()
	if string(plain) != blogFireworksScript {
		t.Fatalf("gzipped body does not match blogFireworksScript")
	}

	// HEAD with gzip returns no body.
	gzHead := httptest.NewRequest(http.MethodHead, "/blog/fireworks.js?v="+blogFireworksAssetVer, nil)
	gzHead.Header.Set("Accept-Encoding", "gzip")
	gzHeadRec := httptest.NewRecorder()
	r.ServeHTTP(gzHeadRec, gzHead)
	if gzHeadRec.Code != http.StatusOK || gzHeadRec.Body.Len() != 0 {
		t.Fatalf("gzip HEAD: status %d bodyLen %d", gzHeadRec.Code, gzHeadRec.Body.Len())
	}

	for _, v := range []string{"", "?v=c0", "?v=old", "?v=" + blogFireworksAssetVer + "x"} {
		req := httptest.NewRequest(http.MethodGet, "/blog/fireworks.js"+v, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("%q: Cache-Control %q, want no-cache", v, got)
		}
	}

	if got := blogFireworksAssetCacheControl(blogFireworksAssetVer); got != blogAssetCacheControl {
		t.Errorf("current token got Cache-Control %q, want %q", got, blogAssetCacheControl)
	}
	if got := blogFireworksAssetCacheControl(blogFireworksAssetVer + "x"); got != "no-cache" {
		t.Errorf("near-miss token got Cache-Control %q, want no-cache", got)
	}
}

func TestBlogFireworksRoutesRequireBlogEnabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &changelogStub{MockShareService: new(mocks.MockShareService)}
	container := app.NewTestApp(&app.Services{ShareService: stub})
	off := false
	container.Config().Blog.Enabled = &off

	r := gin.New()
	registerBlogFireworksRoutes(r, container)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, "/blog/fireworks.js", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			t.Errorf("%s /blog/fireworks.js answered 200 with the blog switched off", method)
		}
	}
}

func TestBlogFireworksBtnPartial(t *testing.T) {
	for _, want := range []string{
		`type="button"`,
		`class="fw-btn"`,
		`id="fns-fireworks"`,
		`data-fireworks="off"`,
		`aria-label="切换 2027 跨年烟花"`,
		`aria-pressed="false"`,
		`title="跨年烟花：关（开启将自动切至暗色模式）"`,
		`<svg class="fw-ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">`,
		`<g class="fw-rays">`,
		`</g><g class="fw-sparks">`,
		`</svg></button>`,
	} {
		if !strings.Contains(blogFireworksBtnPartial, want) {
			t.Errorf("blogFireworksBtnPartial is missing %q", want)
		}
	}
	for _, r := range blogFireworksBtnPartial {
		if r >= 0x1F000 || (r >= 0x2600 && r <= 0x27BF) || unicode.Is(unicode.So, r) {
			t.Errorf("blogFireworksBtnPartial contains emoji/symbol rune %U", r)
		}
	}
}

func TestBlogFireworksScriptContractAndSafe(t *testing.T) {
	for _, want := range []string{
		// Locked default parameters
		"salvoCount: 28",
		"jitterIntensity: 1.5",
		"hangTime: 0.6",
		"ascentSpeed: 0.8",
		"customText: '2027'",
		"autoShow: true",
		// Persistence & theme handling
		"var KEY = 'fns:fireworks';",
		"fns:theme",
		"fns:theme', 'dark'",
		"window.fnsApplyTheme('dark')",
		"prefers-color-scheme: dark",
		"prefers-reduced-motion: reduce",
		// Overlay contract
		"fns-fireworks-canvas",
		"z-index:64",
		"pointer-events:none",
		"visibilitychange",
		// Performance optimizations
		"Float32Array",
		"ringPush",
		"swapRemove",
		"strokeTrailSegments",
		"GLOW_SPRITES",
		"DOT_SPRITES",
		"TEXT_CLOUD_CACHE",
		"sampleTextCloud",
		"new Set()",
		"schedule(",
		"clearTimers",
		// All 15 firework functions
		"burstKamuroWillow",
		"burstCrimsonSpike",
		"burstGoldenBrocade",
		"burstSilverCoreGoldChrys",
		"burstSparseGoldenComet",
		"burstThousandCluster",
		"burstRubyCoreGoldChrys",
		"burstDandelionGold",
		"launchGoldCometBarrage",
		"launchSilverCometSalvo",
		"burstCyanNeedleChrys",
		"burstRedPalm",
		"burstCracklePalm",
		"burstEmeraldTipChrys",
		"burstGoldText",
		// 6 unique render styles
		"palmFrond",
		"crimsonSpike",
		"brocadeArm",
		"emeraldPearl",
		"needle",
		// 4 movement auto show
		"movementIndex % 4",
	} {
		if !strings.Contains(blogFireworksScript, want) {
			t.Errorf("blogFireworksScript is missing %q", want)
		}
	}
	if strings.Contains(blogFireworksScript, "`") {
		t.Error("blogFireworksScript contains a backtick")
	}
	if strings.Contains(blogFireworksScript, "innerHTML") {
		t.Error("blogFireworksScript must not use innerHTML")
	}
	if strings.Contains(blogFireworksScript, "AudioContext") {
		t.Error("blogFireworksScript must not include Web Audio")
	}
	lower := strings.ToLower(blogFireworksScript)
	for _, tag := range []string{"</script", "</style"} {
		if strings.Contains(lower, tag) {
			t.Errorf("blogFireworksScript contains literal %q", tag)
		}
	}
}

func TestBlogFireworksScriptNodeCheck(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH; skipping the syntax check of blogFireworksScript")
	}
	file := filepath.Join(t.TempDir(), "fireworks.js")
	if err := os.WriteFile(file, []byte(blogFireworksScript), 0o600); err != nil {
		t.Fatalf("write temp script: %v", err)
	}
	if out, err := exec.Command(node, "--check", file).CombinedOutput(); err != nil {
		t.Fatalf("blogFireworksScript fails node --check: %v\n%s", err, out)
	}
}

func TestBlogFireworksScriptSandboxBehavior(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH; skipping fireworks sandbox test")
	}

	harness := `
const vm = require('vm');
const fs = require('fs');
const assert = require('assert');
const scriptSrc = fs.readFileSync(process.argv[2], 'utf8');

function makeClassList(initial) {
  const set = new Set(initial || []);
  return {
    add: (...cs) => cs.forEach(c => set.add(c)),
    remove: (...cs) => cs.forEach(c => set.delete(c)),
    contains: (c) => set.has(c),
    toggle: (c, force) => {
      if (force === undefined) { if (set.has(c)) { set.delete(c); return false; } set.add(c); return true; }
      if (force) { set.add(c); return true; }
      set.delete(c); return false;
    },
    _set: set
  };
}

function makeEnv(opts) {
  opts = opts || {};
  const listeners = { document: {}, window: {} };
  const elements = {};
  const createdCanvases = [];
  let activeTimers = new Set();
  let rafCalls = [];
  let drawCalls = 0;
  const storage = Object.assign({}, opts.storage || {});

  function makeCtx() {
    const grad = { addColorStop: () => {} };
    return {
      createRadialGradient: () => grad,
      fillRect: () => { drawCalls++; },
      clearRect: () => {},
      setTransform: () => {},
      drawImage: () => { drawCalls++; },
      beginPath: () => {},
      arc: () => {},
      fill: () => { drawCalls++; },
      moveTo: () => {},
      lineTo: () => {},
      stroke: () => { drawCalls++; },
      fillText: () => {},
      save: () => {},
      restore: () => {},
      translate: () => {},
      rotate: () => {},
      getImageData: (x, y, w, h) => {
        const data = new Uint8ClampedArray(w * h * 4);
        for (let i = 3; i < data.length; i += 4) data[i] = 255;
        return { data };
      }
    };
  }

  function makeEl(tag, id) {
    const el = {
      tagName: (tag || 'div').toUpperCase(),
      id: id || '',
      attrs: {},
      style: {},
      classList: makeClassList(),
      parentNode: null,
      children: [],
      offsetWidth: 40,
      listeners: {},
      setAttribute(k, v) { this.attrs[k] = String(v); },
      getAttribute(k) { return this.attrs[k]; },
      addEventListener(ev, fn) { (this.listeners[ev] = this.listeners[ev] || []).push(fn); },
      dispatchEvent(ev) { (this.listeners[ev.type] || []).forEach(fn => fn(ev)); },
      appendChild(child) { child.parentNode = this; this.children.push(child); return child; },
      removeChild(child) {
        const idx = this.children.indexOf(child);
        if (idx >= 0) this.children.splice(idx, 1);
        child.parentNode = null;
        return child;
      },
      getContext(type) {
        if (!this._ctx) this._ctx = makeCtx();
        return this._ctx;
      }
    };
    return el;
  }

  const html = makeEl('html');
  html.classList = makeClassList(opts.light ? ['light'] : ['dark']);
  const body = makeEl('body');
  const btn = makeEl('button', 'fns-fireworks');
  btn.setAttribute('data-fireworks', 'off');
  btn.setAttribute('aria-pressed', 'false');
  elements['fns-fireworks'] = btn;

  const doc = {
    readyState: 'complete',
    hidden: false,
    documentElement: html,
    body: body,
    getElementById: (id) => {
      if (elements[id]) return elements[id];
      for (const c of body.children) if (c.id === id) return c;
      return null;
    },
    createElement: (tag) => {
      const el = makeEl(tag);
      if (tag === 'canvas') createdCanvases.push(el);
      return el;
    },
    addEventListener: (ev, fn) => { (listeners.document[ev] = listeners.document[ev] || []).push(fn); },
    dispatchEvent: (ev) => {
      (listeners.document[ev.type] || []).forEach(fn => fn(ev));
    }
  };

  const mqMap = {
    '(prefers-color-scheme: dark)': { matches: !opts.light },
    '(prefers-reduced-motion: reduce)': { matches: !!opts.reducedMotion }
  };

  const win = {
    innerWidth: 1280,
    innerHeight: 800,
    devicePixelRatio: 2,
    localStorage: {
      getItem: (k) => (k in storage ? storage[k] : null),
      setItem: (k, v) => { storage[k] = String(v); }
    },
    matchMedia: (q) => ({
      matches: !!(mqMap[q] && mqMap[q].matches),
      addEventListener: () => {},
      addListener: () => {}
    }),
    requestAnimationFrame: (fn) => { rafCalls.push(fn); return rafCalls.length; },
    cancelAnimationFrame: () => {},
    setTimeout: (fn, ms) => {
      const id = { fn, ms };
      activeTimers.add(id);
      return id;
    },
    clearTimeout: (id) => { activeTimers.delete(id); },
    addEventListener: (ev, fn) => { (listeners.window[ev] = listeners.window[ev] || []).push(fn); }
  };

  // Main theme applier (mirrors blogThemeScript)
  win.fnsApplyTheme = function (mode) {
    html.classList.remove('dark', 'light');
    if (mode === 'dark') html.classList.add('dark');
    else if (mode === 'light') html.classList.add('light');
    doc.dispatchEvent({ type: 'fns:theme', detail: { mode } });
  };

  const sandbox = {
    window: win,
    document: doc,
    localStorage: win.localStorage,
    CustomEvent: function (type, init) { this.type = type; this.detail = init && init.detail; },
    Math, Float32Array, Uint8ClampedArray, Set, Object, Array, String, Number, parseInt, parseFloat, isNaN
  };
  vm.runInNewContext(scriptSrc, sandbox, { filename: 'fireworks.js' });

  return {
    win, doc, html, body, btn, storage, createdCanvases, activeTimers, rafCalls,
    getDrawCalls: () => drawCalls,
    getCanvas: () => doc.getElementById('fns-fireworks-canvas'),
    clickBtn: () => btn.dispatchEvent({ type: 'click' }),
    setLightTheme: () => {
      storage['fns:theme'] = 'light';
      win.fnsApplyTheme('light');
    }
  };
}

// 1. Lazy init when off: no canvas, no sprites, no rAF, no timers
{
  const env = makeEnv({ light: false });
  assert.strictEqual(env.getCanvas(), null, 'off: no canvas created');
  assert.strictEqual(env.createdCanvases.length, 0, 'off: no offscreen canvas created');
  assert.strictEqual(env.rafCalls.length, 0, 'off: no rAF started');
  assert.strictEqual(env.activeTimers.size, 0, 'off: no timers scheduled');
  assert.strictEqual(env.btn.getAttribute('data-fireworks'), 'off');
}

// 2. Initial load in light mode with stored on -> resets to off, no canvas
{
  const env = makeEnv({ light: true, storage: { 'fns:fireworks': 'on' } });
  assert.strictEqual(env.storage['fns:fireworks'], 'off', 'light init resets stored on to off');
  assert.strictEqual(env.getCanvas(), null, 'light init: no canvas');
  assert.strictEqual(env.rafCalls.length, 0, 'light init: no rAF');
}

// 3. Click in light mode -> auto-switch to dark, enable, mount canvas, start rAF & timers
{
  const env = makeEnv({ light: true });
  env.clickBtn();
  assert.strictEqual(env.storage['fns:theme'], 'dark', 'click in light switches theme to dark');
  assert.ok(env.html.classList.contains('dark'), 'html gets dark class');
  assert.strictEqual(env.storage['fns:fireworks'], 'on', 'fireworks persisted on');
  assert.strictEqual(env.btn.getAttribute('data-fireworks'), 'on');
  assert.strictEqual(env.btn.getAttribute('aria-pressed'), 'true');
  const canvas = env.getCanvas();
  assert.ok(canvas, 'canvas mounted after click');
  assert.strictEqual(canvas.id, 'fns-fireworks-canvas');
  assert.ok(canvas.style.cssText.includes('z-index:64'), 'canvas z-index 64');
  assert.ok(canvas.style.cssText.includes('pointer-events:none'), 'canvas pointer-events none');
  assert.ok(env.rafCalls.length >= 1, 'rAF started after click');
  assert.ok(env.activeTimers.size > 0, 'opening show timers scheduled');
}

// 4. Switching back to light while on -> auto-off, cleanup canvas & timers
{
  const env = makeEnv({ light: true });
  env.clickBtn();
  assert.ok(env.getCanvas());
  assert.ok(env.activeTimers.size > 0);
  env.setLightTheme();
  assert.strictEqual(env.storage['fns:fireworks'], 'off', 'light switch turns fireworks off');
  assert.strictEqual(env.btn.getAttribute('data-fireworks'), 'off');
  assert.strictEqual(env.btn.getAttribute('aria-pressed'), 'false');
  assert.strictEqual(env.getCanvas(), null, 'canvas removed on light switch');
  assert.strictEqual(env.activeTimers.size, 0, 'all timers cleared on light switch');
}

// 5. Initial load in dark mode with stored on -> auto starts
{
  const env = makeEnv({ light: false, storage: { 'fns:fireworks': 'on' } });
  assert.ok(env.getCanvas(), 'dark init with stored on mounts canvas');
  assert.ok(env.rafCalls.length >= 1, 'dark init with stored on starts rAF');
}

// 6. Reduced motion -> static snapshot, no rAF loop
{
  const env = makeEnv({ light: false, storage: { 'fns:fireworks': 'on' }, reducedMotion: true });
  assert.ok(env.getCanvas(), 'reduced motion mounts canvas');
  assert.strictEqual(env.rafCalls.length, 0, 'reduced motion does not start rAF loop');
  assert.ok(env.getDrawCalls() > 0, 'reduced motion renders static snapshot');
}

console.log('SANDBOX_OK');
`
	tmp := t.TempDir()
	jsFile := filepath.Join(tmp, "fireworks.js")
	harnessFile := filepath.Join(tmp, "sandbox.js")
	if err := os.WriteFile(jsFile, []byte(blogFireworksScript), 0o600); err != nil {
		t.Fatalf("write fireworks.js: %v", err)
	}
	if err := os.WriteFile(harnessFile, []byte(harness), 0o600); err != nil {
		t.Fatalf("write sandbox.js: %v", err)
	}
	out, err := exec.Command(node, harnessFile, jsFile).CombinedOutput()
	if err != nil {
		t.Fatalf("sandbox test failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "SANDBOX_OK") {
		t.Fatalf("sandbox test did not finish cleanly:\n%s", out)
	}
}

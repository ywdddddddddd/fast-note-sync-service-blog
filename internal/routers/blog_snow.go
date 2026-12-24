package routers

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
)

// Blog snow theme asset (/blog/snow.js) and its toolbar button partial.
//
// 博客飘雪主题脚本（/blog/snow.js）与顶栏按钮片段。
const (
	blogSnowAssetVer = "s1"

	// blogSnowBtnPartial is the toolbar toggle button with a crisp 6-branched snowflake icon.
	// blogSnowBtnPartial 是顶栏的飘雪开关按钮，内嵌一枚干净的六枝雪花矢量图标。
	blogSnowBtnPartial = `<button type="button" class="snow-btn" id="fns-snow" data-snow="off" aria-label="切换全站飘雪" aria-pressed="false" title="飘雪主题：关"><svg class="snow-ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M8 1.8V14.2M2.63 4.9L13.37 11.1M13.37 4.9L2.63 11.1"/><path d="M11.8 8L12.65 6.53M11.8 8L12.65 9.47M9.9 4.71L9.05 3.24M9.9 4.71L11.6 4.71M6.1 4.71L4.4 4.71M6.1 4.71L6.95 3.24M4.2 8L3.35 6.53M4.2 8L3.35 9.47M6.1 11.29L4.4 11.29M6.1 11.29L6.95 12.76M9.9 11.29L9.05 12.76M9.9 11.29L11.6 11.29"/></svg></button>`
)

// blogSnowAssetCacheControl returns the cache header for one snow script request.
// blogSnowAssetCacheControl 返回单个飘雪脚本请求的缓存头。
func blogSnowAssetCacheControl(requested string) string {
	if strings.TrimSpace(requested) == blogSnowAssetVer {
		return blogAssetCacheControl
	}
	return "no-cache"
}

// registerBlogSnowRoutes wires /blog/snow.js.
// registerBlogSnowRoutes 挂上 /blog/snow.js。
func registerBlogSnowRoutes(r gin.IRouter, appContainer *app.App) {
	script := func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		c.Header("Content-Type", "application/javascript; charset=utf-8")
		c.Header("Cache-Control", blogSnowAssetCacheControl(c.Query("v")))
		c.String(http.StatusOK, blogSnowScript)
	}
	r.GET("/blog/snow.js", script)
	r.HEAD("/blog/snow.js", script)
}

// blogSnowScript is the standalone snow overlay script.
//
// blogSnowScript 是独立的飘雪覆盖层脚本。
const blogSnowScript = `(function () {
  'use strict';

  var path = '';
  try { path = (window.location && window.location.pathname) || ''; } catch (e) {}
  if (path === '/blog/christmas' || path.indexOf('/blog/christmas/') === 0) return;

  var KEY = 'fns:snow';
  var BTN_ID = 'fns-snow';
  var CANVAS_ID = 'fns-snow-canvas';

  var on = false;
  try { on = !!(window.localStorage && window.localStorage.getItem(KEY) === 'on'); } catch (e) { on = false; }

  var canvas = null;
  var ctx = null;
  var flakes = [];
  var raf = 0;
  var lastTs = 0;
  var running = false;
  var width = 0;
  var height = 0;
  var dpr = 1;
  var resizeTimer = 0;
  var burstTimer = 0;
  var dark = true;

  function isDark() {
    var root = document.documentElement;
    if (root && root.classList) {
      if (root.classList.contains('dark')) return true;
      if (root.classList.contains('light')) return false;
    }
    return !!(window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches);
  }

  function palette() {
    if (dark) {
      return {
        dots: ['#ffffff', '#dbeafe', '#e0f2fe'],
        strokes: ['#ffffff', '#dbeafe', '#e0f2fe'],
        highlight: 'rgba(255,255,255,0.55)',
        glow: 'rgba(219,234,254,0.45)'
      };
    }
    return {
      dots: ['#7c98b6', '#94a3b8', '#64748b'],
      strokes: ['#7c98b6', '#94a3b8', '#64748b'],
      highlight: 'rgba(255,255,255,0.85)',
      glow: 'rgba(255,255,255,0.6)'
    };
  }

  function reducedMotion() {
    return !!(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);
  }

  function makeFlake(w, h, seeded) {
    var depth = Math.random();
    var crystal = Math.random() < 0.22;
    var r = crystal ? (2.2 + depth * 3.4) : (0.9 + depth * 2.1);
    return {
      x: Math.random() * w,
      y: seeded ? Math.random() * h : (-10 - Math.random() * 40),
      r: r,
      vy: 14 + depth * 34 + (crystal ? 6 : 0),
      sway: 8 + Math.random() * 22,
      swaySpeed: 0.35 + Math.random() * 0.55,
      phase: Math.random() * Math.PI * 2,
      spin: (Math.random() - 0.5) * 0.9,
      rot: Math.random() * Math.PI * 2,
      alpha: 0.35 + depth * 0.5,
      colorIdx: Math.floor(Math.random() * 3),
      crystal: crystal
    };
  }

  function targetCount() {
    return width < 700 ? 45 : 80;
  }

  function resize() {
    if (!canvas) return;
    width = window.innerWidth || (document.documentElement && document.documentElement.clientWidth) || 1;
    height = window.innerHeight || (document.documentElement && document.documentElement.clientHeight) || 1;
    dpr = Math.min(window.devicePixelRatio || 1, 2);
    canvas.width = Math.max(1, Math.round(width * dpr));
    canvas.height = Math.max(1, Math.round(height * dpr));
    if (ctx) ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    var want = targetCount();
    while (flakes.length < want) flakes.push(makeFlake(width, height, true));
    if (flakes.length > want) flakes.length = want;
    for (var i = 0; i < flakes.length; i++) {
      if (flakes[i].x > width) flakes[i].x = Math.random() * width;
      if (flakes[i].y > height) flakes[i].y = Math.random() * height;
    }
  }

  function drawCrystal(c, f, pal) {
    c.save();
    c.translate(f.x, f.y);
    c.rotate(f.rot);
    var len = f.r * 1.6;
    c.globalAlpha = f.alpha;
    c.strokeStyle = pal.strokes[f.colorIdx];
    c.lineWidth = Math.max(0.8, f.r * 0.22);
    c.lineCap = 'round';
    for (var i = 0; i < 6; i++) {
      var a = (Math.PI / 3) * i;
      var dx = Math.cos(a);
      var dy = Math.sin(a);
      c.beginPath();
      c.moveTo(0, 0);
      c.lineTo(dx * len, dy * len);
      c.stroke();
      var bx = dx * len * 0.58;
      var by = dy * len * 0.58;
      var tw = len * 0.34;
      var a1 = a + Math.PI / 3;
      var a2 = a - Math.PI / 3;
      c.beginPath();
      c.moveTo(bx, by);
      c.lineTo(bx + Math.cos(a1) * tw, by + Math.sin(a1) * tw);
      c.moveTo(bx, by);
      c.lineTo(bx + Math.cos(a2) * tw, by + Math.sin(a2) * tw);
      c.stroke();
    }
    c.globalAlpha = f.alpha * 0.65;
    c.strokeStyle = pal.highlight;
    c.lineWidth = Math.max(0.5, f.r * 0.11);
    c.beginPath();
    c.moveTo(-len * 0.32, 0);
    c.lineTo(len * 0.32, 0);
    c.stroke();
    c.restore();
  }

  function drawDot(c, f, pal) {
    c.save();
    c.globalAlpha = f.alpha;
    c.fillStyle = pal.dots[f.colorIdx];
    if (dark) {
      c.shadowColor = pal.glow;
      c.shadowBlur = f.r * 2.2;
    }
    c.beginPath();
    c.arc(f.x, f.y, f.r, 0, Math.PI * 2);
    c.fill();
    c.restore();
  }

  function drawFrame(dt) {
    if (!ctx) return;
    var pal = palette();
    ctx.clearRect(0, 0, width, height);
    for (var i = 0; i < flakes.length; i++) {
      var f = flakes[i];
      if (dt > 0) {
        f.phase += f.swaySpeed * dt;
        f.y += f.vy * dt;
        f.x += Math.sin(f.phase) * f.sway * dt;
        f.rot += f.spin * dt;
        if (f.y - f.r > height + 12) {
          f.y = -f.r - 8 - Math.random() * 30;
          f.x = Math.random() * width;
        }
        if (f.x < -f.r - 24) f.x = width + f.r;
        else if (f.x > width + f.r + 24) f.x = -f.r;
      }
      if (f.crystal) drawCrystal(ctx, f, pal);
      else drawDot(ctx, f, pal);
    }
  }

  function tick(ts) {
    if (!running) return;
    if (!lastTs) lastTs = ts;
    var dt = (ts - lastTs) / 1000;
    lastTs = ts;
    if (dt < 0) dt = 0;
    if (dt > 0.05) dt = 0.05;
    drawFrame(dt);
    raf = window.requestAnimationFrame(tick);
  }

  function startLoop() {
    if (!canvas) return;
    if (reducedMotion()) {
      running = false;
      if (raf) { window.cancelAnimationFrame(raf); raf = 0; }
      drawFrame(0);
      return;
    }
    if (document.hidden) {
      running = false;
      return;
    }
    if (running) return;
    running = true;
    lastTs = 0;
    raf = window.requestAnimationFrame(tick);
  }

  function stopLoop() {
    running = false;
    if (raf) { window.cancelAnimationFrame(raf); raf = 0; }
    lastTs = 0;
  }

  function ensureCanvas() {
    if (canvas && document.body && canvas.parentNode === document.body) return;
    canvas = document.getElementById(CANVAS_ID);
    if (!canvas) {
      canvas = document.createElement('canvas');
      canvas.id = CANVAS_ID;
      canvas.setAttribute('aria-hidden', 'true');
      canvas.style.cssText = 'position:fixed;inset:0;width:100%;height:100%;pointer-events:none;z-index:65';
      if (document.body) document.body.appendChild(canvas);
    }
    ctx = canvas.getContext('2d');
    resize();
  }

  function removeCanvas() {
    stopLoop();
    if (canvas && canvas.parentNode) canvas.parentNode.removeChild(canvas);
    canvas = null;
    ctx = null;
    flakes = [];
  }

  function syncButton() {
    var btn = document.getElementById(BTN_ID);
    if (btn) {
      btn.setAttribute('data-snow', on ? 'on' : 'off');
      btn.setAttribute('aria-pressed', on ? 'true' : 'false');
      btn.setAttribute('title', on ? '飘雪主题：开' : '飘雪主题：关');
    }
    if (document.documentElement && document.documentElement.classList) {
      document.documentElement.classList.toggle('fns-snow-on', on);
    }
  }

  function apply() {
    syncButton();
    if (on) {
      ensureCanvas();
      startLoop();
    } else {
      removeCanvas();
    }
  }

  function toggle() {
    on = !on;
    try { if (window.localStorage) window.localStorage.setItem(KEY, on ? 'on' : 'off'); } catch (e) {}
    var btn = document.getElementById(BTN_ID);
    if (btn && btn.classList) {
      btn.classList.remove('is-burst');
      void btn.offsetWidth;
      btn.classList.add('is-burst');
      if (burstTimer) window.clearTimeout(burstTimer);
      burstTimer = window.setTimeout(function () {
        if (btn && btn.classList) btn.classList.remove('is-burst');
      }, 520);
    }
    apply();
  }

  function refreshPalette() {
    dark = isDark();
    if (canvas && ctx && reducedMotion() && !running) drawFrame(0);
  }

  function init() {
    dark = isDark();
    var btn = document.getElementById(BTN_ID);
    if (btn) btn.addEventListener('click', toggle);
    document.addEventListener('fns:theme', refreshPalette);
    if (window.matchMedia) {
      try {
        var mq = window.matchMedia('(prefers-color-scheme: dark)');
        if (mq.addEventListener) mq.addEventListener('change', refreshPalette);
        else if (mq.addListener) mq.addListener(refreshPalette);
      } catch (e) {}
    }
    window.addEventListener('resize', function () {
      if (resizeTimer) window.clearTimeout(resizeTimer);
      resizeTimer = window.setTimeout(function () {
        if (!canvas) return;
        resize();
        if (reducedMotion() && !running) drawFrame(0);
      }, 120);
    });
    document.addEventListener('visibilitychange', function () {
      if (!canvas) return;
      if (document.hidden) stopLoop();
      else startLoop();
    });
    apply();
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();`

package routers

import (
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
)

// Blog fireworks overlay asset (/blog/fireworks.js) and its toolbar button partial.
//
// 博客跨年烟花彩蛋脚本（/blog/fireworks.js）与顶栏按钮片段。
const (
	blogFireworksAssetVer = "f1"

	// blogFireworksBtnPartial is the toolbar toggle button with an animated 16x16 firework SVG.
	// blogFireworksBtnPartial 是顶栏的跨年烟花开关按钮，内嵌一枚 16x16 动态绽放矢量图标。
	blogFireworksBtnPartial = `<button type="button" class="fw-btn" id="fns-fireworks" data-fireworks="off" aria-label="切换 2027 跨年烟花" aria-pressed="false" title="跨年烟花：关（开启将自动切至暗色模式）"><svg class="fw-ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><g class="fw-rays"><path d="M8 1.4V5.2"/><path d="M8 10.8V14.6"/><path d="M1.4 8H5.2"/><path d="M10.8 8H14.6"/><path d="M3.33 3.33L6.02 6.02"/><path d="M9.98 9.98L12.67 12.67"/><path d="M12.67 3.33L9.98 6.02"/><path d="M6.02 9.98L3.33 12.67"/></g><g class="fw-sparks"><circle cx="8" cy="8" r="1.15" fill="currentColor" stroke="none"/><circle cx="8" cy="2.3" r="0.62" fill="currentColor" stroke="none"/><circle cx="13.7" cy="8" r="0.62" fill="currentColor" stroke="none"/><circle cx="8" cy="13.7" r="0.62" fill="currentColor" stroke="none"/><circle cx="2.3" cy="8" r="0.62" fill="currentColor" stroke="none"/></g></svg></button>`
)

var (
	blogFireworksGzipOnce sync.Once
	blogFireworksGzipBody []byte
)

// blogFireworksAssetCacheControl returns the cache header for one fireworks script request.
// blogFireworksAssetCacheControl 返回单个烟花脚本请求的缓存头。
func blogFireworksAssetCacheControl(requested string) string {
	if strings.TrimSpace(requested) == blogFireworksAssetVer {
		return blogAssetCacheControl
	}
	return "no-cache"
}

func blogFireworksGzip() []byte {
	return blogGzipOf(&blogFireworksGzipOnce, &blogFireworksGzipBody, []byte(blogFireworksScript))
}

func blogFireworksETagMatches(header, etag string) bool {
	for _, part := range strings.Split(header, ",") {
		p := strings.TrimSpace(part)
		if p == "*" || p == etag {
			return true
		}
		if strings.HasPrefix(p, "W/") && strings.TrimPrefix(p, "W/") == etag {
			return true
		}
	}
	return false
}

// registerBlogFireworksRoutes wires /blog/fireworks.js.
// registerBlogFireworksRoutes 挂上 /blog/fireworks.js。
func registerBlogFireworksRoutes(r gin.IRouter, appContainer *app.App) {
	script := func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		body := []byte(blogFireworksScript)
		compressed := blogFireworksGzip()
		c.Header("Content-Type", "application/javascript; charset=utf-8")
		c.Header("Cache-Control", blogFireworksAssetCacheControl(c.Query("v")))
		c.Header("Vary", "Accept-Encoding")
		useGzip := len(compressed) > 0 && strings.Contains(c.GetHeader("Accept-Encoding"), "gzip")
		etag := `"` + blogFireworksAssetVer + `"`
		if useGzip {
			etag = `"` + blogFireworksAssetVer + `-gz"`
		}
		c.Header("ETag", etag)
		if inm := c.GetHeader("If-None-Match"); inm != "" && blogFireworksETagMatches(inm, etag) {
			c.Status(http.StatusNotModified)
			return
		}
		payload := body
		if useGzip {
			c.Header("Content-Encoding", "gzip")
			payload = compressed
		}
		c.Header("Content-Length", strconv.Itoa(len(payload)))
		if c.Request.Method == http.MethodHead {
			c.Status(http.StatusOK)
			return
		}
		c.Status(http.StatusOK)
		_, _ = c.Writer.Write(payload)
	}
	r.GET("/blog/fireworks.js", script)
	r.HEAD("/blog/fireworks.js", script)
}

// blogFireworksScript is the standalone full-site fireworks overlay script.
//
// blogFireworksScript 是独立的全站跨年烟花覆盖层脚本。
const blogFireworksScript = `(function () {
  'use strict';

  var KEY = 'fns:fireworks';
  var BTN_ID = 'fns-fireworks';
  var CANVAS_ID = 'fns-fireworks-canvas';

  var CONFIG = {
    autoShow: true,
    paused: false,
    salvoCount: 28,
    jitterIntensity: 1.5,
    hangTime: 0.6,
    ascentSpeed: 0.8,
    customText: '2027',
    maxParticles: 3800,
    maxSparks: 4400
  };

  var rand = function (min, max) { return Math.random() * (max - min) + min; };
  var clamp = function (val, min, max) { return Math.max(min, Math.min(max, val)); };
  var pick = function (arr) { return arr[Math.floor(Math.random() * arr.length)]; };

  function isDark() {
    var root = document.documentElement;
    if (root && root.classList) {
      if (root.classList.contains('dark')) return true;
      if (root.classList.contains('light')) return false;
    }
    return !!(window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches);
  }

  function reducedMotion() {
    return !!(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);
  }

  var dark = isDark();
  var storedOn = false;
  try { storedOn = !!(window.localStorage && window.localStorage.getItem(KEY) === 'on'); } catch (e) { storedOn = false; }
  var on = storedOn && dark;
  if (storedOn && !dark) {
    try { if (window.localStorage) window.localStorage.setItem(KEY, 'off'); } catch (e) {}
  }

  var canvas = null;
  var ctx = null;
  var width = 0;
  var height = 0;
  var dpr = 1;
  var raf = 0;
  var lastTs = 0;
  var running = false;
  var showTimer = 0;
  var movementIndex = 0;
  var resizeTimer = 0;
  var burstTimer = 0;

  var rockets = null;
  var particles = null;
  var microSparks = null;
  var barrageComets = null;
  var textParticles = null;
  var flashes = null;

  var timers = new Set();

  var GLOW_COLORS = {
    white:   ['rgba(255,255,255,1)',   'rgba(225,240,255,0.45)', 'rgba(200,225,255,0)'],
    gold:    ['rgba(255,248,220,1)',   'rgba(255,204,77,0.52)',  'rgba(255,152,0,0)'],
    crimson: ['rgba(255,235,238,1)',   'rgba(255,30,66,0.55)',   'rgba(180,0,28,0)'],
    cyan:    ['rgba(235,255,255,1)',   'rgba(0,229,255,0.50)',   'rgba(0,150,199,0)'],
    emerald: ['rgba(240,255,245,1)',   'rgba(0,230,118,0.52)',   'rgba(0,168,75,0)'],
    ruby:    ['rgba(255,230,240,1)',   'rgba(255,23,68,0.55)',   'rgba(183,28,28,0)'],
    violet:  ['rgba(245,238,255,1)',   'rgba(156,124,255,0.50)', 'rgba(98,0,234,0)'],
    orange:  ['rgba(255,248,225,1)',   'rgba(255,109,26,0.55)',  'rgba(230,40,0,0)']
  };

  var GLOW_SPRITES = null;
  var DOT_SPRITES = {};
  var TEXT_CLOUD_CACHE = {};

  function initSprites() {
    if (GLOW_SPRITES) return;
    GLOW_SPRITES = {};
    var size = 64;
    var half = size / 2;
    var keys = Object.keys(GLOW_COLORS);
    for (var i = 0; i < keys.length; i++) {
      var key = keys[i];
      var c = document.createElement('canvas');
      c.width = size;
      c.height = size;
      var gctx = c.getContext('2d');
      var cols = GLOW_COLORS[key];
      var grad = gctx.createRadialGradient(half, half, 0, half, half, half);
      grad.addColorStop(0, cols[0]);
      grad.addColorStop(0.26, cols[1]);
      grad.addColorStop(1, cols[2]);
      gctx.fillStyle = grad;
      gctx.fillRect(0, 0, size, size);
      GLOW_SPRITES[key] = c;
    }
  }

  function getDotSprite(color) {
    var sprite = DOT_SPRITES[color];
    if (sprite) return sprite;
    var c = document.createElement('canvas');
    c.width = 16;
    c.height = 16;
    var g = c.getContext('2d');
    var grad = g.createRadialGradient(8, 8, 0, 8, 8, 7.5);
    grad.addColorStop(0, '#ffffff');
    grad.addColorStop(0.32, color);
    grad.addColorStop(0.75, color);
    grad.addColorStop(1, 'rgba(0,0,0,0)');
    g.fillStyle = grad;
    g.beginPath();
    g.arc(8, 8, 7.5, 0, Math.PI * 2);
    g.fill();
    DOT_SPRITES[color] = c;
    return c;
  }

  function drawGlow(c, spriteKey, x, y, radius, alpha) {
    if (alpha <= 0.01 || radius <= 0.2 || !GLOW_SPRITES) return;
    var sprite = GLOW_SPRITES[spriteKey] || GLOW_SPRITES.gold;
    c.globalAlpha = alpha;
    c.drawImage(sprite, x - radius, y - radius, radius * 2, radius * 2);
  }

  function drawDotSprite(c, color, x, y, size, alpha) {
    if (alpha <= 0.015 || size <= 0.15) return;
    var sprite = getDotSprite(color);
    c.globalAlpha = alpha;
    c.drawImage(sprite, x - size, y - size, size * 2, size * 2);
  }

  function schedule(fn, ms) {
    var id = window.setTimeout(function () {
      timers.delete(id);
      if (!on) return;
      fn();
    }, ms);
    timers.add(id);
    return id;
  }

  function clearTimers() {
    timers.forEach(function (id) { window.clearTimeout(id); });
    timers.clear();
  }

  function swapRemove(arr, i) {
    var last = arr.length - 1;
    if (i !== last) arr[i] = arr[last];
    arr.pop();
  }

  function generateFullSphere3D(count, jitter) {
    if (jitter === undefined) jitter = 0.06;
    var goldenAngle = Math.PI * (3 - Math.sqrt(5));
    var rx = rand(0, Math.PI * 2);
    var ry = rand(0, Math.PI * 2);
    var rz = rand(0, Math.PI * 2);
    var cx = Math.cos(rx), sx = Math.sin(rx);
    var cy = Math.cos(ry), sy = Math.sin(ry);
    var cz = Math.cos(rz), sz = Math.sin(rz);
    var dirs = [];
    for (var i = 0; i < count; i++) {
      var y0 = count > 1 ? 1 - (i / (count - 1)) * 2 : 0;
      var r0 = Math.sqrt(Math.max(0, 1 - y0 * y0));
      var theta = goldenAngle * i;
      var x = Math.cos(theta) * r0 + rand(-jitter, jitter);
      var y = y0 + rand(-jitter, jitter);
      var z = Math.sin(theta) * r0 + rand(-jitter, jitter);
      var len = Math.hypot(x, y, z) || 1;
      x /= len; y /= len; z /= len;
      var y1 = y * cx - z * sx;
      var z1 = y * sx + z * cx;
      var x2 = x * cy + z1 * sy;
      var z2 = -x * sy + z1 * cy;
      var x3 = x2 * cz - y1 * sz;
      var y3 = x2 * sz + y1 * cz;
      dirs.push({ x: x3, y: y3, z: z2 });
    }
    return dirs;
  }

  function sampleSizeScale(tier) {
    var j = CONFIG.jitterIntensity;
    var base;
    if (tier === 'giant') base = rand(1.25, 1.58);
    else if (tier === 'small') base = rand(0.48, 0.78);
    else if (tier === 'medium') base = rand(0.84, 1.16);
    else {
      var r = Math.random();
      if (r < 0.24) base = rand(1.26, 1.58);
      else if (r < 0.68) base = rand(0.84, 1.16);
      else base = rand(0.48, 0.78);
    }
    return clamp(1.0 + (base - 1.0) * (j / 1.15), 0.45, 1.65);
  }

  function sampleTargetY(tier) {
    var j = CONFIG.jitterIntensity;
    var frac;
    if (tier === 'high') frac = rand(0.10, 0.28);
    else if (tier === 'mid') frac = rand(0.24, 0.48);
    else if (tier === 'low') frac = rand(0.42, 0.64);
    else frac = rand(0.12, 0.62);
    var centered = 0.34 + (frac - 0.34) * (j / 1.15);
    return height * clamp(centered, 0.09, 0.66);
  }

  // ==================== 扁平环形缓冲尾迹工具 ====================
  function initRing(maxTrail, x, y) {
    var buf = new Float32Array(maxTrail * 2);
    buf[0] = x;
    buf[1] = y;
    return { buf: buf, max: maxTrail, head: 0, count: 1 };
  }

  function ringPush(ring, x, y) {
    var max = ring.max;
    if (max <= 1) {
      ring.buf[0] = x;
      ring.buf[1] = y;
      ring.count = 1;
      return;
    }
    if (ring.count < max) {
      var pos = (ring.head + ring.count) % max;
      ring.buf[pos * 2] = x;
      ring.buf[pos * 2 + 1] = y;
      ring.count++;
    } else {
      ring.buf[ring.head * 2] = x;
      ring.buf[ring.head * 2 + 1] = y;
      ring.head = (ring.head + 1) % max;
    }
  }

  // ==================== 核心粒子类 ====================
  function MicroSpark(opts) {
    this.x = opts.x;
    this.y = opts.y;
    this.vx = opts.vx !== undefined ? opts.vx : rand(-0.4, 0.4);
    this.vy = opts.vy !== undefined ? opts.vy : rand(-0.2, 0.4);
    this.color = opts.color || '#FFD54F';
    this.glowKey = opts.glowKey || null;
    this.size = opts.size || rand(0.75, 1.55);
    this.drag = opts.drag !== undefined ? opts.drag : 0.96;
    this.gravity = opts.gravity !== undefined ? opts.gravity : 0.024;
    this.age = 0;
    this.maxAge = (opts.maxAge || rand(0.7, 1.6)) * Math.min(1.5, CONFIG.hangTime);
    this.twinkle = opts.twinkle !== undefined ? opts.twinkle : true;
    this.phase = rand(0, Math.PI * 2);
    this.twinkleSpeed = opts.twinkleSpeed || 22;
  }
  MicroSpark.prototype.update = function (dt) {
    this.age += dt;
    var tick = dt * 60;
    var d = Math.pow(this.drag, tick);
    this.vx *= d;
    this.vy *= d;
    this.vy += this.gravity * tick;
    this.x += this.vx * tick;
    this.y += this.vy * tick;
  };
  MicroSpark.prototype.draw = function (c) {
    if (this.x < -16 || this.x > width + 16 || this.y < -16 || this.y > height + 16) return;
    var p = clamp(this.age / this.maxAge, 0, 1);
    var a = Math.pow(1 - p, 1.5);
    if (this.twinkle) {
      a *= 0.42 + 0.58 * (0.5 + 0.5 * Math.sin(this.age * this.twinkleSpeed + this.phase));
    }
    if (a <= 0.015) return;
    if (this.glowKey) drawGlow(c, this.glowKey, this.x, this.y, this.size * 3.0, a * 0.7);
    drawDotSprite(c, this.color, this.x, this.y, this.size * 1.25, a);
  };
  MicroSpark.prototype.isDead = function () { return this.age >= this.maxAge; };

  function StarParticle(opts) {
    this.x = opts.x;
    this.y = opts.y;
    this.vx = opts.vx;
    this.vy = opts.vy;
    this.renderStyle = opts.renderStyle || 'default';
    this.tailColor = opts.tailColor || '#FFD54F';
    this.tipColor = opts.tipColor || '#FFFFFF';
    this.glowKey = opts.glowKey || 'gold';
    this.size = opts.size || 1.5;
    this.drag = opts.drag !== undefined ? opts.drag : 0.944;
    this.gravity = opts.gravity !== undefined ? opts.gravity : 0.028;
    this.breezePhase = rand(0, Math.PI * 2);
    this.breezeAmp = opts.breezeAmp !== undefined ? opts.breezeAmp : rand(0.003, 0.008);
    this.age = 0;
    this.maxAge = (opts.maxAge || rand(3.8, 5.4)) * CONFIG.hangTime;
    this.maxTrail = opts.maxTrail !== undefined ? opts.maxTrail : 16;
    this.ring = initRing(this.maxTrail, this.x, this.y);
    this.depthAlpha = opts.depthAlpha !== undefined ? opts.depthAlpha : 1.0;
    this.strobe = opts.strobe || false;
    this.glitter = opts.glitter || false;
    this.strobePhase = rand(0, Math.PI * 2);
    this.strobeSpeed = opts.strobeSpeed || rand(15, 25);
    this.subBurst = opts.subBurst || null;
    this.subBurstAt = opts.subBurstAt !== undefined ? opts.subBurstAt : rand(0.24, 0.36);
    this.hasSubBurst = false;
    this.shedRate = opts.shedRate || 0;
    this.shedColors = opts.shedColors || ['#FFB84D', '#FFD88A', '#C97820'];
    this.shedGravity = opts.shedGravity !== undefined ? opts.shedGravity : 0.022;
  }
  StarParticle.prototype.update = function (dt, globalTime) {
    this.age += dt;
    var tick = dt * 60;
    var d = Math.pow(this.drag, tick);
    this.vx *= d;
    this.vy *= d;
    this.vx += Math.sin(globalTime * 0.001 + this.breezePhase) * this.breezeAmp * tick;
    this.vy += this.gravity * tick;
    this.x += this.vx * tick;
    this.y += this.vy * tick;
    var p = clamp(this.age / this.maxAge, 0, 1);
    if (this.shedRate > 0 && p < 0.72 && microSparks.length < CONFIG.maxSparks) {
      var loops = this.shedRate > 1 ? Math.floor(this.shedRate) : (Math.random() < this.shedRate ? 1 : 0);
      for (var s = 0; s < loops; s++) {
        if (microSparks.length >= CONFIG.maxSparks) break;
        var spread = this.renderStyle === 'brocadeArm' ? 0.65 : 0.42;
        microSparks.push(new MicroSpark({
          x: this.x + rand(-2.2, 2.2),
          y: this.y + rand(-2.2, 2.2),
          vx: this.vx * 0.12 + rand(-spread, spread),
          vy: this.vy * 0.12 + rand(-spread * 0.4, spread + 0.2),
          color: pick(this.shedColors),
          size: rand(0.7, 1.45),
          drag: 0.945,
          gravity: this.shedGravity,
          maxAge: rand(0.6, 1.45),
          twinkle: true
        }));
      }
    }
    if (this.maxTrail > 1) ringPush(this.ring, this.x, this.y);
  };

  // 分段合批绘制一条尾迹：将 20~30 段折线合并为 3~4 段连续折线
  function strokeTrailSegments(c, ring, offset, drawLen, color, alphaBase, widthBase, widthMul, alphaMul) {
    if (drawLen < 2) return;
    var max = ring.max;
    var buf = ring.buf;
    var start = (ring.head + ring.count - offset - drawLen) % max;
    if (start < 0) start += max;
    var segs = drawLen <= 6 ? 2 : (drawLen <= 16 ? 3 : 4);
    c.strokeStyle = color;
    for (var s = 0; s < segs; s++) {
      var i0 = Math.floor((s * (drawLen - 1)) / segs);
      var i1 = Math.floor(((s + 1) * (drawLen - 1)) / segs);
      if (i1 <= i0) continue;
      var tMid = ((i0 + i1) * 0.5) / (drawLen - 1);
      var segA = alphaBase * tMid * tMid * alphaMul;
      if (segA <= 0.01) continue;
      c.globalAlpha = segA;
      c.lineWidth = Math.max(0.4, widthBase * widthMul * tMid);
      c.beginPath();
      var p0 = (start + i0) % max;
      c.moveTo(buf[p0 * 2], buf[p0 * 2 + 1]);
      for (var k = i0 + 1; k <= i1; k++) {
        var pk = (start + k) % max;
        c.lineTo(buf[pk * 2], buf[pk * 2 + 1]);
      }
      c.stroke();
    }
  }

  StarParticle.prototype.draw = function (c) {
    if (this.x < -40 || this.x > width + 40 || this.y < -40 || this.y > height + 40) return;
    var p = clamp(this.age / this.maxAge, 0, 1);
    var a = p < 0.52 ? 1 : Math.pow(clamp(1 - (p - 0.52) / 0.48, 0, 1), 1.85);
    a *= this.depthAlpha;
    if (this.strobe) {
      var wave = Math.sin(this.age * this.strobeSpeed + this.strobePhase);
      a *= wave > -0.1 ? (0.45 + 0.55 * Math.max(0, wave)) : 0.06;
    } else if (this.glitter && p > 0.35) {
      a *= 0.45 + 0.55 * (0.5 + 0.5 * Math.sin(this.age * 20 + this.strobePhase));
    }
    if (a <= 0.012) return;
    var len = this.ring.count;
    var shrinkStart = this.renderStyle === 'emeraldPearl' ? 0.30 : 0.62;
    var drawLen = len;
    if (p > shrinkStart) {
      var curMax = Math.max(2, Math.floor(this.maxTrail * clamp(1 - (p - shrinkStart) / (1 - shrinkStart), 0, 1)));
      if (drawLen > curMax) drawLen = curMax;
    }
    c.lineCap = 'round';

    if (this.renderStyle === 'palmFrond') {
      strokeTrailSegments(c, this.ring, 0, drawLen, '#FF2A00', a, this.size * 3.8, 1.0, 0.45);
      strokeTrailSegments(c, this.ring, 0, drawLen, '#FF6D1A', a, this.size * 2.1, 1.0, 0.82);
      strokeTrailSegments(c, this.ring, 0, drawLen, '#FFF6D6', a, this.size * 0.88, 1.0, 0.96);
      drawGlow(c, 'orange', this.x, this.y, this.size * 3.2, a * 0.85);
      return;
    }
    if (this.renderStyle === 'crimsonSpike') {
      strokeTrailSegments(c, this.ring, 0, drawLen, '#E5123D', a, this.size * 2.6, 1.0, 0.65);
      strokeTrailSegments(c, this.ring, 0, drawLen, '#FFF5F7', a, this.size * 1.05, 1.0, 0.98);
      drawGlow(c, 'crimson', this.x, this.y, this.size * 3.4, a * 0.9);
      return;
    }
    if (this.renderStyle === 'brocadeArm') {
      strokeTrailSegments(c, this.ring, 0, drawLen, this.tailColor, a, this.size * 2.8, 1.0, 0.55);
      strokeTrailSegments(c, this.ring, 0, drawLen, this.tipColor, a, this.size * 1.2, 1.0, 0.92);
      drawGlow(c, 'gold', this.x, this.y, this.size * 2.8, a * 0.85);
      return;
    }
    if (this.renderStyle === 'emeraldPearl') {
      var trailFade = clamp(1 - p / 0.52, 0, 1);
      if (trailFade > 0.02) {
        strokeTrailSegments(c, this.ring, 0, drawLen, this.tailColor, a * trailFade, this.size * 0.72, 1.0, 0.82);
      }
      var pearlTwinkle = p > 0.32 ? (0.72 + 0.28 * Math.sin(this.age * 16 + this.strobePhase)) : 1.0;
      drawGlow(c, 'emerald', this.x, this.y, this.size * 3.8, a * pearlTwinkle);
      return;
    }
    if (this.renderStyle === 'needle') {
      var split = Math.max(1, Math.floor(drawLen * 0.6));
      strokeTrailSegments(c, this.ring, drawLen - split, split, this.tailColor, a, this.size * 0.9, 1.0, 0.92);
      if (drawLen - split >= 2) {
        strokeTrailSegments(c, this.ring, 0, drawLen - split, this.tipColor, a, this.size * 1.1, 1.0, 0.92);
      }
      drawGlow(c, 'cyan', this.x, this.y, this.size * 2.5, a * 0.85);
      return;
    }
    strokeTrailSegments(c, this.ring, 0, drawLen, this.tailColor, a, this.size * 0.95, 1.0, 0.88);
    drawGlow(c, this.glowKey, this.x, this.y, this.size * 2.4, a * 0.85);
  };
  StarParticle.prototype.isDead = function () { return this.age >= this.maxAge; };

  function BarrageComet(opts) {
    this.x = opts.x;
    this.y = opts.y;
    this.vx = opts.vx;
    this.vy = opts.vy;
    this.mode = opts.mode;
    this.age = 0;
    this.maxAge = opts.maxAge || rand(0.95, 1.45);
    this.maxTrail = opts.mode === 'silver' ? 26 : 30;
    this.ring = initRing(this.maxTrail, this.x, this.y);
    this.size = opts.size || (opts.mode === 'silver' ? 3.2 : 2.3);
  }
  BarrageComet.prototype.update = function (dt) {
    this.age += dt;
    var tick = dt * 60;
    this.vx *= Math.pow(0.988, tick);
    this.vy *= Math.pow(0.988, tick);
    this.vy += 0.065 * tick;
    this.x += this.vx * tick;
    this.y += this.vy * tick;
    ringPush(this.ring, this.x, this.y);
    if (microSparks.length < CONFIG.maxSparks) {
      var count = this.mode === 'silver' ? 4 : 3;
      var isSilver = this.mode === 'silver';
      for (var k = 0; k < count; k++) {
        if (microSparks.length >= CONFIG.maxSparks) break;
        microSparks.push(new MicroSpark({
          x: this.x + rand(-4, 4),
          y: this.y + rand(-3, 3),
          vx: this.vx * 0.08 + rand(-0.65, 0.65),
          vy: this.vy * 0.08 + rand(-0.2, 0.55),
          color: isSilver ? pick(['#FFFFFF', '#E1F5FE', '#B3E5FC']) : pick(['#FFE082', '#FFB300', '#FFF8E1', '#D49B38']),
          glowKey: isSilver && Math.random() < 0.25 ? 'white' : null,
          size: isSilver ? rand(0.95, 1.9) : rand(0.75, 1.45),
          drag: 0.96,
          gravity: isSilver ? 0.022 : 0.032,
          maxAge: rand(1.1, 2.2),
          twinkle: true
        }));
      }
    }
    if (this.mode === 'silver' && this.age > this.maxAge * 0.55 && Math.random() < 0.08 && microSparks.length < CONFIG.maxSparks) {
      microSparks.push(new MicroSpark({
        x: this.x + rand(-16, 16),
        y: this.y + rand(-16, 16),
        vx: rand(-0.5, 0.5),
        vy: rand(-0.5, 0.5),
        color: '#FF2E93',
        glowKey: 'ruby',
        size: rand(1.4, 2.2),
        drag: 0.95,
        gravity: 0.015,
        maxAge: rand(1.6, 2.6),
        twinkle: true
      }));
    }
  };
  BarrageComet.prototype.draw = function (c) {
    if (this.x < -60 || this.x > width + 60 || this.y < -60 || this.y > height + 60) return;
    var p = clamp(this.age / this.maxAge, 0, 1);
    var a = p < 0.65 ? 1 : Math.pow(1 - (p - 0.65) / 0.35, 1.6);
    if (a <= 0.01) return;
    var isSilver = this.mode === 'silver';
    c.lineCap = 'round';
    strokeTrailSegments(c, this.ring, 0, this.ring.count, isSilver ? '#E1F5FE' : '#FFD54F', a, this.size * (isSilver ? 2.4 : 1.8), 1.0, isSilver ? 0.72 : 0.65);
    strokeTrailSegments(c, this.ring, 0, this.ring.count, '#FFFFFF', a, this.size * 0.85, 1.0, 0.95);
    drawGlow(c, isSilver ? 'white' : 'gold', this.x, this.y, this.size * 4.5, a);
  };
  BarrageComet.prototype.isDead = function () { return this.age >= this.maxAge; };

  function TextSpark(x, y, tx, ty, color) {
    this.x = x;
    this.y = y;
    this.tx = tx;
    this.ty = ty;
    this.color = color;
    this.size = rand(1.2, 2.2);
    this.age = 0;
    this.maxAge = rand(3.6, 5.2) * CONFIG.hangTime;
    this.phase = rand(0, Math.PI * 2);
    this.driftX = rand(-0.08, 0.08);
  }
  TextSpark.prototype.update = function (dt) {
    this.age += dt;
    var tick = dt * 60;
    if (this.age < 0.35) {
      this.x += (this.tx - this.x) * 0.22 * tick;
      this.y += (this.ty - this.y) * 0.22 * tick;
    } else {
      this.x += this.driftX * tick;
      this.y += 0.16 * tick;
    }
  };
  TextSpark.prototype.draw = function (c) {
    if (this.x < -20 || this.x > width + 20 || this.y < -20 || this.y > height + 20) return;
    var p = clamp(this.age / this.maxAge, 0, 1);
    var fade = p < 0.55 ? 1 : Math.pow(1 - (p - 0.55) / 0.45, 1.8);
    var twinkle = 0.55 + 0.45 * Math.sin(this.age * 22 + this.phase);
    var a = fade * twinkle;
    if (a <= 0.015) return;
    drawGlow(c, 'gold', this.x, this.y, this.size * 2.6, a * 0.78);
    drawDotSprite(c, this.color, this.x, this.y, this.size * 1.2, a);
  };
  TextSpark.prototype.isDead = function () { return this.age >= this.maxAge; };

  function Rocket(startX, startY, targetX, targetY, type, sizeScale, colorHint) {
    this.startX = startX;
    this.startY = startY;
    this.targetX = targetX;
    this.targetY = targetY;
    this.type = type;
    this.sizeScale = sizeScale;
    this.colorHint = colorHint;
    this.isPalmTrunk = (type === 'redPalm');
    var bend = rand(-28, 28) * CONFIG.jitterIntensity;
    this.ctrlX = (startX + targetX) * 0.5 + bend;
    this.ctrlY = (startY + targetY) * 0.5 - rand(8, 28);
    this.x = startX;
    this.y = startY;
    this.age = 0;
    var dist = Math.hypot(targetX - startX, targetY - startY);
    this.duration = clamp(0.30 + (dist / Math.max(height, 600)) * 0.28, 0.32, 0.58) / CONFIG.ascentSpeed;
    this.maxTrail = this.isPalmTrunk ? 24 : 16;
    this.ring = initRing(this.maxTrail, startX, startY);
    this.exploded = false;
  }
  Rocket.prototype.update = function (dt) {
    this.age += dt;
    var rawT = clamp(this.age / this.duration, 0, 1);
    var t = 1 - Math.pow(1 - rawT, 1.65);
    var inv = 1 - t;
    this.x = inv * inv * this.startX + 2 * inv * t * this.ctrlX + t * t * this.targetX;
    this.y = inv * inv * this.startY + 2 * inv * t * this.ctrlY + t * t * this.targetY;
    ringPush(this.ring, this.x, this.y);
    if (this.isPalmTrunk && microSparks.length < CONFIG.maxSparks) {
      for (var k = 0; k < 3; k++) {
        if (microSparks.length >= CONFIG.maxSparks) break;
        microSparks.push(new MicroSpark({
          x: this.x + rand(-2.8, 2.8),
          y: this.y + rand(-2.0, 2.0),
          vx: rand(-0.22, 0.22),
          vy: rand(0.05, 0.28),
          color: pick(['#FFF8E1', '#FFE082', '#FFCA28', '#FFFFFF']),
          size: rand(1.0, 2.1) * clamp(this.sizeScale, 0.7, 1.3),
          drag: 0.96,
          gravity: 0.012,
          maxAge: rand(1.5, 2.1),
          twinkle: true
        }));
      }
    }
    if (rawT >= 1) this.exploded = true;
  };
  Rocket.prototype.draw = function (c) {
    if (this.x < -40 || this.x > width + 40 || this.y < -40 || this.y > height + 40) return;
    var len = this.ring.count;
    if (len < 2) return;
    c.lineCap = 'round';
    var s = clamp(this.sizeScale, 0.65, 1.35);
    var widthMult = this.isPalmTrunk ? 2.4 : 1.0;
    strokeTrailSegments(c, this.ring, 0, len, this.isPalmTrunk ? '#FFF3C4' : this.colorHint, 1.0, 1.75 * widthMult * s, 1.0, 0.88);
    drawGlow(c, this.isPalmTrunk ? 'gold' : 'white', this.x, this.y, (this.isPalmTrunk ? 7.5 : 5.0) * s, 0.95);
  };

  function DetonationFlash(x, y, glowKey, radius, maxAge, peakAlpha) {
    this.x = x;
    this.y = y;
    this.glowKey = glowKey;
    this.radius = radius;
    this.age = 0;
    this.maxAge = maxAge === undefined ? 0.22 : maxAge;
    this.peakAlpha = peakAlpha === undefined ? 0.55 : peakAlpha;
  }
  DetonationFlash.prototype.update = function (dt) { this.age += dt; };
  DetonationFlash.prototype.draw = function (c) {
    var t = clamp(this.age / this.maxAge, 0, 1);
    var a = Math.pow(1 - t, 1.7) * this.peakAlpha;
    if (a <= 0.008) return;
    var r = this.radius * (0.45 + t * 0.95);
    drawGlow(c, this.glowKey, this.x, this.y, r, a);
  };
  DetonationFlash.prototype.isDead = function () { return this.age >= this.maxAge; };

  function getBaseScale(sizeScale) {
    if (sizeScale === undefined) sizeScale = 1.0;
    var vf = width < 640 ? 0.68 : (width < 1024 ? 0.86 : 1.0);
    return vf * sizeScale;
  }

  function getDensityFactor() {
    var load = particles.length / CONFIG.maxParticles;
    if (load > 0.78) return 0.58;
    if (load > 0.55) return 0.76;
    return 1.0;
  }

  // ==================== 15 种礼花形态引爆算法 ====================

  function burstKamuroWillow(x, y, sizeScale) {
    if (sizeScale === undefined) sizeScale = 1.0;
    var s = getBaseScale(sizeScale);
    flashes.push(new DetonationFlash(x, y, 'gold', 95 * s, 0.28, 0.55));
    var count = Math.floor(rand(180, 230) * getDensityFactor());
    var baseSpeed = rand(8.6, 10.6) * s;
    var dirs = generateFullSphere3D(count, 0.05);
    for (var i = 0; i < count; i++) {
      if (particles.length >= CONFIG.maxParticles) break;
      var d = dirs[i];
      var speed = baseSpeed * (1 + rand(-0.10, 0.10));
      var depthFactor = 0.52 + 0.48 * ((d.z + 1) * 0.5);
      particles.push(new StarParticle({
        x: x, y: y, vx: d.x * speed, vy: d.y * speed,
        tailColor: Math.random() < 0.55 ? '#E6B85C' : '#CFA049',
        tipColor: '#FFFDE7',
        glowKey: Math.random() < 0.4 ? 'white' : 'gold',
        size: rand(1.15, 1.65) * clamp(s, 0.65, 1.45),
        drag: 0.954, gravity: rand(0.068, 0.088),
        maxAge: rand(5.0, 6.6), maxTrail: 30,
        depthAlpha: depthFactor, glitter: true
      }));
    }
  }

  function burstCrimsonSpike(x, y, sizeScale) {
    if (sizeScale === undefined) sizeScale = 1.0;
    var s = getBaseScale(sizeScale);
    flashes.push(new DetonationFlash(x, y, 'crimson', 120 * s, 1.6 * CONFIG.hangTime, 0.36));
    flashes.push(new DetonationFlash(x, y, 'white', 65 * s, 0.22, 0.55));
    var count = Math.floor(rand(34, 50));
    var baseSpeed = rand(10.5, 13.0) * s;
    var dirs = generateFullSphere3D(count, 0.08);
    for (var i = 0; i < count; i++) {
      if (particles.length >= CONFIG.maxParticles) break;
      var d = dirs[i];
      var speed = baseSpeed * (1 + rand(-0.18, 0.16));
      var depthFactor = 0.60 + 0.40 * ((d.z + 1) * 0.5);
      particles.push(new StarParticle({
        x: x, y: y, vx: d.x * speed, vy: d.y * speed,
        renderStyle: 'crimsonSpike',
        size: rand(1.55, 2.2) * clamp(s, 0.65, 1.4),
        drag: 0.946, gravity: 0.016,
        maxAge: rand(3.5, 4.8), maxTrail: 26, depthAlpha: depthFactor
      }));
    }
    var sparkCount = Math.floor(rand(55, 80));
    for (var k = 0; k < sparkCount; k++) {
      if (microSparks.length >= CONFIG.maxSparks) break;
      var ang = rand(0, Math.PI * 2);
      var spd = rand(0.6, 3.4) * s;
      microSparks.push(new MicroSpark({
        x: x + rand(-8, 8), y: y + rand(-8, 8),
        vx: Math.cos(ang) * spd, vy: Math.sin(ang) * spd,
        color: Math.random() < 0.55 ? '#FF4D6D' : '#FFF0F3',
        glowKey: Math.random() < 0.35 ? 'crimson' : null,
        size: rand(0.85, 1.65), drag: 0.93, gravity: 0.018,
        maxAge: rand(2.2, 3.6), twinkle: true
      }));
    }
  }

  function burstGoldenBrocade(x, y, sizeScale) {
    if (sizeScale === undefined) sizeScale = 1.0;
    var s = getBaseScale(sizeScale);
    flashes.push(new DetonationFlash(x, y, 'white', 85 * s, 0.25, 0.72));
    flashes.push(new DetonationFlash(x, y, 'gold', 135 * s, 1.5 * CONFIG.hangTime, 0.34));
    var count = Math.floor(rand(95, 130) * getDensityFactor());
    var baseSpeed = rand(9.0, 12.2) * s;
    var dirs = generateFullSphere3D(count, 0.12);
    for (var i = 0; i < count; i++) {
      if (particles.length >= CONFIG.maxParticles) break;
      var d = dirs[i];
      var speed = baseSpeed * rand(0.45, 1.25);
      var depthFactor = 0.55 + 0.45 * ((d.z + 1) * 0.5);
      particles.push(new StarParticle({
        x: x, y: y, vx: d.x * speed, vy: d.y * speed,
        tailColor: pick(['#FFD54F', '#FFB300', '#FFE082']),
        tipColor: '#FFFDE7', glowKey: 'gold',
        size: rand(1.25, 1.9) * clamp(s, 0.65, 1.4),
        drag: 0.946, gravity: 0.036,
        maxAge: rand(4.2, 5.8), maxTrail: 22, depthAlpha: depthFactor,
        shedRate: 0.9, shedColors: ['#FFE082', '#FFB300', '#FFF8E1'],
        subBurst: Math.random() < 0.12 ? 'miniGoldChrys' : null,
        subBurstAt: rand(0.22, 0.34)
      }));
    }
    var orbCount = Math.floor(rand(24, 36));
    var orbDirs = generateFullSphere3D(orbCount, 0.14);
    for (var j = 0; j < orbCount; j++) {
      if (microSparks.length >= CONFIG.maxSparks) break;
      var od = orbDirs[j];
      var spd = rand(2.5, 7.2) * s;
      microSparks.push(new MicroSpark({
        x: x, y: y, vx: od.x * spd, vy: od.y * spd,
        color: '#FFFDE7', glowKey: 'gold',
        size: rand(2.0, 3.2) * clamp(s, 0.7, 1.35),
        drag: 0.935, gravity: 0.022,
        maxAge: rand(2.6, 4.2), twinkle: true, twinkleSpeed: 18
      }));
    }
  }

  function burstSilverCoreGoldChrys(x, y, sizeScale) {
    if (sizeScale === undefined) sizeScale = 1.0;
    var s = getBaseScale(sizeScale);
    flashes.push(new DetonationFlash(x, y, 'white', 88 * s, 0.24, 0.65));
    var outerCount = Math.floor(rand(155, 200) * getDensityFactor());
    var baseSpeed = rand(9.4, 11.6) * s;
    var dirs = generateFullSphere3D(outerCount, 0.045);
    for (var i = 0; i < outerCount; i++) {
      if (particles.length >= CONFIG.maxParticles) break;
      var d = dirs[i];
      var speed = baseSpeed * (1 + rand(-0.08, 0.08));
      var depthFactor = 0.52 + 0.48 * ((d.z + 1) * 0.5);
      particles.push(new StarParticle({
        x: x, y: y, vx: d.x * speed, vy: d.y * speed,
        tailColor: '#FFE099', tipColor: '#FFFDF5', glowKey: 'gold',
        size: rand(1.2, 1.7) * clamp(s, 0.65, 1.4),
        drag: 0.946, gravity: 0.022,
        maxAge: rand(4.0, 5.4), maxTrail: 24, depthAlpha: depthFactor,
        shedRate: 0.22, shedColors: ['#FFE082', '#D4A54A']
      }));
    }
    var coreCount = Math.floor(rand(65, 90) * getDensityFactor());
    var coreDirs = generateFullSphere3D(coreCount, 0.08);
    var coreSpeed = baseSpeed * 0.42;
    for (var j = 0; j < coreCount; j++) {
      if (particles.length >= CONFIG.maxParticles) break;
      var cd = coreDirs[j];
      var cs = coreSpeed * rand(0.65, 1.1);
      particles.push(new StarParticle({
        x: x, y: y, vx: cd.x * cs, vy: cd.y * cs,
        tailColor: '#E3F2FD', tipColor: '#FFFFFF', glowKey: 'white',
        size: rand(1.3, 1.9) * clamp(s, 0.65, 1.35),
        drag: 0.932, gravity: 0.018,
        maxAge: rand(3.4, 4.8), maxTrail: 7, depthAlpha: 0.96,
        strobe: true, strobeSpeed: rand(18, 28)
      }));
    }
  }

  function burstSparseGoldenComet(x, y, sizeScale) {
    if (sizeScale === undefined) sizeScale = 1.0;
    var s = getBaseScale(sizeScale);
    flashes.push(new DetonationFlash(x, y, 'gold', 70 * s, 0.20, 0.50));
    var count = Math.floor(rand(18, 28));
    var baseSpeed = rand(12.2, 15.2) * s;
    var dirs = generateFullSphere3D(count, 0.14);
    for (var i = 0; i < count; i++) {
      if (particles.length >= CONFIG.maxParticles) break;
      var d = dirs[i];
      var speed = baseSpeed * rand(0.55, 1.32);
      particles.push(new StarParticle({
        x: x, y: y, vx: d.x * speed, vy: d.y * speed,
        renderStyle: 'brocadeArm', tailColor: '#D9932B', tipColor: '#FFFDE7',
        size: rand(1.6, 2.3) * clamp(s, 0.65, 1.4),
        drag: 0.952, gravity: 0.032,
        maxAge: rand(3.4, 4.6), maxTrail: 24, depthAlpha: 0.95,
        shedRate: 1.5, shedColors: ['#FFE082', '#FFB300', '#FFF8E1']
      }));
    }
  }

  function burstThousandCluster(x, y, sizeScale) {
    if (sizeScale === undefined) sizeScale = 1.0;
    var s = getBaseScale(sizeScale);
    flashes.push(new DetonationFlash(x, y, 'gold', 90 * s, 0.25, 0.5));
    var starSeaCount = Math.floor(rand(70, 105));
    var seaDirs = generateFullSphere3D(starSeaCount, 0.16);
    for (var i = 0; i < starSeaCount; i++) {
      if (microSparks.length >= CONFIG.maxSparks) break;
      var d = seaDirs[i];
      var spd = rand(5.5, 11.5) * s;
      microSparks.push(new MicroSpark({
        x: x, y: y, vx: d.x * spd, vy: d.y * spd,
        color: '#FFFFFF', glowKey: 'white', size: rand(1.0, 1.65),
        drag: 0.915, gravity: 0.008, maxAge: rand(4.2, 6.0),
        twinkle: true, twinkleSpeed: rand(10, 18)
      }));
    }
    var cometCount = Math.floor(rand(6, 10));
    var cDirs = generateFullSphere3D(cometCount, 0.12);
    for (var j = 0; j < cometCount; j++) {
      if (particles.length >= CONFIG.maxParticles) break;
      var cd = cDirs[j];
      var cs = rand(11.0, 14.0) * s;
      particles.push(new StarParticle({
        x: x, y: y, vx: cd.x * cs, vy: cd.y * cs,
        renderStyle: 'brocadeArm', tailColor: '#E69F38', tipColor: '#FFFDE7',
        size: rand(1.6, 2.1) * clamp(s, 0.7, 1.3),
        drag: 0.955, gravity: 0.03, maxAge: rand(3.2, 4.2),
        maxTrail: 20, shedRate: 0.8
      }));
    }
    var clusterCount = Math.floor(rand(26, 40) * getDensityFactor());
    var clDirs = generateFullSphere3D(clusterCount, 0.15);
    schedule(function () {
      for (var k = 0; k < clusterCount; k++) {
        var cld = clDirs[k];
        var dist = rand(18, 92) * s;
        var cx = x + cld.x * dist;
        var cy = y + cld.y * dist;
        flashes.push(new DetonationFlash(cx, cy, 'gold', 18 * s, 0.18, 0.65));
        var petals = Math.floor(rand(7, 11));
        for (var m = 0; m < petals; m++) {
          if (microSparks.length >= CONFIG.maxSparks) break;
          var ang = (Math.PI * 2 * m) / petals + rand(-0.2, 0.2);
          var pspd = rand(0.9, 2.4) * s;
          microSparks.push(new MicroSpark({
            x: cx, y: cy, vx: Math.cos(ang) * pspd, vy: Math.sin(ang) * pspd,
            color: pick(['#FFF8E1', '#FFE082', '#FFB300']),
            glowKey: m % 3 === 0 ? 'gold' : null,
            size: rand(0.9, 1.5), drag: 0.91, gravity: 0.018,
            maxAge: rand(1.6, 2.8), twinkle: true, twinkleSpeed: 28
          }));
        }
      }
    }, 140);
  }

  function burstRubyCoreGoldChrys(x, y, sizeScale) {
    if (sizeScale === undefined) sizeScale = 1.0;
    var s = getBaseScale(sizeScale);
    flashes.push(new DetonationFlash(x, y, 'ruby', 78 * s, 0.24, 0.55));
    var outerCount = Math.floor(rand(145, 185) * getDensityFactor());
    var baseSpeed = rand(9.0, 11.2) * s;
    var dirs = generateFullSphere3D(outerCount, 0.045);
    for (var i = 0; i < outerCount; i++) {
      if (particles.length >= CONFIG.maxParticles) break;
      var d = dirs[i];
      var speed = baseSpeed * (1 + rand(-0.07, 0.07));
      var depthFactor = 0.52 + 0.48 * ((d.z + 1) * 0.5);
      particles.push(new StarParticle({
        x: x, y: y, vx: d.x * speed, vy: d.y * speed,
        tailColor: Math.random() < 0.5 ? '#E6AD4C' : '#FFD180',
        tipColor: '#FFF3E0', glowKey: 'gold',
        size: rand(1.15, 1.6) * clamp(s, 0.65, 1.4),
        drag: 0.948, gravity: 0.036,
        maxAge: rand(4.2, 5.6), maxTrail: 24, depthAlpha: depthFactor
      }));
    }
    var coreCount = Math.floor(rand(70, 95) * getDensityFactor());
    var coreDirs = generateFullSphere3D(coreCount, 0.06);
    var coreSpeed = baseSpeed * 0.46;
    for (var j = 0; j < coreCount; j++) {
      if (particles.length >= CONFIG.maxParticles) break;
      var cd = coreDirs[j];
      var cs = coreSpeed * (1 + rand(-0.08, 0.08));
      particles.push(new StarParticle({
        x: x, y: y, vx: cd.x * cs, vy: cd.y * cs,
        tailColor: '#FF1744', tipColor: '#FF80AB', glowKey: 'ruby',
        size: rand(1.45, 2.0) * clamp(s, 0.65, 1.35),
        drag: 0.935, gravity: 0.020,
        maxAge: rand(3.8, 5.2), maxTrail: 6, depthAlpha: 0.98
      }));
    }
  }

  function burstDandelionGold(x, y, sizeScale) {
    if (sizeScale === undefined) sizeScale = 1.0;
    var s = getBaseScale(sizeScale);
    flashes.push(new DetonationFlash(x, y, 'gold', 105 * s, 0.30, 0.68));
    for (var k = 0; k < 45; k++) {
      if (microSparks.length >= CONFIG.maxSparks) break;
      var ang = rand(0, Math.PI * 2);
      var spd = rand(0.4, 3.2) * s;
      microSparks.push(new MicroSpark({
        x: x, y: y, vx: Math.cos(ang) * spd, vy: Math.sin(ang) * spd,
        color: '#FFFDE7', glowKey: 'gold', size: rand(1.3, 2.4),
        drag: 0.92, gravity: 0.014, maxAge: rand(2.2, 3.6), twinkle: true
      }));
    }
    var count = Math.floor(rand(65, 95) * getDensityFactor());
    var baseSpeed = rand(8.4, 10.6) * s;
    var dirs = generateFullSphere3D(count, 0.05);
    for (var i = 0; i < count; i++) {
      if (particles.length >= CONFIG.maxParticles) break;
      var d = dirs[i];
      var speed = baseSpeed * (1 + rand(-0.08, 0.08));
      var depthFactor = 0.55 + 0.45 * ((d.z + 1) * 0.5);
      particles.push(new StarParticle({
        x: x, y: y, vx: d.x * speed, vy: d.y * speed,
        tailColor: '#E5A93C', tipColor: '#FFFDE7', glowKey: 'gold',
        size: rand(1.15, 1.6) * clamp(s, 0.65, 1.35),
        drag: 0.942, gravity: 0.026,
        maxAge: rand(4.0, 5.2), maxTrail: 20, depthAlpha: depthFactor,
        subBurst: 'dandelion', subBurstAt: rand(0.20, 0.25)
      }));
    }
  }

  function launchGoldCometBarrage(centerX) {
    if (centerX === undefined) centerX = width * 0.5;
    var count = Math.floor(rand(10, 19));
    var span = Math.min(width * 0.78, 760);
    var startLeft = clamp(centerX - span * 0.5, width * 0.08, width * 0.4);
    for (var i = 0; i < count; i++) {
      (function (idx) {
        var delay = idx * rand(28, 75);
        schedule(function () {
          var frac = count > 1 ? idx / (count - 1) : 0.5;
          var sx = startLeft + span * frac + rand(-18, 18);
          var sy = height + 6;
          var angle = -Math.PI / 2 + (frac - 0.5) * 0.55 + rand(-0.22, 0.22);
          var speed = rand(14.5, 19.5) * (height / 820);
          barrageComets.push(new BarrageComet({
            x: sx, y: sy, vx: Math.cos(angle) * speed, vy: Math.sin(angle) * speed,
            mode: 'gold', maxAge: rand(1.0, 1.45), size: rand(2.0, 2.7)
          }));
        }, delay);
      })(i);
    }
  }

  function launchSilverCometSalvo(centerX) {
    if (centerX === undefined) centerX = width * 0.5;
    var count = Math.floor(rand(8, 15));
    flashes.push(new DetonationFlash(centerX, height - 12, 'orange', 140 * getBaseScale(1), 0.75, 0.75));
    for (var k = 0; k < 55; k++) {
      if (microSparks.length >= CONFIG.maxSparks) break;
      microSparks.push(new MicroSpark({
        x: centerX + rand(-40, 40), y: height - rand(0, 18),
        vx: rand(-2.2, 2.2), vy: rand(-8.5, -2.5),
        color: pick(['#FF6D1A', '#FFB300', '#FFF3C4']), glowKey: 'orange',
        size: rand(1.5, 3.0), drag: 0.95, gravity: 0.08,
        maxAge: rand(0.7, 1.3), twinkle: true
      }));
    }
    for (var i = 0; i < count; i++) {
      (function (idx) {
        var delay = rand(0, 180);
        schedule(function () {
          var side = idx % 2 === 0 ? -1 : 1;
          var spread = rand(0.14, 0.44);
          var angle = -Math.PI / 2 + side * spread;
          var speed = rand(15.5, 20.5) * (height / 820);
          barrageComets.push(new BarrageComet({
            x: centerX + side * rand(8, 42), y: height + 4,
            vx: Math.cos(angle) * speed, vy: Math.sin(angle) * speed,
            mode: 'silver', maxAge: rand(0.95, 1.35), size: rand(2.8, 3.8)
          }));
        }, delay);
      })(i);
    }
  }

  function burstCyanNeedleChrys(x, y, sizeScale) {
    if (sizeScale === undefined) sizeScale = 1.0;
    var s = getBaseScale(sizeScale);
    flashes.push(new DetonationFlash(x, y, 'cyan', 105 * s, 1.8 * CONFIG.hangTime, 0.22));
    flashes.push(new DetonationFlash(x, y, 'white', 65 * s, 0.2, 0.5));
    var outerCount = Math.floor(rand(120, 155) * getDensityFactor());
    var baseSpeed = rand(9.5, 11.8) * s;
    var dirs = generateFullSphere3D(outerCount, 0.045);
    for (var i = 0; i < outerCount; i++) {
      if (particles.length >= CONFIG.maxParticles) break;
      var d = dirs[i];
      var speed = baseSpeed * (1 + rand(-0.08, 0.08));
      var depthFactor = 0.52 + 0.48 * ((d.z + 1) * 0.5);
      particles.push(new StarParticle({
        x: x, y: y, vx: d.x * speed, vy: d.y * speed,
        renderStyle: 'needle', tailColor: '#FFE29A',
        tipColor: Math.random() < 0.55 ? '#F2FDFF' : '#80DEEA',
        size: rand(1.15, 1.65) * clamp(s, 0.65, 1.4),
        drag: 0.944, gravity: 0.016,
        maxAge: rand(3.9, 5.2), maxTrail: 24, depthAlpha: depthFactor
      }));
    }
    var coreCount = Math.floor(rand(70, 95) * getDensityFactor());
    var coreDirs = generateFullSphere3D(coreCount, 0.10);
    var coreSpeed = baseSpeed * 0.36;
    for (var j = 0; j < coreCount; j++) {
      if (particles.length >= CONFIG.maxParticles) break;
      var cd = coreDirs[j];
      var cs = coreSpeed * rand(0.45, 1.15);
      particles.push(new StarParticle({
        x: x, y: y, vx: cd.x * cs, vy: cd.y * cs,
        tailColor: pick(['#00E5FF', '#26C6DA', '#80DEEA']),
        tipColor: '#E0FFFF', glowKey: 'cyan',
        size: rand(1.1, 1.7) * clamp(s, 0.65, 1.35),
        drag: 0.925, gravity: 0.014,
        maxAge: rand(3.8, 5.4), maxTrail: 5,
        strobe: true, strobeSpeed: rand(16, 26)
      }));
    }
  }

  function burstRedPalm(x, y, sizeScale) {
    if (sizeScale === undefined) sizeScale = 1.0;
    var s = getBaseScale(sizeScale);
    flashes.push(new DetonationFlash(x, y, 'orange', 90 * s, 0.24, 0.55));
    var armCount = Math.floor(rand(14, 19));
    var baseSpeed = rand(8.8, 11.2) * s;
    var dirs = generateFullSphere3D(armCount, 0.10);
    for (var i = 0; i < armCount; i++) {
      if (particles.length >= CONFIG.maxParticles) break;
      var d = dirs[i];
      var speed = baseSpeed * (1 + rand(-0.14, 0.14));
      particles.push(new StarParticle({
        x: x, y: y, vx: d.x * speed, vy: d.y * speed,
        renderStyle: 'palmFrond',
        size: rand(2.1, 2.8) * clamp(s, 0.65, 1.35),
        drag: 0.952, gravity: rand(0.068, 0.085),
        maxAge: rand(3.8, 5.0), maxTrail: 26,
        shedRate: 0.85, shedGravity: 0.04,
        shedColors: ['#FF5E1A', '#FFB300', '#FFE082', '#FF2A00']
      }));
    }
  }

  function burstCracklePalm(x, y, sizeScale) {
    if (sizeScale === undefined) sizeScale = 1.0;
    var s = getBaseScale(sizeScale);
    flashes.push(new DetonationFlash(x, y, 'gold', 85 * s, 0.22, 0.52));
    var armCount = Math.floor(rand(14, 21));
    var baseSpeed = rand(9.6, 12.0) * s;
    var dirs = generateFullSphere3D(armCount, 0.09);
    for (var i = 0; i < armCount; i++) {
      if (particles.length >= CONFIG.maxParticles) break;
      var d = dirs[i];
      var speed = baseSpeed * (1 + rand(-0.14, 0.14));
      particles.push(new StarParticle({
        x: x, y: y, vx: d.x * speed, vy: d.y * speed,
        renderStyle: 'brocadeArm', tailColor: '#C97820', tipColor: '#FFB84D',
        size: rand(1.85, 2.45) * clamp(s, 0.65, 1.35),
        drag: 0.948, gravity: rand(0.052, 0.068),
        maxAge: rand(4.2, 5.5), maxTrail: 28,
        shedRate: 1.2, shedColors: ['#FFB84D', '#FFD88A', '#C97820'],
        subBurst: 'brocadeCrackle', subBurstAt: rand(0.18, 0.28)
      }));
    }
    var ringCount = Math.floor(rand(52, 72) * getDensityFactor());
    var ringDirs = generateFullSphere3D(ringCount, 0.07);
    var ringSpeed = baseSpeed * 0.44;
    for (var j = 0; j < ringCount; j++) {
      if (particles.length >= CONFIG.maxParticles) break;
      var rd = ringDirs[j];
      var rs = ringSpeed * (1 + rand(-0.12, 0.12));
      particles.push(new StarParticle({
        x: x, y: y, vx: rd.x * rs, vy: rd.y * rs,
        tailColor: pick(['#9C7CFF', '#7C4DFF', '#C5E1A5']),
        tipColor: '#F3EEFF', glowKey: 'violet',
        size: rand(1.1, 1.55) * clamp(s, 0.65, 1.35),
        drag: 0.935, gravity: 0.025,
        maxAge: rand(2.8, 3.8), maxTrail: 11
      }));
    }
  }

  function burstEmeraldTipChrys(x, y, sizeScale) {
    if (sizeScale === undefined) sizeScale = 1.0;
    var s = getBaseScale(sizeScale);
    flashes.push(new DetonationFlash(x, y, 'emerald', 78 * s, 0.22, 0.48));
    var outerCount = Math.floor(rand(115, 145) * getDensityFactor());
    var baseSpeed = rand(8.8, 11.2) * s;
    var dirs = generateFullSphere3D(outerCount, 0.055);
    for (var i = 0; i < outerCount; i++) {
      if (particles.length >= CONFIG.maxParticles) break;
      var d = dirs[i];
      var speed = baseSpeed * (1 + rand(-0.10, 0.10));
      var depthFactor = 0.52 + 0.48 * ((d.z + 1) * 0.5);
      particles.push(new StarParticle({
        x: x, y: y, vx: d.x * speed, vy: d.y * speed,
        renderStyle: 'emeraldPearl',
        tailColor: Math.random() < 0.5 ? '#FFE2A3' : '#FFF0C8',
        size: rand(1.3, 1.8) * clamp(s, 0.65, 1.35),
        drag: 0.942, gravity: 0.024,
        maxAge: rand(4.6, 6.2), maxTrail: 18, depthAlpha: depthFactor
      }));
    }
    var rubyCount = Math.floor(rand(24, 36));
    var rubyDirs = generateFullSphere3D(rubyCount, 0.10);
    var rubySpeed = baseSpeed * 0.42;
    for (var j = 0; j < rubyCount; j++) {
      if (particles.length >= CONFIG.maxParticles) break;
      var rd = rubyDirs[j];
      var rs = rubySpeed * rand(0.6, 1.15);
      particles.push(new StarParticle({
        x: x, y: y, vx: rd.x * rs, vy: rd.y * rs,
        tailColor: '#FF2E7E', tipColor: '#FFD6E8', glowKey: 'ruby',
        size: rand(1.25, 1.75) * clamp(s, 0.65, 1.3),
        drag: 0.935, gravity: 0.022,
        maxAge: rand(3.8, 5.0), maxTrail: 6,
        strobe: true, strobeSpeed: rand(14, 22)
      }));
    }
  }

  // 缓存文字采样点云（按文字 + 字号断点缓存相对坐标 Float32Array）
  function sampleTextCloud(cleanText, fontSize) {
    var key = cleanText + '|' + fontSize;
    var cached = TEXT_CLOUD_CACHE[key];
    if (cached) return cached;
    var off = document.createElement('canvas');
    var octx = off.getContext('2d');
    off.width = Math.max(260, Math.floor(fontSize * cleanText.length * 0.95));
    off.height = Math.floor(fontSize * 1.6);
    octx.clearRect(0, 0, off.width, off.height);
    octx.font = '700 ' + fontSize + 'px Inter, sans-serif';
    octx.textAlign = 'center';
    octx.textBaseline = 'middle';
    octx.fillStyle = '#FFFFFF';
    octx.fillText(cleanText, off.width / 2, off.height / 2);
    var imgData = octx.getImageData(0, 0, off.width, off.height).data;
    var step = fontSize < 80 ? 4 : 5;
    var pts = [];
    var cx = off.width / 2;
    var cy = off.height / 2;
    for (var py = 0; py < off.height; py += step) {
      for (var px = 0; px < off.width; px += step) {
        if (imgData[(py * off.width + px) * 4 + 3] > 128) {
          pts.push(px - cx, py - cy);
        }
      }
    }
    var arr = new Float32Array(pts);
    TEXT_CLOUD_CACHE[key] = arr;
    return arr;
  }

  function burstGoldText(x, y, textStr) {
    var cleanText = (textStr || '2027').trim() || '2027';
    flashes.push(new DetonationFlash(x, y, 'gold', 95 * getBaseScale(1), 0.25, 0.50));
    var fontSize = Math.floor((width < 640 ? 64 : 94) * (cleanText.length > 4 ? 0.72 : 1));
    var pts = sampleTextCloud(cleanText, fontSize);
    var tilt = rand(-0.11, 0.11);
    var cosT = Math.cos(tilt), sinT = Math.sin(tilt);
    var goldPalette = ['#FFF8E1', '#FFE082', '#FFD54F', '#FFB300'];
    for (var i = 0; i < pts.length; i += 2) {
      var dx = pts[i];
      var dy = pts[i + 1];
      var rx = dx * cosT - dy * sinT;
      var ry = dx * sinT + dy * cosT;
      textParticles.push(new TextSpark(x, y, x + rx, y + ry, pick(goldPalette)));
    }
  }

  var AERIAL_SHELL_POOL = [
    'kamuroWillow', 'crimsonSpike', 'goldenBrocadeBurst', 'silverCoreGoldChrys',
    'sparseGoldenComet', 'thousandCluster', 'rubyCoreGoldChrys', 'dandelionGold',
    'cyanNeedleChrys', 'redPalm', 'cracklePalm', 'emeraldTipChrys'
  ];
  var GIANT_HEADLINERS = [
    'kamuroWillow', 'dandelionGold', 'goldenBrocadeBurst', 'rubyCoreGoldChrys', 'silverCoreGoldChrys'
  ];

  function launchShell(targetX, targetY, opts) {
    if (!opts) opts = {};
    var type = opts.type || pick(AERIAL_SHELL_POOL);
    if (type === 'goldCometBarrage') { launchGoldCometBarrage(targetX); return; }
    if (type === 'silverCometSalvo') { launchSilverCometSalvo(targetX); return; }
    var sizeScale = opts.sizeScale !== undefined ? opts.sizeScale : sampleSizeScale(opts.tier || 'any');
    var dy = Math.max(120, height - targetY);
    var maxTiltOffset = dy * Math.tan(8 * Math.PI / 180) * CONFIG.jitterIntensity;
    var startX = clamp(targetX + rand(-maxTiltOffset, maxTiltOffset), width * 0.05, width * 0.95);
    var startY = height + 8;
    var colorHint = '#FFE082';
    if (type === 'crimsonSpike' || type === 'rubyCoreGoldChrys') colorHint = '#FF5252';
    else if (type === 'cyanNeedleChrys') colorHint = '#80DEEA';
    else if (type === 'emeraldTipChrys') colorHint = '#69F0AE';
    else if (type === 'redPalm') colorHint = '#FFF6D6';
    else if (type === 'silverCoreGoldChrys') colorHint = '#FFFFFF';
    rockets.push(new Rocket(startX, startY, targetX, targetY, type, sizeScale, colorHint));
  }

  function launchGrandSalvo(totalCount, includeText) {
    if (totalCount === undefined) totalCount = CONFIG.salvoCount;
    if (Math.random() < 0.78) {
      var barrageX = width * rand(0.32, 0.68);
      if (Math.random() < 0.52) launchGoldCometBarrage(barrageX);
      else launchSilverCometSalvo(barrageX);
    }
    var giantCount = clamp(Math.round(totalCount * 0.22), 2, 4);
    var midCount = Math.max(2, totalCount - giantCount);
    for (var i = 0; i < midCount; i++) {
      var delay = 120 + rand(30, 1350);
      schedule(function () {
        var tx = width * rand(0.08, 0.92);
        var tier = Math.random() < 0.35 ? 'low' : 'mid';
        var ty = sampleTargetY(tier);
        var sizeTier = Math.random() < 0.45 ? 'small' : 'medium';
        launchShell(tx, ty, { type: pick(AERIAL_SHELL_POOL), sizeScale: sampleSizeScale(sizeTier) });
      }, delay);
    }
    for (var g = 0; g < giantCount; g++) {
      (function (gi) {
        var gdelay = 480 + gi * rand(180, 340);
        schedule(function () {
          var frac = giantCount === 1 ? 0.5 : (gi + 0.5) / giantCount;
          var tx = clamp(width * (0.14 + frac * 0.72) + rand(-width * 0.06, width * 0.06), width * 0.12, width * 0.88);
          var ty = sampleTargetY('high');
          var isText = includeText && gi === Math.floor(giantCount / 2);
          launchShell(tx, ty, {
            type: isText ? 'text2027' : pick(GIANT_HEADLINERS),
            sizeScale: isText ? 1.05 : sampleSizeScale('giant')
          });
        }, gdelay);
      })(g);
    }
  }

  function updateAutoShow(dt) {
    if (!CONFIG.autoShow || CONFIG.paused) return;
    showTimer += dt;
    if (showTimer >= 5.2) {
      showTimer = 0;
      var m = movementIndex % 4;
      movementIndex++;
      if (m === 0) {
        launchGoldCometBarrage(width * 0.5);
        for (var i = 0; i < 6; i++) {
          (function (idx) {
            schedule(function () {
              launchShell(width * rand(0.12, 0.88), sampleTargetY('any'));
            }, 240 + idx * rand(140, 260));
          })(i);
        }
      } else if (m === 1) {
        launchGrandSalvo(CONFIG.salvoCount, false);
      } else if (m === 2) {
        launchShell(width * 0.5, height * 0.24, { type: 'text2027', sizeScale: 1.05 });
        schedule(function () {
          launchShell(width * 0.22, sampleTargetY('mid'), { type: 'kamuroWillow', sizeScale: sampleSizeScale('giant') });
          launchShell(width * 0.78, sampleTargetY('mid'), { type: 'dandelionGold', sizeScale: sampleSizeScale('giant') });
          launchShell(width * 0.36, sampleTargetY('low'), { type: 'crimsonSpike', sizeScale: sampleSizeScale('small') });
          launchShell(width * 0.64, sampleTargetY('low'), { type: 'rubyCoreGoldChrys', sizeScale: sampleSizeScale('small') });
        }, 340);
      } else {
        launchGrandSalvo(Math.min(28, CONFIG.salvoCount + 4), false);
        showTimer = -2.2;
      }
    }
  }

  function explodeRocket(r) {
    switch (r.type) {
      case 'kamuroWillow':        burstKamuroWillow(r.targetX, r.targetY, r.sizeScale); break;
      case 'crimsonSpike':        burstCrimsonSpike(r.targetX, r.targetY, r.sizeScale); break;
      case 'goldenBrocadeBurst':  burstGoldenBrocade(r.targetX, r.targetY, r.sizeScale); break;
      case 'silverCoreGoldChrys': burstSilverCoreGoldChrys(r.targetX, r.targetY, r.sizeScale); break;
      case 'sparseGoldenComet':   burstSparseGoldenComet(r.targetX, r.targetY, r.sizeScale); break;
      case 'thousandCluster':     burstThousandCluster(r.targetX, r.targetY, r.sizeScale); break;
      case 'rubyCoreGoldChrys':   burstRubyCoreGoldChrys(r.targetX, r.targetY, r.sizeScale); break;
      case 'dandelionGold':       burstDandelionGold(r.targetX, r.targetY, r.sizeScale); break;
      case 'cyanNeedleChrys':     burstCyanNeedleChrys(r.targetX, r.targetY, r.sizeScale); break;
      case 'redPalm':             burstRedPalm(r.targetX, r.targetY, r.sizeScale); break;
      case 'cracklePalm':         burstCracklePalm(r.targetX, r.targetY, r.sizeScale); break;
      case 'emeraldTipChrys':     burstEmeraldTipChrys(r.targetX, r.targetY, r.sizeScale); break;
      case 'text2027':            burstGoldText(r.targetX, r.targetY, CONFIG.customText); break;
      default:                    burstKamuroWillow(r.targetX, r.targetY, r.sizeScale);
    }
  }

  function drawFrame(dt, timestamp) {
    if (!ctx) return;
    ctx.globalCompositeOperation = 'source-over';
    ctx.clearRect(0, 0, width, height);
    ctx.globalCompositeOperation = 'lighter';

    if (dt > 0) updateAutoShow(dt);

    for (var i = rockets.length - 1; i >= 0; i--) {
      var r = rockets[i];
      if (dt > 0) r.update(dt);
      r.draw(ctx);
      if (r.exploded) {
        explodeRocket(r);
        swapRemove(rockets, i);
      }
    }
    for (var b = barrageComets.length - 1; b >= 0; b--) {
      var bc = barrageComets[b];
      if (dt > 0) bc.update(dt);
      bc.draw(ctx);
      if (bc.isDead()) swapRemove(barrageComets, b);
    }
    for (var f = flashes.length - 1; f >= 0; f--) {
      var fl = flashes[f];
      if (dt > 0) fl.update(dt);
      fl.draw(ctx);
      if (fl.isDead()) swapRemove(flashes, f);
    }
    for (var m = microSparks.length - 1; m >= 0; m--) {
      var ms = microSparks[m];
      if (dt > 0) ms.update(dt);
      ms.draw(ctx);
      if (ms.isDead()) swapRemove(microSparks, m);
    }
    for (var p = particles.length - 1; p >= 0; p--) {
      var pt = particles[p];
      if (dt > 0) pt.update(dt, timestamp || 0);
      pt.draw(ctx);
      if (dt > 0 && pt.subBurst && !pt.hasSubBurst && pt.age > pt.maxAge * pt.subBurstAt) {
        pt.hasSubBurst = true;
        if (pt.subBurst === 'dandelion') {
          var dc = Math.floor(rand(6, 10));
          for (var k = 0; k < dc; k++) {
            if (microSparks.length >= CONFIG.maxSparks) break;
            var ang = (Math.PI * 2 * k) / dc + rand(-0.22, 0.22);
            var spd = rand(0.9, 2.2);
            microSparks.push(new MicroSpark({
              x: pt.x, y: pt.y, vx: Math.cos(ang) * spd, vy: Math.sin(ang) * spd,
              color: pick(['#FFFDE7', '#FFE082', '#FFD54F']),
              glowKey: k % 3 === 0 ? 'gold' : null,
              size: rand(0.85, 1.45), drag: 0.90, gravity: 0.018,
              maxAge: rand(1.4, 2.4), twinkle: true
            }));
          }
        } else if (pt.subBurst === 'brocadeCrackle' || pt.subBurst === 'miniGoldChrys') {
          var sc = Math.floor(rand(7, 12));
          var sdirs = generateFullSphere3D(sc, 0.16);
          for (var q = 0; q < sc; q++) {
            if (particles.length >= CONFIG.maxParticles) break;
            var sspd = rand(1.6, 3.4);
            particles.push(new StarParticle({
              x: pt.x, y: pt.y, vx: sdirs[q].x * sspd, vy: sdirs[q].y * sspd,
              tailColor: pick(['#FFB84D', '#FFD88A', '#FFF8E1']),
              tipColor: '#FFFDE7', glowKey: 'gold',
              size: rand(0.95, 1.4), drag: 0.915, gravity: 0.024,
              maxAge: rand(1.4, 2.3), maxTrail: 7,
              depthAlpha: pt.depthAlpha, strobe: true, strobeSpeed: rand(22, 32)
            }));
          }
        }
      }
      if (pt.isDead()) swapRemove(particles, p);
    }
    for (var t = textParticles.length - 1; t >= 0; t--) {
      var tp = textParticles[t];
      if (dt > 0) tp.update(dt);
      tp.draw(ctx);
      if (tp.isDead()) swapRemove(textParticles, t);
    }
    ctx.globalAlpha = 1;
  }

  function tick(ts) {
    if (!running) return;
    if (!lastTs) lastTs = ts;
    var dt = (ts - lastTs) / 1000;
    lastTs = ts;
    if (dt < 0) dt = 0;
    if (dt > 0.05) dt = 0.05;
    drawFrame(dt, ts);
    raf = window.requestAnimationFrame(tick);
  }

  function startLoop() {
    if (!canvas || !ctx) return;
    if (reducedMotion()) {
      running = false;
      if (raf) { window.cancelAnimationFrame(raf); raf = 0; }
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

  function resize() {
    if (!canvas) return;
    width = window.innerWidth || (document.documentElement && document.documentElement.clientWidth) || 1;
    height = window.innerHeight || (document.documentElement && document.documentElement.clientHeight) || 1;
    var cap = width < 768 ? 1.5 : 1.75;
    dpr = Math.min(window.devicePixelRatio || 1, cap);
    canvas.width = Math.max(1, Math.round(width * dpr));
    canvas.height = Math.max(1, Math.round(height * dpr));
    if (ctx) ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  }

  function ensureCanvas() {
    if (!canvas || !document.body || canvas.parentNode !== document.body) {
      canvas = document.getElementById(CANVAS_ID);
      if (!canvas) {
        canvas = document.createElement('canvas');
        canvas.id = CANVAS_ID;
        canvas.setAttribute('aria-hidden', 'true');
        canvas.style.cssText = 'position:fixed;inset:0;width:100%;height:100%;pointer-events:none;z-index:64';
        if (document.body) document.body.appendChild(canvas);
      }
      ctx = canvas.getContext('2d');
    }
    if (!rockets) rockets = [];
    if (!particles) particles = [];
    if (!microSparks) microSparks = [];
    if (!barrageComets) barrageComets = [];
    if (!textParticles) textParticles = [];
    if (!flashes) flashes = [];
    initSprites();
    resize();
  }

  function removeCanvas() {
    stopLoop();
    clearTimers();
    if (burstTimer) { window.clearTimeout(burstTimer); burstTimer = 0; }
    var btn = document.getElementById(BTN_ID);
    if (btn && btn.classList) btn.classList.remove('is-burst');
    if (canvas && canvas.parentNode) canvas.parentNode.removeChild(canvas);
    canvas = null;
    ctx = null;
    rockets = null;
    particles = null;
    microSparks = null;
    barrageComets = null;
    textParticles = null;
    flashes = null;
    showTimer = 0;
    movementIndex = 0;
  }

  function drawStaticSnapshot() {
    if (!ctx || !particles) return;
    rockets.length = 0;
    particles.length = 0;
    microSparks.length = 0;
    barrageComets.length = 0;
    textParticles.length = 0;
    flashes.length = 0;
    width = window.innerWidth || (document.documentElement && document.documentElement.clientWidth) || 1;
    height = window.innerHeight || (document.documentElement && document.documentElement.clientHeight) || 1;
    burstKamuroWillow(width * 0.24, height * 0.30, 1.15);
    burstGoldenBrocade(width * 0.76, height * 0.28, 1.1);
    burstCrimsonSpike(width * 0.50, height * 0.42, 0.95);
    burstEmeraldTipChrys(width * 0.34, height * 0.46, 0.9);
    burstRubyCoreGoldChrys(width * 0.66, height * 0.44, 0.9);
    burstGoldText(width * 0.50, height * 0.24, CONFIG.customText);
    for (var step = 0; step < 28; step++) {
      drawFrame(0.02, 0);
    }
    drawFrame(0, 0);
  }

  function syncButton() {
    var btn = document.getElementById(BTN_ID);
    if (btn) {
      btn.setAttribute('data-fireworks', on ? 'on' : 'off');
      btn.setAttribute('aria-pressed', on ? 'true' : 'false');
      btn.setAttribute('title', on ? '跨年烟花：开' : '跨年烟花：关（开启将自动切至暗色模式）');
    }
    if (document.documentElement && document.documentElement.classList) {
      document.documentElement.classList.toggle('fns-fireworks-on', on);
    }
  }

  function applyDarkMode() {
    try { if (window.localStorage) window.localStorage.setItem('fns:theme', 'dark'); } catch (e) {}
    if (typeof window.fnsApplyTheme === 'function') {
      try { window.fnsApplyTheme('dark'); return; } catch (e) {}
    }
    var root = document.documentElement;
    if (root && root.classList) {
      root.classList.remove('light');
      root.classList.add('dark');
    }
    try { document.dispatchEvent(new CustomEvent('fns:theme', { detail: { mode: 'dark' } })); } catch (e) {}
  }

  function startFireworks() {
    ensureCanvas();
    if (reducedMotion()) {
      stopLoop();
      drawStaticSnapshot();
      return;
    }
    startLoop();
    // 开场盛典
    schedule(function () {
      launchGoldCometBarrage(width * 0.5);
      schedule(function () {
        launchShell(width * 0.32, height * 0.24, { type: 'kamuroWillow', sizeScale: 1.38 });
      }, 260);
      schedule(function () {
        launchShell(width * 0.68, height * 0.26, { type: 'dandelionGold', sizeScale: 1.32 });
      }, 420);
      schedule(function () {
        launchShell(width * 0.50, height * 0.36, { type: 'rubyCoreGoldChrys', sizeScale: 0.92 });
      }, 580);
    }, 180);
    schedule(function () {
      launchShell(width * 0.50, height * 0.24, { type: 'text2027', sizeScale: 1.05 });
      launchSilverCometSalvo(width * 0.50);
    }, 2600);
  }

  function apply() {
    syncButton();
    if (on) {
      startFireworks();
    } else {
      removeCanvas();
    }
  }

  function toggle() {
    if (!on) {
      if (!isDark()) applyDarkMode();
      dark = true;
      on = true;
      try { if (window.localStorage) window.localStorage.setItem(KEY, 'on'); } catch (e) {}
      apply();
    } else {
      on = false;
      try { if (window.localStorage) window.localStorage.setItem(KEY, 'off'); } catch (e) {}
      apply();
    }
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
  }

  function handleThemeChange() {
    dark = isDark();
    if (!dark) {
      if (on) {
        on = false;
        try { if (window.localStorage) window.localStorage.setItem(KEY, 'off'); } catch (e) {}
        apply();
      }
      return;
    }
    if (on) {
      ensureCanvas();
      if (reducedMotion()) drawStaticSnapshot();
      else startLoop();
    }
  }

  function init() {
    dark = isDark();
    if (on && !dark) {
      on = false;
      try { if (window.localStorage) window.localStorage.setItem(KEY, 'off'); } catch (e) {}
    }
    var btn = document.getElementById(BTN_ID);
    if (btn) btn.addEventListener('click', toggle);
    document.addEventListener('fns:theme', handleThemeChange);
    if (window.matchMedia) {
      try {
        var mq = window.matchMedia('(prefers-color-scheme: dark)');
        if (mq.addEventListener) mq.addEventListener('change', handleThemeChange);
        else if (mq.addListener) mq.addListener(handleThemeChange);
      } catch (e) {}
    }
    window.addEventListener('resize', function () {
      if (resizeTimer) window.clearTimeout(resizeTimer);
      resizeTimer = window.setTimeout(function () {
        if (!canvas) return;
        resize();
        if (reducedMotion() && !running) drawStaticSnapshot();
      }, 120);
    });
    document.addEventListener('visibilitychange', function () {
      if (!canvas) return;
      if (document.hidden) {
        stopLoop();
        clearTimers();
      } else if (on) {
        if (rockets && rockets.length === 0 && particles && particles.length === 0 &&
            barrageComets && barrageComets.length === 0 && textParticles && textParticles.length === 0) {
          showTimer = 4.9;
        }
        startLoop();
      }
    });
    if (on) apply();
    else syncButton();
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();`

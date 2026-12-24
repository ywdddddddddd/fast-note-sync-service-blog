package routers

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
)

// 圣诞 3D 贺卡页面（/blog/christmas）、分享图（/blog/christmas/og-image.jpg）与弹窗脚本（/blog/christmas-popup.js）。
// 卡片 HTML 原样输出，不做重写或 iframe 包裹，以保留 URL Hash 自定义、海报导出、视频录制与原生分享能力。

//go:embed assets/christmas-card.html
var christmasCardHTML []byte

//go:embed assets/christmas-og-image.jpg
var christmasCardOG []byte

const (
	blogChristmasAssetVer     = "x1"
	blogChristmasPopupEnabled = true
)

// blogChristmasAssetCacheControl 返回弹窗脚本的缓存头。
func blogChristmasAssetCacheControl(requested string) string {
	if strings.TrimSpace(requested) == blogChristmasAssetVer {
		return blogAssetCacheControl
	}
	return "no-cache"
}

// blogChristmasPopupScript 构造 /blog/christmas-popup.js，注入开关与样式。
func blogChristmasPopupScript() string {
	enabledJSON, _ := json.Marshal(blogChristmasPopupEnabled)
	cssJSON, _ := json.Marshal(blogChristmasPopupCSS)
	s := blogChristmasPopupJS
	s = strings.Replace(s, "__CHRISTMAS_ENABLED__", string(enabledJSON), 1)
	s = strings.Replace(s, "__CHRISTMAS_CSS__", string(cssJSON), 1)
	return s
}

// registerBlogChristmasRoutes 挂上圣诞贺卡页面、分享图与弹窗脚本路由。
func registerBlogChristmasRoutes(r gin.IRouter, appContainer *app.App) {
	page := func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		c.Header("Cache-Control", "public, max-age=300")
		c.Data(http.StatusOK, "text/html; charset=utf-8", christmasCardHTML)
	}
	r.GET("/blog/christmas", page)
	r.HEAD("/blog/christmas", page)
	r.GET("/blog/christmas/", page)
	r.HEAD("/blog/christmas/", page)

	ogImage := func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		c.Header("Cache-Control", "public, max-age=86400")
		c.Data(http.StatusOK, "image/jpeg", christmasCardOG)
	}
	r.GET("/blog/christmas/og-image.jpg", ogImage)
	r.HEAD("/blog/christmas/og-image.jpg", ogImage)
	r.GET("/blog/og-image.jpg", ogImage)
	r.HEAD("/blog/og-image.jpg", ogImage)

	script := func(c *gin.Context) {
		if _, ok := blogEnabled(c, appContainer); !ok {
			return
		}
		c.Header("Content-Type", "application/javascript; charset=utf-8")
		c.Header("Cache-Control", blogChristmasAssetCacheControl(c.Query("v")))
		c.String(http.StatusOK, blogChristmasPopupScript())
	}
	r.GET("/blog/christmas-popup.js", script)
	r.HEAD("/blog/christmas-popup.js", script)
}

// blogChristmasPopupCSS 由 /blog/christmas-popup.js 注入一次，复用主站变量并保持亮/暗/系统三轨一致。
// 桌面端与移动端均居中显示，避免移动端贴底遮挡。
const blogChristmasPopupCSS = `
:root{--xmas-border-soft:#00000012;--xmas-dot-ring:color-mix(in srgb,var(--gsec-1) 18%,transparent)}
html.dark{--xmas-border-soft:#ffffff12;--xmas-dot-ring:color-mix(in srgb,var(--gsec-1) 24%,transparent)}
html.light{--xmas-border-soft:#00000012;--xmas-dot-ring:color-mix(in srgb,var(--gsec-1) 18%,transparent)}
@media (prefers-color-scheme:dark){html:not(.light){--xmas-border-soft:#ffffff12;--xmas-dot-ring:color-mix(in srgb,var(--gsec-1) 24%,transparent)}}
.xmas-scrim{position:fixed;inset:0;z-index:80;display:flex;align-items:center;justify-content:center;padding:1rem;background:color-mix(in srgb,var(--foreground) 34%,transparent);-webkit-backdrop-filter:blur(6px);backdrop-filter:blur(6px);opacity:0;visibility:hidden;pointer-events:none;transition:opacity .2s ease,visibility 0s linear .2s}
.xmas-scrim.is-open{opacity:1;visibility:visible;pointer-events:auto;transition:opacity .2s ease,visibility 0s}
.xmas-card{position:relative;width:100%;max-width:440px;max-height:min(88vh,620px);display:flex;flex-direction:column;background:var(--card);color:var(--foreground);font-family:var(--font-sans);border:1px solid var(--border);border-radius:1rem;box-shadow:var(--shadow-md);overflow:hidden;transform:translateY(10px) scale(.98);transition:transform .22s cubic-bezier(.22,1,.36,1)}
.xmas-scrim.is-open .xmas-card{transform:none}
.xmas-cover{position:relative;width:100%;aspect-ratio:16/9;background:var(--muted);overflow:hidden;flex:0 0 auto}
.xmas-cover img{display:block;width:100%;height:100%;object-fit:cover}
.xmas-x{position:absolute;top:.65rem;right:.65rem;z-index:2;display:inline-flex;align-items:center;justify-content:center;width:30px;height:30px;border:1px solid color-mix(in srgb,var(--border) 75%,transparent);border-radius:999px;background:color-mix(in srgb,var(--card) 86%,transparent);color:var(--foreground);font-family:inherit;cursor:pointer;font-size:18px;line-height:1;-webkit-backdrop-filter:blur(4px);backdrop-filter:blur(4px);transition:background-color .15s ease,color .15s ease}
.xmas-x:hover{background:var(--card);color:var(--foreground)}
.xmas-body{padding:1.05rem 1.25rem 1.1rem;overflow-y:auto}
.xmas-title-row{display:flex;align-items:center;gap:.5rem;flex-wrap:wrap}
.xmas-dot{width:7px;height:7px;border-radius:50%;background:var(--gsec-1);box-shadow:0 0 0 3px var(--xmas-dot-ring);flex:0 0 7px}
.xmas-title{margin:0;font-size:1.0625rem;font-weight:700;letter-spacing:-.01em;line-height:1.35}
.xmas-desc{margin:.45rem 0 0;font-size:.875rem;line-height:1.68;color:var(--muted-foreground)}
.xmas-foot{display:flex;align-items:center;justify-content:flex-end;gap:.5rem;padding:.85rem 1.25rem 1.05rem;border-top:1px solid var(--xmas-border-soft);background:color-mix(in srgb,var(--muted) 32%,var(--card))}
.xmas-btn{display:inline-flex;align-items:center;justify-content:center;height:34px;padding:0 .95rem;border-radius:8px;border:1px solid var(--border);font-family:inherit;font-size:.8125rem;font-weight:500;cursor:pointer;background:var(--card);color:var(--foreground);text-decoration:none;white-space:nowrap;transition:background-color .15s ease,border-color .15s ease,opacity .15s ease}
.xmas-btn:hover{background:var(--muted)}
.xmas-btn-primary{background:var(--primary);color:var(--primary-foreground);border-color:var(--primary)}
.xmas-btn-primary:hover{background:var(--primary);opacity:.88}
@media (max-width:560px){
  .xmas-scrim{align-items:center;justify-content:center;padding:.85rem}
  .xmas-card{max-width:100%;border-radius:.95rem}
  .xmas-body{padding:.95rem 1.05rem 1rem}
  .xmas-foot{padding:.8rem 1.05rem .95rem}
}
@media (prefers-reduced-motion:reduce){
  .xmas-scrim,.xmas-card,.xmas-x,.xmas-btn{transition:none;animation:none}
}
`

// blogChristmasPopupJS 是每会话展示一次的圣诞贺卡弹窗脚本，占位符由 blogChristmasPopupScript 填充。
const blogChristmasPopupJS = `
(function () {
  'use strict';
  var ENABLED = __CHRISTMAS_ENABLED__;
  if (!ENABLED) return;
  var CSS = __CHRISTMAS_CSS__;
  var SEEN_KEY = 'ywd_christmas_seen_2026';
  var STYLE_ID = 'fns-xmas-style';
  var MODAL_ID = 'fns-xmas-modal';

  var path = (window.location && window.location.pathname) || '';
  if (path === '/blog/christmas' || path.indexOf('/blog/christmas/') === 0) return;
  if (path === '/blog/quiz' || path.indexOf('/blog/quiz/') === 0) return;

  function alreadySeen() {
    try {
      return !!(window.sessionStorage && window.sessionStorage.getItem(SEEN_KEY) === '1');
    } catch (e) {
      return false;
    }
  }
  function markSeen() {
    try {
      if (window.sessionStorage) window.sessionStorage.setItem(SEEN_KEY, '1');
    } catch (e) {}
  }
  if (alreadySeen()) return;

  function ensureStyle() {
    if (document.getElementById(STYLE_ID)) return;
    var style = document.createElement('style');
    style.id = STYLE_ID;
    style.textContent = CSS;
    (document.head || document.documentElement).appendChild(style);
  }

  function hasInkOverlay() {
    var ink = document.querySelector('.fns-ink');
    if (!ink) return false;
    if (ink.classList && ink.classList.contains('is-done')) return false;
    if (ink.hidden) return false;
    var st = window.getComputedStyle ? window.getComputedStyle(ink) : null;
    if (st && (st.display === 'none' || st.visibility === 'hidden' || st.opacity === '0')) return false;
    return true;
  }

  function hasOpenModal() {
    var modals = document.querySelectorAll('[aria-modal="true"]');
    for (var i = 0; i < modals.length; i++) {
      var m = modals[i];
      if (m.id === MODAL_ID) continue;
      if (m.hidden) continue;
      if (m.classList && m.classList.contains('is-open')) return true;
      var st = window.getComputedStyle ? window.getComputedStyle(m) : null;
      if (st && st.display !== 'none' && st.visibility !== 'hidden' && st.opacity !== '0') return true;
    }
    return false;
  }

  function el(tag, cls, text) {
    var node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text != null) node.textContent = text;
    return node;
  }

  function showModal() {
    if (!document.body || document.getElementById(MODAL_ID)) return;
    ensureStyle();

    var scrim = el('div', 'xmas-scrim');
    scrim.id = MODAL_ID;
    scrim.setAttribute('role', 'dialog');
    scrim.setAttribute('aria-modal', 'true');
    scrim.setAttribute('aria-labelledby', 'fns-xmas-title');

    var card = el('div', 'xmas-card');

    var cover = el('div', 'xmas-cover');
    var img = el('img', '');
    img.src = '/blog/christmas/og-image.jpg';
    img.alt = '2026 圣诞 3D 贺卡';
    img.loading = 'lazy';
    img.decoding = 'async';
    cover.appendChild(img);
    var closeBtn = el('button', 'xmas-x', '×');
    closeBtn.type = 'button';
    closeBtn.setAttribute('aria-label', '关闭');
    cover.appendChild(closeBtn);
    card.appendChild(cover);

    var body = el('div', 'xmas-body');
    var titleRow = el('div', 'xmas-title-row');
    var dot = el('span', 'xmas-dot');
    dot.setAttribute('aria-hidden', 'true');
    var title = el('h2', 'xmas-title', '圣诞快乐 · 送你一张 3D 贺卡');
    title.id = 'fns-xmas-title';
    titleRow.appendChild(dot);
    titleRow.appendChild(title);
    var desc = el('p', 'xmas-desc', '点开拆开立体贺卡，还能自定义祝福语、导出海报或录一段视频。');
    body.appendChild(titleRow);
    body.appendChild(desc);
    card.appendChild(body);

    var foot = el('div', 'xmas-foot');
    var laterBtn = el('button', 'xmas-btn', '先逛逛');
    laterBtn.type = 'button';
    var cta = el('a', 'xmas-btn xmas-btn-primary', '拆开 3D 贺卡');
    cta.href = '/blog/christmas';
    foot.appendChild(laterBtn);
    foot.appendChild(cta);
    card.appendChild(foot);

    scrim.appendChild(card);

    function close() {
      markSeen();
      document.removeEventListener('keydown', onKey);
      if (scrim.parentNode) scrim.parentNode.removeChild(scrim);
    }
    function onKey(e) {
      if (e.key === 'Escape' || e.key === 'Esc') close();
    }

    closeBtn.addEventListener('click', close);
    laterBtn.addEventListener('click', close);
    cta.addEventListener('click', function () { close(); });
    scrim.addEventListener('click', function (e) {
      if (e.target === scrim) close();
    });
    document.addEventListener('keydown', onKey);

    document.body.appendChild(scrim);
    void scrim.offsetWidth;
    scrim.classList.add('is-open');
    try { cta.focus(); } catch (e) {}
  }

  var POLL_MS = 200;
  var POLL_MAX = 30;
  var POLL_COUNT = 0;

  function tryShow() {
    if (alreadySeen()) return;
    if (hasOpenModal()) return;
    showModal();
  }

  function waitForInk() {
    if (alreadySeen()) return;
    if (hasInkOverlay()) {
      if (POLL_COUNT >= POLL_MAX) return;
      POLL_COUNT++;
      window.setTimeout(waitForInk, POLL_MS);
      return;
    }
    window.setTimeout(tryShow, POLL_MS);
  }

  function scheduleShow() {
    if (document.readyState === 'loading') {
      document.addEventListener('DOMContentLoaded', waitForInk);
    } else {
      waitForInk();
    }
  }

  scheduleShow();
})();
`

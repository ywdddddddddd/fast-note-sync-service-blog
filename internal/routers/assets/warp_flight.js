(()=>{
/* 友链过渡 · 海上列车疾驰进站（three.js 场景魔改自 ocean-terminus）
   ────────────────────────────────────────────────────────────────
   这一幕只有 3.8 秒，但它是三段连续运镜而不是一次淡入：

     0.00–0.44  贴海低机位：车头从雾里压着浪冲过来，水花与尾波拉满
     0.44–0.74  绕侧顺轨跟拍：列车擦过镜头，机位抬升贴着轨道追
     0.74–1.00  减速稳停：车身稳稳停在站台旁，画面定格在「目标站点名」的站牌与列车同框

   纯享、无文字 HUD：除了右上角的「跳过」，画面上没有任何文字（站点名只出现在
   站内那块物理站牌与车头/车侧的终点牌上，由 Canvas2D 动态重绘）。

   资源与加载
   ──────────
   场景本体（three.js r170 运行时 + 海面/车站/列车着色器）拆成两份资产：
     /blog/assets/three-ocean.min.js   运行时，gzip 后约 175 KB
     /blog/assets/ocean/*.webp         天空云层 / 海面波纹 / 焦散光线三张贴图
   两者都是 immutable 长缓存，并由友链页在空闲时 prefetch。第一次点击要等它们，
   等待期间由宿主页显示加载圈；3D 场景就绪后才开始 3.8 秒运镜计时。
   加载失败、4 秒超时或 WebGL 上下文丢失时直接 finish() 交还宿主页，不再绘制 2D 兜底。
*/

/* ── 常量 ─────────────────────────────────────────────────────────── */
var FLIGHT_SECONDS = 3.8;                 // 总时长
var FADE_FROM = 0.87;                     // 从这个进度开始柔和平滑淡出
var ASSET_BASE = '/blog/assets/';
var THREE_SRC = ASSET_BASE + 'three-ocean.min.js';
var TEX_CLOUDS = ASSET_BASE + 'ocean/clouds.webp';
var TEX_SEA = ASSET_BASE + 'ocean/sea.webp';
var TEX_RAYS = ASSET_BASE + 'ocean/rays.webp';

/* ── 每趟飞行的状态 ────────────────────────────────────────────────
   源页在开新标签后会留下来，所以第二趟必须能从头开始：所有跨帧状态都在
   start() 里显式复位，GEN 是代数，用来拦下上一趟迟到的异步回调。 */
var RUNNING = 0, SKIPPED = 0, DONE = 0;
var GEN = 0, RAF = 0, LOAD_TIMER = 0;
var ELAPSED = 0, LASTT = 0, CLOCK = 0;
var OPT = null, OV = null, STAGE = null;
var NAME = '', DOMAIN = '', NIGHT = 0;
var SCENE = null, SCENE_P = null;

var NOW = function () {
  var p = window.performance;
  return (p && p.now) ? p.now() : Date.now();
};
var clamp = function (v, a, b) { return v < a ? a : (v > b ? b : v); };
var lerp = function (a, b, t) { return a + (b - a) * t; };
var smooth = function (t) { t = clamp(t, 0, 1); return t * t * (3 - 2 * t); };
/* 比 smoothstep 更软：两端一阶、二阶导数都为 0，运镜起落没有折点 */
var softer = function (t) {
  t = clamp(t, 0, 1);
  return t * t * t * (t * (t * 6 - 15) + 10);
};

/* 把域名拆成字母间隔开的样子，用作站牌的罗马字副标题（没有域名就留空）。 */
var spaced = function (s) {
  s = String(s || '');
  var out = '', i;
  for (i = 0; i < s.length; i++) out += (i ? ' ' : '') + s.charAt(i);
  return out;
};
/* 站牌绘制回调在压缩后的场景代码里，统一用 __sp2 这个短名字调用 */
var __sp2 = spaced;
var domainOf = function (url) {
  var s = String(url || '');
  if (!s) return '';
  try {
    var a = document.createElement('a');
    a.href = s;
    if (!a.hostname) return '';
    return a.hostname.replace(/^www\./i, '').toUpperCase();
  } catch (e) { return ''; }
};

/* ── 站牌贴图登记 / 重绘 ───────────────────────────────────────────
   列车与车站的站牌是 Canvas2D 画出来的 CanvasTexture。要在每次 start()
   把上面的字换成目标站点名，就必须留着画布与绘制回调。__texreg 记全部
   （含木纹、石纹这类重画一次要几十毫秒的纹理，它们不进重绘表），
   __active 只记真正需要换字的几块站牌。 */
var __texreg = new Map();
var __active = [];
var __SN = '';          // 本趟的目标站点名
var __SD = '';          // 本趟的域名（站牌副标题）

function __dyn(tex) {
  if (!tex) return tex;
  var e = __texreg.get(tex);
  if (e && __active.indexOf(e) < 0) __active.push(e);
  return tex;
}
function __repaint() {
  var i, e, x;
  for (i = 0; i < __active.length; i++) {
    e = __active[i];
    x = e.x;
    if (!x) continue;
    x.setTransform(1, 0, 0, 1, 0, 0);
    x.globalAlpha = 1;
    x.shadowBlur = 0;
    x.shadowColor = 'transparent';
    x.textAlign = 'center';
    x.textBaseline = 'middle';
    x.clearRect(0, 0, e.w, e.h);
    try { e.d(x, e.w, e.h); } catch (err) {}
    e.t.needsUpdate = true;
  }
}
/* 按可用宽度收字号：宁可小一号，也不让站名溢出站牌。 */
function __fit(ctx, text, maxW, base, family, bold) {
  var size = base, i;
  for (i = 0; i < 20; i++) {
    ctx.font = (bold ? 'bold ' : '') + size + 'px ' + family;
    if (size <= 9 || ctx.measureText(text).width <= maxW) break;
    size *= 0.9;
  }
  return Math.max(9, Math.round(size));
}

/* ── 主题 ─────────────────────────────────────────────────────────
   每次 start() 重新判定一次：读者在友链页切过主题，下一趟就得换天光。
   顺序是 o.theme → <html class="dark"> → 没有 light 类时才看系统偏好。 */
function readTheme(o) {
  if (o && o.theme === 'dark') return 1;
  if (o && o.theme === 'light') return 0;
  try {
    var de = document.documentElement;
    if (de && de.classList) {
      if (de.classList.contains('dark')) return 1;
      if (de.classList.contains('light')) return 0;
    }
    if (window.matchMedia && window.matchMedia('(prefers-color-scheme:dark)').matches) return 1;
  } catch (e) {}
  return 0;
}

/* ── 画布 ──────────────────────────────────────────────────────── */
var CANVAS_CSS = 'position:absolute;inset:0;width:100%;height:100%;display:block';
function mount(el) {
  if (!el || !STAGE) return;
  /* appendChild 同时负责「挂上去」和「提到最上层」。已经是最上层时不动它，免得每帧都重排一次。 */
  if (STAGE.lastChild !== el) STAGE.appendChild(el);
}

/* ── 场景加载 ───────────────────────────────────────────────────
   只在第一次点击时拉一次；之后同一个场景复用（车站、列车、海都在显存里），
   第二趟只是复位时间轴并重画站牌。 */
function loadScript(src) {
  return new Promise(function (resolve, reject) {
    var s = document.createElement('script');
    s.src = src;
    s.async = true;
    s.onload = function () { resolve(); };
    s.onerror = function () { reject(new Error('three runtime load failed')); };
    document.head.appendChild(s);
  });
}
function ensureScene(ver) {
  if (SCENE) return SCENE.lost ? Promise.reject(new Error('webgl context lost')) : Promise.resolve(SCENE);
  if (SCENE_P) return SCENE_P;
  /* 运行时已经在页面上（例如被别的脚本先加载过）就直接用，不要再执行一遍：
     three.js 会检测到第二个实例并打印警告，而且两份运行时会让 instanceof 失效。 */
  var threeUrl = (OPT && OPT.threeSrc) || (THREE_SRC + '?v=' + encodeURIComponent(ver || '0'));
  var ready;
  if (window.__OCEAN_THREE) {
    ready = Promise.resolve();
  } else if (OPT && OPT.threePromise && typeof OPT.threePromise.then === 'function') {
    ready = OPT.threePromise.then(function () {
      return window.__OCEAN_THREE ? undefined : loadScript(threeUrl);
    }, function () {
      return window.__OCEAN_THREE ? undefined : loadScript(threeUrl);
    });
  } else {
    ready = loadScript(threeUrl);
  }
  SCENE_P = ready.then(function () {
    var T = window.__OCEAN_THREE;
    if (!T) throw new Error('three runtime missing');
    return buildScene(T);
  }).then(function (s) {
    SCENE = s;
    return s;
  }, function (e) {
    SCENE_P = null;
    throw e;
  });
  return SCENE_P;
}

/* ── 列车行驶曲线 ─────────────────────────────────────────────────
   与原作的进站段同一条抛物线（站台 z=5.25，从 z≈-105 减速滑入），但压缩到
   3.8 秒：u<0.86 时按 p^1.3 收尾，速度在触到站台那一刻正好归零，
   再往后就是零速稳停 + 开门。doors 给列车脚本用作车门/停稳因子。 */
function trainAt(u) {
  var p = clamp(u / 0.86, 0, 1);
  var k = 14 * Math.pow(1 - p, 1.3);
  return {
    z: 5.25 - 0.565 * k * k,
    speed: 1.13 * k,
    doors: smooth((u - 0.86) / 0.11)
  };
}

/* ── 生命周期 ──────────────────────────────────────────────────── */
function bindSkip() {
  var btn = document.getElementById('warp-flight-skip');
  if (btn && !btn.__wflightBound) {
    btn.__wflightBound = 1;
    btn.addEventListener('click', function (ev) { ev.stopPropagation(); skip(); }, false);
  }
  if (!window.__wflightEsc) {
    window.__wflightEsc = 1;
    document.addEventListener('keydown', function (ev) {
      if ((ev.key === 'Escape' || ev.keyCode === 27) && OPT && !DONE) skip();
    }, false);
  }
}

function finish() {
  if (DONE) return;
  DONE = 1;
  RUNNING = 0;
  if (RAF) { try { cancelAnimationFrame(RAF); } catch (e) {} RAF = 0; }
  if (LOAD_TIMER) { try { clearTimeout(LOAD_TIMER); } catch (e) {} LOAD_TIMER = 0; }
  if (SCENE && !SCENE.lost && typeof SCENE.release === 'function') {
    try { SCENE.release(); } catch (e) {}
  }
  var cb = OPT && OPT.onDone, url = OPT && OPT.url;
  OPT = null;
  if (cb) { try { cb(); } catch (e) {} }
  else if (url) { try { location.href = url; } catch (e) {} }
}

function skip() {
  if (DONE || SKIPPED) return;
  SKIPPED = 1;
  GEN++;
  finish();
}

/* 首尾淡入淡出：开头让 3D 画布从 0 淡到 1，末段画面与遮罩底色一起退场。
   只淡画面会把 #08222c 的底色露出来，那就成了被明令禁止的「黑屏溶解」——
   所以底色同步转透明，露出的是页面本身。 */
function paintFade(u, el) {
  var k = smooth((u - FADE_FROM) / (1 - FADE_FROM));
  var a = smooth(u / 0.08);
  if (el) el.style.opacity = String(a * (1 - k));
  if (OV) OV.style.backgroundColor = k > 0.001 ? 'transparent' : '';
}

function tick() {
  RAF = 0;
  if (!RUNNING || DONE) return;
  var now = NOW();
  var dt = LASTT ? (now - LASTT) / 1000 : 0.016;
  LASTT = now;
  /* 上限 100ms：切换标签页回来时不要把整段动画一次性跳完 */
  dt = clamp(dt, 0, 0.1);
  ELAPSED += dt;
  CLOCK = ELAPSED;
  var u = clamp(ELAPSED / FLIGHT_SECONDS, 0, 1);

  if (!SCENE || SCENE.lost || !SCENE.canvas || SCENE.canvas.parentNode !== STAGE) {
    finish();
    return;
  }
  try {
    SCENE.render(u, dt);
  } catch (e) {
    SCENE.lost = 1;
    finish();
    return;
  }
  paintFade(u, SCENE.canvas);
  if (u >= 1) { finish(); return; }
  RAF = requestAnimationFrame(tick);
}

function start(o) {
  OPT = o || {};
  RUNNING = 0; SKIPPED = 0; DONE = 0;
  GEN++;
  ELAPSED = 0; LASTT = 0; CLOCK = 0;
  if (RAF) { try { cancelAnimationFrame(RAF); } catch (e) {} RAF = 0; }
  if (LOAD_TIMER) { try { clearTimeout(LOAD_TIMER); } catch (e) {} LOAD_TIMER = 0; }
  var gen = GEN;

  OV = document.getElementById('warp-flight');
  STAGE = document.getElementById('warp-flight-stage') || OV;
  if (!STAGE) { finish(); return; }
  if (OV) OV.style.backgroundColor = '';

  NAME = String(OPT.name || '').trim() || 'DESTINATION';
  DOMAIN = domainOf(OPT.url);
  NIGHT = readTheme(OPT);

  bindSkip();

  /* 等 3D 场景真正就绪才开始 3.8 秒计时；加载失败、超时或上下文丢失都直接收尾，
     绝不退回 2D 兜底。 */
  var loadMs = OPT.timeoutMs > 0 ? OPT.timeoutMs : 4000;
  LOAD_TIMER = setTimeout(function () {
    LOAD_TIMER = 0;
    if (gen !== GEN || SKIPPED || DONE) return;
    finish();
  }, loadMs);

  ensureScene(OPT.assetVer).then(function (s) {
    if (LOAD_TIMER) { try { clearTimeout(LOAD_TIMER); } catch (e) {} LOAD_TIMER = 0; }
    if (gen !== GEN || SKIPPED || DONE) return;
    if (!s || s.lost) { finish(); return; }
    SCENE = s;
    try {
      s.setNight(NIGHT);
      s.setName(NAME, DOMAIN);
      if (s.canvas) s.canvas.style.opacity = '0';
      mount(s.canvas);
      SCENE.resize(STAGE);
    } catch (e) {
      s.lost = 1;
      finish();
      return;
    }
    if (typeof OPT.onReady === 'function') { OPT.onReady(); }
    if (gen !== GEN || SKIPPED || DONE) return;
    ELAPSED = 0; LASTT = 0; RUNNING = 1;
    if (!RAF) RAF = requestAnimationFrame(tick);
  }, function () {
    if (LOAD_TIMER) { try { clearTimeout(LOAD_TIMER); } catch (e) {} LOAD_TIMER = 0; }
    if (gen !== GEN || SKIPPED || DONE) return;
    finish();
  });
}

/* 页面契约：window.__WFLIGHT = {start, skip} */
window.__WFLIGHT = { start: start, skip: skip };

function buildScene(T){
var $t=T.$t;var An=T.An;var Ar=T.Ar;var Be=T.Be;var Cr=T.Cr;var Dr=T.Dr;var Ee=T.Ee;var Fl=T.Fl;var Fr=T.Fr;var Hn=T.Hn;var Ir=T.Ir;var Ke=T.Ke;var Ki=T.Ki;var Le=T.Le;var Ln=T.Ln;var Ls=T.Ls;var Nr=T.Nr;var Pr=T.Pr;var Qo=T.Qo;var Ur=T.Ur;var Us=T.Us;var Ve=T.Ve;var Xt=T.Xt;var Ye=T.Ye;var _f=T._f;var _n=T._n;var an=T.an;var cn=T.cn;var de=T.de;var dn=T.dn;var es=T.es;var fe=T.fe;var ii=T.ii;var is=T.is;var ko=T.ko;var kr=T.kr;var mi=T.mi;var ni=T.ni;var oi=T.oi;var pi=T.pi;var si=T.si;var sn=T.sn;var un=T.un;var we=T.we;var wn=T.wn;var wt=T.wt;var ye=T.ye;var yn=T.yn;var yr=T.yr;var z=T.z;var ze=T.ze;var zi=T.zi;var zn=T.zn;var zr=T.zr;var zs=T.zs;
  var assetVer = OPT && OPT.assetVer;
  var assetQs = (assetVer !== undefined && assetVer !== null && String(assetVer) !== '' && String(assetVer) !== 'undefined')
    ? ('?v=' + encodeURIComponent(String(assetVer)))
    : '';
  Um = TEX_CLOUDS + assetQs;
  Pm = TEX_SEA + assetQs;
  Dm = TEX_RAYS + assetQs;
  if (OPT && OPT.texUrls && OPT.texUrls.length === 3) {
    Um = OPT.texUrls[0]; Pm = OPT.texUrls[1]; Dm = OPT.texUrls[2];
  }
  var TEX_LOADER = new Qo();
  var TEX_P = (OPT && OPT.texPromises && OPT.texPromises.length === 3)
    ? Promise.all(OPT.texPromises).then(function (arr) {
        return arr.map(function (x) {
          var t = (x && x.isTexture) ? x : new zi(x);
          t.wrapS = t.wrapT = ni;
          t.needsUpdate = true;
          return t;
        });
      })
    : Promise.all([Um, Pm, Dm].map(function (u) {
        return TEX_LOADER.loadAsync(u).then(function (t) {
          t.wrapS = t.wrapT = ni;
          return t;
        });
      }));
var Gr=Math.PI,Ui=2*Gr,Oe=Math.sin,Je=Math.cos,Ef=(...s)=>new z(...s),i3=Ef(0,1,0),Gs=s=>new Xt(s),Im=217,oa=()=>(Im=Math.imul(Im,1664525)+1013904223>>>0)/4294967296,ve=(s,t)=>s+oa()*(t-s),Hs=s=>s[Math.floor(oa()*s.length)],s3=new zn,Em=new An(1,1,1,10),Cm=new An(1,1,1,32),Nf=new pi(1,9,6),Cf=new Us(1,0),Wr=new An(1,.99,1,5),Af=new dn({roughness:.78}),r3=new dn({roughness:.32,metalness:.23}),If=new mi,Lm=new dn({flatShading:!0}),Nm=new Ke({color:16777215}),Jr=new Le;function Yl(s,t=!0){let e=new Map;function n(c,l,h,u,f,d,m,x,g=0,p=0,_=0,T=Af){let v=c.uuid+T.uuid;e.has(v)||e.set(v,{geo:c,mat:T,items:[]}),Jr.position.set(l,h,u),Jr.scale.set(f,d,m),g.isQuaternion?Jr.quaternion.copy(g):Jr.rotation.set(g,p,_),Jr.updateMatrix(),e.get(v).items.push([Jr.matrix.clone(),Gs(x)])}let i=(...c)=>n(s3,...c),r=(c,l,h,u,f,d,m=Em,x=Af)=>n(m,c,l,h,u,f,u,d,0,0,0,x);function o(c,l,h,u,f=Af,d=Em){let m=Ef(...c),x=Ef(...l),g=x.clone().sub(m),p=m.lerp(x,.5);n(d,p.x,p.y,p.z,h,g.length(),h,u,new Be().setFromUnitVectors(i3,g.normalize()),0,0,f)}function a(){for(let{geo:c,mat:l,items:h}of e.values()){let u=new Ki(c,l,h.length);h.forEach(([f,d],m)=>{u.setMatrixAt(m,f),u.setColorAt(m,d)}),u.receiveShadow=!0,u.castShadow=t,s.add(u)}}return{add:n,box:i,cyl:r,rod:o,bake:a}}function o3(s){let t=new dn({color:15127463,roughness:1});t.onBeforeCompile=c=>{c.vertexShader=`varying vec3 bedLoc;
`+c.vertexShader.replace("#include <begin_vertex>",`#include <begin_vertex>
bedLoc=position;`),c.fragmentShader=`varying vec3 bedLoc;
`+c.fragmentShader.replace("#include <color_fragment>",`
  #include <color_fragment>
  vec2 p=bedLoc.xz;
  float ridge=p.x*33.0+p.y*8.3+3.2*sin(p.y*3.15+p.x*2.3)+sin(p.y*6.4+p.x*5.1);
  float w=.98+.066*sin(ridge)+.029*sin(ridge*2.)+.065*sin(p.x*3.+p.y*5.)+.034*sin(p.x*10.-p.y*4.);
  w+=.1*fract(52.982*fract(dot(p,vec2(21.14142,32.563))));
  w*=.96+.08*smoothstep(1.12,2.85,abs(p.x));
  diffuseColor.rgb*=w;
 `)};let e=new un(175,375,210,280);e.rotateX(-Gr/2);let n=e.attributes.position;for(let c=0;c<n.count;c++){let l=n.getX(c),h=n.getZ(c);n.setY(c,-.53-Math.max(0,Math.abs(l)-1.25)*(.151+.046*Oe(h*.76+l*.58)+.031*Oe(l*2.9-h*.1))-.025*Oe(l*4+h*2.4))}e.computeVertexNormals();let i=new we(e,t);i.receiveShadow=!0,s.add(i);let{box:r,add:o,bake:a}=Yl(s,!1);for(let c=0;c<5e3;c++){let l=ve(-2.55,2.55),h=ve(-44,62),u=ve(.028,.159);if(Math.abs(l)>1.6&&oa()<.62)continue;let f=-.518-Math.max(0,Math.abs(l)-1.25)*(.151+.046*Oe(h*.76+l*.58)+.031*Oe(l*2.9-h*.1));o(Cf,l,f,h,u,u*ve(.32,.85),u*ve(.49,1.45),Hs([14075043,11445141,8746600,5530981,8418663,7573640]),ve(-.4,.4),ve(0,6),0,Lm)}for(let c=-204;c<=204;c++){let l=c*.755;if(r(0,-.35,l,2.49,.164,.265,Hs([5323565,6175780,4667441,6305062]),0,ve(-.014,.014)),!(Math.abs(l)>71))for(let h of[-.72,.72]){r(h,-.258,l,.325,.034,.198,5591637);for(let u of[-.12,.12])o(Wr,h+u,-.228,l,.038,.05,.038,10130311)}}for(let c of[-.72,.72])r(c,-.224,0,.179,.04,310,4401953),r(c,-.178,0,.057,.09,310,8735025),r(c,-.125,0,.113,.05,310,4404794),r(c,-.099,0,.094,.006,310,16774347,0,0,0,r3);a()}function a3(s){let{box:a,add:c,cyl:l,rod:h,bake:u}=Yl(s),f;for(let d=-8;d<9;d++){let x=10.27+d*20,g=Math.abs(d)<=3,p=d===-1||d===0?1.024:-.26;l(-2.42,p-.49,x,.314,1,10593177),l(-2.42,p+.14,x,.216,.28,2114647),l(-2.42,p+.7,x,.172,.93,3307638),l(-2.42,3.54+p*.5,x,.109,7.08-p,5794165);for(let _ of[p+.32,p+.91,p+1.16,5.49,6.13,6.74,7.02])l(-2.42,_,x,.139,.083,2114647);if(l(-2.42,p+1.23,x,.116,.076,14394462),l(-2.42,7.13,x,.129,.07,16511444),a(-1,6.65,x,3.67,.105,.116,2114647),h([-2.42,5.48,x],[-.55,6.66,x],.049,5794165),h([-2.42,7.03,x],[.63,6.71,x],.022,2114647),h([-2.42,5.45,x],[.1,5.45,x],.029,5794165),h([-1.11,6.31,x],[-.66,5.45,x],.025,2114647),l(0,6.49,x,.029,.34,2114647),g){for(let _=0;_<6;_++)l(0,6.49+_*.033,x,.077,.019,16511444),h([-2.42+.11+_*.036,5.45,x],[-2.42+.13+_*.036,5.45,x],.071,16511444);a(-2.42,p+1.72,x,.234,.405,.22,16511444),a(-2.42+.01,p+1.83,x,.238,.065,.23,12993580);for(let _=0;_<6;_++)a(-2.42+.015,3.51+_*.33,x,.088,.044,.41,2114647);for(let _ of[6.01,6.74]){a(-2.42-.49,_,x,1.54,.092,.116,5794165);for(let T=0;T<3;T++)l(-2.42-.36-T*.356,_+.102,x,.057,.212,16511444),l(-2.42-.36-T*.356,_+.173,x,.078,.061,2114647)}}if(f!==void 0){let _=function(T,v,F,E,b){let A=[T,v,f];for(let y=1;y<=12;y++){let S=y/12,P=[T,v-4*F*S*(1-S),f+20*S];h(A,P,E,1254709,If,Wr),A=P,b&&y%2===1&&h(P,[0,5.45,P[2]],.0085,1254709,If,Wr)}};h([0,5.45,f],[0,5.45,x],.017,1254709,If,Wr),_(0,6.32,.57,.014,!0),g&&d>-3&&(_(-2.42-.36,6.95,.29,.013),_(-2.42-.72,6.95,.43,.016))}f=x}u()}function c3(s){let{add:t,box:e,cyl:n,rod:i,bake:r}=Yl(s,!1),o=13781045,a=16774617,c=2375250,l=9748046,h=new Us(1,1),u=h.attributes.position;for(let A=0;A<u.count;A++){let y=u.getX(A),S=u.getY(A),P=u.getZ(A),j=.96+.101*Oe(y*33+P*5+S*2)+.065*Oe(S*18+P*22-y*6);u.setXYZ(A,y*j,Math.min(.71,S*j)+y*.14,P*j)}h.computeVertexNormals();let f=document.createElement("canvas");f.width=f.height=224;let d=f.getContext("2d");function m(A,y,S,P){for(let j=0;j<22;j++){let Q=ve(0,Ui),G=ve(.09,1.06)*S,B=Math.round(Math.min(255,P*ve(.74,1.21)));d.fillStyle="rgb("+B+","+B+","+Math.floor(B*.9)+")",d.beginPath(),d.ellipse(A+G*Je(Q),y+.78*G*Oe(Q),S*ve(.17,.46),S*ve(.08,.32),Q,0,Ui),d.fill()}}for(let A=0;A<159;A++){let y=A*2.4,S=1-Math.sqrt(oa()),P=104+Je(y)*91*S,j=121+Oe(y)*90*S;m(P,j,ve(9,29),Math.max(75,231-j*.8))}let x=new zi(f);x.anisotropy=4;let g=new mi({map:x,side:Ve,alphaTest:.39}),p=new un(1,1),_=new dn({vertexColors:!0,roughness:1,side:Ve});function T(A,y,S,P,j){let Q=j?118:81,G=j?27:18,B=[],ot=[],It=[],rt=At=>S*(.978+.078*Je(5*At)+.049*Oe(8*At+.7)+.043*Oe(19*At+.15)+.032*Je(33*At));function Pt(At,Ht){let ct=Je(Ht)*At*rt(Ht),Mt=Oe(Ht)*At*rt(Ht)*.78,kt=j?Math.min(1,Math.max(0,(At-.37)*2.1)):1,Nt=Oe(ct*1.22+Mt*.48)*.067+Je(Mt*1.43)*.039+.044*Je(ct*4.2-Mt)+.11*Oe(6.2*Ht+At*1.3)+.051*Je(Ht*21+At*22),Zt=P*(1-At*At*(.68+.39*At*At)+Nt*kt)-.05;return[A+ct,Zt,y+Mt]}for(let At=0;At<=G;At++)for(let Ht=0;Ht<=Q;Ht++){let ct=Ui*Ht/Q,Mt=At/G,kt=Pt(Mt,ct);At===G&&(kt[1]=-2.6),B.push(...kt);let Nt=Gs(j?9550158:3631431).lerp(Gs(4550978),Math.min(1,Mt*.6+ve(-.14,.14)));if(Mt>.775&&Nt.lerp(Gs(7960426),Math.min(1,(Mt-.775)*8)),ot.push(...Nt.multiplyScalar(ve(.83,1.18)).toArray()),Ht>0&&At>0){let Zt=B.length/3-1;It.push(Zt-1,Zt-Q-2,Zt,Zt,Zt-Q-2,Zt-Q-1)}}let xt=new de;xt.setIndex(It),xt.setAttribute("position",new $t(B,3)),xt.setAttribute("color",new $t(ot,3)),xt.computeVertexNormals(),s.add(new we(xt,_));for(let At=0;At<(j?139:66);At++){let Ht=At*2.39998,ct=ve(.816,1.04),[Mt,kt,Nt]=Pt(ct,Ht),Zt=S*ve(.023,.113),nt=Math.max(-.26,kt*.52),Et=Gs(Hs([5922395,9011063,4475225,5395285,7828589])).multiplyScalar(ve(.78,1.32));if(t(h,Mt,nt-.182,Nt,Zt,Math.max(.33,kt*.57+Zt*ve(.48,1.34)),Zt*ve(.57,1.28),Et,ve(-.35,.35),Ht,ve(-.37,.37),Lm),j&&ct<.87)for(let ie=0;ie<3;ie++)t(p,Mt+ve(-.4,.3),Math.max(.24,kt*.96+Zt*.56),Nt+ve(-.3,.4),.59,.41,1,9349180,-.4,ie*2,Ht,g)}let Wt=j?452:360;for(let At=0;At<Wt;At++){let Ht=At*2.4,ct=Math.sqrt(oa())*.91,[Mt,kt,Nt]=Pt(ct,Ht);if(kt<.38||j&&(ct<.37||Mt<A-.9&&Mt>A-4.86&&Nt<y+2.56&&Nt>y-.6))continue;let Zt=j&&Oe(Ht)>.04,nt=j?Zt?ve(.26,.69):ve(.67,2.8):ve(.9,2.84)*Math.min(1.45,P*.21),Et=nt*ve(.55,1.53);j&&Zt&&Mt>A+2.2&&(nt*=1.6);let ie=Hs(j?Zt?[8760625,8302152,11123779,6399285]:[2848840,3638601,874814,6327608]:[1332296,2779202,2449993,2316856,3300939]),st=Gs(ie).multiplyScalar(ve(.78,1.55));t(Cf,Mt,kt+nt*.28,Nt,Et*.39,nt*.43,Et*.42,st.clone().multiplyScalar(.68),ve(-.19,.19),Ht,ve(-.2,.2));for(let ft=0;ft<4;ft++){let k=ft*Gr*.5+Ht+.3*Je(At*ft);t(p,Mt+Je(k)*.22*Et,kt+nt*ve(.35,.73),Nt+Oe(k)*.22*Et,Et*ve(1.26,1.62),nt*1.19,1,st.clone().multiplyScalar(ve(.8,1.42)),-ve(.18,.9),k+ve(.31,.92),ve(-.57,.57),g)}if(j&&Zt)for(let ft=0;ft<6;ft++){let k=Hs([16776421,16572077,16772994,16686175]);t(Cf,Mt+ve(-.38,.38),kt+nt*.86,Nt+ve(-.25,.24),.045,.032,.047,k)}}}let v=11,F=-61;T(v,F,6.61,2.48,!0);for(let[A,y,S,P]of[[-46,-103,21,6],[88,-79,19,6],[-91,-17,29,10],[-47,90,18,6],[43,116,15,4],[135,3,21,7]])T(A,y,S,P);let E=new An(.938,1.51,1,32);t(E,v,5.46,F,1,7.12,1,a);for(let[A,y,S,P]of[[2.32,1.66,10259832,.69],[2.75,1.48,c,.17],[7.8,1.095,o,.93],[8.91,1.08,c,.28],[9.18,1.53,a,.28],[9.39,1.58,c,.14],[9.56,.88,o,.24],[10.28,.824,10739690,1.29],[11,.96,c,.24]])n(v,A,F,y,P,S,Cm);t(new An(.136,1.09,.86,24),v,11.53,F,1,1,1,o),n(v,12.4,F,.052,1.19,c);for(let A=1;A<27;A++)A>=20&&A<=23||n(v,2.085+A*.25,F,1.515-.02008*A,.013,13876901,Cm);n(v,11.94,F,.19,.21,c),t(Nf,v,12.97,F,.104,.104,.104,15904065);for(let A=0;A<15;A++){let y=A*.32;e(v+Oe(y)*1.57,2.644,F+Je(y)*1.57,.54,.31,.39,13745311,0,y,0)}for(let A=0;A<3;A++){let y=F+1.41-A*.109;for(let S of[-.3,.3])e(v,3.8+A*1.38+S,y,.5,.061,.126,14865090);e(v,3.8+A*1.38,y+.049,.035,.557,.029,a)}for(let A=0;A<16;A++){let y=A*Ui/16;e(v+Oe(y)*1.16,8.833,F+Je(y)*1.16,.106,.478,.16,a,.44,y,0)}for(let A=0;A<10;A++){let y=v-4.5+A*.445;e(y,2.54,F+2.47,.077,.819,.085,a)}for(let A of[2.65,2.92])e(v-2.5,A,F+2.47,4.15,.048,.063,a);e(v-3.8,3.889,F+.49,.32,1.12,.38,8676953),e(v-3.8,4.45,F+.49,.44,.119,.43,c);for(let A=0;A<5;A++)e(v+1.57+A*.44,2.245,F+1.18,.61,.56,.72,12958362,0,A*.3,0);for(let A=0;A<16;A++){let y=Ui*A/16;n(v+Je(y)*1.47,9.84,F+Oe(y)*1.47,.021,.79,c,Wr),A%2===0&&n(v+Je(y)*.815,10.31,F+Oe(y)*.815,.042,1.37,c,Wr)}for(let A of[9.79,10.21])t(new si(1.47,.035,5,40),v,A,F,1,1,1,c,Gr*.5);for(let A=0;A<3;A++)e(v,3.8+A*1.38,F+1.39-A*.113,.33,.59,.082,c);e(v-2.57,2.65,F+1.1,3.36,1.58,1.97,a);for(let A of[-1,1])e(v-2.57,3.69,F+1.1+A*.61,3.87,.18,1.55,o,A*.58);for(let A=0;A<3;A++)e(v-3.62+A,2.97,F+2.1,.47,.69,.07,c),e(v-3.62+A,3.28,F+2.18,.63,.09,.19,o),e(v-3.62+A,2.986,F+2.16,.067,.61,.046,a);let b=new we(new An(.832,.832,.92,24),Nm);b.position.set(v,10.33,F),s.add(b);for(let A=0;A<3;A++){let y=[],S=[],P=[];for(let G=0;G<=1152;G++){let B=Ui*G/1152,ot=[165,193,223][A]+Oe(B*17)*5,It=(.28+.31*Je(B*7+A*1.42)+.18*Oe(B*17-A*8)+.082*Je(B*49+A*.4)+.047*Je(B*91)+.022*Oe(B*174)+.009*Je(B*379))*[7.8,14,19][A]+A*1.26;for(let rt=0;rt<3;rt++){let Pt=[-.08,.48,1][rt];if(y.push((ot+rt*6)*Oe(B),rt===0?-4:Pt*It,(ot+rt*6)*Je(B)),S.push(...Gs([2122651,5932723,6986459][A]).multiplyScalar(.66+Pt*.42+.11*Oe(B*54)).toArray()),G>0&&rt>0){let xt=G*3+rt;P.push(xt-4,xt,xt-1,xt-4,xt-3,xt)}}}let Q=new de;Q.setIndex(P),Q.setAttribute("position",new $t(y,3)),Q.setAttribute("color",new $t(S,3)),Q.computeVertexNormals(),s.add(new we(Q,new mi({vertexColors:!0,side:Ve})))}return r(),(A,y)=>{let S=Math.pow(Math.max(0,Je(A*1.38)),16);Nm.color.setRGB(.84+y*(1+S*11),.75+y*(.57+S*4),.41+y*.3)}}function l3(s){let t=[];for(let[e,n,i,r]of[[14.3,-22,.52,-.69],[27,-38,.71,-.4],[41.3,-95,1.3,.19],[45,17,1.2,1.88],[-34,-25,1.05,-1.1],[-15,39,.89,.5],[32,55,1.09,0]]){let o=new _n;o.position.set(e,0,n),o.scale.setScalar(i),s.add(o),t.push(o);let{rod:a,add:c,box:l,bake:h}=Yl(o,!1),u=new pi(1,32,12,0,Ui,Math.PI*.5,Math.PI*.5),f=u.attributes.position;for(let d=0;d<f.count;d++){let m=f.getX(d),x=f.getY(d),g=f.getZ(d);f.setXYZ(d,m*2.61,.454+x*.68+m*m*.34,g*(1-m*m*.54)*.717)}u.computeVertexNormals(),c(u,0,0,0,1,1,1,16774623),c(u,0,-.125,0,1.005,1.1,1.016,2512738),c(Nf,0,.435,0,2.45,.098,.66,11825480),l(-.43,.621,0,1.47,.295,.844,16776426),l(-.43,.692,0,1.45,.119,.855,2508642),l(-.43,.818,0,1.51,.083,.893,16379587),a([.16,.99,0],[1.99,1.12,0],.032,8475959),a([.16,6.85,0],[.961,6.66,.117],.079,15684159);for(let d=0;d<10;d++){let m=d*.2-1;for(let x of[-1,1]){let g=p=>[p*2.58,.472+p*p*.34,x*.73*Math.sqrt(1-p*p)*(1-.54*p*p)];a(g(m),g(m+.2),.043,12285244)}}a([.15,.32,0],[.15,6.89,0],.042,15917244),a([-2.21,.57,0],[.15,6.8,0],.01,3753817);for(let d of[-1,1]){let m=new un(1,1,15,9),x=m.attributes.position;for(let g=0;g<x.count;g++){let p=x.getX(g)+.5,_=x.getY(g)+.5;x.setXYZ(g,.14+d*(p*(1-_)*(d<0?2.15:1.73)+.075),.94+(d<0?5.75:5.1)*_+.165*p,.55*Oe(p*Gr)*(1-_))}m.computeVertexNormals(),o.add(new we(m,new mi({side:Ve,color:16776173,emissive:3289137})))}o.rotation.y=r,h()}return e=>{t.forEach((n,i)=>{n.position.y=-.041+.027*Oe(e*1.7+i),n.rotation.x=.063*Oe(e*.91+i),n.rotation.z=.021*Je(e*1.34+i)})}}function h3(s){let t=[],e=new mi({color:16317439,side:Ve}),n=new un(1,1,5,1),i=n.attributes.position;for(let r=0;r<i.count;r++){let o=i.getX(r)+.5;i.setXYZ(r,.72*o,.22*Oe(o*Gr)-.073*o,-.151*o+i.getY(r)*(.274-.245*o))}n.computeVertexNormals();for(let r=0;r<18;r++){let o=new _n,a=new we(n,e),c=new we(n,e);a.scale.x=-1,o.add(a,c);let l=new we(Nf,e);l.scale.set(.108,.075,.328),o.add(l),s.add(o),t.push({g:o,l:a,rr:c,phase:ve(0,Ui),a:ve(0,Ui),y:ve(5.4,11.5),x:ve(-8,18),z:ve(-47,-12)})}return r=>{t.forEach(({g:o,l:a,rr:c,phase:l,a:h,y:u,x:f,z:d},m)=>{let x=r*(.095+.011*(m%3))+h;o.position.set(f+Je(x)*17,u+Oe(x*3)*.73,d+Oe(x)*12.7),o.rotation.set(0,-x,-.17+.08*Je(x*3)),a.rotation.z=-(c.rotation.z=.13+Oe(r*4.8+l)*(.13+.53*Math.pow(Math.max(0,Oe(r*1.3+h)),2)))})}}function Om(s){o3(s),a3(s);let t=[c3(s),l3(s),h3(s)];return(e,n)=>t.forEach(i=>i(e,n))}var aa=new z;function Xn(s,t,e,n,i,r){let o=2*Math.PI*i/4,a=Math.max(r-2*i,0),c=Math.PI/4;aa.copy(t),aa[n]=0,aa.normalize();let l=.5*o/(o+a),h=1-aa.angleTo(s)/c;return Math.sign(aa[e])===1?h*l:a/(o+a)+l+l*(1-h)}var Hr=class extends zn{constructor(t=1,e=1,n=1,i=2,r=.1){if(i=i*2+1,r=Math.min(t/2,e/2,n/2,r),super(1,1,1,i,i,i),i===1)return;let o=this.toNonIndexed();this.index=null,this.attributes.position=o.attributes.position,this.attributes.normal=o.attributes.normal,this.attributes.uv=o.attributes.uv;let a=new z,c=new z,l=new z(t,e,n).divideScalar(2).subScalar(r),h=this.attributes.position.array,u=this.attributes.normal.array,f=this.attributes.uv.array,d=h.length/6,m=new z,x=.5/i;for(let g=0,p=0;g<h.length;g+=3,p+=2)switch(a.fromArray(h,g),c.copy(a),c.x-=Math.sign(c.x)*x,c.y-=Math.sign(c.y)*x,c.z-=Math.sign(c.z)*x,c.normalize(),h[g+0]=l.x*Math.sign(a.x)+c.x*r,h[g+1]=l.y*Math.sign(a.y)+c.y*r,h[g+2]=l.z*Math.sign(a.z)+c.z*r,u[g+0]=c.x,u[g+1]=c.y,u[g+2]=c.z,Math.floor(g/d)){case 0:m.set(1,0,0),f[p+0]=Xn(m,c,"z","y",r,n),f[p+1]=1-Xn(m,c,"y","z",r,e);break;case 1:m.set(-1,0,0),f[p+0]=1-Xn(m,c,"z","y",r,n),f[p+1]=1-Xn(m,c,"y","z",r,e);break;case 2:m.set(0,1,0),f[p+0]=1-Xn(m,c,"x","z",r,t),f[p+1]=Xn(m,c,"z","x",r,n);break;case 3:m.set(0,-1,0),f[p+0]=1-Xn(m,c,"x","z",r,t),f[p+1]=1-Xn(m,c,"z","x",r,n);break;case 4:m.set(0,0,1),f[p+0]=1-Xn(m,c,"x","y",r,t),f[p+1]=1-Xn(m,c,"y","x",r,e);break;case 5:m.set(0,0,-1),f[p+0]=Xn(m,c,"x","y",r,t),f[p+1]=1-Xn(m,c,"y","x",r,e);break}}};function zm(){let s=is,t=Math.PI,e=2*t,n=(...C)=>new s.Vector3(...C),i=new s.Group;i.name=__SN;let r=288083,o=542009,a=1195064,c=16773320,l=14272928,h=1254191,u=3360852,f=8624285,d=15776866,m=11958840,x=14082270,g=2503740,p=11690804,_=6567978,T={value:0},v={value:0};function F(C,D,q){let it=new s.MeshStandardMaterial({vertexColors:!0,roughness:D,metalness:q,transparent:C===2,depthWrite:C!==2,side:C===2?s.DoubleSide:s.FrontSide});return it.forceSinglePass=!0,it.customProgramCacheKey=()=>"shiokaze_"+C,it.onBeforeCompile=ht=>{ht.uniforms.uDusk=T,ht.uniforms.uTide=v,ht.vertexShader=`varying vec3 vCar;
`+ht.vertexShader.replace("#include <begin_vertex>",`#include <begin_vertex>
vCar = position;`),ht.fragmentShader=`uniform float uDusk, uTide; varying vec3 vCar;
`+ht.fragmentShader.replace("#include <opaque_fragment>",`
        vec3 rayCar = normalize(vViewPosition);
        vec3 rCar = inverseTransformDirection(reflect(-rayCar,normal),viewMatrix);
        float fCar = pow(1.-abs(clamp(dot(normal,rayCar),-1.,1.)),3.);
        float dayCar = 1.-.90*uDusk;
        float hCar = rCar.y;
        vec3 seaCar = mix(vec3(.03,.19,.24),vec3(.55,.93,1.),smoothstep(-.28,.01,hCar));
        vec3 skyCar = mix(vec3(.92,1.,1.),vec3(.10,.46,.84),smoothstep(.00,.42,hCar));
        vec3 envCar = mix(seaCar,skyCar,smoothstep(-.02,.02,hCar))*dayCar;
        #if ${C} == 2
          float yf = clamp((vCar.y-1.87)*.74,0.,1.);
          float ridge = .024*sin(rCar.x*25.+rCar.z*31.) + .02*sin(rCar.x*74.-rCar.z*18.);
          float mountain = smoothstep(-.02,.028,hCar-ridge-.015);
          float shine = fract((vCar.z+vCar.x)*.31-vCar.y*.16+rCar.x*.55+rCar.z*.28);
          float glint = smoothstep(.62,.65,shine)*(1.-smoothstep(.735,.75,shine))
                      + .6*smoothstep(.765,.775,shine)*(1.-smoothstep(.79,.80,shine));
          vec3 tint = mix(vec3(.052,.26,.31),vec3(.012,.043,.085),yf);
          tint += (.09+.34*fCar)*envCar*(.52+.48*mountain);
          tint += vec3(.15,.21,.23)*glint*(.25+.75*yf);
          tint += .21*vec3(.4,.81,.9)*(1.-smoothstep(.0,.042,abs(hCar-.02-ridge*.4)));
          outgoingLight = tint*dayCar + outgoingLight*.16;
          diffuseColor.a = clamp(.64+.12*yf+.35*fCar-.38*uDusk+.07*glint,.22,.94);
        #elif ${C} == 1
          float polish = .26+.35*smoothstep(-.04,.01,hCar) + .42*pow(max(0.,1.-abs(hCar-.12)),18.);
          outgoingLight += diffuseColor.rgb*(envCar*polish+.12*dayCar) + envCar*.25*fCar;
        #else
          float skirt = smoothstep(.62,1.36,vCar.y);
          float eave = smoothstep(3.02,3.48,vCar.y)*(1.-smoothstep(3.48,3.65,vCar.y));
          float waist = smoothstep(1.64,1.83,vCar.y)*(1.-smoothstep(1.83,1.90,vCar.y));
          outgoingLight *= (.76+.24*skirt)*(1.-.27*eave-.11*waist);
          float shore = 1.-smoothstep(1.03,1.92,vCar.y);
          float aCar = 7.4*(vCar.x+vCar.z) + 15.*vCar.y + sin(vCar.z*5.8+vCar.x*9.-uTide);
          float bCar = 22.*vCar.y + sin(vCar.x*7.5-vCar.z*6.2+uTide*.6);
          float ripple = pow(.5+.25*sin(aCar+uTide)+.25*sin(bCar-uTide*.78),5.);
          outgoingLight += dayCar*shore*vec3(.015,.070,.082)*(.18+ripple);
          outgoingLight += envCar*(.021+.18*fCar)*skirt;
        #endif
        #include <opaque_fragment>`)},it}let E=F(0,.36,.1),b=F(1,.24,.53),A=F(2,.17,.14),y=new s.MeshStandardMaterial({vertexColors:!0,roughness:.69,metalness:.07}),S=new s.MeshStandardMaterial({vertexColors:!0,roughness:.56});S.onBeforeCompile=C=>{C.uniforms.uDusk=T,C.fragmentShader=`uniform float uDusk;
`+C.fragmentShader.replace("#include <opaque_fragment>",`
      outgoingLight += diffuseColor.rgb * vec3(.32,.17,.062)*(.75+2.65*uDusk);
      #include <opaque_fragment>`)};let P=new s.MeshBasicMaterial({vertexColors:!0}),j=new s.MeshBasicMaterial({color:16773046}),Q=new s.MeshBasicMaterial({color:16732981});function G(C,D,q){let it=document.createElement("canvas");it.width=C,it.height=D;let qt=it.getContext("2d");q(qt,C,D);let ht=new s.CanvasTexture(it);ht.colorSpace=s.SRGBColorSpace,ht.anisotropy=4,__texreg.set(ht,{c:it,x:qt,d:q,w:C,h:D,t:ht});return ht}let B=C=>new s.MeshBasicMaterial({map:C,transparent:!0,depthWrite:!1}),ot='"Yu Mincho","Hiragino Mincho ProN","Noto Serif CJK JP","Microsoft YaHei",serif',It=new s.MeshBasicMaterial({map:G(1024,256,(C,D,q)=>{C.fillStyle="#0e2228",C.fillRect(0,0,D,q);for(let it=0;it<q;it+=5)C.fillStyle="rgba(255,240,191,.055)",C.fillRect(0,it,D,1);C.textAlign="center",C.fillStyle="#fff3cc",C.shadowColor="#ffd581",C.shadowBlur=12;let __c=Array.from(__SN),__n=__c.length||1,__st=Math.min(170,720/__n),__fs=Math.min(143,Math.round(__st*.84));C.font="bold "+__fs+"px "+ot,__c.forEach((it,ht)=>C.fillText(it,512+(ht-(__n-1)/2)*__st,151)),C.font="bold 40px Georgia,serif",C.fillStyle="#e7bd7b",C.fillText(__sp2(__SD),512,219),C.fillRect(127,200,104,3),C.fillRect(793,200,104,3)})}),rt=new s.MeshBasicMaterial({map:G(512,512,C=>{C.translate(256,256),C.fillStyle="#103540",C.fillRect(-256,-256,512,512);function D(it,ht,Ct,zt){C.fillStyle=zt,C.beginPath(),C.arc(it,ht,Ct,0,e),C.fill()}D(0,0,240,"#e8b661"),D(0,0,233,"#11535a"),C.save(),C.beginPath(),C.arc(0,0,218,0,e),C.clip();let q=C.createLinearGradient(0,-200,0,190);q.addColorStop(0,"#15586b"),q.addColorStop(.5,"#57bfc5"),q.addColorStop(.52,"#03505c"),q.addColorStop(1,"#16363d"),C.fillStyle=q,C.fillRect(-225,-225,450,450),D(0,-39,103,"#f8a44b"),D(0,-47,94,"#ffd77b");for(let it=0;it<5;it++){C.beginPath(),C.moveTo(-242,10+it*26);for(let ht=-242;ht<243;ht+=2)C.lineTo(ht,10+it*26+14*Math.sin(.022*ht+it));C.strokeStyle=it%2?"#50c9c2":"#fff5cd",C.lineWidth=10-it,C.stroke()}C.beginPath(),C.moveTo(-193,-109),C.bezierCurveTo(-115,-120,-13,-58,0,-34),C.bezierCurveTo(58,-108,152,-131,204,-109),C.bezierCurveTo(102,-108,28,-53,0,-8),C.bezierCurveTo(-40,-66,-109,-98,-193,-109),C.fillStyle="#fff4d5",C.fill(),C.restore(),C.font="bold 50px Georgia",C.textAlign="center",C.fillStyle="#ffdfad",C.fillText("217",0,183)})}),Pt=B(G(1024,220,C=>{C.fillStyle="#ffe098",C.textAlign="center",C.font="bold "+__fit(C,__SN,900,105,ot,1)+"px "+ot,C.fillText(__SN,512,104),C.font="bold 48px Georgia",C.fillText(__sp2(__SD),512,183),[55,785].forEach(D=>{C.fillRect(D,49,184,6),C.fillRect(D+25,70,134,4)})})),xt=B(G(512,192,C=>{C.font="bold 145px Georgia",C.textAlign="center",C.fillStyle="#ffdf9c",C.fillText("2 1 7",256,144)})),Wt=new s.MeshBasicMaterial({map:G(128,128,C=>{let D=C.createRadialGradient(64,64,0,64,64,64);D.addColorStop(0,"#fff7c8"),D.addColorStop(.16,"#ffbf6eac"),D.addColorStop(.42,"#ffae4c40"),D.addColorStop(1,"#ff932700"),C.fillStyle=D,C.fillRect(0,0,128,128)}),transparent:!0,depthWrite:!1,blending:s.AdditiveBlending}),At=new Map,Ht=new s.Matrix4,ct=new Map;function Mt(C){ct.has(C)||ct.set(C,new Map),At=ct.get(C)}function kt(C,D,q,it,ht,Ct,zt){let oe=Ht,ee=new s.Matrix4().makeRotationFromEuler(new s.Euler(it,ht,Ct));ee.setPosition(C,D,q),Ht=oe.clone().multiply(ee),zt(),Ht=oe}function Nt(C,D,q=16777215){At.has(D)||At.set(D,{p:[],n:[],c:[],u:[],i:[]});let it=At.get(D),ht=it.p.length/3,Ct=new s.Color(q),zt=n(),{position:oe,normal:ee,uv:pe}=C.attributes;for(let Me=0;Me<oe.count;Me++)zt.fromBufferAttribute(oe,Me).applyMatrix4(Ht),it.p.push(zt.x,zt.y,zt.z),zt.fromBufferAttribute(ee,Me).transformDirection(Ht),it.n.push(zt.x,zt.y,zt.z),it.c.push(Ct.r,Ct.g,Ct.b),pe?it.u.push(pe.getX(Me),pe.getY(Me)):it.u.push(0,0);let xe=C.index?.array;if(xe)for(let Me=0;Me<xe.length;Me++)it.i.push(ht+xe[Me]);else for(let Me=0;Me<oe.count;Me++)it.i.push(ht+Me)}function Zt(C){let D=new s.Group;D.name=C;for(let[q,it]of ct.get(C)){let ht=new s.BufferGeometry;for(let[zt,oe,ee]of[["position",it.p,3],["normal",it.n,3],["color",it.c,3],["uv",it.u,2]])zt==="uv"&&!q.map||zt==="color"&&!q.vertexColors||ht.setAttribute(zt,new s.Float32BufferAttribute(oe,ee));ht.setIndex(it.i);let Ct=new s.Mesh(ht,q);Ct.castShadow=Ct.receiveShadow=q===b||q===y||q===E,Ct.renderOrder=q===A?1:q===Wt?3:q.transparent?2:0,D.add(Ct)}return ct.delete(C),D}let nt=(C,D,q,it,ht,Ct,zt,oe,ee=0)=>{let pe=ee?new Hr(Ct,zt,oe,1,ee):new s.BoxGeometry(Ct,zt,oe);Nt(pe.translate(q,it,ht),C,D)};function Et(C,D,q,it,ht=.018,Ct=8,zt=ht){let oe=n(...q),ee=n(...it),pe=ee.clone().sub(oe),xe=new s.CylinderGeometry(zt,ht,pe.length(),Ct);xe.applyQuaternion(new s.Quaternion().setFromUnitVectors(n(0,1,0),pe.normalize())),Nt(xe.translate(...oe.lerp(ee,.5)),C,D)}function ie(C,D,q,it=.018,ht=16){Nt(new s.TubeGeometry(new s.CatmullRomCurve3(q.map(Ct=>n(...Ct))),ht,it,6,!1),C,D)}function st(C,D,q,it,ht,Ct,zt=16777215){Nt(new s.PlaneGeometry(ht,Ct).translate(D,q,it),C,zt)}function ft(C,D,q,it,ht,Ct,zt=32){Nt(new s.CircleGeometry(Ct,zt).translate(q,it,ht),C,D)}function k(C,D,q,it,ht,Ct,zt,oe=32,ee=6){Nt(new s.TorusGeometry(Ct,zt,ee,oe).translate(q,it,ht),C,D)}function Dt(C,D,q,it){let ht=new s.BufferGeometry;ht.setAttribute("position",new s.Float32BufferAttribute(q,3)),ht.setIndex(it),ht.computeVertexNormals(),Nt(ht,C,D)}function vt(C,D,q,it=!0,ht=!1){let Ct=q[0].length,zt=[],oe=[];for(let ee of q)for(let pe of ee)zt.push(...pe);for(let ee=1;ee<q.length;ee++)for(let pe=0;pe<Ct-(it?0:1);pe++){let xe=(ee-1)*Ct+pe,Me=(ee-1)*Ct+(pe+1)%Ct;ht?oe.push(xe,xe+Ct,Me,Me,xe+Ct,Me+Ct):oe.push(xe,Me,xe+Ct,Me,Me+Ct,xe+Ct)}Dt(C,D,zt,oe)}function H(C,D,q,it=4){let ht=[];for(let Ct=0;Ct<4;Ct++)for(let zt=0;zt<=it;zt++){let oe=(Ct+zt/it)*t/2;ht.push([(Ct===0||Ct===3?C/2-q:-C/2+q)+q*Math.cos(oe),(Ct<2?D/2-q:-D/2+q)+q*Math.sin(oe)])}return ht}function Ft(C,D,q,it,ht,Ct,zt,oe){let ee=H(Ct,zt,oe),pe=[],xe=[];for(let[Me,Sn]of ee)pe.push(q+Me,it+Sn,ht);for(let Me=2;Me<ee.length;Me++)xe.push(0,Me-1,Me);Dt(C,D,pe,xe)}function Kt(C,D,q,it,ht,Ct,zt,oe,ee,pe){let xe=(Me,Sn)=>H(Ct-2*Me,zt-2*Me,Math.max(.006,oe-Me)).map(([kn,Kn])=>[q+kn,it+Kn,ht+Sn]);vt(C,D,[xe(0,0),xe(ee*.28,pe),xe(ee*.83,pe),xe(ee,pe*.19)])}function Jt(C,D,q,it,ht,Ct,zt,oe,ee,pe,xe,Me,Sn=!1){function kn(Vt,Yt){let re=new Yt;return Vt.forEach(([ae,ge],_e)=>_e?re.lineTo(ae,ge):re.moveTo(ae,ge)),re.closePath(),re}let Kn=kn([[-q/2,-it/2],[q/2,-it/2],[q/2,it/2],[-q/2,it/2]].map(([Vt,Yt])=>[Vt+C,Yt+D]),s.Shape),xi=H(zt-.1,oe-.1,ee-.05).map(([Vt,Yt])=>[Vt+ht,Yt+Ct]);Kn.holes.push(kn(xi.reverse(),s.Path));let N=new s.ShapeGeometry(Kn);Nt(N,E,pe);let X=q<.7,ut=X?.023:.075,pt=N.clone().translate(0,0,-ut);pt.index.array.reverse(),pt.computeVertexNormals(),Nt(pt,S,xe),Kt(E,Me,ht,Ct,.001,zt,oe,ee,.053,.033),Kt(b,Sn?d:x,ht,Ct,.022,zt-.075,oe-.075,ee-.036,.018,.013),Kt(y,h,ht,Ct,.008,zt-.105,oe-.105,ee-.052,.027,.016);let tt=Vt=>H(zt-.149,oe-.149,Math.max(.014,ee-.075)).map(([Yt,re])=>[ht+Yt,Ct+re,Vt]);vt(S,_,[tt(.012),tt(-ut-.002)]),Ft(A,3762809,ht,Ct,-.011,zt-.14,oe-.14,Math.max(.018,ee-.068)),kt(ht,Ct,-ut-.002,0,t,0,()=>Kt(S,p,0,0,0,zt,oe,ee,.077,X?.009:.024))}let w=.096,R=1.4,K=(R-1.08)/(1-Math.sin(w)),Tt=R-K,bt=6.24-1.08*Math.tan(w)-K*Math.cos(w),Rt=-6.035,ne=1.855,U=3.175,et=(C,D,q=0)=>[Tt+(K+q)*Math.sin(C),D,bt+(K+q)*Math.cos(C)],dt=C=>C.slice().reverse().map(([D,q,it])=>[-D,q,it]);function $(C,D=0,q="all",it=0){let ht=[],Ct=[];for(let ee=0;ee<=9;ee++){let pe=w+(t/2-w)*ee/9;ht.push(et(pe,C,D));let xe=t/2*(1-ee/9);Ct.push([1.225+(.175+D)*Math.sin(xe),C,Rt-(.175+D)*Math.cos(xe)])}if(q==="R")return ht;if(q==="L")return dt(ht);let zt=[...dt(ht),[0,C+it,6.24+D/Math.cos(w)],...ht],oe=[...Ct,...dt(Ct)];return q==="front"?zt:q==="rear"?oe:[...zt,...oe]}let lt=(C,D,q,it="all")=>vt(C,D,q.map(([ht,Ct,zt])=>$(ht,Ct,it,zt)),it==="all"),at=[-1,1],mt=4.12,J=.67;function yt(C,D,q){kt(C*R,0,D,0,C*t/2,0,q)}Mt("Carbody"),lt(y,a,[[.694,-.105],[.715,-.065],[.76,-.04],[.84,-.016]]),lt(E,r,[[.803,-.022],[.93,-.004],[1.026,0]]),lt(b,x,[[.775,-.02],[.796,.002],[.834,.002],[.85,-.014]]),lt(b,d,[[.902,-.006],[.911,.002],[.936,.002],[.94,-.006]]),lt(E,r,[[1.024,0],[ne,0]],"front"),lt(E,r,[[1.024,0],[ne,0]],"rear"),lt(E,c,[[ne,0],[U,0]],"rear");for(let C of["R","L"])lt(E,c,[[ne,0],[U,0]],C);lt(b,d,[[1.72,.002,-.257],[1.734,.019,-.257],[1.768,.019,-.257],[1.777,.002,-.257]],"front"),lt(b,d,[[1.809,.002,-.212],[1.814,.012,-.212],[1.829,.012,-.212],[1.836,.002,-.212]],"front"),lt(b,d,[[1.72,.002],[1.734,.019],[1.768,.019],[1.777,.002]],"rear"),lt(b,d,[[1.809,.002],[1.814,.012],[1.829,.012],[1.836,.002]],"rear"),lt(E,c,[[U,0],[3.42,0],[3.52,-.022]]),lt(b,d,[[3.324,.002],[3.335,.013],[3.355,.013],[3.369,.002]]),lt(E,o,[[3.43,0],[3.487,.034],[3.529,.038],[3.541,.024]]),lt(b,x,[[3.501,.036],[3.516,.052],[3.532,.05],[3.543,.025]]),lt(E,a,[[3.535,.023],[3.571,.027],[3.591,-.01]]);let Lt=(C,D,q)=>$(C).map(([it,ht,Ct])=>[it*D,ht,Ct*q]);vt(E,6918795,[[3.574,1.004,1],[3.637,.996,.997],[3.733,.963,.989],[3.812,.909,.974],[3.87,.834,.956],[3.929,.7,.942],[3.969,.48,.932],[3.985,.19,.924],[3.989,.003,.92]].map(C=>Lt(...C))),nt(E,6918795,0,3.977,0,.025,.024,11.5),nt(y,g,0,.776,0,2.63,.25,11.95,.07),nt(S,9921356,0,.978,-.135,2.756,.091,11.837),nt(S,9921356,0,.978,5.915,2.327,.091,.263),nt(S,l,0,3.415,-.135,2.7,.15,11.837),nt(S,l,0,3.415,5.93,2.283,.15,.294),vt(S,p,[$(1.023,-.074,"front"),$(1.86,-.074,"front")],!1,!0);for(let C of["R","L"])vt(S,p,[$(1.85,-.074,C),$(3.22,-.074,C)],!1,!0);vt(S,p,[$(3.174,-.074),$(3.369,-.074)],!0,!0),vt(S,l,[$(3.337,-.073),$(3.341,-.163)],!0,!0);for(let C of at){kt(C*.54,0,6.24-.54*Math.tan(w),0,C*w,0,()=>{Jt(0,2.515,1.08/Math.cos(w),1.32,0,2.519,1.049,1.284,.158,c,l,o,!0),nt(b,m,0,3.168,.048,.996,.032,.105,.012),Et(y,g,[C*.312,1.965,.052],[-C*.172,2.476,.057],.015,7),Et(y,h,[-C*.3,2.181,.063],[-C*.045,2.784,.063],.019,7),Et(b,x,[C*.312,1.965,.059],[-C*.172,2.476,.064],.005,6),Et(b,f,[C*.312,1.965,.027],[C*.312,1.965,.082],.043,14),kt(C*.295,1.377,.003,0,0,0,()=>{Et(E,o,[0,0,-.02],[0,0,.092],.199,36,.175),k(b,d,0,0,.079,.162,.023,40),k(y,h,0,0,.1,.136,.014,36),k(b,x,0,0,.108,.125,.01,40),ft(y,16756819,0,0,.109,.12),ft(j,16777215,0,0,.111,.108);for(let ht=-3;ht<=3;ht++){let Ct=ht*.029,zt=Math.sqrt(.0117-Ct*Ct);Et(P,16768653,[Ct,-zt,.112],[Ct,zt,.112],.002,4)}st(Wt,0,0,.146,1.15,1.15)}),Et(b,f,[C*.307,1.102,0],[C*.307,1.102,.043],.084,26,.069),ft(y,11283239,C*.307,1.102,.046,.061,24),k(b,d,C*.307,1.102,.044,.065,.008,22),ft(P,16737602,C*.321,1.116,.047,.024,14);for(let ht=0;ht<4;ht++)ft(b,m,-.4+ht*.26,.99,.006,.014,9)});let[D,,q]=et(.87,0,.032),it=C*D;ie(b,x,[[it,1.02,q-.065],[it+C*.045,1.07,q],[it+C*.045,1.53,q],[it,1.578,q-.065]],.016,10),Et(b,m,[it,3.07,q-.055],[C*1.44,3.055,6.02],.022),Et(b,m,[C*1.44,3.055,6.02],[C*1.454,2.861,6.006],.015),kt(C*1.454,2.736,6.007,0,C*-.28,0,()=>{nt(E,o,0,0,0,.137,.258,.075,.029),kt(0,0,-.041,0,t,0,()=>Ft(b,x,0,0,0,.119,.237,.027)),nt(b,d,0,.04,.04,.113,.02,.008)})}nt(b,m,0,2.516,6.252,.043,1.313,.05,.01),nt(E,o,0,2.516,6.275,.027,1.32,.021),nt(E,o,0,3.395,6.166,1.52,.448,.25,.079),Kt(b,d,0,3.398,6.289,1.43,.396,.071,.027,.022),Ft(y,h,0,3.396,6.292,1.393,.352,.055),st(It,0,3.396,6.298,1.297,.325),nt(b,m,0,3.611,6.245,1.409,.026,.191,.012);for(let C of at){for(let q of[3.293,3.49])ft(b,x,.729*C,q,6.29,.013,8);let D=C*.86;for(let q=0;q<3;q++)nt(y,a,D,3.405-q*.053,6.173,.196,.03,.047,.01),nt(b,d,D,3.42-q*.053,6.193,.189,.008,.023)}for(let C of at)for(let D=0;D<3;D++){let q=.626-.071*D,it=1.361-.072*D,ht=[C*.176,it,6.257],Ct=[C*q,it+.115,6.287-q*.096];Et(b,d,ht,Ct,.026,8,.013)}Et(E,a,[0,1.34,6.202],[0,1.34,6.295],.269,48,.25),k(b,d,0,1.34,6.296,.246,.024,48),ft(rt,16777215,0,1.34,6.302,.228,56),k(b,m,0,1.34,6.306,.224,.005,48);let Ot=mt+J,V=mt-J;for(let C of at){for(let[D,q,it]of[[Rt,-Ot,1],[-V,V,5],[Ot,bt,1]]){let ht=q-D;yt(C,(D+q)/2,()=>{nt(E,r,0,1.439,-.045,ht,.832,.09),nt(S,p,0,1.44,-.095,ht,.83,.022),nt(b,d,0,1.749,.006,ht,.057,.019),nt(b,d,0,1.822,.006,ht,.025,.014),nt(b,m,0,1.855,.004,ht,.018,.025);for(let Ct=0;Ct<it;Ct++){let zt=ht/it,oe=-ht/2+zt*(Ct+.5);Jt(oe,2.515,zt,1.32,oe,2.518,zt-.111,1.21,.118,c,c,a),nt(b,f,oe,2.73,.009,zt-.24,.035,.043),nt(b,x,oe,2.746,.027,zt-.24,.011,.017),nt(b,m,oe,1.907,.007,zt-.1,.023,.036),Ct<it-1&&(nt(E,l,oe+zt/2,2.521,.004,.016,1.301,.009),nt(S,_,oe+zt/2,2.27,-.098,.063,2.113,.067))}if(it===5){st(Pt,0,1.387,.006,1.46,.314),nt(E,o,0,3.304,.023,1.046,.259,.053,.025),Kt(b,d,0,3.304,.049,.981,.241,.036,.015,.009),st(It,0,3.304,.054,.853,.213);for(let Ct of at){let zt=Ct*2.52;nt(E,o,zt,1.29,.007,.92,.345,.023,.01),Kt(b,m,zt,1.29,.016,.91,.341,.038,.012,.008);for(let oe=0;oe<5;oe++)nt(E,r,zt,1.185+oe*.053,.023,.81,.032,.02)}}else D>0&&st(xt,0,1.463,.005,.5,.191);for(let Ct=0;Ct<Math.floor(ht/.198);Ct++)ft(b,11639399,-ht/2+.091+Ct*.198,1.071,.005,.011,6)})}for(let D of at){let q=mt*D;yt(C,q,()=>{nt(y,h,0,3.156,0,1.412,.04,.116),nt(b,m,0,3.202,.037,1.476,.048,.132,.01),nt(b,x,0,1.01,.047,1.388,.056,.14,.016),nt(y,h,0,1.035,.072,1.381,.008,.053),nt(y,g,0,.76,.016,1.255,.067,.146,.013);for(let it of at){nt(y,h,.674*it,2.093,-.021,.049,2.133,.134),nt(b,f,.704*it,2.099,.015,.021,2.134,.035),Et(b,d,[.69*it,1.036,-.262],[.69*it,3.32,-.262],.026);for(let ht of[1.265,1.777])Et(b,d,[.69*it,ht,-.262],[.69*it,ht,-.09],.017)}for(let it of at)Mt("Door "+C+" "+it),kt(it*.333,0,.083,0,0,0,()=>{Jt(0,2.491,.665,1.298,0,2.477,.538,1.164,.097,c,l,r),nt(E,r,0,1.443,-.011,.665,.802,.023),nt(S,p,0,1.443,-.027,.665,.802,.011),nt(b,d,0,1.749,.004,.659,.055,.009),nt(b,d,0,1.822,.004,.659,.024,.009),nt(y,h,-it*.319,2.09,-.01,.026,2.102,.039),nt(E,o,it*.323,2.09,-.016,.018,2.099,.04),Kt(E,o,0,1.42,0,.531,.48,.055,.019,.011),nt(b,m,-it*.212,1.578,.009,.071,.161,.018,.008),nt(y,h,-it*.212,1.578,.022,.04,.125,.012)}),Mt("Carbody")})}}for(let C of at){nt(S,13804646,C*.54,1.026,-.05,.033,.005,11.93);for(let D=0;D<5;D++){let q=C*(D*.2+.1);nt(S,_,q,1.025,-.05,.009,.004,11.998)}nt(S,_,C*1.104,1.217,0,.388,.351,6.367,.026),nt(S,p,C*.878,1.341,0,.034,.096,6.355),nt(S,7812678,C*1.241,1.656,0,.116,.482,6.309,.053);for(let D=0;D<10;D++){let q=(D-4.5)*.631;nt(S,11359072,C*1.076,1.431,q,.523,.116,.628,.043),nt(S,D%2?10766674:10897747,C*1.219,1.671,q,.117,.371,.616,.04),nt(S,16769977,C*1.204,1.843,q,.126,.108,.36,.022)}for(let D of[-3.181,3.181])nt(S,p,C*1.095,1.454,D,.431,.54,.056,.026),ie(b,d,[[C*1.26,1.774,D],[C*.881,1.774,D],[C*.816,1.684,D],[C*.816,1.341,D]],.021,10);for(let D=0;D<4;D++){let q=C*(.924+.104*D);Et(b,D?f:d,[q,2.873,-3.185],[q,2.873,3.185],D?.012:.022,6)}for(let D=-2;D<=2;D++){let q=D*1.534;Et(b,m,[C*.922,2.873,q],[C*1.332,2.873,q],.019,6),Et(b,m,[C*.922,2.873,q],[C*1.332,3.111,q],.016,6)}Et(b,d,[C*.615,2.965,-4.697],[C*.615,2.965,4.697],.021);for(let D=-5;D<=5;D++){let q=C*.615,it=.783*D;D%2===0&&Et(b,m,[q,2.965,it],[q,3.36,it],.016),nt(S,_,q,2.856,it,.036,.234,.017),nt(b,d,q,2.752,it,.041,.026,.032),k(S,16773074,q,2.666,it,.086,.014,13,4)}for(let D=-2;D<=2;D++){let q=D*1.838;nt(b,m,C*.389,3.321,q,.165,.057,1.422,.024),nt(P,16769696,C*.389,3.287,q,.122,.039,1.371,.016)}nt(S,p,C*1.242,3.278,-.114,.173,.134,11.72,.03),nt(S,_,C*1.261,3.193,-.114,.179,.043,11.72)}for(let[C,D,q]of[[-1,1.87,10308389],[1,-1.779,5211256],[-1,-.21,10643766]]){let it=1.117*C;nt(S,q,it,3.013,D,.309,.239,.627,.039);for(let ht of at)nt(S,_,it,3.013,D+ht*.212,.32,.252,.05,.012);nt(b,d,it-C*.163,3.015,D,.024,.034,.12)}nt(S,p,0,1.433,5.908,2.385,.806,.411,.045),nt(S,_,0,1.842,5.842,2.358,.078,.573,.033),nt(S,2574915,.486,1.92,5.788,.882,.158,.259,.037),kt(.486,1.931,5.647,0,t,0,()=>{for(let C=-1;C<=1;C++){let D=C*.183;ft(S,c,D,0,0,.052,16),k(b,d,D,0,.002,.053,.008,16,5),Et(y,h,[D,0,.005],[D-.024,.027,.005],.004,5)}for(let C of at){let D=C*.347;Et(b,m,[D,-.04,.018],[D,.104,.102],.017),Et(S,_,[D-.044,.104,.102],[D+.044,.104,.102],.027)}}),nt(S,p,0,1.663,-6.081,2.59,1.28,.108),nt(S,l,0,2.772,-6.081,2.598,.975,.11),nt(S,_,0,2.018,-6.001,1.117,1.987,.108),nt(S,p,0,2.018,-5.943,1.007,1.914,.027),Ft(E,a,0,2.418,-5.924,.704,.913,.12),Kt(b,d,0,2.418,-5.915,.772,.988,.137,.039,.017),st(It,0,3.174,-6.014,.917,.228),nt(b,d,-.38,1.776,-5.891,.034,.26,.042),nt(y,h,0,2.079,-6.319,1.73,2.317,.27,.09);for(let C=0;C<3;C++){let D=-6.231-.094*C;nt(y,3884877,0,2.104,D,1.891,2.402,.052,.026)}for(let C of at)ie(y,g,[[1.08*C,1.441,-6.189],[1.068*C,1.239,-6.351],[1.061*C,.929,-6.45]],.043,8);let St=[-4.07,4.07];for(let C of St){nt(y,h,0,.525,C,1.597,.282,2.332,.056),nt(y,g,0,.614,C,2.39,.173,1.061);for(let D of at){let q=.967*D;nt(y,u,q,.357,C,.174,.171,1.919,.036),nt(y,g,q,.661,C,.171,.169,2.29,.035);for(let it of at){let ht=C+it*.811;nt(y,4545120,q,.313,ht,.334,.331,.353,.031),Et(b,f,[q,.316,ht],[D*1.18,.316,ht],.118,14),Et(y,g,[D*1.183,.316,ht],[D*1.209,.316,ht],.069,12);for(let zt=0;zt<4;zt++){let oe=t*(zt+.5)/2,ee=.316+Math.sin(oe)*.091,pe=ht+Math.cos(oe)*.091;Et(b,x,[D*1.18,ee,pe],[D*1.196,ee,pe],.014,6)}let Ct=C+it*.373;Et(y,h,[q,.448,Ct],[q,.576,Ct],.119,12);for(let zt=0;zt<4;zt++)Et(y,f,[q,.447+zt*.039,Ct],[q,.469+zt*.039,Ct],.144,10);Et(y,u,[q,.342,Ct],[q,.586,ht],.035,6)}nt(y,f,q,.281,C,.189,.154,.367,.038),Et(y,g,[D*1.139,.46,C-.315],[D*1.14,.46,C+.315],.053,8)}}nt(y,g,0,.48,0,2.22,.5,3.719,.057);for(let C of at){Et(y,u,[C*.992,.453,-2.733],[C*.992,.453,-1.421],.24,18);for(let D of[-2.612,-1.536])Et(b,f,[C*.992,.453,D-.028],[C*.992,.453,D+.028],.25,12);for(let D=0;D<2;D++){let q=-.567+D*1.801;nt(y,3755091,C*1.101,.472,q,.34,.493,1.666,.046),nt(y,h,C*1.275,.473,q,.019,.341,1.413);for(let it=0;it<5;it++)nt(y,5071207,C*1.296,.33+it*.07,q,.033,.038,1.387);for(let it of at)nt(b,f,C*1.295,.524,q+it*.76,.029,.221,.038)}Et(y,5464416,[C*.907,.263,2.194],[C*.907,.263,2.859],.056,8)}nt(y,h,0,.591,5.982,2.45,.307,.296,.06),nt(y,3756634,0,.633,6.129,2.262,.178,.135,.034),nt(y,h,0,.517,6.174,.574,.314,.125,.043),nt(y,5858152,0,.53,6.288,.342,.186,.173,.031),nt(y,g,-.035,.557,6.375,.4,.213,.137,.021),nt(b,f,.079,.559,6.424,.157,.254,.064,.023),nt(y,u,-.154,.559,6.435,.17,.262,.064,.028);for(let C of at){kt(.832*C,0,6.079,0,C*.144,0,()=>{nt(y,3622484,0,.395,0,.932,.373,.117,.045);for(let D=0;D<3;D++)nt(b,9411996,0,.273+D*.097,.066,.855,.041,.035,.011);for(let D of at)nt(y,u,D*.322,.36,.089,.033,.323,.035)}),nt(E,o,C*.89,.717,6.164,.53,.128,.114,.051),nt(b,x,C*.89,.72,6.224,.461,.062,.029,.013),Et(b,m,[C*.395,.741,6.162],[C*.395,.741,6.315],.051,12),ie(y,h,[[C*.395,.741,6.319],[C*.383,.445,6.389],[C*.294,.24,6.29],[C*.13,.251,6.193],[C*.1,.467,6.115]],.031,14),Et(b,f,[C*.37,.591,6.38],[C*.37,.626,6.375],.042);for(let D=0;D<5;D++){let q=C*(.453+D*.159);ft(b,f,q,.637,6.199,.016,8)}}for(let C of at){Et(b,f,[C*.775,3.967,-5.526],[C*.775,3.967,5.53],.017,6),Et(b,f,[C*1.218,3.856,-5.45],[C*1.218,3.856,5.45],.016,6);for(let D=0;D<10;D++){let q=-5.118+D*1.128,it=[[1.35,3.733],[1.273,3.812],[1.169,3.871],[.98,3.929],[.672,3.969],[.406,3.981]];for(let ht=1;ht<it.length;ht++){let[Ct,zt]=it[ht-1],[oe,ee]=it[ht];Et(E,5536630,[C*Ct,zt,q],[C*oe,ee,q],.012,5)}}}for(let C of[-.882,1.004,2.89,4.776]){nt(y,u,0,3.994,C,.816,.092,.762,.042),nt(y,g,0,4.066,C,.762,.125,.699,.052),nt(E,10137515,0,4.158,C,.924,.121,.893,.056);for(let D=-2;D<=2;D++)nt(y,6521215,0,4.22,C+.116*D,.538,.007,.041),nt(E,11781054,0,4.226,C+.116*D+.018,.531,.015,.028);for(let D of at)for(let q=0;q<2;q++)nt(b,f,.384*D,4.046+q*.042,C,.033,.017,.596)}let Y=-3.872;for(let C of at){let D=C*.456;nt(y,u,D,4.013,Y,.115,.129,2.066,.021);for(let q of at){let it=Y+q*.774;Et(y,g,[D,4.054,it],[D,4.262,it],.049,10);for(let ht=0;ht<3;ht++)Et(E,l,[D,4.093+.043*ht,it],[D,4.115+.043*ht,it],.093,10,.064);Et(y,f,[D,4.236,it],[D,4.236,Y],.035,7),C===1&&Et(y,g,[.497,4.239,it],[-.497,4.239,it],.041,8)}}for(let C of at){let D=C*.325;for(let q of at){let it=[D,4.239,Y+.093*q],ht=[D,4.786,Y+q*1.131],Ct=[D,5.334,Y+q*.067];Et(y,g,it,ht,.039,8),Et(y,u,ht,Ct,.03,8),Et(b,f,[D-.046,ht[1],ht[2]],[D+.046,ht[1],ht[2]],.064,9),Et(y,g,[D,4.284,Y+.514*q],[D,4.672,Y+1.008*q],.017,6),Et(b,m,[D,4.258,Y+.297*q],[D,4.297,Y+.544*q],.032,8),Et(y,g,[D,5.319,Y+q*.119],[D,5.416,Y+q*.099],.023,6)}Et(y,g,[.315,4.765,Y+C*1.087],[-.315,4.765,Y+C*1.087],.02,6)}for(let C of at){let D=Y+C*.104;ie(b,f,[[-.946,5.289,D],[-.716,5.416,D],[-.543,5.416,D],[.543,5.416,D],[.716,5.416,D],[.946,5.289,D]],.022,16),nt(y,g,0,5.434,D,1.307,.032,.072)}nt(y,u,0,3.998,5.433,.391,.084,.169,.016);for(let C of at){let D=5.522+C*.029;Et(b,m,[C*.109,4.064,D-.15],[C*.109,4.064,D+.097],.033,14,.077),ft(y,h,C*.109,4.064,D+.099,.064,14),k(b,d,C*.109,4.064,D+.101,.071,.008,16,4)}Mt("Wheelset"),Et(y,g,[-.944,0,0],[.944,0,0],.091,10);for(let C of at)kt(C*.72,0,0,0,C*t/2,0,()=>{Et(y,8491417,[0,0,-.084],[0,0,.082],.412,32),Et(y,u,[0,0,-.092],[0,0,-.063],.429,32),ft(y,3622220,0,0,.085,.358,28),ft(y,h,0,0,.087,.289,28),Et(y,f,[0,0,.089],[0,0,.166],.131,14,.097);for(let D=0;D<8;D++){let q=D*e/8,it=Math.cos(q),ht=Math.sin(q);Et(y,u,[it*.106,ht*.106,.088],[it*.307,ht*.307,.088],.046,5,.029),ft(y,x,it*.332,ht*.332,.089,.013,6)}});let _t=Zt("Carbody"),Ut=Zt("Wheelset"),Bt=[],se=[],me=[];for(let C of at)for(let D of at){let q=Zt("Door "+C+" "+D);me.push({obj:q,s:C,k:D})}let Ae=_t.clone();for(let C of[1,-1]){let D=C===1?_t:Ae;D.position.z=C===1?-6.47:-19.37,C===-1&&(D.rotation.y=t,D.traverse(q=>{q.material===j&&(q.material=Q),q.material===Wt&&(q.visible=!1)})),i.add(D);for(let{obj:q,s:it,k:ht}of me){let Ct=C===1?q:q.clone();D.add(Ct),C*it===-1&&Bt.push({leaf:Ct,delta:-it*ht*.663})}for(let q of St)for(let it of at){let ht=Ut.clone();ht.position.set(0,.312,q+it*.811),se.push({wheel:ht,dir:C}),D.add(ht)}}function Se(C,D,q,it){T.value=it,v.value=C*1.28+q*.68;let ht=q/.412%e;for(let{wheel:Ct,dir:zt}of se)Ct.rotation.x=zt*ht;for(let{leaf:Ct,delta:zt}of Bt)Ct.position.z=zt*D;Wt.opacity=.41+.38*it,j.color.setRGB(2.85+it*2.2,1.67+it*1.46,.72+it*.51),P.color.setScalar(1.08+it*.99),It.color.setScalar(1.13+.62*it)}__dyn(It.map);__dyn(Pt.map);return Se(0,0,0,0),{group:i,update:Se,redraw:__repaint}}function Fm(){let s=new _n,t=new Map,e=[],n=[];s.name=__SN;let i=19581021,r=()=>(i=Math.imul(i,1664525)+1013904223>>>0)/4294967296,o=Math.PI,a=o/2,c=z,l=new c(0,1,0),h=16773575,u=2188134,f=2249041,d=2648700,m=1322552,x=2638920,g=4795942,p=9590070,_=14988123,T=12468780,v=16372624;function F(M,O,L,I=!1){let W=document.createElement("canvas");W.width=M,W.height=O;let Z=W.getContext("2d");Z.textAlign="center",Z.textBaseline="middle",L(Z,M,O);let gt=new zi(W);gt.colorSpace=sn,gt.anisotropy=4,I&&(gt.wrapS=gt.wrapT=ni),__texreg.set(gt,{c:W,x:Z,d:L,w:M,h:O,t:gt});return gt}let E='"Yu Mincho","Hiragino Mincho ProN","MS Mincho","Songti SC",SimSun,serif',b='"Yu Gothic","Meiryo","Microsoft YaHei",sans-serif';function A(M,O,L,I,W,Z,gt=E,Gt=!0){M.font=(Gt?"bold ":"")+W+"px "+gt,M.fillStyle=Z,M.fillText(O,L,I)}function y(M,O,L,I,W,Z){M.fillStyle=Z,M.fillRect(O,L,I,W)}function S(M,O,L,I,W){M.fillStyle=W,M.beginPath(),M.arc(O,L,I,0,2*o),M.fill()}function P(M,O,L,I,W,Z,gt){M.beginPath(),M.moveTo(O,L),M.lineTo(I,W),M.lineWidth=Z,M.strokeStyle=gt,M.stroke()}function j(M,O,L){M.beginPath();for(let I=0;I<O.length;I+=2)M.lineTo(O[I],O[I+1]);M.closePath(),M.fillStyle=L,M.fill()}let Q=(M={})=>new dn({vertexColors:!0,roughness:.73,...M}),G=Q(),B=Q({metalness:.32,roughness:.34}),ot=Q({roughness:.47,metalness:.12}),It=Q({roughness:.35,metalness:.12,side:Ve}),rt=Q({emissive:16761702,emissiveIntensity:.32}),Pt=Q({emissive:16759908,emissiveIntensity:.18,roughness:.23,map:F(256,512,(M,O,L)=>{let I=M.createLinearGradient(0,0,0,L);for(let[W,Z]of[[0,"#243f4b"],[.16,"#345d68"],[.56,"#6c9b9e"],[.62,"#517f83"],[.9,"#30535e"],[1,"#28404a"]])I.addColorStop(W,Z);y(M,0,0,O,L,I);for(let W=0;W<6;W++){let Z=r()*500,gt=r()*65;j(M,[Z,0,Z+gt,0,Z+gt-305,L,Z-305,L],"rgba(243,250,239,.08)")}y(M,0,0,10,L,"#18324444"),y(M,0,0,O,12,"#19242655")})}),xt=Q({map:F(512,256,(M,O,L)=>{y(M,0,0,O,L,"#f7ede5");for(let I=0;I<1e3;I++){let W=r()*O,Z=r()*L,gt=5+r()*120;M.lineWidth=r()*1.75+.4,M.strokeStyle=r()<.5?"#662d1618":"#ffffff55";for(let Gt of[0,-O])M.beginPath(),M.moveTo(W+Gt,Z),M.quadraticCurveTo(W+gt*.5+Gt,Z+r()*4-2,W+gt+Gt,Z+.7),M.stroke()}for(let I=0;I<6;I++){let W=40+r()*425,Z=7+r()*242;for(let gt=1;gt<=3;gt++)M.beginPath(),M.ellipse(W,Z,gt*7,gt*2,0,0,o*2),M.strokeStyle="#51221033",M.stroke()}},!0)}),Wt=Q({map:F(512,512,(M,O,L)=>{y(M,0,0,O,L,"#dedcd8");for(let I=0;I<13e3;I++)S(M,r()*O,r()*L,r()*1.8,r()<.4?"#352e1b1c":"#fffaf066");for(let I=0;I<160;I++)S(M,r()*O,r()*L,r()*20,"#817f790a")},!0)}),At=Q({map:F(512,512,(M,O,L)=>{y(M,0,0,O,L,"#8e8a84");for(let I=0;I<4;I++)for(let W=0;W<4;W++){let Z=I*128,gt=W*128;y(M,Z+1,gt+1,126,126,"#ede0c7"),y(M,Z+3,gt+3,124,124,["#d9cebd","#dcd0b9","#d5c6b1","#ded4bf","#e3d5ba"][Math.floor(r()*5)]),P(M,Z+124,gt+4,Z+124,gt+125,1,"#93806e66")}for(let I=0;I<8500;I++)S(M,r()*O,r()*L,r()*1.3,"#48363222")},!0)}),Ht=Q({map:F(128,128,(M,O,L)=>{y(M,0,0,O,L,"#f3b742");for(let I=13;I<128;I+=26)for(let W=13;W<128;W+=26)S(M,I+1,W+2,6,"#b5762d"),S(M,I,W,5,"#ffcd59"),S(M,I-1,W-1,3,"#ffe081");y(M,0,0,O,3,"#b38745")},!0)}),ct=new fe,Mt=new zn,kt=new un,Nt=new Map,Zt=new Xt,nt=new fe,Et=new ye,ie=new c,st=new c,ft=new Be,k=new yn;function Dt(M,O,L,I,W,Z=0,gt=0){let Gt=ct;ct=ct.clone().multiply(new fe().makeRotationFromEuler(new yn(Z,I,gt,"YXZ")).setPosition(M,O,L)),W(),ct=Gt}function vt(M,O,L,I,W,Z,gt,Gt,jt=G,Qt=0,qt=0,le=0,he=1,ue=1,be=0,Ie=0){let Fe=t.get(jt);Fe||(Fe={P:[],N:[],U:[],C:[],I:[]},t.set(jt,Fe));let{P:In,N:pn,U:En,C:ss,I:Di}=Fe,Bi=In.length/3;Qt instanceof Be?ft.copy(Qt):ft.setFromEuler(k.set(Qt,qt,le,"YXZ")),nt.compose(ie.set(O,L,I),ft,st.set(W,Z,gt)).premultiply(ct),Et.getNormalMatrix(nt),Zt.set(Gt);let{position:Yr,normal:Xl,uv:Zs}=M.attributes,Xr=jt===xt||jt===G||jt===B||jt===Wt||jt===ot;for(let qn=0;qn<Yr.count;qn++){ie.fromBufferAttribute(Yr,qn).applyMatrix4(nt),st.fromBufferAttribute(Xl,qn).applyNormalMatrix(Et);let Ys=1;if(Xr){if(ie.y>1&&ie.y<4.22&&ie.z>-2.24&&ie.z<6.94&&ie.x<-3.28&&ie.x>-10.33){let kf=1-Math.min(1,(4.22-ie.y)*.85);Ys*=1-.31*kf*kf}ie.y>1&&ie.y<1.262&&ie.x<-2.39&&(Ys*=.61+.39*((ie.y-1)/.262)),st.y<-.12&&(Ys*=1+.21*st.y)}In.push(ie.x,ie.y,ie.z),pn.push(st.x,st.y,st.z),ss.push(Zt.r*Ys,Zt.g*Ys,Zt.b*Ys);let zf=Zs?Zs.getX(qn):0,Ff=Zs?Zs.getY(qn):0;jt===xt&&M===Mt&&Z>W&&Z>gt?En.push(Ff*Z*.55,zf*.7):En.push(zf*he+be,Ff*ue+Ie)}if(M.index)for(let qn of M.index.array)Di.push(Bi+qn);else for(let qn=0;qn<Yr.count;qn++)Di.push(Bi+qn)}function H(M,O,L,I,W,Z,gt,Gt=G,jt=0,Qt=0,qt=0){vt(Mt,M,O,L,I,W,Z,gt,Gt,jt,Qt,qt,Gt===xt?Math.max(I,Z)*.65:1)}let Ft=new Map;function Kt(M,O,L,I,W,Z,gt,Gt,jt=G){let Qt=[I,W,Z,gt].join("/"),qt=Ft.get(Qt);qt||(qt=new Hr(I,W,Z,1,gt),Ft.set(Qt,qt)),vt(qt,M,O,L,1,1,1,Gt,jt)}function Jt(M,O=1){let L=M+"_"+O;return Nt.has(L)||Nt.set(L,new An(O,1,1,M)),Nt.get(L)}function w(M,O,L,I,W,Z,gt=B,Gt=12,jt=0,Qt=0,qt=1){vt(Jt(Gt,qt),M,O,L,I,W,I,Z,gt,jt,0,Qt)}function R(M,O,L,I,W=G,Z=L,gt=0){let Gt=new c().fromArray(O).sub(new c().fromArray(M)),jt=Gt.length();vt(gt?Jt(gt):Mt,(M[0]+O[0])*.5,(M[1]+O[1])*.5,(M[2]+O[2])*.5,L,jt,Z,I,W,new Be().setFromUnitVectors(l,Gt.normalize()))}let K=(M,O,L,I,W=B,Z=8)=>R(M,O,L,I,W,L,Z);function Tt(M,O,L,I,W,Z=G,gt=10){let Gt=M;for(let jt=1;jt<=gt;jt++){let Qt=jt/gt,qt=M.map((le,he)=>le*(1-Qt)+O[he]*Qt-(he===1?L*Qt*(1-Qt)*4:0));K(Gt,qt,I,W,Z,6),Gt=qt}}function bt(M,O,L,I,W,Z,gt=0,Gt=0,jt=1,Qt=1){vt(kt,M,O,L,I,W,1,16777215,Z,gt,Gt,0,jt,Qt)}function Rt(M,O,L,I){let W=new c(M,O,L).applyMatrix4(ct);n.push([W,I])}let ne=new Ke({transparent:!0,depthWrite:!1,map:F(128,128,(M,O,L)=>{let I=M.createRadialGradient(64,64,0,64,64,64);I.addColorStop(0,"#1a1118a0"),I.addColorStop(.54,"#20111b62"),I.addColorStop(1,"#20111b00"),y(M,0,0,O,L,I)})});function U(M,O,L,I,W=1.032){bt(M,W,O,L,I,ne,-a)}let et=new Ke({map:F(128,128,(M,O,L)=>{let I=M.createRadialGradient(64,64,0,64,64,64);I.addColorStop(0,"#ffb561d0"),I.addColorStop(.53,"#ffb2655e"),I.addColorStop(1,"#ffbf6400"),y(M,0,0,O,L,I)}),blending:yr,transparent:!0,depthWrite:!1,opacity:0});function dt(M,O,L,I=1){w(M,O+.215*I,L,.18*I,.13*I,u,B,12,0,0,.32),w(M,O+.15*I,L,.19*I,.032*I,_),w(M,O,L,.094*I,.293*I,16772527,rt,12,0,0,1.4);for(let W=0;W<4;W++){let Z=Math.cos(W*a)*I,gt=Math.sin(W*a)*I;K([M+Z*.1,O-.14*I,L+gt*.1],[M+Z*.135,O+.14*I,L+gt*.135],.009*I,f)}w(M,O-.155*I,L,.124*I,.045*I,f),w(M,O-.193*I,L,.041*I,.055*I,_),Rt(M,O,L,I*1.65),bt(M,1.041,L,2.704*I,3.46*I,et,-a)}let $=Q({roughness:.89,map:F(1536,320,(M,O,L)=>{let Z=Float32Array.from({length:65536},()=>r());function gt(Qt,qt){let le=Math.floor(Qt),he=Math.floor(qt),ue=Qt-le,be=qt-he;ue=ue*ue*(3-2*ue),be=be*be*(3-2*be);let Ie=le+256*he&65535;return((1-ue)*Z[Ie]+ue*Z[Ie+1&65535])*(1-be)+((1-ue)*Z[Ie+256&65535]+ue*Z[Ie+257&65535])*be}let Gt=M.createImageData(O,L),jt=0;for(let Qt=0;Qt<L;Qt++)for(let qt=0;qt<O;qt++){let le=Qt>=160,he=Qt%160,ue=qt%384,be=gt(qt*.019,Qt*.017),Ie=gt(qt*.057,Qt*.064),Fe=gt(qt*.21,Qt*.16),In=(be-.5)*31+(Ie-.5)*21+(Fe-.5)*20+(r()-.5)*15,pn=le?Math.max(0,Math.min(1,(he/160+.58*be+.27*Ie+.17*Fe+r()*.07-1.038)*8)):0,En=le?Math.min(1,Math.max(0,he/160+Ie*.22-.23)):0,ss=le?Math.max(0,(he/160+Fe*.065-.7)*3.4):0,Di=Math.min(1,.4+.6*Math.min(Math.min(ue,384-ue),Math.min(he,160-he))*.207),Bi=In+Math.min(0,he-18)*.57,Yr=(le?171:191)-En*49+Bi,Xl=(le?169:183)-En*28+Bi,Zs=(le?146:167)-En*16+Bi,Xr=42*be+23*Fe+16*Ie+34*(r()-.5);Gt.data[jt++]=((1-pn)*Yr+pn*(55+Xr-ss*42))*Di,Gt.data[jt++]=((1-pn)*Xl+pn*(87+Xr-ss*23))*Di,Gt.data[jt++]=((1-pn)*Zs+pn*(40+Xr*.82+ss*16))*Di,Gt.data[jt++]=255}M.putImageData(Gt,0,0);for(let Qt=0;Qt<2;Qt++)for(let qt=0;qt<4;qt++){M.save(),M.translate(qt*384,Qt*160),M.beginPath(),M.rect(0,0,384,160),M.clip();for(let le=0;le<14;le++){let he=r()*384,ue=2+r()*14,be=r()*130,Ie=M.createLinearGradient(he,0,he,be);Ie.addColorStop(0,le%2?"#76482749":"#e7edef4a"),Ie.addColorStop(1,"#90735000"),j(M,[he-ue,0,he+ue,0,he+ue*.39,be*.42,he+r()*4,be,he-ue*.63,be*.41],Ie)}for(let le=0;le<46;le++){let he=r()*384,ue=r()*160;for(let be=0;be<15;be++){let Ie=r()*o*2,Fe=r()*15,In=he+Math.sin(Ie)*Fe,pn=ue+Math.cos(Ie)*Fe*.67,En=.6+r()*2.3;S(M,In,pn+1,En,"#fff4d365"),S(M,In,pn,En,be%3?"#51463662":"#faf5dc99")}}for(let le=0;le<2;le++){let he=r()*384,ue=0;for(let be=0;be<9;be++){let Ie=he+r()*14-8,Fe=ue+r()*11;P(M,he,ue+1,Ie,Fe+1,1.3,"#e8dbc768"),P(M,he,ue,Ie,Fe,1.6,"#5f594e8a"),he=Ie,ue=Fe}}P(M,4,5,380,5,3,"#f2e7cc70"),P(M,4,157,380,157,4,"#3e43394f"),P(M,4,7,4,154,2,"#fff9e18d"),M.restore()}})});H(-6.28,-.84,-6.75,9.32,3.42,40.34,4807520,Wt);function lt(M,O){for(let L=0;L<5;L++){let I=M/O,W=-M/2;for(let Z=0;Z<O+L%2;Z++){let gt=I*(L%2&&(Z===0||Z===O)?.5:1),Gt=[11644832,8754320,5273973,4350824,2705746][L];if(L<2){let jt=Math.floor(r()*4),Qt=new Xt([16775404,15593713,16577765,16775660][jt]).multiplyScalar(.83+r()*.26);vt(Mt,W+gt*.5,.59-L*.42,-.08,gt-.017,.404,.141+r()*.026,Qt,$,0,0,0,.247,.493,.0015+jt*.25,.003+(1-L)*.5)}else H(W+gt*.5,.59-L*.42,-.08,gt-.016,.402,.14+r()*.025,new Xt(Gt).multiplyScalar(.82+r()*.34),Wt);W+=gt}}for(let L=0;L<O;L++){let I=(L+.5)*M/O-M/2;H(I,.912,-.168,M/O-.01,.206,.336,16051158,Wt),H(I,.815,-.004,M/O-.014,.028,.027,11440757)}}Dt(-1.56,0,-6.75,a,()=>lt(40.5,37)),Dt(-11,0,-6.75,-a,()=>lt(40.5,37)),Dt(-6.28,0,13.5,0,()=>lt(8.78,8)),Dt(-6.28,0,-27,o,()=>lt(8.78,8)),H(-6.28,.922,-6.75,8.79,.178,39.85,14734266),bt(-6.28,1.02,-6.75,8.79,39.85,At,-a,0,4,18),bt(-2.13,1.024,-6.75,.31,39.85,Ht,-a,0,1,129),H(-1.85,1.021,-6.75,.052,.01,40.35,h);for(let M=0;M<13;M++){let O=12-M*3.05;H(-1.558,.96,O,.019,.071,.43,_);for(let L=0;L<3;L++)H(-1.546,.963,O-.152+L*.143,.006,.073,.043,m,G,.31);H(-1.574,.49,O,.11,.55,.227,x);for(let L of[-1,1])w(-1.505,.49+L*.178,O,.034,.04,_,B,8,0,a),H(-1.553,.49+L*.214,O,.1,.039,.257,6841165)}function at(M,O,L,I,W){let Z;for(let gt=0;gt<=W;gt++){let Gt=gt/W,jt=M+(L-M)*Gt,Qt=O+(I-O)*Gt;if(w(jt,1.55,Qt,.042,1.055,h,G),w(jt,1.134,Qt,.078,.21,u),w(jt,2.048,Qt,.064,.075,u),w(jt,2.107,Qt,.056,.052,_,B,12,0,0,.48),Z)for(let qt of[1.45,1.906])Tt([Z[0],qt,Z[1]],[jt,qt,Qt],.127,.022,14732702,G,7);Z=[jt,Qt]}}at(-10.65,13.28,-2.42,13.28,5),at(-10.69,13.21,-10.69,-26.68,20),at(-10.64,-26.72,-2.36,-26.72,5);for(let M of[10.46,-14.08])Dt(-1.496,.471,M,a,()=>{for(let L of[-.204,.204])w(L,.298,-.021,.037,.078,x,B,12,a),K([L,.31,-.013],[L*.81,.177,.011],.011,12883796);let O=o*.5;for(let L=0;L<4;L++){let I=L*O+.54;for(let[gt,Gt,jt]of[[0,1.11,15295799],[1.11,O-1.11,16774104]])vt(new si(.236,.053,10,16,Gt),0,0,0,1,1,1,jt,G,0,0,I+gt);let W=I+1.32,Z=[Math.cos(W)*.277,Math.sin(W)*.277,0];for(let gt=1;gt<=8;gt++){let Gt=W+O*gt/8,jt=.277+.053*Math.sin(gt*o/8),Qt=[jt*Math.cos(Gt),jt*Math.sin(Gt),0];K(Z,Qt,.0093,16176280,G,6),Z=Qt}}});for(let M of[7.34,1.394,-6.61,-20.381])Dt(-1.546,.57,M,a,()=>{for(let O of[-.449,.449])w(O,0,0,.086,.046,5522481,B,16,a),w(O,0,.033,.052,.061,8676417,B,12,a),vt(new si(.054,.013,8,12),O,-.034,.073,1,1,1,6572071,B,-.133);Tt([-.449,-.078,.068],[.449,-.078,.068],.269,.017,13080674,xt,17)});function mt(M,O,L,I=.03){let W=F(M,O,L),Z=Q({map:W,emissiveMap:W,emissive:16769713,emissiveIntensity:I,roughness:.58});return e.push([Z,I]),Z}let J="#fff5ce",yt="#123d4a",Lt="#edc382";function Ot(M,O,L,I,W,Z=3){M.strokeStyle=W,M.lineWidth=Z,M.strokeRect(I,I,O-2*I,L-2*I)}function V(M,O,L,I,W,Z){M.save(),M.translate(O,L),M.scale(I,I),S(M,0,0,1,W),S(M,0,0,.91,Z),S(M,0,0,.83,W),S(M,0,-.29,.28,Z);for(let gt of[-.01,.22,.45])M.beginPath(),M.moveTo(-.64,gt),M.bezierCurveTo(-.18,gt+.25,.2,gt-.2,.64,gt),M.strokeStyle=Z,M.lineWidth=.105,M.stroke();M.restore()}let St=mt(1536,288,(M,O,L)=>{let I=M.createLinearGradient(0,0,0,L);I.addColorStop(0,"#17585a"),I.addColorStop(.6,"#0b4447"),I.addColorStop(1,"#082e3a"),y(M,0,0,O,L,I),Ot(M,O,L,9,Lt,6),Ot(M,O,L,20,Lt,2);for(let Z of[34,O-34])for(let gt of[34,L-34])S(M,Z,gt,6,Lt);for(let Z of[-1,1]){let gt=O/2+625*Z;V(M,gt,129,62,Lt,yt),P(M,gt-73,211,gt+73,211,2,Lt),S(M,gt,211,6,Lt)}let W=0,__c=Array.from(__SN),__n=__c.length||1,__st=Math.min(213,1180/__n),__fs=Math.min(161,Math.round(__st*.78));for(let Z of __c){let gt=768+(W++-(__n-1)/2)*__st;A(M,Z,gt+3,128,__fs,"#051d28"),A(M,Z,gt,122,__fs,J)}A(M,__sp2(__SD),768,228,__fit(M,__sp2(__SD),1180,34,"Georgia,serif",1),Lt,"Georgia,serif")},.15),Y=mt(1280,448,(M,O,L)=>{y(M,0,0,O,L,"#fffbee"),Ot(M,O,L,8,yt,8),y(M,10,279,O-20,81,"#177370"),y(M,10,279,219,81,"#13718a"),j(M,[1192,279,1264,319,1192,360],"#fffbee"),P(M,60,320,105,320,12,J),j(M,[32,320,64,302,64,338],J),A(M,__SN,O/2,105,__fit(M,__SN,1070,131,E),yt),A(M,__sp2(__SD),O/2,219,__fit(M,__sp2(__SD),1000,40,b,1),yt,b),A(M,"PLATFORM 1",182,403,31,yt,b),A(M,"PLATFORM 2",1070,403,31,yt,b),V(M,130,144,84,yt,"#fffbee"),S(M,1144,148,84,yt),S(M,1144,148,74,"#fffbee"),A(M,"01",1144,179,68,yt,b)},.05),_t=mt(1024,160,(M,O,L)=>{y(M,0,0,O,L,"#833628"),Ot(M,O,L,7,Lt),A(M,"CAFÉ   •   TEA ROOM",O/2,84,58,J)}),Ut=mt(1024,192,(M,O,L)=>{y(M,0,0,O,L,yt),Ot(M,O,L,8,Lt),A(M,"TICKET OFFICE",O/2,74,82,J),A(M,"T I C K E T S     &     I N F O R M A T I O N",O/2,148,30,Lt,"Georgia")}),Bt=mt(640,896,(M,O,L)=>{y(M,0,0,O,L,"#f5ecd6"),y(M,0,0,O,128,"#275c67"),A(M,"DEPARTURES",320,66,63,"white"),A(M,"DEPARTURES      •      TIMETABLE",320,168,28,yt,b);for(let I=0;I<16;I++){let W=217+I*40;y(M,26,W-19,590,39,I%2?"#ece5d5":"#dfd5bf"),y(M,26,W-19,75,39,yt),A(M,""+(6+I),65,W,25,"white",b);for(let Z=0;Z<5;Z++)A(M,("0"+(12*Z+I%3*2+2)).slice(-2),151+Z*99,W,23,Z===3?"#b73824":yt,b)}}),se=mt(512,768,(M,O,L)=>{y(M,0,0,O,L,"#173232"),Ot(M,O,L,15,J),A(M,"MENU",256,89,69,J,"Georgia"),A(M,"CAFÉ  UMIKAZE",256,162,32,Lt);for(let[I,W]of["COFFEE        ¥ 380","TEA           ¥ 350","SODA          ¥ 400","PUDDING       ¥ 380","CHEESECAKE    ¥ 450"].entries())A(M,W,256,266+I*68,34,J);A(M,"TODAY'S PICK",256,633,39,Lt),A(M,"—   CREAM SODA   —",256,704,29,J)}),me=[0,1].map(M=>mt(512,768,(O,L,I)=>{let W=M?"#c3d4bb":"#23779a",Z=M?"#ec603f":"#ffd568",gt=M?"#328485":"#2dadb2";y(O,0,0,L,I,J),y(O,18,18,476,540,W),S(O,M?342:158,211,M?112:91,Z);for(let Gt=0;Gt<9;Gt++)y(O,34+r()*230,70+r()*225,50+r()*155,4+r()*5,"#fff1c38a");j(O,[18,329,114,259,165,268,207,244,292,295,376,254,493,312,493,405,18,405],M?"#568b88":"#547f9b"),y(O,18,349,476,209,gt);for(let Gt=0;Gt<60;Gt++)y(O,32+r()*393,357+r()*188,r()*68,2+r()*3,"#fef9c677");M?(j(O,[126,388,353,388,315,421,171,421],yt),j(O,[241,161,241,370,121,370],J),j(O,[253,199,253,371,340,371],"#efbd61"),P(O,248,155,248,390,6,yt)):(j(O,[493,433,374,338,344,337,312,365,274,358,236,391,200,432],yt),j(O,[313,342,332,173,370,173,386,342],J),j(O,[322,266,326,217,374,217,379,266],"#d04d37"),y(O,318,170,64,10,yt),y(O,331,127,39,44,Z),j(O,[316,129,350,102,385,129],yt)),A(O,M?"SUMMER MEMORY":"LIGHTHOUSE CAPE",256,629,61,yt),A(O,M?"SUMMER    VOYAGE":"A    SEASIDE    ESCAPE",256,705,28,yt,"Georgia"),Ot(O,L,I,9,yt,4)})),Ae=mt(256,256,(M,O,L)=>{y(M,0,0,O,L,"#17424b"),Ot(M,O,L,8,Lt),A(M,"1",128,105,184,"white","Georgia"),A(M,"PLATFORM",128,212,33,J)}),Se=mt(512,512,(M,O,L)=>{y(M,0,0,O,L,"#fff0c4");for(let I=0;I<60;I++)M.save(),M.translate(256,256),M.rotate(I*o/30),P(M,0,-242,0,I%5?-228:-213,I%5?3:8,yt),M.restore();for(let I=1;I<=12;I++)A(M,""+I,256+Math.sin(I*o/6)*179,261-Math.cos(I*o/6)*179,54,yt,"Georgia");A(M,"COASTAL RAILWAY",256,334,21,yt),A(M,"O C E A N",256,181,20,yt,"Georgia"),P(M,256,256,144,195,17,yt),P(M,256,256,389,138,10,yt),S(M,256,256,20,yt),S(M,256,256,10,Lt)},.21);function C(M,O,L,I,W,Z,gt=g){H(M,O,L,I+.062,W+.062,.067,gt,xt),bt(M,O,L+.035,I,W,Z)}let D=-6.95,q=2.35;H(D,1.165,q,5.64,.29,7.83,9799285,Wt),H(D,2.82,q,5.5,3.21,7.7,16770224),U(D,q,8.3,11.2);function it(M,O){for(let L=0;L<18;L++)H(0,1.37+L*.169,.016,M,.162,.036,L<5?L%2?u:f:L%3?h:16246719,L<5?xt:G);for(let L=0;L<=O;L++){let I=(L/O-.5)*M;H(I,2.775,.064,.145,3.2,.15,p,xt),H(I,1.33,.086,.174,.29,.18,g,xt),H(I,1.494,.086,.18,.039,.18,_,B),H(I,4.184,.086,.245,.162,.217,g,xt)}for(let[L,I,W]of[[1.23,.185,f],[2.11,.102,p],[3.87,.14,p],[4.29,.19,g]])H(0,L,.097,M+.08,I,.114,W,xt)}function ht(M,O,L,I,W,Z,gt=.176){H(M,O,gt,L+.165,I+.178,.11,g,xt),H(M,O,gt+.066,L+.085,I+.082,.047,v,xt),bt(M,O,gt+.092,L,I,Pt);for(let Gt=1;Gt<W;Gt++)H(M+(Gt/W-.5)*L,O,gt+.115,.036,I,.047,p,xt);for(let Gt=1;Gt<Z;Gt++)H(M,O+(Gt/Z-.5)*I,gt+.115,L,.036,.048,p,xt);H(M,O-I*.5-.103,gt+.092,L+.26,.068,.212,p,xt)}function Ct(M,O,L,I,W){Dt(M,O,L,0,()=>{H(0,2.915,.156,I,1.803,.082,5124902,xt),H(0,2.977,.201,I-.14,1.579,.037,10246704,xt);for(let Z of[-1,1])H(Z*(I*.5-.042),2.89,.31,.105,1.79,.337,p,xt);H(0,3.687,.411,I-.1,.029,.052,16763774,rt);for(let Z=0;Z<3;Z++){let gt=2.44+Z*.402;H(0,gt,.292,I-.146,.045,.179,13273673,xt);for(let Gt=0;Gt<8;Gt++){let jt=(Gt-3.5)*(I-.2)/8,Qt=.12+r()*.132;if(W)H(jt,gt+.035+Qt/2,.294,.115,Qt,.081,Gt%2?h:v);else{let qt=[h,T,_,11191731,16044447,7771035][Math.floor(r()*6)];w(jt,gt+.022+Qt/2,.301,.058,Qt,qt,G,10),w(jt,gt+.027+Qt,.301,.061,.018,_),w(jt,gt+.012+Qt/2,.301,.059,.04,h,G,10)}}}H(0,2.035,.437,I+.228,.113,.628,p,xt),H(0,2.081,.445,I+.244,.035,.633,14857332,xt),H(0,3.801,.285,I+.14,.115,.415,g,xt);for(let Z of[-1,1]){let gt=(I/2-.12)*Z;R([gt,1.63,.14],[gt,2.01,.622],.075,p,xt)}if(W){for(let Z of[-.18,.18])H(Z,3.092,.472,.036,1.338,.051,v);H(0,2.46,.472,I,.044,.057,v);for(let Z of[-1,1])bt(Z*I*.32,2.936,.49,I*.235,.81,Z===1?Bt:me[0])}else{for(let Z=0;Z<4;Z++){let gt=(Z-1.5)*.17-.173;w(gt,2.111,.626,.08,.024,h,G,12),w(gt,2.176,.626,.049,.11,Z===3?T:h,G,12,0,0,1.21),w(gt,2.232,.626,.045,.006,g,G)}C(I*.35,2.459,.592,.38,.595,se,p)}C(0,3.8,.513,I-.075,.32,W?Ut:_t),Rt(0,3.392,.563,2.17)})}Dt(-4.2,0,q,a,()=>{it(7.7,3);for(let O of[-1,1]){let L=O*.553;H(L,2.42,.185,1.091,2.54,.111,p,xt),H(L,1.616,.248,.837,.54,.032,g,xt),H(L,1.615,.273,.762,.47,.038,10840121,xt),ht(L,2.832,.86,1.36,3,3,.25),H(O*.172,2.199,.418,.037,.35,.063,_,B)}H(0,1.14,.276,2.483,.223,.528,13088407,Wt),H(0,1.08,.613,2.633,.121,.359,11708566,Wt),H(0,3.744,.221,2.398,.117,.178,g,xt),Ct(-2.55,0,0,2.115,!1),Ct(2.55,0,0,2.115,!0);for(let O=0;O<5;O++){let L=(O-2)*.394;H(L,3.543,.512,.385,.446,.022,O%2?2516581:2185560),H(L,3.362,.527,.391,.012,.009,_)}w(0,3.781,.51,.02,2.22,_,B,10,0,a);let M=mt(768,144,(O,L,I)=>{y(O,0,0,L,I,"#215858");let __c=Array.from(__SN),__n=__c.length||1,__st=Math.min(153.6,700/__n),__fs=Math.min(89,Math.round(__st*.58));for(let W=0;W<__n;W++)A(O,__c[W],384+(W-(__n-1)/2)*__st,74,__fs,J)});__dyn(M.map);for(let O=0;O<5;O++){let L=new un(.37,.26),I=L.attributes.uv;for(let W=0;W<4;W++)I.setX(W,(I.getX(W)+O)*.2);vt(L,(O-2)*.394,3.565,.527,.99,1,1,16777215,M)}for(let O of[-1,1])dt(1.306*O,3.315,.46,.917)}),Dt(D,0,6.2,0,()=>{it(5.5,4),Ct(.938,0,0,2.866,!1),ht(-1.595,2.935,1.445,1.316,3,3);for(let M=0;M<13;M++){let O=.924+(M-6)*.257,L=M%2?h:13129017;H(O,3.656,.918,.259,.052,1.601,L,G,.297),H(O,3.34,1.676,.258,.185,.045,L),w(O,3.266,1.676,.127,.045,L,G,12,a)}for(let M of[-1,1])K([.92+M*1.575,3.035,.144],[.92+M*1.575,3.397,1.663],.025,_);C(.26,1.616,.224,.517,.665,me[1]),C(1.081,1.616,.224,.517,.665,me[0]);for(let M of[-.25,1.384,2.058])w(M,1.362,1.048,.044,.672,x),w(M,1.066,1.048,.179,.093,f),w(M,1.68,1.048,.207,.097,11429687,G,20),w(M,1.62,1.048,.2,.032,_);U(.92,1.01,3.75,1.51)}),Dt(-9.7,0,q,-a,()=>{it(7.7,3);for(let M of[-2.55,0,2.55])ht(M,2.924,1.927,1.351,4,3)}),Dt(D,0,-1.5,o,()=>{it(5.5,2),ht(-1.286,2.933,2.026,1.248,4,3),C(.842,2.841,.227,.828,1.203,Bt),C(1.931,2.842,.226,.844,1.205,me[1])});let zt=4.54,oe=6.77,ee=M=>{let O=Math.abs(M)/zt;return oe-2.75*O+.405*O*O},pe=-6.29,xe=1.395;function Me(M){let L=(xe-pe)/36,I=5,W=16,Z=[],gt=[],Gt=[],jt=36*I+1;for(let qt=0;qt<=W*2;qt++){let le=qt%2?(qt*.5+.45)/W:qt*.5/W;for(let he=0;he<=36*I;he++){let ue=zt*le*M,be=pe+L*he/I,Ie=ee(ue)+(.5+.5*Math.cos(2*o*he/I))*.055+(qt%2?.033:0);if(Z.push(ue,Ie,be),Gt.push(he/I,qt*.5),qt&&he){let Fe=qt*jt+he,In=Fe-jt-1,pn=Fe-jt,En=Fe-1;M>0?gt.push(In,pn,Fe,In,Fe,En):gt.push(In,En,Fe,In,Fe,pn)}}}let Qt=new de;Qt.setAttribute("position",new $t(Z,3)),Qt.setAttribute("uv",new $t(Gt,2)),Qt.setIndex(gt),Qt.computeVertexNormals(),vt(Qt,0,0,0,1,1,1,M>0?2515832:3438475,It);for(let qt=0;qt<=36;qt++){let le=pe+L*qt;w(zt*M,ee(zt)+.023,le,.074,.077,d,B,10,0,a),w((zt+.045)*M,ee(zt)+.023,le,.042,.025,qt%3===0?_:3769232,B,8,0,a)}for(let qt=0;qt<6;qt++){let le=zt*qt/6*M,he=zt*(qt+1)/6*M,ue=ee(le),be=ee(he),Ie=Math.atan((be-ue)/(he-le));H((le+he)*.5,(ue+be)*.5-.094,(xe+pe)*.5,Math.hypot(le-he,be-ue)+.011,.15,xe-pe-.061,11432e3,xt,0,0,Ie);for(let Fe of[pe,xe]){let In=Fe>0?1:-1;for(let[pn,En,ss,Di,Bi]of[[.06,.225,.175,f,xt],[.02,.115,.205,d,ot],[.109,.027,.224,_,B],[.186,.076,.185,h,G]])H((le+he)*.5,(ue+be)*.5-pn,Fe+In*.035,Math.hypot(le-he,be-ue)+.041,En,ss,Di,Bi,0,0,Ie)}}for(let qt=0;qt<=18;qt++){let le=pe+.08+qt*(xe-pe-.16)/18,he=3.66*M,ue=4.57*M;R([he,ee(he)-.192,le],[ue,ee(ue)-.192,le],.101,p,xt,.135),H(ue,ee(ue)-.192,le,.049,.112,.134,v)}H(M*4.479,4.325,-2.433,.145,.117,7.72,f,xt),H(M*4.605,4.283,-2.433,.101,.132,7.674,u,B),H(M*4.66,4.33,-2.433,.014,.032,7.679,_,B);for(let qt of[-5.615,.082]){w(M*4.078,2.489,qt,.055,2.682,u),K([M*4.078,3.822,qt],[M*4.587,4.268,qt],.058,u);for(let le of[1.33,2.689,3.774])w(M*4.078,le,qt,.063,.059,_)}}function Sn(M){for(let L=-25;L<=25;L++){let I=L*.159,W=ee(I)-.145;W>4.293&&H(I,(4.251+W)*.5,.014,.158,W-4.251,.154,L%4?h:16377273)}H(0,4.329,.043,8.692,.232,.225,p,xt),H(0,4.239,.167,8.742,.052,.046,v);for(let L=-3;L<=3;L++){let I=ee(L)-4.5;H(L,4.331+I/2,.133,.086,I,.142,p,xt)}for(let L of[-1,1])R([0,6.535,.148],[L*4.183,4.307,.148],.142,p,xt,.18),R([L*1.15,4.369,.177],[L*2.317,5.254,.178],.097,p,xt,.126);let O=M?1.354:.751;H(0,4.267,O,8.728,.177,.22,g,xt),H(0,4.365,O,8.859,.072,.247,12018740,xt),H(0,4.273,O+.115,8.759,.036,.017,_,B);for(let L of[-3.85,-2.567,-1.28,0,1.28,2.567,3.85])H(L,4.284,O*.5,.123,.166,O+.246,p,xt),H(L,4.293,O+.133,.15,.177,.048,h),w(L,4.293,O+.169,.041,.027,_,B,8,a);for(let L of[-1,1]){let I=L*3.826;M&&(H(I,2.658,O-.134,.154,3.155,.178,p,xt),H(I,1.239,O-.134,.274,.401,.263,f),H(I,1.452,O-.134,.241,.036,.233,_),H(I,3.856,O-.134,.258,.095,.224,v,xt),R([I,3.514,O-.137],[I-L*.81,4.187,O-.137],.083,p,xt,.106),R([I,3.57,O-.139],[I,4.185,.096],.086,p,xt,.112)),H(I,4.075,O-.135,.365,.125,.38,p,xt),H(I,4.156,O-.135,.542,.088,.425,v,xt),R([L*2.612,4.345,O],[L*2.612,5.224,O],.09,p,xt,.121),R([L*2.616,4.362,O],[L*1.54,5.632,O],.09,p,xt,.121),R([L*2.626,4.391,O],[L*3.302,4.816,O],.079,p,xt,.111);for(let W=0;W<9;W++){let Z=2.724+W*.113,gt=ee(Z)-4.611;gt>0&&H(L*Z,4.392+gt*.5,O,.029,gt,.032,h)}}w(0,5.848,.231,.518,.144,f,B,48,a),w(0,5.848,.309,.465,.036,_,B,48,a),w(0,5.848,.331,.422,.039,4487303,Pt,48,a);for(let L=0;L<6;L++){let I=.429*Math.cos(L*o/6),W=.429*Math.sin(L*o/6);K([-I,5.848-W,.365],[I,5.848+W,.365],.012,h)}w(0,5.848,.379,.131,.037,_,B,16,a);for(let L of[-2.06,2.06])H(L,4.88,O,.091,1.075,.127,f,xt),H(L,4.4,O+.072,.144,.128,.039,_,B);if(M){H(0,4.895,O+.12,4.592,.93,.16,g,xt),H(0,4.895,O+.202,4.529,.888,.054,_,B),bt(0,4.896,O+.232,4.45,.835,St);for(let L of[-2.271,2.271]){H(L,4.89,O+.023,.117,.98,.213,p,xt);for(let I of[4.477,5.284])w(L,I,O+.137,.045,.029,_,B,10,a)}}else H(0,4.865,O,4.277,.872,.113,p,xt),bt(0,4.865,O+.062,4.187,.79,St)}Dt(-4.2,0,q,a,()=>{Sn(!0),Me(1),Me(-1),w(0,6.798,-2.43,.134,7.994,d,ot,16,a),H(0,6.894,-2.43,.134,.108,7.974,u,ot);for(let M of[xe+.173,pe-.173]){let O=M>0?1:-1;w(0,6.806,M,.194,.107,f,ot,24,a),w(0,6.806,M+O*.064,.147,.045,_,B,24,a),w(0,6.806,M+O*.098,.092,.04,u,ot,14,a),R([0,6.936,M-O*.43],[0,7.046,M],.126,d,ot,.147)}w(0,7.47,.774,.024,1.22,_),w(0,7.039,.774,.122,.262,u,B,12,0,0,.24),w(0,7.174,.774,.073,.085,_),w(0,7.911,.774,.079,.091,_,B,16),K([-.551,7.591,.774],[.55,7.591,.774],.021,_);for(let M of[-1,1]){K([-.576,7.591,.774],[-.407,7.591+.097*M,.774],.017,_);for(let O=0;O<3;O++)K([.265+O*.092,7.591,.774],[.389+O*.092,7.591+.1*M,.774],.016,_)}w(0,8.069,.774,.049,.146,_,B,10,0,0,.045)}),Dt(-9.7,0,q,-a,()=>Sn(!1));let kn=[];function Kn(M,O,L){K([M,4.188,L],[M,O+.44,L],.038,f),w(M,4.094,L,.084,.075,_),Dt(M,O,L,.455,()=>{w(0,0,0,.501,.235,f,B,56,a);for(let I of[0,o])Dt(0,0,0,I,()=>{w(0,0,.114,.48,.077,_,B,56,a),w(0,0,.155,.447,.031,m,B,56,a),w(0,0,.181,.418,.026,h,G,56,a),vt(new Fr(.418,56),0,0,.196,1,1,1,16777215,Se);let W=new kr(.41,.468,64);vt(W,0,0,.2,1,1,1,_,B),w(0,0,.212,.027,.026,_,B,16,a);let Z=new _n;Z.applyMatrix4(ct),s.add(Z);let gt=new we(new zn(.009,.417,.009).translate(0,.138,.205),new Ke({color:10568241}));Z.add(gt),kn.push(gt)})})}Kn(-2.894,3.437,5.291);let xi=-5.406,N=-13.54,X=22.014;function ut(M,O){w(M,2.651,O,.073,3.194,u,B,10),w(M,1.194,O,.156,.33,f,B,10,0,0,.89),w(M,1.408,O,.115,.131,u,B,10,0,0,.61),w(M,3.937,O,.086,.257,f,B,10,0,0,1.537);for(let[L,I,W,Z]of[[1.054,.193,.066,x],[1.371,.14,.049,_],[1.551,.091,.051,_],[3.716,.09,.082,_],[3.848,.114,.067,u],[4.005,.155,.054,_]])w(M,L,O,I,W,Z);H(M,4.092,O,.329,.116,.362,f,B),U(M,O,.776,.776)}function pt(M){H(0,4.185,M,7.242,.133,.122,h,G),H(0,4.111,M,7.276,.039,.141,u,B),H(0,4.629,M,.115,1.009,.126,h);for(let O of[-1,1]){let L=O*1.862;ut(L,M),R([0,5.073,M],[O*3.561,4.18,M],.083,h,G,.111);for(let I=0;I<3;I++){let W=I*.921,Z=.902-.242*W;I&&H(O*W,4.17+Z*.5,M,.068,Z,.078,h),R([O*W,4.169,M],[O*(W+.921),4.11+Z-.182,M],.068,h,G,.075)}for(let I of[-1,1]){let W=I*.915;R([L,3.421,M],[L+W,4.13,M],.069,u,B,.084);let Z=[L,3.351,M];for(let gt=1;gt<=7;gt++){let Gt=a*gt/7,jt=[L+(1-Math.cos(Gt))*W,3.351+Math.sin(Gt)*.765,M];K(Z,jt,.027,u,B,6),Z=jt}w(L+I*.229,4.009,M,.049,.061,_,B,8,a)}M<9&&R([L,3.483,M],[L,4.113,M+.784],.065,u,B,.065),M>-9&&R([L,3.483,M],[L,4.113,M-.784],.065,u,B,.065)}}Dt(xi,0,N,0,()=>{for(let M=0;M<6;M++)pt((M-2.5)*4.095);for(let M of[-1,1]){let O=-M*Math.atan(.25);for(let[L,I,W,Z]of[[0,1.06,2777457,ot],[1.06,1.684,9349795,Pt],[1.684,3.643,3372935,ot]])H(M*(L+I)/2,5.181-(L+I)*.125,0,(I-L)*1.031,.098,X,W,Z,0,0,O);for(let L=0;L<=44;L++){let I=(L/44-.5)*X;H(M*1.833,4.806,I,3.755,.084,.045,3766153,ot,0,0,O)}for(let L of[.026,1.084,1.679,2.453,3.636])H(M*L,5.086-L*.25,0,.087,.096,X,h);H(M*1.863,4.201,0,.147,.142,X,h),H(M*3.636,4.192,0,.092,.17,X,u),H(M*3.684,4.206,0,.045,.027,X,_,B);for(let L of[-X*.5,X*.5])H(M*1.833,4.692,L,3.793,.157,.112,u,ot,0,0,O),H(M*1.829,4.74,L,3.821,.043,.127,v,B,0,0,O),H(M*1.821,4.101,L,3.683,.102,.097,h)}w(0,5.206,0,.097,X+.132,u,ot,12,a);for(let M=0;M<5;M++){let O=(M-2)*4.095;for(let L of[-1,1])H(L*1.863,3.932,O,.022,.519,.022,m),dt(L*1.863,3.478,O,1.012)}for(let M of[-8.17,0,8.17]){for(let O of[-.223,.223])H(2.991+O,3.992,M,.014,.292,.02,f,B);H(2.991,3.531,M,.661,.664,.089,f,B),bt(2.991,3.531,M+.05,.619,.621,Ae),bt(2.991,3.531,M-.05,.619,.621,Ae,0,o)}});function tt(M,O,L,I){Dt(M,0,O,L,()=>{for(let W of[-1,1]){let Z=1.116*W;w(Z,2.183,0,.052,2.302,u),w(Z,1.197,0,.095,.351,f);for(let gt of[1.337,2.008,3.209])w(Z,gt,0,.071,.064,_);w(Z,3.291,0,.093,.081,u,B,12,0,0,.39),U(Z,0,.67,.72)}Kt(0,2.609,0,2.613,.997,.146,.063,f,B);for(let W of[0,o])Dt(0,0,0,W,()=>{H(0,2.61,.077,2.55,.929,.022,_,B),bt(0,2.612,.093,2.513,.882,Y);for(let Z of[-1.211,1.211])for(let gt of[2.209,3.022])w(Z,gt,.1,.018,.021,_,B,8,a)});if(I){for(let W of[-.834,.834])R([W,3.095,0],[W,3.269,.113],.032,f,B);H(0,3.255,.085,2.283,.069,.195,u,B),H(0,3.214,.151,2.181,.023,.047,16773572,rt)}})}tt(-3.071,8.069,1.133,!0),tt(-4.529,-13.54,a,!1),tt(-5.79,-23.114,a,!1);function Vt(M,O,L){Dt(M,0,O,L,()=>{U(0,0,3.13,1.431);for(let I=0;I<6;I++){let W=(I-2.5)*.096;H(0,1.509+W*W*.31,W,2.307,.063,.085,I%2?12218429:13994825,xt,-W*.57)}for(let I=0;I<4;I++){let W=1.654+I*.111,Z=-.271-I*.021;H(0,W,Z,2.303,.096,.058,I%2?13072957:13864017,xt,-.176);for(let gt of[-1,1])w(gt*.901,W,Z+.034,.015,.019,_,B,6,a)}for(let I of[-1,1]){let W=I*.897;H(W,1.441,0,.072,.073,.601,f,B),R([W,1.402,-.254],[W,2.021,-.382],.071,u,B);for(let Z of[-1,1])R([W,1.449,Z*.122],[W,1.077,Z*.229],.072,f,B),H(W,1.054,Z*.239,.111,.052,.168,u,B);K([W,1.439,.211],[W,1.699,.22],.028,u),K([W,1.699,.22],[W,1.746,-.33],.032,u),w(W,1.702,.223,.045,.054,_)}H(0,1.319,0,1.877,.074,.071,f,B)})}Vt(-5.717,10.324,.57);for(let M of[-5.318,-9.39,-17.67,-21.36])Vt(-4.854,M,a);for(let M of[-7.162,-15.514,-19.636])Vt(-6.335,M,-a);function Yt(M,O,L,I,W,Z,gt){Dt(M,O,L,W,()=>{let Gt=.524*I,jt=.739*I,Qt=.313*I;Kt(0,Gt/2,0,jt,Gt,Qt,.063*I,Z);for(let qt of[-1,1]){H(qt*jt*.29,Gt/2,0,.058*I,Gt+.008,Qt+.008,gt,xt);for(let le of[-1,1])Kt(qt*(jt/2-.041*I),Gt*.5+le*(Gt*.5-.041*I),0,.094*I,.101*I,Qt+.011,.021*I,gt),H(qt*.29*jt,Gt*.74,le*(Qt/2+.012),.071*I,.077*I,.019,_,B),H(qt*.29*jt,Gt*.74,le*(Qt/2+.024),.046*I,.045*I,.012,g);w(qt*.117*I,Gt+.032*I,0,.014*I,.061*I,_)}w(0,Gt+.061*I,0,.022*I,.247*I,g,G,10,0,a),H(0,Gt*.355,Qt/2+.011,.162*I,.102*I,.015,h,G,0,0,.281),H(0,Gt*.355,Qt/2+.024,.132*I,.072*I,.017,3373691,G,0,0,.281),O<1.1&&U(0,0,jt*1.81,Qt*2.48,.009)})}Yt(-5.831,1.023,11.385,1.091,.458,10307626,g),Yt(-6.579,1.023,11.558,.868,.314,3567986,7552036),Yt(-5.334,1.545,10.078,.698,.536,13730363,7613986),Yt(-4.85,1.543,-5.51,.807,a,3765360,g);let re=mt(256,256,(M,O,L)=>{y(M,0,0,O,L,"#cd422d"),y(M,60,29,136,17,"#fff3d7"),y(M,60,66,136,17,"#fff3d7"),y(M,119,76,18,61,"#fff3d7"),A(M,"MAIL",128,174,46,J),A(M,"P O S T",128,222,23,J,"Georgia")});Dt(-4.559,0,8.835,.885,()=>{U(0,0,1.016,1.056),w(0,1.121,0,.222,.188,m,B,24,0,0,.81),w(0,1.381,0,.115,.419,x,B,24),w(0,1.602,0,.216,.107,9382433,B,24),w(0,2.051,0,.227,.88,13385772,B,32),w(0,2.486,0,.269,.087,T,B,32),w(0,2.584,0,.263,.113,14108974,B,32,0,0,.373),w(0,2.664,0,.075,.058,T,B,20,0,0,.431),Kt(0,2.315,.212,.345,.114,.137,.023,10367531,B),H(0,2.315,.284,.271,.051,.014,3616296),bt(0,2.109,.231,.224,.228,re),H(0,1.845,.204,.245,.187,.055,8660257,B),H(0,1.844,.239,.222,.156,.022,h);for(let M=-2;M<=2;M++)H(0,1.841+M*.022,.254,.173,.007,.005,3821657)}),Dt(-6.972,0,7.743,.419,()=>{C(0,1.542,0,.521,.813,se,p);for(let M of[-1,1])H(M*.281,1.545,0,.045,1.047,.061,p,xt),R([M*.281,1.931,-.031],[M*.281,1.049,-.353],.048,p,xt),w(M*.281,1.917,.05,.022,.041,_,B,10,a);U(0,-.08,1.211,.722)});for(let[M,O,L]of[[-3.341,13.416,0],[-8.28,13.399,0],[-10.852,-10.417,-a]])Dt(M,1.594,O,L,()=>{for(let I=0;I<4;I++){let W=o/6+I*a;for(let[Gt,jt,Qt]of[[W,1.138,15819572],[W+1.138,a-1.138,h]])vt(new si(.301,.074,9,14,jt),0,0,0,1,1,1,Qt,G,0,0,Gt);let Z=W+1.32,gt=[Math.cos(Z)*.349,Math.sin(Z)*.349,-.011];for(let Gt=1;Gt<=6;Gt++){let jt=Z+a*Gt/6,Qt=.35+Math.sin(Gt*o/6)*.086,qt=[Math.cos(jt)*Qt,Math.sin(jt)*Qt,-.012];K(gt,qt,.011,h,G,6),gt=qt}}H(0,.1,-.119,.078,.826,.081,u,B)});for(let M of[-9.697,-6.28,-2.865]){H(M,.553,13.551,.371,.383,.104,x,B),w(M,.592,13.629,.084,.156,m,B,12,a),vt(new si(.115,.023,8,18),M,.494,13.737,1,1,1,11433537,B,-.124);for(let O of[-.135,.135])for(let L of[-.133,.133])w(M+O,.557+L,13.608,.018,.032,_,B,6,a)}let ae=[],ge=F(128,512,(M,O,L)=>{y(M,0,0,O,L,"#fef5cc"),y(M,0,0,O,32,"#d95235"),S(M,64,101,33,"#e36244");for(let I=0;I<3;I++)A(M,"SUMMER SEA"[I],64,212+78*I,65,yt);for(let I=0;I<3;I++)for(let W=0;W<=6;W++)S(M,22*W,457+I*22,18,["#8dc8c8","#5799ad","#346188"][I])}),_e=new dn({map:ge,side:Ve,roughness:.69});for(let[M,O]of[1.62,3.702,7.869].entries()){let L=M===2?-5.34:-2.872,I=M===2?3.317:4.173;w(L,I-.154,O,.005,.318,g,G,6),w(L,I-.384,O,.073,.142,6794931,B,16,0,0,.27),w(L,I-.458,O,.077,.026,_,B,16),w(L,I-.486,O,.029,.08,T);let W=new we(new un(.096,.375,1,4).translate(0,-.19,0),_e);W.position.set(L,I-.511,O),s.add(W),ae.push(W)}let ce=F(128,128,(M,O,L)=>{let I=M.createRadialGradient(64,64,0,64,64,64);I.addColorStop(0,"#fffadcff"),I.addColorStop(.12,"#ffd786aa"),I.addColorStop(.45,"#ffba6027"),I.addColorStop(1,"#ffa33900"),y(M,0,0,O,L,I)}),Ce=new zs({map:ce,transparent:!0,blending:yr,depthWrite:!1,opacity:.1});for(let[M,O]of n){let L=new Cr(Ce);L.position.copy(M),L.scale.set(O,O,1),s.add(L)}for(let[M,O]of t){let L=new de;for(let[W,Z,gt]of[["position",O.P,3],["normal",O.N,3],["color",O.C,3],["uv",O.U,2]])L.setAttribute(W,new $t(Z,gt));L.setIndex(O.I),L.computeBoundingSphere();let I=new we(L,M);I.castShadow=!M.transparent&&!e.some(([W])=>W===M)&&M!==At&&M!==Ht&&M!==rt,I.receiveShadow=!M.transparent&&M!==rt,s.add(I)}t.clear(),Ft.clear(),Nt.clear();function ke(M,O=0){rt.emissiveIntensity=.35+O*2.34,Pt.emissiveIntensity=.041+O*1.011,Ce.opacity=.108+O*.721,et.opacity=O*.29,et.visible=O>.012;for(let[L,I]of e)L.emissiveIntensity=I+O*(.297+I*2.2);for(let L of kn)L.rotation.z=-o*(M%60)/30;ae.forEach((L,I)=>{let W=M*2.035+I*1.433;L.rotation.set(.231+Math.sin(W)*.219,.672+.217*Math.sin(W*.71),.22+Math.cos(W*1.17)*.182,"YXZ")})}__dyn(St.map);__dyn(Y.map);return ke(0,0),{group:s,update:ke,redraw:__repaint,anchorMat:Y}}function km(){let s=new _n;s.name="SAKURA";let t=82647;function e(){return t=Math.imul(t,1664525)+1013904223>>>0,t/4294967296}let n=(U,et)=>U+(et-U)*e(),i=U=>U[Math.floor(e()*U.length)],{sin:r,cos:o,PI:a}=Math,c=a*2,l=(U=0,et=0,dt=0)=>new z(U,et,dt),h=U=>new Xt(U),u=l(0,1,0),f=l(.65,.79,.36).normalize(),d=(U,et,dt=0)=>l(o(U)*et,dt,r(U)*et),m=()=>{let U=n(-1,1);return d(c*e(),Math.sqrt(1-U*U),U)},x=U=>{let et=document.createElement("canvas");return et.width=et.height=U,et.getContext("2d")},g=(U,et=!1)=>{let dt=new zi(U.canvas);return dt.colorSpace=sn,dt.anisotropy=2,et&&(dt.wrapS=dt.wrapT=ni),dt};function p(){let U=x(1024),et=(mt,J,yt,Lt,Ot=1)=>{U.fillStyle=Lt,U.beginPath(),U.ellipse(mt,J,yt,yt*Ot,0,0,c),U.fill()},dt=(mt,J,yt,Lt)=>{U.lineWidth=yt,U.strokeStyle=Lt,U.beginPath(),U.moveTo(mt[0],mt[1]),U.lineTo(J[0],J[1]),U.stroke()},$=(mt,J)=>{let yt=U.createLinearGradient(0,0,0,-1);yt.addColorStop(0,mt),yt.addColorStop(.78,J),U.fillStyle=yt,U.beginPath(),U.moveTo(0,.05),U.bezierCurveTo(-.27,-.12,-.53,-.74,-.12,-.99),U.lineTo(0,-.875),U.lineTo(.12,-.99),U.bezierCurveTo(.47,-.88,.4,-.31,0,.05),U.fill(),U.lineWidth=.014,U.strokeStyle="rgba(230,125,162,.32)",U.beginPath(),U.moveTo(0,0),U.quadraticCurveTo(-.12,-.37,-.11,-.74),U.stroke()},lt=(mt,J,yt,Lt=!1,Ot=!1)=>{U.save(),U.translate(mt,J),U.rotate(e()*c),U.scale(yt,yt*n(.77,1));let V=Lt?13:5;for(let St=0;St<V;St++){U.save(),U.rotate(St*c/V+n(-.04,.04)),U.scale(Lt?.37:1.39,n(.85,1.04));let Y=Ot?"#fff":i(["#ffecd9","#ffe2ef","#ffffff","#ffebf0","#fffffe"]);$(Ot?"#ffede5":"#f597b6",Y),U.restore()}if(Lt){et(0,0,.32,"#ec8a16"),et(.02,-.03,.27,"#ffcf39");for(let St=0;St<23;St++)et(n(-.17,.17),n(-.17,.17),.04,"#fff08c")}else{et(0,0,.15,Ot?"#fdd169":"#e57793");for(let St=0;St<8;St++)U.rotate(c/8),dt([0,0],[.04,-.29],.023,"#ffedab"),et(.04,-.29,.037,"#fffcd3")}U.restore()};function at(mt,J,yt,Lt,Ot,V=!1){U.save(),U.translate(mt,J),U.rotate(yt),U.scale(Lt,Ot),U.beginPath(),U.moveTo(0,0),V?(U.bezierCurveTo(-.41,.19,-.45,-.21,-.52,-.37),U.lineTo(-.24,-.35),U.quadraticCurveTo(-.31,-.5,-.36,-.71),U.quadraticCurveTo(-.19,-.62,-.14,-.61),U.lineTo(0,-1),U.lineTo(.14,-.61),U.quadraticCurveTo(.19,-.62,.36,-.71),U.quadraticCurveTo(.31,-.5,.24,-.35),U.lineTo(.52,-.37),U.bezierCurveTo(.45,-.21,.41,.19,0,0)):(U.bezierCurveTo(-.8,-.23,-.42,-.72,0,-1),U.bezierCurveTo(.15,-.87,.89,-.24,0,0)),U.clip();let St=U.createLinearGradient(0,0,0,-1);St.addColorStop(0,"#889c85"),St.addColorStop(.6,"#edf8db"),St.addColorStop(1,"#fffddc"),U.fillStyle=St,U.fill(),U.fillStyle="rgba(32,110,98,.21)",U.fillRect(-1,-1,1,2);for(let Y=1;Y<7;Y++)for(let _t of[-1,1])dt([0,-Y/8],[_t*.38,-Y/8-.13],.012,"#fcffe590");dt([0,0],[0,-.91],.023,"#fcffe590"),U.restore()}for(let mt=0;mt<16;mt++){if(U.save(),U.translate(mt%4*256+128,Math.floor(mt/4)*256+128),U.beginPath(),U.rect(-123,-123,246,246),U.clip(),mt<7){let J=mt<4?19:mt<6?10:5,yt=[];for(let Lt=0;Lt<J;Lt++){let Ot=c*(Lt/J+e()*.08),V=n(21,83),St=V*o(Ot),Y=V*r(Ot)*.93;J<12&&(dt([0,65],[St*.65,Y*.6+8],2.4,"#95525b"),dt([St*.65,Y*.6+8],[St,Y],1.4,"#ad6368")),J>12&&et(St,Y,n(19,28),"#f6c4d6");for(let _t=0;_t<(J<12?3:5);_t++)yt.push([St+n(-17,17),Y+n(-17,17),n(10,23)])}yt.sort((Lt,Ot)=>Ot[1]-Lt[1]);for(let Lt of yt)lt(...Lt)}else if(mt===7)lt(-27,11,73),lt(48,-37,57),lt(36,59,47);else if(mt===8)at(0,120,0,235,238);else if(mt===9)for(let J=-2;J<=2;J++)at(0,119,.23*J,51,222-Math.abs(J)*19);else if(mt===10)at(0,93,0,232,213,!0);else if(mt===11){dt([0,113],[0,-97],5,"#cfefc7");for(let J=0;J<6;J++)for(let yt of[-1,1])at(0,94-J*32,yt*1.04,41,115-J*13);at(0,-75,0,28,47)}else if(mt===12)lt(0,0,110,!1,!0);else if(mt===13)lt(0,0,114,!0,!0);else if(mt===14)for(let J=0;J<15;J++){let yt=J*2.39996,Lt=Math.sqrt(J)*22;lt(Lt*r(yt),Lt*o(yt),n(23,33),!1,!0)}else U.translate(0,117),U.scale(299,231),$("#fd9aad","#fff3ec");U.restore()}return g(U)}function _(){let U=x(512);U.fillStyle="#c9a194",U.fillRect(0,0,512,512);for(let et=0;et<5700;et++){let dt=e()*512,$=e()*512,lt=et<740,at=lt?n(28,158):n(.6,3.1),mt=lt?n(2,19):n(1,38);U.fillStyle=i(["#722f381c","#30183337","#ffeecc28","#ffce9960"]);for(let J of[0,-512])for(let yt of[0,-512])U.beginPath(),U.moveTo(dt+J,$+yt),U.lineTo(dt+J+mt,$+yt-.095*mt),U.lineTo(dt+J+mt*.67+r($)*5,$+yt+at),U.lineTo(dt+J+mt*.25+r($)*5,$+yt+at),U.fill()}return g(U,!0)}let T=p();class v{constructor(){this.p=[],this.c=[],this.uv=[],this.i=[],this.w=[]}vertex(et,dt,$=0,lt=0,at=0){this.p.push(et.x,et.y,et.z),this.c.push(dt.r,dt.g,dt.b),this.uv.push($,lt),this.w.push(at)}quad(et,dt,$,lt){this.i.push(et,dt,lt,dt,$,lt)}card(et,dt,$,lt,at,mt,J=0,yt=J){let Lt=this.p.length/3,Ot=lt%4*.25,V=.75-Math.floor(lt/4)*.25,St=et.clone().addScaledVector(dt,-.5);this.vertex(St,at,Ot,V,J),this.vertex(St.add(dt),at,Ot+.25,V,J),this.vertex(St.add($),mt,Ot+.25,V+.25,yt),this.vertex(St.sub(dt),mt,Ot,V+.25,yt),this.quad(Lt,Lt+1,Lt+2,Lt+3)}geometry(et=!0){let dt=new de;return dt.setAttribute("position",new $t(this.p,3)),dt.setAttribute("color",new $t(this.c,3)),dt.setAttribute("uv",new $t(this.uv,2)),et||dt.setAttribute("flutter",new $t(this.w,1)),dt.setIndex(this.i),et&&dt.computeVertexNormals(),dt.computeBoundingSphere(),dt}}let F=new v,E=new v,b=new v,A=new v,y={value:0};function S(U){U.uniforms.oceanWindTime=y,U.vertexShader=`uniform float oceanWindTime; attribute float flutter;
`+U.vertexShader,U.vertexShader=U.vertexShader.replace("#include <begin_vertex>",`
      #include <begin_vertex>
      float breeze=oceanWindTime*1.31-dot(position.xz,vec2(.68,-.34));
      float wave=sin(breeze)*.65+.35*sin(2.21*breeze+position.y*2.9);
      transformed.x+=flutter*wave;
      transformed.y+=.28*flutter*cos(breeze*1.62+position.y);
      transformed.z+=.6*flutter*cos(breeze+position.y+.32*position.x);
    `)}function P(U,et,dt,$=6,lt=7,at=0){let mt=new zr(U),J,yt,Lt,Ot=0,V=n(0,.7),St=h(8872808).lerp(h(14193777),at);for(let Y=0;Y<=lt;Y++){let _t=Y/lt,Ut=mt.getPoint(_t);J&&(Ot+=Ut.distanceTo(J)),J=Ut;let Bt=mt.getTangent(_t);yt||(yt=Math.abs(Bt.y)>.9?l(1,0,0):u.clone()),Lt=l().crossVectors(Bt,yt).normalize(),yt.crossVectors(Lt,Bt).normalize();let se=dt+(et-dt)*Math.pow(1-_t,.81),me=F.p.length/3;for(let Ae=0;Ae<=$;Ae++){let Se=c*Ae/$,C=se*(1+.096*r(Se*5+Y*.42)+.052*o(Se*2-Y*.66)),D=St.clone().multiplyScalar(.87+.15*r(Se*5+Y*.42)+.13*_t),q=Ut.clone().addScaledVector(yt,o(Se)*C).addScaledVector(Lt,r(Se)*C);F.vertex(q,D,V+Ae/$,Ot*.64),Ae<$&&Y&&F.quad(me+Ae-$-1,me+Ae-$,me+Ae+1,me+Ae)}}}function j(U,et,dt,$,lt=32){for(let at=0;at<$.length;at++){let[mt,J,yt]=$[at],Lt=E.p.length/3;for(let Ot=0;Ot<lt;Ot++)if(E.vertex(d(Ot*c/lt,mt*et,dt+J).add(U),h(yt)),at>0){let V=Lt+Ot,St=Lt+(Ot+1)%lt;E.quad(V-lt,V,St,St-lt)}}}function Q(U,et){j(U,et,0,[[.91,-.01,6378080],[.96,.028,7365235],[.96,.09,12560282],[.94,.1,13350821],[.94,.26,11965059],[1,.268,15257263],[1,.314,15983555],[.984,.34,16772043],[.84,.34,16771788],[.83,.265,9070946],[.829,.267,6307911],[.55,.32,5848385],[0,.38,3747385]]),j(U,et,0,[[.95,.16,9592919],[.95,.184,15841131],[.945,.193,16768900]],32)}let G=[10701688,13790102,16094128,16763091,16774376].map(h);function B(U){let et=Math.max(0,Math.min(3.9999,U*4)),dt=Math.floor(et);return G[dt].clone().lerp(G[dt+1],et-dt).multiplyScalar(1+Math.max(0,U-.81)*.67)}function ot(U,et,dt,$){let lt=Math.round((16+24*et)*$),at=c*e();for(let mt=0;mt<lt;mt++){let J=mt>lt*.79,yt=2*(mt+.5)/lt-1,Lt=mt*2.39996+at,Ot=d(Lt,Math.sqrt(1-yt*yt),yt),V=et*n(.77,1.09)*(J?.83:1)/Math.sqrt($),St=Ot.clone().multiply(l(1,.73,.97)).multiplyScalar(et*n(.44,.84)).add(U),Y=m().addScaledVector(Ot,.65).normalize(),_t=l().crossVectors(Math.abs(Y.y)>.95?l(1,0,0):u,Y).normalize();_t.applyAxisAngle(Y,n(-.55,.55));let Ut=l().crossVectors(Y,_t).multiplyScalar(V*n(.86,1.21)),Bt=dt+Ot.dot(f)*.224+Ot.y*.115+n(-.105,.075),se=B(Bt-.074),me=B(Bt+.081),Ae=Math.floor(e()*(J?6:4));A.card(St.addScaledVector(Ut,-.5),_t.multiplyScalar(V),Ut,Ae,se,me,.041,.096)}if(!($<.7))for(let mt=0;mt<10;mt++){let J=m(),yt=e()*c,Lt=J.clone().multiply(l(1,.7,1)).multiplyScalar(et*n(.74,1.04)).add(U),Ot=n(.14,.41)*et,V=dt+J.dot(f)*.22+n(-.012,.13);A.card(Lt,d(yt,Ot),d(yt+a*.5,Ot*.39,Ot),i([4,5,6,7]),B(V-.1),B(V+.09),.04,.101)}}function It(U,et,dt,$,lt){let at=l(U,1.02,et),mt=lt>=.7?.9:.7,J=(D,q,it)=>l(D,q,it).multiplyScalar(dt).applyAxisAngle(u,$).add(at);Q(at,mt);let yt=(D,q,it,ht)=>{let Ct=ht.map(zt=>J(...zt));return P(Ct,D*dt,q*dt,Math.ceil(it*lt)+3,Math.ceil(ht.length*lt*2.5)+2,.12),Ct[Ct.length-1]};for(let D=0;D<7;D++){let q=D*c/7+n(-.25,.25);P([J(.08,.72,.06),d(q,.29,.42).add(at),d(q,mt*.8,.266).add(at)],dt*n(.083,.173),.02,7,6,.07)}let Lt=[],Ot=(D,q,it=.99,ht=.091)=>{let Ct=yt(ht,.018,5,[D,...q]),zt=it*dt;Lt.push([Ct,zt]);let oe=lt>.65?4:3;for(let ee=0;ee<oe;ee++){let pe=c*ee/oe+n(-.6,.6),xe=d(pe,zt*n(.65,1.04),zt*n(-.54,.29)).add(Ct),Me=Ct.clone().lerp(xe,.48).addScaledVector(u,-zt*n(.07,.34));if(P([Ct,Me,xe],.034*dt,.007,4,3,.45),Lt.push([xe,n(.43,.72)*zt]),lt>.65&&e()<.68){let Sn=d(pe+.4,zt*n(.31,.72),-zt*n(.51,.81)).add(xe),kn=xe.clone().lerp(Sn,.5).add(d(pe+.6,zt*.135));P([xe,kn,Sn],.016*dt,.003,4,4,.56);let Kn=n(.35,.62);for(let xi=0;xi<6;xi++){let N=(xi+.5)/6,X=xe.clone().lerp(kn,N*2);N>.5&&X.copy(kn).lerp(Sn,N*2-1);let ut=(.43-.19*N)*dt,pt=c*e();A.card(X.addScaledVector(u,-ut*.5),d(pt,ut),d(pt+.5*a,ut*.33,ut),i([4,5,6]),B(Kn-.07),B(Kn+.22),.047,.09)}}}},V=[-.36,1.99,.02],St=[-.46,2.57,-.04],Y=[-.18,3.26,-.24],_t=[.17,4.02,-.46],Ut=[.73,4.9,-.62],Bt=[.76,5.44,-.48];yt(.386,.125,13,[[0,.19,0],[.056,.61,.075],[-.11,1.24,.045],V,St,[-.342,2.89,-.17],Y,_t,[.56,4.43,-.52],Ut,Bt]),Ot(Bt,[[.37,5.99,-.24],[.46,6.65,.08]],1.14,.125),Ot(Bt,[[1.48,5.81,-.61],[1.95,6.39,-.26]],1.21,.11),Ot(Ut,[[.62,5.13,.13],[.08,5.28,1.05],[-.03,5.88,1.62]],1.06,.085),Ot(_t,[[-.28,4.36,-1.35],[-.55,4.64,-1.72],[-.28,5.37,-2.04]],1.13,.085);let se=[-1.41,3.45,.06],me=[-1.76,4.51,.21];yt(.21,.105,8,[St,[-.89,3.05,.1],se,[-1.69,4,.24],me]),Ot(me,[[-1.49,5.22,.4],[-1.67,5.88,.58]],1.36,.11),Ot(me,[[-2.03,4.85,-.37],[-2.19,5.43,-1.18]],1.1,.083),Ot(se,[[-2.18,3.52,.18],[-2.81,3.48,.39],[-3.34,3.91,.51]],.91,.093),Ot(se,[[-1.21,3.82,.57],[-1.4,4.03,1.35],[-1.21,4.49,2.06]],1.08,.089),Ot(V,[[-.43,2.55,-.58],[-1.34,2.88,-1.12],[-1.7,3.66,-1.65]],.86,.093);let Ae=[1.07,3.87,-.76],Se=[2.28,4.82,-1.05],C=[3.02,5.36,-1.35];yt(.174,.075,8,[Y,[.51,3.46,-.52],Ae,[1.73,4.42,-.69],Se,C]),Ot(Ae,[[1.51,4.51,-1.56],[1.98,5.04,-2.45],[2.18,5.85,-3.06]],.78,.071),Ot(Se,[[2.68,5.38,-.51],[2.94,5.73,.04],[3.47,6.21,.24]],1.04,.08),Ot(C,[[3.81,5.47,-1.67],[4.35,5.97,-1.79],[4.93,6.18,-2.16]],.92,.079),Ot(C,[[3.26,5.83,-1.94],[3.36,6.36,-2.7]],1.08,.07),Ot(_t,[[.82,4.08,.35],[1.04,4.42,1.07],[1.32,4.81,1.55]],.83,.095);for(let[D,q]of Lt){let it=0;for(let[zt,oe]of Lt){let ee=zt.clone().sub(D),pe=ee.dot(f);if(pe<q*.32)continue;let xe=ee.addScaledVector(f,-pe).length();it+=Math.max(0,1-xe/(oe+q*.71))*oe/(pe+.85)}let Ct=.7+((D.y-1.02)/dt-5.32)*.068-Math.min(.32,it*.226)+n(-.076,.061);ot(D,q,Ct,lt)}for(let D=0;D<68;D++){let q=d(D*2.4,n(.39,mt*.825),.306).add(at);Wt(q,n(.14,.39),e()>.43)}}let rt=[6925408,5346140,8634948,3641429,5082970,10140223],Pt=[9477373,8812002,13147133,15385855,16759500],xt=[16737654,16754824,16741005,16742819,16765524,16445658];function Wt(U,et,dt=!1,$=0){let lt=4+Math.floor(3*e()),at=c*e();for(let _t=0;_t<lt;_t++){let Ut=_t*2.4+at,Bt=d(Ut,et*n(.21,.78),et*n(.35,.86)),se=i([8,8,9,11]),me=n(.19,.42)*et*(se===8?.7:1.28),Ae=h(i(rt)).multiplyScalar(n(.71,1.35));b.card(U,d(Ut+a*.5,me,n(-.02,.02)),Bt,se,h(1794901),Ae,0,et*.09)}if(!dt)return;let mt=n(.92,1.65)*et,J=d(at,et*.38,mt),yt=d(at+a*.5,.014);b.card(U,yt,J,8,h(1853242),h(11127129),0,et*.137);let Lt=J.add(U),Ot=$<-.22||e()<.14,V=Ot?14:$>.53?13:12,St=h(i(Ot?Pt:V===13?[16776437,16762190,16773323]:xt)).multiplyScalar(n(.94,1.25)),Y=Ot?n(.13,.226):n(.082,.145);for(let _t=0;_t<(Ot?3:1);_t++){let Ut=m();Ut.y=Math.abs(Ut.y)*.83+.19,Ut.x+=.31,Ut.z+=.42,Ut.normalize();let Bt=l().crossVectors(u,Ut).normalize(),se=l().crossVectors(Ut,Bt).multiplyScalar(Y),me=Lt.clone().addScaledVector(Ut,_t*.1*Y).addScaledVector(se,-.49);b.card(me,Bt.multiplyScalar(Y),se,V,St.clone().multiplyScalar(.72),St,et*.137,et*.14)}}function At(U,et,dt){let $=U.clone();b.card(U.clone().add(l(0,0,-.17)),l(.13,0,0),l(0,.006,.24),10,h(3302471),h(9353036),0,.008);let lt=n(0,c),at=Math.ceil(et*16);for(let mt=1;mt<=at;mt++){let J=mt/at,yt=U.clone().add(l(dt*J+.045*r(9*J+lt),-et*J,.034*r(J*6.27)-.027*J)),Lt=yt.clone().sub($),Ot=h(i(rt)).multiplyScalar(1.24-.52*J);b.card($,l(.016,0,0),Lt,8,h(5346646),h(5346646),0,.015*J);let V=mt%2?1:-1,St=n(.115,.196)*(1-J*.39),Y=l(n(.46,.84)*V,-n(.26,.92),.44).multiplyScalar(St);b.card($,l(.73,.46*V,.06).multiplyScalar(St),Y,10,h(3302471),Ot,0,.018*J+.01),$=yt}}function Ht(U,et,dt,$,lt=0){let at=[[.9,.91,-.004,4209730],[.98,.97,.03,3691345],[.97,.97,.067,4679010],[.963,.97,.073,5407874],[.972,.98,.146,5866874],[.967,.97,.15,3036249],[.98,.988,.202,4353650],[1,1,.207,14986342],[1,1,.22,14661482],[.998,.998,.236,16773054],[.96,.87,.235,16770217],[.955,.85,.205,8475210],[0,0,.212,5519417]],mt;for(let[J,yt,Lt,Ot]of at){let V=[[-1,1],[1,1],[1,-1],[-1,-1]].map(([St,Y])=>l(St*dt*.5*J,Lt,Y*$*.5*yt).applyAxisAngle(u,lt).add(l(U,1.021,et)));if(mt)for(let St=0;St<4;St++){let Y=E.p.length/3,_t=(St+1)%4;E.vertex(mt[St],h(Ot)),E.vertex(mt[_t],h(Ot)),E.vertex(V[_t],h(Ot)),E.vertex(V[St],h(Ot)),E.quad(Y,Y+1,Y+2,Y+3)}mt=V}}let ct=8.23/5;for(let U of[0,2,3])Ht(-10.65+ct*(U+.5),13.267,ct-.181,.451);for(let U=-10.94;U<-1.73;U+=n(.052,.12)){let et=Math.floor((U+10.94)*5/9.21);if(et===1||et===4)continue;let dt=-10.65+ct*(et+.5),$=dt+((U+10.94)*8.23/9.21-10.65-dt)*.794,lt=.49+.23*r(3.9*$)+.14*r(.7*$);for(let at=0;at<3;at++){let mt=l($+n(-.04,.04),1.224,13.397-at*.131+n(-.036,.036)),J=.61*r(3.6*$)+.4*o($*.97);Wt(mt,(.15+lt*.39)*n(.7,1.41),e()<.88,J)}e()<.64&&At(l($,1.25,13.553),n(.29,1.06)*(.45+lt),n(-.19,.19))}for(let U=0;U<20;U++){let et=13.21-(U+.5)*1.9945;if(![-8.82,-16.08,-23.74].some(dt=>Math.abs(dt-et)<1.66)){Ht(-10.683,et,1.806,.449,a*.5);for(let dt=-.8;dt<.84;dt+=n(.115,.185))Wt(l(n(-10.845,-10.544),1.225,et+dt),n(.26,.66),e()<.48,r(et))}}let Mt=[16776939,16774887,16771315,16758738,16747695,16738183,16767704];function kt(U,et,dt,$){let lt=h(i(Mt)).multiplyScalar(dt*n(1.01,1.4)),at=n(0,c),mt=l(n(-.025,.025),et*r(at),-et*o(at)),J=l(n(-.04,.03),et*o(at),et*r(at));b.card(U.clone().addScaledVector(J,-.5),mt,J,i([12,12,12,14]),lt.clone().multiplyScalar(.74),lt,$,$)}function Nt(U,et){let dt=l(-1.518,1.249,U),$=c*e(),lt=n(-.141,.141);b.card(l(-1.728,1.229,U),l(0,0,.14),l(.225,.037,.02),8,h(3238725),h(8502605),0,.013);let at=dt;for(let mt=1;mt<=et;mt++){let J=mt/et,yt=n(.084,.193)*(1-.24*J),Lt=l(-1.516+.012*r($+J*4.1),1.258-.058*mt,U+lt*J+.033*o($+7*J)),Ot=.014*J;b.card(at,l(0,0,.023),Lt.clone().sub(at),8,h(3234102),h(7774022),Ot,Ot);let V=mt%2===0?1:-1,St=yt*n(.39,.91),Y=h(i(rt)).multiplyScalar(n(.82,1.32)-.36*J),_t=l(.012,-St,yt*.68*V);if(b.card(at,l(.015,yt*.69,yt*.59*V),_t,i([8,8,10]),h(2384971),Y,Ot,Ot+.007),e()<.34&&(J<.8||mt<7)){let Ut=at.clone().add(l(.022,-.026,n(-.09,.09)));kt(Ut,n(.075,.134),1.22-.31*J,Ot+.006)}at=Lt}}let Zt=b.p.length/3;for(let U=0;U<3;U++){let et=10.4+U*1.19;Ht(-1.721,et,1.162,.24,a*.5);for(let dt=-.5;dt<=.5;dt+=n(.055,.093)){let $=l(n(-1.78,-1.666),1.225,et+dt),lt=(.296+.083*o(et*3.6+dt*3.8))*n(.69,1.25);Wt($,lt,e()<.47,.81);for(let mt=0;mt<3;mt++){let J=$.clone().add(l(n(.038,.147),n(.053,lt*1.14),n(-.06,.06)));kt(J,n(.088,.162),1.13,.023)}let at=.39+.28*r(et*5+dt*5)+.18*o(et*11+dt*12);Nt(et+dt,Math.round(3+at*n(9,17)))}}for(let U=Zt;U<b.p.length/3;U++){let et=b.p[U*3+1];b.p[U*3]=oi.clamp(b.p[U*3],-1.93,et>1.28?-1.532:-1.485),b.p[U*3+2]=oi.clamp(b.p[U*3+2],9.807,13.408),b.w[U]=Math.min(b.w[U],.021)}t=567488,It(-3.6,11,1,0,1),It(-9,8.7,.947,1.84,.82),It(-10.2,-8.82,.81,1.04,.52),It(-10.25,-16.08,1.12,2.58,.54),It(-10.2,-23.74,.74,.35,.43);let nt=new v,Et=x(512),ie=[["また会おう",16642252,[-.89,3.05,.1],.345,.28,-.82],["よい旅を",4297629,[-2.18,3.52,.18],.26,.35,-1.33],["海の彼方へ",14182495,[.51,3.46,-.52],.32,.31,-.67],["いつかまた",16643285,[1.07,3.87,-.76],.41,.37,-1.47],["幸せに",3430009,[-1.4,4.03,1.35],.4,.365,-.77],["旅の無事",15186003,[.82,4.08,.35],.24,.33,-1.58],["晴れの日",16511687,[-1.41,3.45,.06],.42,.31,-1.96],["風にのる",5152161,[1.73,4.42,-.69],.32,.34,-.9]];for(let U=0;U<ie.length;U++){let[et,dt,$,lt,at,mt]=ie[U],J=Et,yt=[0,3,5,6].includes(U);J.save(),J.translate(64*U,0),J.beginPath(),J.rect(0,0,64,512),J.clip(),J.fillStyle="#"+h(dt).getHexString(),J.fillRect(0,0,64,512),J.strokeStyle=yt?"#c99049":"#ffdca0",J.lineWidth=1.3,J.strokeRect(5,9,54,494),J.lineWidth=2,J.beginPath(),J.arc(32,30,8,0,c),J.stroke(),J.fillStyle="#853735",J.fill();for(let Bt=0;Bt<4;Bt++)for(let se=0;se<4;se++)for(let me=4;me<17;me+=4)J.beginPath(),J.arc(se*32-Bt%2*16,442+Bt*22,me,a,c),J.stroke();J.textAlign="center",J.textBaseline="middle",J.font='bold 39px "Yu Mincho","MS Mincho","Songti SC",SimSun,serif',J.fillStyle=yt?"#263f54":"#fff3ce",J.scale(1,1.53),Array.from(et).forEach((Bt,se)=>J.fillText(Bt,32,137+(se-(et.length-1)*.5)*45)),J.restore();let Lt=l(...$).add(l(-3.6,1.02,11)),Ot=Lt.clone().add(l(.01,-lt,-.008));P([Lt,Lt.clone().lerp(Ot,.5),Ot.clone().addScaledVector(u,-.021)],.005,.004,4,2,.9);let V=d(mt,at*.205),St=Ot.clone().add(l(.044,-at,.013*o(U))),Y=nt.p.length/3,_t=(64*U+2)/512,Ut=(64*U+62)/512;nt.vertex(St.clone().addScaledVector(V,-.5),h(16774128),_t,0,.098),nt.vertex(St.clone().addScaledVector(V,.5),h(16774128),Ut,0,.098),nt.vertex(Ot.clone().addScaledVector(V,.5),h(16773357),Ut,1,0),nt.vertex(Ot.clone().addScaledVector(V,-.5),h(16773357),_t,1,0),nt.quad(Y,Y+1,Y+2,Y+3)}let st=new Ke({map:g(Et),vertexColors:!0,side:Ve});st.onBeforeCompile=U=>{S(U),U.fragmentShader=U.fragmentShader.replace("#include <map_fragment>",`
      vec2 paperUv=vMapUv;
      if(!gl_FrontFacing)paperUv.x=(floor(paperUv.x*8.)*2.+1.)*.125-paperUv.x;
      diffuseColor*=texture2D(map,paperUv);
    `)};function ft(U,et,dt,$=!0,lt=!0){let at=new we(U.geometry($),et);return at.name=dt,at.castShadow=lt,at.receiveShadow=$,s.add(at),at}ft(F,new dn({vertexColors:!0,map:_(),roughness:.88}),"桜の枝"),ft(E,new dn({vertexColors:!0,roughness:.85}),"花壇"),ft(nt,st,"短冊",!1,!1);let k=new Ke({vertexColors:!0,map:T,alphaTest:.335,side:Ve});k.onBeforeCompile=S,ft(b,k,"浜の花",!1,!1),ft(A,k,"桜花",!1);let Dt=[16766434,16773603,16760791,16765664,16753866,16772846],vt=new v;for(let U=0;U<360;U++){let et=l(n(-9.88,-1.74),1.029+n(0,.006),n(4,13.53)),dt=c*e(),$=n(.022,.067),lt=h(i(Dt));vt.card(et,d(dt,$),d(dt+a*.5,$),15,lt,lt,0,0)}ft(vt,k,"花筵",!1,!1);let H=new v;H.card(l(0,-.5,0),l(1,0,0),l(0,1,0),15,h(16777215),h(16777215));let Ft=378,Kt=163,Jt=Ft+Kt,w=new Ke({map:T,alphaTest:.37,side:Ve}),R=new Ki(H.geometry(!1),w,Jt);R.name="花吹雪",R.instanceMatrix.setUsage(_f),R.frustumCulled=!1;let K=new Le,Tt=[];for(let U=0;U<Jt;U++){let et=U>=Ft,dt=U<Ft*.65,$=h(i(Dt)).multiplyScalar(n(.98,1.36));R.setColorAt(U,$),Tt.push({start:e(),phase:c*e(),rate:n(.047,.115),x:et?n(-1.31,10):dt?n(-6.13,.34):n(-10.36,-5.66),z:et?n(2.35,19.7):dt?n(8.4,13.6):n(-25.9,10.83),y:n(5.57,7.92),dx:n(6.31,18),dz:n(-12.3,6.73),size:n(.035,.099)*(et?.83:1),curl:n(1.73,3.27)})}s.add(R);let bt=h(16777215),Rt=h(7499178);function ne(U,et=0){y.value=U,k.color.copy(bt).lerp(Rt,et),st.color.copy(k.color),w.color.copy(k.color);for(let dt=0;dt<Jt;dt++){let $=Tt[dt],lt=($.start+U*$.rate)%1,at=U*$.curl+$.phase;if(dt<Ft){let mt=$.x+$.dx*lt+.43*r(1.26*U+$.phase)+.28*o(at*.68),J=$.z+$.dz*lt+.54*r(at*.51)+.31*r(.63*U),yt=(1-lt)*$.y+.17*o(at)+.12*r(at*.81),Lt=Math.min(1,lt*18,(1-lt)*34);J<13.5&&J>-27&&mt<-1.56&&mt>-11&&(Lt*=oi.smoothstep(yt,1.02,1.44)),K.position.set(mt,yt,J),K.rotation.set(at*.75,$.phase+r(at)*1.36,at*.46),K.scale.setScalar($.size*Lt)}else{let mt=$.x+.29*r(at*.25),J=$.z+.28*o(at*.29),yt=.046+.014*r(mt*2.7+U*1.84)+.014*r(J*2.11+U*.92);K.position.set(mt,yt,J),K.rotation.set(-a*.5+.13*r(at),.097*o(at),$.phase+.33*o(.53*U)),K.scale.setScalar($.size)}K.updateMatrix(),R.setMatrixAt(dt,K.matrix)}R.instanceMatrix.needsUpdate=!0}return ne(0,0),{group:s,update:ne}}var Um="";var Pm="";var Dm="";var p3=`
uniform sampler2D clouds;
uniform float clockT, dusk, night, lowSun;
varying vec3 wRay;
float hash21(vec2 p){
  vec3 p3=fract(p.xyx*vec3(.1031,.1030,.0973));p3+=dot(p3,p3.yzx+33.33);
  return fract((p3.x+p3.y)*p3.z);
}
float stars(vec2 p){
  vec2 i=floor(p); float k=hash21(i); vec2 f=fract(p)-.5;
  float a=hash21(i+77.);
  return step(.949,k)*smoothstep(.10+.10*a,.0,length(f))*pow(a,2.)*(.68+.32*cos(clockT*1.8+k*677.));
}
void main(){
  vec3 d=normalize(wRay);
  float h=clamp(d.y,0.,1.);
  float phi=atan(d.x,-d.z);
  float hei=asin(h);
  vec3 sun=normalize(vec3(-.022,mix(.64,.143,lowSun)+.097*night,-1.));
  float nearSun=length(sun-d);
  float halo=exp(-2.8*nearSun);
  float azimuth=phi*.31830989+.692;
  float co=hei*1.515;
  vec2 uv=vec2(azimuth-.00034*clockT+.00091*sin(17.*co+clockT*.128),clamp(co,.002,.99));
  vec3 cl=texture2D(clouds,uv).rgb;
  float cir=texture2D(clouds,vec2(azimuth+.00095*clockT,fract(.13+.84*co))).b;
  float a=smoothstep(.06,.95,cl.g)*(1.-smoothstep(.83,.92,co));
  float lit=cl.r/max(.05,cl.g);
  float light=pow(clamp(lit,0.,1.),1.87);
  vec3 base=mix(vec3(.68,.925,1.06),vec3(.015,.413,.98),1.-exp(-11.4*h));
  base=mix(base,vec3(.009,.099,.60),1.-exp(-2.7*h));
  base=mix(base,vec3(.014,.065,.31),smoothstep(.5,1.,h));
  vec3 gold=mix(vec3(1.6,.689,.264),vec3(.52,.269,.444),smoothstep(0.,.29,h));
  gold=mix(gold,vec3(.026,.065,.27),smoothstep(.14,.71,h));
  vec3 midnight=mix(vec3(.102,.194,.406),vec3(.004,.012,.086),1.-exp(-9.*h));
  midnight=mix(midnight,vec3(.001,.003,.019),h);
  base=mix(mix(base,gold,dusk),midnight,night);
  vec3 tint=mix(mix(vec3(1.,.928,.75),vec3(1.,.394,.108),dusk),vec3(.34,.63,1.),night);
  base+=tint*halo*(.036+1.*dusk+.05*night);
  base+=tint*smoothstep(.38,.95,cir)*.13*smoothstep(.04,.21,h)*(1.-smoothstep(.75,1.,co));
  if(night>.01){
    vec2 st=d.xz/(h+1.)*340.;
    base+=night*vec3(.6,.79,1.5)*(stars(st)*2.2+stars(st*.58+.7)*2.8)*smoothstep(.025,.3,h);
  }
  vec3 shade=mix(mix(vec3(.18,.435,.872),vec3(.194,.103,.268),dusk),vec3(.016,.031,.111),night);
  vec3 high=mix(mix(vec3(1.176,1.224,1.28),vec3(1.55,.61,.282),dusk),vec3(.097,.185,.355),night);
  vec3 puff=mix(shade,high,light);
  puff+=tint*pow(max(0.,lit),4.)*halo*(.14+dusk);
  puff=mix(base,puff,.7+.30*smoothstep(.0,.23,h));
  vec3 c=mix(base,puff,a*smoothstep(-.023,.021,d.y));
  float disk=1.-smoothstep(.0235,.025,nearSun);
  float rayAngle=atan(d.y-sun.y,d.x-sun.x);
  float corona=exp(-10.6*nearSun);
  float rayStrength=.36+.18*cos(rayAngle*17.)+.063*cos(rayAngle*29.);
  c+=tint*corona*rayStrength*(.26+1.34*dusk+.41*night);
  c+=tint*(pow(max(0.,1.-nearSun),23.)*.84+pow(max(0.,1.-nearSun),103.)*.92)*(1.-a*.73);
  c=mix(c,mix(vec3(3.9,2.6,1.38),vec3(1.64,1.9,2.65),night),disk*(1.-a*.29));
  gl_FragColor=vec4(c,1.);
}`,m3=`
varying vec2 vUv;
uniform sampler2D beauty, reflected, depthMap, sea, rays;
uniform mat4 cam;
uniform vec3 origin;
uniform vec2 span,screen;
uniform float clockT, dusk, night, lowSun, trainZ, speed, nearP, farP;
float sq(float x){return x*x;}
float glitterCells(vec2 surface,float tt){
 vec2 cell=floor(surface);
 vec3 h=fract(cell.xyx*vec3(.1831,.1741,.1173));h+=dot(h,h.yzx+33.33);
 vec3 rnd=fract((h.xxy+h.yzz)*h.zyx);
 float age=max(0.,sin(tt*(1.98+rnd.x*1.99)+rnd.z*62.83));
 vec2 f=(fract(surface)-.5-(rnd.xy-.5)*.63)*vec2(1.,.41);
 float rad=.052*age;
 float a=max(.0,rad-length(f));
 float rays=max(.0,rad-abs(f.x*f.y)*112.-dot(f,f)*3.2);
 return (a+rays*.35)*age*age*60.*step(.77,rnd.z);
}
float depthAt(vec2 uv){
 float z=texture2D(depthMap,uv).r;
 return nearP*farP/(farP-z*(farP-nearP));
}
vec3 ray(vec2 uv){return mat3(cam)*vec3((2.*uv-1.)*span,-1.);}
vec3 field(vec2 p){
 float t=clockT;
 vec3 a=texture2D(sea,p*.061+vec2(.009,.016)*t).xyz;
 vec3 b=texture2D(sea,mat2(.8,.6,-.6,.8)*p*.122-vec2(.022,.01)*t).xyz;
 vec3 c=texture2D(sea,p*.271+vec2(-.017,.035)*t).xyz;
 vec3 d=texture2D(sea,p*.61-vec2(.031,.051)*t).xyz;
 return a+.63*b+.37*c+.23*d-1.115;
}
void main(){
 vec2 uv=vUv;
 vec3 obj=texture2D(beauty,uv).rgb;
 vec3 dir=ray(uv);
 float z=depthAt(uv);
 vec3 hit=origin+z*dir;
 vec3 norm=normalize(cross(dFdx(hit),dFdy(hit)));
 if(hit.y>.08&&z<49.){
  vec2 offset=vec2(.64,.76);
  float ao=0.;
  for(int i=1;i<=14;i++){
    offset=mat2(-.7374,.6755,-.6755,-.7374)*offset;
    float f=float(i)/14.;
    vec2 nearUV=uv+offset*min(.157/(span*z),vec2(.057))*(f*f+.082);
    vec3 rel=origin+depthAt(nearUV)*ray(nearUV)-hit;
    float l=length(rel);
    ao+=max(0.,dot(norm,rel)-.006)/(l+.006)*(1.-smoothstep(.03,.65,l));
  }
  obj*=1.-min(.52,ao*.139)*(1.-smoothstep(22.,49.,z));
 }
 if(z>.995*farP)hit.y=-300.;
 if(dir.y>=-.0001||hit.y>.085){gl_FragColor=vec4(obj,1.);return;}
 float t=clockT;
 float s=origin.y/-dir.y;
 vec3 p=origin+dir*s;
 vec2 xz=p.xz;
 vec3 w=field(xz);
 float swell=sin(xz.x*.96+xz.y*1.8+t*1.24)*.014+sin(xz.x*2.4-xz.y*.7+t*1.6)*.011;
 float lift=(swell+w.z*.087)*clamp(s*.15,.3,1.);
 float wet=smoothstep(-.017,.006,lift-hit.y);
 if(wet<=.001){gl_FragColor=vec4(obj,1.);return;}
 vec3 rd=normalize(dir);
 float dist=length(p-origin);
 float coast=exp(-.016*dist);
 float x=abs(p.x);
 float off=trainZ-p.z;
 float wake=exp(-sq((x-1.22-.096*max(off,0.))/(.25+.051*max(off,0.))))*smoothstep(-1.,2.,off)*(1.-smoothstep(23.,48.,off));
 float drive=clamp(speed*.15,0.,1.);
 float wavefront=sin(14.*x-1.4*off-t*3.+5.*w.z);
 vec2 n=w.xy*(.20+drive*wake*.36)+vec2(.009,.016)*cos(xz.x*.96+xz.y*1.8+t*1.24);
 n.x+=.115*wavefront*wake*drive*sign(p.x);
 vec3 N=normalize(vec3(-n.x,1.,-n.y));
 float ndv=clamp(dot(N,-rd),0.,1.);
 float fres=.075+.84*pow(1.-ndv,3.9);
 float rail=(1.-smoothstep(1.4,2.3,abs(hit.x)))*(1.-smoothstep(13.,32.,dist));
 float slant=clamp(-hit.y*4.,0.,1.)*(.78-.65*rail);
 vec2 jitter=n*vec2(.63,1.)*clamp(.84/s,.036,.26)*slant;
 vec2 trans=clamp(uv+jitter,0.,1.);
 float zRef=depthAt(trans);
 vec3 q=origin+ray(trans)*zRef;
 if(q.y>lift-.012){trans=uv;q=hit;zRef=z;}
 vec3 floorColor=texture2D(beauty,trans).rgb;
 float thickness=max(.0,zRef-s);
 vec2 bed=q.xz+vec2(.49,.23)*q.y;
 vec2 warp=texture2D(sea,bed*.088+t*.007).rg-.5;
 float c1=texture2D(rays,.083*bed+warp*.024+vec2(.017,-.011)*t).r;
 float c2=texture2D(rays,.122*bed-warp*.037+vec2(-.014,-.007)*t).r;
 float caustic=min(1.5,c1+c2*.56)*smoothstep(.02,.48,thickness)*(1.-.56*rail);
 float height=texture2D(sea,xz*.024+vec2(t*.004,0.)).b;
 float shoal=clamp(exp(-.046*max(0.,dist-9.))+.29*(height-.5),0.,1.);
 vec3 teal=mix(vec3(.003,.171,.51),vec3(.012,.57,.627),shoal);
 teal=mix(teal,vec3(.063,.254,.359)+vec3(.024,.12,.086)*shoal,dusk);
 teal=mix(teal,vec3(.003,.049,.109)+vec3(.002,.067,.09)*shoal,night);
 float shadow=(1.-smoothstep(1.4,2.3,x))*smoothstep(-2.,.45,off)*(1.-smoothstep(26.,28.,off));
 shadow=max(shadow,(1.-smoothstep(-1.7,-1.25,p.x))*smoothstep(-28.,-26.,p.z)*(1.-smoothstep(13.,14.,p.z))*smoothstep(-13.,-11.,p.x));
 teal*=1.-.57*shadow;
 vec3 attenuation=exp(-vec3(.57,.205,.236)*thickness-vec3(.052,.024,.026)*dist);
 attenuation=mix(attenuation,pow(attenuation,vec3(.64)),rail);
 vec3 refr=floorColor*vec3(.43,.92,1.09)*(1.+caustic*1.72);
 refr+=caustic*vec3(.16,.36,.346)*(1.-.93*night)*(1.-shadow);
 refr=mix(teal,refr,attenuation*(1.-smoothstep(27.,59.,dist)));
 // Keep individual shallow rails legible at grazing angles
 vec2 reflUV=clamp(vec2(uv.x,1.-uv.y)+vec2(n.x*.159,-n.y*.32)*(.44+.56*coast),.002,.998);
 vec3 refl=texture2D(reflected,reflUV).rgb;
 float foamLight=clamp(w.z*1.5+height*.44,0.,1.);
 fres*=(.88-.63*smoothstep(30.,110.,dist))*(1.-.56*rail);
 vec3 water=mix(refr,refl*vec3(.84,.976,1.),fres);
 vec3 specDir=normalize(vec3(-.022,.324-.15*lowSun,-1.));
 float glint=max(dot(reflect(rd,N),specDir),0.);
 float scatter=smoothstep(.38,.67,w.z+.25*abs(w.y));
 float glitter=pow(glint,483.)*.91+pow(glint,1790.)*8.;
 glitter+=smoothstep(.39,.665,abs(w.y)*.84+abs(w.x)*.46+w.z*.37)*.81;
 glitter+=scatter*.32;
 if(dist<38.){
  glitter+=glitterCells(xz*vec2(.82,.74),t)*smoothstep(.0,.056,-rd.y)*(1.-smoothstep(15.,38.,dist));
 }
 vec3 shine=mix(mix(vec3(1.29,1.18,.91),vec3(1.6,.46,.16),dusk),vec3(.22,.54,1.),night);
 water+=shine*(glitter+.14*pow(glint,23.))*(1.-shadow)*(.86-.6*night)*(1.-.68*rail);
 vec2 lamp=vec2(x-.86,off+.72);
 float beam=exp(-abs(lamp.x+n.x*2.)*4.1-abs(lamp.y)*1.53)*(1.+w.z);
 water+=vec3(.83,.37,.053)*beam*(.033+.44*night+.16*dusk);
 // Narrow foam lines where the sea intersects masonry and reefs
 float edge=length(max(abs(xz-vec2(-6.28,-6.75))-vec2(4.72,20.25),vec2(0.)));
 float islandEdge=length((xz-vec2(11.,-61.))*vec2(.8,1.));
 edge=min(edge,abs(islandEdge-5.7+height*.98));
 float foam=(1.-smoothstep(.0,.325+.21*w.z,edge))*smoothstep(.0,.38,foamLight);
 foam+=wake*drive*smoothstep(.04,.43,foamLight+.15*wavefront);
 foam+=.5*smoothstep(.51,.8,w.z)*coast;
 water=mix(water,vec3(1.03,1.18,1.15)*(.93-.38*dusk-.74*night),clamp(foam,0.,.91));
 vec3 haze=mix(mix(vec3(.325,.708,.96),vec3(.986,.427,.333),dusk),vec3(.056,.121,.264),night);
 water=mix(water,haze,smoothstep(82.,386.,dist)*.96);
 gl_FragColor=vec4(mix(obj,water,wet),1.);
}`,g3=`
varying vec2 vUv;
uniform sampler2D beauty, bloom;
uniform float dusk,night;
vec3 curve(vec3 x){
 vec3 d=max(x-.655,0.);
 return clamp(x-d+d/(1.+d*2.95),0.,1.);
}
void main(){
 vec3 c=texture2D(beauty,vUv).rgb;
 vec3 halo=texture2D(bloom,vUv).rgb;
 c+=halo*(.18+.32*night+.098*dusk);
 c=max(c,vec3(0.));
 c=pow(c,vec3(1.085,1.048,1.018))*1.063;
 c=curve(c);
 c=mix(c,c*vec3(1.028,.997,.979)+vec3(.002,.003,.008),.84);
 c=mix(c,vec3(.012,.036,.074),.081*(1.-smoothstep(.01,.24,c.g))*(1.-.65*night));
 c*=1.025-.174*dot(vUv-.5,vUv-.5);
 gl_FragColor=vec4(c,1.);
 #include <colorspace_fragment>
 gl_FragColor.rgb+=.0039*(fract(52.982*fract(dot(gl_FragCoord.xy,vec2(.06711056,.00583715))))-.5);
}`,x3="varying vec2 vUv;void main(){vUv=uv;gl_Position=vec4(position.xy,0.,1.);}";function pickTargetType(s){let cap=s&&s.capabilities,ext=s&&s.extensions,isWebGL2=!!(cap&&cap.isWebGL2),has=function(n){return !!(ext&&typeof ext.has==="function"&&ext.has(n))},colorBuffer=has("EXT_color_buffer_float")||has("EXT_color_buffer_half_float"),linearFilter=isWebGL2||has("OES_texture_half_float_linear");return colorBuffer&&linearFilter?es:Hn}async function Bm(s,t,e,texP){let[i,r,o]=texP?await texP:await Promise.all([Um,Pm,Dm].map(async At=>{let n=new Qo,Ht=await n.loadAsync(At);return Ht.wrapS=Ht.wrapT=ni,Ht})),a=At=>({value:At}),c=pickTargetType(s),l=(At=!1)=>new wn(1,1,{type:c,depthBuffer:At}),h=l(!0),u=l(!0),f=l(),d=l(),m=l();h.depthTexture=new Ls(1,1,ii),h.samples=4;let x={clockT:a(0),dusk:a(0),night:a(0),lowSun:a(0)},g=new we(new pi(800,48,24),new an({side:cn,depthWrite:!1,depthTest:!1,uniforms:{...x,clouds:a(i)},vertexShader:"varying vec3 wRay;void main(){wRay=position;vec4 p=projectionMatrix*vec4(mat3(viewMatrix)*position,1.);gl_Position=p.xyww;}",fragmentShader:p3}));g.frustumCulled=!1,g.renderOrder=-9999,t.add(g);function p(At,Ht){let ct=new we(new un(2,2),new an({uniforms:At,vertexShader:x3,fragmentShader:Ht,depthTest:!1,depthWrite:!1}));return ct.frustumCulled=!1,ct}let _={...x,beauty:a(h.texture),reflected:a(u.texture),depthMap:a(h.depthTexture),sea:a(r),rays:a(o),origin:a(e.position),cam:a(e.matrixWorld),nearP:a(e.near),farP:a(e.far),span:a(new wt),screen:a(new wt),trainZ:a(0),speed:a(0)},T=p(_,m3),v=(At,Ht,ct=!1)=>p({image:a(At),px:a(Ht)},`
 varying vec2 vUv;
 uniform sampler2D image;
 uniform vec2 px;
 void main(){
   vec3 col=vec3(0.);float sum=0.;
   for(int i=-6;i<=6;i++){
    float s=float(i);float w=exp(-s*s*.061);
    vec3 c=texture2D(image,vUv+px*s).rgb;
    ${ct?"c=clamp(c-.86,0.,3.);":""}
    col+=c*w;sum+=w;
   }
   gl_FragColor=vec4(col/sum,1.);
 }`),F=new wt,E=new wt,b=v(f.texture,F,!0),A=v(d.texture,E),j=p({...x,beauty:a(f.texture),bloom:a(m.texture)},g3),B=e.clone(),ot=new z,It=new Ln,rt=new Ee,Pt=new Ee;function xt(){B.position.copy(e.position),B.position.y*=-1,e.getWorldDirection(ot).add(e.position),ot.y*=-1,B.lookAt(ot),B.updateMatrixWorld(),B.projectionMatrix.copy(e.projectionMatrix),It.normal.set(0,1,0),It.constant=.025,It.applyMatrix4(B.matrixWorldInverse),rt.set(It.normal.x,It.normal.y,It.normal.z,It.constant);let At=B.projectionMatrix.elements;Pt.set(Math.sign(rt.x)/At[0],Math.sign(rt.y)/At[5],-1,(1+At[10])/At[14]),rt.multiplyScalar(2/rt.dot(Pt)),At[2]=rt.x,At[6]=rt.y,At[10]=rt.z+1,At[14]=rt.w,s.shadowMap.autoUpdate=!1,s.setRenderTarget(u),s.render(t,B),s.shadowMap.autoUpdate=!0}function Wt(At,Ht){s.setRenderTarget(Ht),s.render(At,e)}return{resize(At,Ht,ct){h.samples=ct?4:0,h.setSize(At,Ht),f.setSize(At,Ht),u.setSize(Math.ceil(At*.54),Math.ceil(Ht*.54));let Mt=Math.max(1,Math.ceil(At/5)),kt=Math.max(1,Math.ceil(Ht/5));F.set(1/Mt,0),E.set(0,1/kt),d.setSize(Mt,kt),m.setSize(Mt,kt),_.screen.value.set(At,Ht)},render(At,Ht,ct,Mt,kt){x.clockT.value=At,x.dusk.value=Ht,x.night.value=ct,x.lowSun.value=Ht+ct,_.speed.value=kt,_.trainZ.value=Mt,_.span.value.set(1/e.projectionMatrix.elements[0],1/e.projectionMatrix.elements[5]),Wt(t,h),xt(),Wt(T,f),Wt(b,d),Wt(A,m),Wt(j,null)}}}var He=s=>document.getElementById(s),ca=He("world"),Vm=(...s)=>new z(...s),jn=s=>new Xt(s),Lf=oi.lerp,Pi=(s,t=0,e=1)=>Math.min(e,Math.max(t,s)),Zr=s=>(s=Pi(s),s*s*(3-2*s)),qm;var _3=()=>new Promise(s=>requestAnimationFrame(s));function y3(s){let t=new Float32Array(2700),e=new de,n=new Nr(e,new an({transparent:!0,depthWrite:!1,uniforms:{intensity:{value:1}},vertexShader:`uniform float intensity;varying float a;
  void main(){vec4 p=modelViewMatrix*vec4(position,1.);gl_Position=projectionMatrix*p;gl_PointSize=clamp(30./-p.z,1.,10.);a=intensity;}`,fragmentShader:"varying float a;void main(){float d=length(gl_PointCoord-.5);gl_FragColor=vec4(.86,1.28,1.32,a*(1.-smoothstep(.12,.49,d)));}"}));e.setAttribute("position",new ze(t,3)),n.frustumCulled=!1,s.add(n);let i=[1.59,3.21,9.73,11.35,14.49,16.11,22.63,24.25];return(r,o,a,c)=>{if(n.visible=a>.07,!n.visible)return;let l=Pi(a*.14);n.material.uniforms.intensity.value=l*(.93-.58*c);for(let h=0;h<900;h++){let u=(r*2.1+h*.618)%1,f=h&8?1:-1;t[h*3]=f*(.8+(.84+.51*Math.sin(h*37.9))*u*l),t[h*3+1]=.02+u*(1-u)*l*(1.42+.63*Math.cos(h*67.99)),t[h*3+2]=o-i[h%8]-a*u*.41+.21*Math.sin(h*73.9)}e.attributes.position.needsUpdate=!0}}
/* ═══════════════════════════════════════════════════════════════════
   场景装配（ocean-terminus 原班人马，只换了天气与导演）
   ═══════════════════════════════════════════════════════════════════ */

  var CANVAS = document.createElement('canvas');
  CANVAS.style.cssText = CANVAS_CSS;

  var RENDERER = new ko({ canvas: CANVAS, powerPreference: 'high-performance', alpha: false, antialias: false });
  RENDERER.shadowMap.enabled = true;
  RENDERER.shadowMap.type = Fl;
  RENDERER.info.autoReset = false;

  var WORLD = new Ir();
  var CAM = new Ye(46, 1, 0.09, 680);
  WORLD.fog = new Ar(12051455, 0.0056);

  /* 晴昼 / 星夜两套光。原作还有一档暮色，这幕只用得上两端：
     亮色主题=晴昼，暗色主题=星夜（站台暖灯与车灯点亮）。 */
  var HEMI = new Ur(14938879, 11061738, 1.56);
  var SUN = new Dr(16773068, 3.17);
  SUN.position.set(29, 35, 16);
  SUN.target.position.set(-1, 0, -4);
  SUN.castShadow = true;
  SUN.shadow.mapSize.set(2048, 2048);
  Object.assign(SUN.shadow.camera, { left: -25, right: 25, bottom: -21, top: 21, near: 0.5, far: 96 });
  SUN.shadow.camera.updateProjectionMatrix();
  SUN.shadow.bias = -23e-5;
  SUN.shadow.normalBias = 0.023;
  WORLD.add(SUN, SUN.target, HEMI);

  var LAMPS = [[-2.74, 3.53, 4.38], [-3.25, 3.06, -4.3], [-2.38, 3.57, 9.83]].map(function (p, i) {
    var l = new Pr(i === 2 ? 16751720 : 16759653, 0, i === 1 ? 8.5 : 5.7, 1.72);
    l.position.set(p[0], p[1], p[2]);
    WORLD.add(l);
    return l;
  });

  /* [日光色, 半球天色, 半球地色, 雾色, 日光强度, 半球强度] */
  var PAL_DAY = [new Xt(16772561), new Xt(14085887), new Xt(10205154), new Xt(10082300), 3.17, 1.56];
  var PAL_NIGHT = [new Xt(12442879), new Xt(7056127), new Xt(5864371), new Xt(4217737), 0.46, 0.755];

  var TRAIN = zm();
  var STATION = Fm();
  var SAKURA = km();
  WORLD.add(TRAIN.group, STATION.group, SAKURA.group);

  var ISLANDS = Om(WORLD);
  var SPRAY = y3(WORLD);

  /* 站牌世界坐标：末段定格镜头对准前排 z=8.069 站牌中心。
     anchorMat 合并了 3 处站牌（局部 z=8.069 / -13.54 / -23.114），必须先按局部顶点 z>0
     筛出前排站牌，再经 matrixWorld 变换求世界包围盒中心；无命中时退回前排站牌实测坐标。 */
  var ANCHOR = anchorOf(STATION.group, STATION.anchorMat) || { x: -3.071, y: 2.612, z: 8.069 };

  var COMPOSER = null, READY = 0, LASTW = 0, LASTH = 0;

  function anchorOf(root, mat) {
    if (!root || !mat) return null;
    root.updateMatrixWorld(true);
    var minX = Infinity, minY = Infinity, minZ = Infinity;
    var maxX = -Infinity, maxY = -Infinity, maxZ = -Infinity;
    var v = new z(), n = 0;
    root.traverse(function (o) {
      if (!o.isMesh || o.material !== mat || !o.geometry) return;
      var pos = o.geometry.attributes && o.geometry.attributes.position;
      if (!pos) return;
      for (var i = 0; i < pos.count; i++) {
        if (pos.getZ(i) <= 0) continue;
        v.fromBufferAttribute(pos, i).applyMatrix4(o.matrixWorld);
        if (v.x < minX) minX = v.x;
        if (v.y < minY) minY = v.y;
        if (v.z < minZ) minZ = v.z;
        if (v.x > maxX) maxX = v.x;
        if (v.y > maxY) maxY = v.y;
        if (v.z > maxZ) maxZ = v.z;
        n++;
      }
    });
    if (!n) return null;
    return { x: (minX + maxX) * 0.5, y: (minY + maxY) * 0.5, z: (minZ + maxZ) * 0.5 };
  }

  function applyPalette(night) {
    var P = night ? PAL_NIGHT : PAL_DAY;
    SUN.color.copy(P[0]);
    HEMI.color.copy(P[1]);
    HEMI.groundColor.copy(P[2]);
    WORLD.fog.color.copy(P[3]);
    SUN.intensity = P[4];
    HEMI.intensity = P[5];
    for (var i = 0; i < LAMPS.length; i++) {
      LAMPS[i].intensity = (i === 2 ? 2.56 : 4.98) * night;
    }
  }

  function resizeTo(el) {
    var w = (el && el.clientWidth) || window.innerWidth || 1;
    var h = (el && el.clientHeight) || window.innerHeight || 1;
    var dpr = Math.min(2, window.devicePixelRatio || 1);
    /* 像素预算：这幕要开反射、泛光与 2048 阴影，按 3.456M 像素封顶，
       高分屏上不牺牲观感、低端机上不至于掉到个位数帧。 */
    var k = Math.min(dpr, Math.sqrt(3456000 / Math.max(1, w * h)));
    if (!isFinite(k) || k < 1) k = 1;
    var W = Math.max(1, Math.round(w * k));
    var H = Math.max(1, Math.round(h * k));
    RENDERER.setPixelRatio(1);
    RENDERER.setSize(W, H, false);
    CAM.aspect = w / Math.max(1, h);
    CAM.updateProjectionMatrix();
    LASTW = W;
    LASTH = H;
    if (COMPOSER) COMPOSER.resize(W, H, W * H <= 2100000);
  }

  /* 机位关键帧：全程保持恒定平视高度 CAM_Y（约 2.05m），彻底消除高落低跌落。
     前两段（u < 0.74）沿恒定高度平跟列车减速进站，到 u=0.74 严格刹停在 kStop；
     末段（u >= 0.74）机位零位移，仅平滑转动视线从车头过渡到真实站牌中心 ANCHOR，
     在 u≈0.78..0.87 稳态停留展示站点名，再于 0.87..1.0 淡出。 */
  var CAM_Y = 2.05;
  var CAM_K0 = [7.0, CAM_Y, -6.0];
  var CAM_K1 = [6.4, CAM_Y, -2.0];
  var CAM_STOP = [ANCHOR.x + 6.5, CAM_Y, ANCHOR.z + 7.5];

  function camAt(u, trainZ) {
    var a, b, p, out;
    if (u < 0.44) {
      a = CAM_K0; b = CAM_K1; p = softer(u / 0.44);
    } else if (u < 0.74) {
      a = CAM_K1; b = CAM_STOP; p = softer((u - 0.44) / 0.30);
    } else {
      a = CAM_STOP; b = CAM_STOP; p = 1;
    }
    out = [lerp(a[0], b[0], p), lerp(a[1], b[1], p), lerp(a[2], b[2], p)];
    /* 视线：前两段咬着车头前方（远处留 3 个单位，近处收到 1.2），
       末段机位锁定 kStop，仅平滑转动视线对准真实站牌中心 ANCHOR。 */
    var ahead = lerp(3.0, 1.2, softer((u - 0.44) / 0.30));
    var follow = [0.2, 1.95, trainZ + ahead];
    var settle = [ANCHOR.x, ANCHOR.y, ANCHOR.z];
    var m = softer((u - 0.74) / 0.04);
    out[3] = lerp(follow[0], settle[0], m);
    out[4] = lerp(follow[1], settle[1], m);
    out[5] = lerp(follow[2], settle[2], m);
    out[6] = 46 - 2 * softer(u);
    return out;
  }

  function apiRender(u, dt) {
    if (!READY) return;
    RENDERER.info.reset();
    var night = NIGHT;
    var st = trainAt(u);
    var K = night;

    TRAIN.group.position.z = st.z;
    TRAIN.update(CLOCK, st.doors, st.z, K);
    STATION.update(CLOCK, K);
    SAKURA.update(CLOCK, K);
    ISLANDS(CLOCK, K);
    SPRAY(CLOCK, st.z, st.speed, night);

    var c = camAt(u, st.z);
    CAM.position.set(c[0], c[1], c[2]);
    CAM.lookAt(c[3], c[4], c[5]);
    if (CAM.fov !== c[6]) {
      CAM.fov = c[6];
      CAM.updateProjectionMatrix();
    }
    COMPOSER.render(CLOCK, 0, night, st.z, st.speed);
  }

  var API = {
    canvas: CANVAS,
    lost: 0,
    setName: function (name, domain) {
      __SN = name || '';
      __SD = domain || '';
      __repaint();
      TRAIN.group.name = __SN;
      STATION.group.name = __SN;
    },
    setNight: function (n) {
      NIGHT = n ? 1 : 0;
      applyPalette(NIGHT);
    },
    resizeTo: resizeTo,
    resize: resizeTo,
    release: function () {
      if (COMPOSER && typeof COMPOSER.resize === 'function') {
        try { COMPOSER.resize(1, 1, false); } catch (e) {}
      }
    },
    render: apiRender
  };

  CANVAS.addEventListener('webglcontextlost', function (ev) {
    ev.preventDefault();
    API.lost = 1;
    if (RAF) { try { cancelAnimationFrame(RAF); } catch (e) {} RAF = 0; }
    if (RUNNING && !DONE) finish();
  }, false);

  window.addEventListener('resize', function () {
    if (!RUNNING) return;
    resizeTo(STAGE);
  }, false);

  applyPalette(NIGHT);
  resizeTo(STAGE);

  return Bm(RENDERER, WORLD, CAM, TEX_P).then(function (composer) {
    COMPOSER = composer;
    COMPOSER.resize(LASTW, LASTH, LASTW * LASTH <= 2100000);
    READY = 1;
    return new Promise(function (resolve) {
      var warm = function () {
        try {
          if (typeof RENDERER.compile === 'function') RENDERER.compile(WORLD, CAM);
          apiRender(0, 0);
        } catch (e) {}
        resolve(API);
      };
      if (typeof requestAnimationFrame === 'function') requestAnimationFrame(warm);
      else setTimeout(warm, 0);
    });
  });
}

})();

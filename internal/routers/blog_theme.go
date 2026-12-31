package routers

// Blog theme: the design language of the native share page, re-expressed as plain CSS.
//
// The share page ships Tailwind + shadcn/ui compiled into a JavaScript bundle, which is not
// something a server-rendered page can reuse. So the tokens were extracted from
// `theme-switcher-*.css` and translated by hand: same warm-grey palette, same translucent
// borders, same double-layer shadows, same 1.75 line-height and typographic rhythm.
//
// 博客主题：把原生分享页的设计语言用纯 CSS 重新表达。
//
// 分享页的 Tailwind + shadcn/ui 是编译进 JS 包里的，服务端渲染页面无法直接复用。
// 因此这里的令牌是从 `theme-switcher-*.css` 中提取后手工翻译过来的：同一套暖灰配色、
// 同样的半透明边框、同样的双层阴影、同样的 1.75 行高与排版节奏。

const blogCSS = `
/* ── 自定义字体：与分享页同源 ──────────────────────────────────────
   分享页通过 /static/fonts/local.css 加载 CustomFont，博客页直接引用同一份文件，
   两边字形完全一致。

   这份文件是**子集**：原字库 10.2 MB / 46786 字形，含完整中文字库；现在只保留
   博客实际会用到的那批字——全部笔记正文（含未发布笔记，明天发布也不缺字）、
   模板里的界面文字、ASCII 与常用标点，共 3850 个码位，压到 945 KB。
   原字库能覆盖的 3809 个字一个没少；其余 41 个是 emoji、数学字母与私用区/零宽
   字符，原字库本来就没有，浏览器会按字体栈回退。

   2026-11-09 按最新语料重新子集：新增 107 个用字（剞劂卿懑拙汪笺篆绚羁譬…），
   文件从 949268 B 增至 968216 B。新增字后再改这里的 ?v=，读者才会取新文件。

   实测动机：读者第一次访问要下 10 MB 字库，期间 font-display:swap 显示的是
   回退字体，观感就是「字体坏了 + 加载慢」。换域名后浏览器缓存归零，这个问题
   才暴露出来。

   ?v= 是内容指纹。同一个 URL 换了字节而浏览器按 30 天缓存旧文件，读者会一直
   用旧字库；改 URL 是最省事且不会失效的破缓存办法。
   font-display:swap 让文字先用回退字体渲染，字体到达后替换，避免首屏空白。 */
@font-face{
  font-family:"CustomFont";
  src:url("/static/fonts/font.woff2?v=9a69d88c89") format("woff2");
  font-weight:normal;font-style:normal;font-display:swap;
}
:root{
  --font-sans:"CustomFont","PingFang SC","Hiragino Sans GB","Microsoft YaHei","Noto Sans CJK SC",-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,"Helvetica Neue",Arial,sans-serif;
  --background:#fff;
  --foreground:#34322d;
  --card:#fff;
  --muted:#f3f3f3;
  --muted-foreground:#858481;
  --border:#0000001f;
  --primary:#34322d;
  --primary-foreground:#fff;
  --accent:#f3f3f3;
  --radius:.5rem;
  --shadow-sm:0 1px 3px 0px #0000001a,0 1px 2px -1px #0000001a;
  --shadow-md:0 1px 3px 0px #0000001a,0 2px 4px -1px #0000001a;
  --sidebar:#fbfbfb;
  --c1:#34322d;--c2:#5c5a56;--c3:#858481;--c4:#adacaa;--c5:#d6d5d4;
  --dot:#d1d1d1;
  /* The tile behind the brand mark. Deliberately identical in both themes: the artwork is black
     line on transparency, so it needs a light field to be legible, and the owner wants the figure
     to read the same day and night. See .brand-mark img for the full reasoning. */
  --mark-tile:#e7e6e2;
  /* Knowledge-graph accent. The reference component uses a single solid green for the
     focused node; kept as its own token so it can be tuned without touching the
     warm-grey palette. */
  --graph-accent:#4b7a43;
  /* 栏目色板：全站唯一一份。
     六个顶层栏目各一种色，其余一种中性色。图谱页、错题本、栏目药丸都读这里 ——
     同一个栏目在站点各处必须是同一种颜色，否则读者得记住两套图例。

     这三个值组（浅色 / 显式深色 / 跟随系统）与下面的 --background 等令牌同轨，
     顺序也一致：:root 是浅色，html.dark 与 html.light 把选择钉死，
     @media 里的 html:not(.light) 负责「读者从没点过主题键」的绝大多数人。
     只写 html.dark 的组件级覆盖对那批读者永远不生效，这是本文件最容易复发的 bug。 */
  --gsec-0:#5f8f8b;--gsec-1:#6f9b5e;--gsec-2:#b07a4e;
  --gsec-3:#5c7ba0;--gsec-4:#8f6b8e;--gsec-5:#b8913c;--gsec-other:#9a9a9a;
}
/* Manual theme override.
   The system state adds neither class — the media query below decides. Dark and light pin the
   variables so the reader's choice beats the OS, which is the whole point of the control: a
   reader whose machine is in dark mode but who wants a light page must be able to say so.

   手动主题覆盖。
   跟随系统时两个类都不加——由下面的媒体查询决定。暗色与亮色把变量钉死，
   使读者的选择压过操作系统，而这正是那个控件的意义：机器在暗色模式、但想读亮色页面的人，
   必须能表达这件事。 */
html.dark{
  /* color-scheme tells the browser to draw its own furniture dark: the scrollbar, the caret, the
     date picker, a focused select. Without it a dark page keeps a light scrollbar, which on this
     design is a bright bar down the right edge of a night-coloured page.
     移到 html.dark 而不是写在 body 上：滚动条属于视口，读的是根元素的 color-scheme。
     The form controls inside the question panel and the friends form are the same renderer
     controls, so they follow this too — checked in §8.12. */
  color-scheme:dark;
  --background:#1a1a1a;--foreground:#ededed;--card:#222220;
  --muted:#2a2a28;--muted-foreground:#a1a1a1;--border:#ffffff1f;
  --primary:#ededed;--primary-foreground:#1a1a1a;--accent:#2a2a28;
  --sidebar:#1e1e1c;--dot:#333;
  --graph-accent:#7aa870;
  /* 连线的静止色。浅色是 #c2c2c2（冷灰，在近白底上刚好可见）；夜间必须换成低亮度深灰：
     #c2c2c2 在 #1a1a1a 上是一张刺眼的白色网格，读者的眼睛会先看到线而不是节点。
     #3a3a3a 与 --border 同一档亮度：结构还在，但不抢戏。
     这一行曾经不存在——三条暗色轨道都没有 --graph-edge，于是脚本解析到的一直是浅色值，
     页面变暗后连线仍停在 rgb(194,194,194)。暗色令牌缺失不会报错，只会让图在夜里发光。 */
  --graph-edge:#3a3a3a;
  /* 栏目色板，夜间同色相提亮：深墨底上必须彼此可分，这一条比「好看」重要。 */
  --gsec-0:#7fb3ae;--gsec-1:#8fbd7e;--gsec-2:#d09a6e;
  --gsec-3:#7c9bc0;--gsec-4:#b08bae;--gsec-5:#d8b15c;--gsec-other:#8c8c8c;
  --shadow-sm:0 1px 3px 0px #0000004d,0 1px 2px -1px #0000004d;
  --shadow-md:0 1px 3px 0px #0000004d,0 2px 4px -1px #0000004d;
}
html.light{
  /* The explicit light class needs the declaration too: a reader whose system is dark chooses
     light mode, and without this the scrollbar would stay dark on a light page.
     显式的亮色类也要这一行：系统是暗色、读者手动选了亮色的情况下，不写它滚动条会留在暗色。 */
  color-scheme:light;
  --background:#fff;--foreground:#34322d;--card:#fff;
  --muted:#f3f3f3;--muted-foreground:#858481;--border:#0000001f;
  --primary:#34322d;--primary-foreground:#fff;--accent:#f3f3f3;
  --sidebar:#fbfbfb;--dot:#d1d1d1;
  --graph-accent:#4b7a43;
  /* 显式亮色也要写连线色：系统是暗色、读者手动选了亮色时，不写这一行会拿到暗色的 #3a3a3a，
     于是白底上画出一张几乎看不见的图。三轨一致指的是这一行，不只是暗色那一行。 */
  --graph-edge:#c2c2c2;
  /* 显式亮色也要写：系统是暗色、读者手动选了亮色时，不写这一组会拿到暗色值。 */
  --gsec-0:#5f8f8b;--gsec-1:#6f9b5e;--gsec-2:#b07a4e;
  --gsec-3:#5c7ba0;--gsec-4:#8f6b8e;--gsec-5:#b8913c;--gsec-other:#9a9a9a;
}
@media (prefers-color-scheme:dark){
  html:not(.light){
    --background:#1a1a1a;--foreground:#ededed;--card:#222220;
    --muted:#2a2a28;--muted-foreground:#a1a1a1;--border:#ffffff1f;
    --primary:#ededed;--primary-foreground:#1a1a1a;--accent:#2a2a28;
    --sidebar:#1e1e1c;--dot:#333;
    /* Knowledge-graph accent, lifted for contrast against #1a1a1a: the reference
       component's #4b7a43 is too dark to read on a dark background. */
    --graph-accent:#7aa870;
    /* 跟随系统的暗色：绝大多数读者从不点主题键，根元素上没有任何类，只走这一条轨道。
       连线色也在这里写一次——只写 html.dark 的话，这批读者的图会停在浅色的 #c2c2c2 上。 */
    --graph-edge:#3a3a3a;
    --gsec-0:#7fb3ae;--gsec-1:#8fbd7e;--gsec-2:#d09a6e;
    --gsec-3:#7c9bc0;--gsec-4:#b08bae;--gsec-5:#d8b15c;--gsec-other:#8c8c8c;
    --shadow-sm:0 1px 3px 0px #0000004d,0 1px 2px -1px #0000004d;
    --shadow-md:0 1px 3px 0px #0000004d,0 2px 4px -1px #0000004d;
  }
}
*,*::before,*::after{box-sizing:border-box}
html{-webkit-text-size-adjust:100%;scroll-behavior:smooth;
  /* 预留滚动条槽位。
     桌面与平板上，短页面没有滚动条、长页面有：两者宽度相差 15px，
     于是从一页跳到另一页时整个版面会横向跳一下。stable 让槽位永远存在。 */
  scrollbar-gutter:stable;
  /* 横向裁剪兜住被 transform 撑出去的东西。
     卡片 3D 倾斜时，旋转后的包围盒会比原矩形宽几个像素，而变换后的元素是计入可滚动区域的——
     鼠标停在靠右的卡片上，页面底部就会冒出一条横向滚动条。
     用 clip 而不是 hidden：clip 不创建滚动容器，position:sticky 仍然有效。 */
  overflow-x:clip}
body{
  margin:0;background:var(--background);color:var(--foreground);
  /* 与分享页同一套字体：CustomFont 排在最前，回退栈与 local.css 保持一致。
     由于 @font-face 自带中文字形，不再需要按平台挑中文字体。 */
  font-family:var(--font-sans);
  font-size:16px;font-weight:400;line-height:1.75;
  -webkit-font-smoothing:antialiased;-moz-osx-font-smoothing:grayscale;
}
a{color:inherit;text-decoration:none;transition:color .18s ease,opacity .18s ease}
img{max-width:100%;height:auto;border-radius:.6rem}
:focus-visible{outline:2px solid var(--primary);outline-offset:2px;border-radius:3px}

/* ── 点阵背景（沿用登录页的 dot grid，20px 间距）─────────────────────────
   Dot-grid backdrop, same as the native .auth-page-container (20px pitch). */
.backdrop{
  position:fixed;inset:0;z-index:0;pointer-events:none;
  background-image:radial-gradient(circle,var(--dot) 1px,transparent 1px);
  background-size:20px 20px;background-position:center;
  opacity:.5;
}
/* The wave canvas takes the static grid's place rather than stacking on top of it: same layer, same
   box, later in DOM order. It covers the viewport exactly — inset:0 with width/height 100% — so it
   cannot spill past the edge it belongs to, which is the failure this element is most prone to.

   波纹画布是接替静态网格，而不是叠在它上面：同层、同框、DOM 顺序在后。
   它严格铺满视口 —— inset:0 加宽高 100% —— 因此不会溢出它所属的那条边，
   而这正是这个元素最容易出的故障。 */
.wave-bg{
  position:fixed;inset:0;z-index:0;
  width:100%;height:100%;display:block;
  pointer-events:none;
  /* 整块压到 84%。波峰本身已经比原来的静态网格强得多——明色下点会被拉向前景色，
     对比远比 #d1d1d1 平铺要重。不加这一条，正文段落直接压在波谷与波峰上时会与背景抢注意力。 */
  opacity:.84;
}
@media (prefers-reduced-motion:reduce){.wave-bg{display:none}}
@media print{.wave-bg{display:none}}
.shell{position:relative;z-index:1;min-height:100vh;display:flex;flex-direction:column}

/* ── 顶栏：粘性 + 毛玻璃 ───────────────────────────────────────────── */
.topbar{
  position:sticky;top:0;z-index:30;
  border-bottom:1px solid var(--border);
  background:color-mix(in srgb,var(--card) 72%,transparent);
  -webkit-backdrop-filter:blur(12px);backdrop-filter:blur(12px);
  transition:background .3s ease;
}
.topbar-inner{
  max-width:1440px;margin:0 auto;padding:.7rem 1.5rem;
  display:flex;align-items:center;gap:1rem;
}
.brand{display:flex;align-items:center;gap:.7rem;min-width:0}
.brand-mark{
  width:34px;height:34px;flex:0 0 34px;border-radius:.75rem;
  display:flex;align-items:center;justify-content:center;
  /* 承载块。这块浅色两套主题用同一个值，理由见下面 img 那条注释。 */
  background:var(--mark-tile);color:var(--primary);
  overflow:hidden;
  transition:background .18s ease;
}
.brand-mark svg{width:18px;height:18px}
/* The mark is the owner's own artwork: a black line drawing on a transparent field, 4000 units
   square with the figure inset. It therefore fills the tile rather than being sized as an icon.
   Cover rather than contain: containing a 4000-unit square with built-in margins inside a 34px
   tile would shrink the figure to a smudge.
   ── Why the tile stays light in both themes ──
   The artwork is pure black line on transparency. Inverting it in dark mode turned it into white
   line on dark, which the owner rejected: the figure has to read the same way day and night. A
   black line needs a light field to be visible, so the tile is light in both themes rather than
   following the theme. That is a deliberate exception to the palette, not an oversight.
   ── Why multiply ──
   The drawing's own pixels are black-on-clear; multiply keeps the line black and lets the tile
   colour through everywhere else, so there is no seam where an image edge would otherwise meet
   the tile. It also means a future replacement that carries a white background would blend
   instead of showing a pasted-on white square.

   品牌标记现在是站主自己的图案：透明底上的黑色线稿，4000 单位见方，人像内缩。
   因此它铺满方格而不是按图标尺寸居中。用 cover 而不是 contain：
   把一个自带边距的 4000 单位方块 contain 进 34px 会把主体缩成一块污渍。
   ── 为什么承载块在两套主题下都是浅色 ──
   图案是透明底上的纯黑线稿。夜间把它反相会变成深底白线，站主否掉了这个做法：
   人像昼夜必须读起来一样。黑线需要浅底才可见，所以承载块两套主题都取浅色，
   而不是跟随主题。这是对配色的一处有意例外，不是疏忽。
   ── 为什么用 multiply ──
   图案自身是透明底黑线；multiply 让线保持黑、其余处透出承载块的底色，
   于是图案边缘与承载块之间不存在接缝。它也意味着将来换一张自带白底的图会自然融合，
   而不是显出一个贴上去的白方块。 */
.brand-mark img{
  width:100%;height:100%;object-fit:cover;display:block;border-radius:inherit;
  mix-blend-mode:multiply;
}
.brand-name{font-size:1.0625rem;font-weight:700;letter-spacing:-.01em;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.brand-sub{font-size:.75rem;color:var(--muted-foreground);white-space:nowrap}
/* 同一条信息的两种长度。宽屏用完整写法，窄屏用压缩写法（字数按「万」计），
   两者读的是同一批字段，所以永远同步——不需要在服务端判断一次屏幕宽度。 */
.brand-sub .bs-compact{display:none}
.topbar-spacer{flex:1}
.crumb{font-size:.8125rem;color:var(--muted-foreground);display:flex;align-items:center;gap:.4rem;min-width:0}
.crumb b{color:var(--foreground);font-weight:600;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}

/* ── 三栏骨架 ─────────────────────────────────────────────────────── */
/* 栅格几何提成变量。
   浮动入口(提问)要落在内容区的左下角而不是视口左下角 ——
   否则固定偏移会压在左侧目录栏上。把这三件事写成变量,
   断点只需改变量,不必在别处把同一组数字再算一遍。 */
:root{
  --layout-max:1440px;
  --layout-pad:1.5rem;
  --layout-pad-top:1.75rem;   /* .layout 的 padding-top,与下方规则保持一致 */
  --topbar-h:74px;            /* 实测 .topbar-inner 的高度 */
  --nav-w:15rem;
  --layout-gap:2rem;
}
.layout{
  flex:1;width:100%;max-width:1440px;margin:0 auto;padding:1.75rem 1.5rem 4rem;
  display:grid;grid-template-columns:var(--nav-w) minmax(0,1fr) 13rem;
  gap:var(--layout-gap);align-items:start;
}
.panel{
  border:1px solid var(--border);border-radius:1rem;background:var(--card);
  box-shadow:var(--shadow-sm);
}
.sticky{position:sticky;top:5rem;max-height:calc(100vh - 6.5rem);overflow-y:auto}
/* 侧栏的粘性定位必须落在 grid 项目（.aside / .rail）本身。
   之前它加在侧栏内部的 .panel 上，而该 panel 的父容器高度就等于自身高度，
   粘性元素没有任何可移动空间，于是整栏跟着页面一起滚走——
   这就是目录「被翻上去、看不到」的原因。 */
.aside,.rail{position:sticky;top:5rem;align-self:start;max-height:calc(100vh - 6.5rem);overflow-y:auto}
/* 右侧栏从右上入口的下方开始。
   入口贴视口右边缘、右侧栏也贴视口右边缘,两者争的是同一条边 ——
   实测入口正压在「本页目录」标题上。让位与贴边并不互斥:
   入口仍贴右边缘,只是右侧栏整体下移一个入口的高度加间距,标题就不再被盖住。
   sticky 的偏移必须同步下移,否则滚动时它又滑回入口下面并与之重叠。
   左侧栏不动:那里没有入口。 */
.rail{
  /* 与左栏、中栏同顶边。
     这里原有一段 margin-top:4.25rem，用来给右上角的提问入口让位；那让右栏比另外两栏低 68px，
     三栏的顶边因此不在一条线上。用户要求两栏对齐，而为浮动入口腾空间不该由内容来付。

     底部留出空间，是因为两个浮动入口现在同处右下：目录最后几项会落到它们下面，
     读到那里的人正好也会想点它们。 */
  padding-bottom:6rem;
}
.aside>.panel,.rail>.panel{box-shadow:none;border:0;background:transparent;max-height:none;overflow:visible}
.rail>.panel{border:1px solid var(--border);background:var(--card);box-shadow:var(--shadow-sm)}
/* 无法由服务端提供的图片（例如从 WPS 粘贴后残留的本地绝对路径）降级为提示，
   避免浏览器显示破图图标加一串原始路径。 */
.img-missing{
  display:inline-block;margin:.35rem 0;padding:.3rem .6rem;
  border:1px dashed var(--border);border-radius:.5rem;
  font-size:.75rem;color:var(--muted-foreground);background:color-mix(in srgb,var(--muted) 40%,transparent);
  word-break:break-all;
}

/* ── 左：目录导航（复刻 flomo 的分组列表）─────────────────────────── */
.nav{padding:.9rem .6rem 1.1rem}
.nav-title{
  font-size:.6875rem;font-weight:700;letter-spacing:.08em;text-transform:uppercase;
  color:var(--muted-foreground);padding:.55rem .6rem .35rem;
}
.nav-group{margin-bottom:.35rem}
.nav-group>.nav-head{
  display:flex;align-items:center;gap:.45rem;
  padding:.4rem .6rem;border-radius:.5rem;
  font-size:.8125rem;font-weight:600;color:var(--foreground);
  cursor:default;
}
.nav-group>.nav-head svg{width:13px;height:13px;color:var(--muted-foreground);flex:0 0 13px}
.nav-group>.nav-head .count{margin-left:auto;font-size:.6875rem;color:var(--muted-foreground);font-weight:500}
.nav-item{
  display:block;padding:.34rem .6rem .34rem 1.55rem;border-radius:.5rem;
  font-size:.8125rem;color:var(--muted-foreground);
  border-left:2px solid transparent;margin-left:.05rem;
  overflow:hidden;text-overflow:ellipsis;white-space:nowrap;
}
.nav-item:hover{background:var(--accent);color:var(--foreground)}
/* 目录顶部的图谱入口。
   与文章项区分开：它是导航而不是一篇笔记，所以带图标、字重更重、下方一条细线把它与树分开。 */
.nav-graph{
  display:flex;align-items:center;gap:.5rem;
  margin:.1rem .35rem .5rem;padding:.45rem .6rem;
  border-radius:.5rem;
  font-size:.8125rem;font-weight:600;color:var(--foreground);
  border-bottom:1px solid var(--border);border-radius:.5rem .5rem 0 0;
  transition:background-color .16s ease,color .16s ease;
}
.nav-graph svg{width:13px;height:13px;flex:0 0 13px;color:var(--muted-foreground)}
.nav-graph:hover{background:var(--accent)}
.nav-graph:hover svg{color:var(--foreground)}
.nav-graph:focus-visible{outline:2px solid var(--primary);outline-offset:-2px}
.nav-item.on{
  color:var(--primary);background:color-mix(in srgb,var(--primary) 5%,transparent);
  border-left-color:var(--primary);font-weight:600;
}
.nav-empty{font-size:.8125rem;color:var(--muted-foreground);padding:.5rem .6rem;font-style:italic}

/* ── 中：内容 ─────────────────────────────────────────────────────── */
.content{display:flex;flex-direction:column;gap:1.25rem;min-width:0}
.card{border:1px solid var(--border);border-radius:1rem;background:var(--card);box-shadow:var(--shadow-sm)}
.card-pad{padding:1.25rem 1.4rem}
.card-title{
  display:flex;align-items:center;gap:.5rem;
  font-size:.8125rem;font-weight:700;color:var(--muted-foreground);
  letter-spacing:.02em;margin:0 0 .9rem;
}
.card-title svg{width:14px;height:14px}

/* 仪表盘 */
.stats{display:grid;grid-template-columns:repeat(auto-fit,minmax(6.5rem,1fr));gap:.6rem}
.stat{
  border:1px solid var(--border);border-radius:.75rem;padding:.7rem .8rem;
  background:color-mix(in srgb,var(--muted) 40%,transparent);
}
.stat-num{font-size:1.35rem;font-weight:700;letter-spacing:-.02em;line-height:1.25}
.stat-label{font-size:.6875rem;color:var(--muted-foreground);margin-top:.1rem}

/* 知识图谱配色。变量名与参考实现对齐（--graph-main / --graph-muted / --graph-label），
   客户端脚本经探针元素解析后交给 d3 绘制的 SVG 使用；服务端静态 SVG 直接吃同一批变量。

   为什么不再映射到 --c3/--c4：映射后节点与博客底色同属暖灰，图谱整体糊成一片，
   丢了参考实现那种「浅底 + 中灰节点 + 一条深色高亮」的清爽对比。

   连线宽度 1.8px 是刻意偏离参考实现的 1px —— 读者反馈参考那种细度几乎看不见结构。
   不透明度交给脚本逐帧控制（hover 分级 + lerp），这里不设固定值，
   否则会像上一版那样被 .graphcard 规则一路继承下来反而更淡。 */
:root{
  --graph-main:#4b7a43;
  --graph-muted:#999999;
  --graph-label:#8e8e90;
  /* 连线的静止色。脚本按 active 在主色与它之间切换；CSS 只给宽度，
     因为 CSS 的 stroke 会覆盖脚本写在属性上的值。
     这一枚令牌必须三条轨道都写（:root 浅色 / html.dark 与 html.light 钉死 / @media 里的
     html:not(.light)）。只写 :root 的后果不是「颜色略旧」，而是暗色页面上整张图停在浅灰网格上：
     脚本解析到的永远是浅色值，而它没有任何办法知道那一枚令牌本该有暗色版本。 */
  --graph-edge:#c2c2c2;
}
.graph-wrap{border:1px solid var(--border);border-radius:.75rem;overflow:hidden;background:var(--background)}
.graph-wrap svg{display:block;width:100%;height:auto}
/* 只给宽度,颜色交给脚本。
   CSS 的 stroke 会覆盖脚本写在属性上的值 —— 与标签 opacity 是同一类陷阱:
   脚本按 active 把边染成主色,而这里的 stroke 会把它顶回灰色,悬停就没有任何反馈。
   深色模式的 .g-edge 规则同理,只保留宽度相关。 */
.g-edge{stroke-width:1.8;stroke-linecap:round}
.g-node circle{fill:var(--graph-muted);stroke:none}
/* 命中区：透明、不绘制，只为把可悬停范围从 13px 的圆点扩到约 26px，
   否则读者必须像素级对准才能触发高亮。 */
.g-node .g-node-hit{fill:transparent;stroke:none}
/* 当前笔记：参考实现额外画一个 r+1.5 的描边环，只描边不填充。
   必须用 :not() 把环排除在下面的实心填充之外 —— 否则 .g-node.focus circle 的
   特异性高于 .g-node .g-node-ring，环会被填成实心，看起来就是一个更大的点。 */
.g-node .g-node-ring{fill:none;stroke:var(--graph-main);stroke-width:1.2}
.g-node.focus circle:not(.g-node-ring){fill:var(--graph-main)}
.g-node text,.g-node .g-node-label{
  /* 10.5px 在 384px 宽的卡片里偏大;参考实现是 16px 配 scale(1/3),即实际约 5.3px。
     这里取 8px —— 比参考略大(卡片也比参考宽),但不再让放大后的标签挤成一片。 */
  font-size:8px;fill:var(--graph-label);pointer-events:none;
  paint-order:stroke;stroke:var(--background);stroke-width:3px;stroke-linejoin:round;
  font-family:ui-sans-serif,system-ui,"PingFang SC","Microsoft YaHei",sans-serif;
  pointer-events:none;
}
/* .lit 曾用 --primary 填充，但每个节点都是已发布，所以它没有任何区分作用，
   只剩一个与图谱配色无关的绿。去掉，只留 hover 反馈。 */
.g-node a:hover circle{fill:var(--graph-main)}
.graph-note{font-size:.75rem;color:var(--graph-label);margin-top:.6rem}

/* 标签云 */
.tags{display:flex;flex-wrap:wrap;gap:.4rem}
.tag{
  display:inline-flex;align-items:center;gap:.3rem;
  padding:.2rem .55rem;border-radius:.5rem;border:1px solid var(--border);
  font-size:.75rem;color:var(--muted-foreground);background:color-mix(in srgb,var(--muted) 35%,transparent);
}
.tag:hover{color:var(--foreground);border-color:var(--c4)}
.tag i{font-style:normal;font-size:.6875rem;color:var(--c4)}
.tag.s1{font-size:.8125rem}
.tag.s2{font-size:.875rem;font-weight:600;color:var(--foreground)}
.tag.s3{font-size:.9375rem;font-weight:700;color:var(--foreground)}

/* 笔记列表 */
.list{display:flex;flex-direction:column}
.item{
  display:block;padding:.95rem .2rem;border-bottom:1px solid var(--border);
  transition:padding-left .18s ease;
}
.item:last-child{border-bottom:0}
.item:hover{padding-left:.55rem}
.item h3{margin:0 0 .3rem;font-size:1.0625rem;font-weight:600;letter-spacing:-.01em;line-height:1.45}
.item:hover h3{color:var(--primary)}
.item p{margin:0;font-size:.8125rem;color:var(--muted-foreground);line-height:1.7;
  display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical;overflow:hidden}
.item-meta{display:flex;flex-wrap:wrap;gap:.85rem;margin-top:.45rem;font-size:.6875rem;color:var(--c3)}
.item-meta span{display:inline-flex;align-items:center;gap:.25rem}
.item-meta svg{width:11px;height:11px}

/* 视图切换用 hidden 属性收起非活动视图。必须显式写这条：浏览器默认样式表的
   [hidden]{display:none} 优先级低于作者样式表，而 .list 与 .cover-grid 都自带
   display 值，于是 hidden 会被静默忽略 —— 表现是切到封面后列表仍然画在下面。
   实测：属性读出来是 true，画面却纹丝不动。 */
.list[hidden],.cover-grid[hidden],.wheel-root[hidden]{display:none}

/* ── 标题行 + 三段式视图开关 ──────────────────────────────────────────────
   开关与它控制的内容同处一行，不污染顶栏。移动端整块隐藏：封面与动效都需要横向空间，
   而且手机上的卡片网格会把「全部笔记」撑成无限长的一列。
   用 opacity/visibility 而不是 display:none —— 让过渡能在断点两侧平滑发生。 */
.list-head{display:flex;align-items:center;justify-content:space-between;gap:1rem}
.list-head .card-title{margin:0}

.view-switch{
  display:inline-flex;align-items:center;gap:.15rem;flex:none;
  padding:.2rem;border-radius:.7rem;
  background:color-mix(in srgb,var(--muted) 26%,transparent);
  transition:opacity .32s ease,visibility .32s ease;
}
.vs-btn{
  margin:0;padding:.32rem .62rem;border:0;border-radius:.52rem;
  background:transparent;color:var(--muted-foreground);cursor:pointer;
  font-family:inherit;font-size:.75rem;font-weight:500;line-height:1.4;
  letter-spacing:.01em;white-space:nowrap;
  -webkit-appearance:none;appearance:none;
  transition:color .2s ease,background-color .24s ease,box-shadow .24s ease;
}
.vs-btn:hover{color:var(--foreground)}
.vs-btn:focus-visible{outline:2px solid var(--primary);outline-offset:1px}
.vs-btn.is-on{
  background:var(--background);color:var(--foreground);
  box-shadow:0 .1rem .3rem -.05rem color-mix(in srgb,var(--foreground) 16%,transparent);
}
@media (max-width:860px){
  .view-switch{display:none}
}

/* ── 封面模式：等宽正方形网格 ────────────────────────────────────────────
   三列是参照图的比例，也是这个内容宽度下卡片最大的列数：再少一列卡片会大到失衡，
   再多一列则摘要只剩一行可读。 */
.cover-grid{
  display:grid;grid-template-columns:repeat(3,minmax(0,1fr));
  gap:1.1rem;margin-top:1.15rem;
  animation:coverGridIn .42s cubic-bezier(.22,1,.36,1) both;
}
@keyframes coverGridIn{from{opacity:0;transform:translateY(10px)}to{opacity:1;transform:none}}

.cover-card{
  display:flex;flex-direction:column;overflow:hidden;
  border:1px solid var(--border);border-radius:.95rem;
  background:var(--card);text-decoration:none;color:inherit;
  transition:transform .3s cubic-bezier(.22,1,.36,1),box-shadow .3s ease,border-color .3s ease;
}
.cover-card:hover{
  transform:translateY(-3px);
  border-color:color-mix(in srgb,var(--foreground) 16%,transparent);
  box-shadow:0 .9rem 1.9rem -.7rem color-mix(in srgb,var(--foreground) 22%,transparent);
}
.cover-card:focus-visible{outline:2px solid var(--primary);outline-offset:2px}

/* 画框本身永远是正方形：那是三个视图共同的语言，也是圆形轨道上唯一能对齐的形状。 */
.cover-frame{
  position:relative;width:100%;aspect-ratio:1/1;overflow:hidden;
  background:var(--muted);
}
.cover-frame img,.cover-frame video{
  position:absolute;inset:0;width:100%;height:100%;
  object-fit:cover;display:block;
}
/* zoom 由内联 --cz 提供，缩放围绕作者选的焦点发生 —— 这正是「裁切」的可视含义。 */
.cover-frame img,.cover-frame video{
  transform:scale(var(--cz,1));
  transform-origin:var(--fx,50%) var(--fy,50%);
}
.cover-card:hover .cover-frame img{transform:scale(calc(var(--cz,1) * 1.03))}
.cover-frame{transition:none}
.cover-frame img,.cover-frame video{transition:transform .45s cubic-bezier(.22,1,.36,1)}

/* 没有封面：一块平色 #F3EFE7 —— 与参照页给纯文字吊舱的颜色相同。
   早先按标题派生颜色、再叠一层渐变高光，结果是 150 张卡片连成一片米色糊；
   平色反而让每张卡读起来是一个独立的物体。 */
.cover-frame--blank{background:#F3EFE7}
.cover-card-body{padding:.72rem .85rem .85rem;display:flex;flex-direction:column;gap:.3rem;flex:1}
.cover-card-title{
  margin:0;font-size:.9375rem;font-weight:600;line-height:1.42;letter-spacing:-.01em;
  display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical;overflow:hidden;
}
.cover-card:hover .cover-card-title{color:var(--primary)}
.cover-card-meta{
  margin-top:auto;display:flex;flex-wrap:wrap;align-items:center;gap:.55rem;
  font-size:.6875rem;color:var(--c3);
}
.cover-card-meta span{display:inline-flex;align-items:center;gap:.22rem}
.cover-card-meta svg{width:11px;height:11px}

/* ── 动效模式：整页同心轮 ────────────────────────────────────────────────
   下列取值逐条照抄参照页（deepseek_html_20261028_1eb36f.html），只把卡片的形状与
   内容换成本站的：18px 卡片圆角、白色卡面、#F3EFE7 无图款、#33312E 文字、
   rgba(0,0,0,.08) 边框、0 4px 20px rgba(0,0,0,.05) 阴影、14px 内部圆角。
   上一版用了自己调的米色渐变，与参照页已经不是一回事，这一版改回原值。 */
.wheel-root{
  position:fixed;inset:0;z-index:120;
  background:var(--background);
  opacity:0;visibility:hidden;
  transition:opacity .38s cubic-bezier(.22,1,.36,1),visibility 0s linear .38s;
}
.wheel-root.is-in{opacity:1;visibility:visible;transition:opacity .38s cubic-bezier(.22,1,.36,1),visibility 0s}
/* 背景必须与站点一致：白底 + 20px 点阵。
   上一版直接照抄参照页的 #FAF8F5 纯色，结果它把站点原有那层点阵整个盖住，
   整个模式看起来就是一块死白 —— 参照页的暖白是它自己的底，不是这里的底。 */
.wheel-root::before{
  content:"";position:absolute;inset:0;pointer-events:none;
  background-image:radial-gradient(circle,var(--dot) 1px,transparent 1px);
  background-size:20px 20px;background-position:center;
  opacity:.5;
}
.wheel-stage{position:absolute;inset:0}

/* 同心轨道虚线：参照页用 1px dashed rgba(0,0,0,.05) 把两个圆画出来。
   它几乎看不见，但正是它让画面读成「摩天轮」而不是「漂浮的方块」。 */
.wheel-track{
  position:absolute;left:50%;top:50%;border-radius:50%;
  border:1px dashed rgba(0,0,0,.05);
  transform:translate(-50%,-50%);
  pointer-events:none;z-index:2;
}

.wheel-title{
  position:absolute;left:50%;top:50%;transform:translate(-50%,-50%);
  z-index:20;pointer-events:none;text-align:center;
}
/* clamp(3rem,5.2vw,4.4rem) 是参照页 hero 的字号。 */
.wheel-title b{
  display:block;
  font-size:clamp(3rem,5.2vw,4.4rem);
  font-weight:400;line-height:1.08;letter-spacing:-.025em;
  color:var(--foreground);
}
/* 中心保护罩：580px 正圆，参照页原值。 */
.wheel-vignette{
  position:absolute;left:50%;top:50%;transform:translate(-50%,-50%);
  width:580px;height:580px;border-radius:50%;
  pointer-events:none;z-index:8;
  background:radial-gradient(circle,var(--background) 40%,color-mix(in srgb,var(--background) 70%,transparent) 65%,transparent 100%);
}

/* 吊舱卡片：照抄 .gondola-card。 */
.wheel-card{
  position:absolute;top:0;left:0;
  border-radius:18px;
  background:#FFFFFF;
  border:1px solid rgba(0,0,0,.08);
  box-shadow:0 4px 20px rgba(0,0,0,.05);
  cursor:pointer;text-decoration:none;color:inherit;
  will-change:transform;
  /* 绝不 rotate：吊舱始终正立，这是这个效果读起来不晕的原因。 */
  transform-origin:center center;
  transition:box-shadow .3s ease,border-color .3s ease;
}
.wheel-card:hover,.wheel-card:focus-visible{
  border-color:rgba(0,0,0,.2);
  box-shadow:0 18px 40px rgba(0,0,0,.14);
  z-index:40;outline:none;
}

/* 有封面：白卡 + 5px 内边距 + 14px 内部圆角，照抄 .card-square-photo。 */
.wheel-frame{
  position:relative;width:100%;height:100%;
  padding:5px;box-sizing:border-box;
}
.wheel-frame img,.wheel-frame video{
  width:100%;height:100%;object-fit:cover;
  border-radius:14px;display:block;
  transform:scale(var(--cz,1));transform-origin:var(--fx,50%) var(--fy,50%);
}
/* 无封面：整块 #F3EFE7，照抄 .card-pill-tag 的配色。
   不是渐变、不是浅米色 —— 参照页就是这一个平色。 */
.wheel-card--blank{background:#F3EFE7}
.wheel-card--blank:hover{background:#EFEADF}

.wheel-frame--blank{
  position:relative;width:100%;height:100%;
  display:flex;align-items:flex-end;justify-content:flex-start;
  padding:0;
}

/* 标题：参照页把文字居中放在胶囊里；本博主要求放左下角小字，故位置按本博，
   颜色与字号沿用参照页的 #33312E / 13.5px / 500。 */
.wheel-label{
  position:absolute;left:0;right:0;bottom:0;z-index:3;
  padding:.5rem .6rem;
  font-size:.84375rem;font-weight:500;line-height:1.35;letter-spacing:.01em;
  color:#33312E;
  display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical;overflow:hidden;
  pointer-events:none;
}
/* 有封面的卡片上文字压在图里，需要白字；无图款是浅底，用 #33312E。 */
.wheel-card:not(.wheel-card--blank) .wheel-label{
  color:#FAF8F5;
  background:linear-gradient(to top,rgba(0,0,0,.5),rgba(0,0,0,.22) 60%,transparent);
}

/* 悬停气泡：照抄 .card-hint 的形状与配色（圆角 999px、#181716 底、#FAF8F5 字、11.5px）。
   内容比参照页多一行摘要，所以去掉 nowrap 并放宽，但形状仍是参照页那条胶囊。 */
.wheel-tip{
  position:absolute;left:50%;top:calc(100% + 10px);transform:translate(-50%,6px);
  min-width:max-content;max-width:16rem;
  padding:.44rem .82rem;border-radius:999px;
  background:#181716;color:#FAF8F5;
  font-size:.71875rem;font-weight:500;line-height:1.45;letter-spacing:.01em;
  opacity:0;pointer-events:none;z-index:60;
  transition:opacity .22s ease,transform .22s ease;
  text-align:center;
}
.wheel-card:hover .wheel-tip,.wheel-card:focus-visible .wheel-tip{opacity:1;transform:translate(-50%,0)}
/* 靠近底部的卡片把气泡翻到上方：位置取决于轮子把卡片带到了哪里，每帧都在变，
   所以只能由脚本判定并挂这个类。 */
.wheel-card.tip-above .wheel-tip{
  top:auto;bottom:calc(100% + 10px);
  transform:translate(-50%,-6px);
}
.wheel-card.tip-above:hover .wheel-tip,.wheel-card.tip-above:focus-visible .wheel-tip{
  transform:translate(-50%,0);
}

/* 关闭钮：右上角，与全站其它浮层同一个位置语言。 */
.wheel-close{
  position:absolute;top:1rem;right:1rem;z-index:80;
  display:grid;place-items:center;width:2.15rem;height:2.15rem;
  margin:0;padding:0;border:1px solid var(--border);border-radius:50%;
  background:color-mix(in srgb,var(--background) 82%,transparent);
  color:var(--muted-foreground);cursor:pointer;
  -webkit-backdrop-filter:blur(8px);backdrop-filter:blur(8px);
  transition:color .18s ease,border-color .18s ease,transform .18s ease;
}
.wheel-close:hover{color:var(--foreground);border-color:color-mix(in srgb,var(--foreground) 26%,transparent);transform:scale(1.05)}
.wheel-close:focus-visible{outline:2px solid var(--primary);outline-offset:2px}
.wheel-close svg{fill:currentColor}

/* 轮子打开时锁住页面滚动：滚轮在这个模式下是给轮子加速的，不是给文档滚动的。 */
html.wheel-open,html.wheel-open body{overflow:hidden}

@media (prefers-reduced-motion:reduce){
  .cover-grid{animation:none}
  .wheel-root{transition:opacity .01ms,visibility .01ms}
}

/* 底部三点（爻路 / 目录 / 问道）只在窄屏首页出现 —— 模板只为首页输出它。
   桌面走三栏，入口在右下角的悬浮钮与顶栏，不需要这一条。
   基础规则写在这里（媒体查询之前），窄屏断点里再把它打开，
   否则一条更靠后的 display:none 会把它一直压在关着的状态。 */
.dock{display:none}

/* ── 右：目录 / 侧栏 ──────────────────────────────────────────────── */
.rail{display:flex;flex-direction:column;gap:1.25rem}
.toc{padding:.9rem .5rem 1rem}
.toc a{
  /* 底部 padding 比顶部大，是给下划线留位置。
     <a> 必须 overflow:hidden 才能让长标题单行截断，而 overflow 同时会裁掉任何越出盒子的
     ::after —— 下划线因此要么落在盒内，要么根本看不见。这 .22rem 就是它待的地方。 */
  display:block;padding:.32rem .6rem .5rem 1.15rem;
  font-size:.8125rem;color:var(--muted-foreground);border-radius:.5rem;
  overflow:hidden;text-overflow:ellipsis;white-space:nowrap;
  /* 菱形与下划线都相对它定位。 */
  position:relative;
}

/* 当前项的菱形标记。
   用旋转 45° 的方块画，而不是 <span>◆</span> 这样的字符：
   菱形的字符宽度随字体而变，垂直位置依赖基线，而这是要精确对齐到文字行中心的东西。
   一个方块加 transform 在任何字体下都在同一个位置。

   空心而不是实心：目录项本身已经用颜色和字重表示「当前」，
   再加一个实心块会让整行显得比它实际的重要。 */
.toc a::before{
  content:"";position:absolute;
  left:.34rem;top:.72rem;
  width:.4rem;height:.4rem;
  border:1.5px solid currentColor;border-radius:1px;
  /* 从缩小状态长出来，配合旋转 —— 见下面的过渡。 */
  transform:rotate(45deg) scale(.2);
  opacity:0;
  transition:transform .34s cubic-bezier(.22,1,.36,1),opacity .22s ease;
}
.toc a.on::before{transform:rotate(45deg) scale(1);opacity:1}
/* 悬停时给出一个淡的预览，让读者知道菱形是「指向」而不是「已选中」。 */
.toc a:hover::before{opacity:.38;transform:rotate(45deg) scale(.8)}

/* 下划线。
   挂在包住文字的那个 span 上，而不是挂在 <a> 上：<a> 是块级、撑满整行，
   而读者看到的下划线应当只属于文字本身。挂在 <a> 上会让它横贯整行，
   与文字长度无关 —— 一个四字标题和一行二十字的标题得到一样长的线。

   从左侧以 scaleX 从 0 长到 1：水平伸展与「这一项被指向了」的方向一致。 */
.toc a .t{
  position:relative;display:inline;
}
.toc a .t::after{
  /* 正数：落在文字下方、但仍在 <a> 的底部 padding 之内，因此不会被 overflow:hidden 裁掉。 */
  content:"";position:absolute;left:0;right:0;bottom:-.3rem;height:2px;
  border-radius:2px;
  background:currentColor;opacity:.7;
  transform:scaleX(0);transform-origin:left center;
  transition:transform .26s cubic-bezier(.22,1,.36,1),opacity .26s ease;
}
.toc a:hover{background:var(--accent);color:var(--foreground)}
.toc a:hover .t::after{transform:scaleX(1);opacity:.45}
.toc a.on{color:var(--primary);background:color-mix(in srgb,var(--primary) 5%,transparent);font-weight:600}
.toc a.on .t::after{transform:scaleX(1);opacity:.9}
/* 键盘可达性：Tab 到某一项时同样展开，否则只有鼠标用户能看到这个反馈。 */
.toc a:focus-visible .t::after{transform:scaleX(1);opacity:.9}
/* ── 目录的层级与折叠 ────────────────────────────────────────────────
   层级用 data-level 表达，而不是三个写死的类：
   大纲可能有 h2/h3/h4 三级，而类名只服务样式——层级本身是数据，应该能被脚本读到。
   缩进按级递增，字号递减，菱形标记跟着文字走。 */
.toc a.toc-h3{padding-left:1.9rem;font-size:.78125rem}
.toc a.toc-h3::before{left:1.09rem}
.toc a.toc-h4{padding-left:2.65rem;font-size:.75rem;opacity:.92}
.toc a.toc-h4::before{left:1.84rem}
/* 文末参考区在目录里单独一档：它是附录，不是正文的一节。 */
.toc a.toc-refs{font-style:italic}
.toc a.toc-refs .t::before{content:"§";margin-right:.3em;opacity:.6;font-style:normal}

/* 折叠箭：一个 22px 的方钮，压在 h2 行的右侧。
   它必须比行高矮、比字小，否则一条长目录会被一排箭头切碎；
   但热区用伪元素撑到 32px，手指点得中。

   脚本未执行时不显示：一枚不接线的箭头比没有箭头更糟——
   读者会一直点它，而子树永远打不开。 */
.toc-grp{position:relative}
.toc-grp.has-sub>.toc-h2,.toc-grp.has-sub>.toc-h3,.toc-grp.has-sub>.toc-h4{padding-right:1.9rem}
.toc-fold{
  display:none;
  position:absolute;top:.18rem;right:.15rem;z-index:2;
  align-items:center;justify-content:center;
  width:22px;height:22px;padding:0;margin:0;
  border:0;border-radius:.35rem;background:transparent;
  color:var(--muted-foreground);cursor:pointer;
  -webkit-appearance:none;appearance:none;
  transition:color .16s ease,background-color .16s ease;
}
.toc[data-toc-ready="1"] .toc-fold{display:inline-flex}
.toc-fold::after{content:"";position:absolute;inset:-5px}
.toc-fold svg{width:12px;height:12px;transition:transform .24s cubic-bezier(.22,1,.36,1)}
.toc-fold:hover{color:var(--foreground);background:var(--muted)}
.toc-fold:focus-visible{outline:2px solid var(--primary);outline-offset:1px}
/* 展开时箭头向下，收起时向右。用 rotate 而不是换图标：两个状态是同一个形状的两种朝向。 */
.toc-grp.is-open>.toc-fold svg{transform:rotate(90deg)}
/* 子树：默认展开（无子级），有子级的大纲由 data-toc-fold 默认收起。
   收起用 display:none 而不是 max-height 过渡：目录的折叠是「一下子少掉十几行」，
   中间态只会让滚动高亮的测量拿到一堆半高盒子；而胶囊与抽屉要的是连续动作，两者不是一回事。

   状态只看组自己有没有 .is-open，不再看容器的 data-toc-fold：
   模板在没有子级的大纲上给每一组预先写了 .is-open，因此同一个折叠箭在两种大纲上都能用——
   若只认 data-toc-fold，无子级大纲上那枚箭就变成一个点了没反应的按钮。

   收起只在脚本就绪（data-toc-ready）时生效，不区分长短大纲：
   无子级大纲的每一组由模板预先写成 .is-open，因此它们一开始就是展开的，
   而那枚折叠箭在两种大纲上都能真的收起来。
   没有 JavaScript 时全部展开：一份默认折叠、却无法展开的大纲，
   等于把长讲义的后半段从目录里删掉。 */
.toc-sub{overflow:hidden}
.toc[data-toc-ready="1"] .toc-grp:not(.is-open)>.toc-sub{display:none}
/* 三层目录：h3 组与 h4 组用 --depth 递增缩进，样式仍只有一套。

   缩进用一条自定义属性而不是逐层写 padding：模板是递归的，层数由文章决定，
   而 CSS 不应为一个已知的最大深度写死若干条规则。上限是 2 级——再深下去，
   每一行只剩几个字宽，而中文标题被挤成竖排就完全读不了了。

   Three levels of outline, indented with one custom property instead of one rule per depth:
   the template is recursive and the depth is decided by the article. Capped at 2, because
   deeper than that every row is a few characters wide and a Chinese heading starts to read
   vertically. */
.toc-sub>.toc-grp{--depth:1}
.toc-sub .toc-sub>.toc-grp{--depth:2}
.toc-sub>.toc-grp>.toc-h3,.toc-sub>.toc-grp>.toc-h4{
  padding-left:calc(.55rem + var(--depth,1) * .6rem);
}
.toc-sub .toc-grp.has-sub>.toc-h3,.toc-sub .toc-grp.has-sub>.toc-h4{padding-right:1.9rem}
/* 嵌套的折叠箭贴在它自己那一行的右侧，而不是跟着外层的绝对定位跑。 */
.toc-sub .toc-grp{position:relative}
@media (prefers-reduced-motion:reduce){
  .toc-fold svg{transition:none}
}

@media (prefers-reduced-motion:reduce){
  .toc a::before,.toc a .t::after{transition:none}
}
.toc-empty{font-size:.75rem;color:var(--muted-foreground);padding:.4rem .6rem;font-style:italic}

/* ── 文章页正文：完全对齐分享页的排版节奏 ────────────────────────── */
.post{padding:2.5rem 2.75rem 3.25rem;max-width:900px;margin:0 auto;width:100%}
.post h1.pt{font-size:1.75rem;font-weight:700;letter-spacing:-.02em;line-height:1.35;margin:0 0 .5rem}
.post-meta{
  display:flex;flex-wrap:wrap;gap:.9rem;font-size:.75rem;color:var(--muted-foreground);
  padding-bottom:1.4rem;margin-bottom:1.6rem;border-bottom:1px solid var(--border);
}

/* ── 文章头部的面包屑 ────────────────────────────────────────────────
   取代了原本直接暴露的仓库路径。颜色比正文轻、比 meta 行重：它是导航，不是注脚。
   分隔符用 › 而不是 /：后者与路径的斜杠同形，读起来仍像一段文件路径。 */
.post-crumbs{
  display:flex;flex-wrap:wrap;align-items:center;gap:.15rem .35rem;
  margin:0 0 .55rem;font-size:.8125rem;line-height:1.5;
  color:var(--muted-foreground);
}
.post-crumbs a{
  color:var(--muted-foreground);text-decoration:none;
  border-radius:.3rem;padding:.05rem .1rem;
  transition:color .16s ease;
}
.post-crumbs a:hover{color:var(--primary)}
.post-crumbs a:focus-visible{outline:2px solid var(--primary);outline-offset:2px}
.post-crumbs .pc-sep{opacity:.45;font-size:.75rem;margin:0 .1rem}
.post-crumbs b{color:var(--foreground);font-weight:600;min-width:0}

/* ── 文末引文卡 ────────────────────────────────────────────────────────
   宣纸微底色 + 细边框 + 紧凑行距：它是附录，不是正文。
   底色用 --muted 的极淡一档，在暗色主题下自然变成一层浅灰。

   每条选择器都带 .post-body 前缀：卡里的 h2/ol/li 同时命中正文的基础规则
   （.post-body h2 / .post-body ol），而基础规则在文件更靠后处定义。
   同特异性下后者胜出，卡片会变回普通正文的样子——前缀是让这条规则真正生效的那一步。 */
.post-body .post-refs-card{
  margin:2rem 0 .5rem;padding:1rem 1.1rem 1.05rem;
  border:1px solid color-mix(in srgb,var(--border) 80%,var(--foreground) 6%);
  border-radius:.85rem;
  background:color-mix(in srgb,var(--muted) 55%,transparent);
}
.post-body .post-refs-card>h2{
  margin:0 0 .55rem;font-size:1rem;font-weight:700;letter-spacing:-.01em;
  padding-bottom:.5rem;
  border-bottom:1px dashed color-mix(in srgb,var(--border) 85%,transparent);
}
.post-body .post-refs-card ol,.post-body .post-refs-card ul{
  margin:0;padding-left:1.35rem;
}
.post-body .post-refs-card li{
  margin:.3rem 0;line-height:1.6;font-size:.875rem;
  color:color-mix(in srgb,var(--foreground) 84%,transparent);
}
.post-body .post-refs-card li a{font-weight:500}
.post-body{font-size:1rem}
/* 标题六级：字号严格递减，且最小一级 h6(17px) 仍大于正文(16px) 与表格(14px)。
   此前 h1/h2 合用一档(1.25rem)、h4 与正文同号(1rem)，而 h5/h6 完全没有定义，
   于是落回浏览器默认的 0.83em / 0.67em（≈13.3px / 10.7px），比正文还小。
   这里把六级显式铺满，并用字重与上边距同步递减来强化层级。 */
.post-body h1{font-size:1.5rem;font-weight:700;letter-spacing:-.02em;margin:2.2rem 0 .8rem;scroll-margin-top:7rem}
.post-body h2{font-size:1.375rem;font-weight:700;letter-spacing:-.015em;margin:2rem 0 .75rem;scroll-margin-top:7rem}
.post-body h3{font-size:1.25rem;font-weight:600;letter-spacing:-.01em;margin:1.8rem 0 .65rem;scroll-margin-top:7rem}
.post-body h4{font-size:1.1875rem;font-weight:600;margin:1.5rem 0 .55rem;scroll-margin-top:7rem}
.post-body h5{font-size:1.125rem;font-weight:600;margin:1.3rem 0 .5rem;scroll-margin-top:7rem}
.post-body h6{font-size:1.0625rem;font-weight:600;margin:1.2rem 0 .45rem;scroll-margin-top:7rem}
/* 任意可定位锚点都要避开固定顶栏：标题、段落块（行尾 ^块id 渲染出的 id="b-…"）、列表项。
   只给 h1~h6 设 scroll-margin-top 时，块链接会把目标段落顶到顶栏底下。 */
.post-body [id]{scroll-margin-top:7rem}
/* 定位高亮：跳转到的目标柔和地亮一下再淡出，读者能确认自己落在了哪里。
   用 --foreground 的透明度而不是固定色，浅色与深色主题各自得到合适的对比度。 */
@keyframes fns-target-flash{
  from{background-color:color-mix(in srgb,var(--foreground) 14%,transparent)}
  to{background-color:transparent}
}
.post-body :target{animation:fns-target-flash 2.2s ease-out 1;border-radius:.35rem}
@media (prefers-reduced-motion:reduce){
  /* 减少动效：不做动画，改为一个静态的短淡色框，仍然能指出落点。 */
  .post-body :target{
    animation:none;
    background-color:color-mix(in srgb,var(--foreground) 8%,transparent);
    box-shadow:0 0 0 1px color-mix(in srgb,var(--foreground) 14%,transparent);
  }
}
.post-body p{margin:.75rem 0;line-height:1.75;color:color-mix(in srgb,var(--foreground) 90%,transparent)}
.post-body ul,.post-body ol{margin:.75rem 0;padding-left:1.5rem}
.post-body li{margin:.375rem 0;line-height:1.75}
.post-body blockquote{
  margin:1.1rem 0;padding:.2rem 0 .2rem 1rem;
  border-left:3px solid var(--c4);color:var(--muted-foreground);
}
.post-body hr{border:0;border-top:1px solid var(--border);margin:2rem 0}
.post-body img{margin:.6rem 0}
.post-body code{
  font-family:ui-monospace,SFMono-Regular,Menlo,Monaco,Consolas,monospace;font-size:.875em;
  background:var(--muted);padding:.12em .38em;border-radius:.25rem;
}
.post-body pre{
  background:var(--muted);border:1px solid var(--border);border-radius:.75rem;
  padding:.9rem 1.05rem;overflow-x:auto;font-size:.8125rem;line-height:1.65;
}
.post-body pre code{background:none;padding:0}
/* 表格：宽表由外层 .table-wrap 承载横滚，表格本身恢复原生布局。

   2026-12-09 之前这里是 display:block + overflow-x:auto：它确实能横滚，代价是表格不再是表格——
   浏览器不再按列对齐单元格，列宽由内容各自决定，18 篇解剖对比表的「同一牙位逐行对照」直接失效，
   右侧单元格还会被挤成一条。display:table + width:max-content 让每列按内容取宽、
   并且在窄栏里保持完整宽度，横滚交给外层容器（见 .table-wrap）。

   width:max-content 是关键：没有它，表格会被父容器压回 100% 并再次折行；
   min-width:100% 则保证短表仍然铺满正文栏，不会缩成一小块。 */
.post-body table{
  display:table;width:max-content;min-width:100%;
  border-collapse:collapse;margin:1rem 0;font-size:.875rem;
}
/* 表格折行模式（.table-fit，脚本按列数决定）：

   width:max-content 让宽表保持对照、代价是一定要横滚；但一张两列、三列的小表
   在手机上横滚是对读者的惩罚：内容本来就放得下，却被 min-width:6rem 推出去。
   .table-fit 把表格交回正常流式布局，单元格允许折行，于是同一屏就能读完。
   列数达到 8~10 的对照表不会进入这个枚举——那些表折成单字竖排比横滚难读得多。

   The wrap mode the script turns on when a table is narrow enough to fit: the table returns to
   normal table layout and cells may wrap. A two- or three-column table that has to be scrolled
   horizontally on a phone is a punishment, since its content does fit. Wide comparison tables
   (8–10 columns) never get this class: wrapping those into one-character columns is worse. */
.post-body table.table-fit{
  width:100%;min-width:0;
  white-space:normal;overflow-wrap:anywhere;
}
.post-body table.table-fit th,.post-body table.table-fit td{
  min-width:0;word-break:break-word;
}
/* 未包裹的表格（没有 JavaScript 时）限宽在正文栏内：
   width:max-content 会让宽表溢出卡片，而 html 的 overflow-x:clip 会把右侧列直接裁掉。
   限宽后它至少仍是一张完整的、可读的（只是挤一些的）表。
   一旦脚本把它包进 .table-wrap，它就不再是 .post-body 的直接子元素，这条规则自动失效。

   An unwrapped table (no JavaScript) is clamped to the column: max-content would overflow the card
   and html's overflow-x:clip would cut the right-hand columns away. Clamped, it is still a complete
   table, just a tighter one. Once the script wraps it, this rule stops matching on its own. */
.post-body>table{max-width:100%}
.post-body th,.post-body td{
  border:1px solid var(--border);padding:.45rem .6rem;text-align:left;
  min-width:6rem;word-break:break-word;vertical-align:top;
}
.post-body th{background:var(--muted);font-weight:600}
/* 单元格里的图片：解除单元格最小宽度对图片的挤压，避免图片消失 */
.post-body td img,.post-body th img{max-width:100%;height:auto;display:block;margin:.3rem 0}

/* ── 宽表外壳：横滚、边缘阴影、全屏对照 ─────────────────────────────── */
/* 外壳是相对定位的，因为全屏按钮与两侧阴影都挂在它上面。
   阴影用伪元素而不是 box-shadow：box-shadow 会跟着滚动一起动，而这里要的是「贴在视口边缘」的提示。 */
.table-wrap-outer{position:relative;margin:1.1rem 0}
.table-wrap-outer>.table-wrap{
  overflow-x:auto;overflow-y:hidden;
  -webkit-overflow-scrolling:touch;
  /* 横滚到两端时把手势交还给页面：不加这一条，读者在表格上继续滑，页面不动，
     看起来像卡住了。touch-action 只放开横竖两轴，双指缩放仍然可用。 */
  overscroll-behavior-x:contain;
  touch-action:pan-x pan-y;
  /* 滚动条不占高度：一条常驻的横滚动条会在表格下面多出一条灰线，
     而这里的可滚提示已经由阴影承担。 */
  scrollbar-width:thin;
}
.table-wrap-outer>.table-wrap>table{margin:0}
/* 两侧阴影：只在真的有东西可滚的那一侧出现（脚本切 can-scroll-l / can-scroll-r）。 */
.table-wrap-outer::before,.table-wrap-outer::after{
  content:"";position:absolute;top:0;bottom:0;width:2.6rem;
  pointer-events:none;opacity:0;transition:opacity .22s ease;z-index:2;
}
.table-wrap-outer::before{
  left:0;border-radius:.5rem 0 0 .5rem;
  background:linear-gradient(90deg,color-mix(in srgb,var(--card) 92%,transparent),transparent);
}
.table-wrap-outer::after{
  right:0;border-radius:0 .5rem .5rem 0;
  background:linear-gradient(270deg,color-mix(in srgb,var(--card) 92%,transparent),transparent);
}
.table-wrap-outer.can-scroll-l::before{opacity:1}
.table-wrap-outer.can-scroll-r::after{opacity:1}

/* 全屏展开钮：浮在外壳右上角，只在表格真的溢出时出现（脚本控制 hidden）。
   热区 44px：它是窄屏上唯一能让人看清整张对比表的入口。 */
.table-full{
  position:absolute;top:.4rem;right:.4rem;z-index:3;
  display:inline-flex;align-items:center;justify-content:center;
  min-height:44px;min-width:44px;padding:.3rem .6rem;
  border:1px solid var(--border);border-radius:.55rem;
  background:color-mix(in srgb,var(--card) 88%,transparent);
  -webkit-backdrop-filter:blur(8px);backdrop-filter:blur(8px);
  color:var(--muted-foreground);cursor:pointer;
  font-family:inherit;font-size:.75rem;font-weight:600;letter-spacing:.02em;
  opacity:.92;transition:color .16s ease,opacity .16s ease,background-color .16s ease;
}
.table-full:hover{color:var(--foreground);opacity:1;background:var(--card)}
.table-full:focus-visible{outline:2px solid var(--primary);outline-offset:2px}
.table-full[hidden]{display:none}

/* 全屏对照层：94vw × 88dvh。
   表头吸顶（thead th 的 position:sticky）是这块的核心：多牙位参数表要上下对照，
   表头一滚走，读者就不知道自己在看哪一列。 */
.table-full-layer{
  position:fixed;inset:0;z-index:230;
  display:flex;align-items:center;justify-content:center;
  padding:2vh 3vw;
  background:color-mix(in srgb,var(--foreground) 38%,transparent);
  -webkit-backdrop-filter:blur(6px);backdrop-filter:blur(6px);
}
.table-full-layer[hidden]{display:none}
.table-full-panel{
  display:flex;flex-direction:column;
  width:94vw;height:88dvh;max-height:88dvh;
  border:1px solid var(--border);border-radius:1rem;
  background:var(--card);box-shadow:0 24px 64px #00000040;
  overflow:hidden;
}
.table-full-head{
  display:flex;align-items:center;justify-content:space-between;gap:1rem;
  padding:.55rem .75rem .55rem 1rem;
  border-bottom:1px solid var(--border);flex:none;
}
.table-full-title{font-size:.8125rem;font-weight:600;letter-spacing:.02em;color:var(--muted-foreground)}
.table-full-close{
  display:inline-flex;align-items:center;justify-content:center;
  min-height:44px;min-width:44px;
  border:1px solid transparent;border-radius:.55rem;background:transparent;
  color:var(--muted-foreground);cursor:pointer;font-size:1rem;
}
.table-full-close:hover{color:var(--foreground);background:var(--muted)}
.table-full-close:focus-visible{outline:2px solid var(--primary);outline-offset:2px}
.table-full-body{flex:1;min-height:0;overflow:auto;-webkit-overflow-scrolling:touch;padding:0 1rem 1rem}
.table-full-body table{
  display:table;width:max-content;min-width:100%;border-collapse:collapse;
  margin:.6rem 0 0;font-size:.875rem;
}
.table-full-body th,.table-full-body td{
  border:1px solid var(--border);padding:.5rem .7rem;text-align:left;
  min-width:6rem;word-break:break-word;vertical-align:top;
}
.table-full-body thead th{
  position:sticky;top:0;z-index:2;background:var(--muted);font-weight:600;
  /* 吸顶单元格必须有实底，否则下面的行会从它里面透出来。 */
  box-shadow:inset 0 -1px 0 var(--border);
}
.table-full-body td img,.table-full-body th img{max-width:100%;height:auto;display:block;margin:.3rem 0}
/* 全屏层里的折行开关：桌面端一屏看图比美观重要，但一张 10 列对照表在 1440px 上
   依旧放不下，那时需要一键把所有单元格折开——横滚到底与逐列比对是两个不同的任务。
   窄屏默认就是折行态（脚本按 860px 阈值先加上 .is-wrap），因为那里横滚几乎不可用。

   The wrap toggle inside the fullscreen layer. On a desktop a single screen of the comparison is
   what matters, but a ten-column table still does not fit 1440px; then one tap must let every
   cell wrap, because "scroll to the end" and "compare columns" are different tasks. On narrow
   screens the script starts in wrap mode, where horizontal scrolling is nearly unusable. */
.table-full-wrap{
  display:inline-flex;align-items:center;gap:.35rem;
  min-height:44px;padding:.25rem .7rem;margin-right:auto;
  border:1px solid var(--border);border-radius:.55rem;
  background:transparent;color:var(--muted-foreground);cursor:pointer;
  font-family:inherit;font-size:.75rem;font-weight:600;letter-spacing:.02em;
}
.table-full-wrap:hover{color:var(--foreground);background:var(--muted)}
.table-full-wrap:focus-visible{outline:2px solid var(--primary);outline-offset:2px}
.table-full-wrap[aria-pressed="true"]{color:var(--foreground);background:var(--muted)}
.table-full-body.is-wrap table{width:100%;min-width:0;white-space:normal;overflow-wrap:anywhere}
.table-full-body.is-wrap th,.table-full-body.is-wrap td{min-width:0;word-break:break-word}
.table-full-head{gap:.6rem}
.table-full-title{margin-right:auto}
html.table-full-open{overflow:hidden}
@media (max-width:860px){
  .table-full-layer{padding:0}
  .table-full-panel{width:100vw;height:100dvh;max-height:100dvh;border-radius:0;border:0}
  .table-full-body{padding:0 .6rem .8rem}
  /* 窄屏单元格收紧：6rem 的最小宽度在 390px 上只能放下两列半，
     而对比表要的正是「同时看见相邻两列」。 */
  .post-body th,.post-body td{padding:.4rem .45rem;min-width:4.6rem;font-size:.8125rem}
  .table-full-body th,.table-full-body td{padding:.42rem .5rem;min-width:5rem}
}

/* 图注：Worker 1A 输出的 <figure class="post-fig">。
   图片居中、图注在下方小一号并居中，与正文的 1.75 行高区分开——
   图注是注释，不是正文。 */
.post-body figure.post-fig{
  margin:1.4rem 0;padding:0;
  display:flex;flex-direction:column;align-items:center;gap:.5rem;
}
.post-body figure.post-fig img{margin:0;border-radius:.6rem}
.post-body figure.post-fig figcaption{
  font-size:.8125rem;line-height:1.6;color:var(--muted-foreground);
  text-align:center;max-width:42rem;
}
/* 内链：站内跳转，用主色下划线区分 */
.post-body a[href^="/blog/"]{
  color:var(--primary);font-weight:500;
  border-bottom:1px solid color-mix(in srgb,var(--primary) 35%,transparent);
}
.post-body a[href^="/blog/"]:hover{border-bottom-color:var(--primary)}
/* 外链：加小箭头并新窗口打开 */
.post-body a[href^="http"]::after{
  content:"↗";font-size:.75em;margin-left:.15em;color:var(--muted-foreground);
}
.post-body a[href^="http"]{border-bottom:1px solid var(--border)}
.post-body a[href^="http"]:hover{border-bottom-color:var(--c3)}

/* ── 触控热区 ≥ 44px ───────────────────────────────
   手指的目标不是眼睛看到的那块像素。实测这些控件的盒子只有 21–32 px 高：
   页脚链接 21 px、关于卡的「更多」23 px、顶栏链接约 28 px、主题键 32 px。
   44 px 是 Apple 与 WCAG 2.5.5 共同的下界。

   只扩大命中区，不改布局：伪元素从盒子里向外撑出一圈，inset 按「差到 44px」算，
   上下各补一半。伪元素是透明的、不占布局，所以视觉零变化。
   三个前提逐条查过（§8.12.2）：
     1. 祖先没有 overflow:hidden —— 顶栏的 .topbar / .topbar-inner 都没有，页脚也没有；
     2. 相邻项不重叠 —— 顶栏项之间 gap .15rem + 内边距，外扩 8 px 后仍不接触；
        换行的页脚链接上下留了 0.35rem 行距，外扩后最高处相接而不交叉；
     3. 不吞掉别的控件 —— 每个 ::after 只挂在自身链接上，z-index 不提升，
        因此顶栏主题键、下拉触发器的命中区不受影响。 */
.topnav a,.topnav-feed,.dd-sum,.theme-btn,.snow-btn,.fw-btn,.footer a,.sec-more,.pill,.brand-mark,
.nav-search-btn{
  position:relative;
}
.topnav a::after,.topnav-feed::after,.dd-sum::after,.theme-btn::after,.snow-btn::after,.fw-btn::after,
.footer a::after,.sec-more::after,.pill::after,.brand-mark::after,
.nav-search-btn::after{
  content:"";position:absolute;
  /* 上下各撑到 44px：这些控件都比 44 矮，用同一个公式即可；
     横向再向外扩 6px，让窄的文字链接不只是竖向变大。 */
  left:-6px;right:-6px;top:50%;height:44px;transform:translateY(-50%);
}
/* 主题键在顶栏右端，向右扩 6 px 会碰到视口边缘；下拉触发器紧挨着它，向左扩会压到「博客」二字。
   两处各收一侧，44 px 的高度不变。 */
.theme-btn::after{right:0}
.dd-sum::after{left:0}
/* 品牌区是 34px 的方块，本身就是返回首页的入口；扩到 44 就够，不再横向扩。 */
.brand-mark::after{left:0;right:0}

/* ── 页脚 ─────────────────────────────────────────────────────────── */
.footer{
  border-top:1px solid var(--border);background:color-mix(in srgb,var(--muted) 35%,transparent);
  padding:1.1rem 1.5rem;text-align:center;
  font-size:.75rem;color:var(--muted-foreground);
}
.footer a{font-weight:600;color:var(--primary)}
.footer a:hover{text-decoration:underline}
/* 备案号:法定必须展示,且要能点进工信部查询页。刻意比正文更淡——它是义务,
   不是设计元素;但必须可读,所以只用 muted 色而不再降低不透明度。 */
.footer-legal{margin-top:.5rem;font-size:.7rem;letter-spacing:.01em}
.footer-legal a{font-weight:500;color:var(--muted-foreground)}
.footer-legal a:hover{color:var(--primary)}

/* ── 左：可折叠的嵌套目录树 ──────────────────────────────────────────
   用原生 <details>/<summary>，折叠与嵌套都不需要 JavaScript。 */
.nav-folder{margin:.05rem 0}
.nav-folder>summary{
  display:flex;align-items:center;gap:.4rem;
  padding:.34rem .5rem;border-radius:.5rem;
  font-size:.8125rem;font-weight:600;color:var(--foreground);
  cursor:pointer;list-style:none;user-select:none;
}
.nav-folder>summary::-webkit-details-marker{display:none}
.nav-folder>summary::before{
  content:"";width:0;height:0;flex:0 0 0;margin-right:.15rem;
  border-left:4px solid var(--c3);
  border-top:3.5px solid transparent;border-bottom:3.5px solid transparent;
  transition:transform .18s ease;
}
.nav-folder[open]>summary::before{transform:rotate(90deg)}
.nav-folder>summary:hover{background:var(--accent)}
.nav-folder>summary svg{width:13px;height:13px;color:var(--muted-foreground);flex:0 0 13px}
.nav-folder>summary .nav-name{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.nav-folder>summary .count{
  margin-left:auto;font-size:.6875rem;color:var(--muted-foreground);font-weight:500;
}
  /* 文件夹展开/收回的高度过渡由 JS 驱动（见 /blog/sheet.js）。
     这里只做两件 CSS 能可靠做到的事：
       ① 内容溢出裁切，使 JS 每次高度都画得出来；
       ② 箭头旋转，与高度过渡同一条缓动曲线。
     为什么不用 CSS 的 grid-template-rows 0fr→1fr：那样要求子元素是单个包裹层，
     而 .nav-children 直接装着同级的多棵树；而且浏览器会把 <details> 关闭态的子元素
     整个隐藏，过渡根本不会被绘制。 */
  .nav-folder>.nav-children{overflow:hidden}
  .nav-head svg{transition:transform .3s cubic-bezier(.22,1,.36,1)}
  .nav-folder[open]>.nav-head svg{transform:rotate(90deg)}
.nav-children{margin-left:.75rem;padding-left:.5rem;border-left:1px solid var(--border)}
/* 树内的叶子不再需要固定大缩进，缩进由层级本身提供 */
.nav-children .nav-item{padding-left:.5rem;margin-left:0}

/* ── 右：活跃度热力图 ─────────────────────────────────────────────── */
.act{padding:.9rem 1rem 1.1rem}
.act-stats{display:flex;gap:1.1rem;margin:.15rem 0 .85rem}
.act-stats>div{display:flex;flex-direction:column}
.act-stats b{font-size:1.0625rem;font-weight:700;letter-spacing:-.01em;line-height:1.25}
.act-stats span{font-size:.625rem;color:var(--muted-foreground)}
.heat{
  display:grid;grid-auto-flow:column;grid-auto-columns:1fr;
  grid-template-rows:repeat(7,1fr);gap:2px;
}
.hc{display:block;aspect-ratio:1/1;border-radius:2px;background:var(--muted)}
.hc.lv0{background:color-mix(in srgb,var(--muted) 70%,transparent)}
.hc.lv1{background:color-mix(in srgb,var(--primary) 26%,transparent)}
.hc.lv2{background:color-mix(in srgb,var(--primary) 48%,transparent)}
.hc.lv3{background:color-mix(in srgb,var(--primary) 72%,transparent)}
.hc.lv4{background:var(--primary)}
.heat-months{
  display:grid;grid-auto-flow:column;grid-auto-columns:1fr;gap:2px;margin-top:.4rem;
}
.heat-months i{font-style:normal;font-size:.5625rem;color:var(--c4);white-space:nowrap}
.act-note{margin:.7rem 0 0;font-size:.625rem;line-height:1.65;color:var(--c3)}

/* ── 知识图谱：入场动画与标签显隐 ──────────────────────────────────────
   这里必须区分两种 SVG,否则 CSS 会盖掉脚本写在属性上的透明度：

   - 服务端静态 SVG（无 .graph-svg 类，无 JavaScript 时可见）：标签常显，
     因为一张不会动的图如果不标名字，读者无从知道哪个点是什么。
   - 客户端交互图（有 .graph-svg 类）：标签的 opacity 完全由脚本按缩放控制。
     若这里的规则也命中它，CSS 的 opacity 会覆盖属性值，
     结果是标签无视缩放始终显示 —— 那正是「文字挤在一起」的成因。 */
svg:not(.graph-svg) .g-node{animation:g-in .45s ease backwards}
svg:not(.graph-svg) .g-node text{opacity:.92;transition:opacity .18s ease}
svg:not(.graph-svg) .g-node:hover text{opacity:1}
.g-node a{cursor:pointer}
@keyframes g-in{from{opacity:0}to{opacity:1}}
@media (prefers-reduced-motion:reduce){
  svg:not(.graph-svg) .g-node{animation:none}
  svg:not(.graph-svg) .g-node text{transition:none}
}

/* ── 响应式 ───────────────────────────────────────────────────────── */
/* 此前这里用 display:none 收掉侧栏：<=1180px 干掉 .rail（活跃度日历／本页目录），
   <=860px 再干掉 .aside（导航树），结果手机上这三块组件整体消失。
   改为把三栏网格降级成「正文在上、侧栏依次堆叠在下」：组件始终可达，
   阅读区仍排在第一位。 */
@media (max-width:1180px){
  :root{--nav-w:14rem}
  .layout{grid-template-columns:14rem minmax(0,1fr)}
  /* 右栏跨满整行，落到正文所在行的下方 */
  .rail{
    grid-column:1/-1;order:3;
    position:static;max-height:none;overflow:visible;
    /* 右侧栏不再占据右侧一列,右上入口也就不在它上方,让位的上边距要撤掉。 */
    margin-top:0;
  }
  .rail>.panel{position:static}
}
@media (max-width:860px){
  /* 单列时目录栏落到正文下方,不再占据左侧,因此入口贴回视口左下。 */
  :root{--layout-pad:.9rem;--nav-w:0rem;--layout-gap:0rem;--layout-pad-top:1rem}
  .layout{
    grid-template-columns:minmax(0,1fr);
    padding:1rem .9rem 3rem;gap:1.25rem;
  }
  /* 单列顺序按页面类型区分。
     首页此前是「日历 → 目录树 → 正文」，实测第一篇笔记落在 y=1696，也就是第 2.01 屏：
     读者滑过一整屏半才看到第一个能点开的东西。正文是这一页的目的，仪表、目录、看板
     都是关于正文的注释，注释不该排在正文前面。现在第一篇落在 y≈132。
     文章页维持正文优先。 */
  .layout-home .content{order:1}
  .layout-home .aside{order:2}
  .layout-home .rail{order:3}
  .layout-post .content{order:1}
  .layout-post .aside{order:2}
  .layout-post .rail{order:3}
  .aside,.rail{
    grid-column:1/-1;
    position:static;
  }
  /* 侧栏不再吸顶。目录树给一个上限并保留内部滚动，否则十来个来源目录
     的整棵树会占满数屏，把正文压到最底下。 */
  .aside{max-height:52vh;overflow-y:auto;margin-top:1rem}
  .rail{max-height:none;overflow:visible;margin-top:1rem}
  .aside>.panel,.rail>.panel{position:static}
  .post{padding:1.5rem 1.25rem 2.5rem}
  .topbar-inner{padding:.45rem .9rem .5rem}
  /* 首页顶栏在窄屏只剩一行：品牌 + 顶栏入口 + 「最近更新」塞不下。
     与阅读页隐藏整个顶栏是同一条判断——「你在哪」不如「能去哪」重要。
     差别在于首页顶栏同时承载品牌与入口，所以只收掉面包屑这一格，而不是整条收掉。 */
  body.is-home .crumb{display:none}

  /* ── 首页：七格仪表盘让位给一行状态条 ────────────────────────────── */
  /* 七格里「标签 0」是一个没有信息的格子；「来源目录」「篇均字数」「访问次数」
     是博主视角的读数。读者真正要的只有三个：有多少可读、有多厚、连得多密。
     而这三个数本来就在 .brand-sub 里，此前被 display:none 藏了起来。
     所以这里不是新增组件，是把它放出来，把七格收回给桌面端。 */
  body.is-home .board{display:none}
  body.is-home .brand-sub{
    display:block;margin-top:.05rem;
    font-size:.6875rem;letter-spacing:.01em;line-height:1.35;
    overflow:hidden;text-overflow:ellipsis;
  }
  body.is-home .brand-sub .bs-wide{display:none}
  body.is-home .brand-sub .bs-compact{display:inline}

  /* ── 首页：卡片元信息降噪 ────────────────────────────────────────── */
  /* 窄屏一行放不下「日期／字数／出链 16 · 入链 14／目录」四段，实测已挤到换行边缘。
     只留读者真会用到的三段；出链数对读者没有意义——想知道关联，点进文章有完整局部图谱。
     顺序用 order 重排，DOM 顺序不动，桌面端的排列因此保持原样。 */
  .list .item .m-link{display:none}
  .list .item .m-cat{
    order:1;padding:.1rem .42rem;border-radius:.35rem;
    background:color-mix(in srgb,var(--muted) 60%,transparent);
  }
  .list .item .m-words{order:2}
  .list .item .m-date{order:3}
  .list .item .item-meta{gap:.55rem;margin-top:.4rem}

  /* ── 首页：长列表为什么**不用** content-visibility ─────────────────── */
  /* 试过 content-visibility:auto 配 contain-intrinsic-size:auto 131px，实测结果：
     加载时 scrollHeight=24782，滚过列表后收缩到 21215 —— 视口外的卡片按 131px 估算，
     真实高度 134px，146 张的误差攒成 3567px，读者眼前的滚动条会缩水 17%。
     它换来的只是跳过视口外卡片的绘制，而首屏成本在 396 KB 的解析与样式计算上，不在这里。
     加上 Safari 18 才支持，iOS 17 及以下本来就没有任何收益。
     所以不做：一个让滚动条长度说谎的优化，比它省下的那点绘制更贵。 */
  /* ── 首页：顶栏入口的触控区 ──────────────────────────────────────── */
  /* 实测三个入口的可点高度只有 32px，低于 40px 的舒适下限，而它们又是窄屏上仅有的
     跨页导航。撑开内边距，代价是顶栏高约 8px。
     选择器要带一个 body 才压得住基础规则 .topnav a —— 那条在文件更靠后，
     同特异性时由它胜出，这里不加限定就完全不生效（第一次改正是这样落空的）。 */
  body .topnav a,body .topnav-ask{padding:.55rem .6rem}

  /* ── 底部五点胶囊（首页与文章页共用）──────────────────────────────── */
  /* 位置贴底居中，留一个安全区的距离。
     形态：一条药丸容器 + 一个滑块。滑块就是「五段式开关」里那块东西 ——
     它停在哪，说明刚才动了哪一格；位置本身是反馈，不需要再给选中项加一套样式。
     静止时图标 .58，指到或按下转为完全不透明并轻微放大。
     尺寸：按钮 38px、图标 21px。比 34/20 大一档 —— 34px 在 390 宽里放得下，
     但相邻两键的命中区正好贴在一起，手指点在缝上会点错；38 之后每个键有 3px 余量。 */
  .dock{
    position:fixed;left:50%;transform:translateX(-50%);
    bottom:calc(1.05rem + env(safe-area-inset-bottom,0px));
    /* 59 = 与阅读页的边缘书签同级，压在遮罩（57）与抽屉（58）之上。
       抽屉打开时那一格必须还能再点一次把它关回去。 */
    z-index:59;display:flex;align-items:center;gap:0;
    padding:5px;border-radius:999px;
    border:1px solid var(--border);
    /* 82% 而不是更淡：半透明到能看见底下的卡片文字时，图标会和摘要叠在一起，
       读起来是一次印刷事故而不是一个控件。磨砂只负责质感，不负责透读。 */
    background:color-mix(in srgb,var(--card) 82%,transparent);
    -webkit-backdrop-filter:blur(18px) saturate(1.5);
    backdrop-filter:blur(18px) saturate(1.5);
    box-shadow:0 6px 24px rgba(0,0,0,.10),inset 0 1px 0 rgba(255,255,255,.55);
    /* 自成合成层：遮罩的 backdrop-filter 在 WebKit 上会把同级的 fixed 元素卷进合成组，
       药丸的边框因此跟着糊掉。阅读页抽屉用的是同一处处理。 */
    isolation:isolate;
    /* --slot 由脚本按「点了第几个键」写成整数，滑块据此平移。
       用变量而不是给每个键各写一条 transform：键的数量还会变（文章页那套与首页不同），
       而滑块永远只有一块。 */
    --slot:0;
    --slot-w:38px;
    /* 下滚让位：往下读文章时它退到屏幕外，手指往上带或回到顶部时再出来。
       过渡只覆盖 translateY，left:50% 的 translateX 必须原样带上，
       否则一移动就会横向跳到屏幕左边缘。 */
    transition:transform .32s cubic-bezier(.22,1,.36,1),opacity .24s ease;
  }
  /* 隐藏态只由 blogDockAwayJS 按滚动方向切换，没有任何定时器。
     pointer-events:none 一并去掉：藏起来的控件不该还能被点中。

     2026-12-09：状态类从胶囊自己的 .is-away 改为 body 上的 .dock-hidden。
     滚动的方向是页面级事实，胶囊只是它的一个读者；挂在自己身上意味着第二个控件
     （进度环、图谱钮）要各自再判断一次方向，而两个判断早晚会不一致。
     2.5rem 而不是 1.6rem：胶囊下方还有安全区，1.6rem 在某些机型上会露出一条边。 */
  body.dock-hidden .dock{
    transform:translateX(-50%) translateY(calc(100% + 2.5rem));
    opacity:0;pointer-events:none;
  }
  @media (prefers-reduced-motion:reduce){
    body.dock-hidden .dock{transition:opacity .12s linear}
  }
  .dock-thumb{
    position:absolute;top:5px;left:5px;
    width:var(--slot-w);height:var(--slot-w);border-radius:50%;
    background:color-mix(in srgb,var(--foreground) 8%,transparent);
    border:1px solid var(--border);
    transform:translateX(calc(var(--slot) * var(--slot-w)));
    /* 带一点点回弹：滑到位时越过几个像素再回来，读起来是「拨到档位」而不是「数值变化」。 */
    transition:transform .3s cubic-bezier(.34,1.4,.44,1);
  }
  .dock-b{
    position:relative;z-index:1;
    display:inline-flex;align-items:center;justify-content:center;
    /* 不参与压缩：容器变窄时图标应被裁掉，而不是被挤扁。 */
    flex:0 0 auto;
    width:var(--slot-w);height:var(--slot-w);padding:0;
    border:0;border-radius:50%;background:transparent;
    color:var(--foreground);cursor:pointer;opacity:.58;
    -webkit-appearance:none;appearance:none;
    transition:opacity .2s ease,transform .26s cubic-bezier(.22,1,.36,1);
  }
  .dock-b svg{width:21px;height:21px;display:block}
  .dock-b:hover,.dock-b:focus-visible{opacity:.9;transform:scale(1.06)}
  .dock-b:active{opacity:1;transform:scale(.94)}
  .dock-b:focus-visible{outline:2px solid var(--primary);outline-offset:2px}
  /* 某一格正处于打开状态时，它的图标与滑块同为全亮。 */
  .dock-b[aria-expanded="true"]{opacity:1}

  /* 滑块同时是「球」：图标底下那一圈圈荡开的波纹，就是 loading-42 那段。
     只动 box-shadow，不碰 transform —— 滑块的 transform 正在负责槽位位移，
     动画若也写 transform 会把它整个覆盖掉，滑块就再也不动了。
     波纹只在某个键真正起作用时才启（脚本加 .is-live）：
     常驻波纹等于整条胶囊一直在动，反而看不出哪一格是新的。 */
  /* 播一次就停：2 秒。
     之前是 infinite，整条胶囊一直在荡，既看不出哪一格是刚点的，也一直在耗合成。
     用户要求「只在新位置更新后播放 2 秒」。 */
  .dock-thumb.is-live{
    box-shadow:0 0 0 0 color-mix(in srgb,var(--primary) 40%,transparent);
    animation:dockRipple 1s cubic-bezier(.22,1,.36,1) 2;
  }
  .dock-thumb.is-live::before,
  .dock-thumb.is-live::after{
    content:"";position:absolute;inset:0;border-radius:inherit;
    box-shadow:0 0 0 0 color-mix(in srgb,var(--primary) 40%,transparent);
    animation:dockRipple 1s cubic-bezier(.22,1,.36,1) 2;
  }
  .dock-thumb.is-live::before{animation-delay:-.63s}
  .dock-thumb.is-live::after{animation-delay:-1.27s}
  @keyframes dockRipple{
    /* 扩散半径 14px 而不是 24px：24px 已经漫到相邻两格上，
       看起来像是"整条在发光"而不是"这一格被选中"。 */
    0%{box-shadow:0 0 0 0 color-mix(in srgb,var(--primary) 40%,transparent)}
    72%{box-shadow:0 0 0 14px transparent}
    100%{box-shadow:0 0 0 0 transparent}
  }

  /* 跨页进来时，胶囊把自己重组一次。
     三个页面共用两个锚点位置的键（漫游在正中、问道在最右），但中间两格换人；
     没有这一下的话，读者会觉得"底部那条东西被换掉了"而不是"换了两格"。

     顺序变化用「滑块带路」而不是「逐格淡入」：
     滑块从最左弹到自己的槽位，键在它经过时依次亮起，视线跟着走一遍就记住了新顺序。
     所以延迟按 data-i 递增（路径顺序），而不是按距离乱序 —— 前者可预期，后者像随机闪。
     动画结束由脚本把 class 摘掉，否则 both 会把 opacity 锁死，hover 就亮不起来。 */
  /* 跨页时胶囊先收成一枚圆，再展开成完整的条 —— 与 loading-247 同一个意思：
     宽度从 1 个槽位变到全长，圆角始终是 999px。
     --dock-w 由脚本测量后写入；写死任何一个宽度都不行，因为三个页面的槽位数不同
     （首页/阅读页 5 格、页面笔记 3 格），终点必须跟着实际槽位数走。

     溢出裁切只在动画期间打开：常开会把选中波纹（扩散 14px）一起切掉。 */
  .dock.is-in{
    overflow:hidden;
    animation:dockMorph .66s cubic-bezier(.22,1,.36,1) both;
  }
  .dock.is-in .dock-b{animation:dockIn .34s ease both}
  .dock.is-in .dock-b[data-i="1"]{animation-delay:40ms}
  .dock.is-in .dock-b[data-i="2"]{animation-delay:80ms}
  .dock.is-in .dock-b[data-i="3"]{animation-delay:120ms}
  .dock.is-in .dock-b[data-i="4"]{animation-delay:160ms}

  @keyframes dockMorph{
    0%{width:calc(var(--slot-w) + 10px)}
    58%{width:calc(var(--dock-w, 202px) * 1.04)}
    100%{width:var(--dock-w, 202px)}
  }
  /* 只淡入，不带位移与缩放：图标由容器「展开」这个动作带出来，
     再各自上浮一次会变成两套动作打架。 */
  @keyframes dockIn{
    from{opacity:0}
    to{opacity:.58}
  }

  /* .layout-home 自己只有 z-index:1，而顶栏是 30 —— 抽屉的 58 只在那块层叠上下文里有效，
     整块仍是 1，于是顶栏会盖住抽屉顶部那一截。打开抽屉时把整块抬到顶栏之上。 */
  body.drawer-nav .layout-home,
  body.drawer-live .layout-home{z-index:40}
  /* 首页的抽屉共用同一条右栏容器：打开时只留那一条在里面。
     这样每个模块的内容在服务端只渲染一次，DOM 不需要复制。 */
  body.drawer-live .layout-home .rail>.panel:not(.act){display:none}

  /* 首页窄屏的问答入口在这条 dock 上，原本的悬浮钮退场。 */
  body.is-home .ask-fab{display:none}
  /* 阅读页的图谱与问答入口也都搬到底部胶囊上了，顶部那两颗退场。
     注意：这只是把重复的入口藏起来，不是把功能藏起来 ——
     胶囊里那两格仍在调它们原来的逻辑（图谱直接点这个按钮，问答走 data-ask-open）。
     display:none 的元素照样能被 .click() 派发事件，这正是图谱那一格能用的原因。 */
  body.is-post .graph-fab,
  body.is-post .ask-fab{display:none}
  /* 页面笔记同样把问答搬进胶囊，顶部那颗圆钮退场；底部留白一并加够。 */
  body.is-page .ask-fab{display:none}

  /* 问道与底部抽屉（本页目录 / 全局目录 / 首页动态）打开时，底部胶囊整条退场：
     它在抽屉打开期间不仅无用，还会压住目录抽屉下半部的条目（实测 390px 遮挡第 6/7 节）；
     关闭抽屉可通过遮罩点击、拖拉顶部抓手、点选条目或 Esc 完成。 */
  html.ask-open .dock,
  body.drawer-toc .dock,
  body.drawer-nav .dock,
  body.drawer-live .dock{
    opacity:0;pointer-events:none;
    transform:translateX(-50%) translateY(140%);
    transition:opacity .2s ease,transform .32s cubic-bezier(.4,0,.9,.4);
  }
  body.is-page .layout.layout-page{padding-bottom:5.5rem}
  /* 阅读页底部同样常驻一条：正文最后一行不该被它压住。
     必须写成 .layout.layout-post 才压得住 —— 文件后面那条把 padding 设成 3rem 的规则
     与本条同特异性、且更靠后，只写 body.is-post .layout-post 会被它整条盖掉
     （实测仍是 48px，两次）。 */
  body.is-post .layout.layout-post{padding-bottom:5.5rem}
  /* 热门与活跃：高度跟着内容走，这是它们在底部 sheet 里唯一的特殊之处。
     旧版这里还叠了一层「右侧浮出卡片」的几何（top:1rem / bottom:auto / 左圆右方），
     那是为右滑抽屉写的；换成自下而上之后，那层覆盖会把板子钉在屏幕顶部（实测 top=16px）。
     现在只保留一句：高度自动。
     drawer-hold-* 也随之失去意义 —— 收起时高度本来就是 auto，不会出现
     「内容一点点、却先膨胀到整屏再滑走」的老毛病。 */
  body.drawer-live .layout-home .rail{
    height:auto;
    max-height:92dvh;
  }
  body.drawer-hold-live .layout-home .rail>.panel:not(.act){display:none}
  /* 底部常驻一条，列表最后一项不该被它压住。 */
  body.is-home .layout{padding-bottom:5.5rem}
}
/* ── 错误页（404 / 未公开 / 站点关闭 / 渲染失败）────────────────────── */
/* 与首页、文章页共用 .shell / .topbar / .footer 骨架；居中卡片，复用既有令牌与动效语汇。 */
.errwrap{flex:1;display:flex;align-items:center;justify-content:center;padding:3rem 1.5rem 4rem}
.errcard{max-width:34rem;width:100%;text-align:center;padding:2.6rem 2rem 2.2rem}
.errcode{font-size:.6875rem;font-weight:700;letter-spacing:.14em;text-transform:uppercase;color:var(--muted-foreground)}
.errtitle{font-size:1.375rem;font-weight:700;letter-spacing:-.015em;line-height:1.4;margin:.85rem 0 .6rem}
.errmsg{font-size:.9375rem;line-height:1.75;color:var(--muted-foreground);margin:0;
  color:color-mix(in srgb,var(--foreground) 72%,transparent)}
.errhints{list-style:none;margin:1.3rem 0 0;padding:0;display:flex;flex-direction:column;gap:.45rem;text-align:left}
.errhints li{position:relative;padding-left:1.05rem;font-size:.8125rem;line-height:1.7;color:var(--muted-foreground)}
.errhints li::before{content:"";position:absolute;left:.3rem;top:.72em;width:4px;height:4px;border-radius:50%;background:var(--c4)}
.erracts{margin-top:1.7rem;display:flex;gap:.6rem;justify-content:center;flex-wrap:wrap}
.errbtn{display:inline-flex;align-items:center;gap:.4rem;padding:.5rem .95rem;border:1px solid var(--border);
  border-radius:.5rem;background:var(--card);color:var(--foreground);font-size:.8125rem;font-weight:600;
  transition:border-color .18s ease,background .18s ease,transform .18s ease}
.errbtn:hover{border-color:color-mix(in srgb,var(--primary) 45%,var(--border));background:var(--accent);transform:translateY(-1px)}
.errbtn:active{transform:scale(.97)}
@media (max-width:860px){
  .errwrap{padding:2rem 1rem 3rem}
  .errcard{padding:2rem 1.25rem 1.8rem}
  .errtitle{font-size:1.25rem}
}
@media print{.errwrap{padding:0;display:block}}
@media (prefers-reduced-motion:reduce){.errbtn{transition:none}.errbtn:hover{transform:none}}

/* ── Callouts / Admonitions（服务端渲染，无 JS 依赖）────────────────── */
/* 色系刻意只有四族：中性（note）、提示（tip）、警示（warn）、危险（danger）。
   博客调色板是暖灰加少量强调色，每多一种色相都会让页面显得更廉价。 */
.callout{--callout-bg:color-mix(in srgb,var(--muted) 30%,transparent);
  margin:1.1rem 0;border:1px solid var(--border);border-radius:.75rem;overflow:hidden;
  background:var(--callout-bg)}
/* 卡片里的表格滚动阴影必须用卡片自己的底色。

   默认阴影从 var(--card) 渐隐到透明，那是正文卡片的底；把同一张表放进 callout，
   底色变成了一个半透明叠色，阴影于是比周围更亮/更暗，看起来像一条脏边。
   用 --callout-bg 把两者绑在一起：卡片底色改了，阴影自动跟着改，不会再走散。

   A table's scroll shadow inside a callout has to fade out of the callout's own background.
   The default fades out of var(--card), which is the article card's colour: inside a callout the
   surface is an overlay, so the shadow reads as a dirty edge. Binding both to
   --callout-bg means a change to either one carries the other along. */
.callout .table-wrap-outer::before{
  background:linear-gradient(90deg,var(--callout-bg),transparent);
}
.callout .table-wrap-outer::after{
  background:linear-gradient(270deg,var(--callout-bg),transparent);
}
.callout-head{display:flex;align-items:baseline;gap:.5rem;padding:.6rem .85rem;
  border-bottom:1px solid var(--border);background:color-mix(in srgb,var(--muted) 45%,transparent)}
.callout-ico{display:inline-flex;align-items:center;justify-content:center;width:1.05rem;height:1.05rem;
  flex:0 0 1.05rem;border-radius:50%;font-size:.6875rem;font-weight:700;line-height:1;
  background:color-mix(in srgb,var(--primary) 14%,transparent);color:var(--primary)}
.callout-title{font-size:.8125rem;font-weight:700;letter-spacing:.01em;color:var(--foreground)}
.callout-body{padding:.15rem .85rem .5rem}
.callout-body>:first-child{margin-top:.6rem}
.callout-body>:last-child{margin-bottom:.6rem}
.callout-body details{margin:.5rem 0}
.callout-body summary{font-size:.8125rem;font-weight:600;cursor:pointer;padding:.2rem 0}
.callout-body summary::marker{color:var(--c4)}
/* 色系：只改图标与头部左侧的强调条，不改正文颜色——正文始终是正文。 */
.callout-tip .callout-ico{background:color-mix(in srgb,var(--primary) 18%,transparent)}
.callout-warn{border-color:color-mix(in srgb,#c2503f 22%,var(--border))}
.callout-warn .callout-head{background:color-mix(in srgb,#c2503f 7%,transparent);
  border-bottom-color:color-mix(in srgb,#c2503f 18%,var(--border))}
.callout-warn .callout-ico{background:color-mix(in srgb,#c2503f 16%,transparent);color:#c2503f}
.callout-danger{border-color:color-mix(in srgb,#c2503f 34%,var(--border))}
.callout-danger .callout-head{background:color-mix(in srgb,#c2503f 12%,transparent);
  border-bottom-color:color-mix(in srgb,#c2503f 26%,var(--border))}
.callout-danger .callout-ico{background:#c2503f;color:#fff}
.callout-quote .callout-body>:first-child{font-style:italic}
/* 高亮 ==text==：唯一允许使用黄色的位置，且只作为文本底色，不参与界面配色。 */
.post-body mark{background:color-mix(in srgb,#f5d76e 55%,transparent);color:inherit;
  padding:.05em .15em;border-radius:.2rem}
/* 脚注（goldmark extension.Footnote 的产物） */
.post-body .footnotes{margin-top:2.2rem;padding-top:1.1rem;border-top:1px solid var(--border);
  font-size:.8125rem;color:var(--muted-foreground)}
.post-body .footnotes hr{display:none}
.post-body .footnotes ol{padding-left:1.2rem}
.post-body .footnotes li{margin:.3rem 0;line-height:1.7}
.post-body sup a{text-decoration:none;font-weight:600}
@media (max-width:860px){.callout-body{padding-left:.7rem;padding-right:.7rem}}
@media print{.callout{break-inside:avoid}}

/* ── 数学公式（LaTeX 源码 + 自托管 KaTeX 排版）──────────────────────── */
/* 服务端不排版公式（Go 生态没有生产级 TeX→HTML 渲染器），只保留源码并加标记。
   文章页仅在出现 .math-* 时加载 KaTeX；无 JS 时下面的样式让 LaTeX 源码本身可读。 */
.math-block{margin:1.1rem 0;padding:.9rem 1.05rem;border:1px solid var(--border);border-radius:.75rem;
  background:color-mix(in srgb,var(--muted) 30%,transparent);overflow-x:auto;
  font-family:ui-monospace,SFMono-Regular,Menlo,Monaco,Consolas,monospace;
  font-size:.875rem;line-height:1.7;text-align:center;color:var(--foreground)}
.math-inline{padding:.05em .2em;border-radius:.25rem;
  background:color-mix(in srgb,var(--muted) 45%,transparent);
  font-family:ui-monospace,SFMono-Regular,Menlo,Monaco,Consolas,monospace;
  font-size:.9375em;color:var(--foreground)}
/* KaTeX 接管后，去掉源码态的底色与等宽字体。 */
.katex{color:var(--foreground)}
.katex-display{margin:.9rem 0;overflow-x:auto;overflow-y:hidden}
.math-block:has(.katex){padding:0;border:0;background:none;font-family:inherit;text-align:center}
.math-inline:has(.katex){padding:0;background:none;font-family:inherit}
/* MathJax 规则保留：旧缓存页仍可能引用它，删除也不会让排版更好。 */
mjx-container{overflow-x:auto;overflow-y:hidden;max-width:100%}
mjx-container[display="true"]{margin:.9rem 0}
.math-block:has(mjx-container){padding:0;border:0;background:none;text-align:center}
.math-inline:has(mjx-container){padding:0;background:none}
@media print{.math-block{break-inside:avoid}}

/* ── 笔记嵌入（Obsidian 的嵌入语法）────────────────────────────────── */
/* 复用 callout 的视觉语言，但用虚线边框与略小的字号表示「这是引用来的内容」。
   只有已发布的笔记可被嵌入；未发布目标在服务端就降级为纯文本，不会到达这里。 */
.callout[data-callout="note"] .callout-body .callout{border-style:dashed}
.callout-body>.callout{margin:.7rem 0}
.callout-body .callout-body{font-size:.9375rem}
@media print{.callout{break-inside:avoid}}

/* ── 文章内知识图谱（收起 / 展开两态）─────────────────────────────────── */
/* 停靠方式已改:此前图谱是正文旁边的第二列(grid 的 21.5rem),为给它腾位置而压窄每一段——
   读者是来读文章的,这张图却在每一行上收他们的宽度。现在它脱离文档流,正文保持图谱出现之前的宽度。

   开合动效逐条复刻提问面板（见本文件 知识库问答 区块的 .ask-fab/.ask-panel/.ask-backdrop）:
   同一页面上两个浮动面板若用两套动效语言,读者会把差异读成故障,而不是风格。 */
/* 右下角有两个浮动入口:提问与图谱。实测它们位置完全重合,提问的按钮盖住了图谱的,
   于是图谱入口点不到。
   参考实现用 .floating-actions 的 column-reverse 把右下角按钮堆成一列;
   这里不引入新容器(避免改动已验证的提问布局),而是让图谱这一层落到提问之上 ——
   提问按钮高度约 49px 加上 1.5rem 的下边距,再留一点间隙。 */
#graph-root{--gr-z:41}
.graph-fab{
  position:fixed;
  right:1.5rem;
  bottom:1.25rem;z-index:var(--gr-z);
  display:inline-flex;align-items:center;gap:.5rem;
  padding:.7rem 1.05rem .7rem .85rem;
  border:1px solid var(--border);border-radius:999px;
  background:color-mix(in srgb,var(--card) 88%,transparent);
  backdrop-filter:blur(12px);-webkit-backdrop-filter:blur(12px);
  box-shadow:var(--shadow-md,0 8px 30px rgba(0,0,0,.12));
  color:var(--foreground);font:inherit;font-size:.875rem;font-weight:600;
  cursor:pointer;
  transition:transform .22s cubic-bezier(.22,1,.36,1),box-shadow .22s ease,background .22s ease;
}
.graph-fab:hover{transform:translateY(-2px);background:var(--card);box-shadow:0 14px 40px rgba(0,0,0,.16)}
.graph-fab:active{transform:translateY(0) scale(.97)}
.graph-fab-ico{display:inline-flex;width:1.15rem;height:1.15rem;color:var(--graph-main)}
.graph-fab-ico svg{width:100%;height:100%}
#graph-root.gr-on .graph-fab{opacity:0;pointer-events:none;transform:scale(.9) translateY(6px)}

.graph-backdrop{
  position:fixed;inset:0;z-index:calc(var(--gr-z) - 1);
  /* 22% → 34%。磨砂在部分移动端 webview 上会失效（尤其键盘弹出后），
     那时仅靠 blur 就等于没有遮罩，读者会看到正文穿透面板边缘。
     加深底色让「被压下去」这件事即使 blur 不生效也成立。 */
  background:color-mix(in srgb,var(--foreground) 34%,transparent);
  backdrop-filter:blur(2px);-webkit-backdrop-filter:blur(2px);
  /* 强制独立合成层：键盘弹出改变视口时，不提升的 fixed 元素常常保留旧的
     位图缓存，于是底部一条没有模糊。translateZ(0) 让 webview 重新合成。 */
  transform:translateZ(0);will-change:opacity;
  opacity:0;transition:opacity .24s ease;
}
#graph-root.gr-in .graph-backdrop{opacity:1}

.graph-panel{
  position:fixed;z-index:var(--gr-z);
  right:1.25rem;bottom:1.25rem;
  width:24rem;max-width:calc(100vw - 2.5rem);
  display:flex;flex-direction:column;
  border:1px solid var(--border);border-radius:1.15rem;
  background:var(--card);box-shadow:0 24px 70px rgba(0,0,0,.22);
  padding:.7rem;
  opacity:0;transform:translateY(16px) scale(.975);transform-origin:100% 100%;
  transition:opacity .34s ease,transform .44s cubic-bezier(.22,1,.36,1);
}
#graph-root.gr-in .graph-panel{opacity:1;transform:none}
/* [hidden] 的 display:none 会被上面 .graph-panel 的 display:flex 盖掉。
   少了这一条,面板收起后仍以 opacity:0 占据右下角并参与命中测试。
   提问面板踩过同一个坑,见其注释。 */
.graph-panel[hidden],.graph-backdrop[hidden]{display:none}

/* 服务端静态 SVG 的容器边框（无 JavaScript 时的降级外观）。 */
.graphcard{border:1px solid var(--border);border-radius:.75rem;background:var(--card);
  padding:.6rem;overflow:hidden}
.graphcard .graph-wrap{border:0;border-radius:.5rem;background:color-mix(in srgb,var(--background) 96%,var(--muted))}
/* 交互画布:客户端力模拟绘制的那张图。给出固定高度,使卡片在模拟收敛过程中不跳动 ——
   尺寸由布局决定的图形会在稳定过程中不断改变高度,那看起来像页面在抖。 */
#graph-canvas{height:18rem}
#graph-canvas .graph-svg{display:block;width:100%;height:100%;touch-action:none}
/* Canvas 渲染（触控设备）。盒子规则与 .graph-svg 逐条对齐：引擎在手机上换成 2D canvas、
   在电脑上继续用 SVG，两个元素的尺寸必须一致，否则同一页在两种设备上会得到两个高度。
   touch-action:none 同样是硬要求——手指在图谱上滑动不该把后面的抽屉一起拖着滚。 */
#graph-canvas .graph-canvas,.graphlayer-host .graph-canvas,.gs-stage .graph-canvas{
  display:block;width:100%;height:100%;touch-action:none;
  user-select:none;-webkit-user-select:none}
/* 角落的「复位视图」。它是 canvas 上唯一的常驻控件：手势能平移、能捏合，但一条走丢的视口
   没有别的路回来。40px 的圆、半透明磨砂，压在右下角——顶部那一条留给回顶按钮与顶栏。
   阴影用带透明度的十六进制（#0000001a），不用 rgba 写法。 */
.graph-reset{
  position:absolute;z-index:3;right:.6rem;bottom:.6rem;
  display:inline-flex;align-items:center;justify-content:center;
  width:40px;height:40px;border-radius:50%;padding:0;
  border:1px solid var(--border);
  background:color-mix(in srgb,var(--card) 72%,transparent);
  -webkit-backdrop-filter:blur(12px) saturate(1.3);backdrop-filter:blur(12px) saturate(1.3);
  box-shadow:0 4px 16px #0000001a;
  color:var(--muted-foreground);cursor:pointer;
  transition:color .16s ease,background-color .16s ease,transform .2s cubic-bezier(.22,1,.36,1)}
.graph-reset:hover,.graph-reset:focus-visible{color:var(--foreground);background:var(--card)}
.graph-reset:active{transform:scale(.94)}
.graph-reset svg{width:15px;height:15px}
/* 40px 的圆不足 44px 的触控下限，热区向外扩 4px 补上。 */
.graph-reset::after{content:"";position:absolute;inset:-4px;border-radius:50%}
@media (prefers-reduced-motion:reduce){.graph-reset{transition:none}}
/* 可拖动的节点给出抓取光标 —— 这是这张图「可交互」唯一的静态提示。 */
.graph-svg .g-node{cursor:grab}
.graph-svg .g-node.is-dragging{cursor:grabbing}
.graph-svg .g-node text{user-select:none}
@media (prefers-reduced-motion:reduce){.graph-svg .g-node{transition:none}}

/* 工具栏改为正常流,位于图表之上。
   它原本是 position:absolute 浮在图上,实测会压住顶部节点的圆点与标签 ——
   参考实现的 #graph-controls 就放在图表上方的标题栏里,不覆盖任何内容。
   半透明白 + 毛玻璃的观感保留。 */
.graphcard-tools{position:relative;z-index:2;margin:0 .1rem .5rem;
  display:flex;align-items:center;gap:.35rem;
  padding:.3rem .5rem .3rem .65rem;border-radius:999px;
  background:color-mix(in srgb,var(--card) 82%,transparent);
  backdrop-filter:blur(10px);-webkit-backdrop-filter:blur(10px);
  border:1px solid var(--border);
  box-shadow:var(--shadow-sm)}
.graphcard-depth{display:flex;align-items:center;gap:.45rem;min-width:0;flex:1}
.graphcard-depth-t{font-size:.75rem;color:var(--muted-foreground);white-space:nowrap}
.graphcard-depth-t b{color:var(--foreground);font-weight:700}
.graphcard-slider{-webkit-appearance:none;appearance:none;flex:1;min-width:3rem;height:4px;
  border-radius:999px;background:color-mix(in srgb,var(--foreground) 18%,transparent);outline:none}
.graphcard-slider::-webkit-slider-thumb{-webkit-appearance:none;width:1.05rem;height:1.05rem;border-radius:50%;
  background:var(--card);border:1.5px solid color-mix(in srgb,var(--foreground) 22%,transparent);
  box-shadow:0 1px 3px #00000026;cursor:pointer}
.graphcard-slider::-moz-range-thumb{width:1.05rem;height:1.05rem;border-radius:50%;
  background:var(--card);border:1.5px solid color-mix(in srgb,var(--foreground) 22%,transparent);
  box-shadow:0 1px 3px #00000026;cursor:pointer}
.graphcard-slider:disabled{opacity:.55}
.graphcard-slider:disabled::-webkit-slider-thumb{cursor:default}
.graphcard-acts{display:flex;align-items:center;gap:.15rem}
/* 图标刻意比文字更浅:它们是次要操作,不应与「深度」争夺注意力。 */
.graphcard-icon{display:inline-flex;align-items:center;justify-content:center;width:2rem;height:2rem;
  border:0;border-radius:.5rem;background:transparent;padding:0;cursor:pointer;
  color:color-mix(in srgb,var(--muted-foreground) 78%,transparent);
  transition:background .18s ease,color .18s ease}
.graphcard-icon svg{width:1rem;height:1rem}
.graphcard-icon:hover{background:var(--accent);color:var(--foreground)}
/* 按下反馈只改底色，不再缩。
   原来这里是 transform:scale(.94)：按下瞬间按钮自己缩小，指针若靠近边缘，
   抬起时就落在缩小后的区域之外，浏览器判定这不是一次 click，于是「按下去有动效、功能没反应」。
   25×25 的点击区让这件事很容易发生。现在把点击区放到 32×32，
   并且按下只换底色 —— 命中区域在整个按压过程中保持不变。 */
.graphcard-icon:active{background:color-mix(in srgb,var(--accent) 70%,var(--foreground) 12%)}

/* ── 图谱配色 ──────────────────────────────────────────────────────────
   直接用参考图实测的色值,不再映射到博客的 --c3/--c4。

   为什么放弃映射:映射后节点与博客底色同色系(都是暖灰),图谱整体糊成一片,
   失去了参考图那种「浅底 + 中灰节点 + 一条深绿」的清爽对比。参考图是冷灰,
   与博客的暖灰并置时本来就该分开看 —— 图谱是一个内嵌的可视化组件,不是正文的一部分。

   实测色值:节点 #999999 实心 / 高亮 #4b7a43 / 标签 #8e8e90。
   连线原图为 1px #d3d3d3,在近白背景上过淡(读者几乎看不见图的结构),
   故加粗到 1.8px 并提到 #c2c2c2 —— 保留冷灰性质,只补足对比。 */
/* 图谱配色只在上面的 :root + 基础规则里定义一次。这一段曾经把同样的颜色又写了一遍，
   于是同一份真相有两个副本，其中一份还漏掉了不透明度重置 —— 线因此一直是半透明的。
   现在这里只保留无法由变量表达的两项：标签字重与停靠卡片的说明文字。 */
.graphcard .g-node.focus text,.graphlayer .g-node.focus text{font-weight:600;fill:var(--foreground)}
.graphcard .graph-note{font-size:.75rem;color:var(--graph-label);margin:.55rem .25rem .1rem;line-height:1.6}

/* 深色模式:参考实现没有深色版本,以下色值由本主题自定,原则与浅色一致 ——
   节点中灰、连线略淡于节点、高亮仍是绿。只覆盖变量,规则本身不重复。 */
@media (prefers-color-scheme:dark){
  :root{
    --graph-main:#7aa870;
    --graph-muted:#8c8c8c;
    --graph-label:#9a9a9a;
  }
  /* 边色由脚本写在内联 style 上，但值是一枚 var() 引用，暗色值由上面三条轨道的
     --graph-edge 提供；这里只改节点与标签的变量。 */
}

@media (max-width:1180px){
  /* 中窄屏:停靠卡片会让正文可读区太窄,因此改为可拖动的右下角小尺寸,
     而不是把它塞回文档流——一旦回到流里,文字就又要为它让宽度。 */
  .graph-panel{width:19rem}
  .graph-fab{right:.9rem;bottom:.9rem}
}
@media (max-width:860px){
  /* 移动端:整个停靠卡片消失。在手机上把这张图塞进浮动面板比直接滑过去更糟,
     而且它会长期盖住正文——这正是本轮要解决的问题本身。 */
  #graph-root{display:none}
}
@media print{#graph-root{display:none}}

/* ── 图谱全屏浮层 ──────────────────────────────────────────────────── */
/* 这段原先整套包在 min-width:861px 里,理由是「窄屏上不要浮层」。
   后果是:窄屏点「放大」或「全屏」时,层在 DOM 里确实打开了(layer.hidden 变成 false),
   但它拿不到任何定位与外观,于是以普通块级元素的身份落到文档末尾 ——
   读者眼前没有任何变化,控件看起来像坏了。
   浮层与宽度无关,它要的是「盖住视口的一张卡片」。尺寸差异用 clamp 表达,
   而不是用媒体查询把整块规则复制一份或者整块关掉。 */
.graphlayer{position:fixed;inset:0;z-index:44;display:flex;align-items:center;justify-content:center;
  padding:clamp(.5rem,4vmin,2.5rem);
  /* 背景毛玻璃:后面的页面内容被虚化而不是被遮死,读者仍知道自己在哪一页。 */
  background:color-mix(in srgb,var(--background) 62%,transparent);
  backdrop-filter:blur(14px) saturate(120%);
  -webkit-backdrop-filter:blur(14px) saturate(120%)}
.graphlayer[hidden]{display:none}
.graphlayer-panel{width:min(96vw,80rem);max-height:92vh;display:flex;flex-direction:column;
  border:1px solid var(--border);border-radius:1rem;background:var(--card);overflow:hidden;
  box-shadow:0 24px 64px -12px #00000040,0 4px 16px -4px #00000026;
  transform:scale(.94);opacity:0}
/* 平滑放大:从 .94 到 1,配合居中定位,视觉上像是卡片长大而不是新页面弹出。 */
.graphlayer.is-in .graphlayer-panel{transform:scale(1);opacity:1;
  transition:transform .34s cubic-bezier(.22,1,.36,1),opacity .22s ease}
.graphlayer-head{display:flex;align-items:center;justify-content:space-between;gap:1rem;
  padding:.85rem 1.1rem;border-bottom:1px solid var(--border)}
.graphlayer-title{font-size:.875rem;font-weight:700;color:var(--foreground)}
.graphlayer-close{display:inline-flex;align-items:center;justify-content:center;width:1.9rem;height:1.9rem;
  border:0;border-radius:.55rem;background:transparent;padding:0;cursor:pointer;color:var(--muted-foreground);
  transition:background .18s ease,color .18s ease}
.graphlayer-close svg{width:1.05rem;height:1.05rem}
.graphlayer-close:hover{background:var(--accent);color:var(--foreground)}
.graphlayer-body{flex:1;min-height:0;overflow:auto;padding:.9rem 1.1rem 1.1rem}
/* 浮层内的图形容器需要确定高度。
   它此前只靠内联 style 的 100%，而父级是 flex:1;min-height:0，
   百分比高度在高度未定的 flex 子项里算出来是 0 —— 于是挂载时的尺寸守卫判定为「太小」并直接放弃，
   浮层里什么也没画（实测 nodes=0）。
   给出 min-height 使容器有可测量的高度，与卡片内固定 18rem 的做法一致。 */
.graphlayer-host{width:100%;height:100%;min-height:24rem}
.graphlayer-host .graph-svg{display:block;width:100%;height:100%;touch-action:none}
.graphlayer-body .graph-frag{height:100%}
.graphlayer-body svg{width:100%;height:auto;max-height:74vh}
.graphlayer-loading,.graphlayer-error{padding:3rem 0;text-align:center;
  font-size:.875rem;color:var(--muted-foreground)}
/* 全屏浮层内标签略大:那里的画布是视口尺寸,10.5px 会显得很小。 */
.graphlayer .g-node text{font-size:11.5px}
/* 工具条在小屏上保留 —— 见文件末尾「移动端阅读布局」里的说明。
   这里原有一条 .graphcard-tools{display:none},理由是「桌面端专用控件在小屏上消失」;
   但深度滑条与全屏在窄屏上比在桌面上更有用,那条判断不成立。 */
@media (prefers-reduced-motion:reduce){
  .graphlayer-panel{transform:none;opacity:1}
  .graphlayer.is-in .graphlayer-panel{transition:none}
}
@media print{.graphlayer{display:none}}

/* ── 动态块降级卡片(Mermaid / Dataview / Bases / PlantUML / Canvas)──────── */
/* 服务端无法求值这些格式,但绝不展示原始源码当作内容,也绝不静默删除:
   读者应当知道这里原本有动态内容。中性的虚线边框把它与真实内容区分开。 */
.dynblock{margin:1.1rem 0;border:1px dashed color-mix(in srgb,var(--foreground) 22%,transparent);
  border-radius:.75rem;padding:.85rem 1rem;background:color-mix(in srgb,var(--muted) 22%,transparent)}
.dynblock-head{display:flex;align-items:center;gap:.5rem}
.dynblock-tag{font-size:.75rem;font-weight:700;letter-spacing:.02em;
  color:var(--muted-foreground);text-transform:none}
.dynblock-tag::before{content:"◇";margin-right:.35rem;opacity:.6}
.dynblock-note{margin:.5rem 0 0;font-size:.8125rem;line-height:1.7;color:var(--muted-foreground)}
.dynblock-src{margin:.6rem 0 0}
.dynblock-src summary{font-size:.75rem;color:var(--muted-foreground);cursor:pointer}
.dynblock-src pre{margin:.5rem 0 0;border-radius:.5rem;font-size:.75rem;
  max-height:20rem;overflow:auto;background:var(--muted)}
@media (max-width:860px){.dynblock{padding:.7rem .8rem}}
@media print{.dynblock{break-inside:avoid}}

/* ── PDF 内联(<=20MB)与仅链接(>20MB)────────────────────────────── */
/* 内联对一份小讲义是真实改进:读者留在文章里。但 <embed> 会在页面加载时就取回整个文档,
   因此超过上限时保持仅链接,并说明原因。 */
.pdfembed{margin:1.2rem 0;padding:0;border:1px solid var(--border);border-radius:.75rem;overflow:hidden;
  background:color-mix(in srgb,var(--muted) 25%,transparent)}
.pdfembed embed{display:block;width:100%;height:min(70vh,44rem);border:0}
.pdfembed figcaption{padding:.5rem .85rem;border-top:1px solid var(--border);
  font-size:.75rem;color:var(--muted-foreground)}
.pdfembed figcaption a{color:var(--muted-foreground)}
.pdfembed figcaption a:hover{color:var(--foreground)}
.pdflink{display:inline-flex;align-items:center;gap:.3rem;padding:.25rem .6rem;border-radius:.5rem;
  border:1px solid var(--border);background:color-mix(in srgb,var(--muted) 35%,transparent);
  text-decoration:none;font-size:.875rem}
.pdflink:hover{border-color:color-mix(in srgb,var(--primary) 45%,var(--border))}
.pdfnote{font-size:.75rem;color:var(--muted-foreground);margin-left:.4rem}
@media print{.pdfembed embed{height:auto}}

/* ── 链接悬停预览(桌面端专用)──────────────────────────────────── */
/* 与图谱浮层同一门控:861px 以下不显示,减少动效时不做过渡。
   卡片是附加信息,不是内容 —— 它绝不能挡住它正在解释的那条链接。 */
@media (min-width:861px){
  .lpreview{position:absolute;z-index:42;width:min(22rem,80vw);pointer-events:none;
    padding:.6rem .75rem;border:1px solid var(--border);border-radius:.6rem;background:var(--card);
    box-shadow:0 10px 30px -8px #00000033,0 2px 8px -2px #0000001f;
    transform:translateY(-2px);opacity:0}
  .lpreview[hidden]{display:none}
  .lpreview.is-in{transform:translateY(0);opacity:1;
    transition:transform .18s cubic-bezier(.22,1,.36,1),opacity .14s ease}
  .lpreview-title{font-size:.8125rem;font-weight:600;color:var(--foreground);line-height:1.45}
  .lpreview-path{margin-top:.2rem;font-size:.6875rem;color:var(--muted-foreground);
    white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
}
@media (max-width:860px){.lpreview{display:none}}
@media (prefers-reduced-motion:reduce){.lpreview{transform:none;opacity:1}
  .lpreview.is-in{transition:none}}
@media print{.lpreview{display:none}}

@media print{
  .topbar,.aside,.rail,.footer,.backdrop{display:none}
  .layout{display:block;padding:0}
  .post{box-shadow:none;border:0;padding:0}
}

/* ── 知识库问答（AI 入口）─────────────────────────────────────────────
   配色沿用博客的暖灰令牌，只把主色用在「正在发生」的元素上：悬浮按钮、
   引用编号、引用角标。整体节奏偏慢——出现要能看清，收束要留余韵；
   所有动效都在 prefers-reduced-motion 下退化为静态。 */
#ask-root{
  --ask-r:1.15rem;--ask-z:60;
  /* 提问入口叠在知识图谱入口之上的高度。
     图谱入口是 bottom:1.25rem、高约 2.6rem，再加上 .6rem 的间隙。
     写成一个变量，是因为两个入口必须同时移动：分别改两处数字，早晚会只改一处。 */
  --fab-stack-2:4.6rem;
}
/* 两个浮动入口共处右侧一列,右边缘对齐:提问在右上,图谱在右下。

   它们最初都在右下,位置完全重合,图谱入口因此点不到。
   错开的方向是一上一下分开,而不是把提问搬到页面别的角 ——
   两者共享同一条右边线,视觉上属于同一组控件。

   位置按与 .layout 相同的栅格几何算出,而不是写一个近似的 rem:
     右边缘 = 布局右内边距 + 居中留白
     顶边   = 顶栏高 + 布局上内边距
   实测对照(视口 1440):右侧栏是 x=1208..1416 / y=102;
   写死 1.25rem 与 5.25rem 时按钮落在 1420 / 84 —— 右边缘多出 4px、顶边高出 18px,
   于是它悬在顶栏与右侧栏之间的缝里,与右侧栏并不齐平。 */
.ask-fab{
  position:fixed;
  /* 右下角，叠在知识图谱入口之上。
     它原本在右上角，而那正是右栏卡片的顶边所在——右栏与左栏对齐之后，那个位置会盖住内容。
     浮动入口不该由正文给它腾地方，两个入口同角堆叠则是更小的一处妥协。 */
  right:1.5rem;
  bottom:var(--fab-stack-2,4.6rem);
  z-index:var(--ask-z);
  display:inline-flex;align-items:center;gap:.5rem;
  padding:.7rem 1.05rem .7rem .85rem;
  border:1px solid var(--border);border-radius:999px;
  background:color-mix(in srgb,var(--card) 88%,transparent);
  backdrop-filter:blur(12px);-webkit-backdrop-filter:blur(12px);
  box-shadow:var(--shadow-md,0 8px 30px rgba(0,0,0,.12));
  color:var(--foreground);font:inherit;font-size:.875rem;font-weight:600;
  cursor:pointer;
  transition:transform .22s cubic-bezier(.22,1,.36,1),box-shadow .22s ease,background .22s ease;
}
.ask-fab:hover{transform:translateY(-2px);background:var(--card);
  box-shadow:0 14px 40px rgba(0,0,0,.16)}
.ask-fab:active{transform:translateY(0) scale(.97)}
/* 与底部胶囊同一套让位规则（见 blogDockJS）：下滚退场，上滚或接近顶部回来。
   这里不用剧场的 translateY(140%) —— 它在屏幕上没有底边可退，用同方向的位移加淡出即可。
   已有的 hover/active 也用 transform，所以隐藏态必须比它们更靠后声明。 */
.ask-fab.is-away{
  transform:translateY(calc(100% + 1.4rem));
  opacity:0;pointer-events:none;
  transition:transform .3s cubic-bezier(.22,1,.36,1),opacity .2s ease;
}
/* 图谱入口与问答入口同一角、同一让位规则。两者都是压在正文上的浮钮，
   一个退一个不退会读成「还卡着一个东西没走」。 */
.graph-fab.is-away{
  transform:translateY(calc(100% + 1.4rem));
  opacity:0;pointer-events:none;
  transition:transform .3s cubic-bezier(.22,1,.36,1),opacity .2s ease;
}
.ask-fab-ico{display:inline-flex;width:1.15rem;height:1.15rem;color:var(--primary)}
.ask-fab-ico svg{width:100%;height:100%}
#ask-root.ask-on .ask-fab{opacity:0;pointer-events:none;transform:scale(.9) translateY(6px)}


/* 顶栏里的问答入口（仅移动端主页）。与 .topnav a 同一行的排版，
   但它是按钮——走 JS 打开面板，不是链接。 */
/* 必须逐项对齐 .topnav a：它是 button，会拿到浏览器默认的按钮排版，
   而 font:inherit 继承到的是 body 的 16px/400 —— 与链接的 13px/500 不是一套字。
   截图里「问道」比旁边两个明显大一号，就是这个原因。 */
.topnav-ask{
  margin:0;padding:.3rem .6rem;border:0;border-radius:.5rem;
  background:transparent;color:var(--muted-foreground);cursor:pointer;
  font-family:inherit;font-size:.8125rem;font-weight:500;line-height:inherit;
  letter-spacing:inherit;text-align:inherit;
  -webkit-appearance:none;appearance:none;
  transition:color .16s ease,background-color .16s ease;
}
.topnav-ask:hover{color:var(--foreground);background:color-mix(in srgb,var(--muted) 34%,transparent)}
/* 键盘聚焦时给一圈可见轮廓；鼠标点击本就不会触发 :focus-visible，
   不要写 :focus{outline:none} —— 那会把只有 :focus 概念的环境也一起阉掉。 */
.topnav-ask:focus-visible{outline:2px solid var(--primary);outline-offset:1px;border-radius:.5rem}
/* 入口已经在顶栏里，悬浮圆钮就该退场，否则两个入口同时存在且有一个压着别人 */
html.ask-inline .ask-fab{display:none}

.ask-backdrop{
  position:fixed;inset:0;z-index:calc(var(--ask-z) - 1);
  background:color-mix(in srgb,var(--foreground) 22%,transparent);
  backdrop-filter:blur(2px);-webkit-backdrop-filter:blur(2px);
  opacity:0;transition:opacity .24s ease;
}
#ask-root.ask-in .ask-backdrop{opacity:1}

.ask-panel{
  position:fixed;z-index:var(--ask-z);
  /* 与入口同列同边：面板从按钮所在的那个角张开。
     入口移到右下之后，面板也必须从右下长大，否则它会从头上的某个位置展开，
     与手指点的位置对不上。 */
  right:1.5rem;
  bottom:var(--fab-stack-2,4.6rem);
  width:min(29rem,calc(100vw - 3rem));
  height:min(40rem,calc(100vh - 3rem));
  display:flex;flex-direction:column;
  border:1px solid var(--border);border-radius:var(--ask-r);
  background:var(--card);box-shadow:0 24px 70px rgba(0,0,0,.22);
  overflow:hidden;
  /* 原点在右下：面板从它所属的那个角长大，收起时也回到那里。 */
  opacity:0;transform:translateY(14px) scale(.975);transform-origin:100% 100%;
  transition:opacity .34s ease,transform .44s cubic-bezier(.22,1,.36,1);
}
#ask-root.ask-in .ask-panel{opacity:1;transform:none}

/* hidden 属性只对应浏览器默认样式里的 [hidden]{display:none}，会被上面那条
   .ask-panel 的 display:flex 直接盖掉。少了这一条，面板「关闭」后仍以
   opacity:0 占据右下角并参与命中测试，输入区正好压在悬浮按钮上，
   于是点按钮点到的其实是面板——手机上表现为点不动、点错位置。 */
.ask-panel[hidden],.ask-backdrop[hidden]{display:none}

.ask-head{
  display:flex;align-items:center;gap:.75rem;
  padding:.85rem 1rem;border-bottom:1px solid var(--border);
  background:color-mix(in srgb,var(--muted) 35%,transparent);
  /* 面板是 flex 列，被压矮时默认所有子项一起缩 —— 头尾都是固定内容（标题、输入框），
     缩它们等于把功能挤没。实测键盘弹起时 header 高度归零，整个标题栏消失。
     头尾一律不缩，只让中间的 .ask-body 让出空间。 */
  flex:0 0 auto;
}
.ask-title{display:flex;align-items:center;gap:.5rem;font-size:.9375rem;font-weight:700;min-width:0}
.ask-sub{font-size:.75rem;font-weight:500;color:var(--muted-foreground);white-space:nowrap;
  overflow:hidden;text-overflow:ellipsis}
.ask-dot{width:.5rem;height:.5rem;border-radius:50%;background:var(--primary);flex:0 0 .5rem;
  box-shadow:0 0 0 0 color-mix(in srgb,var(--primary) 55%,transparent);animation:ask-pulse 2.4s ease-out infinite}
@keyframes ask-pulse{0%{box-shadow:0 0 0 0 color-mix(in srgb,var(--primary) 50%,transparent)}
  70%{box-shadow:0 0 0 .55rem transparent}100%{box-shadow:0 0 0 0 transparent}}
/* position:relative 是给「新对话」那个 ::after 热区让路的：
   它的热区向右扩 7px，而两枚按钮之间只有 .2rem，重叠的那几像素必须归关闭钮。
   两个都是定位元素时，DOM 中靠后的关闭钮画在上面，命中区也就归它。 */
.ask-close{position:relative;margin-left:auto;display:inline-flex;width:1.9rem;height:1.9rem;align-items:center;justify-content:center;
  border:0;border-radius:.55rem;background:transparent;color:var(--muted-foreground);cursor:pointer;
  transition:background .18s ease,color .18s ease}
.ask-close:hover{background:var(--accent);color:var(--foreground)}
.ask-close svg{width:1rem;height:1rem}

.ask-body{flex:1 1 auto;min-height:0;overflow-y:auto;padding:1rem;display:flex;flex-direction:column;gap:.9rem;
  overscroll-behavior:contain;scrollbar-width:thin}

.ask-intro{padding:.4rem .1rem}
.ask-intro-t{margin:0 0 .6rem;font-size:.8125rem;color:var(--muted-foreground)}
.ask-chips{display:flex;flex-wrap:wrap;gap:.4rem}
.ask-chip{
  padding:.42rem .7rem;border:1px solid var(--border);border-radius:999px;
  background:color-mix(in srgb,var(--muted) 40%,transparent);
  color:var(--foreground);font:inherit;font-size:.8125rem;cursor:pointer;
  transition:border-color .18s ease,background .18s ease,transform .18s ease}
.ask-chip:hover{border-color:color-mix(in srgb,var(--primary) 45%,var(--border));
  background:color-mix(in srgb,var(--primary) 8%,transparent);transform:translateY(-1px)}

.ask-msg{display:flex;flex-direction:column;gap:.5rem;animation:ask-in .48s cubic-bezier(.22,1,.36,1) backwards}
@keyframes ask-in{from{opacity:0;transform:translateY(10px)}to{opacity:1;transform:none}}
.ask-me{align-items:flex-end}
.ask-me .ask-bubble{
  max-width:88%;padding:.6rem .85rem;border-radius:1rem 1rem .3rem 1rem;
  background:var(--primary);color:var(--primary-foreground,#fff);
  font-size:.9375rem;line-height:1.6;word-break:break-word}
.ask-bubble{max-width:100%}
.ask-answer{font-size:.9375rem;line-height:1.8;color:color-mix(in srgb,var(--foreground) 92%,transparent)}
/* 回答是真流式追加，所以块**没有入场动画**。
   上一版每块播一次上浮淡入，配合「按短语切块」的伪流式，看起来像一段段被塞进来；
   换成 append-only 之后动画就成了噪音：文字本来就该在最末端自然长出来。
   尾块（.ask-blk-live）与普通块样式一致 —— 它只是"还没闭合、不解析 markdown"的标记，
   不应在视觉上与已提交部分有差别，否则读者会看到一处明暗分界在不停移动。 */
.ask-blk{display:inline}
.ask-blk-live{display:inline}
.ask-answer p{margin:.4rem 0}
.ask-answer ul,.ask-answer ol{margin:.4rem 0;padding-left:1.25rem}
.ask-answer li{margin:.22rem 0}
.ask-answer .ask-h{font-weight:700;margin:.6rem 0 .25rem}
.ask-answer strong{font-weight:700}
/* 等待首个 token 时的占位动画。
   形状复刻 loading-v2.json：7 个方块沿对角线错半格铺开，整体缩放脉动。
   那段 Lottie 是 32×32、46 帧 /1.53s，本质就是这条斜向阶梯带的出现—停留—消失；
   用 7 层 box-shadow 画阶梯，比引入 ~60KB 的 lottie-web 运行时划算得多。 */
.ask-answer:empty::after{
  content:"";display:block;
  width:.4rem;height:.4rem;
  margin:.55rem 0 .55rem .1rem;
  border-radius:.08rem;
  background:var(--primary);
  box-shadow:
    .2rem .2rem 0 0 var(--primary),
    .4rem .4rem 0 0 var(--primary),
    .6rem .6rem 0 0 var(--primary),
    .8rem .8rem 0 0 var(--primary),
    1rem 1rem 0 0 var(--primary),
    1.2rem 1.2rem 0 0 var(--primary);
  transform-origin:0 0;
  animation:ask-stair 1.53s cubic-bezier(.22,1,.36,1) infinite;
}
/* 出现、停留、消失、再出现。三段占比照 Lottie 的 0→10 / 10→18 / 18→28 帧推算。 */
@keyframes ask-stair{
  0%  {opacity:0;transform:scale(.2)}
  22% {opacity:1;transform:scale(1)}
  39% {opacity:1;transform:scale(1)}
  61% {opacity:0;transform:scale(.2)}
  100%{opacity:0;transform:scale(.2)}
}

/* 检索过程的可视化。节奏刻意放缓：原来图标持续旋转、底部还有一条来回扫的光带，
   两者叠加让每一步都像被硬切进来。现在改为静态图标 + 逐行柔和淡入。 */
.ask-trace{border:1px solid var(--border);border-radius:.85rem;
  background:color-mix(in srgb,var(--muted) 22%,transparent);padding:.42rem .6rem;
  display:flex;flex-direction:column;gap:0}
/* 摘要行：整个生成过程中唯一可见的一行。高度写死，不随内容多少变化 —— 零 CLS 的关键。 */
.ask-trace-sum{
  display:flex;align-items:center;gap:.42rem;width:100%;
  height:1.65em;
  padding:0;border:0;background:transparent;cursor:pointer;
  font:inherit;font-size:.8125rem;font-weight:600;color:var(--foreground);text-align:left}
.ask-sum-t{flex:1;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
/* 换字时的淡出淡入。只过渡 opacity：行高固定，不会因为换字而改变布局。 */
.ask-trace-sum .ask-sum-ico,.ask-trace-sum .ask-sum-t{
  transition:opacity .16s ease}
.ask-trace-sum.is-swap .ask-sum-ico,
.ask-trace-sum.is-swap .ask-sum-t{opacity:0}
.ask-steps{display:flex;flex-direction:column;gap:.32rem}
.ask-step{display:flex;align-items:flex-start;gap:.45rem;
  font-size:.8125rem;line-height:1.65;color:var(--muted-foreground);
  animation:ask-line-in .55s cubic-bezier(.22,1,.36,1) backwards}
.ask-step-ico{display:inline-flex;width:.95rem;height:.95rem;flex:0 0 .95rem;
  color:var(--c3);margin-top:.18rem}
.ask-step-ico svg{width:100%;height:100%}
.ask-step.is-live{color:var(--foreground)}
.ask-step.is-live .ask-step-ico{color:var(--primary)}
.ask-step.is-done .ask-step-ico{color:color-mix(in srgb,var(--primary) 55%,var(--c4))}
.ask-step.is-error .ask-step-ico{color:#c2503f}
.ask-step-t{flex:1}

.ask-sources{display:flex;flex-direction:column;gap:.3rem}

/* 推理状态条：固定一行高，不展开、不铺内容。
   上一版是一张装着推理全文的大卡片（限 1400 字 + 渐隐），推理结束时瞬间塌成一行，
   正文同时上顶 —— 实测纵向跳动数十像素，正在读数的人会完全失去焦点。
   现在它从头到尾只占一行（高度恒定 1.65em），字数只在右侧滚动更新，
   容器高度不变，因此推理开始与结束都不产生任何布局位移。 */
.ask-thought{
  display:flex;align-items:center;gap:.4rem;
  height:1.65em;                 /* 恒定行高 —— 这是「零 CLS」的全部秘密 */
  /* 左右不留内边距：它与 .ask-step 是同一列里的行，缩进必须一致，
     否则展开明细时"推理完成"会比上面几行缩进浅一档（用户指出的"距离略有差异"）。 */
  padding:0;
  font-size:.75rem;font-weight:600;color:var(--muted-foreground);
  animation:ask-line-in .4s cubic-bezier(.22,1,.36,1) backwards}
.ask-thought-ico{display:inline-flex;width:.9rem;height:.9rem;flex:0 0 .9rem;color:var(--primary)}
.ask-thought-ico svg{width:100%;height:100%}
.ask-thought.is-done .ask-thought-ico{color:color-mix(in srgb,var(--primary) 55%,var(--c4))}
.ask-thought-t{flex:1;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.ask-thought-n{font-size:.6875rem;font-weight:500;color:var(--c4);
  font-variant-numeric:tabular-nums;  /* 数字等宽，计数跳动时不要左右抖 */}
/* 检索明细：默认收起的过程信息，字号刻意小于正文与引文，避免与回答争夺注意力。 */
/* 来源清单是步骤流里的一条，不是旁支容器。 */
.ask-src{display:flex;flex-direction:column;gap:.14rem}
.ask-src-toggle{
  display:flex;align-items:center;gap:.35rem;width:100%;
  padding:.1rem 0;border:0;background:transparent;cursor:pointer;
  font:inherit;font-size:.75rem;font-weight:600;color:var(--muted-foreground);text-align:left;
  animation:ask-line-in .5s cubic-bezier(.22,1,.36,1) backwards;
  transition:color .26s ease}
.ask-src-toggle:hover{color:var(--foreground)}
.ask-src-tg-ico{display:inline-flex;width:.8rem;height:.8rem;flex:0 0 .8rem;
  color:var(--primary);transition:transform .3s cubic-bezier(.22,1,.36,1)}
.ask-src-tg-ico svg{width:100%;height:100%}
.ask-src-toggle.is-open .ask-src-tg-ico{transform:rotate(90deg)}
.ask-src-toggle-t{flex:1}
.ask-src-list{margin:.1rem 0 0 .55rem;padding:0 0 0 .6rem;list-style:none;
  border-left:1px solid var(--border);
  display:flex;flex-direction:column;gap:.14rem}
/* hidden 属性自带的 display:none 会被上面的 display:flex 直接盖掉，
   于是这个列表默认就是摊开的、点折叠也没反应。 */
.ask-src-list[hidden]{display:none}
.ask-src-list li{display:flex;flex-wrap:wrap;align-items:baseline;gap:.4rem;
  animation:ask-line-in .5s cubic-bezier(.22,1,.36,1) backwards}
.ask-src-list a{font-size:.75rem;color:color-mix(in srgb,var(--primary) 88%,var(--foreground));
  text-decoration:none;
  border-bottom:1px solid color-mix(in srgb,var(--primary) 22%,transparent);
  transition:border-color .28s ease,color .28s ease}
.ask-src-list a:hover{border-bottom-color:var(--primary)}
.ask-src-arrow{font-size:.7em;margin-left:.14em;color:var(--c4);
  display:inline-block;transition:transform .28s ease}
.ask-src-list a:hover .ask-src-arrow{transform:translate(1px,-1px)}
.ask-src-via{font-size:.6875rem;color:var(--c4)}
@keyframes ask-line-in{from{opacity:0;transform:translateY(5px)}to{opacity:1;transform:none}}
/* 回答开始后轨迹折叠成一行摘要：步骤与来源列表合计会占掉数百像素，
   把用户真正在等的答案挤到视野之外。点「过程」可随时展开回看。 */
.ask-trace-sum{
  display:flex;align-items:center;gap:.4rem;width:100%;
  padding:.1rem 0;border:0;background:transparent;cursor:pointer;
  font:inherit;font-size:.8125rem;font-weight:600;color:var(--foreground);text-align:left}
.ask-sum-ico{display:inline-flex;width:.95rem;height:.95rem;flex:0 0 .95rem;color:var(--primary)}
.ask-sum-ico svg{width:100%;height:100%}
.ask-sum-t{flex:1;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.ask-sum-x{font-size:.6875rem;font-weight:600;color:var(--primary);
  padding:.1rem .4rem;border-radius:.4rem;background:color-mix(in srgb,var(--primary) 12%,transparent)}
/* 折叠用 grid-template-rows 0fr↔1fr 过渡，而不是 display:none 开关。
   display 是不可动画属性，切换时整块「啪」地出现或消失；这里从 0 行高长到内容高度，
   收放都是连续的。子项必须 overflow:hidden，否则 0fr 时内容仍会溢出可视。 */
/* 折叠用 max-height 而不是 grid-template-rows 0fr：后者要 Chrome 107+/Safari 16+，
   微信的 X5 内核达不到，规则被整条忽略，表现为「点了折叠没反应」。 */
/* 展开区：子项（步骤列 / 推理行 / 来源列）之间统一 gap，谁都不再自带外边距。
   之前三处各写各的（steps 的 gap:.32rem、sources 的 margin-top:.5rem、
   thought 的 padding:.1rem），叠起来就出现了细微的参差。 */
.ask-fold{overflow:hidden;max-height:1600px;
  transition:max-height .34s cubic-bezier(.22,1,.36,1)}
.ask-fold{display:flex;flex-direction:column;gap:.32rem;padding-top:.15rem}
.ask-fold>.ask-sources{margin-top:0}
/* 明细默认收起 —— 以前是"先铺开 8 行、900ms 后再折成一行"，
   那一折就是几十到几百像素的高度变化，正文被顶上去，正在读数的人直接失焦。
   现在从头就收起，可见区只有上面那一行摘要，全程高度不变。 */
.ask-trace:not(.is-open) .ask-fold{max-height:0}

/* 回答里的引用角标 */
.ask-cite{
  display:inline-flex;align-items:center;justify-content:center;
  min-width:1.05rem;height:1.05rem;padding:0 .22rem;margin:0 .12rem;
  border:0;border-radius:.35rem;
  background:color-mix(in srgb,var(--primary) 14%,transparent);
  color:var(--primary);font-size:.6875rem;font-weight:700;line-height:1;
  vertical-align:baseline;cursor:pointer;
  transition:background .16s ease,transform .16s ease}
.ask-cite:hover{background:color-mix(in srgb,var(--primary) 26%,transparent);transform:translateY(-1px)}

/* 末尾引文卡片 */
.ask-cites{border-top:1px dashed var(--border);padding-top:.6rem;display:flex;flex-direction:column;gap:.35rem;
  /* 从答案一开始就存在（内容是空的），避免生成结束后突然长出一块把上文顶走。
     高度增长发生在读者视线下方；配合 FOLLOW 的滚动跟随，读起来是「内容向下延伸」。 */
  min-height:0}
.ask-cites[hidden]{display:none}
.ask-cites-head{display:flex;align-items:center;gap:.35rem;font-size:.6875rem;font-weight:700;
  letter-spacing:.06em;text-transform:uppercase;color:var(--muted-foreground);margin-bottom:.1rem}
.ask-cites-head svg{width:.85rem;height:.85rem}
/* 引用列表压成一行一条：序号 + 标题 + 灰色摘录。
   卡片式（边框 + 底色 + 内边距）每条要 60px 高，八条就吃掉半屏，
   而这几条只是「去哪看原文」的索引，不该比回答本身还占地方。 */
.ask-cite-card{
  display:flex;align-items:baseline;gap:.42rem;
  padding:.3rem .05rem;border:0;border-radius:0;
  border-bottom:1px solid color-mix(in srgb,var(--border) 65%,transparent);
  background:none;font-size:.78rem;line-height:1.55;
  text-decoration:none;color:inherit;
  animation:ask-line-in .5s cubic-bezier(.22,1,.36,1) backwards;
  transition:border-color .3s ease,background .3s ease,box-shadow .3s ease}
.ask-cite-card:last-child{border-bottom:0}
.ask-cite-card:hover{color:var(--primary)}
.ask-cite-card:hover{border-color:color-mix(in srgb,var(--primary) 45%,var(--border));
  background:color-mix(in srgb,var(--primary) 7%,transparent)}
.ask-cite-card.is-flash{border-color:var(--primary);
  box-shadow:0 0 0 4px color-mix(in srgb,var(--primary) 16%,transparent);
  transition:border-color .3s ease,box-shadow .5s ease}
.ask-cite-n{flex:0 0 1.15rem;height:1.15rem;display:inline-flex;align-items:center;justify-content:center;
  border-radius:.35rem;background:color-mix(in srgb,var(--primary) 16%,transparent);
  color:var(--primary);font-size:.6875rem;font-weight:700}
.ask-cite-b{display:flex;flex-direction:column;gap:.1rem;min-width:0}
.ask-cite-t{font-size:.8125rem;font-weight:600}
.ask-cite-x{font-size:.75rem;color:var(--muted-foreground);line-height:1.6;
  display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical;overflow:hidden}
.ask-err{color:#c2503f;font-size:.875rem}
.ask-none{color:var(--muted-foreground);font-size:.875rem}

/* 重试 / 停止：回答之下的轻量操作行 */
.ask-acts{display:flex;flex-wrap:wrap;gap:.4rem;
  animation:ask-line-in .5s cubic-bezier(.22,1,.36,1) backwards}
.ask-act{
  display:inline-flex;align-items:center;gap:.32rem;
  padding:.34rem .68rem;border:1px solid var(--border);border-radius:999px;
  background:color-mix(in srgb,var(--muted) 30%,transparent);
  color:var(--muted-foreground);font:inherit;font-size:.75rem;font-weight:600;
  cursor:pointer;
  transition:color .26s ease,border-color .26s ease,background .26s ease,transform .26s ease}
.ask-act svg{width:.85rem;height:.85rem}
.ask-act:hover{color:var(--foreground);
  border-color:color-mix(in srgb,var(--primary) 40%,var(--border));
  background:color-mix(in srgb,var(--primary) 8%,transparent);
  transform:translateY(-1px)}
.ask-act:active{transform:translateY(0) scale(.97)}
.ask-act.is-retry{color:var(--primary);
  border-color:color-mix(in srgb,var(--primary) 38%,var(--border))}
.ask-act.is-stop{color:#c2503f;
  border-color:color-mix(in srgb,#c2503f 34%,var(--border))}
.ask-act.is-stop:hover{color:#a83c2c;background:color-mix(in srgb,#c2503f 8%,transparent)}

/* 输入区 */
.ask-form{border-top:1px solid var(--border);padding:.7rem .8rem .55rem;
  background:color-mix(in srgb,var(--muted) 24%,transparent);
  /* 同理不可缩：输入框是这一页唯一的操作面。 */
  flex:0 0 auto;}
.ask-field{display:flex;align-items:flex-end;gap:.5rem;
  border:1px solid var(--border);border-radius:.95rem;background:var(--card);
  padding:.35rem .35rem .35rem .7rem;
  transition:border-color .2s ease,box-shadow .2s ease}
.ask-field:focus-within{border-color:color-mix(in srgb,var(--primary) 55%,var(--border));
  box-shadow:0 0 0 3px color-mix(in srgb,var(--primary) 12%,transparent)}
.ask-input{flex:1;border:0;outline:0;background:transparent;resize:none;
  font:inherit;font-size:.9375rem;line-height:1.6;color:var(--foreground);
  padding:.3rem 0;max-height:8.25rem;scrollbar-width:thin}
.ask-input::placeholder{color:var(--muted-foreground)}
.ask-send{flex:0 0 auto;display:inline-flex;width:2rem;height:2rem;align-items:center;justify-content:center;
  border:0;border-radius:.7rem;background:var(--primary);color:var(--primary-foreground,#fff);
  cursor:pointer;transition:transform .18s ease,opacity .18s ease}
.ask-send svg{width:1.05rem;height:1.05rem}
.ask-send:hover{transform:translateY(-1px)}
.ask-send:active{transform:scale(.94)}
.ask-send.is-busy{opacity:.55;pointer-events:none}
.ask-send.is-busy svg{animation:ask-spin 1s linear infinite}
.ask-hint{margin:.4rem 0 0;font-size:.6875rem;color:var(--muted-foreground);text-align:center}

/* 平板与手机：面板铺满可用空间，输入区留出安全区 */
@media (max-width:860px){
  /* 移动端同样在右下角:此断点下图谱入口整体隐藏(#graph-root),
     所以右下角是空的,不存在与它冲突的问题。 */
  .ask-fab{
    right:1rem;left:auto;
    /* top 必须显式复位:固定定位元素同时有 top 与 bottom 时以 top 为准,
       只写 bottom 会让它继续停在桌面版的位置。 */
    top:auto;bottom:1rem;
    padding:.62rem .95rem .62rem .8rem;
  }
  .ask-panel{
    right:0;bottom:0;left:0;top:auto;
    width:100%;height:min(88vh,100%);
    border-radius:1.25rem 1.25rem 0 0;transform-origin:50% 100%;
    transform:translateY(24px);
    /* 键盘弹起时脚本会内联改写 height/bottom（见 ask 脚本的 Soft-keyboard avoidance）。
       把这两个属性也纳入过渡，面板才会随键盘平滑升降，而不是瞬间跳位。
       用较短时长：键盘动画本身约 200ms，跟随得比它慢会显得拖沓。 */
    transition:opacity .34s ease,transform .44s cubic-bezier(.22,1,.36,1),
      height .2s ease,bottom .2s ease;
  }
  /* 胶囊仍然压在面板之上（61 > 面板 60 > 遮罩 59），
     但它在面板打开时已经整条退场（见 html.ask-open .dock），所以这两者不再抢位置。 */
  body .dock{z-index:61}

  /* 面板铺到底，遮罩也铺到底。
     旧版这里给胶囊让出 4.6rem：面板底边上抬、遮罩用 clip-path 把底部一条挖掉。
     挖掉的那条缝在胶囊退场之后就只剩正文 —— 读者看到的是「模糊到一半断了」（图2）。
     现在两处让位一起去掉：
       面板 bottom:0，自己盖住那块；
       遮罩不再 clip，从视口顶到视口底，边缘不留缝。 */
  body.is-home .ask-panel,
  body.is-post .ask-panel,
  body.is-page .ask-panel{
    bottom:0;
    height:min(92vh,calc(100dvh - 3.4rem - env(safe-area-inset-top,0px)));
    border-radius:1.25rem 1.25rem 0 0;
  }
  .ask-body{padding:.85rem}
  .ask-form{padding-bottom:calc(.55rem + env(safe-area-inset-bottom,0px))}
  .ask-backdrop{background:color-mix(in srgb,var(--foreground) 30%,transparent)}
}
@media (max-width:420px){
  .ask-fab-txt{display:none}
  .ask-fab{padding:.62rem;border-radius:50%}
  .ask-me .ask-bubble{max-width:94%}
}
@media (prefers-reduced-motion:reduce){
  .graph-fab,.graph-panel,.graph-backdrop,
  .ask-fab,.ask-panel,.ask-backdrop,.ask-msg,.ask-chip,.ask-src-list,.ask-src-list a,
  .ask-src-list li,.ask-src-toggle,.ask-step,.ask-cite,.ask-cite-card,.ask-send,.ask-blk,
  .ask-new{
    transition:none;animation:none}
  .ask-answer:empty::after{animation:none}
  .ask-dot{animation:none}
  /* 减少动效时保留静态阶梯：去掉动画但不能让等待区变成空白，否则读者以为卡死了。 */
  .ask-answer:empty::after{animation:none;opacity:1;transform:scale(1)}
}

/* ── 页面笔记（关于）───────────────────────────────────────────────── */
/* 页面与文章共用骨架，但布局不同：左栏的目录树不出现（见模板，它不调用 nav 模板），
   因此这里把栅格改成「正文 + 可选的右栏目录」。宽度归正文，这正是简历需要的。 */
.layout-page{grid-template-columns:minmax(0,1fr) 13rem}
/* 没有小节标题时模板会加上这个类，栅格只剩一列并居中限宽。
   用类名而不是 :not(:has(.rail)) 是有意的：:has() 是较新的选择器，
   在不支持它的浏览器上那条规则会整条失效，于是右栏留下一个空列，页面看起来是坏的。
   由模板决定类名不依赖任何新特性。 */
.layout-page-single{grid-template-columns:minmax(0,1fr);max-width:56rem;margin-inline:auto}

/* 顶栏里的页面笔记入口。
   放在面包屑左侧、与它同一条基线：两者都是「我在哪、能去哪」的指路信息，
   分开摆会让顶栏出现两簇方向感互相打架的链接。

   文字色用 --muted-foreground 而不是 --muted：后者是 #f3f3f3，一个背景令牌，
   压在白色顶栏上对比度只有 1.11:1，链接等于不存在。这段样式自写就从未被渲染过
   （见 02 文档 §8 第 3 条），所以那个错一直没暴露；接线之后才第一次看得见。
   与 .nav-item 同一套取值：次要文字色起步（实测 #858481 on #fff = 3.74:1），
   hover 转前景色。与面包屑同色系的差别靠 font-weight 与 hover 底色表达。 */
.topnav{display:flex;align-items:center;gap:.15rem;margin-left:.4rem;flex:none}
.topnav a{
  padding:.3rem .6rem;border-radius:.5rem;
  font-size:.8125rem;font-weight:500;
  color:var(--muted-foreground);text-decoration:none;
  transition:color .16s ease,background-color .16s ease;
}
.topnav a:hover{color:var(--foreground);background:color-mix(in srgb,var(--muted) 34%,transparent)}

/* ── 站内搜索触发钮 ────────────────────────────────────────────────────
   它不在 .topnav 里：窄屏上整条导航会隐藏，而放大镜必须还在。
   桌面给一个轻量图标加 ⌘K 提示；窄屏只留图标，热区 44px。 */
.nav-search-btn{
  display:inline-flex;align-items:center;gap:.4rem;
  /* 32px 高、8px 圆角、.8125rem 字号：与相邻的 .theme-btn（32px / 8px）和
     .topnav a（.8125rem）严丝合缝。原来是 28px / 8.8px / 12px，
     顶栏右侧因此出现「搜索 28 / 主题 32 / 汉堡 36」三级阶梯。 */
  margin:0 0 0 .15rem;padding:.34rem .55rem;min-height:32px;
  border:1px solid transparent;border-radius:8px;
  background:transparent;color:var(--muted-foreground);cursor:pointer;
  font-family:inherit;font-size:.8125rem;line-height:1;
  -webkit-appearance:none;appearance:none;
  transition:color .16s ease,background-color .16s ease,border-color .16s ease;
}
.nav-search-btn:hover{
  color:var(--foreground);
  background:color-mix(in srgb,var(--muted) 34%,transparent);
  border-color:var(--border);
}
.nav-search-btn:focus-visible{outline:2px solid var(--primary);outline-offset:2px}
.nav-search-ico{width:15px;height:15px;flex:0 0 15px;fill:none}
.nav-search-k{
  font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;
  font-size:.6875rem;letter-spacing:.02em;
  padding:.1rem .3rem;border:1px solid var(--border);border-radius:.3rem;
  color:var(--muted-foreground);opacity:.85;
}
@media (max-width:860px){
  /* 窄屏：只要放大镜。热区撑到 44×44，因为它是这一层唯一能打开搜索的东西。 */
  .nav-search-btn{
    min-width:44px;min-height:44px;justify-content:center;
    padding:.4rem;margin:0;
  }
  .nav-search-k{display:none}
  .nav-search-ico{width:17px;height:17px;flex:0 0 17px}
}

/* 订阅入口。是 button 不是 a：点它弹的是一张说明卡，不是跳走 ——
   而 /blog/rss.xml 直接打开在手机上是源码。
   每一项排版都要对齐 .topnav a：button 会拿到浏览器默认的按钮字体与内边距，
   而 font:inherit 继承到的是 body 的 16px/400，与链接的 13px/500 不是一套字。 */
.topnav-feed{
  display:inline-flex;align-items:center;gap:.28rem;
  margin:0;padding:.3rem .6rem;border:0;border-radius:.5rem;
  background:transparent;color:var(--muted-foreground);cursor:pointer;
  font-family:inherit;font-size:.8125rem;font-weight:500;line-height:inherit;
  letter-spacing:inherit;text-align:inherit;
  -webkit-appearance:none;appearance:none;
  transition:color .16s ease,background-color .16s ease;
}
.topnav-feed:hover{color:var(--foreground);background:color-mix(in srgb,var(--muted) 34%,transparent)}
.topnav-feed:focus-visible{outline:2px solid var(--primary);outline-offset:1px;border-radius:.5rem}
.topnav-feed-icon{flex:none;fill:currentColor;transition:transform .32s cubic-bezier(.22,1,.36,1)}
.topnav-feed:hover .topnav-feed-icon{transform:scale(1.14)}

/* 移动端只留图标：顶栏已有「关于我」「资料」，再加两个字会在 360px 上挤到换行。
   断点取 860 而不是另立一个值：这个文件里移动端的一切都在 860 上切换，
   新开一个 720 会让"顶栏已经变成手机版、页面还是桌面版"的那段宽度出现。 */
@media (max-width:860px){
  .topnav-feed{padding:.3rem .45rem}
  .topnav-feed-text{display:none}
}

/* ── 订阅弹层 ──────────────────────────────────────────────────────────── */
/* 居中而不是从底部升起：它是一次性的说明卡，不是可以停留在屏幕上的面板，
   用 sheet 的几何会让读者以为它也能拖、也能悬停。 */
.feed-pop-wrap{
  position:fixed;inset:0;z-index:210;
  display:flex;align-items:center;justify-content:center;
  padding:1.1rem;
  background:color-mix(in srgb,var(--foreground) 34%,transparent);
  backdrop-filter:blur(3px);-webkit-backdrop-filter:blur(3px);
  opacity:0;visibility:hidden;
  transition:opacity .24s ease,visibility 0s linear .24s;
}
.feed-pop-wrap.is-in{opacity:1;visibility:visible;transition:opacity .24s ease,visibility 0s}
.feed-pop{
  position:relative;width:min(23rem,100%);box-sizing:border-box;
  padding:1.35rem 1.25rem 1.15rem;border-radius:1.1rem;
  background:var(--background);
  border:1px solid color-mix(in srgb,var(--foreground) 12%,transparent);
  box-shadow:0 1.4rem 3.4rem -1.1rem color-mix(in srgb,var(--foreground) 42%,transparent);
  transform:translateY(14px) scale(.97);
  transition:transform .38s cubic-bezier(.22,1,.36,1);
}
.feed-pop-wrap.is-in .feed-pop{transform:none}
.feed-pop-x{
  position:absolute;top:.55rem;right:.55rem;
  display:grid;place-items:center;width:1.7rem;height:1.7rem;
  margin:0;padding:0;border:0;border-radius:.5rem;
  background:transparent;color:var(--muted-foreground);cursor:pointer;
  transition:color .16s ease,background-color .16s ease;
}
.feed-pop-x:hover{color:var(--foreground);background:color-mix(in srgb,var(--muted) 40%,transparent)}
.feed-pop-x svg{fill:currentColor}
.feed-pop-title{
  margin:0 1.7rem .45rem 0;
  font-size:1rem;font-weight:650;line-height:1.45;letter-spacing:-.01em;
  color:var(--foreground);
}
.feed-pop-hint{margin:0 0 .9rem;font-size:.8125rem;line-height:1.72;color:var(--muted-foreground)}
.feed-pop-url{
  display:block;width:100%;box-sizing:border-box;
  padding:.6rem .7rem;border-radius:.6rem;
  border:1px solid color-mix(in srgb,var(--foreground) 14%,transparent);
  background:color-mix(in srgb,var(--muted) 22%,transparent);
  color:var(--foreground);
  font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;
  font-size:.75rem;line-height:1.5;
  text-overflow:ellipsis;
}
.feed-pop-url:focus{outline:2px solid var(--primary);outline-offset:1px}
/* 主按钮用前景色填充：这张卡片只有一个动作，它必须一眼就是那个动作。 */
.feed-pop-copy{
  display:block;width:100%;margin-top:.7rem;
  padding:.62rem 1rem;border:0;border-radius:.6rem;
  background:var(--foreground);color:var(--background);
  font-family:inherit;font-size:.8125rem;font-weight:600;line-height:1.4;
  cursor:pointer;
  transition:opacity .16s ease,transform .16s ease,background-color .16s ease;
}
.feed-pop-copy:hover{opacity:.88}
.feed-pop-copy:active{transform:scale(.985)}
.feed-pop-copy.is-done{background:color-mix(in srgb,var(--primary) 88%,#000);color:#fff}

/* ── 首页加载动画：各组件由下滑入 ──────────────────────────────────────── */
/* 编排顺序(与用户标注一致)：仪表盘 → 全部笔记逐条 → 侧栏。
   左栏最后动，因为它是一张导航卡，读者先看内容再看路。

   为什么用 nth-child 写死前几条的延迟，而不是让 JS 算：
   用 JS 就要等到脚本跑起来才加动画，而那时元素已经以最终状态画过一帧 ——
   于是每一次加载都会先闪一下再开始滑。纯 CSS 的动画在首次绘制之前就已经就绪。

   为什么延迟设上限：仓库里有 112 条笔记。每条 +38ms 意味着最后一条要等 4 秒，
   而那已经不是动画，是加载。前 12 条依次入场，之后的一起出现 ——
   读者的视线到不了第 13 条，所以那里发生什么没有区别。 */
@keyframes fns-rise{
  from{opacity:0;transform:translateY(16px)}
  to{opacity:1;transform:none}
}

.stats .stat,
.list .item{
  /* both：起始帧在动画开始前就应用，避免元素先以最终状态出现再跳回起点。 */
  animation:fns-rise .52s cubic-bezier(.22,1,.36,1) both;
}

/* 仪表盘：七张卡片，间距 55ms。第一张不延迟，使页面一出现就有东西在动。 */
.stats .stat:nth-child(1){animation-delay:0ms}
.stats .stat:nth-child(2){animation-delay:55ms}
.stats .stat:nth-child(3){animation-delay:110ms}
.stats .stat:nth-child(4){animation-delay:165ms}
.stats .stat:nth-child(5){animation-delay:220ms}
.stats .stat:nth-child(6){animation-delay:275ms}
.stats .stat:nth-child(7){animation-delay:330ms}

/* 条目：从第 12 张卡片之后起算，逐条 38ms。
   卡片 380ms 结束 + 条目起点 60ms，使两者交叠而不是排队。 */
.list .item:nth-child(1){animation-delay:380ms}
.list .item:nth-child(2){animation-delay:418ms}
.list .item:nth-child(3){animation-delay:456ms}
.list .item:nth-child(4){animation-delay:494ms}
.list .item:nth-child(5){animation-delay:532ms}
.list .item:nth-child(6){animation-delay:570ms}
.list .item:nth-child(7){animation-delay:608ms}
.list .item:nth-child(8){animation-delay:646ms}
.list .item:nth-child(9){animation-delay:684ms}
.list .item:nth-child(10){animation-delay:722ms}
.list .item:nth-child(11){animation-delay:760ms}
.list .item:nth-child(12){animation-delay:798ms}
/* 第 13 条起：与第 12 条同时，不再递增。见上方关于上限的说明。 */
.list .item:nth-child(n+13){animation-delay:798ms}

/* 侧栏：左栏各一张卡，最后入场；右栏（.rail>.panel）首屏立即可见，不做延迟入场。 */
.aside>.panel:nth-child(1){animation-delay:300ms}
.aside>.panel:nth-child(2){animation-delay:400ms}
.aside>.panel:nth-child(3){animation-delay:500ms}

/* 减少动效：不滑入，直接呈现。
   这不是"把时长调到 0"就够的 —— animation:both 会让元素在起点停住一小会儿，
   而那一下空白本身就是一次闪烁。 */
@media (prefers-reduced-motion:reduce){
  .stats .stat,
  .list .item{animation:none}
}

/* ── 首页环境粒子场 ─────────────────────────────────────────────────── */
/* 铺满视口，落在点阵背景之上、内容之下（.backdrop 是 z-index:0，.shell 是 z-index:1）。
   它因此在卡片之间的留白与页面边缘可见，而不会被正文压住。

   这里没有 z-index：它与 .backdrop 同为 auto，靠 DOM 顺序排在后面。
   给一个负值会把它推到 body 背景之后，什么都看不见。 */
.fns-particles{
  position:fixed;inset:0;
  pointer-events:none;   /* 关键：它盖住整个视口，可点击的话页面上每一样东西都点不到。 */
  z-index:0;
}
/* 首页内容的底衬只做在首页，避免在文章页把粒子也挡掉（那些页面不注入粒子）。 */
.layout-home{position:relative;z-index:1}

/* ── 转场（手写） ───────────────────────────────────────────────────── */
/* 遮罩。pointer-events:none：它盖住整个视口，若可点击，导航过程中页面上的东西都点不到。

   尺寸只靠 position:fixed + inset:0，**刻意不写 100vw/100vh**。
   上一版两者都写了，而 100vh 在移动浏览器上不是视口的可靠来源：
   它按「地址栏收起时的最大高度」算，且在地址栏收放时不会重算 ——
   于是遮罩要么比视口高出一截（底部露出下一块的边），要么短一截（下方留一条页面）。
   inset:0 由浏览器直接按视口解，没有这个问题，顺带也省掉滚动条宽度那 1px 的差。
   另外它挂在 html 下而不是 body 下：body 在出发时会拿到 transform，
   而被 transform 的元素会成为其 fixed 后代的包含块，遮罩就会被钉在文档顶部 ——
   实测旧版 scrollY=1176 时画布矩形 y=-1176，整个在屏幕外。 */
.fns-ink{
  position:fixed;inset:0;
  z-index:2147483000;pointer-events:none;
  display:flex;flex-direction:column;align-items:center;justify-content:center;
  background:var(--background);
  opacity:1;
  transition:opacity .38s cubic-bezier(.16,1,.3,1);
  /* overflow 兜住极端窄高比（横屏手机）：字形再高也不会把纸面撑出遮罩之外。 */
  overflow:hidden;
}
.fns-ink.is-done{opacity:0}

/* 纸面。极淡的墨色中心，让遮罩不是一块纯色板；两套主题各取自己的底色变量。 */
.fns-ink::before{
  content:'';position:absolute;inset:0;pointer-events:none;
  background:radial-gradient(circle at 50% 46%,
    color-mix(in srgb,var(--foreground) 3%,var(--background)) 0%,
    var(--background) 62%);
}

/* 画面尺寸。
   这里每一行都有实测依据：只写 width 加 height:auto 时，SVG 在 flex 容器里的高度算出来是 0，
   遮罩上除了底色什么都没有 —— 这正是第一次跑通的版本。
   - height 用 aspect-ratio 推导，但必须显式写 auto 之外的东西，否则 SVG 走「替换元素」那条
     尺寸规则，在没有内在宽高时塌成 0；
   - aspect-ratio 11/5 与 viewBox 1100x500 一致，字形不会被拉伸；
   - max-height 兜住横屏手机：11/5 在 92vw 下可能高过视口。 */
.fns-ink-svg{
  position:relative;display:block;
  width:min(86vw,760px);
  aspect-ratio:11/5;height:auto;min-height:120px;
  max-height:64vh;
  overflow:visible;
}
@media (max-width:560px){.fns-ink-svg{width:92vw;max-height:56vh}}
@media (max-height:520px){.fns-ink-svg{width:min(64vw,520px);max-height:72vh}}

/* 笔画的粗细、端点、渐变色全部由脚本按示例的 SVG 写进元素属性，
   样式表不再参与 —— 上一版在这里写 stroke:var(--foreground)，
   与脚本里按主题算出的墨色渐变互相打架，谁后到谁赢，字形粗细因此不稳定。
   SVG 只保留一条：抬笔时整体略微发虚，与落笔的重量区分开。
   （元素 id 见脚本：fnsPen / fnsMask* / fnsNibInk） */
#fnsPen{will-change:transform,opacity}

/* 加载提示。字距很宽，是这一层的第二个信息，不是主角。 */
.fns-ink-hint{
  position:relative;margin-top:.7rem;display:flex;align-items:center;gap:.5rem;
  font-size:.72rem;letter-spacing:.18em;text-transform:uppercase;font-weight:500;
  color:var(--muted-foreground);font-family:var(--font-sans);
}
.fns-ink-word{white-space:nowrap}
.fns-ink-dot{
  width:5px;height:5px;border-radius:50%;background:var(--foreground);opacity:.5;
  animation:fns-ink-pulse 1.4s infinite ease-in-out;
}
@keyframes fns-ink-pulse{
  0%,100%{opacity:.25;transform:scale(.85)}
  50%{opacity:.9;transform:scale(1.25)}
}

/* 出发/在途：页面在遮罩之下，遮罩本身不透明。
   ── 这里刻意不再给 body 写 opacity:0 ──
   上一版靠 html.fns-warping body{opacity:0} 让页面「消失」。那是一条失败即白屏的规则：
   只要遮罩没能创建（脚本报错、资源没到、或者 bfcache 恢复了带着这个类的旧文档），
   页面上就一个可见的字都没有，而且没有任何代码会把它恢复。站主报的「返回全白」正是它。
   现在页面从来不被隐藏 —— 遮罩自己是不透明的、z-index 顶格的，盖住就是看不见。
   于是任何一次脚本失败，代价退化成「没有加载动画」，而不是「整站白屏」。
   overflow:hidden 保留：它防止滚轮在遮罩之下滚走文档。 */
html.fns-warping{overflow:hidden}
html.fns-warping .shell{transform:scale(1.015);transition:transform 1s cubic-bezier(.4,0,.9,.4)}

/* 抵达：内容从下方浮上来。
   旧版是一条纯 opacity 的 0.55 秒淡入（fns-arrive-fade）——在暗色主题下几乎看不出变化，
   站主 2026-12-05 的说法是「首次进入首页的动画没了」。所以保留一点透明变化，
   但主要靠位移与轻微缩放给出「到了」的感觉：12px 上浮 + 0.985→1。
   起点定在 0.55 而不是 0：从全透明开始，亮色主题上就是先露半秒白底，那正是白闪的来源；
   0.55 的起点在任何主题下都还是「内容」，只是稍淡。 */
@keyframes fns-arrive{
  from{opacity:.55;transform:translateY(12px) scale(.985)}
  to{opacity:1;transform:translateY(0) scale(1)}
}
html.fns-arrived .shell{animation:fns-arrive .62s cubic-bezier(.22,1,.36,1) both}

@media (prefers-reduced-motion:reduce){
  .fns-ink-dot{animation:none}
  html.fns-warping{overflow:auto}
  html.fns-warping .shell{transform:none;transition:none}
  html.fns-arrived .shell{animation:none;opacity:1}
}

.react{
  display:flex;align-items:center;gap:.35rem;
  margin:1.8rem 0 0;padding-top:1.1rem;
  border-top:1px solid var(--border);
}

/* 相邻笔记：两格并排，左「上一篇」右「下一篇」。
   两格之间有一条竖线，与互动条的上边框一起把这一块收成正文的尾巴。
   空的一侧保留占位（sib-empty 是不可见的），使只有一边有邻居时另一格不会把唯一的链接拉满整行——
   整行的一个链接读起来像「继续阅读」的按钮，而不是「相邻笔记」的一条。 */
.post-sib{
  display:grid;grid-template-columns:1fr 1fr;gap:0;
  margin:1.1rem 0 0;
}
.sib{
  display:flex;flex-direction:column;gap:.18rem;
  padding:.85rem 1rem;min-width:0;
  border-radius:.6rem;text-decoration:none;
  transition:background-color .18s ease,color .18s ease;
}
.sib-prev{border-right:1px solid var(--border)}
.sib-next{text-align:right;align-items:flex-end}
a.sib:hover{background:color-mix(in srgb,var(--muted) 55%,transparent)}
.sib-k{
  font-size:.7rem;letter-spacing:.08em;font-weight:600;
  color:var(--muted-foreground);
}
.sib-t{
  font-size:.875rem;font-weight:600;line-height:1.45;color:var(--foreground);
  display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical;overflow:hidden;
}
.sib-empty{pointer-events:none}
/* 跨专栏的下一篇。
   它不再只是「下一篇」：读者读完一个专栏后，下一篇文章可能在另一个学科里。
   不告知的话，读者会以为作者跳题了。左边一道细竖线 + 主色标签，把这件事说清楚。 */
.sib-cross{
  border-left:2px solid color-mix(in srgb,var(--primary) 35%,transparent);
  padding-left:.9rem;
}
.sib-cross .sib-k{color:var(--primary);letter-spacing:.02em}
@media (max-width:560px){
  /* 窄屏两格仍然并排，但内边距收紧、标题只留一行：两行标题在两格里都会挤成三行。 */
  .sib{padding:.7rem .6rem}
  .sib-t{-webkit-line-clamp:1}
}
.react-btn{
  display:inline-flex;align-items:center;gap:.42rem;
  padding:.46rem .78rem;
  border:1px solid transparent;border-radius:.55rem;
  background:transparent;color:var(--muted-foreground);
  font-size:.8125rem;font-variant-numeric:tabular-nums;
  cursor:pointer;
  transition:color .16s ease,background-color .16s ease,border-color .16s ease;
}
.react-btn:hover{color:var(--foreground);background:color-mix(in srgb,var(--muted) 34%,transparent)}
.react-ico{display:inline-flex;width:1.05rem;height:1.05rem;flex:0 0 1.05rem}
.react-ico svg{width:100%;height:100%}

/* 已赞 / 已踩：实心高亮。
   用 background 与 color 而不是只换图标：按下之后要能一眼看出「这是我做过的」，
   而一个只变色的描边在灰底上几乎看不出来。 */
.react-btn.on{
  color:var(--foreground);
  background:color-mix(in srgb,var(--foreground) 9%,transparent);
  border-color:color-mix(in srgb,var(--foreground) 16%,transparent);
}
.react-btn.on .react-ico svg{fill:currentColor;fill-opacity:.16}
/* 点赞与点踩的高亮色不同，否则两者同时可见时读者分不清自己按的是哪个。 */
.react-btn[data-act="like"].on{color:#c2410c;border-color:color-mix(in srgb,#c2410c 26%,transparent);background:color-mix(in srgb,#c2410c 8%,transparent)}
.react-btn[data-act="dislike"].on{color:#6b4423;border-color:color-mix(in srgb,#6b4423 26%,transparent);background:color-mix(in srgb,#6b4423 8%,transparent)}

.react-spacer{flex:1}
.react-share{margin-left:.1rem}
.react-share.done{color:#2f7d4f}
.react-visits{display:inline-flex;align-items:baseline;gap:.28rem;font-size:.8125rem;color:var(--muted-foreground)}
.react-visits-n{font-variant-numeric:tabular-nums;font-weight:600;color:var(--foreground)}

/* 反应失败：一次短暂的边线提示。
   不弹 toast —— 读者刚把一个按钮按下去，答案应该出现在同一个地方。 */
.react.err{border-top-color:#c2410c}

/* 粒子覆盖层。pointer-events:none 是关键：它盖住整个视口，
   若可点击，页面上的每一样东西都会变得点不到。 */
.fns-fx{position:fixed;inset:0;z-index:60;pointer-events:none}

@media (max-width:560px){
  .react{flex-wrap:wrap;gap:.2rem}
  .react-visits{margin-left:auto}
  .react-btn{padding:.5rem .6rem}
}

.page{padding:2.6rem 2.8rem 3rem}
.page .pt{margin-top:0}

/* 头像与标题的两栏头。
   没有头像时整块不出现（模板里就没有这个元素），而不是留一个灰色占位——
   占位会让人以为图加载失败了。 */
.page-avatar{float:left;margin:.35rem 1.4rem .9rem 0}
.page-avatar img{
  display:block;width:6.5rem;height:6.5rem;object-fit:cover;
  border-radius:50%;border:1px solid var(--border);
  background:color-mix(in srgb,var(--muted) 40%,transparent);
}
/* 页面笔记的「最后更新」。同样不能用 --muted：那是背景色，白底上不可见。 */
.page-meta{margin:-.2rem 0 1.6rem;font-size:.8125rem;color:var(--muted-foreground)}

/* ── 友链页 ──────────────────────────────────────────────────────────── */
/* 卡片网格。分组只是网格外的一层 <section> 加一个标题；没有分组时就是一组无标题的区块，
   因此平铺与分组共用同一套卡片样式，不存在第二条会与分组慢慢走样的分支。 */
.friends{margin:2rem 0 0}
.friends-group+.friends-group{margin-top:1.7rem}
.friends-group-title{
  display:flex;align-items:center;gap:.7rem;
  margin:0 0 .85rem;
  font-size:.9375rem;font-weight:600;line-height:1.4;letter-spacing:.01em;
  color:var(--foreground);
}
/* 标题右侧的细线把分组名与网格分开，同时把标题行撑满宽度——
   否则一个短标题会让分组看起来像紧接着正文的一段话。 */
.friends-group-title::after{content:"";flex:1;height:1px;background:var(--border)}
.friends-grid{
  display:grid;grid-template-columns:repeat(auto-fill,minmax(15rem,1fr));
  gap:.75rem;
}
.friend-card{
  display:flex;align-items:center;gap:.8rem;min-width:0;
  padding:.8rem .9rem;
  border:1px solid var(--border);border-radius:.85rem;
  background:color-mix(in srgb,var(--muted) 22%,transparent);
  color:var(--foreground);
  transition:border-color .16s ease,background-color .16s ease,transform .16s ease;
}
.friend-card:hover{
  border-color:color-mix(in srgb,var(--foreground) 26%,transparent);
  background:color-mix(in srgb,var(--muted) 40%,transparent);
  transform:translateY(-1px);
}
/* 首字母色块垫在图片下面：没有头像时它直接可见；有头像而图片加载失败时，
   onerror 把 <img> 移除，色块重新露出来。一条标记服务三种状态。 */
.friend-avatar{
  position:relative;flex:0 0 2.75rem;
  display:flex;align-items:center;justify-content:center;
  width:2.75rem;height:2.75rem;
  border-radius:50%;overflow:hidden;
  border:1px solid var(--border);
  background:color-mix(in srgb,var(--muted) 75%,transparent);
  color:var(--muted-foreground);
  font-size:1.05rem;font-weight:600;line-height:1;
}
.friend-avatar img{
  position:absolute;inset:0;width:100%;height:100%;
  object-fit:cover;border-radius:0;
}
.friend-main{display:flex;flex-direction:column;gap:.1rem;min-width:0}
.friend-name{
  font-size:.9375rem;font-weight:600;line-height:1.45;color:var(--foreground);
  overflow:hidden;text-overflow:ellipsis;white-space:nowrap;
}
/* 外链标记。整张卡片就是链接，加一个 ↗ 比在右侧再放一个图标更省位置。 */
.friend-name::after{content:"↗";margin-left:.22em;font-size:.75em;font-weight:400;color:var(--muted-foreground)}
.friend-desc{
  font-size:.8125rem;line-height:1.55;color:var(--muted-foreground);
  display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical;overflow:hidden;
}
/* 申请区块。分隔线把它与网格分开：上面是「已经在这里的人」，下面是「怎么加进来」。 */
.friends-apply{
  display:flex;flex-wrap:wrap;align-items:center;gap:.75rem;
  margin:1.8rem 0 0;padding-top:1.2rem;
  border-top:1px solid var(--border);
}
.friends-copy{
  display:inline-flex;align-items:center;
  padding:.5rem .95rem;
  border:1px solid var(--border);border-radius:.55rem;
  background:color-mix(in srgb,var(--muted) 30%,transparent);
  color:var(--foreground);font-family:inherit;font-size:.8125rem;font-weight:500;
  cursor:pointer;
  transition:color .16s ease,background-color .16s ease,border-color .16s ease;
}
.friends-copy:hover{
  background:color-mix(in srgb,var(--muted) 55%,transparent);
  border-color:color-mix(in srgb,var(--foreground) 26%,transparent);
}
/* 成功后换色而不只是换字：按钮就在按下的地方，颜色变化比文字变化更容易被眼角捕捉。 */
.friends-copy.is-done{
  color:#2f7d4f;
  border-color:color-mix(in srgb,#2f7d4f 30%,transparent);
  background:color-mix(in srgb,#2f7d4f 8%,transparent);
}
.friends-copy.is-fail{
  color:#c2410c;
  border-color:color-mix(in srgb,#c2410c 30%,transparent);
  background:color-mix(in srgb,#c2410c 8%,transparent);
}
.friends-hint{font-size:.8125rem;color:var(--muted-foreground)}

/* 申请表单。与上方「已经在这里的人」用一条分隔线分开：上面是结果，下面是入口。
   控件沿用站内暗色变量，焦点态只加一层柔和外发光，不改变布局。 */
.friends-form-wrap{margin:1.5rem 0 0;padding-top:1.2rem;border-top:1px solid var(--border)}
.friends-form-title{
  margin:0 0 .9rem;
  font-size:.9375rem;font-weight:600;line-height:1.4;letter-spacing:.01em;
  color:var(--foreground);
}
.friends-form-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:.8rem .9rem}
.friends-field{display:flex;flex-direction:column;gap:.35rem;min-width:0}
.friends-field-wide{grid-column:1/-1}
.friends-field-label{font-size:.8125rem;line-height:1.4;color:var(--muted-foreground)}
.friends-field-label em{font-style:normal;color:#c2410c}
.friends-field input,.friends-field textarea{
  width:100%;box-sizing:border-box;
  padding:.5rem .65rem;
  border:1px solid var(--border);border-radius:.55rem;
  background:color-mix(in srgb,var(--muted) 22%,transparent);
  color:var(--foreground);
  font-family:inherit;font-size:.875rem;line-height:1.5;
  transition:border-color .16s ease,box-shadow .16s ease,background-color .16s ease;
}
.friends-field textarea{resize:vertical;min-height:5.2rem}
.friends-field input::placeholder,.friends-field textarea::placeholder{color:color-mix(in srgb,var(--muted-foreground) 70%,transparent)}
.friends-field input:focus,.friends-field textarea:focus{
  outline:none;
  border-color:color-mix(in srgb,var(--foreground) 30%,transparent);
  background:color-mix(in srgb,var(--muted) 32%,transparent);
  box-shadow:0 0 0 3px color-mix(in srgb,var(--foreground) 8%,transparent);
}
.friends-form-foot{display:flex;flex-wrap:wrap;align-items:center;gap:.75rem;margin-top:.9rem}
.friends-submit{
  display:inline-flex;align-items:center;
  padding:.5rem .95rem;
  border:1px solid var(--border);border-radius:.55rem;
  background:color-mix(in srgb,var(--muted) 30%,transparent);
  color:var(--foreground);font-family:inherit;font-size:.8125rem;font-weight:500;
  cursor:pointer;
  transition:color .16s ease,background-color .16s ease,border-color .16s ease,opacity .16s ease;
}
.friends-submit:hover{
  background:color-mix(in srgb,var(--muted) 55%,transparent);
  border-color:color-mix(in srgb,var(--foreground) 26%,transparent);
}
.friends-submit:disabled{opacity:.55;cursor:default}
.friends-form-msg{font-size:.8125rem;line-height:1.5;color:var(--muted-foreground)}
.friends-form-msg.is-error{color:#c2410c}
.friends-form-done{
  margin:0;padding:.65rem .75rem;
  border:1px solid color-mix(in srgb,#2f7d4f 30%,transparent);border-radius:.55rem;
  background:color-mix(in srgb,#2f7d4f 8%,transparent);
  color:#2f7d4f;font-size:.875rem;line-height:1.6;
}

/* ── 飞行动画遮罩 ──────────────────────────────────────────────────── */
/* 全屏底色跟随主题（--background），加载圈与文字使用 --foreground / --muted-foreground，
   因此在浅色与暗色主题下都清晰可读。3D 场景就绪后加载层淡出（is-3d-ready），
   露出画布；遮罩本身可点击跳过，右上角另有显式的「跳过」按钮。 */
.warp-flight{
  position:fixed;inset:0;z-index:9999;
  background:var(--background);color:var(--foreground);
  opacity:0;transition:opacity .25s ease;
  cursor:pointer;overflow:hidden;
}
.warp-flight[hidden]{display:none}
.warp-flight.is-on{opacity:1}
.warp-flight-wait{
  position:absolute;z-index:2;inset:0;
  display:flex;flex-direction:column;align-items:center;justify-content:center;gap:.85rem;
  padding:1.5rem;text-align:center;pointer-events:none;
  transition:opacity .3s ease;
}
.warp-flight.is-3d-ready .warp-flight-wait{opacity:0;pointer-events:none}
.warp-flight-spin{
  width:28px;height:28px;border-radius:50%;
  border:1.5px solid color-mix(in srgb,var(--foreground) 18%,transparent);
  border-top-color:var(--foreground);
  animation:fns-warp-spin .8s linear infinite;
}
@keyframes fns-warp-spin{to{transform:rotate(360deg)}}
.warp-flight-meta{display:flex;flex-direction:column;gap:.25rem}
.warp-flight-label{font-size:.8125rem;letter-spacing:.06em;color:var(--muted-foreground)}
.warp-flight-target{font-size:.9375rem;font-weight:600;color:var(--foreground);word-break:break-all}
/* 舞台里可能同时存在两块画布：Canvas2D 兜底在下、WebGL 在上（或反过来）。
   两块都必须绝对定位，否则它们会按块级流上下排开，只露出上半块。 */
.warp-flight-stage{position:absolute;inset:0;overflow:hidden}
.warp-flight-stage canvas{position:absolute;inset:0;display:block;width:100%;height:100%}
/* 右上角「跳过」。遮罩本身可点，但「点一下画面」不是所有人都敢试的动作：
   这枚按钮把出口说出来，也给键盘用户一个可聚焦的目标。
   自适应磨砂胶囊：在浅色/暗色页面底色与深色 3D 海面上都能读清。 */
.warp-flight-skip{
  position:absolute;z-index:3;
  top:calc(1rem + env(safe-area-inset-top,0px));
  right:calc(1rem + env(safe-area-inset-right,0px));
  display:inline-flex;align-items:center;justify-content:center;
  min-height:44px;padding:0 1.05rem;
  border:1px solid var(--border);border-radius:999px;
  background:color-mix(in srgb,var(--card) 84%,transparent);
  -webkit-backdrop-filter:blur(8px);backdrop-filter:blur(8px);
  color:var(--foreground);font:inherit;font-size:.8125rem;letter-spacing:.08em;
  cursor:pointer;pointer-events:auto;
  transition:background-color .16s ease,border-color .16s ease,opacity .16s ease;
}
.warp-flight-skip:hover,.warp-flight-skip:focus-visible{
  background:var(--card);border-color:color-mix(in srgb,var(--foreground) 28%,var(--border));
}
.warp-flight-skip:focus-visible{outline:2px solid var(--primary);outline-offset:2px}
html.warp-flight-lock,body.warp-flight-lock{overflow:hidden}
@media (prefers-reduced-motion:reduce){
  .warp-flight-spin{animation:none}
}


/* ── 三个排版容器 ──────────────────────────────────────────────────── */
/* 容器是增强，不是前提：样式整体失效时，里面的 Markdown 仍会以普通段落与列表呈现，
   内容不会丢。这是这套设计必须满足的条件（见 blog_page_container.go）。 */
.pc{margin:1.3rem 0}

/* profile-meta —— 基本信息。
   两列网格而不是一行一条：这些是「邮箱/性别/年龄/所在地/学历/户籍/民族」这类短事实，
   写成连续的段落会白白占满宽度，而读者要找的是其中一条，不是读完全部。
   窄屏降为一列。 */
.pc-profile-meta{
  margin:1.3rem 0;
  display:grid;grid-template-columns:repeat(2,minmax(0,1fr));
  gap:.55rem 2.4rem;
}
/* 容器里的 Markdown 列表就是「标签 值」的序列。
   去掉项目符号与缩进 —— 网格本身已经是结构，再加一层符号是两套结构说同一件事。 */
.pc-profile-meta>ul{
  display:contents;list-style:none;margin:0;padding:0;
}
.pc-profile-meta li{
  display:flex;align-items:baseline;gap:.6rem;
  min-width:0;
  font-size:.875rem;line-height:1.7;
  padding-bottom:.5rem;
  border-bottom:1px solid color-mix(in srgb,var(--border) 60%,transparent);
}
/* 标签固定宽度，使所有值左边缘对齐成一条竖线 —— 那是表格可读性的来源。
   用 ch 而不是 rem：它跟着字号走，改字号时不会错位。 */
.pc-profile-meta li>strong,
.pc-profile-meta li>em{
  flex:0 0 5.5em;
  font-style:normal;font-weight:500;
  color:var(--muted-foreground);
}
.pc-profile-meta li>span{
  min-width:0;overflow-wrap:anywhere;
}
@media (max-width:560px){
  .pc-profile-meta{grid-template-columns:minmax(0,1fr)}
}

/* profile-head —— 姓名与一句话介绍 */
.pc-profile-head{
  margin:.2rem 0 1.6rem;
  padding-bottom:1.1rem;
  border-bottom:1px solid var(--border);
}
.pc-profile-head>p{margin:0}
.pc-profile-head strong{
  display:block;
  font-size:1.7rem;font-weight:600;line-height:1.25;
  letter-spacing:-.01em;color:var(--foreground);
}
.pc-profile-head strong+br{display:none}
/* 一句话介绍用 --muted-foreground。这里原本写的是 --muted（#f3f3f3，背景令牌），
   白底上 1.11:1，整行字等于没写——与顶栏入口那个是同一个错。 */
.pc-profile-head>p{color:var(--muted-foreground);font-size:1rem;margin-top:.35rem}

/* timeline —— 经历 */
.pc-timeline{margin:1.5rem 0 1.8rem}
.pc-timeline>ul{
  list-style:none;margin:0;padding:0 0 0 1.35rem;
  border-left:2px solid color-mix(in srgb,var(--muted) 55%,transparent);
}
.pc-timeline>ul>li{
  position:relative;
  padding:.34rem 0 .34rem .2rem;
  /* 避免打印时在一条经历中间断开 */
  break-inside:avoid;page-break-inside:avoid;
}
/* 每条一个圆点，压在轴线上 */
.pc-timeline>ul>li::before{
  content:"";position:absolute;left:-1.35rem;top:.95rem;
  width:.5rem;height:.5rem;margin-left:-.29rem;
  border-radius:50%;
  background:var(--muted);
}
/* 首条之外用稍暗的点，使最近一条更醒目 */
.pc-timeline>ul>li+li::before{background:color-mix(in srgb,var(--muted) 60%,transparent)}
/* 时间与条目之间用等宽数字对齐，使多条时间成一条竖线 */
.pc-timeline>ul>li code,
.pc-timeline>ul>li>strong:first-child{
  font-variant-numeric:tabular-nums;
  font-weight:600;color:var(--foreground);
}

/* links —— 联系方式的卡片行 */
.pc-links>ul{
  list-style:none;margin:0;padding:0;
  display:flex;flex-wrap:wrap;gap:.6rem;
}
.pc-links>ul>li{margin:0}
.pc-links a{
  display:inline-flex;align-items:center;gap:.45rem;
  padding:.5rem .85rem;
  border:1px solid var(--border);border-radius:.6rem;
  background:color-mix(in srgb,var(--muted) 26%,transparent);
  color:var(--foreground);font-size:.875rem;text-decoration:none;
  transition:border-color .16s ease,background-color .16s ease;
}
.pc-links a:hover{
  border-color:color-mix(in srgb,var(--foreground) 30%,transparent);
  background:color-mix(in srgb,var(--muted) 45%,transparent);
}

@media (max-width:900px){
  .layout-page{grid-template-columns:minmax(0,1fr)}
  .page{padding:1.9rem 1.5rem 2.2rem}
}
@media (max-width:560px){
  /* 窄屏改为上下堆叠居中：并排的头像与名字在手机上会把名字挤成两三个字一行 */
  .page-avatar{float:none;margin:0 0 1rem;text-align:center}
  .page-avatar img{margin:0 auto;width:5.5rem;height:5.5rem}
  .pc-profile-head{text-align:center}
  .pc-links>ul{justify-content:center}
  /* 友链：手机上单列，申请按钮与说明改成上下排列，避免按钮被挤到说明文字右边。 */
  .friends-grid{grid-template-columns:minmax(0,1fr)}
  .friends-apply{flex-direction:column;align-items:flex-start}
  .friends-form-grid{grid-template-columns:minmax(0,1fr)}
}

/* 打印：这一页最常见的动作就是打出来或存成 PDF。
   去掉所有页面家具，保留内容版式，并把链接展开为「标签 (地址)」——
   印在纸上的链接点不开，不写出地址就等于没给。 */
@media print{
  .topbar,.footer,.ask-fab,.ask-panel,.ask-backdrop,.rail,.graph-fab{display:none !important}
  .backdrop{display:none}
  .shell{min-height:0}
  .layout,.layout-page{display:block;max-width:none;padding:0;margin:0}
  .page{border:0;box-shadow:none;background:none;padding:0}
  .page-avatar img{border-color:#999}
  /* 链接展开。只对正文里的链接，不含已经带了地址的容器链接。 */
  .page-body a[href^="http"]::after{
    content:" (" attr(href) ")";
    font-size:.8125em;color:#555;word-break:break-all;
  }
  .pc-links a::after{content:none}
  .pc-timeline>ul{border-left-color:#999}
  .pc-timeline>ul>li::before{background:#999}
  .pc-links a{border-color:#999;background:none}
  /* 友链：纸上的复制按钮没有意义；卡片去掉底色与悬停装饰，只留边框与链接文字；
     ↗ 也去掉——打印样式已经把正文链接展开成「文字 (地址)」，卡片本身就是地址。 */
  .friends-copy{display:none}
  /* 纸上的申请表单没有意义：它不是内容，也没法填。动画遮罩同理。 */
  .friends-form-wrap,.warp-flight{display:none}
  .friend-card{border-color:#999;background:none}
  .friend-name::after{content:none}
  h1,h2,h3{break-after:avoid;page-break-after:avoid}
  img,table,pre,.callout,.pc,.friend-card{break-inside:avoid;page-break-inside:avoid}
  @page{margin:1.6cm}
}

/* ── 移动端阅读布局:边缘书签 + 抽屉 ──────────────────────────────────── */
/* 作用域严格限定在阅读页(body.is-post / body.is-page)。
   首页不参与:它的侧栏是内容本身(目录树、日历、热门),而不是阅读时可以临时让开的东西。

   为什么侧栏直接变成抽屉,而不是把内容复制进新的抽屉容器:
   那些内容已经由服务端渲染了一份,复制就意味着两处要保持同步;
   而 position:fixed 加一个 transform 就能让同一份 DOM 换一种呈现,没有第二份可走散的东西。 */

/* 书签本体。
   绑定在屏幕边缘的垂直中线，只露出一条极窄的透明热区与一个 V 型箭头。
   旧版是一块带边框、带磨砂的实心方块 —— 它确实「看得见」，但也确实压住了正文的一角，
   而它要说的只有一句话：这边能拉开。
   于是改成：底完全透明，箭头静止 38% 不透明，指上去升到 95% 并铺一层极淡的底色。
   热区仍是 1.5rem × 2.5rem，比箭头大得多 —— 看得小，点得到。
   左书签已经撤掉：全局目录的入口挪到了底部那条胶囊的「山」上，
   同一个页面不再需要两个通往目录的入口。 */
.fns-tab{
  display:none;                 /* 桌面端不渲染；断点内才显示。 */
  /* 层序：遮罩 57、抽屉 58、书签 59。
     书签必须在遮罩之上 —— 抽屉打开时这一侧要保持可点，
     否则打开之后就只能靠点遮罩退出，而遮罩在窄屏上只剩两侧窄条。 */
  position:fixed;top:50%;z-index:59;
  align-items:center;justify-content:center;
  width:1.5rem;height:2.5rem;
  padding:0;
  border:0;background:transparent;
  color:var(--muted-foreground);
  opacity:.48;
  cursor:pointer;
  transform:translateY(-50%);
  transition:opacity .2s ease,background-color .2s ease,
             transform .34s cubic-bezier(.22,1,.36,1);
}
.fns-tab-r{right:0;border-radius:.6rem 0 0 .6rem}
.fns-tab:hover,.fns-tab:focus-visible{
  opacity:.95;
  background:color-mix(in srgb,var(--foreground) 6%,transparent);
}
.fns-tab:active{color:var(--foreground);opacity:1}
.fns-tab:focus-visible{outline:2px solid var(--primary);outline-offset:-2px}
.fns-tab-ico{display:inline-flex;width:1rem;height:1rem}
.fns-tab-ico svg{width:100%;height:100%}

/* 遮罩。 */
.fns-scrim{
  display:none;
  position:fixed;inset:0;z-index:57;
  background:color-mix(in srgb,var(--foreground) 26%,transparent);
  opacity:0;
  /* 关闭态:不模糊、不拦点击。
     这两条不是「顺手加的保险」—— 没有它们时,一个 opacity:0 的遮罩仍然会被合成,
     backdrop-filter 会继续作用于身后的一切,而 pointer-events 默认是 auto。
     表现就是「没开抽屉,整页却是糊的,而且点哪儿都没反应」。 */
  -webkit-backdrop-filter:none;backdrop-filter:none;
  pointer-events:none;
  /* 把绘制与模糊限制在这个盒子里,不让它扩散到同级的固定层。 */
  contain:paint;
  transition:opacity .3s ease,backdrop-filter .3s ease;
}
.fns-scrim[hidden]{display:none}

@media (max-width:860px){
  /* ── 顶栏让位给透明的顶部操作区 ─────────────────────────────────── */
  /* 阅读页隐藏品牌与面包屑:屏幕窄到只能容下一行时,「你在哪」不如「能去哪」重要,
     而面包屑在文章页的标题上方已经重复了一次。 */
  body.is-post .topbar,
  body.is-page .topbar{display:none}

  /* ── 书签与遮罩 ─────────────────────────────────────────────────── */
  body.is-post .fns-tab,
  body.is-page .fns-tab{display:inline-flex}
  /* 首页也启用遮罩：它的目录由底部那条 dock 的中间按钮打开，
     与阅读页的边缘书签是同一套抽屉机制，只是入口换了位置。 */
  body.is-post .fns-scrim,
  body.is-page .fns-scrim,
  body.is-home .fns-scrim{display:block}
  body.is-post .fns-scrim[hidden],
  body.is-page .fns-scrim[hidden],
  body.is-home .fns-scrim[hidden]{display:none}

  /* 抽屉打开时,被点的那一侧书签让开 —— 它此刻的位置正是抽屉的边缘,
     留着它会压在抽屉上,变成一条无处可点的窄条。另一侧保持可见,以便直接切换。 */
  body.drawer-nav .fns-tab-l{opacity:0;pointer-events:none;transform:translateY(-50%) translateX(-115%)}
  body.drawer-toc .fns-tab-r{opacity:0;pointer-events:none;transform:translateY(-50%) translateX(115%)}

  /* ── 侧栏变成抽屉 ───────────────────────────────────────────────── */
  /* 首页三条（目录 / 热门 / 活跃），文章页两条（全局目录 / 本页大纲）。
     全部共用同一条遮罩与同一个 class 名，任何时候 body 上只有一个 drawer class ——
     互斥不是靠两个布尔值互相让步，而是靠「只可能存在一个」这条结构约束。
     首页右栏里同时住着活跃度与热门两块，打开哪一条由 body 上的 class 决定只显示哪一块。 */
  /* ── 底部 sheet ─────────────────────────────────────────────────────────
     五个面板全部从底部升起。旧的左右抽屉在拇指区之外：右手持机时，
     从右侧滑出的抽屉要跨过整个屏幕去够，而底部本来就已经有一条常驻胶囊。
     方向改成自下而上之后，入口与面板在同一个拇指半径内， gestured 也连贯。 */
  body.is-post .aside,body.is-page .aside,body.is-home .aside,
  body.is-post .rail,body.is-page .rail,body.is-home .rail{
    /* display 必须显式写回。本断点前面有一条 .aside,.rail{display:none} 收掉了侧栏,
       只改 position 会得到一个「fixed 但不可见」的 sheet。 */
    display:block;
    position:fixed;left:0;right:0;bottom:0;top:auto;z-index:58;
    width:auto;max-width:none;margin:0;
    border-radius:1.35rem 1.35rem 0 0;
    /* 顶部多留一点：那一圈是拖拽热区与抓手，正文不该顶到圆角上。
       底部留出胶囊的高度：胶囊在 sheet 之上，是切换面板的入口，不能藏起来；
       那就让内容在它上方停住，而不是滑到它底下。 */
    padding:1.65rem .95rem calc(5rem + env(safe-area-inset-bottom,0px));
    overflow-y:auto;
    background:var(--card);
    box-shadow:0 -16px 48px rgba(0,0,0,.2);
    /* 与页面其它动效同一条缓动曲线,使 sheet 与胶囊读起来是一次动作。 */
    transition:transform .42s cubic-bezier(.22,1,.36,1);
    overscroll-behavior:contain;
    -webkit-overflow-scrolling:touch;
    /* 自成合成层。遮罩的 backdrop-filter 在移动端 WebKit 上会把同级的 fixed 元素
       一起卷进它的合成组,sheet 的文字因此也跟着糊掉 —— 这几个属性把 sheet 摘出来。 */
    isolation:isolate;
    will-change:transform;
  }
  /* 关闭态一律往下退场，不再分左右。 */
  body.is-post .aside,body.is-page .aside,body.is-home .aside,
  body.is-post .rail,body.is-page .rail,body.is-home .rail{
    transform:translateY(101%);
  }

  /* 抓手：一道 2.5rem 宽的圆角短横，只出现在可拖的三个 sheet 上。
     用 ::before 而不是新增 DOM —— 它没有任何语义，加节点只会让模板更难读。

     但这个盒子本身是顶部 56px 的整条透明热区，短横只是画在里面的一个背景图。
     原因是 touch-action：手指按在抽屉顶部空白处时，浏览器会把竖向滑动理解成页面滚动，
     随即发出 pointercancel，拖拽半途被取消、面板弹回原位 —— 表现就是「抽风」。
     touch-action 只能作用于被触摸的那个盒子，所以热区必须是一个真实可命中的元素，
     而不是一条 4px 的线。56px 与脚本里的 DRAG_ZONE 对齐，那里本来就是抓手的范围。 */
  body.is-post .aside::before,
  body.is-page .aside::before,
  body.is-home .aside::before,
  body.is-post .rail::before{
    content:"";position:absolute;left:0;right:0;top:0;height:56px;
    touch-action:none;cursor:grab;
    background:linear-gradient(var(--border),var(--border)) center .62rem/2.5rem .25rem no-repeat;
  }

  /* 长内容：三档可拖。--sheet-h 由脚本写入，初值 40%。 */
  body.is-post .aside,body.is-page .aside,body.is-home .aside,
  body.is-post .rail{
    height:var(--sheet-h,40dvh);
    max-height:92dvh;
    /* 拖动时不要有过渡，否则手指和面板之间会有一层延迟。 */
    transition:transform .42s cubic-bezier(.22,1,.36,1),height 0s;
  }
  body.is-post .aside.is-dragging,body.is-page .aside.is-dragging,body.is-home .aside.is-dragging,
  body.is-post .rail.is-dragging{
    transition:transform .42s cubic-bezier(.22,1,.36,1),height 0s;
  }
  /* 松手后吸附到档位时才需要过渡。 */
  body.is-post .aside.is-snapping,body.is-page .aside.is-snapping,body.is-home .aside.is-snapping,
  body.is-post .rail.is-snapping{
    transition:height .3s cubic-bezier(.22,1,.36,1);
  }

  /* 短内容：热门与活跃只有几行，高度随内容，不给拖拽 —— 拉上去还是那么高，
     那种「拉不动」比不能拉更像故障。 */
  body.is-home .rail{
    height:auto;max-height:92dvh;
  }
  /* 首页右栏里住着两块，打开哪一块由 body 上的 class 决定只显示哪一块。 */
  /* 抽屉里的卡片不再需要自己的边框与阴影 —— 它们现在住在一个已经有边界的容器里。 */
  body.is-post .aside>.panel,body.is-page .aside>.panel,
  body.is-post .rail>.panel,body.is-page .rail>.panel,body.is-home .rail>.panel{
    position:static;box-shadow:none;border:0;background:transparent;
  }
  body.drawer-nav .aside{transform:none}
  body.drawer-toc .rail,
  body.drawer-live .rail{transform:none}

  /* 遮罩的打开态。基础规则给的是 opacity:0(为了能过渡),
     这里必须显式设回 1 —— 否则遮罩「显示」却完全透明,
     抽屉看起来像浮在正文上,而不是把正文压到后面去。 */
  body.drawer-nav .fns-scrim,
  body.drawer-toc .fns-scrim,
  body.drawer-live .fns-scrim{
    opacity:1;pointer-events:auto;
    -webkit-backdrop-filter:blur(2px);backdrop-filter:blur(2px);
  }

  /* ── 正文占满全宽,顶部留出操作区 ───────────────────────────────── */
  body.is-post .layout,body.is-page .layout{
    grid-template-columns:minmax(0,1fr);
    /* 顶部只留一点呼吸，不再给悬浮钮让位。
       3.5rem 是「顶部有两个圆形按钮」时期的通行费；钮搬进底部胶囊之后，
       这 56px 从顶到底全是空的（实测 layoutPadTop=56、标题也从 56 开始）。
       1.5rem 够放下标题与屏幕边缘的间距，安全区照旧。 */
    padding:calc(1.5rem + env(safe-area-inset-top,0px)) .9rem 3rem;
  }

  /* ── 顶部操作区:左图谱、右问答,透明 ───────────────────────────── */
  /* 不使用包裹容器:两个按钮各自是 fixed 且只有自身大小,它们之间与四周的空白天然可滑。
     一个 pointer-events:none 的空壳做不到更多,只会多一层没有内容的 DOM。 */
  body.is-post #graph-root,
  body.is-page #graph-root{display:block}   /* 本断点内原本整体隐藏。 */

  .graph-fab,.ask-fab{
    top:calc(.55rem + env(safe-area-inset-top,0px));
    bottom:auto;
    padding:.5rem;
    border-radius:50%;
    background:color-mix(in srgb,var(--card) 62%,transparent);
  }
  /* 顶部只剩图标:窄屏上文字会把按钮撑到互相挤压,而这两个图标已经是通用形状。 */
  .graph-fab .graph-fab-txt,
  .ask-fab .ask-fab-txt{display:none}
  .graph-fab{left:.85rem;right:auto}
  .ask-fab{right:.85rem;left:auto}

  /* 图谱面板:居中浮层,四周留边。
     桌面端它是右下角的停靠卡片;窄屏上那个位置既放不下图,也和两个书签抢地方。
     居中并留边之后,图的可用宽度是屏幕减去两侧边距,而书签仍然露在两侧。 */
  /* 图谱也是底部 sheet，与目录/大纲/热门/活跃同一套动作语言：
     自下而上升起、顶部抓手、三档可拖、内部滚动。
     画布需要高度，所以默认开在 92% 而不是 40% —— 半屏的图什么都看不清。 */
  /* 92dvh 改成 86dvh：面板原来几乎顶到屏幕顶端，遮罩只剩上面 68px，
     而「点外面收起」恰恰要落在那一小条上 —— 手指点十次有七次落在面板内部，
     于是这个手势看起来时灵时不灵。留出 14dvh，遮罩才是一个能瞄准的目标。 */
  #graph-root .graph-panel{
    right:0;left:0;bottom:0;top:auto;
    width:auto;max-width:none;
    height:var(--sheet-h,86dvh);max-height:92dvh;
    /* 同样给胶囊留位：图的底部控件不该被压在胶囊下。 */
    padding:1.65rem .6rem calc(5rem + env(safe-area-inset-bottom,0px));
    border-radius:1.35rem 1.35rem 0 0;
    transform:translateY(101%);
    transform-origin:50% 100%;
    isolation:isolate;
    overflow-y:auto;
    overscroll-behavior:contain;
    transition:transform .42s cubic-bezier(.22,1,.36,1);
  }
  /* 工具条粘在顶部。
     面板在窄屏上是 overflow-y:auto 的整页滚动容器，图本身就有 18rem，
     加上说明文字，往下看一眼再想收起时，那颗按钮已经随内容滚出视口了 ——
     读者点的是它原来所在位置的空白，于是判定「收起没用」。
     桌面端没有这个问题：那里的面板按内容自然高度显示，从不滚动。 */
  #graph-root .graphcard-tools{
    position:sticky;top:0;z-index:3;
    /* sticky 需要自己的底色，否则滚上来的图会从按钮之间透过去。 */
    background:var(--card);
    backdrop-filter:none;-webkit-backdrop-filter:none;
  }
  /* 抓手只画在可拖的三个面板上；图谱复用同一形态，保持视觉一致。 */
  #graph-root .graph-panel::before{
    content:"";position:absolute;left:50%;top:.62rem;
    width:2.5rem;height:.25rem;margin-left:-1.25rem;
    border-radius:999px;background:var(--border);
  }
  /* 打开态：桌面那条 .gr-in .graph-panel{transform:none} 会把它拉回原点，
     这里显式落到底。 */
  #graph-root.gr-in .graph-panel{
    transform:none;
  }
  #graph-canvas{height:auto;flex:1;min-height:0}

  /* 工具条恢复。
     现有规则以「桌面端专用控件在小屏上消失」为由收掉了它,
     但那条理由在这里不成立:窄屏更需要全屏,深度滑条在手机上也一样可调。 */
  .graphcard-tools{display:flex}
  /* 居中浮层,四角全圆。
     原来的 border-radius 是「上圆下平」—— 那是给贴屏幕底部的抽屉写的。
     面板移到顶部悬浮之后,下面两角就成了露在外面的直角。 */
  .ask-panel{
    right:.6rem;left:.6rem;
    top:calc(3.4rem + env(safe-area-inset-top,0px));bottom:auto;
    width:auto;height:min(74vh,38rem);
    border-radius:1.15rem;
    transform-origin:50% 0%;
    isolation:isolate;
  }
}

/* 抽屉打开时锁滚动由脚本设置 body.style.overflow,这里不重复。
   但需保证 iOS 上循环滚动不会穿透到 body。 */
body.drawer-nav,body.drawer-toc{overscroll-behavior:contain}

/* ── 图片灯箱 ────────────────────────────────────────────────────────────────
   层级取 90：高于问答面板(60)与图谱层，因为看图时它必须是唯一可交互的表面。
   舞台的 left/top/width/height 由脚本动画(FLIP)，因此过渡只写这几个属性；
   用 transform 会让圆角随缩放变形，这一点在脚本注释里说明了。
   ─────────────────────────────────────────────────────────────────────────── */
html.lb-lock{overflow:hidden}

.lb-root{
  position:fixed;inset:0;z-index:90;
  -webkit-tap-highlight-color:transparent;
}
.lb-backdrop{
  position:absolute;inset:0;
  background:color-mix(in srgb,#0c0d0e 86%,transparent);
  -webkit-backdrop-filter:blur(6px);backdrop-filter:blur(6px);
  opacity:0;transition:opacity .3s ease;
}
.lb-root.lb-in .lb-backdrop{opacity:1}

.lb-stage{
  position:absolute;overflow:hidden;
  background:transparent;
  border-radius:12px;
  /* contain:paint 让内部缩放不溢出圆角裁切区 */
  contain:paint;
  transition:left .34s cubic-bezier(.22,1,.36,1),top .34s cubic-bezier(.22,1,.36,1),
    width .34s cubic-bezier(.22,1,.36,1),height .34s cubic-bezier(.22,1,.36,1),
    border-radius .34s ease,opacity .18s ease,transform .2s ease;
  touch-action:none;
  cursor:grab;
}
.lb-stage:active{cursor:grabbing}
/* 切图时整体淡出再淡入，关闭才走几何回弹 */
.lb-stage.lb-swap{opacity:0}

.lb-img{
  display:block;width:100%;height:100%;object-fit:contain;
  opacity:0;transition:opacity .26s ease;
  transform-origin:50% 50%;
  will-change:transform;
  -webkit-user-select:none;user-select:none;
  pointer-events:auto;
}
.lb-img.lb-ready{opacity:1}

/* 骨架只在图片尚未解码完成时可见(慢网、点开还在加载的图)；
   正常路径下缩略图早已缓存，这一层会立即淡出。 */
.lb-shimmer{
  position:absolute;inset:0;border-radius:inherit;
  background:linear-gradient(100deg,
    color-mix(in srgb,#ffffff 8%,transparent) 20%,
    color-mix(in srgb,#ffffff 22%,transparent) 40%,
    color-mix(in srgb,#ffffff 8%,transparent) 60%);
  background-size:220% 100%;
  animation:lb-shine 1.15s linear infinite;
  opacity:1;transition:opacity .3s ease;
  pointer-events:none;
}
.lb-shimmer.lb-off{opacity:0}
@keyframes lb-shine{from{background-position:120% 0}to{background-position:-120% 0}}

.lb-bar{
  position:absolute;left:50%;bottom:calc(1.4rem + env(safe-area-inset-bottom,0px));
  transform:translateX(-50%);
  display:flex;align-items:center;gap:.55rem;
  padding:.35rem .5rem;border-radius:999px;
  background:color-mix(in srgb,#1a1b1c 72%,transparent);
  -webkit-backdrop-filter:blur(10px);backdrop-filter:blur(10px);
  opacity:0;transition:opacity .3s ease .06s;
}
.lb-root.lb-in .lb-bar{opacity:1}

.lb-btn{
  display:inline-flex;align-items:center;justify-content:center;
  width:2.1rem;height:2.1rem;padding:0;
  border:0;border-radius:50%;
  background:color-mix(in srgb,#ffffff 12%,transparent);
  color:#f2f2f0;cursor:pointer;
  transition:background .18s ease,transform .18s ease,opacity .18s ease;
}
.lb-btn svg{width:1.15rem;height:1.15rem}
.lb-btn:hover{background:color-mix(in srgb,#ffffff 22%,transparent)}
.lb-btn:active{transform:scale(.93)}

.lb-close{
  position:absolute;right:calc(1rem + env(safe-area-inset-right,0px));
  top:calc(1rem + env(safe-area-inset-top,0px));
  width:2.35rem;height:2.35rem;
  background:color-mix(in srgb,#1a1b1c 66%,transparent);
  -webkit-backdrop-filter:blur(10px);backdrop-filter:blur(10px);
  opacity:0;transition:opacity .3s ease .06s,background .18s ease,transform .18s ease;
}
.lb-root.lb-in .lb-close{opacity:1}

.lb-count{
  min-width:3.2rem;text-align:center;
  font-size:.75rem;font-variant-numeric:tabular-nums;
  color:color-mix(in srgb,#f2f2f0 78%,transparent);
}

@media (max-width:860px){
  .lb-bar{bottom:calc(1rem + env(safe-area-inset-bottom,0px))}
  .lb-close{right:calc(.7rem + env(safe-area-inset-right,0px));top:calc(.7rem + env(safe-area-inset-top,0px))}
}
@media (prefers-reduced-motion:reduce){
  .lb-backdrop,.lb-stage,.lb-img,.lb-shimmer,.lb-bar,.lb-btn,.lb-close{transition:none}
  .lb-shimmer{animation:none}
}

/* ── 资料书架 ───────────────────────────────────────────────────────── */
/* 封面墙。列宽用 auto-fill 而不是写死断点：一张封面的可读宽度下限是 15rem，
   屏幕能放下几张就排几张，中间不需要任何一次性数字。 */
.shelf{max-width:78rem;margin:0 auto;padding:1.75rem var(--layout-pad) 3.5rem;width:100%}
.shelf-head{margin:0 0 1.7rem}
.shelf-h1{font-size:1.5rem;font-weight:700;letter-spacing:-.02em;margin:0 0 .3rem}
.shelf-sub{font-size:.8125rem;color:var(--muted-foreground);margin:0}

/* 一条栏目一条轨道，横向滑动。13 本排成网格要占四行，纵向太长；
   横向轨道一屏能扫到四五本，其余滑一下就到。 */
.shelf-col{margin:0 0 1.5rem}
.shelf-col-head{display:flex;align-items:baseline;gap:.55rem;margin:0 0 .7rem}
.shelf-col-t{font-size:.95rem;font-weight:600;letter-spacing:.01em;color:var(--foreground);margin:0}
.shelf-col-n{font-size:.75rem;color:var(--muted-foreground);font-variant-numeric:tabular-nums}
.shelf-rail{
  display:flex;gap:1.05rem;
  overflow-x:auto;overflow-y:hidden;
  scroll-snap-type:x proximity;
  scroll-padding-inline-start:.15rem;
  padding:.2rem .15rem 1rem;
  -webkit-overflow-scrolling:touch;
  overscroll-behavior-x:contain;
}
.shelf-rail .shelf-card{flex:0 0 12.5rem;width:12.5rem;scroll-snap-align:start}
.shelf-rail::-webkit-scrollbar{height:6px}
.shelf-rail::-webkit-scrollbar-track{background:transparent}
.shelf-rail::-webkit-scrollbar-thumb{
  background:color-mix(in srgb,var(--muted-foreground) 26%,transparent);border-radius:3px}
.shelf-rail::-webkit-scrollbar-thumb:hover{
  background:color-mix(in srgb,var(--muted-foreground) 42%,transparent)}
@media (max-width:860px){
  .shelf-rail .shelf-card{flex:0 0 10.2rem;width:10.2rem}
  .shelf-rail{gap:.8rem}
}
/* 旧的网格容器已不再渲染，保留选择器只为兼容缓存中的旧页面结构。 */
.shelf-grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(15rem,1fr));gap:1.7rem 1.4rem}
.shelf-card{display:block;text-decoration:none;color:inherit;animation:shelf-in .5s cubic-bezier(.22,1,.36,1) both}
@keyframes shelf-in{from{opacity:0;transform:translateY(10px)}to{opacity:1;transform:none}}
.shelf-card:nth-child(1){animation-delay:40ms}
.shelf-card:nth-child(2){animation-delay:80ms}
.shelf-card:nth-child(3){animation-delay:120ms}
.shelf-card:nth-child(4){animation-delay:160ms}
.shelf-card:nth-child(5){animation-delay:200ms}
.shelf-card:nth-child(6){animation-delay:240ms}
.shelf-card:nth-child(7){animation-delay:280ms}
.shelf-card:nth-child(8){animation-delay:320ms}
.shelf-card:nth-child(n+9){animation-delay:360ms}

/* 封面盒。hover 时整本书抬起、书影加深、封面图轻微推近 —— 三件事同时发生，
   读起来是「把这本书从架上拿起来了一点」，而不是三个独立的效果。 */
.shelf-cover{
  position:relative;aspect-ratio:1/1.414;border-radius:.8rem;overflow:hidden;
  background:var(--card);border:1px solid var(--border);box-shadow:var(--shadow-sm);
  transform-origin:50% 100%;
  transition:transform .34s cubic-bezier(.22,1,.36,1),box-shadow .34s ease,border-color .22s ease;
}
.shelf-card:hover .shelf-cover{
  transform:translateY(-7px) scale(1.015);
  box-shadow:0 20px 42px -20px rgba(0,0,0,.5);
  border-color:color-mix(in srgb,var(--foreground) 20%,transparent);
}
.shelf-card:active .shelf-cover{transform:translateY(-2px) scale(1.005);transition-duration:.12s}
.shelf-cover img{
  position:absolute;inset:0;width:100%;height:100%;object-fit:cover;z-index:1;
  transition:transform .55s cubic-bezier(.22,1,.36,1);
}
.shelf-card:hover .shelf-cover img{transform:scale(1.045)}
/* 没有封面（或渲染失败被移除）时的兜底：一块渐变书壳，书名竖排居中。
   它必须自己就成立 —— 缺图不是一种错误状态，而是常见状态。 */
.shelf-jacket{
  position:absolute;inset:0;display:flex;align-items:center;justify-content:center;padding:1.3rem;
  text-align:center;
  background:linear-gradient(158deg,color-mix(in srgb,var(--primary) 13%,var(--card)) 0%,var(--card) 68%);
}
.shelf-jacket span{
  font-size:.9375rem;font-weight:600;line-height:1.55;color:var(--foreground);
  display:-webkit-box;-webkit-line-clamp:4;-webkit-box-orient:vertical;overflow:hidden;
}
/* 一道斜向高光。只在 hover 出现，给「纸面被转过一个角度」一点依据。 */
.shelf-sheen{
  position:absolute;inset:0;z-index:2;pointer-events:none;opacity:0;
  background:linear-gradient(118deg,rgba(255,255,255,.55) 0%,rgba(255,255,255,0) 44%);
  transition:opacity .34s ease;
}
.shelf-card:hover .shelf-sheen{opacity:.55}

.shelf-info{padding:.72rem .12rem 0}
.shelf-title{
  font-size:.9375rem;font-weight:600;line-height:1.45;margin:0 0 .22rem;
  display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical;overflow:hidden;
}
.shelf-author{font-size:.8125rem;color:var(--muted-foreground);margin:0 0 .3rem}
.shelf-note{
  font-size:.8125rem;line-height:1.65;color:var(--muted-foreground);margin:0 0 .42rem;
  display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical;overflow:hidden;
}
.shelf-foot{display:flex;justify-content:space-between;gap:.5rem;font-size:.6875rem;
  color:var(--muted-foreground);font-variant-numeric:tabular-nums}

.shelf-empty{padding:3.5rem 1rem;text-align:center;color:var(--muted-foreground);font-size:.875rem}
.shelf-empty p{margin:0 0 .5rem}
.shelf-empty-hint{font-size:.8125rem}
.shelf-empty code{background:var(--muted);padding:.12em .4em;border-radius:.25rem;
  font-size:.95em;color:var(--foreground)}

/* ── 阅读器 ─────────────────────────────────────────────────────────── */
/* 一次一张纸。整页固定，绝不滚动外层：滚动只发生在舞台内部，
   这样缩放以后（用的是 zoom，会重排）原生滚动仍然是对的。 */
body.is-reader{overflow:hidden}
.reader{
  position:fixed;inset:0;display:flex;flex-direction:column;
  background:var(--background);z-index:40;
  animation:reader-in .44s cubic-bezier(.22,1,.36,1) both;
}
@keyframes reader-in{from{opacity:0;transform:scale(.945)}to{opacity:1;transform:none}}
.reader.is-closing{animation:none;opacity:0;transform:scale(.965);
  transition:opacity .24s ease,transform .24s cubic-bezier(.22,1,.36,1)}

.reader-bar{
  display:flex;align-items:center;gap:.7rem;padding:.55rem .85rem;flex:none;z-index:5;
  border-bottom:1px solid var(--border);
  background:color-mix(in srgb,var(--card) 80%,transparent);
  -webkit-backdrop-filter:blur(10px);backdrop-filter:blur(10px);
}
.reader-back{
  width:34px;height:34px;flex:0 0 34px;border-radius:.6rem;
  display:flex;align-items:center;justify-content:center;color:var(--foreground);
  transition:background-color .16s ease,transform .18s cubic-bezier(.22,1,.36,1);
}
.reader-back:hover{background:color-mix(in srgb,var(--muted) 60%,transparent);transform:translateX(-2px)}
.reader-back svg{width:17px;height:17px}
.reader-head{min-width:0;flex:1}
.reader-title{font-size:.875rem;font-weight:600;line-height:1.35;
  white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.reader-by{font-size:.6875rem;color:var(--muted-foreground);
  white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.reader-tools{display:flex;align-items:center;gap:.12rem;flex:none}
.reader-btn{
  width:32px;height:32px;border:0;background:none;border-radius:.5rem;cursor:pointer;
  display:flex;align-items:center;justify-content:center;color:var(--muted-foreground);
  transition:color .16s ease,background-color .16s ease;
}
.reader-btn:hover{color:var(--foreground);background:color-mix(in srgb,var(--muted) 55%,transparent)}
.reader-btn svg{width:16px;height:16px}
.reader-zoom{font-size:.6875rem;color:var(--muted-foreground);min-width:2.7em;text-align:center;
  font-variant-numeric:tabular-nums}

/* 舞台。margin:auto 而不是 justify-content:center —— 放大以后内容溢出时，
   居中的 flex 会把左侧与顶部推到不可滚动的区域外；auto 外边距在溢出时退化为 0。 */
.reader-stage{
  flex:1;min-height:0;display:flex;overflow:auto;padding:1.1rem;
  perspective:1800px;overscroll-behavior:contain;
}
.reader-stack{
  position:relative;margin:auto;
  height:min(100%,calc(100vh - 9rem));
  height:min(100%,calc(100dvh - 9rem));
  aspect-ratio:1/1.414;max-width:100%;
  transform-style:preserve-3d;
}
.reader-sheet{
  position:absolute;inset:0;width:100%;height:100%;object-fit:contain;
  opacity:0;backface-visibility:hidden;will-change:opacity,transform;
  filter:drop-shadow(0 14px 30px rgba(0,0,0,.15));
}
/* 过渡只在翻页期间打开。常驻会让「换 src」也变成一次淡入，读起来像加载而不是翻页。 */
.reader-stack.is-anim .reader-sheet{
  transition:opacity .34s cubic-bezier(.22,1,.36,1),transform .34s cubic-bezier(.22,1,.36,1);
}
.reader-stage.is-zoomed{cursor:grab}
.reader-tail{
  position:absolute;inset:auto 0 0 0;text-align:center;font-size:.6875rem;
  color:var(--muted-foreground);opacity:0;
}

.reader-ctl{
  display:flex;align-items:center;gap:.7rem;padding:.55rem .85rem;flex:none;
  border-top:1px solid var(--border);
  background:color-mix(in srgb,var(--card) 80%,transparent);
  -webkit-backdrop-filter:blur(10px);backdrop-filter:blur(10px);
}
.reader-nav{
  width:36px;height:36px;flex:0 0 36px;border:1px solid var(--border);border-radius:.6rem;
  background:var(--card);color:var(--foreground);cursor:pointer;
  display:flex;align-items:center;justify-content:center;
  transition:background-color .16s ease,opacity .16s ease;
}
.reader-nav:hover:not(:disabled){background:color-mix(in srgb,var(--muted) 55%,transparent)}
.reader-nav:disabled{opacity:.3;cursor:default}
.reader-nav svg{width:16px;height:16px}
.reader-jump{display:flex;align-items:center;gap:.35rem;font-size:.75rem;
  color:var(--muted-foreground);flex:none}
.reader-jump input{
  width:3.4em;padding:.28rem .35rem;text-align:center;font-size:.75rem;
  border:1px solid var(--border);border-radius:.45rem;background:var(--card);color:var(--foreground);
  font-variant-numeric:tabular-nums;
}
.reader-jump input:focus{outline:none;border-color:color-mix(in srgb,var(--primary) 55%,transparent)}
.reader-of{font-variant-numeric:tabular-nums}
/* 进度条外面套一层 22px 的命中区：2px 的线好看，但手指点不中。 */
.reader-track{
  flex:1;height:22px;display:flex;align-items:center;cursor:pointer;
  touch-action:none;
}
.reader-rail{
  width:100%;height:2px;border-radius:2px;overflow:hidden;
  background:color-mix(in srgb,var(--muted) 85%,transparent);
  transition:height .18s ease;
}
.reader-track:hover .reader-rail,.reader-track.is-dragging .reader-rail{height:4px}
.reader-rail i{display:block;height:100%;width:0;border-radius:2px;
  background:color-mix(in srgb,var(--primary) 70%,transparent);
  transition:width .32s cubic-bezier(.22,1,.36,1)}
/* 拖动中不跟随过渡，否则指针和色块会脱节。 */
.reader-track.is-dragging .reader-rail i{transition:none}

/* 桌面端左右翻页。平时不出现，鼠标一动浮上来、停一会儿淡回去——
   一块常驻的半透明按钮会一直压在正文边上。 */
/* 箭头本身不带背景框：一块常驻的灰底方块会像浮在纸边上的控件，
   而一根箭头只是提示「这边可以翻」。位置由 JS 贴着纸边算，不是贴视口边。 */
.reader-arrow{
  position:absolute;top:50%;z-index:6;
  width:56px;height:120px;padding:0;border:0;background:none;cursor:pointer;
  display:flex;align-items:center;justify-content:center;
  color:color-mix(in srgb,var(--foreground) 46%,transparent);
  opacity:0;pointer-events:none;
  transform:translateY(-50%) scale(.9);
  transition:opacity .3s ease,transform .3s cubic-bezier(.22,1,.36,1),color .2s ease;
  filter:drop-shadow(0 1px 4px rgba(0,0,0,.16));
}
.reader-arrow.is-on{opacity:1;pointer-events:auto;transform:translateY(-50%) scale(1)}
.reader-arrow:hover{color:var(--foreground)}
.reader-arrow:active{transform:translateY(-50%) scale(.96)}
.reader-arrow:disabled{opacity:0;pointer-events:none}
.reader-arrow svg{width:38px;height:38px}
@media (hover:none),(max-width:860px){.reader-arrow{display:none}}

.reader-hint{
  position:fixed;left:50%;bottom:4.8rem;z-index:20;pointer-events:none;
  padding:.45rem .85rem;border-radius:.55rem;font-size:.75rem;
  background:color-mix(in srgb,var(--foreground) 88%,transparent);color:var(--background);
  animation:reader-hint-in .2s ease both;
}
@keyframes reader-hint-in{from{opacity:0;transform:translate(-50%,6px)}to{opacity:1;transform:translate(-50%,0)}}

/* 微信里没有「半高浮层」这个状态 —— 点开就是整块对话窗，和豆包一样。

   注意这一条对**所有**微信都生效，包括 Windows 微信的网页窗口：
   那里没有软键盘，面板就该老实铺满一屏，不该留一条背景。
   高度用 calc(100% - 4.6rem) 明确算出来，而不是 top+bottom+height:auto 让浏览器求解 ——
   后者在包含块不确定时会算出比预期小一截的高度，表现就是「面板悬在半空」。
   4.6rem 是底部胶囊占位，面板底边正好停在它上方。

   有软键盘时由 JS 接管并覆盖这三个属性（见 blog_ask_assets.go 的 syncViewport）。
   注意不能写 min-height：它会压过 JS 写的内联 height，把底边顶到键盘下面去。 */
html.is-wx .ask-panel{
  top:0;
  bottom:auto;
  height:calc(100% - 4.6rem);
  min-height:0;
  max-height:none;
}
html.is-wx .ask-panel{left:.45rem;right:.45rem;width:auto}

@media (max-width:860px){
  /* 面板横向铺满、四角留一点缝；纵向位置与高度由 JS 按 visualViewport 写内联样式，
     因为 iOS 键盘弹出时只有视觉视口会变，vh 与 bottom 都不会跟着动。 */
  .ask-panel{
    left:.45rem;right:.45rem;width:auto;height:auto;
    /* 贴底与高度见上文「面板铺到底」。键盘弹出时脚本会覆写内联 top/height。 */
    border-radius:var(--ask-r);
  }
  .ask-cite-x{display:none}
  .shelf{padding:1.1rem .9rem 2.6rem}
  .shelf-h1{font-size:1.25rem}
  .shelf-grid{grid-template-columns:repeat(2,minmax(0,1fr));gap:1.25rem .85rem}
  .shelf-note{display:none}
  .shelf-title{font-size:.875rem}
  .shelf-foot{font-size:.625rem}

  .reader-bar{padding:.45rem .55rem;gap:.5rem}
  .reader-by{display:none}
  .reader-zoom{display:none}
  .reader-btn-fs{display:none}
  .reader-stage{padding:.55rem}
  .reader-stack{
    height:min(100%,calc(100vh - 7rem));
    height:min(100%,calc(100dvh - 7rem));
  }
  .reader-ctl{gap:.5rem;padding:.45rem .55rem;
    padding-bottom:calc(.45rem + env(safe-area-inset-bottom,0px))}
  .reader-hint{bottom:calc(4.2rem + env(safe-area-inset-bottom,0px))}
}
@media (max-width:420px){
  .shelf-grid{grid-template-columns:minmax(0,1fr)}
  .shelf-cover{aspect-ratio:1/1.3}
}
@media (prefers-reduced-motion:reduce){
  .shelf-card{animation:none}
  .shelf-cover,.shelf-cover img,.shelf-sheen{transition:none}
  .reader{animation:none}
  .reader.is-closing{transition:none}
  .reader-stack.is-anim .reader-sheet{transition:none}
  .reader-hint{animation:none}
  .reader-rail,.reader-rail i{transition:none}
  .reader-arrow{transition:none}
}

/* ══════════════════════════════════════════════════════════════════════════
   首页重构（交接-15）：名片页 / 列表页 / 归档页 / 顶栏下拉 / 双层页脚

   数值来自参照站的实测规格（某博客站研究 02–04），只替换 token：
   卡片圆角 16、药丸 8、封面右 60% + 左缘渐隐 + opacity .5→.7、
   年份水印 text-9xl 透明 10%、统计卡三列。
   断点沿用本站唯一的 860px，不引入 768。
   ══════════════════════════════════════════════════════════════════════════ */

/* ── 名片页 ─────────────────────────────────────────────────────────────── */
.card-wrap{
  flex:1;width:100%;max-width:867px;margin:0 auto;
  padding:3rem var(--layout-pad) 4rem;
  display:flex;flex-direction:column;gap:2.5rem;
}
.hero{display:flex;flex-direction:column;align-items:center;text-align:center;gap:.9rem}
.hero-avatar{
  width:144px;height:144px;border-radius:16px;border:1px solid var(--border);
  padding:4px;background:var(--card);box-shadow:var(--shadow-sm);
  display:flex;align-items:center;justify-content:center;overflow:hidden;
}
.hero-avatar img{width:100%;height:100%;object-fit:cover;border-radius:12px}
.hero-avatar svg{width:72px;height:72px;color:var(--muted-foreground)}
/* The portrait is the shortest path to "who is this", so the whole block is a link to the about
   page. Only the anchor variant gains hover/focus affordances; the div fallback used when no
   about page exists keeps the old static look.
   头像是最短的「这是谁」入口，所以整块可点、直达关于页。只有 <a> 变体加悬停/聚焦反馈；
   没有关于页时退回的 <div> 保持原来的静态外观。 */
a.hero-avatar{text-decoration:none;transition:border-color .18s ease,box-shadow .18s ease}
a.hero-avatar:hover{border-color:color-mix(in srgb,var(--border) 35%,var(--foreground));box-shadow:var(--shadow-md)}
a.hero-avatar:focus-visible{outline:2px solid var(--foreground);outline-offset:3px}
.hero-name{margin:.4rem 0 0;font-size:2rem;line-height:1.25;font-weight:700;letter-spacing:-.02em}
.hero-tag{margin:0;font-size:.95rem;line-height:1.7;color:var(--muted-foreground);max-width:34rem}
/* Three stat cards folded into one line inside the hero. The cards cost most of a phone screen
   for three numbers; after the tagline the reader is already in a reading rhythm, so the figures
   belong in that same line of thought rather than in a block of their own.
   三张统计卡收进 hero 的一行：三张卡为三个数字吃掉大半屏，而简介之后读者已经在阅读节奏里，
   这些数字属于同一口气，不该另起一块。 */
.hero-stats{display:flex;flex-direction:column;align-items:center;gap:.3rem;width:100%;max-width:36rem;min-width:0}
.hs-main{margin:0;display:flex;flex-wrap:wrap;justify-content:center;align-items:baseline;width:100%;min-width:0;column-gap:.5rem;row-gap:.05rem;font-size:.8125rem;line-height:1.6;color:var(--muted-foreground)}
.hs-item{white-space:nowrap}
.hs-item b{font-size:1rem;font-weight:600;color:var(--foreground);font-variant-numeric:tabular-nums;letter-spacing:-.01em;margin:0 .12rem}
.hs-dot{color:var(--muted-foreground);opacity:.72}
.pills{display:flex;flex-wrap:wrap;justify-content:center;gap:.5rem;margin-top:.35rem}
.pill{
  display:inline-flex;align-items:center;gap:.45rem;
  padding:.45rem .75rem;font-size:.875rem;font-weight:500;line-height:1;
  border:1px solid var(--border);border-radius:8px;background:var(--muted);
  color:var(--muted-foreground);text-decoration:none;cursor:pointer;
  font-family:inherit;transition:color .15s ease,background .15s ease,border-color .15s ease;
}
.pill b{font-weight:500}
.pill-i{width:14px;height:14px;flex:0 0 14px;opacity:.85}
.pill:hover{color:var(--foreground);background:color-mix(in srgb,var(--muted) 80%,var(--foreground));
  border-color:color-mix(in srgb,var(--border) 40%,var(--foreground))}
.pill:active{transform:translateY(1px)}
/* The 邮箱 pill: hover shows the address, click copies it.
   The wrapper exists only to position the bubble — the pill keeps its own box, or the row would
   reflow the moment one pill gained a parent element.
   邮箱药丸：悬停显示地址，点击复制。
   外壳只为定位气泡——药丸自己的盒子不变，否则某一枚多了父元素就会让整行重排。 */
.pill-wrap{position:relative;display:inline-flex}
.pill-tip{
  position:absolute;left:50%;bottom:calc(100% + 8px);transform:translate(-50%,4px);
  padding:.35rem .6rem;border-radius:8px;border:1px solid var(--border);
  background:var(--card);color:var(--foreground);box-shadow:var(--shadow-md);
  font-size:.75rem;line-height:1.3;font-variant-numeric:tabular-nums;
  white-space:nowrap;pointer-events:none;opacity:0;
  transition:opacity .16s ease,transform .16s ease;z-index:12;
}
/* The bubble always hangs upward. Hanging downward is only needed when the pill row sits near
   the top of a short viewport — and that case is a phone, which has no hover to trigger it.
   气泡固定朝上。需要朝下只在药丸行贴近矮视口顶部时——而那种情况是手机，手机没有悬停可触发。 */
.pill-wrap:hover .pill-tip,.pill-wrap:focus-within .pill-tip{opacity:1;transform:translate(-50%,0)}
.pill-wrap:hover .pill,.pill-wrap:focus-within .pill{
  color:var(--foreground);background:color-mix(in srgb,var(--muted) 80%,var(--foreground));
  border-color:color-mix(in srgb,var(--border) 40%,var(--foreground));
}
.pill.is-copied{border-color:var(--graph-accent,#4b7a43);color:var(--graph-accent,#4b7a43)}
.pill:focus-visible{outline:2px solid var(--foreground);outline-offset:2px}
.pill-toast{
  position:fixed;left:50%;bottom:calc(5.4rem + env(safe-area-inset-bottom,0px));
  transform:translate(-50%,6px);z-index:70;max-width:min(90vw,26rem);
  padding:.5rem .85rem;border-radius:10px;border:1px solid var(--border);
  background:color-mix(in srgb,var(--card) 92%,transparent);
  -webkit-backdrop-filter:blur(10px);backdrop-filter:blur(10px);
  box-shadow:var(--shadow-md);color:var(--foreground);
  font-size:.8125rem;line-height:1.4;text-align:center;
  opacity:0;transition:opacity .2s ease,transform .2s ease;pointer-events:none;
}
.pill-toast.is-on{opacity:1;transform:translate(-50%,0)}

.sec-head{display:flex;align-items:baseline;justify-content:space-between;gap:1rem;margin-bottom:.9rem}
.sec-label{margin:0;font-size:.8125rem;font-weight:600;letter-spacing:.08em;color:var(--muted-foreground);text-transform:uppercase}
.sec-note{font-size:.75rem;color:var(--muted-foreground)}
.kv{display:grid;grid-template-columns:144px 1fr;gap:.55rem 1rem;margin:0}
/* 「关于」卡分两栏：左列是标题与事实，右栏是最近写的那几篇。
   标题移进网格，右栏才能从标题行起跨到事实行，与左列同顶同底。
   右栏只在有最近笔记时出现，没有就退回单栏，卡片不会留一个空位。 */
.kv-split{display:grid;grid-template-columns:minmax(0,1.25fr) minmax(0,1fr);column-gap:2.2rem;row-gap:0;align-items:start}
.kv-split .sec-head{grid-column:1;grid-row:1;margin-bottom:.9rem}
.kv-split .kv{grid-column:1;grid-row:2}
.kv-latest{display:flex;flex-direction:column;gap:.4rem;grid-column:2;grid-row:1 / span 2;padding-left:1.4rem;border-left:1px solid var(--border);color:inherit;min-width:0}
.kv-latest-k{font-size:.75rem;color:var(--muted-foreground);letter-spacing:.08em}
/* The divider between the two columns doubles as the tree's trunk on desktop: each node is
   pinned to the line, the newest filled and the rest hollow, so "recent updates" reads as a
   branch growing off the facts rather than as a second list.
   桌面端分栏的竖线就是树的枝干：节点钉在线上，第一条实心、其余空心，
   「最近更新」读作从事实长出的分枝，而不是另一份列表。 */
.kv-tree .kv-latest-k{display:block;margin-bottom:.78rem}
.kv-tree .tree{list-style:none;margin:.1rem 0 0;padding:0;display:flex;flex-direction:column;gap:.52rem}
.kv-tree .tree-row{position:relative;display:block;text-decoration:none;color:inherit;min-width:0;padding-left:1.05rem}
.kv-tree .tree-node{position:absolute;left:-1.65rem;top:.5em;width:7px;height:7px;border-radius:50%;background:var(--card);border:1px solid var(--muted-foreground);box-sizing:border-box;transition:background .18s,border-color .18s}
.kv-tree li:first-child .tree-node{background:var(--foreground);border-color:var(--foreground)}
.kv-tree .tree-row:hover .tree-node{background:var(--foreground);border-color:var(--foreground)}
.kv-tree .tree-t{display:-webkit-box;-webkit-line-clamp:1;-webkit-box-orient:vertical;overflow:hidden;font-size:.875rem;line-height:1.5;font-weight:500;color:var(--foreground)}
.kv-tree .tree-d{display:block;margin-top:.05rem;font-size:.7rem;line-height:1.4;color:var(--muted-foreground);font-variant-numeric:tabular-nums}
.kv-tree .tree-row:hover .tree-t{opacity:.72}
/* 这张卡的「更多」紧挨着「关于」，不推到右端。
   它是标题的附属词（关于 → 更多），不是这一栏的操作按钮；推到最右边会被读成
   "这一块还有个别的入口"，而读者的视线从「关于」出发根本走不到那儿。
   标题行沿用 .kv 的两栏骨架（144px 标签列 + 1rem 间隔），因此「更多」的左边
   正好落在「Y 染色体」那一列的左边：它是右栏的第一行，而不是标题的尾巴。
   字号、字重、字距与 .sec-label 完全一致：两者是同一行字，只是后半句可点。
   移动端例外：≤860px 两端对齐（见下方媒体查询）。 */
.kv-block .sec-head{
  display:grid;grid-template-columns:144px minmax(0,1fr);
  gap:0 1rem;align-items:baseline;
}
.kv-block .sec-more{
  justify-self:start;
  font-size:.8125rem;font-weight:600;letter-spacing:.08em;
  color:var(--muted-foreground);line-height:inherit;
}
.kv-block .sec-more-a{font-size:inherit;line-height:1}
.sec-more{
  font-size:.78rem;color:var(--muted-foreground);text-decoration:none;
  display:inline-flex;align-items:center;gap:.28rem;
  transition:color .18s;
}
.sec-more:hover{color:var(--foreground)}
.sec-more-a{font-size:.85rem;line-height:1;transition:translate .18s}
.sec-more:hover .sec-more-a{translate:2px 0}
@media (max-width:860px){
  /* Mobile drops the 144px label column, pushes 「更多」 to the right edge, and stacks the
     branch below the facts with a trunk of its own (the desktop divider is now a top border).
     移动端丢掉 144px 标签列，「更多」推到右端；树枝堆到事实下方并自画一根枝干
     （桌面端的分栏竖线此时已变成上边框）。 */
  .kv-split{grid-template-columns:minmax(0,1fr);row-gap:1.1rem}
  .kv-split .sec-head{display:flex;align-items:baseline;justify-content:space-between;gap:1rem;grid-column:1;grid-row:1;margin-bottom:.9rem}
  .kv-split .sec-more{justify-self:auto}
  .kv-split .kv{grid-column:1;grid-row:2}
  .kv-split .kv-latest{grid-column:1;grid-row:3;padding-left:0;padding-top:.9rem;border-left:0;border-top:1px solid var(--border)}
  .kv-tree .kv-latest-k{margin-bottom:0}
  .kv-tree .tree{position:relative}
  .kv-tree .tree::before{content:"";position:absolute;left:.5px;top:.6em;bottom:.45em;width:1px;background:var(--border)}
  .kv-tree .tree-node{left:-3px}
}
.kv-row{display:contents}
.kv dt{margin:0;font-size:.875rem;color:var(--muted-foreground)}
.kv dd{margin:0;font-size:.9375rem;color:var(--foreground);font-weight:500}

/* 首页已改为 hero 统计条（.hero-stats），三张卡不再渲染；这里保留给回滚。
   The home page now folds these figures into the hero strip; this card grid stays only for rollback. */
.stats-row{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:.75rem}
.stat-card{
  border:1px solid var(--border);border-radius:12px;background:var(--card);
  padding:1.1rem 1.15rem;display:flex;flex-direction:column;gap:.3rem;
  box-shadow:var(--shadow-sm);
}
.stat-ico{color:var(--muted-foreground)}
.stat-ico svg{width:16px;height:16px}
.stat-num{font-size:1.75rem;line-height:1.15;font-weight:700;letter-spacing:-.02em;font-variant-numeric:tabular-nums}
.stat-num.stat-date{font-size:1.25rem;font-weight:600}
.stat-label{font-size:.75rem;color:var(--muted-foreground)}
.stat-sub{font-size:.6875rem;color:var(--muted-foreground);opacity:.8}

.act-card .heat{display:grid;grid-auto-flow:column;grid-template-rows:repeat(7,16px);
  grid-auto-columns:16px;gap:3px;justify-content:center;overflow-x:auto;padding:.15rem 0 .5rem}
.act-card .heat .hc{width:16px;height:16px;border-radius:2px;background:var(--muted)}
.act-card .heat .hc.lv1{background:color-mix(in srgb,var(--foreground) 18%,var(--muted))}
.act-card .heat .hc.lv2{background:color-mix(in srgb,var(--foreground) 34%,var(--muted))}
.act-card .heat .hc.lv3{background:color-mix(in srgb,var(--foreground) 55%,var(--muted))}
.act-card .heat .hc.lv4{background:color-mix(in srgb,var(--foreground) 78%,var(--muted))}
.act-card .heat-months{display:grid;grid-template-columns:repeat(var(--weeks),16px);column-gap:3px;
  margin-top:.35rem;justify-content:center;font-size:.625rem;color:var(--muted-foreground)}
.act-card .heat-months i{font-style:normal;overflow:visible;white-space:nowrap;text-align:left}
.act-foot{display:flex;justify-content:space-between;align-items:center;gap:1rem;margin-top:.7rem;
  font-size:.6875rem;color:var(--muted-foreground)}
.heat-legend{display:inline-flex;align-items:center;gap:3px}
.heat-legend i{display:inline-block;width:11px;height:11px;border-radius:2px;background:var(--muted)}
.heat-legend i.lv1{background:color-mix(in srgb,var(--foreground) 18%,var(--muted))}
.heat-legend i.lv2{background:color-mix(in srgb,var(--foreground) 34%,var(--muted))}
.heat-legend i.lv3{background:color-mix(in srgb,var(--foreground) 55%,var(--muted))}
.heat-legend i.lv4{background:color-mix(in srgb,var(--foreground) 78%,var(--muted))}

/* ── 列表页 ─────────────────────────────────────────────────────────────── */
.list-wrap{
  flex:1;width:100%;max-width:1440px;margin:0 auto;
  padding:2.25rem var(--layout-pad) 4rem;
  display:grid;grid-template-columns:minmax(0,860px) 252px;gap:2rem;align-items:start;
}
.list-main{min-width:0}
.list-kicker{
  margin:0 0 1.25rem;font-size:1.75rem;font-weight:600;letter-spacing:-.02em;
  display:flex;align-items:baseline;gap:.6rem;
}
.list-count{font-size:.8125rem;font-weight:400;color:var(--muted-foreground)}
.cards{list-style:none;margin:0;padding:0;display:flex;flex-direction:column;gap:.9rem}

.post-card{
  --tint:color-mix(in srgb,rgb(var(--tint-r,138) var(--tint-g,127) var(--tint-b,111)) 40%,var(--foreground));
  /* 悬停底色从 18% 降到 8%。
     18% 的深色叠在纯白卡片上，会把整张卡明显地压成一块灰——
     指针扫过一列卡片时，每张都「白→灰」跳一次，读起来就是闪。
     8% 仍然能被察觉（静态对比是 rgb(255) → rgb(247,244,244)），但不再是一块色斑。 */
  --tint-bg:color-mix(in srgb,rgb(var(--tint-r,138) var(--tint-g,127) var(--tint-b,111)) 8%,transparent);
  position:relative;border:1px solid var(--border);border-radius:16px;
  background:var(--card);overflow:hidden;
  transition:background-color .22s ease,border-color .22s ease;
}
.post-card:hover{background:var(--tint-bg);border-color:color-mix(in srgb,var(--border) 60%,var(--tint))}
.card-link{display:grid;grid-template-columns:95px minmax(0,1fr);gap:0 1rem;align-items:start;
  position:relative;z-index:1;padding:1.25rem;min-height:168px;text-decoration:none;color:inherit}
.card-link::after{content:"";position:absolute;inset:0;z-index:0}
/* 封面不透明度：日间 .60、悬停 .70（站主 2026-12-05 从三版设计稿里选的 A 版）。
   原来 .42 / .52 把封面压得太淡，读者看不出那是一张图；提到 .60 之后图像的细节回来了，
   而左侧 30% 起的那条渐隐仍然把文字区留干净。
   暗色主题单独收紧一档（见下面的 html.dark 规则）：同样的不透明度，暗底上的图片会更抢眼。 */
.post-card .cover{
  position:absolute;inset-block-start:0;inset-inline-end:0;
  height:100%;width:60%;object-fit:cover;opacity:.60;border-radius:16px;
  -webkit-mask-image:linear-gradient(90deg,transparent 0,rgba(0,0,0,.15) 30%,#000 72%);
  mask-image:linear-gradient(90deg,transparent 0,rgba(0,0,0,.15) 30%,#000 72%);
  transition:opacity .3s ease;pointer-events:none;
}
.post-card:hover .cover{opacity:.70}
/* 暗色下同样一张图会比亮色更亮眼，把这一档调回来一点：.52 / .62。
   实测截图（cover-previews/A-dark-desktop.png）里 .60 已经让第一张卡的文字行与人物头发相接，
   .52 保留了提亮带来的细节，又不越过那条线。 */
html.dark .post-card .cover{opacity:.52}
html.dark .post-card:hover .cover{opacity:.62}
/* 同一档必须再写一遍「跟随系统」：读者不点主题键时 <html> 上没有 dark 类，
   只写 html.dark 的话，这批人看到的仍是亮色版的 .60 —— 正是上面注释判定为
   越过那条线的那一档。 */
@media (prefers-color-scheme:dark){
  html:not(.light) .post-card .cover{opacity:.52}
  html:not(.light) .post-card:hover .cover{opacity:.62}
}
/* Cover loading spinner.
   A cover can be a few hundred KB over a slow link, and until it lands the card shows a tinted
   rectangle with nothing in it — which reads as "this card has no cover" rather than "wait".
   The spinner sits in the cover's lower-right corner, uses the same warm grey as the rest of the
   card, and is removed by script the moment the image resolves (or fails).

   封面加载指示。
   封面在慢链路上可能有几百 KB，落地之前卡片只是一块空的有色矩形——读起来像「这张卡没有封面」
   而不是「等一下」。指示器放在封面右下角，用与其他部分相同的暖灰，并在图片解析完成（或失败）
   的那一刻由脚本移除。 */
.cover-loading{
  position:absolute;right:.9rem;bottom:.9rem;z-index:2;
  width:38px;aspect-ratio:1;display:grid;
  color:var(--muted-foreground);
  background:radial-gradient(farthest-side,currentColor calc(100% - 5px),#0000 calc(100% - 4px) 0);
  -webkit-mask:radial-gradient(farthest-side,#0000 calc(100% - 11px),#000 calc(100% - 10px));
  mask:radial-gradient(farthest-side,#0000 calc(100% - 11px),#000 calc(100% - 10px));
  border-radius:50%;opacity:.75;pointer-events:none;
  animation:coverSpin 2s infinite linear;
  transition:opacity .32s ease;
}
.cover-loading::before,.cover-loading::after{
  content:"";grid-area:1/1;
  background:linear-gradient(currentColor 0 0) center,linear-gradient(currentColor 0 0) center;
  background-size:100% 8px,8px 100%;
  background-repeat:no-repeat;
}
.cover-loading::after{transform:rotate(45deg)}
@keyframes coverSpin{100%{transform:rotate(1turn)}}
.post-card.is-cover-ready .cover-loading{opacity:0}
/* WebGL 网点加载层（站主 2026-12-16 的设计稿）。

   它完全复用 .post-card .cover 的几何：右侧 60% 宽、16px 圆角、同一条左起渐隐遮罩。
   这不是偷懒，而是为了在加载层与图片之间做「零位移交接」：覆盖物与被覆盖物的形状完全一致，
   淡出时不会看到任何一圈位移。

   两层永远只共用一个就绪状态 .is-cover-ready：图片自己的 load 事件与加载动效的完成都会加上它，
   因此老的加载圈与新的网点层同时退场，不会出现两个加载指示打架。 */
.cover-gl{
  position:absolute;inset-block-start:0;inset-inline-end:0;z-index:1;
  height:100%;width:60%;border-radius:16px;pointer-events:none;
  -webkit-mask-image:linear-gradient(90deg,transparent 0,rgba(0,0,0,.15) 30%,#000 72%);
  mask-image:linear-gradient(90deg,transparent 0,rgba(0,0,0,.15) 30%,#000 72%);
  opacity:1;transition:opacity .3s ease;
}
.post-card.is-cover-ready .cover-gl{opacity:0}
/* 正文插图：外层按原图 width/height 算 aspect-ratio，图未落地时盒子已经有正确高度，
   因此加载动效不会引发布局跳动（零 CLS）。img 本体始终留在 DOM 里：
   灯箱要求 target.tagName === 'IMG'，打印也靠它。 */
.img-gl{display:block;position:relative;width:100%;margin:1.1rem 0;overflow:hidden;border-radius:.6rem}
.img-gl>img{display:block;width:100%;height:auto;margin:0;border-radius:inherit}
.img-gl>canvas{
  position:absolute;inset:0;width:100%;height:100%;
  pointer-events:none;transition:opacity .3s ease;
}
.img-gl.is-ready>canvas{opacity:0}
/* 打印：网点层是屏幕上的过渡态，纸上不该出现；图片本体照常打印。 */
@media print{
  .cover-gl,.img-gl>canvas{display:none!important}
}
@media (prefers-reduced-motion:reduce){
  .cover-gl,.img-gl>canvas{transition:none}
}
@media (prefers-reduced-motion:reduce){
  .cover-loading{animation:none}
}
/* Placeholder cover: a warm gradient block carrying the title's first character.
   It exists because only two notes in this vault declare a cover, and a page of plain-text cards
   loses the card rhythm the reference site has. The hue comes from the character, so the block
   varies note by note while staying inside the warm range; a real cover replaces it wholesale. */
.cover-ph{
  position:absolute;inset-block-start:0;inset-inline-end:0;
  height:100%;width:60%;border-radius:16px;pointer-events:none;
  background:linear-gradient(135deg,
    hsl(var(--ph,34) 26% 94%) 0%,
    hsl(var(--ph,34) 22% 88%) 52%,
    hsl(var(--ph,34) 18% 80%) 100%);
  -webkit-mask-image:linear-gradient(90deg,transparent 0,rgba(0,0,0,.18) 28%,#000 70%);
  mask-image:linear-gradient(90deg,transparent 0,rgba(0,0,0,.18) 28%,#000 70%);
  display:flex;align-items:flex-end;justify-content:flex-end;
  padding:.9rem 1.2rem 1rem;
  transition:filter .3s ease;
}
.cover-ph b{
  font-size:3.4rem;line-height:1;font-weight:700;
  color:hsl(var(--ph,34) 30% 32%);opacity:.28;letter-spacing:-.04em;
}
.post-card:hover .cover-ph{filter:saturate(1.15) brightness(.99)}
@media (prefers-color-scheme:dark){
  .cover-ph{background:linear-gradient(135deg,
    hsl(var(--ph,34) 12% 16%) 0%,
    hsl(var(--ph,34) 10% 14%) 55%,
    hsl(var(--ph,34) 8% 11%) 100%)}
  .cover-ph b{color:hsl(var(--ph,34) 22% 82%);opacity:.22}
}
.card-date{display:block;font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;
  font-size:.75rem;color:var(--muted-foreground);min-width:95px;padding:.15rem 0;transition:color .15s ease}
.card-h{margin:.1rem 0 0;font-size:1rem;font-weight:600;line-height:1.5;transition:color .15s ease}
.card-sum{margin:.25rem 0 0;font-size:.875rem;line-height:1.65;color:var(--muted-foreground);
  display:-webkit-box;-webkit-line-clamp:3;-webkit-box-orient:vertical;overflow:hidden;
  padding-inline-end:6rem}
.card-meta{display:flex;flex-wrap:wrap;gap:.75rem;padding-top:.55rem;
  font-size:.75rem;font-style:italic;color:var(--muted-foreground)}
.post-card:hover .card-h,.post-card:hover .card-date{color:var(--tint)}

/* 置顶印章。
   它不浮在封面上：封面右上角是整张图最不透明的地方，一枚小字章压在那里既看不清也抢图。
   放在标题上方、正文列内，占一行很小的位置，读起来是「这篇被作者放在了前面」。 */
.card-pin{
  display:inline-flex;align-items:center;
  margin:0 0 .3rem;
  padding:.05rem .38rem;border-radius:.3rem;
  border:1px solid color-mix(in srgb,var(--primary) 22%,transparent);
  background:color-mix(in srgb,var(--primary) 7%,transparent);
  color:color-mix(in srgb,var(--primary) 78%,var(--muted-foreground));
  font-size:.6875rem;font-weight:600;letter-spacing:.08em;line-height:1.6;
  pointer-events:none;
}
html.dark .card-pin{
  border-color:color-mix(in srgb,var(--primary) 26%,transparent);
  background:color-mix(in srgb,var(--primary) 12%,transparent);
}
/* 跟随系统的暗色：同一枚印章，同一条第三轨。少了它，夜间读者看到的是一枚
   22% / 7% 的淡章，与「置顶」这个语义不匹配。 */
@media (prefers-color-scheme:dark){
  html:not(.light) .card-pin{
    border-color:color-mix(in srgb,var(--primary) 26%,transparent);
    background:color-mix(in srgb,var(--primary) 12%,transparent);
  }
}

.pager{display:flex;flex-wrap:wrap;justify-content:center;gap:4px;margin:2rem 0 0}
.pg{
  display:inline-flex;align-items:center;justify-content:center;
  min-width:36px;height:36px;padding:0 .5rem;border-radius:8px;
  font-size:.875rem;color:var(--muted-foreground);text-decoration:none;
  transition:background .15s ease,color .15s ease;
}
.pg:hover{background:var(--muted);color:var(--foreground)}
.pg.is-on{background:color-mix(in srgb,var(--foreground) 10%,transparent);color:var(--foreground);font-weight:600;cursor:default}
.empty{color:var(--muted-foreground);font-size:.9375rem}

.list-rail{position:sticky;top:calc(var(--topbar-h) + 1rem)}
.card-rail{border:1px solid var(--border);border-radius:12px;background:var(--card);padding:1rem 1.1rem 1.2rem}
.rail-title{margin:0 0 .7rem;font-size:.75rem;font-weight:600;letter-spacing:.08em;
  color:var(--muted-foreground);text-transform:uppercase}
.rec{list-style:none;margin:0;padding:0;display:flex;flex-direction:column;gap:.95rem}
.rec a{display:flex;align-items:baseline;gap:.5rem;justify-content:space-between;
  font-size:.875rem;font-weight:500;line-height:1.5;color:var(--foreground);text-decoration:none}
.rec a:hover{color:var(--tint,var(--foreground));text-decoration:underline;text-underline-offset:2px}
.rec-name{min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.rec-upd{font-size:.6875rem;font-weight:400;color:var(--muted-foreground);
  font-variant-numeric:tabular-nums;flex:0 0 auto}
.rec p{margin:.2rem 0 0;font-size:.75rem;line-height:1.6;color:var(--muted-foreground);
  display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical;overflow:hidden}
.rec-meta{display:block;margin-top:.2rem;font-size:.6875rem;color:var(--muted-foreground);opacity:.8}

/* ── 归档页 ─────────────────────────────────────────────────────────────── */
.arc-wrap{flex:1;width:100%;max-width:900px;margin:0 auto;padding:2.25rem var(--layout-pad) 4rem}
.arc-year{position:relative;padding:2.2rem 0 1rem;border-top:1px solid var(--border)}
.arc-wm{
  position:absolute;inset-inline-start:-.4rem;top:-1.6rem;z-index:0;
  margin:0;font-size:clamp(64px,11vw,128px);line-height:1;font-weight:700;
  color:var(--foreground);opacity:.08;pointer-events:none;user-select:none;
}
.arc-head{position:relative;z-index:1;display:flex;align-items:baseline;gap:.6rem;
  font-size:1rem;font-weight:600;margin-bottom:.8rem}
.arc-n{font-size:.75rem;font-weight:400;color:var(--muted-foreground)}
.arc-list{list-style:none;margin:0;padding:0;display:flex;flex-direction:column;gap:.15rem;position:relative;z-index:1}
.arc-list a{display:grid;grid-template-columns:95px 1fr;gap:1rem;align-items:baseline;
  padding:.3rem 0;text-decoration:none;color:inherit;border-radius:6px;transition:color .15s ease}
.arc-list time{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;
  font-size:.75rem;color:var(--muted-foreground)}
.arc-t{font-size:.9375rem;line-height:1.6}
.arc-list a:hover .arc-t{color:var(--tint,var(--foreground));text-decoration:underline;text-underline-offset:3px}

/* ── 顶栏下拉与移动菜单 ─────────────────────────────────────────────────── */
.brand{text-decoration:none;color:inherit}
.dd{position:relative}
.dd-sum{
  list-style:none;cursor:pointer;display:inline-flex;align-items:center;gap:.25rem;
  padding:.3rem .5rem;border-radius:8px;font-size:.875rem;color:var(--foreground);
  /* A <button>, so the UA border has to be removed explicitly — otherwise a 2px outset frame
     appears around the label and looks like a focus ring that never goes away. */
  /* 这是 <button>，必须显式去掉 UA 边框——否则标签外会出现一圈 2px outset 的框，
     看起来像一个永远不会消失的焦点环。 */
  border:0;background:transparent;font-family:inherit;line-height:1.4;
  transition:background .18s ease;
}
.dd-sum:hover{background:var(--muted)}
.dd-sum:focus-visible{outline:2px solid var(--primary);outline-offset:2px}
.dd-caret{width:12px;height:12px;opacity:.6;transition:transform .18s ease}
.dd[open] .dd-caret{transform:rotate(180deg)}
.dd-body{
  position:absolute;top:calc(100% + .45rem);inset-inline-start:0;z-index:40;
  min-width:210px;padding:.35rem;border:1px solid var(--border);border-radius:12px;
  background:color-mix(in srgb,var(--card) 92%,transparent);
  -webkit-backdrop-filter:blur(12px);backdrop-filter:blur(12px);
  box-shadow:var(--shadow-md);
  display:flex;flex-direction:column;
  /* Two-way motion. Opening has to be visible, so it starts as a 6px drop plus a 2% shrink and
     lands; closing reverses the same path. The visibility switch is delayed on purpose: without
     that delay the panel would disappear before the fade finished, which is the classic
     "menu snaps shut" look. */
  opacity:0;visibility:hidden;transform:translateY(-6px) scale(.98);transform-origin:top left;
  transition:opacity .18s ease,transform .22s cubic-bezier(.22,1,.36,1),visibility 0s linear .22s;
}
.dd.is-open .dd-body{
  opacity:1;visibility:visible;transform:none;
  transition:opacity .18s ease,transform .22s cubic-bezier(.22,1,.36,1),visibility 0s;
}
.dd.is-open .dd-caret{transform:rotate(180deg)}
.dd-body a{
  display:flex;align-items:center;justify-content:space-between;gap:.75rem;
  padding:.4rem .55rem;border-radius:8px;font-size:.875rem;text-decoration:none;color:var(--foreground);
}
.dd-body a:hover{background:var(--muted)}
.dd-n{font-size:.6875rem;color:var(--muted-foreground);font-variant-numeric:tabular-nums}
.burger{display:none;width:36px;height:36px;align-items:center;justify-content:center;
  border:1px solid var(--border);border-radius:8px;background:var(--card);color:var(--foreground);cursor:pointer}
.burger svg{width:16px;height:16px}
/* Theme button. One button, three states, one icon visible at a time — the icon is the state, so
   there is no label to read and no menu to open. */
.theme-btn{
  display:inline-flex;align-items:center;justify-content:center;
  width:32px;height:32px;flex:0 0 32px;border:1px solid transparent;border-radius:8px;
  background:transparent;color:var(--muted-foreground);cursor:pointer;
  transition:background .18s ease,color .18s ease;
}
.theme-btn:hover{background:var(--muted);color:var(--foreground)}
/* 飘雪开关：与 .theme-btn 同尺寸、同圆角、同悬停语汇，紧挨在主题键右侧。
   开启时图标缓慢自转并染上霜蓝，点击时播放一次弹跳旋转。 */
.snow-btn{
  display:inline-flex;align-items:center;justify-content:center;
  width:32px;height:32px;flex:0 0 32px;border:1px solid transparent;border-radius:8px;
  background:transparent;color:var(--muted-foreground);cursor:pointer;
  transition:background .18s ease,color .18s ease,border-color .18s ease,box-shadow .18s ease;
}
.snow-btn:hover{background:var(--muted);color:var(--foreground)}
.snow-ico{
  width:18px;height:18px;display:block;
  transition:transform .28s ease,color .2s ease;
}
.snow-btn:hover .snow-ico{transform:rotate(22deg)}
.snow-btn[data-snow="on"]{
  color:#4a76a8;
  background:color-mix(in srgb,#4a76a8 12%,transparent);
  border-color:color-mix(in srgb,#4a76a8 28%,transparent);
  box-shadow:0 0 0 1px color-mix(in srgb,#4a76a8 10%,transparent);
}
.snow-btn[data-snow="on"] .snow-ico{animation:fns-snow-spin 12s linear infinite}
html.dark .snow-btn[data-snow="on"]{
  color:#93c5fd;
  background:color-mix(in srgb,#93c5fd 16%,transparent);
  border-color:color-mix(in srgb,#93c5fd 30%,transparent);
  box-shadow:0 0 0 1px color-mix(in srgb,#93c5fd 12%,transparent);
}
@media (prefers-color-scheme:dark){
  html:not(.light) .snow-btn[data-snow="on"]{
    color:#93c5fd;
    background:color-mix(in srgb,#93c5fd 16%,transparent);
    border-color:color-mix(in srgb,#93c5fd 30%,transparent);
    box-shadow:0 0 0 1px color-mix(in srgb,#93c5fd 12%,transparent);
  }
}
.snow-btn.is-burst .snow-ico{animation:fns-snow-pop .48s cubic-bezier(.22,1,.36,1)}
@keyframes fns-snow-spin{to{transform:rotate(360deg)}}
@keyframes fns-snow-pop{
  0%{transform:scale(1) rotate(0)}
  45%{transform:scale(1.22) rotate(90deg)}
  100%{transform:scale(1) rotate(180deg)}
}
@media (prefers-reduced-motion:reduce){
  .snow-btn .snow-ico{transition:none;animation:none}
  .snow-btn.is-burst .snow-ico{animation:none}
}
/* 跨年烟花开关：紧贴飘雪按钮右侧，与 .theme-btn / .snow-btn 同尺寸、同圆角、同悬停语汇。
   开启时图标染上暖金辉光，光芒与星火交替闪烁呼吸，点击瞬间播放一次绽放弹跳。 */
.fw-btn{
  display:inline-flex;align-items:center;justify-content:center;
  width:32px;height:32px;flex:0 0 32px;border:1px solid transparent;border-radius:8px;
  background:transparent;color:var(--muted-foreground);cursor:pointer;
  transition:background .18s ease,color .18s ease,border-color .18s ease,box-shadow .18s ease;
}
.fw-btn:hover{background:var(--muted);color:var(--foreground)}
.fw-ico{
  width:18px;height:18px;display:block;
  transition:transform .28s cubic-bezier(.22,1,.36,1),color .2s ease;
}
.fw-btn:hover .fw-ico{transform:scale(1.1) rotate(12deg)}
.fw-btn[data-fireworks="on"]{
  color:#ffd54f;
  background:color-mix(in srgb,#ffd54f 14%,transparent);
  border-color:color-mix(in srgb,#ffd54f 32%,transparent);
  box-shadow:0 0 0 1px color-mix(in srgb,#ffd54f 14%,transparent),0 0 10px color-mix(in srgb,#ffd54f 22%,transparent);
}
.fw-btn[data-fireworks="on"] .fw-rays{animation:fns-fw-pulse 2.6s ease-in-out infinite}
.fw-btn[data-fireworks="on"] .fw-sparks{animation:fns-fw-sparkle 2.2s ease-in-out infinite}
.fw-btn.is-burst .fw-ico{animation:fns-fw-pop .52s cubic-bezier(.22,1,.36,1)}
@keyframes fns-fw-pulse{
  0%,100%{opacity:.45}
  50%{opacity:1}
}
@keyframes fns-fw-sparkle{
  0%,100%{opacity:1}
  50%{opacity:.25}
}
@keyframes fns-fw-pop{
  0%{transform:scale(1) rotate(0)}
  45%{transform:scale(1.28) rotate(-14deg)}
  100%{transform:scale(1) rotate(0)}
}
@media (prefers-reduced-motion:reduce){
  .fw-btn,.fw-ico{transition:none;animation:none}
  .fw-btn:hover .fw-ico{transform:none}
  .fw-btn[data-fireworks="on"] .fw-rays,
  .fw-btn[data-fireworks="on"] .fw-sparks,
  .fw-btn.is-burst .fw-ico{animation:none}
}
/* 基线图标与动画层共用一个 19px 盒子。静态 SVG 的 viewBox 是 16 单位满幅，
   图案铺到 19px 之后墨迹约 14px，与下面缩放过的三份动画同一个视觉尺寸。 */
.theme-btn .ti{display:none;width:19px;height:19px}
.theme-btn[data-mode="system"] .ti-auto,
.theme-btn[data-mode="dark"] .ti-dark,
.theme-btn[data-mode="light"] .ti-light{display:block}

/* Lottie layer for the same three states.
   The static SVG above is the baseline and stays in the markup; these spans only take over after
   the player has actually drawn a frame (the script adds has-lottie). A page that never loads
   /blog/lottie.js therefore still shows the right symbol, and a slow link does not leave the
   button blank in the meantime.

   同三个状态的 Lottie 层。
   上面的静态 SVG 是基线，留在标记里；这几个 span 只在播放器真的画出一帧之后才接手
   （由脚本加上 has-lottie）。因此从不加载 /blog/lottie.js 的页面仍然显示正确的符号，
   慢链路也不会让按钮中途变空。 */
.theme-btn .tl{display:none;width:19px;height:19px;flex:0 0 19px}
.theme-btn.has-lottie .ti{display:none}
.theme-btn.has-lottie[data-mode="system"] .tl-system,
.theme-btn.has-lottie[data-mode="dark"] .tl-dark,
.theme-btn.has-lottie[data-mode="light"] .tl-light{display:block}
.theme-btn.has-lottie .tl svg{width:100%;height:100%;display:block}

/* ── 三枚图标的视觉尺寸必须一致 ───────────────────────────────────────
   三份动画共用 32x32 画板，但图案在画板里占的比例不同。实测（把每枚的 SVG 画进
   64x64 画布读 alpha 包围盒）：

     手机 32x44（宽 50.0% / 高 68.8%）
     月亮 40x40（62.5% / 62.5%）
     太阳 48x48（75.0% / 75.0%）

   同一个 19px 盒子里，太阳的墨迹高 14.25px 而手机只有 13.07px，宽度更是 14.25 对 9.5 ——
   切一次主题，图标就换一个视觉尺寸，太阳比手机宽出五成。桌面上按钮周围留白大，
   30% 的差被稀释；移动端顶栏只有 52px、图标紧挨着汉堡边框，这个差就直接读成「尺寸异常」。
   把每枚按自己的墨迹比例缩回去，墨迹高度统一到 14px：
     手机 x1.071 / 月亮 x1.179 / 太阳 x0.982
   宽度随之变成 10.2 / 14 / 14 —— 手机仍然更窄，那是手机本来就窄，不是缺陷。
   用 scale 而不是 transform：本站的 transform 已被 .reveal.is-in 与封面内联占用，
   独立变换属性不会有优先级之争。 */
.theme-btn.has-lottie[data-mode="system"] .tl svg{scale:1.071}
.theme-btn.has-lottie[data-mode="dark"] .tl svg{scale:1.179}
.theme-btn.has-lottie[data-mode="light"] .tl svg{scale:0.982}

/* 三份动画都是纯黑描边。亮色下压到与 --foreground 相称的浓度，暗色下反相。
   暗色有三种到达方式（显式 dark、显式 light、跟随系统），三条都要写，否则跟随系统的暗色
   会显示一枚谁都看不见的黑图标。 */
.theme-btn.has-lottie .tl svg{opacity:.8}
html.dark .theme-btn.has-lottie .tl svg{filter:invert(1);opacity:.88}
html.light .theme-btn.has-lottie .tl svg{filter:none;opacity:.8}
@media (prefers-color-scheme:dark){
  html:not(.light) .theme-btn.has-lottie .tl svg{filter:invert(1);opacity:.88}
}
@media (prefers-reduced-motion:reduce){
  .theme-btn .tl{transition:none}
}
.mnav{display:none}

/* ── 双层页脚 ───────────────────────────────────────────────────────────── */
.footer-duo{display:flex;flex-direction:column;gap:.5rem;align-items:center;
  padding:1.6rem 1.5rem 2rem;border-top:1px solid var(--border);
  font-size:.75rem;color:var(--muted-foreground);text-align:center}
.footer-top{display:flex;flex-wrap:wrap;justify-content:center;align-items:center;gap:.35rem 1rem}
.footer-mark{opacity:.9}
.footer-bottom{display:flex;flex-direction:column;gap:.15rem;align-items:center}

/* ── 名片页的目录面板（移动胶囊打开） ──────────────────────────────────── */
.card-sheets{position:fixed;inset:0;z-index:58;pointer-events:none}
.card-sheet{
  position:absolute;inset-inline:0;bottom:0;max-height:72vh;overflow-y:auto;
  background:var(--card);border-top:1px solid var(--border);
  border-radius:16px 16px 0 0;padding:1.1rem 1.2rem 1.6rem;
  box-shadow:0 -8px 32px #0000001f;
  transform:translateY(110%);transition:transform .3s cubic-bezier(.22,1,.36,1);
  pointer-events:auto;
}
body.drawer-nav .sheet-nav{transform:translateY(0)}

/* The folder tree inside a card sheet must be a plain block.
   On mobile the same .aside element is the page-level drawer: position:fixed, height:var(--sheet-h),
   translateY(101%). Dropping that element inside a sheet put two positioning systems on one node and
   the panel collapsed to 44px — tall enough for its title, which is why it looked empty while 176
   folder nodes were present in the DOM. These rules put it back into normal flow.
   Specificity (0,2,0) beats body.is-home .aside (0,1,1), so no !important is needed.

   卡片面板里的目录树必须是普通块级元素。
   在移动端，同一个 .aside 元素是页面级抽屉：position:fixed、height:var(--sheet-h)、
   translateY(101%)。把它塞进 sheet 等于给一个节点装了两套定位系统，面板因此塌成 44px——
   刚好只装得下标题，这就是「里面 176 个目录节点都在、看起来却空白」的原因。
   下面这几条把它放回正常文档流。特异性 (0,2,0) 高于 body.is-home .aside (0,1,1)，
   因此不需要 !important。 */
.card-sheet .aside{
  position:static!important;inset:auto!important;transform:none!important;
  height:auto!important;max-height:none!important;width:auto!important;
  margin:0!important;padding:0!important;border:0!important;border-radius:0!important;
  background:transparent!important;box-shadow:none!important;overflow:visible!important;
  display:block!important;
}
.card-sheet .aside::before{display:none}
.card-sheet .aside>.panel{
  position:static;max-height:none;overflow:visible;
  border:0;background:transparent;box-shadow:none;padding:0;
}

/* Collapsible capsule.
   The five keys take a third of a phone's width and they are only useful some of the time, so the
   capsule starts as one round key and grows into the row on demand. The width is animated rather
   than the transform: scaling a row of icons makes them blur and change hit-area, while width keeps
   every key at its real size for the whole transition.

   可收起的胶囊。
   五个键占掉手机三分之一宽度，而它们只在某些时刻有用，因此胶囊初始是一个圆键，
   需要时长成一条。动画走 width 而不是 transform：缩放一整排图标会把它们拉糊、命中区也跟着变，
   而 width 让每个键在整个过程中保持真实尺寸。 */
.dock.dock-collapsible{
  width:48px;overflow:hidden;
  background:color-mix(in srgb,var(--card) 66%,transparent);
  -webkit-backdrop-filter:blur(24px) saturate(1.7);
  backdrop-filter:blur(24px) saturate(1.7);
  /* 曲线尾部略过冲（1.4），读起来是「弹开的」而不是「被拉开的」；
     宽度从 48 长到 202 是居中的，所以视觉上就是从球的位置向两侧生长。 */
  transition:width .46s cubic-bezier(.34,1.4,.64,1),background .3s ease;
}
  /* 展开宽度跟着键数走。三个页面的槽位数不同：首页与列表页三格、阅读页五格，
     页面笔记也是三格。--dock-n 由模板写在 .dock 上，缺省 5 保持旧的五格宽度。
     12px = 左右各 5px 内边距 + 1px 边框。写死 202px 会让三格胶囊右边空出两格。 */
  .dock.dock-collapsible.is-open{width:calc(var(--dock-n, 5) * var(--slot-w) + 12px)}
/* 开合瞬间的一圈光晕：从胶囊边缘扩出去再消失。
   球本身在胶囊内部，任何从球发出的光环都会被 overflow:hidden 裁掉，
   所以光环挂在胶囊自己身上——读者看到的是「这里刚刚张开了」。 */
@keyframes dockHalo{
  0%{box-shadow:0 0 0 0 color-mix(in srgb,var(--foreground) 26%,transparent)}
  100%{box-shadow:0 0 0 14px transparent}
}
.dock.dock-collapsible.is-open{animation:dockHalo .62s ease-out}
.dock.dock-collapsible .dock-b{opacity:0;pointer-events:none;transition:opacity .22s ease}
.dock.dock-collapsible.is-open .dock-b{opacity:.58;pointer-events:auto;transition-delay:.07s}
.dock.dock-collapsible.is-open .dock-b[aria-expanded="true"]{opacity:1}
.dock.dock-collapsible .dock-thumb{opacity:0}
.dock.dock-collapsible.is-open .dock-thumb{opacity:1}
.dock-orb{
  position:absolute;left:50%;top:50%;z-index:2;
  width:38px;height:38px;padding:0;border:0;border-radius:50%;background:transparent;
  display:flex;align-items:center;justify-content:center;cursor:pointer;color:var(--foreground);
  transform:translate(-50%,-50%) scale(1);
  transition:opacity .2s ease,transform .42s cubic-bezier(.22,1,.36,1);
}
.dock-orb svg{width:23px;height:23px;display:block}
/* 收起球上的图标换成了 Lottie（assets/code.json）。
   静态太极留在标记里当基线：只有播放器真的画出一帧、给按钮加上 has-lottie 之后才把它藏起来。
   于是播放器没加载到的页面仍显示原来的太极，而不是一个会展开胶囊的空圆圈。 */
.dock-orb.has-lottie .taiji-lottie > svg.taiji{display:none}
.dock-orb:active{transform:translate(-50%,-50%) scale(.92)}
/* 球先退场，胶囊再生长：两件事同时开始会让人觉得球是被胶囊「吃掉」的，
   而它应该是「让位」。0.12s 比宽度动画（.46s）短得多，所以是先走完再长。 */
.dock.dock-collapsible.is-open .dock-orb{
  opacity:0;pointer-events:none;
  transform:translate(-50%,-50%) scale(.55);
  transition:opacity .12s ease,transform .3s cubic-bezier(.22,1,.36,1);
}
/* 弹簧收尾期间不能用 CSS 过渡：位置由脚本逐帧写 --sheet-h，
   再叠一层过渡等于把同一段运动平滑两次，看起来是粘的。 */
body.is-post .aside.is-spring,body.is-page .aside.is-spring,body.is-home .aside.is-spring,
body.is-post .rail.is-spring,.graph-panel.is-spring{transition:none!important}

@media (prefers-reduced-motion:reduce){
  .dock.dock-collapsible,.dock.dock-collapsible .dock-b{transition:none}
  .dock.dock-collapsible.is-open{animation:none}
}

/* Code blocks. A frame, a language label, a gutter and a copy button are added around the bare
   <pre><code> ByTemd emits — see blogCodeJS. Everything here is styling only, so a reader without
   JavaScript keeps a plain, readable code block.
   The gutter's line-height must equal the code's exactly (1.75) or the numbers drift off their
   lines after the first screen. */
.code-block{
  margin:1.15rem 0;border:1px solid var(--border);border-radius:12px;
  background:color-mix(in srgb,var(--foreground) 3.5%,var(--card));
  overflow:hidden;
}
.code-head{
  display:flex;align-items:center;justify-content:space-between;gap:.75rem;
  padding:.38rem .7rem;border-bottom:1px solid var(--border);
  background:color-mix(in srgb,var(--foreground) 3%,transparent);
  font-size:.6875rem;letter-spacing:.07em;color:var(--muted-foreground);
}
.code-lang{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-weight:600}
.code-copy{
  border:1px solid var(--border);border-radius:6px;background:var(--card);
  padding:.12rem .5rem;font-family:inherit;font-size:.6875rem;color:var(--muted-foreground);
  cursor:pointer;opacity:0;
  transition:opacity .15s ease,color .15s ease,border-color .15s ease;
}
.code-block:hover .code-copy,.code-copy:focus-visible{opacity:1}
.code-copy.is-done{color:var(--foreground);border-color:color-mix(in srgb,var(--border) 40%,var(--foreground))}
.code-body{display:flex;align-items:stretch}
.code-ln{
  flex:0 0 44px;padding:.9rem .5rem .9rem 0;text-align:right;
  font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;
  font-size:.75rem;line-height:1.75;color:var(--muted-foreground);opacity:.5;
  white-space:pre;user-select:none;
  border-inline-end:1px solid var(--border);
}
.code-block pre{
  flex:1;min-width:0;margin:0;padding:.9rem 3rem .9rem .85rem;
  overflow-x:auto;background:transparent;border:0;border-radius:0;
  font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;
  font-size:.8125rem;line-height:1.75;
}
.code-block pre code{font-family:inherit;font-size:inherit;background:transparent;padding:0;
  border:0;line-height:inherit}
@media (max-width:860px){
  .code-ln{flex-basis:34px;padding-inline-end:.4rem}
  .code-block pre{padding:.8rem 1rem .8rem .6rem;font-size:.78125rem}
  .code-copy{opacity:1}
}

/* Transient line above the capsule (see blogDockJS). It sits above the dock and below panels,
   and it fades rather than slides: it is a message, not a panel. */
.dock-toast{
  position:fixed;left:50%;bottom:calc(5.4rem + env(safe-area-inset-bottom,0px));
  transform:translate(-50%,6px);z-index:70;max-width:min(90vw,26rem);
  padding:.5rem .85rem;border-radius:10px;border:1px solid var(--border);
  background:color-mix(in srgb,var(--card) 92%,transparent);
  -webkit-backdrop-filter:blur(10px);backdrop-filter:blur(10px);
  box-shadow:var(--shadow-md);color:var(--foreground);
  font-size:.8125rem;line-height:1.5;text-align:center;
  opacity:0;pointer-events:none;transition:opacity .2s ease,transform .2s ease;
}
.dock-toast.is-on{opacity:1;transform:translate(-50%,0)}

/* Stats as one row of three cells. The home page no longer renders this block — the three
   figures moved into the hero strip (.hero-stats) — but the styles stay for rollback.
   Three stacked cards at ~90px each ate most of a phone screen for three numbers. One row keeps
   the same information in a third of the height, and the numbers read as a set rather than as
   three separate claims.

   统计做成一行三格。首页已改为 hero 统计条（.hero-stats），这里保留给回滚。
   三张竖卡各约 90px，为三个数字吃掉了大半屏。一行把同样的信息压到三分之一高度，
   而且三个数字读起来是一组，而不是三条各自独立的声明。 */
.stats-row{
  display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:0;
  border:1px solid var(--border);border-radius:12px;background:var(--card);
  box-shadow:var(--shadow-sm);overflow:hidden;
}
.stat-card{
  border:0;border-radius:0;background:transparent;box-shadow:none;
  padding:.85rem 1rem;gap:.1rem;
  border-inline-start:1px solid var(--border);
}
.stat-card:first-child{border-inline-start:0}
.stat-ico{display:none}
/* One size for all three figures.
   The date was deliberately smaller so ten characters would fit; the result was a row where one
   number looked like a caption and two looked like figures. Equal size reads as three facts of the
   same weight, which is what they are — and on mobile each cell owns a whole line, so there is
   room for it.

   三个数字同一字号。
   日期原本被单独调小以便十个字符塞得下；结果是一行里一个数字像注解、两个像正文。
   等大读起来才是三条同等分量的事实，而它们本来就是——移动端每格独占一行，也放得下。 */
.stat-num{font-size:1.3rem}
.stat-label{font-size:.6875rem}
.stat-sub{font-size:.625rem;opacity:.72}
@media (max-width:860px){
  .stats-row{grid-template-columns:1fr}
  .stat-card{
    flex-direction:row;align-items:baseline;gap:.5rem;padding:.55rem .85rem;
    border-inline-start:0;border-top:1px solid var(--border);
  }
  .stat-card:first-child{border-top:0}
  .stat-num{font-size:1.5rem}
  .stat-sub{margin-inline-start:auto}
}

/* ── 入场序列（fade-in-up，延迟 50/100/150/200ms） ─────────────────────── */
@keyframes fnsFadeUp{from{opacity:0;transform:translateY(8px)}to{opacity:1;transform:none}}
[data-anim]{animation:fnsFadeUp .5s cubic-bezier(.22,1,.36,1) both}
[data-anim="1"]{animation-delay:.05s}
[data-anim="2"]{animation-delay:.1s}
[data-anim="3"]{animation-delay:.15s}
[data-anim="4"]{animation-delay:.2s}

/* ── 响应式（唯一断点 860px） ───────────────────────────────────────────── */
@media (max-width:1100px){
  .list-wrap{grid-template-columns:minmax(0,1fr)}
  .list-rail{position:static;display:none}
}
@media (max-width:860px){
  .topnav{display:none}
  .burger{display:inline-flex}
  .mnav{
    display:block;position:fixed;top:var(--topbar-h);inset-inline:0;z-index:45;
    background:color-mix(in srgb,var(--card) 96%,transparent);
    -webkit-backdrop-filter:blur(12px);backdrop-filter:blur(12px);
    border-bottom:1px solid var(--border);
    /* Closed is a state, not an absence: the panel keeps its box and animates out, so opening and
       closing read as the same movement in two directions. display:none cannot be transitioned —
       that is why the previous version had no motion at all.
       关闭是一个状态而不是「不存在」：面板保留盒子并动画退场，于是开与合读成同一个动作的两个方向。
       display:none 无法过渡——这正是上一版完全没有动效的原因。 */
    padding:0 1rem;max-height:0;overflow:hidden;opacity:0;
    transform:translateY(-10px);pointer-events:none;
    transition:max-height .34s cubic-bezier(.22,1,.36,1),opacity .22s ease,
               transform .34s cubic-bezier(.22,1,.36,1),padding .34s cubic-bezier(.22,1,.36,1);
  }
  body.mnav-open .mnav{
    max-height:70vh;opacity:1;transform:none;padding:.6rem 1rem 1rem;
    overflow-y:auto;pointer-events:auto;
  }
  .mnav a{display:flex;align-items:center;justify-content:space-between;gap:.75rem;
    padding:.55rem .6rem;border-radius:8px;font-size:.9375rem;text-decoration:none;color:var(--foreground)}
  .mnav a:hover{background:var(--muted)}
  .mnav-title{padding:.7rem .6rem .25rem;font-size:.6875rem;letter-spacing:.08em;
    color:var(--muted-foreground);text-transform:uppercase}

  .card-wrap{padding:2rem 1rem 3rem;gap:2rem}
  .hero-avatar{width:112px;height:112px}
  .hero-name{font-size:1.6rem}
  .pills{gap:.4rem}
  .pill{padding:.4rem .65rem;font-size:.8125rem}
  .kv{grid-template-columns:1fr;gap:.15rem}
  .kv-row{display:flex;justify-content:space-between;gap:1rem;padding:.3rem 0;
    border-bottom:1px dashed color-mix(in srgb,var(--border) 70%,transparent)}
  .kv dd{text-align:end}
  .stats-row{grid-template-columns:1fr;gap:.6rem}
  .stat-card{flex-direction:row;align-items:baseline;gap:.6rem;padding:.9rem 1rem}
  .stat-num{font-size:1.35rem}
  .stat-ico{display:none}
  .stat-sub{margin-inline-start:auto}

  .list-wrap{padding:1.5rem 1rem 3rem;gap:1.25rem}
  .list-kicker{font-size:1.4rem}
  .post-card .cover{
    height:56%;width:100%;inset-block-start:0;
    -webkit-mask-image:linear-gradient(180deg,#000 0%,rgba(0,0,0,.45) 52%,transparent 94%);
    mask-image:linear-gradient(180deg,#000 0%,rgba(0,0,0,.45) 52%,transparent 94%);
    border-radius:16px 16px 0 0;opacity:.5;
  }
  .card-link{padding:1rem;padding-top:7rem;grid-template-columns:1fr;min-height:0;gap:0}
  .card-date{padding-bottom:.2rem}
  .cover-ph{
    height:56%;width:100%;
    -webkit-mask-image:linear-gradient(180deg,#000 0%,rgba(0,0,0,.45) 52%,transparent 94%);
    mask-image:linear-gradient(180deg,#000 0%,rgba(0,0,0,.45) 52%,transparent 94%);
    border-radius:16px 16px 0 0;align-items:flex-start;padding:.7rem 1rem;
  }
  .cover-ph b{font-size:2.4rem}
  .card-sum{padding-inline-end:0}
  .card-meta{font-style:normal}
  .arc-wm{font-size:clamp(56px,18vw,96px);top:-1rem;opacity:.07}
  .arc-list a{grid-template-columns:76px 1fr;gap:.6rem}
  .footer-duo{padding:1.4rem 1rem 5.6rem}
  /* The capsule is fixed at the bottom, so every scrolling column has to reserve its height —
     otherwise the last card, the last statistic and the last paragraph sit under it. 7rem is the
     capsule plus its shadow plus one line of breathing room. */
  .card-wrap,.list-wrap,.arc-wrap{padding-bottom:7rem}
  .content{padding-bottom:7rem}
  .post{padding-bottom:2.5rem}
}

/* ── 文章页增强（交接-15 批次二） ─────────────────────────────────────── */

/* Hero: main image plus a blurred copy of itself, offset 14px, so the edge reads as a glow rather
   than a crop. The reference site does the same thing with a second <img>; a CSS background could
   not give the halo its own blur radius without repainting the whole card. */
.hero-cover{position:relative;margin:0 0 1.6rem;max-width:65ch}
.hero-img{
  position:relative;z-index:1;display:block;width:100%;
  aspect-ratio:1200/630;object-fit:cover;border-radius:16px;
}
.hero-blur{
  position:absolute;inset:0;z-index:0;width:100%;height:100%;
  object-fit:cover;border-radius:24px;transform:translateY(14px) scale(1.015);
  filter:blur(22px);opacity:.55;pointer-events:none;
}
@media (max-width:860px){
  .hero-cover{max-width:none;margin-bottom:1.2rem}
  .hero-img{border-radius:16px}
  .hero-blur{border-radius:18px;filter:blur(16px);opacity:.45}
}

/* Back pill. The article page is a dead end by design — the reader arrives from a list and the
   next thing they want is that list again, not the browser's back button guessing at it. */
.back-pill{
  display:inline-flex;align-items:center;gap:.4rem;margin:0 0 1.15rem;
  padding:.38rem .7rem;border:1px solid var(--border);border-radius:999px;
  font-size:.8125rem;line-height:1;color:var(--muted-foreground);text-decoration:none;
  background:var(--card);transition:color .15s ease,border-color .15s ease,background .15s ease;
}
.back-pill:hover{color:var(--foreground);border-color:color-mix(in srgb,var(--border) 40%,var(--foreground))}
.back-pill svg{width:12px;height:12px}

/* 3D 倾斜：卡片跟手轻微翻转，封面反向位移一点，光标处叠一层柔光。
   只在「能悬停 + 精确指针」上启用——触屏没有 hover，倾斜只会卡在最后一次触碰的位置。
   角度上限 8°、封面视差 6px：再大就不像一张卡片，而像一张贴在墙上的纸。

   注意两处必须一起写：
   - transition 里保留了原来的 background-color / border-color，
     否则 .tilt 的同权重声明会把 .post-card 自己的悬停过渡整条覆盖掉。
   - .cover 有 4% 的放大余量。封面原本就占右侧 60%，位移 6px 会把它右边缘拉出卡片，
     而缩放保证任何角度下都不露底。 */
@media (hover:hover) and (pointer:fine){
  .tilt{
    transform:perspective(820px) rotateX(var(--rx,0deg)) rotateY(var(--ry,0deg));
    transition:background-color .15s ease,border-color .15s ease,
               transform .45s cubic-bezier(.22,1,.36,1);
  }
  .tilt.is-tilting{
    /* 跟手期间 transform 不留任何过渡：位置已经由脚本按帧写入，
       再叠一层过渡只会让卡片拖在光标后面。150ms 的底色过渡保留，那是悬停的呼吸。 */
    transition:background-color .15s ease,border-color .15s ease;
    box-shadow:0 24px 50px -22px color-mix(in srgb,var(--foreground) 34%,transparent);
  }
  /* 文字浮起：与封面反向位移，并且整体放大一点点。
     只位移不放大，读起来是「文字在卡纸表面横移」；加上 3% 的放大，
     它才像从卡纸里朝读者抬起来一层。

     缩放与位移都乘上 --k（入场系数 0→1）。没有它，指针一进卡片，文字从 1.0 直接跳到 1.03、
     角度从 0 直接跳到可能 8°——那是一次硬跳变，看起来就是闪。
     有了 --k，第一帧就开始动（不延迟），幅度在 130ms 内渐入。

     另外两条 will-change 被去掉了：它们在进入/离开时反复开关，而图层提升与降级在 Chrome 里
     会让已经合成的卡片重画一次——每次切换伴随一下闪烁。变换本身足够便宜，不需要预告。 */
  .tilt .card-link{
    translate:calc(var(--px,0px) * -1.3) calc(var(--py,0px) * -1.3);
    scale:calc(1 + 0.03 * var(--k,0));
    transition:none;
  }
  /* 倾斜时给文字一层极淡的托影。
     封面在 .42 的不透明度下本来就把正文压得有点平；文字既然抬起来了，
     它和封面之间就该有一道很浅的分离，否则「浮起」只剩下尺寸上的 3%，
     而那 3% 单独看几乎察觉不到。 */
  .tilt.is-tilting .card-h,
  .tilt.is-tilting .card-sum,
  .tilt.is-tilting .card-meta{
    text-shadow:0 1px 2px color-mix(in srgb,var(--background) 72%,transparent);
  }
  .tilt:not(.is-tilting) .card-link{
    transition:translate .45s cubic-bezier(.22,1,.36,1),scale .45s cubic-bezier(.22,1,.36,1);
  }
  /* 封面的位移用 translate / scale 这两个独立属性，不写进 transform。
     封面图上有内联的 transform: scale(1)（封面加载脚本写上去的收尾态），
     内联样式压过样式表里任何同权重规则，用 transform 永远抢不过它；
     而 translate 与 scale 是各自独立的属性，与 transform 叠加而不是互相覆盖。
     两张卡片的倾斜和浮现也是同一个道理——这套页面里 transform 已经名花有主了。 */
  .tilt .cover,.tilt .cover-ph{
    translate:var(--px,0px) var(--py,0px);
    scale:1.04;
    transition:translate .1s linear;
  }
  .tilt-sheen{
    position:absolute;inset:0;z-index:3;pointer-events:none;border-radius:inherit;
    background:radial-gradient(240px circle at var(--mx,50%) var(--my,50%),
      color-mix(in srgb,var(--foreground) 6%,transparent),transparent 62%);
    opacity:0;transition:opacity .3s ease;
  }
  .tilt.is-tilting .tilt-sheen{opacity:1}
}
@media (prefers-reduced-motion:reduce){
  .tilt{transform:none!important;transition:none!important}
  .tilt-sheen{display:none}
}

/* 模糊进入：容器从模糊里聚焦出来，而不是从半透明变亮。
   类只由脚本添加，因此没有 JavaScript 时不会有任何东西被藏起来。
   浮现结束后 filter 会被整个移除（见脚本），因为非 none 的 filter 会成为
   内部 fixed 后代的包含块、并破坏内部 sticky 子元素。

   位移用独立的 translate 属性，而不是写进 transform：同一张卡片可能同时带着 3D 倾斜，
   而 transform 只有一个，谁后写谁赢。两件事各占一个属性，谁也不覆盖谁。 */
.reveal{
  opacity:0;filter:blur(10px);translate:0 10px;
  transition:opacity .52s ease,filter .52s ease,translate .52s cubic-bezier(.22,1,.36,1);
}
.reveal.is-in{opacity:1;filter:none;translate:0 0}
@media (prefers-reduced-motion:reduce){
  .reveal{opacity:1;filter:none;translate:0 0;transition:none}
}

/* 阅读进度条：视口底部整宽 2px，只在一页真的能滚动时出现，零点隐藏。
   桌面用它取代原来的进度球——球是右下角的一个点，读者得抬头去找它；
   一条贴着底边的线不占任何布局，眼睛读到最后一行的位置就正好是它的位置。
   移动端不显示：那里底部是胶囊，一条线和它抢同一条边。 */
.read-bar{
  position:fixed;left:0;right:0;bottom:0;height:2px;z-index:63;
  pointer-events:none;opacity:0;transition:opacity .22s ease;
}
.read-bar i{
  display:block;height:100%;width:calc(var(--p,0) * 100%);
  background:var(--foreground);
}
.read-bar.is-on{opacity:1}
@media (max-width:860px){.read-bar{display:none}}

/* 顶栏浮起：滚动到 8px 开始出现，64px 封顶。
   不用 box-shadow —— 粘性元素投下的阴影会压住它下面的第一行字；
   而从顶栏底边向下的一条 26px 渐变可以在收尾处自然消失，读起来像「页面沉到下面去了」。
   强度由 --tb-e（0..1）驱动，脚本按 8→64px 线性给出。 */
.topbar::after{
  content:'';position:absolute;left:0;right:0;top:100%;height:26px;
  pointer-events:none;opacity:var(--tb-e,0);
  background:linear-gradient(to bottom,color-mix(in srgb,var(--foreground) 13%,transparent),transparent);
  transition:opacity .12s linear;
}

/* 顶栏头像不再反相。
   改反相是为了让深色底上的一团灰变亮，但代价是黑白互换 —— 站主否掉了那个方向：
   人像昼夜必须读起来一样。现在做的是反过来的一件事：给黑线稿一块固定的浅色承载块
   （--mark-tile），黑线因此在两套主题下都可见，图案本身一次都不用动。
   承载块与顶栏之间的接缝靠两样东西消掉：承载块半透明（让顶栏底色透上来一点），
   以及 img 的 multiply（图案边缘不再是贴上去的一块）。
   所以这里不再有 invert，也没有按主题分叉 —— 分叉本身就是上一版出问题的地方。 */

/* 回顶按钮：顶部正中央的一枚向上箭头（站主 2026-12-14 定稿）。

   ===== 为什么在顶部 =====
   它原来在右下角，移动端另有一枚圆形进度环排在底部胶囊正上方——那枚环正好压着正文最后一行字，
   而「读了多少」对读者远没有「回到顶部」有用。两个旧控件都撤掉，只留这一枚，位置改到顶部正中央：
   拇指不必伸到屏幕底部，目光也不必离开正在读的那一行。

   ===== 位置 =====
   移动端：安全区下方 .55rem，落在左上角图谱与右上角提问之间，三者互不接触。
   桌面：吸顶顶栏 .topbar 正下方约 12px（4.85rem），绝不压住顶栏的导航链接与站名。

   ===== 材质 =====
   58% 卡面 + 14px 磨砂：它浮在正文上方，太实会读成一块补丁。
   阴影用带透明度的十六进制（#0000001a），不用 rgba 写法——本文件的既有标准。

   ===== 三态 =====
   出现（is-on）、让位（is-on.is-away）、悬停/聚焦（清晰）。

   让位只降不透明度：它绝不能隐藏、绝不能 pointer-events:none、也绝不能上移——
   线上实测过一版 translate(-50%,-12px) 加 opacity:0，结果下滑之后按钮不但隐身，
   还因 pointer-events:none 而根本点不到（Playwright 报 ELEMENT_OCCLUDED），
   而 -12px 又把它推进了顶栏里。读者在 y>260 期间必须始终能按到它。 */
.to-top{
  display:inline-flex;
  position:fixed;left:50%;top:calc(.55rem + env(safe-area-inset-top,0px));z-index:62;
  width:40px;height:40px;border-radius:50%;
  border:1px solid var(--border);
  background:color-mix(in srgb,var(--card) 58%,transparent);
  -webkit-backdrop-filter:blur(14px) saturate(1.4);backdrop-filter:blur(14px) saturate(1.4);
  box-shadow:0 6px 24px #0000001a,inset 0 1px 0 #ffffff73;
  align-items:center;justify-content:center;cursor:pointer;
  color:var(--muted-foreground);
  opacity:0;pointer-events:none;
  transform:translate(-50%,-8px) scale(.92);
  transition:opacity .26s cubic-bezier(.22,1,.36,1),
             transform .34s cubic-bezier(.22,1,.36,1),
             color .16s ease;
}
/* 40px 的圆在手机上不足 44px 的触控下限，热区向外扩 4px 补上：
   手指的目标不是眼睛看到的那块像素。 */
.to-top::after{content:"";position:absolute;inset:-4px;border-radius:50%}
.to-top.is-on{opacity:.78;pointer-events:auto;transform:translate(-50%,0) scale(1)}
/* 让位：读者往下走时只把不透明度从 .78 降到 .52，让它退到视线之外一点，
   但位置、尺寸与可点击性全不变——它是读者此刻唯一能按的回顶入口。 */
.to-top.is-on.is-away{opacity:.52;pointer-events:auto;transform:translate(-50%,0) scale(1)}
.to-top:hover,.to-top:focus-visible,
.to-top.is-on.is-away:hover,.to-top.is-on.is-away:focus-visible{opacity:1;color:var(--foreground)}
.to-top svg{width:15px;height:15px}
/* 桌面：停在吸顶顶栏正下方约 12px。线上实测 .topbar 高 64.888px，4.85rem（77.6px）
   让箭头与顶栏之间留出 12.7px 的缝，既不压住导航链接，也不至于飘到正文第一行上。
   （4.15rem 只有 66.4px，间距只剩 1.5px，实测已经贴到顶栏底边。） */
@media (min-width:861px){
  .to-top{top:4.85rem}
}
/* 胶囊唤醒的过冲，作用在胶囊自己身上（博客侧四条模板共用）。 */
@keyframes dockWake{
  0%{transform:translateX(-50%) translateY(calc(100% + 1.6rem))}
  62%{transform:translateX(-50%) translateY(-4px)}
  100%{transform:translateX(-50%) translateY(0)}
}
.dock.is-waking{animation:dockWake .58s cubic-bezier(.22,1,.36,1) both}

@media (prefers-reduced-motion:reduce){
  .to-top{transition:opacity .12s linear}
  .dock.is-waking{animation:none}
}

/* TOC read state. The existing diamond marker stays — it is this site's vocabulary, not the
   reference site's 2px bar — but an entry the reader has scrolled past fades, which is what makes
   a long outline readable as "where I have been" rather than a flat list. */
.toc a.readed{color:var(--muted-foreground);opacity:.6}
.toc a.readed::before{opacity:.22}
/* h4 自己带 .92，与 .6 叠乘后是 .552 —— 已读的四级标题淡到几乎看不见。
   这里给叠加态一个下限，而不是去掉 h4 的 .92：那会让未读的 h4 与 h3 一样重，
   层级就消失了。 */
.toc a.readed.toc-h4{opacity:.75}

/* Top bar after scrolling: the glass gains a hairline highlight and a shadow, and the inner row
   loses a little height. Both are the same idea as the reference site's two-state header — the
   bar should look different once it is floating over text. */
.topbar.is-scrolled{
  box-shadow:inset 0 1px 0 #ffffffa6,0 0 0 1px #0000000a,
             0 10px 15px -3px #00000014,0 4px 6px -4px #00000014;
}
.topbar.is-scrolled .topbar-inner{padding-top:.42rem;padding-bottom:.42rem}

@media (prefers-reduced-motion:reduce){
  .topbar.is-scrolled .topbar-inner{transition:none}
  [data-anim]{animation:none}
  .card-sheet{transition:none}
  .post-card,.post-card .cover,.pill{transition:none}
  /* 收尾总闸。这几处都只有 .16s–.22s 的颜色/透明度过渡，但本仓库的既有标准是
     连 .15s 的 .pill 都降级；漏掉它们，减少动效的读者会在同一页里遇到两种行为。 */
  .post-crumbs a,.nav-search-btn,.table-wrap-outer::before,.table-wrap-outer::after,
  .table-full{transition:none;animation:none}
}

/* ── 移动端触控热区 ≥ 44×44（放在文件最末尾）────────────────────────────
   位置是刻意的：这些选择器与基础规则同特异性，而基础规则（.pg / .theme-btn /
   .burger / .fns-tab）在文件更靠后处定义。写在中间会被它们直接盖掉——
   这正是 .topnav a 那次已经踩过的坑（见 §8.12.2 的注释）。
   放在最后，同特异性下它最后生效，不需要任何 !important。

   手指的目标不是眼睛看到的那块像素。这些控件在窄屏上是唯一入口，
   而它们的盒子只有 21–38px：胶囊键 38、分页链接 36、抽屉关闭 30 左右。
   44px 是 Apple HIG 与 WCAG 2.5.5 共同的下界。
   只在这一个断点里放大：桌面是鼠标，38px 已经绰绰有余。 */
@media (max-width:860px){
  .dock{--slot-w:44px}
  .dock-b{width:44px;height:44px}
  .dock-thumb{width:44px;height:44px}
  .dock-b svg{width:22px;height:22px}
  .pg{min-width:44px;height:44px}
  .theme-btn,.snow-btn,.fw-btn,.burger{width:44px;height:44px}
  /* 抽屉里的关闭钮：两类抽屉（目录/大纲）共用 .fns-tab，右侧那一枚是关闭入口。 */
  .fns-tab{min-width:44px;min-height:44px}
  /* 图谱面板与全屏层的关闭钮。 */
  .graphlayer-close,.graphcard-icon{min-width:44px;min-height:44px}
  /* 表格的全屏钮与引文卡的展开钮已在各自规则里写成 44px，这里不再重复。 */
}
`

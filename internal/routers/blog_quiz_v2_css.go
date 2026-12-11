package routers

// 刷题工作台 v2 的两份样式：口令解锁页与工作台本体。
//
// 为什么单独一个文件：/blog/quiz 与 /blog/quiz/wrong-book 共用同一套组件（工作台、答题卡、
// 解析区、AI 抽屉），而这两页的模板由另一条工作线负责。样式单独成文件，页面模板只负责
// 把常量内联进 <style>，两边不必互相等。
//
// 三条硬约束，每一条都对应一次真实故障：
//   · 只读 blog_theme.go 的三轨变量（:root / html.dark / html.light / @media 里的
//     html:not(.light)）。本文件不重新声明任何 --gsec-*，否则同一个栏目在站点各处会变成两种颜色。
//   · 半透明一律走 color-mix(in srgb,…)，不写 rgba()。rgba 的第四个参数在深色底上不会
//     跟着主题走，这是本仓库里反复出现的「白天好看、夜里发灰」。
//   · 每一条 html.dark 规则都必须有一条 html:not(.light) 的孪生规则。默认状态一个类都不加，
//     只写 html.dark 的覆盖对从没点过主题键的读者永远不生效——而那是绝大多数人。
//
// 圆角与动效也统一：主卡片 1rem、按钮与药丸 999px、输入框 .625rem、解析块 .75rem、徽章 .35rem；
// 主曲线 cubic-bezier(.22,1,.36,1)，颜色过渡 .16s ease，任何 :active 都不缩放
// （按下缩小会让指针落到盒子之外，浏览器判定这不是一次点击）。

// blogStudyGateCSS 是口令解锁页的样式，/blog/quiz 与 /blog/shelf 共用。
//
// 极简暖纸色：一张卡、一个输入框、一个按钮。这一页唯一的任务是让读者把口令输对，
// 任何多余的东西都在拖慢它——所以没有导航、没有页脚装饰、没有插图。
//
// blogStudyGateCSS 是口令解锁页的样式，/blog/quiz 与 /blog/shelf 共用。
// blogStudyGateCSS 是口令解锁页的样式，/blog/quiz 与 /blog/shelf 共用。
//
// 极简暖纸色：一张卡、一个输入框、一个按钮。这一页唯一的任务是让读者把口令输对，
// 任何多余的东西都在拖慢它——所以没有导航、没有页脚装饰、没有插图。
//
// 它期望的标记（类名即契约，页面模板按这个结构写就能直接生效）：
//
//	<div class="fns-gate">
//	  <form class="gate-card" method="post">
//	    <div class="gate-lock">🔒</div>
//	    <h1 class="gate-title">…</h1>
//	    <p class="gate-sub">…</p>
//	    <div class="gate-form">
//	      <input class="gate-input" type="password" name="pass" autocomplete="current-password">
//	      <button class="gate-btn" type="submit">进入</button>
//	    </div>
//	    <p class="gate-err">口令不对</p>
//	    <p class="gate-foot">…</p>
//	  </form>
//	</div>
//
// 极简暖纸色：一张卡、一个输入框、一个按钮。这一页唯一的任务是让读者把口令输对，
// 任何多余的东西都在拖慢它——所以没有导航、没有页脚装饰、没有插图。
const blogStudyGateCSS = `
.fns-gate{
  min-height:100dvh;display:flex;align-items:center;justify-content:center;
  padding:2rem 1.15rem;background:var(--background);color:var(--foreground);
  font-family:var(--font-sans);line-height:1.75;
}
.fns-gate *,.fns-gate *::before,.fns-gate *::after{box-sizing:border-box}
.gate-card{
  width:100%;max-width:23rem;background:var(--card);border:1px solid var(--border);
  border-radius:1rem;box-shadow:var(--shadow-sm);padding:2rem 1.6rem 1.5rem;text-align:center;
  animation:gate-rise .32s cubic-bezier(.22,1,.36,1);
}
@keyframes gate-rise{from{opacity:0;translate:0 10px}to{opacity:1;translate:0 0}}
.gate-lock{
  width:3rem;height:3rem;margin:0 auto 1rem;border-radius:999px;
  display:flex;align-items:center;justify-content:center;font-size:1.3rem;line-height:1;
  background:color-mix(in srgb,var(--graph-accent) 14%,transparent);
  color:var(--graph-accent);
}
.gate-title{margin:0 0 .35rem;font-size:1.0625rem;font-weight:600;letter-spacing:.02em}
.gate-sub{margin:0 0 1.35rem;font-size:.8125rem;line-height:1.7;color:var(--muted-foreground)}
.gate-form{display:flex;flex-direction:column;gap:.6rem;margin:0}
.gate-input{
  width:100%;font:inherit;font-size:.9375rem;text-align:center;letter-spacing:.16em;
  padding:.7rem .9rem;border-radius:.625rem;border:1px solid var(--border);
  background:var(--background);color:inherit;
  transition:border-color .16s ease,background .16s ease;
}
.gate-input::placeholder{letter-spacing:.02em;color:var(--muted-foreground)}
.gate-input:focus{border-color:color-mix(in srgb,var(--primary) 45%,var(--border))}
.gate-btn{
  appearance:none;border:1px solid color-mix(in srgb,var(--primary) 45%,var(--border));
  background:var(--primary);color:var(--primary-foreground);
  font:inherit;font-size:.9375rem;font-weight:500;
  min-height:44px;border-radius:999px;cursor:pointer;
  transition:opacity .16s ease,border-color .16s ease,translate .2s cubic-bezier(.22,1,.36,1);
}
.gate-btn:hover{opacity:.9;translate:0 -1px}
.gate-btn[disabled]{opacity:.5;cursor:default}
.gate-err{min-height:1.1rem;margin:.5rem 0 0;font-size:.78125rem;line-height:1.5;color:#c2503f}
.gate-foot{
  margin:1.1rem 0 0;padding-top:.9rem;border-top:1px solid var(--border);
  font-size:.75rem;line-height:1.7;color:var(--muted-foreground);
}
.gate-foot a{color:inherit;text-decoration:underline;text-underline-offset:2px}
.gate-foot a:hover{color:var(--foreground)}
html.dark .gate-err{color:#e06c5b}
@media (prefers-color-scheme:dark){
  html:not(.light) .gate-err{color:#e06c5b}
}
@media (max-width:860px){
  .fns-gate{padding:1.5rem 1rem}
  .gate-card{padding:1.7rem 1.15rem 1.25rem}
  .gate-input{min-height:44px}
}
@media (prefers-reduced-motion:reduce){
  .gate-input,.gate-btn{transition:none}
  .gate-card{animation:none}
  .gate-btn:hover{translate:none}
}
`

// blogQuizV2CSS 是刷题工作台本体的样式。
//
// 作用域：全部规则挂在 .fns-quiz 根容器下或 qz- 前缀的类上。根容器同时带 fns-quiz 类，
// 站内朗读脚本正是按这个类名整棵子树跳过（见 blog_audio_gen.go 的 blogAudioSkipSubtree），
// 因此工作台里的题干、选项、按钮都不会被读进音频。
//
// blogQuizV2CSS 是刷题工作台本体的样式。
const blogQuizV2CSS = `
/* ── 根容器与局部语义色 ────────────────────────────────────────────────
   --qz-ok / --qz-bad / --qz-warn 是本页自己的语义色，不进全站令牌：对错红绿只在答题语境里
   有意义，提到 :root 会让它们出现在毫不相干的页面上。
   暗色轨道提亮一档：#3f7d4e 在 #1a1a1a 上几乎看不见。 */
.fns-quiz{
  --qz-fs:1rem;
  --qz-ok:#3f7d4e;
  --qz-bad:#c2503f;
  --qz-warn:#9a7a2c;
  --qz-ok-soft:color-mix(in srgb,var(--qz-ok) 12%,transparent);
  --qz-bad-soft:color-mix(in srgb,var(--qz-bad) 11%,transparent);
  --qz-warn-soft:color-mix(in srgb,var(--qz-warn) 15%,transparent);
  --qz-rule:color-mix(in srgb,var(--foreground) 10%,transparent);
  --qz-ease:cubic-bezier(.22,1,.36,1);
  /* width:100% 不是装饰。父级 .shell 是 flex column，而本元素有 margin:0 auto：
     交叉轴上的 auto 外边距会取消 stretch，元素退化成 fit-content 宽度——
     手机上 max-content 是 638px，于是整个工作台比 390px 的视口宽出 263px。
     width:100% + box-sizing:border-box 把它钉回容器宽度，max-width 仍然管桌面。 */
  width:100%;min-width:0;max-width:1080px;margin:0 auto;padding:0 1rem 5.5rem;
  color:var(--foreground);font-size:var(--qz-fs);line-height:1.75;
  /* clip 而不是 hidden：hidden 会创建滚动容器，页面里所有 position:sticky
     （顶栏、答题卡、共用病例）都会改成相对这个盒子吸顶，等于全部失效。
     这一条与 html 上的 overflow-x:clip 是同一个理由。 */
  overflow-x:clip;
}
.fns-quiz *,.fns-quiz *::before,.fns-quiz *::after{box-sizing:border-box}
.fns-quiz.qz-font-sm{--qz-fs:.9375rem}
.fns-quiz.qz-font-md{--qz-fs:1rem}
.fns-quiz.qz-font-lg{--qz-fs:1.125rem}
html.dark .fns-quiz{--qz-ok:#7fbd8e;--qz-bad:#e06c5b;--qz-warn:#d8b15c}
@media (prefers-color-scheme:dark){
  html:not(.light) .fns-quiz{--qz-ok:#7fbd8e;--qz-bad:#e06c5b;--qz-warn:#d8b15c}
}
/* 浮层（弹窗、AI 抽屉、提示条）挂在 body 上，不在 .fns-quiz 里。
   语义色必须再声明一次：var(--qz-bad) 解析不到时，整条声明会「在计算值阶段失效」，
   对话框里的危险红会默默退回继承色——不报错，只是看起来不像危险。 */
.qz-float{
  --qz-ok:#3f7d4e;
  --qz-bad:#c2503f;
  --qz-warn:#9a7a2c;
  --qz-ok-soft:color-mix(in srgb,var(--qz-ok) 12%,transparent);
  --qz-bad-soft:color-mix(in srgb,var(--qz-bad) 11%,transparent);
  --qz-warn-soft:color-mix(in srgb,var(--qz-warn) 15%,transparent);
  --qz-rule:color-mix(in srgb,var(--foreground) 10%,transparent);
}
html.dark .qz-float{--qz-ok:#7fbd8e;--qz-bad:#e06c5b;--qz-warn:#d8b15c}
@media (prefers-color-scheme:dark){
  html:not(.light) .qz-float{--qz-ok:#7fbd8e;--qz-bad:#e06c5b;--qz-warn:#d8b15c}
}

/* ── 顶部工作区导航 ────────────────────────────────────────────────────
   吸顶位置是站点顶栏之下，不是 0：博客自己的 .topbar 也是 sticky top:0，
   两条都写 0 的话工作区导航会滑到站点顶栏底下。 */
.qz-top{
  position:sticky;top:var(--topbar-h,74px);z-index:25;
  display:flex;align-items:center;gap:.5rem;flex-wrap:wrap;
  min-width:0;
  margin:0 -1rem .9rem;padding:.5rem 1rem;
  background:color-mix(in srgb,var(--background) 92%,transparent);
  backdrop-filter:blur(10px);-webkit-backdrop-filter:blur(10px);
  border-bottom:1px solid var(--border);
}
.qz-tabs{
  display:flex;align-items:center;gap:.3rem;flex:1 1 18rem;min-width:0;
  overflow-x:auto;overflow-y:hidden;overscroll-behavior-x:contain;
  -webkit-overflow-scrolling:touch;scrollbar-width:none;-ms-overflow-style:none;
  scroll-snap-type:x proximity;padding:.1rem 0;
}
.qz-tabs::-webkit-scrollbar{display:none}
.qz-tab{
  flex:0 0 auto;white-space:nowrap;scroll-snap-align:start;
  appearance:none;border:1px solid transparent;background:transparent;color:inherit;
  font:inherit;font-size:.84375rem;line-height:1.2;
  min-height:36px;padding:0 .75rem;border-radius:999px;cursor:pointer;
  display:inline-flex;align-items:center;gap:.3rem;
  transition:background .16s ease,border-color .16s ease,color .16s ease;
}
.qz-tab:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent)}
.qz-tab.is-on{
  background:color-mix(in srgb,var(--primary) 9%,transparent);
  border-color:color-mix(in srgb,var(--primary) 30%,var(--border));font-weight:500;
}
.qz-tab-n{
  font-size:.6875rem;font-variant-numeric:tabular-nums;line-height:1.5;
  padding:0 .3rem;border-radius:.35rem;
  background:color-mix(in srgb,var(--foreground) 9%,transparent);
  color:var(--muted-foreground);
}
.qz-tab.is-on .qz-tab-n{background:color-mix(in srgb,var(--primary) 14%,transparent);color:inherit}
.qz-tools{display:flex;align-items:center;gap:.3rem;flex:0 0 auto;flex-wrap:wrap;min-width:0;max-width:100%}
.qz-tool{
  appearance:none;border:1px solid var(--border);background:transparent;color:inherit;
  font:inherit;font-size:.78125rem;line-height:1.2;
  min-height:32px;min-width:32px;padding:0 .5rem;border-radius:999px;cursor:pointer;
  display:inline-flex;align-items:center;justify-content:center;gap:.25rem;
  transition:background .16s ease,border-color .16s ease,color .16s ease;
}
.qz-tool:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent)}
.qz-tool.is-on{
  border-color:color-mix(in srgb,var(--graph-accent) 55%,transparent);
  background:color-mix(in srgb,var(--graph-accent) 10%,transparent);
  color:var(--graph-accent);
}
.qz-tool[disabled]{opacity:.45;cursor:default}

/* #qz-view 是六个视图的宿主，没有类名，所以必须单独钉一次。
   grid/flex 子项的自动最小尺寸（min-width:auto）等于 min-content，
   内部一条 nowrap 的长标题就能把整页撑宽——手机上表现为右侧被裁掉。 */
#qz-view{min-width:0;max-width:100%}

/* ── 迁移横幅 ───────────────────────────────────────────────────────── */
.qz-mig{
  display:flex;align-items:center;gap:.6rem;flex-wrap:wrap;
  margin:0 0 .9rem;padding:.7rem .9rem;border-radius:.75rem;
  border:1px solid color-mix(in srgb,var(--graph-accent) 30%,var(--border));
  background:color-mix(in srgb,var(--graph-accent) 8%,transparent);
  font-size:.8125rem;line-height:1.6;
}
/* hidden 必须显式压回 display:none。作者样式里的 display:flex 会盖掉浏览器默认的
   [hidden]{display:none}，于是一个没有旧错题可迁移的读者，在每个页签顶部都会看到
   一条 24px 高的空浅绿胶囊。:empty 兜住脚本清空内容但忘了设 hidden 的那条路径。 */
.qz-mig[hidden],.qz-mig:empty{display:none!important}
.qz-mig-t{flex:1 1 14rem;min-width:0}
.qz-mig-x{
  appearance:none;border:0;background:none;color:inherit;font:inherit;font-size:.8125rem;
  padding:0 .35rem;min-height:32px;cursor:pointer;opacity:.7;border-radius:999px;
}
.qz-mig-x:hover{opacity:1}

/* ── 通用排版与容器 ─────────────────────────────────────────────────── */
.qz-h{margin:0 0 .3rem;font-size:1.125rem;font-weight:600;letter-spacing:.01em}
.qz-sub{margin:0 0 1rem;font-size:.8125rem;line-height:1.7;color:var(--muted-foreground)}
.qz-card{
  background:var(--card);border:1px solid var(--border);border-radius:1rem;
  box-shadow:var(--shadow-sm);padding:1.15rem 1.25rem;margin:0 0 1rem;
}
.qz-card-tight{padding:.9rem 1rem}
.qz-row{display:flex;align-items:center;gap:.5rem;flex-wrap:wrap}
.qz-row-tight{gap:.35rem}
.qz-sp{margin-left:auto}
.qz-mono{font-variant-numeric:tabular-nums}
.qz-dim{color:var(--muted-foreground)}
.qz-sr{position:absolute;width:1px;height:1px;padding:0;margin:-1px;overflow:hidden;clip:rect(0 0 0 0);white-space:nowrap;border:0}

/* ── 按钮 / 药丸 / 输入 ─────────────────────────────────────────────── */
.qz-btn{
  appearance:none;border:1px solid var(--border);background:transparent;color:inherit;
  font:inherit;font-size:.875rem;line-height:1.3;
  min-height:36px;padding:0 1rem;border-radius:999px;cursor:pointer;
  display:inline-flex;align-items:center;justify-content:center;gap:.35rem;
  transition:background .16s ease,border-color .16s ease,color .16s ease,translate .16s ease;
}
.qz-btn:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent);translate:0 -1px}
.qz-btn[disabled]{opacity:.45;cursor:default;translate:none}
.qz-btn.is-primary{
  border-color:color-mix(in srgb,var(--primary) 45%,var(--border));
  background:var(--primary);color:var(--primary-foreground);font-weight:500;
}
.qz-btn.is-primary:hover{opacity:.92}
.qz-btn.is-soft{
  border-color:color-mix(in srgb,var(--primary) 30%,var(--border));
  background:color-mix(in srgb,var(--primary) 8%,transparent);
}
.qz-btn.is-ok{
  border-color:color-mix(in srgb,var(--qz-ok) 55%,transparent);
  background:var(--qz-ok-soft);color:var(--qz-ok);
}
.qz-btn.is-bad{
  border-color:color-mix(in srgb,var(--qz-bad) 55%,transparent);
  background:var(--qz-bad-soft);color:var(--qz-bad);
}
.qz-btn.is-danger{border-color:color-mix(in srgb,var(--qz-bad) 45%,var(--border));color:var(--qz-bad)}
.qz-btn.is-sm{font-size:.8125rem;min-height:32px;padding:0 .75rem}
.qz-pill{
  appearance:none;border:1px solid var(--border);background:transparent;color:inherit;
  font:inherit;font-size:.78125rem;line-height:1.2;
  min-height:30px;padding:0 .65rem;border-radius:999px;cursor:pointer;white-space:nowrap;
  display:inline-flex;align-items:center;gap:.25rem;
  transition:background .16s ease,border-color .16s ease,color .16s ease;
}
.qz-pill:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent)}
.qz-pill.is-on{
  border-color:color-mix(in srgb,var(--primary) 38%,var(--border));
  background:color-mix(in srgb,var(--primary) 10%,transparent);font-weight:500;
}
.qz-pill-n{font-variant-numeric:tabular-nums;opacity:.7}
.qz-scroll-x{
  display:flex;align-items:center;gap:.3rem;overflow-x:auto;overflow-y:hidden;
  scrollbar-width:none;-ms-overflow-style:none;-webkit-overflow-scrolling:touch;
  /* 右侧留出半个药丸的余量：滚动容器的最后一项贴着裁切边时看起来像被硬切一半。 */
  padding:.1rem .35rem .1rem 0;margin:0;max-width:100%;min-width:0;
}
.qz-scroll-x::-webkit-scrollbar{display:none}
/* 年份药丸这类项数少、宽度不一的横排：换行比横向滚动更诚实——
   桌面端没有可见滚动条，被裁掉的 2017 看上去就是一个 bug。 */
.qz-wrap-x{flex-wrap:wrap;overflow-x:visible;padding-right:0}
.qz-input,.qz-select,.qz-textarea{
  font:inherit;font-size:.875rem;line-height:1.6;color:inherit;
  border:1px solid var(--border);border-radius:.625rem;background:var(--background);
  padding:.5rem .7rem;min-height:36px;width:100%;
  transition:border-color .16s ease,background .16s ease;
}
.qz-textarea{min-height:5.5rem;resize:vertical}
.qz-input:focus,.qz-select:focus,.qz-textarea:focus{
  border-color:color-mix(in srgb,var(--primary) 45%,var(--border));
}
/* 下拉箭头交给浏览器，而且只让它画一个。
   这里曾经用两层 linear-gradient 手拼一个 caret，再靠 appearance:none 把原生箭头抹掉。
   两层三角本身就容易被读成两个箭头，而只要有一个引擎不认 appearance:none（WebView 上就
   可能如此），手绘三角就会和原生箭头并排出现——读者看到两个。
   现在不画三角、也不抹原生箭头：任何引擎都只有一个箭头，方向由 UA 保证；
   深浅色交给 color-scheme，而不是靠 currentColor 去猜背景。 */
.qz-select{
  padding-right:2rem;color-scheme:light;
}
html.dark .qz-select{color-scheme:dark}
@media (prefers-color-scheme:dark){html:not(.light) .qz-select{color-scheme:dark}}
.qz-field{display:flex;flex-direction:column;gap:.3rem;margin:0 0 .75rem}
.qz-label{font-size:.78125rem;color:var(--muted-foreground)}
.qz-check{display:inline-flex;align-items:center;gap:.4rem;font-size:.84375rem;cursor:pointer;
  min-height:32px;padding:0 .1rem}
.qz-check input{width:1rem;height:1rem;accent-color:var(--graph-accent);cursor:pointer}

/* ── 徽章 / 进度条 ──────────────────────────────────────────────────── */
.qz-badge{
  display:inline-flex;align-items:center;gap:.2rem;
  font-size:.71875rem;line-height:1.6;padding:0 .38rem;border-radius:.35rem;
  border:1px solid var(--border);background:color-mix(in srgb,var(--foreground) 5%,transparent);
  color:var(--muted-foreground);white-space:nowrap;
}
.qz-badge.is-ok{color:var(--qz-ok);border-color:color-mix(in srgb,var(--qz-ok) 40%,transparent);background:var(--qz-ok-soft)}
.qz-badge.is-bad{color:var(--qz-bad);border-color:color-mix(in srgb,var(--qz-bad) 40%,transparent);background:var(--qz-bad-soft)}
.qz-badge.is-warn{color:var(--qz-warn);border-color:color-mix(in srgb,var(--qz-warn) 40%,transparent);background:var(--qz-warn-soft)}
.qz-badge.is-hot{color:var(--qz-bad);border-color:color-mix(in srgb,var(--qz-bad) 35%,transparent);background:transparent}
.qz-badge-btn{cursor:pointer;appearance:none;font:inherit;font-size:.71875rem}
.qz-badge-btn:hover{background:color-mix(in srgb,var(--qz-bad) 10%,transparent)}
.qz-bar{position:relative;height:4px;border-radius:999px;overflow:hidden;
  background:color-mix(in srgb,var(--foreground) 10%,transparent)}
.qz-bar i{display:block;height:100%;width:0;border-radius:999px;background:var(--graph-accent);
  transition:width .32s var(--qz-ease)}
.qz-bar.is-thin{height:3px}
.qz-bar-row{display:flex;align-items:center;gap:.6rem;font-size:.75rem;color:var(--muted-foreground)}
.qz-bar-row .qz-bar{flex:1;min-width:3rem}

/* ── 空态 / 加载 ────────────────────────────────────────────────────── */
.qz-empty{padding:2.2rem 1rem;text-align:center;font-size:.84375rem;line-height:1.8;color:var(--muted-foreground)}
.qz-empty b{display:block;margin:0 0 .25rem;font-size:.9375rem;font-weight:600;color:var(--foreground)}
.qz-loading{padding:1.6rem 1rem;text-align:center;font-size:.8125rem;color:var(--muted-foreground)}
.qz-dot{display:inline-block;width:.4rem;height:.4rem;margin:0 .1rem;border-radius:999px;
  background:currentColor;opacity:.4;animation:qz-pulse 1.1s var(--qz-ease) infinite}
.qz-dot:nth-child(2){animation-delay:.15s}
.qz-dot:nth-child(3){animation-delay:.3s}
@keyframes qz-pulse{0%,100%{opacity:.25;translate:0 0}50%{opacity:.85;translate:0 -2px}}

/* ── 计划复习 ───────────────────────────────────────────────────────── */
.qz-hero{
  position:relative;overflow:hidden;
  background:linear-gradient(160deg,color-mix(in srgb,var(--graph-accent) 9%,transparent),transparent 62%),var(--card);
}
.qz-hero-name{margin:0 0 .2rem;font-size:1.25rem;font-weight:600;letter-spacing:.01em}
.qz-hero-scope{display:flex;gap:.3rem;flex-wrap:wrap;margin:.35rem 0 .9rem}
.qz-stats{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:.1rem;
  border:1px solid var(--border);border-radius:.75rem;overflow:hidden;margin:0 0 .9rem;
  background:color-mix(in srgb,var(--foreground) 3%,transparent)}
.qz-stat{padding:.6rem .55rem;text-align:center;border-right:1px solid var(--border)}
.qz-stat:last-child{border-right:0}
.qz-stat-n{display:block;font-size:1.125rem;font-weight:600;font-variant-numeric:tabular-nums;line-height:1.3}
.qz-stat-l{display:block;font-size:.71875rem;color:var(--muted-foreground);line-height:1.5}
.qz-stat-n.is-ok{color:var(--qz-ok)}
.qz-stat-n.is-warn{color:var(--qz-warn)}
.qz-plan-strip{display:flex;align-items:center;gap:.35rem;flex-wrap:wrap;margin:0 0 .9rem}
.qz-plan-tab{
  appearance:none;border:1px solid var(--border);background:transparent;color:inherit;
  font:inherit;font-size:.8125rem;line-height:1.3;min-height:34px;padding:0 .75rem;
  border-radius:999px;cursor:pointer;
  transition:background .16s ease,border-color .16s ease;
}
.qz-plan-tab:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent)}
.qz-plan-tab.is-on{border-color:color-mix(in srgb,var(--primary) 38%,var(--border));
  background:color-mix(in srgb,var(--primary) 9%,transparent);font-weight:500}
.qz-plan-tab small{opacity:.6;font-size:.71875rem;margin-left:.25rem}

/* 两级勾选器：题库 → 学科/院校 → 章节/年份。缩进用 padding，不用嵌套盒子，
   这样整行都是可点热区，手机上不必对准一个小方块。 */
.qz-tree{border:1px solid var(--border);border-radius:.75rem;overflow:hidden;
  max-height:19rem;overflow-y:auto;background:var(--background)}
.qz-tree-group{border-bottom:1px solid var(--border)}
.qz-tree-group:last-child{border-bottom:0}
.qz-tree-row{display:flex;align-items:center;gap:.45rem;padding:.35rem .6rem;min-height:36px;
  font-size:.84375rem;line-height:1.5;cursor:pointer;
  transition:background .16s ease}
.qz-tree-row:hover{background:color-mix(in srgb,var(--foreground) 4%,transparent)}
.qz-tree-row.is-l2{padding-left:1.6rem;font-size:.8125rem}
.qz-tree-row.is-l3{padding-left:2.9rem;font-size:.78125rem;color:var(--muted-foreground)}
.qz-tree-row input{flex:0 0 auto}
.qz-tree-t{flex:1 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.qz-tree-n{flex:0 0 auto;font-size:.71875rem;font-variant-numeric:tabular-nums;color:var(--muted-foreground)}
.qz-est{margin:.6rem 0 0;font-size:.78125rem;color:var(--muted-foreground);min-height:1.2rem}
.qz-est b{color:var(--foreground);font-variant-numeric:tabular-nums}

/* ── 章节刷题 ───────────────────────────────────────────────────────── */
.qz-banks{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:.6rem;margin:0 0 1rem}
.qz-bank{
  appearance:none;text-align:left;font:inherit;color:inherit;cursor:pointer;
  border:1px solid var(--border);border-radius:1rem;background:var(--card);
  padding:.85rem .9rem;box-shadow:var(--shadow-sm);
  transition:border-color .16s ease,background .16s ease,translate .16s ease;
}
.qz-bank:hover{translate:0 -1px;border-color:color-mix(in srgb,var(--primary) 30%,var(--border))}
.qz-bank.is-on{border-color:color-mix(in srgb,var(--primary) 45%,var(--border));
  background:color-mix(in srgb,var(--primary) 5%,var(--card))}
.qz-bank-t{display:block;font-size:.875rem;font-weight:600;margin:0 0 .1rem}
.qz-bank-n{display:block;font-size:.75rem;color:var(--muted-foreground);font-variant-numeric:tabular-nums;margin:0 0 .5rem}
.qz-acc{margin:0}
.qz-acc-h{
  display:flex;align-items:center;gap:.5rem;width:100%;
  appearance:none;border:0;border-bottom:1px solid var(--border);background:transparent;color:inherit;
  font:inherit;font-size:.875rem;font-weight:500;text-align:left;
  padding:.6rem .2rem;min-height:44px;cursor:pointer;
}
.qz-acc-h:hover{background:color-mix(in srgb,var(--foreground) 4%,transparent)}
.qz-acc-h .qz-caret{flex:0 0 auto;font-size:.7rem;opacity:.55;transition:rotate .2s var(--qz-ease)}
.qz-acc-h[aria-expanded="true"] .qz-caret{rotate:90deg}
.qz-acc-b{padding:.1rem 0 .5rem}
.qz-node{
  display:flex;align-items:center;gap:.6rem;width:100%;
  appearance:none;border:0;border-bottom:1px dashed var(--qz-rule);background:transparent;color:inherit;
  font:inherit;font-size:.84375rem;text-align:left;padding:.5rem .2rem .5rem .9rem;
  min-height:44px;cursor:pointer;
  transition:background .16s ease;
}
.qz-node:last-child{border-bottom:0}
.qz-node:hover{background:color-mix(in srgb,var(--foreground) 4%,transparent)}
.qz-node-t{flex:1 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.qz-node-m{flex:0 0 auto;display:flex;align-items:center;gap:.4rem;font-size:.71875rem;
  color:var(--muted-foreground);font-variant-numeric:tabular-nums}
.qz-node .qz-bar{flex:0 0 3.5rem;width:3.5rem}
.qz-filterbar{display:flex;align-items:center;gap:.35rem;flex-wrap:wrap;margin:0 0 .8rem}

/* ── 答题工作台：双栏 ───────────────────────────────────────────────── */
.qz-wb{display:grid;grid-template-columns:minmax(0,1fr) 280px;gap:1.15rem;align-items:start}
.qz-wb.is-noside{grid-template-columns:minmax(0,1fr)}
.qz-wb-main{min-width:0}
.qz-wb-head{display:flex;align-items:center;gap:.5rem;flex-wrap:wrap;margin:0 0 .7rem}
.qz-wb-title{font-size:.9375rem;font-weight:600;min-width:0;overflow:hidden;
  text-overflow:ellipsis;white-space:nowrap;flex:1 1 10rem}
.qz-wb-count{font-size:.78125rem;color:var(--muted-foreground);font-variant-numeric:tabular-nums}
.qz-wb-side{
  position:sticky;top:calc(var(--topbar-h,74px) + 4rem);align-self:start;
  max-height:calc(100dvh - var(--topbar-h,74px) - 5rem);overflow-y:auto;
  background:var(--card);border:1px solid var(--border);border-radius:1rem;
  box-shadow:var(--shadow-sm);padding:.85rem .8rem;
}
.qz-wb.is-noside .qz-wb-side{display:none}
.qz-sheet-h{display:flex;align-items:center;gap:.4rem;margin:0 0 .5rem;
  font-size:.8125rem;font-weight:600}
.qz-sheet-h .qz-tool{margin-left:auto}
.qz-sheet{display:grid;grid-template-columns:repeat(auto-fill,minmax(2rem,1fr));gap:.25rem}
.qz-sheet-b{
  position:relative;
  appearance:none;border:1px solid var(--border);background:transparent;color:inherit;
  font:inherit;font-size:.71875rem;font-variant-numeric:tabular-nums;
  min-height:2rem;border-radius:.35rem;cursor:pointer;
  display:flex;align-items:center;justify-content:center;
  transition:background .16s ease,border-color .16s ease;
}
.qz-sheet-b:hover{border-color:color-mix(in srgb,var(--primary) 40%,var(--border))}
.qz-sheet-b[data-s="ok"]{background:var(--qz-ok-soft);border-color:color-mix(in srgb,var(--qz-ok) 45%,transparent);color:var(--qz-ok)}
.qz-sheet-b[data-s="bad"]{background:var(--qz-bad-soft);border-color:color-mix(in srgb,var(--qz-bad) 45%,transparent);color:var(--qz-bad)}
.qz-sheet-b[data-s="warn"]{background:var(--qz-warn-soft);border-color:color-mix(in srgb,var(--qz-warn) 45%,transparent);color:var(--qz-warn)}
.qz-sheet-b[data-cur="1"]{border-color:var(--primary);box-shadow:inset 0 0 0 1px var(--primary);font-weight:600}
.qz-sheet-b[data-mark="1"]::after{content:"";position:absolute;top:.18rem;right:.18rem;width:.26rem;height:.26rem;border-radius:999px;background:var(--qz-warn)}
.qz-legend{display:flex;flex-wrap:wrap;gap:.45rem;margin:.6rem 0 0;font-size:.6875rem;
  color:var(--muted-foreground)}
.qz-legend span{display:inline-flex;align-items:center;gap:.22rem}
.qz-legend i{width:.6rem;height:.6rem;border-radius:.2rem;border:1px solid var(--border);display:inline-block}
.qz-legend i[data-s="ok"]{background:var(--qz-ok-soft);border-color:color-mix(in srgb,var(--qz-ok) 45%,transparent)}
.qz-legend i[data-s="bad"]{background:var(--qz-bad-soft);border-color:color-mix(in srgb,var(--qz-bad) 45%,transparent)}
.qz-legend i[data-s="warn"]{background:var(--qz-warn-soft);border-color:color-mix(in srgb,var(--qz-warn) 45%,transparent)}
.qz-legend i[data-s="cur"]{background:transparent;border-color:var(--primary);box-shadow:inset 0 0 0 1px var(--primary)}

/* ── 题目本体 ───────────────────────────────────────────────────────── */
.qz-qmeta{display:flex;align-items:center;gap:.35rem;flex-wrap:wrap;margin:0 0 .6rem}
.qz-qstem{font-size:1.0625rem;line-height:1.8;margin:0 0 .9rem;overflow-wrap:anywhere;word-break:break-word}
.qz-qstem strong{font-weight:600}
.qz-qstem mark{background:transparent;padding:0;border-radius:.2rem;font-weight:500}
.qz-qstem mark.qz-ok{color:var(--qz-ok);background:var(--qz-ok-soft)}
.qz-qstem mark.qz-bad{color:var(--qz-bad);background:var(--qz-bad-soft)}
.qz-case{
  position:sticky;top:calc(var(--topbar-h,74px) + 3.6rem);z-index:8;
  margin:0 0 .85rem;border:1px solid color-mix(in srgb,var(--graph-accent) 26%,var(--border));
  border-radius:.75rem;background:color-mix(in srgb,var(--graph-accent) 6%,var(--card));
  box-shadow:var(--shadow-sm);overflow:hidden;
}
.qz-case-h{display:flex;align-items:center;gap:.4rem;width:100%;
  appearance:none;border:0;background:transparent;color:inherit;font:inherit;
  font-size:.78125rem;font-weight:600;text-align:left;padding:.5rem .75rem;min-height:36px;cursor:pointer}
.qz-case-h .qz-caret{font-size:.7rem;opacity:.6;transition:rotate .2s var(--qz-ease)}
.qz-case-h[aria-expanded="true"] .qz-caret{rotate:90deg}
.qz-case-b{padding:0 .8rem .7rem;font-size:.875rem;line-height:1.75;max-height:34vh;overflow-y:auto;
  overflow-wrap:anywhere}
.qz-pool{
  margin:0 0 .85rem;padding:.7rem .85rem;border-radius:.75rem;
  border:1px dashed color-mix(in srgb,var(--primary) 30%,var(--border));
  background:color-mix(in srgb,var(--primary) 4%,transparent);
  font-size:.875rem;line-height:1.7;
}
.qz-pool-h{display:block;font-size:.71875rem;font-weight:600;letter-spacing:.02em;
  color:var(--muted-foreground);margin:0 0 .35rem}
.qz-pool ol{margin:0;padding-left:1.2rem}
.qz-pool li{margin:.1rem 0}
.qz-pool .qz-k{font-weight:600;opacity:.65;font-variant-numeric:tabular-nums}
.qz-opts{display:flex;flex-direction:column;gap:.5rem;margin:0 0 .9rem}
.qz-opt{
  position:relative;appearance:none;text-align:left;font:inherit;color:inherit;
  font-size:.90625rem;line-height:1.65;
  border:1px solid var(--border);border-radius:999px;background:transparent;
  padding:.62rem .95rem;min-height:44px;cursor:pointer;
  display:flex;align-items:flex-start;gap:.5rem;
  transition:background .16s ease,border-color .16s ease,translate .16s ease;
  overflow-wrap:anywhere;
}
.qz-opt:hover{background:color-mix(in srgb,var(--foreground) 5%,transparent);translate:2px 0}
.qz-opt .qz-k{flex:0 0 auto;font-weight:600;opacity:.6;font-variant-numeric:tabular-nums}
.qz-opt .qz-ot{flex:1 1 auto;min-width:0;white-space:pre-wrap}
.qz-opt[data-state="sel"]{border-color:color-mix(in srgb,var(--primary) 45%,var(--border));
  background:color-mix(in srgb,var(--primary) 8%,transparent)}
.qz-opt[data-state="ok"]{border-color:color-mix(in srgb,var(--qz-ok) 60%,transparent);
  background:var(--qz-ok-soft);color:var(--qz-ok)}
.qz-opt[data-state="bad"]{border-color:color-mix(in srgb,var(--qz-bad) 60%,transparent);
  background:var(--qz-bad-soft);color:var(--qz-bad)}
.qz-opt[data-state="miss"]{border-color:color-mix(in srgb,var(--qz-ok) 50%,transparent);
  border-style:dashed;color:var(--qz-ok)}
.qz-opt[data-state="dim"]{opacity:.55}
.qz-opt[disabled]{cursor:default;translate:none}
.qz-opt[disabled]:hover{background:transparent}
.qz-opt[data-state="sel"]:hover,.qz-opt[data-state="ok"]:hover,
.qz-opt[data-state="bad"]:hover,.qz-opt[data-state="miss"]:hover{translate:none}

.qz-acts{display:flex;align-items:center;gap:.5rem;flex-wrap:wrap;margin:.2rem 0 .9rem}
.qz-self{display:flex;gap:.45rem;flex-wrap:wrap;margin:.6rem 0 .2rem}
.qz-draft{margin:.5rem 0 0}
.qz-draft-h{display:flex;align-items:center;gap:.4rem;font-size:.78125rem;color:var(--muted-foreground);
  margin:0 0 .3rem}
.qz-draft textarea{min-height:4.5rem;font-size:.84375rem}

/* ── 解析区 ─────────────────────────────────────────────────────────── */
.qz-explain{margin:.2rem 0 0}
.qz-explain-sec{
  margin:0 0 .6rem;padding:.75rem .9rem;border-radius:.75rem;
  background:color-mix(in srgb,var(--muted) 34%,transparent);
  font-size:.875rem;line-height:1.8;overflow-wrap:anywhere;
}
.qz-explain-sec:last-child{margin-bottom:0}
.qz-explain-sec.is-ans{background:color-mix(in srgb,var(--graph-accent) 8%,transparent)}
.qz-explain-sec.is-bad{background:var(--qz-bad-soft)}
.qz-explain-h{display:block;font-size:.71875rem;font-weight:600;letter-spacing:.03em;
  color:var(--muted-foreground);margin:0 0 .3rem}
.qz-explain-sec.is-ans .qz-explain-h{color:var(--graph-accent)}
.qz-ansline{font-size:.9375rem;font-weight:600;margin:0 0 .35rem;font-variant-numeric:tabular-nums}
.qz-ansline.is-ok{color:var(--qz-ok)}
.qz-ansline.is-bad{color:var(--qz-bad)}

/* SRS 徽章与微调药丸：只在计划模式里出现，是「这道题下次什么时候再见」的唯一出口。 */
.qz-srs{display:flex;align-items:center;gap:.4rem;flex-wrap:wrap;margin:.55rem 0 0}
.qz-srs-badge{
  display:inline-flex;align-items:center;gap:.25rem;font-size:.75rem;line-height:1.6;
  padding:0 .45rem;border-radius:.35rem;font-variant-numeric:tabular-nums;
  border:1px solid color-mix(in srgb,var(--graph-accent) 35%,transparent);
  background:color-mix(in srgb,var(--graph-accent) 9%,transparent);color:var(--graph-accent);
}
.qz-srs-act{
  appearance:none;border:1px solid var(--border);background:transparent;color:inherit;
  font:inherit;font-size:.71875rem;line-height:1.4;min-height:30px;padding:0 .55rem;
  border-radius:999px;cursor:pointer;transition:background .16s ease,border-color .16s ease;
}
.qz-srs-act:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent)}
.qz-srs-act[disabled]{opacity:.45;cursor:default}

/* ── 私人笔记 ───────────────────────────────────────────────────────── */
.qz-note{margin:.8rem 0 0;border-top:1px dashed var(--qz-rule);padding-top:.7rem}
.qz-note-h{display:flex;align-items:center;gap:.4rem;flex-wrap:wrap;font-size:.78125rem;
  color:var(--muted-foreground);margin:0 0 .35rem}
.qz-note-h .qz-sp{font-size:.71875rem;color:var(--graph-accent)}
.qz-note textarea{min-height:3.6rem;font-size:.84375rem}

/* ── 关联本站笔记 ───────────────────────────────────────────────────── */
.qz-rel{margin:.8rem 0 0}
.qz-rel-h{font-size:.78125rem;color:var(--muted-foreground);margin:0 0 .4rem}
.qz-rel-list{display:grid;grid-template-columns:repeat(auto-fill,minmax(13rem,1fr));gap:.5rem}
.qz-rel-card{
  display:block;border:1px solid var(--border);border-radius:.75rem;padding:.6rem .7rem;
  background:var(--card);color:inherit;text-decoration:none;
  transition:border-color .16s ease,background .16s ease,translate .16s ease;
}
.qz-rel-card:hover{translate:0 -1px;border-color:color-mix(in srgb,var(--primary) 30%,var(--border));
  background:color-mix(in srgb,var(--foreground) 3%,var(--card))}
.qz-rel-t{display:block;font-size:.8125rem;font-weight:600;margin:0 0 .15rem;
  overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.qz-rel-s{display:block;font-size:.71875rem;color:var(--muted-foreground);line-height:1.6;
  max-height:2.9em;overflow:hidden}
.qz-rel-hd{display:block;font-size:.6875rem;color:var(--graph-accent);margin:.2rem 0 0}

/* ── 移动端底部操作栏 ───────────────────────────────────────────────── */
.qz-mbar{
  display:none;position:fixed;left:0;right:0;bottom:0;z-index:56;
  align-items:center;gap:.35rem;overflow-x:hidden;
  padding:.45rem .6rem calc(.45rem + env(safe-area-inset-bottom,0px));
  background:color-mix(in srgb,var(--background) 94%,transparent);
  backdrop-filter:blur(12px);-webkit-backdrop-filter:blur(12px);
  border-top:1px solid var(--border);
}
.qz-mbar-b{
  appearance:none;border:1px solid var(--border);background:transparent;color:inherit;
  font:inherit;font-size:.78125rem;line-height:1.2;
  min-height:44px;min-width:44px;padding:0 .55rem;border-radius:999px;cursor:pointer;
  display:inline-flex;align-items:center;justify-content:center;gap:.25rem;
  transition:background .16s ease,border-color .16s ease;
}
.qz-mbar-b:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent)}
.qz-mbar-b.is-primary{border-color:color-mix(in srgb,var(--primary) 45%,var(--border));
  background:color-mix(in srgb,var(--primary) 10%,transparent);font-weight:500}
.qz-mbar-b.is-on{color:var(--graph-accent);border-color:color-mix(in srgb,var(--graph-accent) 50%,transparent)}
.qz-mbar-b.is-wide{flex:1 1 auto}
.qz-mbar-n{font-variant-numeric:tabular-nums}

/* ── 弹窗 / 抽屉 / 提示 ─────────────────────────────────────────────── */
.qz-veil{
  position:fixed;inset:0;z-index:80;display:flex;align-items:center;justify-content:center;
  padding:1rem;overflow-x:hidden;
  background:color-mix(in srgb,var(--foreground) 38%,transparent);
  animation:qz-fade .18s var(--qz-ease);
}
@keyframes qz-fade{from{opacity:0}to{opacity:1}}
.qz-dialog{
  width:100%;max-width:32rem;max-height:88dvh;display:flex;flex-direction:column;
  background:var(--card);border:1px solid var(--border);border-radius:1rem;
  box-shadow:var(--shadow-sm);overflow:hidden;
  animation:qz-rise .24s var(--qz-ease);
}
@keyframes qz-rise{from{opacity:0;translate:0 12px}to{opacity:1;translate:0 0}}
.qz-dialog-h{display:flex;align-items:center;gap:.5rem;padding:.85rem 1rem;
  border-bottom:1px solid var(--border);font-size:.9375rem;font-weight:600}
.qz-dialog-h .qz-tool{margin-left:auto}
.qz-dialog-b{padding:.9rem 1rem;overflow-y:auto;min-height:0;flex:1 1 auto}
.qz-dialog-f{display:flex;align-items:center;gap:.45rem;flex-wrap:wrap;
  padding:.75rem 1rem;border-top:1px solid var(--border)}
.qz-dialog-f .qz-sp{display:flex;gap:.45rem;flex-wrap:wrap}

.qz-drawer{
  position:fixed;top:0;right:0;bottom:0;z-index:90;width:min(27rem,94vw);
  display:flex;flex-direction:column;overflow-x:hidden;
  background:var(--card);border-left:1px solid var(--border);
  box-shadow:var(--shadow-sm);
  translate:101% 0;transition:translate .3s var(--qz-ease);
}
.qz-drawer.is-open{translate:0 0}
.qz-drawer-h{display:flex;align-items:center;gap:.45rem;padding:.7rem .9rem;
  border-bottom:1px solid var(--border);font-size:.875rem;font-weight:600}
.qz-drawer-h .qz-tool{margin-left:auto}
.qz-drawer-b{flex:1 1 auto;min-height:0;overflow-y:auto;padding:.85rem .9rem}
.qz-drawer-f{display:flex;align-items:flex-end;gap:.4rem;padding:.6rem .9rem;
  border-top:1px solid var(--border)}
.qz-drawer-f textarea{min-height:2.6rem;max-height:8rem;resize:none}
.qz-ask-q{margin:0 0 .7rem;padding:.55rem .7rem;border-radius:.75rem;
  background:color-mix(in srgb,var(--primary) 7%,transparent);font-size:.8125rem;line-height:1.7}
.qz-ask-a{margin:0 0 .8rem;font-size:.875rem;line-height:1.85;overflow-wrap:anywhere}
.qz-ask-a p{margin:0 0 .5rem}
.qz-ask-stage{display:flex;align-items:center;gap:.4rem;font-size:.75rem;
  color:var(--muted-foreground);margin:0 0 .5rem}
.qz-ask-src{display:flex;flex-wrap:wrap;gap:.3rem;margin:.4rem 0 0}
.qz-ask-src a{font-size:.71875rem;color:var(--muted-foreground);text-decoration:none;
  border:1px solid var(--border);border-radius:.35rem;padding:.05rem .35rem}
.qz-ask-src a:hover{color:var(--foreground)}

.qz-toast{
  position:fixed;left:50%;bottom:calc(4.6rem + env(safe-area-inset-bottom,0px));z-index:95;
  translate:-50% 0;max-width:min(26rem,92vw);
  padding:.5rem .9rem;border-radius:999px;
  background:var(--primary);color:var(--primary-foreground);
  font-size:.8125rem;line-height:1.5;box-shadow:var(--shadow-sm);
  animation:qz-toast-in .24s var(--qz-ease);
}
.qz-toast.is-bad{background:var(--qz-bad);color:#fff}
@keyframes qz-toast-in{from{opacity:0;translate:-50% 10px}to{opacity:1;translate:-50% 0}}

/* ── 模拟考场 ───────────────────────────────────────────────────────── */
.qz-exam-hero{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:.7rem;margin:0 0 1rem}
.qz-exam-opt{
  appearance:none;text-align:left;font:inherit;color:inherit;cursor:pointer;
  border:1px solid var(--border);border-radius:1rem;background:var(--card);
  box-shadow:var(--shadow-sm);padding:1rem 1.05rem;
  transition:border-color .16s ease,translate .16s ease;
}
.qz-exam-opt:hover{translate:0 -1px;border-color:color-mix(in srgb,var(--primary) 32%,var(--border))}
.qz-exam-opt b{display:block;font-size:.9375rem;margin:0 0 .2rem}
.qz-exam-opt span{display:block;font-size:.78125rem;color:var(--muted-foreground);line-height:1.6}
.qz-timer{
  display:inline-flex;align-items:center;gap:.3rem;font-variant-numeric:tabular-nums;
  font-size:.875rem;font-weight:600;padding:0 .6rem;border-radius:999px;min-height:32px;
  border:1px solid var(--border);background:color-mix(in srgb,var(--foreground) 5%,transparent);
}
.qz-timer.is-warn{color:var(--qz-bad);border-color:color-mix(in srgb,var(--qz-bad) 45%,transparent);
  background:var(--qz-bad-soft)}
.qz-report{margin:0 0 1rem}
.qz-report-score{display:flex;align-items:baseline;gap:.5rem;flex-wrap:wrap;margin:0 0 .2rem}
.qz-report-score b{font-size:2rem;font-weight:600;font-variant-numeric:tabular-nums;line-height:1.2}
.qz-report-score span{font-size:.8125rem;color:var(--muted-foreground)}
.qz-typebar{display:grid;grid-template-columns:6.5rem minmax(0,1fr) 4rem;gap:.5rem;
  align-items:center;font-size:.78125rem;margin:.35rem 0}
.qz-typebar .qz-bar{height:6px}
.qz-typebar-n{text-align:right;font-variant-numeric:tabular-nums;color:var(--muted-foreground)}
.qz-hist{margin:0}
.qz-hist-row{display:flex;align-items:center;gap:.6rem;padding:.5rem .1rem;
  border-bottom:1px dashed var(--qz-rule);font-size:.8125rem}
.qz-hist-row:last-child{border-bottom:0}
.qz-hist-t{flex:1 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.qz-hist-m{flex:0 0 auto;font-size:.71875rem;color:var(--muted-foreground);font-variant-numeric:tabular-nums}

/* ── 搜题 / 错题本 / 收藏夹 ─────────────────────────────────────────── */
.qz-filters{display:grid;grid-template-columns:minmax(0,1fr) repeat(4,minmax(0,8.5rem));gap:.45rem;
  align-items:center;margin:0 0 .8rem}
.qz-filters .qz-input{min-height:36px}
.qz-res{margin:0}
.qz-res-row{
  display:flex;align-items:flex-start;gap:.6rem;padding:.65rem .1rem;
  border-bottom:1px solid var(--border);font-size:.84375rem;line-height:1.7;
}
.qz-res-row:last-child{border-bottom:0}
.qz-res-n{flex:0 0 2.2rem;font-size:.71875rem;color:var(--muted-foreground);
  font-variant-numeric:tabular-nums;padding-top:.1rem}
.qz-res-b{flex:1 1 auto;min-width:0}
.qz-res-t{display:block;margin:0 0 .15rem;overflow-wrap:anywhere}
.qz-res-m{display:flex;align-items:center;gap:.3rem;flex-wrap:wrap;margin:.2rem 0 0;
  font-size:.71875rem;color:var(--muted-foreground)}
.qz-res-a{flex:0 0 auto;display:flex;align-items:center;gap:.3rem;flex-wrap:wrap}
.qz-res-note{margin:.3rem 0 0;padding:.35rem .5rem;border-radius:.5rem;
  background:color-mix(in srgb,var(--foreground) 4%,transparent);font-size:.75rem;line-height:1.7;
  color:var(--muted-foreground);overflow-wrap:anywhere}
.qz-pager{display:flex;align-items:center;justify-content:center;gap:.5rem;margin:.9rem 0 0;
  font-size:.78125rem;color:var(--muted-foreground)}

/* ── 双端适配 ───────────────────────────────────────────────────────── */
@media (max-width:860px){
  .fns-quiz{padding:0 .8rem 6.5rem}
  .qz-top{margin:0 -.8rem .7rem;padding:.45rem .8rem;gap:.4rem}
  /* 0px 横向溢出的硬约束：每个可能撑破 100% 的容器都显式钉住宽度与最小尺寸。
     min-width:0 是关键：flex/grid 子项的自动最小尺寸等于 min-content，
     一条 nowrap 的长标题或一排不换行的药丸就足以把整页推宽 263px。
     .qz-top 刻意不在名单里：它靠负外边距铺满视口，max-width:100% 会把它夹回
     内容盒宽度，反而在右侧留下一条 0.8rem 的缝。 */
  .fns-quiz,.qz-tabs,#qz-view,.qz-wb,.qz-wb-main,.qz-card,
  .qz-tools,.qz-filterbar,.qz-filters,.qz-hero,.qz-explain-sec,.qz-pool,
  .qz-rel-list,.qz-res-row,.qz-tree{min-width:0;max-width:100%}
  .qz-tabs{flex:1 1 100%;order:2;width:100%;max-width:100%;overflow-x:auto}
  .qz-tools{order:1;margin-left:auto;flex:1 1 100%;justify-content:flex-end}
  /* 长题干、选项、表格与代码不断词就会横向撑破屏幕；手机上必须允许在任意位置折行。 */
  .qz-qstem,.qz-opt,.qz-opt .qz-ot,.qz-explain-sec,.qz-pool,.qz-case-b,
  .qz-res-t,.qz-res-note,.qz-rel-t,.qz-rel-s,.qz-ask-a{overflow-wrap:anywhere;word-break:break-word}
  .qz-opt .qz-ot{white-space:pre-wrap}
  .qz-badge{max-width:100%;white-space:normal}
  /* 移动端所有可点目标 44px：手指不是指针，36px 的胶囊在真机上按不中。 */
  .qz-tab,.qz-tool,.qz-btn,.qz-pill,.qz-plan-tab,.qz-mbar-b,.qz-sheet-b,
  .qz-mig-x,.qz-srs-act,.qz-badge-btn{min-height:44px}
  .qz-input,.qz-select{min-height:44px}
  /* iOS 在聚焦字号小于 16px 的输入框时会自动放大整页，而放大后不会自己缩回去。
     移动端把输入类控件抬到 1rem 是唯一可靠的修法。 */
  .qz-input,.qz-select,.qz-textarea{font-size:1rem}
  .qz-tool{min-width:44px}
  .qz-sheet-b{min-height:44px;min-width:44px}
  .qz-h{font-size:1.0625rem}
  .qz-card{padding:1rem .9rem;border-radius:1rem}
  .qz-stats{grid-template-columns:repeat(2,minmax(0,1fr))}
  .qz-stat:nth-child(2){border-right:0}
  .qz-stat:nth-child(-n+2){border-bottom:1px solid var(--border)}
  .qz-banks{grid-template-columns:minmax(0,1fr);gap:.45rem}
  .qz-bank{display:flex;align-items:center;gap:.6rem;padding:.7rem .8rem}
  .qz-bank-t{flex:0 0 auto;margin:0}
  .qz-bank-n{flex:1 1 auto;margin:0;text-align:right}
  .qz-bank .qz-bar{flex:0 0 3.5rem;width:3.5rem}
  .qz-wb{grid-template-columns:minmax(0,1fr);gap:.6rem}
  /* 答题卡在手机上是一张底部抽屉，不是右栏：280px 的侧栏在 375px 的屏幕上
     会把题干挤成一条竖线。 */
  .qz-wb-side{
    position:fixed;left:0;right:0;bottom:0;top:auto;z-index:70;
    max-height:72dvh;border-radius:1rem 1rem 0 0;border-bottom:0;
    padding:.85rem .9rem calc(5rem + env(safe-area-inset-bottom,0px));
    translate:0 101%;transition:translate .3s var(--qz-ease);
    box-shadow:var(--shadow-sm);overflow-y:auto;
  }
  .qz-wb-side.is-open{translate:0 0}
  .qz-mbar{display:flex}
  .qz-qstem{font-size:1rem}
  .qz-case{position:static;max-height:none}
  .qz-case-b{max-height:26vh}
  .qz-exam-hero{grid-template-columns:minmax(0,1fr)}
  .qz-filters{grid-template-columns:repeat(2,minmax(0,1fr))}
  .qz-filters .qz-input{grid-column:1 / -1}
  .qz-typebar{grid-template-columns:5.2rem minmax(0,1fr) 3.4rem;font-size:.75rem}
  .qz-drawer{top:auto;left:0;right:0;bottom:0;width:auto;height:74dvh;
    border-left:0;border-top:1px solid var(--border);border-radius:1rem 1rem 0 0;
    translate:0 101%}
  .qz-drawer.is-open{translate:0 0}
  .qz-dialog{max-height:92dvh}
  .qz-rel-list{grid-template-columns:minmax(0,1fr)}
  .qz-res-row{flex-wrap:wrap}
  .qz-res-a{width:100%;justify-content:flex-end}
}

@media (prefers-reduced-motion:reduce){
  .qz-tab,.qz-tool,.qz-btn,.qz-pill,.qz-plan-tab,.qz-mbar-b,.qz-sheet-b,.qz-opt,
  .qz-bank,.qz-node,.qz-acc-h .qz-caret,.qz-case-h .qz-caret,.qz-rel-card,.qz-srs-act,
  .qz-mig-x,.qz-badge-btn,.qz-bar i,.qz-drawer,.qz-wb-side,.qz-explain-sec,
  .qz-input,.qz-select,.qz-textarea,.qz-tree-row,.qz-exam-opt,.qz-hist-row{
    transition:none;animation:none;
  }
  .qz-btn:hover,.qz-opt:hover,.qz-bank:hover,.qz-rel-card:hover,.qz-exam-opt:hover{translate:none}
  .qz-dot{animation:none;opacity:.6}
  .qz-veil,.qz-dialog,.qz-toast{animation:none}
  .qz-drawer,.qz-wb-side{transition:none}
}
`

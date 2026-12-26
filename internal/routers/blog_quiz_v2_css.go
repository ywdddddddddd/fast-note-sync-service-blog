package routers

// 刷题工作台 v2 的两份样式：口令解锁页与工作台本体。
//
// 为什么单独一个文件：/blog/quiz 与 /blog/quiz/wrong-book 共用同一套组件（焦点页、二级页、
// 答题卡、解析区、AI 抽屉），而这两页的模板由另一条工作线负责。样式单独成文件，页面模板只负责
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
// 排版：只有四级字号，全部乘 --qz-scale。图标：零 emoji，只有 16px 线性内联 SVG。
// 动效：主曲线 cubic-bezier(.22,1,.36,1)，强调回弹 cubic-bezier(.34,1.4,.44,1)，
// 入场位移只用 translate 属性（不用 transform），任何 :active 都不缩放
// （按下缩小会让指针落到盒子之外，浏览器判定这不是一次点击）。

// blogStudyGateCSS 是口令解锁页的样式，/blog/quiz 与 /blog/shelf 共用。
//
// 极简暖纸色：一张卡、一个输入框、一个按钮。这一页唯一的任务是让读者把口令输对，
// 任何多余的东西都在拖慢它——所以没有导航、没有页脚装饰、没有插图。
//
// 它期望的标记（类名即契约，页面模板按这个结构写就能直接生效）：
//
//	<div class="fns-gate">
//	  <form class="gate-card" method="post">
//	    <div class="gate-lock">…</div>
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
const blogQuizV2CSS = `
/* ── 四级字号阶梯：全文件唯一的比例尺 ──────────────────────────────────
   1 级 12px · 眉标 / 徽章 / 提示
   2 级 15.5px · 正文 / 选项 / 解析 / 笔记 / 按钮
   3 级 18px · 题干 / 共用病例 / 卡片主标题
   4 级 26px · 页面标题 / 焦点主页主标题 / 核心数字

   四个值都乘 --qz-scale，而 --qz-scale 声明在 :root 上：自定义属性里的 var() 在
   声明它的那个元素上求值，所以只有把 --qz-scale 放在 :root，下面四个 calc 才会
   跟着 <html> 上的内联值一起变。上一版把缩放变量放在根容器上、又写了 93 条绝对
   rem，字号开关唯一的效果是「按钮高亮搬了个家」——这是那个缺陷的结构性修法。 */
:root{
  --qz-scale:1;
  --qz-fs-1:calc(.75rem * var(--qz-scale));
  --qz-fs-2:calc(.96875rem * var(--qz-scale));
  --qz-fs-3:calc(1.125rem * var(--qz-scale));
  --qz-fs-4:calc(1.625rem * var(--qz-scale));
  --qz-ease:cubic-bezier(.22,1,.36,1);
  --qz-spring:cubic-bezier(.34,1.4,.44,1);
  --qz-mono:var(--font-mono,ui-monospace,SFMono-Regular,Menlo,Consolas,monospace);
}

/* ── 根容器与局部语义色 ────────────────────────────────────────────────
   --qz-ok / --qz-bad / --qz-warn 是本页自己的语义色，不进全站令牌：对错红绿只在答题语境里
   有意义，提到 :root 会让它们出现在毫不相干的页面上。
   暗色轨道提亮一档：#3f7d4e 在 #1a1a1a 上几乎看不见。 */
.fns-quiz{
  --qz-ok:#3f7d4e;
  --qz-bad:#c2503f;
  --qz-warn:#96762c;
  --qz-ok-soft:color-mix(in srgb,var(--qz-ok) 12%,transparent);
  --qz-bad-soft:color-mix(in srgb,var(--qz-bad) 11%,transparent);
  --qz-warn-soft:color-mix(in srgb,var(--qz-warn) 15%,transparent);
  --qz-rule:color-mix(in srgb,var(--foreground) 10%,transparent);
  /* width:100% 不是装饰。父级 .shell 是 flex column，而本元素有 margin:0 auto：
     交叉轴上的 auto 外边距会取消 stretch，元素退化成 fit-content 宽度——
     手机上 max-content 是 638px，于是整个工作台比 390px 的视口宽出 263px。
     width:100% + box-sizing:border-box 把它钉回容器宽度，max-width 仍然管桌面。 */
  width:100%;min-width:0;max-width:1080px;margin:0 auto;padding:0 1rem 5.5rem;
  color:var(--foreground);font-size:var(--qz-fs-2);line-height:1.65;
  /* clip 而不是 hidden：hidden 会创建滚动容器，页面里所有 position:sticky
     （沉浸顶栏、共用病例）都会改成相对这个盒子吸顶，等于全部失效。
     这一条与 html 上的 overflow-x:clip 是同一个理由。 */
  overflow-x:clip;
}
.fns-quiz *,.fns-quiz *::before,.fns-quiz *::after{box-sizing:border-box}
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
  --qz-warn:#96762c;
  --qz-ok-soft:color-mix(in srgb,var(--qz-ok) 12%,transparent);
  --qz-bad-soft:color-mix(in srgb,var(--qz-bad) 11%,transparent);
  --qz-warn-soft:color-mix(in srgb,var(--qz-warn) 15%,transparent);
  --qz-rule:color-mix(in srgb,var(--foreground) 10%,transparent);
  color:var(--foreground);font-size:var(--qz-fs-2);line-height:1.65;
}
html.dark .qz-float{--qz-ok:#7fbd8e;--qz-bad:#e06c5b;--qz-warn:#d8b15c}
@media (prefers-color-scheme:dark){
  html:not(.light) .qz-float{--qz-ok:#7fbd8e;--qz-bad:#e06c5b;--qz-warn:#d8b15c}
}

/* ── 沉浸刷题态 ────────────────────────────────────────────────────────
   进任何队列就给 body 加 .qz-immersive，退出就移除。全站顶栏、页脚、移动抽屉、
   胶囊一起退场：上一版把 6 个页签 + 5 个圆钮钉在题干上方，手机上两条横栏吃掉
   24% 的视口，而真正要读的只有一道题。 */
body.qz-immersive .topbar,
body.qz-immersive .footer,
body.qz-immersive .mnav,
body.qz-immersive .dock{display:none!important}
body.qz-immersive{background:var(--background)}

/* ── 通用排版与容器 ─────────────────────────────────────────────────── */
.qz-h{margin:0 0 .3rem;font-size:var(--qz-fs-4);font-weight:700;letter-spacing:-.022em;line-height:1.25}
.qz-h2{margin:0 0 .3rem;font-size:var(--qz-fs-3);font-weight:600;letter-spacing:-.01em;line-height:1.4}
.qz-sub{margin:0 0 1rem;font-size:var(--qz-fs-2);line-height:1.65;color:var(--muted-foreground)}
.qz-eyebrow{
  display:block;margin:0 0 .35rem;font-size:var(--qz-fs-1);font-weight:600;
  letter-spacing:.08em;line-height:1.5;color:var(--muted-foreground);
}
.qz-card{
  background:var(--card);border:1px solid var(--border);border-radius:1rem;
  box-shadow:var(--shadow-sm);padding:1.15rem 1.25rem;margin:0 0 1rem;
}
.qz-card-tight{padding:.9rem 1rem}
.qz-row{display:flex;align-items:center;gap:.5rem;flex-wrap:wrap}
.qz-row-tight{gap:.35rem}
.qz-sp{margin-left:auto}
.qz-mono{font-variant-numeric:tabular-nums}
.qz-num{font-variant-numeric:tabular-nums}
.qz-dim{color:var(--muted-foreground)}
.qz-sr{position:absolute;width:1px;height:1px;padding:0;margin:-1px;overflow:hidden;clip:rect(0 0 0 0);white-space:nowrap;border:0}

/* ── 图标键：44×44 热区，16–18px 线性 SVG ─────────────────────────────
   与主站顶栏同一规格：fill:none + stroke:currentColor + 圆头圆角。颜色一律继承，
   浅色/深色/跟随系统三轨都不需要额外规则。 */
.qz-icon{
  appearance:none;border:1px solid transparent;background:transparent;color:inherit;
  width:44px;height:44px;padding:0;border-radius:999px;cursor:pointer;
  display:inline-flex;align-items:center;justify-content:center;
  transition:background .16s ease,border-color .16s ease,color .16s ease;
}
.qz-icon:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent)}
.qz-icon svg{width:18px;height:18px;display:block}
.qz-icon.is-on{color:var(--graph-accent);border-color:color-mix(in srgb,var(--graph-accent) 38%,transparent)}
.qz-icon[disabled]{opacity:.4;cursor:default}

/* ── 焦点主页：不背单词式的今日学习 ─────────────────────────────────── */
.qz-home{display:flex;flex-direction:column;min-height:calc(100dvh - var(--topbar-h,74px) - 9rem)}
.qz-home-top{display:flex;align-items:center;gap:.4rem;min-width:0;margin:0 0 .4rem}
.qz-home-eyebrow{margin:0;padding-left:.15rem}
.qz-plan-top{flex-wrap:wrap}
.qz-planpick{
  appearance:none;border:1px solid transparent;background:transparent;color:inherit;
  font:inherit;font-size:var(--qz-fs-2);font-weight:500;line-height:1.4;
  min-height:44px;padding:0 .5rem 0 .25rem;border-radius:999px;cursor:pointer;
  display:inline-flex;align-items:center;gap:.35rem;max-width:100%;min-width:0;
  transition:background .16s ease,border-color .16s ease;
}
.qz-planpick:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent)}
.qz-planpick span{min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.qz-planpick svg{width:14px;height:14px;flex:0 0 auto;opacity:.55}
.qz-home-tools{display:flex;align-items:center;gap:.15rem;margin-left:auto}

.qz-focus{margin:1.6rem 0 0}
.qz-focus-head{display:flex;align-items:flex-start;justify-content:space-between;gap:.75rem}
.qz-focus-head-l{flex:1 1 auto;min-width:0}
.qz-detail-btn{flex:0 0 auto;margin-top:.15rem}
.qz-rand-focus{
  margin:auto 0;padding:2.2rem 1.8rem;border-radius:1.2rem;
  background:var(--card);border:1px solid var(--border);box-shadow:var(--shadow-sm);
  display:flex;flex-direction:column;gap:1.1rem;
}
.qz-rand-scope-row{
  display:flex;align-items:center;justify-content:space-between;gap:.65rem;flex-wrap:wrap;
  padding:.65rem .85rem;border-radius:.8rem;
  border:1px solid var(--border);background:color-mix(in srgb,var(--foreground) 3%,transparent);
}
.qz-rand-scope-txt{
  flex:1 1 12rem;min-width:0;font-size:var(--qz-fs-2);color:var(--muted-foreground);
  line-height:1.55;overflow-wrap:anywhere;
}
.qz-rand-cta{margin:.35rem 0 0;display:flex;align-items:center;gap:.6rem;flex-wrap:wrap}
.qz-rand-go{min-height:52px;padding:0 1.65rem;font-size:var(--qz-fs-2);font-weight:600}
.qz-focus-title{
  margin:.1rem 0 .35rem;font-size:var(--qz-fs-4);font-weight:700;
  letter-spacing:-.022em;line-height:1.22;
}
.qz-focus-scope{display:flex;gap:.3rem;flex-wrap:wrap;margin:.4rem 0 1.1rem}
.qz-prog{
  position:relative;height:4px;border-radius:999px;overflow:hidden;margin:0 0 1rem;
  background:color-mix(in srgb,var(--foreground) 10%,transparent);
}
.qz-prog i{
  display:block;height:100%;width:0;border-radius:999px;background:var(--graph-accent);
  transition:width .34s var(--qz-ease);
}
.qz-figures{
  display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:.1rem;
  border:1px solid var(--border);border-radius:.75rem;overflow:hidden;
  background:color-mix(in srgb,var(--foreground) 3%,transparent);
}
.qz-figure{padding:.7rem .55rem;text-align:center;border-right:1px solid var(--border)}
.qz-figure:last-child{border-right:0}
.qz-figure-n{
  display:block;font-size:var(--qz-fs-3);font-weight:700;line-height:1.3;
  letter-spacing:-.01em;font-variant-numeric:tabular-nums;
}
.qz-figure-l{display:block;font-size:var(--qz-fs-1);color:var(--muted-foreground);line-height:1.5}
.qz-figure-n.is-ok{color:var(--graph-accent)}
.qz-figure-n.is-warn{color:var(--qz-warn)}

/* 两大核心主按钮。左：开始新学（主色）；右：到期复习（苍绿）。
   数字徽章是这两个按钮唯一的主角——读者扫一眼就知道今天还剩多少。 */
.qz-cta{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:.7rem;margin:1.3rem 0 0}
.qz-cta-b{
  appearance:none;font:inherit;color:inherit;cursor:pointer;text-align:left;
  border:1px solid var(--border);border-radius:1rem;background:var(--card);
  padding:1rem 1.05rem;min-height:104px;
  display:flex;flex-direction:column;justify-content:space-between;gap:.5rem;
  transition:translate .22s var(--qz-ease),border-color .16s ease,background .16s ease;
}
.qz-cta-b:hover{translate:0 -2px}
.qz-cta-b.is-new{
  background:var(--primary);color:var(--primary-foreground);
  border-color:color-mix(in srgb,var(--primary) 60%,var(--border));
}
.qz-cta-b.is-review{
  background:color-mix(in srgb,var(--graph-accent) 9%,var(--card));
  border-color:color-mix(in srgb,var(--graph-accent) 36%,var(--border));
  color:var(--graph-accent);
}
/* 0 题禁用态不整体压成 opacity:.5——苍绿灰字叠半透明在浅色底上会发虚难辨。
   改用中性浅底 + 清晰虚线框 + 高对比度文字，既一眼可辨、又与可点主按钮明确区分。 */
.qz-cta-b[disabled]{
  cursor:default;translate:none;
  background:color-mix(in srgb,var(--foreground) 4%,var(--card));
  border:1px dashed color-mix(in srgb,var(--foreground) 26%,var(--border));
  color:color-mix(in srgb,var(--foreground) 72%,var(--muted-foreground));
}
.qz-cta-b[disabled]:hover{translate:none}
.qz-cta-b[disabled] .qz-cta-n{color:color-mix(in srgb,var(--foreground) 60%,var(--muted-foreground))}
.qz-cta-b[disabled] .qz-cta-h{opacity:1;color:color-mix(in srgb,var(--foreground) 48%,var(--muted-foreground))}
.qz-cta-n{
  display:block;font-size:var(--qz-fs-4);font-weight:700;line-height:1.05;
  letter-spacing:-.022em;font-variant-numeric:tabular-nums;
}
.qz-cta-l{display:block;font-size:var(--qz-fs-2);font-weight:500;line-height:1.4}
.qz-cta-h{display:block;font-size:var(--qz-fs-1);letter-spacing:.08em;opacity:.66;line-height:1.4}
.qz-done{
  margin:1.3rem 0 0;padding:1.2rem 1.1rem;border-radius:1rem;text-align:center;
  border:1px dashed color-mix(in srgb,var(--graph-accent) 34%,var(--border));
  background:color-mix(in srgb,var(--graph-accent) 6%,transparent);
}
.qz-done b{display:block;font-size:var(--qz-fs-3);font-weight:600;letter-spacing:-.01em;margin:0 0 .2rem}
.qz-done span{display:block;font-size:var(--qz-fs-2);color:var(--muted-foreground);line-height:1.6}
.qz-done .qz-btn{margin-top:.8rem}

/* 冷启动：没有任何计划时的温和引导卡 */
.qz-guide{
  margin:1.4rem 0 0;padding:1.6rem 1.2rem;border-radius:1rem;text-align:center;
  border:1px solid var(--border);background:var(--card);box-shadow:var(--shadow-sm);
}
.qz-guide b{display:block;font-size:var(--qz-fs-3);font-weight:600;letter-spacing:-.01em;margin:0 0 .35rem}
.qz-guide p{margin:0 0 1.1rem;font-size:var(--qz-fs-2);line-height:1.65;color:var(--muted-foreground)}
.qz-guide .qz-btn{min-height:48px}
.qz-guide-row{display:flex;align-items:center;justify-content:center;gap:.5rem;flex-wrap:wrap}

/* 次级功能条：一行纯文字 + 悬浮下划线。没有边框、没有大胶囊。 */
.qz-tabs{
  display:flex;align-items:center;gap:.1rem;flex:1 1 auto;min-width:0;
  overflow-x:auto;overflow-y:hidden;overscroll-behavior-x:contain;
  -webkit-overflow-scrolling:touch;scrollbar-width:none;-ms-overflow-style:none;
  scroll-snap-type:x proximity;padding:.1rem 0;margin:1.7rem 0 0;
}
.qz-tabs::-webkit-scrollbar{display:none}
.qz-tab{
  flex:0 0 auto;white-space:nowrap;scroll-snap-align:start;position:relative;
  appearance:none;border:0;background:transparent;color:inherit;
  font:inherit;font-size:var(--qz-fs-2);line-height:1.4;
  min-height:44px;padding:0 .7rem;border-radius:0;cursor:pointer;
  display:inline-flex;align-items:center;gap:.32rem;
  transition:color .16s ease;
}
.qz-tab::after{
  content:"";position:absolute;left:.7rem;right:.7rem;bottom:.5rem;height:1px;
  background:currentColor;opacity:0;translate:0 3px;
  transition:opacity .18s ease,translate .22s var(--qz-ease);
}
.qz-tab:hover::after{opacity:.4;translate:0 0}
.qz-tab.is-on{font-weight:500}
.qz-tab.is-on::after{opacity:.85;translate:0 0}
.qz-tab-n{font-size:var(--qz-fs-1);font-variant-numeric:tabular-nums;opacity:.6}
.qz-tools{display:flex;align-items:center;gap:.3rem;flex:0 0 auto;flex-wrap:wrap;min-width:0;max-width:100%}
/* 焦点主页是纵向 flex，而 .qz-tabs 的 flex:1 1 auto 是为横向顶栏写的：
   在列方向上它会变成「纵向撑满」，把一行次级入口浮到页面中间去。
   这里把它钉回内容高度，并用 margin-top:auto 推到焦点区下方——
   它本来就是这一屏的最后一行。 */
/* 第 7 项「题库管理」进来之后这一行有 7 个标签：390px 上它折成两行并居中。
   每一项都是 flex:0 0 auto + nowrap，容器 overflow:visible，所以既不裁字，也不把视口推宽。 */
.qz-home .qz-tabs{
  flex:0 0 auto;margin-top:auto;padding-top:1.5rem;
  flex-wrap:wrap;justify-content:center;gap:.35rem .9rem;overflow:visible;
}
.qz-home .qz-tabs .qz-tab{padding:0 .25rem}
.qz-home .qz-tabs .qz-tab::after{left:.25rem;right:.25rem}

/* #qz-view 是视图宿主，没有类名，所以必须单独钉一次。
   grid/flex 子项的自动最小尺寸（min-width:auto）等于 min-content，
   内部一条 nowrap 的长标题就能把整页撑宽——手机上表现为右侧被裁掉。 */
#qz-view{min-width:0;max-width:100%}

/* ── 二级页顶栏：返回 + 标题 + 工具 ─────────────────────────────────── */
.qz-sub-top{display:flex;align-items:center;gap:.35rem;min-width:0;margin:0 0 .5rem}
.qz-back{
  appearance:none;border:1px solid transparent;background:transparent;color:inherit;
  font:inherit;font-size:var(--qz-fs-2);line-height:1.4;
  min-height:44px;padding:0 .6rem 0 .35rem;border-radius:999px;cursor:pointer;
  display:inline-flex;align-items:center;gap:.3rem;white-space:nowrap;
  transition:background .16s ease;
}
.qz-back:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent)}
.qz-back svg{width:16px;height:16px;flex:0 0 auto}
.qz-sub-title{
  font-size:var(--qz-fs-3);font-weight:600;letter-spacing:-.01em;line-height:1.4;
  min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;
}

/* ── 迁移横幅 ───────────────────────────────────────────────────────── */
.qz-mig{
  display:flex;align-items:center;gap:.6rem;flex-wrap:wrap;
  margin:0 0 .9rem;padding:.7rem .9rem;border-radius:.75rem;
  border:1px solid color-mix(in srgb,var(--graph-accent) 30%,var(--border));
  background:color-mix(in srgb,var(--graph-accent) 8%,transparent);
  font-size:var(--qz-fs-2);line-height:1.6;
}
/* hidden 必须显式压回 display:none。作者样式里的 display:flex 会盖掉浏览器默认的
   [hidden]{display:none}，于是一个没有旧错题可迁移的读者，在每个页签顶部都会看到
   一条 24px 高的空浅绿胶囊。:empty 兜住脚本清空内容但忘了设 hidden 的那条路径。 */
.qz-mig[hidden],.qz-mig:empty{display:none!important}
.qz-mig-t{flex:1 1 14rem;min-width:0}
.qz-mig-x{
  appearance:none;border:0;background:none;color:inherit;font:inherit;font-size:var(--qz-fs-1);
  padding:0 .35rem;min-height:32px;cursor:pointer;opacity:.7;border-radius:999px;
}
.qz-mig-x:hover{opacity:1}

/* ── 按钮 / 药丸 / 输入 ─────────────────────────────────────────────── */
.qz-btn{
  appearance:none;border:1px solid var(--border);background:transparent;color:inherit;
  font:inherit;font-size:var(--qz-fs-2);line-height:1.35;font-weight:500;
  min-height:44px;padding:0 1rem;border-radius:999px;cursor:pointer;
  display:inline-flex;align-items:center;justify-content:center;gap:.35rem;
  transition:background .16s ease,border-color .16s ease,color .16s ease,translate .16s ease;
}
.qz-btn:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent);translate:0 -1px}
.qz-btn[disabled]{opacity:.45;cursor:default;translate:none}
.qz-btn[hidden]{display:none}
.qz-btn.is-primary{
  border-color:color-mix(in srgb,var(--primary) 45%,var(--border));
  background:var(--primary);color:var(--primary-foreground);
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
.qz-btn.is-warn{
  border-color:color-mix(in srgb,var(--qz-warn) 55%,transparent);
  background:var(--qz-warn-soft);color:var(--qz-warn);
}
.qz-btn.is-danger{border-color:color-mix(in srgb,var(--qz-bad) 45%,var(--border));color:var(--qz-bad)}
.qz-btn.is-sm{font-size:var(--qz-fs-1);min-height:36px;padding:0 .75rem}
.qz-pill{
  appearance:none;border:1px solid var(--border);background:transparent;color:inherit;
  font:inherit;font-size:var(--qz-fs-1);line-height:1.3;
  min-height:34px;padding:0 .7rem;border-radius:999px;cursor:pointer;white-space:nowrap;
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
  font:inherit;font-size:var(--qz-fs-2);line-height:1.6;color:inherit;
  border:1px solid var(--border);border-radius:.625rem;background:var(--background);
  padding:.5rem .7rem;min-height:40px;width:100%;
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
/* 输入框与多行文本框同样交给 color-scheme：暗色下原生滚动条与 textarea 右下角拖拽柄才会变暗，
   不再在深色底上露出一块发白的三角。 */
.qz-input,.qz-textarea{color-scheme:light}
html.dark .qz-input{color-scheme:dark}
html.dark .qz-textarea{color-scheme:dark}
@media (prefers-color-scheme:dark){
  html:not(.light) .qz-input{color-scheme:dark}
  html:not(.light) .qz-textarea{color-scheme:dark}
}
.qz-field{display:flex;flex-direction:column;gap:.3rem;margin:0 0 .75rem}
.qz-label{font-size:var(--qz-fs-1);color:var(--muted-foreground);letter-spacing:.02em}
.qz-check{display:inline-flex;align-items:center;gap:.4rem;font-size:var(--qz-fs-2);cursor:pointer;
  min-height:36px;padding:0 .1rem}
.qz-check input{width:1rem;height:1rem;accent-color:var(--graph-accent);cursor:pointer;flex:0 0 auto}
.qz-check-block{display:flex;align-items:flex-start;gap:.55rem;padding:.55rem .7rem;
  border:1px solid var(--border);border-radius:.75rem;
  background:color-mix(in srgb,var(--foreground) 3%,transparent)}
.qz-check-block input{margin-top:.22rem}
.qz-check-main{display:flex;flex-direction:column;gap:.1rem;min-width:0}
.qz-check-title{font-size:var(--qz-fs-2);font-weight:500;line-height:1.45}
.qz-check-sub{font-size:var(--qz-fs-1);line-height:1.5;color:var(--muted-foreground)}

/* ── 徽章 / 进度条 ──────────────────────────────────────────────────── */
.qz-badge{
  display:inline-flex;align-items:center;gap:.2rem;
  font-size:var(--qz-fs-1);line-height:1.6;padding:0 .38rem;border-radius:.35rem;
  border:1px solid var(--border);background:color-mix(in srgb,var(--foreground) 5%,transparent);
  color:var(--muted-foreground);white-space:nowrap;
}
.qz-badge.is-ok{color:var(--qz-ok);border-color:color-mix(in srgb,var(--qz-ok) 40%,transparent);background:var(--qz-ok-soft)}
.qz-badge.is-bad{color:var(--qz-bad);border-color:color-mix(in srgb,var(--qz-bad) 40%,transparent);background:var(--qz-bad-soft)}
.qz-badge.is-warn{color:var(--qz-warn);border-color:color-mix(in srgb,var(--qz-warn) 40%,transparent);background:var(--qz-warn-soft)}
.qz-badge.is-hot{color:var(--qz-bad);border-color:color-mix(in srgb,var(--qz-bad) 35%,transparent);background:transparent}
.qz-badge-btn{
  cursor:pointer;appearance:none;font:inherit;font-size:var(--qz-fs-1);line-height:1.6;
  padding:0 .5rem;border-radius:999px;margin:0;
  transition:background .16s ease,border-color .16s ease;
}
.qz-badge-btn:hover{background:color-mix(in srgb,var(--qz-bad) 10%,transparent)}
.qz-bar{position:relative;height:4px;border-radius:999px;overflow:hidden;
  background:color-mix(in srgb,var(--foreground) 10%,transparent)}
.qz-bar i{display:block;height:100%;width:0;border-radius:999px;background:var(--graph-accent);
  transition:width .32s var(--qz-ease)}
.qz-bar.is-thin{height:3px}
.qz-bar-row{display:flex;align-items:center;gap:.6rem;font-size:var(--qz-fs-1);color:var(--muted-foreground)}
.qz-bar-row .qz-bar{flex:1;min-width:3rem}

/* ── 空态 / 加载 ────────────────────────────────────────────────────── */
.qz-empty{padding:2.2rem 1rem;text-align:center;font-size:var(--qz-fs-2);line-height:1.8;color:var(--muted-foreground)}
.qz-empty b{display:block;margin:0 0 .25rem;font-size:var(--qz-fs-3);font-weight:600;color:var(--foreground)}
.qz-loading{padding:1.6rem 1rem;text-align:center;font-size:var(--qz-fs-2);color:var(--muted-foreground)}
.qz-dot{display:inline-block;width:.4rem;height:.4rem;margin:0 .1rem;border-radius:999px;
  background:currentColor;opacity:.4;animation:qz-pulse 1.1s var(--qz-ease) infinite}
.qz-dot:nth-child(2){animation-delay:.15s}
.qz-dot:nth-child(3){animation-delay:.3s}
@keyframes qz-pulse{0%,100%{opacity:.25;translate:0 0}50%{opacity:.85;translate:0 -2px}}

/* ── 计划切换面板 ───────────────────────────────────────────────────── */
.qz-plan-list{display:flex;flex-direction:column;gap:.35rem;margin:0 0 .8rem}
.qz-plan-row{
  display:flex;align-items:center;gap:.5rem;width:100%;
  appearance:none;border:1px solid var(--border);background:transparent;color:inherit;
  font:inherit;font-size:var(--qz-fs-2);text-align:left;
  padding:.55rem .7rem;min-height:48px;border-radius:.75rem;cursor:pointer;
  transition:background .16s ease,border-color .16s ease;
}
.qz-plan-row:hover{background:color-mix(in srgb,var(--foreground) 5%,transparent)}
.qz-plan-row.is-on{
  border-color:color-mix(in srgb,var(--primary) 38%,var(--border));
  background:color-mix(in srgb,var(--primary) 8%,transparent);
}
.qz-plan-row-t{flex:1 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.qz-plan-row-m{flex:0 0 auto;font-size:var(--qz-fs-1);color:var(--muted-foreground);font-variant-numeric:tabular-nums}

/* 两级勾选器：题库 → 学科/院校 → 章节/年份。缩进用 padding，不用嵌套盒子，
   这样整行都是可点热区，手机上不必对准一个小方块。 */
.qz-tree{border:1px solid var(--border);border-radius:.75rem;overflow:hidden;
  max-height:19rem;overflow-y:auto;background:var(--background)}
.qz-tree,.qz-acc,.qz-sheetp-b,.qz-list{content-visibility:auto;contain-intrinsic-size:auto 48px}
.qz-tree-group{border-bottom:1px solid var(--border)}
.qz-tree-group:last-child{border-bottom:0}
.qz-tree-row{display:flex;align-items:center;gap:.45rem;padding:.35rem .6rem;min-height:40px;
  font-size:var(--qz-fs-2);line-height:1.5;cursor:pointer;
  transition:background .16s ease}
.qz-tree-row:hover{background:color-mix(in srgb,var(--foreground) 4%,transparent)}
.qz-tree-row.is-bank{font-weight:500}
.qz-tree-row.is-l2{padding-left:1.55rem}
.qz-tree-row.is-l3{padding-left:3.1rem;color:var(--muted-foreground)}
.qz-tree-row.is-l4{padding-left:4.65rem;color:var(--muted-foreground)}
.qz-tree-body{animation:qzTreeIn .18s var(--qz-ease) both}
.qz-tree-body[hidden]{display:none;animation:none}
@keyframes qzTreeIn{from{opacity:0;translate:0 -4px}to{opacity:1;translate:0 0}}
.qz-tree-row input{flex:0 0 auto;width:1.25rem;height:1.25rem;margin:0;accent-color:var(--graph-accent);cursor:pointer}
/* #3：勾选框热区放大到 34px，整行/标题文字切换勾选，展开只归三角 caret。 */
.qz-tree-cb{display:inline-flex;align-items:center;justify-content:center;min-width:34px;min-height:34px;
  margin:-.35rem 0;padding:.2rem;border-radius:.5rem;flex:0 0 auto;cursor:pointer;
  transition:background .16s ease}
.qz-tree-cb:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent)}
.qz-tree-t{flex:1 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;cursor:pointer}
.qz-tree-n{flex:0 0 auto;font-size:var(--qz-fs-1);font-variant-numeric:tabular-nums;color:var(--muted-foreground)}
.qz-est{margin:.6rem 0 0;font-size:var(--qz-fs-1);color:var(--muted-foreground);min-height:1.2rem}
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
.qz-bank-t{display:block;font-size:var(--qz-fs-2);font-weight:600;margin:0 0 .1rem}
.qz-bank-n{display:block;font-size:var(--qz-fs-1);color:var(--muted-foreground);font-variant-numeric:tabular-nums;margin:0 0 .5rem}
/* 自定义题库的微标签：它会被删掉、会占额度，而官方库不会，所以必须一眼能认出来。 */
.qz-bank-custom{
  display:inline-block;margin:0 0 0 .4rem;vertical-align:.05em;
  font-size:var(--qz-fs-1);font-weight:500;line-height:1.4;
  padding:0 .35rem;border-radius:.35rem;
  border:1px solid color-mix(in srgb,var(--graph-accent) 35%,var(--border));
  background:color-mix(in srgb,var(--graph-accent) 10%,transparent);
  color:var(--graph-accent);
}

/* ── 题库管理：我的自定义题库与官方题库两条清单 ───────────────────
   两条清单的行长得一样，区别只在右侧那一列：自定义行是两个动作，官方行是一个只读徽章。 */
.qz-banks-h{
  margin:1.3rem 0 .5rem;font-size:var(--qz-fs-2);font-weight:600;
  letter-spacing:-.01em;color:var(--muted-foreground);
}
.qz-bankrows{display:flex;flex-direction:column;gap:.45rem;margin:0 0 .4rem}
.qz-bankrow{
  display:flex;align-items:center;gap:.6rem;flex-wrap:wrap;
  padding:.6rem .7rem;border-radius:.75rem;border:1px solid var(--border);
  background:var(--card);
}
.qz-bankrow-main{flex:1 1 11rem;min-width:0;display:flex;flex-direction:column;gap:.25rem}
.qz-bankrow-t{font-size:var(--qz-fs-2);font-weight:600;line-height:1.45;overflow-wrap:anywhere}
.qz-bankrow-n{
  font-size:var(--qz-fs-1);line-height:1.5;color:var(--muted-foreground);
  font-variant-numeric:tabular-nums;overflow-wrap:anywhere;
}
.qz-bankrow-acts{display:flex;align-items:center;gap:.4rem;flex-wrap:wrap;flex:0 0 auto}
.qz-bankrow-ro{
  display:inline-flex;align-items:center;gap:.28rem;flex:0 0 auto;
  font-size:var(--qz-fs-1);line-height:1.4;color:var(--muted-foreground);
  padding:0 .45rem;border-radius:.4rem;
  border:1px solid var(--border);
  background:color-mix(in srgb,var(--foreground) 4%,transparent);
}
.qz-bankrow-lock{display:inline-flex;align-items:center;flex:0 0 auto}
.qz-bankrow-lock svg{width:14px;height:14px}

/* ── 自定义题库：额度卡、导入工作台与题型预览 ─────────────────────── */
.qz-custom{margin:0 0 1rem}
.qz-custom-h{display:flex;align-items:center;gap:.5rem;flex-wrap:wrap;margin:0 0 .3rem}
.qz-custom-t{font-size:var(--qz-fs-3);font-weight:600;letter-spacing:-.01em}
.qz-custom-quota{font-variant-numeric:tabular-nums}
.qz-custom-acts{display:flex;align-items:center;gap:.45rem;flex-wrap:wrap;margin:.6rem 0 0}
.qz-custom-panel[hidden]{display:none}
.qz-custom-drop{
  display:flex;flex-direction:column;gap:.35rem;align-items:flex-start;
  padding:.7rem .8rem;border-radius:.75rem;cursor:pointer;
  border:1px dashed color-mix(in srgb,var(--foreground) 22%,var(--border));
  background:color-mix(in srgb,var(--foreground) 3%,transparent);
  transition:border-color .16s ease,background .16s ease;
}
.qz-custom-drop:hover{border-color:color-mix(in srgb,var(--primary) 40%,var(--border));
  background:color-mix(in srgb,var(--primary) 5%,transparent)}
.qz-custom-file{
  appearance:none;border:0;background:transparent;color:inherit;font:inherit;
  font-size:var(--qz-fs-1);line-height:1.4;max-width:100%;cursor:pointer;
}
.qz-custom-drop-t{font-size:var(--qz-fs-1);line-height:1.5;color:var(--muted-foreground)}
.qz-custom-file-n{display:block;font-size:var(--qz-fs-1);line-height:1.5;margin:.3rem 0 0}
.qz-custom-preview{margin:.8rem 0 0;display:flex;flex-direction:column;gap:.55rem}
.qz-custom-preview[hidden]{display:none}
.qz-custom-sum{display:flex;align-items:center;gap:.4rem;flex-wrap:wrap}
.qz-custom-sum-name{font-size:var(--qz-fs-2);font-weight:600;overflow-wrap:anywhere}
.qz-custom-warn{
  display:flex;flex-direction:column;gap:.35rem;
  padding:.5rem .6rem;border-radius:.65rem;
  border:1px solid color-mix(in srgb,var(--qz-warn) 32%,var(--border));
  background:var(--qz-warn-soft);
}
.qz-custom-warn-h{
  appearance:none;border:0;background:transparent;color:var(--qz-warn);
  font:inherit;font-size:var(--qz-fs-1);font-weight:600;line-height:1.5;
  min-height:32px;padding:0;cursor:pointer;text-align:left;
}
.qz-custom-warn-b[hidden]{display:none}
.qz-custom-warn-b p{margin:0 0 .25rem;font-size:var(--qz-fs-1);line-height:1.6}
.qz-custom-types{display:flex;flex-wrap:wrap;gap:.3rem}
.qz-custom-quota-bar{
  display:flex;align-items:center;gap:.45rem;flex-wrap:wrap;
  padding:.5rem .6rem;border-radius:.65rem;
  border:1px solid var(--border);background:color-mix(in srgb,var(--muted) 26%,transparent);
  font-size:var(--qz-fs-1);line-height:1.6;
}
.qz-custom-quota-t{font-weight:600;font-variant-numeric:tabular-nums}
.qz-custom-quota-bar.is-over{
  border-color:color-mix(in srgb,var(--qz-bad) 40%,var(--border));
  background:var(--qz-bad-soft);color:var(--qz-bad);
}
.qz-custom-samples{display:flex;flex-direction:column;gap:.55rem;margin:.2rem 0 0}
.qz-sample{padding:.7rem .8rem;box-shadow:none}
.qz-sample-h{display:flex;align-items:center;gap:.4rem;flex-wrap:wrap;margin:0 0 .35rem}
.qz-sample-stem{font-size:var(--qz-fs-2);line-height:1.7;overflow-wrap:anywhere}
.qz-sample-opts{display:flex;flex-direction:column;gap:.25rem;margin:.45rem 0 0}
.qz-sample-opt{display:flex;align-items:flex-start;gap:.45rem;font-size:var(--qz-fs-1);line-height:1.6}
.qz-sample-k{
  flex:0 0 auto;display:inline-flex;align-items:center;justify-content:center;
  width:1.35rem;height:1.35rem;border-radius:.4rem;
  border:1px solid var(--border);background:color-mix(in srgb,var(--foreground) 4%,transparent);
  font-size:var(--qz-fs-1);font-weight:600;font-variant-numeric:tabular-nums;
}
.qz-sample-t{flex:1 1 auto;min-width:0;overflow-wrap:anywhere}
.qz-sample-fold{margin:.5rem 0 0}
.qz-sample-fold-h{
  appearance:none;border:1px dashed color-mix(in srgb,var(--foreground) 20%,var(--border));
  background:transparent;color:var(--muted-foreground);font:inherit;
  font-size:var(--qz-fs-1);line-height:1.5;min-height:34px;padding:0 .7rem;
  border-radius:.55rem;cursor:pointer;text-align:left;
  transition:background .16s ease,color .16s ease;
}
.qz-sample-fold-h:hover{background:color-mix(in srgb,var(--foreground) 5%,transparent);color:var(--foreground)}
.qz-sample-fold-b{margin:.45rem 0 0;font-size:var(--qz-fs-2);line-height:1.7;overflow-wrap:anywhere}
.qz-sample-fold-b[hidden]{display:none}
.qz-acc{margin:0}
.qz-acc-h{
  display:flex;align-items:center;gap:.5rem;width:100%;
  appearance:none;border:0;border-bottom:1px solid var(--border);background:transparent;color:inherit;
  font:inherit;font-size:var(--qz-fs-2);font-weight:500;text-align:left;
  padding:.6rem .2rem;min-height:44px;cursor:pointer;
}
.qz-acc-h:hover{background:color-mix(in srgb,var(--foreground) 4%,transparent)}
.qz-caret{flex:0 0 auto;display:inline-flex;align-items:center;justify-content:center;
  width:16px;height:16px;opacity:.55;transition:rotate .22s var(--qz-ease),opacity .16s ease}
.qz-caret svg{width:14px;height:14px;display:block}
.qz-caret-btn{
  appearance:none;border:0;background:transparent;color:inherit;padding:0;margin:0;
  width:32px;height:32px;border-radius:.45rem;cursor:pointer;opacity:.65;
  transition:rotate .22s var(--qz-ease),opacity .16s ease,background .16s ease;
}
.qz-caret-btn:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent);opacity:1}
/* 目录树的展开箭头与手风琴、共用病例共用同一个旋转规则：
   aria-expanded 是唯一的状态源，脚本不必再改一次 textContent。 */
.qz-caret[aria-expanded="true"]{rotate:90deg;opacity:.9}
.qz-caret-btn[aria-expanded="true"]{rotate:90deg;opacity:.95}
.qz-acc-h[aria-expanded="true"] .qz-caret,
.qz-case-h[aria-expanded="true"] .qz-caret{rotate:90deg;opacity:.9}
.qz-acc-b{padding:.1rem 0 .5rem}
.qz-node{
  display:flex;align-items:center;gap:.6rem;width:100%;
  appearance:none;border:0;border-bottom:1px dashed var(--qz-rule);background:transparent;color:inherit;
  font:inherit;font-size:var(--qz-fs-2);text-align:left;padding:.5rem .2rem .5rem .9rem;
  min-height:44px;cursor:pointer;
  transition:background .16s ease;
}
.qz-node:last-child{border-bottom:0}
.qz-node:hover{background:color-mix(in srgb,var(--foreground) 4%,transparent)}
.qz-node-t{flex:1 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.qz-node-m{flex:0 0 auto;display:flex;align-items:center;gap:.4rem;font-size:var(--qz-fs-1);
  color:var(--muted-foreground);font-variant-numeric:tabular-nums}
.qz-node .qz-bar{flex:0 0 3.5rem;width:3.5rem}
/* 3 层目录树的第二层：整行仍是 .qz-node 的观感，但行内多一个「整科开刷」次级按钮。
   行本身拆成「主键 + 动作键」两个按钮，而不是按钮套按钮——嵌套按钮在解析与读屏里
   都是坏结构。颜色全部走主题变量（--border / --foreground / --muted-foreground /
   --primary），三条主题轨道自动跟随，因此这里不需要再写一条 html.dark 覆盖；
   一旦有人要加，孪生的 html:not(.light) 必须同文件补上。 */
.qz-acc-sub{margin:0}
.qz-node.is-group{display:flex;align-items:center;gap:.4rem;padding-right:.5rem}
.qz-node-h{
  display:flex;align-items:center;gap:.6rem;flex:1 1 auto;min-width:0;
  appearance:none;border:0;background:transparent;color:inherit;
  font:inherit;font-size:inherit;text-align:left;padding:0;cursor:pointer;
}
.qz-node-h[aria-expanded="true"] .qz-caret{rotate:90deg;opacity:.9}
.qz-node-act{
  flex:0 0 auto;appearance:none;font:inherit;font-size:var(--qz-fs-1);cursor:pointer;
  padding:.15rem .5rem;border-radius:999px;min-height:28px;
  border:1px solid var(--border);background:transparent;color:var(--muted-foreground);
  transition:border-color .16s ease,color .16s ease;
}
.qz-node-act:hover{color:var(--foreground);border-color:color-mix(in srgb,var(--primary) 38%,var(--border))}
.qz-acc-sub:last-child .qz-node{border-bottom:0}
.qz-filterbar{display:flex;align-items:center;gap:.35rem;flex-wrap:wrap;margin:0 0 .8rem}

/* ── 沉浸顶栏：52px 一条 + 顶缘 2px 进度条 ────────────────────────────
   进度条是持久节点：#qz-imm-prog 只建一次，切题时只改 <i> 的 width，
   transition 因此真的会跑。上一版每次切题都新建 <i> 再立刻写 width，
   新元素没有「上一帧」，那条 CSS 是死代码。 */
#qz-imm,.qz-imm{
  position:fixed;inset:0;z-index:60;display:flex;flex-direction:column;
  background:var(--background);color:var(--foreground);
  font-size:var(--qz-fs-2);line-height:1.65;
  opacity:0;translate:0 8px;
  transition:opacity .2s var(--qz-ease),translate .2s var(--qz-ease);
}
#qz-imm.is-open,.qz-imm.is-open{opacity:1;translate:0 0}
#qz-imm.is-leaving,.qz-imm.is-leaving{opacity:0;translate:0 8px;pointer-events:none}
#qz-imm *,#qz-imm *::before,#qz-imm *::after{box-sizing:border-box}
.qz-imm-top{
  position:relative;flex:0 0 auto;height:52px;
  display:flex;align-items:center;gap:.35rem;padding:0 .5rem;
  border-bottom:1px solid var(--border);
  background:color-mix(in srgb,var(--background) 92%,transparent);
  backdrop-filter:blur(12px);-webkit-backdrop-filter:blur(12px);
}
#qz-imm-prog{position:absolute;left:0;right:0;top:0;height:2px;background:color-mix(in srgb,var(--foreground) 8%,transparent)}
#qz-imm-prog i{display:block;height:100%;width:0;background:var(--graph-accent);
  transition:width .34s var(--qz-ease)}
.qz-imm-title{
  flex:1 1 auto;min-width:0;font-size:var(--qz-fs-2);font-weight:500;line-height:1.4;
  overflow:hidden;text-overflow:ellipsis;white-space:nowrap;
}
.qz-imm-count{
  flex:0 0 auto;appearance:none;border:1px solid var(--border);background:transparent;color:inherit;
  font:inherit;font-size:var(--qz-fs-1);font-variant-numeric:tabular-nums;line-height:1.2;
  min-height:32px;padding:0 .55rem;border-radius:999px;cursor:pointer;
  display:inline-flex;align-items:center;gap:.3rem;
  transition:background .16s ease,border-color .16s ease;
}
.qz-imm-count:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent)}
.qz-imm-count svg{width:14px;height:14px;opacity:.6}
.qz-imm-clock{
  flex:0 0 auto;font-family:var(--qz-mono);font-size:var(--qz-fs-1);font-weight:600;
  font-variant-numeric:tabular-nums;letter-spacing:.02em;
  padding:0 .5rem;border-radius:999px;min-height:30px;display:inline-flex;align-items:center;
  border:1px solid var(--border);background:color-mix(in srgb,var(--foreground) 5%,transparent);
}
.qz-imm-clock.is-warn{
  color:var(--qz-bad);border-color:color-mix(in srgb,var(--qz-bad) 45%,transparent);
  background:var(--qz-bad-soft);
}
.qz-imm-scroll{
  flex:1 1 auto;min-height:0;overflow-y:auto;overscroll-behavior-y:contain;
  padding:1.1rem 1rem calc(7rem + env(safe-area-inset-bottom,0px));
}
.qz-imm-body{width:100%;max-width:760px;margin:0 auto;min-width:0}
.qz-autonext-hint{
  display:inline-flex;align-items:center;gap:.4rem;
  margin:0 0 .55rem;padding:.15rem .55rem;border-radius:999px;
  font-size:var(--qz-fs-1);font-weight:500;line-height:1.5;
  color:var(--qz-ok);background:var(--qz-ok-soft);
  border:1px solid color-mix(in srgb,var(--qz-ok) 28%,transparent);
}
.qz-autonext-hint[hidden]{display:none}
.qz-autonext-dot{width:6px;height:6px;border-radius:999px;background:var(--qz-ok);flex:0 0 auto}

/* 切题交叉淡入淡出：只重建卡片内部节点，外壳、进度条与底栏框架不动。 */
.qz-qstage{position:relative}
.qz-qwrap{animation:qzCardNext .18s var(--qz-ease) both}
.qz-qwrap.is-prev{animation-name:qzCardPrev}
.qz-qwrap.is-leaving{
  position:absolute;top:0;left:0;right:0;z-index:2;pointer-events:none;
  animation:qzCardLeaveNext .18s var(--qz-ease) both;
}
.qz-qwrap.is-leaving.is-prev{animation-name:qzCardLeavePrev}
@keyframes qzCardNext{from{opacity:0;translate:8px 0}to{opacity:1;translate:0 0}}
@keyframes qzCardPrev{from{opacity:0;translate:-8px 0}to{opacity:1;translate:0 0}}
@keyframes qzCardLeaveNext{from{opacity:1;translate:0 0}to{opacity:0;translate:-8px 0}}
@keyframes qzCardLeavePrev{from{opacity:1;translate:0 0}to{opacity:0;translate:8px 0}}

/* 二级页与焦点页的视图入场 */
.qz-view-in{animation:qzViewIn .2s var(--qz-ease) both}
@keyframes qzViewIn{from{opacity:0;translate:0 6px}to{opacity:1;translate:0 0}}

/* ── 题目本体 ───────────────────────────────────────────────────────── */
.qz-qmeta{display:flex;align-items:center;gap:.35rem;flex-wrap:wrap;margin:0 0 .7rem}
.qz-qstem{
  font-size:var(--qz-fs-3);line-height:1.6;font-weight:500;letter-spacing:-.01em;
  margin:0 0 1rem;overflow-wrap:anywhere;word-break:break-word;
}
.qz-qstem strong{font-weight:600}
/* 覆盖浏览器默认的刺眼荧光黄 #ffff00：解析、题干、搜题与 AI 抽屉统一走苍绿淡底；
   对错标记（（A对）/（B错））各自走局部语义色，浅色与双轨暗色共用同一套三轨变量。 */
.fns-quiz mark,#qz-imm mark,.qz-float mark{
  background:color-mix(in srgb,var(--graph-accent) 18%,transparent);
  color:inherit;padding:.04em .28em;border-radius:.25rem;font-weight:600;
}
.fns-quiz mark.qz-ok,#qz-imm mark.qz-ok,.qz-float mark.qz-ok{
  color:var(--qz-ok);background:color-mix(in srgb,var(--graph-accent) 18%,transparent);
}
.fns-quiz mark.qz-bad,#qz-imm mark.qz-bad,.qz-float mark.qz-bad{
  color:var(--qz-bad);background:color-mix(in srgb,var(--qz-bad) 16%,transparent);
}
.qz-case{
  position:sticky;top:0;z-index:8;
  margin:0 0 .85rem;border:1px solid color-mix(in srgb,var(--graph-accent) 26%,var(--border));
  border-radius:.75rem;background:color-mix(in srgb,var(--graph-accent) 6%,var(--card));
  box-shadow:var(--shadow-sm);overflow:hidden;
}
.qz-case-h{display:flex;align-items:center;gap:.4rem;width:100%;
  appearance:none;border:0;background:transparent;color:inherit;font:inherit;
  font-size:var(--qz-fs-1);font-weight:600;letter-spacing:.02em;text-align:left;
  padding:.5rem .75rem;min-height:40px;cursor:pointer}
.qz-case-b{padding:0 .8rem .7rem;font-size:var(--qz-fs-2);line-height:1.7;max-height:34vh;overflow-y:auto;
  overflow-wrap:anywhere}
.qz-pool{
  margin:0 0 .85rem;padding:.7rem .85rem;border-radius:.75rem;
  border:1px dashed color-mix(in srgb,var(--primary) 30%,var(--border));
  background:color-mix(in srgb,var(--primary) 4%,transparent);
  font-size:var(--qz-fs-2);line-height:1.7;
}
.qz-pool-h{display:block;font-size:var(--qz-fs-1);font-weight:600;letter-spacing:.08em;
  color:var(--muted-foreground);margin:0 0 .35rem}
.qz-pool ol{margin:0;padding-left:1.2rem}
.qz-pool li{margin:.1rem 0}
.qz-pool .qz-k{font-weight:600;opacity:.65;font-variant-numeric:tabular-nums}
.qz-opts{display:flex;flex-direction:column;gap:.5rem;margin:0 0 .9rem}
.qz-opt{
  position:relative;appearance:none;text-align:left;font:inherit;color:inherit;
  font-size:var(--qz-fs-2);line-height:1.65;
  border:1px solid var(--border);border-radius:.85rem;background:transparent;
  padding:.7rem .95rem;min-height:48px;cursor:pointer;
  display:flex;align-items:flex-start;gap:.5rem;
  transition:background .16s ease,border-color .16s ease,translate .16s ease,color .16s ease;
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

/* ── 可折叠区：0fr → 1fr ──────────────────────────────────────────────
   解析、共用病例、草稿、笔记全部走这一条。上一版是 hidden 开关 + 整页重建，
   于是「展开解析」是一次硬弹出。 */
.qz-fold-toggle{
  display:inline-flex;align-items:center;gap:.4rem;
  appearance:none;border:1px solid var(--border);border-radius:999px;
  background:color-mix(in srgb,var(--foreground) 3%,transparent);color:var(--foreground);
  font:inherit;font-size:var(--qz-fs-1);font-weight:500;line-height:1.4;
  min-height:36px;padding:.25rem .75rem;margin:0 0 .55rem;cursor:pointer;
  transition:background .16s ease,border-color .16s ease,color .16s ease;
}
.qz-fold-toggle:hover{
  background:color-mix(in srgb,var(--foreground) 6%,transparent);
  border-color:color-mix(in srgb,var(--primary) 35%,var(--border));
}
.qz-fold-toggle[hidden]{display:none}
.qz-fold-toggle[aria-expanded="true"] .qz-caret{rotate:90deg;opacity:.9}
.qz-fold-toggle-k{
  font-size:var(--qz-fs-1);color:var(--muted-foreground);
  padding-left:.35rem;border-left:1px solid var(--border);
}
.qz-fold{
  display:none;opacity:0;
}
.qz-fold.is-open{
  display:block;opacity:1;
  animation:qzFoldIn .18s var(--qz-ease) both;
}
@keyframes qzFoldIn{from{opacity:0}to{opacity:1}}

.qz-draft{margin:.2rem 0 0}
.qz-draft-h{display:flex;align-items:center;gap:.4rem;font-size:var(--qz-fs-1);
  color:var(--muted-foreground);margin:0 0 .35rem;letter-spacing:.02em}
.qz-draft textarea{min-height:4.5rem}

/* ── 解析区 ─────────────────────────────────────────────────────────── */
.qz-explain{margin:.2rem 0 0}
.qz-explain-sec{
  margin:0 0 .6rem;padding:.75rem .9rem;border-radius:.75rem;
  background:color-mix(in srgb,var(--muted) 34%,transparent);
  font-size:var(--qz-fs-2);line-height:1.7;overflow-wrap:anywhere;
}
.qz-explain-sec:last-child{margin-bottom:0}
.qz-explain-sec.is-ans{background:color-mix(in srgb,var(--graph-accent) 8%,transparent)}
.qz-explain-sec.is-bad{background:var(--qz-bad-soft)}
.qz-explain-h{display:block;font-size:var(--qz-fs-1);font-weight:600;letter-spacing:.08em;
  color:var(--muted-foreground);margin:0 0 .3rem}
.qz-explain-sec.is-ans .qz-explain-h{color:var(--graph-accent)}
.qz-ansline{font-size:var(--qz-fs-2);font-weight:600;margin:0 0 .35rem;font-variant-numeric:tabular-nums}
.qz-ansline.is-ok{color:var(--qz-ok)}
.qz-ansline.is-bad{color:var(--qz-bad)}

/* SRS 徽章与微调药丸：只在计划模式里出现，是「这道题下次什么时候再见」的唯一出口。 */
.qz-srs{display:flex;align-items:center;gap:.4rem;flex-wrap:wrap;margin:.55rem 0 0}
.qz-srs-badge{
  display:inline-flex;align-items:center;gap:.25rem;font-size:var(--qz-fs-1);line-height:1.6;
  padding:0 .45rem;border-radius:.35rem;font-variant-numeric:tabular-nums;
  border:1px solid color-mix(in srgb,var(--graph-accent) 35%,transparent);
  background:color-mix(in srgb,var(--graph-accent) 9%,transparent);color:var(--graph-accent);
}
.qz-srs-act{
  appearance:none;border:1px solid var(--border);background:transparent;color:var(--foreground);
  font:inherit;font-size:var(--qz-fs-2);font-weight:500;line-height:1.35;
  min-height:40px;padding:0 .95rem;border-radius:999px;cursor:pointer;
  display:inline-flex;align-items:center;justify-content:center;gap:.25rem;
  transition:background .16s ease,border-color .16s ease,color .16s ease;
}
.qz-srs-act:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent)}
.qz-srs-act[disabled]{opacity:.45;cursor:default}
.qz-srs-act.is-master{
  border-color:color-mix(in srgb,var(--graph-accent) 55%,var(--border));
  background:color-mix(in srgb,var(--graph-accent) 14%,transparent);
  color:var(--graph-accent);font-weight:600;
}
.qz-srs-act.is-master:hover{
  background:color-mix(in srgb,var(--graph-accent) 22%,transparent);
}
.qz-srs-act.is-guess{
  border-color:color-mix(in srgb,var(--qz-warn) 55%,var(--border));
  background:var(--qz-warn-soft);
  color:var(--qz-warn);font-weight:600;
}
.qz-srs-act.is-guess:hover{
  background:color-mix(in srgb,var(--qz-warn) 24%,transparent);
}
/* 没把握：比「运气好」轻一档。它不是蒙的，是「知道一半」——语气上要让读者敢点它。 */
.qz-srs-act.is-warn{
  border-color:color-mix(in srgb,var(--qz-warn) 40%,var(--border));
  background:color-mix(in srgb,var(--qz-warn) 8%,transparent);
  color:var(--qz-warn);font-weight:600;
}
.qz-srs-act.is-warn:hover{
  background:color-mix(in srgb,var(--qz-warn) 16%,transparent);
}
/* 已掌握且已按下：它不再是一个「要不要掌握」的提问，而是一个可以收回的决定。
   实底 + 对勾语气，与旁边两个待选键拉开一档。 */
.qz-srs-act.is-master.is-active{
  border-color:color-mix(in srgb,var(--graph-accent) 70%,var(--border));
  background:color-mix(in srgb,var(--graph-accent) 24%,transparent);
  color:var(--graph-accent);font-weight:700;
}
.qz-srs-act.is-master.is-active:hover{
  background:color-mix(in srgb,var(--graph-accent) 32%,transparent);
}
/* 主观题底栏的「已掌握 ✓」与客观题的 SRS 键是同一件事的两种题型，配色也必须一致。 */
.qz-btn.is-master{
  border-color:color-mix(in srgb,var(--graph-accent) 55%,var(--border));
  background:color-mix(in srgb,var(--graph-accent) 14%,transparent);
  color:var(--graph-accent);font-weight:600;
}
.qz-btn.is-master.is-active{
  border-color:color-mix(in srgb,var(--graph-accent) 70%,var(--border));
  background:color-mix(in srgb,var(--graph-accent) 24%,transparent);
  font-weight:700;
}
.qz-btn.is-master.is-active:hover{
  background:color-mix(in srgb,var(--graph-accent) 32%,transparent);
}
/* 点错 / 看错：它是撤回，不是又一个「下一题」。因此比主键轻一档，也不抢位置。 */
.qz-misclick-btn{
  border-style:dashed;
  border-color:color-mix(in srgb,var(--foreground) 22%,var(--border));
  color:var(--muted-foreground);
}
.qz-misclick-btn:hover{
  border-style:solid;
  border-color:color-mix(in srgb,var(--qz-warn) 45%,var(--border));
  background:color-mix(in srgb,var(--qz-warn) 10%,transparent);
  color:var(--foreground);
}
.qz-misclick-btn[disabled]{opacity:.45;cursor:default}
/* 解析里被换算过的选项字母：虚线底 + 强调色，鼠标悬停能看到原卷字母。
   它不是高亮，只是「这里换过字母」的标记，因此不能盖住 qz-ok / qz-bad 的语义。 */
.qz-mapped-ref{
  background:transparent;color:var(--graph-accent);
  font-weight:700;padding:0 .1em;border-radius:.2rem;
  text-decoration:underline;text-decoration-style:dotted;
  text-decoration-thickness:1px;
  text-underline-offset:.18em;
}
html.dark .qz-mapped-ref{color:color-mix(in srgb,var(--graph-accent) 88%,var(--foreground))}
@media (prefers-color-scheme:dark){
  html:not(.light) .qz-mapped-ref{color:color-mix(in srgb,var(--graph-accent) 88%,var(--foreground))}
}
/* 解析卡片顶部那句安静的小标徽：它解释「为什么字母和原卷不一样」，只确实重排时出现。 */
.qz-explain-map-tip{
  display:inline-flex;align-items:center;gap:.3rem;margin:0 0 .5rem;
  padding:0 .45rem;border-radius:.35rem;
  font-size:var(--qz-fs-1);line-height:1.6;color:var(--muted-foreground);
  border:1px dashed color-mix(in srgb,var(--foreground) 18%,transparent);
}
/* 因子分解：默认收起，点「依据」就地展开。一行一个因子，等宽数字，
   读者因此能对上「保持率 R / 难度 D / S 饱和 / h / 浮动」与那个日期。 */
.qz-srs-explain{
  width:100%;display:flex;flex-wrap:wrap;gap:.3rem .45rem;
  padding:.5rem .6rem;border-radius:.6rem;
  background:color-mix(in srgb,var(--muted) 32%,transparent);
  font-size:var(--qz-fs-1);line-height:1.6;color:var(--muted-foreground);
  font-variant-numeric:tabular-nums;
}
.qz-srs-explain span{
  padding:0 .4rem;border-radius:.35rem;
  border:1px solid color-mix(in srgb,var(--foreground) 10%,transparent);
}
/* display:flex 会盖掉浏览器对 [hidden] 的默认样式：没有这一行，因子块一上来就是
   展开的，点「排期依据」看起来什么都没发生。 */
.qz-srs-explain[hidden]{display:none}
/* 「排期依据」被点开时的按下态：不靠颜色区分对错，只表示「这块内容是你打开的」。 */
.qz-btn.is-active{
  border-color:color-mix(in srgb,var(--graph-accent) 45%,var(--border));
  background:color-mix(in srgb,var(--graph-accent) 12%,transparent);
  color:var(--graph-accent);
}
/* 今日到期超出每日配额时的顺延提示条：一句实话，一个出口。 */
.qz-defer-bar{
  display:flex;align-items:center;gap:.6rem;flex-wrap:wrap;
  margin:.85rem 0 0;padding:.6rem .8rem;border-radius:.75rem;
  border:1px solid color-mix(in srgb,var(--qz-warn) 30%,var(--border));
  background:var(--qz-warn-soft);
  font-size:var(--qz-fs-2);line-height:1.6;
}
.qz-defer-bar .qz-btn{margin-left:auto}

/* ── 私人笔记 ───────────────────────────────────────────────────────── */
.qz-note{margin:.9rem 0 0;border-top:1px dashed var(--qz-rule);padding-top:.7rem}
.qz-note-h{display:flex;align-items:center;gap:.4rem;flex-wrap:wrap;font-size:var(--qz-fs-1);
  color:var(--muted-foreground);margin:0 0 .35rem}
.qz-note-h .qz-sp{font-size:var(--qz-fs-1);color:var(--graph-accent)}

/* ── 关联本站笔记 ───────────────────────────────────────────────────── */
.qz-rel{margin:.9rem 0 0}
.qz-rel-h{font-size:var(--qz-fs-1);letter-spacing:.08em;color:var(--muted-foreground);margin:0 0 .4rem}
.qz-rel-list{display:grid;grid-template-columns:repeat(auto-fill,minmax(13rem,1fr));gap:.5rem}
.qz-rel-card{
  display:block;border:1px solid var(--border);border-radius:.75rem;padding:.6rem .7rem;
  background:var(--card);color:inherit;text-decoration:none;
  transition:border-color .16s ease,background .16s ease,translate .16s ease;
}
.qz-rel-card:hover{translate:0 -1px;border-color:color-mix(in srgb,var(--primary) 30%,var(--border));
  background:color-mix(in srgb,var(--foreground) 3%,var(--card))}
.qz-rel-t{display:block;font-size:var(--qz-fs-2);font-weight:600;margin:0 0 .15rem;
  overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.qz-rel-s{display:block;font-size:var(--qz-fs-1);color:var(--muted-foreground);line-height:1.6;
  max-height:2.9em;overflow:hidden}
.qz-rel-hd{display:block;font-size:var(--qz-fs-1);color:var(--graph-accent);margin:.2rem 0 0}

/* ── 底部拇指决策区 ──────────────────────────────────────────────────
   移动端贴底并留出安全区，桌面端居中在 760px 卡片下方。主按钮 >=48px，
   辅助图标键 >=44×44px。毛玻璃 + 顶细边框，不抢版面。 */
.qz-imm-bar{
  position:fixed;left:0;right:0;bottom:0;z-index:64;
  padding:.55rem .8rem calc(.55rem + env(safe-area-inset-bottom,0px));
  background:color-mix(in srgb,var(--background) 93%,transparent);
  backdrop-filter:blur(14px);-webkit-backdrop-filter:blur(14px);
  border-top:1px solid var(--border);
}
.qz-imm-bar-in{
  width:100%;max-width:760px;margin:0 auto;
  display:flex;align-items:center;gap:.45rem;flex-wrap:wrap;
  animation:qzBarSwap .18s var(--qz-ease) both;
}
@keyframes qzBarSwap{from{opacity:0;translate:0 6px}to{opacity:1;translate:0 0}}
.qz-imm-bar-in .qz-btn{min-height:48px}
.qz-imm-bar-in .qz-self-btn{min-height:42px;padding:0 .85rem}
.qz-self-acts{display:inline-flex;align-items:center;gap:.35rem;flex-wrap:wrap}
.qz-imm-bar-in .qz-icon{width:44px;height:44px}
.qz-decide{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:.45rem;width:100%}
.qz-decide-b{
  appearance:none;font:inherit;font-size:var(--qz-fs-2);font-weight:500;cursor:pointer;
  min-height:52px;padding:0 .5rem;border-radius:.85rem;
  border:1px solid var(--border);background:color-mix(in srgb,var(--foreground) 4%,transparent);color:inherit;
  display:inline-flex;align-items:center;justify-content:center;gap:.3rem;
  transition:background .16s ease,border-color .16s ease,translate .16s ease;
}
.qz-decide-b:hover{translate:0 -1px}
.qz-decide-b[disabled]{opacity:.45;cursor:default;translate:none}
.qz-decide-b.is-bad{
  color:var(--qz-bad);border-color:color-mix(in srgb,var(--qz-bad) 42%,transparent);
  background:var(--qz-bad-soft);
}
.qz-decide-b.is-warn{
  color:var(--qz-warn);border-color:color-mix(in srgb,var(--qz-warn) 42%,transparent);
  background:var(--qz-warn-soft);
}
.qz-decide-b.is-ok{
  color:var(--graph-accent);border-color:color-mix(in srgb,var(--graph-accent) 46%,transparent);
  background:color-mix(in srgb,var(--graph-accent) 12%,transparent);
}
.qz-wide{flex:1 1 100%;min-height:48px}
.qz-srsbar{
  width:100%;display:flex;align-items:center;gap:.55rem;flex-wrap:wrap;
  padding:.45rem .1rem .15rem;font-size:var(--qz-fs-2);color:var(--muted-foreground);
}
.qz-srsbar b{color:var(--graph-accent);font-weight:600;font-variant-numeric:tabular-nums}
.qz-srsbar .qz-sp{display:flex;align-items:center;gap:.45rem;flex-wrap:wrap}

/* ── 答题卡抽屉 ──────────────────────────────────────────────────────
   桌面端默认收起，按 G 或点顶栏计数才以 320px 从右侧滑出；手机是底部半屏。 */
.qz-sheetp{
  position:fixed;top:0;right:0;bottom:0;z-index:70;width:320px;
  display:flex;flex-direction:column;overflow-x:hidden;
  background:var(--card);border-left:1px solid var(--border);box-shadow:var(--shadow-sm);
  translate:101% 0;transition:translate .28s var(--qz-ease);
}
.qz-sheetp.is-open{translate:0 0}
.qz-sheetp-h{display:flex;align-items:center;gap:.45rem;padding:.6rem .8rem;
  border-bottom:1px solid var(--border);font-size:var(--qz-fs-2);font-weight:600}
.qz-sheetp-h .qz-icon{margin-left:auto}
.qz-sheetp-b{flex:1 1 auto;min-height:0;overflow-y:auto;padding:.8rem .8rem}
.qz-grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(2.4rem,1fr));gap:.3rem}
.qz-grid-b{
  position:relative;
  appearance:none;border:1px solid var(--border);background:transparent;color:inherit;
  font:inherit;font-size:var(--qz-fs-1);font-variant-numeric:tabular-nums;
  min-height:2.4rem;border-radius:.35rem;cursor:pointer;
  display:flex;align-items:center;justify-content:center;
  transition:background .16s ease,border-color .16s ease;
}
.qz-grid-b:hover{border-color:color-mix(in srgb,var(--primary) 40%,var(--border))}
.qz-grid-b[data-s="ok"]{background:var(--qz-ok-soft);border-color:color-mix(in srgb,var(--qz-ok) 45%,transparent);color:var(--qz-ok)}
.qz-grid-b[data-s="bad"]{background:var(--qz-bad-soft);border-color:color-mix(in srgb,var(--qz-bad) 45%,transparent);color:var(--qz-bad)}
.qz-grid-b[data-s="warn"]{background:var(--qz-warn-soft);border-color:color-mix(in srgb,var(--qz-warn) 45%,transparent);color:var(--qz-warn)}
.qz-grid-b[data-cur="1"]{border-color:var(--primary);box-shadow:inset 0 0 0 1px var(--primary);font-weight:600}
.qz-grid-b[data-mark="1"]::after{content:"";position:absolute;top:.18rem;right:.18rem;width:.26rem;height:.26rem;border-radius:999px;background:var(--qz-warn)}
.qz-legend{display:flex;flex-wrap:wrap;gap:.45rem;margin:.7rem 0 0;font-size:var(--qz-fs-1);
  color:var(--muted-foreground)}
.qz-legend span{display:inline-flex;align-items:center;gap:.22rem}
.qz-legend i{width:.6rem;height:.6rem;border-radius:.2rem;border:1px solid var(--border);display:inline-block}
.qz-legend i[data-s="ok"]{background:var(--qz-ok-soft);border-color:color-mix(in srgb,var(--qz-ok) 45%,transparent)}
.qz-legend i[data-s="bad"]{background:var(--qz-bad-soft);border-color:color-mix(in srgb,var(--qz-bad) 45%,transparent)}
.qz-legend i[data-s="warn"]{background:var(--qz-warn-soft);border-color:color-mix(in srgb,var(--qz-warn) 45%,transparent)}
.qz-legend i[data-s="cur"]{background:transparent;border-color:var(--primary);box-shadow:inset 0 0 0 1px var(--primary)}

/* ── 弹窗 / 抽屉 / 提示 ─────────────────────────────────────────────── */
.qz-veil{
  position:fixed;inset:0;z-index:80;display:flex;align-items:center;justify-content:center;
  padding:1rem;overflow-x:hidden;
  background:color-mix(in srgb,var(--foreground) 38%,transparent);
  opacity:0;transition:opacity .2s var(--qz-ease);
}
.qz-veil.is-open{opacity:1}
.qz-veil.is-leaving{opacity:0;pointer-events:none}
.qz-dialog{
  width:100%;max-width:32rem;max-height:88dvh;display:flex;flex-direction:column;
  background:var(--card);border:1px solid var(--border);border-radius:1rem;
  box-shadow:var(--shadow-sm);overflow:hidden;
  opacity:0;translate:0 10px;
  transition:opacity .2s var(--qz-ease),translate .2s var(--qz-ease);
}
.qz-veil.is-open .qz-dialog{opacity:1;translate:0 0}
.qz-dialog-h{display:flex;align-items:center;gap:.5rem;padding:.75rem .9rem;
  border-bottom:1px solid var(--border);font-size:var(--qz-fs-3);font-weight:600;letter-spacing:-.01em}
.qz-dialog-h .qz-icon{margin-left:auto}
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
.qz-drawer-h{display:flex;align-items:center;gap:.45rem;padding:.6rem .8rem;
  border-bottom:1px solid var(--border);font-size:var(--qz-fs-2);font-weight:600}
.qz-drawer-h .qz-icon{margin-left:auto}
.qz-drawer-h-acts{display:inline-flex;align-items:center;gap:.2rem;margin-left:auto}
.qz-drawer-h .qz-drawer-h-acts .qz-icon{margin-left:0}
.qz-tip-link{
  appearance:none;border:0;background:transparent;color:var(--muted-foreground);
  font:inherit;font-size:var(--qz-fs-1);font-weight:500;line-height:1.3;
  min-height:36px;padding:0 .5rem;border-radius:999px;cursor:pointer;white-space:nowrap;
  transition:color .16s ease,background .16s ease;
}
.qz-tip-link:hover{color:var(--foreground);background:color-mix(in srgb,var(--foreground) 6%,transparent)}
.qz-drawer-b{flex:1 1 auto;min-height:0;overflow-y:auto;padding:.85rem .9rem}
.qz-drawer-f{display:flex;align-items:flex-end;gap:.4rem;padding:.6rem .9rem;
  border-top:1px solid var(--border)}
.qz-drawer-f textarea{min-height:2.8rem;max-height:8rem;resize:none;flex:1 1 auto;min-width:0}
.qz-ask-q{margin:0 0 .7rem;padding:.55rem .7rem;border-radius:.75rem;
  background:color-mix(in srgb,var(--primary) 7%,transparent);font-size:var(--qz-fs-2);line-height:1.7}
.qz-ask-a{margin:0 0 .8rem;font-size:var(--qz-fs-2);line-height:1.75;overflow-wrap:anywhere}
.qz-ask-a p{margin:0 0 .5rem}
.qz-ask-stage{display:flex;align-items:center;gap:.4rem;font-size:var(--qz-fs-1);
  color:var(--muted-foreground);margin:0 0 .5rem}
.qz-ask-src{display:flex;flex-wrap:wrap;gap:.3rem;margin:.4rem 0 0}
.qz-ask-src a{font-size:var(--qz-fs-1);color:var(--muted-foreground);text-decoration:none;
  border:1px solid var(--border);border-radius:.35rem;padding:.05rem .35rem}
.qz-ask-src a:hover{color:var(--foreground)}
/* 已生成过的解析：按钮换成「查看」，不再走生成等待。 */
.qz-btn.is-cached{
  border-color:color-mix(in srgb,var(--qz-ok) 38%,var(--border));
  background:var(--qz-ok-soft);color:var(--qz-ok);
}
/* 抽屉底部是只读说明，不再是输入行：追问已关闭，额度只花在首次生成上。 */
.qz-drawer-f.is-readonly{align-items:center;justify-content:center}
.qz-ask-foot-note{
  font-size:var(--qz-fs-1);line-height:1.6;color:var(--muted-foreground);
  text-align:center;overflow-wrap:anywhere;
}
.qz-ask-meta{display:flex;align-items:center;gap:.35rem;flex-wrap:wrap;margin:0 0 .7rem}
.qz-ask-meta[hidden]{display:none}
.qz-ask-h3{
  margin:.9rem 0 .45rem;font-size:var(--qz-fs-3);font-weight:600;
  line-height:1.45;letter-spacing:-.01em;
}
.qz-ask-quote{
  margin:.35rem 0 .6rem;padding:.45rem .7rem;
  border-left:2px solid var(--border);border-radius:0 .45rem .45rem 0;
  background:color-mix(in srgb,var(--foreground) 4%,transparent);
  color:var(--muted-foreground);font-size:var(--qz-fs-2);line-height:1.7;
}
.qz-ask-li{
  position:relative;padding-left:1rem;margin:.18rem 0;
  font-size:var(--qz-fs-2);line-height:1.7;
}
.qz-ask-li::before{
  content:"";position:absolute;left:.25rem;top:.72em;width:.3rem;height:.3rem;
  border-radius:999px;background:var(--muted-foreground);
}
/* ── GFM 表格（#5.4） ───────────────────────────────────────────────────
   两张 AI 面板（错因分析 / 学习建议）共用这一套：外层 wrap 负责横滚，
   表格自己定最小宽度。390px 的窄屏上，不横滚的四列表会把整页撑宽，
   而这里是局部横滚，页面本身不动。 */
.qz-md-table-wrap{
  margin:.5rem 0 .75rem;max-width:100%;overflow-x:auto;
  border:1px solid var(--border);border-radius:.7rem;
  background:var(--card);
  -webkit-overflow-scrolling:touch;
}
.qz-md-table{
  width:100%;min-width:22rem;border-collapse:collapse;
  font-size:var(--qz-fs-1);line-height:1.6;
}
.qz-md-table th,.qz-md-table td{
  padding:.42rem .6rem;text-align:left;vertical-align:top;
  border-bottom:1px solid var(--qz-rule);overflow-wrap:anywhere;
}
.qz-md-table th{
  font-weight:600;white-space:nowrap;
  background:color-mix(in srgb,var(--foreground) 5%,transparent);
  position:sticky;top:0;
}
.qz-md-table tr:last-child td{border-bottom:0}
.qz-md-table tbody tr:nth-child(even){
  background:color-mix(in srgb,var(--foreground) 2.5%,transparent);
}
.qz-ask-trace{
  border:1px solid var(--border);border-radius:.85rem;
  background:color-mix(in srgb,var(--muted) 24%,transparent);
  padding:.5rem .7rem;margin:0 0 .75rem;
  display:flex;flex-direction:column;gap:0;
}
.qz-ask-trace-sum{
  display:flex;align-items:center;gap:.45rem;width:100%;min-height:28px;
  padding:0;border:0;background:transparent;cursor:pointer;
  font:inherit;font-size:var(--qz-fs-1);font-weight:600;color:var(--foreground);text-align:left;
}
.qz-ask-trace-ico{
  display:inline-flex;align-items:center;justify-content:center;
  width:16px;height:16px;flex:0 0 16px;color:var(--graph-accent);
}
.qz-ask-trace-ico svg{width:16px;height:16px;display:block}
.qz-ask-trace:not(.is-done) .qz-ask-trace-ico{animation:qzPulse 1.4s var(--qz-ease) infinite}
.qz-ask-trace-t{flex:1 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.qz-ask-trace-x{
  flex:0 0 auto;font-size:var(--qz-fs-1);font-weight:600;color:var(--graph-accent);
  padding:.1rem .45rem;border-radius:.4rem;
  background:color-mix(in srgb,var(--graph-accent) 12%,transparent);
}
.qz-ask-fold{
  display:grid;grid-template-rows:0fr;opacity:0;
  transition:grid-template-rows .28s var(--qz-ease),opacity .22s ease;
}
.qz-ask-fold>div{min-height:0;overflow:hidden;display:flex;flex-direction:column;gap:.4rem}
.qz-ask-trace.is-open .qz-ask-fold{grid-template-rows:1fr;opacity:1;padding-top:.45rem}
.qz-ask-steps{display:flex;flex-direction:column;gap:.3rem}
.qz-ask-step{
  display:flex;align-items:flex-start;gap:.4rem;
  font-size:var(--qz-fs-1);line-height:1.55;color:var(--muted-foreground);
  animation:qzAskFadeIn .26s var(--qz-ease) both;
}
.qz-ask-step.is-live{color:var(--foreground)}
.qz-ask-step-ico{
  display:inline-flex;align-items:center;justify-content:center;
  width:15px;height:15px;flex:0 0 15px;margin-top:.15rem;color:var(--graph-accent);
}
.qz-ask-step.is-done .qz-ask-step-ico{opacity:.75}
.qz-ask-step-ico svg{width:15px;height:15px;display:block}
.qz-ask-step-t{flex:1 1 auto;min-width:0;overflow-wrap:anywhere}
.qz-ask-think{
  margin:0;padding:.45rem .6rem;border-radius:.55rem;
  border:1px solid var(--border);
  background:color-mix(in srgb,var(--foreground) 3%,transparent);
  font-size:var(--qz-fs-1);line-height:1.6;color:var(--muted-foreground);
  max-height:11rem;overflow-y:auto;white-space:pre-wrap;overflow-wrap:anywhere;
}
.qz-ask-think[hidden]{display:none}
.qz-ask-blk{display:block;animation:qzAskFadeIn .26s var(--qz-ease) both}
.qz-ask-blk-live{display:block;color:inherit}
.qz-ask-fade{animation:qzAskFadeIn .26s var(--qz-ease) both}
@keyframes qzAskFadeIn{from{opacity:0;translate:0 5px}to{opacity:1;translate:0 0}}
@keyframes qzPulse{0%,100%{opacity:1}50%{opacity:.38}}

/* 浮层菜单（顶栏「更多」）：极简一列，进出都有过渡。 */
.qz-menu{
  position:fixed;z-index:92;min-width:12rem;max-width:min(20rem,92vw);
  /* 这个浮层有十行左右（背题/字号/主题/两个开关/筛题）。不限高时它在 667px
     的视口上会顶出屏幕，而浮层没有滚动条就没有第二个能到达的入口。 */
  max-height:min(72dvh,34rem);overflow-y:auto;overscroll-behavior:contain;
  padding:.35rem;border-radius:.85rem;
  background:var(--card);border:1px solid var(--border);box-shadow:var(--shadow-sm);
  opacity:0;translate:0 -6px;transition:opacity .18s ease,translate .2s var(--qz-ease);
}
.qz-menu.is-open{opacity:1;translate:0 0}
.qz-menu-b{
  display:flex;align-items:center;gap:.45rem;width:100%;
  appearance:none;border:0;background:transparent;color:inherit;
  font:inherit;font-size:var(--qz-fs-2);text-align:left;
  padding:.5rem .6rem;min-height:44px;border-radius:.6rem;cursor:pointer;
  transition:background .16s ease;
}
.qz-menu-b:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent)}
.qz-menu-b.is-on{color:var(--graph-accent);font-weight:500}
.qz-menu-b .qz-sp{font-size:var(--qz-fs-1);color:var(--muted-foreground);font-variant-numeric:tabular-nums}
.qz-menu-sep{height:1px;margin:.3rem .4rem;background:var(--border)}

.qz-toast{
  position:fixed;left:50%;bottom:calc(5.2rem + env(safe-area-inset-bottom,0px));z-index:95;
  translate:-50% 0;max-width:min(26rem,92vw);
  padding:.5rem .9rem;border-radius:999px;
  background:var(--primary);color:var(--primary-foreground);
  font-size:var(--qz-fs-2);line-height:1.5;box-shadow:var(--shadow-sm);
  opacity:0;transition:opacity .2s ease,translate .24s var(--qz-ease);
}
.qz-toast.is-open{opacity:1;translate:-50% 0}
.qz-toast.is-bad{background:var(--qz-bad);color:var(--primary-foreground)}
/* 带一个动作键的提示（#12：「已会」误按后的 10 秒撤回窗口）。
   它比普通 toast 宽一点、横排：一句结论 + 一个键，不多一个字。 */
.qz-toast.is-act{
  display:flex;align-items:center;gap:.6rem;border-radius:1rem;
  padding:.45rem .55rem .45rem .95rem;
}
.qz-toast-t{flex:1 1 auto;min-width:0;overflow-wrap:anywhere}
.qz-toast-b{
  flex:0 0 auto;appearance:none;border:0;cursor:pointer;
  font:inherit;font-size:var(--qz-fs-1);font-weight:600;
  min-height:32px;padding:0 .7rem;border-radius:999px;
  background:color-mix(in srgb,var(--primary-foreground) 18%,transparent);
  color:var(--primary-foreground);
}
/* #15 三口径汇总行：结业卡里跟在「作答 / 答对 / 正确率」之后，门户首页跟在三个数字之后。 */
.qz-sum-daily,.qz-home-daily{
  display:block;font-size:var(--qz-fs-1);line-height:1.6;
  color:var(--muted-foreground);font-variant-numeric:tabular-nums;
  overflow-wrap:anywhere;
}
.qz-sum-daily{margin:.15rem 0 .4rem}
.qz-home-daily{margin:.35rem 0 0}

/* ── 重试提示条（Ops-1） ────────────────────────────────────────────────
   /answer 或幂等 GET 撞上 502 时，这里出一行灰字。它存在的理由只有一个：
   一次网关错误之后，读者需要在「页面没坏、正在自动重试」与「页面坏了」之间拿到答案。
   顶部固定、不拦任何点击、不铺满：这一题还在手里。 */
.qz-retry-bar{
  position:fixed;left:50%;top:calc(.5rem + env(safe-area-inset-top,0px));z-index:96;
  translate:-50% 0;max-width:min(30rem,94vw);
  padding:.34rem .85rem;border-radius:999px;text-align:center;
  background:var(--card);border:1px solid var(--border);
  color:var(--muted-foreground);font-size:var(--qz-fs-1);line-height:1.55;
  box-shadow:var(--shadow-sm);
  animation:qz-retry-in .2s ease;
}
.qz-retry-bar[hidden]{display:none}
@keyframes qz-retry-in{from{opacity:0}to{opacity:1}}

/* 三态提交行：sending 为空（不碍眼），retryable / failed 才出字。
   它是普通卡片内的一行浅色条，不用 toast 是因为它会跟着题卡滚走、也不会被下一句 toast 覆盖。 */
.qz-attempt-ph{
  margin:.55rem 0 0;padding:.34rem .65rem;border-radius:.6rem;
  font-size:var(--qz-fs-1);line-height:1.6;
  color:var(--qz-warn);background:var(--qz-warn-soft);
  border:1px solid color-mix(in srgb,var(--qz-warn) 30%,transparent);
}
.qz-attempt-ph[hidden]{display:none}

/* ── 模拟考场 ───────────────────────────────────────────────────────── */
.qz-exam-hero{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:.7rem;margin:0 0 1rem}
.qz-exam-opt{
  appearance:none;text-align:left;font:inherit;color:inherit;cursor:pointer;
  border:1px solid var(--border);border-radius:1rem;background:var(--card);
  box-shadow:var(--shadow-sm);padding:1rem 1.05rem;
  transition:border-color .16s ease,translate .16s ease;
}
.qz-exam-opt:hover{translate:0 -1px;border-color:color-mix(in srgb,var(--primary) 32%,var(--border))}
.qz-exam-opt b{display:block;font-size:var(--qz-fs-3);font-weight:600;letter-spacing:-.01em;margin:0 0 .2rem}
.qz-exam-opt span{display:block;font-size:var(--qz-fs-1);color:var(--muted-foreground);line-height:1.6}
.qz-timer{
  display:inline-flex;align-items:center;gap:.3rem;font-variant-numeric:tabular-nums;
  font-size:var(--qz-fs-2);font-weight:600;padding:0 .6rem;border-radius:999px;min-height:32px;
  border:1px solid var(--border);background:color-mix(in srgb,var(--foreground) 5%,transparent);
}
.qz-timer.is-warn{color:var(--qz-bad);border-color:color-mix(in srgb,var(--qz-bad) 45%,transparent);
  background:var(--qz-bad-soft)}
.qz-report{margin:0 0 1rem}
.qz-report-score{display:flex;align-items:baseline;gap:.5rem;flex-wrap:wrap;margin:0 0 .2rem}
.qz-report-score b{font-size:var(--qz-fs-4);font-weight:700;letter-spacing:-.022em;
  font-variant-numeric:tabular-nums;line-height:1.2}
.qz-report-score span{font-size:var(--qz-fs-1);color:var(--muted-foreground)}
.qz-typebar{display:grid;grid-template-columns:6.5rem minmax(0,1fr) 4rem;gap:.5rem;
  align-items:center;font-size:var(--qz-fs-1);margin:.35rem 0}
.qz-typebar .qz-bar{height:6px}
.qz-typebar-n{text-align:right;font-variant-numeric:tabular-nums;color:var(--muted-foreground)}
.qz-hist{margin:0}
.qz-hist-row{display:flex;align-items:center;gap:.6rem;padding:.5rem .1rem;
  border-bottom:1px dashed var(--qz-rule);font-size:var(--qz-fs-2)}
.qz-hist-row:last-child{border-bottom:0}
.qz-hist-t{flex:1 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.qz-hist-m{flex:0 0 auto;font-size:var(--qz-fs-1);color:var(--muted-foreground);font-variant-numeric:tabular-nums}

/* ── 搜题 / 错题本 / 收藏夹 ─────────────────────────────────────────── */
.qz-filters{display:grid;grid-template-columns:minmax(0,1fr) repeat(4,minmax(0,8.5rem));gap:.45rem;
  align-items:center;margin:0 0 .8rem}
.qz-filters .qz-input{min-height:40px}
.qz-res{margin:0}
.qz-res-row{
  display:flex;align-items:flex-start;gap:.6rem;padding:.65rem .1rem;
  border-bottom:1px solid var(--border);font-size:var(--qz-fs-2);line-height:1.65;
}
.qz-res-row:last-child{border-bottom:0}
.qz-res-n{flex:0 0 2.2rem;font-size:var(--qz-fs-1);color:var(--muted-foreground);
  font-variant-numeric:tabular-nums;padding-top:.1rem}
.qz-res-b{flex:1 1 auto;min-width:0}
.qz-res-t{display:block;margin:0 0 .15rem;overflow-wrap:anywhere}
.qz-res-m{display:flex;align-items:center;gap:.3rem;flex-wrap:wrap;margin:.2rem 0 0;
  font-size:var(--qz-fs-1);color:var(--muted-foreground)}
.qz-res-a{flex:0 0 auto;display:flex;align-items:center;gap:.3rem;flex-wrap:wrap}
.qz-res-note{margin:.3rem 0 0;padding:.35rem .5rem;border-radius:.5rem;
  background:color-mix(in srgb,var(--foreground) 4%,transparent);font-size:var(--qz-fs-1);line-height:1.65;
  color:var(--muted-foreground);overflow-wrap:anywhere}
.qz-pager{display:flex;align-items:center;justify-content:center;gap:.5rem;margin:.9rem 0 0;
  font-size:var(--qz-fs-1);color:var(--muted-foreground)}

/* ── 计划详情四图仪表盘与 AI 诊断 ─────────────────────────────────── */
.qz-kpi-grid{
  display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:.7rem;margin:.9rem 0 1rem;
}
.qz-kpi{
  background:var(--card);border:1px solid var(--border);border-radius:1rem;
  box-shadow:var(--shadow-sm);padding:.9rem 1rem;min-width:0;
  display:flex;flex-direction:column;gap:.2rem;
}
.qz-kpi-l{font-size:var(--qz-fs-1);color:var(--muted-foreground);letter-spacing:.03em;line-height:1.4}
.qz-kpi-v{
  font-size:var(--qz-fs-4);font-weight:700;line-height:1.18;letter-spacing:-.022em;
  font-variant-numeric:tabular-nums;
}
.qz-kpi-v.is-ok{color:var(--graph-accent)}
.qz-kpi-s{font-size:var(--qz-fs-1);color:var(--muted-foreground);font-variant-numeric:tabular-nums;line-height:1.45}
.qz-beh-strip{
  display:flex;align-items:center;gap:.45rem;flex-wrap:wrap;
  margin:-.35rem 0 1rem;padding:.55rem .85rem;border-radius:.75rem;
  border:1px solid var(--border);background:color-mix(in srgb,var(--foreground) 3%,var(--card));
  font-size:var(--qz-fs-1);color:var(--muted-foreground);font-variant-numeric:tabular-nums;
}
.qz-beh-item{color:var(--foreground);font-weight:500}
.qz-beh-sep{color:var(--muted-foreground);opacity:.6}

.qz-dash-grid{
  display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:.85rem;margin:0 0 1rem;
}
.qz-chart-card{margin:0;display:flex;flex-direction:column;gap:.75rem;min-width:0}
.qz-chart-h{display:flex;align-items:baseline;justify-content:space-between;gap:.5rem;flex-wrap:wrap}
.qz-chart-h .qz-h2{margin:0}
.qz-chart-sub{font-size:var(--qz-fs-1);color:var(--muted-foreground);font-variant-numeric:tabular-nums}
.qz-chart-empty{
  padding:2.2rem .8rem;text-align:center;font-size:var(--qz-fs-2);color:var(--muted-foreground);
  border:1px dashed var(--border);border-radius:.75rem;
  background:color-mix(in srgb,var(--foreground) 2%,transparent);
}
.qz-chart-leg{display:flex;align-items:center;gap:.75rem;flex-wrap:wrap;font-size:var(--qz-fs-1);color:var(--muted-foreground)}
.qz-chart-leg-i{display:inline-flex;align-items:center;gap:.3rem}
.qz-chart-leg-dot{width:.55rem;height:.55rem;border-radius:999px;display:inline-block}
.qz-chart-leg-dot.is-new{background:var(--graph-accent)}
.qz-chart-leg-dot.is-rev{background:color-mix(in srgb,var(--primary) 52%,transparent)}
.qz-chart-leg-dot.is-acc{background:var(--qz-warn)}

.qz-donut-wrap{display:flex;align-items:center;gap:1.15rem;flex-wrap:wrap;margin:auto 0}
.qz-donut-box{position:relative;width:154px;height:154px;flex:0 0 auto;margin:0 auto}
.qz-donut-svg{width:100%;height:100%}
.qz-svg-donut{width:100%;height:100%;display:block}
.qz-ring-bg{fill:none;stroke:color-mix(in srgb,var(--foreground) 9%,transparent);stroke-width:16}
.qz-seg-mastered{fill:none;stroke:var(--graph-accent);stroke-width:16;transition:stroke-dasharray .45s var(--qz-ease)}
.qz-seg-reviewing{fill:none;stroke:color-mix(in srgb,var(--graph-accent) 46%,var(--card));stroke-width:16;transition:stroke-dasharray .45s var(--qz-ease)}
.qz-seg-learning{fill:none;stroke:var(--qz-warn);stroke-width:16;transition:stroke-dasharray .45s var(--qz-ease)}
.qz-seg-unlearned{fill:none;stroke:color-mix(in srgb,var(--foreground) 16%,transparent);stroke-width:16;transition:stroke-dasharray .45s var(--qz-ease)}
.qz-donut-center{
  position:absolute;inset:0;display:flex;flex-direction:column;align-items:center;justify-content:center;
  text-align:center;pointer-events:none;
}
.qz-donut-pct{
  font-size:var(--qz-fs-4);font-weight:700;line-height:1.1;letter-spacing:-.022em;
  font-variant-numeric:tabular-nums;color:var(--foreground);
}
.qz-donut-sub{font-size:var(--qz-fs-1);color:var(--muted-foreground);margin-top:.15rem}
.qz-donut-legend{flex:1 1 9.5rem;min-width:0;display:flex;flex-direction:column;gap:.5rem}
.qz-leg-row{display:flex;align-items:center;gap:.45rem;font-size:var(--qz-fs-2)}
.qz-leg-dot{width:.62rem;height:.62rem;border-radius:999px;flex:0 0 auto}
.qz-leg-dot.is-mastered{background:var(--graph-accent)}
.qz-leg-dot.is-reviewing{background:color-mix(in srgb,var(--graph-accent) 46%,var(--card))}
.qz-leg-dot.is-learning{background:var(--qz-warn)}
.qz-leg-dot.is-unlearned{background:color-mix(in srgb,var(--foreground) 22%,transparent)}
.qz-leg-name{flex:1 1 auto;min-width:0;color:var(--foreground)}
.qz-leg-val{flex:0 0 auto;font-size:var(--qz-fs-1);color:var(--muted-foreground);font-variant-numeric:tabular-nums}

.qz-svg-wrap{width:100%;min-width:0}
.qz-svg-chart{width:100%;height:auto;display:block;overflow:visible}
.qz-svg-grid{stroke:color-mix(in srgb,var(--foreground) 10%,transparent);stroke-width:1;stroke-dasharray:3 3}
.qz-svg-axis{stroke:var(--border);stroke-width:1}
.qz-svg-lbl{fill:var(--muted-foreground);font-size:var(--qz-fs-1);font-variant-numeric:tabular-nums}
.qz-svg-val{fill:var(--foreground);font-size:var(--qz-fs-1);font-weight:600;font-variant-numeric:tabular-nums}
.qz-bar-new{fill:var(--graph-accent)}
.qz-bar-rev{fill:color-mix(in srgb,var(--primary) 50%,transparent)}
.qz-acc-line{fill:none;stroke:var(--qz-warn);stroke-width:2;stroke-linecap:round;stroke-linejoin:round}
.qz-acc-dot{fill:var(--card);stroke:var(--qz-warn);stroke-width:2}
.qz-fbar-today{fill:var(--graph-accent)}
.qz-fbar{fill:color-mix(in srgb,var(--graph-accent) 48%,var(--card))}
.qz-fbar-zero{fill:color-mix(in srgb,var(--foreground) 12%,transparent)}

/* ── M9 / M10 / M11 新增组件 ──────────────────────────────────────────
   颜色一律取自三条主题轨道已有的令牌（--foreground / --border / --card /
   --graph-accent / --primary / --qz-ok / --qz-bad / --qz-warn），因此
   html.dark 与 @media (prefers-color-scheme:dark) 两条暗色轨道自动跟随；
   只有需要「暗底上再压一档」的几处写了孪生覆盖，紧跟在各自规则下面。 */

/* 首页新学按钮上的一行小字：软溢出（A3）只有一句话能解释。 */
.qz-cta-note{
  display:block;font-size:var(--qz-fs-1);line-height:1.5;opacity:.72;
  letter-spacing:.01em;
}
.qz-cta-b.is-new .qz-cta-note{opacity:.78}

/* 刷题顶部的一次性提示：今日配额已满，最后一套病例一并学完。 */
.qz-soft-overflow{
  display:flex;align-items:center;gap:.4rem;flex-wrap:wrap;
  margin:0 0 .7rem;padding:.5rem .7rem;border-radius:.7rem;
  border:1px solid color-mix(in srgb,var(--qz-warn) 32%,var(--border));
  background:var(--qz-warn-soft);
  font-size:var(--qz-fs-1);line-height:1.55;color:var(--foreground);
}
.qz-soft-overflow[hidden]{display:none}

/* ── 选项排除（M11 / A2） ─────────────────────────────────────────────
   .qz-opt-row 是「选项 + 排除键」的一行。两者是兄弟：把按钮嵌进按钮是无效标记，
   而排除键必须能独立接收点击，不能顺手把答案选中。 */
.qz-opt-row{display:flex;align-items:stretch;gap:.4rem;min-width:0}
.qz-opt-row .qz-opt{flex:1 1 auto;min-width:0}
.qz-opt-x{
  flex:0 0 auto;width:44px;min-height:44px;padding:0;
  appearance:none;border:1px solid var(--border);border-radius:.85rem;
  background:transparent;color:var(--muted-foreground);cursor:pointer;
  display:inline-flex;align-items:center;justify-content:center;
  transition:background .16s ease,border-color .16s ease,color .16s ease;
}
.qz-opt-x:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent);color:var(--foreground)}
.qz-opt-x-ico{display:inline-flex;align-items:center;justify-content:center}
.qz-opt-x-ico svg{width:15px;height:15px;display:block}
.qz-opt-x.is-on{
  border-color:color-mix(in srgb,var(--qz-bad) 45%,var(--border));
  background:var(--qz-bad-soft);color:var(--qz-bad);
}
.qz-opt-x[disabled]{opacity:.4;cursor:default}
.qz-opt.is-excluded{opacity:.62}
.qz-opt.is-excluded .qz-ot{text-decoration:line-through;text-decoration-thickness:1px}
html.dark .qz-opt.is-excluded{opacity:.55}
@media (prefers-color-scheme:dark){
  html:not(.light) .qz-opt.is-excluded{opacity:.55}
}

/* ── 第二层 AI：错因短诊断（M11 / A1） ──────────────────────────────── */
.qz-diag{border:1px solid color-mix(in srgb,var(--primary) 26%,var(--border));
  background:color-mix(in srgb,var(--primary) 5%,var(--card))}
.qz-diag-h{display:flex;align-items:center;gap:.45rem;flex-wrap:wrap}
.qz-diag-tag{
  font-size:var(--qz-fs-1);line-height:1.5;color:var(--muted-foreground);
  padding:0 .4rem;border-radius:.35rem;
  border:1px solid color-mix(in srgb,var(--foreground) 12%,transparent);
}
.qz-diag-body{display:flex;flex-direction:column;gap:.6rem;margin:.55rem 0 0}
.qz-diag-body:empty{display:none}
.qz-diag-1v1{
  display:grid;grid-template-columns:minmax(0,1fr) auto minmax(0,1fr);
  align-items:stretch;gap:.45rem;
  padding:.6rem;border-radius:.7rem;
  border:1px solid color-mix(in srgb,var(--foreground) 12%,transparent);
  background:color-mix(in srgb,var(--foreground) 3%,transparent);
}
.qz-diag-side{
  display:flex;flex-direction:column;gap:.15rem;min-width:0;
  padding:.45rem .55rem;border-radius:.55rem;
  border:1px solid var(--border);background:var(--card);
}
.qz-diag-side.is-bad{border-color:color-mix(in srgb,var(--qz-bad) 45%,transparent);background:var(--qz-bad-soft)}
.qz-diag-side.is-ok{border-color:color-mix(in srgb,var(--qz-ok) 45%,transparent);background:var(--qz-ok-soft)}
.qz-diag-side-l{font-size:var(--qz-fs-1);color:var(--muted-foreground);line-height:1.4}
.qz-diag-side-k{
  font-size:var(--qz-fs-3);font-weight:700;line-height:1.25;
  font-variant-numeric:tabular-nums;letter-spacing:-.01em;
}
.qz-diag-side.is-bad .qz-diag-side-k{color:var(--qz-bad)}
.qz-diag-side.is-ok .qz-diag-side-k{color:var(--qz-ok)}
.qz-diag-side-t{font-size:var(--qz-fs-1);line-height:1.5;overflow-wrap:anywhere}
.qz-diag-vs{
  align-self:center;font-size:var(--qz-fs-1);color:var(--muted-foreground);
  padding:0 .1rem;
}
.qz-diag-text{font-size:var(--qz-fs-2);line-height:1.75;overflow-wrap:anywhere}
.qz-diag-text p{margin:0 0 .5rem}
.qz-diag-text p:last-child{margin-bottom:0}
.qz-diag-feats{display:flex;flex-wrap:wrap;gap:.3rem}
.qz-diag-feat{
  font-size:var(--qz-fs-1);line-height:1.5;color:var(--muted-foreground);
  padding:0 .4rem;border-radius:.35rem;
  border:1px solid color-mix(in srgb,var(--foreground) 10%,transparent);
}
.qz-diag-fold{margin:.1rem 0 0}
.qz-diag-fold-h{
  appearance:none;border:1px dashed color-mix(in srgb,var(--foreground) 20%,var(--border));
  background:transparent;color:var(--muted-foreground);font:inherit;
  font-size:var(--qz-fs-1);line-height:1.5;min-height:36px;padding:0 .7rem;
  border-radius:.55rem;cursor:pointer;text-align:left;
  transition:background .16s ease,color .16s ease;
}
.qz-diag-fold-h:hover{background:color-mix(in srgb,var(--foreground) 5%,transparent);color:var(--foreground)}
.qz-diag-fold-b{margin:.5rem 0 0;font-size:var(--qz-fs-2);line-height:1.7;overflow-wrap:anywhere}
.qz-diag-fold-b[hidden]{display:none}

/* ── 三分支预测曲线（M10） ──────────────────────────────────────────── */
.qz-fc-line{fill:none;stroke-width:2;stroke-linecap:round;stroke-linejoin:round;opacity:.45}
.qz-fc-line.is-optimistic{stroke:var(--qz-ok)}
.qz-fc-line.is-base{stroke:var(--graph-accent)}
.qz-fc-line.is-stress{stroke:var(--qz-warn)}
.qz-fc-line.is-focus{stroke-width:2.6;opacity:1}
.qz-fc-dot{width:.55rem;height:.55rem;border-radius:999px;display:inline-block}
.qz-fc-dot.is-optimistic{background:var(--qz-ok)}
.qz-fc-dot.is-base{background:var(--graph-accent)}
.qz-fc-dot.is-stress{background:var(--qz-warn)}
.qz-chart-leg-i.is-focus{color:var(--foreground);font-weight:600}
.qz-fc-widths{margin:.1rem 0 0}
.qz-fc-note{
  display:flex;flex-direction:column;gap:.45rem;
  padding:.6rem .7rem;border-radius:.7rem;
  border:1px dashed color-mix(in srgb,var(--graph-accent) 32%,var(--border));
  background:color-mix(in srgb,var(--graph-accent) 5%,transparent);
}
.qz-fc-note-t{font-size:var(--qz-fs-2);font-weight:600;line-height:1.45}
.qz-fc-note-s{font-size:var(--qz-fs-1);line-height:1.6;color:var(--muted-foreground)}
.qz-fc-presets{margin:0}
.qz-fc-preset.is-on{
  border-color:color-mix(in srgb,var(--graph-accent) 45%,var(--border));
  background:color-mix(in srgb,var(--graph-accent) 12%,transparent);
  color:var(--graph-accent);font-weight:600;
}

/* ── 反压确认条（M10） ────────────────────────────────────────────────
   它是一次提问，不是一次通知：建议、调整前后的两个数字、确认键都在同一行里。 */
.qz-bp-bar{
  display:flex;align-items:flex-start;gap:.7rem;flex-wrap:wrap;
  margin:.9rem 0 0;padding:.75rem .85rem;border-radius:.85rem;
  border:1px solid color-mix(in srgb,var(--qz-warn) 34%,var(--border));
  background:var(--qz-warn-soft);
}
.qz-bp-main{flex:1 1 14rem;min-width:0;display:flex;flex-direction:column;gap:.35rem}
.qz-bp-t{font-size:var(--qz-fs-2);font-weight:600;line-height:1.45}
.qz-bp-reason{font-size:var(--qz-fs-2);line-height:1.6;overflow-wrap:anywhere}
.qz-bp-preview{display:flex;align-items:center;gap:.4rem;flex-wrap:wrap}
.qz-bp-quota{
  font-size:var(--qz-fs-1);line-height:1.5;font-variant-numeric:tabular-nums;
  padding:0 .45rem;border-radius:.35rem;
  border:1px solid color-mix(in srgb,var(--foreground) 12%,transparent);
  background:var(--card);
}
.qz-bp-quota.is-dim{color:var(--muted-foreground);background:transparent}
.qz-bp-acts{display:flex;align-items:center;gap:.35rem;flex-wrap:wrap;margin-left:auto}
html.dark .qz-bp-bar{border-color:color-mix(in srgb,var(--qz-warn) 46%,var(--border))}
@media (prefers-color-scheme:dark){
  html:not(.light) .qz-bp-bar{border-color:color-mix(in srgb,var(--qz-warn) 46%,var(--border))}
}

/* ── 单题轨迹（M11） ────────────────────────────────────────────────── */
.qz-traj{display:flex;flex-direction:column;gap:.6rem}
.qz-traj-head{display:flex;align-items:baseline;gap:.4rem;flex-wrap:wrap}
.qz-traj-t{font-size:var(--qz-fs-2);font-weight:600;line-height:1.5;overflow-wrap:anywhere}
.qz-traj-facts{display:flex;flex-wrap:wrap;gap:.3rem}
.qz-traj-fact{
  font-size:var(--qz-fs-1);line-height:1.5;color:var(--muted-foreground);
  padding:0 .45rem;border-radius:.35rem;
  border:1px solid color-mix(in srgb,var(--foreground) 10%,transparent);
  font-variant-numeric:tabular-nums;
}
.qz-traj-days{display:flex;flex-direction:column;gap:.55rem}
.qz-traj-day{
  padding:.55rem .65rem;border-radius:.7rem;
  border:1px solid var(--border);
  background:color-mix(in srgb,var(--foreground) 2%,transparent);
}
.qz-traj-day-h{display:flex;align-items:baseline;gap:.45rem;flex-wrap:wrap;margin:0 0 .35rem}
.qz-traj-day-t{
  font-size:var(--qz-fs-2);font-weight:600;line-height:1.45;
  font-variant-numeric:tabular-nums;
}
.qz-traj-day-s{font-size:var(--qz-fs-1);color:var(--muted-foreground);line-height:1.5}
.qz-traj-node{
  display:flex;align-items:center;gap:.45rem;flex-wrap:wrap;
  padding:.3rem 0;font-size:var(--qz-fs-1);line-height:1.5;
  color:var(--muted-foreground);font-variant-numeric:tabular-nums;
}
.qz-traj-node.is-flash{padding-left:.8rem;border-left:1px dashed var(--border)}
.qz-traj-grade{
  flex:0 0 auto;font-weight:600;padding:0 .4rem;border-radius:.35rem;
  border:1px solid color-mix(in srgb,var(--foreground) 12%,transparent);
  color:var(--foreground);
}
.qz-traj-grade.is-g1{color:var(--qz-bad);border-color:color-mix(in srgb,var(--qz-bad) 40%,transparent)}
.qz-traj-grade.is-g2{color:var(--qz-warn);border-color:color-mix(in srgb,var(--qz-warn) 40%,transparent)}
.qz-traj-grade.is-g3{color:var(--qz-warn);border-color:color-mix(in srgb,var(--qz-warn) 30%,transparent)}
.qz-traj-grade.is-g4,.qz-traj-grade.is-g5{
  color:var(--qz-ok);border-color:color-mix(in srgb,var(--qz-ok) 40%,transparent);
}
.qz-traj-meta{flex:1 1 9rem;min-width:0;overflow-wrap:anywhere}
.qz-traj-ms{flex:0 0 auto;opacity:.8}
/* 作答过程三项（#5.7）：选了哪个、排除轨迹、提交时仍划掉。
   它们比排期数字更具体，因此单独占一行、不参与 flex 压缩。 */
.qz-traj-choice,.qz-traj-ex{
  flex:0 0 100%;margin:.1rem 0 0;padding-left:.1rem;
  font-size:var(--qz-fs-1);line-height:1.55;overflow-wrap:anywhere;
}
.qz-traj-choice{color:var(--foreground)}
.qz-traj-ex{color:var(--muted-foreground)}
.qz-traj-ex.is-final{color:var(--qz-warn)}
.qz-traj-flash-h{
  appearance:none;border:1px dashed color-mix(in srgb,var(--foreground) 18%,var(--border));
  background:transparent;color:var(--muted-foreground);font:inherit;
  font-size:var(--qz-fs-1);line-height:1.5;min-height:32px;padding:0 .6rem;
  border-radius:.5rem;cursor:pointer;margin:.35rem 0 0;
  transition:background .16s ease,color .16s ease;
}
.qz-traj-flash-h:hover{background:color-mix(in srgb,var(--foreground) 5%,transparent);color:var(--foreground)}
.qz-traj-flash{margin:.2rem 0 0}
.qz-traj-flash[hidden]{display:none}

/* ── 计划设置：科目顺序（M9） ───────────────────────────────────────── */
.qz-subj-order{display:flex;flex-direction:column;gap:.3rem}
.qz-subj-row{
  display:flex;align-items:center;gap:.45rem;min-width:0;
  padding:.35rem .5rem;border-radius:.6rem;
  border:1px solid var(--border);
  background:color-mix(in srgb,var(--foreground) 2%,transparent);
}
.qz-subj-row.is-on{border-color:color-mix(in srgb,var(--graph-accent) 30%,var(--border))}
.qz-subj-row input{width:1rem;height:1rem;accent-color:var(--graph-accent);flex:0 0 auto;cursor:pointer}
.qz-subj-name{
  flex:1 1 auto;min-width:0;font-size:var(--qz-fs-2);line-height:1.5;
  overflow:hidden;text-overflow:ellipsis;white-space:nowrap;
}
.qz-subj-part{
  flex:0 0 auto;font-size:var(--qz-fs-1);line-height:1.4;
  padding:.05rem .38rem;border-radius:999px;white-space:nowrap;
  color:var(--qz-warn);
  border:1px solid color-mix(in srgb,var(--qz-warn) 38%,transparent);
  background:var(--qz-warn-soft);
}
.qz-subj-acts{display:flex;align-items:center;gap:.2rem;flex:0 0 auto}
.qz-subj-btn{
  appearance:none;border:1px solid var(--border);background:transparent;color:inherit;
  font:inherit;font-size:var(--qz-fs-1);line-height:1.3;
  min-height:32px;padding:0 .5rem;border-radius:999px;cursor:pointer;
  transition:background .16s ease,opacity .16s ease;
}
.qz-subj-btn:hover{background:color-mix(in srgb,var(--foreground) 6%,transparent)}
.qz-subj-btn[disabled]{opacity:.35;cursor:default}
.qz-subj-empty{margin:.2rem 0 0;font-size:var(--qz-fs-1);line-height:1.6;color:var(--muted-foreground)}
.qz-subj-tip{margin:.35rem 0 0;font-size:var(--qz-fs-1);line-height:1.6;color:var(--muted-foreground)}
.qz-subj-tip[hidden]{display:none}
.qz-subj-preset{margin:.45rem 0 0;align-self:flex-start}
.qz-subj-preset[hidden]{display:none}


.qz-weak-list{display:flex;flex-direction:column;gap:.35rem;margin:0}
.qz-weak-row{
  appearance:none;width:100%;text-align:left;font:inherit;color:inherit;cursor:pointer;
  border:1px solid var(--border);border-radius:.75rem;
  background:color-mix(in srgb,var(--foreground) 2%,transparent);
  padding:.55rem .7rem;display:flex;flex-direction:column;gap:.35rem;min-width:0;
  transition:background .16s ease,border-color .16s ease,translate .16s ease;
}
.qz-weak-row:hover{
  background:color-mix(in srgb,var(--foreground) 5%,transparent);
  border-color:color-mix(in srgb,var(--primary) 30%,var(--border));
  translate:0 -1px;
}
.qz-weak-top{display:flex;align-items:center;gap:.4rem;min-width:0;flex-wrap:wrap}
.qz-weak-t{
  flex:1 1 8rem;min-width:0;font-size:var(--qz-fs-2);font-weight:500;line-height:1.45;
  /* #16：单行截断会把「口腔颅面外科学 · 第三章 第二节 …」剪成两个词，
     而这一行是读者判断该不该点进去的全部依据。两行自然折行 + 点开看全文。 */
  display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;
  overflow:hidden;overflow-wrap:anywhere;white-space:normal;cursor:pointer;
}
.qz-weak-t.is-open{display:block;-webkit-line-clamp:unset;overflow:visible}
.qz-weak-acc{font-size:var(--qz-fs-1);font-weight:600;font-variant-numeric:tabular-nums;flex:0 0 auto}
.qz-weak-acc.is-bad{color:var(--qz-bad)}
.qz-weak-acc.is-warn{color:var(--qz-warn)}
.qz-weak-acc.is-ok{color:var(--qz-ok)}
.qz-weak-bar{display:flex;align-items:center;gap:.5rem}
.qz-weak-bar .qz-bar{flex:1 1 auto}
.qz-weak-bar .qz-bar i.is-bad{background:var(--qz-bad)}
.qz-weak-bar .qz-bar i.is-warn{background:var(--qz-warn)}
.qz-weak-go{font-size:var(--qz-fs-1);color:var(--muted-foreground);flex:0 0 auto}

.qz-ai-card{display:flex;flex-direction:column;gap:.75rem}
.qz-ai-head{display:flex;align-items:center;gap:.5rem;flex-wrap:wrap}
.qz-ai-head .qz-h2{margin:0}
.qz-ai-acts{display:flex;align-items:center;gap:.35rem;margin-left:auto;flex-wrap:wrap}
.qz-ai-body{font-size:var(--qz-fs-2);line-height:1.75;overflow-wrap:anywhere}
.qz-ai-prose p{margin:0 0 .55rem}
.qz-ai-prose p:last-child{margin-bottom:0}
.qz-ai-prose ul{margin:.3rem 0 .6rem;padding-left:1.25rem}
.qz-ai-prose li{margin:.18rem 0}
.qz-ai-meta{margin-top:.55rem;font-size:var(--qz-fs-1);color:var(--muted-foreground)}
.qz-ai-cta{display:flex;flex-direction:column;align-items:flex-start;gap:.75rem}

/* ── 排行榜 ────────────────────────────────────────────────────────── */
.qz-rank-me{display:flex;flex-direction:column;gap:.65rem}
.qz-rank-me-top{display:flex;align-items:flex-start;gap:.6rem;flex-wrap:wrap}
.qz-rank-me-who{display:flex;flex-direction:column;gap:.1rem;flex:1 1 10rem;min-width:0}
.qz-rank-me-name{font-size:var(--qz-fs-3);font-weight:600;line-height:1.4;overflow-wrap:anywhere}
.qz-rank-me-pos{
  flex:0 0 auto;font-size:var(--qz-fs-2);font-weight:600;line-height:1.5;
  color:var(--graph-accent);font-variant-numeric:tabular-nums;
}
.qz-rank-me-stats{
  display:flex;align-items:center;gap:.5rem;flex-wrap:wrap;
  font-size:var(--qz-fs-1);color:var(--muted-foreground);
}
.qz-rank-me-stats .qz-btn{margin-left:auto}
.qz-rank-bar{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:.6rem;margin:0 0 1rem}
.qz-rank-list{display:flex;flex-direction:column;gap:.15rem}
.qz-rank-row{
  display:flex;align-items:center;gap:.6rem;min-width:0;
  padding:.55rem .15rem;border-radius:.6rem;
}
.qz-rank-row.is-me{background:color-mix(in srgb,var(--graph-accent) 8%,transparent)}
.qz-rank-num{
  flex:0 0 2rem;text-align:center;font-size:var(--qz-fs-2);font-weight:600;
  color:var(--muted-foreground);font-variant-numeric:tabular-nums;
}
.qz-rank-num.is-top{color:var(--graph-accent)}
.qz-rank-who{display:flex;flex-direction:column;gap:.1rem;flex:1 1 8rem;min-width:0}
.qz-rank-name{
  display:flex;align-items:center;gap:.3rem;flex-wrap:wrap;
  font-size:var(--qz-fs-2);line-height:1.5;overflow-wrap:anywhere;
}
.qz-rank-sub{font-size:var(--qz-fs-1);line-height:1.5;overflow-wrap:anywhere}
.qz-rank-stat{
  flex:0 0 auto;display:flex;flex-direction:column;align-items:flex-end;gap:.1rem;
  font-size:var(--qz-fs-1);color:var(--muted-foreground);font-variant-numeric:tabular-nums;
}
.qz-rank-div{
  margin:.45rem 0 .2rem;padding:.35rem .15rem 0;border-top:1px dashed var(--border);
  font-size:var(--qz-fs-1);color:var(--muted-foreground);line-height:1.6;
}

/* ── 首次 AI 打赏提醒弹窗 ───────────────────────────────────────────── */
.qz-tip-body{display:flex;flex-direction:column;align-items:center;gap:.9rem;text-align:center}
.qz-tip-msg{margin:0;font-size:var(--qz-fs-2);line-height:1.75;color:var(--foreground);text-align:left;width:100%}
.qz-tip-qr{
  display:flex;flex-direction:column;align-items:center;gap:.45rem;
  padding:.85rem;border-radius:.9rem;border:1px solid var(--border);
  background:color-mix(in srgb,var(--foreground) 3%,transparent);max-width:100%;
}
.qz-tip-qr[hidden]{display:none}
.qz-tip-img{width:196px;max-width:100%;height:auto;border-radius:.6rem;display:block}
.qz-tip-cap{font-size:var(--qz-fs-1);color:var(--muted-foreground)}

/* ── 双端适配 ───────────────────────────────────────────────────────── */
@media (max-width:860px){
  .fns-quiz{padding:0 .8rem 6.5rem}
  /* 0px 横向溢出的硬约束：每个可能撑破 100% 的容器都显式钉住宽度与最小尺寸。
     min-width:0 是关键：flex/grid 子项的自动最小尺寸等于 min-content，
     一条 nowrap 的长标题或一排不换行的药丸就足以把整页推宽 263px。 */
  .fns-quiz,.qz-tabs,#qz-view,.qz-card,.qz-focus,.qz-cta,
  .qz-tools,.qz-filterbar,.qz-filters,.qz-explain-sec,.qz-pool,
  .qz-rel-list,.qz-res-row,.qz-tree,.qz-figures,.qz-guide,
  .qz-rand-focus,.qz-rand-scope-row,.qz-focus-head,.qz-kpi-grid,.qz-kpi,
  .qz-dash-grid,.qz-chart-card,.qz-donut-wrap,.qz-weak-row,.qz-ai-card,
  .qz-rank-me,.qz-rank-bar,.qz-rank-list,.qz-rank-row,.qz-beh-strip,.qz-self-acts{min-width:0;max-width:100%}
  .qz-tabs{flex:1 1 100%;order:2;width:100%;max-width:100%;overflow-x:auto}
  .qz-home .qz-tabs{flex:0 0 auto;order:0;flex-wrap:wrap;justify-content:center;gap:.35rem .9rem;overflow:visible}
  .qz-tools{order:1;margin-left:auto;flex:1 1 100%;justify-content:flex-end}
  /* 长题干、选项、表格与代码不断词就会横向撑破屏幕；手机上必须允许在任意位置折行。 */
  .qz-qstem,.qz-opt,.qz-opt .qz-ot,.qz-explain-sec,.qz-pool,.qz-case-b,
  .qz-res-t,.qz-res-note,.qz-rel-t,.qz-rel-s,.qz-ask-a{overflow-wrap:anywhere;word-break:break-word}
  .qz-opt .qz-ot{white-space:pre-wrap}
  .qz-badge{max-width:100%;white-space:normal}
  /* 移动端所有可点目标 44px：手指不是指针，36px 的胶囊在真机上按不中。
     .qz-badge-btn 留在同行元信息行内保持紧凑药丸高度，不把「20 校考过」撑高掉行。 */
  .qz-btn,.qz-pill,.qz-icon,.qz-mig-x,.qz-srs-act,.qz-decide-b,.qz-tip-link,.qz-node-act{min-height:44px}
  .qz-imm-bar-in .qz-self-btn{min-height:44px}
  .qz-srs-act{flex:1 1 auto}
  .qz-srsbar .qz-sp{width:100%;margin-left:0}
  .qz-icon{min-width:44px}
  .qz-input,.qz-select{min-height:44px}
  /* iOS 在聚焦字号小于 16px 的输入框时会自动放大整页，而放大后不会自己缩回去。
     移动端把输入类控件抬到 16px 是唯一可靠的修法——这是四级阶梯唯一的例外。 */
  .qz-input,.qz-select,.qz-textarea{font-size:max(16px,var(--qz-fs-2))}
  .qz-card{padding:1rem .9rem;border-radius:1rem}
  .qz-figures{grid-template-columns:repeat(3,minmax(0,1fr))}
  .qz-cta{grid-template-columns:minmax(0,1fr);gap:.55rem}
  .qz-cta-b{min-height:88px}
  .qz-focus{margin:1.2rem 0 0}
  .qz-banks{grid-template-columns:minmax(0,1fr);gap:.45rem}
  .qz-bank{display:flex;align-items:center;gap:.6rem;padding:.7rem .8rem}
  .qz-bank-t{flex:0 0 auto;margin:0}
  .qz-bank-n{flex:1 1 auto;margin:0;text-align:right}
  .qz-bank .qz-bar{flex:0 0 3.5rem;width:3.5rem}
  /* 自定义题库卡与导入工作台：额度行、按钮行、拖拽区在 390px 上都必须折行。 */
  .qz-custom,.qz-custom-h,.qz-custom-acts,.qz-custom-sum,
  .qz-custom-quota-bar,.qz-custom-drop,.qz-sample,.qz-sample-h,.qz-sample-opt,
  .qz-bankrow,.qz-bankrow-main,.qz-bankrow-acts,.qz-bankrow-ro{min-width:0;max-width:100%}
  .qz-custom-acts .qz-btn{flex:1 1 auto}
  .qz-bankrow-acts .qz-btn{flex:1 1 auto}
  .qz-custom-drop-t,.qz-custom-file{overflow-wrap:anywhere}
  .qz-sample-fold-h{min-height:44px}
  .qz-case{position:static;max-height:none}
  .qz-case-b{max-height:26vh}
  .qz-exam-hero{grid-template-columns:minmax(0,1fr)}
  .qz-filters{grid-template-columns:repeat(2,minmax(0,1fr))}
  .qz-filters .qz-input{grid-column:1 / -1}
  .qz-typebar{grid-template-columns:5.2rem minmax(0,1fr) 3.4rem}
  .qz-drawer{top:auto;left:0;right:0;bottom:0;width:auto;height:74dvh;
    border-left:0;border-top:1px solid var(--border);border-radius:1rem 1rem 0 0;
    translate:0 101%}
  .qz-drawer.is-open{translate:0 0}
  .qz-sheetp{top:auto;left:0;right:0;bottom:0;width:auto;height:72dvh;
    border-left:0;border-top:1px solid var(--border);border-radius:1rem 1rem 0 0;
    translate:0 101%}
  .qz-sheetp.is-open{translate:0 0}
  .qz-dialog{max-height:92dvh}
  .qz-rel-list{grid-template-columns:minmax(0,1fr)}
  .qz-res-row{flex-wrap:wrap}
  .qz-res-a{width:100%;justify-content:flex-end}
  .qz-imm-top{height:52px;padding:0 .35rem;background:var(--background);backdrop-filter:none;-webkit-backdrop-filter:none}
  .qz-imm-scroll{padding:.9rem .8rem calc(7.5rem + env(safe-area-inset-bottom,0px))}
  .qz-imm-bar{padding:.5rem .6rem calc(.5rem + env(safe-area-inset-bottom,0px));background:var(--background);backdrop-filter:none;-webkit-backdrop-filter:none}
  .qz-decide-b{min-height:52px}
  .qz-rand-focus{padding:1.45rem 1.1rem}
  .qz-rand-go{width:100%}
  .qz-kpi-grid{grid-template-columns:repeat(2,minmax(0,1fr));gap:.55rem}
  .qz-kpi{padding:.75rem .8rem}
  .qz-dash-grid{grid-template-columns:minmax(0,1fr);gap:.7rem}
  .qz-donut-wrap{flex-direction:column;align-items:stretch}
  .qz-donut-box{width:144px;height:144px}
  .qz-rank-bar{grid-template-columns:minmax(0,1fr);gap:.35rem}
  .qz-rank-row{gap:.45rem}
  .qz-rank-stat{flex-direction:row;gap:.4rem;flex-wrap:wrap;justify-content:flex-end}
  .qz-rank-me-stats .qz-btn{margin-left:0}
  /* M9 / M10 / M11 的新块在 390px 上同样必须允许折行：一条长 reason、
     一行「新题 20 改为 14」或一个院校名，都会把视口推宽。
     min-width:0 是关键——flex/grid 子项的自动最小尺寸等于 min-content。 */
  .qz-opt-row,.qz-bp-bar,.qz-bp-main,.qz-bp-preview,.qz-diag-1v1,.qz-traj-day,
  .qz-traj-node,.qz-subj-row,.qz-fc-note,.qz-soft-overflow,.qz-diag-fold{min-width:0;max-width:100%}
  .qz-diag-1v1{grid-template-columns:minmax(0,1fr);gap:.35rem}
  .qz-diag-vs{justify-self:center}
  .qz-bp-acts{width:100%;margin-left:0}
  .qz-bp-acts .qz-btn{flex:1 1 auto}
  .qz-subj-btn{min-height:44px}
  .qz-subj-name{white-space:normal;overflow-wrap:anywhere}
}

/* 窄屏（<=640px，覆盖 390×844 的真机）：名次列与内边距各让一档，
   榜单行在 390px 上仍然保持一行，不产生横向滚动。 */
@media (max-width:640px){
  .qz-rank-num{flex:0 0 1.6rem}
  .qz-rank-row{padding:.5rem .1rem}
  .qz-rank-me-pos{font-size:var(--qz-fs-1)}
}

/* ── 降级：只对真的会动的选择器关掉 ───────────────────────────────────
   上一版在这里列了 24 个选择器，其中四个在基础规则里根本没有 transition——
   那四行是「动效层本来设计过、但没接线」最硬的证据。 */
@media (prefers-reduced-motion:reduce){
  .qz-tab::after,.qz-icon,.qz-btn,.qz-pill,.qz-decide-b,.qz-opt,.qz-bank,
  .qz-node,.qz-node-act,.qz-caret,.qz-caret-btn,.qz-rel-card,.qz-srs-act,.qz-mig-x,.qz-badge-btn,
  .qz-bar i,.qz-prog i,#qz-imm-prog i,.qz-drawer,.qz-sheetp,.qz-fold,.qz-fold-toggle,
  .qz-input,.qz-select,.qz-textarea,.qz-tree-row,.qz-tree-body,.qz-exam-opt,.qz-hist-row,
  .qz-veil,.qz-dialog,.qz-toast,.qz-menu,.qz-cta-b,.qz-imm-count,.qz-plan-row,
  .qz-planpick,.qz-back,.qz-imm,.qz-imm-bar-in,.qz-weak-row,.qz-tip-link,
  .qz-ask-fold,.qz-ask-trace-ico,.qz-ask-step,.qz-ask-blk,.qz-ask-fade,
  .qz-opt-x,.qz-diag-fold-h,.qz-traj-flash-h,.qz-subj-btn,.qz-bp-bar,.qz-fc-line,
  .qz-custom-drop,.qz-sample-fold-h,
  .qz-seg-mastered,.qz-seg-reviewing,.qz-seg-learning,.qz-seg-unlearned{
    transition:none;animation:none;
  }
  .qz-btn:hover,.qz-opt:hover,.qz-bank:hover,.qz-rel-card:hover,.qz-exam-opt:hover,
  .qz-decide-b:hover,.qz-cta-b:hover,.qz-weak-row:hover{translate:none}
  .qz-dot{animation:none;opacity:.6}
  .qz-qwrap,.qz-qwrap.is-leaving,.qz-tree-body,.qz-view-in,.qz-imm-bar-in,.qz-fold.is-open{animation:none}
}

/* ── q19：范围树、低题量预警、无限制/截止日、起始点、七日课表、纠错、批注 ── */
.qz-est-warn{
  margin:.45rem 0 0;padding:.5rem .65rem;border-radius:.6rem;
  font-size:var(--qz-fs-1);line-height:1.6;color:var(--qz-warn);
  background:var(--qz-warn-soft);
  border:1px solid color-mix(in srgb,var(--qz-warn) 34%,transparent);
  overflow-wrap:anywhere;
}
.qz-est-warn[hidden]{display:none}
.qz-done-all b{color:var(--qz-ok)}
.qz-unlimited-line{margin:.45rem 0 0;font-size:var(--qz-fs-2);font-weight:500;color:var(--foreground)}
.qz-batch-done{
  margin:.7rem 0 0;padding:.7rem .85rem;border-radius:.8rem;
  border:1px solid var(--border);background:var(--card);
  display:flex;flex-direction:column;gap:.45rem;
}
.qz-batch-done[hidden]{display:none}
.qz-batch-done b{font-size:var(--qz-fs-2);font-weight:600}
.qz-batch-done span{font-size:var(--qz-fs-1);color:var(--muted-foreground);line-height:1.55}

/* 配额三选一卡片（#8/#9） */
.qz-quota-cards{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:.5rem}
.qz-quota-card{
  appearance:none;text-align:left;font:inherit;color:inherit;cursor:pointer;
  border:1px solid var(--border);border-radius:.8rem;background:var(--card);
  padding:.6rem .7rem;display:flex;flex-direction:column;gap:.15rem;
  transition:border-color .16s ease,background .16s ease;
}
.qz-quota-card.is-on{border-color:var(--graph-accent);background:color-mix(in srgb,var(--graph-accent) 10%,var(--card))}
.qz-quota-card b{font-size:var(--qz-fs-2);font-weight:600}
.qz-quota-card span{font-size:var(--qz-fs-1);color:var(--muted-foreground);line-height:1.45}
.qz-quota-extra[hidden]{display:none}
.qz-deadline-expired{margin:.35rem 0 0;font-size:var(--qz-fs-1);color:var(--qz-warn);line-height:1.55}
.qz-deadline-expired[hidden]{display:none}

/* 分科起始点（#10） */
.qz-start-box[hidden]{display:none}
.qz-start-row{
  padding:.55rem .65rem;border:1px solid var(--border);border-radius:.75rem;
  background:var(--card);display:flex;flex-direction:column;gap:.4rem;margin:.4rem 0;
}
.qz-start-row-h{display:flex;align-items:center;gap:.4rem;flex-wrap:wrap}
.qz-start-name{font-size:var(--qz-fs-2);font-weight:500}
.qz-start-preview{
  margin:.3rem 0 0;padding:.4rem .55rem;border-radius:.55rem;
  background:color-mix(in srgb,var(--foreground) 4%,transparent);
  font-size:var(--qz-fs-1);line-height:1.55;color:var(--muted-foreground);
  white-space:pre-line;overflow-wrap:anywhere;
}
.qz-start-preview[hidden]{display:none}

/* 智能七日课表（#14） */
.qz-weekly-box{
  margin:.4rem 0 0;padding:.6rem .7rem;border:1px solid var(--border);border-radius:.8rem;
  background:var(--card);display:flex;flex-direction:column;gap:.5rem;
}
.qz-weekly-box[hidden]{display:none}
.qz-weekly-note{font-size:var(--qz-fs-1);color:var(--muted-foreground);line-height:1.55;overflow-wrap:anywhere}
.qz-weekly-scroll{max-width:100%;overflow-x:auto}
.qz-weekly-table{width:100%;min-width:22rem;border-collapse:collapse;font-size:var(--qz-fs-1)}
.qz-weekly-table th,.qz-weekly-table td{
  padding:.32rem .4rem;border-bottom:1px solid var(--qz-rule);text-align:left;vertical-align:middle;
}
.qz-weekly-table th{font-weight:600;color:var(--muted-foreground);white-space:nowrap}
.qz-weekly-table input{width:4.5rem}
.qz-weekly-tag{
  display:inline-block;padding:.05rem .35rem;border-radius:999px;
  font-size:var(--qz-fs-1);border:1px solid var(--border);color:var(--muted-foreground);
}
.qz-weekly-tag.is-zero{color:var(--qz-warn);border-color:color-mix(in srgb,var(--qz-warn) 35%,var(--border))}
.qz-weekly-tag.is-smooth{color:var(--graph-accent);border-color:color-mix(in srgb,var(--graph-accent) 35%,var(--border))}
.qz-weekly-acts{display:flex;align-items:center;gap:.4rem;flex-wrap:wrap}

/* 题目纠错（#2） */
.qz-fb-cats{display:flex;flex-wrap:wrap;gap:.35rem;margin:.2rem 0 .5rem}
.qz-fb-detail{margin:.2rem 0 0;min-height:5.5rem}
.qz-fb-row{
  display:flex;flex-direction:column;gap:.3rem;padding:.6rem .7rem;
  border:1px solid var(--border);border-radius:.75rem;background:var(--card);margin:.45rem 0;
}
.qz-fb-row-h{display:flex;align-items:center;gap:.4rem;flex-wrap:wrap}
.qz-fb-stem{font-size:var(--qz-fs-2);line-height:1.55;overflow-wrap:anywhere}
.qz-fb-meta{font-size:var(--qz-fs-1);color:var(--muted-foreground);overflow-wrap:anywhere}
.qz-fb-status{
  font-size:var(--qz-fs-1);padding:.05rem .4rem;border-radius:999px;border:1px solid var(--border);
}
.qz-fb-status.is-open{color:var(--qz-warn);border-color:color-mix(in srgb,var(--qz-warn) 40%,var(--border))}
.qz-fb-status.is-resolved{color:var(--qz-ok);border-color:color-mix(in srgb,var(--qz-ok) 40%,var(--border))}
.qz-fb-acts{display:flex;align-items:center;gap:.35rem;flex-wrap:wrap}
.qz-fb-empty{font-size:var(--qz-fs-1);color:var(--muted-foreground)}

/* 题干/病例/解析划词高亮与便签窗（#6） */
.fns-quiz{--qz-hl-n1:#b8860b;--qz-hl-n2:#2563eb;--qz-hl-n3:#2f855a;--qz-hl-n4:#c53030}
.qz-float{--qz-hl-n1:#b8860b;--qz-hl-n2:#2563eb;--qz-hl-n3:#2f855a;--qz-hl-n4:#c53030}
html.dark .fns-quiz{--qz-hl-n1:#e3c56b;--qz-hl-n2:#7fb7ff;--qz-hl-n3:#8fd3a0;--qz-hl-n4:#f08a7a}
html:not(.light) .fns-quiz{--qz-hl-n1:#e3c56b;--qz-hl-n2:#7fb7ff;--qz-hl-n3:#8fd3a0;--qz-hl-n4:#f08a7a}
html.dark .qz-float{--qz-hl-n1:#e3c56b;--qz-hl-n2:#7fb7ff;--qz-hl-n3:#8fd3a0;--qz-hl-n4:#f08a7a}
html:not(.light) .qz-float{--qz-hl-n1:#e3c56b;--qz-hl-n2:#7fb7ff;--qz-hl-n3:#8fd3a0;--qz-hl-n4:#f08a7a}
.fns-quiz mark.qz-hl,#qz-imm mark.qz-hl{
  font-weight:inherit;color:inherit;padding:0 .08em;border-radius:.18em;
  background:transparent;border-bottom:1.5px dashed transparent;
}
.fns-quiz mark.qz-hl.qz-hl-n1,#qz-imm mark.qz-hl.qz-hl-n1{
  background:color-mix(in srgb,var(--qz-hl-n1) 20%,transparent);
  border-bottom-color:color-mix(in srgb,var(--qz-hl-n1) 78%,transparent);
}
.fns-quiz mark.qz-hl.qz-hl-n2,#qz-imm mark.qz-hl.qz-hl-n2{
  background:color-mix(in srgb,var(--qz-hl-n2) 18%,transparent);
  border-bottom-color:color-mix(in srgb,var(--qz-hl-n2) 78%,transparent);
}
.fns-quiz mark.qz-hl.qz-hl-n3,#qz-imm mark.qz-hl.qz-hl-n3{
  background:color-mix(in srgb,var(--qz-hl-n3) 18%,transparent);
  border-bottom-color:color-mix(in srgb,var(--qz-hl-n3) 78%,transparent);
}
.fns-quiz mark.qz-hl.qz-hl-n4,#qz-imm mark.qz-hl.qz-hl-n4{
  background:color-mix(in srgb,var(--qz-hl-n4) 18%,transparent);
  border-bottom-color:color-mix(in srgb,var(--qz-hl-n4) 78%,transparent);
}
.qz-ann-badge{
  user-select:none;-webkit-user-select:none;pointer-events:none;
  font-size:.68em;font-weight:700;line-height:1;vertical-align:super;margin-left:.12em;
  color:inherit;opacity:.85;
}
.qz-ann-swatches{display:flex;align-items:center;gap:.35rem;flex-wrap:wrap}
.qz-ann-swatch{
  appearance:none;width:1.5rem;height:1.5rem;border-radius:999px;
  border:2px solid transparent;cursor:pointer;padding:0;
}
.qz-ann-swatch.is-on{border-color:var(--foreground)}
.qz-ann-swatch.is-n1{background:var(--qz-hl-n1)}
.qz-ann-swatch.is-n2{background:var(--qz-hl-n2)}
.qz-ann-swatch.is-n3{background:var(--qz-hl-n3)}
.qz-ann-swatch.is-n4{background:var(--qz-hl-n4)}
.qz-ann-bubble{
  position:fixed;z-index:97;display:flex;align-items:center;gap:.35rem;flex-wrap:wrap;
  padding:.35rem .5rem;border-radius:999px;
  background:var(--card);border:1px solid var(--border);box-shadow:var(--shadow-sm);
  user-select:none;-webkit-user-select:none;-webkit-touch-callout:none;
}
.qz-ann-bubble button{user-select:none;-webkit-user-select:none;-webkit-touch-callout:none}
.qz-ann-bubble[hidden]{display:none}
.qz-ann-bubble-colors{display:inline-flex;align-items:center;gap:.25rem}
.qz-ann-bubble-swatch{width:1.35rem;height:1.35rem;min-height:0}
.qz-ann-bubble-quote{max-width:14rem;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;
  font-size:var(--qz-fs-1);color:var(--muted-foreground)}
/* 便签窗：严格无头像/昵称/时间戳/写想法按钮，只保留标注或整题笔记。 */
.qz-sticky{
  --qz-sticky-bg:var(--card);
  --qz-sticky-border:var(--border);
  --qz-sticky-quote:color-mix(in srgb,var(--foreground) 5%,transparent);
  position:fixed;z-index:96;display:flex;flex-direction:column;gap:.5rem;
  width:18rem;max-height:calc(100dvh - 120px);
  padding:.65rem .7rem;border-radius:.9rem;
  background:var(--qz-sticky-bg);border:1px solid var(--qz-sticky-border);
  box-shadow:var(--shadow-sm);color:var(--foreground);
  font-size:var(--qz-fs-2);line-height:1.55;
}
.qz-sticky[hidden]{display:none}
html.dark .qz-sticky{
  --qz-sticky-bg:color-mix(in srgb,var(--card) 86%,#0b0f14);
  --qz-sticky-border:color-mix(in srgb,var(--border) 78%,#ffffff 12%);
  --qz-sticky-quote:color-mix(in srgb,var(--foreground) 9%,transparent);
}
html:not(.light) .qz-sticky{
  --qz-sticky-bg:color-mix(in srgb,var(--card) 86%,#0b0f14);
  --qz-sticky-border:color-mix(in srgb,var(--border) 78%,#ffffff 12%);
  --qz-sticky-quote:color-mix(in srgb,var(--foreground) 9%,transparent);
}
html.light .qz-sticky{
  --qz-sticky-bg:var(--card);
  --qz-sticky-border:var(--border);
  --qz-sticky-quote:color-mix(in srgb,var(--foreground) 5%,transparent);
}
.qz-sticky-h{display:flex;align-items:center;gap:.4rem;flex-wrap:wrap}
.qz-sticky-title{font-size:var(--qz-fs-2);font-weight:600;margin-right:auto}
.qz-sticky-b{display:flex;flex-direction:column;gap:.45rem;min-height:0;overflow-y:auto}
.qz-sticky-quote{
  padding:.45rem .55rem;border-radius:.55rem;background:var(--qz-sticky-quote);
  border-left:3px solid var(--graph-accent);font-size:var(--qz-fs-1);line-height:1.55;
  color:var(--foreground);overflow-wrap:anywhere;
}
.qz-sticky-ta{min-height:7rem;resize:vertical;width:100%}
.qz-sticky-status{font-size:var(--qz-fs-1);color:var(--muted-foreground);min-height:1.1rem}
.qz-sticky-stale{
  display:flex;flex-direction:column;gap:.35rem;padding:.45rem .5rem;border-radius:.55rem;
  border:1px dashed color-mix(in srgb,var(--qz-warn) 45%,var(--border));
  background:var(--qz-warn-soft);
}
.qz-sticky-stale[hidden]{display:none}
.qz-sticky-stale-h{font-size:var(--qz-fs-1);font-weight:600;color:var(--qz-warn)}
.qz-sticky-stale-row{display:flex;align-items:flex-start;gap:.35rem;font-size:var(--qz-fs-1);line-height:1.5}
.qz-sticky-stale-row span{flex:1 1 auto;min-width:0;overflow-wrap:anywhere}
.qz-sticky-del,.qz-sticky-clear,.qz-sticky-close{width:32px;height:32px}
.qz-card{position:relative}
.qz-card.has-note-trigger .qz-qmeta{padding-right:4.5rem}
.qz-note-trigger{
  position:absolute;top:.55rem;right:.6rem;z-index:3;
  appearance:none;border:1px solid var(--border);background:var(--card);color:var(--muted-foreground);
  font:inherit;font-size:var(--qz-fs-1);line-height:1.2;
  min-height:32px;padding:0 .5rem;border-radius:999px;cursor:pointer;
  display:inline-flex;align-items:center;gap:.25rem;
  transition:border-color .16s ease,color .16s ease,background .16s ease;
}
.qz-note-trigger:hover{color:var(--foreground);border-color:color-mix(in srgb,var(--primary) 38%,var(--border))}
.qz-note-trigger-ico{display:inline-flex;width:14px;height:14px}
.qz-note-trigger-ico svg{width:14px;height:14px;display:block}
.qz-note-trigger-dot{width:6px;height:6px;border-radius:999px;background:var(--graph-accent);display:inline-block}
.qz-note-trigger-dot[hidden]{display:none}
.qz-note-trigger.has-note{
  color:var(--foreground);border-color:color-mix(in srgb,var(--graph-accent) 42%,var(--border));
  background:color-mix(in srgb,var(--graph-accent) 8%,var(--card));
}
.qz-note-trigger.has-stale{border-color:color-mix(in srgb,var(--qz-warn) 45%,var(--border))}
@media (min-width:1220px){
  #qz-sticky{top:72px;left:calc(50% + 24.5rem);width:min(17rem,calc(50vw - 25.2rem))}
}
@media (min-width:861px) and (max-width:1219px){
  #qz-sticky{top:72px;right:.75rem;width:16rem}
  #qz-imm.has-sticky-shift .qz-imm-scroll{padding-right:18.25rem}
  .qz-imm-body.has-sticky-shift{
    width:auto;max-width:760px;margin-left:auto;margin-right:auto;
    transition:max-width .2s var(--qz-ease),margin-left .2s var(--qz-ease);
  }
  .fns-quiz.has-sticky-shift{
    max-width:min(760px,calc(100vw - 20.5rem));
    margin-left:max(.75rem,calc(50vw - 380px - 9rem));margin-right:auto;
    transition:max-width .2s var(--qz-ease),margin-left .2s var(--qz-ease);
  }
}
@media (max-width:860px){
  #qz-sticky{
    left:.6rem;right:.6rem;top:calc(.5rem + env(safe-area-inset-top,0px));
    width:auto;max-height:44dvh;z-index:98;padding:.55rem .6rem;
  }
  .qz-sticky-b{overflow-y:auto}
  .qz-note-trigger{min-height:36px}
  .qz-ann-bubble{max-width:calc(100vw - 1rem)}
}

/* 「已会」与答题卡底部（#12） */
.qz-learned-btn{white-space:normal;line-height:1.35}
.qz-sheetp-f{padding:.55rem .7rem;border-top:1px solid var(--border);display:flex;flex-direction:column;gap:.4rem}
.qz-sheetp-f .qz-btn{width:100%}

/* 反压确认弹窗（#13） */
.qz-bp-modal-box{display:flex;flex-direction:column;gap:.55rem}
.qz-bp-modal-box[hidden]{display:none}
.qz-bp-ratio-row{display:flex;align-items:center;gap:.5rem;flex-wrap:wrap}
.qz-bp-ratio-row input{width:5rem}

/* 错题本分页（#17） */
.qz-pager[hidden]{display:none}
.qz-pager-info{font-variant-numeric:tabular-nums;overflow-wrap:anywhere}

@media (max-width:860px){
  .qz-quota-cards{grid-template-columns:minmax(0,1fr)}
  .qz-start-row,.qz-weekly-box,.qz-fb-row,.qz-sticky{min-width:0;max-width:100%}
}

/* ── q21：动态题型分面、章节筛选条、级联分面与统一已会 ──────────────── */
.qz-tree-types,.qz-node-types{
  flex:0 1 auto;max-width:44%;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;
  font-size:var(--qz-fs-1);line-height:1.5;color:var(--muted-foreground);
  padding:0 .35rem;border-radius:.35rem;
  border:1px solid color-mix(in srgb,var(--foreground) 12%,var(--border));
  background:color-mix(in srgb,var(--foreground) 4%,transparent);
}
.qz-type-pill.is-muted{opacity:.55}
.qz-type-pill.is-zero{
  border-color:color-mix(in srgb,var(--qz-warn) 45%,var(--border));
  background:var(--qz-warn-soft);
}
.qz-pill-warn{
  font-size:var(--qz-fs-1);line-height:1.3;color:var(--qz-warn);white-space:nowrap;
}
.qz-type-empty{font-size:var(--qz-fs-1);line-height:1.5;padding:0 .2rem}
.qz-ch-filter{
  margin:0 0 .8rem;padding:.55rem .65rem;border:1px solid var(--border);border-radius:.75rem;
  background:var(--card);display:flex;flex-direction:column;gap:.4rem;
}
.qz-ch-filter-h{display:flex;align-items:center;gap:.45rem;flex-wrap:wrap}
.qz-ch-filter-status{font-size:var(--qz-fs-1);color:var(--muted-foreground)}
.qz-ch-filter-clear{margin-left:auto}
.qz-ch-filter-clear[hidden]{display:none}
.qz-filters{grid-template-columns:repeat(6,minmax(0,1fr))}
.qz-filters .qz-input{grid-column:1 / -1}
.qz-filterbar .qz-select{width:auto;min-width:7.2rem;flex:1 1 8rem}
.qz-subjective-bar{display:flex;flex-direction:column;gap:.45rem;width:100%}
.qz-subjective-bar .qz-decide{width:100%}
.qz-subjective-bar .qz-learned-btn{align-self:flex-start;min-height:40px;padding:0 .9rem}
.qz-imm-bar-in .qz-learned-btn{min-height:40px;padding:0 .85rem}
@media (max-width:860px){
  .qz-filters{grid-template-columns:repeat(2,minmax(0,1fr))}
  .qz-ch-filter-h{align-items:flex-start}
  .qz-filterbar .qz-select{flex:1 1 6.8rem;min-width:6.4rem}
  .qz-tree-types,.qz-node-types{max-width:38%}
}

/* ── q23：重复题标记、AI 深度讲解、卡点重分析、缓坡回归、长周期趋势 ── */
.qz-dup-btn{flex:0 0 auto;border-color:color-mix(in srgb,var(--foreground) 16%,var(--border))}
.qz-dup-btn:hover{background:color-mix(in srgb,var(--qz-warn) 12%,transparent);border-color:color-mix(in srgb,var(--qz-warn) 40%,var(--border))}
.qz-dup-btn.is-warn{color:var(--qz-warn);border-color:color-mix(in srgb,var(--qz-warn) 42%,var(--border));background:var(--qz-warn-soft)}
.qz-ai-explain-btn{flex:0 0 auto}
.qz-ai-explain-sec{
  margin:.6rem 0 0;padding:.7rem .85rem;border-radius:.75rem;
  border:1px solid color-mix(in srgb,var(--graph-accent) 26%,var(--border));
  background:color-mix(in srgb,var(--graph-accent) 6%,var(--card));
}
.qz-ai-explain-sec[hidden]{display:none}
.qz-ai-explain-meta{display:flex;align-items:center;gap:.3rem;flex-wrap:wrap;margin:0 0 .35rem}
.qz-ai-explain-body{font-size:var(--qz-fs-2);line-height:1.75;overflow-wrap:anywhere}
html.dark .qz-ai-explain-sec{border-color:color-mix(in srgb,var(--graph-accent) 38%,var(--border));background:color-mix(in srgb,var(--graph-accent) 10%,var(--card))}
html:not(.light) .qz-ai-explain-sec{border-color:color-mix(in srgb,var(--graph-accent) 38%,var(--border));background:color-mix(in srgb,var(--graph-accent) 10%,var(--card))}
.qz-drawer-f{flex-wrap:wrap;align-items:flex-end}
#qz-ask-stuck{flex:1 1 12rem;min-width:0;min-height:2.8rem;max-height:8rem;resize:none}
#qz-ask-reanalyze{flex:0 0 auto;white-space:nowrap;min-height:40px}
.qz-ask-foot-note{flex:1 1 100%}
.qz-ramp-bar{
  display:flex;align-items:flex-start;gap:.6rem;flex-wrap:wrap;
  margin:.8rem 0 0;padding:.65rem .8rem;border-radius:.85rem;
  border:1px solid color-mix(in srgb,var(--graph-accent) 30%,var(--border));
  background:color-mix(in srgb,var(--graph-accent) 7%,var(--card));
}
.qz-ramp-main{flex:1 1 12rem;min-width:0;display:flex;flex-direction:column;gap:.2rem}
.qz-ramp-t{font-size:var(--qz-fs-2);font-weight:600;line-height:1.45}
.qz-ramp-sub{font-size:var(--qz-fs-1);line-height:1.55;color:var(--muted-foreground);overflow-wrap:anywhere}
.qz-ramp-bar .qz-btn{flex:0 0 auto}
html.dark .qz-ramp-bar{border-color:color-mix(in srgb,var(--graph-accent) 44%,var(--border));background:color-mix(in srgb,var(--graph-accent) 11%,var(--card))}
html:not(.light) .qz-ramp-bar{border-color:color-mix(in srgb,var(--graph-accent) 44%,var(--border));background:color-mix(in srgb,var(--graph-accent) 11%,var(--card))}
.qz-ramp-box{display:flex;flex-direction:column;gap:.45rem}
.qz-ramp-days{margin:0 0 .35rem}
.qz-ramp-preview{margin:.15rem 0 0;font-size:var(--qz-fs-1);line-height:1.55;color:var(--muted-foreground)}
.qz-svg-scroll{
  max-width:100%;overflow-x:auto;overflow-y:hidden;
  -webkit-overflow-scrolling:touch;scrollbar-width:thin;
}
.qz-trend-windows{margin:-.15rem 0 .1rem}
.qz-trend-windows .qz-pill{min-height:30px;padding:0 .6rem}
.qz-chart-note,.qz-trend-note{
  margin:0;font-size:var(--qz-fs-1);line-height:1.55;
  color:var(--muted-foreground);overflow-wrap:anywhere;
}
.qz-extra-group-btn{white-space:normal}
.qz-restore-dup-btn{flex:0 0 auto}

/* R1：512px 弹窗长学科名与题型摘要双行清爽布局 */
.qz-dialog .qz-tree-row{flex-wrap:wrap;align-items:center;row-gap:.15rem}
.qz-dialog .qz-tree-row .qz-tree-t{
  flex:1 1 auto;min-width:0;white-space:normal;overflow:visible;text-overflow:clip;
  overflow-wrap:anywhere;line-height:1.45;
}
.qz-dialog .qz-tree-row .qz-tree-n{order:1}
.qz-dialog .qz-tree-row .qz-tree-types{
  order:2;flex:1 1 100%;max-width:100%;
  white-space:normal;overflow:visible;text-overflow:clip;
  overflow-wrap:anywhere;margin-top:.05rem;
}
@media (max-width:600px){
  .qz-node:not(.is-group),.qz-node-h{flex-wrap:wrap;align-items:center;row-gap:.15rem}
  .qz-node:not(.is-group) .qz-node-t,.qz-node-h .qz-node-t{
    flex:1 1 auto;min-width:0;white-space:normal;overflow:visible;text-overflow:clip;
    overflow-wrap:anywhere;line-height:1.45;
  }
  .qz-node:not(.is-group) .qz-node-m,.qz-node-h .qz-node-m,
  .qz-node:not(.is-group) .qz-bar,.qz-node-h .qz-bar{order:1}
  .qz-node:not(.is-group) .qz-node-types,.qz-node-h .qz-node-types{
    order:2;flex:1 1 100%;max-width:100%;
    white-space:normal;overflow:visible;text-overflow:clip;
    overflow-wrap:anywhere;margin-top:.05rem;
  }
}

/* R2：专项搜题下拉框长选项不撑高，超长省略号 */
.qz-filters .qz-select{
  min-width:0;height:40px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;
}
@media (max-width:860px){
  .qz-filters .qz-select{height:44px}
}

/* R3：390×844 刷题底栏紧凑排版，「下一题」锚定右下不孤立折行 */
@media (max-width:520px){
  .qz-imm-bar{padding:.45rem .5rem calc(.45rem + env(safe-area-inset-bottom,0px))}
  .qz-imm-bar-in{gap:.32rem .38rem;align-items:center}
  .qz-imm-bar-in > .qz-sp{display:none}
  .qz-imm-bar-in .qz-btn{min-height:44px;padding:0 .7rem;white-space:nowrap}
  .qz-imm-bar-in .qz-self-acts{flex:1 1 auto;min-width:0;gap:.25rem;flex-wrap:nowrap}
  .qz-imm-bar-in .qz-self-btn,.qz-imm-bar-in .qz-learned-btn{min-height:40px;padding:0 .5rem;font-size:var(--qz-fs-1)}
  .qz-imm-bar-in .qz-icon{width:44px;height:44px;min-width:44px}
  .qz-imm-bar-in > .qz-btn.is-primary{margin-left:auto}
  .qz-imm-bar-in .qz-diag-bar-btn,.qz-imm-bar-in .qz-misclick-btn{flex:0 1 auto;padding:0 .55rem;font-size:var(--qz-fs-1)}
  .qz-imm-bar-in .qz-srsbar{width:100%}
}

/* q25：高相似题去重阈值滑块与游客不可用导入选项 */
.qz-sim-th-row{
  display:flex;flex-direction:column;gap:.32rem;
  margin:-.15rem 0 .65rem 1.45rem;padding:.55rem .7rem;border-radius:.65rem;
  border:1px solid var(--border);
  background:color-mix(in srgb,var(--foreground) 3%,transparent);
  transition:opacity .16s ease,border-color .16s ease;
}
html.dark .qz-sim-th-row{
  background:color-mix(in srgb,var(--foreground) 6%,transparent);
}
@media (prefers-color-scheme:dark){
  html:not(.light) .qz-sim-th-row{
    background:color-mix(in srgb,var(--foreground) 6%,transparent);
  }
}
.qz-sim-th-row.is-disabled{opacity:.52}
.qz-sim-th-head{display:flex;align-items:center;justify-content:space-between;gap:.5rem}
.qz-sim-th-label{font-size:var(--qz-fs-1);color:var(--foreground);font-weight:500}
.qz-sim-th-val{font-size:var(--qz-fs-1);font-weight:600;font-variant-numeric:tabular-nums;color:var(--graph-accent)}
.qz-sim-th-range{
  width:100%;margin:0;accent-color:var(--graph-accent);cursor:pointer;min-height:28px;
}
.qz-sim-th-row.is-disabled .qz-sim-th-range{cursor:not-allowed}
.qz-sim-th-hint{font-size:var(--qz-fs-1);line-height:1.45}
.qz-pill.is-guest-disabled{opacity:.55;cursor:not-allowed}
`

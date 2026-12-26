package routers

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
)

// TestWarpFlightAssetShape guards the few properties the transformation checklist names.
//
// It cannot prove the animation looks right — that needs a browser — but it can prove the bundle
// still carries the three camera moves, the train curve that decelerates into the platform, the
// page's API, and the 3D-ready gate with no 2D fallback left behind. The byte budget catches both
// directions: a re-extraction of the wrong script, and the scene code being dropped on the floor.
//
// TestWarpFlightAssetShape 守住改造检查单里可被机械验证的几条。
//
// 它不能证明动画好看——那需要浏览器——但能证明包体仍带着三段运镜、减速进站的列车曲线、
// 页面契约，以及「等 3D 就绪才开计时」的门控且不再残留 2D 兜底。字节预算双向都抓：
// 既抓「抽错了脚本」，也抓「场景代码被丢了」。
func TestWarpFlightAssetShape(t *testing.T) {
	// 100 KB–200 KB：导演（运镜、主题、站牌重绘、3D 就绪门控）约 20 KB，场景代码约 106 KB。
	// 低于 100 KB 说明场景被裁掉了，高于 200 KB 说明又内联了一张贴图或某个库。
	//
	// 100 KB..200 KB: the director (camera, theme, sign repaint, 3D-ready gate) is about 20 KB and
	// the scene code about 106 KB. Below the band the scene has been cut away; above it a texture
	// or a library has been inlined again.
	if n := len(blogWarpFlightJS); n < 100_000 || n > 200_000 {
		t.Fatalf("animation bundle is %d bytes; want 100000..200000 (director + scene code)", n)
	}
	s := string(blogWarpFlightJS)
	if !strings.HasPrefix(s, "(()=>{") {
		t.Error("bundle must start with the IIFE wrapper")
	}
	if !strings.HasSuffix(strings.TrimSpace(s), "})();") {
		t.Error("bundle must end with the IIFE close")
	}
	for _, want := range []string{
		// 页面契约：两枚句柄必须存在，且名字不能变。
		//
		// The page contract: both handles must exist under exactly these names.
		"window.__WFLIGHT = { start: start, skip: skip };",
		"function start(o) {",
		"function skip() {",
		// 3.8 秒，以及三段运镜的分界。
		//
		// 3.8 seconds, and the three camera segments.
		"var FLIGHT_SECONDS = 3.8;",
		"if (u < 0.44) {",
		"} else if (u < 0.74) {",
		// 列车曲线：与站台同一条抛物线减速，u=0.86 触站台时速度归零。
		//
		// The train curve: the same parabola into the platform, with speed reaching zero at 0.86.
		"function trainAt(u) {",
		"Math.pow(1 - p, 1.3)",
		"z: 5.25 - 0.565 * k * k",
		// 运行时与贴图都从 assets 目录取，不再内嵌。
		//
		// Runtime and textures both come from the assets directory — nothing is inlined.
		"three-ocean.min.js",
		"ocean/clouds.webp",
		"ocean/sea.webp",
		"ocean/rays.webp",
		"window.__OCEAN_THREE",
		"function buildScene(T)",
		// 等 3D 场景就绪才开始 3.8 秒计时；加载失败/超时/上下文丢失直接收尾，不画 2D 兜底。
		//
		// Wait for the 3D scene before starting the 3.8s timer; load failure, timeout or a lost
		// context finishes cleanly instead of drawing a 2D fallback.
		"var loadMs = OPT.timeoutMs > 0 ? OPT.timeoutMs : 4000;",
		"if (typeof OPT.onReady === 'function') { OPT.onReady(); }",
		"SCENE.resize(STAGE);",
		"if (gen !== GEN || SKIPPED || DONE) return;",
		"if (DONE || SKIPPED) return;",
		"webglcontextlost",
		// 末段柔和平滑淡出：画面与遮罩底色一起退场，不是黑屏溶解。
		//
		// The tail fade: picture and overlay backdrop leave together, so it is never a black out.
		"function paintFade(u, el) {",
		"FADE_FROM",
		"OV.style.backgroundColor = k > 0.001 ? 'transparent' : ''",
		// 遮罩与跳过。
		//
		// The overlay and the skip path.
		"warp-flight-stage",
		"warp-flight-skip",
		"Escape",
		// 性能优化：HalfFloat 能力检测与兜底、并行贴图加载、着色器预编译、结束释放 FBO。
		//
		// Performance optimizations: HalfFloat capability fallback, parallel texture loading,
		// shader precompile, and FBO release on finish.
		"pickTargetType",
		"EXT_color_buffer_float",
		"EXT_color_buffer_half_float",
		"OES_texture_half_float_linear",
		"OPT.texUrls",
		"OPT.texPromises",
		"OPT.threePromise",
		"RENDERER.compile(WORLD, CAM)",
		"release: function ()",
		"COMPOSER.resize(1, 1, false)",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("bundle missing %q", want)
		}
	}
	for _, forbidden := range []string{
		// 内嵌贴图必须彻底消失：它们现在是独立可缓存的 WebP。
		//
		// Inlined textures must be gone for good: they are separately cacheable WebP now.
		"data:image",
		// 原作的品牌栏、按钮栏、toast 与操作提示一律不许回来——这一幕是纯享画面。
		//
		// The original's brand bar, button bar, toast and hints must never come back: this is a
		// pure-visual scene.
		`getElementById("toast")`,
		`getElementById("world")`,
		"warp-flight-title",
		// 原作的固定日文/英文站名占位字，必须被目标站点名取代。
		//
		// The original's hard-coded Japanese/English station name, replaced by the target name.
		"海の終着駅",
		"OCEAN TERMINUS",
		"う み の",
		"海之终站",
		"潮風",
		"SHIOKAZE",
		// 旧包的自研引擎标记：这一版是 three.js 场景，不该再有这些。
		//
		// Markers of the old hand-written engine: this version is a three.js scene.
		"PointCloud",
		"正在飞往",
		// 2D 兜底已整体移除：等待 3D 就绪、失败/超时直接 finish()，不再画 Canvas2D 列车。
		//
		// The 2D fallback is gone for good: wait for 3D, finish on failure/timeout, never draw
		// the Canvas2D train.
		"render2D",
		"ensureD2",
		"D2X",
		"stars2",
		"STARS2",
		"SCENE_FAILED",
		"var D2",
		// 已移除的 dissolve 死代码：previous 通道、transition 采样与 dissolve 方法。
		//
		// Dead dissolve code removed: previous channel, transition sampling, and dissolve method.
		"dissolve(",
		"texture2D(previous",
		"if(transition>.0)",
	} {
		if strings.Contains(s, forbidden) {
			t.Errorf("bundle still contains removed marker %q", forbidden)
		}
	}
}

// TestWarpFlightSignsFollowTarget pins the mechanism that makes the station name dynamic.
//
// The original demo painted 海の終着駅 into five CanvasTextures once, at build time. Every flight
// now has to repaint them with the name of the site being visited, which needs three things to
// hold: the canvas factory keeps the draw callback, the sign materials are registered as dynamic,
// and start() calls the repaint. Losing any one of them ships a scene that permanently advertises
// a station nobody is travelling to.
//
// TestWarpFlightSignsFollowTarget 钉住「站牌跟着目标站点名走」的机制。
//
// 原作在构建时把「海の終着駅」画进五张 CanvasTexture 就再也不管了。现在每一趟都要把它们重画成
// 目标站点名，这要求三件事同时成立：画布工厂留下绘制回调、站牌材质被登记为动态、start() 真的
// 调了重绘。少了任何一条，上线的场景就会永远挂着一块没人要去的站牌。
func TestWarpFlightSignsFollowTarget(t *testing.T) {
	s := string(blogWarpFlightJS)
	for _, want := range []string{
		// 画布工厂把「画布 + 绘制回调 + 贴图」登记下来，重绘时才能原样再画一遍。
		//
		// The canvas factory records canvas, draw callback and texture, so a repaint can replay it.
		"__texreg.set(gt,{c:W,x:Z,d:L,w:M,h:O,t:gt})",
		"__texreg.set(ht,{c:it,x:qt,d:q,w:C,h:D,t:ht})",
		"function __repaint() {",
		"e.t.needsUpdate = true",
		// 五块要换字的站牌：木屋主牌、站台站名牌、车头终点牌、车侧走向牌、站台五连格。
		//
		// The five boards that carry the name: the hut's main board, the platform name plate, the
		// head destination board, the side board, and the five-panel platform display.
		"__dyn(St.map);__dyn(Y.map);",
		"__dyn(It.map);__dyn(Pt.map);",
		"__dyn(M.map);",
		// 站名与域名由 start() 每趟写入，绘制回调只读这两个变量。
		//
		// start() writes the name and the domain on every flight; the draw callbacks only read them.
		"setName: function (name, domain) {",
		"s.setName(NAME, DOMAIN);",
		"__SN",
		"__SD",
		// 长短不一的站名要自动收字号，不能溢出站牌。
		//
		// Names of any length must shrink to fit rather than overflow the board.
		"function __fit(",
		"ctx.measureText(text).width <= maxW",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("bundle missing %q", want)
		}
	}
}

// TestWarpFlightReplayable guards the "second flight is a black screen" bug.
//
// The bundle keeps one module-level flight state. It used to be reset only by leaving the document,
// because finish() navigated away with location.href — so a second flight in the same document was
// impossible by construction. When the friends page began opening its target in a new tab, the
// source document survived, and a second click hit "if (RUNNING) return" with the overlay already
// shown: black screen, no frames.
//
// Two things have to hold for a replay to work, and this test pins both: start() resets the
// per-flight state instead of returning early, and the scene is built only once (a second build
// would stack another station, train and shader program into the same GL context, and would also
// re-register every sign texture).
//
// TestWarpFlightReplayable 守住「第二趟飞行黑屏」这个缺陷。
//
// 包体里只有一份模块级飞行状态。它过去只靠离开文档来复位，因为 finish() 用 location.href 导航走
// ——所以在同一文档里根本不可能有第二趟。友链改在新标签打开后，源文档留了下来，第二次点击撞上
// "if (RUNNING) return"，而遮罩已经显示：黑屏、一帧都没有。
//
// 要能重播必须成立两件事，这条测试把它们都钉住：start() 复位每趟状态而不是直接返回；
// 场景只构建一次（第二次构建会往同一个 GL 上下文里再叠一份车站、列车与着色器程序，
// 还会把每一块站牌重复登记一遍）。
func TestWarpFlightReplayable(t *testing.T) {
	s := string(blogWarpFlightJS)

	// ① 守卫必须消失：不能因为上一趟还在 RUNNING 就静默返回。
	if strings.Contains(s, "if (RUNNING) return") {
		t.Error("start() 仍在 RUNNING 上直接返回：第二趟会留下一张画不出帧的遮罩")
	}

	// ② 每趟状态必须被显式复位；3D 就绪前 RUNNING 保持 0，就绪后才置 1 并开计时。
	startAt := strings.Index(s, "function start(o) {")
	if startAt < 0 {
		t.Fatal("找不到 start()")
	}
	rest := s[startAt:]
	endAt := strings.Index(rest, "window.__WFLIGHT")
	if endAt < 0 {
		t.Fatal("找不到 start() 的结尾")
	}
	body := rest[:endAt]
	for _, reset := range []string{
		"RUNNING = 0;",
		"SKIPPED = 0;",
		"DONE = 0;",
		"ELAPSED = 0;",
		"LASTT = 0;",
		"CLOCK = 0;",
	} {
		if !strings.Contains(body, reset) {
			t.Errorf("start() 没有复位 %q：第二趟会带着上一趟的状态开始", reset)
		}
	}

	// ③ 代数必须递增：上一趟迟到的场景构建回调不得接管这一趟；跳过也要递增代数。
	if !strings.Contains(body, "GEN++;") {
		t.Error("start() 没有递增 GEN：上一趟迟到的回调会挂到这一趟的画布上")
	}
	for _, guard := range []string{
		"if (gen !== GEN || SKIPPED || DONE) return;",
		"var loadMs = OPT.timeoutMs > 0 ? OPT.timeoutMs : 4000;",
		"if (typeof OPT.onReady === 'function') { OPT.onReady(); }",
		"ELAPSED = 0; LASTT = 0; RUNNING = 1;",
	} {
		if !strings.Contains(body, guard) {
			t.Errorf("start() 缺少 3D 就绪门控/跳过竞态守卫 %q", guard)
		}
	}

	// ④ 场景只构建一次，第二趟复用；跳过在加载期间也必须立即收尾并递增代数。
	ensureAt := strings.Index(s, "function ensureScene(ver) {")
	if ensureAt < 0 {
		t.Fatal("找不到 ensureScene()")
	}
	if !strings.Contains(s[ensureAt:startAt], "if (SCENE) return") {
		t.Error("ensureScene() 没有复用已构建的场景：第二趟会再建一份车站、列车与 GL 上下文")
	}
	skipAt := strings.Index(s, "function skip() {")
	if skipAt < 0 {
		t.Fatal("找不到 skip()")
	}
	skipBody := s[skipAt:startAt]
	for _, want := range []string{
		"if (DONE || SKIPPED) return;",
		"SKIPPED = 1;",
		"GEN++;",
		"finish();",
	} {
		if !strings.Contains(skipBody, want) {
			t.Errorf("skip() 缺少竞态守卫 %q", want)
		}
	}
}

// TestWarpFlightFollowsTheme pins the day/night switch.
//
// The blog has a light and a dark theme; a scene that is always noon looks broken on one of them.
// The theme is read once per flight (not once per page) so a reader who flips the switch on the
// friends page gets the right sky on the very next click.
//
// TestWarpFlightFollowsTheme 钉住明暗切换。
//
// 博客有明暗两套主题；永远正午的场景在其中一套上就是坏的。主题每趟读一次（而不是每页读一次），
// 所以读者在友链页切过主题后，下一次点击就是对的天空。
func TestWarpFlightFollowsTheme(t *testing.T) {
	s := string(blogWarpFlightJS)
	for _, want := range []string{
		"function readTheme(o) {",
		// 三档判定：显式传入 → <html class="dark"> → 没有 light 类时才看系统偏好。
		//
		// Three steps: explicit option, then <html class="dark">, then the system preference —
		// but only when there is no light class.
		"if (o && o.theme === 'dark') return 1;",
		"if (o && o.theme === 'light') return 0;",
		"de.classList.contains('dark')",
		"de.classList.contains('light')",
		"prefers-color-scheme:dark",
		// 每趟重新判定，并写进场景。
		//
		// Re-evaluated per flight and pushed into the scene.
		"NIGHT = readTheme(OPT);",
		"setNight: function (n) {",
		"s.setNight(NIGHT);",
		// 星夜参数：夜空繁星、月光波粼、站台暖灯与车灯点亮。
		//
		// The night parameters: stars, moonlight on the water, warm platform lamps and headlights.
		"PAL_NIGHT",
		"LAMPS[i].intensity = (i === 2 ? 2.56 : 4.98) * night;",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("bundle missing %q", want)
		}
	}
}

// TestWarpFlightRuntimeAsset covers the split runtime.
//
// three.js is 705 KB of the 840 KB this transition can download, so it is its own immutable asset:
// a change to the director must not invalidate it, and a reader who never clicks a card must never
// fetch it. This test pins that it is really the r170 build the scene was extracted from, and that
// it is not inlined back into the director.
//
// TestWarpFlightRuntimeAsset 覆盖拆出来的运行时。
//
// 这段过渡最多下载约 840 KB，其中 705 KB 是 three.js，所以它单独做成 immutable 资产：
// 改导演不该让它失效，从不点卡片的读者也不该抓到它。这条测试钉住它确实是抽出场景时的 r170 构建，
// 并且没有被塞回导演包里。
func TestWarpFlightRuntimeAsset(t *testing.T) {
	// 经 esbuild + three@0.170.0 精确具名导出 tree-shaking 后约 532 KB（原 705 KB）。
	// 低于 300 KB 说明运行时被裁坏，高于 600 KB 说明未 tree-shake。
	//
	// After esbuild + three@0.170.0 named-export tree-shaking it is about 532 KB (was 705 KB).
	// Below 300 KB means the runtime was cut too far; above 600 KB means tree-shaking regressed.
	if n := len(blogThreeOceanJS); n < 300_000 || n > 600_000 {
		t.Fatalf("three runtime is %d bytes; want 300000..600000 (tree-shaken three.js r170)", n)
	}
	s := string(blogThreeOceanJS)
	if !strings.HasPrefix(s, "(()=>{") || !strings.Contains(s, "window.__OCEAN_THREE=") {
		t.Error("runtime must be an IIFE that exposes window.__OCEAN_THREE")
	}
	if !strings.Contains(s, `__rev:"170"`) {
		t.Error("runtime is not the r170 build the scene was extracted from")
	}
	if strings.Contains(string(blogWarpFlightJS), "var Hm=\"170\"") {
		t.Error("three.js is still inlined in the director bundle")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH; skipping runtime symbol coverage check")
	}
	dir := t.TempDir()
	threePath := filepath.Join(dir, "three_ocean.min.js")
	warpPath := filepath.Join(dir, "warp_flight.js")
	if err := os.WriteFile(threePath, blogThreeOceanJS, 0o600); err != nil {
		t.Fatalf("write three runtime: %v", err)
	}
	if err := os.WriteFile(warpPath, blogWarpFlightJS, 0o600); err != nil {
		t.Fatalf("write warp bundle: %v", err)
	}
	harness := `
const fs = require("fs");
const vm = require("vm");
const threeSrc = fs.readFileSync(process.argv[2], "utf8");
const warpSrc = fs.readFileSync(process.argv[3], "utf8");
const sandbox = { window: {}, self: {}, document: { createElementNS: () => ({}) }, console, Math, Float32Array, Uint16Array, Uint32Array, Int32Array, Uint8Array, ArrayBuffer, DataView, Map, Set, Promise, setTimeout, clearTimeout, performance: { now: () => 0 } };
sandbox.window = sandbox; sandbox.self = sandbox;
vm.runInNewContext(threeSrc, sandbox, { filename: "three_ocean.min.js" });
const O = sandbox.window.__OCEAN_THREE;
if (!O || typeof O !== "object") throw new Error("window.__OCEAN_THREE missing");
if (O.__rev !== "170") throw new Error("__rev=" + O.__rev + ", want 170");

const declared = new Set();
for (const m of warpSrc.matchAll(/var\s+([A-Za-z0-9_$]+)\s*=\s*T\.([A-Za-z0-9_$]+)\s*;/g)) {
  if (m[1] !== m[2]) throw new Error("alias mismatch: " + m[0]);
  declared.add(m[1]);
}
const localT = new Set(["uuid", "value"]);
const referenced = new Set();
for (const m of warpSrc.matchAll(/\bT\.([A-Za-z0-9_$]+)/g)) {
  if (!localT.has(m[1])) referenced.add(m[1]);
}
for (const a of referenced) {
  if (!declared.has(a)) throw new Error("undeclared T." + a);
  if (!(a in O)) throw new Error("missing export T." + a);
}
for (const a of declared) {
  if (!(a in O)) throw new Error("declared alias T." + a + " missing from runtime");
}

const expectedTypes = {
  $t: "function", An: "function", Ar: "function", Be: "function", Cr: "function",
  Dr: "function", Ee: "function", Fl: "number", Fr: "function", Hn: "number",
  Ir: "function", Ke: "function", Ki: "function", Le: "function", Ln: "function",
  Ls: "function", Nr: "function", Pr: "function", Qo: "function", Ur: "function",
  Us: "function", Ve: "number", Xt: "function", Ye: "function", _f: "number",
  _n: "function", an: "function", cn: "number", de: "function", dn: "function",
  es: "number", fe: "function", ii: "number", is: "object", ko: "function",
  kr: "function", mi: "function", ni: "number", oi: "object", pi: "function",
  si: "function", sn: "string", un: "function", we: "function", wn: "function",
  wt: "function", ye: "function", yn: "function", yr: "number", z: "function",
  ze: "function", zi: "function", zn: "function", zr: "function", zs: "function"
};
for (const [a, want] of Object.entries(expectedTypes)) {
  if (typeof O[a] !== want) throw new Error("T." + a + " type=" + typeof O[a] + ", want " + want);
}
const constants = { Fl: 2, Hn: 1009, Ve: 2, _f: 35048, cn: 1, es: 1016, ii: 1014, ni: 1000, sn: "srgb", yr: 2 };
for (const [a, want] of Object.entries(constants)) {
  if (O[a] !== want) throw new Error("T." + a + "=" + O[a] + ", want " + want);
}
const isKeys = ["AdditiveBlending","BoxGeometry","BufferGeometry","CanvasTexture","CatmullRomCurve3","CircleGeometry","Color","CylinderGeometry","DoubleSide","Euler","Float32BufferAttribute","FrontSide","Group","Matrix4","Mesh","MeshBasicMaterial","MeshStandardMaterial","Path","PlaneGeometry","Quaternion","SRGBColorSpace","Shape","ShapeGeometry","TorusGeometry","TubeGeometry","Vector3"];
for (const k of isKeys) {
  if (!(k in O.is)) throw new Error("is namespace missing " + k);
}
console.log("SYMBOL COVERAGE OK: " + referenced.size + " referenced / " + declared.size + " declared");
`
	harnessPath := filepath.Join(dir, "check_symbols.js")
	if err := os.WriteFile(harnessPath, []byte(harness), 0o600); err != nil {
		t.Fatalf("write symbol harness: %v", err)
	}
	out, err := exec.Command(node, harnessPath, threePath, warpPath).CombinedOutput()
	if err != nil {
		t.Fatalf("runtime symbol coverage failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "SYMBOL COVERAGE OK") {
		t.Fatalf("runtime symbol coverage did not finish cleanly:\n%s", out)
	}
	t.Logf("runtime symbol coverage:\n%s", out)
}

// TestWarpFlightTextures covers the three extracted textures.
//
// They were base64 blobs inside the original single-file demo, which is why that file was 3.9 MB.
// They are now WebP files served with their own immutable cache: 2.31 MB of payload became 372 KB.
// The test checks the container really is WebP (a mis-named PNG would still decode, but it would
// not get the compression this budget assumes) and that the total stays inside it.
//
// TestWarpFlightTextures 覆盖抽出来的三张贴图。
//
// 它们原本是单文件 demo 里的 base64 内嵌串——那个文件 3.9 MB 就是这么来的。现在它们是各自
// immutable 缓存的 WebP：2.31 MB 的负载变成 372 KB。这条测试检查容器真的是 WebP（一张改了扩展名的
// PNG 照样能解码，但拿不到这个预算所依赖的压缩率），并守住总体积。
func TestWarpFlightTextures(t *testing.T) {
	assets := []struct {
		name string
		body []byte
	}{
		{"ocean_clouds.webp", blogOceanClouds},
		{"ocean_sea.webp", blogOceanSea},
		{"ocean_rays.webp", blogOceanRays},
	}
	total := 0
	for _, a := range assets {
		if len(a.body) < 1024 {
			t.Errorf("%s 只有 %d 字节，贴图没被嵌入", a.name, len(a.body))
		}
		if len(a.body) < 12 || string(a.body[0:4]) != "RIFF" || string(a.body[8:12]) != "WEBP" {
			t.Errorf("%s 不是 WebP 容器", a.name)
		}
		total += len(a.body)
	}
	if total > 500_000 {
		t.Errorf("三张贴图合计 %d 字节，超出 500 KB 预算", total)
	}
}

// TestWarpFlightGzip covers the compressed bodies both JS routes send.
//
// The input never changes, so the gzip pass runs once at startup (BestCompression) instead of once
// per reader. The test checks the ratio is worth having and that the bytes round-trip: a truncated
// gzip body is a bundle that downloads fine and never defines __WFLIGHT.
//
// TestWarpFlightGzip 覆盖两条 JS 路由都会发出的压缩体。
//
// 输入永不变化，所以压缩只在启动时跑一遍（BestCompression），而不是每个读者一遍。这条测试检查
// 压缩率值得这么做，并检查字节能原样还原：一个截断的 gzip 体照样能下载，然后永远不定义 __WFLIGHT。
func TestWarpFlightGzip(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		gz   []byte
	}{
		{"warp-flight.js", blogWarpFlightJS, blogWarpFlightGzip()},
		{"three-ocean.min.js", blogThreeOceanJS, blogThreeOceanGzip()},
	}
	for _, c := range cases {
		if len(c.gz) == 0 {
			t.Fatalf("%s: gzip body is empty", c.name)
		}
		if len(c.gz) >= len(c.raw) {
			t.Errorf("%s: gzip %d >= raw %d", c.name, len(c.gz), len(c.raw))
		}
		if c.name == "three-ocean.min.js" && len(c.gz) > 160_000 {
			t.Errorf("%s: gzip %d exceeds 160 KB tree-shaken budget", c.name, len(c.gz))
		}
		zr, err := gzip.NewReader(bytes.NewReader(c.gz))
		if err != nil {
			t.Fatalf("%s: gzip.NewReader: %v", c.name, err)
		}
		got, err := io.ReadAll(zr)
		if err != nil {
			t.Fatalf("%s: read gzip: %v", c.name, err)
		}
		if !bytes.Equal(got, c.raw) {
			t.Errorf("%s: 解压结果与原文不一致", c.name)
		}
	}
}

// TestWarpFlightServeHeaders pins what the five asset handlers send.
//
// These are the only routes a reader downloads 840 KB from, so their cache headers are the reason
// a second visit costs nothing: a year of freshness is safe only because the URL carries the
// process start time. The gzip branch is checked too — a client that advertises gzip must get the
// compressed body and the matching Content-Encoding, or the browser renders binary garbage.
//
// TestWarpFlightServeHeaders 钉住五个资产处理器发出的头。
//
// 读者那 840 KB 只从这几条路由来，所以它们的缓存头决定了第二次访问为什么零成本：一年的
// freshness 之所以安全，只因为 URL 带着进程启动时刻。gzip 分支同样检查——声明支持 gzip 的客户端
// 必须拿到压缩体与对应的 Content-Encoding，否则浏览器会把二进制当代码渲染。
func TestWarpFlightServeHeaders(t *testing.T) {
	const wantCC = "public, max-age=31536000, immutable"

	c, w := flightTestContext("/blog/assets/warp-flight.js")
	blogServeJSScript(c, blogWarpFlightJS, blogWarpFlightGzip(), blogWarpFlightVer)
	c.Writer.WriteHeaderNow()
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/javascript") {
		t.Errorf("content-type = %q", got)
	}
	if got := w.Header().Get("Cache-Control"); got != wantCC {
		t.Errorf("cache-control = %q, want %q", got, wantCC)
	}
	if got := w.Header().Get("Vary"); got != "Accept-Encoding" {
		t.Errorf("vary = %q", got)
	}
	if got := w.Header().Get("ETag"); got != `"`+blogWarpFlightVer+`"` {
		t.Errorf("etag = %q, want %q", got, `"`+blogWarpFlightVer+`"`)
	}
	if !bytes.Equal(w.Body.Bytes(), blogWarpFlightJS) {
		t.Error("无 gzip 时应原样下发")
	}

	// If-None-Match 命中应返回 304 且无正文。
	c, w = flightTestContext("/blog/assets/warp-flight.js")
	c.Request.Header.Set("If-None-Match", `"`+blogWarpFlightVer+`"`)
	blogServeJSScript(c, blogWarpFlightJS, blogWarpFlightGzip(), blogWarpFlightVer)
	c.Writer.WriteHeaderNow()
	if w.Code != http.StatusNotModified {
		t.Fatalf("304 status = %d, want 304", w.Code)
	}
	if w.Body.Len() != 0 {
		t.Errorf("304 body len = %d, want 0", w.Body.Len())
	}

	// HEAD 应返回 200、无正文，并带 Content-Length 与 ETag。
	c, w = flightTestContext("/blog/assets/warp-flight.js")
	c.Request.Method = http.MethodHead
	blogServeJSScript(c, blogWarpFlightJS, blogWarpFlightGzip(), blogWarpFlightVer)
	c.Writer.WriteHeaderNow()
	if w.Code != http.StatusOK {
		t.Fatalf("HEAD status = %d, want 200", w.Code)
	}
	if w.Body.Len() != 0 {
		t.Errorf("HEAD body len = %d, want 0", w.Body.Len())
	}
	if got := w.Header().Get("Content-Length"); got == "" {
		t.Error("HEAD missing Content-Length")
	}

	c, w = flightTestContext("/blog/assets/three-ocean.min.js")
	c.Request.Header.Set("Accept-Encoding", "gzip, deflate")
	blogServeJSScript(c, blogThreeOceanJS, blogThreeOceanGzip(), blogThreeOceanVer)
	c.Writer.WriteHeaderNow()
	if got := w.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("content-encoding = %q, want gzip", got)
	}
	if got := w.Header().Get("ETag"); got != `"`+blogThreeOceanVer+`-gzip"` {
		t.Errorf("gzip etag = %q, want %q", got, `"`+blogThreeOceanVer+`-gzip"`)
	}
	if !bytes.Equal(w.Body.Bytes(), blogThreeOceanGzip()) {
		t.Error("gzip 分支应下发压缩体")
	}

	// gzip 变体的 If-None-Match 也应返回 304。
	c, w = flightTestContext("/blog/assets/three-ocean.min.js")
	c.Request.Header.Set("Accept-Encoding", "gzip")
	c.Request.Header.Set("If-None-Match", `W/"`+blogThreeOceanVer+`-gzip"`)
	blogServeJSScript(c, blogThreeOceanJS, blogThreeOceanGzip(), blogThreeOceanVer)
	c.Writer.WriteHeaderNow()
	if w.Code != http.StatusNotModified {
		t.Fatalf("gzip 304 status = %d, want 304", w.Code)
	}

	for _, asset := range []struct {
		path string
		body []byte
		ver  string
	}{
		{blogOceanCloudsURL, blogOceanClouds, blogOceanCloudsVer},
		{blogOceanSeaURL, blogOceanSea, blogOceanSeaVer},
		{blogOceanRaysURL, blogOceanRays, blogOceanRaysVer},
	} {
		c, w = flightTestContext(asset.path)
		blogServeWebP(c, asset.body, asset.ver)
		c.Writer.WriteHeaderNow()
		if w.Code != http.StatusOK {
			t.Errorf("%s: status = %d", asset.path, w.Code)
		}
		if got := w.Header().Get("Content-Type"); got != "image/webp" {
			t.Errorf("%s: content-type = %q", asset.path, got)
		}
		if got := w.Header().Get("Cache-Control"); got != wantCC {
			t.Errorf("%s: cache-control = %q, want %q", asset.path, got, wantCC)
		}
		if got := w.Header().Get("ETag"); got != `"`+asset.ver+`"` {
			t.Errorf("%s: etag = %q, want %q", asset.path, got, `"`+asset.ver+`"`)
		}
		if w.Header().Get("Content-Encoding") != "" {
			t.Errorf("%s: WebP 不该再压一次", asset.path)
		}
		if !bytes.Equal(w.Body.Bytes(), asset.body) {
			t.Errorf("%s: body 不匹配", asset.path)
		}

		c, w = flightTestContext(asset.path)
		c.Request.Header.Set("If-None-Match", `"`+asset.ver+`"`)
		blogServeWebP(c, asset.body, asset.ver)
		c.Writer.WriteHeaderNow()
		if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
			t.Errorf("%s: 304 status=%d body=%d", asset.path, w.Code, w.Body.Len())
		}

		c, w = flightTestContext(asset.path)
		c.Request.Method = http.MethodHead
		blogServeWebP(c, asset.body, asset.ver)
		c.Writer.WriteHeaderNow()
		if w.Code != http.StatusOK || w.Body.Len() != 0 {
			t.Errorf("%s: HEAD status=%d body=%d", asset.path, w.Code, w.Body.Len())
		}
	}
}

// TestWarpFlightJSSyntax runs the served bundles through node's parser.
//
// Both are //go:embed byte slices, so neither the Go compiler nor the browser sees them at build
// time: a stray brace ships a bundle that downloads fine and never defines __WFLIGHT, and the page
// falls back to a plain jump with no error anywhere. node --check is the only gate.
//
// TestWarpFlightJSSyntax 让 node 的解析器过一遍实际下发的两个包。
//
// 两者都是 //go:embed 的字节切片，Go 编译器与浏览器在构建期都不会看它们：一个多余的括号照样能
// 编译、能下载，然后永远不定义 __WFLIGHT，页面静默退回直接跳转。node --check 是唯一一道关。
func TestWarpFlightJSSyntax(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH; skipping the syntax check of the animation bundles")
	}
	for _, bundle := range []struct {
		name string
		body []byte
	}{
		{"warp_flight.js", blogWarpFlightJS},
		{"three_ocean.min.js", blogThreeOceanJS},
	} {
		file := filepath.Join(t.TempDir(), bundle.name)
		if err := os.WriteFile(file, bundle.body, 0o600); err != nil {
			t.Fatalf("write %s: %v", bundle.name, err)
		}
		if out, err := exec.Command(node, "--check", file).CombinedOutput(); err != nil {
			t.Fatalf("%s does not parse: %v\n%s", bundle.name, err, out)
		}
	}
}

// TestWarpFlightCameraAndAnchor pins the anchor lookup, constant-height camera curve,
// steady stop dwell, and versioned texture URLs.
//
// TestWarpFlightCameraAndAnchor 钉住站牌锚点计算、恒定高度镜头曲线、末段稳态停留与贴图版本参数。
func TestWarpFlightCameraAndAnchor(t *testing.T) {
	s := string(blogWarpFlightJS)
	for _, want := range []string{
		"root.updateMatrixWorld(true);",
		"pos.getZ(i) <= 0",
		"applyMatrix4(o.matrixWorld)",
		"|| { x: -3.071, y: 2.612, z: 8.069 };",
		"var CAM_Y = 2.05;",
		"var CAM_STOP = [ANCHOR.x + 6.5, CAM_Y, ANCHOR.z + 7.5];",
		"var settle = [ANCHOR.x, ANCHOR.y, ANCHOR.z];",
		"var m = softer((u - 0.74) / 0.04);",
		"var assetVer = OPT && OPT.assetVer;",
		"String(assetVer) !== 'undefined'",
		"?v=' + encodeURIComponent(String(assetVer))",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("bundle missing %q", want)
		}
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH; skipping dynamic camera/anchor verification")
	}

	dir := t.TempDir()
	bundlePath := filepath.Join(dir, "warp_flight.js")
	if err := os.WriteFile(bundlePath, blogWarpFlightJS, 0o600); err != nil {
		t.Fatalf("write bundle: %v", err)
	}

	harness := `
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
function grab(name, startPat, endPat) {
  const i = src.indexOf(startPat);
  if (i < 0) throw new Error("missing " + name + " start");
  const j = src.indexOf(endPat, i);
  if (j < 0) throw new Error("missing " + name + " end");
  return src.slice(i, j + endPat.length);
}
const clampSrc = grab("clamp", "var clamp =", "};\n");
const lerpSrc = grab("lerp", "var lerp =", "};\n");
const smoothSrc = grab("smooth", "var smooth =", "};\n");
const softerSrc = grab("softer", "var softer =", "};\n");
const trainAtSrc = grab("trainAt", "function trainAt(u) {", "\n}");
const anchorOfSrc = grab("anchorOf", "function anchorOf(root, mat) {", "\n  }");
const camConstSrc = grab("camConsts", "var CAM_Y =", "var CAM_STOP = [ANCHOR.x + 6.5, CAM_Y, ANCHOR.z + 7.5];");
const camAtSrc = grab("camAt", "function camAt(u, trainZ) {", "\n  }");
const assetSrc = grab("assetUrls", "var assetVer = OPT && OPT.assetVer;", "Dm = TEX_RAYS + assetQs;");

// 1) 实算 ANCHOR：模拟 Fm() 合并到 anchorMat 的 3 块站牌（前排 z=8.069 + 后两块 -13.54 / -23.114）
function makeBoardVerts(M, O, L) {
  const verts = [];
  const hw = 2.513 / 2, hh = 0.882 / 2;
  const base = [[-hw, -hh], [hw, -hh], [hw, hh], [-hw, hh]];
  for (const W of [0, Math.PI]) {
    for (const [bx, by] of base) {
      const x1 = bx * Math.cos(W) + 0.093 * Math.sin(W);
      const y1 = 2.612 + by;
      const z1 = -bx * Math.sin(W) + 0.093 * Math.cos(W);
      verts.push(
        M + x1 * Math.cos(L) + z1 * Math.sin(L),
        y1,
        O - x1 * Math.sin(L) + z1 * Math.cos(L)
      );
    }
  }
  return verts;
}
const allVerts = [
  ...makeBoardVerts(-3.071, 8.069, 1.133),
  ...makeBoardVerts(-4.529, -13.54, Math.PI / 2),
  ...makeBoardVerts(-5.79, -23.114, Math.PI / 2),
];
class Vec3 {
  constructor(x = 0, y = 0, z = 0) { this.x = x; this.y = y; this.z = z; }
  fromBufferAttribute(pos, i) { this.x = pos.arr[i * 3]; this.y = pos.arr[i * 3 + 1]; this.z = pos.arr[i * 3 + 2]; return this; }
  applyMatrix4(m) { return this; }
}
const posAttr = { count: allVerts.length / 3, arr: allVerts, getZ(i) { return this.arr[i * 3 + 2]; } };
const mesh = { isMesh: true, material: "Y", geometry: { attributes: { position: posAttr } }, matrixWorld: {} };
const otherMesh = { isMesh: true, material: "other", geometry: { attributes: { position: posAttr } }, matrixWorld: {} };
const group = { updateMatrixWorld(t) {}, traverse(cb) { cb(otherMesh); cb(mesh); } };

const run = new Function("z", "group",
  clampSrc + "\n" +
  lerpSrc + "\n" +
  smoothSrc + "\n" +
  softerSrc + "\n" +
  trainAtSrc + "\n" +
  anchorOfSrc + "\n" +
  "const computedAnchor = anchorOf(group, \"Y\");\n" +
  "const ANCHOR = computedAnchor || { x: -3.071, y: 2.612, z: 8.069 };\n" +
  camConstSrc + "\n" +
  camAtSrc + "\n" +
  "return { computedAnchor, ANCHOR, CAM_Y, CAM_K0, CAM_K1, CAM_STOP, trainAt, camAt };"
);
const res = run(Vec3, group);
console.log("computedAnchor:", JSON.stringify(res.computedAnchor));
console.log("ANCHOR:", JSON.stringify(res.ANCHOR));
console.log("CAM_Y:", res.CAM_Y);
console.log("CAM_K0:", JSON.stringify(res.CAM_K0));
console.log("CAM_K1:", JSON.stringify(res.CAM_K1));
console.log("CAM_STOP:", JSON.stringify(res.CAM_STOP));
if (!res.computedAnchor ||
    Math.abs(res.computedAnchor.x - (-3.071)) > 1e-6 ||
    Math.abs(res.computedAnchor.y - 2.612) > 1e-6 ||
    Math.abs(res.computedAnchor.z - 8.069) > 1e-6) {
  throw new Error("anchorOf mismatch: " + JSON.stringify(res.computedAnchor));
}

// 2) 采样表与断言
const us = [0, 0.25, 0.439, 0.441, 0.60, 0.739, 0.741, 0.80, 0.86, 0.90, 1.00];
const samples = {};
console.log("\nu     | trainZ    | cam.x   cam.y   cam.z   | look.x  look.y  look.z  | fov");
for (const u of us) {
  const tz = res.trainAt(u).z;
  const c = res.camAt(u, tz);
  samples[u] = { c, tz };
  console.log(u.toFixed(3).padEnd(5) + " | " + tz.toFixed(3).padStart(8) + "  | " +
    c[0].toFixed(3).padStart(7) + " " + c[1].toFixed(3).padStart(7) + " " + c[2].toFixed(3).padStart(7) + " | " +
    c[3].toFixed(3).padStart(7) + " " + c[4].toFixed(3).padStart(7) + " " + c[5].toFixed(3).padStart(7) + " | " + c[6].toFixed(2));
}
const dist3 = (a, b) => Math.hypot(a[0] - b[0], a[1] - b[1], a[2] - b[2]);
const distLook = (a, b) => Math.hypot(a[3] - b[3], a[4] - b[4], a[5] - b[5]);

// 恒定高度
const ys = us.map(u => samples[u].c[1]);
const yMin = Math.min(...ys), yMax = Math.max(...ys);
if (yMax - yMin > 1e-9) throw new Error("camera height not constant: " + yMin + ".." + yMax);
for (const u of [0.74, 0.741, 0.80, 0.86, 0.90, 1.00]) {
  const c = res.camAt(u, res.trainAt(u).z);
  if (c[1] !== res.CAM_Y) throw new Error("tail height not exact at u=" + u);
  if (dist3(c, res.CAM_STOP) > 1e-12) throw new Error("camera moved in tail at u=" + u);
}
for (const u of [0.78, 0.80, 0.86, 0.90, 1.00]) {
  const c = res.camAt(u, res.trainAt(u).z);
  const d = Math.hypot(c[3] - res.ANCHOR.x, c[4] - res.ANCHOR.y, c[5] - res.ANCHOR.z);
  if (d > 1e-9) throw new Error("lookAt not locked on ANCHOR at u=" + u + " d=" + d);
}
// C0 连续性
const dp44 = dist3(samples[0.439].c, samples[0.441].c);
const rel44a = [samples[0.439].c[3], samples[0.439].c[4], samples[0.439].c[5] - samples[0.439].tz];
const rel44b = [samples[0.441].c[3], samples[0.441].c[4], samples[0.441].c[5] - samples[0.441].tz];
const dRel44 = dist3(rel44a, rel44b);
const tight44a = res.camAt(0.4399, res.trainAt(0.4399).z);
const tight44b = res.camAt(0.4401, res.trainAt(0.4401).z);
const dLook44Tight = distLook(tight44a, tight44b);
const dp74 = dist3(samples[0.739].c, samples[0.741].c);
const dLook74 = distLook(samples[0.739].c, samples[0.741].c);
console.log("C0 0.44: dPos=" + dp44.toFixed(6) + " dLookRelTrain=" + dRel44.toFixed(6) + " dLookTight=" + dLook44Tight.toFixed(6));
console.log("C0 0.74: dPos=" + dp74.toFixed(6) + " dLook=" + dLook74.toFixed(6));
if (dp44 >= 0.05 || dRel44 >= 0.05 || dLook44Tight >= 0.05) throw new Error("C0 discontinuity at 0.44");
if (dp74 >= 0.05 || dLook74 >= 0.05) throw new Error("C0 discontinuity at 0.74");

// 3) 贴图版本参数一致性
function evalAssetUrl(opt) {
  const fn = new Function("OPT", "TEX_CLOUDS", "TEX_SEA", "TEX_RAYS",
    "let Um, Pm, Dm;\n" + assetSrc + "\nreturn { Um, Pm, Dm };"
  );
  return fn(opt, "/blog/assets/ocean/clouds.webp", "/blog/assets/ocean/sea.webp", "/blog/assets/ocean/rays.webp");
}
const withVer = evalAssetUrl({ assetVer: "v 1&2" });
if (withVer.Um !== "/blog/assets/ocean/clouds.webp?v=v%201%262" ||
    withVer.Pm !== "/blog/assets/ocean/sea.webp?v=v%201%262" ||
    withVer.Dm !== "/blog/assets/ocean/rays.webp?v=v%201%262") {
  throw new Error("asset URL version mismatch: " + JSON.stringify(withVer));
}
for (const opt of [{}, { assetVer: "" }, { assetVer: "undefined" }, { assetVer: undefined }, { assetVer: null }]) {
  const noVer = evalAssetUrl(opt);
  if (noVer.Um !== "/blog/assets/ocean/clouds.webp" ||
      noVer.Pm !== "/blog/assets/ocean/sea.webp" ||
      noVer.Dm !== "/blog/assets/ocean/rays.webp") {
    throw new Error("asset URL should not append ?v= for " + JSON.stringify(opt) + ": " + JSON.stringify(noVer));
  }
}
console.log("ALL CHECKS PASSED");
`
	harnessPath := filepath.Join(dir, "verify.js")
	if err := os.WriteFile(harnessPath, []byte(harness), 0o600); err != nil {
		t.Fatalf("write harness: %v", err)
	}
	out, err := exec.Command(node, harnessPath, bundlePath).CombinedOutput()
	if err != nil {
		t.Fatalf("camera/anchor verification failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "ALL CHECKS PASSED") {
		t.Fatalf("camera/anchor verification did not finish cleanly:\n%s", out)
	}
	t.Logf("camera/anchor verification output:\n%s", out)
}

// Unlike ask/react there is no local baseline script, so the bucket applies to every address —
// which is also what lets the operator reproduce the 429 with three curls.
//
// TestBlogGuardFriendApply 验证每小时三次的规则，以及回环不豁免。
//
// 与提问/表态不同，本地没有基线脚本，因此桶对所有地址生效——这也让运维者能用三次 curl 复现 429。
func TestBlogGuardFriendApply(t *testing.T) {
	g := newBlogGuard()
	now := time.Unix(1_700_000_000, 0)
	g.resetForTest(func() time.Time { return now })

	const ip = "198.51.100.60"
	for i := 1; i <= blogFriendApplyBurst; i++ {
		if !g.allowFriendApply(ip) {
			t.Fatalf("第 %d 次申请应放行（burst=%d）", i, blogFriendApplyBurst)
		}
	}
	if g.allowFriendApply(ip) {
		t.Fatal("burst 用尽后的第四次申请应被拒")
	}

	// One token every twenty minutes at 3/hour.
	// 3 次/小时意味着每二十分钟回填一个令牌。
	now = now.Add(20 * time.Minute)
	if !g.allowFriendApply(ip) {
		t.Fatal("二十分钟后应回填一个令牌")
	}
	if g.allowFriendApply(ip) {
		t.Fatal("回填的令牌已被用掉，紧接着的申请应被拒")
	}

	// Another address is another bucket.
	// 另一个地址是另一个桶。
	if !g.allowFriendApply("198.51.100.61") {
		t.Fatal("另一地址不应受此桶影响")
	}

	// Loopback is NOT exempt, so the operator can see the limit locally.
	// 回环不豁免，使运维者能在本地看到限制。
	for i := 1; i <= blogFriendApplyBurst; i++ {
		if !g.allowFriendApply("127.0.0.1") {
			t.Fatalf("回环第 %d 次应放行", i)
		}
	}
	if g.allowFriendApply("127.0.0.1") {
		t.Fatal("回环地址用尽额度后也应被拒")
	}
}

// flightTestContext builds a gin context for the flight asset handlers.
// flightTestContext 构造飞行资产处理器的 gin 上下文。
func flightTestContext(target string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, target, nil)
	return c, w
}

// TestBlogFlightRoutesServeAssetsAndDropAvatarProxy pins the public surface of the flight routes:
// the five assets are mounted behind the blog switch, and the retired /blog/fly/avatar proxy is
// gone (404) rather than left dangling.
//
// TestBlogFlightRoutesServeAssetsAndDropAvatarProxy 钉住飞行路由的公开面：
// 五个资产挂在博客开关之后，而废弃的 /blog/fly/avatar 代理已彻底移除（404），不再残留。
func TestBlogFlightRoutesServeAssetsAndDropAvatarProxy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	container := app.NewTestApp(&app.Services{})
	on := true
	container.Config().Blog.Enabled = &on

	r := gin.New()
	registerBlogFlightRoutes(&r.RouterGroup, container)

	for _, path := range []string{
		blogWarpFlightURL,
		blogThreeOceanURL,
		blogOceanCloudsURL,
		blogOceanSeaURL,
		blogOceanRaysURL,
	} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("%s: GET status = %d, want 200", path, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
			t.Errorf("%s: cache-control = %q", path, got)
		}
		etag := rec.Header().Get("ETag")
		if etag == "" {
			t.Errorf("%s: missing ETag", path)
			continue
		}

		// HEAD 支持：200、无正文、带 ETag。
		head := httptest.NewRecorder()
		r.ServeHTTP(head, httptest.NewRequest(http.MethodHead, path, nil))
		if head.Code != http.StatusOK {
			t.Errorf("%s: HEAD status = %d, want 200", path, head.Code)
		}
		if head.Body.Len() != 0 {
			t.Errorf("%s: HEAD body len = %d, want 0", path, head.Body.Len())
		}
		if head.Header().Get("ETag") == "" {
			t.Errorf("%s: HEAD missing ETag", path)
		}

		// If-None-Match 命中：304。
		nmReq := httptest.NewRequest(http.MethodGet, path, nil)
		nmReq.Header.Set("If-None-Match", etag)
		nm := httptest.NewRecorder()
		r.ServeHTTP(nm, nmReq)
		if nm.Code != http.StatusNotModified {
			t.Errorf("%s: If-None-Match status = %d, want 304", path, nm.Code)
		}
	}

	for _, target := range []string{
		"/blog/fly/avatar",
		"/blog/fly/avatar?u=https%3A%2F%2Fexample.com%2Fa.png",
	} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404 (avatar proxy must stay removed)", target, rec.Code)
		}
	}
}

// TestBlogFlightAssetContentHashes pins the startup SHA-256 short hashes used as immutable URL
// versions and ETags for all five animation assets.
//
// TestBlogFlightAssetContentHashes 钉住五份动画资产的启动时 SHA-256 短哈希版本号与 ETag。
func TestBlogFlightAssetContentHashes(t *testing.T) {
	cases := []struct {
		name string
		body []byte
		ver  string
	}{
		{"warp-flight.js", blogWarpFlightJS, blogWarpFlightVer},
		{"three-ocean.min.js", blogThreeOceanJS, blogThreeOceanVer},
		{"ocean_clouds.webp", blogOceanClouds, blogOceanCloudsVer},
		{"ocean_sea.webp", blogOceanSea, blogOceanSeaVer},
		{"ocean_rays.webp", blogOceanRays, blogOceanRaysVer},
	}
	for _, c := range cases {
		if len(c.ver) != 10 {
			t.Errorf("%s: version %q length = %d, want 10", c.name, c.ver, len(c.ver))
		}
		for i := 0; i < len(c.ver); i++ {
			ch := c.ver[i]
			if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
				t.Errorf("%s: version %q is not lowercase hex", c.name, c.ver)
				break
			}
		}
		if got := blogAssetHash(c.body); got != c.ver {
			t.Errorf("%s: version = %q, want %q", c.name, c.ver, got)
		}
	}
	if blogAssetETag(blogWarpFlightVer) == blogAssetGzipETag(blogWarpFlightVer) {
		t.Error("identity and gzip ETags must differ")
	}
}

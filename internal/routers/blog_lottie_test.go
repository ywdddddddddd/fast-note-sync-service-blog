package routers

import (
	"strings"
	"testing"
)

// TestLottiePlayerWaitsForIdle pins the timing decision the owner made: the player is decoration,
// so it is not requested while the page is still loading — but it is still requested, when the
// reader reaches for a control or when the load event never comes.
//
// TestLottiePlayerWaitsForIdle 固定站主定下的时机决定：播放器是装饰，
// 所以页面还在加载时不请求它——但它仍然会被请求：读者碰到控件时，或者 load 事件迟迟不来时。
func TestLottiePlayerWaitsForIdle(t *testing.T) {
	js := blogThemeLottieJS

	if n := strings.Count(js, "document.createElement('script')"); n != 1 {
		t.Fatalf("the player is appended in %d places, want exactly one (fetchPlayer)", n)
	}

	for _, needed := range []string{
		// after load, when idle; a 2 s timer where requestIdleCallback does not exist
		"window.addEventListener('load', go, { once: true })",
		"window.requestIdleCallback(fetchPlayer, { timeout: 4000 })",
		"window.setTimeout(fetchPlayer, 2000)",
		// the backstop for a page whose load event is held up
		"window.setTimeout(fetchPlayer, 15000)",
		// only a page with something to animate asks at all
		"if (queue.length) { idleLoad(); }",
		// an early press on either control
		"t.closest('#fns-theme') || t.closest('.dock-orb')",
	} {
		if !strings.Contains(js, needed) {
			t.Errorf("loader is missing %q", needed)
		}
	}

	// Registering a customer must not start the download: bootTheme and bootOrb run while the
	// page is still assembling.
	//
	// 登记一个使用者不得开始下载：bootTheme 与 bootOrb 运行时页面还在装配。
	i := strings.Index(js, "function withPlayer(cb) {")
	if i < 0 {
		t.Fatal("withPlayer not found")
	}
	j := strings.Index(js[i:], "\n  }\n")
	if j < 0 {
		t.Fatal("end of withPlayer not found")
	}
	body := js[i : i+j]
	if strings.Contains(body, "fetchPlayer()") || strings.Contains(body, "appendChild") {
		t.Errorf("withPlayer starts the download itself:\n%s", body)
	}

	// The theme button's click listener exists before the player does, so a press that lands
	// while the file is still arriving is not lost.
	//
	// 主题按钮的点击监听在播放器之前就存在，因此文件还在路上时按下的那一下不会丢。
	click := strings.Index(js, "btn.addEventListener('click', function () {")
	ready := strings.Index(js, "withPlayer(function (ok) {")
	if click < 0 || ready < 0 || click > ready {
		t.Errorf("the theme button's click listener must be attached before withPlayer (click at %d, withPlayer at %d)", click, ready)
	}
	if !strings.Contains(js, "if (!still && Date.now() - pressedAt < 900) { cur.goToAndPlay(0, true); }") {
		t.Error("a press made before the player arrived is never played")
	}
}

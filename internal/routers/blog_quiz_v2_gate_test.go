package routers

import (
	"net/http"
	"strings"
	"testing"
)

// TestBlogStudyGateMobilePasteMarkup verifies that the unlock page renders a paste-friendly
// text input and one-click paste button instead of a password field that mobile browsers or
// password managers hijack.
//
// TestBlogStudyGateMobilePasteMarkup 校验口令解锁页渲染支持粘贴的文本输入框与一键粘贴按钮，
// 不再使用容易被移动端浏览器或密码管理器劫持的密码框属性。
func TestBlogStudyGateMobilePasteMarkup(t *testing.T) {
	r, _ := newQuizTestEngine(t, []string{quizTestPassphrase})

	for _, path := range []string{"/blog/quiz", "/blog/shelf"} {
		rec := quizDo(r, http.MethodGet, path, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", path, rec.Code)
		}
		body := rec.Body.String()

		for _, want := range []string{
			`class="gate-input-row"`,
			`id="sg-pass"`,
			`type="text"`,
			`autocomplete="off"`,
			`autocapitalize="none"`,
			`autocorrect="off"`,
			`inputmode="text"`,
			`placeholder="输入或粘贴学习口令"`,
			`id="sg-paste"`,
			`cleanPass`,
			`请长按上方输入框选择粘贴`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("GET %s HTML missing %q", path, want)
			}
		}

		for _, banned := range []string{
			`type="password"`,
			`autocomplete="current-password"`,
		} {
			if strings.Contains(body, banned) {
				t.Errorf("GET %s HTML still contains banned attribute %q", path, banned)
			}
		}
	}
}

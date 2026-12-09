package app

import (
	"strings"
	"testing"
	"time"
)

// TestStableBlogFileTokenRoundTrip pins the one property the whole body-image design rests on:
// the token survives a restart, a cache flush and a year of wall-clock time unchanged.
//
// 往返测试钉住整个正文图片设计所依赖的那一个性质：令牌经过重启、缓存清空与一年的实际时间，
// 仍然逐字节不变。
func TestStableBlogFileTokenRoundTrip(t *testing.T) {
	secret := BlogFileTokenSecret("share-secret")
	token := GenerateStableBlogFileToken(42, 7, 3388, secret)

	if !strings.HasPrefix(token, "bf1.") {
		t.Fatalf("token must carry the bf1 prefix, got %q", token)
	}

	sid, uid, fileID, ok := ParseStableBlogFileToken(token, secret)
	if !ok {
		t.Fatalf("a freshly minted token must verify: %q", token)
	}
	if sid != 42 || uid != 7 || fileID != 3388 {
		t.Fatalf("ids did not round-trip: sid=%d uid=%d file=%d", sid, uid, fileID)
	}
}

// TestStableBlogFileTokenIsTimeIndependent is the regression test for the bug this token exists to
// avoid: an expiring token baked into a page that is cached for a year.
//
// It mints the token, waits, and re-mints it. The two must be identical — if a timestamp ever
// creeps back into the payload, this fails.
//
// TestStableBlogFileTokenIsTimeIndependent 是「把会过期的令牌写进缓存一年的页面」这个 bug 的回归测试。
//
// 它签发令牌、等待、再签发一次。两者必须完全相同——一旦时间戳重新混进载荷，这个测试就会失败。
func TestStableBlogFileTokenIsTimeIndependent(t *testing.T) {
	secret := BlogFileTokenSecret("share-secret")
	first := GenerateStableBlogFileToken(1, 2, 3, secret)
	time.Sleep(20 * time.Millisecond)
	second := GenerateStableBlogFileToken(1, 2, 3, secret)

	if first != second {
		t.Fatalf("token must not depend on the clock:\n  %q\n  %q", first, second)
	}
}

// TestStableBlogFileTokenRejects covers every way a token can be wrong. Each of these is a
// different attack or accident, so each gets its own case rather than one "invalid" bucket.
//
// TestStableBlogFileTokenRejects 覆盖令牌可能出错的每一种方式。每一种都是不同的攻击或事故，
// 因此各有独立用例，而不是笼统归为「无效」。
func TestStableBlogFileTokenRejects(t *testing.T) {
	secret := BlogFileTokenSecret("share-secret")
	good := GenerateStableBlogFileToken(42, 7, 3388, secret)
	parts := strings.Split(good, ".")

	cases := []struct {
		name  string
		token string
	}{
		{"empty", ""},
		{"not a token", "not-a-token"},
		{"wrong prefix", "bf2." + strings.Join(parts[1:], ".")},
		{"missing signature", strings.Join(parts[:4], ".")},
		{"extra field", good + ".extra"},
		// A token for a different file must not verify against this file's payload.
		{"swapped file id", strings.Join([]string{parts[0], parts[1], parts[2], "9999", parts[4]}, ".")},
		{"swapped sid", strings.Join([]string{parts[0], "43", parts[2], parts[3], parts[4]}, ".")},
		{"swapped uid", strings.Join([]string{parts[0], parts[1], "8", parts[3], parts[4]}, ".")},
		{"tampered signature", good[:len(good)-1] + "A"},
		{"zero sid", "bf1.0.7.3388." + parts[4]},
		{"negative file id", "bf1.42.7.-1." + parts[4]},
		{"non-numeric", "bf1.42.seven.3388." + parts[4]},
		{"overlong", "bf1." + strings.Repeat("9", 200)},
	}

	for _, tc := range cases {
		if _, _, _, ok := ParseStableBlogFileToken(tc.token, secret); ok {
			t.Errorf("%s: expected rejection, token verified: %q", tc.name, tc.token)
		}
	}
}

// TestStableBlogFileTokenRejectsAnotherSecret is the property that makes the token a credential
// rather than an encoding: without the deployment's key it cannot be forged.
//
// TestStableBlogFileTokenRejectsAnotherSecret 是让令牌成为凭据而不是编码的那个性质：
// 没有部署的密钥就无法伪造。
func TestStableBlogFileTokenRejectsAnotherSecret(t *testing.T) {
	minted := GenerateStableBlogFileToken(42, 7, 3388, BlogFileTokenSecret("real-secret"))
	if _, _, _, ok := ParseStableBlogFileToken(minted, BlogFileTokenSecret("other-secret")); ok {
		t.Fatal("a token signed with one secret must not verify under another")
	}
}

// TestBlogFileTokenSecretDefaults pins the empty-key behaviour: a deployment that never configured
// a share key still gets a working blog, and rotating the key rotates the tokens.
//
// TestBlogFileTokenSecretDefaults 钉住空密钥行为：从未配置分享密钥的部署仍然有一个可用的博客，
// 而轮换密钥会轮换令牌。
func TestBlogFileTokenSecretDefaults(t *testing.T) {
	if BlogFileTokenSecret("") == "" {
		t.Fatal("an empty share key must still derive a usable secret")
	}
	if BlogFileTokenSecret("a") == BlogFileTokenSecret("b") {
		t.Fatal("different share keys must derive different secrets")
	}
}

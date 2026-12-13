package config

import (
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestBlogQuizConfigPassphraseMerge pins the merge rules the gate depends on: the single
// passphrase comes first (it is the cookie signing key when no share-token key is set), order
// is preserved, whitespace is trimmed, empties are dropped and duplicates appear once.
//
// TestBlogQuizConfigPassphraseMerge 固定入口依赖的合并规则：单口令排在最前（未设置 share-token
// key 时它就是 Cookie 签名密钥），顺序保留、去空白、丢空串、重复只出现一次。
func TestBlogQuizConfigPassphraseMerge(t *testing.T) {
	var c BlogConfig
	raw := "quiz-passphrase: \"  first  \"\nquiz-passphrases:\n  - second\n  - \"  \"\n  - first\n  - third\n"
	if err := yaml.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	got := c.AllQuizPassphrases()
	want := []string{"first", "second", "third"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AllQuizPassphrases = %#v, want %#v", got, want)
	}
}

// TestBlogQuizConfigPassphraseEmpty keeps the gate off by default: no passphrase configured
// must produce an empty slice, not a slice holding one empty string.
//
// TestBlogQuizConfigPassphraseEmpty 让入口默认关闭：未配置口令必须得到空切片，
// 而不是含一个空串的切片。
func TestBlogQuizConfigPassphraseEmpty(t *testing.T) {
	var c BlogConfig
	if got := c.AllQuizPassphrases(); len(got) != 0 {
		t.Fatalf("AllQuizPassphrases = %#v, want empty", got)
	}
	if err := yaml.Unmarshal([]byte("quiz-passphrases:\n  - \"  \"\n"), &c); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got := c.AllQuizPassphrases(); len(got) != 0 {
		t.Fatalf("AllQuizPassphrases = %#v, want empty", got)
	}
}

// TestBlogQuizConfigDatabasePaths pins the two fallbacks. The service must work when the
// config was assembled in code and never went through the yaml defaults loader, so the
// accessors — not the tags — are the contract.
//
// TestBlogQuizConfigDatabasePaths 固定两个回退值。服务必须能在配置由代码组装、从未经过 yaml
// 默认值加载器时工作，因此契约是访问器而不是 tag。
func TestBlogQuizConfigDatabasePaths(t *testing.T) {
	var c BlogConfig
	if got := c.QuizBankFile(); got != DefaultQuizBankPath {
		t.Fatalf("QuizBankFile = %q, want %q", got, DefaultQuizBankPath)
	}
	if got := c.QuizUserDBFile(); got != DefaultQuizUserDBPath {
		t.Fatalf("QuizUserDBFile = %q, want %q", got, DefaultQuizUserDBPath)
	}

	c.QuizBankPath = "  "
	c.QuizUserDBPath = "custom/quiz-user.sqlite3"
	if got := c.QuizBankFile(); got != DefaultQuizBankPath {
		t.Fatalf("blank QuizBankFile = %q, want default", got)
	}
	if got := c.QuizUserDBFile(); got != "custom/quiz-user.sqlite3" {
		t.Fatalf("QuizUserDBFile = %q, want the configured path", got)
	}
}

// TestBlogQuizConfigYAMLTags makes sure the four new keys are readable from YAML under the
// names the deployment guide documents.
//
// TestBlogQuizConfigYAMLTags 确认四个新键能以部署文档记载的名字从 YAML 读入。
func TestBlogQuizConfigYAMLTags(t *testing.T) {
	var c BlogConfig
	raw := "quiz-bank-path: storage/qb.sqlite3\n" +
		"quiz-user-db-path: storage/qu.sqlite3\n" +
		"quiz-passphrase: solo\n" +
		"quiz-passphrases:\n  - a\n  - b\n"
	if err := yaml.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if c.QuizBankPath != "storage/qb.sqlite3" {
		t.Fatalf("quiz-bank-path = %q", c.QuizBankPath)
	}
	if c.QuizUserDBPath != "storage/qu.sqlite3" {
		t.Fatalf("quiz-user-db-path = %q", c.QuizUserDBPath)
	}
	if c.QuizPassphrase != "solo" {
		t.Fatalf("quiz-passphrase = %q", c.QuizPassphrase)
	}
	if !reflect.DeepEqual(c.QuizPassphrases, []string{"a", "b"}) {
		t.Fatalf("quiz-passphrases = %#v", c.QuizPassphrases)
	}
	if got := c.AllQuizPassphrases(); !reflect.DeepEqual(got, []string{"solo", "a", "b"}) {
		t.Fatalf("AllQuizPassphrases = %#v", got)
	}
}

// TestBlogQuizConfigEffectiveAlgoVersion pins the emergency rollback switch: only an explicit 1
// selects the v1 scheduler, and everything else — unset, 2, or a typo — stays on FSRS-5.
//
// TestBlogQuizConfigEffectiveAlgoVersion 固定紧急回滚开关：只有显式的 1 才选择 v1 调度器，
// 其余情况——未设置、2、或写错的值——都留在 FSRS-5。
func TestBlogQuizConfigEffectiveAlgoVersion(t *testing.T) {
	one, two, three := 1, 2, 3
	cases := []struct {
		name string
		in   *int
		want int
	}{
		{"unset", nil, 2},
		{"v1 rollback", &one, 1},
		{"v2", &two, 2},
		{"unknown value", &three, 2},
	}
	for _, tc := range cases {
		c := BlogConfig{QuizAlgoVersion: tc.in}
		if got := c.EffectiveQuizAlgoVersion(); got != tc.want {
			t.Fatalf("%s: EffectiveQuizAlgoVersion = %d, want %d", tc.name, got, tc.want)
		}
	}
}

// TestBlogQuizConfigAlgoVersionYAML makes sure the key is readable under the documented name
// and that an omitted key still reads as v2.
//
// TestBlogQuizConfigAlgoVersionYAML 确认该键能以文档记载的名字读入，且省略该键时仍读作 v2。
func TestBlogQuizConfigAlgoVersionYAML(t *testing.T) {
	var c BlogConfig
	if err := yaml.Unmarshal([]byte("quiz-algo-version: 1\n"), &c); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got := c.EffectiveQuizAlgoVersion(); got != 1 {
		t.Fatalf("quiz-algo-version: 1 => %d, want 1", got)
	}

	var empty BlogConfig
	if err := yaml.Unmarshal([]byte("quiz-bank-path: x\n"), &empty); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if empty.QuizAlgoVersion != nil {
		t.Fatalf("omitted key = %v, want nil", *empty.QuizAlgoVersion)
	}
	if got := empty.EffectiveQuizAlgoVersion(); got != 2 {
		t.Fatalf("omitted key => %d, want 2", got)
	}
}

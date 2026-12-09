package config

import (
	"testing"

	"gopkg.in/yaml.v3"
)

// TestShortLinkSigKeyContract pins the two knobs that let a deployment rotate its share token key
// without invalidating every distributed slug.
func TestShortLinkSigKeyContract(t *testing.T) {
	var c ShortLinkConfig
	if err := yaml.Unmarshal([]byte("sig-key: abc\nlegacy-sig-key: fns\nlegacy-max-share-id: 212\n"), &c); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if c.SigKey != "abc" {
		t.Fatalf("sig-key not read: %q", c.SigKey)
	}
	if c.LegacySigKey != "fns" {
		t.Fatalf("legacy-sig-key not read: %q", c.LegacySigKey)
	}
	if c.LegacyMaxShareID != 212 {
		t.Fatalf("legacy-max-share-id not read: %d", c.LegacyMaxShareID)
	}
}

// TestShortLinkSigKeyDefaultsToEmpty keeps the fallback honest: an unset sig-key must stay empty
// so the service layer can fall back to security.share-token-key.
func TestShortLinkSigKeyDefaultsToEmpty(t *testing.T) {
	var c ShortLinkConfig
	if err := yaml.Unmarshal([]byte("mode: local\n"), &c); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if c.SigKey != "" {
		t.Fatalf("sig-key should default empty, got %q", c.SigKey)
	}
}

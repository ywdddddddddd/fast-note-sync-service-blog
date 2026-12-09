package config

// ShortLinkConfig short link configuration
// ShortLinkConfig 短链配置
type ShortLinkConfig struct {
	// Mode selects the short-link backend:
	//   "sink"  - third-party sink.cool (default, unchanged behaviour)
	//   "local" - built-in short links served by this instance at /s/<slug>
	// Mode 选择短链后端："sink" 为第三方 sink.cool（默认，行为不变）；
	// "local" 为内置短链，由本实例的 /s/<slug> 提供。
	Mode     string `yaml:"mode" default:"sink"`
	BaseURL  string `yaml:"base-url" default:"https://sink.cool"`
	APIKey   string `yaml:"api-key" default:"SinkCool"`
	Password string `yaml:"password" default:""`
	Cloaking bool   `yaml:"cloaking" default:"false"`

	// SigKey is the HMAC key that signs built-in short link slugs. Empty means "fall back to
	// security.share-token-key", which is how this deployment has always derived it — the two
	// are separate knobs only so that rotating the share token key does not have to invalidate
	// every distributed slug, and vice versa.
	//
	// SigKey 是内置短链 slug 的 HMAC 签名密钥。留空表示回退到 security.share-token-key，
	// 这也是本部署一直以来的派生方式。两者分开只为让轮换分享令牌密钥不必连带作废所有已分发
	// 的 slug，反之亦然。
	SigKey string `yaml:"sig-key" default:""`

	// LegacySigKey is the previous short-link signing key, kept only so that slugs issued
	// before the key was rotated keep resolving. Empty disables the fallback entirely, which
	// is the right setting on a deployment that never rotated its key.
	//
	// It is deliberately a separate knob rather than a second accepted value of
	// security.share-token-key: the current key must stay strong, and the old one must be
	// usable for verification only — never for signing anything new.
	//
	// LegacySigKey 是轮换前的短链签名密钥，只为让轮换之前发出去的 slug 继续可解析而保留。
	// 留空即完全停用回退，这对从未轮换过密钥的部署是正确设置。
	//
	// 它刻意独立成项，而不是让 security.share-token-key 同时接受两个值：当前密钥必须保持强，
	// 旧密钥只能用于验签，绝不能用来签发任何新东西。
	LegacySigKey string `yaml:"legacy-sig-key" default:""`

	// LegacyMaxShareID bounds the legacy fallback: only shares whose sid is <= this value may
	// be verified with LegacySigKey. A share created after the rotation therefore cannot be
	// protected by the old, weaker key even if an attacker learns it.
	//
	// Zero means "no bound", which is only safe when the old key was never leaked.
	//
	// LegacyMaxShareID 给旧密钥的验签范围设上界：只有 sid <= 该值的分享才允许用 LegacySigKey 验签。
	// 因此轮换之后新建的分享不可能被旧弱密钥保护，即使攻击者拿到了旧密钥。
	//
	// 零表示「不设上界」，只有在旧密钥从未泄露时才是安全的。
	LegacyMaxShareID int64 `yaml:"legacy-max-share-id" default:"0"`
}

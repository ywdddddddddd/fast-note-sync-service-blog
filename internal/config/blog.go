package config

import "strings"

// BlogConfig built-in blog rendering configuration
// BlogConfig 内置博客渲染配置
type BlogConfig struct {
	// Enabled turns on the built-in blog endpoints (/blog and /blog/<slug>).
	// Enabled 是否开启内置博客端点（/blog 与 /blog/<slug>）。
	Enabled *bool `yaml:"enabled" default:"false"`
	// Title is shown in the blog header and page titles.
	// Title 显示在博客页头与页面标题中。
	Title string `yaml:"title" default:"Notes"`
	// UID whose active shares are published by the index page.
	// 0 means the first user (uid = 1).
	// UID 指定索引页发布哪个用户的分享；0 表示首个用户（uid = 1）。
	UID int64 `yaml:"uid" default:"0"`
	// Indexable allows search engines to index blog pages (it drops the noindex directive).
	// Indexable 是否允许搜索引擎收录博客页面（为真时不再输出 noindex）。
	Indexable *bool `yaml:"indexable" default:"true"`
	// ShowIndex lists share entries on the blog index page.
	// ShowIndex 是否在博客首页列出分享条目。
	ShowIndex *bool `yaml:"show-index" default:"true"`
	// GraphScope decides which notes the knowledge graph may draw:
	//   "shared" (default) — only notes that are themselves published
	//   "all"              — every note; unpublished ones appear as anonymous dots without
	//                        titles, so the graph shows connectivity without leaking names
	// GraphScope 决定知识图谱可以绘制哪些笔记：
	//   "shared"（默认）—— 只画本身已发布的笔记
	//   "all"           —— 全部笔记；未发布的以匿名小点呈现、不显示标题，
	//                      既能体现连接关系又不泄露名称
	GraphScope string `yaml:"graph-scope" default:"shared"`
	// MaxGraphNodes bounds the graph so the server-side layout stays fast.
	// MaxGraphNodes 限制图谱节点数，保证服务端布局计算足够快。
	MaxGraphNodes int `yaml:"max-graph-nodes" default:"120"`
	// ShowGraph toggles the knowledge graph on the home page. Defaults to false: the graph
	// proved more trouble than value, so it is off unless explicitly enabled.
	// ShowGraph 控制首页是否展示知识图谱。默认关闭：实测收益不抵折腾，需要时再显式打开。
	ShowGraph *bool `yaml:"show-graph" default:"false"`
	// LocalGraphDepth is the starting depth of the in-article graph (1–3). The depth slider
	// raises it per view; this value decides what a reader sees before touching anything.
	// LocalGraphDepth 是文章内图谱的起始深度（1–3）。深度滑块按次查看上调它；
	// 本值决定读者在未做任何操作时看到的内容。
	LocalGraphDepth int `yaml:"local-graph-depth" default:"1"`

	// ParticleCount is how many particles one like/dislike burst spawns (30–400).
	//
	// It is a setting rather than a constant because the right number depends on the machine and
	// on how much the effect is wanted: on a weak laptop 400 particles is a stutter, and someone
	// who finds the burst distracting wants a number near the floor rather than an off switch.
	//
	// ParticleCount 是一次点赞/点踩喷发产生的粒子数（30–400）。
	//
	// 它是配置项而不是常量，因为合适的数值取决于机器与对效果的期望：在弱的笔记本上 400 颗粒子会卡，
	// 而觉得喷发分心的人想要的是一个接近下限的数字，而不是一个开关。
	ParticleCount int `yaml:"particle-count" default:"150"`

	// DislikeBurstEnabled turns the dislike particle burst on or off. Default on, as asked; a
	// pointer rather than a bool so "unset" is distinguishable from "explicitly off" and the
	// default survives a hand-edited config that omits the key.
	//
	// DislikeBurstEnabled 开关点踩的粒子喷发。按要求默认开启；
	// 用指针而不是布尔值，使「未设置」与「显式关闭」可区分，默认值也能在手工编辑删掉该键时存活。
	DislikeBurstEnabled *bool `yaml:"dislike-burst" default:"true"`

	// FeedMode decides which articles enter /blog/rss.xml and the per-section feeds:
	//   "recent" (default) — only articles created within FeedRecentDays
	//   "all"              — every published article, newest first
	// The window matters for friendly-link syndication: a new subscriber should see a small
	// burst, not the whole archive. With FeedMaxItems this is the standard stateless way to
	// keep a first fetch light; RSS itself has no notion of "who is new".
	//
	// FeedMode 决定哪些文章进入 /blog/rss.xml 与各栏目订阅源：
	//   "recent"（默认）—— 只收最近 FeedRecentDays 天内创建的文章
	//   "all"           —— 全部已发布文章，按新到旧
	// 时间窗对友链场景很关键：新订阅者看到的应该是一小批，而不是整个归档。
	// 它与 FeedMaxItems 一起构成「首次拉取保持轻量」的标准无状态做法——RSS 协议本身
	// 没有谁是新订阅者的概念。
	FeedMode string `yaml:"feed-mode" default:"recent"`

	// FeedRecentDays is the "recent" window in days (clamped to 1..365 on read/update).
	// FeedRecentDays 是 recent 模式的时间窗（天），读取与更新时夹取在 1..365。
	FeedRecentDays int `yaml:"feed-recent-days" default:"30"`

	// FeedMaxItems caps how many entries any feed carries (clamped to 1..50).
	// Five (the default) keeps a first subscribe to ~5 items; conditional GET (ETag/304) keeps
	// the unchanged polls between updates at zero bytes.
	//
	// FeedMaxItems 限制每份订阅源的条数（读取与更新时夹取在 1..50）。
	// 默认 5 让首次订阅最多看到 5 条；条件请求（ETag/304）让两次更新之间的轮询零流量。
	FeedMaxItems int `yaml:"feed-max-items" default:"5"`

	// ICP is the site's ICP filing number, rendered in the footer as a link to beian.miit.gov.cn.
	//
	// Empty means "render nothing" — which is the right default for an open-source project:
	// a filing number belongs to one operator's domain, so shipping a placeholder (or anyone
	// else's real number) in the repository would be wrong. Whoever deploys this fills in their
	// own, and the footer line only exists for them.
	//
	// ICP 是本站的 ICP 备案号，渲染在页脚并链接到 beian.miit.gov.cn。
	//
	// 留空表示不渲染 —— 这对开源项目才是正确的默认值：备案号属于某个运营者的具体域名，
	// 仓库里放占位符（或别人的真号）都是错的。部署者填自己的，那一行页脚才存在。
	ICP string `yaml:"icp"`

	// MPS is the site's public-security filing number, rendered in the footer as a link to the
	// official query page. Same reasoning as ICP: empty means no line.
	//
	// When non-empty, MPSCode is appended to the query URL so the link lands on this site's
	// record rather than the generic search form. If MPSCode is empty the plain query page is
	// used, so a deployment that only has the number still gets a working link.
	//
	// MPS 是本站的公安联网备案号，渲染在页脚并链接到官方查询页。留空则不渲染，理由同 ICP。
	//
	// 非空时会把 MPSCode 拼进查询地址，使链接直接定位到本站记录而不是通用搜索页；
	// MPSCode 为空则用普通查询页，只有号的部署也仍然拿到可用链接。
	MPS string `yaml:"mps"`

	// MPSCode is the numeric code used by the official query page (the digits in the MPS number).
	// MPSCode 是官方查询页使用的数字编码（即 MPS 号里的那串数字）。
	MPSCode string `yaml:"mps-code"`

	// BarkKey is the Bark device key that receives friend-application pushes.
	//
	// It is empty by default and must never be written into the repository: a device key is a
	// credential that lets its holder push notifications to one phone. The deployment fills it
	// into config.yaml; an empty value means applications are still stored, just not announced.
	//
	// BarkKey 是接收友链申请推送的 Bark 设备 key。
	//
	// 默认空，且绝不能写进仓库：设备 key 是一份能把通知推到某台手机上的凭据。部署时把它填进
	// config.yaml；留空表示申请照常入库，只是不通知。
	BarkKey string `yaml:"bark-key" default:""`

	// BarkServer is the Bark API origin. The default is the official service; a self-hosted
	// instance is a matter of pointing this at its origin, with no code change.
	//
	// BarkServer 是 Bark API 的源站。默认官方服务；自建实例只需把这里指向它的源站，无需改代码。
	BarkServer string `yaml:"bark-server" default:"https://api.day.app"`

	// QuizBankPath is the read-only question bank database built offline by
	// scripts/build_quiz_bank.py. It is opened read-only and never written by the service, so a
	// deployment can drop a new bank file in place without restarting.
	//
	// QuizBankPath 是离线构建的只读题库数据库（由 scripts/build_quiz_bank.py 生成）。
	// 服务只以只读方式打开它、从不写入，因此部署时替换题库文件无需重启。
	QuizBankPath string `yaml:"quiz-bank-path" default:"storage/database/quiz-bank.sqlite3"`

	// QuizUserDBPath is the per-profile cloud database: answers, SRS cards, plans, exam
	// history. It is created on demand together with all of its tables.
	//
	// QuizUserDBPath 是按 profile 隔离的用户云端数据库：作答、SRS 卡片、计划、模考历史。
	// 首次使用时自动创建，并建好全部表结构。
	QuizUserDBPath string `yaml:"quiz-user-db-path" default:"storage/database/quiz-user.sqlite3"`

	// QuizPassphrase is the single shared passphrase of the quiz gate. Empty means the gate is
	// off and every reader shares the "default" profile.
	//
	// QuizPassphrase 是刷题入口的单个共享口令。留空表示不设门槛，所有读者共用 default 档案。
	QuizPassphrase string `yaml:"quiz-passphrase" default:""`

	// QuizPassphrases holds several passphrases at once, each mapping to its own isolated
	// profile. Removing one revokes every cookie signed for it on the next request.
	//
	// QuizPassphrases 同时配置多个口令，每个口令对应一个互相隔离的档案。
	// 删掉其中一条，用该口令签发的 Cookie 会在下一次请求时立即失效。
	QuizPassphrases []string `yaml:"quiz-passphrases"`

	// QuizOwnerPassphrases are the owner's own passphrases (#2). They authenticate exactly like a
	// reader passphrase — a browser sends one string and gets one profile — but the profile they
	// map to is recognised as the owner, which is what turns on the admin scope of the feedback
	// inbox. They are deliberately NOT part of AllQuizPassphrases (see that method): merging them
	// would let a reader passphrase be reordered into position [0] and silently change the cookie
	// signing key.
	//
	// QuizOwnerPassphrases 是站主自己的口令（#2）。它们与读者口令的认证方式完全相同——浏览器发一个字
	// 符串、得到一个档案——但它们映射到的档案会被识别为站主，这正是反馈收件箱 admin 视图的开关。
	// 它们刻意不进入 AllQuizPassphrases（见该方法）：合并会让某条读者口令被重排到第 [0] 位，从而
	// 静默改变 Cookie 签名密钥。
	QuizOwnerPassphrases []string `yaml:"quiz-owner-passphrases"`

	// AITipQRPath is the static tip QR image served publicly at /blog/ai-tip-qr.jpg for both
	// the blog Q&A panel and the quiz AI diagnostic card.
	//
	// AITipQRPath 是 /blog/ai-tip-qr.jpg 公开提供的赞赏二维码图片路径，供全站博客「问道 AI」
	// 与刷题 AI 诊断卡片共同展示。
	AITipQRPath string `yaml:"ai-tip-qr-path" default:"storage/uploads/blog-ai-tip-qr.jpg"`

	// QuizAISelfVerify turns on the second, self-verification pass of the quiz AI explainer.
	// Unset means on: the verified explanation is the product, not an option, and a deployment
	// that wants the cheaper single-pass draft has to say so explicitly.
	//
	// QuizAISelfVerify 开启刷题 AI 讲解的第二段自验证。未配置时为开：经过验证的讲解才是产品，
	// 而不是可选项；想要更省钱的单段初稿必须显式关闭。
	QuizAISelfVerify *bool `yaml:"quiz-ai-self-verify"`

	// QuizRelatedNotes turns on related-note / textbook-chunk recall on quiz questions.
	// Unset or nil means off: only an explicit true enables it.
	//
	// QuizRelatedNotes 开启刷题页面的关联笔记/课本切片召回。未配置或为 nil 时一律关闭，
	// 仅显式设为 true 时开启。
	QuizRelatedNotes *bool `yaml:"quiz-related-notes"`

	// QuizAlgoVersion pins the SRS algorithm of the whole site. 2 (the default) is FSRS-5; 1 is
	// the emergency rollback to the v1 scheduler, and any other value is read as 2.
	//
	// It exists as a site-level switch rather than a per-profile preference because a rollback
	// is an operator decision made once, not something a reader should be able to pick — and a
	// pointer lets an omitted key keep the v2 behaviour on a hand-edited config.
	//
	// QuizAlgoVersion 固定全站使用的 SRS 算法。2（默认）为 FSRS-5；1 表示紧急回滚到 v1 调度器，
	// 其他值一律读作 2。
	//
	// 它做成站点级开关而不是按档案的偏好，因为回滚是运维一次性的决定，不该由读者自选；
	// 用指针则使手工编辑删掉该键时仍保留 v2 行为。
	QuizAlgoVersion *int `yaml:"quiz-algo-version"`

	// QuizCustomBankLimit caps how many questions one profile may keep in its own imported
	// custom banks. Unset means 50000; a negative value reads as 0, which disables importing
	// without needing a second switch.
	//
	// QuizCustomBankLimit 限制单个档案可导入自定义题库的题目总数。未配置为 50000；负数读作 0，
	// 即关闭导入——运维因此无需额外开关就能停用该功能。
	QuizCustomBankLimit *int `yaml:"quiz-custom-bank-limit"`
}

// QuizAISelfVerifyEnabled reports whether the AI explainer runs its verification pass.
//
// Unset reads as on, so a hand-edited config that drops the key keeps the verified behaviour.
//
// QuizAISelfVerifyEnabled 报告 AI 讲解是否执行自验证。
//
// 未配置读作开启，使手工编辑删掉该键的配置仍保留「经过验证」的行为。
func (b BlogConfig) QuizAISelfVerifyEnabled() bool {
	return b.QuizAISelfVerify == nil || *b.QuizAISelfVerify
}

// QuizRelatedNotesEnabled reports whether related-note / textbook-chunk recall is enabled.
//
// Unset or nil returns false; only an explicit true enables it.
//
// QuizRelatedNotesEnabled 报告是否开启关联笔记/课本切片召回。
//
// 未配置或为 nil 时一律返回 false，仅显式为 true 时返回 true。
func (b BlogConfig) QuizRelatedNotesEnabled() bool {
	return b.QuizRelatedNotes != nil && *b.QuizRelatedNotes
}

// EffectiveQuizAlgoVersion returns the SRS algorithm version the site runs: 1 only when the
// operator explicitly asked for the v1 rollback, 2 (FSRS-5) otherwise.
//
// Any value other than 1 — unset, 2, or a typo such as 3 — reads as 2, so a bad config key can
// never silently downgrade the scheduler.
//
// EffectiveQuizAlgoVersion 返回站点实际运行的 SRS 算法版本：仅当运维显式要求回滚 v1 时为 1，
// 其余情况为 2（FSRS-5）。
//
// 除 1 以外的任何值——未设置、2、或像 3 这样的笔误——都读作 2，因此写错的配置键绝不会
// 悄悄把调度器降级。
func (b BlogConfig) EffectiveQuizAlgoVersion() int {
	if b.QuizAlgoVersion == nil {
		return 2
	}
	if *b.QuizAlgoVersion == 1 {
		return 1
	}
	return 2
}

// EffectiveQuizCustomBankLimit returns the per-profile custom-bank question cap: 50000 when the
// key is absent, 0 when the operator set a negative value, and the configured number otherwise.
//
// EffectiveQuizCustomBankLimit 返回单档案自定义题库的题目上限：未配置时为 50000，运维设为负数时为 0，
// 其余情况返回配置值。
func (b BlogConfig) EffectiveQuizCustomBankLimit() int {
	if b.QuizCustomBankLimit == nil {
		return 50000
	}
	if *b.QuizCustomBankLimit < 0 {
		return 0
	}
	return *b.QuizCustomBankLimit
}

// DislikeBurst reports whether the dislike burst is enabled, defaulting to on.
//
// 未配置时为真 —— 用户要求的默认值是开启，因此缺失这个键必须读作「开」而不是「关」。
func (b BlogConfig) DislikeBurst() bool {
	if b.DislikeBurstEnabled == nil {
		return true
	}
	return *b.DislikeBurstEnabled
}

// Particles returns the particle count clamped to the range the settings UI exposes.
//
// A hand-edited config can hold anything; a value of 0 would make the burst invisible and
// 100000 would hang a weak machine, so the range is enforced here rather than trusted.
//
// Particles 返回夹到设置界面所暴露区间内的粒子数。
//
// 手工编辑的配置可以是任何值；0 会让喷发看不见，100000 会卡死弱机器，
// 因此这个区间在这里强制，而不是被信任。
func (b BlogConfig) Particles() int {
	n := b.ParticleCount
	if n < blogMinParticles {
		n = blogDefaultParticles
	}
	if n > blogMaxParticles {
		n = blogMaxParticles
	}
	return n
}

const (
	blogMinParticles     = 30
	blogMaxParticles     = 400
	blogDefaultParticles = 150
)

// Default locations of the two quiz databases. They are duplicated here rather than read from
// the yaml tags because the service must still work when the config was assembled in code (a
// test, an embedded default) and never went through the defaults loader.
//
// 两个刷题数据库的默认位置。这里重复一份而不是去读 yaml tag，是因为配置也可能在代码里直接
// 组装（测试、内置默认值），从未经过默认值加载器，服务仍必须能工作。
const (
	DefaultQuizBankPath   = "storage/database/quiz-bank.sqlite3"
	DefaultQuizUserDBPath = "storage/database/quiz-user.sqlite3"
	DefaultAITipQRPath    = "storage/uploads/blog-ai-tip-qr.jpg"
)

// AllQuizPassphrases merges the single passphrase and the list form into one ordered, trimmed,
// duplicate-free slice. Order matters: the first entry doubles as the cookie signing key when
// security.share-token-key is empty, so a deployment that only sets quiz-passphrase keeps
// verifying the cookies it already issued.
//
// AllQuizPassphrases 把单口令与列表形式合并成一个保序、去空白、去重的切片。
// 顺序有意义：当 security.share-token-key 为空时，第一条同时充当 Cookie 签名密钥，
// 因此只配置 quiz-passphrase 的部署仍能继续验证它已签发的 Cookie。
func (b BlogConfig) AllQuizPassphrases() []string {
	out := make([]string, 0, len(b.QuizPassphrases)+1)
	seen := make(map[string]struct{}, len(b.QuizPassphrases)+1)
	add := func(raw string) {
		p := strings.TrimSpace(raw)
		if p == "" {
			return
		}
		if _, dup := seen[p]; dup {
			return
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	add(b.QuizPassphrase)
	for _, p := range b.QuizPassphrases {
		add(p)
	}
	return out
}

// QuizOwnerPassphraseList returns the owner passphrases trimmed, de-duplicated and with blanks
// dropped. It is a separate reader of the same list rather than a merge into AllQuizPassphrases,
// so the cookie signing key's position [0] can never move because of an owner entry (#2).
//
// QuizOwnerPassphraseList 返回去空白、去重的站主口令列表。它是对同一份配置的独立读取，而不是并进
// AllQuizPassphrases，因此 Cookie 签名密钥的第 [0] 位绝不会因为一条站主口令而移动（#2）。
func (b BlogConfig) QuizOwnerPassphraseList() []string {
	out := make([]string, 0, len(b.QuizOwnerPassphrases))
	seen := make(map[string]struct{}, len(b.QuizOwnerPassphrases))
	for _, raw := range b.QuizOwnerPassphrases {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

// QuizBankFile returns the question bank path, falling back to the documented default.
//
// QuizBankFile 返回题库路径，未配置时回退到文档中的默认值。
func (b BlogConfig) QuizBankFile() string {
	if p := strings.TrimSpace(b.QuizBankPath); p != "" {
		return p
	}
	return DefaultQuizBankPath
}

// QuizUserDBFile returns the user database path, falling back to the documented default.
//
// QuizUserDBFile 返回用户数据库路径，未配置时回退到文档中的默认值。
func (b BlogConfig) QuizUserDBFile() string {
	if p := strings.TrimSpace(b.QuizUserDBPath); p != "" {
		return p
	}
	return DefaultQuizUserDBPath
}

// AITipQRFile returns the tip QR image path, falling back to the documented default.
//
// AITipQRFile 返回赞赏二维码图片路径，未配置时回退到文档中的默认值。
func (b BlogConfig) AITipQRFile() string {
	if p := strings.TrimSpace(b.AITipQRPath); p != "" {
		return p
	}
	return DefaultAITipQRPath
}

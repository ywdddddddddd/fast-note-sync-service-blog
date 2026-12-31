// Package service implements the business logic layer
// Package service 实现业务逻辑层
package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	stdhtml "html"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	pkgapp "github.com/haierkeys/fast-note-sync-service/pkg/app"
	"github.com/haierkeys/fast-note-sync-service/pkg/code"
	"github.com/haierkeys/fast-note-sync-service/pkg/safego"
	"github.com/haierkeys/fast-note-sync-service/pkg/shortlink"
	"github.com/haierkeys/fast-note-sync-service/pkg/timex"
	"github.com/haierkeys/fast-note-sync-service/pkg/util"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	mdutil "github.com/yuin/goldmark/util"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"
)

// attachmentRegex regular expression for attachment links
// attachmentRegex 附件链接正则表达式
var (
	attachmentRegex = regexp.MustCompile(`!\[\[(.*?)\]\]`)
	// Obsidian wiki syntax that may survive the share pipeline and would otherwise leak
	// verbatim into the blog HTML (goldmark only understands standard CommonMark).
	// For the built-in blog we resolve [[target|label]] to the linked note's blog page when
	// that note is itself shared, and degrade it to plain text otherwise.
	// 分享管线之后仍可能残留的 Obsidian wiki 语法；goldmark 只认标准 CommonMark，若不处理
	// 就会原样出现在博客 HTML 里。内置博客会把 [[目标|别名]] 解析为被链接笔记的博客页面
	// （若该笔记也已分享），否则降级为纯文本。
	wikiEmbedRegex = regexp.MustCompile(`!\[\[([^\]\|]+)(?:\|([^\]]*))?\]\]`)
	wikiLinkRegex  = regexp.MustCompile(`\[\[([^\]\|]+)(?:\|([^\]]*))?\]\]`)
	// wikiBlockIDRegex matches the body of an Obsidian block reference: the characters Obsidian
	// allows in a block id. Anything else after the "^" is not a reference and is left alone.
	//
	// wikiBlockIDRegex 匹配 Obsidian 块引用的主体：即 Obsidian 允许出现在块 id 里的字符。
	// "^" 之后的其他内容不是引用，保持原样。
	wikiBlockIDRegex = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	// excalidrawEmbeddedFileRegex matches Obsidian Excalidraw's
	// "## Embedded Files" entries (`12345678: [[assets/photo.png]]`). They use
	// a plain wiki link (no leading `!`), so attachmentRegex misses them and
	// shared drawings would lose their images.
	// excalidrawEmbeddedFileRegex 匹配 Obsidian Excalidraw 的
	// "## Embedded Files" 条目（`12345678: [[assets/photo.png]]`）。这类链接
	// 没有 `!` 前缀，attachmentRegex 无法命中，导致分享绘图时图片丢失。
	excalidrawEmbeddedFileRegex = regexp.MustCompile(`(?m)^[A-Za-z0-9_-]{8}:\s*\[\[([^\]]+)\]\]`)
	// markdownImageRegex regular expression for markdown images
	// markdownImageRegex markdown 图片正则表达式
	markdownImageRegex = regexp.MustCompile(`!\[([^\]]*)\]\(([^)]+)\)`)
	// htmlImageRegex regular expression for html images
	// htmlImageRegex html 图片正则表达式
	htmlImageRegex = regexp.MustCompile(`(?i)<img\b([^>]*?)\bsrc\s*=\s*(['"])(.*?)['"]([^>]*)>`)
	// htmlVideoRegex regular expression for html video tags whose src is on
	// the tag itself (the alternative form using nested <source> children is
	// captured separately by htmlSourceRegex below).
	// htmlVideoRegex 匹配 src 写在标签自身上的 HTML <video>（嵌套 <source>
	// 形式由下方 htmlSourceRegex 单独捕获）。
	htmlVideoRegex = regexp.MustCompile(`(?i)<video\b([^>]*?)\bsrc\s*=\s*(['"])(.*?)['"]([^>]*)>`)
	// htmlAudioRegex regular expression for html audio tags whose src is on
	// the tag itself.
	// htmlAudioRegex 匹配 src 写在标签自身上的 HTML <audio>。
	htmlAudioRegex = regexp.MustCompile(`(?i)<audio\b([^>]*?)\bsrc\s*=\s*(['"])(.*?)['"]([^>]*)>`)
	// htmlSourceRegex regular expression for the <source> tag, typically
	// nested inside <video>/<audio>; commonly written self-closing.
	// htmlSourceRegex 匹配 <source> 标签，通常嵌套在 <video>/<audio> 内，且
	// 多以自闭合形式书写。
	htmlSourceRegex = regexp.MustCompile(`(?i)<source\b([^>]*?)\bsrc\s*=\s*(['"])(.*?)['"]([^>]*)>`)
	// wikiEmbedSizeRegex matches an embed option that is a size: "400" or "400x300".
	//
	// It used to be compiled inside the per-embed loop, which meant one compilation per image
	// on every render of every article. A package-level value compiles it once for the process.
	//
	// wikiEmbedSizeRegex 匹配作为尺寸的嵌入选项："400" 或 "400x300"。
	//
	// 它原先在每条嵌入的循环里编译，于是每篇文章每次渲染、每张图都要编译一次。
	// 提到包级后，整个进程只编译一次。
	wikiEmbedSizeRegex = regexp.MustCompile(`^(\d+)(?:x(\d+))?$`)
)

// htmlMediaRegexes lists the HTML media tags whose `src` attribute should be
// extracted as a shared-note file reference and rewritten to a share API URL
// during the share render pipeline.
//
// htmlMediaRegexes 列出在分享渲染流程中需要将 src 属性当作分享笔记文件引用
// 提取并改写为分享 API URL 的 HTML 媒体标签。
var htmlMediaRegexes = []*regexp.Regexp{
	htmlVideoRegex,
	htmlAudioRegex,
	htmlSourceRegex,
}

// ShareService defines the share business service interface
// ShareService 定义分享业务服务接口
type ShareService interface {
	// ShareGenerate generates and stores share token
	// ShareGenerate 生成并存储分享 Token
	ShareGenerate(ctx context.Context, uid int64, vaultName string, path string, pathHash string, password string, expireAt int64) (*dto.ShareCreateResponse, error)

	// VerifyShare verifies share token and its status
	// VerifyShare 验证分享 Token 及其状态
	VerifyShare(ctx context.Context, token string, rid string, rtp string, password string) (*pkgapp.ShareEntity, error)

	// ResolveLocalShortLink resolves a built-in short link slug (short-link.mode = local)
	// to the current share URL, re-issuing the token so old short links keep working.
	// ResolveLocalShortLink 解析内置短链 slug（short-link.mode = local），
	// 重新签发令牌后返回当前分享地址，使旧短链长期有效。
	ResolveLocalShortLink(ctx context.Context, slug string, baseURL string) (string, error)

	// ListBlogEntries lists the active shares of a user, for the built-in blog index.
	// ListBlogEntries 列出某用户的有效分享，用于内置博客索引页。
	ListBlogEntries(ctx context.Context, uid int64) ([]*dto.BlogEntryDTO, error)

	// RenderBlogBySlug renders one shared note as HTML, addressed by its built-in short link slug.
	// RenderBlogBySlug 通过内置短链 slug 将单篇分享笔记渲染为 HTML。
	RenderBlogBySlug(ctx context.Context, slug string) (*dto.BlogPostDTO, error)

	// RenderBlogPage renders the published note that declares the given page alias, or a
	// not-found error when no note does.
	//
	// RenderBlogPage 渲染声明了指定页面别名的那一篇已发布笔记；没有任何笔记声明它时返回未找到。
	RenderBlogPage(ctx context.Context, uid int64, alias string) (*dto.BlogPageDTO, error)

	// GetBlogSiteInfo returns the friends note's `site:` block — the site's own copy-card data —
	// or nil when no friends page is published or the block is absent/invalid.
	//
	// It reads the same source list the blog already builds but never renders a body: callers on
	// the article and card paths need three strings, not a page. That is why it does not go
	// through RenderBlogPage.
	//
	// GetBlogSiteInfo 返回友链笔记的 `site:` 块——本站复制卡数据；没有已发布的友链页，
	// 或该块缺失/损坏时返回 nil。
	//
	// 它读取博客本已构建的同一份来源清单，但绝不渲染正文：文章页与名片页需要的是三个字符串，
	// 而不是一张页面。这也是它不经过 RenderBlogPage 的原因。
	GetBlogSiteInfo(ctx context.Context, uid int64) (*dto.BlogSiteInfoDTO, error)

	// GetBlogHome assembles the blog home page datasets: dashboard stats, tags, folder
	// navigation and the knowledge graph. publishedOnly keeps the graph scoped to notes that
	// are themselves published, so a public page never leaks unshared note titles.
	// GetBlogHome 组装博客首页数据：仪表盘统计、标签、目录导航与知识图谱。
	// publishedOnly 将图谱限制为「本身已发布」的笔记，避免公开页面泄露未分享笔记的标题。
	GetBlogHome(ctx context.Context, uid int64, baseURL string, publishedOnly bool, maxNodes int) (*dto.BlogHomeDTO, error)

	// GetBlogNav builds only the folder navigation tree, for pages that need the sidebar
	// but none of the home-page datasets (graph, heat map, tag cloud, stats).
	// GetBlogNav 只构建目录导航树，供需要侧栏但不需要首页其它数据集
	// （图谱、热力图、标签云、统计）的页面使用。
	GetBlogNav(ctx context.Context, uid int64) (*dto.BlogNavDTO, error)

	// GetBlogList assembles one page of /blog/all or /blog/c/<section>. An unknown section is
	// reported as an error so the router can answer 404 rather than render an empty page.
	// GetBlogList 组装 /blog/all 或 /blog/c/<版块> 的一页。
	// 未知版块以错误形式报告，使路由层能返回 404 而不是渲染一个空页面。
	GetBlogList(ctx context.Context, uid int64, baseURL string, publishedOnly bool, section, sub string, page int) (*dto.BlogListDTO, error)

	// GetBlogArchives returns every published note grouped by year, unpaged.
	// GetBlogArchives 返回按年份分组的全部已发布笔记，不分页。
	GetBlogArchives(ctx context.Context, uid int64, baseURL string, publishedOnly bool) ([]*dto.BlogArchiveYearDTO, int, error)

	// GetLocalGraph builds the sub-graph around one article: the notes it links to plus the
	// notes linking to it, expanded to the requested depth. Only published notes may appear.
	// GetLocalGraph 构建单篇文章周围的子图：它链接到的笔记与链接到它的笔记，按指定深度展开。
	// 只有已发布的笔记可以出现。
	GetLocalGraph(ctx context.Context, slug string, depth, maxNodes int) (*dto.BlogGraphDTO, error)

	// GetLinkPreviews returns hover-card metadata for the given internal-link slugs, omitting
	// anything that is not a published note.
	// GetLinkPreviews 返回给定内部链接 slug 的悬停卡片元数据，省略所有非已发布笔记。
	GetLinkPreviews(ctx context.Context, uid int64, slugs []string) (map[string]*dto.BlogPreviewDTO, error)

	// GetBlogAccessLog returns a page of blog visits plus an aggregate summary.
	// GetBlogAccessLog 返回一页博客访问记录以及聚合摘要。
	GetBlogAccessLog(ctx context.Context, days, limit int) (*BlogAccessLogPage, error)

	// GetBlogFeed returns the newest published articles with their full rendered bodies, ready to
	// be encoded as an RSS document. The options pick the section, the recency window and the
	// entry cap — see BlogFeedOptions.
	// GetBlogFeed 返回最新的已发布文章及其渲染好的完整正文，可直接编码为 RSS 文档。
	// 选项决定版块、时间窗与条数上限——见 BlogFeedOptions。
	GetBlogFeed(ctx context.Context, uid int64, baseURL string, opts BlogFeedOptions) ([]*BlogFeedEntry, error)

	// GetBlogSitemap lists every address a search engine may send a reader to — the site's pages,
	// the section lists, the page notes and the articles — with each note's modification date.
	// Nothing is rendered; see BlogSitemapEntry.
	// GetBlogSitemap 列出搜索引擎可以把读者带去的每一个地址——站点页面、栏目列表、页面笔记与文章——
	// 并带上每篇笔记的修改日期。不渲染任何东西；见 BlogSitemapEntry。
	GetBlogSitemap(ctx context.Context, uid int64, baseURL string) ([]BlogSitemapEntry, error)

	// GetBlogReactions returns the like/dislike tallies and the run-total visit count.
	// GetBlogReactions 返回赞/踩计数与累计访问次数。
	GetBlogReactions() *dto.BlogReactionsDTO

	// ReactBlogNote applies one reaction to a note and returns its new tally.
	// ReactBlogNote 对一篇笔记应用一次反应并返回其新计数。
	ReactBlogNote(slug, kind string, delta int64) (*dto.BlogReactionTallyDTO, error)

	// AddBlogVisit bumps the run-total visit counter.
	// AddBlogVisit 累加访问计数。
	AddBlogVisit()

	// RecordBlogAccess stores one already-masked blog visit. Called by the access-log
	// middleware, which owns the masking rules.
	// RecordBlogAccess 存下一次已打码的博客访问。由访问日志中间件调用，打码规则归它所有。
	RecordBlogAccess(method, path string, status int, ms int64, ip, client string)

	// Ask runs the blog's retrieval-augmented Q&A: search the published corpus, expand through
	// wiki links, then stream an answer with citations. Events are pushed to emit in order.
	// Ask 执行博客的检索增强问答：检索已发布语料、沿 wiki 链接扩展，再流式产出带引用的回答。
	// 事件按顺序推送给 emit。
	Ask(ctx context.Context, opts AskOptions, emit func(AskEvent) error) error

	// GetSharedNote retrieves shared note details
	// GetSharedNote 获取分享的单条笔记详情
	GetSharedNote(ctx context.Context, shareToken string, noteID int64, password string) (*dto.NoteDTO, error)

	// GetSharedFile retrieves shared file content
	// GetSharedFile 获取分享的文件内容
	GetSharedFile(ctx context.Context, shareToken string, fileID int64, password string) (content []byte, contentType string, mtime int64, etag string, fileName string, err error)

	// GetSharedFileInfo retrieves shared file metadata and path for zero-copy download
	// GetSharedFileInfo 获取分享文件的元数据和路径，用于零拷贝下载
	GetSharedFileInfo(ctx context.Context, shareToken string, fileID int64, password string) (savePath string, contentType string, mtime int64, etag string, fileName string, err error)

	// RecordView aggregates access statistics in memory
	// RecordView 在内存中聚合访问统计
	RecordView(uid int64, id int64)

	// StopShare revokes a share
	// StopShare 撤销分享
	StopShare(ctx context.Context, uid int64, id int64) error

	// UpdateSharePassword updates password for a share based on resource info
	// UpdateSharePassword 根据资源信息更新分享密码
	UpdateSharePassword(ctx context.Context, uid int64, vaultName string, path string, pathHash string, password string, expireAt int64) error

	// CreateShortLink generates a short link for a share
	// CreateShortLink 为分享生成短链
	CreateShortLink(ctx context.Context, uid int64, vaultName string, path string, pathHash string, baseURL string, longURL string, isForce bool) (string, error)

	// ListShares lists all shares of a user with sorting and pagination.
	// vault and includeRevoked are the optional management filters: vault keeps only shares
	// whose resource lives in that vault, includeRevoked also returns cancelled shares. Both
	// zero values reproduce the original behaviour byte for byte.
	//
	// allowedVaults is the token's vault allowlist ("" means unrestricted); shares of
	// other vaults are filtered out so a restricted token cannot read them (#458).
	//
	// vault 与 includeRevoked 是可选的管理过滤：vault 只保留资源位于该仓库的分享，
	// includeRevoked 一并返回已撤销的分享。两者取零值时与原有行为逐字节一致。
	// allowedVaults 为令牌的笔记库白名单（"" 表示不限制），其它库的分享会被过滤，
	// 受限令牌无法读到（#458）。
	ListShares(ctx context.Context, uid int64, sortBy string, sortOrder string, vault string, includeRevoked bool, pager *pkgapp.Pager, allowedVaults string) ([]*dto.ShareListItem, int, error)

	// GetShareVaultName resolves the vault name a share's main resource belongs to.
	// GetShareVaultName 解析分享主资源所属的笔记库名称。
	GetShareVaultName(ctx context.Context, uid int64, id int64) (string, error)

	// GetShareByPath retrieves share info by path
	// GetShareByPath 根据路径获取分享信息
	GetShareByPath(ctx context.Context, uid int64, vaultName string, pathHash string) (*domain.UserShare, error)

	// StopShareByPath revokes a share by path
	// StopShareByPath 根据路径撤销分享
	StopShareByPath(ctx context.Context, uid int64, vaultName string, pathHash string) error

	// GetActiveNotePathsByVault returns active shared note paths for a vault
	// GetActiveNotePathsByVault 返回指定 vault 下所有有效分享的笔记路径列表
	GetActiveNotePathsByVault(ctx context.Context, uid int64, vaultName string) ([]string, error)

	// Shutdown shuts down the service and flushes remaining data
	// Shutdown 关闭服务并同步最后的数据
	Shutdown(ctx context.Context) error
}

// ── Blog cache invalidation ──────────────────────────────────────────────────────────────────
// ── 博客缓存失效 ────────────────────────────────────────────────────────────────────────────

// blogCacheInvalidator is the blog's published-note cache flush hook.
//
// The cache lives in the router layer (it holds rendered page sources), and the service must not
// depend on the router. So the router installs itself here at startup, and every share write that
// changes what the blog would show calls triggerBlogCacheInvalidate. Nil until then, which is why
// every trigger is guarded — a unit test that builds the service directly has no blog to flush.
//
// blogCacheInvalidator 是博客「已发布笔记」缓存的刷新钩子。
//
// 那份缓存位于路由层（它持有渲染用的页面来源），而服务层不得依赖路由层。因此由路由层在启动时
// 把自身装进来，而每一次会改变博客内容的分享写入都调用 triggerBlogCacheInvalidate。
// 在此之前它为 nil，所以每次触发都要判空——直接逐字段构造服务的单元测试根本没有博客可刷。
var blogCacheInvalidator func(uid int64)

// RegisterBlogCacheInvalidator installs the blog cache flush hook. Passing nil removes it.
// RegisterBlogCacheInvalidator 装博客缓存刷新钩子；传 nil 即卸载。
func RegisterBlogCacheInvalidator(fn func(uid int64)) {
	blogCacheInvalidator = fn
}

// triggerBlogCacheInvalidate asks the blog to forget everything it cached for uid.
//
// It is called on the write paths that change publication state — create, cancel, revive,
// password/permission change — because those are exactly the writes after which a cached index,
// article list or slug table is no longer true. Rendering never calls it: a stale cache on a read
// path would only ever be refreshed by a write that may never come.
//
// triggerBlogCacheInvalidate 请求博客忘掉为 uid 缓存的一切。
//
// 它在改变发布状态的写路径上调用——创建、取消、复活、改密码/权限——因为正是在这些写入之后，
// 缓存下来的索引、文章列表或 slug 表不再为真。渲染路径绝不调用它：读路径上的陈旧缓存
// 只会等一个可能永远不来的写入来刷新。
func triggerBlogCacheInvalidate(uid int64) {
	if blogCacheInvalidator != nil {
		blogCacheInvalidator(uid)
	}
}

// blogArticleChangeNotifier is the reading-audio hook: "the text of a note changed" or "the set
// of published notes changed".
//
// It is separate from the cache hook because the two have different costs and different
// durabilities. Flushing a cache is instant and loses nothing if skipped; regenerating a
// twenty-minute MP3 is minutes of a local synthesizer, must be debounced, and must survive a
// restart — so the blog owns the debounce, the queue and the persisted Stale flag, and this layer
// only reports what changed.
//
// notePath is the source note whose text changed, or "" when only the publication state moved
// (revoked, locked, deleted), in which case the blog re-scans its published set.
//
// blogArticleChangeNotifier 是听全文钩子：「某篇笔记的正文变了」或「已发布集合变了」。
//
// 它与缓存钩子分开，因为两者代价不同、持久性要求也不同。刷缓存是瞬时的，跳过什么也不会丢；
// 重新生成二十分钟的 MP3 是本地合成器几分钟的工作，必须防抖，且必须跨重启——因此防抖、队列与
// 持久化的 Stale 标记都归博客层所有，这一层只报告什么变了。
//
// notePath 是正文变化的那篇笔记；只有发布状态变动（撤销、上锁、删除）时为空，此时博客会重新扫描
// 自己的已发布集合。
var blogArticleChangeNotifier func(uid int64, notePath string)

// RegisterBlogArticleChangeNotifier installs the audio refresh hook. Passing nil removes it.
// RegisterBlogArticleChangeNotifier 装听全文刷新钩子；传 nil 即卸载。
func RegisterBlogArticleChangeNotifier(fn func(uid int64, notePath string)) {
	blogArticleChangeNotifier = fn
}

// triggerBlogArticleChange reports a change that may have made an article's audio stale.
//
// triggerBlogArticleChange 报告一次可能使文章音频过期的变化。
func triggerBlogArticleChange(uid int64, notePath string) {
	if blogArticleChangeNotifier != nil {
		blogArticleChangeNotifier(uid, notePath)
	}
}

// isShareUsable reports whether a share record is currently readable: active and not expired.
//
// It is a package-level function, not only a method, because the blog's publication rule is
// expressed in terms of it and that rule must be testable without a service instance.
//
// isShareUsable 判断分享记录当前是否可读：状态有效且未过期。
//
// 它既是包级函数（而非只有方法），因为博客的发布规则以它为前提，而那条规则必须能在没有服务实例时被测试。
func isShareUsable(sh *domain.UserShare) bool {
	if sh == nil || sh.Status != domain.UserShareStatusActive {
		return false
	}
	if !sh.ExpiresAt.IsZero() && time.Now().After(sh.ExpiresAt) {
		return false
	}
	return true
}

// isBlogPublicShare reports whether a share may appear on the public blog at all.
//
// A password-protected share is a private, single-page share: its reader proved knowledge of a
// password to see it. The blog is unauthenticated by definition, so such a share must never be
// listed, linked or rendered there — not even as a title. Keeping the rule in one function is
// what makes that guarantee checkable: every public read path asks this, and nothing else.
//
// isBlogPublicShare 判断一条分享是否可以出现在公开博客上。
//
// 带密码的分享是私密的单页分享：它的读者证明过自己知道密码才看到内容。博客按定义是无认证的，
// 因此这类分享绝不能出现在博客上——连标题都不行。把规则收在一个函数里，这条保证才是可检查的：
// 每一条公开读取路径都问它，别处不问。
func isBlogPublicShare(sh *domain.UserShare) bool {
	return isShareUsable(sh) && strings.TrimSpace(sh.Password) == ""
}

// shareAuthorizesFile reports whether a share record may serve one file.
//
// Two independent gates, both required:
//
//   - the file must be in the share's own authorization list, which is the same check the share
//     token path makes. A stable token is scoped to a share, so it must not reach beyond it.
//   - the file must exist and belong to the share's owner, which is what stops a token minted
//     for one user's article from naming another user's attachment id.
//
// The second gate is the one a prefix-only check would miss: the token carries a file id, and an
// id is not a secret.
//
// shareAuthorizesFile 判断一条分享记录是否可以投递某个文件。
//
// 两道彼此独立的关卡，都必须通过：
//
//   - 文件必须在该分享自己的授权清单里，这与分享令牌路径所做的是同一个检查。稳定令牌以分享为界，
//     因此不得越界。
//   - 文件必须存在，且属于该分享的所有者，这挡住了「为甲的文章签发的令牌指名乙的附件 id」。
//
// 第二道正是只查前缀会漏掉的那道：令牌携带文件 id，而 id 不是秘密。
func (s *shareService) shareAuthorizesFile(ctx context.Context, sh *domain.UserShare, fileID int64) bool {
	if sh == nil || fileID <= 0 {
		return false
	}
	if !util.Inarray(sh.Resources["file"], strconv.FormatInt(fileID, 10)) {
		return false
	}
	if s.fileRepo == nil {
		return false
	}
	file, err := s.fileRepo.GetByID(ctx, fileID, sh.UID)
	if err != nil || file == nil || file.Action == domain.FileActionDelete {
		return false
	}
	return true
}

// aggStats aggregated statistics
// aggStats 聚合统计
type aggStats struct {
	uid          int64     // User ID // 用户 ID
	viewCount    int64     // View count // 访问计数
	lastViewedAt time.Time // Last viewed at // 最后访问时间
}

// shareService implementation of ShareService interface
// shareService 实现 ShareService 接口
type shareService struct {
	repo         domain.UserShareRepository // Share repository // 分享仓库
	tokenManager pkgapp.TokenManager        // Token manager // Token 管理器
	noteRepo     domain.NoteRepository      // Note repository // 笔记仓库
	noteLinkRepo domain.NoteLinkRepository  // Note link repository (knowledge graph) // 笔记链接仓库（知识图谱）
	fileRepo     domain.FileRepository      // File repository // 文件仓库
	vaultRepo    domain.VaultRepository     // Vault repository // 仓库仓库
	// ftsRepo is the Bleve full-text index. Optional: when nil the Q&A keyword channel falls
	// back to the in-memory BM25 scan, which needs no index at all.
	//
	// ftsRepo 是 Bleve 全文索引。可选：为 nil 时问答的关键词通道回退到内存 BM25 扫描，
	// 后者完全不需要索引。
	ftsRepo domain.NoteFTSRepository
	logger  *zap.Logger // Logger // 日志器
	// blogAccess is nil when no log directory is configured; every method on it tolerates
	// that, so the blog keeps working on a read-only or misconfigured host.
	// blogAccess 在未配置日志目录时为 nil；它的每个方法都能容忍这一点，
	// 因此博客在只读或配置有误的主机上照常工作。
	blogAccess *blogAccessLog // Blog visit log // 博客访问日志
	// blogReactions holds the like/dislike tallies and the run-total visit counter. Nil when no
	// storage directory is configured; every method tolerates that.
	//
	// blogReactions 保存赞/踩计数与累计访问计数。未配置存储目录时为 nil；每个方法都能容忍它。
	blogReactions *blogReactionLog  // Blog reactions and visit total // 博客反应与访问总数
	config        *ServiceConfig    // Service configuration // 服务配置
	markdown      goldmark.Markdown // Markdown renderer for the built-in blog // 内置博客的 Markdown 渲染器

	// Blog Q&A: cached published-note corpus and per-route pacing state.
	// 博客问答：已发布笔记语料缓存，以及各线路的节流状态。
	askMu      sync.Mutex
	askRuntime *askRuntime

	// askVectors holds the embedded corpus used by the semantic retrieval channel. Nil until
	// the first question triggers a build; every reader tolerates nil and falls back to BM25.
	// askVectors 保存语义检索通道所用的已嵌入语料。在首次提问触发构建之前为 nil；
	// 每个读取方都能容忍 nil，并回退到 BM25。
	askVectors *askVectorStore

	// askRetrievalSem caps concurrent retrieval pipelines. Created lazily by retrievalGate so a
	// width-0 value is never observed; see blog_ask_guard.go for why the cap exists and why it
	// must not cover generation.
	// askRetrievalSem 限制并发检索管线数。由 retrievalGate 惰性创建，因此不会观察到零容量；
	// 上限为何存在、以及为何绝不能覆盖生成阶段，见 blog_ask_guard.go。
	askRetrievalSem chan struct{}

	// blogSrc remembers the published-note source list the blog pages are built from. It is nil in
	// a service built field by field (the unit tests), which then reads straight through — a test
	// that changes a note between two calls has to see the change.
	//
	// blogSrc 记住博客页面赖以构建的已发布笔记来源清单。逐字段构造的服务（单元测试）里它为 nil，
	// 于是直接读穿——在两次调用之间改了笔记的测试必须看到变化。
	blogSrc *blogSourceCache

	// bodyImages remembers the pixel size of the images embedded in page bodies, so that giving an
	// <img> its width and height costs a stat rather than a database row and a file header on every
	// render. Zero-value usable; see blog_body_images.go.
	//
	// bodyImages 记住页面正文里嵌入图片的像素尺寸，这样给 <img> 补宽高在每次渲染时只花一次 stat，
	// 而不是一行数据库记录加一个文件头。零值即可用；见 blog_body_images.go。
	bodyImages bodyImageCache

	// Statistics buffer
	// 统计缓冲区
	bufferMu    sync.Mutex          // Buffer mutex // 缓冲区互斥锁
	statsBuffer map[int64]*aggStats // Stats buffer // 统计缓冲区
	ticker      *time.Ticker        // Sync ticker // 同步定时器
	stopCh      chan struct{}       // Stop channel // 停止信号
	doneCh      chan struct{}       // Done channel // 完成信号
}

// NewShareService creates ShareService instance
// blogDataDir returns the directory the blog keeps its runtime files in, or "" to disable them.
//
// An empty result disables the files rather than erroring: a service that cannot write them should
// still serve the blog.
//
// blogDataDir 返回博客存放运行时文件的目录；返回空串表示停用它们。
//
// 空结果会停用这些文件而不是报错：写不了它们的服务仍然应该能提供博客。
func blogDataDir(config *ServiceConfig) string {
	if config == nil {
		return ""
	}
	return config.BlogAccessLogDir
}

// newBlogMarkdown builds the goldmark instance every blog page renders through.
//
// It is a constructor rather than an expression inline in NewShareService so the syntax tests can
// render with the production configuration instead of a copy of it: a test that renders with its
// own goldmark proves nothing about the page the reader actually gets.
//
// newBlogMarkdown 构造每个博客页面渲染所用的 goldmark 实例。
//
// 它是构造函数而不是 NewShareService 里的内联表达式，这样语法测试就能用生产配置渲染，而不是用
// 它的一份副本：用自己搭的 goldmark 渲染的测试，证明不了读者真正拿到的页面是什么样。
func newBlogMarkdown() goldmark.Markdown {
	return goldmark.New(
		// The parser is built explicitly, and before any parser option is applied, because the
		// block parser list is the one thing this configuration changes: see
		// newBlogMarkdownParser. Options are applied in the order they are given, so this must
		// stay ahead of WithParserOptions.
		//
		// 解析器显式构造，且在任何解析器选项之前，因为块级解析器清单正是这套配置唯一改动的东西：
		// 见 newBlogMarkdownParser。选项按给出的顺序生效，因此它必须排在 WithParserOptions 之前。
		goldmark.WithParser(newBlogMarkdownParser()),
		// Extension set. Table / Linkify / TaskList come from goldmark's GFM set, but GFM
		// itself is not used because its Strikethrough treats a single "~" as a delimiter
		// (see strikethrough_extension.go); the rest are the Obsidian-facing additions:
		//
		//   DoubleStrikethrough  ~~strikethrough~~ with exactly two "~", so "1~2mm" stays text.
		//   CJK          soft line breaks between CJK characters do not become a space.
		//                Without it, a paragraph written one sentence per line renders with
		//                a stray space at every line end — the single most visible defect on
		//                a Chinese-language note.
		//   Footnote     [^1] references and their definitions.
		//   Typographer  curly quotes, em-dashes, ellipses.
		//   Mark         ==highlight== (the node renderer lives in mark_extension.go,
		//                because goldmark v1.8.6 has no highlight extension).
		//
		// 扩展集合。Table / Linkify / TaskList 来自 goldmark 的 GFM 集合，但不直接启用 GFM，
		// 因为它的 Strikethrough 把单个 "~" 也当定界符（见 strikethrough_extension.go）；
		// 其余是面向 Obsidian 的补充：
		//
		//   DoubleStrikethrough  ~~删除线~~ 只认恰好两个 "~"，因此「1~2mm」保持普通文本。
		//   CJK          中日韩字符之间的软换行不会变成空格。缺了它，逐句换行书写的段落
		//                会在每一行末尾多出一个空格 —— 这是中文笔记上最显眼的排版缺陷。
		//   Footnote     [^1] 脚注引用与定义。
		//   Typographer  弯引号、破折号、省略号。
		//   Mark         ==高亮==（节点渲染器在 mark_extension.go，
		//                因为 goldmark v1.8.6 没有高亮扩展）。
		goldmark.WithExtensions(
			extension.Table,
			extension.Linkify,
			extension.TaskList,
			DoubleStrikethrough,
			extension.CJK,
			extension.Footnote,
			extension.Typographer,
			Mark,
		),
		// AutoHeadingID gives every heading a slug, which is what makes the in-page
		// outline anchors work. goldmark does not emit heading ids by default.
		//
		// It is only a fallback here: the id generator is replaced per conversion through
		// blogHeadingIDOptions(), because goldmark's built-in one drops every multi-byte
		// character (on a Chinese vault each heading collapsed to "heading", "heading-1"…,
		// so inserting a heading renumbered all the ones after it). See blog_heading_ids.go.
		//
		// AutoHeadingID 为每个标题生成锚点 id，博客页的本页目录跳转依赖它；
		// goldmark 默认不会输出标题 id。
		//
		// 这里它只是兜底：id 生成器由 blogHeadingIDOptions() 在每次转换时替换，
		// 因为 goldmark 内置的那个会丢弃所有多字节字符（在中文仓库里每个标题都塌成
		// "heading"、"heading-1"……，插入一个标题就会让其后的所有标题重新编号）。
		// 详见 blog_heading_ids.go。
		goldmark.WithParserOptions(parser.WithAutoHeadingID(), blogBlockIDOptions()),
		// Required: the share pipeline rewrites attachment references into inline
		// <img src="/api/share/file?id=..."> tags. Without WithUnsafe the renderer drops
		// raw HTML, so every image in the note would silently disappear.
		// 必须开启：分享管线会把附件引用改写为内联 <img src="/api/share/file?id=..."> 标签，
		// 若不开启 WithUnsafe，渲染器会丢弃原始 HTML，笔记里的图片将全部消失。
		//
		// WithHardWraps makes a single newline render as <br>.
		//
		// This is what Obsidian does by default, and a note written there is written against
		// that expectation: one sentence per line, no blank lines. CommonMark instead folds a
		// single newline into a space, so every such note arrived as one solid block of text.
		// Measured on this vault: 69 of 114 published notes contain runs of soft-wrapped
		// lines, the worst with 192 of them — so this was not an edge case, it was the
		// majority of the blog rendering wrong.
		//
		// extension.CJK (above) only removes the stray space a soft break would insert
		// between two CJK characters. It does not turn the break into a line break, which is
		// why the two together were still one paragraph.
		//
		// Block constructs are unaffected: a newline between two list items, two table rows
		// or two paragraphs is block syntax, not a soft break. Only a wrap *inside* a
		// paragraph becomes a <br> — which is exactly the intent.
		//
		// 开启后单个换行会渲染为 <br>。
		//
		// 这正是 Obsidian 的默认行为，而在那里写的笔记就是照着这个预期写的：
		// 一句一行、不空行。CommonMark 则把单个换行折成一个空格，
		// 于是每一篇这样的笔记到来时都是一整块连在一起的文字。
		// 在这个仓库上实测：114 篇已发布笔记中有 69 篇含有软换行连续行，
		// 最严重的一篇有 192 处 —— 所以这不是边角情况，而是博客的大多数在渲染错误。
		//
		// 上面的 extension.CJK 只消除软换行在两个 CJK 字符之间插入的多余空格，
		// 并不会把换行变成换行 —— 这就是两者同时存在时仍是一段的原因。
		//
		// 块级结构不受影响：两个列表项、两行表格、两个段落之间的换行是块级语法而不是软换行。
		// 只有段落内部的折行会变成 <br>，而这正是本意。
		goldmark.WithRendererOptions(html.WithUnsafe(), html.WithHardWraps()),
	)
}

// newBlogMarkdownParser is the parser the blog renders with: goldmark's defaults, minus the
// indented code block parser.
//
// These notes are written in Obsidian, where a code block is a fenced block — ``` or ~~~ — and
// nothing else. CommonMark's second rule, "four leading spaces start a code block", is not
// something they are written against: it turned an indented list item inside a quote into a black
// scrolling CODE box, which is the defect this parser removes.
//
// Removing the parser alone would silently delete text, because a line indented by four columns is
// then claimed by no parser at all — every other default block parser refuses an indented line.
// So the slot it occupied is filled by blogIndentedLineParser, which renders such a line the way
// Obsidian does: a list item when it starts with a list marker, a paragraph otherwise.
//
// The inline parsers and paragraph transformers are goldmark's defaults, unchanged: this
// configuration is about one block parser, not about the inline syntax.
//
// newBlogMarkdownParser 是博客渲染所用的解析器：goldmark 的默认值，减去缩进代码块解析器。
//
// 这些笔记写在 Obsidian 里，那里的代码块只有围栏块——``` 或 ~~~——没有别的形式。CommonMark 的
// 第二条规则「行首四个空格开始一个代码块」并不是它们书写时依据的规则：它把引用框里一个缩进的
// 列表项变成了黑底横向滚动的 CODE 框，而本解析器要移除的正是这个缺陷。
//
// 只移除解析器会静默吞掉文字，因为缩进四列的行此后不被任何解析器认领——其余每个默认块级解析器
// 都拒绝缩进行。因此它腾出的位置由 blogIndentedLineParser 顶上，把那类行按 Obsidian 的样子
// 渲染：以列表标记开头就是列表项，否则就是段落。
//
// 行内解析器与段落转换器保持 goldmark 默认值不变：这套配置只关乎一个块级解析器，不关乎行内语法。
func newBlogMarkdownParser() parser.Parser {
	return parser.NewParser(
		parser.WithBlockParsers(blogBlockParsers()...),
		parser.WithInlineParsers(parser.DefaultInlineParsers()...),
		parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
	)
}

// blogBlockParsers is goldmark's default block parser list with the indented code block parser
// replaced, in place, by blogIndentedLineParser.
//
// The entry to replace is found by identity rather than by priority number: NewCodeBlockParser
// returns a package-level singleton, so the entry whose value is that same pointer is the one to
// swap. Matching on a priority would be a guess about goldmark's internals; matching on the parser
// itself is not, and if a future goldmark stops returning that singleton this function swaps
// nothing and the syntax tests fail loudly instead of quietly rendering code boxes again.
//
// blogBlockParsers 是 goldmark 默认块级解析器清单，其中缩进代码块解析器被 blogIndentedLineParser
// 原地替换。
//
// 要替换的那一项按同一性查找，而不是按优先级数字：NewCodeBlockParser 返回一个包级单例，因此
// 值等于该指针的那一项就是要换掉的那一项。按优先级匹配是对 goldmark 内部的猜测；按解析器本身
// 匹配则不是，而且如果将来某个 goldmark 不再返回那个单例，本函数就什么都不换，语法测试会大声
// 失败，而不是悄悄把代码框渲染回来。
func blogBlockParsers() []mdutil.PrioritizedValue {
	indented := parser.NewCodeBlockParser()
	all := parser.DefaultBlockParsers()
	out := make([]mdutil.PrioritizedValue, 0, len(all))
	for _, p := range all {
		if p.Value == indented {
			p.Value = newBlogIndentedLineParser()
		}
		out = append(out, p)
	}
	return out
}

// blogIndentedLineParser takes the slot the indented code block parser used to occupy.
//
// goldmark only offers this parser a line that is indented by four or more columns *relative to
// the containers already open* — exactly the line CommonMark would have made a code block. Every
// legitimate nesting level is claimed earlier by the list parsers, which run at a lower priority,
// so a nested list ("- A" / two spaces "- B" / four spaces "- C") never reaches this parser and
// cannot be disturbed by it.
//
// blogIndentedLineParser 占据缩进代码块解析器原来的位置。
//
// goldmark 只会把「相对于已打开容器缩进四列或更多」的行交给本解析器——正是 CommonMark 会做成
// 代码块的那种行。每一个合法的嵌套层级都更早地被列表解析器认领（它们优先级更低），因此像
// 「- A」/ 两格「- B」/ 四格「- C」这样的嵌套列表永远到不了本解析器，也就不可能被它破坏。
type blogIndentedLineParser struct {
	list parser.BlockParser
	para parser.BlockParser
}

// newBlogIndentedLineParser builds the parser with the two parsers it delegates to. They are the
// real ones, not reimplementations: a list item opened here is a list item in every respect.
//
// newBlogIndentedLineParser 用它所委托的两个解析器构造。它们是真正的解析器而不是复刻品：
// 在这里打开的列表项，在各方面都是一个列表项。
func newBlogIndentedLineParser() parser.BlockParser {
	return &blogIndentedLineParser{list: parser.NewListParser(), para: parser.NewParagraphParser()}
}

// Trigger is nil: this parser is a fallback, tried for every line after the triggered parsers had
// their chance.
//
// Trigger 为 nil：本解析器是兜底，在带触发字符的解析器都试过之后对每一行尝试。
func (b *blogIndentedLineParser) Trigger() []byte { return nil }

// CanInterruptParagraph is false: an open paragraph keeps its indented continuation lines, which
// is what lets a wrapped quote or a wrapped list item survive untouched.
//
// CanInterruptParagraph 为 false：已打开的段落保留它缩进的续行，正是这一点让折行的引用或折行的
// 列表项原样存活。
func (b *blogIndentedLineParser) CanInterruptParagraph() bool { return false }

// CanAcceptIndentedLine is true: this parser exists for exactly the lines every other default
// block parser refuses.
//
// CanAcceptIndentedLine 为 true：本解析器正是为其余每个默认块级解析器都拒绝的那些行而存在的。
func (b *blogIndentedLineParser) CanAcceptIndentedLine() bool { return true }

// Open turns one over-indented line into a list item or a paragraph.
//
// The indentation is consumed rather than reproduced: the content is handed to the list or the
// paragraph parser at the container's own column, so it stays inside the container that is
// already open instead of escaping it.
//
// Open 把一行过度缩进的内容变成列表项或段落。
//
// 缩进被吃掉而不是被复制：内容以容器自身的列交给列表或段落解析器，因此它留在已经打开的容器
// 内部，而不是逃到外面去。
func (b *blogIndentedLineParser) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	line, _ := reader.PeekLine()
	if mdutil.IsBlank(line) {
		return nil, parser.NoChildren
	}
	if width, _ := mdutil.IndentWidth(line, reader.LineOffset()); width < 4 {
		// Shallower than a code block, so this is not the case this parser is here for; the
		// paragraph parser behind it handles the line.
		//
		// 比代码块浅，因此不是本解析器要处理的情形；它后面的段落解析器会处理这一行。
		return nil, parser.NoChildren
	}
	first := mdutil.FirstNonSpacePosition(line)
	if first <= 0 {
		return nil, parser.NoChildren
	}
	reader.Advance(first)
	if rest, _ := reader.PeekLine(); blogStartsListMarker(rest) {
		return b.list.Open(parent, reader, pc)
	}
	return b.para.Open(parent, reader, pc)
}

// Continue dispatches on the node, because the node was created by the list or the paragraph
// parser and those are the parsers that know how to carry it forward.
//
// The one case it handles itself is a list item that follows another one: a line that still
// starts with a list marker belongs to a sibling item, not to the previous item's paragraph. The
// over-indentation it arrived with has already been consumed by the enclosing containers, so
// goldmark's own list item parser sees a line at its own content column and folds the marker into
// the paragraph as literal text — which is why "* 第三点" used to appear as a bare asterisk.
// Closing here lets the normal open path start the sibling item instead.
//
// Continue 按节点分派，因为节点是列表或段落解析器创建的，也只有它们知道如何把它继续下去。
//
// 它自己处理的唯一情形是一个列表项紧跟另一个列表项：仍然以列表标记开头的行属于同级项，
// 而不属于前一项的段落。它到来时携带的过度缩进已经被外层容器吃掉，因此 goldmark 自己的
// 列表项解析器看到的是一行落在自身内容列上的文字，会把标记当成字面量折进段落——
// 这正是「* 第三点」曾经以裸星号出现的原因。这里返回 Close，让常规开启路径去开同级项。
func (b *blogIndentedLineParser) Continue(node ast.Node, reader text.Reader, pc parser.Context) parser.State {
	if _, ok := node.(*ast.List); ok {
		if line, _ := reader.PeekLine(); blogStartsListMarker(line) {
			return parser.Close
		}
		return b.list.Continue(node, reader, pc)
	}
	return b.para.Continue(node, reader, pc)
}

// Close dispatches on the node for the same reason Continue does: the paragraph parser's Close is
// what trims the leading spaces and drops a paragraph that ended up empty.
//
// Close 与 Continue 同理按节点分派：段落解析器的 Close 才是去掉行首空格、并丢弃最终为空的段落的
// 那一步。
func (b *blogIndentedLineParser) Close(node ast.Node, reader text.Reader, pc parser.Context) {
	if _, ok := node.(*ast.List); ok {
		b.list.Close(node, reader, pc)
		return
	}
	b.para.Close(node, reader, pc)
}

// blogStartsListMarker reports whether a line begins with a bullet ("-", "*", "+") or an ordered
// ("1." / "1)") list marker, allowing up to three leading spaces the way CommonMark does.
//
// It is the same shape goldmark's own list parser accepts, which is what makes the delegation
// above safe: a line this function says yes to is a line the list parser will open.
//
// blogStartsListMarker 报告一行是否以无序（"-"、"*"、"+"）或有序（"1." / "1)"）列表标记开头，
// 并按 CommonMark 的规则允许最多三个前导空格。
//
// 它与 goldmark 自己的列表解析器接受的形状相同，这正是上面那次委托安全的原因：
// 本函数说「是」的行，列表解析器一定会打开。
func blogStartsListMarker(line []byte) bool {
	i := 0
	for i < len(line) && line[i] == ' ' {
		i++
	}
	if i > 3 || i >= len(line) {
		return false
	}
	switch line[i] {
	case '-', '*', '+':
		i++
	default:
		start := i
		for i < len(line) && line[i] >= '0' && line[i] <= '9' {
			i++
		}
		if i == start || i-start > 9 || i >= len(line) || (line[i] != '.' && line[i] != ')') {
			return false
		}
		i++
	}
	// A marker must be followed by a space or the end of the line; "**bold**" is not a list.
	//
	// 标记之后必须是空格或行尾；"**加粗**" 不是列表。
	if i < len(line) && line[i] != '\n' {
		if w, _ := mdutil.IndentWidth(line[i:], 0); w == 0 {
			return false
		}
	}
	return true
}

// NewShareService 创建 ShareService 实例
func NewShareService(repo domain.UserShareRepository, tokenManager pkgapp.TokenManager, noteRepo domain.NoteRepository, noteLinkRepo domain.NoteLinkRepository, fileRepo domain.FileRepository, vaultRepo domain.VaultRepository, ftsRepo domain.NoteFTSRepository, logger *zap.Logger, config *ServiceConfig) ShareService {
	s := &shareService{
		repo:         repo,
		tokenManager: tokenManager,
		blogAccess:   newBlogAccessLog(blogDataDir(config), logger),
		// The reaction file shares the blog's data directory. It is not "the access log directory"
		// in meaning, only in location: both are runtime state the blog owns, and adding a second
		// config knob for one small file would be a knob nobody would ever set differently.
		//
		// 反应文件与博客数据目录共用位置。它在含义上并不是「访问日志目录」，只是位置相同：
		// 两者都是博客自己的运行时状态，而为一个很小的文件增设第二个配置项，
		// 会是那个永远没人会设成不同值的配置项。
		blogReactions: newBlogReactionLog(blogDataDir(config), logger),
		blogSrc:       newBlogSourceCache(blogSourceCacheTTL),
		noteRepo:      noteRepo,
		noteLinkRepo:  noteLinkRepo,
		fileRepo:      fileRepo,
		vaultRepo:     vaultRepo,
		ftsRepo:       ftsRepo,
		logger:        logger,
		config:        config,
		markdown:      newBlogMarkdown(),
		statsBuffer:   make(map[int64]*aggStats),
		ticker:        time.NewTicker(5 * time.Minute),
		stopCh:        make(chan struct{}),
		doneCh:        make(chan struct{}),
	}

	go s.startFlushLoop()

	return s
}

// ShareGenerate generates and stores share token
// ShareGenerate 生成并存储分享 Token
func (s *shareService) ShareGenerate(ctx context.Context, uid int64, vaultName string, path string, pathHash string, password string, expireAt int64) (*dto.ShareCreateResponse, error) {
	// 1. Get VaultID
	// 1. 获取 VaultID
	vault, err := s.vaultRepo.GetByName(ctx, vaultName, uid)
	if err != nil {
		return nil, err
	}
	vaultID := vault.ID

	var resolvedResources = make(map[string][]string)
	var mainID int64
	var mainType string

	// 2. Determine type based on suffix
	// 2. 根据后缀判定类型
	isNote := strings.HasSuffix(strings.ToLower(path), ".md")

	if isNote {
		// Try looking up as Note
		// 尝试作为 Note 查找
		note, err := s.noteRepo.GetByPathHash(ctx, pathHash, vaultID, uid)
		if err == nil && note != nil && note.Action != domain.NoteActionDelete {
			mainID = note.ID
			mainType = "note"
			noteIDStr := strconv.FormatInt(note.ID, 10)
			resolvedResources["note"] = []string{noteIDStr}
			fileRefs, err := s.resolveSharedNoteFiles(ctx, uid, note.VaultID, note.Path, note.Content)
			if err != nil {
				s.logger.Warn("ShareGenerate resolveSharedNoteFiles failed", zap.Error(err), zap.String("notePath", note.Path))
			} else {
				// The article cover is authorized alongside the body's own references.
				//
				// Without this the cover breaks in a way that is very hard to diagnose: the blog
				// renders <img src="/api/share/file?id=…&share_token=…"> for the declared cover,
				// and /api/share/file authorizes against the share record's Resources — not
				// against the token. A cover picked from outside the article body is therefore
				// never in that list, so the image 403s while every body image works. Measured
				// before this fix: a note whose cover pointed at an unused vault image served a
				// broken cover and logged nothing at all.
				//
				// 封面与正文自身的引用一起被授权。
				//
				// 没有这一步，封面的失效方式极难诊断：博客为声明的封面渲染
				// <img src="/api/share/file?id=…&share_token=…">，而 /api/share/file 是按分享
				// 记录的 Resources 授权，不是按 token。因此从正文之外挑来的封面永远不在那份
				// 清单里，于是图片 403，而正文里每一张图都正常。修复前实测：一篇封面指向
				// 仓库中未被正文使用图片的笔记，封面是破的，而且什么都没记进日志。
				if ref, cover := parseBlogCover(note.Content, note.Path); cover != nil && fileRefs != nil {
					if file, cerr := s.resolveBlogCoverFile(ctx, uid, note.VaultID, note.Path, ref); cerr == nil && file != nil {
						fileRefs[file.Path] = file
					}
				}
				for _, file := range fileRefs {
					fileIDStr := strconv.FormatInt(file.ID, 10)
					// Avoid duplicate authorization
					// 避免重复授权
					if !util.Inarray(resolvedResources["file"], fileIDStr) {
						resolvedResources["file"] = append(resolvedResources["file"], fileIDStr)
					}
				}
			}
		} else {
			return nil, code.ErrorNoteNotFound.WithDetails("note not found: " + path)
		}
	} else {
		// Try looking up as File
		// 尝试作为 File 查找
		file, err := s.fileRepo.GetByPathHash(ctx, pathHash, vaultID, uid)
		if err == nil && file != nil && file.Action != domain.FileActionDelete {
			mainID = file.ID
			mainType = "file"
			fileIDStr := strconv.FormatInt(file.ID, 10)
			resolvedResources["file"] = []string{fileIDStr}
		} else {
			return nil, code.ErrorFileNotFound.WithDetails("file not found: " + path)
		}
	}

	// 3. Determine expiration time from client-supplied expireAt
	// 3. 根据客户端传入的 expireAt 确定过期时间
	// expiresAt zero value means the share never expires (expireAt <= 0)
	// expiresAt 零值表示分享永久有效（expireAt <= 0）
	var expiresAt time.Time
	if expireAt > 0 {
		expiresAt = time.Unix(expireAt, 0)
	}

	// pwdHash password bcrypt hash
	// pwdHash 密码 bcrypt 哈希值
	pwdHash := ""
	if password != "" {
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return nil, err
		}
		pwdHash = string(hash)
	}

	share := &domain.UserShare{
		UID:       uid,
		ResType:   mainType,
		ResID:     mainID,
		Resources: resolvedResources,
		Status:    1,
		ExpiresAt: expiresAt,
		Password:  pwdHash,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}

	// Reuse before create: if the same resource already has a share record (any status),
	// reuse that row instead of always revoking and inserting a fresh one.
	//
	// The old behaviour bumped the auto-increment SID, and the blog slug is uid.sid-hmac10 —
	// so every re-share broke every link ever sent out, reset the like/dislike counters, and
	// made RSS readers re-push the article. Reusing the row keeps the SID, and therefore the
	// slug, byte-for-byte stable across a cancel → re-share cycle.
	//
	// Semantics:
	//   - active row    → idempotent re-share: expiry refreshed per this request;
	//   - revoked row   → revive in place: same SID, ViewCount/ShortLink/CreatedAt preserved;
	//   - no row at all → create as before.
	// Resources are deliberately NOT rebuilt here: GetSharedNote merges the note's current
	// attachments into Resources on every render (mergeShareFileResources + UpdateResources),
	// so a reused share self-heals on first view — the same mechanism that already keeps an
	// edited note's newly added images working.
	//
	// 复用优先：同资源已有分享记录（不限状态）时复用该行，而不是永远撤销重建。
	//
	// 旧行为会推进自增 SID，而博客 slug 是 uid.sid-hmac10——每重复分享一次，所有发出去的
	// 链接就 404 一次，点赞/踩清零，RSS 阅读器还会把旧文当新文重推。复用同一行则 SID 不变，
	// 取消→再分享前后 slug 逐字符一致。
	//
	// 语义：
	//   - active 记录 → 幂等重入：有效期按本次请求刷新；
	//   - 已撤销记录 → 原地复活：SID 不变，ViewCount/ShortLink/CreatedAt 保留；
	//   - 无任何记录 → 照旧新建。
	// 这里刻意不重建 Resources：GetSharedNote 每次渲染都会把正文当前附件合并进 Resources
	//（mergeShareFileResources + UpdateResources），复用的分享首次被访问时自愈——与
	//「分享后编辑笔记加图仍能显示」是同一机制。
	existing, existingErr := s.repo.GetByResAnyStatus(ctx, uid, mainType, mainID)
	if existingErr != nil {
		if !errors.Is(existingErr, gorm.ErrRecordNotFound) {
			// 真实读错误仅记日志并按"无记录"处理，走新建，与旧行为一致
			// A real read error is logged and treated as "no record": fall through to create,
			// same as the old behaviour.
			s.logger.Warn("ShareGenerate GetByResAnyStatus failed", zap.Error(existingErr))
		}
		existing = nil
	}

	if existing != nil {
		// 再次分享=公开语义：清空遗留密码，并按本次请求重设有效期（零值=永久）。
		// Re-share means "publish publicly": drop any legacy password and apply this
		// request's expiry (zero time = never expires).
		if err := s.repo.ReviveShare(ctx, uid, existing.ID, expiresAt); err != nil {
			return nil, err
		}
		// A revived share changes what the blog publishes: it was gone, now it is back, and its
		// password may just have been cleared. Every cached index, article and slug table that
		// was built while it was gone is now wrong.
		//
		// 复活的分享改变了博客发布的内容：它曾经消失，现在回来了，而且密码可能刚被清空。
		// 在它消失期间构建的每一份缓存索引、文章与 slug 表现在都不对了。
		triggerBlogCacheInvalidate(uid)
		// The same write changes what the reading-audio pipeline should offer: the article is
		// public again, and its audio may have been produced for a password-protected version (or
		// never existed). That is a publication change, so the blog re-scans instead of trusting
		// an old row.
		//
		// 同一次写入也改变了听全文该提供什么：文章又公开了，而它的音频可能是为带密码的版本生成的
		// （或根本不存在）。这属于发布状态变更，因此博客重扫而不是相信旧行。
		go triggerBlogArticleChange(uid, "")

		// 4. Generate Token (using underlying SID encryption scheme)
		// 4. 生成 Token (使用底层 SID 加密方案)
		token, err := s.tokenManager.ShareGenerate(existing.ID, uid, existing.Resources)
		if err != nil {
			return nil, err
		}

		return &dto.ShareCreateResponse{
			ID:         mainID,
			Type:       mainType,
			Token:      token,
			IsPassword: false,
			ExpiresAt:  expiresAt,
			ShortLink:  existing.ShortLink,
		}, nil
	}

	if err := s.repo.Create(ctx, uid, share); err != nil {
		return nil, err
	}
	triggerBlogCacheInvalidate(uid)
	// A brand-new public share may already carry audio from a previous, cancelled publication;
	// it must be marked stale so a later run regenerates it if the text moved on.
	//
	// 一条全新的公开分享可能带着上一次取消发布时的音频；它必须被标为过期，使后续运行在正文有变时
	// 重新生成。
	go triggerBlogArticleChange(uid, "")

	// 4. Generate Token (using underlying SID encryption scheme)
	// 4. 生成 Token (使用底层 SID 加密方案)
	token, err := s.tokenManager.ShareGenerate(share.ID, uid, resolvedResources)
	if err != nil {
		return nil, err
	}

	return &dto.ShareCreateResponse{
		ID:         mainID,
		Type:       mainType,
		Token:      token,
		IsPassword: pwdHash != "",
		ExpiresAt:  expiresAt,
		ShortLink:  share.ShortLink,
	}, nil
}

// VerifyShare verifies share token and its status
// VerifyShare 验证分享 Token 及其状态
func (s *shareService) VerifyShare(ctx context.Context, token string, rid string, rtp string, password string) (*pkgapp.ShareEntity, error) {
	return s.verifyShare(ctx, token, rid, rtp, password, true)
}

// verifyShare is VerifyShare with the two behaviours a caller may need to switch off: recording a
// view, and refusing a stable blog file token.
//
// recordView is false on the blog article path. That page is a public document a crawler may fetch
// on every revalidation; counting each render as a reader visit would inflate the counter with
// machines and with the same reader reloading. The /share/... page keeps recording, because there
// a visit really is a visit.
//
// verifyShare 是 VerifyShare 加上两个调用方可能需要关掉的行为：记录访问，以及拒绝稳定博客文件令牌。
//
// recordView 在博客文章路径上为 false。那是一个公开文档，爬虫每次重新校验都可能来取；把每次渲染
// 都算成一次读者访问，会让计数里混进机器和同一个读者的反复刷新。/share/... 页面继续记录，
// 因为在那里一次访问确实是一次访问。
func (s *shareService) verifyShare(ctx context.Context, token string, rid string, rtp string, password string, recordView bool) (*pkgapp.ShareEntity, error) {
	entity, err := s.tokenManager.ShareParse(token)

	// A stable blog file token is not a share token: it carries no expiry and no resources, and
	// it is only ever valid for one file. It is accepted here — rather than only in the file
	// handler — because the share-token middleware runs VerifyShare before any handler does, so a
	// token rejected here never reaches the code that would accept it.
	//
	// 稳定博客文件令牌不是分享令牌：它不带过期时间、不带资源清单，且只对某一个文件有效。
	// 在这里接受它——而不是只在文件处理器里——是因为分享令牌中间件先于任何处理器调用 VerifyShare，
	// 在这里被拒的令牌根本到不了会接受它的代码。
	stableFile := false
	stableFileID := int64(0)
	if err != nil {
		if sid, uid, fileID, ok := pkgapp.ParseStableBlogFileToken(token, s.stableFileTokenSecret()); ok &&
			rtp == "file" && rid == strconv.FormatInt(fileID, 10) {
			entity = &pkgapp.ShareEntity{SID: sid, UID: uid}
			stableFile = true
			stableFileID = fileID
		} else {
			return nil, err
		}
	}

	share, err := s.repo.GetByID(ctx, entity.UID, entity.SID)

	if err != nil {
		return nil, err
	}

	if share.Status != 1 {
		return nil, domain.ErrShareCancelled
	}

	// Zero ExpiresAt means the share never expires; otherwise reject once past the deadline
	// ExpiresAt 为零值表示分享永久有效；否则超过截止时间即拒绝访问
	if !share.ExpiresAt.IsZero() && time.Now().After(share.ExpiresAt) {
		return nil, domain.ErrShareExpired
	}

	if stableFile {
		// A stable file token is only ever minted for a public share's body image. If the share
		// has since been given a password, the image must stop being readable: the reader who
		// once had the article no longer has the right to its attachments.
		//
		// 稳定文件令牌只为公开分享的正文图片签发。若该分享后来被加上密码，图片必须立刻不再可读：
		// 曾经拿到文章的人，不再有读取其附件的权利。
		if !isBlogPublicShare(share) {
			return nil, domain.ErrShareCancelled
		}
		if !s.shareAuthorizesFile(ctx, share, stableFileID) {
			return nil, domain.ErrShareCancelled
		}
		entity.Resources = share.Resources
		// An image fetch is not a page view; counting it would turn one reader into fifteen.
		// 取一张图不是一次页面访问；把它算进去会把一个读者变成十五个。
		return entity, nil
	}

	// Add password verification logic with upgrade support
	// 增加密码校验与升级逻辑
	if share.Password != "" {
		// The brute-force delay belongs here and only here. It exists to make guessing a
		// password expensive; a public share has no password to guess, so sleeping before its
		// check bought nothing and cost every blog article render 100 ms — on the hot path of
		// every page, image and feed entry.
		//
		// 防爆破延迟只属于这里。它的存在是让猜密码变贵；公开分享没有密码可猜，
		// 在它的校验之前睡眠什么也没换来，却让每次博客文章渲染多花 100 ms——
		// 而那是每个页面、每张图、每条订阅条目的热路径。
		time.Sleep(time.Millisecond * 100)

		if password == "" {
			return nil, domain.ErrSharePasswordRequired
		}

		// 1. Try bcrypt verification first
		// 1. 优先尝试 bcrypt 验证
		err := bcrypt.CompareHashAndPassword([]byte(share.Password), []byte(password))
		if err != nil {
			// 2. If it fails and the stored hash length is 32, it might be the old MD5 hash
			// 2. 如果验证失败且存储的哈希长度为 32，可能为旧的 MD5 哈希
			if len(share.Password) == 32 {
				if util.EncodeMD5(password) == share.Password {
					// 3. Verification succeeds, silently upgrade the password hash to bcrypt in a background goroutine
					// 3. 验证成功，在后台协程中将密码哈希静默升级为 bcrypt
					//
					// safego.Go, not a bare goroutine: this runs inside a request handler that any
					// holder of an old share link can reach, and an unrecovered panic here kills
					// the process rather than failing one request. The work is a bcrypt call plus
					// one SQL update — small, but it is on a path the public can trigger, and the
					// cost of being wrong is the whole blog.
					//
					// 用 safego.Go 而不是裸协程：这段代码跑在任何持有旧分享链接的人都能到达的请求
					// 处理器里，此处未被 recover 的 panic 会终止进程，而不是让一个请求失败。
					// 它的工作只是一次 bcrypt 加一条 SQL 更新——很小，但它位于公众可触发的路径上，
					// 判断错的代价是整个博客。
					shareID, shareUID := share.ID, share.UID
					safego.Go(s.logger, func() {
						newHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
						if err == nil {
							// Update password hash in db, using background context to prevent cancellation
							// 在 db 中更新密码哈希，使用后台 context 避免因请求结束被取消
							_ = s.repo.UpdatePassword(context.Background(), shareUID, shareID, string(newHash))
						}
					})
				} else {
					return nil, domain.ErrSharePasswordInvalid
				}
			} else {
				return nil, domain.ErrSharePasswordInvalid
			}
		}
	}

	entity.Resources = share.Resources

	ids, ok := share.Resources[rtp]
	if !ok {
		return nil, domain.ErrShareCancelled // Match type mismatch // 资源类型不匹配
	}

	authorized := false
	for _, id := range ids {
		if id == rid {
			authorized = true
			break
		}
	}

	if !authorized {
		return nil, domain.ErrShareCancelled // Resource not authorized // 资源未授权
	}

	// In-memory record access statistics (delayed 5 minutes update)
	// 内存记录访问统计 (延迟 5 分钟更新)
	if recordView {
		s.RecordView(share.UID, share.ID)
	}

	return entity, nil
}

// RecordView aggregates access statistics in memory
// RecordView 在内存中聚合访问统计
func (s *shareService) RecordView(uid int64, id int64) {
	s.bufferMu.Lock()
	defer s.bufferMu.Unlock()

	stats, ok := s.statsBuffer[id]
	if !ok {
		stats = &aggStats{
			uid: uid,
		}
		s.statsBuffer[id] = stats
	}
	stats.viewCount++
	stats.lastViewedAt = time.Now()
}

// startFlushLoop starts periodic synchronization goroutine
// startFlushLoop 启动定时同步协程
func (s *shareService) startFlushLoop() {
	defer close(s.doneCh)
	for {
		select {
		case <-s.ticker.C:
			s.flush()
		case <-s.stopCh:
			s.flush()
			return
		}
	}
}

// flush synchronizes incremental totals in memory to database
// flush 将内存中的增量合计同步到数据库
func (s *shareService) flush() {
	s.bufferMu.Lock()
	if len(s.statsBuffer) == 0 {
		s.bufferMu.Unlock()
		return
	}
	tempBuffer := s.statsBuffer
	s.statsBuffer = make(map[int64]*aggStats)
	s.bufferMu.Unlock()

	ctx := context.Background()
	for id, stats := range tempBuffer {
		if err := s.repo.UpdateViewStats(ctx, stats.uid, id, stats.viewCount, stats.lastViewedAt); err != nil {
			s.logger.Error("failed to flush user_share stats", zap.Int64("id", id), zap.Error(err))
		}
	}
}

// StopShare revokes a share
// StopShare 撤销分享
func (s *shareService) StopShare(ctx context.Context, uid int64, id int64) error {
	if err := s.repo.UpdateStatus(ctx, uid, id, domain.UserShareStatusRevoked); err != nil {
		return err
	}
	// The article must leave the blog now, not in five minutes when the cache happens to expire.
	// 文章必须立刻从博客消失，而不是等缓存碰巧在五分钟后过期。
	triggerBlogCacheInvalidate(uid)
	// A publication change is also a cancellation: a queued generation for an article that just
	// became private must be dropped before it spends minutes of the synthesizer on audio nobody
	// may hear, and its published files must stop being served.
	//
	// 发布状态变更也是一次取消：刚变成私密的文章在队列里的生成任务必须在它花掉合成器几分钟、
	// 产出没人能听的音频之前被丢掉，而它已发布的文件也必须停止被提供。
	go triggerBlogArticleChange(uid, "")
	return nil
}

// UpdateSharePassword updates password and expiration time for a share
// UpdateSharePassword 更新分享的密码与过期时间
func (s *shareService) UpdateSharePassword(ctx context.Context, uid int64, vaultName string, path string, pathHash string, password string, expireAt int64) error {
	// 1. Get VaultID
	vault, err := s.vaultRepo.GetByName(ctx, vaultName, uid)
	if err != nil {
		return err
	}
	if vault == nil {
		return code.ErrorVaultNotFound
	}

	// 2. Get UserShare by resource
	share, err := s.repo.GetByPath(ctx, uid, vault.ID, pathHash)
	if err != nil {
		return err
	}
	if share == nil {
		return code.ErrorShareNotFound
	}

	pwdHash := ""
	if password != "" {
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		pwdHash = string(hash)
	}
	if err := s.repo.UpdatePassword(ctx, uid, share.ID, pwdHash); err != nil {
		return err
	}

	// expiresAt zero value means the share never expires (expireAt <= 0)
	// expiresAt 零值表示分享永久有效（expireAt <= 0）
	var expiresAt time.Time
	if expireAt > 0 {
		expiresAt = time.Unix(expireAt, 0)
	}
	if err := s.repo.UpdateExpiresAt(ctx, uid, share.ID, expiresAt); err != nil {
		return err
	}
	// Setting a password turns a public article into a private page and clearing one does the
	// reverse, so this is a publication change, not a settings tweak.
	//
	// 设置密码会把公开文章变成私密页面，清空密码则相反，因此这是发布状态的改变，不是设置调整。
	triggerBlogCacheInvalidate(uid)
	// A publication change is also a cancellation: a queued generation for an article that just
	// became private must be dropped before it spends minutes of the synthesizer on audio nobody
	// may hear, and its published files must stop being served.
	//
	// 发布状态变更也是一次取消：刚变成私密的文章在队列里的生成任务必须在它花掉合成器几分钟、
	// 产出没人能听的音频之前被丢掉，而它已发布的文件也必须停止被提供。
	go triggerBlogArticleChange(uid, "")
	return nil
}

// ListShares lists all shares of a user with sorting, pagination and fills in resource titles.
// allowedVaults is the token's vault allowlist ("" means unrestricted); shares of other
// vaults are filtered out so a restricted token cannot read them (#458).
// ListShares 列出用户的所有分享，支持排序、分页，并填充资源标题。
// allowedVaults 为令牌的笔记库白名单（"" 表示不限制），其它库的分享会被过滤，
// 受限令牌无法读到（#458）。
func (s *shareService) ListShares(ctx context.Context, uid int64, sortBy string, sortOrder string, vault string, includeRevoked bool, pager *pkgapp.Pager, allowedVaults string) ([]*dto.ShareListItem, int, error) {
	// The filtered list is a different query, not a post-filter: paging a filtered view by
	// fetching a page of unfiltered rows and then dropping some would return short pages and a
	// total that does not match the list.
	//
	// 过滤视图是另一条查询，而不是事后过滤：先取一页未过滤的行再丢掉一部分，会返回不满的页
	// 以及一个与列表对不上的总数。
	filtered := strings.TrimSpace(vault) != "" || includeRevoked

	var shares []*domain.UserShare
	var count int
	if filtered {
		count64, err := s.repo.CountByUIDFiltered(ctx, uid, vault, includeRevoked)
		if err != nil {
			return nil, 0, err
		}
		count = int(count64)
		if count == 0 {
			return []*dto.ShareListItem{}, 0, nil
		}
		shares, err = s.repo.ListByUIDFiltered(ctx, uid, vault, includeRevoked, pager.Page, pager.PageSize)
		if err != nil {
			return nil, 0, err
		}
	} else {
		count64, err := s.repo.CountByUID(ctx, uid)
		if err != nil {
			return nil, 0, err
		}
		count = int(count64)

		if count == 0 {
			return []*dto.ShareListItem{}, 0, nil
		}

		// 2. 获取分页数据
		shares, err = s.repo.ListByUID(ctx, uid, sortBy, sortOrder, pkgapp.GetPageOffset(pager.Page, pager.PageSize), pager.PageSize)
		if err != nil {
			return nil, 0, err
		}
	}

	// 3. 受限令牌：先解析每条分享所属的笔记库，过滤掉白名单之外的分享（#458）
	// 3. Restricted token: resolve each share's vault first, drop shares outside the allowlist (#458)
	if allowedVaults != "" {
		kept := make([]*domain.UserShare, 0, len(shares))
		for _, share := range shares {
			vaultName, err := s.shareVaultName(ctx, uid, share)
			if err != nil {
				s.logger.Warn("ListShares: resolve share vault failed", zap.Int64("shareId", share.ID), zap.Error(err))
				continue
			}
			if util.VerifyVaultAccess(allowedVaults, vaultName) {
				kept = append(kept, share)
			}
		}
		shares = kept
		count = len(shares)
	}

	items := make([]*dto.ShareListItem, 0, len(shares))

	// Collect noteIDs and fileIDs in bulk to avoid N+1 queries
	// 批量收集 noteIDs 和 fileIDs，避免 N+1 查询
	var noteIDs, fileIDs []int64
	for _, share := range shares {
		switch share.ResType {
		case "note":
			noteIDs = append(noteIDs, share.ResID)
		case "file":
			fileIDs = append(fileIDs, share.ResID)
		}
	}

	// Batch query notes and build id→note map
	// 批量查询 notes，建立 id→note 映射
	noteMap := make(map[int64]*domain.Note)
	if len(noteIDs) > 0 {
		notes, err := s.noteRepo.ListByIDs(ctx, noteIDs, uid)
		if err != nil {
			s.logger.Warn("ListShares: batch query notes failed", zap.Error(err))
		} else {
			for _, n := range notes {
				noteMap[n.ID] = n
			}
		}
	}

	fileMap := make(map[int64]*domain.File)
	if len(fileIDs) > 0 {
		files, err := s.fileRepo.ListByIDs(ctx, fileIDs, uid)
		if err != nil {
			s.logger.Warn("ListShares: batch query files failed", zap.Error(err))
		} else {
			for _, f := range files {
				fileMap[f.ID] = f
			}
		}
	}

	// Query vault names on demand with local cache (vault count is always small)
	// 查询 vault 名称（vault 数量极少，按需缓存）
	vaultNameCache := make(map[int64]string)

	for _, share := range shares {
		item := &dto.ShareListItem{
			ID:           share.ID,
			UID:          share.UID,
			Resources:    share.Resources,
			Status:       share.Status,
			ViewCount:    share.ViewCount,
			LastViewedAt: share.LastViewedAt,
			ExpiresAt:    share.ExpiresAt,
			ShortLink:    share.ShortLink,
			CreatedAt:    share.CreatedAt,
			UpdatedAt:    share.UpdatedAt,
			IsPassword:   share.Password != "",
		}

		// Generate Token and concatenate URL /ResID/token
		// 生成 Token 并拼接 URL /ResID/token
		token, err := s.tokenManager.ShareGenerate(share.ID, uid, share.Resources)
		if err == nil {
			item.URL = "/share/" + strconv.FormatInt(share.ResID, 10) + "/" + token
		}

		// Fill title from preloaded maps, no extra DB queries
		// 从预加载的 map 中回填标题，无额外查询
		switch share.ResType {
		case "note":
			if note, ok := noteMap[share.ResID]; ok && note.Action != domain.NoteActionDelete {
				item.Title = strings.TrimSuffix(filepath.Base(note.Path), ".md")
				item.NotePath = note.Path
				if name, ok := vaultNameCache[note.VaultID]; ok {
					item.VaultName = name
				} else if v, err := s.vaultRepo.GetByID(ctx, note.VaultID, uid); err == nil && v != nil {
					vaultNameCache[note.VaultID] = v.Name
					item.VaultName = v.Name
				}
			}
		case "file":
			if file, ok := fileMap[share.ResID]; ok {
				item.Title = filepath.Base(file.Path)
			}
		}

		// The blog address of an active public note share, so a management client can offer
		// "open the article" without re-deriving the slug. A private share has no public page,
		// so it gets neither field — emitting a URL that 404s would be worse than emitting none.
		//
		// 有效公开笔记分享的博客地址，使管理端不必自行推导 slug 就能提供「打开文章」。
		// 私密分享没有公开页面，因此两个字段都不给——给出一个会 404 的地址比不给更糟。
		if share.ResType == "note" && isBlogPublicShare(share) {
			item.BlogSlug = s.BuildLocalShortLink(uid, share.ID)
			item.BlogURL = "/blog/" + item.BlogSlug
		}

		items = append(items, item)
	}

	return items, count, nil
}

// GetShareVaultName resolves the vault name a share's main resource belongs to
// GetShareVaultName 解析分享主资源所属的笔记库名称
func (s *shareService) GetShareVaultName(ctx context.Context, uid int64, id int64) (string, error) {
	share, err := s.repo.GetByID(ctx, uid, id)
	if err != nil {
		return "", err
	}
	if share == nil {
		return "", code.ErrorShareNotFound
	}
	return s.shareVaultName(ctx, uid, share)
}

// shareVaultName resolves which vault a share's main resource (note or file) belongs to
// shareVaultName 解析分享主资源（笔记或文件）所属的笔记库
func (s *shareService) shareVaultName(ctx context.Context, uid int64, share *domain.UserShare) (string, error) {
	switch share.ResType {
	case "note":
		note, err := s.noteRepo.GetByID(ctx, share.ResID, uid)
		if err != nil {
			return "", err
		}
		if note == nil {
			return "", code.ErrorNoteNotFound
		}
		vault, err := s.vaultRepo.GetByID(ctx, note.VaultID, uid)
		if err != nil {
			return "", err
		}
		if vault == nil {
			return "", code.ErrorVaultNotFound
		}
		return vault.Name, nil
	case "file":
		file, err := s.fileRepo.GetByID(ctx, share.ResID, uid)
		if err != nil {
			return "", err
		}
		if file == nil {
			return "", code.ErrorFileNotFound
		}
		vault, err := s.vaultRepo.GetByID(ctx, file.VaultID, uid)
		if err != nil {
			return "", err
		}
		if vault == nil {
			return "", code.ErrorVaultNotFound
		}
		return vault.Name, nil
	default:
		return "", code.ErrorInvalidParams.WithDetails("unknown share res type: " + share.ResType)
	}
}

// GetShareByPath retrieves share info by path
// GetShareByPath 根据路径获取分享信息
func (s *shareService) GetShareByPath(ctx context.Context, uid int64, vaultName string, pathHash string) (*domain.UserShare, error) {
	vault, err := s.vaultRepo.GetByName(ctx, vaultName, uid)
	if err != nil {
		return nil, err
	}

	resID := int64(0)
	resType := ""

	// Check if it's a note or file
	note, err := s.noteRepo.GetByPathHash(ctx, pathHash, vault.ID, uid)
	if err == nil && note != nil {
		resID = note.ID
		resType = "note"
	} else {
		file, err := s.fileRepo.GetByPathHash(ctx, pathHash, vault.ID, uid)
		if err == nil && file != nil {
			resID = file.ID
			resType = "file"
		}
	}

	if resID == 0 {
		return nil, code.ErrorFileNotFound
	}

	// Use precision index query instead of iterating list
	// 使用精确索引查询，替代遍历列表
	share, err := s.repo.GetByRes(ctx, uid, resType, resID)
	if err != nil {
		return nil, code.ErrorFileNotFound // No active share found
	}

	return share, nil
}

// CreateShortLink generates a short link for a share record
// CreateShortLink 为分享记录生成短链
// localShortLinkSecret derives the HMAC key used to sign built-in short links.
// It is sourced from security.share-token-key, so no extra configuration is required.
// Note: changing share-token-key invalidates previously issued short links, exactly as it
// already does for share tokens.
// localShortLinkSecret 派生内置短链的 HMAC 签名密钥，来源为 security.share-token-key，
// 因此无需新增配置；注意修改 share-token-key 会使既有短链失效（与分享 Token 行为一致）。
func (s *shareService) localShortLinkSecret() []byte {
	key := ""
	if s.config != nil {
		key = s.config.App.ShortLink.SigKey
	}
	if key == "" {
		key = "fns"
	}
	return []byte(key + "_shortlink_v1")
}

// localShortLinkSig returns the hex HMAC of a short link payload.
// localShortLinkSig 返回短链载荷的十六进制 HMAC。
func (s *shareService) localShortLinkSig(payload string) string {
	h := hmac.New(sha256.New, s.localShortLinkSecret())
	h.Write([]byte(payload))
	return hex.EncodeToString(h.Sum(nil))
}

// localShortLinkSigWith returns the hex HMAC of a payload under an explicit key, using the same
// derivation localShortLinkSecret applies to the live key.
//
// localShortLinkSigWith 用显式密钥返回载荷的十六进制 HMAC，派生方式与 localShortLinkSecret
// 对当前密钥所做的完全一致。
func localShortLinkSigWith(key, payload string) string {
	h := hmac.New(sha256.New, []byte(key+"_shortlink_v1"))
	h.Write([]byte(payload))
	return hex.EncodeToString(h.Sum(nil))
}

// verifyLocalShortLinkSig reports whether sig signs payload, accepting the rotated-away key as a
// fallback.
//
// The fallback exists for one reason: rotating the short-link key would otherwise 404 every slug
// already distributed — 127 articles' worth of links in this vault alone. It is deliberately
// narrow. The old key is only consulted when it is configured, only for verification (nothing is
// ever signed with it), and only for shares at or below legacy-max-share-id when that bound is
// set — so a share created after the rotation cannot be protected by a key that may have leaked.
//
// verifyLocalShortLinkSig 判断 sig 是否为 payload 的签名，并接受轮换掉的旧密钥作为回退。
//
// 回退只为一个理由存在：否则轮换短链密钥会让每一个已分发出去的 slug 都 404——仅本仓库就有
// 127 篇文章的链接。它刻意很窄：只有配置了旧密钥才会去查它，它只用于验签（绝不用它签发），
// 并且在设置了 legacy-max-share-id 时只对 sid 不超过该值的分享生效——因此轮换之后新建的分享
// 不可能被一个可能已经泄露的密钥保护。
func (s *shareService) verifyLocalShortLinkSig(payload, sig string) bool {
	if len(sig) != 10 || strings.ContainsAny(payload, "/?#") {
		return false
	}
	if hmac.Equal([]byte(sig), []byte(s.localShortLinkSig(payload)[:10])) {
		return true
	}

	legacyKey, maxSID := "", int64(0)
	if s.config != nil {
		legacyKey = strings.TrimSpace(s.config.App.ShortLink.LegacySigKey)
		maxSID = s.config.App.ShortLink.LegacyMaxShareID
	}
	if legacyKey == "" {
		return false
	}
	if maxSID > 0 {
		parts := strings.Split(payload, ".")
		if len(parts) != 2 {
			return false
		}
		sid, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || sid <= 0 || sid > maxSID {
			return false
		}
	}
	return hmac.Equal([]byte(sig), []byte(localShortLinkSigWith(legacyKey, payload)[:10]))
}

// BuildLocalShortLink builds the slug of a built-in short link (uid.sid-hmac10).
// BuildLocalShortLink 生成内置短链 slug（uid.sid-hmac10）。
func (s *shareService) BuildLocalShortLink(uid int64, sid int64) string {
	payload := fmt.Sprintf("%d.%d", uid, sid)
	return payload + "-" + s.localShortLinkSig(payload)[:10]
}

// ResolveLocalShortLink resolves a built-in short link slug to the current share URL.
// A fresh token is issued on every visit, so the short link keeps working as long as the
// share itself is active — including after the original share token has expired.
// ResolveLocalShortLink 解析内置短链 slug 并返回当前分享地址。每次访问都会重新签发令牌，
// 因此只要分享记录本身有效，短链就一直可用——包括原分享令牌过期之后。
func (s *shareService) ResolveLocalShortLink(ctx context.Context, slug string, baseURL string) (string, error) {
	// Resolution goes through parseLocalShortLink rather than repeating the signature check, so
	// the legacy-key fallback covers the short-link redirect and the blog article route alike.
	// A slug that resolves in one place and 404s in the other would be the worst of both.
	//
	// 解析走 parseLocalShortLink 而不是重抄一遍验签，这样旧密钥回退同时覆盖短链跳转与博客文章路由。
	// 一个 slug 在一处能解析、在另一处 404，会是两种结果里最糟的那种。
	uid, sid, err := s.parseLocalShortLink(slug)
	if err != nil {
		return "", err
	}

	share, err := s.repo.GetByID(ctx, uid, sid)
	if err != nil || share == nil {
		return "", code.ErrorShareNotFound
	}
	if share.Status != domain.UserShareStatusActive {
		return "", domain.ErrShareCancelled
	}
	if !share.ExpiresAt.IsZero() && time.Now().After(share.ExpiresAt) {
		return "", domain.ErrShareExpired
	}

	token, err := s.tokenManager.ShareGenerate(share.ID, uid, share.Resources)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/share/%d/%s", strings.TrimRight(baseURL, "/"), share.ResID, token), nil
}

// isShareUsable is the method form of the package-level rule, kept so the existing call sites
// keep reading naturally. There is exactly one implementation; this only forwards.
//
// isShareUsable 是那条包级规则的方法形态，保留它只为让既有调用点读起来自然。
// 实现只有一份，这里仅转发。
func (s *shareService) isShareUsable(sh *domain.UserShare) bool { return isShareUsable(sh) }

// ── Stable blog file tokens ──────────────────────────────────────────────────────────────────
// ── 稳定的博客文件令牌 ──────────────────────────────────────────────────────────────────────

// stableFileTokenSecret is the key the blog signs its body-image tokens with.
//
// It is derived from the same share-token key the short links use, so rotating that key rotates
// this one too — and rotating it invalidates every previously emitted image URL, which is the
// intended consequence of a key rotation, not an accident.
//
// stableFileTokenSecret 是博客给正文图片令牌签名所用的密钥。
//
// 它由短链所用的同一个分享令牌密钥派生，因此轮换那个密钥也会轮换这个——而轮换会使此前发出的
// 每个图片地址失效，这是密钥轮换的预期后果，不是意外。
func (s *shareService) stableFileTokenSecret() string {
	key := ""
	if s.config != nil {
		key = s.config.App.ShortLink.SigKey
	}
	return pkgapp.BlogFileTokenSecret(key)
}

// blogBodyImages builds the two URLs every body image needs on a public article.
//
// The design is a double track. src is a 1600px q85 WebP served from a persistent disk cache,
// which is what makes an article with fifteen photographs readable on a slow link. origin is the
// untouched original, kept in data-origin-src so the lightbox can swap it in after the reader has
// already seen something — no white flash, and full detail on demand.
//
// Both URLs carry a stable token rather than the share token: the share token expires (30 days by
// default) while the page that embeds these URLs may be cached for a year, so an expiring token
// inside it would eventually break every image on every cached page.
//
// blogBodyImages 为公开文章的每张正文图片构造两个地址。
//
// 设计是双轨。src 是由持久磁盘缓存提供的 1600px q85 WebP，正是它让一篇有十五张照片的文章
// 在慢速链路上可读。origin 是未经处理的原图，放在 data-origin-src 里，使灯箱能在读者已经看到
// 东西之后再换上——没有白屏，需要时又是全画质。
//
// 两个地址都携带稳定令牌而不是分享令牌：分享令牌会过期（默认 30 天），而嵌入这些地址的页面
// 可能被缓存一年，里面的过期令牌最终会让每个被缓存页面上的每张图都失效。
type blogBodyImages struct {
	sid    int64
	uid    int64
	secret string
}

// revision is the cache-busting value for one file: its mtime, or its content hash when the
// mtime is unknown. It is what lets the image cache be immutable for a year — the URL changes
// when the bytes do.
//
// revision 是某个文件的缓存击穿值：mtime，mtime 未知时用内容哈希。正是它让图片缓存可以
// 一年不可变——字节一变，地址就变。
func (b *blogBodyImages) revision(file *domain.File) string {
	if file == nil {
		return ""
	}
	if file.Mtime > 0 {
		return strconv.FormatInt(file.Mtime, 10)
	}
	if h := strings.TrimSpace(file.ContentHash); h != "" {
		if len(h) > 16 {
			h = h[:16]
		}
		return h
	}
	return ""
}

// passthrough reports whether a file must be served as-is rather than re-encoded.
//
// A GIF that is re-encoded loses its animation and an SVG that is rasterised loses the property
// that makes it worth using — it stays sharp at any size. Both therefore point straight at the
// original file.
//
// passthrough 判断某个文件必须原样投递而不是重新编码。
//
// 被重新编码的 GIF 会失去动画，被栅格化的 SVG 会失去它值得使用的那个性质——任意尺寸下都清晰。
// 因此两者直接指向原文件。
func (b *blogBodyImages) passthrough(file *domain.File) bool {
	if file == nil {
		return false
	}
	switch strings.ToLower(filepath.Ext(file.Path)) {
	case ".svg", ".gif":
		return true
	}
	return false
}

// token mints the stable token for one file of this share.
// token 为这条分享的某个文件签发稳定令牌。
func (b *blogBodyImages) token(file *domain.File) string {
	return pkgapp.GenerateStableBlogFileToken(b.sid, b.uid, file.ID, b.secret)
}

// originURL is the untouched original file.
// originURL 是未经处理的原文件。
func (b *blogBodyImages) originURL(file *domain.File) string {
	if file == nil {
		return ""
	}
	u := "/api/share/file?id=" + strconv.FormatInt(file.ID, 10) +
		"&share_token=" + url.QueryEscape(b.token(file))
	if v := b.revision(file); v != "" {
		u += "&v=" + url.QueryEscape(v)
	}
	return u
}

// srcURL is what the <img> should load: the cached WebP, or the original for a format that must
// not be re-encoded.
// srcURL 是 <img> 应当加载的地址：缓存 WebP，或对于不可重新编码的格式则是原图。
func (b *blogBodyImages) srcURL(file *domain.File) string {
	if file == nil {
		return ""
	}
	if b.passthrough(file) {
		return b.originURL(file)
	}
	u := "/blog/img?id=" + strconv.FormatInt(file.ID, 10) +
		"&share_token=" + url.QueryEscape(b.token(file))
	if v := b.revision(file); v != "" {
		u += "&v=" + url.QueryEscape(v)
	}
	return u + "&w=1600"
}

// bodyImageURLs returns the (src, origin) pair for one body image. origin is empty when the
// image has no separate original to offer the lightbox.
//
// A nil value means "the share page", where images keep pointing at /api/share/file: that page is
// behind the share token, is not cached for a year, and has no lightbox to feed.
//
// bodyImageURLs 返回一张正文图片的 (src, origin) 对。origin 为空表示这张图没有可交给灯箱的独立原图。
//
// nil 表示「分享页」：那里的图片继续指向 /api/share/file——该页在分享令牌之后、不会被缓存一年，
// 也没有灯箱需要喂。
type bodyImageURLs func(file *domain.File) (src, origin string)

// parseLocalShortLink verifies a built-in short link slug and returns uid/sid.
// parseLocalShortLink 校验内置短链 slug 并返回 uid/sid。
func (s *shareService) parseLocalShortLink(slug string) (int64, int64, error) {
	idx := strings.LastIndex(slug, "-")
	if idx <= 0 || idx >= len(slug)-1 {
		return 0, 0, code.ErrorShareNotFound
	}
	payload, sig := slug[:idx], slug[idx+1:]
	if len(sig) != 10 || strings.ContainsAny(payload, "/?#") {
		return 0, 0, code.ErrorShareNotFound
	}
	parts := strings.Split(payload, ".")
	if len(parts) != 2 {
		return 0, 0, code.ErrorShareNotFound
	}
	uid, errUID := strconv.ParseInt(parts[0], 10, 64)
	sid, errSID := strconv.ParseInt(parts[1], 10, 64)
	if errUID != nil || errSID != nil || uid <= 0 || sid <= 0 {
		return 0, 0, code.ErrorShareNotFound
	}
	// The signature is checked after the ids are parsed, because the legacy fallback is bounded
	// by sid and therefore needs it. Checking a signature is not cheaper before parsing, and a
	// slug whose ids do not parse has no share to resolve either way.
	//
	// 签名在 id 解析之后校验，因为旧密钥回退以 sid 为界，需要它。先解析并不会让验签更便宜，
	// 而 id 解析不出来的 slug 无论如何都没有可解析的分享。
	if !s.verifyLocalShortLinkSig(payload, sig) {
		return 0, 0, code.ErrorShareNotFound
	}
	return uid, sid, nil
}

// ListBlogEntries lists the active shares of a user, for the built-in blog index.
// ListBlogEntries 列出某用户的有效分享，用于内置博客索引页。
func (s *shareService) ListBlogEntries(ctx context.Context, uid int64) ([]*dto.BlogEntryDTO, error) {
	shares, err := s.repo.ListByUID(ctx, uid, "created_at", "desc", 0, blogMaxShares)
	if err != nil {
		return nil, err
	}
	out := make([]*dto.BlogEntryDTO, 0, len(shares))
	seen := make(map[string]struct{}, len(shares))
	for _, sh := range shares {
		// Public shares only. A password-protected share is a private page; listing its title
		// here would publish the existence and name of something its owner deliberately locked.
		//
		// 仅公开分享。带密码的分享是私密页面；在这里列出它的标题，等于公开一件所有者刻意上锁
		// 的东西的存在与名字。
		if !isBlogPublicShare(sh) {
			continue
		}
		entry := &dto.BlogEntryDTO{Slug: s.BuildLocalShortLink(uid, sh.ID)}
		switch sh.ResType {
		case "note":
			if n, e := s.noteRepo.GetByID(ctx, sh.ResID, uid); e == nil && n != nil {
				entry.Path = n.Path
				entry.Title = strings.TrimSuffix(filepath.Base(n.Path), ".md")
			}
		case "file":
			if f, e := s.fileRepo.GetByID(ctx, sh.ResID, uid); e == nil && f != nil {
				entry.Path = f.Path
				entry.Title = filepath.Base(f.Path)
			}
		}
		if entry.Title == "" {
			entry.Title = fmt.Sprintf("Share #%d", sh.ID)
		}

		// Deduplicate by source path. The same note can legitimately have more than one
		// active share — e.g. it was shared, then renamed/moved and shared again, and both
		// records are kept so that previously distributed links keep working. The blog
		// should still list it only once; records are ordered newest first, so the entry
		// that survives is the most recent one.
		// 按来源路径去重。同一篇笔记可以同时存在多条有效分享——例如分享后被移动/重命名又分享了
		// 一次，两条记录都会保留，以便此前分发出去的链接继续可用。博客只列一条；记录按创建
		// 时间倒序返回，因此保留下来的就是最新的那条。
		dedupKey := entry.Path
		if dedupKey == "" {
			dedupKey = fmt.Sprintf("#%d", sh.ID)
		}
		if _, dup := seen[dedupKey]; dup {
			continue
		}
		seen[dedupKey] = struct{}{}

		if !sh.CreatedAt.IsZero() {
			entry.CreatedAt = sh.CreatedAt.Format("2006-01-02")
		}
		out = append(out, entry)
	}
	return out, nil
}

// rewriteWikiLinks converts leftover Obsidian wiki syntax into blog-friendly Markdown.
//
// Attachment embeds (![[file]]) are normally already rewritten into <img>/<video> tags by the
// share pipeline, so what remains is note-to-note links. A link whose target note is itself
// shared becomes a link to that note's blog page — which is what makes cross-note navigation
// work inside the blog. A link to a note that is NOT shared degrades to plain text, so raw
// [[...]] syntax never reaches the rendered page.
//
// rewriteWikiLinks 把残留的 Obsidian wiki 语法转换为适合博客的 Markdown。
// 附件嵌入（![[文件]]）通常已被分享管线改写为 <img>/<video> 标签，因此剩下的主要是笔记间链接。
// 若目标笔记本身也已分享，则转为该笔记的博客页面链接——这正是博客内文章互跳的来源；
// 若目标笔记未分享，则降级为纯文本，确保 [[...]] 语法不会出现在渲染结果中。
func (s *shareService) rewriteWikiLinks(ctx context.Context, uid int64, content string) string {
	if !strings.Contains(content, "[[") {
		return content
	}

	entries, err := s.ListBlogEntries(ctx, uid)
	byName := make(map[string]string)
	byPath := make(map[string]string)
	if err == nil {
		for _, e := range entries {
			if e.Path == "" {
				continue
			}
			ext := filepath.Ext(e.Path)
			noExt := strings.TrimSuffix(e.Path, ext)
			byPath[strings.ToLower(noExt)] = e.Slug
			base := strings.TrimSuffix(filepath.Base(e.Path), ext)
			key := strings.ToLower(base)
			if _, dup := byName[key]; !dup {
				byName[key] = e.Slug
			}
		}
	}

	label := func(target, alias string) string {
		if strings.TrimSpace(alias) != "" {
			return strings.TrimSpace(alias)
		}
		return target
	}

	return rewriteWikiLinkSyntax(content, byPath, byName, label)
}

// rewriteWikiLinkSyntax performs the actual substitution, given the slug lookup tables.
//
// Split out from rewriteWikiLinks so the behaviour can be tested without a repository: the
// lookup tables are the only thing the service contributes, and the substitution rules —
// which syntax becomes an anchor and which degrades to text — are the part worth pinning down.
//
// rewriteWikiLinkSyntax 在给定 slug 查找表的前提下执行实际替换。
//
// 从 rewriteWikiLinks 中拆出，以便脱离仓库测试：服务只贡献那两张查找表，
// 而真正值得钉住的是替换规则本身——哪种语法变成锚点、哪种降级为纯文本。
func rewriteWikiLinkSyntax(
	content string, byPath, byName map[string]string, label func(target, alias string) string,
) string {
	// 1) Residual embeds: drop the embed syntax, keep the readable name.
	// 1) 残留的嵌入语法：去掉嵌入符号，保留可读名称。
	content = wikiEmbedRegex.ReplaceAllStringFunc(content, func(m string) string {
		sub := wikiEmbedRegex.FindStringSubmatch(m)
		if len(sub) < 2 {
			return m
		}
		return label(strings.TrimSpace(sub[1]), sub[2])
	})

	// 2) Note-to-note links: point at the target's blog page when it is shared.
	//
	// The output is an HTML anchor, not a Markdown link. Notes pasted from WPS/Word carry raw
	// <table> blocks, and CommonMark does not parse Markdown inside an HTML block — so
	// "[前磨牙](/blog/1.135-…)" placed in a table cell was emitted verbatim and the reader saw
	// the markup instead of a link. Emitting <a> works in both contexts, because inline HTML
	// is passed through everywhere. It also removes the need to detect HTML-block ranges,
	// which is unreliable on pasted markup whose tags are frequently left unclosed.
	//
	// The "#" and "^" halves of the target are no longer thrown away. `[[文章#标题]]` becomes
	// "/blog/<slug>#<slugified heading>" and `[[文章#^block]]` becomes "/blog/<slug>#b-<block>";
	// `[[#标题]]` and `[[#^block]]` become fragments on the current page. Dropping them, as this
	// used to, meant every deep link in the vault landed at the top of the article.
	//
	// 2) 笔记间链接：目标已分享时指向其博客页面。
	//
	// 输出的是 HTML 锚点而不是 Markdown 链接。从 WPS/Word 粘贴的笔记带有原始 <table> 块，
	// 而 CommonMark 在 HTML 块内部不解析 Markdown——于是放在表格单元格里的
	// 「[前磨牙](/blog/1.135-…)」被原样输出，读者看到的是标记而不是链接。
	// 输出 <a> 在两种上下文里都成立，因为行内 HTML 到处都会被透传；
	// 这也免去了检测 HTML 块区间的必要——那段逻辑在标签经常不闭合的粘贴内容上并不可靠。
	//
	// 目标里的 "#" 与 "^" 两半不再被丢弃。`[[文章#标题]]` 变成
	// "/blog/<slug>#<规范化标题>"，`[[文章#^块]]` 变成 "/blog/<slug>#b-<块>"；
	// `[[#标题]]` 与 `[[#^块]]` 变成当前页内的片段。像以前那样把它们丢掉，
	// 意味着仓库里每一个深链接都只落在文章顶部。
	return wikiLinkRegex.ReplaceAllStringFunc(content, func(m string) string {
		sub := wikiLinkRegex.FindStringSubmatch(m)
		if len(sub) < 2 {
			return m
		}
		target := strings.TrimSpace(sub[1])
		alias := sub[2]

		notePart, anchorPart := splitWikiLinkAnchor(target)
		fragment, anchorText := wikiLinkAnchor(anchorPart)

		// Display text. An explicit alias always wins. Without one, a same-note link shows what
		// it points at (`[[#标题]]` → 标题), and a cross-note link shows both ends
		// (`[[文章#标题]]` → 文章 · 标题): the article name alone would hide where in the
		// article the reader is about to land.
		//
		// 显示文本。显式别名永远优先。没有别名时，同篇链接显示它指向的东西
		// （`[[#标题]]` → 标题），跨篇链接显示两端（`[[文章#标题]]` → 文章 · 标题）：
		// 只给文章名会藏起读者即将落到文章里的哪个位置。
		var text string
		switch {
		case notePart == "" && anchorText != "":
			text = stdhtml.EscapeString(label(anchorText, alias))
		case notePart != "" && anchorText != "":
			text = stdhtml.EscapeString(label(notePart+" · "+anchorText, alias))
		default:
			fallback := notePart
			if fallback == "" {
				fallback = target
			}
			text = stdhtml.EscapeString(label(fallback, alias))
		}

		clean := strings.TrimSuffix(notePart, ".md")
		if clean == "" {
			// Same-note anchor: `[[#标题]]` or `[[#^block]]`. There is no article to look up —
			// the anchor is the whole destination.
			//
			// 同篇锚点：`[[#标题]]` 或 `[[#^block]]`。没有文章需要查表——锚点就是全部目标。
			if fragment == "" {
				return text
			}
			return `<a href="` + fragment + `">` + text + `</a>`
		}

		slug, ok := byPath[strings.ToLower(clean)]
		if !ok && !strings.Contains(clean, "/") {
			slug, ok = byName[strings.ToLower(clean)]
		}
		if !ok {
			return text
		}
		return `<a href="/blog/` + slug + fragment + `">` + text + `</a>`
	})
}

// splitWikiLinkAnchor separates an Obsidian link target into its note half and its anchor half.
//
// Both kinds of anchor sit after a "#": `[[文章#标题]]` names a heading, `[[文章#^block]]` names a
// block. A bare "^" with no "#" is accepted too, because that is how a block reference reads when
// the note part is omitted.
//
// 把 Obsidian 链接目标拆成「笔记」与「锚点」两半。
//
// 两种锚点都写在 "#" 之后：`[[文章#标题]]` 指向标题，`[[文章#^block]]` 指向块。
// 不带 "#" 的裸 "^" 同样接受，因为省略笔记部分时块引用就是这样写的。
func splitWikiLinkAnchor(target string) (notePart, anchorPart string) {
	if i := strings.Index(target, "#"); i >= 0 {
		return strings.TrimSpace(target[:i]), strings.TrimSpace(target[i+1:])
	}
	if i := strings.Index(target, "^"); i >= 0 {
		return strings.TrimSpace(target[:i]), strings.TrimSpace(target[i:])
	}
	return strings.TrimSpace(target), ""
}

// wikiLinkAnchor turns an anchor half into the fragment the blog page understands, plus the text
// to show when the author wrote no alias.
//
// A block reference becomes `#b-<id>`, matching the id the AST transformer writes onto the block.
// A heading becomes `#<slug>` — the same normalisation the heading id generator uses — then
// percent-encoded, so the fragment survives html/template's URL escaping and the browser's
// decoding. An empty fragment means "no usable anchor": the link then degrades to the article
// itself rather than pointing at nothing.
//
// 把锚点部分变成博客页面认识的片段，以及作者没写别名时要显示的文字。
//
// 块引用变成 `#b-<id>`，与 AST 转换器写到块上的 id 一致。标题变成 `#<slug>`——
// 规范化规则与标题 id 生成器相同——再做百分号编码，使片段能经受 html/template 的 URL 转义
// 与浏览器的解码。空片段表示「没有可用锚点」：此时链接退化为文章本身，而不是指向空处。
func wikiLinkAnchor(anchorPart string) (fragment, display string) {
	if anchorPart == "" {
		return "", ""
	}
	if strings.HasPrefix(anchorPart, "^") {
		id := strings.TrimSpace(anchorPart[1:])
		if !wikiBlockIDRegex.MatchString(id) {
			return "", ""
		}
		return "#b-" + id, id
	}
	slug := slugifyHeadingID(anchorPart)
	if slug == "" {
		return "", ""
	}
	return "#" + url.PathEscape(slug), anchorPart
}

// RenderBlogBySlug renders one shared note as HTML, addressed by its short link slug.
// RenderBlogBySlug 通过短链 slug 将单篇分享笔记渲染为 HTML。
func (s *shareService) RenderBlogBySlug(ctx context.Context, slug string) (*dto.BlogPostDTO, error) {
	uid, sid, err := s.parseLocalShortLink(slug)
	if err != nil {
		return nil, err
	}
	share, err := s.repo.GetByID(ctx, uid, sid)
	if err != nil || share == nil {
		return nil, code.ErrorShareNotFound
	}
	// A password-protected share is not a blog article. The blog is unauthenticated, so a share
	// whose reader must prove a password has no public page at all — not a locked one, not an
	// empty one. Answering 404 keeps even its existence out of the public surface.
	//
	// 带密码的分享不是博客文章。博客无认证，因此需要读者证明密码的分享根本没有公开页面——
	// 不是上锁的页面，也不是空页面。返回 404 连它的存在都不进入公开面。
	if !isBlogPublicShare(share) {
		return nil, code.ErrorShareNotFound
	}
	if share.ResType != "note" {
		return nil, code.ErrorShareNotFound
	}

	// Reuse the share pipeline so attachment links inside the note are rewritten exactly
	// the way they are on the normal share page (titles, file URLs, path handling).
	//
	// Two differences, both deliberate. The body images are rewritten onto the blog's double
	// track (a 1600px cached WebP for display, the untouched original for the lightbox), and the
	// read does not count as a visit: this page is a public document that crawlers and reloads
	// fetch, and a view counter fed by those is a counter of nothing.
	//
	// 复用分享管线，使正文中的附件引用与常规分享页保持完全一致的改写方式（标题、文件地址、路径处理）。
	//
	// 两处差异都是刻意的。正文图片被改写为博客的双轨（显示用缓存的 1600px WebP，灯箱用原图），
	// 且这次读取不计为访问：该页是爬虫与刷新都会来取的公开文档，被它们喂出来的访问计数什么也不计。
	token, err := s.tokenManager.ShareGenerate(share.ID, uid, share.Resources)
	if err != nil {
		return nil, err
	}
	blog := &blogBodyImages{sid: share.ID, uid: uid, secret: s.stableFileTokenSecret()}
	post, err := s.getSharedNote(ctx, token, share.ResID, "", blog, false)
	if err != nil {
		return nil, err
	}

	html, err := s.renderNoteBody(ctx, uid, post.Content, preprocessPageContainers)
	if err != nil {
		return nil, err
	}
	html = s.tuneBodyImages(ctx, uid, html)

	out := &dto.BlogPostDTO{
		Slug:  s.BuildLocalShortLink(uid, sid),
		Title: strings.TrimSuffix(filepath.Base(post.Path), ".md"),
		HTML:  html,
		Path:  post.Path,
	}
	// 封面：绝对地址原样用；本地附件走缩略图路由。
	//
	// 这条路径原先只处理绝对地址，理由是"解析本地附件需要一个这里没有的 vault id"。
	// 那个理由只说对了一半：vault id 确实不在这条路径上，但它在笔记表里，而这条路径
	// 手上正好有笔记 id（share.ResID）。于是分享卡长期只能拿到空封面，读者看到的是回退色块。
	//
	// 这里顺带调用 ensureCoverResource：从正文之外挑的封面从来不在分享记录的授权清单里，
	// 不补这一步，缩略图接口会 403，页面上只剩一张破图。
	if ref, cov := parseBlogCover(post.Content, post.Path); cov != nil {
		switch {
		case strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://"):
			out.Cover = &dto.BlogCoverDTO{
				URL: ref, Kind: cov.Kind,
				FocusX: cov.FocusX, FocusY: cov.FocusY, Zoom: cov.Zoom,
			}
		default:
			if note, nerr := s.noteRepo.GetByID(ctx, share.ResID, uid); nerr == nil && note != nil {
				if file, ferr := s.resolveBlogCoverFile(ctx, uid, note.VaultID, post.Path, ref); ferr == nil && file != nil {
					s.ensureCoverResource(ctx, uid, share, file)
					// The cover carries the same stable token and revision as the body images,
					// for the same reason: this page is cached for a week and its token must not
					// be the one that expires in thirty days. Without `v`, a replaced cover kept
					// serving the old thumbnail for the whole cache lifetime.
					//
					// 封面携带与正文图片相同的稳定令牌与版本号，理由也相同：该页缓存一周，
					// 它的令牌不能是那个三十天后过期的。没有 `v`，换掉的封面会在整个缓存周期里
					// 继续投递旧缩略图。
					coverURL := "/blog/thumb?id=" + strconv.FormatInt(file.ID, 10) +
						"&share_token=" + url.QueryEscape(blog.token(file))
					if v := blog.revision(file); v != "" {
						coverURL += "&v=" + url.QueryEscape(v)
					}
					out.Cover = &dto.BlogCoverDTO{
						URL:    coverURL,
						Kind:   cov.Kind,
						FocusX: cov.FocusX, FocusY: cov.FocusY, Zoom: cov.Zoom,
					}
				}
			}
		}
	}
	if !share.CreatedAt.IsZero() {
		out.CreatedAt = share.CreatedAt.Format("2006-01-02")
	}
	// The "modified" date, from the column the sync path advances only on a real content change.
	//
	// Two things it is not: it is not mtime (Obsidian rewrites that on rename and move), and it is
	// not shown when it lands on the same day as the creation date — a reader who sees the same
	// date twice learns nothing and wonders whether the page is broken.
	//
	// 「修改于」的日期，来自同步路径只在正文真的变化时才推进的那一列。
	//
	// 它不是两样东西：不是 mtime（Obsidian 在改名与移动时会重写它），也不在它与创建日期同一天时显示——
	// 同一个日期看两遍学不到任何东西，只会让读者怀疑页面是不是坏了。
	if note, nerr := s.noteRepo.GetByID(ctx, share.ResID, uid); nerr == nil && note != nil && note.ContentChangedAt > 0 {
		changed := time.UnixMilli(note.ContentChangedAt).Format("2006-01-02")
		if changed != out.CreatedAt {
			out.ChangedAt = changed
		}
	}
	return out, nil
}

// renderNoteBody runs a note's Markdown through the full blog rendering pipeline.
//
// This is shared by article pages and by page notes (about / friends) so that a callout, a
// formula, a transclusion or a wiki link behaves identically in both. Duplicating the sequence
// instead is how the two would drift: the page would quietly stop honouring one of the passes,
// and the difference would only show up in whichever note happened to use it.
//
// `last` is an optional final Markdown pass, applied after callouts. Page container markers ride
// there because a container may wrap a callout, and the container itself must reach the renderer
// as Markdown rather than as pre-rendered HTML.
//
// renderNoteBody 让一篇笔记的 Markdown 走完整的博客渲染管线。
//
// 文章页与页面笔记（about / friends）共用它，因而 callout、公式、嵌入或 wiki 链接在两处的
// 表现完全一致。改成各抄一份，正是两者开始分叉的方式：页面会悄悄不再支持其中某一遍处理，
// 而这个差异只在恰好用到它的那篇笔记上才显形。
//
// last 是可选的最后一遍 Markdown 处理，在 callout 之后执行。页面容器标记走这里，
// 因为容器可能包住一个 callout，而容器本身必须以 Markdown 而不是预渲染 HTML 抵达渲染器。
func (s *shareService) renderNoteBody(ctx context.Context, uid int64, content string, last func(string) string) (string, error) {
	// Strip the frontmatter block before anything else looks at the text.
	//
	// Without this the block is rendered as Markdown, and Markdown treats it as a heading: the
	// opening `---` becomes a thematic break, the `key: value` lines become a paragraph, and the
	// closing `---` — sitting directly under that paragraph — becomes a setext underline, which
	// turns the whole paragraph into an <h2>. Measured on a note whose frontmatter was
	// `title: 关于我 / page: about`: the page showed a stray rule, a heading reading
	// "title: 关于我 page: about", and that heading was picked up by the table of contents.
	//
	// 368 of 2568 notes in this vault carry a frontmatter block, so this was not a corner case
	// waiting for an unusual note — it was waiting for any of them to be published.
	//
	// 在任何处理看到这段文本之前先剥掉 frontmatter 块。
	//
	// 不剥的话它会被当作 Markdown 渲染，而 Markdown 把它当成标题：开头的 `---` 成为分隔线，
	// `键: 值` 几行成为段落，而紧贴其下的收尾 `---` 成为 setext 下划线，
	// 于是整个段落变成了 <h2>。实测一篇 frontmatter 为 `title: 关于我 / page: about` 的笔记：
	// 页面出现一条多余的横线、一个内容为「title: 关于我 page: about」的标题，
	// 而且这个标题还被右侧目录收了上去。
	//
	// 本仓库 2568 篇笔记里有 368 篇带 frontmatter，所以这不是在等一篇特殊的笔记——
	// 它在等其中任何一篇被分享出来。
	content = frontmatterRegex.ReplaceAllString(content, "")
	if strings.TrimSpace(content) == "" {
		// A note that is nothing but frontmatter renders as an empty page. Returning empty is
		// correct here; the alternative is handing Markdown a document that no longer exists.
		//
		// 只有 frontmatter 的笔记会渲染成一个空页面。这里返回空是正确的；
		// 另一种做法是把一份已不存在的文档交给 Markdown。
		return "", nil
	}

	// Order matters.
	//
	//   1. expandTransclusions — must run first: it consumes the ![[Note]] syntax before any
	//      other pass can rewrite or drop it, and it inserts the target's Markdown so the later
	//      passes treat the embedded text exactly like the note's own text.
	//   2. rewriteWikiLinks — turns [[note]] (including any that arrived via transclusion) into
	//      real /blog/ links.
	//   3. preprocessMath — after link rewriting, so it never looks inside a link target.
	//   4. preprocessDynamicBlocks — after math so a "$" inside a dataview query is already
	//      protected, and before callouts so a dynamic block inside a callout is still handled
	//      (the callout body re-enters this pipeline).
	//   5. preprocessCallouts — its bodies are re-rendered through this same instance.
	//   6. last — page containers, if the caller supplied them.
	//
	// 顺序有讲究。
	//
	//   1. expandTransclusions —— 必须最先：它在任何其它处理改写或丢弃之前消费 ![[笔记]] 语法，
	//      并且插入的是目标笔记的 Markdown，使后续处理把嵌入文本与本文正文一视同仁。
	//   2. rewriteWikiLinks —— 把 [[笔记]]（含经嵌入带进来的）变成真实的 /blog/ 链接。
	//   3. preprocessMath —— 在链接改写之后，因此绝不会看到链接目标内部。
	//   4. preprocessDynamicBlocks —— 在数学之后，使 dataview 查询里的 "$" 已被保护；
	//      在 callout 之前，使 callout 内部的动态块仍能被处理（callout 正文会重入本管线）。
	//   5. preprocessCallouts —— 其正文会经由同一实例再次渲染。
	//   6. last —— 调用方提供的页面容器处理。
	expanded := s.expandTransclusions(ctx, uid, content, 0)
	prepared := preprocessCallouts(
		preprocessDynamicBlocks(preprocessMath(s.rewriteWikiLinks(ctx, uid, expanded))),
		func(md string) string {
			var inner bytes.Buffer
			// The callback gets its own id table: callout bodies are separate documents as far as
			// heading ids are concerned, and sharing one table would make a heading inside a
			// callout consume an id that a later top-level heading then has to skip.
			//
			// 回调使用自己的 id 表：就标题 id 而言，callout 正文是独立文档；共用一张表会让
			// callout 内部的标题占用一个 id，导致后续顶层标题不得不跳过它。
			if err := s.markdown.Convert([]byte(preprocessDynamicBlocks(preprocessMath(md))), &inner, blogHeadingIDOptions()...); err != nil {
				return ""
			}
			return inner.String()
		},
	)
	if last != nil {
		prepared = last(prepared)
	}

	var buf bytes.Buffer
	if err := s.markdown.Convert([]byte(prepared), &buf, blogHeadingIDOptions()...); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// RenderBlogPage renders the single published note that declares the given page alias.
//
// It resolves the note from the same source list the blog already builds, so a page is subject to
// exactly the same publication rules as an article: unsharing it, or letting its share expire,
// removes the page. There is no second notion of "published" for pages.
//
// The body goes through renderNoteBody, the same pipeline an article uses, so a callout, a formula,
// a transclusion or a wiki link inside a page behaves the same as it does in an article. What
// differs is only the wrapper template.
//
// RenderBlogPage 渲染声明了指定页面别名的那一篇已发布笔记。
//
// 它从博客本已构建的同一份来源清单里解析笔记，因此页面与文章遵循完全相同的发布规则：
// 取消分享、或让分享过期，页面就消失。页面没有第二套「已发布」的定义。
//
// 正文走 renderNoteBody，也就是文章所用的同一条管线，因此页面里的 callout、公式、嵌入或
// wiki 链接与文章中表现一致。不同的只有外层模板。
// ── Blog reactions ────────────────────────────────────────────────────────────────────────────
// ── 博客反应 ──────────────────────────────────────────────────────────────────────────────────

// GetBlogReactions returns the current tallies.
//
// The whole map is returned rather than one note's tally because the home page needs all of them:
// the "hot" list sorts by likes, and the article page needs one. Two shapes for two callers would
// mean two code paths over the same file.
//
// GetBlogReactions 返回当前计数。
//
// 返回整张表而不是单篇的计数，因为首页需要全部：热门列表按赞数排序，而文章页只需要一个。
// 为两个调用方做两种形状，意味着同一份文件上有两条代码路径。
func (s *shareService) GetBlogReactions() *dto.BlogReactionsDTO {
	snap := s.blogReactions.snapshot()
	out := &dto.BlogReactionsDTO{
		Visits: snap.Visits,
		Notes:  make(map[string]*dto.BlogReactionTallyDTO, len(snap.Notes)),
	}
	for slug, t := range snap.Notes {
		out.Notes[slug] = &dto.BlogReactionTallyDTO{Like: t.Like, Dislike: t.Dislike}
	}
	return out
}

// ReactBlogNote applies one reaction and returns the note's new tally.
//
// kind must be "like" or "dislike"; anything else is rejected rather than ignored, so a typo in a
// client does not silently do nothing.
//
// ReactBlogNote 应用一次反应并返回该笔记的新计数。
//
// kind 必须是 "like" 或 "dislike"；其它取值被拒绝而不是忽略，使客户端的拼写错误不会静默地什么都不做。
func (s *shareService) ReactBlogNote(slug, kind string, delta int64) (*dto.BlogReactionTallyDTO, error) {
	if slug == "" {
		return nil, code.ErrorShareNotFound
	}
	if kind != "like" && kind != "dislike" {
		return nil, code.ErrorInvalidParams.WithDetails("reaction kind must be like or dislike")
	}
	// Clamp the step to its two legal values. A caller sending +5 would otherwise let one request
	// inflate a count, and the button only ever means +1 or -1.
	//
	// 把步长夹到两个合法值。否则一个发送 +5 的调用方就能让一次请求把计数抬高，
	// 而这个按钮的含义只有 +1 与 -1。
	step := int64(1)
	if delta < 0 {
		step = -1
	}
	t := s.blogReactions.react(slug, kind, step)
	return &dto.BlogReactionTallyDTO{Like: t.Like, Dislike: t.Dislike}, nil
}

// AddBlogVisit bumps the run-total visit counter.
// AddBlogVisit 累加访问计数。
func (s *shareService) AddBlogVisit() {
	s.blogReactions.addVisit()
}

// blogFriendEntry is one `friends:` item as written in a page note's frontmatter.
//
// The keys are the ones the page consumes; anything else an author adds to an entry is ignored by
// the decoder, so the data format can grow without a server change. Email and Feed are carried for
// a future blogroll and are not rendered today.
//
// blogFriendEntry 是页面笔记 frontmatter 里 `friends:` 的一条。
//
// 这里声明的键就是页面会用到的；作者在条目里加的其它键由解码器忽略，
// 因此数据格式可以自行扩展而不必改服务端。Email 与 Feed 为日后的友链聚合保留，
// 今天不参与渲染。
type blogFriendEntry struct {
	Name   string `yaml:"name"`
	URL    string `yaml:"url"`
	Avatar string `yaml:"avatar"`
	Desc   string `yaml:"desc"`
	Group  string `yaml:"group"`
	Email  string `yaml:"email"`
	Feed   string `yaml:"feed"`
}

// blogSiteEntry is the friends note's own `site:` block: the three facts the server cannot derive
// from config or the request.
//
// blogSiteEntry 是友链笔记自己的 `site:` 块：服务端无法从配置或请求里推导出的三项事实。
type blogSiteEntry struct {
	Desc   string `yaml:"desc"`
	Email  string `yaml:"email"`
	Avatar string `yaml:"avatar"`
}

// blogFriendsFrontmatter is the frontmatter shape read for a friends page.
//
// Only `friends` and `site` are declared. Every other property — tags, timestamps, arbitrary
// author fields — is ignored rather than rejected, so a friends page keeps the rest of its
// properties like any other note.
//
// blogFriendsFrontmatter 是友链页读取的 frontmatter 形状。
//
// 只声明 `friends` 与 `site`。其它属性——标签、时间、作者自定义字段——被忽略而不是报错，
// 因此友链页可以像任何笔记一样保留自己的其余属性。
type blogFriendsFrontmatter struct {
	Friends []blogFriendEntry `yaml:"friends"`
	Site    blogSiteEntry     `yaml:"site"`
}

// blogFrontmatterYAML returns the YAML between the opening and closing `---`, if the note has a
// frontmatter block at all.
//
// Every frontmatter reader on this path uses the same extractor: the friends list and the site
// block are two views of the same bytes, and two copies of the delimiter logic would eventually
// disagree about a CRLF file or a closing marker at the end of the note.
//
// blogFrontmatterYAML 返回开头与闭合 `---` 之间的 YAML；笔记没有 frontmatter 块时返回 false。
//
// 这条路径上的每个 frontmatter 读取都走同一个提取函数：友链列表与 site 块是同一段字节的
// 两种视图，两份定界符逻辑早晚会在 CRLF 文件或笔记末尾的闭合标记上产生分歧。
func blogFrontmatterYAML(content string) ([]byte, bool) {
	block := frontmatterRegex.FindString(content)
	if block == "" {
		return nil, false
	}
	// The regex guarantees a newline after the opening `---` and a closing `---` at the end.
	// Strip both delimiters and hand the inner YAML to the decoder.
	//
	// 正则保证开头的 `---` 之后有换行、结尾有闭合的 `---`。去掉两端的定界符，
	// 把中间的 YAML 交给解码器。
	open := strings.Index(block, "\n")
	close := strings.LastIndex(block, "---")
	if open < 0 || close <= open {
		return nil, false
	}
	return []byte(block[open+1 : close]), true
}

// parseBlogFriends reads and validates the `friends:` list from a note's frontmatter.
//
// It is called only for the friends page. Failure is always silent in the sense that matters to a
// reader: no cards, but the body still renders. A YAML error, a missing key, or a malformed entry
// must never turn a public page into a 500 — the page is content, and the list is an enhancement.
//
// Entry rules, applied per entry:
//   - name and url are both required; either being empty drops the entry.
//   - url and avatar accept only http/https. Anything else (javascript:, data:, file:, ...) drops
//     the whole entry rather than the field: a partially trusted entry is worse than a missing one.
//   - feed follows the same http(s) rule, but it is metadata rather than a link the page renders.
//     An invalid feed therefore drops only the field and keeps the entry.
//   - email is kept whenever it is non-empty. It is a contact record, not a rendered value: a
//     strict shape check would silently discard whatever the owner actually wrote there.
//   - group is kept in first-appearance order by the template; empty means "ungrouped".
//
// parseBlogFriends 读取并校验笔记 frontmatter 里的 `friends:` 列表。
//
// 只为友链页调用。失败对读者总是静默的：没有卡片，但正文照常渲染。
// YAML 写坏、没有这个键或某一条不合法，都绝不能把一个公开页面变成 500——
// 页面是内容，列表只是增强。
//
// 逐条规则：
//   - name 与 url 都必填，任一为空即丢弃该条。
//   - url 与 avatar 只接受 http/https。其它 scheme（javascript:、data:、file: 等）整条丢弃，
//     而不是只丢字段：一条「部分可信」的友链比一条不出现的更糟。
//   - feed 同样只接受 http/https，但它是元数据而不是页面渲染的链接，因此非法 feed 只丢字段、保留条目。
//   - email 非空即保留。它是联系方式的记录而不是展示值：严格校验形状，会把站主真正写下的东西静默丢掉。
//   - group 的分组顺序由模板保持首次出现序；空值表示未分组。
func parseBlogFriends(content string) []dto.BlogFriendDTO {
	raw, ok := blogFrontmatterYAML(content)
	if !ok {
		return nil
	}
	var fm blogFriendsFrontmatter
	if err := yaml.Unmarshal(raw, &fm); err != nil {
		return nil
	}

	out := make([]dto.BlogFriendDTO, 0, len(fm.Friends))
	for _, f := range fm.Friends {
		name := strings.TrimSpace(f.Name)
		link := strings.TrimSpace(f.URL)
		if name == "" || link == "" {
			continue
		}
		if !blogTrustedExternalURL(link) {
			continue
		}
		avatar := strings.TrimSpace(f.Avatar)
		if avatar != "" && !blogTrustedExternalURL(avatar) {
			continue
		}
		feed := strings.TrimSpace(f.Feed)
		if feed != "" && !blogTrustedExternalURL(feed) {
			feed = ""
		}
		out = append(out, dto.BlogFriendDTO{
			Name:   name,
			URL:    link,
			Avatar: avatar,
			Desc:   strings.TrimSpace(f.Desc),
			Group:  strings.TrimSpace(f.Group),
			Email:  strings.TrimSpace(f.Email),
			Feed:   feed,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// parseBlogSiteInfo reads the `site:` block from a friends note's frontmatter.
//
// A missing block, a YAML error or a `site:` that is not a mapping yields nil: the copy card then
// degrades to the three lines the server can fill by itself, which is still a usable card. An
// invalid avatar scheme drops only the avatar, because the other two fields are independent facts
// and neither is a navigation target.
//
// Unlike a friend entry, email here is a display value rather than a contact record: it is trimmed
// and kept as written, and the copy-text builder flattens newlines into one line.
//
// parseBlogSiteInfo 读取友链笔记 frontmatter 里的 `site:` 块。
//
// 块缺失、YAML 写坏、或 `site:` 不是映射时返回 nil：复制卡退化为服务端自己能填的三行，
// 那仍是一张可用的卡。头像 scheme 非法只丢头像，因为另外两项是独立的事实，且都不是导航目标。
//
// 与友链条目不同，这里的 email 是展示值而不是联系记录：只去首尾空白、按原样保留，
// 由复制文本构造器把换行压成一行。
func parseBlogSiteInfo(content string) *dto.BlogSiteInfoDTO {
	raw, ok := blogFrontmatterYAML(content)
	if !ok {
		return nil
	}
	var fm blogFriendsFrontmatter
	if err := yaml.Unmarshal(raw, &fm); err != nil {
		return nil
	}
	avatar := strings.TrimSpace(fm.Site.Avatar)
	if avatar != "" && !blogTrustedExternalURL(avatar) {
		avatar = ""
	}
	out := &dto.BlogSiteInfoDTO{
		Desc:   strings.TrimSpace(fm.Site.Desc),
		Email:  strings.TrimSpace(fm.Site.Email),
		Avatar: avatar,
	}
	if out.Desc == "" && out.Email == "" && out.Avatar == "" {
		return nil
	}
	return out
}

// blogTrustedExternalURL reports whether raw is an absolute http(s) URL with a host.
//
// Scheme checking is the security boundary: `javascript:` and `data:` in an href become executable
// content in the page. The host check is the usefulness boundary: "https://" alone is a link that
// goes nowhere, and it would render as a dead card.
//
// blogTrustedExternalURL 报告 raw 是否是带主机的绝对 http(s) 地址。
//
// scheme 检查是安全边界：href 里的 `javascript:` 与 `data:` 会变成页面上可执行的内容。
// 主机检查是可用性边界：只有 "https://" 的地址哪里也去不了，渲染出来就是一张死卡。
func blogTrustedExternalURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return u.Host != ""
	}
	return false
}

func (s *shareService) RenderBlogPage(ctx context.Context, uid int64, alias string) (*dto.BlogPageDTO, error) {
	sources, _, err := s.blogSources(ctx, uid)
	if err != nil {
		return nil, err
	}
	src, dup := pageNote(sources, alias)
	if src == nil {
		return nil, code.ErrorShareNotFound
	}

	// Resolve and rewrite attachments exactly as the article path does.
	//
	// The page path used to hand src.Content straight to renderNoteBody, and that pipeline has no
	// attachment step. "![[图片]]" therefore fell through to rewriteWikiLinks, whose stated job is
	// to "drop the embed syntax, keep the readable name" — correct for a note embed, wrong for a
	// file, so every image on a page rendered as its own file name and nothing else. Obsidian's
	// "![](path)" form was unaffected, which is why the defect could sit here unnoticed: the two
	// syntaxes take different routes and only one of them was broken.
	//
	// Articles never showed it because they enter through GetSharedNote, which resolves each
	// reference and swaps it for a share API URL before rendering. This does the same three steps
	// — parse the short link, mint the share token, fetch the rewritten note — rather than
	// duplicating the rewriting logic here.
	//
	// 与文章路径完全相同地解析并重写附件。
	//
	// 页面路径原本把 src.Content 直接交给 renderNoteBody，而那条管线里没有附件步骤。
	// 于是「![[图片]]」落到了 rewriteWikiLinks 手里，而它声明的职责是「去掉嵌入符号，保留可读名称」——
	// 对笔记嵌入是对的，对文件是错的，结果页面上每一张图片都只渲染成它自己的文件名。
	// Obsidian 的「![](路径)」写法不受影响，这正是这个缺陷能一直待在这里的原因：
	// 两种写法走不同的路，而只有一条是坏的。
	//
	// 文章从来看不到它，因为文章经由 GetSharedNote 进入，那一步会解析每个引用并在渲染前换成
	// 分享 API 地址。这里做的是同样的三步——解析短链、签发分享 token、取回重写后的笔记——
	// 而不是在本地复制一份重写逻辑。
	content := src.Content
	if src.Slug != "" {
		if pageUID, sid, perr := s.parseLocalShortLink(src.Slug); perr == nil {
			if share, serr := s.repo.GetByID(ctx, pageUID, sid); serr == nil && share != nil {
				if token, terr := s.tokenManager.ShareGenerate(share.ID, pageUID, share.Resources); terr == nil {
					if nd, nerr := s.GetSharedNote(ctx, token, share.ResID, ""); nerr == nil && nd != nil {
						content = nd.Content
					}
				}
			}
		}
	}

	html, err := s.renderNoteBody(ctx, uid, content, preprocessPageContainers)
	if err != nil {
		return nil, err
	}
	html = s.tuneBodyImages(ctx, uid, html)

	out := &dto.BlogPageDTO{
		Alias: alias,
		Slug:  src.Slug,
		// The page's own frontmatter title wins over the file name. See blogNoteTitle for why this
		// differs from the article path.
		//
		// 页面自己在 frontmatter 里写的标题优先于文件名。为何与文章路径不同，见 blogNoteTitle。
		Title: blogNoteTitle(src.Content, src.Title),
		// The container markers survive Markdown rendering as HTML comments, and are swapped for
		// real wrappers here — after the body exists, so the content between them was parsed as
		// ordinary Markdown rather than swallowed as a raw HTML block.
		//
		// 容器标记以 HTML 注释的形态穿过 Markdown 渲染，在这里换成真正的包裹层——
		// 在正文生成之后，因此它们之间的内容是按普通 Markdown 解析的，而不是被当作原始 HTML 块吞掉。
		HTML:       applyPageContainers(html),
		Path:       src.Path,
		Avatar:     src.Avatar,
		Duplicates: dup - 1,
	}
	if src.MTime > 0 {
		out.UpdatedAt = time.UnixMilli(src.MTime).Format("2006-01-02")
	}
	if alias == "friends" {
		// Only the friends page carries cards. Parsing here rather than for every alias keeps the
		// other pages free of a decoder that could never produce anything.
		//
		// 只有友链页带卡片。在这里按别名解析，而不是每个页面都跑一遍，
		// 使其它页面不必执行一个永远不会有产出的解码器。
		out.Friends = parseBlogFriends(src.Content)
	}
	return out, nil
}

// GetBlogSiteInfo returns the friends note's own `site:` block.
//
// It resolves the note from the same source list the blog builds, so the block follows the page's
// publication state: unshared or expired, it disappears and callers fall back to their defaults.
// The body is never rendered — only the frontmatter is decoded — because article and card pages
// call this on every view, and a goldmark pass per page is not something they can afford.
//
// GetBlogSiteInfo 返回友链笔记自己的 `site:` 块。
//
// 它从博客本已构建的同一份来源清单解析笔记，因此该块跟随页面的发布状态：取消分享或过期后
// 它就消失，调用方各自回退到默认值。正文从不渲染——只解码 frontmatter——因为文章页与名片页
// 每次浏览都会调用它，而每页多跑一遍 goldmark 是它们负担不起的。
func (s *shareService) GetBlogSiteInfo(ctx context.Context, uid int64) (*dto.BlogSiteInfoDTO, error) {
	sources, _, err := s.blogSources(ctx, uid)
	if err != nil {
		return nil, err
	}
	src, _ := pageNote(sources, "friends")
	if src == nil {
		return nil, nil
	}
	return parseBlogSiteInfo(src.Content), nil
}

func (s *shareService) CreateShortLink(ctx context.Context, uid int64, vaultName string, path string, pathHash string, baseURL string, longURL string, isForce bool) (string, error) { // Find vault first to get ID
	vault, err := s.vaultRepo.GetByName(ctx, vaultName, uid)
	if err != nil {
		return "", err
	}
	if vault == nil {
		return "", code.ErrorVaultNotFound
	}

	// Find existing share record by path using vault.ID
	share, err := s.repo.GetByPath(ctx, uid, vault.ID, pathHash)
	if err != nil {
		return "", err
	}

	if share == nil {
		return "", code.ErrorShareNotFound
	}

	// If short link already exists and not forcing regeneration, return it
	if !isForce && share.ShortLink != "" {
		return share.ShortLink, nil
	}

	// Built-in short link mode: generate it locally, with no third-party call at all.
	// The stored value is a stable /s/<slug> URL that resolves to a freshly signed share
	// URL on every visit, so it never expires the way a third-party short link does.
	// 内置短链模式：本地生成，完全不调用第三方。保存的是稳定的 /s/<slug> 地址，
	// 每次访问都会解析为重新签发的分享地址，因此不会像第三方短链那样到期失效。
	if strings.EqualFold(strings.TrimSpace(s.config.App.ShortLink.Mode), "local") {
		shortURL := fmt.Sprintf("%s/s/%s", strings.TrimRight(baseURL, "/"), s.BuildLocalShortLink(uid, share.ID))
		if err := s.repo.UpdateShortLink(ctx, uid, share.ID, shortURL); err != nil {
			return "", err
		}
		return shortURL, nil
	}

	// Prepare short link creation parameters from service config
	sinkBaseURL := s.config.App.ShortLink.BaseURL
	apiKey := s.config.App.ShortLink.APIKey
	password := s.config.App.ShortLink.Password
	cloaking := s.config.App.ShortLink.Cloaking

	// expiration matches the share record
	expiresAt := share.ExpiresAt

	// Use client-provided URL if available; otherwise fall back to generating one
	// 优先使用客户端传入的完整分享 URL，避免因重新生成 token 导致 URL 不一致
	if longURL == "" {
		token, err := s.tokenManager.ShareGenerate(share.ID, uid, share.Resources)
		if err != nil {
			return "", err
		}
		longURL = fmt.Sprintf("%s/share/%d/%s", strings.TrimRight(baseURL, "/"), share.ResID, token)
	}

	client := shortlink.NewSinkCoolClient(sinkBaseURL, apiKey)

	title := ""
	switch share.ResType {
	case "note":
		if note, err := s.noteRepo.GetByID(ctx, share.ResID, uid); err == nil && note != nil {
			title = strings.TrimSuffix(filepath.Base(note.Path), ".md")
		}
	case "file":
		if file, err := s.fileRepo.GetByID(ctx, share.ResID, uid); err == nil && file != nil {
			title = filepath.Base(file.Path)
		}
	}

	shortURL, err := client.Create(longURL, expiresAt, password, cloaking, title)

	if err != nil {
		return "", err
	}

	// Save the generated short link back to database
	if err := s.repo.UpdateShortLink(ctx, uid, share.ID, shortURL); err != nil {
		return "", err
	}

	return shortURL, nil
}

// StopShareByPath revokes a share by path
// StopShareByPath 根据路径撤销分享
func (s *shareService) StopShareByPath(ctx context.Context, uid int64, vaultName string, pathHash string) error {
	share, err := s.GetShareByPath(ctx, uid, vaultName, pathHash)
	if err != nil {
		return err
	}
	return s.StopShare(ctx, uid, share.ID)
}

// GetActiveNotePathsByVault returns active shared note paths for a vault
// GetActiveNotePathsByVault 返回指定 vault 下所有有效分享的笔记路径（两步查询，避免跨库 JOIN）
func (s *shareService) GetActiveNotePathsByVault(ctx context.Context, uid int64, vaultName string) ([]string, error) {
	vault, err := s.vaultRepo.GetByName(ctx, vaultName, uid)
	if err != nil {
		return nil, err
	}

	// Step 1: query active note res_ids from user_shares DB (no cross-DB JOIN)
	// 步骤1：从 user_shares 库查出有效分享的 note res_id 列表（不做跨库 JOIN）
	noteIDs, err := s.repo.ListActiveNoteResIDs(ctx, uid)
	if err != nil {
		return nil, err
	}
	if len(noteIDs) == 0 {
		return []string{}, nil
	}

	// Step 2: batch query notes from notes DB, filter by vault and non-deleted action
	// 步骤2：从 notes 库批量查笔记，按 vault 和非删除状态过滤
	notes, err := s.noteRepo.ListByIDs(ctx, noteIDs, uid)
	if err != nil {
		return nil, err
	}

	paths := make([]string, 0, len(notes))
	for _, n := range notes {
		if n.VaultID == vault.ID && n.Action != domain.NoteActionDelete {
			paths = append(paths, n.Path)
		}
	}
	return paths, nil
}

// GetSharedNote retrieves specific shared note details
// GetSharedNote 获取分享的单条笔记详情
func (s *shareService) GetSharedNote(ctx context.Context, shareToken string, noteID int64, password string) (*dto.NoteDTO, error) {
	return s.getSharedNote(ctx, shareToken, noteID, password, nil, true)
}

// getSharedNote is GetSharedNote with the two things the blog article path needs to change: the
// body images it emits, and whether the read counts as a visit.
//
// blog is nil for the /share/... page, which keeps the original URLs. When it is set, every body
// image is rewritten onto the /blog/img double track (1600px WebP for display, untouched original
// in data-origin-src for the lightbox) and the stable token replaces the share token.
//
// getSharedNote 是 GetSharedNote，加上博客文章路径需要改的两件事：它输出的正文图片，以及这次读取是否计为访问。
//
// /share/... 页面传入 nil，保持原有地址。传入时，每张正文图片都被改写为 /blog/img 的双轨
// （显示用 1600px WebP，灯箱用 data-origin-src 里的原图），并用稳定令牌取代分享令牌。
func (s *shareService) getSharedNote(ctx context.Context, shareToken string, noteID int64, password string, blog *blogBodyImages, recordView bool) (*dto.NoteDTO, error) {
	ridStr := strconv.FormatInt(noteID, 10)
	shareEntity, err := s.verifyShare(ctx, shareToken, ridStr, "note", password, recordView)
	if err != nil {
		if cObj, ok := err.(*code.Code); ok {
			return nil, cObj
		}
		return nil, code.ErrorInvalidAuthToken.WithDetails(err.Error())
	}

	// Retrieve note directly via ID (using resource owner's UID)
	// 直接通过 ID 获取笔记 (使用资源所有者的 UID)
	note, err := s.noteRepo.GetByID(ctx, noteID, shareEntity.UID)
	if err != nil {
		return nil, code.ErrorNoteNotFound
	}

	// Reject genuinely deleted notes.
	// Rename leaves a tombstone with Rename=1 and must stay readable (share links keep
	// working after a file is renamed/moved — see MigrateResID), but a real delete
	// (single-note delete or a whole folder being removed) sets Rename=0 and must not
	// leak content through previously issued share links.
	// 拒绝真正被删除的笔记：重命名留下的墓碑 Rename=1 必须保持可读（文件改名后分享链接继续
	// 可用），而真正的删除（单篇删除或整个目录被删除）会把 Rename 置 0，此时不得再通过旧分享
	// 链接读出正文。
	if note.Action == domain.NoteActionDelete && note.Rename == 0 {
		return nil, code.ErrorNoteNotFound
	}

	noteDTO := &dto.NoteDTO{
		ID:               note.ID,
		Path:             note.Path,
		PathHash:         note.PathHash,
		Content:          note.Content,
		ContentHash:      note.ContentHash,
		Version:          note.Version,
		Ctime:            note.Ctime,
		Mtime:            note.Mtime,
		UpdatedTimestamp: note.UpdatedTimestamp,
		UpdatedAt:        timex.Time(note.UpdatedAt),
		CreatedAt:        timex.Time(note.CreatedAt),
	}

	fileRefs, err := s.resolveSharedNoteFiles(ctx, shareEntity.UID, note.VaultID, note.Path, noteDTO.Content)
	if err != nil {
		s.logger.Warn("GetSharedNote resolveSharedNoteFiles failed", zap.Error(err), zap.String("notePath", note.Path))
	}

	if len(fileRefs) > 0 {
		updatedResources, changed := mergeShareFileResources(shareEntity.Resources, fileRefs)
		if changed {
			if err := s.repo.UpdateResources(ctx, shareEntity.UID, shareEntity.SID, updatedResources); err != nil {
				s.logger.Warn("GetSharedNote UpdateResources failed", zap.Error(err), zap.Int64("shareID", shareEntity.SID))
			} else {
				shareEntity.Resources = updatedResources
			}
		}
	}

	// Build the body-image URL builder for this render: nil on the share page, the blog's double
	// track on a public article.
	//
	// 为本次渲染构造正文图片地址构造器：分享页为 nil，公开文章上是博客的双轨。
	var urls bodyImageURLs
	if blog != nil {
		urls = func(file *domain.File) (string, string) {
			return blog.srcURL(file), blog.originURL(file)
		}
	}

	newContent := rewriteWikiAttachmentEmbeds(noteDTO.Content, fileRefs, shareToken, password, urls)
	newContent = rewriteMarkdownImageLinks(newContent, fileRefs, shareToken, password, urls)
	newContent = rewriteHTMLImageSources(newContent, fileRefs, shareToken, password, urls)
	// Rewrite any inline HTML <video>/<audio>/<source> the user wrote
	// directly in their note. Each tag has the same `src` capture shape as
	// <img>, so reuse rewriteHTMLMediaSources for all three. This pairs with
	// the htmlMediaRegexes loop in extractSharedNoteFileRefs which gates
	// share authorization; without the rewrite, src would still point at the
	// raw vault path and the share viewer's <video>/<audio> player could not
	// fetch the file (it has no auth context for the vault file route).
	// 把用户直接写在笔记里的内联 HTML <video>/<audio>/<source> 一并改写。
	// 三者 src 的捕获形态与 <img> 完全一致，因此复用 rewriteHTMLMediaSources。
	// 该步骤与 extractSharedNoteFileRefs 中的 htmlMediaRegexes 循环成对使用：
	// 提取负责把 src 路径放进分享授权资源，重写则把 src 替换为分享 API URL，
	// 否则分享视图里的播放器拿到的是原始 vault 路径，没有授权也就无法加载。
	newContent = rewriteHTMLMediaSources(newContent, htmlVideoRegex, "video", fileRefs, shareToken, password)
	newContent = rewriteHTMLMediaSources(newContent, htmlAudioRegex, "audio", fileRefs, shareToken, password)
	newContent = rewriteHTMLMediaSources(newContent, htmlSourceRegex, "source", fileRefs, shareToken, password)
	newContent = rewriteExcalidrawEmbeddedFiles(newContent, fileRefs, shareToken, password)
	noteDTO.Content = newContent

	return noteDTO, nil
}

// rewriteExcalidrawEmbeddedFiles replaces the [[vault/path]] targets in an
// Excalidraw note's "## Embedded Files" section with authorized share URLs.
// The web viewer accepts both raw vault paths (private notes) and these URLs
// (shared notes), so the same drawing parser works in both modes.
//
// Only the Embedded Files section is touched. Matching the whole note would
// allow prose or code samples like `12345678: [[secret.png]]` to add unrelated
// files to the share resources.
//
// rewriteExcalidrawEmbeddedFiles 将 Excalidraw 笔记 "## Embedded Files" 段中的
// [[vault/path]] 替换为带授权信息的分享 URL；只处理该段，避免正文/代码块中的
// 相似行被误认为嵌入文件而扩大分享范围。
func rewriteExcalidrawEmbeddedFiles(content string, fileRefs map[string]*domain.File, shareToken, password string) string {
	start, end, ok := findExcalidrawEmbeddedFilesSection(content)
	if !ok || start >= end {
		return content
	}

	body := content[start:end]
	rewritten := excalidrawEmbeddedFileRegex.ReplaceAllStringFunc(body, func(match string) string {
		sub := excalidrawEmbeddedFileRegex.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}

		ref := extractObsidianEmbedPath(sub[1])
		file := fileRefs[ref]
		if file == nil {
			return match
		}

		id := strings.TrimSpace(strings.SplitN(match, ":", 2)[0])
		return id + ": " + buildSharedFileAPIURL(file.ID, shareToken, password)
	})
	if rewritten == body {
		return content
	}
	return content[:start] + rewritten + content[end:]
}

// findExcalidrawEmbeddedFilesSection returns the byte range of the body of the
// first "Embedded Files" heading, excluding the heading line itself.
func findExcalidrawEmbeddedFilesSection(content string) (start, end int, ok bool) {
	offset := 0
	inSection := false

	for _, line := range strings.SplitAfter(content, "\n") {
		lineStart := offset
		offset += len(line)

		text, isHeading := excalidrawHeadingText(line)
		if !isHeading {
			continue
		}

		if !inSection {
			if strings.EqualFold(text, "Embedded Files") {
				inSection = true
				start = offset
			}
			continue
		}

		return start, lineStart, true
	}

	if inSection {
		return start, len(content), true
	}
	return 0, 0, false
}

func excalidrawHeadingText(line string) (string, bool) {
	text := strings.TrimSpace(line)
	level := 0
	for level < len(text) && text[level] == '#' {
		level++
	}
	if level < 1 || level > 3 {
		return "", false
	}
	if level < len(text) && text[level] != ' ' && text[level] != '\t' {
		return "", false
	}
	return strings.TrimSpace(text[level:]), true
}

func extractExcalidrawEmbeddedFileRefs(content string) []string {
	start, end, ok := findExcalidrawEmbeddedFilesSection(content)
	if !ok || start >= end {
		return nil
	}

	body := content[start:end]
	refs := make([]string, 0)
	for _, match := range excalidrawEmbeddedFileRegex.FindAllStringSubmatch(body, -1) {
		if len(match) < 2 {
			continue
		}
		ref := extractObsidianEmbedPath(match[1])
		if ref != "" {
			refs = append(refs, ref)
		}
	}
	return refs
}

func (s *shareService) resolveSharedNoteFiles(ctx context.Context, uid int64, vaultID int64, notePath string, content string) (map[string]*domain.File, error) {
	rawRefs := extractSharedNoteFileRefs(content)
	if len(rawRefs) == 0 {
		return map[string]*domain.File{}, nil
	}

	result := make(map[string]*domain.File, len(rawRefs))
	for _, rawRef := range rawRefs {
		file, err := s.resolveSharedFileReference(ctx, uid, vaultID, notePath, rawRef)
		if err != nil {
			return nil, err
		}
		if file != nil {
			result[rawRef] = file
		}
	}
	return result, nil
}

func (s *shareService) resolveSharedFileReference(ctx context.Context, uid int64, vaultID int64, notePath string, rawRef string) (*domain.File, error) {
	ref := strings.TrimSpace(rawRef)
	if !isLocalSharePath(ref) {
		return nil, nil
	}

	for _, candidate := range buildSharePathCandidates(notePath, ref) {
		file, err := s.fileRepo.GetByPath(ctx, candidate, vaultID, uid)
		if err == nil && file != nil && file.Action != domain.FileActionDelete {
			return file, nil
		}
	}

	// The basename fallback must search with the same percent-decoded name
	// that buildSharePathCandidates already applies to the exact-path
	// lookups; otherwise an encoded ref such as "Pasted%20image%201.png"
	// never matches the literal Obsidian path stored in the file table (#501).
	// 按文件名回退查找时，须先对引用做与精确路径候选相同的百分号解码，
	// 否则 "Pasted%20image%201.png" 这类编码引用永远匹配不上文件表中保存的
	// Obsidian 原始字面路径（#501）。
	if decoded, err := url.PathUnescape(ref); err == nil && decoded != "" {
		ref = decoded
	}
	normalizedRef := normalizeShareVaultPath(ref)
	if normalizedRef != "" && !strings.Contains(normalizedRef, "/") {
		file, err := s.fileRepo.GetByPathLike(ctx, normalizedRef, vaultID, uid)
		if err == nil && file != nil && file.Action != domain.FileActionDelete {
			return file, nil
		}
	}

	// 精确候选与「不含目录的引用」兜底全部落空后，再退化为 basename 后缀匹配。
	//
	// 覆盖从 WPS/Word 粘贴进来的 HTML 引用，例如
	//   <img src="images/<hash>.png">
	// 这类「带目录的相对引用」在服务端的实体常常落在另一个目录
	// （如 图片/images/<hash>.png，或附件被整理后重新归类），按 noteDir
	// 拼出的精确路径永远对不上；而 Obsidian 原生嵌入 ![[<hash>.png]] 正因
	// ref 不含 '/' 才一直享有上面那条 GetByPathLike 兜底。
	// 缺了这一段，同一张图用 wiki 语法能显示、改用 HTML 语法就会降级成
	// 「图片未同步到服务端」。
	if base := path.Base(ref); base != "." && base != "/" && base != "" && base != ref {
		file, err := s.fileRepo.GetByPathLike(ctx, base, vaultID, uid)
		if err == nil && file != nil && file.Action != domain.FileActionDelete {
			return file, nil
		}
	}

	return nil, nil
}

func extractSharedNoteFileRefs(content string) []string {
	seen := make(map[string]struct{})
	refs := make([]string, 0)

	for _, match := range attachmentRegex.FindAllStringSubmatch(content, -1) {
		if len(match) < 2 {
			continue
		}
		ref := extractObsidianEmbedPath(match[1])
		if ref == "" || !isLocalSharePath(ref) {
			continue
		}
		if _, ok := seen[ref]; ok {
			continue
		}
		seen[ref] = struct{}{}
		refs = append(refs, ref)
	}

	for _, ref := range extractExcalidrawEmbeddedFileRefs(content) {
		if ref == "" || !isLocalSharePath(ref) {
			continue
		}
		if _, ok := seen[ref]; ok {
			continue
		}
		seen[ref] = struct{}{}
		refs = append(refs, ref)
	}

	for _, match := range markdownImageRegex.FindAllStringSubmatch(content, -1) {
		if len(match) < 3 {
			continue
		}
		ref, _, _ := parseMarkdownLinkTarget(match[2])
		ref = strings.TrimSpace(ref)
		if ref == "" || !isLocalSharePath(ref) {
			continue
		}
		if _, ok := seen[ref]; ok {
			continue
		}
		seen[ref] = struct{}{}
		refs = append(refs, ref)
	}

	for _, match := range htmlImageRegex.FindAllStringSubmatch(content, -1) {
		if len(match) < 4 {
			continue
		}
		ref := strings.TrimSpace(match[3])
		if ref == "" || !isLocalSharePath(ref) {
			continue
		}
		if _, ok := seen[ref]; ok {
			continue
		}
		seen[ref] = struct{}{}
		refs = append(refs, ref)
	}

	// HTML media tags (<video src=...>, <audio src=...>, <source src=...>)
	// share the same `src` capture position as <img>, so a single loop over
	// htmlMediaRegexes is enough to extract their refs into the file map.
	// Without this, shared notes containing raw HTML like
	//   <video src="assets/clip.mp4" controls></video>
	// would never have "assets/clip.mp4" added to fileLinks, leaving the
	// downstream rewriter unable to swap the path for an authorized share
	// API URL and the embedded player unable to load the file.
	// HTML 媒体标签（<video src=...>、<audio src=...>、<source src=...>）的
	// `src` 捕获位与 <img> 一致，因此遍历 htmlMediaRegexes 即可。如果不在此
	// 处提取，分享笔记中如下这类原生 HTML 的 src 永远不会进入 fileLinks，
	// 后续的重写器也就无法把路径替换为带授权信息的分享 API URL，前端的播放
	// 器自然就加载不到文件。
	for _, re := range htmlMediaRegexes {
		for _, match := range re.FindAllStringSubmatch(content, -1) {
			if len(match) < 4 {
				continue
			}
			ref := strings.TrimSpace(match[3])
			if ref == "" || !isLocalSharePath(ref) {
				continue
			}
			if _, ok := seen[ref]; ok {
				continue
			}
			seen[ref] = struct{}{}
			refs = append(refs, ref)
		}
	}

	return refs
}

func extractObsidianEmbedPath(inner string) string {
	rawPath := inner
	if idx := strings.IndexAny(inner, "|#"); idx != -1 {
		rawPath = inner[:idx]
	}
	return strings.TrimSpace(rawPath)
}

func parseMarkdownLinkTarget(raw string) (target string, start int, end int) {
	start = 0
	for start < len(raw) {
		switch raw[start] {
		case ' ', '\t', '\n':
			start++
		default:
			goto targetStart
		}
	}
	return "", -1, -1

targetStart:
	if raw[start] == '<' {
		end = strings.IndexByte(raw[start+1:], '>')
		if end == -1 {
			return "", -1, -1
		}
		end += start + 2
		return raw[start+1 : end-1], start, end
	}

	end = len(raw)
	escaped := false
	for i := start; i < len(raw); i++ {
		if escaped {
			escaped = false
			continue
		}
		switch raw[i] {
		case '\\':
			escaped = true
		case ' ', '\t', '\n':
			end = i
			return raw[start:end], start, end
		}
	}

	return raw[start:end], start, end
}

// detectMediaKindByExt returns "image", "video", "audio", or "" based on the
// file extension of p. Extensions are matched case-insensitively.
// detectMediaKindByExt 根据 p 的扩展名返回 "image"、"video"、"audio" 或 ""，
// 大小写不敏感。
func detectMediaKindByExt(p string) string {
	ext := strings.ToLower(filepath.Ext(p))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".bmp":
		return "image"
	case ".mp4", ".webm", ".mov", ".mkv", ".avi", ".ogv":
		return "video"
	case ".mp3", ".wav", ".m4a", ".flac", ".aac", ".ogg":
		return "audio"
	case ".pdf":
		return "pdf"
	}
	return ""
}

// parseSizeFromAlt reads a width (or width x height) from an alt value.
//
// It is deliberately conservative. A caption such as "2026" or "1" is a plausible string and an
// implausible picture width, so the range check is what separates the two; and because a wrong
// size silently distorts the layout, anything ambiguous is left as a caption.
//
// parseSizeFromAlt 从 alt 值读取宽度（或 宽 x 高）。
//
// 它刻意保守。像 "2026" 或 "1" 这样的图注是合理的字符串但作为图片宽度不合理，
// 因此区间检查就是区分两者的依据；而错误的尺寸会静默破坏版式，所以任何含糊的情况都保留为图注。
func parseSizeFromAlt(alt string) (int, int, bool) {
	alt = strings.TrimSpace(alt)
	if alt == "" {
		return 0, 0, false
	}
	w, h := 0, 0
	if i := strings.IndexByte(alt, 'x'); i > 0 {
		var ok bool
		if w, ok = atoiPositive(alt[:i]); !ok {
			return 0, 0, false
		}
		if h, ok = atoiPositive(alt[i+1:]); !ok {
			return 0, 0, false
		}
	} else {
		var ok bool
		if w, ok = atoiPositive(alt); !ok {
			return 0, 0, false
		}
	}
	// The ceiling is the load-bearing choice here. The article column is 900px wide and every
	// image gets max-width:100%, so a width above roughly the column's own size has no visible
	// effect — which means large numbers are far more likely to be captions than widths.
	// Measured: the vault's real sizes are 196-634; a year-shaped caption such as "2026" must
	// stay a caption, and it does, because 2026 is above the ceiling.
	//
	// 上界是这里的关键取舍。内容列宽 900px，且每张图都带 max-width:100%，
	// 因此大于约等于列宽的数字不会产生可见效果——这说明大数字更可能是图注而不是宽度。
	// 实测：仓库中的真实尺寸是 196–634；像 "2026" 这样的年份形态图注必须保持为图注，
	// 而它确实如此，因为 2026 高于上界。
	const minWidth, maxWidth = 20, 1200
	if w < minWidth || w > maxWidth {
		return 0, 0, false
	}
	if h != 0 && (h < minWidth || h > maxWidth) {
		return 0, 0, false
	}
	return w, h, true
}

// atoiPositive parses a non-negative decimal integer without pulling in strconv.
// atoiPositive 解析一个非负十进制整数，避免引入 strconv。
func atoiPositive(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int(r-'0')
		if n > 100000 {
			return 0, false
		}
	}
	return n, true
}

// renderPDFReference decides between an inline viewer and a plain link.
//
// Inline embedding is a real improvement for a small handout — the reader stays in the article —
// but an <embed> makes the browser fetch the entire document at page load, so a scanned textbook
// would turn opening a page into a download. Above the cap the link-only treatment is kept, and
// the reader is told why.
//
// renderPDFReference 在内联阅读器与普通链接之间做选择。
//
// 对一份小讲义来说内联确实是改进——读者留在文章里——但 <embed> 会让浏览器在页面加载时就取回
// 整个文档，于是一本扫描教材会把「打开一页」变成一次下载。超过上限时保持仅链接的处理，
// 并告诉读者原因。
func renderPDFReference(apiURL, path string, size int64, alt string) string {
	label := alt
	if strings.TrimSpace(label) == "" {
		label = noteTitle(path)
	}
	esc := func(s string) string { return calloutHTMLReplacer.Replace(s) }

	if size > 0 && size <= pdfEmbedMaxBytes {
		return `<figure class="pdfembed"><embed src="` + apiURL + `" type="application/pdf" ` +
			`title="` + esc(label) + `" /><figcaption><a href="` + apiURL +
			`" target="_blank" rel="noopener noreferrer">` + esc(label) + `（在新标签页打开）</a></figcaption></figure>`
	}

	reason := "（文件较大，未内联）"
	if size == 0 {
		reason = ""
	}
	return `<a class="pdflink" href="` + apiURL + `" target="_blank" rel="noopener noreferrer">📄 ` +
		esc(label) + `</a><span class="pdfnote">` + reason + `</span>`
}

// wikiEmbedOptions is the parsed option list of an Obsidian embed, ![[file|…]].
//
// Obsidian itself puts nothing but a size in that slot, but notes written by hand use it as a
// caption too, and both readings appear in this vault. The two are told apart by what they can
// mean: a number in a plausible width range is a size, anything else is a caption.
//
// wikiEmbedOptions 是 Obsidian 嵌入 ![[file|…]] 解析后的选项列表。
//
// Obsidian 本身在那个位置只放尺寸，但手写的笔记也把它当图注用，而两种写法在本仓库里都出现过。
// 区分依据是它们能意味着什么：落在合理宽度区间内的数字是尺寸，其它一切都是图注。
type wikiEmbedOptions struct {
	Width   int
	Height  int
	Caption string
}

// parseWikiEmbedOptions reads the `|`-separated options of an embed.
//
// Accepted forms, all of which occur in real notes:
//
//	![[img.png]]                  no options
//	![[img.png|400]]              width
//	![[img.png|400x300]]          width and height
//	![[img.png|图注文字]]           caption
//	![[img.png|图注文字|400]]       caption and width
//
// A second size token is ignored rather than applied: two widths cannot both be true, and the
// first one is the one the author wrote next to the file name.
//
// parseWikiEmbedOptions 读取嵌入的 `|` 分隔选项。
//
// 接受的形式（真实笔记里都出现过）：
//
//	![[img.png]]                  无选项
//	![[img.png|400]]              宽度
//	![[img.png|400x300]]          宽与高
//	![[img.png|图注文字]]           图注
//	![[img.png|图注文字|400]]       图注与宽度
//
// 第二个尺寸会被忽略而不是叠加：两个宽度不可能同时为真，而第一个才是作者写在文件名旁边的那个。
func parseWikiEmbedOptions(options string) wikiEmbedOptions {
	var out wikiEmbedOptions
	for _, raw := range strings.Split(options, "|") {
		part := strings.TrimSpace(raw)
		if part == "" {
			continue
		}
		if wikiEmbedSizeRegex.MatchString(part) {
			if w, h, ok := parseSizeFromAlt(part); ok {
				if out.Width == 0 {
					out.Width, out.Height = w, h
				}
				continue
			}
		}
		if out.Caption == "" {
			out.Caption = part
		} else {
			out.Caption += " " + part
		}
	}
	return out
}

// rewriteWikiAttachmentEmbeds turns Obsidian's ![[file]] embeds into HTML.
//
// images go through the caller's URL builder when one is supplied (the blog's double track),
// and keep pointing at /api/share/file otherwise (the share page). A caption becomes both the
// alt text and a visible <figcaption> inside <figure class="post-fig">, so a figure is announced
// to a screen reader and printed under the picture — the same two places a reader expects it.
//
// rewriteWikiAttachmentEmbeds 把 Obsidian 的 ![[file]] 嵌入改写为 HTML。
//
// 图片在调用方提供了地址构造器时走它（博客的双轨），否则继续指向 /api/share/file（分享页）。
// 图注同时成为 alt 文本与 <figure class="post-fig"> 里可见的 <figcaption>，
// 于是同一段文字既会被读屏软件念出，也会印在图片下方——正是读者期待的这两处。
func rewriteWikiAttachmentEmbeds(content string, fileRefs map[string]*domain.File, shareToken string, password string, urls bodyImageURLs) string {
	return attachmentRegex.ReplaceAllStringFunc(content, func(match string) string {
		submatches := attachmentRegex.FindStringSubmatch(match)
		if len(submatches) < 2 {
			return match
		}

		inner := submatches[1]
		rawPath := inner
		options := ""

		// Extract resource path (remove part after alias | and anchor #)
		// 提取资源路径（移除别名 | 和锚点 # 之后的部分）
		if idx := strings.IndexAny(inner, "|#"); idx != -1 {
			rawPath = inner[:idx]
			if inner[idx] == '|' {
				options = strings.TrimSpace(inner[idx+1:])
			}
		}
		rawPath = strings.TrimSpace(rawPath)
		if rawPath == "" {
			return match
		}

		file := fileRefs[rawPath]
		if file == nil {
			return match
		}

		apiURL := buildSharedFileAPIURL(file.ID, shareToken, password)
		ext := filepath.Ext(strings.ToLower(file.Path))

		isImage := strings.Contains(".png.jpg.jpeg.gif.svg.webp.bmp", ext) && ext != ""
		isVideo := strings.Contains(".mp4.webm.ogg.mov", ext) && ext != ""
		isAudio := strings.Contains(".mp3.wav.ogg.m4a.flac", ext) && ext != ""

		if isImage {
			opts := parseWikiEmbedOptions(options)
			src, origin := apiURL, ""
			if urls != nil {
				if blogSrc, blogOrigin := urls(file); blogSrc != "" {
					src, origin = blogSrc, blogOrigin
				}
			}
			alt := rawPath
			if opts.Caption != "" {
				alt = opts.Caption
			}

			var b strings.Builder
			b.WriteString(`<img src="`)
			b.WriteString(src)
			b.WriteString(`"`)
			if origin != "" && origin != src {
				b.WriteString(` data-origin-src="`)
				b.WriteString(origin)
				b.WriteString(`"`)
			}
			b.WriteString(` alt="`)
			b.WriteString(calloutHTMLReplacer.Replace(alt))
			b.WriteString(`"`)
			if opts.Width > 0 {
				b.WriteString(` width="`)
				b.WriteString(itoa(int64(opts.Width)))
				b.WriteString(`"`)
			}
			if opts.Height > 0 {
				b.WriteString(` height="`)
				b.WriteString(itoa(int64(opts.Height)))
				b.WriteString(`"`)
			}
			b.WriteString(` />`)

			if opts.Caption == "" {
				return b.String()
			}
			return `<figure class="post-fig">` + b.String() +
				`<figcaption>` + calloutHTMLReplacer.Replace(opts.Caption) + `</figcaption></figure>`
		}
		if isVideo {
			return `<video src="` + apiURL + `" controls style="max-width:100%"></video>`
		}
		if isAudio {
			return `<audio src="` + apiURL + `" controls></audio>`
		}
		return `<a href="` + apiURL + `" target="_blank">📎 ` + calloutHTMLReplacer.Replace(rawPath) + `</a>`
	})
}

// imageURLBuilder is the optional last argument of every body-image rewriter. Passing one switches
// the rewriter to the blog's double track; omitting it keeps the share page's single URL.
// imageURLBuilder 是每个正文图片改写函数的可选末参。传入即切到博客的双轨；省略则保持分享页的单一地址。
func imageURLBuilder(urls []bodyImageURLs) bodyImageURLs {
	if len(urls) > 0 {
		return urls[0]
	}
	return nil
}

func rewriteMarkdownImageLinks(content string, fileRefs map[string]*domain.File, shareToken string, password string, urls ...bodyImageURLs) string {
	urlFor := imageURLBuilder(urls)
	return markdownImageRegex.ReplaceAllStringFunc(content, func(match string) string {
		submatches := markdownImageRegex.FindStringSubmatch(match)
		if len(submatches) < 3 {
			return match
		}

		target, start, end := parseMarkdownLinkTarget(submatches[2])
		if target == "" || start < 0 || end < 0 {
			return match
		}

		file := fileRefs[strings.TrimSpace(target)]
		if file == nil {
			return match
		}

		apiURL := buildSharedFileAPIURL(file.ID, shareToken, password)
		origin := ""
		if urlFor != nil {
			if blogSrc, blogOrigin := urlFor(file); blogSrc != "" {
				apiURL, origin = blogSrc, blogOrigin
			}
		}
		alt := submatches[1]

		// Dispatch by file extension so that markdown image syntax pointing
		// at a video or audio file (e.g. `![alt](clip.mp4)`) is rendered as
		// a proper <video>/<audio> HTML element in the share view, instead
		// of a broken <img>. This mirrors the wiki-style ![[]] dispatch
		// already done in the attachment rewriter above, and is the server-
		// side counterpart of the webgui's rewriteMarkdownImageLinks media
		// dispatch.
		// 按文件扩展名分发：让 Markdown 图片语法指向视频/音频的引用
		// （如 `![alt](clip.mp4)`）在分享视图中渲染为 <video>/<audio> HTML，
		// 而不是坏掉的 <img>。与上面 wiki 风格 ![[]] 附件重写器的分发逻辑
		// 一致，也是 webgui 端 rewriteMarkdownImageLinks 媒体分发的服务端
		// 对应物。
		switch detectMediaKindByExt(file.Path) {
		case "video":
			return `<video src="` + apiURL + `" controls style="max-width:100%"></video>`
		case "audio":
			return `<audio src="` + apiURL + `" controls></audio>`
		case "pdf":
			return renderPDFReference(apiURL, file.Path, file.Size, alt)
		case "":
			// Non-media attachment (e.g. `![](notes.txt)`): render a download
			// link instead of a broken <img>, matching the wiki-style `![[]]`
			// rewriter above. The alt text (or file path) becomes the label and
			// is HTML-escaped because it is user-authored note content (#501).
			// A file record without a path cannot be classified, so leave it
			// on the image default below to keep the previous behaviour.
			// 普通附件（如 `![](notes.txt)`）：输出下载链接而不是坏掉的 <img>，
			// 与上方 wiki 风格 `![[]]` 重写器一致。链接文字取 alt（为空时取
			// 文件路径），因其来自用户笔记内容，须做 HTML 转义（#501）。
			// 没有路径的文件记录无法判定类型，交由下方图片默认分支维持原行为。
			if file.Path != "" {
				label := alt
				if label == "" {
					label = file.Path
				}
				return `<a href="` + apiURL + `" target="_blank">📎 ` + stdhtml.EscapeString(label) + `</a>`
			}
		}

		// originAttr is empty on the share page, and on the blog it is what the lightbox swaps
		// in once the reader has already seen the fast copy.
		// originAttr 在分享页为空；在博客上它正是灯箱在读者看过快图之后换上的那张。
		originAttr := ""
		if origin != "" && origin != apiURL {
			originAttr = ` data-origin-src="` + origin + `"`
		}

		// An alt that is a bare number is a width, not a caption.
		//
		// Measured in this vault: 24 occurrences of `![N](image.jpg)` with N in
		// {196, 281, 313, 314, 376, 634}, all inside the range a picture actually occupies and
		// repeated in groups of four (the same image referenced from four notes). That is the
		// obsidian-adjustable-media convention, which puts the size in the alt slot because
		// Markdown image syntax has nowhere else to put it.
		//
		// Guarded so a genuine numeric caption is not turned into a size: the number must parse,
		// must be plausible as a width, and the target must actually be an image.
		//
		// 纯数字的 alt 是宽度，不是图注。
		//
		// 本仓库实测：24 处 `![N](image.jpg)`，N 取值 {196, 281, 313, 314, 376, 634}，
		// 全部落在图片实际占据的范围内，并且每四个一组重复（同一张图被四篇笔记引用）。
		// 这是 obsidian-adjustable-media 的约定：把尺寸放在 alt 槽位，因为 Markdown 图片语法
		// 没有别的地方可放。
		//
		// 加上守卫，避免把真正的数字图注当成尺寸：数字必须能解析、必须作为宽度合理、
		// 且目标确实是一张图片。
		if w, h, ok := parseSizeFromAlt(alt); ok && detectMediaKindByExt(file.Path) == "image" {
			// max-width keeps a large requested width from overflowing the column, and the
			// explicit height/aspect handling is why the height form is written separately:
			// pinning both dimensions must not also force max-width:100% onto the height.
			//
			// max-width 防止请求的较大宽度溢出内容列；高度形态单独书写的原因正在于此：
			// 同时钉住两个尺寸时，不应把 max-width:100% 也套到高度上。
			style := ` style="width:` + itoa(int64(w)) + `px;max-width:100%;height:auto"`
			if h > 0 {
				style = ` style="width:` + itoa(int64(w)) + `px;height:` + itoa(int64(h)) + `px;max-width:100%"`
			}
			return `<img src="` + apiURL + `" alt=""` + style + originAttr + ` />`
		}

		// The blog needs an HTML <img>: the lightbox reads data-origin-src, and Markdown image
		// syntax has nowhere to carry an attribute. The share page keeps the Markdown form it
		// always emitted, so nothing about that page changes.
		//
		// 博客需要 HTML <img>：灯箱要读 data-origin-src，而 Markdown 图片语法没有地方携带属性。
		// 分享页保持它一直输出的 Markdown 形态，因此那个页面没有任何变化。
		if urlFor != nil {
			return `<img src="` + apiURL + `" alt="` + calloutHTMLReplacer.Replace(alt) + `"` + originAttr + ` />`
		}

		// Image (default) — preserve the original markdown image form, only
		// substituting the URL.
		replacementTarget := apiURL
		rawTarget := submatches[2][start:end]
		if strings.HasPrefix(rawTarget, "<") && strings.HasSuffix(rawTarget, ">") {
			replacementTarget = "<" + replacementTarget + ">"
		}

		return "![" + alt + "](" + submatches[2][:start] + replacementTarget + submatches[2][end:] + ")"
	})
}

func rewriteHTMLImageSources(content string, fileRefs map[string]*domain.File, shareToken string, password string, urls ...bodyImageURLs) string {
	urlFor := imageURLBuilder(urls)
	return htmlImageRegex.ReplaceAllStringFunc(content, func(match string) string {
		submatches := htmlImageRegex.FindStringSubmatch(match)
		if len(submatches) < 5 {
			return match
		}

		file := fileRefs[strings.TrimSpace(submatches[3])]
		if file == nil {
			return match
		}

		src := buildSharedFileAPIURL(file.ID, shareToken, password)
		origin := ""
		if urlFor != nil {
			if blogSrc, blogOrigin := urlFor(file); blogSrc != "" {
				src, origin = blogSrc, blogOrigin
			}
		}
		after := submatches[4]
		if origin != "" && origin != src && !strings.Contains(strings.ToLower(after), "data-origin-src") {
			after += ` data-origin-src="` + origin + `"`
		}

		return "<img" + submatches[1] + "src=" + submatches[2] + src + submatches[2] + after + ">"
	})
}

// rewriteHTMLMediaSources rewrites the `src` attribute on every HTML media
// tag matched by `re` (e.g. <video>, <audio>, <source>) to the per-file
// share API URL when the original src resolves through fileRefs. The match
// shape is identical to htmlImageRegex (groups: beforeSrc, quote, rawSrc,
// afterSrc), so the replacement reuses the same template, including
// preservation of any trailing `/` from a self-closing form like
// `<source ... />` (which falls inside `afterSrc`).
//
// This is the pipeline counterpart of extractSharedNoteFileRefs's media
// loop: extraction populates fileRefs, rewriting then swaps paths for
// authorized share URLs so the embedded player can fetch the file.
//
// rewriteHTMLMediaSources 将匹配到的 HTML 媒体标签（<video>/<audio>/<source>）
// 的 src 属性改写为按文件 ID 生成的分享 API URL；正则的捕获位与
// htmlImageRegex 完全一致，所以替换模板可以复用，包括把 `<source ... />`
// 这种自闭合形式的尾部 `/`（落在 afterSrc 中）保留下来。
//
// 该函数与 extractSharedNoteFileRefs 中的媒体提取循环成对使用：先在提取阶段
// 把 src 加入 fileRefs，然后在此处把 src 替换为带授权的分享 URL，前端播放器
// 才能拉到对应文件。
func rewriteHTMLMediaSources(content string, re *regexp.Regexp, tagName string, fileRefs map[string]*domain.File, shareToken string, password string) string {
	return re.ReplaceAllStringFunc(content, func(match string) string {
		submatches := re.FindStringSubmatch(match)
		if len(submatches) < 5 {
			return match
		}

		file := fileRefs[strings.TrimSpace(submatches[3])]
		if file == nil {
			return match
		}

		return "<" + tagName + submatches[1] + "src=" + submatches[2] + buildSharedFileAPIURL(file.ID, shareToken, password) + submatches[2] + submatches[4] + ">"
	})
}

func buildSharedFileAPIURL(fileID int64, shareToken string, password string) string {
	params := url.Values{}
	params.Set("id", strconv.FormatInt(fileID, 10))
	params.Set("share_token", shareToken)
	if password != "" {
		params.Set("password", password)
	}
	return "/api/share/file?" + params.Encode()
}

func mergeShareFileResources(resources map[string][]string, fileRefs map[string]*domain.File) (map[string][]string, bool) {
	merged := cloneShareResources(resources)
	allowed := make(map[string]struct{}, len(merged["file"]))
	for _, id := range merged["file"] {
		allowed[id] = struct{}{}
	}

	changed := false
	for _, file := range fileRefs {
		id := strconv.FormatInt(file.ID, 10)
		if _, ok := allowed[id]; ok {
			continue
		}
		merged["file"] = append(merged["file"], id)
		allowed[id] = struct{}{}
		changed = true
	}

	if changed {
		sort.Strings(merged["file"])
	}

	return merged, changed
}

func cloneShareResources(resources map[string][]string) map[string][]string {
	cloned := make(map[string][]string, len(resources))
	for key, values := range resources {
		cloned[key] = append([]string(nil), values...)
	}
	return cloned
}

func buildSharePathCandidates(notePath string, rawRef string) []string {
	ref := strings.TrimSpace(strings.ReplaceAll(rawRef, "\\", "/"))
	if ref == "" || !isLocalSharePath(ref) {
		return nil
	}

	// Standard markdown image links require characters such as spaces or
	// non-ASCII to be percent-encoded (e.g. "图片/foo%201.jpg"), but the
	// canonical path stored in the file table is the literal Obsidian path
	// (e.g. "图片/foo 1.jpg"). Decode percent-encoding here so the DB lookup
	// matches regardless of which link form the note used.
	// 标准 Markdown 图片链接中的空格、非 ASCII 字符等需要百分号编码（如
	// "图片/foo%201.jpg"），但文件表里存的是 Obsidian 原始字面路径
	// （如 "图片/foo 1.jpg"）。这里解码百分号编码，让数据库查找在任何
	// 链接形式下都能命中。
	if decoded, err := url.PathUnescape(ref); err == nil && decoded != "" {
		ref = decoded
	}

	candidates := make([]string, 0, 2)
	addCandidate := func(candidate string) {
		candidate = normalizeShareVaultPath(candidate)
		if candidate == "" {
			return
		}
		for _, existing := range candidates {
			if existing == candidate {
				return
			}
		}
		candidates = append(candidates, candidate)
	}

	noteDir := normalizeShareVaultPath(path.Dir(strings.ReplaceAll(notePath, "\\", "/")))
	if noteDir == "." {
		noteDir = ""
	}
	if noteDir != "" {
		addCandidate(path.Join(noteDir, ref))
	} else {
		addCandidate(ref)
	}
	if strings.Contains(ref, "/") && !strings.HasPrefix(ref, "./") && !strings.HasPrefix(ref, "../") {
		addCandidate(ref)
	}

	return candidates
}

func normalizeShareVaultPath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		return ""
	}

	cleaned := path.Clean(p)
	if cleaned == "." || cleaned == "/" || strings.HasPrefix(cleaned, "../") {
		return ""
	}
	return strings.TrimPrefix(cleaned, "/")
}

func isLocalSharePath(ref string) bool {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return false
	}

	lowerRef := strings.ToLower(ref)
	switch {
	case strings.HasPrefix(ref, "#"):
		return false
	case strings.HasPrefix(ref, "/"):
		return false
	case strings.HasPrefix(lowerRef, "http://"):
		return false
	case strings.HasPrefix(lowerRef, "https://"):
		return false
	case strings.HasPrefix(lowerRef, "//"):
		return false
	case strings.HasPrefix(lowerRef, "data:"):
		return false
	case strings.HasPrefix(lowerRef, "mailto:"):
		return false
	case strings.HasPrefix(lowerRef, "tel:"):
		return false
	case strings.HasPrefix(lowerRef, "obsidian://"):
		return false
	default:
		return true
	}
}

// GetSharedFile retrieves shared file content
// GetSharedFile 获取分享的文件内容
func (s *shareService) GetSharedFile(ctx context.Context, shareToken string, fileID int64, password string) (content []byte, contentType string, mtime int64, etag string, fileName string, err error) {
	ridStr := strconv.FormatInt(fileID, 10)
	shareEntity, err := s.VerifyShare(ctx, shareToken, ridStr, "file", password)
	if err != nil {
		if cObj, ok := err.(*code.Code); ok {
			return nil, "", 0, "", "", cObj
		}
		return nil, "", 0, "", "", code.ErrorInvalidAuthToken.WithDetails(err.Error())
	}

	// 1. Get resource owner's UID
	// 1. 获取资源所有者的 UID
	ownerUID := shareEntity.UID

	// 2. Confirm path hash (get file metadata from fileRepo)
	// 2. 确认路径哈希 (从 fileRepo 获取文件元数据)
	file, err := s.fileRepo.GetByID(ctx, fileID, ownerUID)
	if err != nil {
		return nil, "", 0, "", "", code.ErrorFileNotFound
	}

	if file.Action == domain.FileActionDelete {
		return nil, "", 0, "", "", code.ErrorFileNotFound
	}

	// Read physical file content
	// 读取物理文件内容
	content, err = os.ReadFile(file.SavePath)
	if err != nil {
		return nil, "", 0, "", "", code.ErrorFileReadFailed.WithDetails(err.Error())
	}

	// Identify file MIME type
	// 识别文件 MIME 类型
	ext := filepath.Ext(file.Path)
	contentType = mime.TypeByExtension(ext)
	if contentType == "" {
		// If extension cannot be identified, perform content sniffing
		// 如果扩展名识别不到, 进行内容嗅探
		contentType = http.DetectContentType(content)
	}

	// Compute etag in real-time using byte-based hash for consistency with binary files
	// 使用基于字节的哈希实时计算 etag，确保与二进制文件一致
	etag = util.EncodeHash32Bytes(content)

	return content, contentType, file.Mtime, etag, file.Path, nil

}

// GetSharedFileInfo retrieves shared file metadata and path for zero-copy download
// GetSharedFileInfo 获取分享文件的元数据和路径，用于零拷贝下载
func (s *shareService) GetSharedFileInfo(ctx context.Context, shareToken string, fileID int64, password string) (savePath string, contentType string, mtime int64, etag string, fileName string, err error) {
	ridStr := strconv.FormatInt(fileID, 10)
	shareEntity, err := s.VerifyShare(ctx, shareToken, ridStr, "file", password)
	if err != nil {
		if cObj, ok := err.(*code.Code); ok {
			return "", "", 0, "", "", cObj
		}
		return "", "", 0, "", "", code.ErrorInvalidAuthToken.WithDetails(err.Error())
	}

	// 1. Get resource owner's UID
	ownerUID := shareEntity.UID

	// 2. Confirm path hash (get file metadata from fileRepo)
	file, err := s.fileRepo.GetByID(ctx, fileID, ownerUID)
	if err != nil {
		return "", "", 0, "", "", code.ErrorFileNotFound
	}

	if file.Action == domain.FileActionDelete {
		return "", "", 0, "", "", code.ErrorFileNotFound
	}

	// Identify file MIME type
	ext := filepath.Ext(file.Path)
	contentType = mime.TypeByExtension(ext)
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	// Use file's content hash as ETag
	etag = file.ContentHash
	if etag == "" {
		etag = file.PathHash
	}

	return file.SavePath, contentType, file.Mtime, etag, filepath.Base(file.Path), nil
}

// Shutdown shuts down the service and flushes remaining data
// Shutdown 关闭服务并同步最后的数据
func (s *shareService) Shutdown(ctx context.Context) error {
	s.ticker.Stop()
	close(s.stopCh)

	// Wait for periodic synchronization goroutine to end (i.e., last flush completed)
	// 等待定时同步协程结束（即最后一次 flush 完成）
	select {
	case <-s.doneCh:
		s.logger.Info("ShareService background flush loop stopped")
		return nil
	case <-ctx.Done():
		s.logger.Warn("ShareService shutdown timeout, some data might not be flushed")
		return ctx.Err()
	}
}

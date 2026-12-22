package service

import (
	"context"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// blogSourceCacheTTL is how long one loaded blog source list may serve later requests.
//
// The list used to be rebuilt on every call, and one page asks for it two or three times: the
// article page reads it for the sidebar tree and again for the site block, the friends page three
// times. Every rebuild re-reads each published note and re-derives its summary, word count and
// tags. A local profile on 2026-12-05 put that at about three quarters of all blog CPU, which is
// why a page the entry cache had not seen took one to three seconds to render. The blog owner
// agreed on 2026-12-04 that blog data may be up to 60 seconds old — the same window the entry
// cache and the browser already apply.
//
// blogSourceCacheTTL 是一份已加载的博客来源清单可以为后续请求服务多久。
//
// 这份清单以前每次调用都重建，而一个页面会向它要两三次：文章页为侧栏目录树读一次、为站点信息再读一次，
// 友链页三次。每次重建都重新读取每一篇已发布笔记，并重新推导它的摘要、字数与标签。
// 2026-12-05 的本地采样显示这占了博客全部 CPU 的约四分之三，也正是入口缓存没见过的页面要渲染一到三秒的原因。
// 站主在 2026-12-04 认可博客数据最多可以旧 60 秒——与入口缓存和浏览器已经采用的时间窗相同。
const blogSourceCacheTTL = 60 * time.Second

// blogSourceEntry is one loaded source list and the moment it was loaded.
// blogSourceEntry 是一份已加载的来源清单及其加载时刻。
type blogSourceEntry struct {
	sources  []*blogHomeSource
	tagCount map[string]int
	loadedAt time.Time
}

// snapshot hands out the entry's data without handing out the entry itself. The slice and the map
// are copied, so a caller that sorts, truncates or appends to what it received can neither change
// what the next request is served nor race with it. The blogHomeSource values are shared: every
// reader treats them as read-only.
//
// snapshot 交出条目的数据，但不交出条目本身。切片与映射都会复制，
// 于是调用方对接收到的结果排序、截断或追加，既改不到下一个请求拿到的内容，也不会与它产生数据竞争。
// blogHomeSource 的值是共享的：每一个读取方都把它们当作只读。
func (e *blogSourceEntry) snapshot() ([]*blogHomeSource, map[string]int) {
	sources := make([]*blogHomeSource, len(e.sources))
	copy(sources, e.sources)
	tagCount := make(map[string]int, len(e.tagCount))
	for k, v := range e.tagCount {
		tagCount[k] = v
	}
	return sources, tagCount
}

// blogSourceCache remembers loadBlogSources' result per user for blogSourceCacheTTL.
//
// The zero value is not usable; take one from newBlogSourceCache. A service built without one
// (every unit test) reads straight through instead.
//
// blogSourceCache 按用户记住 loadBlogSources 的结果，有效期 blogSourceCacheTTL。
//
// 零值不可用；用 newBlogSourceCache 取一个。没有它的服务（所有单元测试）会直接读穿。
type blogSourceCache struct {
	ttl      time.Duration
	now      func() time.Time
	mu       sync.RWMutex
	byUID    map[int64]*blogSourceEntry
	genByUID map[int64]uint64
	group    singleflight.Group
}

func newBlogSourceCache(ttl time.Duration) *blogSourceCache {
	c := &blogSourceCache{
		ttl:      ttl,
		now:      time.Now,
		byUID:    make(map[int64]*blogSourceEntry),
		genByUID: make(map[int64]uint64),
	}
	registerBlogSourceCache(c)
	return c
}

// blogSourceCacheRegistry tracks every source cache the process has built, so a package-level
// invalidation hook can reach them without the service handing out its field.
//
// The set is tiny — one per service instance, and tests build a few — so a plain map is enough.
// Entries are never removed: a cache lives as long as the service that owns it, and a test's
// cache dying with the test is not a leak that matters at this scale.
//
// blogSourceCacheRegistry 记录进程构建过的每一份来源缓存，使包级失效钩子无需服务交出字段
// 就能触达它们。
//
// 这个集合很小——每个服务实例一份，测试再建几个——因此一张普通 map 就够。条目从不移除：
// 缓存与持有它的服务同寿，测试的缓存随测试结束，在这个量级上不算泄漏。
var blogSourceCacheRegistry = struct {
	sync.Mutex
	caches map[*blogSourceCache]struct{}
}{caches: make(map[*blogSourceCache]struct{})}

func registerBlogSourceCache(c *blogSourceCache) {
	if c == nil {
		return
	}
	blogSourceCacheRegistry.Lock()
	blogSourceCacheRegistry.caches[c] = struct{}{}
	blogSourceCacheRegistry.Unlock()
}

// invalidateBlogSourceCaches drops uid's source list from every registered cache.
// invalidateBlogSourceCaches 从每一份已注册缓存中丢弃 uid 的来源清单。
func invalidateBlogSourceCaches(uid int64) {
	blogSourceCacheRegistry.Lock()
	caches := make([]*blogSourceCache, 0, len(blogSourceCacheRegistry.caches))
	for c := range blogSourceCacheRegistry.caches {
		caches = append(caches, c)
	}
	blogSourceCacheRegistry.Unlock()
	for _, c := range caches {
		c.Invalidate(uid)
	}
}

// get returns the source list for uid, calling load when none is fresh enough.
//
// One request loads at a time per user (singleflight); the others wait for its result instead of
// each re-reading every note. The load runs on an uncancellable copy of ctx, because its result is
// shared: the reader who happened to ask first must not take it away from the rest by closing the
// tab. A failed load is not remembered — the next request tries again.
//
// get 返回 uid 的来源清单，没有足够新的就调用 load。
//
// 同一用户的同一时刻只有一个请求在加载（singleflight），其余等它的结果，而不是各自把笔记重读一遍。
// 加载跑在 ctx 的不可取消副本上，因为结果大家共用：不能因为恰好先开口的读者关了标签页，就把它从其他人手里拿走。
// 加载失败不会被记住——下一个请求会再试。
func (c *blogSourceCache) get(ctx context.Context, uid int64, load func(context.Context) ([]*blogHomeSource, map[string]int, error)) ([]*blogHomeSource, map[string]int, error) {
	if e := c.fresh(uid); e != nil {
		sources, tagCount := e.snapshot()
		return sources, tagCount, nil
	}
	v, err, _ := c.group.Do(strconv.FormatInt(uid, 10), func() (any, error) {
		// Whoever held the group just before may have refreshed the entry while this request waited.
		// 刚才持有 group 的那个请求，可能已在本请求等待期间刷新了条目。
		if e := c.fresh(uid); e != nil {
			return e, nil
		}
		c.mu.RLock()
		gen := c.genByUID[uid]
		c.mu.RUnlock()
		sources, tagCount, err := load(context.WithoutCancel(ctx))
		if err != nil {
			return nil, err
		}
		e := &blogSourceEntry{sources: sources, tagCount: tagCount, loadedAt: c.now()}
		c.mu.Lock()
		if c.genByUID[uid] == gen {
			c.byUID[uid] = e
		}
		c.mu.Unlock()
		return e, nil
	})
	if err != nil {
		return nil, nil, err
	}
	sources, tagCount := v.(*blogSourceEntry).snapshot()
	return sources, tagCount, nil
}

// Invalidate drops the cached source list for uid.
//
// The next request reloads it. This is what makes a note write visible immediately instead of
// after the 60-second TTL: the write path calls InvalidateBlogCaches, which reaches every
// registered source cache and removes exactly this user's entry.
//
// Invalidate 丢弃 uid 已缓存的来源清单。
//
// 下一个请求会重新加载它。这正是笔记写入立即可见、而不是等 60 秒 TTL 的原因：写入路径调用
// InvalidateBlogCaches，它触达每一份已注册的来源缓存并只删除这个用户的条目。
func (c *blogSourceCache) Invalidate(uid int64) {
	c.mu.Lock()
	if c.genByUID == nil {
		c.genByUID = make(map[int64]uint64)
	}
	c.genByUID[uid]++
	delete(c.byUID, uid)
	c.mu.Unlock()
}

// fresh returns the entry for uid while it is still within the TTL, else nil.
// fresh 返回 uid 的条目（若仍在有效期内），否则返回 nil。
func (c *blogSourceCache) fresh(uid int64) *blogSourceEntry {
	now := c.now()
	c.mu.RLock()
	e := c.byUID[uid]
	c.mu.RUnlock()
	if e == nil {
		return nil
	}
	if now.Sub(e.loadedAt) >= c.ttl {
		c.mu.Lock()
		if cur := c.byUID[uid]; cur == e {
			delete(c.byUID, uid)
		}
		for id, entry := range c.byUID {
			if now.Sub(entry.loadedAt) >= c.ttl {
				delete(c.byUID, id)
			}
		}
		c.mu.Unlock()
		return nil
	}
	return e
}

// blogSources is the read path every blog page takes to the source list: through the cache where
// one is configured, a plain load where none is.
//
// blogSources 是所有博客页面读取来源清单的入口：配置了缓存就走缓存，没有缓存就是一次普通加载。
func (s *shareService) blogSources(ctx context.Context, uid int64) ([]*blogHomeSource, map[string]int, error) {
	if s.blogSrc == nil {
		return s.loadBlogSources(ctx, uid)
	}
	return s.blogSrc.get(ctx, uid, func(ctx context.Context) ([]*blogHomeSource, map[string]int, error) {
		return s.loadBlogSources(ctx, uid)
	})
}

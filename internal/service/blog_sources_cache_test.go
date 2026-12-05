package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/domain/mocks"
	"github.com/stretchr/testify/mock"
	"go.uber.org/zap"
)

// countingLoad hands out a list stamped with its call number, so a test can tell which load a
// result came from, and counts how often it ran.
//
// countingLoad 交出一份盖着调用序号的清单，测试因此能分辨结果来自哪一次加载；它同时统计自己被调用的次数。
func countingLoad(loads *int32) func(context.Context) ([]*blogHomeSource, map[string]int, error) {
	return func(context.Context) ([]*blogHomeSource, map[string]int, error) {
		n := atomic.AddInt32(loads, 1)
		return []*blogHomeSource{{Title: "note-" + itoa(int64(n))}}, map[string]int{"tag": int(n)}, nil
	}
}

// TestBlogSourceCacheReusesWithinTTL: every call inside the TTL is answered from the first load;
// the first call after it loads again.
//
// TestBlogSourceCacheReusesWithinTTL：有效期内的每次调用都由第一次加载作答；期满后的第一次调用重新加载。
func TestBlogSourceCacheReusesWithinTTL(t *testing.T) {
	c := newBlogSourceCache(time.Minute)
	clock := time.Unix(1_700_000_000, 0)
	c.now = func() time.Time { return clock }
	var loads int32

	for i := 0; i < 3; i++ {
		sources, _, err := c.get(context.Background(), 7, countingLoad(&loads))
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		if len(sources) != 1 || sources[0].Title != "note-1" {
			t.Fatalf("call %d: want the first load's list, got %+v", i, sources)
		}
	}
	if loads != 1 {
		t.Fatalf("three calls inside the TTL made %d loads, want 1", loads)
	}

	clock = clock.Add(59 * time.Second)
	if _, _, err := c.get(context.Background(), 7, countingLoad(&loads)); err != nil {
		t.Fatalf("one second before expiry: %v", err)
	}
	if loads != 1 {
		t.Fatalf("a call one second before expiry made %d loads, want still 1", loads)
	}

	clock = clock.Add(2 * time.Second)
	sources, _, err := c.get(context.Background(), 7, countingLoad(&loads))
	if err != nil {
		t.Fatalf("after expiry: %v", err)
	}
	if loads != 2 || len(sources) != 1 || sources[0].Title != "note-2" {
		t.Fatalf("after expiry: want a second load, got loads=%d sources=%+v", loads, sources)
	}
}

// TestBlogSourceCacheKeepsUsersApart: the code is multi-user, so one user's notes must never be
// served to another.
//
// TestBlogSourceCacheKeepsUsersApart：代码是多用户的，一个用户的笔记绝不能发给另一个用户。
func TestBlogSourceCacheKeepsUsersApart(t *testing.T) {
	c := newBlogSourceCache(time.Minute)
	var loads int32

	first, _, err := c.get(context.Background(), 1, countingLoad(&loads))
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := c.get(context.Background(), 2, countingLoad(&loads))
	if err != nil {
		t.Fatal(err)
	}
	if loads != 2 || first[0].Title != "note-1" || second[0].Title != "note-2" {
		t.Fatalf("want one load per user, got loads=%d first=%+v second=%+v", loads, first, second)
	}
}

// TestBlogSourceCacheHandsOutCopies: the entry's slice and map belong to the cache. A caller that
// edits what it was handed must not change what the next caller receives.
//
// TestBlogSourceCacheHandsOutCopies：条目的切片与映射属于缓存。调用方改了自己拿到的东西，
// 不能改变下一个调用方拿到的内容。
func TestBlogSourceCacheHandsOutCopies(t *testing.T) {
	c := newBlogSourceCache(time.Minute)
	var loads int32

	sources, tagCount, err := c.get(context.Background(), 7, countingLoad(&loads))
	if err != nil {
		t.Fatal(err)
	}
	sources[0] = nil
	sources = append(sources, nil)
	tagCount["tag"] = 99
	tagCount["extra"] = 1

	again, tags, err := c.get(context.Background(), 7, countingLoad(&loads))
	if err != nil {
		t.Fatal(err)
	}
	if loads != 1 || len(again) != 1 || again[0] == nil || again[0].Title != "note-1" {
		t.Fatalf("the caller's edits reached the cache: loads=%d again=%+v", loads, again)
	}
	if len(tags) != 1 || tags["tag"] != 1 {
		t.Fatalf("the caller's edits reached the cache: tags=%v", tags)
	}
}

// TestBlogSourceCacheLoadsOnceUnderConcurrency: when a page's several readers arrive while the
// entry is missing or expired, exactly one of them reads the notes; the rest wait for its result.
// Without this, the first request after every expiry would turn into one full load per reader.
//
// TestBlogSourceCacheLoadsOnceUnderConcurrency：条目缺失或过期时同时到达的多个读者，只有一个去读笔记，
// 其余等它的结果。没有这一点，每次过期后的第一个请求都会变成「每个读者各做一次完整加载」。
func TestBlogSourceCacheLoadsOnceUnderConcurrency(t *testing.T) {
	const readers = 32

	c := newBlogSourceCache(time.Minute)
	var loads int32
	release := make(chan struct{})
	load := func(context.Context) ([]*blogHomeSource, map[string]int, error) {
		if atomic.AddInt32(&loads, 1) == 1 {
			// Hold the first load open until every reader is waiting on it.
			// 把第一次加载按住，直到所有读者都在等它。
			<-release
		}
		return []*blogHomeSource{{Title: "once"}}, nil, nil
	}

	var started, finished sync.WaitGroup
	started.Add(readers)
	finished.Add(readers)
	for i := 0; i < readers; i++ {
		go func() {
			defer finished.Done()
			started.Done()
			sources, _, err := c.get(context.Background(), 7, load)
			if err != nil || len(sources) != 1 {
				t.Errorf("reader: err=%v sources=%+v", err, sources)
			}
		}()
	}

	started.Wait()
	time.Sleep(100 * time.Millisecond)
	close(release)
	finished.Wait()

	if loads != 1 {
		t.Fatalf("%d concurrent readers made %d loads, want 1", readers, loads)
	}
}

// TestBlogSourceCacheDoesNotRememberFailures: a failed load must not be cached, or one bad moment
// would blank the blog for a whole TTL.
//
// TestBlogSourceCacheDoesNotRememberFailures：加载失败不能被记住，否则一次坏瞬间就会让博客空上整个有效期。
func TestBlogSourceCacheDoesNotRememberFailures(t *testing.T) {
	c := newBlogSourceCache(time.Minute)
	_, _, err := c.get(context.Background(), 7, func(context.Context) ([]*blogHomeSource, map[string]int, error) {
		return nil, nil, errors.New("disk hiccup")
	})
	if err == nil {
		t.Fatal("want the load's error, got nil")
	}

	var loads int32
	sources, _, err := c.get(context.Background(), 7, countingLoad(&loads))
	if err != nil || loads != 1 || len(sources) != 1 {
		t.Fatalf("the failure was remembered: err=%v loads=%d sources=%+v", err, loads, sources)
	}
}

// TestBlogSourceCacheOutlivesCancelledCaller: the result is shared, so the load must not inherit
// the cancellation of whichever reader happened to ask first.
//
// TestBlogSourceCacheOutlivesCancelledCaller：结果是共用的，所以加载不能继承恰好先开口的那个读者的取消。
func TestBlogSourceCacheOutlivesCancelledCaller(t *testing.T) {
	c := newBlogSourceCache(time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	sources, _, err := c.get(ctx, 7, func(loadCtx context.Context) ([]*blogHomeSource, map[string]int, error) {
		if err := loadCtx.Err(); err != nil {
			return nil, nil, err
		}
		return []*blogHomeSource{{Title: "kept"}}, nil, nil
	})
	if err != nil || len(sources) != 1 || sources[0].Title != "kept" {
		t.Fatalf("the load followed the caller's cancellation: err=%v sources=%+v", err, sources)
	}
}

// TestBlogSourcesReadsThroughWithoutCache: a service built without a cache must not remember
// anything between calls — that is what keeps the unit tests honest.
//
// TestBlogSourcesReadsThroughWithoutCache：没有缓存的服务不得在调用之间记住任何东西——单元测试的正直全靠这一点。
func TestBlogSourcesReadsThroughWithoutCache(t *testing.T) {
	repo := new(mocks.MockUserShareRepository)
	repo.On("ListByUID", mock.Anything, int64(7), "created_at", "desc", 0, blogMaxShares).
		Return(nil, errors.New("boom"))
	s := &shareService{repo: repo}

	for i := 0; i < 2; i++ {
		if _, _, err := s.blogSources(context.Background(), 7); err == nil {
			t.Fatal("want the repository's error, got nil")
		}
	}
	repo.AssertNumberOfCalls(t, "ListByUID", 2)
}

// TestNewShareServiceCachesBlogSources: the production constructor turns the cache on with the
// TTL the blog owner agreed to.
//
// TestNewShareServiceCachesBlogSources：生产环境的构造函数会按站主认可的有效期打开缓存。
func TestNewShareServiceCachesBlogSources(t *testing.T) {
	svc := NewShareService(nil, nil, nil, nil, nil, nil, nil, zap.NewNop(), nil)
	s, ok := svc.(*shareService)
	if !ok {
		t.Fatalf("want *shareService, got %T", svc)
	}
	if s.blogSrc == nil || s.blogSrc.ttl != blogSourceCacheTTL {
		t.Fatalf("want a %s cache, got %+v", blogSourceCacheTTL, s.blogSrc)
	}
	if blogSourceCacheTTL != 60*time.Second {
		t.Fatalf("the agreed freshness window is 60s, the code says %s", blogSourceCacheTTL)
	}
}

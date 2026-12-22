package safe_close

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// TestSafeClose_PhaseBarrierOrder pins the two-phase shutdown contract: the phase-2 goroutine
// must not start releasing anything before every phase-1 (HTTP) goroutine has returned.
//
// The failure this guards against is the one that made shutdowns noisy: the app container closed
// the write queue while a request was still draining, so the last writes of the process failed
// with "writer is closed". A phase-2 worker that merely runs concurrently would still pass a
// "did it run" test, so the assertion is on the order of the recorded events.
//
// TestSafeClose_PhaseBarrierOrder 钉住两阶段停机契约：阶段二的协程必须在每个阶段一（HTTP）协程
// 返回之后才允许开始释放东西。
//
// 它防的正是让停机变吵的那个故障：请求还在排空时应用容器就关掉了写队列，于是进程最后几次写入
// 以「writer is closed」失败。仅仅并发执行的阶段二也能通过「它跑过没有」的测试，因此断言落在
// 事件顺序上。
func TestSafeClose_PhaseBarrierOrder(t *testing.T) {
	sc := NewSafeClose()

	var mu sync.Mutex
	var events []string
	record := func(e string) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	}

	// Two HTTP servers, drained at different speeds: the barrier has to wait for both.
	sc.AttachHTTP(func(done func(), closeSignal <-chan struct{}) {
		defer done()
		<-closeSignal
		time.Sleep(40 * time.Millisecond)
		record("http-slow")
	})
	sc.AttachHTTP(func(done func(), closeSignal <-chan struct{}) {
		defer done()
		<-closeSignal
		time.Sleep(5 * time.Millisecond)
		record("http-fast")
	})

	// Phase 2: only reachable through the barrier.
	sc.Attach(func(done func(), closeSignal <-chan struct{}) {
		defer done()
		if err := sc.WaitHTTPDrained(); err != nil {
			t.Errorf("WaitHTTPDrained: %v", err)
		}
		record("app")
	})

	time.Sleep(10 * time.Millisecond)
	sc.SendCloseSignal(nil)
	assert.NoError(t, sc.WaitClosed())

	mu.Lock()
	defer mu.Unlock()
	if len(events) != 3 {
		t.Fatalf("events = %v, want three recorded phases", events)
	}
	assert.Equal(t, "app", events[len(events)-1], "phase 2 must run after both HTTP servers drained")
}

// TestSafeClose_DrainSignalFiresOnce covers the signal background workers listen on: it must be
// closed exactly once, by BeginDrain, and never by a plain close signal (a worker that stops
// pulling work the moment a signal is requested is fine, but the contract has to be explicit so
// the second call does not panic).
//
// TestSafeClose_DrainSignalFiresOnce 覆盖后台协程监听的那个信号：它必须由 BeginDrain 恰好关闭
// 一次，且不会被单纯的 close 信号触发（第二个调用不得 panic）。
func TestSafeClose_DrainSignalFiresOnce(t *testing.T) {
	sc := NewSafeClose()

	select {
	case <-sc.DrainSignal():
		t.Fatal("drain signal closed before BeginDrain")
	case <-time.After(10 * time.Millisecond):
	}

	sc.BeginDrain()
	sc.BeginDrain()
	sc.BeginDrain()

	select {
	case <-sc.DrainSignal():
	case <-time.After(time.Second):
		t.Fatal("drain signal did not close")
	}

	// A closed SafeClose that never began a drain still has an open drain channel: the two
	// signals mean different things, and conflating them would stop the bulk worker on startup
	// failures that never reached the HTTP phase.
	// 从未开始排空的 SafeClose 其排水通道仍是打开的：两个信号含义不同，混为一谈会让批量协程在
	// 尚未进入 HTTP 阶段的启动失败里就停下。
	other := NewSafeClose()
	other.SendCloseSignal(nil)
	select {
	case <-other.DrainSignal():
		t.Fatal("drain signal must not be driven by SendCloseSignal")
	default:
	}
}

// TestSafeClose_AttachHTTPAfterClose mirrors the existing Attach guarantee for the phase-1
// variant: nothing starts once the close signal has been sent.
//
// TestSafeClose_AttachHTTPAfterClose 是阶段一变体上的同一条保证：关闭信号发出后不再启动任何东西。
func TestSafeClose_AttachHTTPAfterClose(t *testing.T) {
	sc := NewSafeClose()
	sc.SendCloseSignal(nil)

	ran := make(chan struct{}, 1)
	sc.AttachHTTP(func(done func(), closeSignal <-chan struct{}) {
		defer done()
		ran <- struct{}{}
	})

	time.Sleep(10 * time.Millisecond)
	select {
	case <-ran:
		t.Fatal("AttachHTTP ran after close")
	default:
	}
	assert.NoError(t, sc.WaitHTTPDrained())
}

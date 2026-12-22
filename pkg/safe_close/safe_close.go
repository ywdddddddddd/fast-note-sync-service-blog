/*
 * Copyright (C) 2020-2022, IrineSistiana
 *
 * This file is part of mosdns.
 *
 * mosdns is free software: you can redistribute it and/or modify
 * it under the terms of the GNU General Public License as published by
 * the Free Software Foundation, either version 3 of the License, or
 * (at your option) any later version.
 *
 * mosdns is distributed in the hope that it will be useful,
 * but WITHOUT ANY WARRANTY; without even the implied warranty of
 * MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
 * GNU General Public License for more details.
 *
 * You should have received a copy of the GNU General Public License
 * along with this program.  If not, see <https://www.gnu.org/licenses/>.
 */

package safe_close

import "sync"

// SafeClose can achieve safe close where WaitClosed returns only after
// all sub goroutines exited.
//
//  1. Main service goroutine starts and wait on ReceiveCloseSignal.
//  2. Any service's sub goroutine should be started by Attach and wait on ReceiveCloseSignal.
//  3. If any fatal err occurs, any service goroutine can call SendCloseSignal to close the service.
//  4. Any third party caller can call SendCloseSignal to close the service.
//
// Shutdown happens in two phases, and the split is the whole point of this type now.
//
// Phase 1 is the HTTP surface: every server stops accepting, in-flight requests are allowed to
// finish, and their handlers are the ones that still write to the database, the audio manifest
// and the caches. Phase 2 is everything behind them — the app container, the write queue, the
// database handles.
//
// Running both phases concurrently (the old shape) closed the write queue while a request was
// still draining, so the last writes of a shutdown became "writer is closed" errors. AttachHTTP
// registers a phase-1 goroutine; Attach registers a phase-2 one; WaitHTTPDrained is the barrier
// phase 2 waits on.
//
// 停机分两个阶段，这个类型现在的全部意义就在这条分界上。
//
// 阶段一是 HTTP 面：所有服务器停止接收新连接、放行在途请求，而这些请求的处理器正是还在写数据库、
// 写音频清单与缓存的那批人。阶段二才是它们身后的东西——应用容器、写队列、数据库句柄。
//
// 两阶段并发执行（旧形态）会在请求还在排空时关掉写队列，于是停机前的最后几次写入变成
// 「writer is closed」错误。AttachHTTP 注册阶段一，Attach 注册阶段二，WaitHTTPDrained 是
// 阶段二要等的屏障。
type SafeClose struct {
	m           sync.Mutex
	wg          sync.WaitGroup
	httpWg      sync.WaitGroup
	closeSignal chan struct{}
	closeErr    error
	// drainSignal is closed when phase 1 begins. Background workers that are not HTTP servers
	// (SSE fan-out, the bulk audio queue) listen on it so they stop pulling work at the first
	// moment the process has decided to die, instead of after the app container starts closing
	// the resources they use.
	//
	// drainSignal 在阶段一开始时关闭。非 HTTP 的后台协程（SSE 广播、批量音频队列）监听它，
	// 以便在进程决定退出的第一刻就停止取任务，而不是等应用容器开始关闭它们要用的资源之后。
	drainSignal chan struct{}
	drainOnce   sync.Once
}

func NewSafeClose() *SafeClose {
	return &SafeClose{
		closeSignal: make(chan struct{}),
		drainSignal: make(chan struct{}),
	}
}

// WaitClosed waits until all SendCloseSignal is called and all
// attached funcs in SafeClose are done.
func (s *SafeClose) WaitClosed() error {
	<-s.closeSignal
	// HTTP goroutines are waited for here too: they are part of the shutdown, and leaving them
	// out would let the process exit while a handler is still writing.
	//
	// HTTP 协程也在这里等：它们属于停机的一部分，漏掉它们会让进程在处理器还在写的时候退出。
	s.httpWg.Wait()
	s.wg.Wait()
	return s.closeErr
}

// AttachHTTP adds a phase-1 goroutine: an HTTP server that must finish draining before the
// phase-2 goroutines (Attach) are allowed to release anything.
// AttachHTTP 加入阶段一协程：必须排空完成，阶段二（Attach）才允许释放任何东西。
func (s *SafeClose) AttachHTTP(f func(done func(), closeSignal <-chan struct{})) {
	s.attach(&s.httpWg, f)
}

// WaitHTTPDrained is the phase-2 barrier: it blocks until the close signal has been sent and
// every AttachHTTP goroutine returned.
//
// It is safe to call from any goroutine and returns the same close error as WaitClosed.
//
// WaitHTTPDrained 是阶段二的屏障：等到关闭信号发出、且每个 AttachHTTP 协程都已返回。
// 任何协程都可以调用，返回与 WaitClosed 相同的关闭错误。
func (s *SafeClose) WaitHTTPDrained() error {
	<-s.closeSignal
	s.httpWg.Wait()
	return s.closeErr
}

// BeginDrain closes the drain signal exactly once. HTTP servers call it from
// RegisterOnShutdown, so it fires as soon as the first Shutdown begins.
//
// BeginDrain 只关闭一次排水信号。HTTP 服务器从 RegisterOnShutdown 里调用它，因此第一次
// Shutdown 开始的瞬间它就会触发。
func (s *SafeClose) BeginDrain() {
	s.drainOnce.Do(func() { close(s.drainSignal) })
}

// DrainSignal is closed when phase 1 begins. Background workers select on it.
// DrainSignal 在阶段一开始时关闭，后台协程对它做 select。
func (s *SafeClose) DrainSignal() <-chan struct{} {
	return s.drainSignal
}

// SendCloseSignal sends a close signal. Unblock WaitClosed.
// The given error will be read by WaitClosed.
// Once SendCloseSignal is called, following calls are noop.
func (s *SafeClose) SendCloseSignal(err error) {
	s.m.Lock()
	select {
	case <-s.closeSignal:
	default:
		s.closeErr = err
		close(s.closeSignal)
	}
	s.m.Unlock()
}

func (s *SafeClose) ReceiveCloseSignal() <-chan struct{} {
	return s.closeSignal
}

// Attach add this goroutine to s.wg WaitClosed.
// f must receive closeSignal and call done when it is done.
// If s was closed, f will not run.
func (s *SafeClose) Attach(f func(done func(), closeSignal <-chan struct{})) {
	s.attach(&s.wg, f)
}

// attach is the one implementation behind Attach and AttachHTTP: both add to a WaitGroup and
// refuse to start once the close signal has been sent.
//
// attach 是 Attach 与 AttachHTTP 背后唯一的实现：两者都往 WaitGroup 里加一，并且在关闭信号
// 发出后拒绝启动。
func (s *SafeClose) attach(wg *sync.WaitGroup, f func(done func(), closeSignal <-chan struct{})) {
	s.m.Lock()
	select {
	case <-s.closeSignal:
	default:
		wg.Add(1)
		go func() {
			f(wg.Done, s.closeSignal)
		}()
	}
	s.m.Unlock()
}

package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// tl2312（面②，报告 §5.2）：冷读共用在途 + 读侧近期访问证据。
//
// 共用在途：同一路径+同一归一化形状的冷读并发到达时，后到者加入先到者的在途
// 读而不是再起一次底层读——「同一身份同一页同时两次底层读」破坏即红的正体。
// 结果按值发布，各消费方共享只读（与 warm page 缓存同一契约：只许序列化/读，
// 不许改写）；前端与 idle 预取、悬停预取由此天然共用同一次在途读取。
//
// 访问证据：coldHistorySlice 每次真实到达（warm 命中、在途加入、冷读）记一次
// 会话路径时间戳（纯内存，进程重启即清——不新增持久化索引，硬边界 DP-0032）。
// idle 预取轮据此「按近期实际访问排序」，无证据候选跳过（没有明确候选就不做
// 推测读取）。

// historyColdReadKey 是在途合并键：验证后的会话路径 + 归一化请求（可比较
// 结构体，与 warm page 缓存同款 == 判等）。
type historyColdReadKey struct {
	path string
	req  HistorySliceRequest
}

// historyColdReadCall 是一次在途冷读的发布面：先到者 publish（恰好一次），
// 加入者等 done 后读 slice/err——close(done) 提供 happens-before，无需锁。
type historyColdReadCall struct {
	done  chan struct{}
	slice HistorySlice
	err   error
}

func (c *historyColdReadCall) publish(slice HistorySlice, err error) {
	c.slice = slice
	c.err = err
	close(c.done)
}

func (c *historyColdReadCall) snapshot() (HistorySlice, error) {
	return c.slice, c.err
}

var (
	historyColdReadMu sync.Mutex
	historyColdReads  = map[historyColdReadKey]*historyColdReadCall{}

	historyAccessMu sync.Mutex
	historyAccessAt = map[string]time.Time{}
)

// noteHistoryColdAccess 记录一次读侧真实到达（最近访问证据，单调覆盖）。
func noteHistoryColdAccess(sessionPath string) {
	key := filepath.Clean(strings.TrimSpace(sessionPath))
	if key == "" || key == "." {
		return
	}
	historyAccessMu.Lock()
	historyAccessAt[key] = time.Now()
	historyAccessMu.Unlock()
}

// historyRecentAccessFor 返回该会话最近一次读侧到达时间；无证据返回 false。
func historyRecentAccessFor(sessionPath string) (time.Time, bool) {
	historyAccessMu.Lock()
	defer historyAccessMu.Unlock()
	at, ok := historyAccessAt[filepath.Clean(strings.TrimSpace(sessionPath))]
	return at, ok
}

// resetHistoryColdReadShare 清空在途表与访问证据；测试用。
func resetHistoryColdReadShare() {
	historyColdReadMu.Lock()
	historyColdReads = map[historyColdReadKey]*historyColdReadCall{}
	historyColdReadMu.Unlock()
	historyAccessMu.Lock()
	historyAccessAt = map[string]time.Time{}
	historyAccessMu.Unlock()
}

// historyColdReadRemove 摘除登记（只摘自己仍是登记者的条目）。
func historyColdReadRemove(key historyColdReadKey, call *historyColdReadCall) {
	historyColdReadMu.Lock()
	if historyColdReads[key] == call {
		delete(historyColdReads, key)
	}
	historyColdReadMu.Unlock()
}

// coldHistorySliceShared 是 coldHistorySlice 的共用在途入口：warm 命中短路 →
// 在途加入 → 先到者冷读。read 闭包由调用方注入（binds_history 传
// coldHistorySliceRead），测试用计数闭包直连。
//
// 先到者的 defer 保证：无论正常返回还是 panic，结果都发布（panic 先包装为
// 错误发布再原样上抛）、登记都摘除——加入者永不挂在丢失的发布上。
func (a *App) coldHistorySliceShared(
	sessionPath string,
	req HistorySliceRequest,
	tr *historySliceTrace,
	read func() (HistorySlice, error),
) (slice HistorySlice, err error) {
	if slice, ok := lookupHistoryWarmPage(sessionPath, req); ok {
		noteHistoryColdAccess(sessionPath)
		tr.markSource("warm")
		// 切片按值拷出，改 Source 不影响缓存内的共享条目。
		slice.Source = "warm"
		return slice, nil
	}
	key := historyColdReadKey{path: filepath.Clean(sessionPath), req: normalizeHistorySliceRequest(req)}
	historyColdReadMu.Lock()
	if existing, ok := historyColdReads[key]; ok {
		historyColdReadMu.Unlock()
		// 加入者：等发布，拿同一结果。来源标记 cold-join（与 warm 命中可分）。
		<-existing.done
		s, e := existing.snapshot()
		noteHistoryColdAccess(sessionPath)
		tr.markSource("cold-join")
		// slice 是结构体值拷贝：改标量 Source 不影响共享条目与其他消费方
		// （与 warm 命中同一手法；嵌套切片按只读契约不改写）。
		s.Source = "cold-join"
		return s, e
	}
	call := &historyColdReadCall{done: make(chan struct{})}
	historyColdReads[key] = call
	historyColdReadMu.Unlock()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("history cold read aborted: %v", r)
			call.publish(slice, err)
			historyColdReadRemove(key, call)
			panic(r)
		}
		call.publish(slice, err)
		historyColdReadRemove(key, call)
	}()
	slice, err = read()
	noteHistoryColdAccess(sessionPath)
	if err == nil {
		storeHistoryWarmPage(sessionPath, req, slice)
	}
	return slice, err
}

package agent

// tl2672 Session 级 per-message shape 表：表戳 (count, version, rewrite)
// 对齐当前 transcript 且无 suspect 才可用；append 漏斗写入时喂增量，失配则
// 整表重建。表是纯缓存——任何怀疑都 fail-open 全量真算（对齐任务 923 契约）。

import (
	"sync"
	"sync/atomic"

	"reasonix/internal/provider"
)

// shapeTableState 是 Session 上的表宿主（复合状态：atomic 指针不进
// struct-state 计数）。
type shapeTableState struct {
	table atomic.Pointer[shapeTable]
}

// shapeTable 按 canonical 消息 ID 索引 per-message wire shape 统计。
type shapeTable struct {
	mu      sync.RWMutex
	byID    map[string]msgShapeParts
	count   int
	version uint64
	rewrite int
	// suspectArgsCount：表不可用计数——suspect 参数条目与重复/冲突 ID 都计
	// 入，非零时读侧不用表（fail-open 全量）。
	suspectArgsCount int
}

func (t *shapeTable) lookup(id string) (msgShapeParts, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	p, ok := t.byID[id]
	return p, ok
}

func (t *shapeTable) alignedLocked(count int, version uint64, rewrite int) bool {
	return t.count == count && t.version == version && t.rewrite == rewrite
}

// shapeTablePutEntry 入表一条消息的统计：无 ID 消息不入表（读侧按 ID 查，
// 无 ID 永远 miss 现算）；重复 ID 删除已有条目并计入不可用——读侧绝不
// 可能查到属于另一条消息的统计。返回该条是否带 suspect 参数。
func shapeTablePutEntry(t *shapeTable, m provider.Message, part msgShapeParts) bool {
	if m.ID == "" {
		return part.suspectArgs
	}
	if _, dup := t.byID[m.ID]; dup {
		// Duplicate ID across distinct messages: the table can no longer
		// answer per-ID lookups for that key — drop the entry and mark the
		// whole table unusable (the next rebuild re-decides with full info).
		delete(t.byID, m.ID)
		t.suspectArgsCount++
		return part.suspectArgs
	}
	t.byID[m.ID] = part
	return part.suspectArgs
}

// feedShapeAppendLocked 是 append 漏斗的 shape 喂入口：s.mu 下、append 与
// version bump 之后调用（与 feedDigestAppendLocked 同位）。表与 pre-append
// 状态不对齐时置 nil（下次读重建），绝不延伸描述旧 transcript 的表。
func (s *Session) feedShapeAppendLocked(appended []provider.Message, preCount int, preVersion uint64, preRewrite int) {
	t := s.shapeState.table.Load()
	if t == nil {
		return
	}
	t.mu.RLock()
	aligned := t.alignedLocked(preCount, preVersion, preRewrite)
	t.mu.RUnlock()
	if !aligned {
		s.shapeState.table.Store(nil)
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	// 双重检查：拿到写锁前表可能已被并发重建/失效。
	if !t.alignedLocked(preCount, preVersion, preRewrite) {
		return
	}
	for _, m := range appended {
		if shapeTablePutEntry(t, m, msgShapePartsOf(m)) {
			t.suspectArgsCount++
		}
	}
	t.count = len(s.Messages)
	t.version = s.version
	t.rewrite = s.rewriteVersion
}

// rebuildShapeTable 全量重建 per-message shape 表（O(n)，每条跑一次 per-msg
// 统计管道——写入侧该付的统计成本，在重建时刻一次性付清）。
func (s *Session) rebuildShapeTable(msgs []provider.Message, version uint64, rewrite int) *shapeTable {
	t := &shapeTable{byID: make(map[string]msgShapeParts, len(msgs))}
	for _, m := range msgs {
		if shapeTablePutEntry(t, m, msgShapePartsOf(m)) {
			t.suspectArgsCount++
		}
	}
	t.count = len(msgs)
	t.version = version
	t.rewrite = rewrite
	if t.suspectArgsCount == 0 {
		// 播种前校验快照仍描述当前 transcript；并发移动则放弃（下次读重建）。
		s.mu.RLock()
		still := s.version == version && s.rewriteVersion == rewrite && len(s.Messages) == len(msgs)
		s.mu.RUnlock()
		if still {
			s.shapeState.table.Store(t)
		}
	}
	return t
}

// invalidateShapeTable 置空表——供读侧发现 changed（normalize 视图级变换）
// 后调用，下一个读数周期重建。
func (s *Session) invalidateShapeTable() {
	s.shapeState.table.Store(nil)
}

// shapeTableAvailable 报告当前是否存在一张对齐且无 suspect 的表（供测试与
// 读侧快速判定）。
func (s *Session) shapeTableAvailable(msgs []provider.Message, version uint64, rewrite int) bool {
	t := s.shapeState.table.Load()
	if t == nil {
		return false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.alignedLocked(len(msgs), version, rewrite) && t.suspectArgsCount == 0
}

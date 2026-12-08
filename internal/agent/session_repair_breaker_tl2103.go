package agent

import (
	"crypto/sha256"
	"log/slog"
	"sync"
)

// tl2103 repair-on-load 熔断（不收敛形态的过程内断路器）。
//
// 现场（2026-12-08 12:42–12:45 desktop.log.1）：同一会话文件 3 分钟内被
// "transcript repaired on load" 重修 222 次（1499→1500 同值循环），每次修复
// 重置 normalizedDirty → repairPending 禁掉 no-op/appendOnly 保存 → 每次
// save 退化为全量重写并内嵌一次全量 load，同一保存路径锁上 load/save 互相
// 排队（wait_ms 1007~1621）→ 前端 hydrate 饿死，UI「加载中…」卡死 3 分钟。
//
// 根修复（migrate 跳过 origin=host，preview.go）消除了已知不收敛源；本熔断
// 防「下一条同族规则」：任何 repair 规则在 append-only 活体上天然面临同一
// 结构性风险——修复只进内存视图，append 不改写历史，损坏每次 load 重现。
//
// 语义：同一 (路径, 修复前摘要, 修复前后条数) 签名的修复，进程内第一次照常
// INFO 打点；重复出现不再逐次 INFO（日志风暴静默），计数；达到阈值记一条
// WARN（一次性，防 WARN 风暴）指出不收敛形态与归因线索。修复本身照常执行，
// 不跳过——修复产物（如中断轮占位结果）是 provider 重放的正确性前提，跳过
// 会改变 provider 可见字节（失败模式总纲④：日志静默≠修复，熔断只静日志并
// 报警，不改变行为）。
//
// 阈值依据：同一损坏进程内正常至多修复 1 次（load→下一次 Save 落盘收敛）；
// 2 次可能是并发读入口（hydrate 与 sidebar 同进程双读）；≥3 次同值修复 =
// 损坏明确未持久化 = 不收敛形态（现场形态为 222 次/3 分钟，阈值 3 在首次
// WARN 后即截断风暴，同时给并发双读留出正常余量）。

const (
	// sessionRepairBreakerThreshold is the repeat count at which one
	// non-convergence WARN fires. See the threshold rationale above.
	sessionRepairBreakerThreshold = 3
	// sessionRepairBreakerSignatureCap bounds the per-path signature table.
	// A converging session produces exactly one signature; a table growing
	// past this cap means the memo itself is being fed distinct damages per
	// load, which is its own anomaly — drop the table and start over rather
	// than growing memory on a hot path.
	sessionRepairBreakerSignatureCap = 32
	// sessionRepairBreakerPathCap bounds the number of tracked paths. Sessions
	// touched per process are bounded by the tab/sidebar working set; entries
	// are ~100 bytes so the cap is a memory guard, not a functional limit.
	sessionRepairBreakerPathCap = 256
)

// sessionRepairSignature identifies one distinct load-time damage: the
// pre-repair transcript digest plus the repair's shape (pre/post message
// counts). Same file + same damage → same signature; a genuinely new damage
// (new append re-introducing a different break) yields a new signature and
// repairs/logs normally.
type sessionRepairSignature = string

func makeSessionRepairSignature(path string, preDigest [sha256.Size]byte, preCount, postCount int) sessionRepairSignature {
	return canonicalSessionSavePath(path) + "\x00" + digestString(preDigest) + "\x00" +
		itoaCompat(preCount) + "→" + itoaCompat(postCount)
}

// itoaCompat avoids importing strconv at two call sites for tiny ints.
func itoaCompat(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// sessionRepairBreakerEntry tracks one path's observed repair signatures.
type sessionRepairBreakerEntry struct {
	mu         sync.Mutex
	signatures map[sessionRepairSignature]int // signature → repeat count (1 = first sighting)
}

func newSessionRepairBreakerEntry() *sessionRepairBreakerEntry {
	return &sessionRepairBreakerEntry{signatures: map[sessionRepairSignature]int{}}
}

// sessionRepairBreaker is the per-process memo. Paths and signatures are both
// capped; overflow drops the whole table (fail back to today's per-load
// logging, never to skipped repairs).
var sessionRepairBreaker = struct {
	sync.Mutex
	paths map[string]*sessionRepairBreakerEntry
}{paths: map[string]*sessionRepairBreakerEntry{}}

// noteSessionRepairOnLoad records one load-time repair occurrence. It returns
// true when the caller should log the repair (first sighting of the
// signature), false when the signature is a known repeat (log suppressed).
// The one-shot non-convergence WARN is emitted here at the threshold.
func noteSessionRepairOnLoad(path string, preDigest [sha256.Size]byte, preCount, postCount int) bool {
	sig := makeSessionRepairSignature(path, preDigest, preCount, postCount)
	key := canonicalSessionSavePath(path)
	sessionRepairBreaker.Lock()
	entry, ok := sessionRepairBreaker.paths[key]
	if !ok {
		if len(sessionRepairBreaker.paths) >= sessionRepairBreakerPathCap {
			// Memory guard overflow: reset the table (behaviour degrades to
			// per-load logging, which is the pre-tl2103 status quo).
			sessionRepairBreaker.paths = map[string]*sessionRepairBreakerEntry{}
		}
		entry = newSessionRepairBreakerEntry()
		sessionRepairBreaker.paths[key] = entry
	}
	sessionRepairBreaker.Unlock()

	entry.mu.Lock()
	defer entry.mu.Unlock()
	if len(entry.signatures) >= sessionRepairBreakerSignatureCap {
		entry.signatures = map[sessionRepairSignature]int{}
	}
	count := entry.signatures[sig] + 1
	entry.signatures[sig] = count
	if count == 1 {
		return true
	}
	if count == sessionRepairBreakerThreshold {
		slog.Warn("session: repair-on-load repeats for the same damage; non-convergence guard tripped (tl2103)",
			"path", canonicalSessionSavePath(path),
			"pre_repair_msgs", preCount,
			"post_repair_msgs", postCount,
			"repeat_count", count,
			"note", "the repair result is not persisting (append-only log keeps the damage); the repair still runs, only the per-load log is suppressed")
	}
	return false
}

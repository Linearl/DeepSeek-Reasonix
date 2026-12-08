package agent

import (
	"crypto/sha256"
	"log/slog"
	"strings"
	"testing"
)

// tl2103 熔断验收矩阵：
//
//	#      验收项                                                                              钉
//	T1     同签名修复：第 1 次允许 INFO，第 2 次静默，第 3 次（阈值）一次性 WARN，第 4 次继续静默    TestTL2103RepairBreakerDedupsRepeatAndWarnsOnce
//	      （现场形态：同文件 3 分钟 222 次同值 repair INFO；阈值依据见 breaker 文件头）
//	T2     新损坏（不同签名）照常放行 INFO——熔断只认同一损坏，不吞新伤                              TestTL2103RepairBreakerAllowsNewDamage
//	T3     路径隔离：同签名换路径视为新损坏                                                        TestTL2103RepairBreakerPerPath
//
// 行为边界（文件头已钉）：熔断只静日志+报警，不跳过修复本身。

func TestTL2103RepairBreakerDedupsRepeatAndWarnsOnce(t *testing.T) {
	buf, restore := tl1651TestCapture(t, slog.LevelInfo)
	defer restore()
	path := t.TempDir() + "\\breaker.jsonl"
	digest := sha256.Sum256([]byte("damage-one"))

	if !noteSessionRepairOnLoad(path, digest, 1499, 1500) {
		t.Fatal("first sighting must be logged")
	}
	if noteSessionRepairOnLoad(path, digest, 1499, 1500) {
		t.Fatal("second sighting of the same damage must be silenced")
	}
	if noteSessionRepairOnLoad(path, digest, 1499, 1500) {
		t.Fatal("threshold sighting must be silenced (the WARN replaces the INFO)")
	}
	if noteSessionRepairOnLoad(path, digest, 1499, 1500) {
		t.Fatal("post-threshold sightings must stay silenced")
	}
	log := buf.String()
	if strings.Count(log, "transcript repaired on load") != 0 {
		t.Fatalf("breaker must not emit the load line itself, log:\n%s", log)
	}
	if got := strings.Count(log, "non-convergence guard tripped"); got != 1 {
		t.Fatalf("non-convergence WARN must fire exactly once, got %d, log:\n%s", got, log)
	}
	if !strings.Contains(log, "repeat_count=3") {
		t.Fatalf("WARN must carry the repeat count, log:\n%s", log)
	}
}

func TestTL2103RepairBreakerAllowsNewDamage(t *testing.T) {
	path := t.TempDir() + "\\newdamage.jsonl"
	d1 := sha256.Sum256([]byte("damage-one"))
	d2 := sha256.Sum256([]byte("damage-two"))
	if !noteSessionRepairOnLoad(path, d1, 100, 101) {
		t.Fatal("first damage must be logged")
	}
	_ = noteSessionRepairOnLoad(path, d1, 100, 101)
	_ = noteSessionRepairOnLoad(path, d1, 100, 101)
	if !noteSessionRepairOnLoad(path, d2, 101, 103) {
		t.Fatal("a genuinely new damage (different digest/shape) must be logged again")
	}
}

func TestTL2103RepairBreakerPerPath(t *testing.T) {
	p1 := t.TempDir() + "\\a.jsonl"
	p2 := t.TempDir() + "\\b.jsonl"
	d := sha256.Sum256([]byte("same-damage"))
	if !noteSessionRepairOnLoad(p1, d, 5, 6) {
		t.Fatal("path A first sighting must be logged")
	}
	if !noteSessionRepairOnLoad(p2, d, 5, 6) {
		t.Fatal("same signature on another path is a distinct damage and must be logged")
	}
}

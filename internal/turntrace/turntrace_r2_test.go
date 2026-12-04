package turntrace

// tl1979 r2 对偶测试：同一 span 的 end 行每回合至多一行。真实回合
// turn_0fc6eb1bcd52e63451ec0782b022fd46 的 desktop.log 里 wire-arrive end
// 落了两行（ledger 的 turn_done Observe 与 desktop 的 TakeTurnSummary 各落
// 一次，数值逐字节相同），scripts/turn-trace.mjs 严格配对把第二条判成孤儿
// fatal——真实回合 trace 导不出。修前本文件的用例必红（多出一行 end），
// 修后全绿。

import (
	"bytes"
	"testing"
)

// countLinesFor counts span lines carrying trace_id.
func countLinesFor(buf *bytes.Buffer, traceID string) int {
	n := 0
	for _, line := range spanLines(buf) {
		if bytes.Contains([]byte(line), []byte("trace_id="+traceID)) {
			n++
		}
	}
	return n
}

// TestTurnDoneEndNotDuplicatedBySummary 复现真实事故链路：turn_done 先过
// ledger（Observe 落 end），同一事件随后到 desktop sink（TakeTurnSummary）。
// 修前 Observe 落 end 后 span 仍 open，Summary 再落一条逐字节相同的 end
// （共 3 行）；修后恰好 begin+end 两行，Summary 仍返回有效计数。
func TestTurnDoneEndNotDuplicatedBySummary(t *testing.T) {
	buf := captureSpanLines(t)
	Observe(WireArrive, "turn_r2a", KindTurnStart)
	Observe(WireArrive, "turn_r2a", KindText)
	Observe(WireArrive, "turn_r2a", KindReasoning)
	Observe(WireArrive, "turn_r2a", KindTurnDone) // ledger 侧落 end
	sum, ok := TakeTurnSummary("turn_r2a")        // desktop 侧收摘要
	if !ok {
		t.Fatal("TakeTurnSummary returned false for an observed turn")
	}
	if sum.WireDeltas != 2 {
		t.Fatalf("summary WireDeltas = %d, want 2", sum.WireDeltas)
	}
	assertHas(t, buf, "turn_r2a", "wire-arrive", "begin", 0)
	assertHas(t, buf, "turn_r2a", "wire-arrive", "end", 2)
	if got := countLinesFor(buf, "turn_r2a"); got != 2 {
		t.Fatalf("wire-arrive span lines = %d, want 2 (begin+end; duplicate end is the tl1979r2 bug)", got)
	}
}

// TestDuplicateTurnDoneBeforeSummaryStaysSingleEnd 钉住 turn_done 在
// TakeTurnSummary 之前重复到达的形态（不落第二条 end，也不得重新开 span
// 造零长假 span）；take 后残留依旧静默。
func TestDuplicateTurnDoneBeforeSummaryStaysSingleEnd(t *testing.T) {
	buf := captureSpanLines(t)
	Observe(WireArrive, "turn_r2b", KindTurnStart)
	Observe(WireArrive, "turn_r2b", KindText)
	Observe(WireArrive, "turn_r2b", KindTurnDone)
	Observe(WireArrive, "turn_r2b", KindTurnDone) // 重复 turn_done（take 前到达）
	if got := countLinesFor(buf, "turn_r2b"); got != 2 {
		t.Fatalf("span lines after duplicate turn_done = %d, want 2", got)
	}
	if _, ok := TakeTurnSummary("turn_r2b"); !ok {
		t.Fatal("TakeTurnSummary returned false for an observed turn")
	}
	Observe(WireArrive, "turn_r2b", KindTurnDone) // take 后残留
	if got := countLinesFor(buf, "turn_r2b"); got != 2 {
		t.Fatalf("span lines after take residue = %d, want 2 (post-take residue must stay silent)", got)
	}
}

// TestBeginlessEndRememberedClosed 钉住从未开窗回合的 turn_done：一条
// begin-less 零长 end 保持 trace 诚实；closed 备忘挡住后续重复 turn_done
// 的第二条孤儿 end；TakeTurnSummary 对该回合仍返回 false（无状态可收）。
func TestBeginlessEndRememberedClosed(t *testing.T) {
	buf := captureSpanLines(t)
	Observe(BridgeEnqueue, "turn_r2c", KindTurnDone)
	assertHas(t, buf, "turn_r2c", "bridge-enqueue", "end", -1)
	if got := countLinesFor(buf, "turn_r2c"); got != 1 {
		t.Fatalf("begin-less end lines = %d, want 1", got)
	}
	Observe(BridgeEnqueue, "turn_r2c", KindTurnDone) // 重复 turn_done
	if got := countLinesFor(buf, "turn_r2c"); got != 1 {
		t.Fatalf("begin-less end lines after duplicate = %d, want 1 (closed memo must block)", got)
	}
	if _, ok := TakeTurnSummary("turn_r2c"); ok {
		t.Fatal("TakeTurnSummary must return false for a never-opened turn")
	}
}

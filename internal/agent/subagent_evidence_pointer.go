package agent

import (
	"fmt"
	"strings"
)

// tl2062: 长任务子代理的会话压缩把中间证据折进摘要投影，final answer 基于压
// 缩后视图生成——回传给父会话的正文丢 commit sha/文件路径/读数明细。回传通道
// 本身无限制（read_subagent_result 分页可取全量 answer），丢的是 answer 内容
// 本身；canonical transcript（含全部工具输出）完整保留并已持久落盘。本文件在
// final answer 回传前做「证据完整性自检」：检测到子代理视图是压缩投影时，自
// 动附加证据指针块（压缩读数 + transcript 绝对路径 + 取回方法），父会话不必
// 再靠「让子代理落盘再读文件」的两轮兜底。
//
// sidecar 纪律（准则 11）：本机制只读 sess.compactionState（内存态），不改压
// 缩/投影写侧、不改 CompactionState 结构与口径、不新增 sidecar——投影零变化，
// 零一次性迁移成本。指针块是 answer 的 host 后缀（与 Host receipts 同层），
// 不进子代理自身的模型上下文。

// projectionCoverageReadout reports whether this agent's model-visible view is
// a compaction projection covering a canonical prefix (ProjectionVersion>0 with
// CoveredCount>0). A fresh child that never folded reports false; a child that
// folded this run — or a continue_from child whose loaded view still rides the
// loaded projection — reports true, because in both cases the final answer was
// generated over a view whose covered prefix is a summary, not the evidence.
func (a *Agent) projectionCoverageReadout() (coveredCount, projectionVersion int, folded bool) {
	if a == nil {
		return 0, 0, false
	}
	a.sess.compactionMu.Lock()
	st := a.sess.compactionState
	a.sess.compactionMu.Unlock()
	if st.Projection.ProjectionVersion == 0 || st.Projection.CoveredCount <= 0 {
		return 0, 0, false
	}
	return st.Projection.CoveredCount, int(st.Projection.ProjectionVersion), true
}

// compactionEvidencePointerHeader marks the host-appended evidence block so
// parsers and tests can locate it (same layer as hostReceiptsHeader).
const compactionEvidencePointerHeader = "Evidence pointer (host appended):"

// appendCompactionEvidencePointer appends the tl2062 evidence pointer to a
// finished sub-agent answer when the run's view is a compaction projection.
// Best effort: no projection (no fold), a nil agent, or an empty transcript
// path (ephemeral run — nothing persisted to point at) keeps the answer
// byte-identical to the pre-tl2062 shape. The block sits between the answer
// and the Host receipts so splitHostReceipts still treats the prose side as
// the child's own output, and fleet previews keep it in the head/tail window.
func appendCompactionEvidencePointer(answer string, sub *Agent, transcriptPath string) string {
	transcriptPath = strings.TrimSpace(transcriptPath)
	if transcriptPath == "" {
		return answer
	}
	covered, version, folded := sub.projectionCoverageReadout()
	if !folded {
		return answer
	}
	block := fmt.Sprintf(
		"%s this run compacted its context (projection v%d covers the first %d canonical messages), so the answer above may have lost concrete details (command output, file paths, readings) that the summary folded away. The full canonical transcript is persisted at %s — read that JSONL with read_file to recover exact evidence, and verify details against it before citing this answer as authoritative.",
		compactionEvidencePointerHeader, version, covered, transcriptPath)
	if strings.TrimSpace(answer) == "" {
		return block
	}
	return answer + "\n\n" + block
}

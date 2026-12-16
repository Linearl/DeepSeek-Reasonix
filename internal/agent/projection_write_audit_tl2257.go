package agent

// tl2257 投影写口对账断言（只观测，不改行为）。
//
// 背景：改写 canonical（转录正文）的每条写路径，同步 sidecar hash 的责任
// 靠每个写点自觉调用；任一条漏同步即投影硬失效 → 全量回退（941K tokens
// 全价实锤，tl1651/tl2152 迁移族）。本件在每条「改写 canonical 并落盘」
// 的写路径出口挂一条对账断言：落盘后 projectionValid 必须为真，否则 ERROR
// 打点（写路径名+会话+lineage+diagnoseProjectionMismatch 证据）。
//
// 只观测不阻断：断言不改口径、不删 migrate、不修改任何写路径的返回值与
// 状态；断言自身出错（recover 兜底）降级为 WARN 打点。挂点只在写路径出口
// （低频重操作），不挂读路径/每回合——projectionInvalidReason 是全前缀
// hash，单次成本量级见交付报告。
//
// 挂点清单（枚举脚本扫描产物，非记忆；脚本=global-workspace
// tmp/scripts/tl2257-enumerate-write-paths.py）：
//
//	write_path            出口
//	fold_commit           compact_commit.go   commitSummaryProjection
//	curate_commit         curate_context.go   commitCurateProjection
//	maintenance_install   maintenance_commit.go installMaintenanceProjection
//	recall_ledger         compact_recall.go   persistRecallLedger
//	receipt_blocked       context_receipt.go  recordContextMaintenanceOutcome
//	lineage_rebind        preflight.go        rebindProjectionLineage
//	load_normalize        preflight.go        LoadProjectionSidecar（needsNormalization 重发布）
//	takeover_republish    projection_takeover_sync_tl1831c.go onStaleDiskTakeoverCommitted
//	canonical_recovery    projection_canonical_tl2152.go tryInstallCanonicalSummaryRecovery
//	projection_graft      save_recovery_helpers.go copyValidContextProjection
//
// drop 出口（RemoveCompactionState/invalidateProjection，6 处）契约就是失效，
// 不在本断言范围（枚举清单见交付报告）。

import (
	"fmt"
	"log/slog"
	"path/filepath"

	"reasonix/internal/provider"
)

// projectionWriteAuditProbe 是 tl2257 破坏即红的观测缝：每次写口审计（含
// 校验通过 reason=""）都会经此探针回调。生产默认 nil（一次 nil 判断的零
// 开销）；测试注入探针以逐路径证明「挂点在出口上」——去掉任一写路径的挂
// 点，对应 wiring 用例必红。仅供本包测试注入，不得用于行为逻辑。
var projectionWriteAuditProbe func(writePath, failReason string)

// auditProjectionWriteExit 校验一条写路径刚落盘的 sidecar 与 canonical 的
// 一致性。只读参数与日志，无返回值、无状态变更：调用方的写路径返回值不受
// 本函数任何结果影响（验收矩阵第三行：断言自身出错 → recover 降级 WARN）。
//
// 跳过条件（均属「无可对账物」而非「对账通过」）：
//   - st.Projection.Messages 为空：本次落盘没有折叠体（纯 ledger/receipt
//     写或重置态），projectionValid 恒假属定义使然，不是漏同步；
//   - msgs 为空：无可校验的 canonical；
//   - sessionPath 为空：persistCompactionStateLocked 同口径的空路径早退，
//     本次并未真正落盘。
//
// 调用纪律：多数挂点位于 compactionMu 持锁窗口内（与各写点既有 CAS/快照
// 同窗），本函数绝不再取任何锁；msgs 用挂点作用域内既有的快照，不新增
// O(n) 拷贝。
func auditProjectionWriteExit(sessionPath, writePath string, st CompactionState, msgs []provider.Message) {
	if len(st.Projection.Messages) == 0 || len(msgs) == 0 || sessionPath == "" {
		return
	}
	defer func() {
		if rec := recover(); rec != nil {
			// 断言自身出错：降级为打点，绝不影响写路径返回值（只观测契约）。
			slog.Warn("agent: projection write-path audit degraded — assertion fault contained (tl2257)",
				"writer", SessionWriterID(),
				"write_path", writePath,
				"session", filepath.Base(sessionPath),
				"panic", fmt.Sprint(rec))
		}
	}()
	reason := projectionInvalidReason(st, msgs)
	if projectionWriteAuditProbe != nil {
		projectionWriteAuditProbe(writePath, reason)
	}
	if reason == "" {
		return
	}
	ev := diagnoseProjectionMismatch(st, msgs, nil)
	slog.Error("agent: projection write-path reconciliation FAILED — persisted sidecar does not match canonical (tl2257)",
		"writer", SessionWriterID(),
		"write_path", writePath,
		"session", filepath.Base(sessionPath),
		"transcript", sessionPath,
		"fail_reason", reason,
		// lineage 块：缓存命名空间 + 代际/版本链，供装机按会话与投影代际检索。
		"prompt_cache_key", st.PromptCacheKey,
		"generation", st.Generation,
		"transcript_version", st.TranscriptVersion,
		"projection_version", st.Projection.ProjectionVersion,
		"covered_count", st.Projection.CoveredCount,
		// 全前缀 hash 对（shortHash8 截断，完整值见 stored/current_msg_hash 定位）。
		"stored_prefix_hash", shortHash8(ev.StoredPrefixHash),
		"current_prefix_hash", shortHash8(ev.CurrentPrefixHash),
		// diagnoseProjectionMismatch 证据（tl1651 底子复用）：首个分歧槽定位。
		"evidence_source", ev.Source,
		"diff_pipeline_index", ev.DiffIndex,
		"diff_canonical_index", ev.DiffCanonicalIndex,
		"diff_role", ev.DiffRole,
		"diff_origin", ev.DiffOrigin,
		"stored_msg_hash", shortHash8(ev.StoredMsgHash),
		"current_msg_hash", shortHash8(ev.CurrentMsgHash),
		"stored_pipeline_len", ev.StoredMsgLen,
		"current_pipeline_len", ev.CurrentMsgLen,
		"canonical_messages", len(msgs))
}

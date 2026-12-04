// tl2017 B 腿——fold 安装延迟到回合间隙（源头错峰，与 A 腿兜底并行必做）。
//
// 现场（20261204 desktop.log，贴底族第 4 次复发）：流式回合内手动族压缩
// （trigger=slash，16:00:36→16:02:55）完成安装——folded_messages=906 的大规模
// 投影提交落在流式中，前端视图刷新把贴底视口（wheel gap=-0.7）拉到折叠锚位
// 13051.3（离底 777.7px），仲裁 `winner=writer:restore outcome=accepted` 压过
// intent=reader 贴底意图，五次 bounce 同刻同锚。A 腿（correctAnchor 贴底保护）
// 保证用户不再被拉走；本文件把最大的写入源头错峰：流式回合内，手动族
// （IsManualClassTrigger）与模型 ranges（CompactionTriggerModelRanges）两条
// **并发道**的安装只评估不执行——摘要（昂贵产物）保留，commit 延迟到回合间隙。
//
// 执行模型（与 tl1669 await 的对账，不虚留两套）：
//   - tl1669 管【落盘等待】：压缩在飞时回合 canonical 写入排队（maintaining
//     计数），压缩完成后写入自动继续——回合自身的 Prepare 道（pressure/
//     overflow，模型不在流式、无视觉扰动）语义逐字节不动；
//   - 本文件管【安装时机】：并发道的 pass 在安装点检测到活跃回合 → park
//     （prepared commit 入队）→ pass 正常返回（maintaining 释放，回合写入
//     照走，无死锁）→ 回合边界（回合结束 defer / beginRunTurn 两个 canonical
//     静默点）flush 执行。
//
// park→flush 之间回合继续写 canonical → 计划时 CAS 输入（transcriptVersion /
// len / prefix hash）按构造必失效 → 两条 install 尾在 flush 时 rebase：同一
// 折叠区（前缀稳定）重分区，摘要文本保留，视图快照重取当前 canonical 后走
// 原 commit 尾；CAS 再失败走既有失败遥测（保守可回退，绝不静默）。
//
// non-goals：不改折叠语义与阈值（tl1992 范围）；不动 bounce 打点；不改
// tl1669 的 await 语义；pressure/overflow/snip 逐字节不变。
package agent

import "log/slog"

// parkedFoldInstall carries one prepared fold commit from its mid-stream pass
// to the turn gap. The commit closure re-derives every snapshot-dependent
// input at flush time (the rebase heads in compact_install.go /
// compact_ranges.go) — parking never freezes stale CAS inputs.
type parkedFoldInstall struct {
	trigger      string
	folded       int
	conversation *Session
	commit       func() error
}

// foldInstallDefersToTurnGap reports whether this trigger's install rides a
// lane concurrent with a live streaming turn. The manual family (ui/slash/
// serve/manual) is dispatched by the controller while the turn streams; the
// model ranges tool executes inside the turn's tool loop. The Prepare lane
// (pressure/overflow/snip) runs between the turn's own requests and must
// install synchronously — the ladder's foldLanded loop and the turn's next
// request depend on it (byte-for-byte unchanged).
func foldInstallDefersToTurnGap(trigger string) bool {
	if IsManualClassTrigger(trigger) {
		return true
	}
	return trigger == CompactionTriggerModelRanges
}

// parkFoldInstallToTurnGap stages one prepared fold commit for the turn gap.
// Returns false (install now, caller proceeds unchanged) when the trigger's
// lane is not park-eligible or no turn is active; returns true when the
// commit was parked and the caller must skip its install tail WITHOUT
// emitting any terminal compaction event (the flush executor's commit tail
// emits them at the gap).
func (a *Agent) parkFoldInstallToTurnGap(trigger string, folded int, conversation *Session, commit func() error) bool {
	if !foldInstallDefersToTurnGap(trigger) {
		return false
	}
	if a.activeTurnCreatedAt.Load() == 0 {
		return false
	}
	a.parkedFoldsMu.Lock()
	a.parkedFolds = append(a.parkedFolds, parkedFoldInstall{
		trigger:      trigger,
		folded:       folded,
		conversation: conversation,
		commit:       commit,
	})
	n := len(a.parkedFolds)
	a.parkedFoldsMu.Unlock()
	slog.Info("agent: fold install deferred to turn gap",
		"trigger", trigger, "folded_messages", folded, "parked", n)
	return true
}

// flushParkedFoldInstalls executes every parked fold commit at a canonical
// quiet point (the turn gap). Flush points: the turn-end defer (right beside
// activeTurnCreatedAt.Store(0)) and beginRunTurn before the next user turn is
// appended. A parked entry whose conversation no longer matches (the session
// was switched while it waited) is dropped with a log — the next compaction
// re-plans from the fresh view, nothing corrupts.
//
// Contention: TryLock keeps the turn's return unblocked when another pass is
// mid-flight; on contention the pending entries re-queue for the next quiet
// point. The commits themselves take compactionMu per operation (the CAS is
// the correctness backstop), so an interleaved pass can only cost the parked
// commit its CAS — reported through the existing failure telemetry, never
// silent.
func (a *Agent) flushParkedFoldInstalls(reason string) {
	a.parkedFoldsMu.Lock()
	if len(a.parkedFolds) == 0 {
		a.parkedFoldsMu.Unlock()
		return
	}
	pending := a.parkedFolds
	a.parkedFolds = nil
	a.parkedFoldsMu.Unlock()
	if !a.sess.compactionRunMu.TryLock() {
		a.parkedFoldsMu.Lock()
		a.parkedFolds = append(pending, a.parkedFolds...)
		n := len(a.parkedFolds)
		a.parkedFoldsMu.Unlock()
		slog.Info("agent: parked fold flush skipped — compaction pass in flight",
			"reason", reason, "parked", n)
		return
	}
	defer a.sess.compactionRunMu.Unlock()
	for _, parked := range pending {
		if parked.conversation != nil && parked.conversation != a.sess.conversation {
			slog.Info("agent: parked fold install dropped — session switched",
				"trigger", parked.trigger, "folded_messages", parked.folded, "reason", reason)
			continue
		}
		if err := parked.commit(); err != nil {
			// The commit tail's own failure paths already emitted the
			// compaction telemetry/failed events; this line is the flush-side
			// breadcrumb tying the loss to the deferral.
			slog.Warn("agent: parked fold install failed at turn gap",
				"trigger", parked.trigger, "folded_messages", parked.folded, "reason", reason, "err", err)
			continue
		}
		slog.Info("agent: parked fold install landed at turn gap",
			"trigger", parked.trigger, "folded_messages", parked.folded, "reason", reason)
	}
}

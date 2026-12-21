package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"reasonix/internal/provider"
)

// 任务 1114：投影失效 × 物理超窗的自动应急减肥（失效自动 Diet）。
//
// 现场（20261024 新9 二次复发，desktop.log.11）：05:12 写下的投影在当晚构建
// 更新后因 covered 前缀内容漂移被判失效（08:45:08 warn reason=content_mismatch，
// UI 徽标「投影失效 · 全量回退中」），视图退化为服务全量 canonical
// （3,025,467 / 1M 窗口）；彼时唯一能给 canonical 减肥的 Diet 通路又被备份
// 自锁挡死（tl 1116 已修白名单），且触发点只在打开/切 tab——会话在失效
// 现场没有任何自动收敛手段，压缩循环对 3M token 的摘要请求反复 400/超时
// 直到人工干预（23:38 手动 compact 才落地）。
//
// 本件把打开时自愈（SelfHealOpenSession，control 层）已验证的同一条
// 「备份 → 剥图+折叠 → CAS 重写」通路接到失效现场：当 fallback 观测真的
// 发出警告（warnProjectionFallback，自带 5 分钟节流）且物理占用 ≥ 硬输入
// 上限时，后台跑一次 Diet。它不新增任何投影写入路径——DietSessionMessages
// / Rewrite / SaveRewriteCompact / BackupSessionFiles 全是已装机原语；
// 1116 调研的竞品对照（借鉴排序 #1：codex 跳过模型重装窗口 / mimo
// stripMedia）也把「零模型兜底自动化」列为成本最低、收益最高的收口。
//
// 与 kickProjectionRebuild 的分工：canonical 没过硬顶时，后台摘要重建是
// 又快又省的正道（813 的分段重建）；只有「失效 + 物理超窗」这个发不出请求
// 的量级才先 Diet（本地零模型、必然成功）再让重建在小转录上跑完——
// 两者用各自的 CAS 位去重，写路径都经 SaveRewriteCompact 的 CAS 保护。
//
// tl1083 §5.2-P0①：前置门槛改绑。原门槛「schema-2 日志在位」（conversation.Head()）
// 随 tl1173 P1（新会话全走 schema-1，defaultNewSessionEventLogWriter=false）与
// tl1227（存量 schema-2 日志一次性迁移 schema-1、读侧单路径化）双双退役——
// 对迁移后的所有会话 Diet 结构性 return，1114 的零模型救命机制整机不可达
// （实例①正是该形态）。裁决 2 选 A：改绑「存在可校验的物化转录」——
// schema-1 的 SaveRewriteCompact 与 schema-2 写链同享 CAS 语义（盘上 revision/digest
// 账本 + SessionSnapshotConflictError），重写管线原样复用，不新增通路。
// 判据 fail-safe：校验失败即拒绝重写（与 1116「无备份不动手」同一纪律），
// ERROR 留排查痕迹；备份白名单先行顺序不变（BackupSessionFiles 先于任何
// 落笔）；重写产物逐字校验（verifyRewrittenTranscript）落 repair 记录。

// overflowDietAnchorGrace bounds how long one fallback episode's diet stays
// deferred on a trusted usage anchor (tl1644). The 20261116 新14 incident
// folded 719 messages on a session whose last actually-served view measured
// 669K of a 1M window: a restart-time covered-prefix mismatch killed a healthy
// applied projection, the body-less fallback priced the FULL canonical at
// 1.21M (>= the 999,744 hard ceiling), and the diet fired before the
// background rebuild had its chance. An anchor below the ceiling proves the
// invalidation is transient — the pre-invalidation view was sendable and the
// 任务719 tail view keeps the wire sendable while the rebuild reruns — so the
// first kick defers and the rebuild owns the gap. The grace keeps the 兜底:
// past it (rebuild parked, canonical genuinely over the window) the same
// episode's kick proceeds and the strip+fold fires as before.
const overflowDietAnchorGrace = 15 * time.Minute

// kickOverflowDiet arms one automatic overflow diet for a projection-fallback
// episode whose canonical transcript sits at or above the hard input ceiling.
// Safe to call from the maintenance path: it never blocks and never runs
// inline — the diet (and its disk-bound transcript verification) happens on a
// deduplicated background goroutine.
//
// tl1644 anchor gate (tl1506 用户终裁的 selfheal 腿：有实账按实账判): a
// trusted usage anchor whose own measurement sits below the hard ceiling means
// the last served view was sendable — the over-ceiling reading priced the
// fallback view, not a session that truly cannot fit. One defer per episode
// (bounded by overflowDietAnchorGrace) lets the projection rebuild converge
// first; a genuinely over-window canonical (no anchor, anchor at/above the
// ceiling, or grace expired with the rebuild still parked) folds as before.
func (a *Agent) kickOverflowDiet(reason string, est int) {
	if a == nil || a.sess.conversation == nil || a.sess.path == "" {
		return
	}
	if est < a.hardInputCeiling() {
		// 未达「发不出去」量级：投影失效交给 kickProjectionRebuild 的摘要重建，
		// 不为可发送的会话做本地重写。
		return
	}
	anchored, anchorOK := a.trustedContextBaselineBase()
	if anchorOK && anchored < a.hardInputCeiling() {
		a.sess.compactionMu.Lock()
		deferredAt := a.sess.compaction.overflowDietDeferredAt
		firstDefer := deferredAt.IsZero()
		if firstDefer {
			a.sess.compaction.overflowDietDeferredAt = time.Now()
		}
		a.sess.compactionMu.Unlock()
		if firstDefer || time.Since(deferredAt) < overflowDietAnchorGrace {
			// 首轮或宽限内：实账锚证明失效前视图可服务，折叠是误杀——等
			// kickProjectionRebuild 的摘要重建收敛（LoadProjectionSidecar 丢弃
			// 分支已武装）。任务719 尾视图保证请求仍发得出去。
			slog.Info("session: overflow diet deferred — trusted usage anchor prices the last served view below the ceiling; the projection rebuild owns the gap",
				"path", filepath.Base(a.sess.path), "reason", reason,
				"fallback_estimate_tokens", est, "anchored_view_tokens", anchored,
				"hard_ceiling", a.hardInputCeiling(),
				"deferred_since", deferredAt, "grace", overflowDietAnchorGrace)
			return
		}
	}
	if !a.sess.dietPending.CompareAndSwap(false, true) {
		return
	}
	// tl1644 观测钉：触发瞬间落一条（原因/估算/硬顶/锚读数）。此前触发只有
	// applied/skipped 有日志，armed 无痕——复发时要从 repairlog 倒推。
	slog.Warn("session: overflow diet armed after projection fallback",
		"path", filepath.Base(a.sess.path), "reason", reason,
		"estimate_tokens", est, "hard_ceiling", a.hardInputCeiling(),
		"window_tokens", a.effectiveContextWindow(),
		"anchored_view_tokens", anchored, "anchor_trusted", anchorOK)
	// tl2367: the kick stamps the lineage epoch it was armed under — the
	// goroutine re-checks it once the rewrite right is in hand, so a diet that
	// queued behind a minutes-long compaction never rewrites a session the
	// control plane has since swapped (切会话竞态）。
	kickEpoch := a.conversationEpoch()
	// tl2367: also stamp whether a projection was VALID at kick time. The
	// observation gate only reaches here on a fallback episode (no projection
	// / invalid body), so a valid-at-kick projection means a direct kick —
	// the re-judgement below must then keep the canonical-ceiling verdict
	// instead of reading the valid view back as "already recovered".
	msgsAtKick, _ := a.sess.conversation.snapshotMessagesVersion()
	a.sess.compactionMu.Lock()
	stAtKick := a.sess.compactionState
	a.sess.compactionMu.Unlock()
	kickProjectedValid := len(stAtKick.Projection.Messages) > 0 && projectionValid(stAtKick, msgsAtKick)
	go func() {
		defer a.sess.dietPending.Store(false)
		s := a.sess.session()
		if s == nil {
			return
		}
		a.runOverflowDiet(s, reason, est, kickEpoch, kickProjectedValid)
	}()
}

// verifyMaterializedTranscript reports why the session's materialized
// transcript cannot be verified for a CAS rewrite (nil when it can). The
// tl1083 replacement for the retired schema-2 gate: the transcript must exist as
// bytes on disk this build owns (never a foreign file, never a future
// schema), and the CAS ledger must be readable when artifacts carry content —
// an unreadable ledger means no writer here can prove what it is about to
// rewrite, so the diet refuses. Purely read-side: any healing of a torn tail
// stays the save path's job.
func verifyMaterializedTranscript(path string) error {
	probe, err := probeSessionEventLog(path)
	if err != nil {
		return fmt.Errorf("event log probe: %w", err)
	}
	if probe.futureSchema {
		return fmt.Errorf("event log schema %d is newer than this build supports", probe.schemaVersion)
	}
	if !probe.native && !probe.schema2 {
		return fmt.Errorf("event log is a foreign file this build does not own")
	}
	if !sessionArtifactsHaveContent(path) {
		return fmt.Errorf("no materialized transcript bytes on disk")
	}
	if _, _, err := sessionContentRevision(path); err != nil {
		return fmt.Errorf("CAS ledger unreadable: %w", err)
	}
	return nil
}

// dietMessageFingerprint hashes the provider-visible bytes of one message —
// role, content, reasoning, tool linkage and every image/tool-call payload —
// so a rewrite product can be verified verbatim against the folded
// transcript the diet intended to install.
func dietMessageFingerprint(m provider.Message) string {
	h := sha256.New()
	fmt.Fprintf(h, "role=%q\x00content=%d:%s\x00", m.Role, len(m.Content), m.Content)
	fmt.Fprintf(h, "reasoning=%d:%s\x00", len(m.ReasoningContent), m.ReasoningContent)
	fmt.Fprintf(h, "tool_call_id=%q\x00name=%q\x00", m.ToolCallID, m.Name)
	for _, img := range m.Images {
		fmt.Fprintf(h, "image=%d:%s\x00", len(img), img)
	}
	for _, tc := range m.ToolCalls {
		fmt.Fprintf(h, "toolcall=%q|%q|%d:%s\x00", tc.ID, tc.Name, len(tc.Arguments), tc.Arguments)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// verifyRewrittenTranscript reads the persisted transcript back and compares
// it verbatim against the folded transcript the diet rewrote toward: same
// message count and byte-identical provider-visible payloads. Any drift is a
// data-integrity failure, never a retry trigger — the originals are already
// in the repair backup, so the caller only surfaces the mismatch.
func verifyRewrittenTranscript(path string, want []provider.Message) error {
	s, err := LoadSession(path)
	if err != nil {
		return fmt.Errorf("reload for verification: %w", err)
	}
	got := s.Snapshot()
	if len(got) != len(want) {
		return fmt.Errorf("rewritten transcript has %d messages, want %d", len(got), len(want))
	}
	for i := range want {
		if dietMessageFingerprint(got[i]) != dietMessageFingerprint(want[i]) {
			return fmt.Errorf("message %d diverges after the rewrite (role=%s)", i, want[i].Role)
		}
	}
	return nil
}

// runOverflowDiet executes one verify → backup → strip+fold → CAS rewrite →
// re-verify pass on the live session. Ordering follows the 1011 discipline —
// the originals are in the backup directory before any byte is rewritten —
// and the backup uses the 1116 allowlist, so runtime locks (the 新9 blocker)
// cannot fail it. The tl1083 gate sits first: a transcript that cannot be
// verified on disk refuses the whole pass (fail-safe, same discipline as the
// 1116 no-backup-no-diet rule).
//
// tl2367 协调门（任务书第 2 条）：diet 会改写落盘主记录，是「会改写输入的
// 维护计划」，与模型压缩共享同一把改写权（compactionRunMu）——谁先拿到谁
// 先动手，后到者在锁上排队（模型摘要进行分钟级，本地 diet 排队等待不占
// 额外资源；期间 maintaining=0，用户写入漏斗不受阻塞）。拿到改写权后先
// 重判：①血统换绑（切会话）放弃；②按最终有效视图重新估算，已回窗直接
// 结束（模型压缩先完成回窗时，diet 的秒级重写就是纯浪费）。这就是「模型
// 已在跑时延后冲突触发，结束后重判」——而非把 diet 变成所有压缩的前置
// 动作：diet 不持锁时，压缩照常直接规划，不经过任何 diet 门槛。
func (a *Agent) runOverflowDiet(s *Session, reason string, est int, kickEpoch int64, kickProjectedValid bool) {
	// tl2367: acquire the transcript-rewrite right. A compaction pass holding
	// it queues this diet behind the pass; the re-read below re-prices the
	// view the pass left behind before a single byte moves.
	a.sess.compactionRunMu.Lock()
	defer a.sess.compactionRunMu.Unlock()
	a.sess.dietRewriteArmed.Store(true)
	defer a.sess.dietRewriteArmed.Store(false)
	slog.Warn("session: overflow diet holds the transcript-rewrite right",
		"path", filepath.Base(a.sess.path), "reason", reason,
		"queued_estimate_tokens", est, "hard_ceiling", a.hardInputCeiling())
	if a.conversationEpoch() != kickEpoch {
		// 切会话竞态：kick 之后血统换绑（SetSession/recovery adopt），这份
		// 改写意图属于旧血统——放弃，让新血统自己的观测重新发起。
		slog.Warn("session: overflow diet abandoned — lineage rebound while queued for the rewrite right",
			"path", filepath.Base(a.sess.path), "reason", reason,
			"kick_epoch", kickEpoch, "current_epoch", a.conversationEpoch())
		return
	}
	// 拿到改写权后按最终有效视图重新估算（任务书第 2 条：先精简、重读和
	// 重估——反过来同样成立：压缩先完成时 diet 重读后已回窗即到此结束）。
	// 锚宽限（tl1644）已在 kick 时判定过；重判读数按当下服务形态取：
	//   • 有效投影在位：视图读数。视图回窗时只有「kick 时投影不在位」（=
	//     观测门槛形态）才取消——那是压缩刚装好投影把视图收回窗内，本地
	//     重写只会打失效刚装好的投影（tl1601）再触发重建，纯浪费；kick 时
	//     投影已有效（直调 kick 的守护/工具形态）维持 canonical 超顶判定。
	//   • 无有效投影：canonical 物理占用（不经过 modelVisibleMessages 的
	//     降级钳制——尾视图永远「回窗」，用它判会把真正超窗的 canonical
	//     误判成已恢复）。
	msgsNow, _ := a.sess.conversation.snapshotMessagesVersion()
	a.sess.compactionMu.Lock()
	stNow := a.sess.compactionState
	a.sess.compactionMu.Unlock()
	var latest int
	projValidNow := len(stNow.Projection.Messages) > 0 && projectionValid(stNow, msgsNow)
	switch {
	case projValidNow:
		latest = a.estimatedVisibleRequestTokens(a.modelVisibleMessages())
	case len(msgsNow) > 0:
		latest = a.estimatedVisibleRequestTokens(msgsNow)
	}
	recoveredByCompaction := projValidNow && !kickProjectedValid && latest > 0 && latest < a.hardInputCeiling()
	recoveredLocally := !projValidNow && latest > 0 && latest < a.hardInputCeiling()
	if recoveredByCompaction || recoveredLocally {
		slog.Warn("session: overflow diet cancelled — the latest view is back under the ceiling without a rewrite",
			"path", filepath.Base(a.sess.path), "reason", reason,
			"latest_estimate_tokens", latest, "kick_estimate_tokens", est,
			"hard_ceiling", a.hardInputCeiling(),
			"projection_valid_now", projValidNow, "projection_valid_at_kick", kickProjectedValid)
		return
	}
	path := a.sess.path
	if err := verifyMaterializedTranscript(path); err != nil {
		// tl1083：可校验判据 fail-safe——校验失败即拒绝重写。ERROR 留排查
		// 痕迹，不静默降级（同 1116 备份失败的处置形态）。
		slog.Error("session: overflow diet refused — materialized transcript failed verification",
			"path", filepath.Base(path), "reason", reason, "err", err)
		return
	}
	window := a.effectiveContextWindow()
	// 预检只决定「是否值得备份动手」（纯函数、便宜）；真正的折叠在
	// RewriteAndSaveCompact 的保存锁窗内对落笔时刻的完整转录重算——
	// tl1352 C+：内存折叠与盘上 CAS 压实之间不再留「内存已折叠、盘上
	// 仍旧字节」的窗口让前台 checkpoint/autosave 插入竞态分叉。
	_, actions, changed := DietSessionMessages(s.Snapshot(), window)
	if !changed {
		slog.Info("session: overflow diet skipped (nothing to strip or fold)",
			"path", filepath.Base(path), "reason", reason,
			"estimate_tokens", est, "window_tokens", window)
		return
	}
	backupDir, err := BackupSessionFiles(path)
	if err != nil {
		// 协调线 1556 同一语义：无备份不动手。ERROR 留排查痕迹，不静默降级。
		slog.Error("session: overflow diet backup failed; refusing to rewrite without a backup",
			"path", path, "reason", reason, "err", err)
		return
	}
	var folded []provider.Message
	err = s.RewriteAndSaveCompact(path, "selfheal_diet", func(complete []provider.Message) []provider.Message {
		f, acts, ch := DietSessionMessages(complete, window)
		actions = acts
		if !ch {
			// 锁窗内的完整转录已不再超窗（如 transcript 升级补全后达标）：
			// 无折叠可做，原样保存并按原样校验。
			f = complete
		}
		folded = f
		return f
	})
	if err != nil {
		slog.Warn("session: overflow diet rewrite failed",
			"path", path, "reason", reason, "err", err)
		return
	}
	// 重写产物逐字校验（§6.1 验收）：盘上落地的字节必须与折叠意图一致。
	// mismatch 不触发重试——原件已在备份里，只需失败可见。
	verifyStatus := "ok"
	if err := verifyRewrittenTranscript(path, folded); err != nil {
		verifyStatus = "mismatch"
		slog.Error("session: overflow diet rewrite product failed verbatim verification",
			"path", filepath.Base(path), "reason", reason, "backup", backupDir, "err", err)
	}
	names := make([]string, 0, len(actions))
	for _, act := range actions {
		if act.Status == "done" {
			names = append(names, act.Action)
		}
	}
	WriteSelfHealRepairRecord(path, backupDir, names,
		fmt.Sprintf("auto_overflow_diet reason=%s estimate_tokens=%d window_tokens=%d verify=%s", reason, est, window, verifyStatus))
	slog.Warn("session: overflow diet applied after projection fallback",
		"path", filepath.Base(path), "reason", reason, "actions", strings.Join(names, "+"),
		"estimate_tokens_before", est, "estimate_tokens_after", estimateProjectionTokens(folded),
		"window_tokens", window, "verify", verifyStatus, "backup", backupDir)
	// tl2367: the canonical just shrank — latch the recovery so the next
	// automatic Prepare (queued on the rewrite right during the diet) re-reads
	// the smaller view, returns without a summary, and emits the `recovered`
	// receipt the receipt taxonomy promises.
	a.sess.dietRecoveredWindow.Store(true)
	// tl1601: the diet replaced the canonical the projection's covered prefix
	// was fingerprinted against — the installed fold can never validate again
	// (covered_count > the dieted canonical, or a stripped-image byte drift
	// inside the covered prefix). Leaving it installed parks the session in
	// tl1203 stale-serving limbo: the wire serves the pre-diet fold, the
	// post-invalidation rebuild cannot make progress over the degenerate
	// coverage (the 20261115 新13 incident parked two rebuild rounds at
	// 17:44:14/17:47:41 with the 566K stale fold serving a 141-message
	// canonical), and the reopened tab reads as stuck. The rewind path already
	// owns this rule (InvalidateProjectionIfStale after its rewrite); the diet
	// owns it too — drop the fold only when it no longer matches the rewritten
	// canonical and let the fresh rebuild fold the small transcript.
	a.InvalidateProjectionIfStale()
}

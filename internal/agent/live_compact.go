package agent

// tl1899 (experimental_live_compact, 实验档·提效-上下文治理): 轮末本地切割
// ——「边做边压」，移植自 dsh-live-compact 的触发时机+切点纪律，方案 Z 定案
// （docs/reasonix/issues/reports/tl1895-dsh-live-compact移植评估-20261130.md
// + tl1895补充专章-投影失效联动机制-20261130.md，勿重新设计）。
//
// 机制一句话：agent 轮次收尾（turn settlement）时做一次纯本地切割——把折叠
// 地板（最新摘要卡片，IsCompactionSummary 识别；无卡片时=系统头）与保留尾
// （最近 recentTailMaxTurns=3 个用户轮，tailTurnBoundary 既有语义）之间
// 的超大工具结果在**投影层**替换为指针占位文本；canonical 与渲染零改动；
// 切割状态持久化进 sidecar 指针表（CompactionState.LiveCompact），投影
// rebuild 的 fold 输入先按指针表剥离（liveCompactStrip——按内容哈希匹配，
// 与 tl1875 fold 前剥离 detachedCopy 同构挂点），防「rebuild 从 canonical
// 原文重折→切割成果被抹→大 payload 重进摘要输入」的循环做工。
//
// ── 验收矩阵（先写后码，逐态接线于 live_compact_tl1899_test.go）──
//
//	①  off 零变化        开关关=触发器不接线+切割函数不进路径；字节级投影
//	                     不变（settlement 直接 return，不取快照不持锁）。
//	②  on·切点纪律       切点 > 最新摘要卡片（ranges 卡片=切割地板，协同点②）
//	                     且 < 保留尾边界；单刀 ≤ 32K token；keepRounds=3
//	                     原样保留；候选只认 ≥8K token 的工具结果。
//	③  on·备份失败熔断   shadow 审计件（阶段 2）：写失败=该刀不切+原文保留
//	                     +进程级熔断跳刀（fail-closed 纪律，竞品同款）。
//	④  on·官方协作冷却   本回合内装上过任何官方折叠（lastCompactionSuccessAt
//	                     > turnStart）→ 本轮末不切（冷却窗默认 1 回合）；
//	                     官方摘要卡片永不被小切卷走（卡片=地板）。
//	⑤  缓存切点对齐      切点只落投影层且地板前前缀逐字节不动——切点前的
//	                     provider 前缀缓存完整保留；停切线：估算视图 ≥
//	                     90%×窗口不切交官方（bigGate 65 万绝对值的窗口比例
//	                     映射，128K~1M 窗通用）。
//	⑥  回归              tl1889 口径（850K→57.7K fold）不回退；tl1875 剥离
//	                     管线（detachedCopy）零影响——strip 只在指针表非空
//	                     时活动，表空=纯跳过。
//	⑦  渲染不变          transcript 磁盘字节零改动（UI 权威源）：切割只改
//	                     投影体与 sidecar，canonical append-only 面不动。
//	⑧  联动·投影失效     投影按既有语义失效后 rebuild：fold 输入先按指针表
//	                     剥离（方案 Z 核心断言），rebuild 后投影继承切割语义；
//	                     指针表跨失效存活（invalidateProjection 不清表）。
//	⑨  联动·canonical 改写  外部改写 canonical：hash_mismatch 照常 drop
//	                     （fail-closed 不因 live_compact 放宽）；表条目按
//	                     内容哈希惰性校验，陈旧条目剥不到字节即失效。
//	⑩  联动·多 writer+成本护栏  切割入口持 compactionRunMu（与 ranges fold
//	                     同锁串行，协同点①硬约束）；TryLock=在途让路本轮
//	                     放弃；rebuild 频次不高于关闭基线（live_compact 不
//	                     kick 任何 rebuild，rebuildPending 去重语义原样）。
//
//	开关组合（×ranges×model_ranges 三开关 8 组合）：全关=现状；live 单开=
//	纯本文件形态；live+ranges 双开=协同三要点生效——①切割入口持
//	compactionRunMu 与 ranges fold 串行；②ranges 摘要卡片是切割地板
//	（IsCompactionSummary 既有识别复用），卡片右侧仍可切；③sidecar 状态
//	合并记账（指针表随每次 commitSummaryProjection 携带，不覆盖 ranges
//	记账）；滑动窗口（tl1419 洪水闸）仅约束模型发起源，live_compact 共享
//	收益尺（minFoldTokens/foldEconomics）不受窗口限（协同点③）。
//
// ── Non-goals（任务书）──
//
//	不做模型摘要层（切割=零 LLM 调用的本地指针化）；不动 tl1875/1889 既有
//	修复；不做跨 root 串行；不引全局调度器；不分档（一期 off/on 两态）；
//	不改 compress_ranges 既有闸门语义；不做日志 UI（无 Started/Done 事件
//	卡片，观测面=telemetry Notice+tl1837 metrics 侧车+slog）。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"reasonix/internal/ablation"
	"reasonix/internal/config"
	"reasonix/internal/provider"
)

// CompactionTriggerLiveCompact names the turn-end local cut lane in events,
// receipts and telemetry — attribution stays per-trigger like every other
// compaction source (tl1719 入口归一化纪律).
const CompactionTriggerLiveCompact = "live_compact"

// CompactionModeLiveCut marks a projection whose body carries pointer notes
// for oversized tool results instead of a digest or a fold pointer.
const CompactionModeLiveCut = "live_cut"

const (
	// liveCompactCutMaxTokens 单刀上限（dsh SPINE_CHUNK_MAX=32000 的映射）：
	// 一轮末累计指针化的计费 token 上限——单刀缓存损伤有界，且保持「轮末
	// 小步走」形态（大回收交给官方压缩道）。
	liveCompactCutMaxTokens = 32000
	// liveCompactPointerMinTokens 候选下限：工具结果低于此不值得为它断一次
	// 前缀缓存（prune.go 8192-rune 量级对齐——中间段剪裁压力道已管，本道
	// 只收大户）。
	liveCompactPointerMinTokens = 8192
	// liveCompactStopLineRatio 停切线（dsh bigGate=650000 绝对值的窗口比例
	// 映射——我方窗口 128K~1M，绝对值在 128K 窗永不触发、在 1M 窗过早停）：
	// 估算视图 ≥ 90%×窗口 → 本轮末不切，回收责任交官方压缩道（0.80 触发线
	// 之上的常态化区域）。
	liveCompactStopLineRatio = 0.90
	// liveCompactTableMaxEntries 指针表硬帽：条目按轮末累积，折满一次官方
	// 折叠后旧条目自然沉入摘要之下（地板推进）；硬帽防极端长会话无界增长，
	// 淘汰最旧（它们对应的区域早已被后续折叠吸收，语义可弃）。
	liveCompactTableMaxEntries = 256
)

// liveCompactPointerLead 是指针占位文本的识别前缀（IsAttachmentRef 同款
// 形态）：planner 靠它跳过已指针化的消息，strip 靠它跳过已是占位的投影体。
const liveCompactPointerLead = "[live-compact pointer]"

// liveCompactPointerNote 渲染模型可读的指针占位文本。简短、如实、给恢复
// 路径（原文仍在 canonical；需要精确输出就让用户重跑）。占位成本 ~40
// token，相对被删的 ≥8K 忽略不计。
func liveCompactPointerNote(elidedTokens int) string {
	return fmt.Sprintf("%s tool result elided at turn end (live compact, ~%d billed tokens). The verbatim output stays in this session's transcript; re-run the command if the exact output matters.", liveCompactPointerLead, elidedTokens)
}

// liveCompactIsPointerNote reports whether s is already a pointer note.
func liveCompactIsPointerNote(s string) bool {
	return strings.HasPrefix(s, liveCompactPointerLead)
}

// liveCompactContentHash fingerprints a tool result's provider-visible
// Content (sha256[:16]) — the pointer table's matching key. Content, not the
// whole message: the rebuild strip must match by canonical bytes regardless
// of position drift (sanitize/LocalOnly shifts), and a tool result's Content
// is exactly the bytes the lane shed.
// tl1938: normalize invalid UTF-8 to literal U+FFFD before hashing (tl1459F2
// parity) so an entry sealed in memory over Windows GBK bytes still matches
// after a JSONL reload round-trip.
func liveCompactContentHash(content string) string {
	sum := sha256.Sum256([]byte(NormalizeDigestInput(content)))
	return hex.EncodeToString(sum[:16])
}

// liveCompactArmed reports whether the turn-end cut lane may run. Off (the
// shipped default) = the trigger never fires; the settlement is a no-op
// before any snapshot or lock is taken (验收①). 消融总闸同源：压缩实验整体
// 关闭时本道不落刀（ablation 检查在 settlement，与 compactTrigger 同读）。
func liveCompactArmed() bool {
	return config.LiveCompactLive()
}

// liveCompactTurnSettlement is the turn-end trigger, wired at the end of
// Agent.Run. 全部软门槛：任何不满足都安静放弃（切割是可选优化，失败/放弃
// 的代价只是「本轮没省」，下轮末自然重估）——主动通道的放弃不配影响轮次。
//
// 串行与协作（协同点①+④）：
//   - maintaining > 0：官方维护在途，不竞争；
//   - 本回合内装上过官方折叠（冷却窗 1 回合）：本轮末不切；
//   - compactionRunMu.TryLock：与 ranges fold/官方 fold 同锁串行；在途则
//     让路（不阻塞轮次返回），本轮放弃、下轮末重估。
func (a *Agent) liveCompactTurnSettlement(turnStart time.Time) {
	if a == nil || a.sess.conversation == nil {
		return
	}
	if !liveCompactArmed() {
		return
	}
	if a.ablation.Off(ablation.Compaction) {
		return
	}
	if a.maintaining.Load() > 0 {
		return
	}
	// 官方摘要后冷却窗（默认 1 回合）：任何官方折叠在本回合内安装成功
	// （lastCompactionSuccessAt 晚于本回合起点）→ 本轮末不切。防止本地切割
	// 与 LLM compact 同窗竞争（主报告 §三协作约束）。
	if !turnStart.IsZero() && a.sess.lastCompactionSuccessAt.Load() > turnStart.UnixMilli() {
		return
	}
	// 协同点①（硬约束）：与 ranges fold / 官方压缩同锁串行。TryLock 而非
	// Lock：锁被占用说明一个分钟级摘要事务在途，轮末切割绝不排队等它——
	// 放弃本轮，下一轮末重新评估（成本护栏：不因本道拉长轮次收尾）。
	if !a.sess.compactionRunMu.TryLock() {
		slog.Debug("agent: live compact skipped — another compaction transaction holds the run lock")
		return
	}
	defer a.sess.compactionRunMu.Unlock()
	installed, reason := a.liveCompactCutLocked()
	if installed {
		slog.Info("agent: live compact cut installed at turn end",
			"session", a.sessionLogRef(), "reason", reason)
		return
	}
	slog.Debug("agent: live compact declined", "reason", reason)
}

// liveCompactCut is the planner+executor. Caller holds compactionRunMu.
// 返回 (installed, reason)：reason 在放弃出口带机器可读拒因（与 ranges
// foldReport 的失败可见性同纪律），安装出口带刀数摘要。
func (a *Agent) liveCompactCutLocked() (bool, string) {
	if a.svc.prov == nil {
		return false, "no-provider"
	}
	canonical, transcriptVersion := a.sess.conversation.snapshotMessagesVersion()
	a.sess.compactionMu.Lock()
	stateSnapshot := a.sess.compactionState
	startProjectionVersion := stateSnapshot.Projection.ProjectionVersion
	startGeneration := stateSnapshot.Generation
	a.sess.compactionMu.Unlock()
	msgs, onProjection := a.visibleInputForFold(stateSnapshot, canonical, transcriptVersion)
	window := a.effectiveContextWindow()
	if window <= 0 {
		return false, "no-window"
	}
	sourceTokens := a.estimatedVisibleRequestTokens(msgs)
	// 停切线（验收⑤）：视图 ≥ 90%×窗口 → 交官方。这是 dsh bigGate 绝对值
	// 的窗口比例映射——比例制在 128K 窗正常触发、在 1M 窗不过早停。
	if sourceTokens >= int(float64(window)*liveCompactStopLineRatio) {
		return false, "stop-line: view estimate is at or past 90% of the window; recovery belongs to the official compaction lane"
	}
	// 切割地板（验收②/协同点②）：视图里最新一条压缩摘要卡片之后；raw 会话
	// （无卡片）= 系统头之后。IsCompactionSummary 既有识别复用——官方卡片
	// 与 ranges 笔记卡片同为地板，永不被小切卷走。
	floor := a.pinnedPrefixLen(msgs)
	for i := len(msgs) - 1; i >= 0; i-- {
		if isCompactionSummary(msgs[i]) {
			floor = i + 1
			break
		}
	}
	// 保留尾（keepRounds=3，任务 1717 tailTurnBoundary 既有语义）：第 3 新
	// 用户轮的起始消息之前的内容才可切；最近的轮次逐字保留。
	tailBoundary := tailTurnBoundary(msgs, floor)
	if tailBoundary <= floor {
		return false, "empty-window: no completed exchange between the cut floor and the verbatim tail"
	}
	table := a.sess.liveCompactTable.Load()
	existing := map[string]bool{}
	if table != nil {
		for _, e := range table.Entries {
			existing[e.ContentHash] = true
		}
	}
	// 候选：地板→保留尾之间的超大工具结果。已指针化（占位前缀/表内哈希）、
	// LocalOnly、空内容跳过。计价用计费尺（estimatedPromptTokens，tl1395
	// 统一计费尺纪律——协同点③的共享收益尺）。
	var cands []liveCompactCutRecord
	bodyLen := len(stateSnapshot.Projection.Messages)
	for i := floor; i < tailBoundary && i < len(msgs); i++ {
		m := msgs[i]
		if m.Role != provider.RoleTool || m.LocalOnly || m.Content == "" {
			continue
		}
		if liveCompactIsPointerNote(m.Content) {
			continue
		}
		tok := a.estimatedPromptTokens([]provider.Message{m})
		if tok < liveCompactPointerMinTokens {
			continue
		}
		if existing[liveCompactContentHash(m.Content)] {
			continue
		}
		canonicalIdx := -1
		if !onProjection {
			canonicalIdx = i
		} else if i >= bodyLen {
			canonicalIdx = stateSnapshot.Projection.CoveredCount + (i - bodyLen)
		}
		cands = append(cands, liveCompactCutRecord{viewIdx: i, tokens: tok, canonicalIdx: canonicalIdx})
	}
	if len(cands) == 0 {
		return false, "no-candidates: no oversized tool result between the cut floor and the verbatim tail"
	}
	// 单刀组装（验收②）：按视图序贪心累加，累计 ≤ 单刀上限；首个候选单独
	// 超上限时允许它独刀成刀（最大价值目标不因上限报废——上限约束的是
	// 「累计刀量」，不是「单条结果必须 ≤ 上限」）。
	var cut []liveCompactCutRecord
	total := 0
	for _, c := range cands {
		if total > 0 && total+c.tokens > liveCompactCutMaxTokens {
			break
		}
		cut = append(cut, c)
		total += c.tokens
		if total >= liveCompactCutMaxTokens {
			break
		}
	}
	if len(cut) == 0 {
		return false, "no-candidates: candidate pricing produced an empty cut"
	}
	// 阶段 2 接口位：shadow 审计备份（可选件，liveCompactShadowBackupFn）。
	// 阶段 1 形态=审计件未启用，备份成功恒真——切割是投影层操作且原文在
	// canonical，备份只服务审计回查，不是正确性前提（方案 Z：快速重装由
	// 指针表承担）。fail-closed 纪律（验收③）：备份失败=该刀不切+原文保留
	// +熔断跳刀——var 形态让该断言在阶段 1 即可钉死，阶段 2 实现直接换入。
	if err := liveCompactShadowBackupFn(a, cut, canonical, msgs); err != nil {
		return false, "shadow-backup-failed: " + err.Error()
	}
	// 投影体：视图拷贝 + 候选占位。只动 Content/RawContent/ProviderContent
	// 三字段——Role/ToolCallID/Name 原样（工具配对、sanitize、角色门全不
	// 感知）。RawContent 一并清空：投影体是投影侧替身（tl1691 先例），
	// canonical 才是原文权威。
	body := append([]provider.Message(nil), msgs...)
	now := time.Now().UTC()
	for _, c := range cut {
		m := &body[c.viewIdx]
		m.Content = liveCompactPointerNote(c.tokens)
		m.RawContent = ""
		m.ProviderContent = ""
	}
	// 覆盖面：本轮末切割覆盖到 canonical 末尾——保留尾（3 轮）在体内逐字，
	// 后续消息照常 splice。与 ranges fold 同一条 pinned rebase 链。
	covEnd := len(canonical)
	projection, pinnedCheckpoint, err := rebasePinnedContextProjection(projectionMessagesPreservingPinnedContext(body), canonical, covEnd)
	if err != nil {
		return false, "pinned-rebase: " + err.Error()
	}
	if pinnedCheckpoint {
		slog.Warn("agent: live compact kept a pinned-context checkpoint that prevents shrinking", "trigger", CompactionTriggerLiveCompact)
	}
	spliced := append(append([]provider.Message(nil), projection...), canonical[covEnd:]...)
	projTokens := a.estimatedVisibleRequestTokens(spliced)
	// 收益门（验收②/协同点③共享尺）：净节省（计费尺）低于 minFoldTokens
	// 地板 → 拒装。acceptCheckpointCandidate 复用——「投影必须真缩小」对
	// 所有触发源一视同仁。
	if err := a.acceptCheckpointCandidate(CompactionTriggerLiveCompact, sourceTokens, projTokens); err != nil {
		return false, "below-economics-floor: " + err.Error()
	}
	if sourceTokens-projTokens < minFoldTokens {
		return false, fmt.Sprintf("below-savings-floor: net savings %d < %d", sourceTokens-projTokens, minFoldTokens)
	}
	// 指针表（方案 Z 持久化半边）：新条目 + 硬帽淘汰 + 计数。先 Store 内存
	// 权威副本再 commit——commit 的 summaryProjectionState 会把最新表带进
	// sidecar（协同点③合并记账）；commit 若输掉 CAS 竞态，表条目仍是
	// canonical 内容事实，下次安装照常携带，无害。
	newTable := &LiveCompactTable{UpdatedAt: now}
	if table != nil {
		newTable.Entries = append(newTable.Entries, table.Entries...)
		newTable.CutCount = table.CutCount
		newTable.ElidedTotal = table.ElidedTotal
	}
	for _, c := range cut {
		m := msgs[c.viewIdx]
		newTable.Entries = append(newTable.Entries, LiveCompactEntry{
			CanonicalIndex: c.canonicalIdx,
			ContentHash:    liveCompactContentHash(m.Content),
			ToolName:       m.Name,
			ElidedTokens:   c.tokens,
			CreatedAt:      now,
		})
		newTable.ElidedTotal += c.tokens
	}
	// CutCount 记「安装成功的切割操作数」（一次轮末结算=一刀，含多个条目），
	// 与 dsh「多刀单记」对齐；条目级收益由 ElidedTotal 承载。
	newTable.CutCount++
	if overflow := len(newTable.Entries) - liveCompactTableMaxEntries; overflow > 0 {
		newTable.Entries = append([]LiveCompactEntry(nil), newTable.Entries[overflow:]...)
	}
	a.sess.liveCompactTable.Store(newTable)
	inputHash := providerVisibleFingerprint(modelInputMessages(msgs))
	outputHash := providerVisibleFingerprint(modelInputMessages(spliced))
	if _, err := a.commitSummaryProjection(summaryProjectionCommit{
		canonical: canonical, fold: nil, projected: projection,
		transcriptVersion: transcriptVersion, projectionVersion: startProjectionVersion,
		generation: startGeneration, activeTurn: a.activeTurnCreatedAt.Load(),
		trigger: CompactionTriggerLiveCompact,
		summary: "", inputHash: inputHash, outputHash: outputHash,
		sourceTokens: sourceTokens, projectionTokens: projTokens, covered: covEnd,
		result: foldSummary{Mode: CompactionModeLiveCut, FoldTokens: total},
	}); err != nil {
		slog.Info("agent: live compact lost the checkpoint race", "err", err)
		return false, "checkpoint-race: " + err.Error()
	}
	// 观测面（Non-goal: 不做日志 UI——不发 Started/Done 事件卡片）：telemetry
	// Notice + tl1837 metrics 侧车 + 一行 slog。RequestCount=0=零 provider
	// 花费（tl1691 pointer lane 同语义）。metrics 记账走 ranges_fold kind
	// （同为小段折叠观测族），Trigger=live_compact 归因。
	a.emitCompactionTelemetry(CompactionTelemetry{
		Trigger: CompactionTriggerLiveCompact, CacheState: a.CacheState(), Mode: CompactionModeLiveCut,
		SourceTokens: sourceTokens, ProjectionTokens: projTokens,
		FoldTokens:    total,
		UserTurnsKept: recentTailMaxTurns,
	})
	a.recordCompactMetrics(CompactMetricsRecord{
		Kind: compactMetricsKindRangesFold, Trigger: CompactionTriggerLiveCompact,
		SourceTokens:     sourceTokens,
		FoldTokens:       total,
		ProjectionTokens: projTokens,
		Reason: fmt.Sprintf("live_cut=%d cuts_total=%d elided_total=%d",
			len(cut), newTable.CutCount, newTable.ElidedTotal),
	})
	return true, fmt.Sprintf("cut=%d elided=%d tokens (source %d -> projected %d)", len(cut), total, sourceTokens, projTokens)
}

// liveCompactShadowBackupFn is the phase-2 seam for the shadow audit backup
// (可选件). The audit copy is never a correctness precondition (方案 Z — the
// pointer table owns fast re-install; the canonical transcript owns the
// verbatim bytes), so a DISABLED audit cannot fail a cut. 阶段 2 已落地
// fail-closed 熔断（验收③，live_compact_shadow.go）：写失败返回非 nil →
// liveCompactCutLocked 放弃该刀 + 进程级熔断跳刀。Var, not method: tests
// pin the fail-closed contract by injection.
var liveCompactShadowBackupFn = liveCompactShadowBackupImpl

// liveCompactCutRecord is one planned pointerization: the view slot, its
// billing-ruler size, and the best-effort canonical address (exact only for
// the uncovered canonical tail; -1 inside a projection body whose shape
// cannot reconstruct the position — hash matching owns correctness).
type liveCompactCutRecord struct {
	viewIdx      int
	tokens       int
	canonicalIdx int
}

// liveCompactStrip is the 方案 Z strip: replace canonical-origin tool
// results that the pointer table already shed with their pointer notes.
// Mounted at the TWO summary-input construction points (summaryRequest for
// every digest/note request shape; renderTranscript for the slim transcript
// form) — the fold input never re-carries a shed payload, which is what makes
// a post-invalidation rebuild inherit the lane's work (验收⑧ 方案 Z 核心断言).
//
// Matching is BY CONTENT HASH (never by position): sanitize/LocalOnly drift
// cannot mis-strip, and a stale table entry whose canonical bytes no longer
// exist simply matches nothing (验收⑨ fail-closed 不放宽——本函数不参与任何
// 有效性判定). Table empty (off / never cut) = pure skip: 验收⑥ tl1875
// 剥离管线与全部既有路径零影响。
func liveCompactStrip(table *LiveCompactTable, region []provider.Message) []provider.Message {
	if table == nil || len(table.Entries) == 0 {
		return region
	}
	shed := make(map[string]LiveCompactEntry, len(table.Entries))
	for _, e := range table.Entries {
		shed[e.ContentHash] = e
	}
	out := region
	changed := false
	for i := range out {
		m := &out[i]
		if m.Role != provider.RoleTool || m.Content == "" || liveCompactIsPointerNote(m.Content) {
			continue
		}
		if e, ok := shed[liveCompactContentHash(m.Content)]; ok {
			if !changed {
				out = append([]provider.Message(nil), region...)
				changed = true
			}
			note := liveCompactPointerNote(e.ElidedTokens)
			m = &out[i]
			m.Content = note
			m.RawContent = ""
			m.ProviderContent = ""
		}
	}
	return out
}

// liveCompactStripRegion is the agent-bound wrapper the summary-input points
// call.
func (a *Agent) liveCompactStripRegion(region []provider.Message) []provider.Message {
	if a == nil {
		return region
	}
	return liveCompactStrip(a.sess.liveCompactTable.Load(), region)
}

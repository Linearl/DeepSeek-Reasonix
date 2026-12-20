package agent

// tl1787 件3/B：改写前备份（*.pre-repair-*）的历史合并回主线——「折叠/改写
// 掉的历史不因删除唯一化而永久丢失」的执行核。
//
// 复用 1.34 合并体系的既有原语（promote 前缀接回同一族，不造新机制）：
// 	prefixGapForMessages	——按轮次对齐找外部副本里主线缺失的独有前缀
// 	                          （SessionContentPrefixGap 的核心，前导 system
// 	                          裁剪后直接复用，见 GraftSessionExternalPrefix
// 	                          注释的实测修正）
// 	graftPrefixOntoLines	——逐字节只增不改地拼回主线头部（system 前导之后）
// 	compactSessionEventLog	——graft 后消息索引整体位移，事件日志折叠为一条
// 	                          replace 记录（promote-prefix-graft 同款理由标记）
// 与 promote 的差别只有一点：promote 先换身份再接回落败链前缀，这里主线
// 身份不动、只把外部转录（备份内 <stem>.jsonl）的独有历史接回来——备份树
// 永不作为会话加载的约束原样保留（备份只被当数据读，LoadSessionContentSnapshot
// 与 PreviewRecoveryChain 的只读面同一原语）。
//
// 纯本地数据操作，全程零 LLM 调用（tl1787 功能定稿 B 的判据）。折叠场景
// （ABCD→折叠→ED→EDFG）下：主线=折叠摘要+新消息，备份=折叠前全文，graft
// 把备份里主线不认识的轮次接回主线头部 → 恢复「旧史在前、新史在后」的可查
// 完整历史。
//
// 加锁与失败语义：主线转录持 SessionRemovalGuard（promote 同款——运行时
// 写入面与删除链在 guard 上互斥）；任一侧快照装载失败=拒绝（damaged log
// 不得产生合并决策，promote 同一 fail-closed 纪律原样继承）。

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// RepairRecordAnchorForBackup is the single lookup for the repair-record
// anchor: the first record in mainPath's repair log whose BackupDir names
// backupDir, as unix seconds (ok=false when the log has no matching record or
// its timestamp is unparsable). 单一真相源：desktop 的拼接预览锚读数与自动拼
// 接 pass 的改写锚、以及 tl2003 合并扫描的转正锚共用本读取，防止三条触发路
// 径的锚判定漂移。
func RepairRecordAnchorForBackup(mainPath, backupDir string) (int64, bool) {
	if strings.TrimSpace(backupDir) == "" {
		return 0, false
	}
	target := filepath.Clean(backupDir)
	records, err := ListSessionRepairRecordsFor(mainPath)
	if err != nil {
		return 0, false
	}
	for _, rec := range records {
		if rec.BackupDir == "" || filepath.Clean(rec.BackupDir) != target {
			continue
		}
		at, perr := time.Parse(time.RFC3339, strings.TrimSpace(rec.At))
		if perr != nil {
			break // 首个命中记录时间不可解析：如实报无锚（desktop 同语义）
		}
		return at.Unix(), true
	}
	return 0, false
}

// preRepairRebuildAnchor 是 tl2003 验收①的转正锚读数：backupDir 必须是
// "<stem>.pre-repair-<UTC紧凑时间>" 目录形态、其修复记录锚存在于 mainPath
// 的 repairlog（RepairRecordAnchorForBackup）、且备份目录 stamp 不晚于锚点
// （时间线一致——与拼接判据形态③b 同一纪律）。三证齐才承认「这份备份就是
// 本主线被换下的前身」。
func PreRepairRebuildAnchor(mainPath, backupDir string) (int64, bool) {
	name := filepath.Base(filepath.Clean(backupDir))
	idx := strings.LastIndex(name, store.SessionPreRepairBackupSuffix)
	if idx <= 0 {
		return 0, false
	}
	stamp := name[idx+len(store.SessionPreRepairBackupSuffix):]
	stampTime, perr := time.Parse("20060102T150405", stamp)
	if perr != nil {
		return 0, false // stamp 形态未知：无法证伪时间线，fail-closed
	}
	anchorAt, ok := RepairRecordAnchorForBackup(mainPath, backupDir)
	if !ok {
		return 0, false
	}
	if stampTime.After(time.Unix(anchorAt, 0)) {
		return 0, false // 备份晚于它自己的修复记录：时间线不一致
	}
	return anchorAt, true
}

// kinshipOK is the tl2004 lineage-shape check: backupDir must be a
// "<stem>.pre-repair-<UTC compact>" directory whose stem equals the main
// path's stem and whose stamp parses. This is the lineage *claim* only —
// admission still requires the content-level checks in kinshipAdmissionVeto,
// so a same-shaped directory holding an unrelated conversation never merges
// on the claim alone (验收⑤). Fail-closed: an unparsable stamp means the
// directory was not created by the backup mechanism's naming shape.
func kinshipOK(mainPath, backupDir string) bool {
	name := filepath.Base(filepath.Clean(backupDir))
	idx := strings.LastIndex(name, store.SessionPreRepairBackupSuffix)
	if idx <= 0 {
		return false
	}
	stamp := name[idx+len(store.SessionPreRepairBackupSuffix):]
	if _, err := time.Parse("20060102T150405", stamp); err != nil {
		return false
	}
	return name[:idx] == sessionFileStem(mainPath)
}

// kinshipAnchorContradicted reports whether the main line's repair log names
// this backup directory yet the anchor verdict fails (stamp newer than the
// logged moment, or an unparsable log time). A record naming the directory is
// proof the backup mechanism once held *this* directory; the anchor failing
// after that means the directory's stamp no longer fits its own registration —
// the contents were swapped or the name forged. The kinship channel treats
// that as a veto (fail-closed); a log with no record for the directory at all
// (the unanchored legacy shape) is not a contradiction.
func kinshipAnchorContradicted(mainPath, backupDir string) bool {
	records, err := ListSessionRepairRecordsFor(mainPath)
	if err != nil {
		return false // log unreadable: no evidence either way, kinship may proceed to content checks
	}
	mentioned := false
	for _, rec := range records {
		if rec.BackupDir == "" || filepath.Clean(rec.BackupDir) != filepath.Clean(backupDir) {
			continue
		}
		mentioned = true
		break
	}
	if !mentioned {
		return false
	}
	_, anchored := PreRepairRebuildAnchor(mainPath, backupDir)
	return !anchored
}

// kinshipAdmissionVeto runs the content-level admission checks for the
// tl2004 kinship channel (方案一第2条：准入条件，防误合):
//
//  1. message-id disjointness — a message id present on both sides names the
//     same transcript identity; on a zero-content-overlap pair (the only way
//     this channel is reached) any id intersection means the two sides carry
//     *different content under the same id*, and merging would put duplicate
//     ids into one transcript. Refused with the conflicting ids listed in the
//     detail (验收②).
//  2. splice-point timeline sanity — when both sides carry CreatedAt stamps,
//     the backup's last message must not be newer than the main line's first
//     historical message: the merge puts the backup chain *before* the main
//     line, and a backup that starts where the main line ends is not a
//     displaced predecessor. Missing stamps (legacy lines) skip the check —
//     metadata absence never rejects a genuine backup.
//
// reason codes: "kinship-id-conflict", "kinship-timeline-conflict".
func kinshipAdmissionVeto(ownerTrim, backupTrim []provider.Message) (reasonCode, detail string, veto bool) {
	ownerIDs := make(map[string]struct{})
	for _, m := range ownerTrim {
		if m.ID != "" {
			ownerIDs[m.ID] = struct{}{}
		}
	}
	if len(ownerIDs) > 0 {
		conflicts := make([]string, 0, 4)
		seen := make(map[string]struct{}, 4)
		for _, m := range backupTrim {
			if m.ID == "" {
				continue
			}
			if _, hit := ownerIDs[m.ID]; !hit {
				continue
			}
			if _, dup := seen[m.ID]; dup {
				continue
			}
			seen[m.ID] = struct{}{}
			conflicts = append(conflicts, m.ID)
			if len(conflicts) >= 8 {
				break
			}
		}
		if len(conflicts) > 0 {
			return "kinship-id-conflict", fmt.Sprintf(
				"the backup and the main line share message ids with different content; merging would duplicate transcript identities — conflicting ids (up to 8): %s",
				strings.Join(conflicts, ", ")), true
		}
	}
	if len(backupTrim) > 0 && len(ownerTrim) > 0 {
		backupLast := backupTrim[len(backupTrim)-1].CreatedAt
		ownerFirst := ownerTrim[0].CreatedAt
		if backupLast > 0 && ownerFirst > 0 && backupLast > ownerFirst {
			return "kinship-timeline-conflict", fmt.Sprintf(
				"the backup's last message (%d) is newer than the main line's first historical message (%d); a displaced predecessor cannot start where the main line ends",
				backupLast, ownerFirst), true
		}
	}
	return "", "", false
}

// ExternalPrefixGraftStatus is the three-state dry-run verdict for merging an
// external pre-repair backup transcript back onto its live main line.
type ExternalPrefixGraftStatus string

const (
	// ExternalPrefixGraftMergeable means the backup holds unique leading turns
	// that can be grafted onto the main line.
	ExternalPrefixGraftMergeable ExternalPrefixGraftStatus = "mergeable"
	// ExternalPrefixGraftCovered means the main line already contains all turns
	// in the backup (idempotent merged=false exit).
	ExternalPrefixGraftCovered ExternalPrefixGraftStatus = "covered"
	// ExternalPrefixGraftBlocked means merging is refused (unreadable/damaged/
	// dirty snapshot or unrelated chains).
	ExternalPrefixGraftBlocked ExternalPrefixGraftStatus = "blocked"
)

// ExternalPrefixGraftPlan is the strictly read-only dry-run verdict shared by
// PlanGraftSessionExternalPrefix (scanner) and GraftSessionExternalPrefix
// (executor). Sharing one decision function guarantees scan verdicts and actual
// merge outcomes stay 1:1 consistent.
type ExternalPrefixGraftPlan struct {
	Status        ExternalPrefixGraftStatus
	Grafted       int
	ForkIndex     int
	OwnerMessages int
	Degraded      string
	Side          string // "owner" | "backup" | "both" | ""
	ReasonCode    string // "owner-damaged" | "backup-damaged" | "owner-dirty" | ... | "unrelated"
	ReasonDetail  string
	// Kinship (tl2004) reports that the mergeable verdict came from the
	// directory-kinship channel rather than content overlap or the repair
	// anchor: the backup directory itself ("<stem>.pre-repair-<stamp>", same
	// stem, parsable stamp) is the lineage proof, and the content-level
	// admission checks (message-id disjointness + splice-point sanity) passed.
	// The desktop preview uses it to phrase the splice point (whole chain
	// prepends at the head) instead of the prefix-gap wording.
	Kinship bool

	gapMessages []provider.Message
}

// PlanGraftSessionExternalPrefix evaluates mergeability of externalTranscript
// into mainPath strictly read-only (zero writes, zero locks), using the exact
// same snapshot + gap decision core as GraftSessionExternalPrefix.
func PlanGraftSessionExternalPrefix(mainPath, externalTranscript string) ExternalPrefixGraftPlan {
	return planGraftSessionExternalPrefix(mainPath, externalTranscript)
}

func combineSideReasonCode(ownerCode, backupCode string) (side, reasonCode string) {
	switch {
	case ownerCode != "" && backupCode != "":
		if ownerCode == backupCode {
			return "both", "both-" + ownerCode
		}
		return "both", "both-refused"
	case ownerCode != "":
		return "owner", "owner-" + ownerCode
	case backupCode != "":
		return "backup", "backup-" + backupCode
	default:
		return "", ""
	}
}

func planGraftSessionExternalPrefix(mainPath, externalTranscript string) ExternalPrefixGraftPlan {
	plan := ExternalPrefixGraftPlan{ForkIndex: -1}
	// tl1918: 复用 readPrepairSpliceSideCoded（与 prepair_splice.go 同源的消费侧读道）
	// ——严格快照优先，失败后仅放行经 SHA-256 确定性自证的 load-time 格式迁移
	// （LPC / NormalizeSession），eventLogDamaged / 损坏不可读 / digest 失败继续
	// 100% fail-closed（tl1315 严格快照一字不动，GC/catalog 清理授权不受影响）。
	// 拒绝时点名侧别（main line / backup）与原因归因，消除诊断盲点。
	canonical, ownerRead, ownerRefusal, ownerCode := readPrepairSpliceSideCoded(mainPath)
	copied, backupRead, backupRefusal, backupCode := readPrepairSpliceSideCoded(externalTranscript)
	if ownerRead == spliceReadRefused || backupRead == spliceReadRefused {
		side, reasonCode := combineSideReasonCode(ownerCode, backupCode)
		plan.Status = ExternalPrefixGraftBlocked
		plan.Side = side
		plan.ReasonCode = reasonCode
		plan.ReasonDetail = fmt.Sprintf("content snapshot unavailable; the merge decision needs both sides readable (%s): %s",
			spliceRefusalReason(ownerRefusal, backupRefusal), mainPath)
		return plan
	}
	ownerTrim := trimLeadingSystemMessages(canonical.messages)
	backupTrim := trimLeadingSystemMessages(copied.messages)
	gap := prefixGapForMessages(ownerTrim, backupTrim)
	if !gap.HasForkPoint() {
		// tl1918 消费侧兼容：当所有重合轮次均因 Diet strip_images 把 data-URL
		// 替换为 sha8 占位导致逐字节指纹失配时，经 SHA-256 shortSHA8 密码学
		// 等价证明恢复真实分叉点（无关/篡改链仍返回 ForkIndex=-1 拒绝）。
		gap = prefixGapForMessagesDietStripEquiv(ownerTrim, backupTrim)
	}
	if !gap.HasForkPoint() {
		// tl2003 验收①/②（合并死局解锁）：promote「备份+主线重建」产出的
		// 备份与重建主线无任何内容连续性（重建链=分叉时的新对话，备份=被换
		// 下的旧真身），上面的纯内容判据必然 unrelated——但 promote 落定的
		// 修复记录锚（save_recovery_lifecycle_1352.go 转正事务写入）证明这
		// 份备份就是本主线被换下的前身。凭锚整链前接（拼接点 0，与拼接判据
		// 形态③b 折叠续接同一语义）：备份全部历史接回主线头部。无锚（含
		// 时间线不一致）保持 unrelated fail-closed——无关/篡改链的保护不放松。
		if anchorAt, anchored := PreRepairRebuildAnchor(mainPath, filepath.Dir(externalTranscript)); anchored && len(backupTrim) > 0 {
			plan.ForkIndex = 0
			plan.Status = ExternalPrefixGraftMergeable
			plan.Grafted = len(backupTrim)
			plan.gapMessages = backupTrim
			plan.Degraded = spliceDegradedSides(ownerRead, backupRead)
			plan.ReasonDetail = fmt.Sprintf("promote repair anchor at %d ties this backup to the main line's rebuild; the displaced chain prepends at the head", anchorAt)
			return plan
		}
		// tl2004 验收①/⑤（血缘合并识别）：锚通道之上再加血缘通道——目录名
		// "<stem>.pre-repair-<UTC紧凑时间>"（同 stem、stamp 可解析）本身就是
		// 备份机制的血缘声明（backupSessionFiles/promote 归档的唯一命名形态），
		// 不依赖 repairlog 锚（存量备份无锚：锚通道是 tl2003 修复后才有的，
		// 存量现场靠本通道解锁）。fail-closed 否决：repairlog 有本目录的登记
		// 但锚判不成立（备份 stamp 晚于登记时刻/登记时间不可解析）=目录在登
		// 记后被换过内容或伪造——篡改嫌疑，血缘通道不放行（tl2003 对偶现场）。
		// 血缘不是无条件放行：内容级校验（消息 id 零冲突 + 衔接点时间线自洽）
		// 是准入条件——非 pre-repair 关系的同名目录（手工伪造/同名误配）在
		// 这里被拦下，真无关对话的保护不放松。
		if kinshipOK(mainPath, filepath.Dir(externalTranscript)) &&
			!kinshipAnchorContradicted(mainPath, filepath.Dir(externalTranscript)) &&
			len(backupTrim) > 0 && len(ownerTrim) > 0 {
			if code, detail, veto := kinshipAdmissionVeto(ownerTrim, backupTrim); veto {
				plan.Status = ExternalPrefixGraftBlocked
				plan.Side = "both"
				plan.ReasonCode = code
				plan.ReasonDetail = detail
				return plan
			}
			plan.ForkIndex = 0
			plan.Status = ExternalPrefixGraftMergeable
			plan.Grafted = len(backupTrim)
			plan.gapMessages = backupTrim
			plan.Kinship = true
			plan.Degraded = spliceDegradedSides(ownerRead, backupRead)
			plan.ReasonDetail = "pre-repair directory kinship ties this backup to the main line; the displaced chain prepends at the head (content-level admission checks passed)"
			return plan
		}
		// 备份与主线无任何交点：两条无关链，把整份备份接进主线上是破坏性的
		// （promote 的 HasForkPoint 判据同语义）。
		plan.Status = ExternalPrefixGraftBlocked
		plan.Side = "both"
		plan.ReasonCode = "unrelated"
		plan.ReasonDetail = "the backup shares no history with this session; merging unrelated chains is refused"
		return plan
	}
	degraded := spliceDegradedSides(ownerRead, backupRead)
	plan.ForkIndex = gap.ForkIndex
	plan.OwnerMessages = canonical.Len()
	plan.Degraded = degraded
	if len(gap.Messages) == 0 {
		// 主线已包含备份全部轮次：无事可做（幂等出口，merged=false）。
		plan.Status = ExternalPrefixGraftCovered
		return plan
	}
	plan.Status = ExternalPrefixGraftMergeable
	plan.Grafted = len(gap.Messages)
	plan.gapMessages = gap.Messages
	return plan
}

// GraftExternalPrefixReport 是一次外部前缀接回的读数：接回多少条、分叉点、
// 合并后主线条数——「合并后历史可查」的对屏核对数（tl1787 验收4）。
type GraftExternalPrefixReport struct {
	// Grafted 是实际接回主线的消息条数（0 = 主线已包含全部，无事可做）。
	Grafted int `json:"grafted"`
	// ForkIndex 是备份侧的分叉消息偏移（-1 = 备份与主线无任何交点——两条
	// 无关链，接回被拒绝；与 promote 的 HasForkPoint 语义一致）。
	ForkIndex int `json:"forkIndex"`
	// AfterMessages 是合并后主线的消息总数。
	AfterMessages int `json:"afterMessages"`
}

// GraftSessionExternalPrefix 把 externalTranscript（改写前备份内的主线转录）
// 里 canonical 主线缺失的独有前缀接回 canonical 头部。只增不改：主线既有行
// 逐字节保留；接回后事件日志折叠为一条 replace 记录、listing 元数据
// （preview/轮次）经 UpdateSessionMeta 刷新——清单面与内容面同步成真。
//
// 前导裁剪（tl1787 实测修正）：gap 计算前把两侧快照的前导 system 消息裁掉
// （trimLeadingSystemMessages）——身份前导不是历史。不裁的真实形态（
// 20261123 诊断）：turnsOf 把前导 sys 组当首个轮次，宿主与备份的 sys 指纹
// 相同 → 首轮即判 present → gap 恒空（forkIndex=0），折叠历史永远接不回。
// graftPrefixOntoLines 本就把 system 行留在主线头部（插入点在其后），裁剪
// 与接回执行核的既有假设一致。
func GraftSessionExternalPrefix(mainPath, externalTranscript string) (GraftExternalPrefixReport, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(mainPath, "..") {
		return GraftExternalPrefixReport{}, fmt.Errorf("invalid path %q: traversal not allowed", mainPath)
	}
	if strings.Contains(externalTranscript, "..") {
		return GraftExternalPrefixReport{}, fmt.Errorf("invalid path %q: traversal not allowed", externalTranscript)
	}
	report := GraftExternalPrefixReport{ForkIndex: -1}
	plan := planGraftSessionExternalPrefix(mainPath, externalTranscript)
	if plan.Status == ExternalPrefixGraftBlocked {
		return report, errors.New(plan.ReasonDetail)
	}
	if plan.Status == ExternalPrefixGraftCovered {
		report.ForkIndex = plan.ForkIndex
		report.AfterMessages = plan.OwnerMessages
		return report, nil
	}
	degraded := plan.Degraded

	guard, err := TryAcquireSessionRemovalGuard(mainPath)
	if err != nil {
		return report, err
	}
	defer guard.Release()

	legacyMeta, _, err := LoadBranchMeta(mainPath)
	if err != nil {
		return report, err
	}

	raw, err := os.ReadFile(mainPath)
	if err != nil {
		return report, err
	}
	mergedLines, err := graftPrefixOntoLines(splitTranscriptLines(raw), plan.gapMessages)
	if err != nil {
		return report, err
	}
	// tl2366: 前插覆盖重锚 — 同一原子事务里平移 covered 声明 N→N+K 并累计
	// 前插声明。否则 canonical 恢复吞前插块+旧段重放+假绿校验（诊断 §4.5）。
	mergedLines, reanchored := reanchorSummaryCoverageLines(mergedLines, len(plan.gapMessages))
	if err := atomicWriteFileContext(context.Background(), mainPath, "external-prefix-graft", "transcript.external-prefix-graft", joinTranscriptLines(mergedLines), 0o600, true); err != nil {
		return report, err
	}
	mergedMsgs, err := decodeTranscriptMessages(mergedLines)
	if err != nil {
		return report, err
	}
	digest, _, err := digestAndSizeSessionMessages(mergedMsgs)
	if err != nil {
		return report, err
	}
	// 事件日志按消息索引记条目，graft 让全部既有索引位移——折叠为一条
	// replace 记录既是修正也是既有机制（promote-prefix-graft 同款）。
	if err := compactSessionEventLog(mainPath, mergedMsgs, digest, legacyMeta.Revision, "external-prefix-graft"); err != nil {
		return report, err
	}
	// tl2366: 侧车当场迁移 + 写后核对（tl2257 写后核对同族）。侧车在场且能
	// 证明前插形状时立即重锚落盘，不等下次打开的读路径迁移；核对只观测，
	// 失败降级为历史样本形态（读侧痕迹门兜底）。
	migrateSidecarForGraft(mainPath, mergedMsgs, len(plan.gapMessages))
	auditGraftSummaryReanchor(mainPath, len(plan.gapMessages))
	slog.Info("graft: summary coverage re-anchored",
		"main", mainPath, "prepended", len(plan.gapMessages), "wrappers", reanchored)
	// tl1919: graft 原地改写转录后清理该路径的内存快照缓存，避免紧接其后的
	// dry-run 复扫（徽章刷新）或二次点击读到合并前的陈旧 RAM 缓存。
	invalidateContentSnapshotCache(mainPath)
	// listing 元数据与内容同步：graft 把更老的轮次接回开头，首条用户消息
	// 与轮次计数都变了——preview/turns 经 UpdateSessionMeta 刷新（listing
	// 面、picker 面不再陈旧；model 空串=保留原值）。
	if err := UpdateSessionMeta(mainPath, "", externalGraftPreview(mergedMsgs), len(turnsOf(mergedMsgs)), true); err != nil {
		// 元数据刷新失败不回滚内容（内容已落盘且自洽），如实上抛让调用方
		// 决定呈现；与 promote「catalog 刷新失败只记 skipped」同一口径。
		slog.Warn("graft: listing meta refresh failed", "main", mainPath, "err", err)
		return GraftExternalPrefixReport{Grafted: len(plan.gapMessages), ForkIndex: plan.ForkIndex, AfterMessages: len(mergedMsgs)}, nil
	}
	slog.Info("graft: external backup prefix merged onto the main line",
		"main", mainPath, "messages", len(plan.gapMessages), "forkIndex", plan.ForkIndex, "degraded", degraded)
	return GraftExternalPrefixReport{Grafted: len(plan.gapMessages), ForkIndex: plan.ForkIndex, AfterMessages: len(mergedMsgs)}, nil
}

// prefixGapForMessagesDietStripEquiv is the consumer-side Diet strip_images
// fallback for GraftSessionExternalPrefix when exact prefixGapForMessages finds
// no fork point because every overlapping turn carries an image stripped to its
// deterministic shortSHA8 placeholder. It does NOT modify prefixGapForMessages
// itself; only messages proven equivalent by messagesDietStripEquivalent
// (bit-identical after deterministic stripMessageImages AND paired data-URL <->
// exact sha8 placeholder) may establish a fork point.
func prefixGapForMessagesDietStripEquiv(winner, copy []provider.Message) PrefixGap {
	stripKnown := make(map[string][]provider.Message)
	for _, m := range winner {
		if !messageHasDataOrStrippedImage(m) {
			continue
		}
		norm := stripMessageImages([]provider.Message{m})[0]
		if sfp := messageFingerprint(norm); sfp != "" {
			stripKnown[sfp] = append(stripKnown[sfp], m)
		}
	}
	if len(stripKnown) == 0 {
		return PrefixGap{Messages: copy, ForkIndex: -1}
	}
	turns := turnsOf(copy)
	messageOffset := 0
	for turnIndex, turn := range turns {
		present := false
		for _, m := range turn {
			if !messageHasDataOrStrippedImage(m) {
				continue
			}
			norm := stripMessageImages([]provider.Message{m})[0]
			if sfp := messageFingerprint(norm); sfp != "" {
				for _, cand := range stripKnown[sfp] {
					if messagesDietStripEquivalent(cand, m) {
						present = true
						break
					}
				}
			}
			if present {
				break
			}
		}
		if present {
			return PrefixGap{Messages: flattenTurns(turns[:turnIndex]), ForkIndex: messageOffset}
		}
		messageOffset += len(turn)
	}
	return PrefixGap{Messages: flattenTurns(turns), ForkIndex: -1}
}

// trimLeadingSystemMessages 裁掉快照开头的 system 消息（身份前导）：gap 对
// 齐、known 集合都只在「历史」面上计算。与 leadingSystemLineCount（行形态，
// graftPrefixOntoLines 的插入点）同一语义的消息形态。
func trimLeadingSystemMessages(msgs []provider.Message) []provider.Message {
	i := 0
	for i < len(msgs) && msgs[i].Role == provider.RoleSystem {
		i++
	}
	return msgs[i:]
}

// externalGraftPreview 取合并后内容的首条用户消息做 listing 预览（graft 把
// 更老的轮次接回开头，对话开场白随之变化）；取数走 UserMessageText（显示面
// 同一原语：RawContent 优先、回退 wrapper 剥离）。找不到用户消息时回空串
// （UpdateSessionMeta 原样落空——与零消息会话的既有形态一致）。
func externalGraftPreview(msgs []provider.Message) string {
	for _, m := range msgs {
		if m.Role == provider.RoleUser {
			if text := strings.TrimSpace(UserMessageText(m)); text != "" {
				return text
			}
		}
	}
	return ""
}

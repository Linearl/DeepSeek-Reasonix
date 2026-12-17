package agent

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"reasonix/internal/store"
)

// tl1352 A/B：recovery 副本生命周期的两个收口。
//
// 现场（20261031，tl1352）：主会话文件 mtime 停更两天，活跃写入落在
// recovery-*.jsonl 副本上，一晚 fork 出 6 个副本（副本风暴）。
//   A（副本转正）：fork 落地后，若两条路径的保存锁都空闲，把副本的转录与
//     自有 sidecar 整体 rename 回主文件名——主文件先经 BackupSessionFiles
//     白名单归档（被逐下的盘上字节零丢失），副本随之消失，活跃写入回到
//     「主文件即权威」的不变量上。
//   B（fork 总量闸）：每个 logical topic（剥到非副本根 stem）生命周期内
//     现存副本数 ≥ SnapshotForkQuotaPerTopic 时拒绝再 fork，由调用方强制
//     adopt 盘上转录并 fail-loud——副本风暴的硬上限。

// SnapshotForkQuotaPerTopic bounds how many recovery copies one logical topic
// may hold at once (tl1352 B). The third conflict for one topic adopts the
// disk transcript instead of forking a fourth copy.
const SnapshotForkQuotaPerTopic = 2

// promoteStagingSuffix marks a main-side sidecar displaced mid-promotion
// (tl1390). The two-step swap — main sidecar to the staging name first, copy
// sidecar onto the main name second — keeps every original byte reachable
// under a known name until the whole transaction lands, so a failed or
// crashed attempt can roll back or resume without losing anything.
const promoteStagingSuffix = ".promote-staging"

// PromotionStagingTagTimeLayout is the timestamp layout of the tag appended
// after promoteStagingSuffix on an escalated attempt (tl1964). One attempt
// uses a single tag for all sidecars so the round is greppable and the resume
// path can pair every leftover deterministically.
const PromotionStagingTagTimeLayout = "20060102T150405"

// PromotionOption tunes one PromoteRecoveryBranchToMain transaction.
type PromotionOption func(*promotionOptions)

// promotionOptions carries the knobs resolved from PromotionOption values.
type promotionOptions struct {
	// stagingTag: empty = canonical fixed-suffix staging names (zero drift
	// from the tl1390 semantics); non-empty = stage under
	// <name>.promote-staging-<tag> instead. tl1964's name-dodge: when a
	// third-party handle parks on the fixed staging name (the 20261203 field
	// incident), a fresh target name sidesteps the sharing violation without
	// touching any byte.
	stagingTag string
}

// WithStagingTag stages main-side sidecars under a tagged staging name for
// this attempt (tl1964 escalation). The canonical suffix stays the resume
// pairing's first key, so leftovers from both name shapes resume identically.
func WithStagingTag(tag string) PromotionOption {
	return func(o *promotionOptions) { o.stagingTag = strings.TrimSpace(tag) }
}

// stagingNameFor resolves the staging target of one main-side sidecar for
// this attempt.
func stagingNameFor(mainSidecar, tag string) string {
	if tag == "" {
		return mainSidecar + promoteStagingSuffix
	}
	return mainSidecar + promoteStagingSuffix + "-" + tag
}

// isPromoteStagingName reports whether a directory entry name is a staging
// leftover of baseName (canonical fixed suffix, or a tl1964 tagged variant).
func isPromoteStagingName(name, baseName string) bool {
	if name == baseName+promoteStagingSuffix {
		return true
	}
	return strings.HasPrefix(name, baseName+promoteStagingSuffix+"-")
}

// promoteStagingLeftoversByBase groups the staging-name leftovers found in
// dir by the main-side sidecar they displaced (tl1964: the resume path must
// recognize tagged leftovers too, not just the canonical fixed suffix).
// Canonical leftovers sort before tagged ones (prefix < prefix+"-"), and
// tags of one round sort chronologically — restore order is deterministic.
func promoteStagingLeftoversByBase(dir string, bases []string) map[string][]string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	// 目录侧车（inbox/checkpoint/jobs/reminders/image-pack）同样会进换位
	// （20261203 现场的 collab.inbox 正是目录）——按名字配对，不按类型过滤。
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	grouped := make(map[string][]string)
	for _, base := range bases {
		baseName := filepath.Base(base)
		var staged []string
		for _, name := range names {
			if name != baseName && isPromoteStagingName(name, baseName) {
				staged = append(staged, filepath.Join(dir, name))
			}
		}
		if len(staged) > 0 {
			grouped[base] = staged
		}
	}
	return grouped
}

// RecoveryTopicRootID returns the stable logical-topic root of a session path:
// a plain session is its own root; a recovery copy peels every nested
// -recovery-<16 hex> suffix back to the non-recovery stem.
func RecoveryTopicRootID(path string) string {
	if root, ok := RecoveryFilenameRootID(path); ok {
		return root
	}
	return BranchID(path)
}

// RecoveryForkCountForTopic counts the recovery copies on disk that share the
// path's logical topic (excluding the path itself). Disk truth, stable across
// restarts — the 20261031 storm accumulated six copies across writer lanes,
// which an in-process counter would never have seen.
func RecoveryForkCountForTopic(path string) int {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return 0
	}
	root := RecoveryTopicRootID(path)
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	count := 0
	for _, e := range entries {
		if e.IsDir() || !store.IsSessionTranscriptName(e.Name()) {
			continue
		}
		sibling := filepath.Join(dir, e.Name())
		if sibling == path || !LooksLikeRecoveryFilename(sibling) {
			continue
		}
		if RecoveryTopicRootID(sibling) != root {
			continue
		}
		count++
	}
	return count
}

// PromoteRecoveryBranchToMain moves a freshly forked recovery branch back onto
// the main session path (tl1352 A). The main file's current bytes are archived
// first through the BackupSessionFiles allowlist, so the displaced on-disk
// transcript survives byte-for-byte; then the copy's transcript and every
// sidecar it owns rename onto the main names. The transcript renames last: any
// failure before it leaves the copy intact and the caller still bound to it.
//
// Both save-path mutexes (main first, then recovery — a fixed order, so two
// concurrent promoters cannot deadlock) and both compatibility file locks are
// held across the whole swap: in-process writers are excluded by the path
// mutexes, cross-process writers by the file locks. The locks are taken with
// try-lock on the path mutexes — promotion never queues behind a foreground
// save; when either lock is busy the caller stays on the copy.
//
// Main-side sidecars the copy does not own are left in place (never deleted):
// only allowlisted bytes are archived, so deleting outside the allowlist could
// destroy unarchived data. Stale leftovers are inert — the event log, which is
// the authoritative transcript, always renames over.
//
// tl1964: opts may carry WithStagingTag — an escalated retry after repeated
// declined rounds stages under a fresh timestamped target name instead of the
// canonical fixed suffix, so a third-party handle parked on the canonical
// staging name no longer blocks the swap. The resume path below recognizes
// both name shapes.
func PromoteRecoveryBranchToMain(recoveryPath, mainPath string, opts ...PromotionOption) (archived string, err error) {
	recoveryPath = filepath.Clean(strings.TrimSpace(recoveryPath))
	mainPath = filepath.Clean(strings.TrimSpace(mainPath))
	if recoveryPath == "" || mainPath == "" {
		return "", fmt.Errorf("empty session path")
	}
	if recoveryPath == mainPath {
		return "", fmt.Errorf("recovery and main paths are identical")
	}
	if !LooksLikeRecoveryFilename(recoveryPath) {
		return "", fmt.Errorf("recovery path %s does not carry the recovery naming convention", filepath.Base(recoveryPath))
	}
	var resolved promotionOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&resolved)
		}
	}
	unlockMain, ok := tryLockSessionSavePath(mainPath, "recovery:try")
	if !ok {
		return "", fmt.Errorf("main save path busy: %w", ErrSessionFileLockHeld)
	}
	defer unlockMain()
	unlockRecovery, ok := tryLockSessionSavePath(recoveryPath, "recovery:try")
	if !ok {
		return "", fmt.Errorf("recovery save path busy: %w", ErrSessionFileLockHeld)
	}
	defer unlockRecovery()
	unlockMainFile, err := lockSessionFile(mainPath)
	if err != nil {
		return "", fmt.Errorf("lock main session file: %w", err)
	}
	defer unlockMainFile()
	unlockRecoveryFile, err := lockSessionFile(recoveryPath)
	if err != nil {
		return "", fmt.Errorf("lock recovery session file: %w", err)
	}
	defer unlockRecoveryFile()

	// tl1987 进程代际闸：主 lineage 若由更新代际进程落盘，本进程（旧代际）
	// 不得用副本字节整体盖回——这正是 20261203 现场（36828 的 540 旧 lineage
	// 盖回 38624 的 diet 884）的盖写向量。闸在全部锁到手后、任何字节移动前
	// 判定；拒绝是永久语义（进程出生序不可逆），调用方出队、不走重试阶梯。
	if meta, reason := guardLineageGenerationOverwrite(mainPath); reason != "" {
		return "", declineLineageGenerationGuard("promote", mainPath, recoveryPath, meta)
	}

	// 白名单归档先于任何落笔（1116「先备份再动手」同一纪律）。主文件缺席
	// （外部移除现场）时无可归档，直接转正。
	if _, statErr := os.Lstat(mainPath); statErr == nil {
		backupDir, backupErr := BackupSessionFiles(mainPath)
		if backupErr != nil {
			return "", fmt.Errorf("archive main file before promotion: %w", backupErr)
		}
		archived = backupDir
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return "", fmt.Errorf("stat main file: %w", statErr)
	}

	// tl1442-ext（2026-11-07 用户裁决 A）：换位清单从 SessionSidecarFiles 核心
	// 16 件扩到 store.SessionStaticTrashSidecars 全集（telemetry/toolstats/
	// guardian 全家/五个目录）——旧清单转正后把副本的这些侧车留在死 stem 下，
	// 正是本任务要清的残留。这里必须用 static 形态：两条清单按位配对
	// （tl1390 两步换位 + 幂等续跑按索引配对），glob 形态的时间戳目录两侧
	// 数量可以不同，会错位；副本的 pre-repair 目录群在换位落定后单独改嫁。
	recoveryArts := store.SessionStaticTrashSidecars(recoveryPath)
	mainArts := store.SessionStaticTrashSidecars(mainPath)

	// tl1390 ②幂等续跑：上一次转正在换位中途崩溃会留下 .promote-staging 残留。
	// 按三态还原——副本侧车还在 = 配对未完成，原始主字节归还主名（主名已被占
	// 则以现主名为准、丢弃 staging）；副本侧车已不在 = 配对已完成，原始主字节
	// 在本轮白名单归档里，staging 直接丢弃。还原后按全新一轮继续。
	// tl1964：残留名同时认固定后缀与升级轮的时间戳变体（promoteStagingLeftovers
	// 统一枚举、固定名优先、时间戳按序），三态还原语义对两种形态一致。
	leftovers := promoteStagingLeftoversByBase(filepath.Dir(mainPath), mainArts)
	for i := range mainArts {
		for _, staging := range leftovers[mainArts[i]] {
			_, recoveryStillThere := os.Lstat(recoveryArts[i])
			if recoveryStillThere != nil {
				// 副本侧车已不在 = 配对在上次崩溃前已完成；原始主字节在本轮
				// 白名单归档里，staging 退出舞台。
				if rmErr := os.Remove(staging); rmErr != nil {
					slog.Warn("promote: stale staging sidecar could not be removed", "file", staging, "err", rmErr)
				}
				continue
			}
			// 配对未完成：原始主字节归还主名（主名已被占则按现主名为准、丢 staging）。
			if _, mainOccupied := os.Lstat(mainArts[i]); mainOccupied == nil {
				if rmErr := os.Remove(staging); rmErr != nil {
					slog.Warn("promote: stale staging sidecar could not be removed", "file", staging, "err", rmErr)
				}
				continue
			}
			if err := os.Rename(staging, mainArts[i]); err != nil {
				return "", fmt.Errorf("resume staged sidecar %s: %w", filepath.Base(staging), err)
			}
			// 主名已归还；同侧车若还有变体残留，本轮即走上面「主名被占→丢弃」
			// 分支收掉，不留到下轮。
		}
	}

	// tl1390 ①②：Windows 上 rename/replace 要求源与目标都没有未关句柄
	// （Go 的 os.Open 共享模式不含 FILE_SHARE_DELETE，MoveFileEx 拿不到
	// DELETE 权限即 "being used by another process"——2026-11-04 事故的永久
	// declined 机制）。换位用两步：主侧车先挪 staging 名、副本侧车再落主名。
	// 任何一步失败都整笔回滚（副本侧车退回副本名、staging 归还主名），主侧车
	// 字节自始至终以原名或 staging 名可达——绝不留下 meta/events 已搬主名而
	// turns.jsonl 卡住的半搬现场（该现场正是「event log vanished」WARN 与每
	// 30 秒 declined 伴生的来源，tl1313 的 vanished 哨兵因此免加抑制开关）。
	type movedSidecar struct {
		recovery, main, staging string
	}
	var moved []movedSidecar
	rollback := func(cause error, what string) error {
		for j := len(moved) - 1; j >= 0; j-- {
			p := moved[j]
			if err := os.Rename(p.main, p.recovery); err != nil {
				slog.Error("promote: rollback of promoted sidecar failed; file stays on the main name",
					"file", p.main, "err", err)
				continue // 主名被占时 staging 也还不了；两处都大声留痕
			}
			if p.staging != "" {
				if err := os.Rename(p.staging, p.main); err != nil {
					slog.Error("promote: rollback of staged main sidecar failed; original stays staged",
						"file", p.staging, "err", err)
				}
			}
		}
		return fmt.Errorf("%s: %w", what, cause)
	}
	// tl1442-ext：换位计数与删除链同格式对账（LogTrashMoveCounts 单一出口）。
	var migration TrashMoveReport
	for i := range recoveryArts {
		if _, statErr := os.Lstat(recoveryArts[i]); statErr != nil {
			continue // 副本没有这个侧车
		}
		if info, statErr := os.Lstat(recoveryArts[i]); statErr == nil {
			if info.IsDir() {
				migration.Dirs++
			} else {
				migration.Files++
			}
			migration.Categories = append(migration.Categories,
				StemRelativeSuffix(filepath.Base(mainArts[i]), strings.TrimSuffix(filepath.Base(mainPath), store.SessionTranscriptSuffix)))
		}
		pair := movedSidecar{recovery: recoveryArts[i], main: mainArts[i]}
		if _, statErr := os.Lstat(mainArts[i]); statErr == nil {
			staging := stagingNameFor(mainArts[i], resolved.stagingTag)
			if err := os.Rename(mainArts[i], staging); err != nil {
				return "", rollback(err, "promote sidecar (stage main "+filepath.Base(mainArts[i])+")")
			}
			pair.staging = staging
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return "", rollback(statErr, "promote sidecar (stat main "+filepath.Base(mainArts[i])+")")
		}
		if err := os.Rename(recoveryArts[i], mainArts[i]); err != nil {
			if pair.staging != "" {
				if rstErr := os.Rename(pair.staging, mainArts[i]); rstErr != nil {
					slog.Error("promote: staged main sidecar could not return to the main name",
						"file", pair.staging, "err", rstErr)
				}
			}
			return "", rollback(err, "promote sidecar "+filepath.Base(recoveryArts[i]))
		}
		moved = append(moved, pair)
	}
	// tl1371：副本的 pinned-context 归属写在副本 id 上（fork 时由 desktop
	// copyPinnedContextState 重建）。rename 只换文件名不换字节——转正后主
	// 会话每轮读 pinned context 都会被 belongs-to 校验拒绝（20261103 新11
	// 现场）。归属改写挪到事务落位后统一做（tl1390 ②）：改写失败回滚会把
	// 已改写的归属留在副本名上，污染回滚后的副本。改写失败按 consolidation
	// 同一先例丢弃该文件（钉住列表从空重建），绝不留下一个每轮被拒的坏归属。
	if pinnedPath := store.SessionPinnedContext(mainPath); pinnedPath != "" {
		if _, statErr := os.Lstat(pinnedPath); statErr == nil {
			if rewriteErr := RewritePinnedContextSessionID(pinnedPath, BranchID(mainPath)); rewriteErr != nil {
				slog.Warn("promote: pinned-context rewrite failed; dropping",
					"file", pinnedPath, "err", rewriteErr)
				os.Remove(pinnedPath)
			}
		}
	}
	if err := os.Rename(recoveryPath, mainPath); err != nil {
		return "", rollback(err, "promote recovery transcript")
	}
	// 事务落定：被换下的原始主字节已在白名单归档里，staging 退出舞台。
	for _, p := range moved {
		if p.staging == "" {
			continue
		}
		if rmErr := os.Remove(p.staging); rmErr != nil {
			slog.Warn("promote: staged original sidecar could not be removed after promotion",
				"file", p.staging, "err", rmErr)
		}
	}
	// tl1383 追加面：rename 只换文件名不换字节——副本的 branch-meta 侧车搬进
	// 主名后，meta.id 仍是副本身份（fork 嵌套时甚至停在更早的世代），CAS 账本
	// 与文件名互不相认会让之后每次保存都撞冲突、会话不可写（2026-11-04
	// 9318b1f6 转正事故）。转正落位即对齐：id 改写为主身份，账位对齐事件日志
	// 实况（与 consolidation 转正的 meta 改写、migrateSessionSidecars 的
	// ID 改写同一规则）。对齐失败不阻断转正（字节已就位，元数据下次保存仍可
	// 收敛），但必须具名留下痕迹。
	if _, reconcileErr := ReconcileBranchMetaIdentity(mainPath); reconcileErr != nil {
		slog.Warn("promote: branch meta identity reconciliation failed; the meta may stay on the copy's generation",
			"err", reconcileErr)
	}
	// tl1442-ext 收口：副本 stem 下不得残留任何字节。static 换位清单不含
	// glob 的 pre-repair 备份目录群，清单外的形态（外部修复 .bak 等）也不在
	// 换位配对里——两类统一在此改嫁主名（副本身份的字节归到主身份下，跟
	// consolidate 转正的同一纪律）。两把 save 锁此刻仍在手，锁三件与
	// cleanup-pending 由各自机制处置，排除；promote-staging 中转名不在此轮
	// 语义内（上面 moved[] 清理已收口）。
	copyStem := strings.TrimSuffix(filepath.Base(recoveryPath), store.SessionTranscriptSuffix)
	mainStem := strings.TrimSuffix(filepath.Base(mainPath), store.SessionTranscriptSuffix)
	excluded := runtimeHandleNames(recoveryPath)
	dir := filepath.Dir(recoveryPath)
	if entries, readErr := os.ReadDir(dir); readErr == nil {
		for _, entry := range entries {
			name := entry.Name()
			// tl1964：staging 跳过条件从「固定后缀结尾」放宽为「含 staging 段」，
			// 升级轮的时间戳变体同样不被 Straggler 扫尾改名。
			if excluded[name] || strings.Contains(name, promoteStagingSuffix) ||
				!strings.HasPrefix(name, copyStem+".") {
				continue
			}
			dst := filepath.Join(dir, mainStem+strings.TrimPrefix(name, copyStem))
			if err := os.Rename(filepath.Join(dir, name), dst); err != nil && !os.IsNotExist(err) {
				slog.Warn("promote: copy-stem leftover could not follow onto the main identity",
					"file", name, "err", err)
				continue
			}
			migration.Stragglers = append(migration.Stragglers, name)
		}
	} else if !errors.Is(readErr, os.ErrNotExist) {
		slog.Warn("promote: copy-stem leftover sweep could not read the session directory", "err", readErr)
	}
	if len(migration.Stragglers) > 0 {
		slog.Warn("promote: recovery copy carried entries outside the sidecar inventory — extend store.SessionTrashSidecars",
			"copy", filepath.Base(recoveryPath), "names", strings.Join(migration.Stragglers, ","))
	}
	LogTrashMoveCounts("agent: promoted recovery copy sidecars migrated onto the main identity",
		dir, filepath.Base(mainPath), &migration)
	// tl2003 验收①（共同历史锚点）：转正是「备份+主线重建」事务——被换下的
	// 盘上真身整目录归档进 pre-repair 备份，重建主线（副本字节）与备份通常
	// 无任何内容连续性，此前不落任何记录，版本管理合并扫描（内容连续性判
	// 据）对它判 unrelated、拼接判据（形态③b）无 repairlog 锚可用——恢复
	// 路径被自己堵死（20261204 联网调研1 现场：0 可合并死局）。事务落定即
	// 写修复记录锚：BackupDir 命中=「这份备份就是本主线被换下的前身」，合并
	// 扫描与拼接判据凭它把备份登记为可合并后代。日志尽力而为（写失败不回
	// 滚转正——字节已就位，与 writeRepairLogRecord 同一纪律），锚缺失时扫描
	// 保持 unrelated（fail-closed，不放松无关链保护）。
	if archived != "" {
		writeRepairLogRecord(mainPath, RepairRecord{
			At:        time.Now().UTC().Format(time.RFC3339),
			Path:      mainPath,
			BackupDir: archived,
			Actions:   []SelfHealAction{{Action: "promote_recovery_branch", Status: "done"}},
			Before:    "recovery-promotion",
			After:     "main rebuilt from the recovery branch; displaced disk truth archived in the backup",
		})
	}
	return archived, nil
}

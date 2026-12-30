package agent

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// 任务 1011：会话自愈（GUI 内建）。这是本代码库唯一允许改写历史会话数据的
// 入口：检测层（session_health.go / 任务 1010 的通知）只读，修复动作全部
// 落在这里，且每一步都遵守同一条纪律——先备份、再动手、留修复记录、失败
// 不破坏原件（临时文件 + 原子替换 / CAS 重写）。
//
// 全程不调用任何模型：剥图与折叠都是本地占位（原文在备份与旧日志段），
// 补水物化只是把 events 已有的事实落回 .jsonl 检查点，head 重选追加的是
// 一条 select 标记。

// 自愈动作名（修复记录与 GUI 引用，不翻译）。
const (
	HealActionPromoteHead = "promote_head" // head 重选：切到「更长且更新」链
	HealActionHydrate     = "hydrate"      // 补水物化：events → .jsonl 检查点
	HealActionStripImages = "strip_images" // 剥图：base64 → 占位引用
	HealActionFold        = "fold"         // 折叠：超窗旧消息 → 本地占位
)

// selfHealBackupSuffix 是备份目录的后缀形态：<stem>.pre-repair-<UTC 紧凑时间>。
// 拼写单一来源在 store（tl1442-ext：清单与备份两侧共用同一常量）。
const selfHealBackupSuffix = store.SessionPreRepairBackupSuffix

// selfHealRepairLogSuffix 是修复记录文件的后缀：<stem>.repairlog.jsonl。
// 单一源在 store（分类侧不得自行拼写，守卫 TestSessionPathSpellingsSingleSource）。
const selfHealRepairLogSuffix = store.SessionRepairLogSuffix

// sessionBackupAllowlist 是 backupSessionFiles 的**数据侧车白名单**（任务
// 1116 架构终裁：白名单替代黑名单）。来源：需求线 136 会话实测的 29 种侧车。
// 运行时句柄（.jsonl.lock / .jsonl.lease.lock / *.tmp / *.selfheal-tmp）与
// 修复记录（repairlog）**天然不在名单**：它们不是会话内容，是 OS 句柄 / 审计
// 轨迹；复制它们要么失败（持租约时 Windows 上 sharing violation）、要么没有
// 证据价值。将来新增数据侧车必须在此显式登记一条——这正是白名单的意义
// （黑名单会随新类型漏网：.jsonl.lock 的 8 会话漏网就是黑名单式判断的教训）。
// 键是 TrimPrefix(name, stemBase+".") 之后的裸 rel（无前导点）——主转录的
// rel 是 "jsonl"，sidecar 的 rel 是 "jsonl.meta" 等。带前导点的键会全部 miss。
var sessionBackupAllowlist = map[string]struct{}{
	"jsonl":                {}, // 主转录自身（stem+".jsonl" ⇒ rel = "jsonl"）
	"jsonl.meta":           {},
	"jsonl.telemetry.json": {},
	"jsonl.toolstats.json": {},
	"events.jsonl":         {},
	"events.jsonl.damaged": {},
	// tl1442-ext：存储/诊断形态补登记——tl1172/tl1174 把它们加进了
	// store.SessionSidecarFiles（删除清单）却没跟到这份归档白名单，被逐下的
	// 主会话在冷分层形态下的归档历史（events/jsonl 的 .zst）就零归档。
	// rel 键 = 后缀常量剥前导点，拼写仍单一来源。
	strings.TrimPrefix(store.SessionEventLogZstSuffix, "."):               {}, // events.jsonl.zst
	strings.TrimPrefix(store.SessionTranscriptZstSuffix, "."):             {}, // jsonl.zst
	strings.TrimPrefix(store.SessionTurnEventLogSuffix, ".") + ".damaged": {}, // turns.jsonl.damaged
	// tl1841（d1 扫描 G2，同机制第三例）：新数据侧车补登记——tl1787 续作
	// （splices）与 tl1652（rewritelog）进了 store 删除清单没跟到这份归档
	// 白名单，tl1748（conflict-preserved）两处清单都没进（store 侧 tl1841 同
	// commit 补登）。转正链依赖本白名单做「先归档后换位」（tl1748「覆盖不再
	// 是销毁」在换位链兑现），缺键 = 主线原件无归档销毁。差集门禁
	// TestSessionBackupAllowlistGateCoversStaticInventory 钉「清单×白名单新增
	// 即红」，本类漂移不再靠注释记账。
	strings.TrimPrefix(store.SessionSpliceLedgerSuffix, "."):          {}, // splices.json
	strings.TrimPrefix(store.SessionRewriteAttributionLogSuffix, "."): {}, // rewritelog.jsonl
	strings.TrimPrefix(store.SessionConflictPreserveLogSuffix, "."):   {}, // conflict-preserved.jsonl
	// tl1837（tl1841 同机制第四例）：压缩/折叠读数侧车补登记——store 删除清单
	// 同 commit 已进，转正链「先归档后换位」依赖本白名单；差集门禁
	// TestSessionBackupAllowlistGateCoversStaticInventory 钉两表不再漂移。
	strings.TrimPrefix(store.SessionCompactMetricsLogSuffix, "."): {}, // compactmetrics.jsonl
	"context.json":    {},
	"turns.jsonl":     {},
	"goal-state.json": {},
	"todo-state.json": {},
	"recovery.json":   {},
	// tl1371：pinned-context 是会话数据侧车（desktop 钉住上下文归属），转正/
	// 自愈置换主文件侧车前必须先归档——白名单缺它 = 被逐下的钉住列表零归档。
	// tl1424：guardian 行的尾缀改走 store 常量拼写（键值逐字节不变，守卫
	// TestSessionPathSpellingsSingleSource）；「guardian」前缀本身是
	// SessionGuardianTranscript 的 stem 相对段，不是后缀常量的一部分。
	"pinned-context.json":                        {},
	"display-index.json":                         {},
	"event-index.json":                           {},
	"conflicts.jsonl":                            {},
	"guardian.jsonl":                             {},
	"guardian" + store.SessionMetaFileSuffix:     {},
	"guardian" + store.SessionEventLogSuffix:     {},
	"guardian" + store.SessionDisplayIndexSuffix: {},
	"guardian" + store.SessionEventIndexSuffix:   {},
	"guardian.cursor.json":                       {},
	// tl1850r2：tl1841 曾对 guardian 家族同批补登三审计键，tl1850 收窄时
	// 误删 rewritelog——枚举四个入队源漏数了 guardian 自己（internal/guardian
	// 合并连续用户消息走 Session.Rewrite("guardian_merge")，flush 以 guardian
	// 转录路径为持久基线落 <stem>.guardian.rewritelog.jsonl；磁盘实锤
	// 2026-11-24 活跃写入）。白名单缺键 = 转正链「先归档后换位」对它零归档
	// （backupSessionFiles 白名单 skip 只留 Info），已实测复现。键随清单
	// （SessionGuardianSidecarFiles）同 commit 补回。conflict-preserved/
	// splices 维持收窄（无 guardian 写入方结论不变）。主会话三键（上方
	// TrimPrefix 行）不受影响。
	"guardian" + store.SessionRewriteAttributionLogSuffix: {},
	// tl2171：读侧重放断点游标（.events-cursor.json）补登——清单（store
	// SessionSidecarFiles + SessionGuardianSidecarFiles）同 commit 已进，
	// 转正链「先归档后换位」依赖本白名单；差集门禁
	// TestSessionBackupAllowlistGateCoversStaticInventory 钉两表不再漂移。
	// 纯派生缓存（非唯一副本），归档是「换位不丢派生读数」的同款保全语义。
	strings.TrimPrefix(store.SessionEventCursorSuffix, "."): {},
	"guardian" + store.SessionEventCursorSuffix:             {},
}

// SelfHealOptions picks which repair steps run. Every step is independent and
// idempotent: a step whose fault is absent is reported as skipped.
type SelfHealOptions struct {
	// PromoteHead switches the selection to the strictly longer AND newer
	// live head when the current one is dominated (1010's rotation guard
	// criterion). The old chain stays as a version — the switch is one
	// select marker, so the action is reversible from the versions panel.
	PromoteHead bool
	// Hydrate rewrites the materialized .jsonl checkpoint from the selected
	// events chain, closing the watermark gap for every .jsonl-side reader.
	Hydrate bool
	// Diet strips image payloads and folds over-window old messages into one
	// local placeholder — the pure-local emergency compaction. Only runs when
	// the projection estimate breaches the window.
	Diet bool
	// WindowTokens is the destination window for the overflow judgement;
	// <=0 uses the health default.
	WindowTokens int
}

// SelfHealAction is one executed (or skipped) step, for the report and the
// repair log.
type SelfHealAction struct {
	Action string `json:"action"`
	Status string `json:"status"` // done | skipped | failed
	Detail string `json:"detail,omitempty"`
}

// SelfHealReport is what one repair run produced.
type SelfHealReport struct {
	Path      string           `json:"path"`
	BackupDir string           `json:"backup_dir,omitempty"`
	Actions   []SelfHealAction `json:"actions"`
	HeadFrom  string           `json:"head_from,omitempty"`
	HeadTo    string           `json:"head_to,omitempty"`
	// Healthy is the post-repair re-inspection verdict.
	Healthy     bool                 `json:"healthy"`
	BeforeAfter []SessionHealthIssue `json:"-"`
	// Repaired is false when nothing needed fixing (healthy session) — the
	// caller must surface "no repair needed" and must not have written
	// anything, including the backup directory.
	Repaired bool `json:"repaired"`
	// Warning is set (任务 1116 件 1) when the run hydrated the checkpoint but
	// skipped the diet and the re-inspection still reads over-window: the
	// repair left an over-window session behind and the caller must tell the
	// user to rerun with Diet checked instead of reporting a clean fix.
	Warning *SelfHealOverflowWarning `json:"warning,omitempty"`
}

// SelfHealOverflowWarning reports a repair that hydrated the checkpoint but
// left the projection over the window (任务 1116 件 1). Hydrate is a faithful
// materialization and deliberately keeps image payloads, so a hydrate-only run
// against an image-heavy chain can land at 3M/1M (the 20261024 新9 incident:
// 312KB → 33.7MB with diet never asked for). Without this field the repair
// silently delivers an over-window session the user believed was fixed; the
// remedy is one more repair run with Diet checked. Hydrate never strips
// payloads itself — the layering ruling stands: hydrate = faithful fill,
// Diet = slimming, the over-window verdict stays in the health estimate.
type SelfHealOverflowWarning struct {
	Code              string `json:"code"`
	Detail            string `json:"detail"`
	SuggestedAction   string `json:"suggested_action"`
	ProjectionTokens  int    `json:"projection_tokens"`
	WindowTokens      int    `json:"window_tokens"`
	DietActionNotRun  bool   `json:"diet_action_not_run"`
	HydrateActionDone bool   `json:"hydrate_action_done"`
}

// SelfHealWarningHydrateStillOverWindow is the warning's stable code (GUI
// copy keys off it; repair-log readers grep it).
const SelfHealWarningHydrateStillOverWindow = "hydrate_still_over_window"

// SelfHealStillOverWindowNoticeText is the operator notice body for the
// warning; hosts append it verbatim after the repair receipt.
const SelfHealStillOverWindowNoticeText = "the checkpoint was refilled but the conversation is still over the model window; run repair again with Diet checked to strip images and fold old messages"

// SelfHealActionByName returns the first recorded action of one name and
// whether it is present at all. The 件 1 warning judges exactly two steps
// through it: hydrate done, diet absent-or-skipped.
func SelfHealActionByName(actions []SelfHealAction, name string) (SelfHealAction, bool) {
	for _, a := range actions {
		if a.Action == name {
			return a, true
		}
	}
	return SelfHealAction{}, false
}

// detectHydrateStillOverWindow is the 件 1 criterion as a pure function:
// hydrate ran to done, the diet step did not run (option off or reported
// skipped), and the post-repair re-inspection still reads over-window (the
// projection_overflow issue specifically — head_lag/watermark left untouched
// by a hydrate-only run are not "the repair manufactured an over-window
// session"). It is evaluated in SelfHealSessionContext right before the
// repair-log line, so the warning is persisted alongside the actions that
// caused it.
func detectHydrateStillOverWindow(actions []SelfHealAction, stillOverWindow bool, windowTokens, projectionTokens int) (SelfHealOverflowWarning, bool) {
	hydrate, hasHydrate := SelfHealActionByName(actions, HealActionHydrate)
	if !hasHydrate || hydrate.Status != "done" {
		return SelfHealOverflowWarning{}, false
	}
	dietRan := false
	if diet, ok := SelfHealActionByName(actions, HealActionStripImages); ok && diet.Status == "done" {
		dietRan = true
	}
	if fold, ok := SelfHealActionByName(actions, HealActionFold); ok && fold.Status == "done" {
		dietRan = true
	}
	if dietRan || !stillOverWindow {
		return SelfHealOverflowWarning{}, false
	}
	if windowTokens <= 0 {
		windowTokens = defaultHealthWindowTokens
	}
	return SelfHealOverflowWarning{
		Code:              SelfHealWarningHydrateStillOverWindow,
		Detail:            fmt.Sprintf("hydrate=done diet=not_run still_over_window=true projection_tokens=%d window_tokens=%d", projectionTokens, windowTokens),
		SuggestedAction:   "diet",
		ProjectionTokens:  projectionTokens,
		WindowTokens:      windowTokens,
		DietActionNotRun:  true,
		HydrateActionDone: true,
	}, true
}

// RepairRecord is one line of <stem>.repairlog.jsonl.
type RepairRecord struct {
	At        string           `json:"at"`
	Path      string           `json:"path"`
	BackupDir string           `json:"backup_dir,omitempty"`
	Actions   []SelfHealAction `json:"actions"`
	Before    string           `json:"before"`
	After     string           `json:"after"`
	// Warning is the 件 1 overflow warning when the run refilled the
	// checkpoint yet the re-inspection stayed over-window. Absent otherwise,
	// so healthy/half-fixed records keep their exact previous shape.
	Warning *SelfHealOverflowWarning `json:"warning,omitempty"`
}

// SelfHealSession runs the chosen repair steps against one closed session
// file. Order follows the field-proven sequence: promote head first (fold
// must operate on the chain the user will actually see), then hydrate (the
// promoted chain lands in the checkpoint), then the diet. An already-healthy
// session returns Repaired=false with zero writes — no backup dir, no log
// line, nothing.
func SelfHealSession(path string, opts SelfHealOptions) (SelfHealReport, error) {
	return SelfHealSessionContext(context.Background(), path, opts)
}

// SelfHealSessionContext is SelfHealSession with a cancellation for the
// replays.
func SelfHealSessionContext(ctx context.Context, path string, opts SelfHealOptions) (SelfHealReport, error) {
	report := SelfHealReport{Path: path, Actions: []SelfHealAction{}}
	path = strings.TrimSpace(path)
	if path == "" {
		return report, fmt.Errorf("self-heal: empty session path")
	}
	// tl1280: the schema-2-only guard left with the write-path slow lane. A
	// sealed schema-2 log now reports healthy (no criterion applies), so the
	// heal falls through to the flat-schema-1 diet below.
	before := InspectSessionHealthContext(ctx, path, HealthInspectOptions{WindowTokens: opts.WindowTokens})
	if before.Healthy {
		return report, nil
	}
	report.BeforeAfter = before.Issues

	// 第一步永远是备份：后面任何动作落笔之前，原件字节已在备份目录里。
	backupDir, err := backupSessionFiles(path)
	if err != nil {
		// 协调线 1556 终裁：备份失败必须显式暴露，不能静默降级为「继续 Diet」。
		// ERROR 级别 + 调用方（control 层 / 启动扫描）负责上报 GUI notice——
		// 本次事故（新9）静默失败拖 5 小时的直接教训。
		slog.Error("session: self-heal backup failed; refusing to repair without a backup",
			"path", path, "err", err)
		return report, fmt.Errorf("self-heal: backup: %w", err)
	}
	report.BackupDir = backupDir
	report.Repaired = true

	// tl1280: the head-promote and hydrate steps left with the write-path slow
	// lane (they replayed a schema-2 log). A schema-1 session has no heads to
	// promote and no event chain to hydrate from — the .jsonl checkpoint is
	// already the transcript. The option fields stay so the GUI's repair
	// buttons keep their wire shape; they report skipped.
	if opts.PromoteHead {
		report.Actions = append(report.Actions, SelfHealAction{Action: HealActionPromoteHead, Status: "skipped", Detail: "schema-2 head promote left with tl1280 slow-lane retirement"})
	}
	if opts.Hydrate {
		report.Actions = append(report.Actions, SelfHealAction{Action: HealActionHydrate, Status: "skipped", Detail: "schema-2 hydrate left with tl1280 slow-lane retirement"})
	}

	// 动作 3：饮食（剥图 → 折叠）。只对仍然超窗的投影执行；执行走
	// Rewrite + SaveRewriteCompact 的 CAS 通路，旧字节保留在备份与旧日志段。
	if opts.Diet {
		for _, issue := range before.Issues {
			if issue.Code == HealthProjectionOverflow || issue.Code == HealthCompactFailStreak {
				slog.Warn("selfheal: diet overflow verdict",
					"path", path,
					"actual_tokens", before.ActualContextTokens,
					"estimate_tokens", before.EstimatedProjectionTokens,
					"criterion_tokens", before.ProjectionTokens,
					"window_tokens", before.WindowTokens,
					"token_source", before.TokenSource,
					"ratio_threshold", HealthProjectionOverflowRatio,
					"issue", issue.Code)
				break
			}
		}
		acted, detail := dietSessionProjection(ctx, path, opts.WindowTokens)
		if acted == nil {
			report.Actions = append(report.Actions, SelfHealAction{Action: HealActionStripImages, Status: "skipped", Detail: detail})
			report.Actions = append(report.Actions, SelfHealAction{Action: HealActionFold, Status: "skipped", Detail: detail})
		} else {
			report.Actions = append(report.Actions, acted...)
		}
	}

	// 复检：自愈后的读数决定 report.Healthy。
	after := InspectSessionHealthContext(ctx, path, HealthInspectOptions{WindowTokens: opts.WindowTokens})
	report.Healthy = after.Healthy

	// 件 1（1116 缺口 A）：hydrate=done 而 diet 未开/skipped、复检仍超窗 ⇒
	// 显式告警——修复不能静默交付超窗会话（新9 现场：312KB→33.7MB 无人知情）。
	// 判据必须是「复检仍投影超窗」这一条 issue，而不是笼统的 healthy=false：
	// head_lag/watermark 未修不构成「制造了超窗会话」，只有 projection_overflow
	// 才是缺口 A 的现场。
	stillOverWindow := false
	for _, issue := range after.Issues {
		if issue.Code == HealthProjectionOverflow {
			stillOverWindow = true
			break
		}
	}
	if warning, ok := detectHydrateStillOverWindow(report.Actions, stillOverWindow, opts.WindowTokens, after.ProjectionTokens); ok {
		w := warning
		report.Warning = &w
		slog.Warn("session: self-heal refilled but projection still over window",
			"path", path, "projection_tokens", w.ProjectionTokens, "window_tokens", w.WindowTokens,
			"detail", w.Detail)
	}

	// 修复记录：判据读数、动作、前后状态、备份路径，一行一条追加。
	writeRepairLogRecord(path, RepairRecord{
		At:        time.Now().UTC().Format(time.RFC3339),
		Path:      path,
		BackupDir: backupDir,
		Actions:   report.Actions,
		Before:    issueCodesLine(before),
		After:     issueCodesLine(after),
		Warning:   report.Warning,
	})
	return report, nil
}

// BackupSessionFiles copies every sibling file sharing the session's stem
// into <stem>.pre-repair-<UTC compact>/ beside it and returns the directory.
// Exported for the open-session heal: the controller backs up before a diet
// just like SelfHealSession does before its own steps.
func BackupSessionFiles(path string) (string, error) {
	return backupSessionFiles(path)
}

// backupSessionFiles copies every regular sibling of the session stem into
// the backup directory. The backup dir itself is excluded by construction
// (it is a directory, and its name carries the suffix).
func backupSessionFiles(path string) (string, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return "", fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	stem := sessionFileStem(path)
	if stem == "" {
		return "", fmt.Errorf("no stem for %s", path)
	}
	dir := filepath.Dir(path)
	backupDir := filepath.Join(dir, stem+selfHealBackupSuffix+time.Now().UTC().Format("20060102T150405"))
	// tl2296 path-injection barrier: guard the exact sink-reaching variable.
	if strings.Contains(backupDir, "..") {
		return "", fmt.Errorf("invalid path %q: traversal not allowed", backupDir)
	}
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	copied := 0
	// stem 是完整路径；e.Name() 是裸文件名——前缀匹配必须用裸 stem，
	// 否则 HasPrefix 恒 false（实测：整个备份静默为空 ⇒ backup 失败）。
	stemBase := filepath.Base(stem)
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), stemBase+".") {
			continue
		}
		// 任务 1116 架构终裁（白名单替代黑名单）：只复制数据侧车白名单内的
		// 文件——.jsonl.lock / .lease.lock / *.tmp / repairlog 天然不在名单，
		// 免疫未来新增类型（黑名单会随新类型漏网；白名单只在有新数据侧车时
		// 需要一次显式登记）。锁文件持有租约的调用方（启动 Diet 扫描）正持着
		// OS 句柄，Windows 上复制会直接失败——白名单让它连进入复制的机会都
		// 没有，这正是「活会话安全」的结构性保证。
		// 同上：rel 也必须用裸 stem 前缀剥离，否则 rel 恒为完整文件名（带
		// stem 前缀），白名单 lookup 全部 miss ⇒ 备份静默为空。
		rel := strings.TrimPrefix(e.Name(), stemBase+".")
		// 主 .jsonl 自身（rel == ""）永远是备份的核心内容——白名单的其余项
		// 都是 sidecar；空 rel 特判，避免把主转录漏在名单外。
		if _, allowed := sessionBackupAllowlist[rel]; !allowed {
			// 不在白名单：跳过，记一次（白名单过时的排查痕迹——若将来新增
			// 数据侧车，这里会留下「我们见过但没登记」的记录，不是静默丢失）。
			slog.Info("session: backup allowlist skipped sibling", "path", path, "sibling", e.Name())
			continue
		}
		src := filepath.Join(dir, e.Name())
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		// fail-fast（保持 1011 原语义）：白名单内文件复制失败 = 真异常（如
		// 磁盘满时投影本体复制失败）⇒ 整体失败、不 Diet。「单文件失败 WARN
		// 继续」作废（协调线 1556 终裁）。
		if err := copyFile(src, filepath.Join(backupDir, e.Name())); err != nil {
			return "", err
		}
		copied++
	}
	if copied == 0 {
		return "", fmt.Errorf("no session files found beside %s", filepath.Base(path))
	}
	slog.Info("session: self-heal backup written", "path", path, "backup_dir", backupDir, "files", copied)
	return backupDir, nil
}

// writeJSONLCheckpointAtomic writes the transcript as the canonical .jsonl
// checkpoint: serialize to <path>.selfheal-tmp in the same directory, then
// rename over the original. A crash before the rename leaves the original
// untouched; a crash after leaves only the tmp file to clean up.
func writeJSONLCheckpointAtomic(path string, msgs []provider.Message, times []time.Time) error {
	tmp := path + ".selfheal-tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	for i, m := range msgs {
		if i < len(times) && !times[i].IsZero() {
			m.CreatedAt = times[i].UnixMilli()
		}
		blob, err := json.Marshal(m)
		if err != nil {
			f.Close()
			os.Remove(tmp)
			return err
		}
		if _, err := w.Write(append(blob, '\n')); err != nil {
			f.Close()
			os.Remove(tmp)
			return err
		}
	}
	if err := w.Flush(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// dietSessionProjection strips embedded images and folds over-window old
// messages into one local placeholder, then persists the dieted transcript
// through the CAS-protected compact rewrite. actions is nil when the
// projection already fits (nothing to do — the caller reports skipped).
//
// tl1651 主修②: a diet shrinks the canonical transcript while the context
// sidecar keeps its pre-diet CoveredCount — the fold commit (RewriteAndSaveCompact)
// only rewrites the transcript. The stale sidecar then fails its next resume
// validation on covered_count_overflow (covered=389 vs canonical=54, the
// 20261117 incident reading) and the projection is discarded through the
// *accidental* path: a WARN, a kicked rebuild, and one full-canonical episode
// the diet's placeholder was supposed to have prevented. The fold commit here
// therefore retires the sidecar itself, symmetrically to the open-session
// heal's InvalidateProjectionIfStale (tl1601). No migration is attempted: a
// dieted canonical cannot re-anchor an old covered count, and serving the old
// body would pin canonical[covered:] empty — new turns past the fold would
// never reach the wire.
func dietSessionProjection(ctx context.Context, path string, windowTokens int) (actions []SelfHealAction, skipDetail string) {
	if windowTokens <= 0 {
		windowTokens = defaultHealthWindowTokens
	}
	s, err := LoadSession(path)
	if err != nil {
		return nil, "load failed: " + err.Error()
	}
	msgs := s.Snapshot()
	_, acts, changed := DietSessionMessages(msgs, windowTokens)
	if !changed {
		return nil, "nothing to strip or fold"
	}
	// tl1352 C+：折叠在 RewriteAndSaveCompact 的保存锁窗内对落笔时刻的完整
	// 转录重算，与前台保存序列化到同一条保存路径（消除「内存已折叠、盘上
	// 旧字节」窗口里的同进程 baseline 竞态 → recovery 副本 fork）。
	if err := s.RewriteAndSaveCompact(path, "selfheal_diet", func(complete []provider.Message) []provider.Message {
		f, acts2, ch := DietSessionMessages(complete, windowTokens)
		acts = acts2
		if !ch {
			return complete
		}
		return f
	}); err != nil {
		for i := range acts {
			acts[i].Status = "failed"
			acts[i].Detail += " rewrite_error=" + err.Error()
		}
		return acts, ""
	}
	// tl1651 主修②: acts now reflects the IN-LOCK fold (the closure above
	// reassigns it), so a done strip/fold proves the committed transcript is
	// the dieted shape. Retire the stale sidecar inside the same call — the
	// next resume rebuilds from the small canonical instead of tripping
	// covered_count_overflow on a page count that no longer exists.
	if dietFoldCommitted(acts) {
		if err := RemoveCompactionState(path); err != nil {
			slog.Warn("agent: remove context projection after diet", "path", path, "err", err)
		}
		slog.Info("agent: context projection invalidated by diet",
			"writer", SessionWriterID(),
			"path", path,
			"reason", "selfheal_diet",
			"actions", selfHealDoneActions(acts))
	}
	return acts, ""
}

// dietFoldCommitted reports whether the recorded diet actions prove the
// committed transcript is the dieted shape (a done strip or a done fold).
// Same criterion as detectHydrateStillOverWindow's dietRan check, so the two
// diet verdicts can never drift.
func dietFoldCommitted(acts []SelfHealAction) bool {
	for _, a := range acts {
		if a.Status == "done" && (a.Action == HealActionStripImages || a.Action == HealActionFold) {
			return true
		}
	}
	return false
}

// selfHealDoneActions lists the action names that actually ran, for logs.
func selfHealDoneActions(acts []SelfHealAction) []string {
	out := make([]string, 0, len(acts))
	for _, a := range acts {
		if a.Status == "done" {
			out = append(out, a.Action)
		}
	}
	return out
}

// DietSessionMessages is the pure-local projection diet as a pure function:
// strip embedded image payloads, then fold the over-budget old messages into
// one placeholder. changed is false when the projection already fits — the
// caller then writes nothing. The caller owns persistence (Rewrite +
// SaveRewriteCompact for a live session; dietSessionProjection for a closed
// one), so the same diet serves both the open-session heal and the file heal.
func DietSessionMessages(msgs []provider.Message, windowTokens int) (folded []provider.Message, actions []SelfHealAction, changed bool) {
	if windowTokens <= 0 {
		windowTokens = defaultHealthWindowTokens
	}
	tokens := estimateProjectionTokens(msgs)
	if tokens < int(float64(windowTokens)*projectionOverflowRatio) {
		return msgs, nil, false
	}

	imgBytes := projectionImageBytes(msgs)
	dieted := stripMessageImages(msgs)
	tokensAfterStrip := estimateProjectionTokens(dieted)
	actions = []SelfHealAction{}
	if imgBytes > 0 {
		actions = append(actions, SelfHealAction{
			Action: HealActionStripImages, Status: "done",
			Detail: fmt.Sprintf("images_bytes=%d tokens_before=%d tokens_after=%d", imgBytes, tokens, tokensAfterStrip),
		})
	} else {
		actions = append(actions, SelfHealAction{Action: HealActionStripImages, Status: "skipped", Detail: "no embedded images"})
	}

	// 折叠：把保留窗口之外的旧消息折成一条本地占位。预算取窗口的 60%：
	// 估算器偏保守，留出系统提示、工具框架与下一次请求的输出余量。
	budget := int(float64(windowTokens) * 0.6)
	folded, foldedCount := foldProjectionTail(dieted, budget)
	if foldedCount > 0 {
		actions = append(actions, SelfHealAction{
			Action: HealActionFold, Status: "done",
			Detail: fmt.Sprintf("folded=%d tokens_after_fold=%d budget=%d", foldedCount, estimateProjectionTokens(folded), budget),
		})
	} else {
		actions = append(actions, SelfHealAction{Action: HealActionFold, Status: "skipped", Detail: "tail already within budget"})
	}
	if actsAllSkipped(actions) {
		return msgs, nil, false
	}
	return folded, actions, true
}

func actsAllSkipped(actions []SelfHealAction) bool {
	for _, a := range actions {
		if a.Status != "skipped" {
			return false
		}
	}
	return true
}

// tl1918: Diet 产物形态识别的单一来源。fold/strip 占位是确定性文案——
// pre-repair 拼接判据（prepair_splice.go）与 graft 消费侧等价证明靠它们
// 把「机制性改写」与「内容篡改」区分开，生成面与判定面必须同源拼写。
const (
	foldPlaceholderPrefix          = "[本地折叠] 已省略 "
	foldPlaceholderInfix           = "条早期消息"
	strippedImagePlaceholderPrefix = "[image: embedded payload stripped, sha8="
	strippedImagePlaceholderSuffix = ", original in repair backup]"
)

// FoldPlaceholderContent returns the deterministic local-fold placeholder body.
func FoldPlaceholderContent(foldedCount int) string {
	return fmt.Sprintf("%s%d %s以恢复会话可用（投影超窗应急，纯本地操作，未调用模型）；原文未删——整目录备份在会话文件旁的 pre-repair 目录（含改写前日志段），可在「设置 → 存储与路径 → 工作阶段版本与副本」面板的「改写前备份」分区查看。", foldPlaceholderPrefix, foldedCount, foldPlaceholderInfix)
}

// IsFoldPlaceholderContent reports whether s matches the deterministic
// local-fold placeholder family (prefix/infix match so wording refinements
// across builds stay recognized while arbitrary user text never matches).
func IsFoldPlaceholderContent(s string) bool {
	return strings.HasPrefix(strings.TrimSpace(s), foldPlaceholderPrefix) && strings.Contains(s, foldPlaceholderInfix)
}

// strippedImagePlaceholderFor returns the exact deterministic placeholder
// produced by stripMessageImages for an embedded data-URL image payload.
func strippedImagePlaceholderFor(dataURL string) string {
	return strippedImagePlaceholderPrefix + shortSHA8(dataURL) + strippedImagePlaceholderSuffix
}

// IsStrippedImagePlaceholder reports whether img is a deterministic
// strip_images placeholder reference with a valid 8-hex-char SHA-256 prefix.
func IsStrippedImagePlaceholder(img string) bool {
	if !strings.HasPrefix(img, strippedImagePlaceholderPrefix) || !strings.HasSuffix(img, strippedImagePlaceholderSuffix) {
		return false
	}
	sha := img[len(strippedImagePlaceholderPrefix) : len(img)-len(strippedImagePlaceholderSuffix)]
	if len(sha) != 8 {
		return false
	}
	for i := 0; i < len(sha); i++ {
		c := sha[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// stripMessageImages replaces embedded data-URL payloads with a short local
// placeholder reference. http(s) refs and Files-API ids stay: they are tiny
// and still resolvable. The originals live in the repair backup and in the
// pre-rewrite log segments.
func stripMessageImages(msgs []provider.Message) []provider.Message {
	changed := false
	out := make([]provider.Message, len(msgs))
	copy(out, msgs)
	for i := range out {
		if len(out[i].Images) == 0 {
			continue
		}
		images := make([]string, len(out[i].Images))
		strippedAny := false
		for j, img := range out[i].Images {
			if strings.HasPrefix(img, "data:") {
				images[j] = strippedImagePlaceholderFor(img)
				strippedAny = true
			} else {
				images[j] = img
			}
		}
		if strippedAny {
			out[i].Images = images
			changed = true
		}
	}
	if !changed {
		return msgs
	}
	return out
}

// foldProjectionTail keeps the newest messages whose estimated projection
// tokens fit the budget and folds everything older into one local placeholder
// message. No model is called: the placeholder names the count, where the
// originals live (repair backup + pre-rewrite log segments) and the recovery
// route — tl1516: the panel path wording mirrors the self-heal notice family
// (recovery.noticeSelfHealed, tl1504) so every fold surface guides to the same
// 「设置 → 存储与路径 → 工作阶段版本与副本」 entry instead of only naming a
// location with no actionable route.
//
// tl1407: the leading system messages are never foldable. The old loop walked
// down to i>=1 and placed the placeholder at index 0, so every fold on a
// healthy system-led session swallowed the identity header together with the
// old history — the rewritten transcript started with a user-role placeholder,
// and the controller snapshot guard then refused every later save (the
// 20261105 refusal storm). The placeholder now lands right after the system
// prefix.
func foldProjectionTail(msgs []provider.Message, budgetTokens int) ([]provider.Message, int) {
	if budgetTokens <= 0 || len(msgs) == 0 {
		return msgs, 0
	}
	sysEnd := 0
	for sysEnd < len(msgs) && msgs[sysEnd].Role == provider.RoleSystem {
		sysEnd++
	}
	// Walk from the newest message backwards accumulating tokens; acc always
	// equals estimate(msgs[keep:]). Stop at the first message that no longer
	// fits: everything before keep folds. The walk never enters the system
	// prefix: i stops above sysEnd so msgs[sysEnd] stays unfoldable.
	acc := 0
	keep := len(msgs)
	for i := len(msgs) - 1; i >= sysEnd+1; i-- {
		cost := estimateProjectionTokens(msgs[i : i+1])
		if acc+cost > budgetTokens {
			keep = i + 1
			break
		}
		acc += cost
		keep = i
	}
	if keep <= sysEnd+1 || keep >= len(msgs) {
		// Either the whole tail fits (nothing to fold) or even the newest
		// message alone busts the budget (nothing safe to fold around).
		return msgs, 0
	}
	foldedCount := keep - sysEnd
	placeholder := provider.Message{
		Role: provider.RoleUser,
		// tl1572: 面板能力=「改写前备份」分区只读查看（备份树不在 catalog
		// lineage，切回/adopt 会被后端拒绝）——文案据此收口，不再承诺「切回」
		// （tl1504 自愈通知族同一口径；tl1516 的面板路径/备份位置两钉不变）。
		// tl1918: 文案收敛到 FoldPlaceholderContent（生成面与判定面同源）。
		Content: FoldPlaceholderContent(foldedCount),
	}
	out := make([]provider.Message, 0, sysEnd+len(msgs)-keep+1)
	out = append(out, msgs[:sysEnd]...)
	out = append(out, placeholder)
	out = append(out, msgs[keep:]...)
	return out, foldedCount
}

// writeRepairLogRecord appends one JSON line to <stem>.repairlog.jsonl. A
// failed log write must never fail the repair itself — the log is the
// audit trail, not the fix.
func writeRepairLogRecord(path string, rec RepairRecord) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return
	}
	logPath := sessionSiblingPath(path, selfHealRepairLogSuffix)
	// tl2296 path-injection barrier: guard the exact sink-reaching variable.
	if strings.Contains(logPath, "..") {
		return
	}
	if logPath == "" {
		return
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		slog.Warn("session: self-heal repair log open failed", "path", logPath, "err", err)
		return
	}
	defer f.Close()
	blob, err := json.Marshal(rec)
	if err != nil {
		slog.Warn("session: self-heal repair log marshal failed", "err", err)
		return
	}
	if _, err := f.Write(append(blob, '\n')); err != nil {
		slog.Warn("session: self-heal repair log write failed", "path", logPath, "err", err)
	}
}

// WriteSelfHealRepairRecord appends one externally-executed repair to the
// session's repair log, so the open-session heal (controller side) and the
// file heal share one audit trail.
func WriteSelfHealRepairRecord(path, backupDir string, actions []string, before string) {
	acts := make([]SelfHealAction, 0, len(actions))
	for _, name := range actions {
		acts = append(acts, SelfHealAction{Action: name, Status: "done"})
	}
	writeRepairLogRecord(path, RepairRecord{
		At:        time.Now().UTC().Format(time.RFC3339),
		Path:      path,
		BackupDir: backupDir,
		Actions:   acts,
		Before:    before,
		After:     "healthy",
	})
}

// ListSessionRepairRecords reads the repair log of one session, oldest
// first. A missing log is an empty list, not an error — healthy sessions
// never grew one.
func ListSessionRepairRecordsFor(path string) ([]RepairRecord, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return nil, fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	logPath := sessionSiblingPath(strings.TrimSpace(path), selfHealRepairLogSuffix)
	// tl2296 path-injection barrier: guard the exact sink-reaching variable.
	if strings.Contains(logPath, "..") {
		return nil, fmt.Errorf("invalid path %q: traversal not allowed", logPath)
	}
	if logPath == "" {
		return nil, nil
	}
	f, err := os.Open(logPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	var out []RepairRecord
	dec := json.NewDecoder(f)
	for {
		var rec RepairRecord
		if err := dec.Decode(&rec); err != nil {
			if err == io.EOF {
				break
			}
			return out, err
		}
		out = append(out, rec)
	}
	return out, nil
}

// LatestFoldRepairTime reads the session's repair log and returns when the
// most recent completed projection fold ran (tl1372 A1). Only records whose
// fold action finished ("done") count: a fold that was skipped or failed left
// the transcript bytes untouched and explains no missing text. Zero time with
// ok=false means no fold evidence exists (missing log, no completed fold, or
// unparsable timestamps) — callers must keep reporting in that case.
func LatestFoldRepairTime(path string) (time.Time, bool) {
	records, err := ListSessionRepairRecordsFor(path)
	if err != nil && len(records) == 0 {
		return time.Time{}, false
	}
	// A mid-file decode error returns the records decoded so far; consuming
	// them keeps the exemption conservative (less evidence, fewer exemptions).
	var latest time.Time
	for _, rec := range records {
		done := false
		for _, act := range rec.Actions {
			if act.Action == HealActionFold && act.Status == "done" {
				done = true
				break
			}
		}
		if !done {
			continue
		}
		at, parseErr := time.Parse(time.RFC3339, strings.TrimSpace(rec.At))
		if parseErr != nil {
			continue
		}
		if latest.IsZero() || at.After(latest) {
			latest = at
		}
	}
	if latest.IsZero() {
		return time.Time{}, false
	}
	return latest, true
}

func issueCodesLine(r SessionHealthReport) string {
	if r.Healthy {
		return "healthy"
	}
	codes := make([]string, 0, len(r.Issues))
	for _, issue := range r.Issues {
		codes = append(codes, issue.Code)
	}
	return strings.Join(codes, ",")
}

// sessionSiblingPath maps a session file onto a sibling sidecar sharing its
// stem: "<dir>/<stem><suffix>". Empty stem yields empty path.
func sessionSiblingPath(path, suffix string) string {
	stem := sessionFileStem(path)
	if stem == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(strings.TrimSpace(path)), stem+suffix)
}

// sessionFileStem strips every known session extension from base name,
// innermost first: "session.events.jsonl.meta" reduces to "session". Unknown
// suffixes stay, so a foreign file never collapses to "".
func sessionFileStem(path string) string {
	base := filepath.Base(strings.TrimSpace(path))
	for {
		stripped := false
		for _, suffix := range []string{
			store.SessionRepairLogSuffix, store.SessionEventLogDamagedSuffix, store.SessionEventLogSuffix,
			store.SessionTurnEventLogSuffix, ".context.json", ".recovery.json", ".meta", store.SessionTranscriptSuffix,
		} {
			if strings.HasSuffix(base, suffix) {
				base = strings.TrimSuffix(base, suffix)
				stripped = true
				break
			}
		}
		if !stripped {
			return base
		}
	}
}

func copyFile(src, dst string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(src, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", src)
	}
	if strings.Contains(dst, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dst)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// shortSHA8 is the first 8 hex chars of the payload's SHA-256, so a stripped
// image can be matched against its backup copy without storing the payload.
func shortSHA8(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:4])
}

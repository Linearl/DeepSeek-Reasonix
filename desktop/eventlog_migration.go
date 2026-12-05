package main

// tl1227: schema-2 读兼容退役第二阶段——存量 schema-2 events 会话日志一次性迁移为
// schema-1 平坦日志。迁移本体在 internal/agent.MigrateSessionEventLog（tools 侧
// scripts/tl1227-dag-migrate 是同一函数的薄壳），本文件只负责：
//   1. 扫描全库，把"待迁移"与"为什么不能迁"分门别类地报给设置面板；
//   2. 逐会话执行迁移，逐条把进度推给前端（EventsEmit），单会话失败不中断整批。
//
// 与外部脚本的关键差异：脚本要求先退出应用（否则拒绝），因为进程内迁移会撞上
// 本进程自己持有的会话。这里改用两条更精确的判据，从而支持应用内执行：
//   - 本进程打开的会话（tab / detached runtime）一律跳过，标 active；
//   - 其它 runtime 持有的会话由 MigrateSessionDAGLog 内部的租约检查跳过。
// 于是"正在用的那个会话"永远等着用户关掉它再点一次，其余可立即迁移。

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/tabcore"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/store"
)

// eventLogMigrationEventsSuffix 与读取端 probe 的后缀口径一致（main/guardian/
// repairlog 三种 sidecar 都以它结尾）。
const eventLogMigrationEventsSuffix = store.SessionEventLogSuffix

// eventLogMigrationProgressEvent 前端订阅的进度事件名。
const eventLogMigrationProgressEvent = "eventlog-migration:progress"

// eventLogMigrationSessionView 是单个会话在面板上的读数。
type eventLogMigrationSessionView struct {
	SessionPath string `json:"sessionPath"`
	Label       string `json:"label"`
	LogBytes    int64  `json:"logBytes"`
	Messages    int    `json:"messages"`
	// Status: pending / active / migrated / skipped / failed
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
	// Active 表示本进程正在使用该会话；迁移会跳过它，关掉对应会话后可重试。
	Active bool `json:"active,omitempty"`
}

// eventLogMigrationScanView 是一次全库扫描的结果（只读，不落盘）。
type eventLogMigrationScanView struct {
	Sessions []eventLogMigrationSessionView `json:"sessions"`
	Scanned  int                            `json:"scanned"`
	// Backups 是被排除的自愈快照树数量（*.pre-repair-*，永不作为会话加载，
	// 是修复的回滚凭据，改写它等于动唯一值得保留的副本）。
	Backups   int    `json:"backups"`
	ElapsedMs int64  `json:"elapsedMs"`
	Error     string `json:"error,omitempty"`
}

// eventLogMigrationRunView 是一次 apply 的结果。
type eventLogMigrationRunView struct {
	Sessions  []eventLogMigrationSessionView `json:"sessions"`
	Migrated  int                            `json:"migrated"`
	Active    int                            `json:"active"`
	Skipped   int                            `json:"skipped"`
	Failed    int                            `json:"failed"`
	ElapsedMs int64                          `json:"elapsedMs"`
}

// eventLogMigrationRunning 阻止并发点击：两个并行的写批次没有意义且会互相竞争。
var eventLogMigrationRunning atomic.Bool

// ScanEventLogMigration 扫描全库并返回待迁移清单（check 模式，绝不写盘）。
// tl1573-r2（缺陷①）：Sessions 必须初始化为空切片——Go 的 nil slice 经 Wails
// 序列化成 JSON `null`，前端 `scan.Sessions.filter` 直接崩（全库已迁移=零命中
// 时必现，用户实测「扫描后页面加载失败」的根因）。
func (a *App) ScanEventLogMigration() eventLogMigrationScanView {
	started := time.Now()
	root := eventLogMigrationProjectsRoot()
	targets, backups, warnings, err := eventLogMigrationCollect(root)
	view := eventLogMigrationScanView{Backups: len(backups), Sessions: []eventLogMigrationSessionView{}}
	for _, w := range warnings {
		if view.Error == "" {
			view.Error = w
		}
	}
	if err != nil {
		view.Error = err.Error()
		view.ElapsedMs = time.Since(started).Milliseconds()
		return view
	}
	active := a.eventLogMigrationActiveSessions()
	ctx := context.Background()
	for _, sessionPath := range targets {
		view.Scanned++
		report, migErr := eventLogMigrationRunOne(ctx, sessionPath, agent.SessionEventLogMigrationCheck)
		if migErr != nil {
			view.Sessions = append(view.Sessions, eventLogMigrationSessionView{
				SessionPath: sessionPath,
				Label:       eventLogMigrationLabel(sessionPath),
				Status:      "failed",
				Detail:      eventLogMigrationFirstLine(migErr.Error()),
			})
			continue
		}
		if report == nil || report.Status != agent.SessionEventLogChecked {
			// 非 schema-2（已平坦 / 损坏 / 他方租约持有）：不是本卡的工作面。
			continue
		}
		_, isActive := active[sessionPath]
		status := "pending"
		if isActive {
			status = "active"
		}
		view.Sessions = append(view.Sessions, eventLogMigrationSessionView{
			SessionPath: sessionPath,
			Label:       eventLogMigrationLabel(sessionPath),
			LogBytes:    report.LogBytesBefore,
			Messages:    report.MessageCount,
			Status:      status,
			Active:      isActive,
		})
	}
	view.ElapsedMs = time.Since(started).Milliseconds()
	return view
}

// RunEventLogMigration 迁移所有可迁移的 schema-2 会话，逐条推送进度。
func (a *App) RunEventLogMigration() (eventLogMigrationRunView, error) {
	if !eventLogMigrationRunning.CompareAndSwap(false, true) {
		return eventLogMigrationRunView{}, fmt.Errorf("event log migration already running")
	}
	defer eventLogMigrationRunning.Store(false)

	started := time.Now()
	// tl1573-r2（缺陷①）：同 ScanEventLogMigration——Sessions 空切片初始化，nil 会
	// 序列化成 JSON `null` 崩掉前端 done 态的 failed 清单渲染。
	view := eventLogMigrationRunView{Sessions: []eventLogMigrationSessionView{}}
	root := eventLogMigrationProjectsRoot()
	targets, _, _, err := eventLogMigrationCollect(root)
	if err != nil {
		return view, err
	}
	ctx := context.Background()

	for i, sessionPath := range targets {
		label := eventLogMigrationLabel(sessionPath)
		// 本进程持有的会话不能迁（内存态与磁盘会不一致）。这里**每轮现取**
		// 而不在循环外用一份快照：整批可能跑几十秒（4 个会话 380MB），期间
		// 用户开关会话都会改变活跃面，陈旧快照会漏判→误迁正在写的会话。
		if _, isActive := a.eventLogMigrationActiveSessions()[sessionPath]; isActive {
			view.Active++
			view.Sessions = append(view.Sessions, eventLogMigrationSessionView{
				SessionPath: sessionPath, Label: label, Status: "active", Active: true,
				Detail: "open in this app; close the session and run again",
			})
			a.emitEventLogMigrationProgress(i, len(targets), label, "active", 0)
			continue
		}
		report, migErr := eventLogMigrationRunOne(ctx, sessionPath, agent.SessionEventLogMigrationApply)
		if migErr != nil {
			view.Failed++
			// Post-apply 校验失败时备份仍然存在，所以"失败"不等于"数据丢了"。
			view.Sessions = append(view.Sessions, eventLogMigrationSessionView{
				SessionPath: sessionPath, Label: label, Status: "failed",
				Detail: eventLogMigrationFirstLine(migErr.Error()),
			})
			a.emitEventLogMigrationProgress(i, len(targets), label, "failed", 0)
			continue
		}
		if report == nil {
			view.Failed++
			view.Sessions = append(view.Sessions, eventLogMigrationSessionView{
				SessionPath: sessionPath, Label: label, Status: "failed",
				Detail: "no report returned",
			})
			a.emitEventLogMigrationProgress(i, len(targets), label, "failed", 0)
			continue
		}
		switch report.Status {
		case agent.SessionEventLogMigrated:
			view.Migrated++
			view.Sessions = append(view.Sessions, eventLogMigrationSessionView{
				SessionPath: sessionPath, Label: label, Status: "migrated",
				LogBytes: report.LogBytesBefore, Messages: report.MessageCount,
			})
			a.emitEventLogMigrationProgress(i, len(targets), label, "migrated", report.LogBytesBefore)
		case agent.SessionEventLogSkipNotSchema2:
			// 已平坦：不计入任何计数（这是迁移完成后重跑的常态）。
		case agent.SessionEventLogSkipLease:
			view.Skipped++
			view.Sessions = append(view.Sessions, eventLogMigrationSessionView{
				SessionPath: sessionPath, Label: label, Status: "skipped",
				Detail: "another runtime holds the lease",
			})
			a.emitEventLogMigrationProgress(i, len(targets), label, "skipped", 0)
		default:
			view.Skipped++
			view.Sessions = append(view.Sessions, eventLogMigrationSessionView{
				SessionPath: sessionPath, Label: label, Status: "skipped",
				Detail: string(report.Status),
			})
			a.emitEventLogMigrationProgress(i, len(targets), label, "skipped", 0)
		}
	}
	view.ElapsedMs = time.Since(started).Milliseconds()
	return view, nil
}

// emitEventLogMigrationProgress 把一条进度推给前端；ctx 缺失（离屏/测试）时静默跳过。
func (a *App) emitEventLogMigrationProgress(index, total int, label, status string, bytes int64) {
	if a == nil || a.ctx == nil {
		return
	}
	tabcore.RuntimeEventsEmitFallback(a.ctx, eventLogMigrationProgressEvent, map[string]any{
		"index":   index + 1,
		"total":   total,
		"label":   label,
		"status":  status,
		"bytes":   bytes,
		"elapsed": time.Now().UnixMilli(),
	})
}

// eventLogMigrationRunOne 隔离单会话：共享 API 很小心，但畸形日志仍可能在某层
// panic，一个坏会话不该带走整批。
func eventLogMigrationRunOne(ctx context.Context, sessionPath string, mode agent.SessionEventLogMigrationMode) (report *agent.SessionEventLogMigrationReport, err error) {
	defer func() {
		if r := recover(); r != nil {
			buf := make([]byte, 8192)
			n := runtime.Stack(buf, false)
			err = fmt.Errorf("panic: %v\n%s", r, strings.TrimSpace(string(buf[:n])))
		}
	}()
	return agent.MigrateSessionEventLog(ctx, sessionPath, mode)
}

// eventLogMigrationActiveSessions 返回本进程当前占用的会话路径集合（含 detached
// runtime）。openSessionPaths 按目录过滤，这里需要跨 project 的全集，所以直接
// 读 tab 的 currentSessionPath。
func (a *App) eventLogMigrationActiveSessions() map[string]struct{} {
	out := map[string]struct{}{}
	if a == nil {
		return out
	}
	a.mu.RLock()
	paths := make([]string, 0, len(a.tabs)+len(a.detachedSessions))
	for _, tab := range a.runtimeTabsLocked() {
		if tab != nil {
			paths = append(paths, tabCurrentSessionPath(tab))
		}
	}
	a.mu.RUnlock()
	for _, path := range paths {
		if strings.TrimSpace(path) == "" {
			continue
		}
		out[path] = struct{}{}
	}
	return out
}

func eventLogMigrationProjectsRoot() string {
	return filepath.Join(config.MemoryUserDir(), "projects")
}

// eventLogMigrationCollect 递归收集所有 *.events.jsonl，并把自愈快照树单独分出来。
func eventLogMigrationCollect(root string) (targets, backups, warnings []string, err error) {
	if _, statErr := os.Stat(root); statErr != nil {
		return nil, nil, nil, statErr
	}
	walkErr := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", path, walkErr))
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(path, eventLogMigrationEventsSuffix) {
			return nil
		}
		if eventLogMigrationIsSnapshot(path) {
			backups = append(backups, path)
			return nil
		}
		targets = append(targets, strings.TrimSuffix(path, eventLogMigrationEventsSuffix)+".jsonl")
		return nil
	})
	return targets, backups, warnings, walkErr
}

// eventLogMigrationIsSnapshot 识别 "<session>.pre-repair-<stamp>" 自愈快照树。
func eventLogMigrationIsSnapshot(path string) bool {
	for _, seg := range strings.Split(path, string(filepath.Separator)) {
		if strings.Contains(seg, ".pre-repair-") {
			return true
		}
	}
	return false
}

func eventLogMigrationLabel(sessionPath string) string {
	base := strings.TrimSuffix(filepath.Base(sessionPath), ".jsonl")
	if len(base) > 32 {
		base = base[:32] + "~"
	}
	return base
}

func eventLogMigrationFirstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// ─── tl1287⑤：清理迁移备份 ────────────────────────────────────────────────
//
// 迁移把每个 schema-2 会话的原字节整体留在 <log>.dagbak-tl1227，累计体量已
// 超过被迁移对象本身（用户实测 1,692.8MB）。清理前提两条（缺一不可）：
//   1. 迁移检查归零——扫描不再发现任何待迁移/使用中的 schema-2 会话；
//   2. 至少保留最近一份——dagbak 是 schema-2 原件，误清即永远回不到迁移前，
//      最近一份是最后一份回滚凭据。
// 其余按时间倒序（从新到旧）删除。plan 与 run 各自独立现算清单：run 不信任
// plan 时刻的列表（两次点击之间磁盘可能变化），确认弹层展示的将删清单与
// 体量来自 plan，执行时以 run 现算为准。

// eventLogMigrationBackupView 是一个 .dagbak-tl1227 备份文件的读数。
type eventLogMigrationBackupView struct {
	Path       string `json:"path"`
	Bytes      int64  `json:"bytes"`
	ModifiedAt int64  `json:"modifiedAt"` // unix millis
}

// eventLogBackupCleanupPlanView 是「清理迁移备份」的扫描结果（只读，不删任何字节）。
type eventLogBackupCleanupPlanView struct {
	// Backups 是全部备份按时间从新到旧的列表（确认弹层逐行展示）。
	Backups []eventLogMigrationBackupView `json:"backups"`
	// Deletable 是除最近一份外的全部（=执行时将删除的清单）。
	Deletable   []eventLogMigrationBackupView `json:"deletable"`
	KeepPath    string                        `json:"keepPath,omitempty"`
	KeepBytes   int64                         `json:"keepBytes,omitempty"`
	DeleteBytes int64                         `json:"deleteBytes"`
	// RemainingMigrations 是仍未迁移的会话数（待迁移 + 本进程使用中）；
	// >0 时清理被拒绝，前端展示原因。
	RemainingMigrations int    `json:"remainingMigrations"`
	Error               string `json:"error,omitempty"`
}

// eventLogBackupCleanupRunRow 是执行结果里的一份备份的逐行结局（tl1573-r2 缺陷③：
// 结果弹面板表格的行数据——标题/时间/体积/状态四列的真相源，执行时现算，
// 与 plan 时刻无关）。
type eventLogBackupCleanupRunRow struct {
	Path       string `json:"path"`
	Bytes      int64  `json:"bytes"`
	ModifiedAt int64  `json:"modifiedAt"` // unix millis
	// Outcome: "deleted" | "failed" | "kept"。
	Outcome string `json:"outcome"`
	// Detail 仅 failed 时给一行原因（os.Remove err 首行）。
	Detail string `json:"detail,omitempty"`
}

// eventLogBackupCleanupRunView 是一次执行的结果。
type eventLogBackupCleanupRunView struct {
	Deleted      int      `json:"deleted"`
	DeletedBytes int64    `json:"deletedBytes"`
	Failed       int      `json:"failed"`
	KeptPath     string   `json:"keptPath,omitempty"`
	Details      []string `json:"details,omitempty"`
	// Rows 是逐行结局（保留份在最前，其余按删除顺序=时间从新到旧）。
	// tl1573-r2：空切片初始化——nil 经 Wails 序列化成 JSON `null`（缺陷①同族）。
	Rows []eventLogBackupCleanupRunRow `json:"rows"`
}

// eventLogBackupCleanupScan 收集全部 .dagbak-tl1227（含自愈快照树内的——它们同属
// 迁移备份、同占体量），按修改时间从新到旧排序。
// tl1573-r2（缺陷①）：out 空切片初始化——零备份时 nil 会以 JSON `null` 覆盖
// plan view 的空切片初始化（`view.Backups = backups` 直接赋值）。
func eventLogBackupCleanupScan(root string) ([]eventLogMigrationBackupView, error) {
	out := []eventLogMigrationBackupView{}
	if _, statErr := os.Stat(root); statErr != nil {
		return nil, statErr
	}
	walkErr := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(path, agent.SessionEventLogMigrationBackupSuffix) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil // 消失中的文件不算失败
		}
		out = append(out, eventLogMigrationBackupView{
			Path:       path,
			Bytes:      info.Size(),
			ModifiedAt: info.ModTime().UnixMilli(),
		})
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ModifiedAt != out[j].ModifiedAt {
			return out[i].ModifiedAt > out[j].ModifiedAt
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

// eventLogBackupRemainingMigrations 复用迁移扫描统计「还剩几个会话没迁完」：
// 待迁移（pending）+ 本进程使用中（active）都算——它们迁完之前 check 不算
// 归零，备份都还有用武之地。
func (a *App) eventLogBackupRemainingMigrations() int {
	scan := a.ScanEventLogMigration()
	remaining := 0
	for _, session := range scan.Sessions {
		if session.Status == "pending" || session.Status == "active" {
			remaining++
		}
	}
	return remaining
}

// PlanEventLogBackupCleanup 是清理前的只读扫描：备份清单、将删清单与体量、
// 保留哪一份，以及迁移是否已归零。
func (a *App) PlanEventLogBackupCleanup() eventLogBackupCleanupPlanView {
	view := eventLogBackupCleanupPlanView{Backups: []eventLogMigrationBackupView{}, Deletable: []eventLogMigrationBackupView{}}
	root := eventLogMigrationProjectsRoot()
	backups, err := eventLogBackupCleanupScan(root)
	if err != nil {
		view.Error = err.Error()
		return view
	}
	view.Backups = backups
	if len(backups) > 0 {
		view.KeepPath = backups[0].Path
		view.KeepBytes = backups[0].Bytes
	}
	for _, backup := range backups[1:] {
		view.Deletable = append(view.Deletable, backup)
		view.DeleteBytes += backup.Bytes
	}
	view.RemainingMigrations = a.eventLogBackupRemainingMigrations()
	return view
}

// RunEventLogBackupCleanup 执行清理：现算清单（不信任 plan 时刻的列表）、复检
// 迁移归零、与迁移互斥，然后从新到旧删除除最近一份外的全部备份。
func (a *App) RunEventLogBackupCleanup() (eventLogBackupCleanupRunView, error) {
	if !eventLogMigrationRunning.CompareAndSwap(false, true) {
		return eventLogBackupCleanupRunView{}, fmt.Errorf("event log migration already running")
	}
	defer eventLogMigrationRunning.Store(false)

	view := eventLogBackupCleanupRunView{Rows: []eventLogBackupCleanupRunRow{}}
	if remaining := a.eventLogBackupRemainingMigrations(); remaining > 0 {
		return view, fmt.Errorf("event log backup cleanup: %d session(s) not yet migrated; migrate them first", remaining)
	}
	backups, err := eventLogBackupCleanupScan(eventLogMigrationProjectsRoot())
	if err != nil {
		return view, err
	}
	if len(backups) > 0 {
		view.KeptPath = backups[0].Path
		// tl1573-r2 缺陷③：保留份作为表格首行（时间从新到旧的其余行在其后）。
		view.Rows = append(view.Rows, eventLogBackupCleanupRunRow{
			Path: backups[0].Path, Bytes: backups[0].Bytes, ModifiedAt: backups[0].ModifiedAt, Outcome: "kept",
		})
	}
	// 从新到旧删（backups 已按时间倒序；[0] 是保留的最近一份）。
	for _, backup := range backups[1:] {
		if err := os.Remove(backup.Path); err != nil {
			view.Failed++
			view.Details = append(view.Details, fmt.Sprintf("%s: %v", backup.Path, err))
			view.Rows = append(view.Rows, eventLogBackupCleanupRunRow{
				Path: backup.Path, Bytes: backup.Bytes, ModifiedAt: backup.ModifiedAt,
				Outcome: "failed", Detail: eventLogMigrationFirstLine(err.Error()),
			})
			continue
		}
		view.Deleted++
		view.DeletedBytes += backup.Bytes
		view.Rows = append(view.Rows, eventLogBackupCleanupRunRow{
			Path: backup.Path, Bytes: backup.Bytes, ModifiedAt: backup.ModifiedAt, Outcome: "deleted",
		})
	}
	return view, nil
}

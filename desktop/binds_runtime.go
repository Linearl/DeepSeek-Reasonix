package main

// binds_runtime.go — tl2065 binds 收拢卷10（runtime 生命周期/守护/配置设施 misc 族）。
// 字节级 cut&paste，零行为变更（垫片/wiring/mock 形态特殊件留根）。撞名适应：wails runtime 裸引用 5 处规范化为 wailsruntime 别名（语义恒等）。登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 34 文件 / 130 方法，字节级搬运（cut&paste）。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
		desktopremote "reasonix/desktop/internal/desktop/remote"
"reasonix/desktop/internal/desktop/appstate"
	"reasonix/desktop/internal/desktop/devtools"
	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/desktop/internal/desktop/session"
	"reasonix/desktop/internal/desktop/settingsview"
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/desktop/internal/desktop/updater"
	"reasonix/desktop/internal/desktop/window"
	"reasonix/internal/acp"
	"reasonix/internal/agent"
	"reasonix/internal/boot"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/forkupdate"
	"reasonix/internal/installlayout"
	"reasonix/internal/provider"
	"reasonix/internal/repair"
	"reasonix/internal/sandbox"
	"reasonix/internal/secrets"
	"reasonix/internal/sessioncatalog"
	"reasonix/internal/stats"
	"reasonix/internal/store"
	"reasonix/internal/workspacelease"
	"runtime"
	goruntime "runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// ListSessionWriteDirs enumerates the in-process sessions that have a live
// controller so the panel can show and target any of them. Session roots are
// per-controller process memory (#9167), so this covers the tabs of the
// current window — tabs still booting (no controller) are skipped.
func (a *App) ListSessionWriteDirs() []*SessionWriteDirsView {
	res := []*SessionWriteDirsView{}
	if a == nil {
		return res
	}
	activeID := ""
	if tab, _ := a.activeTabAndCtrl(); tab != nil {
		activeID = tab.ID
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, tab := range a.tabs {
		if tab == nil || tab.Removed || tab.Ctrl == nil {
			continue
		}
		view := &SessionWriteDirsView{
			TabID:   tab.ID,
			Title:   strings.TrimSpace(tab.TopicTitle),
			Session: []string{},
			Active:  tab.ID == activeID,
		}
		if view.Title == "" {
			view.Title = tab.ID
		}
		if c, ok := tab.Ctrl.(*control.Controller); ok {
			_, _, session := c.QueryAuthorizedWriteDirs()
			view.Session = nonNilSlice(session)
		}
		res = append(res, view)
	}
	sort.Slice(res, func(i, j int) bool {
		if res[i].Active != res[j].Active {
			return res[i].Active
		}
		return res[i].Title < res[j].Title
	})
	return res
}

// sessionWriteDirsController resolves the controller a panel action should
// target: the given tab when set (the picker's selection), else the active tab.
func (a *App) sessionWriteDirsController(tabID string) (*control.Controller, error) {
	_, ctrl := a.activeTabAndCtrl()
	if strings.TrimSpace(tabID) == "" {
		if c, ok := ctrl.(*control.Controller); ok {
			return c, nil
		}
		return nil, fmt.Errorf("no active session for session-scope write directory")
	}
	tab := a.tabByID(tabID)
	if tab == nil || tab.Removed || tab.Ctrl == nil {
		return nil, fmt.Errorf("session %q is not available for write directories", tabID)
	}
	if c, ok := tab.Ctrl.(*control.Controller); ok {
		return c, nil
	}
	return nil, fmt.Errorf("session %q is not available for write directories", tabID)
}

// QueryAuthorizedWriteDirs returns the currently authorized write directories
// for the active workspace: project (config allow_write), global (user-global
// common dirs), and session (active controller's session roots).
func (a *App) QueryAuthorizedWriteDirs() *AuthorizedWriteDirs {
	res := &AuthorizedWriteDirs{Project: []string{}, Global: []string{}, Session: []string{}}
	if a == nil {
		return res
	}
	// Global common dirs are user-level: always read from the user config,
	// independent of the active workspace root or controller (a controller
	// whose workspaceRoot is empty would otherwise hide them).
	if uc, err := config.LoadUserConfigReadOnly(); err == nil && uc != nil {
		res.Global = nonNilSlice(uc.GlobalAllowRoots())
	}
	_, ctrl := a.activeTabAndCtrl()
	if c, ok := ctrl.(*control.Controller); ok {
		p, _, s := c.QueryAuthorizedWriteDirs()
		res.Project = nonNilSlice(p)
		res.Session = nonNilSlice(s)
		return res
	}
	// No live controller: fall back to reading the project config allow_write
	// plus the user-global common dirs.
	if root := a.activeWorkspaceRoot(); root != "" {
		if cfg, err := config.LoadForRootReadOnly(root); err == nil && cfg != nil {
			res.Project = nonNilSlice(cfg.AllowWriteRoots())
			res.Global = nonNilSlice(appendUniq(res.Global, cfg.GlobalAllowRoots()))
		}
	}
	return res
}

// AddAuthorizedWriteDir adds a writable directory at the given scope
// (0=project, 1=session) for the active workspace/session.
func (a *App) AddAuthorizedWriteDir(scope int, dir string) error {
	return a.AddAuthorizedWriteDirForTab("", scope, dir)
}

// AddAuthorizedWriteDirForTab adds a writable directory at the given scope,
// targeting the picked session's controller when tabID is set (#9623); an
// empty tabID keeps the active-tab behavior.
//
// 任务 634：项目级（scope 0）在有活动控制器时走控制器路径——持久化进项目
// reasonix.toml 与 live 基线热授权一起落（此前只写配置，新目录要等会话重建
// 才生效）；无控制器时退回直接写配置。
func (a *App) AddAuthorizedWriteDirForTab(tabID string, scope int, dir string) error {
	if a == nil {
		return fmt.Errorf("no active app")
	}
	if strings.TrimSpace(dir) == "" {
		return fmt.Errorf("directory is required")
	}
	if scope == writeDirScopeSession {
		c, err := a.sessionWriteDirsController(tabID)
		if err != nil {
			return err
		}
		return c.AddAuthorizedWriteDir(sandbox.ApprovalScopeSession, dir)
	}
	// Project scope is workspace-level: honor the picked tab's workspace when
	// one is picked, else the active tab's.
	var root string
	if strings.TrimSpace(tabID) != "" {
		if tab := a.tabByID(tabID); tab != nil {
			a.mu.RLock()
			root = tab.WorkspaceRoot
			a.mu.RUnlock()
		}
	} else {
		root = a.activeWorkspaceRoot()
	}
	if root == "" {
		root = a.activeWorkspaceRoot()
	}
	if root == "" {
		return fmt.Errorf("no active workspace")
	}
	if c, err := a.sessionWriteDirsController(tabID); err == nil {
		return c.AddAuthorizedWriteDir(sandbox.ApprovalScopeProject, dir)
	}
	path := projectConfigPathForWriteAccess(root)
	project := []string{dir}
	if cfg, err := config.LoadForRootReadOnly(root); err == nil && cfg != nil {
		project = nonNilSlice(cfg.AllowWriteRoots())
	}
	if !containsWriteDir(project, dir) {
		project = append(project, dir)
	}
	return config.SetProjectWriteAccess(path, project, "")
}

// RemoveAuthorizedWriteDir removes a writable directory at the given scope
// (0=project, 1=session) for the active workspace/session.
func (a *App) RemoveAuthorizedWriteDir(scope int, dir string) error {
	return a.RemoveAuthorizedWriteDirForTab("", scope, dir)
}

// RemoveAuthorizedWriteDirForTab removes a writable directory at the given
// scope, targeting the picked session's controller when tabID is set (#9623).
//
// 任务 634：项目级移除两级都要落——条目写在项目 reasonix.toml 时走控制器路径
// （持久化与 live 基线移除一起生效，task 157.A 口径）；条目只写在用户级
// [sandbox] allow_write 时（项目文件未定义该键，merged 视图显示的就是用户级
// 列表），只重写项目文件移不掉它，面板上表现为「x 点击无效」。控制器不在时
// 退回直接写项目配置。
func (a *App) RemoveAuthorizedWriteDirForTab(tabID string, scope int, dir string) error {
	if a == nil {
		return fmt.Errorf("no active app")
	}
	if strings.TrimSpace(dir) == "" {
		return fmt.Errorf("directory is required")
	}
	if scope == writeDirScopeSession {
		c, err := a.sessionWriteDirsController(tabID)
		if err != nil {
			return err
		}
		return c.RemoveAuthorizedWriteDir(sandbox.ApprovalScopeSession, dir)
	}
	var root string
	if strings.TrimSpace(tabID) != "" {
		if tab := a.tabByID(tabID); tab != nil {
			a.mu.RLock()
			root = tab.WorkspaceRoot
			a.mu.RUnlock()
		}
	} else {
		root = a.activeWorkspaceRoot()
	}
	if root == "" {
		root = a.activeWorkspaceRoot()
	}
	if root == "" {
		return fmt.Errorf("no active workspace")
	}
	if c, err := a.sessionWriteDirsController(tabID); err == nil {
		if err := c.RemoveAuthorizedWriteDir(sandbox.ApprovalScopeProject, dir); err != nil {
			return err
		}
	} else {
		path := projectConfigPathForWriteAccess(root)
		kept := []string{}
		if cfg, err := config.LoadForRootReadOnly(root); err == nil && cfg != nil {
			for _, p := range cfg.AllowWriteRoots() {
				if writeDirEqual(p, dir) {
					continue
				}
				kept = append(kept, p)
			}
		}
		if err := config.SetProjectWriteAccess(path, kept, ""); err != nil {
			return err
		}
	}
	return removeUserAllowWriteDir(dir)
}

// AddGlobalWriteDir adds a user-global common directory (Settings → Permissions
// → global common dirs). It is honored across every project/session without
// approval, including subdirectories.
func (a *App) AddGlobalWriteDir(dir string) error {
	if a == nil {
		return fmt.Errorf("no active app")
	}
	if strings.TrimSpace(dir) == "" {
		return fmt.Errorf("directory is required")
	}
	_, ctrl := a.activeTabAndCtrl()
	if c, ok := ctrl.(*control.Controller); ok {
		return c.AddGlobalWriteDir(dir)
	}
	// No live controller: persist directly into the user config.
	cfg := []string{dir}
	if uc, err := config.LoadUserConfigReadOnly(); err == nil && uc != nil {
		cfg = nonNilSlice(uc.GlobalAllowRoots())
	}
	if !containsWriteDir(cfg, dir) {
		cfg = append(cfg, dir)
	}
	return config.SetGlobalWriteAccess(cfg)
}

// RemoveGlobalWriteDir removes a user-global common directory.
func (a *App) RemoveGlobalWriteDir(dir string) error {
	if a == nil {
		return fmt.Errorf("no active app")
	}
	if strings.TrimSpace(dir) == "" {
		return fmt.Errorf("directory is required")
	}
	_, ctrl := a.activeTabAndCtrl()
	if c, ok := ctrl.(*control.Controller); ok {
		return c.RemoveGlobalWriteDir(dir)
	}
	cfg := []string{}
	if uc, err := config.LoadUserConfigReadOnly(); err == nil && uc != nil {
		for _, g := range uc.GlobalAllowRoots() {
			if writeDirEqual(g, dir) {
				continue
			}
			cfg = append(cfg, g)
		}
	}
	return config.SetGlobalWriteAccess(cfg)
}

// PickGlobalWriteDir opens a directory picker so the user can choose a folder to
// add to the user-global common-directory list ([sandbox] allow_global) instead
// of typing the path by hand. It only returns the selected absolute path;
// AddGlobalWriteDir performs normalization and writes config.
func (a *App) PickGlobalWriteDir() (string, error) {
	if a == nil || a.ctx == nil {
		return "", nil
	}
	cur := a.activeWorkspaceRoot()
	if strings.TrimSpace(cur) == "" {
		cur, _ = os.Getwd()
	}
	dir, err := wailsruntime.OpenDirectoryDialog(a.ctx, wailsruntime.OpenDialogOptions{
		Title:            "Choose global write directory",
		DefaultDirectory: dialogDefaultDirectory(cur),
	})
	if err != nil || dir == "" {
		return "", err
	}
	return filepath.Clean(dir), nil
}

// escalateStuckInboxForTab is the App-facing S2 adapter called from the 579
// bridge's exhaustion hook. It gates on the master switch before touching the
// watchdog so an off-autopilot tab never schedules anything.
func (a *App) escalateStuckInboxForTab(tabID string, attempts int, lastErr error) {
	if a == nil || a.autopilotResume == nil || strings.TrimSpace(tabID) == "" {
		return
	}
	tab := a.tabByID(tabID)
	if tab == nil {
		return
	}
	a.mu.RLock()
	on := tab.Autopilot
	a.mu.RUnlock()
	if !on {
		return
	}
	a.autopilotResume.escalateInboxStuck(tabID, attempts, lastErr)
}

// observeAutopilotResumeTurnDone is the App-facing S1 tap wired into
// tabEventSink.Emit. Nil-safe for every test-constructed App.
func (a *App) observeAutopilotResumeTurnDone(tabID string, e event.Event) {
	if a == nil || a.autopilotResume == nil {
		return
	}
	a.autopilotResume.observeTurnDone(tabID, e)
}

// observeAutopilotResumeTurnStarted cancels a pending resume when any turn
// starts on the tab (user follow-up during the grace window included).
func (a *App) observeAutopilotResumeTurnStarted(tabID string) {
	if a == nil || a.autopilotResume == nil {
		return
	}
	a.autopilotResume.observeTurnStarted(tabID)
}

// ActiveWorkForTab returns the precise blocker state for one tab. It is a
// preflight aid only; rebuild paths still re-check active work atomically.
func (a *App) ActiveWorkForTab(tabID string) ActiveWorkView {
	if a.registry.IsTab(tabID) {
		view, err := a.remoteActiveWorkForTab(tabID)
		if err != nil {
			// A remote tab whose status cannot be observed must fail closed: the
			// caller must not silently detach potentially mutating work.
			return ActiveWorkView{Running: true, Cancellable: true, Jobs: []JobView{}}
		}
		return view
	}
	return activeWorkForController(a.ctrlForRuntimeTabID(tabID))
}

func (a *App) remoteActiveWorkForTab(tabID string) (ActiveWorkView, error) {
	raw, err := a.RemoteTabStatus(tabID)
	view := ActiveWorkView{Jobs: []JobView{}}
	if err != nil {
		return view, err
	}
	var status struct {
		Running        bool `json:"running"`
		PendingPrompt  bool `json:"pendingPrompt"`
		BackgroundJobs int  `json:"backgroundJobs"`
		Cancellable    bool `json:"cancellable"`
		Jobs           []struct {
			ID        string `json:"id"`
			Kind      string `json:"kind"`
			Label     string `json:"label"`
			Detail    string `json:"detail"`
			Status    string `json:"status"`
			StartedAt int64  `json:"startedAt"`
			Tps       int    `json:"tps,omitempty"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(raw, &status); err != nil {
		return view, err
	}
	view.Running = status.Running || status.BackgroundJobs > 0 || len(status.Jobs) > 0
	view.PendingPrompt = status.PendingPrompt
	view.Cancellable = status.Cancellable || status.Running || status.PendingPrompt || status.BackgroundJobs > 0 || len(status.Jobs) > 0
	for _, job := range status.Jobs {
		view.Jobs = append(view.Jobs, JobView{
			ID: job.ID, Kind: job.Kind, Label: job.Label, Detail: job.Detail,
			Status: job.Status, StartedAt: job.StartedAt, Tps: job.Tps,
		})
	}
	return view, nil
}

// CancelJobsForTab requests cancellation for a stable tab id. The job manager
// keeps cancelled-but-unwinding jobs visible until their done channels close.
func (a *App) CancelJobsForTab(tabID string, jobIDs []string) (JobCancelBatchView, error) {
	result := JobCancelBatchView{Cancelled: []string{}, NotRunning: []string{}}
	seen := map[string]bool{}
	for _, raw := range jobIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		cancelled, err := a.CancelJobForTab(tabID, id)
		if err != nil {
			return result, err
		}
		if cancelled {
			result.Cancelled = append(result.Cancelled, id)
		} else {
			result.NotRunning = append(result.NotRunning, id)
		}
	}
	return result, nil
}

// BackgroundRuntimes returns every process-local runtime that still needs a
// visible recovery path, including runtimes detached by an explicit tab close.
func (a *App) BackgroundRuntimes() []BackgroundRuntimeView {
	a.mu.RLock()
	snapshots := make([]backgroundRuntimeSnapshot, 0, len(a.tabs)+len(a.detachedSessions))
	seen := map[*WorkspaceTab]bool{}
	for _, tab := range a.tabs {
		if tab == nil || seen[tab] {
			continue
		}
		seen[tab] = true
		title := strings.TrimSpace(tab.TopicTitle)
		if title == "" {
			title = strings.TrimSpace(tab.Label)
		}
		snapshots = append(snapshots, backgroundRuntimeSnapshot{id: tab.ID, ctrl: tab.Ctrl, title: title})
	}
	for _, tab := range a.detachedSessions {
		if tab == nil || seen[tab] {
			continue
		}
		seen[tab] = true
		title := strings.TrimSpace(tab.TopicTitle)
		if title == "" {
			title = strings.TrimSpace(tab.Label)
		}
		snapshots = append(snapshots, backgroundRuntimeSnapshot{id: tab.ID, ctrl: tab.Ctrl, detached: true, title: title})
	}
	a.mu.RUnlock()

	out := make([]BackgroundRuntimeView, 0, len(snapshots))
	for _, snapshot := range snapshots {
		work := activeWorkForController(snapshot.ctrl)
		if !work.active() {
			continue
		}
		out = append(out, BackgroundRuntimeView{
			TabID: snapshot.id, Title: snapshot.title, Detached: snapshot.detached,
			Running: work.Running, PendingPrompt: work.PendingPrompt, Jobs: work.Jobs,
		})
	}
	return out
}

func (a *App) ctrlForRuntimeTabID(tabID string) control.SessionAPI {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if strings.TrimSpace(tabID) == "" {
		return a.activeCtrlLocked()
	}
	tab := a.tabByEventSinkIDLocked(tabID)
	if tab == nil {
		return nil
	}
	return tab.Ctrl
}

// RevealBackgroundRuntime activates a visible owner or reopens the exact
// detached session. It never reattaches by workspace alone.
func (a *App) RevealBackgroundRuntime(tabID string) (TabMeta, error) {
	a.mu.RLock()
	if tab := a.tabs[tabID]; tab != nil {
		a.mu.RUnlock()
		if err := a.SetActiveTab(tabID); err != nil {
			return TabMeta{}, err
		}
		a.mu.RLock()
		current := a.tabs[tabID]
		if current == nil {
			a.mu.RUnlock()
			return TabMeta{}, fmt.Errorf("background task is no longer available")
		}
		meta := a.tabMeta(current, true)
		a.mu.RUnlock()
		return enrichTabMeta(meta), nil
	}
	tab := a.tabByEventSinkIDLocked(tabID)
	if tab == nil || tab.Ctrl == nil {
		a.mu.RUnlock()
		return TabMeta{}, fmt.Errorf("background task is no longer available")
	}
	scope := tab.Scope
	workspaceRoot := tab.WorkspaceRoot
	topicID := tab.TopicID
	sessionPath := tabCurrentSessionPath(tab)
	a.mu.RUnlock()
	if strings.TrimSpace(sessionPath) == "" {
		return TabMeta{}, fmt.Errorf("background task session is unavailable")
	}
	return a.OpenTopicSession(scope, workspaceRoot, topicID, sessionPath)
}

// WorkspaceConflictForTab classifies the owner that a Delivery writer is
// currently waiting for. An acquired process-local owner is actionable; when no
// local owner matches, the OS lock is treated as external.
func (a *App) WorkspaceConflictForTab(tabID string) WorkspaceConflictView {
	empty := WorkspaceConflictView{State: "none", OwnerWork: ActiveWorkView{Jobs: []JobView{}}}
	a.mu.RLock()
	var target *WorkspaceTab
	if strings.TrimSpace(tabID) == "" {
		target = a.activeTabLocked()
	} else {
		target = a.tabByEventSinkIDLocked(tabID)
	}
	if target == nil {
		a.mu.RUnlock()
		return empty
	}
	targetCtrl := target.Ctrl
	targetWorkspaceRoot := target.WorkspaceRoot
	a.mu.RUnlock()
	if targetCtrl == nil {
		return empty
	}
	targetState := controllerWorkspaceLeaseState(targetCtrl)
	if !targetState.Waiting {
		return empty
	}
	// Task 883 probe: time the canonicalization only; result and error
	// handling below are untouched.
	probeStarted := time.Now()
	targetRoot, err := workspacelease.CanonicalWorkspace(targetWorkspaceRoot)
	canonicalProbeLease("lease-overlap:target", targetWorkspaceRoot, probeStarted, targetRoot, err)
	if err != nil {
		return empty
	}
	availability := a.DeliveryWorktreeAvailability(targetWorkspaceRoot)

	a.mu.RLock()
	type candidate struct {
		id    string
		ctrl  control.SessionAPI
		root  string
		title string
	}
	candidates := make([]candidate, 0, len(a.tabs)+len(a.detachedSessions))
	seen := map[*WorkspaceTab]bool{}
	for _, tab := range a.runtimeTabsLocked() {
		if tab == nil || tab == target || seen[tab] || tab.Ctrl == nil {
			continue
		}
		seen[tab] = true
		title := strings.TrimSpace(tab.TopicTitle)
		if title == "" {
			title = strings.TrimSpace(tab.Label)
		}
		candidates = append(candidates, candidate{id: tab.ID, ctrl: tab.Ctrl, root: tab.WorkspaceRoot, title: title})
	}
	a.mu.RUnlock()

	for _, candidate := range candidates {
		// Task 883 probe: time the canonicalization only; the candidate loop's
		// ownership check and skip logic are untouched.
		probeStarted := time.Now()
		root, err := workspacelease.CanonicalWorkspace(candidate.root)
		canonicalProbeLease("lease-overlap:candidate", candidate.root, probeStarted, root, err)
		ownerState := controllerWorkspaceLeaseState(candidate.ctrl)
		if err != nil || !ownerState.Acquired {
			continue
		}
		if !leaseDomainsOverlap(targetRoot, targetState, root, ownerState) {
			continue
		}
		ownerScope, ownerLabel := ownerState.HeldScope, ownerState.HeldLabel
		if ownerScope == "" {
			ownerScope, ownerLabel = ownerState.Scope, ownerState.Label
		}
		return WorkspaceConflictView{
			State: "local", OwnerTabID: candidate.id, OwnerTitle: candidate.title,
			OwnerScope: ownerScope, OwnerLabel: ownerLabel,
			OwnerWork: activeWorkForController(candidate.ctrl), CanReveal: true,
			CanCreateWorktree: availability.Available,
		}
	}
	empty.State = "external"
	empty.CanCreateWorktree = availability.Available
	return empty
}

// RevealWorkspaceWriterForTab opens the exact process-local runtime identified
// by WorkspaceConflictForTab. External writers remain non-actionable.
func (a *App) RevealWorkspaceWriterForTab(tabID string) (TabMeta, error) {
	conflict := a.WorkspaceConflictForTab(tabID)
	if conflict.State != "local" || conflict.OwnerTabID == "" {
		return TabMeta{}, fmt.Errorf("the workspace writer is not available in this Reasonix window")
	}
	return a.RevealBackgroundRuntime(conflict.OwnerTabID)
}

// CloseTabWithPolicy makes the old implicit detach behavior an explicit user
// choice. stop_and_close cancels owned work and waits briefly for it to exit;
// when that wait times out the tab is closed anyway and the work is detached to
// the background runtime, so a wedged backend can never leave an unclosable tab
// behind (task 162).
func (a *App) CloseTabWithPolicy(tabID, policy string) error {
	a.registry.Mu.Lock()
	_, isRemote := a.registry.Tabs[tabID]
	a.registry.Mu.Unlock()
	if isRemote {
		switch strings.TrimSpace(policy) {
		case "keep_running":
			return a.CloseRemoteTab(tabID)
		case "stop_and_close":
			work, err := a.remoteActiveWorkForTab(tabID)
			if err != nil {
				return fmt.Errorf("remote work status is unavailable; the task was kept open: %w", err)
			}
			if !work.active() {
				return a.CloseRemoteTab(tabID)
			}
			if err := a.CancelRemoteTab(tabID); err != nil {
				return err
			}
			ids := make([]string, 0, len(work.Jobs))
			for _, job := range work.Jobs {
				ids = append(ids, job.ID)
			}
			if len(ids) > 0 {
				if err := a.CancelRemoteTabJobs(tabID, ids); err != nil {
					return err
				}
			}
			deadline := time.NewTimer(stopAndCloseGrace)
			defer deadline.Stop()
			ticker := time.NewTicker(50 * time.Millisecond)
			defer ticker.Stop()
			for {
				work, err = a.remoteActiveWorkForTab(tabID)
				if err != nil {
					return fmt.Errorf("remote work status is unavailable; the task was kept open: %w", err)
				}
				if !work.active() {
					return a.CloseRemoteTab(tabID)
				}
				select {
				case <-deadline.C:
					slog.Warn("desktop: remote stop-and-close timed out; closing the tab with the work detached",
						"tab", tabID, "grace", stopAndCloseGrace)
					return a.CloseRemoteTab(tabID)
				case <-ticker.C:
				}
			}
		default:
			return fmt.Errorf("unknown close policy %q", policy)
		}
	}
	switch strings.TrimSpace(policy) {
	case "keep_running":
		return a.closeTab(tabID, true)
	case "stop_and_close":
		ctrl := a.ctrlForRuntimeTabID(tabID)
		if ctrl == nil {
			return a.closeTab(tabID, false)
		}
		cancelCtrlWithSource(ctrl, control.CancelSourceCloseTab)
		jobs := ctrl.Jobs()
		ids := make([]string, 0, len(jobs))
		for _, job := range jobs {
			ids = append(ids, job.ID)
		}
		if _, err := a.CancelJobsForTab(tabID, ids); err != nil {
			return err
		}
		deadline := time.NewTimer(stopAndCloseGrace)
		defer deadline.Stop()
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		for {
			if !activeWorkForController(ctrl).active() {
				return a.closeTab(tabID, false)
			}
			select {
			case <-deadline.C:
				slog.Warn("desktop: stop-and-close timed out; closing the tab with the work detached to the background",
					"tab", tabID, "grace", stopAndCloseGrace)
				return a.closeTab(tabID, true)
			case <-ticker.C:
			}
		}
	default:
		return fmt.Errorf("unknown close policy %q", policy)
	}
}

// bindingTabDirsFingerprint captures the tab-derived part of
// knownSessionDirs: open and detached tabs contribute directories the
// registry does not list. Purely in-memory (tab fields + controller state
// read under a.Mu.RLock, the same lock knownSessionDirs holds).
func (a *App) bindingTabDirsFingerprint() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var b strings.Builder
	for _, tab := range a.tabs {
		b.WriteString(tabSessionDir(tab))
		b.WriteByte(0)
	}
	for _, tab := range a.detachedSessions {
		b.WriteString(tabSessionDir(tab))
		b.WriteByte(0)
	}
	return b.String()
}

// bindingResolveKeyOf snapshots the key inputs for one session path. Callers
// must not hold a.Mu or the cache mutex.
func (a *App) bindingResolveKeyOf(sessionPath string) bindingResolveKey {
	return bindingResolveKey{
		projects: configFileStampOf(filepath.Join(desktopConfigDir(), desktopProjectsFile)),
		org:      configFileStampOf(filepath.Join(desktopConfigDir(), desktopProjectOrganizationFile)),
		tabDirs:  a.bindingTabDirsFingerprint(),
	}
}

// bindingResolveLookup serves the cached walk while the entry's key matches
// and every probed file still fingerprints unchanged. fresh=false means the
// caller must run the walk.
func (a *App) bindingResolveLookup(key bindingResolveKey, cachePath string) (sessionBinding, bool, bool) {
	a.bindingResolve.mu.Lock()
	entry := a.bindingResolve.entries[cachePath]
	var probed []bindingFileStamp
	var binding sessionBinding
	var ok, known bool
	if entry != nil && entry.key == key {
		probed = entry.probed
		binding, ok, known = entry.binding, entry.ok, true
	}
	a.bindingResolve.mu.Unlock()
	if !known {
		return sessionBinding{}, false, false
	}
	for _, f := range probed {
		// Task 1161: transcript probes re-validate existence-only (matching
		// how they were captured); everything else keeps the full fingerprint.
		if f.existsOnly {
			if sessionTranscriptStampOf(f.path) != f.stamp {
				return sessionBinding{}, false, false
			}
			continue
		}
		if configFileStampOf(f.path) != f.stamp {
			return sessionBinding{}, false, false
		}
	}
	return binding, ok, true
}

// bindingResolveJoinFlight returns the in-flight walk for cachePath to wait
// on, or creates one and reports created=true (the caller then runs the walk
// and completes the flight).
func (a *App) bindingResolveJoinFlight(cachePath string) (flight *bindingResolveFlight, created bool) {
	a.bindingResolve.mu.Lock()
	defer a.bindingResolve.mu.Unlock()
	if a.bindingResolve.flights == nil {
		a.bindingResolve.flights = map[string]*bindingResolveFlight{}
	}
	if f, ok := a.bindingResolve.flights[cachePath]; ok {
		return f, false
	}
	f := &bindingResolveFlight{done: make(chan struct{})}
	a.bindingResolve.flights[cachePath] = f
	return f, true
}

// bindingResolveCompleteFlight publishes the walk result to joiners and
// removes the flight slot.
func (a *App) bindingResolveCompleteFlight(cachePath string, binding sessionBinding, ok bool) {
	a.bindingResolve.mu.Lock()
	f := a.bindingResolve.flights[cachePath]
	delete(a.bindingResolve.flights, cachePath)
	a.bindingResolve.mu.Unlock()
	if f != nil {
		f.binding, f.ok = binding, ok
		close(f.done)
	}
}

// bindingResolveStore records one completed walk under its key. The walk's
// probe list is the entry's freshness contract, so it must be non-nil even
// for walks that consulted nothing unusual.
func (a *App) bindingResolveStore(key bindingResolveKey, cachePath string, binding sessionBinding, ok bool, probed []bindingFileStamp) {
	a.bindingResolve.mu.Lock()
	defer a.bindingResolve.mu.Unlock()
	if a.bindingResolve.entries == nil {
		a.bindingResolve.entries = map[string]*bindingResolveEntry{}
	}
	if len(a.bindingResolve.entries) >= bindingResolveCacheCapacity {
		a.bindingResolve.entries = map[string]*bindingResolveEntry{}
	}
	a.bindingResolve.entries[cachePath] = &bindingResolveEntry{key: key, ok: ok, binding: binding, probed: probed}
}

// resolveSessionBinding resolves a session path to its saved binding,
// serving repeat and concurrent calls from the task-691 cache (see the file
// comment). The walk itself lives in resolveSessionBindingWalk unchanged.
func (a *App) resolveSessionBinding(sessionPath string) (sessionBinding, bool) {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" {
		return sessionBinding{}, false
	}
	cachePath := bindingResolveKeyPath(sessionPath)
	key := a.bindingResolveKeyOf(sessionPath)
	if binding, ok, fresh := a.bindingResolveLookup(key, cachePath); fresh {
		return binding, ok
	}
	flight, created := a.bindingResolveJoinFlight(cachePath)
	if !created {
		<-flight.done
		return flight.binding, flight.ok
	}
	// The walk is the cache miss cost; a concurrent registry change between
	// our key snapshot and the walk only costs key freshness, not
	// correctness — the stored entry revalidates its own key on lookup. The
	// flight is completed even if the walk panics, so joiners never hang.
	defer func() {
		a.bindingResolveCompleteFlight(cachePath, flight.binding, flight.ok)
	}()
	a.bindingResolve.mu.Lock()
	a.bindingResolve.walks++
	hook := a.bindingResolve.walkHook
	a.bindingResolve.mu.Unlock()
	if hook != nil {
		hook()
	}
	binding, ok, probed := a.resolveSessionBindingWalk(sessionPath)
	a.bindingResolveStore(key, cachePath, binding, ok, probed)
	flight.binding, flight.ok = binding, ok
	return binding, ok
}

// isHeartbeatTopicSession reports whether a tab/detached-runtime's bound topic
// was stamped by the automation scheduler (task 17 origin stamp). A heartbeat
// topic's controller is a live runtime but nobody watches its panel, so
// cascadeSourceCapabilityFor flags it as Heartbeat and the control layer's
// routeAsk screen keeps the child's prompt local instead of forwarding.
// Unknown/absent topicID is NOT a heartbeat — it is the "human by default"
// posture the pre-1022 code had, and the liveness/capability gates still
// guard it.
func (a *App) isHeartbeatTopicSession(topicID string) bool {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" || a == nil || a.topicState == nil {
		return false
	}
	raw, err := a.topicState.AutoMetaRaw("", topicID)
	if err != nil || len(raw) == 0 {
		return false
	}
	return topicOriginIsHeartbeat(raw)
}

// globalColdBatchCandidates enumerates the whole library (every catalog
// target directory — the same surface the Global view lists) and applies the
// tl2001 eligibility policy. Skipped sessions emit their progress row here
// (so the frontend sees them while waves still run); eligible ones return as
// jobs. Paths dedupe across targets — a session indexed under both its
// project dir and an open-tab dir is one candidate, not two.
func (a *App) globalColdBatchCandidates(now time.Time, idleHours int, minBytes int64) ([]coldBatchJob, []coldBatchSessionResult) {
	seen := make(map[string]bool)
	var jobs []coldBatchJob
	var preResults []coldBatchSessionResult
	for _, target := range a.sessionCatalogTargets() {
		for _, meta := range a.listSessionsFromDir(target.Path, "") {
			if meta.DeletedAt != 0 {
				continue
			}
			if seen[meta.Path] {
				continue
			}
			seen[meta.Path] = true
			size := sessionContextBytes(meta.Path)
			ok, reason := coldBatchCompactSelection(now, meta.LastActivityAt, size, idleHours, minBytes)
			result := coldBatchSessionResult{Path: meta.Path, Title: sessionDisplayTitle(meta), BytesBefore: size}
			if !ok {
				result.Status = coldBatchStatusSkipped
				result.Reason = reason
				preResults = append(preResults, result)
				a.emitColdBatchProgress(result)
				continue
			}
			jobs = append(jobs, coldBatchJob{Path: meta.Path, WorkspaceRoot: meta.WorkspaceRoot, Title: result.Title, SizeBytes: size})
		}
	}
	return jobs, preResults
}

// CompactColdSessionsGlobal is the wails entry behind the Global context-menu
// item. Same door as the project batch except the model arm (tl2036 R4
// 口径): an unarmed compact model falls back to the conversation model
// instead of refusing — the log line makes the fallback explicit. The batch
// then runs on a background goroutine in waves; progress and the terminal
// summary travel to the frontend as the usual runtime events.
func (a *App) CompactColdSessionsGlobal() error {
	if compactColdSessionsRunning.CompareAndSwap(false, true) == false {
		return fmt.Errorf("compact cold conversations: a batch is already running; wait for its summary")
	}
	cfg, err := config.Load()
	if err != nil || cfg == nil {
		compactColdSessionsRunning.Store(false)
		return fmt.Errorf("compact cold conversations: read settings: %w", err)
	}
	// tl2036 R4 口径: no armed compact model → serve every summary from the
	// conversation model (agent.compactionDestination's empty-arm lane is
	// byte-for-byte that destination). Declared, not silent.
	modelRef := strings.TrimSpace(cfg.CompactModelLive())
	if modelRef == "" {
		slog.Info("desktop: cold batch compact (global) will serve summaries from the conversation model — no compact model configured")
	}
	idleHours := config.ColdBatchCompactEffectiveIdleHours(cfg)
	minBytes := config.ColdBatchCompactEffectiveMinBytes(cfg)
	procutil.GoSafe("coldBatchCompactGlobal", func() {
		defer compactColdSessionsRunning.Store(false)
		a.executeColdBatchCompactGlobal(modelRef, idleHours, minBytes)
	}, a.panicSink)
	return nil
}

// executeColdBatchCompactGlobal runs the whole-library batch: enumerate +
// filter, dispatch in waves under the hard cap, emit the terminal summary
// through the same done event (WorkspaceRoot stays empty on this scope —
// "global" is the absence of a project root, not a missing field).
func (a *App) executeColdBatchCompactGlobal(modelRef string, idleHours int, minBytes int64) {
	started := time.Now()
	now := time.Now()
	jobs, preResults := a.globalColdBatchCandidates(now, idleHours, minBytes)
	slog.Info("desktop: cold batch compact (global) planned",
		"candidates", len(jobs), "skipped", len(preResults),
		"waveSize", coldBatchCompactWaveSize, "waveInterval", coldBatchCompactWaveInterval().String())

	batchUsage := &coldCacheUsageCapture{}
	compactResults := runColdBatchCompactWaves(jobs, coldBatchCompactWaveSize, coldBatchCompactWaveInterval(), func(job coldBatchJob) coldBatchSessionResult {
		result := a.coldBatchCompactOne(job, batchUsage)
		a.emitColdBatchProgress(result)
		return result
	})

	all := append(preResults, compactResults...)
	payload := coldBatchCompactDonePayload{
		Model:         modelRef,
		DurationMs:    time.Since(started).Milliseconds(),
		Results:       all,
		UsageRequests: batchUsage.requests,
	}
	for _, r := range all {
		switch r.Status {
		case coldBatchStatusCompacted:
			payload.Compacted++
		case coldBatchStatusSkipped:
			payload.Skipped++
		case coldBatchStatusFailed:
			payload.Failed++
		}
	}
	slog.Info("desktop: cold batch compact (global) finished",
		"model", modelRef,
		"compacted", payload.Compacted, "skipped", payload.Skipped, "failed", payload.Failed,
		"durationMs", payload.DurationMs, "usageRequests", payload.UsageRequests,
		"usagePromptTokens", batchUsage.promptTokens, "usageCompletionTokens", batchUsage.completionTokens)
	a.emitColdBatchDone(payload)
}

// CompactColdSessionsForProject is the wails entry behind the project
// context-menu item. It validates the door conditions synchronously (root,
// readable settings) and hands the batch to a background goroutine; progress
// and the terminal summary travel to the frontend as runtime events.
func (a *App) CompactColdSessionsForProject(workspaceRoot string) error {
	workspaceRoot = canonicalColdBatchRoot(workspaceRoot)
	if workspaceRoot == "" {
		return fmt.Errorf("compact cold conversations: no project workspace root was given")
	}
	if compactColdSessionsRunning.CompareAndSwap(false, true) == false {
		return fmt.Errorf("compact cold conversations: a batch is already running; wait for its summary")
	}
	// Serving model: the armed cold compaction model when one is configured;
	// otherwise the conversation model (tl2036 R4 fallback — the tl2001
	// door refusal is retired). The agent side enforces the same rule: the
	// cold lane's compactionDestination falls back to the conversation
	// destination when nothing is armed, so the batch never blocks on the
	// compact model being unset. modelRef == "" is the explicit fallback
	// marker the done summary renders localized.
	cfg, err := config.Load()
	if err != nil || cfg == nil {
		compactColdSessionsRunning.Store(false)
		return fmt.Errorf("compact cold conversations: read settings: %w", err)
	}
	modelRef := strings.TrimSpace(cfg.CompactModelLive())
	idleHours := config.ColdBatchCompactEffectiveIdleHours(cfg)
	minBytes := config.ColdBatchCompactEffectiveMinBytes(cfg)
	procutil.GoSafe("coldBatchCompact", func() {
		defer compactColdSessionsRunning.Store(false)
		a.executeColdBatchCompact(workspaceRoot, modelRef, idleHours, minBytes)
	}, a.panicSink)
	return nil
}

// executeColdBatchCompact enumerates the project's sessions, filters, and
// compacts the eligible ones under the concurrency cap. Every session lands
// in the result list; progress is emitted per completion, the summary at the
// end. Errors are per-session only — the batch itself cannot fail past this
// point.
func (a *App) executeColdBatchCompact(workspaceRoot, modelRef string, idleHours int, minBytes int64) {
	started := time.Now()
	now := time.Now()
	var jobs []coldBatchJob
	var preResults []coldBatchSessionResult
	for _, meta := range a.ListSessions() {
		if meta.DeletedAt != 0 {
			continue
		}
		if canonicalColdBatchRoot(meta.WorkspaceRoot) != workspaceRoot {
			continue
		}
		size := sessionContextBytes(meta.Path)
		ok, reason := coldBatchCompactSelection(now, meta.LastActivityAt, size, idleHours, minBytes)
		result := coldBatchSessionResult{Path: meta.Path, Title: sessionDisplayTitle(meta), BytesBefore: size}
		if !ok {
			result.Status = coldBatchStatusSkipped
			result.Reason = reason
			preResults = append(preResults, result)
			a.emitColdBatchProgress(result)
			continue
		}
		jobs = append(jobs, coldBatchJob{Path: meta.Path, WorkspaceRoot: meta.WorkspaceRoot, Title: result.Title, SizeBytes: size})
	}

	batchUsage := &coldCacheUsageCapture{}
	compactResults := runColdBatchCapped(jobs, coldBatchCompactMaxConcurrency, func(job coldBatchJob) coldBatchSessionResult {
		result := a.coldBatchCompactOne(job, batchUsage)
		a.emitColdBatchProgress(result)
		return result
	})

	all := append(preResults, compactResults...)
	payload := coldBatchCompactDonePayload{
		WorkspaceRoot: workspaceRoot,
		Model:         modelRef,
		DurationMs:    time.Since(started).Milliseconds(),
		Results:       all,
		UsageRequests: batchUsage.requests,
	}
	for _, r := range all {
		switch r.Status {
		case coldBatchStatusCompacted:
			payload.Compacted++
		case coldBatchStatusSkipped:
			payload.Skipped++
		case coldBatchStatusFailed:
			payload.Failed++
		}
	}
	slog.Info("desktop: cold batch compact finished",
		"workspaceRoot", workspaceRoot, "model", modelRef,
		"compactModelFallback", modelRef == "",
		"compacted", payload.Compacted, "skipped", payload.Skipped, "failed", payload.Failed,
		"durationMs", payload.DurationMs, "usageRequests", payload.UsageRequests,
		"usagePromptTokens", batchUsage.promptTokens, "usageCompletionTokens", batchUsage.completionTokens)
	a.emitColdBatchDone(payload)
}

// coldBatchCompactOne compacts a single eligible session on the same chain as
// the task-297 pass: through the live controller when the session has a tab,
// through a throwaway headless build otherwise. Terminal "nothing foldable"
// outcomes count as skips (already-digested short sessions self-skip here —
// the same class the task book's "已压缩为摘要态的短会话自动跳过" names).
func (a *App) coldBatchCompactOne(job coldBatchJob, usage *coldCacheUsageCapture) coldBatchSessionResult {
	result := coldBatchSessionResult{Path: job.Path, Title: job.Title, BytesBefore: job.SizeBytes}
	started := time.Now()
	_, ctrl := a.controllerForSessionPath(job.Path)
	var err error
	if ctrl != nil {
		err = ctrl.CompactForTrigger(a.ctx, "", agent.CompactionTriggerColdBatch)
	} else {
		err = a.headlessCompactWithTrigger(job.Path, job.WorkspaceRoot, usage, agent.CompactionTriggerColdBatch)
	}
	result.DurationMs = time.Since(started).Milliseconds()
	if err != nil {
		if errors.Is(err, agent.ErrNoFoldableRegion) {
			result.Status = coldBatchStatusSkipped
			result.Reason = "nothing foldable remains (already digested)"
			return result
		}
		result.Status = coldBatchStatusFailed
		// Log boundary redaction mirrors the task-297 loop (418 纪律):
		// provider/config echo text must not leak into logs or events.
		result.Reason = secrets.RedactError(err)
		slog.Warn("desktop: cold batch compact failed for one session",
			"path", job.Path, "durationMs", result.DurationMs, "err", result.Reason)
		return result
	}
	result.Status = coldBatchStatusCompacted
	result.BytesAfter = sessionContextBytes(job.Path)
	return result
}

// emitColdBatchProgress pushes one session row to the frontend; silent when
// no wails context exists (tests, offscreen runs) — the emit seam is the
// replaceable tabcore.RuntimeEventsEmitFallback.
func (a *App) emitColdBatchProgress(result coldBatchSessionResult) {
	if a == nil || a.ctx == nil {
		return
	}
	tabcore.RuntimeEventsEmitFallback(a.ctx, coldBatchCompactProgressEvent, result)
}

func (a *App) emitColdBatchDone(payload coldBatchCompactDonePayload) {
	if a == nil || a.ctx == nil {
		return
	}
	tabcore.RuntimeEventsEmitFallback(a.ctx, coldBatchCompactDoneEvent, payload)
}

// CompactionStateForTab reports the tab's in-flight compaction pass, if any.
// Empty tabID answers for the active tab (same convention as ContextUsage).
func (a *App) CompactionStateForTab(tabID string) TabCompactionState {
	_, ctrl := a.tabAndCtrlForUsage(tabID)
	probe, ok := ctrl.(compactionLiveProbe)
	if !ok {
		return TabCompactionState{}
	}
	return session.TabCompactionStateFrom(probe.CompactionLiveState())
}

func (a *App) nextConfigLoadWarningsRevision() uint64 {
	if a == nil {
		return 0
	}
	return a.runtimeEvents.ConfigWarningsRevision.Add(1)
}

func (a *App) configLoadWarningsHandler() func([]string) bool {
	if a == nil {
		return nil
	}
	revision := a.nextConfigLoadWarningsRevision()
	return func(warnings []string) bool {
		return a.emitConfigLoadWarnings(revision, warnings)
	}
}

// emitConfigLoadWarnings transfers ownership of resilient-loader diagnostics
// to the persistent desktop banner. Returning false keeps boot's diagnostic
// notice when no Wails event context is available.
func (a *App) emitConfigLoadWarnings(revision uint64, warnings []string) bool {
	if a == nil || a.ctx == nil || len(warnings) == 0 {
		return false
	}
	owned := append([]string(nil), warnings...)
	a.runtimeEvents.Emit(a.ctx, configLoadWarningsEvent, owned, revision)
	return true
}

// cachedConfigForRoot returns the config snapshot for root, reloading it when
// any tracked source changed since the cached load. Same-root callers
// serialize on the snapshot's own lock, so a slow load delays only that
// root's readers — and EffortForTab still bounds the wait with its timeout
// cap (task 421). Task 889 keeps it as the untimed wrapper for callers that
// only want the config.
func (a *App) cachedConfigForRoot(root string) (*config.Config, error) {
	cfg, _, err := a.cachedConfigForRootTimed(root, nil)
	return cfg, err
}

// cachedConfigForRootTimed is the task-889 instrumented form: same snapshot
// semantics plus the wait/stat/load timing for the effort-read breakdown and
// an optional mark callback announcing each sub-step to the tab's
// effort-read phase trail (nil for callers without a trail, e.g. tests and
// non-effort reads — a nil mark costs nothing).
func (a *App) cachedConfigForRootTimed(root string, mark func(segment string)) (*config.Config, appstate.SnapshotTiming, error) {
	key := filepath.Clean(root)
	a.cfgSnapshotsMu.Lock()
	if a.cfgSnapshots == nil {
		a.cfgSnapshots = make(map[string]*appstate.ConfigSnapshot)
	}
	snap := a.cfgSnapshots[key]
	if snap == nil {
		snap = &appstate.ConfigSnapshot{}
		a.cfgSnapshots[key] = snap
	}
	a.cfgSnapshotsMu.Unlock()
	return configSnapshotGetTimed(snap, root, mark)
}

// cfgSnapshotReloadCount reports how many full loads the root's snapshot has
// performed (0 before the snapshot exists). Task 639: lets the effort read
// breakdown distinguish a warm snapshot hit from a load paid on this read.
func (a *App) cfgSnapshotReloadCount(root string) uint64 {
	a.cfgSnapshotsMu.Lock()
	snap := a.cfgSnapshots[filepath.Clean(root)]
	a.cfgSnapshotsMu.Unlock()
	if snap == nil {
		return 0
	}
	snap.Mu.Lock()
	defer snap.Mu.Unlock()
	return snap.Reloads
}

func (a *App) PendingPromptIdentitiesForTab(tabID string) ([]PromptIdentityView, error) {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if ctrl == nil {
		return []PromptIdentityView{}, a.workspaceNotReadyErr(tab)
	}
	reader, ok := ctrl.(interface {
		PendingPromptIdentities() []control.PromptIdentity
	})
	if !ok {
		return []PromptIdentityView{}, fmt.Errorf("prompt identity replay is unavailable")
	}
	identities := reader.PendingPromptIdentities()
	views := make([]PromptIdentityView, 0, len(identities))
	for _, identity := range identities {
		views = append(views, PromptIdentityView{PromptID: identity.PromptID, TurnID: identity.TurnID, RuntimeEpoch: identity.RuntimeEpoch, Kind: string(identity.Kind)})
	}
	return views, nil
}

// ReplayPendingPromptIdentitiesForTab returns the authoritative identity list
// without re-emitting cards. The existing ReplayPendingPromptsForTab method
// remains the event replay compatibility surface.
func (a *App) ReplayPendingPromptIdentitiesForTab(tabID string) ([]PromptIdentityView, error) {
	return a.PendingPromptIdentitiesForTab(tabID)
}

// AcknowledgePendingPromptsForTab drops every pending prompt of the tab —
// the tl1541「已确认 / 知道了」action. Each prompt dies through the shared
// cancelOwnedPrompt choke point (PromptClosed emit), so the sidebar amber
// pill, the tab-bar waiting marker and any open decision card all clear from
// one source. A live turn blocked behind the dropped prompt is cancelled
// foreground: approval/ask waits wake only on a reply or a cancelled
// context, so dismissing without the cancel would wedge the turn (the same
// pairing rule Controller.close documents for clearAll). Returns how many
// prompts were still pending and were dropped.
func (a *App) AcknowledgePendingPromptsForTab(tabID string) (int, error) {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if ctrl == nil {
		return 0, a.workspaceNotReadyErr(tab)
	}
	abandon, ok := ctrl.(interface{ AbandonPendingPrompts(reason string) int })
	if !ok {
		return 0, fmt.Errorf("this runtime cannot acknowledge pending prompts")
	}
	dropped := abandon.AbandonPendingPrompts("user-acknowledged")
	if dropped > 0 {
		if st := ctrl.RuntimeStatus(); st.Running || st.Finishing {
			cancelCtrlWithSource(ctrl, control.CancelSourceAcknowledge)
		}
	}
	return dropped, nil
}

// ResolvePromptForTab is the canonical exact-identity decision endpoint.
func (a *App) ResolvePromptForTab(tabID, promptID, turnID, runtimeEpoch, kind string, answer PromptAnswerView) error {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if ctrl == nil {
		return a.workspaceNotReadyErr(tab)
	}
	questions := make([]event.AskAnswer, len(answer.Questions))
	for i, q := range answer.Questions {
		questions[i] = event.AskAnswer{QuestionID: q.QuestionID, Selected: q.Selected}
	}
	resolver, ok := ctrl.(interface {
		ResolvePromptExact(control.PromptIdentity, control.PromptAnswer) error
	})
	if !ok {
		return fmt.Errorf("this runtime cannot resolve exact prompts")
	}
	return resolver.ResolvePromptExact(
		control.PromptIdentity{PromptID: promptID, TurnID: turnID, RuntimeEpoch: runtimeEpoch, Kind: control.PromptKind(kind)},
		control.PromptAnswer{Questions: questions, Allow: answer.Allow, Session: answer.Session, Persist: answer.Persist, Action: answer.Action, Feedback: answer.Feedback, Content: answer.Content},
	)
}

// ApproveTabForTurn is the exact-identity approval entry point for new
// frontends. The legacy ApproveTab method remains available to old clients.
func (a *App) ApproveTabForTurn(tabID, turnID, runtimeEpoch, id string, allow, session, persist bool) error {
	ctrl, err := a.validatePromptIdentity(tabID, turnID, runtimeEpoch)
	if err != nil {
		return err
	}
	ctrl.Approve(id, allow, session, persist)
	return nil
}

func (a *App) ResolvePlanDecisionTabForTurn(tabID, turnID, runtimeEpoch, id, action string) error {
	ctrl, err := a.validatePromptIdentity(tabID, turnID, runtimeEpoch)
	if err != nil {
		return err
	}
	return ctrl.ResolvePlanDecision(id, control.PlanDecisionAction(action))
}

func (a *App) ResolveRecoveryTabForTurn(tabID, turnID, runtimeEpoch, id, action, feedback string) error {
	ctrl, err := a.validatePromptIdentity(tabID, turnID, runtimeEpoch)
	if err != nil {
		return err
	}
	return ctrl.ResolveRecovery(id, agent.RecoveryAction(action), feedback)
}

func (a *App) AnswerMCPInteractionForTurn(tabID, turnID, runtimeEpoch, id, action string, content map[string]any) error {
	ctrl, err := a.validatePromptIdentity(tabID, turnID, runtimeEpoch)
	if err != nil {
		return err
	}
	resolver, ok := ctrl.(interface {
		AnswerMCPInteractionChecked(string, string, map[string]any) error
	})
	if !ok {
		return errMCPPromptUnsupported
	}
	return resolver.AnswerMCPInteractionChecked(id, action, content)
}

// enableDeferredRebuildRetry arms the retry loop; called from startup.
func (a *App) enableDeferredRebuildRetry() {
	d := &a.deferredRebuild
	d.mu.Lock()
	defer d.mu.Unlock()
	d.enabled = true
	a.startDeferredRebuildLoopLocked()
}

// startDeferredRebuildLoopLocked starts the loop when it is armed, idle, and
// has work. Callers must hold d.Mu.
func (a *App) startDeferredRebuildLoopLocked() {
	d := &a.deferredRebuild
	if !d.enabled || d.running || d.stopped || len(d.pending) == 0 {
		return
	}
	d.running = true
	if d.stop == nil {
		d.stop = make(chan struct{})
	}
	go a.deferredRebuildLoop(d.stop)
}

// scheduleDeferredRebuild records that tabID needs a runtime refresh for
// setting and starts the retry loop if it is not running yet. Repeated calls
// for the same tab collapse into one retry carrying the latest label.
func (a *App) scheduleDeferredRebuild(tabID, setting string) {
	tabID = strings.TrimSpace(tabID)
	if tabID == "" {
		return
	}
	a.mu.RLock()
	tab := a.tabs[tabID]
	request := deferredRebuildRequest{label: setting, target: tab}
	var snapshot modelSettingsSnapshot
	if tab != nil {
		request.runtimeID = tab.RuntimeID
		snapshot, _ = tab.Ctrl.(modelSettingsSnapshot)
	}
	a.mu.RUnlock()
	if snapshot != nil {
		_, request.revision, _ = snapshot.ModelSettingsState()
	}
	switch setting {
	case deferredStartupBuildLabel:
		request.reason = deferredStartupReason
	case deferredRuntimeReloadLabel:
		request.reason = deferredReloadReason
	}
	d := &a.deferredRebuild
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopped {
		return
	}
	if d.pending == nil {
		d.pending = map[string]deferredRebuildRequest{}
	}
	d.next++
	request.sequence = d.next
	d.pending[tabID] = request
	a.startDeferredRebuildLoopLocked()
}

func (a *App) scheduleDeferredStartupBuild(tabID string) {
	a.scheduleDeferredRebuild(tabID, deferredStartupBuildLabel)
}

func (a *App) deferredRebuildSequence(tabID string) uint64 {
	d := &a.deferredRebuild
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.pending[tabID].sequence
}

func (a *App) clearDeferredRebuildVersion(tabID string, sequence uint64) {
	d := &a.deferredRebuild
	d.mu.Lock()
	defer d.mu.Unlock()
	if sequence != 0 && d.pending[tabID].sequence == sequence {
		delete(d.pending, tabID)
	}
}

func (a *App) deferredRebuildPending(tabID string) bool {
	d := &a.deferredRebuild
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.pending[tabID]
	return ok
}

// stopDeferredRebuildRetry permanently stops the retry loop; used on shutdown
// and by tests.
func (a *App) stopDeferredRebuildRetry() {
	d := &a.deferredRebuild
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopped {
		return
	}
	d.stopped = true
	if d.stop != nil {
		close(d.stop)
	}
}

func (a *App) deferredRebuildLoop(stop <-chan struct{}) {
	ticker := time.NewTicker(deferredRebuildRetryInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			d := &a.deferredRebuild
			d.mu.Lock()
			d.running = false
			d.mu.Unlock()
			return
		case <-ticker.C:
		}
		if a.deferredRebuildTickDone() {
			return
		}
	}
}

// deferredRebuildTickDone runs one retry pass and reports true when the loop
// should exit because nothing is pending anymore.
func (a *App) deferredRebuildTickDone() bool {
	return a.deferredRebuildTick(true)
}

func (a *App) deferredRebuildTick(markIdle bool) bool {
	d := &a.deferredRebuild
	d.mu.Lock()
	if d.stopped || len(d.pending) == 0 {
		if markIdle {
			d.running = false
		}
		d.mu.Unlock()
		return true
	}
	pending := make(map[string]deferredRebuildRequest, len(d.pending))
	maps.Copy(pending, d.pending)
	d.mu.Unlock()

	for tabID, request := range pending {
		a.retryDeferredRebuild(tabID, request)
	}
	return false
}

func (a *App) kickDeferredRebuildRetry() {
	if a.ctx == nil {
		return
	}
	procutil.GoSafe("deferredRebuildKick", func() {
		_ = a.deferredRebuildTick(false)
	}, a.panicSink)
}

func (a *App) retryDeferredRebuild(tabID string, request deferredRebuildRequest) {
	if a.ctx == nil {
		return
	}
	tab := a.tabByID(tabID)
	a.mu.RLock()
	valid := tab != nil && tab == request.target && tab.RuntimeID == request.runtimeID
	a.mu.RUnlock()
	if !valid {
		// The tab is gone; nothing left to refresh.
		a.clearDeferredRebuildVersion(tabID, request.sequence)
		return
	}
	if request.reason == deferredStartupReason {
		a.retryDeferredStartupBuild(tabID, tab, request.sequence)
		return
	}
	if request.reason == deferredReloadReason {
		a.retryDeferredRuntimeReload(tabID, tab, request.sequence)
		return
	}
	// Hold the rebuild mutex across probe + rebuild: the probe briefly acquires
	// the session lease, and a concurrent manual rebuild's ensureSessionLease
	// would see that probe as "held by another runtime" and spuriously defer.
	a.runtimeRebuildMu.Lock()
	defer a.runtimeRebuildMu.Unlock()
	tab.TurnStartMu.Lock()
	defer tab.TurnStartMu.Unlock()
	ctrl := a.controllerForTab(tab)
	if ctrl == nil {
		// Mid-(re)build on another path (provider retarget, workspace repair);
		// racing a second build+swap against it is what this loop must avoid.
		return
	}
	if controllerHasActiveRuntimeWork(ctrl) {
		return
	}
	if !a.deferredRebuildLeaseLooksFree(tab) {
		return
	}
	setting := request.label
	err := a.rebuildSettingTurnLocked(setting, tab, false, false)
	if err == nil {
		// rebuildSettingLocked already cleared the pending entry for the tab it
		// refreshed; just announce it.
		a.noticeForTab(tabID, fmt.Sprintf("%s applied: session refreshed after the lease was released", setting))
		return
	}
	if errors.Is(err, agent.ErrSessionLeaseHeld) {
		return // grabbed back before we could rebuild; keep waiting
	}
	var busy *rebuildBusyError
	if errors.As(err, &busy) {
		return // a turn started meanwhile; retry once it finishes
	}
	// Anything else will not resolve by waiting; give up loudly instead of
	// retrying forever.
	a.clearDeferredRebuildVersion(tabID, request.sequence)
	// codeql[go/clear-text-logging] the flagged chain only carries the provider
	// env-var NAME from config validation errors, never the key value;
	// RedactError also strips any provider-echoed key text.
	slog.Warn("desktop: deferred settings rebuild failed", "setting", setting, "tab", tabID, "err", secrets.RedactError(err))
	a.warnForTab(tabID, fmt.Sprintf("%s was saved but the session could not refresh: %s", setting, secrets.RedactError(err)))
}

// retryDeferredRuntimeReload drives one queued ReloadRuntime pass. The
// probing contract mirrors retryDeferredRebuild: wait for the tab to be
// active and idle and for its lease to look free, then run the boot.Rebuild
// reload; busy/lease answers keep waiting, anything else gives up loudly.
func (a *App) retryDeferredRuntimeReload(tabID string, tab *WorkspaceTab, queuedSequence ...uint64) {
	sequence := a.deferredRebuildSequence(tabID)
	if len(queuedSequence) > 0 {
		sequence = queuedSequence[0]
	}
	// Hold the rebuild mutex across probe + reload: the probe briefly
	// acquires the session lease, and a concurrent rebuild's ensure lease
	// would read that probe as "held by another runtime" and spuriously
	// defer (same contract as retryDeferredRebuild).
	a.runtimeRebuildMu.Lock()
	defer a.runtimeRebuildMu.Unlock()
	ctrl := a.controllerForTab(tab)
	if ctrl == nil {
		// Mid-(re)build on another path; racing a second build+swap against it
		// is what this loop must avoid.
		return
	}
	if controllerHasActiveRuntimeWork(ctrl) {
		return
	}
	if !a.deferredRebuildLeaseLooksFree(tab) {
		return
	}
	err := a.reloadRuntimeTurnLocked(tab)
	if err == nil {
		// rebuildSettingTurnLocked already cleared the pending entry for the
		// tab it refreshed; just announce it.
		a.noticeForTab(tabID, "runtime reloaded after the session went idle")
		return
	}
	if errors.Is(err, agent.ErrSessionLeaseHeld) {
		return // grabbed back before we could reload; keep waiting
	}
	var busy *rebuildBusyError
	if errors.As(err, &busy) {
		return // a turn started meanwhile; retry once it finishes
	}
	// Anything else will not resolve by waiting; give up loudly instead of
	// retrying forever. The error may come from provider/config plumbing and
	// carry credential-shaped values (passwords, resolved API keys) — the
	// tested helper redacts before the text reaches logs or the frontend.
	a.clearDeferredRebuildVersion(tabID, sequence)
	failure := deferredReloadFailedText(err)
	slog.Warn("desktop: "+failure, "tab", tabID)
	a.warnForTab(tabID, failure)
}

func (a *App) retryDeferredStartupBuild(tabID string, tab *WorkspaceTab, queuedSequence ...uint64) {
	sequence := a.deferredRebuildSequence(tabID)
	if len(queuedSequence) > 0 {
		sequence = queuedSequence[0]
	}
	a.runtimeRebuildMu.Lock()
	defer a.runtimeRebuildMu.Unlock()
	if !a.tabHasRetryableStartupLeaseError(tab) {
		a.clearDeferredRebuildVersion(tabID, sequence)
		return
	}
	a.mu.RLock()
	path := strings.TrimSpace(tab.SessionPath)
	a.mu.RUnlock()
	if path != "" && a.attachExistingSessionRuntime(tab, path, a.ctx) {
		a.clearDeferredRebuildVersion(tabID, sequence)
		return
	}
	if !a.deferredRebuildLeaseLooksFree(tab) {
		return
	}
	err := a.rebuildStartupTabLocked(tab)
	if err == nil {
		a.clearDeferredRebuildVersion(tabID, sequence)
		return
	}
	if errors.Is(err, agent.ErrSessionLeaseHeld) {
		return
	}
	a.clearDeferredRebuildVersion(tabID, sequence)
	slog.Warn("desktop: deferred session startup failed", "tab", tabID, "err", err)
}

func (a *App) tabHasRetryableStartupLeaseError(tab *WorkspaceTab) bool {
	if tab == nil {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.tabs[tab.ID] == tab && !tab.Removed && tab.Ctrl == nil && (tab.StartupErrLeaseHeld || tab.ModelApplication.StartupRetry)
}

func (a *App) rebuildStartupTabLocked(tab *WorkspaceTab) error {
	buildCtx, cancel := context.WithCancel(a.bootContext())
	a.mu.Lock()
	if tab == nil || a.tabs[tab.ID] != tab || tab.Removed {
		a.mu.Unlock()
		cancel()
		return nil
	}
	if tab.Ctrl != nil {
		a.mu.Unlock()
		cancel()
		return nil
	}
	if !tab.StartupErrLeaseHeld && !tab.ModelApplication.StartupRetry {
		a.mu.Unlock()
		cancel()
		return nil
	}
	tab.BuildGeneration++
	generation := tab.BuildGeneration
	if tab.BuildCancel != nil {
		tab.BuildCancel()
	}
	tab.BuildCancel = cancel
	tab.Ready = false
	clearTabStartupError(tab)
	a.setSessionRuntimePhaseLocked(tab, sessionRuntimeStarting, nil)
	tab.ActivityStatus = ""
	if tab.Sink == nil {
		tab.Sink = newTabSink(tab.ID, a, a.ctx)
	}
	a.saveTabsLocked()
	a.mu.Unlock()

	a.buildTabControllerWithContext(tab, loadedTabSession{}, buildCtx, generation, cancel)

	a.mu.RLock()
	stillCurrent := false
	var ctrl control.SessionAPI
	startupErr := ""
	leaseHeld := false
	if tab != nil {
		stillCurrent = a.tabs[tab.ID] == tab && !tab.Removed
		ctrl = tab.Ctrl
		startupErr = tab.StartupErr
		leaseHeld = tab.StartupErrLeaseHeld
	}
	a.mu.RUnlock()
	if !stillCurrent || ctrl != nil {
		return nil
	}
	if leaseHeld {
		return agent.ErrSessionLeaseHeld
	}
	if strings.TrimSpace(startupErr) != "" {
		return fmt.Errorf("session startup: %s", startupErr)
	}
	return fmt.Errorf("session startup: controller was not built")
}

func (a *App) tryRecoverStartupLeaseHeldTab(tab *WorkspaceTab) bool {
	if a.ctx == nil || !a.tabHasRetryableStartupLeaseError(tab) {
		return false
	}
	a.runtimeRebuildMu.Lock()
	defer a.runtimeRebuildMu.Unlock()
	sequence := a.deferredRebuildSequence(tab.ID)
	if !a.tabHasRetryableStartupLeaseError(tab) {
		return a.controllerForTab(tab) != nil
	}
	if !a.deferredRebuildLeaseLooksFree(tab) {
		return false
	}
	err := a.rebuildStartupTabLocked(tab)
	if err == nil {
		a.clearDeferredRebuildVersion(tab.ID, sequence)
		return a.controllerForTab(tab) != nil
	}
	if errors.Is(err, agent.ErrSessionLeaseHeld) {
		a.scheduleDeferredStartupBuild(tab.ID)
	} else {
		a.clearDeferredRebuildVersion(tab.ID, sequence)
	}
	return false
}

// deferredRebuildLeaseLooksFree cheaply probes whether the tab's session lease
// could be acquired right now, without touching tab.sessionLease (only the
// serialized rebuild paths may mutate that). The probe path can lag the
// reconciled path the rebuild will use; a stale answer either re-defers on the
// next tick or lets the rebuild fail back into the pending set, so a mismatch
// only delays the retry.
func (a *App) deferredRebuildLeaseLooksFree(tab *WorkspaceTab) bool {
	a.mu.RLock()
	ctrl := tab.Ctrl
	path := strings.TrimSpace(tab.SessionPath)
	a.mu.RUnlock()
	if ctrl != nil {
		if p := strings.TrimSpace(ctrl.SessionPath()); p != "" {
			path = p
		}
	}
	if path == "" {
		return true // nothing to probe; let the rebuild decide
	}
	key := sessionRuntimeKey(path)
	a.mu.RLock()
	rt := a.runtimeBySessionKey[key]
	ownedByTab := rt != nil && rt.Owner == tab
	ownedByOther := rt != nil && rt.Owner != nil && rt.Owner != tab && a.runtimeOwnerLiveLocked(rt)
	a.mu.RUnlock()
	if ownedByOther {
		return false
	}
	if ownedByTab && tab.SessionLeaseRuntimeKey() == key {
		return true
	}
	lease, err := agent.TryAcquireSessionLease(key)
	if err != nil {
		if sameCurrentProcessLease(err) {
			// The registry ruled out a live sibling owner above, so this is an
			// orphaned current-process lease. Let the rebuild helper reclaim it
			// under runtimeRebuildMu instead of looping against our own marker.
			return true
		}
		return !errors.Is(err, agent.ErrSessionLeaseHeld)
	}
	lease.Release()
	return true
}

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

// GetForkNoticeState resolves the notice gate for this launch. Read errors
// resolve to "don't show" — a broken config must never nag.
func (a *App) GetForkNoticeState() ForkNoticeState {
	state := ForkNoticeState{}
	if running := strings.TrimSpace(versionSwitchRunningVersion()); running != "" {
		state.Version = running
	}
	cfg, err := config.LoadUserConfigReadOnly()
	if err != nil || cfg == nil {
		return state
	}
	state.Enabled = cfg.DesktopForkNoticeEnabled()
	state.Muted = cfg.Desktop.ForkNoticeMuted
	state.ShouldShow = forkNoticeShouldShow(state.Enabled, state.Muted, cfg.Desktop.ForkNoticeLastVersion, state.Version)
	return state
}

// AcknowledgeForkNotice records that the notice fired for this version. The
// frontend calls it when the dialog is actually raised (write-before-show),
// so the same version never prompts twice across restarts.
func (a *App) AcknowledgeForkNotice(version string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.AcknowledgeForkNoticeVersion(version) })
}

// DismissForkNoticeForever stores the 「下次不提醒」 answer: no future version
// swap raises the notice again until the lab switch is turned off and back on.
func (a *App) DismissForkNoticeForever() error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetDesktopForkNoticeMuted(true) })
}

// ForkListReleases lists the fork channel's complete desktop releases, newest
// first, for the version page's release list (tl1693). Never returns a UI-facing
// error: a failed lookup is an expected environment condition and comes back as
// {failed: true} — the caller degrades silently (availability first).
func (a *App) ForkListReleases() *ForkReleaseList {
	c, err := forkCheckClient()
	if err != nil {
		slog.Info("update: fork release list client unavailable; list skipped", "err", err)
		return &ForkReleaseList{Releases: []ForkReleaseItem{}, Failed: true}
	}
	rels, err := forkListSeam(a.reqCtx(), c)
	if err != nil {
		if forkupdate.RateLimited(err) {
			slog.Info("update: fork release list rate limited; list skipped")
		} else {
			slog.Info("update: fork release list unreachable; list skipped", "err", err)
		}
		return &ForkReleaseList{Releases: []ForkReleaseItem{}, Failed: true}
	}
	running, _ := forkupdate.ParseForkVersion(version)
	items := make([]ForkReleaseItem, 0, len(rels))
	for i := range rels {
		rel := &rels[i]
		notes := rel.Notes
		if len(notes) > forkReleaseNotesLimit {
			notes = notes[:forkReleaseNotesLimit]
		}
		assets := make([]ForkReleaseAsset, 0, len(rel.Assets))
		for _, asset := range rel.Assets {
			assets = append(assets, ForkReleaseAsset{Name: asset.Name, URL: asset.URL, Size: asset.Size})
		}
		item := ForkReleaseItem{
			Tag:     rel.Tag,
			Version: rel.Version,
			Notes:   notes,
			Current: running.String() != "" && rel.Version == running.String(),
			Assets:  assets,
		}
		if !rel.Published.IsZero() {
			item.Published = rel.Published.UTC().Format(time.RFC3339)
		}
		items = append(items, item)
	}
	return &ForkReleaseList{Releases: items, Failed: false}
}

// ForkApplyUpdate is the fork's one-action seamless update (tl1680). expectedVersion
// pins the checked release so a channel pointer change cannot silently swap the
// payload; requestID streams the "updater:progress" events.
func (a *App) ForkApplyUpdate(expectedVersion, requestID string) error {
	requestID = strings.TrimSpace(requestID)
	if !updaterRequestIDRE.MatchString(requestID) {
		return fmt.Errorf("update: invalid request id")
	}
	expectedVersion = strings.TrimSpace(expectedVersion)
	target, ok := forkupdate.ParseForkVersion(expectedVersion)
	if !ok {
		return fmt.Errorf("update: invalid fork version %q", expectedVersion)
	}

	finish, err := a.beginUpdaterOperation(requestID)
	if err != nil {
		return err
	}
	// One owner covers download -> stage -> publish -> relaunch, mirroring the
	// official path's single-owner guarantee.
	defer finish()

	channel := runningUpdateChannel()
	// The same pending-transaction healing pass the official path runs before
	// paying download costs: a stuck previous update must not strand the user
	// mid-download.
	if err := a.reconcilePendingUpdateForRequest(requestID, &updater.CachedUpdate{
		Channel: channel,
		Version: target.String(),
	}); err != nil {
		return err
	}

	// Platform scope (tl1680 v1): the publish path needs the complete release
	// unit in a versioned layout. Outside that, route to the manual download
	// page — an explicit refusal with a working alternative, never noise.
	if !forkApplyGate() {
		profile := updater.InstallProfile{
			Mode:          updater.InstallModeManual,
			CanSelfUpdate: false,
			ManualReason: fmt.Sprintf(
				"one-click fork updates currently support Windows versioned installs; download from %s",
				forkupdate.ReleasesPage,
			),
		}
		return a.requireManualUpdate(requestID, channel, target.String(), profile)
	}

	c, err := forkCheckClient()
	if err != nil {
		return a.failUpdate(requestID, channel, target.String(), err)
	}
	rel, err := checkForkRelease(a.reqCtx(), c)
	if err != nil {
		return a.failUpdate(requestID, channel, target.String(), fmt.Errorf(
			"fork release channel unreachable; the pinned version %s cannot be downloaded right now", target.String(),
		))
	}
	if err := ensureExpectedUpdateVersion(channel, target.String(), rel.Version); err != nil {
		return a.failUpdate(requestID, channel, target.String(), err)
	}
	asset, ok := rel.SelectPlatformAsset(runtime.GOOS, runtime.GOARCH)
	if !ok {
		return a.failUpdate(requestID, channel, target.String(), fmt.Errorf(
			"fork release %s has no artifact for %s/%s", rel.Version, runtime.GOOS, runtime.GOARCH,
		))
	}

	v4, _ := httpClientIPv4() // best-effort IPv4 fallback; nil just means retries reuse c
	data, err := downloadForChannel(a.reqCtx(), c, v4, channel, asset.URL, asset.Size, func(rcv, total int64) {
		a.emitProgress(requestID, channel, target.String(), "downloading", rcv, total, "")
	})
	if err != nil {
		return a.failUpdate(requestID, channel, target.String(), err)
	}

	a.emitProgress(requestID, channel, target.String(), "verifying", asset.Size, asset.Size, "")
	stagingDir, err := forkStagingDir()
	if err != nil {
		return a.failUpdate(requestID, channel, target.String(), err)
	}
	if err := stageForkReleaseUnit(data, stagingDir, target.String()); err != nil {
		return a.failUpdate(requestID, channel, target.String(), err)
	}

	a.emitProgress(requestID, channel, target.String(), "installing", asset.Size, asset.Size, "")
	if _, err := forkPublishSeam(a, stagingDir, target.String()); err != nil {
		return a.failUpdate(requestID, channel, target.String(), err)
	}
	// publishStagedVersion has committed the swap and scheduled the relaunch;
	// surface the final phase for the frontend the same way the official path
	// does before its own exit.
	a.emitProgress(requestID, channel, target.String(), "relaunching", 0, 0, "")
	return nil
}

func (a *App) startMainThreadWatchdog() {
	if !mainThreadWatchdogSupported() {
		return
	}
	a.hangWatchdogMu.Lock()
	if a.hangWatchdogCancel != nil {
		a.hangWatchdogMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.hangWatchdogCancel = cancel
	mainThreadHangReported.Store(false)
	recordMainThreadHeartbeat(time.Now())
	startNativeMainThreadHeartbeat(uint64(mainThreadHeartbeatInterval / time.Millisecond))
	a.hangWatchdogMu.Unlock()

	procutil.GoSafe("mainThreadHangWatchdog", func() {
		a.watchMainThreadHeartbeat(ctx)
	}, a.panicSink)
}

func (a *App) stopMainThreadWatchdog() {
	if !mainThreadWatchdogSupported() {
		return
	}
	a.hangWatchdogMu.Lock()
	cancel := a.hangWatchdogCancel
	a.hangWatchdogCancel = nil
	a.hangWatchdogMu.Unlock()
	if cancel != nil {
		cancel()
	}
	stopNativeMainThreadHeartbeat()
}

func (a *App) watchMainThreadHeartbeat(ctx context.Context) {
	ticker := time.NewTicker(mainThreadHangCheckInterval)
	defer ticker.Stop()
	lastCheck := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			gap := now.Sub(lastCheck)
			lastCheck = now
			a.mainThreadWatchdogTick(now, gap)
		}
	}
}

// mainThreadWatchdogTick judges one watchdog observation. gap is the wall time
// since the previous tick — it exceeds the hang threshold whenever the process
// or the machine was suspended between ticks (issue #38), because the native
// heartbeat and this ticker freeze together and cannot catch up on resume.
// A stale heartbeat alone is no longer evidence of a hang: platforms with a
// live probe re-check the message loop synchronously and close the observation
// as a pause unless the probe still finds the window unresponsive.
func (a *App) mainThreadWatchdogTick(now time.Time, gap time.Duration) {
	if probeMainThread == nil && resetMainThreadHeartbeatAfterGap(gap, now) {
		return
	}
	age, last, ok := mainThreadHeartbeatAge(now)
	if !ok || age < mainThreadHangThreshold {
		return
	}
	probe := mainThreadProbeResult{}
	if probeMainThread != nil {
		probe = probeMainThread()
		recordMainThreadProbeOutcome(probe)
		if probe.Status != mainThreadProbeHung {
			recordMainThreadPaused(now, age, probe)
			return
		}
	}
	if mainThreadHangReported.CompareAndSwap(false, true) {
		a.recordMainThreadHang(age, last, now, probe)
	}
}

func (a *App) recordMainThreadHang(age time.Duration, lastHeartbeat, observedAt time.Time, probe mainThreadProbeResult) {
	report := mainThreadHangReport(age, lastHeartbeat, observedAt, probe)
	wrote := writePendingReport(report, true)
	if m := a.metrics.Load(); m != nil {
		m.Inc("desktop_hang", mainThreadMetricBucket())
		m.Inc("desktop_hang_age", hangAgeBucket(age))
		m.Persist()
	}
	attrs := []any{
		"age", age.Round(time.Millisecond).String(),
		"lastHeartbeat", lastHeartbeat.Format(time.RFC3339),
		"probed", probeMainThread != nil,
	}
	if probeMainThread != nil {
		// Only quote the probe verdict when a live probe actually ran; the
		// zero result would read as "responsive" and mislead a postmortem.
		attrs = append(attrs, "probe", probe.describe(), "probeElapsed", probe.Duration.Round(time.Millisecond).String())
	}
	attrs = append(attrs, "stackBytes", len(report.Stack), "pendingReport", wrote)
	slog.Warn("desktop: native UI thread heartbeat stalled", attrs...)
}

// ReportJankRecord appends one frontend jank event to logs/perf/jank-YYYYMMDD.jsonl.
// The record arrives as a JSON object string built by crash.ts (reason + label +
// performance snapshot + sampled long-task frames + recent breadcrumbs); this
// side validates the envelope, scrubs paths/secrets with the upload path's
// scrubbers, stamps server-side arrival time (same clock as the perf samples),
// caps the size, and appends. Fire-and-forget from the frontend: a failing
// diagnostic must never surface as user-visible errors, so failures only log.
func (a *App) ReportJankRecord(record string) {
	record = strings.TrimSpace(record)
	if record == "" {
		return
	}
	now := time.Now()
	var payload map[string]any
	if err := json.Unmarshal([]byte(record), &payload); err != nil {
		// Not a valid object: keep the rejection itself observable (304 纪律 —
		// a silent drop here would read as "no jank happened").
		slog.Warn("desktop: jank record rejected", "reason", "invalid json", "bytes", len(record))
		return
	}
	scrubJankStrings(payload)
	payload["ts"] = now.UTC().Format(time.RFC3339Nano)
	compact, err := json.Marshal(payload)
	if err != nil {
		slog.Warn("desktop: jank record rejected", "reason", "unserializable", "err", err)
		return
	}
	if len(compact) > jankMaxRecordBytes {
		shrunken := map[string]any{
			"ts":        payload["ts"],
			"truncated": true,
			"bytes":     len(compact),
		}
		if reason, ok := payload["reason"].(string); ok {
			shrunken["reason"] = reason
		}
		if label, ok := payload["label"].(string); ok {
			shrunken["label"] = label
		}
		compact, _ = json.Marshal(shrunken)
	}
	path := jankDayPath(now)
	if err := appendJankLine(path, compact); err != nil {
		slog.Warn("desktop: jank record write failed", "path", path, "err", err)
		return
	}
	slog.Info("desktop: jank record", "path", path, "reason", fmt.Sprint(payload["reason"]))
}

func (a *App) releaseDesktopDiagnosticsOwnership() {
	if a == nil || a.DiagnosticsOwnerRelease == nil {
		return
	}
	a.DiagnosticsOwnerRelease()
	a.DiagnosticsOwnerRelease = nil
	a.DiagnosticsOwner = false
	a.DiagnosticsConfigLoaded = false
	a.DiagnosticsTelemetry = false
}

func (a *App) markDesktopHealthy() {
	a.startupReady.Store(true)
	a.lifecycle.tracker.markAsync("healthy")
}

func (a *App) handleDesktopFrontendTimeout(source string) {
	if a == nil || goruntime.GOOS != "linux" || a.desktopShell.linuxRecovery == nil {
		return
	}
	a.desktopShell.linuxRecovery.requestCompatibilityRestart(source)
}

func (a *App) reportLinuxWebKitFrontendReady() {
	if a == nil || a.desktopShell.linuxRecovery == nil {
		return
	}
	a.desktopShell.linuxRecovery.frontendReady()
}

func (a *App) recordWebKitNativeDiagnostic(event webKitNativeEvent) {
	if a == nil {
		return
	}
	report, outcome, failureBucket := webKitNativeFailureReport(event)
	_ = writePendingReport(report, true)
	a.recordDiagnosticMetric("desktop_web_runtime_failure", failureBucket)
	a.recordDiagnosticMetric("desktop_web_runtime_outcome", outcome)
}

// preRepairSpliceBusyFor 与 events sweep tick 的 busy 判定同一语义：真在
// 工作（运行中 turn/待答 prompt）或刚活跃（同一让路窗口）的本进程 tab 会
// 话让路；外部 lease 持有即 busy。判定失败保守让路。
func (a *App) preRepairSpliceBusyFor(ownerPath string, now time.Time) bool {
	if _, ctrl := a.controllerForSessionPath(ownerPath); ctrl != nil {
		activeWork, readable := false, false
		if rs, ok := ctrl.(control.RuntimeStateReader); ok {
			readable = true
			activeWork = rs.RuntimeStateSnapshot().ActiveWork()
		}
		lastActivity := ownerActivityAt(ownerPath, now)
		return eventsIdleSweepBusyFor(true, activeWork, lastActivity, now, readable)
	}
	if leaseInfo, leaseErr := agent.LoadSessionLeaseInfo(ownerPath); leaseErr == nil && leaseInfo != nil {
		return true
	}
	return false
}

// ListPreRepairBackups 列出全库的改写前备份目录，供版本与副本面板的
// 「改写前备份」分区展示。只读，绝不改动任何备份字节。
func (a *App) ListPreRepairBackups() ([]PreRepairBackupView, error) {
	return preRepairBackupViewsIn(preRepairScanRoots()), nil
}

// preRepairCleanupGate 是删除闸：校验 backupDir 可删，通过时返回 stem
// 与体量。所有拒绝都各留一行 slog（tl1414 纪律：拒绝必须可归因）。
//
// tl1646（2026-11-16 用户裁决）：tl1603 的「唯一退路」闸退役——宿主已不在
// 的孤儿副本一律放行（前端确认弹窗承担「唯一副本、不可恢复」警示），此处
// 只保留健康闸；宿主在不在只决定要不要体检。
//
// tl1834（2026-11-27 用户令）第四件：force=true 旁路**健康闸**（活宿主体检），
// 其余一切照旧——路径闸（knownSessionDirs 包含校验+stem 形态）与回收站语义
// 全保留。语义边界：force 服务「用户明示要清理」的健康保护豁免，不改变物理
// 失败（gone/trash-failed/permanent-only 照实拒绝——force 不命令文件系统）。
// 前端契约：force 只在用户对失败清单明示确认后传入（强制删除弹窗）。
//
// healthCache 是批量面的宿主健康读数缓存（owner→healthy；nil=单删不缓存）——
// 同一会话的多份备份在批内只重放一次宿主日志。force=true 时健康体检整段
// 跳过，缓存不读不写。
//
// 路径闸与 validateSessionPath 同一纪律：会话目录包含关系（Rel 不越界）+
// symlink 解析后的二次包含校验；目录名必须能拆出 <stem>.pre-repair-<stamp>
// 形态。任意文件系统路径在这里全部拒绝。
func (a *App) preRepairCleanupGate(backupDir string, healthCache map[string]bool, force bool) (stem string, bytes int64, err error) {
	backupDir = filepath.Clean(strings.TrimSpace(backupDir))
	if backupDir == "." || filepath.VolumeName(backupDir) == backupDir {
		slog.Warn("desktop: pre-repair delete refused", "reason", "empty path")
		return "", 0, fmt.Errorf("no backup path given")
	}
	base := filepath.Base(backupDir)
	stem, _, ok := preRepairStemOf(base)
	if !ok {
		slog.Warn("desktop: pre-repair delete refused", "reason", "not a pre-repair backup name", "path", backupDir)
		return "", 0, fmt.Errorf("not a pre-repair backup directory: %s", base)
	}
	parent := filepath.Dir(backupDir)
	info, statErr := os.Lstat(backupDir)
	if statErr != nil {
		slog.Warn("desktop: pre-repair delete refused", "reason", "backup vanished", "path", backupDir, "err", statErr)
		return "", 0, fmt.Errorf("backup no longer exists: %s", base)
	}
	if !info.IsDir() {
		slog.Warn("desktop: pre-repair delete refused", "reason", "backup is not a directory", "path", backupDir)
		return "", 0, fmt.Errorf("not a pre-repair backup directory: %s", base)
	}
	// 已知会话目录包含闸（宿主文件在哪，备份就在哪；列表只见于这些根）。
	if !a.pathInsideKnownSessionDirs(parent, backupDir) {
		slog.Warn("desktop: pre-repair delete refused", "reason", "outside known session dirs", "path", backupDir)
		return "", 0, fmt.Errorf("backup path outside known session directories")
	}
	// ── 健康闸：活宿主才体检（宿主不在=孤儿副本，tl1646 放行；宿主的内容
	// 已随删除链搬走的形态同样无从体检也不必体检）。tl1787 新 14 案例的同族
	// 扩展：宿主转录躺在 .trash 桶里 = 已归档态而非活宿主——归档链把宿主与
	// 备份一起搬进桶（store.SessionTrashSidecars glob），桶内 owner「存在」
	// 但它是随对话归档的工件；按活宿主体检会对已归档会话报 owner-unhealthy
	// 拒删（fork开发-新14 现场：projection_overflow）。已归档放行，活跃宿主
	// 保护不变。──
	owner := filepath.Join(parent, stem+store.SessionTranscriptSuffix)
	ownerLive := false
	if oinfo, oerr := os.Lstat(owner); oerr == nil && !oinfo.IsDir() {
		ownerLive = !preRepairOwnerArchived(owner)
	}
	// tl1834: force=true 旁路健康体检——用户对失败清单明示确认后的豁免通道
	// （「不应该限制我删除」的强制版：保护闸可以越过，决定权仍在用户）。
	if ownerLive && !force {
		var report agent.SessionHealthReport
		if cached, hit := healthCache[owner]; hit {
			// 批内缓存只存 verdict；缓存命中即视为健康通过（未通过的宿主在第
			// 一份备份上就已经拒绝，带 codes 的日志已经落过，这里不重放）。
			if !cached {
				return "", 0, fmt.Errorf("the owner session is not healthy (cached verdict) — this backup is its way back, repair the session first: %s", base)
			}
		} else {
			report = preRepairHealthInspect(owner, agent.HealthInspectOptions{})
			if healthCache != nil {
				healthCache[owner] = report.Healthy
			}
			if !report.Healthy {
				codes := make([]string, 0, len(report.Issues))
				for _, issue := range report.Issues {
					codes = append(codes, issue.Code)
				}
				slog.Warn("desktop: pre-repair delete refused", "reason", "owner session unhealthy",
					"path", backupDir, "owner", owner, "codes", strings.Join(codes, ","))
				return "", 0, fmt.Errorf("the owner session is not healthy (%s) — this backup is its way back, repair the session first: %s",
					strings.Join(codes, ","), base)
			}
		}
	}
	return stem, preRepairBackupBytes(backupDir), nil
}

// pathInsideKnownSessionDirs 判 target 是否落在某个已知会话目录内（含 symlink
// 解析后的二次校验，validateSessionPath 同一纪律）。
func (a *App) pathInsideKnownSessionDirs(parent, target string) bool {
	if !pathContainedBy(target, parent) {
		return false
	}
	for _, dir := range a.knownSessionDirs() {
		if pathContainedBy(parent, dir) {
			return true
		}
	}
	return false
}

// trashPreRepairBackupDir 是删除执行的单点：E5 闸通过后把整个备份目录送进
// OS 回收站；预检判「树内超长路径收不进桶」时（tl1658 现场②，285>260 实测
// 现场）自动走短路径中转二段入桶——回收站语义保住，死锁解除。返回是否经
// 中转（回执/裁决文案需要区分：中转项的还原位置不同）。锁
// （a.sessionRemovalMu）由调用方持有。
func (a *App) trashPreRepairBackupDir(backupDir string) (staged bool, err error) {
	trashErr := trashWorkspacePaths([]string{backupDir})
	if trashErr == nil {
		slog.Info("desktop: pre-repair backup deleted to recycle bin", "path", backupDir)
		return false, nil
	}
	if errors.Is(trashErr, errTrashLongPath) {
		if stageErr := preRepairTrashViaShortStaging(backupDir); stageErr == nil {
			slog.Info("desktop: pre-repair backup deleted to recycle bin via short-path staging", "path", backupDir)
			return true, nil
		} else {
			// 中转也不可行：把原始长路径拒绝原样上抛（errors.Is 链保留）——
			// 上层据此给 permanentOnly 裁决，用户明示后才允许永久删除。
			slog.Warn("desktop: pre-repair delete could not be staged for the recycle bin", "path", backupDir, "trash_err", trashErr, "staging_err", stageErr)
			return false, trashErr
		}
	}
	slog.Warn("desktop: pre-repair delete failed at the recycle bin", "path", backupDir, "err", trashErr)
	return false, trashErr
}

// DeletePreRepairBackup 删单个改写前备份目录（面板行内「删除」按钮）。先过
// 健康闸（活宿主体检，tl1646 后唯一保留的闸），通过后整目录送 OS 回收站
// （可从系统回收站原位还原）；树内超长路径收不进桶时自动走短路径中转二段
// 入桶（tl1658①）。孤儿副本（宿主已不在）不再拒绝——删除决定权在用户，
// 前端确认弹窗明示「唯一副本、不可恢复」（tl1646）。中转也不可行时返回
// permanentOnly 裁决（tl1658②），由前端出明示弹窗。
// tl1834 件4：force=true 旁路健康闸（前端强制删除弹窗明示确认后传入；
// 见 preRepairCleanupGate 的语义边界注释）。
func (a *App) DeletePreRepairBackup(dir string, force bool) (PreRepairDeleteView, error) {
	backupDir := filepath.Clean(strings.TrimSpace(dir))
	if backupDir == "." {
		return PreRepairDeleteView{}, fmt.Errorf("no backup path given")
	}
	a.sessionRemovalMu.Lock()
	defer a.sessionRemovalMu.Unlock()
	gatedStem, _, err := a.preRepairCleanupGate(backupDir, nil, force)
	if err != nil {
		return PreRepairDeleteView{}, friendlySessionFileError(err)
	}
	staged, trashErr := a.trashPreRepairBackupDir(backupDir)
	if trashErr != nil {
		if errors.Is(trashErr, errTrashLongPath) {
			// 死锁出口（tl1658②）：中转不可行，回收语义走不通。目录原样
			// 未动，裁决交前端——只有用户在明示弹窗确认后才会走永久删除桥。
			slog.Warn("desktop: pre-repair delete verdict is permanent-only (recycle bin and staging both refused)", "path", backupDir, "err", trashErr)
			return PreRepairDeleteView{PermanentOnly: true, Detail: trashErr.Error()}, nil
		}
		return PreRepairDeleteView{}, friendlySessionFileError(trashErr)
	}
	slog.Info("desktop: pre-repair backup deleted", "label", preRepairBackupLabel(backupDir, gatedStem), "path", backupDir)
	return PreRepairDeleteView{Trashed: true, ViaStaging: staged}, nil
}

// DeletePreRepairBackupPermanent 永久删除单个改写前备份目录（tl1658②兜底，
// DeleteWorkspaceEntriesPermanent 同一先例：前端必须先弹「永久删除不可恢复」
// 的明示确认再调用）。健康闸照常体检——活宿主不健康时其改写前快照是唯一的
// 回头路，兜底默认不允许旁路它（tl1116 纪律在永久路径上同等生效）。
// tl1834 件4：force=true 与回收站通道同一豁免口径——前端强制删除弹窗明示
// 确认后传入（用户拍板优先于保护闸，契约与 DeletePreRepairBackup 一致；
// 越过保护闸的仍是「明示确认后的删除」，不是任何流的默认通道）。
func (a *App) DeletePreRepairBackupPermanent(dir string, force bool) error {
	backupDir := filepath.Clean(strings.TrimSpace(dir))
	if backupDir == "." {
		return fmt.Errorf("no backup path given")
	}
	a.sessionRemovalMu.Lock()
	defer a.sessionRemovalMu.Unlock()
	gatedStem, _, err := a.preRepairCleanupGate(backupDir, nil, force)
	if err != nil {
		return friendlySessionFileError(err)
	}
	if err := os.RemoveAll(backupDir); err != nil {
		slog.Warn("desktop: pre-repair permanent delete failed", "path", backupDir, "err", err)
		return friendlySessionFileError(err)
	}
	slog.Info("desktop: pre-repair backup permanently deleted (explicit user verdict)", "label", preRepairBackupLabel(backupDir, gatedStem), "path", backupDir)
	return nil
}

// emitPreRepairCleanupProgress 把一条批量进度推给前端；ctx 缺失（离屏/测试）
// 时静默跳过（emitEventLogMigrationProgress 同一形态）。
func (a *App) emitPreRepairCleanupProgress(index, total int, label, status string) {
	if a == nil || a.ctx == nil {
		return
	}
	tabcore.RuntimeEventsEmitFallback(a.ctx, preRepairCleanupProgressEvent, map[string]any{
		"index":  index,
		"total":  total,
		"label":  label,
		"status": status,
	})
}

// DeletePreRepairBackups 批量清理改写前备份（面板「清理所选/清理全组」）。
// 逐条过同一健康闸（活宿主健康读数在批内按宿主缓存——同一会话的多份备份只
// 重放一次），逐条送回收站（超长路径自动短路径中转，tl1658①）：一条被拒/
// 失败不拖累其余，回执逐条可归因。逐项 emit 进度事件（tl1658 现场①）——
// 每项开始（processing）与落定（trashed/staged/refused）各一条，前端据此
// 渲染「已处理 n/N」。
// tl1834 件4：force=true 旁路健康闸（前端对失败清单明示确认后的强制轮；
// gone/trash-failed/permanent-only 等物理失败照实拒绝，见闸注释的语义边界）。
func (a *App) DeletePreRepairBackups(dirs []string, force bool) (PreRepairBatchCleanupView, error) {
	view := PreRepairBatchCleanupView{Failures: []PreRepairCleanupFailure{}}
	// 去重保序：前端勾选集不会有重复，防御面仍按集合语义收口。
	seen := map[string]bool{}
	ordered := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		dir = filepath.Clean(strings.TrimSpace(dir))
		if dir == "." || seen[dir] {
			continue
		}
		seen[dir] = true
		ordered = append(ordered, dir)
	}
	if len(ordered) == 0 {
		return view, nil
	}
	slog.Info("desktop: pre-repair batch cleanup begin", "requested", len(ordered))
	a.sessionRemovalMu.Lock()
	defer a.sessionRemovalMu.Unlock()
	// 健康读数批内缓存：同一宿主的多份备份只体检一次（一次重放一份日志）。
	health := map[string]bool{}
	refuse := func(index int, dir, label, reason, detail string) {
		view.Failed++
		view.Failures = append(view.Failures, PreRepairCleanupFailure{
			Dir: dir, Label: label, Reason: reason, Detail: detail,
		})
		a.emitPreRepairCleanupProgress(index, len(ordered), label, "refused")
	}
	for i, backupDir := range ordered {
		base := filepath.Base(backupDir)
		stem, _, ok := preRepairStemOf(base)
		if !ok {
			refuse(i+1, backupDir, base, preRepairReasonInvalid, "not a pre-repair backup directory: "+base)
			continue
		}
		label := preRepairBackupLabel(backupDir, stem)
		a.emitPreRepairCleanupProgress(i+1, len(ordered), label, "processing")
		_, bytes, err := a.preRepairCleanupGate(backupDir, health, force)
		if err != nil {
			refuse(i+1, backupDir, label, preRepairFailureReason(err), err.Error())
			continue
		}
		staged, trashErr := a.trashPreRepairBackupDir(backupDir)
		if trashErr != nil {
			if errors.Is(trashErr, errTrashLongPath) {
				// tl1658②：中转也不可行——令牌归因，用户可在面板对单项走明示永久删除。
				refuse(i+1, backupDir, label, preRepairReasonPermanentOnly, trashErr.Error())
				continue
			}
			refuse(i+1, backupDir, label, preRepairReasonTrashFailed, trashErr.Error())
			continue
		}
		view.Trashed++
		view.TrashedBytes += bytes
		if staged {
			view.Staged++
			a.emitPreRepairCleanupProgress(i+1, len(ordered), label, "staged")
		} else {
			a.emitPreRepairCleanupProgress(i+1, len(ordered), label, "trashed")
		}
	}
	slog.Info("desktop: pre-repair batch cleanup done",
		"requested", len(ordered), "trashed", view.Trashed, "staged", view.Staged, "failed", view.Failed,
		"bytes", view.TrashedBytes)
	return view, nil
}

// resolvePreRepairMergeTarget 是 MergePreRepairBackup 与 CheckPreRepairMergeability
// 共享的路径与目标闸：备份形态校验 + knownSessionDirs 包含校验 + 备份转录存在 +
// 活宿主校验（孤儿 / 已归档拒绝）。单一真相源，杜绝干跑与真合并分叉。
func (a *App) resolvePreRepairMergeTarget(dir string) (backupDir, parent, ownerPath, transcript string, refusal *preRepairMergeTargetRefusal) {
	backupDir = filepath.Clean(strings.TrimSpace(dir))
	if backupDir == "." || filepath.VolumeName(backupDir) == backupDir {
		return backupDir, "", "", "", &preRepairMergeTargetRefusal{
			side:       "backup",
			reasonCode: "invalid-path",
			err:        fmt.Errorf("no backup path given"),
		}
	}
	base := filepath.Base(backupDir)
	stem, _, ok := preRepairStemOf(base)
	if !ok {
		return backupDir, "", "", "", &preRepairMergeTargetRefusal{
			side:       "backup",
			reasonCode: "not-pre-repair",
			err:        fmt.Errorf("not a pre-repair backup directory: %s", base),
		}
	}
	parent = filepath.Dir(backupDir)
	if !a.pathInsideKnownSessionDirs(parent, backupDir) {
		slog.Warn("desktop: pre-repair merge refused", "reason", "outside known session dirs", "path", backupDir)
		return backupDir, parent, "", "", &preRepairMergeTargetRefusal{
			side:       "backup",
			reasonCode: "outside-session-dirs",
			err:        fmt.Errorf("backup path outside known session directories"),
		}
	}
	// 备份内主线转录副本（枚举面同一来源：<stem>.jsonl）。
	transcript = filepath.Join(backupDir, stem+store.SessionTranscriptSuffix)
	if info, err := os.Stat(transcript); err != nil || info.IsDir() {
		return backupDir, parent, "", transcript, &preRepairMergeTargetRefusal{
			side:       "backup",
			reasonCode: "transcript-missing",
			err:        fmt.Errorf("this backup has no main transcript inside to merge: %s", base),
		}
	}
	// 目标闸：只合并进活宿主。owner 在桶里=已归档（先还原对话再合并）；
	// owner 不在=孤儿备份（没有可回的主线）。
	owner := filepath.Join(parent, stem+store.SessionTranscriptSuffix)
	if oinfo, oerr := os.Lstat(owner); oerr != nil || oinfo.IsDir() {
		return backupDir, parent, "", transcript, &preRepairMergeTargetRefusal{
			side:       "owner",
			reasonCode: "orphan",
			err:        fmt.Errorf("the original conversation no longer exists — an orphan backup has no main line to merge into"),
		}
	}
	if preRepairOwnerArchived(owner) {
		return backupDir, parent, "", transcript, &preRepairMergeTargetRefusal{
			side:       "owner",
			reasonCode: "owner-archived",
			err:        fmt.Errorf("the original conversation is archived (in the recoverable trash) — restore it from the trash first, then merge"),
		}
	}
	ownerPath = owner
	if _, sessionPath, err := a.sessionDirForPath(ownerPath); err == nil {
		ownerPath = sessionPath
	}
	return backupDir, parent, ownerPath, transcript, nil
}

// CheckPreRepairMergeability 对单个 pre-repair 备份目录做只读 dry-run 可合并性
// 预判（零写入、零模型、零锁变更）：复用 MergePreRepairBackup 同一目标闸与
// agent.PlanGraftSessionExternalPrefix 同一判定原语，输出三态
// （mergeable / covered / blocked）及结构化侧别与归因码。
func (a *App) CheckPreRepairMergeability(dir string) (PreRepairMergeCheckView, error) {
	backupDir, _, ownerPath, transcript, refusal := a.resolvePreRepairMergeTarget(dir)
	if refusal != nil {
		return PreRepairMergeCheckView{
			Dir:          backupDir,
			Status:       string(agent.ExternalPrefixGraftBlocked),
			Side:         refusal.side,
			ReasonCode:   refusal.reasonCode,
			ReasonDetail: refusal.err.Error(),
		}, nil
	}
	plan := agent.PlanGraftSessionExternalPrefix(ownerPath, transcript)
	return PreRepairMergeCheckView{
		Dir:           backupDir,
		Status:        string(plan.Status),
		Grafted:       plan.Grafted,
		OwnerMessages: plan.OwnerMessages,
		OwnerPath:     ownerPath,
		Degraded:      plan.Degraded,
		Side:          plan.Side,
		ReasonCode:    plan.ReasonCode,
		ReasonDetail:  plan.ReasonDetail,
		ForkIndex:     plan.ForkIndex,
		Kinship:       plan.Kinship,
	}, nil
}

// MergePreRepairBackup 把 dir（备份目录 <dir>/<stem>.pre-repair-<stamp>）里
// 的主线转录副本合并回旁侧活宿主主线。
func (a *App) MergePreRepairBackup(dir string) (PreRepairMergeView, error) {
	view := PreRepairMergeView{}
	backupDir, parent, ownerPath, transcript, refusal := a.resolvePreRepairMergeTarget(dir)
	if refusal != nil {
		return view, refusal.err
	}
	slog.Info("desktop: pre-repair merge begin", "backup", backupDir, "owner", ownerPath)
	report, runErr := func() (agent.GraftExternalPrefixReport, error) {
		defer a.lockRuntimeMutation("merge-pre-repair-backup")()
		a.sessionRemovalMu.Lock()
		defer a.sessionRemovalMu.Unlock()
		return agent.GraftSessionExternalPrefix(ownerPath, transcript)
	}()
	if runErr != nil {
		return view, friendlySessionFileError(runErr)
	}
	view = PreRepairMergeView{
		Merged:        report.Grafted > 0,
		Grafted:       report.Grafted,
		OwnerPath:     ownerPath,
		AfterMessages: report.AfterMessages,
	}
	// 收尾与 synthesize-session-heads 同款：catalog 对账（失败只延迟下次
	// 读，不回滚合并）、树事件（侧栏预览刷新）、开着的标签页经
	// session:consolidated 重载转录投影（tl1402 机制，前端零新订阅）。
	if catalog := a.sessionCatalog.Load(); catalog != nil {
		target := sessioncatalog.DirectoryTarget{Path: parent, Scope: "global", WorkspaceRoot: ""}
		if err := catalog.ReconcileDirectory(a.bootContext(), target); err != nil {
			slog.Warn("desktop: pre-repair merge catalog refresh failed", "err", err)
		}
	}
	a.emitProjectTreeChangedForSessionDirs(parent)
	a.invalidatePromptHistoryCache()
	a.emitRuntimeEvent("session:consolidated", map[string]any{
		"mainPath":      ownerPath,
		"promoted":      false,
		"trashed":       []string{},
		"afterMessages": view.AfterMessages,
		"afterTurns":    0,
		"reason":        "pre-repair-merge",
	})
	slog.Info("desktop: pre-repair backup merged into the main line", "grafted", view.Grafted, "owner", ownerPath)
	return view, nil
}

// preRepairSpliceTarget 是手动拼接两桥共用的目标闸：备份形态校验 + 已知会
// 话目录包含校验（与删除/合并闸同一纪律）+ 备份内转录存在 + 目标闸（孤儿
// 无可回主线、宿主已归档先还原）。返回活宿主路径与备份内转录路径。
func (a *App) preRepairSpliceTarget(dir string) (ownerPath, transcript, stem, stamp string, err error) {
	backupDir := filepath.Clean(strings.TrimSpace(dir))
	if backupDir == "." || filepath.VolumeName(backupDir) == backupDir {
		return "", "", "", "", fmt.Errorf("no backup path given")
	}
	base := filepath.Base(backupDir)
	stem, stamp, ok := preRepairStemOf(base)
	if !ok {
		return "", "", "", "", fmt.Errorf("not a pre-repair backup directory: %s", base)
	}
	parent := filepath.Dir(backupDir)
	if !a.pathInsideKnownSessionDirs(parent, backupDir) {
		slog.Warn("desktop: pre-repair splice refused", "reason", "outside known session dirs", "path", backupDir)
		return "", "", "", "", fmt.Errorf("backup path outside known session directories")
	}
	// 备份内主线转录副本（枚举面同一来源：<stem>.jsonl）。
	candidate := filepath.Join(backupDir, stem+store.SessionTranscriptSuffix)
	if info, serr := os.Stat(candidate); serr != nil || info.IsDir() {
		return "", "", "", "", fmt.Errorf("this backup has no main transcript inside to splice: %s", base)
	}
	// 目标闸：只拼活宿主（与自动 pass 的候选闸同一语义：宿主不在=孤儿备份
	// 无可回主线；宿主躺进 .trash 桶=已归档，先还原对话再拼）。
	owner := filepath.Join(parent, stem+store.SessionTranscriptSuffix)
	if oinfo, oerr := os.Lstat(owner); oerr != nil || oinfo.IsDir() {
		return "", "", "", "", fmt.Errorf("the original conversation no longer exists — an orphan backup has no main line to splice into")
	}
	if preRepairOwnerArchived(owner) {
		return "", "", "", "", fmt.Errorf("the original conversation is archived (in the recoverable trash) — restore it from the trash first, then splice")
	}
	// 活宿主路径归一（会话目录映射优先，合并桥同一处理）。
	ownerPath = owner
	if _, sessionPath, serr := a.sessionDirForPath(owner); serr == nil {
		ownerPath = sessionPath
	}
	return ownerPath, candidate, stem, stamp, nil
}

// PreviewPreRepairSplice 给出手动拼接的链预览（纯读数，零写入零模型）：
// 判据分段结构 + 健康提示读数 + 幂等读数，供面板确认弹窗渲染。
func (a *App) PreviewPreRepairSplice(dir string) (PreRepairSplicePreviewView, error) {
	ownerPath, transcript, _, stamp, err := a.preRepairSpliceTarget(dir)
	if err != nil {
		return PreRepairSplicePreviewView{}, err
	}
	backupDir := filepath.Clean(strings.TrimSpace(dir))
	view := PreRepairSplicePreviewView{
		OwnerHealthy: true,
		OwnerPath:    ownerPath,
		BackupDir:    backupDir,
	}
	view.AlreadyRegistered = agent.HasPreRepairSplice(ownerPath, backupDir)
	// 健康提示读数（提示替代硬拦）：体检不过只带 codes 给弹窗披露。
	if report := preRepairHealthInspect(ownerPath, agent.HealthInspectOptions{}); !report.Healthy {
		view.OwnerHealthy = false
		for _, issue := range report.Issues {
			view.HealthCodes = append(view.HealthCodes, issue.Code)
		}
	}
	// 改写锚点 + 时间线：备份晚于它自己的改写记录=时间线不一致，拒绝登记
	// （自动 pass 同一判死；预览层如实给 splicable=false + 原因）。
	repairAt := preRepairSpliceAnchor(ownerPath, backupDir)
	view.RepairAt = repairAt
	if preRepairSpliceAnchorTimeline(stamp, repairAt) {
		view.Reason = "this backup is newer than its own repair record — the timeline does not support a splice"
		return view, nil
	}
	plan, err := agent.CheckPreRepairSplice(ownerPath, transcript, repairAt)
	if err != nil {
		// 判据 fail-closed（快照读不了）：预览如实报不可拼（人话原样透传）。
		view.Reason = plan.Reason
		if view.Reason == "" {
			view.Reason = "content snapshot unavailable; the splice verdict needs both sides readable"
		}
		return view, nil
	}
	view.Splicable = agent.PreRepairSplicePlanSplicable(plan)
	view.Reason = plan.Reason
	view.Kind = string(plan.Kind)
	view.SharedPrefix = plan.SharedPrefix
	view.SplicePoint = plan.SplicePoint
	view.SegmentStart = plan.SegmentStart
	view.SegmentEnd = plan.SegmentEnd
	view.SegmentMessages = plan.SegmentMessages
	view.OwnerMessages = plan.OwnerMessages
	view.BackupMessages = plan.BackupMessages
	view.Degraded = plan.Degraded
	return view, nil
}

// MergePreRepairSplice 执行手动拼接登记（纯元信息）：目标闸→判据重跑（登
// 记时权威）→ 档案袋登记（source=manual）。主线转录与事件日志逐字节不动。
func (a *App) MergePreRepairSplice(dir string) (PreRepairSpliceReceiptView, error) {
	receipt := PreRepairSpliceReceiptView{}
	ownerPath, transcript, _, stamp, err := a.preRepairSpliceTarget(dir)
	if err != nil {
		return receipt, err
	}
	backupDir := filepath.Clean(strings.TrimSpace(dir))
	receipt.OwnerPath = ownerPath
	receipt.BackupDir = backupDir
	slog.Info("desktop: pre-repair manual splice begin", "backup", backupDir, "owner", ownerPath)
	// 锁面与合并桥同款（与删除/归档链不穿插）；判据与登记都在锁内——登记
	// 读数（边界指纹/规模）反映同一时刻的主线状态。
	registerErr := func() error {
		defer a.lockRuntimeMutation("pre-repair-splice")()
		a.sessionRemovalMu.Lock()
		defer a.sessionRemovalMu.Unlock()

		// 幂等闸（登记时权威；面板对已登记行隐藏入口，这里是竞态防线）。
		if agent.HasPreRepairSplice(ownerPath, backupDir) {
			return fmt.Errorf("this backup is already registered in the splice ledger (idempotent)")
		}
		repairAt := preRepairSpliceAnchor(ownerPath, backupDir)
		if preRepairSpliceAnchorTimeline(stamp, repairAt) {
			return fmt.Errorf("this backup is newer than its own repair record — the timeline does not support a splice")
		}
		plan, err := agent.CheckPreRepairSplice(ownerPath, transcript, repairAt)
		if err != nil {
			return fmt.Errorf("%s", plan.Reason)
		}
		if !agent.PreRepairSplicePlanSplicable(plan) {
			// covered / 无锚点等合法无事形态：回执如实带原因（非错误）。
			receipt.Reason = plan.Reason
			return nil
		}
		entry, err := agent.RegisterPreRepairSplice(ownerPath, agent.PreRepairSpliceRequest{
			BackupDir:        backupDir,
			BackupTranscript: transcript,
			Stamp:            stamp,
			Plan:             plan,
			RepairAt:         repairAt,
			Source:           agent.PreRepairSpliceSourceManual,
		})
		if err != nil {
			return err
		}
		receipt.Registered = true
		receipt.Reason = ""
		receipt.Kind = entry.Kind
		receipt.Source = entry.Source
		receipt.SplicePoint = entry.SplicePoint
		receipt.SegmentMessages = entry.SegmentEnd - entry.SegmentStart
		receipt.OwnerMessages = entry.OwnerMessages
		receipt.Degraded = entry.Degraded
		return nil
	}()
	if registerErr != nil {
		return receipt, friendlySessionFileError(registerErr)
	}
	if receipt.Registered {
		slog.Info("desktop: pre-repair fork manually spliced into the ledger (metadata-only, manual)",
			"backup", receipt.BackupDir, "owner", ownerPath, "kind", receipt.Kind,
			"source", receipt.Source, "segment", receipt.SegmentMessages,
			"splicePoint", receipt.SplicePoint)
	} else {
		slog.Info("desktop: pre-repair manual splice nothing to register", "backup", receipt.BackupDir, "reason", receipt.Reason)
	}
	return receipt, nil
}

// SetQualityFloor applies the floor to the active tab.
func (a *App) SetQualityFloor(floor string) error {
	return a.SetQualityFloorForTab("", floor)
}

// SetQualityFloorForTab updates the tab's floor and pushes it to the
// controller between turns. Failures return error so the Wails Promise
// rejects; an unknown value never reaches the controller.
func (a *App) SetQualityFloorForTab(tabID, floor string) error {
	normalized, err := control.NormalizeQualityFloor(floor)
	if err != nil {
		return err
	}
	tab := a.tabByID(tabID)
	if tab == nil {
		return a.workspaceNotReadyErr(nil)
	}
	tab.TurnStartMu.Lock()
	defer tab.TurnStartMu.Unlock()
	a.mu.Lock()
	if a.tabs[tab.ID] != tab {
		a.mu.Unlock()
		return a.workspaceNotReadyErr(nil)
	}
	tab.QualityFloor = normalized
	ctrl := tab.Ctrl
	tabIDForSave := tab.ID
	a.mu.Unlock()
	if ctrl != nil {
		if err := ctrl.SetQualityFloor(normalized); err != nil {
			return err
		}
	}
	a.mu.Lock()
	if a.tabs[tabIDForSave] == tab {
		a.saveTabsLocked()
	}
	a.mu.Unlock()
	return nil
}

func (a *App) tabBuildResultForController(tab *WorkspaceTab, ctrl *control.Controller) *boot.BuildResult {
	if a == nil || tab == nil || ctrl == nil {
		return nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if tab.ID != "" && !a.ownsRuntimeTabLocked(tab) {
		return nil
	}
	res := tab.LastBuildResult
	if res == nil || res.Controller != ctrl || tab.Ctrl != ctrl {
		return nil
	}
	return res
}

func (a *App) setTabLastBuildResult(tab *WorkspaceTab, res *boot.BuildResult) {
	if a == nil || tab == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if tab.ID != "" && !a.ownsRuntimeTabLocked(tab) {
		return
	}
	tab.LastBuildResult = res
}

// RuntimeDoctor returns process-wide + active-tab extension runtime diagnostics
// for the settings/status panel (mirrors `reasonix doctor runtime`).
func (a *App) RuntimeDoctor() RuntimeDoctorReport {
	var res *boot.BuildResult
	if a != nil {
		// Snapshot the active tab and build result under the same lock: Wails can
		// query diagnostics while another goroutine finishes a runtime rebuild.
		a.mu.RLock()
		if tab := a.activeTabLocked(); tab != nil {
			candidate := tab.LastBuildResult
			if candidate != nil && candidate.Controller == tab.Ctrl {
				res = candidate
			}
		}
		a.mu.RUnlock()
	}
	report := boot.CollectRuntimeDoctor(res)
	return RuntimeDoctorReport{
		Text:                  boot.RenderRuntimeDoctorText(report),
		PublishedGen:          report.PublishedGen,
		AllowResume:           report.Resume.AllowResume,
		CleanRollback:         report.Resume.CleanRollback,
		HasIrreversible:       report.Resume.HasIrreversible,
		NoOpRebuilds:          report.Metrics.NoOpRebuilds,
		FullRebuilds:          report.Metrics.FullRebuilds,
		SubgraphRebuilds:      report.Metrics.SubgraphRebuilds,
		StaleDrops:            report.Metrics.StaleDrops,
		AdmissionRejected:     report.Metrics.AdmissionRejected,
		RuntimeOwnerFallbacks: report.RuntimeOwnerFallbacks,
	}
}

// enforceInstallRetention applies the 任务835 rule once. A portable build
// (no versioned layout) is a no-op — there is no versions/ to retain.
func (a *App) enforceInstallRetention() {
	root := ""
	if a != nil {
		root = retentionInstallRoot()
	}
	if root == "" {
		slog.Debug("desktop: install retention skipped (no versioned install root)")
		return
	}
	report := installlayout.EnforceVersionRetention(root)
	if !report.Empty() {
		slog.Info("desktop: install retention applied at startup",
			"root", root,
			"prunedTrees", report.PrunedTrees,
			"replacedShells", report.RemovedReplaced,
			"stagingScratch", report.RemovedStaging,
			"quarantinedNodes", report.RemovedQuarantined,
			// Task 1259: trees kept because a live instance runs from them —
			// surfaced here so a persistent occupied tree stays visible in the
			// startup log (the escalated ones already warned inside the pass).
			"retainedOccupied", installlayout.DescribeRetained(report.RetainedOccupied))
	}
}

// enterRuntimeAssemblyGate serializes same-root cold assembly at the assembly
// entry. The first caller for a key becomes the leader (led=true) and must
// call the returned release when its build attempt ends (store, failure, or
// abandon — wire it with defer so every return path releases). Later same-key
// callers block until the leader releases and return led=false with a no-op
// release: the pool has the leader's store by then and the caller's acquire
// turns into a hit. If the leader has not finished within
// runtimeAssemblyGateWaitTimeout, the caller stops waiting and builds cold
// itself (last-writer-wins keeps the pool consistent).
func (a *App) enterRuntimeAssemblyGate(key string) (release func(), led bool) {
	noop := func() {}
	g := runtimeAssemblyGateSingleton
	g.mu.Lock()
	if done, busy := g.inflight[key]; busy {
		g.mu.Unlock()
		waitedAt := time.Now()
		select {
		case <-done:
		case <-time.After(runtimeAssemblyGateWaitTimeout):
			obsEmit("gate_wait_timeout", key)
			slog.Warn("desktop: runtime assembly gate wait timed out; building cold",
				"key", key, "waited_ms", time.Since(waitedAt).Milliseconds())
			return noop, false
		}
		obsEmit("gate_wait_hit", key)
		slog.Info("desktop: runtime assembly gate waited for first store",
			"key", key, "waited_ms", time.Since(waitedAt).Milliseconds())
		return noop, false
	}
	done := make(chan struct{})
	g.inflight[key] = done
	g.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			// 只删自己的注册：池被 Drop 复位（测试卫生）后可能有新 leader 挂在
			// 同键上，迟到释放不得误删它（生产路径 leader 串行衔接，不会走到）。
			if g.inflight[key] == done {
				delete(g.inflight, key)
			}
			g.mu.Unlock()
			close(done)
		})
	}, true
}

// acquireRuntimeAssembly returns the pooled assembly for the key, or nil when
// the pool is cold. Read-only: no reference counting.
func (a *App) acquireRuntimeAssembly(key string) *boot.ReusedAssembly {
	runtimeAssemblies.mu.Lock()
	defer runtimeAssemblies.mu.Unlock()
	assembly := runtimeAssemblies.entries[key]
	if assembly != nil {
		slog.Info("desktop: runtime assembly hit", "key", key)
	}
	return assembly
}

// storeRuntimeAssembly publishes a freshly built assembly under the key
// (last-writer-wins). A no-op for a nil assembly.
func (a *App) storeRuntimeAssembly(key string, assembly *boot.ReusedAssembly) {
	if assembly == nil {
		return
	}
	runtimeAssemblies.mu.Lock()
	defer runtimeAssemblies.mu.Unlock()
	// tl1878：同 key 覆盖=第二个链的 build 白付（并行双付实证，last-writer-wins
	// 语义不变，纯计数观测）。
	if _, existed := runtimeAssemblies.entries[key]; existed {
		obsEmit("assembly_overwrite", key)
	}
	runtimeAssemblies.entries[key] = assembly
	runtimeAssemblies.generation++
	slog.Info("desktop: runtime assembly stored", "key", key, "pool_size", len(runtimeAssemblies.entries))
}

// InstallShellSupport retains the existing Wails method while enforcing the
// manual-only policy. It never probes for or launches a package manager.
func (a *App) InstallShellSupport(id string) (ShellInstallResult, error) {
	return installShellSupportForGOOS(runtime.GOOS, id)
}

// CancelShellInstall is retained as an idempotent compatibility no-op. No
// installer can be running under the manual-only policy.
func (a *App) CancelShellInstall() {}

// SetShellPreference updates only [tools.shell] prefer, preserving the
// configured shell path and every other sandbox field, so switching the
// interpreter never rewrites unrelated settings.
func (a *App) SetShellPreference(prefer string) error {
	prefer = strings.TrimSpace(prefer)
	switch strings.ToLower(prefer) {
	case "", "auto", "bash", "powershell", "pwsh":
	default:
		return fmt.Errorf("invalid shell preference %q (use auto, bash, powershell, or pwsh)", prefer)
	}
	return a.applyConfigChange(func(c *config.Config) error {
		c.Tools.Shell.Prefer = prefer
		return nil
	})
}

// sandboxViewFor builds the Settings panel's SandboxView shell surface.
// effectiveShell is what the live controller actually bound at build time;
// resolvedShell is what a reload would pick from the current config and
// machine state. They can diverge after a manual repair or an unreloaded config
// edit, so the surface shows both plus an explicit reload button.
//
// allowWrite 是任务 634 的运行时同源列表（merged allow_write：项目遮蔽 +
// 用户级条目），由调用方算好传入——面板项目写目录列编辑的就是这份列表，
// 显示用户级列表会让「x 删除」看起来无效。
func (a *App) sandboxViewFor(cfg *config.Config, ctrl control.SessionAPI, writeRoots []string, effectiveWorkspaceRoot string, allowWrite []string) SandboxView {
	shell := cfg.Tools.Shell.Prefer
	if shell == "" {
		shell = "auto"
	}
	// tl1257: 设置面板三个 shell 读数全部走 ForView（stale-while-revalidate）
	// ——此前 TTL 过期后这里的同步整轮发现（bash/git 探测子进程）真机实测
	// 7.9s，直接堵死设置/实验室页打开（desktop.log view_build 9-14.1s）。
	// 展示语义不变：数据仍是最近一轮发现的结果；显式「重新检测」仍走
	// InvalidateShellInventory 同步重建。
	resolved := sandbox.ResolveShellForView(cfg.Tools.Shell.Prefer, cfg.Tools.Shell.Path, nil)
	bound := resolved
	if ctrl != nil {
		if sh := ctrl.BoundShell(); sh.Path != "" {
			bound = sh
		}
	}
	return SandboxView{
		Bash: cfg.BashMode(), Network: cfg.Sandbox.Network,
		WorkspaceRoot: cfg.Sandbox.WorkspaceRoot, AllowWrite: settingsview.NonNil(allowWrite),
		OptimisticWrite:        cfg.Sandbox.OptimisticWrite,
		EffectiveWorkspaceRoot: effectiveWorkspaceRoot, EffectiveWriteRoots: settingsview.NonNil(writeRoots),
		Shell: shell, EffectiveShell: sandboxEffectiveShellView(bound),
		ResolvedShell:       sandboxEffectiveShellView(resolved),
		ShellReloadRequired: bound != resolved,
		ShellCapabilities:   sandboxCapabilityViews(cfg.Tools.Shell.Prefer, cfg.Tools.Shell.Path),
		GitCapability:       gitCapabilityView(cfg.Tools.Shell.Prefer, cfg.Tools.Shell.Path),
		ShellInstallAction:  shellInstallActionViewForGOOS(runtime.GOOS),
		ShellRepairGuidance: shellRepairGuidanceForGOOS(runtime.GOOS),
		GitRepairGuidance:   gitRepairGuidanceForGOOS(runtime.GOOS),
	}
}

func (a *App) shutdownBody() {
	// Task 342: the endpoint file must never survive the process — a stale
	// port would point the CDP verification flow at a dead (or worse, a
	// different) browser. Best effort, before anything else can fail.
	devtools.RemoveCDPDebugEndpointFile()
	if a.perfMonitor != nil {
		a.perfMonitor.Stop()
		a.perfMonitor = nil
	}
	if a.topicState != nil {
		defer a.topicState.Close()
	}
	if a.desktopShell.linuxRecovery != nil {
		a.desktopShell.linuxRecovery.stop()
	}
	if a.desktopShell.coordinator != nil {
		a.desktopShell.coordinator.stop()
	}
	if a.workspaceHub != nil {
		a.workspaceHub.close()
	}
	// A real quit terminates web windows whose tunnels die with this process.
	// Remote Serve stays resident; background tray close never reaches shutdown
	// and therefore keeps those windows alive.
	a.closeAllRemoteWindows()
	// Run after controller teardown (and after its deferred lifecycle unlocks)
	// so every accepted usage record reaches disk before a normal app exit.
	defer func() {
		flushCtx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		defer cancel()
		// Task 653: drain whatever tab snapshots are still queued before the
		// process exits — since App.startup the desktop-tabs.json write runs
		// on the tabsSaveQueue flusher, and a pending snapshot would otherwise
		// be lost to exit. Bounded like stats.Flush; the shutdown watchdog
		// bounds the teardown either way.
		a.flushQueuedTabsSave(250 * time.Millisecond)
		_ = stats.Flush(flushCtx, config.StatsDir())
		_ = flushDesktopDerivedCatalogs(flushCtx)
	}()
	a.stopDeferredRebuildRetry()
	// End every takeover mirror before controller teardown releases the leases:
	// Serve's mirror-end then hands those sessions straight back to their
	// remote tabs instead of waiting out the stale-mirror timeout.
	a.stopTakeoverMirrors()
	a.stopHistoryIndexMigration()
	a.stopHistoryIdlePrefetch()
	a.stopMainThreadWatchdog()
	if a.heartbeat != nil {
		a.heartbeat.Stop()
	}
	if a.sessionCollab != nil {
		// Stop the delivery ticker with the process; an unstopped goroutine would
		// keep claiming mail while the controllers it delivers into are gone.
		a.sessionCollab.Stop()
	}
	a.stopBotRuntime()
	a.stopRemoteRuntime()
	// Task 272 L2: close the serve pool on the normal exit path. Manager.Close
	// is the only place that kills pool serves and nothing on the old shutdown
	// chain called it — even a clean quit left orphan `reasonix-cli serve`
	// processes holding session leases (incident ②). closeServePool is
	// idempotent; the per-spawn Job (L2) still reaps orphans for every other
	// death mode (taskkill, crash).
	a.closeServePool()
	a.lifecycle.tracker.mark("closing_serve_pool_done")
	// Task 790: stop the resident ACP listener with the process. No-op when
	// the lab switch never armed it (the default).
	a.closeACPListener()
	a.lifecycle.tracker.mark("closing_acp_listener_done")
	a.stopTray()
	// Terminal process shutdown is independent from controller teardown. Do it
	// before acquiring runtime lifecycle locks so a slow PTY cannot delay while
	// holding locks used by Wails-bound chat calls.
	if a.terminals != nil {
		a.terminals.closeAll()
	}
	// Save window geometry synchronously from Go so it's persisted even if the
	// frontend's beforeunload promise hasn't resolved yet.
	window.SaveWindowStateSync()
	// Serialize shutdown with controller rebuilds and live MCP mutations. This
	// uses the same lifecycle lock order as lockMCPMutation so launch authorization
	// or reconnect cannot have its captured Host closed underneath it.
	// Stage marker BEFORE the lock: these two mutexes are the top wedge suspects
	// (task 272 ①) and the watchdog log must be able to say "waiting_runtime_locks".
	a.lifecycle.tracker.mark("waiting_runtime_locks")
	a.runtimeRebuildMu.Lock()
	defer a.runtimeRebuildMu.Unlock()
	a.runtimeAdmissionMu.Lock()
	defer a.runtimeAdmissionMu.Unlock()
	// Close every shared plugin host before releasing the lifecycle barrier,
	// even if a tab cleanup panics. G1: mark inside the defer so a watchdog
	// firing mid-tail names the section, not just "shutting_down".
	defer func() {
		a.lifecycle.tracker.mark("closing_shared_hosts")
		a.closeAllSharedHosts()
	}()
	a.lifecycle.tracker.mark("closing_tabs")

	a.mu.RLock()
	tabs := a.runtimeTabsLocked()
	type shutdownItem struct {
		tab      *WorkspaceTab
		ctrl     control.SessionAPI
		readOnly bool
	}
	items := make([]shutdownItem, 0, len(tabs))
	for _, t := range tabs {
		if t.Ctrl != nil {
			items = append(items, shutdownItem{tab: t, ctrl: t.Ctrl, readOnly: t.ReadOnly})
		}
	}
	a.mu.RUnlock()
	for _, it := range items {
		// G1: the incident's wedge candidates were SnapshotForShutdown/Close
		// hitting a 117MB full save — mark per tab so the watchdog's phase
		// names exactly which tab teardown blocked.
		a.lifecycle.tracker.mark("closing_tab:" + it.tab.ID)
		// 任务 928 ⑤: per-tab budget. A wedged tab used to trip the global
		// watchdog and force-kill the whole process mid-teardown (复发 3 例：
		// 用户发信无反应的根因之一). Now it is abandoned instead: the lease
		// still releases below, the other tabs still close normally, and the
		// global watchdog remains the backstop for anything outside this step.
		closed := shutdownStepBounded(shutdownTabCloseTimeout, func() {
			if !it.readOnly {
				if err := it.ctrl.SnapshotForShutdown(); err != nil {
					slog.Warn("desktop: shutdown snapshot failed", "tab", it.tab.ID, "err", err)
				}
			}
			it.ctrl.Close()
		})
		if !closed {
			slog.Error("desktop: shutdown tab teardown timed out; abandoning tab",
				"tab", it.tab.ID, "timeout", shutdownTabCloseTimeout)
		}
		if !a.returnTakeoverLeaseForShutdown(it.tab) {
			it.tab.ReleaseSessionLease()
		}
		a.mu.Lock()
		a.releaseSessionRuntimeLocked(it.tab)
		a.mu.Unlock()
	}
	// Every lease is released; taken-over sessions can go straight back to
	// their remote tabs.
	a.endTakeoverMirrors()
	if a.startupReady.Load() {
		// A stable React + Wails heartbeat is sufficient health evidence even if
		// the user closes before the delayed commit task runs.
		if err := a.commitPendingUpdateHealth(); err != nil {
			slog.Warn("desktop: commit healthy update during shutdown", "err", err)
		}
		a.retireSupersededDuringShutdown()
		// Independent last-known-good config snapshot after a successful UI session.
		_ = repair.RecordHealthyConfig(version)
	}
}

// retireSupersededDuringShutdown runs the shutdown-face retire-superseded
// check — unless this process is exiting as an update restart. Task 763 (21.5
// 装机实测): past the swap commit the active install IS the version being
// switched to, so "active install version X does not match running version Y"
// fails by design on every update restart, and the WARN landed in the exact
// log window users grep after an update — it read as a crash misjudgment.
// The freshly relaunched version re-runs the same check against the settled
// install in completeFrontendStartup, where a mismatch IS a real anomaly.
// Normal quits keep today's behavior (including the WARN for a genuine
// mismatch, e.g. a manual downgrade).
func (a *App) retireSupersededDuringShutdown() {
	if a.updateRestartExit.Load() {
		slog.Info("desktop: update-restart exit; retire-superseded check deferred to the relaunched version")
		return
	}
	if archived, err := shutdownRetireSuperseded(); err != nil {
		slog.Warn("desktop: retire superseded update during shutdown", "err", err)
	} else if archived {
		slog.Info("desktop: archived superseded update transaction during shutdown")
	}
}

// Both local and remote surfaces use the same generation-bound request shape.
func (a *App) GetToolRecoveryForTab(tabID string) (control.ToolRecoverySnapshot, error) {
	if a.registry.IsTab(tabID) {
		return a.remoteToolRecovery(tabID, nil)
	}
	_, ctrl := a.tabAndCtrlByID(tabID)
	if target, ok := ctrl.(toolRecoveryController); ok {
		return target.ToolRecoverySnapshot(), nil
	}
	// No controller (or one that does not carry the capability) is "cannot answer yet", not
	// "recovery failed": the snapshot query is read-only and has no state to report. Returning
	// an error here made every tab switch, controller rebuild and not-yet-ready surface flash an
	// error panel the user could do nothing with (task 103). An empty snapshot renders nothing.
	// ResolveToolRecoveryForTab below still reports an error - there the user asked for an
	// action and silence would be worse than a failure.
	// Calls is initialised even when empty: a nil slice marshals to JSON null, and the
	// panel reads .length straight off it. The query failing to answer must look like "no
	// interrupted tools", not like a value the client has to null-check.
	return control.ToolRecoverySnapshot{Calls: []provider.ToolCallRecord{}}, nil
}

func (a *App) ResolveToolRecoveryForTab(tabID string, req control.ToolRecoveryRequest) (control.ToolRecoverySnapshot, error) {
	if a.registry.IsTab(tabID) {
		return a.remoteToolRecovery(tabID, &req)
	}
	_, ctrl := a.tabAndCtrlByID(tabID)
	if target, ok := ctrl.(toolRecoveryController); ok {
		ctx, cancel := desktopremote.CommandContext(a.bootContext())
		defer cancel()
		return target.ResolveToolRecovery(ctx, req)
	}
	return control.ToolRecoverySnapshot{}, fmt.Errorf("tool recovery unavailable")
}

func (a *App) remoteToolRecovery(tabID string, req *control.ToolRecoveryRequest) (control.ToolRecoverySnapshot, error) {
	client, base, path, err := a.registry.TabCommandTarget(tabID)
	if err != nil {
		return control.ToolRecoverySnapshot{}, err
	}
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	method := http.MethodGet
	var body []byte
	if req != nil {
		method = http.MethodPost
		body, err = json.Marshal(req)
		if err != nil {
			return control.ToolRecoverySnapshot{}, err
		}
	}
	resp, err := serveDoForSession(ctx, client, method, serveURL(base, "/tool-recovery"), body, path)
	if err != nil {
		return control.ToolRecoverySnapshot{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return control.ToolRecoverySnapshot{}, fmt.Errorf("tool recovery: %s", b)
	}
	var view control.ToolRecoverySnapshot
	err = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&view)
	if err == nil && view.SessionPath != path {
		return view, fmt.Errorf("remote recovery session changed")
	}
	return view, err
}

// startTranscriptZstdSweepLoop boots the unconditioned ticker: the lab switch
// is read live on every tick, so OFF costs one config read and never touches a
// session, while switching on applies without a restart.
func (a *App) startTranscriptZstdSweepLoop() {
	l := &transcriptZstdSweepLoop{a: a}
	procutil.GoSafe("transcriptZstdSweepLoop", l.run, a.panicSink)
}

// startWindowsWebView2StartupFallback prevents StartHidden from turning a slow
// or failed WebView2 navigation into an apparently missing application. Proxy
// isolation is the primary repair; this watchdog is the last-resort visible
// recovery path for policy-forced proxies and unrelated WebView2 failures.
func (a *App) startWindowsWebView2StartupFallback(ctx context.Context) {
	if !shouldStartWindowsWebView2StartupFallback(goruntime.GOOS, a.RemoteWindowTicket != "") {
		return
	}
	go func() {
		timer := time.NewTimer(windowsWebView2StartupFallbackDelay)
		defer timer.Stop()
		if !awaitStartupFallback(ctx, timer.C, a.startupReady.Load) {
			return
		}

		// Show the native shell first so a dialog failure can never leave the app
		// completely invisible. The dark native background is already configured.
		a.showMainWindowFrom("webview2_startup_timeout")
		if a.startupReady.Load() {
			return
		}
		_, _ = wailsruntime.MessageDialog(ctx, wailsruntime.MessageDialogOptions{
			Type:          wailsruntime.WarningDialog,
			Title:         "Reasonix startup delayed / Reasonix 启动延迟",
			Message:       windowsWebView2StartupFallbackMessage,
			Buttons:       []string{"OK"},
			DefaultButton: "OK",
		})
	}()
}

// startACPListener arms the resident ACP listener for this boot. Flag off is
// the zero-behaviour path: the function returns before touching the network.
func (a *App) startACPListener(cfg *config.Config) {
	if a == nil || cfg == nil || !cfg.Desktop.ExperimentalACPListen {
		return
	}
	addr := acpListenAddr()
	ln, err := acp.Listen(addr, acpListenFactory{}, acp.AgentInfo{Name: "reasonix", Version: version})
	if err != nil {
		// Visible degraded, never fatal: whatever holds the port, the lab
		// card says so and the rest of the desktop is unaffected.
		slog.Warn("acp listen: failed", "feature", "acp-listen", "addr", addr, "err", err)
		a.acpListener = &acpListenHost{err: fmt.Sprintf("listen %s: %v", addr, err), closed: true}
		return
	}
	host := &acpListenHost{ln: ln, addr: ln.Addr().String()}
	a.acpListener = host
	procutil.GoSafe("acp-listen", func() { _ = ln.Serve(context.Background()) }, a.panicSink)
	slog.Info("acp listen: ready", "feature", "acp-listen", "addr", host.addr)
}

// closeACPListener stops the resident ACP listener and waits for its
// connections to unwind. Safe to call when never started.
func (a *App) closeACPListener() {
	if a == nil || a.acpListener == nil {
		return
	}
	host := a.acpListener
	a.acpListener = nil
	host.mu.Lock()
	if host.closed {
		host.mu.Unlock()
		return
	}
	host.closed = true
	ln := host.ln
	host.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
}

// ACPListenStatus reports the resident listener state for the lab card:
// enabled is the config intent (a flip needs a restart), running is whether
// this process actually hosts the listener, addr is the bound loopback
// address, and err carries a bind failure.
func (a *App) ACPListenStatus() map[string]any {
	enabled := false
	port := 0
	if cfg, err := config.Load(); err == nil && cfg != nil {
		enabled = cfg.Desktop.ExperimentalACPListen
		port = cfg.Desktop.ACPListenPort
	}
	status := map[string]any{
		"enabled": enabled,
		"port":    port,
		"running": false,
		"addr":    "",
		"err":     "",
	}
	if a == nil || a.acpListener == nil {
		return status
	}
	host := a.acpListener
	host.mu.Lock()
	defer host.mu.Unlock()
	status["running"] = host.ln != nil && !host.closed
	status["addr"] = host.addr
	status["err"] = host.err
	return status
}

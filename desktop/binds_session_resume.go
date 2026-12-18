package main

// binds_session_resume.go — session 域绑定卷·恢复与新建面（tl2011 D 批纯移动拆分，源 binds_session.go）。
// Resume/OpenChannel/Preview/AI 重命名/侧查询/锁辅助 + NewSession/占用探针/purpose。
// 方法体逐字节搬运零变更。

// binds_session.go — tl2065 binds 收拢卷2（session 域）。
// 28 根文件 153 方法物理收拢：字节级 cut&paste，零行为变更（session_shims.go 垫片件随件跳过）。
// 守卫核对：tl1208 豁免表 (文件,函数) 双键与本卷零交集；根 *.go glob 扫描面自动含新卷文件。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 28 文件 / 153 方法，字节级搬运（cut&paste）。

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/agent"
	"reasonix/internal/control"
)

// ResumeSession snapshots the current conversation, then loads the session at
// path and continues it on the active tab. The model and working folder are
// unchanged; only the transcript is swapped. Returns the resumed messages for
// the frontend to render.
func (a *App) ResumeSession(path string) ([]HistoryMessage, error) {
	return a.ResumeSessionForTab("", path)
}

func (a *App) ResumeSessionPage(path string, limit int) (HistoryPage, error) {
	return a.ResumeSessionPageForTab("", path, limit)
}

func (a *App) ResumeSessionPageForTab(tabID, path string, limit int) (HistoryPage, error) {
	return a.resumeSessionPageForTab(tabID, path, limit)
}

// ResumeSessionForTab is the tab-scoped form of ResumeSession. A saved session
// path is a runtime identity, so changing to a different path must replace the
// tab's controller binding rather than mutating the current controller in place.
// ResumeSessionForTab resumes a tab onto a session path, following the
// ordinary-list continuation (an open of the parent follows its unique linear
// leaf — open/restore semantics).
func (a *App) ResumeSessionForTab(tabID, path string) ([]HistoryMessage, error) {
	return a.resumeSessionForTab(tabID, path, true)
}

// resumeSessionForTab with followContinuation=false is the exact form (tl1415c):
// an explicit version switch names the exact transcript the user clicked. The
// heuristic redirected a switch BACK to the main file onto the unique linear
// leaf, so with the tab sitting on a recovery copy the "switch to main"
// hot-switch silently kept the tab on the copy while the preference and
// head_switch marker landed on the main file — a silent wrong switch, exactly
// the shape tl1430 forbids. Ordinary open/restore keeps the heuristic through
// ResumeSessionForTab. Unexported on purpose: only the switch path needs it, and
// an exported App method becomes a Wails binding that bridge.ts must declare.
func (a *App) resumeSessionForTab(tabID, path string, followContinuation bool) ([]HistoryMessage, error) {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if tab == nil || ctrl == nil {
		return []HistoryMessage{}, fmt.Errorf("tab is not ready")
	}
	if followContinuation {
		if continued := a.continuePathForOpen(path); continued != "" {
			path = continued
		}
	}
	sessionPath, _, err := validateSessionPath(controllerSessionDir(ctrl), path)
	if err != nil {
		return nil, err
	}
	if sessionRuntimeKey(tabCurrentSessionPath(tab)) == sessionRuntimeKey(sessionPath) {
		a.mu.RLock()
		takeoverSpectator := a.tabs[tab.ID] == tab && tab.Takeover.Spectator
		a.mu.RUnlock()
		if takeoverSpectator {
			return nil, fmt.Errorf("session is held by the remote side; use TakeoverSession to reclaim it")
		}
		a.setTabReadOnly(tab.ID, false)
		// A read-only transcript explicitly reopened for writing re-announces
		// itself so a resident Serve can mirror and later reclaim it.
		a.attachTakeoverMirror(tab.ID, sessionPath)
		go a.adoptSessionFromLocalServe(tab.ID, sessionPath)
		return a.HistoryForTab(tabID), nil
	}
	// Task 196 second round: switching tabs also resumes through here, and the
	// user reports slow switching *out of* a long session - so both directions
	// need the same decomposition as resumeSessionPageForTab.
	resumeStart := time.Now()
	loaded, err := loadResumableSession(sessionPath)
	loadMs := time.Since(resumeStart).Milliseconds()
	if err != nil {
		slog.Info("desktop: resume session stages", "tab", tabID, "path", sessionPath,
			"load_ms", loadMs, "rebind_ms", int64(0), "history_ms", int64(0),
			"total_ms", time.Since(resumeStart).Milliseconds(), "error", err.Error())
		return nil, err
	}

	rebindStart := time.Now()
	if err := a.rebindTabToLoadedSessionPath(tab, sessionPath, loaded); err != nil {
		slog.Info("desktop: resume session stages", "tab", tabID, "path", sessionPath,
			"load_ms", loadMs, "rebind_ms", time.Since(rebindStart).Milliseconds(), "history_ms", int64(0),
			"total_ms", time.Since(resumeStart).Milliseconds(), "error", err.Error())
		return nil, err
	}
	rebindMs := time.Since(rebindStart).Milliseconds()
	a.setTabReadOnly(tab.ID, false)
	a.attachTakeoverMirror(tab.ID, sessionPath)
	go a.adoptSessionFromLocalServe(tab.ID, sessionPath)
	historyStart := time.Now()
	messages := a.HistoryForTab(tabID)
	slog.Info("desktop: resume session stages", "tab", tabID, "path", sessionPath,
		"load_ms", loadMs, "rebind_ms", rebindMs, "history_ms", time.Since(historyStart).Milliseconds(),
		"total_ms", time.Since(resumeStart).Milliseconds())
	return messages, nil
}

func (a *App) OpenChannelSessionForTab(tabID, path string) ([]HistoryMessage, error) {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if tab == nil || ctrl == nil {
		return []HistoryMessage{}, fmt.Errorf("tab is not ready")
	}
	sessionPath, _, err := validateChannelSessionPath(controllerSessionDir(ctrl), path)
	if err != nil {
		return nil, err
	}
	loaded, err := loadResumableSession(sessionPath)
	if err != nil {
		return nil, err
	}
	if sessionRuntimeKey(tabCurrentSessionPath(tab)) != sessionRuntimeKey(sessionPath) {
		if err := a.rebindTabToLoadedSessionPath(tab, sessionPath, loaded); err != nil {
			return nil, err
		}
	}
	a.setTabReadOnly(tab.ID, true)
	return a.HistoryForTab(tab.ID), nil
}

func (a *App) OpenChannelSessionPageForTab(tabID, path string, limit int) (HistoryPage, error) {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if tab == nil || ctrl == nil {
		return HistoryPage{}, fmt.Errorf("tab is not ready")
	}
	sessionPath, _, err := validateChannelSessionPath(controllerSessionDir(ctrl), path)
	if err != nil {
		return HistoryPage{}, err
	}
	loaded, err := loadResumableSession(sessionPath)
	if err != nil {
		return HistoryPage{}, err
	}
	if sessionRuntimeKey(tabCurrentSessionPath(tab)) != sessionRuntimeKey(sessionPath) {
		if err := a.rebindTabToLoadedSessionPath(tab, sessionPath, loaded); err != nil {
			return HistoryPage{}, err
		}
	}
	a.setTabReadOnly(tab.ID, true)
	return a.HistoryPageForTab(tab.ID, 0, limit), nil
}

// PreviewSession reads a saved session for display only. It does not snapshot or
// swap the active controller, so the history drawer can call it while a turn runs.
func (a *App) PreviewSession(path string) ([]HistoryMessage, error) {
	sessionDir, sessionPath, err := a.sessionDirForPath(path)
	if err != nil {
		return nil, err
	}
	return previewSessionMessages(sessionDir, sessionPath)
}

// AIRenameSession generates a title from an open topic's own conversation and
// applies it as an explicit title on that physical session. Binding generation
// and persistence to the same controller/path prevents a tab switch from
// routing a delayed provider response into the newly active conversation.
func (a *App) AIRenameSession(topicID string) (string, error) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return "", fmt.Errorf("empty topic id")
	}
	ctrl := a.controllerForTopic(topicID)
	if ctrl == nil {
		return "", fmt.Errorf("session is not open; open it before using AI rename")
	}
	sessionDir := ctrl.SessionDir()
	sessionPath := strings.TrimSpace(ctrl.SessionPath())
	if sessionPath == "" {
		if scope, workspaceRoot, ok := a.findTopicLocation(topicID); ok {
			sessionPath = a.catalogSessionPathForTopic(scope, workspaceRoot, topicID)
		}
	}
	validated, _, err := validateSessionPath(sessionDir, sessionPath)
	if err != nil {
		return "", fmt.Errorf("AI rename session: %w", err)
	}
	expectedTitle := ""
	if meta, ok, loadErr := agent.LoadBranchMeta(validated); loadErr != nil {
		return "", fmt.Errorf("AI rename session: read current title: %w", loadErr)
	} else if ok {
		expectedTitle = meta.CustomTitle
	}
	users := topicTitleUserTurnsFromSession(validated)
	if len(users) == 0 {
		return "", fmt.Errorf("session has no user messages to analyze")
	}
	title, err := ctrl.GenerateSessionTitle(a.bootContext(), sessionTitleTranscript(users))
	if err != nil {
		return "", err
	}
	if !a.topicControllerOwnsSession(topicID, ctrl, validated) {
		return "", fmt.Errorf("session changed while AI rename was running; try again")
	}
	if err := a.renameSessionInDirIfTitleUnchanged(sessionDir, validated, expectedTitle, title); err != nil {
		if errors.Is(err, agent.ErrSessionTitleChanged) {
			return "", fmt.Errorf("session title changed while AI rename was running; try again")
		}
		return "", err
	}
	return title, nil
}

func (a *App) controllerForTopic(topicID string) *control.Controller {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var found *control.Controller
	for _, tab := range a.runtimeTabsLocked() {
		if tab == nil || strings.TrimSpace(tab.TopicID) != topicID || tab.Ctrl == nil {
			continue
		}
		if ctrl, ok := tab.Ctrl.(*control.Controller); ok {
			if tab.ID == a.activeTabID {
				return ctrl
			}
			if found != nil && found != ctrl {
				return nil
			}
			found = ctrl
		}
	}
	return found
}

func (a *App) topicControllerOwnsSession(topicID string, ctrl *control.Controller, sessionPath string) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, tab := range a.runtimeTabsLocked() {
		if tab == nil || tab.TopicID != topicID || tab.Ctrl != ctrl {
			continue
		}
		return sessionRuntimeKey(tabCurrentSessionPath(tab)) == sessionRuntimeKey(sessionPath)
	}
	return false
}

// RunSelectionSideQuery (task 369) answers a selection quick-action
// (translate/explain) for the ACTIVE tab's session with a one-shot no-turn
// no-tools request. The result goes back to the floating card — never into
// the conversation. uiLanguageEmpty means "resolve from config".
func (a *App) RunSelectionSideQuery(action, text, contextText string) (string, error) {
	action = strings.TrimSpace(action)
	if action != "translate" && action != "explain" {
		return "", fmt.Errorf("unknown quick action %q (want translate or explain)", action)
	}
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("empty selection")
	}
	ctrl := a.controllerForActiveSession()
	if ctrl == nil {
		return "", fmt.Errorf("no active session runtime — open the session before using quick actions")
	}
	return ctrl.SideQuery(a.bootContext(), control.SideQueryKind(action), text, contextText)
}

// controllerForActiveSession returns the active tab's controller (task 369).
func (a *App) controllerForActiveSession() *control.Controller {
	a.mu.RLock()
	defer a.mu.RUnlock()
	tab := a.tabs[a.activeTabID]
	if tab == nil || tab.Ctrl == nil {
		return nil
	}
	if ctrl, ok := tab.Ctrl.(*control.Controller); ok {
		return ctrl
	}
	return nil
}

// lockSessionRemovalMuBounded takes a.sessionRemovalMu, waiting up to
// sessionRemovalMuWaitBudget. It reports false when the mutex stayed busy for
// the whole budget — callers skip their pass instead of racing the in-flight
// removal flow. Lock order note: callers may already hold runtimeRebuildMu
// (controller boot reconciles run under it), which matches the documented
// runtimeRebuildMu → sessionRemovalMu order; nothing takes runtimeRebuildMu
// while holding sessionRemovalMu.
func (a *App) lockSessionRemovalMuBounded() bool {
	deadline := time.Now().Add(sessionRemovalMuWaitBudget)
	for {
		if a.sessionRemovalMu.TryLock() {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(sessionRemovalMuPollInterval)
	}
}

// NewSession snapshots the current conversation and rotates to a fresh one.
func (a *App) NewSession() error {
	return a.NewSessionForTab("")
}

// NewSessionForTab snapshots and rotates the requested tab regardless of which
// tab becomes active while the Wails call is in flight.
func (a *App) NewSessionForTab(tabID string) error {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if a.tabIsReadOnly(tab) {
		return readOnlyChannelErr()
	}
	if ctrl == nil {
		return a.workspaceNotReadyErr(tab)
	}
	if err := a.ensureTabControllerWorkspace(tab); err != nil {
		return err
	}
	ctrl = a.controllerForTab(tab)
	if ctrl == nil {
		return a.workspaceNotReadyErr(tab)
	}
	// Serialize the session rotation with rebuilds, foreground admission, and
	// Pin/Unpin. The default-model rebuild starts only after these locks release.
	unlockRuntime := a.lockRuntimeMutation("new session")
	tab.TurnStartMu.Lock()
	released := false
	releaseAdmission := func() {
		if released {
			return
		}
		released = true
		tab.TurnStartMu.Unlock()
		unlockRuntime()
	}
	defer releaseAdmission()
	ctrl = a.controllerForTab(tab)
	if ctrl == nil {
		return a.workspaceNotReadyErr(tab)
	}
	// Tab is already blank — skip rotation, but still apply the configured
	// default. A reused empty tab otherwise keeps the previous session's
	// provider after a default-model change (#9080).
	if !controllerHasActiveRuntimeWork(ctrl) && !messagesHaveConversationContent(ctrl.History()) {
		if err := clearBlankSessionPinnedContext(tab, ctrl); err != nil {
			return err
		}
		a.persistTabSessionPath(tab, ctrl.SessionPath())
		releaseAdmission()
		return a.applyNewSessionDefaultModel(tab)
	}

	if err := ctrl.NewSession(); err != nil {
		return err
	}
	if path := ctrl.SessionPath(); path != "" {
		if err := savePinnedContextState(path, []string{}); err != nil {
			return fmt.Errorf("initialize empty pinned context for new session: %w", err)
		}
	}
	tab.SetPinnedFiles(nil)
	// The rotated session starts with zero spend: without this reset the tab
	// telemetry keeps the previous session's totals and the status bar 会话费用
	// silently turns into an all-sessions running total (#5850).
	tabResetTelemetry(tab, ctrl.SessionPath())
	// Mirror the controller: NewSession cleared the active goal, and the tab's
	// persisted copy must follow — otherwise the next rebuild/restart would
	// re-seed the old goal into the fresh session via SetGoal(tab.goal).
	a.clearTabGoal(tab)
	a.assignFreshSessionTopic(tab)
	a.persistTabSessionPath(tab, ctrl.SessionPath())
	a.invalidatePromptHistoryCache()
	a.emitProjectTreeChangedForSessionDirs(ctrl.SessionDir())
	releaseAdmission()
	return a.applyNewSessionDefaultModel(tab)
}

// ProbeSessionOccupancy reports whether sessionPath's lease would refuse a
// destructive operation right now, and the holder identity when it would.
// Unknown/empty paths answer not-busy: there is nothing to warn about.
func (a *App) ProbeSessionOccupancy(sessionPath string) SessionOccupancyInfo {
	return session.ProbeSessionOccupancy(sessionPath)
}

// GetSessionPurpose answers the sidebar hover and the edit dialog's initial
// value: the sidecar-registered duty for ONE session path.
func (a *App) GetSessionPurpose(sessionPath string) (string, error) {
	return session.GetSessionPurpose(sessionPath)
}

// SetSessionPurpose is the desktop half of the sidebar「编辑职责」dialog.
func (a *App) SetSessionPurpose(sessionPath, purpose string) error {
	return session.SetSessionPurpose(sessionPath, purpose)
}

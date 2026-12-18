package main

// binds_remote_tab_commands.go — remote 域绑定卷·tab 命令与会话控制面（tl2012 E 批纯移动拆分，源 binds_remote.go）。
// Reclaim/Submit/Cancel/Approve/Plan/Answer/Extension/Rewind/审批模式/composer/goal/floor、
// 会话改名/pin/标题/删除、模型/effort/goal 生命周期/jobs/steer/compact/replay/fork/summarize。方法体逐字节搬运零变更。

// binds_remote.go — tl2065 binds 收拢卷3（remote 域）。
// 28 根文件 192 方法物理收拢：字节级 cut&paste，零行为变更。
// tl2066 E2-W1 兼容面：方法签名/接收者恒等，NewRegistry 装配面不受文件位置影响。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 28 文件 / 192 方法，字节级搬运（cut&paste）。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reasonix/desktop/internal/desktop/procutil"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"strconv"
	"strings"
	"time"
)

// ReclaimRemoteTabSession takes a mirrored session back from the local
// runtime that took it over. Serve long-polls until the local writer yields,
// so this call can outlast a normal command timeout.
func (a *App) ReclaimRemoteTabSession(tabID string) error {
	client, base, expectedPath, err := a.registry.TabCommandTarget(tabID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(expectedPath) == "" {
		return fmt.Errorf("remote tab %q has no active session", tabID)
	}
	a.registry.Mu.Lock()
	observedTab := a.registry.Tabs[tabID]
	observedGen, observedRuntimeRevision, observedSelectionRevision := uint64(0), uint64(0), uint64(0)
	if observedTab != nil {
		observedGen = observedTab.Gen
		observedRuntimeRevision = observedTab.Runtime.Revision
		observedSelectionRevision = observedTab.SelectionRevision
	}
	a.registry.Mu.Unlock()
	stillCurrent := func(tab *remoteTab) bool {
		return tab != nil && tab == observedTab && tab.Client == client && tab.Gen == observedGen &&
			tab.Runtime.Revision == observedRuntimeRevision && tab.SelectionRevision == observedSelectionRevision &&
			agent.CanonicalSessionPath(tab.Routing.CurrentPath) == agent.CanonicalSessionPath(expectedPath)
	}
	reconcileOwnership := func() { a.reconcileRemoteTabReclaimOwnership(tabID, client, base, expectedPath, stillCurrent) }
	// Short timeout: the serve caps un-mirrored reclaims at 10s and mirrored
	// ones use the writer's cooperative heartbeat (seconds, not minutes). A
	// long client-side timeout only hangs the UI button.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]any{
		"sessionPath": expectedPath,
		"mode":        "wait",
		"timeoutMs":   15000,
	})
	resp, err := serveDo(ctx, client, http.MethodPost, serveURL(base, "/reclaim"), body)
	if err != nil {
		reconcileOwnership()
		return fmt.Errorf("reclaim session: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusNoContent {
		errMsg := strings.TrimSpace(string(respBody))
		// A failed reclaim is not proof that ownership changed. Keep the
		// spectator pin until a fenced ownership probe proves this exact tab,
		// route, runtime, and selection generation is no longer locally owned.
		// This covers generation conflicts and transient 5xx responses without
		// reopening input against an ambiguous writer.
		reconcileOwnership()
		return fmt.Errorf("reclaim session: %s", errMsg)
	}
	// Reclaim succeeded: Serve now owns the session again. Clear the spectator
	// pin immediately so the composer un-locks without waiting for the next
	// status poll to observe takenOver=false.
	a.registry.Mu.Lock()
	if tab := a.registry.Tabs[tabID]; stillCurrent(tab) {
		tab.Session.TakenOver = false
		meta := remoteTabMetaLocked(tab)
		a.registry.Mu.Unlock()
		a.emitRemoteEvent("remote-tab:updated", meta)
	} else {
		a.registry.Mu.Unlock()
	}
	procutil.GoRemoteTabSafe(&a.registry.Tasks, "reclaimStatusRefresh", func() { _, _ = a.RemoteTabStatus(tabID) }, a.panicSink)
	return nil
}

func (a *App) SubmitRemoteTab(tabID, text string) error {
	return a.registry.SubmitTab(tabID, text)
}

func (a *App) CancelRemoteTab(tabID string) error {
	return a.registry.CancelTab(tabID)
}

// ApproveRemoteTab answers a tool-approval request (scopes preserved in
// desktopremote.ApproveTab).
func (a *App) ApproveRemoteTab(tabID, callID, decision string) error {
	return a.registry.ApproveTab(tabID, callID, decision)
}

// ResolveRemoteTabPlanDecision preserves the three distinct exit_plan_mode
// outcomes (semantics in desktopremote.ResolveTabPlanDecision).
func (a *App) ResolveRemoteTabPlanDecision(tabID, callID, action, feedback string) error {
	return a.registry.ResolveTabPlanDecision(tabID, callID, action, feedback)
}

// AnswerRemoteTab preserves the batch ask id at the top level (wire shape in
// desktopremote.AnswerTab).
func (a *App) AnswerRemoteTab(tabID, callID string, answers []RemoteAskAnswer) error {
	return a.registry.AnswerTab(tabID, callID, answers)
}

func (a *App) SubmitRemoteTabExtensionForm(tabID, pluginID, surfaceID string, values map[string]any) error {
	if err := a.registry.TabPost(tabID, "/extension-form", map[string]any{
		"pluginId": pluginID, "surfaceId": surfaceID, "values": values,
	}); err != nil {
		return err
	}
	a.registry.ClearRemotePendingExtensionForm(tabID, pluginID, surfaceID)
	return nil
}

// RewindRemoteTab rewinds to a checkpoint. Serve identifies checkpoints by
// TURN index and takes {turn, scope}; the checkpointID string is that turn.
func (a *App) RewindRemoteTab(tabID, checkpointID, scope string) error {
	client, base, expectedPath, err := a.registry.TabCommandTarget(tabID)
	if err != nil {
		return err
	}
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	turn, convErr := strconv.Atoi(strings.TrimSpace(checkpointID))
	if convErr != nil {
		return fmt.Errorf("invalid checkpoint id %q: want the turn index", checkpointID)
	}
	scope = strings.TrimSpace(scope)
	switch scope {
	case "code", "conversation", "both":
	default:
		return fmt.Errorf("invalid rewind scope %q", scope)
	}
	body, _ := json.Marshal(map[string]any{"turn": turn, "scope": scope})
	return servePostForSession(ctx, client, serveURL(base, "/rewind"), body, expectedPath)
}

func (a *App) SetRemoteTabToolApprovalMode(tabID, mode string) error {
	client, base, expectedPath, err := a.registry.TabCommandTarget(tabID)
	if err != nil {
		return err
	}
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	body, _ := json.Marshal(map[string]string{"mode": mode})
	return servePostForSession(ctx, client, serveURL(base, "/tool-approval-mode"), body, expectedPath)
}

func (a *App) SetRemoteTabComposerProfile(tabID, collaborationMode, toolApprovalMode, goal string) ([]string, error) {
	client, base, expectedPath, err := a.registry.TabCommandTarget(tabID)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]any{
		"collaborationMode": collaborationMode,
		"toolApprovalMode":  toolApprovalMode,
		"goal":              goal,
	})
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	resp, err := serveDoForSession(ctx, client, http.MethodPost, serveURL(base, "/composer-profile"), body, expectedPath)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if message := strings.TrimSpace(string(data)); message != "" {
			return nil, fmt.Errorf("%s: status %d: %s", serveURL(base, "/composer-profile"), resp.StatusCode, message)
		}
		return nil, fmt.Errorf("%s: status %d", serveURL(base, "/composer-profile"), resp.StatusCode)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return []string{}, nil
	}
	var result struct {
		DrainedApprovalIDs []string `json:"drainedApprovalIDs"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("decode remote composer profile response: %w", err)
	}
	return result.DrainedApprovalIDs, nil
}

func (a *App) SetRemoteTabGoal(tabID, goal string) error {
	client, base, expectedPath, err := a.registry.TabCommandTarget(tabID)
	if err != nil {
		return err
	}
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	body, _ := json.Marshal(map[string]string{"goal": goal})
	return servePostForSession(ctx, client, serveURL(base, "/goal"), body, expectedPath)
}

func (a *App) SetRemoteTabQualityFloor(tabID, floor string) error {
	return a.registry.TabPost(tabID, "/quality-floor", map[string]any{"floor": floor})
}

func (a *App) RenameRemoteProjectSession(hostID, workspace, name, title string) error {
	if err := setRemoteSessionTitleOverride(hostID, workspace, name, title); err != nil {
		return err
	}

	a.registry.Mu.Lock()
	var live *remoteTab
	var liveID string
	var client *http.Client
	var base string
	for _, tab := range a.registry.Tabs {
		if tab.Ref.HostID == hostID && tab.Ref.Workspace == workspace && tab.Client != nil {
			live = tab
			liveID = tab.Id
			client = tab.Client
			base = tab.Base
			break
		}
	}
	a.registry.Mu.Unlock()
	if live == nil {
		return nil
	}
	if strings.TrimSpace(name) == "" {
		next := strings.TrimSpace(title)
		if next == "" {
			next = a.localizedDefaultTopicTitle()
		}
		a.registry.Mu.Lock()
		current := a.registry.Tabs[liveID]
		if current != live || current.Client != client || !current.Session.Reset {
			a.registry.Mu.Unlock()
			return nil
		}
		changed := current.TopicTitle != next
		current.TopicTitle = next
		meta := remoteTabMetaLocked(current)
		a.registry.Mu.Unlock()
		if changed {
			a.emitRemoteEvent("remote-tab:updated", meta)
			a.saveTabsFromRemote()
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	entries, err := serveSessions(ctx, client, base)
	if err != nil {
		return nil
	}
	for _, entry := range entries {
		if !entry.Current || entry.Name != name {
			continue
		}
		next := strings.TrimSpace(title)
		if next == "" {
			next = strings.TrimSpace(entry.Title)
		}
		if next == "" {
			next = remoteWorkspaceName(workspace)
		}
		a.registry.Mu.Lock()
		current := a.registry.Tabs[liveID]
		if current != live || current.Client != client {
			a.registry.Mu.Unlock()
			return nil
		}
		changed := current.TopicTitle != next
		if changed {
			current.TopicTitle = next
		}
		meta := remoteTabMetaLocked(current)
		a.registry.Mu.Unlock()
		if changed {
			a.emitRemoteEvent("remote-tab:updated", meta)
			a.saveTabsFromRemote()
		}
		return nil
	}
	return nil
}

func (a *App) SetRemoteSessionPinned(hostID, workspace, name string, pinned bool) error {
	return setRemoteSessionPinned(hostID, workspace, name, pinned)
}

func (a *App) SetRemoteProjectTitle(hostID, workspace, title string) error {
	return editUserConfig(func(c *config.Config) error {
		entry, ok := c.RemoteProject(hostID, workspace)
		if !ok {
			return fmt.Errorf("remote project %s:%s is not pinned", hostID, workspace)
		}
		entry.Title = strings.TrimSpace(title)
		return c.UpsertRemoteProject(entry)
	})
}

func (a *App) DeleteRemoteProjectSession(hostID, workspace, name string) error {
	client, base, done, err := a.serveClientForRef(hostID, workspace)
	if err != nil {
		return err
	}
	defer done()
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	body, _ := json.Marshal(map[string]string{"name": name})
	return servePost(ctx, client, serveURL(base, "/delete-session"), body)
}

// ── tl2083 批5：remoteTabPost/remoteTabGet 迁 desktopremote.TabPost/TabGet
// （BootContext/EnsureRemoteModelSettings hooks 回壳）。

func (a *App) SetRemoteTabModel(tabID, ref string) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil
	}
	a.remoteTabModelMu.Lock()
	defer a.remoteTabModelMu.Unlock()
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab == nil {
		a.registry.Mu.Unlock()
		return fmt.Errorf("remote tab %q is not connected", tabID)
	}
	hostID := tab.Ref.HostID
	workspace := tab.Ref.Workspace
	currentModel := tab.Model
	expectedPath := tab.Routing.CurrentPath
	expectedGen := tab.Gen
	client, base := tab.Client, tab.Base
	usable := client != nil && tab.State == "ready"
	a.registry.Mu.Unlock()
	localProxy := a.registry.RemoteTabLocalProxy(tabID)

	next := ref
	if localProxy {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		if strings.TrimSpace(currentModel) == "" {
			currentModel = strings.TrimSpace(cfg.DefaultModel)
		}
		entry, ok := cfg.ResolveModel(ref)
		if !ok {
			return fmt.Errorf("unknown model %q", ref)
		}
		if !modelProviderAccessAllowed(cfg.Desktop.ProviderAccess, entry.Name) {
			return fmt.Errorf("model %q is not available", ref)
		}
		canonical := entry.Name + "/" + entry.Model
		if _, err := resolveProxyProvider(cfg, canonical); err != nil {
			return err
		}
		if !usable {
			return fmt.Errorf("remote tab %q is not connected", tabID)
		}
		rt, err := a.remoteRT()
		if err != nil {
			return err
		}
		ctx, cancel := desktopremote.CommandContext(a.bootContext())
		defer cancel()
		if err := rt.SwitchCredentialProxyModel(ctx, hostID, workspace, currentModel, canonical, expectedPath); err != nil {
			return err
		}
		next = canonical
	} else {
		if !usable {
			return fmt.Errorf("remote tab %q is not connected", tabID)
		}
		payload, _ := json.Marshal(map[string]any{"ref": ref})
		ctx, cancel := desktopremote.CommandContext(a.bootContext())
		defer cancel()
		if err := servePostForSession(ctx, client, serveURL(base, "/model"), payload, expectedPath); err != nil {
			return err
		}
	}

	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	a.registry.Mu.Lock()
	current := a.registry.Tabs[tabID]
	if current != tab || current.Client != client || current.Gen != expectedGen {
		a.registry.Mu.Unlock()
		return fmt.Errorf("remote tab %q closed while switching model", tabID)
	}
	if current.Routing.CurrentPath != expectedPath {
		// The fenced request changed the session that was visible when it began,
		// but another client has since promoted a newer foreground route. Do not
		// label that newer session with the older session's model response.
		a.registry.Mu.Unlock()
		return nil
	}
	current.Model = next
	current.ModelSeq = desktopremote.NextTabModelSeq()
	meta := remoteTabMetaLocked(current)
	a.registry.Mu.Unlock()
	a.saveTabsFromRemote()
	a.emitRemoteEvent("remote-tab:updated", meta)
	return nil
}

func (a *App) remoteServeModelsForTab(tabID, current string) ([]ModelInfo, error) {
	raw, err := a.registry.TabGet(tabID, "/models")
	if err != nil {
		return nil, err
	}
	var payload struct {
		Models []struct {
			Ref      string `json:"ref"`
			Provider string `json:"provider"`
			Model    string `json:"model"`
			Active   bool   `json:"active"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	cur := strings.TrimSpace(current)
	out := make([]ModelInfo, 0, len(payload.Models))
	for _, entry := range payload.Models {
		ref := strings.TrimSpace(entry.Ref)
		if ref == "" {
			continue
		}
		out = append(out, ModelInfo{Ref: ref, Provider: entry.Provider, Model: entry.Model, Current: ref == cur || entry.Active})
	}
	return out, nil
}

func (a *App) SetRemoteTabEffort(tabID, level string) error {
	return a.registry.TabPost(tabID, "/effort", map[string]any{"level": level})
}

func (a *App) PauseRemoteTabGoal(tabID string) error {
	return a.registry.TabPost(tabID, "/goal/pause", nil)
}

func (a *App) ResumeRemoteTabGoal(tabID string) error {
	return a.registry.TabPost(tabID, "/goal/resume", nil)
}

func (a *App) CancelRemoteTabJobs(tabID string, jobIDs []string) error {
	return a.registry.TabPost(tabID, "/jobs/cancel", map[string]any{"ids": jobIDs})
}

func (a *App) SteerRemoteTab(tabID, input string) error {
	input = strings.TrimSpace(input)
	if input == "" {
		return fmt.Errorf("guidance is required")
	}
	return a.registry.TabPost(tabID, "/inbox/items", map[string]any{"input": input, "intent": "steer"})
}

func (a *App) CompactRemoteTab(tabID, instructions string) error {
	return a.registry.TabPost(tabID, "/compact", map[string]any{"instructions": strings.TrimSpace(instructions)})
}

func (a *App) ReplayRemoteTabPrompts(tabID string) (json.RawMessage, error) {
	return a.registry.TabGet(tabID, "/pending-prompts")
}

func (a *App) ForkRemoteTab(tabID string, turn int, name string) error {
	return a.registry.TabPost(tabID, "/fork", map[string]any{"turn": turn, "name": name})
}

func (a *App) SummarizeRemoteTab(tabID string, turn int, mode string) error {
	return a.registry.TabPost(tabID, "/summarize", map[string]any{"turn": turn, "mode": mode})
}

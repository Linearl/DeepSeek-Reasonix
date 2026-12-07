package main

// binds_subagent.go — tl2078 自 binds_app.go 细分新卷（subagent 面）。\nsubagent 前台登记 7 + 消息投递 3 + 工具枚举 1 + agentimport 外部工具导入 3，14 方法。\n字节级 cut&paste 零行为变更；方案=docs/reasonix/issues/reports/调研报告【非诊断】/tl2078-misc卷细分方案-20261207.md（乙档已批）。

import (
	"context"
	"fmt"
	"path/filepath"
	"reasonix/desktop/internal/desktop/appstate"
	"reasonix/internal/agent"
	"reasonix/internal/agentimport"
	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/subagentmailbox"
	"reasonix/internal/tool"
	"sort"
	"strings"
	"time"
)

// AgentImportScan scans the installed external AI coding tools (pure read —
// never writes to the external tools' files).
func (a *App) AgentImportScan() AgentImportScanView {
	scanner := agentImportScanner()
	result := scanner.Scan()
	view := AgentImportScanView{}
	for _, src := range result.Sources {
		paths := make(map[string]string, len(src.Paths))
		for kind, path := range src.Paths {
			paths[string(kind)] = path
		}
		view.Sources = append(view.Sources, AgentImportSourceView{
			Tool:     string(src.Tool),
			Detected: src.Detected,
			Paths:    paths,
			Note:     src.Note,
			Items:    src.Items,
		})
	}
	for _, cand := range result.Candidates {
		view.Items = append(view.Items, AgentImportItemView{
			ID:             cand.ID,
			Tool:           string(cand.Tool),
			Kind:           string(cand.Kind),
			Name:           cand.Name,
			Description:    cand.Description,
			SourcePath:     cand.SourcePath,
			Preview:        cand.Preview,
			Conflict:       cand.Conflict,
			NativelyActive: cand.NativelyActive,
			Recommended:    cand.Recommended,
			Notes:          cand.Notes,
		})
	}
	return view
}

// agentImportMCPSink persists each imported MCP entry. With a live session it
// goes through the controller (persist + connect, the cc-switch import path);
// without one it writes the user config directly so the entries load next
// session.
func (a *App) agentImportMCPSink() agentimport.MCPSink {
	return func(entry config.PluginEntry) error {
		_, ctrl := a.activeTabAndCtrl()
		if ctrl == nil {
			_, _, _, err := config.ImportCCSwitchMCPEntries([]config.PluginEntry{entry})
			return err
		}
		_, _, _, _, _, _, err := ctrl.ImportMCPEntries([]config.PluginEntry{entry})
		return err
	}
}

// AgentImportImport lands the selected items into Reasonix storage, honouring
// per-item conflict policies, then refreshes the live surfaces best-effort.
func (a *App) AgentImportImport(requests []AgentImportRequestView) (AgentImportReceiptView, error) {
	if len(requests) == 0 {
		return AgentImportReceiptView{}, fmt.Errorf("nothing selected to import")
	}
	importer := agentimport.Importer{
		Scanner: agentImportScanner(),
		MCPSink: a.agentImportMCPSink(),
	}
	parsed := make([]agentimport.ImportRequest, 0, len(requests))
	for _, req := range requests {
		parsed = append(parsed, agentimport.ImportRequest{
			ID:     req.ID,
			Policy: agentimport.ConflictPolicy(strings.TrimSpace(req.Policy)),
		})
	}
	receipt, err := importer.Import(parsed)
	if err != nil {
		return AgentImportReceiptView{}, err
	}
	view := AgentImportReceiptView{
		Imported: receipt.Imported,
		Skipped:  receipt.Skipped,
		Failed:   receipt.Failed,
	}
	for _, item := range receipt.Items {
		view.Items = append(view.Items, AgentImportOutcomeView{
			ID:     item.ID,
			Tool:   string(item.Tool),
			Kind:   string(item.Kind),
			Name:   item.Name,
			Status: item.Status,
			Detail: item.Detail,
		})
	}
	if receipt.Imported > 0 || receipt.Failed > 0 {
		// Best-effort live refresh: a busy session simply picks the imported
		// files up on its next rebuild.
		if err := a.RefreshSkills(); err == nil {
			view.SkillsRefreshed = true
		}
		if err := a.ReloadCommands(); err == nil {
			view.CommandsReloaded = true
		}
	}
	return view, nil
}

// AvailableSubagentTools lists the tool names a subagent profile's
// "available tools" picker may offer. Scoped to compile-time builtins for
// v1 — MCP/plugin tools are per-session/per-connection and would need a new live-registry accessor on control.Capabilities to enumerate safely; a profile's allowed-tools already degrades gracefully (FilterRegistry drops unknown names silently) if extended to MCP names by hand later. Tools that are always excluded from every subagent regardless of an explicit allowlist (agent.AlwaysHiddenSubagentTools) are left out entirely — they'd be a selectable no-op otherwise.
func (a *App) AvailableSubagentTools() []ToolView {
	hidden := map[string]bool{}
	for _, name := range agent.AlwaysHiddenSubagentTools() {
		hidden[name] = true
	}
	entries := tool.BuiltinContractEntries()
	out := make([]ToolView, 0, len(entries))
	for _, e := range entries {
		if hidden[e.Name] {
			continue
		}
		out = append(out, ToolView{Name: e.Name, Description: e.Description, ReadOnlyHint: e.ReadOnly})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// noteSubagentLifecycle maintains the foreground registry from one lifecycle
// transition. tabID is the emitting sink's current binding — the tab the
// parent turn (or its rebound runtime) is displayed in.
func (a *App) noteSubagentLifecycle(tabID string, info event.SubagentLifecycleInfo) {
	if a == nil || strings.TrimSpace(tabID) == "" || strings.TrimSpace(info.Ref) == "" {
		return
	}
	switch {
	case foregroundLifecycleAlivePhases[info.Phase]:
		if info.Background {
			// Job-owned child: the background job row already represents it.
			// Counting it here too would double the badge (task 557 dedupe).
			return
		}
		startedAt := info.StartUnixMs
		if startedAt == 0 {
			startedAt = time.Now().UnixMilli()
		}
		a.foregroundSubagentsMu.Lock()
		if a.foregroundSubagents == nil {
			a.foregroundSubagents = make(map[string]map[string]appstate.ForegroundSubagentEntry)
		}
		refs := a.foregroundSubagents[tabID]
		if refs == nil {
			refs = make(map[string]appstate.ForegroundSubagentEntry)
			a.foregroundSubagents[tabID] = refs
		}
		refs[info.Ref] = appstate.ForegroundSubagentEntry{ExecutionID: strings.TrimSpace(info.ExecutionID), Name: info.Skill, Description: info.Description, StartedAt: startedAt, ParentToolCallID: info.ParentToolCallID, LastActivity: startedAt}
		a.foregroundSubagentsMu.Unlock()
	case foregroundLifecycleTerminalPhases[info.Phase]:
		a.removeForegroundSubagentExecution(tabID, info.Ref, info.ExecutionID)
	}
}

// noteSubagentActivity（tl1447）刷新一个运行中前台子代理的最后活跃时刻。
// 调用源是 tabEventSink.Emit：子代理进度管道的每个事件（ToolProgress，带
// SubagentRef）都是可观测活动——reasoning/text/notice 预览与阶段变迁都会
// 走它，静默时长因此覆盖「长工具调用不产预览」的真实静默。仅刷新既有行：
// 后台子代理不进本登记表（job 行代表它），无主 ref 天然 no-op，所以本函数
// 永远不凭一个活动事件造行（造行是 lifecycle 活相的特权）。
func (a *App) noteSubagentActivity(tabID, ref string) {
	if a == nil || strings.TrimSpace(tabID) == "" || strings.TrimSpace(ref) == "" {
		return
	}
	now := time.Now().UnixMilli()
	a.foregroundSubagentsMu.Lock()
	if refs := a.foregroundSubagents[tabID]; refs != nil {
		if entry, ok := refs[ref]; ok {
			entry.LastActivity = now
			refs[ref] = entry
		}
	}
	a.foregroundSubagentsMu.Unlock()
}

// removeForegroundSubagent drops one ref from a tab's set, pruning the tab
// entry when the set drains so the registry never grows per tab.
func (a *App) removeForegroundSubagent(tabID, ref string) {
	a.removeForegroundSubagentExecution(tabID, ref, "")
}

// removeForegroundSubagentExecution drops one ref only when expectedExecutionID
// matches the registered entry's generation (or either is empty). A delayed
// terminal lifecycle event from an older round never evicts a newly woken run
// (tl1950).
func (a *App) removeForegroundSubagentExecution(tabID, ref, expectedExecutionID string) {
	expectedExecutionID = strings.TrimSpace(expectedExecutionID)
	a.foregroundSubagentsMu.Lock()
	defer a.foregroundSubagentsMu.Unlock()
	refs := a.foregroundSubagents[tabID]
	if refs == nil {
		return
	}
	if entry, ok := refs[ref]; ok && expectedExecutionID != "" && entry.ExecutionID != "" && entry.ExecutionID != expectedExecutionID {
		return
	}
	delete(refs, ref)
	if len(refs) == 0 {
		delete(a.foregroundSubagents, tabID)
	}
}

// clearForegroundSubagents drops every entry for one tab. Called on the
// turn boundary (TurnStarted defensively, TurnDone authoritatively): a
// foreground sub-agent cannot outlive its parent turn, so whatever survived
// there is residue from an interrupted or abnormally ended turn.
func (a *App) clearForegroundSubagents(tabID string) {
	if a == nil || strings.TrimSpace(tabID) == "" {
		return
	}
	a.foregroundSubagentsMu.Lock()
	delete(a.foregroundSubagents, tabID)
	a.foregroundSubagentsMu.Unlock()
}

// moveForegroundSubagents carries a rebound runtime's running foreground
// sub-agents to the new binding. Detach (tab closed with the session kept
// running) and reattach rebind the same controller sink to a different tab;
// without the move, the old tab's entries would linger with no turn left to
// clear them.
func (a *App) moveForegroundSubagents(fromTabID, toTabID string) {
	if a == nil || fromTabID == "" || toTabID == "" || fromTabID == toTabID {
		return
	}
	a.foregroundSubagentsMu.Lock()
	defer a.foregroundSubagentsMu.Unlock()
	refs, ok := a.foregroundSubagents[fromTabID]
	if !ok {
		return
	}
	delete(a.foregroundSubagents, fromTabID)
	target := a.foregroundSubagents[toTabID]
	if target == nil {
		a.foregroundSubagents[toTabID] = refs
		return
	}
	for ref, entry := range refs {
		target[ref] = entry
	}
}

// RunningSubagents returns every process-local running foreground sub-agent,
// across visible and detached runtimes — the same cross-tab breadth the
// background runtime list (task 440) gives jobs. The current tab's capsule
// merges them next to its jobs; other tabs' entries carry their tab title as
// the row origin.
func (a *App) RunningSubagents() []ForegroundSubagentView {
	if a == nil {
		return []ForegroundSubagentView{}
	}
	a.foregroundSubagentsMu.RLock()
	type staged struct {
		tabID string
		entry appstate.ForegroundSubagentEntry
		ref   string
	}
	stagedEntries := make([]staged, 0, len(a.foregroundSubagents))
	for tabID, refs := range a.foregroundSubagents {
		for ref, entry := range refs {
			stagedEntries = append(stagedEntries, staged{tabID: tabID, entry: entry, ref: ref})
		}
	}
	a.foregroundSubagentsMu.RUnlock()

	// Titles resolve outside the registry lock: a.Mu and the registry mutex
	// are never held together. Same title fallback as BackgroundRuntimes.
	titles := make(map[string]string, len(a.tabs)+len(a.detachedSessions))
	a.mu.RLock()
	for _, tab := range a.tabs {
		if tab == nil {
			continue
		}
		title := strings.TrimSpace(tab.TopicTitle)
		if title == "" {
			title = strings.TrimSpace(tab.Label)
		}
		titles[tab.ID] = title
	}
	for _, tab := range a.detachedSessions {
		if tab == nil {
			continue
		}
		title := strings.TrimSpace(tab.TopicTitle)
		if title == "" {
			title = strings.TrimSpace(tab.Label)
		}
		titles[tab.ID] = title
	}
	a.mu.RUnlock()

	out := make([]ForegroundSubagentView, 0, len(stagedEntries))
	for _, item := range stagedEntries {
		lastActivity := item.entry.LastActivity
		if lastActivity == 0 {
			// 旧登记行无活跃面（升级窗口）：退化为起点，静默从起点起算——
			// 宁可早示警也不谎报「刚活跃过」。
			lastActivity = item.entry.StartedAt
		}
		out = append(out, ForegroundSubagentView{
			TabID:            item.tabID,
			Title:            titles[item.tabID],
			Ref:              item.ref,
			ExecutionID:      item.entry.ExecutionID,
			Name:             item.entry.Name,
			Description:      item.entry.Description,
			StartedAt:        item.entry.StartedAt,
			ParentToolCallID: item.entry.ParentToolCallID,
			LastActivityAt:   lastActivity,
		})
	}
	// Deterministic order: start time, then tab, then ref — map iteration is
	// random and the capsule preserves snapshot order within groups.
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartedAt != out[j].StartedAt {
			return out[i].StartedAt < out[j].StartedAt
		}
		if out[i].TabID != out[j].TabID {
			return out[i].TabID < out[j].TabID
		}
		return out[i].Ref < out[j].Ref
	})
	return out
}

func (a *App) deliverSubagentMessageViaControllerOrMailbox(dir, validatedSessionPath, ref, from, summary, text string) (SubagentSendReceiptView, error) {
	if _, ctrl := a.controllerForSessionPath(validatedSessionPath); ctrl != nil {
		if deliverer, ok := ctrl.(subagentMessageDeliverer); ok {
			receipt, handled, err := deliverer.DeliverSubagentMessage(context.Background(), ref, from, summary, text)
			if err != nil {
				return SubagentSendReceiptView{}, err
			}
			if handled {
				return SubagentSendReceiptView{
					MessageID:   receipt.MessageID,
					Disposition: receipt.Disposition,
					JobID:       receipt.JobID,
					ExecutionID: receipt.ExecutionID,
					Ref:         receipt.Ref,
				}, nil
			}
		}
	}
	hub := &subagentmailbox.Hub{Dir: filepath.Join(dir, "subagents")}
	receipt, err := hub.Deliver(ref, from, summary, text)
	if err != nil {
		return SubagentSendReceiptView{}, err
	}
	return SubagentSendReceiptView{
		MessageID:   receipt.Entry.ID,
		Disposition: receipt.Disposition,
		Ref:         ref,
	}, nil
}

// SendSubagentMessage persists one user message in the target sub-agent's
// mailbox and, when that sub-agent is running in this process, injects it at
// the child's next tool-round gap. The ref must appear in the parent
// session's own artifact list — the same membership proof ReadSubagentSession
// uses — so a traversal-shaped ref can only fail with "does not belong".
//
// The channel deliberately bypasses the controller turn-admission path: the
// parent tab being busy or rotating never blocks a send, and a send never
// queues a parent turn. Delivery order is persist-first: every receipt has
// the message durable on disk.
func (a *App) SendSubagentMessage(sessionPath, ref, summary, text string) (SubagentSendReceiptView, error) {
	sessionPath = strings.TrimSpace(sessionPath)
	ref = strings.TrimSpace(ref)
	summary = strings.TrimSpace(summary)
	text = strings.TrimSpace(text)
	if sessionPath == "" {
		return SubagentSendReceiptView{}, fmt.Errorf("empty session path")
	}
	if ref == "" {
		return SubagentSendReceiptView{}, fmt.Errorf("empty subagent reference")
	}
	if text == "" {
		return SubagentSendReceiptView{}, fmt.Errorf("empty message text")
	}
	// Switch gate first: off means nothing is written and nothing is sent.
	cfg, err := config.Load()
	if err != nil {
		return SubagentSendReceiptView{}, fmt.Errorf("config unavailable: %w", err)
	}
	if !cfg.SubagentMessagingEnabled() {
		return SubagentSendReceiptView{Disposition: subagentmailbox.DispositionDisabled}, nil
	}
	dir, validated, err := a.sessionDirForPath(sessionPath)
	if err != nil {
		return SubagentSendReceiptView{}, err
	}
	// Membership proof: the ref must be listed in this parent's artifacts.
	artifacts, err := agent.ListSubagentsByParent(dir, agent.BranchID(validated))
	if err != nil {
		return SubagentSendReceiptView{}, err
	}
	known := false
	for _, artifact := range artifacts {
		if artifact.Ref == ref {
			known = true
			break
		}
	}
	if !known {
		return SubagentSendReceiptView{}, fmt.Errorf("subagent %q does not belong to this session", ref)
	}
	return a.deliverSubagentMessageViaControllerOrMailbox(dir, validated, ref, subagentmailbox.FromUser, summary, text)
}

// ContinueSubagentForSession（tl1447 缺陷②）向一个子代理发「继续」续轮唤醒。
// 与 SendSubagentMessage 同一条持久先行投递链（persist-first：回执即落盘），
// 但不挂在 experimental_subagent_messaging 开关下——续轮是静默子代理的活性
// 处置入口（先确认后继续由面板两步确认承担），不是可选消息特性；开关关闭
// 只停用户消息面，不停处置面。归属证明与 SendSubagentMessage 同一道闸：
// ref 必须列在本会话 artifact 清单内，traversal 形 ref 只能落在 not-found。
func (a *App) ContinueSubagentForSession(sessionPath, ref string) (SubagentSendReceiptView, error) {
	sessionPath = strings.TrimSpace(sessionPath)
	ref = strings.TrimSpace(ref)
	if sessionPath == "" {
		return SubagentSendReceiptView{}, fmt.Errorf("empty session path")
	}
	if ref == "" {
		return SubagentSendReceiptView{}, fmt.Errorf("empty subagent reference")
	}
	dir, validated, err := a.sessionDirForPath(sessionPath)
	if err != nil {
		return SubagentSendReceiptView{}, err
	}
	artifacts, err := agent.ListSubagentsByParent(dir, agent.BranchID(validated))
	if err != nil {
		return SubagentSendReceiptView{}, err
	}
	known := false
	for _, artifact := range artifacts {
		if artifact.Ref == ref {
			known = true
			break
		}
	}
	if !known {
		return SubagentSendReceiptView{}, fmt.Errorf("subagent %q does not belong to this session", ref)
	}
	return a.deliverSubagentMessageViaControllerOrMailbox(dir, validated, ref, subagentmailbox.FromUser, tl1447ContinueSummary, tl1447ContinueText)
}

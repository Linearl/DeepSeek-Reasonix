package main

// binds_app.go — tl2065 binds 收拢卷11（app 杂项面 misc 族）。
// 字节级 cut&paste，零行为变更（垫片/wiring/mock 形态特殊件留根）。撞名适应：wails runtime 裸引用 10 处规范化为 wailsruntime 别名（语义恒等）；crypto/rand Read 1 处改 crand 别名。登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 60 文件 / 213 方法，字节级搬运（cut&paste）。

import (
	"bytes"
	"context"
	crand "crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/pprof/profile"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"io"
	"log"
	"log/slog"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
		"reasonix/desktop/internal/desktop/collab"
"reasonix/desktop/internal/desktop/appstate"
	"reasonix/desktop/internal/desktop/appstats"
	"reasonix/desktop/internal/desktop/devinfo"
	"reasonix/desktop/internal/desktop/heartbeat"
	"reasonix/desktop/internal/desktop/open"
	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/desktop/internal/desktop/remote"
	"reasonix/desktop/internal/desktop/screenshot"
	"reasonix/desktop/internal/desktop/settingsview"
	"reasonix/internal/acp"
	"reasonix/internal/agent"
	"reasonix/internal/agentimport"
	"reasonix/internal/capdiag"
	"reasonix/internal/command"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/homemigrate"
	"reasonix/internal/hook"
	"reasonix/internal/i18n"
	"reasonix/internal/installsource"
	"reasonix/internal/netclient"
	"reasonix/internal/outputstyle"
	"reasonix/internal/plugin"
	"reasonix/internal/pluginpkg"
	"reasonix/internal/proc"
	"reasonix/internal/provider"
	"reasonix/internal/runjournal"
	"reasonix/internal/sandbox"
	"reasonix/internal/secrets"
	"reasonix/internal/servepool"
	"reasonix/internal/sessioncollab"
	"reasonix/internal/sessioninbox"
	"reasonix/internal/skill"
	"reasonix/internal/subagentmailbox"
	"reasonix/internal/tool"
	"reasonix/internal/workflow"
	"reasonix/internal/worktree"
	"runtime"
	goruntime "runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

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

// NotifyAskInteractionForTab forwards the ask panel's first selection or typed
// edit (task 806 要素①) to the tab's controller, which stops the reversible
// ask's auto-decide timer. Fire-and-forget: an unknown tab, a missing
// controller, or a prompt class without a timer is a silent no-op — the worst
// case is the pre-806 plain wait/timeout behavior, never an error surfaced to
// the user.
func (a *App) NotifyAskInteractionForTab(tabID, id string) {
	ctrl := a.ctrlByTabID(tabID)
	if ctrl == nil || id == "" {
		return
	}
	ctrl.NotifyAskInteraction(id)
}

// NotifyAskActivityForTab forwards panel hover (mousemove on the ask panel;
// task 844) to the tab's controller, which resets the reversible ask's
// auto-decide window — "the user is reading" — bounded by the controller's
// absolute hover budget, so continuous movement cannot defer the auto-decide
// forever. Same fire-and-forget posture as the interaction hop above.
func (a *App) NotifyAskActivityForTab(tabID, id string) {
	ctrl := a.ctrlByTabID(tabID)
	if ctrl == nil || id == "" {
		return
	}
	ctrl.NotifyAskActivity(id)
}

// NotifyAskTakeoverForTab forwards the ask panel's takeover toggle (task 849)
// to the tab's controller: true parks the reversible ask's auto-decide timer
// and its absolute hover budget outright — the user explicitly declared
// themselves present, so the ask waits indefinitely no matter how long they
// think — and since tl1408 it parks the autopilot high-risk window as well
// (the incident this closes: the high-risk panel surfaced the button, the
// backend answered false, the button rolled back and the 15s countdown
// expired beneath the user's hands). false releases the takeover, re-arming a
// fresh window. Unlike the two hops above this one reports back: false means
// no timed ask consumed the toggle (attended ask, high-risk ask without a
// held window outside autopilot, unknown/expired ID), which is the frontend's
// cue to roll its button state back so the panel never shows a takeover the
// backend is not honoring.
func (a *App) NotifyAskTakeoverForTab(tabID, id string, taking bool) bool {
	ctrl := a.ctrlByTabID(tabID)
	if ctrl == nil || id == "" {
		return false
	}
	return ctrl.NotifyAskTakeover(id, taking)
}

// publishBindingSnapshotLocked copies the current binding into a fresh
// snapshot and publishes it. Caller must hold a.Mu (read or write).
func (a *App) publishBindingSnapshotLocked() *appBindingSnapshot {
	snap := &appBindingSnapshot{at: time.Now()}
	if tab := a.activeTabLocked(); tab != nil {
		snap.activeTabID = tab.ID
		snap.tab = tab
		snap.ctrl = tab.Ctrl
		snap.root = strings.TrimSpace(tab.WorkspaceRoot)
		snap.present = true
	}
	a.bindingSnap.Store(snap)
	return snap
}

// bindingSnapshotNow returns the newest binding state without waiting on a.Mu.
// fresh=true: the TryRLock succeeded and the snapshot was refreshed from live
// state — byte-identical to the old RLock read. fresh=false: a writer holds or
// is queued on a.Mu (Go RWMutex writer priority); the last published snapshot
// answers instead and every stale answer is logged (tl1307 precondition ②).
func (a *App) bindingSnapshotNow() (*appBindingSnapshot, bool) {
	if a.mu.TryRLock() {
		snap := a.publishBindingSnapshotLocked()
		a.mu.RUnlock()
		return snap, true
	}
	snap := a.bindingSnap.Load()
	if snap == nil {
		// Bootstrap: a writer holds the lock and no reader ever published.
		// Publish the empty binding (no active tab) so callers get a stable
		// stale answer; the next uncontended read refreshes it.
		snap = &appBindingSnapshot{at: time.Now()}
		a.bindingSnap.CompareAndSwap(nil, snap)
	}
	slog.Warn("desktop: binding snapshot stale fallback (writer holds a.Mu; tl1500 刀①)",
		"age_ms", time.Since(snap.at).Milliseconds(),
		"active_tab", snap.activeTabID,
		"has_tab", snap.present)
	return snap, false
}

func (a *App) noticeForTab(tabID, text string) {
	tab := a.tabByID(tabID)
	if tab != nil && tab.Sink != nil {
		tab.Sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: text})
	}
}

func (a *App) warnForTab(tabID, text string) {
	tab := a.tabByID(tabID)
	if tab != nil && tab.Sink != nil {
		tab.Sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Text: text})
	}
}

// ConfirmAction shows a native confirmation dialog and returns true when the user
// clicks the confirm button. For destructive actions the dialog type is Warning so
// the platform can apply its danger styling (red tint on macOS, etc.).
func (a *App) ConfirmAction(req NativeConfirmRequest) (bool, error) {
	if a.ctx == nil {
		return false, nil
	}
	dialogType := wailsruntime.QuestionDialog
	if req.Destructive {
		dialogType = wailsruntime.WarningDialog
	}
	confirm := req.ConfirmLabel
	if confirm == "" {
		confirm = "OK"
	}
	cancel := req.CancelLabel
	if cancel == "" {
		cancel = "Cancel"
	}
	title := req.Title
	if title == "" {
		title = req.Message
	}
	body := req.Message
	if req.Detail != "" {
		if body != "" {
			body += "\n\n" + req.Detail
		} else {
			body = req.Detail
		}
	}
	defaultBtn := confirm
	if req.Destructive {
		// On destructive actions, make cancel the default so Enter / Space
		// does NOT accidentally confirm. ESC always maps to CancelButton.
		defaultBtn = cancel
	}
	result, err := wailsruntime.MessageDialog(a.ctx, wailsruntime.MessageDialogOptions{
		Type:          dialogType,
		Title:         title,
		Message:       body,
		Buttons:       []string{confirm, cancel},
		DefaultButton: defaultBtn,
		CancelButton:  cancel,
	})
	if err != nil {
		return false, err
	}
	return result == confirm, nil
}

func (a *App) NeedsOnboarding() bool {
	cfg, err := config.LoadForRootReadOnly(a.activeWorkspaceRoot())
	if err != nil {
		// Configuration errors already surface through the startup error banner.
		// Do not cover their recovery path with an onboarding gate.
		return false
	}
	for i := range cfg.Providers {
		p := &cfg.Providers[i]
		if !modelProviderAccessAllowed(cfg.Desktop.ProviderAccess, p.Name) || !p.Configured() || len(p.ChatModelList()) == 0 {
			continue
		}
		return false
	}
	return true
}

// ConnectKey validates apiKey against the balance endpoint, persists it to
// Reasonix's global .env, and rebuilds the controller so the new key takes effect.
func (a *App) ConnectKey(apiKey string) (string, error) {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return "", fmt.Errorf("key is required")
	}
	ctx, cancel := context.WithTimeout(a.reqCtx(), 8*time.Second)
	defer cancel()
	if _, err := connectKeyBalanceFetch(ctx, nil, onboardingBalanceURL, apiKey); err != nil {
		return "", fmt.Errorf("validate: %w", err)
	}
	return a.AddOfficialProviderAccess("deepseek", apiKey)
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

// noteBackgroundAskToast fires the task-991 reminder when an AskRequest lands
// on a tab that is provably not the active one. Conservative on every edge:
// no active tab (startup/replay) or a self-addressed event emits nothing, so
// the toast can never fire for a panel the user is already looking at.
func (a *App) noteBackgroundAskToast(tabID string, e event.Event, emit func(string, ...any)) {
	if a == nil || tabID == "" || e.Ask.ID == "" {
		return
	}
	a.mu.RLock()
	active := a.activeTabID
	a.mu.RUnlock()
	// Only a positively-known background tab toasts: with no active tab the
	// surface state is unknown (startup replay), and guessing "background"
	// there would re-toast every pending ask on every reopen.
	if active == "" || active == tabID {
		return
	}
	summary := ""
	if len(e.Ask.Questions) > 0 {
		summary = clipAskSummary(e.Ask.Questions[0].Prompt)
	}
	log.Printf("[ask-panel] background ask surfaced as toast tab=%s ask=%s waitMs=%d", tabID, e.Ask.ID, e.Ask.AutoDecideWaitMs)
	emit(askBackgroundNoticeEvent, AskBackgroundNotice{
		TabID:   tabID,
		AskID:   e.Ask.ID,
		WaitMs:  e.Ask.AutoDecideWaitMs,
		Summary: summary,
	})
}

// NotifyAskReattachForTab (task 991) is the toast-click hop: the user is
// coming to look at the panel, so the timed wait re-arms a fresh window and a
// fresh hover budget — the same re-presented semantics a session reopen uses
// (task 178). Deliberately NOT the task-806 interaction signal: a click that
// switches tabs must not stop the timer outright, or "clicked, then walked
// away" would hang the run forever; the fresh window still decides if the
// user never arrives. Fire-and-forget like the rest of the ask-signal bridge:
// unknown tab, missing controller, or a prompt class without a timer is a
// silent no-op.
func (a *App) NotifyAskReattachForTab(tabID, id string) {
	ctrl := a.ctrlByTabID(tabID)
	if ctrl == nil || id == "" {
		return
	}
	if notifier, ok := ctrl.(interface{ NotifyAskReattached(string) }); ok {
		notifier.NotifyAskReattached(id)
	}
}

// PickBlankProjectParent opens a folder chooser defaulting to the active
// project's parent, where sibling projects are normally created.
func (a *App) PickBlankProjectParent() (string, error) {
	if a.ctx == nil {
		return "", nil
	}
	cur, _ := os.Getwd()
	a.mu.RLock()
	if tab := a.activeTabLocked(); tab != nil && tab.WorkspaceRoot != "" {
		cur = filepath.Dir(tab.WorkspaceRoot)
	}
	a.mu.RUnlock()
	return wailsruntime.OpenDirectoryDialog(a.ctx, wailsruntime.OpenDialogOptions{
		Title:            "Choose where to create the project",
		DefaultDirectory: dialogDefaultDirectory(cur),
	})
}

// CreateBlankProject creates one new directory below parentDir and returns its
// absolute path; opening it remains on the existing workspace navigation path.
func (a *App) CreateBlankProject(parentDir, projectName string) (string, error) {
	return createBlankProject(parentDir, projectName)
}

// CapabilityDiagnostics returns a read-only capability report for the active
// workspace. When includeSessionRuntime is true, connected/failed/deferred
// status is merged from the active tab Host only — no new MCP processes are
// started, and no controller rebuild or session snapshot is triggered.
func (a *App) CapabilityDiagnostics(includeSessionRuntime bool) capdiag.Report {
	root, host := a.activeDiagSnapshot(includeSessionRuntime)
	opts := capdiag.Options{Root: root, Live: false}

	if !includeSessionRuntime {
		return capdiag.Collect(opts)
	}

	opts.RuntimeHost = host
	if host == nil {
		return capdiag.CollectWithRuntimeUnavailable(opts)
	}
	return capdiag.Collect(opts)
}

// activeDiagSnapshot reads workspace root and optional Host under one lock so
// a tab switch cannot pair project A's config with project B's runtime Host.
func (a *App) activeDiagSnapshot(includeHost bool) (root string, host *plugin.Host) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	tab := a.activeTabLocked()
	if tab == nil {
		return "", nil
	}
	root = tab.WorkspaceRoot
	if includeHost && tab.Ctrl != nil {
		host = tab.Ctrl.Host()
	}
	return root, host
}

// SaveChannelAttachment stores one pasted/screenshot image data URL under the
// global workspace .reasonix/attachments and returns the ABSOLUTE path — the
// channel message body references files by absolute path so receivers in any
// workspace can resolve them (the relative form only resolves against its
// owning workspace root, which channel members do not share).
func (a *App) SaveChannelAttachment(dataURL string) (string, error) {
	rel, err := control.SaveImageDataURLIn(globalWorkspaceRoot(), dataURL)
	if err != nil {
		return "", err
	}
	return filepath.Join(globalWorkspaceRoot(), filepath.FromSlash(rel)), nil
}

// SaveChannelClipboardImage reads the native OS clipboard image and stores it
// under the global workspace .reasonix/attachments (tl1465 D: the group-chat
// paste fallback chain — clipboard hints without file payload — previously
// anchored at the ACTIVE session workspace, so the chip previewed but the
// group message referenced a file outside the channel home). Same contract as
// SaveChannelAttachment: the ABSOLUTE path, ready to embed as @<path>.
func (a *App) SaveChannelClipboardImage() (string, error) {
	rel, err := control.SaveClipboardImageIn(globalWorkspaceRoot())
	if err != nil {
		return "", err
	}
	return filepath.Join(globalWorkspaceRoot(), filepath.FromSlash(rel)), nil
}

// ChannelAttachmentDataURL reads a channel attachment image back as a preview
// data URL. tl1421 probe discipline: the path must resolve INSIDE the channel
// attachment root (global workspace .reasonix/attachments); absolute paths are
// canonical (what the send chain embeds), the relative form is accepted as the
// storage primitive's native shape. Escapes are rejected, not widened.
// tl1465: message bodies reference attachments with the @-token grammar, and
// the renderer passes the token verbatim — normalize the leading @ away HERE,
// before any validation, so the containment check sees the bare path. The @
// strip is a prefix trim only; everything after it still has to clear the
// relative/containment/symlink gauntlet, so an "@.." escape gains nothing.
func (a *App) ChannelAttachmentDataURL(path string) (string, error) {
	root := globalWorkspaceRoot()
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", errChannelAttachmentEmpty
	}
	trimmed = strings.TrimPrefix(trimmed, "@")
	trimmed = strings.TrimSpace(trimmed)
	if trimmed == "" {
		return "", errChannelAttachmentEmpty
	}
	rel := trimmed
	if filepath.IsAbs(trimmed) {
		absRoot, err := filepath.Abs(root)
		if err != nil {
			return "", err
		}
		absPath, err := filepath.Abs(trimmed)
		if err != nil {
			return "", err
		}
		if absPath != absRoot && !strings.HasPrefix(absPath, absRoot+string(filepath.Separator)) {
			return "", errChannelAttachmentOutside
		}
		rel, err = filepath.Rel(absRoot, absPath)
		if err != nil {
			return "", err
		}
	}
	return control.ImageDataURLIn(root, filepath.ToSlash(rel))
}

// Commands lists the slash commands available this session — built-in actions,
// custom commands (.reasonix/commands), and MCP prompts — for the composer's "/"
// autocomplete menu.
func (a *App) Commands() []CommandInfo {
	out := []CommandInfo{
		{Name: "new", Description: i18n.M.CmdNew, Kind: "builtin", Group: "actions"},
		{Name: "clear", Description: i18n.M.CmdClear, Kind: "builtin", Group: "actions"},
		{Name: "compact", Description: i18n.M.CmdCompact, Kind: "builtin", Group: "actions"},
		{Name: "model", Description: i18n.M.CmdModel, Kind: "builtin", Group: "actions"},
		{Name: "provider", Description: i18n.M.CmdProvider, Kind: "builtin", Group: "management"},
		{Name: "effort", Description: i18n.M.CmdEffort, Kind: "builtin", Group: "actions"},
		{Name: "memory", Description: i18n.M.CmdMemory, Kind: "builtin", Group: "management"},
		{Name: "migrate", Description: i18n.M.CmdMigrate, Kind: "builtin", Group: "management"},
		{Name: "goal", Description: i18n.M.CmdGoal, Kind: "builtin", Group: "actions"},
		// tl1300：/workflow 运行已存定义（输入 / 可见；选中后参数补全列定义名，
		// 提交经 Controller.managementNotice 以当前会话运行，进度进工作流面板）。
		{Name: "workflow", Description: i18n.M.CmdWorkflow, Hint: "<name>", Kind: "builtin", Group: "actions"},
		{Name: "remember", Description: i18n.M.CmdRemember, Kind: "builtin", Group: "management"},
		{Name: "mcp", Description: i18n.M.CmdMcp, Kind: "builtin", Group: "integrations"},
		{Name: "hooks", Description: i18n.M.CmdHooks, Kind: "builtin", Group: "management"},
		{Name: "plugins", Description: i18n.M.CmdPlugins, Kind: "builtin", Group: "integrations"},
		{Name: "theme", Description: i18n.M.CmdTheme, Kind: "builtin", Group: "management"},
		{Name: "skill", Description: i18n.M.CmdSkill, Kind: "builtin", Group: "skills"},
		{Name: "reload-cmd", Description: i18n.M.CmdReloadCmd, Kind: "builtin", Group: "management"},
		{Name: "reload", Description: i18n.M.CmdReload, Kind: "builtin", Group: "management"},
	}
	a.mu.RLock()
	ctrl := a.activeCtrlLocked()
	a.mu.RUnlock()
	if ctrl == nil {
		return append(out, docsBuiltinCommand(control.DocsSlashName))
	}
	commands := ctrl.Commands()
	slashSkills := ctrl.SlashSkills()
	out = append(out, docsBuiltinCommand(control.ResolvedBuiltinSlashName(control.DocsSlashName, commands, slashSkills)))
	// Skills are invocable as slash commands (the model runs inline ones; subagent ones
	// run isolated). Listing them here is what surfaces /init, /explore, … in the
	// composer's slash menu; selecting one submits its displayed slash name, which the controller
	// resolves via RunSkill.
	for _, s := range slashSkills {
		kind := "skill"
		if s.RunAs == skill.RunSubagent {
			kind = "subagent"
		}
		group := "skills"
		if kind == "subagent" {
			group = "subagents"
		}
		out = append(out, CommandInfo{Name: s.SlashName(), Description: s.Description, Kind: kind, Group: group, Plugin: s.Plugin, Color: s.Color})
	}
	for _, c := range commands {
		if c.Hidden {
			continue
		}
		out = append(out, CommandInfo{Name: c.Name, Description: c.Description, Hint: c.ArgHint, Kind: "custom", Group: "skills", Plugin: c.Plugin})
	}
	if h := ctrl.Host(); h != nil {
		for _, p := range h.Prompts() {
			out = append(out, CommandInfo{Name: p.Name, Description: p.Description, Kind: "mcp", Group: "integrations"})
		}
	}
	return resolveDocsCommand(out)
}

// boundedContextUsageCompute runs the controller-derived gauge read bounded
// by contextUsageReadTimeout (task 882). The direct read runs on its own
// goroutine; if it exceeds the cap, the switch does not wait: the last cached
// value is served (or a defined default on the first read, before any cache
// exists - used/window zero means no data yet, which the gauge hides) and a
// warn log plus a tab notice record the fallback, so a degraded sample is
// diagnosable instead of silently slow. The stage tag matches the frontend's
// switch-tab ancillary batch name so the warn line pairs with the
// "switch-tab:ancillary context" timing breadcrumb.
func (a *App) boundedContextUsageCompute(tabID string, ctrl control.SessionAPI) contextUsageCompute {
	limit := a.contextUsageReadLimit()
	// Buffered channel: once the timeout branch has returned, the late send
	// lands in the buffer and the goroutine exits - an abandoned read never
	// leaks on the send, and its storeContextUsageCache still lands.
	done := make(chan contextUsageCompute, 1)
	go func() {
		compute := a.contextUsageComputeRun(ctrl)
		a.storeContextUsageCache(tabID, compute)
		done <- compute
	}()
	select {
	case compute := <-done:
		a.contextUsageNoticeCleared(tabID)
		return compute
	case <-time.After(limit):
		if cached, at, ok := a.cachedContextUsageForTab(tabID); ok {
			// A fallback hit is not an error for the caller - the switch must
			// go through - but it must leave a trace, or the multi-second
			// stalls that motivated task 882 would stay invisible forever.
			// 任务 1021: the notice trace is DEDUPED per tab — a session whose
			// gauge read blocks for minutes (a live compaction recomputes the
			// full transcript on every read) used to fire this notice once per
			// ancillary batch, flooding the transcript with identical lines.
			// The warn log keeps every occurrence; the notice reports the
			// FIRST timeout and a folded count once a read finally succeeds
			// (contextUsageNoticeCleared).
			slog.Warn("desktop: context usage read timed out; serving cached value",
				"tab", tabID, "stage", "switch-tab:ancillary context",
				"limit", limit, "cache_age", time.Since(at).Round(time.Millisecond))
			if first, _ := a.contextUsageNoticeMarkTimeout(tabID); first {
				a.noticeForTab(tabID, fmt.Sprintf("context read timed out (>%s); showing last known value", limit))
			}
			return cached
		}
		slog.Warn("desktop: context usage read timed out; no cached value, serving default",
			"tab", tabID, "stage", "switch-tab:ancillary context", "limit", limit)
		if first, _ := a.contextUsageNoticeMarkTimeout(tabID); first {
			a.noticeForTab(tabID, fmt.Sprintf("context read timed out (>%s); showing default", limit))
		}
		return contextUsageCompute{}
	}
}

// contextUsageNoticeMarkTimeout records one timeout for tabID and reports
// whether the caller should EMIT the user-facing notice: true only for the
// first timeout of an armed window (subsequent timeouts are folded into the
// same notice — their count surfaces via the clear message below).
func (a *App) contextUsageNoticeMarkTimeout(tabID string) (emit bool, suppressed int) {
	a.contextUsageCacheMu.Lock()
	defer a.contextUsageCacheMu.Unlock()
	if a.contextUsageNotices == nil {
		a.contextUsageNotices = make(map[string]appstate.ContextUsageNoticeState)
	}
	st := a.contextUsageNotices[tabID]
	if st.Armed {
		st.Suppress++
		a.contextUsageNotices[tabID] = st
		return false, st.Suppress
	}
	a.contextUsageNotices[tabID] = appstate.ContextUsageNoticeState{Armed: true}
	return true, 0
}

// contextUsageNoticeCleared runs on a successful (non-timeout) read: when
// timeouts were folded into an already-showing notice, ONE follow-up notice
// tells the user how many repeats it absorbed; then the marker disarms so the
// next degraded window announces itself again. The first-success call
// (suppressed == 0) is silent — the normal path must stay quiet (task 882).
func (a *App) contextUsageNoticeCleared(tabID string) {
	a.contextUsageCacheMu.Lock()
	st := a.contextUsageNotices[tabID]
	delete(a.contextUsageNotices, tabID)
	a.contextUsageCacheMu.Unlock()
	if st.Suppress > 0 {
		a.noticeForTab(tabID, fmt.Sprintf("context read recovered; %d repeat timeout(s) folded into the previous notice", st.Suppress))
	}
}

// contextUsageReadLimit resolves the timeout for one read: the production
// constant, unless a test shortened it via contextUsageReadLimitOverride.
func (a *App) contextUsageReadLimit() time.Duration {
	if a.contextUsageReadLimitOverride > 0 {
		return a.contextUsageReadLimitOverride
	}
	return contextUsageReadTimeout
}

// contextUsageComputeRun is the unbounded direct read; the stub exists so
// tests can simulate a slow source without a real transcript.
func (a *App) contextUsageComputeRun(ctrl control.SessionAPI) contextUsageCompute {
	if a.contextUsageReadStub != nil {
		return a.contextUsageReadStub(ctrl)
	}
	return contextUsageComputeFromController(ctrl)
}

func (a *App) cachedContextUsageForTab(tabID string) (contextUsageCompute, time.Time, bool) {
	a.contextUsageCacheMu.Lock()
	defer a.contextUsageCacheMu.Unlock()
	entry, ok := a.contextUsageCache[tabID]
	if !ok {
		return contextUsageCompute{}, time.Time{}, false
	}
	return entry.compute, entry.at, true
}

func (a *App) storeContextUsageCache(tabID string, compute contextUsageCompute) {
	a.contextUsageCacheMu.Lock()
	defer a.contextUsageCacheMu.Unlock()
	if a.contextUsageCache == nil {
		a.contextUsageCache = make(map[string]contextUsageCacheEntry)
	}
	a.contextUsageCache[tabID] = contextUsageCacheEntry{compute: compute, at: time.Now()}
}

// credentialProxyPort returns the proxy's loopback port, starting the proxy
// on first use.
func (a *App) credentialProxyPort() (int, error) {
	a.credProxyMu.Lock()
	defer a.credProxyMu.Unlock()
	if a.credProxy != nil {
		return a.credProxy.port, nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("credential proxy: listen: %w", err)
	}
	p := &credentialProxy{ln: ln, port: ln.Addr().(*net.TCPAddr).Port, routes: map[string]*credProxyRoute{}}
	p.modelSettingsSource = a.serveModelSettingsSource
	server := &http.Server{
		Handler:           p,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
	}
	p.server = server
	a.credProxy = p
	procutil.GoSafe("credentialProxy", func() { _ = server.Serve(ln) }, a.panicSink)
	return p.port, nil
}

func (a *App) closeCredentialProxy() {
	a.credProxyMu.Lock()
	defer a.credProxyMu.Unlock()
	if a.credProxy != nil {
		a.credProxy.close()
		a.credProxy = nil
	}
}

// credentialProxySecret loads (creating on first use) the persisted random
// secret every virtual token derives from. Rotating it revokes all tokens.
func (a *App) credentialProxySecret() (string, error) {
	desktopremote.RemotePrefsMu.Lock()
	defer desktopremote.RemotePrefsMu.Unlock()
	p, err := updateRemotePrefsLocked(func(p *remotePrefs) (bool, error) {
		if p.CredentialProxySecret != "" {
			return false, nil
		}
		buf := make([]byte, 32)
		if _, err := crand.Read(buf); err != nil {
			return false, fmt.Errorf("credential proxy: generate secret: %w", err)
		}
		p.CredentialProxySecret = hex.EncodeToString(buf)
		return true, nil
	})
	if err != nil {
		return "", fmt.Errorf("credential proxy: persist secret: %w", err)
	}
	return p.CredentialProxySecret, nil
}

// registerCredentialProxyRoute binds one workspace token to the current
// desktop default provider without exposing its real key to the remote.
func (a *App) registerCredentialProxyRoute(hostID, workspace string) (credentialProxyRouteInfo, error) {
	cfg, err := config.Load()
	if err != nil {
		return credentialProxyRouteInfo{}, err
	}
	ref := strings.TrimSpace(cfg.DefaultModel)
	if workspaceModel := a.desktopModelForWorkspace(hostID, workspace); workspaceModel != "" {
		ref = workspaceModel
	}
	return a.applyCredentialProxyModel(hostID, workspace, ref)
}

// desktopModelForWorkspace deterministically selects the newest tab-owned
// model for a workspace; map iteration order must never choose a route.
func (a *App) desktopModelForWorkspace(hostID, workspace string) string {
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	var selected string
	var selectedSeq uint64
	for _, tab := range a.registry.Tabs {
		if tab == nil || tab.Ref.HostID != hostID || tab.Ref.Workspace != workspace || strings.TrimSpace(tab.Model) == "" {
			continue
		}
		if tab.ModelSeq >= selectedSeq {
			selected, selectedSeq = tab.Model, tab.ModelSeq
		}
	}
	return selected
}

func (a *App) applyCredentialProxyModel(hostID, workspace, ref string) (credentialProxyRouteInfo, error) {
	cfg, err := config.LoadModelRuntimeSnapshot(".")
	if err != nil {
		return credentialProxyRouteInfo{}, err
	}
	return a.applyCredentialProxySnapshot(hostID, workspace, ref, cfg)
}

func (a *App) applyCredentialProxySnapshot(hostID, workspace, ref string, cfg *config.Config, generation ...string) (credentialProxyRouteInfo, error) {
	port, err := a.credentialProxyPort()
	if err != nil {
		return credentialProxyRouteInfo{}, err
	}
	a.credProxyMu.Lock()
	proxy := a.credProxy
	a.credProxyMu.Unlock()
	if proxy == nil {
		return credentialProxyRouteInfo{}, fmt.Errorf("credential proxy: not running")
	}
	// Route tokens include the canonical desktop model ref. Never mutate the
	// route held by an in-flight controller during a model switch.
	secret, err := a.credentialProxySecret()
	if err != nil {
		return credentialProxyRouteInfo{}, err
	}
	revision := cfg.ModelRuntimeFingerprint(ref)
	if len(generation) > 0 {
		revision = generation[0]
	}
	token := credentialProxyModelTokenFor(secret, hostID, workspace, ref, revision)
	up, err := proxy.resolveAndSetRoute(token, ref, func() (proxyUpstream, error) {
		up, err := resolveProxyProvider(cfg, ref)
		up.scope, up.revision = credentialProxyScope(hostID, workspace), revision
		up.host, up.workspace = hostID, workspace
		if len(generation) > 1 {
			up.offerID = generation[1]
		}
		return up, err
	})
	if err != nil {
		return credentialProxyRouteInfo{}, err
	}
	return credentialProxyRouteInfo{token: token, model: up.model, kind: up.kind, port: port, revision: revision}, nil
}

// saveProviderCredential writes only the credential store. Existing routes own
// their frozen upstream until the corresponding remote runtime is retired.
func (a *App) saveProviderCredential(apiKeyEnv, value string) (string, error) {
	apiKeyEnv = strings.TrimSpace(apiKeyEnv)
	value = strings.TrimSpace(value)
	if err := upsertDotEnv(apiKeyEnv, value); err != nil {
		return "", err
	}
	return settingsview.ProviderCredentialSourceNotice(apiKeyEnv, value), nil
}

// decisionPatternsInjectBlock returns the prefix to prepend to the model input
// for this submission, or ok=false when nothing should be injected. The pending
// flag is consumed atomically so exactly one submission per arm carries the
// block; a failed read still consumes the arm (no retry churn, no spam).
func (a *App) decisionPatternsInjectBlock(tab *WorkspaceTab) (string, bool) {
	if tab == nil || !tab.Autopilot {
		// 非 autopilot 零注入：切档分支之外该标记永不置位，此处双保险短路。
		return "", false
	}
	if !tab.DecisionPatternsPending.CompareAndSwap(true, false) {
		return "", false
	}
	cfg := config.LoadForEdit(config.UserConfigPath())
	if cfg == nil || !cfg.Agent.ExperimentalDecisionPatterns {
		return "", false
	}
	path := strings.TrimSpace(cfg.Agent.DecisionPatternFilePath)
	if path == "" {
		path = config.DefaultDecisionPatternFilePath()
	}
	if path == "" {
		return "", false
	}
	content := readDecisionPatternsContentFrom(path)
	if content == "" {
		return "", false
	}
	// tl1772 分层形态：开关开且文件能解析出至少一条索引行才走索引注入；解析
	// 不出（格式漂移/全部条目缺场景与决策段）静默回退全文形态——永不注入空块。
	if cfg.Agent.ExperimentalDecisionPatternsLayered {
		if indexLines := decisionPatternsIndexLines(content); len(indexLines) > 0 {
			return decisionPatternsLayeredBlockBody(path, indexLines), true
		}
	}
	return decisionPatternsBlockBody(content), true
}

// rearmDecisionPatternsForTab re-arms the injection after a successful
// compaction pass (修订五③：压缩后重注入，复用切换注入的同一条提交路径).
// Aborted passes (empty Summary) leave the flag alone — the old context was
// never folded, so the previously injected block is still in history.
func (a *App) rearmDecisionPatternsForTab(tabID string, e event.Event) {
	if a == nil || e.Kind != event.CompactionDone || strings.TrimSpace(e.Compaction.Summary) == "" {
		return
	}
	tab, _ := a.tabAndCtrlByID(tabID)
	if tab == nil || !tab.Autopilot {
		return
	}
	tab.DecisionPatternsPending.Store(true)
}

func (a *App) GetDesktopShellStatus() DesktopShellStatusView {
	if a == nil {
		return DesktopShellStatusView{TrayState: "unavailable", Reason: "shell_unavailable"}
	}
	a.mu.RLock()
	state := a.desktopShell.trayState
	reason := a.desktopShell.trayReason
	ready := a.TrayReady
	a.mu.RUnlock()
	if state == "" {
		state = "probing"
	}
	return DesktopShellStatusView{
		TrayState:                state,
		BackgroundCloseAvailable: backgroundCloseUsesApplicationHide(goruntime.GOOS) || ready,
		Reason:                   reason,
	}
}

func (a *App) setTrayHealth(t *desktopTray, state, reason string) {
	if a == nil {
		return
	}
	if state != "probing" && state != "ready" && state != "unavailable" {
		state = "unavailable"
		reason = "invalid_state"
	}
	ready := state == "ready"
	a.mu.Lock()
	if t != nil && a.tray != t {
		a.mu.Unlock()
		return
	}
	changed := a.desktopShell.trayState != state || a.desktopShell.trayReason != reason || a.TrayReady != ready
	a.desktopShell.trayState = state
	a.desktopShell.trayReason = reason
	a.TrayReady = ready
	ctx := a.ctx
	a.mu.Unlock()

	if ready && t != nil {
		t.markReady()
	}
	if changed {
		bucket := reason
		if ready {
			bucket = "ready"
		}
		a.recordDiagnosticMetric("desktop_tray", appstats.MetricBucket(bucket))
		if a.desktopShell.coordinator != nil && !a.shuttingDown.Load() && !a.ForceQuit.Load() {
			a.desktopShell.coordinator.trayStateChanged(ready)
		}
		a.runtimeEvents.Emit(ctx, desktopShellEvent, a.GetDesktopShellStatus())
	}
}

// detachedTurnWallClockLimit resolves the effective cap: env (seconds, test/
// debug granularity) wins, then the config key, then the default. 0 disables.
func (a *App) detachedTurnWallClockLimit() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("REASONIX_DETACHED_TURN_WALL_CLOCK_SECONDS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			if n <= 0 {
				return 0 // env<=0 = 显式关闭（逃生口）
			}
			return time.Duration(n) * time.Second
		}
	}
	if cfg, _, err := a.loadDesktopUserConfigForView(); err == nil && cfg != nil {
		switch {
		case cfg.Agent.DetachedTurnWallClockMinutes < 0:
			return 0 // 配置显式关闭
		case cfg.Agent.DetachedTurnWallClockMinutes > 0:
			return time.Duration(cfg.Agent.DetachedTurnWallClockMinutes) * time.Minute
		}
	}
	return detachedTurnWallClockDefault
}

// armDetachedTurnWallClock watches one submitted detached/background turn and
// cancels it through the existing cancel path when it exceeds the cap. Never
// touches a.Mu — the captured controller answers for itself.
func (a *App) armDetachedTurnWallClock(taskID, tabID string, ctrl control.SessionAPI) {
	limit := a.detachedTurnWallClockLimit()
	if limit <= 0 || ctrl == nil {
		return
	}
	turnID := ctrl.RuntimeStatus().TurnID
	bindDeadline := time.Now().Add(detachedTurnWallClockBindWindow)
	for turnID == "" && time.Now().Before(bindDeadline) {
		time.Sleep(50 * time.Millisecond)
		turnID = ctrl.RuntimeStatus().TurnID
	}
	procutil.GoSafe("detachedTurnWallClock:"+tabID, func() {
		timer := time.NewTimer(limit)
		defer timer.Stop()
		<-timer.C
		st := ctrl.RuntimeStatus()
		if turnID != "" && st.TurnID != turnID {
			// 绑定的回合已经结束、运行时换到了别的回合（下一轮心跳或用户
			// 回合）——不代别人按停止。
			return
		}
		if !st.Cancellable {
			return // 已结束/收尾中，无需干预
		}
		slog.Warn("desktop: detached heartbeat turn hit the wall clock; cancelling via the existing cancel path",
			"cause", "detached_turn_wall_clock_exceeded",
			"task", taskID, "tab", tabID, "turn", turnID, "limit", limit.String())
		ctrl.Cancel()
	}, a.panicSink)
}

func (a *App) RewriteDraftForTab(tabID, draft, contextTail string, contextBudgetKB int) string {
	draft = strings.TrimSpace(draft)
	if draft == "" {
		return ""
	}
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if ctrl == nil || a.tabIsReadOnly(tab) {
		return ""
	}
	return rewriteDraftViaCtrl(a.ctx, ctrl, draft, contextTail, contextBudgetKB)
}

// RewriteDraftForChannel is the tl1441 ③ channel face of 任务 1024 draft
// rewrite. A channel tab owns no session controller, but the rewrite is a pure
// auxiliary-model call (contextTail is passed in explicitly; nothing from the
// owning session leaks into the prompt), so it borrows the first live session
// controller instead of adding a second aux-model plumbing route. Same contract
// as the tab face: failure/timeout/empty silently returns "" and the frontend
// degrades to "no rewrite".
func (a *App) RewriteDraftForChannel(draft, contextTail string, contextBudgetKB int) string {
	draft = strings.TrimSpace(draft)
	if draft == "" {
		return ""
	}
	a.mu.RLock()
	ctrl := a.borrowReadyRewriteCtrlLocked()
	a.mu.RUnlock()
	if ctrl == nil {
		return ""
	}
	return rewriteDraftViaCtrl(a.ctx, ctrl, draft, contextTail, contextBudgetKB)
}

// borrowReadyRewriteCtrlLocked picks the controller to host a channel rewrite:
// the active tab first (the one the user is most likely to consider "current"),
// then any other ready, writable tab. Callers must hold a.Mu (read).
func (a *App) borrowReadyRewriteCtrlLocked() control.SessionAPI {
	if tab := a.tabs[a.activeTabID]; tab != nil && tab.Ctrl != nil && tab.Ready && !tab.ReadOnly {
		return tab.Ctrl
	}
	for _, id := range a.orderedTabIDsLocked() {
		if tab := a.tabs[id]; tab != nil && tab.Ctrl != nil && tab.Ready && !tab.ReadOnly {
			return tab.Ctrl
		}
	}
	return nil
}

// EditAndResendForTab runs the tl1544 atomic edit-resend on one tab: cancel
// the running turn if any (three-level escalation, bounded waits), treat the
// parked/guidance queues, fork the conversation at the historical turn, and
// resubmit the edited prompt. The controller API itself is ungated; the
// RUNNING-state frontend entry is the lab-switch consumer, so this bridge
// stays a thin pass-through like CommitRewindForTab.
func (a *App) EditAndResendForTab(tabID string, turn int, display, input, original string) EditAndResendView {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if a.tabIsReadOnly(tab) {
		return EditAndResendView{OK: false, Error: readOnlyChannelErr().Error()}
	}
	// Task 539: the takeover-yield window restarts runtime work on commit; a
	// fork-then-resend landing inside it would race the handoff. Same refusal
	// shape as the rewind bridge.
	if sessionYieldActiveForTab(tab) {
		return EditAndResendView{OK: false, Error: errTabYieldingToTakeover.Error()}
	}
	if ctrl == nil {
		return EditAndResendView{OK: false, Error: "no controller"}
	}
	if err := ctrl.EditAndResend(turn, display, input, original); err != nil {
		return EditAndResendView{OK: false, Error: err.Error()}
	}
	view := EditAndResendView{OK: true}
	// The fork moved the tab onto a new session file; publish the tab meta so
	// the frontend's resident-tab reconciliation sees the new path and
	// revision in the same turn (tl1518's resident-stale consumer).
	if tab != nil {
		meta := a.tabMetaAfterHeadSwitch(tab)
		view.Branch = meta.SessionPath
		view.TabID, view.Tab = meta.ID, &meta
	}
	return view
}

// ExtensionActions enumerates the handshake-declared extension UI actions of
// the runtime owning tabID (empty tabID = active tab). Unknown tabs and tabs
// without a running runtime yield an empty list rather than an error so the
// command palette can poll freely.
func (a *App) ExtensionActions(tabID string) ([]ExtensionActionView, error) {
	return extensionActionsForCtrl(a.ctrlByTabID(tabID)), nil
}

// extensionCtrlForTab resolves the driving controller for extension calls,
// erroring instead of silently no-opping (unlike the read path above, invoke
// and submit are user-initiated mutations that must surface misrouting).
func (a *App) extensionCtrlForTab(tabID string) (control.SessionAPI, error) {
	if a.tabByID(tabID) == nil {
		return nil, fmt.Errorf("no tab %q", tabID)
	}
	ctrl := a.ctrlByTabID(tabID)
	if ctrl == nil {
		return nil, fmt.Errorf("tab %q has no running runtime", tabID)
	}
	return ctrl, nil
}

// InvokeExtensionAction invokes one registered extension action by its public
// "/<plugin>:<action>" name on behalf of tabID (empty = active tab) and
// returns the extension's (already redacted) result message.
func (a *App) InvokeExtensionAction(tabID, name string, args map[string]string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", fmt.Errorf("extension action name is required")
	}
	ctrl, err := a.extensionCtrlForTab(tabID)
	if err != nil {
		return "", err
	}
	return ctrl.InvokeExtensionAction(a.bootContext(), name, args)
}

// SubmitExtensionForm delivers one extension form surface's values back to the
// owning sidecar. A dismissal rides the same path as values{"cancelled": true}
// — the structured-UI protocol has no dedicated cancel verb on the submit
// channel, so the frontend reports cancellation as an explicit value, distinct
// from an empty value set.
func (a *App) SubmitExtensionForm(tabID, pluginID, surfaceID string, values map[string]any) error {
	if strings.TrimSpace(pluginID) == "" || strings.TrimSpace(surfaceID) == "" {
		return fmt.Errorf("extension form submission requires plugin and surface ids")
	}
	ctrl, err := a.extensionCtrlForTab(tabID)
	if err != nil {
		return err
	}
	submitter, ok := ctrl.(extensionFormSubmitter)
	if !ok {
		return fmt.Errorf("extension form submission is unavailable on this runtime")
	}
	return submitter.SubmitExtensionForm(a.bootContext(), pluginID, surfaceID, values)
}

func (a *App) preferredExternalOpenerID() string {
	cfg, _, err := a.loadDesktopUserConfigForView()
	if err != nil || cfg == nil {
		return ""
	}
	return cfg.DesktopExternalOpener()
}

// ExternalOpeners returns only applications detected on the current machine.
// If a preference was copied from another OS or the app was uninstalled, the
// returned preferred id falls back without rewriting the user's config.
func (a *App) ExternalOpeners() open.ExternalOpenersView {
	specs := open.CachedPlatformExternalOpenerSpecs()
	views := open.ExternalOpenerViewsWithIcons(specs)
	selected, ok := open.ResolveExternalOpener(specs, a.preferredExternalOpenerID())
	if !ok {
		return open.ExternalOpenersView{Openers: views}
	}
	return open.ExternalOpenersView{Openers: views, Preferred: selected.View.ID}
}

// ExternalOpenersForTab adds the tab-scoped local-workspace capability used by
// the chat-header Open control. Scope is intentionally not part of the check:
// both project tabs and Global tabs can own a real local workspace directory.
func (a *App) ExternalOpenersForTab(tabID string) open.ExternalOpenersView {
	if _, err := a.externalOpenerWorkspacePathForTab(tabID); err != nil {
		return open.ExternalOpenersView{Openers: []open.ExternalOpenerView{}}
	}
	view := a.ExternalOpeners()
	view.WorkspaceOpenable = true
	return view
}

// SetPreferredExternalOpener persists an installed, platform-owned opener id.
func (a *App) SetPreferredExternalOpener(id string) error {
	specs := open.CachedPlatformExternalOpenerSpecs()
	spec, ok := open.ExternalOpenerByID(specs, id)
	if !ok {
		return fmt.Errorf("external opener %q is not available", strings.TrimSpace(id))
	}
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetDesktopExternalOpener(spec.View.ID)
	})
}

// OpenWorkspaceInExternalOpener opens the active workspace using either the
// requested installed app or the persisted/fallback selection when id is empty.
func (a *App) OpenWorkspaceInExternalOpener(id string) error {
	return a.OpenWorkspaceInExternalOpenerForTab("", id)
}

// OpenWorkspaceInExternalOpenerForTab is tab-scoped so a rapid tab switch cannot
// send the wrong project to an external application.
func (a *App) OpenWorkspaceInExternalOpenerForTab(tabID, id string) error {
	path, err := a.externalOpenerWorkspacePathForTab(tabID)
	if err != nil {
		return err
	}

	specs := open.CachedPlatformExternalOpenerSpecs()
	var spec open.ExternalOpenerSpec
	var ok bool
	if strings.TrimSpace(id) == "" {
		spec, ok = open.ResolveExternalOpener(specs, a.preferredExternalOpenerID())
	} else {
		spec, ok = open.ExternalOpenerByID(specs, id)
	}
	if !ok {
		return fmt.Errorf("external opener %q is not available", strings.TrimSpace(id))
	}
	return open.LaunchPlatformExternalOpener(spec, path, true)
}

func (a *App) externalOpenerWorkspacePathForTab(tabID string) (string, error) {
	root, _, ok := a.workspaceTargetForTab(tabID)
	if !ok {
		return "", os.ErrNotExist
	}
	// A bound tab with no root has no stable workspace to expose. Keep the legacy
	// no-tab current-directory fallback, but do not turn an incomplete tab into
	// an opener for the Desktop process's launch directory.
	if strings.TrimSpace(root) == "" {
		return "", os.ErrNotExist
	}
	path, err := workspaceBaseFromRoot(root)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("workspace is not a directory")
	}
	return path, nil
}

// OpenLocalPathInExternalOpener opens an absolute local path with one of the
// detected, platform-owned applications. It shares OpenLocalPath's safety
// checks so a markdown link cannot turn an AI-generated executable path into
// an executable launch.
func (a *App) OpenLocalPathInExternalOpener(path, id string) error {
	path, err := open.NormalizeLocalOpenPath(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !open.OpenTargetPathAllowed(path, info) {
		return fmt.Errorf("refusing to open executable target %q", path)
	}

	specs := open.CachedPlatformExternalOpenerSpecs()
	var spec open.ExternalOpenerSpec
	var ok bool
	if strings.TrimSpace(id) == "" {
		spec, ok = open.ResolveExternalOpener(specs, a.preferredExternalOpenerID())
	} else {
		spec, ok = open.ExternalOpenerByID(specs, id)
	}
	if !ok {
		return fmt.Errorf("external opener %q is not available", strings.TrimSpace(id))
	}
	return open.LaunchPlatformExternalOpener(spec, path, info.IsDir())
}

// SaveLocalPathAs copies a local file to a user-selected destination without
// changing the source. Directories are intentionally excluded: Finder's
// reveal action is the appropriate operation for them.
func (a *App) SaveLocalPathAs(path string) (string, error) {
	path, err := open.NormalizeLocalOpenPath(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("cannot save a directory as a file")
	}
	if a.ctx == nil {
		return "", nil
	}
	target, err := wailsruntime.SaveFileDialog(a.ctx, wailsruntime.SaveDialogOptions{
		Title:                "Save file as",
		DefaultDirectory:     filepath.Dir(path),
		DefaultFilename:      filepath.Base(path),
		CanCreateDirectories: true,
	})
	if err != nil || target == "" {
		return "", err
	}
	if filepath.Clean(target) == filepath.Clean(path) {
		return "", fmt.Errorf("destination is the same as the source")
	}
	if err := copyLocalPathAs(path, target); err != nil {
		return "", err
	}
	return target, nil
}

// fallbackSwitch executes task 242's model swap for the session identified
// by selfPath: it finds that session's tab and hands the swap to the existing
// SetModelForTab (build+swap under the same locks a manual switch uses). The
// path check is the guard against collateral damage — a background collab
// session hitting quota must never retarget the user's active tab. Returning
// an error is safe by construction: absorbQuotaForFallback then surfaces the
// original quota error unchanged instead of swallowing it.
func (a *App) fallbackSwitch(selfPath, target string) error {
	if a == nil || target == "" {
		return fmt.Errorf("fallback switch: empty target")
	}
	a.mu.RLock()
	ids := append([]string(nil), a.tabOrder...)
	a.mu.RUnlock()
	for _, id := range ids {
		tab := a.tabByID(id)
		if tab == nil {
			continue
		}
		if a.currentSessionPathFor(tab) == selfPath {
			return a.SetModelForTab(tab.ID, target)
		}
	}
	return fmt.Errorf("fallback switch: no tab owns session %q", selfPath)
}

// startFeedbackBackfillLoop arms the periodic 兜底扫描 (task 1016 可靠性兜底②):
// notes whose md lacks the notified marker get their notification delivered and
// the marker stamped. Runs in the background, never blocks startup.
func (a *App) startFeedbackBackfillLoop(ctx context.Context) {
	procutil.GoSafe("feedbackBackfill", func() {
		ticker := time.NewTicker(feedbackBackfillInterval)
		defer ticker.Stop()
		mail := collab.NewFeedbackMailNotifier(globalWorkspaceRoot(), a.createCollabSession)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				res, err := mail.BackfillFeedbackNotifications(ctx)
				if err != nil {
					slog.Warn("feedback: backfill pass failed", "err", err)
				} else if res.Delivered > 0 || res.Errors > 0 {
					slog.Info("feedback: backfill pass", "delivered", res.Delivered, "errors", res.Errors)
				}
			}
		}
	}, a.panicSink)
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

// forkForTabWithOptions forks the requested source tab, optionally creating an
// isolated Git worktree for the new tab so changes in the fork do not mutate the
// source workspace.
func (a *App) forkForTabWithOptions(tabID string, turn int, isolateWorkspace bool) (ForkWorktreeResultView, error) {
	sourceTab, ctrl := a.tabAndCtrlByID(tabID)
	if sourceTab == nil || ctrl == nil {
		return ForkWorktreeResultView{}, nil
	}
	if a.tabIsReadOnly(sourceTab) {
		return ForkWorktreeResultView{}, readOnlyChannelErr()
	}
	if err := a.ensureTabControllerWorkspace(sourceTab); err != nil {
		return ForkWorktreeResultView{}, err
	}
	a.mu.RLock()
	if a.tabs[sourceTab.ID] != sourceTab || sourceTab.Ctrl == nil {
		a.mu.RUnlock()
		return ForkWorktreeResultView{}, nil
	}
	ctrl = sourceTab.Ctrl
	scope := sourceTab.Scope
	srcRoot := sourceTab.WorkspaceRoot
	a.mu.RUnlock()

	result := ForkWorktreeResultView{}
	var created worktree.Result
	if isolateWorkspace {
		if scope != "project" || strings.TrimSpace(srcRoot) == "" {
			result.FallbackToShared = true
		} else {
			avail := inspectDeliveryWorktree(a.bootContext(), srcRoot)
			if !avail.Available {
				result.FallbackToShared = true
			} else if avail.SourceDirty {
				result.SourceDirty = true
				return result, nil
			} else {
				var createErr error
				created, createErr = func() (worktree.Result, error) {
					releaseAdmission, err := a.beginWorkspaceRuntimeAdmission(srcRoot)
					if err != nil {
						return worktree.Result{}, err
					}
					defer releaseAdmission()
					return createDeliveryWorktree(a.bootContext(), srcRoot, config.DeliveryWorktreeDir())
				}()
				if createErr != nil {
					return ForkWorktreeResultView{}, fmt.Errorf("create isolated fork worktree: %w", createErr)
				}
				if created.SourceDirty {
					if rollbackErr := rollbackDeliveryWorktree(a.bootContext(), created); rollbackErr != nil {
						return ForkWorktreeResultView{}, fmt.Errorf("source changed while creating isolated worktree at %s; automatic cleanup failed: %w", created.WorktreeRoot, rollbackErr)
					}
					result.SourceDirty = true
					return result, nil
				}
				result.Isolated = true
				result.Branch = created.Branch
			}
		}
	}

	if _, ok := ctrl.SessionHead(); ok && !result.Isolated {
		// A schema-2 log forks into a new head of the same log and the source
		// tab moves onto it; the previous chain stays selectable as a version.
		if _, err := ctrl.ForkNamed(turn, ""); err != nil {
			return ForkWorktreeResultView{}, err
		}
		result.Tab = a.tabMetaAfterHeadSwitch(sourceTab)
		return result, nil
	}
	newPath, err := ctrl.ForkSession(turn, "")
	if err != nil {
		return ForkWorktreeResultView{}, a.rollbackUnusedForkWorktree(created, err)
	}
	if err := copyPinnedContextState(ctrl.SessionPath(), newPath); err != nil {
		cleanupErr := removeDesktopSessionArtifacts(newPath)
		return ForkWorktreeResultView{}, a.rollbackUnusedForkWorktree(created, errors.Join(err, cleanupErr))
	}
	opened, err := a.openForkedSessionTabWithWorkspace(sourceTab, newPath, created.WorkspaceRoot)
	result.Tab = opened.tab
	if err != nil {
		if opened.workspaceReferenced {
			return result, err
		}
		return ForkWorktreeResultView{}, a.rollbackUnusedForkWorktree(created, err)
	}
	if result.Tab.ID == "" {
		if opened.workspaceReferenced {
			return result, errors.New(rewindForkAttachError)
		}
		return ForkWorktreeResultView{}, a.rollbackUnusedForkWorktree(created, errors.New(rewindForkAttachError))
	}
	return result, nil
}

func (a *App) rollbackUnusedForkWorktree(created worktree.Result, cause error) error {
	if strings.TrimSpace(created.WorktreeRoot) == "" {
		return cause
	}
	if err := rollbackDeliveryWorktree(a.bootContext(), created); err != nil {
		return errors.Join(cause, fmt.Errorf("preserve unused isolated worktree at %s after cleanup failed: %w", created.WorktreeRoot, err))
	}
	return cause
}

// openForkedSessionTab attaches an already-written fork session to a new tab.
// The source tab keeps its controller and transcript. The fork becomes active
// only while the source tab still owns focus.
func (a *App) openForkedSessionTab(sourceTab *WorkspaceTab, newPath string) (TabMeta, error) {
	opened, err := a.openForkedSessionTabWithWorkspace(sourceTab, newPath, "")
	return opened.tab, err
}

// openForkedSessionTabWithWorkspace attaches an already-written fork session to a new tab,
// optionally overriding the workspace root (e.g. for isolated Git worktrees).
func (a *App) openForkedSessionTabWithWorkspace(sourceTab *WorkspaceTab, newPath string, workspaceRootOverride string) (forkedSessionTabOpen, error) {
	if sourceTab == nil || strings.TrimSpace(newPath) == "" {
		return forkedSessionTabOpen{}, fmt.Errorf("fork tab needs a source tab and session path")
	}
	a.mu.RLock()
	if a.tabs[sourceTab.ID] != sourceTab {
		a.mu.RUnlock()
		return forkedSessionTabOpen{}, nil
	}
	scope := sourceTab.Scope
	workspaceRoot := sourceTab.WorkspaceRoot
	if strings.TrimSpace(workspaceRootOverride) != "" {
		workspaceRoot = workspaceRootOverride
	}
	// Task 186: a fork landing on one of the host's own directories is a Global
	// fork; its topic would otherwise be indexed under a project entry that the
	// next save strips.
	scope, workspaceRoot = normalizeWorkspaceScope(scope, workspaceRoot)
	sourceTitle := sourceTab.TopicTitle
	model := sourceTab.Model
	effort := cloneStringPtr(sourceTab.Effort)
	mode := currentTabMode(sourceTab)
	toolApprovalMode := currentTabToolApprovalMode(sourceTab)
	disabledMCP := cloneServerViewMap(sourceTab.DisabledMCP)
	mcpOrder := append([]string(nil), sourceTab.McpOrder...)
	a.mu.RUnlock()
	if scope == "project" {
		releaseAdmission, err := a.beginWorkspaceRuntimeAdmission(workspaceRoot)
		if err != nil {
			return forkedSessionTabOpen{}, err
		}
		defer releaseAdmission()
	}

	topicID := newTopicID()
	topicTitle := a.forkTopicTitle(sourceTitle)
	titleRoot := workspaceRoot
	if scope == "global" {
		titleRoot = ""
	}
	if err := setTopicTitle(titleRoot, topicID, topicTitle); err != nil {
		return forkedSessionTabOpen{}, err
	}
	m, _ := agent.EnsureBranchMeta(newPath)
	m.Scope = scope
	m.WorkspaceRoot = workspaceRoot
	m.TopicID = topicID
	m.TopicTitle = topicTitle
	if err := agent.SaveBranchMeta(newPath, m); err != nil {
		return forkedSessionTabOpen{}, err
	}
	invalidateTopicSessionIndexForPath(newPath)
	opened := forkedSessionTabOpen{workspaceReferenced: strings.TrimSpace(workspaceRootOverride) != ""}

	if opened.workspaceReferenced && scope == "project" {
		rememberWorkspace(workspaceRoot)
		// tl1208: 隔离 fork 的话题登记走写口收点。
		if err := registerTopic("project", workspaceRoot, topicRegisterOpts{EnsureProject: true}, topicID); err != nil {
			slog.Warn("desktop: persist isolated fork topic", "workspace", workspaceRoot, "topic", topicID, "err", err)
		}
		a.registerProjectRoot(workspaceRoot)
	}
	if hook := forkTabBeforePublishHookForTest.Load(); hook != nil {
		(*hook)()
	}

	a.mu.Lock()
	if a.tabs[sourceTab.ID] != sourceTab {
		a.mu.Unlock()
		return opened, nil
	}
	newTabID := a.newUniqueTabIDLocked()
	tab := &WorkspaceTab{
		ID:               newTabID,
		Scope:            scope,
		WorkspaceRoot:    workspaceRoot,
		TopicID:          topicID,
		TopicTitle:       topicTitle,
		TopicTitleSource: topicTitleSourceManual,
		SessionPath:      newPath,
		Model:            model,
		Effort:           effort,
		Mode:             mode,
		ToolApprovalMode: toolApprovalMode,
		DisabledMCP:      disabledMCP,
		McpOrder:         mcpOrder,
	}
	wireTabHooks(tab)
	tab.Sink = newTabSink(newTabID, a, nil)
	a.tabs[newTabID] = tab
	a.tabOrder = append(a.tabOrder, newTabID)
	activateFork := a.activeTabID == sourceTab.ID
	if activateFork {
		a.activeTabID = newTabID
	}
	a.saveTabsLocked()
	meta := a.tabMeta(tab, activateFork)
	a.mu.Unlock()

	if opened.workspaceReferenced && scope == "project" {
		if activateFork {
			saveWorkspace(workspaceRoot)
		}
	}
	a.emitProjectTreeChangedForSessionDirs(sessionDirectoryForPath(newPath))
	a.startTabControllerBuild(tab)
	opened.tab = meta
	return opened, nil
}

// attachForkedRewindTab fails closed when the durable branch cannot be attached
// to a tab. In particular, callers must not treat the source tab as the rewind
// target and accidentally resubmit the edited prompt into the parent session.
func (a *App) attachForkedRewindTab(sourceTab *WorkspaceTab, view RewindResultView) RewindResultView {
	meta, err := a.openForkedSessionTab(sourceTab, view.Branch)
	if err != nil || meta.ID == "" {
		slog.Warn("rewind: fork created but tab attach failed", "err", err)
		view.OK = false
		view.Partial = true
		view.Error = rewindForkAttachError
		return view
	}
	view.TabID = meta.ID
	view.Tab = &meta
	return view
}

// HeartbeatRotationStatus is the settings-card read binding.
func (a *App) HeartbeatRotationStatus() HeartbeatRotationStatusView {
	return heartbeat.RotationStatus()
}

// SetHeartbeatRotationEnabled flips the enabled field in
// heartbeat-rotation.json（方法体下沉 rotation_binding.go，tl2009）。
func (a *App) SetHeartbeatRotationEnabled(enabled bool) error {
	return heartbeat.SetRotationEnabled(enabled)
}

// countHeartbeatHistorySessions answers tl1305 ④'s "how many of this task's
// past conversations still sit in the session directories": main transcripts
// whose branch-meta title is "Heartbeat: <task title>", rotation successors
// included (their title appends the （轮换 …接任） mark, so the match accepts
// that boundary — but never a DIFFERENT task whose title merely starts with
// this one). Trash is excluded (it lives under .trash, not scanned here), and
// a read error counts nothing rather than guessing. This is a magnitude hint
// for a disable confirmation, not a billing figure.
func (a *App) countHeartbeatHistorySessions(taskTitle string) int {
	prefix := heartbeat.HeartbeatTitlePrefix + strings.TrimSpace(taskTitle)
	count := 0
	for _, dir := range a.knownSessionDirs() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || !sessioncollab.IsMainTranscript(entry.Name()) {
				continue
			}
			title := agent.SessionDirectoryTitle(filepath.Join(dir, entry.Name()))
			if len(title) < len(prefix) || !strings.EqualFold(title[:len(prefix)], prefix) {
				continue
			}
			rest := title[len(prefix):]
			// Boundary: exact title, the rotation-successor mark, or the
			// retired mark. "Task A" must not count "Task A v2" sessions.
			if rest == "" || strings.HasPrefix(rest, "（轮换") || strings.HasPrefix(rest, "［已退役") {
				count++
			}
		}
	}
	return count
}

// ClearGoalForHeartbeatTopic clears the goal of any open tab bound to
// topicID. Missing tabs are fine: a goal only exists while its tab is open.
func (a *App) ClearGoalForHeartbeatTopic(topicID string) {
	if strings.TrimSpace(topicID) == "" {
		return
	}
	a.mu.Lock()
	var tabIDs []string
	for _, tab := range a.runtimeTabsLocked() {
		if tab != nil && tab.TopicID == topicID {
			tabIDs = append(tabIDs, tab.ID)
		}
	}
	a.mu.Unlock()
	for _, id := range tabIDs {
		if err := a.ClearGoalForTab(id); err != nil {
			log.Printf("[heartbeat] clear goal for topic %q: %s", topicID, secrets.RedactError(err))
		}
	}
}

// pinHeartbeatToolApprovalModeForTab persists the approval tier a heartbeat
// run just asserted on the tab into the session's branch meta (tl1298). The
// in-memory tab switch alone dies with the runtime: a reopen, a detached
// re-promote, or an app restart re-derives the tab mode from the session
// meta and falls back to ask, re-arming the first-turn approval panel this
// run just avoided. Missing tabs and ask-tier requests are no-ops (ask is
// the absent key — persistedToolApprovalMode maps it to ""), so this never
// stores more than the tab already ran with.
func (a *App) pinHeartbeatToolApprovalModeForTab(tabID, mode string) {
	mode = persistedToolApprovalMode(mode)
	if mode == "" {
		return
	}
	a.mu.RLock()
	var sessionPath string
	if tab := a.tabs[tabID]; tab != nil {
		sessionPath = tabCurrentSessionPath(tab)
	}
	a.mu.RUnlock()
	if strings.TrimSpace(sessionPath) == "" {
		return
	}
	if err := pinSessionToolApprovalMode(sessionPath, mode); err != nil {
		log.Printf("[heartbeat] persist approval mode %q for tab %s: %s", mode, tabID, secrets.RedactError(err))
	}
}

// ── Wails bindings on App ───────────────────────────────────────────────────
// HeartbeatListTasks returns all heartbeat tasks.
func (a *App) HeartbeatListTasks() []HeartbeatTask {
	if a.heartbeat == nil {
		return []HeartbeatTask{}
	}
	return a.heartbeat.ListTasks()
}

// HeartbeatReloadTasks reloads tasks from disk and returns them.
func (a *App) HeartbeatReloadTasks() []HeartbeatTask {
	if a.heartbeat == nil {
		return []HeartbeatTask{}
	}
	return a.heartbeat.ReloadTasks()
}

// HeartbeatReloadConfig returns tasks with the CAS token used by current UIs.
func (a *App) HeartbeatReloadConfig() HeartbeatConfigView {
	if a.heartbeat == nil {
		return HeartbeatConfigView{Tasks: []HeartbeatTask{}}
	}
	return a.heartbeat.ReloadConfig()
}

// HeartbeatSaveTasks replaces the full task list and persists it.
func (a *App) HeartbeatSaveTasks(tasks []HeartbeatTask) error {
	if a.heartbeat == nil {
		return nil
	}
	return a.heartbeat.ReplaceTasks(tasks)
}

// HeartbeatSaveConfig replaces tasks only when the frontend's revision and
// ETag still match the exact file it loaded.
func (a *App) HeartbeatSaveConfig(update HeartbeatConfigUpdate) (HeartbeatConfigView, error) {
	if a.heartbeat == nil {
		return HeartbeatConfigView{Tasks: []HeartbeatTask{}}, nil
	}
	return a.heartbeat.ReplaceConfig(update)
}

// HeartbeatTriggerNow immediately executes the task with the given ID.
func (a *App) HeartbeatTriggerNow(id string) {
	if a.heartbeat == nil {
		return
	}
	a.heartbeat.TriggerNow(id)
}

// HeartbeatGenerateID returns a random id for new tasks.
func (a *App) HeartbeatGenerateID() string {
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 12)
	for i := range b {
		b[i] = chars[rand.Intn(len(chars))]
	}
	return string(b)
}

// HomePointerStatus assembles the lab card state. Read-only: safe without the
// experiment switch (the frontend hides the card anyway).
func (a *App) HomePointerStatus() HomePointerStatusView {
	enabled := false
	if cfg, _, err := a.loadDesktopUserConfigForView(); err == nil && cfg != nil {
		enabled = cfg.Desktop.ExperimentalHomePointer
	}
	view := HomePointerStatusView{
		ExperimentalEnabled: enabled,
		PointerPath:         config.DefaultHomePointerPath(),
		ActiveHome:          config.ReasonixHomeDir(),
		DefaultHome:         config.OsDefaultHomeDir(),
		MigrationLockActive: homemigrate.MigrationInProgress(),
	}
	pointer, err := config.ReadHomePointerFile(config.DefaultHomePointerPath())
	switch {
	case err != nil:
		view.PointerError = err.Error()
	case pointer != nil:
		view.PointerActive = !strings.EqualFold(view.ActiveHome, view.DefaultHome)
	}
	return view
}

// HomeMigrationPreview validates a target directory and returns the risk
// list. No locks taken, no writes — safe to call freely from the wizard.
func (a *App) HomeMigrationPreview(target string) HomeMigrationPreviewView {
	view := HomeMigrationPreviewView{
		Source: config.ReasonixHomeDir(),
		Risks:  homemigrate.AllRisks(),
	}
	warnings, err := homemigrate.ValidatePlan(view.Source, target)
	if err != nil {
		view.Error = err.Error()
		return view
	}
	view.Valid = true
	view.Target = target
	view.Warnings = warnings
	return view
}

// HomeMigrationExecute runs the transactional migration. Gates:
// experimental switch on (write path), every risk acknowledged, migration
// mutex free. Any failure leaves the pointer untouched (rollback).
func (a *App) HomeMigrationExecute(target string, acknowledged []string) (HomeMigrationResultView, error) {
	if err := a.requireHomePointerExperiment("migrate the data home"); err != nil {
		return HomeMigrationResultView{}, err
	}
	source := config.ReasonixHomeDir()
	exec := homemigrate.NewExecutor()
	phase, detail := exec.Execute(homemigrate.Plan{Source: source, Target: target}, acknowledged, nil)
	result := HomeMigrationResultView{
		Success: phase == homemigrate.PhaseDone,
		Phase:   string(phase),
		Detail:  detail,
	}
	if !result.Success {
		// The transaction aborted by design (pointer untouched). Surface the
		// reason as data; a Go error would render as a generic binding error.
		return result, nil
	}
	return result, nil
}

// HomeMigrationResetToDefault removes the pointer file (data is never copied
// back). Same switch gate as Execute.
func (a *App) HomeMigrationResetToDefault() error {
	if err := a.requireHomePointerExperiment("reset the data home pointer"); err != nil {
		return err
	}
	return homemigrate.NewExecutor().ResetToDefault()
}

func (a *App) requireHomePointerExperiment(action string) error {
	cfg, _, err := a.loadDesktopUserConfigForView()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if cfg == nil || !cfg.Desktop.ExperimentalHomePointer {
		return fmt.Errorf("%s requires the 实验室 switch experimental_home_pointer (task 846); it is currently off", action)
	}
	if homemigrate.MigrationInProgress() {
		return errors.New("another home migration is already in progress (risk: concurrent instance)")
	}
	return nil
}

func (a *App) HooksSettings(scope string) HooksSettingsView {
	s, path, root := normalizeHooksScope(scope, a.activeHookProjectRoot())
	view := HooksSettingsView{
		Scope:       s,
		Path:        path,
		ProjectRoot: root,
		// Retained for older Wails clients. Both scopes are enabled by default.
		Trusted: true,
		Hooks:   []HookConfigView{},
		Events:  hookEventNames(),
	}
	settings, err := readHooksSettingsFile(path)
	if err != nil || settings.Hooks == nil {
		return view
	}
	for _, event := range hook.Events {
		for _, cfg := range settings.Hooks[event] {
			if strings.TrimSpace(cfg.Command) == "" {
				continue
			}
			view.Hooks = append(view.Hooks, hookConfigView(event, cfg))
		}
	}
	return view
}

func (a *App) SaveHooksSettings(scope string, hooks []HookConfigView) error {
	return a.SaveHooksSettingsForRoot(scope, a.activeHookProjectRoot(), hooks)
}

func (a *App) SaveHooksSettingsForRoot(scope, projectRoot string, hooks []HookConfigView) error {
	s, path, _ := normalizeHooksScope(scope, projectRoot)
	settings := hook.Settings{Hooks: map[hook.Event][]hook.HookConfig{}}
	for _, h := range hooks {
		event := hook.Event(strings.TrimSpace(h.Event))
		if !validHookEvent(event) {
			return fmt.Errorf("unknown hook event %q", h.Event)
		}
		cmd := strings.TrimSpace(h.Command)
		if cmd == "" {
			continue
		}
		cmd = hook.NormalizeCommand(cmd)
		settings.Hooks[event] = append(settings.Hooks[event], hook.HookConfig{
			Match:       strings.TrimSpace(h.Match),
			Command:     cmd,
			Description: strings.TrimSpace(h.Description),
			Timeout:     h.Timeout,
			Cwd:         strings.TrimSpace(h.Cwd),
		})
	}
	if s == string(hook.ScopeProject) && strings.TrimSpace(path) == "" {
		return fmt.Errorf("no active project workspace")
	}
	return writeHooksSettingsFile(path, settings)
}

func (a *App) TrustProjectHooks() error {
	// Retained for older generated Wails clients. Project hooks are enabled by
	// default, so there is no trust state to mutate.
	return nil
}

func (a *App) TrustProjectHooksForRoot(root string) error {
	// Retained for older generated Wails clients. Project hooks are enabled by
	// default, so there is no trust state to mutate.
	return nil
}

func (a *App) activeHookProjectRoot() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if tab := a.activeTabLocked(); tab != nil && tab.Scope == "project" {
		return strings.TrimSpace(tab.WorkspaceRoot)
	}
	return ""
}

// JobOutputForTab reads one background job's recent output without relying on
// whatever tab happens to be active when the asynchronous frontend call
// completes (same tab-routing contract as CancelJobForTab). Read-only and
// non-consuming: bash_output's incremental cursor is untouched.
func (a *App) JobOutputForTab(tabID, jobID string) (JobOutputView, error) {
	jobID = strings.TrimSpace(jobID)
	if jobID == "" {
		return JobOutputView{}, fmt.Errorf("job id is required")
	}
	if tabID != "" && a.registry.IsTab(tabID) {
		return JobOutputView{}, fmt.Errorf("background job output is unavailable for remote tabs")
	}
	ctrl := a.ctrlForRuntimeTabID(tabID)
	if ctrl == nil {
		return JobOutputView{Found: false}, nil
	}
	reader, ok := ctrl.(interface {
		JobOutput(string) (string, string, bool)
	})
	if !ok {
		return JobOutputView{}, fmt.Errorf("background job output is unavailable")
	}
	text, status, found := reader.JobOutput(jobID)
	return JobOutputView{Text: text, Status: status, Found: found}, nil
}

// LabBulkPlan 返回范围×行为的批量计划（纯读，不写配置）——前端弹窗在
// 用户切换范围/行为时调用，用目标数与护栏输出驱动确认前的警示。
func (a *App) LabBulkPlan(scope string, on bool) (LabBulkPlanView, error) {
	parsed, err := config.ParseLabBulkScope(scope)
	if err != nil {
		return LabBulkPlanView{}, err
	}
	cfg, err := config.Load()
	if err != nil || cfg == nil {
		cfg = config.Default()
	}
	plan := config.PlanLabBulk(parsed, on, config.LabStableFeatureIDs(), cfg.LabDeveloperModeOn())
	return labBulkPlanView(plan, nil, false), nil
}

// LabBulkApply 执行批量写：单次 applyConfigOnly 事务（一次读改写，非逐项
// 落盘）；成功后返回计划 + 已写清单，前端随即展示重启两选项。
func (a *App) LabBulkApply(scope string, on bool) (LabBulkPlanView, error) {
	parsed, err := config.ParseLabBulkScope(scope)
	if err != nil {
		return LabBulkPlanView{}, err
	}
	var plan config.LabBulkPlan
	var applied []string
	if err := a.applyConfigOnly(func(c *config.Config) error {
		var err error
		plan, applied, err = c.ApplyLabBulk(parsed, on)
		return err
	}); err != nil {
		return LabBulkPlanView{}, err
	}
	return labBulkPlanView(plan, applied, true), nil
}

// ResolveMarkdownImageForTab applies a tag-specific policy that is deliberately
// stricter than ordinary Markdown links.
func (a *App) ResolveMarkdownImageForTab(tabID, source string) MarkdownImageView {
	source = strings.TrimSpace(source)
	if source == "" {
		return MarkdownImageView{ErrorCode: "invalid-source"}
	}
	if strings.HasPrefix(source, "//") {
		source = "https:" + source
	}
	if strings.HasPrefix(strings.ToLower(source), "http://") || strings.HasPrefix(strings.ToLower(source), "https://") {
		remote, err := validateRemoteMarkdownImageURL(source)
		if err != nil {
			return MarkdownImageView{OpenHref: source, ErrorCode: "blocked-remote"}
		}
		name := filepath.Base(strings.TrimSpace(mustURLPath(remote)))
		if name == "." || name == string(filepath.Separator) {
			name = "image"
		}
		return MarkdownImageView{
			URL:      desktopremote.RemoteMarkdownImagePath + "?url=" + url.QueryEscape(remote),
			Filename: name,
			OpenHref: remote,
		}
	}
	if strings.HasPrefix(strings.ToLower(source), "data:") {
		return resolveMarkdownDataImage(source)
	}

	path, err := a.authorizedMarkdownImagePath(tabID, source)
	if err != nil {
		code := "invalid-path"
		if errors.Is(err, os.ErrPermission) {
			code = "forbidden"
		} else if errors.Is(err, os.ErrNotExist) {
			code = "not-found"
		}
		return MarkdownImageView{ErrorCode: code}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return MarkdownImageView{ErrorCode: "not-found"}
	}
	openHref := localFileHref(path)
	if info.Mode()&os.ModeSymlink != 0 {
		return MarkdownImageView{OpenHref: openHref, ErrorCode: "forbidden"}
	}
	if info.IsDir() || !info.Mode().IsRegular() {
		return MarkdownImageView{OpenHref: openHref, ErrorCode: "not-a-file"}
	}
	kind, mimeType := previewMediaKind(path)
	if kind != "image" {
		return MarkdownImageView{Filename: info.Name(), Size: info.Size(), OpenHref: openHref, ErrorCode: "unsupported-type"}
	}
	f, err := os.Open(path)
	if err != nil {
		return MarkdownImageView{Filename: info.Name(), OpenHref: openHref, ErrorCode: "not-found"}
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return MarkdownImageView{Filename: info.Name(), OpenHref: openHref, ErrorCode: "invalid-path"}
	}
	if err := desktopremote.ValidateOpenMarkdownImageFile(f, mimeType, opened.Size()); err != nil {
		code := "invalid-image"
		if errors.Is(err, desktopremote.ErrMarkdownImageTooLarge) {
			code = "too-large"
		}
		return MarkdownImageView{Filename: info.Name(), Size: opened.Size(), OpenHref: openHref, ErrorCode: code}
	}
	token := a.ensureMediaTokenStore().createMarkdownImage(path, info.Name(), mimeType, opened)
	return MarkdownImageView{
		URL:      "/__reasonix_workspace_media/" + token + "/" + url.PathEscape(info.Name()),
		Filename: info.Name(),
		Mime:     mimeType,
		Size:     opened.Size(),
		OpenHref: openHref,
	}
}

func (a *App) authorizedMarkdownImagePath(tabID, source string) (string, error) {
	root, ctrl, ok := a.workspaceTargetForTab(tabID)
	if !ok {
		return "", os.ErrNotExist
	}
	if browser := externalFolderRefBrowserFromController(ctrl); browser != nil {
		if external, _, found := browser.ExternalFolderRefLocalPath(source); found {
			return filepath.Clean(external), nil
		}
	}

	pathSource, err := markdownFileSourcePath(source)
	if err != nil {
		return "", err
	}
	if filepath.IsAbs(pathSource) {
		if authorizer, ok := ctrl.(interface {
			AuthorizedExternalFolderLocalPath(string) (string, bool)
		}); ok {
			if external, allowed := authorizer.AuthorizedExternalFolderLocalPath(pathSource); allowed {
				return external, nil
			}
		}
	}
	base, err := workspaceBaseFromRoot(root)
	if err != nil {
		return "", err
	}
	candidate, inside, err := workspacePathForBase(base, pathSource)
	if err != nil || !inside {
		return "", os.ErrPermission
	}
	return canonicalPathWithin(base, candidate)
}

func (a *App) recordSettingsMetricsSnapshot(c *config.Config) {
	if version == "dev" || c == nil {
		return
	}
	m := a.metrics.Load()
	if m == nil {
		return
	}
	m.ObserveSettingsSnapshot(c)
	m.Persist()
}

// recordDiagnosticMetric persists one bounded operational signal even when the
// native event arrives before Wails OnStartup installs the session aggregator.
func (a *App) recordDiagnosticMetric(signal, bucket string) {
	a.recordDiagnosticMetricCount(signal, bucket, 1)
}

func (a *App) recordDiagnosticMetricCount(signal, bucket string, count int) {
	if count <= 0 {
		return
	}
	if version == "dev" {
		return
	}
	m := a.metrics.Load()
	if m == nil {
		cfg, err := config.Load()
		if err != nil || !cfg.DesktopMetrics() {
			return
		}
		m = appstats.NewAggregator(config.MemoryUserDir(), version)
	}
	m.Add(signal, appstats.MetricBucket(bucket), count)
	m.Persist()
}

// flushMetrics drains the pending file from prior sessions and POSTs it, then
// clears it on success or folds it back to retry next launch. Runs at launch
// (mirroring the ping) so the current session's counts ship next time.
func (a *App) flushMetrics() {
	if version == "dev" {
		return
	}
	cfg, err := config.Load()
	if err != nil || !cfg.DesktopMetrics() {
		return
	}
	path := filepath.Join(config.MemoryUserDir(), appstats.PendingFile)
	temp := path + ".sending"
	appstats.PendingMu.Lock()
	if os.Rename(path, temp) != nil {
		appstats.PendingMu.Unlock()
		return // nothing pending
	}
	appstats.PendingMu.Unlock()
	flat := appstats.Flatten(appstats.ReadCounters(temp))
	device := devinfo.CollectDeviceInfo()
	runtimeContext := webRuntimeContextForTelemetry(500 * time.Millisecond)
	payload := appstats.Payload{
		Version: version, OS: runtime.GOOS, Arch: runtime.GOARCH, Channel: channel,
		OSBuild: device.OSBuild, OSRevision: device.OSRevision,
		DistroID: device.DistroID, DistroVersion: device.DistroVersion,
		KernelVersion: device.KernelVersion, SessionType: device.SessionType,
		RuntimeEngine: runtimeContext.Engine, RuntimeVersion: runtimeContext.RuntimeVersion,
		GPUMode: runtimeContext.GPUMode, Counters: flat,
	}
	if id, err := installID(); err == nil {
		payload.InstallID = id
	}
	if len(flat) == 0 || a.postMetrics(payload) {
		_ = os.Remove(temp)
		return
	}
	appstats.PendingMu.Lock()
	pending := appstats.ReadCounters(path)
	pending.Merge(appstats.ReadCounters(temp))
	appstats.WriteCounters(path, pending)
	appstats.PendingMu.Unlock()
	_ = os.Remove(temp)
}

func (a *App) postMetrics(p appstats.Payload) bool {
	body, err := json.Marshal(p)
	if err != nil {
		return false
	}
	c, err := httpClient()
	if err != nil {
		return false
	}
	c.Timeout = appstats.PostTimeout
	req, err := http.NewRequestWithContext(a.bootContext(), http.MethodPost, appstats.Endpoint, bytes.NewReader(body))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode < 300
}

// mimoTtsEndpoint resolves the live endpoint for the speak path: fresh config
// read with credentials, fresh credential resolution — a flipped switch, a
// rotated key, or an edited connection are all seen on the next click.
func (a *App) mimoTtsEndpoint() (string, string, bool) {
	endpoint, keyEnv, _, ok := a.mimoTtsTransport()
	return endpoint, keyEnv, ok
}

// mimoTtsTransport resolves endpoint + credential slot + proxy spec from ONE
// config load. ok=false when the config is unreadable or no provider
// qualifies (see mimoTtsEndpointFromProviders).
func (a *App) mimoTtsTransport() (string, string, netclient.ProxySpec, bool) {
	cfg, _, err := a.loadDesktopUserConfigForViewWithCredentials()
	if err != nil || cfg == nil {
		return "", "", netclient.ProxySpec{}, false
	}
	endpoint, keyEnv, ok := mimoTtsEndpointFromProviders(cfg.Providers, config.RefreshProviderCredential)
	if !ok {
		return "", "", netclient.ProxySpec{}, false
	}
	return endpoint, keyEnv, cfg.NetworkProxySpec(), true
}

// MimoTtsStatus reports whether the MiMo TTS transport is currently usable.
// The settings lab card calls this for its 「未检测到 key」 hint; the speak
// path does NOT pre-flight it (the synthesize call is the authoritative
// check — status and speak race the same config window anyway).
func (a *App) MimoTtsStatus() MimoTtsStatusView {
	endpoint, keyEnv, _, ok := a.mimoTtsTransport()
	return MimoTtsStatusView{Available: ok, Endpoint: endpoint, KeyEnv: keyEnv}
}

// MimoTtsSynthesize synthesizes `text` through the MiMo TTS chat/completions
// transport and returns the raw wav bytes base64-encoded (24kHz mono wav per
// the 2026-11-11 probe). Errors are typed and key-free; every error maps to
// the same frontend behaviour: degrade to system TTS with a visible notice.
func (a *App) MimoTtsSynthesize(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", errors.New("mimo tts: empty text")
	}
	endpoint, keyEnv, proxySpec, ok := a.mimoTtsTransport()
	if !ok {
		return "", errors.New("mimo tts: no MiMo provider credential in config")
	}
	key, found := config.RefreshProviderCredential(keyEnv)
	if !found || strings.TrimSpace(key) == "" {
		return "", errors.New("mimo tts: credential missing at synthesis time")
	}

	// The TTS shape (file comment): assistant message carries the text; the
	// audio object asks for wav. No voice parameter — server default voice
	// (documented non-goal for this pass).
	payload, err := json.Marshal(map[string]any{
		"model": mimoTtsModel,
		"messages": []map[string]string{
			{"role": "assistant", "content": text},
		},
		"audio": map[string]string{"format": "wav"},
	})
	if err != nil {
		return "", fmt.Errorf("mimo tts: request encode failed: %w", err)
	}

	// Proxy policy = the app-wide spec (same single load as detection). The
	// mimo presets ship no_proxy, so their hosts ride DirectHosts and stay
	// direct (domestic endpoint vs a GFW-circumvention auto proxy, #3635).
	client, clientErr := netclient.NewHTTPClient(proxySpec, netclient.TransportOptions{
		DialTimeout:           10 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: mimoTtsRequestTimeout,
	})
	if clientErr != nil {
		return "", fmt.Errorf("mimo tts: http client build failed: %w", clientErr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), mimoTtsRequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/chat/completions", strings.NewReader(string(payload)))
	if err != nil {
		return "", fmt.Errorf("mimo tts: request build failed: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	// Bearer is the probed-working auth (api-key header also accepted).
	req.Header.Set("Authorization", "Bearer "+key)

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("mimo tts: request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("mimo tts: http %d", resp.StatusCode)
	}

	var body struct {
		Choices []struct {
			Message struct {
				Audio struct {
					Data string `json:"data"`
				} `json:"audio"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", fmt.Errorf("mimo tts: response decode failed: %w", err)
	}
	if len(body.Choices) == 0 || body.Choices[0].Message.Audio.Data == "" {
		return "", errors.New("mimo tts: response carries no audio data")
	}
	// Validate before handing to the frontend: a malformed payload should
	// degrade at the transport boundary, not surface as a broken <audio>.
	if _, err := base64.StdEncoding.DecodeString(body.Choices[0].Message.Audio.Data); err != nil {
		return "", fmt.Errorf("mimo tts: audio payload is not valid base64: %w", err)
	}
	return body.Choices[0].Message.Audio.Data, nil
}

// RegisterNavigationIntent publishes the latest frontend navigation intent.
// CloseMergedWorktreeTab checks the exact token at its removal linearization
// point, so an older async merge lifecycle cannot close a newly selected tab.
func (a *App) RegisterNavigationIntent(token string) error {
	token = strings.TrimSpace(token)
	if token == "" || len(token) > 160 {
		return fmt.Errorf("navigation intent token is invalid")
	}
	for _, char := range token {
		if char < 0x21 || char > 0x7e {
			return fmt.Errorf("navigation intent token is invalid")
		}
	}
	a.navigationIntent.Mu.Lock()
	a.navigationIntent.Token = token
	a.navigationIntent.Mu.Unlock()
	return nil
}

func (a *App) requireNavigationIntent(token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return fmt.Errorf("navigation intent token is required; resources were preserved")
	}
	a.navigationIntent.Mu.Lock()
	current := a.navigationIntent.Token
	a.navigationIntent.Mu.Unlock()
	if current != token {
		return fmt.Errorf("navigation changed before worktree close; resources were preserved")
	}
	return nil
}

// AddOfficialProviderAccess adds one curated desktop provider template to the
// Settings > Model > Access list. The runtime default providers still exist
// independently; this only records the user's explicit access setup.
func (a *App) AddOfficialProviderAccess(kind, key string) (string, error) {
	return a.applyModelConfigChangeWithWarning("provider access", func(c *config.Config) error { return addOfficialProviderAccessConfig(c, kind, key) })
}

// open_local_path.go 是 OpenLocalPath 绑定面壳（tl1942 批次A）。路径安全门
// 在 internal/localopen（任务 944），打开编排已下沉 internal/desktop/open。
func (a *App) OpenLocalPath(path string) error {
	return open.OpenLocalPath(path)
}

// ListOutputStyles returns every loadable style via outputstyle.ListReport —
// integration only, no second loader — plus the persisted active value and the
// files that failed to load.
func (a *App) ListOutputStyles() (OutputStyleListView, error) {
	cfg, _, err := a.loadDesktopUserConfigForView()
	if err != nil {
		return OutputStyleListView{}, err
	}
	dirs := outputstyle.Dirs()
	styles, loadIssues := outputstyle.ListReport(dirs)
	active := strings.TrimSpace(cfg.Agent.OutputStyle)
	view := OutputStyleListView{
		Active:  active,
		Options: make([]OutputStyleOption, 0, len(styles)),
		Issues:  make([]OutputStyleIssue, 0, len(loadIssues)),
		Dirs:    dirs,
	}
	for _, st := range styles {
		// "default" is the no-style sentinel: Resolve() always refuses it, so
		// a file with that name could never be applied. Skip it instead of
		// offering a choice that cannot stick; the selector carries its own
		// synthetic "no style" entry.
		if strings.EqualFold(st.Name, "default") {
			continue
		}
		view.Options = append(view.Options, OutputStyleOption{
			Name:        st.Name,
			Description: st.Description,
			Builtin:     st.Builtin,
			KeepCoding:  st.KeepCoding,
			Path:        st.Path,
			Active:      active != "" && strings.EqualFold(st.Name, active),
		})
	}
	for _, is := range loadIssues {
		view.Issues = append(view.Issues, OutputStyleIssue{Path: is.Path, Name: is.Name, Reason: is.Reason})
	}
	return view, nil
}

// GetOutputStylesDir returns the user-level output-styles directory for the
// style panel's "open directory" action (task 770): the highest-priority home
// convention dir that already exists on disk, else the home
// .reasonix/output-styles created on demand — so the reveal always lands on a
// real folder the loader actually reads, even before the first custom .md
// exists (GetFeedbackInboxPath pattern: create when missing). Project-relative
// convention dirs are deliberately not candidates: they resolve against the
// process working directory, which is no stable home for user styles.
func (a *App) GetOutputStylesDir() (string, error) {
	dirs := outputstyle.Dirs()
	// Home entries are the absolute prefix of Dirs(); walk that prefix in
	// reverse so the highest-priority home dir (.reasonix) wins when several
	// exist, matching the loader's later-wins order. Relative project dirs
	// are skipped, not a break: reverse iteration reaches them first.
	for i := len(dirs) - 1; i >= 0; i-- {
		if !filepath.IsAbs(dirs[i]) {
			continue // project-relative dir: not a candidate
		}
		if info, err := os.Stat(dirs[i]); err == nil && info.IsDir() {
			return dirs[i], nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	fallback := filepath.Join(home, ".reasonix", "output-styles")
	if err := os.MkdirAll(fallback, 0o755); err != nil {
		return "", err
	}
	return fallback, nil
}

// SetOutputStyle persists the chosen style into [agent] output_style, then
// refreshes the ACTIVE tab's runtime so the new style takes effect in the
// current session (task 385b; 385a shipped the persistence half). The refresh
// goes through rebuildSetting — the same runtimeRebuildMu build+swap
// orchestration the model/effort switches use — so it is failure-atomic: a
// failed build leaves the old controller and its old-style system prompt
// running untouched, and the error is surfaced to the caller.
//
// Order is persist-first, never rebuild-first: a streaming turn must not lose
// the switch. When the active tab is mid-turn (rebuildBusyError) or another
// process holds the session lease, the choice is already on disk and the
// deferred-rebuild loop replays the refresh once the tab goes idle, announcing
// it with the usual "output style applied: session refreshed ..." notice — a
// streaming turn is never killed. Other tabs are never touched: only the
// active tab rebuilds, and every other runtime keeps the style it booted with
// (its own refresh comes from its next rebuild or next session).
//
// The returned string is a non-empty warning when the save landed but the
// refresh is deferred or unavailable; the settings banner renders it.
func (a *App) SetOutputStyle(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name != "" && !strings.EqualFold(name, "default") {
		if _, ok := outputstyle.Resolve(name, outputstyle.Dirs()); !ok {
			return "", fmt.Errorf("output style %q was not found in %s",
				name, strings.Join(outputstyle.Dirs(), ", "))
		}
	}
	if err := a.applyConfigOnly(func(c *config.Config) error {
		return c.SetOutputStyle(name)
	}); err != nil {
		return "", err
	}
	if a.ctx != nil && a.activeTab() == nil {
		// Frontend attached but no session yet: the save is the whole job —
		// the next session builds with the new style (same soft-warning shape
		// SetOptimisticWrite uses for its restart-only case).
		return "output style saved — it takes effect on the next session", nil
	}
	if err := a.rebuildSetting("output style"); err != nil {
		if warning, ok := a.deferredRebuildWarning("output style", err); ok {
			return warning, nil // foreign lease: saved + scheduled for replay
		}
		var busy *rebuildBusyError
		if errors.As(err, &busy) {
			if tab := a.activeTab(); tab != nil {
				// Streaming turn: never kill it. The retry loop keeps waiting
				// while controllerHasActiveRuntimeWork is set, then replays
				// this rebuild with the already-persisted value.
				a.scheduleDeferredRebuild(tab.ID, "output style")
				return "output style saved; it will apply when the current turn finishes", nil
			}
		}
		// Real build failure: atomic — the old runtime is still live with the
		// old style — so report it instead of pretending the switch happened.
		return "", err
	}
	return "", nil
}

// SetExperimentalOutputStyleUI toggles the lab's 回答风格 section (task 385a).
// It gates the UI surface only — prompt injection keeps reading [agent]
// output_style regardless, so a hand-written toml entry still applies with
// the switch off.
func (a *App) SetExperimentalOutputStyleUI(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetExperimentalOutputStyleUI(enabled)
	})
}

// PendingDecisionCardsForTab returns the tab session's pending decision cards.
// An empty list is the normal off-switch / nothing-pending answer.
func (a *App) PendingDecisionCardsForTab(tabID string) ([]PendingCardView, error) {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if ctrl == nil {
		return []PendingCardView{}, a.workspaceNotReadyErr(tab)
	}
	cards := ctrl.PendingDecisionCards()
	views := make([]PendingCardView, 0, len(cards))
	for _, c := range cards {
		views = append(views, pendingCardView(c))
	}
	return views, nil
}

// WithdrawPendingCardForTab resolves one pending card as withdrawn: the
// underlying prompt answers deny (approval) or dismiss (ask) through the
// ordinary resolution paths, and the durable card records the withdrawal.
func (a *App) WithdrawPendingCardForTab(tabID, promptID string) error {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if ctrl == nil {
		return a.workspaceNotReadyErr(tab)
	}
	if err := ctrl.WithdrawPendingCard(promptID); err != nil {
		return fmt.Errorf("withdraw pending card %s: %w", promptID, err)
	}
	return nil
}

// PerfTimeSeries serves the monitoring panel's WS chart (task 338). windowMinutes
// is clamped to (0, 48h]; 0 or a bogus value falls back to the last hour.
func (a *App) PerfTimeSeries(windowMinutes int) PerfTimeSeriesView {
	if windowMinutes <= 0 || windowMinutes > 48*60 {
		windowMinutes = 60
	}
	view := PerfTimeSeriesView{Points: []PerfPoint{}, IntervalSeconds: 5}
	if cfg, err := config.Load(); err == nil && cfg != nil {
		view.Enabled = cfg.Agent.ExperimentalPerfMonitor
		if cfg.Agent.PerfMonitorIntervalSeconds > 0 {
			view.IntervalSeconds = cfg.Agent.PerfMonitorIntervalSeconds
		}
	}
	samples, err := readPerfSamples(perfMonitorDir(), time.Duration(windowMinutes)*time.Minute, time.Now())
	if err != nil {
		return view
	}
	for _, sample := range samples {
		view.Points = append(view.Points, PerfPoint{
			TS:           sample.TS,
			WorkingSetMB: sample.WorkingSetMB,
			HeapInuseMB:  sample.HeapInuseMB,
			Goroutines:   sample.Goroutines,
			Handles:      sample.Handles,
			CPUPercent:   sample.CPUPercent,
			EventsMB:     sample.EventsMB,
		})
	}
	view.Available = len(view.Points) > 0
	return view
}

// SampleHeapBreakdown samples the live heap (same write as the old heap
// button — the pprof file remains on disk for export) and returns the
// category split for the pie chart (task 338).
func (a *App) SampleHeapBreakdown() (HeapBreakdownView, error) {
	view := HeapBreakdownView{Categories: []HeapCategory{}}
	helper := &perfMonitor{dir: perfMonitorDir()}
	path := helper.writeHeapProfile(time.Now())
	if path == "" {
		return view, fmt.Errorf("heap profile could not be written under %s", perfMonitorDir())
	}
	view.Path = path
	if info, err := os.Stat(path); err == nil {
		view.SampledAt = info.ModTime().UTC().Format(time.RFC3339)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return view, fmt.Errorf("read heap profile: %w", err)
	}
	parsed, err := profile.ParseData(data)
	if err != nil {
		return view, fmt.Errorf("parse heap profile: %w", err)
	}
	categories, total := aggregateHeapProfile(parsed)
	view.Categories = categories
	view.TotalBytes = total
	return view, nil
}

func (a *App) mutatePinnedFiles(tabID, relPath string, pin bool) (PinnedFileInfo, string, error) {
	unlockRuntime := a.lockRuntimeMutation("pinned context")
	defer unlockRuntime()
	tab := a.tabByID(tabID)
	if tab == nil {
		return PinnedFileInfo{}, "", errors.New("tab not found")
	}
	tab.TurnStartMu.Lock()
	defer tab.TurnStartMu.Unlock()

	a.mu.RLock()
	if a.tabs[tab.ID] != tab || tab.Removed {
		a.mu.RUnlock()
		return PinnedFileInfo{}, "", errors.New("tab changed while updating pinned context")
	}
	root := tab.WorkspaceRoot
	ctrl := tab.Ctrl
	a.mu.RUnlock()
	if ctrl == nil {
		return PinnedFileInfo{}, "", a.workspaceNotReadyErr(tab)
	}
	if ctrl.RuntimeStatus().Running {
		return PinnedFileInfo{}, "", control.ErrTurnRunning
	}
	sessionPath := ctrl.SessionPath()
	state, err := loadPinnedContextState(sessionPath)
	if err != nil {
		return PinnedFileInfo{}, "", err
	}
	clean, err := normalizePinnedRelPath(relPath)
	if err != nil {
		return PinnedFileInfo{}, "", err
	}
	oldFiles := append([]string(nil), state.Files...)
	candidate := append([]string(nil), oldFiles...)
	alreadyPinned := false
	if pin {
		alreadyPinned = slices.Contains(candidate, clean)
		if !alreadyPinned && len(candidate) >= maxPinnedFileCount {
			return PinnedFileInfo{}, "", fmt.Errorf("at most %d files can be pinned", maxPinnedFileCount)
		}
		if !alreadyPinned {
			candidate = append(candidate, clean)
		}
	} else {
		next := make([]string, 0, len(candidate))
		for _, path := range candidate {
			if path != clean {
				next = append(next, path)
			}
		}
		candidate = next
	}
	candidate, err = normalizePinnedContextFiles(candidate)
	if err != nil {
		return PinnedFileInfo{}, "", err
	}
	build := buildPinnedContext(root, candidate)
	info := PinnedFileInfo{Path: clean}
	if pin {
		var ok bool
		info, ok = pinnedInfoForPath(build.Infos, clean)
		if !ok {
			return PinnedFileInfo{}, "", errors.New("pinned file could not be inspected")
		}
		if info.Error != "" && !alreadyPinned {
			return PinnedFileInfo{}, "", errors.New(info.Error)
		}
	}
	if candidateChanged := strings.Join(oldFiles, "\x00") != strings.Join(candidate, "\x00"); candidateChanged {
		if err := savePinnedContextState(sessionPath, candidate); err != nil {
			return PinnedFileInfo{}, "", err
		}
	}
	tab.SetPinnedFiles(candidate)
	return info, tab.ID, nil
}

func (a *App) PinFileForTab(tabID, relPath string) (PinnedFileInfo, error) {
	info, changedTabID, err := a.mutatePinnedFiles(tabID, relPath, true)
	if err != nil {
		return PinnedFileInfo{}, err
	}
	if changedTabID != "" {
		a.emitRuntimeEvent(tabMetaRefreshEventChannel, TabMetaRefreshEvent{TabID: changedTabID, Meta: a.MetaForTab(changedTabID)})
	}
	return info, nil
}

func (a *App) UnpinFileForTab(tabID, relPath string) error {
	_, changedTabID, err := a.mutatePinnedFiles(tabID, relPath, false)
	if err != nil {
		return err
	}
	if changedTabID != "" {
		a.emitRuntimeEvent(tabMetaRefreshEventChannel, TabMetaRefreshEvent{TabID: changedTabID, Meta: a.MetaForTab(changedTabID)})
	}
	return nil
}

func (a *App) GetPinnedFilesForTab(tabID string) ([]PinnedFileInfo, error) {
	tab := a.tabByID(tabID)
	if tab == nil {
		return []PinnedFileInfo{}, errors.New("tab not found")
	}
	a.mu.RLock()
	if a.tabs[tab.ID] != tab || tab.Removed {
		a.mu.RUnlock()
		return []PinnedFileInfo{}, errors.New("tab not found")
	}
	root := tab.WorkspaceRoot
	ctrl := tab.Ctrl
	a.mu.RUnlock()
	if ctrl == nil {
		return []PinnedFileInfo{}, a.workspaceNotReadyErr(tab)
	}
	state, err := loadPinnedContextState(ctrl.SessionPath())
	if err != nil {
		return []PinnedFileInfo{}, err
	}
	infos := buildPinnedContext(root, state.Files).Infos
	if infos == nil {
		infos = []PinnedFileInfo{}
	}
	return infos, nil
}

func (a *App) Plugins() []PluginView {
	st, err := pluginpkg.LoadState(config.ReasonixHomeDir())
	if err != nil {
		return []PluginView{{Error: err.Error()}}
	}
	a.mu.RLock()
	ctrl := a.activeCtrlLocked()
	a.mu.RUnlock()
	var activeCommands []command.Command
	if ctrl != nil {
		activeCommands = ctrl.Commands()
	}
	out := make([]PluginView, 0, len(st.Plugins))
	for _, p := range st.Plugins {
		view := PluginView{
			Name:         p.Name,
			Version:      p.Version,
			Description:  p.Description,
			Source:       p.Source,
			Root:         pluginpkg.ResolveRoot(config.ReasonixHomeDir(), p.Root),
			ManifestKind: p.ManifestKind,
			Enabled:      p.Enabled,
		}
		if pkg, warnings, err := pluginpkg.ParseDir(view.Root); err == nil {
			applyPluginPackageDetails(&view, pkg, warnings)
			decoratePluginCommandConflicts(&view, activeCommands)
		} else {
			view.Error = err.Error()
		}
		out = append(out, view)
	}
	return out
}

func (a *App) PlanPluginInstall(source string, opts PluginInstallOptions) (string, error) {
	opts.DryRun = true
	return a.runPluginInstallSource(source, opts, false)
}

func (a *App) InstallPlugin(source string, opts PluginInstallOptions) (string, error) {
	if err := a.ensureActiveTabRebuildAllowed("plugins"); err != nil {
		return "", err
	}
	out, err := a.runPluginInstallSource(source, opts, true)
	if err != nil {
		return "", err
	}
	a.bumpExtensionGeneration()
	a.invalidateSkillRootsCache()
	if rebuildErr := a.rebuild(); rebuildErr != nil {
		if _, ok := a.deferredRebuildWarning("plugins", rebuildErr); ok {
			return out, nil
		}
		return out, rebuildErr
	}
	return out, nil
}

func (a *App) RemovePlugin(name string) error {
	if err := a.ensureActiveTabRebuildAllowed("plugins"); err != nil {
		return err
	}
	// Uninstall disconnects the plugin's MCP servers, so the whole flow holds
	// the MCP lifecycle lock: an unlocked disconnect can interleave with a
	// launch-authorization preflight, which would then relaunch the just-removed server from
	// its stale snapshot.
	defer a.lockMCPMutation("remove-plugin")()
	// A global uninstall touches every runtime, so gate every visible and
	// detached tab — not only the active one — and hold the gates through the
	// uninstall and rebuild. The re-check runs under the gates because the
	// lifecycle-lock wait can outlast the pre-lock check: work that started
	// mid-wait must fail the removal before anything is deleted, and no tab
	// may start a turn against a half-removed plugin.
	releaseGates, err := a.lockRuntimeTurnGates("plugins", nil)
	if err != nil {
		return err
	}
	defer releaseGates()
	tab := a.activeTab()
	if tab == nil && a.ctx != nil {
		return fmt.Errorf("no active tab")
	}
	raw, _ := json.Marshal(map[string]any{"op": "uninstall", "kind": "plugin", "name": strings.TrimSpace(name), "scope": "global"})
	tl := installsource.NewTool(installsource.Options{
		ProjectRoot:  a.activeWorkspaceRoot(),
		OnDisconnect: a.disconnectMCPServerAllRuntimes,
	})
	if _, err := tl.Execute(context.Background(), raw); err != nil {
		return err
	}
	a.bumpExtensionGeneration()
	a.invalidateSkillRootsCache()
	if tab == nil || a.ctx == nil {
		return nil
	}
	if err := a.rebuildSettingTurnLocked("plugins", tab, true, false); err != nil {
		if _, ok := a.deferredRebuildWarning("plugins", err); ok {
			return nil
		}
		return err
	}
	return nil
}

func (a *App) SetPluginEnabled(name string, enabled bool) error {
	if err := a.ensureActiveTabRebuildAllowed("plugins"); err != nil {
		return err
	}
	if err := pluginpkg.SetEnabled(config.ReasonixHomeDir(), strings.TrimSpace(name), enabled); err != nil {
		return err
	}
	a.bumpExtensionGeneration()
	a.invalidateSkillRootsCache()
	if err := a.rebuild(); err != nil {
		if _, ok := a.deferredRebuildWarning("plugins", err); ok {
			return nil
		}
		return err
	}
	return nil
}

func (a *App) UpdatePlugin(name string) (string, error) {
	name = strings.TrimSpace(name)
	for _, p := range a.Plugins() {
		if p.Name == name {
			if strings.TrimSpace(p.Source) == "" {
				return "", fmt.Errorf("plugin %q has no recorded source", name)
			}
			return a.InstallPlugin(p.Source, PluginInstallOptions{Name: name, Replace: true})
		}
	}
	return "", fmt.Errorf("plugin %q is not installed", name)
}

func (a *App) PluginDoctor(name string) PluginView {
	name = strings.TrimSpace(name)
	for _, p := range a.Plugins() {
		if p.Name != name {
			continue
		}
		if p.Error != "" {
			return p
		}
		if p.Root == "" {
			p.Error = "missing plugin root"
			return p
		}
		if _, err := os.Stat(p.Root); err != nil {
			p.Error = err.Error()
			return p
		}
		pkg, _, err := pluginpkg.ParseDir(p.Root)
		if err != nil {
			p.Error = err.Error()
			return p
		}
		cfg, _ := config.LoadForRootReadOnly(a.activeWorkspaceRoot())
		runtimeOptions := hook.RuntimeOptions{}
		if cfg != nil {
			runtimeOptions = hook.RuntimeOptionsForShell(cfg.Tools.Shell.Prefer, cfg.Tools.Shell.Path)
		}
		for _, issue := range hook.CheckPackageRuntime(pkg, runtimeOptions) {
			p.Warnings = append(p.Warnings, fmt.Sprintf(
				"%s hook is unavailable: %v; install Git for Windows or configure a usable Bash path",
				issue.Event, issue.Err,
			))
		}
		return p
	}
	return PluginView{Name: name, Error: "plugin is not installed"}
}

func (a *App) runPluginInstallSource(source string, opts PluginInstallOptions, apply bool) (string, error) {
	mode := "copy"
	if opts.Link {
		mode = "link"
	}
	body := map[string]any{
		"source":  strings.TrimSpace(source),
		"kind":    "plugin",
		"mode":    mode,
		"replace": opts.Replace,
		"apply":   apply && !opts.DryRun,
	}
	if strings.TrimSpace(opts.Name) != "" {
		body["name"] = strings.TrimSpace(opts.Name)
	}
	raw, _ := json.Marshal(body)
	tl := installsource.NewTool(installsource.Options{ProjectRoot: a.activeWorkspaceRoot()})
	return tl.Execute(context.Background(), raw)
}

// invalidatePromptHistoryCache resets the lazy prompt-history tape so the next
// ScanPromptHistory call rebuilds session order and reloads sessions on demand.
// Called from every session-mutating path: NewSession, ClearSession,
// DeleteSession, RestoreSession, PurgeTrashedSession, RenameSession.
func (a *App) invalidatePromptHistoryCache() {
	a.promptHistoryMu.Lock()
	a.promptHistoryTape = nil
	a.promptHistoryMu.Unlock()
}

// ScanPromptHistory returns the next prompt-history tape segment. The request is
// a JSON string so the Wails binding stays one-argument while the protocol can
// carry a cursor and page limit. Older clients may still pass a bare nonce; that
// path keeps the old cache-hit behavior.
func (a *App) ScanPromptHistory(rawRequest string) (PromptHistoryResult, error) {
	req := parsePromptHistoryRequest(rawRequest)
	dir := a.activeSessionDir()
	sessionPath := a.activeSessionPath(dir)

	a.promptHistoryMu.Lock()
	tape, err := a.promptHistoryTapeForLocked(dir, sessionPath)
	if err != nil {
		a.promptHistoryMu.Unlock()
		return PromptHistoryResult{}, err
	}
	if req.legacy && req.Nonce != "" && req.Nonce == tape.nonce {
		a.promptHistoryMu.Unlock()
		return PromptHistoryResult{Entries: nil, Nonce: req.Nonce}, nil
	}
	result := tape.readOlder(req.Cursor, promptHistoryLimit(req.Limit))
	a.promptHistoryMu.Unlock()
	return result, nil
}

func (a *App) promptHistoryTapeForLocked(dir, sessionPath string) (*promptHistoryTape, error) {
	currentPath := ""
	if path, _, err := validateSessionPath(dir, sessionPath); err == nil {
		currentPath = path
	}
	if a.promptHistoryTape != nil && a.promptHistoryTape.dir == dir && a.promptHistoryTape.currentPath == currentPath {
		return a.promptHistoryTape, nil
	}
	tape, err := newPromptHistoryTape(dir, currentPath)
	if err != nil {
		return nil, err
	}
	a.promptHistoryTape = tape
	return tape, nil
}

func (a *App) scanPromptHistoryFromDir(dir string) ([]PromptHistoryEntry, error) {
	tape, err := newPromptHistoryTape(dir, "")
	if err != nil {
		return nil, err
	}
	return tape.readAll(), nil
}

// ReadLocalTextFile returns the text content of one local file for the
// attachment card's copy-content action. The gate mirrors OpenLocalPath
// (normalize + executable-target refusal); directories and binary payloads
// are refused with explicit errors — the frontend surfaces them as toasts,
// never silently.
func (a *App) ReadLocalTextFile(path string) (string, error) {
	path, err := open.NormalizeLocalOpenPath(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("refusing to read directory %q as text", path)
	}
	if !open.OpenTargetPathAllowed(path, info) {
		return "", fmt.Errorf("refusing to read executable target %q", path)
	}
	if info.Size() > readLocalTextFileLimit {
		return "", fmt.Errorf("file exceeds the %d MiB text-copy limit", readLocalTextFileLimit/(1024*1024))
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, readLocalTextFileLimit+1))
	if err != nil {
		return "", err
	}
	if len(data) > readLocalTextFileLimit {
		return "", fmt.Errorf("file exceeds the %d MiB text-copy limit", readLocalTextFileLimit/(1024*1024))
	}
	// Binary sniff: NUL in the first 8 KiB. Keep the bound small so a large
	// text file whose NUL (if any) sits deeper is not misjudged on the prefix.
	sniff := data
	if len(sniff) > 8*1024 {
		sniff = sniff[:8*1024]
	}
	if bytes.IndexByte(sniff, 0) >= 0 {
		return "", fmt.Errorf("file %q is not text content", path)
	}
	return string(data), nil
}

func (a *App) defaultSettingsView() SettingsView {
	defaults := config.Default()
	return SettingsView{
		WebSearchModels: []string{},
		// Task 1151: keep the effort-domain shape stable even when the config
		// itself failed to load — the subagent effort row renders "inherit only".
		SubagentEffortLevels: []string{},
		Providers:            []ProviderView{}, OfficialProviders: settingsview.OfficialProviderViews(map[string]bool{}, ""),
		ProviderPresets: settingsview.ProviderPresetViewsForRootWithResolver(nil, a.activeWorkspaceRoot(), nil),
		ProviderKinds:   settingsview.NonNil(provider.Kinds()),
		Permissions:     PermissionsView{Mode: "ask", Allow: []string{}, Ask: []string{}, Deny: []string{}},
		Sandbox: SandboxView{Bash: defaults.BashMode(), AllowWrite: []string{}, EffectiveWriteRoots: []string{}, Shell: "auto",
			// tl1257: 兜底视图同属设置展示面，shell 读数走 ForView（stale-ok），
			// 避免 config 加载失败分支再叠加一次同步 shell 发现阻塞。
			EffectiveShell:      sandboxEffectiveShellView(sandbox.ResolveShellForView("", "", nil)),
			ResolvedShell:       sandboxEffectiveShellView(sandbox.ResolveShellForView("", "", nil)),
			ShellCapabilities:   sandboxCapabilityViews("", ""),
			GitCapability:       gitCapabilityView("", ""),
			ShellInstallAction:  shellInstallActionViewForGOOS(runtime.GOOS),
			ShellRepairGuidance: shellRepairGuidanceForGOOS(runtime.GOOS),
			GitRepairGuidance:   gitRepairGuidanceForGOOS(runtime.GOOS)},
		Agent: AgentView{
			PlannerMaxSteps: 0, MaxSubagentDepth: agent.DefaultMaxSubagentDepth,
			MaxSubagentConcurrency: agent.DefaultMaxSubagentConcurrency, MaxParallelWriters: agent.DefaultMaxParallelWriters,
			ReasoningLanguage: "auto",
			CompactRatio:      defaults.Agent.CompactRatio, EffectiveCompactRatio: defaults.Agent.CompactRatio,
		},
		Bot: settingsview.BotSettingsViewFromConfig(config.BotConfig{}), AutoPlan: "off", DesktopLayoutStyle: "workbench",
		DesktopTheme: "auto", DesktopThemeStyle: "graphite", DesktopTerminalTheme: "auto",
		CloseBehavior: "background", DisplayMode: "standard", ReasoningDisplayMode: "auto",
		StatusBarStyle: "icon", StatusBarItems: config.DefaultDesktopStatusBarItems(), SessionExperience: "standard",
		DefaultToolApprovalMode: "auto", CheckUpdates: true, UpdateChannel: "stable",
		// tl1998: the beacon switch mirrors the config default (decision A: on).
		BeaconTelemetry:    true,
		EventsAutoRotation: config.EventsAutoRotationManual, EventsRotationFactor: config.EventsRotationFactorDefault,
		ExpandThinking: false, ConversationWidth: "standard",
	}
}

// SetReasoningDisplayMode persists presentation only; no controller rebuild is needed.
func (a *App) SetReasoningDisplayMode(mode string) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		if mode == "expanded" {
			return c.SetDesktopSessionExperience(string(config.SessionExperienceDeep))
		}
		return c.SetDesktopSessionExperience(string(config.SessionExperienceStandard))
	})
}

// SetSessionExperience persists the canonical desktop presentation (standard|deep|concise).
func (a *App) SetSessionExperience(mode string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetDesktopSessionExperience(mode) })
}

// SetDisplayMode preserves the legacy density setter for one release.
func (a *App) SetDisplayMode(string) error {
	return a.SetSessionExperience(string(config.SessionExperienceStandard))
}

// SetExpandThinking preserves the legacy reasoning boolean for one release.
func (a *App) SetExpandThinking(bool) error {
	return a.SetSessionExperience(string(config.SessionExperienceStandard))
}

// 任务 1060：会话转录选中路径文字菜单（用默认应用打开 / 打开所在目录）的
// 后端存在性校验探针。前端先做形态识别（盘符/UNC/开头斜杠/含分隔符），
// 这里再做权威判定；返回非空即菜单可以显示两项，空串即必须隐藏。
//
// 判定与打开链路（opener 家族，任务 944 门禁）完全一致：绝对路径走
// open.NormalizeLocalOpenPath + open.OpenTargetPathAllowed，探针为真 ⟺ OpenLocalPath
// 能开（点击必有响应，不给死按钮）。相对路径用右侧边栏同款解析器
// （workspacePathForBase）按会话所属项目根解析：无项目根的会话（Global）
// 一律拒绝——绝不回落到 desktop 进程工作目录（那是误报源头）；
// 逃出项目根的相对路径同样拒绝，与右侧边栏权限面一致。
//
// 形态不合格/不存在/不可开一律返回 ("", nil)；error 只留给意外的 stat
// 失败（前端把一切假值都当作「不显示」，语义安全）。
func (a *App) ResolveOpenablePathForTab(tabID, path string) (string, error) {
	normalized, info, err := a.resolveExistingLocalPathForTab(tabID, path)
	if err != nil || normalized == "" {
		return "", err
	}
	if !open.OpenTargetPathAllowed(normalized, info) {
		return "", nil
	}
	return normalized, nil
}

// tl1641：产物栏（右栏·产物/参考 dock 行菜单）「在文件管理器中显示」「在内置
// 终端打开」两项的后端探针。与 ResolveOpenablePathForTab 共用同一个解析+
// 存在性判定面（resolveExistingLocalPathForTab），但不套 opener 门禁
// （open.OpenTargetPathAllowed / executableOpenSuffixes）：reveal 是 explorer
// /select 定位、终端是 cd 到所在目录，两者都不执行目标文件，可执行扩展名
// 黑名单对它们没有安全意义——.ps1/.bat 等「不可用默认应用打开」的类型同样
// 能被定位/被 cd（用户 tl1641 现场：.ps1 右键三项齐缺）。存在性 stat 保留：
// 文件已被移走时两项仍是死按钮，照旧隐藏。
func (a *App) ResolveRevealablePathForTab(tabID, path string) (string, error) {
	normalized, _, err := a.resolveExistingLocalPathForTab(tabID, path)
	return normalized, err
}

// resolveExistingLocalPathForTab is the shared resolution half of the two
// probes: trim, workspace-relative resolution against the tab's project root
// (Global tabs refuse relative paths — never the desktop cwd), localopen
// syntax normalization, and an existence stat. It returns the normalized
// absolute path plus the stat info so the opener probe can run its gate
// without a second stat. ("", nil) means "hide"; error is reserved for
// unexpected stat failures.
func (a *App) resolveExistingLocalPathForTab(tabID, path string) (string, os.FileInfo, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", nil, nil
	}
	if !filepath.IsAbs(path) {
		root, _, ok := a.workspaceTargetForTab(tabID)
		if !ok || strings.TrimSpace(root) == "" {
			return "", nil, nil
		}
		base, err := workspaceBaseFromRoot(root)
		if err != nil {
			return "", nil, nil
		}
		joined, ok, err := workspacePathForBase(base, path)
		if err != nil || !ok {
			return "", nil, nil
		}
		path = joined
	}
	normalized, err := open.NormalizeLocalOpenPath(path)
	if err != nil {
		return "", nil, nil
	}
	info, err := os.Stat(normalized)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil, nil
		}
		return "", nil, err
	}
	return normalized, info, nil
}

// ListRunJournalRuns enumerates the session's recorded runs, newest first.
// parentSession empty = across sessions (the desktop overview face).
func (a *App) ListRunJournalRuns(parentSession string, limit int) RunJournalRunListResult {
	out := RunJournalRunListResult{
		Runs:        []RunJournalRunSummary{},
		GeneratedAt: time.Now().UnixMilli(),
	}
	store, err := openRunJournal()
	if err != nil {
		// Visible degradation: empty list + reason. Never a silent fallback.
		out.Error = err.Error()
		return out
	}
	defer store.Close()
	runs, err := store.ListRuns(parentSession, limit)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	for _, r := range runs {
		out.Runs = append(out.Runs, RunJournalRunSummary{
			ID:            r.ID,
			ParentSession: r.ParentSession,
			Tool:          r.Tool,
			Label:         r.Label,
			Status:        r.Status,
			Total:         r.Total,
			CreatedAt:     r.CreatedAt,
			EndedAt:       r.EndedAt,
		})
	}
	return out
}

// GetRunJournalRunDetail loads one run's roster + health + timeline +
// artifacts (projections are pure functions over the same rows — design §5).
func (a *App) GetRunJournalRunDetail(runID string) RunJournalRunDetailResult {
	out := RunJournalRunDetailResult{
		Members:   []RunJournalMemberView{},
		Timeline:  []RunJournalTimelineEntry{},
		Artifacts: []RunJournalArtifactView{},
	}
	store, err := openRunJournal()
	if err != nil {
		out.Error = err.Error()
		return out
	}
	defer store.Close()

	run, err := store.GetRun(runID)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.Run = RunJournalRunSummary{
		ID:            run.ID,
		ParentSession: run.ParentSession,
		Tool:          run.Tool,
		Label:         run.Label,
		Status:        run.Status,
		Total:         run.Total,
		CreatedAt:     run.CreatedAt,
		EndedAt:       run.EndedAt,
	}
	members, err := store.ListMembers(runID)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	events, err := store.ListEvents(runID)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	artifacts, err := store.ListArtifacts(runID)
	if err != nil {
		out.Error = err.Error()
		return out
	}

	// now bounds trail timestamps (clock skew reads as "now", never as a
	// future event) — the projection's only clock, injected at the edge.
	now := time.Now().UnixMilli()
	roster := runjournal.BuildRoster(run, members, events, now)
	out.Health = RunJournalHealthView{
		Terminal:            roster.Health.Terminal,
		LastProgressAt:      roster.Health.LastProgressAt,
		ConsecutiveFailures: roster.Health.ConsecutiveFailures,
		LeftoverRunning:     roster.Health.LeftoverRunning,
		MembersTerminal:     roster.Health.MembersTerminal,
		MembersTotal:        roster.Health.MembersTotal,
	}
	for _, v := range roster.Members {
		out.Members = append(out.Members, RunJournalMemberView{
			Idx: v.Idx, MemberID: v.MemberID, Label: v.Label, Profile: v.Profile,
			Status: v.Status, Ref: v.Ref, Error: v.Error, Preview: v.Preview,
			StartedAt: v.StartedAt, EndedAt: v.EndedAt,
		})
	}
	for _, e := range runjournal.BuildTimeline(members, events) {
		out.Timeline = append(out.Timeline, RunJournalTimelineEntry{
			Seq: e.Seq, At: e.At, Kind: e.Kind, MemberIdx: e.MemberIdx,
			MemberLabel: e.MemberLabel, Status: e.Status, Detail: e.Detail,
		})
	}
	for _, v := range runjournal.ArtifactsOf(artifacts) {
		out.Artifacts = append(out.Artifacts, RunJournalArtifactView{
			ID: v.ID, Kind: v.Kind, Title: v.Title, Ref: v.Ref,
			MemberIdx: v.MemberIdx, Version: v.Version, Primary: v.Primary,
			PublishedAt: v.PublishedAt,
		})
	}
	return out
}

// CaptureScreenshotAtCursor captures the full screen of the monitor that
// currently holds the mouse cursor and returns the temp PNG location plus
// geometry. The caller owns the temp file and must call
// ReleaseScreenshotCapture when the overlay closes.
func (a *App) CaptureScreenshotAtCursor() (ScreenShotCapture, error) {
	dir, path, err := captureScreenshotTempDir()
	if err != nil {
		return ScreenShotCapture{}, err
	}
	w, h, originX, originY, err := screenshot.CaptureScreenAtCursor(path)
	if err != nil {
		_ = os.RemoveAll(dir)
		return ScreenShotCapture{}, err
	}
	return ScreenShotCapture{Path: path, Width: w, Height: h, X: originX, Y: originY}, nil
}

// CaptureScreenshotVirtualDesktop captures the whole virtual desktop (all
// monitors) so a selection can span displays (tl 1088 cross-monitor capture).
// Geometry comes back in virtual-desktop coordinates; the overlay maps its
// client coordinates onto these pixels exactly as it does for the single
// monitor path.
func (a *App) CaptureScreenshotVirtualDesktop() (ScreenShotCapture, error) {
	dir, path, err := captureScreenshotTempDir()
	if err != nil {
		return ScreenShotCapture{}, err
	}
	metrics, err := screenshot.CaptureVirtualScreenPNG(path)
	if err != nil {
		_ = os.RemoveAll(dir)
		return ScreenShotCapture{}, err
	}
	return ScreenShotCapture{Path: path, Width: metrics.Width, Height: metrics.Height, X: metrics.X, Y: metrics.Y}, nil
}

// ScreenshotCursorMonitor reports which monitor holds the mouse cursor right
// now — a pure query with no capture side effect. The overlay polls it while
// open in single-monitor mode (tl 1370 cursor-follow) and re-captures when
// the cursor has crossed to another display, mirroring the WeChat/Snipaste
// behaviour the user pinned as the acceptance baseline. The virtual-desktop
// capture chain (tl 1088/1130) is untouched by this path.
func (a *App) ScreenshotCursorMonitor() (ScreenCursorMonitor, error) {
	device, m, err := screenshot.CursorMonitorKey()
	if err != nil {
		return ScreenCursorMonitor{}, err
	}
	return ScreenCursorMonitor{Device: device, X: m.X, Y: m.Y, Width: m.Width, Height: m.Height}, nil
}

// ReleaseScreenshotCapture removes a capture's temp directory. A missing or
// empty path is a no-op so a failed capture never leaves the frontend
// holding an error the user cannot clear.
func (a *App) ReleaseScreenshotCapture(path string) error {
	dir := filepath.Dir(strings.TrimSpace(path))
	if dir == "" || dir == "." {
		return nil
	}
	base := filepath.Base(dir)
	if !strings.HasPrefix(base, "reasonix-screenshot-") {
		return nil // refuse to remove anything that is not our temp dir
	}
	return os.RemoveAll(dir)
}

// ScreenshotPreviewDataURL returns a preview data URL for the temp PNG a
// capture binding just produced (tl 1167). The capture path is an
// os.MkdirTemp absolute path, which the generic AttachmentDataURL bridge must
// reject — cleanAttachmentPath only serves workspace .reasonix/attachments
// relative paths, and that security invariant stays untouched; routing the
// preview through it was exactly what painted the overlay black. The guard
// mirrors ReleaseScreenshotCapture's (an absolute path, inside a
// reasonix-screenshot-* directory, under os.TempDir()) plus an image
// extension whitelist, so both screenshot bridges share one criteria instead
// of drifting apart again. Every refusal is an explicit error — never a
// silent empty string.
func (a *App) ScreenshotPreviewDataURL(path string) (string, error) {
	const op = "screenshot preview"
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("%s path is empty", op)
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%s path must be absolute: %s", op, path)
	}
	dir := filepath.Dir(path)
	if !strings.HasPrefix(filepath.Base(dir), "reasonix-screenshot-") {
		return "", fmt.Errorf("%s path is not inside a reasonix-screenshot capture directory: %s", op, path)
	}
	// Windows filesystems are case-insensitive; compare the temp prefix the
	// same way so a casing difference cannot turn a real capture into a
	// spurious rejection.
	tmpRoot := strings.TrimSuffix(filepath.Clean(os.TempDir()), string(filepath.Separator))
	if !strings.HasPrefix(strings.ToLower(dir), strings.ToLower(tmpRoot)+string(filepath.Separator)) {
		return "", fmt.Errorf("%s path is outside the temp directory: %s", op, path)
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
	default:
		return "", fmt.Errorf("%s only serves image files, got %q extension: %s", op, filepath.Ext(path), path)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("%s stat: %w", op, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%s path must not be a symlink", op)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s path is not a regular file", op)
	}
	if info.Size() > control.MaxImageAttachmentBytes {
		return "", fmt.Errorf("%s image exceeds the %d byte ceiling", op, control.MaxImageAttachmentBytes)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%s read: %w", op, err)
	}
	// mime "" lets the control side detect the format from the bytes; a file
	// that merely wears an image extension is rejected there.
	return control.PreviewImageDataURL(raw, "")
}

// SaveScreenshotAttachment stores the overlay's final PNG (annotations
// baked in) under the active tab's workspace attachments and returns the
// relative @-reference path — the same link the paste/drop image chain uses.
func (a *App) SaveScreenshotAttachment(dataURL string) (string, error) {
	return a.withActiveWorkspace(func() (string, error) {
		return control.SaveImageDataURLIn(a.activeWorkspaceRoot(), dataURL)
	})
}

// SaveScreenshotToPath writes the overlay's final PNG to a path the user
// picked through PickExportFile (tl 1087: save-before-confirm). The path is
// absolute (the dialog hands one back); an empty path is a cancelled export.
func (a *App) SaveScreenshotToPath(path, dataURL string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	if ext := strings.ToLower(filepath.Ext(path)); ext != ".png" && ext != ".jpg" && ext != ".jpeg" {
		path += ".png"
	}
	const marker = ";base64,"
	if !strings.HasPrefix(dataURL, "data:") || !strings.Contains(dataURL, marker) {
		return fmt.Errorf("unsupported screenshot payload")
	}
	return a.SaveExportFile(path, dataURL[strings.Index(dataURL, marker)+len(marker):], true)
}

// PickScreenshotExportFile opens the native save dialog defaulting to a
// timestamped screenshot name. Returns "" when the user cancels.
func (a *App) PickScreenshotExportFile() (string, error) {
	return a.PickExportFile(
		"screenshot-"+time.Now().Format("20060102-150405")+".png",
		"image/png",
	)
}

// CopyScreenshotToClipboard puts the final PNG on the OS clipboard as a real
// image (tl 1088) so external apps can paste it. Windows-only below; other
// platforms keep the frontend's navigator.clipboard fallback.
func (a *App) CopyScreenshotToClipboard(dataURL string) error {
	return screenshot.WriteClipboardImageDataURL(dataURL)
}

// ExportScrollDiagnostics validates a local, content-free trace, asks the user
// where to save it, and writes a ZIP. It performs no network requests.
func (a *App) ExportScrollDiagnostics(payload string) (string, error) {
	archive, reportID, err := buildScrollDiagnosticsArchive(payload)
	if err != nil {
		return "", err
	}
	if a.ctx == nil {
		return "", nil
	}
	defaultFilename := fmt.Sprintf("reasonix-scroll-diagnostics-%s.zip", reportID[:8])
	path, err := wailsruntime.SaveFileDialog(a.ctx, wailsruntime.SaveDialogOptions{
		Title:                "Export scroll diagnostics",
		DefaultDirectory:     dialogDefaultDirectory(a.activeWorkspaceRoot()),
		DefaultFilename:      safeExportFilename(defaultFilename),
		CanCreateDirectories: true,
		Filters:              exportFileFilters("application/zip", ".zip"),
	})
	if err != nil || path == "" {
		return "", err
	}
	if filepath.Ext(path) == "" {
		path += ".zip"
	}
	if err := a.SaveExportFile(path, string(archive), false); err != nil {
		return "", err
	}
	return path, nil
}

// installServePoolInboxGate wires the app-owned inbox gate into the gateway.
func (a *App) installServePoolInboxGate(gw *servepool.Gateway) {
	if gw == nil {
		return
	}
	gw.SetInboxGate(a.servePoolInboxGate)
}

// servePoolInboxGate answers POST /p/<id>/inbox/items when the named session
// is held by a desktop tab; anything else forwards to the serve unchanged
// (its fence answers honestly).
func (a *App) servePoolInboxGate(req servepool.InboxGateRequest) (bool, int, string, []byte) {
	path := a.resolveGatewayTakeoverSessionPath(req.ProjectRoot, req.SessionName)
	if path == "" {
		return false, 0, "", nil
	}
	key := sessionRuntimeKey(path)
	a.mu.Lock()
	tabs := make([]*WorkspaceTab, 0, 2)
	for _, tab := range a.tabs {
		if tab != nil && sessionRuntimeKey(tabCurrentSessionPath(tab)) == key {
			tabs = append(tabs, tab)
		}
	}
	a.mu.Unlock()
	if len(tabs) == 0 {
		// Not desktop-held (or the lease moved on): the serve's fence is the
		// honest answerer.
		return false, 0, "", nil
	}
	tab := tabs[0]
	var body struct {
		Input          string `json:"input"`
		Display        string `json:"display"`
		Intent         string `json:"intent"`
		IdempotencyKey string `json:"idempotencyKey"`
	}
	if err := json.Unmarshal(req.Body, &body); err != nil || body.Input == "" {
		return true, http.StatusBadRequest, "text/plain; charset=utf-8", []byte("missing input\n")
	}
	intent := sessioninbox.IntentFollowup
	trySteer := false
	if req.Intent == "steer" {
		intent = sessioninbox.IntentSteer
		trySteer = true
	}
	ctrl, err := a.inboxCtrl(tab.ID)
	if err != nil {
		return true, http.StatusConflict, "text/plain; charset=utf-8", []byte(err.Error() + "\n")
	}
	idempotency := body.IdempotencyKey
	if idempotency == "" {
		idempotency = "gateway-inbox-" + servepool.RandomToken()
	}
	rec, err := a.enqueueInboxWithController(tab.ID, ctrl, intent, body.Display, body.Input, nil, idempotency, trySteer, "", "")
	if err != nil {
		return true, http.StatusConflict, "text/plain; charset=utf-8", []byte(err.Error() + "\n")
	}
	payload, err := json.Marshal(map[string]any{
		"itemID":      rec.ItemID,
		"disposition": rec.Disposition,
		"position":    rec.Position,
		"paused":      rec.Paused,
		"idempotent":  rec.Idempotent,
	})
	if err != nil {
		return true, http.StatusInternalServerError, "text/plain; charset=utf-8", []byte(err.Error() + "\n")
	}
	return true, http.StatusAccepted, "application/json", payload
}

// SetWebSearchModel uses the same admission, locking and rebuild lifecycle as
// other model assignments. A running controller is never mutated in place.
func (a *App) SetWebSearchModel(ref string) error {
	_, err := a.applyModelConfigChangeWithSave("web search model", func(c *config.Config) error {
		return setWebSearchModelConfig(c, ref)
	}, func(c *config.Config, path string) error { return c.SaveWebSearchModelTo(path) })
	return err
}

func (a *App) populateWebSearchSettings(v *SettingsView, cfg *config.Config, root string) {
	v.WebSearchModels = []string{}
	for _, p := range cfg.Providers {
		if !modelProviderAccessAllowed(cfg.Desktop.ProviderAccess, p.Name) {
			continue
		}
		for _, model := range p.ModelList() {
			ref := p.Name + "/" + model
			if _, err := cfg.ResolveWebSearchModel(ref); err == nil {
				v.WebSearchModels = append(v.WebSearchModels, ref)
			}
		}
	}
	effective := cfg
	path := config.SourcePathForRoot(root)
	if !config.IsUserConfigPath(path) && config.ConfigFileDefinesWebSearchModel(path) {
		// Task 693: display-only merged read — the credential-free variant keeps
		// Settings() from force-repinning global credentials into the process
		// environment (model resolution here never needs provider API keys).
		if loaded, err := config.LoadForRootWithoutCredentialsReadOnly(root); err == nil {
			effective = loaded
			v.WebSearchModelOverridden = true
		}
	}
	v.EffectiveWebSearchModel = effective.Agent.WebSearchModel
	current, _ := effective.ResolveModel(effective.DefaultModel)
	result := effective.ResolveWebSearch(current)
	v.WebSearchModelStatus, v.WebSearchModelReason = result.Status, result.Reason
	if ref := strings.TrimSpace(effective.Agent.WebSearchModel); ref != "" && !strings.EqualFold(ref, "auto") {
		name, _, _ := strings.Cut(ref, "/")
		if !modelProviderAccessAllowed(effective.Desktop.ProviderAccess, name) {
			v.WebSearchModelStatus = "invalid"
			v.WebSearchModelReason = "Search connection is not added"
		}
	}
}

// bumpExtensionGeneration records that plugin/MCP configuration changed while
// controller builds may still be running off the lifecycle lock. In-flight
// builds that finish with a stale generation must not publish.
func (a *App) bumpExtensionGeneration() {
	if a == nil {
		return
	}
	a.extensionGeneration.Add(1)
}

func (a *App) currentExtensionGeneration() uint64 {
	if a == nil {
		return 0
	}
	return a.extensionGeneration.Load()
}

// lockMCPMutation serializes shared-Host boot with live MCP mutations without
// holding runtimeAdmissionMu while an optimistic controller build finishes its
// extension startup. A final generation bump invalidates builds that loaded
// configuration while the mutation held the gate.
func (a *App) lockMCPMutation(operation string) func() {
	if hook := a.runtimeMutationBeforeLockHook; hook != nil {
		hook(operation)
	}
	a.runtimeRebuildMu.Lock()
	a.extensionBuildMu.Lock()
	a.runtimeAdmissionMu.Lock()
	return func() {
		a.bumpExtensionGeneration()
		a.runtimeAdmissionMu.Unlock()
		a.extensionBuildMu.Unlock()
		a.runtimeRebuildMu.Unlock()
	}
}

func (a *App) saveDesktopMCPServerAndBump(root string, entry config.PluginEntry) error {
	if err := a.saveDesktopMCPServer(root, entry); err != nil {
		return err
	}
	a.bumpExtensionGeneration()
	return nil
}

// acquireSharedHost returns a shared *plugin.Host for the given workspace root.
// The first call creates the host; subsequent calls increment a refcount and
// return the same host. The caller must call releaseSharedHost when the tab
// no longer needs the host.
func (a *App) acquireSharedHost(root string) *plugin.Host {
	a.sharedHostsMu.Lock()
	defer a.sharedHostsMu.Unlock()

	if a.sharedHosts == nil {
		a.sharedHosts = make(map[string]*sharedPluginHost)
	}

	entry, ok := a.sharedHosts[root]
	if ok {
		entry.refs++
		slog.Debug("shared host acquired (reused)", "root", root, "refs", entry.refs)
		return entry.host
	}

	// Full Apps surface; a failed sandbox listener degrades here to
	// interactive-v1 rather than downgrading a negotiated session.
	host := plugin.NewHostWithProfile(plugin.HostProfileDesktopApps)
	if !a.mcpAppsSandboxAvailable() {
		host = plugin.NewHostWithProfile(plugin.HostProfileInteractive)
	}
	a.sharedHosts[root] = &sharedPluginHost{host: host, refs: 1}
	slog.Debug("shared host acquired (new)", "root", root)
	return host
}

// lookupSharedHost returns an existing shared host for the given root, or nil.
// Unlike acquireSharedHost, it does NOT increment the refcount — use this when
// rebuilding a controller for an existing tab that already holds a reference.
func (a *App) lookupSharedHost(root string) *plugin.Host {
	a.sharedHostsMu.Lock()
	defer a.sharedHostsMu.Unlock()
	if a.sharedHosts == nil {
		return nil
	}
	entry, ok := a.sharedHosts[root]
	if !ok {
		return nil
	}
	return entry.host
}

// reapOrphanCodeGraph kills any codegraph MCP subprocess that is not a
// direct child of the current Reasonix process. This cleans up orphaned
// processes from a previous crash or from older versions that leaked them,
// preventing accumulation across restarts.
func (a *App) reapOrphanCodeGraph() {
	myPID := os.Getpid()

	// Collect the PIDs of our direct children (the ones we own).
	// pgrep -P exits non-zero when there are no children; treat that as an
	// empty set and continue scanning for orphans rather than skipping the
	// entire reaping step.
	ours := map[int]bool{}
	out, err := proc.Command("pgrep", "-P", strconv.Itoa(myPID)).Output()
	if err == nil {
		for f := range strings.FieldsSeq(string(out)) {
			if pid, err := strconv.Atoi(f); err == nil {
				ours[pid] = true
			}
		}
	}

	// Find every codegraph MCP process.
	out, err = proc.Command("pgrep", "-f", "codegraph\\.js serve --mcp").Output()
	if err != nil {
		return
	}
	for f := range strings.FieldsSeq(string(out)) {
		pid, err := strconv.Atoi(f)
		if err != nil || pid == myPID || ours[pid] {
			continue
		}
		// Verify the process is truly orphaned before killing it:
		// check its parent PID — if the parent is alive and isn't ours,
		// this codegraph belongs to another active Reasonix session.
		ppidOut, err := proc.Command("ps", "-o", "ppid=", "-p", strconv.Itoa(pid)).Output()
		if err != nil {
			continue
		}
		ppid, err := strconv.Atoi(strings.TrimSpace(string(ppidOut)))
		if err != nil || ppid == 0 {
			continue
		}
		// ppid==1 means the parent died and init reparented it — truly orphaned.
		if ppid != 1 {
			continue
		}
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
			slog.Debug("reaped orphan codegraph", "pid", pid)
		}
	}
}

// releaseSharedHost decrements the refcount for the workspace root and closes
// the shared host when no tabs reference it any more. Safe to call even when
// no acquire was made (no-op).
func (a *App) releaseSharedHost(root string) {
	a.sharedHostsMu.Lock()
	defer a.sharedHostsMu.Unlock()

	entry, ok := a.sharedHosts[root]
	if !ok {
		return
	}
	entry.refs--
	if entry.refs > 0 {
		slog.Debug("shared host released (still in use)", "root", root, "refs", entry.refs)
		return
	}

	delete(a.sharedHosts, root)
	entry.host.Close()
	slog.Debug("shared host closed", "root", root)
}

func (a *App) releaseTabSharedHost(tab *WorkspaceTab) {
	if tab == nil {
		return
	}
	// SharedHostKey is a.Mu-guarded (the build goroutine publishes it under
	// the lock); do the take under the lock and the slow host release after.
	// Callers must not hold a.Mu.
	a.mu.Lock()
	key := takeTabSharedHostKey(tab)
	a.mu.Unlock()
	if key == "" {
		return
	}
	a.releaseSharedHost(key)
}

// closeAllSharedHosts closes every shared host. Called during app shutdown.
func (a *App) closeAllSharedHosts() {
	a.sharedHostsMu.Lock()
	defer a.sharedHostsMu.Unlock()

	for root, entry := range a.sharedHosts {
		delete(a.sharedHosts, root)
		entry.host.Close()
		slog.Debug("shared host closed (shutdown)", "root", root)
	}
}

// SlashArgs completes the arguments of a management slash command (/mcp, /model,
// /skill, /hooks) for the composer — the same logic the chat TUI uses. Empty
// Items means the input has no structured arguments to complete.
func (a *App) SlashArgs(input string) SlashArgsResult {
	a.mu.RLock()
	ctrl := a.activeCtrlLocked()
	model := ""
	tabID := ""
	if tab := a.activeTabLocked(); tab != nil {
		model = tab.Model
		tabID = tab.ID
	}
	a.mu.RUnlock()
	if ctrl == nil {
		return SlashArgsResult{Items: []SlashArgItem{}}
	}
	data := control.ArgData{
		Skills:          ctrl.Skills(),
		DisabledSkills:  ctrl.DisabledSkills(),
		ConfiguredMCP:   ctrl.ConfiguredMCPNames(),
		DisconnectedMCP: ctrl.DisconnectedMCPNames(),
		CurrentModel:    model,
	}
	if fields := strings.Fields(input); len(fields) > 0 && fields[0] == "/effort" {
		if effort := a.EffortForTab(tabID); effort.Supported {
			data.EffortLevels = append([]string(nil), effort.Levels...)
		}
	}
	// tl1300：/workflow 补全列出已存定义名（按命令惰性填充，别的命令零开销）。
	if fields := strings.Fields(input); len(fields) > 0 && fields[0] == "/workflow" {
		if list := workflow.Global().Templates(); len(list.Templates) > 0 {
			for _, tpl := range list.Templates {
				data.WorkflowNames = append(data.WorkflowNames, tpl.Name)
			}
		}
	}
	if names, err := pluginpkg.InstalledNames(config.ReasonixHomeDir()); err == nil {
		data.PluginNames = names
	}
	seen := map[string]bool{}
	for _, m := range a.Models() {
		data.ModelRefs = append(data.ModelRefs, m.Ref)
		if m.Provider != "" && !seen[m.Provider] {
			seen[m.Provider] = true
			data.ProviderNames = append(data.ProviderNames, m.Provider)
		}
		if m.Current {
			data.CurrentProvider = m.Provider
		}
	}
	if h := ctrl.Host(); h != nil {
		data.ServerNames = h.ServerNames()
	}
	data.MemoryRefs, data.MemoryArchives = control.MemoryCompletionData(ctrl.Memory())
	items, from := control.SlashArgItems(input, data)
	// Non-nil so it serializes as a JSON array, never null — the frontend filters
	// over it directly.
	out := SlashArgsResult{Items: []SlashArgItem{}, From: from}
	for _, it := range items {
		out.Items = append(out.Items, SlashArgItem{Label: it.Label, Insert: it.Insert, Hint: it.Hint, Descend: it.Descend})
	}
	return out
}

// UsageStats 用量统计面板聚合（前端 UsageStatsPanel；appstats 纯函数包）。
func (a *App) UsageStats(req appstats.UsageStatsRequest) (appstats.UsageStatsRange, error) {
	return appstats.UsageStats(req)
}

func (a *App) StorageSettings() StorageSettingsView {
	return StorageSettingsView{
		DefaultWorkspace: storageDefaultWorkspace(),
		StatePath:        config.MemoryUserDir(),
		CachePath:        config.CacheDir(),
		ExtensionsPath:   pluginpkg.PluginsDir(config.ReasonixHomeDir()),
	}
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

// sendBeacons is the startup entry: schedule one beacon round after the
// jitter window. It never blocks startup and never writes on the way out —
// if the process exits during the wait the round is silently dropped and the
// next launch reschedules it (the daily claim only records successes, so the
// day's daily ping still goes out on that later launch). Every gate decision
// and the schedule itself land in desktop.log (tl1998 r2).
func (a *App) sendBeacons() {
	cfg, err := config.Load()
	if err != nil {
		slog.Warn("desktop: beacon round skipped", "reason", "config load failed", "err", err)
		return
	}
	if allowed, reason := beaconReportingAllowed(cfg); !allowed {
		slog.Warn("desktop: beacon round skipped", "reason", reason, "phase", "scheduled")
		return
	}
	delay := beaconJitter(beaconJitterMax)
	slog.Info("desktop: beacon round scheduled", "delay_s", delay.Seconds(), "endpoint", beaconTarget())
	if delay > 0 {
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-a.bootContext().Done():
			timer.Stop()
			return
		}
		// Fail-closed re-check: the switch or the environment may have changed
		// during the wait.
		cfg, err = config.Load()
		if err != nil {
			slog.Warn("desktop: beacon round skipped", "reason", "config load failed", "err", err, "phase", "rechecked")
			return
		}
		if allowed, reason := beaconReportingAllowed(cfg); !allowed {
			slog.Warn("desktop: beacon round skipped", "reason", reason, "phase", "rechecked")
			return
		}
	}
	a.deliverBeacons()
}

// deliverBeacons performs the actual boot/daily/counters round. Split from
// sendBeacons so tests can exercise the payload path without the wait.
//
// The counters drain claims whatever earlier rounds accumulated and ships it;
// this round's own increments (boot_channel, beacon_daily) are recorded after
// the drain, so they ride the NEXT round's counters payload — a launch never
// mixes its own fresh counts into the flush it triggers.
func (a *App) deliverBeacons() {
	id, err := installID()
	if err != nil {
		slog.Warn("desktop: beacon round skipped", "reason", "install id unavailable", "stage", "install_id", "err", err)
		return
	}
	// tl2064: the theme-mode bucket reads the persisted preference (config is
	// the only truth; no UI state). A load failure degrades to the unknown
	// bucket — the beacon never blocks or errors on its own bookkeeping.
	cfg, err := config.Load()
	if err != nil {
		cfg = nil
	}
	// Counters first: claim the accumulated counts so a crashed send cannot
	// double-report, then ship them at the end (after the fold-back decision).
	drained := drainBeaconCounters()

	envelope := beaconEnvelope{
		Event:     "boot",
		InstallID: id,
		Version:   version,
		// tl2018 second contract fix: the receiver's SAFE validation accepts the
		// dash form only ("windows-amd64" — the shape in the tl1997 deployment
		// report's T4 example; the slash form POSTs fine otherwise and comes
		// back 422, verified live 2026-12-04). Platform stays content-free.
		Platform: runtime.GOOS + "-" + runtime.GOARCH,
		Surface:  "desktop",
		Theme:    beaconThemeValue(cfg),
		TS:       time.Now().UTC().Format(time.RFC3339),
	}
	_ = postBeacon(a.bootContext(), "boot", envelope)

	// Daily ping: at most one successful send per calendar day. The claim is
	// written only after the POST succeeded, so a failed or missed attempt
	// (shutdown during the jitter wait) retries on the next launch.
	day := time.Now().Format("2006-01-02")
	if beaconDailyClaimDate() == day {
		recordBeaconCounter("beacon_daily", "claim_hit", 1)
	} else {
		daily := envelope
		daily.Event = "daily"
		if err := postBeacon(a.bootContext(), "daily", daily); err == nil {
			writeBeaconDailyClaim(day)
			recordBeaconCounter("beacon_daily", "sent", 1)
		}
	}
	// Example signal (tl1998 phase 1 ships the framework plus two
	// self-observation signals; the list grows on demand). Recorded after the
	// drain, riding the next round.
	recordBeaconCounter("boot_channel", beaconChannelBucket(), 1)

	if len(drained) == 0 {
		return
	}
	counters := make([]beaconCounter, 0, len(drained)*2)
	for signal, buckets := range drained {
		for bucket, count := range buckets {
			counters = append(counters, beaconCounter{Signal: signal, Bucket: bucket, Count: count})
		}
	}
	payload := beaconCountersPayload{beaconEnvelope: envelope, Counters: counters}
	payload.Event = "counters"
	if err := postBeacon(a.bootContext(), "counters", payload); err != nil {
		foldBackBeaconCounters(drained)
	}
}

// DismissTodoBatchForTab records a closed completed todo list on the session
// sidecar (and its parent/covering leaf) so the shelf stays hidden after an
// upgrade remounts the same conversation on a different path.
func (a *App) DismissTodoBatchForTab(tabID, batchKey string) error {
	tab := a.tabByID(tabID)
	if tab == nil {
		return a.workspaceNotReadyErr(nil)
	}
	sessionPath := strings.TrimSpace(tabCurrentSessionPath(tab))
	batchKey = strings.TrimSpace(batchKey)
	if sessionPath == "" || batchKey == "" {
		return nil
	}
	var firstErr error
	for _, path := range a.todoDismissalPersistPaths(sessionPath) {
		if err := agent.RecordDismissedTodoBatch(path, batchKey); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (a *App) todoDismissalReadPaths(sessionPath string) []string {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" {
		return nil
	}
	paths := []string{sessionPath}
	if parent := parentSessionPathForTodoDismissal(sessionPath); parent != "" {
		paths = append(paths, parent)
	}
	return uniqueExistingSessionPaths(paths)
}

func (a *App) todoDismissalPersistPaths(sessionPath string) []string {
	paths := a.todoDismissalReadPaths(sessionPath)
	if a != nil {
		if leaf := strings.TrimSpace(a.continuePathForOpen(sessionPath)); leaf != "" {
			paths = append(paths, leaf)
		}
	}
	return uniqueExistingSessionPaths(paths)
}

func (a *App) dismissedTodoBatchesForSession(sessionPath string) []string {
	var sets [][]string
	for _, path := range a.todoDismissalReadPaths(sessionPath) {
		sets = append(sets, agent.DismissedTodoBatches(path))
	}
	out := agent.MergeDismissedTodoBatches(sets...)
	if out == nil {
		return []string{}
	}
	return out
}

// RecordUIPerf records one turn's frontend latency summary as anonymous
// (signal, bucket) counters — same privacy posture as the event-stream
// metrics: bounded enums only, never content.
func (a *App) RecordUIPerf(signals map[string]string) {
	for signal, bucket := range filterUIPerfSignals(signals) {
		a.recordDiagnosticMetric(signal, bucket)
	}
}

// UnfiledInputs reconciles the active tab's checkpoints against its transcript.
func (a *App) UnfiledInputs() []UnfiledInputView {
	return a.UnfiledInputsForTab("")
}

// UnfiledInputsForTab reconciles the requested tab. Session load, tab switch
// and startup call this through the frontend so recovered inputs surface
// without user action.
func (a *App) UnfiledInputsForTab(tabID string) []UnfiledInputView {
	a.mu.RLock()
	var ctrl control.SessionAPI
	if tab := a.tabByIDLocked(tabID); tab != nil {
		ctrl = tab.Ctrl
	}
	a.mu.RUnlock()
	if ctrl == nil {
		return []UnfiledInputView{}
	}
	inputs := ctrl.UnfiledInputs()
	out := make([]UnfiledInputView, 0, len(inputs))
	for _, in := range inputs {
		view := UnfiledInputView{
			Turn:            in.Turn,
			MsgIndex:        in.MsgIndex,
			Time:            in.Time.UnixMilli(),
			Prompt:          in.Prompt,
			AnchorIndex:     in.AnchorIndex,
			AnchorMessageId: in.AnchorID,
		}
		// 只透传非默认桶：默认单桶时 wire 上没有 class 字段，前端零改动。
		if in.Class == "pending_recovery" {
			view.Class = string(in.Class)
		}
		out = append(out, view)
	}
	return out
}

// startWorkflowRunsPump 订阅服务的变更信号，合并后推送全量快照。
func (a *App) startWorkflowRunsPump(ctx context.Context) {
	notify := workflow.Global().Notify()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-notify:
			}
			timer := time.NewTimer(workflowRunsCoalesce)
			drained := false
			for !drained {
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-notify:
				case <-timer.C:
					drained = true
				}
			}
			a.emitWorkflowRuns(ctx)
		}
	}()
}

func (a *App) emitWorkflowRuns(ctx context.Context) {
	a.runtimeEvents.Emit(ctx, "workflow:runs", workflowRunsWire())
}

// WorkflowRunsSnapshot 是面板打开时的全量拉取（Wails 绑定）。
func (a *App) WorkflowRunsSnapshot() []workflowRunWire {
	return workflowRunsWire()
}

// WorkflowCancelRun 中止一次运行（面板停止钮）。未知名或已终态返回 false。
func (a *App) WorkflowCancelRun(runID string) bool {
	return workflow.Global().CancelRun(runID)
}

// WorkflowPauseRun 主动暂停一次运行（tl1335，面板暂停钮）。与停止钮的分界：
// 暂停等当前节点跑完再挂起（在飞执行的工作不丢），run 落 paused 可续态；
// 停止立即砍运行中执行落 interrupted。非 running 或未知名返回 false。
func (a *App) WorkflowPauseRun(runID string) bool {
	return workflow.Global().PauseRun(runID)
}

// WorkflowResumeRun（任务 1316）从断点续跑一次 interrupted run（面板续跑钮）。
// 面板没有调用方会话身份——service 侧以空 sessionID 走 boot 回退源（最新装配
// 的子代理基底）；节点事件不进任何会话 feed，面板由 workflow:runs 推送点亮。
// 不可续（定义漂移/已取消/无 checkpoint）返回错误，文案给已存在的下一步。
func (a *App) WorkflowResumeRun(runID string) (workflowResumeWire, error) {
	res, err := workflow.Global().ResumeRunFromPanel(context.Background(), runID)
	if err != nil {
		return workflowResumeWire{}, err
	}
	return workflowResumeWire{RunID: res.RunID, State: res.State}, nil
}

// ReadWorkflowNodeSubagent（tl1434）回放工作流节点第 occurrence 次（1-based）
// 子代理执行的过程 transcript。只读铁律：整条路径只读——归属证明（ref 必须
// 在 run 的登记表内 + 命中该父会话的 artifact 清单）→ previewSessionMessages
// 纯读投影；不触碰子代理会话的任何写面（不唤醒、不续写、不派生）。
//
// 降级语义：未知 run/节点、无登记关联（legacy run / ephemeral 派发 /
// resume-from-panel 的非持久化子代理）、越界 occurrence 都返回明确错误，
// 面板按错误降级显示，绝不猜路径。transcript 已被清理（会话归档/删除）时
// 返回「尚未保存或已被清理」级错误。
func (a *App) ReadWorkflowNodeSubagent(runID, nodeID string, occurrence int) ([]HistoryMessage, error) {
	return readWorkflowNodeSubagentMessages(workflow.Global(), runID, nodeID, occurrence, a.knownSessionDirs())
}

// WorkflowTemplates 列出全部模板（有效带版本，无效带定位错误）。
func (a *App) WorkflowTemplates() workflow.TemplateListResult {
	return workflow.Global().Templates()
}

// WorkflowTemplateSource 载入一个模板的 canonical JSON。
func (a *App) WorkflowTemplateSource(name string) (workflowTemplateSourceWire, error) {
	doc, version, err := workflow.Global().TemplateSource(name)
	if err != nil {
		return workflowTemplateSourceWire{}, err
	}
	return workflowTemplateSourceWire{Document: doc, Version: version}, nil
}

// WorkflowTemplateInvalidSource 载入一个无效文件的原文（修复用，只读）。
func (a *App) WorkflowTemplateInvalidSource(file string) (string, error) {
	return workflow.Global().InvalidTemplateSource(file)
}

// WorkflowTemplateValidate 校验编辑器文本（不写盘）。
func (a *App) WorkflowTemplateValidate(doc string) workflow.TemplateValidateResult {
	return workflow.Global().ValidateTemplate(doc)
}

// WorkflowTemplateSave 保存（expectedVersion：""=新建，v·…=乐观并发，repair=修无效件）。
func (a *App) WorkflowTemplateSave(doc, expectedVersion string) (workflow.TemplateSaveResult, error) {
	return workflow.Global().SaveTemplate(doc, expectedVersion)
}

// WorkflowTemplateHistory 列出历史版本（新→旧；无历史返回空表）。
func (a *App) WorkflowTemplateHistory(name string) []workflow.TemplateHistoryEntry {
	out := workflow.Global().TemplateHistory(name)
	if out == nil {
		return []workflow.TemplateHistoryEntry{}
	}
	return out
}

// WorkflowTemplateVersionSource 载入一份历史版本原文（保存即恢复）。
func (a *App) WorkflowTemplateVersionSource(name, version string) (string, error) {
	return workflow.Global().TemplateVersionSource(name, version)
}

// templateRunTarget 解析当前标签会话：分支号（基底与归属）+ 工作区根（gate cwd）。
func (a *App) templateRunTarget() (sessionID, workspace string, err error) {
	ctrl := a.activeCtrl()
	if ctrl == nil {
		return "", "", fmt.Errorf("open a session tab first: a workflow template runs on the current tab's session (its workspace and sub-agent tools)")
	}
	path := strings.TrimSpace(ctrl.SessionPath())
	if path == "" {
		return "", "", fmt.Errorf("the current tab has no session yet; send a first message (or open a saved session) before running a workflow template")
	}
	return agent.BranchID(path), strings.TrimSpace(ctrl.WorkspaceRoot()), nil
}

// WorkflowTemplateRunPreview 组装运行前确认窗披露面（gate 命令逐条 deny 预检）。
func (a *App) WorkflowTemplateRunPreview(name string) (workflow.TemplateRunPreview, error) {
	_, workspace, err := a.templateRunTarget()
	if err != nil {
		return workflow.TemplateRunPreview{}, err
	}
	return workflow.Global().PreviewTemplateRun(name, workspace)
}

// WorkflowTemplateRun 在当前标签会话上运行模板（与 workflow_run 同一引擎路径）。
func (a *App) WorkflowTemplateRun(name string) (workflowTemplateRunWire, error) {
	sessionID, workspace, err := a.templateRunTarget()
	if err != nil {
		return workflowTemplateRunWire{}, err
	}
	res, err := workflow.Global().RunTemplate(context.Background(), name, workflow.TemplateRunOptions{SessionID: sessionID, GateDir: workspace})
	if err != nil {
		return workflowTemplateRunWire{}, err
	}
	return workflowTemplateRunWire{RunID: res.RunID, State: res.State}, nil
}

// WorkflowTemplateDelete 删除一个模板（tl1300 定义目录管理面）：head 文件 +
// 历史目录；服务端现读开关自检（写面与 Save 同一道门）。
func (a *App) WorkflowTemplateDelete(name string) error {
	return workflow.Global().DeleteTemplate(name)
}

// WorkflowTemplateRename 改名一个模板（tl1300）：head 改名 + 历史目录随迁；
// 目标名已存在由服务端拒绝，绝不静默覆盖。
func (a *App) WorkflowTemplateRename(name, newName string) error {
	return workflow.Global().RenameTemplate(name, newName)
}

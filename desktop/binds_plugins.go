package main

// binds_plugins.go — tl2078 自 binds_app.go 细分新卷（plugins+extensions 面）。\n插件安装管理 8 + 扩展动作/表单 4，12 方法。\n字节级 cut&paste 零行为变更；方案=docs/reasonix/issues/reports/调研报告【非诊断】/tl2078-misc卷细分方案-20261207.md（乙档已批）。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reasonix/internal/command"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/hook"
	"reasonix/internal/installsource"
	"reasonix/internal/pluginpkg"
	"strings"
)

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

package desktopremote

// watchdog.go — tl2070 波2：凭据通道 watchdog 自 main
// （remote_credential_watchdog.go）整迁。

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"reasonix/internal/remote/bootstrap"
)

type credentialWatchdog struct {
	Mu        sync.Mutex
	Cancel    context.CancelFunc
	Workspace string
}

func (w *credentialWatchdog) stop() {
	w.Mu.Lock()
	Cancel := w.Cancel
	w.Cancel, w.Workspace = nil, ""
	w.Mu.Unlock()
	if Cancel != nil {
		Cancel()
	}
}

// CredentialChannelDecision keeps the health policy testable without SSH.
type CredentialChannelDecision struct {
	HasForward  bool
	ForwardPort int
	HealedPort  int
	ProbeOK     bool
}

func (d CredentialChannelDecision) NeedsHeal() bool {
	return !d.HasForward || !d.ProbeOK || d.HealedPort <= 0 || d.ForwardPort != d.HealedPort
}

func CredentialWatchdogEligibleState(state string) bool {
	return state == "connected" || state == "degraded"
}

func (m *Manager) startCredentialWatchdogIfEnabled(mh *ManagedHost, hostID, workspace string) {
	entry, err := ConfiguredRemoteHost(hostID)
	if err == nil && entry.CredentialProxyEnabled() {
		m.startCredentialWatchdog(mh, hostID, workspace)
		return
	}
	if mh != nil {
		mh.CredWatch.stop()
	}
}

func (m *Manager) finishCredentialServe(Ctx context.Context, c SSHClient, mh *ManagedHost, hostID, workspace string, View RemoteServerView, Token string, res bootstrap.Result, enabled bool) (RemoteServerView, string, error) {
	if !enabled {
		return View, Token, nil
	}
	if err := m.healCredentialChannel(Ctx, c, mh, hostID, workspace, View.LocalURL, Token, res); err != nil {
		failed := RemoteServerView{HostID: hostID, Workspace: workspace, State: "error", Error: err.Error()}
		m.publishServerIfCurrent(hostID, mh, failed, "", "")
		return failed, "", err
	}
	m.startCredentialWatchdog(mh, hostID, workspace)
	return View, Token, nil
}

// startCredentialWatchdog detects reverse-forward drift while a tab is open.
func (m *Manager) startCredentialWatchdog(mh *ManagedHost, hostID, workspace string) {
	if mh == nil || !m.IsCurrent(hostID, mh) {
		return
	}
	mh.CredWatch.Mu.Lock()
	mh.CredWatch.Workspace = workspace
	if mh.CredWatch.Cancel != nil {
		mh.CredWatch.Mu.Unlock()
		return
	}
	parent := mh.Ctx
	if parent == nil {
		parent = context.Background()
	}
	Ctx, Cancel := context.WithCancel(parent)
	mh.CredWatch.Cancel = Cancel
	mh.CredWatch.Mu.Unlock()
	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-Ctx.Done():
				return
			case <-ticker.C:
			}
			if !m.IsCurrent(hostID, mh) {
				return
			}
			m.checkCredentialChannel(Ctx, mh, hostID)
		}
	}()
}

func (m *Manager) checkCredentialChannel(Ctx context.Context, mh *ManagedHost, hostID string) {
	entry, err := ConfiguredRemoteHost(hostID)
	if err != nil || !entry.CredentialProxyEnabled() {
		mh.CredWatch.stop()
		return
	}
	m.mu.Lock()
	state := ""
	if m.hosts[hostID] == mh {
		state = mh.Status.State
	}
	m.mu.Unlock()
	// A reconnect with one failed forward is deliberately published as
	// degraded while retaining the live SSH Client. That is exactly when the
	// credential reverse tunnel may need this watchdog's repair path.
	if !CredentialWatchdogEligibleState(state) || mh.Client == nil {
		return
	}
	port, has := CredentialForwardPort(mh.Client, hostID)
	decision := CredentialChannelDecision{HasForward: has, ForwardPort: port, HealedPort: int(mh.CredPort.Load()), ProbeOK: has && ProbeReverseTunnel(mh.Client, port) == nil}
	if decision.NeedsHeal() {
		m.healCredentialChannelWatchdog(Ctx, mh, hostID)
	}
}

// healCredentialChannelWatchdog reopens the fast-reuse gate only after the
// forward, remote provider, live Serve providers, and end-to-end probe agree.
func (m *Manager) healCredentialChannelWatchdog(watchCtx context.Context, mh *ManagedHost, hostID string) {
	mh.CredWatch.Mu.Lock()
	workspace := mh.CredWatch.Workspace
	mh.CredWatch.Mu.Unlock()
	if workspace == "" {
		return
	}
	mh.ServeMu.Lock()
	defer mh.ServeMu.Unlock()
	if !m.IsCurrent(hostID, mh) || mh.Client == nil {
		return
	}
	entry, err := ConfiguredRemoteHost(hostID)
	if err != nil || !entry.CredentialProxyEnabled() {
		return
	}
	opCtx, opCancel := ManagedOperationContext(watchCtx, mh)
	defer opCancel()
	c := mh.Client
	workspaces := m.TrackedCredentialWorkspaces(hostID, workspace)
	log.Printf("[remote] credential watchdog: channel broken, re-healing host=%s workspaces=%d", hostID, len(workspaces))
	_ = c.Forwards().Remove("cred-proxy:" + hostID)
	healCtx, healCancel := context.WithTimeout(opCtx, CredentialProviderHealBudget(len(workspaces)))
	err = HealTrackedCredentialProviders(healCtx, workspaces,
		func(workspace string) (*bootstrap.CredentialProxyOptions, error) {
			return m.CredentialProxySetup(c, hostID, workspace)
		},
		func(Ctx context.Context, opts *bootstrap.CredentialProxyOptions) error {
			_, healErr := bootstrap.HealCredentialProvider(Ctx, c, opts)
			return healErr
		},
	)
	healCancel()
	if err != nil {
		log.Printf("[remote] credential watchdog: config heal FAILED host=%s err=%v", hostID, err)
		return
	}
	port, has := CredentialForwardPort(c, hostID)
	if !has {
		log.Printf("[remote] credential watchdog: forward missing after setup host=%s", hostID)
		return
	}
	if err := ProbeReverseTunnel(c, port); err != nil {
		log.Printf("[remote] credential watchdog: probe still FAILED host=%s port=%d err=%v", hostID, port, err)
		return
	}
	if !m.IsCurrent(hostID, mh) {
		return
	}
	reloadCtx, reloadCancel := context.WithTimeout(opCtx, CredentialProviderReloadBudget(len(workspaces)))
	reloadOK := m.ReloadServeProviders(reloadCtx, mh, hostID, workspace, "", "")
	reloadCancel()
	if !reloadOK {
		log.Printf("[remote] credential watchdog: provider reload FAILED host=%s", hostID)
		return
	}
	if !m.IsCurrent(hostID, mh) {
		return
	}
	mh.CredPort.Store(int64(port))
	log.Printf("[remote] credential watchdog: channel re-healed host=%s port=%d", hostID, port)
}

func CredentialProviderReloadBudget(targets int) time.Duration {
	if targets < 1 {
		targets = 1
	}
	return time.Duration(targets) * RemoteProviderReloadTimeout
}

func CredentialProviderHealBudget(targets int) time.Duration {
	if targets < 1 {
		targets = 1
	}
	return time.Duration(targets) * 30 * time.Second
}

func HealTrackedCredentialProviders(Ctx context.Context, workspaces []string, setup func(string) (*bootstrap.CredentialProxyOptions, error), heal func(context.Context, *bootstrap.CredentialProxyOptions) error) error {
	for _, workspace := range workspaces {
		opts, err := setup(workspace)
		if err != nil {
			return fmt.Errorf("workspace %q setup: %w", workspace, err)
		}
		if err := heal(Ctx, opts); err != nil {
			return fmt.Errorf("workspace %q heal: %w", workspace, err)
		}
	}
	return nil
}

func HealCredentialConfigsBeforeReload(Ctx context.Context, workspaces []string, setup func(string) (*bootstrap.CredentialProxyOptions, error), heal func(context.Context, *bootstrap.CredentialProxyOptions) error, reload func() bool) error {
	if err := HealTrackedCredentialProviders(Ctx, workspaces, setup, heal); err != nil {
		return fmt.Errorf("credential proxy: heal tracked provider configs: %w", err)
	}
	if reload == nil || !reload() {
		return fmt.Errorf("credential proxy: serve providers could not reload")
	}
	return nil
}

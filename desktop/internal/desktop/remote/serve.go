package desktopremote

// serve.go — tl2070 波2：serve 生命周期核（EnsureServer/StopServer/隧道自愈/
// 日志）自 main（remote_serve.go）迁入。credProxy 路由注册段（app *App）
// 留 main（跨域接缝：model_settings→credProxy 域，§8.3 登记判据）。

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"reasonix/internal/config"
	"reasonix/internal/jobs"
	"reasonix/internal/remote/bootstrap"
	"reasonix/internal/remote/forward"
	"reasonix/internal/safego"
	"reasonix/internal/store"
)

// CredentialProxySeam is the credProxy-domain capability set the serve core
// needs（跨域登记：model_settings→credProxy 域，§8.3 判据；tl2070 波2 注入
// 形态——W2 判据 #1 的接缝版，App 类型断言不可跨包后的 Hooks 同族解）。
// main 的 *App 经 SetCredentialProxySeam 装配（NewApp 与测试 helper 双点，
// W2 判据 #2）；nil seam = credProxy 未装配态，对应调用返回明确错误。
type CredentialProxySeam struct {
	// SwitchModel completes a model switch after the serve-core probe:
	// pin ownership, resolve the desktop proxy port, build and install the
	// settings snapshot, then update the tab model-application state.
	SwitchModel func(Ctx context.Context, probe *CredentialProxySwitchProbe) error
	// RegisterTrackedRoutes registers every tracked workspace route against
	// the desktop proxy and returns the first (canonical) route info.
	RegisterTrackedRoutes func(hostID, workspace string) (Token, model, kind string, port int, revision string, err error)
	// PinOwnership pins the model-settings ownership inside the credProxy
	// domain (app.pinCredentialProxyOwnership). The manager validates the
	// managed-host identity before calling.
	PinOwnership func(host, workspace string, Status ModelSettingsStatus) bool
}

// CredentialProxySwitchProbe is the serve-core probe result handed to
// CredentialProxySeam.SwitchModel: an authenticated, handshake-completed
// Client pointed at a ready serve, plus the probed model-settings Status.
type CredentialProxySwitchProbe struct {
	Client       *http.Client
	Base         string
	HostID       string
	Workspace    string
	NextRef      string
	ExpectedPath string
	Status       ModelSettingsStatus
	// Managed is the live managed host the probe ran against; the seam uses
	// it for identity-validated ownership pinning.
	Managed *ManagedHost
}

func (m *Manager) SwitchCredentialProxyModel(Ctx context.Context, hostID, workspace, currentRef, nextRef, expectedPath string) error {
	hostID, workspace = strings.TrimSpace(hostID), strings.TrimSpace(workspace)
	currentRef, nextRef = strings.TrimSpace(currentRef), strings.TrimSpace(nextRef)
	if hostID == "" || workspace == "" || currentRef == "" || nextRef == "" {
		return fmt.Errorf("credential proxy model switch: host, workspace, current model, and next model are required")
	}
	if Ctx == nil {
		Ctx = context.Background()
	}
	mh := m.managed(hostID)
	if mh == nil || mh.Client == nil {
		return fmt.Errorf("host %q is not connected", hostID)
	}
	mh.ServeMu.Lock()
	defer mh.ServeMu.Unlock()
	if !m.IsCurrent(hostID, mh) {
		return fmt.Errorf("host %q connection was replaced", hostID)
	}
	m.mu.Lock()
	serve := mh.Serves[workspace]
	m.mu.Unlock()
	if serve == nil || serve.View.State != "ready" || serve.View.LocalURL == "" || serve.Token == "" {
		return fmt.Errorf("workspace %q has no ready Reasonix Serve", workspace)
	}
	if m.credSeam == nil || m.credSeam.SwitchModel == nil {
		return fmt.Errorf("credential proxy: app unavailable")
	}
	Client, err := NewServeHTTPClient(serve.View.LocalURL)
	if err != nil {
		return err
	}
	if err := ServeHandshake(Ctx, Client, serve.View.LocalURL, serve.Token); err != nil {
		return err
	}
	Status, err := ModelSettingsRequest(Ctx, Client, serve.View.LocalURL, expectedPath, nil)
	if err != nil {
		return err
	}
	return m.credSeam.SwitchModel(Ctx, &CredentialProxySwitchProbe{
		Client: Client, Base: serve.View.LocalURL,
		HostID: hostID, Workspace: workspace, NextRef: nextRef, ExpectedPath: expectedPath,
		Status: Status,
		Managed: mh,
	})
}

// CredentialProxyProviderName is the provider entry the bootstrap installs
// in the remote serve config for the desktop credential proxy.
const CredentialProxyProviderName = "reasonix-desktop-proxy"

// RemoteProviderReloadTimeout bounds the credProxy provider reload sweep.
// RemoteProviderReloadTimeout bounds the credProxy provider reload sweep.
const RemoteProviderReloadTimeout = jobs.DefaultTeardownGrace + 15*time.Second

type credRouteInfo struct {
	Token    string
	model    string
	kind     string
	port     int
	revision string
}

func CredentialProxyBootstrapOptions(workspace string, remotePort int, info credRouteInfo) *bootstrap.CredentialProxyOptions {
	slug := store.RemoteWorkspaceSlug(workspace)
	suffix := slug[len(slug)-16:]
	if info.revision != "" {
		suffix += "-" + info.revision[:16]
	}
	return &bootstrap.CredentialProxyOptions{
		BaseURL:  fmt.Sprintf("http://127.0.0.1:%d", remotePort),
		Token:    info.Token,
		TokenEnv: "REASONIX_PROXY_TOKEN_" + strings.ToUpper(strings.ReplaceAll(suffix, "-", "_")),
		Provider: CredentialProxyProviderName + "-" + suffix,
		Model:    info.model,
		Kind:     info.kind,
	}
}

// serveForwardName derives the per-workspace local tunnel name from the same
// collision-proof slug the remote state files use (store.RemoteWorkspaceSlug),
// so one host holds one independent forward per workspace.
func ServeForwardName(workspace string) string {
	return "serve-" + store.RemoteWorkspaceSlug(workspace)
}

func (m *Manager) EnsureServer(Ctx context.Context, hostID, workspace string) (RemoteServerView, string, error) {
	hostID, workspace = strings.TrimSpace(hostID), strings.TrimSpace(workspace)
	if hostID == "" || workspace == "" {
		return RemoteServerView{}, "", fmt.Errorf("remote serve: host and workspace are required")
	}
	if Ctx == nil {
		Ctx = context.Background()
	}
	ensureStart := time.Now()
	mh := m.managed(hostID)
	if mh == nil || mh.Client == nil {
		// tl2167: ensure failures were silent in desktop.log — the NAS
		// "permission denied" report could not be located afterwards.
		slog.Warn("remote serve: ensure failed (host not connected)", "host", hostID, "workspace", workspace)
		return RemoteServerView{}, "", fmt.Errorf("host %q is not connected", hostID)
	}
	// Serialize per-host so two concurrent EnsureServer calls cannot both miss
	// the state and launch duplicate/orphan serve processes.
	mh.ServeMu.Lock()
	defer mh.ServeMu.Unlock()
	m.mu.Lock()
	if m.hosts[hostID] != mh {
		m.mu.Unlock()
		return RemoteServerView{}, "", fmt.Errorf("host %q connection was replaced", hostID)
	}
	var previousServer RemoteServerView
	previousToken := ""
	previousAddr := ""
	if e := mh.Serves[workspace]; e != nil {
		previousServer, previousToken, previousAddr = e.View, e.Token, e.Addr
	}
	m.mu.Unlock()
	c := mh.Client
	if m.readyServeReusable(Ctx, c, mh, hostID, workspace, previousServer, previousToken, previousAddr) {
		m.startCredentialWatchdogIfEnabled(mh, hostID, workspace)
		return previousServer, previousToken, nil
	}
	opCtx, Cancel := ManagedOperationContext(Ctx, mh)
	defer Cancel()

	entry, err := ConfiguredRemoteHost(hostID)
	if err != nil {
		return RemoteServerView{}, "", err
	}
	starting := RemoteServerView{HostID: hostID, Workspace: workspace, State: "starting"}
	if !m.publishServerIfCurrent(hostID, mh, starting, "", "") {
		return RemoteServerView{}, "", fmt.Errorf("host %q connection was replaced", hostID)
	}
	// Local-proxy credential mode: start the desktop key holder, open the
	// reverse tunnel, and hand the bootstrap the virtual Token + provider
	// entry to install on the remote. The real key never leaves this machine.
	credOpts, err := m.credentialOptions(c, hostID, workspace, entry)
	if err != nil {
		slog.Warn("remote serve: credential channel setup failed", "host", hostID, "workspace", workspace, "error", err.Error())
		View := RemoteServerView{HostID: hostID, Workspace: workspace, State: "error", Error: err.Error()}
		m.publishFailedServeStart(hostID, mh, previousServer, previousToken, previousAddr, View)
		return View, "", err
	}
	res, err := m.ensureServe(opCtx, c, bootstrap.Options{
		Workspace:       workspace,
		Install:         entry.ServeInstallMode(),
		LocalBinary:     m.localBinary(),
		LocalGOOS:       runtime.GOOS,
		LocalGOARCH:     runtime.GOARCH,
		ProductVersion:  m.productVersionOrDefault(),
		FetchBinary:     m.fetchRemoteBinary,
		MinVersion:      bootstrap.MinServeVersion,
		LogTag:          hostID,
		CredentialProxy: credOpts,
		Progress: func(step, detail string) {
			View := RemoteServerView{HostID: hostID, Workspace: workspace, State: step, Message: detail}
			m.publishServerIfCurrent(hostID, mh, View, "", "")
		},
	})
	if err != nil {
		// tl2167: the ensure chain (locate/install/launch/health-check) was
		// silent in desktop.log; bootstrap logs its own step-level lines, and
		// this line pins the user-visible outcome with the full elapsed time.
		slog.Warn("remote serve: ensure failed", "host", hostID, "workspace", workspace, "elapsed_ms", time.Since(ensureStart).Milliseconds(), "error", err.Error())
		View := RemoteServerView{HostID: hostID, Workspace: workspace, State: "error", Error: err.Error()}
		m.publishFailedServeStart(hostID, mh, previousServer, previousToken, previousAddr, View)
		return View, "", err
	}
	if !m.IsCurrent(hostID, mh) {
		return RemoteServerView{}, "", fmt.Errorf("host %q connection was replaced", hostID)
	}
	if res.Reused && previousServer.State == "ready" && previousServer.Workspace == workspace &&
		HasUsableServeForward(c.Forwards().List(), ServeForwardName(workspace), res.State.Addr, previousServer.LocalURL) {
		previousServer.InstanceID = RemoteServeInstanceID(res.State)
		if !m.publishServerIfCurrent(hostID, mh, previousServer, res.Token, res.State.Addr) {
			return RemoteServerView{}, "", fmt.Errorf("host %q connection was replaced", hostID)
		}
		return m.finishCredentialServe(opCtx, c, mh, hostID, workspace, previousServer, res.Token, res, entry.CredentialProxyEnabled())
	}
	// Start the replacement before retiring the old tunnel. If binding fails,
	// the previous ready server stays usable instead of leaving a dead gap.
	bound, ferr := c.Forwards().Replace(forward.Spec{
		Name: ServeForwardName(workspace), Direction: forward.Local, BindAddr: "127.0.0.1:0", TargetAddr: res.State.Addr,
	})
	if ferr != nil {
		slog.Warn("remote serve: tunnel bind failed", "host", hostID, "workspace", workspace, "error", ferr.Error())
		if !res.Reused {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = m.stopServe(cleanupCtx, c, workspace)
			cleanupCancel()
		}
		View := RemoteServerView{HostID: hostID, Workspace: workspace, State: "error", Error: ferr.Error()}
		m.publishFailedServeStart(hostID, mh, previousServer, previousToken, previousAddr, View)
		return View, "", ferr
	}
	localURL := fmt.Sprintf("http://%s/", bound)
	slog.Info("remote serve: ready", "host", hostID, "workspace", workspace, "addr", res.State.Addr, "reused", res.Reused, "elapsed_ms", time.Since(ensureStart).Milliseconds())
	View := RemoteServerView{HostID: hostID, Workspace: workspace, State: "ready", LocalURL: localURL, InstanceID: RemoteServeInstanceID(res.State)}
	if !m.publishServerIfCurrent(hostID, mh, View, res.Token, res.State.Addr) {
		_ = c.Forwards().Remove(ServeForwardName(workspace))
		return RemoteServerView{}, "", fmt.Errorf("host %q connection was replaced", hostID)
	}
	return m.finishCredentialServe(opCtx, c, mh, hostID, workspace, View, res.Token, res, entry.CredentialProxyEnabled())
}

func RemoteServeInstanceID(state bootstrap.ServeState) string {
	if state.PID == 0 && state.StartedAt == 0 && strings.TrimSpace(state.Addr) == "" {
		return ""
	}
	return fmt.Sprintf("%d:%d:%s", state.PID, state.StartedAt, strings.TrimSpace(state.Addr))
}

func ConfiguredRemoteHost(hostID string) (config.RemoteHostEntry, error) {
	cfg, err := config.Load()
	if err != nil {
		return config.RemoteHostEntry{}, err
	}
	entry, ok := cfg.RemoteHost(hostID)
	if !ok {
		return config.RemoteHostEntry{}, fmt.Errorf("remote host %q is no longer configured", hostID)
	}
	return entry, nil
}

func (m *Manager) credentialOptions(c SSHClient, hostID, workspace string, entry config.RemoteHostEntry) (*bootstrap.CredentialProxyOptions, error) {
	if !entry.CredentialProxyEnabled() {
		return nil, nil
	}
	return m.CredentialProxySetup(c, hostID, workspace)
}

// readyServeReusable validates the serve forward and credential channel.
// Config read failures fail closed into the full ensure path.
func (m *Manager) readyServeReusable(Ctx context.Context, c SSHClient, mh *ManagedHost, hostID, workspace string, View RemoteServerView, Token, Addr string) bool {
	if View.State != "ready" || View.LocalURL == "" || Token == "" || Addr == "" ||
		!HasUsableServeForward(c.Forwards().List(), ServeForwardName(workspace), Addr, View.LocalURL) ||
		!ServeTunnelAlive(Ctx, View.LocalURL) {
		return false
	}
	cfg, err := config.Load()
	if err != nil {
		return false
	}
	host, ok := cfg.RemoteHost(hostID)
	if !ok || !host.CredentialProxyEnabled() {
		return true
	}
	port, hasForward := CredentialForwardPort(c, hostID)
	healedPort := int(mh.CredPort.Load())
	if !hasForward || healedPort != port || ProbeReverseTunnel(c, port) != nil {
		log.Printf("[remote] EnsureServer: FAST-REUSE blocked (credential channel) host=%s ws=%s port=%d has=%v healedPort=%d", hostID, workspace, port, hasForward, healedPort)
		return false
	}
	return true
}

// healCredentialChannel runs after ensure when the forward is live. A reconnect
// can move its remote port, so heal every tracked workspace config before any
// Serve reloads providers, then verify the channel before recording the port.
func (m *Manager) healCredentialChannel(Ctx context.Context, c SSHClient, mh *ManagedHost, hostID, workspace, base, Token string, res bootstrap.Result) error {
	port, has := CredentialForwardPort(c, hostID)
	if !has {
		return fmt.Errorf("credential proxy: reverse tunnel is not available")
	}
	// The tunnel secret rotates on every SSH reconnection even when the remote
	// port is reused, and a running serve keeps validating the previous Token
	// until its providers are rebuilt from the healed disk config. So heal the
	// tracked configs and reload unconditionally: both steps are idempotent,
	// and skipping the config heal on a same-port rebind leaves every model
	// call failing with "invalid credential proxy token".
	if int(mh.CredPort.Load()) != port || res.CredentialConfigChanged {
		log.Printf("[remote] EnsureServer: cred port drift host=%s old=%d new=%d configChanged=%v -> healing serve credentials", hostID, mh.CredPort.Load(), port, res.CredentialConfigChanged)
	} else {
		log.Printf("[remote] EnsureServer: same cred port %d -> healing serve credentials (fresh tunnel secret)", port)
	}
	workspaces := m.TrackedCredentialWorkspaces(hostID, workspace)
	// base+Token covers the Serve ensured by this round even if it has not
	// reached the registry yet; tracked peers are reloaded alongside it.
	if err := HealCredentialConfigsBeforeReload(Ctx, workspaces,
		func(workspace string) (*bootstrap.CredentialProxyOptions, error) {
			return m.CredentialProxySetup(c, hostID, workspace)
		},
		func(Ctx context.Context, opts *bootstrap.CredentialProxyOptions) error {
			_, err := bootstrap.HealCredentialProvider(Ctx, c, opts)
			return err
		},
		func() bool { return m.ReloadServeProviders(Ctx, mh, hostID, workspace, base, Token) },
	); err != nil {
		return err
	}
	if perr := ProbeReverseTunnel(c, port); perr != nil {
		log.Printf("[remote] EnsureServer: reverse probe FAILED host=%s ws=%s port=%d err=%v", hostID, workspace, port, perr)
		return fmt.Errorf("credential proxy: reverse tunnel health check: %w", perr)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hosts[hostID] != mh {
		return fmt.Errorf("host %q connection was replaced", hostID)
	}
	mh.CredPort.Store(int64(port))
	return nil
}

// ServeTunnelAlive probes the local serve forward: any HTTP response —
// the remote serve behind it are answering.
func ServeTunnelAlive(Ctx context.Context, localURL string) bool {
	probeCtx, Cancel := context.WithTimeout(Ctx, 2*time.Second)
	defer Cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, ServeURL(localURL, "/"), nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return true
}

func (m *Manager) StopServer(hostID, workspace string) error {
	mh := m.managed(hostID)
	if mh == nil || mh.Client == nil {
		return fmt.Errorf("host %q is not connected", hostID)
	}
	mh.ServeMu.Lock()
	defer mh.ServeMu.Unlock()
	if !m.IsCurrent(hostID, mh) {
		return fmt.Errorf("host %q connection was replaced", hostID)
	}
	c := mh.Client
	m.mu.Lock()
	_, tracked := mh.Serves[workspace]
	m.mu.Unlock()
	if !tracked {
		return fmt.Errorf("host %q has no managed server for workspace %q", hostID, workspace)
	}
	opCtx, Cancel := ManagedOperationContext(context.Background(), mh)
	defer Cancel()
	if err := m.stopServe(opCtx, c, workspace); err != nil {
		return err
	}
	// Tear down the local serve tunnel so a stale forward can't linger.
	_ = c.Forwards().Remove(ServeForwardName(workspace))
	View := RemoteServerView{HostID: hostID, Workspace: workspace, State: "stopped"}
	m.publishServerIfCurrent(hostID, mh, View, "", "")
	return nil
}

// managed returns the managed host record for hostID, or nil.
func (m *Manager) managed(hostID string) *ManagedHost {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hosts[hostID]
}

func (m *Manager) ServerStatus(hostID, workspace string) RemoteServerView {
	m.mu.Lock()
	defer m.mu.Unlock()
	if mh := m.hosts[hostID]; mh != nil {
		if e := mh.Serves[workspace]; e != nil {
			return e.View
		}
	}
	return RemoteServerView{HostID: hostID, Workspace: workspace, State: "stopped"}
}

// ServeSnapshot is the read-only resolution for callers that want to talk to
// an already-running serve without waking one: it returns the registry's View
// and Token only when the recorded state is ready with a usable URL. Query
// paths (session listing) must go through this — a full EnsureServer from a
// poll serializes behind tab bootstraps on the per-host lock and starves them.
func (m *Manager) ServeSnapshot(hostID, workspace string) (RemoteServerView, string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mh := m.hosts[hostID]
	if mh == nil {
		return RemoteServerView{}, "", false
	}
	e := mh.Serves[workspace]
	if e == nil || e.View.State != "ready" || e.View.LocalURL == "" || e.Token == "" {
		return RemoteServerView{}, "", false
	}
	return e.View, e.Token, true
}

func (m *Manager) ServerLogs(Ctx context.Context, hostID, workspace string, tailLines int) (string, error) {
	m.mu.Lock()
	mh := m.hosts[hostID]
	tracked := false
	if mh != nil {
		_, tracked = mh.Serves[workspace]
	}
	m.mu.Unlock()
	if mh == nil || mh.Client == nil {
		return "", fmt.Errorf("host %q is not connected", hostID)
	}
	if !tracked {
		return "", fmt.Errorf("host %q has no managed server for workspace %q", hostID, workspace)
	}
	opCtx, Cancel := ManagedOperationContext(Ctx, mh)
	defer Cancel()
	var sb strings.Builder
	if err := m.serveLogs(opCtx, mh.Client, workspace, tailLines, &sb); err != nil {
		return "", err
	}
	if !m.IsCurrent(hostID, mh) {
		return "", fmt.Errorf("host %q connection was replaced", hostID)
	}
	return sb.String(), nil
}

// CredentialProxySetup prepares local-proxy credential mode for one
// workspace: starts the desktop key holder, registers every tracked workspace
// against the desktop's current default model, and opens the reverse tunnel the
// remote serve will call through. The returned options are ready to hand to
// the bootstrap (BaseURL points at the tunnel's remote loopback port).
func (m *Manager) CredentialProxySetup(c SSHClient, hostID, workspace string) (*bootstrap.CredentialProxyOptions, error) {
	if m.credSeam == nil || m.credSeam.RegisterTrackedRoutes == nil {
		return nil, fmt.Errorf("credential proxy: app unavailable")
	}
	Token, model, kind, port, revision, err := m.credSeam.RegisterTrackedRoutes(hostID, workspace)
	if err != nil {
		return nil, err
	}
	info := credRouteInfo{Token: Token, model: model, kind: kind, port: port, revision: revision}
	remotePort, err := EnsureCredentialProxyForward(c, hostID, info.port)
	if err != nil {
		return nil, fmt.Errorf("credential proxy: reverse tunnel: %w", err)
	}
	return CredentialProxyBootstrapOptions(workspace, remotePort, info), nil
}


func EnsureCredentialProxyForward(c SSHClient, hostID string, desktopPort int) (int, error) {
	name := "cred-proxy:" + hostID
	target := fmt.Sprintf("127.0.0.1:%d", desktopPort)
	for _, f := range c.Forwards().List() {
		if f.Spec.Name == name && f.Spec.TargetAddr == target && f.Up {
			if port, ok := PortOfAddr(f.BoundAddr); ok {
				return port, nil
			}
		}
	}
	bound, err := c.Forwards().Replace(forward.Spec{
		Name:       name,
		Direction:  forward.Remote,
		BindAddr:   "127.0.0.1:0",
		TargetAddr: target,
	})
	if err != nil {
		return 0, err
	}
	port, ok := PortOfAddr(bound)
	if !ok {
		return 0, fmt.Errorf("reverse tunnel bound unexpected address %q", bound)
	}
	return port, nil
}

// CredentialForwardPort reports the remote-side port of the host's reverse
// credential forward, when one is up. This is the port the remote serve's
// provider config must point at.
func CredentialForwardPort(c SSHClient, hostID string) (int, bool) {
	name := "cred-proxy:" + hostID
	for _, f := range c.Forwards().List() {
		if f.Spec.Name == name && f.Up {
			if port, ok := PortOfAddr(f.BoundAddr); ok {
				return port, true
			}
		}
	}
	return 0, false
}

// ProbeReverseTunnel verifies the reverse credential channel end to end. The
// desktop cannot dial the remote-side loopback listener itself, so the probe
// rides the same SSH connection as a direct-tcpip channel — the remote sshd
// connects to its own 127.0.0.1:<port>, which forwards back through the
// tunnel to the desktop credential proxy. Any HTTP response to /healthz
// proves the whole chain; a refused dial or timeout means the channel the
// serve depends on is dead.
func ProbeReverseTunnel(c SSHClient, port int) error {
	type sshDialer interface{ SSH() (*ssh.Client, error) }
	d, ok := c.(sshDialer)
	if !ok {
		return errors.New("reverse probe: ssh client does not expose a raw connection")
	}
	cl, err := d.SSH()
	if err != nil {
		return fmt.Errorf("reverse probe: no ssh connection: %w", err)
	}
	conn, err := cl.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return fmt.Errorf("reverse probe: remote dial 127.0.0.1:%d: %w", port, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte("GET /healthz HTTP/1.1\r\nHost: 127.0.0.1\r\nConnection: close\r\n\r\n")); err != nil {
		return fmt.Errorf("reverse probe: write: %w", err)
	}
	statusLine, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return fmt.Errorf("reverse probe: read: %w", err)
	}
	if !strings.Contains(statusLine, "HTTP/") {
		return fmt.Errorf("reverse probe: non-HTTP response %q", strings.TrimSpace(statusLine))
	}
	return nil
}

// ReloadServeProviders asks every running serve on the host to rebuild its
// providers: POST /providers/reload rebinds the controller with the CURRENT
// model, re-reading the healed config. Needed after a reverse credential
// tunnel rebind — a reused serve otherwise keeps dialing the dead old port.
// workspace+extraBase+extraToken target the serve this ensure round just
// produced (the registry may not list it yet); registry entries cover the
// host's other workspaces, which share the same healed config. Returns false
// when any serve could not reload (busy turn, or a serve too old to know the
// endpoint): callers keep their heal gate closed so the next ensure retries.
func (m *Manager) ReloadServeProviders(Ctx context.Context, generation *ManagedHost, hostID, workspace, extraBase, extraToken string) bool {
	type target struct{ base, Token string }
	m.mu.Lock()
	mh := m.hosts[hostID]
	if mh == nil || mh != generation {
		m.mu.Unlock()
		return false
	}
	targets := make(map[string]target, len(mh.Serves)+1)
	for ws, e := range mh.Serves {
		if e != nil && e.View.LocalURL != "" && e.Token != "" {
			targets[ws] = target{e.View.LocalURL, e.Token}
		}
	}
	m.mu.Unlock()
	if extraBase != "" && extraToken != "" && workspace != "" {
		// The just-ensured serve takes precedence under its REAL workspace
		// key; drop any registry entry pointing at the same base so it is
		// not reloaded twice.
		targets[workspace] = target{extraBase, extraToken}
		for ws, t := range targets {
			if ws != workspace && t.base == extraBase {
				delete(targets, ws)
			}
		}
	}
	allOK := true
	for ws, t := range targets {
		jar, err := cookiejar.New(nil)
		if err != nil {
			allOK = false
			continue
		}
		Client := &http.Client{Jar: jar}
		callCtx, Cancel := context.WithTimeout(Ctx, RemoteProviderReloadTimeout)
		err = ServeHandshake(callCtx, Client, t.base, t.Token)
		if err == nil {
			err = ServePost(callCtx, Client, ServeURL(t.base, "/providers/reload"), nil)
		}
		Cancel()
		if err != nil && strings.Contains(err.Error(), "status 409") {
			err = m.CancelThenReload(Ctx, Client, t.base, t.Token)
		}
		if err != nil {
			log.Printf("[remote] reloadServeProviders: FAILED host=%s ws=%s err=%v", hostID, ws, err)
			allOK = false
			// Legacy Serves lack this route; replace them asynchronously because
			// EnsureServer currently holds ServeMu.
			if (strings.Contains(err.Error(), "status 404") || strings.Contains(err.Error(), "status 405")) && m.MarkCredFallback(hostID, ws) {
				log.Printf("[remote] reloadServeProviders: legacy serve -> replacing host=%s ws=%s", hostID, ws)
				safego.Go("remote.reloadServeProviders.replaceLegacy", func() {
					hostID, ws := hostID, ws
					if err := m.StopServer(hostID, ws); err != nil {
						log.Printf("[remote] reloadServeProviders: stop legacy serve failed host=%s ws=%s err=%v", hostID, ws, err)
					}
					if _, _, err := m.EnsureServer(context.Background(), hostID, ws); err != nil {
						// EnsureServer errors can carry credential-configuration context.
						// Keep logs useful for correlation without persisting that detail.
						log.Printf("[remote] reloadServeProviders: restart legacy serve failed host=%s ws=%s", hostID, ws)
					}
				})
			}
			continue
		}
	}
	return allOK
}

// CancelThenReload breaks the credential-heal deadlock: after tunnel drift a
// busy turn is already doomed against the stale port, so Cancel it and retry
// the provider rebuild with bounded backoff.
func (m *Manager) CancelThenReload(Ctx context.Context, Client *http.Client, base, Token string) error {
	log.Printf("[remote] reloadServeProviders: busy turn blocks reload -> canceling turn base=%s", base)
	cancelCtx, Cancel := context.WithTimeout(Ctx, 5*time.Second)
	cancelErr := ServePost(cancelCtx, Client, ServeURL(base, "/cancel"), nil)
	Cancel()
	if cancelErr != nil {
		log.Printf("[remote] reloadServeProviders: cancel busy turn FAILED err=%v", cancelErr)
	}
	jobsCtx, jobsCancel := context.WithTimeout(Ctx, 5*time.Second)
	jobsErr := CancelServeBackgroundJobs(jobsCtx, Client, base)
	jobsCancel()
	if jobsErr != nil {
		log.Printf("[remote] reloadServeProviders: cancel background jobs FAILED err=%v", jobsErr)
	}
	var err error
	for attempt := 1; attempt <= 3; attempt++ {
		timer := time.NewTimer(time.Duration(attempt) * time.Second)
		select {
		case <-Ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return Ctx.Err()
		case <-timer.C:
		}
		callCtx, callCancel := context.WithTimeout(Ctx, RemoteProviderReloadTimeout)
		err = ServeHandshake(callCtx, Client, base, Token)
		if err == nil {
			err = ServePost(callCtx, Client, ServeURL(base, "/providers/reload"), nil)
		}
		callCancel()
		if err == nil || !strings.Contains(err.Error(), "status 409") {
			return err
		}
	}
	return err
}

func CancelServeBackgroundJobs(Ctx context.Context, Client *http.Client, base string) error {
	Status, err := ServeGet(Ctx, Client, ServeURL(base, "/status?runtime=1"))
	if err != nil {
		return err
	}
	var payload struct {
		Jobs []struct {
			ID string `json:"id"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(Status, &payload); err != nil {
		return fmt.Errorf("decode serve jobs: %w", err)
	}
	ids := make([]string, 0, len(payload.Jobs))
	for _, job := range payload.Jobs {
		if id := strings.TrimSpace(job.ID); id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	body, err := json.Marshal(map[string]any{"ids": ids})
	if err != nil {
		return err
	}
	return ServePost(Ctx, Client, ServeURL(base, "/jobs/cancel"), body)
}

// MarkCredFallback rate-limits the legacy-serve replacement to at most one
// attempt every two minutes per host and workspace.
func (m *Manager) MarkCredFallback(hostID, workspace string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	mh := m.hosts[hostID]
	if mh == nil {
		return false
	}
	now := time.Now().Unix()
	if mh.CredFallbackAt == nil {
		mh.CredFallbackAt = map[string]int64{}
	}
	last := mh.CredFallbackAt[workspace]
	if last != 0 && now-last < 120 {
		return false
	}
	mh.CredFallbackAt[workspace] = now
	return true
}

func PortOfAddr(Addr string) (int, bool) {
	_, portStr, err := net.SplitHostPort(Addr)
	if err != nil {
		return 0, false
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 {
		return 0, false
	}
	return port, true
}

// TrackedCredentialWorkspaces lists the workspace plus every peer serve
// registered on the same host, sorted, for credProxy heal sweeps.

func (m *Manager) TrackedCredentialWorkspaces(hostID, workspace string) []string {
	workspaces := []string{workspace}
	m.mu.Lock()
	if managed := m.hosts[hostID]; managed != nil {
		peers := make([]string, 0, len(managed.Serves))
		for peer := range managed.Serves {
			if peer != workspace {
				peers = append(peers, peer)
			}
		}
		sort.Strings(peers)
		workspaces = append(workspaces, peers...)
	}
	m.mu.Unlock()
	return workspaces
}

// EnsureCredentialProxyForward opens (idempotently) the reverse tunnel: the
// REMOTE binds an ephemeral loopback port (avoids conflicts with stale
// listeners from half-dead sessions) and forwards back through SSH to the
// desktop proxy. Returns the actually bound remote port.

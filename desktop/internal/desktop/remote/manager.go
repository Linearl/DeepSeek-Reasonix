package desktopremote

// manager.go — tl2070 波2：Manager 具体核（连接/文件面/转发/
// serve 发布）+主机/凭据 helpers 自 main（remote_app.go）迁入。receivers
// 全部改 Manager；事件经 EventSink 接口回 main（main onStatus 是观测面）。

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/netclient"
	"reasonix/internal/remote"
	"reasonix/internal/remote/bootstrap"
	"reasonix/internal/remote/forward"
	"reasonix/internal/remote/sftpfs"
)
// 全部改 Manager；事件经 EventSink 接口回 main（main onStatus 是观测面）。

func ApplyRemoteConnectionError(View *RemoteConnectionStatusView, err error) {
	if err == nil {
		return
	}
	View.Error = err.Error()
	if View.State == "degraded" {
		return
	}
	details := &RemoteConnectionErrorDetailsView{Code: "connection_failed"}
	switch {
	case errors.Is(err, remote.ErrHostKeyMismatch):
		details.Code = "host_key_mismatch"
		var mismatch *remote.HostKeyMismatchError
		if errors.As(err, &mismatch) {
			details.PresentedSHA256 = mismatch.PresentedFingerprint
			details.KnownHostRecords = make([]RemoteKnownHostLocationView, 0, len(mismatch.Locations))
			for _, location := range mismatch.Locations {
				details.KnownHostRecords = append(details.KnownHostRecords, RemoteKnownHostLocationView{
					Path: location.Filename,
					Line: location.Line,
				})
			}
		}
	case errors.Is(err, remote.ErrAuthFailed):
		details.Code = "auth_failed"
	case errors.Is(err, remote.ErrHostKeyRejected):
		details.Code = "host_key_rejected"
	}
	View.ErrorDetails = details
}





























// ServeURLWithToken appends the one-shot Serve Token to the first-visit URL.
// The remote serve converts it to an HttpOnly cookie on the first request and
// redirects to a Token-free URL.
func ServeURLWithToken(localURL, Token string) string {
	if Token != "" && !strings.Contains(localURL, "token=") {
		return fmt.Sprintf("%s?token=%s", strings.TrimRight(localURL, "/"), Token)
	}
	return localURL
}





// ── Manager: concrete Kernel ──

type ManagedHost struct {
	Client         SSHClient
	Ctx            context.Context
	Cancel         context.CancelFunc
	Status         RemoteConnectionStatusView
	Serves         map[string]*ServeEntry  // per-workspace serve registry, keyed by the workspace string
	FpAnswer       chan bool               // TOFU resolution channel; non-nil while pending
	SecretAnswer     chan SecretAnswer // one-shot credential channel; non-nil while pending
	SecretPromptID string                  // opaque ID prevents a stale dialog resolving a later prompt
	VerifiedPeer   *RemoteFingerprintView  // authenticated target key; retained after pending UI clears
	ServeMu        sync.Mutex              // serializes EnsureServer/StopServer for this host
	// CredPort is the last healed reverse-tunnel port; 0 means unknown.
	// It is atomic because ensure and Status dispatch use different locks.
	CredPort atomic.Int64
	// CredFallbackAt throttles legacy-serve replacement per workspace.
	CredFallbackAt map[string]int64
	CredWatch      credentialWatchdog
}

// ServeEntry is one workspace's serve registration: the published View (with
// its loopback tunnel URL), the auth Token for that serve, and the remote
// bind address the forward targets (kept so a ready entry can be revalidated
// without a fresh ensure round trip).
type ServeEntry struct {
	View  RemoteServerView
	Token string
	Addr  string
}

type SecretAnswer struct {
	Secret string
	Accept bool
}

type SSHClient interface {
	bootstrap.Conn
	Start(context.Context) error
	Close() error
	Subscribe(func(remote.StatusEvent)) func()
	Forwards() *forward.Set
	// DirPage/DirPageClose back the paged explorer listing (tl2188r5 S1
	// 策略面). The supervised client owns the per-dir pager registry — its
	// lifecycle (reconnect teardown) is exactly the pager lifecycle.
	DirPage(ctx context.Context, dir string, max int) ([]sftpfs.Entry, bool, error)
	DirPageClose(dir string)
	// KillerDirDeadline reports a live tl2188r6 verdict for dir: the server
	// killed the pager's own SFTP channel on first touch of that directory.
	// Shared-handle callers consult it BEFORE issuing OPENDIR on the shared
	// session — that session serves every other directory and the workspace
	// surface, and the server-side crash takes the whole channel with it.
	KillerDirDeadline(dir string) (time.Time, bool)
}

// remoteListPageSize is the explorer listing page (tl2188r5 S1). Aligned with
// the frontend's REMOTE_TREE_CHUNK_SIZE (tl2199r2 paint blocks, 400) so one
// wire page lands as one paint block. A page is a 1-4 READDIR burst on the
// wire — orders of magnitude below the sustained 745-request burst the UGREEN
// NAS punishes with a session kill (双路取证定谳 20261214).
const remoteListPageSize = 400

type Manager struct {
	sink EventSink

	// credSeam carries the credProxy-domain capabilities (SwitchModel /
	// RegisterTrackedRoutes); wired by the main App via SetCredentialProxySeam.
	credSeam *CredentialProxySeam
	// productVersion reports the desktop build version stamped into serve
	// bootstraps; wired by the main App (main package version var).
	productVersion func() string

	mu    sync.Mutex
	hosts map[string]*ManagedHost

	newClient         func(remote.Options) (SSHClient, error)
	ensureServe       func(context.Context, bootstrap.Conn, bootstrap.Options) (bootstrap.Result, error)
	stopServe         func(context.Context, bootstrap.Conn, string) error
	serveLogs         func(context.Context, bootstrap.Conn, string, int, *strings.Builder) error
	localBinary       func() string
	fetchRemoteBinary func(context.Context, string, string, string) ([]byte, error)
	promptGate        chan struct{}
	promptSeq         uint64
}

// SetCredentialProxySeam wires the credProxy seam (main App; NewApp 与测试
// helper 双点装配).
func (m *Manager) SetCredentialProxySeam(seam *CredentialProxySeam) { m.credSeam = seam }

// SetProductVersion wires the desktop build version source.
func (m *Manager) SetProductVersion(fn func() string) {
	if fn != nil {
		m.productVersion = fn
	}
}

func (m *Manager) productVersionOrDefault() string {
	if m.productVersion != nil {
		return m.productVersion()
	}
	return "dev"
}

func NewManager(sink EventSink) *Manager {
	return &Manager{
		sink:  sink,
		hosts: map[string]*ManagedHost{},
		newClient: func(opts remote.Options) (SSHClient, error) {
			return remote.New(opts)
		},
		ensureServe: bootstrap.EnsureServe,
		stopServe:   bootstrap.Stop,
		serveLogs: func(Ctx context.Context, conn bootstrap.Conn, workspace string, n int, out *strings.Builder) error {
			return bootstrap.Logs(Ctx, conn, workspace, n, out)
		},
		localBinary:       DesktopCLIBinaryPath,
		fetchRemoteBinary: DownloadRemoteCLIBinary,
		promptGate:        make(chan struct{}, 1),
	}
}

func (m *Manager) Hosts() ([]RemoteHostView, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	out := make([]RemoteHostView, 0, len(cfg.Remote.Hosts))
	for _, h := range cfg.Remote.Hosts {
		out = append(out, HostEntryToView(h))
	}
	return out, nil
}

func (m *Manager) AddHost(in RemoteHostInput) (RemoteHostView, error) {
	var entry config.RemoteHostEntry
	if err := config.EditUserConfigWithCredentials(func(c *config.Config) ([]config.CredentialChange, error) {
		entry = InputToHostEntry(in)
		if existing, ok := c.RemoteHost(entry.Name); ok {
			PreserveRemoteHostHiddenFields(&entry, existing)
			if in.PreserveExistingSettings {
				PreserveRemoteHostImportSettings(&entry, existing)
			}
		}
		changes, removals := ApplyRemoteCredentialInput(&entry, in)
		if err := c.UpsertRemoteHost(entry); err != nil {
			return nil, err
		}
		return append(changes, config.UnusedGeneratedRemoteCredentialChanges(c, removals)...), nil
	}); err != nil {
		return RemoteHostView{}, err
	}
	return HostEntryToView(entry), nil
}

func (m *Manager) UpdateHost(id string, in RemoteHostInput) (RemoteHostView, error) {
	var merged config.RemoteHostEntry
	if err := config.EditUserConfigWithCredentials(func(c *config.Config) ([]config.CredentialChange, error) {
		entry := InputToHostEntry(in)
		entry.Name = id
		if existing, ok := c.RemoteHost(id); ok {
			PreserveRemoteHostHiddenFields(&entry, existing)
		}
		changes, removals := ApplyRemoteCredentialInput(&entry, in)
		merged = entry
		if err := c.UpsertRemoteHost(entry); err != nil {
			return nil, err
		}
		return append(changes, config.UnusedGeneratedRemoteCredentialChanges(c, removals)...), nil
	}); err != nil {
		return RemoteHostView{}, err
	}
	if !merged.CredentialProxyEnabled() {
		m.mu.Lock()
		mh := m.hosts[id]
		m.mu.Unlock()
		if mh != nil {
			mh.CredWatch.stop()
		}
	}
	return HostEntryToView(merged), nil
}

func (m *Manager) RemoveHost(id string) error {
	_ = m.Disconnect(id)
	removed := false
	if err := config.EditUserConfigWithCredentials(func(c *config.Config) ([]config.CredentialChange, error) {
		var removals []string
		if existing, ok := c.RemoteHost(id); ok {
			for _, key := range []string{existing.PasswordEnv, existing.PassphraseEnv} {
				if config.IsGeneratedRemoteCredential(id, key) {
					removals = append(removals, key)
				}
			}
		}
		removed = c.RemoveRemoteHost(id)
		return config.UnusedGeneratedRemoteCredentialChanges(c, removals), nil
	}); err != nil {
		return err
	}
	if !removed {
		return fmt.Errorf("no remote host named %q", id)
	}
	return nil
}

func (m *Manager) ScanSSHConfig() ([]RemoteHostInput, error) {
	src, err := remote.LoadUserSSHConfig()
	if err != nil {
		return nil, err
	}
	// Non-nil so Wails encodes an empty result as [] (not null), which the React
	// import page iterates safely.
	out := []RemoteHostInput{}
	for _, cand := range src.Aliases() {
		out = append(out, RemoteHostInput{
			Label:                    cand.Alias,
			Host:                     cand.Alias,
			Port:                     0,
			UseSSHConfig:             true,
			PreserveExistingSettings: true,
		})
	}
	return out, nil
}

func (m *Manager) Connect(hostID string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	sshCfg, err := remote.LoadUserSSHConfig()
	if err != nil {
		return fmt.Errorf("load SSH config: %w", err)
	}
	host, err := remote.ResolveHost(cfg, hostID, sshCfg)
	if err != nil {
		return err
	}

	resolvedJumps, err := remote.ResolveJumpHosts(cfg, host.ProxyJump, sshCfg)
	if err != nil {
		return err
	}

	// Honor the user's proxy settings for the SSH dial, same as the CLI.
	dialer, derr := netclient.NewStreamDialer(cfg.NetworkProxySpec())
	if derr != nil {
		return fmt.Errorf("remote: network proxy is misconfigured: %w", derr)
	}

	hostCtx, Cancel := context.WithCancel(context.Background())
	mh := &ManagedHost{
		Ctx: hostCtx, Cancel: Cancel,
		Status: RemoteConnectionStatusView{HostID: hostID, State: "connecting"},
		Serves: map[string]*ServeEntry{}, CredFallbackAt: map[string]int64{},
	}
	secretPrompt := m.SecretPrompt(hostID, mh)
	auth := DesktopAuthForHost(host, secretPrompt)
	jumpHosts := make([]remote.JumpHostOptions, 0, len(resolvedJumps))
	for _, jump := range resolvedJumps {
		jumpHosts = append(jumpHosts, remote.JumpHostOptions{Host: jump, Auth: DesktopAuthForHost(jump, secretPrompt)})
	}
	policy := &remote.HostKeyPolicy{
		Prompt: m.HostKeyPrompt(hostID, mh),
		Verified: func(q remote.HostKeyQuestion) {
			if q.Host != host.Label() {
				return // a ProxyJump identity is not the target identity
			}
			m.mu.Lock()
			if m.hosts[hostID] == mh {
				mh.VerifiedPeer = &RemoteFingerprintView{
					HostID: hostID, Address: q.Address, KeyType: q.KeyType, SHA256: q.Fingerprint,
				}
			}
			m.mu.Unlock()
		},
	}
	Client, err := m.newClient(remote.Options{
		Host: host, Auth: auth, JumpHosts: jumpHosts, HostKeys: policy, Dialer: dialer,
	})
	if err != nil {
		Cancel()
		return err
	}
	mh.Client = Client

	// Insert a fully-populated generation atomically. A stopped generation is
	// replaceable; active/connecting generations make Connect idempotent.
	var replaced *ManagedHost
	m.mu.Lock()
	if existing := m.hosts[hostID]; existing != nil && existing.Status.State != "stopped" {
		m.mu.Unlock()
		Cancel()
		_ = Client.Close()
		return nil // already connecting/connected
	}
	replaced = m.hosts[hostID]
	m.hosts[hostID] = mh
	m.mu.Unlock()
	CloseManagedHost(replaced)

	Client.Subscribe(func(ev remote.StatusEvent) { m.OnClientStatus(hostID, mh, ev) })

	go func() {
		if err := Client.Start(hostCtx); err != nil {
			// Keep the stopped generation and its user-visible error. The next
			// Connect atomically replaces it with a fresh Client.
			Cancel()
			_ = Client.Close()
			return
		}
		m.applyConfiguredForwards(hostID, mh, cfg)
	}()
	return nil
}

func DesktopAuthForHost(host remote.ResolvedHost, prompt remote.SecretPrompt) remote.AuthOptions {
	auth := remote.AuthOptions{SecretPrompt: prompt}
	if host.PassphraseEnv != "" {
		env := host.PassphraseEnv
		auth.Passphrase = func() (string, error) { return config.ResolveCredential(env).Value, nil }
	}
	if host.PasswordEnv != "" {
		env := host.PasswordEnv
		auth.Password = func() (string, error) { return config.ResolveCredential(env).Value, nil }
	}
	return auth
}

func (m *Manager) applyConfiguredForwards(hostID string, mh *ManagedHost, cfg *config.Config) {
	entry, ok := cfg.RemoteHost(hostID)
	if !ok || !m.IsCurrent(hostID, mh) {
		return
	}
	for _, f := range entry.Forwards {
		dir := forward.Local
		if strings.EqualFold(f.Type, "remote") {
			dir = forward.Remote
		}
		_, _ = mh.Client.Forwards().Add(forward.Spec{Direction: dir, BindAddr: DesktopNormalizeBind(f.Bind), TargetAddr: f.Target})
	}
	m.emitForwardsFor(hostID, mh)
}

func (m *Manager) Disconnect(hostID string) error {
	m.mu.Lock()
	mh := m.hosts[hostID]
	delete(m.hosts, hostID)
	var answer chan bool
	var secretAnswerCh chan SecretAnswer
	if mh != nil {
		answer = mh.FpAnswer
		mh.FpAnswer = nil
		secretAnswerCh = mh.SecretAnswer
		mh.SecretAnswer = nil
		mh.SecretPromptID = ""
	}
	if mh != nil && m.sink != nil {
		m.sink.OnStatus(RemoteConnectionStatusView{HostID: hostID, State: "stopped"})
	}
	m.mu.Unlock()
	if mh == nil {
		return nil
	}
	if answer != nil {
		select {
		case answer <- false:
		default:
		}
	}
	if secretAnswerCh != nil {
		select {
		case secretAnswerCh <- SecretAnswer{}:
		default:
		}
	}
	CloseManagedHost(mh)
	return nil
}

func CloseManagedHost(mh *ManagedHost) {
	if mh == nil {
		return
	}
	mh.CredWatch.stop()
	if mh.Cancel != nil {
		mh.Cancel()
	}
	if mh.Client != nil {
		_ = mh.Client.Close()
	}
}

func (m *Manager) Statuses() []RemoteConnectionStatusView {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]RemoteConnectionStatusView, 0, len(m.hosts))
	for _, mh := range m.hosts {
		out = append(out, mh.Status)
	}
	return out
}

func (m *Manager) ResolveHostKey(hostID string, accept bool) error {
	m.mu.Lock()
	mh := m.hosts[hostID]
	var ch chan bool
	if mh != nil {
		ch = mh.FpAnswer
	}
	m.mu.Unlock()
	if ch == nil {
		return fmt.Errorf("no pending host key confirmation for %q", hostID)
	}
	select {
	case ch <- accept:
		return nil
	default:
		return fmt.Errorf("host key confirmation already resolved for %q", hostID)
	}
}

func (m *Manager) ResolveSecret(hostID, promptID, secret string, accept bool) error {
	m.mu.Lock()
	mh := m.hosts[hostID]
	var ch chan SecretAnswer
	if mh != nil && mh.SecretPromptID == promptID {
		ch = mh.SecretAnswer
	}
	m.mu.Unlock()
	if ch == nil {
		return fmt.Errorf("no pending SSH credential prompt for %q", hostID)
	}
	select {
	case ch <- SecretAnswer{Secret: secret, Accept: accept}:
		return nil
	default:
		return fmt.Errorf("SSH credential prompt already resolved for %q", hostID)
	}
}

// hostKeyPrompt returns a HostKeyPrompt that surfaces the fingerprint as a
// pending_hostkey Status and blocks on the answer channel until the UI calls
// ConfirmRemoteHostKey.
func (m *Manager) HostKeyPrompt(hostID string, generation *ManagedHost) remote.HostKeyPrompt {
	return func(Ctx context.Context, q remote.HostKeyQuestion) (bool, error) {
		// The frontend presents one global TOFU dialog. Serialize prompts so two
		// simultaneous first-seen hosts cannot overwrite one another in the UI.
		select {
		case m.promptGate <- struct{}{}:
			defer func() { <-m.promptGate }()
		case <-Ctx.Done():
			return false, Ctx.Err()
		}
		answer := make(chan bool, 1)
		m.mu.Lock()
		mh := m.hosts[hostID]
		if mh != generation {
			m.mu.Unlock()
			return false, fmt.Errorf("host %q connection was replaced", hostID)
		}
		mh.FpAnswer = answer
		fp := &RemoteFingerprintView{HostID: hostID, Address: q.Address, KeyType: q.KeyType, SHA256: q.Fingerprint}
		mh.Status = RemoteConnectionStatusView{HostID: hostID, State: "pending_hostkey", Fingerprint: fp}
		Status := mh.Status
		if m.sink != nil {
			m.sink.OnStatus(Status)
		}
		m.mu.Unlock()
		defer func() {
			m.mu.Lock()
			if m.hosts[hostID] == generation && generation.FpAnswer == answer {
				generation.FpAnswer = nil
			}
			m.mu.Unlock()
		}()

		select {
		case ok := <-answer:
			return ok, nil
		case <-Ctx.Done():
			return false, Ctx.Err()
		case <-time.After(2 * time.Minute):
			return false, fmt.Errorf("host key confirmation timed out")
		}
	}
}

// secretPrompt surfaces a password/passphrase request as a global desktop
// dialog. Prompt metadata may be emitted, but the entered secret only crosses
// the one-shot answer channel and AuthOptions' in-memory reconnect cache.
func (m *Manager) SecretPrompt(hostID string, generation *ManagedHost) remote.SecretPrompt {
	return func(Ctx context.Context, kind remote.SecretKind, host, identityFile string) (string, error) {
		select {
		case m.promptGate <- struct{}{}:
			defer func() { <-m.promptGate }()
		case <-Ctx.Done():
			return "", Ctx.Err()
		}

		answer := make(chan SecretAnswer, 1)
		m.mu.Lock()
		mh := m.hosts[hostID]
		if mh != generation {
			m.mu.Unlock()
			return "", fmt.Errorf("host %q connection was replaced", hostID)
		}
		m.promptSeq++
		promptID := fmt.Sprintf("ssh-secret-%d", m.promptSeq)
		mh.SecretAnswer = answer
		mh.SecretPromptID = promptID
		identity := ""
		if strings.TrimSpace(identityFile) != "" {
			identity = filepath.Base(identityFile)
		}
		prompt := &RemoteSecretPromptView{PromptID: promptID, HostID: hostID, Host: host, Kind: kind.String(), Identity: identity}
		mh.Status = RemoteConnectionStatusView{HostID: hostID, State: "pending_secret", SecretPrompt: prompt}
		Status := mh.Status
		if m.sink != nil {
			m.sink.OnStatus(Status)
		}
		m.mu.Unlock()
		defer func() {
			m.mu.Lock()
			if m.hosts[hostID] == generation && generation.SecretAnswer == answer {
				generation.SecretAnswer = nil
				generation.SecretPromptID = ""
			}
			m.mu.Unlock()
		}()

		select {
		case response := <-answer:
			if !response.Accept {
				return "", fmt.Errorf("remote: %s prompt canceled", kind)
			}
			return response.Secret, nil
		case <-Ctx.Done():
			return "", Ctx.Err()
		case <-time.After(2 * time.Minute):
			return "", fmt.Errorf("remote: %s prompt timed out", kind)
		}
	}
}

func (m *Manager) OnClientStatus(hostID string, generation *ManagedHost, ev remote.StatusEvent) {
	if ev.Status == remote.StatusIdle {
		return
	}
	View := RemoteConnectionStatusView{
		HostID:  hostID,
		State:   StatusString(ev.Status),
		Attempt: ev.Attempt,
	}
	if ev.Err != nil {
		ApplyRemoteConnectionError(&View, ev.Err)
	}
	m.mu.Lock()
	mh := m.hosts[hostID]
	if mh != generation {
		m.mu.Unlock()
		return
	}
	// Preserve a pending modal that a separate prompt goroutine set.
	if (mh.Status.State == "pending_hostkey" || mh.Status.State == "pending_secret") && View.State == "connecting" {
		m.mu.Unlock()
		return
	}
	mh.Status = View
	if View.State == "connected" {
		// Reconnects rebind the reverse forward, so force the next ensure to
		// heal the new credential channel while m.Mu is already held.
		mh.CredPort.Store(0)
	}
	if m.sink != nil {
		m.sink.OnStatus(View)
	}
	m.mu.Unlock()
}

func (m *Manager) IsCurrent(hostID string, generation *ManagedHost) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hosts[hostID] == generation
}

func (m *Manager) Client(hostID string) SSHClient {
	m.mu.Lock()
	defer m.mu.Unlock()
	if mh := m.hosts[hostID]; mh != nil {
		return mh.Client
	}
	return nil
}

func (m *Manager) fs(Ctx context.Context, hostID string) (SSHClient, error) {
	c := m.Client(hostID)
	if c == nil {
		return nil, fmt.Errorf("host %q is not connected", hostID)
	}
	return c, nil
}

func (m *Manager) ListDir(Ctx context.Context, hostID, path string) ([]RemoteDirEntry, error) {
	start := time.Now()
	// tl2188r3: the explorer surface previously ran listings with no bound at
	// all (bootContext) — a wedged-but-alive transfer pinned the tree
	// forever. The same generous bound as the workspace surface applies: slow
	// transfers complete, interrupted ones deliver their prefix, and a dead
	// transport is still torn down by keepalive/heal, not by this deadline.
	ctx, cancel := context.WithTimeout(Ctx, workspaceListTimeout)
	defer cancel()
	Ctx = ctx
	c, err := m.fs(Ctx, hostID)
	if err != nil {
		remoteFileOpLog("list_dir", hostID, path, start, err)
		return nil, err
	}
	// tl2188r6: a directory with a live killer verdict never reaches the
	// shared session. This un-paged path lists through WithSFTP — the ONE
	// sftp channel every other directory and the workspace surface share —
	// and the server-side crash on these paths takes that channel down,
	// which is precisely the heal → reconnect → refresh-all → re-list fuel
	// behind the R4 loop. Fail fast with the same readable error the paged
	// path reports; no wire, no heal, no reconnect.
	if _, killed := c.KillerDirDeadline(path); killed {
		err := remote.ErrDirListingUnavailable
		remoteFileOpLog("list_dir", hostID, path, start, err)
		return nil, err
	}
	// tl2188: WithSFTP heals the stale-session failure mode — a server-side
	// SFTP subsystem kill poisons the shared handle ("connection lost: EOF"
	// at elapsed_ms=0); WithSFTP rebuilds the connection and retries once
	// before this becomes a user-visible error card.
	var entries []sftpfs.Entry
	err = c.WithSFTP(Ctx, func(fsys *sftpfs.FS) (err error) {
		entries, err = fsys.List(Ctx, path)
		return err
	})
	partial := errors.Is(err, sftpfs.ErrPartial)
	if err != nil && !partial {
		// tl2167: this is the ReadDir failure behind "加载失败: connection
		// lost: EOF" — previously silent in desktop.log.
		remoteFileOpLog("list_dir", hostID, path, start, err)
		return nil, err
	}
	// tl2188r3: an interrupted listing (navigation cancel, deadline) is
	// delivered as the received prefix instead of an error card, with the
	// partial/large forms observable in desktop.log.
	remoteListObsLog("list_dir", hostID, path, start, len(entries), partial)
	out := make([]RemoteDirEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, RemoteDirEntry{
			Name: e.Name, Path: e.Path, IsDir: e.IsDir,
			Size: e.Size, MtimeUnix: e.ModTime, Symlink: e.Symlink,
		})
	}
	return out, nil
}

// ListDirPage delivers one page of the paged listing for path (tl2188r5 S1
// 策略面 — the explorer's primary listing surface). The pager state (SFTP
// subsystem session + dir handle) lives in the supervised client; this method
// is a stateless per-call shim: fetch a page, map entries, report done.
//
// Timeout posture (R3 contract preserved): each page request runs under the
// same generous workspaceListTimeout — slow pages complete, interrupted pages
// deliver their prefix, and a dead transport is still torn down by
// keepalive/heal, not by this deadline. The deadline is 兜底 only; the
// strategy is the page size (验收口径 3: 超时上调只兜底).
func (m *Manager) ListDirPage(Ctx context.Context, hostID, path string) (RemoteDirPageView, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(Ctx, workspaceListTimeout)
	defer cancel()
	c, err := m.fs(ctx, hostID)
	if err != nil {
		remoteFileOpLog("list_dir_page", hostID, path, start, err)
		return RemoteDirPageView{}, err
	}
	entries, done, err := c.DirPage(ctx, path, remoteListPageSize)
	if err != nil {
		// Page failures return to the caller (frontend retry re-arms a fresh
		// pager) — deliberately NOT routed through the shared-handle heal
		// cycle: the pager failure must not become reconnect-storm fuel
		// (tl2188r4 C1/C2 lessons; S2 breaker still guards shared-handle ops).
		remoteFileOpLog("list_dir_page", hostID, path, start, err)
		return RemoteDirPageView{}, err
	}
	remoteListObsLog("list_dir_page", hostID, path, start, len(entries), !done)
	out := make([]RemoteDirEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, RemoteDirEntry{
			Name: e.Name, Path: e.Path, IsDir: e.IsDir,
			Size: e.Size, MtimeUnix: e.ModTime, Symlink: e.Symlink,
		})
	}
	return RemoteDirPageView{Entries: out, Done: done}, nil
}

// CloseDirListing retires the per-dir pager when the frontend collapses the
// dir or navigates away — releases the server-side dir handle and the pager
// session without waiting for the idle/GC path.
func (m *Manager) CloseDirListing(hostID, path string) {
	if c := m.Client(hostID); c != nil {
		c.DirPageClose(path)
	}
}

func (m *Manager) ReadFile(Ctx context.Context, hostID, path string) (RemoteFilePreview, error) {
	start := time.Now()
	c, err := m.fs(Ctx, hostID)
	if err != nil {
		remoteFileOpLog("read_file", hostID, path, start, err)
		return RemoteFilePreview{}, err
	}
	var prev RemoteFilePreview
	err = c.WithSFTP(Ctx, func(fsys *sftpfs.FS) error {
		prev, err = readFilePreview(Ctx, fsys, path)
		return err
	})
	if err != nil {
		remoteFileOpLog("read_file", hostID, path, start, err)
		return RemoteFilePreview{Path: path, Err: err.Error()}, nil
	}
	return prev, nil
}

// readFilePreview is one ReadFile attempt: stat + tl2167 media gate + capped
// read + text pipeline. Errors return through both results so the WithSFTP
// wrapper (tl2188) can classify stale-session failures and retry the whole
// attempt; prev.Err carries the same text for the inline preview error card.
func readFilePreview(ctx context.Context, fsys *sftpfs.FS, path string) (RemoteFilePreview, error) {
	st, err := fsys.Stat(ctx, path)
	if err != nil {
		return RemoteFilePreview{Path: path, Err: err.Error()}, err
	}
	// tl2167 explorer media preview: extension allow-list + byte cap + magic
	// gate (fileops_media_tl2167.go). A renamed binary that fails the magic
	// check falls back to the text pipeline below, and an over-cap file
	// reports MediaTooLarge instead of buffering.
	if kindName, mime := remoteMediaKind(path); kindName != "" {
		mediaCap := DefaultRemoteMediaMaxBytes
		if mime == "image/svg+xml" {
			mediaCap = remoteSVGMaxBytes
		}
		if st.Size > mediaCap {
			return RemoteFilePreview{Path: path, Size: st.Size, MtimeUnix: st.ModTime, Binary: true, Kind: kindName, Mime: mime, MediaTooLarge: true}, nil
		}
		data, truncated, _, rerr := fsys.ReadFile(ctx, path, mediaCap)
		if rerr != nil {
			return RemoteFilePreview{Path: path, Err: rerr.Error()}, rerr
		}
		if truncated {
			return RemoteFilePreview{Path: path, Size: st.Size, MtimeUnix: st.ModTime, Binary: true, Kind: kindName, Mime: mime, MediaTooLarge: true}, nil
		}
		if validateRemoteImageBytes(mime, data) {
			return RemoteFilePreview{
				Path: path, Size: st.Size, MtimeUnix: st.ModTime,
				Kind: kindName, Mime: mime, MediaBytes: data,
			}, nil
		}
		// Magic mismatch: fall through to the text pipeline — the file shows
		// as text/binary like before instead of impersonating an image.
	}
	data, truncated, kind, err := fsys.ReadFile(ctx, path, 0)
	if err != nil {
		return RemoteFilePreview{Path: path, Err: err.Error()}, err
	}
	binary := kind != 0 // sftpfs.KindText == 0
	prev := RemoteFilePreview{
		Path: path, Size: st.Size, MtimeUnix: st.ModTime,
		Truncated: truncated, Binary: binary,
	}
	if !binary {
		prev.Body = string(data)
	}
	return prev, nil
}

// StatPath returns the explorer "file properties" payload (size, permission
// bits, modification time) for one remote path. tl2167 right-click menu.
func (m *Manager) StatPath(Ctx context.Context, hostID, path string) (RemoteFileInfoView, error) {
	start := time.Now()
	c, err := m.fs(Ctx, hostID)
	if err != nil {
		remoteFileOpLog("stat", hostID, path, start, err)
		return RemoteFileInfoView{}, err
	}
	var st sftpfs.Entry
	err = c.WithSFTP(Ctx, func(fsys *sftpfs.FS) (err error) {
		st, err = fsys.Stat(Ctx, path)
		return err
	})
	if err != nil {
		remoteFileOpLog("stat", hostID, path, start, err)
		return RemoteFileInfoView{}, err
	}
	return RemoteFileInfoView{
		Path:       path,
		Name:       st.Name,
		Size:       st.Size,
		MtimeUnix:  st.ModTime,
		ModeString: st.Mode.String(),
		IsDir:      st.IsDir,
		Symlink:    st.Symlink,
	}, nil
}

// errRemoteDownloadIsDir rejects folder downloads: recursive directory
// transfer is a registered tl2167 non-goal.
var errRemoteDownloadIsDir = errors.New("remote download: path is a directory")

// Download streams one remote file to a local path (explorer "download to
// local"). tl2167 right-click menu; directories are rejected.
func (m *Manager) Download(Ctx context.Context, hostID, path, localPath string) error {
	start := time.Now()
	c, err := m.fs(Ctx, hostID)
	if err != nil {
		remoteFileOpLog("download", hostID, path, start, err)
		return err
	}
	if err := c.WithSFTP(Ctx, func(fsys *sftpfs.FS) error {
		return downloadRemoteFile(Ctx, fsys, path, localPath)
	}); err != nil {
		remoteFileOpLog("download", hostID, path, start, err)
		return err
	}
	return nil
}

// downloadRemoteFile is one Download attempt; the local file is (re)created
// per attempt so a WithSFTP retry (tl2188) never appends onto a partial
// transfer.
func downloadRemoteFile(ctx context.Context, fsys *sftpfs.FS, path, localPath string) error {
	st, err := fsys.Stat(ctx, path)
	if err != nil {
		return err
	}
	if st.IsDir {
		return errRemoteDownloadIsDir
	}
	f, cerr := os.Create(localPath)
	if cerr != nil {
		return cerr
	}
	_, derr := fsys.Download(ctx, path, f)
	closeErr := f.Close()
	if derr != nil {
		_ = os.Remove(localPath)
		return derr
	}
	return closeErr
}

func (m *Manager) WriteFile(Ctx context.Context, hostID, path, body string, expectMtime int64) (RemoteWriteResult, error) {
	start := time.Now()
	c, err := m.fs(Ctx, hostID)
	if err != nil {
		remoteFileOpLog("write_file", hostID, path, start, err)
		return RemoteWriteResult{}, err
	}
	var res RemoteWriteResult
	err = c.WithSFTP(Ctx, func(fsys *sftpfs.FS) error {
		// Optimistic-concurrency check: if the caller passed an expected mtime and
		// the remote file moved, report a conflict instead of overwriting.
		if expectMtime > 0 {
			if st, serr := fsys.Stat(Ctx, path); serr == nil && st.ModTime != expectMtime {
				res = RemoteWriteResult{Conflict: true}
				return nil
			}
		}
		if werr := fsys.WriteFileAtomic(Ctx, path, []byte(body), 0o644); werr != nil {
			return werr
		}
		st, _ := fsys.Stat(Ctx, path)
		res = RemoteWriteResult{OK: true, NewMtimeUnix: st.ModTime}
		return nil
	})
	if err != nil {
		remoteFileOpLog("write_file", hostID, path, start, err)
		return RemoteWriteResult{}, err
	}
	return res, nil
}

func (m *Manager) Mkdir(Ctx context.Context, hostID, path string) error {
	start := time.Now()
	c, err := m.fs(Ctx, hostID)
	if err != nil {
		remoteFileOpLog("mkdir", hostID, path, start, err)
		return err
	}
	if err := c.WithSFTP(Ctx, func(fsys *sftpfs.FS) error {
		return fsys.MkdirAll(Ctx, path)
	}); err != nil {
		remoteFileOpLog("mkdir", hostID, path, start, err)
		return err
	}
	return nil
}

func (m *Manager) Rename(Ctx context.Context, hostID, oldPath, newPath string) error {
	start := time.Now()
	c, err := m.fs(Ctx, hostID)
	if err != nil {
		remoteFileOpLog("rename", hostID, oldPath, start, err)
		return err
	}
	if err := c.WithSFTP(Ctx, func(fsys *sftpfs.FS) error {
		return fsys.Rename(Ctx, oldPath, newPath)
	}); err != nil {
		remoteFileOpLog("rename", hostID, oldPath+" -> "+newPath, start, err)
		return err
	}
	return nil
}

func (m *Manager) Delete(Ctx context.Context, hostID, path string, recursive bool) error {
	start := time.Now()
	c, err := m.fs(Ctx, hostID)
	if err != nil {
		remoteFileOpLog("delete", hostID, path, start, err)
		return err
	}
	if err := c.WithSFTP(Ctx, func(fsys *sftpfs.FS) error {
		return fsys.Remove(Ctx, path, recursive)
	}); err != nil {
		remoteFileOpLog("delete", hostID, path, start, err)
		return err
	}
	return nil
}

func (m *Manager) Forwards(hostID string) []RemoteForwardView {
	c := m.Client(hostID)
	if c == nil {
		return nil
	}
	return ForwardEntriesToViews(hostID, c.Forwards().List())
}

func (m *Manager) AddForward(hostID string, in RemoteForwardInput) (RemoteForwardView, error) {
	c := m.Client(hostID)
	if c == nil {
		return RemoteForwardView{}, fmt.Errorf("host %q is not connected", hostID)
	}
	if in.LocalPort <= 0 || in.LocalPort > 65535 || in.RemotePort <= 0 || in.RemotePort > 65535 || strings.TrimSpace(in.RemoteHost) == "" {
		return RemoteForwardView{}, fmt.Errorf("forward requires a remote host and ports between 1 and 65535")
	}
	spec := forward.Spec{
		Name:       in.Label,
		Direction:  forward.Local,
		BindAddr:   net.JoinHostPort("127.0.0.1", fmt.Sprint(in.LocalPort)),
		TargetAddr: net.JoinHostPort(strings.TrimSpace(in.RemoteHost), fmt.Sprint(in.RemotePort)),
	}
	if _, err := c.Forwards().Add(spec); err != nil {
		return RemoteForwardView{}, err
	}
	m.emitForwards(hostID)
	View := RemoteForwardView{
		ID: spec.DefaultName(), HostID: hostID, LocalPort: in.LocalPort,
		RemoteHost: in.RemoteHost, RemotePort: in.RemotePort, Label: in.Label, State: "active",
	}
	return View, nil
}

func (m *Manager) RemoveForward(hostID, forwardID string) error {
	c := m.Client(hostID)
	if c == nil {
		return fmt.Errorf("host %q is not connected", hostID)
	}
	if err := c.Forwards().Remove(forwardID); err != nil {
		return err
	}
	m.emitForwards(hostID)
	return nil
}

func (m *Manager) emitForwards(hostID string) {
	mh := m.managed(hostID)
	if mh != nil {
		m.emitForwardsFor(hostID, mh)
	}
}

func (m *Manager) emitForwardsFor(hostID string, generation *ManagedHost) {
	entries := generation.Client.Forwards().List()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hosts[hostID] != generation {
		return
	}
	if m.sink != nil {
		m.sink.OnForwards(hostID, ForwardEntriesToViews(hostID, entries))
	}
}

func (m *Manager) Close() error {
	m.mu.Lock()
	hosts := m.hosts
	m.hosts = map[string]*ManagedHost{}
	answers := make([]chan bool, 0, len(hosts))
	secretAnswers := make([]chan SecretAnswer, 0, len(hosts))
	for _, mh := range hosts {
		if mh.FpAnswer != nil {
			answers = append(answers, mh.FpAnswer)
			mh.FpAnswer = nil
		}
		if mh.SecretAnswer != nil {
			secretAnswers = append(secretAnswers, mh.SecretAnswer)
			mh.SecretAnswer = nil
		}
	}
	m.mu.Unlock()
	for _, answer := range answers {
		select {
		case answer <- false:
		default:
		}
	}
	for _, answer := range secretAnswers {
		select {
		case answer <- SecretAnswer{}:
		default:
		}
	}
	for _, mh := range hosts {
		CloseManagedHost(mh)
	}
	return nil
}

func ManagedOperationContext(parent context.Context, mh *ManagedHost) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	Ctx, Cancel := context.WithCancel(parent)
	stop := func() bool { return false }
	if mh != nil && mh.Ctx != nil {
		stop = context.AfterFunc(mh.Ctx, Cancel)
	}
	return Ctx, func() {
		stop()
		Cancel()
	}
}

// publishFailedServeStart keeps host server ownership on a previous ready
// Serve when a new Serve or its tunnel failed to establish. The previous
// Serve is still running with its tunnel (forward Replace is atomic), so
// Stop/Logs and reconnect refresh must keep operating on the workspace that
// actually runs; the failure is delivered through the EnsureServer return
// value and the caller's actionErr. When there is no previous ready Serve
// (first start), the error View is published so the UI can show it.
func (m *Manager) publishFailedServeStart(hostID string, generation *ManagedHost, previous RemoteServerView, previousToken, previousAddr string, failed RemoteServerView) {
	if previous.State == "ready" {
		m.publishServerIfCurrent(hostID, generation, previous, previousToken, previousAddr)
		return
	}
	m.publishServerIfCurrent(hostID, generation, failed, "", "")
}

func (m *Manager) publishServerIfCurrent(hostID string, generation *ManagedHost, View RemoteServerView, Token, Addr string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hosts[hostID] != generation {
		return false
	}
	if generation.Serves == nil {
		generation.Serves = map[string]*ServeEntry{}
	}
	generation.Serves[View.Workspace] = &ServeEntry{View: View, Token: Token, Addr: Addr}
	if m.sink != nil {
		m.sink.OnServer(View)
	}
	return true
}

func HasUsableServeForward(entries []forward.Entry, name, targetAddr, localURL string) bool {
	for _, entry := range entries {
		if entry.Spec.Name == name && entry.Up && entry.Spec.TargetAddr == targetAddr && entry.BoundAddr != "" {
			return localURL == fmt.Sprintf("http://%s/", entry.BoundAddr)
		}
	}
	return false
}

func DesktopCLIBinaryPath() string {
	packagedName, commandName := DesktopCLIBinaryNames(runtime.GOOS)
	candidates := []string{}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(dir, packagedName))
	}
	if found, err := exec.LookPath(commandName); err == nil {
		candidates = append(candidates, found)
	}
	for _, candidate := range candidates {
		st, err := os.Stat(candidate)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		if runtime.GOOS != "windows" && st.Mode().Perm()&0o111 == 0 {
			continue
		}
		return candidate
	}
	return ""
}

func DesktopCLIBinaryNames(goos string) (packaged, command string) {
	if goos == "windows" {
		return "reasonix-cli.exe", "reasonix.exe"
	}
	return "reasonix", "reasonix"
}

func DesktopNormalizeBind(bind string) string {
	bind = strings.TrimSpace(bind)
	if !strings.Contains(bind, ":") {
		return net.JoinHostPort("127.0.0.1", bind)
	}
	return bind
}

// ── helpers ──

func PreserveRemoteHostHiddenFields(entry *config.RemoteHostEntry, existing config.RemoteHostEntry) {
	entry.PassphraseEnv = existing.PassphraseEnv
	entry.PasswordEnv = existing.PasswordEnv
	entry.Forwards = append([]config.RemoteForwardEntry(nil), existing.Forwards...)
}

// Importing an already-managed SSH alias refreshes only its OpenSSH lookup
// fields. Reasonix-specific workspace and bootstrap policy remain user-owned.
func PreserveRemoteHostImportSettings(entry *config.RemoteHostEntry, existing config.RemoteHostEntry) {
	entry.Workspace = existing.Workspace
	entry.ServeInstall = existing.ServeInstall
	entry.CredentialMode = existing.CredentialMode
}

// ApplyRemoteCredentialInput maps plaintext received from the one-shot Wails
// call into Reasonix-owned credential slots. Blank fields preserve the current
// reference; explicit clear flags remove only slots that this desktop created.
func ApplyRemoteCredentialInput(entry *config.RemoteHostEntry, in RemoteHostInput) (changes []config.CredentialChange, removalCandidates []string) {
	if in.ClearPassword {
		if config.IsGeneratedRemoteCredential(entry.Name, entry.PasswordEnv) {
			removalCandidates = append(removalCandidates, entry.PasswordEnv)
		}
		entry.PasswordEnv = ""
	}
	if in.Password != "" {
		entry.PasswordEnv = config.RemotePasswordCredentialEnvName(entry.Name)
		changes = append(changes, config.CredentialChange{Key: entry.PasswordEnv, Value: in.Password})
	}

	if in.ClearPassphrase {
		if config.IsGeneratedRemoteCredential(entry.Name, entry.PassphraseEnv) {
			removalCandidates = append(removalCandidates, entry.PassphraseEnv)
		}
		entry.PassphraseEnv = ""
	}
	if in.KeyPassphrase != "" {
		entry.PassphraseEnv = config.RemotePassphraseCredentialEnvName(entry.Name)
		changes = append(changes, config.CredentialChange{Key: entry.PassphraseEnv, Value: in.KeyPassphrase})
	}
	return changes, removalCandidates
}

func HostEntryToView(h config.RemoteHostEntry) RemoteHostView {
	return RemoteHostView{
		ID: h.Name, Label: h.Name, Host: h.Host, Port: h.Port, User: h.User,
		IdentityFile: h.IdentityFile, ProxyJump: h.ProxyJump,
		DefaultWorkspace: h.Workspace, ServeInstall: h.ServeInstallMode(), CredentialMode: CredentialModeView(h), UseSSHConfig: h.UseSSHConfig,
		PasswordSet:      config.ResolveCredential(h.PasswordEnv).Set,
		KeyPassphraseSet: config.ResolveCredential(h.PassphraseEnv).Set,
	}
}

func InputToHostEntry(in RemoteHostInput) config.RemoteHostEntry {
	name := strings.TrimSpace(in.Label)
	return config.RemoteHostEntry{
		Name: name, Host: in.Host, Port: in.Port, User: in.User,
		IdentityFile: in.IdentityFile, ProxyJump: in.ProxyJump,
		Workspace: in.DefaultWorkspace, ServeInstall: in.ServeInstall, CredentialMode: NormalizeCredentialMode(in.CredentialMode), UseSSHConfig: in.UseSSHConfig,
	}
}

func ForwardEntriesToViews(hostID string, entries []forward.Entry) []RemoteForwardView {
	out := make([]RemoteForwardView, 0, len(entries))
	for _, e := range entries {
		state := "active"
		if !e.Up {
			state = "error"
		}
		v := RemoteForwardView{
			ID: e.Spec.Name, HostID: hostID, Label: e.Spec.Name, State: state,
		}
		if e.LastErr != nil {
			v.Error = e.LastErr.Error()
		}
		out = append(out, v)
	}
	return out
}

func StatusString(s remote.Status) string {
	switch s {
	case remote.StatusConnecting:
		return "connecting"
	case remote.StatusConnected:
		return "connected"
	case remote.StatusReconnecting:
		return "reconnecting"
	case remote.StatusDegraded:
		return "degraded"
	case remote.StatusStopped:
		return "stopped"
	default:
		return "stopped"
	}
}
func (m *Manager) CheckPlatform(Ctx context.Context, hostID string) error {
	mh := m.managed(hostID)
	if mh == nil || mh.Client == nil {
		return fmt.Errorf("host %q is not connected", hostID)
	}
	opCtx, Cancel := ManagedOperationContext(Ctx, mh)
	defer Cancel()
	res, err := mh.Client.Exec(opCtx, "uname -sm")
	if err != nil || strings.TrimSpace(string(res.Stdout)) == "" {
		return fmt.Errorf("remote host platform check failed: cannot detect OS (supported: Linux, macOS)")
	}
	if _, _, parseErr := bootstrap.ParseUname(string(res.Stdout)); parseErr != nil {
		return fmt.Errorf("remote host platform check failed: %w", parseErr)
	}
	return nil
}





// CredentialModeView returns the host entry's normalized credential mode for
// views ("" reads as "remote" — the default).
func CredentialModeView(h config.RemoteHostEntry) string {
	if h.CredentialProxyEnabled() {
		return "local-proxy"
	}
	return "remote"
}

// NormalizeCredentialMode validates an input credential mode.
func NormalizeCredentialMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "local-proxy":
		return "local-proxy"
	default:
		return ""
	}
}

// PinModelSettingsOwnership keeps identity validation and the credProxy
// ownership pin together so a replaced connection cannot restore an old
// incarnation.（原 main remote_model_ownership.go；App 段经 seam.PinOwnership）
func (m *Manager) PinModelSettingsOwnership(host, workspace string, managed *ManagedHost, Status ModelSettingsStatus) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hosts[host] != managed {
		return false
	}
	if m.credSeam == nil || m.credSeam.PinOwnership == nil {
		return false
	}
	return m.credSeam.PinOwnership(host, workspace, Status)
}

// SSHClientFor exposes the live SSH Client of a managed host for the
// credProxy seam (reverse tunnel setup). nil when the host is not connected.
func (m *Manager) SSHClientFor(hostID string) SSHClient {
	m.mu.Lock()
	defer m.mu.Unlock()
	if mh := m.hosts[hostID]; mh != nil {
		return mh.Client
	}
	return nil
}

// ReadyServeBaseFor returns the local URL of a ready serve for the workspace
// while validating that the host generation still owns the slot (identity
// validated under ServeMu). Empty string when unavailable.（binds
// refreshRemoteModelOwnership 的私有面探测，tl2070 波2 导出面）
func (m *Manager) ReadyServeBaseFor(hostID, workspace string) (string, *ManagedHost) {
	managed := m.managed(hostID)
	if managed == nil {
		return "", nil
	}
	managed.ServeMu.Lock()
	defer managed.ServeMu.Unlock()
	if !m.IsCurrent(hostID, managed) {
		return "", nil
	}
	m.mu.Lock()
	server := managed.Serves[workspace]
	m.mu.Unlock()
	if server == nil {
		return "", nil
	}
	return server.View.LocalURL, managed
}

// IsCurrentManaged reports whether the managed host still owns the host slot.

// ── test injection surface（desktop 测试套件驱动的构造级注入点；生产装配不调用）──

// SetNewClientForTest replaces the SSH Client constructor.
func (m *Manager) SetNewClientForTest(fn func(remote.Options) (SSHClient, error)) { m.newClient = fn }

// SetEnsureServeForTest replaces the serve bootstrap.
func (m *Manager) SetEnsureServeForTest(fn func(context.Context, bootstrap.Conn, bootstrap.Options) (bootstrap.Result, error)) {
	m.ensureServe = fn
}

// SetStopServeForTest replaces the serve teardown.
func (m *Manager) SetStopServeForTest(fn func(context.Context, bootstrap.Conn, string) error) { m.stopServe = fn }

// SetServeLogsForTest replaces the serve log fetcher.
func (m *Manager) SetServeLogsForTest(fn func(context.Context, bootstrap.Conn, string, int, *strings.Builder) error) {
	m.serveLogs = fn
}

// SetLocalBinaryForTest replaces the local CLI binary path source.
func (m *Manager) SetLocalBinaryForTest(fn func() string) { m.localBinary = fn }

// SetFetchRemoteBinaryForTest replaces the remote CLI binary fetcher.
func (m *Manager) SetFetchRemoteBinaryForTest(fn func(context.Context, string, string, string) ([]byte, error)) {
	m.fetchRemoteBinary = fn
}

// SetManagedHostForTest installs one managed host generation directly
//（mgr.hosts[...] 直写的测试兼容面）.
func (m *Manager) SetManagedHostForTest(hostID string, mh *ManagedHost) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hosts[hostID] = mh
}

// ManagedHostByID returns the live managed host generation, nil when absent.
func (m *Manager) ManagedHostByID(hostID string) *ManagedHost { return m.managed(hostID) }

// RegisterTrackedCredentialRoutes registers every tracked workspace route via
// the credProxy seam（原 registerTrackedCredentialRoutes 的 seam 转发形态）.
func (m *Manager) RegisterTrackedCredentialRoutes(hostID, workspace string) (Token, model, kind string, port int, revision string, err error) {
	if m.credSeam == nil || m.credSeam.RegisterTrackedRoutes == nil {
		return "", "", "", 0, "", fmt.Errorf("credential proxy: app unavailable")
	}
	return m.credSeam.RegisterTrackedRoutes(hostID, workspace)
}

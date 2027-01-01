package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/organization"
	"reasonix/internal/secperm"
	"reasonix/internal/serve"
	"reasonix/internal/servepool"
	"reasonix/internal/sessioncatalog"
)

// ServePoolAddress returns the gateway listen address ("" when disabled).
func (a *App) ServePoolAddress() string {
	if a == nil {
		return ""
	}
	return a.GatewayAddr
}

// startServePool starts the single-entry remote gateway in front of a pool of
// lazily spawned per-project serve processes (#8983). It binds 0.0.0.0 so
// remote clients can reach it over the LAN or a Tailscale network (the
// gateway-token Bearer auth protects it; see the desktop Settings → 集成与连接
// → 本地服务器服务 panel). Failures disable the gateway silently (e.g. port
// taken) and log a warning.
func (a *App) startServePool(ctx context.Context) {
	roots := projectRootsFromRegistry()
	spawnTimeout, idleTimeout := servePoolTimeoutsFromConfig()
	mgr, err := servepool.NewManager(servepool.Config{
		ProjectRoots:  roots,
		ProjectColors: projectColorsFromRegistry(),
		ProjectGroups: projectGroupsFromRegistry(),
		// Task 1049: [serve.pool] spawn/idle timeouts — the hardcoded 8s
		// spawn default timed out every lazy spawn against a ~9s cold start.
		IdleTimeout:  idleTimeout,
		SpawnTimeout: spawnTimeout,
		// The desktop "global" session scope (config.SessionDir()) is not a
		// project root, so GrandCouncil could never see it (#task16). Expose
		// it as a manifest-only virtual project whose /sessions the gateway
		// serves inline from the app below.
		Virtual: []servepool.ProjectState{{
			ID:   "global",
			Name: "Global",
			Root: "Global",
		}},
	})
	if err != nil {
		slog.Warn("servepool: disabled", "err", err)
		return
	}
	// Task 272 L3: before any spawn work, reap serves whose owning desktop is
	// gone (pre-Job leftovers or a crash that beat the Job handle) — these
	// orphans held session leases until the user rebooted the machine.
	mgr.ReapOrphanSpawns()
	token := loadOrCreateGatewayToken()
	gw := servepool.NewGateway(mgr, token)
	configurePlanGateway(gw, token, loadServePoolSettings())
	// tl2212: the virtual "global" scope must read the same session directory
	// as the desktop's own Global tab — desktopSessionDir("") resolves to the
	// global-workspace project session dir, exactly what tabSessionDir hands
	// the history panel. config.SessionDir() is the app-level legacy CLI dir
	// (%APPDATA%\reasonix\sessions), which holds almost none of the live
	// conversations, so wiring it here served a permanent empty list and
	// rejected every resume/history path as out of scope.
	globalVirtualDir := desktopSessionDir("")
	gw.SetVirtualSource("global", servepool.VirtualSource{
		Sessions:   a.globalServePoolSessions,
		History:    serve.HistoryJSONForFile,
		AllowedDir: globalVirtualDir,
		// tl2323: GC 代理模式把 POST /p/global/resume 与 GET /p/global/history
		// 当统一读取入口——真实项目的会话路径在各项目的会话目录，单 AllowedDir
		// 会把项目会话 403 挡死（桌面日志 20261218 00:08:10 手机端实测）。这里
		// 供出 live 的桌面托管会话目录集（global + 每个注册项目根），逐请求
		// 解析（项目注册表运行时可变）。放行面=同一 bearer 调用方经各项目
		// /p/<id>/sessions、/p/<id>/history 本就能读的同一批目录，不新增访问类；
		// gateway 侧 Dir(path) 仍须精确等于集合内目录（子目录/穿越仍拒）。
		AllowedDirsFn: a.virtualGlobalAllowedDirs,
	})
	// tl2535: real projects answer a NOT-running GET /p/<id>/sessions inline
	// (root-parameterized Global listing below); the desktop always has
	// in-process session access, so the hook is unconditional here.
	gw.SetProjectSessions(a.servePoolSessionsForRoot)
	gw.SetProjectAttachment(servePoolAttachmentForRoot)
	// Task 249: every explicit remote takeover (GC 获取所有权) prompts the
	// desktop user before the request reaches the pooled serve — the marker
	// watcher alone only covers the lease-conflict path.
	a.installServePoolTakeoverGate(gw)
	// Task 539: guided messages for desktop-held sessions (yielding window)
	// inject into the holding tab's controller.
	a.installServePoolInboxGate(gw)
	// tl2531: session ops for Global-native sessions answer inline from this
	// process (the desktop holds them; no serve to forward to); the
	// owning-project forward stays the gate's fallback.
	a.installServePoolVirtualSessionGate(gw)
	// tl2222: desktop-proxy mode stage 2 — root-level tab endpoints
	// (GET /tabs, POST /tabs/open, GET /tabs/events, POST /tabs/<id>/<action>)
	// answered inline from this process's tab state, plus the SSE fan-out
	// tap on the tab event sinks.
	a.installServePoolTabBridge(gw)
	// tl 1182: mount the task-bus MCP surface on the gateway when
	// [serve.bus_mcp] is configured — 18789 becomes the single external
	// entry for MCP clients (port convergence; the standalone serve's 8787
	// stays a local/internal detail). The bus handlers carry their own
	// per-role bearer auth, so the gateway bearer semantics on every other
	// path are unchanged.
	if mcpHandler, eventsHandler, busErr := servepool.BusHandlersFromConfig(); busErr != nil {
		slog.Warn("servepool: bus-mcp disabled by config", "err", busErr)
	} else if mcpHandler != nil {
		gw.SetBus(mcpHandler, eventsHandler)
		slog.Info("servepool: bus-mcp mounted on gateway")
	}
	port := gatewayPort()
	ln, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", port))
	if err != nil {
		mgr.Close()
		slog.Warn("servepool: gateway listen failed", "port", port, "err", err)
		return
	}
	a.GatewayBind = ln.Addr().String()
	a.servePool = mgr
	a.GatewayAddr = ln.Addr().String()
	srv := &http.Server{Handler: gw}
	a.gatewaySrv = srv
	procutil.GoSafe("servepool-gateway", func() { _ = srv.Serve(ln) }, a.panicSink)
	slog.Info("servepool: gateway ready", "addr", a.GatewayAddr)
}

// closeServePool stops the gateway and all pooled serves.
func (a *App) closeServePool() {
	if a.gatewaySrv != nil {
		_ = a.gatewaySrv.Close()
		a.gatewaySrv = nil
	}
	if a.servePool != nil {
		a.servePool.Close()
		a.servePool = nil
	}
	a.GatewayAddr = ""
	a.GatewayBind = ""
}

func projectRootsFromRegistry() []string {
	f := loadProjectsFile()
	roots := make([]string, 0, len(f.Projects))
	for _, p := range f.Projects {
		if strings.TrimSpace(p.Root) != "" {
			roots = append(roots, p.Root)
		}
	}
	return roots
}

// servePoolTimeoutsFromConfig resolves the [serve.pool] config keys onto the
// pool timeouts (task 1049). A config load failure keeps the pool defaults —
// a broken config.toml must not disable the gateway.
func servePoolTimeoutsFromConfig() (spawnTimeout, idleTimeout time.Duration) {
	spawnSeconds, idleSeconds := 0, 0
	if cfg, err := config.Load(); err == nil && cfg != nil {
		spawnSeconds = cfg.Serve.Pool.SpawnTimeoutSeconds
		idleSeconds = cfg.Serve.Pool.IdleTimeoutSeconds
	}
	return servepool.PoolTimeoutsFromSeconds(spawnSeconds, idleSeconds)
}

// globalServePoolSessions lists the desktop global-scope sessions — the same
// directory the desktop Global tab lists (desktopSessionDir(""), i.e. the
// global-workspace project session dir, not the legacy config.SessionDir())
// — in the wire shape the gateway serves for virtual projects.
func (a *App) globalServePoolSessions() ([]servepool.SessionEntry, error) {
	return a.servePoolSessionsForRoot("")
}

// Gateway error messages reach clients verbatim. Keep paths and database
// details out of the response.
var errServePoolSessionsUnavailable = errors.New("session directory unavailable, retry later")

// servePoolSessionsForRoot is globalServePoolSessions with the workspace
// root as a parameter (tl2535): the empty root keeps the exact Global
// virtual-scope behavior above, and a project root lists that project's
// session directory — the read the gateway now serves inline for a
// NOT-running real project's GET /p/<id>/sessions (the desktop registers
// this method as the gateway's ProjectSessions hook in startServePool).
// One implementation for both scopes (no second truth): the same
// catalog-backed listing the history panel uses, so titles, turn counts,
// and ordering match what the desktop sidebar shows, and Running/Current
// carry the desktop's own tab holdings — a dead serve's leftover lease
// markers are never consulted, so a stale on-disk open marker can never
// render as "running" (the Global path's existing 口径, now shared).
// An unresolvable session directory is an error (tl2212): the gateway must
// not mistake "cannot see the data" for "no sessions yet".
func (a *App) servePoolSessionsForRoot(workspaceRoot string) ([]servepool.SessionEntry, error) {
	dir := desktopSessionDir(workspaceRoot)
	target := sessioncatalog.DirectoryTarget{Path: dir, Scope: "global"}
	if workspaceRoot != "" {
		target.Scope, target.WorkspaceRoot = "project", workspaceRoot
	}
	// Publication precedes the first per-directory scan at startup.
	catalog := a.sessionCatalog.Load()
	if strings.TrimSpace(dir) == "" || !catalog.CurrentDirectoryScanReady(a.bootContext(), target) {
		return nil, errServePoolSessionsUnavailable
	}
	metas, err := a.listSessionsFromCatalog(catalog, target, "")
	if err != nil {
		return nil, errServePoolSessionsUnavailable
	}
	// 20261214: resolve topic-group titles once per list call. tl2610: the
	// shared organization projection is scope-aware — a project group title
	// can never leak into the Global list.
	roster := organization.LoadProjection()
	// 20261216 tl2217: resolve desktop sidebar labels once per list call —
	// the same serve.LoadTopicLabels the real project list uses. The empty
	// root selects the global topic registry (GC-side path fix 2727d4869a);
	// a project root selects that project's registry, the same per-root call
	// the project serve's own list makes. Sessions without a registry stay empty.
	topicLabelByTopic := serve.LoadTopicLabels(workspaceRoot)
	out := make([]servepool.SessionEntry, 0, len(metas))
	for _, m := range metas {
		name := strings.TrimSuffix(filepath.Base(m.Path), ".jsonl")
		// Title parity with the desktop wall: the manual/AI title wins, then
		// the topic title (what the tab shows for topic sessions), then the
		// preview excerpt.
		title := m.Title
		if strings.TrimSpace(title) == "" {
			title = m.TopicTitle
		}
		// tl2535: a stem-derived title is the "no real title" mark — prefer
		// the preview the serve's own list would show, so stopped vs started
		// reads agree.
		if title != "" && title == agent.SessionPathStem(m.Path) {
			title = ""
		}
		if strings.TrimSpace(title) == "" && m.TurnsState != "unknown" {
			title = m.Preview
		}
		if strings.TrimSpace(title) == "" {
			// Indexing window (tl2474 P2's unknown row): the Preview slot is
			// only a file-name stamp, so recompute the serve's own fallback
			// title (first user message) — the two lists must agree (tl2535).
			if first, _, cached := agent.SessionPreviewCached(m.Path); cached && strings.TrimSpace(first) != "" {
				title = first
			} else if first, _ := agent.SessionPreview(m.Path); strings.TrimSpace(first) != "" {
				title = first
			} else {
				title = m.Preview
			}
		}
		if r := []rune(title); len(r) > 50 {
			title = string(r[:47]) + "..."
		}
		// tl2610: the session's own ownership decides which roster applies
		// (all-project roots read project groups; the global scope reads
		// global groups). topicID alone never picks a scope.
		scope, ownRoot := organization.SessionOwner(m.Scope, m.WorkspaceRoot, workspaceRoot)
		group := roster.GroupTitle(scope, ownRoot, m.TopicID)
		org := roster.Project(scope, ownRoot, m.TopicID)
		label, labelSource := "", ""
		if m.TopicID != "" {
			if l, known := topicLabelByTopic[m.TopicID]; known {
				label, labelSource = l[0], l[1]
			}
		}
		entry := servepool.SessionEntry{
			Name:               name,
			Path:               m.Path,
			Title:              title,
			Turns:              m.Turns,
			Current:            m.Current,
			Running:            m.Open,
			MtimeMilli:         m.LastActivityAt,
			Group:              group,
			DesktopLabel:       label,
			DesktopLabelSource: labelSource,
			Organization:       org,
		}
		// tl2474 P2: catalog rows can sit at Turns=0/TurnsState=unknown; the serve
		// list endpoints recompute SessionPreview instead of shipping a bare zero
		// (`turns,omitempty` = GC's "0 轮"). Same ladder as serve/sessions_http.go.
		if entry.Turns <= 0 {
			if _, turns, cached := agent.SessionPreviewCached(m.Path); cached {
				if turns > 0 {
					entry.Turns = turns
				}
			} else if _, turns := agent.SessionPreview(m.Path); turns > 0 {
				entry.Turns = turns
			}
		}
		out = append(out, entry)
	}
	// A rescan can move the same directory to another scope during the read.
	// A topic can keep its original project and still produce a nonempty row.
	if !catalog.CurrentDirectoryScanReady(a.bootContext(), target) || a.sessionCatalog.Load() != catalog {
		return nil, errServePoolSessionsUnavailable
	}
	return out, nil
}

// tl2610: loadSessionGroupTitles (the scope-blind topicID → title map shared
// verbatim with internal/serve/sessions_http.go) is gone. Both sides now use
// the one shared organization.RosterProjection, which keys by real ownership.

// virtualGlobalAllowedDirs lists the session directories the virtual "global"
// scope may read session files from (tl2323, the VirtualSource.AllowedDirsFn
// hook): the global session dir plus every registered project root's session
// dir — exactly the desktop-managed dirs the pool's per-project proxied
// endpoints already expose. Evaluated per request (the projects registry
// changes at runtime, and resume/history are rare control reads, so the
// registry read here is not a hot path). Returns raw OS paths; the gateway
// normalizes. Empty entries are skipped.
func (a *App) virtualGlobalAllowedDirs() []string {
	dirs := []string{}
	if d := strings.TrimSpace(desktopSessionDir("")); d != "" {
		dirs = append(dirs, d)
	}
	for _, root := range projectRootsFromRegistry() {
		if d := strings.TrimSpace(desktopSessionDir(strings.TrimSpace(root))); d != "" {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// projectColorsFromRegistry maps each project root (cleaned) to its color
// token from desktop-projects.json, so the serve pool /manifest can carry the
// color for remote clients (GrandCouncil project coloring).
func projectColorsFromRegistry() map[string]string {
	f := loadProjectsFile()
	colors := make(map[string]string, len(f.Projects))
	for _, p := range f.Projects {
		root := filepath.Clean(p.Root)
		if root != "" && strings.TrimSpace(p.Color) != "" {
			colors[root] = strings.TrimSpace(p.Color)
		}
	}
	return colors
}

// projectGroupsFromRegistry maps each project root (cleaned) to its configured
// project group name (desktop-projects.json projectGroup), so the serve pool
// /manifest carries the grouping for remote clients (GrandCouncil folders).
func projectGroupsFromRegistry() map[string]string {
	f := loadProjectsFile()
	groups := make(map[string]string, len(f.Projects))
	for _, p := range f.Projects {
		root := filepath.Clean(p.Root)
		if root != "" && strings.TrimSpace(p.ProjectGroup) != "" {
			groups[root] = strings.TrimSpace(p.ProjectGroup)
		}
	}
	return groups
}

func loadOrCreateGatewayToken() string {
	path := filepath.Join(config.MemoryUserDir(), "gateway-token")
	if b, err := os.ReadFile(path); err == nil {
		if tok := strings.TrimSpace(string(b)); tok != "" {
			return tok
		}
	}
	tok := servepool.RandomToken()
	writeGatewayTokenFile(path, tok)
	return tok
}

// writeGatewayTokenFile writes the token and hardens the file's ACL
// (tl2543: os.WriteFile's 0600 does not tighten a Windows DACL; the protected
// three-grantee redo is what keeps the LAN gateway token off other local
// accounts). Hardening failures never fail the token write — the hardening
// layer must not become a failure source — they only WARN and count inside
// secperm.
func writeGatewayTokenFile(path, tok string) {
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte(tok), 0o600)
	secperm.HardenFileBestEffort(secperm.KindGatewayToken, path)
}

// gatewayPort picks the gateway port: a persisted settings port (task 130),
// then REASONIX_GATEWAY_PORT env override, then the default 18789.
func gatewayPort() int {
	if p := servepoolSettingsPort(); p > 0 {
		return p
	}
	if v := os.Getenv("REASONIX_GATEWAY_PORT"); v != "" {
		if p, err := strconv.Atoi(v); err == nil && p > 0 && p < 65536 {
			return p
		}
	}
	return 18789
}

type servepoolSettings struct {
	DenyPlanUsage       bool `json:"deny_plan_usage,omitempty"`
	PlanUsageTTLSeconds int  `json:"plan_usage_ttl_seconds,omitempty"`
	PlanUsagePerMinute  int  `json:"plan_usage_per_minute,omitempty"`
	Enabled             bool `json:"enabled"`
	Port                int  `json:"port,omitempty"`
	// ServeConnectBase is the tl1539 QR base override (config key
	// serve_connect_base_override): a tunnel/public base such as
	// https://xxx.trycloudflare.com the connect QR encodes instead of the
	// lan host:port pair. Empty = default lan mode.
	ServeConnectBase string `json:"serve_connect_base_override,omitempty"`
}

func loadServePoolSettings() servepoolSettings {
	return readServePoolSettings(servepoolSettingsPath())
}

// Older settings omit this field. Once present, only a single explicit
// false permits access. Decode siblings even if the policy is malformed.
type planUsageDenyField struct {
	seen, denied bool
}

func (d *planUsageDenyField) UnmarshalJSON(raw []byte) error {
	d.denied = d.seen || string(raw) != "false"
	d.seen = true
	return nil
}

func readServePoolSettings(path string) servepoolSettings {
	var s servepoolSettings
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s
	}
	wire := &struct {
		*servepoolSettings
		Deny planUsageDenyField `json:"deny_plan_usage"`
	}{servepoolSettings: &s}
	if err != nil || json.Unmarshal(b, &wire) != nil || wire == nil {
		slog.Warn("servepool: invalid gateway settings, plan usage disabled")
		s.DenyPlanUsage = true
		return s
	}
	s.DenyPlanUsage = wire.Deny.denied
	return s
}

func servepoolSettingsPort() int {
	p := loadServePoolSettings().Port
	if p > 0 && p < 65536 {
		return p
	}
	return 0
}

func saveServePoolSettings(s servepoolSettings) error {
	path := servepoolSettingsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, _ := json.Marshal(s)
	return os.WriteFile(path, b, 0o600)
}

// servepoolSettingsPath returns the path of the servepool enablement file that
// backs the desktop Settings → 集成与连接 → 本地服务器服务 toggle.
func servepoolSettingsPath() string {
	return filepath.Join(config.MemoryUserDir(), "servepool.json")
}

// servepoolEnabled reports whether the remote gateway should run (default off).
func servepoolEnabled() bool {
	return loadServePoolSettings().Enabled
}

func saveServePoolEnabled(enabled bool) error {
	s := loadServePoolSettings()
	s.Enabled = enabled
	return saveServePoolSettings(s)
}

// SetServePoolEnabled enables or disables the remote gateway from the settings
// panel and persists the toggle so the desktop restores it on next startup.
func (a *App) SetServePoolEnabled(enabled bool) error {
	if err := saveServePoolEnabled(enabled); err != nil {
		return err
	}
	a.closeServePool()
	if enabled {
		a.startServePool(context.Background())
	}
	return nil
}

// SetServePoolPort persists the gateway listen port (task 130) and restarts
// the gateway when it is enabled so the new port takes effect immediately.
func (a *App) SetServePoolPort(port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	s := loadServePoolSettings()
	if s.Port == port {
		return nil
	}
	s.Port = port
	if err := saveServePoolSettings(s); err != nil {
		return err
	}
	if !s.Enabled {
		return nil
	}
	a.closeServePool()
	a.startServePool(context.Background())
	return nil
}

// SetServePoolConnectBase persists the QR connect base override (tl1539):
// the tunnel/public base (e.g. https://xxx.trycloudflare.com) the settings
// panel encodes into the connect QR instead of the lan host:port pair.
// Empty (or whitespace-only) restores the default lan mode. Storage-only:
// the gateway neither reads this field nor restarts on change - the QR URL
// is built frontend-side from ServePoolStatus.base_override, so base
// normalization (scheme/trailing slash) lives in the frontend constructor.
func (a *App) SetServePoolConnectBase(base string) error {
	base = strings.TrimSpace(base)
	s := loadServePoolSettings()
	if s.ServeConnectBase == base {
		return nil
	}
	s.ServeConnectBase = base
	return saveServePoolSettings(s)
}

// ServePoolStatus reports the gateway state for the settings panel.
// lan_hosts (tl1536) lists the machine's phone-reachable IPv4 addresses so
// the panel can render a scannable serve connect QR; the QR value is built
// frontend-side as http://<host>:<port>?token=<gateway-token> — the query
// auth form internal/servepool gateway.go checkToken accepts and the one
// GrandCouncil's HttpClientFactory already injects.
// base_override (tl1539) carries the configured connect base override; the
// frontend switches the QR between lan and custom-base modes on it (empty =
// lan mode, verbatim tl1536 behavior).
func (a *App) ServePoolStatus() map[string]any {
	s := loadServePoolSettings()
	return map[string]any{
		"enabled":       s.Enabled,
		"running":       a.gatewaySrv != nil,
		"bind":          a.GatewayBind,
		"addr":          a.GatewayAddr,
		"port":          gatewayPort(),
		"token":         loadOrCreateGatewayToken(),
		"listen":        fmt.Sprintf("0.0.0.0:%d", gatewayPort()),
		"lan_hosts":     lanHostsForQR(),
		"base_override": s.ServeConnectBase,
	}
}

// lanHostsForQR lists this machine's non-loopback IPv4 addresses a phone on
// the LAN / Tailscale network could reach, best-first: private LAN ranges
// (192.168/10/172.16-31) before CGNAT/Tailscale (100.64/10) before anything
// else. Duplicate addresses across adapters collapse to one entry.
func lanHostsForQR() []string {
	ies, err := net.Interfaces()
	if err != nil {
		return []string{}
	}
	seen := map[string]bool{}
	hosts := []string{}
	for _, ie := range ies {
		if ie.Flags&net.FlagUp == 0 || ie.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ie.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipnet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			host := ip4.String()
			if seen[host] {
				continue
			}
			seen[host] = true
			hosts = append(hosts, host)
		}
	}
	sortLanHostsForQR(hosts)
	return hosts
}

// sortLanHostsForQR orders candidates in place, best-first (see lanHostRank).
func sortLanHostsForQR(hosts []string) {
	sort.SliceStable(hosts, func(i, j int) bool {
		return lanHostRank(hosts[i]) < lanHostRank(hosts[j])
	})
}

// lanHostRank orders QR candidate hosts: 0 = private LAN (most likely the
// phone's own network), 1 = CGNAT 100.64/10 (Tailscale), 2 = other public,
// 3 = unparseable (kept last rather than dropped — the user can still judge).
func lanHostRank(host string) int {
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() == nil {
		return 3
	}
	if ip.IsPrivate() {
		return 0
	}
	ip4 := ip.To4()
	if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] < 128 {
		return 1
	}
	return 2
}

// GatewayToken returns the persistent gateway token so the settings panel can
// offer "copy to clipboard".
func (a *App) GatewayToken() string {
	return loadOrCreateGatewayToken()
}

// RequestOwnershipFromRemote asks the project's spawned serve (if any) to
// release its lease on topicID so the desktop can take the session back.
// Used by the sidebar context menu ("请求获取所有权") while a session is
// held by a remote client. A not-spawned project holds nothing: no-op.
// The pool id is resolved from the root (task 661), not recomputed from the
// basename: with collision disambiguation a same-basename project's id
// carries a short-hash suffix, and a recomputed basename would route the
// release to the wrong (first-registered) project.
func (a *App) RequestOwnershipFromRemote(workspaceRoot, topicID string) error {
	if a == nil || a.servePool == nil {
		return nil // gateway disabled: nothing is held remotely
	}
	slug := a.servePool.IDForRoot(workspaceRoot)
	if slug == "" {
		return nil // root not in the pool: no remote lease to release
	}
	port := a.servePool.Port(slug)
	if port == 0 {
		return nil // serve not spawned: no remote lease to release
	}
	token := a.servePool.Token(slug)
	body := fmt.Sprintf(`{"name":%q}`, topicID)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost,
		fmt.Sprintf("http://127.0.0.1:%d/release-session?token=%s", port, token), strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("serve unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK {
		slog.Info("servepool: remote ownership released", "project", slug, "topic", topicID)
		return nil
	}
	if resp.StatusCode == http.StatusConflict {
		return fmt.Errorf("会话未被远程持有（可能已释放）")
	}
	return fmt.Errorf("serve returned %d", resp.StatusCode)
}

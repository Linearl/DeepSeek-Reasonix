// Package servepool manages a pool of per-project `reasonix serve`
// sub-processes behind a single-entry HTTP gateway for remote clients
// (#8983). Serves are spawned lazily (first request for a stopped project),
// bind 127.0.0.1 with random ports, and are reclaimed after an idle window.
package servepool

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"reasonix/internal/installlayout"
	"reasonix/internal/organization"
	"reasonix/internal/proc"
	"reasonix/internal/safego"
)

// Config controls the pool.
type Config struct {
	// ReasonixBin is the binary used to spawn serve sub-processes. Defaults
	// to os.Executable() (the desktop process is reasonix itself).
	ReasonixBin string
	// PortFileDir is where per-project serve.port / serve.token files are
	// written; defaults to the project's .reasonix directory.
	PortFileDir string
	// ServeLogDir overrides the directory the persisted serve instance log
	// (serve.log, tl1867) is written to; defaults to
	// <MemoryUserDir>/projects/<config.WorkspaceSlug(root)>/logs/. Empty
	// keeps the default. The outlet is best-effort either way — an
	// unwritable log dir never fails the spawn (detach-only, servelog.go).
	ServeLogDir string
	// IdleTimeout is how long a project serve may sit without traffic before
	// being reclaimed. Default 15 minutes; the [serve.pool] config key
	// idle_timeout_seconds overrides it.
	IdleTimeout time.Duration
	// SpawnTimeout bounds waiting for a spawned serve to become ready.
	// Default 120 seconds; the [serve.pool] config key spawn_timeout_seconds
	// overrides it as the BASE budget (not a hard cap — tl2240 per-project
	// learning below may exceed it when a measured cold start needs more).
	// History: 8s timed out EVERY lazy spawn (~9s cold start, task 1049), so
	// it became 30s. tl2240 (GC real-device A-1): a model-class serve
	// (qwen27b) needs >30s to cold start, so a single request hit the 30s
	// wall and 503'd after 31s — the default is now 120s, and the adaptive
	// spawnBudget learning covers anything even that is too short for. A
	// serve that DIES before ready fails fast (see the spawn wait loop), so
	// real failures stay quick despite the larger budget.
	SpawnTimeout time.Duration
	// ProjectRoots is the initial project list (desktop-projects.json roots
	// or CLI config); RefreshProjects can update it later.
	ProjectRoots []string
	// ProjectColors maps a project root (cleaned) to its color token, used to
	// decorate the /manifest entries so remote clients can render the color.
	ProjectColors map[string]string
	// ProjectGroups maps a project root (cleaned) to its group name, used by
	// remote clients to group projects (e.g. GrandCouncil project folders).
	ProjectGroups map[string]string
	// Virtual lists manifest-only projects with no backing serve process
	// (e.g. the desktop "global" session scope). Open is a no-op and the
	// gateway serves their /sessions inline from a registered source.
	Virtual []ProjectState
}

// SessionEntry is one session-list row the gateway serves for a virtual
// project. Shape-compatible with internal/serve's sessionListEntry JSON so
// remote clients render virtual and real projects identically.
type SessionEntry struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Title      string `json:"title,omitempty"`
	Turns      int    `json:"turns,omitempty"`
	Current    bool   `json:"current,omitempty"`
	Running    bool   `json:"running,omitempty"`
	TakenOver  bool   `json:"takenOver,omitempty"`
	MtimeMilli int64  `json:"mtimeMilli"`
	// HeldBy reports lease ownership for clients, same semantics as the
	// real serve list: "me", "other", or "" (free).
	//
	// Direction (task 244 B7, the "never route into a corpse" rule): "other"
	// is read as a live holder even though it may be a dead process's leftover
	// lease -- the reader stays conservative and refuses rather than stealing
	// from something that might still be alive. Users resolve it by hand, or
	// on the desktop side via experimental_orphan_handling (task 449, which
	// merged experimental_orphan_lease_reclaim / task 244 B5 into one switch),
	// which reclaims only after the recorded PID is proven dead. "" means no
	// readable lease metadata: free to attempt, with the OS file lock as the
	// final arbiter.
	HeldBy string `json:"heldBy,omitempty"`
	// Group is the session-group title the desktop sidebar files this session
	// under (organization.Group.Title), resolved from the topic's branch-meta
	// TopicID. Empty means unfiled. (20261214: GC-facing parity with the desktop
	// topic-group tree — same field as serve/sessions_http.go sessionListEntry.)
	Group string `json:"group,omitempty"`
	// DesktopLabel/DesktopLabelSource mirror serve/sessions_http.go
	// sessionListEntry's desktop sidebar label fields (topic registry
	// Record.Title/TitleSource; "manual" user-renamed, "auto" generated).
	// Empty when the registry has no entry for the topic. (20261216 tl2217:
	// virtual-project parity — GC saw 0/96 labels before this.)
	DesktopLabel       string `json:"desktopLabel,omitempty"`
	DesktopLabelSource string `json:"desktopLabelSource,omitempty"`
	// Organization is the tl2610 protocol v2 organization projection
	// (organization.RosterProjection.Project) — the same shared implementation
	// the real serve's /sessions rows use. Omitted when the roster is missing
	// or unreadable.
	Organization *organization.SessionOrg `json:"organization,omitempty"`
}

// ProjectState mirrors the manifest entry a remote client sees.
type ProjectState struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Root  string `json:"root"`
	State string `json:"state"` // stopped | starting | running | degraded | failed
	Color string `json:"color,omitempty"`
	// Group is the project-group title the desktop sidebar files this project
	// under (organization.ProjectGroup.Title), resolved live from the shared
	// organization store (desktop-projects.json) at manifest time. The key is
	// ALWAYS present — an ungrouped project serializes `group: ""` rather than
	// dropping the key (20261216 tl2266: gc-line deserializes the manifest and
	// branches on key presence; an omitted key reads as a schema drift, not as
	// "ungrouped"). handleManifest overwrites this from loadProjectGroupTitles
	// so late group edits show without a pool restart.
	Group    string `json:"group"`
	Sessions int    `json:"sessions,omitempty"`
	Err      string `json:"err,omitempty"`
}

// Manager owns the pool. All methods are safe for concurrent use.
type Manager struct {
	cfg      Config
	mu       sync.Mutex
	bin      string
	projects map[string]*project // keyed by project id (workspace slug)
	virtuals map[string]ProjectState
	// inflight holds the per-project Open singleflight markers (tl2211).
	// Guarded by mu. A flight is registered for the duration of exactly one
	// spawn and deleted when it completes, so a "starting" project always
	// has an entry here and concurrent Opens join it instead of racing the
	// spawn window (the old starting → return nil hole).
	inflight map[string]*openFlight
	stop     chan struct{}
	done     chan struct{}
}

// openFlight is the in-flight marker for one Open call (tl2211
// singleflight). err is written before done is closed; waiters woken from
// <-done read it without further synchronization — the close provides the
// happens-before edge. Lifecycle is register-under-lock → spawn →
// unregister-under-lock → err → close, all inside Open, so no path can
// orphan an entry (the 886号 inFlight leak family: registration and
// removal are one function, nothing else touches the map).
type openFlight struct {
	done chan struct{}
	err  error
}

type project struct {
	state string
	root  string
	id    string
	color string
	group string
	cmd   *exec.Cmd
	// job is the KILL_ON_JOB_CLOSE Job Object handle from proc.StartTracked
	// (task 272 L2): it reaps this serve whenever the desktop dies by ANY
	// path — taskkill, crash, watchdog exit — so an orphan can never keep a
	// session lease held (incident ②④).
	job   uintptr
	port  int
	token string
	// serveLog is the persisted instance log outlet (tl1867, servelog.go).
	// Set on a successful spawn, closed and cleared on every stop path —
	// without it the serve's slog only lives in the 8KB tailBuffer and is
	// lost on exit. Same lifecycle as cmd/job: written by spawn, torn down
	// by stopLocked.
	serveLog      *serveLogFile
	lastUse       time.Time
	failures      int
	degradedUntil time.Time
	err           string
	// spawnBudget is the adaptive next-spawn budget (tl2240): grown to 2×
	// the current budget when a spawn times out, floored at a successful
	// spawn's measured elapsed×2+5s, never shrunk, capped at maxSpawnBudget.
	// Written only inside spawn — the tl2211 singleflight keeps at most one
	// spawn per project at a time — so the read at the top of spawn sees a
	// stable value without extra coordination; 0 means "not learned yet",
	// the configured/default SpawnTimeout applies.
	spawnBudget time.Duration
}

// Pool timeout defaults. SpawnTimeout must cover a cold serve start:
// ~9s on the dev machine made the old 8s default time out every lazy spawn
// while the serve itself was healthy (task 1049), so it became 30s; tl2240
// (GC real-device A-1) then measured a model-class serve (qwen27b) needing
// >30s — a single request hit the 30s wall and 503'd after 31s — so the
// default is 120s. The per-project adaptive budget (project.spawnBudget,
// tl2240) covers anything even that is too short for, and the dead-serve
// fail-fast in the spawn wait loop keeps real failures quick despite the
// larger ceiling. IdleTimeout keeps its historical 15 minutes.
const (
	DefaultIdleTimeout  = 15 * time.Minute
	DefaultSpawnTimeout = 120 * time.Second
	// maxSpawnBudget caps the adaptive spawn budget (tl2240): timeout
	// doubling and elapsed learning are both clamped here, so a hopeless
	// machine cannot grow the wait without bound; past it, repeated
	// timeouts reach the existing degraded backoff (3 strikes, 5min) as
	// before.
	maxSpawnBudget = 10 * time.Minute
)

// PoolTimeoutsFromSeconds maps the [serve.pool] config second counts onto the
// (spawn, idle) pool timeouts. Zero or negative values keep the pool default,
// so an absent key behaves exactly like before. Both pool hosts (the desktop
// embed and `serve --pool`) resolve their servepool.Config through this so
// the keys behave identically in both.
func PoolTimeoutsFromSeconds(spawnSeconds, idleSeconds int) (spawn, idle time.Duration) {
	spawn = DefaultSpawnTimeout
	idle = DefaultIdleTimeout
	if spawnSeconds > 0 {
		spawn = time.Duration(spawnSeconds) * time.Second
	}
	if idleSeconds > 0 {
		idle = time.Duration(idleSeconds) * time.Second
	}
	return spawn, idle
}

// NewManager builds a pool manager with the given config.
func NewManager(cfg Config) (*Manager, error) {
	if cfg.IdleTimeout == 0 {
		cfg.IdleTimeout = DefaultIdleTimeout
	}
	if cfg.SpawnTimeout == 0 {
		cfg.SpawnTimeout = DefaultSpawnTimeout
	}
	bin := cfg.ReasonixBin
	if bin == "" {
		self, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("servepool: resolve own binary: %w", err)
		}
		bin = self
		// Launcher installs (upstream desktop layout) ship the real CLI beside
		// the GUI exe as reasonix-cli.exe; the launcher itself ignores the
		// "serve" subcommand, so spawning it would silently time out. Prefer
		// the sibling CLI when present so per-project serves understand the
		// CLI contract (--port-file etc).
		bin = resolveServeBinary(self)
	}
	m := &Manager{
		cfg:      cfg,
		bin:      bin,
		projects: map[string]*project{},
		virtuals: map[string]ProjectState{},
		inflight: map[string]*openFlight{},
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	for _, root := range cfg.ProjectRoots {
		m.addProjectLocked(root)
	}
	for _, v := range cfg.Virtual {
		if v.ID = strings.TrimSpace(v.ID); v.ID != "" {
			v.State = "running"
			m.virtuals[v.ID] = v
		}
	}
	// The manager loop runs for the process lifetime; a panic in it would
	// kill the desktop (its goroutine is outside the App goSafe reach).
	safego.Go("servepool.manager.loop", m.loop)
	return m, nil
}

// resolveServeBinary picks the binary serve sub-processes are spawned with.
//
//  1. Sibling reasonix-cli.exe: launcher installs ship the real CLI beside the
//     GUI exe, and only the CLI understands the serve contract (--port-file).
//  2. Active CLI from current.json: after a version switch the running desktop
//     may live in versions/<ver>.replaced-<nonce>/ — a backup of the previous
//     layout that does not contain a CLI (task 248) — while versions/<new>/
//     does. ResolveInstallRoot walks up from the running exe to the install
//     root, so the active version's CLI is found from any layout directory.
//  3. Fall back to the running executable itself; serve attempts on it fail
//     fast into the spawn error path instead of misbehaving quietly.
func resolveServeBinary(self string) string {
	cli := filepath.Join(filepath.Dir(self), installlayout.CLIBinaryName())
	if st, statErr := os.Stat(cli); statErr == nil && !st.IsDir() {
		return cli
	}
	if installRoot, rootErr := installlayout.ResolveInstallRoot(self); rootErr == nil && installRoot != "" {
		if cliPath, cliErr := installlayout.ActiveCLIPath(installRoot); cliErr == nil {
			log.Printf("[servepool] sibling %s missing next to %q; using active CLI %q", installlayout.CLIBinaryName(), self, cliPath)
			return cliPath
		}
	}
	return self
}

// WorkspaceSlug returns the pool's base project id for a workspace root: the
// path's basename, falling back to "workspace" for drive roots. It does NOT
// mirror config.WorkspaceSlug (the full-path disk directory name) — the two
// serve different domains: pool ids key the gateway URL space, config slugs
// key on-disk state. This function historically claimed to mirror it while
// taking only the basename, which silently collapsed same-basename projects
// onto one pool id (task 661); non-colliding ids are still bit-identical to
// that pre-661 behavior, and collisions are disambiguated in addProjectLocked.
func WorkspaceSlug(root string) string {
	root = filepath.Clean(root)
	base := filepath.Base(root)
	if base == "." || base == string(filepath.Separator) || base == "" {
		base = "workspace"
	}
	return base
}

// slugHash returns the first n hex chars (n <= 16) of the FNV-1a hash of the
// full workspace path, case-folded on Windows (same fold as
// config.WorkspaceSlug: different case spellings of one path must hash
// alike). Used only to disambiguate pool-id collisions.
func slugHash(root string, n int) string {
	p := root
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(p))
	return fmt.Sprintf("%016x", h.Sum64())[:n]
}

// disambiguatedSlug appends a short path hash to base until the candidate id
// is free (task 661). The hash width widens 6 -> 8 -> ... -> 16 hex chars for
// the vanishing case of prefix collisions, and a numeric counter terminates
// the loop in the pathological all-taken case: taken is pool membership (a
// finite map), so some counter value is always free. Deterministic in
// (base, root, taken): the same pool contents always mint the same id, so
// ids are stable across restarts with a stable registration order.
func disambiguatedSlug(base, root string, taken func(string) bool) string {
	for n := 6; n <= 16; n += 2 {
		candidate := base + "-" + slugHash(root, n)
		if !taken(candidate) {
			return candidate
		}
	}
	h6 := slugHash(root, 6)
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s-%s-%d", base, h6, i)
		if !taken(candidate) {
			return candidate
		}
	}
}

// sameRoot reports whether two cleaned workspace roots denote the same
// directory, case-insensitively on Windows (mirrors the desktop registry's
// sameProjectRoot dedupe, which allows both roots to be registered but never
// the same root twice).
func sameRoot(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// addProjectLocked registers root and returns its pool id ("" for an empty
// root). Collision rule (task 661): a root already in the pool keeps its
// existing id — RefreshProjects must never rename a project under live
// clients — while a NEW root whose basename slug is taken by a DIFFERENT
// root gets base + "-" + short-hash instead of the old silent drop, so
// D:\work\pp and E:\play\pp coexist as two separately routable projects.
func (m *Manager) addProjectLocked(root string) string {
	root = filepath.Clean(root)
	if root == "" {
		return ""
	}
	for id, p := range m.projects {
		if sameRoot(p.root, root) {
			return id
		}
	}
	id := WorkspaceSlug(root)
	if _, taken := m.projects[id]; taken {
		id = disambiguatedSlug(id, root, func(candidate string) bool {
			_, busy := m.projects[candidate]
			return busy
		})
	}
	color := ""
	if m.cfg.ProjectColors != nil {
		color = m.cfg.ProjectColors[root]
	}
	group := ""
	if m.cfg.ProjectGroups != nil {
		group = m.cfg.ProjectGroups[root]
	}
	m.projects[id] = &project{state: "stopped", root: root, id: id, color: color, group: group}
	return id
}

// RefreshProjects replaces the project list, preserving running instances
// and marking newly removed projects for stop on next reclaim.
func (m *Manager) RefreshProjects(roots []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := map[string]bool{}
	for _, r := range roots {
		r = filepath.Clean(r)
		if r == "" {
			continue
		}
		if id := m.addProjectLocked(r); id != "" {
			seen[id] = true
		}
	}
	for id, p := range m.projects {
		if !seen[id] && p.state == "stopped" {
			delete(m.projects, id)
		}
	}
}

// Projects returns the manifest snapshot.
func (m *Manager) Projects() []ProjectState {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ProjectState, 0, len(m.projects)+len(m.virtuals))
	for _, p := range m.projects {
		ps := ProjectState{ID: p.id, Root: p.root, State: p.state, Err: p.err, Color: p.color, Group: p.group}
		if p.port > 0 {
			ps.Name = filepath.Base(p.root)
		} else {
			ps.Name = filepath.Base(p.root)
		}
		out = append(out, ps)
	}
	for _, v := range m.virtuals {
		out = append(out, v)
	}
	return out
}

// IsVirtual reports whether the id is a manifest-only project with no serve
// process; the gateway serves such projects' /sessions inline.
func (m *Manager) IsVirtual(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.virtuals[id]
	return ok
}

// VirtualRoot returns the manifest root of the virtual project id ("" when
// the id is not virtual — real projects resolve through Root). Kept separate
// from Root so existing Root consumers keep their exact today behavior:
// Root returns "" for virtuals and the desktop tabs bridge branches on that
// (tl2222), while the virtual inbox path (tl2264) needs the registered root
// so the desktop gate's session-dir resolution gets the same first candidate
// a real project's gate request carries.
func (m *Manager) VirtualRoot(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.virtuals[id].Root
}

// Open ensures the project's serve is running and returns its id. It blocks
// until the serve is ready or the spawn times out.
//
// tl2211: concurrent Opens of the same project join the in-flight call
// (channel-close singleflight) — the first caller spawns, later callers
// block until the spawn finishes and share its result: success (state
// running, the gateway proxies normally) or the same failure error. Before
// this, a caller arriving during the spawn window saw state "starting" and
// got an instant nil, which the gateway (Port==0) turned into a 503 even
// though the serve came up moments later — a stopped project's cold open
// measured a 27.9s starting window, so the first concurrent expansion always
// 503'd.
//
// Hand-rolled instead of golang.org/x/sync/singleflight: the singleflight
// audit (docs/单飞去重清单-14处.md, tl1619) keeps x/sync indirect. This is
// the pure join form (no per-caller cancel, no generations, no per-caller
// ctx), so a channel-close marker under m.mu is the whole mechanism.
func (m *Manager) Open(id string) error {
	m.mu.Lock()
	if _, virtual := m.virtuals[id]; virtual {
		m.mu.Unlock()
		return nil
	}
	p, ok := m.projects[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("servepool: unknown project %q", id)
	}
	// Join an in-flight Open for this project. State "starting" always has a
	// registered flight (set and registered under the same lock hold below),
	// so the old "starting → return nil" branch is unreachable and removed —
	// this join is the fix itself, not a patch at the 503 return site.
	if fl, ok := m.inflight[id]; ok {
		m.mu.Unlock()
		<-fl.done
		return fl.err
	}
	switch p.state {
	case "running":
		p.lastUse = time.Now()
		m.mu.Unlock()
		return nil
	case "degraded":
		if time.Now().Before(p.degradedUntil) {
			m.mu.Unlock()
			return fmt.Errorf("servepool: project %q is degraded (rapid crashes); retry later", id)
		}
		p.state = "stopped"
		p.failures = 0
	}
	// Leader: register the flight and flip to starting under the same lock
	// hold, so any Open that can observe "starting" is guaranteed to observe
	// the flight and join it.
	fl := &openFlight{done: make(chan struct{})}
	m.inflight[id] = fl
	p.state = "starting"
	p.err = ""
	m.mu.Unlock()

	err := m.spawn(p)

	// Unregister before waking waiters, and write fl.err before closing
	// done: the close is the happens-before edge that publishes err to every
	// waiter. The identity check keeps the delete ours even if (defensively)
	// a newer flight were ever registered in between.
	m.mu.Lock()
	if m.inflight[id] == fl {
		delete(m.inflight, id)
	}
	m.mu.Unlock()
	fl.err = err
	close(fl.done)
	return err
}

// Touch records activity for the project (idle-reclaim accounting).
func (m *Manager) Touch(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.projects[id]; ok {
		p.lastUse = time.Now()
	}
}

// ServePIDForRoot returns the OS pid of the serve this manager spawned for
// the workspace root (0 when the project is not running or unknown).
//
// tl2530: the desktop lease path needs to recognise lease holders that are
// THIS desktop's own spawned project serve — a holder class the three-state
// lease decision (self / dead orphan / live foreign) previously had no name
// for. The manager's in-memory project record is the authoritative registry
// for that class: it is written by spawn, cleared by every stop path, and
// empty right after a desktop restart (where the Job Object has already
// reaped every serve this desktop spawned), so "not running here" and "no
// such serve exists" agree. Never a pid-only guess: the pid comes from the
// exec.Cmd this process started, not from a file a third party could rewrite.
func (m *Manager) ServePIDForRoot(root string) int {
	id := m.IDForRoot(root)
	if id == "" {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.projects[id]
	if !ok || p.state != "running" || p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

// Port returns the bound port of a running project serve (0 when not running).
func (m *Manager) Port(id string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.projects[id]; ok && p.state == "running" {
		return p.port
	}
	return 0
}

// Token returns the per-project auth token (empty when not running).
func (m *Manager) Token(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.projects[id]; ok {
		return p.token
	}
	return ""
}

// Root returns a project's workspace root ("" when unknown). The takeover
// gate (task 249) uses it to resolve a session name to the project's session
// directory without spawning the project serve.
func (m *Manager) Root(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.projects[id]; ok {
		return p.root
	}
	return ""
}

// IDForRoot returns the pool id registered for the given workspace root
// ("" when the root is not in the pool). Callers that start from a root —
// desktop's RequestOwnershipFromRemote — must route through this instead of
// re-deriving WorkspaceSlug: with collision disambiguation (task 661) the id
// is not always the plain basename, and a recomputed basename would hit the
// first-come project.
func (m *Manager) IDForRoot(root string) string {
	root = filepath.Clean(root)
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, p := range m.projects {
		if sameRoot(p.root, root) {
			return id
		}
	}
	return ""
}

// Invalidate marks a project's cached serve as unresponsive so the next
// Open re-spawns instead of proxying to a dead port. The gateway calls this
// when a proxied write-back fails (dial refused after the serve died); the
// manager's state=running cache would otherwise stick forever.
func (m *Manager) Invalidate(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.projects[id]; ok && p.state == "running" {
		p.state = "degraded"
		p.port = 0
		p.failures++
		// tl1877 ①：crash 不走 stopLocked——此处补 serveLog 处置，否则
		// drainer+句柄泄漏且文件被占（Windows 无 FILE_SHARE_DELETE → 新实例
		// rotate 全失败 → writeChunk 逐块 dropped，J 类排查静默失效）。
		if p.serveLog != nil {
			p.serveLog.Close()
			p.serveLog = nil
		}
	}
}

// Close stops every running serve and the manager loop.
func (m *Manager) Close() {
	close(m.stop)
	<-m.done
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.projects {
		m.stopLocked(p)
	}
}

func (m *Manager) stopLocked(p *project) {
	if p.cmd != nil && p.cmd.Process != nil {
		// Task 272 L2: KillTracked tears down the whole tree via the Job
		// handle (plus a KillTree fallback), never just the direct child.
		proc.KillTracked(p.cmd, p.job)
		_, _ = p.cmd.Process.Wait()
	}
	// tl1867: flush and close the persisted instance log on every stop path
	// (Manager.Close / idle reclaim / RefreshProjects all funnel here). The
	// wait above does not wait for exec's pipe copiers, so a straggler write
	// racing this close is dropped (counted in the file's closing summary);
	// everything captured before the kill is queued and drained by Close.
	if p.serveLog != nil {
		p.serveLog.Close()
		p.serveLog = nil
	}
	p.cmd = nil
	p.job = 0
	p.port = 0
	p.token = ""
	if p.state != "degraded" {
		p.state = "stopped"
	}
	p.err = ""
}

// spawn starts the project's serve and waits for readiness. It logs three
// event lines around the spawn lifecycle (tl2219): start (project + binary),
// ready (with wall-clock elapsed, so a cold-start delay is attributable to
// spawn vs. proxy/queue time), and failure (with the error). These land in
// the same desktop.log as the gateway access log so a 27.9s cold start can
// be correlated with the request that triggered it.
func (m *Manager) spawn(p *project) error {
	spawnStart := time.Now()
	// tl2240: base budget from config (or the 120s default), raised to the
	// per-project adaptive floor when a previous attempt learned that this
	// project's cold start needs more. Config is the base, not a hard cap:
	// a user-set 30s cannot keep failing a project whose measured start is
	// 45s — the first attempt still times out (honest), the retry succeeds.
	m.mu.Lock()
	budget := p.spawnBudget
	m.mu.Unlock()
	if budget < m.cfg.SpawnTimeout {
		budget = m.cfg.SpawnTimeout
	}
	log.Printf("[servepool] spawn start project=%q bin=%q", p.id, m.bin)
	portFile := filepath.Join(m.portFileDir(p.root), "serve.port")
	tokenFile := filepath.Join(m.portFileDir(p.root), "serve.token")
	if err := os.MkdirAll(filepath.Dir(portFile), 0o755); err != nil {
		m.markFailed(p, fmt.Errorf("mkdir port dir: %w", err))
		return err
	}
	token := newToken()
	if err := writeServeTokenFile(tokenFile, token); err != nil {
		m.markFailed(p, fmt.Errorf("write token file: %w", err))
		return err
	}
	// tl2536: token goes to the child by file (as the remote bootstrap path
	// already does) — on argv any process-lister reads it. The in-memory
	// token stays for proxy injection and ownership release.
	cmd := proc.Command(m.bin,
		"serve",
		"--addr", "127.0.0.1:0",
		"--port-file", portFile,
		"--auth", "token",
		"--token-file", tokenFile,
	)
	cmd.Dir = p.root
	// Capture serve output into a bounded tail buffer so a spawn that never
	// becomes ready leaves the failure reason in the log (task 248: a silent
	// 8s timeout used to hide "serve: unknown command" from a wrong binary).
	out := &tailBuffer{max: 8 * 1024}
	// tl1867: tee the same capture into the persisted per-project serve log
	// (projects/<slug>/logs/serve.log) so instance-side slog survives the
	// process — the tailBuffer alone is lost on exit. The outlet is async,
	// bounded and best-effort; nil keeps the historical tailBuffer-only
	// capture untouched (detach-only).
	serveLog := m.newServeLogFor(p)
	var sink io.Writer = out
	if serveLog != nil {
		// Both legs never return an error, so the MultiWriter stays
		// error-free and neither stream can be cut short by the other.
		sink = io.MultiWriter(out, serveLog)
	}
	cmd.Stdout = sink
	cmd.Stderr = sink
	// Task 272 L2 (iron rule 4): start inside a Job Object instead of a bare
	// proc.Command start — KILL_ON_JOB_CLOSE reaps the serve on ANY desktop
	// death (taskkill/crash/watchdog exit), so it can never linger holding a
	// session lease (incidents ②④). Required (fail-closed): a serve without
	// the job IS the orphan bug this fixes.
	job, err := proc.StartTrackedRequired(cmd)
	if err != nil {
		// No child was started, so no further output can arrive. Flush the
		// header line and release the outlet before reporting the failure.
		if serveLog != nil {
			serveLog.Close()
		}
		m.markFailed(p, fmt.Errorf("spawn serve: %w", err))
		// tl2219: unified spawn failure event line (matches the timeout path's
		// "spawn failed" format) so start/ready/fail is one grep-able triad.
		log.Printf("[servepool] spawn failed project=%q bin=%q in %s: spawn serve: %v", p.id, m.bin, time.Since(spawnStart).Round(time.Millisecond), err)
		return err
	}
	if serveLog != nil {
		// Record the child pid in the persisted log so a run can be
		// cross-referenced with serve.spawn and pid-based forensics.
		serveLog.noteChildPID(cmd.Process.Pid)
	}
	p.cmd = cmd
	p.job = job
	p.token = token
	// Record who owns this spawn (serve pid + desktop pid) so a LATER desktop
	// launch can reap an orphan whose owning desktop died (task 272 L3):
	// "owner pid dead + serve pid alive" is the orphan signature, no parent-PID
	// sniffing required. Audit M2: the third line records the serve image path
	// so the reap can refuse a recycled pid that no longer maps to this binary.
	spawnFile := filepath.Join(filepath.Dir(portFile), spawnFileRel)
	writeSpawnRecord(spawnFile,
		strconv.Itoa(cmd.Process.Pid)+"\n"+strconv.Itoa(os.Getpid())+"\n"+m.bin+"\n")
	// A stale port file from a previous spawn would be read on the first
	// poll and report success before the new serve even bound a socket —
	// proxying to a dead port (observed 502-in-48ms). Remove it first so
	// only the freshly spawned serve can recreate it.
	_ = os.Remove(portFile)
	deadline := time.Now().Add(budget)
	log.Printf("[servepool] spawning serve project=%q bin=%q portFile=%q", p.id, m.bin, portFile)
	ready := false
	defer func() {
		// tailBuffer is mutex-guarded, so this read is race-free even while
		// a straggler pipe copier is still writing (the timeout path uses
		// Process.Wait, which does not wait for exec's copiers). Success
		// skips the read deliberately: nothing went wrong, so dumping the
		// serve's progress chatter into the log would be noise.
		if !ready && out.Len() > 0 {
			log.Printf("[servepool] serve output project=%q bin=%q: %s", p.id, m.bin, out.String())
		}
	}()
	for time.Now().Before(deadline) {
		// tl2240 fail-fast: a serve that died before binding (port conflict,
		// panic, bad binary) must not ride out the whole budget — the loop
		// used to poll only the port file, so a dead serve waited out every
		// remaining second (red evidence: 3.371s of a 3s budget). One probe
		// per 100ms tick; a false "alive" (pid reuse in this tiny window) is
		// the safe direction — it just falls through to the timeout path.
		if !processAlive(cmd.Process.Pid) {
			m.abandonServe(p, cmd, job, serveLog)
			msg := fmt.Sprintf("serve exited before becoming ready (after %s)", time.Since(spawnStart).Round(time.Millisecond))
			if s := serveOutputSummary(out.String(), 400); s != "" {
				msg += "; serve output: " + s
			}
			log.Printf("[servepool] spawn failed project=%q bin=%q in %s: %s", p.id, m.bin, time.Since(spawnStart).Round(time.Millisecond), msg)
			m.markFailed(p, errors.New(msg))
			return errors.New("servepool: " + p.err)
		}
		if data, err := os.ReadFile(portFile); err == nil {
			// The serve writes its actual bound listen address (host:port,
			// cli.writeServeAddrFile); parse the port portion. Accept a bare
			// port too so older serve builds keep working.
			var port int
			raw := strings.TrimSpace(string(data))
			if _, portStr, splitErr := net.SplitHostPort(raw); splitErr == nil {
				port, _ = strconv.Atoi(portStr)
			} else {
				port, _ = strconv.Atoi(raw)
			}
			// portFile written != socket bound: the serve can flush the addr
			// file just before listen(), so Open would return "ready" while
			// the first proxy dial still fails (→ 502). Confirm the port is
			// actually accepting connections before declaring readiness.
			if port > 0 && dialPort(port) {
				m.mu.Lock()
				p.port = port
				p.state = "running"
				p.lastUse = time.Now()
				p.failures = 0
				p.err = ""
				// tl2240: learn this cold start's measured cost — the next
				// spawn (e.g. after an idle reclaim) gets a budget floored at
				// elapsed×2+5s instead of betting on the static default.
				// Never shrink: a warm-cache fast run must not erase what a
				// cold-cache run needed.
				if learned := capSpawnBudget(time.Since(spawnStart)*2 + 5*time.Second); learned > p.spawnBudget {
					p.spawnBudget = learned
				}
				// tl1867: the outlet lives as long as the serve does; every
				// stop path closes it via stopLocked.
				// tl1877 ②：覆写前清旧值——crash→respawn 轮旧 drainer/句柄不关
				// 会随轮泄漏（同上 FILE_SHARE_DELETE 连带）。
				if p.serveLog != nil {
					p.serveLog.Close()
				}
				p.serveLog = serveLog
				m.mu.Unlock()
				ready = true
				// tl2219: spawn lifecycle ready event — elapsed is the wall
				// clock from spawn start to the first successful dial, which
				// is the cold-start cost a gateway request waited on.
				log.Printf("[servepool] spawn ready project=%q bin=%q in %s", p.id, m.bin, time.Since(spawnStart).Round(time.Millisecond))
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	// Task 272 L2: kill through the Job so a wedged spawn's descendants go too.
	m.abandonServe(p, cmd, job, serveLog)
	serveLog = nil
	// Task 1049: a bare "did not become ready within Xs" forced every
	// diagnosis through the desktop log. The tailBuffer already holds the
	// reason (task 248); fold a one-line summary into the error so the
	// gateway 503 body carries it to where the user is actually looking.
	msg := fmt.Sprintf("serve did not become ready within %s", budget)
	if s := serveOutputSummary(out.String(), 400); s != "" {
		msg += "; serve output: " + s
	}
	// tl2240: the adaptive budget doubles for the next attempt, so the retry
	// the error text points at is a real, wider attempt — not advice that
	// fails identically (the pre-fix defect: every retry hit the same wall).
	nextBudget := capSpawnBudget(budget * 2)
	m.mu.Lock()
	p.spawnBudget = nextBudget
	m.mu.Unlock()
	msg += fmt.Sprintf("; next attempt will wait up to %s", nextBudget)
	// tl2219: spawn lifecycle failure event — elapsed and the error both land
	// here so a wedged spawn's cause is visible in the same log stream as the
	// gateway 503 that will carry this error text to the client.
	log.Printf("[servepool] spawn failed project=%q bin=%q in %s: %s", p.id, m.bin, time.Since(spawnStart).Round(time.Millisecond), msg)
	m.markFailed(p, errors.New(msg))
	return errors.New("servepool: " + p.err)
}

// abandonServe tears down a spawn that will not become ready: kills the whole
// tree through the Job (task 272 L2 — safe on an already-dead process, both
// handles are idempotent), reaps it, flushes and closes the persisted log
// outlet, and clears the project handles. Shared by the tl2240 dead-serve
// fail-fast and the budget-exhausted timeout paths, which differ only in the
// error message they build around this.
func (m *Manager) abandonServe(p *project, cmd *exec.Cmd, job uintptr, serveLog *serveLogFile) {
	proc.KillTracked(cmd, job)
	_, _ = cmd.Process.Wait()
	// tl1867: flush the wedged spawn's captured output to the persisted log
	// before reporting failure. A straggler copier write racing this close is
	// dropped (and counted in the file's summary).
	if serveLog != nil {
		serveLog.Close()
	}
	p.cmd = nil
	p.job = 0
}

// capSpawnBudget clamps an adaptive budget at maxSpawnBudget (tl2240): the
// doubling and learning rules stay inside a bounded ceiling so a hopeless
// machine converges on the existing degraded backoff instead of ever-longer
// waits.
func capSpawnBudget(d time.Duration) time.Duration {
	if d > maxSpawnBudget {
		return maxSpawnBudget
	}
	return d
}

// tailBuffer is a concurrency-safe io.Writer that keeps only the most recent
// max bytes. A long-running serve would otherwise grow the capture without
// bound; the interesting failure output ("unknown command", bind errors,
// panics) is what lands last before the process gives up.
//
// The mutex is what makes reading safe at all: exec's stdout/stderr pipe
// copiers are only waited on by cmd.Wait(), and the timeout path tears the
// process down with Process.Kill + Process.Wait(), which can leave a copier
// goroutine writing while the failure defer reads. Locking inside the buffer
// keeps that window race-free regardless of when the read happens.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(p) >= t.max {
		t.buf = append(t.buf[:0], p[len(p)-t.max:]...)
		return len(p), nil
	}
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - t.max; over > 0 {
		copy(t.buf, t.buf[over:])
		t.buf = t.buf[:t.max]
	}
	return len(p), nil
}

func (t *tailBuffer) Len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.buf)
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimRight(string(t.buf), "\n")
}

// serveOutputSummary flattens captured serve output into a single short line
// for the spawn-failure error message (task 1049): control characters and
// whitespace runs collapse to single spaces (the summary rides through a JSON
// error body), and only the LAST maxRunes runes survive — the interesting
// failure output ("unknown command", bind errors, panics) is what a dying
// serve prints last, same reasoning as tailBuffer's tail retention.
func serveOutputSummary(s string, maxRunes int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return ""
	}
	if r := []rune(s); len(r) > maxRunes {
		return "…" + string(r[len(r)-maxRunes:])
	}
	return s
}

func (m *Manager) markFailed(p *project, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p.err = err.Error()
	p.failures++
	if p.failures >= 3 {
		p.state = "degraded"
		p.degradedUntil = time.Now().Add(5 * time.Minute)
		// The 5-minute backoff is invisible otherwise: the UI shows "not running" and
		// nothing says the pool has decided to stop retrying. feature=servepool.
		slog.Warn("serve pool: project degraded after repeated failures",
			"feature", "servepool", "project", p.id, "failures", p.failures, "err", p.err)
	} else {
		p.state = "stopped"
	}
}

func (m *Manager) portFileDir(root string) string {
	if m.cfg.PortFileDir != "" {
		return m.cfg.PortFileDir
	}
	return filepath.Join(root, ".reasonix")
}

// loop ticks health checks and idle reclamation.
func (m *Manager) loop() {
	defer close(m.done)
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-ticker.C:
			m.sweep()
		}
	}
}

func (m *Manager) sweep() {
	m.mu.Lock()
	now := time.Now()
	// tl2300: running projects are collected for the out-of-lock liveness
	// probe below. The probe (OpenProcess + a full system thread snapshot on
	// Windows) can take hundreds of milliseconds, so it must not run under
	// m.mu — every request-path method (Open/Port/Token) contends on it.
	type liveCheck struct {
		id  string
		pid int
	}
	var candidates []liveCheck
	for _, p := range m.projects {
		if p.state == "running" && now.Sub(p.lastUse) > m.cfg.IdleTimeout {
			// Idle reclamation is the fork's own lifecycle (upstream has no pool), and a
			// project that quietly stops is the first thing to rule out when the phone or a
			// remote tab reports a dead endpoint. feature= keeps pool lines greppable.
			slog.Info("serve pool: reclaiming idle project",
				"feature", "servepool", "project", p.id, "idle", now.Sub(p.lastUse).Round(time.Second).String())
			m.stopLocked(p)
			continue
		}
		// tl2300: a running project whose process died out from under the
		// pool (crash, external kill, upgrade) otherwise stays state=running
		// with a stale port indefinitely — the /manifest split GC reported
		// for tl2300 ("manifest state=running but the instance 502s"): the
		// next proxy request dials the dead port and eats a 502 before the
		// gateway's Invalidate finally converges the state.
		if p.state == "running" && p.cmd != nil && p.cmd.Process != nil {
			candidates = append(candidates, liveCheck{id: p.id, pid: p.cmd.Process.Pid})
		}
	}
	m.mu.Unlock()

	var dead []liveCheck
	for _, c := range candidates {
		if !processAlive(c.pid) {
			dead = append(dead, c)
		}
	}
	if len(dead) == 0 {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range dead {
		p, ok := m.projects[c.id]
		// The probe ran without the lock, so the project may have been
		// respawned (new pid), stopped, or removed in between; only converge
		// when this exact process is still the one the pool believes running.
		if !ok || p.state != "running" || p.cmd == nil || p.cmd.Process == nil || p.cmd.Process.Pid != c.pid {
			continue
		}
		slog.Info("serve pool: reclaiming dead project serve",
			"feature", "servepool", "project", p.id, "pid", c.pid)
		m.stopLocked(p)
	}
}

// RandomToken returns a 32-byte hex gateway/per-project token.
func RandomToken() string { return newToken() }

// newToken returns a 32-byte hex gateway/per-project token.
func newToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand failure is unrecoverable
	}
	return hex.EncodeToString(b)
}

// dialPort reports whether a local TCP port is accepting connections. This
// closes the spawn race where a freshly launched serve flushes its address
// file just before listen(): without it Open() reports "ready" but the first
// gateway proxy dial still fails (observed 502, "No connection").
func dialPort(port int) bool {
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 250*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

package servepool

// tl2535: a NOT-running project's GET /p/<id>/sessions answers from the
// directory hook without spawning the serve; running projects keep the proxy,
// hookless hosts keep lazy spawn. 破坏即红: removing the branch reddens the first test.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hookProbe records the workspace root the gateway asked the sessions hook
// about, so tests can assert the gateway resolves the id → root mapping and
// never calls the hook for running projects.
type hookProbe struct {
	calls int
	root  string
	rows  []SessionEntry
	err   error
}

func (h *hookProbe) sessions(root string) ([]SessionEntry, error) {
	h.calls++
	h.root = root
	if h.err != nil {
		return nil, h.err
	}
	return h.rows, nil
}

// projectSnapshot fetches one project's manifest snapshot (state/err).
func projectSnapshot(m *Manager, id string) (ProjectState, bool) {
	for _, p := range m.Projects() {
		if p.ID == id {
			return p, true
		}
	}
	return ProjectState{}, false
}

// gatewayGetSessions performs one bearer-authed GET /p/<id>/sessions.
func gatewayGetSessions(t *testing.T, ts *httptest.Server, id string) (int, []SessionEntry, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/p/"+id+"/sessions", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer s")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var rows []SessionEntry
	_ = json.Unmarshal(body, &rows)
	return resp.StatusCode, rows, strings.TrimSpace(string(body))
}

// forceProjectState pins a project's manager record for tests that must not
// go through a real spawn (same seam as takeoverGateForceRunning).
func forceProjectState(t *testing.T, m *Manager, id, state string, port int) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.projects[id]
	if !ok {
		t.Fatalf("project %q not registered", id)
	}
	p.state = state
	p.port = port
	p.lastUse = time.Now()
}

// TestStoppedProjectSessionsListsFromDirectoryWithoutSpawn is acceptance 1
// and the 破坏即红 anchor (acceptance 3): a stopped project's sessions list
// comes from the hook's directory read, the request succeeds, and the
// project is still stopped afterwards — no serve process spawned, no spawn
// failure recorded on the project record.
func TestStoppedProjectSessionsListsFromDirectoryWithoutSpawn(t *testing.T) {
	root := t.TempDir()
	m := newTestManager(t, root)
	id := WorkspaceSlug(root)

	probe := &hookProbe{rows: []SessionEntry{{
		Name:       "sess-a",
		Path:       filepath.Join(root, "sessions", "sess-a.jsonl"),
		Title:      "first conversation",
		Turns:      4,
		MtimeMilli: 1735300000000,
	}}}
	g := NewGateway(m, "s")
	g.SetProjectSessions(probe.sessions)
	ts := httptest.NewServer(g)
	defer ts.Close()

	status, rows, _ := gatewayGetSessions(t, ts, id)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 from the directory read (no cold start)", status)
	}
	if len(rows) != 1 || rows[0].Name != "sess-a" || rows[0].Title != "first conversation" || rows[0].Turns != 4 {
		t.Fatalf("rows = %+v, want the hook's single sess-a row", rows)
	}
	if probe.calls != 1 || probe.root != root {
		t.Fatalf("hook probe calls=%d root=%q, want 1 call with the project root %q", probe.calls, probe.root, root)
	}
	snap, ok := projectSnapshot(m, id)
	if !ok {
		t.Fatalf("project %q vanished from the manifest", id)
	}
	// 破坏即红 core: still stopped, no spawn attempt. The old always-Open
	// handler reddens this twice — 503 plus the spawn failure in Err.
	if snap.State != "stopped" {
		t.Fatalf("project state = %q, want stopped — listing sessions must not spawn the serve", snap.State)
	}
	if snap.Err != "" {
		t.Fatalf("project err = %q, want empty — mgr.Open must not run for a stopped project's list", snap.Err)
	}
	if p := m.Port(id); p != 0 {
		t.Fatalf("project port = %d, want 0 (no serve process)", p)
	}
}

// TestStoppedProjectSessionsHookErrorIs503 pins the tl2212 error semantics:
// the hook failing (or answering nil without an error) is a definite 503
// with the message, never a silent empty 200 — "cannot see the data" must
// not render as "no conversations" (same contract as VirtualSource.Sessions).
func TestStoppedProjectSessionsHookErrorIs503(t *testing.T) {
	root := t.TempDir()
	m := newTestManager(t, root)
	id := WorkspaceSlug(root)

	g := NewGateway(m, "s")
	g.SetProjectSessions((&hookProbe{err: fmt.Errorf("session directory unavailable")}).sessions)
	ts := httptest.NewServer(g)
	defer ts.Close()

	status, _, body := gatewayGetSessions(t, ts, id)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 for a failing sessions source", status)
	}
	if !strings.Contains(body, "session directory unavailable") {
		t.Fatalf("body = %q, want the hook's error message", body)
	}

	g2 := NewGateway(m, "s")
	g2.SetProjectSessions((&hookProbe{rows: nil}).sessions)
	ts2 := httptest.NewServer(g2)
	defer ts2.Close()
	status, _, body = gatewayGetSessions(t, ts2, id)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 for a nil list without an error (tl2212)", status)
	}
	if !strings.Contains(body, "no data") {
		t.Fatalf("body = %q, want the explicit no-data message", body)
	}

	g3 := NewGateway(m, "s")
	g3.SetProjectSessions((&hookProbe{rows: []SessionEntry{}}).sessions)
	ts3 := httptest.NewServer(g3)
	defer ts3.Close()
	status, _, body = gatewayGetSessions(t, ts3, id)
	if status != http.StatusOK || body != "[]" {
		t.Fatalf("ready empty directory: status=%d body=%q, want 200 []", status, body)
	}
	if snap, ok := projectSnapshot(m, id); !ok || snap.State != "stopped" || snap.Err != "" || m.Port(id) != 0 {
		t.Fatalf("listing must not start a serve: snapshot=%+v port=%d", snap, m.Port(id))
	}
}

// TestStartingProjectSessionsAlsoListsFromDirectory pins judgment point 1:
// a project whose spawn is mid-flight has nothing extra to tell the list —
// the directory IS the same source the serve would read, so the request is
// answered from disk immediately instead of joining the in-flight Open and
// paying the whole cold start.
func TestStartingProjectSessionsAlsoListsFromDirectory(t *testing.T) {
	root := t.TempDir()
	m := newTestManager(t, root)
	id := WorkspaceSlug(root)
	forceProjectState(t, m, id, "starting", 0)

	probe := &hookProbe{rows: []SessionEntry{{Name: "sess-b", MtimeMilli: 1}}}
	g := NewGateway(m, "s")
	g.SetProjectSessions(probe.sessions)
	ts := httptest.NewServer(g)
	defer ts.Close()

	status, rows, _ := gatewayGetSessions(t, ts, id)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 from the directory read during a spawn window", status)
	}
	if len(rows) != 1 || rows[0].Name != "sess-b" {
		t.Fatalf("rows = %+v, want the hook's row", rows)
	}
	if probe.calls != 1 {
		t.Fatalf("hook calls = %d, want 1", probe.calls)
	}
	if snap, _ := projectSnapshot(m, id); snap.State != "starting" {
		t.Fatalf("project state = %q, want starting untouched — the list must not join or disturb the spawn", snap.State)
	}
}

// TestRunningProjectSessionsStillForwards is acceptance 4: a running
// project's /sessions keeps proxying to the serve (the runtime-state
// authority) and the inline hook is not consulted.
func TestRunningProjectSessionsStillForwards(t *testing.T) {
	root := t.TempDir()
	m := newTestManager(t, root)
	id := WorkspaceSlug(root)

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sessions" {
			http.Error(w, "unexpected path "+r.URL.Path, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"name":"live-sess","path":"/x/live-sess.jsonl","title":"Live","turns":2,"current":true,"running":true,"mtimeMilli":99}]`))
	}))
	defer backend.Close()
	port := backendPort(t, backend)
	forceProjectState(t, m, id, "running", port)

	probe := &hookProbe{}
	g := NewGateway(m, "s")
	g.SetProjectSessions(probe.sessions)
	ts := httptest.NewServer(g)
	defer ts.Close()

	status, rows, _ := gatewayGetSessions(t, ts, id)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 forwarded from the serve", status)
	}
	if len(rows) != 1 || rows[0].Name != "live-sess" || !rows[0].Current || !rows[0].Running {
		t.Fatalf("rows = %+v, want the serve's live-sess row with current+running set", rows)
	}
	if probe.calls != 0 {
		t.Fatalf("hook calls = %d, want 0 — running projects must forward, not read the directory", probe.calls)
	}
}

// TestSessionsWithoutHookKeepsLazySpawn pins the standalone `serve --pool`
// fallback: without a hook the gateway keeps the historical lazily-spawn
// behavior (Open → 503 with the spawn error on this test's broken binary),
// so the headless host does not silently lose its list endpoint.
func TestSessionsWithoutHookKeepsLazySpawn(t *testing.T) {
	root := t.TempDir()
	m := newTestManager(t, root)
	id := WorkspaceSlug(root)

	g := NewGateway(m, "s")
	ts := httptest.NewServer(g)
	defer ts.Close()

	status, _, body := gatewayGetSessions(t, ts, id)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 from the lazy-spawn path (broken test binary)", status)
	}
	// The 503 body carries the spawn's raw exec error (Open returns it
	// unwrapped); the spawn attempt itself is what the project record's Err
	// asserts below.
	if !strings.Contains(body, "executable file not found") {
		t.Fatalf("body = %q, want the spawn exec failure text", body)
	}
	if snap, _ := projectSnapshot(m, id); snap.Err == "" {
		t.Fatalf("project err empty — without a hook Open must have run (and failed) as before")
	}
}

// TestSessionsUnknownProjectStaysUnknown pins that the inline branch never
// masks an unknown project id: Root resolves to "" and the request keeps the
// historical unknown-project 503 instead of an empty list.
func TestSessionsUnknownProjectStaysUnknown(t *testing.T) {
	root := t.TempDir()
	m := newTestManager(t, root)

	probe := &hookProbe{}
	g := NewGateway(m, "s")
	g.SetProjectSessions(probe.sessions)
	ts := httptest.NewServer(g)
	defer ts.Close()

	status, _, body := gatewayGetSessions(t, ts, "no-such-project")
	if status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 for an unknown project", status)
	}
	if !strings.Contains(body, "unknown project") {
		t.Fatalf("body = %q, want the unknown-project error", body)
	}
	if probe.calls != 0 {
		t.Fatalf("hook calls = %d, want 0 for an unregistered id", probe.calls)
	}
}

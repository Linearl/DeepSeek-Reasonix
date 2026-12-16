package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/servepool"
)

// tl2264 proves the real desktop wiring behind the virtual-project inbox
// endpoint: the gateway's virtual inbox path (handleVirtualInbox) passes the
// manifest root "Global" as ProjectRoot — a root no desktop tab workspace
// maps. resolveGatewayTakeoverSessionPath must still land on the global
// workspace session dir (the knownSessionDirs fallback), so GC's message
// reaches a desktop-held Global-tab session through the SAME gate chain a
// real project uses (202 receipt + tl2222 gateway-inbox Source stamp).
// Desktop-side zero-diff is the point: this test pins that no desktop change
// is needed for the virtual route to deliver.

func newGlobalVirtualInboxFixtureTL2264(t *testing.T) (*App, string) {
	t.Helper()
	isolateDesktopUserDirs(t)
	globalRoot := globalWorkspaceRoot()
	dir := desktopSessionDir(globalRoot)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sess-global-virtual.jsonl")
	if err := os.WriteFile(path, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	ctrl := control.New(control.Options{SessionDir: dir, SessionPath: path, Sink: event.Discard})
	tab := &WorkspaceTab{ID: "global-virtual-tab", SessionPath: path, WorkspaceRoot: globalRoot, Ctrl: ctrl}
	app := &App{tabs: map[string]*WorkspaceTab{tab.ID: tab}}
	return app, dir
}

// TestServePoolInboxGateResolvesGlobalVirtualRootTL2264: ProjectRoot is the
// virtual manifest root ("Global" — what startServePool registers and
// handleVirtualInbox forwards); the session resolves through the global
// workspace dir fallback and the gate answers with the receipt family the
// GC consumer parses (itemID/disposition/source).
func TestServePoolInboxGateResolvesGlobalVirtualRootTL2264(t *testing.T) {
	app, _ := newGlobalVirtualInboxFixtureTL2264(t)

	body, err := json.Marshal(map[string]string{
		"input": "global 远程 follow-up",
	})
	if err != nil {
		t.Fatal(err)
	}
	handled, status, contentType, payload := app.servePoolInboxGate(servepool.InboxGateRequest{
		ProjectID:   "global",
		ProjectRoot: "Global", // the manifest-only virtual root, not a real workspace path
		SessionName: "sess-global-virtual",
		Intent:      "",
		Body:        body,
		DeviceID:    "dev-gc",
	})
	if !handled {
		t.Fatal("gate did not answer a desktop-held global session addressed via the virtual manifest root")
	}
	if status != http.StatusAccepted || contentType != "application/json" {
		t.Fatalf("gate response = %d %q, want 202 json", status, contentType)
	}
	var receipt struct {
		ItemID      string `json:"itemID"`
		Disposition string `json:"disposition"`
		Source      string `json:"source"`
	}
	if err := json.Unmarshal(payload, &receipt); err != nil {
		t.Fatalf("receipt = %s (err %v)", string(payload), err)
	}
	if receipt.ItemID == "" || receipt.Disposition == "" {
		t.Fatalf("receipt incomplete: %s", string(payload))
	}
	if receipt.Source != "gateway-inbox:dev-gc" {
		t.Fatalf("receipt source = %q, want gateway-inbox:dev-gc (tl2222 stamp must survive the virtual route)", receipt.Source)
	}
}

// TestServePoolInboxGateGlobalVirtualRootUnknownSessionTL2264: a global
// session no tab holds stays unhandled — the gateway's virtual path answers
// its honest 409 session_not_held; the gate must not fake an answer here.
func TestServePoolInboxGateGlobalVirtualRootUnknownSessionTL2264(t *testing.T) {
	app, _ := newGlobalVirtualInboxFixtureTL2264(t)

	handled, _, _, _ := app.servePoolInboxGate(servepool.InboxGateRequest{
		ProjectID:   "global",
		ProjectRoot: "Global",
		SessionName: "sess-not-open-anywhere",
		Body:        []byte(`{"input":"x"}`),
	})
	if handled {
		t.Fatal("gate answered a global session no desktop tab holds; the virtual path's honest 409 must answer instead")
	}
}

// Guard: the global session dir the fixture uses is the one the desktop
// Global tab lists (desktopSessionDir(globalWorkspaceRoot())) — if the
// fixture silently resolved elsewhere (e.g. the legacy config.SessionDir())
// the pin above would prove nothing about the global workspace path.
func TestGlobalVirtualFixtureDirIsGlobalScopeTL2264(t *testing.T) {
	app, dir := newGlobalVirtualInboxFixtureTL2264(t)
	if dir != desktopSessionDir("") {
		t.Fatalf("fixture dir = %q, want the global scope dir %q", dir, desktopSessionDir(""))
	}
	if len(app.tabs) != 1 {
		t.Fatalf("fixture tabs = %d, want 1", len(app.tabs))
	}
}

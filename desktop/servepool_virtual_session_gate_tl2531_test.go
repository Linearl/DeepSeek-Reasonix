// tl2531 desktop-side tests for the virtual session-ops gate: the wire/parse
// layer (runVirtualSessionWrite) against spy ops, the global-scope
// classification and root selection against real control attachment storage,
// and the routing family (held / unheld-global / real-project-declines)
// through the app-level gate the gateway consults. The gateway-level
// red-green set lives in internal/servepool
// (gateway_virtual_session_ops_tl2531_test.go).
package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/servepool"
)

// newVirtualSessionGateFixtureTL2531: the tl2264 global-tab shape — a
// desktop tab holding a global-scope session with a real controller, plus an
// unheld global session file for the unheld routing cases.
func newVirtualSessionGateFixtureTL2531(t *testing.T) (*App, string, string) {
	t.Helper()
	isolateDesktopUserDirs(t)
	globalRoot := globalWorkspaceRoot()
	dir := desktopSessionDir("")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	heldPath := filepath.Join(dir, "sess-held-tl2531.jsonl")
	if err := os.WriteFile(heldPath, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	unheldPath := filepath.Join(dir, "sess-unheld-tl2531.jsonl")
	if err := os.WriteFile(unheldPath, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	ctrl := control.New(control.Options{SessionDir: dir, SessionPath: heldPath, Sink: event.Discard})
	tab := &WorkspaceTab{ID: "gate-tab-tl2531", SessionPath: heldPath, WorkspaceRoot: globalRoot, Ctrl: ctrl}
	app := &App{tabs: map[string]*WorkspaceTab{tab.ID: tab}}
	return app, heldPath, unheldPath
}

// pngBytesTL2531 is a real 1x1 PNG: SaveImageBytesInRoot sniffs magic bytes
// (http.DetectContentType), so fixtures must carry a genuine image header.
var pngBytesTL2531, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")

func pngUploadBodyTL2531() string {
	return `{"data":"` + base64.StdEncoding.EncodeToString(pngBytesTL2531) + `","mime":"image/png"}`
}

func gateCallTL2531(app *App, sessionPath, op string, query, body string) (bool, int, string, []byte) {
	q, err := url.ParseQuery(query)
	if err != nil {
		q = url.Values{}
	}
	handled, status, contentType, payload, _ := app.servePoolVirtualSessionGate(servepool.VirtualSessionGateRequest{
		SessionPath: sessionPath,
		Op:          op,
		Query:       q,
		Body:        []byte(body),
	})
	return handled, status, contentType, payload
}

// Attachments upload/read-back on the real desktop gate.

func TestVirtualGateUploadAttachmentGlobalHeldTL2531(t *testing.T) {
	app, heldPath, _ := newVirtualSessionGateFixtureTL2531(t)

	handled, status, contentType, payload := gateCallTL2531(app, heldPath, "attachments", "", pngUploadBodyTL2531())
	if !handled || status != http.StatusOK || contentType != "application/json" {
		t.Fatalf("upload = %v %d %q, want handled 200 json", handled, status, contentType)
	}
	var ref struct {
		Ref string `json:"ref"`
	}
	if err := json.Unmarshal(payload, &ref); err != nil || !strings.HasPrefix(ref.Ref, ".reasonix/attachments/") {
		t.Fatalf("upload payload = %s (err %v), want a serve-shaped @ref", string(payload), err)
	}
	saved := filepath.Join(globalWorkspaceRoot(), filepath.FromSlash(ref.Ref))
	if _, err := os.Stat(saved); err != nil {
		t.Fatalf("saved attachment missing at %s: %v", saved, err)
	}
}

func TestVirtualGateUploadAttachmentGlobalUnheldUsesGlobalRootTL2531(t *testing.T) {
	app, _, unheldPath := newVirtualSessionGateFixtureTL2531(t)

	handled, status, _, payload := gateCallTL2531(app, unheldPath, "attachments", "", pngUploadBodyTL2531())
	if !handled || status != http.StatusOK {
		t.Fatalf("unheld global upload = %v %d, want handled 200 (global scope keeps a real workspace root)", handled, status)
	}
	if !strings.Contains(string(payload), ".reasonix/attachments/") {
		t.Fatalf("unheld upload payload = %s, want an @ref", string(payload))
	}
}

func TestVirtualGateUploadAttachmentRealProjectUnheldDeclinesTL2531(t *testing.T) {
	app, _, _ := newVirtualSessionGateFixtureTL2531(t)
	outside := filepath.Join(t.TempDir(), "proj-sessions", "sess.jsonl")
	if err := os.MkdirAll(filepath.Dir(outside), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}

	handled, _, _, _ := gateCallTL2531(app, outside, "attachments", "", pngUploadBodyTL2531())
	if handled {
		t.Fatal("gate answered a real-project session no tab holds; the owning-serve forward must answer instead")
	}
}

func TestVirtualGateReadAttachmentGlobalTL2531(t *testing.T) {
	app, heldPath, _ := newVirtualSessionGateFixtureTL2531(t)
	root := globalWorkspaceRoot()
	ref, err := control.SaveImageBytesInRoot(root, "image/png", pngBytesTL2531)
	if err != nil {
		t.Fatal(err)
	}

	handled, status, contentType, payload := gateCallTL2531(app, heldPath, "attachment", "path="+ref, "")
	if !handled || status != http.StatusOK || string(payload) != string(pngBytesTL2531) {
		t.Fatalf("read-back = %v %d %q, want handled 200 with the saved bytes", handled, status, string(payload))
	}
	if contentType != "image/png" {
		t.Fatalf("read-back content type = %q, want image/png", contentType)
	}

	// The containment guard: anything outside the workspace's flat
	// .reasonix/attachments stays a coded 404 (OpenAttachmentImageInRoot
	// classification), never a read.
	_, status, _, payload = gateCallTL2531(app, heldPath, "attachment", "path=../../config.toml", "")
	if status != http.StatusNotFound || !strings.Contains(string(payload), "attachment_not_found") {
		t.Fatalf("traversal read = %d %q, want coded 404", status, string(payload))
	}
}

// Todos: held controller / unheld-global empty / real-project declines.

func TestVirtualGateTodosRoutingTL2531(t *testing.T) {
	app, heldPath, unheldPath := newVirtualSessionGateFixtureTL2531(t)

	handled, status, _, payload := gateCallTL2531(app, heldPath, "todos", "", "")
	if !handled || status != http.StatusOK {
		t.Fatalf("held todos = %v %d, want handled 200", handled, status)
	}
	var items []map[string]any
	if err := json.Unmarshal(payload, &items); err != nil || items == nil {
		t.Fatalf("held todos payload = %s (err %v), want a JSON array (empty is fine — the fixture controller has none)", string(payload), err)
	}

	handled, status, _, payload = gateCallTL2531(app, unheldPath, "todos", "", "")
	if !handled || status != http.StatusOK || strings.TrimSpace(string(payload)) != "[]" {
		t.Fatalf("unheld global todos = %v %d %q, want handled 200 [] (无则空不报错)", handled, status, string(payload))
	}

	outside := filepath.Join(t.TempDir(), "proj-sessions", "sess.jsonl")
	if err := os.MkdirAll(filepath.Dir(outside), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	handled, _, _, _ = gateCallTL2531(app, outside, "todos", "", "")
	if handled {
		t.Fatal("gate answered a real-project todos read; the owning-serve forward must answer instead")
	}
}

// The write family against spy ops (wire/parse layer).

func spyWriteOpsTL2531() (virtualSessionWriteOps, *[]string) {
	calls := &[]string{}
	return virtualSessionWriteOps{
		switchModel: func(tabID, ref string) error {
			*calls = append(*calls, "model:"+tabID+":"+ref)
			return nil
		},
		switchEffort: func(tabID, level string) error {
			*calls = append(*calls, "effort:"+tabID+":"+level)
			return nil
		},
		setApproval: func(tabID, mode string) error {
			*calls = append(*calls, "approval:"+tabID+":"+mode)
			return nil
		},
		composer: func(tabID, collaborationMode string, toolApprovalMode *string, goal string) ([]string, error) {
			approval := "<omitted>"
			if toolApprovalMode != nil {
				approval = *toolApprovalMode
			}
			*calls = append(*calls, "composer:"+tabID+":"+collaborationMode+":"+approval+":"+goal)
			return []string{"drained-1"}, nil
		},
	}, calls
}

func TestRunVirtualSessionWriteModelTL2531(t *testing.T) {
	ops, calls := spyWriteOpsTL2531()

	handled, status, _, payload, _ := runVirtualSessionWrite(ops, "tab-1", "model", []byte(`{"ref":"minimax/MiniMax-M2"}`))
	if !handled || status != http.StatusNoContent {
		t.Fatalf("model switch = %v %d %q, want handled 204", handled, status, string(payload))
	}
	if len(*calls) != 1 || (*calls)[0] != "model:tab-1:minimax/MiniMax-M2" {
		t.Fatalf("spy calls = %v, want the tab-scoped switch with the ref", *calls)
	}

	_, status, _, payload, _ = runVirtualSessionWrite(ops, "tab-1", "model", []byte(`{}`))
	if status != http.StatusBadRequest || !strings.Contains(string(payload), "missing_model_ref") {
		t.Fatalf("empty ref = %d %q, want coded 400", status, string(payload))
	}
}

func TestRunVirtualSessionWriteToolApprovalModeTL2531(t *testing.T) {
	ops, calls := spyWriteOpsTL2531()

	handled, status, _, _, _ := runVirtualSessionWrite(ops, "tab-1", "tool-approval-mode", []byte(`{"mode":" AUTO "}`))
	if !handled || status != http.StatusNoContent {
		t.Fatalf("approval switch = %v %d, want handled 204 (case/space normalized like serve)", handled, status)
	}
	if (*calls)[0] != "approval:tab-1:auto" {
		t.Fatalf("spy calls = %v, want the normalized mode", *calls)
	}

	_, status, _, payload, _ := runVirtualSessionWrite(ops, "tab-1", "tool-approval-mode", []byte(`{"mode":"banana"}`))
	if status != http.StatusBadRequest || !strings.Contains(string(payload), "bad_mode") {
		t.Fatalf("bad mode = %d %q, want coded 400", status, string(payload))
	}
}

func TestRunVirtualSessionWriteComposerProfileTL2531(t *testing.T) {
	ops, calls := spyWriteOpsTL2531()

	handled, status, contentType, payload, _ := runVirtualSessionWrite(ops, "tab-1", "composer-profile",
		[]byte(`{"collaborationMode":"plan","toolApprovalMode":"ask","goal":""}`))
	if !handled || status != http.StatusOK || contentType != "application/json" {
		t.Fatalf("composer-profile = %v %d %q, want handled 200 json", handled, status, contentType)
	}
	var decoded struct {
		DrainedApprovalIDs []string `json:"drainedApprovalIDs"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil || len(decoded.DrainedApprovalIDs) != 1 {
		t.Fatalf("composer payload = %s (err %v), want the serve wire shape", string(payload), err)
	}
	if (*calls)[0] != "composer:tab-1:plan:ask:" {
		t.Fatalf("spy calls = %v, want the three-axis pass-through", *calls)
	}
	_, status, _, _, _ = runVirtualSessionWrite(ops, "tab-1", "composer-profile", []byte(`{"collaborationMode":"normal"}`))
	if status != http.StatusOK || (*calls)[1] != "composer:tab-1:normal:<omitted>:" {
		t.Fatalf("omitted approval was filled before reaching the tab: %v", *calls)
	}
	_, status, _, _, _ = runVirtualSessionWrite(ops, "tab-1", "composer-profile", []byte(`{"collaborationMode":"plan","toolApprovalMode":false}`))
	if status != http.StatusBadRequest || len(*calls) != 2 {
		t.Fatalf("malformed approval reached the tab: %v", *calls)
	}

	_, status, _, payload, _ = runVirtualSessionWrite(ops, "tab-1", "composer-profile", []byte(`{"collaborationMode":"banana"}`))
	if status != http.StatusBadRequest || !strings.Contains(string(payload), "bad_collaboration_mode") {
		t.Fatalf("bad collaboration mode = %d %q, want coded 400", status, string(payload))
	}
}

func TestRunVirtualSessionWriteSubmitTL2531(t *testing.T) {
	ops, calls := spyWriteOpsTL2531()

	handled, status, _, _, _ := runVirtualSessionWrite(ops, "tab-1", "submit", []byte(`{"input":"/effort high"}`))
	if !handled || status != http.StatusNoContent {
		t.Fatalf("effort submit = %v %d, want handled 204", handled, status)
	}
	if (*calls)[0] != "effort:tab-1:high" {
		t.Fatalf("spy calls = %v, want the effort switch", *calls)
	}

	handled, status, _, _, _ = runVirtualSessionWrite(ops, "tab-1", "submit", []byte(`{"input":"/model minimax/MiniMax-M2"}`))
	if !handled || status != http.StatusNoContent {
		t.Fatalf("model submit = %v %d, want handled 204 (serve's submit text-command parity)", handled, status)
	}
	if (*calls)[1] != "model:tab-1:minimax/MiniMax-M2" {
		t.Fatalf("spy calls = %v, want the model switch", *calls)
	}

	_, status, _, payload, _ := runVirtualSessionWrite(ops, "tab-1", "submit", []byte(`{"input":"/effort"}`))
	if status != http.StatusBadRequest || !strings.Contains(string(payload), "missing_effort_level") {
		t.Fatalf("bare /effort = %d %q, want coded 400", status, string(payload))
	}

	_, status, _, payload, _ = runVirtualSessionWrite(ops, "tab-1", "submit", []byte(`{"input":"普通消息"}`))
	if status != http.StatusNotImplemented || !strings.Contains(string(payload), "submit_not_supported") || !strings.Contains(string(payload), "/inbox/items") {
		t.Fatalf("turn-shaped submit = %d %q, want coded 501 pointing at the existing inbox channel", status, string(payload))
	}
}

func TestRunVirtualSessionWriteSwitchErrorMappingTL2531(t *testing.T) {
	ops := virtualSessionWriteOps{
		switchModel: func(string, string) error { return errStringTL2531("unknown model ref \"x/y\"") },
	}
	_, status, _, payload, _ := runVirtualSessionWrite(ops, "tab-1", "model", []byte(`{"ref":"x/y"}`))
	if status != http.StatusBadRequest || !strings.Contains(string(payload), "switch_refused") {
		t.Fatalf("unknown-model = %d %q, want coded 400", status, string(payload))
	}

	ops.switchModel = func(string, string) error { return errStringTL2531("cannot switch model while active work is running") }
	_, status, _, payload, _ = runVirtualSessionWrite(ops, "tab-1", "model", []byte(`{"ref":"x/y"}`))
	if status != http.StatusConflict || !strings.Contains(string(payload), "switch_failed") {
		t.Fatalf("busy switch = %d %q, want coded 409", status, string(payload))
	}
}

type errStringTL2531 string

func (e errStringTL2531) Error() string { return string(e) }

// App-level routing: unheld global writes answer the coded 409 family.

func TestVirtualGateSessionWriteGlobalUnheldTL2531(t *testing.T) {
	app, _, unheldPath := newVirtualSessionGateFixtureTL2531(t)

	handled, status, _, payload := gateCallTL2531(app, unheldPath, "model", "", `{"ref":"m"}`)
	if !handled || status != http.StatusConflict || !strings.Contains(string(payload), "session_not_held") {
		t.Fatalf("unheld global write = %v %d %q, want coded 409 session_not_held with an existing next step", handled, status, string(payload))
	}
}

// Global-scope classification guard.

func TestIsGlobalScopeSessionPathTL2531(t *testing.T) {
	app, heldPath, _ := newVirtualSessionGateFixtureTL2531(t)
	_ = app
	if !isGlobalScopeSessionPath(heldPath) {
		t.Fatalf("%s not classified as global scope (dir %s)", heldPath, desktopSessionDir(""))
	}
	outside := filepath.Join(t.TempDir(), "other", "s.jsonl")
	if isGlobalScopeSessionPath(outside) {
		t.Fatalf("%s wrongly classified as global scope", outside)
	}
	if isGlobalScopeSessionPath("") {
		t.Fatal("empty path must not classify as global scope")
	}
}

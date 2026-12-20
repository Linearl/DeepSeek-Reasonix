package serve

// tl2399: the wire-level leave paths from the unattended autopilot tier (the
// probe proved all three red on the mainline tip). Controller half lives in
// internal/control/tl2399_serve_leave_test.go.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"reasonix/internal/control"
)

// tl2399Post posts a JSON body and returns the status code plus the response
// text. The join fixture must fail loudly, never skip.
func tl2399Post(t *testing.T, srv *httptest.Server, path, body string) (int, string) {
	t.Helper()
	resp, err := http.Post(srv.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(raw)
}

// tl2399Join enters the unattended tier over the wire and fails if the
// posture did not arm (a broken join would turn every leave assertion into a
// silent pass).
func tl2399Join(t *testing.T, srv *httptest.Server, ctrl *control.Controller) {
	t.Helper()
	status, body := tl2399Post(t, srv, "/composer-profile", `{"collaborationMode":"autopilot","toolApprovalMode":"ask","goal":""}`)
	if status != http.StatusOK {
		t.Fatalf("autopilot join status = %d, want 200 (body %q)", status, body)
	}
	if !ctrl.AutopilotActive() {
		t.Fatal("join failed: posture not armed")
	}
}

// Red-proof at the wire level: every attended tier × every approval mode
// leaves the unattended tier (task-595 parity — a yolo pick on the attended
// side is plain yolo, not an autopilot alias).
func TestTL2399ComposerProfileAttendedLeavesAutopilotOverHTTP(t *testing.T) {
	cases := []struct {
		tier, approval string
	}{
		{"normal", "ask"}, {"normal", "auto"}, {"normal", "yolo"},
		{"plan", "ask"}, {"plan", "auto"}, {"plan", "yolo"},
		{"goal", "ask"}, {"goal", "auto"}, {"goal", "yolo"},
	}
	for _, tc := range cases {
		srv, ctrl := tl2382TestServer(t, "8h")
		tl2399Join(t, srv, ctrl)
		body := `{"collaborationMode":"` + tc.tier + `","toolApprovalMode":"` + tc.approval + `","goal":""}`
		status, resp := tl2399Post(t, srv, "/composer-profile", body)
		if status != http.StatusOK {
			t.Fatalf("%s+%s profile status = %d, want 200 (body %q)", tc.tier, tc.approval, status, resp)
		}
		if ctrl.AutopilotActive() {
			t.Errorf("%s+%s: autopilot posture still active after the attended write", tc.tier, tc.approval)
		}
		if got := ctrl.ToolApprovalMode(); got != tc.approval {
			t.Errorf("%s+%s: tool approval mode = %q", tc.tier, tc.approval, got)
		}
	}
}

// Guard dual (breaks red if the yolo carve-out is deleted in the serve
// handler): a yolo pick mid-run does NOT leave the unattended tier —
// programmatic writers (heartbeat tasks, unattended runs) legitimately pin
// yolo. Leaving from unattended on a yolo pick rides /composer-profile.
func TestTL2399ToolApprovalModeYoloKeepsPostureAskAutoLeave(t *testing.T) {
	srv, ctrl := tl2382TestServer(t, "8h")
	tl2399Join(t, srv, ctrl)
	if status, _ := tl2399Post(t, srv, "/tool-approval-mode", `{"mode":"yolo"}`); status != http.StatusNoContent {
		t.Fatalf("yolo status = %d, want 204", status)
	}
	if !ctrl.AutopilotActive() {
		t.Fatal("yolo pick dropped the unattended posture (programmatic writers must keep it)")
	}
	if got := ctrl.ToolApprovalMode(); got != control.ToolApprovalYolo {
		t.Fatalf("tool approval mode = %q, want yolo", got)
	}
	// The ask/auto half of the reverse linkage: leaving to an attended mode
	// also drops the posture.
	if status, _ := tl2399Post(t, srv, "/tool-approval-mode", `{"mode":"auto"}`); status != http.StatusNoContent {
		t.Fatalf("auto status = %d, want 204", status)
	}
	if ctrl.AutopilotActive() {
		t.Fatal("posture survived the auto pick")
	}
	tl2399Join(t, srv, ctrl)
	if status, _ := tl2399Post(t, srv, "/tool-approval-mode", `{"mode":"ask"}`); status != http.StatusNoContent {
		t.Fatalf("ask status = %d, want 204", status)
	}
	if ctrl.AutopilotActive() {
		t.Fatal("posture survived the ask pick")
	}
	if got := ctrl.ToolApprovalMode(); got != control.ToolApprovalAsk {
		t.Fatalf("tool approval mode = %q, want ask", got)
	}
}

// /status readback: the autopilot flag is always present and tracks the live
// posture — false attended, true unattended, false again after an HTTP leave.
// Without this field toolApprovalMode reads yolo under autopilot, so a remote
// client cannot tell plain yolo from the unattended tier.
func TestTL2399StatusReportsAutopilotFlag(t *testing.T) {
	srv, ctrl := tl2382TestServer(t, "8h")
	get := func() map[string]any {
		t.Helper()
		resp, err := http.Get(srv.URL + "/status")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status code = %d, want 200 (body %q)", resp.StatusCode, string(raw))
		}
		var payload map[string]any
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatalf("decode status payload: %v (body %q)", err, string(raw))
		}
		return payload
	}
	flag := func() (bool, bool) {
		v, ok := get()["autopilot"]
		b, isBool := v.(bool)
		return ok && isBool, b
	}
	if present, value := flag(); !present || value {
		t.Fatalf("attended /status autopilot: present=%v value=%v, want present=false", present, value)
	}
	tl2399Join(t, srv, ctrl)
	if present, value := flag(); !present || !value {
		t.Fatalf("unattended /status autopilot: present=%v value=%v, want present=true", present, value)
	}
	if status, _ := tl2399Post(t, srv, "/tool-approval-mode", `{"mode":"ask"}`); status != http.StatusNoContent {
		t.Fatalf("ask status = %d, want 204", status)
	}
	if present, value := flag(); !present || value {
		t.Fatalf("post-leave /status autopilot: present=%v value=%v, want present=false", present, value)
	}
}

// Argument-shape coverage at the wire level: on a controller that never
// joined autopilot both endpoints behave exactly as before the fix — 2xx, the
// approval/tier axes land, and no posture ever appears.
func TestTL2399EndpointsWithoutAutopilotUnchanged(t *testing.T) {
	srv, ctrl := tl2382TestServer(t, "8h")
	for _, mode := range []string{"ask", "auto", "yolo"} {
		status, _ := tl2399Post(t, srv, "/tool-approval-mode", `{"mode":"`+mode+`"}`)
		if status != http.StatusNoContent {
			t.Fatalf("mode %s status = %d, want 204", mode, status)
		}
		if got := ctrl.ToolApprovalMode(); got != mode {
			t.Fatalf("mode %s: tool approval mode = %q", mode, got)
		}
		if ctrl.AutopilotActive() {
			t.Fatalf("mode %s armed a posture on a never-autopilot controller", mode)
		}
	}
	for _, tier := range []string{"normal", "plan", "goal"} {
		status, _ := tl2399Post(t, srv, "/composer-profile", `{"collaborationMode":"`+tier+`","toolApprovalMode":"ask","goal":""}`)
		if status != http.StatusOK {
			t.Fatalf("tier %s status = %d, want 200", tier, status)
		}
		if ctrl.AutopilotActive() {
			t.Fatalf("tier %s armed a posture on a never-autopilot controller", tier)
		}
	}
	if ctrl.PlanMode() {
		t.Fatal("plan axis landed unexpectedly after the normal/goal legs")
	}
}

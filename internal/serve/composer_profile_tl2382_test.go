package serve

// tl2382: POST /composer-profile accepts the autopilot collaboration tier.
// The desktop authority for the semantics is SetCollaborationModeForTab
// ("autopilot") + applyCollabModeEffects: implied yolo (task 465 auto-satisfy
// of the task-325 precondition), dim-2 (plan/goal) survives the tier switch,
// and the [desktop] preference gate refuses to start an unbounded unattended
// run (tier falls back instead). Every test isolates the user config under
// REASONIX_HOME so the preference gate reads a fixture, never a developer's
// real config.toml.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/history"
	"reasonix/internal/stats"
	"reasonix/internal/taskcatalog"
)

// tl2382TestServer isolates the user config (REASONIX_HOME fixture), seeds the
// [desktop] autopilot preference, and returns the server plus the live
// controller for state assertions. maxRuntime mirrors desktopAutopilotDefaults:
// empty or malformed keeps the tier off.
func tl2382TestServer(t *testing.T, maxRuntime string) (*httptest.Server, *control.Controller) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", filepath.Join(home, "reasonix"))
	// The redirected cache home hosts process-local SQLite singletons
	// (usage/history/task catalogs). Close them before the TempDir RemoveAll
	// or the Windows unlink fails — same discipline as the desktop
	// isolateDesktopUserDirs helper. Registered before the server cleanup so
	// LIFO order closes the server first.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = history.CloseSharedCatalog(ctx)
		_ = stats.CloseUsageCatalogs(ctx)
		_ = taskcatalog.ShutdownShared(ctx)
	})
	cfg := config.Default()
	cfg.Desktop.AutopilotMaxRuntime = maxRuntime
	if err := cfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("save config: %v", err)
	}
	bc := NewBroadcaster()
	ctrl := control.New(control.Options{Sink: bc})
	srv := httptest.NewServer(New(ctrl, bc, config.ServeConfig{}).Handler())
	t.Cleanup(srv.Close)
	return srv, ctrl
}

func tl2382Post(t *testing.T, srv *httptest.Server, body string) (int, string) {
	t.Helper()
	resp, err := http.Post(srv.URL+"/composer-profile", "application/json", strings.NewReader(body))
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

// Acceptance 1+2: autopilot does not 400 and the semantics land on the
// controller — unattended posture armed, approval pinned to yolo (implied
// yolo from a non-yolo request), dim-2 untouched. Re-posting while armed is a
// no-op (ArmAutopilotPosture never re-arms, so the wall-clock deadline never
// extends).
func TestTL2382ComposerProfileAutopilotArmsPostureAndPinsYolo(t *testing.T) {
	srv, ctrl := tl2382TestServer(t, "8h")
	status, body := tl2382Post(t, srv, `{"collaborationMode":"autopilot","toolApprovalMode":"ask","goal":""}`)
	if status != http.StatusOK {
		t.Fatalf("autopilot profile status = %d, want 200 (body %q)", status, body)
	}
	if !ctrl.AutopilotActive() {
		t.Fatal("autopilot posture not armed after autopilot profile")
	}
	if got := ctrl.ToolApprovalMode(); got != control.ToolApprovalYolo {
		t.Fatalf("tool approval mode = %q, want implied yolo", got)
	}
	var decoded struct {
		DrainedApprovalIDs []string `json:"drainedApprovalIDs"`
	}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("decode response %q: %v", body, err)
	}
	if len(decoded.DrainedApprovalIDs) != 0 {
		t.Fatalf("drainedApprovalIDs = %v, want empty (no pending approvals)", decoded.DrainedApprovalIDs)
	}
	// Re-post while armed: still 200, still armed, no error.
	if status, _ := tl2382Post(t, srv, `{"collaborationMode":"autopilot","toolApprovalMode":"yolo","goal":""}`); status != http.StatusOK {
		t.Fatalf("re-post autopilot status = %d, want 200", status)
	}
	if !ctrl.AutopilotActive() {
		t.Fatal("re-post dropped the armed posture")
	}
}

// Preference gate: an invalid/unbounded autopilot_max_runtime keeps the tier
// off — the request still succeeds (no 400/503) but the controller stays
// attended and the approval axis is untouched (desktop fallback: posture
// untouched, tier dropped). "0s" is the file-expressible off state: the
// renderer drops empty values and a load re-defaults them to 8h, while a
// parseable non-positive bound hits the same refusal the desktop gate makes.
// A live posture drops with the tier (tl1795 leave direction).
func TestTL2382ComposerProfileAutopilotPreferenceOffFallsBack(t *testing.T) {
	srv, ctrl := tl2382TestServer(t, "0s")
	status, body := tl2382Post(t, srv, `{"collaborationMode":"autopilot","toolApprovalMode":"ask","goal":""}`)
	if status != http.StatusOK {
		t.Fatalf("preference-off autopilot status = %d, want 200 (body %q)", status, body)
	}
	if ctrl.AutopilotActive() {
		t.Fatal("autopilot armed despite an unbounded max_runtime preference")
	}
	if got := ctrl.ToolApprovalMode(); got != control.ToolApprovalAsk {
		t.Fatalf("tool approval mode = %q, want untouched ask", got)
	}
	// Arm with the preference on, then flip the preference off: the next
	// autopilot request drops the live posture.
	if err := func() error {
		cfg := config.LoadForEdit(config.UserConfigPath())
		cfg.Desktop.AutopilotMaxRuntime = "8h"
		return cfg.SaveTo(config.UserConfigPath())
	}(); err != nil {
		t.Fatalf("re-save config: %v", err)
	}
	if status, _ := tl2382Post(t, srv, `{"collaborationMode":"autopilot","toolApprovalMode":"yolo","goal":""}`); status != http.StatusOK {
		t.Fatal("arm request failed")
	}
	if !ctrl.AutopilotActive() {
		t.Fatal("posture not armed before the fallback leg")
	}
	cfg := config.LoadForEdit(config.UserConfigPath())
	cfg.Desktop.AutopilotMaxRuntime = "0s"
	if err := cfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("re-save config off: %v", err)
	}
	if status, _ := tl2382Post(t, srv, `{"collaborationMode":"autopilot","toolApprovalMode":"yolo","goal":""}`); status != http.StatusOK {
		t.Fatal("fallback request failed")
	}
	if ctrl.AutopilotActive() {
		t.Fatal("live posture survived the preference-off fallback")
	}
}

// Two-axis matrix: dim-2 survives the tier switch. Plan stays plan and a set
// goal survives an autopilot switch with an empty goal field (goal × autopilot
// is a legal product state — the desktop tier switch never touches the goal).
func TestTL2382ComposerProfileAutopilotPreservesGoalAndPlan(t *testing.T) {
	srv, ctrl := tl2382TestServer(t, "8h")
	if status, _ := tl2382Post(t, srv, `{"collaborationMode":"plan","toolApprovalMode":"yolo","goal":""}`); status != http.StatusOK {
		t.Fatal("plan profile failed")
	}
	if !ctrl.PlanMode() {
		t.Fatal("plan mode not set by the plan profile")
	}
	if status, _ := tl2382Post(t, srv, `{"collaborationMode":"autopilot","toolApprovalMode":"yolo","goal":""}`); status != http.StatusOK {
		t.Fatal("autopilot profile failed")
	}
	if !ctrl.PlanMode() {
		t.Fatal("autopilot tier switch cleared the plan axis (dim-2 must survive)")
	}
	if got := ctrl.Goal(); got != "" {
		t.Fatalf("goal = %q, want empty", got)
	}
	// A set goal survives the switch.
	if status, _ := tl2382Post(t, srv, `{"collaborationMode":"normal","toolApprovalMode":"yolo","goal":"ship the release"}`); status != http.StatusOK {
		t.Fatal("goal-setting profile failed")
	}
	if got := ctrl.Goal(); got != "ship the release" {
		t.Fatalf("goal = %q, want the set goal", got)
	}
	if status, _ := tl2382Post(t, srv, `{"collaborationMode":"autopilot","toolApprovalMode":"yolo","goal":""}`); status != http.StatusOK {
		t.Fatal("autopilot profile with empty goal failed")
	}
	if got := ctrl.Goal(); got != "ship the release" {
		t.Fatalf("goal = %q, want preserved (empty goal must not clear dim-2)", got)
	}
	if !ctrl.AutopilotActive() {
		t.Fatal("autopilot not armed in the goal co-existence leg")
	}
}

// Combination support: goal and autopilot in one request is a legal
// full-profile write — goal lands, plan drops (goal outranks plan, same as
// ApplyComposerProfile), tier arms, approval pins yolo.
func TestTL2382ComposerProfileAutopilotGoalCombination(t *testing.T) {
	srv, ctrl := tl2382TestServer(t, "8h")
	if status, _ := tl2382Post(t, srv, `{"collaborationMode":"plan","toolApprovalMode":"yolo","goal":""}`); status != http.StatusOK {
		t.Fatal("plan profile failed")
	}
	status, body := tl2382Post(t, srv, `{"collaborationMode":"autopilot","toolApprovalMode":"yolo","goal":"unattended goal"}`)
	if status != http.StatusOK {
		t.Fatalf("goal+autopilot status = %d, want 200 (body %q)", status, body)
	}
	if got := ctrl.Goal(); got != "unattended goal" {
		t.Fatalf("goal = %q, want the submitted goal", got)
	}
	if ctrl.PlanMode() {
		t.Fatal("plan mode survived a goal write (goal outranks plan)")
	}
	if !ctrl.AutopilotActive() {
		t.Fatal("autopilot not armed in the combination leg")
	}
	if got := ctrl.ToolApprovalMode(); got != control.ToolApprovalYolo {
		t.Fatalf("tool approval mode = %q, want yolo", got)
	}
}

// Request-schema gates keep their status codes: an unknown collaboration mode
// is a 400 with the updated enumeration message; autopilot with an invalid
// approval string is the same validation error the other tiers produce (503),
// and it must not touch the posture.
func TestTL2382ComposerProfileAutopilotValidationErrors(t *testing.T) {
	srv, ctrl := tl2382TestServer(t, "8h")
	status, body := tl2382Post(t, srv, `{"collaborationMode":"bogus","toolApprovalMode":"ask","goal":""}`)
	if status != http.StatusBadRequest {
		t.Fatalf("bogus collaboration mode status = %d, want 400", status)
	}
	if want := "collaboration mode must be normal, plan, goal, or autopilot"; strings.TrimSpace(body) != want {
		t.Fatalf("bad-mode message = %q, want %q", body, want)
	}
	status, body = tl2382Post(t, srv, `{"collaborationMode":"autopilot","toolApprovalMode":"bogus","goal":""}`)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("bogus approval mode status = %d, want 503", status)
	}
	if want := "tool approval mode must be ask, auto, or yolo"; strings.TrimSpace(body) != want {
		t.Fatalf("bad-approval message = %q, want %q", body, want)
	}
	if ctrl.AutopilotActive() {
		t.Fatal("failed validation armed the autopilot posture")
	}
}

// Acceptance 3: the three legacy tiers keep their behavior byte-for-byte —
// plan toggles plan, normal drops it, and both still ride ApplyComposerProfile.
func TestTL2382ComposerProfileLegacyTiersUnchanged(t *testing.T) {
	srv, ctrl := tl2382TestServer(t, "8h")
	if status, _ := tl2382Post(t, srv, `{"collaborationMode":"plan","toolApprovalMode":"yolo","goal":""}`); status != http.StatusOK {
		t.Fatal("plan profile failed")
	}
	if !ctrl.PlanMode() || ctrl.ToolApprovalMode() != control.ToolApprovalYolo {
		t.Fatalf("plan profile = plan:%v approval:%q", ctrl.PlanMode(), ctrl.ToolApprovalMode())
	}
	if status, _ := tl2382Post(t, srv, `{"collaborationMode":"normal","toolApprovalMode":"ask","goal":""}`); status != http.StatusOK {
		t.Fatal("normal profile failed")
	}
	if ctrl.PlanMode() || ctrl.ToolApprovalMode() != control.ToolApprovalAsk {
		t.Fatalf("normal profile = plan:%v approval:%q", ctrl.PlanMode(), ctrl.ToolApprovalMode())
	}
	if ctrl.AutopilotActive() {
		t.Fatal("legacy tiers armed the autopilot posture")
	}
}

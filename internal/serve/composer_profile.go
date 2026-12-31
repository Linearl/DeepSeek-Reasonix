package serve

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/control"
)

// composerProfile applies every controller-facing composer axis in one request.
// bindMu serializes it with submit and controller/session replacement, while the
// controller commits durable Goal state before the infallible runtime axes.
func (s *Server) composerProfile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CollaborationMode string          `json:"collaborationMode"`
		ToolApprovalMode  json.RawMessage `json:"toolApprovalMode"`
		Goal              string          `json:"goal"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	var approval string
	if body.ToolApprovalMode != nil && json.Unmarshal(body.ToolApprovalMode, &approval) != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	collaborationMode := strings.ToLower(strings.TrimSpace(body.CollaborationMode))
	switch collaborationMode {
	case "normal", "plan", "goal", "autopilot":
	default:
		http.Error(w, "collaboration mode must be normal, plan, goal, or autopilot", http.StatusBadRequest)
		return
	}
	// tl2382: the autopilot tier rides the same endpoint so a remote composer
	// needs no extra call. The [desktop] preference gate is read before the
	// bind — the same keys the desktop tier switch reads — so the wire can
	// never start an unbounded unattended run (the desktop gate and the CLI
	// make the same refusal).
	var posture control.AutopilotPosture
	if collaborationMode == "autopilot" {
		posture = serveAutopilotPostureDefaults()
	}
	s.bindMu.Lock()
	defer s.bindMu.Unlock()
	if !s.validateExpectedSessionLocked(w, r) {
		return
	}
	if body.ToolApprovalMode != nil && approval == "" {
		http.Error(w, "tool approval mode must be ask, auto, or yolo", http.StatusServiceUnavailable)
		return
	}
	if collaborationMode == "autopilot" {
		// Explicit tier entry still owns its bounded, implied YOLO transition.
		if body.ToolApprovalMode == nil {
			approval = s.ctl().ToolApprovalMode()
		}
		drained, err := s.ctl().ApplyComposerProfileAutopilot(approval, body.Goal, posture)
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		// X4 判据锚 (desktop parity: "desktop: autopilot toggle"): every input
		// and the outcome in one line, answerable from the serve log alone.
		// assumed_yolo is the task-465 decision record.
		approval = strings.ToLower(strings.TrimSpace(approval))
		slog.Info("serve: autopilot toggle", "preference_on", posture.MaxRuntime > 0,
			"approval_mode", approval, "applied", posture.MaxRuntime > 0,
			"assumed_yolo", posture.MaxRuntime > 0 && approval != control.ToolApprovalYolo,
			"max_runtime", posture.MaxRuntime.String())
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"drainedApprovalIDs": drained})
		return
	}
	drained, err := s.ctl().ApplyComposerProfile(collaborationMode == "plan", approval, body.Goal)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"drainedApprovalIDs": drained})
}

// serveAutopilotPostureDefaults mirrors the desktop desktopAutopilotDefaults
// ([desktop] preferences → unattended-run bounds). Same config source, same
// refusal shape: a missing/malformed/non-positive autopilot_max_runtime keeps
// the tier off. The task-477 ask-timeout pair and the task-544 ask
// auto-continue switch travel with the triple exactly as they do on desktop.
func serveAutopilotPostureDefaults() control.AutopilotPosture {
	cfg := config.LoadForEdit(config.UserConfigPath())
	maxRuntime, err := time.ParseDuration(strings.TrimSpace(cfg.Desktop.AutopilotMaxRuntime))
	if err != nil || maxRuntime <= 0 {
		return control.AutopilotPosture{}
	}
	var grace time.Duration
	if raw := strings.TrimSpace(cfg.Desktop.AutopilotApprovalGrace); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			grace = d
		}
	}
	askEnabled := cfg.Desktop.ExperimentalAutopilotAskTimeout
	var askWait time.Duration
	if askEnabled {
		// The config reader clamps into 1..3600 and defaults to 15; a
		// malformed value degrades to 0 (= the controller's built-in default)
		// instead of arming an out-of-policy timeout.
		if seconds := cfg.AutopilotAskWaitSecondsEffective(); seconds > 0 {
			askWait = time.Duration(seconds) * time.Second
		}
	}
	return control.AutopilotPosture{
		MaxRuntime:        maxRuntime,
		ApprovalGrace:     grace,
		AskTimeoutEnabled: askEnabled,
		AskWait:           askWait,
		AskAutoContinue:   cfg.Desktop.ExperimentalAutopilotAskAutoContinue,
	}
}

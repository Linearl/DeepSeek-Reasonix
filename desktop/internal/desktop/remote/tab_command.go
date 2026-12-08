package desktopremote

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// tab_command.go — tl2083 波3 批5：tab 命令通道（POST/GET）自 main
// （binds_remote.go）迁入。超时 ctx 经 BootContext hook（CommandContext 容忍
// nil）；gated 路径的 run-admission 门经 EnsureRemoteModelSettings hook 回壳
// （credProxy 域留 main 判据）。

// TabPost issues a session-fenced POST command for a tab. Goal-resume, compact
// and summarize carry the model-settings admission header (legacy skip sends
// the ungated form); admission generation mismatches retry the whole gate.
func (r *Registry) TabPost(tabID, path string, body map[string]any) error {
	gated := path == "/goal/resume" || path == "/compact" || path == "/summarize"
	for {
		revision, admittedGen := "", uint64(0)
		if gated {
			var err error
			revision, admittedGen, err = r.ensureRemoteModelSettings(tabID)
			if err != nil {
				return err
			}
		}
		client, base, expectedPath, err := r.TabCommandTarget(tabID)
		if err != nil {
			return err
		}
		if !r.TabAdmissionCurrent(tabID, admittedGen) {
			continue
		}
		ctx, cancel := CommandContext(r.bootContext())
		var payload []byte
		if body != nil {
			payload, _ = json.Marshal(body)
		}
		err = ServePostForSession(ctx, client, ServeURL(base, path), payload, expectedPath, revision)
		cancel()
		return err
	}
}

// TabGet issues a tab-scoped GET against the tab's live serve client.
func (r *Registry) TabGet(tabID, path string) (json.RawMessage, error) {
	client, base, err := r.TabCommandClient(tabID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := CommandContext(r.bootContext())
	defer cancel()
	return ServeGet(ctx, client, ServeURL(base, path))
}

// SubmitTab submits user input to the tab's active session. The always-gated
// form carries the model-settings admission header; admission generation
// mismatches (a reconnect replaced the serve) re-run the whole gate.
func (r *Registry) SubmitTab(tabID, text string) error {
	for {
		revision, admittedGen, err := r.ensureRemoteModelSettings(tabID)
		if err != nil {
			return err
		}
		client, base, expectedPath, err := r.TabCommandTarget(tabID)
		if err != nil {
			return err
		}
		if !r.TabAdmissionCurrent(tabID, admittedGen) {
			continue
		}
		ctx, cancel := CommandContext(r.bootContext())
		body, _ := json.Marshal(map[string]string{"input": text})
		err = ServePostForSession(ctx, client, ServeURL(base, "/submit"), body, expectedPath, revision)
		cancel()
		return err
	}
}

// CancelTab requests a cooperative turn cancellation.
func (r *Registry) CancelTab(tabID string) error {
	client, base, expectedPath, err := r.TabCommandTarget(tabID)
	if err != nil {
		return err
	}
	ctx, cancel := CommandContext(r.bootContext())
	defer cancel()
	return ServePostForSession(ctx, client, ServeURL(base, "/cancel"), nil, expectedPath)
}

// ApproveTab answers a tool-approval request. Serve takes
// {id, allow, session, persist}; preserve the same once/session/persistent
// scopes exposed by the local approval surface.
func (r *Registry) ApproveTab(tabID, callID, decision string) error {
	client, base, expectedPath, err := r.TabCommandTarget(tabID)
	if err != nil {
		return err
	}
	ctx, cancel := CommandContext(r.bootContext())
	defer cancel()
	decision = strings.ToLower(strings.TrimSpace(decision))
	allow, session, persist := false, false, false
	switch decision {
	case "allow", "once":
		allow = true
	case "session":
		allow, session = true, true
	case "persist", "persistent", "project":
		allow, session, persist = true, true, true
	case "deny":
	default:
		return fmt.Errorf("invalid remote approval decision %q", decision)
	}
	body, _ := json.Marshal(map[string]any{"id": callID, "allow": allow, "session": session, "persist": persist})
	if err := ServePostForSession(ctx, client, ServeURL(base, "/approve"), body, expectedPath); err != nil {
		return err
	}
	r.ClearRemotePendingEvent(tabID, "approval_request", callID)
	return nil
}

// ResolveTabPlanDecision preserves the three distinct exit_plan_mode
// outcomes that the generic approval boolean cannot represent. Revision text
// travels in the same Serve request so the controller can durably stage it
// before resolving the approval; a tunnel failure can no longer split the
// decision from the requested revision.
func (r *Registry) ResolveTabPlanDecision(tabID, callID, action, feedback string) error {
	client, base, expectedPath, err := r.TabCommandTarget(tabID)
	if err != nil {
		return err
	}
	action = strings.ToLower(strings.TrimSpace(action))
	switch action {
	case "start_execution", "revise_plan", "exit_plan":
	default:
		return fmt.Errorf("invalid remote plan decision %q", action)
	}
	ctx, cancel := CommandContext(r.bootContext())
	defer cancel()
	body, _ := json.Marshal(map[string]string{"id": callID, "action": action, "feedback": strings.TrimSpace(feedback)})
	if err := ServePostForSession(ctx, client, ServeURL(base, "/plan-decision"), body, expectedPath); err != nil {
		return err
	}
	r.ClearRemotePendingEvent(tabID, "approval_request", callID)
	return nil
}

// AnswerTab preserves the batch ask id at the top level and sends every
// question's own id/selections in the Serve AskAnswer wire shape.
func (r *Registry) AnswerTab(tabID, callID string, answers []RemoteAskAnswer) error {
	client, base, expectedPath, err := r.TabCommandTarget(tabID)
	if err != nil {
		return err
	}
	ctx, cancel := CommandContext(r.bootContext())
	defer cancel()
	body, _ := json.Marshal(map[string]any{
		"id":      callID,
		"answers": answers,
	})
	if err := ServePostForSession(ctx, client, ServeURL(base, "/answer"), body, expectedPath); err != nil {
		return err
	}
	r.ClearRemotePendingEvent(tabID, "ask_request", callID)
	return nil
}

// RotateTabSession starts a fresh session ("/new") or clears the active
// transcript ("/clear") through Serve's dedicated session-rotation endpoint.
// Rotation intentionally bypasses /submit so the frontend does not create an
// optimistic conversational turn for /clear.
func (r *Registry) RotateTabSession(tabID, path string) error {
	r.Mu.Lock()
	tab := r.Tabs[tabID]
	if tab == nil {
		r.Mu.Unlock()
		return fmt.Errorf("remote tab %q is not connected", tabID)
	}
	r.Mu.Unlock()
	tab.SessionMu.Lock()
	defer tab.SessionMu.Unlock()
	r.Mu.Lock()
	if r.Tabs[tabID] != tab {
		r.Mu.Unlock()
		return fmt.Errorf("remote tab %q closed while starting a new session", tabID)
	}
	if tab.Client == nil {
		if path != "/new" {
			r.Mu.Unlock()
			return fmt.Errorf("remote tab %q is not connected", tabID)
		}
		tab.Session.NewSession = true
		tab.Session.Name = ""
		tab.Session.Path = ""
		if tab.Routing.CurrentPath != "" {
			tab.Routing.CurrentPath = ""
			tab.Routing.PathRevision++
		}
		tab.Routing.Revision++
		r.Mu.Unlock()
		return nil
	}
	client, base := tab.Client, tab.Base
	requestPath := tab.Routing.CurrentPath
	requestPathRevision := tab.Routing.PathRevision
	r.Mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	rotatedPath, err := ServePostSessionPathForSession(ctx, client, ServeURL(base, path), nil, requestPath)
	if err != nil {
		// Session rotation can be rejected while the current remote turn is active.
		// That does not invalidate the attached session or its event pump, so
		// return an action error while leaving the tab ready and observable.
		return err
	}
	target := ServeSessionEntry{Path: rotatedPath, Current: true}
	title := r.localizedDefaultTopicTitle()
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	r.Mu.Lock()
	if r.Tabs[tabID] != tab || tab.Client != client {
		r.Mu.Unlock()
		return fmt.Errorf("remote tab %q changed while starting a new session", tabID)
	}
	if tab.Routing.PathRevision != requestPathRevision || tab.Routing.CurrentPath != requestPath {
		alreadyAdopted := tab.Routing.CurrentPath == target.Path
		r.Mu.Unlock()
		if alreadyAdopted {
			r.saveTabsFromRemote()
		}
		// A session_changed frame won the race. Its foreground identity is newer
		// than this HTTP response, even when a second rotation already moved on.
		return nil
	}
	tab.TopicTitle = title
	tab.Session.Reset = true
	tab.Session.NewSession = true
	tab.Session.Name = target.Name
	tab.Session.Path = target.Path
	tab.Routing.CurrentPath = target.Path
	tab.Routing.PathRevision++
	tab.Routing.Revision++
	tab.PendingEvents = nil
	tab.Runtime.Revision++
	tab.Runtime.Running = false
	tab.Runtime.TurnStartedAt = 0
	tab.Runtime.PendingPrompt = false
	tab.Runtime.BackgroundJobs = 0
	tab.Runtime.CancelRequested = false
	tab.Runtime.Cancellable = false
	meta := RemoteTabMetaLocked(tab)
	r.Mu.Unlock()
	r.emitRemoteEvent("remote-tab:updated", meta)
	r.saveTabsFromRemote()
	r.EmitRemoteTabStateLocked(tab, "ready", "")
	return nil
}

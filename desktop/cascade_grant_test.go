package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"reasonix/desktop/internal/desktop/heartbeat"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/permission"
	"reasonix/internal/provider"
	"reasonix/internal/sessioncollab"
	"reasonix/internal/tool"
)

func TestCascadeGrantApprovalRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name                            string
		senders                         []string
		initialID, lateID               string
		expired                         bool
		before, replace, idle, grace    bool
		wantAsks, wantLocal, wantWrites int
	}{
		{name: "current", initialID: "m1", wantAsks: 1, wantWrites: 1},
		{name: "delivered", senders: []string{"sc_a"}, wantAsks: 1, wantWrites: 1},
		{name: "same sender new message", senders: []string{"sc_a", "sc_a"}, wantLocal: 1},
		{name: "A-B-A before first lookup", senders: []string{"sc_a", "sc_b", "sc_a"}, wantLocal: 1},
		{name: "no grant", grace: true, wantLocal: 1},
		{name: "expired", initialID: "m1", expired: true, grace: true, wantLocal: 1},
		{name: "late same message", lateID: "m1", grace: true, wantLocal: 1, wantAsks: 1, wantWrites: 1},
		{name: "late different message", lateID: "m2", grace: true, wantLocal: 1},
		{name: "renewed before ask", initialID: "m1", before: true, wantLocal: 1},
		{name: "A-B-A", initialID: "m1", replace: true, wantAsks: 1, wantLocal: 1},
		{name: "A-B-A then grace", initialID: "m1", replace: true, grace: true, wantAsks: 1, wantLocal: 1},
		{name: "idle", initialID: "m1", idle: true, wantLocal: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := isolateDesktopUserDirs(t)
			t.Chdir(dir)
			cfg, err := config.Load()
			if err != nil {
				t.Fatal(err)
			}
			if err := cfg.SetExperimentalCascadeApproval(true); err != nil {
				t.Fatal(err)
			}
			if err := cfg.SaveTo(filepath.Join(os.Getenv("REASONIX_HOME"), "config.toml")); err != nil {
				t.Fatal(err)
			}
			cards := make(chan event.Event, 8)
			runner := &exactTurnRunner{started: make(chan struct{})}
			parent := control.New(control.Options{
				SessionDir: dir, SessionPath: sessionFileWithContact(t, dir, "source", "sc_a"),
				Runner: runner, ApprovalTimeout: 5 * time.Second,
				Sink: event.FuncSink(func(e event.Event) {
					if e.Kind == event.AskRequest {
						cards <- e
					}
				}),
			})
			t.Cleanup(parent.Close)
			parent.SetTurnEventRoutingMetadata("source-runtime", "")
			if !tc.idle {
				parent.Submit("hold")
				waitTestSignal(t, runner.started, "source did not start")
			}
			writer := &tl2516Writer{}
			reg := tool.NewRegistry()
			reg.Add(writer)
			prov := &tl2516Scripted{turns: [][]provider.Chunk{
				{{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{ID: "w1", Name: "write_file", Arguments: `{"path":"sample.txt"}`}}, {Type: provider.ChunkDone}},
				{{Type: provider.ChunkText, Text: "done"}, {Type: provider.ChunkDone}},
			}}
			ag := agent.New(prov, reg, agent.NewSession(""), agent.Options{}, event.Discard)
			renew := tc.before
			child := control.New(control.Options{
				SessionDir: dir, SessionPath: sessionFileWithContact(t, dir, "target", "sc_c"),
				// tl2681: the explicit ask rule keeps the fallback panel
				// interactive in the auto posture (rule hits are never
				// auto-drained) while delegated hops clear the ask-mode gate.
				Runner: ag, Executor: ag, Policy: permission.New("ask", nil, []string{"write_file"}, nil), ApprovalTimeout: 5 * time.Second,
				Autopilot: tc.grace, AutopilotMaxRuntime: time.Minute, AutopilotApprovalGrace: time.Millisecond, ApprovalTier: control.ApprovalTierParent,
				OnCascadeDelegate: cascadeDelegateFor,
				OnCascadeSourceCapability: func(source string) *control.CascadeSource {
					if renew {
						renew = false
						registerCascadeGrant("sc_c", "sc_a", tc.initialID)
					}
					return cascadeSourceCapabilityFor(source)
				},
				Sink: event.FuncSink(func(e event.Event) {
					if e.Kind == event.ApprovalRequest && tc.lateID != "" {
						registerCascadeGrant("sc_c", "sc_a", tc.lateID)
					}
					if e.Kind == event.ApprovalRequest || e.Kind == event.TurnDone {
						cards <- e
					}
				}),
			})
			t.Cleanup(child.Close)
			child.EnableInteractiveApproval()
			// tl2681: EnableInteractiveApproval pins ask mode — the delegated
			// child runs auto, and the source tab "a" stays focused so its
			// capability declares a live answer surface (reads activeTab).
			child.SetToolApprovalMode(control.ToolApprovalAuto)
			old := cascadeApp
			cascadeApp = &App{topicState: desktopTopicState, tabs: map[string]*WorkspaceTab{
				"a": {ID: "a", Ctrl: parent}, "c": {ID: "c", Ctrl: child},
			}, activeTabID: "a"}
			t.Cleanup(func() {
				cascadeApp = old
				cascadeGrantsMu.Lock()
				delete(cascadeGrants, "sc_c")
				cascadeGrantsMu.Unlock()
			})
			if len(tc.senders) != 0 {
				deliverCascadeQueue(t, child, tc.senders)
			} else {
				if tc.initialID != "" {
					registerCascadeGrant("sc_c", "sc_a", tc.initialID)
				}
				if tc.expired {
					cascadeGrantsMu.Lock()
					g := cascadeGrants["sc_c"]
					g.grantedAt = time.Now().Add(-cascadeGrantTTL)
					cascadeGrants["sc_c"] = g
					cascadeGrantsMu.Unlock()
				}
				r, err := child.TryEnqueueFollowup(control.InboxRequest{
					Submit: "synthetic", Source: "collab:sc_a", CollabMailTo: "sc_c", CollabMsgID: "m1",
				})
				if err != nil || r.Paused || r.Idempotent {
					t.Fatalf("child admission = %+v, err = %v", r, err)
				}
			}
			asks, local := 0, 0
			deadline := time.After(10 * time.Second)
			for {
				select {
				case e := <-cards:
					if e.Kind == event.TurnDone {
						if e.Err != nil || asks != tc.wantAsks || local != tc.wantLocal || writer.count() != tc.wantWrites {
							t.Fatalf("asks=%d local=%d writes=%d err=%v", asks, local, writer.count(), e.Err)
						}
						return
					}
					if writer.count() != 0 || e.TurnID == "" {
						t.Fatalf("before decision: kind=%v turn=%q writes=%d", e.Kind, e.TurnID, writer.count())
					}
					if len(tc.senders) > 1 {
						if err := child.SetInboxPaused(true); err != nil {
							t.Fatal(err)
						}
					}
					if e.Kind == event.ApprovalRequest {
						local++
						if tc.grace {
							continue
						}
						if err := child.ResolvePromptExact(control.PromptIdentity{PromptID: e.ItemID, TurnID: e.TurnID, Kind: control.PromptApproval}, control.PromptAnswer{}); err != nil {
							t.Fatal(err)
						}
						continue
					}
					asks++
					if tc.replace {
						registerCascadeGrant("sc_c", "sc_b", "m2")
						registerCascadeGrant("sc_c", "sc_a", tc.initialID)
					}
					id := control.PromptIdentity{PromptID: e.ItemID, TurnID: e.Ask.TurnID, RuntimeEpoch: "source-runtime", Kind: control.PromptAsk}
					reply := control.PromptAnswer{Questions: []event.AskAnswer{{QuestionID: "approval-write_file", Selected: []string{"Allow"}}}}
					if err := parent.ResolvePromptExact(id, reply); err != nil {
						t.Fatal(err)
					}
					if err := parent.ResolvePromptExact(id, reply); err == nil {
						t.Fatal("duplicate answer accepted")
					}
				case <-deadline:
					t.Fatalf("missing outcome: asks=%d local=%d writes=%d", asks, local, writer.count())
				}
			}
		})
	}
}

func deliverCascadeQueue(t *testing.T, child *control.Controller, senders []string) {
	t.Helper()
	old := control.CollabInboxMergeMode()
	control.SetCollabInboxMergeMode(control.CollabInboxMergeOff)
	t.Cleanup(func() { control.SetCollabInboxMergeMode(old) })
	if err := child.SetInboxPaused(true); err != nil {
		t.Fatal(err)
	}
	mail := sessioncollab.NewSessionMailStore(config.SessionCollabMailDir())
	pump := newSessionCollabPump(cascadeApp)
	target := sessionCollabTarget{tabID: "c", contactID: "sc_c", ctrl: child}
	for i, sender := range senders {
		msg, err := mail.Deliver(context.Background(), sessioncollab.MailMessage{
			From: sender, To: target.contactID, Body: fmt.Sprintf("task %d", i), Delivery: "followup",
		})
		if err != nil {
			t.Fatal(err)
		}
		n, refused, err := pump.deliverToTarget(target, &collabConfigPass{})
		if err != nil || n != 1 || refused != 0 {
			t.Fatalf("delivery %d: delivered=%d refused=%d err=%v", i, n, refused, err)
		}
		snap := child.InboxSnapshot()
		if !snap.Paused || len(snap.Items) != i+1 || snap.Items[i].CollabMsgID != msg.ID || msg.ID == "" {
			t.Fatalf("delivery %d did not queue the expected message", i)
		}
		cascadeGrantsMu.Lock()
		grant := cascadeGrants[target.contactID]
		cascadeGrantsMu.Unlock()
		if grant.source != sender || grant.messageID != msg.ID {
			t.Fatalf("delivery %d registered the wrong sender or message", i)
		}
	}
	if err := child.SetInboxPaused(false); err != nil {
		t.Fatal(err)
	}
}

// Task 225: the grant registry binds a dispatched session (target) to its
// task source for the 24h window; the delegate resolver honors it only while
// fresh and only when the source runtime is visible.
func TestCascadeGrantRegistryAndExpiry(t *testing.T) {
	t.Run("empty selfPath is never delegated", func(t *testing.T) {
		registerCascadeGrant("", "sc_a", "m1")
		if _, _, ok := cascadeDelegateFor(""); ok {
			t.Fatal("an empty session path must keep the prompt local")
		}
	})
	t.Run("expired grant keeps the prompt local", func(t *testing.T) {
		dir := isolateDesktopUserDirs(t)
		child := sessionFileWithContact(t, dir, "child", "sc_child")
		parent := sessionFileWithContact(t, dir, "parent", "sc_source")
		ctrl := control.New(control.Options{SessionDir: dir, SessionPath: parent, Sink: event.Discard})
		t.Cleanup(ctrl.Close)
		old := cascadeApp
		cascadeApp = &App{topicState: desktopTopicState, tabs: map[string]*WorkspaceTab{
			"child":  {ID: "child", Ctrl: pathedStub{path: child}},
			"parent": {ID: "parent", Ctrl: ctrl, TopicID: "source-topic"},
		}}
		t.Cleanup(func() {
			cascadeApp = old
			cascadeGrantsMu.Lock()
			delete(cascadeGrants, "sc_child")
			cascadeGrantsMu.Unlock()
		})
		registerCascadeGrant("sc_child", "sc_source", "m1")
		d, source, ok := cascadeDelegateFor(child)
		fresh, bound := d.(control.CascadeGrant)
		if !ok || !bound || fresh.Controller != ctrl || fresh.Generation == 0 || fresh.MessageID != "m1" || source != "sc_source" {
			t.Fatal("fresh dispatch must reach the live source")
		}
		if src := cascadeSourceCapabilityFor("sc_source"); src == nil || src.Heartbeat || !src.AskResponder || !src.Liveness {
			t.Fatalf("ordinary source must be available before the heartbeat stamp: %+v", src)
		}
		if _, _, ok := cascadeDelegateFor(parent); ok {
			t.Fatal("the adjacent session inherited the child's grant")
		}
		synctest.Test(t, func(t *testing.T) {
			registerCascadeGrant("sc_child", "sc_source", "m1")
			time.Sleep(24*time.Hour - time.Nanosecond)
			d, _, ok := cascadeDelegateFor(child)
			renewed, bound := d.(control.CascadeGrant)
			if !ok || !bound || renewed.Controller != ctrl || renewed.Generation == fresh.Generation {
				t.Fatal("grant expired before 24h")
			}
			time.Sleep(time.Nanosecond)
			if _, _, ok := cascadeDelegateFor(child); ok {
				t.Error("grant still valid at exactly 24h")
			}
			time.Sleep(time.Nanosecond)
			if _, _, ok := cascadeDelegateFor(child); ok {
				t.Error("grant still valid after 24h")
			}
		})
		registerCascadeGrant("sc_child", "sc_source", "m2")
		if err := cascadeApp.topicState.MarkTopicOrigin("", "source-topic", heartbeat.HeartbeatTopicOrigin, "scheduled"); err != nil {
			t.Fatal(err)
		}
		if src := cascadeSourceCapabilityFor("sc_source"); src == nil || !src.Heartbeat {
			t.Fatalf("live heartbeat must be identified for the route screen: %+v", src)
		}
		delete(cascadeApp.tabs, "parent")
		if _, _, ok := cascadeDelegateFor(child); ok {
			t.Fatal("removing the source must invalidate the live route")
		}
	})
	t.Run("self-dispatch is ignored", func(t *testing.T) {
		registerCascadeGrant("sc_self", "sc_self", "m1")
		cascadeGrantsMu.Lock()
		_, has := cascadeGrants["sc_self"]
		cascadeGrantsMu.Unlock()
		if has {
			t.Fatal("a session must not grant cascade to itself")
		}
	})
	t.Run("fresh grant is registered with the source", func(t *testing.T) {
		registerCascadeGrant("sc_fresh", "sc_parent", "m1")
		registerCascadeGrant("sc_fresh", "sc_other", " ")
		cascadeGrantsMu.Lock()
		g, has := cascadeGrants["sc_fresh"]
		delete(cascadeGrants, "sc_fresh")
		cascadeGrantsMu.Unlock()
		if !has || g.source != "sc_parent" || g.messageID != "m1" {
			t.Fatalf("the grant must record the source: %+v", g)
		}
	})
}

// Task 365 C5: the first message of create_collab_session rides the steer
// path, which never runs the mail pump's onDelivered hook — the grant that
// binds the child to its task source has to be registered at the delivery
// site itself. This is a wiring assertion: the register call must sit inside
// the successful Deliver branch of queueCollabFirstMessage, with the same
// target/source orientation as onDelivered (recipient, sender).
func TestFirstMessageDeliveryBindsCascadeGrant(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("session_collab_create.go"))
	if err != nil {
		t.Fatal(err)
	}
	code := string(src)
	queueIdx := strings.Index(code, "func (a *App) queueCollabFirstMessage")
	if queueIdx < 0 {
		t.Fatal("queueCollabFirstMessage not found")
	}
	body := code[queueIdx:]
	if !strings.Contains(body, "registerCascadeGrant(msg.To, msg.From, msg.ID)") {
		t.Fatal("queueCollabFirstMessage must bind the cascade grant on successful delivery (task 365 C5)")
	}
	if !strings.Contains(body, "Task 365 C5") {
		t.Fatal("the grant binding must carry the task-365 rationale comment")
	}
}

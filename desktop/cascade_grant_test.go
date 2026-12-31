package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"reasonix/desktop/internal/desktop/heartbeat"
	"reasonix/internal/control"
	"reasonix/internal/event"
)

// Task 225: the grant registry binds a dispatched session (target) to its
// task source for the 24h window; the delegate resolver honors it only while
// fresh and only when the source runtime is visible.
func TestCascadeGrantRegistryAndExpiry(t *testing.T) {
	t.Run("empty selfPath is never delegated", func(t *testing.T) {
		registerCascadeGrant("", "sc_a")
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
		registerCascadeGrant("sc_child", "sc_source")
		if d, source, ok := cascadeDelegateFor(child); !ok || d != ctrl || source != "sc_source" {
			t.Fatal("fresh dispatch must reach the live source")
		}
		if src := cascadeSourceCapabilityFor("sc_source"); src == nil || src.Heartbeat || !src.AskResponder || !src.Liveness {
			t.Fatalf("ordinary source must be available before the heartbeat stamp: %+v", src)
		}
		if _, _, ok := cascadeDelegateFor(parent); ok {
			t.Fatal("the adjacent session inherited the child's grant")
		}
		synctest.Test(t, func(t *testing.T) {
			registerCascadeGrant("sc_child", "sc_source")
			time.Sleep(24*time.Hour - time.Nanosecond)
			if d, _, ok := cascadeDelegateFor(child); !ok || d != ctrl {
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
		registerCascadeGrant("sc_child", "sc_source")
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
		registerCascadeGrant("sc_self", "sc_self")
		cascadeGrantsMu.Lock()
		_, has := cascadeGrants["sc_self"]
		cascadeGrantsMu.Unlock()
		if has {
			t.Fatal("a session must not grant cascade to itself")
		}
	})
	t.Run("fresh grant is registered with the source", func(t *testing.T) {
		registerCascadeGrant("sc_fresh", "sc_parent")
		cascadeGrantsMu.Lock()
		g, has := cascadeGrants["sc_fresh"]
		cascadeGrantsMu.Unlock()
		if !has || g.source != "sc_parent" {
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
	if !strings.Contains(body, "registerCascadeGrant(item.ContactID, from)") {
		t.Fatal("queueCollabFirstMessage must bind the cascade grant on successful delivery (task 365 C5)")
	}
	if !strings.Contains(body, "Task 365 C5") {
		t.Fatal("the grant binding must carry the task-365 rationale comment")
	}
}

package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

type tl2514HeldProvider struct {
	started    chan struct{}
	cancelled  chan struct{}
	release    chan struct{}
	startOnce  sync.Once
	cancelOnce sync.Once
}

func (p *tl2514HeldProvider) Name() string { return "tl2514-held" }

func (p *tl2514HeldProvider) Stream(ctx context.Context, _ provider.Request) (<-chan provider.Chunk, error) {
	p.startOnce.Do(func() { close(p.started) })
	select {
	case <-ctx.Done():
		p.cancelOnce.Do(func() { close(p.cancelled) })
		<-p.release
	case <-p.release:
	}
	ch := make(chan provider.Chunk, 2)
	ch <- provider.Chunk{Type: provider.ChunkText, Text: "held turn finished"}
	ch <- provider.Chunk{Type: provider.ChunkDone}
	close(ch)
	return ch, nil
}

func newTl2514HeldController(t *testing.T, label string, prov *tl2514HeldProvider) *control.Controller {
	t.Helper()
	root := t.TempDir()
	runner := agent.New(prov, tool.NewRegistry(), agent.NewSession(""), agent.Options{}, event.Discard)
	done := make(chan struct{}, 1)
	ctrl := control.New(control.Options{
		Runner: runner, Executor: runner, Sink: event.FuncSink(func(e event.Event) {
			if e.Kind == event.TurnDone {
				done <- struct{}{}
			}
		}),
		SessionDir: root, SessionPath: filepath.Join(root, "session.jsonl"), Label: label,
	})
	t.Cleanup(func() {
		// Controller.Close cancels a running provider but does not wait for
		// TurnDone to finish persisting the synthetic session.
		defer ctrl.Close()
		close(prov.release)
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Errorf("%s did not finish after the provider was released", label)
			return
		}
		if boundary, pending := ctrl.TurnFinishingDone(); pending {
			select {
			case <-boundary:
			case <-time.After(15 * time.Second):
				t.Errorf("%s TurnDone was not delivered", label)
			}
		}
	})
	ctrl.SubmitUserTurn(label, label)
	select {
	case <-prov.started:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s turn did not reach provider", label)
	}
	return ctrl
}

func TestGatewayTabCancelRealControllerTargetTL2514(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	targetProvider := &tl2514HeldProvider{started: make(chan struct{}), cancelled: make(chan struct{}), release: make(chan struct{})}
	otherProvider := &tl2514HeldProvider{started: make(chan struct{}), cancelled: make(chan struct{}), release: make(chan struct{})}
	targetCtrl := newTl2514HeldController(t, "target", targetProvider)
	otherCtrl := newTl2514HeldController(t, "other", otherProvider)
	target := &WorkspaceTab{ID: "tl2514-target", Scope: "global", SessionGeneration: 4, Ctrl: targetCtrl}
	other := &WorkspaceTab{ID: "tl2514-other", Scope: "global", SessionGeneration: 9, Ctrl: otherCtrl}
	app.mu.Lock()
	app.tabs = map[string]*WorkspaceTab{target.ID: target, other.ID: other}
	app.tabOrder = []string{target.ID, other.ID}
	app.mu.Unlock()

	turnID := targetCtrl.RuntimeStatus().TurnID
	if turnID == "" {
		t.Fatal("target controller has no active turn id")
	}
	assertUnchanged := func(t *testing.T, label string) {
		t.Helper()
		if got := targetCtrl.RuntimeStatus().StopLevel; got != control.StopLevelNone {
			t.Fatalf("%s changed target stop level to %d", label, got)
		}
		select {
		case <-targetProvider.cancelled:
			t.Fatalf("%s cancelled the target turn", label)
		default:
		}
	}

	for _, tc := range []struct {
		name string
		body string
		code string
	}{
		{"old_turn", `{"expectedBindVersion":"` + tabBindVersion(target.SessionGeneration) + `","expectedTurnId":"stale-turn"}`, "turn_changed"},
		{"wrong_binding", `{"expectedBindVersion":"` + tabBindVersion(target.SessionGeneration+1) + `","expectedTurnId":"` + turnID + `"}`, "bind_conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := app.gatewayTabAction(target.ID, "cancel", "test-device", []byte(tc.body))
			if resp.Status != 409 || resp.Code != tc.code {
				t.Fatalf("cancel = %+v, want 409 %s", resp, tc.code)
			}
			assertUnchanged(t, tc.name)
		})
	}

	body, err := json.Marshal(tabActionExpectations{
		ExpectedBindVersion: tabBindVersion(target.SessionGeneration),
		ExpectedTurnID:      turnID,
	})
	if err != nil {
		t.Fatal(err)
	}
	resp := app.gatewayTabAction(target.ID, "cancel", "test-device", body)
	payload, ok := resp.Payload.(map[string]any)
	if resp.Code != "" || !ok || payload["status"] != "stop_requested" || payload["stopLevel"] != control.StopLevelNormal {
		t.Fatalf("current-turn cancel = %+v, want L1 stop_requested", resp)
	}
	if got := targetCtrl.RuntimeStatus().StopLevel; got != control.StopLevelNormal {
		t.Fatalf("target stop level = %d, want L1", got)
	}
	select {
	case <-targetProvider.cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("current L1 cancel did not cancel target provider context")
	}
	if got := otherCtrl.RuntimeStatus().StopLevel; got != control.StopLevelNone {
		t.Fatalf("other tab stop level = %d, want unchanged", got)
	}
	select {
	case <-otherProvider.cancelled:
		t.Fatal("target cancel reached the other tab provider")
	default:
	}
}

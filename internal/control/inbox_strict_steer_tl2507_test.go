package control

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/sessioninbox"
	"reasonix/internal/tool"
)

func TestFollowupReplayDispatchesOnceTL2507(t *testing.T) {
	c, runner, done := newInboxDispatchController(t)
	if err := c.SetInboxPaused(true); err != nil {
		t.Fatal(err)
	}
	req := InboxRequest{Submit: "one followup", Idempotency: "one-key"}
	first, err := c.TryEnqueueFollowup(req)
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.TryEnqueueFollowup(req)
	if err != nil || !second.Idempotent || second.ItemID != first.ItemID {
		t.Fatalf("replayed followup = %+v, %v", second, err)
	}
	if err := c.SetInboxPaused(false); err != nil {
		t.Fatal(err)
	}
	if got := waitForInboxDispatch(t, c, runner); got != req.Submit {
		t.Fatalf("dispatched %q", got)
	}
	waitForInboxTurnDone(t, c, done)
	waitIdle(t, c)
	if len(c.InboxSnapshot().Items) != 0 || len(runner.inputs) != 0 {
		t.Fatal("duplicate followup remained or ran again")
	}
}

func TestStrictSteerAdmissionTL2507(t *testing.T) {
	for _, scenario := range []string{"pause", "end", "replace", "stop", "replay"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			prov := &inboxSteerProvider{started: make(chan struct{}), release: make(chan struct{})}
			sess := agent.NewSession("sys")
			exec := agent.New(prov, tool.NewRegistry(), sess, agent.Options{}, event.Discard)
			sink, done, _ := collectSink()
			c := New(Options{Runner: exec, Executor: exec, Sink: sink, SessionDir: dir, SessionPath: filepath.Join(dir, "s.jsonl")})
			defer c.autosaveWG.Wait()
			defer c.Close()
			release := sync.OnceFunc(func() { close(prov.release) })
			defer release()
			c.Submit("hold the first turn")
			waitForSignal(t, "first turn", prov.started)
			turnID := c.RuntimeStatus().TurnID
			if turnID == "" {
				t.Fatal("missing active turn")
			}
			req := InboxRequest{ExpectedSessionPath: c.SessionPath(), Submit: "strict-only-guidance", Idempotency: "strict-key", Source: "gateway-inbox:test"}
			if scenario == "stop" || scenario == "replay" {
				rec, err := c.TryEnqueueStrictSteerForTurn(turnID, req)
				if err != nil || rec.Disposition != sessioninbox.DispositionSteerAccepted {
					t.Fatalf("admission = %+v, %v", rec, err)
				}
				if scenario == "stop" {
					c.Cancel()
				} else {
					command := req
					command.Idempotency, command.Submit = "mgmt-key", "/compact"
					if _, err := c.TryEnqueueStrictSteerForTurn(turnID, command); !errors.Is(err, sessioninbox.ErrInvalidState) {
						t.Fatalf("deferred command = %v", err)
					}
					second, err := c.TryEnqueueStrictSteerForTurn(turnID, req)
					if err != nil || !second.Idempotent || second.ItemID != rec.ItemID {
						t.Fatalf("replay = %+v, %v", second, err)
					}
					if _, err := c.TryEnqueueFollowup(req); !errors.Is(err, sessioninbox.ErrIdempotencyConflict) {
						t.Fatalf("same key reused as followup: %v", err)
					}
					release()
				}
				waitForDone(t, done)
				waitIdle(t, c)
				if items := c.InboxSnapshot().Items; len(items) != 0 {
					t.Fatalf("accepted steer left work for another turn: %+v", items)
				}
				if scenario == "replay" {
					count := 0
					for _, msg := range sess.Snapshot() {
						count += strings.Count(msg.Content, req.Submit)
					}
					if count != 1 {
						t.Fatalf("steer applied %d times", count)
					}
				} else if len(prov.requests) != 1 {
					t.Fatal("stop replayed strict steer into a followup")
				}
				return
			}

			// Suspend after reference resolution. Let a competing pause, finish,
			// or full replacement win before the final admission decision.
			prepared, resume := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(resume) })
			defer unblock()
			c.inbox.mu.Lock()
			c.inbox.beforePreparedAdmission = func() { close(prepared); <-resume }
			c.inbox.mu.Unlock()
			result := make(chan error, 1)
			go func() {
				_, err := c.TryEnqueueStrictSteerForTurn(turnID, req)
				result <- err
			}()
			waitForSignal(t, "steer preparation", prepared)
			c.inbox.mu.Lock()
			c.inbox.beforePreparedAdmission = nil
			c.inbox.mu.Unlock()
			want := ErrInboxSessionChanged
			if scenario == "pause" {
				if err := c.SetInboxPaused(true); err != nil {
					t.Fatal(err)
				}
				want = sessioninbox.ErrPaused
			} else {
				release()
				waitForDone(t, done)
				waitIdle(t, c)
				if scenario == "replace" {
					*prov = inboxSteerProvider{started: make(chan struct{}), release: make(chan struct{})}
					release = sync.OnceFunc(func() { close(prov.release) })
					defer release()
					c.Submit("hold the replacement turn")
					waitForSignal(t, "replacement turn", prov.started)
					if id := c.RuntimeStatus().TurnID; id == "" || id == turnID {
						t.Fatalf("turn was not replaced: %q", id)
					}
				}
			}
			unblock()
			if err := waitForValue(t, "strict admission result", result); !errors.Is(err, want) {
				t.Fatalf("admission error = %v, want %v", err, want)
			}
			if items := c.InboxSnapshot().Items; len(items) != 0 {
				t.Fatalf("rejected steer created work: %+v", items)
			}
			if _, found, err := c.LookupInboxReceipt(req.Idempotency); err != nil || found {
				t.Fatalf("rejected steer receipt: found=%v, err=%v", found, err)
			}
			if scenario != "end" {
				release()
				waitForDone(t, done)
				waitIdle(t, c)
				if len(prov.requests) != 1 {
					t.Fatal("rejected steer caused another provider request")
				}
			}
		})
	}
}

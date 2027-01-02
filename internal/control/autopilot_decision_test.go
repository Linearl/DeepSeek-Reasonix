package control

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/permission"
)

func startCountedApproval(ctx context.Context, c *Controller, executed *atomic.Int32) <-chan error {
	done := make(chan error, 1)
	go func() {
		allow, _, err := c.newInteractiveGate().Check(ctx, "write_file", []byte(`{"path":"sample.txt"}`), false)
		if allow {
			executed.Add(1)
		}
		done <- err
	}()
	return done
}

func TestAutopilotCascadeDecision(t *testing.T) {
	enableCascadeApproval(t)
	const window = time.Second
	for _, tc := range []struct {
		name, answer string
		wantRuns     int32
	}{
		{"leave", "Deny", 0},
		{"rearm", "Allow", 1},
		{"leave at expiry", "Deny", 0},
		{"deny at expiry", "Deny", 0},
		{"allow at expiry", "Allow", 1},
		{"deny then cancel", "Deny", 0},
		{"cancel", "", 0},
		{"cancel at expiry", "", 0},
		{"expiry", "", 1},
		{"hover budget", "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				mail := &askMailRecorder{}
				slow := tc.name == "deny at expiry" || tc.name == "allow at expiry"
				var delayed bool
				var cancel context.CancelFunc
				source, sink := askMailController(t, mail, func(opts *Options) {
					opts.Autopilot, opts.AutopilotMaxRuntime, opts.AutopilotAskWait = true, time.Minute, window
					panel := opts.Sink
					opts.Sink = event.FuncSink(func(e event.Event) {
						panel.Emit(e)
						if slow && e.Code == event.NoticeCodeDecisionReceipt {
							// The human owns the prompt. Hold its receipt until the
							// already-armed timer fires, before the buffered send.
							delayed = true
							time.Sleep(window)
						}
						if tc.name == "deny then cancel" && e.Code == event.NoticeCodeDecisionReceipt {
							cancel()
						}
					})
				})
				defer source.Close()
				source.SetToolApprovalMode(ToolApprovalYolo)
				source.SetTurnEventRoutingMetadata("source-runtime", "")
				release := make(chan struct{})
				defer synctest.Wait()
				defer close(release)
				if source.runGuarded(func(context.Context) error { <-release; return nil }) != turnStarted {
					t.Fatal("source turn did not start")
				}
				synctest.Wait()
				child := New(Options{
					Sink: event.Discard,
					// tl2681: the forwarded-decision matrix runs auto; the
					// explicit write_file ask rule keeps the approval alive
					// there (auto would clear an unruled write at the gate).
					Policy: permission.New("ask", nil, []string{"write_file"}, nil),
				})
				defer child.Close()
				child.SetToolApprovalMode(ToolApprovalAuto)
				child.onCascadeDelegate = func(string) (agent.Asker, string, bool) {
					// grant-d 契约：MessageID 绑定首次准入投递（与
					// delegatedApprovalContext 注入的 approvalSource.messageID
					// 同值），缺位即 hop 判 stale。断言语义（tl2644 决策矩阵）不变。
					return CascadeGrant{Controller: source, MessageID: "test-message", Generation: 1}, "source", true
				}
				ctx, cancel := context.WithCancel(delegatedApprovalContext(context.Background(), child, "source"))
				defer cancel()
				var executed atomic.Int32
				done := startCountedApproval(ctx, child, &executed)
				synctest.Wait()
				id := pendingIdentityFor(t, source, sink.lastAskID())
				if timer, ok := source.PendingAskTimer(id); !ok || timer.RemainingMs != window.Milliseconds() || executed.Load() != 0 {
					t.Fatalf("before decision: timer=%+v ok=%v executions=%d", timer, ok, executed.Load())
				}
				decider := AskDeciderHuman
				var wantErr error
				switch tc.name {
				case "leave", "rearm", "leave at expiry":
					func() {
						if tc.name == "leave at expiry" {
							// Delay the timer's claim, never the posture change.
							source.promptResolveMu.Lock()
							defer source.promptResolveMu.Unlock()
							time.Sleep(window)
						}
						if _, err := source.ApplyComposerProfile(false, ToolApprovalAsk, ""); err != nil || source.AutopilotActive() || source.ToolApprovalMode() != ToolApprovalAsk {
							t.Fatalf("switch to ask: %v", err)
						}
						if tc.name != "leave" && !source.ArmAutopilotPosture(0, window, true, false, time.Minute) {
							t.Fatal("rearm failed")
						}
					}()
					time.Sleep(2 * window)
					synctest.Wait()
					if got, ok := source.promptOwner.Identity(id.PromptID); !ok || got != id || len(done) != 0 || executed.Load() != 0 {
						t.Fatalf("old timer won: pending=%v returned=%d executions=%d", ok, len(done), executed.Load())
					}
					source.NotifyAskReattached(id.PromptID)
					synctest.Wait()
					if timer, ok := source.PendingAskTimer(id); ok && timer.State != "paused" {
						t.Fatalf("reopened old timer: %+v", timer)
					}
				case "expiry":
					decider = AskDeciderAutopilotAutoDecide
					time.Sleep(2 * window)
				case "deny then cancel":
					wantErr = context.Canceled
				case "hover budget":
					decider = AskDeciderAutopilotAutoDecide
					for range 2*askAutoDecideHoverFactor - 1 {
						time.Sleep(window / 2)
						source.NotifyAskActivity(id.PromptID)
						synctest.Wait()
					}
					if executed.Load() != 0 || len(done) != 0 {
						t.Fatal("hover budget expired early")
					}
					time.Sleep(window / 2)
				case "cancel", "cancel at expiry":
					decider, wantErr = AskDeciderCancelled, context.Canceled
					if tc.name == "cancel at expiry" {
						source.promptResolveMu.Lock()
						time.Sleep(window)
						cancel()
						source.promptResolveMu.Unlock()
					} else {
						cancel()
					}
				}
				answer := PromptAnswer{Questions: []event.AskAnswer{{QuestionID: "approval-write_file", Selected: []string{tc.answer}}}}
				if tc.answer != "" {
					if err := source.ResolvePromptExact(id, answer); err != nil {
						t.Fatal(err)
					}
					if slow && !delayed {
						t.Fatal("did not exercise slow receipt")
					}
				}
				synctest.Wait()
				select {
				case err := <-done:
					if !errors.Is(err, wantErr) || executed.Load() != tc.wantRuns {
						t.Fatalf("gate err=%v executions=%d, want %d", err, executed.Load(), tc.wantRuns)
					}
				default:
					t.Fatal("gate did not return")
				}
				if len(source.PendingPromptIdentities()) != 0 || len(child.PendingPromptIdentities()) != 0 {
					t.Fatal("prompt still pending after decision")
				}
				if err := source.ResolvePromptExact(id, answer); err == nil {
					t.Fatal("accepted late answer")
				}
				if tc.answer != "" {
					got, ok := source.FinalPromptDecision(id.PromptID)
					if !ok || got.Outcome != "answered" || len(got.Answers) != 1 || len(got.Answers[0].Selected) != 1 || got.Answers[0].Selected[0] != tc.answer {
						t.Fatalf("lost human decision: %+v", got)
					}
				}
				assertOneInitiatedOneDecided(t, mail, decider)
			})
		})
	}
}

func TestAutopilotApprovalGraceRearm(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		c := New(Options{
			Autopilot: true, AutopilotMaxRuntime: time.Minute, AutopilotApprovalGrace: time.Second,
			ApprovalTier: ApprovalTierParent, Sink: event.Discard,
		})
		defer c.Close()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var executed atomic.Int32
		done := startCountedApproval(ctx, c, &executed)
		synctest.Wait()
		ids := c.PendingPromptIdentities()
		if len(ids) != 1 || ids[0].Kind != PromptApproval {
			t.Fatalf("expected one local approval, got %v", ids)
		}
		c.ClearAutopilotPosture()
		if !c.ArmAutopilotPosture(time.Second, 0, false, false, time.Minute) {
			t.Fatal("rearm failed")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if len(done) != 0 || executed.Load() != 0 {
			t.Fatalf("stale grace returned: executions=%d", executed.Load())
		}
		c.Approve(ids[0].PromptID, false, false, false)
		synctest.Wait()
		if len(done) != 1 || <-done != nil || executed.Load() != 0 {
			t.Fatalf("manual denial failed: executions=%d", executed.Load())
		}
	})
}

func TestAutopilotRevokedAskWait(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	const window = time.Second
	for _, tc := range []struct {
		name      string
		questions []event.AskQuestion
	}{
		{"reversible", askActivityQuestion()},
		{"high risk", askTimeoutHighRiskQuestion},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, sink := askTimeoutController(t, true, window)
				defer c.Close()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				done := make(chan error, 1)
				go func() {
					_, err := c.Ask(ctx, tc.questions)
					done <- err
				}()
				synctest.Wait()
				id := pendingIdentityFor(t, c, sink.lastAskID())
				c.NotifyAskTakeover(id.PromptID, true)
				synctest.Wait()
				c.ClearAutopilotPosture()
				if !c.ArmAutopilotPosture(0, window, true, false, time.Minute) {
					t.Fatal("rearm failed")
				}
				c.NotifyAskTakeover(id.PromptID, false)
				c.NotifyAskReattached(id.PromptID)
				time.Sleep(2 * window)
				synctest.Wait()
				if len(done) != 0 || len(c.PendingPromptIdentities()) != 1 {
					t.Fatal("takeover release or reconnect rearmed a revoked timer")
				}
				cancel()
				synctest.Wait()
				if len(done) != 1 || !errors.Is(<-done, context.Canceled) || len(c.PendingPromptIdentities()) != 0 {
					t.Fatal("cancel did not retire the manual wait")
				}
				answers, err := c.Ask(context.Background(), askActivityQuestion())
				if err != nil || len(answers) != 1 || len(answers[0].Selected) != 1 || answers[0].Selected[0] != autopilotNoHumanAnswer {
					t.Fatalf("new generation lost auto-decision: answers=%v err=%v", answers, err)
				}
			})
		})
	}
}

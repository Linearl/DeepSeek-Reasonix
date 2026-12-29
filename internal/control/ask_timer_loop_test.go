package control

import (
	"context"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"reasonix/internal/event"
)

// Drive the actual Ask selects with virtual time. Wait after each signal so
// a later toggle cannot coalesce with one the loop has not consumed yet.
func TestPendingAskTimerLoop(t *testing.T) {
	const window = 4 * time.Second
	for _, scenario := range []string{"reversible", "high-risk", "interaction", "manual", "attended"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				highRisk := scenario == "high-risk"
				c, sink := askTimeoutController(t, highRisk, window)
				defer c.Close()
				if scenario == "attended" {
					c.ClearAutopilotPosture()
				}
				questions := askActivityQuestion()
				if highRisk {
					questions = askTimeoutHighRiskQuestion
				}
				c.SetTurnEventRoutingMetadata("timer-runtime", "")
				// Keep the turn live after Ask returns. A stale timer must not
				// disappear merely because the turn itself has ended.
				release := make(chan struct{})
				defer synctest.Wait()
				defer close(release)
				var answers []event.AskAnswer
				var err error
				done := make(chan struct{})
				c.runGuarded(func(ctx context.Context) error {
					answers, err = c.Ask(ctx, questions)
					close(done)
					<-release
					return err
				})
				synctest.Wait()
				id := pendingIdentityFor(t, c, sink.lastAskID())
				if id.Kind != PromptAsk || id.TurnID == "" || id.TurnID != c.RuntimeStatus().TurnID || id.RuntimeEpoch != "timer-runtime" {
					t.Fatalf("missing live Ask routing: %+v", id)
				}
				check := func(state string, rev uint64, remaining time.Duration) {
					t.Helper()
					synctest.Wait()
					got, ok := c.PendingAskTimer(id)
					if !ok || got.State != state || got.Revision != rev || got.RemainingMs != remaining.Milliseconds() {
						t.Fatalf("timer = %+v, ok=%v, want %s revision %d remaining %v", got, ok, state, rev, remaining)
					}
				}
				if scenario != "attended" {
					check("running", 1, window)
				} else if got, ok := c.PendingAskTimer(id); ok {
					t.Fatalf("attended Ask started a timer: %+v", got)
				}
				want := []event.AskAnswer{{QuestionID: "q1", Selected: []string{"table"}}}
				switch scenario {
				case "attended", "interaction", "manual":
					if scenario == "interaction" {
						c.NotifyAskInteraction(id.PromptID)
						synctest.Wait()
					}
					if scenario != "manual" {
						c.NotifyAskReattached(id.PromptID)
						synctest.Wait()
						if got, ok := c.PendingAskTimer(id); ok && (scenario == "attended" || got.State != "paused" || got.RemainingMs != 0) {
							t.Fatalf("unexpected timer during manual wait: %+v", got)
						}
						time.Sleep(2 * window)
					}
					if err := c.ResolvePromptExact(id, PromptAnswer{Questions: want}); err != nil {
						t.Fatalf("manual answer: %v", err)
					}
				default:
					time.Sleep(window / 2)
					check("running", 1, window/2)
					c.NotifyAskActivity(id.PromptID)
					rev := uint64(1)
					if highRisk {
						check("running", rev, window/2)
						want = autopilotAskTimeoutRefusalAnswers(questions, window)
					} else {
						rev++
						check("running", rev, window)
						want = autopilotAnswers(questions)
					}
					c.NotifyAskTakeover(id.PromptID, true)
					check("paused", rev+1, 0)
					c.NotifyAskTakeover(id.PromptID, true)
					check("paused", rev+1, 0)
					c.NotifyAskReattached(id.PromptID)
					check("paused", rev+1, 0)
					time.Sleep(2 * window)
					check("paused", rev+1, 0)
					c.NotifyAskTakeover(id.PromptID, false)
					check("running", rev+2, window)
					time.Sleep(window / 2)
					c.NotifyAskReattached(id.PromptID)
					check("running", rev+3, window)
					time.Sleep(3 * window / 4)
					check("running", rev+3, window/4)
					time.Sleep(window / 2)
				}
				synctest.Wait()
				select {
				case <-done:
					if err != nil || !reflect.DeepEqual(answers, want) {
						t.Fatalf("Ask = %+v, %v, want %+v", answers, err, want)
					}
				default:
					t.Fatal("Ask still waiting after decision")
				}
				if got, ok := c.PendingAskTimer(id); ok || len(c.PendingPromptIdentities()) != 0 || c.RuntimeStatus().TurnID != id.TurnID {
					t.Fatalf("Ask must be removed before turn ends: timer=%+v ok=%v pending=%+v", got, ok, c.PendingPromptIdentities())
				}
			})
		})
	}
}

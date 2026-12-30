package control

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"reasonix/internal/sessioninbox"
)

// The same controller finishes A, starts B and owns a durable desktop item.
// A rejected stop must not even pause and unpause the store: each committed
// manifest mutation increments Revision, including a transient pause.
func TestCancelWithInboxItemsIfTurnTL2566(t *testing.T) {
	c, done := newSyncTurnProbeController(t)
	waitDone := func() {
		t.Helper()
		waitTurnDoneEvent(t, done)
		if boundary, pending := c.TurnFinishingDone(); pending {
			waitForSignal(t, "TurnDone fan-out did not finish", boundary)
		}
	}
	first := make(chan string, 1)
	if c.runGuarded(func(context.Context) error {
		first <- c.RuntimeStatus().TurnID
		return nil
	}) != turnStarted {
		t.Fatal("turn A was not admitted")
	}
	old := waitForValue(t, "turn A never started", first)
	waitDone()
	started := make(chan context.Context, 1)
	release := make(chan struct{})
	if c.runGuarded(func(ctx context.Context) error {
		started <- ctx
		<-release
		return ctx.Err()
	}) != turnStarted {
		t.Fatal("turn B was not admitted")
	}
	t.Cleanup(func() {
		// Even on a failed assertion, never dispatch the survivor as a new turn.
		if err := c.SetInboxPaused(true); err != nil {
			t.Error(err)
		}
		close(release)
		waitDone()
	})
	ctx := waitForValue(t, "turn B never started", started)
	current, path := c.RuntimeStatus().TurnID, c.SessionPath()
	if old == "" || current == "" || old == current || path == "" {
		t.Fatalf("invalid starting identity A=%q B=%q path=%q", old, current, path)
	}
	rec, err := c.EnqueueInbox(InboxRequest{Source: "desktop", Submit: "pending B"})
	if err != nil || rec.ItemID == "" {
		t.Fatalf("enqueue B: %+v, %v", rec, err)
	}
	st, err := c.ensureInbox()
	if err != nil {
		t.Fatal(err)
	}
	before := st.Snapshot()
	if before.Paused || len(before.Items) != 1 || before.Items[0].ID != rec.ItemID {
		t.Fatalf("expected one unpaused item: %+v", before)
	}
	ids := []string{rec.ItemID}
	for _, change := range []string{"old_turn", "binding", "turn_at_binding", "path_at_binding", "path_before_call"} {
		t.Run(change, func(t *testing.T) {
			turn := current
			if change == "old_turn" {
				turn = old
			}
			if change == "path_before_call" {
				c.mu.Lock()
				c.sessionPath = filepath.Join(filepath.Dir(path), "unpublished.jsonl")
				c.mu.Unlock()
			}
			visited, held := false, false
			lockBinding := func() func() {
				visited = true
				if change == "binding" {
					return nil
				}
				// Model a controller change before the desktop can publish the
				// new binding. Only the indicated field changes, under c.mu.
				if !c.mu.TryLock() {
					t.Error("controller locked before the host binding")
					return nil
				}
				switch change {
				case "turn_at_binding":
					c.stopTurn.id = old
				case "path_at_binding":
					c.sessionPath = filepath.Join(filepath.Dir(path), "other.jsonl")
				}
				c.mu.Unlock()
				held = true
				return func() { held = false }
			}
			result, err := c.CancelWithInboxItemsIfTurn(turn, path, ids, "desktop", lockBinding)
			c.mu.Lock()
			c.stopTurn.id, c.sessionPath = current, path
			c.mu.Unlock()
			c.inbox.mu.Lock()
			sameStore := c.inbox.store == st
			c.inbox.mu.Unlock()
			if !sameStore {
				t.Fatal("rejected stop replaced the original queue")
			}
			if (change != "old_turn" && change != "path_before_call" && !visited) || held || !errors.Is(err, ErrInboxSessionChanged) || len(result.DiscardedItemIDs) != 0 {
				t.Errorf("visited=%v held=%v result=%+v err=%v", visited, held, result, err)
			}
			if status := c.RuntimeStatus(); !status.Running || status.TurnID != current || status.CancelRequested || status.StopLevel != StopLevelNone || ctx.Err() != nil {
				t.Errorf("B changed: status=%+v context=%v", status, ctx.Err())
			}
			after := st.Snapshot()
			meta, env, readErr := st.ReadItem(rec.ItemID)
			if after.Revision != before.Revision || after.Paused || readErr != nil || meta.State != sessioninbox.StateQueued || env.SubmitText != "pending B" {
				t.Errorf("queue changed: revision %d -> %d paused=%v item=%+v text=%q err=%v", before.Revision, after.Revision, after.Paused, meta, env.SubmitText, readErr)
			}
		})
	}
	t.Run("stop_only_path_at_binding", func(t *testing.T) {
		level, ok := c.CancelStopIfTurn(current, path, func() func() {
			c.mu.Lock()
			c.sessionPath = filepath.Join(filepath.Dir(path), "unpublished.jsonl")
			c.mu.Unlock()
			return func() {
				c.mu.Lock()
				c.sessionPath = path
				c.mu.Unlock()
			}
		})
		if st := c.RuntimeStatus(); ok || level != StopLevelNone || st.CancelRequested || st.StopLevel != StopLevelNone || ctx.Err() != nil {
			t.Fatalf("controller path changed during plain stop: ok=%v level=%d status=%+v", ok, level, st)
		}
	})
	t.Run("current", func(t *testing.T) {
		visited, held := false, false
		replacement, cancelReplacement := context.WithCancel(context.Background())
		defer cancelReplacement()
		result, err := c.CancelWithInboxItemsIfTurn(current, path, ids, "desktop", func() func() {
			visited, held = true, true
			return func() {
				held = false
				// Once the binding is released the controller's cancel slot can
				// change. A late c.Cancel() would signal this replacement.
				if !c.mu.TryLock() {
					t.Error("binding released while controller still locked")
					return
				}
				original := c.cancel
				c.cancel = cancelReplacement
				c.mu.Unlock()
				t.Cleanup(func() {
					c.mu.Lock()
					c.cancel = original
					c.mu.Unlock()
				})
			}
		})
		if err != nil || !visited || held || len(result.DiscardedItemIDs) != 1 || result.DiscardedItemIDs[0] != rec.ItemID {
			t.Fatalf("visited=%v held=%v result=%+v err=%v", visited, held, result, err)
		}
		if snap := st.Snapshot(); snap.Paused || len(snap.Items) != 0 || ctx.Err() != context.Canceled || replacement.Err() != nil {
			t.Fatalf("current stop: snapshot=%+v context=%v replacement=%v", snap, ctx.Err(), replacement.Err())
		}
	})
}

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"reasonix/desktop/internal/desktop/history"
	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/jobs"
	"reasonix/internal/provider"
	"reasonix/internal/store"
	"reasonix/internal/tool"
)

func TestTL2557BackgroundJobAcrossDebounce(t *testing.T) {
	oldRetention := historyTabEvictionRetention
	historyTabEvictionRetention = 0
	t.Cleanup(func() { historyTabEvictionRetention = oldRetention })
	for _, tc := range []struct {
		finish    int
		saveFirst bool
	}{{9, false}, {11, false}, {11, true}} {
		finish := tc.finish
		t.Run(fmt.Sprintf("finish-%ds-saveFirst-%t", finish, tc.saveFirst), func(t *testing.T) {
			path := tl1281SavedSession(t)
			tl1281OverwriteCheckpointGrows(t, path, 33)
			session, err := agent.LoadSession(path)
			if err != nil {
				t.Fatal(err)
			}
			synctest.Test(t, func(t *testing.T) {
				a := &App{ctx: context.Background(), activeTabID: "other"}
				tab := &WorkspaceTab{ID: "test", Scope: "global", SessionPath: path, Ready: true}
				a.tabs = map[string]*WorkspaceTab{tab.ID: tab}
				tab.Sink = newTabSink(tab.ID, a, nil)
				manager := jobs.NewManager(event.Discard)
				defer manager.Close()
				ag := agent.New(stubProvider{}, tool.NewRegistry(), session, agent.Options{}, event.Discard)
				ctrl := control.New(control.Options{Executor: ag, SessionDir: filepath.Dir(path), SessionPath: path, Jobs: manager, Sink: tab.Sink})
				tab.Ctrl = ctrl
				defer ctrl.Close()
				done := make(chan struct{})
				manager.StartForSession(agent.BranchID(path), "test", "synthetic", func(ctx context.Context, _ io.Writer) (string, error) {
					select {
					case <-done:
						return "", nil
					case <-ctx.Done():
						return "", ctx.Err()
					}
				})
				synctest.Wait()
				if ctrl.RuntimeStatus().BackgroundJobs != 1 || ctrl.SessionHasUnsavedChanges() {
					t.Fatal("expected one background job and a clean persisted session")
				}
				start := time.Now()
				a.kickTabEviction(tab.ID)
				for _, second := range []int{9, 10, 11, 60, 120} {
					time.Sleep(start.Add(time.Duration(second) * time.Second).Sub(time.Now()))
					synctest.Wait()
					if second == finish {
						session.Add(provider.Message{Role: provider.RoleAssistant, Content: "synthetic result"})
						if tc.saveFirst {
							a.scheduleTabSnapshot(tab.ID)
						} else {
							close(done)
						}
						synctest.Wait()
						if tab.Ctrl != ctrl || ctrl.SessionPath() != path {
							t.Fatal("work or unsaved content must keep the original binding")
						}
						if tc.saveFirst {
							close(done)
						} else {
							a.scheduleTabSnapshot(tab.ID)
						}
						synctest.Wait()
						if tab.Saving || tab.SaveFailures != 0 || ctrl.SessionHasUnsavedChanges() || !historyColdDecodeOversize(path) {
							t.Fatal("completed job must leave an oversized, saved session")
						}
					}
					live := tab.Ctrl != nil
					t.Logf("t=%ds live=%t seq=%d jobs=%d saving=%t dirty=%t needsBuild=%t", second, live, a.tabEvictionLeaveSeq[tab.ID], ctrl.RuntimeStatus().BackgroundJobs, tab.Saving, ctrl.SessionHasUnsavedChanges(), lazyTabNeedsBuildLocked(tab))
					if live != (second < 10 || finish > second) || a.tabEvictionLeaveSeq[tab.ID] != 1 {
						t.Errorf("wrong controller lifetime or leave generation at %ds", second)
					}
				}
				if tab.Ctrl != nil || tab.Ready || !lazyTabNeedsBuildLocked(tab) {
					t.Fatal("saved idle session still holds its controller at t=120s")
				}
			})
			reopened, err := agent.LoadSession(path)
			if err != nil {
				t.Fatal(err)
			}
			if messages := reopened.Snapshot(); len(messages) == 0 || messages[len(messages)-1].Content != "synthetic result" {
				t.Fatal("reopen lost the final message")
			}
		})
	}
}

type tl2557Controller struct {
	idleReleaseCtrl
	status   control.RuntimeStatus
	onDetach func()
}

func (c *tl2557Controller) RuntimeStatus() control.RuntimeStatus { return c.status }
func (c *tl2557Controller) SessionDir() string                   { return filepath.Dir(c.sessionPath) }
func (c *tl2557Controller) SetSessionPath(path string) {
	c.sessionPath = path
	if path == "" && c.onDetach != nil {
		c.onDetach()
	}
}

// These guard tests only stat the synthetic file. The job test above exercises
// a real session, snapshot, controller, job manager and reload.
func tl2557Tab(t *testing.T, a *App, dir, id string) (*WorkspaceTab, *tl2557Controller) {
	t.Helper()
	path := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, agent.SessionTailThresholdBytes()); err != nil {
		t.Fatal(err)
	}
	c := &tl2557Controller{idleReleaseCtrl: idleReleaseCtrl{sessionPath: path}}
	tab := &WorkspaceTab{ID: id, Ctrl: c, SessionPath: path, Ready: true, Sink: newTabSink(id, a, nil)}
	a.tabs[id] = tab
	return tab, c
}

func TestTL2557DeferredEvictionSafety(t *testing.T) {
	for _, guard := range []string{
		"active", "removed", "closed", "reopened", "rebound", "generation", "runtime", "path", "controller path", "unbound",
		"new leave", "read only", "autopilot", "detached", "building", "not ready", "startup error", "shutdown", "smaller",
	} {
		t.Run(guard, func(t *testing.T) {
			dir := t.TempDir()
			synctest.Test(t, func(t *testing.T) {
				a := newIdleReleaseTestApp(t)
				tab, ctrl := tl2557Tab(t, a, dir, "original")
				ctrl.status.PendingPrompt = true
				leave, ok := a.armTabEviction(tab.ID)
				if !ok {
					t.Fatal("failed to arm")
				}
				runIdleTabEviction(a, leave, tabRevisitPolicy{})
				if tab.Ctrl != ctrl || ctrl.closeCalls.Load() != 0 {
					t.Fatal("pending prompt was evicted")
				}
				ctrl.status.PendingPrompt = false
				switch guard {
				case "active":
					a.activeTabID = tab.ID
				case "removed":
					delete(a.tabs, tab.ID)
				case "closed":
					a.quiesceTabAutosave(tab)
				case "reopened":
					a.tabs[tab.ID] = &WorkspaceTab{ID: tab.ID, SessionPath: tab.SessionPath, Ctrl: ctrl}
				case "rebound":
					tab.Ctrl = &tl2557Controller{idleReleaseCtrl: idleReleaseCtrl{sessionPath: tab.SessionPath}}
				case "generation":
					tab.SessionGeneration++
				case "runtime":
					tab.RuntimeID = "replacement"
				case "path", "controller path":
					other, _ := tl2557Tab(t, a, dir, "other")
					ctrl.sessionPath = other.SessionPath
					if guard == "path" {
						tab.SessionPath = other.SessionPath
					}
				case "unbound":
					ctrl.sessionPath = ""
				case "new leave":
					a.armTabEviction(tab.ID)
				case "read only":
					tab.ReadOnly = true
				case "autopilot":
					tab.Autopilot = true
				case "detached":
					a.detachedSessions["test"] = tab
				case "building":
					tab.BuildCancel = func() {}
				case "not ready":
					tab.Ready = false
				case "startup error":
					tab.StartupErr = "synthetic failure"
				case "shutdown":
					a.shuttingDown.Store(true)
				case "smaller":
					if err := os.Truncate(tab.SessionPath, agent.SessionTailThresholdBytes()-1); err != nil {
						t.Fatal(err)
					}
				}
				current, path := tab.Ctrl, ctrl.sessionPath
				tab.Sink.WakeIdleEviction()
				synctest.Wait()
				if tab.Ctrl != current || ctrl.closeCalls.Load() != 0 || ctrl.sessionPath != path {
					t.Fatal("late completion evicted a protected or replaced binding")
				}
			})
		})
	}
}

func TestTL2557SaveStartsDuringDetach(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		a := newIdleReleaseTestApp(t)
		tab, ctrl := tl2557Tab(t, a, dir, "overlap")
		leave, _ := a.armTabEviction(tab.ID)
		ctrl.onDetach = func() {
			tab.Saving = true
			ctrl.onDetach = nil
		}
		runIdleTabEviction(a, leave, tabRevisitPolicy{})
		if !tab.Saving || tab.Ctrl != ctrl || ctrl.sessionPath != tab.SessionPath {
			t.Fatal("the wait timed out without restoring the persistence binding")
		}
		a.tabSnapshotLoop(tab)
		synctest.Wait()
		if tab.Ctrl != nil || ctrl.closeCalls.Load() != 1 || ctrl.snapshotCalls.Load() != 1 {
			t.Fatal("completion after a timeout did not retry the same leave exactly once")
		}
	})
}

func TestTL2557AutosaveAndApproval(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		a := newIdleReleaseTestApp(t)
		tab, ctrl := tl2557Tab(t, a, dir, "approval")
		leave, _ := a.armTabEviction(tab.ID)
		ctrl.status.Running = true
		runIdleTabEviction(a, leave, tabRevisitPolicy{})
		ctrl.status = control.RuntimeStatus{PendingPrompt: true}
		idle := event.RuntimeStateSnapshot{SchemaVersion: 1, Phase: "idle"}
		tab.Sink.RuntimeStateChanged(idle)
		synctest.Wait()
		if tab.Ctrl == nil {
			t.Fatal("stale idle signal bypassed the live approval")
		}
		ctrl.status = control.RuntimeStatus{}
		ctrl.snapshotErr = errors.New("synthetic save failure")
		a.scheduleTabSnapshot(tab.ID)
		tab.Sink.RuntimeStateChanged(idle)
		time.Sleep(time.Second)
		synctest.Wait()
		tab.Sink.RuntimeStateChanged(idle)
		synctest.Wait()
		if tab.Ctrl != ctrl || tab.Saving || tab.SaveFailures != maxTabSnapshotFailureRetries+1 || ctrl.sessionPath == "" {
			t.Fatal("failed save must keep the original binding")
		}
		ctrl.snapshotErr = nil
		a.scheduleTabSnapshot(tab.ID)
		a.scheduleTabSnapshot(tab.ID)
		synctest.Wait()
		if tab.Ctrl != nil || ctrl.closeCalls.Load() != 1 || tab.Saving || tab.SaveAgain {
			t.Fatal("final successful save must release exactly once")
		}
	})
}

func TestTL2557RevisitWindowNotRestarted(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		a := newIdleReleaseTestApp(t)
		tab, ctrl := tl2557Tab(t, a, dir, "late")
		ctrl.status.BackgroundJobs = 1
		leave, _ := a.armTabEviction(tab.ID)
		time.Sleep(10 * time.Second)
		policy := tabRevisitPolicy{duration: 50 * time.Second, check: 2 * time.Second, headroom: func() bool { return true }}
		runIdleTabEviction(a, leave, policy)
		time.Sleep(time.Second)
		ctrl.status.BackgroundJobs = 0
		tab.Sink.RuntimeStateChanged(event.RuntimeStateSnapshot{Phase: "idle"})
		synctest.Wait()
		time.Sleep(48 * time.Second)
		synctest.Wait()
		if tab.Ctrl == nil || !a.tabRevisitOccupied.Load() {
			t.Fatal("warm slot should last until the original 60s boundary")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if tab.Ctrl != nil || a.tabRevisitOccupied.Load() {
			t.Fatal("idle wake renewed the original retention period")
		}
	})
}

func TestTL2557EventLogAndPressure(t *testing.T) {
	for _, mode := range []string{"unknown", "pressure", "after-5min"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			synctest.Test(t, func(t *testing.T) {
				a := newIdleReleaseTestApp(t)
				tab, ctrl := tl2557Tab(t, a, dir, "event-only")
				if err := os.Rename(tab.SessionPath, store.SessionEventLog(tab.SessionPath)); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(tab.SessionPath, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				free := uint64(6 << 30)
				policy := defaultTabRevisitPolicy()
				policy.headroom = func() bool { return history.RevisitHeadroom(mode != "unknown", 16<<30, free) }
				ctrl.status.BackgroundJobs = 1
				leave, _ := a.armTabEviction(tab.ID)
				time.Sleep(10 * time.Second)
				runIdleTabEviction(a, leave, policy)
				if mode == "after-5min" {
					time.Sleep(5 * time.Minute)
				}
				ctrl.status.BackgroundJobs = 0
				tab.Sink.WakeIdleEviction()
				synctest.Wait()
				if mode == "pressure" {
					if !a.tabRevisitOccupied.Load() || tab.Ctrl != ctrl {
						t.Fatal("the eligible event log missed the warm slot")
					}
					free = 1 << 30
					time.Sleep(2 * time.Second)
					synctest.Wait()
				}
				if tab.Ctrl != nil || a.tabRevisitOccupied.Load() || ctrl.closeCalls.Load() != 1 {
					t.Fatal("retained after unknown/low headroom or expiry")
				}
			})
		})
	}
}

func TestTL2557MissedWakeAndDuplicate(t *testing.T) {
	sink := newTabSink("test", nil, nil)
	revision := sink.IdleEvictionRevision()
	sink.WakeIdleEviction()
	retries := 0
	sink.DeferIdleEviction(revision, func() { retries++ })
	if retries != 1 {
		t.Fatal("completion during the eligibility check was lost")
	}
	sink.DeferIdleEviction(sink.IdleEvictionRevision(), func() { retries++ })
	sink.WakeIdleEviction()
	sink.WakeIdleEviction()
	if retries != 2 {
		t.Fatalf("duplicate notifications launched %d retries", retries)
	}
	sink.DeferIdleEviction(sink.IdleEvictionRevision(), func() { retries++ })
	sink.SetRuntimeEpoch("replacement")
	sink.WakeIdleEviction()
	sink.DeferIdleEviction(sink.IdleEvictionRevision(), func() { retries++ })
	sink.ClearContext()
	sink.WakeIdleEviction()
	if retries != 2 {
		t.Fatal("a retired sink kept its pending eviction callback")
	}
}

func TestTL2557FortyLeaves(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		a := newIdleReleaseTestApp(t)
		previous, _ := tl2557Tab(t, a, dir, "visit-0")
		a.activeTabID = previous.ID
		for i := 1; i < 40; i++ {
			next, _ := tl2557Tab(t, a, dir, fmt.Sprintf("visit-%d", i))
			a.activeTabID = next.ID
			ctrl := previous.Ctrl.(*tl2557Controller)
			ctrl.status.BackgroundJobs = 1
			leave, _ := a.armTabEviction(previous.ID)
			time.Sleep(10 * time.Second)
			runIdleTabEviction(a, leave, tabRevisitPolicy{})
			time.Sleep(time.Second)
			ctrl.status.BackgroundJobs = 0
			previous.Sink.RuntimeStateChanged(event.RuntimeStateSnapshot{Phase: "idle"})
			synctest.Wait()
			if previous.Ctrl != nil || ctrl.closeCalls.Load() != 1 {
				t.Fatalf("leave %d did not release its own controller", i)
			}
			if err := os.Truncate(previous.SessionPath, 0); err != nil {
				t.Fatal(err)
			}
			previous = next
		}
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		live := 0
		for _, tab := range a.tabs {
			if tab.Ctrl != nil {
				live++
			}
		}
		t.Logf("synthetic tabs=%d controllers=%d", len(a.tabs), live)
		if len(a.tabs) != 40 || live != 1 || previous.Ctrl == nil {
			t.Fatal("expected only the active controller under pressure")
		}
	})
}

// Measure display reads separately from reload and resume. There is no
// WebView, provider, assembly boot or lease handoff in this comparison.
func TestTL2557ExistingIndexAndResume(t *testing.T) {
	dir := t.TempDir()
	body := strings.Repeat("Synthetic session history for an index read. ", 1500)
	// Match controllerWithContent's header. A headerless legacy input gets
	// a new leading system message during resume, shifting every row offset.
	msgs := []provider.Message{{Role: provider.RoleSystem, Content: "system"}}
	for i := range 512 {
		msgs = append(msgs, historySliceUser(i, fmt.Sprintf("question %d", i)), historySliceAssistant(i, body))
	}
	const last = "last answer"
	msgs = append(msgs, historySliceUser(512, "last question"), historySliceAssistant(512, last))
	_, path := saveHistorySliceSession(t, dir, "synthetic.jsonl", msgs)
	if !historyColdDecodeOversize(path) {
		t.Fatal("fixture must reach the cold read threshold")
	}
	a := newIdleReleaseTestApp(t)
	req := normalizeHistorySliceRequest(HistorySliceRequest{Turns: 12})
	tr := newHistorySliceTrace("synthetic")
	defer tr.clearPhase()
	defer waitHistoryIndexRebuilds(t, a)
	var cursor, anchorID string
	for i := range 3 {
		start := time.Now()
		page, err := a.coldHistorySliceRead(dir, path, req, tr)
		read := time.Since(start)
		if err != nil || page.Source != "index" || page.Stale || page.NextCursor == "" || len(page.Entries) < 2 || page.Entries[len(page.Entries)-1].Message.Content != last {
			t.Fatalf("read source=%q entries=%d stale=%t err=%v", page.Source, len(page.Entries), page.Stale, err)
		}
		if i == 0 {
			cursor = page.NextCursor
		}
		older := req
		older.Cursor = cursor
		start = time.Now()
		anchored, err := a.coldHistorySliceRead(dir, path, older, tr)
		anchor := time.Since(start)
		if err != nil || anchored.Source != "index" || anchored.Stale || len(anchored.Entries) == 0 ||
			anchored.Entries[len(anchored.Entries)-1].Order+1 != page.Entries[0].Order {
			t.Fatal("the previous window no longer adjoins the newest page")
		}
		if i > 0 && anchored.Entries[0].EntryID != anchorID {
			t.Fatal("saved reading anchor moved on unchanged history")
		}
		anchorID = anchored.Entries[0].EntryID
		start = time.Now()
		loaded, err := agent.LoadSession(path)
		load := time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		ctrl := controllerWithContent(t, path)
		start = time.Now()
		_, err = resumeControllerRuntimeWithSession(ctrl, loaded, path, normalizedTabRuntime{})
		resume := time.Since(start)
		if err != nil {
			ctrl.Close()
			t.Fatal(err)
		}
		start = time.Now()
		live := a.liveHistorySlice(ctrl, dir, path, req, tr)
		window := time.Since(start)
		ctrl.Close()
		if live.Stale || live.Error != "" || len(live.Entries) != len(page.Entries) {
			t.Fatalf("live window source=%q rows=%d cold rows=%d error=%q", live.Source, len(live.Entries), len(page.Entries), live.Error)
		}
		// Cold entry IDs include the index revision. Live IDs use the rewrite
		// epoch. Compare durable message identities and the actual visible body.
		for j, row := range live.Entries {
			cold := page.Entries[j]
			if row.Order != cold.Order || row.Turn != cold.Turn || row.Message.MessageID != cold.Message.MessageID ||
				row.Message.Role != cold.Message.Role || row.Message.Content != cold.Message.Content {
				t.Fatalf("resumed history did not match index row %d", j)
			}
		}
		t.Logf("sample=%d source=%s rows=%d index=%s anchor=%s load=%s resume=%s live-window=%s", i+1, page.Source, len(page.Entries), read, anchor, load, resume, window)
	}
}

package main

import (
	"encoding/json"
	"net/http"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"testing"
)

func TestProvisionalResumeClearsPreviousSessionJobsAndRollbackRestoresThem(t *testing.T) {
	const oldPath = "/sessions/old.jsonl"
	const targetPath = "/sessions/target.jsonl"
	client := &http.Client{}
	tab := &remoteTab{
		Id: "remote-1", State: "ready", Client: client, Gen: 7,
		Routing: remoteTabSessionRouting{CurrentPath: oldPath, Running: map[string]bool{}},
		PendingEvents: map[string]json.RawMessage{
			"approval_request:old": json.RawMessage(`{"kind":"approval_request"}`),
		},
		Runtime: desktopremote.TabRuntimeState{
			Running: true, TurnStartedAt: 99, BackgroundJobs: 3,
			PendingPrompt: true, CancelRequested: true, Cancellable: true,
		},
	}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	route := a.registry.BeginTabProvisionalResume(tab.Id, tab, client, tab.Gen, targetPath)
	if !route.Active || route.PreviousRuntime.BackgroundJobs != 3 {
		t.Fatalf("provisional snapshot = %+v", route)
	}
	if tab.Runtime.BackgroundJobs != 0 || tab.Runtime.Running || tab.Runtime.Cancellable || tab.Runtime.PendingPrompt || tab.Runtime.CancelRequested || len(tab.PendingEvents) != 0 {
		t.Fatalf("provisional target retained previous foreground state: runtime=%+v pending=%d", tab.Runtime, len(tab.PendingEvents))
	}
	if !a.registry.RollbackTabProvisionalResume(tab.Id, tab, client, tab.Gen, route) {
		t.Fatal("provisional route did not roll back")
	}
	if tab.Runtime.BackgroundJobs != 3 || !tab.Runtime.Running || !tab.Runtime.Cancellable || len(tab.PendingEvents) != 1 {
		t.Fatalf("rollback did not restore previous foreground state: runtime=%+v pending=%d", tab.Runtime, len(tab.PendingEvents))
	}
}

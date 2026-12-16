package main

import (
	"net/http"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRemoteResumeFailurePublicationOrdersRetirement(t *testing.T) {
	for _, kind := range []string{"reconnect", "retire", "suspend", "park", "close", "state"} {
		t.Run(kind, func(t *testing.T) {
			isolateDesktopUserDirs(t)
			client := &http.Client{}
			tab := &remoteTab{Id: "remote-1", State: "ready", Client: client, Gen: 7, SelectionRevision: 9,
				Ref:     RemoteTabRef{HostID: "box", Workspace: "app"},
				Session: remoteTabSessionState{Name: "target", Path: "/target"}, TopicTitle: "Target",
				Routing: remoteTabSessionRouting{CurrentPath: "/target", PathRevision: 11, Running: map[string]bool{}},
			}
			a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
			previous := &desktopremote.TabOpenSelection{Session: remoteTabSessionState{Name: "old", Path: "/old"}, TopicTitle: "Old", CurrentPath: "/old", Revision: 9}
			route := a.registry.BeginTabProvisionalResume(tab.Id, tab, client, 7, "/target")
			route.PreviousSelection = previous
			entered, release := make(chan struct{}), make(chan struct{})
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			t.Cleanup(unblock)
			events := &eventLog{}
			a.remoteEventHook = func(name string, payload any) {
				if name == "remote-tab:updated" {
					close(entered)
					<-release
				}
				events.add(name, payload)
			}
			finished := make(chan struct{})
			go func() {
				a.registry.CompleteTabResumeFailure(tab.Id, tab, client, 7, route, "rejected")
				close(finished)
			}()
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("failure did not reach metadata publication")
			}
			attempted, retired := make(chan struct{}), make(chan struct{})
			go func() {
				close(attempted)
				switch kind {
				case "reconnect":
					a.registry.ReconnectRemoteTabGeneration(tab.Id, 7)
				case "retire":
					a.registry.RetireRemoteTabGeneration(tab.Id, 7)
				case "suspend":
					a.suspendRemoteTabPumps("box", "reconnecting", "")
				case "park":
					a.parkRemoteTabsForServer("box", "app", "serve_down", "")
				case "close":
					_ = a.closeRemoteTabRegistration(tab.Id, true)
				case "state":
					a.registry.EmitRemoteTabStateForGeneration(tab.Id, 7, "error", "stream ended")
				}
				close(retired)
			}()
			<-attempted
			select {
			case <-retired:
				t.Fatal("retirement overtook an in-flight failure publication")
			case <-time.After(30 * time.Millisecond):
			}
			a.registry.Mu.Lock()
			intact := a.registry.Tabs[tab.Id] == tab && tab.Gen == 7 && tab.State == "ready" && tab.Err == "rejected" && tab.Session.Path == "/old"
			a.registry.Mu.Unlock()
			if !intact {
				t.Fatal("retirement mutated identity before prior publication completed")
			}
			unblock()
			select {
			case <-finished:
			case <-time.After(3 * time.Second):
				t.Fatal("failure did not finish")
			}
			select {
			case <-retired:
			case <-time.After(3 * time.Second):
				t.Fatal("retirement did not finish")
			}
			records := events.recorded()
			if len(records) < 2 {
				t.Fatalf("missing ordered failure events: %v", records)
			}
			// The terminal failure follows its metadata; any retirement state follows both.
			if !strings.Contains(records[0], "remote-tab:updated") || !strings.Contains(records[1], "rejected") {
				t.Fatalf("publication order = %v", records)
			}
		})
	}
}

func TestRemoteResumeFailureRejectsLostOwnership(t *testing.T) {
	for _, kind := range []string{"generation", "selection", "route-revision", "path", "client", "replacement"} {
		t.Run(kind, func(t *testing.T) {
			client := &http.Client{}
			tab := &remoteTab{Id: "remote-1", State: "ready", Client: client, Gen: 7, SelectionRevision: 9,
				Session: remoteTabSessionState{Path: "/old"}, Routing: remoteTabSessionRouting{CurrentPath: "/old", PathRevision: 11, Running: map[string]bool{}},
			}
			log := &eventLog{}
			a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
			route := a.registry.BeginTabProvisionalResume(tab.Id, tab, client, 7, "/target")
			switch kind {
			case "generation":
				tab.Gen++
			case "selection":
				tab.SelectionRevision++
			case "route-revision":
				tab.Routing.PathRevision++
			case "path":
				tab.Routing.CurrentPath = "/newer"
			case "client":
				tab.Client = &http.Client{}
			case "replacement":
				a.registry.Tabs[tab.Id] = &remoteTab{Id: tab.Id, State: "ready", Gen: 7, Client: client}
			}
			beforeRoute := tab.Routing.CurrentPath
			if !a.registry.CompleteTabResumeFailure(tab.Id, tab, client, 7, route, "obsolete") {
				t.Fatal("stale failure claimed completion")
			}
			if tab.Err != "" || tab.Routing.CurrentPath != beforeRoute || len(log.recorded()) != 0 {
				t.Fatalf("stale failure mutated or published: error=%q route=%q events=%v", tab.Err, tab.Routing.CurrentPath, log.recorded())
			}
		})
	}
}

package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"strings"
	"testing"
)

func TestRemoteResumeFailurePathsPublishOneRestoredSnapshot(t *testing.T) {
	for _, kind := range []string{"http", "busy", "listing", "notfound", "transport"} {
		t.Run(kind, func(t *testing.T) {
			isolateDesktopUserDirs(t)
			const oldPath, targetPath = "/sessions/old.jsonl", "/sessions/target.jsonl"
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				code, body := http.StatusConflict, "rejected"
				if kind == "busy" {
					body = "while a turn is running"
				}
				if kind == "listing" {
					code = http.StatusInternalServerError
				}
				if kind == "notfound" {
					code, body = http.StatusOK, `[]`
				}
				if kind == "transport" {
					if req.URL.Path == "/resume" {
						return nil, errors.New("response lost")
					}
					code, body = http.StatusOK, `[{"name":"old","path":"/sessions/old.jsonl","title":"Old","current":true}]`
				}
				return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
			})}
			tab := &remoteTab{Id: "remote-1", State: "ready", Client: client, Base: "http://fixture.invalid", Gen: 7, SelectionRevision: 9,
				Session: remoteTabSessionState{Name: "target", Path: targetPath}, TopicTitle: "Target",
				Routing: remoteTabSessionRouting{CurrentPath: targetPath, PathRevision: 11, Running: map[string]bool{}},
			}
			oldPending := json.RawMessage(`{"kind":"approval_request","callId":"old"}`)
			previous := &desktopremote.TabOpenSelection{Session: remoteTabSessionState{Name: "old", Path: oldPath}, TopicTitle: "Old", CurrentPath: oldPath, Revision: 9,
				Pending: map[string]json.RawMessage{"old": oldPending}, Runtime: desktopremote.TabRuntimeState{Running: true, Cancellable: true, Revision: 3},
			}
			a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
			failures := 0
			a.remoteEventHook = func(_ string, payload any) {
				state, ok := payload.(RemoteTabStateView)
				if !ok || state.Error == "" {
					return
				}
				failures++
				a.registry.Mu.Lock()
				defer a.registry.Mu.Unlock()
				if tab.Session.Name != "old" || tab.Session.Path != oldPath || tab.Routing.CurrentPath != oldPath || tab.TopicTitle != "Old" ||
					!tab.Runtime.Running || !tab.Runtime.Cancellable || string(tab.PendingEvents["old"]) != string(oldPending) || tab.Err != state.Error {
					t.Errorf("failure exposed a partial identity/runtime/prompt restore: session=%+v route=%q title=%q runtime=%+v error=%q", tab.Session, tab.Routing.CurrentPath, tab.TopicTitle, tab.Runtime, tab.Err)
				}
			}
			path := targetPath
			if kind == "listing" || kind == "notfound" {
				path = ""
			}
			a.registry.ResumeTabSessionPathForOpenSelection(tab.Id, "target", path, "Target", 9, previous)
			if failures != 1 {
				t.Fatalf("failure publications = %d, want 1", failures)
			}
		})
	}
}

func TestRemoteRejectedResumePreservesProbedAuthoritativeSelection(t *testing.T) {
	isolateDesktopUserDirs(t)
	const previousPath = "/sessions/previous.jsonl"
	const targetPath = "/sessions/target.jsonl"
	const authoritativePath = "/sessions/authoritative.jsonl"
	client := &http.Client{}
	tab := &remoteTab{
		Id: "remote-1", State: "ready", Client: client, Gen: 7, SelectionRevision: 11,
		Session: remoteTabSessionState{Name: "previous", Path: previousPath}, TopicTitle: "Previous",
		Routing: remoteTabSessionRouting{CurrentPath: previousPath, Running: map[string]bool{}},
	}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	previous := &desktopremote.TabOpenSelection{
		Session: tab.Session, TopicTitle: tab.TopicTitle, CurrentPath: previousPath, Revision: tab.SelectionRevision,
	}
	route := a.registry.BeginTabProvisionalResume(tab.Id, tab, client, tab.Gen, targetPath)
	route.PreviousSelection = previous
	handled := a.registry.ReconcileTabRejectedResume(
		tab.Id, tab, client, tab.Gen, route,
		serveSessionEntry{Name: "authoritative", Path: authoritativePath, Title: "Authoritative"},
		errors.New("resume response lost"),
	)
	if !handled {
		t.Fatal("authoritative reconciliation requested stale rollback")
	}
	a.registry.Mu.Lock()
	gotPath, gotSession, gotTitle := tab.Routing.CurrentPath, tab.Session.Path, tab.TopicTitle
	a.registry.Mu.Unlock()
	if gotPath != authoritativePath || gotSession != authoritativePath || gotTitle != "Authoritative" {
		t.Fatalf("ambiguous resume restored stale selection: route/session/title = %q/%q/%q", gotPath, gotSession, gotTitle)
	}
}

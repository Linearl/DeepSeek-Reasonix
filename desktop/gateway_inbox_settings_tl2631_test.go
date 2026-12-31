package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"reasonix/internal/control"
	"reasonix/internal/servepool"
)

func TestGatewayInboxSettingsTL2631(t *testing.T) {
	isolateDesktopUserDirs(t)
	a := NewApp()
	path, ctrl := newTL2515Tab(t, a, "selected", t.TempDir(), "global", "")
	ctrl.SetModelIdentity("selected/flash", "flash", "", "", nil, nil, nil)
	a.tabs["selected"].Model = "other/flash"
	a.tabs["selected"].ToolApprovalMode = control.ToolApprovalYolo
	g := servepool.NewGateway(nil, "test")
	g.SetTabBridge(gatewayTabBridge{a})
	for _, tc := range []struct {
		name   string
		fields map[string]any
		accept bool
	}{
		{"match", map[string]any{"expectedApprovalMode": "ask", "expectedModelRef": "selected/flash"}, true},
		{"modeOnly", map[string]any{"expectedApprovalMode": "ask"}, true},
		{"modelOnly", map[string]any{"expectedModelRef": "selected/flash"}, true},
		{"wrongProvider", map[string]any{"expectedModelRef": "other/flash"}, false},
		{"unknownMode", map[string]any{"expectedApprovalMode": "garbage"}, false},
		{"emptyMode", map[string]any{"expectedApprovalMode": ""}, false},
		{"nullMode", map[string]any{"expectedApprovalMode": nil}, false},
		{"numericMode", map[string]any{"expectedApprovalMode": 1}, false},
		{"emptyRef", map[string]any{"expectedModelRef": " "}, false},
		{"nullRef", map[string]any{"expectedModelRef": nil}, false},
		{"objectRef", map[string]any{"expectedModelRef": map[string]string{}}, false},
		{"beforeSend", map[string]any{"expectedApprovalMode": "ask", "expectedModelRef": "selected/flash"}, false},
		{"legacy", map[string]any{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "beforeSend" || tc.name == "legacy" {
				a.SetToolApprovalModeForTab("selected", control.ToolApprovalYolo)
				if ctrl.ToolApprovalMode() != control.ToolApprovalYolo {
					t.Fatal("approval switch did not reach controller")
				}
			}
			tc.fields["session"], tc.fields["bindVersion"] = path, tabBindVersion(1)
			tc.fields["input"], tc.fields["idempotencyKey"] = "message", tc.name
			raw, err := json.Marshal(tc.fields)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/tabs/selected/inbox", bytes.NewReader(raw))
			req.Header.Set("Authorization", "Bearer test")
			rec := httptest.NewRecorder()
			before := len(ctrl.InboxSnapshot().Items)
			g.ServeHTTP(rec, req)
			var reply struct{ Code, ItemID string }
			if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
				t.Fatal(err)
			}
			added := len(ctrl.InboxSnapshot().Items) - before
			if tc.accept {
				if rec.Code != http.StatusOK || reply.ItemID == "" || added != 1 {
					t.Fatalf("accepted request: status=%d reply=%+v added=%d", rec.Code, reply, added)
				}
			} else if rec.Code != http.StatusConflict || reply.Code != "inbox_settings_changed" || reply.ItemID != "" || added != 0 {
				t.Fatalf("settings refusal: status=%d reply=%+v added=%d", rec.Code, reply, added)
			}
		})
	}
}

func TestGatewayInboxSettingsChangeDuringAdmissionTL2631(t *testing.T) {
	for _, change := range []string{"approval", "model", "steer", "closing", "generation"} {
		t.Run(change, func(t *testing.T) {
			isolateDesktopUserDirs(t)
			a := NewApp()
			path, ctrl := newTL2515Tab(t, a, "selected", t.TempDir(), "global", "")
			ctrl.SetModelIdentity("a/flash", "flash", "", "", nil, nil, nil)
			body := map[string]string{
				"session": path, "bindVersion": tabBindVersion(1), "input": "message", "idempotencyKey": change,
				"expectedApprovalMode": "ask", "expectedModelRef": "a/flash",
			}
			if change == "steer" {
				body["intent"], body["turnId"] = "steer", "turn"
			}
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			result := make(chan servepool.TabBridgeResponse, 1)
			reg := a.inboxKeyReg()
			tab := a.tabs["selected"]
			wantCode := "inbox_settings_changed"
			// Emulate the controller update inside a real desktop settings switch.
			func() {
				tab.TurnStartMu.Lock()
				defer tab.TurnStartMu.Unlock()
				go func() { result <- a.gatewayTabInboxSubmit(tab.ID, "test", raw) }()
				waitFor(t, 5*time.Second, func() bool {
					reg.mu.Lock()
					defer reg.mu.Unlock()
					return reg.byKey[change].inFlight == 1 || len(result) > 0
				})
				switch change {
				case "closing", "generation":
					a.mu.Lock()
					if change == "closing" {
						tab.Closing = true
					} else {
						tab.SessionGeneration++
					}
					a.mu.Unlock()
					wantCode = "inbox_target_changed"
				case "model":
					ctrl.SetModelIdentity("b/flash", "flash", "", "", nil, nil, nil)
				default:
					ctrl.SetToolApprovalMode(control.ToolApprovalYolo)
				}
			}()
			select {
			case resp := <-result:
				if resp.Status != http.StatusConflict || resp.Code != wantCode || len(ctrl.InboxSnapshot().Items) != 0 {
					t.Fatalf("changed settings reached admission: %+v", resp)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("submission blocked after switch")
			}
			if _, reserved := reg.byKey[change]; reserved {
				t.Fatal("settings rejection leaked an operation key")
			}
		})
	}
}

func TestGatewayInboxSettingsRemoteTL2631(t *testing.T) {
	isolateDesktopUserDirs(t)
	posts := 0
	a, tab := remoteRuntimeTestApp(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		posts++
		return remoteRuntimeTestResponse(req, 200, `{"itemId":"remote"}`), nil
	})})
	body, err := json.Marshal(map[string]string{
		"session": tab.Routing.CurrentPath, "bindVersion": tabBindVersion(tab.Gen),
		"input": "message", "idempotencyKey": "remote", "expectedApprovalMode": "ask",
	})
	if err != nil {
		t.Fatal(err)
	}
	resp := a.gatewayTabInboxSubmit(tab.Id, "test", body)
	if resp.Status != http.StatusConflict || resp.Code != "inbox_settings_changed" || posts != 0 {
		t.Fatalf("unverifiable remote settings: %+v posts=%d", resp, posts)
	}
}

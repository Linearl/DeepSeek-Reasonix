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
	"reasonix/internal/sessioninbox"
)

func TestGatewayInboxSettingsTL2631(t *testing.T) {
	isolateDesktopUserDirs(t)
	a := NewApp()
	path, ctrl := newTL2515Tab(t, a, "selected", t.TempDir(), "global", "")
	ctrl.SetModelIdentity("selected/flash", "flash", "", "", nil, nil, nil)
	a.tabs["selected"].Model = "other/flash"
	a.tabs["selected"].ToolApprovalMode = control.ToolApprovalYolo
	auto := ""
	a.tabs["selected"].Effort = &auto
	row := settingsRowTL2644(t, a, "selected")
	if row["settingsBound"] != true || row["modelRef"] != "selected/flash" || row["approvalMode"] != "ask" || row["effort"] != "auto" {
		t.Errorf("expected live controller settings, got %+v", row)
	}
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
		{"explicit", map[string]any{"expectedEffortState": "explicit", "expectedEffort": "auto"}, true},
		{"newOverride", map[string]any{"expectedEffortState": "inherit"}, false},
		{"missingExplicitLevel", map[string]any{"expectedEffortState": "explicit"}, false},
		{"unknownState", map[string]any{"expectedEffortState": "custom"}, false},
		{"invalidState", map[string]any{"expectedEffortState": nil}, false},
		{"contradiction", map[string]any{"expectedEffortState": "inherit", "expectedEffort": "auto"}, false},
		{"inheritEmpty", map[string]any{"expectedEffortState": "inherit", "expectedEffort": ""}, true},
		{"auto", map[string]any{"expectedEffort": "auto"}, true},
		{"high", map[string]any{"expectedEffort": "high"}, false},
		{"emptyEffort", map[string]any{"expectedEffort": ""}, false},
		{"blankEffort", map[string]any{"expectedEffort": " auto "}, false},
		{"nullEffort", map[string]any{"expectedEffort": nil}, false},
		{"numericEffort", map[string]any{"expectedEffort": 1}, false},
		{"wrongProvider", map[string]any{"expectedModelRef": "other/flash"}, false},
		{"unknownMode", map[string]any{"expectedApprovalMode": "garbage"}, false},
		{"emptyMode", map[string]any{"expectedApprovalMode": ""}, false},
		{"nullMode", map[string]any{"expectedApprovalMode": nil}, false},
		{"numericMode", map[string]any{"expectedApprovalMode": 1}, false},
		{"emptyRef", map[string]any{"expectedModelRef": " "}, false},
		{"nullRef", map[string]any{"expectedModelRef": nil}, false},
		{"objectRef", map[string]any{"expectedModelRef": map[string]string{}}, false},
		{"inherited", map[string]any{"expectedEffortState": "inherit", "expectedApprovalMode": "ask", "expectedModelRef": "selected/flash"}, true},
		{"wasExplicit", map[string]any{"expectedEffortState": "explicit", "expectedEffort": "auto"}, false},
		{"beforeSend", map[string]any{"expectedApprovalMode": "ask", "expectedModelRef": "selected/flash"}, false},
		{"legacy", map[string]any{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "inherited" || tc.name == "wasExplicit" || tc.name == "inheritEmpty" {
				a.mu.Lock()
				a.tabs["selected"].Effort = nil
				a.mu.Unlock()
				t.Cleanup(func() {
					a.mu.Lock()
					a.tabs["selected"].Effort = &auto
					a.mu.Unlock()
				})
			}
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

// TestParseInboxSettingsInheritEmptyEffortTL2631 pins the effort/state parse
// matrix at the parse level, breaking on the 445f516 regression that made the
// GC main send path (DeliveryTracker.ready orEmpty() wire:
// expectedEffort:"" + expectedEffortState:"inherit") a 409
// inbox_settings_changed on every inherit-effort session. Same-source
// contract pins: GC TargetedDeliveryTest
// inheritWireCarriesTheExplicitEmptyEffortPair... and the route table case
// "inheritEmpty" above.
func TestParseInboxSettingsInheritEmptyEffortTL2631(t *testing.T) {
	raw := func(v any) json.RawMessage {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	// GC 线上形态：inherit 会话显式送 effort 空串 + state=inherit，必须解析通过。
	if s, ok := parseInboxSettings(raw("ask"), raw("provider/m"), raw(""), raw("inherit")); !ok || s.effort != "" || s.effortState != "inherit" {
		t.Fatalf("explicit empty effort with state=inherit (GC orEmpty wire shape) must parse, got %+v ok=%v", s, ok)
	}
	// 无 state 键的空白仍拒绝：不得归一为缺失期望（legacy absence 契约）。
	if _, ok := parseInboxSettings(nil, nil, raw(""), nil); ok {
		t.Fatal("blank effort without the inherit state key must be rejected")
	}
	// 空串 + explicit、非空 + inherit 组合仍拒绝。
	if _, ok := parseInboxSettings(nil, nil, raw(""), raw("explicit")); ok {
		t.Fatal("empty effort with state=explicit must be rejected")
	}
	if _, ok := parseInboxSettings(nil, nil, raw("high"), raw("inherit")); ok {
		t.Fatal("non-empty effort with state=inherit must be rejected")
	}
	// effort 键缺席（absence）与显式 explicit 组合不受影响。
	if s, ok := parseInboxSettings(nil, nil, nil, raw("inherit")); !ok || s.effort != "" || s.effortState != "inherit" {
		t.Fatalf("absent effort with state=inherit must parse, got %+v ok=%v", s, ok)
	}
	if _, ok := parseInboxSettings(nil, nil, raw("auto"), raw("explicit")); !ok {
		t.Fatal("explicit effort pair must still parse")
	}
}

func TestGatewayInboxSettingsChangeDuringAdmissionTL2631(t *testing.T) {
	for _, change := range []string{"approval", "model", "steer", "effort", "steer-effort", "closing", "generation"} {
		t.Run(change, func(t *testing.T) {
			isolateDesktopUserDirs(t)
			a := NewApp()
			path, ctrl := newTL2515Tab(t, a, "selected", t.TempDir(), "global", "")
			ctrl.SetModelIdentity("a/flash", "flash", "", "", nil, nil, nil)
			body := map[string]string{
				"session": path, "bindVersion": tabBindVersion(1), "input": "message", "idempotencyKey": change,
				"expectedApprovalMode": "ask", "expectedModelRef": "a/flash",
			}
			if change == "effort" || change == "steer-effort" {
				delete(body, "expectedApprovalMode")
				delete(body, "expectedModelRef")
				body["expectedEffort"] = "high"
				bodyEffort := "high"
				a.tabs["selected"].Effort = &bodyEffort
			}
			if change == "steer" || change == "steer-effort" {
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
				case "effort", "steer-effort":
					a.mu.Lock()
					tab.Effort = new(string)
					a.mu.Unlock()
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

type inboxEffortProbe struct {
	*control.Controller
	tab    *WorkspaceTab
	locked bool
}

func (p *inboxEffortProbe) TryEnqueueFollowup(req control.InboxRequest) (sessioninbox.InboxReceipt, error) {
	p.locked = !p.tab.TurnStartMu.TryLock()
	if !p.locked {
		p.tab.TurnStartMu.Unlock()
	}
	return p.Controller.TryEnqueueFollowup(req)
}

func TestGatewayEffortEnqueueLockTL2631(t *testing.T) {
	isolateDesktopUserDirs(t)
	a := NewApp()
	path, ctrl := newTL2515Tab(t, a, "selected", t.TempDir(), "project", t.TempDir())
	tab := a.tabs["selected"]
	probe := &inboxEffortProbe{Controller: ctrl, tab: tab}
	tab.Ctrl = probe
	body, err := json.Marshal(map[string]string{
		"session": path, "bindVersion": tabBindVersion(tab.SessionGeneration), "input": "message",
		"idempotencyKey": "effort-only", "expectedEffort": "auto",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp := tl2515SubmitBody(t, a, tab.ID, body); resp.Code != "inbox_settings_changed" || len(ctrl.InboxSnapshot().Items) != 0 {
		t.Errorf("unknown effort accepted as auto: %+v", resp)
	}
	tab.Effort = new(string)
	tl2515ReceiptPayload(t, tl2515SubmitBody(t, a, tab.ID, body), "effort retry")
	if !probe.locked || len(ctrl.InboxSnapshot().Items) != 1 || !tab.TurnStartMu.TryLock() {
		t.Fatalf("turn lock missing at enqueue or not released afterwards: locked=%v items=%d", probe.locked, len(ctrl.InboxSnapshot().Items))
	}
	tab.TurnStartMu.Unlock()
}

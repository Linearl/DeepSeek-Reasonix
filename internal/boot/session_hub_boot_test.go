package boot

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// writeHubConfig writes a reasonix.toml with the two panel gates that
// withhold read_tail and create (so all nine collab tools register and the
// hub exposes every action). tl2179 开关退役：no switch key exists anymore —
// session_hub 注册不依赖任何实验开关（常开注册，唯一前提=九件各自的
// 宿主能力/协作面板门）。gatesOn=false 写门关形态，供
// TestSessionHubPanelGateNarrowsActions 断言 nil 收窄（破坏即红对偶①）。
func writeHubConfig(t *testing.T, dir string, gatesOn bool) {
	t.Helper()
	gates := ""
	if gatesOn {
		gates = `
session_collab_allow_read_tail = true
session_collab_allow_create = true
`
	}
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]`+gates+`
[[providers]]
name = "test-model"
kind = "boot-collab-probe"
model = "x"
`)
}

// hubProbeOnce registers the probe provider kind exactly once for the whole
// test binary — provider.Register panics on a duplicate kind, and this helper
// builds once per test.
var hubProbeOnce sync.Once

// buildHubBoot runs a real BuildRuntime with a registered probe provider and
// returns the registry, so the always-on contract can be asserted against the
// genuine boot path rather than a hand-wired registry. hostCreate controls
// the create_collab_session host callback (nil = the create action narrows).
func buildHubBoot(t *testing.T, hostCreate bool) *tool.Registry {
	return buildHubBootGates(t, hostCreate, true)
}

// buildHubBootGates exposes the panel-gate switch for the narrowing red test
// (gatesOn=false withholds read_tail registration and the create host gate).
func buildHubBootGates(t *testing.T, hostCreate bool, gatesOn bool) *tool.Registry {
	t.Helper()
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)
	hubProbeOnce.Do(func() {
		provider.Register("boot-collab-probe", func(provider.Config) (provider.Provider, error) {
			return &coalesceWiringProvider{}, nil
		})
	})
	writeHubConfig(t, dir, gatesOn)
	var opts Options
	if hostCreate {
		// create_collab_session needs a host callback; supply a no-op so the
		// tool registers (the gate is opts.OnCreateCollabSession != nil).
		opts.OnCreateCollabSession = func(agent.CreateCollabSessionRequest) (agent.CreateCollabSessionResult, error) {
			return agent.CreateCollabSessionResult{}, nil
		}
	}
	res, err := BuildRuntime(context.Background(), opts)
	if err != nil {
		t.Fatalf("BuildRuntime: %v", err)
	}
	t.Cleanup(func() { res.Controller.Close() })
	return res.Assembly.Registry
}

// TestSessionHubAlwaysOnRegistrationAndVisibility pins the retired-switch
// contract (tl2179 常开注册钉，验收 1「重启后 session_hub 注册不再依赖任何实验
// 开关」）：session_hub IS registered AND joins the provider-visible surface
// (UnifiedProviderToolNames core) with NO switch key in config; the nine old
// tools stay registered (存量转录兼容) but are NOT re-exposed to the provider
// (the hub is the L0 face).
func TestSessionHubAlwaysOnRegistrationAndVisibility(t *testing.T) {
	reg := buildHubBoot(t, true)
	hub, ok := reg.Get("session_hub")
	if !ok {
		t.Fatal("session_hub must be registered unconditionally (tl2179: no switch left)")
	}
	if hub.Name() != "session_hub" {
		t.Errorf("hub Name() = %q, want session_hub", hub.Name())
	}
	if !reg.ProviderVisible("session_hub") {
		t.Error("session_hub must be provider-visible (L0 常驻)")
	}
	// The old nine stay registered for存量转录兼容 but remain non-provider-visible.
	for _, name := range nineCollabToolNames {
		if _, ok := reg.Get(name); !ok {
			t.Errorf("collab tool %s must stay registered (存量转录兼容)", name)
		}
		if reg.ProviderVisible(name) {
			t.Errorf("collab tool %s should stay off the provider surface (hub is the L0 face)", name)
		}
	}
	// And the hub is in the provider schema list itself.
	found := false
	for _, s := range reg.Schemas() {
		if s.Name == "session_hub" {
			found = true
			break
		}
	}
	if !found {
		t.Error("session_hub must appear in reg.Schemas()")
	}
}

// TestSessionHubLeftProviderSurfaceExtras pins the extras-channel withdrawal:
// providerSurfaceExtras carries only its own experiment-flag members
// (restart_update / multi_edit); session_hub rides UnifiedProviderToolNames.
func TestSessionHubLeftProviderSurfaceExtras(t *testing.T) {
	full := &config.Config{}
	full.Desktop.ExperimentalAutonomousUpdate = true
	full.Agent.ExperimentalMultiEditInjection = boolPtr(true)
	got := providerSurfaceExtras(full)
	if contains(got, "session_hub") {
		t.Errorf("extras = %v, want no session_hub (tl2179: the switch channel is gone)", got)
	}
	if got := providerSurfaceExtras(nil); len(got) != 0 {
		t.Errorf("extras with nil config = %v, want empty", got)
	}
	found := false
	for _, name := range UnifiedProviderToolNames() {
		if name == "session_hub" {
			found = true
			break
		}
	}
	if !found {
		t.Error("UnifiedProviderToolNames must carry session_hub (常驻可见面)")
	}
}

// TestSessionHubPanelGateNarrowsActions is the 破坏即红对偶①（验收 3）: the
// collaboration panel gates stay effective after the switch retirement —
// with the read-tail gate off and no host create callback, the hub registers
// but its action enum must NOT advertise tail/create (nil-narrowing: a gated
// tool narrows the hub instead of leaving a dead action behind, 铁律 3).
func TestSessionHubPanelGateNarrowsActions(t *testing.T) {
	reg := buildHubBootGates(t, false, false)
	hub, ok := reg.Get("session_hub")
	if !ok {
		t.Fatal("session_hub must still register with panel gates closed (only the ACTIONS narrow)")
	}
	// Parse the ACTION enum (not substring scans: the static parameter-union
	// hubParamProperties legitimately contains "create" inside the card_action
	// enum regardless of gating).
	var parsed struct {
		Properties struct {
			Action struct {
				Enum []string `json:"enum"`
			} `json:"action"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(hub.Schema(), &parsed); err != nil {
		t.Fatalf("hub schema does not parse: %v", err)
	}
	enum := map[string]bool{}
	for _, a := range parsed.Properties.Action.Enum {
		enum[a] = true
	}
	for _, gated := range []string{"tail", "create"} {
		if enum[gated] {
			t.Errorf("panel-gated action %q must not appear in the hub action enum: %v", gated, parsed.Properties.Action.Enum)
		}
	}
	for _, want := range []string{"send", "contacts", "status"} {
		if !enum[want] {
			t.Errorf("ungated action %q missing from the hub action enum: %v", want, parsed.Properties.Action.Enum)
		}
	}
	// And the direct tools are unregistered under the same gates (unregistered,
	// not registered-but-refusing — task 173 semantics preserved).
	for _, name := range []string{"read_session_tail", "create_collab_session"} {
		if _, ok := reg.Get(name); ok {
			t.Errorf("%s must stay unregistered with its gate off", name)
		}
	}
}

// TestSessionHubForwardsToRegisteredTools pins行为等价 at the boot level: for the
// read-only actions the hub's result must equal calling the registered tool
// directly (495 口径 = 行为等价, not byte-level). It exercises the real registry
// instances the hub dispatches to, on a live collab directory.
func TestSessionHubForwardsToRegisteredTools(t *testing.T) {
	reg := buildHubBoot(t, true)
	hub, ok := reg.Get("session_hub")
	if !ok {
		t.Fatal("session_hub must be registered")
	}
	// Read-only actions with stable, side-effect-free outputs over an empty
	// directory: hub result must match the direct tool result exactly.
	for _, tc := range []struct {
		action string
		args   string
		direct string // registered tool name
	}{
		{"contacts", `{"action":"contacts"}`, "list_addressable_sessions"},
		{"status", `{"action":"status"}`, "get_session_status"},
	} {
		directTool, ok := reg.Get(tc.direct)
		if !ok {
			t.Fatalf("direct tool %s not registered", tc.direct)
		}
		// Direct call strips the hub's action key.
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(tc.args), &m); err != nil {
			t.Fatalf("bad args: %v", err)
		}
		delete(m, "action")
		directArgs, _ := json.Marshal(m)
		want, wantErr := directTool.Execute(context.Background(), directArgs)
		got, gotErr := hub.Execute(context.Background(), json.RawMessage(tc.args))
		if (wantErr == nil) != (gotErr == nil) {
			t.Errorf("action %s: direct err=%v hub err=%v", tc.action, wantErr, gotErr)
			continue
		}
		if got != want {
			t.Errorf("action %s: hub result %q != direct result %q (行为等价 violated)", tc.action, got, want)
		}
	}
}

// TestSessionHubDescriptionSizeBudget guards the ≈2.5KB L0 description (the hub
// replaces the nine scattered tools' ≈7KB) and the presence of the tail index.
func TestSessionHubDescriptionSizeBudget(t *testing.T) {
	reg := buildHubBoot(t, true)
	hub, _ := reg.Get("session_hub")
	if n := len(hub.Description()); n > 3500 {
		t.Errorf("hub description is %dB, want ≈2.5KB (under 3500B)", n)
	}
	if !strings.Contains(hub.Description(), "inspect tool:group/session") {
		t.Error("hub description missing deep-tool tail index")
	}
}

// nineCollabToolNames are the nine task-19/174/570 tools the hub aggregates.
var nineCollabToolNames = []string{
	"talk_to_session", "list_addressable_sessions", "read_session_tail",
	"get_session_status", "create_collab_session", "set_session_purpose",
	"get_message_status", "task_card", "extend_research_budget",
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

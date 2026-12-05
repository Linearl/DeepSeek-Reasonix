package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// Task 473 (X7-②/M1): the [desktop] boolean mirrors of the [agent] lab
// switches are retired. Every mirror folds into its [agent] key at load
// (OR semantics — the settings view always displayed the OR of both), the
// mirror field is cleared so an explicit off can never be resurrected, and
// the render face carries each key exactly once (in the [agent] section).

// labMirrorCases pins the whole fold table: [desktop] TOML key in, [agent]
// field (and its rendered [agent] key) out. tl2041 C 段：experimental_
// trace_as_state（[agent] trace_as_state 的旧拼写，原 odd-one 用例）自 struct
// 退役出表——task-473 折算运行数周=写实验证完毕，旧拼写承接见
// TestRetiredDesktopTraceAsStateMirrorSpelling。
var labMirrorCases = []struct {
	desktopKey string // [desktop] legacy TOML key
	agentKey   string // rendered [agent] TOML key
	agentField func(*Config) *bool
	desktopFld func(*Config) *bool
}{
	// tl1453: experimental_dream left the fold table with its feature; tl2041
	// retired both tombstone fields from the struct (retired_experimental_dream_test).
	// tl1741：experimental_session_collab 出 fold 表（双侧键退役，deprecated 清单承接）。
	{"experimental_auto_load_older", "experimental_auto_load_older",
		func(c *Config) *bool { return &c.Agent.ExperimentalAutoLoadOlder },
		func(c *Config) *bool { return &c.Desktop.ExperimentalAutoLoadOlder }},
	{"experimental_perf_monitor", "experimental_perf_monitor",
		func(c *Config) *bool { return &c.Agent.ExperimentalPerfMonitor },
		func(c *Config) *bool { return &c.Desktop.ExperimentalPerfMonitor }},
	{"experimental_heap_high_profile", "experimental_heap_high_profile",
		func(c *Config) *bool { return &c.Agent.ExperimentalHeapHighProfile },
		func(c *Config) *bool { return &c.Desktop.ExperimentalHeapHighProfile }},
	// 任务 517：B1/B2/B3 三个镜像键已随合并迁入 experimental_safety_cost_control
	// （fold → migrateSafetyCostControlMerge），不再作为独立镜像用例——
	// 迁移语义由 safety_cost_control_merge_test.go 覆盖。
	{"experimental_orphan_handling", "experimental_orphan_handling",
		func(c *Config) *bool { return &c.Agent.ExperimentalOrphanHandling },
		func(c *Config) *bool { return &c.Desktop.ExperimentalOrphanHandling }},
	// tl2041：experimental_model_capability_filter 出 fold 表（双侧键自 struct
	// 退役——task 551 gate 已移除，读入不渲染；deprecated 清单承接存量键）。
	// tl1741：experimental_runtime_reuse 出 fold 表（双侧键退役）。
	{"collab_guidance_merge", "collab_guidance_merge",
		func(c *Config) *bool { return &c.Agent.CollabGuidanceMerge },
		func(c *Config) *bool { return &c.Desktop.CollabGuidanceMerge }},
}

func writeLabMirrorConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// 验收①: a [desktop]-only true (older desktop build, no [agent] key) folds
// into the [agent] key and the mirror field is cleared — no value drift.
func TestLabMirrorKeysFoldDesktopTrueIntoAgent(t *testing.T) {
	for _, tc := range labMirrorCases {
		t.Run(tc.desktopKey, func(t *testing.T) {
			path := writeLabMirrorConfig(t, "[desktop]\n"+tc.desktopKey+" = true\n")
			cfg := LoadForEdit(path)
			if !*tc.agentField(cfg) {
				t.Fatalf("[desktop]-only true must fold into the [agent] key %s", tc.agentKey)
			}
			if *tc.desktopFld(cfg) {
				t.Fatalf("the [desktop] mirror %s must be cleared after the fold", tc.desktopKey)
			}
		})
	}
}

// 验收①: a legacy double-write config (both sections true, as pre-473 setters
// wrote them) folds without drift — the [agent] key stays on, the mirror clears.
func TestLabMirrorKeysFoldDoubleWriteWithoutDrift(t *testing.T) {
	for _, tc := range labMirrorCases {
		t.Run(tc.desktopKey, func(t *testing.T) {
			path := writeLabMirrorConfig(t, "[agent]\n"+tc.agentKey+" = true\n\n[desktop]\n"+tc.desktopKey+" = true\n")
			cfg := LoadForEdit(path)
			if !*tc.agentField(cfg) {
				t.Fatalf("double-write true must keep %s on", tc.agentKey)
			}
			if *tc.desktopFld(cfg) {
				t.Fatalf("the [desktop] mirror %s must be cleared after the fold", tc.desktopKey)
			}
		})
	}
}

// A mirror false (absent or explicit) carries no intent: nothing folds,
// nothing changes.
func TestLabMirrorKeysMirrorFalseKeepsAgentOff(t *testing.T) {
	path := writeLabMirrorConfig(t, `[desktop]
experimental_auto_load_older = false
experimental_perf_monitor = false
`)
	cfg := LoadForEdit(path)
	if cfg.Agent.ExperimentalAutoLoadOlder || cfg.Desktop.ExperimentalAutoLoadOlder {
		t.Fatal("mirror false must not turn the [agent] key on")
	}
	if cfg.Agent.ExperimentalPerfMonitor || cfg.Desktop.ExperimentalPerfMonitor {
		t.Fatal("mirror false must not turn the [agent] key on")
	}
}

// 验收③ (settings round-trip, off leg): a migrated-on switch turned off in
// Settings must stay off across save + reload — no resurrection from a stale
// tl1741：TestLabMirrorKeysOffSurvivesSaveRoundTrip（sessionCollab fold
// 用例）随撤开关删除——双侧键退役，fold 表已无此项。

func TestLabMirrorKeysOnSurvivesSaveRoundTrip(t *testing.T) {
	home := isolateUserConfigHome(t)
	path := UserConfigPath()
	requireTestPathWithin(t, home, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`[desktop]
experimental_auto_load_older = true
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := LoadForEdit(path)
	if err := cfg.SaveTo(path); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "experimental_auto_load_older = true") {
		t.Fatalf("save must carry the folded on state:\n%s", text)
	}
	if strings.Count(text, "experimental_auto_load_older =") != 1 {
		t.Fatalf("the key must be assigned exactly once (the [agent] row) after save:\n%s", text)
	}

	reloaded := LoadForEdit(path)
	if !reloaded.Agent.ExperimentalAutoLoadOlder {
		t.Fatal("folded on value must survive the round trip (读值不丢)")
	}
}

// 验收②: the render face carries each mirror key at most once — the
// [desktop] mirror rows are gone, the [agent] row (unconditional, fixed key
// set) remains. tl2041 C 段：experimental_trace_as_state 旧拼写已不在任何
// 渲染面（[agent] 键拼 trace_as_state，见下方 wanted 断言）。
func TestLabMirrorKeysRenderExactlyOnce(t *testing.T) {
	out := RenderTOMLForScope(&Config{}, RenderScopeUser)
	for _, tc := range labMirrorCases {
		// Count the "key =" assignment form, not the bare key: surviving
		// numeric-mirror comment texts may still mention a key name.
		assignment := tc.desktopKey + " ="
		if got := strings.Count(out, assignment); got != 1 {
			t.Fatalf("%s must be assigned exactly once in the render (the [agent] row), got %d:\n%s", tc.desktopKey, got, out)
		}
	}
	for _, want := range []string{
		"trace_as_state = false",
		// (experimental_trace_as_state absent: tl2041 retired the [desktop]
		// spelling — the [agent] row above is the only face.)
		// (experimental_dream absent: tl1453 retired the feature; tl2041 retired
		// both tombstone fields.)
		// (experimental_session_collab absent: tl1741 retired the key from the render face.)
		"experimental_auto_load_older = false",
		"experimental_perf_monitor = false",
		"experimental_heap_high_profile = false",
		"experimental_autonomous_idle_terminate = false",
		"experimental_loop_streak_note = false",
		"experimental_event_wait_recheck = false",
		"experimental_orphan_handling = false",
		// (experimental_model_capability_filter absent: tl2041 retired both
		// struct fields; task 551 had already stopped rendering it.)
		// (experimental_runtime_reuse absent: tl1741 retired the key from the render face.)
		"collab_guidance_merge = false",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("the [agent] row must still render false when off, missing %q\n---\n%s", want, out)
		}
	}
}

// tl2041 C 段（写实序列收尾）：[desktop] 旧拼写 experimental_trace_as_state
// 的存量行——字段已删，decode 后必须出现在 Undecoded（重加镜像字段即红），
// [agent] trace_as_state 照常渲染；LoadForEdit+SaveTo 掉行（deprecated WARN
// 承接可见性）。task-473 折算已把历史 true 写实进 [agent] 键数周，此测试钉
// 「旧拼写不再承载任何值」。
func TestRetiredDesktopTraceAsStateMirrorSpelling(t *testing.T) {
	oldCfg := `
[agent]
trace_as_state = true

[desktop]
experimental_trace_as_state = true
`
	var got Config
	md, err := toml.Decode(oldCfg, &got)
	if err != nil {
		t.Fatalf("old config with the retired mirror spelling does not parse: %v", err)
	}
	if !got.Agent.TraceAsState {
		t.Fatal("the [agent] key must keep carrying the value")
	}
	undecoded := map[string]bool{}
	for _, k := range md.Undecoded() {
		undecoded[k.String()] = true
	}
	if !undecoded["desktop.experimental_trace_as_state"] {
		t.Fatalf("the retired [desktop] spelling must be undecoded (tl2041: no mirror field left), got %v", undecoded)
	}
	rendered := RenderTOMLForScope(&got, RenderScopeUser)
	if strings.Contains(rendered, "experimental_trace_as_state") {
		t.Fatalf("the retired [desktop] spelling rendered back on save:\n%s", rendered)
	}
	if !strings.Contains(rendered, "trace_as_state = true") {
		t.Fatalf("the [agent] trace_as_state row must survive the re-render:\n%s", rendered)
	}

	home := isolateUserConfigHome(t)
	path := UserConfigPath()
	requireTestPathWithin(t, home, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[desktop]\nexperimental_trace_as_state = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := LoadForEdit(path)
	if err := cfg.SaveTo(path); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "experimental_trace_as_state") {
		t.Fatalf("save must drop the retired [desktop] spelling:\n%s", raw)
	}
}

// The settings setters are the only write path: they write the [agent] key
// and clear the retired [desktop] mirror, so a save drops the legacy key.
// tl2041 C 段：SetExperimentalTraceAsState 的镜像清零动作随字段退役消失——
// setter 现单写 [agent] 键（下方独立断言钉住）。
func TestLabMirrorSettersSingleWrite(t *testing.T) {
	c := &Config{}
	setters := []struct {
		name    string
		apply   func(bool) error
		agent   func() bool
		desktop func() bool
	}{
		// tl1741：SetExperimentalSessionCollab 条目随撤开关退役。
		{"SetExperimentalAutoLoadOlder", c.SetExperimentalAutoLoadOlder,
			func() bool { return c.Agent.ExperimentalAutoLoadOlder },
			func() bool { return c.Desktop.ExperimentalAutoLoadOlder }},
		{"SetExperimentalPerfMonitor", c.SetExperimentalPerfMonitor,
			func() bool { return c.Agent.ExperimentalPerfMonitor },
			func() bool { return c.Desktop.ExperimentalPerfMonitor }},
		{"SetExperimentalHeapHighProfile", c.SetExperimentalHeapHighProfile,
			func() bool { return c.Agent.ExperimentalHeapHighProfile },
			func() bool { return c.Desktop.ExperimentalHeapHighProfile }},
		// 任务 517：B1/B2/B3 三个 setter 撤销，写路径并入 SetExperimentalSafetyCostControl
		// （safety_cost_control_merge_test.go 覆盖）。tl1816：总开关 setter 亦
		// 退役——「安全 / 成本控制」唯一控制面=三个细粒度子开关（722 口径）。
		{"SetExperimentalOrphanHandling", c.SetExperimentalOrphanHandling,
			func() bool { return c.Agent.ExperimentalOrphanHandling },
			func() bool { return c.Desktop.ExperimentalOrphanHandling }},
		// tl2041：experimental_model_capability_filter 双侧键自 struct 退役
		// （task 551 已移除 gate 与写路径）——setter 表无此项，deprecated
		// 清单承接存量手写键。
		// tl1741：SetExperimentalRuntimeReuse 条目随撤开关退役。
		{"SetCollabGuidanceMerge", c.SetCollabGuidanceMerge,
			func() bool { return c.Agent.CollabGuidanceMerge },
			func() bool { return c.Desktop.CollabGuidanceMerge }},
	}
	for _, s := range setters {
		t.Run(s.name, func(t *testing.T) {
			if err := s.apply(true); err != nil {
				t.Fatal(err)
			}
			if !s.agent() {
				t.Fatalf("%s(true) must write the [agent] key", s.name)
			}
			if s.desktop() {
				t.Fatalf("%s(true) must leave the retired [desktop] mirror off", s.name)
			}
			if err := s.apply(false); err != nil {
				t.Fatal(err)
			}
			if s.agent() || s.desktop() {
				t.Fatalf("%s(false) must clear both fields", s.name)
			}
		})
	}
}

// tl2041 C 段：SetExperimentalTraceAsState 单写 [agent] trace_as_state——
// 镜像字段已删，无第二写面可清（labMirrorCases 出表后的独立钉）。
func TestSetExperimentalTraceAsStateSingleWritesAgentKey(t *testing.T) {
	c := &Config{}
	if err := c.SetExperimentalTraceAsState(true); err != nil {
		t.Fatal(err)
	}
	if !c.Agent.TraceAsState {
		t.Fatal("SetExperimentalTraceAsState(true) must write the [agent] key")
	}
	if err := c.SetExperimentalTraceAsState(false); err != nil {
		t.Fatal(err)
	}
	if c.Agent.TraceAsState {
		t.Fatal("SetExperimentalTraceAsState(false) must clear the [agent] key")
	}
}

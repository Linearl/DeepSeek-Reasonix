package config

import "testing"

// tl2625 ①⑥：会话级委派默认后台 + 有界前台轮数预算的配置缺省。
func TestTL2625SubagentBackgroundDefaults(t *testing.T) {
	var cfg Config
	if !cfg.AgentSubagentBackgroundDefault() {
		t.Fatalf("subagent_background_default unset must default to true (tl2625)")
	}
	if got := cfg.AgentSubagentForegroundMaxRounds(); got != defaultSubagentForegroundMaxRounds {
		t.Fatalf("subagent_foreground_max_rounds unset = %d, want default %d", got, defaultSubagentForegroundMaxRounds)
	}
	off := false
	cfg.Agent.SubagentBackgroundDefault = &off
	if cfg.AgentSubagentBackgroundDefault() {
		t.Fatalf("explicit subagent_background_default=false must restore opt-in background")
	}
	zero := 0
	cfg.Agent.SubagentForegroundMaxRounds = &zero
	if got := cfg.AgentSubagentForegroundMaxRounds(); got != 0 {
		t.Fatalf("explicit 0 must disable the auto-background budget, got %d", got)
	}
}

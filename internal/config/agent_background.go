package config

// tl2625 — sub-agent default-background knobs (fields live on AgentConfig).

// defaultSubagentForegroundMaxRounds is the tool-round budget after which an
// explicitly foreground sub-agent dispatch auto-backgrounds (tl2625 ⑥).
const defaultSubagentForegroundMaxRounds = 30

// AgentSubagentBackgroundDefault reports whether task/read_only_task
// dispatches default to background jobs (tl2625). Unset keeps the default-on
// posture; an explicit false restores opt-in background via run_in_background.
func (c *Config) AgentSubagentBackgroundDefault() bool {
	return c.Agent.SubagentBackgroundDefault == nil || *c.Agent.SubagentBackgroundDefault
}

// AgentSubagentForegroundMaxRounds returns the bounded-foreground tool-round
// budget. Omitted/negative values keep the default; explicit 0 disables the
// auto-background detach entirely.
func (c *Config) AgentSubagentForegroundMaxRounds() int {
	if c.Agent.SubagentForegroundMaxRounds == nil || *c.Agent.SubagentForegroundMaxRounds < 0 {
		return defaultSubagentForegroundMaxRounds
	}
	return *c.Agent.SubagentForegroundMaxRounds
}

package boot

import (
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/skill"
)

// tl2623 —— agent 类型目录：名单取 skill store 的 runAs=subagent skills 与
// .reasonix/agent custom agents（boot 期快照，不进 provider schema）；状态在
// 查询/调用时经活 profileLookup 解析，中途禁用不重写任何 prompt。
func agentTypeEntries(skillStore *skill.Store, customAgents []agent.CustomAgentDefinition, all *skill.Store, disabled []string) func() []agent.AgentTypeEntry {
	return func() []agent.AgentTypeEntry {
		var out []agent.AgentTypeEntry
		seen := map[string]bool{}
		for _, sk := range skillStore.List() {
			if sk.RunAs != skill.RunSubagent || seen[sk.Name] {
				continue
			}
			seen[sk.Name] = true
			out = append(out, agent.AgentTypeEntry{
				Name:        sk.Name,
				Description: strings.TrimSpace(sk.Description),
				Source:      "skill",
				ReadOnly:    agent.ProfileFromSkill(skillStore.Prepare(sk)).ReadOnly,
			})
		}
		for _, def := range customAgents {
			if _, ok := agent.ProfileFromCustomAgent(def); !ok || seen[def.Name] {
				continue
			}
			seen[def.Name] = true
			out = append(out, agent.AgentTypeEntry{
				Name:        def.Name,
				Description: strings.TrimSpace(def.Description),
				Source:      "custom",
			})
		}
		// Only explicitly disabled profiles may reappear, by name alone.
		// Execution continues to use the filtered store.
		if all != nil && len(disabled) > 0 {
			hidden := map[string]bool{}
			for _, name := range disabled {
				hidden[config.SkillNameKey(name)] = true
			}
			for _, sk := range all.List() {
				if sk.RunAs == skill.RunSubagent && !seen[sk.Name] && hidden[config.SkillNameKey(sk.Name)] {
					seen[sk.Name] = true
					out = append(out, agent.AgentTypeEntry{Name: sk.Name, Source: "skill"})
				}
			}
		}
		return out
	}
}

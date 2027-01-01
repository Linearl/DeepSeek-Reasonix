package boot

import (
	"reasonix/internal/agent"
	"reasonix/internal/skill"
)

func skillProfileLookup(store *skill.Store) agent.ProfileLookup {
	return func(name string) (agent.ProfileDefinition, bool) {
		sk, ok := store.Read(name)
		if !ok || sk.RunAs != skill.RunSubagent {
			return agent.ProfileDefinition{}, false
		}
		profile := agent.ProfileFromSkill(store.Prepare(sk))
		profile.SkillOrigin = store.UsageOrigin(sk)
		return profile, true
	}
}

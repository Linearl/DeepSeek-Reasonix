package control

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"reasonix/internal/command"
	"reasonix/internal/skill"
)

// skillSet owns the session's discovered skills: the enabled subset surfaced to
// the model, the full set (including config-disabled ones) for management
// surfaces, and the optional reloadable stores that supersede the
// construction-time snapshots. It is the skills slice of the Capabilities concern
// (alongside mcpManager).
//
// No lock: every field is set once at construction and only read thereafter.
// Skills are discovered at boot and never mutated in place — SetSkillEnabled
// persists a config preference and relies on a controller rebuild to take effect.
type skillSet struct {
	enabled  []skill.Skill // discovered + enabled skills (the live store supersedes when set)
	all      []skill.Skill // every discoverable skill, including config-disabled ones
	store    *skill.Store  // reloadable enabled-skill store; nil falls back to enabled
	allStore *skill.Store  // reloadable all-skill store; nil falls back to all/enabled
}

func newSkillSet(enabled, all []skill.Skill, store, allStore *skill.Store) skillSet {
	return skillSet{enabled: enabled, all: all, store: store, allStore: allStore}
}

// list returns the enabled skills, preferring the live store.
func (s *skillSet) list() []skill.Skill {
	if s.store != nil {
		return s.store.List()
	}
	return s.enabled
}

func (s *skillSet) slashList() []skill.Skill {
	if s.store != nil {
		return s.store.SlashList()
	}
	return skill.VisibleSlashSkills(s.enabled)
}

// listAll returns every discoverable skill (including disabled), preferring the
// live store, for management surfaces that re-enable a hidden skill.
func (s *skillSet) listAll() []skill.Skill {
	if s.allStore != nil {
		return s.allStore.List()
	}
	if len(s.all) > 0 {
		return s.all
	}
	return s.enabled
}

func (s *skillSet) bySlashName(name string) (skill.Skill, bool) {
	if s.store != nil {
		return s.store.ReadSlash(name)
	}
	return skill.ResolveSlashSkill(s.enabled, name)
}

func (s *skillSet) prepare(sk skill.Skill) skill.Skill {
	if s.store != nil {
		return s.store.Prepare(sk)
	}
	return sk
}

// SkillSlashEntry keeps the model's slash_command expansion identical at
// startup and after ReloadCommands. Listing a command never triggers OnLoad.
func SkillSlashEntry(store *skill.Store, sk skill.Skill) command.SlashEntry {
	set := skillSet{store: store}
	return command.SlashEntry{
		Name:        sk.SlashName(),
		Description: sk.Description,
		Render:      func(args []string) string { return set.render(sk, strings.Join(args, " ")) },
		OnLoad:      func(ctx context.Context) { store.RecordLoad(ctx, sk, "slash_command", false) },
	}
}

func (s *skillSet) runSlash(ctx context.Context, sk skill.Skill, input string, runner skill.SubagentRunner, ordinal int) (answer string, err error) {
	ctx, usage := s.invocationOrigin(ctx, sk, ordinal).Begin(ctx, "slash", true, true)
	defer usage.End(&err)
	return runner(ctx, sk, input, skill.SubagentRunOptions{HostInitiated: true})
}

func (s *skillSet) failedInvocation(ctx context.Context, sk skill.Skill, err error) {
	_, usage := s.invocationOrigin(ctx, sk, 0).Begin(ctx, "slash", true, true)
	usage.Finish(err)
}

func (s *skillSet) render(sk skill.Skill, args string) string {
	if s.store != nil {
		return s.store.Render(sk, args)
	}
	return skill.Render(sk, args)
}

// renderPinned renders a skill in the pinned invocation form — byte-identical
// to the run_skill tool product. Inline slash invocation ("/name args") sends
// this instead of bare Render output so context compaction and provenance treat
// both entry points the same (task 395, upstream #11004/#11007).
func (s *skillSet) renderPinned(sk skill.Skill, args string) string {
	if s.store != nil {
		return s.store.RenderInline(sk, args)
	}
	return skill.RenderInline(sk, args)
}

// prepareInvocationComposition is the ONE invocation expansion implementation
// (tl2680): pump and steer loader both consume it — byte-identical expansions;
// skillSet is immutable so the loader needs no controller mutex.
func (s *skillSet) prepareInvocationComposition(input string, requests []InvocationRequest) (preparedInvocationTurn, error) {
	ordered := append([]InvocationRequest(nil), requests...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Offset < ordered[j].Offset })
	inline := make([]skill.Skill, 0, len(ordered))
	subagents := make([]skill.Skill, 0, len(ordered))
	visible := s.slashList()
	for _, request := range ordered {
		sk, ok := skill.ResolveSlashSkill(visible, request.Name)
		if !ok {
			return preparedInvocationTurn{}, fmt.Errorf("unknown invocation: /%s", strings.TrimSpace(request.Name))
		}
		if request.skillOrigin != "" && request.skillOrigin != skillOriginDigest(sk) {
			return preparedInvocationTurn{}, fmt.Errorf("skill source changed for /%s, submit a new invocation", sk.SlashName())
		}
		kind := "skill"
		if sk.RunAs == skill.RunSubagent {
			kind = "subagent"
		}
		if strings.TrimSpace(request.Kind) != "" && request.Kind != kind {
			return preparedInvocationTurn{}, fmt.Errorf("invocation /%s is %s, not %s", sk.SlashName(), kind, request.Kind)
		}
		if sk.RunAs == skill.RunSubagent {
			subagents = append(subagents, sk)
		} else {
			inline = append(inline, sk)
		}
	}

	parts := make([]string, 0, len(inline)+1)
	for _, sk := range inline {
		// Task 402 (upstream #11145/#11149): render through the same pinned
		// form as the run_skill tool and the typed "/name args" path (task
		// 395) so all three entry points produce byte-identical products.
		parts = append(parts, s.renderPinned(sk, ""))
	}
	if strings.TrimSpace(input) != "" {
		parts = append(parts, input)
	}
	composed := strings.Join(parts, "\n\n")
	if strings.TrimSpace(input) == "" {
		if len(subagents) > 0 {
			return preparedInvocationTurn{}, fmt.Errorf("subagent invocation requires a task")
		}
	}
	return preparedInvocationTurn{composed: composed, inline: inline, subagents: subagents}, nil
}

// writer returns the live store to use for authoring (create/delete), preferring
// allStore since management surfaces must resolve disabled and builtin skills
// too (e.g. a create-time name-collision check). nil when this session has no
// reloadable store (e.g. a construction-time-only test snapshot).
func (s *skillSet) writer() *skill.Store {
	if s.allStore != nil {
		return s.allStore
	}
	return s.store
}

package control

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"reasonix/internal/sessioninbox"
	"reasonix/internal/skill"
)

const parkedSkillKey = "skillLoadsV1"

// Persist only the identity of the already rendered original. Re-resolving
// its name during replay could attribute it to a replacement file.
type parkedSkillLoad struct {
	ID     string      `json:"id"`
	Name   string      `json:"name"`
	Scope  skill.Scope `json:"scope"`
	Plugin string      `json:"plugin,omitempty"`
	Path   string      `json:"path"`
}

func (c *Controller) submitInlineSkill(sk skill.Skill, task, raw, display string, run func(context.Context, string, string, string) error) {
	sent := c.skills.renderPinned(sk, task)
	replay := newTurnParkReplay(sent, display, "skill_slash")
	receipt := parkedSkillLoad{rand.Text(), sk.Name, sk.Scope, sk.Plugin, sk.Path}
	replay.skillLoads = encodeSkillLoads([]parkedSkillLoad{receipt})
	c.runGuardedOrParkReplay(func(ctx context.Context) error {
		receipt.record(ctx, c.skills.store)
		return run(ctx, sent, raw, display)
	}, replay)
}

func (r parkedSkillLoad) record(ctx context.Context, store *skill.Store) {
	if r.ID == "" {
		return
	}
	sk := skill.Skill{Name: r.Name, Scope: r.Scope, Plugin: r.Plugin, Path: r.Path}
	store.UsageOrigin(sk).WithInvocationID(r.ID).RecordLoad(ctx, "slash", true)
}

func encodeSkillLoads(loads []parkedSkillLoad) string {
	b, _ := json.Marshal(loads)
	return string(b)
}

func decodeSkillLoads(encoded string) []parkedSkillLoad {
	if encoded == "" {
		return nil
	}
	var loads []parkedSkillLoad
	if json.Unmarshal([]byte(encoded), &loads) != nil {
		return nil
	}
	return loads
}

func recordSkillLoads(ctx context.Context, store *skill.Store, encoded string) {
	for _, r := range decodeSkillLoads(encoded) {
		r.record(ctx, store)
	}
}

// recordInvocationLoads writes one usage receipt per expanded inline chip
// (tl2680): no run ctx here, so receipt ids derive directly from the item id
// — identical to the pump's invocationOrigin for the same item.
func recordInvocationLoads(ctx context.Context, store *skill.Store, itemID string, inline []skill.Skill) {
	for i, sk := range inline {
		store.UsageOrigin(sk).
			WithInvocationID(inboxInvocationReceiptID(itemID, sk.RunAs, i)).
			RecordLoad(ctx, "composer", true)
	}
}

// Never accept attribution from caller-supplied Extra or carry a rendered
// skill over to a new body typed into the inbox editor.
func withSkillLoads(extra map[string]string, encoded string) map[string]string {
	out := maps.Clone(extra)
	if encoded == "" {
		delete(out, parkedSkillKey)
		return out
	}
	if out == nil {
		out = make(map[string]string)
	}
	out[parkedSkillKey] = encoded
	return out
}

func editedInboxExtra(previous sessioninbox.PromptEnvelope, submit string) map[string]string {
	if submit == previous.SubmitText {
		return maps.Clone(previous.Extra)
	}
	return withSkillLoads(previous.Extra, "")
}

func mergeSkillLoads(extra map[string]string, envelopes []sessioninbox.PromptEnvelope) {
	var loads []parkedSkillLoad
	seen := map[string]bool{}
	for _, env := range envelopes {
		for _, r := range decodeSkillLoads(env.Extra[parkedSkillKey]) {
			if !seen[r.ID] {
				seen[r.ID] = true
				loads = append(loads, r)
			}
		}
	}
	if len(loads) > 0 {
		extra[parkedSkillKey] = encodeSkillLoads(loads)
	}
}

type inboxInvocationKey struct{}

// This is server-owned metadata, excluded from the client's idempotency hash.
func skillOriginDigest(sk skill.Skill) string {
	b, _ := json.Marshal([5]string{sk.Name, string(sk.Scope), sk.Plugin, sk.Path, string(sk.RunAs)})
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func hasInboxInvocations(env sessioninbox.PromptEnvelope) bool {
	return env.Invocation != nil || len(env.Invocations) != 0
}

// hasInboxSubagentInvocations reports whether any frozen entity is an explicit
// subagent chip (tl2680: inline chips no longer veto; a subagent chip keeps
// its veto — the pump is the only complete execution path for one).
func hasInboxSubagentInvocations(env sessioninbox.PromptEnvelope) bool {
	if env.Invocation != nil && strings.EqualFold(strings.TrimSpace(env.Invocation.Kind), "subagent") {
		return true
	}
	for _, inv := range env.Invocations {
		if strings.EqualFold(strings.TrimSpace(inv.Kind), "subagent") {
			return true
		}
	}
	return false
}

// Inbox row IDs are persisted UUIDs. Include the kind and ordinal so two
// identical chips in the same submission remain independent calls.
func (s *skillSet) invocationOrigin(ctx context.Context, sk skill.Skill, ordinal int) skill.UsageOrigin {
	origin := s.store.UsageOrigin(sk)
	id, _ := ctx.Value(inboxInvocationKey{}).(string)
	if id == "" {
		return origin
	}
	return origin.WithInvocationID(inboxInvocationReceiptID(id, sk.RunAs, ordinal))
}

// inboxInvocationReceiptID derives the durable invocation id for one chip of
// one inbox item — shared by the pump and the steer loader, so the same entity
// attributes to the same id space on both delivery paths (tl2613 ledger).
func inboxInvocationReceiptID(itemID string, runAs skill.RunAs, ordinal int) string {
	key := fmt.Sprintf("inbox/%s/%s/%d", itemID, runAs, ordinal)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
}

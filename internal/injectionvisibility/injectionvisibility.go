// Package injectionvisibility is the injection-visibility SSOT (tl2508).
// Canonical file, consumers, and degradation contract: see doc.go.
package injectionvisibility

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"sync"
)

//go:embed rules.json
var canonicalRules []byte

// Action is what a consumer does with an injected message it matched.
type Action string

const (
	// ActionVisible renders the message in full (notice card / bubble).
	ActionVisible Action = "visible"
	// ActionFolded renders a one-line summary bar that expands on click.
	ActionFolded Action = "folded"
	// ActionHidden renders nothing (machine contracts); a leaked historical
	// row still folds rather than deleting, so the visibility contract survives.
	ActionHidden Action = "hidden"
)

// Canonical injection ids (rules.json entries). Consumers key behavior on
// these strings; renaming an id in rules.json must update these together —
// the anchor pin tests in internal/agent fail on drift.
const (
	IDCompactionBriefing    = "compaction_briefing"
	IDPinnedContextRevision = "pinned_context_revision"
	IDHostAutoGuard         = "host_auto_guard"
	IDHostTransientBlock    = "host_transient_block"
	IDHostGuidance          = "host_guidance"
	IDCompactionSummaryTag  = "compaction_summary_tag"
	IDSteer                 = "steer"
	IDUnappliedSteer        = "unapplied_steer"
	IDBackgroundWakeTurn    = "background_wake_turn"
	IDInterruptedTurn       = "interrupted_turn"
	IDProviderRequestFailed = "provider_request_failed"
	IDFinalReadiness        = "final_readiness"
	IDIncompleteRead        = "incomplete_read"
	IDReadCompletion        = "read_completion"
	IDProtocolRecovery      = "protocol_recovery"
)

// Injection is one rule: a stable id, the action, and the anchors that
// recognize the class. Anchors use three recognition dimensions so every
// consumer can match what it actually sees:
//
//   - codes: exact equality against a history row Code / event kind.
//   - leads: prefix match against message text (callers strip the "↪ " notice
//     prefix first).
//   - tags: XML open-tag match ("<" + tag followed by whitespace or ">").
type Injection struct {
	ID     string   `json:"id"`
	Action Action   `json:"action"`
	Codes  []string `json:"codes,omitempty"`
	Leads  []string `json:"leads,omitempty"`
	Tags   []string `json:"tags,omitempty"`
	Note   string   `json:"note,omitempty"`
}

// Ruleset is a validated rules payload plus its lookup indexes. The zero-safe
// lookup semantics are the degradation path: any miss (unknown id, no anchor
// match) resolves to ActionVisible.
type Ruleset struct {
	Version    int         `json:"version"`
	Updated    string      `json:"updated,omitempty"`
	Owner      string      `json:"owner,omitempty"`
	Contract   string      `json:"contract,omitempty"`
	Injections []Injection `json:"injections"`

	checksum    string
	byID        map[string]Injection
	codeAction  map[string]Action
	leadAction  map[string]Action
	sortedLeads []string
	tagAction   map[string]Action
}

var idPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Parse validates and indexes a rules payload. It is strict on purpose: a
// typo'd action or a duplicated anchor must fail loudly here (callers degrade
// to SafeDefaults) instead of silently mis-rendering one class forever.
func Parse(data []byte) (*Ruleset, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var rs Ruleset
	if err := dec.Decode(&rs); err != nil {
		return nil, fmt.Errorf("injectionvisibility: decode rules: %w", err)
	}
	if rs.Version < 1 {
		return nil, fmt.Errorf("injectionvisibility: version = %d, want >= 1", rs.Version)
	}
	if len(rs.Injections) == 0 {
		return nil, fmt.Errorf("injectionvisibility: no injections defined")
	}
	rs.byID = make(map[string]Injection, len(rs.Injections))
	rs.codeAction = make(map[string]Action)
	rs.leadAction = make(map[string]Action)
	rs.tagAction = make(map[string]Action)
	seenLead := make(map[string]string)
	seenTag := make(map[string]string)
	seenCode := make(map[string]string)
	for i := range rs.Injections {
		inj := rs.Injections[i]
		if !idPattern.MatchString(inj.ID) {
			return nil, fmt.Errorf("injectionvisibility: injection %d id %q must match %s", i, inj.ID, idPattern.String())
		}
		if _, dup := rs.byID[inj.ID]; dup {
			return nil, fmt.Errorf("injectionvisibility: duplicate injection id %q", inj.ID)
		}
		switch inj.Action {
		case ActionVisible, ActionFolded, ActionHidden:
		default:
			return nil, fmt.Errorf("injectionvisibility: injection %q action %q must be visible|folded|hidden", inj.ID, inj.Action)
		}
		if len(inj.Codes) == 0 && len(inj.Leads) == 0 && len(inj.Tags) == 0 {
			return nil, fmt.Errorf("injectionvisibility: injection %q has no anchors (codes/leads/tags)", inj.ID)
		}
		for _, code := range inj.Codes {
			if code == "" {
				return nil, fmt.Errorf("injectionvisibility: injection %q has empty code anchor", inj.ID)
			}
			if prev, dup := seenCode[code]; dup {
				return nil, fmt.Errorf("injectionvisibility: code anchor %q duplicated between %s and %s", code, prev, inj.ID)
			}
			seenCode[code] = inj.ID
			rs.codeAction[code] = inj.Action
		}
		for _, lead := range inj.Leads {
			if lead == "" {
				return nil, fmt.Errorf("injectionvisibility: injection %q has empty lead anchor", inj.ID)
			}
			if prev, dup := seenLead[lead]; dup {
				return nil, fmt.Errorf("injectionvisibility: lead anchor %q duplicated between %s and %s", lead, prev, inj.ID)
			}
			seenLead[lead] = inj.ID
			rs.leadAction[lead] = inj.Action
			rs.sortedLeads = append(rs.sortedLeads, lead)
		}
		for _, tag := range inj.Tags {
			if tag == "" {
				return nil, fmt.Errorf("injectionvisibility: injection %q has empty tag anchor", inj.ID)
			}
			if prev, dup := seenTag[tag]; dup {
				return nil, fmt.Errorf("injectionvisibility: tag anchor %q duplicated between %s and %s", tag, prev, inj.ID)
			}
			seenTag[tag] = inj.ID
			rs.tagAction[tag] = inj.Action
		}
		rs.byID[inj.ID] = inj
	}
	sort.Strings(rs.sortedLeads)
	sum := sha256.Sum256(data)
	rs.checksum = hex.EncodeToString(sum[:])
	return &rs, nil
}

var (
	defaultOnce sync.Once
	defaultSet  *Ruleset
)

// Default returns the embedded canonical ruleset. The embedded file makes the
// canonical rules load-fail only on a build accident, which the anchor pin
// tests make red long before a release; if it ever does fail, Default logs
// loudly and degrades to SafeDefaults (show everything).
func Default() *Ruleset {
	defaultOnce.Do(func() {
		rs, err := Parse(canonicalRules)
		if err != nil {
			slog.Error("injectionvisibility: embedded canonical rules corrupt; failing open to safe defaults (all injections visible)", "error", err)
			rs = SafeDefaults()
		}
		defaultSet = rs
	})
	return defaultSet
}

// CanonicalChecksum is the sha256 hex of the embedded canonical rules bytes —
// the value GET /injection-visibility reports and embedded client copies
// verify against.
func CanonicalChecksum() string { return Default().Checksum() }

// SafeDefaults is the fail-open degradation ruleset: no rules at all, so every
// lookup misses and resolves to ActionVisible. An empty ruleset — not a second
// hand-written rule copy — is the whole point: a broken rules layer must never
// silently substitute different rules.
func SafeDefaults() *Ruleset {
	return &Ruleset{
		Version:    0,
		Injections: []Injection{},
		byID:       map[string]Injection{},
		codeAction: map[string]Action{},
		leadAction: map[string]Action{},
		tagAction:  map[string]Action{},
	}
}

// ActionForInjection resolves the action for a canonical injection id.
// Unknown ids (including the whole SafeDefaults ruleset) fail open to
// ActionVisible.
func (r *Ruleset) ActionForInjection(id string) Action {
	if inj, ok := r.byID[id]; ok {
		return inj.Action
	}
	return ActionVisible
}

// InjectionByID returns the rule for a canonical id, if the ruleset defines it.
func (r *Ruleset) InjectionByID(id string) (Injection, bool) {
	inj, ok := r.byID[id]
	return inj, ok
}

// ActionByCode resolves the action for a history row Code / event kind.
func (r *Ruleset) ActionByCode(code string) (Action, bool) {
	a, ok := r.codeAction[code]
	return a, ok
}

// ActionByLead resolves the action for the first lead anchor that prefixes
// text, scanning leads in sorted order so the result is deterministic even if
// a future edit introduces overlapping prefixes. Callers strip the "↪ " notice
// prefix before calling.
func (r *Ruleset) ActionByLead(text string) (Action, string, bool) {
	for _, lead := range r.sortedLeads {
		if strings.HasPrefix(text, lead) {
			return r.leadAction[lead], lead, true
		}
	}
	return ActionVisible, "", false
}

// ActionByTag resolves the action for an XML tag name (no angle brackets).
func (r *Ruleset) ActionByTag(tag string) (Action, bool) {
	a, ok := r.tagAction[tag]
	return a, ok
}

// Checksum is the sha256 hex of the bytes this ruleset was parsed from.
func (r *Ruleset) Checksum() string { return r.checksum }

// CanonicalBytes exposes the embedded canonical file bytes (the generator and
// the generated-copy pin test read through this so there is exactly one
// embedded source in the binary).
func CanonicalBytes() []byte { return canonicalRules }

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
)

// Ratchet snapshot, in weighted units: no file may exceed its budget and no
// rule may exceed its repo ceiling. Both are relaxed only by hand, in a diff a
// reviewer sees.
type Baseline struct {
	Limits map[string]int            `json:"limits"`
	Files  map[string]map[string]int `json:"files"`
}

func loadBaseline(path string) (*Baseline, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var b Baseline
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if b.Limits == nil {
		b.Limits = map[string]int{}
	}
	if b.Files == nil {
		b.Files = map[string]map[string]int{}
	}
	return &b, nil
}

func baselineFrom(findings []Finding) *Baseline {
	b := &Baseline{Limits: map[string]int{}, Files: map[string]map[string]int{}}
	for _, rule := range allRules {
		b.Limits[rule] = 0
	}
	for _, f := range findings {
		b.Limits[f.Rule] += f.Weight
		if b.Files[f.File] == nil {
			b.Files[f.File] = map[string]int{}
		}
		b.Files[f.File][f.Rule] += f.Weight
	}
	return b
}

func (b *Baseline) write(path string) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func (b *Baseline) exceeded(findings []Finding) ([]Finding, []string) {
	counts := map[string]map[string]int{}
	totals := map[string]int{}
	for _, f := range findings {
		if counts[f.File] == nil {
			counts[f.File] = map[string]int{}
		}
		counts[f.File][f.Rule] += f.Weight
		totals[f.Rule] += f.Weight
	}

	var msgs []string
	over := map[string]map[string]bool{}
	for _, file := range sortedKeys(counts) {
		for _, rule := range sortedKeys(counts[file]) {
			allowed := b.Files[file][rule]
			if got := counts[file][rule]; got > allowed {
				msgs = append(msgs, fmt.Sprintf("%s: %s is %d over its %d budget", file, rule, got, allowed))
				if over[file] == nil {
					over[file] = map[string]bool{}
				}
				over[file][rule] = true
			}
		}
	}
	for _, rule := range sortedKeys(totals) {
		if totals[rule] > b.Limits[rule] {
			msgs = append(msgs, fmt.Sprintf("repo total for %s is %d, above the %d ceiling", rule, totals[rule], b.Limits[rule]))
		}
	}

	var shown []Finding
	for _, f := range findings {
		if over[f.File][f.Rule] {
			shown = append(shown, f)
		}
	}
	return shown, msgs
}

// desktopBaselineEntry identifies one grandfathered violation the way the
// repo-root architecture-baseline.json does (rule, file, target — no line, so
// edits that shift lines don't churn the baseline).
type desktopBaselineEntry struct {
	Rule   string `json:"rule"`
	File   string `json:"file"`
	Target string `json:"target"`
}

// DesktopBaseline carries the shrink-only exemption snapshot for the desktop
// dependency rules. Unlike Baseline it has no -update channel: entries are
// hand-edited after review, removed when the debt is repaid, never added.
type DesktopBaseline struct {
	Violations map[string]desktopBaselineEntry `json:"violations"`
}

func loadDesktopBaseline(path string) (*DesktopBaseline, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		// No snapshot yet: nothing is exempted, which is the safe direction.
		return &DesktopBaseline{Violations: map[string]desktopBaselineEntry{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var b DesktopBaseline
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if b.Violations == nil {
		b.Violations = map[string]desktopBaselineEntry{}
	}
	return &b, nil
}

// desktopFingerprint mirrors scripts/check-architecture.mjs: sha256 of
// rule, file and target joined by NUL bytes. Same violation, different spot,
// different fingerprint — the snapshot can't be stretched over new debt.
func desktopFingerprint(rule, file, target string) string {
	h := sha256.New()
	h.Write([]byte(rule))
	h.Write([]byte{0})
	h.Write([]byte(file))
	h.Write([]byte{0})
	h.Write([]byte(target))
	return hex.EncodeToString(h.Sum(nil))
}

// filter splits findings into the ones the snapshot exempts and the fresh
// ones. It also returns snapshot entries that no longer match any finding:
// the debt is repaid, and the entry should be removed by hand (entries only
// shrink).
func (b *DesktopBaseline) filter(findings []Finding) (kept []Finding, suppressed int, stale []desktopBaselineEntry) {
	for _, f := range findings {
		if _, ok := b.Violations[desktopFingerprint(f.Rule, f.File, f.Target)]; ok {
			suppressed++
			continue
		}
		kept = append(kept, f)
	}
	for _, fp := range sortedKeys(b.Violations) {
		live := false
		for _, f := range findings {
			if fp == desktopFingerprint(f.Rule, f.File, f.Target) {
				live = true
				break
			}
		}
		if !live {
			stale = append(stale, b.Violations[fp])
		}
	}
	return kept, suppressed, stale
}

// procenumBaselineEntry is one grandfathered process-enumeration redline hit
// (tl2278). Same shrink-only discipline as the desktop snapshot, plus owner
// and reason so every surviving entry answers "why is this allowed".
type procenumBaselineEntry struct {
	Rule   string `json:"rule"`
	File   string `json:"file"`
	Target string `json:"target"`
	Owner  string `json:"owner"`
	Reason string `json:"reason"`
}

// ProcenumBaseline carries the shrink-only exemption snapshot for the
// periodic process-enumeration rules. No -update channel: entries are
// hand-edited after review and removed when the debt is repaid. The
// fingerprint is the same sha256(rule\0file\0target) as the desktop and
// architecture baselines, so one formula governs all exemption files.
type ProcenumBaseline struct {
	Violations map[string]procenumBaselineEntry `json:"violations"`
}

func loadProcenumBaseline(path string) (*ProcenumBaseline, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		// No snapshot yet: nothing is exempted, which is the safe direction.
		return &ProcenumBaseline{Violations: map[string]procenumBaselineEntry{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var b ProcenumBaseline
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if b.Violations == nil {
		b.Violations = map[string]procenumBaselineEntry{}
	}
	return &b, nil
}

// filter splits findings into the ones the snapshot exempts and the fresh
// ones; stale entries (fingerprints matching nothing live) must be removed by
// hand — a whitelist pointing at code that no longer exists is a lie.
func (b *ProcenumBaseline) filter(findings []Finding) (kept []Finding, suppressed int, stale []procenumBaselineEntry) {
	for _, f := range findings {
		if _, ok := b.Violations[desktopFingerprint(f.Rule, f.File, f.Target)]; ok {
			suppressed++
			continue
		}
		kept = append(kept, f)
	}
	for _, fp := range sortedKeys(b.Violations) {
		live := false
		for _, f := range findings {
			if fp == desktopFingerprint(f.Rule, f.File, f.Target) {
				live = true
				break
			}
		}
		if !live {
			stale = append(stale, b.Violations[fp])
		}
	}
	return kept, suppressed, stale
}

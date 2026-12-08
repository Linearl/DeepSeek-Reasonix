// Package beaconusage implements the tl2122 three anonymous usage signals
// riding the existing fork beacon counters channel (zero new channel):
//
//   - panel_open:           closed allowlist of panel / settings pane IDs + event timestamp
//   - dock_tab:             closed allowlist of the 8 right-dock tab IDs + switch count
//   - lab_nondefault_group: closed allowlist of the 7 active lab groups + non-default count
//
// Privacy contract (tl1979 / tl2122): zero user content, zero file paths, zero
// free-form strings — only closed-allowlist identifiers and bounded positive counts.
package beaconusage

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	SignalPanelOpen          = "panel_open"
	SignalDockTab            = "dock_tab"
	SignalLabNonDefaultGroup = "lab_nondefault_group"

	DefaultPanelOpenDedupWindow = 1 * time.Second
	DefaultDockTabDedupWindow   = 200 * time.Millisecond
)

// SafeTokenPattern mirrors the NAS beacon receiver SAFE validation: ASCII
// lowercase alphanumerics, underscore, and hyphen only (no slashes, spaces,
// colons, or path characters).
var SafeTokenPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// AllowedPanelIDs is the closed set of panel_open buckets: permanent panels,
// overlay panels, and all 22 SettingsPanel panes. Anything outside this map is
// dropped before touching disk or the wire.
var AllowedPanelIDs = map[string]struct{}{
	"workspace":             {},
	"tasklist":              {},
	"history":               {},
	"collab_hub":            {},
	"collab_inbox":          {},
	"collab_chat":           {},
	"terminal":              {},
	"heartbeat":             {},
	"trash":                 {},
	"workflow":              {},
	"session_wall":          {},
	"resource":              {},
	"feedback":              {},
	"session_monitor":       {},
	"command_palette":       {},
	"shortcuts":             {},
	"settings_general":      {},
	"settings_models":       {},
	"settings_model_stats":  {},
	"settings_providers":    {},
	"settings_bots":         {},
	"settings_mcp":          {},
	"settings_remote":       {},
	"settings_localserver":  {},
	"settings_skills":       {},
	"settings_subagents":    {},
	"settings_plugins":      {},
	"settings_experimental": {},
	"settings_memory":       {},
	"settings_hooks":        {},
	"settings_diagnostics":  {},
	"settings_shortcuts":    {},
	"settings_permissions":  {},
	"settings_sandbox":      {},
	"settings_network":      {},
	"settings_appearance":   {},
	"settings_storage":      {},
	"settings_updates":      {},
}

// AllowedDockTabIDs is the closed set of the 8 right-dock tabs (dockTabs.ts).
var AllowedDockTabIDs = map[string]struct{}{
	"context":    {},
	"files":      {},
	"changed":    {},
	"remote":     {},
	"todos":      {},
	"artifacts":  {},
	"references": {},
	"subagents":  {},
}

// AllowedLabGroupIDs is the closed set of the 7 active lab groups
// (lab-layout.yaml / labLayoutDefault.ts).
var AllowedLabGroupIDs = map[string]struct{}{
	"automation":    {},
	"efficiency":    {},
	"ui":            {},
	"observability": {},
	"dev-debug":     {},
	"storage":       {},
	"infra":         {},
}

// CounterEntry is a single content-free (signal, bucket, count) item matching
// the existing beaconCountersPayload wire shape.
type CounterEntry struct {
	Signal string
	Bucket string
	Count  int
}

// ValidateFrontendEvent enforces the closed allowlist for events originating
// from the frontend Wails binding. Only panel_open and dock_tab are accepted
// from the UI; lab_nondefault_group is Go-config authoritative only.
func ValidateFrontendEvent(signal, bucket string) (string, string, bool) {
	sig := strings.TrimSpace(signal)
	bkt := strings.TrimSpace(bucket)
	if !SafeTokenPattern.MatchString(sig) || !SafeTokenPattern.MatchString(bkt) {
		return "", "", false
	}
	switch sig {
	case SignalPanelOpen:
		if _, ok := AllowedPanelIDs[bkt]; !ok {
			return "", "", false
		}
		return sig, bkt, true
	case SignalDockTab:
		if _, ok := AllowedDockTabIDs[bkt]; !ok {
			return "", "", false
		}
		return sig, bkt, true
	default:
		return "", "", false
	}
}

// ValidateUsageCounter validates any of the three tl2122 signals against its
// closed allowlist and verifies zero paths / free-text content can ever reach
// the wire.
func ValidateUsageCounter(signal, bucket string, count int) error {
	if count <= 0 {
		return fmt.Errorf("non-positive count %d for %s/%s", count, signal, bucket)
	}
	if !SafeTokenPattern.MatchString(signal) {
		return fmt.Errorf("signal %q fails SAFE token pattern", signal)
	}
	if !SafeTokenPattern.MatchString(bucket) {
		return fmt.Errorf("bucket %q fails SAFE token pattern", bucket)
	}
	switch signal {
	case SignalPanelOpen:
		if _, ok := AllowedPanelIDs[bucket]; !ok {
			return fmt.Errorf("panel_open bucket %q outside closed allowlist", bucket)
		}
	case SignalDockTab:
		if _, ok := AllowedDockTabIDs[bucket]; !ok {
			return fmt.Errorf("dock_tab bucket %q outside closed allowlist", bucket)
		}
	case SignalLabNonDefaultGroup:
		if _, ok := AllowedLabGroupIDs[bucket]; !ok {
			return fmt.Errorf("lab_nondefault_group bucket %q outside closed allowlist", bucket)
		}
	default:
		return fmt.Errorf("unknown tl2122 usage signal %q", signal)
	}
	return nil
}

// ValidatePayloadPrivacy enforces the zero-content / zero-path invariant over
// a batch of tl2122 usage counters.
func ValidatePayloadPrivacy(entries []CounterEntry) error {
	for _, e := range entries {
		if err := ValidateUsageCounter(e.Signal, e.Bucket, e.Count); err != nil {
			return err
		}
	}
	return nil
}

// SortedAllowedBuckets returns the sorted allowlist for deterministic tests.
func SortedAllowedBuckets(signal string) []string {
	var src map[string]struct{}
	switch signal {
	case SignalPanelOpen:
		src = AllowedPanelIDs
	case SignalDockTab:
		src = AllowedDockTabIDs
	case SignalLabNonDefaultGroup:
		src = AllowedLabGroupIDs
	default:
		return nil
	}
	out := make([]string, 0, len(src))
	for k := range src {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type panelOpenStamp struct {
	at       time.Time
	tsUnixMs int64
}

type dockTabStamp struct {
	bucket   string
	at       time.Time
	tsUnixMs int64
}

// DedupTracker guards frontend-originated panel_open and dock_tab events
// against duplicate reporting (StrictMode double-effect, rapid bounce, or
// identical timestamp replays) while preserving the last open timestamp per
// panel ID.
type DedupTracker struct {
	mu              sync.Mutex
	now             func() time.Time
	panelOpenWindow time.Duration
	dockTabWindow   time.Duration
	lastPanelOpen   map[string]panelOpenStamp
	lastDockTab     dockTabStamp
	hasLastDockTab  bool
}

// NewDedupTracker returns a tracker with the production dedup windows.
func NewDedupTracker(now func() time.Time) *DedupTracker {
	if now == nil {
		now = time.Now
	}
	return &DedupTracker{
		now:             now,
		panelOpenWindow: DefaultPanelOpenDedupWindow,
		dockTabWindow:   DefaultDockTabDedupWindow,
		lastPanelOpen:   map[string]panelOpenStamp{},
	}
}

// Reset clears in-memory dedup state (used in isolated tests).
func (d *DedupTracker) Reset() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastPanelOpen = map[string]panelOpenStamp{}
	d.lastDockTab = dockTabStamp{}
	d.hasLastDockTab = false
}

// Accept validates (signal, bucket), normalizes the event timestamp, and
// suppresses duplicate emissions within the dedup window or with identical
// caller timestamps.
func (d *DedupTracker) Accept(signal, bucket string, tsUnixMs int64) (normSignal, normBucket string, eventAt time.Time, accepted bool) {
	sig, bkt, ok := ValidateFrontendEvent(signal, bucket)
	if !ok {
		return "", "", time.Time{}, false
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	now := d.now().UTC()
	at := now
	if tsUnixMs > 0 {
		candidate := time.UnixMilli(tsUnixMs).UTC()
		// Guard against bogus future/ancient clocks while keeping caller's
		// timestamp intact for normal live events and deterministic tests.
		if delta := candidate.Sub(now); delta >= -24*time.Hour && delta <= 5*time.Minute {
			at = candidate
		}
	}

	switch sig {
	case SignalPanelOpen:
		if prev, exists := d.lastPanelOpen[bkt]; exists {
			if tsUnixMs > 0 && prev.tsUnixMs == tsUnixMs {
				return "", "", time.Time{}, false
			}
			if at.Sub(prev.at) < d.panelOpenWindow && at.Sub(prev.at) >= 0 {
				return "", "", time.Time{}, false
			}
		}
		d.lastPanelOpen[bkt] = panelOpenStamp{at: at, tsUnixMs: tsUnixMs}
		return sig, bkt, at, true

	case SignalDockTab:
		if d.hasLastDockTab && d.lastDockTab.bucket == bkt {
			if tsUnixMs > 0 && d.lastDockTab.tsUnixMs == tsUnixMs {
				return "", "", time.Time{}, false
			}
			if at.Sub(d.lastDockTab.at) < d.dockTabWindow && at.Sub(d.lastDockTab.at) >= 0 {
				return "", "", time.Time{}, false
			}
		}
		d.lastDockTab = dockTabStamp{bucket: bkt, at: at, tsUnixMs: tsUnixMs}
		d.hasLastDockTab = true
		return sig, bkt, at, true
	}

	return "", "", time.Time{}, false
}

// LastPanelOpenTimestamp returns the most recent accepted open timestamp for a
// panel ID.
func (d *DedupTracker) LastPanelOpenTimestamp(panelID string) (time.Time, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	st, ok := d.lastPanelOpen[panelID]
	if !ok {
		return time.Time{}, false
	}
	return st.at, true
}

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	mathrand "math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"reasonix/desktop/internal/desktop/beaconusage"
	"reasonix/desktop/internal/desktop/devnotify"
	"reasonix/internal/config"
	"reasonix/internal/filelock"
	"reasonix/internal/fileutil"
	"reasonix/internal/telemetry"
)

// telemetry_app.go is the fork's own anonymous install beacon (tl1998, plan
// 「遥测与NAS-serve统一入口方案」rev3 §四): after startup settles it POSTs up to
// three content-free payloads to the fork's beacon endpoint —
//
//	boot     once per launch,
//	daily    once per calendar day (claim file written only on success),
//	counters bounded (signal, bucket) counts accumulated since the last drain.
//
// Every payload carries exactly the §四 fields (tl2064 extended the set by
// one): a random install id, the version, platform (os/arch), surface, the
// theme-mode bucket (workbench|classic|unknown — the desktop layout
// preference, the fork's own naming for the mode the receiver groups usage
// on), and a timestamp — never conversation, keys, paths, or host identity.
// The send side is fail-closed: release-build format, CI, DO_NOT_TRACK,
// REASONIX_TELEMETRY, or the settings switch ([desktop].beacon_telemetry,
// default on — user decision A) each silence every payload on its own. This
// channel is unrelated to the retired upstream telemetry/metrics surfaces
// (tl1665): those getters stay hard-wired false.
//
// Sends ride the jitter window (0..beaconJitterMax, uniform) so a single
// endpoint sees launches spread out instead of a boot-time spike; the gate is
// re-checked after the wait because the user may flip the switch mid-window.
// Every send is a single attempt with a 2s timeout, fully asynchronous, and
// silently dropped on failure — no retries, no flush-on-exit, no startup
// blocking.

// beaconEndpoint is the production receiver (the fork's own domain). Tests
// swap the var; manual beacon QA can override it per-process with
// REASONIX_TELEMETRY_ENDPOINT (documented for local mock servers only).
var beaconEndpoint = "https://reasonix.iepose.cn/t/beacon"

// beaconAPIKey is the receiver's shared verification key, sent as
// X-Beacon-Key on every POST. It is a public gate value, not a secret — it
// distinguishes legit beacon traffic from scanner noise, the same role the
// endpoint URL plays, so it ships as a default constant that release builds
// may override via ldflags (-X main.beaconKey=...) without touching config
// files (tl1998 r2 + tl2018 双实现撞车并集：key 形态以 tl2018 常量拆分为准).
const beaconKeyHeader = "X-Beacon-Key"
const beaconKey = "rk_75b9bc951c754a2a"

// beaconJitterMax is the uniform delay ceiling applied before the first send
// of a launch (coordinator ruling 2026-12-04: launches spread over one hour
// so the beacon endpoint never sees a boot-time spike). Tests inject 0 (or a
// tiny value) to fire immediately.
var beaconJitterMax = time.Hour

// beaconJitter draws the launch delay uniformly from [0, max). A var so tests
// can pin the distribution.
var beaconJitter = func(max time.Duration) time.Duration {
	if max <= 0 {
		return 0
	}
	return time.Duration(mathrand.Int64N(int64(max)))
}

const beaconPostTimeout = 2 * time.Second

const beaconCountersFile = "beacon-counters.json"
const beaconDailyClaimFile = "beacon-daily-claim"
const beaconLabGroupsClaimFile = "beacon-lab-groups-claim"

// Bounded by design: the counters state can never grow past these ceilings —
// extra signals/buckets are dropped and each count is capped, so a runaway
// caller can only ever waste counts, not memory or bandwidth.
// tl2122 raised the per-signal bucket ceiling from 16 to 64 so the closed
// panel_open allowlist (38 panel + settings pane IDs) fits without truncation
// while staying strictly bounded.
const beaconMaxSignals = 32
const beaconMaxBucketsPerSignal = 64
const beaconMaxCount = 1_000_000

// beaconUsageTracker deduplicates rapid/repeated frontend panel_open and
// dock_tab signals (tl2122) and remembers each panel's last accepted open
// timestamp. Package var so tests can inject a deterministic clock or reset.
var beaconUsageTracker = beaconusage.NewDedupTracker(nil)

// installIDPattern accepts the v4 UUID the beacon generates plus the legacy
// 32-hex identity the pre-tl1998 ping wrote, so existing installs keep their
// stable id across the channel switch.
var installIDPattern = regexp.MustCompile(`^([0-9a-f]{32}|[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12})$`)

var installIDRandRead = rand.Read

// beaconPublicIPResolver caches the client's self-reported public IP at low
// frequency (tl2116). Tests inject a mock resolver or nil to exercise degrade.
var beaconPublicIPResolver = devnotify.NewPublicIPResolver(nil, nil, 0)

// beaconEnvelope is the §四 field set shared by all three payloads. The JSON
// names are the plan's snake_case names verbatim (the receiver validates
// against them). Theme is the tl2064 addition: the theme-mode bucket the
// receiver groups workbench/classic usage share on. PublicIP is the tl2116
// addition: client self-reported public IP (omitted on lookup failure).
type beaconEnvelope struct {
	Event     string `json:"event"`
	InstallID string `json:"install_id"`
	Version   string `json:"version"`
	Platform  string `json:"platform"`
	Surface   string `json:"surface"`
	Theme     string `json:"theme"`
	TS        string `json:"ts"`
	PublicIP  string `json:"public_ip,omitempty"`
}

// beaconCounter is one bounded count: what kind of thing happened, in which
// coarse bucket, how often. Never content.
type beaconCounter struct {
	Signal string `json:"signal"`
	Bucket string `json:"bucket"`
	Count  int    `json:"count"`
}

// beaconCountersPayload is the counters variant: the §四 envelope plus the
// counts.
type beaconCountersPayload struct {
	beaconEnvelope
	Counters []beaconCounter `json:"counters"`
}

// beaconCountersState mirrors the on-disk shape: signal → bucket → count.
type beaconCountersState map[string]map[string]int

var beaconStateMu sync.Mutex

// installID returns the stable anonymous install id, creating a random UUID v4
// identity on first use. The id is random and carries no machine or user
// information; the file lock keeps concurrent first boots on one identity.
func installID() (string, error) {
	path := filepath.Join(config.MemoryUserDir(), "install-id")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	release, err := filelock.Acquire(ctx, path+".lock")
	if err != nil {
		return "", err
	}
	defer release()

	if b, err := readFileUTF8(path); err == nil {
		if id := string(bytes.TrimSpace(b)); installIDPattern.MatchString(id) {
			return id, nil
		}
	}
	raw := make([]byte, 16)
	if _, err := installIDRandRead(raw); err != nil {
		return "", err
	}
	// UUID v4 layout: version nibble in byte 6, variant bits in byte 8.
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	hexed := hex.EncodeToString(raw)
	id := fmt.Sprintf("%s-%s-%s-%s-%s", hexed[0:8], hexed[8:12], hexed[12:16], hexed[16:20], hexed[20:32])
	if err := fileutil.AtomicWriteFile(path, []byte(id+"\n"), 0o644); err != nil {
		return "", err
	}
	return id, nil
}

// beaconPlatform returns the os/arch identity in the receiver's dash form
// ("windows-amd64" — the only shape the SAFE validation accepts; the slash
// form comes back 422, verified live 2026-12-04, see deliverBeacons). Shared
// by the beacon envelope and the tl2421 devnotify fetch identity so the two
// channels can never drift apart. Content-free.
func beaconPlatform() string {
	return runtime.GOOS + "-" + runtime.GOARCH
}

// beaconReleaseBuild reports whether this binary looks like a published
// release. The un-injected dev default, anything outside the release version
// format, dev-marked versions (0.0.0-dev, …-dev.5), and the zero-core dev
// convention never report.
func beaconReleaseBuild() bool {
	v := strings.TrimSpace(version)
	if v == "" || v == "dev" {
		return false
	}
	if !telemetry.IsReleaseVersion(v) {
		return false
	}
	lower := strings.ToLower(v)
	if strings.Contains(lower, "dev") {
		return false
	}
	if strings.HasPrefix(lower, "v0.0.0") || strings.HasPrefix(lower, "0.0.0") {
		return false
	}
	return true
}

// beaconReportingAllowed is the single fail-closed gate: any opt-out channel
// hit silences every payload. Checked once when the send is scheduled and
// again after the jitter wait, because the user can flip any of these
// mid-window. The reason string names the channel that blocked the send so
// the caller can log it (tl1998 r2: every rejection must be attributable in
// desktop.log) — empty when allowed.
func beaconReportingAllowed(cfg *config.Config) (bool, string) {
	if cfg == nil || !cfg.DesktopBeaconTelemetry() {
		return false, "settings switch off ([desktop].beacon_telemetry)"
	}
	if !beaconReleaseBuild() {
		return false, "development build (version " + strings.TrimSpace(version) + ")"
	}
	if telemetry.InCI() {
		return false, "CI environment detected"
	}
	if telemetry.EnvOptOut() {
		return false, "environment opt-out (DO_NOT_TRACK / REASONIX_TELEMETRY)"
	}
	return true, ""
}

// beaconTarget resolves the receiver: the production endpoint unless the
// process carries an explicit override (manual beacon QA against a local
// mock).
func beaconTarget() string {
	if v := strings.TrimSpace(os.Getenv("REASONIX_TELEMETRY_ENDPOINT")); v != "" {
		return v
	}
	return beaconEndpoint
}

// beaconChannelBucket collapses the build line into the bounded bucket set.
func beaconChannelBucket() string {
	switch strings.ToLower(strings.TrimSpace(channel)) {
	case "preview", "canary":
		return "preview"
	case "stable":
		return "stable"
	default:
		return "unknown"
	}
}

// beaconThemeValue collapses the desktop layout preference into the bounded
// theme-mode set the receiver groups on (tl2064: workbench vs classic usage
// share, the fork's "主题模式"). The config getter already normalizes every
// hand-edited or unknown raw value, so workbench and classic are the only
// live outputs; unknown covers the no-config path so the field can never go
// out empty, and a defensive default arm keeps a future getter change from
// inventing a value the server has never heard of.
func beaconThemeValue(cfg *config.Config) string {
	if cfg == nil {
		return "unknown"
	}
	switch style := cfg.DesktopLayoutStyle(); style {
	case "classic", "workbench":
		return style
	default:
		return "unknown"
	}
}

// postBeacon sends one JSON payload: a single attempt, 2s timeout. The result
// lands in desktop.log at INFO (accepted) or WARN (failed, with the transport
// detail and the event name for attribution) — tl1998 r2 made this mandatory:
// a silent send path left a shipped build reporting nothing with no local
// trace of why. The request carries the receiver's X-Beacon-Key verification
// header; without it nginx rejects with 401 bad key before the payload is
// even parsed.
func postBeacon(ctx context.Context, event string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		slog.Warn("desktop: beacon send failed", "event", event, "reason", "payload marshal", "err", err)
		return err
	}
	c, err := httpClient()
	if err != nil {
		slog.Warn("desktop: beacon send failed", "event", event, "reason", "http client", "err", err)
		return err
	}
	sendCtx, cancel := context.WithTimeout(ctx, beaconPostTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(sendCtx, http.MethodPost, beaconTarget(), bytes.NewReader(body))
	if err != nil {
		slog.Warn("desktop: beacon send failed", "event", event, "reason", "request build", "err", err)
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(beaconKeyHeader, beaconKey)
	resp, err := c.Do(req)
	if err != nil {
		slog.Warn("desktop: beacon send failed", "event", event, "reason", "transport (timeout/unreachable)", "err", err)
		return err
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		err := fmt.Errorf("beacon endpoint status %d", resp.StatusCode)
		slog.Warn("desktop: beacon send rejected", "event", event, "status", resp.StatusCode)
		return err
	}
	slog.Info("desktop: beacon send accepted", "event", event, "status", resp.StatusCode)
	return nil
}

// beaconStatePath returns the counters state file inside the user dir.
func beaconStatePath() string {
	return filepath.Join(config.MemoryUserDir(), beaconCountersFile)
}

// recordBeaconCounter adds one bounded count and persists it immediately, so
// counts survive crashes and short sessions. Unknown signals beyond the
// ceiling are dropped; the mutex serializes read-modify-write.
func recordBeaconCounter(signal, bucket string, n int) {
	if n <= 0 {
		return
	}
	beaconStateMu.Lock()
	defer beaconStateMu.Unlock()
	state := readBeaconCountersState(beaconStatePath())
	addBeaconCount(state, signal, bucket, n)
	writeBeaconCountersState(beaconStatePath(), state)
}

// drainBeaconCounters atomically claims the accumulated counts: the state file
// is renamed away and parsed, so a crashed send cannot double-report. The
// claim file itself leaves no residue; the caller folds counts back into a
// fresh state file on failure.
func drainBeaconCounters() beaconCountersState {
	beaconStateMu.Lock()
	defer beaconStateMu.Unlock()
	path := beaconStatePath()
	temp := path + ".sending"
	if os.Rename(path, temp) != nil {
		return nil // nothing pending
	}
	defer os.Remove(temp)
	return readBeaconCountersState(temp)
}

// foldBackBeaconCounters merges a failed drain's counts back into the state
// file so the next launch retries them.
func foldBackBeaconCounters(drained beaconCountersState) {
	if len(drained) == 0 {
		return
	}
	beaconStateMu.Lock()
	defer beaconStateMu.Unlock()
	path := beaconStatePath()
	state := readBeaconCountersState(path)
	for signal, buckets := range drained {
		for bucket, count := range buckets {
			addBeaconCount(state, signal, bucket, count)
		}
	}
	writeBeaconCountersState(path, state)
}

// addBeaconCount mutates state with the ceilings applied.
func addBeaconCount(state beaconCountersState, signal, bucket string, n int) {
	if n <= 0 {
		return
	}
	if _, ok := state[signal]; !ok && len(state) >= beaconMaxSignals {
		return
	}
	if state[signal] == nil {
		state[signal] = map[string]int{}
	}
	if _, ok := state[signal][bucket]; !ok && len(state[signal]) >= beaconMaxBucketsPerSignal {
		return
	}
	next := state[signal][bucket] + n
	if next > beaconMaxCount {
		next = beaconMaxCount
	}
	state[signal][bucket] = next
}

// readBeaconCountersState parses the state file; any corruption yields an
// empty state (the beacon never blocks on its own bookkeeping).
func readBeaconCountersState(path string) beaconCountersState {
	state := beaconCountersState{}
	b, err := readFileUTF8(path)
	if err != nil {
		return state
	}
	if err := json.Unmarshal(b, &state); err != nil {
		return beaconCountersState{}
	}
	return state
}

// writeBeaconCountersState persists the state atomically.
func writeBeaconCountersState(path string, state beaconCountersState) {
	body, err := json.Marshal(state)
	if err != nil {
		return
	}
	_ = fileutil.AtomicWriteFile(path, body, 0o644)
}

// beaconDailyClaimDate returns the day string the claim file recorded, or ""
// when no successful send has been claimed yet.
func beaconDailyClaimDate() string {
	claimPath := filepath.Join(config.MemoryUserDir(), beaconDailyClaimFile)
	b, err := readFileUTF8(claimPath)
	if err != nil {
		return ""
	}
	return string(bytes.TrimSpace(b))
}

// writeBeaconDailyClaim records the day of a successful daily send.
func writeBeaconDailyClaim(day string) {
	claimPath := filepath.Join(config.MemoryUserDir(), beaconDailyClaimFile)
	if err := os.MkdirAll(filepath.Dir(claimPath), 0o755); err != nil {
		return
	}
	_ = fileutil.AtomicWriteFile(claimPath, []byte(day+"\n"), 0o644)
}

// beaconLabGroupsClaimDate returns the day string for which lab_nondefault_group
// was successfully shipped, or "" when not yet claimed (tl2122 daily dedup).
func beaconLabGroupsClaimDate() string {
	claimPath := filepath.Join(config.MemoryUserDir(), beaconLabGroupsClaimFile)
	b, err := readFileUTF8(claimPath)
	if err != nil {
		return ""
	}
	return string(bytes.TrimSpace(b))
}

// writeBeaconLabGroupsClaim records the day of a successful lab_nondefault_group
// snapshot delivery so repeated launches on the same day never double-report.
func writeBeaconLabGroupsClaim(day string) {
	claimPath := filepath.Join(config.MemoryUserDir(), beaconLabGroupsClaimFile)
	if err := os.MkdirAll(filepath.Dir(claimPath), 0o755); err != nil {
		return
	}
	_ = fileutil.AtomicWriteFile(claimPath, []byte(day+"\n"), 0o644)
}

// beaconUsageEnabled reports whether the tl2122 three anonymous usage signals
// (panel_open, dock_tab, lab_nondefault_group) are permitted. Fail-closed:
// requires the default-off [desktop].experimental_beacon_usage_signals switch,
// the master [desktop].beacon_telemetry switch, and zero env opt-outs.
func beaconUsageEnabled(cfg *config.Config) bool {
	if cfg == nil || !cfg.DesktopBeaconUsageSignals() || !cfg.DesktopBeaconTelemetry() {
		return false
	}
	if telemetry.InCI() || telemetry.EnvOptOut() {
		return false
	}
	return true
}

func isBeaconUsageSignal(signal string) bool {
	return signal == beaconusage.SignalPanelOpen ||
		signal == beaconusage.SignalDockTab ||
		signal == beaconusage.SignalLabNonDefaultGroup
}

// recordBeaconUsageEvent validates, deduplicates, and records one tl2122
// frontend usage event (panel_open or dock_tab) into the existing beacon
// counters state file. Returns true iff an increment was persisted.
func recordBeaconUsageEvent(signal, bucket string, tsUnixMs int64) bool {
	cfg, err := config.Load()
	if err != nil || !beaconUsageEnabled(cfg) {
		return false
	}
	normSig, normBucket, _, ok := beaconUsageTracker.Accept(signal, bucket, tsUnixMs)
	if !ok {
		return false
	}
	recordBeaconCounter(normSig, normBucket, 1)
	return true
}

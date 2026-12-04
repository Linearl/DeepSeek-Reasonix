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
// Every payload carries exactly the §四 fields: a random install id, the
// version, platform (os/arch), surface, and a timestamp — never conversation,
// keys, paths, or host identity. The send side is fail-closed: release-build
// format, CI, DO_NOT_TRACK, REASONIX_TELEMETRY, or the settings switch
// ([desktop].beacon_telemetry, default on — user decision A) each silence
// every payload on its own. This channel is unrelated to the retired upstream
// telemetry/metrics surfaces (tl1665): those getters stay hard-wired false.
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

// beaconKeyHeader / beaconKey are the receiver's application-layer gate
// (tl1997 deployment: the public endpoint has no auth front, so beacon.py
// rejects every POST whose header is missing or wrong with 401 "bad key").
// tl2018 lesson: the key never made it from the NAS-side contract back into
// the client task, so every v1.38.3 beacon POST was 401-rejected and silently
// dropped (send-side errors are logged, never retried). The value rides the
// binary like the endpoint — it is an anti-abuse gate for a content-free
// counter, not a secret (published binaries are extractable by design).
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

// Bounded by design: the counters state can never grow past these ceilings —
// extra signals/buckets are dropped and each count is capped, so a runaway
// caller can only ever waste counts, not memory or bandwidth.
const beaconMaxSignals = 32
const beaconMaxBucketsPerSignal = 16
const beaconMaxCount = 1_000_000

// installIDPattern accepts the v4 UUID the beacon generates plus the legacy
// 32-hex identity the pre-tl1998 ping wrote, so existing installs keep their
// stable id across the channel switch.
var installIDPattern = regexp.MustCompile(`^([0-9a-f]{32}|[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12})$`)

var installIDRandRead = rand.Read

// beaconEnvelope is the §四 field set shared by all three payloads. The JSON
// names are the plan's snake_case names verbatim (the receiver validates
// against them).
type beaconEnvelope struct {
	Event     string `json:"event"`
	InstallID string `json:"install_id"`
	Version   string `json:"version"`
	Platform  string `json:"platform"`
	Surface   string `json:"surface"`
	TS        string `json:"ts"`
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
// mid-window.
func beaconReportingAllowed(cfg *config.Config) bool {
	if cfg == nil || !cfg.DesktopBeaconTelemetry() {
		return false
	}
	if !beaconReleaseBuild() {
		return false
	}
	if telemetry.InCI() {
		return false
	}
	if telemetry.EnvOptOut() {
		return false
	}
	return true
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

// sendBeacons is the startup entry: schedule one beacon round after the
// jitter window. It never blocks startup and never writes on the way out —
// if the process exits during the wait the round is silently dropped and the
// next launch reschedules it (the daily claim only records successes, so the
// day's daily ping still goes out on that later launch).
func (a *App) sendBeacons() {
	cfg, err := config.Load()
	if err != nil || !beaconReportingAllowed(cfg) {
		return
	}
	delay := beaconJitter(beaconJitterMax)
	if delay > 0 {
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-a.bootContext().Done():
			timer.Stop()
			return
		}
		// Fail-closed re-check: the switch or the environment may have changed
		// during the wait.
		cfg, err = config.Load()
		if err != nil || !beaconReportingAllowed(cfg) {
			return
		}
	}
	a.deliverBeacons()
}

// deliverBeacons performs the actual boot/daily/counters round. Split from
// sendBeacons so tests can exercise the payload path without the wait.
//
// The counters drain claims whatever earlier rounds accumulated and ships it;
// this round's own increments (boot_channel, beacon_daily) are recorded after
// the drain, so they ride the NEXT round's counters payload — a launch never
// mixes its own fresh counts into the flush it triggers.
func (a *App) deliverBeacons() {
	id, err := installID()
	if err != nil {
		slog.Info("desktop: beacon round skipped", "stage", "install_id", "err", err)
		return
	}
	// Counters first: claim the accumulated counts so a crashed send cannot
	// double-report, then ship them at the end (after the fold-back decision).
	drained := drainBeaconCounters()

	envelope := beaconEnvelope{
		Event:     "boot",
		InstallID: id,
		Version:   version,
		// tl2018 second contract fix: the receiver's SAFE validation accepts the
		// dash form only ("windows-amd64" — the shape in the tl1997 deployment
		// report's T4 example; the slash form POSTs fine otherwise and comes
		// back 422, verified live 2026-12-04). Platform stays content-free.
		Platform: runtime.GOOS + "-" + runtime.GOARCH,
		Surface:  "desktop",
		TS:       time.Now().UTC().Format(time.RFC3339),
	}
	_ = postBeacon(a.bootContext(), envelope)

	// Daily ping: at most one successful send per calendar day. The claim is
	// written only after the POST succeeded, so a failed or missed attempt
	// (shutdown during the jitter wait) retries on the next launch.
	day := time.Now().Format("2006-01-02")
	if beaconDailyClaimDate() == day {
		recordBeaconCounter("beacon_daily", "claim_hit", 1)
	} else {
		daily := envelope
		daily.Event = "daily"
		if err := postBeacon(a.bootContext(), daily); err == nil {
			writeBeaconDailyClaim(day)
			recordBeaconCounter("beacon_daily", "sent", 1)
		}
	}
	// Example signal (tl1998 phase 1 ships the framework plus two
	// self-observation signals; the list grows on demand). Recorded after the
	// drain, riding the next round.
	recordBeaconCounter("boot_channel", beaconChannelBucket(), 1)

	if len(drained) == 0 {
		return
	}
	counters := make([]beaconCounter, 0, len(drained)*2)
	for signal, buckets := range drained {
		for bucket, count := range buckets {
			counters = append(counters, beaconCounter{Signal: signal, Bucket: bucket, Count: count})
		}
	}
	payload := beaconCountersPayload{beaconEnvelope: envelope, Counters: counters}
	payload.Event = "counters"
	if err := postBeacon(a.bootContext(), payload); err != nil {
		foldBackBeaconCounters(drained)
	}
}

// postBeacon sends one JSON payload: a single attempt, 2s timeout. Failures
// are logged (Info = transport-level skip, e.g. offline; Warn = the endpoint
// explicitly rejected the payload, e.g. the 401 that silently swallowed every
// v1.38.3 report until tl2018) and returned — callers never retry.
func postBeacon(ctx context.Context, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		slog.Info("desktop: beacon send skipped", "stage", "marshal", "err", err)
		return err
	}
	c, err := httpClient()
	if err != nil {
		slog.Info("desktop: beacon send skipped", "stage", "http_client", "err", err)
		return err
	}
	sendCtx, cancel := context.WithTimeout(ctx, beaconPostTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(sendCtx, http.MethodPost, beaconTarget(), bytes.NewReader(body))
	if err != nil {
		slog.Info("desktop: beacon send skipped", "stage", "new_request", "err", err)
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(beaconKeyHeader, beaconKey)
	resp, err := c.Do(req)
	if err != nil {
		slog.Info("desktop: beacon send skipped", "stage", "transport", "err", err)
		return err
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		err := fmt.Errorf("beacon endpoint status %d", resp.StatusCode)
		slog.Warn("desktop: beacon send rejected", "status", resp.StatusCode, "err", err)
		return err
	}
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

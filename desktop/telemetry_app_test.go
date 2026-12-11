package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"reasonix/internal/config"
)

// beaconTestServer captures every POST to /t/beacon with its decoded JSON body.
// The handler enforces the production key gate (tl1997: missing or wrong
// X-Beacon-Key = 401 "bad key"), so every test in this family doubles as the
// tl2018 regression net — a client that stops sending the key goes red here.
type beaconTestServer struct {
	srv      *httptest.Server
	mu       sync.Mutex
	bodies   []map[string]any
	methods  []string
	rejected int
	failing  atomic.Bool
}

func newBeaconTestServer(t *testing.T) *beaconTestServer {
	t.Helper()
	ts := &beaconTestServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/t/beacon", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		payload := map[string]any{}
		_ = json.Unmarshal(body, &payload)
		ts.mu.Lock()
		ts.methods = append(ts.methods, r.Method)
		if r.Header.Get(beaconKeyHeader) != beaconKey {
			ts.rejected++
			ts.mu.Unlock()
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if ts.failing.Load() {
			ts.mu.Unlock()
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		ts.bodies = append(ts.bodies, payload)
		ts.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	})
	ts.srv = httptest.NewServer(mux)
	t.Cleanup(ts.srv.Close)
	return ts
}

func (ts *beaconTestServer) rejections() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.rejected
}

func (ts *beaconTestServer) count() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return len(ts.bodies)
}

func (ts *beaconTestServer) attempts() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return len(ts.methods)
}

func (ts *beaconTestServer) payload(index int) map[string]any {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if index >= len(ts.bodies) {
		return nil
	}
	return ts.bodies[index]
}

// armBeaconTest points the beacon at the mock server with zero jitter and a
// release-shaped version, and isolates the user dirs. Every opt-out channel
// starts clear so individual tests only arm the channel they assert.
func armBeaconTest(t *testing.T) *beaconTestServer {
	t.Helper()
	isolateDesktopUserDirs(t)
	t.Setenv("REASONIX_TELEMETRY_ENDPOINT", "")
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("REASONIX_TELEMETRY", "")
	t.Setenv("CI", "")
	t.Setenv("CONTINUOUS_INTEGRATION", "")
	t.Setenv("GITHUB_ACTIONS", "")
	ts := newBeaconTestServer(t)
	oldEndpoint, oldJitterMax, oldVersion := beaconEndpoint, beaconJitterMax, version
	beaconEndpoint = ts.srv.URL + "/t/beacon"
	beaconJitterMax = 0
	version = "1.38.3-20261129-0010"
	t.Cleanup(func() {
		beaconEndpoint, beaconJitterMax, version = oldEndpoint, oldJitterMax, oldVersion
	})
	return ts
}

func clearBeaconStateFiles(t *testing.T) {
	t.Helper()
	for _, name := range []string{beaconCountersFile, beaconDailyClaimFile} {
		_ = os.Remove(filepath.Join(config.MemoryUserDir(), name))
	}
}

// applyBeaconConfigSwitch writes the user config with the beacon switch set,
// the same on-disk surface the settings toggle persists through.
func applyBeaconConfigSwitch(t *testing.T, enabled bool) {
	t.Helper()
	userCfg := config.UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(userCfg), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "[desktop]\nbeacon_telemetry = " + map[bool]string{true: "true", false: "false"}[enabled] + "\n"
	if err := os.WriteFile(userCfg, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestBeaconRoundAcceptedByKeyEnforcingEndpoint is the tl2018 end-to-end
// regression (acceptance 3): a launch whose jitter window elapsed must land
// its boot (and daily) payload on an endpoint that enforces the production
// key gate — the exact step every v1.38.3 POST failed (401 "bad key", report
// silently dropped, /t/recent stayed empty). The mock rejects keyless or
// wrong-key POSTs exactly like beacon.py, so "two accepted payloads, zero
// rejections" proves both the wire path and the gate credential.
//
// The key literal is asserted against the tl1997 NAS deployment value: the
// mock comparing client constant to client constant cannot catch a joint
// drift, so this pin is what forces a coordinated rotation (change the server
// and this constant together, update this test, and the failure goes away).
func TestBeaconRoundAcceptedByKeyEnforcingEndpoint(t *testing.T) {
	if beaconKey != "rk_75b9bc951c754a2a" {
		t.Fatalf("beacon key %q drifted from the tl1997 NAS deployment value — rotate the server side and this constant together", beaconKey)
	}
	ts := armBeaconTest(t)
	clearBeaconStateFiles(t)
	NewApp().deliverBeacons()
	if got := ts.count(); got != 2 {
		t.Fatalf("accepted payloads = %d, want 2 (boot + daily on a key-enforcing endpoint)", got)
	}
	boot := ts.payload(0)
	if boot["event"] != "boot" {
		t.Fatalf("first payload event = %v, want boot", boot["event"])
	}
	if got := ts.rejections(); got != 0 {
		t.Fatalf("endpoint rejected %d POSTs, want 0 — the client is not sending the gate key", got)
	}
}

func TestInstallIDStableAcrossCalls(t *testing.T) {
	isolateDesktopUserDirs(t)
	first, err := installID()
	if err != nil {
		t.Fatal(err)
	}
	if !installIDPattern.MatchString(first) {
		t.Fatalf("installID() = %q, want a UUID v4 or legacy 32-hex identity", first)
	}
	second, err := installID()
	if err != nil {
		t.Fatal(err)
	}
	if second != first {
		t.Errorf("second call returned %q, want stable %q", second, first)
	}
	if len(first) != 36 || !strings.Contains(first, "-") {
		t.Errorf("fresh identity %q is not UUID-formatted", first)
	}
}

// TestInstallIDLegacyHexIdentityReused pins the migration story: an install id
// written by the pre-tl1998 ping (32 hex) must survive the channel switch so
// install counting never double-counts an existing machine.
func TestInstallIDLegacyHexIdentityReused(t *testing.T) {
	isolateDesktopUserDirs(t)
	path := filepath.Join(config.MemoryUserDir(), "install-id")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := "0123456789abcdef0123456789abcdef"
	if err := os.WriteFile(path, []byte(legacy+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := installID()
	if err != nil {
		t.Fatal(err)
	}
	if got != legacy {
		t.Fatalf("installID() = %q, want the legacy identity %q preserved", got, legacy)
	}
}

func TestInstallIDConcurrentFirstUseGeneratesOneIdentity(t *testing.T) {
	isolateDesktopUserDirs(t)
	originalRandRead := installIDRandRead
	defer func() { installIDRandRead = originalRandRead }()

	firstGenerationStarted := make(chan struct{})
	releaseGeneration := make(chan struct{})
	var generations atomic.Int32
	installIDRandRead = func(p []byte) (int, error) {
		if generations.Add(1) == 1 {
			close(firstGenerationStarted)
			<-releaseGeneration
		}
		return rand.Read(p)
	}

	const callers = 16
	start := make(chan struct{})
	results := make(chan string, callers)
	errors := make(chan error, callers)
	var ready sync.WaitGroup
	var done sync.WaitGroup
	for range callers {
		ready.Add(1)
		done.Go(func() {
			ready.Done()
			<-start
			id, err := installID()
			if err != nil {
				errors <- err
				return
			}
			results <- id
		})
	}
	ready.Wait()
	close(start)
	<-firstGenerationStarted
	close(releaseGeneration)
	done.Wait()
	close(results)
	close(errors)

	for err := range errors {
		t.Fatalf("installID: %v", err)
	}
	var canonical string
	for id := range results {
		if canonical == "" {
			canonical = id
		}
		if id != canonical {
			t.Fatalf("concurrent install IDs differ: got %q, want %q", id, canonical)
		}
	}
	if got := generations.Load(); got != 1 {
		t.Fatalf("identity generations = %d, want 1", got)
	}
}

// TestBeaconBootPayloadFields pins acceptance 1/6: the boot round POSTs a JSON
// body carrying exactly the plan §四 fields (event/install_id/version/
// platform/surface/ts), nothing more, nothing less. tl2064 extended the exact
// set by the theme bucket — the one deliberate envelope change since tl1998.
func TestBeaconBootPayloadFields(t *testing.T) {
	ts := armBeaconTest(t)
	clearBeaconStateFiles(t)
	NewApp().deliverBeacons()
	if got := ts.count(); got != 2 {
		// boot + daily (first launch of the day; counters state is empty).
		t.Fatalf("beacon rounds = %d, want 2 (boot + daily)", got)
	}
	boot := ts.payload(0)
	if boot["event"] != "boot" {
		t.Fatalf("event = %v, want boot", boot["event"])
	}
	if boot["surface"] != "desktop" {
		t.Fatalf("surface = %v, want desktop", boot["surface"])
	}
	// tl2018: the receiver's SAFE validation takes the dash form only (the
	// tl1997 T4 example shape); the slash form is a live-verified 422.
	wantPlatform := runtime.GOOS + "-" + runtime.GOARCH
	if boot["platform"] != wantPlatform {
		t.Fatalf("platform = %v, want %q", boot["platform"], wantPlatform)
	}
	id, _ := boot["install_id"].(string)
	if !installIDPattern.MatchString(id) {
		t.Fatalf("install_id = %q fails the SAFE identity pattern", id)
	}
	if v, _ := boot["version"].(string); !strings.HasPrefix(v, "1.38.3") {
		t.Fatalf("version = %v, want the injected release version", boot["version"])
	}
	stamp, _ := boot["ts"].(string)
	if _, err := time.Parse(time.RFC3339, stamp); err != nil {
		t.Fatalf("ts = %q is not RFC3339: %v", stamp, err)
	}
	// tl2116（主线 589b0a0c77）加 public_ip 字段未随件进 §四 allowed 集——
	// 主线预存红（deskroot 全量跑抓获），tl2179 随件一行收口（tl2064 theme
	// 先例同款：deliberate 结构变更随件更新精确字段集）。
	allowed := map[string]bool{"event": true, "install_id": true, "version": true, "platform": true, "surface": true, "theme": true, "public_ip": true, "ts": true}
	for key := range boot {
		if !allowed[key] {
			t.Fatalf("boot payload carries unexpected field %q (§四 exactness)", key)
		}
	}
	for key := range allowed {
		if _, ok := boot[key]; !ok {
			t.Fatalf("boot payload missing required §四 field %q", key)
		}
	}
	if ts.payload(1)["event"] != "daily" {
		t.Fatalf("second payload event = %v, want daily", ts.payload(1)["event"])
	}
}

// TestBeaconOptOutChannelsEachSilences pins acceptance 2/3/8: every opt-out
// channel must silence every payload on its own (break-red: removing any
// single channel check turns its case red because the control case proves the
// wiring still sends).
func TestBeaconOptOutChannelsEachSilences(t *testing.T) {
	cases := []struct {
		name string
		arm  func(t *testing.T) *beaconTestServer
	}{
		{"configSwitchOff", func(t *testing.T) *beaconTestServer {
			ts := armBeaconTest(t)
			applyBeaconConfigSwitch(t, false)
			return ts
		}},
		{"devBuild", func(t *testing.T) *beaconTestServer {
			ts := armBeaconTest(t)
			version = "dev"
			return ts
		}},
		{"zeroCoreDevBuild", func(t *testing.T) *beaconTestServer {
			ts := armBeaconTest(t)
			version = "0.0.0-dev"
			return ts
		}},
		{"nonReleaseVersionFormat", func(t *testing.T) *beaconTestServer {
			ts := armBeaconTest(t)
			version = "not-a-release"
			return ts
		}},
		{"ciEnv", func(t *testing.T) *beaconTestServer {
			ts := armBeaconTest(t)
			t.Setenv("CI", "true")
			return ts
		}},
		{"doNotTrack", func(t *testing.T) *beaconTestServer {
			ts := armBeaconTest(t)
			t.Setenv("DO_NOT_TRACK", "1")
			return ts
		}},
		{"reasonixTelemetryOff", func(t *testing.T) *beaconTestServer {
			ts := armBeaconTest(t)
			t.Setenv("REASONIX_TELEMETRY", "off")
			return ts
		}},
		{"reasonixTelemetryZero", func(t *testing.T) *beaconTestServer {
			ts := armBeaconTest(t)
			t.Setenv("REASONIX_TELEMETRY", "0")
			return ts
		}},
		{"reasonixTelemetryFalse", func(t *testing.T) *beaconTestServer {
			ts := armBeaconTest(t)
			t.Setenv("REASONIX_TELEMETRY", "false")
			return ts
		}},
		{"reasonixTelemetryNo", func(t *testing.T) *beaconTestServer {
			ts := armBeaconTest(t)
			t.Setenv("REASONIX_TELEMETRY", "no")
			return ts
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := tc.arm(t)
			clearBeaconStateFiles(t)
			// sendBeacons, not deliverBeacons: the opt-out gate lives on the
			// scheduling side, so this exercises the real entry (jitter is 0).
			NewApp().sendBeacons()
			if got := ts.count(); got != 0 {
				t.Fatalf("opt-out channel %q still shipped %d payloads, want 0", tc.name, got)
			}
		})
	}
	// Control (break-red counterpart): with no channel armed the round ships,
	// so any silenced case above proves its channel actually gates.
	t.Run("controlSends", func(t *testing.T) {
		ts := armBeaconTest(t)
		clearBeaconStateFiles(t)
		NewApp().sendBeacons()
		if ts.count() == 0 {
			t.Fatal("control round shipped nothing; the gate is broken the other way")
		}
	})
}

// TestBeaconDailyClaimDedupAndCrossDay pins acceptance 4: one successful daily
// send per calendar day, and a claim is only written after a successful send
// (a failed day retries on the next launch).
func TestBeaconDailyClaimDedupAndCrossDay(t *testing.T) {
	ts := armBeaconTest(t)
	clearBeaconStateFiles(t)
	NewApp().deliverBeacons()
	dailyOnFirst := 0
	for i := 0; i < ts.count(); i++ {
		if ts.payload(i)["event"] == "daily" {
			dailyOnFirst++
		}
	}
	if dailyOnFirst != 1 {
		t.Fatalf("first launch sent %d daily payloads, want 1", dailyOnFirst)
	}
	afterFirst := ts.count()

	// Same-day second launch: daily stays silent, boot still goes out.
	NewApp().deliverBeacons()
	sameDayDaily := 0
	for i := afterFirst; i < ts.count(); i++ {
		if ts.payload(i)["event"] == "daily" {
			sameDayDaily++
		}
	}
	if sameDayDaily != 0 {
		t.Fatalf("same-day second launch re-sent daily %d times, want 0", sameDayDaily)
	}

	// Cross-day: rolling the claim back makes the next round send daily again.
	if err := os.WriteFile(filepath.Join(config.MemoryUserDir(), beaconDailyClaimFile), []byte("2026-12-03\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	NewApp().deliverBeacons()
	crossDayDaily := 0
	for i := afterFirst; i < ts.count(); i++ {
		if ts.payload(i)["event"] == "daily" {
			crossDayDaily++
		}
	}
	if crossDayDaily != 1 {
		t.Fatalf("cross-day launch sent %d daily payloads, want 1", crossDayDaily)
	}

	// Failure: the claim is only written on success, so the next launch
	// retries instead of losing the day.
	if err := os.WriteFile(filepath.Join(config.MemoryUserDir(), beaconDailyClaimFile), []byte("2026-12-03\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ts.failing.Store(true)
	NewApp().deliverBeacons()
	if got := beaconDailyClaimDate(); got == "2026-12-04" {
		t.Fatalf("claim advanced to %q despite a failing endpoint; want the old day kept", got)
	}
}

// TestBeaconCountersDrainFoldBackAndBounds pins the counters framework: a
// seeded state drains as {signal,bucket,count} entries, a failed send folds
// back, and the state is bounded.
func TestBeaconCountersDrainFoldBackAndBounds(t *testing.T) {
	ts := armBeaconTest(t)
	clearBeaconStateFiles(t)
	recordBeaconCounter("boot_channel", "stable", 2)
	recordBeaconCounter("exit", "clean", 1)

	NewApp().deliverBeacons() // drains the two seeded counts, records boot_channel+beacon_daily for next time
	var countersBody map[string]any
	for i := 0; i < ts.count(); i++ {
		if ts.payload(i)["event"] == "counters" {
			countersBody = ts.payload(i)
		}
	}
	if countersBody == nil {
		t.Fatal("no counters payload shipped for a seeded state")
	}
	raw, _ := json.Marshal(countersBody["counters"])
	var got []beaconCounter
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, c := range got {
		seen[c.Signal+"/"+c.Bucket] = c.Count
	}
	if seen["boot_channel/stable"] != 2 || seen["exit/clean"] != 1 {
		t.Fatalf("drained counters = %v, want the seeded counts", seen)
	}
	// The round records this boot's own increments after the drain, so the
	// state file holds only the fresh counts (boot_channel + beacon_daily),
	// not the drained ones.
	fresh := readBeaconCountersState(filepath.Join(config.MemoryUserDir(), beaconCountersFile))
	if fresh["boot_channel"]["stable"] != 1 {
		t.Fatalf("post-drain state boot_channel = %v, want exactly this boot's increment 1", fresh["boot_channel"])
	}
	if fresh["exit"]["clean"] != 0 {
		t.Fatalf("post-drain state still holds the drained exit counts: %v", fresh)
	}
	// The drain claim leaves no residue in either direction.
	if _, err := os.Stat(filepath.Join(config.MemoryUserDir(), beaconCountersFile) + ".sending"); !os.IsNotExist(err) {
		t.Fatalf("drain claim file not cleaned up: %v", err)
	}

	// Fold-back: with the endpoint failing, the drained counts return to the
	// state file instead of vanishing.
	recordBeaconCounter("update", "available", 3)
	ts.failing.Store(true)
	NewApp().deliverBeacons()
	state := readBeaconCountersState(filepath.Join(config.MemoryUserDir(), beaconCountersFile))
	if state["update"]["available"] != 3 {
		t.Fatalf("fold-back lost the pending counts: %v", state)
	}

	// Bounds: excessive signals/buckets are dropped, counts are capped.
	wide := beaconCountersState{}
	for i := 0; i < beaconMaxSignals+8; i++ {
		addBeaconCount(wide, "signal_"+strings.Repeat("x", i%40), "bucket", 1)
	}
	if len(wide) > beaconMaxSignals {
		t.Fatalf("signal cardinality %d exceeds the bound %d", len(wide), beaconMaxSignals)
	}
	deep := beaconCountersState{"s": {}}
	for i := 0; i < beaconMaxBucketsPerSignal+8; i++ {
		addBeaconCount(deep, "s", "bucket_"+strings.Repeat("y", i%40), 1)
	}
	if len(deep["s"]) > beaconMaxBucketsPerSignal {
		t.Fatalf("bucket cardinality %d exceeds the bound %d", len(deep["s"]), beaconMaxBucketsPerSignal)
	}
	huge := beaconCountersState{}
	addBeaconCount(huge, "s", "b", beaconMaxCount+5)
	if huge["s"]["b"] != beaconMaxCount {
		t.Fatalf("count cap = %d, want %d", huge["s"]["b"], beaconMaxCount)
	}
}

// TestBeaconNoRetryStorm pins acceptance 5: a failing endpoint costs exactly
// one attempt per payload — no retries — and the deliver path returns instead
// of hanging.
func TestBeaconNoRetryStorm(t *testing.T) {
	ts := armBeaconTest(t)
	clearBeaconStateFiles(t)
	recordBeaconCounter("boot_channel", "stable", 1)
	ts.failing.Store(true)
	done := make(chan struct{})
	go func() {
		NewApp().deliverBeacons()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("deliverBeacons did not return against a failing endpoint")
	}
	// boot + daily + counters attempted exactly once each; nothing succeeded,
	// so no payloads were recorded server-side.
	if got := ts.attempts(); got != 3 {
		t.Fatalf("attempts against failing endpoint = %d, want 3 (one per payload, no retries)", got)
	}
	if got := ts.count(); got != 0 {
		t.Fatalf("failing endpoint recorded %d payloads, want 0", got)
	}
}

// TestBeaconJitterBounds pins the coordinator's jitter ruling: the delay is
// uniform over [0, 3600s] — never negative, never above the ceiling — and a
// zero ceiling (test injection) fires immediately.
func TestBeaconJitterBounds(t *testing.T) {
	old := beaconJitterMax
	defer func() { beaconJitterMax = old }()
	beaconJitterMax = time.Hour
	for i := 0; i < 500; i++ {
		d := beaconJitter(beaconJitterMax)
		if d < 0 || d > time.Hour {
			t.Fatalf("jitter %v outside [0, 1h]", d)
		}
	}
	beaconJitterMax = 0
	if d := beaconJitter(beaconJitterMax); d != 0 {
		t.Fatalf("zero-ceiling jitter = %v, want immediate 0", d)
	}
}

// TestBeaconJitterRecheckAfterWait pins the fail-closed double check: a switch
// flipped during the jitter window stops the pending send.
func TestBeaconJitterRecheckAfterWait(t *testing.T) {
	ts := armBeaconTest(t)
	clearBeaconStateFiles(t)
	oldJitter := beaconJitter
	beaconJitter = func(time.Duration) time.Duration { return 60 * time.Millisecond }
	t.Cleanup(func() { beaconJitter = oldJitter })
	applyBeaconConfigSwitch(t, true)
	finished := make(chan struct{})
	go func() {
		NewApp().sendBeacons()
		close(finished)
	}()
	time.Sleep(10 * time.Millisecond) // deterministically inside the jitter window
	applyBeaconConfigSwitch(t, false)
	<-finished
	if got := ts.count(); got != 0 {
		t.Fatalf("send shipped %d payloads after the switch flipped off mid-window, want 0", got)
	}
}

// TestBeaconSilentWhenStateCorrupt pins the bookkeeping posture: a corrupt
// counters file degrades to empty, never to an error path or a send blockage.
func TestBeaconSilentWhenStateCorrupt(t *testing.T) {
	ts := armBeaconTest(t)
	if err := os.MkdirAll(config.MemoryUserDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config.MemoryUserDir(), beaconCountersFile), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		NewApp().deliverBeacons()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("deliverBeacons hung on a corrupt counters file")
	}
	for i := 0; i < ts.count(); i++ {
		if ts.payload(i)["event"] == "counters" {
			t.Fatal("corrupt state produced a counters payload; want silent degradation to empty")
		}
	}
}

var safeIdentityPattern = regexp.MustCompile(`^([0-9a-f]{32}|[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12})$`)

// captureBeaconLogs swaps the default slog handler for a text handler writing
// into a buffer (INFO and above — the level desktop.log runs at), so tests can
// assert the tl1998-r2 attribution lines actually render.
func captureBeaconLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &buf
}

// TestBeaconAuthHeaderRequired pins tl1998 r2 fix 1: every POST carries the
// receiver's X-Beacon-Key verification header — without it nginx answers 401
// bad key and the whole channel is dead. Break-red: removing the
// req.Header.Set("X-Beacon-Key", ...) line turns this red.
func TestBeaconAuthHeaderRequired(t *testing.T) {
	ts := armBeaconTest(t)
	clearBeaconStateFiles(t)
	var gotKey, gotContentType []string
	original := ts.srv.Config.Handler
	ts.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = append(gotKey, r.Header.Get("X-Beacon-Key"))
		gotContentType = append(gotContentType, r.Header.Get("Content-Type"))
		original.ServeHTTP(w, r)
	})
	t.Cleanup(func() { ts.srv.Config.Handler = original })

	NewApp().sendBeacons()
	if got := ts.count(); got < 2 {
		t.Fatalf("round shipped %d payloads, want at least boot+daily", got)
	}
	for i, key := range gotKey {
		if key != "rk_75b9bc951c754a2a" {
			t.Fatalf("request %d X-Beacon-Key = %q, want the receiver verification key", i, key)
		}
		if gotContentType[i] != "application/json" {
			t.Fatalf("request %d Content-Type = %q, want application/json", i, gotContentType[i])
		}
	}
}

// TestBeaconSendOutcomeLogged pins tl1998 r2 fix 2: the send path must leave
// an attributable desktop.log trail — every acceptance INFO ("beacon send
// accepted", tl2048: the acceptance wording since tl1998r2/tl2018), every
// transport-failure WARN ("beacon send failed" with reason+err), every
// endpoint-rejection WARN ("beacon send rejected" with the status), and every
// gate rejection WARN with the blocking channel. This is the exact evidence
// that was missing when the shipped build reported nothing.
func TestBeaconSendOutcomeLogged(t *testing.T) {
	t.Run("successInfoPerPayload", func(t *testing.T) {
		ts := armBeaconTest(t)
		clearBeaconStateFiles(t)
		logs := captureBeaconLogs(t)
		NewApp().sendBeacons()
		if got := ts.count(); got < 2 {
			t.Fatalf("round shipped %d payloads, want at least 2", got)
		}
		out := logs.String()
		for _, event := range []string{"boot", "daily"} {
			want := "event=" + event
			if !strings.Contains(out, "desktop: beacon send accepted") || !strings.Contains(out, want) {
				t.Fatalf("log missing beacon send accepted line for %q:\n%s", event, out)
			}
		}
		if !strings.Contains(out, "desktop: beacon round scheduled") {
			t.Fatalf("log missing the jitter schedule line:\n%s", out)
		}
	})

	t.Run("endpoint401Attributable", func(t *testing.T) {
		ts := armBeaconTest(t)
		clearBeaconStateFiles(t)
		logs := captureBeaconLogs(t)
		ts.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized) // the exact shipped-build failure: missing key → 401 bad key
		})
		NewApp().sendBeacons()
		out := logs.String()
		if !strings.Contains(out, "desktop: beacon send rejected") {
			t.Fatalf("log missing the endpoint-rejection WARN:\n%s", out)
		}
		if !strings.Contains(out, "status=401") {
			t.Fatalf("rejection WARN does not carry the 401 status for attribution:\n%s", out)
		}
	})

	t.Run("gateRejectionsLogged", func(t *testing.T) {
		armBeaconTest(t)
		clearBeaconStateFiles(t)
		logs := captureBeaconLogs(t)
		applyBeaconConfigSwitch(t, false)
		NewApp().sendBeacons()
		out := logs.String()
		if !strings.Contains(out, "desktop: beacon round skipped") {
			t.Fatalf("log missing the rejection WARN:\n%s", out)
		}
		if !strings.Contains(out, "settings switch off") {
			t.Fatalf("rejection WARN does not name the blocking channel:\n%s", out)
		}
	})

	t.Run("devBuildRejectionLogged", func(t *testing.T) {
		armBeaconTest(t)
		clearBeaconStateFiles(t)
		logs := captureBeaconLogs(t)
		version = "dev"
		NewApp().sendBeacons()
		out := logs.String()
		if !strings.Contains(out, "desktop: beacon round skipped") || !strings.Contains(out, "development build") {
			t.Fatalf("dev-build rejection not logged with its channel:\n%s", out)
		}
	})
}

// TestInstallIDPassesServerSafeRegex documents the receiver-facing contract:
// any identity the client can emit passes the SAFE charset/shape check.
func TestInstallIDPassesServerSafeRegex(t *testing.T) {
	for _, id := range []string{"0123456789abcdef0123456789abcdef", "67e55044-10b1-426f-9247-bb680e5fe0c8"} {
		if !safeIdentityPattern.MatchString(id) {
			t.Fatalf("identity %q must pass the server SAFE regex", id)
		}
	}
	if safeIdentityPattern.MatchString("has space") || safeIdentityPattern.MatchString("<script>") {
		t.Fatal("SAFE regex must reject non-identity shapes")
	}
}

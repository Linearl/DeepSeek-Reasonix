package config

import (
	"strings"
	"sync"
	"testing"
)

// tl2213: config deprecated key ignored WARN must be rate-limited per key per
// process so repeated config reads (settings reads, heartbeat ticks, session
// rebuilds) do not flood rolling logs with thousands of duplicate lines per
// file. Alert level (WARN), copy ("config: deprecated key ignored (no longer
// read)"), and attributes (path/key/hint) stay unchanged.

const tl2213DeprecatedWarnMsg = "config: deprecated key ignored (no longer read)"

// TestTL2213DeprecatedKeyRepeatedLoadsRateLimited is the break-to-red guard
// for acceptance 1 & 3: reading the same deprecated key N consecutive times
// must emit strictly fewer than N warnings (specifically 1), covering both
// decode-only struct fields (IsDefined only) and struct-removed retired keys
// (both IsDefined and Undecoded, which also used to double-emit on a single
// load).
func TestTL2213DeprecatedKeyRepeatedLoadsRateLimited(t *testing.T) {
	cases := []struct {
		name string
		key  string
		body string
	}{
		{
			name: "decode_only_struct_field",
			key:  "agent.auto_plan",
			body: "[agent]\nauto_plan = \"off\"\n",
		},
		{
			name: "struct_removed_undecoded_key",
			key:  "agent.experimental_capability_groups",
			body: "[agent]\nexperimental_capability_groups = true\n",
		},
	}

	const repeats = 5
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetUnknownKeyWarnDedupeForTest()
			path := task321WriteConfig(t, tc.body)
			logs := task321CaptureWarnings(t)

			// First load: exactly one WARN with unchanged level, message, key, and hint.
			task321LoadReadOnly(t, path)
			firstOut := logs.String()
			if got := strings.Count(firstOut, tl2213DeprecatedWarnMsg); got != 1 {
				t.Fatalf("first load for %s must emit exactly 1 deprecated-key WARN, got %d:\n%s",
					tc.key, got, firstOut)
			}
			for _, want := range []string{
				"level=WARN",
				tl2213DeprecatedWarnMsg,
				"key=" + tc.key,
				deprecatedConfigKeys[tc.key],
			} {
				if !strings.Contains(firstOut, want) {
					t.Fatalf("first WARN for %s missing %q (non-goal: level/copy/fields unchanged), got:\n%s",
						tc.key, want, firstOut)
				}
			}

			// Repeat loads: total warnings across N consecutive loads must stay 1 (< N).
			for i := 1; i < repeats; i++ {
				task321LoadReadOnly(t, path)
			}
			out := logs.String()
			got := strings.Count(out, tl2213DeprecatedWarnMsg)
			if got >= repeats || got != 1 {
				t.Fatalf("reading %s %d consecutive times emitted %d warnings (want 1, strictly < %d):\n%s",
					tc.key, repeats, got, repeats, out)
			}
			if strings.Contains(out, "unknown key") {
				t.Fatalf("deprecated key %s must never double-report as unknown:\n%s", tc.key, out)
			}
		})
	}
}

// TestTL2213DistinctDeprecatedKeysEachWarnOnce pins acceptance 2: rate-limiting
// an already-seen deprecated key must not swallow first-time warnings for
// other deprecated keys appearing in the same or later loads.
func TestTL2213DistinctDeprecatedKeysEachWarnOnce(t *testing.T) {
	resetUnknownKeyWarnDedupeForTest()
	first := task321WriteConfig(t, "[agent]\nauto_plan = \"off\"\n")
	second := task321WriteConfig(t, "[agent]\nauto_plan = \"off\"\nexperimental_capability_groups = true\ncompact_force_ratio = 0.9\n")

	logs := task321CaptureWarnings(t)
	task321LoadReadOnly(t, first)
	task321LoadReadOnly(t, second)
	task321LoadReadOnly(t, second)

	out := logs.String()
	if got := strings.Count(out, tl2213DeprecatedWarnMsg); got != 3 {
		t.Fatalf("expected exactly 3 deprecated-key WARNs (1 per distinct key), got %d:\n%s", got, out)
	}
	for _, key := range []string{
		"agent.auto_plan",
		"agent.experimental_capability_groups",
		"agent.compact_force_ratio",
	} {
		if got := strings.Count(out, "key="+key); got != 1 {
			t.Fatalf("expected exactly 1 WARN for %s, got %d:\n%s", key, got, out)
		}
		if !strings.Contains(out, deprecatedConfigKeys[key]) {
			t.Fatalf("expected WARN for %s to keep its migration hint, got:\n%s", key, out)
		}
	}
	if strings.Contains(out, "unknown key") {
		t.Fatalf("deprecated keys must never double-report as unknown:\n%s", out)
	}
}

// TestTL2213DeprecatedKeyConcurrentLoadsWarnOnce verifies the sync.Map dedupe
// gate emits strictly once when concurrent config reads hit the same
// deprecated key simultaneously.
func TestTL2213DeprecatedKeyConcurrentLoadsWarnOnce(t *testing.T) {
	resetUnknownKeyWarnDedupeForTest()
	path := task321WriteConfig(t, "[agent]\nexperimental_capability_groups = true\n")
	logs := task321CaptureWarnings(t)

	const workers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			<-start
			if _, err := loadForEditStrict(path, false, false); err != nil {
				t.Errorf("concurrent load failed: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	out := logs.String()
	if got := strings.Count(out, tl2213DeprecatedWarnMsg); got != 1 {
		t.Fatalf("concurrent loads (%d workers) must emit exactly 1 deprecated-key WARN, got %d:\n%s",
			workers, got, out)
	}
}

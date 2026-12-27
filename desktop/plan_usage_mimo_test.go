package main

// tl2468 — MiMo token-plan plan-usage contracts, split out of plan_usage_test.go
// for its repolint size ceiling: family detection (three regions × host), the
// E2E official wire, and the 破坏即红 guard (case dropped → unsupported red).

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/config"
)

func TestMimoMissingUsageIsNotZero(t *testing.T) {
	for _, tc := range []struct {
		quota string
		want  float64
	}{
		{`{"total_credits":100,"used_credits":0,"remaining_credits":10}`, 0},
		{`{"total_credits":100,"used_credits":null,"remaining_credits":10}`, 90},
		{`{"total_credits":100,"used_credits":null,"remaining_credits":null}`, -1},
	} {
		windows, note, err := parseMimoTokenPlanUsage([]byte(`{"quota":` + tc.quota + `}`))
		if err != nil || note != "" {
			t.Fatalf("%s: %v %s", tc.quota, err, note)
		}
		if tc.want < 0 {
			if len(windows) != 0 {
				t.Fatalf("unknown usage yielded %d windows", len(windows))
			}
		} else if len(windows) != 1 || windows[0].Percent == nil || *windows[0].Percent != tc.want {
			t.Fatalf("%s: want usage %v, got %+v", tc.quota, tc.want, windows)
		}
	}
}

// TestPlanUsageTargetForEntryMimo is the mimo slice of the shared
// TestPlanUsageTargetForEntry table: the BrandID decides the family, the
// token-plan HOST decides the wire — all three regions and the anthropic
// routes resolve, the pay-as-you-go api host and any foreign look-alike
// stay out.
func TestPlanUsageTargetForEntryMimo(t *testing.T) {
	cases := []struct {
		name     string
		entry    config.ProviderEntry
		want     bool
		contains string
	}{
		{"mimo token plan cn", config.ProviderEntry{Name: "mimo-token-plan-cn", PresetID: "mimo-token-plan-cn", BaseURL: "https://token-plan-cn.xiaomimimo.com/v1", APIKeyEnv: "MIMO_TOKEN_PLAN_API_KEY"}, true, "token-plan-cn.xiaomimimo.com"},
		{"mimo token plan sgp", config.ProviderEntry{Name: "mimo-token-plan-sgp", PresetID: "mimo-token-plan-sgp", BaseURL: "https://token-plan-sgp.xiaomimimo.com/v1", APIKeyEnv: "MIMO_TOKEN_PLAN_API_KEY"}, true, "token-plan-sgp.xiaomimimo.com"},
		{"mimo token plan ams", config.ProviderEntry{Name: "mimo-token-plan-ams", PresetID: "mimo-token-plan-ams", BaseURL: "https://token-plan-ams.xiaomimimo.com/v1", APIKeyEnv: "MIMO_TOKEN_PLAN_API_KEY"}, true, "token-plan-ams.xiaomimimo.com"},
		{"mimo token plan anthropic route", config.ProviderEntry{Name: "mimo-token-plan-cn-anthropic", PresetID: "mimo-token-plan-cn-anthropic", BaseURL: "https://token-plan-cn.xiaomimimo.com/anthropic", APIKeyEnv: "MIMO_TOKEN_PLAN_API_KEY"}, true, "token-plan-cn.xiaomimimo.com"},
		{"mimo pay-as-you-go api host has no plan endpoint", config.ProviderEntry{Name: "mimo-api", PresetID: "mimo-api", BaseURL: "https://api.xiaomimimo.com/v1", APIKeyEnv: "MIMO_API_KEY"}, false, ""},
		{"mimo look-alike host never matches", config.ProviderEntry{Name: "mimo-token-plan-cn", PresetID: "mimo-token-plan-cn", BaseURL: "https://token-plan-cn.xiaomimimo.com.evil.example/v1", APIKeyEnv: "MIMO_TOKEN_PLAN_API_KEY"}, false, ""},
	}
	for _, tc := range cases {
		target, ok := planUsageTargetForEntry(&tc.entry)
		if ok != tc.want {
			t.Errorf("%s: ok = %v, want %v", tc.name, ok, tc.want)
			continue
		}
		if !ok {
			continue
		}
		if target.family != planFamilyMimo {
			t.Errorf("%s: family = %q, want %q", tc.name, target.family, planFamilyMimo)
		}
		if !target.bearer {
			t.Errorf("%s: bearer = false, want true", tc.name)
		}
		if !strings.Contains(target.endpoint, tc.contains) {
			t.Errorf("%s: endpoint = %q, want it to contain %q", tc.name, target.endpoint, tc.contains)
		}
		if target.keyEnv == "" {
			t.Errorf("%s: keyEnv is empty", tc.name)
		}
	}
}

// TestPlanFamilyForEntryMimo is the mimo slice of TestPlanFamilyForEntry:
// the curated entry name identifies the family without a preset id, and the
// pay-as-you-go api host answers "".
func TestPlanFamilyForEntryMimo(t *testing.T) {
	cases := []struct {
		name  string
		entry config.ProviderEntry
		want  string
	}{
		{"mimo token plan cn", config.ProviderEntry{Name: "mimo-token-plan-cn", PresetID: "mimo-token-plan-cn", BaseURL: "https://token-plan-cn.xiaomimimo.com/v1", APIKeyEnv: "K"}, planFamilyMimo},
		{"mimo token plan sgp", config.ProviderEntry{Name: "mimo-token-plan-sgp", PresetID: "mimo-token-plan-sgp", BaseURL: "https://token-plan-sgp.xiaomimimo.com/v1", APIKeyEnv: "K"}, planFamilyMimo},
		{"mimo token plan ams", config.ProviderEntry{Name: "mimo-token-plan-ams", PresetID: "mimo-token-plan-ams", BaseURL: "https://token-plan-ams.xiaomimimo.com/v1", APIKeyEnv: "K"}, planFamilyMimo},
		{"curated entry name identifies mimo without a preset id", config.ProviderEntry{Name: "mimo-token-plan-cn", BaseURL: "https://token-plan-cn.xiaomimimo.com/v1", APIKeyEnv: "K"}, planFamilyMimo},
		{"mimo pay-as-you-go api host is not the plan family", config.ProviderEntry{Name: "mimo-api", PresetID: "mimo-api", BaseURL: "https://api.xiaomimimo.com/v1", APIKeyEnv: "K"}, ""},
	}
	for _, tc := range cases {
		if got := planFamilyForEntry(&tc.entry); got != tc.want {
			t.Errorf("%s: family = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestGetProviderPlanUsageMimoEndToEnd pins the tl2468 contracts end to end
// against the official token-plan wire shape: the tp- key rides Bearer, the
// query lands on /v1/platform/token_plan of the entry's OWN region host (two
// regional entries are independent keys — cn must never fire for an sgp
// ref), used percent = used/total, the zone-less UTC period end normalizes to
// RFC3339, and the degradations (401, parse, quota-less body, missing key)
// stay notes. The main happy path is simultaneously the 破坏即红 guard: a
// regression that drops the mimo case flips this exact call to
// "unsupported" and the endpoint-hit assertion red.
func TestGetProviderPlanUsageMimoEndToEnd(t *testing.T) {
	isolatePlanUsageEnvironment(t)
	seedPlanUsageConfig(t, `
[[providers]]
name = "mimo-cn"
kind = "openai"
preset_id = "mimo-token-plan-cn"
base_url = "https://token-plan-cn.xiaomimimo.com/v1"
api_key_env = "MIMO_CN_KEY"
model = "mimo-v2.5-pro"

[[providers]]
name = "mimo-sgp"
kind = "openai"
preset_id = "mimo-token-plan-sgp"
base_url = "https://token-plan-sgp.xiaomimimo.com/v1"
api_key_env = "MIMO_SGP_KEY"
model = "mimo-v2.5-pro"
`)
	t.Setenv("MIMO_CN_KEY", "tp-cn-key")
	t.Setenv("MIMO_SGP_KEY", "tp-sgp-key")

	t.Run("production routes pin the official token-plan path", func(t *testing.T) {
		// withPlanEndpoint swaps the whole URL, so the wire test never sees
		// the route — pin the three production endpoints literally instead
		// (a typo'd path must go red here).
		for _, tc := range []struct{ got, want string }{
			{mimoCnTokenPlanEndpoint, "https://token-plan-cn.xiaomimimo.com/v1/platform/token_plan"},
			{mimoSgpTokenPlanEndpoint, "https://token-plan-sgp.xiaomimimo.com/v1/platform/token_plan"},
			{mimoAmsTokenPlanEndpoint, "https://token-plan-ams.xiaomimimo.com/v1/platform/token_plan"},
		} {
			if tc.got != tc.want {
				t.Errorf("endpoint = %q, want the official route %q", tc.got, tc.want)
			}
		}
	})

	t.Run("happy path: used/total percent and zone-less UTC period", func(t *testing.T) {
		hits, restore := withPlanEndpoint(t, &mimoCnTokenPlanEndpoint, func(w http.ResponseWriter, r *http.Request) {
			if got := r.Header.Get("Authorization"); got != "Bearer tp-cn-key" {
				t.Errorf("Authorization = %q, want Bearer tp-cn-key", got)
			}
			// The endpoint route itself (/v1/platform/token_plan) is pinned by
			// the production endpoint vars and the target-for-entry table —
			// withPlanEndpoint replaces the whole URL, so no path check here.
			w.Header().Set("Content-Type", "application/json")
			// 420 of 1000 credits used → 42%; the period instants use the REAL
			// wire shape (tl2481 r2 curl evidence): space-separated, no
			// timezone suffix — never the task-book's T-separated sample.
			fmt.Fprint(w, `{"quota":{"total_credits":1000,"used_credits":420,"remaining_credits":580},
				"period":{"start_at":"2026-12-01 00:00:00","end_at":"2027-01-01 00:00:00"},
				"plan_code":"mimo-coding","auto_renew":false}`)
		})
		defer restore()

		app := &App{registry: desktopremote.NewRegistry()}
		id := seedPlanUsageTab(t, app, "mimo-cn/mimo-v2.5-pro")
		view, err := app.GetProviderPlanUsage(id)
		if err != nil || view.Note != "" || !view.Supported {
			t.Fatalf("view = %+v err = %v, want a clean success (unsupported here = the mimo case regressed)", view, err)
		}
		if view.Provider != "MiMo" || view.Region != "cn" {
			t.Fatalf("provider/region = %q/%q, want MiMo/cn", view.Provider, view.Region)
		}
		if len(view.Windows) != 1 {
			t.Fatalf("windows = %d, want 1 (the billing period)", len(view.Windows))
		}
		month := view.Windows[0]
		if month.Window != "monthly" || month.Percent == nil || *month.Percent != 42 {
			t.Errorf("monthly = %+v, want 42%% used (420/1000)", month)
		}
		if month.ResetsAt != "2027-01-01T00:00:00Z" {
			t.Errorf("resetsAt = %q, want the zone-less UTC end normalized to RFC3339", month.ResetsAt)
		}
		if *hits != 1 {
			t.Errorf("hits = %d, want 1", *hits)
		}
	})

	t.Run("region isolation: the sgp ref never queries the cn endpoint", func(t *testing.T) {
		cnHits, restoreCN := withPlanEndpoint(t, &mimoCnTokenPlanEndpoint, func(_ http.ResponseWriter, r *http.Request) {
			t.Errorf("the CN endpoint must not be queried for the mimo-sgp model, got key %q", r.Header.Get("Authorization"))
		})
		sgpHits, restoreSGP := withPlanEndpoint(t, &mimoSgpTokenPlanEndpoint, func(w http.ResponseWriter, r *http.Request) {
			if got := r.Header.Get("Authorization"); got != "Bearer tp-sgp-key" {
				t.Errorf("Authorization = %q, want mimo-sgp's own key", got)
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"quota":{"total_credits":500,"used_credits":125,"remaining_credits":375}}`)
		})
		defer restoreCN()
		defer restoreSGP()

		app := &App{registry: desktopremote.NewRegistry()}
		id := seedPlanUsageTab(t, app, "mimo-sgp/mimo-v2.5-pro")
		view, err := app.GetProviderPlanUsage(id)
		if err != nil || view.Note != "" {
			t.Fatalf("view = %+v err = %v, want a clean success for mimo-sgp", view, err)
		}
		if view.Region != "sgp" {
			t.Errorf("region = %q, want sgp", view.Region)
		}
		if month := view.Windows[0]; month.Percent == nil || *month.Percent != 25 {
			t.Errorf("monthly = %+v, want 25%% used (125/500)", month)
		}
		if *cnHits != 0 || *sgpHits != 1 {
			t.Errorf("hits cn=%d sgp=%d, want the query on the sgp endpoint only", *cnHits, *sgpHits)
		}
	})

	t.Run("401 stays the auth note without a crash", func(t *testing.T) {
		_, restore := withPlanEndpoint(t, &mimoCnTokenPlanEndpoint, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		})
		defer restore()
		app := &App{registry: desktopremote.NewRegistry()}
		id := seedPlanUsageTab(t, app, "mimo-cn/mimo-v2.5-pro")
		view, err := app.GetProviderPlanUsage(id)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if view.Note != "auth-failed" {
			t.Fatalf("note = %q, want auth-failed", view.Note)
		}
	})

	t.Run("missing quota field is a parse note", func(t *testing.T) {
		_, restore := withPlanEndpoint(t, &mimoCnTokenPlanEndpoint, func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, `{"period":{"end_at":"2027-01-01T00:00:00"}}`)
		})
		defer restore()
		app := &App{registry: desktopremote.NewRegistry()}
		id := seedPlanUsageTab(t, app, "mimo-cn/mimo-v2.5-pro")
		view, err := app.GetProviderPlanUsage(id)
		if err == nil || view.Note != "parse" {
			t.Fatalf("note = %q err = %v, want parse+error for a quota-less body", view.Note, err)
		}
	})

	t.Run("quota-less share derives from remaining", func(t *testing.T) {
		_, restore := withPlanEndpoint(t, &mimoCnTokenPlanEndpoint, func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, `{"quota":{"total_credits":1000,"remaining_credits":300}}`)
		})
		defer restore()
		app := &App{registry: desktopremote.NewRegistry()}
		id := seedPlanUsageTab(t, app, "mimo-cn/mimo-v2.5-pro")
		view, _ := app.GetProviderPlanUsage(id)
		if len(view.Windows) != 1 || view.Windows[0].Percent == nil || *view.Windows[0].Percent != 70 {
			t.Fatalf("windows = %+v, want 70%% used (1000-300 over 1000)", view.Windows)
		}
	})

	t.Run("zero total degrades to no windows, not an error", func(t *testing.T) {
		_, restore := withPlanEndpoint(t, &mimoCnTokenPlanEndpoint, func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, `{"quota":{"total_credits":0,"used_credits":0,"remaining_credits":0}}`)
		})
		defer restore()
		app := &App{registry: desktopremote.NewRegistry()}
		id := seedPlanUsageTab(t, app, "mimo-cn/mimo-v2.5-pro")
		view, err := app.GetProviderPlanUsage(id)
		if err != nil || view.Note != "" || len(view.Windows) != 0 {
			t.Fatalf("view = %+v err = %v, want a clean empty answer", view, err)
		}
		payload, _ := json.Marshal(view)
		if !strings.Contains(string(payload), `"windows":[]`) {
			t.Errorf("wire = %s, want \"windows\":[]", payload)
		}
	})

	t.Run("missing key walks the setup-note path with zero I/O", func(t *testing.T) {
		previousCN, previousSGP := mimoCnTokenPlanEndpoint, mimoSgpTokenPlanEndpoint
		mimoCnTokenPlanEndpoint, mimoSgpTokenPlanEndpoint = "http://127.0.0.1:1", "http://127.0.0.1:1"
		defer func() { mimoCnTokenPlanEndpoint, mimoSgpTokenPlanEndpoint = previousCN, previousSGP }()
		t.Setenv("MIMO_CN_KEY", "")

		app := &App{registry: desktopremote.NewRegistry()}
		id := seedPlanUsageTab(t, app, "mimo-cn/mimo-v2.5-pro")
		view, err := app.GetProviderPlanUsage(id)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !view.Supported || view.Note != "no-key" || view.Provider != "MiMo" {
			t.Fatalf("view = %+v, want supported no-key for MiMo", view)
		}
	})
}

// TestParseMimoTokenPlanUsageYearlyWindow pins tl2481 end to end: an annual
// token plan (period spans a year) renders the yearly window instead of the
// misleading monthly one, while a monthly period stays monthly. Every period
// instant uses the REAL wire shape — space-separated (tl2481 r2 curl
// evidence), never the task-book's T-separated sample. The annual case is the
// exact max:year wire captured on the user's machine. The missing-period
// subtest is the 破坏即红 dual: a regression that demands period start_at
// (or defaults a missing period to yearly) turns it red.
func TestParseMimoTokenPlanUsageYearlyWindow(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		wantWindow string
		wantReset  string
	}{
		{
			name:       "annual period maps to yearly (real max:year wire)",
			body:       `{"quota":{"total_credits":1000,"used_credits":350,"remaining_credits":650},"period":{"start_at":"2026-10-14 06:12:05","end_at":"2027-10-14 23:59:59"},"plan_code":"max:year","auto_renew":false}`,
			wantWindow: "yearly",
			wantReset:  "2027-10-14T23:59:59Z",
		},
		{
			name:       "monthly period stays monthly",
			body:       `{"quota":{"total_credits":1000,"used_credits":350,"remaining_credits":650},"period":{"start_at":"2026-12-01 00:00:00","end_at":"2027-01-01 00:00:00"}}`,
			wantWindow: "monthly",
			wantReset:  "2027-01-01T00:00:00Z",
		},
		{
			name:       "missing period keeps monthly without crashing",
			body:       `{"quota":{"total_credits":1000,"used_credits":350,"remaining_credits":650}}`,
			wantWindow: "monthly",
			wantReset:  "",
		},
		{
			name:       "start-only period keeps monthly",
			body:       `{"quota":{"total_credits":1000,"used_credits":350,"remaining_credits":650},"period":{"start_at":"2026-10-14 06:12:05"}}`,
			wantWindow: "monthly",
			wantReset:  "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			windows, note, err := parseMimoTokenPlanUsage([]byte(tc.body))
			if err != nil || note != "" {
				t.Fatalf("parse = (%v, %q, %v), want a clean answer", windows, note, err)
			}
			if len(windows) != 1 {
				t.Fatalf("windows = %d, want 1", len(windows))
			}
			got := windows[0]
			if got.Window != tc.wantWindow {
				t.Errorf("window = %q, want %q", got.Window, tc.wantWindow)
			}
			if got.Percent == nil || *got.Percent != 35 {
				t.Errorf("percent = %v, want 35", got.Percent)
			}
			if got.ResetsAt != tc.wantReset {
				t.Errorf("resetsAt = %q, want %q", got.ResetsAt, tc.wantReset)
			}
		})
	}
}

// TestMimoPlanWindow pins the duration threshold directly against the real
// space-separated wire shapes (tl2481 r2): 40 days or less is monthly, longer
// is yearly, and any unparseable or reversed pair falls back to monthly.
func TestMimoPlanWindow(t *testing.T) {
	cases := []struct {
		name           string
		startAt, endAt string
		want           string
	}{
		{"31-day monthly period", "2026-12-01 00:00:00", "2027-01-01 00:00:00", planWindowMonthly},
		{"exactly 40 days stays monthly", "2026-01-01 00:00:00", "2026-02-10 00:00:00", planWindowMonthly},
		{"41 days becomes yearly", "2026-01-01 00:00:00", "2026-02-11 00:00:00", planWindowYearly},
		{"annual period", "2026-10-14 06:12:05", "2027-10-14 23:59:59", planWindowYearly},
		{"missing both", "", "", planWindowMonthly},
		{"missing start", "", "2027-10-14 23:59:59", planWindowMonthly},
		{"missing end", "2026-10-14 06:12:05", "", planWindowMonthly},
		{"garbage period", "not-a-date", "2027-10-14 23:59:59", planWindowMonthly},
		{"reversed period", "2027-10-14 23:59:59", "2026-10-14 06:12:05", planWindowMonthly},
	}
	for _, tc := range cases {
		if got := mimoPlanWindow(tc.startAt, tc.endAt); got != tc.want {
			t.Errorf("%s: mimoPlanWindow(%q, %q) = %q, want %q", tc.name, tc.startAt, tc.endAt, got, tc.want)
		}
	}
}

// TestMimoPeriodInstant covers the zone-less UTC adapter directly: the REAL
// wire shape (space-separated, tl2481 r2) and the legacy T shapes pass through
// as RFC3339, garbage has no reset instant.
func TestMimoPeriodInstant(t *testing.T) {
	if got := mimoPeriodInstant("2027-01-01 00:00:00"); got != "2027-01-01T00:00:00Z" {
		t.Errorf("real wire (space-separated) = %q, want the RFC3339 normalization", got)
	}
	if got := mimoPeriodInstant("2027-01-01T00:00:00"); got != "2027-01-01T00:00:00Z" {
		t.Errorf("zone-less UTC (legacy T shape) = %q, want the RFC3339 normalization", got)
	}
	if got := mimoPeriodInstant("2027-01-01T00:00:00Z"); got != "2027-01-01T00:00:00Z" {
		t.Errorf("RFC3339 = %q, want passthrough", got)
	}
	if got := mimoPeriodInstant(" 2026-10-14 06:12:05 "); got != "2026-10-14T06:12:05Z" {
		t.Errorf("padded = %q, want trimmed normalization", got)
	}
	if got := mimoPeriodInstant(""); got != "" {
		t.Errorf("empty = %q, want empty", got)
	}
	if got := mimoPeriodInstant("garbage"); got != "" {
		t.Errorf("garbage = %q, want empty", got)
	}
}

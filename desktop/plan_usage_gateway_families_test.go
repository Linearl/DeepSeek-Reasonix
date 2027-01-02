package main

// tl2656 — the gateway plan list spans kimi, minimax and mimo next to the GLM
// coding plans. These tests pin, in order: the collectPlanSources family table
// (who joins, who stays out, whose credential is consulted), and the E2E wire
// against httptest stubs of each official endpoint — Bearer vs raw key auth,
// the per-family windows, the anonymous family-prefixed aliases, the
// no-entry/no-key degradations, and the GLM partial semantics untouched.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/planusage"
	"reasonix/internal/servepool"
)

func TestPlanUsageGatewayFamilySources(t *testing.T) {
	const unset = "GATEWAY_FAMILY_UNSET_KEY"
	for _, tc := range []struct {
		name, preset, base, family, endpoint string
	}{
		{"mimo token plan cn", "mimo-token-plan-cn", "https://token-plan-cn.xiaomimimo.com/v1", planFamilyMimo, mimoCnTokenPlanEndpoint},
		{"mimo token plan sgp", "mimo-token-plan-sgp", "https://token-plan-sgp.xiaomimimo.com/v1", planFamilyMimo, mimoSgpTokenPlanEndpoint},
		{"mimo token plan ams", "mimo-token-plan-ams", "https://token-plan-ams.xiaomimimo.com/v1", planFamilyMimo, mimoAmsTokenPlanEndpoint},
		{"mimo anthropic route", "mimo-token-plan-cn-anthropic", "https://token-plan-cn.xiaomimimo.com/anthropic", planFamilyMimo, mimoCnTokenPlanEndpoint},
		{"minimax cn", "minimax-cn-api", "https://api.minimaxi.com/v1", planFamilyMinimax, minimaxCnUsageEndpoint},
		{"minimax global", "minimax-global-api", "https://api.minimax.io/v1", planFamilyMinimax, minimaxGlobalUsageEndpoint},
		{"kimi coding plan", "kimi-coding-plan", "https://api.kimi.com/coding/", planFamilyKimi, kimiUsageEndpoint},
		{"glm coding plan cn", "glm-coding-plan-cn", "https://open.bigmodel.cn/api/coding/paas/v4", planFamilyZhipu, planusage.CnEndpoint},
	} {
		t.Run(tc.name+"-joins", func(t *testing.T) {
			entry := config.ProviderEntry{Name: tc.name, Kind: "openai", PresetID: tc.preset, BaseURL: tc.base, APIKeyEnv: "TEST_FAMILY_KEY"}
			lookups := 0
			got := collectPlanSources([]config.ProviderEntry{entry}, func(string) string {
				lookups++
				return "fixture-key"
			})
			if len(got) != 1 || lookups != 1 || got[0].Family != tc.family || got[0].Endpoint != tc.endpoint ||
				got[0].Key != "fixture-key" || !strings.HasPrefix(got[0].Identity, tc.name+"\x00") {
				t.Fatalf("sources %+v lookups %d, want one %s account on %s", got, lookups, tc.family, tc.endpoint)
			}
		})
	}
	for _, tc := range []struct {
		name, preset, base string
	}{
		{"mimo pay-as-you-go api host", "mimo-api", "https://api.xiaomimimo.com/v1"},
		{"mimo look-alike host", "mimo-token-plan-cn", "https://token-plan-cn.xiaomimimo.com.evil.example/v1"},
		{"minimax look-alike host", "minimax-cn-api", "https://api.minimaxi.com.evil.example/v1"},
		{"kimi plain api", "kimi-cn", "https://api.kimi.com/v1"},
		{"kimi coding on a foreign host", "kimi-coding-plan", "https://api.kimi.com.evil.example/coding/"},
		{"minimax plain api on a foreign host", "minimax-cn-api", "https://relay.example.com/v1"},
		{"non-plan brand", "deepseek-chat", "https://api.deepseek.com/v1"},
	} {
		t.Run(tc.name+"-stays-out", func(t *testing.T) {
			entry := config.ProviderEntry{Name: tc.name, Kind: "openai", PresetID: tc.preset, BaseURL: tc.base, APIKeyEnv: "DONT_RESOLVE_FAMILY"}
			lookups := 0
			got := collectPlanSources([]config.ProviderEntry{entry}, func(env string) string {
				lookups++
				t.Errorf("credential %q resolved for a non-plan entry", env)
				return ""
			})
			if len(got) != 0 || lookups != 0 {
				t.Fatalf("sources %+v lookups %d, want zero", got, lookups)
			}
		})
	}

	t.Run("relay override route never enumerates", func(t *testing.T) {
		entry := config.ProviderEntry{Name: "kimi-relay", Kind: "openai", PresetID: "kimi-coding-plan",
			BaseURL: "https://api.kimi.com/coding/", RequestURL: "https://relay.example.com/v1/chat/completions", APIKeyEnv: "DONT_RESOLVE_RELAY"}
		if got := collectPlanSources([]config.ProviderEntry{entry}, func(string) string { t.Fatal("relay credential resolved"); return "" }); len(got) != 0 {
			t.Fatalf("sources %+v, want zero", got)
		}
	})

	t.Run("unconfigured family contributes no entry and no lookup", func(t *testing.T) {
		glm := config.ProviderEntry{Name: "glm-plan", Kind: "openai", PresetID: "glm-coding-plan-cn",
			BaseURL: "https://open.bigmodel.cn/api/coding/paas/v4", APIKeyEnv: "TEST_GLM_ONLY"}
		lookups := 0
		got := collectPlanSources([]config.ProviderEntry{glm}, func(string) string { lookups++; return "k" })
		if len(got) != 1 || lookups != 1 || got[0].Family != planFamilyZhipu {
			t.Fatalf("glm-only config lost its account: %+v lookups %d", got, lookups)
		}
	})

	t.Run("configured family with an unresolvable key keeps the no-key entry", func(t *testing.T) {
		// Same contract as GLM: the entry shows up so the client can surface
		// the setup gap (code no_key), it never errors or crashes.
		entry := config.ProviderEntry{Name: "mimo-nokey", Kind: "openai", PresetID: "mimo-token-plan-cn",
			BaseURL: "https://token-plan-cn.xiaomimimo.com/v1", APIKeyEnv: unset}
		got := collectPlanSources([]config.ProviderEntry{entry}, func(string) string { return "" })
		if len(got) != 1 || got[0].Key != "" || got[0].Family != planFamilyMimo {
			t.Fatalf("sources %+v, want one empty-key mimo entry", got)
		}
	})
}

// gatewayStubTransport keeps the official endpoint URLs (so the allow-lists
// and route guards stay in play) and re-homes the connection onto the local
// httptest stub — the wire shape test never talks to a real provider host.
type gatewayStubTransport struct{ stub *url.URL }

func (t gatewayStubTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	u := *r.URL
	u.Scheme, u.Host = t.stub.Scheme, t.stub.Host
	req, err := http.NewRequest(r.Method, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header = r.Header.Clone()
	return http.DefaultTransport.RoundTrip(req)
}

func newGatewayFamilyStub(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/monitor/usage/quota/limit", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "sk-glm-raw" {
			t.Errorf("zhipu auth = %q, want the RAW key without a Bearer prefix", got)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"success":true,"msg":"ok","data":{"level":"advanced","limits":[
			{"type":"TOKENS_LIMIT","unit":3,"percentage":42.5,"nextResetTime":1893456000},
			{"type":"TOKENS_LIMIT","unit":6,"percentage":10.5,"nextResetTime":1896048000}]}}`))
	})
	mux.HandleFunc("/v1/platform/token_plan", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tp-cn-key" {
			t.Errorf("mimo auth = %q, want Bearer tp-cn-key", got)
		}
		w.Header().Set("Content-Type", "application/json")
		// Real wire shape (tl2481 r2): space-separated zone-less UTC instants.
		w.Write([]byte(`{"quota":{"total_credits":1000,"used_credits":420,"remaining_credits":580},
			"period":{"start_at":"2026-12-01 00:00:00","end_at":"2030-01-01 00:00:00"},
			"plan_code":"mimo-coding","auto_renew":false}`))
	})
	mux.HandleFunc("/v1/api/openplatform/coding_plan/remains", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer mm-cn-key" {
			t.Errorf("minimax auth = %q, want Bearer mm-cn-key", got)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"base_resp":{"status_code":0,"status_msg":"success"},"model_remains":[
			{"model_name":"general","current_interval_remaining_percent":72.0,"end_time":1893456000,
			 "current_weekly_status":1,"current_weekly_remaining_percent":88.0,"weekly_end_time":1896048000},
			{"model_name":"video","current_interval_remaining_percent":5.0}]}`))
	})
	mux.HandleFunc("/coding/v1/usages", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer kimi-key" {
			t.Errorf("kimi auth = %q, want Bearer kimi-key", got)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"limits":[{"detail":{"limit":1000,"remaining":580,"resetTime":"2030-01-01T00:00:00Z"}}],
			"usage":{"limit":400,"remaining":40,"resetTime":1893456000}}`))
	})
	stub := httptest.NewServer(mux)
	t.Cleanup(stub.Close)
	return stub
}

func gatewayFamilySnapshot(t *testing.T, gw *servepool.Gateway, token string) planusage.Snapshot {
	t.Helper()
	r := httptest.NewRequest("GET", "/provider-plan-usage", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	gw.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}
	var snapshot planusage.Snapshot
	if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil {
		t.Fatalf("decode %s: %v", w.Body.String(), err)
	}
	return snapshot
}

func accountByPrefix(t *testing.T, snapshot planusage.Snapshot, prefix string) planusage.Account {
	t.Helper()
	for _, a := range snapshot.Accounts {
		if strings.HasPrefix(a.Alias, prefix) {
			return a
		}
	}
	t.Fatalf("no account with alias prefix %q in %+v", prefix, snapshot.Accounts)
	return planusage.Account{}
}

// TestPlanUsageGatewayFamiliesEndToEnd runs the whole gateway chain — real
// user config, credential resolution, family dispatch, official wire shapes
// stubbed by httptest, aggregation — and pins: Bearer vs raw key auth, the
// per-family windows, the anonymous family-prefixed aliases, and GLM's
// partial semantics untouched next to the new families.
func TestPlanUsageGatewayFamiliesEndToEnd(t *testing.T) {
	isolatePlanUsageEnvironment(t)
	seedPlanUsageConfig(t, `
[[providers]]
name = "glm-plan"
kind = "openai"
preset_id = "glm-coding-plan-cn"
base_url = "https://open.bigmodel.cn/api/coding/paas/v4"
api_key_env = "GLM_PLAN_KEY"
model = "glm-4.6"

[[providers]]
name = "mimo-cn"
kind = "openai"
preset_id = "mimo-token-plan-cn"
base_url = "https://token-plan-cn.xiaomimimo.com/v1"
api_key_env = "MIMO_CN_KEY"
model = "mimo-v2.5-pro"

[[providers]]
name = "minimax-cn"
kind = "openai"
preset_id = "minimax-cn-api"
base_url = "https://api.minimaxi.com/v1"
api_key_env = "MINIMAX_CN_KEY"
model = "MiniMax-M2"

[[providers]]
name = "kimi-plan"
kind = "anthropic"
preset_id = "kimi-coding-plan"
base_url = "https://api.kimi.com/coding/"
api_key_env = "KIMI_CODING_KEY"
model = "kimi-coding"
`)
	t.Setenv("GLM_PLAN_KEY", "sk-glm-raw")
	t.Setenv("MIMO_CN_KEY", "tp-cn-key")
	t.Setenv("MINIMAX_CN_KEY", "mm-cn-key")
	t.Setenv("KIMI_CODING_KEY", "kimi-key")

	stub := newGatewayFamilyStub(t)
	stubURL, err := url.Parse(stub.URL)
	if err != nil {
		t.Fatal(err)
	}
	gw := servepool.NewGateway(nil, "pair")
	gw.SetPlanUsage(planusage.New("pair", planusage.Options{
		FamilyParsers: gatewayPlanFamilyParsers(),
		Transport:     gatewayStubTransport{stub: stubURL},
	}, gatewayPlanSources))

	snapshot := gatewayFamilySnapshot(t, gw, "pair")
	if len(snapshot.Accounts) != 4 {
		t.Fatalf("accounts = %d (%+v), want one per family", len(snapshot.Accounts), snapshot.Accounts)
	}

	expectWindows := map[string]map[string]float64{
		"glm-": {"five_hour": 42.5, "weekly": 10.5},
		// The stub period spans years → the tl2481 rule names the window
		// yearly (a monthly period would render monthly).
		"mimo-":    {"yearly": 42},
		"minimax-": {"five_hour": 28, "weekly": 12},
		"kimi-":    {"five_hour": 42, "weekly": 90},
	}
	for prefix, windows := range expectWindows {
		a := accountByPrefix(t, snapshot, prefix)
		if a.Status != "partial" || a.Freshness != "fresh" || a.Code != "" || len(a.Windows) != len(windows) {
			t.Fatalf("%s account %+v, want partial/fresh with %d windows", prefix, a, len(windows))
		}
		for _, w := range a.Windows {
			want, ok := windows[w.Kind]
			if !ok || w.UsedPercent == nil || *w.UsedPercent != want || w.RemainingPercent == nil || *w.RemainingPercent != 100-want {
				t.Fatalf("%s window %+v, want %s %v%% used", prefix, w, w.Kind, want)
			}
			if w.ResetAt == nil || w.ResetAt.Year() != 2030 {
				t.Fatalf("%s window %+v, want the 2030 reset instant", prefix, w)
			}
			if len(w.Unknown) != 1 || w.Unknown[0] != "amounts" {
				t.Fatalf("%s window unknown = %v, want only amounts (percent and reset are known)", prefix, w.Unknown)
			}
		}
	}

	// Anonymous alias 口径 (tl2611 保留)：别名只有 family 前缀 + HMAC，不含连接名、
	// 环境变量名或密钥。body 全文检索最敏感的字面量。
	body := func() string {
		r := httptest.NewRequest("GET", "/provider-plan-usage", nil)
		r.Header.Set("Authorization", "Bearer pair")
		w := httptest.NewRecorder()
		gw.ServeHTTP(w, r)
		return w.Body.String()
	}()
	for _, secret := range []string{"glm-plan", "mimo-cn", "minimax-cn", "kimi-plan",
		"GLM_PLAN_KEY", "MIMO_CN_KEY", "MINIMAX_CN_KEY", "KIMI_CODING_KEY",
		"sk-glm-raw", "tp-cn-key", "mm-cn-key", "kimi-key"} {
		if strings.Contains(body, secret) {
			t.Fatalf("wire leaks %q:\n%s", secret, body)
		}
	}
}

func TestPlanUsageGatewayFamilyWithoutCredentials(t *testing.T) {
	isolatePlanUsageEnvironment(t)
	// Only a GLM entry configured: no kimi/minimax/mimo entry may appear, and
	// the answer stays a clean 200 (未配凭据 → 无条目、不报错).
	seedPlanUsageConfig(t, `
[[providers]]
name = "glm-plan"
kind = "openai"
preset_id = "glm-coding-plan-cn"
base_url = "https://open.bigmodel.cn/api/coding/paas/v4"
api_key_env = "GLM_PLAN_KEY"
model = "glm-4.6"
`)
	t.Setenv("GLM_PLAN_KEY", "sk-glm-raw")
	stub := newGatewayFamilyStub(t)
	stubURL, err := url.Parse(stub.URL)
	if err != nil {
		t.Fatal(err)
	}
	gw := servepool.NewGateway(nil, "pair")
	gw.SetPlanUsage(planusage.New("pair", planusage.Options{
		FamilyParsers: gatewayPlanFamilyParsers(),
		Transport:     gatewayStubTransport{stub: stubURL},
	}, gatewayPlanSources))
	snapshot := gatewayFamilySnapshot(t, gw, "pair")
	if len(snapshot.Accounts) != 1 || !strings.HasPrefix(snapshot.Accounts[0].Alias, "glm-") {
		t.Fatalf("accounts %+v, want exactly the GLM account", snapshot.Accounts)
	}
}

func TestPlanUsageGatewayFamilyNoKeyEntry(t *testing.T) {
	isolatePlanUsageEnvironment(t)
	// A configured mimo token-plan entry whose key env is empty: the entry
	// stays listed with code no_key (the shared GLM setup-gap contract) and
	// the stub server must not be queried for it.
	stub := newGatewayFamilyStub(t)
	stubURL, err := url.Parse(stub.URL)
	if err != nil {
		t.Fatal(err)
	}
	seedPlanUsageConfig(t, `
[[providers]]
name = "mimo-cn"
kind = "openai"
preset_id = "mimo-token-plan-cn"
base_url = "https://token-plan-cn.xiaomimimo.com/v1"
api_key_env = "MIMO_CN_KEY"
model = "mimo-v2.5-pro"
`)
	t.Setenv("MIMO_CN_KEY", "")
	gw := servepool.NewGateway(nil, "pair")
	gw.SetPlanUsage(planusage.New("pair", planusage.Options{
		FamilyParsers: gatewayPlanFamilyParsers(),
		Transport:     gatewayStubTransport{stub: stubURL},
	}, gatewayPlanSources))
	snapshot := gatewayFamilySnapshot(t, gw, "pair")
	a := accountByPrefix(t, snapshot, "mimo-")
	if a.Code != "no_key" || a.Status != "unavailable" || len(a.Windows) != 0 {
		t.Fatalf("mimo account %+v, want the no-key setup gap with zero windows", a)
	}
}

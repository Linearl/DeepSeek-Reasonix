package main

import (
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/planusage"
	"reasonix/internal/servepool"
)

func TestPlanUsageGatewayProduct(t *testing.T) {
	const cn = "https://open.bigmodel.cn/api/"
	const global = "https://api.z.ai/api/"
	for _, tc := range []struct {
		name, preset, base, want string
	}{
		{"cn", "glm-coding-plan-cn", cn + "coding/paas/v4", planusage.CnEndpoint},
		{"cn-anthropic", "glm-coding-plan-cn-anthropic", cn + "anthropic", planusage.CnEndpoint},
		{"global", "zai-coding-plan-global", global + "coding/paas/v4", planusage.GlobalEndpoint},
		{"global-anthropic", "zai-coding-plan-global-anthropic", global + "anthropic", planusage.GlobalEndpoint},
		{"glm-coding-plan-cn", "", cn + "coding/paas/v4/", planusage.CnEndpoint},
		{"zai-coding-plan-global-anthropic", "", global + "anthropic", planusage.GlobalEndpoint},
		{"plain-cn", "glm-cn", cn + "paas/v4", ""},
		{"plain-global", "zai-global", global + "paas/v4", ""},
		{"plain-shared-route", "glm-cn", cn + "anthropic", ""},
		{"glm-cn", "", cn + "paas/v4", ""},
		{"glm-coding-plan-cn", "glm-cn", cn + "coding/paas/v4", ""},
		{"unknown", "", cn + "anthropic", ""},
		{"ordinary-route", "glm-coding-plan-cn", cn + "paas/v4", ""},
	} {
		t.Run(tc.name+"-"+tc.preset, func(t *testing.T) {
			entry := config.ProviderEntry{Name: tc.name, PresetID: tc.preset, BaseURL: tc.base, APIKeyEnv: "SYNTHETIC_PLAN"}
			lookups := 0
			got := collectPlanSources([]config.ProviderEntry{entry}, func(string) string {
				lookups++
				return "fixture"
			})
			if tc.want == "" {
				if len(got) != 0 || lookups != 0 {
					t.Fatal("non-plan provider reached credential resolution or the account list")
				}
			} else if len(got) != 1 || lookups != 1 || got[0].Endpoint != tc.want {
				t.Fatal("lost a coding plan or chose the wrong region")
			}
		})
	}
}

func TestPlanUsageGatewayGLMEntries(t *testing.T) {
	var providers []config.ProviderEntry
	for i := 0; i < 3; i++ {
		providers = append(providers, config.ProviderEntry{
			Name: fmt.Sprintf("synthetic-%d", i), Kind: "openai", PresetID: "glm-coding-plan-cn",
			BaseURL: "https://open.bigmodel.cn/api/coding/paas/v4", APIKeyEnv: fmt.Sprintf("TEST_GLM_%d", i), Model: "glm-4.6",
		})
	}
	wrong := providers[0]
	wrong.BaseURL = "https://open.bigmodel.cn.invalid/api/coding/paas/v4"
	wrong.APIKeyEnv = "DONT_RESOLVE"
	providers = append(providers, wrong)
	wrong.BaseURL = providers[0].BaseURL
	wrong.RequestURL = "https://open.bigmodel.cn/api/paas/v4/chat/completions"
	providers = append(providers, wrong)
	wrong.ChatURL, wrong.RequestURL = wrong.RequestURL, ""
	providers = append(providers, wrong)
	wrong.ChatURL = ""
	wrong.RequestURL = "https://example.invalid/api/coding/paas/v4/chat/completions"
	providers = append(providers, wrong)
	calls := 0
	got := collectPlanSources(providers, func(env string) string {
		calls++
		if env == "DONT_RESOLVE" {
			t.Fatal("untrusted endpoint triggered credential resolution")
		}
		return "synthetic-key-" + env
	})
	if len(got) != 3 || calls != 3 {
		t.Fatalf("sources %d lookups %d", len(got), calls)
	}
	for i, src := range got {
		if src.Endpoint != planusage.CnEndpoint || src.Key != "synthetic-key-"+providers[i].APIKeyEnv || !strings.HasPrefix(src.Identity, providers[i].Name+"\x00") {
			t.Errorf("account %d crossed", i)
		}
	}
}

func TestPlanUsageGatewayAdvertisesOnlyWithPermission(t *testing.T) {
	for _, deny := range []bool{false, true} {
		g := servepool.NewGateway(nil, "pair")
		configurePlanGateway(g, "pair", servepoolSettings{Enabled: true, DenyPlanUsage: deny})
		r := httptest.NewRequest("GET", "/capabilities", nil)
		r.Header.Set("Authorization", "Bearer pair")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != 200 || strings.Contains(w.Body.String(), "provider-plan-usage") == deny {
			t.Fatalf("deny=%t %d %s", deny, w.Code, w.Body.String())
		}
	}
}

func TestPlanUsageGatewaySettings(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		allow      bool
	}{
		{"legacy", `{"enabled":true,"port":2345}`, true},
		{"allowed", `{"enabled":true,"deny_plan_usage":false}`, true},
		{"denied", `{"enabled":true,"deny_plan_usage":true}`, false},
		{"string", `{"enabled":true,"deny_plan_usage":"true"}`, false},
		{"number", `{"deny_plan_usage":0,"enabled":true}`, false},
		{"null", `{"enabled":true,"deny_plan_usage":null}`, false},
		{"conflicting", `{"enabled":true,"deny_plan_usage":true,"deny_plan_usage":false}`, false},
		{"duplicate", `{"enabled":true,"deny_plan_usage":false,"DENY_PLAN_USAGE":false}`, false},
		{"invalid then allowed", `{"enabled":true,"deny_plan_usage":null,"deny_plan_usage":false}`, false},
		{"invalid ttl", `{"enabled":true,"deny_plan_usage":false,"plan_usage_ttl_seconds":"bad"}`, false},
		{"truncated", `{"enabled":true,`, false},
		{"not an object", `null`, false},
		{"missing", "", false},
		{"read error", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := t.TempDir()
			if tc.name != "read error" {
				path = filepath.Join(path, "servepool.json")
			}
			if tc.body != "" {
				if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			settings := readServePoolSettings(path)
			if tc.name == "legacy" && (!settings.Enabled || settings.Port != 2345) {
				t.Fatal("legacy gateway settings changed")
			}
			g := servepool.NewGateway(nil, "pair")
			configurePlanGateway(g, "pair", servepoolSettings{Enabled: true})
			configurePlanGateway(g, "pair", settings)
			get := func(route string) *httptest.ResponseRecorder {
				r := httptest.NewRequest("GET", route, nil)
				r.Header.Set("Authorization", "Bearer pair")
				w := httptest.NewRecorder()
				g.ServeHTTP(w, r)
				return w
			}
			caps := get("/capabilities")
			if caps.Code != 200 || strings.Contains(caps.Body.String(), "provider-plan-usage") != tc.allow {
				t.Fatalf("wrong capability decision %d %s", caps.Code, caps.Body.String())
			}
			if !tc.allow {
				w := get("/provider-plan-usage")
				if w.Code != 403 || !strings.Contains(w.Body.String(), "plan_usage_forbidden") {
					t.Fatalf("expected a policy refusal, got %d", w.Code)
				}
			}
		})
	}
}

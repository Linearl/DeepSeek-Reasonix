package main

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/planusage"
	"reasonix/internal/servepool"
)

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
		configurePlanGateway(g, "pair", servepoolSettings{DenyPlanUsage: deny})
		r := httptest.NewRequest("GET", "/capabilities", nil)
		r.Header.Set("Authorization", "Bearer pair")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != 200 || strings.Contains(w.Body.String(), "provider-plan-usage") == deny {
			t.Fatalf("deny=%t %d %s", deny, w.Code, w.Body.String())
		}
	}
}

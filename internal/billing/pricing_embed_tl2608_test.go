package billing

import (
	"strings"
	"testing"
)

// tl2608（包172）：Kimi K3 系在售四型号、MiniMax-M3（含 >512k 上下文分档行）、
// MiMo v2.6 系补入内置账本；Kimi Code Plan / MiniMax Token Plan / MiMo Token
// Plan 套餐等价行对到按量牌价。数值为官方牌价（元/百万 tokens，2026-12-30 核），
// 破坏即红：改数即红。
func TestOfficialCatalogEntriesCoverTL2608(t *testing.T) {
	type key struct{ provider, model, currency, band, mode string }
	byKey := map[key]CatalogEntry{}
	for _, e := range OfficialCatalogEntries() {
		byKey[key{e.Provider, e.Model, e.Currency, e.RateBand, e.BillingMode}] = e
	}
	want := []struct {
		provider, model, band, mode string
		cacheHit, input, output     float64
	}{
		// Kimi 开放平台牌价（payg）。
		{"kimi", "kimi-k3.2-flash", "", BillingModePAYG, 0.04, 2, 8},
		{"kimi", "kimi-k3.1-pro", "", BillingModePAYG, 1.3, 13, 68},
		{"kimi", "kimi-k3.1-pro-highspeed", "", BillingModePAYG, 1.3, 26, 136},
		{"kimi", "kimi-k3", "", BillingModePAYG, 2, 20, 100},
		// Kimi Code Plan 套餐等价行（套餐侧型号 id 指到开放平台牌价）。
		{"kimi", "k3.2-flash", "", BillingModeSubscriptionEquivalent, 0.04, 2, 8},
		{"kimi", "k3.1-pro", "", BillingModeSubscriptionEquivalent, 1.3, 13, 68},
		{"kimi", "k3.1-pro-highspeed", "", BillingModeSubscriptionEquivalent, 1.3, 26, 136},
		{"kimi", "k3", "", BillingModeSubscriptionEquivalent, 2, 20, 100},
		{"kimi", "k3-256k", "", BillingModeSubscriptionEquivalent, 2, 20, 100},
		{"kimi", "kimi-for-coding-highspeed", "", BillingModeSubscriptionEquivalent, 2.6, 13, 54},
		// MiniMax-M3 标准档 + 超长上下文档（>512k）分档行。
		{"minimax", "MiniMax-M3", "", BillingModePAYG, 0.42, 2.1, 8.4},
		{"minimax", "MiniMax-M3", "context_gt_512k", BillingModePAYG, 0.84, 4.2, 16.8},
		// MiniMax Token Plan 套餐等价行。
		{"minimax", "MiniMax-M4", "", BillingModeSubscriptionEquivalent, 0.30, 5, 20},
		{"minimax", "MiniMax-M3.1-Flash", "", BillingModeSubscriptionEquivalent, 0.10, 1, 4},
		// MiMo v2.6 系国内实时价（payg）与 Token Plan 等价行。
		{"mimo", "mimo-v2.6-pro", "", BillingModePAYG, 0.025, 3, 6},
		{"mimo", "mimo-v2.6-flash", "", BillingModePAYG, 0.02, 1, 2},
		{"mimo", "mimo-v2.6-pro-ultraspeed", "", BillingModePAYG, 0.25, 30, 60},
		{"mimo", "mimo-v2.6-pro", "", BillingModeSubscriptionEquivalent, 0.025, 3, 6},
		{"mimo", "mimo-v2.6-flash", "", BillingModeSubscriptionEquivalent, 0.02, 1, 2},
		{"mimo", "mimo-v2.6-pro-ultraspeed", "", BillingModeSubscriptionEquivalent, 0.25, 30, 60},
	}
	for _, w := range want {
		got, ok := byKey[key{w.provider, w.model, "CNY", w.band, w.mode}]
		if !ok {
			t.Fatalf("embedded catalog missing %s/%s band=%q mode=%s", w.provider, w.model, w.band, w.mode)
		}
		if got.CacheHit != w.cacheHit || got.Input != w.input || got.Output != w.output {
			t.Fatalf("%s/%s band=%q mode=%s card = %+v, want %.6g/%.6g/%.6g",
				w.provider, w.model, w.band, w.mode, RateCardFromCatalog(got), w.cacheHit, w.input, w.output)
		}
		if got.DocURL == "" || !strings.HasPrefix(got.DocURL, "https://") {
			t.Fatalf("%s/%s band=%q mode=%s docURL = %q, want official page", w.provider, w.model, w.band, w.mode, got.DocURL)
		}
		if !strings.Contains(got.Notes, "2026-12-30") {
			t.Fatalf("%s/%s band=%q mode=%s notes lack 核对日期: %q", w.provider, w.model, w.band, w.mode, got.Notes)
		}
		if got.Fingerprint == "" {
			t.Fatalf("%s/%s band=%q mode=%s fingerprint is empty", w.provider, w.model, w.band, w.mode)
		}
	}
}

// 取名语义：band 行（高峰、上下文分档）不可按型号名取到，只允许受信任的
// 分档解析；同型号 payg 与套餐等价行同价，取名先命中先写进账本的行。
func TestOfficialRateCardForTL2608Lookups(t *testing.T) {
	cases := []struct {
		provider, model         string
		cacheHit, input, output float64
	}{
		{"minimax", "MiniMax-M3", 0.42, 2.1, 8.4}, // 标准档，不是 >512k 分档行
		{"kimi", "kimi-k3.1-pro", 1.3, 13, 68},    // 开放平台 id
		{"kimi", "k3.1-pro", 1.3, 13, 68},         // Code Plan id 落套餐等价行
		{"kimi", "k3-256k", 2, 20, 100},           // K3 的 256K 变体对 K3 牌价
		{"kimi", "kimi-for-coding-highspeed", 2.6, 13, 54},
		{"mimo", "mimo-v2.6-pro", 0.025, 3, 6},
		{"mimo", "mimo-v2.6-flash", 0.02, 1, 2},
		{"mimo", "mimo-v2.6-pro-ultraspeed", 0.25, 30, 60},
	}
	for _, tc := range cases {
		card, ok := OfficialRateCardFor(tc.provider, tc.model, "CNY")
		if !ok {
			t.Fatalf("OfficialRateCardFor(%s, %s) not found", tc.provider, tc.model)
		}
		if card.Currency != "CNY" || card.CacheHit != tc.cacheHit || card.Input != tc.input || card.Output != tc.output {
			t.Fatalf("OfficialRateCardFor(%s, %s) = %+v, want %.6g/%.6g/%.6g CNY",
				tc.provider, tc.model, card, tc.cacheHit, tc.input, tc.output)
		}
	}
	// 账本没有的型号不得编价：kimi-for-coding 由 K2.8 Preview 提供，开放平台
	// 无其牌价（tl2608 记录，二期补）。
	if _, ok := OfficialRateCardFor("kimi", "kimi-for-coding", "CNY"); ok {
		t.Fatal("kimi-for-coding has no list price row yet and must not resolve")
	}
}

package config

import (
	"testing"

	"reasonix/internal/billing"
	"reasonix/internal/provider"
)

// tl2608 一期验收（价目半边）：价格只在安装预设时展开进连接配置，「刷新模型
// 列表」进来的型号没有配置价。本组用例全部手写连接配置（不经预设安装），
// 证明这些型号在计费时回查内置账本：MiMo 2.6 费用不再为 0，Kimi、MiniMax
// 在售型号按人民币牌价算出精确数值。破坏即红：去掉 officialCatalogPrice
// 回退（internal/config/billing.go / config.go）后本文件全红。

// 手写配置的型号按官方 host 识别厂商，回查内置账本取得牌价。
func TestTL2608RateCardFallbackForUnpricedConnections(t *testing.T) {
	cases := []struct {
		name                    string
		baseURL, model          string
		cacheHit, input, output float64
	}{
		{"mimo v2.6 pay-as-you-go", "https://api.xiaomimimo.com/v1", "mimo-v2.6-pro", 0.025, 3, 6},
		{"mimo token plan region", "https://token-plan-cn.xiaomimimo.com/v1", "mimo-v2.6-flash", 0.02, 1, 2},
		{"kimi open platform", "https://api.moonshot.cn/v1", "kimi-k3.1-pro", 1.3, 13, 68},
		{"kimi code plan", "https://api.kimi.com/coding/", "k3.1-pro", 1.3, 13, 68},
		{"minimax cn pay-as-you-go", "https://api.minimaxi.com/v1", "MiniMax-M3", 0.42, 2.1, 8.4},
		{"minimax cn token plan anthropic", "https://api.minimax.cn/anthropic/v1", "MiniMax-M4", 0.30, 5, 20},
		{"minimax global", "https://api.minimax.io/v1", "MiniMax-M3.1-Flash", 0.10, 1, 4},
	}
	for _, tc := range cases {
		e := &ProviderEntry{Name: "p", Kind: "openai", BaseURL: tc.baseURL, Models: []string{tc.model}, Model: tc.model}
		card := e.RateCardForModel(tc.model)
		if card.Currency != "CNY" {
			t.Fatalf("%s: currency = %q, want CNY", tc.name, card.Currency)
		}
		if card.CacheHit != tc.cacheHit || card.Input != tc.input || card.Output != tc.output {
			t.Fatalf("%s: card = %+v, want %.6g/%.6g/%.6g CNY", tc.name, card, tc.cacheHit, tc.input, tc.output)
		}
	}
}

// ResolveModel 在副本上钉价（事件带 Pricing 计费的来源），且不回写连接配置：
// 账本是使用时查询的来源，不落成配置快照（任务书 §4.3.4）。
func TestTL2608ResolveModelPinsCatalogPriceWithoutMutatingConfig(t *testing.T) {
	c := &Config{Providers: []ProviderEntry{{
		Name: "mimo", Kind: "openai", BaseURL: "https://api.xiaomimimo.com/v1",
		Models: []string{"mimo-v2.6-pro", "mimo-v2.6-flash"},
	}}}
	entry, ok := c.ResolveModel("mimo/mimo-v2.6-flash")
	if !ok {
		t.Fatal("ResolveModel failed")
	}
	if entry.Price == nil {
		t.Fatal("resolved entry has no price: refreshed model would bill 0")
	}
	if entry.Price.CacheHit != 0.02 || entry.Price.Input != 1 || entry.Price.Output != 2 || entry.Price.Currency != "CNY" {
		t.Fatalf("pinned price = %+v, want 0.02/1/2 CNY", entry.Price)
	}
	if c.Providers[0].Price != nil {
		t.Fatalf("config entry mutated: Price = %+v", c.Providers[0].Price)
	}
	if len(c.Providers[0].Prices) != 0 {
		t.Fatalf("config entry mutated: Prices = %+v", c.Providers[0].Prices)
	}
}

// 用户手工配置的价格永远优先，账本不覆盖。
func TestTL2608ConfiguredPriceWinsOverCatalog(t *testing.T) {
	custom := &provider.Pricing{CacheHit: 9, Input: 9, Output: 9, Currency: "USD"}
	e := &ProviderEntry{
		Name: "mimo", Kind: "openai", BaseURL: "https://api.xiaomimimo.com/v1",
		Models: []string{"mimo-v2.6-pro"}, Model: "mimo-v2.6-pro",
		Prices: map[string]*provider.Pricing{"mimo-v2.6-pro": custom},
	}
	card := e.RateCardForModel("mimo-v2.6-pro")
	if card.Currency != "USD" || card.CacheHit != 9 || card.Input != 9 || card.Output != 9 {
		t.Fatalf("custom price overridden by catalog: %+v", card)
	}
	entry, ok := (&Config{Providers: []ProviderEntry{*e}}).ResolveModel("mimo/mimo-v2.6-pro")
	if !ok || entry.Price == nil || entry.Price.Input != 9 || entry.Price.Currency != "USD" {
		t.Fatalf("ResolveModel did not keep custom price: ok=%v price=%+v", ok, entry.Price)
	}
}

// 假用量按人民币牌价算出的精确费用（元/百万 tokens × 用量）。
func TestTL2608ListPriceQuoteAmounts(t *testing.T) {
	cases := []struct {
		name                  string
		baseURL, model        string
		cacheHit, miss, compl int
		want                  string
	}{
		// kimi-k3.1-pro: 1.3×0.1 + 13×1 + 68×0.5 = 47.13
		{"kimi k3.1-pro", "https://api.moonshot.cn/v1", "kimi-k3.1-pro", 100_000, 1_000_000, 500_000, "47.13"},
		// MiniMax-M3 标准档: 0.42×0.2 + 2.1×1 + 8.4×0.5 = 6.384
		{"minimax M3", "https://api.minimaxi.com/v1", "MiniMax-M3", 200_000, 1_000_000, 500_000, "6.384"},
		// mimo-v2.6-pro: 0.025×0.2 + 3×1 + 6×0.5 = 6.005
		{"mimo v2.6 pro", "https://api.xiaomimimo.com/v1", "mimo-v2.6-pro", 200_000, 1_000_000, 500_000, "6.005"},
	}
	for _, tc := range cases {
		e := &ProviderEntry{Name: "p", Kind: "openai", BaseURL: tc.baseURL, Models: []string{tc.model}, Model: tc.model}
		card := e.RateCardForModel(tc.model)
		if card.Input == 0 && card.Output == 0 {
			t.Fatalf("%s: empty rate card", tc.name)
		}
		q := billing.BuildQuote(billing.QuoteInput{
			Usage: billing.UsageTokens{
				CacheHitTokens:   tc.cacheHit,
				CacheMissTokens:  tc.miss,
				CompletionTokens: tc.compl,
			},
			Rates:       card,
			BillingMode: billing.BillingModePAYG,
			ModelRef:    "p/" + tc.model,
		})
		if q.Original.Currency != "CNY" {
			t.Fatalf("%s: original currency = %q, want CNY", tc.name, q.Original.Currency)
		}
		if q.Original.Amount != tc.want {
			t.Fatalf("%s: amount = %s, want %s CNY", tc.name, q.Original.Amount, tc.want)
		}
	}
}

// 账本与官方 host 都对不上的型号维持既有语义：空卡（后续 partial_priced
// 记 0，task 1044），不因回退改动悄悄改变缺价行为。
func TestTL2608UnknownModelKeepsEmptyCard(t *testing.T) {
	e := &ProviderEntry{Name: "custom", Kind: "openai", BaseURL: "https://example.com/v1", Models: []string{"totally-custom"}, Model: "totally-custom"}
	card := e.RateCardForModel("totally-custom")
	if card.CacheHit != 0 || card.Input != 0 || card.Output != 0 {
		t.Fatalf("unknown model must keep the zero card, got %+v", card)
	}
	// 官方 host 上的未收录型号同样不编价。
	kimi := &ProviderEntry{Name: "kimi", Kind: "openai", BaseURL: "https://api.moonshot.cn/v1", Models: []string{"kimi-k2.8-preview"}, Model: "kimi-k2.8-preview"}
	if card := kimi.RateCardForModel("kimi-k2.8-preview"); card.Input != 0 || card.Output != 0 {
		t.Fatalf("unlisted kimi model must not invent a price, got %+v", card)
	}
}

package billing

import (
	"testing"
	"time"
)

// 20261223 现场（会话费用显示「多币种」）：会话在已计价的 USD 模型与无定价模型
// 之间切换后，无定价段（partial_priced，金额 0）按自动显示兜底带出 CNY 币种，
// 聚合时与 USD 段相冲突 → currency_buckets。零价段不代表价格表币种，应货币中立：
// 有价段决定币种，纯零会话才用兜底锚。
func TestZeroPricedSegmentIsCurrencyNeutral(t *testing.T) {
	at := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	usd := BuildQuote(QuoteInput{
		Usage:      UsageTokens{PromptTokens: 1_000_000, CompletionTokens: 100_000},
		Rates:      RateCard{Input: 0.3, Output: 1.2, Currency: "USD"},
		OccurredAt: at,
		ModelRef:   "deepseek/deepseek-flash",
	})
	zero := PartialPricedQuote(QuoteInput{
		Usage:      UsageTokens{PromptTokens: 100_000},
		OccurredAt: at.Add(time.Minute),
		ModelRef:   "minimax-cn-api/DeepSeek-Flash",
	}, "")
	for _, tc := range []struct {
		name   string
		quotes []CostQuote
	}{
		{"priced-then-zero", []CostQuote{usd, zero}},
		{"zero-then-priced", []CostQuote{zero, usd}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			total := AggregateQuotes(tc.quotes, "")
			if total.DisplayStatus == DisplayStatusBucketed || total.AggregateMode == AggregateModeCurrencyBuckets {
				t.Fatalf("zero-priced segment must not bucket a single-currency session: %+v", total)
			}
			if total.DisplayStatus != DisplayStatusPartialPriced {
				t.Fatalf("display status = %q, want partial_priced", total.DisplayStatus)
			}
			if total.Selected == nil || total.Selected.Currency != "USD" || total.Selected.Amount != usd.Original.Amount {
				t.Fatalf("selected = %+v, want the USD priced total %s", total.Selected, usd.Original.Amount)
			}
			if total.Original.Currency != "USD" || total.Original.Amount != usd.Original.Amount || len(total.OriginalTotals) != 0 {
				t.Fatalf("original = %+v totals = %+v, want one USD total", total.Original, total.OriginalTotals)
			}
			if total.PartialPricedCount != 1 {
				t.Fatalf("partial priced count = %d, want 1", total.PartialPricedCount)
			}
		})
	}
}

func TestZeroPricedOnlySessionAnchors(t *testing.T) {
	at := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	zero := PartialPricedQuote(QuoteInput{
		Usage:      UsageTokens{PromptTokens: 100_000},
		OccurredAt: at,
		ModelRef:   "minimax-cn-api/DeepSeek-Flash",
	}, "")
	total := AggregateQuotes([]CostQuote{zero}, "")
	if total.DisplayStatus != DisplayStatusPartialPriced {
		t.Fatalf("status = %q, want partial_priced", total.DisplayStatus)
	}
	if total.Selected == nil || !total.Selected.IsZero() || total.Selected.Currency != "CNY" {
		t.Fatalf("selected = %+v, want CNY zero", total.Selected)
	}
	// An explicit display currency still wins for a zero-only session.
	totalUSD := AggregateQuotes([]CostQuote{zero}, "USD")
	if totalUSD.Selected == nil || totalUSD.Selected.Currency != "USD" || !totalUSD.Selected.IsZero() {
		t.Fatalf("display USD: selected = %+v, want USD zero", totalUSD.Selected)
	}
}

// Genuine multi-currency sessions (two priced price books) still bucket.
func TestGenuineMixedCurrencyStillBuckets(t *testing.T) {
	at := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	usd := BuildQuote(QuoteInput{Usage: UsageTokens{PromptTokens: 1_000_000}, Rates: RateCard{Input: 1, Currency: "USD"}, OccurredAt: at})
	cny := BuildQuote(QuoteInput{Usage: UsageTokens{PromptTokens: 1_000_000}, Rates: RateCard{Input: 1, Currency: "CNY"}, OccurredAt: at})
	total := AggregateQuotes([]CostQuote{usd, cny}, "")
	if total.DisplayStatus != DisplayStatusBucketed || total.AggregateMode != AggregateModeCurrencyBuckets {
		t.Fatalf("priced mixed currencies must bucket: %+v", total)
	}
}

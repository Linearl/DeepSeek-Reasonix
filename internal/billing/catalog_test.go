package billing

import (
	"testing"
	"time"
)

func TestResolveDeepSeekScheduledRateBoundaries(t *testing.T) {
	anchor := RateCard{CacheHit: 0.10, Input: 3, Output: 9, Currency: "CNY"}
	tests := []struct {
		name string
		at   string
		band string
		want RateCard
	}{
		{name: "legacy before cutover", at: "2026-08-16T15:59:59Z", want: RateCard{CacheHit: 0.02, Input: 1, Output: 2, Currency: "CNY"}},
		{name: "cutover off peak", at: "2026-08-16T16:00:00Z", band: RateBandOffPeak, want: RateCard{CacheHit: 0.05, Input: 1.5, Output: 4.5, Currency: "CNY"}},
		{name: "before morning peak", at: "2026-08-17T00:59:59Z", band: RateBandOffPeak, want: RateCard{CacheHit: 0.05, Input: 1.5, Output: 4.5, Currency: "CNY"}},
		{name: "morning peak begins", at: "2026-08-17T01:00:00Z", band: RateBandPeak, want: anchor},
		{name: "morning peak ends", at: "2026-08-17T04:00:00Z", band: RateBandOffPeak, want: RateCard{CacheHit: 0.05, Input: 1.5, Output: 4.5, Currency: "CNY"}},
		{name: "afternoon peak begins", at: "2026-08-17T06:00:00Z", band: RateBandPeak, want: anchor},
		{name: "afternoon peak ends", at: "2026-08-17T10:00:00Z", band: RateBandOffPeak, want: RateCard{CacheHit: 0.05, Input: 1.5, Output: 4.5, Currency: "CNY"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			at, err := time.Parse(time.RFC3339, tc.at)
			if err != nil {
				t.Fatal(err)
			}
			if !MatchesScheduleAnchor("deepseek", "deepseek-v4-flash", ScheduleDeepSeekV4August2026, anchor) {
				t.Fatal("current peak anchor was not recognized")
			}
			got, ok := ResolveScheduledRate("deepseek", "deepseek-v4-flash", "CNY", BillingModePAYG, ScheduleDeepSeekV4August2026, at)
			if !ok || got.RateBand != tc.band || got.Card != tc.want {
				t.Fatalf("resolved = %+v, ok=%v; want band=%q card=%+v", got, ok, tc.band, tc.want)
			}
		})
	}
}

func TestDeepSeekRateBandWeekendIsAlwaysOffPeak(t *testing.T) {
	tests := []struct {
		name string
		at   time.Time
	}{
		// Saturday and Sunday peak-window clock times must remain off-peak.
		{"saturday_morning_window", time.Date(2026, 8, 22, 1, 30, 0, 0, time.UTC)},
		{"sunday_afternoon_window", time.Date(2026, 8, 23, 7, 0, 0, 0, time.UTC)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := DeepSeekRateBand(tc.at); got != RateBandOffPeak {
				t.Fatalf("DeepSeekRateBand(%s) = %q, want %q", tc.at, got, RateBandOffPeak)
			}
		})
	}
}

func TestDeepSeekRateBandChinesePublicHolidaysAreOffPeak(t *testing.T) {
	tests := []struct {
		name string
		at   time.Time
	}{
		// National Day Thursday 2026-10-01 inside the morning peak window
		// (Beijing 10:00).
		{"national_day_morning_window", time.Date(2026, 10, 1, 2, 0, 0, 0, time.UTC)},
		// Mid-Autumn Friday 2026-09-25 inside the afternoon peak window
		// (Beijing 15:00).
		{"mid_autumn_afternoon_window", time.Date(2026, 9, 25, 7, 0, 0, 0, time.UTC)},
		// Spring Festival Monday 2026-02-17 (正月初一) inside the morning peak
		// window (Beijing 09:30).
		{"spring_festival_first_day", time.Date(2026, 2, 17, 1, 30, 0, 0, time.UTC)},
		// The Beijing evening before a holiday starts (09-24 20:00 local) is a
		// plain Thursday night and stays off-peak through the window rule.
		{"night_before_holiday", time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := DeepSeekRateBand(tc.at); got != RateBandOffPeak {
				t.Fatalf("DeepSeekRateBand(%s) = %q, want %q", tc.at, got, RateBandOffPeak)
			}
		})
	}
}

func TestDeepSeekRateBandMakeupWorkdayWeekendStaysOffPeak(t *testing.T) {
	// 2026-10-10 is the National Day make-up workday (a Saturday): the pricing
	// page keys off calendar weekends, so it still bills off-peak.
	at := time.Date(2026, 10, 10, 2, 0, 0, 0, time.UTC)
	if got := DeepSeekRateBand(at); got != RateBandOffPeak {
		t.Fatalf("DeepSeekRateBand(%s) = %q, want %q", at, got, RateBandOffPeak)
	}
}

// tl1922 (Cost-D): 2027 PRC statutory holidays (国办发明电〔2026〕10 号) must bill
// off-peak (1x) during weekday peak windows, make-up workdays must NOT enter the
// statutory-holiday table (still off-peak 1x via weekend rule), and ordinary 2027
// weekdays must still bill peak (2x).
func TestDeepSeekRateBand2027HolidaysAndMakeupWorkdays(t *testing.T) {
	holidays := []struct {
		name string
		at   time.Time
	}{
		{"new_year_friday_morning", time.Date(2027, 1, 1, 2, 0, 0, 0, time.UTC)},
		{"spring_festival_eve_friday", time.Date(2027, 2, 5, 2, 0, 0, 0, time.UTC)},
		{"spring_festival_day3_monday", time.Date(2027, 2, 8, 7, 0, 0, 0, time.UTC)},
		{"spring_festival_day4_tuesday", time.Date(2027, 2, 9, 2, 0, 0, 0, time.UTC)},
		{"qingming_monday", time.Date(2027, 4, 5, 2, 0, 0, 0, time.UTC)},
		{"labor_day_saturday", time.Date(2027, 5, 1, 2, 0, 0, 0, time.UTC)},
		{"dragon_boat_wednesday", time.Date(2027, 6, 9, 2, 0, 0, 0, time.UTC)},
		{"mid_autumn_wednesday", time.Date(2027, 9, 15, 7, 0, 0, 0, time.UTC)},
		{"national_day_friday", time.Date(2027, 10, 1, 2, 0, 0, 0, time.UTC)},
	}
	for _, tc := range holidays {
		t.Run(tc.name, func(t *testing.T) {
			if got := DeepSeekRateBand(tc.at); got != RateBandOffPeak {
				t.Fatalf("DeepSeekRateBand(%s) = %q, want %q", tc.at, got, RateBandOffPeak)
			}
		})
	}

	// Make-up workdays (调休补班日) must never be registered in chineseStatutoryHolidays.
	makeupDates := []string{"2027-01-31", "2027-02-14", "2027-05-08", "2027-09-26", "2027-10-09"}
	for _, d := range makeupDates {
		if _, listed := chineseStatutoryHolidays[d]; listed {
			t.Fatalf("make-up workday %s must not be listed in chineseStatutoryHolidays", d)
		}
		parsed, err := time.Parse("2006-01-02", d)
		if err != nil {
			t.Fatalf("parse %s: %v", d, err)
		}
		// Calendar weekend keeps DeepSeek off-peak (1x) in Beijing 10:00 window.
		at := time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 2, 0, 0, 0, time.UTC)
		if got := DeepSeekRateBand(at); got != RateBandOffPeak {
			t.Fatalf("make-up weekend %s DeepSeekRateBand = %q, want %q", d, got, RateBandOffPeak)
		}
	}

	// Ordinary 2027 weekday inside peak window still bills peak (2x).
	ordinaryWeekday := time.Date(2027, 1, 4, 2, 0, 0, 0, time.UTC) // Monday Beijing 10:00
	if got := DeepSeekRateBand(ordinaryWeekday); got != RateBandPeak {
		t.Fatalf("ordinary 2027 weekday %s DeepSeekRateBand = %q, want %q", ordinaryWeekday, got, RateBandPeak)
	}

	// End-to-end quote check: 2027-01-01 (off-peak 1x) bills exactly half of 2027-01-04 (peak 2x).
	usage := UsageTokens{CacheHitTokens: 1_000_000, CacheMissTokens: 1_000_000, CompletionTokens: 1_000_000}
	anchor := RateCard{CacheHit: 0.04, Input: 2, Output: 8, Currency: "CNY"}
	qHoliday := BuildQuote(QuoteInput{
		Usage: usage, Rates: anchor, OccurredAt: time.Date(2027, 1, 1, 2, 0, 0, 0, time.UTC),
		ProviderKind: "deepseek", ModelID: "deepseek-v4-flash", ScheduleID: ScheduleDeepSeekV4Flash2026September,
		BillingMode: BillingModePAYG,
	})
	qWeekday := BuildQuote(QuoteInput{
		Usage: usage, Rates: anchor, OccurredAt: ordinaryWeekday,
		ProviderKind: "deepseek", ModelID: "deepseek-v4-flash", ScheduleID: ScheduleDeepSeekV4Flash2026September,
		BillingMode: BillingModePAYG,
	})
	if qHoliday.RateBand != RateBandOffPeak || qHoliday.Original.Amount != "5.02" {
		t.Fatalf("2027-01-01 quote = %+v, want off_peak amount 5.02", qHoliday)
	}
	if qWeekday.RateBand != RateBandPeak || qWeekday.Original.Amount != "10.04" {
		t.Fatalf("2027-01-04 quote = %+v, want peak amount 10.04", qWeekday)
	}
}

func TestDeepSeekRateBandOrdinaryWeekdayStillPeaks(t *testing.T) {
	// Control: a normal weekday inside both peak windows keeps billing peak.
	for _, at := range []time.Time{
		time.Date(2026, 9, 24, 1, 0, 0, 0, time.UTC),   // Beijing 09:00
		time.Date(2026, 10, 13, 9, 59, 0, 0, time.UTC), // Beijing 17:59
	} {
		if got := DeepSeekRateBand(at); got != RateBandPeak {
			t.Fatalf("DeepSeekRateBand(%s) = %q, want %q", at, got, RateBandPeak)
		}
	}
}

func TestBuildQuoteScheduledRateUsesMatchingPeerBand(t *testing.T) {
	at := time.Date(2026, 8, 17, 0, 0, 0, 0, time.UTC)
	q := BuildQuote(QuoteInput{
		Usage:      UsageTokens{CacheHitTokens: 1_000_000, CacheMissTokens: 1_000_000, CompletionTokens: 1_000_000},
		Rates:      RateCard{CacheHit: 0.10, Input: 3, Output: 9, Currency: "CNY"},
		OccurredAt: at, DisplayCurrency: "USD", BillingMode: BillingModePAYG,
		ProviderKind: "deepseek", ModelID: "deepseek-v4-flash", ScheduleID: ScheduleDeepSeekV4August2026,
	})
	if q.RateBand != RateBandOffPeak || q.Original.Amount != "6.05" || q.RatedAt != at.Format(time.RFC3339Nano) {
		t.Fatalf("quote = %+v", q)
	}
	if q.Selected == nil || q.Selected.Currency != "USD" || q.Selected.Amount != "0.887" {
		t.Fatalf("USD peer valuation = %+v", q.Selected)
	}
	peak := BuildQuote(QuoteInput{
		Usage:        UsageTokens{PromptTokens: 1_000_000},
		Rates:        RateCard{CacheHit: 0.10, Input: 3, Output: 9, Currency: "CNY"},
		OccurredAt:   time.Date(2026, 8, 17, 1, 0, 0, 0, time.UTC),
		ProviderKind: "deepseek", ModelID: "deepseek-v4-flash", ScheduleID: ScheduleDeepSeekV4August2026,
	})
	if peak.RateBand != RateBandPeak || peak.Original.Amount != "3" || peak.PricingFingerprint == q.PricingFingerprint {
		t.Fatalf("peak quote = %+v", peak)
	}
}

func TestBuildQuoteChinesePublicHolidayBillsOffPeak(t *testing.T) {
	// Task 10724 acceptance: a request stamped inside the National Day
	// holiday (Beijing 2026-10-01 10:00, which is the weekday morning peak
	// window) prices through the off-peak band, and the money actually
	// differs from the same input on an ordinary weekday — the holiday table
	// must reach billing, not just the band selector.
	usage := UsageTokens{CacheHitTokens: 1_000_000, CacheMissTokens: 1_000_000, CompletionTokens: 1_000_000}
	rates := RateCard{CacheHit: 0.10, Input: 3, Output: 9, Currency: "CNY"}
	holiday := BuildQuote(QuoteInput{
		Usage: usage, Rates: rates,
		OccurredAt:   time.Date(2026, 10, 1, 2, 0, 0, 0, time.UTC),
		ProviderKind: "deepseek", ModelID: "deepseek-v4-flash", ScheduleID: ScheduleDeepSeekV4August2026,
		BillingMode: BillingModePAYG,
	})
	if holiday.RateBand != RateBandOffPeak {
		t.Fatalf("holiday quote band = %q, want off-peak (%+v)", holiday.RateBand, holiday)
	}
	weekday := BuildQuote(QuoteInput{
		Usage: usage, Rates: rates,
		OccurredAt:   time.Date(2026, 10, 14, 2, 0, 0, 0, time.UTC), // plain Wednesday, same Beijing 10:00
		ProviderKind: "deepseek", ModelID: "deepseek-v4-flash", ScheduleID: ScheduleDeepSeekV4August2026,
		BillingMode: BillingModePAYG,
	})
	if weekday.RateBand != RateBandPeak {
		t.Fatalf("control weekday band = %q, want peak (%+v)", weekday.RateBand, weekday)
	}
	if holiday.Original.Amount == weekday.Original.Amount {
		t.Fatalf("holiday and weekday quotes bill the same amount %q — the holiday table is not reaching pricing", holiday.Original.Amount)
	}
}

func TestDeepSeekScheduledRatesAllModelsCurrenciesAndTokenClasses(t *testing.T) {
	type priceSet struct {
		model, currency   string
		anchor, peak, off RateCard
	}
	sets := []priceSet{
		{"deepseek-v4-flash", "CNY", RateCard{0.10, 3, 9, "CNY"}, RateCard{0.10, 3, 9, "CNY"}, RateCard{0.05, 1.5, 4.5, "CNY"}},
		{"deepseek-v4-flash-vision-exp", "CNY", RateCard{0.10, 3, 9, "CNY"}, RateCard{0.10, 3, 9, "CNY"}, RateCard{0.05, 1.5, 4.5, "CNY"}},
		{"deepseek-v4-pro", "CNY", RateCard{0.30, 9, 27, "CNY"}, RateCard{0.30, 9, 27, "CNY"}, RateCard{0.15, 4.5, 13.5, "CNY"}},
		{"deepseek-v4-flash", "USD", RateCard{0.014, 0.44, 1.32, "USD"}, RateCard{0.014, 0.44, 1.32, "USD"}, RateCard{0.007, 0.22, 0.66, "USD"}},
		{"deepseek-v4-flash-vision-exp", "USD", RateCard{0.014, 0.44, 1.32, "USD"}, RateCard{0.014, 0.44, 1.32, "USD"}, RateCard{0.007, 0.22, 0.66, "USD"}},
		{"deepseek-v4-pro", "USD", RateCard{0.044, 1.32, 3.96, "USD"}, RateCard{0.044, 1.32, 3.96, "USD"}, RateCard{0.022, 0.66, 1.98, "USD"}},
	}
	bands := []struct {
		name string
		at   time.Time
		band string
		pick func(priceSet) RateCard
	}{
		{"peak", time.Date(2026, 8, 18, 6, 0, 0, 0, time.UTC), RateBandPeak, func(s priceSet) RateCard { return s.peak }},
		{"off_peak_cross_utc_day", time.Date(2026, 8, 18, 23, 30, 0, 0, time.UTC), RateBandOffPeak, func(s priceSet) RateCard { return s.off }},
	}
	usageClasses := []struct {
		name string
		use  UsageTokens
		rate func(RateCard) float64
	}{
		{"cache_hit", UsageTokens{PromptTokens: 1_000_000, CacheHitTokens: 1_000_000}, func(r RateCard) float64 { return r.CacheHit }},
		{"cache_miss", UsageTokens{PromptTokens: 1_000_000, CacheMissTokens: 1_000_000}, func(r RateCard) float64 { return r.Input }},
		{"output", UsageTokens{CompletionTokens: 1_000_000}, func(r RateCard) float64 { return r.Output }},
	}
	for _, set := range sets {
		for _, band := range bands {
			for _, class := range usageClasses {
				name := set.model + "/" + set.currency + "/" + band.name + "/" + class.name
				t.Run(name, func(t *testing.T) {
					q := BuildQuote(QuoteInput{
						Usage: class.use, Rates: set.anchor, OccurredAt: band.at,
						ProviderKind: "deepseek", ModelID: set.model, BillingMode: BillingModePAYG,
						ScheduleID: ScheduleDeepSeekV4August2026,
					})
					wantCard := band.pick(set)
					if q.RateBand != band.band || q.Original.Float64() != class.rate(wantCard) {
						t.Fatalf("quote = %+v, want band=%s amount=%v", q, band.band, class.rate(wantCard))
					}
				})
			}
		}
	}
}

func TestScheduledPricingRequiresExactAnchor(t *testing.T) {
	q := BuildQuote(QuoteInput{
		Usage:        UsageTokens{PromptTokens: 1_000_000},
		Rates:        RateCard{Input: 99, Currency: "CNY"},
		OccurredAt:   time.Date(2026, 8, 17, 0, 0, 0, 0, time.UTC),
		ProviderKind: "deepseek", ModelID: "deepseek-v4-flash", ScheduleID: ScheduleDeepSeekV4August2026,
	})
	if q.RateBand != "" || q.RatedAt != "" || q.Original.Amount != "99" {
		t.Fatalf("custom quote was scheduled: %+v", q)
	}
}

func TestStaticOffPeakLookalikeDoesNotGainOfficialValuation(t *testing.T) {
	q := BuildQuote(QuoteInput{
		Usage:        UsageTokens{PromptTokens: 1_000_000},
		Rates:        RateCard{CacheHit: 0.05, Input: 1.5, Output: 4.5, Currency: "CNY"},
		OccurredAt:   time.Date(2026, 8, 17, 0, 0, 0, 0, time.UTC),
		ProviderKind: "deepseek", ModelID: "deepseek-v4-flash",
	})
	if q.RateBand != "" || q.RatedAt != "" || q.Original.Amount != "1.5" {
		t.Fatalf("static quote = %+v", q)
	}
	if _, ok := q.Valuations["USD"]; ok {
		t.Fatalf("static off-peak lookalike gained official valuation: %+v", q.Valuations)
	}
}

func TestScheduledPricingBeforeCutoverUsesHistoricalFingerprint(t *testing.T) {
	legacy := RateCard{CacheHit: 0.02, Input: 1, Output: 2, Currency: "CNY"}
	at := time.Date(2026, 8, 16, 15, 59, 59, 0, time.UTC)
	q := BuildQuote(QuoteInput{
		Usage:      UsageTokens{PromptTokens: 1_000_000},
		Rates:      RateCard{CacheHit: 0.10, Input: 3, Output: 9, Currency: "CNY"},
		OccurredAt: at, ProviderKind: "deepseek", ModelID: "deepseek-v4-flash",
		ScheduleID: ScheduleDeepSeekV4August2026, PricingFingerprint: "caller-fingerprint",
	})
	if q.RateBand != "" || q.RatedAt != at.Format(time.RFC3339Nano) || q.Original.Amount != "1" {
		t.Fatalf("legacy quote = %+v", q)
	}
	if q.PricingFingerprint != PricingFingerprint(legacy) {
		t.Fatalf("fingerprint = %q, want historical rate fingerprint", q.PricingFingerprint)
	}
}

// A model can appear in several price schedules once the vendor reprices it, and each
// schedule must resolve to its own numbers. This is the test that would have caught the
// V4.1 near-miss: for four attempts, `lookupCatalogIn` accepted a scheduleID and ignored
// it, so asking for the August row could return the September one — silent, because both
// rows are well-formed and the only symptom was a wrong quote.
func TestSchedulesResolveIndependentlyForTheSameModel(t *testing.T) {
	model := "deepseek-v4-flash"
	augustAt := time.Date(2026, 8, 18, 6, 0, 0, 0, time.UTC)
	septemberAt := time.Date(2026, 9, 15, 6, 0, 0, 0, time.UTC) // a weekday: weekends price off-peak

	cases := []struct {
		name       string
		scheduleID string
		at         time.Time
		currency   string
		want       RateCard
	}{
		{"august/cny", ScheduleDeepSeekV4August2026, augustAt, "CNY", RateCard{0.10, 3, 9, "CNY"}},
		{"august/usd", ScheduleDeepSeekV4August2026, augustAt, "USD", RateCard{0.014, 0.44, 1.32, "USD"}},
		{"september/cny", ScheduleDeepSeekV4Flash2026September, septemberAt, "CNY", RateCard{0.04, 2, 8, "CNY"}},
		{"september/usd", ScheduleDeepSeekV4Flash2026September, septemberAt, "USD", RateCard{0.006, 0.3, 1.2, "USD"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resolved, ok := ResolveScheduledRate("deepseek", model, tc.currency, BillingModePAYG, tc.scheduleID, tc.at)
			if !ok {
				t.Fatalf("%s did not resolve", tc.scheduleID)
			}
			if resolved.RateBand != RateBandPeak {
				t.Fatalf("band = %q, want peak", resolved.RateBand)
			}
			if resolved.Card.Currency != tc.want.Currency || resolved.Card.CacheHit != tc.want.CacheHit ||
				resolved.Card.Input != tc.want.Input || resolved.Card.Output != tc.want.Output {
				t.Fatalf("card = %+v, want %+v", resolved.Card, tc.want)
			}
			// The schedule-blind lookup must agree with the named one here: with two rows
			// for the same model and currency, a lookup that ignores the schedule would
			// return whichever sits first.
			entry, ok := lookupCatalogIn(tc.scheduleID, "deepseek", model, tc.currency, BillingModePAYG)
			if !ok || entry.ScheduleID != tc.scheduleID {
				t.Fatalf("lookupIn(%s) = %q (ok=%v), want that schedule", tc.scheduleID, entry.ScheduleID, ok)
			}
			if entry.CacheHit != tc.want.CacheHit || entry.Input != tc.want.Input || entry.Output != tc.want.Output {
				t.Fatalf("lookupIn(%s) card = %+v, want %+v", tc.scheduleID, entry, tc.want)
			}
		})
	}
}

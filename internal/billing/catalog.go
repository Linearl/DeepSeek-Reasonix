package billing

import (
	"strings"
	"time"
)

const (
	ScheduleDeepSeekV4August2026 = "deepseek-v4-2026-08-17"
	// ScheduleDeepSeekV4Flash2026September is the 2026-09-10 Flash price cut.
	ScheduleDeepSeekV4Flash2026September = "deepseek-v4-2026-09-10"
	RateBandPeak                         = "peak"
	RateBandOffPeak                      = "off_peak"
	RateBandMixed                        = "mixed"
)

var deepSeekV4August2026EffectiveAt = time.Date(2026, time.August, 16, 16, 0, 0, 0, time.UTC)

// deepSeekV4Flash2026SeptemberEffectiveAt is 2026-09-10 12:00 Beijing time.
var deepSeekV4Flash2026SeptemberEffectiveAt = time.Date(2026, time.September, 10, 4, 0, 0, 0, time.UTC)

// CatalogEntry is one official list price for a model in a billing currency.
type CatalogEntry struct {
	Provider      string // deepseek | longcat | mimo | minimax | glm | kimi (tl2224/tl2608)
	Model         string
	Currency      string // ISO billing currency for this row
	CacheHit      float64
	Input         float64
	Output        float64
	ScheduleID    string
	RateBand      string // peak | off_peak | context_gt_512k (tl2608 context tier); empty for static or legacy rows
	EffectiveFrom time.Time
	EffectiveTo   time.Time
	DocURL        string
	BillingMode   string // payg | subscription_equivalent
	Notes         string
	Fingerprint   string // filled by OfficialCatalog
}

// ResolvedRate is the occurrence-time rate selected from an official schedule.
type ResolvedRate struct {
	Card       RateCard
	RateBand   string
	ScheduleID string
	OccurredAt time.Time
}

const (
	DocDeepSeekPricing   = "https://api-docs.deepseek.com/quick_start/pricing"
	DocLongCatPricingUSD = "https://longcat.chat/platform/docs/Pricing/LongCat-2.0.html"
	DocLongCatPricingCNY = "https://longcat.chat/platform/docs/zh/pricing/long-cat-2.0"
	DocMiMoPAYG          = "https://mimo.mi.com/docs/price/pay-as-you-go"
	DocMiMoTokenPlan     = "https://platform.xiaomimimo.com/token-plan"
)

// OfficialCatalog is the built-in price book. DeepSeek's scheduled rows use
// exact UTC instants so historical quote fixtures do not depend on host locale.
func OfficialCatalog() []CatalogEntry {
	cutover := deepSeekV4August2026EffectiveAt
	entries := []CatalogEntry{
		// Current DeepSeek V4 regional tables. Peak rows are the persisted config
		// anchors; occurrence-time resolution substitutes off-peak rows.
		{Provider: "deepseek", Model: "deepseek-v4-flash", Currency: "CNY", CacheHit: 0.10, Input: 3, Output: 9, ScheduleID: ScheduleDeepSeekV4August2026, RateBand: RateBandPeak, EffectiveFrom: cutover, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-flash", Currency: "CNY", CacheHit: 0.05, Input: 1.5, Output: 4.5, ScheduleID: ScheduleDeepSeekV4August2026, RateBand: RateBandOffPeak, EffectiveFrom: cutover, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-flash-vision-exp", Currency: "CNY", CacheHit: 0.10, Input: 3, Output: 9, ScheduleID: ScheduleDeepSeekV4August2026, RateBand: RateBandPeak, EffectiveFrom: cutover, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-flash-vision-exp", Currency: "CNY", CacheHit: 0.05, Input: 1.5, Output: 4.5, ScheduleID: ScheduleDeepSeekV4August2026, RateBand: RateBandOffPeak, EffectiveFrom: cutover, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-pro", Currency: "CNY", CacheHit: 0.30, Input: 9, Output: 27, ScheduleID: ScheduleDeepSeekV4August2026, RateBand: RateBandPeak, EffectiveFrom: cutover, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-pro", Currency: "CNY", CacheHit: 0.15, Input: 4.5, Output: 13.5, ScheduleID: ScheduleDeepSeekV4August2026, RateBand: RateBandOffPeak, EffectiveFrom: cutover, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		// V4.1 Flash (2026-09-10): the price cut covers the new id and the ids the
		// vendor still routes there. deepseek-v4-pro keeps its August rows.
		{Provider: "deepseek", Model: "deepseek-flash", Currency: "CNY", CacheHit: 0.04, Input: 2, Output: 8, ScheduleID: ScheduleDeepSeekV4Flash2026September, RateBand: RateBandPeak, EffectiveFrom: deepSeekV4Flash2026SeptemberEffectiveAt, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-flash", Currency: "CNY", CacheHit: 0.02, Input: 1, Output: 4, ScheduleID: ScheduleDeepSeekV4Flash2026September, RateBand: RateBandOffPeak, EffectiveFrom: deepSeekV4Flash2026SeptemberEffectiveAt, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-flash", Currency: "USD", CacheHit: 0.006, Input: 0.3, Output: 1.2, ScheduleID: ScheduleDeepSeekV4Flash2026September, RateBand: RateBandPeak, EffectiveFrom: deepSeekV4Flash2026SeptemberEffectiveAt, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-flash", Currency: "USD", CacheHit: 0.003, Input: 0.15, Output: 0.6, ScheduleID: ScheduleDeepSeekV4Flash2026September, RateBand: RateBandOffPeak, EffectiveFrom: deepSeekV4Flash2026SeptemberEffectiveAt, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-flash", Currency: "CNY", CacheHit: 0.04, Input: 2, Output: 8, ScheduleID: ScheduleDeepSeekV4Flash2026September, RateBand: RateBandPeak, EffectiveFrom: deepSeekV4Flash2026SeptemberEffectiveAt, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-flash", Currency: "CNY", CacheHit: 0.02, Input: 1, Output: 4, ScheduleID: ScheduleDeepSeekV4Flash2026September, RateBand: RateBandOffPeak, EffectiveFrom: deepSeekV4Flash2026SeptemberEffectiveAt, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-flash", Currency: "USD", CacheHit: 0.006, Input: 0.3, Output: 1.2, ScheduleID: ScheduleDeepSeekV4Flash2026September, RateBand: RateBandPeak, EffectiveFrom: deepSeekV4Flash2026SeptemberEffectiveAt, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-flash", Currency: "USD", CacheHit: 0.003, Input: 0.15, Output: 0.6, ScheduleID: ScheduleDeepSeekV4Flash2026September, RateBand: RateBandOffPeak, EffectiveFrom: deepSeekV4Flash2026SeptemberEffectiveAt, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-flash-vision-exp", Currency: "CNY", CacheHit: 0.04, Input: 2, Output: 8, ScheduleID: ScheduleDeepSeekV4Flash2026September, RateBand: RateBandPeak, EffectiveFrom: deepSeekV4Flash2026SeptemberEffectiveAt, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-flash-vision-exp", Currency: "CNY", CacheHit: 0.02, Input: 1, Output: 4, ScheduleID: ScheduleDeepSeekV4Flash2026September, RateBand: RateBandOffPeak, EffectiveFrom: deepSeekV4Flash2026SeptemberEffectiveAt, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-flash-vision-exp", Currency: "USD", CacheHit: 0.006, Input: 0.3, Output: 1.2, ScheduleID: ScheduleDeepSeekV4Flash2026September, RateBand: RateBandPeak, EffectiveFrom: deepSeekV4Flash2026SeptemberEffectiveAt, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-flash-vision-exp", Currency: "USD", CacheHit: 0.003, Input: 0.15, Output: 0.6, ScheduleID: ScheduleDeepSeekV4Flash2026September, RateBand: RateBandOffPeak, EffectiveFrom: deepSeekV4Flash2026SeptemberEffectiveAt, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-flash", Currency: "USD", CacheHit: 0.014, Input: 0.44, Output: 1.32, ScheduleID: ScheduleDeepSeekV4August2026, RateBand: RateBandPeak, EffectiveFrom: cutover, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-flash", Currency: "USD", CacheHit: 0.007, Input: 0.22, Output: 0.66, ScheduleID: ScheduleDeepSeekV4August2026, RateBand: RateBandOffPeak, EffectiveFrom: cutover, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-flash-vision-exp", Currency: "USD", CacheHit: 0.014, Input: 0.44, Output: 1.32, ScheduleID: ScheduleDeepSeekV4August2026, RateBand: RateBandPeak, EffectiveFrom: cutover, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-flash-vision-exp", Currency: "USD", CacheHit: 0.007, Input: 0.22, Output: 0.66, ScheduleID: ScheduleDeepSeekV4August2026, RateBand: RateBandOffPeak, EffectiveFrom: cutover, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-pro", Currency: "USD", CacheHit: 0.044, Input: 1.32, Output: 3.96, ScheduleID: ScheduleDeepSeekV4August2026, RateBand: RateBandPeak, EffectiveFrom: cutover, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-pro", Currency: "USD", CacheHit: 0.022, Input: 0.66, Output: 1.98, ScheduleID: ScheduleDeepSeekV4August2026, RateBand: RateBandOffPeak, EffectiveFrom: cutover, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},

		// Historical DeepSeek prices are available only to explicitly dated
		// schedule resolution. Persisted quotes are never repriced from these rows.
		{Provider: "deepseek", Model: "deepseek-v4-flash", Currency: "CNY", CacheHit: 0.02, Input: 1, Output: 2, ScheduleID: ScheduleDeepSeekV4August2026, EffectiveTo: cutover, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-flash-vision-exp", Currency: "CNY", CacheHit: 0.02, Input: 1, Output: 2, ScheduleID: ScheduleDeepSeekV4August2026, EffectiveTo: cutover, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-pro", Currency: "CNY", CacheHit: 0.025, Input: 3, Output: 6, ScheduleID: ScheduleDeepSeekV4August2026, EffectiveTo: cutover, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-flash", Currency: "USD", CacheHit: 0.0028, Input: 0.14, Output: 0.28, ScheduleID: ScheduleDeepSeekV4August2026, EffectiveTo: cutover, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-flash-vision-exp", Currency: "USD", CacheHit: 0.0028, Input: 0.14, Output: 0.28, ScheduleID: ScheduleDeepSeekV4August2026, EffectiveTo: cutover, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},
		{Provider: "deepseek", Model: "deepseek-v4-pro", Currency: "USD", CacheHit: 0.003625, Input: 0.435, Output: 0.87, ScheduleID: ScheduleDeepSeekV4August2026, EffectiveTo: cutover, DocURL: DocDeepSeekPricing, BillingMode: BillingModePAYG},

		{Provider: "longcat", Model: "LongCat-2.0", Currency: "CNY", CacheHit: 0.04, Input: 2, Output: 8, DocURL: DocLongCatPricingCNY, BillingMode: BillingModePAYG},
		{Provider: "longcat", Model: "LongCat-2.0", Currency: "USD", CacheHit: 0.006, Input: 0.30, Output: 1.20, DocURL: DocLongCatPricingUSD, BillingMode: BillingModePAYG},
		{Provider: "mimo", Model: "mimo-v2.5-pro", Currency: "CNY", CacheHit: 0.025, Input: 3, Output: 6, DocURL: DocMiMoPAYG, BillingMode: BillingModePAYG},
		{Provider: "mimo", Model: "mimo-v2.5", Currency: "CNY", CacheHit: 0.02, Input: 1, Output: 2, DocURL: DocMiMoPAYG, BillingMode: BillingModePAYG},
		{Provider: "mimo", Model: "mimo-v2-flash", Currency: "CNY", CacheHit: 0.07, Input: 0.70, Output: 2.10, DocURL: DocMiMoPAYG, BillingMode: BillingModePAYG},
		{Provider: "mimo", Model: "mimo-v2.5-pro", Currency: "CNY", CacheHit: 0.025, Input: 3, Output: 6, DocURL: DocMiMoTokenPlan, BillingMode: BillingModeSubscriptionEquivalent, Notes: "payg_equivalent_not_plan_bill"},
		{Provider: "mimo", Model: "mimo-v2.5", Currency: "CNY", CacheHit: 0.02, Input: 1, Output: 2, DocURL: DocMiMoTokenPlan, BillingMode: BillingModeSubscriptionEquivalent, Notes: "payg_equivalent_not_plan_bill"},
	}
	for i := range entries {
		entries[i].Fingerprint = PricingFingerprint(RateCardFromCatalog(entries[i]))
	}
	return entries
}

func normalizeBillingMode(mode string) string {
	if strings.TrimSpace(mode) == "" {
		return BillingModePAYG
	}
	return strings.TrimSpace(mode)
}

func catalogIdentityMatches(e CatalogEntry, provider, model, currency, billingMode string) bool {
	return e.Provider == strings.ToLower(strings.TrimSpace(provider)) &&
		e.Model == strings.TrimSpace(model) &&
		NormalizeCurrency(e.Currency) == NormalizeCurrency(currency) &&
		e.BillingMode == normalizeBillingMode(billingMode)
}

func catalogEntryEffective(e CatalogEntry, at time.Time) bool {
	if !e.EffectiveFrom.IsZero() && at.Before(e.EffectiveFrom) {
		return false
	}
	return e.EffectiveTo.IsZero() || at.Before(e.EffectiveTo)
}

// beijingLocal anchors DeepSeek's published peak windows: PRC standard time
// has no DST, so a fixed +8 offset stays exact year-round.
var beijingLocal = time.FixedZone("Asia/Shanghai", 8*60*60)

// chineseStatutoryHolidays lists the PRC public-holiday dates (Beijing local
// dates) on which DeepSeek bills everything off-peak, per the pricing page
// ("peak hours are weekdays only, excluding Chinese public holidays"). Dates
// come from the State Council's annual notice (2027: 国办发明电〔2026〕10 号,
// published 2026-11-05); extend the table each year when the next notice is
// published (the 2028 one is due around November 2027). Make-up workdays
// (调休上班的周末, e.g. 2027-01-31 / 02-14 / 05-08 / 09-26 / 10-09) are
// deliberately not listed: they are calendar weekends, and the same page keeps
// weekends off-peak in full.
var chineseStatutoryHolidays = map[string]struct{}{
	// 2026
	// 元旦 (New Year's Day): Jan 1-3.
	"2026-01-01": {}, "2026-01-02": {}, "2026-01-03": {},
	// 春节 (Spring Festival): Feb 15-23.
	"2026-02-15": {}, "2026-02-16": {}, "2026-02-17": {}, "2026-02-18": {},
	"2026-02-19": {}, "2026-02-20": {}, "2026-02-21": {}, "2026-02-22": {},
	"2026-02-23": {},
	// 清明节 (Qingming Festival): Apr 4-6.
	"2026-04-04": {}, "2026-04-05": {}, "2026-04-06": {},
	// 劳动节 (Labor Day): May 1-5.
	"2026-05-01": {}, "2026-05-02": {}, "2026-05-03": {}, "2026-05-04": {},
	"2026-05-05": {},
	// 端午节 (Dragon Boat Festival): Jun 19-21.
	"2026-06-19": {}, "2026-06-20": {}, "2026-06-21": {},
	// 中秋节 (Mid-Autumn Festival): Sep 25-27.
	"2026-09-25": {}, "2026-09-26": {}, "2026-09-27": {},
	// 国庆节 (National Day): Oct 1-7.
	"2026-10-01": {}, "2026-10-02": {}, "2026-10-03": {}, "2026-10-04": {},
	"2026-10-05": {}, "2026-10-06": {}, "2026-10-07": {},

	// 2027 (国办发明电〔2026〕10 号, 2026-11-05)
	// 元旦 (New Year's Day): Jan 1.
	"2027-01-01": {},
	// 春节 (Spring Festival, 除夕至初四): Feb 5-9.
	"2027-02-05": {}, "2027-02-06": {}, "2027-02-07": {}, "2027-02-08": {},
	"2027-02-09": {},
	// 清明节 (Qingming Festival): Apr 5.
	"2027-04-05": {},
	// 劳动节 (Labor Day): May 1.
	"2027-05-01": {},
	// 端午节 (Dragon Boat Festival): Jun 9.
	"2027-06-09": {},
	// 中秋节 (Mid-Autumn Festival): Sep 15.
	"2027-09-15": {},
	// 国庆节 (National Day): Oct 1-3.
	"2027-10-01": {}, "2027-10-02": {}, "2027-10-03": {},
}

// DeepSeekRateBand selects the documented Beijing weekday peak windows by
// their stable UTC equivalents. Weekends and Chinese public holidays are
// off-peak in full.
func DeepSeekRateBand(at time.Time) string {
	at = at.UTC()
	if _, holiday := chineseStatutoryHolidays[at.In(beijingLocal).Format("2006-01-02")]; holiday {
		return RateBandOffPeak
	}
	if at.Weekday() == time.Saturday || at.Weekday() == time.Sunday {
		return RateBandOffPeak
	}
	minutes := at.Hour()*60 + at.Minute()
	if (minutes >= 60 && minutes < 240) || (minutes >= 360 && minutes < 600) {
		return RateBandPeak
	}
	return RateBandOffPeak
}

// ResolveScheduledRate resolves an official occurrence-time rate. The schedule
// id must come from resolved official-provider config; a model name is not enough.

// DeepSeekScheduleIDs lists the price generations the vendor has published, newest first.
// Callers that need to place a price card in a schedule should walk this rather than name a
// generation: naming one meant every repricing broke the caller that hardcoded it.
func DeepSeekScheduleIDs() []string {
	return []string{ScheduleDeepSeekV4Flash2026September, ScheduleDeepSeekV4August2026}
}

// deepSeekScheduleEffectiveAt reports when a DeepSeek price schedule took effect.
// Adding a generation here is what makes its rows resolvable; both generations share
// the same peak/off-peak clock, so this is the only place a new schedule needs naming.
func deepSeekScheduleEffectiveAt(scheduleID string) (time.Time, bool) {
	switch scheduleID {
	case ScheduleDeepSeekV4August2026:
		return deepSeekV4August2026EffectiveAt, true
	case ScheduleDeepSeekV4Flash2026September:
		return deepSeekV4Flash2026SeptemberEffectiveAt, true
	}
	return time.Time{}, false
}

func ResolveScheduledRate(provider, model, currency, billingMode, scheduleID string, at time.Time) (ResolvedRate, bool) {
	if strings.TrimSpace(scheduleID) == "" {
		return ResolvedRate{}, false
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}
	effectiveAt, knownSchedule := deepSeekScheduleEffectiveAt(scheduleID)
	if !knownSchedule {
		return ResolvedRate{}, false
	}
	band := ""
	if !at.Before(effectiveAt) {
		band = DeepSeekRateBand(at)
	}
	for _, e := range OfficialCatalog() {
		if e.ScheduleID != scheduleID || e.RateBand != band || !catalogEntryEffective(e, at) {
			continue
		}
		if catalogIdentityMatches(e, provider, model, currency, billingMode) {
			return ResolvedRate{Card: RateCardFromCatalog(e), RateBand: band, ScheduleID: scheduleID, OccurredAt: at}, true
		}
	}
	return ResolvedRate{}, false
}

// LookupCatalog finds the preferred current official entry. Scheduled models
// expose their peak row as the stable config anchor.
func LookupCatalog(provider, model, currency, billingMode string) (CatalogEntry, bool) {
	return lookupCatalogIn("", provider, model, currency, billingMode)
}

// lookupCatalogIn is the schedule-aware search. A non-empty scheduleID restricts the
// match to that price table, which is what anchor verification needs: once prices
// change, one model appears in several schedules, and matching by value alone would
// return whichever row happens to sit first in the catalog.
func lookupCatalogIn(scheduleID, provider, model, currency, billingMode string) (CatalogEntry, bool) {
	var fallback CatalogEntry
	for _, e := range OfficialCatalog() {
		if scheduleID != "" && e.ScheduleID != scheduleID {
			continue
		}
		if !catalogIdentityMatches(e, provider, model, currency, billingMode) {
			continue
		}
		if e.ScheduleID == "" || e.RateBand == RateBandPeak {
			return e, true
		}
		if fallback.Provider == "" {
			fallback = e
		}
	}
	return fallback, fallback.Provider != ""
}

// LookupCatalogAt returns the matching occurrence-time peer row used for an
// official dual-currency valuation.
func LookupCatalogAt(provider, model, currency, billingMode, scheduleID, rateBand string, at time.Time) (CatalogEntry, bool) {
	for _, e := range OfficialCatalog() {
		if e.ScheduleID != scheduleID || e.RateBand != rateBand || !catalogEntryEffective(e, at) {
			continue
		}
		if scheduleID != "" && e.ScheduleID != scheduleID {
			continue
		}
		if catalogIdentityMatches(e, provider, model, currency, billingMode) {
			return e, true
		}
	}
	return CatalogEntry{}, false
}

func RateCardFromCatalog(e CatalogEntry) RateCard {
	return RateCard{CacheHit: e.CacheHit, Input: e.Input, Output: e.Output, Currency: e.Currency}
}

func MatchesCatalog(provider, model string, rates RateCard) (CatalogEntry, bool) {
	cur := NormalizeCurrency(rates.Currency)
	for _, e := range OfficialCatalog() {
		// Historical and off-peak rows require a trusted schedule resolution.
		// Static custom rates that merely equal one of those rows are not official.
		if e.ScheduleID != "" && e.RateBand != RateBandPeak {
			continue
		}
		if e.Provider != strings.ToLower(strings.TrimSpace(provider)) || e.Model != strings.TrimSpace(model) || NormalizeCurrency(e.Currency) != cur {
			continue
		}
		if e.CacheHit == rates.CacheHit && e.Input == rates.Input && e.Output == rates.Output {
			return e, true
		}
	}
	return CatalogEntry{}, false
}

// MatchesScheduleAnchor verifies that configured rates are the current peak
// anchor. Custom and off-peak-looking static prices stay static.
func MatchesScheduleAnchor(provider, model, scheduleID string, rates RateCard) bool {
	entry, ok := lookupCatalogIn(scheduleID, provider, model, rates.Currency, BillingModePAYG)
	return ok && entry.ScheduleID == scheduleID && entry.RateBand == RateBandPeak &&
		entry.CacheHit == rates.CacheHit && entry.Input == rates.Input && entry.Output == rates.Output
}

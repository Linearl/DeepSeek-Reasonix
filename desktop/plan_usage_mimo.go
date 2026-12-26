package main

// tl2468 / tl2481 — MiMo token-plan quota parser, split out of plan_usage.go
// for its repolint size ceiling. The UTC period duration decides whether the
// quota renders as a monthly or yearly window.

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// mimoYearlyPeriodThreshold separates a monthly token-plan period (~28-31
// days) from an annual one (~365 days); 40 days leaves room for month-length
// variance and a prorated first period. tl2481.
const mimoYearlyPeriodThreshold = 40 * 24 * time.Hour

// parseMimoTokenPlanUsage decodes MiMo's token-plan quota (official
// 2026-11-03 endpoint, GET /v1/platform/token_plan, tl2468). The REAL wire
// uses SPACE-separated period instants (tl2481 r2 curl evidence):
//
//	{"quota":{"total_credits":1000,"used_credits":420,"remaining_credits":580},
//	 "period":{"start_at":"2026-10-14 06:12:05","end_at":"2027-10-14 23:59:59"},
//	 "plan_code":"max:year","auto_renew":false}
//
// Used percent = used/total (a used-less wire derives the share from
// remaining). Period instants are UTC without a timezone suffix, so the
// RFC3339 parse retries the zone-less layouts before the epoch/ISO adapter
// (tl2481 r2: space-separated is the production wire; the erroneous
// T-separated task-book sample stays a legacy fallback). The window follows
// the period duration (yearly past 40 days, else monthly; absent period
// keeps monthly); missing/zero quota degrades to no windows, not an error.
func parseMimoTokenPlanUsage(body []byte) ([]PlanUsageWindow, string, error) {
	var payload struct {
		Quota *struct {
			Total     json.RawMessage `json:"total_credits"`
			Used      json.RawMessage `json:"used_credits"`
			Remaining json.RawMessage `json:"remaining_credits"`
		} `json:"quota"`
		// Period is a value struct: a quota-less wire (and any body without
		// a period) must not panic on a nil dereference — absent period
		// simply has no reset instant and keeps the monthly window.
		Period struct {
			StartAt string `json:"start_at"`
			EndAt   string `json:"end_at"`
		} `json:"period"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, "parse", fmt.Errorf("decode mimo token plan usage: %w", err)
	}
	if payload.Quota == nil {
		return nil, "parse", fmt.Errorf("mimo token plan usage: missing quota field")
	}
	total, okTotal := flexibleNumber(payload.Quota.Total)
	used, okUsed := flexibleNumber(payload.Quota.Used)
	if !okUsed && okTotal {
		if remaining, ok := flexibleNumber(payload.Quota.Remaining); ok {
			used, okUsed = total-remaining, true
		}
	}
	windows := []PlanUsageWindow{}
	if okTotal && okUsed && total > 0 {
		percent := clampPercent(used / total * 100)
		windows = append(windows, PlanUsageWindow{
			Window:   mimoPlanWindow(payload.Period.StartAt, payload.Period.EndAt),
			Percent:  &percent,
			ResetsAt: mimoPeriodInstant(payload.Period.EndAt),
		})
	}
	return windows, "", nil
}

// mimoPlanWindow names a token-plan period window by its duration (tl2481):
// longer than 40 days is an annual subscription, otherwise the monthly plan.
// A missing or unparseable period falls back to monthly — the pre-tl2481
// behavior — so a period-less wire still renders and never crashes.
func mimoPlanWindow(startAt, endAt string) string {
	start, okStart := mimoPeriodTime(startAt)
	end, okEnd := mimoPeriodTime(endAt)
	if !okStart || !okEnd {
		return planWindowMonthly
	}
	if end.Sub(start) > mimoYearlyPeriodThreshold {
		return planWindowYearly
	}
	return planWindowMonthly
}

// mimoPeriodTime parses one token-plan period instant. The production wire
// (tl2481 r2 curl evidence) is UTC space-separated ("2027-01-01 00:00:00");
// a failed RFC3339 parse retries the zone-less T layout (the erroneous
// task-book sample, kept as a legacy fallback) then the zone-less space
// layout under an explicit UTC assumption; epoch shapes ride the adapter.
func mimoPeriodTime(v string) (time.Time, bool) {
	trimmed := strings.TrimSpace(v)
	if trimmed == "" {
		return time.Time{}, false
	}
	if at, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return at.UTC(), true
	}
	if at, err := time.Parse("2006-01-02T15:04:05", trimmed); err == nil {
		return at.UTC(), true
	}
	if at, err := time.Parse("2006-01-02 15:04:05", trimmed); err == nil {
		return at.UTC(), true
	}
	if iso := flexibleMillis(json.RawMessage(trimmed)); iso != "" {
		if at, err := time.Parse(time.RFC3339, iso); err == nil {
			return at.UTC(), true
		}
	}
	return time.Time{}, false
}

// mimoPeriodInstant normalizes a token-plan period instant to RFC3339;
// absent or garbage input has no instant.
func mimoPeriodInstant(v string) string {
	at, ok := mimoPeriodTime(v)
	if !ok {
		return ""
	}
	return at.Format(time.RFC3339)
}

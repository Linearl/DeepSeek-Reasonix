// Package planusage normalizes GLM plan readings for authorized gateway clients.
// Neither credentials nor untrusted upstream strings are part of this contract.
package planusage

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
)

type Snapshot struct {
	QueriedAt time.Time `json:"queriedAt"`
	Accounts  []Account `json:"accounts"`
}

type Account struct {
	Alias     string     `json:"alias"`
	Status    string     `json:"status"`
	Freshness string     `json:"freshness"`
	Code      string     `json:"code"`
	UpdatedAt *time.Time `json:"updatedAt"`
	Windows   []Window   `json:"windows"`
}

type Window struct {
	Kind             string     `json:"kind"`
	DurationSeconds  *int       `json:"durationSeconds"`
	UsedPercent      *float64   `json:"usedPercent"`
	RemainingPercent *float64   `json:"remainingPercent"`
	Unit             *string    `json:"amountUnit"`
	Used             *float64   `json:"used"`
	Remaining        *float64   `json:"remaining"`
	Total            *float64   `json:"total"`
	ResetAt          *time.Time `json:"resetAt"`
	Unknown          []string   `json:"unknown"`
}

// Limit is shared by the existing desktop card and the gateway. The latter must
// keep unclassified windows unknown instead of guessing from their order.
type Limit struct {
	Type          string          `json:"type"`
	Percentage    json.RawMessage `json:"percentage"`
	NextResetTime json.RawMessage `json:"nextResetTime"`
	Unit          *int64          `json:"unit"`
	Number        json.RawMessage `json:"number"`
	Used          json.RawMessage `json:"used"`
	Remaining     json.RawMessage `json:"remaining"`
	Total         json.RawMessage `json:"limit"`
	AmountUnit    string          `json:"amountUnit"`
}

func Decode(body []byte) ([]Limit, string) {
	var payload struct {
		Success *bool `json:"success"`
		Data    *struct {
			Limits []Limit `json:"limits"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return nil, "parse_error"
	}
	if payload.Success != nil && !*payload.Success {
		return nil, "upstream_unavailable"
	}
	if payload.Data == nil || payload.Data.Limits == nil {
		return nil, "parse_error"
	}
	return payload.Data.Limits, ""
}

func value(raw json.RawMessage) *float64 {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	var n json.Number
	if json.Unmarshal(raw, &n) != nil {
		return nil
	}
	f, err := n.Float64()
	if err != nil || f < 0 || math.IsInf(f, 0) || math.IsNaN(f) {
		return nil
	}
	return &f
}

func reset(raw json.RawMessage) *time.Time {
	var str string
	if json.Unmarshal(raw, &str) == nil {
		if at, err := time.Parse(time.RFC3339, strings.TrimSpace(str)); err == nil {
			utc := at.UTC()
			if utc.Year() >= 1970 && utc.Year() < 10000 {
				return &utc
			}
		}
	}
	var n json.Number
	if json.Unmarshal(raw, &n) != nil {
		return nil
	}
	v, err := n.Int64()
	if err != nil || v <= 0 {
		return nil
	}
	switch len(strconv.FormatInt(v, 10)) {
	case 10:
		v *= 1000
	case 13:
	default:
		return nil
	}
	at := time.UnixMilli(v).UTC()
	return &at
}

func amounts(w *Window, l Limit) {
	if l.AmountUnit != "tokens" && l.AmountUnit != "credits" && l.AmountUnit != "requests" {
		return
	}
	used, left, total := value(l.Used), value(l.Remaining), value(l.Total)
	// An explicitly malformed value invalidates the tuple. Never fill it from a percentage.
	for _, v := range []struct {
		raw    json.RawMessage
		parsed *float64
	}{{l.Used, used}, {l.Remaining, left}, {l.Total, total}} {
		if len(v.raw) > 0 && string(v.raw) != "null" && v.parsed == nil {
			return
		}
	}
	if total != nil {
		if used != nil && *used > *total || left != nil && *left > *total {
			return
		}
		if used != nil && left != nil && math.Abs(*total-*used-*left) > 1e-8*math.Max(1, *total) {
			return
		}
		if used == nil && left != nil {
			v := *total - *left
			used = &v
		}
		if left == nil && used != nil {
			v := *total - *used
			left = &v
		}
	}
	if used != nil || left != nil || total != nil {
		unit := l.AmountUnit
		w.Unit, w.Used, w.Remaining, w.Total = &unit, used, left, total
	}
}

func measuresConflict(w Window, rawPercent json.RawMessage) bool {
	if w.UsedPercent == nil || w.Used == nil || w.Remaining == nil {
		return false
	}
	total := *w.Used + *w.Remaining
	if w.Total != nil {
		total = *w.Total
	}
	// Allow half a unit at the reported decimal precision, plus float noise.
	text := strings.Trim(string(rawPercent), `"`)
	if strings.ContainsAny(text, "eE") {
		text = strconv.FormatFloat(*w.UsedPercent, 'f', -1, 64)
	}
	_, decimals, _ := strings.Cut(text, ".")
	tolerance := 0.5*math.Pow10(-len(decimals)) + 1e-10
	return total == 0 || math.IsInf(total, 0) || math.Abs(*w.Used/total*100-*w.UsedPercent) > tolerance
}

func normalize(limits []Limit) ([]Window, string) {
	windows := make([]Window, 0, len(limits))
	for _, l := range limits {
		switch strings.ToUpper(strings.TrimSpace(l.Type)) {
		case "CREDIT_LIMIT", "TOKENS_LIMIT":
		default:
			continue
		}
		w := Window{Kind: "unknown", Unknown: []string{}}
		n := value(l.Number)
		if l.Unit != nil {
			switch {
			case *l.Unit == 3 && (len(l.Number) == 0 || n != nil && *n == 5):
				v := 18000
				w.Kind, w.DurationSeconds = "five_hour", &v
			case *l.Unit == 6 && (len(l.Number) == 0 || n != nil && *n == 1):
				v := 604800
				w.Kind, w.DurationSeconds = "weekly", &v
			}
		}
		if w.Kind == "unknown" {
			w.Unknown = append(w.Unknown, "window")
		}
		if p := value(l.Percentage); p != nil && *p <= 100 {
			left := 100 - *p
			w.UsedPercent, w.RemainingPercent = p, &left
		}
		amounts(&w, l)
		if measuresConflict(w, l.Percentage) {
			w.UsedPercent, w.RemainingPercent = nil, nil
			w.Unit, w.Used, w.Remaining, w.Total = nil, nil, nil, nil
		}
		if w.UsedPercent == nil {
			w.Unknown = append(w.Unknown, "percentage")
		}
		w.ResetAt = reset(l.NextResetTime)
		if w.ResetAt == nil {
			w.Unknown = append(w.Unknown, "reset")
		}
		if w.Used == nil || w.Remaining == nil || w.Total == nil {
			w.Unknown = append(w.Unknown, "amounts")
		}
		windows = append(windows, w)
	}
	return windows, windowsStatus(windows)
}

// windowsStatus grades a decoded window list — the one semantic every family
// shares (tl2656): "unknown" carries no usable measure, "partial" carries
// usable measures with gaps (fields listed in Unknown — GLM's missing
// reset/amounts keeps this grade), "ok" is complete.
func windowsStatus(windows []Window) string {
	known, partial := false, false
	for _, w := range windows {
		known = known || w.Kind != "unknown" && (w.UsedPercent != nil || w.Used != nil || w.Remaining != nil)
		partial = partial || len(w.Unknown) > 0
	}
	switch {
	case !known:
		return "unknown"
	case partial:
		return "partial"
	}
	return "ok"
}

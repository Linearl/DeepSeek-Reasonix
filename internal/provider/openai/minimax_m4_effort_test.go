package openai

import (
	"context"
	"errors"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

// Task tl2028: MiniMax-M4 was misread as M3 (binary thinking knob) because the
// family predicate only matched minimax-m3.1*. The vendor documents the same
// five-level reasoning_effort scale as M3.1 — low|medium|high|xhigh|max,
// omission defaulting to max, thinking.type=disabled rejected with 400
// ("requires adaptive thinking"). These probe tests pin the M4 split and the
// China endpoint (api.minimax.cn), whose URL used to miss IsMiniMax entirely
// and surface as `supported: []`.

// TestReasoningCapabilityMiniMaxM4EffortScale is the root-cause probe
// (ReasoningForConfig): both official hosts must resolve M4 to the five-level
// depth scale with max as the documented default; the levels that would 400 on
// the wire must fail Validate before I/O. The .cn variant reproduces the
// user-reported `supported: []` path end to end.
func TestReasoningCapabilityMiniMaxM4EffortScale(t *testing.T) {
	for _, host := range []string{"https://api.minimaxi.com/v1", "https://api.minimax.cn/v1"} {
		for _, model := range []string{"MiniMax-M4", "MiniMax-M4-Flash", "minimax/MiniMax-M4"} {
			cap := ReasoningForConfig(provider.Config{
				BaseURL: host,
				Model:   model,
				Extra:   map[string]any{},
			})
			if got, want := joinIDs(cap.IDs()), "low,medium,high,xhigh,max"; got != want {
				t.Errorf("%s + %s: options = [%s], want [%s]", host, model, got, want)
			}
			if cap.Default != "max" {
				t.Errorf("%s + %s: default = %q, want max (documented omission default)", host, model, cap.Default)
			}
			for _, bad := range []string{"disabled", "adaptive", "none", "off"} {
				if err := cap.Validate(model, bad); err == nil {
					t.Errorf("%s + %s: Validate(%q) should be rejected (400 on the wire)", host, model, bad)
				}
			}
			for _, ok := range []string{"low", "medium", "high", "xhigh", "max", ""} {
				if err := cap.Validate(model, ok); err != nil {
					t.Errorf("%s + %s: Validate(%q) = %v, want nil", host, model, ok, err)
				}
			}
		}
	}
}

// TestReasoningCapabilityMiniMaxM4SkipsThinkingCollapse: an explicit
// `thinking = "disabled"` config must not collapse M4's capability to the
// binary "disabled" — the endpoint 400s it, so the depth scale stays
// selectable.
func TestReasoningCapabilityMiniMaxM4SkipsThinkingCollapse(t *testing.T) {
	cap := ReasoningForConfig(provider.Config{
		BaseURL: "https://api.minimax.cn/v1",
		Model:   "MiniMax-M4",
		Extra:   map[string]any{"thinking": "disabled"},
	})
	if got, want := joinIDs(cap.IDs()), "low,medium,high,xhigh,max"; got != want {
		t.Errorf("options = [%s], want the depth scale [%s]", got, want)
	}
}

// TestNewMiniMaxM4EffortValidation pins the boot gate: the five depth levels
// and auto are accepted; the M3 vocabulary and retired levels are rejected
// with a family-named, actionable message instead of failing per-request.
func TestNewMiniMaxM4EffortValidation(t *testing.T) {
	for _, host := range []string{"https://api.minimaxi.com/v1", "https://api.minimax.cn/v1"} {
		base := provider.Config{Name: "m4", BaseURL: host, Model: "MiniMax-M4", APIKey: "k"}
		for _, ok := range []string{"", "low", "medium", "high", "xhigh", "max"} {
			if _, err := New(withEffort(base, ok)); err != nil {
				t.Errorf("%s: effort=%q should be accepted: %v", host, ok, err)
			}
		}
		for _, bad := range []string{"adaptive", "disabled", "none", "off", "turbo"} {
			_, err := New(withEffort(base, bad))
			if err == nil {
				t.Errorf("%s: effort=%q should be rejected", host, bad)
				continue
			}
			if !strings.Contains(err.Error(), "xhigh") {
				t.Errorf("%s: effort=%q error = %q, want it to name the depth levels", host, bad, err.Error())
			}
		}
	}
}

// TestNewMiniMaxM3BinaryVocabularyUnchanged: M3 (no suffix) must keep the
// binary boot vocabulary — low/medium/high are still rejected, adaptive and
// disabled still accepted (task tl2028 non-goal: M3 behaviour untouched).
func TestNewMiniMaxM3BinaryVocabularyUnchanged(t *testing.T) {
	base := provider.Config{Name: "m3", BaseURL: "https://api.minimaxi.com/v1", Model: "MiniMax-M3", APIKey: "k"}
	for _, ok := range []string{"", "adaptive", "disabled"} {
		if _, err := New(withEffort(base, ok)); err != nil {
			t.Errorf("effort=%q should be accepted on M3: %v", ok, err)
		}
	}
	for _, bad := range []string{"low", "medium", "high", "xhigh", "max"} {
		_, err := New(withEffort(base, bad))
		if err == nil {
			t.Errorf("effort=%q should still be rejected on M3 (binary knob)", bad)
			continue
		}
		// Rejection can surface from either gate — the capability Validate in
		// configuredEffort ("UNSUPPORTED_REASONING_EFFORT ... supported:
		// [adaptive disabled]") or the factory's binary branch ("effort must
		// be adaptive or disabled") — both name the binary vocabulary.
		if !strings.Contains(err.Error(), "adaptive") || !strings.Contains(err.Error(), "disabled") {
			t.Errorf("effort=%q error = %q, want the M3 binary vocabulary named", bad, err.Error())
		}
	}
}

// TestBuildRequestMiniMaxM4Effort covers the M4 wire shape: every declared
// depth reaches reasoning_effort verbatim, and thinking.type is never emitted —
// the field M4 400s on ("requires adaptive thinking").
func TestBuildRequestMiniMaxM4Effort(t *testing.T) {
	for _, tc := range []struct {
		name   string
		effort string
		want   string // expected reasoning_effort on the wire
	}{
		{name: "auto-omits-field", effort: "", want: ""},
		{name: "low", effort: "low", want: "low"},
		{name: "medium", effort: "medium", want: "medium"},
		{name: "high", effort: "high", want: "high"},
		{name: "xhigh", effort: "xhigh", want: "xhigh"},
		{name: "max", effort: "max", want: "max"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := (&client{model: "MiniMax-M4", minimax: true, effort: tc.effort}).buildRequest(provider.Request{})
			if req.ReasoningEffort != tc.want {
				t.Errorf("ReasoningEffort = %q, want %q", req.ReasoningEffort, tc.want)
			}
			if req.Thinking != nil {
				t.Errorf("M4 must not send thinking.type, got %+v", req.Thinking)
			}
		})
	}
}

// TestBuildRequestMiniMaxM4IgnoresThinkingDisabled: a legacy
// `thinking = "disabled"` config must not reach the wire as
// thinking.type=disabled — that combination is a guaranteed 400 on M4.
func TestBuildRequestMiniMaxM4IgnoresThinkingDisabled(t *testing.T) {
	req := (&client{model: "MiniMax-M4", minimax: true, effort: "high", thinkingType: "disabled"}).buildRequest(provider.Request{})
	if req.Thinking != nil {
		t.Fatalf("thinking = %+v, want nil (M4 rejects thinking.type)", req.Thinking)
	}
	if req.ReasoningEffort != "high" {
		t.Fatalf("ReasoningEffort = %q, want high", req.ReasoningEffort)
	}
}

// TestNewMiniMaxM4PerRequestVocabulary: the probe the frontend fast path reads
// must equal the capability face (task 606fix lesson — a probe missing a
// declared level declines every switch to a full rebuild), on both hosts.
func TestNewMiniMaxM4PerRequestVocabulary(t *testing.T) {
	for _, host := range []string{"https://api.minimaxi.com/v1", "https://api.minimax.cn/v1"} {
		p, err := New(provider.Config{Name: "m4", BaseURL: host, Model: "MiniMax-M4", APIKey: "k"})
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(p.(*client).PerRequestEfforts(), ","); got != "low,medium,high,xhigh,max" {
			t.Errorf("%s: PerRequestEfforts = [%s], want the five-level scale", host, got)
		}
	}
	// An explicit supported_efforts declaration stays authoritative.
	declared, err := New(provider.Config{
		Name: "m4d", BaseURL: "https://api.minimaxi.com/v1", Model: "MiniMax-M4", APIKey: "k",
		Extra: map[string]any{"supported_efforts": []string{"low", "high"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(declared.(*client).PerRequestEfforts(), ","); got != "low,high" {
		t.Errorf("declared PerRequestEfforts = [%s], want [low,high]", got)
	}
}

// TestStreamRejectsM4ThinkingOffOverrides: the request gate must reject the
// levels M4 400s on before any I/O, while admitting the depth scale.
func TestStreamRejectsM4ThinkingOffOverrides(t *testing.T) {
	p, err := New(provider.Config{Name: "m4", BaseURL: "https://api.minimax.cn/v1", Model: "MiniMax-M4", APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	c := p.(*client)
	for _, bad := range []string{"disabled", "adaptive", "none"} {
		_, err := c.Stream(context.Background(), provider.Request{EffortOverride: bad})
		var unsupported *provider.UnsupportedReasoningEffort
		if !errors.As(err, &unsupported) {
			t.Fatalf("override %q: err = %v, want UnsupportedReasoningEffort before I/O", bad, err)
		}
	}
	for _, ok := range []string{"low", "medium", "high", "xhigh", "max"} {
		if err := c.reasoning.Validate(c.model, ok); err != nil {
			t.Errorf("override %q: capability gate = %v, want nil", ok, err)
		}
	}
}

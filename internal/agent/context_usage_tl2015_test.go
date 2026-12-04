package agent

import (
	"path/filepath"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2015：重启腿实账回退（TrustedObservedContextTokensSource）+ 偏差>30% 估算
// 禁作裁剪依据（EstimateDisqualifiedForCut）的 agent 层钉。
//
// 现场（20261204 15:29，desktop.log.5 + pre-repair 备份快照实锤）：重启前锚已
// 落盘且新鲜（sampled_at 距判定 29 秒），但重启后恢复的投影视图小于锚测量的
// 视图（fold 落在关机前后/降级视图），observedContextTokens 的收缩守门
// （context_usage.go curChars<coveredChars 拒绝）把锚整只拒掉 → actual=0 →
// 判据退估算 → 估算高估 ~60% 误判超窗 → Diet 误裁剪。本文件钉住：
//  ① 守门计价在场 → usage_actual 腿（主路不变）；
//  ② 守门拒绝但锚在 → 锚自身 served-request 实价回退腿 usage_actual_baseline
//     （仍是 provider 实测，优先于估算）；同一形状下守门计价本身必须仍然拒绝
//     （对偶：回退腿不得复活 delta 重放计价）；
//  ③ 锚失效边界（超 24h / 换 provider）→ 回退腿同样拒绝（对偶：base 回退不得
//     绕过任何有效性门）；
//  ④ 无锚 → ok=false（估算段，由 control 层 tl2015 验收②禁裁）。

// tl2015TestTranscript mirrors the tl1570 big-turns fixture (same char math).
func tl2015TestTranscript() []provider.Message {
	return tl2015BigTurns(8)
}

// tl2015BigTurns avoids a cross-file dependency on the control package's
// fixture of the same shape.
func tl2015BigTurns(turns int) []provider.Message {
	big := repeatSpace500()
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "SYS"},
		{Role: provider.RoleUser, Content: "standing constraint: never change the public API"},
	}
	for range turns {
		msgs = append(msgs,
			provider.Message{Role: provider.RoleAssistant, Content: big},
			provider.Message{Role: provider.RoleUser, Content: "continue"},
		)
	}
	return msgs
}

func repeatSpace500() string {
	out := make([]byte, 0, 2500)
	for range 500 {
		out = append(out, "word "...)
	}
	return string(out)
}

// tl2015AnchorAgent binds a fresh agent to a transcript path the way a
// relaunch does (same destination gates as production). The conversation is
// populated with the standard fixture — an empty view would make coveredChars
// math degenerate (charsOfMessages([])=0) and storeContextBaseline would
// refuse to anchor at all.
func tl2015AnchorAgent(t *testing.T, path string) *Agent {
	t.Helper()
	a := New(&failingSummaryProvider{}, tool.NewRegistry(), NewSession("SYS"), Options{ContextWindow: 5000}, event.Discard)
	a.Session().Messages = tl2015BigTurns(8)
	if path != "" {
		a.SetSessionPath(path)
	}
	return a
}

// filepathForTL2015 hands out a fresh transcript path per call; callers that
// need the file on disk run it through writeHealthTranscript.
func filepathForTL2015(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "tl2015.jsonl")
}

func persistTL2015Transcript(path string, msgs []provider.Message) error {
	return writeJSONLCheckpointAtomic(path, msgs, make([]time.Time, len(msgs)))
}

func TestTL2015TrustedSourceLegs(t *testing.T) {
	t.Run("guarded pricing wins with usage_actual", func(t *testing.T) {
		path := filepathForTL2015(t)
		a := tl2015AnchorAgent(t, path)
		visible := a.modelVisibleMessages()
		tl1570StoreAnchor(a, 3000, 120, int64(charsOfMessages(visible))-10)

		tokens, source, ok := a.TrustedObservedContextTokensSource()
		if !ok || source != HealthTokenSourceUsageActual {
			t.Fatalf("guarded pricing leg lost: ok=%v source=%q", ok, source)
		}
		if tokens <= 0 {
			t.Fatalf("usage_actual leg returned non-positive tokens: %d", tokens)
		}
	})

	t.Run("shrank view falls back to anchor base usage_actual_baseline", func(t *testing.T) {
		path := filepathForTL2015(t)
		a := tl2015AnchorAgent(t, path)
		visible := a.modelVisibleMessages()
		// coveredChars ABOVE the live view: the fold landed after the last
		// save (the 20261204 15:29 restart shape — proven by the pre-repair
		// backup: covered_chars=948751 > the restored view).
		tl1570StoreAnchor(a, 3000, 120, int64(charsOfMessages(visible))+500)

		// Restart: fresh agent reading the same persisted anchor.
		b := tl2015AnchorAgent(t, path)
		bVisible := b.modelVisibleMessages()
		if _, ok := b.observedContextTokens(bVisible); ok {
			t.Fatalf("shrink guard must keep refusing the guarded pricing (the delta term may not re-add the folded prefix)")
		}
		tokens, source, ok := b.TrustedObservedContextTokensSource()
		if !ok {
			t.Fatalf("restart leg lost the anchor entirely — actual_tokens=0 was the 20261204 misjudgment")
		}
		if source != HealthTokenSourceUsageActualBaseline {
			t.Fatalf("expected the baseline source label, got %q", source)
		}
		// The base is the anchor's OWN measured price: 3000 prompt + 120 completion.
		if tokens != 3000+120 {
			t.Fatalf("baseline leg = %d, want the anchor's own request price 3120", tokens)
		}
	})

	t.Run("expired anchor does not feed the baseline leg", func(t *testing.T) {
		path := filepathForTL2015(t)
		a := tl2015AnchorAgent(t, path)
		visible := a.modelVisibleMessages()
		tl1570StoreAnchor(a, 3000, 120, int64(charsOfMessages(visible))+500)
		stale := time.Now().Add(-contextBaselinePersistTTL - time.Hour)
		if err := UpdateBranchMeta(path, false, func(m *BranchMeta) error {
			m.ContextBaseline.SampledAt = stale.UTC()
			return nil
		}); err != nil {
			t.Fatalf("backdate meta: %v", err)
		}
		if _, _, ok := tl2015AnchorAgent(t, path).TrustedObservedContextTokensSource(); ok {
			t.Fatalf("baseline leg accepted an anchor past the 24h trust window")
		}
	})

	t.Run("provider mismatch does not feed the baseline leg", func(t *testing.T) {
		path := filepathForTL2015(t)
		a := tl2015AnchorAgent(t, path)
		visible := a.modelVisibleMessages()
		tl1570StoreAnchor(a, 3000, 120, int64(charsOfMessages(visible))+500)

		b := New(&namedOutputBudgetProvider{name: "other-provider"}, tool.NewRegistry(), NewSession("SYS"), Options{}, event.Discard)
		b.SetSessionPath(path)
		if _, _, ok := b.TrustedObservedContextTokensSource(); ok {
			t.Fatalf("baseline leg priced a different provider with the old one's count")
		}
	})

	t.Run("no anchor at all stays false", func(t *testing.T) {
		a := tl2015AnchorAgent(t, filepathForTL2015(t))
		if _, _, ok := a.TrustedObservedContextTokensSource(); ok {
			t.Fatalf("accepted an anchor from a transcript that never sampled")
		}
	})
}

func TestTL2015EstimateDisqualifiedForCut(t *testing.T) {
	path := filepathForTL2015(t)
	msgs := tl2015TestTranscript()
	if err := persistTL2015Transcript(path, msgs); err != nil {
		t.Fatalf("persist transcript: %v", err)
	}
	estimated := estimateProjectionTokens(msgs)
	if estimated <= 0 {
		t.Fatalf("fixture drift: estimate=%d", estimated)
	}

	cases := []struct {
		name   string
		actual int
		want   bool
	}{
		{"estimate matches actual", estimated, false},
		{"within 30% band", estimated * 85 / 100, false},
		{"over 30% deviation", estimated * 60 / 100, true},
		{"estimate far above actual", estimated * 160 / 100, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report := InspectSessionHealth(path, HealthInspectOptions{WindowTokens: 1_000_000, ActualContextTokens: tc.actual})
			if report.EstimateDisqualifiedForCut != tc.want {
				t.Fatalf("actual=%d estimate=%d: disqualified=%v, want %v", tc.actual, estimated, report.EstimateDisqualifiedForCut, tc.want)
			}
		})
	}

	t.Run("no actual means no disqualification", func(t *testing.T) {
		report := InspectSessionHealth(path, HealthInspectOptions{WindowTokens: 1_000_000})
		if report.EstimateDisqualifiedForCut {
			t.Fatalf("estimate-only verdict cannot disqualify itself; report=%+v", report)
		}
		if report.TokenSource != HealthTokenSourceProjectionEstimate {
			t.Fatalf("token source drifted: %q", report.TokenSource)
		}
	})

	t.Run("baseline source label rides through the report", func(t *testing.T) {
		report := InspectSessionHealth(path, HealthInspectOptions{
			WindowTokens:              1_000_000,
			ActualContextTokens:       3120,
			ActualContextTokensSource: HealthTokenSourceUsageActualBaseline,
		})
		if report.TokenSource != HealthTokenSourceUsageActualBaseline {
			t.Fatalf("report lost the baseline source label: %q", report.TokenSource)
		}
		if report.ActualContextTokens != 3120 || report.ProjectionTokens != 3120 {
			t.Fatalf("criterion must ride the injected actual: actual=%d criterion=%d", report.ActualContextTokens, report.ProjectionTokens)
		}
	})
}

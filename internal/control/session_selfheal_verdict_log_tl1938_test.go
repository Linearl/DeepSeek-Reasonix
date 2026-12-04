package control

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
)

// tl1938 补强②（20261202 16:57）：活会话自愈（SelfHealOpenSession）判超触发
// Diet 时必须落一行 `selfheal: diet overflow verdict` 日志，完整记录
// actual_tokens / estimate_tokens / criterion_tokens / window_tokens /
// token_source / ratio_threshold，消除 desktop.log 判超数值零打点缺口。
func TestTL1938OpenSessionDietLogsOverflowVerdict(t *testing.T) {
	t.Run("projection_estimate_source", func(t *testing.T) {
		// tl2015 重钉：无锚估算超窗不再自动 Diet（验收②），原「估算段判定
		// 落 verdict 行」随之移到「禁裁」行上——三值 tuple 照旧可观测，只是
		// 动作从 diet 变为 block + 候人工确认。
		msgs := tl1570BigTurns(8)
		c := tl1570RestartedController(t, t.TempDir(), "tl1938-estimate.jsonl", msgs)

		var buf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
		t.Cleanup(func() { slog.SetDefault(prev) })

		out := tl1570OpenSelfHeal(c)
		if out.Dieted || len(out.Actions) > 0 {
			t.Fatalf("estimate-only verdict must not diet (tl2015 验收②): %+v", out)
		}
		log := buf.String()
		for _, want := range []string{
			"selfheal: diet blocked",
			"actual_tokens=0",
			"estimate_tokens=",
			"criterion_tokens=",
			"window_tokens=5000",
			"token_source=projection_estimate",
		} {
			if !strings.Contains(log, want) {
				t.Fatalf("open-session estimate block log missing %q:\n%s", want, log)
			}
		}
	})

	t.Run("usage_actual_source", func(t *testing.T) {
		msgs := tl1570BigTurns(8)
		c := tl1570RestartedController(t, t.TempDir(), "tl1938-actual.jsonl", msgs)
		// Seed a trusted persisted anchor ABOVE the 95% line (4800 / 5000 = 96%).
		if err := agent.UpdateBranchMeta(c.SessionPath(), false, func(m *agent.BranchMeta) error {
			m.ContextBaseline = &agent.ContextBaselineMeta{
				ProviderName:     tl1570ProvName,
				PromptTokens:     4800,
				CompletionTokens: 100,
				CoveredChars:     tl1570ViewChars(msgs),
				SampledAt:        time.Now().UTC(),
			}
			return nil
		}); err != nil {
			t.Fatalf("seed overflow anchor: %v", err)
		}

		var buf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
		t.Cleanup(func() { slog.SetDefault(prev) })

		out := tl1570OpenSelfHeal(c)
		if !out.Dieted {
			t.Fatalf("expected actual-usage overflow fixture to diet: %+v", out)
		}
		log := buf.String()
		for _, want := range []string{
			"selfheal: diet overflow verdict",
			"actual_tokens=",
			"estimate_tokens=",
			"criterion_tokens=",
			"window_tokens=5000",
			"token_source=usage_actual",
			"ratio_threshold=0.95",
		} {
			if !strings.Contains(log, want) {
				t.Fatalf("open-session actual diet log missing %q:\n%s", want, log)
			}
		}
		if strings.Contains(log, "actual_tokens=0") {
			t.Fatalf("usage_actual verdict must log non-zero actual_tokens:\n%s", log)
		}
	})

	t.Run("healthy_session_does_not_log_verdict", func(t *testing.T) {
		msgs := tl1570BigTurns(1)
		c := tl1570RestartedController(t, t.TempDir(), "tl1938-healthy.jsonl", msgs)
		tl1570WriteAnchor(t, c.SessionPath(), tl1570ViewChars(msgs))

		var buf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
		t.Cleanup(func() { slog.SetDefault(prev) })

		out := tl1570OpenSelfHeal(c)
		if !out.Healthy || out.Dieted {
			t.Fatalf("expected healthy small session: %+v", out)
		}
		if strings.Contains(buf.String(), "selfheal: diet overflow verdict") {
			t.Fatalf("healthy session must not emit diet overflow verdict:\n%s", buf.String())
		}
	})
}

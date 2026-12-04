package control

import (
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
)

// tl2015 端到端：重启后开 tab 自愈的实账判定链（12-03/12-04 四例 actual=0
// 误裁剪的复现与修复钉）。
//
// 现场（desktop.log.5 + pre-repair-20261204T072912 备份快照实锤）：重启前锚已
// 落盘（covered_chars=948751, prompt=376794, sampled_at 距判定 29 秒），重启
// 后恢复的投影视图小于锚测量视图 → observedContextTokens 收缩守门拒锚 →
// actual_tokens=0 → 判据退估算（对 canonical 高估 ~60%）→ 误判超窗 → Diet
// 误裁剪。四个案发形状与本文件的钉：
//  ① 锚在盘上 + 视图收缩（12-04 15:29 主案）→ 锚 base 回退腿判，零 Diet；
//  ② 无 meta 无锚（12-03 13:21 案，20261130-235409 无 meta 文件）→ 估算超窗
//     禁自动裁，WARN + notice 候人工确认；
//  ③ 锚在但 destination 变（provider 键不匹配）→ 无实账可用 → 同②禁裁；
//  ④ 锚超 24h TTL → 同②禁裁；
//  首冷启动时序判据（tl1570 判据族）：所有子测试都走 LoadSession → Resume →
//  SelfHealOpenSession 的真重启序列（tl1570RestartedController），锚回读发生在
//  resume 后的首次 heal 之前。
func TestTL2015RestartIncidentShapes(t *testing.T) {
	t.Run("shrank_view_anchor_base_stops_misjudgment_diet", func(t *testing.T) {
		msgs := tl1570BigTurns(8) // estimate ≈11K ≥ 4750 line
		c := tl1570RestartedController(t, t.TempDir(), "tl2015-shrank.jsonl", msgs)
		// The incident anchor: base price BELOW the line (the last served view
		// was sendable) but coveredChars ABOVE the restored view (a fold landed
		// around shutdown) — the exact 20261204 15:29 shape.
		if err := agent.UpdateBranchMeta(c.SessionPath(), false, func(m *agent.BranchMeta) error {
			m.ContextBaseline = &agent.ContextBaselineMeta{
				ProviderName: tl1570ProvName,
				PromptTokens: 3000,
				CoveredChars: tl1570ViewChars(msgs) + 500,
				SampledAt:    time.Now().UTC(),
			}
			return nil
		}); err != nil {
			t.Fatalf("seed incident anchor: %v", err)
		}

		out := tl1570OpenSelfHeal(c)
		if out.Dieted || len(out.Actions) > 0 || out.BackupDir != "" {
			t.Fatalf("restart with a valid persisted anchor still misjudged and dieted (actual_tokens=0 shape): dieted=%v actions=%v backup=%q detail=%q",
				out.Dieted, out.Actions, out.BackupDir, out.Detail)
		}
		if !out.Healthy {
			t.Fatalf("session with a fresh anchor base below the line judged unhealthy: detail=%q", out.Detail)
		}
	})

	t.Run("no_anchor_estimate_overflow_blocked_with_notice", func(t *testing.T) {
		msgs := tl1570BigTurns(8)
		var notices []event.Event
		sink := event.FuncSink(func(ev event.Event) {
			if ev.Kind == event.Notice {
				notices = append(notices, ev)
			}
		})
		c := tl1570RestartedController(t, t.TempDir(), "tl2015-noanchor.jsonl", msgs, sink)

		out := tl1570OpenSelfHeal(c)
		if out.Dieted || len(out.Actions) > 0 || out.BackupDir != "" {
			t.Fatalf("estimate-only overflow must not auto-diet (tl2015 验收②): dieted=%v actions=%v backup=%q", out.Dieted, out.Actions, out.BackupDir)
		}
		if !strings.Contains(out.Detail, "diet_blocked_no_trusted_actual") {
			t.Fatalf("blocked outcome not reported: detail=%q", out.Detail)
		}
		found := false
		for _, n := range notices {
			if n.Code == "session_diet_estimate_only" {
				found = true
				if !strings.Contains(n.Detail, "estimate_tokens=") || !strings.Contains(n.Detail, "window_tokens=") {
					t.Fatalf("blocked notice lost its readings: detail=%q", n.Detail)
				}
			}
		}
		if !found {
			t.Fatalf("no session_diet_estimate_only notice emitted; notices=%d", len(notices))
		}
	})

	t.Run("destination_mismatch_anchor_blocked_not_dieted", func(t *testing.T) {
		// The 12-03 17:49 / 23:44 shapes: an anchor exists on disk but no
		// readable actual comes out of it (here: provider re-key). The verdict
		// must fall to the estimate leg and the estimate must not cut.
		msgs := tl1570BigTurns(8)
		c := tl1570RestartedController(t, t.TempDir(), "tl2015-destmismatch.jsonl", msgs)
		if err := agent.UpdateBranchMeta(c.SessionPath(), false, func(m *agent.BranchMeta) error {
			m.ContextBaseline = &agent.ContextBaselineMeta{
				ProviderName: "a-different-provider",
				PromptTokens: 3000,
				CoveredChars: tl1570ViewChars(msgs),
				SampledAt:    time.Now().UTC(),
			}
			return nil
		}); err != nil {
			t.Fatalf("seed foreign anchor: %v", err)
		}

		out := tl1570OpenSelfHeal(c)
		if out.Dieted || len(out.Actions) > 0 || out.BackupDir != "" {
			t.Fatalf("unreadable anchor fell through to an estimate-driven diet: dieted=%v actions=%v backup=%q", out.Dieted, out.Actions, out.BackupDir)
		}
		if !strings.Contains(out.Detail, "diet_blocked_no_trusted_actual") {
			t.Fatalf("blocked outcome not reported: detail=%q", out.Detail)
		}
	})

	t.Run("expired_anchor_blocked_not_dieted", func(t *testing.T) {
		msgs := tl1570BigTurns(8)
		c := tl1570RestartedController(t, t.TempDir(), "tl2015-expired.jsonl", msgs)
		if err := agent.UpdateBranchMeta(c.SessionPath(), false, func(m *agent.BranchMeta) error {
			m.ContextBaseline = &agent.ContextBaselineMeta{
				ProviderName: tl1570ProvName,
				PromptTokens: 3000,
				CoveredChars: tl1570ViewChars(msgs),
				SampledAt:    time.Now().Add(-25 * time.Hour).UTC(),
			}
			return nil
		}); err != nil {
			t.Fatalf("seed expired anchor: %v", err)
		}

		out := tl1570OpenSelfHeal(c)
		if out.Dieted || len(out.Actions) > 0 || out.BackupDir != "" {
			t.Fatalf("expired anchor fell through to an estimate-driven diet: dieted=%v actions=%v backup=%q", out.Dieted, out.Actions, out.BackupDir)
		}
		if !strings.Contains(out.Detail, "diet_blocked_no_trusted_actual") {
			t.Fatalf("blocked outcome not reported: detail=%q", out.Detail)
		}
	})

	t.Run("real_actual_over_window_still_diets", func(t *testing.T) {
		// 对偶（破坏即红）：锚在、实账确实超窗 → Diet 照常——修②的「禁裁」
		// 不得吃掉真超窗的自愈能力（tl1570 钉①③的Healthy面之外的触发面）。
		msgs := tl1570BigTurns(8)
		c := tl1570RestartedController(t, t.TempDir(), "tl2015-realover.jsonl", msgs)
		if err := agent.UpdateBranchMeta(c.SessionPath(), false, func(m *agent.BranchMeta) error {
			m.ContextBaseline = &agent.ContextBaselineMeta{
				ProviderName: tl1570ProvName,
				PromptTokens: 4800, // ≥ 0.95×5000
				CoveredChars: tl1570ViewChars(msgs) - 50,
				SampledAt:    time.Now().UTC(),
			}
			return nil
		}); err != nil {
			t.Fatalf("seed overflow anchor: %v", err)
		}

		out := tl1570OpenSelfHeal(c)
		if !out.Dieted {
			t.Fatalf("genuinely over-window session (trusted actual above the line) lost its diet: detail=%q", out.Detail)
		}
	})
}

package control

import (
	"fmt"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

// tl1955 端到端回归钉（SelfHealOpenSession，无 ContextBaseline 重启路径）：
//  1. 复现 2026-12-02 现场：~355K 真实 tokens 英文/代码混合会话 + 6 条 Diet
//     已剥离图片占位串，在重启无 ContextBaseline 时调用 SelfHealOpenSession(1_000_000)
//     必须判 healthy、零 Diet、零备份、零改写；
//  2. 破坏即红对偶：真实 >= 95% 窗口的超窗会话（无 ContextBaseline）仍必须触发 Diet。
func TestTL1955SelfHealOpenSessionWithoutBaseline(t *testing.T) {
	t.Run("incident_355k_with_6_stripped_placeholders_does_not_diet", func(t *testing.T) {
		codeBlock := strings.Repeat("func dispatchTurn(ctx context.Context, id string) error { return run(ctx, id) }\n", 10)
		proseBlock := strings.Repeat("Restart self-heal projection estimate should match real token scale closely. ", 10)

		msgs := []provider.Message{
			{Role: provider.RoleSystem, Content: "SYS"},
		}
		for i := 0; i < 6; i++ {
			msgs = append(msgs, provider.Message{
				Role:    provider.RoleUser,
				Content: fmt.Sprintf("screenshot %d: %s", i, proseBlock),
				Images:  []string{fmt.Sprintf("[image: embedded payload stripped, sha8=%08x, original in repair backup]", i+1)},
			})
		}
		for i := 0; i < 700; i++ {
			msgs = append(msgs,
				provider.Message{Role: provider.RoleUser, Content: proseBlock},
				provider.Message{Role: provider.RoleAssistant, Content: codeBlock},
			)
		}

		c := tl1570RestartedController(t, t.TempDir(), "tl1955-incident.jsonl", msgs)
		beforeLen := c.executor.Session().Len()

		sessionSelfHealGate = func() bool { return true }
		out := c.SelfHealOpenSession(1_000_000)
		if !out.Healthy || out.Dieted || len(out.Actions) > 0 || out.BackupDir != "" {
			t.Fatalf("355K session with 6 stripped placeholders false-triggered Diet: healthy=%v dieted=%v actions=%v backup=%q detail=%q",
				out.Healthy, out.Dieted, out.Actions, out.BackupDir, out.Detail)
		}
		if afterLen := c.executor.Session().Len(); afterLen != beforeLen {
			t.Fatalf("session length mutated without Diet: %d -> %d", beforeLen, afterLen)
		}
	})

	t.Run("real_over_window_without_baseline_blocked_for_manual_confirmation", func(t *testing.T) {
		// tl2015 重钉：无 baseline 时估算超窗曾直接 Diet（tl1955 时代的保护钉）；
		// tl2015 验收②改成禁自动裁——实测缺失时宁可少裁不错裁，估算超窗降级为
		// WARN + 候人工确认（修复面板）。会话数据零改写。
		const window = 100_000
		chunk := strings.Repeat("0123456789", 1000) // 10,000 bytes ≈ 2,500 tokens
		msgs := []provider.Message{
			{Role: provider.RoleSystem, Content: "SYS"},
		}
		for i := 0; i < 40; i++ { // ~100,000 tokens >= 95,000
			role := provider.RoleUser
			if i%2 == 1 {
				role = provider.RoleAssistant
			}
			msgs = append(msgs, provider.Message{Role: role, Content: chunk})
		}

		c := tl1570RestartedController(t, t.TempDir(), "tl1955-overflow.jsonl", msgs)
		beforeLen := c.executor.Session().Len()

		sessionSelfHealGate = func() bool { return true }
		out := c.SelfHealOpenSession(window)
		if out.Dieted || len(out.Actions) > 0 || out.BackupDir != "" {
			t.Fatalf("estimate-only overflow must not auto-diet (tl2015 验收②): dieted=%v actions=%v backup=%q", out.Dieted, out.Actions, out.BackupDir)
		}
		if !strings.Contains(out.Detail, "diet_blocked_no_trusted_actual") {
			t.Fatalf("blocked outcome not reported: detail=%q", out.Detail)
		}
		if afterLen := c.executor.Session().Len(); afterLen != beforeLen {
			t.Fatalf("session mutated without Diet: %d -> %d", beforeLen, afterLen)
		}
	})
}

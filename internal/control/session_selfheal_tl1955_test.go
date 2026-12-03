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

	t.Run("real_over_window_without_baseline_still_diets", func(t *testing.T) {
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
		if !out.Dieted {
			t.Fatalf("real over-window session failed to trigger Diet: %+v", out)
		}
		if afterLen := c.executor.Session().Len(); afterLen >= beforeLen {
			t.Fatalf("Diet did not fold over-window session: %d -> %d", beforeLen, afterLen)
		}
	})
}

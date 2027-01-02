package control

// tl2680（tl2485 r3）· steer 当轮消费 invocations 三面钉：loader 展开面
// （Text 含 skill-pin 正文、Display 保持斜杠，两面分离）、记账面（与泵同一
// id 派生）、准入面（撤 inline 否决，保留 subagent 否决）。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/sessioninbox"
	"reasonix/internal/skill"
)

// tl2680SteerSkillFixture builds a controller whose skill set holds one inline
// skill plus a reloadable usage store, so the steer loader can resolve, expand
// and record the entity.
func tl2680SteerSkillFixture(t *testing.T) (*Controller, *skill.Store, string) {
	t.Helper()
	home, dir, root := t.TempDir(), t.TempDir(), t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "REASONIX_HOME", "REASONIX_STATE_HOME"} {
		t.Setenv(key, home)
	}
	const path = ".reasonix/skills/guide.md"
	const body = "---\ndescription: fixture\n---\nsteer-guide-body-marker"
	writeControlSkill(t, root, path, body)
	store := skill.New(skill.Options{HomeDir: home, ProjectRoot: root, DisableBuiltins: true})
	store.ConfigureUsage(dir, "desktop")
	c := historyBackedController(t, nil)
	c.skills.store = store
	t.Cleanup(func() {
		c.Close()
		c.autosaveWG.Wait()
		_ = os.Remove(filepath.Join(root, path))
	})
	return c, store, dir
}

// ① loader 展开面：模型侧载荷含技能渲染正文，Display 保持斜杠原文。
func TestSteerLoaderExpandsSkillEntitiesIntoPayloadTL2680(t *testing.T) {
	c, store, usageDir := tl2680SteerSkillFixture(t)
	st, err := c.ensureInbox()
	if err != nil {
		t.Fatal(err)
	}
	const slashBody = "/guide 检查一下这段话"
	rec, err := c.EnqueueInbox(InboxRequest{
		Intent:      sessioninbox.IntentSteer,
		Submit:      slashBody,
		Invocations: []InvocationRequest{{Name: "guide", Kind: "skill"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 消费边界要求 item 处于 steer_accepted（准入先置状态、轮 gap 才消费）。
	if err := st.SetState(rec.ItemID, sessioninbox.StateSteerAccepted, ""); err != nil {
		t.Fatal(err)
	}
	payload, err := inboxSteerLoaderWithSkills(st, rec.ItemID, store, &c.skills)()
	if err != nil {
		t.Fatalf("loader: %v", err)
	}
	// 模型侧：技能渲染正文进入载荷（skill-pin 固定形态 + body 标记 + 任务文本），
	// 不再是裸斜杠原文——破坏即红对照：撤 loader 展开（回退只读 SubmitText）
	// 后 Text 退回 "/guide 检查一下这段话"，此处立即红。
	if !strings.Contains(payload.Text, `<skill-pin name="guide">`) {
		t.Fatalf("payload text missing skill-pin rendering: %q", payload.Text)
	}
	if !strings.Contains(payload.Text, "steer-guide-body-marker") {
		t.Fatalf("payload text missing rendered skill body: %q", payload.Text)
	}
	if !strings.Contains(payload.Text, "检查一下这段话") {
		t.Fatalf("payload text lost the task text: %q", payload.Text)
	}
	// 用户侧：Display 保持斜杠形态（SteerCard 徽章提取器的输入契约）。
	if payload.Display != slashBody {
		t.Fatalf("display face = %q, want the slash-form %q", payload.Display, slashBody)
	}
	// 记账面：展开注入的实体命中 usage store，invocation id 与轮末泵同一派生。
	r, err := store.UsageHistory(usageDir, nil)
	if err != nil || len(r.Items) != 1 {
		t.Fatalf("usage history = %+v %v", r, err)
	}
	calls := r.Items[0].Calls
	if len(calls) != 1 {
		t.Fatalf("usage calls = %d, want exactly 1", len(calls))
	}
	if calls[0].ID != inboxInvocationReceiptID(rec.ItemID, skill.RunInline, 0) {
		t.Fatalf("usage id %q does not join the turn-end pump id space", calls[0].ID)
	}
	if calls[0].Result != "loaded" || calls[0].Entry != "composer" {
		t.Fatalf("usage receipt = %+v, want loaded/composer", calls[0])
	}
}

// ① 对偶：纯文本 steer（无实体）的 loader 载荷面逐字节同形——Text 即原文，
// Display 恒空（所有消费端 fallback Text，行为不变）。
func TestSteerLoaderPlainStaysInvocationFreeTL2680(t *testing.T) {
	c, store, _ := tl2680SteerSkillFixture(t)
	st, err := c.ensureInbox()
	if err != nil {
		t.Fatal(err)
	}
	rec, err := c.EnqueueInbox(InboxRequest{Intent: sessioninbox.IntentSteer, Submit: "plain guidance text"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetState(rec.ItemID, sessioninbox.StateSteerAccepted, ""); err != nil {
		t.Fatal(err)
	}
	payload, err := inboxSteerLoaderWithSkills(st, rec.ItemID, store, &c.skills)()
	if err != nil {
		t.Fatalf("loader: %v", err)
	}
	if payload.Text != "plain guidance text" || payload.Display != "" {
		t.Fatalf("plain steer faces drifted: text=%q display=%q", payload.Text, payload.Display)
	}
}

// ③ 准入面：canSteerEnvelope 撤 inline 实体否决、保留 subagent 否决。
func TestCanSteerEnvelopeEntityVetoScopesTL2680(t *testing.T) {
	c := historyBackedController(t, nil)
	inline := sessioninbox.PromptEnvelope{SubmitText: "with skill", Invocations: []sessioninbox.StructuredInvocation{{Name: "guide", Kind: "skill"}}}
	if !c.canSteerEnvelope(inline) {
		t.Fatal("inline skill chip still vetoes mid-turn steering (tl2680 lift missing)")
	}
	subagent := sessioninbox.PromptEnvelope{SubmitText: "with subagent", Invocations: []sessioninbox.StructuredInvocation{{Name: "child", Kind: "subagent"}}}
	if c.canSteerEnvelope(subagent) {
		t.Fatal("subagent chip lost its veto (the turn-end pump is the only complete execution path)")
	}
	plain := sessioninbox.PromptEnvelope{SubmitText: "plain"}
	if !c.canSteerEnvelope(plain) {
		t.Fatal("plain steer envelope must stay steerable")
	}
}

// ②③ 端到端对偶：带 subagent 实体的 steer 仍降级 queued_followup（子代理
// 编排只能在完整轮里执行）；inline skill 即时注入——desktop 侧主测试钉全链路。
func TestStructuredSteerSubagentStillDegradesToPumpTL2680(t *testing.T) {
	home, _, root := t.TempDir(), t.TempDir(), t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "REASONIX_HOME", "REASONIX_STATE_HOME"} {
		t.Setenv(key, home)
	}
	writeControlSkill(t, root, ".reasonix/skills/child.md", "---\ndescription: fixture\nrunAs: subagent\n---\nagent")
	store := skill.New(skill.Options{HomeDir: home, ProjectRoot: root, DisableBuiltins: true})
	c, prov, release, done, _ := steerImageFixture(t, "custom/vision-pro")
	c.skills.store = store
	c.Submit("initial turn")
	select {
	case <-prov.started:
	case <-time.After(inboxDispatchTestTimeout):
		t.Fatal("initial turn did not start")
	}
	rec, err := c.EnqueueInbox(InboxRequest{
		Intent: sessioninbox.IntentSteer, Submit: "chip task",
		Invocations: []InvocationRequest{{Name: "child", Kind: "subagent"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.TrySteerInboxItem(rec.ItemID)
	if err != nil || got.Disposition != sessioninbox.DispositionQueuedFollowup {
		t.Fatalf("subagent chip disposition = %+v %v, want queued_followup (pump degrades)", got, err)
	}
	meta, _, err := c.ReadInboxItem(rec.ItemID)
	if err != nil || meta.Intent != sessioninbox.IntentFollowup {
		t.Fatalf("subagent chip intent = %+v %v, want followup", meta, err)
	}
	release.Do(func() { close(prov.release) })
	waitForDone(t, done)
	waitIdle(t, c)
}

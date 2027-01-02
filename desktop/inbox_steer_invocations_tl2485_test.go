package main

// tl2485 · steer 结构化构造（r2：实体冻结进 durable envelope，纯文本对偶不
// 造结构）与消费回归钉（r3/tl2680：当轮注入+技能真展开，载荷断言见测试内）。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/sessioninbox"
	"reasonix/internal/skill"
	"reasonix/internal/tool"

	desktopremote "reasonix/desktop/internal/desktop/remote"
)

// steerStartedTurn starts a blocked turn on the shared steer test scaffold and
// returns the exact turn id the mid-turn fence requires.
func steerStartedTurn(t *testing.T, app *App, tab *WorkspaceTab, prov *blockingSteerProvider, submissionID string) string {
	t.Helper()
	start, err := app.StartTurnForTab(tab.ID, "hold this turn", submissionID)
	if err != nil {
		t.Fatalf("StartTurnForTab: %v", err)
	}
	select {
	case <-prov.started:
	case <-time.After(5 * time.Second):
		t.Fatal("turn runner did not start")
	}
	return start.TurnID
}

func releaseSteerTurn(t *testing.T, releaseOnce *sync.Once, prov *blockingSteerProvider, terminal <-chan event.Event) {
	t.Helper()
	releaseOnce.Do(func() { close(prov.release) })
	select {
	case <-terminal:
	case <-time.After(10 * time.Second):
		t.Fatal("turn did not reach terminal state")
	}
}

// steerInvocationsTestAppWithTurn is steerNoticeTestAppWithTurn plus the
// tl2680 observation surfaces: a real inline skill, a usage store, provider
// request recording (model face) and captured Steer event text (user face).
func steerInvocationsTestAppWithTurn(t *testing.T) (*App, *WorkspaceTab, *blockingSteerProvider, *sync.Once, <-chan event.Event, *skill.Store, string, *[]string) {
	t.Helper()
	home := isolateDesktopUserDirs(t)
	root := robustTempDir(t)
	usageDir := robustTempDir(t)
	skillDir := filepath.Join(root, ".reasonix", "skills")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	const skillBody = "---\ndescription: 说人话改写\n---\n把输入改写成通俗的人话，保留全部事实。"
	if err := os.WriteFile(filepath.Join(skillDir, "shuorenhua.md"), []byte(skillBody), 0o644); err != nil {
		t.Fatal(err)
	}
	store := skill.New(skill.Options{HomeDir: home, ProjectRoot: root, DisableBuiltins: true})
	store.ConfigureUsage(usageDir, "desktop")

	// Windows: a running turn goroutine holds file handles on the session
	// dir, and t.TempDir's RemoveAll races them (unlinkat: directory not
	// empty). Use a manual temp dir removed by the test itself after Close.
	dir, err := os.MkdirTemp("", "steer-invocations-test")
	if err != nil {
		t.Fatal(err)
	}
	prov := &blockingSteerProvider{started: make(chan struct{}), release: make(chan struct{})}
	sess := agent.NewSession("sys")
	exec := agent.New(prov, tool.NewRegistry(), sess, agent.Options{}, event.Discard)
	sink := newTabSink("tab-steer-invocations", nil, context.Background())
	terminal := make(chan event.Event, 1)
	steerTexts := &[]string{}
	sink.SetBotSink(event.FuncSink(func(e event.Event) {
		switch e.Kind {
		case event.TurnDone:
			terminal <- e
		case event.Steer:
			*steerTexts = append(*steerTexts, e.Text)
		}
	}))
	ctrl := control.New(control.Options{
		Runner: exec, Executor: exec, Sink: sink,
		SessionDir:  dir,
		SessionPath: filepath.Join(dir, "s.jsonl"),
		SkillStore:  store,
	})
	// Cleanup order matters: t.Cleanup runs LIFO, so the release-once closure
	// (registered later) runs BEFORE this ctrl.Close — a blocked provider
	// goroutine must be released before Close waits on the autosave waitgroup.
	t.Cleanup(func() {
		ctrl.Close()
		time.Sleep(200 * time.Millisecond)
		_ = os.RemoveAll(dir)
	})
	tab := &WorkspaceTab{ID: sink.TabID, Scope: "global", Ready: true, Ctrl: ctrl, Sink: sink}
	app := &App{registry: desktopremote.NewRegistry(), tabs: map[string]*WorkspaceTab{tab.ID: tab}, activeTabID: tab.ID}
	setSinkApp(sink, app)

	codes := &[]string{}
	sink.RuntimeEvents.EmitFn = func(_ context.Context, _ string, payload ...any) {
		for _, p := range payload {
			switch wire := p.(type) {
			case wireEventTab:
				if wire.Code != "" {
					*codes = append(*codes, wire.Code)
				}
			case tabcore.CorrelatedWireEventTab:
				if wire.Code != "" {
					*codes = append(*codes, wire.Code)
				}
			}
		}
	}
	sink.SetContext(context.Background())

	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(prov.release) }) })
	return app, tab, prov, &releaseOnce, terminal, store, usageDir, steerTexts
}

// 正例：structured steer 冻结进 durable envelope（同一注入点/envelope 字段）。
// tl2680 恢复 steer_accepted（撤 0b0d2c03a3 实体否决）并钉两面分离：模型侧
// 载荷含 skill-pin 渲染正文；用户侧 Steer 事件保持斜杠形态（徽章输入契约）。
func TestSteerWithInvocationsFreezesEntitiesIntoDurableEnvelope(t *testing.T) {
	app, tab, prov, releaseOnce, terminal, store, usageDir, steerTexts := steerInvocationsTestAppWithTurn(t)

	turnID := steerStartedTurn(t, app, tab, prov, "submission-tl2485r2")

	const slashBody = "/shuorenhua 检查一下这段话"
	rec, err := app.EnqueueInboxSteerForTurnWithInvocations(
		tab.ID, turnID, slashBody, slashBody,
		[]InvocationRequest{{Name: "shuorenhua", Kind: "skill", Offset: 0}},
		"tl2485r2-structured-1",
	)
	if err != nil {
		t.Fatalf("EnqueueInboxSteerForTurnWithInvocations: %v", err)
	}
	if rec.Disposition != string(sessioninbox.DispositionSteerAccepted) {
		t.Fatalf("disposition = %q, want steer_accepted", rec.Disposition)
	}
	_, env, err := tab.Ctrl.ReadInboxItem(rec.ItemID)
	if err != nil {
		t.Fatalf("ReadInboxItem: %v", err)
	}
	if len(env.Invocations) != 1 {
		t.Fatalf("envelope invocations = %d, want 1 (construction must freeze the entities)", len(env.Invocations))
	}
	if env.Invocations[0].Name != "shuorenhua" || env.Invocations[0].Kind != "skill" {
		t.Fatalf("frozen invocation = %+v, want {shuorenhua skill}", env.Invocations[0])
	}
	// 注入/notice 文本面不变：submit 仍是斜杠形态原文。
	if env.SubmitText != slashBody || env.DisplayText != slashBody {
		t.Fatalf("steer faces drifted: display=%q submit=%q, want %q", env.DisplayText, env.SubmitText, slashBody)
	}
	releaseSteerTurn(t, releaseOnce, prov, terminal)

	// 模型侧：第二轮请求（轮收尾 flush 消费 steer 后的注入轮）的 user 消息
	// 含技能渲染正文（skill-pin + body 标记）——破坏即红对照：撤 loader 展开
	// （回退只读 SubmitText）后载荷退回斜杠原文，此断言立即红。
	if len(prov.requests) < 2 {
		t.Fatalf("steer never produced a second provider request (%d recorded)", len(prov.requests))
	}
	injected := ""
	for _, msg := range prov.requests[len(prov.requests)-1].Messages {
		if msg.Role == "user" && strings.Contains(msg.Content, "检查一下这段话") {
			injected = msg.Content
		}
	}
	if injected == "" {
		t.Fatal("expanded steer payload never reached the provider")
	}
	if !strings.Contains(injected, `<skill-pin name="shuorenhua">`) {
		t.Fatalf("model-side payload missing skill-pin rendering: %q", injected)
	}
	if !strings.Contains(injected, "把输入改写成通俗的人话") {
		t.Fatalf("model-side payload missing rendered skill body: %q", injected)
	}
	// 用户侧：Steer 事件文本保持斜杠形态——撤 Display 分离后事件文本变成展开
	// 正文（技能正文裸露进消息面），此断言立即红。
	if len(*steerTexts) != 1 || (*steerTexts)[0] != slashBody {
		t.Fatalf("steer event texts = %q, want exactly the slash-form %q", *steerTexts, slashBody)
	}
	// 记账：tl2613 台账命中一条 loaded（与轮末泵同一 id 派生——id 与
	// inbox item 关联，可 join）。
	r, err := store.UsageHistory(usageDir, nil)
	if err != nil || len(r.Items) != 1 {
		t.Fatalf("usage history = %+v %v", r, err)
	}
	calls := r.Items[0].Calls
	if len(calls) != 1 || calls[0].Result != "loaded" {
		t.Fatalf("usage calls = %+v, want exactly one loaded receipt", calls)
	}
	if calls[0].ID == "" {
		t.Fatal("usage receipt lost its invocation id (must join the inbox id space)")
	}
}

// 对偶负例：纯文本 steer（旧入口，无实体参数）的 envelope 保持无 invocation
// 结构——构造入口补齐不得让纯文本路径凭空造结构；载荷与事件面逐字节不变。
func TestPlainSteerEnvelopeStaysInvocationFree(t *testing.T) {
	app, tab, prov, releaseOnce, terminal, _, _, steerTexts := steerInvocationsTestAppWithTurn(t)

	turnID := steerStartedTurn(t, app, tab, prov, "submission-tl2485r2-plain")

	rec, err := app.EnqueueInboxSteerForTurn(tab.ID, turnID, "plain guidance text", "plain guidance text", "tl2485r2-plain-1")
	if err != nil {
		t.Fatalf("EnqueueInboxSteerForTurn: %v", err)
	}
	_, env, err := tab.Ctrl.ReadInboxItem(rec.ItemID)
	if err != nil {
		t.Fatalf("ReadInboxItem: %v", err)
	}
	if len(env.Invocations) != 0 || env.Invocation != nil {
		t.Fatalf("plain steer envelope grew invocation structure: %+v / %+v", env.Invocations, env.Invocation)
	}
	releaseSteerTurn(t, releaseOnce, prov, terminal)
	// 事件面逐字节不变：纯文本 steer 的 Steer 事件文本就是原文，无技能结构。
	if len(*steerTexts) != 1 || (*steerTexts)[0] != "plain guidance text" {
		t.Fatalf("plain steer event texts = %q, want exactly the original text", *steerTexts)
	}
}

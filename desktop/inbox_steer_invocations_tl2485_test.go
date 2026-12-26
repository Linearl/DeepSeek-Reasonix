package main

// tl2485 r2 构造面回归钉：structured steer 的技能实体必须冻结进 durable
// envelope（同一 EnqueueInbox 注入点）；纯文本 steer 不造结构（对偶负例），
// 注入文本面逐字节不变。

import (
	"sync"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/sessioninbox"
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

// 正例：structured steer（带技能实体）冻结进 durable envelope——同一注入点、
// 同一 envelope 字段；display/submit 文本面与纯文本 steer 逐字节同形（mid-turn
// 注入文本与 steer notice 面所见不变）。
func TestSteerWithInvocationsFreezesEntitiesIntoDurableEnvelope(t *testing.T) {
	app, tab, _, prov, releaseOnce, terminal := steerNoticeTestAppWithTurn(t)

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
}

// 对偶负例：纯文本 steer（旧入口，无实体参数）的 envelope 保持无 invocation
// 结构——构造入口补齐不得让纯文本路径凭空造结构。
func TestPlainSteerEnvelopeStaysInvocationFree(t *testing.T) {
	app, tab, _, prov, releaseOnce, terminal := steerNoticeTestAppWithTurn(t)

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
}

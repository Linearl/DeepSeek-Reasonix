package control

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/event"
)

// tl2256: admission 点 mint 一次 → announce 携带（wire messageId）→ run ctx
// stamp → agent run_loop 消费为 transcript user message 的 ID。本文件钉
// control 层的贯通半边：announce.MessageID 与 runner 实际收到的 slot id
// 逐字节相等（live/hydrate/重放三通道同 id 的写侧前提）。agent 侧消费语义
// （take-once / AddBatch 保留预置 id）由 internal/agent
// turn_message_id_tl2256_test.go + session_ids_test.go 钉。
//
// 破坏即红对偶：
//  - 撤 RunInboxTurn 的 msgID mint/emit 参数 → MessageIDEmpty 红；
//  - 撤 run 闭包的 WithTurnUserMessageID stamp → SlotIDMismatch 红；
//  - 两处 stamp 用的 id 不是同一个 mint 值（各自 NewMessageID）→ 同样红。

type messageIDProbeRunner struct {
	mu  sync.Mutex
	ids []string
}

func (r *messageIDProbeRunner) Run(ctx context.Context, _ string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ids = append(r.ids, agent.TakeTurnUserMessageID(ctx))
	return nil
}

func (r *messageIDProbeRunner) taken() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.ids...)
}

func newMessageIDProbeController(t *testing.T, rec *inboxUserInputRecorder, runner *messageIDProbeRunner) *Controller {
	t.Helper()
	dir := t.TempDir()
	c := New(Options{
		Runner:      runner,
		Sink:        event.FuncSink(rec.record),
		SessionDir:  dir,
		SessionPath: filepath.Join(dir, "session.jsonl"),
	})
	t.Cleanup(func() {
		c.Close()
		c.autosaveWG.Wait()
	})
	return c
}

func TestRunInboxTurnAnnounceAndRunShareMessageID(t *testing.T) {
	rec := &inboxUserInputRecorder{}
	runner := &messageIDProbeRunner{}
	c := newMessageIDProbeController(t, rec, runner)
	snap, err := c.EnqueueInbox(InboxRequest{Intent: "followup", Display: "三通道同 id 探针", Submit: "三通道同 id 探针"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.RunInboxTurn(context.Background(), snap.ItemID); err != nil {
		t.Fatal(err)
	}
	events := rec.userInputEvents()
	if len(events) != 1 {
		t.Fatalf("UserInput events = %d, want 1", len(events))
	}
	announced := events[0].MessageID
	if announced == "" {
		t.Fatal("announce MessageID empty — mint/emit 桥断（红）")
	}
	taken := runner.taken()
	if len(taken) != 1 {
		t.Fatalf("runner saw %d ctx ids, want 1", len(taken))
	}
	if taken[0] != announced {
		t.Fatalf("SlotIDMismatch: announce id %q != run slot id %q（stamp 桥断，红）", announced, taken[0])
	}
}

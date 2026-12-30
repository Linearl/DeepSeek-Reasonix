package control

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2595（2026-12-29 用户指定，宪法 D13 退役）：「运行中编辑重发」实验退役——
// 回合运行中不允许从历史用户消息中止并回溯重发。本文件是 control 面退役钉
// （tl2594 同款先例），任务书验收 3 反例断言逐条落钉，任一回潮即红：
//   - 反例①「旧开关可重启专用分支」→ Controller 与 TurnControl 都不得再
//     声明 EditAndResend（反射负钉）；
//   - 反例②「旧桥接仍可调用」→ desktop 包负钉
//     （settings_retired_edit_resend_tl2595_test.go），本文件钉接口面；
//   - 反例③「运行时触发自动停轮」→ 退役的是三级终止升级（L2 force grace /
//     L3 force abandon）+ 清 parked 队列 + fork 截断 + 原子重发的专用编排；
//     运行中提交落既有 parked 排队面（其优雅让轮是 tl1544 之前的排队语义，
//     c1930ef64f）。行为钉见 TestRunningEditedSubmitTakesTheQueuePath：
//     不分叉、历史保全、排队体不被清、编辑稿以 Edited 元数据按后续轮落账；
//   - 反例④「普通编辑被一并移除」→ SubmitEditedDisplay 必须仍在接口上。

// editResendRetiredGateProvider answers every round with the same read_file
// tool call while the gate is closed; once the gate closes it returns a final
// text so the running turn completes on its own. Identical shape to the retired
// tl1544 test fixture — reused here to HOLD a turn running while the retired
// pins observe the queue-path semantics.
type editResendRetiredGateProvider struct {
	gateCh chan struct{}
	close  sync.Once
}

func (p *editResendRetiredGateProvider) Name() string { return "edit-resend-retired-gate" }

func (p *editResendRetiredGateProvider) Stream(ctx context.Context, _ provider.Request) (<-chan provider.Chunk, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case <-p.gateCh:
		ch := make(chan provider.Chunk, 2)
		ch <- provider.Chunk{Type: provider.ChunkText, Text: "retired-pin answer"}
		close(ch)
		return ch, nil
	default:
		ch := make(chan provider.Chunk, 2)
		ch <- provider.Chunk{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{
			ID:        fmt.Sprintf("call-%d", time.Now().UnixNano()),
			Name:      "read_file",
			Arguments: `{"path":"gate.txt"}`,
		}}
		close(ch)
		return ch, nil
	}
}

func (p *editResendRetiredGateProvider) closeGate() {
	p.close.Do(func() { close(p.gateCh) })
}

// editResendRetiredGateTool mirrors the retired fixture's gate tool.
type editResendRetiredGateTool struct {
	prov *editResendRetiredGateProvider
}

func (t *editResendRetiredGateTool) Name() string        { return "read_file" }
func (t *editResendRetiredGateTool) Description() string { return "gate tool" }
func (t *editResendRetiredGateTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`)
}
func (t *editResendRetiredGateTool) ReadOnly() bool { return true }
func (t *editResendRetiredGateTool) Execute(ctx context.Context, _ json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return "gate held", nil
}

func newEditResendRetiredRunningController(t *testing.T) (*Controller, *editResendRetiredGateProvider) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "edit-resend-retired.jsonl")
	prov := &editResendRetiredGateProvider{gateCh: make(chan struct{})}
	reg := tool.NewRegistry()
	reg.Add(&editResendRetiredGateTool{prov: prov})
	exec := agent.New(prov, reg, agent.NewSession("sys"), agent.Options{}, event.Discard)
	c := New(Options{
		Runner:      exec,
		Executor:    exec,
		Sink:        event.Discard,
		SessionDir:  dir,
		SessionPath: path,
	})
	t.Cleanup(func() { c.Close(); c.autosaveWG.Wait() })
	return c, prov
}

// TestEditResendSurfaceExtinct pins 反例①/④：专用方法在 Controller 与
// TurnControl 接口上双双消亡，而普通编辑提交入口 SubmitEditedDisplay 必须仍在
// ——退役只摘「运行中编辑重发」，不连带摘普通编辑链。
func TestEditResendSurfaceExtinct(t *testing.T) {
	if m, ok := reflect.TypeFor[*Controller]().MethodByName("EditAndResend"); ok {
		t.Fatalf("tl2595: Controller.EditAndResend must stay gone (旧专用分支回潮即红; found %s)", m.Name)
	}
	if m, ok := reflect.TypeFor[TurnControl]().MethodByName("EditAndResend"); ok {
		t.Fatalf("tl2595: TurnControl.EditAndResend must stay gone (旧接口面回潮即红; found %s)", m.Name)
	}
	if _, ok := reflect.TypeFor[TurnControl]().MethodByName("SubmitEditedDisplay"); !ok {
		t.Fatal("tl2595: TurnControl.SubmitEditedDisplay must survive (普通编辑链被一并移除即红)")
	}
	if _, ok := reflect.TypeFor[*Controller]().MethodByName("SubmitEditedDisplay"); !ok {
		t.Fatal("tl2595: Controller.SubmitEditedDisplay must survive (普通编辑链被一并移除即红)")
	}
}

// TestRunningEditedSubmitTakesTheQueuePath pins 反例③：回合运行中经普通编辑链
// 提交编辑稿，走的是既有 parked 排队面——排队语义自带优雅让轮（tl1544 之前的
// 既有行为），退役掉的三级终止升级/fork 截断/清队列/原子重发不得复活：
//   - session 文件永不换（旧编排的 fork 截断会换 head，回潮即红）；
//   - 原轮历史保全（"old prompt" 与轮内记录不被截掉）；
//   - 先于编辑稿排队的 body 不被清（旧编排「清空排队」回潮即红：被清的排队
//     体永远不会以 user 消息落进转录）；
//   - 编辑稿以 Edited=true + Original 元数据按后续轮落账并完成（普通编辑链
//     存活，反例④）。
func TestRunningEditedSubmitTakesTheQueuePath(t *testing.T) {
	c, prov := newEditResendRetiredRunningController(t)

	c.SubmitDisplay("old prompt", "old prompt")
	deadline := time.Now().Add(controlTestReceiveWindow)
	for {
		if c.RuntimeStatus().Running && len(c.Checkpoints()) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the running turn never opened its checkpoint")
		}
		time.Sleep(time.Millisecond)
	}
	pathBefore := c.SessionPath()

	// 运行中先排队一个普通 body，再提交编辑稿——两者都只能落既有 parked 面。
	// 旧 EditAndResend 若复活，会在编排里清空 parked 队列：A 的 body 被丢弃，
	// "queued A" 永不落转录——本断言即红。
	c.SubmitDisplay("queued A", "queued A")
	c.SubmitEditedDisplay("old prompt EDITED", "old prompt EDITED", "old prompt")

	// 放行运行轮；FIFO 依序清账：A、编辑稿各自作为后续轮发出并完成。
	prov.closeGate()
	waitForEditResendRetiredSettle(t, c)

	msgs := c.executor.Session().Snapshot()
	found := map[string]bool{}
	var edited *provider.Message
	answers := 0
	for i := range msgs {
		m := msgs[i]
		switch {
		case m.Role == provider.RoleUser && strings.Contains(agent.UserMessageText(m), "old prompt EDITED"):
			found["edited"] = true
			edited = &msgs[i]
		case m.Role == provider.RoleUser && strings.Contains(agent.UserMessageText(m), "old prompt"):
			found["original"] = true
		case m.Role == provider.RoleUser && strings.Contains(agent.UserMessageText(m), "queued A"):
			found["queuedA"] = true
		case m.Role == provider.RoleAssistant && strings.Contains(agent.DisplayAssistantText(m.Content), "retired-pin answer"):
			answers++
		}
	}
	if !found["original"] {
		t.Fatalf("tl2595: the original prompt must survive (fork 截断回潮即红): %+v", msgs)
	}
	if !found["queuedA"] {
		t.Fatalf("tl2595: the body queued ahead of the edit must survive (旧编排「清空排队」回潮即红): %+v", msgs)
	}
	if !found["edited"] {
		t.Fatalf("tl2595: the edited follow-up never landed (普通编辑链被一并移除即红): %+v", msgs)
	}
	if edited == nil || !edited.Edited || edited.Original != "old prompt" {
		t.Fatalf("tl2595: Edited metadata wrong: Edited=%v Original=%q", edited != nil && edited.Edited, func() string {
			if edited != nil {
				return edited.Original
			}
			return ""
		}())
	}
	if answers < 1 {
		t.Fatalf("tl2595: the follow-up turns never answered: %+v", msgs)
	}
	if c.SessionPath() != pathBefore {
		t.Fatalf("tl2595: the session must never fork: %s -> %s", pathBefore, c.SessionPath())
	}
}

// waitForEditResendRetiredSettle waits until the edited follow-up user message
// lands AND the transcript's last message is its own assistant answer — ruling
// out the transient "message recorded, follow-up turn not yet admitted" window
// between the parked drain and the second turn.
func waitForEditResendRetiredSettle(t *testing.T, c *Controller) {
	t.Helper()
	deadline := time.Now().Add(controlTestReceiveWindow)
	for {
		msgs := c.executor.Session().Snapshot()
		idle := !c.RuntimeStatus().Running
		last := msgs[len(msgs)-1]
		found := false
		for _, m := range msgs {
			if m.Role == provider.RoleUser && strings.Contains(agent.UserMessageText(m), "old prompt EDITED") {
				found = true
			}
		}
		if idle && found && last.Role == provider.RoleAssistant && strings.Contains(agent.DisplayAssistantText(last.Content), "retired-pin answer") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the edited follow-up never settled (idle=%v found=%v last=%s %q)", idle, found, last.Role, agent.DisplayAssistantText(last.Content))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

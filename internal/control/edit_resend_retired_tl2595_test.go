package control

// tl2595（2026-12-29 用户指定，宪法 D13 退役）：「运行中编辑重发」实验退役——
// 回合运行中不允许从历史用户消息中止并回溯重发。本文件是 control 面的退役钉
// （tl2594 同款先例），任务书验收 3 的反例断言逐条落钉，任一回潮即红：
//   - 反例①「旧开关可重启专用分支」→ 专用分支的载体已整体消亡：Controller 与
//     TurnControl 接口都不得再声明 EditAndResend（反射负钉）；
//   - 反例②「旧桥接仍可调用」→ 桥接面负钉在 desktop 包
//     （settings_retired_edit_resend_tl2595_test.go），本文件钉接口面；
//   - 反例③「运行时触发自动停轮」→ 回合运行中提交编辑（普通编辑链的
//     SubmitEditedDisplay 入口）绝不触发停轮/分叉/截断：Running 持续为真、
//     运行轮从未收到 cancel、session 文件不换——编辑稿按既有 parked 排队面
//     在本轮结束后作为后续轮发出；
//   - 反例④「普通编辑被一并移除」→ SubmitEditedDisplay 必须仍在接口上，且
//     运行中提交的编辑稿最终落进转录（链路存活）。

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

// editResendRetiredGateProvider answers every round with the same read_file
// tool call while the gate is closed; once the gate closes it returns a final
// text so the running turn completes on its own. Identical shape to the retired
// tl1544 test fixture — reused here to HOLD a turn running while the retired
// pins observe that nothing stops it.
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

// editResendRetiredGateTool records whether the turn context ever fired a
// cancel mid-loop — the fingerprint of an auto-stop (反例③的探针).
type editResendRetiredGateTool struct {
	prov      *editResendRetiredGateProvider
	sawCancel bool
}

func (t *editResendRetiredGateTool) Name() string        { return "read_file" }
func (t *editResendRetiredGateTool) Description() string { return "gate tool" }
func (t *editResendRetiredGateTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`)
}
func (t *editResendRetiredGateTool) ReadOnly() bool { return true }
func (t *editResendRetiredGateTool) Execute(ctx context.Context, _ json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		t.sawCancel = true
		return "", err
	}
	return "gate held", nil
}

func newEditResendRetiredRunningController(t *testing.T) (*Controller, *editResendRetiredGateProvider, *editResendRetiredGateTool) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "edit-resend-retired.jsonl")
	prov := &editResendRetiredGateProvider{gateCh: make(chan struct{})}
	gateTool := &editResendRetiredGateTool{prov: prov}
	reg := tool.NewRegistry()
	reg.Add(gateTool)
	exec := agent.New(prov, reg, agent.NewSession("sys"), agent.Options{}, event.Discard)
	c := New(Options{
		Runner:      exec,
		Executor:    exec,
		Sink:        event.Discard,
		SessionDir:  dir,
		SessionPath: path,
	})
	t.Cleanup(func() { c.Close(); c.autosaveWG.Wait() })
	return c, prov, gateTool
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

// TestRunningEditNeverStopsTheTurn pins 反例③：回合运行中经普通编辑链提交
// 编辑稿，不触发停轮、不分叉、不截断——编辑稿走既有 parked 排队面，本轮自然
// 跑完后作为后续轮发出。旧 EditAndResend 若回潮（先 CancelStop 后 fork），
// Running 会掉、探针会记录 cancel、session 会换文件——三条任一出现即红。
func TestRunningEditNeverStopsTheTurn(t *testing.T) {
	c, prov, gateTool := newEditResendRetiredRunningController(t)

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

	// 运行中经普通编辑链提交（前端运行中编辑入口恒拒绝后，能触达 controller
	// 的编辑提交只剩本入口；旧专用分支若复活会在这一步停轮+分叉）。
	c.SubmitEditedDisplay("old prompt EDITED", "old prompt EDITED", "old prompt")

	// 反例③a：编辑提交后 Running 必须持续为真（观测窗超过旧编排在 L1 也会
	// 立即 CancelStop 的时间尺度；若停轮被触发，Running 在窗内必然掉）。
	observe := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(observe) {
		if !c.RuntimeStatus().Running {
			t.Fatal("tl2595: the running turn was stopped by a message edit (自动停轮回潮即红)")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// 反例③b：运行轮从未收到 cancel（gate 探针只在 turn ctx 取消时翻真）。
	if gateTool.sawCancel {
		t.Fatal("tl2595: the running turn received a stop signal during an edit submit (自动停轮回潮即红)")
	}
	// 反例③c：不分叉——session 文件不换（旧编排的 fork 截断会换 head）。
	if c.SessionPath() != pathBefore {
		t.Fatalf("tl2595: the session forked during a running edit: %s -> %s", pathBefore, c.SessionPath())
	}

	// 放行运行轮；编辑稿按 parked 面在其后作为后续轮发出并完成。
	prov.closeGate()
	waitForEditResendRetiredSettle(t, c, "old prompt EDITED")
	// 竞态防护：转录末条必须是后续轮自己的 assistant 回答（turn 2 真跑完，
	// 而非停在「消息已入账、后续轮未开」的瞬窗）。
	waitForEditResendRetiredQuiet(t, c)

	// 反例④：普通编辑链存活——编辑稿最终落进转录，且原轮输出与历史都在
	// （没有 fork 截断丢历史）。
	msgs := c.executor.Session().Snapshot()
	foundOriginal, foundEdited := false, false
	answers := 0
	for _, m := range msgs {
		switch {
		case m.Role == provider.RoleUser && strings.Contains(agent.UserMessageText(m), "old prompt EDITED"):
			foundEdited = true
		case m.Role == provider.RoleUser && strings.Contains(agent.UserMessageText(m), "old prompt"):
			foundOriginal = true
		case m.Role == provider.RoleAssistant && strings.Contains(agent.DisplayAssistantText(m.Content), "retired-pin answer"):
			answers++
		}
	}
	if !foundOriginal {
		t.Fatalf("tl2595: the original prompt must survive (无截断): %+v", msgs)
	}
	if !foundEdited {
		t.Fatalf("tl2595: the edited follow-up never landed (普通编辑链被一并移除即红): %+v", msgs)
	}
	if answers < 2 {
		t.Fatalf("tl2595: want the running turn AND the edited follow-up turn to both answer, got %d: %+v", answers, msgs)
	}
	if c.SessionPath() != pathBefore {
		t.Fatalf("tl2595: the session must never fork: %s -> %s", pathBefore, c.SessionPath())
	}
	// 两个轮的 checkpoint 边界都在（旧编排的 fork 会把边界截剩 1）。
	if len(c.Checkpoints()) < 2 {
		t.Fatalf("tl2595: checkpoints = %d (%+v), want both turns' boundaries preserved", len(c.Checkpoints()), c.Checkpoints())
	}
	// gate 探针全程未翻真：本轮自始至终没被停过。
	if gateTool.sawCancel {
		t.Fatal("tl2595: the running turn received a stop signal at any point (自动停轮回潮即红)")
	}
}

// waitForEditResendRetiredSettle waits until the edited follow-up user message
// lands AND the controller returns to idle (the parked drain may start a second
// turn after the first one ends).
func waitForEditResendRetiredSettle(t *testing.T, c *Controller, edited string) {
	t.Helper()
	deadline := time.Now().Add(controlTestReceiveWindow)
	for {
		idle := !c.RuntimeStatus().Running
		found := false
		for _, m := range c.executor.Session().Snapshot() {
			if m.Role == provider.RoleUser && strings.Contains(agent.UserMessageText(m), edited) {
				found = true
			}
		}
		if idle && found {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the edited follow-up never settled (idle=%v found=%v)", idle, found)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitForEditResendRetiredQuiet waits until the transcript's last message is
// the follow-up turn's own assistant answer and stays idle — ruling out the
// transient "edited message recorded, follow-up turn not yet admitted" window
// between the parked drain and the second turn.
func waitForEditResendRetiredQuiet(t *testing.T, c *Controller) {
	t.Helper()
	deadline := time.Now().Add(controlTestReceiveWindow)
	for {
		msgs := c.executor.Session().Snapshot()
		idle := !c.RuntimeStatus().Running
		last := msgs[len(msgs)-1]
		if idle && last.Role == provider.RoleAssistant && strings.Contains(agent.DisplayAssistantText(last.Content), "retired-pin answer") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the follow-up turn never finished (idle=%v last=%s %q)", idle, last.Role, agent.DisplayAssistantText(last.Content))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

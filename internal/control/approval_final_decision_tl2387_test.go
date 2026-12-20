package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/permission"
	"reasonix/internal/provider"
	"reasonix/internal/sandbox"
	"reasonix/internal/tool"
)

// tl2387 跨端人工拒绝与自动审批超时的最终决定：受控时序夹具 + 时序1/时序2。
// 口径：一次请求至多一个终局；采纳人工拒绝时模拟动作零次；续跑不多于一次。
// 决策客户端按桌面桥 resolveTabPassThrough 三段契约走真实控制器（查身份→校Kind→精确解析）。

// tl2387Receipt 是一次透传决策的 GC 端回执（ok ⇔ 桌面桥 200 decided/answered）。
type tl2387Receipt struct {
	ok   bool
	code string // no_pending_request/kind_mismatch/turn_ended/stale_runtime/already_resolved/resolve_failed
}

// tl2387MapResolveErr 与桌面桥 tabPassThroughErrorCode 逐条对齐；新增哨兵两边必须同步。
func tl2387MapResolveErr(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrPromptStaleTurn):
		return "turn_ended"
	case errors.Is(err, ErrPromptStaleRuntime):
		return "stale_runtime"
	case errors.Is(err, ErrPromptAlreadyResolved):
		return "already_resolved"
	case errors.Is(err, ErrPromptNotPending):
		return "no_pending_request"
	default:
		// 账本落盘失败（ErrTurnLedgerUnavailable）等未归类错误同落此臂：诚实冲突。
		return "resolve_failed"
	}
}

// tl2387ResolveClient 是桌面桥的等价决策客户端（脱敏输入只有 requestId+动作意图）。
func tl2387ResolveClient(c *Controller, want PromptKind, requestID string, answer PromptAnswer) tl2387Receipt {
	var identity *PromptIdentity
	for _, id := range c.PendingPromptIdentities() {
		if id.PromptID == requestID {
			found := id
			identity = &found
			break
		}
	}
	if identity == nil {
		return tl2387Receipt{ok: false, code: "no_pending_request"}
	}
	if identity.Kind != want {
		return tl2387Receipt{ok: false, code: "kind_mismatch"}
	}
	if err := c.ResolvePromptExact(*identity, answer); err != nil {
		return tl2387Receipt{ok: false, code: tl2387MapResolveErr(err)}
	}
	return tl2387Receipt{ok: true, code: ""}
}

func tl2387Deny(c *Controller, requestID, reason string) tl2387Receipt {
	return tl2387ResolveClient(c, PromptApproval, requestID, PromptAnswer{Allow: false, Feedback: reason})
}

func tl2387Approve(c *Controller, requestID string) tl2387Receipt {
	return tl2387ResolveClient(c, PromptApproval, requestID, PromptAnswer{Allow: true})
}

func tl2387Answer(c *Controller, requestID, text string) tl2387Receipt {
	return tl2387ResolveClient(c, PromptAsk, requestID, PromptAnswer{
		Questions: []event.AskAnswer{{QuestionID: "q1", Selected: []string{text}}},
	})
}

// tl2387CountingTool 是模拟动作计数器：Execute 即动作发生；gate 非 nil 时阻塞到
// 放行，用于构造确定性的「回合仍活」窗口。
type tl2387CountingTool struct {
	name     string
	readOnly bool
	gate     chan struct{}
	mu       sync.Mutex
	calls    []string
}

func (t *tl2387CountingTool) Name() string        { return t.name }
func (t *tl2387CountingTool) Description() string { return "tl2387 counting probe" }
func (t *tl2387CountingTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`)
}
func (t *tl2387CountingTool) ReadOnly() bool { return t.readOnly }
func (t *tl2387CountingTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	t.mu.Lock()
	t.calls = append(t.calls, string(args))
	t.mu.Unlock()
	if t.gate != nil {
		<-t.gate
	}
	return "ok", nil
}
func (t *tl2387CountingTool) count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.calls)
}

// tl2387EventLog 顺序记录事件流：决策（PromptAnswered）、面板关闭（PromptClosed）、
// 回合终局（TurnDone）的次数与先后都从这里读。
type tl2387EventLog struct {
	mu     sync.Mutex
	events []event.Event
}

func (l *tl2387EventLog) sink() event.Sink {
	return event.FuncSink(func(e event.Event) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.events = append(l.events, e)
	})
}

func (l *tl2387EventLog) countKind(kind event.Kind) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, e := range l.events {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

// tl2387Scripted 是脚本化 provider（与 auto_plan_e2e 的 scriptedTurns 同形）；
// providerCallCount 即模型补全次数，是续跑读数之一。
type tl2387Scripted struct {
	mu    sync.Mutex
	turns [][]provider.Chunk
	call  int
}

func (s *tl2387Scripted) Name() string { return "tl2387-scripted" }
func (s *tl2387Scripted) Stream(_ context.Context, _ provider.Request) (<-chan provider.Chunk, error) {
	s.mu.Lock()
	i := s.call
	if i >= len(s.turns) {
		i = len(s.turns) - 1
	}
	s.call++
	chunks := s.turns[i]
	s.mu.Unlock()
	ch := make(chan provider.Chunk, len(chunks))
	for _, c := range chunks {
		ch <- c
	}
	close(ch)
	return ch, nil
}

func (s *tl2387Scripted) providerCallCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.call
}

func tl2387ToolCallTurn(id, name, args string) []provider.Chunk {
	return []provider.Chunk{
		{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{ID: id, Name: name, Arguments: args}},
		{Type: provider.ChunkDone},
	}
}

func tl2387TextTurn(text string) []provider.Chunk {
	return []provider.Chunk{{Type: provider.ChunkText, Text: text}, {Type: provider.ChunkDone}}
}

// tl2387CardFeeder 把卡片事件送进通道（缓冲，满则丢弃）。
func tl2387CardFeeder(ch chan event.Event, kinds ...event.Kind) func(event.Sink) event.Sink {
	return func(base event.Sink) event.Sink {
		return event.FuncSink(func(e event.Event) {
			base.Emit(e)
			for _, kind := range kinds {
				if e.Kind == kind {
					select {
					case ch <- e:
					default:
					}
					return
				}
			}
		})
	}
}

// tl2387ApprovalTurn 是动作审批面夹具：真实 agent 循环 + 真实门 + 真实账本，
// 写动作触发审批卡；timeout>0 时审批窗口由 ApprovalTimeout 受控。
type tl2387ApprovalTurn struct {
	c        *Controller
	writer   *tl2387CountingTool
	reader   *tl2387CountingTool
	prov     *tl2387Scripted
	log      *tl2387EventLog
	requests chan event.Event
	done     chan error
}

func startTl2387ApprovalTurn(t *testing.T, script [][]provider.Chunk, timeout time.Duration) *tl2387ApprovalTurn {
	t.Helper()
	root := t.TempDir()
	turn := &tl2387ApprovalTurn{
		writer:   &tl2387CountingTool{name: "write_file"},
		reader:   &tl2387CountingTool{name: "tl2387_read_probe", readOnly: true},
		prov:     &tl2387Scripted{turns: script},
		log:      &tl2387EventLog{},
		requests: make(chan event.Event, 8),
		done:     make(chan error, 1),
	}
	reg := tool.NewRegistry()
	reg.Add(turn.writer)
	reg.Add(turn.reader)
	ag := agent.New(turn.prov, reg, agent.NewSession(""), agent.Options{}, event.Discard)
	turn.c = New(Options{
		Runner:          ag,
		Executor:        ag,
		Policy:          permission.New("ask", nil, nil, nil), // 写动作默认询问
		Sink:            tl2387CardFeeder(turn.requests, event.ApprovalRequest)(turn.log.sink()),
		SessionDir:      root,
		SessionPath:     filepath.Join(root, "session.jsonl"),
		ApprovalTimeout: timeout,
	})
	t.Cleanup(func() { turn.c.Cancel(); waitIdle(t, turn.c); turn.c.Close() })
	turn.c.EnableInteractiveApproval()
	// 与生产提交同形：回合体经 admitGuardedTurn→prepareTurnAdmission 进场，账本
	// Begin() 发 TurnID——直调 runTurnWithRaw 会绕过准入，身份栅栏无号。
	go func() {
		turn.c.runGuarded(func(ctx context.Context) error {
			err := turn.c.runTurnWithRaw(ctx, "tl2387", "tl2387")
			turn.done <- err
			return err
		})
	}()
	return turn
}

func (a *tl2387ApprovalTurn) awaitRequest(t *testing.T) event.Event {
	t.Helper()
	return waitForValue(t, "tl2387 approval card", a.requests)
}

func (a *tl2387ApprovalTurn) awaitDone(t *testing.T) error {
	t.Helper()
	select {
	case err := <-a.done:
		return err
	case <-time.After(30 * time.Second):
		t.Fatal("timed out waiting for the turn to finish")
		return nil
	}
}

// tl2387AskTurn 是普通问答面夹具：回合体内 c.Ask 挂起等待人工作答。
type tl2387AskTurn struct {
	c        *Controller
	log      *tl2387EventLog
	requests chan event.Event
	results  chan error
	got      chan []event.AskAnswer
}

func startTl2387AskTurn(t *testing.T, timeout time.Duration) *tl2387AskTurn {
	t.Helper()
	root := t.TempDir()
	turn := &tl2387AskTurn{
		log:      &tl2387EventLog{},
		requests: make(chan event.Event, 8),
		results:  make(chan error, 1),
		got:      make(chan []event.AskAnswer, 1),
	}
	turn.c = New(Options{
		Sink:            tl2387CardFeeder(turn.requests, event.AskRequest)(turn.log.sink()),
		SessionDir:      root,
		SessionPath:     filepath.Join(root, "session.jsonl"),
		ApprovalTimeout: timeout,
	})
	t.Cleanup(func() { turn.c.Cancel(); waitIdle(t, turn.c); turn.c.Close() })
	turn.c.runGuarded(func(ctx context.Context) error {
		answers, err := turn.c.Ask(ctx, askProbeQuestions())
		if err == nil {
			turn.got <- answers
		}
		turn.results <- err
		// 超时/失败后回合体继续其他工作再收尾（保守拒绝后可继续其他工作）。
		return err
	})
	return turn
}

func (a *tl2387AskTurn) awaitRequest(t *testing.T) event.Event {
	t.Helper()
	return waitForValue(t, "tl2387 ask card", a.requests)
}

func tl2387AwaitAskResult(t *testing.T, turn *tl2387AskTurn) error {
	t.Helper()
	select {
	case err := <-turn.results:
		return err
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for the ask waiter to return")
		return nil
	}
}

// tl2387WriteAccessTurn 是写权限面夹具：回合体对基线外目录做写权限预检。
type tl2387WriteAccessTurn struct {
	c        *Controller
	log      *tl2387EventLog
	requests chan event.Event
	decision chan tl2387WriteDecision
	outside  string
	roots    *sandbox.WritableRootSet
	resumed  chan struct{}
}

type tl2387WriteDecision struct {
	allow bool
	err   error
}

func startTl2387WriteAccessTurn(t *testing.T, timeout time.Duration) *tl2387WriteAccessTurn {
	t.Helper()
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "tl2387-outside")
	turn := &tl2387WriteAccessTurn{
		log:      &tl2387EventLog{},
		requests: make(chan event.Event, 8),
		decision: make(chan tl2387WriteDecision, 1),
		outside:  outside,
		roots:    sandbox.NewWritableRootSet([]string{root}),
		resumed:  make(chan struct{}, 1),
	}
	turn.c = New(Options{
		Policy:          permission.New("allow", nil, nil, nil),
		WriteRoots:      turn.roots,
		Sink:            tl2387CardFeeder(turn.requests, event.ApprovalRequest)(turn.log.sink()),
		SessionDir:      root,
		SessionPath:     filepath.Join(root, "session.jsonl"),
		ApprovalTimeout: timeout,
	})
	t.Cleanup(func() { turn.c.Cancel(); waitIdle(t, turn.c); turn.c.Close() })
	turn.c.EnableInteractiveApproval()
	turn.c.runGuarded(func(ctx context.Context) error {
		dec, err := turn.c.CheckWriteAccess(ctx, agent.WriteAccessCheck{
			Tool:       "write_file",
			Expandable: true,
			Declaration: tool.WriteAccessDeclaration{
				Directories:   []string{outside},
				Justification: "tl2387 write access face",
			},
		})
		turn.decision <- tl2387WriteDecision{allow: dec.Allow, err: err}
		turn.resumed <- struct{}{} // 预检返回后回合体继续收尾（拒绝/超时后放行）
		return nil
	})
	return turn
}

func (a *tl2387WriteAccessTurn) awaitRequest(t *testing.T) event.Event {
	t.Helper()
	return waitForValue(t, "tl2387 write-access card", a.requests)
}

func (a *tl2387WriteAccessTurn) grantMissing() int {
	return len(a.roots.Missing([]string{a.outside}))
}

// tl2387AssertFinality 收尾断言：终局次数与面板关闭次数精确相符且身份集合清空。
func tl2387AssertFinality(t *testing.T, log *tl2387EventLog, c *Controller, wantAnswered, wantClosed int) {
	t.Helper()
	if got := log.countKind(event.PromptAnswered); got != wantAnswered {
		t.Fatalf("PromptAnswered = %d, want %d（一次请求至多一个终局）", got, wantAnswered)
	}
	if got := log.countKind(event.PromptClosed); got != wantClosed {
		t.Fatalf("PromptClosed = %d, want %d（面板必须关且只关一次）", got, wantClosed)
	}
	if left := c.PendingPromptIdentities(); len(left) != 0 {
		t.Fatalf("pending identities left: %+v", left)
	}
}

// tl2387Reps 是偶发口径的重复次数（同条件连续三次全过才算过）。
const tl2387Reps = 3

// 时序1（人工先拒绝）：决策卡挂起期间人工拒绝抵达并被采纳。
func TestTl2387ManualDenyWhilePending(t *testing.T) {
	for _, face := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"ask", tl2387DenyWhilePendingAsk},
		{"approval", tl2387DenyWhilePendingApproval},
		{"write_access", tl2387DenyWhilePendingWriteAccess},
	} {
		for rep := 1; rep <= tl2387Reps; rep++ {
			t.Run(fmt.Sprintf("%s/rep%d", face.name, rep), face.run)
		}
	}
}

// 时序1·普通问答：人工作答被采纳，Ask 恰好返回一次；同 requestId 重放被拒。
func tl2387DenyWhilePendingAsk(t *testing.T) {
	turn := startTl2387AskTurn(t, 0)
	request := turn.awaitRequest(t)

	receipt := tl2387Answer(turn.c, request.Ask.ID, "走影子表双写")
	if !receipt.ok {
		t.Fatalf("manual answer receipt = %+v, want adopted", receipt)
	}
	select {
	case answers := <-turn.got:
		if len(answers) != 1 || len(answers[0].Selected) != 1 || answers[0].Selected[0] != "走影子表双写" {
			t.Fatalf("ask answers = %+v, want the manual text once", answers)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for the ask to return")
	}
	if err := tl2387AwaitAskResult(t, turn); err != nil {
		t.Fatalf("ask waiter err = %v, want nil", err)
	}
	tl2387AssertFinality(t, turn.log, turn.c, 1, 0)

	if replay := tl2387Answer(turn.c, request.Ask.ID, "再答一次"); replay.ok || replay.code != "no_pending_request" {
		t.Fatalf("replay receipt = %+v, want no_pending_request", replay)
	}
	select {
	case answers := <-turn.got:
		t.Fatalf("replay produced a second answer batch: %+v", answers)
	default:
	}
}

// 时序1·动作审批：人工拒绝被采纳，模拟动作零次执行；重放不得复活。
func tl2387DenyWhilePendingApproval(t *testing.T) {
	turn := startTl2387ApprovalTurn(t, [][]provider.Chunk{
		tl2387ToolCallTurn("w1", "write_file", `{"path":"denied.txt"}`),
		tl2387TextTurn("done"),
	}, 0)
	request := turn.awaitRequest(t)

	receipt := tl2387Deny(turn.c, request.ItemID, "不要动那个目录")
	if !receipt.ok {
		t.Fatalf("manual deny receipt = %+v, want adopted", receipt)
	}
	if err := turn.awaitDone(t); err != nil {
		t.Fatalf("turn err = %v, want clean completion", err)
	}
	if got := turn.writer.count(); got != 0 {
		t.Fatalf("writer executions = %d, want 0（成功采纳人工拒绝时模拟动作零次）", got)
	}
	tl2387AssertFinality(t, turn.log, turn.c, 1, 0)

	if replay := tl2387Approve(turn.c, request.ItemID); replay.ok {
		t.Fatalf("late approve receipt = %+v, want coded rejection", replay)
	}
	if turn.writer.count() != 0 {
		t.Fatal("late approve resurrected the denied action")
	}
}

// 时序1·写权限：人工拒绝被采纳，预检放行=false、目录授权不落盘。
func tl2387DenyWhilePendingWriteAccess(t *testing.T) {
	turn := startTl2387WriteAccessTurn(t, 0)
	request := turn.awaitRequest(t)

	receipt := tl2387Deny(turn.c, request.ItemID, "先不要扩权")
	if !receipt.ok {
		t.Fatalf("manual deny receipt = %+v, want adopted", receipt)
	}
	select {
	case dec := <-turn.decision:
		if dec.allow || dec.err != nil {
			t.Fatalf("write decision = %+v, want deny without error", dec)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for the write-access decision")
	}
	if missing := turn.grantMissing(); missing != 1 {
		t.Fatalf("granted roots missing = %d, want 1（拒绝不得扩权）", missing)
	}
	tl2387AssertFinality(t, turn.log, turn.c, 1, 0)

	if replay := tl2387Approve(turn.c, request.ItemID); replay.ok {
		t.Fatalf("late approve receipt = %+v, want coded rejection", replay)
	}
	if missing := turn.grantMissing(); missing != 1 {
		t.Fatal("late approve granted the denied directory")
	}
}

// 时序2（审查阻塞时人工拒绝后放行）。
func TestTl2387DenyWhileReviewBlockedThenRelease(t *testing.T) {
	for _, face := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"ask", tl2387BlockedAskAnsweredBehindFrontPrompt},
		{"approval", tl2387BlockedApprovalDenyThenRelease},
		{"write_access", tl2387BlockedWriteAccessDenyThenRelease},
	} {
		for rep := 1; rep <= tl2387Reps; rep++ {
			t.Run(fmt.Sprintf("%s/rep%d", face.name, rep), face.run)
		}
	}
}

// 时序2·普通问答：前一问答占住审查锁，排队中的问答（注册先于锁、身份集合
// 可见）在阻塞期间被人工应答；前置释放后排队者带走该答案恰好一次。
func tl2387BlockedAskAnsweredBehindFrontPrompt(t *testing.T) {
	turn := startTl2387AskTurn(t, 0)
	first := turn.awaitRequest(t)

	secondDone := make(chan error, 1)
	secondGot := make(chan []event.AskAnswer, 1)
	go func() {
		answers, err := turn.c.Ask(context.Background(), askProbeQuestions())
		if err == nil {
			secondGot <- answers
		}
		secondDone <- err
	}()

	// 阻塞期间：排队者已可被身份查找命中并应答。
	deadline := time.Now().Add(10 * time.Second)
	var queuedID string
	for {
		for _, id := range turn.c.PendingPromptIdentities() {
			if id.Kind == PromptAsk && id.PromptID != first.Ask.ID {
				queuedID = id.PromptID
			}
		}
		if queuedID != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("queued ask never became visible while the front prompt held the review lock")
		}
		time.Sleep(time.Millisecond)
	}
	receipt := tl2387Answer(turn.c, queuedID, "排队的先答")
	if !receipt.ok {
		t.Fatalf("blocked-period answer receipt = %+v, want adopted", receipt)
	}

	// 释放前置问答：排队者应带走阻塞期记录的答案恰好一次。
	if r := tl2387Answer(turn.c, first.Ask.ID, "前置的答案"); !r.ok {
		t.Fatalf("front answer receipt = %+v, want adopted", r)
	}
	select {
	case answers := <-turn.got:
		if answers[0].Selected[0] != "前置的答案" {
			t.Fatalf("front ask answers = %+v", answers)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for the front ask to return")
	}
	select {
	case answers := <-secondGot:
		if answers[0].Selected[0] != "排队的先答" {
			t.Fatalf("queued ask answers = %+v, want the blocked-period answer exactly once", answers)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for the queued ask to return")
	}
	for _, ch := range []chan error{turn.results, secondDone} {
		select {
		case err := <-ch:
			if err != nil {
				t.Fatalf("ask waiter err = %v", err)
			}
		case <-time.After(15 * time.Second):
			t.Fatal("timed out waiting for an ask waiter")
		}
	}
	tl2387AssertFinality(t, turn.log, turn.c, 2, 0)
}

// 时序2·动作审批：阻塞期对尚未存在的请求先拒绝=诚实 no_pending_request 零副
// 作用；在卡拒绝采纳后回合放行，续跑（只读探针）恰好一次。
func tl2387BlockedApprovalDenyThenRelease(t *testing.T) {
	turn := startTl2387ApprovalTurn(t, [][]provider.Chunk{
		tl2387ToolCallTurn("w1", "write_file", `{"path":"blocked.txt"}`),
		tl2387ToolCallTurn("r1", "tl2387_read_probe", `{"path":"README.md"}`),
		tl2387TextTurn("done"),
	}, 0)
	request := turn.awaitRequest(t)

	if early := tl2387Deny(turn.c, "999", "too early"); early.ok || early.code != "no_pending_request" {
		t.Fatalf("early deny receipt = %+v, want no_pending_request", early)
	}
	if turn.writer.count() != 0 {
		t.Fatal("early deny touched the pending action")
	}

	if receipt := tl2387Deny(turn.c, request.ItemID, "不要写那个文件"); !receipt.ok {
		t.Fatalf("manual deny receipt = %+v, want adopted", receipt)
	}
	if err := turn.awaitDone(t); err != nil {
		t.Fatalf("turn err = %v, want clean completion", err)
	}
	if got := turn.writer.count(); got != 0 {
		t.Fatalf("writer executions = %d, want 0", got)
	}
	if got := turn.reader.count(); got != 1 {
		t.Fatalf("reader executions = %d, want 1（拒绝后放行：其他工作继续且只跑一次）", got)
	}
	if calls := turn.prov.providerCallCount(); calls != 3 {
		t.Fatalf("provider completions = %d, want 3（续跑不多于一次）", calls)
	}
	tl2387AssertFinality(t, turn.log, turn.c, 1, 0)
}

// 时序2·写权限：阻塞期预拒绝零副作用；在卡拒绝采纳后回合体继续收尾（放行）。
func tl2387BlockedWriteAccessDenyThenRelease(t *testing.T) {
	turn := startTl2387WriteAccessTurn(t, 0)
	request := turn.awaitRequest(t)

	if early := tl2387Deny(turn.c, "999", "too early"); early.ok || early.code != "no_pending_request" {
		t.Fatalf("early deny receipt = %+v, want no_pending_request", early)
	}

	if receipt := tl2387Deny(turn.c, request.ItemID, "拒绝扩权"); !receipt.ok {
		t.Fatalf("manual deny receipt = %+v, want adopted", receipt)
	}
	select {
	case dec := <-turn.decision:
		if dec.allow || dec.err != nil {
			t.Fatalf("write decision = %+v, want deny", dec)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for the write-access decision")
	}
	select {
	case <-turn.resumed:
	case <-time.After(15 * time.Second):
		t.Fatal("turn body did not continue after the deny（拒绝后未放行）")
	}
	if missing := turn.grantMissing(); missing != 1 {
		t.Fatalf("granted roots missing = %d, want 1", missing)
	}
	tl2387AssertFinality(t, turn.log, turn.c, 1, 0)
}

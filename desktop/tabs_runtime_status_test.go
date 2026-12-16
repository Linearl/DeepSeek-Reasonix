package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/jobs"
)

func TestProjectTreeShowsDetachedRuntimeStatus(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := desktopSessionDir(globalTabWorkspaceRoot())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	topicID := "topic_detached_status"
	topicTitle := "Detached status"
	if err := setTopicTitle("", topicID, topicTitle); err != nil {
		t.Fatalf("set topic title: %v", err)
	}
	path := writeTopicSessionWithPrompt(t, dir, "detached.jsonl", topicID, topicTitle, "", "detached prompt", time.Now())

	app := NewApp()
	sink := newTabSink("detached", app, nil)
	runner := &blockingRunner{started: make(chan struct{}), release: make(chan struct{})}
	ctrl := control.New(control.Options{Runner: runner, SessionDir: dir, SessionPath: path, Label: "detached", Sink: sink})
	defer ctrl.Close()
	app.detachedSessions[sessionRuntimeKey(path)] = &WorkspaceTab{
		ID:            "detached",
		Scope:         "global",
		WorkspaceRoot: globalTabWorkspaceRoot(),
		TopicID:       topicID,
		TopicTitle:    topicTitle,
		SessionPath:   path,
		Ctrl:          ctrl,
		Ready:         true,
		Sink:          sink,
		DisabledMCP:   map[string]ServerView{},
	}

	ctrl.Submit("keep detached runtime running")
	<-runner.started
	nodes := app.ListProjectTree()
	if len(nodes) != 1 || len(nodes[0].Children) != 1 {
		t.Fatalf("project tree = %#v, want one global topic", nodes)
	}
	topic := nodes[0].Children[0]
	if topic.TopicID != topicID || topic.Status != topicStatusThinking || !topic.Running {
		t.Fatalf("detached topic status = %+v, want thinking/running for %q", topic, topicID)
	}

	close(runner.release)
	waitNotRunning(t, ctrl)
}

// 任务 757 终裁（用户拍板，方向反转 04b8d02ef 的「测试过时」裁决，采审计线
// 94 报告方案 A）：本合同恢复为现行语义——同 topic 的多个活跃运行时会话（各
// 自持有控制器，detached 运行时亦然）拆成 per-session 子行、各持状态，父行
// 运行状态中性（2026-06 dc11dc67e 时代语义）。无控制器的陈旧副本仍折叠进唯
// 一逻辑行，不展开为 stem 行（352 收窄合同，见 project_tree_window_copies_test.go）。
func TestProjectTreeSplitsMultipleRuntimeSessionsInSameTopic(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := desktopSessionDir(globalTabWorkspaceRoot())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	topicID := "topic_multi_runtime_status"
	topicTitle := "Multi runtime status"
	if err := setTopicTitle("", topicID, topicTitle); err != nil {
		t.Fatalf("set topic title: %v", err)
	}
	sessionA := writeTopicSessionWithPrompt(t, dir, "session-a.jsonl", topicID, topicTitle, "", "session A prompt", time.Now().Add(-time.Hour))
	sessionB := writeTopicSessionWithPrompt(t, dir, "session-b.jsonl", topicID, topicTitle, "", "session B prompt", time.Now())

	app := NewApp()
	runnerA := &blockingRunner{started: make(chan struct{}), release: make(chan struct{})}
	runnerB := &blockingRunner{started: make(chan struct{}), release: make(chan struct{})}
	asks := make(chan struct{}, 1)
	ctrlA := control.New(control.Options{Runner: runnerA, SessionDir: dir, SessionPath: sessionA, Label: "a", Sink: event.FuncSink(func(e event.Event) {
		if e.Kind == event.AskRequest {
			asks <- struct{}{}
		}
	})})
	ctrlB := control.New(control.Options{Runner: runnerB, SessionDir: dir, SessionPath: sessionB, Label: "b", Sink: event.Discard})
	defer ctrlA.Close()
	defer ctrlB.Close()

	detached := &WorkspaceTab{
		ID:             detachedRuntimeTabID(sessionRuntimeKey(sessionA)),
		Scope:          "global",
		WorkspaceRoot:  globalTabWorkspaceRoot(),
		TopicID:        topicID,
		TopicTitle:     topicTitle,
		SessionPath:    sessionA,
		Ctrl:           ctrlA,
		Ready:          true,
		ActivityStatus: topicStatusWaitingConfirmation,
		DisabledMCP:    map[string]ServerView{},
	}
	visible := &WorkspaceTab{
		ID:             "visible",
		Scope:          "global",
		WorkspaceRoot:  globalTabWorkspaceRoot(),
		TopicID:        topicID,
		TopicTitle:     topicTitle,
		SessionPath:    sessionB,
		Ctrl:           ctrlB,
		Ready:          true,
		ActivityStatus: topicStatusThinking,
		DisabledMCP:    map[string]ServerView{},
	}
	app.detachedSessions[sessionRuntimeKey(sessionA)] = detached
	app.tabs[visible.ID] = visible
	app.tabOrder = []string{visible.ID}
	app.activeTabID = visible.ID

	ctrlA.Submit("block A")
	ctrlB.Submit("block B")
	<-runnerA.started
	<-runnerB.started
	askCtx, cancelAsk := context.WithCancel(t.Context())
	askDone := make(chan struct{})
	go func() {
		defer close(askDone)
		_, _ = ctrlA.Ask(askCtx, []event.AskQuestion{{ID: "choice", Prompt: "Choose"}})
	}()
	defer func() { cancelAsk(); <-askDone }()
	select {
	case <-asks:
	case <-time.After(3 * time.Second):
		t.Fatal("waiting prompt was not committed")
	}

	nodes := app.ListProjectTree()
	if len(nodes) != 1 || len(nodes[0].Children) != 1 {
		t.Fatalf("project tree = %#v, want one global topic", nodes)
	}
	topic := nodes[0].Children[0]
	if topic.Status != "" || topic.Running {
		t.Fatalf("topic should not merge child runtime statuses: %+v", topic)
	}
	if len(topic.Children) != 2 {
		t.Fatalf("topic children = %#v, want two session runtime rows", topic.Children)
	}
	statusByPath := map[string]string{}
	for _, child := range topic.Children {
		statusByPath[sessionRuntimeKey(child.SessionPath)] = child.Status
	}
	if statusByPath[sessionRuntimeKey(sessionA)] != topicStatusWaitingConfirmation {
		t.Fatalf("session A status = %q, want waiting; children=%#v", statusByPath[sessionRuntimeKey(sessionA)], topic.Children)
	}
	if statusByPath[sessionRuntimeKey(sessionB)] != topicStatusThinking {
		t.Fatalf("session B status = %q, want thinking; children=%#v", statusByPath[sessionRuntimeKey(sessionB)], topic.Children)
	}

	close(runnerA.release)
	close(runnerB.release)
	cancelAsk()
	waitNotRunning(t, ctrlA)
	waitNotRunning(t, ctrlB)
}

func TestProjectTreeShowsBackgroundJobStatus(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := desktopSessionDir(globalTabWorkspaceRoot())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	topicID := "topic_background_job"
	topicTitle := "Background job"
	if err := setTopicTitle("", topicID, topicTitle); err != nil {
		t.Fatalf("set topic title: %v", err)
	}
	path := writeTopicSessionWithPrompt(t, dir, "job.jsonl", topicID, topicTitle, "", "job prompt", time.Now())

	jm := jobs.NewManager(event.Discard)
	release := make(chan struct{})
	jm.StartForSession(agent.BranchID(path), "bash", "sleep", func(ctx context.Context, _ io.Writer) (string, error) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-release:
			return "", nil
		}
	})
	ctrl := control.New(control.Options{SessionDir: dir, SessionPath: path, Label: "job", Jobs: jm})
	defer ctrl.Close()
	app := NewApp()
	app.tabs["job"] = &WorkspaceTab{
		ID:            "job",
		Scope:         "global",
		WorkspaceRoot: globalTabWorkspaceRoot(),
		TopicID:       topicID,
		TopicTitle:    topicTitle,
		SessionPath:   path,
		Ctrl:          ctrl,
		Ready:         true,
		DisabledMCP:   map[string]ServerView{},
	}
	app.tabOrder = []string{"job"}
	app.activeTabID = "job"

	nodes := app.ListProjectTree()
	if len(nodes) != 1 || len(nodes[0].Children) != 1 {
		t.Fatalf("project tree = %#v, want one global topic", nodes)
	}
	topic := nodes[0].Children[0]
	if topic.Status != topicStatusBackgroundJob || !topic.Running {
		t.Fatalf("background job topic status = %+v, want background_job/running", topic)
	}
	tabs := app.ListTabs()
	if len(tabs) != 1 {
		t.Fatalf("tabs = %d, want 1", len(tabs))
	}
	if !tabs[0].Running || tabs[0].PendingPrompt || tabs[0].Cancellable || tabs[0].BackgroundJobs != 1 {
		t.Fatalf("tab runtime = running:%v pending:%v cancellable:%v background:%d, want background-only running tab", tabs[0].Running, tabs[0].PendingPrompt, tabs[0].Cancellable, tabs[0].BackgroundJobs)
	}
	raw, err := json.Marshal(tabs[0])
	if err != nil {
		t.Fatalf("marshal tab meta: %v", err)
	}
	if !strings.Contains(string(raw), `"cancellable":false`) {
		t.Fatalf("tab metadata should serialize explicit cancellable=false: %s", raw)
	}

	close(release)
	waitNoJobs(t, ctrl)
	nodes = app.ListProjectTree()
	if len(nodes) != 1 || len(nodes[0].Children) != 1 {
		t.Fatalf("project tree after job finish = %#v, want one global topic", nodes)
	}
	topic = nodes[0].Children[0]
	if topic.Status != "" || topic.Running {
		t.Fatalf("background job topic status after finish = %+v, want idle", topic)
	}
}

func TestBackgroundJobNoticeForcesProjectTreeRefresh(t *testing.T) {
	isolateDesktopUserDirs(t)

	app := NewApp()
	app.ctx = context.Background()
	legacyInvalidations := 0
	app.projectTreeChangedHook = func() { legacyInvalidations++ }
	events := make(chan ProjectTreeRuntimeSnapshot, 1)
	app.runtimeEvents.EmitFn = func(_ context.Context, name string, payload ...any) {
		if name == "project-tree:runtime-changed" && len(payload) == 1 {
			if snapshot, ok := payload[0].(ProjectTreeRuntimeSnapshot); ok {
				events <- snapshot
			}
		}
	}
	app.tabs["job"] = &WorkspaceTab{
		ID:          "job",
		Scope:       "global",
		TopicID:     "topic_background_notice",
		Ready:       true,
		DisabledMCP: map[string]ServerView{},
	}
	sink := newTabSink("job", app, nil)

	sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: "background bash finished: bash-1"})
	if legacyInvalidations != 0 {
		t.Fatalf("catalog/legacy invalidations = %d, want 0 for runtime-only status", legacyInvalidations)
	}
	select {
	case snapshot := <-events:
		if snapshot.Revision == 0 || snapshot.Topics == nil {
			t.Fatalf("runtime snapshot = %+v, want versioned non-nil projection", snapshot)
		}
	case <-time.After(time.Second):
		t.Fatal("background job finish notice emitted no project-tree runtime snapshot")
	}
}

func waitNoJobs(t *testing.T, ctrl control.SessionAPI) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for len(ctrl.Jobs()) > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("controller still has jobs: %+v", ctrl.Jobs())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTopicActivityStatusPresentsReadinessSeparatelyFromPause(t *testing.T) {
	readiness := event.Event{
		Kind:    event.TurnDone,
		Err:     &agent.FinalReadinessError{Attempts: 3, Reason: "missing verification"},
		Outcome: event.TurnOutcomeFinalReadiness,
	}
	if status, ok := tabcore.TopicActivityStatusFromEvent(readiness); !ok || status != topicStatusAwaitingDelivery {
		t.Fatalf("readiness turn end = (%q, %v), want (%q, true)", status, ok, topicStatusAwaitingDelivery)
	}
	recoveryPause := event.Event{
		Kind:    event.TurnDone,
		Err:     &agent.RecoveryPauseError{Message: "automatic recovery paused"},
		Outcome: event.TurnOutcomeRecoveryPaused,
	}
	if status, ok := tabcore.TopicActivityStatusFromEvent(recoveryPause); !ok || status != topicStatusPaused {
		t.Fatalf("recovery pause turn end = (%q, %v), want (%q, true)", status, ok, topicStatusPaused)
	}
	if status, ok := tabcore.TopicActivityStatusFromEvent(event.Event{Kind: event.TurnDone, Err: io.EOF}); !ok || status != topicStatusError {
		t.Fatalf("ordinary turn error = (%q, %v), want (%q, true)", status, ok, topicStatusError)
	}
	if status, ok := tabcore.TopicActivityStatusFromEvent(event.Event{Kind: event.TurnDone}); !ok || status != "" {
		t.Fatalf("clean turn end = (%q, %v), want cleared status", status, ok)
	}
}

func TestTopicActivityStatusClearsOnCompactionDone(t *testing.T) {
	if status, ok := tabcore.TopicActivityStatusFromEvent(event.Event{Kind: event.CompactionStarted}); !ok || status != topicStatusThinking {
		t.Fatalf("compaction start = (%q, %v), want (%q, true)", status, ok, topicStatusThinking)
	}
	if status, ok := tabcore.TopicActivityStatusFromEvent(event.Event{Kind: event.CompactionDone}); !ok || status != "" {
		t.Fatalf("compaction done = (%q, %v), want cleared status (no thinking spinner)", status, ok)
	}
}

// tl1384: 审批结算事件必须驱动侧栏徽章状态机，不能只等后续活动事件或
// TurnDone 兜底——中断场景下那两条链都可能断。批准/回答 → PromptAnswered
// =turn 续跑，徽章推进到 thinking（与 tab 运行态一致）；无答案丢弃 →
// PromptClosed =徽章随 prompt 一起死（任务730「控制器代答核销」的事件驱动
// 形态）。走真实 tabEventSink.Emit → setTabActivityStatus 链路钉。
func TestApprovalSettlementEventsDriveSidebarBadge(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	sink := newTabSink("settle-badge", app, nil)
	app.mu.Lock()
	app.detachedSessions[sessionRuntimeKey("settle-badge.jsonl")] = &WorkspaceTab{
		ID:            "settle-badge",
		Scope:         "global",
		WorkspaceRoot: globalTabWorkspaceRoot(),
		TopicID:       "topic_settle_badge",
		SessionPath:   "settle-badge.jsonl",
		Ready:         true,
		Sink:          sink,
		DisabledMCP:   map[string]ServerView{},
	}
	app.mu.Unlock()
	readBadge := func() string {
		app.mu.RLock()
		defer app.mu.RUnlock()
		return app.detachedSessions[sessionRuntimeKey("settle-badge.jsonl")].ActivityStatus
	}

	// 审批请求到达 → 徽章挂「待确认」（既有合同）。
	sink.Emit(event.Event{Kind: event.ApprovalRequest, ItemID: "1"})
	if got := readBadge(); got != topicStatusWaitingConfirmation {
		t.Fatalf("after ApprovalRequest badge = %q, want %q", got, topicStatusWaitingConfirmation)
	}
	// 用户批准 → PromptAnswered：徽章必须立即从「待确认」推进，而不是挂着
	// 等一个可能永远不来的 Reasoning/TurnDone（tl1384 残留场景的根修）。
	sink.Emit(event.Event{Kind: event.PromptAnswered, ItemID: "1"})
	if got := readBadge(); got != topicStatusThinking {
		t.Fatalf("after PromptAnswered badge = %q, want %q (settlement must advance the badge)", got, topicStatusThinking)
	}

	// 无答案丢弃（取消/超时/teardown）→ PromptClosed：徽章清空，
	// waiting_confirmation 不得比它锚定的 prompt 活得更久。
	sink.Emit(event.Event{Kind: event.AskRequest, ItemID: "2"})
	if got := readBadge(); got != topicStatusWaitingConfirmation {
		t.Fatalf("after AskRequest badge = %q, want %q", got, topicStatusWaitingConfirmation)
	}
	sink.Emit(event.Event{Kind: event.PromptClosed, ItemID: "2"})
	if got := readBadge(); got != "" {
		t.Fatalf("after PromptClosed badge = %q, want cleared (badge must not outlive its prompt)", got)
	}
}

func TestCatalogRuntimeStatusPreservesDeliveryCheckWhenIdle(t *testing.T) {
	got := catalogRuntimeStatus(topicStatusAwaitingDelivery, control.RuntimeStatus{})
	if got != topicStatusAwaitingDelivery {
		t.Fatalf("idle delivery check = %q, want %q", got, topicStatusAwaitingDelivery)
	}
	got = catalogRuntimeStatus(topicStatusAwaitingDelivery, control.RuntimeStatus{Running: true})
	if got != topicStatusThinking {
		t.Fatalf("running delivery check = %q, want %q", got, topicStatusThinking)
	}
	got = catalogRuntimeStatus(topicStatusPaused, control.RuntimeStatus{})
	if got != topicStatusPaused {
		t.Fatalf("idle recovery pause = %q, want %q", got, topicStatusPaused)
	}
}

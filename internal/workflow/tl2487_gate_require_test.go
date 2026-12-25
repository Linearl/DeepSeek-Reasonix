package workflow

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/event"
)

// tl2487 —— gate `require_tests`：退出码 0 不再自动等于「测试通过」。
// 驱动真实 Shell 执行器跑临时模块的 go test，按验收表逐行钉行为；另钉
// 「无该字段的关卡保持原退出码语义」与「断点恢复不重跑已决分支」。

// tl2487Module 在临时目录写一个最小 Go 模块：
//   - has/  含 TestRealThing（可命中，也可被错误筛选条件错过）
//   - none/ 含 TestOtherThing（有测试文件；-run TestRealThing 时未选中）
func tl2487Module(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, content string) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	write("go.mod", "module tfgate\n\ngo 1.21\n")
	write("has/has_test.go", "package has\n\nimport \"testing\"\n\nfunc TestRealThing(t *testing.T) {}\n")
	write("none/none_test.go", "package none\n\nimport \"testing\"\n\nfunc TestOtherThing(t *testing.T) {}\n")
	return dir
}

// countedGate 包装一个真实 GateRunner 并统计每条命令的调用次数。
type countedGate struct {
	inner GateRunner
	calls map[string]int
}

func newCountedGate(inner GateRunner) *countedGate {
	return &countedGate{inner: inner, calls: map[string]int{}}
}

func (g *countedGate) run(ctx context.Context, command string, timeout time.Duration) (GateResult, error) {
	g.calls[command]++
	return g.inner(ctx, command, timeout)
}

// statesOf 返回某节点的事件态序列（本文件专用的窄封装，避免依赖顺序读全表）。
func tl2487States(rec *eventRecorder, nodeID string) []event.WorkflowNodeState {
	return rec.statesOf(nodeID)
}

func tl2487Ran(rec *eventRecorder, nodeID string) bool {
	for _, st := range tl2487States(rec, nodeID) {
		if st == event.WorkflowNodeCompleted || st == event.WorkflowNodeGatePassed || st == event.WorkflowNodeFailed {
			return true
		}
	}
	return false
}

func tl2487QueuedOnly(rec *eventRecorder, nodeID string) bool {
	states := tl2487States(rec, nodeID)
	if len(states) == 0 {
		return true // 从未离开排队
	}
	for _, st := range states {
		if st != event.WorkflowNodeQueued {
			return false
		}
	}
	return true
}

func tl2487Detail(rec *eventRecorder, nodeID, state string) string {
	for _, e := range rec.events {
		if e.NodeID == nodeID && string(e.State) == state {
			return e.Detail
		}
	}
	return ""
}

// ── 验收行 1：单包命中，断言通过 ─────────────────────────────────────────────
// 成功分支只触发一次，报告可核对目标（Verified 记录命中事实）。
func TestGateRequireTestsAnyPassesOnHit(t *testing.T) {
	dir := tl2487Module(t)
	gate := newCountedGate(ShellGateRunnerIn(dir))
	subs := newFakeSubs()
	rec := &eventRecorder{}
	eng := newTestEngine(subs, gate.run, rec)
	wf := mustParse(t, `
version: 1
name: tl2487-hit
nodes:
  - id: check
    type: gate
    command: "go test -run TestRealThing ./has/"
    require_tests: any
  - id: ok-side
    type: phase
    label: OK
  - id: bad-side
    type: phase
    label: BAD
edges:
  - {from: check, to: ok-side, when: pass}
  - {from: check, to: bad-side, when: fail}`)
	rep, err := eng.Run(context.Background(), wf)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := gate.calls["go test -run TestRealThing ./has/"]; got != 1 {
		t.Fatalf("gate calls = %d, want exactly 1", got)
	}
	if !tl2487Ran(rec, "ok-side") || !tl2487QueuedOnly(rec, "bad-side") {
		t.Fatalf("hit must take the pass branch once: ok-side=%v bad-side=%v", tl2487States(rec, "ok-side"), tl2487States(rec, "bad-side"))
	}
	if len(rep.Verified) != 1 || !strings.Contains(rep.Verified[0], "exit 0") {
		t.Fatalf("verified = %v, want the deciding command with its exit code", rep.Verified)
	}
}

// ── 验收行 2：退出 0 且指定测试全未命中 ──────────────────────────────────────
// 要求命中的关卡不进入成功分支，不声称测试通过，保留退出码和缺口。
func TestGateRequireTestsAnyBlocksZeroHit(t *testing.T) {
	dir := tl2487Module(t)
	gate := newCountedGate(ShellGateRunnerIn(dir))
	subs := newFakeSubs()
	rec := &eventRecorder{}
	eng := newTestEngine(subs, gate.run, rec)
	wf := mustParse(t, `
version: 1
name: tl2487-zero
nodes:
  - id: check
    type: gate
    command: "go test -run TestMissingTL2487 ./has/"
    require_tests: any
  - id: ok-side
    type: phase
    label: OK
  - id: bad-side
    type: phase
    label: BAD
edges:
  - {from: check, to: ok-side, when: pass}
  - {from: check, to: bad-side, when: fail}`)
	rep, err := eng.Run(context.Background(), wf)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !tl2487Ran(rec, "bad-side") || !tl2487QueuedOnly(rec, "ok-side") {
		t.Fatalf("zero-hit must not enter the success branch: ok-side=%v bad-side=%v", tl2487States(rec, "ok-side"), tl2487States(rec, "bad-side"))
	}
	detail := tl2487Detail(rec, "check", string(event.WorkflowNodeFailed))
	if !strings.Contains(detail, "exit 0") {
		t.Fatalf("gate failed detail must preserve the exit code, got %q", detail)
	}
	if !strings.Contains(detail, "TestMissingTL2487") && !strings.Contains(detail, "no tests") && !strings.Contains(detail, "筛选") && !strings.Contains(detail, "filter") {
		t.Fatalf("gate failed detail must name the gap or the next step, got %q", detail)
	}
	for _, v := range rep.Verified {
		if strings.Contains(v, "check") {
			t.Fatalf("report must not claim the unmet gate as verified: %v", rep.Verified)
		}
	}
}

// 无 fail 分支接收时沿用 abort 语义，但错误要指出缺口与下一步。
func TestGateRequireTestsZeroHitWithoutFailBranchAborts(t *testing.T) {
	dir := tl2487Module(t)
	gate := newCountedGate(ShellGateRunnerIn(dir))
	subs := newFakeSubs()
	rec := &eventRecorder{}
	eng := newTestEngine(subs, gate.run, rec)
	wf := mustParse(t, `
version: 1
name: tl2487-zero-abort
nodes:
  - id: check
    type: gate
    command: "go test -run TestMissingTL2487 ./has/"
    require_tests: any
  - id: ok-side
    type: phase
    label: OK
edges:
  - {from: check, to: ok-side, when: pass}`)
	rep, err := eng.Run(context.Background(), wf)
	if err == nil || !strings.Contains(err.Error(), "no fail branch") {
		t.Fatalf("err = %v, want the no-fail-branch abort", err)
	}
	if err != nil && !strings.Contains(err.Error(), "exit 0") {
		t.Fatalf("abort must preserve the zero exit code fact, got %v", err)
	}
	if rep == nil {
		t.Fatalf("report must survive the abort (salvage)")
	}
	if tl2487Ran(rec, "ok-side") {
		t.Fatalf("success branch must not run on an unmet require_tests gate")
	}
}

// ── 未知结果不能自动启动无效修复循环 ─────────────────────────────────────────
// 零命中时退出码已是 0，修复循环无从修起：即使配置了 loop 也不调用 fixer，
// 直接落到 gate_failed 终态。
func TestGateRequireTestsZeroHitDoesNotRunFixer(t *testing.T) {
	dir := tl2487Module(t)
	gate := newCountedGate(ShellGateRunnerIn(dir))
	subs := newFakeSubs()
	rec := &eventRecorder{}
	eng := newTestEngine(subs, gate.run, rec)
	wf := mustParse(t, `
version: 1
name: tl2487-zero-loop
nodes:
  - id: check
    type: gate
    command: "go test -run TestMissingTL2487 ./has/"
    require_tests: any
    loop:
      fixer: fx
      max_rounds: 3
  - id: fx
    type: subagent
    prompt: "fix the tests"
  - id: ok-side
    type: phase
    label: OK
  - id: bad-side
    type: phase
    label: BAD
edges:
  - {from: check, to: ok-side, when: pass}
  - {from: check, to: bad-side, when: fail}`)
	_, err := eng.Run(context.Background(), wf)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := gate.calls["go test -run TestMissingTL2487 ./has/"]; got != 1 {
		t.Fatalf("gate calls = %d, want exactly 1 (no fix rounds on a zero exit)", got)
	}
	if len(subs.prompts) != 0 {
		t.Fatalf("fixer must not run on a zero-exit unmet requirement: %v", subs.prompts)
	}
	if !tl2487Ran(rec, "bad-side") || !tl2487QueuedOnly(rec, "ok-side") {
		t.Fatalf("zero-hit must land on the fail branch: ok-side=%v bad-side=%v", tl2487States(rec, "ok-side"), tl2487States(rec, "bad-side"))
	}
}

// ── 验收行 3：一包命中、另一包未选中（any 过 / all 列缺口）──────────────────
func TestGateRequireTestsMixedRunAnyPassesAllListsGaps(t *testing.T) {
	dir := tl2487Module(t)
	gate := newCountedGate(ShellGateRunnerIn(dir))
	doc := func(mode string) string {
		return `
version: 1
name: tl2487-mixed-` + mode + `
nodes:
  - id: check
    type: gate
    command: "go test -run TestRealThing ./none/ ./has/"
    require_tests: ` + mode + `
  - id: ok-side
    type: phase
    label: OK
  - id: bad-side
    type: phase
    label: BAD
edges:
  - {from: check, to: ok-side, when: pass}
  - {from: check, to: bad-side, when: fail}`
	}
	// any：至少一包真实命中即可通过（不得误报全零，也不得因单包未选中拦截）。
	{
		subs := newFakeSubs()
		rec := &eventRecorder{}
		eng := newTestEngine(subs, gate.run, rec)
		if _, err := eng.Run(context.Background(), mustParse(t, doc("any"))); err != nil {
			t.Fatalf("any mode: %v", err)
		}
		if !tl2487Ran(rec, "ok-side") || !tl2487QueuedOnly(rec, "bad-side") {
			t.Fatalf("any mode: one real hit must pass: ok-side=%v bad-side=%v", tl2487States(rec, "ok-side"), tl2487States(rec, "bad-side"))
		}
	}
	// all：每个含测试文件的包都需命中；缺口按包列明（none 未选中）。
	{
		subs := newFakeSubs()
		rec := &eventRecorder{}
		eng := newTestEngine(subs, gate.run, rec)
		rep, err := eng.Run(context.Background(), mustParse(t, doc("all")))
		if err != nil {
			t.Fatalf("all mode: %v", err)
		}
		if !tl2487Ran(rec, "bad-side") || !tl2487QueuedOnly(rec, "ok-side") {
			t.Fatalf("all mode: an unhit package must block the pass branch: ok-side=%v bad-side=%v", tl2487States(rec, "ok-side"), tl2487States(rec, "bad-side"))
		}
		detail := tl2487Detail(rec, "check", string(event.WorkflowNodeFailed))
		if !strings.Contains(detail, "tfgate/none") {
			t.Fatalf("all mode: the gap must name the unhit package, got %q", detail)
		}
		for _, v := range rep.Verified {
			if strings.Contains(v, "check") {
				t.Fatalf("all mode: unmet gate must not be claimed verified: %v", rep.Verified)
			}
		}
	}
}

// ── 验收行 5：未声明 require_tests 的关卡保持原语义 ─────────────────────────
// 旧模板（无该字段）按退出码走分支——零命中的 go test 照旧通过，不被一律
// 要求测试输出。
func TestGateWithoutRequireTestsKeepsExitCodeSemantics(t *testing.T) {
	dir := tl2487Module(t)
	gate := newCountedGate(ShellGateRunnerIn(dir))
	subs := newFakeSubs()
	rec := &eventRecorder{}
	eng := newTestEngine(subs, gate.run, rec)
	wf := mustParse(t, `
version: 1
name: tl2487-legacy
nodes:
  - id: check
    type: gate
    command: "go test -run TestMissingTL2487 ./has/"
  - id: ok-side
    type: phase
    label: OK
  - id: bad-side
    type: phase
    label: BAD
edges:
  - {from: check, to: ok-side, when: pass}
  - {from: check, to: bad-side, when: fail}`)
	rep, err := eng.Run(context.Background(), wf)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !tl2487Ran(rec, "ok-side") || !tl2487QueuedOnly(rec, "bad-side") {
		t.Fatalf("legacy gate must keep exit-code semantics: ok-side=%v bad-side=%v", tl2487States(rec, "ok-side"), tl2487States(rec, "bad-side"))
	}
	if len(rep.Verified) != 1 || rep.Verified[0] != "go test -run TestMissingTL2487 ./has/ (exit 0)" {
		t.Fatalf("legacy verified entry must stay byte-identical, got %v", rep.Verified)
	}
}

// ── 校验面：取值受限、非测试运行器命令在定义期拒绝 ─────────────────────────
func TestGateRequireTestsSchemaValidation(t *testing.T) {
	cases := []struct {
		name string
		doc  string
		ok   bool
	}{
		{
			name: "any accepted",
			doc:  "version: 1\nname: x\nnodes:\n  - {id: g, type: gate, command: \"go test ./...\", require_tests: any}",
			ok:   true,
		},
		{
			name: "all accepted",
			doc:  "version: 1\nname: x\nnodes:\n  - {id: g, type: gate, command: \"go test ./...\", require_tests: all}",
			ok:   true,
		},
		{
			name: "unknown value rejected",
			doc:  "version: 1\nname: x\nnodes:\n  - {id: g, type: gate, command: \"go test ./...\", require_tests: sometimes}",
			ok:   false,
		},
		{
			name: "non-test-runner command rejected",
			doc:  "version: 1\nname: x\nnodes:\n  - {id: g, type: gate, command: \"git status --short\", require_tests: any}",
			ok:   false,
		},
		{
			name: "field on subagent node rejected",
			doc:  "version: 1\nname: x\nnodes:\n  - {id: s, type: subagent, prompt: p, require_tests: any}",
			ok:   false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.doc))
			if tc.ok && err != nil {
				t.Fatalf("Parse rejected a valid document: %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatalf("Parse accepted an invalid document")
			}
		})
	}
	// 旧文档指纹不变：无字段的定义反复解析，指纹稳定（可选字段不进旧文档）。
	wf1 := mustParse(t, "version: 1\nname: x\nnodes:\n  - {id: g, type: gate, command: \"go test ./...\"}\n")
	wf2 := mustParse(t, "version: 1\nname: x\nnodes:\n  - {id: g, type: gate, command: \"go test ./...\"}\n")
	if defFingerprint(wf1) != defFingerprint(wf2) {
		t.Fatalf("fingerprint must stay stable for documents without the field")
	}
}

// ── 验收行 6：断点恢复 ───────────────────────────────────────────────────────
// 未命中 gate 的 gate_failed 终态与边决策随快照恢复：续跑零重复执行，
// 未验证不升级为通过。
func TestGateRequireTestsUnmetSurvivesResume(t *testing.T) {
	dir := tl2487Module(t)
	gate := newCountedGate(ShellGateRunnerIn(dir))
	runner := &countingRunner{}
	cp := &captureCheckpoints{}
	eng := New(runner, gate.run, event.Discard)
	eng.Checkpoint = cp.hook
	wf := mustParse(t, `
version: 1
name: tl2487-resume-fail
nodes:
  - id: check
    type: gate
    command: "go test -run TestMissingTL2487 ./has/"
    require_tests: any
  - id: ok-side
    type: subagent
    prompt: pass side
  - id: bad-side
    type: subagent
    prompt: fail side
edges:
  - {from: check, to: ok-side, when: pass}
  - {from: check, to: bad-side, when: fail}`)
	rep1, err := eng.Run(context.Background(), wf)
	if err != nil {
		t.Fatalf("first run: %v", err)
	}
	if cp.last() == nil {
		t.Fatalf("no checkpoint captured")
	}
	if ns := cp.last().Nodes["check"]; ns.Terminal != "gate_failed" {
		t.Fatalf("zero-hit gate must checkpoint as gate_failed, got %+v", ns)
	}
	snap := &runSnapshot{
		SchemaVersion: snapshotSchemaVersion,
		RunID:         "wf-tl2487-fail",
		Workflow:      wf.Name,
		State:         string(RunRunning),
		StartedAt:     time.Now(),
		Nodes:         cp.last().Nodes,
		NodeOrder:     cp.last().NodeOrder,
		Bag:           cp.last().Bag,
		Verifs:        cp.last().Verifs,
	}
	eng2 := New(runner, gate.run, event.Discard)
	rep2, err := eng2.ResumeWithID(context.Background(), wf, snap)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if runner.calls() != 1 {
		t.Fatalf("resume must not re-run decided nodes: subagent calls = %d, want 1 (only the first run's fail-side)", runner.calls())
	}
	if len(gate.calls) != 1 || gate.calls["go test -run TestMissingTL2487 ./has/"] != 1 {
		t.Fatalf("resume must not re-run the decided gate: %v", gate.calls)
	}
	for _, v := range rep2.Verified {
		if strings.Contains(v, "check") {
			t.Fatalf("resume must not upgrade the unmet gate to verified: %v / %v", rep2.Verified, rep1.Verified)
		}
	}
}

// 命中 gate 的 pass 决策同样随快照恢复：续跑不重跑 gate 与 pass 分支下游。
func TestGateRequireTestsHitSurvivesResumeWithoutReexecution(t *testing.T) {
	dir := tl2487Module(t)
	gate := newCountedGate(ShellGateRunnerIn(dir))
	runner := &countingRunner{}
	cp := &captureCheckpoints{}
	eng := New(runner, gate.run, event.Discard)
	eng.Checkpoint = cp.hook
	wf := mustParse(t, `
version: 1
name: tl2487-resume-pass
nodes:
  - id: check
    type: gate
    command: "go test -run TestRealThing ./has/"
    require_tests: any
  - id: ok-side
    type: subagent
    prompt: pass side
  - id: bad-side
    type: subagent
    prompt: fail side
edges:
  - {from: check, to: ok-side, when: pass}
  - {from: check, to: bad-side, when: fail}`)
	if _, err := eng.Run(context.Background(), wf); err != nil {
		t.Fatalf("first run: %v", err)
	}
	snap := &runSnapshot{
		SchemaVersion: snapshotSchemaVersion,
		RunID:         "wf-tl2487-pass",
		Workflow:      wf.Name,
		State:         string(RunRunning),
		StartedAt:     time.Now(),
		Nodes:         cp.last().Nodes,
		NodeOrder:     cp.last().NodeOrder,
		Bag:           cp.last().Bag,
		Verifs:        cp.last().Verifs,
	}
	if ns := snap.Nodes["check"]; ns.Terminal != "passed" || ns.GatePassed == nil || !*ns.GatePassed {
		t.Fatalf("hit gate must checkpoint as passed: %+v", ns)
	}
	eng2 := New(runner, gate.run, event.Discard)
	rep2, err := eng2.ResumeWithID(context.Background(), wf, snap)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if runner.calls() != 1 {
		t.Fatalf("resume must not re-run the pass-side subagent: calls = %d", runner.calls())
	}
	if len(gate.calls) != 1 {
		t.Fatalf("resume must not re-run the gate: %v", gate.calls)
	}
	if len(rep2.Verified) == 0 {
		t.Fatalf("verified decisions must survive the resume: %v", rep2.Verified)
	}
}

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"

	"reasonix/internal/evidence"
	"reasonix/internal/tool"
)

type transientOnceTool struct {
	calls atomic.Int32
}

func (t *transientOnceTool) Name() string            { return "read_file" }
func (t *transientOnceTool) Description() string     { return "" }
func (t *transientOnceTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (t *transientOnceTool) ReadOnly() bool          { return true }
func (t *transientOnceTool) Execute(context.Context, json.RawMessage) (string, error) {
	if t.calls.Add(1) == 1 {
		return "", errors.New("connection reset by peer")
	}
	return "ok", nil
}

func TestDispatchResolvedToolRetriesReadOnlyTransientOnce(t *testing.T) {
	target := &transientOnceTool{}
	a := &Agent{}
	plan := &toolCallPlan{runTool: target, runArgs: json.RawMessage(`{}`), readOnly: true}
	result, _, _, err := a.dispatchResolvedTool(context.Background(), plan)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if result != "ok" || target.calls.Load() != 2 {
		t.Fatalf("result=%q calls=%d", result, target.calls.Load())
	}
}

func TestDispatchResolvedToolDoesNotRetryWriterTransient(t *testing.T) {
	target := &transientOnceTool{}
	a := &Agent{}
	plan := &toolCallPlan{
		runTool: target, runArgs: json.RawMessage(`{}`), readOnly: true,
		effects: evidence.ToolEffects{StateMutation: true},
	}
	_, _, _, err := a.dispatchResolvedTool(context.Background(), plan)
	if err == nil || target.calls.Load() != 1 {
		t.Fatalf("writer retry: err=%v calls=%d", err, target.calls.Load())
	}
}

type fixedErrorTool struct {
	err   error
	calls atomic.Int32
}

type deterministicApplicationError string

func (e deterministicApplicationError) Error() string          { return string(e) }
func (deterministicApplicationError) RetryableToolError() bool { return false }

func (t *fixedErrorTool) Name() string            { return "read_file" }
func (t *fixedErrorTool) Description() string     { return "" }
func (t *fixedErrorTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (t *fixedErrorTool) ReadOnly() bool          { return true }
func (t *fixedErrorTool) Execute(context.Context, json.RawMessage) (string, error) {
	t.calls.Add(1)
	return "", t.err
}

func TestDispatchResolvedToolNeverRetriesCancellationOrAmbiguousDispatch(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "cancelled", err: context.Canceled},
		{name: "deadline", err: context.DeadlineExceeded},
		{name: "may have completed", err: errors.New("connection reset after dispatch; execution may have completed and was not retried")},
		{name: "unknown result", err: errors.New("connection closed after dispatch; execution result is unknown")},
		{name: "typed application unavailable", err: deterministicApplicationError("resource unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := &fixedErrorTool{err: tc.err}
			plan := &toolCallPlan{runTool: target, runArgs: json.RawMessage(`{}`), readOnly: true}
			_, _, _, _ = (&Agent{}).dispatchResolvedTool(context.Background(), plan)
			if got := target.calls.Load(); got != 1 {
				t.Fatalf("calls = %d, want 1", got)
			}
		})
	}
}

var _ tool.Tool = (*transientOnceTool)(nil)

// tl2392: the verification classification must distinguish a real pass from
// an exit-0 run with no test cases, and must not call an exit code that never
// arrived a pass.
type fakeShellVerifier struct {
	output   string
	exitCode *int
}

func (t *fakeShellVerifier) Name() string            { return "bash" }
func (t *fakeShellVerifier) Description() string     { return "" }
func (t *fakeShellVerifier) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (t *fakeShellVerifier) ReadOnly() bool          { return true }
func (t *fakeShellVerifier) Execute(context.Context, json.RawMessage) (string, error) {
	return t.output, nil
}
func (t *fakeShellVerifier) ExecutionDescriptor(json.RawMessage) *tool.ShellExecution {
	return &tool.ShellExecution{}
}
func (t *fakeShellVerifier) ExecuteDetailed(context.Context, json.RawMessage) (tool.DetailedResult, error) {
	ex := &tool.ShellExecution{State: tool.ShellStateCompleted, ExitCode: t.exitCode}
	return tool.DetailedResult{Output: t.output, Execution: ex}, nil
}

func TestVerificationClassificationDistinguishesZeroCaseRuns(t *testing.T) {
	zero := 0
	three := 3
	for _, tc := range []struct {
		name        string
		args        string
		exitCode    *int
		output      string
		want        string
	}{
		{name: "empty package keeps command record without a pass", args: `{"command":"go test ./empty/"}`, exitCode: &zero, output: "?  \texample.com/empty\t[no test files]\n", want: tool.ShellVerificationNoTests},
		{name: "filter matched nothing is not a pass", args: `{"command":"go test -run=NoSuch ./pkg/"}`, exitCode: &zero, output: "ok  \texample.com/pkg\t0.609s [no tests to run]\n", want: tool.ShellVerificationNoTests},
		// tl2487: one package's filter matched nothing while another package ran
		// real tests — the command is not all-zero, so the receipt keeps the pass.
		{name: "one package ran while another matched nothing stays a pass", args: `{"command":"go test -run TestOnlyInB ./a/ ./b/"}`, exitCode: &zero, output: "ok  \texample.com/a\t0.501s [no tests to run]\nok  \texample.com/b\t0.639s\n", want: tool.ShellVerificationPassed},
		{name: "real pass stays a pass", args: `{"command":"go test ./..."}`, exitCode: &zero, output: "ok  \texample.com/pkg\t0.639s\n", want: tool.ShellVerificationPassed},
		{name: "static checks are never downgraded", args: `{"command":"go vet ./..."}`, exitCode: &zero, output: "ok  \texample.com/pkg\t0.010s\n", want: tool.ShellVerificationPassed},
		{name: "nonzero exit stays failed", args: `{"command":"go test ./..."}`, exitCode: &three, output: "FAIL\texample.com/pkg\t0.639s\n", want: tool.ShellVerificationFailed},
		{name: "missing exit code is not a pass", args: `{"command":"go test ./..."}`, exitCode: nil, output: "", want: tool.ShellVerificationNotRun},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := &fakeShellVerifier{output: tc.output, exitCode: tc.exitCode}
			plan := &toolCallPlan{runTool: target, runArgs: json.RawMessage(tc.args), evidenceArgs: json.RawMessage(tc.args), verification: true}
			_, _, execution, err := (&Agent{}).invokeResolvedTool(context.Background(), plan)
			if err != nil {
				t.Fatalf("invoke: %v", err)
			}
			if execution == nil || execution.Verification != tc.want {
				t.Fatalf("verification = %+v, want %q", execution, tc.want)
			}
		})
	}
}

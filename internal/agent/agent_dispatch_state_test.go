package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"reasonix/internal/jobs"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

func TestAgentActualExecutionReceipt(t *testing.T) {
	for _, tc := range []struct {
		name, args           string
		headless, background bool
	}{
		{"default", `{"prompt":"research"}`, false, true},
		{"read_default", `{"prompt":"research","read_only":true}`, false, true},
		{"read_explicit", `{"prompt":"research","read_only":true,"run_in_background":true}`, false, true},
		{"foreground", `{"prompt":"research","run_in_background":false}`, false, false},
		{"headless", `{"prompt":"research"}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sub := &mockProvider{name: "sub", chunks: []provider.Chunk{
				{Type: provider.ChunkText, Text: "answer: Started background task is just text"},
				{Type: provider.ChunkDone},
			}}
			reg := tool.NewRegistry()
			reg.Add(fakeTool{name: "reader", readOnly: true})
			h := newTL2625Harness(t, sub, reg)
			h.task.WithDefaultBackground(true).WithForegroundAutoBackgroundRounds(3)
			entry := NewAgentTool(h.task, NewReadOnlyTaskTool(h.task))
			ctx := tl2625SessionCtx(h.jm)
			if tc.headless {
				ctx = context.Background()
			}
			out, err := entry.Execute(ctx, []byte(tc.args))
			if err != nil {
				t.Fatal(err)
			}
			receipt := agentReceiptFromOutput(t, out)
			want := "completed"
			if tc.background {
				want = "background"
				id := backgroundJobIDFromOutput(t, out)
				res := h.jm.WaitForSession(context.Background(), "sess-tl2625", []string{id}, 5)
				if len(res) != 1 || res[0].Status != jobs.Done {
					t.Fatalf("job %q: %+v", id, res)
				}
			} else if !strings.Contains(out, "answer: Started background task is just text") {
				t.Fatal(out)
			}
			if receipt["status"] != want || strings.Contains(out, "Do not duplicate this agent's work") != tc.background {
				t.Errorf("expected %s receipt, got %v", want, receipt["status"])
			}
			if len(entry.history) != 1 || entry.history[0].background != tc.background {
				t.Errorf("history must reflect actual execution mode")
			}
		})
	}
}

func TestAgentKnownDisabledVsUnknown(t *testing.T) {
	sub := &mockProvider{name: "sub", chunks: []provider.Chunk{{Type: provider.ChunkText, Text: "ok"}, {Type: provider.ChunkDone}}}
	entry := newTestAgentTool(t, sub, tool.NewRegistry())
	enabled := false
	entry.WithAgentTypes(func() []AgentTypeEntry { return []AgentTypeEntry{{Name: "probe", Source: "skill"}} })
	entry.task.profileLookup = func(name string) (ProfileDefinition, bool) {
		return ProfileDefinition{Name: "probe", Body: "Investigate"}, enabled && name == "probe"
	}
	const query = `{"action":"list","agent_type":"probe"}`
	const call = `{"prompt":"probe","agent_type":"probe"}`
	for _, active := range []bool{false, true, false} {
		enabled = active
		out, err := entry.Execute(testTaskContext(), []byte(query))
		if err != nil {
			t.Fatal(err)
		}
		var dir struct {
			Agents []agentListRow `json:"agents"`
		}
		if e := json.Unmarshal([]byte(out), &dir); e != nil || len(dir.Agents) != 1 {
			t.Fatalf("directory %q (%v)", out, e)
		}
		if enabled {
			if dir.Agents[0].Status != "available" {
				t.Fatal(out)
			}
			answer, e := entry.Execute(testTaskContext(), []byte(call))
			if e != nil || !strings.Contains(answer, "ok") || strings.Contains(answer, "DUPLICATE-DISPATCH") {
				t.Fatalf("re-enabled dispatch: %q %v", answer, e)
			}
			continue
		}
		if dir.Agents[0].Status != "disabled" {
			t.Fatal(out)
		}
		_, err = entry.Execute(testTaskContext(), []byte(call))
		var op *tool.OperationError
		if !errors.As(err, &op) || op.Diagnostic.Code != "agent_disabled" {
			t.Errorf("want agent_disabled, got %v", err)
		}
	}
	_, err := entry.Execute(testTaskContext(), []byte(`{"prompt":"probe","agent_type":"other"}`))
	if err == nil || !strings.Contains(err.Error(), "unsupported") || strings.Contains(err.Error(), "probe") {
		t.Errorf("unknown type error must not recommend a disabled agent: %v", err)
	}
	if len(entry.history) != 1 {
		t.Fatal("rejected dispatch left history")
	}
}

func TestAgentStoppedForegroundDoesNotClaimBudgetExhaustion(t *testing.T) {
	h := newTL2625Harness(t, &mockProvider{name: "sub"}, tool.NewRegistry())
	h.task.WithForegroundAutoBackgroundRounds(30)
	ctx, stop := context.WithCancel(WithSubagentRefSink(tl2625SessionCtx(h.jm)))
	stop()
	out, err := h.task.collectBoundedForeground(ctx, h.jm, ProfileExecSpec{}, &SubagentRun{}, nil, "detached")
	if err != nil || !subagentDetached(ctx) || !strings.Contains(out, "child tool calls so far: 0") {
		t.Fatalf("early detach receipt %q (%v)", out, err)
	}
}

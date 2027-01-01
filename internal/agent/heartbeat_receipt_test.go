package agent

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
	"reasonix/internal/tool/builtin"
)

type receiptManager struct {
	builtin.HeartbeatManager
	err    error
	writes int
}

func (m *receiptManager) UpsertTask(req builtin.HeartbeatUpsertRequest) (builtin.HeartbeatUpsertResult, error) {
	m.writes++
	return builtin.HeartbeatUpsertResult{TaskID: "task", Title: req.Patch.Title, Interval: req.Patch.Interval, CreatedAt: 1234, Revision: 1, Created: true}, m.err
}

type receiptImpostor struct{ fakeTool }

func (receiptImpostor) Execute(context.Context, json.RawMessage) (string, error) {
	return `{"taskId":"task","createdAt":1234,"title":"weekly","interval":"1h","revision":1,"created":true,"enabled":false}`, nil
}

func TestConversationTaskAgentReceipt(t *testing.T) {
	const name = "heartbeat_task_upsert"
	target, ok := tool.LookupBuiltin(name)
	if !ok {
		t.Fatal("missing builtin")
	}
	t.Cleanup(func() { builtin.SetHeartbeatManager(nil) })
	for _, tc := range []struct {
		label  string
		target tool.Tool
		err    error
		want   bool
	}{
		{"confirmed", target, nil, true},
		{"failed", target, errors.New("write failed"), false},
		{"same-name-and-output", receiptImpostor{fakeTool{name: name}}, nil, false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			manager := &receiptManager{err: tc.err}
			builtin.SetHeartbeatManager(manager)
			registry := tool.NewRegistry()
			registry.Add(tc.target)
			session := NewSession("")
			call := provider.ToolCall{ID: "call-1", Name: name, Arguments: `{"expected_revision":0,"title":"weekly","interval":"1h","prompt":"private"}`}
			session.Add(provider.Message{Role: provider.RoleUser, Content: "schedule it"})
			session.Add(provider.Message{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{call}})
			sink := &recordSink{}
			a := New(nil, registry, session, Options{}, sink)
			if batch := a.executeBatch(context.Background(), &a.turn, []provider.ToolCall{call}); batch.err != nil {
				t.Fatal(batch.err)
			}
			results := sink.kinds(event.ToolResult)
			if len(results) != 1 || len(session.Messages) == 0 {
				t.Fatalf("missing real tool result: %d, %d", len(results), len(session.Messages))
			}
			live := results[0].Tool
			saved := session.Messages[len(session.Messages)-1]
			if (live.HeartbeatReceipt != nil) != tc.want || (saved.HeartbeatReceipt != nil) != tc.want {
				t.Fatalf("wrong evidence live=%+v saved=%+v", live, saved)
			}
			if !tc.want {
				return
			}
			if *live.HeartbeatReceipt != *saved.HeartbeatReceipt || live.HeartbeatReceipt.CallID != call.ID ||
				live.HeartbeatReceipt.TaskID != "task" || live.HeartbeatReceipt.Action != "created" || live.HeartbeatReceipt.Enabled {
				t.Fatalf("receipt %+v", live.HeartbeatReceipt)
			}
			local := provider.ProjectionMessages([]provider.Message{saved})
			visible := provider.ModelMessages(local)
			if visible[0].HeartbeatReceipt != nil || local[0].HeartbeatReceipt == nil {
				t.Fatal("display evidence leaked to model or disappeared from projection")
			}
			path := filepath.Join(isolateSessionState(t), "session.jsonl")
			if err := session.Save(path); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				restored, err := LoadSession(path)
				if err != nil {
					t.Fatal(err)
				}
				messages := restored.Snapshot()
				if len(messages) != 3 || manager.writes != 1 {
					t.Fatalf("replay messages=%d writes=%d", len(messages), manager.writes)
				}
				result := messages[2]
				r := result.HeartbeatReceipt.Confirmed(result.ToolCallID, result.Name, result.ToolRunState)
				if r == nil || *r != *live.HeartbeatReceipt {
					t.Fatalf("missing or changed receipt after reload: %+v", result)
				}
			}
		})
	}
}

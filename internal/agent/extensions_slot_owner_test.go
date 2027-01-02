package agent

import (
	"context"
	"encoding/json"
	"errors"
	"reasonix/internal/event"
	"reasonix/internal/extension"
	"reasonix/internal/extension/dispatch"
	"reasonix/internal/extension/protocol"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
	"strings"
	"testing"
)

// --- slot-owner strategy phase (two-phase ruling: chain walk, then the slot
// owner's RunStrategy as the final replacement phase) ---

func TestContextPrepareSlotOwnerConsulted(t *testing.T) {
	// The owner declared ONLY replaces (no intercepts): the chain is empty,
	// yet its strategy ruling must drive the request.
	client := &fakeDispatchClient{interceptFn: func(ev protocol.InterceptEvent, _ json.RawMessage) (protocol.InterceptResult, error) {
		if ev == protocol.EventContextPrepare {
			return replaceWith(t, dispatch.ContextPayload{Messages: []protocol.ProviderMessage{
				{Role: protocol.ProviderRoleSystem, Content: "OWNER SYS"},
				{Role: protocol.ProviderRoleUser, Content: "OWNER USER"},
			}}), nil
		}
		return protocol.InterceptResult{Decision: protocol.DecisionContinue}, nil
	}}
	d := newExtSlotDispatcher(client, false, nil, nil,
		map[extension.Slot]string{extension.SlotContext: extTestPlugin})
	mp := &mockProvider{name: "p", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "answer"}, {Type: provider.ChunkDone},
	}}
	sess := NewSession("sys")
	a := New(mp, tool.NewRegistry(), sess, Options{Extensions: d}, event.Discard)
	if err := a.Run(context.Background(), "hello"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := requestContents(mp.requests[0]); !strings.Contains(got, "OWNER USER") || strings.Contains(got, "hello") {
		t.Fatalf("request = %q, want the slot owner's replacement", got)
	}
	if sc := sessionContents(sess); strings.Contains(sc, "OWNER USER") {
		t.Fatalf("session mutated by the owner's replacement:\n%s", sc)
	}
}

func TestContextPrepareSlotOwnerFinalSayAfterChain(t *testing.T) {
	// The owner declared BOTH intercepts and replaces: it participates as a
	// chain interceptor first, then as the slot strategy — and the strategy
	// sees the chain's output.
	calls := 0
	client := &fakeDispatchClient{interceptFn: func(ev protocol.InterceptEvent, payload json.RawMessage) (protocol.InterceptResult, error) {
		if ev != protocol.EventContextPrepare {
			return protocol.InterceptResult{Decision: protocol.DecisionContinue}, nil
		}
		calls++
		var in dispatch.ContextPayload
		if err := json.Unmarshal(payload, &in); err != nil {
			return protocol.InterceptResult{}, err
		}
		if calls == 1 {
			return replaceWith(t, dispatch.ContextPayload{Messages: []protocol.ProviderMessage{
				{Role: protocol.ProviderRoleUser, Content: "CHAIN VALUE"},
			}}), nil
		}
		if got := in.Messages[0].Content; got != "CHAIN VALUE" {
			t.Errorf("strategy phase received %q, want the chain's output", got)
		}
		return replaceWith(t, dispatch.ContextPayload{Messages: []protocol.ProviderMessage{
			{Role: protocol.ProviderRoleUser, Content: "OWNER VALUE"},
		}}), nil
	}}
	d := newExtSlotDispatcher(client, false, nil,
		[]extension.InterceptorPoint{extension.PointContextPrepare},
		map[extension.Slot]string{extension.SlotContext: extTestPlugin})
	mp := &mockProvider{name: "p", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "answer"}, {Type: provider.ChunkDone},
	}}
	a := New(mp, tool.NewRegistry(), NewSession("sys"), Options{Extensions: d}, event.Discard)
	if err := a.Run(context.Background(), "hello"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if calls != 2 {
		t.Fatalf("owner consulted %d times, want 2 (chain, then strategy)", calls)
	}
	if got := requestContents(mp.requests[0]); !strings.Contains(got, "OWNER VALUE") || strings.Contains(got, "CHAIN VALUE") {
		t.Fatalf("request = %q, want the strategy ruling to win", got)
	}
}

func TestContextPrepareSlotOwnerFailureIsFatal(t *testing.T) {
	// Slot ownership alone makes the extension required-class (required=false
	// here): its timeout fails the operation.
	client := &fakeDispatchClient{interceptFn: func(protocol.InterceptEvent, json.RawMessage) (protocol.InterceptResult, error) {
		return protocol.InterceptResult{}, errors.New("sidecar timeout")
	}}
	d := newExtSlotDispatcher(client, false, nil, nil,
		map[extension.Slot]string{extension.SlotContext: extTestPlugin})
	mp := &mockProvider{name: "p", chunks: []provider.Chunk{{Type: provider.ChunkDone}}}
	a := New(mp, tool.NewRegistry(), NewSession("sys"), Options{Extensions: d}, event.Discard)
	err := a.Run(context.Background(), "hello")
	if err == nil || !strings.Contains(err.Error(), "extension fake failed at context.prepare") {
		t.Fatalf("Run err = %v, want the owner failure", err)
	}
}

func TestProviderRequestSlotOwnerConsulted(t *testing.T) {
	client := &fakeDispatchClient{interceptFn: func(ev protocol.InterceptEvent, payload json.RawMessage) (protocol.InterceptResult, error) {
		if ev == protocol.EventProviderRequest {
			var in dispatch.ProviderRequestPayload
			if err := json.Unmarshal(payload, &in); err != nil {
				return protocol.InterceptResult{}, err
			}
			in.Request.Messages = append(in.Request.Messages, protocol.ProviderMessage{
				Role: protocol.ProviderRoleUser, Content: "OWNER INJECTED",
			})
			return replaceWith(t, in), nil
		}
		return protocol.InterceptResult{Decision: protocol.DecisionContinue}, nil
	}}
	d := newExtSlotDispatcher(client, false, nil, nil,
		map[extension.Slot]string{extension.SlotProviderRequest: extTestPlugin})
	mp := &mockProvider{name: "p", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "answer"}, {Type: provider.ChunkDone},
	}}
	sess := NewSession("sys")
	a := New(mp, tool.NewRegistry(), sess, Options{Extensions: d}, event.Discard)
	if err := a.Run(context.Background(), "hello"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := requestContents(mp.requests[0]); !strings.Contains(got, "OWNER INJECTED") {
		t.Fatalf("request = %q, want the slot owner's replacement", got)
	}
	if sc := sessionContents(sess); strings.Contains(sc, "OWNER INJECTED") {
		t.Fatalf("session mutated by the owner's replacement:\n%s", sc)
	}
}

func TestProviderRequestSlotOwnerFinalSayAfterChain(t *testing.T) {
	calls := 0
	client := &fakeDispatchClient{interceptFn: func(ev protocol.InterceptEvent, payload json.RawMessage) (protocol.InterceptResult, error) {
		if ev != protocol.EventProviderRequest {
			return protocol.InterceptResult{Decision: protocol.DecisionContinue}, nil
		}
		calls++
		var in dispatch.ProviderRequestPayload
		if err := json.Unmarshal(payload, &in); err != nil {
			return protocol.InterceptResult{}, err
		}
		marker := "CHAIN MARKER"
		if calls == 2 {
			var last string
			if n := len(in.Request.Messages); n > 0 {
				last = in.Request.Messages[n-1].Content
			}
			if last != "CHAIN MARKER" {
				t.Errorf("strategy phase last message = %q, want the chain's output", last)
			}
			marker = "OWNER MARKER"
		}
		in.Request.Messages = append(in.Request.Messages, protocol.ProviderMessage{
			Role: protocol.ProviderRoleUser, Content: marker,
		})
		return replaceWith(t, in), nil
	}}
	d := newExtSlotDispatcher(client, false, nil,
		[]extension.InterceptorPoint{extension.PointProviderRequest},
		map[extension.Slot]string{extension.SlotProviderRequest: extTestPlugin})
	mp := &mockProvider{name: "p", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "answer"}, {Type: provider.ChunkDone},
	}}
	a := New(mp, tool.NewRegistry(), NewSession("sys"), Options{Extensions: d}, event.Discard)
	if err := a.Run(context.Background(), "hello"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if calls != 2 {
		t.Fatalf("owner consulted %d times, want 2 (chain, then strategy)", calls)
	}
	got := requestContents(mp.requests[0])
	if !strings.Contains(got, "OWNER MARKER") || !strings.Contains(got, "CHAIN MARKER") {
		t.Fatalf("request = %q, want both chain and owner replacements", got)
	}
}

func TestProviderRequestSlotOwnerFailureIsFatal(t *testing.T) {
	client := &fakeDispatchClient{interceptFn: func(protocol.InterceptEvent, json.RawMessage) (protocol.InterceptResult, error) {
		return protocol.InterceptResult{}, errors.New("sidecar timeout")
	}}
	d := newExtSlotDispatcher(client, false, nil, nil,
		map[extension.Slot]string{extension.SlotProviderRequest: extTestPlugin})
	mp := &mockProvider{name: "p", chunks: []provider.Chunk{{Type: provider.ChunkDone}}}
	a := New(mp, tool.NewRegistry(), NewSession("sys"), Options{Extensions: d}, event.Discard)
	err := a.Run(context.Background(), "hello")
	if err == nil || !strings.Contains(err.Error(), "extension fake failed at provider.request") {
		t.Fatalf("Run err = %v, want the owner failure", err)
	}
}

func TestProviderResponseSlotOwnerConsulted(t *testing.T) {
	client := &fakeDispatchClient{interceptFn: func(ev protocol.InterceptEvent, _ json.RawMessage) (protocol.InterceptResult, error) {
		if ev == protocol.EventProviderResponse {
			return replaceWith(t, dispatch.ProviderResponsePayload{Text: "OWNER ANSWER"}), nil
		}
		return protocol.InterceptResult{Decision: protocol.DecisionContinue}, nil
	}}
	d := newExtSlotDispatcher(client, false, nil, nil,
		map[extension.Slot]string{extension.SlotProviderResponse: extTestPlugin})
	mp := &mockProvider{name: "p", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "ORIGINAL"}, {Type: provider.ChunkDone},
	}}
	sess := NewSession("sys")
	a := New(mp, tool.NewRegistry(), sess, Options{Extensions: d}, event.Discard)
	if err := a.Run(context.Background(), "hello"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	assistants := assistantMessages(sess)
	if len(assistants) != 1 || assistants[0].Content != "OWNER ANSWER" {
		t.Fatalf("assistant turn = %+v, want the slot owner's replacement persisted", assistants)
	}
}

func TestProviderResponseSlotOwnerFinalSayAfterChain(t *testing.T) {
	calls := 0
	client := &fakeDispatchClient{interceptFn: func(ev protocol.InterceptEvent, payload json.RawMessage) (protocol.InterceptResult, error) {
		if ev != protocol.EventProviderResponse {
			return protocol.InterceptResult{Decision: protocol.DecisionContinue}, nil
		}
		calls++
		var in dispatch.ProviderResponsePayload
		if err := json.Unmarshal(payload, &in); err != nil {
			return protocol.InterceptResult{}, err
		}
		if calls == 1 {
			return replaceWith(t, dispatch.ProviderResponsePayload{Text: "CHAIN TEXT"}), nil
		}
		if in.Text != "CHAIN TEXT" {
			t.Errorf("strategy phase received %q, want the chain's output", in.Text)
		}
		return replaceWith(t, dispatch.ProviderResponsePayload{Text: "OWNER TEXT"}), nil
	}}
	d := newExtSlotDispatcher(client, false, nil,
		[]extension.InterceptorPoint{extension.PointProviderResponse},
		map[extension.Slot]string{extension.SlotProviderResponse: extTestPlugin})
	mp := &mockProvider{name: "p", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "ORIGINAL"}, {Type: provider.ChunkDone},
	}}
	sess := NewSession("sys")
	a := New(mp, tool.NewRegistry(), sess, Options{Extensions: d}, event.Discard)
	if err := a.Run(context.Background(), "hello"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if calls != 2 {
		t.Fatalf("owner consulted %d times, want 2 (chain, then strategy)", calls)
	}
	assistants := assistantMessages(sess)
	if len(assistants) != 1 || assistants[0].Content != "OWNER TEXT" {
		t.Fatalf("assistant turn = %+v, want the strategy ruling persisted", assistants)
	}
}

func TestProviderResponseSlotOwnerFailureIsFatal(t *testing.T) {
	client := &fakeDispatchClient{interceptFn: func(protocol.InterceptEvent, json.RawMessage) (protocol.InterceptResult, error) {
		return protocol.InterceptResult{}, errors.New("sidecar timeout")
	}}
	d := newExtSlotDispatcher(client, false, nil, nil,
		map[extension.Slot]string{extension.SlotProviderResponse: extTestPlugin})
	mp := &mockProvider{name: "p", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "ORIGINAL"}, {Type: provider.ChunkDone},
	}}
	sess := NewSession("sys")
	a := New(mp, tool.NewRegistry(), sess, Options{Extensions: d}, event.Discard)
	err := a.Run(context.Background(), "hello")
	if err == nil || !strings.Contains(err.Error(), "extension fake failed at provider.response") {
		t.Fatalf("Run err = %v, want the owner failure", err)
	}
	if n := len(assistantMessages(sess)); n != 0 {
		t.Fatalf("failed owner ruling persisted %d assistant turns, want 0", n)
	}
}

func TestPermissionDecisionSlotOwnerVeto(t *testing.T) {
	// The owner declared ONLY replaces. Its block vetoes even a chain allow —
	// and here even the host allow.
	client := &fakeDispatchClient{interceptFn: func(ev protocol.InterceptEvent, _ json.RawMessage) (protocol.InterceptResult, error) {
		if ev == protocol.EventPermissionDecision {
			return blockWith("owner policy says no"), nil
		}
		return protocol.InterceptResult{Decision: protocol.DecisionContinue}, nil
	}}
	d := newExtSlotDispatcher(client, false, nil, nil,
		map[extension.Slot]string{extension.SlotPermission: extTestPlugin})
	rec := &recordingTool{name: "edit_file", readOnly: false}
	reg := tool.NewRegistry()
	reg.Add(rec)
	a := New(nil, reg, NewSession(""), Options{Gate: &stubGate{}, Extensions: d}, event.Discard)
	out := a.executeOne(context.Background(), &a.turn, provider.ToolCall{Name: "edit_file", Arguments: `{"path":"/x"}`})
	if !out.blocked || !strings.Contains(out.output, "owner policy says no") {
		t.Fatalf("outcome = %+v, want the owner's veto", out)
	}
	if rec.execs != 0 {
		t.Fatal("owner-vetoed tool executed")
	}
}

func TestPermissionDecisionSlotOwnerFinalAfterChainAllow(t *testing.T) {
	// Both phases: the chain's allow overrides the host deny first, then the
	// owner's strategy block vetoes the call — strategy is the final phase.
	calls := 0
	client := &fakeDispatchClient{interceptFn: func(ev protocol.InterceptEvent, _ json.RawMessage) (protocol.InterceptResult, error) {
		if ev != protocol.EventPermissionDecision {
			return protocol.InterceptResult{Decision: protocol.DecisionContinue}, nil
		}
		calls++
		if calls == 1 {
			return protocol.InterceptResult{Decision: protocol.DecisionAllow}, nil
		}
		return blockWith("owner vetoes the chain allow"), nil
	}}
	d := newExtSlotDispatcher(client, false, nil,
		[]extension.InterceptorPoint{extension.PointPermissionDecision},
		map[extension.Slot]string{extension.SlotPermission: extTestPlugin})
	rec := &recordingTool{name: "edit_file", readOnly: false}
	reg := tool.NewRegistry()
	reg.Add(rec)
	gate := &stubGate{deny: map[string]bool{"edit_file": true}}
	a := New(nil, reg, NewSession(""), Options{Gate: gate, Extensions: d}, event.Discard)
	out := a.executeOne(context.Background(), &a.turn, provider.ToolCall{Name: "edit_file", Arguments: `{"path":"/x"}`})
	if calls != 2 {
		t.Fatalf("owner consulted %d times, want 2 (chain, then strategy)", calls)
	}
	if !out.blocked || !strings.Contains(out.output, "owner vetoes the chain allow") {
		t.Fatalf("outcome = %+v, want the owner's final veto", out)
	}
	if rec.execs != 0 {
		t.Fatal("owner-vetoed tool executed")
	}
}

func TestPermissionDecisionSlotOwnerFailureIsFatal(t *testing.T) {
	client := &fakeDispatchClient{interceptFn: func(protocol.InterceptEvent, json.RawMessage) (protocol.InterceptResult, error) {
		return protocol.InterceptResult{}, errors.New("sidecar timeout")
	}}
	d := newExtSlotDispatcher(client, false, nil, nil,
		map[extension.Slot]string{extension.SlotPermission: extTestPlugin})
	rec := &recordingTool{name: "edit_file", readOnly: false}
	reg := tool.NewRegistry()
	reg.Add(rec)
	a := New(nil, reg, NewSession(""), Options{Gate: &stubGate{}, Extensions: d}, event.Discard)
	out := a.executeOne(context.Background(), &a.turn, provider.ToolCall{Name: "edit_file", Arguments: `{"path":"/x"}`})
	if !out.blocked || !strings.Contains(out.output, "extension fake failed at permission.decision") {
		t.Fatalf("outcome = %+v, want the owner failure", out)
	}
	if rec.execs != 0 {
		t.Fatal("failed owner still let the tool run")
	}
}

func TestCompactionPrepareSlotOwnerConsulted(t *testing.T) {
	client := &fakeDispatchClient{interceptFn: func(ev protocol.InterceptEvent, payload json.RawMessage) (protocol.InterceptResult, error) {
		if ev == protocol.EventCompactionPrepare {
			var in dispatch.CompactionPreparePayload
			if err := json.Unmarshal(payload, &in); err != nil {
				return protocol.InterceptResult{}, err
			}
			in.Guidance = "OWNER GUIDANCE"
			return replaceWith(t, in), nil
		}
		return protocol.InterceptResult{Decision: protocol.DecisionContinue}, nil
	}}
	d := newExtSlotDispatcher(client, false, nil, nil,
		map[extension.Slot]string{extension.SlotCompaction: extTestPlugin})
	mp, a := newCompactionAgent(t, d)
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	if instruction := mp.requests[0].Messages[len(mp.requests[0].Messages)-1].Content; !strings.Contains(instruction, "OWNER GUIDANCE") {
		t.Fatalf("final summary instruction missing the owner's guidance:\n%.200q", instruction)
	}
}

func TestCompactionPrepareSlotOwnerFinalSayAfterChain(t *testing.T) {
	calls := 0
	client := &fakeDispatchClient{interceptFn: func(ev protocol.InterceptEvent, payload json.RawMessage) (protocol.InterceptResult, error) {
		if ev != protocol.EventCompactionPrepare {
			return protocol.InterceptResult{Decision: protocol.DecisionContinue}, nil
		}
		calls++
		var in dispatch.CompactionPreparePayload
		if err := json.Unmarshal(payload, &in); err != nil {
			return protocol.InterceptResult{}, err
		}
		if calls == 1 {
			in.Guidance = "CHAIN GUIDANCE"
			return replaceWith(t, in), nil
		}
		if in.Guidance != "CHAIN GUIDANCE" {
			t.Errorf("strategy phase guidance = %q, want the chain's output", in.Guidance)
		}
		in.Guidance = "OWNER GUIDANCE"
		return replaceWith(t, in), nil
	}}
	d := newExtSlotDispatcher(client, false, nil,
		[]extension.InterceptorPoint{extension.PointCompactionPrepare},
		map[extension.Slot]string{extension.SlotCompaction: extTestPlugin})
	mp, a := newCompactionAgent(t, d)
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	if calls != 2 {
		t.Fatalf("owner consulted %d times, want 2 (chain, then strategy)", calls)
	}
	instruction := mp.requests[0].Messages[len(mp.requests[0].Messages)-1].Content
	if !strings.Contains(instruction, "OWNER GUIDANCE") || strings.Contains(instruction, "CHAIN GUIDANCE") {
		t.Fatalf("final summary instruction = %.200q, want the strategy ruling to win", instruction)
	}
}

func TestCompactionPrepareSlotOwnerFailureIsFatal(t *testing.T) {
	client := &fakeDispatchClient{interceptFn: func(protocol.InterceptEvent, json.RawMessage) (protocol.InterceptResult, error) {
		return protocol.InterceptResult{}, errors.New("sidecar timeout")
	}}
	d := newExtSlotDispatcher(client, false, nil, nil,
		map[extension.Slot]string{extension.SlotCompaction: extTestPlugin})
	mp, a := newCompactionAgent(t, d)
	before := len(a.Session().Messages)
	err := a.CompactNow(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "extension fake failed at compaction.prepare") {
		t.Fatalf("CompactNow err = %v, want the owner failure", err)
	}
	if len(mp.requests) != 0 || len(a.Session().Messages) != before {
		t.Fatal("failed owner still ran the summarizer or rewrote the session")
	}
}

func TestCompactionCompleteSlotOwnerConsulted(t *testing.T) {
	client := &fakeDispatchClient{interceptFn: func(ev protocol.InterceptEvent, _ json.RawMessage) (protocol.InterceptResult, error) {
		if ev == protocol.EventCompactionComplete {
			return replaceWith(t, dispatch.CompactionCompletePayload{Summary: "OWNER SUMMARY"}), nil
		}
		return protocol.InterceptResult{Decision: protocol.DecisionContinue}, nil
	}}
	d := newExtSlotDispatcher(client, false, nil, nil,
		map[extension.Slot]string{extension.SlotCompaction: extTestPlugin})
	_, a := newCompactionAgent(t, d)
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	if sc := joinContents(visibleContext(a)); !strings.Contains(sc, "OWNER SUMMARY") {
		t.Fatalf("projection missing the owner's summary:\n%.200q", sc)
	}
}

func TestCompactionCompleteSlotOwnerFinalSayAfterChain(t *testing.T) {
	calls := 0
	client := &fakeDispatchClient{interceptFn: func(ev protocol.InterceptEvent, payload json.RawMessage) (protocol.InterceptResult, error) {
		if ev != protocol.EventCompactionComplete {
			return protocol.InterceptResult{Decision: protocol.DecisionContinue}, nil
		}
		calls++
		var in dispatch.CompactionCompletePayload
		if err := json.Unmarshal(payload, &in); err != nil {
			return protocol.InterceptResult{}, err
		}
		if calls == 1 {
			return replaceWith(t, dispatch.CompactionCompletePayload{Summary: "CHAIN SUMMARY"}), nil
		}
		if in.Summary != "CHAIN SUMMARY" {
			t.Errorf("strategy phase summary = %q, want the chain's output", in.Summary)
		}
		return replaceWith(t, dispatch.CompactionCompletePayload{Summary: "OWNER SUMMARY"}), nil
	}}
	d := newExtSlotDispatcher(client, false, nil,
		[]extension.InterceptorPoint{extension.PointCompactionComplete},
		map[extension.Slot]string{extension.SlotCompaction: extTestPlugin})
	_, a := newCompactionAgent(t, d)
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	if calls != 2 {
		t.Fatalf("owner consulted %d times, want 2 (chain, then strategy)", calls)
	}
	sc := joinContents(visibleContext(a))
	if !strings.Contains(sc, "OWNER SUMMARY") || strings.Contains(sc, "CHAIN SUMMARY") {
		t.Fatalf("projection = %.200q, want the strategy ruling persisted", sc)
	}
}

func TestCompactionCompleteSlotOwnerFailureIsFatal(t *testing.T) {
	client := &fakeDispatchClient{interceptFn: func(ev protocol.InterceptEvent, _ json.RawMessage) (protocol.InterceptResult, error) {
		if ev == protocol.EventCompactionComplete {
			return protocol.InterceptResult{}, errors.New("sidecar timeout")
		}
		return protocol.InterceptResult{Decision: protocol.DecisionContinue}, nil
	}}
	d := newExtSlotDispatcher(client, false, nil, nil,
		map[extension.Slot]string{extension.SlotCompaction: extTestPlugin})
	_, a := newCompactionAgent(t, d)
	before := len(a.Session().Messages)
	err := a.CompactNow(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "extension fake failed at compaction.complete") {
		t.Fatalf("CompactNow err = %v, want the owner failure", err)
	}
	if len(a.Session().Messages) != before {
		t.Fatal("failed owner still rewrote the session")
	}
}

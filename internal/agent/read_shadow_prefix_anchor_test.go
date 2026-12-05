package agent

import (
	"context"
	"encoding/json"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/readcoord"
	"reasonix/internal/tool"
)

// pagedEnvelopeReader hands out one prepared envelope per delivered page, so a
// two-page continuation can be observed on one logical read.
type pagedEnvelopeReader struct{ pages []tool.ReadResultEnvelope }

func (r *pagedEnvelopeReader) Name() string                                             { return "read_file" }
func (r *pagedEnvelopeReader) Description() string                                      { return "paged fake reader" }
func (r *pagedEnvelopeReader) Schema() json.RawMessage                                  { return json.RawMessage(`{"type":"object"}`) }
func (r *pagedEnvelopeReader) ReadOnly() bool                                           { return true }
func (r *pagedEnvelopeReader) Execute(context.Context, json.RawMessage) (string, error) { return "", nil }
func (r *pagedEnvelopeReader) ReadEnvelope(context.Context, json.RawMessage, string) (tool.ReadResultEnvelope, bool) {
	if len(r.pages) == 0 {
		return tool.ReadResultEnvelope{}, false
	}
	env := r.pages[0]
	r.pages = r.pages[1:]
	return env, true
}

// TestReadShadowStillBlocksUnversionedSources pins the gate tl2046 kept: a
// needs-more page that cannot name its content version is still narrowed to
// needs_scope. The prefix anchor added versionable identities for oversized
// files; it did not soften the gate for reads that still cannot establish one.
func TestReadShadowStillBlocksUnversionedSources(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Add(envelopeReader{env: tool.ReadResultEnvelope{
		ProtocolVersion: tool.ReadResultProtocolVersion,
		Source:          tool.ReadResultSource{CanonicalPath: "/w/events.jsonl"},
		Intent:          tool.ReadIntentRange,
		RequestedRange:  &tool.ReadRange{Start: 0, End: 4000},
		DeliveredRanges: []tool.ReadRange{{Start: 0, End: 2000}},
		HasMore:         true,
	}})
	a := New(&userInputCaptureProvider{}, reg, NewSession("system"), Options{ContextWindow: 64_000}, event.Discard)
	a.reads.tasks = newReadTasks("test-session", 1)
	a.turn.readShadow = newReadShadowState(true)
	a.storeBatchToolResult(context.Background(),
		provider.ToolCall{ID: "c1", Name: "read_file", Arguments: `{"path":"events.jsonl","offset":0,"limit":2000}`},
		toolOutcome{output: "   1→x\n", readTaskID: "ir-1"},
	)
	snapshot := a.turn.readShadow.coord.Snapshot()
	if len(snapshot) != 1 {
		t.Fatalf("obligations = %+v, want one", snapshot)
	}
	if snapshot[0].State != readcoord.StateNeedsScope || snapshot[0].Stop == nil || snapshot[0].Stop.Code != "unversioned_source" {
		t.Fatalf("unversioned needs-more read must stay blocked as unversioned_source, got %+v", snapshot[0])
	}
}

// TestReadShadowLetsAnchoredOversizedReadsContinue pins the tl2046 unlock: a
// needs-more page carrying a prefix-anchor version is not narrowed, and its
// pages stitch into one contiguous coverage claim on that version.
func TestReadShadowLetsAnchoredOversizedReadsContinue(t *testing.T) {
	const path = "/w/events.jsonl"
	const identity = "prefix-sha256:5f1a:1048576"
	snapshot := tool.SourceSnapshot(tool.ReadSourceDisk, path, identity)
	reg := tool.NewRegistry()
	reg.Add(&pagedEnvelopeReader{pages: []tool.ReadResultEnvelope{
		{
			ProtocolVersion: tool.ReadResultProtocolVersion,
			Source:          tool.ReadResultSource{CanonicalPath: path, Kind: tool.ReadSourceDisk, Identity: identity, Snapshot: snapshot},
			Intent:          tool.ReadIntentRange,
			RequestedRange:  &tool.ReadRange{Start: 0, End: 4000},
			DeliveredRanges: []tool.ReadRange{{Start: 0, End: 2000}},
			HasMore:         true,
		},
		{
			ProtocolVersion: tool.ReadResultProtocolVersion,
			Source:          tool.ReadResultSource{CanonicalPath: path, Kind: tool.ReadSourceDisk, Identity: identity, Snapshot: snapshot},
			Intent:          tool.ReadIntentRange,
			RequestedRange:  &tool.ReadRange{Start: 2000, End: 4000},
			DeliveredRanges: []tool.ReadRange{{Start: 2000, End: 4000}},
			EOF:             true,
		},
	}})
	a := New(&userInputCaptureProvider{}, reg, NewSession("system"), Options{ContextWindow: 64_000}, event.Discard)
	a.reads.tasks = newReadTasks("test-session", 1)
	a.turn.readShadow = newReadShadowState(true)

	a.storeBatchToolResult(context.Background(),
		provider.ToolCall{ID: "c1", Name: "read_file", Arguments: `{"path":"events.jsonl","offset":0,"limit":2000}`},
		toolOutcome{output: "   1→x\n", readTaskID: "ir-1"},
	)
	first := a.turn.readShadow.coord.Snapshot()
	if len(first) != 1 {
		t.Fatalf("obligations after page 1 = %+v, want one", first)
	}
	if first[0].State != readcoord.StateNeedsMore {
		t.Fatalf("state after page 1 = %s, want needs_more", first[0].State)
	}
	if first[0].Stop != nil {
		t.Fatalf("an anchored needs-more page must not be blocked, got stop %+v", first[0].Stop)
	}

	a.storeBatchToolResult(context.Background(),
		provider.ToolCall{ID: "c2", Name: "read_file", Arguments: `{"path":"events.jsonl","offset":2000,"limit":2000}`},
		toolOutcome{output: "2001→y\n", readTaskID: "ir-1"},
	)
	second := a.turn.readShadow.coord.Snapshot()
	if len(second) != 1 {
		t.Fatalf("obligations after page 2 = %+v, want one", second)
	}
	if second[0].State != readcoord.StateSatisfied {
		t.Fatalf("state after page 2 = %s, want satisfied", second[0].State)
	}
	if len(second[0].Covered) != 1 || second[0].Covered[0] != (tool.ReadRange{Start: 0, End: 4000}) {
		t.Fatalf("covered = %+v, want one contiguous [0,4000) with no gap or overlap", second[0].Covered)
	}
}

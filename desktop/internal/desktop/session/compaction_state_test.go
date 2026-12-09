package session

// tl2126 Q2: the reconcile wire snapshot must carry the per-fragment states so
// a tab that missed the pass's opening rebuilds its 段进度悬浮卡 from the same
// live readout the CompactionProgress events carry. Before tl2126 the wire
// shape dropped Segments — the switch-back reconcile could build a pending
// card but never the segment popover.

import (
	"bytes"
	"encoding/json"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/event"
)

func TestTabCompactionStateFromCarriesSegments(t *testing.T) {
	st := agent.CompactionLiveState{
		Running: true, Trigger: "pressure", Pass: 2,
		Tokens: 21400, TokensPerSec: 33, Done: 3, Total: 8,
		Segments: []event.CompactionSegment{
			{Index: 1, Status: "done", Messages: 40, Tokens: 120000, OutputTokens: 3200},
			{Index: 2, Status: "running", Messages: 38, Tokens: 118000, OutputTokens: 1500},
			{Index: 3, Status: "pending"},
		},
	}
	wire := TabCompactionStateFrom(st)
	if !wire.Running || wire.Trigger != "pressure" || wire.Pass != 2 || wire.Done != 3 || wire.Total != 8 {
		t.Fatalf("scalar fields drifted: %+v", wire)
	}
	if len(wire.Segments) != 3 || wire.Segments[0].Status != "done" || wire.Segments[1].Status != "running" || wire.Segments[2].Status != "pending" {
		t.Fatalf("segments lost on the wire mapping: %+v", wire.Segments)
	}
	// Wire-safe by construction: counts/statuses only — round-trip the JSON the
	// frontend reads to prove the field name and shape contract.
	blob, err := json.Marshal(wire)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded struct {
		Running  bool   `json:"running"`
		Total    int    `json:"total"`
		Segments []struct {
			Index  int    `json:"index"`
			Status string `json:"status"`
		} `json:"segments"`
	}
	if err := json.Unmarshal(blob, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !decoded.Running || decoded.Total != 8 {
		t.Fatalf("json round-trip lost the scalar face: %+v", decoded)
	}
	if len(decoded.Segments) != 3 || decoded.Segments[0].Index != 1 || decoded.Segments[0].Status != "done" {
		t.Fatalf("json round-trip lost segments: %+v", decoded.Segments)
	}
}

func TestTabCompactionStateFromNilSegmentsOmitsField(t *testing.T) {
	wire := TabCompactionStateFrom(agent.CompactionLiveState{Running: true, Trigger: "manual", Pass: 1})
	blob, err := json.Marshal(wire)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if bytes.Contains(blob, []byte("segments")) {
		t.Fatalf("nil segments must omit the field (single-summary pass), got %s", blob)
	}
}

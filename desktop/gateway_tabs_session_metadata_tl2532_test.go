package main

import (
	"encoding/json"
	"testing"

	"reasonix/internal/control"
)

type tl2532MetadataController struct {
	control.SessionAPI
	approvalMode string
}

func (c tl2532MetadataController) RuntimeStatus() control.RuntimeStatus {
	return control.RuntimeStatus{}
}
func (c tl2532MetadataController) ToolApprovalMode() string { return c.approvalMode }

func TestTL2532GatewayTabsReturnsLiveSessionMetadata(t *testing.T) {
	isolateDesktopUserDirs(t)
	effort := "high"
	ctrl := control.New(control.Options{SessionDir: t.TempDir()})
	t.Cleanup(ctrl.Close)
	app := &App{tabs: map[string]*WorkspaceTab{
		"tab-meta": {
			ID: "tab-meta", Scope: "global", Effort: &effort,
			Ctrl: tl2532MetadataController{SessionAPI: ctrl, approvalMode: "auto"},
		},
	}}
	entry, ok := app.gatewayTabEntry("tab-meta")
	if !ok {
		t.Fatal("gateway tab entry missing")
	}
	if entry.Effort != "high" || entry.ApprovalMode != "auto" {
		t.Fatalf("gateway metadata = effort:%q approvalMode:%q, want high/auto", entry.Effort, entry.ApprovalMode)
	}
	wire, err := json.Marshal(entry)
	if err != nil {
		t.Fatalf("marshal gateway tab entry: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(wire, &fields); err != nil {
		t.Fatalf("decode gateway tab entry: %v", err)
	}
	if fields["effort"] != "high" || fields["approvalMode"] != "auto" {
		t.Fatalf("wire metadata = effort:%v approvalMode:%v, want high/auto", fields["effort"], fields["approvalMode"])
	}
}

package main

import (
	"context"
	"path/filepath"
	"testing"

	"reasonix/internal/control"
	"reasonix/internal/session"
)

func TestTL2532ApprovalPersistSessionMetadata(t *testing.T) {
	isolateDesktopUserDirs(t)
	root := t.TempDir()
	bridge, err := control.NewSessionV4Bridge(filepath.Join(root, "sessions-v4"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := bridge.CloseAll(context.Background()); err != nil {
			t.Error(err)
		}
	})
	ctrl := control.New(control.Options{
		SessionDir: root, SessionPath: filepath.Join(root, "approval.jsonl"), SessionV4: bridge,
	})
	t.Cleanup(ctrl.Close)
	if _, err := ctrl.BindFreshSessionV4(t.Context(), "approval"); err != nil {
		t.Fatal(err)
	}
	if got := ctrl.ToolApprovalMode(); got != control.ToolApprovalAsk {
		t.Fatalf("initial approval mode = %q, want ask", got)
	}
	ctrl.ApplyToolApprovalMode(control.ToolApprovalAuto)
	assertTL2577Metadata(t, ctrl, "", "", control.ToolApprovalAuto)
}

// The live query overlays in-memory settings. Use it only to locate the
// bound session, then read its durable commits and catalog independently.
func assertTL2577Metadata(t *testing.T, ctrl *control.Controller, wantModel, wantEffort, wantApproval string) {
	t.Helper()
	bridge := ctrl.SessionV4()
	ref, ok := bridge.RefForAgentPath(ctrl.SessionPath())
	if !ok {
		t.Fatal("no v4 binding for the switched session")
	}
	ctx := t.Context()
	page, err := bridge.Service().Query().List(ctx, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	var dir string
	for _, item := range page.Sessions {
		if item.SessionID == ref.SessionID {
			dir = item.Path
			break
		}
	}
	if dir == "" {
		t.Fatalf("no catalog entry for %q", ref.SessionID)
	}

	var metadataSeq uint64
	err = session.VisitCommits(ctx, dir, func(commit session.Commit) error {
		for i, event := range commit.Events {
			if event.Kind == "session/metadata" {
				metadataSeq = commit.FirstSequence + uint64(i)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if metadataSeq == 0 {
		t.Fatal("no durable session/metadata event after switch")
	}

	info, err := session.NewFilesystemPersistence(filepath.Dir(dir)).Stat(ctx, ref.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if info.MetadataStatus != session.MetadataReady || info.EventSequence < metadataSeq {
		t.Fatalf("catalog status %q at %d, want metadata at or after %d", info.MetadataStatus, info.EventSequence, metadataSeq)
	}
	if wantModel != "" && info.ModelRef != wantModel ||
		wantEffort != "" && info.Effort != wantEffort ||
		wantApproval != "" && info.ApprovalMode != wantApproval {
		t.Fatalf("durable metadata = model %q effort %q approval %q, want %q/%q/%q (empty = unchecked)",
			info.ModelRef, info.Effort, info.ApprovalMode, wantModel, wantEffort, wantApproval)
	}
}

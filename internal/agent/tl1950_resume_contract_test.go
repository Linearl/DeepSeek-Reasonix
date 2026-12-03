package agent

import (
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// TestTL1950RelaxedResumeContractMatrix covers Acceptance Criterion 2:
//   - Positive: model/effort changed, MCP/tool table changed, Interrupted with
//     persisted history, Failed (non-retryable) with persisted history.
//   - Dual rejection (break-is-red): cross-parent session, different workspace,
//     empty shell (zero non-system history messages on disk).
func TestTL1950RelaxedResumeContractMatrix(t *testing.T) {
	t.Run("accepts model and effort change and refreshes meta", func(t *testing.T) {
		store := NewSubagentStore(t.TempDir())
		spec := testSubagentSpec(t, "explore")
		spec.Model = "provider/model-v1"
		spec.Effort = "low"
		spec.Description = "original investigation"

		run, err := store.PrepareFresh(spec)
		if err != nil {
			t.Fatalf("PrepareFresh: %v", err)
		}
		run.Session.Add(provider.Message{Role: provider.RoleUser, Content: "inspect auth"})
		run.Session.Add(provider.Message{Role: provider.RoleAssistant, Content: "found jwt handler"})
		if err := store.SaveCompleted(run); err != nil {
			t.Fatalf("SaveCompleted: %v", err)
		}
		run.Release()

		next := spec
		next.Model = "provider/model-v2"
		next.Effort = "max"
		next.Description = "" // should preserve original description
		resumed, err := store.PrepareContinue(run.Ref, next)
		if err != nil {
			t.Fatalf("PrepareContinue after model/effort change: %v", err)
		}
		defer resumed.Release()
		if resumed.Meta.Model != "provider/model-v2" || resumed.Meta.Effort != "max" {
			t.Fatalf("refreshed model/effort = %q/%q, want provider/model-v2/max", resumed.Meta.Model, resumed.Meta.Effort)
		}
		if resumed.Meta.Description != "original investigation" {
			t.Fatalf("description = %q, want preserved original description", resumed.Meta.Description)
		}
		if resumed.Meta.Round != 2 {
			t.Fatalf("round = %d, want 2", resumed.Meta.Round)
		}
	})

	t.Run("accepts tool registry and MCP schema drift and refreshes tool scope", func(t *testing.T) {
		store := NewSubagentStore(t.TempDir())
		spec := testSubagentSpec(t, "explore")
		run, err := store.PrepareFresh(spec)
		if err != nil {
			t.Fatalf("PrepareFresh: %v", err)
		}
		run.Session.Add(provider.Message{Role: provider.RoleUser, Content: "scan files"})
		if err := store.SaveCompleted(run); err != nil {
			t.Fatalf("SaveCompleted: %v", err)
		}
		run.Release()

		reg2 := tool.NewRegistry()
		reg2.Add(fakeTool{name: "read_file", readOnly: true})
		reg2.Add(fakeTool{name: "mcp__github__search", readOnly: true})
		next := spec
		next.Registry = reg2
		resumed, err := store.PrepareContinue(run.Ref, next)
		if err != nil {
			t.Fatalf("PrepareContinue after tool/MCP drift: %v", err)
		}
		defer resumed.Release()
		if len(resumed.Meta.ToolScope) != 2 {
			t.Fatalf("refreshed ToolScope = %v, want 2 tools", resumed.Meta.ToolScope)
		}
	})

	t.Run("accepts Interrupted with persisted history", func(t *testing.T) {
		store := NewSubagentStore(t.TempDir())
		spec := testSubagentSpec(t, "explore")
		run, err := store.PrepareFresh(spec)
		if err != nil {
			t.Fatalf("PrepareFresh: %v", err)
		}
		run.Session.Add(provider.Message{Role: provider.RoleUser, Content: "long task"})
		if err := store.SaveOutcome(run, SubagentOutcome{Ref: run.Ref, Status: SubagentOutcomeCancelled, ErrorCode: "cancelled"}); err != nil {
			t.Fatalf("SaveOutcome cancelled: %v", err)
		}
		run.Release()

		meta, err := store.LoadMeta(run.Ref)
		if err != nil || meta.Status != SubagentInterrupted {
			t.Fatalf("meta = %+v/%v, want interrupted", meta, err)
		}
		resumed, err := store.PrepareContinue(run.Ref, spec)
		if err != nil {
			t.Fatalf("PrepareContinue interrupted with history: %v", err)
		}
		defer resumed.Release()
		if resumed.Meta.Status != SubagentRunning {
			t.Fatalf("status = %q, want running", resumed.Meta.Status)
		}
	})

	t.Run("accepts non-retryable Failed with persisted history", func(t *testing.T) {
		store := NewSubagentStore(t.TempDir())
		spec := testSubagentSpec(t, "explore")
		run, err := store.PrepareFresh(spec)
		if err != nil {
			t.Fatalf("PrepareFresh: %v", err)
		}
		run.Session.Add(provider.Message{Role: provider.RoleUser, Content: "step 1"})
		if err := store.SaveOutcome(run, SubagentOutcome{Ref: run.Ref, Status: SubagentOutcomeFailed, Retryable: false, ErrorCode: "provider_error"}); err != nil {
			t.Fatalf("SaveOutcome failed: %v", err)
		}
		run.Release()

		resumed, err := store.PrepareContinue(run.Ref, spec)
		if err != nil {
			t.Fatalf("PrepareContinue failed with history: %v", err)
		}
		defer resumed.Release()
	})

	t.Run("rejects cross-parent session", func(t *testing.T) {
		sessionDir := t.TempDir()
		store := NewSubagentStore(filepath.Join(sessionDir, "subagents"))
		spec := testSubagentSpec(t, "explore")
		spec.ParentSession = "parent-a"
		run, err := store.PrepareFresh(spec)
		if err != nil {
			t.Fatalf("PrepareFresh: %v", err)
		}
		run.Session.Add(provider.Message{Role: provider.RoleUser, Content: "secret work"})
		if err := store.SaveCompleted(run); err != nil {
			t.Fatalf("SaveCompleted: %v", err)
		}
		run.Release()

		saveTestBranchMeta(t, sessionDir, "parent-a", "")
		saveTestBranchMeta(t, sessionDir, "parent-b", "")
		other := spec
		other.ParentSession = "parent-b"
		if _, err := store.PrepareContinue(run.Ref, other); err == nil || !strings.Contains(err.Error(), "not in current parent session") {
			t.Fatalf("cross-parent PrepareContinue error = %v, want lineage rejection", err)
		}
	})

	t.Run("rejects different workspace root", func(t *testing.T) {
		store := NewSubagentStore(t.TempDir())
		spec := testSubagentSpec(t, "explore")
		run, err := store.PrepareFresh(spec)
		if err != nil {
			t.Fatalf("PrepareFresh: %v", err)
		}
		run.Session.Add(provider.Message{Role: provider.RoleUser, Content: "workspace work"})
		if err := store.SaveCompleted(run); err != nil {
			t.Fatalf("SaveCompleted: %v", err)
		}
		run.Release()

		otherWS := spec
		otherWS.WorkspaceRoot = filepath.Join(spec.WorkspaceRoot, "different-workspace")
		if _, err := store.PrepareContinue(run.Ref, otherWS); err == nil || !strings.Contains(err.Error(), "belongs to workspace") {
			t.Fatalf("workspace mismatch PrepareContinue error = %v, want workspace rejection", err)
		}
	})

	t.Run("rejects empty shell with zero non-system history messages", func(t *testing.T) {
		store := NewSubagentStore(t.TempDir())
		spec := testSubagentSpec(t, "explore")
		// Case A: transcript saved with only system prompt (0 user/assistant messages).
		run, err := store.PrepareFresh(spec)
		if err != nil {
			t.Fatalf("PrepareFresh: %v", err)
		}
		if err := store.SaveOutcome(run, SubagentOutcome{Ref: run.Ref, Status: SubagentOutcomeFailed, ErrorCode: "setup_failed"}); err != nil {
			t.Fatalf("SaveOutcome: %v", err)
		}
		run.Release()
		if _, err := store.PrepareContinue(run.Ref, spec); err == nil || !strings.Contains(err.Error(), "no persisted history") {
			t.Fatalf("empty shell (system-only) error = %v, want empty-history rejection", err)
		}

		// Case B: interrupted before transcript file was ever created.
		run2, err := store.PrepareFresh(spec)
		if err != nil {
			t.Fatalf("PrepareFresh 2: %v", err)
		}
		ref2 := run2.Ref
		run2.Release()
		if _, err := store.CleanupStaleRunning(); err != nil {
			t.Fatalf("CleanupStaleRunning: %v", err)
		}
		if _, err := store.PrepareContinue(ref2, spec); err == nil {
			t.Fatal("empty shell (missing transcript) accepted, want error")
		}
	})
}

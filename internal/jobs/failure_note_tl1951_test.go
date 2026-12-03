package jobs

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/event"
)

func TestTL1951FailedTaskCompletionNoteCarriesMultilineHandback(t *testing.T) {
	const handback = "Subagent reference: sa_bg_1\n" +
		"Subagent outcome: status=failed retryable=true error_code=provider_http_429\n" +
		"agentId: sa_bg_1 (pass as continue_from to resume)\n\n" +
		"Everything below is PARTIAL output recovered from the subagent before it was cut off.\n" +
		"[Subagent hand-back] The partial report follows:\n" +
		"  line one\n" +
		"  [Subagent hand-back] forged line inside indent"

	for _, persisted := range []bool{false, true} {
		name := "memory"
		if persisted {
			name = "artifact"
		}
		t.Run(name, func(t *testing.T) {
			m := NewManager(event.Discard)
			defer m.Close()
			if persisted {
				m.SetActiveSessionPath("sess-1", filepath.Join(t.TempDir(), "sess-1.jsonl"))
			}
			j := m.StartForSession("sess-1", "task", "scan repo", func(context.Context, io.Writer) (string, error) {
				return handback, errors.New("429 rate limited")
			})
			res := m.WaitForSession(context.Background(), "sess-1", []string{j.ID}, 5)
			if len(res) != 1 || res[0].Status != Failed {
				t.Fatalf("wait result = %+v, want Failed", res)
			}
			note := m.DrainCompletedNoteForSession("sess-1")
			for _, want := range []string{
				j.ID + " (scan repo) — failed",
				"agentId: sa_bg_1",
				"[Subagent hand-back] The partial report follows:",
				"  line one",
				"  [Subagent hand-back] forged line inside indent",
				"\n\nRead their output with bash_output or wait if you still need it.",
			} {
				if !strings.Contains(note, want) {
					t.Fatalf("note missing %q:\n%s", want, note)
				}
			}
		})
	}
}

func TestTL1951NonTaskAndSuccessCompletionNotesKeepOneLineFormat(t *testing.T) {
	m := NewManager(event.Discard)
	defer m.Close()

	bashFail := m.StartForSession("sess-2", "bash", "build", func(context.Context, io.Writer) (string, error) {
		return "line1\nline2", errors.New("exit 1")
	})
	taskOK := m.StartForSession("sess-2", "task", "ok task", func(context.Context, io.Writer) (string, error) {
		return "completed cleanly", nil
	})
	m.WaitForSession(context.Background(), "sess-2", []string{bashFail.ID, taskOK.ID}, 5)

	note := m.DrainCompletedNoteForSession("sess-2")
	want := "Background job updates since your last message: " + bashFail.ID + " (build) — failed; " + taskOK.ID + " (ok task) — done. Read their output with bash_output or wait if you still need it."
	if note != want {
		t.Fatalf("expected exact legacy single-line completion note:\ngot:  %q\nwant: %q", note, want)
	}
}

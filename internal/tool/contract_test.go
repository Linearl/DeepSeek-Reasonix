package tool_test

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"reasonix/internal/provider"
	"reasonix/internal/tool"
	_ "reasonix/internal/tool/builtin"
)

func TestBuiltinToolContractDocumentation(t *testing.T) {
	entries := tool.BuiltinContractEntries()
	if len(entries) == 0 {
		t.Fatal("no built-in tool contract entries")
	}
	for _, e := range entries {
		if strings.TrimSpace(e.Description) == "" {
			t.Errorf("%s has empty description", e.Name)
		}
		if !json.Valid(e.Schema) {
			t.Errorf("%s schema is invalid JSON: %s", e.Name, e.Schema)
		}
		if got := string(provider.CanonicalizeSchema(e.Schema)); got != string(e.Schema) {
			t.Errorf("%s schema is not canonical", e.Name)
		}
	}
	for _, file := range []string{"TOOL_CONTRACT.md", "TOOL_CONTRACT.zh-CN.md"} {
		t.Run(file, func(t *testing.T) {
			doc, err := os.ReadFile("../../docs/" + file)
			if err != nil {
				t.Fatal(err)
			}
			text := string(doc)
			if diff := builtinDocDiff(text, entries); len(diff) != 0 {
				t.Fatalf("compile-time tools (%d): %s", len(entries), strings.Join(diff, ", "))
			}
			entry := entries[0]
			prefix := fmt.Sprintf("| `%s` | %t |", entry.Name, entry.ReadOnly)
			_, rest, found := strings.Cut(text, prefix)
			if !found {
				t.Fatalf("missing test row %q", prefix)
			}
			row, _, _ := strings.Cut(rest, "\n")
			for mutation, replacement := range map[string]string{
				"missing":   "",
				"duplicate": prefix + row + "\n" + prefix + row,
				"retired":   prefix + row + "\n| `tool_recovery` | true | retired |",
				"flag":      fmt.Sprintf("| `%s` | %t |", entry.Name, !entry.ReadOnly) + row,
			} {
				t.Run(mutation, func(t *testing.T) {
					changed := strings.Replace(text, prefix+row, replacement, 1)
					if len(builtinDocDiff(changed, entries)) == 0 {
						t.Errorf("did not detect %s", mutation)
					}
				})
			}
		})
	}
}

func builtinDocDiff(text string, entries []tool.ContractEntry) []string {
	// Only the first table describes compile-time tools. Descriptions may contain escaped pipes.
	table, _, _ := strings.Cut(text, "\n## ")
	rows := make(map[string]string)
	var diff []string
	for line := range strings.SplitSeq(table, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") || strings.Contains(line, "| Read-only |") || strings.HasPrefix(line, "| ---") {
			continue
		}
		fields := strings.SplitN(line, "|", 4)
		if len(fields) != 4 || !strings.HasSuffix(line, "|") || strings.TrimSpace(strings.TrimSuffix(fields[3], "|")) == "" {
			diff = append(diff, "invalid row "+line)
			continue
		}
		name := strings.Trim(strings.TrimSpace(fields[1]), "`")
		if _, seen := rows[name]; seen {
			diff = append(diff, "duplicate "+name)
		}
		rows[name] = strings.TrimSpace(fields[2])
	}
	for _, e := range entries {
		if flag, ok := rows[e.Name]; !ok {
			diff = append(diff, "missing "+e.Name)
		} else if flag != fmt.Sprint(e.ReadOnly) {
			diff = append(diff, fmt.Sprintf("%s read-only=%q want %t", e.Name, flag, e.ReadOnly))
		}
		delete(rows, e.Name)
	}
	for name := range rows {
		diff = append(diff, "unexpected "+name)
	}
	return diff
}

// acceptsDefaultSnip lists built-in tools that deliberately take the
// ReadOnly-tiered default snip geometry instead of implementing
// tool.SnipHinter. A tool belongs here only if its output has no special shape
// a generic head/tail split would garble — typically tools whose results are
// short (todo_write, complete_step) or already structured small (edit results).
// Membership is an explicit decision, not a fallback: a new or renamed built-in
// that lands in neither this set nor SnipHinter fails TestEveryBuiltinDeclaresSnipStance,
// which is the guard against a context-maintenance strategy silently desyncing
// from the tool surface.
var acceptsDefaultSnip = map[string]bool{
	"claim_check":                    true, // short structured verdict JSON; generic head/tail split is fine
	"event_wait":                     true, // boot-registered (session_collab); short structured JSON verdict
	"generate_image":                 true, // tl2473: boot-registered; short receipt + path lines, images ride the structured channel
	"get_session_status":             true, // boot-registered (session_collab); short structured JSON status
	"read_collab_status":             true, // boot-registered (session_collab); short structured JSON events
	"screenshot":                     true, // PNG write confirmation path; generic head/tail split is fine
	"ui_interact":                    true, // action dispatch ack; generic head/tail split is fine
	"create_worktree":                true, // short structured JSON; generic head/tail split is fine
	"heartbeat_task_enable":          true, // short structured JSON; generic head/tail split is fine
	"heartbeat_task_list":            true, // short structured JSON; generic head/tail split is fine
	"heartbeat_task_upsert":          true, // short structured JSON; generic head/tail split is fine
	"inspect_worktree_merge":         true, // short structured JSON; generic head/tail split is fine
	"merge_worktree_back":            true, // short structured JSON; generic head/tail split is fine
	"open_isolated_worktree_project": true, // short structured JSON; generic head/tail split is fine
	"prepare_worktree_merge":         true, // short structured JSON; generic head/tail split is fine
	"submit_feedback":                true, // short structured JSON; generic head/tail split is fine
	"bash_output":                    true, // streamed job output; tailing handled by the job, not the snip pass
	"code_index":                     true,
	"complete_step":                  true,
	"compress":                       true,
	"delete_range":                   true,
	"delete_symbol":                  true,
	"edit_file":                      true,
	"extend_research_budget":         true, // one-line confirmation; generic head/tail split is fine
	"kill_shell":                     true,
	"move_file":                      true,
	"multi_edit":                     true,
	"notebook_edit":                  true,
	"set_quick_commands":             true, // short structured JSON (list view / one-line ack); generic head/tail split is fine
	"todo_read":                      true, // small JSON list; generic head/tail split is fine
	"todo_write":                     true,
	// 任务 934: workflow_* results are short structured JSON receipts and
	// status lists; a generic head/tail split never garbles them.
	"workflow_define": true,
	"workflow_get":    true,
	"workflow_list":   true,
	"workflow_run":    true,
	"workflow_status": true,
	"view_image":      true, // visual summary, not a text body a head/tail split would help
	"create_goal":     true, // tl1472: short host-bookkeeping receipt; generic head/tail split is fine
	"update_goal":     true,
	"wait":            true,
	"write_file":      true,
}

func TestEveryBuiltinDeclaresSnipStance(t *testing.T) {
	for _, b := range tool.Builtins() {
		name := b.Name()
		_, hints := b.(tool.SnipHinter)
		switch {
		case hints && acceptsDefaultSnip[name]:
			t.Errorf("%s both implements SnipHinter and is listed in acceptsDefaultSnip; remove it from the list", name)
		case !hints && !acceptsDefaultSnip[name]:
			t.Errorf("built-in %q declares no snip stance: implement tool.SnipHinter for a tailored geometry, or add it to acceptsDefaultSnip if the ReadOnly-tiered default is right (this guards against a renamed/new tool silently taking a generic default)", name)
		}
	}
}

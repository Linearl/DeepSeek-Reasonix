package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"reasonix/internal/provider"
	"reasonix/internal/sandbox"
	"reasonix/internal/tool"
	"reasonix/internal/tool/builtin"
)

func TestTL2456ChildBashRequest(t *testing.T) {
	for _, shell := range []sandbox.Shell{
		{Kind: sandbox.ShellBash, Path: "bash"},
		{Kind: sandbox.ShellPowerShell, Path: "powershell"},
		{Kind: sandbox.ShellPowerShell, Path: "pwsh"},
	} {
		for _, role := range []string{"writer", "read-only"} {
			t.Run(shell.Path+"/"+role, func(t *testing.T) {
				parent := tool.NewRegistry()
				parent.Add(builtin.ConfineBash(sandbox.Spec{Shell: shell}, builtin.SessionDataGuard{}))
				for _, name := range []string{"read_file", "write_file", "wait", "bash_output", "kill_shell"} {
					parent.Add(fakeTool{name: name, readOnly: name != "write_file"})
				}
				sub := &mockProvider{name: "sub", chunks: []provider.Chunk{
					{Type: provider.ChunkText, Text: "done"}, {Type: provider.ChunkDone},
				}}
				task := newTestTaskTool(t, sub, parent, DefaultTaskSystemPrompt, "", "", nil)
				var entry tool.Tool = task
				if role == "read-only" {
					entry = NewReadOnlyTaskTool(task)
				}
				if _, err := entry.Execute(testTaskContext(), []byte(`{"prompt":"inspect callers"}`)); err != nil {
					t.Fatal(err)
				}
				names := toolSchemaNames(sub.lastReq.Tools)
				t.Logf("request: %v", names)
				if !contains(names, "bash") || !contains(names, "read_file") || contains(names, "write_file") != (role == "writer") {
					t.Fatalf("unexpected role tools: %v", names)
				}
				for _, name := range []string{"wait", "bash_output", "kill_shell"} {
					if contains(names, name) {
						t.Errorf("child received %s", name)
					}
				}
				for _, s := range sub.lastReq.Tools {
					if s.Name != "bash" {
						continue
					}
					params := tool.SchemaParams(s.Parameters)
					if len(params) != 1 || params[0].Name != "command" || !params[0].Required {
						t.Fatalf("child bash parameters: %s", s.Parameters)
					}
					for _, p := range tool.SchemaParams(mustGet(t, parent, "bash").Schema()) {
						if p.Name != "command" && strings.Contains(s.Description, p.Name) {
							t.Errorf("child bash suggests undeclared %s", p.Name)
						}
					}
					for _, want := range []string{"foreground", "command", "parent agent"} {
						if !strings.Contains(s.Description, want) {
							t.Errorf("child bash missing %q", want)
						}
					}
					if role == "read-only" && !strings.Contains(s.Description, "permission-classified read-only") {
						t.Error("read-only command policy missing")
					}
					if shell.Kind == sandbox.ShellPowerShell && !strings.Contains(s.Description, "PowerShell") {
						t.Error("host shell guidance missing")
					}
				}
			})
		}
	}
}

func TestTL2456MultiEditOffer(t *testing.T) {
	reg := tool.NewRegistry()
	for _, b := range tool.Builtins() {
		if b.Name() == "multi_edit" || b.Name() == "edit_file" {
			reg.Add(b)
		}
	}
	for _, visible := range [][]string{{"edit_file"}, {"edit_file", "multi_edit"}} {
		reg.SetProviderVisibleTools(visible)
		offer, ok := tl1728OfferOf(tl1728RunList(t, reg), "tool:multi_edit")
		if !ok || !strings.Contains(offer, "use_capability") || !strings.Contains(offer, "experimental_multi_edit_injection") ||
			strings.Contains(offer, "Registered and offered only") {
			t.Errorf("visible=%v: expected separate registration and injection guidance, got %q", visible, offer)
		}
	}
}

func TestTL2456MailboxInspect(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		reg := tool.NewRegistry()
		reg.Add(NewMailboxTool(SessionCollabConfig{}, enabled))
		if enabled {
			reg.Add(NewDrainInboxAliasTool(SessionCollabConfig{}, true))
		}
		proxy := newTL1719ListFrontend(t, reg)
		out, err := proxy.Execute(t.Context(), json.RawMessage(`{"action":"inspect","capability_id":"tool:mailbox"}`))
		if err != nil {
			t.Fatal(err)
		}
		var payload struct {
			Description string
			Parameters  []tool.SchemaParam
		}
		if err := json.Unmarshal([]byte(out), &payload); err != nil {
			t.Fatal(err)
		}
		var action string
		for _, p := range payload.Parameters {
			if p.Name == "action" {
				action = p.Description
			}
		}
		for _, text := range []string{payload.Description, action} {
			if !strings.Contains(text, "peek") || !strings.Contains(text, "query") || !strings.Contains(text, "batch_dispose") {
				t.Errorf("missing mailbox actions in inspect: %q", text)
			}
			if enabled {
				if !strings.Contains(text, "settle") || strings.Contains(text, "drain unavailable") {
					t.Errorf("drain should be available: %q", text)
				}
			} else if !strings.Contains(text, "drain unavailable") || !strings.Contains(text, "experimental_collab_background_delivery") || strings.Contains(text, "drain_inbox") {
				t.Errorf("disabled drain must explain the gate and omit the unregistered alias: %q", text)
			}
		}
	}
}

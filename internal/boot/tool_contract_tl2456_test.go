package boot

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/agent/testutil"
	"reasonix/internal/event"
	"reasonix/internal/tool"
)

func TestTL2456BootContracts(t *testing.T) {
	docs := make(map[string]string)
	for _, file := range []string{"TOOL_CONTRACT.md", "TOOL_CONTRACT.zh-CN.md"} {
		data, err := os.ReadFile("../../docs/" + file)
		if err != nil {
			t.Fatal(err)
		}
		docs[file] = strings.ReplaceAll(string(data), "\r\n", "\n")
	}
	base := captureContractRequest(t, "base", "", "", docs)
	for _, tc := range []struct {
		name, mode, settings string
	}{
		{"economy", "economy", ""},
		{"host", "", `
session_collab_allow_create = true
session_collab_allow_delete = true
`},
		{"extended", "", `
session_collab_allow_create = true
session_collab_allow_delete = true
session_collab_allow_read_tail = true
experimental_collab_background_delivery = true
experimental_multi_edit_injection = true
experimental_session_control = true
experimental_ui_driver = true
experimental_curate_context = true
experimental_model_ranges_compact = true
experimental_recall_tool = true
experimental_decision_patterns = true
[desktop]
experimental_autonomous_update = true
experimental_image_gen = true
experimental_tts = true
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registered := captureContractRequest(t, tc.name, tc.mode, tc.settings, docs)
			for name, e := range base {
				if got, ok := registered[name]; !ok || got.ReadOnly != e.ReadOnly {
					t.Errorf("base registration or read-only flag changed: %s", name)
				}
			}
			var delta []string
			for name, e := range registered {
				if _, ok := base[name]; !ok {
					delta = append(delta, fmt.Sprintf("| %s | `%s` | %t |", tc.name, name, e.ReadOnly))
				}
			}
			slices.Sort(delta)
			t.Logf("additional registrations: %v", delta)
			for file, text := range docs {
				var rows []string
				for line := range strings.SplitSeq(text, "\n") {
					if strings.HasPrefix(line, "| "+tc.name+" | ") {
						parts := strings.SplitN(line, "|", 5)
						if len(parts) != 5 || strings.Trim(parts[4], " |\r") == "" {
							t.Fatalf("%s: invalid row %s", file, line)
						}
						rows = append(rows, strings.Join(parts[:4], "|")+"|")
					}
				}
				slices.Sort(rows)
				if !slices.Equal(rows, delta) {
					t.Errorf("%s: conditional rows %v, want %v", file, rows, delta)
				}
			}
		})
	}
}

func captureContractRequest(t *testing.T, fixture, mode, settings string, docs map[string]string) map[string]tool.ContractEntry {
	t.Helper()
	host, extended := fixture == "host", fixture == "extended"
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"
[agent]
system_prompt = "BASE"
`+settings+`
[[providers]]
name = "test-model"
kind = "boot-token-profile-test"
model = "x"
`)
	registerBootTokenProfileTestProvider()
	prov := testutil.NewMock("contract", testutil.Turn{Text: "done"})
	setBootTokenProfileTestProvider(t, prov)
	opts := Options{Sink: event.Discard, TokenMode: mode}
	if host {
		opts.OnRenameSession = func(string, string, string) (agent.RenameSessionResult, error) {
			return agent.RenameSessionResult{}, nil
		}
		opts.OnMoveTopicToGroup = func(string, string, string, string, string, string) (agent.MoveTopicToGroupResult, error) {
			return agent.MoveTopicToGroupResult{}, nil
		}
		opts.OnManageSessions = func(string, json.RawMessage) (json.RawMessage, error) { return nil, nil }
		opts.OnCreateCollabSession = func(agent.CreateCollabSessionRequest) (agent.CreateCollabSessionResult, error) {
			return agent.CreateCollabSessionResult{}, nil
		}
		opts.OnDeleteSession = func(string, string, bool) (agent.DeleteSessionImpact, agent.DeleteSessionResult, error) {
			return agent.DeleteSessionImpact{}, agent.DeleteSessionResult{}, nil
		}
		opts.OnTrashList = func() ([]agent.TrashEntry, error) { return nil, nil }
		opts.OnTrashRestore = func(string) error { return nil }
	}
	resetCollabDrainGateForTest()
	t.Cleanup(resetCollabDrainGateForTest)
	ctrl, err := Build(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	defer ctrl.Close()
	if err := ctrl.Run(t.Context(), "capture contract"); err != nil {
		t.Fatal(err)
	}
	reqs := mainConversationRequests(prov.Requests())
	if len(reqs) != 1 {
		t.Fatalf("got %d requests, want 1", len(reqs))
	}
	all := ctrl.AllToolContractEntries()
	registered := make(map[string]tool.ContractEntry)
	known := tool.KnownToolNames()
	for _, e := range all {
		registered[e.Name] = e
		if !slices.Contains(known, e.Name) {
			t.Errorf("missing diagnostic identity: %s", e.Name)
		}
		if _, retired := tool.RetiredTools[e.Name]; retired {
			t.Errorf("retired tool registered: %s", e.Name)
		}
	}
	names := toolSchemaNames(reqs[0].Tools)
	t.Logf("%s: registered=%d first=%d %v", fixture, len(all), len(names), names)
	want := unifiedBootToolNames()
	if extended {
		want = append(want, "multi_edit", "restart_update")
		slices.Sort(want)
	}
	if !slices.Equal(names, want) {
		t.Errorf("request tools: %v, want %v", names, want)
	}
	for _, s := range reqs[0].Tools {
		e, ok := registered[s.Name]
		if !ok || e.Description != strings.TrimSpace(s.Description) || string(e.Schema) != string(s.Parameters) {
			t.Errorf("request disagrees with registry for %s", s.Name)
		}
	}
	checkContractGuidance(t, registered, host, extended)
	for file, text := range docs {
		if !extended && !strings.Contains(text, "\n`"+strings.Join(names, "`, `")+"`\n") {
			t.Errorf("%s: first-request list differs from %s", file, fixture)
		}
		if fixture == "base" {
			for name := range registered {
				if !strings.Contains(text, "`"+name+"`") {
					t.Errorf("%s: missing base tool %s", file, name)
				}
			}
		}
		for _, selector := range []string{
			"use_capability.action", "agent.action", "history.operation", "docs.operation", "memory.operation",
			"mailbox.action", "mailbox.mode", "rename.action", "session_hub.mode",
		} {
			name, field, _ := strings.Cut(selector, ".")
			values := contractEnum(t, registered[name], field)
			row := "| `" + selector + "` | `" + strings.Join(values, "`, `") + "` |"
			if strings.Count(text, row) != 1 {
				t.Errorf("%s: want one selector row %s", file, row)
			}
		}
	}
	return registered
}

func checkContractGuidance(t *testing.T, registered map[string]tool.ContractEntry, host, extended bool) {
	t.Helper()
	for name, want := range map[string]bool{
		"multi_edit": true, "drain_inbox": extended, "restart_update": extended,
		"rename_session": host, "rename_topic": host, "create_collab_session": host,
		"delete_session": host, "read_session_tail": extended,
	} {
		if _, ok := registered[name]; ok != want {
			t.Errorf("%s registered=%t want %t", name, ok, want)
		}
	}
	if CollabDrainInboxGate() != extended {
		t.Error("pump and tool registration disagree")
	}
	if strings.Contains(registered["mailbox"].Description, "drain unavailable") == extended {
		t.Error("mailbox drain guidance disagrees with boot gate")
	}
	if strings.Contains(registered["rename"].Description, "session and topic unavailable") == host {
		t.Error("rename guidance disagrees with host callback")
	}
	for _, name := range []string{"rename_session", "manage_sessions"} {
		if !host && strings.Contains(registered["session_hub"].Description, name) {
			t.Errorf("session_hub suggests unregistered %s", name)
		}
	}
	if desc := registered["session_hub"].Description; strings.Contains(desc, "读尾巴") != extended || strings.Contains(desc, "建会话") != host {
		t.Error("session_hub suggests unavailable actions or omits enabled ones")
	}
	for _, name := range []string{"additional_write_dirs", "justification"} {
		if !strings.Contains(string(registered["bash"].Schema), name) {
			t.Errorf("main bash missing %s", name)
		}
	}
	actions := contractEnum(t, registered["session_hub"], "action")
	if slices.Contains(actions, "tail") != extended || slices.Contains(actions, "create") != host {
		t.Errorf("session_hub actions disagree with registration: %v", actions)
	}
}

func contractEnum(t *testing.T, e tool.ContractEntry, field string) []string {
	t.Helper()
	for _, p := range tool.SchemaParams(e.Schema) {
		if p.Name == field && len(p.Enum) > 0 {
			var values []string
			for _, value := range p.Enum {
				values = append(values, fmt.Sprint(value))
			}
			return values
		}
	}
	t.Fatalf("missing enum %s.%s", e.Name, field)
	return nil
}

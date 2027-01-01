package boot

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/agent/testutil"
	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/skill"
	"reasonix/internal/stats"
)

func TestSkillUsageBootPaths(t *testing.T) {
	for _, plan := range []bool{false, true} {
		name := "slash-command"
		if plan {
			name = "plan"
		}
		t.Run(name, func(t *testing.T) {
			home := isolateConfigHome(t)
			t.Cleanup(func() {
				if err := stats.CloseUsageCatalogs(context.Background()); err != nil {
					t.Fatal(err)
				}
			})
			t.Setenv("REASONIX_HOME", home)
			t.Setenv("REASONIX_STATE_HOME", home)
			dir := robustTempDir(t)
			t.Chdir(dir)
			registerBootTokenProfileTestProvider()
			turns := []testutil.Turn{
				{ToolCalls: []provider.ToolCall{{ID: "list", Name: "slash_command", Arguments: `{"command":"list"}`}}},
				{ToolCalls: []provider.ToolCall{{ID: "inline", Name: "slash_command", Arguments: `{"command":"syn-guide"}`}}},
			}
			want, runner := "slash_command", "run_skill"
			if plan {
				turns = []testutil.Turn{
					{ToolCalls: []provider.ToolCall{{ID: "plan", Name: "read_only_skill", Arguments: `{"name":"syn-guide"}`}}},
				}
				want, runner = "read_only_skill", "read_only_skill"
			}
			turns = append(turns, testutil.Turn{ToolCalls: []provider.ToolCall{
				{ID: "child", Name: runner, Arguments: `{"name":"syn-agent","arguments":"check fixture"}`},
			}}, testutil.Turn{Text: "child done"}, testutil.Turn{Text: "done"})
			prov := testutil.NewMock("skill-usage", turns...)
			setBootTokenProfileTestProvider(t, prov)
			writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"
[agent]
system_prompt = "BASE"
completion_validation = "off"
[[providers]]
name = "test-model"
kind = "boot-token-profile-test"
model = "x"
`)
			writeFile(t, dir, ".reasonix/skills/syn-guide.md", "---\ndescription: inline\n---\nfixture body")
			writeFile(t, dir, ".reasonix/skills/syn-agent.md", "---\ndescription: child\nrunAs: subagent\nread-only: true\nallowed-tools: read_file\n---\nfixture child")
			ctrl, err := Build(context.Background(), Options{Sink: event.Discard, WorkspaceRoot: dir, StatsSource: "desktop", SessionDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			defer ctrl.Close()
			ctrl.SetSessionPath(agent.NewSessionPath(ctrl.SessionDir(), ctrl.Label()))
			if plan {
				ctrl.SetPlanMode(true)
			}
			before, err := skill.ReadUsage(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range before.Items {
				if len(row.Calls) != 0 {
					t.Fatal("catalog counted at startup")
				}
			}
			if err = ctrl.Run(context.Background(), "use the guide"); err != nil {
				t.Fatal(err)
			}
			original := func(path string) []byte {
				t.Helper()
				b, err := os.ReadFile(filepath.Join(dir, path))
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			cfg, body := original("reasonix.toml"), original(".reasonix/skills/syn-guide.md")
			r, err := skill.ReadUsage(dir)
			if err != nil {
				t.Fatal(err)
			}
			if r.Started == 0 || r.Since == 0 || r.Last == 0 || len(r.Items) == 0 || config.StatsDir() != filepath.Join(home, "stats") {
				t.Fatal("missing coverage or isolated stats")
			}
			calls := map[string][]skill.UsageRecord{}
			for _, row := range r.Items {
				if len(row.Calls) > 0 {
					calls[row.Name] = append(calls[row.Name], row.Calls...)
				}
			}
			inline, child := calls["syn-guide"], calls["syn-agent"]
			if len(calls) != 2 || len(inline) != 1 || inline[0].Result != "loaded" || inline[0].Entry != want || inline[0].Trigger != "auto" {
				t.Fatalf("%s calls %+v", name, calls)
			}
			if len(child) != 1 || child[0].Result != "success" || child[0].Entry != runner || child[0].Form != "subagent" || child[0].Trigger != "auto" {
				t.Fatalf("%s runner %+v", name, child)
			}
			if !bytes.Equal(cfg, original("reasonix.toml")) || !bytes.Equal(body, original(".reasonix/skills/syn-guide.md")) {
				t.Fatal("report modified inputs")
			}
		})
	}
}

package control

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/skill"
	"reasonix/internal/tool"
)

func TestSkillUsageReloadCommands(t *testing.T) {
	home, dir, root := t.TempDir(), t.TempDir(), t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "REASONIX_HOME", "REASONIX_STATE_HOME", "AppData", "XDG_CONFIG_HOME"} {
		t.Setenv(key, home)
	}
	writeControlSkill(t, root, ".reasonix/skills/syn-guide.md", "---\ndescription: inline\n---\nbody")
	writeCmdFile(t, filepath.Join(root, ".reasonix", "commands"), "other", "test", "test")
	s := skill.New(skill.Options{HomeDir: home, ProjectRoot: root, DisableBuiltins: true})
	s.ConfigureUsage(dir, "desktop")
	reg := tool.NewRegistry()
	c := New(Options{Sink: event.Discard, WorkspaceRoot: root, Registry: reg, SkillStore: s})
	ctx := context.Background()
	if err := c.ReloadCommands(ctx); err != nil {
		t.Fatal(err)
	}
	slash, ok := reg.Get("slash_command")
	if !ok {
		t.Fatal("slash tool missing")
	}
	for _, arg := range []string{`{"command":"list"}`, `{"command":"other"}`, `{"command":"syn-guide"}`} {
		if _, err := slash.Execute(ctx, []byte(arg)); err != nil {
			t.Fatal(err)
		}
	}
	r, err := s.UsageHistory(dir, nil)
	if err != nil || len(r.Items) != 1 || len(r.Items[0].Calls) != 1 {
		t.Fatalf("hot reload %+v %v", r, err)
	}
	if call := r.Items[0].Calls[0]; call.Entry != "slash_command" || call.Trigger != "auto" || call.Result != "loaded" {
		t.Fatalf("hot reload call %+v", call)
	}
}

func TestSkillUsageControllerAdmissions(t *testing.T) {
	for _, tc := range []struct{ name, entry, result string }{
		{"typed", "slash", "loaded"}, {"composer", "composer", "loaded"},
		{"plan", "slash", "success"}, {"structured", "slash", "success"},
		{"runner-error", "slash", "failure"}, {"unavailable", "slash", "failure"},
		{"headless", "subagent", "success"}, {"read-only", "subagent", "cancelled"},
		{"acp", "acp", "loaded"}, {"preview", "", ""}, {"rejected", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, dir, root := t.TempDir(), t.TempDir(), t.TempDir()
			t.Setenv("REASONIX_HOME", home)
			t.Setenv("REASONIX_STATE_HOME", home)
			writeControlSkill(t, root, ".reasonix/skills/syn-guide.md", "---\ndescription: inline\n---\nbody")
			writeControlSkill(t, root, ".reasonix/skills/syn-alpha.md", "---\ndescription: sub\nrunAs: subagent\n---\nagent")
			s := skill.New(skill.Options{HomeDir: home, ProjectRoot: root, DisableBuiltins: true})
			s.ConfigureUsage(dir, "desktop")
			c := historyBackedController(t, nil)
			c.skills.store = s
			if tc.name != "unavailable" {
				c.skillRunner = func(_ context.Context, sk skill.Skill, _ string, opts skill.SubagentRunOptions) (string, error) {
					if !opts.HostInitiated || sk.Name != "syn-alpha" {
						return "", errors.New("wrong origin")
					}
					if tc.name == "runner-error" {
						return "", errors.New("fixture")
					}
					return "ok", nil
				}
			}
			c.readOnlySkillRunner = func(context.Context, skill.Skill, string, skill.SubagentRunOptions) (string, error) {
				return "", context.Canceled
			}
			if _, ok := c.RunSkill("/syn-guide"); !ok {
				t.Fatal("preview failed")
			}
			switch tc.name {
			case "typed":
				c.Submit("/syn-guide example")
			case "composer":
				c.SubmitInvocationDisplay("text", "text", []InvocationRequest{{Name: "syn-guide", Kind: "skill"}})
			case "structured":
				c.SubmitInvocationDisplay("text", "text", []InvocationRequest{{Name: "syn-alpha", Kind: "subagent"}})
			case "rejected":
				c.SubmitInvocationDisplay("", "", []InvocationRequest{{Name: "syn-guide", Kind: "skill"}, {Name: "syn-alpha", Kind: "subagent"}})
			case "plan", "runner-error", "unavailable":
				if tc.name == "plan" {
					c.SetPlanMode(true)
				}
				c.Submit("/syn-alpha task")
			case "headless", "read-only":
				_, err := c.RunSubagentProfile(context.Background(), "syn-alpha", "task", tc.name == "read-only")
				if (err != nil) != (tc.name == "read-only") {
					t.Fatalf("headless result: %v", err)
				}
			case "acp", "preview":
				_, loaded, ok := c.PrepareSlashSkill("/syn-guide")
				if !ok {
					t.Fatal("prepare failed")
				}
				if tc.name == "acp" {
					loaded()
				}
			}
			waitIdle(t, c)
			r, err := s.UsageHistory(dir, nil)
			if err != nil {
				t.Fatal(err)
			}
			var calls []skill.UsageRecord
			for _, item := range r.Items {
				calls = append(calls, item.Calls...)
			}
			if tc.entry == "" {
				if len(calls) != 0 {
					t.Fatalf("preview counted: %+v", calls)
				}
				return
			}
			if len(calls) != 1 || calls[0].Trigger != "explicit" || calls[0].Entry != tc.entry || calls[0].Result != tc.result {
				t.Fatalf("actual calls %+v", calls)
			}
		})
	}
}

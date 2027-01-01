package skill

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"

	"reasonix/internal/tool"
)

func TestSkillUsageDedicatedTools(t *testing.T) {
	s, _, _ := usageFixture(t)
	s.disableBuiltins = false
	want := map[string]string{tool.HostExplore: "explore", tool.HostResearch: "research", tool.HostReview: "review", tool.HostSecurityReview: "security-review"}
	runner := func(_ context.Context, sk Skill, _ string, _ SubagentRunOptions) (string, error) {
		if sk.Name == "research" {
			return "", errors.New("fixture failure")
		}
		return "done", nil
	}
	tools := BuiltinSubagentTools(s, runner)
	if len(tools) != len(want) {
		t.Fatalf("got %d wrappers", len(tools))
	}
	for _, entry := range tools {
		if _, err := entry.Execute(context.Background(), []byte(`{"task":""}`)); err == nil {
			t.Fatal("empty task accepted")
		}
		_, err := entry.Execute(context.Background(), []byte(`{"task":"fixture"}`))
		if (err != nil) != (entry.Name() == tool.HostResearch) {
			t.Fatalf("wrapper %s: %v", entry.Name(), err)
		}
	}
	rows := usageRows(t, s)
	for entry, name := range want {
		row := rows[name]
		result := "success"
		if name == "research" {
			result = "failure"
		}
		if row.Scope != "builtin" || row.Available || len(row.Calls) != 1 || row.Calls[0].Entry != entry || row.Calls[0].Result != result || row.Calls[0].Trigger != "auto" {
			t.Fatalf("wrapper %s: %+v", entry, row)
		}
	}
}

func TestSkillUsageLibraryAndNested(t *testing.T) {
	s, _, _ := usageFixture(t)
	writeSkill(t, s.projectRoot, ".reasonix/skills/skill-library.md", "---\ndescription: test\n---\nmentions syn-rare-helper")
	writeSkill(t, s.projectRoot, ".reasonix/skills/syn-rare-helper.md", "---\ndescription: child\n---\nhelp")
	writeSkill(t, s.projectRoot, ".reasonix/skills/syn-parent.md", "---\ndescription: parent\nrunAs: subagent\n---\nparent")
	ctx := context.Background()
	read := NewReadSkillTool(s)
	if _, err := read.Execute(ctx, []byte(`{"name":"skill-library"}`)); err != nil {
		t.Fatal(err)
	}
	rows := usageRows(t, s)
	if len(rows["syn-rare-helper"].Calls) != 0 || len(rows["skill-library"].Calls) != 1 {
		t.Fatal("library candidate counted")
	}
	runner := func(sub context.Context, _ Skill, _ string, _ SubagentRunOptions) (string, error) {
		return read.Execute(sub, json.RawMessage(`{"name":"syn-rare-helper"}`))
	}
	if _, err := NewReadOnlySkillTool(s, runner).Execute(ctx, []byte(`{"name":"syn-parent","arguments":"task"}`)); err != nil {
		t.Fatal(err)
	}
	rows = usageRows(t, s)
	parent, child := rows["syn-parent"].Calls, rows["syn-rare-helper"].Calls
	if len(parent) != 1 || len(child) != 1 || child[0].Parent != parent[0].ID || child[0].Result != "loaded" || child[0].Entry != "read_skill" {
		t.Fatalf("nested evidence %+v", rows)
	}
}

func TestSkillUsageOriginalFiles(t *testing.T) {
	s, j, _ := usageFixture(t)
	const contents = "---\ndescription: test\nrunAs: subagent\n---\nsecret body"
	project := writeSkill(t, s.projectRoot, ".reasonix/skills/deploy/SKILL.md", contents)
	global := writeSkill(t, s.reasonixHomeDir, "skills/deploy/SKILL.md", contents)
	skills := s.discoveredSkills()
	if len(skills) != 2 {
		t.Fatalf("discovered %d", len(skills))
	}
	for _, sk := range skills {
		_, c := s.UsageOrigin(sk).Begin(context.Background(), "run_skill", false, true)
		if sk.Scope == ScopeGlobal {
			c.Finish(errors.New("fixture"))
			continue
		}
		c.Finish(nil)
		_, next := s.UsageOrigin(sk).Begin(context.Background(), "run_skill", false, true)
		next.Finish(nil)
	}
	for pass := range 2 {
		report, err := j.report(s.discoveredSkills(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Items) != 2 {
			t.Fatalf("same names merged: %+v", report.Items)
		}
		for _, row := range report.Items {
			switch row.Path {
			case project:
				if row.Available != (pass == 0) || row.Visible != (pass == 0) || len(row.Calls) != 2 || row.Calls[0].Result != "success" {
					t.Fatalf("project %+v", row)
				}
			case global:
				if !row.Available || !row.Visible || len(row.Calls) != 1 || row.Calls[0].Result != "failure" {
					t.Fatalf("global %+v", row)
				}
			default:
				t.Fatal("unexpected path")
			}
		}
		if pass == 0 {
			b, err := os.ReadFile(project)
			if err != nil || string(b) != contents {
				t.Fatal("original changed")
			}
			if err = os.Remove(project); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestSkillUsageConcurrentAndPolicy(t *testing.T) {
	s, j, _ := usageFixture(t)
	writeSkill(t, s.projectRoot, ".reasonix/skills/gated.md", "---\ndescription: test\nrequires: unavailable\n---\nhelp")
	s.ConfigureInvocationPolicy("", func(names []string) []string { return names })
	read := NewReadSkillTool(s)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := read.Execute(context.Background(), []byte(`{"name":"gated"}`)); !errors.Is(err, ErrInvocationUnavailable) {
				t.Error("gate bypassed")
			}
		})
	}
	wg.Wait()
	rows := usageRows(t, s)
	if len(rows["gated"].Calls) != 8 {
		t.Fatalf("concurrency lost calls: %+v", rows)
	}
	for _, call := range rows["gated"].Calls {
		if call.Result != "failure" {
			t.Fatalf("gate result %s", call.Result)
		}
	}
	_, missing := s.UsageOrigin(Skill{Name: "unresolved"}).Begin(context.Background(), "read_skill", false, false)
	missing.Finish(nil)
	r, err := j.report(nil, nil)
	if err != nil || r.Unattributed != 1 || len(r.Items) != 1 {
		t.Fatalf("unattributed records %+v %v", r, err)
	}
}

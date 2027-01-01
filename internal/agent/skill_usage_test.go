package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/capability"
	"reasonix/internal/event"
	"reasonix/internal/jobs"
	"reasonix/internal/skill"
	"reasonix/internal/subagentmailbox"
	"reasonix/internal/tool"
)

func usageProfileFixture(t *testing.T) (*skill.Store, func() []skill.UsageRecord, ProfileLookup) {
	t.Helper()
	home, dir, root := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Setenv("REASONIX_STATE_HOME", home)
	path := filepath.Join(root, ".reasonix", "skills")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "fixture.md"), []byte("---\ndescription: test\nrunAs: subagent\nallowed-tools: read_file\n---\nbody"), 0600); err != nil {
		t.Fatal(err)
	}
	s := skill.New(skill.Options{ProjectRoot: root, HomeDir: home, DisableBuiltins: true})
	s.ConfigureUsage(dir, "desktop")
	calls := func() []skill.UsageRecord {
		t.Helper()
		r, err := s.UsageHistory(dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Items) != 1 {
			t.Fatal("fixture missing")
		}
		return r.Items[0].Calls
	}
	lookup := func(name string) (ProfileDefinition, bool) {
		sk, ok := s.Read(name)
		def := ProfileFromSkill(sk)
		def.SkillOrigin = s.UsageOrigin(sk)
		return def, ok
	}
	return s, calls, lookup
}

func TestSkillUsageWakeSources(t *testing.T) {
	_, calls, lookup := usageProfileFixture(t)
	dir, root := t.TempDir(), t.TempDir()
	hub := &subagentmailbox.Hub{Dir: dir}
	newTask := func() *TaskTool {
		return NewTaskTool(&captureSystemProvider{}, nil, tl1952WakeRegistry(), 20, 0, 0, 0, 0, "", "sys", nil, 0, "", "", nil).
			WithTranscripts(NewSubagentStore(dir), root, "base", "high").
			WithSubagentMailbox(hub).WithProfileLookup(lookup).WithScheduler(NewSubagentScheduler(2, 2))
	}
	jm := jobs.NewManager(event.Discard)
	defer jm.Close()
	ctx := WithParentSession(withCallContext(context.Background(), "first", event.Discard, nil, false), "fixture-parent")
	out, err := newTask().Execute(ctx, []byte(`{"prompt":"first","profile":"fixture"}`))
	if err != nil {
		t.Fatal(err)
	}
	ref := subagentRefFromOutput(t, out)
	for _, from := range []string{subagentmailbox.FromUser, subagentmailbox.FromParent} {
		receipt, err := newTask().DeliverOrWake(ctx, SubagentWakeRequest{From: from, Ref: ref, Message: "resume", Jobs: jm})
		if err != nil {
			t.Fatal(err)
		}
		if receipt.Disposition != subagentmailbox.DispositionResumedBackground {
			t.Fatal(receipt.Disposition)
		}
		done := jm.WaitForSession(ctx, "fixture-parent", []string{receipt.JobID}, 5)
		if len(done) != 1 || done[0].Status != jobs.Done {
			t.Fatalf("wake failed: %+v", done)
		}
	}
	rows := calls()
	if len(rows) != 3 {
		t.Fatal("wakes", len(rows))
	}
	for i, want := range []string{"auto", "explicit", "auto"} {
		if rows[i].Trigger != want || rows[i].Result != "success" {
			t.Errorf("wake %d: %s %s, want %s success", i, rows[i].Trigger, rows[i].Result, want)
		}
	}
}

func TestSkillUsageProfileDispatch(t *testing.T) {
	_, calls, lookup := usageProfileFixture(t)
	reg := tool.NewRegistry()
	reg.Add(fakeTool{name: "read_file", readOnly: true})
	task := NewTaskTool(&captureSystemProvider{}, nil, reg, 20, 0, 0, 0, 0.0, "", "sys", nil, 0, "", "", nil).
		WithTranscripts(mustSubagentStore(t), t.TempDir(), "base", "high").WithProfileLookup(lookup)
	ctx := withCallContext(context.Background(), "c", event.Discard, nil, false)
	agent := NewAgentTool(task, nil)
	if _, err := agent.Execute(ctx, []byte(`{"action":"list"}`)); err != nil {
		t.Fatal(err)
	}
	task.ResolveProfile([]byte(`{"profile":"fixture"}`))
	if _, err := task.Execute(ctx, []byte(`{"prompt":"task","profile":"unknown"}`)); err == nil {
		t.Fatal("unknown profile")
	}
	if len(calls()) != 0 {
		t.Fatal("previews attributed")
	}
	if _, err := agent.Execute(ctx, []byte(`{"agent_type":"fixture","prompt":"task"}`)); err != nil {
		t.Fatal(err)
	}
	if rows := calls(); len(rows) != 1 || rows[0].Result != "success" || rows[0].Trigger != "auto" {
		t.Fatalf("agent %+v", rows)
	}
	if _, err := NewFleetTool(task).Execute(ctx, []byte(`{"tasks":[
 {"prompt":"first","profile":"fixture","write_paths":["a"]},
 {"prompt":"second","profile":"fixture","write_paths":["b"]}]}`)); err != nil {
		t.Fatal(err)
	}
	rows := calls()
	if len(rows) != 3 || rows[1].Result != "success" || rows[2].Result != "success" || rows[1].ID == rows[2].ID {
		t.Fatalf("fleet %+v", rows)
	}
	if _, err := task.Execute(ctx, []byte(`{"prompt":"task","profile":"fixture","tools":["missing"]}`)); err == nil {
		t.Fatal("unavailable tool")
	}
	if rows = calls(); len(rows) != 4 || rows[3].Result != "failure" {
		t.Fatalf("validation %+v", rows)
	}
	if _, err := task.Execute(ctx, []byte(`{"prompt":"task","profile":"fixture","write_paths":["../outside"]}`)); err == nil {
		t.Fatal("invalid claim")
	}
	if rows = calls(); len(rows) != 5 || rows[4].Result != "failure" {
		t.Fatalf("claim %+v", rows)
	}
}

func TestSkillUsageBackgroundOutcome(t *testing.T) {
	_, calls, lookup := usageProfileFixture(t)
	sched := NewSubagentScheduler(1, 1)
	release, err := sched.Acquire(context.Background(), AcquireRequest{Writer: false})
	if err != nil {
		t.Fatal(err)
	}
	task := NewTaskTool(panicProvider{name: "test"}, nil, tool.NewRegistry(), 20, 0, 0, 0, 0.0, "", "sys", nil, 0, "", "", nil).
		WithTranscripts(mustSubagentStore(t), t.TempDir(), "base", "high").WithProfileLookup(lookup).WithScheduler(sched)
	manager := jobs.NewManager(event.Discard)
	defer manager.Close()
	ctx := jobs.WithManager(jobs.WithSession(testTaskContext(), "parent"), manager)
	out, err := task.Execute(ctx, []byte(`{"prompt":"task","profile":"fixture","run_in_background":true}`))
	if err != nil {
		release()
		t.Fatal(err)
	}
	pending := calls()
	release()
	if len(pending) != 1 || pending[0].Result != "unfinished" {
		t.Fatalf("receipt treated as result: %+v", pending)
	}
	res := manager.WaitForSession(context.Background(), "parent", []string{extractJobID(out)}, 5)
	if len(res) != 1 || res[0].Status != jobs.Failed {
		t.Fatalf("expected failed job %+v", res)
	}
	if rows := calls(); len(rows) != 1 || rows[0].Result != "failure" || rows[0].ID != pending[0].ID {
		t.Fatalf("wrong terminal status %+v", rows)
	}
}

func TestSkillUsageProxy(t *testing.T) {
	s, calls, _ := usageProfileFixture(t)
	reg := tool.NewRegistry()
	reg.Add(skill.NewRunSkillTool(s, func(context.Context, skill.Skill, string, skill.SubagentRunOptions) (string, error) {
		return "done", nil
	}))
	ctx := context.Background()
	proxy := NewUseCapabilityTool(ctx, nil, nil, reg, nil, nil, func() capability.Catalog {
		return capability.Catalog{Entries: []capability.Entry{{ID: "skill:fixture", Kind: capability.KindSkill, Name: "fixture", Description: "fixture", Status: capability.StatusReady}}}
	})
	for _, raw := range []string{`{"action":"search","query":"fixture"}`, `{"action":"inspect","capability_id":"skill:fixture"}`} {
		if _, err := proxy.Execute(ctx, json.RawMessage(raw)); err != nil {
			t.Fatal(err)
		}
	}
	if len(calls()) != 0 {
		t.Fatal("discovery counted")
	}
	if _, err := proxy.Execute(ctx, []byte(`{"action":"call","capability_id":"skill:fixture","arguments":{"arguments":"task"}}`)); err != nil {
		t.Fatal(err)
	}
	if rows := calls(); len(rows) != 1 || rows[0].Entry != "run_skill" || rows[0].Result != "success" {
		t.Fatalf("proxy %+v", rows)
	}
}

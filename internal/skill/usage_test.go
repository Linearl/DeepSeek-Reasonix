package skill

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func usageFixture(t *testing.T) (*Store, *usageJournal, time.Time) {
	t.Helper()
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, zone)
	root, home, dir := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Setenv("REASONIX_STATE_HOME", home)
	s := New(Options{HomeDir: home, ProjectRoot: root, DisableBuiltins: true, ReasonixHomeDir: home})
	j := newUsageJournal(dir, root, "desktop")
	j.now = func() time.Time { return now.AddDate(0, 0, -120) }
	db, err := j.open(true, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	s.usage = j
	return s, j, now
}

func usageRows(t *testing.T, s *Store) map[string]UsageItem {
	t.Helper()
	r, err := s.usage.report(s.discoveredSkills(), nil)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]UsageItem{}
	for _, item := range r.Items {
		out[item.Name] = item
	}
	return out
}

func TestSkillUsageRestartReplay(t *testing.T) {
	s, j, now := usageFixture(t)
	path := writeSkill(t, s.projectRoot, ".reasonix/skills/syn-alpha/SKILL.md", "---\ndescription: fixture\nrunAs: subagent\n---\nbody")
	sk, ok := s.Read("syn-alpha")
	if !ok {
		t.Fatal("missing skill")
	}
	s.List()
	at := time.Date(2026, 6, 30, 10, 0, 0, 0, now.Location())
	events := []usageEvent{
		{id: "c-success-1", trigger: "explicit", entry: "slash"},
		{id: "c-fail-2", trigger: "auto", entry: "run_skill"},
		{id: "c-success-3", trigger: "auto", entry: "run_skill"},
	}
	for i := range events {
		e := &events[i]
		e.at, e.form, e.result, e.identity = at.Add(time.Duration(i)*time.Minute).UnixMilli(), "subagent", "unfinished", identityOf(sk)
		if !j.write("begin", func(db *sql.DB) error { return j.put(db, *e) }) {
			t.Fatal("write failed")
		}
		c := UsageCall{journal: j, id: e.id, form: e.form, identity: e.identity}
		if i == 1 {
			c.Finish(errors.New("fixture"))
		} else {
			c.Finish(nil)
		}
	}
	reopened := newUsageJournal(filepath.Dir(j.dir), s.projectRoot, "desktop")
	reopened.version = "next"
	reopened.now = func() time.Time { return now }
	for i := range 4 {
		e := events[i%2]
		if !reopened.write("begin", func(db *sql.DB) error { return reopened.put(db, e) }) {
			t.Fatal("replay failed")
		}
		c := UsageCall{journal: reopened, id: e.id, form: e.form, identity: e.identity}
		c.Finish(nil)
	}
	s.usage = reopened
	item := usageRows(t, s)[sk.Name]
	if item.Path != path || len(item.Calls) != 3 || item.Calls[2].At != events[2].at {
		t.Fatalf("reopened row %+v", item)
	}
	for i, want := range []string{"success", "failure", "success"} {
		got := item.Calls[i]
		if got.ID != events[i].id || got.Trigger != events[i].trigger || got.Result != want || got.Version != j.version {
			t.Fatalf("call %d: %+v", i, got)
		}
	}
}

func TestSkillUsageRealToolsAndPrivacy(t *testing.T) {
	s, j, now := usageFixture(t)
	j.now = func() time.Time { return now }
	const task = "task-sentinel-sk-FAKEKEY"
	guide := writeSkill(t, s.projectRoot, ".reasonix/skills/syn-guide.md", "---\ndescription: test\n---\nbody-sentinel")
	writeSkill(t, s.projectRoot, ".reasonix/skills/syn-alpha.md", "---\ndescription: test\nrunAs: subagent\n---\nbody-sentinel")
	ctx := context.Background()
	var runs int
	runner := func(ctx context.Context, sk Skill, task string, opts SubagentRunOptions) (string, error) {
		runs++
		switch runs {
		case 1:
			return "output-sentinel", nil
		case 2:
			return "", errors.New("error-sentinel")
		case 3:
			return "", context.Canceled
		default:
			return "", context.DeadlineExceeded
		}
	}
	run, ro, read := NewRunSkillTool(s, runner), NewReadOnlySkillTool(s, runner), NewReadSkillTool(s)
	request := json.RawMessage(`{"name":"syn-alpha","arguments":"` + task + `"}`)
	s.List()
	s.SlashList()
	if _, ok := s.ReadSlash("syn-alpha"); !ok {
		t.Fatal("preview not found")
	}
	if _, err := os.ReadFile(guide); err != nil {
		t.Fatal(err)
	}
	if _, err := NewInstallSkillTool(s, nil).Execute(ctx, json.RawMessage(`{"name":"installed","description":"test","body":"body-sentinel","scope":"project"}`)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", `{}`, `{"name":"unknown"}`, `{"name":42}`} {
		if _, err := run.Execute(ctx, []byte(bad)); err == nil {
			t.Fatal("invalid request accepted")
		}
	}
	for _, row := range usageRows(t, s) {
		if len(row.Calls) != 0 {
			t.Fatal("listing, preview, install or invalid input counted")
		}
	}
	for _, exec := range []func(context.Context, json.RawMessage) (string, error){read.Execute, ro.Execute, run.Execute} {
		if _, err := exec(ctx, []byte(`{"name":"syn-guide","arguments":"`+task+`"}`)); err != nil {
			t.Fatal("inline load")
		}
	}
	for i, exec := range []func(context.Context, json.RawMessage) (string, error){run.Execute, ro.Execute, run.Execute, run.Execute, read.Execute} {
		if _, err := exec(ctx, request); (err == nil) != (i == 0) {
			t.Fatalf("runner result %d", i)
		}
	}
	rows := usageRows(t, s)
	if runs != 4 || len(rows["syn-alpha"].Calls) != 5 || len(rows["syn-guide"].Calls) != 3 {
		t.Fatalf("wrong invocation counts %+v", rows)
	}
	ids := map[string]bool{}
	for _, row := range rows {
		for i, c := range row.Calls {
			if ids[c.ID] || c.At != now.UnixMilli() || c.Trigger != "auto" {
				t.Fatalf("invocation identity %+v", c)
			}
			ids[c.ID] = true
			if row.Name == "syn-guide" && (c.Result != "loaded" || c.Form != "inline") {
				t.Fatal("inline misclassified")
			}
			if row.Name == "syn-alpha" && c.Result != []string{"success", "failure", "cancelled", "failure", "failure"}[i] {
				t.Fatalf("outcome %+v", c)
			}
		}
	}
	files, err := os.ReadDir(j.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		b, err := os.ReadFile(filepath.Join(j.dir, file.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"sentinel", "FAKEKEY", "arguments", "description"} {
			if bytes.Contains(b, []byte(secret)) {
				t.Fatal("non-metadata persisted")
			}
		}
	}
}

func TestSkillUsageCoverageAndFailure(t *testing.T) {
	s, j, now := usageFixture(t)
	writeSkill(t, s.projectRoot, ".reasonix/skills/syn-unused-observed.md", "---\ndescription: test\n---\nhelp")
	sks := s.List()
	if len(sks) != 1 {
		t.Fatal("fixture")
	}
	for day := -119; day <= 0; day++ {
		j.now = func() time.Time { return now.AddDate(0, 0, day) }
		j.observe(sks)
	}
	j.now = func() time.Time { return now }
	r, err := j.report(sks, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Since != r.Started || r.Items[0].Since != now.AddDate(0, 0, -120).UnixMilli() {
		t.Fatalf("streak %+v", r)
	}
	j.now = func() time.Time { return now.Add(time.Hour) }
	j.observe(nil)
	j.now = func() time.Time { return now.Add(2 * time.Hour) }
	j.observe(sks)
	if got := usageRows(t, s)[sks[0].Name].Since; got != j.now().UnixMilli() {
		t.Fatal("missing day did not reset streak")
	}
	j.now = func() time.Time { return now.AddDate(0, 0, 2) }
	if got := usageRows(t, s)[sks[0].Name].Since; got != 0 {
		t.Fatal("coverage gap ignored")
	}
	j.observe(sks)
	r, err = j.report(sks, func(Skill) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	if r.Items[0].Enabled || r.Items[0].Since != 0 || r.Since != j.now().UnixMilli() {
		t.Fatal("disabled or gap handling")
	}
}

func TestSkillUsageInventoryTransitions(t *testing.T) {
	s, j, now := usageFixture(t)
	writeSkill(t, s.projectRoot, ".reasonix/skills/current.md", "---\ndescription: test\n---\nhelp")
	s.List()
	if got := usageRows(t, s)["current"]; got.FirstSeen != 0 || got.Since == 0 {
		t.Fatal("initial inventory is not an installation")
	}
	j.now = func() time.Time { return now.AddDate(0, 0, -20) }
	s.List()
	for day := -19; day <= -10; day++ {
		j.now = func() time.Time { return now.AddDate(0, 0, day) }
		s.List()
	}
	added := j.now().UnixMilli()
	writeSkill(t, s.projectRoot, ".reasonix/skills/recent.md", "---\ndescription: test\n---\nhelp")
	all := s.List()
	rows := usageRows(t, s)
	if rows["recent"].FirstSeen != added || rows["current"].FirstSeen != 0 {
		t.Fatal("first sighting after baseline")
	}
	j.observe(nil)
	j.observe(all)
	if got := usageRows(t, s)["current"].Since; got != added {
		t.Fatal("missing then restored within one millisecond did not reset coverage")
	}
}

func TestSkillUsageUnavailableStorage(t *testing.T) {
	for _, kind := range []string{"missing", "malformed", "future"} {
		t.Run(kind, func(t *testing.T) {
			s, j, _ := usageFixture(t)
			path := filepath.Join(j.dir, "history.db")
			switch kind {
			case "missing":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			case "malformed":
				if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
					t.Fatal(err)
				}
			case "future":
				if !j.write("schema", func(db *sql.DB) error { _, err := db.Exec("UPDATE meta SET schema_version=100"); return err }) {
					t.Fatal("set schema")
				}
			}
			s.ConfigureUsage(filepath.Dir(j.dir), "desktop")
			if _, err := s.UsageHistory(filepath.Dir(j.dir), nil); err == nil {
				t.Fatal("invalid database silently reset")
			}
			if kind == "missing" {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatal("missing database recreated")
				}
			}
		})
	}
}

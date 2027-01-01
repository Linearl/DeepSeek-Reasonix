package skill

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"reasonix/internal/config"
)

func TestSkillUsageShadowCoverage(t *testing.T) {
	s, j, now := usageFixture(t)
	const body = "---\ndescription: fixture\n---\nbody"
	project := writeSkill(t, s.projectRoot, ".reasonix/skills/deploy.md", body)
	s.List()
	at := j.now().Add(time.Hour)
	j.now = func() time.Time { return at }
	global := writeSkill(t, s.reasonixHomeDir, "skills/deploy.md", body)
	if list := s.List(); len(list) != 1 || list[0].Path != project {
		t.Fatal("winner changed")
	}
	r, err := j.report(s.discoveredSkills(), nil)
	if err != nil || len(r.Items) != 2 {
		t.Fatal("originals", err)
	}
	for _, row := range r.Items {
		if row.Path == global {
			b, _ := json.Marshal(row)
			if row.Since != 0 || row.FirstSeen != at.UnixMilli() || !bytes.Contains(b, []byte(`"shadowed":true`)) {
				t.Errorf("hidden original %+v", row)
			}
		} else if row.Path != project || row.Since != now.AddDate(0, 0, -120).UnixMilli() {
			t.Errorf("winner %+v", row)
		}
	}
	if err := os.Remove(project); err != nil {
		t.Fatal(err)
	}
	j.now = func() time.Time { return at.Add(time.Hour) }
	s.List()
	row := usageRows(t, s)["deploy"]
	if row.Path != global || row.FirstSeen != at.UnixMilli() || row.Since != j.now().UnixMilli() {
		t.Errorf("unmasked %+v", row)
	}
}

func TestSkillUsageReplacedOriginal(t *testing.T) {
	s, _, _ := usageFixture(t)
	const path = ".reasonix/skills/original/SKILL.md"
	writeSkill(t, s.projectRoot, path, "---\nname: original\ndescription: fixture\n---\nbody")
	if _, err := NewReadSkillTool(s).Execute(context.Background(), []byte(`{"name":"original"}`)); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, s.projectRoot, path, "---\nname: replacement\ndescription: other\n---\nbody")
	rows := usageRows(t, s)
	old, current := rows["original"], rows["replacement"]
	if !current.Visible || !current.Available || len(current.Calls) != 0 || old.Path != current.Path || old.Visible || len(old.Calls) != 1 {
		t.Fatalf("fixture %+v", rows)
	}
	if old.Available {
		t.Fatal("retired skill points to unrelated replacement")
	}
}

func TestSkillUsageReadWithoutCredentials(t *testing.T) {
	s, _, _ := usageFixture(t)
	for _, key := range []string{"HOME", "USERPROFILE", "AppData", "XDG_CONFIG_HOME"} {
		t.Setenv(key, s.reasonixHomeDir)
	}
	t.Setenv("REASONIX_CREDENTIALS_STORE", "file")
	const key = "RX_TL2613_SYNTHETIC_PIN"
	t.Setenv(key, "")
	if config.UserCredentialsPath() != filepath.Join(s.reasonixHomeDir, ".env") {
		t.Fatal("fixture not isolated")
	}
	if err := os.WriteFile(filepath.Join(s.reasonixHomeDir, ".env"), []byte(key+"=fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.projectRoot, "reasonix.toml"), []byte(`[[providers]]
name="fixture"
kind="openai"
model="synthetic"
api_key_env="RX_TL2613_SYNTHETIC_PIN"
`), 0600); err != nil {
		t.Fatal(err)
	}
	s.ConfigureUsage(config.StatsDir(), "desktop")
	if _, err := ReadUsage(s.projectRoot); err != nil {
		t.Fatal(err)
	}
	if os.Getenv(key) != "" {
		t.Fatal("report pinned global dotenv marker")
	}
}

func TestSkillUsageSettlementRequiresOriginal(t *testing.T) {
	s, j, _ := usageFixture(t)
	project := Skill{Name: "deploy", Scope: ScopeProject, Path: filepath.Join(s.projectRoot, "deploy.md")}
	global := Skill{Name: project.Name, Scope: ScopeGlobal, Path: filepath.Join(s.reasonixHomeDir, "deploy.md")}
	const id = "interrupted-fixture"
	ctx := context.Background()
	active, first := s.UsageOrigin(project).WithInvocationID(id).Begin(ctx, "slash", true, true)
	if _, call := s.UsageOrigin(global).Resume(active, ctx); call != nil {
		t.Fatal("different origin inherited background call")
	}
	if _, call := s.UsageOrigin(project).Resume(active, ctx); call == nil || call != first {
		t.Fatal("original lost background call")
	}
	if err := FlushUsage(ctx, filepath.Dir(j.dir)); err != nil {
		t.Fatal(err)
	}
	s.ConfigureUsage(filepath.Dir(j.dir), "desktop")
	for _, attempt := range []struct {
		sk      Skill
		execute bool
	}{{global, true}, {project, false}} {
		_, other := s.UsageOrigin(attempt.sk).WithInvocationID(id).Begin(ctx, "slash", true, attempt.execute)
		other.Finish(nil)
		row := usageRows(t, s)[project.Name]
		if len(row.Calls) != 1 || row.Path != project.Path || row.Calls[0].Result != "unfinished" {
			t.Fatalf("different source or form settled the original: %+v", row)
		}
	}
	first.Finish(nil)
	if row := usageRows(t, s)[project.Name]; len(row.Calls) != 1 || row.Calls[0].Result != "success" {
		t.Fatalf("original could not settle: %+v", row)
	}
}

func TestSkillUsageLiteralOriginal(t *testing.T) {
	s, _, _ := usageFixture(t)
	t.Setenv("SYN_DIR", "different")
	const body = "---\ndescription: fixture\n---\nfixture"
	path := writeSkill(t, s.projectRoot, ".reasonix/skills/%SYN_DIR%/deploy/SKILL.md", body)
	other := writeSkill(t, s.projectRoot, ".reasonix/skills/different/deploy/SKILL.md", body)
	assertOriginal := func(available bool) {
		t.Helper()
		r, err := s.UsageHistory(filepath.Dir(s.usage.dir), nil)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, row := range r.Items {
			if row.Path == path {
				found = true
				if row.Available != available || len(row.Calls) != 1 {
					t.Fatalf("literal path status: %+v", row)
				}
			}
			if row.Path == other && (!row.Available || len(row.Calls) != 0) {
				t.Fatalf("expanded path: %+v", row)
			}
		}
		if !found || len(r.Items) != 2 {
			t.Fatalf("missing original: %+v", r.Items)
		}
	}
	s.RecordLoad(context.Background(), Skill{Name: "deploy", Scope: ScopeProject, Path: path}, "slash", true)
	assertOriginal(true)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	assertOriginal(false)
}

package builtincontent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func TestInstallToUserDirWritesShippedPlaybooks(t *testing.T) {
	dir := t.TempDir()
	res, err := InstallToUserDir(dir)
	if err != nil {
		t.Fatalf("InstallToUserDir: %v", err)
	}
	if len(res.Installed) != 16 {
		t.Fatalf("installed = %v, want sixteen playbooks", res.Installed)
	}
<<<<<<< HEAD
	for _, name := range []string{"deep-research", "data-analytics", "memory-search", "collect_issues", "ll-iteration-intake", "ll-iteration-plan", "ll-iteration-dev", "ll-iteration-audit-fix", "ll-iteration-review", "ll-zcode-collaboration", "ll-fork-guide", "ll-update", "ll-tasklist-management", "react-best-practices", "feature-boundary-planner", "dogfood"} {
=======
	for _, name := range []string{"deep-research", "data-analytics", "memory-search", "collect_issues", "ll-iteration-intake", "ll-iteration-plan", "ll-iteration-dev", "ll-iteration-audit-fix", "ll-iteration-review", "ll-zcode-collaboration", "ll-fork-guide", "ll-update", "react-best-practices", "feature-boundary-planner", "dogfood", "rx-ui-acceptance"} {
>>>>>>> 9d70d6a42d
		path := filepath.Join(dir, name, "SKILL.md")
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(raw)
		if !strings.Contains(text, "name: "+name) && !strings.Contains(text, "name: \""+name+"\"") {
			// name may be absent if the embed fell back to the directory name;
			// the file must at least exist with a frontmatter block and body.
			if !strings.HasPrefix(text, "---") {
				t.Fatalf("%s missing frontmatter:\n%s", path, text[:min(80, len(text))])
			}
		}
		if !strings.Contains(text, "description:") {
			t.Fatalf("%s missing description", path)
		}
	}

	// Second pass skips existing files (user edits survive).
	if err := os.WriteFile(filepath.Join(dir, "deep-research", "SKILL.md"), []byte("---\nname: deep-research\ndescription: edited\n---\n\nCustomized.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res2, err := InstallToUserDir(dir)
	if err != nil {
		t.Fatalf("second InstallToUserDir: %v", err)
	}
	if len(res2.Installed) != 0 {
		t.Fatalf("second pass should install nothing, got %v", res2.Installed)
	}
	if len(res2.Skipped) != 16 {
		t.Fatalf("second pass skipped = %v, want all sixteen", res2.Skipped)
	}
	// Task 708: sidecar files (templates/scripts/references) must materialize
	// with the skill — a SKILL.md-only copy ships broken references.
	sidecar, err := os.ReadFile(filepath.Join(dir, "ll-iteration-dev", "templates", "role-dev.md"))
	if err != nil || !strings.Contains(string(sidecar), "身份卡") {
		t.Fatalf("ll-iteration-dev sidecar not materialized: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ll-update", "scripts", "switch-version.sh")); err != nil {
		t.Fatalf("ll-update switch-version.sh not materialized: %v", err)
	}
	// Task 681: the three migrated zcode skills ship reference/template/rules
	// subtrees; a SKILL.md-only copy would break their cross-references.
	for _, sidecarPath := range []string{
		filepath.Join(dir, "react-best-practices", "rules", "async-parallel.md"),
		filepath.Join(dir, "feature-boundary-planner", "references", "reasonix-feature-graph.yaml"),
		filepath.Join(dir, "dogfood", "templates", "dogfood-report-template.md"),
		filepath.Join(dir, "dogfood", "references", "issue-taxonomy.md"),
	} {
		if _, err := os.Stat(sidecarPath); err != nil {
			t.Fatalf("sidecar not materialized: %v", err)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "deep-research", "SKILL.md"))
	if !strings.Contains(string(raw), "Customized.") {
		t.Fatal("user edit was overwritten")
	}
}

<<<<<<< HEAD
func TestInstallTasklistBundle(t *testing.T) {
	const name = "ll-tasklist-management"
	dir := t.TempDir()
	dest := filepath.Join(dir, name)
	if err := os.Mkdir(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := builtincontent.InstallToUserDir(dir)
	if err != nil || !slices.Contains(res.Installed, name) {
		t.Fatalf("install tasklist into empty directory: %+v, %v", res, err)
	}
	want := []string{"SKILL.md", "tl.py", "_tl_lock.py"}
	entries, err := os.ReadDir(dest)
	if err != nil || len(entries) != len(want) {
		t.Fatalf("installed files = %v, %v", entries, err)
	}
	for _, file := range want {
		source, err := os.ReadFile(filepath.Join(name, file))
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(dest, file)
		got, err := os.ReadFile(target)
		if err != nil || string(got) != string(source) {
			t.Fatalf("%s differs from source: %v", file, err)
		}
		if err := os.WriteFile(target, []byte("custom "+file), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, err = builtincontent.InstallToUserDir(dir)
	if err != nil || !slices.Contains(res.Skipped, name) {
		t.Fatalf("reinstall tasklist: %+v, %v", res, err)
	}
	for _, file := range want {
		got, err := os.ReadFile(filepath.Join(dest, file))
		if err != nil || string(got) != "custom "+file {
			t.Fatalf("custom %s changed: %v", file, err)
		}
	}
}

func TestInstallTasklistPreservesPartialCopies(t *testing.T) {
	const name = "ll-tasklist-management"
	for _, tc := range []struct {
		label   string
		files   []string
		missing []string
	}{
		{"missing lock", []string{"SKILL.md", "tl.py"}, []string{"_tl_lock.py"}},
		{"missing CLI", []string{"SKILL.md", "_tl_lock.py"}, []string{"tl.py"}},
		{"missing both scripts", []string{"SKILL.md"}, []string{"tl.py", "_tl_lock.py"}},
		{"CLI only", []string{"tl.py"}, []string{"SKILL.md"}},
		{"lock only", []string{"_tl_lock.py"}, []string{"SKILL.md"}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			dir := t.TempDir()
			dest := filepath.Join(dir, name)
			if err := os.Mkdir(dest, 0o755); err != nil {
				t.Fatal(err)
			}
			for _, file := range tc.files {
				if err := os.WriteFile(filepath.Join(dest, file), []byte("old "+file), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			res, err := builtincontent.InstallToUserDir(dir)
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("missing diagnostic for partial tasklist: %v", err)
			}
			for _, file := range tc.missing {
				if !strings.Contains(err.Error(), file) {
					t.Fatalf("missing %s in diagnostic: %v", file, err)
				}
			}
			if slices.Contains(tc.files, "SKILL.md") && !slices.Contains(res.Skipped, name) {
				t.Fatalf("existing skill should be skipped: %+v", res)
			}
			if slices.Contains(res.Installed, name) || !slices.Contains(res.Installed, "ll-update") {
				t.Fatalf("unexpected installs: %v", res.Installed)
			}
			entries, err := os.ReadDir(dest)
			if err != nil || len(entries) != len(tc.files) {
				t.Fatalf("partial copy mixed with shipped files: %v, %v", entries, err)
			}
			for _, file := range tc.files {
				got, err := os.ReadFile(filepath.Join(dest, file))
				if err != nil || string(got) != "old "+file {
					t.Fatalf("old %s changed: %v", file, err)
				}
			}
		})
=======
func TestInstallRXUIAcceptancePreservesUserFiles(t *testing.T) {
	dir := t.TempDir()
	const name = "rx-ui-acceptance"
	const edited = "local edit\n"
	legacy := []string{"ll-cdp-reasonix-debug", "desktop-automation"}
	for _, old := range legacy {
		if err := os.Mkdir(filepath.Join(dir, old), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, old, "SKILL.md"), []byte(edited), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, err := InstallToUserDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(res.Installed, name) || len(res.Retired) != 0 {
		t.Fatalf("unexpected first install: %+v", res)
	}
	for _, rel := range []string{
		"references/desktop.md",
		"scripts/object-action.cjs",
		"scripts/lib/cdp.mjs",
		"scripts/ui-snapshot.mjs",
		"scripts/triage.py",
		"scripts/map_check.py",
	} {
		if raw, err := os.ReadFile(filepath.Join(dir, name, rel)); err != nil || len(raw) == 0 {
			t.Fatalf("missing or empty %s: %v", rel, err)
		}
	}

	local := []string{filepath.Join(dir, name, "SKILL.md"), filepath.Join(dir, name, "scripts", "object-action.cjs")}
	for _, file := range local {
		if err := os.WriteFile(file, []byte(edited), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, err = InstallToUserDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(res.Skipped, name) || len(res.Retired) != 0 {
		t.Fatalf("unexpected reinstall: %+v", res)
	}
	for _, old := range legacy {
		local = append(local, filepath.Join(dir, old, "SKILL.md"))
	}
	for _, file := range local {
		if raw, err := os.ReadFile(file); err != nil || string(raw) != edited {
			t.Fatalf("local file changed or missing: %s: %v", file, err)
		}
	}
}

func TestInstallRXUIAcceptanceRetriesAfterExtrasFailure(t *testing.T) {
	dir := t.TempDir()
	const name = "rx-ui-acceptance"
	sk, err := loadSkill(name + "/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	// The manual is available, but walking the attachments fails after it is written.
	installed, err := installPlaybook(dir, sk, fstest.MapFS{})
	if installed || err == nil || !strings.Contains(err.Error(), "extras") {
		t.Fatalf("expected attachment failure, got installed=%v, err=%v", installed, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("failed install left files behind: %v, err=%v", entries, err)
	}
	res, err := InstallToUserDir(dir)
	if err != nil || !slices.Contains(res.Installed, name) {
		t.Fatalf("retry did not install %s: %+v, err=%v", name, res, err)
	}
	for _, rel := range []string{"SKILL.md", "scripts/lib/cdp.mjs"} {
		if raw, err := os.ReadFile(filepath.Join(dir, name, rel)); err != nil || len(raw) == 0 {
			t.Fatalf("missing or empty %s after retry: %v", rel, err)
		}
	}
}

func TestInstallRXUIAcceptanceSkipsExistingScriptsOnlyDir(t *testing.T) {
	dir := t.TempDir()
	const name = "rx-ui-acceptance"
	script := filepath.Join(dir, name, "scripts", "triage.py")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte("local"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := InstallToUserDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(res.Skipped, name) {
		t.Fatalf("existing directory not skipped: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(dir, name, "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("expected SKILL.md to remain absent, got %v", err)
	}
	if raw, err := os.ReadFile(script); err != nil || string(raw) != "local" {
		t.Fatalf("local script changed or missing: %v", err)
>>>>>>> 9d70d6a42d
	}
}

func TestInstallToUserDirRequiresDest(t *testing.T) {
	if _, err := InstallToUserDir("  "); err == nil {
		t.Fatal("empty dest must error")
	}
}

// Task 430: ll-update ships its scripts/ subdirectory alongside SKILL.md.
func TestInstallReleasesSkillScripts(t *testing.T) {
	dir := t.TempDir()
	res, err := InstallToUserDir(dir)
	if err != nil {
		t.Fatalf("InstallToUserDir: %v", err)
	}
	script := filepath.Join(dir, "ll-update", "scripts", "switch-version.sh")
	if !slices.Contains(res.Installed, "ll-update") {
		t.Fatalf("installed = %v, ll-update missing", res.Installed)
	}
	raw, err := os.ReadFile(script)
	if err != nil {
		t.Fatalf("released script missing: %v", err)
	}
	if !strings.Contains(string(raw), "switch-version.sh") {
		t.Fatal("released script has unexpected content")
	}
	// A second pass must not touch the released copy either.
	if _, err := InstallToUserDir(dir); err != nil {
		t.Fatalf("second InstallToUserDir: %v", err)
	}
	raw2, err := os.ReadFile(script)
	if err != nil || string(raw) != string(raw2) {
		t.Fatal("second pass changed the released script")
	}
}

// Task 430: a user dir carrying a retired old-name skill is migrated on
// install — the old directory is removed and the shipped replacement lands in
// its place.
func TestInstallMigratesRenamedSkills(t *testing.T) {
	dir := t.TempDir()
	for _, old := range []string{"reasonix-fork-guide", "iteration-intake", "iteration-planning", "parallel-worktree-dev"} {
		oldDir := filepath.Join(dir, old)
		if err := os.MkdirAll(oldDir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := "---\nname: " + old + "\ndescription: retired\n---\n\nOld copy.\n"
		if err := os.WriteFile(filepath.Join(oldDir, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// An unrelated user skill must survive the migration untouched.
	keepDir := filepath.Join(dir, "beautiful-article")
	if err := os.MkdirAll(keepDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(keepDir, "SKILL.md"), []byte("---\nname: beautiful-article\ndescription: mine\n---\n\nKeep.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := InstallToUserDir(dir)
	if err != nil {
		t.Fatalf("InstallToUserDir: %v", err)
	}
	for _, old := range []string{"reasonix-fork-guide", "iteration-intake", "iteration-planning", "parallel-worktree-dev"} {
		if _, err := os.Stat(filepath.Join(dir, old)); !os.IsNotExist(err) {
			t.Fatalf("old skill dir %s still present", old)
		}
	}
	for _, want := range []string{"ll-fork-guide", "ll-iteration-intake", "ll-iteration-plan", "ll-iteration-dev"} {
		if _, err := os.Stat(filepath.Join(dir, want, "SKILL.md")); err != nil {
			t.Fatalf("replacement %s not installed: %v", want, err)
		}
	}
	for _, old := range []string{"reasonix-fork-guide", "iteration-intake", "iteration-planning", "parallel-worktree-dev"} {
		if !slices.Contains(res.Retired, old) {
			t.Fatalf("retired = %v, missing %q", res.Retired, old)
		}
	}
	if raw, err := os.ReadFile(filepath.Join(keepDir, "SKILL.md")); err != nil || !strings.Contains(string(raw), "Keep.") {
		t.Fatal("unrelated user skill was touched by migration")
	}
}

// Task 430: when the replacement is already installed, migration must be
// conservative — the old directory stays and nothing is reinstalled.
func TestInstallKeepsOldDirWhenReplacementExists(t *testing.T) {
	dir := t.TempDir()
	newDir := filepath.Join(dir, "ll-fork-guide")
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		t.Fatal(err)
	}
	edited := "---\nname: ll-fork-guide\ndescription: edited\n---\n\nCustomized.\n"
	if err := os.WriteFile(filepath.Join(newDir, "SKILL.md"), []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	oldDir := filepath.Join(dir, "reasonix-fork-guide")
	if err := os.MkdirAll(oldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, "SKILL.md"), []byte("---\nname: reasonix-fork-guide\ndescription: retired\n---\n\nOld.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := InstallToUserDir(dir)
	if err != nil {
		t.Fatalf("InstallToUserDir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(oldDir, "SKILL.md")); err != nil {
		t.Fatal("old dir was removed although the replacement already existed")
	}
	if len(res.Retired) != 0 {
		t.Fatalf("retired = %v, want empty", res.Retired)
	}
	raw, _ := os.ReadFile(filepath.Join(newDir, "SKILL.md"))
	if !strings.Contains(string(raw), "Customized.") {
		t.Fatal("user-edited replacement was overwritten")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

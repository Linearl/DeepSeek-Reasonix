package builtincontent

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"reasonix/internal/fileutil"
)

// ShippedPlaybookNames are the playbooks that ship in the binary (task 116)
// and get materialized as editable user-dir copies. The ll-iteration family
// (task 206-era release prep, 2026-09-21; expanded task 708, 2026-10-10):
// intake/plan/dev/audit-fix/review are local, zcode-collaboration and
// parallel worktree dev require the cross-session collaboration switch.
// ll-fork-guide replaces the builtin-only reasonix-fork-guide (task 430);
// ll-update ships with scripts/switch-version.sh (task 430).
<<<<<<< HEAD
var ShippedPlaybookNames = []string{"deep-research", "data-analytics", "memory-search", "collect_issues", "ll-iteration-intake", "ll-iteration-plan", "ll-iteration-dev", "ll-iteration-audit-fix", "ll-iteration-review", "ll-zcode-collaboration", "ll-fork-guide", "ll-update", "ll-tasklist-management", "react-best-practices", "feature-boundary-planner", "dogfood"}
=======
var ShippedPlaybookNames = []string{"deep-research", "data-analytics", "memory-search", "collect_issues", "ll-iteration-intake", "ll-iteration-plan", "ll-iteration-dev", "ll-iteration-audit-fix", "ll-iteration-review", "ll-zcode-collaboration", "ll-fork-guide", "ll-update", "react-best-practices", "feature-boundary-planner", "dogfood", "rx-ui-acceptance"}
>>>>>>> 9d70d6a42d

// renamedSkills maps retired user-dir skill names to their shipped replacement
// (task 430; parallel-worktree-dev re-pointed to ll-iteration-dev by task 708).
// On install, an old-name directory whose replacement is missing is removed so
// the replacement gets materialized on the same pass. When both are present the
// old directory is left alone — the replacement already works and the residue
// is the user's to keep or delete.
var renamedSkills = map[string]string{
	"reasonix-fork-guide":   "ll-fork-guide",
	"iteration-intake":      "ll-iteration-intake",
	"iteration-planning":    "ll-iteration-plan",
	"parallel-worktree-dev": "ll-iteration-dev",
}

// InstallResult reports one InstallToUserDir pass.
type InstallResult struct {
	Installed []string `json:"installed"`
	Skipped   []string `json:"skipped"`
	Retired   []string `json:"retired,omitempty"`
	Dir       string   `json:"dir"`
}

// InstallToUserDir copies each shipped playbook into destDir/<name>/SKILL.md
// when that file does not already exist. An existing file is left untouched so
// a user's edits survive restarts and re-installs. For rx-ui-acceptance,
// any existing directory is skipped, including an empty one. Missing parent
// directories are created. Returns the names installed and skipped. Before the
// copy pass, retired old-name directories (see renamedSkills) whose
// replacement is missing are removed so the replacement installs in their
// place; their names are reported under Retired.
func InstallToUserDir(destDir string) (InstallResult, error) {
	destDir = strings.TrimSpace(destDir)
	if destDir == "" {
		return InstallResult{}, fmt.Errorf("destination skills dir is required")
	}
	items, err := All()
	if err != nil {
		return InstallResult{}, err
	}
	byName := map[string]SkillMarkdown{}
	for _, sk := range items {
		byName[sk.Name] = sk
	}
	result := InstallResult{Dir: destDir}
	if err := migrateRenamedSkills(destDir, &result); err != nil {
		return result, err
	}
	names := append([]string(nil), ShippedPlaybookNames...)
	sort.Strings(names)
	var tasklistErr error
	for _, name := range names {
		sk, ok := byName[name]
		if !ok {
			continue
		}
		installed, err := installPlaybook(destDir, sk, files)
		if err != nil {
			return result, err
		}
		if installed {
			result.Installed = append(result.Installed, name)
		} else {
			result.Skipped = append(result.Skipped, name)
<<<<<<< HEAD
			if name == "ll-tasklist-management" {
				tasklistErr = checkTasklistScripts(filepath.Dir(target))
			}
			continue
		}
		if name == "ll-tasklist-management" {
			// Report an incomplete copy without blocking unrelated playbooks.
			if tasklistErr = installTasklistBundle(destDir, name); tasklistErr == nil {
				result.Installed = append(result.Installed, name)
			}
			continue
=======
>>>>>>> 9d70d6a42d
		}
	}
	return result, tasklistErr
}

func checkTasklistScripts(dir string) error {
	var missing []string
	for _, script := range []string{"tl.py", "_tl_lock.py"} {
		info, err := os.Stat(filepath.Join(dir, script))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err != nil || !info.Mode().IsRegular() {
			missing = append(missing, script)
		}
	}
	if len(missing) != 0 {
		return fmt.Errorf("incomplete skill %s: missing scripts %s; existing files left untouched", dir, strings.Join(missing, ", "))
	}
	return nil
}

// The scripts and their instructions must come from the same release. Never
// mix them with an old copy, and write the discovery marker SKILL.md last.
func installTasklistBundle(destDir, name string) error {
	dir := filepath.Join(destDir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return fmt.Errorf("incomplete skill %s: directory is not empty but SKILL.md is missing; existing files left untouched", dir)
	}
	for _, file := range []string{"tl.py", "_tl_lock.py", "SKILL.md"} {
		raw, err := files.ReadFile(path.Join(name, file))
		if err != nil {
			return err
		}
		f, err := os.OpenFile(filepath.Join(dir, file), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		_, writeErr := f.Write(raw)
		closeErr := f.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func installPlaybook(destDir string, sk SkillMarkdown, extras fs.ReadFileFS) (installed bool, err error) {
	name := sk.Name
	target := filepath.Join(destDir, name)
	dir := target
	if name == "rx-ui-acceptance" {
		if _, err := os.Lstat(target); err == nil {
			return false, nil
		} else if !os.IsNotExist(err) {
			return false, err
		}
		if err := os.MkdirAll(destDir, 0o755); err != nil {
			return false, err
		}
		// Discovery ignores dot directories, even if interrupted after SKILL.md.
		dir, err = os.MkdirTemp(destDir, "."+name+"-")
		if err != nil {
			return false, err
		}
		defer func() {
			if !installed {
				_ = os.RemoveAll(dir) // Only this attempt's private directory.
			}
		}()
	} else if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err == nil {
		return false, nil
	} else if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(renderSkillFile(sk)), 0o644); err != nil {
		return false, err
	}
	// Materialize every other file shipped inside this skill's embedded
	// subtree (templates/, scripts/, references/): the SKILL.md body
	// references them, so a copy with only SKILL.md ships a broken skill
	// (task 708 — ll-iteration-dev's role cards, plan's SVG template).
	walkErr := fs.WalkDir(extras, name, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || p == path.Join(name, "SKILL.md") {
			return nil
		}
		raw, err := extras.ReadFile(p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, name+"/")
		extraPath := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(extraPath), 0o755); err != nil {
			return err
		}
		return os.WriteFile(extraPath, raw, 0o644)
	})
	if walkErr != nil {
		return false, fmt.Errorf("materialize skill %s extras: %w", name, walkErr)
	}
	if dir != target {
		if err := fileutil.RenameNoReplace(dir, target); err != nil {
			if _, statErr := os.Lstat(target); statErr == nil {
				return false, nil // Another installer or the user created it first.
			}
			return false, err
		}
	}
	return true, nil
}

// migrateRenamedSkills removes a retired old-name skill directory when its
// replacement is not installed yet, so the copy pass below materializes the
// replacement (task 430). Old directories left behind when the replacement
// already exists are reported but never deleted.
func migrateRenamedSkills(destDir string, result *InstallResult) error {
	oldNames := make([]string, 0, len(renamedSkills))
	for oldName := range renamedSkills {
		oldNames = append(oldNames, oldName)
	}
	sort.Strings(oldNames)
	for _, oldName := range oldNames {
		newName := renamedSkills[oldName]
		oldDir := filepath.Join(destDir, oldName)
		if _, err := os.Stat(oldDir); err != nil {
			continue // old name absent: nothing to migrate
		}
		newSkill := filepath.Join(destDir, newName, "SKILL.md")
		if _, err := os.Stat(newSkill); err == nil {
			continue // replacement already installed: leave the residue alone
		}
		if err := os.RemoveAll(oldDir); err != nil {
			return fmt.Errorf("retire old skill dir %s: %w", oldDir, err)
		}
		result.Retired = append(result.Retired, oldName)
	}
	return nil
}

// renderSkillFile rebuilds a SKILL.md from an embedded SkillMarkdown so the
// user copy round-trips through the same frontmatter parser.
func renderSkillFile(sk SkillMarkdown) string {
	var b strings.Builder
	b.WriteString("---\n")
	writeFM := func(k, v string) {
		if strings.TrimSpace(v) == "" {
			return
		}
		b.WriteString(k)
		b.WriteString(": ")
		b.WriteString(v)
		b.WriteByte('\n')
	}
	// Prefer the original frontmatter keys so aliases (runAs vs runas) survive.
	if len(sk.Frontmatter) > 0 {
		keys := make([]string, 0, len(sk.Frontmatter))
		for k := range sk.Frontmatter {
			if k == "name" || k == "description" || k == "body" {
				continue
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		writeFM("name", sk.Name)
		writeFM("description", sk.Description)
		for _, k := range keys {
			writeFM(k, sk.Frontmatter[k])
		}
	} else {
		writeFM("name", sk.Name)
		writeFM("description", sk.Description)
		writeFM("runAs", sk.RunAs)
	}
	b.WriteString("---\n\n")
	b.WriteString(sk.Body)
	if !strings.HasSuffix(sk.Body, "\n") {
		b.WriteByte('\n')
	}
	return b.String()
}

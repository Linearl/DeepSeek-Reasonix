// Package builtincontent holds shipped skill markdown that is embedded into the
// Reasonix binary. Bodies stay out of the system prompt until the skill is
// invoked; only the name+description index line is cache-stable.
package builtincontent

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"reasonix/internal/frontmatter"
)

//go:embed reasonix-guide/SKILL.md
//go:embed ll-fork-guide/SKILL.md
//go:embed deep-research/SKILL.md
//go:embed data-analytics/SKILL.md
//go:embed memory-search/SKILL.md
//go:embed collect_issues/SKILL.md
//go:embed gh-issue-submit/SKILL.md
//go:embed gh-issue-triage/SKILL.md
//go:embed ll-iteration-intake/SKILL.md
//go:embed ll-iteration-plan
//go:embed ll-iteration-dev
//go:embed ll-iteration-audit-fix
//go:embed ll-iteration-review
//go:embed ll-zcode-collaboration
//go:embed ll-update
//go:embed ll-workflow-core
//go:embed ll-cdp-reasonix-debug
//go:embed ll-tasklist-management/SKILL.md ll-tasklist-management/tl.py ll-tasklist-management/_tl_lock.py
//go:embed ll-memory-distill/SKILL.md
//go:embed react-best-practices
//go:embed feature-boundary-planner
//go:embed dogfood
//go:embed desktop-automation
var files embed.FS

// SkillMarkdown is one embedded skill file after frontmatter split.
type SkillMarkdown struct {
	Name        string
	Description string
	RunAs       string // "inline" | "subagent" (and cross-tool aliases handled by caller)
	Context     string
	Agent       string
	Body        string
	Path        string // stable embed path for diagnostics
	Frontmatter map[string]string
}

// LoadReasonixGuide returns the shipped reasonix-guide skill markdown.
func LoadReasonixGuide() (SkillMarkdown, error) {
	return loadSkill("reasonix-guide/SKILL.md")
}

// All loads every embedded SKILL.md under this package: the reasonix guide plus
// the playbooks that ship with the binary (deep-research, data-analytics,
// memory-search). A user installs nothing for these to be available.
func All() ([]SkillMarkdown, error) {
	var out []SkillMarkdown
	err := fs.WalkDir(files, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.EqualFold(path.Base(p), "SKILL.md") {
			return nil
		}
		sk, err := loadSkill(p)
		if err != nil {
			return err
		}
		out = append(out, sk)
		return nil
	})
	return out, err
}

func loadSkill(embedPath string) (SkillMarkdown, error) {
	raw, err := files.ReadFile(embedPath)
	if err != nil {
		return SkillMarkdown{}, err
	}
	return ParseSkillMarkdown(embedPath, string(raw))
}

// ParseSkillMarkdown splits embedded (or test) skill markdown using the same
// frontmatter rules as on-disk skills. It does not expand references/scripts
// (a skill's auxiliary files, e.g. ll-update/scripts/switch-version.sh, are
// only materialized by InstallToUserDir).
func ParseSkillMarkdown(sourcePath, content string) (SkillMarkdown, error) {
	content = strings.TrimPrefix(strings.ReplaceAll(content, "\r\n", "\n"), "\uFEFF")
	fm, body := frontmatter.Split(content)
	name := strings.TrimSpace(fm["name"])
	if name == "" {
		// Fall back to directory name: reasonix-guide/SKILL.md → reasonix-guide
		dir := path.Dir(sourcePath)
		if dir != "" && dir != "." {
			name = path.Base(dir)
		}
	}
	if name == "" {
		return SkillMarkdown{}, fmt.Errorf("embedded skill %s: missing name", sourcePath)
	}
	return SkillMarkdown{
		Name:        name,
		Description: strings.TrimSpace(fm["description"]),
		RunAs:       strings.TrimSpace(fm["runas"]),
		Context:     strings.TrimSpace(fm["context"]),
		Agent:       strings.TrimSpace(fm["agent"]),
		Body:        strings.TrimSpace(body),
		Path:        sourcePath,
		Frontmatter: fm,
	}, nil
}

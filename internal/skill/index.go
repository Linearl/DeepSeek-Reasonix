package skill

import (
	"strings"

	"reasonix/internal/textutil"
)

const missingDescPlaceholder = `(no description — frontmatter is missing a "description:" line; tell the user to add one)`

// indexHeader is the cache-stable invocation policy. The dynamic catalog is
// delivered independently in the latest host-generated session-context.
// tl2624: the `[🧬 subagent]` gate used to read as a weight threshold ("the
// heavy path"); it now states the delegation benefit — the subagent absorbs
// the tool noise and returns only the conclusion — while keeping the
// judgment-based relevance bar, consistent with the main prompt's
// delegation policy.
const indexHeader = "# Skills — playbooks you can invoke\n\n" +
	"The latest host-generated `<session-context>` contains the current one-line skills catalog. Before non-trivial work, scan it: if an untagged (inline) skill is even plausibly relevant to the task, invoke it before continuing instead of pre-judging — loading one imperfect inline skill is cheap. Skills tagged `[🧬 subagent]` are the delegation route: when the task is a multi-file investigation or context-heavy research, dispatching it there keeps this conversation readable and returns only the conclusion — match on genuine relevance, not on weak relevance. Each entry is a built-in or a user-authored playbook. Call `run_skill({ name: \"<skill-name>\", arguments: \"<task>\" })` — `name` is JUST the identifier, NOT the `[🧬 subagent]` tag that follows it. Prefer the dedicated top-level tool when one exists for a built-in subagent skill. Entries tagged `[🧬 subagent]` spawn an isolated subagent — its tool calls and reasoning never enter your context, only its final answer does; use them for context-heavy work (deep exploration, multi-step research) where you only need the conclusion. Untagged skills are inlined: the body becomes a tool result you read and act on directly. The user can also invoke a skill via `/<name>`."

const readOnlyIndexHeader = "# Skills — read-only playbooks you can invoke\n\n" +
	"The latest host-generated `<session-context>` contains the current one-line catalog for this narrow read-only skill surface. Call `read_only_skill({ name: \"<skill-name>\", arguments: \"<task>\" })` — `name` is JUST the identifier, NOT the `[🧬 subagent]` tag. Inline skills are loaded into context. Skills tagged `[🧬 subagent]` run in an isolated ephemeral read-only subagent with only read-only research tools and safe foreground bash; no writes, installers, memory mutation, continuation/fork, background jobs, or writer-capable delegation are available. Read-only nested delegation may be available until max_subagent_depth is reached."

// InvocationPolicyBlock is the stable executor policy without catalog entries.
func InvocationPolicyBlock() string { return indexHeader }

// ReadOnlyInvocationPolicyBlock is the stable planner policy without catalog entries.
func ReadOnlyInvocationPolicyBlock() string { return readOnlyIndexHeader }

// CatalogBlock renders only dynamic names, descriptions, and run tags.
func CatalogBlock(skills []Skill) string { return catalogBlock(skills) }

// ReadOnlyCatalogBlock currently has the same entries as CatalogBlock; the
// planner-specific invocation semantics remain in ReadOnlyInvocationPolicyBlock.
func ReadOnlyCatalogBlock(skills []Skill) string { return catalogBlock(skills) }

// IndexBlock renders the system/tool-result skills listing without attaching it
// to a base prompt. Only names + descriptions (+ a subagent tag) are listed;
// bodies load on demand via run_skill.
func IndexBlock(skills []Skill) string {
	return indexBlockWithHeader(indexHeader, skills)
}

// ReadOnlyIndexBlock renders the same listing with read_only_skill-specific
// invocation guidance for token-economy plan-mode connections.
func ReadOnlyIndexBlock(skills []Skill) string {
	return indexBlockWithHeader(readOnlyIndexHeader, skills)
}

func indexBlockWithHeader(header string, skills []Skill) string {
	catalog := catalogBlock(skills)
	if catalog == "" {
		return ""
	}
	return header + "\n\n" + catalog
}

func catalogBlock(skills []Skill) string {
	if len(skills) == 0 {
		return ""
	}
	lines := make([]string, 0, len(skills))
	for _, sk := range skills {
		// Manual-invocation skills (e.g. user-authored subagent profiles) stay
		// invocable by name (/<name>, run_skill) but must never enter the
		// session-context catalog the model scans for candidates on its own
		// initiative.
		if sk.Invocation == "manual" {
			continue
		}
		lines = append(lines, indexLine(sk))
	}
	if len(lines) == 0 {
		return ""
	}
	// Task 1224 phase 2: the former 4000-rune cap (rows silently cut past it —
	// the same capability-visibility failure as the directory's 64KB cap) is
	// retired; every enabled skill renders. The catalog carries one line per
	// skill, so growth stays linear and small next to the conversation.
	return "```\n" + strings.Join(lines, "\n") + "\n```"
}

// ApplyIndex appends the skills index to basePrompt, or returns it unchanged
// when there are no skills. Only names + descriptions (+ a subagent tag) are
// listed; bodies load on demand via run_skill.
func ApplyIndex(basePrompt string, skills []Skill) string {
	block := IndexBlock(skills)
	if block == "" {
		return basePrompt
	}
	return basePrompt + "\n\n" + block
}

// indexLine renders one skill as "- name [tag] — description", clipped to a
// stable width. The subagent tag goes after the name so a model copying the line
// into run_skill's `name` arg still yields a clean identifier.
func indexLine(sk Skill) string {
	desc := strings.TrimSpace(strings.ReplaceAll(sk.Description, "\n", " "))
	if desc == "" {
		desc = missingDescPlaceholder
	}
	tag := ""
	if sk.RunAs == RunSubagent {
		tag = " [🧬 subagent]"
	}
	max := 130 - len([]rune(sk.Name)) - len([]rune(tag))
	clipped := clipRunes(desc, max)
	if clipped == "" {
		return "- " + sk.Name + tag
	}
	return "- " + sk.Name + tag + " — " + clipped
}

// clipRunes preserves the historical name but clips by grapheme clusters so
// combined emoji and other user-visible characters stay intact.
func clipRunes(s string, max int) string {
	return textutil.ClipGraphemes(s, max, "…")
}

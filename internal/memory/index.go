// The provider-visible memory index: scope-qualified references for every
// active fact, override annotations for shadowed global guidance.
package memory

import (
	"fmt"
	"sort"
	"strings"
)

// Index returns the provider-visible index that loads into the cached
// prefix: every active fact from both scopes with a scope-qualified
// reference, shadowed global facts annotated rather than hidden — the index
// agrees with the project-over-global rule recall enforces (#7995). The
// per-directory MEMORY.md files keep their unqualified format.
func (s Store) Index() string {
	return s.IndexFrom(s.ListAll())
}

// IndexFrom renders the same index over a pool the caller already read
// (tl1193: Load derives guidance, index, and recall from one listing).
// IndexFrom takes ownership of the slice's ordering: callers must not rely on
// `all` keeping its input order after the call.
func (s Store) IndexFrom(all []Memory) string {
	memories := all
	if len(memories) == 0 {
		return ""
	}
	shadowed := map[string]string{} // global fact ID -> winning project reference
	for _, o := range FindOverrides(memories) {
		shadowed[o.Global.ID] = providerMemoryReference(o.Project)
	}
	sort.SliceStable(memories, func(i, j int) bool {
		if memories[i].Name != memories[j].Name {
			return memories[i].Name < memories[j].Name
		}
		return NormalizeFactScope(string(memories[i].Scope)) == FactScopeProject
	})
	var b strings.Builder
	seen := map[string]bool{} // collapse legacy migration duplicates (same qualified ref)
	for _, memory := range memories {
		if ref := providerMemoryReference(memory); seen[ref] {
			continue
		} else {
			seen[ref] = true
		}
		b.WriteString(renderQualifiedIndexLine(memory))
		if winner, ok := shadowed[memory.ID]; ok &&
			NormalizeFactScope(string(memory.Scope)) == FactScopeGlobal {
			b.WriteString(" (overridden by " + winner + ")")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// renderQualifiedIndexLine is the provider-index variant of renderIndexLine:
// the link is the scope-qualified reference every memory tool accepts, so a
// name collision across scopes can never be misread. The description rides
// the injected line's InjectionDescriptionRunes cap (tl2452): Set.Index feeds
// the legacy verbatim injection path, so an uncapped description here would
// bypass the injected line's 150-rune bound on any Set built without Load.
func renderQualifiedIndexLine(m Memory) string {
	marker := ""
	if ResolveActivation(m) == ActivationPinned {
		marker = " pinned"
	}
	ref := providerMemoryReference(m)
	return fmt.Sprintf("- [%s](%s) — [%s/%s%s] %s",
		displayTitle(m.Title, m.Name), ref,
		NormalizeFactScope(string(m.Scope)), NormalizeType(string(m.Type)), marker,
		truncateRunes(oneLine(m.Description), InjectionDescriptionRunes))
}

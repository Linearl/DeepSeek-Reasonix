package agent

import (
	"fmt"
	"strings"
)

// declineCapabilityIDs merges the single id and the batch list into a stable,
// deduplicated order (single id first), so one call can dismiss many
// candidates the capability route listed for the turn. Every id is sanitized
// (task 975) so a control-character-battered id still matches the ledger key
// it is supposed to mark declined.
func declineCapabilityIDs(id string, batch []string) []string {
	// Avoid len(batch)+1 overflow on 32-bit builds. At most one extra id may grow the slice.
	candidates := make([]string, 0, len(batch))
	if cleaned, _ := sanitizeCapabilityID(id); cleaned != "" {
		candidates = append(candidates, cleaned)
	}
	candidates = append(candidates, batch...)
	seen := make(map[string]struct{}, len(candidates))
	out := candidates[:0]
	for _, candidate := range candidates {
		candidate, _ = sanitizeCapabilityID(candidate)
		if candidate == "" {
			continue
		}
		if _, ok := seen[candidate]; ok {
			continue
		}
		seen[candidate] = struct{}{}
		out = append(out, candidate)
	}
	return out
}

// declineResultText keeps the single-id wording byte-compatible with the
// pre-batch tool result and summarizes batches compactly.
func declineResultText(ids []string, reason string) string {
	if len(ids) == 1 {
		return fmt.Sprintf("declined capability %s: %s", ids[0], reason)
	}
	return fmt.Sprintf("declined %d capabilities (%s): %s", len(ids), strings.Join(ids, ", "), reason)
}

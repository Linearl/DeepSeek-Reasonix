package evidence

import (
	"fmt"
	"strings"
)

// tl2444 (D): a rejected todo_write carries this authoritative full table —
// every item's step_id/status/metadata plus rebuild guidance — so the client
// self-heals by re-sending ops (or one wholesale todos rewrite) with zero
// manual reconstruction. Ids render via VisibleStepID (tl1553: control
// characters show as escapes, display==storage), quoted manually so the
// visible escapes stay single-escaped.
func TodoAuthoritativeTable(todos []TodoItem) string {
	if len(todos) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(" Authoritative current plan (step_id+status are the identity — copy verbatim; repair by re-sending ops against these step_ids, or one wholesale todos rewrite of the same items):")
	for i, item := range todos {
		fmt.Fprintf(&b, " [%d]", i+1)
		if id := strings.TrimSpace(VisibleStepID(item.StepID)); id != "" {
			fmt.Fprintf(&b, " step_id=\"%s\"", id)
		}
		fmt.Fprintf(&b, " status=%s", todoStatus(item.Status))
		if item.Level != 0 {
			fmt.Fprintf(&b, " level=%d", item.Level)
		}
		if pid := strings.TrimSpace(VisibleStepID(item.ParentID)); pid != "" {
			fmt.Fprintf(&b, " parent_id=\"%s\"", pid)
		}
		if item.Running {
			b.WriteString(" running=true")
		}
		fmt.Fprintf(&b, " content=%q;", item.Content)
	}
	return b.String()
}

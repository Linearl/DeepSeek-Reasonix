package tool

import (
	"fmt"
	"strings"
)

// tl2328 (issue#128): the structured recovery JSON (ModelFacing) is directly
// consumable by strong models, but issue#128 shows a weak model escaping the
// same rejection only by trial and error — the one-clause guidance names a
// rule, not an action sequence. Evidence-family rejections therefore carry a
// numbered natural-language sequence alongside the JSON: the JSON stays
// untouched for strong models; the steps are what a weak model can follow
// literally. Pure message decoration — no gate verdict, budget, or
// allowed_recovery semantics change.

// StepRecovery renders the shared numbered block. The "recovery steps:"
// header plus "\n<n>. " numbering is the contract the tl2328 regression tests
// lock; a rejection that loses the block fails them.
func StepRecovery(steps ...string) string {
	var b strings.Builder
	b.WriteString("recovery steps:")
	for i, s := range steps {
		fmt.Fprintf(&b, "\n%d. %s", i+1, s)
	}
	return b.String()
}

// RereadRecoverySteps is the shared 1-2-3 for a write blocked pending a fresh
// read of path (read evidence missing or stale): read again, rebuild the call
// from what the read returned, resend the corrected call. Same-turn reads
// count as evidence (tl1892 state gate), so step 1 names the same-batch
// shortcut. Step 3 glosses source_token at its first appearance — the term
// issue#128's model could not map to an action — and, tl2418 R2, states the
// cite/omit condition: a token only helps when that single read covered every
// line the write replaces; a multi-range write recovers faster by omitting it
// and letting the host check against every window read this turn.
func RereadRecoverySteps(path string) string {
	return StepRecovery(
		fmt.Sprintf("call read_file on %s to load its current content — your previous read is out of date (a read recorded earlier in this turn counts as evidence, even one earlier in this same tool batch)", path),
		"rebuild the call from what that read_file returned — do not reuse your previous argument values",
		"re-send the corrected call after the read result has returned; if it accepts source_token, copy the value printed in the [source_token r_xxxxxxxx] line at the end of that read_file result — source_token is the receipt string the host prints at the end of every read_file result; cite it only when that single read covered every line the write replaces, otherwise omit source_token and the host checks the write against every window you read this turn",
	)
}

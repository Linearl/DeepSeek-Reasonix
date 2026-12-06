package main

import (
	"errors"

)

// errConsolidationMainNotCovered mirrors agent.ErrMainNotCoveredByWinner for
// the desktop: the fullest recovery copy does not contain the whole current
// main transcript, so the swap was refused to avoid hiding main-only turns.
var errConsolidationMainNotCovered = errors.New("the fullest recovery copy does not contain the current main transcript; nothing was merged")











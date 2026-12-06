package main

import (
)

// Task 889: in-flight record of one EffortForTab read — the 639 breakdown
// line only lands when a read COMPLETES (field samples: 133s/261s after the
// 2s cap, or never), so the timeout warn line carries this trail instead:
// which step the read entered, when, and its age right now. Observation
// only; a mark with no registered trail is a no-op, so non-EffortForTab
// callers (SetEffort, /effort, session flows) never write.
// effortPhaseTrailCap bounds one trail's events (an attempt walks ~8 phases;
// the cap only guarantees bounded memory if a future edit adds chatty marks).
const effortPhaseTrailCap = 12













package main

import (
	"reasonix/desktop/internal/desktop/appstate"
	"strconv"
	"strings"
	"time"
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

// beginEffortReadPhase registers one attempt's trail (starting with "start",
// so a timeout before any phase mark still renders) and returns its token.
func (a *App) beginEffortReadPhase(tabID string) uint64 {
	a.effortPhase.Mu.Lock()
	defer a.effortPhase.Mu.Unlock()
	if a.effortPhase.Trails == nil {
		a.effortPhase.Trails = map[string]*appstate.EffortPhaseTrail{}
	}
	a.effortPhase.Gen++
	tr := &appstate.EffortPhaseTrail{
		Gen:    a.effortPhase.Gen,
		Events: []appstate.EffortPhaseEvent{{Phase: "start", At: time.Now()}},
	}
	a.effortPhase.Trails[tabID] = tr
	return tr.Gen
}

// finishEffortReadPhase drops the attempt's trail when gen still owns it —
// after completion the breakdown line already has the full segment times.
func (a *App) finishEffortReadPhase(tabID string, gen uint64) {
	a.effortPhase.Mu.Lock()
	defer a.effortPhase.Mu.Unlock()
	if tr := a.effortPhase.Trails[tabID]; tr != nil && tr.Gen == gen {
		delete(a.effortPhase.Trails, tabID)
	}
}

// effortPhaseMark appends one phase transition; no registered trail means
// no-op (a read not launched through EffortForTab, or one already finished).
func (a *App) effortPhaseMark(tabID, phase string) {
	a.effortPhase.Mu.Lock()
	defer a.effortPhase.Mu.Unlock()
	tr := a.effortPhase.Trails[tabID]
	if tr == nil {
		return
	}
	tr.Events = append(tr.Events, appstate.EffortPhaseEvent{Phase: phase, At: time.Now()})
	if len(tr.Events) > effortPhaseTrailCap {
		tr.Events = append([]appstate.EffortPhaseEvent(nil), tr.Events[len(tr.Events)-effortPhaseTrailCap:]...)
	}
}

// markEffortReadTimedOut flags the attempt (generation-checked) so its
// eventual breakdown line emits after_timeout=true and pairs with the warn.
func (a *App) markEffortReadTimedOut(tabID string, gen uint64) {
	a.effortPhase.Mu.Lock()
	defer a.effortPhase.Mu.Unlock()
	if tr := a.effortPhase.Trails[tabID]; tr != nil && tr.Gen == gen {
		tr.TimedOut = true
	}
}

// effortReadAfterTimeout reports whether the in-flight read for tabID has
// blown its cap so far (read right before the breakdown line is emitted).
func (a *App) effortReadAfterTimeout(tabID string) bool {
	a.effortPhase.Mu.Lock()
	defer a.effortPhase.Mu.Unlock()
	tr := a.effortPhase.Trails[tabID]
	return tr != nil && tr.TimedOut
}

// effortPhaseTrailString renders the trail for the timeout warn line:
// "start=2ms reconcile=1838ms snapshot.load=14ms" — each entry owns the time
// until the next, the last reports its current age. "" when gen no longer
// owns the tab's trail (a newer attempt replaced it): no attribution beats
// the wrong attempt's.
func (a *App) effortPhaseTrailString(tabID string, gen uint64) string {
	a.effortPhase.Mu.Lock()
	tr := a.effortPhase.Trails[tabID]
	if tr == nil || tr.Gen != gen || len(tr.Events) == 0 {
		a.effortPhase.Mu.Unlock()
		return ""
	}
	events := append([]appstate.EffortPhaseEvent(nil), tr.Events...)
	a.effortPhase.Mu.Unlock()
	now := time.Now()
	var b strings.Builder
	for i, ev := range events {
		if i > 0 {
			b.WriteByte(' ')
		}
		end := now
		if i+1 < len(events) {
			end = events[i+1].At
		}
		owned := end.Sub(ev.At)
		if owned < 0 {
			owned = 0
		}
		b.WriteString(ev.Phase)
		b.WriteByte('=')
		b.WriteString(strconv.FormatInt(owned.Milliseconds(), 10))
		b.WriteString("ms")
	}
	return b.String()
}

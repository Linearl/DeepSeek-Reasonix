package main

import (
	"unicode/utf8"

)

// Task 991: background-tab ask awareness. An ask that lands while its tab is
// not the active one is invisible to the user — the panel is mounted in a
// hidden tab, so every interaction signal (hover, selection, takeover) is
// unproducible and the autopilot auto-decide fires "out of nowhere". The sink
// that already routes the wire event also judged the tab's background state
// (it holds both the tabID and the app), and fires one runtime notification
// the frontend turns into a bottom-right reminder toast. The toast's lifetime
// rides the same askWaitFor() value the backend timer uses (Ask.AutoDecideWaitMs),
// so it expires with the decision instead of racing a copy of the window.

// askBackgroundNoticeEvent is the runtime channel the reminder toast listens
// on. Distinct from the agent event channel: this is a UI hint, not session
// state, and must not enter the per-tab reducer.
const askBackgroundNoticeEvent = "ask:background"

// AskBackgroundNotice is the toast payload for one background-tab ask. waitMs
// is the armed auto-decide window (0 = attended ask, toast persists until
// answered or dismissed); summary is the first question, clipped, so the
// toast can say what is being asked without the user switching tabs first.
type AskBackgroundNotice struct {
	TabID   string `json:"tabId"`
	AskID   string `json:"askId"`
	WaitMs  int64  `json:"waitMs"`
	Summary string `json:"summary"`
}



// clipAskSummary bounds the toast's question text: short enough for one or
// two lines, rune-safe (a mid-rune cut would render a replacement char).
func clipAskSummary(s string) string {
	const max = 120
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max]) + "…"
}



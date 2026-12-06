package main

// EditAndResendView is the tl1544 bridge result: OK plus the fork path and the
// refreshed tab meta (the same shape CommitRewindForTab returns, minus the
// rewind planner surface the atomic orchestration does not expose).
type EditAndResendView struct {
	OK     bool     `json:"ok"`
	Error  string   `json:"error,omitempty"`
	Branch string   `json:"branch,omitempty"`
	TabID  string   `json:"tabId,omitempty"`
	Tab    *TabMeta `json:"tab,omitempty"`
}



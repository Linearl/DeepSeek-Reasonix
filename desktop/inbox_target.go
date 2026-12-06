package main

import (

)

// InboxTargetView fences follow-ups across both local replacement and remote
// selection changes. It is process-local and never written to the inbox ledger.
type InboxTargetView struct {
	TabID       string `json:"tabId"`
	SessionPath string `json:"sessionPath"`
	Generation  uint64 `json:"generation"`
	Selection   uint64 `json:"selection"`
	Remote      bool   `json:"remote"`
	HostID      string `json:"hostId,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
}









func inboxNotSubmitted(err error) error {
	return &inboxCodedError{code: "inbox_not_submitted", cause: err}
}



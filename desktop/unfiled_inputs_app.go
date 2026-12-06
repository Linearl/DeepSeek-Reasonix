package main

import (
)

// UnfiledInputView is one checkpoint-recovered prompt that never entered the
// transcript (task 1023 phase 0). Strictly read-only: the desktop only reads
// the reconciliation result and renders it; marking an entry handled is
// frontend-local state and never writes the transcript or the event log.
type UnfiledInputView struct {
	Turn     int    `json:"turn"`
	MsgIndex int    `json:"msgIndex"`
	Time     int64  `json:"time"` // unix milliseconds; 0 when the checkpoint predates timestamps
	Prompt   string `json:"prompt"`
	// AnchorIndex is the transcript position the input belongs at (the
	// checkpoint's msgIndex — recorded before the user message is appended).
	AnchorIndex int `json:"anchorIndex"`
	// AnchorMessageId is the ID of the message currently at AnchorIndex, when
	// in range; the transcript inserts the recovered card before that message.
	AnchorMessageId string `json:"anchorMessageId,omitempty"`
	// Class is the tl1372 gap classification: empty (or "unfiled") = never
	// reached the conversation; "pending_recovery" = the text lives in a
	// recovery fork of the same topic (CAS-refused stale runtime), reported
	// under its own banner copy instead of the never-filed alarm. Only set
	// when the A2 experiment flag is on — default keeps the single bucket
	// with no field on the wire.
	Class string `json:"class,omitempty"`
}





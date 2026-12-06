package main

import (
)

// tl1479 — the capsule's bash output detail reads its data here. The agent's
// tail path (jobs.Manager.OutputForSession, bash_output) is incremental and
// consuming; the UI gets a separate non-consuming snapshot instead so the two
// readers never fight over the same cursor.

// JobOutputView is one background job's recent output for the capsule's
// output detail. Text is the bounded tail snapshot the jobs manager serves
// (64KiB, server-side) — the frontend never re-ships a multi-megabyte
// artifact. Found is false when the id is unknown (the job ended and left the
// manager, or the tab has no controller).
type JobOutputView struct {
	Text   string `json:"text"`
	Status string `json:"status"`
	Found  bool   `json:"found"`
}



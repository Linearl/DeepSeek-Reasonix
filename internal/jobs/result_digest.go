package jobs

import (
	"strings"
	"unicode/utf8"
)

// resultDigestLimit caps the completion-note digest; runes keep the cut
// UTF-8-safe for CJK output.
const resultDigestLimit = 400

// taskFailureNoteMaxBytes caps the subagent failure handback embedded in a
// background completion note. Subagent failure handbacks already cap partial
// prose at 12 KiB in internal/agent; this is an outer safety bound so an
// unusually large failure output cannot flood the parent's <background-jobs>
// block.
const taskFailureNoteMaxBytes = 16 * 1024

// resultDigestOf extracts a short leading excerpt of a finished job's result
// for the completion note. Only successful jobs carry a digest — failed task
// jobs carry their structured failure handback via failureNoteBody instead.
func resultDigestOf(st Status, result string) string {
	if st != Done || strings.TrimSpace(result) == "" {
		return ""
	}
	trimmed := strings.TrimSpace(result)
	runes := []rune(trimmed)
	if len(runes) > resultDigestLimit {
		trimmed = string(runes[:resultDigestLimit]) + "…"
	}
	// Collapse newlines so the note stays a single readable line.
	return strings.ReplaceAll(trimmed, "\n", " ")
}

// resultDigest returns the completion-note digest for a finished job. The
// terminal status is passed in because the job's own status is published only
// after recordCompletion has queued the note (fork Phase 1b, #9522).
func (j *Job) resultDigest(st Status) string {
	if j == nil {
		return ""
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return resultDigestOf(st, j.result)
}

// failureNoteBody reads the terminal output of a failed or killed background
// task job (from memory, persisted artifact file, or tail buffer) while
// preserving multi-line indentation so the subagent hand-back frame stays
// intact inside the parent's <background-jobs> notification.
func (j *Job) failureNoteBody(st Status) string {
	if j == nil || j.Kind != "task" || (st != Failed && st != Killed) {
		return ""
	}
	j.mu.Lock()
	text := j.result
	if text == "" && j.artifactPath != "" {
		text = j.readArtifactAllLocked()
	}
	if text == "" {
		text = string(j.tail)
	}
	j.mu.Unlock()
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	if len(trimmed) > taskFailureNoteMaxBytes {
		cut := taskFailureNoteMaxBytes
		for cut > 0 && !utf8.RuneStart(trimmed[cut]) {
			cut--
		}
		trimmed = strings.TrimRight(trimmed[:cut], "\n") + "\n…[notification truncated; inspect full job output with wait or bash_output]"
	}
	return trimmed
}

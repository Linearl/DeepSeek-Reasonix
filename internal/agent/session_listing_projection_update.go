package agent

import (
	"fmt"
	"strings"
)

// UpdateSessionListingProjectionIfCurrent publishes counts decoded from one
// persisted transcript generation. It rechecks both the transcript digest and
// its sidecar identity while holding the save lock, so an autosave that landed
// after the caller's decode cannot receive the stale projection.
func UpdateSessionListingProjectionIfCurrent(sessionPath, model, preview string, turns int, markActivity bool, expected PersistedState) (bool, error) {
	return updateSessionListingProjectionIfCurrent(sessionPath, model, preview, turns, markActivity, expected, nil, false)
}

// UpdateOwnedSessionListingProjectionIfCurrent also fences the runtime that
// saved the transcript. Model-only changes need not change its digest, so the
// transcript CAS alone cannot reject a retired runtime's delayed publication.
func UpdateOwnedSessionListingProjectionIfCurrent(sessionPath, model, preview string, turns int, markActivity bool, expected PersistedState, authority *SessionWriteAuthority) (bool, error) {
	return updateSessionListingProjectionIfCurrent(sessionPath, model, preview, turns, markActivity, expected, authority, true)
}

func updateSessionListingProjectionIfCurrent(sessionPath, model, preview string, turns int, markActivity bool, expected PersistedState, authority *SessionWriteAuthority, requireAuthority bool) (bool, error) {
	if strings.TrimSpace(sessionPath) == "" {
		return false, fmt.Errorf("empty session path")
	}
	// 946: bounded in-process wait; a wedged holder makes the publication
	// decline (false, ErrSessionFileLockHeld) instead of queueing forever —
	// the projection is advisory and the next turn-end republishes.
	unlockSave, err := lockSessionSavePath(sessionPath, "projection")
	if err != nil {
		return false, err
	}
	defer unlockSave()
	unlockFile, err := lockSessionFile(sessionPath)
	if err != nil {
		return false, fmt.Errorf("lock session file: %w", err)
	}
	defer unlockFile()
	// tl2132 (tl885 同族复发): the generation CAS reads the CAS ledger instead
	// of re-decoding the whole transcript. The save path records the transcript
	// digest into the ledger atomically with the transcript bytes inside this
	// same save-path lock window (recordSessionContentRevision runs under the
	// mutex every save holds), so under this lock the ledger digest IS the
	// on-disk transcript identity. The previous form paid a full
	// O(messages) decode here on every turn-end and every navigation (measured
	// 819ms per call on the 2042-message incident session, desktop.log
	// 2026-12-09 10:07) while holding the exclusive lock readers queue on —
	// chained turn-ends starved tab-switch loads into the 60s frontend
	// timeout. Legacy sessions without a recorded ledger digest keep the
	// decode-based fallback below.
	revision, ledgerDigest, err := sessionContentRevision(sessionPath)
	if err != nil {
		return false, err
	}
	if ledgerDigest == "" {
		// No ledger digest recorded (legacy checkpoint): keep the decode-based
		// generation check exactly as before.
		_, current, _, err := loadSessionDisplayMessagesUnlocked(sessionPath)
		if err != nil {
			return false, err
		}
		if current.DigestHex != expected.DigestHex || current.RevisionKnown != expected.RevisionKnown ||
			current.RevisionKnown && current.Revision != expected.Revision {
			return false, nil
		}
	} else if !expected.RevisionKnown || expected.Revision != revision || expected.DigestHex != ledgerDigest {
		// Ledger-backed CAS: same triple the decode produced, at O(1).
		return false, nil
	}

	unlockMeta, err := LockSessionMetaPath(sessionPath)
	if err != nil {
		return false, err
	}
	defer unlockMeta()
	if requireAuthority {
		unlockAuthority, err := authority.lockCurrentLease(sessionPath)
		if err != nil {
			return false, err
		}
		defer unlockAuthority()
	}
	meta, err := ensureBranchMetaUnlocked(sessionPath)
	if err != nil {
		return false, err
	}
	digest := strings.TrimSpace(meta.ContentDigest)
	if expected.RevisionKnown {
		if meta.Revision != expected.Revision || digest != expected.DigestHex {
			return false, nil
		}
	} else if meta.Revision != 0 || digest != "" {
		return false, nil
	}
	if strings.TrimSpace(model) != "" {
		meta.Model = strings.TrimSpace(model)
	}
	meta.Preview = preview
	meta.Turns = turns
	meta.SchemaVersion = BranchMetaCountsVersion
	stampSessionListingProjection(&meta)
	if err := saveBranchMeta(sessionPath, meta, markActivity); err != nil {
		return false, err
	}
	return true, nil
}

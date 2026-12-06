package session

// 迁移自根（tl2011 波2 S3a 纯叶簇：catalog 恢复可见性判读）；分层归属=域服务。

import (
	"strings"

	"reasonix/internal/sessioncatalog"
)

func RecoveryOnlyHasContent(sessions []sessioncatalog.SessionRecord) bool {
	for _, session := range sessions {
		if session.Turns > 0 || strings.TrimSpace(session.Preview) != "" {
			return true
		}
	}
	return false
}

func RecoveryOnlyRepresentative(sessions []sessioncatalog.SessionRecord) sessioncatalog.SessionRecord {
	if len(sessions) == 0 {
		return sessioncatalog.SessionRecord{}
	}
	if canonical := sessioncatalog.CanonicalSessionPathForTopic(sessions, ""); strings.TrimSpace(canonical) != "" {
		for _, session := range sessions {
			if session.Path == canonical {
				return session
			}
		}
	}
	best := sessions[0]
	for _, candidate := range sessions[1:] {
		if candidate.Turns != best.Turns {
			if candidate.Turns > best.Turns {
				best = candidate
			}
			continue
		}
		if candidate.LastActivityAt != best.LastActivityAt {
			if candidate.LastActivityAt > best.LastActivityAt {
				best = candidate
			}
			continue
		}
		if candidate.Path < best.Path {
			best = candidate
		}
	}
	return best
}

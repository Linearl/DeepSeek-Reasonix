// Package crashtext holds the crash/diagnostics report text hygiene helpers:
// path scrubbing, secret redaction and field clipping. It was sunk out of the
// desktop root package by tl1942 batch A because the shell-layer domains
// (startup/webview/window diagnostics) need it while no longer being allowed to
// reach package-main symbols. Semantics are unchanged; the main package keeps
// thin same-name aliases (crash_app.go) so callers outside batch A are untouched.
package crashtext

import (
	"regexp"
	"strings"
)

var (
	userPathSegment       = regexp.MustCompile(`(?i)([A-Z]:\\Users\\|/(?:home|Users)/)[^/\\:\s"']+`)
	emailPattern          = regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b`)
	secretKeyValuePattern = regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|refresh[_-]?token|id[_-]?token|authorization|secret|password|passwd|pwd|token)\b\s*[:=]\s*(?:Bearer\s+)?['"]?[^'"\s,;]+['"]?`)
	bearerTokenPattern    = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{16,}`)
	explicitKeyPattern    = regexp.MustCompile(`\b(?:sk|rk)-(?:proj-)?[A-Za-z0-9_-]{16,}\b`)
	envIdentifierPattern  = regexp.MustCompile(`\b[A-Z][A-Z0-9_]*(?:API[_-]?KEY|ACCESS[_-]?KEY|PRIVATE[_-]?KEY|SECRET|TOKEN|PASSWORD|PASSWD|PWD)[A-Z0-9_]*\b`)
	jwtPattern            = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b`)
	longHexPattern        = regexp.MustCompile(`\b[0-9a-fA-F]{32,}\b`)
	longBase64Pattern     = regexp.MustCompile(`[A-Za-z0-9+/]{40,}={0,2}`)
	longBase64URLPattern  = regexp.MustCompile(`\b[A-Za-z0-9_-]{48,}\b`)
)

// LooksLikeEncodedToken applies the issue #43 frame-name allowance (task 735):
// a 40+/48+ character run of base64-alphabet characters is only treated as an
// encoded secret when it carries at least one digit (+ "/" or "+" for the
// standard alphabet). Real encodings of binary data essentially always do —
// a no-digit run has probability ~(26/64)^len — while source identifiers are
// the opposite: `commitPassiveUnmountEffectsInsideOfDeletedTree` is 46 plain
// letters and used to be swallowed into "[redacted-token]_begin", erasing the
// top frames of every long-task report. Pure-letter runs now pass through.
func LooksLikeEncodedToken(standardAlphabet bool, value string) bool {
	if standardAlphabet {
		return strings.ContainsAny(value, "0123456789+/")
	}
	return strings.ContainsAny(value, "0123456789")
}

// ScrubUserPaths replaces user home directory runs with a user-neutral stub.
func ScrubUserPaths(s string) string {
	return userPathSegment.ReplaceAllString(s, "${1}_")
}

// ScrubSensitiveText redacts emails, bearer tokens, key=value secrets, env
// identifier names, JWTs, long hex and base64-looking token runs.
func ScrubSensitiveText(s string) string {
	s = ScrubUserPaths(s)
	s = emailPattern.ReplaceAllString(s, "[redacted-email]")
	s = bearerTokenPattern.ReplaceAllString(s, "Bearer [redacted]")
	s = secretKeyValuePattern.ReplaceAllString(s, "${1}=[redacted]")
	s = envIdentifierPattern.ReplaceAllString(s, "[redacted-env]")
	s = jwtPattern.ReplaceAllString(s, "[redacted-jwt]")
	s = explicitKeyPattern.ReplaceAllString(s, "[redacted-key]")
	s = longHexPattern.ReplaceAllString(s, "[redacted-hex]")
	s = longBase64Pattern.ReplaceAllStringFunc(s, func(match string) string {
		if LooksLikeEncodedToken(true, match) {
			return "[redacted-token]"
		}
		return match
	})
	s = longBase64URLPattern.ReplaceAllStringFunc(s, func(match string) string {
		if LooksLikeEncodedToken(false, match) {
			return "[redacted-token]"
		}
		return match
	})
	return s
}

// Clip hard-truncates s to max bytes.
func Clip(s string, max int) string {
	if len(s) > max {
		return s[:max]
	}
	return s
}

// SanitizeField trims, scrubs user paths and clips to max.
func SanitizeField(s string, max int) string {
	return Clip(ScrubUserPaths(strings.TrimSpace(s)), max)
}

// SanitizeText trims, fully redacts sensitive content and clips to max.
func SanitizeText(s string, max int) string {
	return Clip(strings.TrimSpace(ScrubSensitiveText(s)), max)
}

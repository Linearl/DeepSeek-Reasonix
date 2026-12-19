// Package obsredact carries the tl1980 observation-exit sanitization layer:
// every line that reaches an observation surface (desktop.log,
// desktop-alerts.log, per-project serve.log) passes through Redact so
// credential-shaped values and user-identifying path components never land in
// the observability plane (tl1979's red line only covered span lines; this
// generalizes it to the whole log exit).
//
// Design shape: pattern-based substitution at the io.Writer boundary rather
// than at each emit site — one choke point per surface, zero call-site churn,
// and it also covers std "log" package output and panic text that bypass slog
// attributes. Line-scoped buffering keeps multi-Write chunks from splitting a
// rule match (serve stderr pipe chunks are arbitrary); overlong lines are
// dropped with a placeholder instead of passing through raw, so the boundary
// holds even for pathological output.
//
// Frequency discipline: rules run only when a cheap trigger substring hits;
// ordinary turn-trace/feature lines pay one strings.Contains scan per rule
// trigger set. Non-goals: no retrofit of bytes already on disk (rotation
// ages them out); no structured-field awareness (slog renders before us);
// not a general DLP — the rule list targets the observation plane's actual
// exposure (credentials in provider/tool diagnostics, Windows/POSIX user
// paths).
package obsredact

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"sync"
)

// maxBufferedLine caps the carry-over buffer for an unfinished line. A line
// longer than this is dropped (placeholder written) rather than flushed raw —
// the redaction boundary must never pass bytes through unexamined.
const maxBufferedLine = 1 << 20 // 1 MiB

// rule is one redaction pattern. name identifies it in tests and docs.
type rule struct {
	name string
	re   *regexp.Regexp
	// repl is the replacement template ($1 keeps a structural prefix where
	// that preserves diagnostic value, e.g. the drive portion of a path).
	repl string
}

// rules — the whole list, in application order. Keep it short and auditable;
// each entry names its class. Order matters only for readability: credential
// shapes first, then key=value pairs, then paths (paths last so an already
// redacted value inside a path cannot re-match oddly).
var rules = []rule{
	// Bearer/Authorization scheme values (provider HTTP diagnostics).
	{"bearer", regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{12,}`), "Bearer [redacted]"},
	// OpenAI-style project keys (sk-…, sk-proj-…).
	{"openai-key", regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{16,}\b`), "sk-[redacted]"},
	// GitHub token family (ghp_/gho_/ghu_/ghs_/ghr_/github_pat_).
	{"github-token", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{16,}|github_pat_[A-Za-z0-9_]{20,})\b`), "[redacted-gh-token]"},
	// AWS access key id.
	{"aws-key", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`), "[redacted-aws-key]"},
	// Google API key.
	{"gcp-key", regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{30,}\b`), "[redacted-gcp-key]"},
	// JWT three-segment shape.
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}\b`), "[redacted-jwt]"},
	// Basic auth header value (base64 blob after the scheme).
	{"basic-auth", regexp.MustCompile(`(?i)\bbasic\s+[A-Za-z0-9+/=]{12,}`), "Basic [redacted]"},
	// key=value / key: value pairs carrying secret-ish keys. The value class
	// stops at whitespace and common delimiters (parentheses included so an
	// annotation like "password= (unset)" never counts as a value); 6+ chars
	// keeps short empty-value markers untouched.
	{"kv-secret", regexp.MustCompile(`(?i)\b(api[_-]?key|apikey|client[_-]?secret|access[_-]?token|refresh[_-]?token|session[_-]?token|auth[_-]?token|token|secret|password|passwd|pwd|credential[s]?|authorization)["']?\s*[=:]\s*["']?[^\s"',;}\\(){}\]]{6,}`), "${1}=[redacted]"},
	// Windows user-profile paths: keep the drive+Users structure, drop the
	// account name (covers C:\Users\<name>\… including the reasonix
	// AppData tree under it). The escaped variant handles the slog
	// TextHandler quoted-value form where backslashes are doubled.
	{"win-user-path", regexp.MustCompile(`([A-Za-z]:\\Users\\)[^\\'"\s<>|:*?]+`), "${1}<user>"},
	{"win-user-path-escaped", regexp.MustCompile(`([A-Za-z]:\\\\Users\\\\)[^\\'"\s<>|:*?]+`), "${1}<user>"},
	// POSIX home paths (Linux /home/<user>, macOS /Users/<user>).
	{"posix-user-path", regexp.MustCompile(`((?:/home|/Users)/)[^/\s'":]+`), "${1}<user>"},
}

// triggers is the fast-path substring set: if none of these appear in a line,
// no rule can match and Redact returns the input unchanged. Derived by hand
// from the rule literals — a new rule must extend this set.
var triggers = []string{
	"bearer", "Bearer", "BEARER",
	"sk-", "ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_",
	"AKIA", "AIza", "eyJ",
	"basic ", "Basic ", "BASIC ",
	"key=", "key:", "key\":", "Key=", "KEY=",
	"token", "Token", "TOKEN",
	"secret", "Secret", "SECRET",
	"passw", "Passw", "PASSW",
	"credential", "Credential", "CREDENTIAL",
	"authorization", "Authorization", "AUTHORIZATION",
	`\Users\`, "/home/", "/Users/",
}

func triggered(line string) bool {
	for _, t := range triggers {
		if strings.Contains(line, t) {
			return true
		}
	}
	return false
}

// Redact returns s with every rule match replaced. Pure function: no state,
// safe for concurrent use. It is exported for tests and for surfaces that
// render already-buffered text in one piece (e.g. generated HTML reports).
func Redact(s string) string {
	if !triggered(s) {
		return s
	}
	for i := range rules {
		s = rules[i].re.ReplaceAllString(s, rules[i].repl)
	}
	return s
}

// Writer is an io.Writer wrapper that redacts line-by-line before handing
// bytes to the underlying writer. Writes are never expanded beyond the input
// size plus placeholder text; the io.Writer byte-count contract is preserved
// (we report the consumed length even when a pathological line was dropped).
type Writer struct {
	mu   sync.Mutex
	w    writerAt
	buf  []byte
	done bool
}

// writerAt is the subset of io.Writer we need; a param keeps Close-time
// flush plumbing obvious.
type writerAt interface {
	Write(p []byte) (int, error)
}

// NewWriter wraps w. Nil w is a programming error and panics at first write —
// call sites construct with a real writer.
func NewWriter(w writerAt) *Writer { return &Writer{w: w} }

// Close flushes any buffered partial line (redacted) and marks the writer
// done; later writes return an error rather than leaking.
func (r *Writer) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return nil
	}
	r.done = true
	if len(r.buf) == 0 {
		return nil
	}
	line := Redact(string(r.buf))
	r.buf = r.buf[:0]
	_, err := r.w.Write([]byte(line))
	return err
}

func (r *Writer) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return 0, os.ErrClosed
	}
	total := len(p)
	for len(p) > 0 {
		idx := bytes.IndexByte(p, '\n')
		if idx < 0 {
			r.buf = append(r.buf, p...)
			if len(r.buf) > maxBufferedLine {
				// Pathological line: drop the buffered content with a
				// placeholder. Hard-boundary stance: an unexamined line never
				// reaches the exit.
				const ph = "\n[obsredact: dropped overlong line]\n"
				if _, err := r.w.Write([]byte(ph)); err != nil {
					return total, err
				}
				r.buf = r.buf[:0]
			}
			return total, nil
		}
		line := append(r.buf, p[:idx+1]...)
		r.buf = r.buf[:0]
		if len(line) > maxBufferedLine {
			// Complete but overlong line: same drop stance, placeholder keeps
			// the trailing newline so following lines stay well-formed.
			if _, err := r.w.Write([]byte("[obsredact: dropped overlong line]\n")); err != nil {
				return total, err
			}
		} else {
			out := []byte(Redact(string(line)))
			if _, err := r.w.Write(out); err != nil {
				return total, err
			}
		}
		p = p[idx+1:]
	}
	return total, nil
}

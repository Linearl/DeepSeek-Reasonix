package session

// tl2076 break-red pair for CodeQL #356/#357 (go/unsafe-quoting at
// session_lease_holder.go:109/:115). The lease identity that reaches the
// [reasonix-holder k="v"] block comes from the on-disk lease record, so its
// string fields must be stripped of characters that would break the k="v"
// grammar (double quote, closing bracket, newline). The pins:
//   - holder values carrying a quote-breakout payload must render as a block
//     whose parsed key set is EXACTLY the real fields — an unstripped quote
//     would let a hostile value inject extra k="v" pairs (the CodeQL
//     breakout concern, behaviorally realized in the frontend parser);
//   - parsed values must carry no quote/bracket/newline characters;
//   - a clean identity must render verbatim (no over-sanitization).
//
// Red evidence (recorded during development): with the blockValue stripping
// replaced by identity, the hostname payload `DESKTOP-XYZ" role="ghost-1`
// injects a fake "role" key into the machine-readable block — the parsed
// key count rises from 7 to 8 and the count assertion fails.

import (
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
)

func TestTl2076HolderBlockStripsQuoteBreakout(t *testing.T) {
	holderIdentityAliveForTest(t, func(int) bool { return true }, func(int) (string, string) {
		return "reasonix-desktop.exe", `C:\Program Files\Reasonix\reasonix-desktop.exe`
	})
	info := &agent.SessionLeaseInfo{
		PID:        4321,
		Hostname:   `DESKTOP-XYZ" role="ghost-1`,
		WriterID:   `writer-abc"] [x="injected`,
		AcquiredAt: time.Date(2026, 11, 3, 4, 34, 56, 0, time.UTC),
	}
	block := SessionLeaseHolderBlock("live", info)
	fields := parseHolderBlock(t, block)

	// The exact real key set — nothing injected, nothing dropped.
	wantKeys := []string{"class", "pid", "name", "path", "host", "acquired", "writer"}
	if len(fields) != len(wantKeys) {
		t.Fatalf("holder block key count = %d (%v), want exactly %v — a value broke out of its k=\"v\" pair (block: %s)",
			len(fields), keysOf(fields), wantKeys, block)
	}
	for _, k := range wantKeys {
		if _, ok := fields[k]; !ok {
			t.Fatalf("holder block missing key %s (block: %s)", k, block)
		}
	}
	if fields["pid"] != "4321" {
		t.Fatalf("pid field = %q, want 4321 — a hostile value must not tamper parsed pairs (block: %s)", fields["pid"], block)
	}
	if fields["host"] != `DESKTOP-XYZ role=ghost-1` {
		t.Fatalf("host field = %q, want the stripped value (block: %s)", fields["host"], block)
	}
	if fields["writer"] != `writer-abc [x=injected` {
		t.Fatalf("writer field = %q, want the stripped value (block: %s)", fields["writer"], block)
	}
	// The grammar-breaking characters must be gone from every parsed VALUE
	// (the block's own structural quotes are, of course, still there).
	for _, k := range wantKeys {
		for _, bad := range []string{`"`, "]", "\n", "\r"} {
			if strings.Contains(fields[k], bad) {
				t.Fatalf("holder block field %s still carries %q after sanitization (value: %q)", k, bad, fields[k])
			}
		}
	}
}

func TestTl2076HolderBlockKeepsCleanIdentityVerbatim(t *testing.T) {
	holderIdentityAliveForTest(t, func(int) bool { return true }, func(int) (string, string) {
		return "reasonix-desktop.exe", `C:\Program Files\Reasonix\reasonix-desktop.exe`
	})
	info := &agent.SessionLeaseInfo{
		PID:        4321,
		Hostname:   `C-HOST\domain7`,
		WriterID:   "writer-abc",
		AcquiredAt: time.Date(2026, 11, 3, 4, 34, 56, 0, time.UTC),
	}
	block := SessionLeaseHolderBlock("live", info)
	fields := parseHolderBlock(t, block)
	if fields["host"] != `C-HOST\domain7` {
		t.Fatalf("clean host = %q, want verbatim `C-HOST\\domain7` — over-sanitization regressed the human-readable block", fields["host"])
	}
	if fields["writer"] != "writer-abc" {
		t.Fatalf("clean writer = %q, want verbatim", fields["writer"])
	}
	if fields["path"] != `C:\Program Files\Reasonix\reasonix-desktop.exe` {
		t.Fatalf("clean path = %q, want verbatim (backslashes must not be escaped)", fields["path"])
	}
}

func keysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

package evidence

import "testing"

func TestCommandMatches(t *testing.T) {
	cases := []struct {
		name  string
		cited string
		ran   string
		want  bool
	}{
		{"exact", "go test ./...", "go test ./...", true},
		{"cd prefix dropped", "git merge upstream/main-v2 --ff-only",
			"cd /repo && git merge upstream/main-v2 --ff-only", true},
		{"flag drift inside compound", "rm -v scripts/test_lines.txt && ls scripts/test_lines.txt 2>&1",
			"rm -v scripts/test_lines.txt && ls -la scripts/test_lines.txt 2>&1 || true", true},
		{"quote style drift", `test -f test-tools.md && echo 'still exists' || echo 'deleted'`,
			`test -f test-tools.md && echo "still exists" || echo "deleted"`, true},
		{"quoted pipe is not a segment separator", `printf "%s\n" "a | b"`,
			`printf '%s\n' 'a | b'`, true},
		{"pipe tail dropped", "go test ./internal/tool/... -count=1 -timeout 60s",
			"cd /f/Reasonix && go test ./internal/tool/... -count=1 -timeout 60s 2>&1 | tail -10", true},
		{"whitespace collapse", "go  test   ./...", "go test ./...", true},
		{"different command rejected", "go test ./...", "go vet ./...", false},
		{"extra cited token rejected", "go test ./a/... ./b/...", "go test ./a/...", false},
		{"bare token needs exact", "ls", "ls -la scripts", false},
		{"bare token exact ok", "ls", "ls", true},
		{"empty cited", "", "go test ./...", false},
		{"comment lines ignored", "shuf -i 1-30 -n 10",
			"# pick lines to delete\nshuf -i 1-30 -n 10 | sort -rn", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CommandMatches(tc.cited, tc.ran); got != tc.want {
				t.Fatalf("CommandMatches(%q, %q) = %v, want %v", tc.cited, tc.ran, got, tc.want)
			}
		})
	}
}

// tl2470 方案3: the recognized-verifier fast path matches a cited verifier
// against a run that carried an environment prefix. Arguments must still line
// up, and a non-env text drift stays rejected.
func TestCommandMatchesEnvTolerant(t *testing.T) {
	cases := []struct {
		name  string
		cited string
		ran   string
		want  bool
	}{
		{"env prefix on the run", "node --test", "NODE_ENV=test node --test", true},
		{"env prefix on both sides", "FOO=1 node --test", "NODE_ENV=test FOO=1 node --test", true},
		{"env prefix in a compound", "go test ./...",
			"export GOMAXPROCS=4 && GOFLAGS=-count=1 go test ./...", true},
		{"plain match still true", "go test ./...", "go test ./...", true},
		{"different targets stay rejected", "go test ./internal/auth/...",
			"NODE_ENV=test go test ./internal/tool/...", false},
		{"same head extra args ok", "node --test", "NODE_ENV=test node --test test/*.test.js", true},
		{"unrelated command rejected", "cargo clippy", "NODE_ENV=test node --test", false},
		{"env-only run carries no command", "node --test", "FOO=1", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CommandMatchesEnvTolerant(tc.cited, tc.ran); got != tc.want {
				t.Fatalf("CommandMatchesEnvTolerant(%q, %q) = %v, want %v", tc.cited, tc.ran, got, tc.want)
			}
		})
	}
}

func TestHasSuccessfulVerifierReceipt(t *testing.T) {
	l := NewLedger()
	l.Record(Receipt{ToolName: "bash", Success: true, Command: "NODE_ENV=test node --test"})
	l.Record(Receipt{ToolName: "bash", Success: false, Command: "NODE_ENV=test cargo test"})

	if !l.HasSuccessfulVerifierReceipt("node --test") {
		t.Fatal("an env-prefixed successful verifier run must satisfy the fast path")
	}
	if l.HasSuccessfulVerifierReceipt("cargo test") {
		t.Fatal("a failed env-prefixed run must never satisfy the fast path")
	}
	if l.HasSuccessfulVerifierReceipt("go test ./...") {
		t.Fatal("an unrelated verifier must not match another command's receipt")
	}
	if l := NewLedger(); l.HasSuccessfulVerifierReceipt("node --test") {
		t.Fatal("an empty ledger must not satisfy the fast path")
	}
}

package evidence

import "testing"

// tl2392: an exit-0 test command whose own toolchain summary shows it ran no
// test case must not read as a verified pass. The markers below are the Go
// toolchain's fixed summary lines (verified against Go 1.24 output): `?  pkg
// [no test files]` for a package with no tests, `ok  pkg [no tests to run]`
// for a -run/-skip filter that matched nothing, and the pre-1.24 standalone
// "testing: warning: no tests to run" line.
func TestIsNoTestsRunRecognizesGoZeroCaseForms(t *testing.T) {
	for _, tc := range []struct {
		name    string
		command string
		output  string
	}{
		{
			name:    "empty package",
			command: "go test ./empty/",
			output:  "?   \texample.com/empty\t[no test files]\n",
		},
		{
			name:    "all packages empty",
			command: "go test ./...",
			output:  "?  \texample.com/a\t[no test files]\n?  \texample.com/b\t[no test files]\n",
		},
		{
			name:    "run filter matched nothing (modern marker)",
			command: "go test -run=NoSuch ./pkg/",
			output:  "ok  \texample.com/pkg\t0.609s [no tests to run]\n",
		},
		{
			name:    "skip filter skipped everything (modern marker)",
			command: "go test -skip=All ./pkg/",
			output:  "ok  \texample.com/pkg\t0.566s [no tests to run]\n",
		},
		{
			name:    "legacy standalone warning line",
			command: "go test -run=NoSuch ./pkg/",
			output:  "testing: warning: no tests to run\nok  \texample.com/pkg\t0.609s\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !IsNoTestsRun(tc.command, tc.output) {
				t.Fatalf("IsNoTestsRun(%q) = false, want true for zero-case output %q", tc.command, tc.output)
			}
		})
	}
}

func TestIsNoTestsRunKeepsRealRunsAndFailOpenShapes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		command string
		output  string
	}{
		{
			name:    "real pass",
			command: "go test ./...",
			output:  "?  \texample.com/empty\t[no test files]\nok  \texample.com/has\t0.639s\n",
		},
		{
			name:    "real pass without any empty marker",
			command: "go test ./pkg/",
			output:  "ok  \texample.com/pkg\t0.123s\n",
		},
		{
			name:    "verbose real pass",
			command: "go test -v ./pkg/",
			output:  "=== RUN   TestAll\n--- PASS: TestAll (0.00s)\nok  \texample.com/pkg\t0.123s\n",
		},
		{
			name:    "static checker has no test-case concept",
			command: "go vet ./...",
			output:  "[no test files]",
		},
		{
			name:    "other test runner stays fail-open",
			command: "npm test",
			output:  "[no test files]",
		},
		{
			name:    "json stream has no judgeable summary lines",
			command: "go test -json ./pkg/",
			output:  `{"Action":"output","Output":"?\tpkg\t[no test files]\n"}`,
		},
		{
			name:    "combined commands stay fail-open",
			command: "go test ./empty/ && npm test",
			output:  "?  \texample.com/empty\t[no test files]\n",
		},
		{
			name:    "unparsable command",
			command: "go test './empty/",
			output:  "?  \texample.com/empty\t[no test files]\n",
		},
		{
			name:    "empty command",
			command: "",
			output:  "?  \texample.com/empty\t[no test files]\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if IsNoTestsRun(tc.command, tc.output) {
				t.Fatalf("IsNoTestsRun(%q) = true, want false (fail-open or real run): %q", tc.command, tc.output)
			}
		})
	}
}

func TestBashSegmentIsTestRunnerSplitsChecksFromTests(t *testing.T) {
	for _, tc := range []struct {
		command string
		want    bool
	}{
		{"go test ./...", true},
		{"go vet ./...", false},
		{"pytest -q", true},
		{"python3 -m pytest -q", true},
		{"python3 -m unittest discover", true},
		{"npm test", true},
		{"npm run test", true},
		{"npm run typecheck", false},
		{"npm run lint", false},
		{"cargo test", true},
		{"cargo clippy", false},
		{"tsc --noEmit", false},
		{"git diff --check", false},
		{"make test", true},
		{"make lint", false},
		{"dotnet test", true},
		{"node --test", true},
		{"mvn test", true},
		{"gradle check", false},
		{"grep foo bar", false},
	} {
		fields, ok := bashStaticArgv(tc.command)
		if !ok {
			t.Fatalf("bashStaticArgv(%q) not ok", tc.command)
		}
		if got := bashSegmentIsTestRunner(fields); got != tc.want {
			t.Fatalf("bashSegmentIsTestRunner(%q) = %v, want %v", tc.command, got, tc.want)
		}
	}
}

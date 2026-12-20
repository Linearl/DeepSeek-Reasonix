package evidence

import (
	"path/filepath"
	"strings"

	"reasonix/internal/shellparse"
	"reasonix/internal/shellsafe"
)

// IsNoTestsRun reports whether a recognized test-runner command that exited 0
// in fact executed no test case, judged only from the verifier's own fixed
// summary output — never from arbitrary result text. The recognized signal is
// the Go toolchain's machine summary: `[no test files]` for a package with no
// tests, and `[no tests to run]` / its pre-1.24 "testing: warning" form when a
// -run/-skip filter matched nothing. Both are exit-0 forms, so the exit code
// alone cannot distinguish them from a real pass.
//
// Fail-open by design: only a single go test segment is judged, and any shape
// without an explicit zero-case marker (other test frameworks, mixed
// packages that also ran real tests, -json streams, unparsable commands)
// returns false, which keeps the command judged by its exit code alone.
func IsNoTestsRun(command, output string) bool {
	command = strings.TrimSpace(command)
	if command == "" {
		return false
	}
	segments, _, ok := shellparse.SplitTopLevel(command)
	if !ok || len(segments) == 0 {
		return false
	}
	testSegment := ""
	count := 0
	for _, segment := range segments {
		normalized, safeRedirects := shellsafe.NormalizeBashSafeRedirectsForMatch(segment)
		if !safeRedirects {
			return false
		}
		fields, ok := bashStaticArgv(normalized)
		if !ok {
			return false
		}
		if bashSegmentIsTestRunner(fields) {
			count++
			testSegment = normalized
		}
	}
	// Only one test segment is judged: with several, one real run can hide
	// behind another segment's zero-case marker and the combined output cannot
	// be attributed per segment.
	if count != 1 {
		return false
	}
	fields, ok := bashStaticArgv(testSegment)
	if !ok {
		return false
	}
	// Output-shape judgement covers only go test: its zero-case summaries are
	// fixed toolchain output. Other runners (pytest exits 5 on no tests; npm
	// has no stable exit-0 zero-case shape) stay fail-open.
	if strings.ToLower(filepath.Base(fields[0])) != "go" {
		return false
	}
	args := fields[1:]
	if len(args) == 0 || args[0] != "test" {
		return false
	}
	if hasCommandArg(args, "-json") {
		// JSON event streams have no plain-text summary lines to judge.
		return false
	}
	return goTestOutputShowsNoTests(output)
}

// bashSegmentIsTestRunner reports whether one verified verifier segment
// actually executes test cases (as opposed to static analysis or build checks,
// which have no test-case concept and keep their exit-0 = passed semantics).
func bashSegmentIsTestRunner(fields []string) bool {
	if !bashSegmentIsVerification(fields) {
		return false
	}
	base := strings.ToLower(filepath.Base(fields[0]))
	args := fields[1:]
	switch base {
	case "go":
		return len(args) > 0 && args[0] == "test"
	case "pytest", "py.test", "gotestsum":
		return true
	case "python", "python3":
		return len(args) > 1 && args[0] == "-m" && (args[1] == "pytest" || args[1] == "unittest")
	case "npm", "pnpm", "yarn", "bun":
		if len(args) > 0 && args[0] == "test" {
			return true
		}
		return len(args) > 1 && args[0] == "run" && args[1] == "test"
	case "cargo":
		return len(args) > 0 && args[0] == "test"
	case "node":
		return len(args) > 0 && args[0] == "--test"
	case "dotnet":
		return len(args) > 0 && args[0] == "test"
	case "swift":
		return len(args) > 0 && args[0] == "test"
	case "mvn", "mvnw", "gradle", "gradlew":
		return hasCommandArg(args, "test")
	case "make", "just":
		return len(args) > 0 && hasCommandArg(args[:1], "test")
	}
	return false
}

// goTestOutputShowsNoTests scans go test's plain-text summary for an explicit
// zero-case marker while requiring the absence of any real-run marker. The
// `[no tests to run]` marker (ok-line annotation or its pre-1.24 standalone
// warning form) is the toolchain's global statement that the run selected no
// tests, so it wins over any ok line; `[no test files]` only clears single
// packages, so it needs a fully marker-free output to count.
func goTestOutputShowsNoTests(output string) bool {
	sawGlobalNoTests := false
	sawEmptyPackage := false
	ranTests := false
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		switch {
		case strings.Contains(trimmed, "[no tests to run]"),
			strings.Contains(trimmed, "testing: warning: no tests to run"):
			sawGlobalNoTests = true
		case strings.Contains(trimmed, "[no test files]"):
			sawEmptyPackage = true
		case strings.HasPrefix(trimmed, "ok"):
			if !strings.Contains(trimmed, "[no tests to run]") {
				ranTests = true
			}
		case strings.HasPrefix(trimmed, "--- PASS"), strings.HasPrefix(trimmed, "--- FAIL"):
			ranTests = true
		}
	}
	if sawGlobalNoTests {
		return true
	}
	return sawEmptyPackage && !ranTests
}

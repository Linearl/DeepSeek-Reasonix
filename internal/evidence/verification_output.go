package evidence

import (
	"path/filepath"
	"strings"
)

// IsNoTestsRun reports whether a recognized test-runner command that exited 0
// in fact executed no test case, judged only from the verifier's own fixed
// summary output — never from arbitrary result text. The judgment is a
// PER-PACKAGE induction (tl2487): one package's `[no tests to run]` never
// overrides another package's real run, and a truncated output is a partial
// window that can never claim all-zero. Recognized signals: `[no test files]`
// and `[no tests to run]` (or its pre-1.24 standalone warning form) — both
// exit-0 forms, which is why the exit code alone cannot tell them from a pass.
//
// Fail-open by design: only a single go test segment is judged, and any shape
// without attributable per-package facts (other test frameworks, -json
// streams on the receipt path, unparsable commands, empty output) returns
// false, which keeps the command judged by its exit code alone.
func IsNoTestsRun(command, output string) bool {
	args, ok := goTestSegmentArgs(command)
	if !ok {
		return false
	}
	if hasCommandArg(args, "-json") {
		// The receipt keeps its fail-open stance for -json commands (tl2392).
		return false
	}
	facts := InduceGoTestFacts(output)
	if facts.Truncated || facts.Stream == "" {
		return false // partial window / nothing attributable: fail-open
	}
	ran := false
	for _, p := range facts.Packages {
		switch p.Kind {
		case GoTestsRan, GoTestsFailed, GoBuildFailed:
			ran = true
		}
	}
	return len(facts.Packages) > 0 && !ran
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

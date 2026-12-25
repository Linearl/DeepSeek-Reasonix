package evidence

// tl2487 —— go test 运行事实的逐包归纳与「命中判定」，供普通工具回执与工作流
// require_tests 关卡共用同一判定。修正 IsNoTestsRun（tl2392）的两处误判：
// 单包空标记不得覆盖其他真实运行的包，截断输出不得断言整次为零。

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"reasonix/internal/shellparse"
	"reasonix/internal/shellrun"
	"reasonix/internal/shellsafe"
)

// GoPackageTestKind is one package's induced outcome within a single go test
// run. The kinds are the toolchain's own vocabulary, not invented labels.
type GoPackageTestKind string

const (
	// GoTestsRan: at least one test case executed with a pass/fail result.
	GoTestsRan GoPackageTestKind = "ran"
	// GoTestsNoneSelected: the package has test files but the -run/-skip
	// filter selected none (`[no tests to run]`).
	GoTestsNoneSelected GoPackageTestKind = "no_tests_to_run"
	// GoTestsSkipped: the selected tests all skipped themselves (no assertion
	// executed).
	GoTestsSkipped GoPackageTestKind = "skipped"
	// GoNoTestFiles: the package carries no test files (`[no test files]`).
	GoNoTestFiles GoPackageTestKind = "no_test_files"
	// GoTestsFailed: at least one test case failed (exit path owns this).
	GoTestsFailed GoPackageTestKind = "failed"
	// GoBuildFailed: the package did not compile.
	GoBuildFailed GoPackageTestKind = "build_failed"
	// GoTestsUnknown: no attributable shape for this package.
	GoTestsUnknown GoPackageTestKind = "unknown"
)

// GoPackageTests is one package's induced outcome. Tests counts observed
// test-case results (best effort: 0 when the output shape does not expose
// counts, e.g. non-verbose plain text).
type GoPackageTests struct {
	Package string            `json:"package,omitempty"`
	Kind    GoPackageTestKind `json:"kind"`
	Tests   int               `json:"tests,omitempty"`
}

// GoTestRunFacts is the per-package induction over one go test run's output.
// Stream records which shape produced the facts: "json" (test2json events),
// "text" (plain summary lines), or "" (nothing attributable).
type GoTestRunFacts struct {
	Stream    string           `json:"stream,omitempty"`
	Packages  []GoPackageTests `json:"packages,omitempty"`
	Truncated bool             `json:"truncated,omitempty"`
}

// InduceGoTestFacts reads one go test run's output into per-package facts.
// Plain text and -json event streams are both consumed; a truncation marker
// marks the facts partial (packages outside the retained window are absent).
func InduceGoTestFacts(output string) GoTestRunFacts {
	facts := GoTestRunFacts{Truncated: strings.Contains(output, shellrun.CombinedOutputTruncatedMarker())}
	if induceJSONEvents(output, &facts) {
		facts.Stream = "json"
		return facts
	}
	induceTextSummaries(output, &facts)
	if len(facts.Packages) > 0 {
		facts.Stream = "text"
	}
	return facts
}

// jsonEvent is the test2json event subset the induction reads.
type jsonEvent struct {
	Action  string `json:"Action"`
	Package string `json:"Package"`
	Test    string `json:"Test"`
	Output  string `json:"Output"`
}

// goTestPkgAcc accumulates one package's test2json evidence.
type goTestPkgAcc struct {
	order            int
	pass, fail, skip int
	pkgPass, pkgFail bool
	noneSel          bool
	noFiles          bool
	bld              bool
}

// induceJSONEvents consumes a test2json stream; reports whether the output
// looked like one (any parseable event).
func induceJSONEvents(output string, facts *GoTestRunFacts) bool {
	accs := map[string]*goTestPkgAcc{}
	next := 0
	isJSON := false
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed[0] != '{' {
			continue
		}
		var ev jsonEvent
		if err := json.Unmarshal([]byte(trimmed), &ev); err != nil || ev.Action == "" {
			continue
		}
		isJSON = true
		if ev.Package == "" {
			continue
		}
		a := accs[ev.Package]
		if a == nil {
			a = &goTestPkgAcc{order: next}
			next++
			accs[ev.Package] = a
		}
		switch {
		case ev.Test == "" && ev.Action == "skip":
			a.noFiles = true // package-level skip = no test files (Go ≥1.24 shape)
		case ev.Test == "" && ev.Action == "pass":
			a.pkgPass = true
		case ev.Test == "" && ev.Action == "fail":
			a.pkgFail = true
		case ev.Test != "" && ev.Action == "pass":
			a.pass++
		case ev.Test != "" && ev.Action == "fail":
			a.fail++
		case ev.Test != "" && ev.Action == "skip":
			a.skip++
		case ev.Test == "":
			switch {
			case strings.Contains(ev.Output, "[no tests to run]"):
				a.noneSel = true
			case strings.Contains(ev.Output, "[no test files]"):
				a.noFiles = true
			case strings.Contains(ev.Output, "[build failed]"):
				a.bld = true
			}
		}
	}
	if !isJSON {
		return false
	}
	pkgs := make([]string, 0, len(accs))
	for p := range accs {
		pkgs = append(pkgs, p)
	}
	sort.Slice(pkgs, func(i, j int) bool { return accs[pkgs[i]].order < accs[pkgs[j]].order })
	for _, p := range pkgs {
		a := accs[p]
		tests := 0
		switch {
		case a.fail > 0 || a.pass > 0:
			tests = a.pass + a.fail
		case a.skip > 0:
			tests = a.skip
		}
		facts.Packages = append(facts.Packages, GoPackageTests{Package: p, Kind: jsonKindOf(a), Tests: tests})
	}
	return true
}

// jsonKindOf folds one package's event evidence into its outcome kind.
// Summary-line markers win (they are the toolchain's own statement), then
// per-test results, then package-level actions.
func jsonKindOf(a *goTestPkgAcc) GoPackageTestKind {
	switch {
	case a.noneSel:
		return GoTestsNoneSelected
	case a.bld:
		return GoBuildFailed
	case a.noFiles:
		return GoNoTestFiles
	case a.fail > 0:
		return GoTestsFailed
	case a.pass > 0:
		return GoTestsRan
	case a.skip > 0:
		return GoTestsSkipped
	case a.pkgFail:
		return GoTestsFailed
	case a.pkgPass:
		return GoTestsUnknown // a pass with no per-test events proves nothing
	default:
		return GoTestsUnknown
	}
}

// induceTextSummaries reads plain go test output: per-package summary lines
// carry the outcome; verbose --- lines count toward the NEXT summary line.
// A legacy standalone "testing: warning: no tests to run" belongs to the
// package whose summary follows it (pre-1.24 attribution).
func induceTextSummaries(output string, facts *GoTestRunFacts) {
	pendingWarn := false
	pendingPass, pendingFail, pendingSkip := 0, 0, 0
	attributed := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.Contains(trimmed, "testing: warning: no tests to run") {
			pendingWarn = true
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 2 {
			continue // bare PASS/FAIL/=== RUN lines carry no package
		}
		head, pkg := fields[0], fields[1]
		isSummary := false
		switch head {
		case "ok":
			isSummary = true
			kind := GoTestsRan
			tests := 0
			switch {
			case strings.Contains(trimmed, "[no tests to run]"):
				kind = GoTestsNoneSelected
			case pendingWarn && pendingPass == 0 && pendingFail == 0 && pendingSkip == 0:
				kind = GoTestsNoneSelected // legacy: the warning was this package's zero statement
			case pendingFail > 0:
				kind = GoTestsFailed
				tests = pendingFail
			case pendingPass > 0:
				tests = pendingPass
			case pendingSkip > 0:
				kind = GoTestsSkipped
				tests = pendingSkip
			}
			setPackage(facts, pkg, kind, tests, attributed)
			pendingWarn = false
		case "FAIL":
			isSummary = true
			kind := GoTestsFailed
			if strings.Contains(trimmed, "[build failed]") {
				kind = GoBuildFailed
			}
			setPackage(facts, pkg, kind, pendingPass+pendingFail, attributed)
			pendingWarn = false
		case "?":
			isSummary = true
			setPackage(facts, pkg, GoNoTestFiles, 0, attributed)
			pendingWarn = false
		}
		if isSummary {
			pendingPass, pendingFail, pendingSkip = 0, 0, 0
			continue
		}
		switch {
		case strings.HasPrefix(trimmed, "--- PASS"):
			pendingPass++
		case strings.HasPrefix(trimmed, "--- FAIL"):
			pendingFail++
		case strings.HasPrefix(trimmed, "--- SKIP"):
			pendingSkip++
		}
	}
}

// setPackage appends the package's first summary (a repeated summary line for
// the same package keeps the first verdict; go test emits one summary per
// package per run).
func setPackage(facts *GoTestRunFacts, pkg string, kind GoPackageTestKind, tests int, attributed map[string]bool) {
	if attributed[pkg] {
		return
	}
	attributed[pkg] = true
	facts.Packages = append(facts.Packages, GoPackageTests{Package: pkg, Kind: kind, Tests: tests})
}

// TestHitVerdict answers the require_tests question: did this exit-0 run
// demonstrably execute test cases? Judgable=false means the command+output
// shape is outside the judge's scope — the caller must treat the requirement
// as unconfirmed, never as satisfied.
type TestHitVerdict struct {
	Judgable bool `json:"judgable,omitempty"`
	// HitAny: at least one package ran at least one test case.
	HitAny bool `json:"hitAny,omitempty"`
	// AllWithTestsHit: at least one hit AND no package-with-tests left
	// unhit (no_test_files packages do not count as gaps; nothing to run).
	AllWithTestsHit bool             `json:"allWithTestsHit,omitempty"`
	Ran             int              `json:"ran,omitempty"`
	Packages        []GoPackageTests `json:"packages,omitempty"`
	// Reason states the gap with the executable next step; empty on a clean hit.
	Reason string `json:"reason,omitempty"`
}

// JudgeTestHits judges one exit-0 test-runner run against the "tests actually
// ran" requirement. Only exit-0 runs reach the judge (the gate's exit-code
// path owns everything else). go test is judged by per-package induction;
// pytest by its toolchain convention (exit 5 = nothing collected, so exit 0
// is positive evidence); every other runner stays unjudgable rather than
// guessed.
func JudgeTestHits(command string, exitCode int, facts GoTestRunFacts) TestHitVerdict {
	if args, ok := goTestSegmentArgs(command); ok {
		return judgeGoTestHits(args, facts)
	}
	if fields, ok := recognizedRunnerFields(command); ok && isPytestFields(fields) {
		v := TestHitVerdict{Judgable: true}
		if exitCode == 0 {
			v.HitAny, v.AllWithTestsHit = true, true
			return v
		}
		v.Reason = fmt.Sprintf("pytest exited %d: nothing collected or a test failed", exitCode)
		return v
	}
	return TestHitVerdict{
		Judgable: false,
		Reason:   "require_tests cannot judge this command's output (only go test per-package summaries and pytest's exit convention are recognized); next step: use a recognized runner or drop require_tests to keep plain exit-code semantics",
	}
}

// judgeGoTestHits folds induced facts into the verdict. A truncated window
// with no visible hit can never prove the zero case — dropped packages may
// have run.
func judgeGoTestHits(args []string, facts GoTestRunFacts) TestHitVerdict {
	v := TestHitVerdict{Packages: facts.Packages}
	ran := 0
	var gaps []string
	for _, p := range facts.Packages {
		if p.Kind == GoTestsRan {
			ran++
			continue
		}
		if p.Kind == GoNoTestFiles {
			continue // nothing to run there; not a gap
		}
		gaps = append(gaps, fmt.Sprintf("%s: %s", p.Package, p.Kind))
	}
	if facts.Stream == "" {
		v.Reason = "no attributable go test summary in the gate output; next step: run without output filtering or check the runner"
		return v
	}
	v.Judgable = true
	v.Ran = ran
	v.HitAny = ran > 0
	v.AllWithTestsHit = v.HitAny && len(gaps) == 0
	switch {
	case !v.HitAny && facts.Truncated:
		v.Reason = "output truncated and no hit visible in the retained window: dropped packages may have run; next step: re-run with a narrower package list"
	case !v.HitAny:
		v.Reason = fmt.Sprintf("exit 0 but no package ran a test case (%d none-selected, %d no-test-files, %d skipped/unknown); next step: check the -run/-skip filter and test names",
			countKind(facts, GoTestsNoneSelected), countKind(facts, GoNoTestFiles), len(facts.Packages)-countKind(facts, GoTestsNoneSelected)-countKind(facts, GoNoTestFiles))
	case len(gaps) > 0:
		v.Reason = fmt.Sprintf("tests ran in %d package(s) but not in all: %s; next step: check those packages' filters or narrow the command", ran, joinBounded(gaps, 8))
	}
	return v
}

func countKind(facts GoTestRunFacts, kind GoPackageTestKind) int {
	n := 0
	for _, p := range facts.Packages {
		if p.Kind == kind {
			n++
		}
	}
	return n
}

func joinBounded(items []string, max int) string {
	if len(items) > max {
		return strings.Join(items[:max], ", ") + fmt.Sprintf(", …(+%d more)", len(items)-max)
	}
	return strings.Join(items, ", ")
}

// IsTestRunnerCommand reports whether command is a recognized test runner
// (the validation face for require_tests gates: a gate that requires test
// hits must run a command that can execute test cases).
func IsTestRunnerCommand(command string) bool {
	_, ok := recognizedRunnerFields(command)
	return ok
}

// recognizedRunnerFields parses command into shell segments and returns the
// fields of THE single recognized test-runner segment. ok=false when the
// command cannot be parsed safely or names zero / several test segments
// (several runs cannot be attributed per segment).
func recognizedRunnerFields(command string) ([]string, bool) {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil, false
	}
	segments, _, ok := shellparse.SplitTopLevel(command)
	if !ok || len(segments) == 0 {
		return nil, false
	}
	testSegment := ""
	count := 0
	for _, segment := range segments {
		normalized, safeRedirects := shellsafe.NormalizeBashSafeRedirectsForMatch(segment)
		if !safeRedirects {
			return nil, false
		}
		fields, ok := bashStaticArgv(normalized)
		if !ok {
			return nil, false
		}
		if bashSegmentIsTestRunner(fields) {
			count++
			testSegment = normalized
		}
	}
	if count != 1 {
		return nil, false
	}
	fields, ok := bashStaticArgv(testSegment)
	if !ok {
		return nil, false
	}
	return fields, true
}

// goTestSegmentArgs narrows recognizedRunnerFields to a single `go test`
// segment.
func goTestSegmentArgs(command string) ([]string, bool) {
	fields, ok := recognizedRunnerFields(command)
	if !ok {
		return nil, false
	}
	if strings.ToLower(filepath.Base(fields[0])) != "go" {
		return nil, false
	}
	args := fields[1:]
	if len(args) == 0 || args[0] != "test" {
		return nil, false
	}
	return args, true
}

// isPytestFields reports whether the parsed fields invoke pytest.
func isPytestFields(fields []string) bool {
	if len(fields) == 0 {
		return false
	}
	base := strings.ToLower(filepath.Base(fields[0]))
	args := fields[1:]
	if base == "pytest" || base == "py.test" {
		return true
	}
	return (base == "python" || base == "python3") && len(args) > 1 && args[0] == "-m" && args[1] == "pytest"
}

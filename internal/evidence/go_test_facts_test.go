package evidence

import (
	"strings"
	"testing"

	"reasonix/internal/shellrun"
)

// tl2487 —— 逐包归纳与命中判定的单元钉：文本/JSON 两种流、遗留警告的按包
// 归属、截断保守化、pytest 退出码约定、非测试运行器不可判定。

func TestInduceGoTestFactsText(t *testing.T) {
	for _, tc := range []struct {
		name      string
		output    string
		wantPkg   map[string]GoPackageTestKind
		wantTests map[string]int
		truncated bool
		stream    string
	}{
		{
			name:    "mixed none-selected and real run",
			output:  "ok  \texample.com/a\t0.501s [no tests to run]\nok  \texample.com/b\t0.639s\n",
			wantPkg: map[string]GoPackageTestKind{"example.com/a": GoTestsNoneSelected, "example.com/b": GoTestsRan},
			stream:  "text",
		},
		{
			name:    "reversed order gives the same kinds",
			output:  "ok  \texample.com/b\t0.639s\nok  \texample.com/a\t0.501s [no tests to run]\n",
			wantPkg: map[string]GoPackageTestKind{"example.com/a": GoTestsNoneSelected, "example.com/b": GoTestsRan},
			stream:  "text",
		},
		{
			name:    "no test files",
			output:  "?   \texample.com/empty\t[no test files]\n",
			wantPkg: map[string]GoPackageTestKind{"example.com/empty": GoNoTestFiles},
			stream:  "text",
		},
		{
			name:      "verbose counts attach to the following summary",
			output:    "=== RUN   TestA\n--- PASS: TestA (0.00s)\nok  \texample.com/a\t0.1s\n=== RUN   TestB\n--- SKIP: TestB (0.00s)\nok  \texample.com/b\t0.1s\n",
			wantPkg:   map[string]GoPackageTestKind{"example.com/a": GoTestsRan, "example.com/b": GoTestsSkipped},
			wantTests: map[string]int{"example.com/a": 1, "example.com/b": 1},
			stream:    "text",
		},
		{
			name:    "legacy warning belongs to the next summary only",
			output:  "testing: warning: no tests to run\nok  \texample.com/a\t0.5s\nok  \texample.com/b\t0.6s\n",
			wantPkg: map[string]GoPackageTestKind{"example.com/a": GoTestsNoneSelected, "example.com/b": GoTestsRan},
			stream:  "text",
		},
		{
			name:    "failures and build failures",
			output:  "--- FAIL: TestA (0.00s)\nFAIL\texample.com/a\t0.5s\nFAIL\texample.com/b [build failed]\n",
			wantPkg: map[string]GoPackageTestKind{"example.com/a": GoTestsFailed, "example.com/b": GoBuildFailed},
			stream:  "text",
		},
		{
			name:      "truncation marker marks facts partial",
			output:    "?  \texample.com/a\t[no test files]\n" + shellrun.CombinedOutputTruncatedMarker() + "?  \texample.com/z\t[no test files]\n",
			wantPkg:   map[string]GoPackageTestKind{"example.com/a": GoNoTestFiles, "example.com/z": GoNoTestFiles},
			truncated: true,
			stream:    "text",
		},
		{
			name:   "non-summary output attributes nothing",
			output: "some build noise\nmore noise\n",
			stream: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			facts := InduceGoTestFacts(tc.output)
			if facts.Stream != tc.stream {
				t.Fatalf("stream = %q, want %q", facts.Stream, tc.stream)
			}
			if facts.Truncated != tc.truncated {
				t.Fatalf("truncated = %v, want %v", facts.Truncated, tc.truncated)
			}
			if len(facts.Packages) != len(tc.wantPkg) {
				t.Fatalf("packages = %+v, want %d entries", facts.Packages, len(tc.wantPkg))
			}
			for _, p := range facts.Packages {
				want, ok := tc.wantPkg[p.Package]
				if !ok {
					t.Fatalf("unexpected package %q in %+v", p.Package, facts.Packages)
				}
				if p.Kind != want {
					t.Fatalf("package %q kind = %q, want %q", p.Package, p.Kind, want)
				}
				if wantTests, ok := tc.wantTests[p.Package]; ok && p.Tests != wantTests {
					t.Fatalf("package %q tests = %d, want %d", p.Package, p.Tests, wantTests)
				}
			}
		})
	}
}

func TestInduceGoTestFactsJSON(t *testing.T) {
	ranStream := strings.Join([]string{
		`{"Action":"start","Package":"example.com/a"}`,
		`{"Action":"run","Package":"example.com/a","Test":"TestA"}`,
		`{"Action":"pass","Package":"example.com/a","Test":"TestA"}`,
		`{"Action":"output","Package":"example.com/a","Output":"PASS\n"}`,
		`{"Action":"pass","Package":"example.com/a","Elapsed":0.1}`,
		`{"Action":"output","Package":"example.com/b","Output":"testing: warning: no tests to run\n"}`,
		`{"Action":"output","Package":"example.com/b","Output":"ok  \texample.com/b\t0.3s [no tests to run]\n"}`,
		`{"Action":"pass","Package":"example.com/b","Elapsed":0.3}`,
		`{"Action":"output","Package":"example.com/c","Output":"?   \texample.com/c\t[no test files]\n"}`,
		`{"Action":"skip","Package":"example.com/c","Elapsed":0.01}`,
	}, "\n")
	facts := InduceGoTestFacts(ranStream)
	if facts.Stream != "json" {
		t.Fatalf("stream = %q, want json", facts.Stream)
	}
	want := map[string]GoPackageTestKind{"example.com/a": GoTestsRan, "example.com/b": GoTestsNoneSelected, "example.com/c": GoNoTestFiles}
	if len(facts.Packages) != len(want) {
		t.Fatalf("packages = %+v, want %d entries", facts.Packages, len(want))
	}
	for _, p := range facts.Packages {
		if p.Kind != want[p.Package] {
			t.Fatalf("package %q kind = %q, want %q", p.Package, p.Kind, want[p.Package])
		}
	}
	if facts.Packages[0].Tests != 1 {
		t.Fatalf("ran package tests = %d, want 1", facts.Packages[0].Tests)
	}

	failStream := strings.Join([]string{
		`{"Action":"run","Package":"example.com/a","Test":"TestA"}`,
		`{"Action":"fail","Package":"example.com/a","Test":"TestA"}`,
		`{"Action":"output","Package":"example.com/a","Output":"FAIL\n"}`,
		`{"Action":"fail","Package":"example.com/a","Elapsed":0.2}`,
	}, "\n")
	facts = InduceGoTestFacts(failStream)
	if facts.Stream != "json" || len(facts.Packages) != 1 || facts.Packages[0].Kind != GoTestsFailed {
		t.Fatalf("failed stream facts = %+v", facts)
	}
}

func TestJudgeTestHits(t *testing.T) {
	hit := InduceGoTestFacts("ok  \texample.com/a\t0.5s\nok  \texample.com/b\t0.1s\n")
	mixed := InduceGoTestFacts("ok  \texample.com/a\t0.5s\nok  \texample.com/b\t0.1s [no tests to run]\n")
	zero := InduceGoTestFacts("ok  \texample.com/a\t0.1s [no tests to run]\n")
	noFiles := InduceGoTestFacts("?  \texample.com/a\t[no test files]\n")

	for _, tc := range []struct {
		name           string
		command        string
		exitCode       int
		facts          GoTestRunFacts
		judgable       bool
		hitAny         bool
		allWithTests   bool
		reasonContains string
	}{
		{name: "go all hit", command: "go test ./a/ ./b/", exitCode: 0, facts: hit, judgable: true, hitAny: true, allWithTests: true},
		{name: "go mixed any", command: "go test ./a/ ./b/", exitCode: 0, facts: mixed, judgable: true, hitAny: true, allWithTests: false, reasonContains: "example.com/b"},
		{name: "go zero hit", command: "go test ./a/", exitCode: 0, facts: zero, judgable: true, hitAny: false, allWithTests: false, reasonContains: "no package ran a test case"},
		{name: "go no-files only is a zero hit with a next step", command: "go test ./a/", exitCode: 0, facts: noFiles, judgable: true, hitAny: false, reasonContains: "-run"},
		{
			name:           "truncated window cannot prove zero",
			command:        "go test ./...",
			exitCode:       0,
			facts:          GoTestRunFacts{Stream: "text", Truncated: true, Packages: []GoPackageTests{{Package: "a", Kind: GoNoTestFiles}}},
			judgable:       true,
			hitAny:         false,
			reasonContains: "truncated",
		},
		{name: "go with -json command shape and no facts stays unjudged", command: "go test -json ./a/", exitCode: 0, facts: GoTestRunFacts{}, judgable: false, reasonContains: "no attributable"},
		{name: "pytest exit 0 is a hit by convention", command: "pytest -q tests/", exitCode: 0, judgable: true, hitAny: true, allWithTests: true},
		{name: "pytest exit 5 names the convention", command: "pytest -q tests/", exitCode: 5, judgable: true, hitAny: false, reasonContains: "exited 5"},
		{name: "python -m pytest follows the same convention", command: "python3 -m pytest -q", exitCode: 0, judgable: true, hitAny: true, allWithTests: true},
		{name: "npm test stays unjudgable", command: "npm test", exitCode: 0, judgable: false, reasonContains: "require_tests"},
		{name: "git status is not a test runner", command: "git status --short", exitCode: 0, judgable: false, reasonContains: "require_tests"},
		// Two test segments cannot be attributed per segment (tl2392's own rule);
		// go vet is not a test segment, so test+vet keeps the single-segment judge.
		{name: "combined test commands stay unjudgable", command: "go test ./a/ && npm test", exitCode: 0, facts: hit, judgable: false, reasonContains: "require_tests"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := JudgeTestHits(tc.command, tc.exitCode, tc.facts)
			if v.Judgable != tc.judgable {
				t.Fatalf("judgable = %v (reason %q), want %v", v.Judgable, v.Reason, tc.judgable)
			}
			if v.HitAny != tc.hitAny {
				t.Fatalf("hitAny = %v, want %v", v.HitAny, tc.hitAny)
			}
			if v.AllWithTestsHit != tc.allWithTests {
				t.Fatalf("allWithTestsHit = %v, want %v", v.AllWithTestsHit, tc.allWithTests)
			}
			if tc.reasonContains != "" && !strings.Contains(v.Reason, tc.reasonContains) {
				t.Fatalf("reason %q must contain %q", v.Reason, tc.reasonContains)
			}
		})
	}
}

func TestIsTestRunnerCommand(t *testing.T) {
	for _, tc := range []struct {
		command string
		want    bool
	}{
		{"go test ./...", true},
		{"go test -run X ./pkg/", true},
		{"go vet ./...", false},
		{"pytest -q", true},
		{"python3 -m pytest -q", true},
		{"python3 -m unittest discover", true},
		{"npm test", true},
		{"cargo test", true},
		{"git status --short", false},
		{"git diff --check", false},
		{"", false},
		// go vet is not a test segment: test+vet keeps the single-segment judge,
		// while two test segments can never be attributed per segment.
		{"go test ./a/ && go vet ./...", true},
		{"go test ./a/ && npm test", false},
	} {
		if got := IsTestRunnerCommand(tc.command); got != tc.want {
			t.Fatalf("IsTestRunnerCommand(%q) = %v, want %v", tc.command, got, tc.want)
		}
	}
}

package main

import (
	"fmt"
	"strings"
	"testing"
)

func linesOf(n int) []byte { return []byte(strings.Repeat("x\n", n)) }

func goLinesOf(n int) []byte {
	return []byte("package a\n" + strings.Repeat("var _ = 1\n", n))
}

func TestSizeRuleCoversTypeScript(t *testing.T) {
	for _, tc := range []struct {
		name, rel string
		data      []byte
		wantRule  string
	}{
		{"tsx over the ceiling", "desktop/frontend/src/components/Big.tsx", linesOf(900), ruleFileSize},
		{"ts over the ceiling", "desktop/frontend/src/lib/big.ts", linesOf(900), ruleFileSize},
		{"tsx under the ceiling", "desktop/frontend/src/components/Small.tsx", linesOf(100), ""},
		{"front-end test dir", "desktop/frontend/src/__tests__/big.test.ts", linesOf(900), ""},
		{"spec suffix", "desktop/frontend/src/lib/big.spec.ts", linesOf(900), ""},
		{"worker ts", "workers/crash-report/src/big.ts", linesOf(900), ruleFileSize},
		{"go file keeps its rule", "internal/agent/big.go", goLinesOf(900), ruleFileSize},
		{"locale table is exempt", "desktop/frontend/src/locales/zh.ts", linesOf(3000), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := parseBytes(tc.rel, tc.data)
			if s == nil {
				t.Fatal("parseBytes returned nil")
			}
			found := checkSize(s)
			if tc.wantRule == "" {
				if len(found) != 0 {
					t.Fatalf("want no finding, got %+v", found)
				}
				return
			}
			if len(found) != 1 || found[0].Rule != tc.wantRule {
				t.Fatalf("want one %s finding, got %+v", tc.wantRule, found)
			}
		})
	}
}

func TestSizeRuleBoundaries(t *testing.T) {
	for _, tc := range []struct {
		path, rule string
		limit      int
	}{
		{"internal/a.go", ruleFileSize, 800},
		{"desktop/src/lib/a.ts", ruleFileSize, 800},
		{"desktop/src/components/a.tsx", ruleFileSize, 800},
		{"internal/a_test.go", ruleTestSize, 1500},
		{"desktop/src/__tests__/a.tsx", ruleTestSize, 1500},
		{"desktop/src/lib/a.test.ts", ruleTestSize, 1500},
		{"desktop/src/components/a.spec.tsx", ruleTestSize, 1500},
	} {
		t.Run(tc.path, func(t *testing.T) {
			for _, extra := range []int{0, 1} {
				n := tc.limit + extra
				data := linesOf(n)
				if strings.HasSuffix(tc.path, ".go") {
					data = goLinesOf(n - 1) // goLinesOf adds the package declaration.
				}
				s := parseBytes(tc.path, data)
				if s == nil || s.lines != n {
					t.Fatalf("expected %d physical lines", n)
				}
				got := checkSize(s)
				if extra == 0 {
					if len(got) != 0 {
						t.Fatalf("at limit: %+v", got)
					}
					continue
				}
				msg := fmt.Sprintf("%d lines exceeds the %d-line ceiling", n, tc.limit)
				if len(got) != 1 || got[0].Rule != tc.rule || got[0].Weight != 1 || got[0].Msg != msg {
					t.Fatalf("expected one excess line under %s, got %+v", tc.rule, got)
				}
			}
		})
	}
}

func TestSizeRuleTestDebtCannotGrow(t *testing.T) {
	const path = "src/large.test.tsx"
	previous := baselineFrom(checkSize(parseBytes(path, linesOf(1600))))
	if previous.Limits[ruleTestSize] != 100 || previous.Files[path][ruleTestSize] != 100 {
		t.Fatalf("unexpected test file baseline: %+v", previous)
	}
	over, msgs := previous.exceeded(checkSize(parseBytes(path, linesOf(1601))))
	if len(over) != 1 || len(msgs) != 2 {
		t.Fatalf("one new line must trip both budgets: %v, %v", over, msgs)
	}
}

// The comment and layering rules are written against the Go AST, so a
// TypeScript file must reach checkSize without ever being handed to them.
func TestTypeScriptCarriesNoGoAST(t *testing.T) {
	src := "// ===== section banner =====\nimport { x } from './y'\nexport const a = x\n"
	s := parseBytes("desktop/frontend/src/lib/a.ts", []byte(src))
	if s == nil {
		t.Fatal("a TypeScript file must still be read for the size rule")
	}
	if s.file != nil || s.fset != nil {
		t.Fatal("a TypeScript file must not carry a Go AST")
	}
	if refs := s.importRefs(); len(refs) != 0 {
		t.Fatalf("TypeScript imports must stay out of the layering graph: %v", refs)
	}
	if s.lines != 3 {
		t.Fatalf("lines = %d, want 3", s.lines)
	}
}

func TestLintableExtensions(t *testing.T) {
	for name, want := range map[string]bool{
		"a.go":         true,
		"a.ts":         true,
		"a.tsx":        true,
		"a.js":         false,
		"a.json":       false,
		"a.css":        false,
		"a.md":         false,
		"tsconfig.tsx": true,
	} {
		if got := lintable(name); got != want {
			t.Errorf("lintable(%q) = %v, want %v", name, got, want)
		}
	}
}

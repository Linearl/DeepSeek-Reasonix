package main

import (
	"path/filepath"
	"strconv"
	"testing"
)

func TestLayeringContract(t *testing.T) {
	for _, tc := range []struct {
		name, pkg, dep string
		wantViolation  bool
	}{
		{"utility package stays a leaf", "internal/fileutil", "internal/config", true},
		{"utility package may use the stdlib only", "internal/textutil", "internal/agent", true},
		{"kernel may not reach the controller", "internal/agent", "internal/control", true},
		{"kernel may not reach a frontend", "internal/agent", "internal/cli", true},
		{"diagnostics may not reach the composition root", "internal/capdiag", "internal/boot", true},
		{"frontend may use the controller", "internal/serve", "internal/control", false},
		{"frontend may use another frontend", "internal/cli", "internal/serve", false},
		{"frontend subpackage may use its parent", "internal/bot/qq", "internal/bot", false},
		{"entrypoint may use a frontend", "cmd/reasonix", "internal/cli", false},
		{"desktop host may use the controller", "desktop", "internal/control", false},
		{"controller may use the kernel", "internal/control", "internal/agent", false},
		{"kernel may use a utility package", "internal/agent", "internal/fileutil", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := violates(tc.pkg, tc.dep) != ""; got != tc.wantViolation {
				t.Fatalf("violates(%q, %q) = %v, want %v", tc.pkg, tc.dep, got, tc.wantViolation)
			}
		})
	}
}

func TestLayeringReadsImportsFromSource(t *testing.T) {
	src := "package agent\n\nimport (\n\t\"fmt\"\n\t\"reasonix/internal/cli\"\n)\n\nvar _ = fmt.Sprint\nvar _ = cli.Run\n"
	s := parseBytes("internal/agent/a.go", []byte(src))
	found := checkLayering(map[string][]importRef{s.rel: s.importRefs()})
	if len(found) != 1 || found[0].Rule != ruleLayering || found[0].Line != 5 {
		t.Fatalf("want one %s on line 5, got %+v", ruleLayering, found)
	}
}

func TestLayeringIgnoresTestFiles(t *testing.T) {
	src := "package agent\n\nimport \"reasonix/internal/cli\"\n\nvar _ = cli.Run\n"
	s := parseBytes("internal/agent/a_test.go", []byte(src))
	if refs := s.importRefs(); len(refs) != 0 {
		t.Fatalf("test file imports should not be layered: %v", refs)
	}
}

func desktopDepsFor(t *testing.T, rel, src string) []Finding {
	t.Helper()
	s := parseBytes(rel, []byte(src))
	return checkDesktopDeps(map[string][]importRef{s.rel: s.importRefs()})
}

// 破坏即红：a domain service importing an orchestration package is the exact
// regression D14 pins shut; constructing one must turn the lint red.
func TestDesktopDomainMayNotImportOrchestration(t *testing.T) {
	src := "package tray\n\nimport \"reasonix/desktop/internal/desktop/tabcore\"\n\nvar _ = struct{}{}\n"
	found := desktopDepsFor(t, "desktop/internal/desktop/tray/tray.go", src)
	if len(found) != 1 || found[0].Rule != ruleDesktopDep || found[0].Target != "reasonix/desktop/internal/desktop/tabcore" {
		t.Fatalf("want one %s on the tabcore import, got %+v", ruleDesktopDep, found)
	}
}

func TestDesktopOrchestrationMayUseDomainServices(t *testing.T) {
	src := "package appstate\n\nimport \"reasonix/desktop/internal/desktop/applog\"\n\nvar _ = applog.Log\n"
	if found := desktopDepsFor(t, "desktop/internal/desktop/appstate/state.go", src); len(found) != 0 {
		t.Fatalf("orchestration may import domain services, got %+v", found)
	}
}

func TestDesktopCrossDomainImportsNeedRegistration(t *testing.T) {
	src := "package tray\n\nimport \"reasonix/desktop/internal/desktop/instances\"\n\nvar _ = instances.X\n"
	rel := "desktop/internal/desktop/tray/tray.go"
	if found := desktopDepsFor(t, rel, src); len(found) != 1 {
		t.Fatalf("unregistered domain pair must be flagged, got %+v", found)
	}
	const pair = "tray->instances"
	desktopCrossDomains[pair] = true
	defer delete(desktopCrossDomains, pair)
	if found := desktopDepsFor(t, rel, src); len(found) != 0 {
		t.Fatalf("registered domain pair must pass, got %+v", found)
	}
}

func TestDesktopDomainMayNotReferenceShellSymbols(t *testing.T) {
	for _, tc := range []struct{ name, imp string }{
		{"wails runtime", "github.com/wailsapp/wails/v2/pkg/runtime"},
		{"desktop shell package", "reasonix/desktop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "package theme\n\nimport " + strconv.Quote(tc.imp) + "\n\nvar _ = 0\n"
			found := desktopDepsFor(t, "desktop/internal/desktop/theme/theme.go", src)
			if len(found) != 1 || found[0].Rule != ruleDesktopShell || found[0].Target != tc.imp {
				t.Fatalf("want one %s, got %+v", ruleDesktopShell, found)
			}
		})
	}
}

func TestDesktopLayeringIgnoresPackagesOutsideTheDomain(t *testing.T) {
	for _, rel := range []string{"desktop/app_tabs.go", "internal/agent/a.go", "desktop/internal/desktop/tabcore/t.go"} {
		src := "package p\n\nimport \"reasonix/desktop/internal/desktop/applog\"\n\nvar _ = applog.Log\n"
		if found := desktopDepsFor(t, rel, src); len(found) != 0 {
			t.Fatalf("%s is outside the desktop domain rules and must not be flagged: %+v", rel, found)
		}
	}
}

func TestDesktopFingerprintMatchesArchitectureBaselineFormat(t *testing.T) {
	// scripts/check-architecture.mjs: sha256(rule \0 file \0 target), hex.
	const want = "6d82a88b0fb2601382ae33abc1501656d4a37991c3cae15baf6790f0bf61f68d"
	if got := desktopFingerprint("r", "f", "t"); got != want {
		t.Fatalf("desktopFingerprint = %s, want %s (must stay compatible with architecture-baseline.json)", got, want)
	}
}

func TestDesktopBaselineExemptsOnlyWhatItRecorded(t *testing.T) {
	old := Finding{File: "a.go", Line: 7, Rule: ruleDesktopDep, Target: "reasonix/desktop/internal/desktop/tabcore", Weight: 1}
	fresh := Finding{File: "b.go", Line: 2, Rule: ruleDesktopShell, Target: "github.com/wailsapp/wails/v2/pkg/runtime", Weight: 1}
	b := &DesktopBaseline{Violations: map[string]desktopBaselineEntry{
		desktopFingerprint(old.Rule, old.File, old.Target): {Rule: old.Rule, File: old.File, Target: old.Target},
	}}
	kept, suppressed, stale := b.filter([]Finding{old, fresh})
	if suppressed != 1 || len(kept) != 1 || kept[0] != fresh || len(stale) != 0 {
		t.Fatalf("recorded debt exempted, fresh debt kept: kept=%v suppressed=%d stale=%v", kept, suppressed, stale)
	}
	kept, suppressed, stale = b.filter([]Finding{fresh})
	if suppressed != 0 || len(kept) != 1 || len(stale) != 1 || stale[0].File != "a.go" {
		t.Fatalf("repaid debt must surface as stale: kept=%v suppressed=%d stale=%v", kept, suppressed, stale)
	}
}

func TestDesktopBaselineLoadsEmptyWhenMissing(t *testing.T) {
	b, err := loadDesktopBaseline(filepath.Join(t.TempDir(), "absent.json"))
	if err != nil {
		t.Fatalf("missing snapshot must load empty, got %v", err)
	}
	if kept, suppressed, _ := b.filter([]Finding{{File: "a.go", Rule: ruleDesktopDep, Weight: 1}}); len(kept) != 1 || suppressed != 0 {
		t.Fatalf("empty snapshot exempts nothing: kept=%v suppressed=%d", kept, suppressed)
	}
}

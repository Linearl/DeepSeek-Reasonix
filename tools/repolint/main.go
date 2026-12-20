// repolint enforces the repo standards that gofmt/vet/golangci cannot express.
package main

import (
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
)

type Finding struct {
	File string
	Line int
	Rule string
	Msg  string
	// Excess over the rule's limit, so trading a short violation for a long
	// one still trips the ratchet. One for rules that are pass/fail.
	Weight int
	// What the violation points at (an imported path, for dependency rules);
	// part of the identity a baseline entry is keyed by.
	Target string
}

const (
	ruleEssay       = "essay"
	ruleBanner      = "banner"
	ruleMarker      = "marker"
	ruleDeadCode    = "commented-code"
	ruleNarrative   = "narrative"
	ruleFileSize    = "file-size"
	ruleTestSize    = "test-file-size"
	ruleLayering    = "layering"
	ruleFuncSize    = "function-size"
	ruleComplexity  = "complexity"
	ruleStructState = "struct-state"
	// Desktop domain layering, constitution D14 mechanical pin (tl2027):
	// orchestration -> domain one-way, no shell symbols below the shell.
	ruleDesktopDep   = "desktop-dep"
	ruleDesktopShell = "desktop-shell-symbol"
)

var allRules = []string{
	ruleEssay, ruleBanner, ruleMarker, ruleDeadCode,
	ruleNarrative, ruleFileSize, ruleTestSize, ruleLayering,
	ruleFuncSize, ruleComplexity, ruleStructState,
	ruleDesktopDep, ruleDesktopShell,
}

// defaultGatePaths fills in the baseline locations under the scanned root
// when the matching flags were not given.
func defaultGatePaths(root, baselinePath, desktopBaselinePath *string) {
	if *baselinePath == "" {
		*baselinePath = filepath.Join(*root, "tools", "repolint", "baseline.json")
	}
	if *desktopBaselinePath == "" {
		*desktopBaselinePath = filepath.Join(*root, "tools", "repolint", "desktop-dep-baseline.json")
	}
}

func main() {
	root := flag.String("root", ".", "repository root to scan")
	baselinePath := flag.String("baseline", "", "baseline file (default <root>/tools/repolint/baseline.json)")
	desktopBaselinePath := flag.String("desktop-baseline", "", "desktop dependency exemption file (default <root>/tools/repolint/desktop-dep-baseline.json)")
	procenumBaselinePath := flag.String("procenum-baseline", "", "process-enumeration exemption file (default <root>/tools/repolint/procenum-baseline.json)")
	update := flag.Bool("update", false, "rewrite the baseline from the current tree")
	strict := flag.Bool("strict", false, "report every finding, ignoring the baselines")
	fingerprintList := flag.Bool("fingerprint-list", false, "print desktop rule findings as fingerprint triples (sha256, rule, file, target) for hand-reviewing desktop-dep-baseline.json; does not judge or write anything")
	flag.Parse()

	defaultGatePaths(root, baselinePath, desktopBaselinePath)

	findings, err := run(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "repolint:", err)
		os.Exit(2)
	}

	if *strict {
		report(findings)
		fmt.Printf("\n%d findings across %d files\n", len(findings), countFiles(findings))
		if len(findings) > 0 {
			os.Exit(1)
		}
		return
	}

	// The nil-receiver redline (tl2384) is zero-tolerance (see nilreceiver.go).
	gateNilReceiver(&findings)

	// The process-enumeration redline (tl2278) is fingerprint-gated like the
	// desktop rules below: shrink-only whitelist, no -update channel, never
	// absorbed into the weighted baseline. A stale entry fails the run.
	procenumSuppressed := gateProcenum(&findings, *root, *procenumBaselinePath)

	// The desktop rules are gated by fingerprints only (one snapshot entry per
	// grandfathered violation, entries only shrink, no -update channel). They
	// never reach the weighted baseline, so no -update can absorb fresh debt
	// by widening a budget: identity, not count, is what this gate keeps.
	var desktopFindings, core []Finding
	for _, f := range findings {
		if f.Rule == ruleDesktopDep || f.Rule == ruleDesktopShell {
			desktopFindings = append(desktopFindings, f)
		} else {
			core = append(core, f)
		}
	}
	if *fingerprintList {
		sort.Slice(desktopFindings, func(i, j int) bool {
			if desktopFindings[i].File != desktopFindings[j].File {
				return desktopFindings[i].File < desktopFindings[j].File
			}
			if desktopFindings[i].Rule != desktopFindings[j].Rule {
				return desktopFindings[i].Rule < desktopFindings[j].Rule
			}
			return desktopFindings[i].Target < desktopFindings[j].Target
		})
		for _, f := range desktopFindings {
			fmt.Printf("%s\t%s\t%s\t%s\n", desktopFingerprint(f.Rule, f.File, f.Target), f.Rule, f.File, f.Target)
		}
		return
	}
	desktop, err := loadDesktopBaseline(*desktopBaselinePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "repolint:", err)
		os.Exit(2)
	}
	freshDesktop, suppressed, stale := desktop.filter(desktopFindings)
	for _, e := range stale {
		fmt.Fprintf(os.Stderr, "repolint: desktop baseline entry %s %s -> %s no longer matches any finding; "+
			"remove it from desktop-dep-baseline.json (entries only shrink)\n", e.Rule, e.File, e.Target)
	}
	if len(freshDesktop) > 0 {
		report(freshDesktop)
		fmt.Fprintln(os.Stderr)
		fmt.Fprintf(os.Stderr, "\n%d new desktop dependency violations (outside desktop-dep-baseline.json). Fix them;\n"+
			"a domain-to-domain pair can be registered in desktopCrossDomains, and grandfathering\n"+
			"is hand-edited into desktop-dep-baseline.json after review — there is no update channel.\n", len(freshDesktop))
		os.Exit(1)
	}
	findings = core

	sort.Slice(findings, func(i, j int) bool {
		if findings[i].File != findings[j].File {
			return findings[i].File < findings[j].File
		}
		return findings[i].Line < findings[j].Line
	})

	if *update {
		if err := baselineFrom(findings).write(*baselinePath); err != nil {
			fmt.Fprintln(os.Stderr, "repolint:", err)
			os.Exit(2)
		}
		fmt.Printf("wrote %s (%d findings across %d files)\n", *baselinePath, len(findings), countFiles(findings))
		return
	}

	baseline, err := loadBaseline(*baselinePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "repolint:", err)
		os.Exit(2)
	}
	over, msgs := baseline.exceeded(findings)
	if len(msgs) == 0 {
		fmt.Printf("repolint: clean (%d baselined findings, %d exempted by desktop baseline, %d exempted by procenum baseline)\n", len(findings), suppressed, procenumSuppressed)
		return
	}
	report(over)
	fmt.Fprintln(os.Stderr)
	for _, m := range msgs {
		fmt.Fprintln(os.Stderr, "repolint:", m)
	}
	fmt.Fprintf(os.Stderr, "\nNew standards violations. Fix them, or if this is a deliberate\n"+
		"carry-forward (file rename, extraction), run:\n\n    go run ./tools/repolint -update\n\n"+
		"and justify the baseline diff in the pull request.\n")
	os.Exit(1)
}

func run(root string) ([]Finding, error) {
	paths, err := collect(root)
	if err != nil {
		return nil, err
	}
	var findings []Finding
	imports := map[string][]importRef{}
	// nil-receiver needs one whole Go package at once: sorted walk order
	// interleaves a package's files with its subpackages', so batch by
	// directory and drop each package's ASTs once it has been checked.
	for _, group := range groupByDir(paths) {
		var pkgFiles []*sourceFile
		for _, rel := range group {
			src, err := parseSource(root, rel)
			if err != nil {
				return nil, err
			}
			if src == nil {
				continue
			}
			if src.file != nil && !src.isTest() {
				pkgFiles = append(pkgFiles, src)
			}
			findings = append(findings, checkSize(src)...)
			if src.file == nil {
				continue
			}
			findings = append(findings, checkComments(src)...)
			findings = append(findings, checkComplexity(src)...)
			findings = append(findings, checkStructState(src)...)
			findings = append(findings, checkProcEnum(src)...)
			imports[rel] = src.importRefs()
		}
		findings = append(findings, checkNilReceiverPkg(pkgFiles)...)
	}
	return append(findings, append(checkLayering(imports), checkDesktopDeps(imports)...)...), nil
}

// groupByDir splits the walk order into per-directory batches, keeping every
// file of one directory in the same batch (first-appearance order).
func groupByDir(paths []string) [][]string {
	buckets := map[string][]string{}
	var order []string
	for _, rel := range paths {
		dir := filepath.Dir(rel)
		if _, seen := buckets[dir]; !seen {
			order = append(order, dir)
		}
		buckets[dir] = append(buckets[dir], rel)
	}
	groups := make([][]string, 0, len(order))
	for _, dir := range order {
		groups = append(groups, buckets[dir])
	}
	return groups
}

func report(findings []Finding) {
	for _, f := range findings {
		fmt.Fprintf(os.Stderr, "%s:%d: [%s] %s\n", f.File, f.Line, f.Rule, f.Msg)
	}
}

func countFiles(findings []Finding) int {
	seen := map[string]bool{}
	for _, f := range findings {
		seen[f.File] = true
	}
	return len(seen)
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}

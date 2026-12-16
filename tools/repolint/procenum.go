package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Periodic process-enumeration redline (tl2278, user ruling 5A). tl2258
// measured a 10Hz full-system Toolhelp snapshot at ~85% of one core per
// tracked command, and the shape survived years because nothing mechanical
// flagged it. These rules turn the shape itself into a lint failure; the
// escape hatch is the fingerprinted, shrink-only procenum-baseline.json
// (owner + reason per entry), never a count ratchet.
const (
	ruleProcEnumTicker   = "procenum-ticker"   // anchor 1: ticker + system-wide enumeration in one file
	ruleProcEnumCmd      = "procenum-cmd"      // anchor 2: process-listing shell command in a periodic context
	ruleProcEnumInterval = "procenum-interval" // anchor 3: tree poll interval pinned below the 500ms floor
)

func isProcEnumRule(rule string) bool {
	return rule == ruleProcEnumTicker || rule == ruleProcEnumCmd || rule == ruleProcEnumInterval
}

// System-wide process enumeration entry points. Matching is syntactic on the
// callee name whatever the qualifier, so windows.CreateToolhelp32Snapshot and
// a dot-import both hit; a renamed wrapper does not — that residual shape is
// what anchor 1's file-level pairing is for.
var procEnumSymbols = map[string]bool{
	"CreateToolhelp32Snapshot": true,
	"EnumProcesses":            true,
}

// Ticker constructors: the periodic side of anchor 1. The "time" qualifier is
// required — a method called NewTicker on some other type is not a clock.
var tickerSymbols = map[string]bool{
	"NewTicker": true,
	"Tick":      true,
}

// Anchor 2: commands whose whole purpose is enumerating processes. Literal
// targets only — a variable-named command is a different review problem.
var procListCommands = map[string]bool{
	"tasklist":   true,
	"ps":         true,
	"wmic":       true,
	"powershell": true,
}

// Anchor 3 floor: tl2258 measured a full snapshot at ~260ms on a loaded
// 500-process system; below 500ms the tree tracker runs back-to-back.
const minTreePollMillis = 500.0

func checkProcEnum(s *sourceFile) []Finding {
	if s.file == nil || s.isTest() {
		return nil
	}
	out := checkProcEnumTicker(s)
	out = append(out, checkProcEnumCmd(s)...)
	out = append(out, checkProcEnumInterval(s)...)
	return out
}

// procCallName reduces a call's fun to its bare callee name.
func procCallName(call *ast.CallExpr) string {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		return fun.Name
	case *ast.SelectorExpr:
		return fun.Sel.Name
	}
	return ""
}

// procQualifiedName reports pkg.name for a qualified call.
func procQualifiedName(call *ast.CallExpr) (pkg, name string, ok bool) {
	sel, isSel := call.Fun.(*ast.SelectorExpr)
	if !isSel {
		return "", "", false
	}
	x, isIdent := sel.X.(*ast.Ident)
	if !isIdent {
		return "", "", false
	}
	return x.Name, sel.Sel.Name, true
}

// Anchor 1: one file building a ticker AND walking the system process table.
// File-level pairing is deliberate: the TreeTracker shape puts the ticker in
// loop() and the snapshot in processSnapshot() — different functions, one
// hazard.
func checkProcEnumTicker(s *sourceFile) []Finding {
	type procEnumSite struct {
		pos  token.Pos
		name string
	}
	var hasTicker bool
	var sites []procEnumSite
	ast.Inspect(s.file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if pkg, name, q := procQualifiedName(call); q && pkg == "time" && tickerSymbols[name] {
			hasTicker = true
			return true
		}
		if name := procCallName(call); procEnumSymbols[name] {
			sites = append(sites, procEnumSite{call.Pos(), name})
		}
		return true
	})
	if !hasTicker {
		return nil
	}
	var out []Finding
	for _, site := range sites {
		out = append(out, Finding{File: s.rel, Line: s.line(site.pos), Rule: ruleProcEnumTicker,
			Target: site.name,
			Msg: fmt.Sprintf("%s walks the whole system process table in a file that also constructs a ticker; "+
				"tl2258 measured this shape at ~85%% of one core. Cache one snapshot, or register an exemption "+
				"(owner + reason) in tools/repolint/procenum-baseline.json", site.name),
			Weight: 1})
	}
	return out
}

// procSpan is a byte-offset range in the parsed file.
type procSpan struct{ lo, hi int }

func procSpanContains(sp procSpan, off int) bool { return off >= sp.lo && off <= sp.hi }

// procFnSpan pairs a function body's byte range with its ticker marking.
type procFnSpan struct {
	span   procSpan
	ticker bool
}

// procSite is one exec call site whose literal target enumerates processes.
type procSite struct {
	off  int
	pos  token.Pos
	name string
}

// Anchor 2: tasklist/ps/wmic/powershell as a literal exec target inside a
// periodic context — lexically inside a for/range loop, or in a function body
// that constructs a ticker. Deliberately narrower than anchor 1: one-shot
// diagnostics live in many files, so file-level pairing would cry wolf.
func checkProcEnumCmd(s *sourceFile) []Finding {
	offset := func(p token.Pos) int { return s.fset.Position(p).Offset }
	loops, fns := procCollectSpans(s, offset)
	sites, tickerOffs := procCollectExecSites(s, offset)
	if len(sites) == 0 {
		return nil
	}
	for i := range fns {
		for _, off := range tickerOffs {
			if procSpanContains(fns[i].span, off) {
				fns[i].ticker = true
				break
			}
		}
	}
	var out []Finding
	for _, site := range sites {
		if !procInPeriodicContext(site.off, loops, fns) {
			continue
		}
		out = append(out, Finding{File: s.rel, Line: s.line(site.pos), Rule: ruleProcEnumCmd,
			Target: site.name,
			Msg: fmt.Sprintf("exec of %q enumerates processes inside a loop or ticker context; "+
				"a periodic process listing is the tl2258 hazard shape. Move it out of the periodic path "+
				"or register an exemption (owner + reason) in tools/repolint/procenum-baseline.json", site.name),
			Weight: 1})
	}
	return out
}

// procCollectSpans walks the file once for loop ranges and function-body
// ranges (declarations and closures alike).
func procCollectSpans(s *sourceFile, offset func(token.Pos) int) (loops []procSpan, fns []procFnSpan) {
	ast.Inspect(s.file, func(n ast.Node) bool {
		switch t := n.(type) {
		case *ast.ForStmt:
			loops = append(loops, procSpan{offset(t.Pos()), offset(t.End())})
		case *ast.RangeStmt:
			loops = append(loops, procSpan{offset(t.Pos()), offset(t.End())})
		case *ast.FuncDecl:
			if t.Body != nil {
				fns = append(fns, procFnSpan{procSpan{offset(t.Body.Pos()), offset(t.Body.End())}, false})
			}
		case *ast.FuncLit:
			fns = append(fns, procFnSpan{procSpan{offset(t.Body.Pos()), offset(t.Body.End())}, false})
		}
		return true
	})
	return loops, fns
}

// procCollectExecSites walks the file once for ticker constructions and
// exec calls with a literal process-listing target.
func procCollectExecSites(s *sourceFile, offset func(token.Pos) int) (sites []procSite, tickerOffs []int) {
	ast.Inspect(s.file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		pkg, name, q := procQualifiedName(call)
		if !q {
			return true
		}
		switch {
		case pkg == "time" && tickerSymbols[name]:
			tickerOffs = append(tickerOffs, offset(call.Pos()))
		case pkg == "exec" && (name == "Command" || name == "CommandContext"):
			if cmd, isTarget := procExecTarget(name, call); isTarget {
				sites = append(sites, procSite{offset(call.Pos()), call.Pos(), cmd})
			}
		}
		return true
	})
	return sites, tickerOffs
}

// procExecTarget reads the literal process-listing command from an exec
// call. exec.CommandContext(ctx, name, ...) carries the target at index 1;
// exec.Command carries it at index 0.
func procExecTarget(name string, call *ast.CallExpr) (string, bool) {
	targetIdx := 0
	if name == "CommandContext" && len(call.Args) > 1 {
		targetIdx = 1
	}
	lit, isLit := call.Args[targetIdx].(*ast.BasicLit)
	if !isLit || lit.Kind != token.STRING {
		return "", false
	}
	target, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	cmd := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(target)), ".exe")
	return cmd, procListCommands[cmd]
}

// procInPeriodicContext reports whether the offset sits inside a loop, or in
// the innermost enclosing function that builds a ticker.
func procInPeriodicContext(off int, loops []procSpan, fns []procFnSpan) bool {
	for _, lp := range loops {
		if procSpanContains(lp, off) {
			return true
		}
	}
	// Innermost function wins: a closure body inside a decl is one function
	// for this purpose, and both spans contain the call.
	var best *procFnSpan
	for i := range fns {
		if procSpanContains(fns[i].span, off) {
			if best == nil || fns[i].span.hi-fns[i].span.lo < best.span.hi-best.span.lo {
				best = &fns[i]
			}
		}
	}
	return best != nil && best.ticker
}

// procDurationMillis reads the duration a literal expression denotes: N *
// time.Unit, a bare time.Unit, or a bare integer read as a time.Duration in
// nanoseconds. Unknown shapes return false and are skipped — the rule must
// not guess.
func procDurationMillis(e ast.Expr) (float64, bool) {
	switch t := e.(type) {
	case *ast.BinaryExpr:
		if t.Op != token.MUL {
			return 0, false
		}
		if n, err := procIntLiteral(t.X); err == nil {
			if unit, ok := procUnitMillis(t.Y); ok {
				return n * unit, true
			}
		}
		if n, err := procIntLiteral(t.Y); err == nil {
			if unit, ok := procUnitMillis(t.X); ok {
				return n * unit, true
			}
		}
		return 0, false
	case *ast.SelectorExpr:
		return procUnitMillis(t)
	case *ast.BasicLit:
		if t.Kind == token.INT {
			n, err := strconv.ParseFloat(t.Value, 64)
			if err == nil {
				return n / 1e6, true
			}
		}
	}
	return 0, false
}

func procUnitMillis(e ast.Expr) (float64, bool) {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return 0, false
	}
	x, ok := sel.X.(*ast.Ident)
	if !ok || x.Name != "time" {
		return 0, false
	}
	switch sel.Sel.Name {
	case "Nanosecond":
		return 1e-6, true
	case "Microsecond":
		return 1e-3, true
	case "Millisecond":
		return 1, true
	case "Second":
		return 1e3, true
	case "Minute":
		return 6e4, true
	case "Hour":
		return 3.6e6, true
	}
	return 0, false
}

func procIntLiteral(e ast.Expr) (float64, error) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.INT {
		return 0, fmt.Errorf("not an int literal")
	}
	return strconv.ParseFloat(lit.Value, 64)
}

// Anchor 3: any const/var whose name ends in TreePollInterval is pinned at
// the 500ms floor. The existing defaultTreePollInterval = 500ms stays legal;
// walking it back toward the old 100ms cadence turns the lint red.
func checkProcEnumInterval(s *sourceFile) []Finding {
	var out []Finding
	ast.Inspect(s.file, func(n ast.Node) bool {
		decl, ok := n.(*ast.GenDecl)
		if !ok || (decl.Tok != token.CONST && decl.Tok != token.VAR) {
			return true
		}
		for _, spec := range decl.Specs {
			vs, isSpec := spec.(*ast.ValueSpec)
			if !isSpec {
				continue
			}
			for i, name := range vs.Names {
				if !strings.HasSuffix(name.Name, "TreePollInterval") || i >= len(vs.Values) {
					continue
				}
				ms, parseable := procDurationMillis(vs.Values[i])
				if !parseable || ms >= minTreePollMillis {
					continue
				}
				out = append(out, Finding{File: s.rel, Line: s.line(vs.Pos()), Rule: ruleProcEnumInterval,
					Target: name.Name,
					Msg: fmt.Sprintf("%s = %gms is below the 500ms floor: a full-system snapshot costs ~260ms "+
						"on a loaded system (tl2258), so sub-500ms polling runs back-to-back", name.Name, ms),
					Weight: 1})
			}
		}
		return true
	})
	return out
}

// gateProcenum drops the process-enumeration findings out of *all* and checks
// them against the shrink-only whitelist. Fresh debt or a stale entry fails
// the run (exit 1); the return value is the exempted count for the clean
// summary. procenum findings never reach the weighted baseline, so no -update
// can absorb redline debt into a widening budget.
func gateProcenum(all *[]Finding, root, path string) int {
	if path == "" {
		path = filepath.Join(root, "tools", "repolint", "procenum-baseline.json")
	}
	var procenumFindings, rest []Finding
	for _, f := range *all {
		if isProcEnumRule(f.Rule) {
			procenumFindings = append(procenumFindings, f)
		} else {
			rest = append(rest, f)
		}
	}
	*all = rest
	baseline, err := loadProcenumBaseline(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "repolint:", err)
		os.Exit(2)
	}
	fresh, suppressed, stale := baseline.filter(procenumFindings)
	if len(fresh) == 0 && len(stale) == 0 {
		return suppressed
	}
	report(fresh)
	for _, e := range stale {
		fmt.Fprintf(os.Stderr, "repolint: procenum baseline entry %s %s -> %s no longer matches any finding; "+
			"remove it from procenum-baseline.json (entries only shrink)\n", e.Rule, e.File, e.Target)
	}
	fmt.Fprintln(os.Stderr)
	if len(fresh) > 0 {
		fmt.Fprintf(os.Stderr, "\n%d new periodic process-enumeration violations (outside procenum-baseline.json). Fix them;\n"+
			"if this is a measured, owned exception, hand-edit procenum-baseline.json after review —\n"+
			"there is no update channel.\n", len(fresh))
	}
	os.Exit(1)
	return 0 // unreachable
}

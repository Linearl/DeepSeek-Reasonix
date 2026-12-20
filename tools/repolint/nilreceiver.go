package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"maps"
	"os"
	"sort"
	"strings"
)

// The nil-receiver redline (tl2384): a type whose methods deliberately accept
// a nil receiver makes nil a legal production value, so only its own methods
// may touch its fields — reading one anywhere else is the tl2171 R1 crash
// shape (pkg 165 startup). Automatic inference was measured and rejected
// (252 types / ~6799 near-all-false reads; the strict reading misses the
// crash type itself), so the contract is declared with a
// //repolint:nil-receiver line in the type's doc comment.
//
// Zero tolerance, unlike the weighted rules: never in allRules, no baseline
// file, no -update channel; the only escape is deleting the directive in
// review. Judged per directory (one Go package) over non-test files. Shapes
// the AST cannot pin down are skipped, never guessed: a missed read is a
// smaller failure than a false red. Not covered by design: package-level
// initializers, range variables, type assertions, generics, embedded fields.
const ruleNilReceiver = "nil-receiver"

// nilReceiverDirective is the doc-comment line declaring a type nil-tolerant.
const nilReceiverDirective = "repolint:nil-receiver"

// nilReceiverPkg is the per-package index the rule needs across files.
type nilReceiverPkg struct {
	// marked maps a declared nil-tolerant type to its field-name set.
	marked map[string]map[string]bool
	// ctorOf maps a package function whose single result is *markedX to X.
	ctorOf map[string]string
	// fieldPtr maps a struct field name to the marked type it points to,
	// only when that reading is unambiguous across the package's structs.
	fieldPtr map[string]string
}

// gateNilReceiver strips the nil-receiver redline findings out of *all and
// fails the run if any exist. No baseline file, no -update channel; the only
// escape is deleting the //repolint:nil-receiver directive in review.
func gateNilReceiver(all *[]Finding) {
	var hits, rest []Finding
	for _, f := range *all {
		if f.Rule == ruleNilReceiver {
			hits = append(hits, f)
		} else {
			rest = append(rest, f)
		}
	}
	*all = rest
	if len(hits) == 0 {
		return
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].File != hits[j].File {
			return hits[i].File < hits[j].File
		}
		return hits[i].Line < hits[j].Line
	})
	report(hits)
	fmt.Fprintln(os.Stderr)
	fmt.Fprintf(os.Stderr, "\n%d nil-receiver violations: a nil-tolerant type's field was touched outside\n"+
		"its own methods. Call a nil-safe method on the type (add one if missing), or remove\n"+
		"the //repolint:nil-receiver directive if the type no longer accepts nil. This redline\n"+
		"has no baseline file and no -update channel.\n", len(hits))
	os.Exit(1)
}

// checkNilReceiverPkg runs the redline over one package: a marked type's
// fields may only be selected inside its own methods. Test files are skipped
// here too, so direct callers cannot reintroduce them by accident.
func checkNilReceiverPkg(files []*sourceFile) []Finding {
	var live []*sourceFile
	for _, s := range files {
		if !s.isTest() {
			live = append(live, s)
		}
	}
	pkg := buildNilReceiverPkg(live)
	if len(pkg.marked) == 0 {
		return nil
	}
	var out []Finding
	for _, s := range live {
		for _, decl := range s.file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || nilReceiverOwner(fn.Recv, pkg) != "" {
				continue
			}
			sc := nilReceiverScope{}
			nilReceiverBindFields(fn.Type.Params, pkg, sc)
			nilReceiverBindFields(fn.Type.Results, pkg, sc)
			nilReceiverWalkStmts(s, fn.Body.List, pkg, sc, &out)
		}
	}
	return out
}

// buildNilReceiverPkg indexes marked types first (declarations may precede or
// follow their users within the package), then the cross-file lookups.
func buildNilReceiverPkg(files []*sourceFile) *nilReceiverPkg {
	pkg := &nilReceiverPkg{marked: map[string]map[string]bool{}, ctorOf: map[string]string{}}
	for _, s := range files {
		for _, decl := range s.file.Decls {
			d, ok := decl.(*ast.GenDecl)
			if !ok || d.Tok != token.TYPE {
				continue
			}
			for _, spec := range d.Specs {
				pkg.indexTypeSpec(d, spec)
			}
		}
	}
	if len(pkg.marked) == 0 {
		return pkg
	}
	cand := map[string]string{}
	conflict := map[string]bool{}
	for _, s := range files {
		for _, decl := range s.file.Decls {
			pkg.indexDecl(decl, cand, conflict)
		}
	}
	pkg.fieldPtr = map[string]string{}
	for name, ty := range cand {
		if !conflict[name] {
			pkg.fieldPtr[name] = ty
		}
	}
	return pkg
}

// indexDecl records what one top-level declaration contributes: struct
// fields typed *markedX, and functions whose single result is *markedX.
func (p *nilReceiverPkg) indexDecl(decl ast.Decl, cand map[string]string, conflict map[string]bool) {
	d, ok := decl.(*ast.GenDecl)
	if !ok || d.Tok != token.TYPE {
		if fn, isFn := decl.(*ast.FuncDecl); isFn {
			p.indexCtor(fn)
		}
		return
	}
	for _, spec := range d.Specs {
		st, isStruct := specStruct(spec)
		if !isStruct || st.Fields == nil {
			continue
		}
		for _, f := range st.Fields.List {
			p.indexStructField(f, cand, conflict)
		}
	}
}

// indexStructField tracks a field typed *markedX as the unambiguous reading
// of its name; any other type on the same name poisons it, so a selector
// chain never resolves through an ambiguous field.
func (p *nilReceiverPkg) indexStructField(f *ast.Field, cand map[string]string, conflict map[string]bool) {
	ty := ""
	if star, ok := f.Type.(*ast.StarExpr); ok {
		if id, isIdent := star.X.(*ast.Ident); isIdent && p.marked[id.Name] != nil {
			ty = id.Name
		}
	}
	for _, n := range f.Names {
		if ty == "" {
			conflict[n.Name] = true
			continue
		}
		if old, seen := cand[n.Name]; seen && old != ty {
			conflict[n.Name] = true
		}
		cand[n.Name] = ty
	}
}

// indexTypeSpec records a type carrying the directive in its doc comment,
// with its field names (methods are excluded by construction: they are not
// struct fields, so x.failed() never reads as a field selection).
func (p *nilReceiverPkg) indexTypeSpec(d *ast.GenDecl, spec ast.Spec) {
	ts, ok := spec.(*ast.TypeSpec)
	if !ok || !hasNilReceiverDirective(d.Doc) && !hasNilReceiverDirective(ts.Doc) {
		return
	}
	fields := map[string]bool{}
	if st, isStruct := specStruct(ts); isStruct && st.Fields != nil {
		for _, f := range st.Fields.List {
			for _, n := range f.Names {
				fields[n.Name] = true
			}
		}
	}
	p.marked[ts.Name.Name] = fields
}

// indexCtor records functions whose single result is *markedX, so a bare
// call resolves to a *X expression.
func (p *nilReceiverPkg) indexCtor(fn *ast.FuncDecl) {
	if fn.Recv != nil || fn.Type.Results == nil || len(fn.Type.Results.List) != 1 || len(p.marked) == 0 {
		return
	}
	star, ok := fn.Type.Results.List[0].Type.(*ast.StarExpr)
	if !ok {
		return
	}
	if id, isIdent := star.X.(*ast.Ident); isIdent && p.marked[id.Name] != nil {
		p.ctorOf[fn.Name.Name] = id.Name
	}
}

// hasNilReceiverDirective reports whether the comment block owns a line with
// exactly the directive. Comment.Text is raw source: strip the markers first.
func hasNilReceiverDirective(cg *ast.CommentGroup) bool {
	if cg == nil {
		return false
	}
	for _, c := range cg.List {
		text := strings.TrimSpace(c.Text)
		text = strings.TrimPrefix(text, "//")
		text = strings.TrimPrefix(text, "/*")
		text = strings.TrimSuffix(text, "*/")
		if strings.TrimSpace(text) == nilReceiverDirective {
			return true
		}
	}
	return false
}

func specStruct(spec ast.Spec) (*ast.StructType, bool) {
	ts, ok := spec.(*ast.TypeSpec)
	if !ok {
		return nil, false
	}
	st, ok := ts.Type.(*ast.StructType)
	return st, ok
}

// nilReceiverOwner reports the marked type a method's receiver carries (the
// type's own methods are the only sanctioned field access), or "".
func nilReceiverOwner(recv *ast.FieldList, pkg *nilReceiverPkg) string {
	if recv == nil || len(recv.List) == 0 {
		return ""
	}
	expr := recv.List[0].Type
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	if id, ok := expr.(*ast.Ident); ok && pkg.marked[id.Name] != nil {
		return id.Name
	}
	return ""
}

// nilReceiverScope maps local names known to hold *markedX to the type.
type nilReceiverScope map[string]string

// nilReceiverCheckSelector reports a read or write of a marked type's field
// from outside its own methods. Call positions (x.m()) are handled by the
// walker and never reach here as a field position.
func nilReceiverCheckSelector(s *sourceFile, sel *ast.SelectorExpr, pkg *nilReceiverPkg, sc nilReceiverScope, out *[]Finding) {
	ty := ""
	switch x := sel.X.(type) {
	case *ast.Ident:
		ty = sc[x.Name]
	case *ast.SelectorExpr:
		ty = pkg.fieldPtr[x.Sel.Name]
	default:
		// Inline shapes: ctor() / new(X) / (&X{}) — unwrap parens, then let
		// the same provable-shape reader used for assignments decide.
		expr := ast.Expr(sel.X)
		for p, ok := expr.(*ast.ParenExpr); ok; p, ok = expr.(*ast.ParenExpr) {
			expr = p.X
		}
		ty = nilReceiverRhsType(expr, pkg, sc)
	}
	if ty == "" || !pkg.marked[ty][sel.Sel.Name] {
		return
	}
	*out = append(*out, Finding{File: s.rel, Line: s.line(sel.Sel.Pos()), Rule: ruleNilReceiver,
		Target: ty,
		Msg: fmt.Sprintf("field %q of nil-tolerant type %s is touched outside its own methods; "+
			"use a nil-safe method on the type (failed() covers the err field) or add one — "+
			"direct field access on a nil receiver is the pkg 165 crash shape", sel.Sel.Name, ty),
		Weight: 1})
}

// nilReceiverRhsType names the marked type an expression provably holds:
// &X{...}, new(X), a single-result constructor call, or a name already known
// to hold *X. Everything else is unknown and never guessed.
func nilReceiverRhsType(e ast.Expr, pkg *nilReceiverPkg, sc nilReceiverScope) string {
	switch t := e.(type) {
	case *ast.UnaryExpr:
		if t.Op != token.AND {
			return ""
		}
		lit, ok := t.X.(*ast.CompositeLit)
		if !ok {
			return ""
		}
		if id, isIdent := lit.Type.(*ast.Ident); isIdent && pkg.marked[id.Name] != nil {
			return id.Name
		}
	case *ast.CallExpr:
		if id, ok := t.Fun.(*ast.Ident); ok {
			if id.Name == "new" && len(t.Args) == 1 {
				if arg, isIdent := t.Args[0].(*ast.Ident); isIdent && pkg.marked[arg.Name] != nil {
					return arg.Name
				}
			}
			return pkg.ctorOf[id.Name]
		}
	case *ast.Ident:
		return sc[t.Name]
	}
	return ""
}

// nilReceiverBindFields binds or clears parameter and named-result names:
// a non-marked declared type shadows any outer name of the same spelling.
func nilReceiverBindFields(fl *ast.FieldList, pkg *nilReceiverPkg, sc nilReceiverScope) {
	if fl == nil {
		return
	}
	for _, f := range fl.List {
		ty := ""
		if star, ok := f.Type.(*ast.StarExpr); ok {
			if id, isIdent := star.X.(*ast.Ident); isIdent && pkg.marked[id.Name] != nil {
				ty = id.Name
			}
		}
		for _, n := range f.Names {
			if ty == "" {
				delete(sc, n.Name)
				continue
			}
			sc[n.Name] = ty
		}
	}
}

// nilReceiverBindDecl binds var names whose declared or inferred type is
// *markedX; a var always shadows outer scope, so unknown shapes clear the name.
func nilReceiverBindDecl(d ast.Decl, pkg *nilReceiverPkg, sc nilReceiverScope) {
	gd, ok := d.(*ast.GenDecl)
	if !ok || gd.Tok != token.VAR {
		return
	}
	for _, spec := range gd.Specs {
		vs, isSpec := spec.(*ast.ValueSpec)
		if !isSpec {
			continue
		}
		ty := ""
		if vs.Type != nil {
			if star, ok := vs.Type.(*ast.StarExpr); ok {
				if id, isIdent := star.X.(*ast.Ident); isIdent && pkg.marked[id.Name] != nil {
					ty = id.Name
				}
			}
		} else if len(vs.Values) == 1 {
			ty = nilReceiverRhsType(vs.Values[0], pkg, sc)
		}
		for _, n := range vs.Names {
			if ty == "" {
				delete(sc, n.Name)
				continue
			}
			sc[n.Name] = ty
		}
	}
}

// nilReceiverBindAssign tracks a := or = whose single right side is a known
// *X shape; := with an unknown shape shadows outer scope, so it clears the
// name instead of leaving a stale binding behind.
func nilReceiverBindAssign(t *ast.AssignStmt, pkg *nilReceiverPkg, sc nilReceiverScope) {
	if len(t.Lhs) != 1 || len(t.Rhs) != 1 || t.Tok != token.DEFINE && t.Tok != token.ASSIGN {
		return
	}
	id, ok := t.Lhs[0].(*ast.Ident)
	if !ok {
		return
	}
	if ty := nilReceiverRhsType(t.Rhs[0], pkg, sc); ty != "" {
		sc[id.Name] = ty
	} else {
		delete(sc, id.Name)
	}
}

func nilReceiverWalkStmts(s *sourceFile, list []ast.Stmt, pkg *nilReceiverPkg, sc nilReceiverScope, out *[]Finding) {
	for _, st := range list {
		nilReceiverWalkStmt(s, st, pkg, sc, out)
	}
}

// nilReceiverWalkBlock walks a nested block on a copy of the parent scope:
// declarations inside a block must not leak past its closing brace.
func nilReceiverWalkBlock(s *sourceFile, b *ast.BlockStmt, pkg *nilReceiverPkg, sc nilReceiverScope, out *[]Finding) {
	if b == nil {
		return
	}
	child := make(nilReceiverScope, len(sc))
	maps.Copy(child, sc)
	nilReceiverWalkStmts(s, b.List, pkg, child, out)
}

func nilReceiverWalkStmt(s *sourceFile, st ast.Stmt, pkg *nilReceiverPkg, sc nilReceiverScope, out *[]Finding) {
	switch t := st.(type) {
	case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
		nilReceiverWalkControl(s, st, pkg, sc, out)
	case *ast.BlockStmt:
		nilReceiverWalkBlock(s, t, pkg, sc, out)
	case *ast.LabeledStmt:
		nilReceiverWalkStmt(s, t.Stmt, pkg, sc, out)
	case *ast.DeclStmt:
		nilReceiverBindDecl(t.Decl, pkg, sc)
		nilReceiverWalkDeclValues(s, t.Decl, pkg, sc, out)
	case *ast.AssignStmt:
		nilReceiverWalkExprs(s, t.Lhs, pkg, sc, out)
		nilReceiverWalkExprs(s, t.Rhs, pkg, sc, out)
		nilReceiverBindAssign(t, pkg, sc)
	case *ast.GoStmt:
		nilReceiverWalkExpr(s, t.Call, pkg, sc, out)
	case *ast.DeferStmt:
		nilReceiverWalkExpr(s, t.Call, pkg, sc, out)
	case *ast.ReturnStmt:
		nilReceiverWalkExprs(s, t.Results, pkg, sc, out)
	case *ast.SendStmt:
		nilReceiverWalkExpr(s, t.Chan, pkg, sc, out)
		nilReceiverWalkExpr(s, t.Value, pkg, sc, out)
	case *ast.ExprStmt:
		nilReceiverWalkExpr(s, t.X, pkg, sc, out)
	case *ast.IncDecStmt:
		nilReceiverWalkExpr(s, t.X, pkg, sc, out)
	}
	// BranchStmt / EmptyStmt carry no expressions.
}

// nilReceiverWalkControl walks branching statements; range key/value names
// and case clauses are scopes of their own and never inherit a stale binding.
func nilReceiverWalkControl(s *sourceFile, st ast.Stmt, pkg *nilReceiverPkg, sc nilReceiverScope, out *[]Finding) {
	switch t := st.(type) {
	case *ast.IfStmt:
		if t.Init != nil {
			nilReceiverWalkStmt(s, t.Init, pkg, sc, out)
		}
		nilReceiverWalkExpr(s, t.Cond, pkg, sc, out)
		nilReceiverWalkBlock(s, t.Body, pkg, sc, out)
		if t.Else != nil {
			nilReceiverWalkStmt(s, t.Else, pkg, sc, out)
		}
	case *ast.ForStmt:
		if t.Init != nil {
			nilReceiverWalkStmt(s, t.Init, pkg, sc, out)
		}
		if t.Cond != nil {
			nilReceiverWalkExpr(s, t.Cond, pkg, sc, out)
		}
		if t.Post != nil {
			nilReceiverWalkStmt(s, t.Post, pkg, sc, out)
		}
		nilReceiverWalkBlock(s, t.Body, pkg, sc, out)
	case *ast.RangeStmt:
		nilReceiverWalkExpr(s, t.X, pkg, sc, out)
		child := make(nilReceiverScope, len(sc))
		maps.Copy(child, sc)
		for _, n := range []ast.Expr{t.Key, t.Value} {
			if id, ok := n.(*ast.Ident); ok {
				delete(child, id.Name)
			}
		}
		nilReceiverWalkStmts(s, t.Body.List, pkg, child, out)
	case *ast.SwitchStmt:
		if t.Init != nil {
			nilReceiverWalkStmt(s, t.Init, pkg, sc, out)
		}
		if t.Tag != nil {
			nilReceiverWalkExpr(s, t.Tag, pkg, sc, out)
		}
		nilReceiverWalkCaseClauses(s, t.Body.List, pkg, sc, out)
	case *ast.TypeSwitchStmt:
		if t.Init != nil {
			nilReceiverWalkStmt(s, t.Init, pkg, sc, out)
		}
		nilReceiverWalkStmt(s, t.Assign, pkg, sc, out)
		nilReceiverWalkCaseClauses(s, t.Body.List, pkg, sc, out)
	case *ast.SelectStmt:
		for _, c := range t.Body.List {
			cc, ok := c.(*ast.CommClause)
			if !ok {
				continue
			}
			if cc.Comm != nil {
				nilReceiverWalkStmt(s, cc.Comm, pkg, sc, out)
			}
			nilReceiverWalkClauseBody(s, cc.Body, pkg, sc, out)
		}
	}
}

func nilReceiverWalkCaseClauses(s *sourceFile, list []ast.Stmt, pkg *nilReceiverPkg, sc nilReceiverScope, out *[]Finding) {
	for _, c := range list {
		cc, ok := c.(*ast.CaseClause)
		if !ok {
			continue
		}
		nilReceiverWalkExprs(s, cc.List, pkg, sc, out)
		nilReceiverWalkClauseBody(s, cc.Body, pkg, sc, out)
	}
}

// nilReceiverWalkClauseBody walks a case body on a copy of the scope: a case
// clause is its own block under Go's scoping rules.
func nilReceiverWalkClauseBody(s *sourceFile, list []ast.Stmt, pkg *nilReceiverPkg, sc nilReceiverScope, out *[]Finding) {
	child := make(nilReceiverScope, len(sc))
	maps.Copy(child, sc)
	nilReceiverWalkStmts(s, list, pkg, child, out)
}

// nilReceiverWalkDeclValues walks the initializer expressions of a var decl.
func nilReceiverWalkDeclValues(s *sourceFile, d ast.Decl, pkg *nilReceiverPkg, sc nilReceiverScope, out *[]Finding) {
	gd, ok := d.(*ast.GenDecl)
	if !ok {
		return
	}
	for _, spec := range gd.Specs {
		vs, isSpec := spec.(*ast.ValueSpec)
		if !isSpec {
			continue
		}
		nilReceiverWalkExprs(s, vs.Values, pkg, sc, out)
	}
}

func nilReceiverWalkExprs(s *sourceFile, list []ast.Expr, pkg *nilReceiverPkg, sc nilReceiverScope, out *[]Finding) {
	for _, e := range list {
		nilReceiverWalkExpr(s, e, pkg, sc, out)
	}
}

func nilReceiverWalkExpr(s *sourceFile, e ast.Expr, pkg *nilReceiverPkg, sc nilReceiverScope, out *[]Finding) {
	switch t := e.(type) {
	case *ast.SelectorExpr:
		nilReceiverCheckSelector(s, t, pkg, sc, out)
		nilReceiverWalkExpr(s, t.X, pkg, sc, out)
	case *ast.CallExpr:
		if sel, isSel := t.Fun.(*ast.SelectorExpr); isSel {
			// A method call is the sanctioned way to touch a nil-tolerant
			// value; the receiver chain is still walked for outer selectors.
			nilReceiverWalkExpr(s, sel.X, pkg, sc, out)
		} else {
			nilReceiverWalkExpr(s, t.Fun, pkg, sc, out)
		}
		nilReceiverWalkExprs(s, t.Args, pkg, sc, out)
	case *ast.CompositeLit:
		// The type node is construction, not a read; keys of elements too.
		nilReceiverWalkExprs(s, t.Elts, pkg, sc, out)
	case *ast.KeyValueExpr:
		nilReceiverWalkExpr(s, t.Value, pkg, sc, out)
	case *ast.FuncLit:
		child := make(nilReceiverScope, len(sc))
		maps.Copy(child, sc)
		nilReceiverBindFields(t.Type.Params, pkg, child)
		nilReceiverBindFields(t.Type.Results, pkg, child)
		nilReceiverWalkStmts(s, t.Body.List, pkg, child, out)
	case *ast.ParenExpr:
		nilReceiverWalkExpr(s, t.X, pkg, sc, out)
	case *ast.StarExpr:
		nilReceiverWalkExpr(s, t.X, pkg, sc, out)
	case *ast.UnaryExpr:
		nilReceiverWalkExpr(s, t.X, pkg, sc, out)
	case *ast.BinaryExpr:
		nilReceiverWalkExpr(s, t.X, pkg, sc, out)
		nilReceiverWalkExpr(s, t.Y, pkg, sc, out)
	case *ast.IndexExpr:
		nilReceiverWalkExpr(s, t.X, pkg, sc, out)
		nilReceiverWalkExpr(s, t.Index, pkg, sc, out)
	case *ast.IndexListExpr:
		nilReceiverWalkExpr(s, t.X, pkg, sc, out)
		nilReceiverWalkExprs(s, t.Indices, pkg, sc, out)
	case *ast.SliceExpr:
		nilReceiverWalkExpr(s, t.X, pkg, sc, out)
		nilReceiverWalkExpr(s, t.Low, pkg, sc, out)
		nilReceiverWalkExpr(s, t.High, pkg, sc, out)
		nilReceiverWalkExpr(s, t.Max, pkg, sc, out)
	case *ast.TypeAssertExpr:
		nilReceiverWalkExpr(s, t.X, pkg, sc, out)
	}
	// Type nodes, literals and identifiers alone carry no field selections.
}

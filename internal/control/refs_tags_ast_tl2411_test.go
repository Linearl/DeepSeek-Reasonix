package control

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"

	"reasonix/internal/agent"
)

// TestAppendRefBlockCallSitesUseRegisteredTags is acceptance A2 and the B1/B2
// tripwire: every appendRefBlock call site in refs.go must pass a tag that is
// registered in agent.ReferenceBlockTags. A literal that never got registered
// means an eighth block the strip paths would leak verbatim, so this fails
// loudly. The emitter file is parsed as AST — if appendRefBlock itself is
// renamed or reshuffled, update the selector check below on purpose.
func TestAppendRefBlockCallSitesUseRegisteredTags(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "refs.go", nil, 0)
	if err != nil {
		t.Fatalf("parse refs.go: %v", err)
	}

	registered := map[string]bool{}
	for _, tag := range agent.ReferenceBlockTags {
		registered[tag] = true
	}
	if len(registered) == 0 {
		t.Fatal("agent.ReferenceBlockTags is empty — the registry must not be emptied")
	}

	callSites := 0
	var failures []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if ident, ok := call.Fun.(*ast.Ident); !ok || ident.Name != "appendRefBlock" {
			return true
		}
		callSites++
		if len(call.Args) < 2 {
			failures = append(failures, fset.Position(call.Pos()).String()+": appendRefBlock call with fewer than 2 args")
			return true
		}
		pos := fset.Position(call.Pos()).String()
		switch arg := call.Args[1].(type) {
		case *ast.BasicLit:
			if arg.Kind != token.STRING {
				failures = append(failures, pos+": tag arg is a non-string literal")
				return true
			}
			value := unquoteLit(t, arg.Value)
			if !registered[value] {
				failures = append(failures, pos+": appendRefBlock tag "+strconv.Quote(value)+" not registered in agent.ReferenceBlockTags (B2)")
			}
		case *ast.SelectorExpr:
			if !isAgentRefBlockConst(arg) {
				failures = append(failures, pos+": tag arg "+exprShape(arg)+" is not a known agent.RefBlock* constant")
				return true
			}
			if !registered[agentRefBlockConstValue(arg.Sel.Name)] {
				failures = append(failures, pos+": tag const "+arg.Sel.Name+" missing from agent.ReferenceBlockTags (B1)")
			}
		case *ast.Ident:
			values := localTagAssignments(file, arg.Name)
			if len(values) == 0 {
				failures = append(failures, pos+": tag variable "+arg.Name+" has no resolvable string/constant assignment; extend this test's resolver")
				return true
			}
			for _, v := range values {
				if !registered[v] {
					failures = append(failures, pos+": tag variable "+arg.Name+" can hold "+strconv.Quote(v)+" which is not registered in agent.ReferenceBlockTags")
				}
			}
		default:
			failures = append(failures, pos+": unrecognised tag arg shape "+exprShape(arg)+"; extend this test's resolver")
		}
		return true
	})

	if callSites == 0 {
		t.Fatal("no appendRefBlock call sites found in refs.go — the emitter moved or was renamed; point this audit at the new construction site")
	}
	if len(failures) > 0 {
		t.Fatalf("appendRefBlock call-site tag audit failed (%d):\n%s", len(failures), strings.Join(failures, "\n"))
	}
}

// localTagAssignments finds every string value the named variable can hold via
// := or = in the file (the emitter uses a single `tag` local in one case).
func localTagAssignments(file *ast.File, name string) []string {
	var values []string
	ast.Inspect(file, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for i, lhs := range assign.Lhs {
			ident, ok := lhs.(*ast.Ident)
			if !ok || ident.Name != name || i >= len(assign.Rhs) {
				continue
			}
			switch rhs := assign.Rhs[i].(type) {
			case *ast.BasicLit:
				if rhs.Kind == token.STRING {
					if unq, err := strconv.Unquote(rhs.Value); err == nil {
						values = append(values, unq)
					}
				}
			case *ast.SelectorExpr:
				if isAgentRefBlockConst(rhs) {
					values = append(values, agentRefBlockConstValue(rhs.Sel.Name))
				}
			}
		}
		return true
	})
	return values
}

func unquoteLit(t *testing.T, lit string) string {
	t.Helper()
	unq, err := strconv.Unquote(lit)
	if err != nil {
		t.Fatalf("unquote string literal %s: %v", lit, err)
	}
	return unq
}

// exprShape renders just enough of an expression for failure messages
// (pkg.Sel for selectors, the token kind otherwise).
func exprShape(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.SelectorExpr:
		if pkg, ok := v.X.(*ast.Ident); ok {
			return pkg.Name + "." + v.Sel.Name
		}
		return v.Sel.Name
	case *ast.BasicLit:
		return v.Value
	case *ast.Ident:
		return v.Name
	default:
		return fmt.Sprintf("%T", e)
	}
}

// isAgentRefBlockConst reports whether sel is exactly agent.RefBlock<Name>
// — the registered constant set, not an arbitrary selector.
func isAgentRefBlockConst(sel *ast.SelectorExpr) bool {
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Name != "agent" {
		return false
	}
	switch sel.Sel.Name {
	case "RefBlockFile", "RefBlockDir", "RefBlockResource", "RefBlockImage",
		"RefBlockAudio", "RefBlockVideo", "RefBlockPathInstructions":
		return true
	default:
		return false
	}
}

func agentRefBlockConstValue(name string) string {
	switch name {
	case "RefBlockFile":
		return agent.RefBlockFile
	case "RefBlockDir":
		return agent.RefBlockDir
	case "RefBlockResource":
		return agent.RefBlockResource
	case "RefBlockImage":
		return agent.RefBlockImage
	case "RefBlockAudio":
		return agent.RefBlockAudio
	case "RefBlockVideo":
		return agent.RefBlockVideo
	case "RefBlockPathInstructions":
		return agent.RefBlockPathInstructions
	default:
		// Callers only reach here after isAgentRefBlockConst accepted the name;
		// "" is deliberately unregistered so an unknown name still fails loud.
		return ""
	}
}

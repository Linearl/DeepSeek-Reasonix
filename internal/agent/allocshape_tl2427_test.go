// tl2427r2 形态守卫判据（go/parser，tl2207 cf4a5b7b54 同款配方）：对本包
// 治理函数做 AST 级形态扫描，防 CodeQL allocation-size-overflow 形态回归。
package agent

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"testing"
)

// tl2427HasAddSub reports whether the expression tree contains an addition or
// subtraction anywhere — the overflow-prone shapes CodeQL
// go/allocation-size-overflow keys on when they appear in a make size/cap
// position (tl2202 §1.5: clamp-and-reassign kept alert #370 open across ≥6
// rescans; the only twice-certified-closed shape is a size position with no
// +N arithmetic at all).
func tl2427HasAddSub(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		switch op := n.(type) {
		case *ast.BinaryExpr:
			if op.Op == token.ADD || op.Op == token.SUB {
				found = true
				return false
			}
		case *ast.UnaryExpr:
			if op.Op == token.SUB {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

// tl2427LenOperand reports whether either operand of a binary expression is a
// len() call — the sum-term shape the new CodeQL alerts (#836-841) pin
// precisely (e.g. projection.go:993:22-34 = len(grafted) inside
// `hint := len(body) + len(grafted)`), clamp or no clamp.
func tl2427LenOperand(e ast.Expr) (string, bool) {
	bin, ok := e.(*ast.BinaryExpr)
	if !ok || (bin.Op != token.ADD && bin.Op != token.SUB) {
		return "", false
	}
	for _, side := range []ast.Expr{bin.X, bin.Y} {
		if call, ok := side.(*ast.CallExpr); ok {
			if fn, ok := call.Fun.(*ast.Ident); ok && fn.Name == "len" {
				return "len() as operand of binary " + bin.Op.String(), true
			}
		}
	}
	return "", false
}

// tl2427ScanFuncAllocShape parses fileName, locates funcName, and fails the
// test if any len() participates in arithmetic or any make size/cap position
// carries arithmetic. Both are the regression shapes for the single-len form.
func tl2427ScanFuncAllocShape(t *testing.T, fileName, funcName string) {
	t.Helper()
	src, err := os.ReadFile(fileName)
	if err != nil {
		t.Fatalf("read %s: %v", fileName, err)
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, fileName, src, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", fileName, err)
	}
	var target *ast.FuncDecl
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == funcName {
			target = fn
			break
		}
	}
	if target == nil {
		// 治理函数被改名/移除会让守卫空转（失败模式④假绿），必须当场红。
		t.Fatalf("%s: 函数 %s 未找到——治理函数被改名/移除，形态守卫空转", fileName, funcName)
	}
	sawMake := false
	ast.Inspect(target.Body, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.BinaryExpr:
			if what, bad := tl2427LenOperand(node); bad {
				t.Errorf("%s:%d: %s——钳制式求和形态回归（新版 CodeQL #836-841 会重开，钳制救不了）",
					fileName, fset.Position(node.Pos()).Line, what)
			}
		case *ast.CallExpr:
			if fn, ok := node.Fun.(*ast.Ident); ok && fn.Name == "make" && len(node.Args) >= 2 {
				sawMake = true
				for _, arg := range node.Args[1:] {
					if tl2427HasAddSub(arg) {
						t.Errorf("%s:%d: make 尺寸/容量位含算术——直通形态回归（#836-841 会重开）",
							fileName, fset.Position(arg.Pos()).Line)
					}
				}
			}
		}
		return true
	})
	if !sawMake {
		t.Fatalf("%s: 函数 %s 内未发现 make——分配点丢失，形态守卫空转", fileName, funcName)
	}
}

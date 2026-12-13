package serve

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"testing"
)

// tl2207HasAddSub reports whether the expression tree contains an addition or
// subtraction anywhere — the overflow-prone sum shape CodeQL
// go/allocation-size-overflow keys on when it appears in a make size/cap
// position (tl2202 §1.5: the clamp-and-reassign form with `n+1` kept alert
// #370 open across ≥6 go rescans; the only twice-certified-closed shape in
// this repo is a size position with no +N arithmetic at all).
func tl2207HasAddSub(e ast.Expr) bool {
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

// tl2207ArithOp names the offending operator for the failure message.
func tl2207ArithOp(e ast.Expr) string {
	opStr := ""
	ast.Inspect(e, func(n ast.Node) bool {
		switch op := n.(type) {
		case *ast.BinaryExpr:
			if op.Op == token.ADD || op.Op == token.SUB {
				opStr = "binary " + op.Op.String()
				return false
			}
		case *ast.UnaryExpr:
			if op.Op == token.SUB {
				opStr = "unary -"
				return false
			}
		}
		return true
	})
	return opStr
}

// TestTL2207MakeSizesHaveNoArithmetic 破坏即红对偶（tl2207）：本文件所有
// make 的尺寸位/容量位禁加减算术。tl2176 的钳制式（n 钳到上界后
// `make([][]byte, n+1)`）被 CodeQL go/allocation-size-overflow 实证证伪——
// 滚合后 2026-12-12 当天 ≥6 轮 go 重扫 #370 仍 open（tl2202 §1.5，
// 「同形态先例已 closed」论证法对 allocation 族不成立）。本仓两代实证配方
// =尺寸位无算术：10-05 批 #53-#58/#61（internal/config/effort.go:79
// "Hint deliberately drops the +1"、internal/tool/builtin/linerange_edit.go:81
// 单一 len 容量提示、#58=internal/agent/session_collab_tools.go:758 常量上界）。
// 撤销 cap-hint 形态回 tl2176 钳制式（无论 exact-size `n+1` 还是
// cap 位 `n+1`）即红。
//
// 覆盖整个 history_delta.go 而不止 historyChain：#370 与其前身 #361 在同
// 一文件同族复发，本文件今后新增的 make 同样不得把 len+N 算术喂进尺寸位。
func TestTL2207MakeSizesHaveNoArithmetic(t *testing.T) {
	src, err := os.ReadFile("history_delta.go")
	if err != nil {
		t.Fatalf("read history_delta.go: %v", err)
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "history_delta.go", src, 0)
	if err != nil {
		t.Fatalf("parse history_delta.go: %v", err)
	}
	sawMake := false
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		fn, ok := call.Fun.(*ast.Ident)
		if !ok || fn.Name != "make" || len(call.Args) < 2 {
			return true
		}
		sawMake = true
		// 尺寸位 = 第二实参（exact-size make(T, n)）；第二实参为字面 0 时
		// 尺寸语义落在第三实参（cap-hint make(T, 0, n)）。两处都扫：回退
		// 形态既可能是 `make([][]byte, n+1)` 也可能是 `make([][]byte, 0, n+1)`。
		for _, arg := range call.Args[1:] {
			if tl2207HasAddSub(arg) {
				t.Errorf("history_delta.go:%d: make 尺寸/容量位含算术（%s）——tl2176 钳制式形态回归（#370 会重开）：%s",
					fset.Position(arg.Pos()).Line, tl2207ArithOp(arg), "size position must be a bare len/ident/constant, no +N")
			}
		}
		return true
	})
	if !sawMake {
		// 假绿护栏：文件里一个 make 都没有说明扫描空转（失败模式④），
		// 形态守卫必须真的看到分配点才算数。
		t.Fatal("no make call found in history_delta.go — the shape guard saw nothing; scan is vacuous")
	}
}

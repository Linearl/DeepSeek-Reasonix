package main

// manage_shell_pins_test.go — 包143 manage 簇二刷随件（破坏即红对偶：壳→域委托链直指钉）。
//
// D14 壳形态机械钉：簇内每个绑定壳方法的方法体只允许两类语句——
//   ① 锁的获取与释放（接收者字段锁或包级互斥量：Lock/RLock/TryLock 与 defer Unlock/RUnlock；
//      锁获取点留壳，评估报告 §6-2 铁律）；
//   ② 恰好一条对域包函数的委托调用 session.<domain>(...)（return 形式或语句形式）。
// 有人在壳里重新内联实现体（多出别的语句），或委托目标改名断链，本测试即红；
// 壳文件里新增 App 方法而未登记进针表，同样即红（新增即红）。

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"testing"
)

// manageShellPin names one binding shell: the App method and the domain
// function (package session) it must delegate to.
type manageShellPin struct {
	method string
	domain string
}

// manageShellPins: shell file → its App methods. Every func (a *App) declared
// in a listed file must be listed here (the completeness half of the pin).
var manageShellPins = map[string][]manageShellPin{
	"session_storage_migration_shells.go": {
		{method: "PlanSessionV4Backfill", domain: "PlanSessionV4Backfill"},
		{method: "RunSessionV4Backfill", domain: "RunSessionV4Backfill"},
		{method: "PlanSessionV5Import", domain: "PlanSessionV5Import"},
		{method: "RunSessionV5Import", domain: "RunSessionV5Import"},
		{method: "SessionV5StoreAvailable", domain: "SessionV5StoreAvailable"},
		{method: "SessionV5StoreLocation", domain: "SessionV5StoreLocation"},
	},
	"manage_sessions_shells.go": {
		{method: "CreateSessionGroup", domain: "CreateSessionGroup"},
		{method: "RenameSessionGroup", domain: "RenameSessionGroup"},
		{method: "DeleteSessionGroup", domain: "DeleteSessionGroup"},
		{method: "ReorderTopicInGroup", domain: "ReorderTopicInGroup"},
		{method: "CreateProjectGroup", domain: "CreateProjectGroup"},
		{method: "RenameProjectGroup", domain: "RenameProjectGroup"},
		{method: "DeleteProjectGroup", domain: "DeleteProjectGroup"},
		{method: "SetProjectGroup", domain: "SetProjectGroup"},
		{method: "ManageSessionsList", domain: "ManageSessionsList"},
		{method: "RollbackManageOperation", domain: "RollbackManageOperation"},
		{method: "ManageSessions", domain: "ManageSessions"},
		{method: "AgentManageSessions", domain: "ManageSessions"},
	},
}

// isMutexCall reports whether call is `<mutex-expr>.<name>` for one of names,
// where the mutex is a receiver field (a.mu) or a package-level var (mu).
func isMutexCall(call *ast.CallExpr, recv string, names map[string]bool) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || !names[sel.Sel.Name] {
		return false
	}
	switch x := sel.X.(type) {
	case *ast.Ident: // package-level mutex var
		return x.Name != recv
	case *ast.SelectorExpr: // receiver field: a.mu
		base, ok := x.X.(*ast.Ident)
		return ok && base.Name == recv
	}
	return false
}

var manageShellLockNames = map[string]bool{"Lock": true, "RLock": true, "TryLock": true}
var manageShellUnlockNames = map[string]bool{"Unlock": true, "RUnlock": true}

// isDomainCall reports whether expr is a call session.<name>(...).
func isDomainCall(expr ast.Expr, name string) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "session"
}

func TestPkg143ManageShellsDelegateThin(t *testing.T) {
	for file, pins := range manageShellPins {
		fset := token.NewFileSet()
		parsed, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatalf("%s: parse: %v", file, err)
		}
		byName := map[string]string{}
		for _, pin := range pins {
			byName[pin.method] = pin.domain
		}
		seen := map[string]bool{}
		for _, decl := range parsed.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || len(fd.Recv.List) == 0 || len(fd.Recv.List[0].Names) == 0 {
				continue
			}
			recvType, ok := fd.Recv.List[0].Type.(*ast.StarExpr)
			if !ok {
				continue
			}
			typeIdent, ok := recvType.X.(*ast.Ident)
			if !ok || typeIdent.Name != "App" {
				continue
			}
			recv := fd.Recv.List[0].Names[0].Name
			domain, pinned := byName[fd.Name.Name]
			if !pinned {
				t.Errorf("%s: func (a *App) %s is not registered in manageShellPins — add its pin (新增即红)", file, fd.Name.Name)
				continue
			}
			seen[fd.Name.Name] = true
			if fd.Body == nil {
				t.Errorf("%s: %s has no body", file, fd.Name.Name)
				continue
			}
			delegates := 0
			for i, stmt := range fd.Body.List {
				switch s := stmt.(type) {
				case *ast.ExprStmt:
					if call, ok := s.X.(*ast.CallExpr); ok && isMutexCall(call, recv, manageShellLockNames) {
						continue
					}
					if isDomainCall(s.X, domain) {
						delegates++
						continue
					}
					t.Errorf("%s: %s statement %d is neither a lock acquisition nor the session.%s delegation:\n\t%s",
						file, fd.Name.Name, i+1, domain, nodeString(fset, s.X))
				case *ast.DeferStmt:
					if isMutexCall(s.Call, recv, manageShellUnlockNames) {
						continue
					}
					t.Errorf("%s: %s statement %d defers something other than an unlock:\n\t%s",
						file, fd.Name.Name, i+1, nodeString(fset, s.Call))
				case *ast.ReturnStmt:
					if len(s.Results) != 1 || !isDomainCall(s.Results[0], domain) {
						t.Errorf("%s: %s returns something other than the single session.%s(...) call:\n\t%s",
							file, fd.Name.Name, domain, nodeString(fset, s))
					}
					delegates++
				default:
					t.Errorf("%s: %s statement %d is logic inside the binding shell (%T) — shells stay 3-5 lines, implementation belongs to the domain package:\n\t%s",
						file, fd.Name.Name, i+1, stmt, nodeString(fset, stmt))
				}
			}
			if delegates != 1 {
				t.Errorf("%s: %s delegates %d times, want exactly one session.%s call", file, fd.Name.Name, delegates, domain)
			}
		}
		for method := range byName {
			if !seen[method] {
				t.Errorf("%s: pinned method %s is not declared in the file — stale pin or a renamed shell", file, method)
			}
		}
	}
}

// nodeString renders a statement for the failure message (truncated: shells are
// short, and a long render means logic that should not be there at all).
func nodeString(fset *token.FileSet, node ast.Node) string {
	var buf bytes.Buffer
	if err := printer.Fprint(&buf, fset, node); err != nil {
		return "<unprintable>"
	}
	s := buf.String()
	if len(s) > 160 {
		s = s[:160] + "..."
	}
	return s
}

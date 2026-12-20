package main

import (
	"sort"
	"testing"
)

// nilReceiverFor parses the given rel/src pairs and runs the per-package
// redline the way the streaming scanner hands one directory over.
func nilReceiverFor(t *testing.T, files map[string]string) []Finding {
	t.Helper()
	rels := make([]string, 0, len(files))
	for rel := range files {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	var srcs []*sourceFile
	for _, rel := range rels {
		s := parseBytes(rel, []byte(files[rel]))
		if s == nil {
			t.Fatalf("fixture for %s failed to parse — the test must fail loudly, not skip silently", rel)
		}
		srcs = append(srcs, s)
	}
	return checkNilReceiverPkg(srcs)
}

// nilReceiverScanFor drives the per-directory batching the way run() does,
// so the directory (package) isolation is exercised end to end.
func nilReceiverScanFor(t *testing.T, files map[string]string) []Finding {
	t.Helper()
	rels := make([]string, 0, len(files))
	for rel := range files {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	var out []Finding
	for _, group := range groupByDir(rels) {
		var srcs []*sourceFile
		for _, rel := range group {
			s := parseBytes(rel, []byte(files[rel]))
			if s == nil {
				t.Fatalf("fixture for %s failed to parse — the test must fail loudly, not skip silently", rel)
			}
			srcs = append(srcs, s)
		}
		out = append(out, checkNilReceiverPkg(srcs)...)
	}
	return out
}

// markedDecl is the canonical marked type every negative test reuses.
const markedDecl = `//repolint:nil-receiver
type H struct {
    err error
}

func (h *H) failed() bool { return h != nil && h.err != nil }

func newH() *H { return &H{} }
`

// 1 破坏即红：标记类型的参数在非方法体内直访字段，必红且指到字段名所在行。
func TestNilReceiverFlagsParamFieldRead(t *testing.T) {
	src := "package p\n\n" + markedDecl + `
func use(h *H) error {
    return h.err
}
`
	found := nilReceiverFor(t, map[string]string{"a/a.go": src})
	if len(found) != 1 || found[0].Rule != ruleNilReceiver || found[0].Target != "H" {
		t.Fatalf("want one %s finding targeting H, got %+v", ruleNilReceiver, found)
	}
	if found[0].Line != 13 {
		t.Fatalf("finding should point at the field read (line 13), got line %d", found[0].Line)
	}
	if found[0].Weight != 1 {
		t.Fatalf("nil-receiver findings are pass/fail, got weight %d", found[0].Weight)
	}
}

// 2 豁免：该类型自身方法内的直访合法（这正是契约允许的唯一位置）。
func TestNilReceiverPassesOwnMethods(t *testing.T) {
	src := "package p\n\n" + markedDecl + `
func (h *H) report() error {
    return h.err
}

func (h H) reportValue() error {
    return h.err
}
`
	if found := nilReceiverFor(t, map[string]string{"a/a.go": src}); len(found) != 0 {
		t.Fatalf("the type's own methods must stay legal, got %+v", found)
	}
}

// 3 未标记类型的同样直访不红——规则只认显式声明。
func TestNilReceiverPassesUnmarkedTypes(t *testing.T) {
	src := "package p\n\ntype H struct {\n    err error\n}\n\nfunc use(h *H) error {\n    return h.err\n}\n"
	if found := nilReceiverFor(t, map[string]string{"a/a.go": src}); len(found) != 0 {
		t.Fatalf("an unmarked type must not trip the rule, got %+v", found)
	}
}

// 4 _test.go 内直访豁免。
func TestNilReceiverPassesTestFiles(t *testing.T) {
	src := "package p\n\n" + markedDecl + `
func use(h *H) error {
    return h.err
}
`
	if found := nilReceiverFor(t, map[string]string{"a/a_test.go": src}); len(found) != 0 {
		t.Fatalf("test files are out of scope by design, got %+v", found)
	}
}

// 5 构造器返回值被直访 → 红（跨文件构造器索引）。
func TestNilReceiverFlagsCtorCallRead(t *testing.T) {
	decls := "package p\n\n" + markedDecl
	use := "package p\n\nfunc use() error {\n    return newH().err\n}\n"
	found := nilReceiverFor(t, map[string]string{"a/a.go": decls, "a/use.go": use})
	if len(found) != 1 || found[0].Target != "H" {
		t.Fatalf("ctor result field read must be flagged once, got %+v", found)
	}
}

// 6 方法调用豁免：x.failed() 不是字段选择；字段链上再调方法同样合法。
func TestNilReceiverPassesMethodCalls(t *testing.T) {
	decls := "package p\n\n" + markedDecl + `
type host struct {
    h *H
}
`
	use := "package p\n\nfunc use(h *H, t host) bool {\n    return h.failed() || t.h.failed()\n}\n"
	if found := nilReceiverFor(t, map[string]string{"a/a.go": decls, "a/use.go": use}); len(found) != 0 {
		t.Fatalf("method calls must stay legal, got %+v", found)
	}
}

// 7 目录隔离：不同目录（不同包）的同名类型互不关联，未标记者不红。
func TestNilReceiverIsolatesDirectories(t *testing.T) {
	marked := "package p\n\n" + markedDecl + `
func use(h *H) error {
    return h.err
}
`
	unmarked := "package p\n\ntype H struct {\n    err error\n}\n\nfunc use(h *H) error {\n    return h.err\n}\n"
	found := nilReceiverScanFor(t, map[string]string{"a/a.go": marked, "b/b.go": unmarked})
	if len(found) != 1 || found[0].File != "a/a.go" {
		t.Fatalf("only the marked package's read must be flagged, got %+v", found)
	}
}

// 8 跨文件字段链 t.h.err：宿主结构体持 *H，链尾读 err 必红。
func TestNilReceiverFlagsFieldChain(t *testing.T) {
	decls := "package p\n\n" + markedDecl + `
type host struct {
    h *H
}
`
	use := "package p\n\nfunc use(t host) error {\n    return t.h.err\n}\n"
	found := nilReceiverFor(t, map[string]string{"a/a.go": decls, "a/use.go": use})
	if len(found) != 1 || found[0].Target != "H" {
		t.Fatalf("field chain t.h.err must be flagged once, got %+v", found)
	}
}

// 9 写访问同样是字段选择：h.err = err 必红。
func TestNilReceiverFlagsFieldWrite(t *testing.T) {
	src := "package p\n\n" + markedDecl + `
func poison(h *H) {
    h.err = errBoom
}
`
	found := nilReceiverFor(t, map[string]string{"a/a.go": src})
	if len(found) != 1 || found[0].Target != "H" {
		t.Fatalf("field write must be flagged, got %+v", found)
	}
}

// 10 &H{...} 与 new(H) 形态同样进网。
func TestNilReceiverFlagsCompositeAndNew(t *testing.T) {
	src := "package p\n\n" + markedDecl + `
func f() error {
    return (&H{}).err
}

func g() error {
    return new(H).err
}
`
	found := nilReceiverFor(t, map[string]string{"a/a.go": src})
	if len(found) != 2 {
		t.Fatalf("&H{} and new(H) reads must both be flagged, got %+v", found)
	}
}

// 11 构造器赋值传播：v := newH(); v.err 必红。
func TestNilReceiverFlagsCtorVarPropagation(t *testing.T) {
	src := "package p\n\n" + markedDecl + `
func f() error {
    v := newH()
    return v.err
}
`
	found := nilReceiverFor(t, map[string]string{"a/a.go": src})
	if len(found) != 1 || found[0].Target != "H" {
		t.Fatalf("ctor-assigned variable read must be flagged, got %+v", found)
	}
}

// 12 宁漏报不误报：range 变量、类型断言等识别不了的形态不红（对偶用例）。
func TestNilReceiverUnderreportsUnknownShapes(t *testing.T) {
	src := "package p\n\n" + markedDecl + `
func f(hs []*H) error {
    for _, h := range hs {
        if err := h.err; err != nil {
            return err
        }
    }
    return nil
}

func g(v any) error {
    if h, ok := v.(*H); ok {
        return h.err
    }
    return nil
}
`
	if found := nilReceiverFor(t, map[string]string{"a/a.go": src}); len(found) != 0 {
		t.Fatalf("unresolvable shapes are skipped by design, got %+v", found)
	}
}

// 13 作用域：内块重声明同名非 *X 变量后，外层绑定不得泄漏。
func TestNilReceiverScopeShadowing(t *testing.T) {
	src := "package p\n\n" + markedDecl + `
func f() error {
    h := newH()
    {
        h := "not a hash"
        _ = h
    }
    return h.err
}
`
	found := nilReceiverFor(t, map[string]string{"a/a.go": src})
	if len(found) != 1 {
		t.Fatalf("the outer binding stays live inside its own scope, got %+v", found)
	}
}

// 14 指令必须独占一行：拼进其它文字的行不构成声明。
func TestNilReceiverDirectiveMustOwnALine(t *testing.T) {
	src := "package p\n\n// see //repolint:nil-receiver for details\ntype H struct {\n    err error\n}\n\nfunc use(h *H) error {\n    return h.err\n}\n"
	if found := nilReceiverFor(t, map[string]string{"a/a.go": src}); len(found) != 0 {
		t.Fatalf("a non-owning mention must not count as a declaration, got %+v", found)
	}
}

// 15 守卫：nil-receiver 永不进入加权基线键集（零容忍，无 -update 吸收通道）。
func TestNilReceiverRuleNeverReachWeightedBaseline(t *testing.T) {
	for _, rule := range allRules {
		if rule == ruleNilReceiver {
			t.Fatalf("nil-receiver rule must not join the weighted allRules registry")
		}
	}
	if baselineFrom(nil).Limits[ruleNilReceiver] != 0 {
		t.Fatalf("-update must never write a nil-receiver entry into the baseline")
	}
}

// 16 门控剥离：无命中时 findings 原样透传，其它规则不受影响。
func TestNilReceiverGatePassesThroughClean(t *testing.T) {
	findings := []Finding{{File: "x.go", Line: 1, Rule: ruleEssay, Msg: "m", Weight: 1}}
	gateNilReceiver(&findings)
	if len(findings) != 1 || findings[0].Rule != ruleEssay {
		t.Fatalf("gate must leave non-nil-receiver findings untouched, got %+v", findings)
	}
}

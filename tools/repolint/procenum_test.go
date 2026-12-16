package main

import "testing"

func procenumFor(t *testing.T, rel, src string) []Finding {
	t.Helper()
	s := parseBytes(rel, []byte(src))
	if s == nil {
		t.Fatalf("fixture for %s failed to parse — the test must fail loudly, not skip silently", rel)
	}
	return checkProcEnum(s)
}

// 锚1 破坏即红：ticker + 全系统枚举同文件（分处两函数，恰是 TreeTracker 现结构）必红。
func TestProcEnumTickerFlagsFileLevelCombo(t *testing.T) {
	src := "package p\n" +
		"\n" +
		"import \"time\"\n" +
		"\n" +
		"var _ = time.Second\n" +
		"\n" +
		"func loop() {\n" +
		"\tt := time.NewTicker(500 * time.Millisecond)\n" +
		"\t_ = t\n" +
		"}\n" +
		"\n" +
		"func snap() {\n" +
		"\t_, _ = windows.CreateToolhelp32Snapshot(0, 0)\n" +
		"}\n"
	found := procenumFor(t, "internal/proc/tree_windows.go", src)
	if len(found) != 1 || found[0].Rule != ruleProcEnumTicker || found[0].Target != "CreateToolhelp32Snapshot" {
		t.Fatalf("want one %s on the snapshot call, got %+v", ruleProcEnumTicker, found)
	}
	if found[0].Line != 13 {
		t.Fatalf("finding should point at the snapshot call (line 13), got line %d", found[0].Line)
	}
}

// 锚1 合法形态：只有 ticker、只有枚举、或二者不同文件，均不报。
func TestProcEnumTickerPassesUnpairedShapes(t *testing.T) {
	tickerOnly := "package p\n\nimport \"time\"\n\nfunc loop() {\n\tt := time.NewTicker(time.Second)\n\t_ = t\n}\n"
	if found := procenumFor(t, "a/a.go", tickerOnly); len(found) != 0 {
		t.Fatalf("ticker without enumeration must pass, got %+v", found)
	}
	enumOnly := "package p\n\nfunc once() {\n\t_, _ = windows.CreateToolhelp32Snapshot(0, 0)\n}\n"
	if found := procenumFor(t, "a/b.go", enumOnly); len(found) != 0 {
		t.Fatalf("one-shot enumeration without a ticker must pass, got %+v", found)
	}
}

// 锚1 time.Tick 形态与 EnumProcesses 符号同样在网内。
func TestProcEnumTickerCoversTickAndEnumProcesses(t *testing.T) {
	src := "package p\n\nimport \"time\"\n\nfunc pump() {\n\tgo func() {\n\t\tfor range time.Tick(time.Second) {\n\t\t}\n\t}()\n}\n\nfunc count() uint32 {\n\tvar buf [4096]byte\n\tvar got uint32\n\tpsapi.EnumProcesses(&buf[0], uint32(len(buf)), &got)\n\treturn got\n}\n"
	found := procenumFor(t, "a/c.go", src)
	if len(found) != 1 || found[0].Target != "EnumProcesses" {
		t.Fatalf("want one finding on EnumProcesses, got %+v", found)
	}
}

// 锚2 破坏即红：循环内 tasklist 必红；ticker 所在函数体内的一次性 tasklist 也红。
func TestProcEnumCmdFlagsPeriodicContexts(t *testing.T) {
	inLoop := "package p\n\nfunc f() {\n\tfor {\n\t\t_ = exec.Command(\"tasklist\")\n" +
		"\t\tbreak\n\t}\n}\n"
	found := procenumFor(t, "x/loop.go", inLoop)
	if len(found) != 1 || found[0].Rule != ruleProcEnumCmd || found[0].Target != "tasklist" {
		t.Fatalf("loop-context tasklist must be flagged, got %+v", found)
	}
	withTicker := "package p\n\nimport \"time\"\n\nfunc g() {\n\tt := time.NewTicker(time.Second)\n" +
		"\t_ = t\n\t_ = exec.Command(\"wmic\", \"process\", \"list\")\n}\n"
	found = procenumFor(t, "x/tick.go", withTicker)
	if len(found) != 1 || found[0].Target != "wmic" {
		t.Fatalf("ticker-function wmic must be flagged, got %+v", found)
	}
}

// 锚2 合法形态：一次性诊断、非枚举命令、变量目标（保守不猜）均不报。
func TestProcEnumCmdPassesNonPeriodicShapes(t *testing.T) {
	oneShot := "package p\n\nfunc diag() {\n\t_ = exec.Command(\"tasklist\")\n}\n"
	if found := procenumFor(t, "x/one.go", oneShot); len(found) != 0 {
		t.Fatalf("one-shot tasklist outside loops/tickers must pass, got %+v", found)
	}
	otherCmd := "package p\n\nfunc f() {\n\tfor {\n\t\t_ = exec.Command(\"git\", \"status\")\n\t\tbreak\n\t}\n}\n"
	if found := procenumFor(t, "x/git.go", otherCmd); len(found) != 0 {
		t.Fatalf("non-enumerating command in a loop must pass, got %+v", found)
	}
	varTarget := "package p\n\nfunc f() {\n\tname := \"tasklist\"\n\tfor {\n\t\t_ = exec.Command(name)\n\t\tbreak\n\t}\n}\n"
	if found := procenumFor(t, "x/var.go", varTarget); len(found) != 0 {
		t.Fatalf("variable target is out of scope by design, got %+v", found)
	}
}

// 锚2 exe 后缀与大小写不敏感；CommandContext 同网。
func TestProcEnumCmdNormalizesTargets(t *testing.T) {
	src := "package p\n\nfunc f() {\n\tfor range c {\n\t\t_ = exec.CommandContext(ctx, \"PowerShell.EXE\", \"-Command\", \"ps\")\n\t}\n}\n"
	found := procenumFor(t, "x/ctx.go", src)
	if len(found) != 1 || found[0].Target != "powershell" {
		t.Fatalf("PowerShell.EXE via CommandContext must be flagged as powershell, got %+v", found)
	}
}

// 锚3 破坏即红：树轮询间隔跌破 500ms 地板必红；现值 500ms 与更慢值合法。
func TestProcEnumIntervalFloor(t *testing.T) {
	floor := "package p\n\nimport \"time\"\n\nvar defaultTreePollInterval = 500 * time.Millisecond\n"
	if found := procenumFor(t, "internal/proc/tree_windows.go", floor); len(found) != 0 {
		t.Fatalf("the pinned 500ms value must stay legal, got %+v", found)
	}
	slower := "package p\n\nimport \"time\"\n\nvar defaultTreePollInterval = 1 * time.Second\n"
	if found := procenumFor(t, "a/a.go", slower); len(found) != 0 {
		t.Fatalf("slower-than-floor interval must pass, got %+v", found)
	}
	under := "package p\n\nimport \"time\"\n\nvar defaultTreePollInterval = 100 * time.Millisecond\n"
	found := procenumFor(t, "internal/proc/tree_windows.go", under)
	if len(found) != 1 || found[0].Rule != ruleProcEnumInterval || found[0].Target != "defaultTreePollInterval" {
		t.Fatalf("sub-floor interval must be flagged, got %+v", found)
	}
	constForm := "package p\n\nimport \"time\"\n\nconst maxTreePollInterval = 499 * time.Millisecond\n"
	if found := procenumFor(t, "a/b.go", constForm); len(found) != 1 {
		t.Fatalf("const form under the floor must be flagged, got %+v", found)
	}
}

// 锚3 命名域收窄：不带 TreePollInterval 后缀的轮询常量不归此锚管。
func TestProcEnumIntervalScopedByName(t *testing.T) {
	src := "package p\n\nimport \"time\"\n\nconst sessionFileLockPollInterval = 25 * time.Millisecond\n"
	if found := procenumFor(t, "a/a.go", src); len(found) != 0 {
		t.Fatalf("non-tree poll constants are out of scope, got %+v", found)
	}
	unparseable := "package p\n\nimport \"time\"\n\nvar defaultTreePollInterval = someOtherConst\n"
	if found := procenumFor(t, "a/b.go", unparseable); len(found) != 0 {
		t.Fatalf("unparseable values must be skipped, not guessed, got %+v", found)
	}
}

// 白名单只豁免登记过的指纹，owner/reason 必须在场；还清的债必须以 stale 冒头。
func TestProcenumBaselineExemptsOnlyWhatItRecorded(t *testing.T) {
	old := Finding{File: "a.go", Line: 7, Rule: ruleProcEnumTicker, Target: "CreateToolhelp32Snapshot", Weight: 1}
	fresh := Finding{File: "b.go", Line: 2, Rule: ruleProcEnumCmd, Target: "tasklist", Weight: 1}
	b := &ProcenumBaseline{Violations: map[string]procenumBaselineEntry{
		desktopFingerprint(old.Rule, old.File, old.Target): {
			Rule: old.Rule, File: old.File, Target: old.Target,
			Owner: "fork-dev", Reason: "measured light poll",
		},
	}}
	kept, suppressed, stale := b.filter([]Finding{old, fresh})
	if suppressed != 1 || len(kept) != 1 || kept[0] != fresh || len(stale) != 0 {
		t.Fatalf("recorded debt exempted, fresh debt kept: kept=%v suppressed=%d stale=%v", kept, suppressed, stale)
	}
	kept, suppressed, stale = b.filter([]Finding{fresh})
	if suppressed != 0 || len(kept) != 1 || len(stale) != 1 || stale[0].File != "a.go" || stale[0].Owner != "fork-dev" {
		t.Fatalf("repaid debt must surface as stale with its owner: kept=%v suppressed=%d stale=%v", kept, suppressed, stale)
	}
}

func TestProcenumBaselineLoadsEmptyWhenMissing(t *testing.T) {
	b, err := loadProcenumBaseline(t.TempDir() + "/absent.json")
	if err != nil {
		t.Fatalf("missing snapshot must load empty, got %v", err)
	}
	if kept, suppressed, _ := b.filter([]Finding{{File: "a.go", Rule: ruleProcEnumTicker, Weight: 1}}); len(kept) != 1 || suppressed != 0 {
		t.Fatalf("empty snapshot exempts nothing: kept=%v suppressed=%d", kept, suppressed)
	}
}

// 白名单文件与 TreeTracker 现态耦合：登记的 (rule,file,target) 三元组必须
// 与真实源码形状产出的 finding 完全一致，否则登记即腐烂。
func TestProcenumBaselineFileCoversTreeTrackerShape(t *testing.T) {
	b, err := loadProcenumBaseline("procenum-baseline.json")
	if err != nil {
		t.Fatalf("procenum-baseline.json must load: %v", err)
	}
	src := "package p\n\nimport (\n\t\"time\"\n\t\"golang.org/x/sys/windows\"\n)\n\n" +
		"var defaultTreePollInterval = 500 * time.Millisecond\n\n" +
		"func loop() {\n\tticker := time.NewTicker(defaultTreePollInterval)\n\t_ = ticker\n}\n\n" +
		"func snapshot() {\n\tsnap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)\n" +
		"\t_ = snap\n\t_ = err\n}\n"
	found := procenumFor(t, "internal/proc/tree_windows.go", src)
	if len(found) != 1 || found[0].Rule != ruleProcEnumTicker ||
		found[0].File != "internal/proc/tree_windows.go" || found[0].Target != "CreateToolhelp32Snapshot" {
		t.Fatalf("tree_windows.go shape must produce exactly the registered finding, got %+v", found)
	}
	kept, suppressed, stale := b.filter(found)
	if suppressed != 1 || len(kept) != 0 || len(stale) != 0 {
		t.Fatalf("registered TreeTracker state must be exempt: kept=%v suppressed=%d stale=%v", kept, suppressed, stale)
	}
}

// 三锚不进加权基线：-update 永远不能把红线债写进可放宽的预算表。
func TestProcEnumRulesNeverReachWeightedBaseline(t *testing.T) {
	for _, rule := range allRules {
		if isProcEnumRule(rule) {
			t.Fatalf("procenum rule %s must not join the weighted allRules registry", rule)
		}
	}
}

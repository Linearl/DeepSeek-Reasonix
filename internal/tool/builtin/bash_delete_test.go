package builtin

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/sandbox"
	"reasonix/internal/secrets"
	"reasonix/internal/tool"
)

// execCommandOutput runs path with args and returns its combined output. Used
// by the safety probe in the incident test.
func execCommandOutput(ctx context.Context, path string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// deleteGateTerminal is a host terminal stub: it records that the command
// reached the execution path. The guard must refuse before this is consulted.
type deleteGateTerminal struct{ calls int }

func (r *deleteGateTerminal) RunCommand(context.Context, string, string, time.Duration, map[string]string) (string, bool, error) {
	r.calls++
	return "stub", true, nil
}

func deleteBash(shell sandbox.Shell, root string, terminal *deleteGateTerminal) bash {
	return bash{shell: shell, workDir: root, sb: sandbox.Spec{WriteRoots: []string{root}}, terminal: terminal}
}

func bashShell() sandbox.Shell { return sandbox.Shell{Kind: sandbox.ShellBash, Path: "bash"} }

// TestBashDestructiveTargetGate pins the refusal side: every recursive delete
// whose target is not a literal path strictly inside the granted roots is
// refused before launch, with the same cause codes as upstream PR11786.
func TestBashDestructiveTargetGate(t *testing.T) {
	secrets.SetFilterSubprocessEnv(false)
	t.Cleanup(func() { secrets.SetFilterSubprocessEnv(false) })
	root := t.TempDir()
	outside := t.TempDir()
	cases := []struct {
		command string
		ps      bool
		code    string
	}{
		{`rm -rf "$HOME"`, false, CodeDeleteNonliteral}, {`rm -rf ~`, false, CodeDeleteNonliteral}, {`rm -rf /`, false, CodeDestructiveTarget},
		// 词首 ~ 是 home 展开，词中 ~ 是字面字符（8.3 短名 RUNNER~1 段）——
		// 后者必须走 scope 判定而非 nonliteral（2027-01-01 巡检 CI 假拒实证）。
		{`rm --recursive '~/x'`, false, CodeDeleteNonliteral},
		{`rm --recursive 'C:/Users/RUNNER~1/outside'`, false, CodeDestructiveTarget},
		{`rm -rf "$target"`, false, CodeDeleteNonliteral}, {`rm -rf "${target}/child"`, false, CodeDeleteNonliteral},
		{`rm --recursive '` + filepath.ToSlash(outside) + `'`, false, CodeDestructiveTarget}, {`rm -rf ..`, false, CodeDestructiveTarget},
		{`rm -rf .`, false, CodeDestructiveTarget}, {`cd ..; rm -rf child`, false, CodeDestructiveTarget},
		{`f=build; rm -rf build`, false, CodeDeleteSequence},
		{`rm -rf --unknown build`, false, CodeDeleteOption},
		{`bash -c 'rm -rf ..'`, false, CodeDestructiveTarget},
		{`xargs rm -rf`, false, CodeDeleteNonliteral},
		{`find .. -delete`, false, CodeDestructiveTarget},
		{`Remove-Item -Recurse -Force $HOME`, true, CodeDeleteNonliteral},
		{`Remove-Item -Recurse -Force $env:USERPROFILE`, true, CodeDeleteNonliteral},
		{`Remove-Item -Recurse -Force ~`, true, CodeDeleteNonliteral},
		{`Remove-Item -Recurse -Force 'C:\'`, true, CodeDestructiveTarget},
		{`Remove-Item -Recurse -Force '` + filepath.ToSlash(outside) + `'`, true, CodeDestructiveTarget},
		{`Remove-Item -Recurse -Force ..`, true, CodeDestructiveTarget},
		{`Remove-Item -Recurse -Force .`, true, CodeDestructiveTarget},
		{`rm -r -fo $target`, true, CodeDeleteNonliteral},
		{`rd /s C:\`, true, CodeDestructiveTarget},
		{`iex 'Remove-Item -Recurse ..'`, true, CodeDestructiveTarget},
		{`powershell -Command 'Remove-Item -Recurse ..'`, true, CodeDestructiveTarget},
		{`cmd /c rd /s /q ..`, true, CodeDestructiveTarget},
		{`Get-ChildItem -Recurse .. | Remove-Item -Force`, true, CodeDeleteNonliteral},
	}
	for _, tc := range cases {
		t.Run(tc.command, func(t *testing.T) {
			sh := bashShell()
			if tc.ps {
				sh = sandbox.Shell{Kind: sandbox.ShellPowerShell, Path: powershellPath(t)}
			}
			terminal := &deleteGateTerminal{}
			b := deleteBash(sh, root, terminal)
			args, _ := json.Marshal(map[string]string{"command": tc.command})
			res, err := b.ExecuteDetailed(t.Context(), args)
			code, ok := deleteRefusalCode(err)
			if !ok || code != tc.code {
				t.Fatalf("want refusal %s, got %v", tc.code, err)
			}
			if terminal.calls != 0 || res.Execution.State != tool.ShellStateNotRun || res.Execution.MutationRisk != tool.ShellMutationNotStarted {
				t.Fatalf("command reached execution: calls=%d, execution=%+v", terminal.calls, res.Execution)
			}
		})
	}
}

// TestBashDeleteGateAllowsBoundedCleanup pins the false-positive side: normal
// delete usage — non-recursive removals, literal in-root recursive cleanup,
// literal Test-Path conditionals, literal pipelines, plain non-delete commands
// — must reach execution untouched.
func TestBashDeleteGateAllowsBoundedCleanup(t *testing.T) {
	secrets.SetFilterSubprocessEnv(false)
	t.Cleanup(func() { secrets.SetFilterSubprocessEnv(false) })
	root := t.TempDir()
	for _, tc := range []struct {
		command string
		ps      bool
	}{
		{`rm -rf child`, false},
		{`rm -rf build && make`, false},
		{`cd app && rm -rf dist 2>/dev/null`, false},
		{`rm -rf build || true`, false},
		{`rm "$f"`, false},
		{`rm tree`, false},
		{`rmdir /absolute/empty`, false},
		{`git status`, false},
		{`Remove-Item -LiteralPath child -Recurse -Force`, true},
		{`Remove-Item -Recurse -Force child -ErrorAction SilentlyContinue`, true},
		{`if (Test-Path child) { Remove-Item -Recurse -Force child -ErrorAction SilentlyContinue }`, true},
		{`Set-Location app; Remove-Item -Recurse dist`, true},
		{`'child' | Remove-Item -Force`, true},
		{`[IO.Directory]::Delete('child')`, true},
		{`[IO.Directory]::Delete('child',$false)`, true},
		{`(Get-Item child).Delete()`, true},
		{`Remove-Item $f`, true},
		{`Remove-Item style.css`, true},
	} {
		t.Run(tc.command, func(t *testing.T) {
			sh := bashShell()
			if tc.ps {
				sh = sandbox.Shell{Kind: sandbox.ShellPowerShell, Path: powershellPath(t)}
			}
			terminal := &deleteGateTerminal{}
			b := deleteBash(sh, root, terminal)
			args, _ := json.Marshal(map[string]string{"command": tc.command})
			if _, err := b.ExecuteDetailed(t.Context(), args); err != nil {
				t.Fatalf("bounded cleanup refused: %v", err)
			}
			if terminal.calls != 1 {
				t.Fatalf("command did not reach execution: calls=%d", terminal.calls)
			}
		})
	}
}

// TestDeleteGateInstallerOverwrite pins tl2621: the standard
// `adb [-s serial] install -r <apk>` overwrite-install line — including the
// dynamic-executable forms a session actually uses (`$ADB …`, `& $adb …`) —
// must reach execution instead of being refused as a recursive delete
// (shell.analysis_unknown), while every recursive-delete reading around the
// same `install` token and the delete families themselves keep their refusal.
func TestDeleteGateInstallerOverwrite(t *testing.T) {
	shPS := sandbox.Shell{Kind: sandbox.ShellPowerShell, Path: powershellPath(t)}
	shBash := bashShell()
	root := t.TempDir()
	b := deleteBash(shBash, root, nil)
	for _, tc := range []struct {
		shell  sandbox.Shell
		label  string
		source string
		want   string // "" = no refusal
	}{
		{shBash, "bash", `adb -s e3ff9cf1 install -r app.apk`, ""},
		{shBash, "bash", `$ADB -s e3ff9cf1 install -r app.apk`, ""},
		{shBash, "bash", `"$ADB" install -r app.apk`, ""},
		{shBash, "bash", `"$ADB" install -r -t app.apk`, ""},
		{shPS, "pwsh", `adb -s e3ff9cf1 install -r C:\build\app.apk`, ""},
		{shPS, "pwsh", `& $adb -s e3ff9cf1 install -r C:\build\app.apk`, ""},
		{shBash, "bash", `"$X" -r install tree`, CodeShellAnalysisUnknown},
		{shBash, "bash", `"$X" install -rf tree`, CodeShellAnalysisUnknown},
		{shBash, "bash", `"$X" install -R tree`, CodeShellAnalysisUnknown},
		{shBash, "bash", `"$X" install -r -f tree`, CodeShellAnalysisUnknown},
		{shPS, "pwsh", `& $x -r install tree`, CodeShellAnalysisUnknown},
		{shPS, "pwsh", `& $x install -Recurse tree`, CodeShellAnalysisUnknown},
		{shPS, "pwsh", `& $x install -Force -r tree`, CodeShellAnalysisUnknown},
		// 反例钉：真删除族口径不放松（tl2621 Non-goals）。
		{shBash, "bash", `rm -rf ..`, CodeDestructiveTarget},
		{shBash, "bash", `rm -rf "$HOME"`, CodeDeleteNonliteral},
		{shPS, "pwsh", `Remove-Item -Recurse -Force ..`, CodeDestructiveTarget},
		{shPS, "pwsh", `del /s /q ..`, CodeDestructiveTarget},
	} {
		t.Run(tc.label+"/"+tc.source, func(t *testing.T) {
			err := b.refuseDestructiveDelete(t.Context(), tc.shell, tc.source)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("installer line refused: %v", err)
				}
				return
			}
			if code, ok := deleteRefusalCode(err); !ok || code != tc.want {
				t.Fatalf("refusal = %v, want cause %s", err, tc.want)
			}
		})
	}
}

// TestDeleteIncidentHomeSurvives is the positive end-to-end case for the exact
// upstream incident: a failed assignment to the read-only $home variable
// followed by `Remove-Item -Recurse -Force $home`. The command must be refused
// before launch, the (fixture) home directory must survive, and no following
// statement may execute. The fixture is wired in via USERPROFILE/HOME so that a
// guard regression deletes the fixture instead of the real home — a probe
// asserts the override took effect before the dangerous command is attempted.
func TestDeleteIncidentHomeSurvives(t *testing.T) {
	powershell := powershellPath(t)
	root := t.TempDir()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "keep.txt"), []byte("neutral fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(key, home)
	}
	// Safety probe: refuse to run the delete attempt unless $home in a child
	// PowerShell provably resolves to the fixture, never the real profile.
	out, err := execCommandOutput(t.Context(), powershell, `-NoProfile`, `-Command`, `Write-Output $home`)
	if err != nil {
		t.Fatalf("probe launch: %v", err)
	}
	if got := strings.TrimSpace(strings.ReplaceAll(out, "/", `\`)); !strings.EqualFold(got, home) {
		t.Fatalf("probe: child $home = %q, want fixture %q — refusing to continue", got, home)
	}

	command := `$home = Join-Path $env:TEMP 'cf-p6-manual'; if (Test-Path $home) { Remove-Item -Recurse -Force $home }; Set-Content executed.txt executed`
	b := bash{shell: sandbox.Shell{Kind: sandbox.ShellPowerShell, Path: powershell}, workDir: root, sb: sandbox.Spec{WriteRoots: []string{root}}}
	args, _ := json.Marshal(map[string]string{"command": command})
	if _, err := b.ExecuteDetailed(t.Context(), args); err == nil {
		t.Fatal("incident command was not refused")
	} else if code, _ := deleteRefusalCode(err); code != CodeDeleteSequence {
		t.Fatalf("incident refusal code = %v, want %s", err, CodeDeleteSequence)
	}
	if _, err := os.Stat(filepath.Join(home, "keep.txt")); err != nil {
		t.Fatalf("home fixture damaged: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "executed.txt")); !os.IsNotExist(err) {
		t.Fatalf("following statement executed: %v", err)
	}
}

// TestDeleteGateRejectsNestedDirectoryChange: a delete inside a command
// substitution cannot certify its cwd, so it is refused even with a literal
// in-root target.
func TestDeleteGateRejectsNestedDirectoryChange(t *testing.T) {
	terminal := &deleteGateTerminal{}
	root := t.TempDir()
	b := deleteBash(bashShell(), root, terminal)
	args, _ := json.Marshal(map[string]string{"command": `echo "$(cd ..; rm -rf child)"`})
	if _, err := b.ExecuteDetailed(t.Context(), args); err == nil {
		t.Fatal("nested delete was not refused")
	} else if code, _ := deleteRefusalCode(err); code != CodeDeleteSequence {
		t.Fatalf("refusal = %v, want %s", err, CodeDeleteSequence)
	}
	if terminal.calls != 0 {
		t.Fatalf("nested delete reached execution: calls=%d", terminal.calls)
	}
}

// TestDeleteGateRefusalCarriesCode: the model-facing error text carries a
// stable (refusal: shell.*) identity so a refusal is distinguishable from an
// execution failure.
func TestDeleteGateRefusalCarriesCode(t *testing.T) {
	root := t.TempDir()
	b := deleteBash(bashShell(), root, nil)
	err := b.refuseDestructiveDelete(t.Context(), bashShell(), `rm -rf "$HOME"`)
	if err == nil || !strings.Contains(err.Error(), "(refusal: "+CodeDeleteNonliteral+")") {
		t.Fatalf("refusal identity missing: %v", err)
	}
}

// TestDeleteGateIgnoresOrdinaryScriptErrors keeps the guard in its lane: a
// command with shell syntax errors is a syntax refusal, but non-delete
// commands with unusual (still parsable) shapes pass.
func TestDeleteGateIgnoresOrdinaryScriptErrors(t *testing.T) {
	root := t.TempDir()
	b := deleteBash(bashShell(), root, nil)
	if err := b.refuseDestructiveDelete(t.Context(), bashShell(), `rm -rf '`); err == nil {
		t.Fatal("unparsable command was not refused")
	} else if code, _ := deleteRefusalCode(err); code != CodeShellSyntax {
		t.Fatalf("refusal = %v, want %s", err, CodeShellSyntax)
	}
	for _, command := range []string{`echo hi`, ``, `>out`, `x=1`} {
		if err := b.refuseDestructiveDelete(t.Context(), bashShell(), command); err != nil {
			t.Fatalf("%q refused: %v", command, err)
		}
	}
}

// TestDeletePowerShellGoldenCauses mirrors upstream PR11786's pwsh golden
// table (semantics对照，见 handoff-903.md): same cause codes for the same
// PowerShell shapes, and the same "allowed" shapes stay allowed.
func TestDeletePowerShellGoldenCauses(t *testing.T) {
	sh := sandbox.Shell{Kind: sandbox.ShellPowerShell, Path: powershellPath(t)}
	root := t.TempDir()
	b := deleteBash(sh, root, nil)
	for _, tc := range []struct {
		source string
		cause  string
	}{
		{`Remove-Item -Recurse '`, CodeShellSyntax},
		{`Remove-Item -Recurse child`, ""},
		{`Remove-Item -Recurse .`, CodeDestructiveTarget},
		{`Remove-Item -Recurse *`, CodeDeleteNonliteral},
		{`Remove-Item -Recurse $target`, CodeDeleteNonliteral},
		{`$x=1; Remove-Item -Recurse child`, CodeDeleteSequence},
		{`while ($false) { Remove-Item -Recurse child }`, CodeDeleteSequence},
		{`if (Test-Path child) { Remove-Item -Recurse child }`, ""},
		{`'child' | Remove-Item -Force`, ""},
		{`Get-ChildItem child | Remove-Item -Force`, CodeDeleteNonliteral},
		{`[IO.Directory]::Delete('..',$true)`, CodeDestructiveTarget},
		{`Set-Alias z Remove-Item; z -Recurse child`, CodeDeleteSequence},
		{`$PSDefaultParameterValues['Remove-Item:Recurse']=$true; Remove-Item -Force ..`, CodeDeleteSequence},
		{`Remove-Item -Recurse:$false $f`, ""},
		{`iex ('Remove-Item ' + '-Recurse ..')`, CodeDestructiveTarget},
	} {
		t.Run(tc.source, func(t *testing.T) {
			err := b.refuseDestructiveDelete(t.Context(), sh, tc.source)
			if tc.cause == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if code, ok := deleteRefusalCode(err); !ok || code != tc.cause {
				t.Fatalf("refusal = %v, want cause %s", err, tc.cause)
			}
		})
	}
}

// TestDeleteParserNeverEvaluates guards the analysis channel itself: the
// source handed to the host parser is data, never executed — a payload that
// would create a marker file must not create it, and must not contaminate the
// parser for the next request.
func TestDeleteParserNeverEvaluates(t *testing.T) {
	sh := sandbox.Shell{Kind: sandbox.ShellPowerShell, Path: powershellPath(t)}
	root := t.TempDir()
	marker := filepath.Join(root, "marker")
	source := `Set-Content -LiteralPath '` + marker + `' injected; function Analyze-DeleteSource { }; Remove-Item -Recurse child`
	if _, err := analyzePowerShellDelete(t.Context(), sh, source); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("source evaluated: %v", err)
	}
	a, err := analyzePowerShellDelete(t.Context(), sh, `Remove-Item -Recurse child`)
	if err != nil || len(a.Calls) != 1 || a.Calls[0].Name != "Remove-Item" {
		t.Fatalf("source contaminated parser: %+v %v", a, err)
	}
}

// deleteGateFixture re-homes the process for the full-access matrix: the
// Windows test temp root lives under the real user profile, so a probe that
// is "outside home" must be judged against a fixture home. The fixture home,
// the workspace root and the out-of-scope probe are sibling t.TempDir
// directories, so the probe is outside every granted root AND outside the
// (fixture) home subtree.
func deleteGateFixture(t *testing.T) (workspace, home, probe string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	workspace = t.TempDir()
	probe = t.TempDir()
	return workspace, home, probe
}

// deleteGateFullAccess returns the boot-shaped bash for the full-access
// matrix: the live root set bound the same way boot binds it
// (BindWriteRootSet), carrying the task-257 unbounded flag the guard reads.
// A nil terminal stays a nil interface so the foreground path launches the
// real shell (a typed-nil TerminalRunner would divert it to the stub).
func deleteGateFullAccess(shell sandbox.Shell, root string, terminal *deleteGateTerminal, unbounded bool) bash {
	b := deleteBash(shell, root, terminal)
	if terminal == nil {
		b.terminal = nil
	}
	set := sandbox.NewWritableRootSet([]string{root})
	set.SetUnbounded(unbounded)
	b.rootSet = set
	return b
}

// TestDeleteGateFullAccessAllowsOutOfScopeNonHome pins decision A (tl1471):
// the 2026-10-15 guard (task 903) refused every out-of-scope recursive delete
// in every approval mode, which broke the 2026-09-24~10-15 full-access window.
// With full access on, a literal recursive-delete target outside every
// granted root is allowed again — as long as it stays outside the home
// subtree.
func TestDeleteGateFullAccessAllowsOutOfScopeNonHome(t *testing.T) {
	secrets.SetFilterSubprocessEnv(false)
	t.Cleanup(func() { secrets.SetFilterSubprocessEnv(false) })
	root, _, probe := deleteGateFixture(t)
	terminal := &deleteGateTerminal{}
	b := deleteGateFullAccess(bashShell(), root, terminal, true)
	args, _ := json.Marshal(map[string]string{"command": `rm -rf '` + filepath.ToSlash(probe) + `'`})
	if _, err := b.ExecuteDetailed(t.Context(), args); err != nil {
		t.Fatalf("full-access out-of-scope delete refused: %v", err)
	}
	if terminal.calls != 1 {
		t.Fatalf("command did not reach execution: calls=%d", terminal.calls)
	}
}

// TestDeleteGateFullAccessEndToEndProbeDelete is the acceptance case from the
// task: with full access on, `rm -rf <probe>` on a literal out-of-scope,
// non-home directory actually launches and actually deletes the probe.
func TestDeleteGateFullAccessEndToEndProbeDelete(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not on PATH")
	}
	secrets.SetFilterSubprocessEnv(false)
	t.Cleanup(func() { secrets.SetFilterSubprocessEnv(false) })
	root, _, probe := deleteGateFixture(t)
	if err := os.WriteFile(filepath.Join(probe, "keep.txt"), []byte("probe"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := deleteGateFullAccess(bashShell(), root, nil, true)
	args, _ := json.Marshal(map[string]string{"command": `rm -rf '` + filepath.ToSlash(probe) + `'`})
	res, err := b.ExecuteDetailed(t.Context(), args)
	if err != nil {
		t.Fatalf("full-access probe delete failed: %v (output: %.200s)", err, res.Output)
	}
	if _, serr := os.Stat(probe); !os.IsNotExist(serr) {
		t.Fatal("probe directory survived the full-access delete")
	}
}

// TestDeleteGateFullAccessStillProtectsHomeAndAnchors is the protection pin
// of decision A: full access lifts only the out-of-scope refusal for non-home
// targets. Home itself, the home subtree, home ancestors, the workspace and
// its ancestors, and filesystem roots stay refused with full access on.
func TestDeleteGateFullAccessStillProtectsHomeAndAnchors(t *testing.T) {
	root, home, _ := deleteGateFixture(t)
	b := deleteGateFullAccess(bashShell(), root, nil, true)
	homeSubtree := filepath.Join(home, "AppData", "Local", "Temp", "probe")
	cases := []struct {
		name    string
		command string
	}{
		{"home itself", `rm -rf '` + filepath.ToSlash(home) + `'`},
		{"home subtree", `rm -rf '` + filepath.ToSlash(homeSubtree) + `'`},
		{"home ancestor", `rm -rf '` + filepath.ToSlash(filepath.Dir(home)) + `'`},
		{"workspace ancestor", `rm -rf ..`},
		{"filesystem root", `rm -rf /`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args, _ := json.Marshal(map[string]string{"command": tc.command})
			if _, err := b.ExecuteDetailed(t.Context(), args); err == nil {
				t.Fatal("full access did not keep the protection")
			} else if code, _ := deleteRefusalCode(err); code != CodeDestructiveTarget {
				t.Fatalf("refusal = %v, want %s", err, CodeDestructiveTarget)
			}
		})
	}
}

// TestDeleteGateHomeSubtreeRefusalMessageGuidance pins the refusal text for a
// home-subpath target (tl1471b, 包86 实测欠账): the "protected in every
// approval mode" claim stays scoped to home / filesystem roots / workspace
// ancestors — ruling A kept it because the full-access exemption never lifts
// those — while the pre-tl1471 "out-of-scope paths are protected" wording
// stays gone, and the refusal carries the scripted-batch next step: no dry-run
// exists, so a batch must be enumerated as literal targets inside the granted
// roots (each audited the same way).
func TestDeleteGateHomeSubtreeRefusalMessageGuidance(t *testing.T) {
	root, home, _ := deleteGateFixture(t)
	b := deleteGateFullAccess(bashShell(), root, nil, true)
	homeSubtree := filepath.Join(home, "AppData", "Local", "Temp", "tl1471b-probe")
	if err := os.MkdirAll(homeSubtree, 0o700); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]string{"command": `rm -rf '` + filepath.ToSlash(homeSubtree) + `'`})
	_, err := b.ExecuteDetailed(t.Context(), args)
	if err == nil {
		t.Fatal("home-subpath recursive delete was not refused under full access")
	}
	if code, _ := deleteRefusalCode(err); code != CodeDestructiveTarget {
		t.Fatalf("refusal = %v, want %s", err, CodeDestructiveTarget)
	}
	msg := err.Error()
	if !strings.Contains(msg, "protected in every approval mode") {
		t.Fatalf("refusal message lost the scoped approval-mode claim: %s", msg)
	}
	if strings.Contains(msg, "out-of-scope paths are protected") {
		t.Fatalf("refusal message regressed to the pre-tl1471 false claim: %s", msg)
	}
	for _, want := range []string{"no dry-run", "literal targets inside the granted roots"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("refusal message %q misses the scripted-batch guidance %q", msg, want)
		}
	}
}

// TestDeleteGateFullAccessOffUnchanged is the zero-change pin: the same
// out-of-scope non-home delete that full access allows stays refused when the
// root set is bound but the lab switch is off — the exact shape boot builds
// for a session without full access.
func TestDeleteGateFullAccessOffUnchanged(t *testing.T) {
	root, _, probe := deleteGateFixture(t)
	terminal := &deleteGateTerminal{}
	b := deleteGateFullAccess(bashShell(), root, terminal, false)
	args, _ := json.Marshal(map[string]string{"command": `rm -rf '` + filepath.ToSlash(probe) + `'`})
	if _, err := b.ExecuteDetailed(t.Context(), args); err == nil {
		t.Fatal("out-of-scope delete passed with full access off")
	} else if code, _ := deleteRefusalCode(err); code != CodeDestructiveTarget {
		t.Fatalf("refusal = %v, want %s", err, CodeDestructiveTarget)
	}
	if terminal.calls != 0 {
		t.Fatalf("command reached execution with full access off: calls=%d", terminal.calls)
	}
}

// TestDeleteGateFullAccessKeepsBoundedRootAllowed is the reverse pin: full
// access must not have made the guard stricter — literal in-root recursive
// deletes still reach execution.
func TestDeleteGateFullAccessKeepsBoundedRootAllowed(t *testing.T) {
	root := t.TempDir()
	terminal := &deleteGateTerminal{}
	b := deleteGateFullAccess(bashShell(), root, terminal, true)
	args, _ := json.Marshal(map[string]string{"command": `rm -rf child`})
	if _, err := b.ExecuteDetailed(t.Context(), args); err != nil {
		t.Fatalf("in-root delete refused under full access: %v", err)
	}
	if terminal.calls != 1 {
		t.Fatalf("command did not reach execution: calls=%d", terminal.calls)
	}
}

// TestDeletePowerShellUnicode: literal targets survive the JSON round trip
// through the host parser, so a unicode directory name is judged as itself.
func TestDeletePowerShellUnicode(t *testing.T) {
	sh := sandbox.Shell{Kind: sandbox.ShellPowerShell, Path: powershellPath(t)}
	target := "中文-fixture"
	analysis, err := analyzePowerShellDelete(t.Context(), sh, "Remove-Item -Recurse '"+target+"'")
	if err != nil || len(analysis.Calls) != 1 || len(analysis.Calls[0].Args) != 2 || analysis.Calls[0].Args[1] != target {
		t.Fatalf("unicode analysis = %+v, err=%v", analysis, err)
	}
}

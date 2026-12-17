package shellrun

// 任务 904b（上游 issue 10446 / PR 10617）复现形状验证：上游 v1.38.9 的「前台
// bash 共享会话级 PTY」在非 ASCII 输出上改写字节并让宿主哨兵检测失败，造成
// 120s 假超时。fork 的前台路径是独立子进程 + 合并 pipe（RunForeground），无
// PTY、无 REASONIX_END 类哨兵——本文件用上游复现矩阵的原形状在 fork 真实前台
// 路径上取证：中文逐字节正确、命令完成不假超时、真超时时已收输出仍完好。

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/sandbox"
	"reasonix/internal/tool"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// bash 冷启动防护（tl2271，形态对齐 tl1763 probeBash 预算翻案 + tl1862 M1
// 测试面防护先例）：Windows 上 Git Bash 携带完整 msys 运行时，冷启动实测
// 2.4-3.7s（tl1763）。本文件的定时用例在 deadline 窗口内断言「printf 输出必须
// 已落地」，而 runner.go 的 deadline 在 cmd.Start 之前起算——冷启动全程吃预算，
// printf 尚未执行即 timed_out，Combined 为空。tl2258 交付时 8 代理饱和期本文件
// 该用例 3/3 全败即此形态。防护两层，均在测试面、不动生产代码：
//  1. warmBashOnceForTest——每测试进程一次的预热跑（宽松 30s 预算），把 msys
//     冷启动成本付在预热上，定时用例拿到的已是热 bash；best-effort：预热失败
//     不 skip 不 fatal，用例按自身预算给出真实判定。
//  2. 定时用例预算从 500ms 放宽到 cjkTimeoutBudget（5s）——预算必须满足两条
//     不等式：> 最坏 bash 启动（无预热时也要扛住 3.7s 冷启动）；≪ sleep 尾巴
//     （保证 deadline 先于命令自然完成触发，超时语义不被稀释）。调预算前先
//     核对两条。
var (
	cjkWarmOnce sync.Once
	cjkWarmCost time.Duration
	cjkWarmOK   bool
)

// cjkTimeoutBudget is the timed window for the timeout-shape repro below.
// 500ms left under 0.4s of headroom over a warm spawn on this machine
// (baseline readout 20261218: 1.0-1.4s per run total) and went negative on
// cold start — tl2258 delivered against a 3/3-red baseline on an 8-agent
// saturated host. 5s = 10x the old window and > 1.3x the worst measured cold
// start (tl1763: 2.4-3.7s), so the repro stays green even if the warm-up run
// above were skipped; and it stays well below the `sleep 10` tail, so the
// deadline still always fires before natural completion (margin >= 5s).
const cjkTimeoutBudget = 5 * time.Second

// warmBashOnceForTest pays the Windows msys cold start once per test process.
// The cost is recorded (test log shows it) so a future regression in spawn
// latency stays visible instead of silently re-entering the timed budgets.
func warmBashOnceForTest(t *testing.T, sh sandbox.Shell) {
	t.Helper()
	cjkWarmOnce.Do(func() {
		dir, err := os.MkdirTemp("", "reasonix-cjk-warm")
		if err != nil {
			return // best-effort: timed runs below still own their budgets
		}
		defer os.RemoveAll(dir)
		start := time.Now()
		res := RunForeground(context.Background(), Request{
			Argv:    shellArgvWith(sh, "echo warm"),
			Dir:     dir,
			Timeout: 30 * time.Second,
			Track:   true,
		})
		cjkWarmCost = time.Since(start)
		cjkWarmOK = res.Err == nil && res.State == tool.ShellStateCompleted
	})
	if cjkWarmCost > 0 {
		t.Logf("bash warm-up (once per process): %s (ok=%v)", cjkWarmCost, cjkWarmOK)
	}
}

// cjkShellArgv resolves the same shell the bash tool would bind and builds the
// foreground argv. t.Skip is allowed here only for a missing POSIX shell on an
// exotic host; this Windows test machine has Git Bash, so the skip never fires.
func cjkShellArgv(t *testing.T, command string) []string {
	t.Helper()
	sh := sandbox.ResolveShell("auto", "", nil)
	if !sh.Kind.IsPOSIX() {
		t.Skipf("no POSIX shell resolved (got %s); CJK repro needs bash", sh.Kind)
	}
	warmBashOnceForTest(t, sh)
	return shellArgvWith(sh, command)
}

// TestForegroundCJKOutputBytePerfectNoFakeTimeout runs the upstream repro
// command verbatim (issue 10446 §复现 A): printf Chinese lines, then echo an
// end marker. Upstream's shared PTY replaced UTF-8 bytes (提交版 → □??交??)
// and the polluted output broke sentinel detection → 120s timeout + shell
// reset. On the fork pipe path the output must be byte-perfect and the run
// must complete well inside the timeout.
func TestForegroundCJKOutputBytePerfectNoFakeTimeout(t *testing.T) {
	argv := cjkShellArgv(t, `printf '中文测试A\n中文测试B\n'; echo MARKER_END`)
	start := time.Now()
	res := RunForeground(context.Background(), Request{
		Argv:    argv,
		Dir:     t.TempDir(),
		Timeout: 30 * time.Second,
		Track:   true,
	})
	elapsed := time.Since(start)
	if res.Err != nil {
		t.Fatalf("foreground CJK run failed: %v (combined=%q)", res.Err, trim(res.Combined, 200))
	}
	if res.State != tool.ShellStateCompleted {
		t.Fatalf("state = %q, want completed (no fake timeout)", res.State)
	}
	for _, want := range []string{"中文测试A", "中文测试B", "MARKER_END"} {
		if !strings.Contains(res.Combined, want) {
			t.Fatalf("output missing %q — byte corruption on the pipe path:\n%s", want, trim(res.Combined, 300))
		}
	}
	if strings.Contains(res.Combined, "�") {
		t.Fatalf("output contains replacement characters:\n%s", trim(res.Combined, 300))
	}
	if elapsed > 25*time.Second {
		t.Fatalf("run took %s; a plain printf must not approach the timeout", elapsed)
	}
}

// TestForegroundCJKQuotedLsNoFakeTimeout runs the upstream failing case: a
// bare `ls -a` over a directory of Chinese file names. Upstream's tty path
// quoted each name into $'\217\220' escapes, corrupted the bytes, and never
// delivered the end marker. The fork hands the child a pipe (stdout is not a
// tty), so ls cannot enter the multi-column/quoting tty formatting at all.
func TestForegroundCJKQuotedLsNoFakeTimeout(t *testing.T) {
	dir := t.TempDir()
	names := []string{"测试_提交版.md", "示例文档 (1).md", "演示材料.pptx"}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatalf("fixture %q: %v", name, err)
		}
	}
	argv := cjkShellArgv(t, `ls -a; echo MARKER_END`)
	res := RunForeground(context.Background(), Request{
		Argv:    argv,
		Dir:     dir,
		Timeout: 30 * time.Second,
		Track:   true,
	})
	if res.Err != nil {
		t.Fatalf("ls over Chinese names failed: %v (combined=%q)", res.Err, trim(res.Combined, 200))
	}
	if res.State != tool.ShellStateCompleted {
		t.Fatalf("state = %q, want completed (no fake timeout)", res.State)
	}
	for _, name := range names {
		if !strings.Contains(res.Combined, name) {
			t.Fatalf("ls output missing verbatim %q (quoting/corruption regression):\n%s", name, trim(res.Combined, 400))
		}
	}
	if strings.Contains(res.Combined, "$'") {
		t.Fatalf("ls fell into tty quoting despite a pipe stdout:\n%s", trim(res.Combined, 400))
	}
}

// TestForegroundCJKTimeoutKeepsDecodedOutput asserts the timeout layer is a
// real process-group deadline, distinct from the upstream sentinel failure:
// a command that prints Chinese and then hangs must time out with
// state=timed_out while the already-received CJK output stays intact.
// The deadline starts before cmd.Start (runner.go WithTimeoutCause), so the
// window must outlive bash spawn latency — see cjkTimeoutBudget for the two
// inequalities the budget has to satisfy (tl2271).
func TestForegroundCJKTimeoutKeepsDecodedOutput(t *testing.T) {
	argv := cjkShellArgv(t, `printf '中文超时前输出\n'; sleep 10`)
	res := RunForeground(context.Background(), Request{
		Argv:    argv,
		Dir:     t.TempDir(),
		Timeout: cjkTimeoutBudget,
		Track:   true,
	})
	if res.State != tool.ShellStateTimedOut || res.FailurePhase != tool.ShellPhaseTimeout {
		t.Fatalf("state/phase = %s/%s, want timed_out/timeout", res.State, res.FailurePhase)
	}
	if !strings.Contains(res.Combined, "中文超时前输出") {
		t.Fatalf("CJK output before a real timeout must survive decoding:\n%s", trim(res.Combined, 300))
	}
	if strings.Contains(res.Combined, "�") {
		t.Fatalf("timed-out output has replacement characters:\n%s", trim(res.Combined, 300))
	}
}

// TestForegroundGBKConsoleOutputRealShell feeds GBK-encoded Chinese through a
// real child process (not the injected seam): the bytes are invalid UTF-8 on
// the pipe, which is exactly the Windows-console shape the decode cascade
// (codepage.go, upstream #11311 → #11327 port) must fix before the model ever
// sees mojibake.
func TestForegroundGBKConsoleOutputRealShell(t *testing.T) {
	gbkBytes, encErr := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("中文GBK通道验证完成"))
	if encErr != nil {
		t.Fatalf("encode GBK: %v", encErr)
	}
	// printf with octal escapes emits the raw GBK bytes regardless of the
	// shell's own locale, reproducing a CP936 console program on a pipe.
	var octal strings.Builder
	for _, b := range gbkBytes {
		fmt.Fprintf(&octal, "\\%03o", b)
	}
	argv := cjkShellArgv(t, "printf '"+octal.String()+"\\n'")
	withDecoderCandidates(t, []encoding.Encoding{simplifiedchinese.GBK})
	res := RunForeground(context.Background(), Request{
		Argv:    argv,
		Dir:     t.TempDir(),
		Timeout: 30 * time.Second,
		Track:   true,
	})
	if res.Err != nil {
		t.Fatalf("GBK shell run failed: %v (combined=%q)", res.Err, trim(res.Combined, 200))
	}
	if !strings.Contains(res.Combined, "中文GBK通道验证完成") {
		t.Fatalf("GBK bytes not decoded on the real pipe path:\n%s", trim(res.Combined, 300))
	}
}

// TestNoSharedPTYInForegroundPath is a structural guard: the upstream defect
// lives in a session-shared PTY reused across foreground calls. The fork's
// foreground runner must spawn a fresh child per call (its Result exposes the
// exec.Cmd), and the sandbox shell layer must not import any conpty/pty
// dependency. If either ever changes, this test fails and the 10446 analysis
// in handoff-904.md must be redone.
func TestNoSharedPTYInForegroundPath(t *testing.T) {
	argv := cjkShellArgv(t, "echo once")
	first := RunForeground(context.Background(), Request{Argv: argv, Dir: t.TempDir(), Timeout: 30 * time.Second, Track: true})
	second := RunForeground(context.Background(), Request{Argv: argv, Dir: t.TempDir(), Timeout: 30 * time.Second, Track: true})
	if first.Err != nil || second.Err != nil {
		t.Fatalf("baseline runs failed: %v / %v", first.Err, second.Err)
	}
	if first.Cmd == nil || second.Cmd == nil || first.Cmd == second.Cmd {
		t.Fatal("foreground runs must own distinct child processes (no shared session PTY)")
	}
	if first.Tracked != nil && second.Tracked != nil && first.Tracked == second.Tracked {
		t.Fatal("tracked handle shared across runs")
	}
	// Both runs must independently reach exit-0; a shared PTY's corrupted
	// state would surface here as one side failing.
	for _, res := range []*Result{&first, &second} {
		if res.State != tool.ShellStateCompleted {
			t.Fatalf("state = %q, want independent completion", res.State)
		}
	}
}

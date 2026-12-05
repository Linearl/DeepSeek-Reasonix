package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/store"
)

// tl2052（CodeQL go/path-injection #353/#354）DotDot barrier 断言。
//
// taint 链：sessionPath 经恢复面板 WinnerPath（App.ConsolidateSessionRecoveryCopies
// 是 Wails 绑定，前端可控）到达 detectSessionCheckpointDrift，logPath 由其派生；
// filepath.Clean 只规整格式不消除 ".." 穿越。修法=检测器入口的 DotDot 屏障
// （tl1999/tl2021 同款，CodeQL TaintedPathCustomizations.qll 认可形态）。
//
// 修前红机制：穿越串必须解析到真实 drift 现场（钉1 同款 fixture）——无屏障时
// 检测器会沿穿越串 stat/解码/判中并返回非 nil verdict，测试红；有屏障时静默
// nil，测试绿。对照组（干净路径判中）钉住 fixture 的 drift 形态，保证穿越组
// 的 nil 不可能是门2-门5 短路造成的假绿：判中能力在而穿越串拿不到 verdict，
// 「静默 return nil 且不触发任何 drift IO」由此行为性证明；不 panic 由调用
// 正常返回证明。
//
// Windows 与 POSIX 对中间段的解析语义不同（Windows 词法剥离 ".."，POSIX 要求
// 中间目录真实存在），故穿越变体的中间目录真实 mkdir——两端行为一致。

// traversalVariant returns path threaded through a real intermediate directory
// plus a ".." step: the string still resolves to the same file at the OS layer
// on both Windows and POSIX, but carries a literal ".." segment — exactly what
// filepath.Clean leaves untouched on the WinnerPath taint chain.
func traversalVariant(t *testing.T, path string) string {
	t.Helper()
	sep := string(filepath.Separator)
	intermediate := filepath.Dir(path) + sep + "tl2052-walk"
	// MkdirAll not Mkdir: one test may build traversal variants for both the
	// checkpoint and its event log — same intermediate, idempotent create.
	if err := os.MkdirAll(intermediate, 0o700); err != nil {
		t.Fatalf("mkdir traversal intermediate: %v", err)
	}
	return intermediate + sep + ".." + sep + filepath.Base(path)
}

// tl2052Replay builds a clean replay of the fixture's event log — 门2 requires
// records > 0 for the detector to run at all, so the traversal calls below
// exercise the full gate ladder exactly like the production caller does.
func tl2052Replay(t *testing.T, logPath string) sessionEventReplay {
	t.Helper()
	replay, err := replaySessionEventLogWithContext(context.Background(), logPath, defaultSessionReplayLimits, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("replay event log: %v", err)
	}
	return replay
}

// tl2052DriftFixture builds the 15:03 external-edit shape (checkpoint edited,
// event log untouched, checkpoint newer) and asserts the clean-path control
// detects it — the red/green logic of the traversal assertions below is only
// sound if the detector provably still detects the resolved target.
func tl2052DriftFixture(t *testing.T, path string) sessionEventReplay {
	t.Helper()
	sessionWithTurns(t, path, 2)
	appendExternalCheckpointLine(t, path)
	logPath := store.SessionEventLog(path)
	replay := tl2052Replay(t, logPath)
	if drift := detectSessionCheckpointDrift(context.Background(), path, logPath, replay); drift == nil {
		t.Fatal("clean-path control did not detect drift; the fixture regressed and the traversal assertion below would be vacuous (false green)")
	}
	return replay
}

// 注入面 1/3：sessionPath 含 ".."——无屏障时检测器沿穿越串 stat/解码真实
// checkpoint 并判中（红）；有屏障时静默 nil（绿）。
func TestTl2052CheckpointDriftTraversalSessionPathSilent(t *testing.T) {
	enableCheckpointDrift(t)
	path := filepath.Join(t.TempDir(), "whale.jsonl")
	replay := tl2052DriftFixture(t, path)

	traversal := traversalVariant(t, path)
	if drift := detectSessionCheckpointDrift(context.Background(), traversal, store.SessionEventLog(path), replay); drift != nil {
		t.Fatalf(`sessionPath containing ".." segments reached the detector and produced a verdict (checkpoint mtime %d): the tl2052 DotDot barrier regressed`, drift.CheckpointMtimeUnix)
	}
}

// 注入面 2/3：logPath 含 ".."——门5 的 os.Stat 是告警 #354 sink；无屏障时
// 穿越串解析到真实事件日志、mtime 门通过、判中（红）；有屏障时静默 nil（绿）。
func TestTl2052CheckpointDriftTraversalLogPathSilent(t *testing.T) {
	enableCheckpointDrift(t)
	path := filepath.Join(t.TempDir(), "whale.jsonl")
	replay := tl2052DriftFixture(t, path)

	logTraversal := traversalVariant(t, store.SessionEventLog(path))
	if drift := detectSessionCheckpointDrift(context.Background(), path, logTraversal, replay); drift != nil {
		t.Fatalf(`logPath containing ".." segments reached the detector and produced a verdict (events mtime %d): the tl2052 DotDot barrier regressed`, drift.EventsMtimeUnix)
	}
}

// 注入面 3/3：双参数同时穿越——两个 sink 面全被屏障覆盖的组合断言。
func TestTl2052CheckpointDriftTraversalBothPathsSilent(t *testing.T) {
	enableCheckpointDrift(t)
	path := filepath.Join(t.TempDir(), "whale.jsonl")
	replay := tl2052DriftFixture(t, path)

	sessionTraversal := traversalVariant(t, path)
	logTraversal := traversalVariant(t, store.SessionEventLog(path))
	if drift := detectSessionCheckpointDrift(context.Background(), sessionTraversal, logTraversal, replay); drift != nil {
		t.Fatalf(`both paths containing ".." segments produced a verdict (checkpoint mtime %d): the tl2052 DotDot barrier regressed`, drift.CheckpointMtimeUnix)
	}
}

package testenv

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// tl1986 破坏即红对偶：句柄占用场景下「旧形态必红、新形态绿」。
//
// 机制：Windows 上 Go 的 os.Open 不带 FILE_SHARE_DELETE，句柄未关时
// os.RemoveAll 删不动目录里的文件——这正是裸 t.TempDir teardown 闪红的
// 前提；RobustTempDir 的重试窗口把这个毫秒级延迟吸收掉。

// TestSingleRemoveAllFailsWhileHandleHeld（旧形态必红）：句柄开着时单次
// RemoveAll 必须失败。若 Go/Windows 语义变了（RemoveAll 能删开着句柄的
// 文件），本钉转红——「旧形态必红」的前提失效，需重估 helper 的必要性。
// POSIX（Linux/darwin）允许 unlink 打开中的文件，该前提无法在那些平台
// 模拟——平台门控 skip（非构造失败），仅 Windows 断言。
func TestSingleRemoveAllFailsWhileHandleHeld(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skipf("premise is Windows-specific (POSIX unlink succeeds on open handles); GOOS=%s", runtime.GOOS)
	}
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "held.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("held"); err != nil {
		t.Fatal(err)
	}
	// 句柄故意不关：模拟后台 goroutine 在 teardown 后仍持文件的竞态。
	if rmErr := os.RemoveAll(dir); rmErr == nil {
		t.Fatalf("premise broken: single RemoveAll succeeded while the handle was still open (dir=%s)", dir)
	}
	// 收尾：关句柄让常规 teardown 能清场。
	f.Close()
}

// TestRemoveAllRobustConvergesWhenHandleReleases（新形态绿）：句柄在重试
// 窗口内释放时 removeAllRobust 必须收敛（目录删净）。若有人把 helper 改回
// 单次 RemoveAll（旧形态），本钉在 Windows 上必红——破坏即红对偶的另一半。
func TestRemoveAllRobustConvergesWhenHandleReleases(t *testing.T) {
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "released-soon.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("racing teardown"); err != nil {
		t.Fatal(err)
	}
	// 150ms 后释放句柄（模拟毫秒级后台写收尾）；重试窗口 2s ≥ 13 倍余量。
	go func() {
		time.Sleep(150 * time.Millisecond)
		f.Close()
	}()
	if err := removeAllRobust(dir); err != nil {
		t.Fatalf("removeAllRobust must converge once the handle releases: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("dir must be gone after convergence, err=%v", err)
	}
}

// TestRobustTempDirCreatesUsableDir：RobustTempDir 的建目录面（可写、前缀
// 与判例一致）；清理行为由上面两钉与 desktop/boot/agent 生产用例的全量
// teardown 实跑覆盖。
func TestRobustTempDirCreatesUsableDir(t *testing.T) {
	dir := RobustTempDir(t)
	if dir == "" {
		t.Fatal("RobustTempDir returned an empty dir")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("dir must exist while the test runs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "probe.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatalf("dir must be writable: %v", err)
	}
}

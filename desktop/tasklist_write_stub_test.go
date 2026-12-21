package main

// 写通道测试桩（tl2159 桩基建 + tl2401 env 捕获扩展）。写步骤自 tl2401 起直连
// tlpyRunEnv（携 TL_DIR），桩统一拦 tlpyRunEnv——tlpyRun 默认实现转发运行时
// 解引用该变量，替换一个点即拦住 probe+业务两路；单测零真 python、零真 spawn。

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// tlpyWriteCall is one captured invocation: argv + 注入 env（tl2401 的
// TL_DIR 断言基准）.
type tlpyWriteCall struct {
	argv []string
	env  []string
}

// installTlPyWriteStub swaps the env-carrying runner seam（argv+env 捕获,
// all-success）and restores it on cleanup.
func installTlPyWriteStub(t *testing.T) *[]tlpyWriteCall {
	t.Helper()
	calls := &[]tlpyWriteCall{}
	orig := tlpyRunEnv
	t.Cleanup(func() { tlpyRunEnv = orig })
	tlpyRunEnv = func(python string, argv []string, extraEnv []string, timeout time.Duration) (string, string, error) {
		*calls = append(*calls, tlpyWriteCall{argv: argv, env: extraEnv})
		return "ok stdout\n", "", nil
	}
	return calls
}

// writeSteps filters captured calls down to business steps（剔除 python 发现
// 期的 --help 探测调用）.
func writeSteps(calls *[]tlpyWriteCall) []tlpyWriteCall {
	var out []tlpyWriteCall
	for _, c := range *calls {
		if len(c.argv) >= 2 && c.argv[len(c.argv)-1] == "--help" {
			continue
		}
		out = append(out, c)
	}
	return out
}

// installTlPyStub keeps the legacy argv-only shape for existing tests（拦截点
// 与 write 版相同：tlpyRunEnv——写步骤与 probe 转发都经它）.
func installTlPyStub(t *testing.T) *[][]string {
	t.Helper()
	calls := &[][]string{}
	orig := tlpyRunEnv
	t.Cleanup(func() { tlpyRunEnv = orig })
	tlpyRunEnv = func(python string, argv []string, extraEnv []string, timeout time.Duration) (string, string, error) {
		*calls = append(*calls, argv)
		return "ok stdout\n", "", nil
	}
	return calls
}

// tempTlPyScript touches a real file for REASONIX_TL_PY (probe 的 stat 门槛)
// 并重置 python 发现缓存（包级缓存跨用例污染）.
func tempTlPyScript(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tl.py")
	if err := os.WriteFile(path, []byte("# fixture tl.py\n"), 0o600); err != nil {
		t.Fatalf("write fixture tl.py: %v", err)
	}
	t.Setenv("REASONIX_TL_PY", path)
	t.Cleanup(func() {
		tlpyMu.Lock()
		tlpyPythonCache = ""
		tlpyMu.Unlock()
	})
	return path
}

// containsExact reports whether argv carries the exact element（等号空值旗标
// 如 "--domain=" 与「未传旗标」的区分断言用）.
func containsExact(argv []string, want string) bool {
	for _, a := range argv {
		if a == want {
			return true
		}
	}
	return false
}

// assertTlDirEnv pins one captured business step: env 恰为 [TL_DIR=<wantDir>,
// TL_DB=<wantDB>]（目录锚+文件级精确，tl2401 双元素）且 argv 以脚本路径先行.
func assertTlDirEnv(t *testing.T, label string, step tlpyWriteCall, wantDir, wantDB, scriptPath string) {
	t.Helper()
	want := []string{"TL_DIR=" + wantDir, "TL_DB=" + wantDB}
	if len(step.env) != len(want) {
		t.Fatalf("%s: business step env must be exactly %v, got %v (argv=%v)", label, want, step.env, step.argv)
	}
	for i, w := range want {
		if step.env[i] != w {
			t.Fatalf("%s: env[%d]=%q want %q (full env=%v)", label, i, step.env[i], w, step.env)
		}
	}
	if step.argv[0] != scriptPath {
		t.Fatalf("%s: argv must carry the script path first, got %v", label, step.argv)
	}
}

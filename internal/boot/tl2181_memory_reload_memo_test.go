package boot

// tl2181（根因 d 定谳）：memoryReload 闭包（rebuildHostState 的 step 1 组装）
// 原先每次调用都全额 memory.Load+Compose。tl1735 让每次 Resume 都跑
// rebuildHostState，20261211 现场每轮 host state rebuild 1.0-2.2s 且
// prompt_changed=false——结果与上次逐字节相同，工作全废。
//
// 修复：闭包内指纹记忆化（memory.FingerprintFor，stat 级，无文件内容读），
// 指纹未变即复用上次重组结果。本测试三段：
//  1. 未变更存储：两次调用结果逐字节一致（重组确定性）；
//  2. 同尺寸+同 mtime 改写 standing doc：结果【保持旧文】——证明闭包没有
//     重新读盘（记忆化生效）。这是记忆化的破坏即红钉：摘掉记忆化，第三次
//     调用会重新读盘并返回新文，本段即红。同尺寸+同 mtime 对 stat 指纹
//     不可见是 tl1683 既有语义（与 assembly reuse 同一权衡），非本件引入；
//  3. 真实变更（新增 AGENTS.md：同时是指纹候选与 standing 载体）：指纹失配
//     ⇒ 必须重组并携带新文——记忆化不得把过期内容冒充最新。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/agent/testutil"
	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/plugin"
)

func TestTL2181MemoryReloadMemoizesUnchangedStore(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)
	registerBootTokenProfileTestProvider()
	setBootTokenProfileTestProvider(t, testutil.NewMock("tl2181-memo", testutil.Turn{Text: "ok"}))
	writeFile(t, dir, "reasonix.toml", mcpCapabilityTestProviderConfig)

	userDir := config.MemoryUserDir()
	if userDir == "" {
		t.Fatal("config.MemoryUserDir() 为空：指纹候选无从落点（用例前提不成立）")
	}
	if err := os.MkdirAll(userDir, 0o755); err != nil {
		t.Fatalf("mkdir user dir: %v", err)
	}

	standingBody := "tl2181 standing base\n"
	writeFile(t, dir, "REASONIX.md", standingBody)

	res, err := BuildRuntime(context.Background(), Options{Sink: event.Discard, MCPHostProfile: plugin.HostProfileInteractive})
	if err != nil {
		t.Fatalf("BuildRuntime: %v", err)
	}
	t.Cleanup(res.Controller.Close)

	reload := res.Controller.MemorySystemReload()
	if reload == nil {
		t.Fatal("boot 未接线 memoryReload 闭包")
	}

	r1 := reload(false)
	if !strings.Contains(r1, "tl2181 standing base") {
		t.Fatalf("首轮 reload 未携带 standing doc 内容（观察探针不成立，先修用例）：\n%s", tailOf(r1, 400))
	}
	r2 := reload(false)
	if r2 != r1 {
		t.Fatal("未变更存储下两次 reload 结果不一致：重组不确定或记忆化误失效")
	}

	// 破坏即红钉：同尺寸 + 同 mtime 改写 standing doc → stat 指纹不变 →
	// 记忆化必须短路（返回旧文）。摘掉记忆化此处即红（重新读盘返回新文）。
	rewrittenBody := "tl2181 standing EDIT\n" // 与原 body 等长
	if len(rewrittenBody) != len(standingBody) {
		t.Fatalf("用例缺陷：改写体与原体不等长（%d vs %d）", len(rewrittenBody), len(standingBody))
	}
	origFi, err := os.Stat(filepath.Join(dir, "REASONIX.md"))
	if err != nil {
		t.Fatalf("stat standing doc: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "REASONIX.md"), []byte(rewrittenBody), 0o644); err != nil {
		t.Fatalf("rewrite standing doc: %v", err)
	}
	if err := os.Chtimes(filepath.Join(dir, "REASONIX.md"), origFi.ModTime(), origFi.ModTime()); err != nil {
		t.Fatalf("restore mtime: %v", err)
	}
	r3 := reload(false)
	if r3 != r1 {
		t.Fatalf("stat 指纹未变但 reload 重读了盘（记忆化缺失/失效），返回了新内容：\n%s", tailOf(r3, 400))
	}

	// 真实变更：新增 AGENTS.md（指纹候选 + standing 载体双身份）→ 指纹失配
	// → 必须重组且携带新文（不得拿旧文冒充）。
	writeFile(t, dir, "AGENTS.md", "tl2181 agents standing\n")
	r4 := reload(false)
	if !strings.Contains(r4, "tl2181 agents standing") {
		t.Fatalf("存储真实变更后 reload 未重组（记忆化黏性冒充最新）：\n%s", tailOf(r4, 400))
	}
}

func tailOf(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

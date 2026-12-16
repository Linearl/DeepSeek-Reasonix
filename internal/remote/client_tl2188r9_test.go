package remote

// tl2188r9 client-level pins — the trailing-slash equivalent-form fallback.
//
// 定谳（20261216，三轮 rx 真实代码实验+22 秒同窗对照，详见交付报告）：
// UGREEN sftp 子系统对 anc_data/1.程序代码 的无尾斜杠 OPENDIR 稳定崩（12-16
// 全天 6/6+2/2+watch），同一目录带尾斜杠的 OPENDIR 稳定成功（同窗双向：
// bare 死 → slash 活 → bare 再死，22 秒内）；REALPATH 活、STAT 死；15 日
// 18:27-31 整树批量写入为诱因锚点。SFTP 语义上目录路径带尾斜杠等价，服务
// 端 bug 反而给出客户端绕开通道。
//
// 修法（首触链内）：R8 重建环的最后一个重建位换用尾斜杠 wire 路径（缓存
// 键/返回条目 Path 不变——path.Join 规范化掉尾斜杠，前端零改动）。总建立
// 封顶保持 4（初始+立即重试+裸 paced+斜杠 paced）。触发时打日志（path+结
// 果），装机日志可见自愈发生。
//
// 破坏即红：
//   - pin 1（裸死→斜杠活）：去掉最后重建位的斜杠形态，listing 回到裸路径
//     4 连死的如实报错（R8r2 现状，红证已留档）；
//   - pin 2（双形态全死→如实报错）：去掉 attempt >= pagerRebuildRetries
//     封顶判断，双死注入下重建环无界化（超时红）。

import (
	"context"
	"strings"
	"testing"

	"reasonix/internal/remote/sftpfs"
	"reasonix/internal/remote/sshtest"
)

// TestClientDirPageBareOpenDirFallsBackToTrailingSlash is pin 1: the bare
// OPENDIR of a directory dies (KillSFTPOnOpenDirBare — the same-window-triple
// shape: bare dies, trailing-slash of the SAME directory lives), the heal +
// rebuild budget exhausts on the bare form, and the FINAL rebuild slot uses
// the trailing-slash wire path — listing succeeds, the log line is on the
// wire (装机可见), and the total establishment count stays within the budget
// (4). The cache key and the returned entries' Path are the ORIGINAL dir
// (path.Join normalizes the slash away) — zero frontend change.
func TestClientDirPageBareOpenDirFallsBackToTrailingSlash(t *testing.T) {
	buf := captureSlog(t)
	root := seedPagerRoot(t)
	srv := sshtest.Start(t, sshtest.Options{
		Password: "x",
		SFTPRoot: root,
		// Bare-form kill: every bare OPENDIR of "normal" dies, its
		// trailing-slash OPENDIR passes — the production 20261216 shape.
		KillSFTPOnOpenDirBare: "normal",
	})
	c, counters, rec := startPagerClient(t, srv)
	ctx := context.Background()
	connsBefore := srv.ConnCount()

	entries, done, err := c.DirPage(ctx, "normal", 2)
	if err != nil {
		t.Fatalf("DirPage(normal) under a bare-form killer err = %v (want the trailing-slash fallback to land)", err)
	}
	if len(entries) != 2 || done {
		t.Fatalf("fallback listing = %v done=%v, want 2 entries, listing open", namesOf(entries), done)
	}
	// 条目 Path 必须是原始 dir（无斜杠残留）——前端按 path 去重/渲染。
	if entries[0].Path != "normal/x1.txt" {
		t.Fatalf("entry path = %q, want %q (cache-key normalization must survive the wire-path switch)", entries[0].Path, "normal/x1.txt")
	}

	// 预算封顶：4 次建立（初始+立即重试+裸 paced+斜杠 paced），不多不少。
	if _, openDir, _, _ := counters.snapshot(); openDir != 4 {
		t.Fatalf("OPENDIR = %d, want 4 (bare ×3 + slash ×1; more = unbounded, fewer = budget regressed)", openDir)
	}
	// 打点在场：装机日志必须能看到自愈发生（path+结果）。
	if !strings.Contains(buf.String(), "trailing-slash") {
		t.Fatalf("fallback log line missing from the slog stream (装机可见性 requirement): %s", buf.String())
	}
	// 零风暴：transport 从未死，全程零重连。
	if got := srv.ConnCount(); got != connsBefore {
		t.Fatalf("server saw %d connections (before %d): the fallback must not dial", got, connsBefore)
	}
	if n := rec.count(StatusReconnecting); n != 0 {
		t.Fatalf("reconnecting transitions = %d, want 0", n)
	}

	// 缓存键=原始 dir：续页复用同一缓存的 pager（斜杠 wire 路径），无新建立。
	if _, _, err := c.DirPage(ctx, "normal", 2); err != nil {
		t.Fatalf("continuation on the cached slash-wire pager: %v", err)
	}
	if _, openDir, _, _ := counters.snapshot(); openDir != 4 {
		t.Fatalf("OPENDIR after continuation = %d, want 4 (the cached pager must be reused, no re-establishment)", openDir)
	}
}

// TestClientDirPageDoubleFormDeathReportsHonestly is pin 2: BOTH path forms
// dead (bare killer + trailing-slash exact killer) → the budget exhausts and
// the error is reported honestly in the connection-lost family — no storm,
// no unbounded loop (removing the pagerRebuildRetries cap turns this red via
// timeout), no reconnect.
func TestClientDirPageDoubleFormDeathReportsHonestly(t *testing.T) {
	_ = captureSlog(t)
	root := seedPagerRoot(t)
	srv := sshtest.Start(t, sshtest.Options{
		Password: "x",
		SFTPRoot: root,
		// Both forms die: bare (per-channel one-shot) and the exact
		// trailing-slash form of the same directory.
		KillSFTPOnOpenDirBare: "normal",
		KillSFTPOnOpenDir:     "normal/",
	})
	c, counters, rec := startPagerClient(t, srv)
	ctx := context.Background()
	connsBefore := srv.ConnCount()

	entries, done, err := c.DirPage(ctx, "normal", 2)
	if err == nil {
		t.Fatalf("DirPage(normal) with both forms dead err = nil, want the honest failure")
	}
	if entries != nil || !done {
		t.Fatalf("DirPage(normal) = %v done=%v, want nil/true", entries, done)
	}
	if !sftpfs.IsConnLost(err) {
		t.Fatalf("err = %v, want the connection-lost family (retryable)", err)
	}
	if _, openDir, _, _ := counters.snapshot(); openDir != 4 {
		t.Fatalf("OPENDIR = %d, want 4 (budget exactly spent: bare ×3 + slash ×1; more = unbounded loop)", openDir)
	}
	if got := srv.ConnCount(); got != connsBefore {
		t.Fatalf("server saw %d connections (before %d): the double-form death must not dial", got, connsBefore)
	}
	if n := rec.count(StatusReconnecting); n != 0 {
		t.Fatalf("reconnecting transitions = %d, want 0", n)
	}
}

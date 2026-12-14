package remote

// tl2188r4: R4 断开重连循环复现。用户实测 17:14:40-41 desktop.log:
//   session_elapsed_ms=174/185（连接建立即死）
//   reconnecting attempt=20/21（重连风暴无 backoff）
//   三路 list_dir 并发同撞 1.25s 线
//   sftp op retry failed after reconnect stale_wait_ms=1018
//
// 根因: supervise() 的 watchPoked 路径 continue 跳过 backoff（R2 刻意设计
// 用于快速 heal），但当 NAS 杀死新连接（session_elapsed < healthySessionMin）
// 时成为重连风暴。R4 修法: crash-loop floor——快速死亡的 poke 路径也加最小
// 退避，健康会话仍立即重连（R2 契约不变）。

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"reasonix/internal/remote/sftpfs"
	"reasonix/internal/remote/sshtest"
)

// TestPokeCrashLoopFloorPaced 钉死 C1 破坏即红: 当 session 快速死亡
// （< healthySessionMin）时，poke 路径必须等待 pokeCrashLoopFloor 才能重连。
// 测试策略: 设置 floor=5s（大值），触发 poke 后 op 不应在 1s 内完成（证明
// floor 生效）；advance 超过后 op 完成。回退形态: 摘除 floor → op 立即完成
// → 本测试红（1s 内 done=true）。
func TestPokeCrashLoopFloorPaced(t *testing.T) {
	buf := captureSlog(t)
	clock := newFakeClock()
	root := healTestRoot(t)
	srv := sshtest.Start(t, sshtest.Options{Password: "x", SFTPRoot: root})

	host, err := ResolveHost(nil, "floor@"+srv.Addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Options{
		Host:      host,
		HostKeys:  managedOnlyPolicy(t, true),
		Auth:      AuthOptions{DisableAgent: true, Password: func() (string, error) { return "x", nil }},
		Keepalive: KeepalivePolicy{Interval: -1}, // disabled: poke drives watch
		Backoff:   BackoffPolicy{Initial: 10 * time.Millisecond, Max: 50 * time.Millisecond},
		Clock:     clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	c.healthySessionMinOverride = time.Minute
	// Large floor: if the floor is applied, the op cannot complete until the
	// clock advances past it. If the floor is missing (regression), the op
	// completes immediately and the 1s check fails.
	c.pokeCrashLoopFloorOverride = 5 * time.Second

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()

	// Materialize the shared handle, then inject the stale-session state.
	if err := c.WithSFTP(ctx, func(fsys *sftpfs.FS) error {
		_, lerr := fsys.List(ctx, ".")
		return lerr
	}); err != nil {
		t.Fatalf("healthy listing failed: %v", err)
	}
	srv.KillSFTPSessions()
	poisoned, ferr := c.SFTP()
	if ferr != nil {
		t.Fatalf("SFTP after subsystem kill: %v", ferr)
	}
	poisonUntilConnLost(t, poisoned)

	// Trigger the poke path: WithSFTP detects the stale session and pokes
	// the supervisor. The session lived < healthySessionMin, so the crash-loop
	// floor must apply.
	var done atomic.Bool
	go func() {
		_ = c.WithSFTP(ctx, func(fsys *sftpfs.FS) error {
			_, lerr := fsys.List(ctx, ".")
			return lerr
		})
		done.Store(true)
	}()

	// Wait a moment for the poke to fire and the floor sleeper to register.
	time.Sleep(200 * time.Millisecond)

	// The floor is 5s. If applied, the op must NOT be done yet (still waiting).
	if done.Load() {
		t.Fatal("WithSFTP completed immediately — crash-loop floor is NOT applied (regression)")
	}

	// Advance past the floor: the redial proceeds and the op completes.
	clock.advance(6 * time.Second)

	// Wait for the op to finish (bounded).
	deadline := time.After(5 * time.Second)
	for !done.Load() {
		select {
		case <-deadline:
			t.Fatal("WithSFTP did not complete after crash-loop floor elapsed")
		case <-time.After(10 * time.Millisecond):
		}
	}

	logs := buf.String()
	for _, want := range []string{"stale sftp detected", "connection lost"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("log missing %q in:\n%s", want, logs)
		}
	}
}

// TestPokeHealthySessionSkipsFloor 钉死 R2 契约不变: 健康会话（session_elapsed
// >= healthySessionMin）的 poke 路径仍立即重连，不等 crash-loop floor。
// 测试策略: 设置 floor=5s（大值），但 session 健康（advance 2s 后再 kill），
// op 应在 1s 内完成（证明 floor 未应用）。破坏即红: 若 floor 无条件应用 →
// op 不完成 → 本测试红。
func TestPokeHealthySessionSkipsFloor(t *testing.T) {
	clock := newFakeClock()
	root := healTestRoot(t)
	srv := sshtest.Start(t, sshtest.Options{Password: "x", SFTPRoot: root})

	host, err := ResolveHost(nil, "healthy@"+srv.Addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Options{
		Host:      host,
		HostKeys:  managedOnlyPolicy(t, true),
		Auth:      AuthOptions{DisableAgent: true, Password: func() (string, error) { return "x", nil }},
		Keepalive: KeepalivePolicy{Interval: -1},
		Backoff:   BackoffPolicy{Initial: 10 * time.Millisecond, Max: 50 * time.Millisecond},
		Clock:     clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Healthy threshold is tiny: any session that lives > 1ns counts as healthy.
	c.healthySessionMinOverride = time.Nanosecond
	c.pokeCrashLoopFloorOverride = 5 * time.Second

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()

	// Materialize the shared handle, then inject the stale-session state.
	if err := c.WithSFTP(ctx, func(fsys *sftpfs.FS) error {
		_, lerr := fsys.List(ctx, ".")
		return lerr
	}); err != nil {
		t.Fatalf("healthy listing failed: %v", err)
	}

	// Let the session live past the healthy threshold.
	clock.advance(2 * time.Second)

	srv.KillSFTPSessions()
	poisoned, ferr := c.SFTP()
	if ferr != nil {
		t.Fatalf("SFTP after subsystem kill: %v", ferr)
	}
	poisonUntilConnLost(t, poisoned)

	// Trigger the poke path. Since the session lived > healthySessionMin,
	// the floor must NOT apply (op completes immediately).
	var done atomic.Bool
	go func() {
		_ = c.WithSFTP(ctx, func(fsys *sftpfs.FS) error {
			_, lerr := fsys.List(ctx, ".")
			return lerr
		})
		done.Store(true)
	}()

	// The op should complete quickly (floor is skipped).
	deadline := time.After(3 * time.Second)
	for !done.Load() {
		select {
		case <-deadline:
			t.Fatal("WithSFTP did not complete — crash-loop floor applied to healthy session (regression)")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

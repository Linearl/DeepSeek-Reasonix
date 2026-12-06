package session

// session_catalog_queries_test.go — 包143 ①catalog 簇 C1a 随件（破坏即红）。
//
// 迁入本包的纯函数此前零直接测试（只有根包经 App 的端到端覆盖）。本件钉住：
//   ① 状态视图逐字段映射 + 「可重建」判定（无修复进行中，且降级、或就绪但记录过错误）；
//   ② 无目录时的占位状态（打开中 / 重建中），重建进行中必隐藏重建入口；
//   ③ 截止等待：已关闭即真，截止已过即假；
//   ④ 目录会话列举对空目录返回空切片而非 nil；
//   ⑤ 路径取目录：去首尾空白，空路径得空串；
//   ⑥ 空白临时会话残留：空路径不调清理链；真实文件被清掉。
// FlushDesktopDerivedCatalogs 关闭进程级共享目录库（全局副作用），不在包内测试里调用——
// 由根侧 shutdown 测试覆盖。

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"reasonix/internal/sessioncatalog"
)

func TestSessionCatalogStatusViewMapsFieldsAndGatesRebuildOffer(t *testing.T) {
	degraded := sessioncatalog.Status{
		State: sessioncatalog.StateDegraded, Mode: sessioncatalog.ModeMemory, Revision: 7,
		Indexed: 3, Total: 5, RepairPending: 1, RepairDeferred: 2, RepairBlocked: 4,
		NextRepairAt: 99, LastError: "boom", QuarantinedPath: "q",
	}
	got := SessionCatalogStatusView(degraded)
	want := SessionCatalogStatus{
		State: "degraded", Mode: "memory", Revision: 7, Indexed: 3, Total: 5,
		RepairPending: 1, RepairDeferred: 2, RepairBlocked: 4, NextRepairAt: 99,
		CanRebuild: true, LastError: "boom", QuarantinedPath: "q",
	}
	if got != want {
		t.Fatalf("degraded view = %+v, want %+v", got, want)
	}

	cases := []struct {
		name   string
		status sessioncatalog.Status
		want   bool
	}{
		{"ready without error: nothing to rebuild", sessioncatalog.Status{State: sessioncatalog.StateReady}, false},
		{"ready with a recorded error: offer rebuild", sessioncatalog.Status{State: sessioncatalog.StateReady, LastError: "disk hiccup"}, true},
		{"ready with a blank error: not an error", sessioncatalog.Status{State: sessioncatalog.StateReady, LastError: "   "}, false},
		{"degraded: offer rebuild", sessioncatalog.Status{State: sessioncatalog.StateDegraded}, true},
		{"degraded while a repair runs: never offer", sessioncatalog.Status{State: sessioncatalog.StateDegraded, RepairActive: 1}, false},
		{"error recorded while a repair runs: never offer", sessioncatalog.Status{State: sessioncatalog.StateReady, LastError: "x", RepairActive: 2}, false},
		{"opening: nothing to rebuild", sessioncatalog.Status{State: sessioncatalog.StateOpening}, false},
	}
	for _, tc := range cases {
		if got := SessionCatalogStatusView(tc.status).CanRebuild; got != tc.want {
			t.Errorf("%s: CanRebuild = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCurrentSessionCatalogStatusPlaceholdersWithoutCatalog(t *testing.T) {
	if got := CurrentSessionCatalogStatus(nil, false); got != (SessionCatalogStatus{State: string(sessioncatalog.StateOpening)}) {
		t.Fatalf("no catalog, not rebuilding = %+v, want the opening placeholder", got)
	}
	if got := CurrentSessionCatalogStatus(nil, true); got != (SessionCatalogStatus{State: string(sessioncatalog.StateRebuilding)}) {
		t.Fatalf("no catalog, rebuilding = %+v, want the rebuilding placeholder", got)
	}

	catalog, err := sessioncatalog.Open(context.Background(), sessioncatalog.Options{InMemory: true})
	if err != nil || catalog == nil {
		t.Fatalf("open in-memory catalog: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = catalog.Close(ctx)
		cancel()
	})
	plain := CurrentSessionCatalogStatus(catalog, false)
	if plain != SessionCatalogStatusView(catalog.Status()) {
		t.Fatalf("with catalog = %+v, want the engine status view %+v", plain, SessionCatalogStatusView(catalog.Status()))
	}
	during := CurrentSessionCatalogStatus(catalog, true)
	if during.State != string(sessioncatalog.StateRebuilding) || during.CanRebuild {
		t.Fatalf("rebuilding = %+v, want state %q and no rebuild offer", during, sessioncatalog.StateRebuilding)
	}
}

func TestWaitChannelBeforeHonorsDeadline(t *testing.T) {
	closed := make(chan struct{})
	close(closed)
	if !WaitChannelBefore(closed, time.Now().Add(time.Hour)) {
		t.Fatalf("a closed channel before the deadline reported false")
	}
	open := make(chan struct{})
	if WaitChannelBefore(open, time.Now().Add(-time.Second)) {
		t.Fatalf("a past deadline reported true")
	}
	if WaitChannelBefore(open, time.Now().Add(30*time.Millisecond)) {
		t.Fatalf("an open channel outlived its deadline")
	}
}

func TestListCatalogSessionsForDirectoryIsEmptySliceWhenNothingIndexed(t *testing.T) {
	catalog, err := sessioncatalog.Open(context.Background(), sessioncatalog.Options{InMemory: true})
	if err != nil || catalog == nil {
		t.Fatalf("open in-memory catalog: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = catalog.Close(ctx)
		cancel()
	})
	records, err := ListCatalogSessionsForDirectory(context.Background(), catalog,
		sessioncatalog.DirectoryTarget{Path: t.TempDir(), Scope: "global"}, filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if records == nil || len(records) != 0 {
		t.Fatalf("records = %#v, want an empty (non-nil) slice", records)
	}
}

func TestSessionDirectoryForPathTrimsAndYieldsDirectory(t *testing.T) {
	// 路径分隔符随平台（filepath 语义），用例只取各平台结论一致的部分；
	// 盘符路径形态单独在 Windows 上钉。
	cases := map[string]string{
		"":    "",
		"   ": "",
		filepath.Join("data", "s", "x.jsonl") + " ": filepath.Join("data", "s"),
		"x.jsonl": ".",
	}
	for path, want := range cases {
		if got := SessionDirectoryForPath(path); got != want {
			t.Errorf("SessionDirectoryForPath(%q) = %q, want %q", path, got, want)
		}
	}
	if runtime.GOOS == "windows" {
		if got := SessionDirectoryForPath(` C:\data\s\x.jsonl `); got != `C:\data\s` {
			t.Errorf("SessionDirectoryForPath(drive path) = %q, want %q", got, `C:\data\s`)
		}
	}
}

func TestDiscardTransientBlankSessionArtifacts(t *testing.T) {
	if DiscardTransientBlankSessionArtifacts("  ") {
		t.Fatalf("a blank path reported a discard")
	}
	path := filepath.Join(t.TempDir(), "20261206-120000-blank.jsonl")
	if err := os.WriteFile(path, []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("write blank session: %v", err)
	}
	if !DiscardTransientBlankSessionArtifacts(path) {
		t.Fatalf("an existing blank session was not discarded")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("blank session still on disk after the discard (err=%v)", err)
	}
}

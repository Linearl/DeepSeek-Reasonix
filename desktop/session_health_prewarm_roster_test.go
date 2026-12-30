package main

// tl2599（包172）预载名单收敛验收面（用户判据 2026-12-29：未打开的对话不在
// 启动时初始化）。subset=A1 破坏即红；zero-tabs=F-1；readings=A3 前后对比读数。
// 夹具全程隔离 REASONIX_STATE_HOME，不触真实用户数据。

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"reasonix/internal/boottrace"
	"reasonix/internal/config"
	"reasonix/internal/store"
)

// tl2599PayloadBytes 单会话夹具的文本体量：≈5MB ASCII → 冷口径 ≈1.25M token，
// 稳过 projection_over 线（0.95 × 默认窗 1M），让每条被重放的会话都在
// findings 里留下可观测键。同时保证重放真实解码（readings 有耗时读数）。
const tl2599PayloadBytes = 5 << 20

func tl2599StateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("REASONIX_STATE_HOME", home)
	t.Setenv("REASONIX_CREDENTIALS_STORE", "file")
	// desktopTopicState 是包级惰性单例：扫描/重放路径一经触达就按本测试的
	// state home 打开 topic-state-v1.sqlite，句柄跨用例残留会让 t.TempDir
	// 清理报「被另一进程占用」并判红（全量包三次同位复现，单跑时 finalizer
	// 恰好赶在清理前释放而假绿）。每测收尾显式关闭，scope 惰性重开无碍。
	t.Cleanup(desktopTopicState.Close)
	return home
}

// tl2599WriteSession 落一个最小 schema-1 会话：<id>.jsonl 转录 + <id>.events.jsonl
// 单条 replace 事件（schema_version=1, type=replace），消息体带 tl2599PayloadBytes
// 级文本。与健康探针读的文件族一致（事件日志承载消息，转录为镜像壳）。
func tl2599WriteSession(t *testing.T, dir, id string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions dir: %v", err)
	}
	path := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(path, []byte(""), 0o644); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	payload := strings.Repeat("a", tl2599PayloadBytes)
	record := map[string]any{
		"schema_version": 1,
		"type":           "replace",
		"revision":       1,
		"messages":       []map[string]string{{"role": "user", "id": "m1", "content": payload}},
		"created_at":     time.Now().UTC().Format(time.RFC3339Nano),
	}
	line, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	if err := os.WriteFile(store.SessionEventLog(path), line, 0o644); err != nil {
		t.Fatalf("write event log: %v", err)
	}
	return path
}

// tl2599AppWithOpenTabs 构造持有给定会话 tab 的 App（首个为 active；Ctrl==nil
// 的骨架形态，与恢复期一致），detached 为空。
func tl2599AppWithOpenTabs(paths ...string) *App {
	app := &App{
		tabs:             map[string]*WorkspaceTab{},
		tabOrder:         make([]string, 0, len(paths)),
		detachedSessions: map[string]*WorkspaceTab{},
	}
	for i, p := range paths {
		id := "tl2599tab" + string(rune('a'+i))
		app.tabs[id] = &WorkspaceTab{ID: id, SessionPath: p, DisabledMCP: map[string]ServerView{}}
		app.tabOrder = append(app.tabOrder, id)
	}
	if len(paths) > 0 {
		app.activeTabID = "tl2599taba"
	}
	return app
}

func TestStartupHealthScanOnlyOpenTabSessionsTL2599(t *testing.T) {
	_ = tl2599StateHome(t)
	sessions := config.SessionDir()
	open1 := tl2599WriteSession(t, sessions, "tl2599-open1")
	open2 := tl2599WriteSession(t, sessions, "tl2599-open2")
	_ = tl2599WriteSession(t, sessions, "tl2599-closed1") // 无 tab：旧名单仍会重放
	_ = tl2599WriteSession(t, sessions, "tl2599-closed2") // 无 tab：旧名单仍会重放

	app := tl2599AppWithOpenTabs(open1, open2)
	findings := app.scanRecentSessionHealth()
	openSet := map[string]bool{open1: true, open2: true}
	for path := range findings {
		if !openSet[path] {
			t.Fatalf("startup health scan initialized a conversation with no open tab: %s (findings=%v)",
				path, findings)
		}
	}
}

func TestStartupHealthScanZeroTabsNoReplayTL2599(t *testing.T) {
	_ = tl2599StateHome(t)
	sessions := config.SessionDir()
	_ = tl2599WriteSession(t, sessions, "tl2599-lonely1") // 磁盘上有最近活跃会话
	_ = tl2599WriteSession(t, sessions, "tl2599-lonely2")

	app := tl2599AppWithOpenTabs() // 全关 tab 冷启动
	findings := app.scanRecentSessionHealth()
	if len(findings) != 0 {
		t.Fatalf("zero-open-tab cold start still initialized %d session(s) at startup: %v",
			len(findings), findings)
	}
}

// tl2599ReadingsMarker 在扫描前打点：读数行只认标记之后的第一条，隔离全量包
// 里先前用例泄漏的延迟扫描 goroutine 吐进同一缓冲的异口径计数行。
const tl2599ReadingsMarker = "tl2599 prewarm readings scan begin"

// tl2599ReadingsLine 取标记之后第一条 session_health callpoint 的计数行。
// 「boot: session reads」行有六种 callpoint（resume_tail/history_slice/
// session_health/history_idle_prefetch/memory_suggestions/resume_pinned），
// 全量包里先前用例泄漏的后台 goroutine 可能在本用例窗口内吐别的 callpoint
// 行（实测三次同位复现：延迟扫描行 loads=0、elapsed=2~5ms）；加上
// testing.Testing 门后本包内 session_health 行只可能来自本用例自己的同步
// 扫描，双条件定位即严密。
func tl2599ReadingsLine(t *testing.T, buf *strings.Builder) string {
	t.Helper()
	marker := false
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, tl2599ReadingsMarker) {
			marker = true
			continue
		}
		if marker && strings.Contains(line, "boot: session reads") && strings.Contains(line, "callpoint=session_health") {
			return line
		}
	}
	t.Fatalf("session_health count line missing after marker from captured log:\n%s", buf.String())
	return ""
}

var tl2599ReadingsNum = regexp.MustCompile(`(loads|log_size_sum_bytes|body_read_bytes|elapsed_ms)=(\d+)`)

func TestStartupHealthScanPrewarmReadingsTL2599(t *testing.T) {
	// 自带启动时钟：go test 进程没有 boottrace.Clock 时 BeginStartupReads
	// 采样拒绝（恒 nil），本用例重起一枚本地时钟保证 callpoint 采样成功，
	// 让 tl2598 打点照常产出计数行（读数只认日志计数行）。
	boottrace.Start(time.Now(), nil)

	_ = tl2599StateHome(t)
	sessions := config.SessionDir()
	open1 := tl2599WriteSession(t, sessions, "tl2599-read-open1")
	open2 := tl2599WriteSession(t, sessions, "tl2599-read-open2")
	_ = tl2599WriteSession(t, sessions, "tl2599-read-closed1")
	_ = tl2599WriteSession(t, sessions, "tl2599-read-closed2")

	var buf strings.Builder
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	defer slog.SetDefault(prev)

	app := tl2599AppWithOpenTabs(open1, open2)
	slog.Info(tl2599ReadingsMarker)
	findings := app.scanRecentSessionHealth()

	line := tl2599ReadingsLine(t, &buf)
	readings := map[string]string{}
	for _, m := range tl2599ReadingsNum.FindAllStringSubmatch(line, -1) {
		readings[m[1]] = m[2]
	}
	detail := ""
	for path, view := range findings {
		detail += " {" + path + " " + view.Detail + "}"
	}
	t.Logf("tl2599 prewarm readings callpoint=session_health findings=%d open=2 fixtures=4 readings=%v details=%s",
		len(findings), readings, detail)
}

// ── 名单构造单测（tl2599 修复面） ────────────────────────────────────────────

func TestStartupHealthRosterEmptyTabsTL2599(t *testing.T) {
	// 空 tab / 全 nil：名单为空——全关 tab 冷启动零预载（F-1）。
	if got := startupHealthRosterPaths("", nil, nil); len(got) != 0 {
		t.Fatalf("empty roster = %v, want none", got)
	}
	got := startupHealthRosterPaths("a", []*WorkspaceTab{nil}, []*WorkspaceTab{nil})
	if len(got) != 0 {
		t.Fatalf("nil-tolerant roster = %v, want none", got)
	}
}

func TestStartupHealthRosterSingleTabTL2599(t *testing.T) {
	tab := &WorkspaceTab{ID: "a", SessionPath: filepath.Join(t.TempDir(), "solo.jsonl")}
	got := startupHealthRosterPaths("a", []*WorkspaceTab{tab}, nil)
	if len(got) != 1 || got[0] != tab.SessionPath {
		t.Fatalf("single-tab roster = %v, want [%s]", got, tab.SessionPath)
	}
}

func TestStartupHealthRosterAllOpenTabsBeyondCacheCapTL2599(t *testing.T) {
	// A4 正交证明：tab 数超过 max_cached_tabs 语义上限（前端 tab 态 LRU）时，
	// 预载名单仍含全部打开 tab——该旋钮不进本名单，语义不被重定义。
	const count = 12
	tabs := make([]*WorkspaceTab, 0, count)
	for i := range count {
		tabs = append(tabs, &WorkspaceTab{
			ID:          "tab" + strconv.Itoa(i),
			SessionPath: filepath.Join(t.TempDir(), "s"+strconv.Itoa(i)+".jsonl"),
		})
	}
	got := startupHealthRosterPaths("tab3", tabs, nil)
	if len(got) != count {
		t.Fatalf("roster len = %d, want %d (every open tab, no cache cap applied)", len(got), count)
	}
	if got[0] != tabs[3].SessionPath {
		t.Fatalf("active-first roster head = %s, want %s", got[0], tabs[3].SessionPath)
	}
	// 其余按 tab 序（active 落位后保持原相对顺序）。
	rest := append([]string{}, got[1:]...)
	want := []string{tabs[0].SessionPath, tabs[1].SessionPath, tabs[2].SessionPath}
	for i := 4; i < count; i++ {
		want = append(want, tabs[i].SessionPath)
	}
	for i := range want {
		if rest[i] != want[i] {
			t.Fatalf("roster order at %d = %s, want %s (full=%v)", i, rest[i], want[i], got)
		}
	}
}

func TestStartupHealthRosterSkeletonDetachedDedupeTL2599(t *testing.T) {
	dir := t.TempDir()
	open := filepath.Join(dir, "open.jsonl")
	skeleton := filepath.Join(dir, "skeleton.jsonl") // Ctrl==nil 的恢复骨架形态
	detached := filepath.Join(dir, "detached.jsonl")
	tabs := []*WorkspaceTab{
		nil,
		{ID: "gone", SessionPath: filepath.Join(dir, "gone.jsonl"), Removed: true},
		{ID: "closing", SessionPath: filepath.Join(dir, "closing.jsonl"), Closing: true},
		{ID: "blank", SessionPath: "   "},
		{ID: "open", SessionPath: open},
		{ID: "skel", SessionPath: skeleton},
	}
	detachedTabs := []*WorkspaceTab{
		{ID: "d2", SessionPath: detached},
		// 同会话既在 tab 又在 detached：只保留首个（tab 位次优先）。
		{ID: "d1", SessionPath: open},
	}
	got := startupHealthRosterPaths("skel", tabs, detachedTabs)
	want := []string{skeleton, open, detached}
	if len(got) != len(want) {
		t.Fatalf("roster = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("roster[%d] = %s, want %s (full=%v)", i, got[i], want[i], got)
		}
	}
}

func TestStartupHealthScanRosterSkipsMissingFileTL2599(t *testing.T) {
	// RestoredMissingPath 形态：tab 记着的路径在盘上不存在——stat 过滤把它
	// 剔出名单，扫描不会为缺失转录制造 load_error 误报。
	dir := t.TempDir()
	existing := filepath.Join(dir, "exists.jsonl")
	if err := os.WriteFile(existing, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	app := &App{
		tabs: map[string]*WorkspaceTab{
			"t1": {ID: "t1", SessionPath: existing},
			"t2": {ID: "t2", SessionPath: filepath.Join(dir, "missing.jsonl")},
		},
		tabOrder:         []string{"t1", "t2"},
		activeTabID:      "t1",
		detachedSessions: map[string]*WorkspaceTab{},
	}
	got := app.startupHealthScanRoster()
	if len(got) != 1 || got[0] != existing {
		t.Fatalf("roster = %v, want [%s] (missing path filtered)", got, existing)
	}
}

package main

// tl2599（包172）启动预载名单收敛——验收测试面（A1 破坏即红 + A3 读数）。
//
// 用户判据（2026-12-29 原话）：「用户没有打开的tab标签页的对话，在启动时进行
// 初始化显然是不合理的」。启动健康扫描段（scanRecentSessionHealth，callpoint
// "session_health"，tl2598 打点 boot: session reads / boot: session replay）
// 旧名单按「48h 内最近活跃、mtime 降序、上限 40」枚举磁盘上的全部会话并逐个
// 全量重放（解析/投影/hashes 构建，CPU 侧），未打开的对话（含 GC/协作线仍在
// 写、mtime 新鲜的大会话）全部被预载。
//
// 本文件三条用例（全程隔离 REASONIX_STATE_HOME，不触真实用户数据）：
//   - subset（A1）：扫描 findings 键集 ⊆ 打开 tab 会话集合。夹具会话都以
//     projection_over 判据稳定产出 finding，findings 键集即「被重放的会话集合」
//     的可观测面。旧名单下必红（破坏即红），名单收敛后转绿。
//   - zero-tabs（F-1 形态）：全关 tab 冷启动 → 扫描零产出。旧名单下必红。
//   - readings（A3）：schema-1 replace 大 payload 夹具驱动真实重放，捕获
//     boot: session reads 行的 loads / log_size_sum_bytes / body_read_bytes /
//     elapsed_ms 读数。名单收敛前后各跑一轮（同一用例、不同树态），读数写进
//     实施报告；本用例只记数不断言具体值（前后对比由两轮日志承担）。

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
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

// tl2599ReadingsLine 从捕获的 slog 文本里取 boot: session reads 计数行。
func tl2599ReadingsLine(t *testing.T, buf *strings.Builder) string {
	t.Helper()
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, "boot: session reads") {
			return line
		}
	}
	t.Fatalf("boot: session reads count line missing from captured log:\n%s", buf.String())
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
	findings := app.scanRecentSessionHealth()

	line := tl2599ReadingsLine(t, &buf)
	readings := map[string]string{}
	for _, m := range tl2599ReadingsNum.FindAllStringSubmatch(line, -1) {
		readings[m[1]] = m[2]
	}
	t.Logf("tl2599 prewarm readings callpoint=session_health findings=%d open=2 fixtures=4 readings=%v",
		len(findings), readings)
}

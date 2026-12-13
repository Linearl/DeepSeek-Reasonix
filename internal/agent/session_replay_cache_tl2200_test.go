package agent

// tl2200 缓存命中率观测面（打点面）验收测试：封闭枚举钉 + 场景矩阵 + 打点
// 单点源钉 + 破坏即红。
//
// 破坏即红对偶（任务书验收②）怎么红：
//   - 摘打点（删/绕过 logSessionReplayCacheLoad 调用）→ 场景矩阵每个子测试
//     的「恰一行」断言红（got 0 lines）；
//   - 新增 miss 路径未归类：
//       a) 绕开单点直接裸打日志 → TestTL2200SingleEmissionPointSourcePin 红；
//       b) 未登记的新 reason → typed 常量编译面挡（裸字符串赋不进枚举类型）
//          + 运行时护栏降级 other+detail=unregistered_reason 上屏自曝；
//       c) 正常分支改标 other（other 滥用）→ 该分支场景的精确 reason 断言红；
//   - 枚举加了新成员但没配场景 → TestTL2200ScenariosCoverClosedEnum 红
//     （封闭类与场景矩阵必须同步长）。
//
// 日志行形态（与实现逐字对应，断言不走裸 `|` 字面量，避免撞 go-test-iso 的
// 输出解析）：msg="cache: load" mode=hit|miss reason=<枚举> path=<原始
// logPath> messages=N log_bytes=B elapsed_ms=E [detail=...] [resumed_bytes=...]
// [resumed_ms=...] [err=...]。

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// ---- 捕获面：替换默认 slog，收 Info 级文本行 ----

type tl2200LogBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *tl2200LogBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *tl2200LogBuf) snapshot() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	text := strings.TrimRight(b.buf.String(), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// tl2200Capture redirects the default slog at Info level for the duration of
// the test. Tests in this package run sequentially (no t.Parallel here), so
// the swap is safe; non-cache lines from concurrent background goroutines are
// filtered out by the msg+path match in tl2200CacheLoadLines.
func tl2200Capture(t *testing.T) *tl2200LogBuf {
	t.Helper()
	buf := &tl2200LogBuf{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

// tl2200CacheLoadLines returns the cache-load observation lines belonging to
// one log path (the raw path spelling the line carries).
func tl2200CacheLoadLines(buf *tl2200LogBuf, logPath string) []string {
	var out []string
	for _, ln := range buf.snapshot() {
		if strings.Contains(ln, `msg="cache: load"`) && strings.Contains(ln, logPath) {
			out = append(out, ln)
		}
	}
	return out
}

var (
	tl2200ReasonRe   = regexp.MustCompile(`reason=([a-z_]+)`)
	tl2200DetailRe   = regexp.MustCompile(`detail=([a-z_]+)`)
	tl2200MessagesRe = regexp.MustCompile(`messages=(\d+)`)
	tl2200ElapsedRe  = regexp.MustCompile(`elapsed_ms=(\d+)`)
)

// tl2200RequireOneLine asserts the observation contract for one load: exactly
// one line for logPath, the exact expected mode+reason, required fields
// present. This is the assertion that turns red when the instrumentation is
// removed (0 lines) or re-routed (wrong reason / multiple lines).
func tl2200RequireOneLine(t *testing.T, buf *tl2200LogBuf, logPath, mode, reason string) string {
	t.Helper()
	lines := tl2200CacheLoadLines(buf, logPath)
	if len(lines) != 1 {
		t.Fatalf("cache-load lines for %s: got %d, want exactly 1 (lines=%v) — 摘打点或重复打点即红",
			logPath, len(lines), lines)
	}
	ln := lines[0]
	if !strings.Contains(ln, "mode="+mode) {
		t.Fatalf("line lacks mode=%s: %s", mode, ln)
	}
	m := tl2200ReasonRe.FindStringSubmatch(ln)
	if len(m) != 2 || m[1] != reason {
		t.Fatalf("reason = %v, want %q — 分支改标/其他滥用即红: %s", m, reason, ln)
	}
	if !tl2200MessagesRe.MatchString(ln) || !tl2200ElapsedRe.MatchString(ln) || !strings.Contains(ln, "log_bytes=") {
		t.Fatalf("line missing required fields (messages/log_bytes/elapsed_ms): %s", ln)
	}
	return ln
}

func tl2200RequireDetail(t *testing.T, ln, detail string) {
	t.Helper()
	m := tl2200DetailRe.FindStringSubmatch(ln)
	if len(m) != 2 || m[1] != detail {
		t.Fatalf("detail = %v, want %q: %s", m, detail, ln)
	}
}

// tl2200WriteTornTail appends a half-written record — the torn-tail shape the
// writer can leave behind (same bytes as the tl2169 torn fixture).
func tl2200WriteTornTail(t testing.TB, sessionPath string, nextIndex int) {
	t.Helper()
	logPath := store.SessionEventLog(sessionPath)
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open event log for torn append: %v", err)
	}
	defer f.Close()
	torn := `{"schema_version":1,"type":"append","message_index":` + strconv.Itoa(nextIndex) + `,"messages":[{"role":"user","cont`
	if _, err := f.WriteString(torn); err != nil {
		t.Fatalf("write torn tail: %v", err)
	}
}

// ---- 验收①封闭类：枚举集合逐字钉死 ----

func TestTL2200LoadReasonClosedEnum(t *testing.T) {
	// 封闭类逐字对照：任何增删改名都必须连场景矩阵一起改（破坏即红③）。
	want := []sessionReplayCacheLoadReason{
		"hit", "resumed",
		"first_load", "invalidated", "save_bump", "version_change",
		"other",
	}
	if len(allSessionReplayCacheLoadReasons) != len(want) {
		t.Fatalf("closed enum size %d, want %d (成员=%v) — 封闭类变了必须同步场景矩阵",
			len(allSessionReplayCacheLoadReasons), len(want), allSessionReplayCacheLoadReasons)
	}
	seen := map[sessionReplayCacheLoadReason]bool{}
	for i, w := range want {
		got := allSessionReplayCacheLoadReasons[i]
		if got != w {
			t.Fatalf("enum[%d] = %q, want %q（顺序与拼写都是契约）", i, got, w)
		}
		if seen[got] {
			t.Fatalf("enum member %q duplicated", got)
		}
		seen[got] = true
		if !sessionReplayCacheLoadReasonRegistered(got) {
			t.Fatalf("enum member %q not found by the registry lookup", got)
		}
	}
	// 命中侧/失效侧切分：只有 hit/resumed 是 mode=hit。
	for _, r := range allSessionReplayCacheLoadReasons {
		wantHit := r == replayLoadHit || r == replayLoadResumed
		if r.hitSide() != wantHit {
			t.Fatalf("hitSide(%q) = %v, want %v", r, r.hitSide(), wantHit)
		}
	}
}

// ---- 验收①场景矩阵：每个决策分支恰好一行、精确 reason、必备字段 ----

func TestTL2200LoadScenarioMatrix(t *testing.T) {
	t.Run("first_load", func(t *testing.T) {
		dir := t.TempDir()
		sessionPath := tl2169WriteSchema1Log(t, dir, 400, 50, 256)
		buf := tl2200Capture(t)
		res, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
		if err != nil {
			t.Fatalf("first load: %v", err)
		}
		if want := 450; len(res.msgs) != want {
			t.Fatalf("decoded %d msgs, want %d", len(res.msgs), want)
		}
		ln := tl2200RequireOneLine(t, buf, store.SessionEventLog(sessionPath), "miss", "first_load")
		if tl2200DetailRe.MatchString(ln) {
			t.Fatalf("clean seed load must not carry a detail field: %s", ln)
		}
	})

	t.Run("hit", func(t *testing.T) {
		dir := t.TempDir()
		sessionPath := tl2169WriteSchema1Log(t, dir, 400, 50, 256)
		if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
			t.Fatalf("seed load: %v", err)
		}
		buf := tl2200Capture(t)
		res, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
		if err != nil {
			t.Fatalf("hit load: %v", err)
		}
		if len(res.msgs) != 450 {
			t.Fatalf("hit load served %d msgs, want 450", len(res.msgs))
		}
		tl2200RequireOneLine(t, buf, store.SessionEventLog(sessionPath), "hit", "hit")
	})

	t.Run("resumed", func(t *testing.T) {
		dir := t.TempDir()
		sessionPath := tl2169WriteSchema1Log(t, dir, 400, 50, 256)
		if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
			t.Fatalf("seed load: %v", err)
		}
		tl2169AppendTurns(t, sessionPath, 450, 3, 256)
		buf := tl2200Capture(t)
		res, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
		if err != nil {
			t.Fatalf("resumed load: %v", err)
		}
		if len(res.msgs) != 453 {
			t.Fatalf("resumed load served %d msgs, want 453", len(res.msgs))
		}
		ln := tl2200RequireOneLine(t, buf, store.SessionEventLog(sessionPath), "hit", "resumed")
		if !strings.Contains(ln, "resumed_bytes=") {
			t.Fatalf("resumed line missing resumed_bytes: %s", ln)
		}
	})

	t.Run("invalidated", func(t *testing.T) {
		dir := t.TempDir()
		sessionPath := tl2169WriteSchema1Log(t, dir, 400, 50, 256)
		if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
			t.Fatalf("seed load: %v", err)
		}
		// 失效镜像清理（InvalidateSessionGraph → 读侧缓存统一失效口）。
		InvalidateSessionGraph(sessionPath)
		buf := tl2200Capture(t)
		if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
			t.Fatalf("load after invalidate: %v", err)
		}
		tl2200RequireOneLine(t, buf, store.SessionEventLog(sessionPath), "miss", "invalidated")
		// 标记已被消费且缓存已重新播种：下一次 load 是命中，不是 invalidated。
		if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
			t.Fatalf("second load after invalidate: %v", err)
		}
		lines := tl2200CacheLoadLines(buf, store.SessionEventLog(sessionPath))
		if len(lines) != 2 {
			t.Fatalf("lines after invalidate+two loads: got %d, want 2", len(lines))
		}
		if m := tl2200ReasonRe.FindStringSubmatch(lines[1]); len(m) != 2 || m[1] != "hit" {
			t.Fatalf("second load after invalidate = %v, want hit（标记必须消费即清）", m)
		}
	})

	t.Run("invalidated_fresh_key", func(t *testing.T) {
		// 从未 load 过的键被 invalidate：下一次 load 标 invalidated（镜像
		// 清理在先），不是 first_load——归因语义钉。
		dir := t.TempDir()
		sessionPath := tl2169WriteSchema1Log(t, dir, 400, 50, 256)
		InvalidateSessionGraph(sessionPath)
		buf := tl2200Capture(t)
		if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
			t.Fatalf("load after fresh-key invalidate: %v", err)
		}
		tl2200RequireOneLine(t, buf, store.SessionEventLog(sessionPath), "miss", "invalidated")
	})

	t.Run("version_change_shrunk", func(t *testing.T) {
		dir := t.TempDir()
		sessionPath := tl2169WriteSchema1Log(t, dir, 400, 50, 256)
		if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
			t.Fatalf("seed load: %v", err)
		}
		logPath := store.SessionEventLog(sessionPath)
		smallSeed, err := json.Marshal([]provider.Message{{Role: provider.RoleUser, Content: "tl2200 rotated small"}})
		if err != nil {
			t.Fatalf("marshal small seed: %v", err)
		}
		smallBytes, err := json.Marshal(tl2169EventRecord{SchemaVersion: sessionEventSchemaVersion, Type: sessionEventTypeReplace,
			Revision: 9, Messages: smallSeed, CreatedAt: time.UnixMilli(1765400900000)})
		if err != nil {
			t.Fatalf("marshal small record: %v", err)
		}
		if err := os.WriteFile(logPath, append(smallBytes, '\n'), 0o600); err != nil {
			t.Fatalf("rewrite smaller: %v", err)
		}
		buf := tl2200Capture(t)
		if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
			t.Fatalf("load after shrink: %v", err)
		}
		ln := tl2200RequireOneLine(t, buf, logPath, "miss", "version_change")
		tl2200RequireDetail(t, ln, "shrunk")
	})

	t.Run("version_change_rewrote", func(t *testing.T) {
		dir := t.TempDir()
		sessionPath := tl2169WriteSchema1Log(t, dir, 400, 50, 256)
		if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
			t.Fatalf("seed load: %v", err)
		}
		logPath := store.SessionEventLog(sessionPath)
		info, err := os.Stat(logPath)
		if err != nil {
			t.Fatalf("stat log: %v", err)
		}
		rewriteSeed, err := json.Marshal([]provider.Message{{Role: provider.RoleUser, Content: "tl2200 rewritten"}})
		if err != nil {
			t.Fatalf("marshal rewrite seed: %v", err)
		}
		sameShape, err := json.Marshal(tl2169EventRecord{SchemaVersion: sessionEventSchemaVersion, Type: sessionEventTypeReplace,
			Revision: 10, Messages: rewriteSeed, CreatedAt: time.UnixMilli(1765400950000)})
		if err != nil {
			t.Fatalf("marshal same-size record: %v", err)
		}
		sameShape = append(append([]byte(nil), sameShape...), '\n')
		if int64(len(sameShape)) < info.Size() {
			pad := make([]byte, info.Size()-int64(len(sameShape)))
			for i := range pad {
				pad[i] = ' '
			}
			sameShape = append(sameShape[:len(sameShape)-1], append(pad, '\n')...)
		}
		if int64(len(sameShape)) != info.Size() {
			t.Fatalf("same-size fixture construction failed: %d vs %d", len(sameShape), info.Size())
		}
		if err := os.WriteFile(logPath, sameShape, 0o600); err != nil {
			t.Fatalf("same-size rewrite: %v", err)
		}
		if err := os.Chtimes(logPath, info.ModTime().Add(2*time.Second), info.ModTime().Add(2*time.Second)); err != nil {
			t.Fatalf("bump mtime: %v", err)
		}
		buf := tl2200Capture(t)
		if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
			t.Fatalf("load after same-size rewrite: %v", err)
		}
		ln := tl2200RequireOneLine(t, buf, logPath, "miss", "version_change")
		tl2200RequireDetail(t, ln, "rewrote")
	})

	t.Run("save_bump", func(t *testing.T) {
		dir := t.TempDir()
		sessionPath := tl2169WriteSchema1Log(t, dir, 400, 50, 256)
		if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
			t.Fatalf("seed load: %v", err)
		}
		tl2200WriteTornTail(t, sessionPath, 450)
		buf := tl2200Capture(t)
		res, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
		if err != nil {
			t.Fatalf("torn load: %v", err)
		}
		if !res.damaged {
			t.Fatal("torn load must report damaged")
		}
		ln := tl2200RequireOneLine(t, buf, store.SessionEventLog(sessionPath), "miss", "save_bump")
		tl2200RequireDetail(t, ln, "resume_dirty")
	})

	t.Run("first_load_not_seeded", func(t *testing.T) {
		// never-seedable 会话形态：撕尾从第一笔就在 → 全量重放 damaged →
		// 入不了缓存 → 之后每次 load 都是 miss。detail=not_seeded 一条 grep
		// 即可定谳（装机窗反复全价形态的主导嫌疑）。
		dir := t.TempDir()
		sessionPath := tl2169WriteSchema1Log(t, dir, 400, 50, 256)
		tl2200WriteTornTail(t, sessionPath, 450)
		buf := tl2200Capture(t)
		res, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
		if err != nil {
			t.Fatalf("torn-first load: %v", err)
		}
		if !res.damaged {
			t.Fatal("torn-first load must report damaged")
		}
		ln := tl2200RequireOneLine(t, buf, store.SessionEventLog(sessionPath), "miss", "first_load")
		tl2200RequireDetail(t, ln, "not_seeded")
	})
}

// ---- 静默路径与 other 归态 ----

func TestTL2200SilentAndOtherPaths(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 400, 50, 256)
	logPath := store.SessionEventLog(sessionPath)

	// (a) 禁用直通：改动前零副作用语义 → 不打点。
	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("seed load: %v", err)
	}
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "0")
	buf := tl2200Capture(t)
	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("disabled load: %v", err)
	}
	if lines := tl2200CacheLoadLines(buf, logPath); len(lines) != 0 {
		t.Fatalf("disabled passthrough must stay silent, got %v", lines)
	}
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "1")

	// (b) traversal 屏障：CodeQL 形态路径，真实路径零频 → 静默（计数器在）。
	// 路径拼写用 tl2176 的 helper——filepath.Join 会把 ".." 清洗掉，绕不过屏障。
	buf = tl2200Capture(t)
	traversalLog := tl2176TraversalLogPath(t, sessionPath)
	_, _ = replaySessionEventLogForRead(context.Background(), traversalLog, defaultSessionReplayLimits, newSessionTranscriptHasher())
	if lines := tl2200CacheLoadLines(buf, traversalLog); len(lines) != 0 {
		t.Fatalf("traversal barrier must stay silent, got %v", lines)
	}

	// (c) stat 失败（日志文件不存在）：全量重放报诚实错误 + reason=other。
	if err := os.Remove(logPath); err != nil {
		t.Fatalf("remove log: %v", err)
	}
	buf = tl2200Capture(t)
	if _, err := replaySessionEventLogForRead(context.Background(), logPath, defaultSessionReplayLimits, newSessionTranscriptHasher()); err == nil {
		t.Fatal("missing log must surface an error")
	}
	ln := tl2200RequireOneLine(t, buf, logPath, "miss", "other")
	tl2200RequireDetail(t, ln, "stat_failed")
}

// ---- 封闭类与场景矩阵同步生长钉 ----

// tl2200ScenarioReasons maps every enum member to the test that covers it.
// Adding an enum member without adding coverage here turns
// TestTL2200ScenariosCoverClosedEnum red.
var tl2200ScenarioReasons = map[sessionReplayCacheLoadReason]string{
	replayLoadHit:           "TestTL2200LoadScenarioMatrix/hit",
	replayLoadResumed:       "TestTL2200LoadScenarioMatrix/resumed",
	replayLoadFirstLoad:     "TestTL2200LoadScenarioMatrix/first_load (+/first_load_not_seeded)",
	replayLoadInvalidated:   "TestTL2200LoadScenarioMatrix/invalidated (+/invalidated_fresh_key)",
	replayLoadSaveBump:      "TestTL2200LoadScenarioMatrix/save_bump",
	replayLoadVersionChange: "TestTL2200LoadScenarioMatrix/version_change_shrunk + version_change_rewrote",
	replayLoadOther:         "TestTL2200SilentAndOtherPaths/stat_failed（entry_oversize 形态同 helper 出口，513MiB 造价 fixtures 不造——实现里已归类，见交付报告已知边界）",
}

func TestTL2200ScenariosCoverClosedEnum(t *testing.T) {
	for _, r := range allSessionReplayCacheLoadReasons {
		if tl2200ScenarioReasons[r] == "" {
			t.Fatalf("enum member %q has no covering scenario — 新 miss 路径必须归类+配场景（tl2200 破坏即红）", r)
		}
	}
	for r := range tl2200ScenarioReasons {
		if !sessionReplayCacheLoadReasonRegistered(r) {
			t.Fatalf("coverage table has stale/unregistered reason %q", r)
		}
	}
}

// ---- 打点单点源钉 ----

func TestTL2200SingleEmissionPointSourcePin(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	src, err := os.ReadFile(filepath.Join(filepath.Dir(thisFile), "session_replay_cache.go"))
	if err != nil {
		t.Fatalf("read cache source: %v", err)
	}
	if n := strings.Count(string(src), "slog.Info("); n != 1 {
		t.Fatalf("session_replay_cache.go has %d direct info-log call sites, want exactly 1（logSessionReplayCacheLoad）— 新增打点必须走单点 emit", n)
	}
	for _, banned := range []string{"slog.Debug(", "slog.Warn(", "slog.Error(", "slog.Default(", "log.Printf("} {
		if strings.Contains(string(src), banned) {
			t.Fatalf("session_replay_cache.go contains %q — 绕过单点 emit 的日志面即红", banned)
		}
	}
	if n := strings.Count(string(src), `slog.Info("cache: load"`); n != 1 {
		t.Fatalf("the observation-line emission form appears %d times, want 1 — 行文案唯一出口（注释里提及不算）", n)
	}
}

// ---- 性能对照 hook（验收③的绝对读数口；前后对照见交付报告） ----

func BenchmarkTL2200ReplayCacheHitLoad(b *testing.B) {
	dir := b.TempDir()
	sessionPath := tl2169WriteSchema1Log(b, dir, 4000, 0, 8192)
	if _, err := tl2169DecodeTranscript(b, sessionPath, newSessionTranscriptHasher()); err != nil {
		b.Fatalf("seed load: %v", err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := tl2169DecodeTranscript(b, sessionPath, newSessionTranscriptHasher()); err != nil {
			b.Fatalf("hit load: %v", err)
		}
	}
}

package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// newCaptureTraceRegistry 构造一个注入了时钟与日志捕获的聚合器，返回聚合
// 器与日志缓冲。tl2310 聚合行契约测试的公共底座。
func newCaptureTraceRegistry() (*switchTraceRegistry, *bytes.Buffer) {
	var buf bytes.Buffer
	r := newSwitchTraceRegistry()
	r.emitFn = func(msg string, attrs ...any) {
		slog.New(slog.NewTextHandler(&buf, nil)).Info(msg, attrs...)
	}
	return r, &buf
}

// tl2310 验收 1：一次切换产出五段独立耗时读数。前端回传三段（valid/
// assemble/viewport）+ backend 两段（save/runtime）在同一行聚合输出，且
// 各键可按 tab+seq 串联。
func TestSwitchTraceMergesFiveSegmentsOneLine(t *testing.T) {
	r, buf := newCaptureTraceRegistry()
	base := time.Now()
	r.nowFn = func() time.Time { return base }

	rec := r.beginBackend("tab-a")
	if rec == nil {
		t.Fatal("sampling on: beginBackend must return a record")
	}
	r.noteSave(rec, 12, 34)
	r.noteRuntimeReady(rec, 56)

	payload := `{"seq":7,"state":"resident-hit","validMs":3,"assembleMs":89,"viewportMs":5,"sendReadyKnown":true,"sendReadyLagMs":42}`
	if !r.mergeFrontend("tab-a", mustParseSample(t, payload)) {
		t.Fatal("mergeFrontend must emit while sampling is on")
	}
	out := buf.String()
	for _, want := range []string{
		"session switch trace",
		"tab=tab-a",
		"seq=7",
		"state=resident-hit",
		"valid_ms=3",
		"assemble_ms=89",
		"viewport_ms=5",
		"runtime_ms=56",
		"save_ms=46",       // snapshot 12 + write 34
		"save_snapshot_ms=12",
		"save_write_ms=34",
		"send_ready_lag_ms=42",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("aggregated trace missing %q:\n%s", want, out)
		}
	}
}

// tl2310 验收 2：三态样本口径——state 键原样透传（resident-hit /
// resident-stale / cold 由采集侧决定），聚合行可区分。
func TestSwitchTraceCarriesStateLabel(t *testing.T) {
	for _, state := range []string{switchTraceStateHit, switchTraceStateStale, switchTraceStateCold} {
		r, buf := newCaptureTraceRegistry()
		payload := `{"seq":1,"state":"` + state + `","validMs":1,"assembleMs":2,"viewportMs":3}`
		if !r.mergeFrontend("tab-s", mustParseSample(t, payload)) {
			t.Fatalf("state %s: mergeFrontend must emit", state)
		}
		if out := buf.String(); !strings.Contains(out, "state="+state) {
			t.Fatalf("state %s missing from output:\n%s", state, out)
		}
	}
}

// runtime 晚到（构建未完成时前端先回传）：聚合行 runtime_ms=-1 标记进行中，
// 构建完成后补发行带同一 tab#seq——两行可拼接出完整五段。
func TestSwitchTraceRuntimePendingThenLateLine(t *testing.T) {
	r, buf := newCaptureTraceRegistry()
	base := time.Now()
	r.nowFn = func() time.Time { return base }

	_ = r.beginBackend("tab-late")
	payload := `{"seq":3,"state":"cold","validMs":1,"assembleMs":2,"viewportMs":4}`
	if !r.mergeFrontend("tab-late", mustParseSample(t, payload)) {
		t.Fatal("mergeFrontend must emit")
	}
	if out := buf.String(); !strings.Contains(out, "runtime_ms=-1") {
		t.Fatalf("pending runtime must surface as -1:\n%s", out)
	}
	r.emitRuntimeLate("tab-late", 812)
	out := buf.String()
	if !strings.Contains(out, "session switch trace runtime") ||
		!strings.Contains(out, "tab=tab-late") ||
		!strings.Contains(out, "seq=3") ||
		!strings.Contains(out, "runtime_ms=812") {
		t.Fatalf("late runtime line must carry same tab+seq:\n%s", out)
	}
}

// backend 记录超过 TTL：前端回传不再合并旧切换的保存链段（防跨切换串数据）。
func TestSwitchTraceBackendTTLExpiry(t *testing.T) {
	r, buf := newCaptureTraceRegistry()
	base := time.Now()
	clock := base
	r.nowFn = func() time.Time { return clock }

	rec := r.beginBackend("tab-old")
	r.noteSave(rec, 100, 200)
	clock = base.Add(switchTraceBackendTTL + time.Second)
	payload := `{"seq":9,"state":"cold","validMs":1,"assembleMs":2,"viewportMs":3}`
	if !r.mergeFrontend("tab-old", mustParseSample(t, payload)) {
		t.Fatal("frontend-only trace still emits past TTL")
	}
	if out := buf.String(); strings.Contains(out, "save_ms=300") {
		t.Fatalf("expired backend record must NOT merge:\n%s", out)
	}
}

// 验收 4：详细采样一键关闭——关采样后 beginBackend=nil、mergeFrontend=false、
// 无日志行；重新开启后恢复。既有日志口径不受开关影响（本测试只验本件行）。
func TestSwitchTraceSamplingGate(t *testing.T) {
	r, buf := newCaptureTraceRegistry()
	r.sampling.Store(false)
	if rec := r.beginBackend("tab-off"); rec != nil {
		t.Fatal("sampling off: beginBackend must return nil")
	}
	payload := `{"seq":5,"state":"cold","validMs":1,"assembleMs":1,"viewportMs":1}`
	if r.mergeFrontend("tab-off", mustParseSample(t, payload)) {
		t.Fatal("sampling off: mergeFrontend must not emit")
	}
	if out := buf.String(); strings.Contains(out, "session switch trace") {
		t.Fatalf("sampling off: no trace lines allowed:\n%s", out)
	}
	r.sampling.Store(true)
	if rec := r.beginBackend("tab-off"); rec == nil {
		t.Fatal("sampling re-enabled: beginBackend must work again")
	}
}

// 验收 4 绑定面：App 方法读写同一开关（零值 App 可用——绑定层无状态）。
func TestSwitchTraceSamplingBinding(t *testing.T) {
	a := &App{}
	prev := a.SwitchTraceSamplingEnabled()
	defer switchTraces.sampling.Store(prev)
	a.SetSwitchTraceSampling(false)
	if a.SwitchTraceSamplingEnabled() {
		t.Fatal("SetSwitchTraceSampling(false) must disable")
	}
	a.SetSwitchTraceSampling(true)
	if !a.SwitchTraceSamplingEnabled() {
		t.Fatal("SetSwitchTraceSampling(true) must enable")
	}
}

// 载荷解析：正常解析 / 坏 JSON 拒收 / seq<=0 拒收 / 空载荷拒收。
// 诊断通道绝不反噬调用方的前提是解析失败可判别。
func TestParseSwitchTraceSample(t *testing.T) {
	if s, ok := ParseSwitchTraceSample(`{"seq":2,"validMs":4}`); !ok || s.Seq != 2 || s.ValidMs != 4 {
		t.Fatalf("valid payload rejected: ok=%v sample=%+v", ok, s)
	}
	for _, bad := range []string{"", "   ", "not-json", `{"seq":0}`, `{"seq":-1,"validMs":1}`} {
		if _, ok := ParseSwitchTraceSample(bad); ok {
			t.Fatalf("bad payload %q must be rejected", bad)
		}
	}
}

// 实测数②③键位：只有采集到的键才出现在行上（0/未采集不冒充读数）。
func TestSwitchTraceMetricKeysOptional(t *testing.T) {
	r, buf := newCaptureTraceRegistry()
	payload := `{"seq":11,"state":"resident-stale","validMs":2,"assembleMs":3,"viewportMs":4,` +
		`"appendOnly":"true","staleOldBytes":100,"staleNewBytes":260,"staleOldItems":5,"staleNewItems":13,` +
		`"top1Bytes":900,"top2Bytes":700,"idleBytes":450,"revisitKnown":true,"revisitMs":17000}`
	if !r.mergeFrontend("tab-m", mustParseSample(t, payload)) {
		t.Fatal("mergeFrontend must emit")
	}
	out := buf.String()
	for _, want := range []string{
		"append_only=true", "stale_old_bytes=100", "stale_new_bytes=260",
		"stale_old_items=5", "stale_new_items=13",
		"top1_bytes=900", "top2_bytes=700", "idle_bytes=450", "revisit_ms=17000",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("metric key missing %q:\n%s", want, out)
		}
	}
	// 无实测数的最小载荷：不出现 append_only / top1_bytes 键。
	r2, buf2 := newCaptureTraceRegistry()
	minPayload := `{"seq":12,"state":"resident-hit","validMs":1,"assembleMs":1,"viewportMs":1}`
	_ = r2.mergeFrontend("tab-n", mustParseSample(t, minPayload))
	out2 := buf2.String()
	for _, banned := range []string{"append_only=", "top1_bytes=", "revisit_ms="} {
		if strings.Contains(out2, banned) {
			t.Fatalf("un-collected metric must not appear (%s):\n%s", banned, out2)
		}
	}
}

func mustParseSample(t *testing.T, payload string) switchTraceSample {
	t.Helper()
	s, ok := ParseSwitchTraceSample(payload)
	if !ok {
		t.Fatalf("fixture payload must parse: %s", payload)
	}
	return s
}

// tl2310 Commit 2：运行时构建段回填——build 先于前端回传完成时聚合行直接
// 合并耗时，无补发行。
func TestSwitchTraceRuntimeDoneBeforeMerge(t *testing.T) {
	r, buf := newCaptureTraceRegistry()
	base := time.Now()
	r.nowFn = func() time.Time { return base }

	_ = r.beginBackend("tab-pre")
	r.noteRuntimeBuildDone("tab-pre", 777, "ok")
	payload := `{"seq":21,"state":"cold","validMs":1,"assembleMs":2,"viewportMs":3}`
	if !r.mergeFrontend("tab-pre", mustParseSample(t, payload)) {
		t.Fatal("mergeFrontend must emit")
	}
	out := buf.String()
	if !strings.Contains(out, "runtime_ms=777") {
		t.Fatalf("pre-merge build must merge into the line:\n%s", out)
	}
	if strings.Contains(out, "session switch trace runtime") {
		t.Fatalf("no late line expected when build finished first:\n%s", out)
	}
}

// build 晚于前端回传完成：聚合行 runtime_ms=-1，随后补发行带同 tab#seq。
func TestSwitchTraceRuntimeDoneAfterMerge(t *testing.T) {
	r, buf := newCaptureTraceRegistry()
	base := time.Now()
	r.nowFn = func() time.Time { return base }

	_ = r.beginBackend("tab-post")
	payload := `{"seq":22,"state":"cold","validMs":1,"assembleMs":2,"viewportMs":3}`
	_ = r.mergeFrontend("tab-post", mustParseSample(t, payload))
	r.noteRuntimeBuildDone("tab-post", 640, "ok")
	out := buf.String()
	if !strings.Contains(out, "runtime_ms=-1") || !strings.Contains(out, "seq=22") {
		t.Fatalf("merged line must mark runtime pending:\n%s", out)
	}
	if !strings.Contains(out, "runtime_ms=640") {
		t.Fatalf("late line must carry the build ms:\n%s", out)
	}
}

// superseded/error build：回填 -2 显式标记（不冒充 0 / 永远 pending）。
func TestSwitchTraceRuntimeDoneSuperseded(t *testing.T) {
	r, buf := newCaptureTraceRegistry()
	_ = r.beginBackend("tab-sup")
	r.noteRuntimeBuildDone("tab-sup", 5000, "superseded")
	payload := `{"seq":23,"state":"cold","validMs":1,"assembleMs":2,"viewportMs":3}`
	_ = r.mergeFrontend("tab-sup", mustParseSample(t, payload))
	if out := buf.String(); !strings.Contains(out, "runtime_ms=-2") {
		t.Fatalf("superseded build must surface as -2:\n%s", out)
	}
}

// 启动恢复链的 build（该 tab 无待合并切换记录）静默：不产生任何行。
func TestSwitchTraceRuntimeDoneWithoutSwitchRecord(t *testing.T) {
	r, buf := newCaptureTraceRegistry()
	r.noteRuntimeBuildDone("tab-startup-build", 9000, "ok")
	if out := buf.String(); strings.Contains(out, "session switch trace") {
		t.Fatalf("startup build must stay silent:\n%s", out)
	}
}

// 同一条 backend 记录只允许合并一次：第二次前端回传（同 tab 旧回包/重试）
// 不得再次输出 backend 段（防跨切换双计）。
func TestSwitchTraceBackendMergesOnce(t *testing.T) {
	r, buf := newCaptureTraceRegistry()
	rec := r.beginBackend("tab-once")
	r.noteSave(rec, 10, 20)
	p1 := `{"seq":31,"state":"cold","validMs":1,"assembleMs":2,"viewportMs":3}`
	p2 := `{"seq":32,"state":"cold","validMs":1,"assembleMs":2,"viewportMs":3}`
	_ = r.mergeFrontend("tab-once", mustParseSample(t, p1))
	_ = r.mergeFrontend("tab-once", mustParseSample(t, p2))
	out := buf.String()
	if strings.Count(out, "save_ms=30") != 1 {
		t.Fatalf("backend segments must merge exactly once:\n%s", out)
	}
	if !strings.Contains(out, "seq=32") {
		t.Fatalf("second frontend trace must still emit:\n%s", out)
	}
}

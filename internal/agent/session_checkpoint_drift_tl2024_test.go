package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl2024：checkpoint 外部改动漂移检测测试矩阵（调研报告 §测试 10 条的检测器
// 半边；渲染半边见 desktop/frontend/src/__tests__/checkpoint-drift-banner.test.tsx）。
//
// 钉1 主链（15:03 形态复现）：checkpoint 改而 events 未动且 checkpoint 更新
//     → drift 判中，LoadSession/LoadSessionTail 都携带 verdict。
// 钉2/钉6 健康保存静默：相等字节 + checkpoint 更新（正常保存的常态时序）→ nil。
// 钉3 stale checkpoint 静默：checkpoint 更旧（事件日志前进后的合法形态）→ nil。
// 钉4 damaged 短路：torn log 走 heal 链，不判漂移。
// 钉5 checkpoint-only 不进入判定。
// 附加：sidecar 缺失只退化为全判定，不多报（快拒失守的无害半边）。
// 门1 开关默认关：同场景零判定（引入前逐字节行为的破坏即红对偶——开关误
//     默认开会在这里红）。
//
// 全部用临时目录构造（tl2003 数据红线：不触碰真实会话）。

// enableCheckpointDrift isolates REASONIX_HOME and turns the tl2024 lab
// switch on for this test (compact_ranges_tl1419 isolateModelRangesConfig
// precedent). Not parallel-safe (process-wide env), like its precedent.
func enableCheckpointDrift(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if err := cfg.SetExperimentalCheckpointDrift(true); err != nil {
		t.Fatalf("SetExperimentalCheckpointDrift: %v", err)
	}
	if err := cfg.SaveTo(filepath.Join(home, "config.toml")); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	if !config.CheckpointDriftLive() {
		t.Fatal("CheckpointDriftLive = false after enabling; the live read does not see the saved switch")
	}
}

// appendExternalCheckpointLine appends one externally-authored message line to
// the .jsonl checkpoint (the 15:03 manual-merge signature: checkpoint changes,
// event log untouched) and forces deterministic mtimes: checkpoint strictly
// newer than the event log.
func appendExternalCheckpointLine(t *testing.T, path string) {
	t.Helper()
	line, err := json.Marshal(provider.Message{Role: provider.RoleUser, Content: "externally merged message"})
	if err != nil {
		t.Fatalf("marshal external line: %v", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatalf("open checkpoint: %v", err)
	}
	if _, err := f.Write(append([]byte{'\n'}, line...)); err != nil {
		f.Close()
		t.Fatalf("append external line: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close checkpoint: %v", err)
	}
	forceMtimes(t, path, 1*time.Hour, 2*time.Hour)
}

// truncateLastCheckpointLine drops the checkpoint's final line and ages the
// file behind the event log: the stale-checkpoint shape an append-only
// sequence leaves behind when the display append lane refused.
func truncateLastCheckpointLine(t *testing.T, path string) {
	t.Helper()
	data := readAllString(t, path)
	trimmed := strings.TrimRight(data, "\n")
	idx := strings.LastIndex(trimmed, "\n")
	if idx < 0 {
		t.Fatal("checkpoint has a single line; nothing to truncate")
	}
	if err := os.WriteFile(path, []byte(trimmed[:idx+1]), 0o644); err != nil {
		t.Fatalf("truncate checkpoint: %v", err)
	}
	forceMtimes(t, path, 2*time.Hour, 1*time.Hour)
}

// forceMtimes pins deterministic mtimes: the checkpoint dated checkpointAge
// ago and the event log logAge ago (future-relative offsets keep the ordering
// exact regardless of write-time granularity).
func forceMtimes(t *testing.T, checkpoint string, checkpointAge, logAge time.Duration) {
	t.Helper()
	now := time.Now()
	if err := os.Chtimes(checkpoint, now.Add(-checkpointAge), now.Add(-checkpointAge)); err != nil {
		t.Fatalf("chtimes checkpoint: %v", err)
	}
	if err := os.Chtimes(store.SessionEventLog(checkpoint), now.Add(-logAge), now.Add(-logAge)); err != nil {
		t.Fatalf("chtimes log: %v", err)
	}
}

func readAllString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// 钉1 主链：15:03 形态——checkpoint 改（277 行合并件的缩小复现），events 未
// 动，checkpoint 更新。判中且 verdict 携带两侧条数；hydrate 路径
// （LoadSessionTail）与全量读同样携带。
func TestTl2024CheckpointDriftExternalEditDetected(t *testing.T) {
	enableCheckpointDrift(t)
	path := filepath.Join(t.TempDir(), "whale.jsonl")
	sessionWithTurns(t, path, 2)

	baseline, err := LoadSession(path)
	if err != nil {
		t.Fatalf("LoadSession baseline: %v", err)
	}
	if baseline.CheckpointDrift() != nil {
		t.Fatal("fresh save reports drift; the healthy baseline must stay silent")
	}
	replayCount := len(baseline.Messages)

	appendExternalCheckpointLine(t, path)

	loaded, err := LoadSession(path)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	drift := loaded.CheckpointDrift()
	if drift == nil {
		t.Fatal("external checkpoint edit (checkpoint changed, event log untouched, checkpoint newer) was not detected — 15:03 silent-overwrite shape regressed to silence")
	}
	if drift.ReplayMessages != replayCount || drift.CheckpointMessages != replayCount+1 {
		t.Fatalf("drift counts = (replay %d, checkpoint %d), want (%d, %d)", drift.ReplayMessages, drift.CheckpointMessages, replayCount, replayCount+1)
	}
	if drift.ReplayDigestHex == "" || drift.ReplayDigestHex == drift.CheckpointDigestHex {
		t.Fatal("drift digests missing or equal; the decode-compare funnel regressed")
	}
	if drift.CheckpointMtimeUnix <= drift.EventsMtimeUnix {
		t.Fatalf("drift mtimes inverted: checkpoint %d <= events %d", drift.CheckpointMtimeUnix, drift.EventsMtimeUnix)
	}
	// 会话内容保持权威源视角（读路径零改变）：重放条数不变。
	if len(loaded.Messages) != replayCount {
		t.Fatalf("loaded messages = %d, want %d (the authoritative replay must not absorb the checkpoint edit)", len(loaded.Messages), replayCount)
	}

	tail, err := LoadSessionTail(path)
	if err != nil {
		t.Fatalf("LoadSessionTail: %v", err)
	}
	if tail.CheckpointDrift() == nil {
		t.Fatal("hydrate (LoadSessionTail) lost the drift verdict; the first-paint banner would never fire")
	}
}

// 门1：开关默认关（铁律 2）——同 15:03 场景零判定。开关被误默认开时这里红。
func TestTl2024CheckpointDriftDisabledByDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	if config.CheckpointDriftLive() {
		t.Fatal("CheckpointDriftLive = true with a default config; iron rule 2 broken")
	}
	path := filepath.Join(t.TempDir(), "whale.jsonl")
	sessionWithTurns(t, path, 2)
	appendExternalCheckpointLine(t, path)
	loaded, err := LoadSession(path)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if loaded.CheckpointDrift() != nil {
		t.Fatal("detector ran while the lab switch is off")
	}
}

// 钉2/钉6：健康保存后（字节相等、checkpoint 更新——save.go 全量重写以
// checkpoint 写收尾的常态时序）静默；重复 load（快拒路径）同样静默。
func TestTl2024CheckpointDriftHealthySaveSilent(t *testing.T) {
	enableCheckpointDrift(t)
	path := filepath.Join(t.TempDir(), "whale.jsonl")
	sessionWithTurns(t, path, 2)
	// 正常保存的时序里 checkpoint 恒晚于事件日志落笔；把两个文件都拨到
	// 「checkpoint 更新」的明确形态，字节相等门（门4）必须独自压住。
	forceMtimes(t, path, 1*time.Hour, 2*time.Hour)
	for i := 0; i < 2; i++ {
		loaded, err := LoadSession(path)
		if err != nil {
			t.Fatalf("LoadSession round %d: %v", i, err)
		}
		if loaded.CheckpointDrift() != nil {
			t.Fatalf("healthy save reported drift on round %d — the decode-equality gate regressed", i)
		}
	}
}

// 钉3：stale checkpoint（checkpoint 更旧且内容落后——append 序列合法形态）
// 必须被 mtime 甄别门排除。
func TestTl2024CheckpointDriftStaleCheckpointSilent(t *testing.T) {
	enableCheckpointDrift(t)
	path := filepath.Join(t.TempDir(), "whale.jsonl")
	sessionWithTurns(t, path, 3)
	truncateLastCheckpointLine(t, path)
	loaded, err := LoadSession(path)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if loaded.CheckpointDrift() != nil {
		t.Fatal("stale checkpoint (older mtime, shorter transcript) reported as external drift — the mtime gate regressed")
	}
}

// 钉4：damaged 事件日志让位 heal 链——checkpoint 较新且不同也不判漂移
// （crash 后自身写与外部改动在损坏现场不可分辨，报了就是误报）。
func TestTl2024CheckpointDriftDamagedLogYieldsToHeal(t *testing.T) {
	enableCheckpointDrift(t)
	path := filepath.Join(t.TempDir(), "whale.jsonl")
	sessionWithTurns(t, path, 2)
	appendExternalCheckpointLine(t, path)
	logPath := store.SessionEventLog(path)
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatalf("open log: %v", err)
	}
	if _, err := f.Write([]byte(`{"schema_version":1,"type":"append","mess`)); err != nil {
		f.Close()
		t.Fatalf("write torn tail: %v", err)
	}
	f.Close()
	loaded, err := LoadSession(path)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if !loaded.eventLogDamaged {
		t.Fatal("event log not flagged damaged; the torn-tail fixture regressed")
	}
	if loaded.CheckpointDrift() != nil {
		t.Fatal("damaged log reported checkpoint drift; the heal-first short-circuit regressed")
	}
}

// 钉5：checkpoint-only（无事件日志）不进入判定——四步规程后的合法形态。
func TestTl2024CheckpointDriftCheckpointOnlySilent(t *testing.T) {
	enableCheckpointDrift(t)
	path := filepath.Join(t.TempDir(), "whale.jsonl")
	s := NewSession("sys")
	s.Add(provider.Message{Role: provider.RoleUser, Content: "merged history"})
	s.Add(provider.Message{Role: provider.RoleAssistant, Content: "reply"})
	if err := writeSessionMessages(path, s.Snapshot()); err != nil {
		t.Fatalf("writeSessionMessages: %v", err)
	}
	loaded, err := LoadSession(path)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if loaded.CheckpointDrift() != nil {
		t.Fatal("checkpoint-only session reported drift; the detector must stay out of the checkpoint fallback path")
	}
}

// 附加：display index sidecar 缺失 → 快拒失守，退化为全判定——digest 相等
// 仍然静默（sidecar 延迟只多耗时，不多报）。checkpoint 拨到更新形态，让
// 全判定真正走满（若只靠 mtime 门排除则本测试空转）。
func TestTl2024CheckpointDriftMissingSidecarStillSilent(t *testing.T) {
	enableCheckpointDrift(t)
	path := filepath.Join(t.TempDir(), "whale.jsonl")
	sessionWithTurns(t, path, 2)
	forceMtimes(t, path, 1*time.Hour, 2*time.Hour)
	if err := os.Remove(store.SessionDisplayIndex(path)); err != nil {
		t.Fatalf("remove display index: %v", err)
	}
	loaded, err := LoadSession(path)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if loaded.CheckpointDrift() != nil {
		t.Fatal("missing sidecar produced a false drift; the decode-equality gate must absorb quick-reject misses")
	}
}

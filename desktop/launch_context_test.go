package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// tl1977 steer③ 验收：launch context 行的两个只读来源（launcher 死亡留痕 +
// update-restart marker）在场的各形态。全部注入临时路径，不碰真实用户数据。

func swapBootLaunchPaths(t *testing.T, evidenceJSON, markerJSON string) {
	t.Helper()
	evPath := filepath.Join(t.TempDir(), "lifecycle", "last-abnormal-exit.json")
	mkPath := filepath.Join(t.TempDir(), "update-restart-marker.json")
	if evidenceJSON != "" {
		if err := os.MkdirAll(filepath.Dir(evPath), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(evPath, []byte(evidenceJSON), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if markerJSON != "" {
		if err := os.WriteFile(mkPath, []byte(markerJSON), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	oldEv, oldMk := bootLaunchEvidencePath, bootLaunchMarkerPath
	bootLaunchEvidencePath = func() string { return evPath }
	bootLaunchMarkerPath = func() string { return mkPath }
	t.Cleanup(func() {
		bootLaunchEvidencePath, bootLaunchMarkerPath = oldEv, oldMk
	})
}

func launchEvidenceJSON(exitedAt time.Time) string {
	body, _ := json.Marshal(map[string]any{
		"schemaVersion": 1,
		"pid":           44124,
		"exitCode":      2,
		"exitedAt":      exitedAt.UTC().Format(time.RFC3339Nano),
		"reason":        "exit=2: nonzero exit with no known desktop sender",
	})
	return string(body)
}

const launchMarkerJSON = `{"at":1796290000,"pid":44124,"reason":"updater","version":"v1.38.4-20261203"}`

// 主用例：fresh 死亡记录在场（20261203 crash 形态）→ prev_exit_* 四字段齐、
// mode=after_abnormal_exit；无记录无 marker → mode=normal 零附加字段。
func TestBootLaunchContextFreshAbnormalExit(t *testing.T) {
	now := time.Now()
	swapBootLaunchPaths(t, launchEvidenceJSON(now.Add(-3*time.Minute)), "")

	ctx := buildBootLaunchContext(now)
	if ctx.Mode != "after_abnormal_exit" {
		t.Fatalf("mode = %q, want after_abnormal_exit", ctx.Mode)
	}
	kv := kvMap(ctx.Attrs)
	if kv["prev_exit_pid"] != 44124 || kv["prev_exit_code"] != 2 {
		t.Fatalf("prev exit fields = %v", kv)
	}
	if kv["prev_exit_age_s"].(int64) < 0 || kv["prev_exit_age_s"].(int64) > 180 {
		t.Fatalf("prev_exit_age_s = %v", kv["prev_exit_age_s"])
	}
	if kv["prev_exit_reason"] == "" {
		t.Fatal("prev_exit_reason must be present (the launcher's classification)")
	}

	// 安静形态：两文件皆缺 → normal、零附加字段。
	swapBootLaunchPaths(t, "", "")
	ctx = buildBootLaunchContext(now)
	if ctx.Mode != "normal" || len(ctx.Attrs) != 0 {
		t.Fatalf("quiet boot ctx = %+v", ctx)
	}
}

// 模式优先级：update-restart marker 在场时即使死亡记录也 fresh，mode 仍判
// 更新重启（计划内退出不误标异常），但 prev_exit_* 事实字段照报。
func TestBootLaunchContextMarkerBeatsAbnormalHint(t *testing.T) {
	now := time.Now()
	swapBootLaunchPaths(t, launchEvidenceJSON(now.Add(-time.Minute)), launchMarkerJSON)

	ctx := buildBootLaunchContext(now)
	if ctx.Mode != "update_restart" {
		t.Fatalf("mode = %q, want update_restart", ctx.Mode)
	}
	kv := kvMap(ctx.Attrs)
	if kv["prev_exit_code"] != 2 {
		t.Fatalf("prev fields must still ride along: %v", kv)
	}
	if kv["update_restart_reason"] != "updater" {
		t.Fatalf("marker reason = %v", kv["update_restart_reason"])
	}
}

// 陈旧记录：过了 fresh 窗但未过保留窗 → 只报事实（prev_exit_* 在、mode 仍
// normal）；过了保留窗 → 完全不复述（lifecycle 链负责清理）。
func TestBootLaunchContextStaleEvidence(t *testing.T) {
	now := time.Now()
	swapBootLaunchPaths(t, launchEvidenceJSON(now.Add(-2*time.Hour)), "")
	ctx := buildBootLaunchContext(now)
	if ctx.Mode != "normal" {
		t.Fatalf("stale-but-kept record must not claim after_abnormal_exit, mode=%q", ctx.Mode)
	}
	if kv := kvMap(ctx.Attrs); kv["prev_exit_pid"] != 44124 {
		t.Fatalf("facts must still be reported: %v", ctx.Attrs)
	}

	swapBootLaunchPaths(t, launchEvidenceJSON(now.Add(-8*24*time.Hour)), "")
	ctx = buildBootLaunchContext(now)
	if ctx.Mode != "normal" || len(ctx.Attrs) != 0 {
		t.Fatalf("beyond retention the record must be silent, ctx=%+v", ctx)
	}
}

// 对偶（破坏即红）：损坏/异版文件必须等价于缺席——证据解析绝不能反噬启动，
// 也不能把别人的记录误读成本 boot 的上下文。
func TestBootLaunchContextToleratesGarbage(t *testing.T) {
	now := time.Now()
	swapBootLaunchPaths(t, `{"schemaVersion":99,"pid":1,"exitCode":2,"exitedAt":"nope"}`, "not json")
	ctx := buildBootLaunchContext(now)
	if ctx.Mode != "normal" || len(ctx.Attrs) != 0 {
		t.Fatalf("garbage sources must read as absent, ctx=%+v", ctx)
	}

	// 未来时刻的记录（时钟回拨残留）同样不复述。
	swapBootLaunchPaths(t, launchEvidenceJSON(now.Add(time.Hour)), "")
	ctx = buildBootLaunchContext(now)
	if ctx.Mode != "normal" || len(ctx.Attrs) != 0 {
		t.Fatalf("future-dated record must be silent, ctx=%+v", ctx)
	}
}

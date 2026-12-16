package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
)

// tl2191：GC 转交（远程接管 force 链路）交割写权后，桌面后台自动保存撞
// stale 写权属预期让位路径——写权已主动让给远端（新持有者在写），弹
// 「会话自动保存失败：session write authority stale」横幅会诱导用户误判为
// 故障。验收①：该路径静默让位（无用户面 Notice，slog 仍记）。
// 破坏即红对偶（验收②）：stale 让位不得消费 autosave 防抖窗口，紧随其后
// 的真实保存失败（磁盘错等）必须立即照常发失败 Notice。
func TestReportTabSnapshotErrorAutosaveStaleYieldsSilently(t *testing.T) {
	app := NewApp()
	tab := &WorkspaceTab{ID: "tab_stale_yield", Sink: newTabSink("tab_stale_yield", app, nil)}

	// 复现路径形态：错误经 %w 包裹（snapshotTabForAction 链路同形）。
	app.reportTabSnapshotError(tab, "autosave", fmt.Errorf("snapshot: %w", agent.ErrSessionWriteAuthorityStale))
	if got := bufferedAutosaveNoticeTexts(t, tab); len(got) != 0 {
		t.Fatalf("stale-yield autosave must not emit a user notice, got %q", got)
	}

	app.reportTabSnapshotError(tab, "autosave", errors.New("disk unhappy"))
	got := bufferedAutosaveNoticeTexts(t, tab)
	if len(got) != 1 || !strings.Contains(got[0], "Session autosave failed: disk unhappy") {
		t.Fatalf("real autosave failure after stale yield must still warn, got %q", got)
	}
	tab.SaveMu.Lock()
	armed := tab.LastAutosaveWarnAt
	tab.SaveMu.Unlock()
	if armed.IsZero() {
		t.Fatal("real failure must arm the autosave debounce timestamp")
	}
}

// tl2191 破坏即红对偶②：stale 收窄只限 autosave 面——用户显式动作前的
// 保存撞 stale 仍照常告警（不可静默）；写权缺失（missing）形态不是让位，
// 也维持告警。
func TestReportTabSnapshotErrorStaleNarrowingFaces(t *testing.T) {
	app := NewApp()
	tab := &WorkspaceTab{ID: "tab_stale_faces", Sink: newTabSink("tab_stale_faces", app, nil)}

	app.reportTabSnapshotError(tab, "changing model", fmt.Errorf("save: %w", agent.ErrSessionWriteAuthorityStale))
	got := bufferedAutosaveNoticeTexts(t, tab)
	if len(got) != 1 || !strings.Contains(got[0], "Session save failed before changing model:") || !strings.Contains(got[0], "session write authority stale") {
		t.Fatalf("action-boundary stale save must keep warning, got %q", got)
	}

	app.reportTabSnapshotError(tab, "autosave", agent.ErrSessionWriteAuthorityMissing)
	got = bufferedAutosaveNoticeTexts(t, tab)
	if len(got) != 2 || !strings.Contains(got[1], "Session autosave failed: session write authority missing") {
		t.Fatalf("authority-missing autosave must keep warning, got %q", got)
	}
}

// bufferedAutosaveNoticeTexts reads the notice texts the tab sink buffered in
// the #9601 pending queue (tests run without a wails ctx; the same bytes
// setContext would flush). Follows the crash_analysis_test.go capture shape.
func bufferedAutosaveNoticeTexts(t *testing.T, tab *WorkspaceTab) []string {
	t.Helper()
	if tab == nil || tab.Sink == nil {
		t.Fatal("tab and sink must exist")
	}
	tab.Sink.Mu.RLock()
	buffered := append([]tabcore.RuntimeEventEnvelope(nil), tab.Sink.PendingRuntimeEvents...)
	tab.Sink.Mu.RUnlock()
	var texts []string
	for _, env := range buffered {
		if env.Name != eventChannel || len(env.Payload) == 0 {
			continue
		}
		wire, err := json.Marshal(env.Payload[0])
		if err != nil {
			continue
		}
		var decoded struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		}
		if json.Unmarshal(wire, &decoded) != nil || decoded.Kind != "notice" {
			continue
		}
		texts = append(texts, decoded.Text)
	}
	return texts
}

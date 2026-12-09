package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tl2146（tl2129 #5 时间戳补面）：legacy 平铺事件回放的压缩行把记录自带的
// 时间戳读时填充到 HistoryMessage 既有共享可选字段 CreatedAt（user.message
// 同一 promptHistoryEventMillis 解析器）。持久化零变化——只读不写；缺时间戳
// 的旧记录维持 CreatedAt=0（wire omitempty 省略，前端 CardTime 对 0 值不
// 渲染，降级不显示）。schema-2 会话不经此回放路径（压缩 briefing 是机器契约，
// provider 转写里本就没有 role=compaction 行），故无投影/sidecar 影响。
func TestPreviewEventCompactionCarriesRecordTimestamp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	body := strings.Join([]string{
		`{"kind":"compaction_started","compaction":{"trigger":"manual"},"ts":1776000000000}`,
		`{"kind":"compaction_done","compaction":{"trigger":"manual","messages":6,"summary":"Kept the current task."},"ts":"2026-12-09T09:12:00Z"}`,
		`{"kind":"compaction_started","compaction":{"trigger":"auto"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := previewSessionMessages(dir, path)
	if err != nil {
		t.Fatalf("previewSessionMessages: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("preview history length = %d, want 3: %+v", len(got), got)
	}
	if got[0].Role != "compaction" || !got[0].Pending {
		t.Fatalf("row 0 = %+v, want pending compaction", got[0])
	}
	if got[0].CreatedAt != 1_776_000_000_000 {
		t.Fatalf("started createdAt = %d, want 1776000000000 (numeric ts)", got[0].CreatedAt)
	}
	if got[1].Role != "compaction" || got[1].Summary != "Kept the current task." {
		t.Fatalf("row 1 = %+v, want done compaction", got[1])
	}
	// RFC3339 string 形态走同一解析器（2026-12-09T09:12:00Z）。
	if got[1].CreatedAt != 1_796_807_520_000 {
		t.Fatalf("done createdAt = %d, want 1796807520000 (RFC3339 ts)", got[1].CreatedAt)
	}
	// 破坏即红对偶：缺时间戳的旧记录维持零值——wire omitempty 省略字段，
	// 前端降级不显示，回放行其余形状与改动前一致。
	if got[2].Role != "compaction" || !got[2].Pending || got[2].CreatedAt != 0 {
		t.Fatalf("row 2 = %+v, want pending compaction with zero createdAt", got[2])
	}
}

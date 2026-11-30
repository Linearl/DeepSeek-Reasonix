package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

// tl1896 消费侧统一 hydrate（sidecar 同步纪律首选方案）：
//   - 写侧 detach 落盘短引用（root=会话 workspace 绝对路径，防跨路径悬空）
//   - 读侧所有加载入口 hydrate 还原为 data URL → 内存恒 data URL 形态
//   - sidecar 哈希口径零变化：ref 形态盘上 load 后的 digest == dataURL 形态
//     的 digest（投影校验永不因存储形态变化而失效——用户口径「开关只决定
//     怎么存，读取都要支持两种形态」）
func TestTl1896ReadHydrateSidecarStable(t *testing.T) {
	SetAttachmentDetach(true)
	t.Cleanup(func() { SetAttachmentDetach(false) })

	ws := t.TempDir()
	big := "data:image/png;base64," + strings.Repeat("A", 400<<10) // payload 400KiB > 256KiB 阈值
	orig := []provider.Message{{Role: provider.RoleUser, Content: "img", Images: []string{big}}}

	// 写侧：detach 落盘（root=ws 绝对路径）→ ref 形态
	refed := detachedCopy(orig, ws)
	if refed[0].Images[0] == big {
		t.Fatal("gate on: expected detached reference, still data URL")
	}
	if !IsAttachmentRef(refed[0].Images[0]) {
		t.Fatalf("not a ref: %.80s", refed[0].Images[0])
	}
	// bin 落在 ws 绝对路径下
	if _, err := os.Stat(filepath.Join(ws, ".reasonix", "attachments")); err != nil {
		t.Fatalf("attachment dir not under ws root: %v", err)
	}

	// 盘上 ref 形态 JSONL（session 在 ws 内，cwd 与 ws 无关）
	sess := filepath.Join(ws, "sess.jsonl")
	if err := writeSessionMessages(sess, refed); err != nil {
		t.Fatal(err)
	}

	// 读侧：load 还原为 data URL（root=session 目录=ws，绝对路径解析）
	loaded, _, _, err := loadSessionMessages(sess)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 1 || loaded[0].Images[0] != big {
		t.Fatalf("hydrate failed: got %d msgs, img[0] prefix %.40s", len(loaded), imgPrefix(loaded))
	}

	// sidecar 零变化证明（对照法，唯一变量=存储形态）：
	// 盘A 存 dataURL 形态、盘B（上文 sess）存 ref 形态，两边 load 后 digest
	// 必须一致——消息经 JSON 往返的字段规范化两边同价，差异只可能来自存储
	// 形态。writeSessionMessages 不做 detach（detach 只在事件路径），盘A 天然
	// 是 dataURL 形态。
	sessA := filepath.Join(ws, "sessA.jsonl")
	if err := writeSessionMessages(sessA, orig); err != nil {
		t.Fatal(err)
	}
	loadedA, _, _, err := loadSessionMessages(sessA)
	if err != nil {
		t.Fatal(err)
	}
	dA, err := digestSessionMessages(loadedA)
	if err != nil {
		t.Fatal(err)
	}
	dB, err := digestSessionMessages(loaded)
	if err != nil {
		t.Fatal(err)
	}
	if dA != dB {
		t.Fatal("sidecar digest changed across storage forms — projection would invalidate")
	}
}

func imgPrefix(msgs []provider.Message) string {
	if len(msgs) == 0 || len(msgs[0].Images) == 0 {
		return "(none)"
	}
	return msgs[0].Images[0]
}

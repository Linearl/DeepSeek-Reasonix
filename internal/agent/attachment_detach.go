package agent

// tl1875 附件 base64 剥离（实验特性·存储组·未稳定）——竞品先例 zcode
// attachment-artifacts.ts（persistAttachmentDataUrl → ToolArtifactStore，
// 消息只存引用，provider 调用按需还原 recoverability=provider_ready）。
//
// 三段闭环（本文件）：
//   - 写盘 detach：events append/replace 与 checkpoint 落盘前，把 >256KiB 的
//     data URL（Images/Audio/Video）落盘 .reasonix/attachments/ 并替换为
//     引用标记 —— transcript/events 同源一处剥离双受益（磁盘瘦身主诉）。
//   - 读盘 hydrate：replay/checkpoint 读入时引用还原为 data URL —— 内存形态
//     与现网一致，provider/显示/估算零改动。
//   - fold 前 detach：压缩折叠域临时剥离 —— 摘要请求不再携带 60MB 级附件
//     （tl1770「fold 对附件生效」主诉）；折叠域被摘要替换，引用不外泄。
//
// 非目标：不改附件本体存储（attachments/ 目录语义不变）；不改 provider 传输
// （发送仍 base64——hydrate 保证）；小附件（≤ 阈值）保持 inline 不动。

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"reasonix/internal/provider"
)

const (
	// attachmentDetachThreshold 与 tl1172 trim 的 image 阈值同档：只剥内嵌
	// base64 大户，小图/短音频保持 inline（显示与重发零拷贝）。
	attachmentDetachThreshold = 256 << 10
	// attachmentRefPrefix 引用标记（盘上形态）：reasonix-attachment:<mediatype>|<rel>。
	// media type 保留原始 data URL 头（video/mp4、image/png…），hydrate 时
	// 重建同构 data URL——provider 传输格式零变化。
	attachmentRefPrefix = "reasonix-attachment:"
)

// attachmentDetachOn 全局 gate（实验特性·存储组·未稳定；boot 快照解析，
// 重启生效——SetPinnedIndexMode 同款）。默认关 = 行为与引入前逐字节一致。
var attachmentDetachOn atomic.Bool

// SetAttachmentDetach resolves the lab switch (experimental_attachment_detach)
// once before the first session write.
func SetAttachmentDetach(on bool) { attachmentDetachOn.Store(on) }

// AttachmentDetachEnabled reports whether the detach lane is armed.
func AttachmentDetachEnabled() bool { return attachmentDetachOn.Load() }

// detachDataURLs replaces oversized embedded data URLs in place with
// attachment references, persisting the bytes under <root>/.reasonix/attachments.
// A failed persist leaves the original data URL untouched (data-safety first:
// a lost attachment is worse than a fat transcript). Returns the number of
// detached entries. The caller owns the slice — in-place mutation is intended
// (private copies at every write site).
func detachDataURLs(msgs []provider.Message, root string) int {
	if !attachmentDetachOn.Load() {
		return 0
	}
	detached := 0
	for i := range msgs {
		detached += detachSlice(&msgs[i].Images, root)
		detached += detachSlice(&msgs[i].Audio, root)
		detached += detachSlice(&msgs[i].Video, root)
	}
	return detached
}

func detachSlice(urls *[]string, root string) int {
	if urls == nil || len(*urls) == 0 {
		return 0
	}
	n := 0
	for i, u := range *urls {
		if len(u) <= attachmentDetachThreshold || !strings.HasPrefix(u, "data:") {
			continue
		}
		ref, err := persistAttachmentDataURL(root, u)
		if err != nil {
			// 落盘失败保留原样——绝不因剥离丢数据。
			continue
		}
		(*urls)[i] = ref
		n++
	}
	return n
}

// persistAttachmentDataURL decodes the data URL, stores the bytes under
// <root>/.reasonix/attachments/detach-<ts>-<seq>.bin and returns
// reasonix-attachment:<mediatype>|<slash-rel-path>.
func persistAttachmentDataURL(root, dataURL string) (string, error) {
	mediaType := "application/octet-stream"
	if head, after, ok := strings.Cut(dataURL, ","); ok && strings.HasPrefix(head, "data:") {
		// head = data:<mediatype>[;params...]
		if mt, _, found := strings.Cut(strings.TrimPrefix(head, "data:"), ";"); found || true {
			if mt != "" {
				mediaType = mt
			}
		}
		_ = after
	}
	_, payload, ok := strings.Cut(dataURL, ";base64,")
	if !strings.HasPrefix(dataURL, "data:") || !ok {
		return "", fmt.Errorf("not a base64 data url")
	}
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "", fmt.Errorf("decode data url: %w", err)
	}
	dir := filepath.Join(root, ".reasonix", "attachments")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("detach-%d-%d.bin", time.Now().UnixNano(), attachmentPathSeq.Add(1))
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		rel = filepath.ToSlash(path)
	}
	return attachmentRefPrefix + mediaType + "|" + filepath.ToSlash(rel), nil
}

// attachmentPathSeq disambiguates same-nanosecond writes (atomic, process-local).
var attachmentPathSeq atomic.Uint64

// IsAttachmentRef reports whether s is a detached attachment reference.
func IsAttachmentRef(s string) bool {
	return strings.HasPrefix(s, attachmentRefPrefix)
}

// detachedCopy is the write-site adapter: private copy + conditional detach
// (gate off = pure copy, byte-identical to pre-tl1875 behavior). Every event
// record that carries messages funnels through it — transcript/events 同源
// 一处剥离双受益. tl1896 root 参：落盘路径按会话 workspace 绝对路径解析
//（原 "." 相对进程 cwd，跨路径时引用悬空）；fold 临时副本不落盘传 "." 即可。
func detachedCopy(msgs []provider.Message, root string) []provider.Message {
	cp := append([]provider.Message(nil), msgs...)
	detachDataURLs(cp, root)
	return cp
}

// hydrateDataURLs resolves references back to inline data URLs (best-effort:
// a missing file keeps the reference — readers degrade exactly like Load's
// missing-file semantics, never error the whole replay).
// 注意：读侧不看 gate——盘上一旦有引用（迁移脚本或开态写入），任何配置下都
// 必须能还原；gate 只管写侧是否新增剥离。
func hydrateDataURLs(msgs []provider.Message, root string) int {
	hydrated := 0
	for i := range msgs {
		hydrated += hydrateSlice(&msgs[i].Images, root)
		hydrated += hydrateSlice(&msgs[i].Audio, root)
		hydrated += hydrateSlice(&msgs[i].Video, root)
	}
	return hydrated
}

func hydrateSlice(urls *[]string, root string) int {
	if urls == nil || len(*urls) == 0 {
		return 0
	}
	n := 0
	for i, u := range *urls {
		if !IsAttachmentRef(u) {
			continue
		}
		body := strings.TrimPrefix(u, attachmentRefPrefix)
		mt, rel, found := strings.Cut(body, "|")
		if !found {
			mt, rel = "application/octet-stream", body
		}
		path := filepath.Join(root, filepath.FromSlash(rel))
		raw, err := os.ReadFile(path)
		if err != nil {
			continue // 文件缺失保持引用（读侧 best-effort）
		}
		(*urls)[i] = "data:" + mt + ";base64," + base64.StdEncoding.EncodeToString(raw)
		n++
	}
	return n
}

package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// ExportSessionSchemaOne writes the selected head of a schema-2 session as a
// self-contained schema-1 session at dst (a .jsonl path): the checkpoint, a
// one-record event log, and a meta sidecar older binaries can open. It is
// the rollback exit for users who must run a release that predates schema 2.
func ExportSessionSchemaOne(src, dst string) error {
	src, dst = strings.TrimSpace(src), strings.TrimSpace(dst)
	if src == "" || dst == "" {
		return fmt.Errorf("export session: source and destination are required")
	}
	if !strings.HasSuffix(dst, ".jsonl") {
		return fmt.Errorf("export session: destination %s must end in .jsonl", dst)
	}
	if sessionArtifactExists(dst) {
		return fmt.Errorf("export session: destination %s already exists", dst)
	}
	res, err := loadSessionTranscript(context.Background(), src, defaultSessionReplayLimits, nil)
	if err != nil {
		return err
	}
	if !res.schema2 {
		return fmt.Errorf("export session: %s is not a schema-2 session", src)
	}
	// tl2152 摘要持久化权威迁移: canonical 权威摘要随主记录落盘后，schema-1
	// 导出若整条搬运会把摘要当用户原话交给旧二进制渲染/搜索（前端无消息
	// Origin 字段，过滤只能在后端序列化侧）。导出剥摘要（判据 Origin==host
	// AND 摘要身份，与 canonical 恢复道同一 judge），原文全量保留——迁移前
	// 导出的 canonical 本就无摘要（摘要唯一存侧车），剥除即与迁移前行为逐
	// 字节同构，零信息损失（被摘原文仍在导出流水里）。
	// 已知边界（tl1227 交会，预存非本件引入）：schema-2 读面退役后
	// loadSessionTranscript 恒返 schema2=false，上方 schema2 门恒拒——过滤器
	// 语义以 stripCanonicalSummariesForExport 直测钉住；门本身的修法属
	// tl1227 域，候拍板不在本件扩面。
	res.msgs = stripCanonicalSummariesForExport(res.msgs)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	digest, err := digestSessionMessages(res.msgs)
	if err != nil {
		return err
	}
	if err := appendSessionReplaceEvent(dst, res.msgs, digest, 0, "export"); err != nil {
		return err
	}
	if err := writeSessionMessages(dst, res.msgs); err != nil {
		return err
	}
	meta := BranchMeta{ID: BranchID(dst), CreatedAt: time.Now().UTC(), Revision: 1, ContentDigest: digestString(digest), WriterID: SessionWriterID()}
	if srcMeta, ok, err := LoadBranchMeta(src); err == nil && ok {
		meta.Name, meta.Scope, meta.WorkspaceRoot = srcMeta.Name, srcMeta.Scope, srcMeta.WorkspaceRoot
		meta.TopicID, meta.TopicTitle, meta.CustomTitle, meta.Model = srcMeta.TopicID, srcMeta.TopicTitle, srcMeta.CustomTitle, srcMeta.Model
		meta.CreatedAt = srcMeta.CreatedAt
	}
	if err := saveBranchMeta(dst, meta, false); err != nil {
		return err
	}
	if err := writeSessionEventIndex(dst, res.msgs, digest, 1); err != nil {
		return err
	}
	_ = store.SessionEventLog(dst)
	return nil
}

// stripCanonicalSummariesForExport (tl2152) drops canonical-authority summary
// messages from an export head: 判据 Origin==host AND 摘要身份（与恢复道同一
// judge，单 Origin/单前缀形态一律保留——第三方插入内容按用户内容搬运）。
// Exporter-level E2E 走不通是预存 schema2 门问题（见上方注释），语义在此
// 单元钉住。
func stripCanonicalSummariesForExport(msgs []provider.Message) []provider.Message {
	filtered := make([]provider.Message, 0, len(msgs))
	for _, m := range msgs {
		if canonicalSummaryIdentity(m) {
			continue
		}
		filtered = append(filtered, m)
	}
	return filtered
}

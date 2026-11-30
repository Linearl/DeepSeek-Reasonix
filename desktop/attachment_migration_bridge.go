package main

// tl1875② 存量附件迁移桥（lab · storage · 实验特性）——两个 App 方法：
//   - ScanAttachmentMigration：dry-run 计数（不碰任何文件）；
//   - MigrateAttachments：confirm=true 门 + 备份→迁移→校验。
// 数据根=config.MemoryUserDir()（projects/*/sessions/*.jsonl）；附件本体落
// workspaceRoot/.reasonix/attachments（与写侧 detach 同根，前端传当前
// workspace）。迁移不看 attachmentDetachOn gate（用户显式动作）。

import (
	"fmt"
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/config"
)

// ScanAttachmentMigration counts large embedded data URLs across every session
// main record under the Reasonix user dir. Read-only dry-run.
func (a *App) ScanAttachmentMigration() (agent.AttachmentMigrationScan, error) {
	files, err := agent.SessionJSONLFiles(config.MemoryUserDir())
	if err != nil {
		return agent.AttachmentMigrationScan{}, fmt.Errorf("list session records: %w", err)
	}
	scan, err := agent.ScanAttachmentMigration(files)
	if err != nil {
		return agent.AttachmentMigrationScan{}, err
	}
	return scan, nil
}

// MigrateAttachments runs the one-shot存量迁移: backup each embedded file,
// replace large data URLs with attachment references, verify the result.
// confirm=true is required — the operation rewrites session records (a copy
// is kept under the returned backupDir before any write).
func (a *App) MigrateAttachments(confirm bool, workspaceRoot string) (agent.AttachmentMigrationResult, error) {
	if !confirm {
		return agent.AttachmentMigrationResult{}, fmt.Errorf("MigrateAttachments: confirm=true required (session records will be rewritten; a backup is taken first)")
	}
	if strings.TrimSpace(workspaceRoot) == "" {
		return agent.AttachmentMigrationResult{}, fmt.Errorf("MigrateAttachments: workspaceRoot is required (attachment bodies resolve against it)")
	}
	files, err := agent.SessionJSONLFiles(config.MemoryUserDir())
	if err != nil {
		return agent.AttachmentMigrationResult{}, fmt.Errorf("list session records: %w", err)
	}
	return agent.MigrateAttachmentFiles(files, config.MemoryUserDir(), workspaceRoot)
}

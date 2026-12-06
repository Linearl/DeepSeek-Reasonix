package main

// manage_shims.go — 包143 manage 簇二刷根侧薄壳垫片（独立文件：与 tl2011 线专属的
// session_shims.go 隔离，避免合并撞车；形态同 tl2011 session_shims.go）。
//
// 簇内实现迁 internal/desktop/session 后，main 侧既有消费点（留根测试等）经同名
// 别名零改动续用；G 批壳收拢时随消费点迁走后删除。wire 类型的别名在对应
// *_shells.go 文件内（绑定壳自含）。随段增量：本提交（M2）仅 manage_sessions
// 域垫片；M3/M4 的垫片随各自段提交。
import (
	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/sessioncatalog"
)

// manageSessionsOperation 类型别名（manage_sessions_test.go 留根消费；
// op log 的 JSON 形态不变）。
type manageSessionsOperation = session.ManageSessionsOperation

// ── M3a AI 会话标题纯函数段随件（消费：session_ai_title.go 编排半 /
// session_auto_ai_title.go / session_catalog_runtime.go / 留根测试）──

const (
	aiSessionTitleMaxTurns     = session.AITitleMaxTurns
	aiSessionTitleMaxTurnRunes = session.AITitleMaxTurnRunes
)

func sessionTitleTranscript(users []string) string { return session.SessionTitleTranscript(users) }

func topicSessionPreview(sessions []sessioncatalog.SessionRecord, path string) string {
	return session.TopicSessionPreview(sessions, path)
}

// ── M4 迁移文件搬移/回滚日志随件（迁自根 session_group_migrate.go；消费：
// session_group_migrate.go 主事务 MigrateSessionGroup/MoveSessionTopic。正文在域包
// session_group_migrate_artifacts.go；回滚方法随类型导出为 Rollback）──

func appendUniqueDir(dirs []string, dir string) []string {
	return session.AppendUniqueDir(dirs, dir)
}

type groupMigrationJournal = session.GroupMigrationJournal

// ── M3b 自动命名包级状态半随件（消费：session_auto_ai_title.go 编排半 / 留根测试）──
// 两个可变 seam（session.AutoAITitleGenerate / session.TitleModelConfigured）不走垫片：
// 根测试直指赋值（可变 seam 禁值拷贝别名——tl2010e §4-6）。

const autoAITitleStage = session.AutoAITitleStage

func autoAITitleAlreadyDone(sessionPath string) bool {
	return session.AutoAITitleAlreadyDone(sessionPath)
}

func rememberAutoAITitleDone(sessionPath string) { session.RememberAutoAITitleDone(sessionPath) }

func titleBasisDigest(transcript string) []byte { return session.TitleBasisDigest(transcript) }

// ── M3c 显示标签链随件（迁自根 session_display_label.go；原两个未导出 App 方法按 D14
// 「未导出方法不留壳」改为包级函数。消费：session_catalog_runtime.go /
// latest_session_workspace_shells.go / 留根测试）──

func recoveredSessionLabelSuffix(a *App) string {
	return manageHost{a}.RecoveredSessionLabelSuffix()
}

func sessionDisplayLabelForPath(a *App, sessionPath, topicLabel string) string {
	return session.SessionDisplayLabelForPath(manageHost{a}, sessionPath, topicLabel)
}

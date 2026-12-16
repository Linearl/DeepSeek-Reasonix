package main

// topic_shims.go — tl2013 分包 F1 批波1 随件：topic 域服务根消费面垫片。
//
// 分层归属=绑定壳过渡垫片（tl2011 session_shims 先例；G 批壳收拢时随消费点回收）。
// 形态纪律（tl2011 §2-4）：
//   - var 别名仅用于不可变初始化（desktopTopicState 为 *topic.TopicStateManager
//     共享实例，main 侧零重赋值——测试重赋值面直指 topic.TopicLegacyWriteHookForTest）；
//   - type 别名为 Go 原生类型别名（同型零拷贝）；
//   - 可变 seam（测试注入点）禁 var 值拷贝别名，main 测试赋值行直指 topic.X。

import (
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/desktop/internal/desktop/topic"

	"reasonix/internal/topicregistry"
)

// ── var / const / type 别名（共享实例或同型） ──────────────────────────

// desktopTopicState 别名共享包内唯一实例（app_lifecycle 装配 App.topicState 同源）。
var desktopTopicState = topic.DesktopTopicState

// topicStatusAwaitingDelivery 送达检查暂停态（真源 tabcore/topic 双层导出，别名同值）。
const topicStatusAwaitingDelivery = topic.StatusAwaitingDelivery

type topicRegisterOpts = topic.TopicRegisterOpts
type topicUnregisterOpts = topic.TopicUnregisterOpts
type topicScopeRef = topic.TopicScopeRef

// errTopicOpenArchived tl1793 归档空壳拒开哨兵（errors.New 值共享）。
var errTopicOpenArchived = topic.ErrTopicOpenArchived

// ── 函数委托垫片（读族） ──────────────────────────────────────────────

func loadTopicTitles(workspaceRoot string) map[string]string {
	return topic.LoadTopicTitles(workspaceRoot)
}

func loadTopicTitleSources(workspaceRoot string) map[string]string {
	return topic.LoadTopicTitleSources(workspaceRoot)
}

func loadTopicCreatedAts(workspaceRoot string) map[string]int64 {
	return topic.LoadTopicCreatedAts(workspaceRoot)
}

func loadTopicAutoTitleMeta(workspaceRoot string) map[string]tabcore.TopicAutoTitleMeta {
	return topic.LoadTopicAutoTitleMeta(workspaceRoot)
}

func saveTopicTitleIndex(workspaceRoot string, titles, sources map[string]string) error {
	return topic.SaveTopicTitleIndex(workspaceRoot, titles, sources)
}

func topicStateReadable(workspaceRoot string) error {
	return topic.TopicStateReadable(workspaceRoot)
}

// ── legacy 侧车路径族（tabs.go / wave2 留根件消费） ───────────────────

func topicTitlesPath(workspaceRoot string) string       { return topic.TitlesPath(workspaceRoot) }
func topicTitleSourcesPath(workspaceRoot string) string { return topic.TitleSourcesPath(workspaceRoot) }
func legacyTopicFilesExist(workspaceRoot string) bool {
	return topic.LegacyTopicFilesExist(workspaceRoot)
}

// ── 注册收点族（tabs.go / session 域留根件消费） ───────────────────────

func registerTopic(scope, workspaceRoot string, opt topicRegisterOpts, topicIDs ...string) error {
	return topic.RegisterTopic(scope, workspaceRoot, opt, topicIDs...)
}

func unregisterTopic(topicID string, opt topicUnregisterOpts) error {
	return topic.UnregisterTopic(topicID, opt)
}

func reorderTopicOrder(scope, workspaceRoot string, orderedTopicIDs []string) error {
	return topic.ReorderTopicOrder(scope, workspaceRoot, orderedTopicIDs)
}

func syncTopicRegistryIndex() { topic.SyncRegistryIndex() }

func topicRegistryOwnerOf(topicID string) (topicregistry.Entry, bool) {
	return topic.OwnerOf(topicID)
}

func topicRegistryWarmup() { topic.Warmup() }

// ── Deprecated 转发垫片：仅供既有测试沿用旧名（守卫豁免随本文件换代） ──

func prependTopicInProjectsFile(workspaceRoot, topicID string, ensureProject bool) error {
	return topic.PrependTopicInProjectsFile(workspaceRoot, topicID, ensureProject)
}

func prependTopicsInProjectsFile(workspaceRoot string, topicIDs []string, ensureProject bool) error {
	return topic.PrependTopicsInProjectsFile(workspaceRoot, topicIDs, ensureProject)
}

func removeTopicFromProjectsFile(topicID string) error {
	return topic.RemoveTopicFromProjectsFile(topicID)
}

// ── 迁移签名标记族（session_hooks_wiring 装配 + wave2 留根件消费） ─────

func invalidateTopicDirMarkers(dir string) error { return topic.InvalidateTopicDirMarkers(dir) }

func markTopicMigrationDone(dir string) { topic.MarkTopicMigrationDone(dir) }

func markTopicIndexRepairDone(dir string) { topic.MarkTopicIndexRepairDone(dir) }

// ── tl1793 归档空壳探针（tabs.go 消费） ───────────────────────────────

func topicArchivedInTrashDirs(dirs []string, topicID string) bool {
	return topic.TopicArchivedInTrashDirs(dirs, topicID)
}

// ── wave2 留根件消费面补遗（tl2013 波1 收口时发现） ───────────────────

func topicMigrationDone(dir string) bool { return topic.TopicMigrationDone(dir) }

func topicIndexRepairDone(dir string) bool { return topic.TopicIndexRepairDone(dir) }

// ── legacy 写族（store 回根白盒测试消费；wave2 留根件若消费同走） ─────

func loadLegacyStringMap(path string) (map[string]string, error) {
	return topic.LoadLegacyStringMap(path)
}

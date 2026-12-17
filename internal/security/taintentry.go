// Package security holds in-repo security registries (SSOT) consumed by both
// Go tests and the scripts/ static gates (mjs parsers).
//
// TaintEntryFuncs（tl2210 P1，tl2202 §三 P1 提案落地）登记「远端污点可达、
// 现码带 DotDot path barrier 形态」的函数。scripts/check-taint-path-barriers.mjs
// 解析本表并逐函数校验：
//
//	函数体内存在 os.Stat/os.Open/os.OpenFile/os.Create/os.WriteFile/
//	os.MkdirAll/sql.Open sink，且至少一个 sink 实参标识符被
//	strings.Contains(x, "..") guard → 绿；
//	存在 sink 但没有任何 sink 实参被 guard → 红
//	（tl2169 形态：guard 挂派生 key 而 sink 用 logPath）。
//
// 登记纪律（误报控制，tl2202 §三 P1）：
//   - 只录「函数体现码带 DotDot barrier 形态」的函数（名称+形态双核对后录入）。
//     「告警落点全集」不录——其中 jsonstore.go 等走 filepath.Rel 校验/重构形态，
//     录入会使门禁首跑即对 CodeQL 已判 closed 的函数报红（假红）。
//   - 本地路径面（panel UI/本机配置；146 条 won't-fix 的教训）永不录入。
//   - 加注册=显式决策：key="文件路径:函数名"，value=立项依据（tl 号/告警号）
//     与 barrier 形态备注。
//   - filepath.Clean 型 sanitizer（CodeQL 认可、不在本门判据内）函数不得录入，
//     否则假红；如需登记先在 mjs 门脚本头注预登记豁免形态。
//   - guard 的退出性（分支是否 return）不在 mjs 机械判据内，语义终审仍归
//     CodeQL 重扫与包级 go test；本门把发现点从「下一轮 Release 扫描」左移到写时。
package security

// TaintEntryFuncs maps "file:FuncName" to the taint basis (tl/alert numbers)
// and barrier-shape note. Parsed by scripts/check-taint-path-barriers.mjs
// (tl2192 retired.go SSOT 形态复刻：Go 源码内 SSOT，Go 测试可同钉，mjs 解析).
var TaintEntryFuncs = map[string]string{
	"internal/agent/session_replay_cache.go:replaySessionEventLogForRead":                  "tl2176（go/path-injection 复发批）：logPath 派生自远端可控 session 路径，os.Stat 前置 DotDot barrier（tl2169 只 guard 派生 key 的反例已修）",
	"internal/agent/session_replay_cache.go:replayFullAndMaybeSeed":                        "tl2176：logPath 前置 DotDot barrier，tail 种子 os.Stat 下游",
	"internal/agent/session_replay_prefix_cache.go:sessionReplayPrefixCachePut":            "tl2052 系：logPath 前置 DotDot barrier，os.Stat/head-probe sink 下游",
	"internal/agent/session_replay_prefix_cache.go:cachedSessionReplayResult":              "tl2052 系：logPath 前置 DotDot barrier，os.Stat/head-probe/tail-replay sink 下游",
	"internal/agent/session_events.go:replaySessionEventLogTailWithContext":                "tl2052 系：path 前置 DotDot barrier，os.Open sink 下游",
	"internal/agent/session_events.go:readSessionEventLogBytesAt":                          "tl2021 系：logPath 前置 DotDot barrier，os.Open sink 下游（prefix-cache Put/head 探针共用）",
	"internal/agent/session_eventlog_writer.go:readSessionEventLogHeader":                  "tl2021 #348：派生 log path feeds os.Open，DotDot barrier 前置",
	"internal/agent/session_load_cache.go:cachedSessionLoadResult":                         "tl2021 #349：派生 logPath feeds os.Stat，DotDot barrier 前置",
	"internal/agent/session_checkpoint_drift.go:detectSessionCheckpointDrift":              "tl2052 #353/#354：sessionPath（恢复面板 WinnerPath 前端可达）与其派生 logPath 双 DotDot barrier，全部 IO 面下游",
	"internal/tasklist/db.go:Open":                                                         "tl1999 #342：db override 模型可控，os.Stat/sql.Open 前置 DotDot barrier（HasSuffix .db 非认可 barrier，勿删 Contains guard）",
	"internal/tool/builtin/recall.go:deliverRecallFile":                                    "tl2021 #350/#351：dir 派生自远端污点 session 临时根，os.MkdirAll/os.WriteFile 下游，guard dir 断污点（Join 产物 path 无独立 guard——机械判据「至少一个 sink 实参被 guard」放行，CodeQL 语义终审）",
	"internal/agent/branch.go:ListBranches":                                                "tl2296 波1（go/path-injection 151 条）：(dir) DotDot barrier，保守出口",
	"internal/agent/branch.go:ensureBranchMetaUnlocked":                                    "tl2296 波1（go/path-injection 151 条）：(sessionPath) DotDot barrier，保守出口",
	"internal/agent/branch.go:saveBranchMetaContext":                                       "tl2296 波1（go/path-injection 151 条）：(sessionPath) DotDot barrier，保守出口",
	"internal/agent/compact_metrics_tl1837.go:appendCompactMetricsRecord":                  "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/compact_metrics_tl1837.go:truncateCompactMetricsTail":                  "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/custom_agent_md.go:LoadCustomAgents":                                   "tl2296 波1（go/path-injection 151 条）：(dir) DotDot barrier，保守出口",
	"internal/agent/decision_pattern.go:extractDecisionPatterns":                           "tl2296 波1（go/path-injection 151 条）：(transcript) DotDot barrier，保守出口",
	"internal/agent/pinned_context_migrate.go:migratePinnedContextSidecar":                 "tl2296 波1（go/path-injection 151 条）：(oldPath, newPath) DotDot barrier，保守出口",
	"internal/agent/prepair_splice.go:ReadPreRepairSpliceLedger":                           "tl2296 波1（go/path-injection 151 条）：(sessionPath) DotDot barrier，保守出口",
	"internal/agent/prepair_splice.go:prepairSpliceFileStamp":                              "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/projection.go:LoadCompactionState":                                     "tl2296 波1（go/path-injection 151 条）：(sessionPath) DotDot barrier，保守出口",
	"internal/agent/projection.go:RemoveCompactionState":                                   "tl2296 波1（go/path-injection 151 条）：(sessionPath) DotDot barrier，保守出口",
	"internal/agent/recovery_chain_scan.go:ScanSessionChainViews":                          "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/recovery_chain_scan.go:countTranscriptLines":                           "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/recovery_consolidate.go:RewritePinnedContextSessionID":                 "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/recovery_consolidate.go:promoteRecoveryCopyToMain":                     "tl2296 波1（go/path-injection 151 条）：(mainPath, winnerPath, dir) DotDot barrier，保守出口",
	"internal/agent/recovery_consolidate.go:recoveryCopiesForMain":                         "tl2296 波1（go/path-injection 151 条）：(mainPath) DotDot barrier，保守出口",
	"internal/agent/recovery_external_graft.go:GraftSessionExternalPrefix":                 "tl2296 波1（go/path-injection 151 条）：(mainPath, externalTranscript) DotDot barrier，保守出口",
	"internal/agent/recovery_gc.go:MoveTrashArtifactTo":                                    "tl2296 波1（go/path-injection 151 条）：(src, dst) DotDot barrier，保守出口",
	"internal/agent/recovery_gc.go:SweepTrashStragglers":                                   "tl2296 波1（go/path-injection 151 条）：(dir, itemDir) DotDot barrier，保守出口",
	"internal/agent/recovery_gc.go:clearRecoveryTrashPending":                              "tl2296 波1（go/path-injection 151 条）：(itemDir) DotDot barrier，保守出口",
	"internal/agent/recovery_gc.go:contentSnapshotCacheKey":                                "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/recovery_gc.go:contentSnapshotFileStamp":                               "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/recovery_gc.go:finishRecoveryTrashMove":                                "tl2296 波1（go/path-injection 151 条）：(dir, path, itemDir) DotDot barrier，保守出口",
	"internal/agent/recovery_gc.go:moveRecoveryTrashPath":                                  "tl2296 波1（go/path-injection 151 条）：(src, dst) DotDot barrier，保守出口",
	"internal/agent/recovery_gc.go:publishRecoveryTrashStage":                              "tl2296 波1（go/path-injection 151 条）：(dir, stageDir) DotDot barrier，保守出口",
	"internal/agent/recovery_gc.go:readRecoveryTrashPending":                               "tl2296 波1（go/path-injection 151 条）：(itemDir) DotDot barrier，保守出口",
	"internal/agent/recovery_gc.go:reconcileRecoveryTrashStage":                            "tl2296 波1（go/path-injection 151 条）：(dir, itemDir) DotDot barrier，保守出口",
	"internal/agent/recovery_gc.go:reconcileRecoveryTrashStages":                           "tl2296 波1（go/path-injection 151 条）：(dir) DotDot barrier，保守出口",
	"internal/agent/recovery_gc.go:regularRecoveryTrashPath":                               "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/recovery_gc.go:removeEmptyRecoveryTrashStage":                          "tl2296 波1（go/path-injection 151 条）：(itemDir) DotDot barrier，保守出口",
	"internal/agent/recovery_gc.go:reserveRecoveryTrashStage":                              "tl2296 波1（go/path-injection 151 条）：(dir) DotDot barrier，保守出口",
	"internal/agent/recovery_gc.go:writeRecoveryTrashMeta":                                 "tl2296 波1（go/path-injection 151 条）：(itemDir) DotDot barrier，保守出口",
	"internal/agent/recovery_gc.go:writeRecoveryTrashMetaExisting":                         "tl2296 波1（go/path-injection 151 条）：(itemDir) DotDot barrier，保守出口",
	"internal/agent/save.go:RewriteAndSaveCompact":                                         "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/save.go:tryWithSessionSaveLocks":                                       "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/save.go:withSessionSaveLocks":                                          "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/save_cleanup.go:ListCleanupPending":                                    "tl2296 波1（go/path-injection 151 条）：(dir) DotDot barrier，保守出口",
	"internal/agent/save_cleanup.go:ReconcileSessionSidecars":                              "tl2296 波1（go/path-injection 151 条）：(dir) DotDot barrier，保守出口",
	"internal/agent/save_cleanup.go:migrateSessionSidecars":                                "tl2296 波1（go/path-injection 151 条）：(oldPath, newPath) DotDot barrier，保守出口",
	"internal/agent/save_cleanup.go:reconcileOverlongSessionFilenames":                     "tl2296 波1（go/path-injection 151 条）：(dir) DotDot barrier，保守出口",
	"internal/agent/save_cleanup.go:removeStaleSessionLeaseInfoSidecar":                    "tl2296 波1（go/path-injection 151 条）：(basePath, sidecarPath) DotDot barrier，保守出口",
	"internal/agent/save_cleanup.go:renameOverlongSession":                                 "tl2296 波1（go/path-injection 151 条）：(oldPath) DotDot barrier，保守出口",
	"internal/agent/save_cleanup.go:reparentSessionBranches":                               "tl2296 波1（go/path-injection 151 条）：(dir) DotDot barrier，保守出口",
	"internal/agent/save_list.go:ListSessionOrderWithRecoveryPreferenceResolver":           "tl2296 波1（go/path-injection 151 条）：(dir) DotDot barrier，保守出口",
	"internal/agent/save_list.go:LoadBranchMetaCached":                                     "tl2296 波1（go/path-injection 151 条）：(sessionPath) DotDot barrier，保守出口",
	"internal/agent/save_listing_projection.go:probeTranscriptTailNewestCreatedAt":         "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/save_locks.go:sessionMetaLockTarget":                                   "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/save_persist_state.go:snapshotNoOpReason":                              "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/save_persist_state.go:snapshotTailWindowClean":                         "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/save_persist_state.go:warnVanishedPersistedFiles":                      "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/save_recovery_helpers.go:healEmptyCheckpointFromWAL":                   "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/save_recovery_helpers.go:writeRecoveryBranchAtPath":                    "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/save_recovery_lifecycle_1352.go:RecoveryForkCountForTopic":             "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/save_writer_tail.go:writerTailDecision":                                "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/session_collab_tools.go:executeFull":                                   "tl2296 波1（go/path-injection 151 条）：(id.SessionPath) DotDot barrier，保守出口",
	"internal/agent/session_collab_tools.go:executeOutline":                                "tl2296 波1（go/path-injection 151 条）：(id.SessionPath) DotDot barrier，保守出口",
	"internal/agent/session_collab_tools.go:sessionEventLogStats":                          "tl2296 波1（go/path-injection 151 条）：(sessionPath) DotDot barrier，保守出口",
	"internal/agent/session_content.go:SessionContentModTime":                              "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/session_content_probe.go:probeEventLogHasConversationContent":          "tl2296 波1（go/path-injection 151 条）：(logPath) DotDot barrier，保守出口",
	"internal/agent/session_content_probe.go:probeJSONLHasConversationContent":             "tl2296 波1（go/path-injection 151 条）：(sessionPath) DotDot barrier，保守出口",
	"internal/agent/session_display_range.go:LoadSessionDisplayMessageRange":               "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/session_display_read_model.go:appendSessionDisplayReadModel":           "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/session_eventlog_index.go:Current":                                     "tl2296 波1（go/path-injection 151 条）：(sessionPath) DotDot barrier，保守出口",
	"internal/agent/session_events.go:appendSessionEvent":                                  "tl2296 波1（go/path-injection 151 条）：(sessionPath) DotDot barrier，保守出口",
	"internal/agent/session_events.go:preserveDamagedEventLogTail":                         "tl2296 波1（go/path-injection 151 条）：(sessionPath, logPath) DotDot barrier，保守出口",
	"internal/agent/session_events.go:repairSessionEventLogTail":                           "tl2296 波1（go/path-injection 151 条）：(sessionPath) DotDot barrier，保守出口",
	"internal/agent/session_events.go:writeSessionEventIndexContext":                       "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/session_info_tools.go:sessionFilePaths":                                "tl2296 波1（go/path-injection 151 条）：(sessionPath, workspace) DotDot barrier，保守出口",
	"internal/agent/session_info_tools.go:sessionInfo":                                     "tl2296 波1（go/path-injection 151 条）：(id.SessionPath) DotDot barrier，保守出口",
	"internal/agent/session_lease.go:ClearStaleSessionLeaseInfo":                           "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/session_lease.go:SweepOrphanInProcessSessionLease":                     "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/session_lease_terminal.go:ForceReleaseInProcessSessionLease":           "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/session_listing_helpers.go:sessionArtifactsHaveContent":                "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/session_load.go:loadCheckpointTailWindowContext":                       "tl2296 波1（go/path-injection 151 条）：(sessionPath) DotDot barrier，保守出口",
	"internal/agent/session_lock_unix.go:tryLockSessionFile":                               "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/session_meta_reconcile.go:ReconcileBranchMetaIdentity":                 "tl2296 波1（go/path-injection 151 条）：(sessionPath) DotDot barrier，保守出口",
	"internal/agent/session_persistence_context.go:atomicWriteFileContext":                 "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/session_persistence_context.go:writeSessionMessagesContext":            "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/session_removal.go:Release":                                            "tl2296 波1（go/path-injection 151 条）：(g.path) DotDot barrier，保守出口",
	"internal/agent/session_removal.go:RemoveSidecarsAndRelease":                           "tl2296 波1（go/path-injection 151 条）：(g.path) DotDot barrier，保守出口",
	"internal/agent/session_replay_budget.go:SessionReplayBudgetFor":                       "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/session_rewrite_attribution_tl1652.go:appendRewriteAttributionRecords": "tl2296 波1（go/path-injection 151 条）：(logPath) DotDot barrier，保守出口",
	"internal/agent/session_scan.go:scanSessionJSONL":                                      "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/session_selfheal.go:ListSessionRepairRecordsFor":                       "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/session_selfheal.go:backupSessionFiles":                                "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/session_selfheal.go:copyFile":                                          "tl2296 波1（go/path-injection 151 条）：(src, dst) DotDot barrier，保守出口",
	"internal/agent/session_selfheal.go:writeRepairLogRecord":                              "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/session_subscribe.go:consumeStatusStream":                              "tl2296 波1（go/path-injection 151 条）：(path) DotDot barrier，保守出口",
	"internal/agent/subagent_store.go:CleanupStaleRunning":                                 "tl2296 波1（go/path-injection 151 条）：(s.dir) DotDot barrier，保守出口",
	"internal/agent/subagent_store.go:ListSubagentsByParent":                               "tl2296 波1（go/path-injection 151 条）：(sessionDir) DotDot barrier，保守出口",
	"internal/agent/subagent_store.go:removeSubagentArtifactFiles":                         "tl2296 波1（go/path-injection 151 条）：(artifact.SessionPath, artifact.MetaPath) DotDot barrier，保守出口",
	"internal/agent/subagent_store.go:saveMeta":                                            "tl2296 波1（go/path-injection 151 条）：(s.dir) DotDot barrier，保守出口",
	"internal/agent/subagent_store.go:staleRunningRecoverable":                             "tl2296 波1（go/path-injection 151 条）：(s.dir) DotDot barrier，保守出口",
}

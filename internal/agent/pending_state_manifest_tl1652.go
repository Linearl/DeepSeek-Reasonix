package agent

// tl1652：pending/drain/deferred 型内存状态登记清单（manifest）+ 门禁。
//
// 本文件是「全仓 pending 型状态清单」的可执行形态：测试
// TestPendingStateManifestCoversRepository（pending_state_manifest_tl1652_test.go）
// 用同一套 AST 扫描规则枚举仓库全部非测试 Go 结构体字段中匹配命名族
// （pending/drain/deferred/flush/dirty/buffered/queued/queue/awaiting/staged/
// unsaved/unflushed/unpersisted）的字段，与这里的登记表做双向差集断言：
//
//   - 代码里出现清单外的 pending 型字段 = 新增未登记 = 门禁红；
//   - 清单里登记的字段在代码中消失 = 清单过期 = 门禁红（催促清理）。
//
// 处置分档：
//
//	dispDurableAtWrite     完成即落盘（归因/审计类零丢失，tl1652 修复的语义）
//	dispShutdownFlush      关机 flush 兜底（关机链有显式 flush 点，见清单核对）
//	dispExplicitDrop       显式放弃（在途交互/UI 瞬态/传输缓冲/自愈可重建；崩溃面
//	                       同样适用——丢的是可再生或交互语义上应当丢弃的东西）
//	dispPersistedElsewhere 字段本身不是内存待落盘态（DB 行/盘上文件投影/配置/锁/
//	                       方法值/文案），登记仅为杜绝误报
//
// 扫描排除域：desktop/third_party（vendored 第三方）与 cmd/e2ebench（基准工具，
// 非产品面）。门禁只对产品代码红。清单基线：20261117 全仓扫描 283 命中。
// 20261124（tl1652b）：主线组合态首跑暴露 23 项行号漂移（agent 包等非 desktop
// 范围自基线后代码位移，登记从未跟进）；逐项复核现行 file:line 的字段与语义
// 未变，仅刷新行号，disposition 全部维持原判。
// 20261203（包136）：七支滚合后主线全量首跑暴露 25 项行号漂移（tl1933/tl1954 各删
// 千余行、tl1950/tl1956 加字段致 agent.go/config.go/controller.go/i18n.go/tabs.go
// 整体位移；其中 5 项为包135 基线预存、21 项为本包引入）。脚本按 Struct.field 在
// 当前树逐条重定位，字段与语义全部未变，仅刷新行号，disposition 全部维持原判。
// 20261203（包137）：tl1977 往 save.go 顶部加 import（iostate）致 projectionPending
// 行号 45→46 漂移 1 项；按 Struct.field 重定位，语义未变仅刷新行号，disposition 维持原判。
// 20261203（包137 tl1979）：tabs.go 多处插行（Trace 字段/sink.Emit/emitRuntimeEvent/
// telemetrySnapshot 独立打点行）致 3 项行号漂移（1535→1539 / 1887→1897 / 7625→7635），
// 按 Struct.field 重定位，语义未变仅刷新行号，disposition 维持原判；另登记
// turnTraceRecord.FlushCount（telemetry turnTrace 快照的 JSON 投影字段，
// dispPersistedElsewhere——与 sessionRecoveryFailedEvent.RecoveryPending 同款判例）。
// 20261204（包139 随件）：tl2016 tabs.go 改行（F3 restart 交付链）致 6 项行号漂移
// 20261204（包139 tl2010）：s2a tabcore 遥测族下沉（tabs.go 上移 ~178 行）+s3 appstate 嵌入组 8 类下沉（app.go 上移 ~83 行/字段首字母导出）+s1 procutil import 行——18 处行号重钉+1 处迁移（topicActivationTicketState.pendingActivationTabID→appstate.TopicActivationTicketState.PendingActivationTabID）。
// （1539→1538 / 1897→1896 / 190→189 / 196→195 / 50→49 / 7635→7643），按 Struct.field
// 重定位，语义未变仅刷新行号，disposition 维持原判。
// 20261203（包137 tl1986）：往 boot.go 顶部加 import（iostate）致 CleanupPendingReconciler
// 行号 204→205 漂移 1 项；按 Struct.field 重定位，语义未变仅刷新行号，disposition 维持原判。
// 20261204（包138 tl1992）：tl1957 的 Agent.rangesVetoConsultPending 换代为
// rangesVetoCooldownLeft/rangesVetoRejections/rangesInternalTurn——三个新字段名
// 都不含 pending 命名族子串（cooldown/rejection/turn），扫描器不再命中，登记随
// 旧字段一并移除（rangesInternalTurn 语义=折叠事务内的 defer 复位标志，零跨步存活）。
// 同批 settings_app.go:845→847 / agent.go:713→710 / agent.go:801→798 /
// agent.go:1795→1792 / agent.go:1999→1996 / config.go:2665→2658 六项行号漂移
// 重钉（结构位移，字段语义全未变）。
// 20261204（包139 tl2004）：tabs.go buildTabControllerWithContextCore 的 opts 构建点
// 插入 OnSessionRelease 注入行（session_release 工具宿主前置）致其后整体 +1，
// tabs.go:7635→7636 一项行号漂移重钉（Struct.field 重定位，语义未变仅刷行号）。
// 20261204（包139 tl2017 B 腿）：Agent 结构体在 activeTurnCreatedAt 后新增
// parkedFoldsMu/parkedFolds 两字段（fold 安装回合间隙延迟的 parked 队列），
// agent.go:1792→1800 / agent.go:1996→2004 两项行号漂移重钉（结构位移，
// Options 两字段语义全未变）。
// 20261204（包139 tl2001）：config.go Agent 区 tl2001 两字段插入（2377 后）+
// settings_app.go SettingsView tl2001 两字段插入致下游整体位移，
// settings_app.go:850→854 / config.go:2676→2688 两项重钉（结构位移，
// 字段语义全未变，disposition 维持原判）。
const (
	dispDurableAtWrite     = "durable-at-write"
	dispShutdownFlush      = "shutdown-flush"
	dispExplicitDrop       = "explicit-drop"
	dispPersistedElsewhere = "persisted-elsewhere"
)

// pendingStateEntry 登记 pending 型状态的一项处置决定。
type pendingStateEntry struct {
	// Location is the repository-relative file of the field (same form the
	// scanner emits, Windows separators).
	Location string
	// Symbol is "类型.字段名".
	Symbol string
	// Disposition is one of the disp constants above.
	Disposition string
	// Note is the one-line rationale: what is lost and why this disposition.
	Note string
}

// pendingStateManifest is the tl1652 registry. Generated from the 20261117
// repository sweep; the manifest test keeps it in lockstep with the code.
var pendingStateManifest = []pendingStateEntry{
	{"internal\\agent\\session.go:114", "Session.pendingAttribution", dispDurableAtWrite, "tl1652 新增：归因侧车待写缓冲，产生即 flush"},
	{"internal\\agent\\session.go:105", "Session.pendingContentReasons", dispDurableAtWrite, "tl1652 修复：队列同时进 .rewritelog.jsonl（flushRewriteAttribution，产生即写）"},
	{"desktop\\app.go:380", "App.tabsSaveQueue", dispShutdownFlush, "flushQueuedTabsSave 在 shutdownBody"},
	{"desktop\\tabs_save_queue.go:61", "tabsSaveQueue.sinceFlush", dispShutdownFlush, "tabsSaveQueue flush 由 shutdownBody flushQueuedTabsSave 兜底"},
	{"desktop\\tabs_save_queue.go:62", "tabsSaveQueue.drained", dispShutdownFlush, "同上"},
	{"desktop\\tabs_save_queue.go:68", "tabsSaveQueue.flushGate", dispShutdownFlush, "同上"},
	{"desktop\\tabs_save_queue.go:69", "tabsSaveQueue.flushProbe", dispShutdownFlush, "同上"},
	{"internal\\agent\\session.go:52", "Session.normalizedDirty", dispShutdownFlush, "借道会话保存链：修复已进 Messages，autosave/SnapshotForShutdown 全量重写落盘"},
	{"internal\\control\\controller.go:139", "Controller.pendingRecoveryPromotions", dispShutdownFlush, "恢复提升待办走持久化提升链（RecoveryPromotion 持久化通路）"},
	{"internal\\control\\controller.go:446", "Controller.pendingCards", dispShutdownFlush, "pendingCardState 自持持久队列（own durable queue），重启可读回"},
	{"internal\\control\\pending_cards.go:35", "pendingCardState.queue", dispShutdownFlush, "durable queue 本体（磁盘承载），内存仅缓冲"},
	{"internal\\historycatalog\\catalog.go:36", "Catalog.queue", dispShutdownFlush, "FlushSharedCatalog+CloseSharedCatalog 在 shutdown 链"},
	{"internal\\historycatalog\\catalog.go:38", "Catalog.flushCh", dispShutdownFlush, "同上 flush 通道"},
	{"internal\\historycatalog\\catalog.go:42", "Catalog.dirtyRoots", dispShutdownFlush, "同上脏标记，Close flush 收敛；派生可重建"},
	{"internal\\recovery\\gate.go:87", "Gate.persistPending", dispShutdownFlush, "异步快照在途计数；persist 链 + persistCond 管理收敛"},
	{"internal\\session\\persistence_binding.go:60", "PersistenceBinding.queue", dispShutdownFlush, "事件日志写入缓冲；Close 实测 flush（needsFlush 后接 Flush）"},
	{"internal\\session\\persistence_binding.go:63", "PersistenceBinding.draining", dispShutdownFlush, "drain 在途标志；Close flush 链管理"},
	{"internal\\session\\store.go:187", "uncertainWrite.stagedPath", dispShutdownFlush, "uncertain append 已 staged 落盘；Close/Flush reconcileUncertain 收敛"},
	{"internal\\session\\store.go:188", "uncertainWrite.stagedBytes", dispShutdownFlush, "同上"},
	{"internal\\sessioncatalog\\catalog.go:33", "Catalog.writeQueued", dispShutdownFlush, "writerLoop stop 时 drain 全部 pending 后 flush；Close 等 workers 完成再关库"},
	{"internal\\sessioncatalog\\catalog.go:47", "Catalog.repairQueued", dispShutdownFlush, "同上 worker 队列"},
	{"internal\\sessioncatalog\\catalog.go:49", "Catalog.reconcileQueued", dispShutdownFlush, "同上"},
	{"internal\\sessioncatalog\\catalog.go:51", "Catalog.reconcileDirty", dispShutdownFlush, "同上 reconcile 脏标记"},
	{"internal\\sessioncatalog\\catalog.go:56", "Catalog.pathQueued", dispShutdownFlush, "同上路径请求队列"},
	{"internal\\sessioncatalog\\catalog.go:86", "sessionPathRequest.queueKey", dispShutdownFlush, "同上"},
	{"internal\\stats\\recorder.go:34", "dispatchItem.flush", dispShutdownFlush, "stats 批量写缓冲；shutdownBody stats.Flush 兜底（desktop/shutdown.go）"},
	{"internal\\stats\\recorder.go:42", "recordDispatcher.queue", dispShutdownFlush, "同上"},
	{"internal\\taskcatalog\\catalog.go:94", "Catalog.queue", dispShutdownFlush, "ShutdownShared 在 shutdown 链"},
	{"internal\\taskcatalog\\catalog.go:95", "Catalog.dirtyWake", dispShutdownFlush, "同上"},
	{"internal\\taskcatalog\\catalog.go:96", "Catalog.dirtyProjects", dispShutdownFlush, "同上"},
	{"internal\\taskcatalog\\catalog.go:86", "request.flush", dispShutdownFlush, "ShutdownShared 在 shutdown 链（flushDesktopDerivedCatalogs）"},
	{"internal\\taskcatalog\\shared.go:15", "sharedManager.pending", dispShutdownFlush, "同上"},
	{"internal\\usagecatalog\\catalog.go:83", "Catalog.queue", dispShutdownFlush, "CloseUsageCatalogs 在 shutdown 链"},
	{"internal\\usagecatalog\\catalog.go:84", "Catalog.dirtyFiles", dispShutdownFlush, "同上"},
	{"internal\\usagecatalog\\catalog.go:85", "Catalog.dirtyDirs", dispShutdownFlush, "同上"},
	{"internal\\usagecatalog\\catalog.go:86", "Catalog.dirtyWake", dispShutdownFlush, "同上"},
	{"internal\\usagecatalog\\catalog.go:98", "receiptEntry.flush", dispShutdownFlush, "同上"},
	{"desktop\\app.go:43", "App.autonomousPending", dispExplicitDrop, "autonomous 在途意图；重启由盘上状态重判"},
	{"desktop\\app.go:66", "App.pendingCrashReports", dispExplicitDrop, "崩溃报告本体为盘上文件，启动重扫（pendingCrashPaths）；内存仅 UI 快照"},
	{"desktop\\app.go:67", "App.pendingCrashSnapshotTaken", dispExplicitDrop, "同上 UI 快照标志"},
	{"desktop\\app.go:311", "App.deferredRebuild", dispExplicitDrop, "UI rebuild 重试态；重启重新调度"},
	{"desktop\\internal\\desktop\\appstate\\appstate.go:35", "TopicActivationTicketState.PendingActivationTabID", dispExplicitDrop, "激活在途瞬态"},
	{"desktop\\autopilot_resume.go:119", "autopilotResumeState.pending", dispExplicitDrop, "episode 在途 bookkeeping；重启重判"},
	{"desktop\\internal\\desktop\\botapp\\bot_bridge.go:60", "BridgeHub.pending", dispExplicitDrop, "桥瞬态"},
	{"desktop\\internal\\desktop\\botapp\\bot_bridge.go:68", "BridgeHub.watchPersistDirty", dispExplicitDrop, "桥脏信号"},
	{"desktop\\internal\\desktop\\botapp\\bot_bridge.go:82", "BridgeHub.queue", dispExplicitDrop, "桥瞬态"},
	{"desktop\\internal\\desktop\\botapp\\bot_event_sink.go:43", "BotEventForwarder.queue", dispExplicitDrop, "事件转发瞬态"},
	{"desktop\\cmd\\transcript-native-smoke\\host_windows.go:109", "transcriptWheelState.probePending", dispExplicitDrop, "冒烟工具瞬态"},
	{"desktop\\deferred_rebuild.go:39", "deferredRebuildState.pending", dispExplicitDrop, "UI rebuild 重试态"},
	{"desktop\\linux_renderer_recovery.go:46", "linuxWebKitRecoveryCoordinator.pendingTimer", dispExplicitDrop, "渲染恢复瞬态"},
	{"desktop\\linux_renderer_recovery.go:47", "linuxWebKitRecoveryCoordinator.pendingEvent", dispExplicitDrop, "渲染恢复瞬态"},
	{"desktop\\linux_renderer_recovery.go:48", "linuxWebKitRecoveryCoordinator.pendingTelemetry", dispExplicitDrop, "渲染恢复瞬态"},
	{"desktop\\remote_model_ownership.go:14", "credentialProxyOwnership.pending", dispExplicitDrop, "所有权在途"},
	{"desktop\\remote_projects.go:99", "remoteTab.pendingSelection", dispExplicitDrop, "远程 tab 选区瞬态"},
	{"desktop\\remote_projects.go:150", "remoteTabOpenSelection.pending", dispExplicitDrop, "选区在途"},
	{"desktop\\remote_projects.go:86", "remoteTab.pendingEvents", dispExplicitDrop, "远程 tab 事件瞬态"},
	{"desktop\\internal\\desktop\\appstate\\appstate_types.go:83", "RemoteRuntimeSync.Pending", dispExplicitDrop, "同步瞬态"},
	{"desktop\\remote_tab_pending_selection.go:18", "remoteTabPendingOpenSelection.deferred", dispExplicitDrop, "选区在途"},
	{"desktop\\remote_tab_resume_route.go:13", "remoteTabProvisionalResume.previousPending", dispExplicitDrop, "选区在途"},
	{"desktop\\internal\\desktop\\appstate\\appstate_types.go:88", "DesktopCatalogReconcileJob.Dirty", dispExplicitDrop, "reconcile 脏信号；派生可重建"},
	{"desktop\\session_catalog_availability.go:14", "catalogWorkspaceAvailability.pending", dispExplicitDrop, "可用性检查在途"},
	// tl2009 合并随件：heartbeat 域出根新登记（B 支原行随本合并树实测行号）。
	{"desktop\\internal\\desktop\\heartbeat\\engine.go:1002", "HeartbeatEngine.PendingTopics", dispExplicitDrop, "调度循环瞬态；重启重新调度"},
	{"desktop\\session_takeover.go:46", "takeoverMirror.queue", dispExplicitDrop, "takeover 转发瞬态"},
	{"desktop\\session_takeover.go:47", "takeoverMirror.pendingReturn", dispExplicitDrop, "takeover 归还在途"},
	{"desktop\\internal\\desktop\\tabcore\\types.go:623", "TabEventSink.PendingRuntimeEvents", dispExplicitDrop, "事件转发瞬态"},
	{"desktop\\internal\\desktop\\tabcore\\types.go:633", "TabEventSink.HookFlushDisplay", dispExplicitDrop, "tl2010e：Emit 域兄弟步骤钩子回调（函数值非数据），无待落盘态"},
	{"desktop\\internal\\desktop\\tabcore\\types.go:870", "AsyncRuntimeEmitter.queue", dispExplicitDrop, "事件转发瞬态"},
	{"desktop\\internal\\desktop\\tabcore\\types.go:201", "WorkspaceTab.DecisionPatternsPending", dispExplicitDrop, "懒加载待办；重启重建"},
	{"desktop\\internal\\desktop\\tabcore\\types.go:207", "WorkspaceTab.PendingLegacyPinnedFiles", dispExplicitDrop, "懒加载待办；重启重建"},
	{"desktop\\internal\\desktop\\tabcore\\types.go:61", "TabDisplayState.PendingWrites", dispExplicitDrop, "显示索引待写；display-index 派生可重建，save 链亦补写"},
	{"desktop\\workspace_watch.go:42", "workspaceWatchRoot.pending", dispExplicitDrop, "watch 瞬态"},
	{"internal\\acp\\server.go:60", "Conn.pending", dispExplicitDrop, "NDJSON 传输在途；连接随进程终止"},
	{"internal\\acp\\service.go:294", "acpSession.pendingConfig", dispExplicitDrop, "reload 在途"},
	{"internal\\acp\\service.go:298", "acpSession.pendingReload", dispExplicitDrop, "reload 在途"},
	{"internal\\agent\\agent.go:537", "Agent.turnTimedOutPendingContinue", dispExplicitDrop, "回合内标志；回合随进程终止，重启后无可恢复对象"},
	{"internal\\agent\\agent.go:721", "Agent.steerQueue", dispExplicitDrop, "回合内 steer 在途队列；中断语义即丢弃，用户重发"},
	{"internal\\agent\\agent.go:809", "Agent.pending", dispExplicitDrop, "下一回合武装意图；进程终止后用户重发即可"},
	{"internal\\agent\\execute_batch.go:109", "toolOutcome.pendingReceiptCitation", dispExplicitDrop, "tl1762 新增：执行期算好的 citation 后缀，批收尾器终局落笔；中断即随 toolOutcome 废弃，重发即再生"},
	{"internal\\agent\\incomplete_read.go:84", "incompleteRead.pendingObserved", dispExplicitDrop, "工具执行在途阶段；中断即废弃，重启后重读"},
	{"internal\\agent\\incomplete_read.go:91", "incompleteRead.pendingReceipt", dispExplicitDrop, "工具执行在途回执；中断即废弃"},
	{"internal\\agent\\mailbox_tool.go:194", "drainInboxAliasTool.drainRegistered", dispExplicitDrop, "一次性注册标志，无数据"},
	{"internal\\agent\\mailbox_tool.go:43", "mailboxTool.drainRegistered", dispExplicitDrop, "一次性注册标志，无数据"},
	{"internal\\agent\\pinned_context_revision.go:85", "pinnedContextRuntime.staged", dispExplicitDrop, "回合内 staged 状态；消息 Add 后进转录持久，staged 本体瞬态"},
	{"internal\\agent\\save.go:46", "sessionPersistState.projectionPending", dispExplicitDrop, "保存路径内短暂标志，无独立数据"},
	{"internal\\agent\\services.go:136", "agentServices.memQueue", dispExplicitDrop, "turn-tail 提示队列；记忆本体已先落盘（AppendDoc/WriteDoc），提示语可再生"},
	{"internal\\agent\\session_head.go:17", "sessionHeadState.pending", dispExplicitDrop, "schema-2 头追踪 pending entries；schema-2 状态由事件日志可重建（session_eventlog_replay）"},
	{"internal\\agent\\sessionstate.go:68", "sessionRuntime.rebuildPending", dispExplicitDrop, "自愈重建 dedup 标志；重启由盘上投影状态自然重新武装"},
	{"internal\\agent\\sessionstate.go:72", "sessionRuntime.dietPending", dispExplicitDrop, "overflow diet dedup 标志；同上自愈语义"},
	{"internal\\agent\\context_manager.go:119", "compactionProgress.overflowDietDeferredAt", dispExplicitDrop, "tl1644：压缩进度内的 defer 时间戳，进度态重启重建；757 行重置"},
	{"internal\\agent\\subagent_progress.go:129", "progressSlot.dirty", dispExplicitDrop, "未发送进度预览（UI 瞬态）"},
	{"internal\\agent\\subagent_progress.go:140", "progressStatusSlot.dirty", dispExplicitDrop, "未发送 phase 预览（UI 瞬态）"},
	{"internal\\agent\\subagent_progress.go:183", "subagentProgressMerger.truncatedPending", dispExplicitDrop, "进度节流瞬态"},
	{"internal\\bot\\gateway.go:189", "BotGateway.pendingReactionCleanups", dispExplicitDrop, "reaction 清理在途；平台侧可重触发"},
	{"internal\\bot\\gateway.go:232", "sessionState.pendingAsks", dispExplicitDrop, "bot 平台在途问询；用户在聊天重发"},
	{"internal\\bot\\gateway.go:233", "sessionState.pendingApprovals", dispExplicitDrop, "bot 平台在途审批；同上"},
	{"internal\\bot\\session.go:177", "SessionManager.pending", dispExplicitDrop, "bot 会话排队；请求在途用户重发"},
	{"internal\\cli\\chat_tui.go:151", "chatTUI.queueEditCursor", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go:155", "chatTUI.queueEditDraft", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go:158", "chatTUI.queueConfirmDelete", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go:171", "chatTUI.pending", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go:172", "chatTUI.pendingCommit", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go:196", "chatTUI.answerFlushed", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go:230", "chatTUI.transcriptDirty", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go:261", "chatTUI.mouseReenablePending", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go:288", "chatTUI.clipboardImagePending", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go:304", "chatTUI.pendingRestore", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go:305", "chatTUI.pendingPastes", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go:307", "chatTUI.bubblePending", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go:313", "chatTUI.pendingApproval", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go:332", "chatTUI.pendingTakeoverPath", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go:400", "chatTUI.pendingReload", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go:436", "chatTUI.modelSwitchPending", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go:440", "chatTUI.pendingModelSwitch", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui_paste.go:384", "clipboardTextPasteMsg.pending", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\rewind.go:26", "rewindPicker.pendingPlan", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\session_takeover_cli.go:282", "cliTakeoverManager.queue", dispExplicitDrop, "takeover 瞬态"},
	{"internal\\cli\\session_takeover_cli.go:283", "cliTakeoverManager.pending", dispExplicitDrop, "takeover 瞬态"},
	{"internal\\cli\\session_takeover_cli.go:286", "cliTakeoverManager.retirePending", dispExplicitDrop, "takeover 瞬态"},
	{"internal\\cli\\setup_manager.go:24", "providerSetupSession.pendingCredentials", dispExplicitDrop, "设置向导在途输入；用户重填"},
	{"internal\\config\\config.go:111", "Config.stagedModelCredentials", dispExplicitDrop, "内存 staged 待确认；未确认凭据不落盘（安全语义），用户重输"},
	{"internal\\control\\controller.go:481", "Controller.interruptDeferred", dispExplicitDrop, "回合内中断标志"},
	{"internal\\control\\controller.go:595", "pendingApproval.autoDrain", dispExplicitDrop, "在途审批；用户重试"},
	{"internal\\control\\controller.go:608", "pendingAsk.queued", dispExplicitDrop, "在途 ask 批次；用户重试"},
	{"internal\\control\\inbox.go:115", "inboxState.stallRequeue", dispExplicitDrop, "inbox 派发在途；disk store 为事实源，重启重派"},
	{"internal\\control\\inbox.go:116", "inboxState.stallRequeueGen", dispExplicitDrop, "同上世代计数"},
	{"internal\\control\\inbox.go:141", "inboxState.dispatchPending", dispExplicitDrop, "同上派发在途标志"},
	{"internal\\control\\mcp_interaction.go:18", "pendingMCPInteraction.queued", dispExplicitDrop, "MCP elicitation 在途；服务器可重发"},
	{"internal\\control\\mcp_interaction.go:24", "mcpInteractionState.pending", dispExplicitDrop, "同上"},
	{"internal\\control\\memory.go:38", "memoryManager.pending", dispExplicitDrop, "note 本体已先落盘；队列仅为下回合提示注入"},
	{"internal\\control\\prompt_identity.go:15", "PendingPromptOwner.pending", dispExplicitDrop, "prompt 身份在途；无独立审计价值"},
	{"internal\\control\\recovery_fork_trace.go:102", "forkTrace.rewritePending", dispExplicitDrop, "诊断 trace 标志"},
	{"internal\\control\\runtime_state.go:27", "controllerRuntimeState.pending", dispExplicitDrop, "运行时切换在途"},
	{"internal\\control\\runtime_state.go:28", "controllerRuntimeState.draining", dispExplicitDrop, "运行时 drain 在途"},
	{"internal\\event\\coalesce.go:49", "coalescer.pending", dispExplicitDrop, "事件合帧瞬态；事件流本身由会话事件日志承载"},
	{"internal\\event\\coalesce.go:52", "coalescer.queue", dispExplicitDrop, "同上"},
	{"internal\\event\\coalesce.go:53", "coalescer.draining", dispExplicitDrop, "同上"},
	{"internal\\extension\\host_stream.go:19", "HostStreamRegistry.drainHooked", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\metrics.go:12", "LifecycleMetrics.Drains", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\metrics.go:22", "LifecycleMetrics.DrainNanos", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\metrics.go:23", "LifecycleMetrics.DrainCount", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\metrics.go:36", "LifecycleMetricsSnapshot.Drains", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\metrics.go:45", "LifecycleMetricsSnapshot.DrainAvgNanos", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\providerext\\stream.go:29", "extensionStream.pending", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\providerext\\stream.go:40", "extensionStream.unregisterDrainCancel", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\proxy.go:23", "StableProxy.draining", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\publish.go:16", "PublishGate.draining", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\publish.go:17", "PublishGate.drainTTL", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\publish.go:20", "PublishGate.drainCancels", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\publish.go:21", "PublishGate.drainCancelID", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\publish.go:25", "PublishGate.drainWatching", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\rpcwire\\conn.go:100", "Conn.pending", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\rpcwire\\conn.go:111", "Conn.notifyQueue", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\rpcwire\\conn.go:57", "Options.MaxQueuedNotifications", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\runtimeplan.go:42", "RuntimePlan.DrainOrder", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\imageinput\\service.go:21", "Service.queue", dispExplicitDrop, "图像任务在途；重试由调用方发起"},
	{"internal\\jobs\\runtime_state.go:25", "runtimeSubscription.pending", dispExplicitDrop, "订阅在途"},
	{"internal\\jobs\\runtime_state.go:26", "runtimeSubscription.draining", dispExplicitDrop, "订阅在途"},
	{"internal\\lsp\\jsonrpc.go:53", "conn.pending", dispExplicitDrop, "LSP 传输在途"},
	{"internal\\plugin\\plugin.go:197", "Host.deferredCancels", dispExplicitDrop, "关闭联动 bookkeeping"},
	{"internal\\plugin\\plugin.go:198", "Host.deferredGenerations", dispExplicitDrop, "同上"},
	{"internal\\plugin\\plugin.go:199", "Host.deferredWG", dispExplicitDrop, "同上"},
	{"internal\\provider\\anthropic\\message_input.go:12", "messageAssembler.pendingImages", dispExplicitDrop, "单次请求组装在途；请求失败即废弃"},
	{"internal\\recovery\\gate.go:62", "Gate.pending", dispExplicitDrop, "在途审批提案；用户重试"},
	{"internal\\recovery\\gate.go:67", "Gate.awaiting", dispExplicitDrop, "在途人审等待；同上"},
	{"internal\\serve\\multisession.go:26", "sessionTagSink.pendingRuntimeState", dispExplicitDrop, "事件转发瞬态"},
	{"internal\\serve\\multisession.go:32", "sessionTagSink.pending", dispExplicitDrop, "事件转发瞬态"},
	{"internal\\session\\rebuild_slots.go:32", "rebuildSlots.queues", dispExplicitDrop, "重建槽位在途；derived 可重建"},
	{"internal\\sessioncatalog\\repair.go:80", "repairBatchStatements.deferred", dispExplicitDrop, "repair 批内事务瞬态；失败重跑 repair 重建"},
	{"internal\\shellrun\\runner.go:351", "progressWriter.pending", dispExplicitDrop, "进程输出进度瞬态"},
	{"internal\\zcodebridge\\rpc.go:82", "conn.pending", dispExplicitDrop, "LSP 传输在途"},
	{"sdk\\go\\wire.go:127", "conn.pending", dispExplicitDrop, "LSP 传输在途"},
	{"sdk\\go\\wire.go:144", "conn.notifyQueue", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"desktop\\internal\\desktop\\tabcore\\types.go:2170", "HistoryMessage.Pending", dispPersistedElsewhere, "前端投影"},
	{"desktop\\app_lease.go:19", "activeRuntimeWork.pendingPrompt", dispPersistedElsewhere, "投影"},
	{"desktop\\autonomous_update_resume.go:109", "autonomousUpdateResumeEntry.StagedAt", dispPersistedElsewhere, "投影"},
	{"desktop\\background_runtime.go:18", "ActiveWorkView.PendingPrompt", dispPersistedElsewhere, "前端投影"},
	{"desktop\\background_runtime.go:38", "BackgroundRuntimeView.PendingPrompt", dispPersistedElsewhere, "前端投影"},
	{"desktop\\internal\\desktop\\botapp\\bot_event_sink.go:42", "BotEventForwarder.queueMu", dispPersistedElsewhere, "锁对象"},
	{"desktop\\delivery_worktree.go:118", "MergeWorktreeBackRequest.AutoCommitDirty", dispPersistedElsewhere, "请求字段"},
	{"desktop\\delivery_worktree.go:33", "IsolatedWorktreeOpenResult.SourceDirty", dispPersistedElsewhere, "结果投影"},
	{"desktop\\fork_tab.go:32", "ForkWorktreeResultView.SourceDirty", dispPersistedElsewhere, "结果投影"},
	{"desktop\\history_catalog.go:73", "HistoryIndexChangedV1.Pending", dispPersistedElsewhere, "wire 事件字段"},
	{"desktop\\remote_projects.go:110", "remoteTabRuntimeState.pendingPrompt", dispPersistedElsewhere, "投影"},
	{"desktop\\remote_tab_snapshot.go:218", "remoteTabStatusPayload.PendingPrompt", dispPersistedElsewhere, "投影"},
	{"desktop\\remote_tab_snapshot.go:34", "RemoteTabSnapshot.PendingEvents", dispPersistedElsewhere, "快照投影"},
	{"desktop\\restart_update.go:293", "restartWindowReport.unstaged", dispPersistedElsewhere, "报告字段"},
	{"desktop\\session_catalog.go:114", "ProjectTopicPage.PendingDirectories", dispPersistedElsewhere, "投影"},
	{"desktop\\session_catalog.go:67", "SessionCatalogStatus.RepairPending", dispPersistedElsewhere, "投影"},
	{"desktop\\session_catalog.go:69", "SessionCatalogStatus.RepairDeferred", dispPersistedElsewhere, "投影"},
	{"desktop\\session_collab.go:1075", "collabDelivery.enqueue", dispPersistedElsewhere, "注入 seam 字段（方法值）"},
	{"desktop\\session_collab_idle_turn.go:142", "idleTurnTargetView.queuedID", dispPersistedElsewhere, "视图投影"},
	{"desktop\\session_collab_idle_turn.go:151", "idleTurnTargetView.queuedCollabMsgID", dispPersistedElsewhere, "视图投影"},
	{"desktop\\session_collab_idle_turn.go:152", "idleTurnTargetView.queuedCollabMailTo", dispPersistedElsewhere, "视图投影"},
	{"desktop\\session_collab_idle_turn.go:153", "idleTurnTargetView.queuedSource", dispPersistedElsewhere, "视图投影"},
	{"desktop\\settings_app.go:261", "BotPairingView.MaxPendingPerPlatform", dispPersistedElsewhere, "配置投影"},
	{"desktop\\settings_app.go:333", "BotSettingsView.QueueMode", dispPersistedElsewhere, "配置投影"},
	{"desktop\\settings_app.go:334", "BotSettingsView.QueueCap", dispPersistedElsewhere, "配置投影"},
	{"desktop\\settings_app.go:335", "BotSettingsView.QueueDrop", dispPersistedElsewhere, "配置投影"},
	{"desktop\\settings_app.go:440", "SettingsView.SessionStorageRestartPending", dispPersistedElsewhere, "投影"},
	{"desktop\\settings_app.go:847", "DesktopStartupSettingsView.SessionStorageRestartPending", dispPersistedElsewhere, "投影"},
	{"desktop\\subagents_app.go:63", "SubagentArtifactView.PendingMail", dispPersistedElsewhere, "投影"},
	{"desktop\\tasklist_panel.go:59", "TasklistOverview.Pending", dispPersistedElsewhere, "投影"},
	{"desktop\\pre_repair_cleanup.go:483", "PreRepairBatchCleanupView.Staged", dispPersistedElsewhere, "前端视图投影（批清理暂存状态）"},
	{"desktop\\internal\\desktop\\tabcore\\types.go:2410", "TabMeta.PendingPrompt", dispPersistedElsewhere, "投影"},
	// tl2004 合并随件：tabs.go 行号以合并树 manifest 测试实测为准（tl2004 插行
	// 与 tl2016 改行叠加后重定位 7643→7644）。
	{"desktop\\internal\\desktop\\tabcore\\types.go:1567", "SessionRecoveryFailedEvent.RecoveryPending", dispPersistedElsewhere, "事件投影"},
	{"desktop\\internal\\desktop\\tabcore\\types.go:2478", "TurnTraceRecord.FlushCount", dispPersistedElsewhere, "telemetry turnTrace 快照的 JSON 投影字段（tl1979），非内存待落盘态"},
	{"desktop\\internal\\desktop\\theme\\theme_pack.go:230", "ThemeImportResult.PendingID", dispPersistedElsewhere, "结果投影"},
	{"internal\\acp\\protocol.go:567", "SessionReloadExtensionsResult.Queued", dispPersistedElsewhere, "结果投影"},
	{"internal\\agent\\agent.go:1811", "Options.MemoryQueue", dispPersistedElsewhere, "配置注入，非内存待落盘态"},
	{"internal\\agent\\agent.go:2015", "Options.RetryQueueMax", dispPersistedElsewhere, "配置数值，非内存待落盘态"},
	{"internal\\agent\\agent.go:610", "Agent.retryQueueMax", dispPersistedElsewhere, "配置数值，非内存待落盘态"},
	{"internal\\appidentity\\identity_windows.go:124", "persistFileVTable.IsDirty", dispPersistedElsewhere, "COM vtable 方法，非状态字段"},
	{"internal\\boot\\boot.go:205", "Options.CleanupPendingReconciler", dispPersistedElsewhere, "配置"},
	{"internal\\boot\\doctor_runtime.go:18", "RuntimeDoctorReport.DrainingGens", dispPersistedElsewhere, "诊断投影"},
	{"internal\\bot\\desktop.go:19", "DesktopSessionInfo.PendingPrompt", dispPersistedElsewhere, "投影"},
	{"internal\\bot\\desktop.go:24", "DesktopSessionInfo.Pending", dispPersistedElsewhere, "投影"},
	{"internal\\bot\\gateway.go:30", "GatewayConfig.QueueMode", dispPersistedElsewhere, "配置"},
	{"internal\\bot\\gateway.go:31", "GatewayConfig.QueueCap", dispPersistedElsewhere, "配置"},
	{"internal\\bot\\gateway.go:32", "GatewayConfig.QueueDrop", dispPersistedElsewhere, "配置"},
	{"internal\\bot\\gateway.go:35", "GatewayConfig.PairingMaxPending", dispPersistedElsewhere, "配置"},
	{"internal\\bot\\pairing.go:29", "PairingConfig.MaxPendingPerPlatform", dispPersistedElsewhere, "配置"},
	{"internal\\bot\\render.go:42", "renderSink.lastFlush", dispPersistedElsewhere, "时间戳，非状态"},
	{"internal\\bot\\session.go:33", "QueueResult.Queued", dispPersistedElsewhere, "结果投影"},
	{"internal\\bot\\session.go:36", "QueueResult.Pending", dispPersistedElsewhere, "结果投影"},
	{"internal\\bot\\session.go:42", "QueueSnapshot.Pending", dispPersistedElsewhere, "快照投影"},
	{"internal\\capability\\audit.go:80", "ToolExecAudit.QueueMs", dispPersistedElsewhere, "审计记录字段（记录本身已写盘）"},
	{"internal\\cli\\session_machine.go:60", "machineRecovery.Pending", dispPersistedElsewhere, "恢复状态投影"},
	{"internal\\collabchannel\\collabchannel.go:117", "Store.drainMu", dispPersistedElsewhere, "锁对象"},
	{"internal\\collabchannel\\collabchannel.go:336", "CancelResult.CancelledQueued", dispPersistedElsewhere, "结果投影"},
	{"internal\\collabchannel\\collabchannel.go:355", "FanoutStats.Queued", dispPersistedElsewhere, "结果投影"},
	{"internal\\collabchannel\\collabchannel.go:564", "ClearResult.CancelledQueued", dispPersistedElsewhere, "tl1789 登记：清空结果统计投影（停止的在途 fan-out 行数，随行落库），非内存待落盘态"},
	{"internal\\collabinbox\\collabinbox.go:164", "Entry.PendingMe", dispPersistedElsewhere, "DB 行字段"},
	{"internal\\config\\config.go:1009", "BotPairingConfig.MaxPendingPerPlatform", dispPersistedElsewhere, "配置"},
	{"internal\\config\\config.go:2250", "AgentConfig.ExperimentalPendingCards", dispPersistedElsewhere, "配置（实验开关）"},
	{"internal\\config\\config.go:2254", "AgentConfig.PendingCardTTLMinutes", dispPersistedElsewhere, "配置"},
	// tl2002×tl2001 合并随件重钉：config.go 的 compact_model 注释扩写+冷批量
	// 键并入使 RetryQueueMax 由 2676 经 2679 到 2691（纯行号漂移，字段与处置
	// 不变；行号以合并树 manifest 测试实测为准）。
	// tl2024 随件重钉：Session/Controller/Config/SettingsView 七锚随本件字段
	// 插入行号漂移（105/114/857/2702/595/608/655；纯行号漂移，字段与处置零
	// 变化，行号以 manifest 测试实测为准）。
	{"internal\\config\\config.go:2679", "AgentConfig.RetryQueueMax", dispPersistedElsewhere, "配置"},
	{"internal\\servepool\\servelog.go:97", "serveLogFile.queueDepth", dispPersistedElsewhere, "轮转队列深度=构造参数镜像，重启由配置重建"},
	{"internal\\sidecarsweep\\classify.go:199", "classification.deferredReason", dispExplicitDrop, "扫描分类统计，重启重扫重算"},
	{"internal\\sidecarsweep\\scan.go:101", "Totals.Deferred", dispExplicitDrop, "扫描汇总统计，重启重扫重算"},
	{"internal\\sidecarsweep\\scan.go:71", "DirReport.Deferred", dispExplicitDrop, "目录扫描统计，重启重扫重算"},
	{"internal\\config\\config.go:929", "BotConfig.QueueMode", dispPersistedElsewhere, "配置"},
	{"internal\\config\\config.go:930", "BotConfig.QueueCap", dispPersistedElsewhere, "配置"},
	{"internal\\config\\config.go:931", "BotConfig.QueueDrop", dispPersistedElsewhere, "配置"},
	{"internal\\control\\controller.go:655", "RuntimeStatus.PendingPrompt", dispPersistedElsewhere, "前端投影"},
	{"internal\\control\\snapshot_conflict_diagnostic.go:62", "snapshotConflictDiagnostic.RewritePending", dispPersistedElsewhere, "诊断投影字段"},
	{"internal\\control\\stop_review.go:117", "stopReviewFacts.TodosPending", dispPersistedElsewhere, "facts 读取快照"},
	{"internal\\control\\stop_review.go:122", "stopReviewFacts.PlanStepsPending", dispPersistedElsewhere, "facts 读取快照"},
	{"internal\\event\\recovery.go:41", "RecoveryStatus.Queue", dispPersistedElsewhere, "UI 投影"},
	{"internal\\event\\runtime_state.go:22", "RuntimeStateSnapshot.PendingPrompt", dispPersistedElsewhere, "UI 投影"},
	{"internal\\event\\runtime_state.go:33", "RuntimeStateSnapshot.PendingCards", dispPersistedElsewhere, "UI 投影"},
	{"internal\\evidence\\evidence.go:670", "DeliveryCheckpoint.PendingMutation", dispPersistedElsewhere, "persistence-safe checkpoint 字段（明示随 checkpoint 持久）"},
	{"internal\\historycatalog\\types.go:29", "Options.QueueCapacity", dispPersistedElsewhere, "配置"},
	{"internal\\i18n\\i18n.go:119", "Messages.PlannerPlanAwaitingApproval", dispPersistedElsewhere, "文案字段"},
	{"internal\\i18n\\i18n.go:165", "Messages.ChatSubagentPhaseQueued", dispPersistedElsewhere, "文案字段"},
	{"internal\\i18n\\i18n.go:480", "Messages.RuntimeSwitchPending", dispPersistedElsewhere, "文案字段"},
	{"internal\\i18n\\i18n.go:481", "Messages.RuntimeReloadQueued", dispPersistedElsewhere, "文案字段"},
	{"internal\\i18n\\i18n.go:722", "Messages.ReportNoPending", dispPersistedElsewhere, "文案字段"},
	{"internal\\projectiondb\\projectiondb.go:48", "Status.Pending", dispPersistedElsewhere, "DB 行状态"},
	{"internal\\provider\\final_readiness_recovery.go:8", "FinalReadinessRecovery.Pending", dispPersistedElsewhere, "checkpoint 持久化字段（明示 Checkpoint 承载）"},
	{"internal\\provider\\provider.go:269", "ToolSchema.Deferred", dispPersistedElsewhere, "schema 定义字段"},
	{"internal\\provider\\tool_recovery.go:123", "InterruptedTurnRecovery.Pending", dispPersistedElsewhere, "durable 恢复状态（结构注释明示 durable）"},
	{"internal\\recovery\\types.go:126", "TaskState.Pending", dispPersistedElsewhere, "persistable 状态字段（随 checkpoint 落盘）"},
	{"internal\\repair\\diagnose.go:34", "DiagnosticReport.PendingUpdate", dispPersistedElsewhere, "更新事务投影"},
	{"internal\\repair\\update.go:118", "PendingUpdateReconcileResult.Pending", dispPersistedElsewhere, "更新事务投影"},
	{"internal\\repair\\update.go:122", "PendingUpdateReconcileResult.AwaitingHealth", dispPersistedElsewhere, "更新事务投影"},
	{"internal\\serve\\provider_setup.go:26", "providerSetupState.ActivationPending", dispPersistedElsewhere, "状态投影"},
	{"internal\\session\\persistence_binding.go:73", "PersistenceBinding.drainMu", dispPersistedElsewhere, "锁对象"},
	{"internal\\session\\v5import_registry.go:31", "V5WorkspaceState.PendingCreates", dispPersistedElsewhere, "导入注册表字段（随导入落库）"},
	{"internal\\sessioncatalog\\catalog.go:50", "Catalog.reconcileDirtyMu", dispPersistedElsewhere, "锁对象"},
	{"internal\\sessioncatalog\\catalog.go:55", "Catalog.pathQueueMu", dispPersistedElsewhere, "锁对象"},
	{"internal\\sessioncatalog\\types.go:130", "SessionRecord.enqueueSequence", dispPersistedElsewhere, "记录字段（随行落库）"},
	{"internal\\sessioncatalog\\types.go:62", "Status.RepairPending", dispPersistedElsewhere, "DB 行状态"},
	{"internal\\sessioncatalog\\types.go:64", "Status.RepairDeferred", dispPersistedElsewhere, "DB 行状态"},
	{"internal\\sessioncatalog\\types.go:90", "Options.QueueCapacity", dispPersistedElsewhere, "配置"},
	{"internal\\sessioninbox\\metrics.go:30", "MetricsSnapshot.Enqueue", dispPersistedElsewhere, "指标快照投影"},
	{"internal\\sessioninbox\\metrics.go:31", "MetricsSnapshot.EnqueueBytes", dispPersistedElsewhere, "指标快照投影"},
	{"internal\\sessioninbox\\types.go:255", "InboxSnapshot.HeldQueued", dispPersistedElsewhere, "快照投影"},
	{"internal\\taskmonitor\\store.go:35", "IdempotencyRecord.Pending", dispPersistedElsewhere, "DB 记录字段"},
	{"internal\\topicstate\\store.go:57", "State.LegacyPendingRevision", dispPersistedElsewhere, "SQLite store_state 字段，随事务落库"},
	{"internal\\unfiled\\unfiled.go:162", "ClassifyOptions.AllowPendingRecovery", dispPersistedElsewhere, "选项"},
	{"internal\\workflow\\service.go:140", "Service.dirty", dispPersistedElsewhere, "通知信号 chan（686 面板），非持久化状态"},
	{"internal\\worktree\\merge.go:47", "MergeInspection.WorktreeDirty", dispPersistedElsewhere, "git 状态描述字段"},
	{"internal\\worktree\\merge.go:48", "MergeInspection.SourceDirty", dispPersistedElsewhere, "git 状态描述字段"},
	{"internal\\worktree\\merge.go:61", "MergeRequest.AutoCommitDirty", dispPersistedElsewhere, "请求字段"},
	{"internal\\worktree\\worktree.go:145", "Result.SourceDirty", dispPersistedElsewhere, "结果投影"},
	{"internal\\worktree\\worktree.go:35", "Availability.SourceDirty", dispPersistedElsewhere, "git 状态描述字段"},
}

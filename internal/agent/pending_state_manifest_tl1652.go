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
// 20261209（tl2136）：WorkspaceTab.DecisionPatternsPending 登记随旧字段一并
// 移除——决策模式注入改 system prompt 尾部恒注入（消息侧 arm/pending/CAS/
// rearm 状态机整套拆除，固化文件内容每次重组现读，无跨步 pending 态）。
// 20261205（包141 tl2049）锚形态换代：「file:line + Type.field」→「file +
// Type.field」（行号锚退役）。依据：tl2042/tl2044/tl2045 三支交付均撞 7 锚
// 预存红（agent.go 4+config.go 3，行号漂移欠账），复盘 git 史发现本清单自
// tl1652 基线以来几乎每次触碰都是「行号漂移→随件重钉」（20261124/包136/
// 包137/包138/包139/包141 六轮），行号锚把「字段存在性门禁」变成「行号保鲜
// 负担」——任何无关插行都打红门禁，逼出「预存红搁置」文化，这正是欠账的
// 发生机制。行号不是语义（字段存在性+处置决定才是），换代后行号漂移不再红，
// 仅字段新增/删除/改名红，门禁语义不变。登记行内容零变化（285 行仅剥行号，
// 逐字段 disposition 复核维持原判）。同批扫描器补盲区：局部/匿名结构体
// （JSON wire 解码结构形态）此前不在扫描面，实扫出 3 处（remote_tab
// DrainedApprovalIDs/worktree_tools AutoCommitDirty/background_runtime
// PendingPrompt），全部补登记（dispPersistedElsewhere，wire 解码投影，
// 与已登记 wire 投影同判例）。登记总数 285→288。20261206（包141 滚合合成）：并入主线 tabcore 迁移态——9 条旧址（tabs.go/app_history.go/tab_meta.go/turn_trace_app.go）换位 internal/desktop/tabcore/types.go（首字母导出随 tl2010e 下沉）+TabEventSink.HookFlushDisplay 新增 1 条，共 289。
const (
	dispDurableAtWrite     = "durable-at-write"
	dispShutdownFlush      = "shutdown-flush"
	dispExplicitDrop       = "explicit-drop"
	dispPersistedElsewhere = "persisted-elsewhere"
)

// pendingStateEntry 登记 pending 型状态的一项处置决定。
type pendingStateEntry struct {
	// Location is the repository-relative file of the field (same form the
	// scanner emits, Windows separators). Since tl2049 the anchor is the file
	// alone — no line number (symbol-anchor scheme; see the tl2049 header
	// note above).
	Location string
	// Symbol is "类型.字段名"；匿名/函数局部结构体的字段为 "anon.字段名"
	//（tl2049 符号锚形态，同文件同字段名的多个匿名实例合并为一行登记——
	// 门禁逼的是处置决定，不追求定位精度）。
	Symbol string
	// Disposition is one of the disp constants above.
	Disposition string
	// Note is the one-line rationale: what is lost and why this disposition.
	Note string
}

// pendingStateManifest is the tl1652 registry. Generated from the 20261117
// repository sweep; the manifest test keeps it in lockstep with the code.
var pendingStateManifest = []pendingStateEntry{
	{"internal\\agent\\session.go", "Session.pendingAttribution", dispDurableAtWrite, "tl1652 新增：归因侧车待写缓冲，产生即 flush"},
	{"internal\\agent\\session.go", "Session.pendingContentReasons", dispDurableAtWrite, "tl1652 修复：队列同时进 .rewritelog.jsonl（flushRewriteAttribution，产生即写）"},
	{"desktop\\app.go", "App.tabsSaveQueue", dispShutdownFlush, "flushQueuedTabsSave 在 shutdownBody"},
	{"desktop\\tabs_save_queue.go", "tabsSaveQueue.sinceFlush", dispShutdownFlush, "tabsSaveQueue flush 由 shutdownBody flushQueuedTabsSave 兜底"},
	{"desktop\\tabs_save_queue.go", "tabsSaveQueue.drained", dispShutdownFlush, "同上"},
	{"desktop\\tabs_save_queue.go", "tabsSaveQueue.flushGate", dispShutdownFlush, "同上"},
	{"desktop\\tabs_save_queue.go", "tabsSaveQueue.flushProbe", dispShutdownFlush, "同上"},
	{"internal\\agent\\session.go", "Session.normalizedDirty", dispShutdownFlush, "借道会话保存链：修复已进 Messages，autosave/SnapshotForShutdown 全量重写落盘"},
	{"internal\\control\\controller.go", "Controller.pendingRecoveryPromotions", dispShutdownFlush, "恢复提升待办走持久化提升链（RecoveryPromotion 持久化通路）"},
	{"internal\\control\\controller.go", "Controller.pendingCards", dispShutdownFlush, "pendingCardState 自持持久队列（own durable queue），重启可读回"},
	{"internal\\control\\pending_cards.go", "pendingCardState.queue", dispShutdownFlush, "durable queue 本体（磁盘承载），内存仅缓冲"},
	{"internal\\historycatalog\\catalog.go", "Catalog.queue", dispShutdownFlush, "FlushSharedCatalog+CloseSharedCatalog 在 shutdown 链"},
	{"internal\\historycatalog\\catalog.go", "Catalog.flushCh", dispShutdownFlush, "同上 flush 通道"},
	{"internal\\historycatalog\\catalog.go", "Catalog.dirtyRoots", dispShutdownFlush, "同上脏标记，Close flush 收敛；派生可重建"},
	// tl2397 收货抓出的 tl2386 漏登记：wipe 空窗抬 Pending 的内存旗（atomic.Bool，
	// 不落盘）。持久语义由 history_roots 行承载——重启后 refreshStatus 按未 ready
	// 的 root 重算 Pending，本旗显式丢弃即可。
	{"internal\\historycatalog\\catalog.go", "Catalog.wipePending", dispExplicitDrop, "tl2386 wipe 空窗标记；重启由 history_roots 行重判（未 ready 根重抬 Pending）"},
	{"internal\\recovery\\gate.go", "Gate.persistPending", dispShutdownFlush, "异步快照在途计数；persist 链 + persistCond 管理收敛"},
	{"internal\\session\\persistence_binding.go", "PersistenceBinding.queue", dispShutdownFlush, "事件日志写入缓冲；Close 实测 flush（needsFlush 后接 Flush）"},
	{"internal\\session\\persistence_binding.go", "PersistenceBinding.draining", dispShutdownFlush, "drain 在途标志；Close flush 链管理"},
	{"internal\\session\\store.go", "uncertainWrite.stagedPath", dispShutdownFlush, "uncertain append 已 staged 落盘；Close/Flush reconcileUncertain 收敛"},
	{"internal\\session\\store.go", "uncertainWrite.stagedBytes", dispShutdownFlush, "同上"},
	{"internal\\sessioncatalog\\catalog.go", "Catalog.writeQueued", dispShutdownFlush, "writerLoop stop 时 drain 全部 pending 后 flush；Close 等 workers 完成再关库"},
	{"internal\\sessioncatalog\\catalog.go", "Catalog.repairQueued", dispShutdownFlush, "同上 worker 队列"},
	{"internal\\sessioncatalog\\catalog.go", "Catalog.reconcileQueued", dispShutdownFlush, "同上"},
	{"internal\\sessioncatalog\\catalog.go", "Catalog.reconcileDirty", dispShutdownFlush, "同上 reconcile 脏标记"},
	{"internal\\sessioncatalog\\catalog.go", "Catalog.pathQueued", dispShutdownFlush, "同上路径请求队列"},
	{"internal\\sessioncatalog\\catalog.go", "sessionPathRequest.queueKey", dispShutdownFlush, "同上"},
	{"internal\\stats\\recorder.go", "dispatchItem.flush", dispShutdownFlush, "stats 批量写缓冲；shutdownBody stats.Flush 兜底（desktop/shutdown.go）"},
	{"internal\\stats\\recorder.go", "recordDispatcher.queue", dispShutdownFlush, "同上"},
	{"internal\\taskcatalog\\catalog.go", "Catalog.queue", dispShutdownFlush, "ShutdownShared 在 shutdown 链"},
	{"internal\\taskcatalog\\catalog.go", "Catalog.dirtyWake", dispShutdownFlush, "同上"},
	{"internal\\taskcatalog\\catalog.go", "Catalog.dirtyProjects", dispShutdownFlush, "同上"},
	{"internal\\taskcatalog\\catalog.go", "request.flush", dispShutdownFlush, "ShutdownShared 在 shutdown 链（flushDesktopDerivedCatalogs）"},
	{"internal\\taskcatalog\\shared.go", "sharedManager.pending", dispShutdownFlush, "同上"},
	{"internal\\usagecatalog\\catalog.go", "Catalog.queue", dispShutdownFlush, "CloseUsageCatalogs 在 shutdown 链"},
	{"internal\\usagecatalog\\catalog.go", "Catalog.dirtyFiles", dispShutdownFlush, "同上"},
	{"internal\\usagecatalog\\catalog.go", "Catalog.dirtyDirs", dispShutdownFlush, "同上"},
	{"internal\\usagecatalog\\catalog.go", "Catalog.dirtyWake", dispShutdownFlush, "同上"},
	{"internal\\usagecatalog\\catalog.go", "receiptEntry.flush", dispShutdownFlush, "同上"},
	{"desktop\\app.go", "App.autonomousPending", dispExplicitDrop, "autonomous 在途意图；重启由盘上状态重判"},
	{"desktop\\app.go", "App.pendingCrashReports", dispExplicitDrop, "崩溃报告本体为盘上文件，启动重扫（pendingCrashPaths）；内存仅 UI 快照"},
	{"desktop\\app.go", "App.pendingCrashSnapshotTaken", dispExplicitDrop, "同上 UI 快照标志"},
	{"desktop\\app.go", "App.deferredRebuild", dispExplicitDrop, "UI rebuild 重试态；重启重新调度"},
	{"desktop\\internal\\desktop\\appstate\\appstate.go", "TopicActivationTicketState.PendingActivationTabID", dispExplicitDrop, "激活在途瞬态"},
	{"desktop\\autopilot_resume.go", "autopilotResumeState.pending", dispExplicitDrop, "episode 在途 bookkeeping；重启重判"},
	{"desktop\\internal\\desktop\\botapp\\bot_bridge.go", "BridgeHub.pending", dispExplicitDrop, "桥瞬态"},
	{"desktop\\internal\\desktop\\botapp\\bot_bridge.go", "BridgeHub.watchPersistDirty", dispExplicitDrop, "桥脏信号"},
	{"desktop\\internal\\desktop\\botapp\\bot_bridge.go", "BridgeHub.queue", dispExplicitDrop, "桥瞬态"},
	{"desktop\\internal\\desktop\\botapp\\bot_event_sink.go", "BotEventForwarder.queue", dispExplicitDrop, "事件转发瞬态"},
	{"desktop\\cmd\\transcript-native-smoke\\host_windows.go", "transcriptWheelState.probePending", dispExplicitDrop, "冒烟工具瞬态"},
	{"desktop\\deferred_rebuild.go", "deferredRebuildState.pending", dispExplicitDrop, "UI rebuild 重试态"},
	{"desktop\\internal\\desktop\\effort\\switch.go", "Switcher.pending", dispExplicitDrop, "effort 异步重建在途合并映射（tl2087 自 App.asyncEffortRebuild 迁入；进程退出时在途切换显式丢弃，重启按盘上 tab 状态恢复）"},
	{"desktop\\linux_renderer_recovery.go", "linuxWebKitRecoveryCoordinator.pendingTimer", dispExplicitDrop, "渲染恢复瞬态"},
	{"desktop\\linux_renderer_recovery.go", "linuxWebKitRecoveryCoordinator.pendingEvent", dispExplicitDrop, "渲染恢复瞬态"},
	{"desktop\\linux_renderer_recovery.go", "linuxWebKitRecoveryCoordinator.pendingTelemetry", dispExplicitDrop, "渲染恢复瞬态"},
	{"desktop\\remote_model_ownership.go", "credentialProxyOwnership.pending", dispExplicitDrop, "所有权在途"},
	{"desktop\\internal\\desktop\\remote\\tab.go", "Tab.PendingSelection", dispExplicitDrop, "远程 tab 选区瞬态（tl2012 自 remote_projects.go 迁入重钉）"},
	{"desktop\\internal\\desktop\\remote\\tab.go", "TabOpenSelection.Pending", dispExplicitDrop, "选区在途（tl2012 自 remote_projects.go 迁入重钉）"},
	{"desktop\\internal\\desktop\\remote\\tab.go", "Tab.PendingEvents", dispExplicitDrop, "远程 tab 事件瞬态（tl2012 自 remote_projects.go 迁入重钉）"},
	{"desktop\\internal\\desktop\\appstate\\appstate_types.go", "RemoteRuntimeSync.Pending", dispExplicitDrop, "同步瞬态"},
	{"desktop\\internal\\desktop\\remote\\tab.go", "TabPendingOpenSelection.Deferred", dispExplicitDrop, "选区在途（tl2012 自 remote_tab_pending_selection.go 迁入重钉）"},
	{"desktop\\internal\\desktop\\remote\\resume_route.go", "TabProvisionalResume.PreviousPending", dispExplicitDrop, "选区在途（tl2070 波1 自 remote_tab_resume_route.go 迁入重钉）"},
	{"desktop\\internal\\desktop\\appstate\\appstate_types.go", "DesktopCatalogReconcileJob.Dirty", dispExplicitDrop, "reconcile 脏信号；派生可重建"},
	{"desktop\\internal\\desktop\\session\\session_catalog_availability.go", "CatalogWorkspaceAvailability.pending", dispExplicitDrop, "可用性检查在途（包144 tl2077 C4 自 desktop/session_catalog_availability.go 迁入重钉）"},
	// tl2009 合并随件：heartbeat 域出根新登记（B 支原行随本合并树实测行号）。
	{"desktop\\internal\\desktop\\heartbeat\\engine.go", "HeartbeatEngine.PendingTopics", dispExplicitDrop, "调度循环瞬态；重启重新调度"},
	{"desktop\\internal\\desktop\\session\\session_takeover_mirror.go", "TakeoverMirror.queue", dispExplicitDrop, "takeover 转发瞬态(包142 自 desktop/session_takeover.go 迁入重钉)"},
	{"desktop\\internal\\desktop\\session\\session_takeover_mirror.go", "TakeoverMirror.pendingReturn", dispExplicitDrop, "takeover 归还在途(包142 自 desktop/session_takeover.go 迁入重钉)"},
	{"desktop\\internal\\desktop\\tabcore\\types.go", "TabEventSink.PendingRuntimeEvents", dispExplicitDrop, "事件转发瞬态"},
	{"desktop\\internal\\desktop\\tabcore\\types.go", "TabEventSink.HookFlushDisplay", dispExplicitDrop, "tl2010e：Emit 域兄弟步骤钩子回调（函数值非数据），无待落盘态"},
	{"desktop\\internal\\desktop\\tabcore\\types.go", "AsyncRuntimeEmitter.queue", dispExplicitDrop, "事件转发瞬态"},
	{"desktop\\internal\\desktop\\tabcore\\types.go", "WorkspaceTab.PendingLegacyPinnedFiles", dispExplicitDrop, "懒加载待办；重启重建"},
	{"desktop\\internal\\desktop\\tabcore\\types.go", "TabDisplayState.PendingWrites", dispExplicitDrop, "显示索引待写；display-index 派生可重建，save 链亦补写"},
	{"desktop\\workspace_watch.go", "workspaceWatchRoot.pending", dispExplicitDrop, "watch 瞬态"},
	{"internal\\acp\\server.go", "Conn.pending", dispExplicitDrop, "NDJSON 传输在途；连接随进程终止"},
	{"internal\\acp\\service.go", "acpSession.pendingConfig", dispExplicitDrop, "reload 在途"},
	{"internal\\acp\\service.go", "acpSession.pendingReload", dispExplicitDrop, "reload 在途"},
	{"internal\\agent\\agent.go", "Agent.turnTimedOutPendingContinue", dispExplicitDrop, "回合内标志；回合随进程终止，重启后无可恢复对象"},
	{"internal\\agent\\agent.go", "Agent.steerQueue", dispExplicitDrop, "回合内 steer 在途队列；中断语义即丢弃，用户重发"},
	{"internal\\agent\\agent.go", "Agent.pending", dispExplicitDrop, "下一回合武装意图；进程终止后用户重发即可"},
	{"internal\\agent\\execute_batch.go", "toolOutcome.pendingReceiptCitation", dispExplicitDrop, "tl1762 新增：执行期算好的 citation 后缀，批收尾器终局落笔；中断即随 toolOutcome 废弃，重发即再生"},
	{"internal\\agent\\incomplete_read.go", "incompleteRead.pendingObserved", dispExplicitDrop, "工具执行在途阶段；中断即废弃，重启后重读"},
	{"internal\\agent\\incomplete_read.go", "incompleteRead.pendingReceipt", dispExplicitDrop, "工具执行在途回执；中断即废弃"},
	{"internal\\agent\\mailbox_tool.go", "drainInboxAliasTool.drainRegistered", dispExplicitDrop, "一次性注册标志，无数据"},
	{"internal\\agent\\mailbox_tool.go", "mailboxTool.drainRegistered", dispExplicitDrop, "一次性注册标志，无数据"},
	{"internal\\agent\\pinned_context_revision.go", "pinnedContextRuntime.staged", dispExplicitDrop, "回合内 staged 状态；消息 Add 后进转录持久，staged 本体瞬态"},
	{"internal\\agent\\save.go", "sessionPersistState.projectionPending", dispExplicitDrop, "保存路径内短暂标志，无独立数据"},
	{"internal\\agent\\services.go", "agentServices.memQueue", dispExplicitDrop, "turn-tail 提示队列；记忆本体已先落盘（AppendDoc/WriteDoc），提示语可再生"},
	{"internal\\agent\\session_head.go", "sessionHeadState.pending", dispExplicitDrop, "schema-2 头追踪 pending entries；schema-2 状态由事件日志可重建（session_eventlog_replay）"},
	{"internal\\agent\\sessionstate.go", "sessionRuntime.rebuildPending", dispExplicitDrop, "自愈重建 dedup 标志；重启由盘上投影状态自然重新武装"},
	// tl2367：dietPending 改名收拢进 dietCoord 匿名 struct（去重/改写权/回窗三
	// 位一体）；扫描器对匿名实例按 anon.pending 合并登记，处置语义不变——全部
	// 协调位 reset 清零，重启由盘上投影状态与 fallback 观测自然重新武装。
	{"internal\\agent\\sessionstate.go", "anon.pending", dispExplicitDrop, "overflow diet 协调位（dietCoord.pending 去重标志）的匿名实例合并登记；同上自愈语义"},
	{"internal\\agent\\context_manager.go", "compactionProgress.overflowDietDeferredAt", dispExplicitDrop, "tl1644：压缩进度内的 defer 时间戳，进度态重启重建；757 行重置"},
	{"internal\\agent\\subagent_progress.go", "progressSlot.dirty", dispExplicitDrop, "未发送进度预览（UI 瞬态）"},
	{"internal\\agent\\subagent_progress.go", "progressStatusSlot.dirty", dispExplicitDrop, "未发送 phase 预览（UI 瞬态）"},
	{"internal\\agent\\subagent_progress.go", "subagentProgressMerger.truncatedPending", dispExplicitDrop, "进度节流瞬态"},
	{"internal\\bot\\gateway.go", "BotGateway.pendingReactionCleanups", dispExplicitDrop, "reaction 清理在途；平台侧可重触发"},
	{"internal\\bot\\gateway.go", "sessionState.pendingAsks", dispExplicitDrop, "bot 平台在途问询；用户在聊天重发"},
	{"internal\\bot\\gateway.go", "sessionState.pendingApprovals", dispExplicitDrop, "bot 平台在途审批；同上"},
	{"internal\\bot\\session.go", "SessionManager.pending", dispExplicitDrop, "bot 会话排队；请求在途用户重发"},
	{"internal\\cli\\chat_tui.go", "chatTUI.queueEditCursor", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go", "chatTUI.queueEditDraft", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go", "chatTUI.queueConfirmDelete", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go", "chatTUI.pending", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go", "chatTUI.pendingCommit", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go", "chatTUI.answerFlushed", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go", "chatTUI.transcriptDirty", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go", "chatTUI.mouseReenablePending", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go", "chatTUI.clipboardImagePending", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go", "chatTUI.pendingRestore", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go", "chatTUI.pendingPastes", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go", "chatTUI.bubblePending", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go", "chatTUI.pendingApproval", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go", "chatTUI.pendingTakeoverPath", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go", "chatTUI.pendingReload", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go", "chatTUI.modelSwitchPending", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui.go", "chatTUI.pendingModelSwitch", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\chat_tui_paste.go", "clipboardTextPasteMsg.pending", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\rewind.go", "rewindPicker.pendingPlan", dispExplicitDrop, "TUI 瞬态"},
	{"internal\\cli\\session_takeover_cli.go", "cliTakeoverManager.queue", dispExplicitDrop, "takeover 瞬态"},
	{"internal\\cli\\session_takeover_cli.go", "cliTakeoverManager.pending", dispExplicitDrop, "takeover 瞬态"},
	{"internal\\cli\\session_takeover_cli.go", "cliTakeoverManager.retirePending", dispExplicitDrop, "takeover 瞬态"},
	{"internal\\cli\\setup_manager.go", "providerSetupSession.pendingCredentials", dispExplicitDrop, "设置向导在途输入；用户重填"},
	{"internal\\config\\config.go", "Config.stagedModelCredentials", dispExplicitDrop, "内存 staged 待确认；未确认凭据不落盘（安全语义），用户重输"},
	{"internal\\control\\controller.go", "Controller.interruptDeferred", dispExplicitDrop, "回合内中断标志"},
	{"internal\\control\\controller.go", "pendingApproval.autoDrain", dispExplicitDrop, "在途审批；用户重试"},
	{"internal\\control\\controller.go", "pendingAsk.queued", dispExplicitDrop, "在途 ask 批次；用户重试"},
	{"internal\\control\\inbox.go", "inboxState.stallRequeue", dispExplicitDrop, "inbox 派发在途；disk store 为事实源，重启重派"},
	{"internal\\control\\inbox.go", "inboxState.stallRequeueGen", dispExplicitDrop, "同上世代计数"},
	{"internal\\control\\inbox.go", "inboxState.dispatchPending", dispExplicitDrop, "同上派发在途标志"},
	{"internal\\control\\mcp_interaction.go", "pendingMCPInteraction.queued", dispExplicitDrop, "MCP elicitation 在途；服务器可重发"},
	{"internal\\control\\mcp_interaction.go", "mcpInteractionState.pending", dispExplicitDrop, "同上"},
	{"internal\\control\\memory.go", "memoryManager.pending", dispExplicitDrop, "note 本体已先落盘；队列仅为下回合提示注入"},
	{"internal\\control\\prompt_identity.go", "PendingPromptOwner.pending", dispExplicitDrop, "prompt 身份在途；无独立审计价值"},
	{"internal\\control\\recovery_fork_trace.go", "forkTrace.rewritePending", dispExplicitDrop, "诊断 trace 标志"},
	{"internal\\control\\runtime_state.go", "controllerRuntimeState.pending", dispExplicitDrop, "运行时切换在途"},
	{"internal\\control\\runtime_state.go", "controllerRuntimeState.draining", dispExplicitDrop, "运行时 drain 在途"},
	{"internal\\event\\coalesce.go", "coalescer.pending", dispExplicitDrop, "事件合帧瞬态；事件流本身由会话事件日志承载"},
	{"internal\\event\\coalesce.go", "coalescer.queue", dispExplicitDrop, "同上"},
	{"internal\\event\\coalesce.go", "coalescer.draining", dispExplicitDrop, "同上"},
	{"internal\\extension\\host_stream.go", "HostStreamRegistry.drainHooked", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\metrics.go", "LifecycleMetrics.Drains", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\metrics.go", "LifecycleMetrics.DrainNanos", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\metrics.go", "LifecycleMetrics.DrainCount", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\metrics.go", "LifecycleMetricsSnapshot.Drains", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\metrics.go", "LifecycleMetricsSnapshot.DrainAvgNanos", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\providerext\\stream.go", "extensionStream.pending", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\providerext\\stream.go", "extensionStream.unregisterDrainCancel", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\proxy.go", "StableProxy.draining", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\publish.go", "PublishGate.draining", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\publish.go", "PublishGate.drainTTL", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\publish.go", "PublishGate.drainCancels", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\publish.go", "PublishGate.drainCancelID", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\publish.go", "PublishGate.drainWatching", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\rpcwire\\conn.go", "Conn.pending", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\rpcwire\\conn.go", "Conn.notifyQueue", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\rpcwire\\conn.go", "Options.MaxQueuedNotifications", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\extension\\runtimeplan.go", "RuntimePlan.DrainOrder", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"internal\\imageinput\\service.go", "Service.queue", dispExplicitDrop, "图像任务在途；重试由调用方发起"},
	{"internal\\jobs\\runtime_state.go", "runtimeSubscription.pending", dispExplicitDrop, "订阅在途"},
	{"internal\\jobs\\runtime_state.go", "runtimeSubscription.draining", dispExplicitDrop, "订阅在途"},
	{"internal\\lsp\\jsonrpc.go", "conn.pending", dispExplicitDrop, "LSP 传输在途"},
	{"internal\\plugin\\plugin.go", "Host.deferredCancels", dispExplicitDrop, "关闭联动 bookkeeping"},
	{"internal\\plugin\\plugin.go", "Host.deferredGenerations", dispExplicitDrop, "同上"},
	{"internal\\plugin\\plugin.go", "Host.deferredWG", dispExplicitDrop, "同上"},
	{"internal\\provider\\anthropic\\message_input.go", "messageAssembler.pendingImages", dispExplicitDrop, "单次请求组装在途；请求失败即废弃"},
	{"internal\\recovery\\gate.go", "Gate.pending", dispExplicitDrop, "在途审批提案；用户重试"},
	{"internal\\recovery\\gate.go", "Gate.awaiting", dispExplicitDrop, "在途人审等待；同上"},
	{"internal\\serve\\multisession.go", "sessionTagSink.pendingRuntimeState", dispExplicitDrop, "事件转发瞬态"},
	{"internal\\serve\\multisession.go", "sessionTagSink.pending", dispExplicitDrop, "事件转发瞬态"},
	{"internal\\session\\rebuild_slots.go", "rebuildSlots.queues", dispExplicitDrop, "重建槽位在途；derived 可重建"},
	{"internal\\sessioncatalog\\repair.go", "repairBatchStatements.deferred", dispExplicitDrop, "repair 批内事务瞬态；失败重跑 repair 重建"},
	{"internal\\shellrun\\runner.go", "progressWriter.pending", dispExplicitDrop, "进程输出进度瞬态"},
	{"internal\\zcodebridge\\rpc.go", "conn.pending", dispExplicitDrop, "LSP 传输在途"},
	{"internal\\servepool\\gateway_tabs.go", "TabListEntry.PendingPrompt", dispPersistedElsewhere, "GET /tabs 只读投影，每请求从桌面 tab runtime 现算；权威态在 tab runtime 无独立待排空态（tl2222）"},
	{"internal\\remote\\sftpfs\\readdirclient.go", "DirPager.pending", dispExplicitDrop, "DirPager 分页在途态；retire/heal 连接治愈时丢弃重建（tl2188r7）"},
	{"sdk\\go\\wire.go", "conn.pending", dispExplicitDrop, "LSP 传输在途"},
	{"sdk\\go\\wire.go", "conn.notifyQueue", dispExplicitDrop, "扩展/传输在途；连接与运行时随进程终止"},
	{"desktop\\internal\\desktop\\tabcore\\types.go", "HistoryMessage.Pending", dispPersistedElsewhere, "前端投影"},
	{"desktop\\app_lease.go", "activeRuntimeWork.pendingPrompt", dispPersistedElsewhere, "投影"},
	{"desktop\\autonomous_update_resume.go", "autonomousUpdateResumeEntry.StagedAt", dispPersistedElsewhere, "投影"},
	{"desktop\\background_runtime.go", "ActiveWorkView.PendingPrompt", dispPersistedElsewhere, "前端投影"},
	{"desktop\\background_runtime.go", "BackgroundRuntimeView.PendingPrompt", dispPersistedElsewhere, "前端投影"},
	// tl2049 盲区补登记（匿名 wire 解码结构，扫描器扩面前不在扫描面）。
	{"desktop\\binds_runtime.go", "anon.PendingPrompt", dispPersistedElsewhere, "RemoteTabStatus JSON 状态解码投影（pendingPrompt 镜像），非内存待落盘态（tl2065 收拢随卷改键：background_runtime.go→binds_runtime.go）"},
	{"desktop\\internal\\desktop\\botapp\\bot_event_sink.go", "BotEventForwarder.queueMu", dispPersistedElsewhere, "锁对象"},
	{"desktop\\delivery_worktree.go", "MergeWorktreeBackRequest.AutoCommitDirty", dispPersistedElsewhere, "请求字段"},
	{"internal\\tool\\builtin\\worktree_tools.go", "anon.AutoCommitDirty", dispPersistedElsewhere, "mergeWorktreeBack 工具入参 JSON 解码投影（auto_commit_dirty 请求字段镜像），非内存待落盘态"},
	{"desktop\\delivery_worktree.go", "IsolatedWorktreeOpenResult.SourceDirty", dispPersistedElsewhere, "结果投影"},
	{"desktop\\fork_tab.go", "ForkWorktreeResultView.SourceDirty", dispPersistedElsewhere, "结果投影"},
	{"desktop\\history_catalog.go", "HistoryIndexChangedV1.Pending", dispPersistedElsewhere, "wire 事件字段"},
	{"desktop\\internal\\desktop\\remote\\tab.go", "TabRuntimeState.PendingPrompt", dispPersistedElsewhere, "投影（tl2012 自 remote_projects.go 迁入重钉）"},
	{"desktop\\internal\\desktop\\remote\\snapshot.go", "TabStatusPayload.PendingPrompt", dispPersistedElsewhere, "投影（tl2070 波1 自 remote_tab_snapshot.go 迁入重钉）"},
	{"desktop\\internal\\desktop\\remote\\snapshot.go", "RemoteTabSnapshot.PendingEvents", dispPersistedElsewhere, "快照投影（tl2070 波1 自 remote_tab_snapshot.go 迁入重钉）"},
	{"desktop\\binds_remote_tab_commands.go", "anon.DrainedApprovalIDs", dispPersistedElsewhere, "composer-profile JSON 响应解码投影（已消费审批 ID 列表），非内存待落盘态（tl2012 E 批拆分改键：binds_remote.go→binds_remote_tab_commands.go；前史 tl2065 remote_tab.go→binds_remote.go）"},
	{"desktop\\restart_update.go", "restartWindowReport.unstaged", dispPersistedElsewhere, "报告字段"},
	{"desktop\\internal\\desktop\\session\\session_catalog_types.go", "ProjectTopicPage.PendingDirectories", dispPersistedElsewhere, "投影（包143 ①catalog C1a 随迁）"},
	{"desktop\\internal\\desktop\\session\\session_catalog_types.go", "SessionCatalogStatus.RepairPending", dispPersistedElsewhere, "投影（包143 ①catalog C1a 随迁）"},
	{"desktop\\internal\\desktop\\session\\session_catalog_types.go", "SessionCatalogStatus.RepairDeferred", dispPersistedElsewhere, "投影（包143 ①catalog C1a 随迁）"},
	// tl2058 S2：settings 视图投影域迁 internal/desktop/settingsview，六字段随迁换代。
	{"desktop\\internal\\desktop\\settingsview\\views.go", "BotPairingView.MaxPendingPerPlatform", dispPersistedElsewhere, "配置投影"},
	{"desktop\\internal\\desktop\\settingsview\\views.go", "BotSettingsView.QueueMode", dispPersistedElsewhere, "配置投影"},
	{"desktop\\internal\\desktop\\settingsview\\views.go", "BotSettingsView.QueueCap", dispPersistedElsewhere, "配置投影"},
	{"desktop\\internal\\desktop\\settingsview\\views.go", "BotSettingsView.QueueDrop", dispPersistedElsewhere, "配置投影"},
	{"desktop\\internal\\desktop\\settingsview\\views.go", "SettingsView.SessionStorageRestartPending", dispPersistedElsewhere, "投影"},
	{"desktop\\internal\\desktop\\settingsview\\views.go", "DesktopStartupSettingsView.SessionStorageRestartPending", dispPersistedElsewhere, "投影"},
	{"desktop\\subagents_app.go", "SubagentArtifactView.PendingMail", dispPersistedElsewhere, "投影"},
	{"desktop\\tasklist_panel.go", "TasklistOverview.Pending", dispPersistedElsewhere, "投影"},
	{"desktop\\pre_repair_cleanup.go", "PreRepairBatchCleanupView.Staged", dispPersistedElsewhere, "前端视图投影（批清理暂存状态）"},
	{"desktop\\internal\\desktop\\tabcore\\types.go", "TabMeta.PendingPrompt", dispPersistedElsewhere, "投影"},
	// tl2004 合并随件：tabs.go 行号以合并树 manifest 测试实测为准（tl2004 插行
	// 与 tl2016 改行叠加后重定位 7643→7644）。
	{"desktop\\internal\\desktop\\tabcore\\types.go", "SessionRecoveryFailedEvent.RecoveryPending", dispPersistedElsewhere, "事件投影"},
	{"desktop\\internal\\desktop\\tabcore\\types.go", "TurnTraceRecord.FlushCount", dispPersistedElsewhere, "telemetry turnTrace 快照的 JSON 投影字段（tl1979），非内存待落盘态"},
	{"desktop\\internal\\desktop\\theme\\theme_pack.go", "ThemeImportResult.PendingID", dispPersistedElsewhere, "结果投影"},
	{"internal\\acp\\protocol.go", "SessionReloadExtensionsResult.Queued", dispPersistedElsewhere, "结果投影"},
	{"internal\\agent\\agent.go", "Options.MemoryQueue", dispPersistedElsewhere, "配置注入，非内存待落盘态"},
	{"internal\\agent\\agent.go", "Options.RetryQueueMax", dispPersistedElsewhere, "配置数值，非内存待落盘态"},
	{"internal\\agent\\agent.go", "Agent.retryQueueMax", dispPersistedElsewhere, "配置数值，非内存待落盘态"},
	{"internal\\appidentity\\identity_windows.go", "persistFileVTable.IsDirty", dispPersistedElsewhere, "COM vtable 方法，非状态字段"},
	{"internal\\boot\\boot.go", "Options.CleanupPendingReconciler", dispPersistedElsewhere, "配置"},
	{"internal\\boot\\doctor_runtime.go", "RuntimeDoctorReport.DrainingGens", dispPersistedElsewhere, "诊断投影"},
	{"internal\\bot\\desktop.go", "DesktopSessionInfo.PendingPrompt", dispPersistedElsewhere, "投影"},
	{"internal\\bot\\desktop.go", "DesktopSessionInfo.Pending", dispPersistedElsewhere, "投影"},
	{"internal\\bot\\gateway.go", "GatewayConfig.QueueMode", dispPersistedElsewhere, "配置"},
	{"internal\\bot\\gateway.go", "GatewayConfig.QueueCap", dispPersistedElsewhere, "配置"},
	{"internal\\bot\\gateway.go", "GatewayConfig.QueueDrop", dispPersistedElsewhere, "配置"},
	{"internal\\bot\\gateway.go", "GatewayConfig.PairingMaxPending", dispPersistedElsewhere, "配置"},
	{"internal\\bot\\pairing.go", "PairingConfig.MaxPendingPerPlatform", dispPersistedElsewhere, "配置"},
	{"internal\\bot\\render.go", "renderSink.lastFlush", dispPersistedElsewhere, "时间戳，非状态"},
	{"internal\\bot\\session.go", "QueueResult.Queued", dispPersistedElsewhere, "结果投影"},
	{"internal\\bot\\session.go", "QueueResult.Pending", dispPersistedElsewhere, "结果投影"},
	{"internal\\bot\\session.go", "QueueSnapshot.Pending", dispPersistedElsewhere, "快照投影"},
	{"internal\\capability\\audit.go", "ToolExecAudit.QueueMs", dispPersistedElsewhere, "审计记录字段（记录本身已写盘）"},
	{"internal\\cli\\session_machine.go", "machineRecovery.Pending", dispPersistedElsewhere, "恢复状态投影"},
	{"internal\\collabchannel\\collabchannel.go", "Store.drainMu", dispPersistedElsewhere, "锁对象"},
	{"internal\\collabchannel\\collabchannel.go", "CancelResult.CancelledQueued", dispPersistedElsewhere, "结果投影"},
	{"internal\\collabchannel\\collabchannel.go", "FanoutStats.Queued", dispPersistedElsewhere, "结果投影"},
	{"internal\\collabchannel\\collabchannel.go", "ClearResult.CancelledQueued", dispPersistedElsewhere, "tl1789 登记：清空结果统计投影（停止的在途 fan-out 行数，随行落库），非内存待落盘态"},
	{"internal\\collabinbox\\collabinbox.go", "Entry.PendingMe", dispPersistedElsewhere, "DB 行字段"},
	{"internal\\config\\config.go", "BotPairingConfig.MaxPendingPerPlatform", dispPersistedElsewhere, "配置"},
	{"internal\\config\\config.go", "AgentConfig.ExperimentalPendingCards", dispPersistedElsewhere, "配置（实验开关）"},
	{"internal\\config\\config.go", "AgentConfig.PendingCardTTLMinutes", dispPersistedElsewhere, "配置"},
	// tl2002×tl2001 合并随件重钉：config.go 的 compact_model 注释扩写+冷批量
	// 键并入使 RetryQueueMax 由 2676 经 2679 到 2691（纯行号漂移，字段与处置
	// 不变；行号以合并树 manifest 测试实测为准）。
	// tl2024 随件重钉：Session/Controller/Config/SettingsView 七锚随本件字段
	// 插入行号漂移（105/114/857/2702/595/608/655；纯行号漂移，字段与处置零
	// 变化，行号以 manifest 测试实测为准）。
	{"internal\\config\\config.go", "AgentConfig.RetryQueueMax", dispPersistedElsewhere, "配置"},
	{"internal\\servepool\\servelog.go", "serveLogFile.queueDepth", dispPersistedElsewhere, "轮转队列深度=构造参数镜像，重启由配置重建"},
	// tl1980 随件登记：metrics 趋势累计面的 Flush 计数字段（语义=render-flush
	// 帧数累计，非待冲刷队列）。TrendRow 随行落 logs/metrics/trend.jsonl；
	// TurnTraceTrend 是同数据的进程级累计源（节流快照写同一文件）。
	{"desktop\\internal\\desktop\\applog\\trend_log.go", "TrendRow.Flush", dispPersistedElsewhere, "tl1980：趋势行累计字段（render-flush 帧数），随行落 trend.jsonl"},
	{"desktop\\internal\\desktop\\tabcore\\turntrace_trend_tl1980.go", "TurnTraceTrend.Flush", dispPersistedElsewhere, "tl1980：进程级累计源，节流快照落 trend.jsonl"},
	{"internal\\sidecarsweep\\classify.go", "classification.deferredReason", dispExplicitDrop, "扫描分类统计，重启重扫重算"},
	{"internal\\sidecarsweep\\scan.go", "Totals.Deferred", dispExplicitDrop, "扫描汇总统计，重启重扫重算"},
	{"internal\\sidecarsweep\\scan.go", "DirReport.Deferred", dispExplicitDrop, "目录扫描统计，重启重扫重算"},
	{"internal\\config\\config.go", "BotConfig.QueueMode", dispPersistedElsewhere, "配置"},
	{"internal\\config\\config.go", "BotConfig.QueueCap", dispPersistedElsewhere, "配置"},
	{"internal\\config\\config.go", "BotConfig.QueueDrop", dispPersistedElsewhere, "配置"},
	{"internal\\control\\controller.go", "RuntimeStatus.PendingPrompt", dispPersistedElsewhere, "前端投影"},
	{"internal\\control\\snapshot_conflict_diagnostic.go", "snapshotConflictDiagnostic.RewritePending", dispPersistedElsewhere, "诊断投影字段"},
	{"internal\\control\\stop_review.go", "stopReviewFacts.TodosPending", dispPersistedElsewhere, "facts 读取快照"},
	{"internal\\control\\stop_review.go", "stopReviewFacts.PlanStepsPending", dispPersistedElsewhere, "facts 读取快照"},
	{"internal\\event\\recovery.go", "RecoveryStatus.Queue", dispPersistedElsewhere, "UI 投影"},
	{"internal\\event\\runtime_state.go", "RuntimeStateSnapshot.PendingPrompt", dispPersistedElsewhere, "UI 投影"},
	{"internal\\event\\runtime_state.go", "RuntimeStateSnapshot.PendingCards", dispPersistedElsewhere, "UI 投影"},
	{"internal\\evidence\\evidence.go", "DeliveryCheckpoint.PendingMutation", dispPersistedElsewhere, "persistence-safe checkpoint 字段（明示随 checkpoint 持久）"},
	{"internal\\historycatalog\\types.go", "Options.QueueCapacity", dispPersistedElsewhere, "配置"},
	{"internal\\i18n\\i18n.go", "Messages.PlannerPlanAwaitingApproval", dispPersistedElsewhere, "文案字段"},
	{"internal\\i18n\\i18n.go", "Messages.ChatSubagentPhaseQueued", dispPersistedElsewhere, "文案字段"},
	{"internal\\i18n\\i18n.go", "Messages.RuntimeSwitchPending", dispPersistedElsewhere, "文案字段"},
	{"internal\\i18n\\i18n.go", "Messages.RuntimeReloadQueued", dispPersistedElsewhere, "文案字段"},
	{"internal\\i18n\\i18n.go", "Messages.ReportNoPending", dispPersistedElsewhere, "文案字段"},
	{"internal\\projectiondb\\projectiondb.go", "Status.Pending", dispPersistedElsewhere, "DB 行状态"},
	{"internal\\provider\\final_readiness_recovery.go", "FinalReadinessRecovery.Pending", dispPersistedElsewhere, "checkpoint 持久化字段（明示 Checkpoint 承载）"},
	{"internal\\provider\\provider.go", "ToolSchema.Deferred", dispPersistedElsewhere, "schema 定义字段"},
	{"internal\\provider\\tool_recovery.go", "InterruptedTurnRecovery.Pending", dispPersistedElsewhere, "durable 恢复状态（结构注释明示 durable）"},
	{"internal\\recovery\\types.go", "TaskState.Pending", dispPersistedElsewhere, "persistable 状态字段（随 checkpoint 落盘）"},
	{"internal\\repair\\diagnose.go", "DiagnosticReport.PendingUpdate", dispPersistedElsewhere, "更新事务投影"},
	{"internal\\repair\\update.go", "PendingUpdateReconcileResult.Pending", dispPersistedElsewhere, "更新事务投影"},
	{"internal\\repair\\update.go", "PendingUpdateReconcileResult.AwaitingHealth", dispPersistedElsewhere, "更新事务投影"},
	{"internal\\serve\\provider_setup.go", "providerSetupState.ActivationPending", dispPersistedElsewhere, "状态投影"},
	{"internal\\session\\persistence_binding.go", "PersistenceBinding.drainMu", dispPersistedElsewhere, "锁对象"},
	{"internal\\session\\v5import_registry.go", "V5WorkspaceState.PendingCreates", dispPersistedElsewhere, "导入注册表字段（随导入落库）"},
	{"internal\\sessioncatalog\\catalog.go", "Catalog.reconcileDirtyMu", dispPersistedElsewhere, "锁对象"},
	{"internal\\sessioncatalog\\catalog.go", "Catalog.pathQueueMu", dispPersistedElsewhere, "锁对象"},
	{"internal\\sessioncatalog\\types.go", "SessionRecord.enqueueSequence", dispPersistedElsewhere, "记录字段（随行落库）"},
	{"internal\\sessioncatalog\\types.go", "Status.RepairPending", dispPersistedElsewhere, "DB 行状态"},
	{"internal\\sessioncatalog\\types.go", "Status.RepairDeferred", dispPersistedElsewhere, "DB 行状态"},
	{"internal\\sessioncatalog\\types.go", "Options.QueueCapacity", dispPersistedElsewhere, "配置"},
	{"internal\\sessioninbox\\metrics.go", "MetricsSnapshot.Enqueue", dispPersistedElsewhere, "指标快照投影"},
	{"internal\\sessioninbox\\metrics.go", "MetricsSnapshot.EnqueueBytes", dispPersistedElsewhere, "指标快照投影"},
	{"internal\\sessioninbox\\types.go", "InboxSnapshot.HeldQueued", dispPersistedElsewhere, "快照投影"},
	{"internal\\taskmonitor\\store.go", "IdempotencyRecord.Pending", dispPersistedElsewhere, "DB 记录字段"},
	{"internal\\topicstate\\store.go", "State.LegacyPendingRevision", dispPersistedElsewhere, "SQLite store_state 字段，随事务落库"},
	{"internal\\unfiled\\unfiled.go", "ClassifyOptions.AllowPendingRecovery", dispPersistedElsewhere, "选项"},
	{"internal\\workflow\\service.go", "Service.dirty", dispPersistedElsewhere, "通知信号 chan（686 面板），非持久化状态"},
	{"internal\\worktree\\merge.go", "MergeInspection.WorktreeDirty", dispPersistedElsewhere, "git 状态描述字段"},
	{"internal\\worktree\\merge.go", "MergeInspection.SourceDirty", dispPersistedElsewhere, "git 状态描述字段"},
	{"internal\\worktree\\merge.go", "MergeRequest.AutoCommitDirty", dispPersistedElsewhere, "请求字段"},
	{"internal\\worktree\\worktree.go", "Result.SourceDirty", dispPersistedElsewhere, "结果投影"},
	{"internal\\worktree\\worktree.go", "Availability.SourceDirty", dispPersistedElsewhere, "git 状态描述字段"},
	{"desktop\\internal\\desktop\\session\\collab_delivery_core.go", "CollabDelivery.Enqueue", dispPersistedElsewhere, "collab 投递注入体函数值成员（②collab C1 迁入；方法值非待落盘态）"},
	{"desktop\\internal\\desktop\\session\\session_collab_idle_turn.go", "IdleTurnTargetView.QueuedID", dispPersistedElsewhere, "idle_turn 队列头投影（真源在 inbox 存储层，②collab C2' 迁入）"},
	{"desktop\\internal\\desktop\\session\\session_collab_idle_turn.go", "IdleTurnTargetView.QueuedCollabMsgID", dispPersistedElsewhere, "任务309 回执坐标投影"},
	{"desktop\\internal\\desktop\\session\\session_collab_idle_turn.go", "IdleTurnTargetView.QueuedCollabMailTo", dispPersistedElsewhere, "任务309 collab 来源投影"},
	{"desktop\\internal\\desktop\\session\\session_collab_idle_turn.go", "IdleTurnTargetView.QueuedSource", dispPersistedElsewhere, "队列头来源投影"},
	// tl2126 随件补登（满载门禁实测暴露）：tl2116 devnotify 两字段交付时漏登
	// ——PendingVotes 的 QueueVote/ClearPendingVote 走 best-effort saveLocked
	// （落盘失败返回 err、票丢无害下轮重投，非 durable-at-write 硬保证语义，
	// 该档守卫钉死仅 Session 两字段）；Snapshot 是落盘态的 wire 投影。
	{"desktop\\internal\\desktop\\devnotify\\store.go", "persistedState.PendingVotes", dispExplicitDrop, "tl2116 随件补登：投票捎带 best-effort 落盘，失败即丢下轮重投无害"},
	{"desktop\\internal\\desktop\\devnotify\\types.go", "Snapshot.PendingVotes", dispPersistedElsewhere, "tl2116 随件补登：store 落盘态的 wire 投影"},
	// tl2170 随件补登（包152 满载门禁实测暴露）：tl2188r3 sshtest SFTP shim 交付
	// 时漏登——delayingChannel.pending 是测试 shim 内「延迟 NAME 头与 payload
	// 配对」的传输缓冲标志（下一笔 Write 即消费清除），非会话持久态；基线
	// 2bc90635a6 同红（字段在基线已存在、测试与清单自基线零改动），非本支引入。
	{"internal\\remote\\sshtest\\sftp_shim.go", "delayingChannel.pending", dispExplicitDrop, "tl2188r3 随件补登：测试 shim 延迟配对传输缓冲，丢配对仅测试退化秒回，无害"},
	// tl2422 补登（tl2406 滚合漏登记）：流式重写器尾部空行合帧计数，写目标为
	// 一次性 staging 文件——崩溃即弃、下次 flush 全量重跑自愈（源=盘上
	// MEMORY.md+记忆文件，零丢失），非跨进程待落盘态。
	{"internal\\memory\\index_flush_tl2406.go", "indexStreamWriter.pending", dispExplicitDrop, "tl2406 流式重写尾部空行合帧计数（崩塌即弃 staging，下次 flush 自愈重建，源盘上数据零丢失）"},
	// 包172 滚合补登（tl2574/tl2598 启动计时支带入，20261230 合并点门禁抓漏）：
	// 首消息计时探针整体为内存遥测态，崩溃即弃、下轮启动重建。
	{"desktop\\internal\\desktop\\boot\\first_message.go", "firstMessageTiming.pending", dispExplicitDrop, "首消息计时探针：interactive 未达成标志，内存遥测态崩塌即弃"},
	{"desktop\\internal\\desktop\\boot\\first_message.go", "firstMessageTiming.queues", dispExplicitDrop, "首消息计时探针：提交排队时间戳表，内存遥测态崩塌即弃"},
	{"internal\\boottrace\\clock.go", "Clock.Queued", dispPersistedElsewhere, "方法值（注入的排队回调，同 CollabDelivery.Enqueue 判例），非内存待落盘态"},
	// tl2625 补登：后台启动回执里的状态字（queued|running 标签，即用即弃），
	// 非内存待落盘态，同 Status.* 判例。
	{"internal\\agent\\task_background.go", "backgroundStartReceipt.Queued", dispPersistedElsewhere, "回执状态字（状态标签投影），非内存待落盘态"},
	// 包173 滚合补登（tl2613 技能统计支带入，基线 01bc9a25a2 门禁同红——合并
	// 漏登记，非本次三支引入）：usageWriter 是每会话一条有序写队列，worker
	// 逐条 execute 落 SQLite；FlushUsage 注释即「the shutdown barrier」，
	// 桌面/CLI 退出链都有显式 flush 点。flushed 是队列事件上的完成信号
	// chan（drain 后 close 应答同步调用方），非内存待落盘态。
	{"internal\\skill\\usage_writer.go", "usageWriter.queue", dispShutdownFlush, "tl2613 技能统计写队列：逐条 execute 落 SQLite，FlushUsage 关机屏障兜底"},
	{"internal\\skill\\usage_writer.go", "usageWrite.flushed", dispPersistedElsewhere, "完成信号 chan（drain 后 close 应答），非内存待落盘态"},
}

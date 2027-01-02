#!/usr/bin/env node
// Fork integrity checklist — run after EVERY upstream merge (docs/upstream-merge-checklist.md).
//
// Why: git auto-merge has silently dropped fork-only CSS blocks three times
// (#9222 group styles 194 lines, #9221 color filter 42 lines, --fg-faint
// token swap) with no conflict markers and no build errors — only runtime
// breakage. This script greps every fork-only feature marker (CSS class, TS
// symbol, Go symbol) that must survive a merge and fails loudly when any is
// missing. Exit 0 = all checks pass; exit 1 = list of missing markers.
//
// Usage: node scripts/check-fork-integrity.mjs   (from the repo root)
//
// tl1626 档D: CHECKS and the check loop are exported (runIntegrityChecks) so the
// smoke test (scripts/check-fork-integrity.test.mjs) can drive both the green
// path and the two red paths (missing registered file / missing anchor pattern)
// against a synthetic tree. The CLI output below is byte-identical to the
// pre-refactor script.

import { readFileSync, existsSync } from "node:fs";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const ROOT = process.cwd();

// Each entry: feature label, repo-relative file, patterns that must all
// appear in that file. Add a row whenever a fork-only feature lands.
export const CHECKS = [
  { feature: "tl2613 技能逐次统计与重放去重", file: "internal/skill/usage.go", patterns: ['o.journal.write("begin",', 'c.journal.write("finish",', "ON CONFLICT(id) DO NOTHING", "WHERE id=? AND result='unfinished' AND identity=? AND form=?"] },
  { feature: "tl2613 首建完整后发布", file: "internal/skill/usage_store.go", patterns: ["fileutil.RenameNoReplace(tmp, path)", 'os.Lstat(j.dir + ".ready")'] },
  { feature: "tl2613 启动和重建启用统计", file: "internal/boot/boot.go", patterns: [
    "skillStore.ConfigureUsage(config.StatsDir(), opts.StatsSource)\n\t\tallSkillStore =",
    "skillStore.ConfigureUsage(config.StatsDir(), opts.StatsSource)\n\t\tskills = skillStore.List()",
    "skillProfileLookup(skillStore)", "control.SkillSlashEntry(skillStore, sk)",
  ] },
  { feature: "tl2613 技能型代理归因", file: "internal/boot/skill_usage.go", patterns: ["profile.SkillOrigin = store.UsageOrigin(sk)"] },
  { feature: "tl2613 工具实际调用和终态", file: "internal/skill/tools.go", patterns: [
    ...["run_skill", "read_only_skill"].map(name => 't.store.UsageOrigin(sk).Begin(ctx, t.Name(), false, sk.RunAs == RunSubagent)\n\tdefer usage.End(&err)\n\tif err := t.store.ValidateInvocation(sk); err != nil {\n\t\treturn "", fmt.Errorf("' + name + ': %w", err)'),
    "t.store.UsageOrigin(sk).Begin(ctx, t.Name(), false, false)\n\tdefer usage.End(&err)",
    "t.store.UsageOrigin(sk).Begin(ctx, t.Name(), false, true)\n\tdefer usage.End(&err)",
  ] },
  { feature: "tl2613 技能列表覆盖", file: "internal/skill/skill.go", patterns: ["s.usage.observe(discovered)"] },
  { feature: "tl2613 观测中断与恢复", file: "internal/skill/usage_writer.go", patterns: ["recordUsageGap(w.dir, ev)", "w.persistGap(at)", 'recordUsageGap(path, usageWrite{op: "shutdown"'] },
  { feature: "tl2613 只读统计", file: "internal/skill/usage_report.go", patterns: ["config.LoadForRootWithoutCredentialsReadOnly(root)", "flushUsage(ctx, j.dir)", "usageGap(j.dir)"] },
  { feature: "tl2613 斜杠和输入框调用（tl2680 后余三 pattern；skillOrigin 判定搬家另立锚）", file: "internal/control/controller.go", patterns: ["c.submitInlineSkill(sk,", 'invocationOrigin(ctx, sk, i).RecordLoad(ctx, "composer", true)', 'UsageOrigin(sk).Begin(ctx, "subagent", true, true)'] },
  { feature: "tl2613 skillOrigin 判定（tl2680 prepareInvocationComposition 委托提取自 controller 搬家）", file: "internal/control/skill.go", patterns: ['request.skillOrigin != "" && request.skillOrigin != skillOriginDigest(sk)'] },
  { feature: "tl2613 内联重放", file: "internal/control/skill_usage_replay.go", patterns: ["receipt.record(ctx, c.skills.store)", "WithInvocationID(r.ID)", "encodeSkillLoads([]parkedSkillLoad{receipt})"] },
  { feature: "tl2613 收件箱实际加载", file: "internal/control/inbox_run.go", patterns: ["recordSkillLoads(ctx, c.skills.store, loads)", "context.WithValue(ctx, inboxInvocationKey{}, id)", "inv.SkillOrigin = skillOriginDigest(sk)", "skillOrigin: invocation.SkillOrigin"] },
  { feature: "tl2613 收件箱停靠身份", file: "internal/control/inbox_refs.go", patterns: ["withSkillLoads(req.Extra, req.skillLoads)"] },
  { feature: "tl2613 合并保留各技能身份", file: "internal/control/inbox_merge.go", patterns: ["mergeSkillLoads(extra, envelopes)", "if hasInboxInvocations(env)"] },
  { feature: "tl2613 引导确认后加载（tl2680 换代：治标否决按 tl2652 用户裁决退役，记账换 recordInvocationLoads）", file: "internal/control/inbox_steer.go", patterns: ["recordSkillLoads(context.Background(), store, env.Extra[parkedSkillKey])", "recordInvocationLoads(context.Background(), store, itemID, expandedInline)", "steerable := c.canSteerEnvelope(env)"] },
  { feature: "tl2613 斜杠子代理", file: "internal/control/turn_orchestrator.go", patterns: ["c.skills.runSlash(runCtx, sk, input, runner, i)"] },
  { feature: "tl2613 斜杠工具", file: "internal/command/slashtool.go", patterns: ["e.OnLoad(ctx)"] },
  { feature: "tl2613 ACP 接纳", file: "internal/acp/service.go", patterns: ["onSkillLoad()"] },
  { feature: "tl2613 命令行 review", file: "internal/cli/review.go", patterns: ['skillStore.ConfigureUsage(config.StatsDir(), "cli")', 'skillStore.UsageOrigin(reviewSk).Begin(context.Background(), "review", true, true)', "defer usage.End(&err)"] },
  { feature: "tl2613 前台代理调用与终态", file: "internal/agent/task.go", patterns: ['spec.Worker.SkillOrigin.Begin(ctx, "profile", userProfileWake(ctx), true)', "defer finishProfileDispatch(ctx, trk, usage,"] },
  { feature: "tl2613 前台代理终态回填", file: "internal/agent/skill_usage.go", patterns: ["usage.Finish(*err)", "call.Finish(*err)"] },
  { feature: "tl2613 代理唤醒来源", file: "internal/agent/subagent_wake.go", patterns: ["context.WithValue(wakeCtx, profileWakeSource{}, from)"] },
  { feature: "tl2613 后台作业终态", file: "internal/agent/task_background.go", patterns: ["spec.Worker.SkillOrigin.Resume(ctx, jobCtx)", "defer usage.End(&err)"] },
  { feature: "tl2613 桌面读统计", file: "desktop/binds_skill_usage.go", patterns: ["skill.ReadUsage(a.activeWorkspaceRoot())"] },
  { feature: "tl2613 桌面退出刷盘", file: "desktop/binds_runtime.go", patterns: ["defer flushDesktopWrites(a.flushQueuedTabsSave)"] },
  { feature: "tl2613 桌面并行排空", file: "desktop/shutdown.go", patterns: ["drains.Go(func() {\n\t\tif !saveTabs(budget)", "drains.Go(func() {\n\t\tif err := skill.FlushUsage(ctx, dir); err != nil", "drains.Wait()"] },
  { feature: "tl2613 命令行退出刷盘", file: "internal/cli/usage_catalog_lifecycle.go", patterns: ["if err := skill.FlushUsage(ctx, config.StatsDir()); err != nil"] },
  { feature: "tl2613 核验并定位原件", file: "desktop/frontend/src/components/SkillUsageDialog.tsx", patterns: ["candidate.path === item.path", "await app.RevealPath(item.path)"] },
  { feature: "tl2613 技能使用统计入口", file: "desktop/frontend/src/components/CapabilitiesPanel.tsx", patterns: ["<SkillUsageButton key={activeWorkspaceKey} />"] },
  { feature: "tl2557 闲置标签按原离开序号复查", file: "desktop/tab_revisit.go", patterns: ["l.sink.DeferIdleEviction(revision", "leave.retryOnCompletion(a, revision, policy)", "t.RuntimeID == l.runtimeID"] },
  { feature: "tl2557 后台转闲通知", file: "desktop/internal/desktop/tabcore/types.go", patterns: ['snapshot.Phase == "idle" && !snapshot.ActiveWork()', "s.WakeIdleEviction()"] },
  { feature: "tl2557 自动保存完成通知", file: "desktop/tabs.go", patterns: ["sink.WakeIdleEviction()"] },
  { feature: "tl2557 双栏保护和导航后页面回收", file: "desktop/frontend/src/lib/useController.ts", patterns: ["commitSingleSurfaceNavigation(activeTabId)", "id === resolveSecondaryTabId()", "!canReleaseTabState(statesRef.current.get(id))"] },
  { feature: "tl2557 回收保留后台工作和未落盘内容", file: "desktop/frontend/src/lib/tabStateEviction.ts", patterns: ["runtimeStateStore.getLatestSnapshot()", "s.items.length > s.historyPrefixCount"] },
  // ── CSS（auto-merge 静默丢块高发区）──────────────────────────────
  { feature: "任务350 分组层级化 CSS+树（层级≠指挥权）", file: "desktop/frontend/src/styles.css", patterns: [".project-tree__group--nested > .project-tree__group-main", ".project-tree__group-subtree"] },
  { feature: "任务350 层级化纯函数与守卫", file: "desktop/frontend/src/lib/sessionGroupTree.ts", patterns: ["SESSION_GROUP_MAX_DEPTH", "hierarchyMutationIsDisplayOnly", "canNestUnder"] },
  { feature: "任务350 层级化测试", file: "desktop/frontend/src/__tests__/project-tree-group-hierarchy.test.tsx", patterns: ["GUARD 层级≠指挥权: nesting touches nothing but parent", "inherited active count = 1"] },
  { feature: "任务350 后端 parent 校验", file: "desktop/project_tree_organization.go", patterns: ["maxSessionGroupDepth", "validateSessionGroupHierarchy"] },
  { feature: "任务350 locale 三语", file: "desktop/frontend/src/locales/zh.ts", patterns: ["projectTree.nestGroupUnder", "projectTree.moveGroupToTopLevel"] },
  { feature: "任务368 关闭非活跃标签页（策略+菜单+三语）", file: "desktop/frontend/src/lib/tabClosePolicy.ts", patterns: ["selectCloseInactiveIds"] },
  { feature: "任务368 locale", file: "desktop/frontend/src/locales/zh.ts", patterns: ["tabBar.closeInactiveTabs"] },
  // 任务 1002 合入（2026-10-20 合并线）：原第二个 pattern 是 1002 分支的
  // `if !lifecycleNoiseBenign(lifecycle.Phase) {` 写法；1018 × 1002 并集解把判定
  // 归入 switch 的 `case lifecycleNoiseBenign(...)`（语义未变：benign 相位不报
  // 崩溃）。tl2054（20261206）：task-377 门控随删除档整体退役——运行时字段、
  // metrics 门控分支、config 开关三锚一并撤销；本锚只守 lifecycleNoiseBenign
  // 分类器（1018 读后即清判定 + 面呈前清扫共用），锚点随实际形态同步。
  { feature: "任务377/1018 lifecycle 相位分类器（tl2054 门退役后仅存分类器）", file: "desktop/startup_diagnostics.go", patterns: ["lifecycleNoiseBenign"] },
  { feature: "任务377 fatal log 头行（不再 0 字节）", file: "desktop/crash_fatal.go", patterns: ["fatalCrashLogHeaderPrefix", "stripFatalCrashHeader"] },
  { feature: "#9222 项目分组 CSS", file: "desktop/frontend/src/styles.css", patterns: [".project-tree__group", ".project-tree__group-count", ".project-tree__group-caret"] },
  { feature: "#9221 颜色筛选 CSS", file: "desktop/frontend/src/styles.css", patterns: [".project-tree__color-filter", ".project-tree__color-opt", ".project-tree__color-swatch", ".project-tree__action-btn--active"] },
  { feature: "#9221 颜色筛选锚点", file: "desktop/frontend/src/styles.css", patterns: [".project-tree__color-filter {\n  position: relative;"] },
  { feature: "heartbeat 编辑器样式", file: "desktop/frontend/src/custom/features/heartbeat/heartbeat.css", patterns: [".heartbeat-editor__model-override", ".heartbeat-editor__input"] },
  { feature: "tl2554 对话单任务版本校验", file: "desktop/internal/desktop/heartbeat/task_detail.go", patterns: ["update.Revision != detail.Revision || update.ETag != detail.ETag", "e.writeTasks(tasks, snapshot, true, \"conversation-task-edit\")"] },
  { feature: "tl2554 折叠区外回执", file: "desktop/frontend/src/lib/transcriptRows.ts", patterns: ["collectHeartbeatCard(cards ??= new Map(), item)", "current.outsideItems.push({ kind: \"heartbeat\""] },
  { feature: "tl2554 单任务桥接", file: "desktop/frontend/src/custom/features/heartbeat/heartbeat.bridge.ts", patterns: ["app.HeartbeatGetTask(target)", "app.HeartbeatUpdateTask({ target, revision, etag, changes })"] },
  { feature: "任务149 悬停预览富文本卡 CSS", file: "desktop/frontend/src/styles.css", patterns: [".jump-preview-title", ".jump-preview-body", ".jump-preview-tool"] },
  // 任务 674（弹窗折叠/收起 + 发送报告移除 + 一键分析直达）：折叠是 CSS 类切换
  // （DOM 保留），上游 merge 若丢 crash-collapse-toggle/crash-face--collapsed 任一端
  // 折叠即失效；send 的移除与 mock 面保留由 crash-mock/crash-analyze 测试把守。
  { feature: "任务674 折叠机制 CSS（两面共用）", file: "desktop/frontend/src/styles.css", patterns: [".crash-collapse-toggle", ".crash-face--collapsed > :not(.crash-collapse-toggle)", "#crash-overlay.crash-face--collapsed"] },
  { feature: "任务674 折叠/无确认一键分析前端（tl2341 换代：折叠收敛 rtNotice 宿主层，crash.ts 调统一工厂）", file: "desktop/frontend/src/lib/crash.ts", patterns: ["rtNoticeCollapseToggle", "ISSUE_TRACKER_URL", "openIssueTracker", "crash.analyzeCloning"] },
  { feature: "任务674 折叠往返测试", file: "desktop/frontend/src/__tests__/crash-collapse.test.ts", patterns: ["round trip restores identical content", "analyze sits in the old send slot (first action)"] },
  { feature: "任务674 一键分析自动 clone（后端）", file: "desktop/crash_analysis.go", patterns: ["ensureCrashAnalysisSource", "ghCloneArgs", "crashAnalysisSourceDirCandidate"] },
  { feature: "任务674 自动 clone 测试", file: "desktop/crash_analysis_clone_test.go", patterns: ["TestEnsureCrashAnalysisSourceRefusesNonCheckoutDir", "TestGhCloneArgsIsShallowRepoClone"] },

  // ── 前端 TS ─────────────────────────────────────────────────────
  { feature: "task 163 OpenCode Go 用量查询（后端）", file: "desktop/opencode_go_usage.go", patterns: ["isOfficialOpenCodeGoBase", "no-subscription", "Bearer ", "parseOpenCodeGoUsage"] },
  // 任务 800：设置卡明细退役（开关行化），163 前端面拆两处——查询门+明细
  // 渲染整体在侧栏卡（783 建卡，799 加 family 门），设置卡只留开关行；
  // 原 SettingsOpenCodeGoUsageCard.tsx 单锚点（GetOpenCodeGoUsage/
  // opencode-go-usage__row/resetCountdown）随之拆分迁移。
  // tl1487（29fd8079e）：opencodeGoUsage 撤开关（始终打开）——labFlagEnabled
  // 锚点与设置卡 set-seg__btn 分段钮随之失效，换代为撤开关后仍稳定的标识。
  // tl2465（7656545cbe）：设置卡壳 SettingsOpenCodeGoUsageCard.tsx 整体退役
  // （实验室用量监测合并卡移除，用户拍板「无开关壳清理」族）——开关行锚随壳
  // 退役摘除；task163 前端权威位=侧栏卡锚（下条）继续覆盖查询/明细面。
  { feature: "task 163 OpenCode Go 用量明细（前端权威位=侧栏卡；任务 800 迁移）", file: "desktop/frontend/src/components/OpenCodeGoUsageSidebarCard.tsx", patterns: ["GetOpenCodeGoUsage", "plan-usage__row", "resetCountdown", "opencode-go-usage-sidebar"] },
  { feature: "task 287 Plan 用量查询（后端 GLM/Kimi/MiniMax）", file: "desktop/plan_usage.go", patterns: ["GetProviderPlanUsage", "parseZhipuPlanUsage", "parseKimiPlanUsage", "parseMinimaxPlanUsage", "no-key"] },
  { feature: "task 666 Plan 用量跟随当前模型（显示条件=当前模型 plan-capable；多 key 各查各的额度）", file: "desktop/plan_usage.go", patterns: ["activePlanUsageContext", "planUsageTargetForCurrentModel"] },
  { feature: "task 287 Plan 用量显示位（概览卡+statusBar 项+轮询 store）", file: "desktop/frontend/src/store/planUsage.ts", patterns: ["PLAN_USAGE_POLL_MS", "ensurePlanUsagePolling", "usePlanUsageStore"] },
  { feature: "task 287 Plan 用量概览卡", file: "desktop/frontend/src/components/PlanUsageCard.tsx", patterns: ["plan-usage__row", "planFiveHourExhausted", "planUsageNoteText"] },
  { feature: "task 287 statusBar plan 显示项注册", file: "desktop/frontend/src/lib/statusBarItems.ts", patterns: ["\"plan\""] },
  { feature: "task 287 Plan 用量三语", file: "desktop/frontend/src/locales/zh.ts", patterns: ["planUsage.title", "planUsage.exhausted", "status.planLabel"] },
  { feature: "task 280 乐观并行（tl1309 并入 contextGovernance 合并卡成员行，同键取反绑定不变；1134 实验室拆分迁 ExperimentalLabSection）", file: "desktop/frontend/src/components/ExperimentalLabSection.tsx", patterns: ["labLabel(\"optimisticParallel\"", "void apply(() => app.SetOptimisticWrite(on))"] },
  { feature: "task 192 驻留豁免开关（store 策略）", file: "desktop/frontend/src/lib/transcriptStore.ts", patterns: ["setResidentPolicy", "shouldRetainOnSwitch", "ResidentExemptLimit", "noteResidentBudgetOver"] },
  { feature: "#9221 颜色筛选 TSX（筛选控件重构后换代：colorFilter state 过滤 + color-opt 渲染形态，renderColorFilterControl 函数已并入行内）", file: "desktop/frontend/src/components/ProjectTree.tsx", patterns: ["colorFilter", "project-tree__color-opt--on", "colorFilter.includes((node.projectColor || \"\")"] },
  { feature: "#9222 分组 TSX + 持久化（上游等价实现）", file: "desktop/frontend/src/components/ProjectTreeOrganization.tsx", patterns: ["ProjectTreeGroupRows", "useProjectTreeOrganization", "persistSessionGroupCollapsed"] },
  { feature: "#9518 分组计数后端权威（tl1869 换代：badge/迁移框 memberCount 改 inheritedMemberIDs 递归聚合，直直属 topicIds 形态随件退役）", file: "desktop/frontend/src/components/ProjectTreeOrganization.tsx", patterns: ["memberCount", "inheritedMemberIDs(groups, group.id)"] },
  { feature: "projectGroups 存储层", file: "desktop/frontend/src/lib/projectGroups.ts", patterns: ["loadProjectGroupCollapsed", "persistProjectGroupCollapsed", "dropProjectGroupCollapsed"] },
  // #9222 的项目级分组 UI 接线（2026-09-10 恢复）：上游的会话级分组占用了同一渲染位置，
  // 每次 merge 都要确认这四处调用点还在，而不是被上游实现悄悄顶掉。
  { feature: "#9222 项目分组 UI 接线", file: "desktop/frontend/src/components/ProjectTree.tsx", patterns: ["addProjectGroup", "groupForProjectRoot", "NewGroupPanel", "MoveToGroupPanel", "projectGroup.createNew"] },
  // 任务 186：内置 root（global-workspace / 会话目录 / projects 容器）不是项目。
  // 白名单是「读写收口 + 打开路径 scope 归 Global + 前端渲染兜底」三道闸，
  // 上游 merge 丢掉任何一道都会让幽灵节点复活或会话失联，故逐文件登记。
  { feature: "任务186 内置 root 白名单与 scope 归一", file: "desktop/builtin_roots.go", patterns: ["func builtinWorkspaceRoots", "func isBuiltinWorkspaceRoot", "func stripBuiltinProjects", "func normalizeWorkspaceScope"] },
  { feature: "任务186 项目表读写剥离（load/update 收口）", file: "desktop/tabs.go", patterns: ["stripBuiltinProjects(applyProjectOrganization(f, organization))", "saveProjectsFile(stripBuiltinProjects(f))", "normalizeWorkspaceScope(scope, workspaceRoot)"] },
  { feature: "任务186 注册表/工作区指针拒绝内置 root", file: "desktop/project_root_registration.go", patterns: ["isBuiltinWorkspaceRoot(workspaceRoot)"] },
  { feature: "任务186 工作区指针双向忽略内置 root", file: "desktop/workspace.go", patterns: ["isBuiltinWorkspaceRoot(dir)", "isBuiltinWorkspaceRoot(ws)"] },
  { feature: "任务186 恢复标签页 scope 归一", file: "desktop/app_tabs.go", patterns: ["normalizeWorkspaceScope(entry.Scope, entry.WorkspaceRoot)"] },
  { feature: "任务186 前端渲染兜底过滤", file: "desktop/frontend/src/lib/projectTreePresentation.ts", patterns: ["projectTreeWithoutBuiltinWorkspaceNodes"] },
  { feature: "任务186 快照过滤接线", file: "desktop/frontend/src/components/ProjectTree.tsx", patterns: ["projectTreeWithoutBuiltinWorkspaceNodes(asArray(snapshot.projects))"] },
  { feature: "#9580 草稿持久化存储层", file: "desktop/frontend/src/lib/composerDraftPersistence.ts", patterns: ["composer:drafts:v1", "pagehide", "MAX_PERSISTED_BYTES"] },
  { feature: "task 369 选区快捷操作 one-shot 通道", file: "internal/control/side_query.go", patterns: ["func (c *Controller) SideQuery(", "sideQueryMaxTextRunes", "boundedllm.Call"] },
  { feature: "task 369 选区快捷操作前端（开关两态+结果卡）", file: "desktop/frontend/src/components/TranscriptSelectionMenu.tsx", patterns: ["quickActionsEnabled", "transcript-selection-result-card", "runQuickAction"] },
  // tl2053 B2：task 369 桥接线锚随撤开关退役（setSelectionActionsEnabled
  // 与 store 模块已删）；换代为草稿持久化恒开锚（同模块存活的存活面）+
  // 选区菜单恒开锚。
  { feature: "tl2053 B2 草稿持久化恒开（composerDraftPersistence 无 gate）", file: "desktop/frontend/src/lib/composerDraftPersistence.ts", patterns: ["export function loadPersistedComposerDraft", "export function persistComposerDraft"] },
  { feature: "tl2053 B2 选区快捷操作恒开（TranscriptSelectionMenu 无门）", file: "desktop/frontend/src/components/TranscriptSelectionMenu.tsx", patterns: ["const quickActionsEnabled = true"] },
  // 任务514（选区开关"开不了"修复）：369 把渲染行写进 [desktop] 段而字段在
  // Agent struct，读回即丢（开关弹回关）；启动快照又缺字段（重启即失效）。
  // 三处锚定防上游合并静默回退，段落归属由 internal/config 往返测试把守。
  // tl2053 B2（用户图6）：任务514 选区开关随「输入与选区」页整页移除退役——
  // 原「渲染行落 [agent] 段」三锚（render/settings_app/reasoning_display）随键
  // 退役；换代为退役钉（task514 掉行测试在位=退役形态被守护，重加链即红）。
  // 任务461 P1（收件箱锁挂起修复）：filelock.go 与上游共享，合并可能静默回退
  // 无界等待；锚定默认上限常量与 ctx.Done 分支（终止 ≤1s 的实现载体）。
  { feature: "任务461 锁等待一律有界+取消即时生效", file: "internal/filelock/filelock.go", patterns: ["DefaultWaitTimeout", "case <-ctx.Done():"] },
  { feature: "任务461 收件箱锁 5s 外部超时（内层 ≤5s）", file: "internal/collabinbox/collabinbox.go", patterns: ["lockWaitTimeout", "AcquireWithExternalTimeout"] },
  // 任务474（X8 方案 B）：filelock 固定 20ms 轮询升级为阶梯退避+抖动+预算自适应
  // 封顶；锚定阶梯函数、预算自适应除数与抖动源，合并静默回退固定轮询时报警。
  { feature: "任务474 锁等待阶梯退避+抖动（预算自适应封顶）", file: "internal/filelock/filelock.go", patterns: ["backoffBase", "backoffBudgetDivisor", "jitterNext"] },
  // 任务511 复发断根（2026-10-07）：stale 锁持有者诊断自动回收——holder 侧车
  // 指认死进程即清（防误杀：pid 存活/不可解析绝不清），OS 锁随进程死亡由内核
  // 回收，本机制只治理诊断文件；面板读取两级 INFO 留痕堵静默通道；History
  // 最后一个静默空分支诚实化。逐机制锚定，merge 丢任一半边即报警。
  { feature: "任务511 复发 pid 存活叶子包（零依赖，解 config→sessioncollab 环）", file: "internal/baseproc/pidalive/pidalive.go", patterns: ["func ParseHolderPid"] },
  { feature: "任务511 复发 pid 存活平台实现", file: "internal/baseproc/pidalive/pidalive_windows.go", patterns: ["func Alive"] },
  { feature: "任务511 复发 inbox 锁 stale 侧车回收（防误杀契约）", file: "internal/collabinbox/stale_holder.go", patterns: ["clearStaleHolderIfDead", "pidalive.Alive", "never guess"] },
  { feature: "任务511 复发 mail 锁 stale 侧车回收（同契约孪生）", file: "internal/sessioncollab/sessioncollab.go", patterns: ["clearStaleHolderIfDead", "stale lock holder sidecar cleared"] },
  { feature: "任务511 复发 面板读取 INFO 留痕（静默通道哨兵）", file: "internal/collabinbox/collabinbox.go", patterns: ["collab inbox: panel read"] },
  { feature: "任务511 复发 ListCollabMail 入口 INFO", file: "desktop/internal/desktop/collab/collab_inbox_app.go", patterns: ["collab inbox: ListCollabMail"] },
  { feature: "任务511 复发 History ReadDir 静默空分支诚实化（degraded 非 nil,false）", file: "internal/sessioncollab/sessioncollab.go", patterns: ["cannot list the mail directory", "listDirOrDefault"] },
  // 任务587（收件箱面板「后端正常前端空」断裂，2026-10-07）：失败/读取中与健康空
  // 三态分离 + catch 全链路上报 + 失败退避自动恢复，均为前端面行为修复——merge
  // 静默回退任一半边，「失败冒充暂无信件」即复发，逐条锚定。
  { feature: "任务587 面板失败态与空态分离（错误块/重试/读取中，禁冒充暂无信件）", file: "desktop/frontend/src/components/CollabInboxPanel.tsx", patterns: ["collab-inbox-panel__error", "collabInbox.retry", "collabInbox.loading"] },
  { feature: "任务587 失败退避自动恢复刷新（网关重连无需重开面板）", file: "desktop/frontend/src/components/CollabInboxPanel.tsx", patterns: ["collabInboxRetryDelaysMs", "scheduleRetry"] },
  { feature: "任务587 前端日志本地兜底（console+ring buffer，网关断连不静默）", file: "desktop/frontend/src/lib/frontendLog.ts", patterns: ["drainFrontendLogRing", "RING_MAX"] },
  // 任务620（UI 三小修）：立即清理按钮与子代理标签移墙均为 fork 侧接缝，
  // 上游无此面，合并静默回退即丢功能，逐条锚定。
  { feature: "任务620 收件箱立即清理（按钮直通 ApplyRetention，免 511 节流，回传新快照）", file: "desktop/internal/desktop/collab/collab_inbox_app.go", patterns: ["func CleanNow(", "ApplyRetention(collabInboxCtx())"], note: "tl2009: 方法体下沉包函数 CleanNow(viewer)，main 留壳" },
  // tl2053 B1（用户图4）：子代理面板撤开关恒开——前置置灰联动闸随双态退役；
  // 显隐墙行锚保留（标签显隐仍听侧栏墙），联动闸模式锚撤销。
  { feature: "任务620/tl2053 B1 子代理标签显隐移侧栏增强墙（面板恒开，墙行保留）", file: "desktop/frontend/src/components/ExperimentalLabSection.tsx", patterns: ["[\"subagents\", \"workspace.subagentsTab\"]"] },
  // 任务649（收件箱改进包）：分段控件上移+胶囊分段 / 收发双方标签词 / 行 hover
  // 均为 fork 侧 UI 面，合并静默回退即复发「交付了但看不见」，逐条锚定。
  { feature: "任务649 排序/视图分段控件（716 定稿重排后落位视图工具条行，原头行 actions 容器拆解；649① 语义保留）", file: "desktop/frontend/src/components/CollabInboxPanel.tsx", patterns: ["collab-inbox-panel__toolbar", "collab-inbox-panel__ordertoggle", "collab-inbox-panel__viewtoggle", "collabInbox.viewGroup"] },
  { feature: "任务649 胶囊分段样式（999px 拼合 + accent-soft 激活）", file: "desktop/frontend/src/styles.css", patterns: [".collab-inbox-panel__ordertoggle,\n.collab-inbox-panel__viewtoggle", "border-radius: 999px;"] },
  { feature: "任务649 收发双方标签词（列表行 routelabel + 下拉 filterwrap）", file: "desktop/frontend/src/styles.css", patterns: [".collab-inbox-panel__routelabel", ".collab-inbox-panel__filterwrap"] },
  { feature: "任务649 行 hover 高亮（620 件1 遗漏的行级规则）", file: "desktop/frontend/src/styles.css", patterns: [".collab-inbox-panel__row:hover {\n  border-color: var(--button-border-hover);\n  background: var(--button-bg-hover);\n}"] },
  // 任务461 P8（收件箱重入污染）：投递层幂等与消费层折叠均为 fork 侧行为修复，
  // 与上游共享文件可能被合并静默回退，逐条锚定。
  { feature: "任务461-P8 投递层重发幂等（同 from+to+内容窗内返原 id）", file: "internal/sessioncollab/sessioncollab.go", patterns: ["dedupeResend", "resendDedupWindowDefault", "resendDedupWindowSystem"] },
  { feature: "任务461-P8 同内容折叠+批量已读（DuplicateCount/MarkRead）", file: "internal/collabinbox/collabinbox.go", patterns: ["DuplicateCount", "func (s *Store) MarkRead(", "duplicateFoldWindow"] },
  { feature: "任务461-P8 面板折叠徽标+全部已读接线", file: "desktop/frontend/src/components/CollabInboxPanel.tsx", patterns: ["duplicateCount", "MarkCollabMailRead"] },
  { feature: "任务461-P10 幂等冲突判为重复已送达（不回错误不断根重投）", file: "desktop/internal/desktop/session/collab_delivery_core.go", patterns: ["ErrCollabDuplicateDelivery", "CollabAdmissionErr"], anchorNote: "tl2011 波C1 投递纯核出包（导出名换代）" },
  // 任务548（跨会话投递链 P0 修复，2026-10-07）：源头拒发与死信可达均为 fork
  // 侧行为修复且与上游共享文件——merge 丢任一半边会复发「SEEN 但没做」事故
  //（hop>0 无父 threadId 的消息被溯源门静默丢弃，拒收还结算 seen，失败信号不可达）。
  { feature: "任务548 P0-1 投递层源头拒发（hop>0 无父 threadId 写前即拒）", file: "internal/sessioncollab/sessioncollab.go", patterns: ["ErrHopWithoutParentThread", "hop=%d claimed but threadId does not name a parent"] },
  { feature: "任务548 P0-1 工具面预校验（发送前拒绝，模型可自纠重发）", file: "internal/agent/session_collab_tools.go", patterns: ["p.Hop > 0 && !isReply", "hop=%d 需要可解析的父 thread_id"] },
  { feature: "任务548 P0-2 死信通知新链形态（必过发送方溯源门）", file: "desktop/session_collab_delivery.go", patterns: ["任务548 P0-2（死信可达）", "死信信号在一切拒收场景下可达"] },
  // 任务461-P16（0119「ask 不弹窗+终止无效」）：P7 三级终止 × ask 等待的交叉
  // 回归钉——终止第一击必须打断 ask 等待并撤下挂起问题，丢了即现场复发。
  { feature: "任务461-P16 P7×ask 交叉钉（终止打断 ask 等待+撤僵尸卡片）", file: "internal/control/stop_escalation_ask_test.go", patterns: ["TestCancelStopInterruptsAskWait", "TestCancelStopInterruptsQueuedAsk"] },
  // 任务461-P16 投递链打点：三症状（ask 弹窗延迟/不弹/用户消息不渲染）共用
  // 后端→webview 单通道；锚定 emittedAt 锚点、队列积压告警与前端收据/挂载行。
  { feature: "任务461-P16 wire emittedAt 锚点（量化 emit→前端收到延迟；tl2010e 随类型面迁 tabcore 换代）", file: "desktop/internal/desktop/tabcore/types.go", patterns: ["EmittedAt int64 `json:\"emittedAt,omitempty\"`", "EmittedAt:         time.Now().UnixMilli()"] },
  { feature: "任务461-P16 发射队列积压告警（一次拥塞一报；tl2010e 随类型面迁 tabcore 换代）", file: "desktop/internal/desktop/tabcore/types.go", patterns: ["RuntimeEventLagWarnThreshold", "runtime event lagged in the webview emit queue"] },
  { feature: "任务461-P16 前端收据+挂载打点（ask received / card mounted）", file: "desktop/frontend/src/lib/useController.ts", patterns: ["reportAskPanelReceipt", "describeAskReceipt", "ask received"] },
  { feature: "任务461-P16 AskCard 挂载打点", file: "desktop/frontend/src/components/AskCard.tsx", patterns: ["ask card mounted"] },
  // 任务439（zcode 任务总线内置化）门禁锚点已随 tl-1048 退役同批移除
  //（2026-10-26 合入 c215a0c4e 删实现，本表 7 条 439 项漏清致门禁预存红，
  // tl-1048 补差量清除）；总线终态=servepool 18789 网关挂 /mcp（tl 1182），
  // busmcp 面的锚点由 internal/servepool/gateway_bus_test.go 把守，不在本表。
  { feature: "任务461-P11 读路径降级直读+共享锁短预算", file: "internal/collabinbox/collabinbox.go", patterns: ["lockRead", "readLockWaitTimeout", "Degraded"] },
  { feature: "任务511 History 锁繁忙降级（Warn+Degraded 贯穿到快照）", file: "internal/sessioncollab/sessioncollab.go", patterns: ["degraded history read (lock busy)", "last_holder", "wait_ms"] },
  { feature: "任务511 快照降级传递（mail 锁繁忙 ≠ 暂无信件）", file: "internal/collabinbox/collabinbox.go", patterns: ["idx.degraded"] },
  { feature: "任务511 sweep 节流闸（面板读不再每次全库重写）", file: "internal/collabinbox/collabinbox.go", patterns: ["sweepThrottleWindow", "func (s *Store) sweepDue("] },
  { feature: "任务511 面板降级提示（锁繁忙 ≠ 暂无信件）", file: "desktop/frontend/src/components/CollabInboxPanel.tsx", patterns: ["collabInbox.degraded", "collab-inbox-panel__empty--degraded"] },
  { feature: "任务511 降级提示三语 locale", file: "desktop/frontend/src/locales/zh.ts", patterns: ["collabInbox.degraded"] },
  { feature: "任务461-P13② 上下文增幅观测告警（维护间隔跳变有日志诊断入口）", file: "internal/agent/context_manager.go", patterns: ["observeContextGrowth", "contextGrowthWarnRatio"] },
  { feature: "任务461-P13③ task309 幂等默认开（Default 钉 true，显式 false 仍可关）", file: "internal/config/config.go", patterns: ["SessionCollabMailIdempotentDefault: true"] },
  // 任务 90 链拼接：promote 时把落败链（当前 main）中 winner 缺失的头部 graft 到新主线。
  // 三个锚点按「顺序」登记——gap 在 rename 前算、graft 在侧车搬移后写、事件日志随即折叠；
  // 顺序错位造成的失败是静默的（文件对而读回旧），所以这里锁的是调用形状，不只是符号名。
  { feature: "任务 90 链拼接接线（顺序敏感）", file: "internal/agent/recovery_consolidate.go", patterns: [
    "SessionContentPrefixGap(winnerPath, mainPath)",
    "graftPrefixOntoLines(splitTranscriptLines(current), gap.Messages)",
    "compactSessionEventLog(mainPath, mergedMsgs, digest, legacyMeta.Revision, \"promote-prefix-graft\")",
    "report.Prefixed = grafted",
  ] },
  { feature: "任务 90 前缀缺口算法 + turn 对齐", file: "internal/agent/recovery_prefix_gap.go", patterns: [
    "func prefixGapForMessages(",
    "func SessionContentPrefixGap(",
    "return m.Role == provider.RoleUser && m.Origin != provider.MessageOriginHost",
  ] },
  { feature: "任务 90 graft 只增不改（既有行逐字保留）", file: "internal/agent/recovery_prefix_graft.go", patterns: [
    "func graftPrefixOntoLines(",
    "func leadingSystemLineCount(",
    "transcript head is not readable",
  ] },
  // parked: fork 分支不含该实现（1f8c3fe50 对齐时移除 / 上游另有设计）
  // { feature: "#9565 live footer 上游语义（#9579 尾部预算已有意还原）", file: "desktop/frontend/src/lib/transcriptLiveTurn.ts", patterns: ["slice(userIndex + 1)", "liveRows"] },
  { feature: "#9082 会话要点提取", file: "internal/agent/session_extract.go", patterns: ["chunkedFoldSummary", "splitExtractChunks", "extractChunkOverlapBytes"] },
  { feature: "#9082 /extract 回退摘要", file: "internal/control/controller.go", patterns: ["chunkedFoldSummary"] },
  // parked: fork 分支不含该实现（1f8c3fe50 对齐时移除 / 上游另有设计）
  // { feature: "#9601 验收框 parked 消费", file: "desktop/frontend/src/lib/useController.ts", patterns: ["parkedDelivery", "parkedConsumed"] },
  { feature: "会话分组折叠持久化", file: "desktop/frontend/src/components/ProjectTreeOrganization.tsx", patterns: ["loadSessionGroupCollapsed", "persistSessionGroupCollapsed"] },
  // 任务 169：分组头拖拽手柄（任务 50 桌面可用性补齐）。手柄 span + 立即进入
  // 拖拽状态机的 beginGroupDrag 是纯前端交互，上游合并时最容易被同名重构顶掉，
  // 锚定渲染形状与入口函数；hover 显隐是 CSS 契约，单独锁样式规则。
  { feature: "任务169 分组头拖拽手柄（TSX）", file: "desktop/frontend/src/components/ProjectTreeOrganization.tsx", patterns: ['className="project-tree__group-drag"', "beginGroupDrag"] },
  { feature: "任务169 分组头拖拽手柄（hover 显隐 CSS）", file: "desktop/frontend/src/styles.css", patterns: [".project-tree__group-main:hover .project-tree__group-drag", ".project-tree__group-main--dragging .project-tree__group-drag"] },
  { feature: "#9580 草稿 v2 接入", file: "desktop/frontend/src/components/Composer.tsx", patterns: ["loadPersistedComposerDraft", "persistComposerDraft", "persisted.pastedBlocks.map"] },
  // parked: fork 分支不含该实现（1f8c3fe50 对齐时移除 / 上游另有设计）
  // { feature: "#9570 Markdown 门控放宽", file: "desktop/frontend/src/components/MarkdownHistory.tsx", patterns: ["markerInView", "MARKDOWN_TAIL_BLOCKS) {"] },
  { feature: "#9567 接管钉尾（已按上游 kernel 适配）", file: "desktop/frontend/src/components/Transcript.tsx", patterns: ["Fork (#9567)", "setScrollMode(\"tail-follow\")"] },
  // tl1928-live3 换代：字面量 "tok/s" 移入 lib/subagentLiveStream.ts（formatSubagentTps），
  // ToolCard 只剩消费点（import+调用+chip className）——锚随实际形态同步（任务 1002/1831 措辞换代先例）。
  { feature: "#9521 TPS chip", file: "desktop/frontend/src/components/ToolCard.tsx", patterns: ["formatSubagentTps", "tool__subagent-chip"] },
  { feature: "#9521 TPS 状态字段", file: "desktop/frontend/src/lib/useController.ts", patterns: ["tokensPerSec"] },
  // 任务 556：压缩实时读数（meter/事件/前端渲染三段都锁——历史教训：#9082 的
  // CompactionProgress 发射器在 session_extract.go 迁址重构中被静默丢成 nil
  // 回调，前端读数卡死为静态「压缩中」数月无人察觉，故逐文件登记）。
  { feature: "任务556 压缩实时读数 meter（后端）", file: "internal/agent/compact_live.go", patterns: ["compactionLiveMeter", "compactionLiveEmitInterval", "emitCompactionLiveProgress"] },
  { feature: "任务556 摘要流挂点", file: "internal/agent/compact.go", patterns: ["compactionLiveAddOutput"] },
  { feature: "任务556 压缩窗口 begin/stop + 折叠进度回调", file: "internal/agent/compact_projection.go", patterns: ["compactionLiveBegin(trigger,", "compactionLiveFoldProgress(done, total)"] },
  { feature: "任务556 折叠片段完成计数（report(false) 补齐）", file: "internal/agent/session_extract.go", patterns: ["report(false)"] },
  { feature: "任务556 wire 字段", file: "internal/eventwire/wire.go", patterns: ["TokensPerSec int `json:\"tokensPerSec,omitempty\"`"] },
  { feature: "任务556 前端 reducer", file: "desktop/frontend/src/lib/useController.ts", patterns: ["case \"compaction_progress\":"] },
  { feature: "任务556 折叠头读数（973 起改走共享 helper）", file: "desktop/frontend/src/components/ProcessFoldHeader.tsx", patterns: ["compactionLiveReadout"] },
  { feature: "任务556 三语", file: "desktop/frontend/src/locales/zh.ts", patterns: ["compaction.liveReadout"] },
  // 任务 973：pending 压缩卡实时读数——读数格式化收口到共享 helper（折叠头与
  // 压缩卡两处共用），startedAt 戳由 reducer 在 compaction_started 打（重试复用
  // 卡时刷新）。helper 被删/内联回组件、或卡面读数被还原成静态文案时，这里报警。
  { feature: "任务973 读数共享 helper", file: "desktop/frontend/src/lib/compactionLive.ts", patterns: ["compactionLiveReadout", "formatElapsedShort"] },
  { feature: "任务973 压缩卡读数接入", file: "desktop/frontend/src/components/TranscriptCards.tsx", patterns: ["compactionLiveReadout"] },
  // tl2126 Q2 重构随件（包146）→tl2146 墙钟锚随件（包147 二度漂移）：started
  // reducer 两路戳后追 createdAt 双戳（墙钟锚只加不改）——字面漂移功能不变
  // （新卡 2980 重戳、重试复用 2959 重戳、fill 保留 cur.startedAt 不重戳）。
  { feature: "任务973 reducer startedAt 戳（新卡+重试复用卡）", file: "desktop/frontend/src/lib/useController.ts", patterns: [": {}), startedAt: Date.now(), createdAt: Date.now(), pass }", "startedAt: Date.now(), createdAt: Date.now(), pass, interimSummary: undefined"] },
  { feature: "#9468 reload fallback", file: "desktop/frontend/src/lib/useController.ts", patterns: ["loadOlderHistory"] },
  // 任务533（wt-533-panel-ux，2026-10-07）：前台子代理/组卡的结果事件即权威
  // 终态——终态进度事件丢失/乱序时卡片不再永久挂「运行中」；后台
  // run_in_background 派发仍只由终态进度结算（规则分叉见
  // isBackgroundSubagentDispatch）。上游无此分叉，merge 顶掉时无编译错误、
  // 只有完成态显示退化，故钉符号+语义注释锚。
  { feature: "533 前台子代理结果权威结算（丢终态不挂运行中）", file: "desktop/frontend/src/lib/useController.ts", patterns: ["isBackgroundSubagentDispatch", "任务 533: the completed-children-stuck-in-running"] },
  // 任务 160：顶部上滚加载更早 + 「加载更早」按钮都是 fork 独有交互（上游已改为纯按钮
  // 驱动，无同类实现），且滚动触发受 experimental_auto_load_older 开关门控——整段被上游
  // 版顶掉时不会有冲突标记，故登记语义锚点（含开关参数名与顶部守卫常量）。
  // 448：半径常量 HISTORY_TOP_GUARD_PX 已并入共享的 olderHistoryTriggerPx（两视口预取），
  // 锚点随之换锁 —— 保住的是"开关门控 + 顶部上滚触发"这个特征，不是那个字面量。
  { feature: "任务160 顶部上滚加载更早（开关门控）", file: "desktop/frontend/src/lib/useTranscriptKernel.ts", patterns: ["autoLoadOlderAtTop", "olderHistoryTriggerPx(element.clientHeight)", "requestOlderAtTop"] },
  { feature: "任务160 加载更早按钮", file: "desktop/frontend/src/components/TranscriptViewport.tsx", patterns: ["chat-older", "showLoadOlder"] },
  // 288：tab/项目分组/会话三处右键菜单「全部已读」。readActivity 存取收口在
  // lib/readActivity.ts（ProjectTree 之外 TabBar 也写同一份存档），三处菜单接线
  // 各登记符号锚点——上游未实现该交互，合并丢块时只有运行时缺菜单、无编译错误。
  { feature: "288 全部已读（readActivity 存储层）", file: "desktop/frontend/src/lib/readActivity.ts", patterns: ["READ_ACTIVITY_STORAGE_KEY", "READ_ACTIVITY_CHANGED_EVENT", "markReadKeysRead", "persistReadActivity", "readActivityKeysInSubtree"] },
  { feature: "288 全部已读（tab/项目分组/会话菜单接线）", file: "desktop/frontend/src/components/ProjectTree.tsx", patterns: ["markAllRead", "readActivityKeysInScope", "readActivityKeysInSubtree", "READ_ACTIVITY_CHANGED_EVENT", "onMarkAllRead"] },
  { feature: "288 全部已读（tab 菜单）", file: "desktop/frontend/src/components/TabBar.tsx", patterns: ["markTabsAllRead", "mark-all-read"] },
  // 任务 149：预览卡是 fork 独有交互（上游 jump 预览只有一行纯文本），内容结构
  // （粗体标题/多行正文/工具标记）与贴边翻转都在 fork 侧，整块被顶掉不会有冲突标记。
  { feature: "任务149 悬停预览富文本卡 TSX", file: "desktop/frontend/src/components/QuestionJumpBar.tsx", patterns: ["jump-preview-title", "jump-preview-tool", "jumpPreviewPlacement", "data-flip"] },
  { feature: "任务149 预览内容/翻转纯函数", file: "desktop/frontend/src/lib/jumpPreview.ts", patterns: ["buildJumpPreviewContent", "jumpPreviewPlacement", "JUMP_PREVIEW_MAX_TOOLS"] },

  // ── Go 后端 ─────────────────────────────────────────────────────
  // 任务 470：data-URL 图片被端点拒收的诊断链。openai client 在 400 时凭
  // 「请求含内联图」这一请求侧事实给 APIError 追加可操作提示（响应体从不点名
  // 图片），上游 merge 若拆掉任一环都会让 mimo 类端点的图片失败回到哑 400。
  { feature: "任务470 内联图拒收诊断（APIError.Hint + 注解器）", file: "internal/provider/image_rejection.go", patterns: ["func AnnotateInlineImageRejection", "vision = false", "image-understanding"] },
  { feature: "任务470 APIError.Hint 渲染", file: "internal/provider/retry.go", patterns: ["Hint                string", "if e.Hint != \"\" {"] },
  { feature: "任务470 openai 接线+请求侧判定", file: "internal/provider/openai/openai.go", patterns: ["AnnotateInlineImageRejection", "func requestHasInlineDataImages"] },
  { feature: "任务470 注解器测试", file: "internal/provider/image_rejection_test.go", patterns: ["TestAnnotateInlineImageRejection"] },
  { feature: "任务470 openai 集成测试", file: "internal/provider/openai/image_rejection_test.go", patterns: ["TestStreamAnnotatesInlineImageRejection", "TestRequestHasInlineDataImages"] },
  // tl1587（f2307847a）把 safe 上限调用重写为 boundedSummaryPrefixEnd（分段预算收紧，
  // 段内装不下回退 safe 上限），机制语义未变：锚点随实际形态同步（任务 1002 改锚先例）。
  // tl1719（4f23aadec3，trigger-labels）把 manual 类判据归一为 IsManualClassTrigger（ui/slash/serve
  // 入口标签进 trigger 串，13 处 manual 类分支同步）——锚点随判据换代，#9572 语义本体未变。
  // tl1889（20261130 用户拍板）：fold 侧 1/4 段预算退役——boundedSummaryPrefixEnd 调用
  // 换代为 maximumSafeSummaryPrefixEnd（#9572 safe 预算保留，segment 分支只留分块恢复道）；
  // 锚随调用形态同步，#9572「摘要安全前缀」语义本体未变。
  { feature: "#9572 摘要安全前缀", file: "internal/agent/compact_projection.go", patterns: ["req.mustFree || !IsManualClassTrigger(trigger)", "maximumSafeSummaryPrefixEnd"] },
  // parked: fork 分支不含该实现（1f8c3fe50 对齐时移除 / 上游另有设计）
  // { feature: "#9572 Unknown 网关回退", file: "internal/agent/compact_projection.go", patterns: ["a.lastAdmission().ObservedWindow > 0 || a.contextWindow > 0"] },
  // parked: fork 分支不含该实现（1f8c3fe50 对齐时移除 / 上游另有设计）
  // { feature: "#9592 P0 只读/管理豁免", file: "internal/agent/tool_write_coordination.go", patterns: ["!plan.effects.WorkspaceMutation && !parentWriteGuardTarget(plan.runTool.Name())"] },
  { feature: "#9592 P2 hook 声明", file: "internal/hook/hook.go", patterns: ["MutatesWorkspace *bool"] },
  { feature: "#9592 P2 细化判定", file: "internal/hook/runner.go", patterns: ["h.MutatesWorkspace != nil && !*h.MutatesWorkspace"] },
  { feature: "#9070 heartbeat 模型覆盖", file: "desktop/internal/desktop/heartbeat/engine.go", patterns: ["ModelRef", "e.host.SetModelForTab(tabID, ref)"], fix: "tl2009" },
  // parked: fork 分支不含该实现（1f8c3fe50 对齐时移除 / 上游另有设计）
  // { feature: "#9522 P1 预览入 job buffer", file: "internal/agent/subagent_progress.go", patterns: ["attachJobOutput", "writeJobPreview"] },
  { feature: "#9522 P1 完成摘要", file: "internal/jobs/result_digest.go", patterns: ["resultDigestOf"] },
  // parked: fork 分支不含该实现（1f8c3fe50 对齐时移除 / 上游另有设计）
  // { feature: "#9522 P2 task_id 续跑/引导", file: "internal/agent/task.go", patterns: ["steerBackgroundTask", "steerSlots", "subagentSteerHookFromContext"] },
  // tl1912 恢复 #9521 TPS 采样（3s 滑动窗口 + >300ms 停顿剔除 + rune SSOT + SetJobRate 通道）。
  { feature: "#9521 / tl1912 TPS 采样", file: "internal/agent/subagent_progress.go", patterns: ["progressRateSampler", "TokensPerSec"] },
  // tl1831 把占用率行/85% 升级句改中文短句（标签 context-state 与开关逻辑不变），
  // 机制未变仅措辞换代：锚点随实际形态同步（任务 1002 改锚先例）。
  { feature: "#9520 上下文预算行 + 任务 99 窗口状态措辞", file: "internal/agent/context_budget_block.go", patterns: ["context-state", "上下文 %dk/%dk", "上下文接近上限"] },
  { feature: "#9520 系统提示契约", file: "internal/config/config.go", patterns: ["ContextManagementPolicy"] },
  // 20261002 提示词三项补充（调研报告 §4.1，wt-zcode-prompt）：沟通段/忠实汇报/
  // 记忆写作指南。锚点选提示词正文语义句与符号（非注释），防止上游 merge
  // 静默顶掉政策文本或把 appendCorePolicies 接线拆掉。
  { feature: "20261002 提示词沟通段+忠实汇报", file: "internal/config/config.go", patterns: ["UserCommunicationPolicy", "with no tool calls after", "Report outcomes faithfully"] },
  { feature: "20261002 核心政策接线含沟通段", file: "internal/boot/prompt_policy.go", patterns: ["config.UserCommunicationPolicy", "config.CompletionReportPolicy"] },
  { feature: "20261002 记忆写作质量指南", file: "internal/memory/memory.go", patterns: ["instead of creating a near-duplicate", "not derivable from the code or git history"] },
  // 20261002 G1+G5 提示词补充（细节差距调研 §2，wt-zcode-prompt）。锚点选
  // 两段新增正文语义句，防止上游 merge 静默顶掉例外/外发条款。
  { feature: "20261002 自主性提问例外(G1)", file: "internal/config/config.go", patterns: ["the deliverable is your assessment", "Don't apply a fix until they ask for one"] },
  { feature: "20261002 外发动作三语义(G5)", file: "internal/config/config.go", patterns: ["approval in one context does not extend to the next", "cached or indexed even after deletion"] },
  // parked: fork 分支不含该实现（1f8c3fe50 对齐时移除 / 上游另有设计）
  // { feature: "#9526 task 后台引导", file: "internal/agent/task.go", patterns: ["Do not sleep or poll for progress"] },
  { feature: "#9566 截断参数修复", file: "internal/agent/run_loop.go", patterns: ["repairTruncatedToolCallArgs"] },
  { feature: "#9564 kill_shell 非变更分类", file: "internal/evidence/classify_profile.go", patterns: ["kill_shell"] },
  { feature: "写协调体系 #9111", file: "internal/agent/tool_write_coordination.go", patterns: ["parentWriteGuardTarget", "reserveCoordinatedParentWrite"] },
  { feature: "乐观写 #9213", file: "internal/agent/tool_write_coordination.go", patterns: ["optimisticWrite"] },
  { feature: "任务575 bash 重命令白名单表", file: "internal/agent/bash_heavy_commands.go", patterns: ["bashHeavyWholeToolHeads", "bashHeavySubcommandHeads", "bashHeavyWriteCommand"] },
  { feature: "任务575 乐观分支重命令取写租约", file: "internal/agent/tool_write_coordination.go", patterns: ["bashHeavyGuard && bashHeavyWriteCommand(plan.runTool.Name(), plan.runArgs)"] },
  { feature: "任务575 config 开关（默认关）", file: "internal/config/config.go", patterns: ["experimental_bash_heavy_guard"] },
  // 任务573（并行 writer 只读 bash 回退，2026-10-08）：Windows 无 OS bash sandbox
  // ⇒ BindWritePaths keepBash=false ⇒ 显式 write_paths 的子代理 bash 被整体移除。
  // 回退 = 开关开启时以 readOnlyBash 包裸 bash 重新注入（分类器为主墙，注入点在
  // BindChildWriteRoots 前使写根重绑仍生效）。逐机制锚定：config 开关 / 注入门+
  // 注入调用 / 裸 bash 解包（重绑面）/ boot 接线 / 两态+写拦截测试。少任何一环，
  // 开关要么失效要么退回「bash 整体缺席」。
  { feature: "任务573 config 开关（默认关）", file: "internal/config/config.go", patterns: ["experimental_parallel_writer_readonly_bash"] },
  { feature: "任务573 被丢 bash 的只读回退注入（门控+readOnlyBash 复用）", file: "internal/agent/write_access.go", patterns: ["t.parallelWriterReadOnlyBash && hadBash && slices.Contains(removed, \"bash\")", "reg.Add(readOnlyBash{inner: droppedBash})"] },
  { feature: "任务573 裸 bash 解包（注入包最内层，OS 写根重绑面保持）", file: "internal/agent/write_access.go", patterns: ["func unwrapBashTool", "return fb.inner, true"] },
  { feature: "任务573 boot 接线（唯一生产构造点）", file: "internal/boot/boot.go", patterns: ["WithParallelWriterReadOnlyBash(cfg.Sandbox.ExperimentalParallelWriterReadOnlyBash)"] },
  { feature: "任务573 验收测试（两态+写拦截+sandbox 象限不降级）", file: "internal/agent/write_access_readonly_bash_test.go", patterns: ["TestParallelWriterReadOnlyBashFallbackGatesCommands", "TestParallelWriterReadOnlyBashOffKeepsCurrentShape", "TestParallelWriterReadOnlyBashNotAppliedWhenSandboxRebinds"] },

  // ── 副本预览与切换链路（2026-09-12/13，任务 92/93）──────────────
  // 教训（33b6c32ec 被 1.38.3 merge 冲掉、2026-09-13 才发现）：行为语义级
  // 魔改（函数内逻辑）也必须登记锚点——存在性检查（文件/符号还在）抓不住
  // 「函数还在但逻辑被上游版顶掉」。新特性落地时同步在此登记，锚点选
  // 语义性字符串（赋值/调用形态），不选注释。
  { feature: "#10056 快照 fast path（projectionPending 不否决）", file: "internal/agent/save.go", patterns: ["projectionPending bool", "snapshot no-op fast path"] },
  { feature: "任务92① 预览 bridge 透传（不锚定 activeSessionDir）", file: "desktop/recovery_chains.go", patterns: ["RecoveryChainPreviewFor(mainPath, chainPath)"] },
  { feature: "任务92③ 内容快照/overlap LRU 缓存", file: "internal/agent/recovery_gc.go", patterns: ["contentSnapshotCache", "contentOverlapCache", "contentSnapshotCacheLimit"] },
  { feature: "任务92③ 宽松重放 LRU（非全清）", file: "internal/agent/recovery_chain_preview.go", patterns: ["tolerantReplayCache.order"] },
  { feature: "任务92④ 预览弹窗自持状态（ChainPreviewBody）", file: "desktop/frontend/src/components/RecoveryCopiesSection.tsx", patterns: ["function ChainPreviewBody", "recoveryCopiesPreviewBuilding"] },
  { feature: "任务92② 扫描展开自动加载候选链", file: "desktop/frontend/src/components/RecoveryCopiesSection.tsx", patterns: ["chainLoads"] },
  // 任务 232 重构：skipHistory 判定移入 hydrateHistoryApply（skip/replace 双分支），
  // useController 侧保留 hasLocalItems/targetResidentInStore（LRU 驻留也可）。两条锚点都要在。
  { feature: "任务93 本地快照切 tab（33b6c32ec 重实施；232 重构后双锚点）", file: "desktop/frontend/src/lib/useController.ts", patterns: ["hasLocalItems", "targetResidentInStore"] },
  { feature: "任务93/232 hydrate skip-replace 分支", file: "desktop/frontend/src/lib/hydrateHistoryApply.ts", patterns: ["skipHistory"] },
  // 审计 m3（批四 B1）：232 新核心路径锚点——hasResidentSnapshotForEmptySurface 及调用点
  { feature: "任务232 空surface LRU快照复用（审计m3补锚）", file: "desktop/frontend/src/lib/useController.ts", patterns: ["hasResidentSnapshotForEmptySurface"] },
  { feature: "任务232 hasResidentSnapshotForEmptySurface 定义", file: "desktop/frontend/src/lib/hydrateHistoryApply.ts", patterns: ["hasResidentSnapshotForEmptySurface"] },
  { feature: "任务95 promote sidecar 迁移（damaged 清理 + pinned 身份重写；helper 转导出 RewritePinnedContextSessionID）", file: "internal/agent/recovery_consolidate.go", patterns: ["func RewritePinnedContextSessionID(", "SessionEventLogDamaged(winnerPath)"] },
  // 任务488（2026-10-05）：373-R1 图片去重存储整体移除（用户拍板：读图能力 > 体积优化）——
  // P19 的两条 imgpack 锚随 session_image_pack.go 一并撤销（该文件已删除）。
  // 机制留档：写侧引用化 → 读侧解引用失败静默留 reasonix-img:// 引用（仅 WARN）→
  // provider imageContentParts 对非 data URL 静默丢弃 ⇒ 模型收不到图。

  // ── wt-zcode-285：会话信息面（ContextPanel）分组名 + recovery 副本状态 ──
  { feature: "285 信息面分组名+副本状态解析层", file: "desktop/frontend/src/lib/sessionInfoPanel.ts", patterns: ["resolveSessionGroupTitle", "sessionRecoveryDisplay", "recovery.role.covered_copy"] },
  { feature: "285 信息面展示接线", file: "desktop/frontend/src/components/ContextPanel.tsx", patterns: ["GetProjectGroups", "GetRecoveryLineage", "sessionInfo"] },

  // ── 任务 298：open 失败/慢打点 + eventsMb 超限治理（2026-10-01）────
  { feature: "任务298 open 出口打点（失败落 slog + 慢打开分相）", file: "desktop/internal/desktop/open/open_session_trace.go", patterns: ["desktop: open session failed", "desktop: open session slow", "phasesMs"] },
  { feature: "任务298 open 汇合点接线（分相耗时标记）", file: "desktop/tabs.go", patterns: ["open.BeginOpenSessionTrace", "tr.Mark(\"tabLock\")", "tr.Mark(\"sessionCreate\")"] },
  { feature: "任务298 超限 WARN 限频门 + 元凶指认 + 处置联动", file: "desktop/perf_monitor.go", patterns: ["perfWarnGate", "topEventsFileUnder", "EventsAutoRotationSnapshot"] },

  // ── 任务 475（2026-10-09）：写读路径形态收口（X6 模式 J）+ 静默 loader 观测（X6 模式 E）──
  { feature: "475 store 后缀常量单一来源（路径构造权威）", file: "internal/store/session.go", patterns: ["SessionEventLogSuffix", "ResolveSessionEventLog", "SessionTranscriptFromEventLog"] },
  { feature: "475 source-level 断言（字面量禁令+白名单）", file: "internal/store/session_path_spellings_test.go", patterns: ["TestSessionPathSpellingsSingleSource", "legacy v0.x foreign-layout importer"] },
  { feature: "475 静默 loader 打点出口（callpoint 标记 + 阈值）", file: "desktop/internal/desktop/silenttrace/silent_loader_trace.go", patterns: ["desktop: silent loader failed", "desktop: silent loader slow", "REASONIX_SILENT_LOADER_TRACE"] },

  // ── 任务 285：会话信息面 agent 工具（分组/版本谱系/结构化 meta）──
  { feature: "任务285 agent 侧三工具（info/versions/adopt）", file: "internal/agent/session_info_tools.go", patterns: ["func NewGetSessionInfoTool", "func NewListSessionVersionsTool", "func NewAdoptSessionVersionTool"] },
  { feature: "任务285 目录行分组字段+group 过滤", file: "internal/agent/session_collab_tools.go", patterns: ["directoryPageFiltered", "SessionGroup func(topicID string)"] },
  { feature: "任务285 宿主探针（分组/谱系/切换）", file: "desktop/session_info_collab.go", patterns: ["func (a *App) collabSessionGroup", "func (a *App) collabSessionVersions", "SetActiveSessionVersion"] },
  { feature: "任务285 boot 探针接线", file: "internal/boot/boot.go", patterns: ["OnSessionGroup", "OnSessionVersions", "OnAdoptSessionVersion"] },

  // ── 任务 454：list_addressable_sessions 分组 id 拼法（title/id 双寻址）──
  { feature: "任务454 工具层 group id 过滤", file: "internal/agent/session_collab_tools.go", patterns: ["SessionGroupMatch func(topicID, group string) bool", "func topicInSessionGroup"] },
  { feature: "任务454 宿主 id 归属探针", file: "desktop/session_info_collab.go", patterns: ["func (a *App) collabSessionGroupMatch"] },
  { feature: "任务454 boot 探针接线", file: "internal/boot/boot.go", patterns: ["OnSessionGroupMatch"] },

  // ── 任务 155：会话存储四档 + bridge 健康债（2026-09-17）──────────
  { feature: "任务155 四档枚举与渐进校验", file: "internal/config/session_storage.go", patterns: ["SessionStorageDualWriteReadV3", "ValidateSessionStorageTransition", "ResolveSafeSessionStorageMode"] },
  { feature: "任务155 bridge 健康债修复（登记即用 + 同 root 接管 + 批 id 幂等）", file: "internal/control/session_v4_bridge.go", patterns: ["reclaimSession", "v4BridgePeers", "ErrLegacyReadOnly"] },
  { feature: "任务155 四档设置 UI 与重启提示（tl1287 锁 v3 后档位收敛、1134 迁 ExperimentalLabSection）", file: "desktop/frontend/src/components/ExperimentalLabSection.tsx", patterns: ["SESSION_STORAGE_MODES", "sessionStorageRestartPending"] },

  // ── 任务 170：会话管理工具集「改」（2026-09-18）──────────────────
  { feature: "任务170 rename_session / move_topic_to_group 工具", file: "internal/agent/session_manage_tools.go", patterns: ["func NewRenameSessionTool", "func NewMoveTopicToGroupTool", "\"move_topic_to_group\""] },
  { feature: "任务170 host 接线（改名三处同步 + 移动发 metadata 信号）", file: "desktop/session_manage_collab.go", patterns: ["func (a *App) renameCollabSession", "func (a *App) moveCollabTopicToGroup", "emitProjectTreeMetadataChanged"] },
  { feature: "任务170 移动语义（先摘旧组再加入；tl2358 迁 session 域，helper 随迁）", file: "desktop/internal/desktop/session/session_group_membership.go", patterns: ["func MoveTopicToGroup", "func GroupContainsTopic"] },
  { feature: "任务170 根侧薄绑定（签名零变化，tl2358）", file: "desktop/project_tree_organization.go", patterns: ["func (a *App) MoveTopicToGroup", "session.MoveTopicToGroup(manageHost{a}"] },
  { feature: "任务170 批移语义（tl2358 迁 session 域）", file: "desktop/internal/desktop/session/session_group_membership.go", patterns: ["func BatchMoveToGroup"] },
  { feature: "任务170 加入路径（tl2358 迁 session 域）", file: "desktop/internal/desktop/session/session_group_membership.go", patterns: ["func AddTopicToGroup"] },
  { feature: "任务170 工具注册（tl2178 rename 聚合件换代：NewRenameTool 恒注册保 self 面+旧门别名保持）", file: "internal/boot/boot.go", patterns: ["agent.NewRenameTool(collab", "renameSelfTool"] },

  // ── 任务 187：大会话首开读放大治理（尾部重放 + 写保护）（2026-09-20）──
  { feature: "任务187 尾部窗口重放", file: "internal/agent/session_eventlog_replay.go", patterns: ["func replaySessionEventLogTail", "func sessionEventLogTailWindowStart", "errSessionEventLogTailUnavailable", "tailTruncated"] },
  { feature: "任务187 首屏加载入口与阈值", file: "internal/agent/session_load.go", patterns: ["func loadSessionTranscriptTail", "sessionTranscriptTailThresholdBytes", "sessionTranscriptTailWindowBytes"] },
  { feature: "任务187 首屏 Session 与写保护", file: "internal/agent/session_load.go", patterns: ["func LoadSessionTail(path string) (*Session, error)", "func (s *Session) upgradeTruncatedTranscriptForWrite(path string) error"] },
  { feature: "任务187 截断标记与会话克隆传递", file: "internal/agent/session.go", patterns: ["func (s *Session) TailTruncated", "tailTruncated:           s.tailTruncated"] },
  { feature: "任务187 Save 入口升级", file: "internal/agent/session_persist_observer.go", patterns: ["upgradeTruncatedTranscriptForWrite(path)"] },
  { feature: "任务187 重放失败负缓存", file: "internal/agent/session_replay_guard.go", patterns: ["func rememberSessionReplayRefusal", "func cachedSessionReplayRefusal", "sessionReplayRefusalLimit"] },
  { feature: "任务187 desktop hydrate 接线", file: "desktop/app_session_rebind.go", patterns: ["agent.LoadSessionTail(sessionPath)"] },

  // ── 任务 184：host 性能监控 + heap profile（2026-09-19）───────────
  { feature: "任务184 监控开关与配置字段", file: "internal/config/config.go", patterns: ["experimental_perf_monitor", "perf_monitor_interval_seconds", "perf_monitor_retention_hours"] },
  { feature: "任务244 B1 心跳空转自终止开关", file: "internal/config/config.go", patterns: ["experimental_autonomous_idle_terminate"] },
  { feature: "任务244 B1 心跳空转自终止逻辑", file: "desktop/internal/desktop/heartbeat/engine.go", patterns: ["IdleTerminateStrikes", "evaluateIdleStreak", "IdleStreak"] },
  { feature: "任务244 B2 循环中性继续注记开关", file: "internal/config/config.go", patterns: ["experimental_loop_streak_note"] },
  { feature: "任务244 B2 循环中性继续注记逻辑", file: "internal/agent/run_loop.go", patterns: ["maxLoopStreakNotes", "Loop-streak note"] },
  { feature: "任务244 B3 等待返回前复查开关", file: "internal/config/config.go", patterns: ["experimental_event_wait_recheck"] },
  { feature: "任务244 B3 等待返回前复查逻辑", file: "internal/agent/event_wait_tool.go", patterns: ["eventWaitRecheckValue", "recheckSatisfied"] },
  { feature: "任务244 B5 孤儿租约收编开关", file: "internal/config/config.go", patterns: ["experimental_orphan_lease_reclaim"] },
  { feature: "任务244 B5 孤儿租约收编逻辑", file: "desktop/app_lease.go", patterns: ["leaseReclaimDecision", "experimentalOrphanLeaseReclaim"] },
  { feature: "任务244 B4 恢复孤儿清扫开关", file: "internal/config/config.go", patterns: ["experimental_recovery_orphan_sweep"] },
  // 任务244 B4 恢复孤儿清扫逻辑锚随 bolt cache 整删退役（Task 1013，09607cf32）：sweep 原居 bolt cache 内，SetOrphanSweepProbe 现为文档化 no-op（recovery_store.go 注释在案）；孤儿回收用户可见面由 449 orphanHandling 合并开关（B5/B4 合并）继续把守。
  { feature: "任务P15 引导队列重入·恢复层（无主 steer_consumed=已应用残留，恢复即清理）", file: "internal/sessioninbox/recovery.go", patterns: ["item.State == StateSteerConsumed || isSettled(item)"] },
  { feature: "任务P15 引导队列重入·存量清理（transcript 已注入引导回执匹配 uncertain 残留）", file: "internal/sessioninbox/settle.go", patterns: ["func (s *Store) SettleAppliedResidue", "Only Uncertain rows qualify"] },
  { feature: "任务P15 引导队列重入·应用凭证读取", file: "internal/agent/session_steer_receipts.go", patterns: ["func AppliedSteerReceiptTexts"] },
  { feature: "任务543 引导重入·合并回执段解析（writer 同源字面量，id+段文本两键）", file: "internal/control/inbox_merge.go", patterns: ["parseMergedSteerSegments", "mergedSegmentHeaderPrefix"] },
  { feature: "任务543 引导重入·结算匹配升级（段头 id 优先+全文精确+段文本兜底）", file: "internal/control/inbox.go", patterns: ["memberIDs[meta.ID]", "segmentBodies"] },
  { feature: "任务543 引导重入·未匹配 uncertain 残留可观测（count+样本 id）", file: "internal/sessioninbox/settle.go", patterns: ["uncertain residue kept without an applied-steer match"] },
  { feature: "任务840 引导重入·计划内重启结算（Uncertain 两 park 原因×投递回执）", file: "internal/sessioninbox/settle.go", patterns: ["func (s *Store) SettlePlannedRestartResidue", "BlockReasonRestartOrphan && item.BlockReason != BlockReasonSteerUnapplied"] },
  { feature: "任务840 名册恢复点接线（settle 先于清 pause）", file: "desktop/autonomous_update_resume.go", patterns: ["type plannedGuidanceSettler interface", "settlePlannedRestartGuidanceForTab(tab)"] },
  { feature: "任务1004 引导重入·进程内清扫（StateSteerConsumed×transcript 回执）", file: "internal/sessioninbox/settle.go", patterns: ["func (s *Store) SettleConsumedGuidanceResidue", "consumed residue kept without a transcript receipt"] },
  { feature: "任务1004 清扫触发点=close（tl2260 收编进统一 reconcile close 阶段；controller.go 直调形态换代）", file: "internal/control/inbox_reconcile.go", patterns: ["reconcileStageClose", "SettleConsumedGuidanceResidue(matcher)"] },
  { feature: "任务1004 控制器清扫包装（P15 同源 residueMatcher）", file: "internal/control/inbox.go", patterns: ["func (c *Controller) SettleConsumedGuidanceResidue"] },
  { feature: "任务449 实验室孤儿开关合并（新键渲染）", file: "internal/config/render.go", patterns: ["experimental_orphan_handling"] },
  { feature: "任务449 实验室孤儿开关合并（旧键迁移）", file: "internal/config/load.go", patterns: ["migrateOrphanHandlingMerge"] },
  { feature: "任务449 实验室孤儿开关合并（实验室单条 UI；tl1309 卡③并入 resourceGovernance 合并卡，1134 迁 ExperimentalLabSection）", file: "desktop/frontend/src/components/ExperimentalLabSection.tsx", patterns: ["orphanHandling", "SetExperimentalOrphanHandling"] },
  // ── 任务 517：「安全 / 成本控制」三开关合并（2026-10-09）────────────
  // B1/B2/B3 合并为单键 experimental_safety_cost_control（449 先例）：
  // legacy 键降 read-only 仍渲染（迁移后读 false），迁移 union 语义任一
  // legacy true ⇒ 合并键开；三个运行时门（B1 心跳/B2 循环/B3 事件复查）
  // 全部读合并键。丢任一半边即报警。
  { feature: "任务517 安全/成本控制合并键（tl2041 退役后写实注释）", file: "internal/config/config.go", patterns: ["tl2041：原 migrateSafetyCostControlMerge（legacy true→合并键）随合并键"] },
  { feature: "任务517 安全/成本控制合并键（tl2041 收编单函数 union 迁移）", file: "internal/config/load.go", patterns: ["func migrateSafetyCostControlMasterRetire", "migrateSafetyCostControlMasterRetire(cfg)"] },
  { feature: "任务517 安全/成本控制合并键（渲染面 legacy 三行；主键赋值行随 tl1816 总开关退役不再渲染）", file: "internal/config/render.go", patterns: ["legacy key, migrated into experimental_safety_cost_control (task 517)", "master retired tl1816 (sub-switches carry the state)"] },
  { feature: "任务517 三个运行时门读合并键（B1 心跳/B2 循环/B3 事件复查）", file: "internal/boot/boot.go", patterns: ["cfg.SafetyLoopStreakNoteEnabled()", "cfg.SafetyEventWaitRecheckEnabled()"] },
  { feature: "任务517 B1 心跳门读合并键（call-time 评估）", file: "desktop/app_lifecycle.go", patterns: ["cfg.SafetyIdleTerminateEnabled()"] },
  { feature: "任务517 实验室单卡 UI（总开关+三子态行；tl1309 迁 efficiency 组，1134 迁 ExperimentalLabSection）", file: "desktop/frontend/src/components/ExperimentalLabSection.tsx", patterns: ["safetyCostControl", "SetExperimentalSafetyCostControl", "selected === \"safetyCostControl\""] },
  { feature: "任务517 档位注册表单键化（48→46；tl1569 第4轮 retired 退役字面）", file: "desktop/frontend/src/lib/experimentTiers.ts", patterns: ["safetyCostControl: \"retired\""] },
  { feature: "任务517 三语文案（tl1816 后=卡名+子开关 B1 文案；总开关 hint 随退役删）", file: "desktop/frontend/src/locales/zh.ts", patterns: ["\"settings.safetyCostControl\": \"安全 / 成本控制\"", "settings.autonomousIdleTerminate"] },
  { feature: "任务517 迁移语义测试", file: "internal/config/safety_cost_control_merge_test.go", patterns: ["TestSafetyCostControlMergeFoldsLegacyAgentTrues", "TestSafetyCostControlAllOffStaysOff"] },
  { feature: "任务244 B6 工具并发分级表文档化", file: "internal/agent/execute_batch.go", patterns: ["task 244 B6", "admission table", "no FIFO queue"] },
  { feature: "任务244 B7 心跳等待阈值推导注释", file: "desktop/internal/desktop/heartbeat/engine.go", patterns: ["task 244 B7: threshold-derivation note", "43,120"] },
  { feature: "任务244 B7 heldBy 方向语义注释", file: "internal/servepool/servepool.go", patterns: ["never route into a corpse", "experimental_orphan_lease_reclaim"] },
  { feature: "任务244 B7 roster 可路由方向注释", file: "internal/agent/session_collab_tools.go", patterns: ["routing into a corpse", "never a guessed idle"] },
  { feature: "任务244 B8 失败级联豁免面分类", file: "internal/agent/execute_batch.go", patterns: ["task 244 B8", "fail-cascade admission", "exemption face"] },
  { feature: "任务551 B9 键降 legacy read-only（tl2041 capability_filter 同款 READ-ONLY 注释随删键保留口径）", file: "internal/config/config.go", patterns: ["legacy task-244 keys, kept READ-ONLY so old configs still load."] },
  { feature: "任务551 键停渲染负断言测试（tl2041：capability_filter 双侧退役，该测试随删，残注释为换代锚）", file: "internal/config/experimental_render_test.go", patterns: ["TestLegacyModelCapabilityFilterStopsRendering 随双侧键退役删除"] },
  { feature: "任务551 B9 拦截移除·附件 opt-in 转发保留+结构化日志（误归因教训）", file: "internal/agent/task.go", patterns: ["forwardTurnAttachments", "subagent: forwarding turn attachments"] },
  { feature: "任务243 A2 dispatch ledger 轮内回显", file: "internal/agent/dispatch_ledger.go", patterns: ["dispatchLedger", "RecentDispatches", "maxDispatchLedger"] },
  { feature: "任务243 A3 恢复不变量测试（Task 1013 09607cf32 重写：bolt cache 三不变量收敛为纯读/拒读不动盘/缓存不复生 + 发布身份钉）", file: "internal/session/recovery_invariants_test.go", patterns: ["ClassificationReadsArePure", "RejectPathsLeaveFilesUntouched", "TestRecoveryPublishKeepsIdentityWithoutCacheFiles"] },
  { feature: "任务243 A5 空消息 merge 防御", file: "internal/control/inbox_merge.go", patterns: ["envelopeBodiesAllEmpty", "leaving queue untouched"] },
  { feature: "任务243 A6 topic 归一化与 purpose 键", file: "internal/agent/session_collab_tools.go", patterns: ["normalizeCollabRef", "collabRefMatches"] },
  { feature: "任务196fix save 链日志 path 双 root 归一", file: "internal/agent/session_persist_observer.go", patterns: ["canonicalSessionSavePath(path), \"messages\"", "canonicalSessionSavePath(path), \"ms\""] },
  { feature: "任务304 通道③ launcher relaunch-wait 落 desktop.log", file: "internal/desktoplauncher/waitfor.go", patterns: ["appendDesktopLogLine", "source=launcher"] },
  { feature: "任务304 通道①② lease+单实例锁 slog wording 钉测试", file: "desktop/quiet_channels_slog_test.go", patterns: ["session lease held; refusing session access", "second instance launched while"] },
  { feature: "任务304 通道④ 前端发送拒绝 reportFrontendLog + 错误路径日志规范", file: "REASONIX.md", patterns: ["Error paths must log", "reportFrontendLog"] },
  { feature: "任务330 429 专用等待 lane（主路径+段级）", file: "internal/agent/compact_projection.go", patterns: ["summaryRateLimited", "waiting to resume"] },
  // 任务196fix 注记 path_mismatch 判定归一+226 Info canonical 锚随 save_dag.go 整删退役（DAG 写路径慢车道退役：tl1227 链裁决，tl1280① b69c9d53c 删核心 10 文件）；save 链观测由 357 phases 锚（save.go）继续把守。
  { feature: "任务307 physical ceiling 拒当轮 truncation 兜底", file: "internal/agent/context_manager.go", patterns: ["errors.Is(err, errCheckpointCeiling)", "End the loop"] },
  { feature: "任务516 ceiling 拒绝改接受部分进度（解 307 同尺寸反复被拒死锁）", file: "internal/agent/compact_projection.go", patterns: ["installing partial fold progress", "candidateTokens >= sourceTokens"] },
  { feature: "任务516④ 投影失效回退全量显式日志（冷却节流+原因分类）", file: "internal/agent/context_manager.go", patterns: ["observeProjectionFallback", "projectionFallbackWarnCooldown"] },
  { feature: "任务357 save 链毫秒分段打点（phases+dag 三段+锁等待）", file: "internal/agent/save.go", patterns: ["session: save phases", "lastSaveLockWaitMs.Store"] },
  { feature: "任务221#6 unread 计数与 inbox 真值对账（claim 背书+渲染面）", file: "internal/sessioncollab/sessioncollab.go", patterns: ["InboxStatus reports, read-only", "seen[m.ID]"] },
  { feature: "任务297 冷缓存压缩 tick 判据与防循环", file: "desktop/cold_cache_compact.go", patterns: ["coldCacheCompactDecision", "already compacted this cooling window", "cold cache compact completed"] },
  { feature: "任务424 冷缓存压缩无可折叠区终止（park+新活动重武装）", file: "desktop/cold_cache_compact.go", patterns: ["coldCacheCompactTerminal", "parked: no foldable region remains (re-arms on new activity)", "cold cache compact parked"] },
  { feature: "任务424 无可折叠区哨兵错误（终端压缩结果）", file: "internal/agent/preflight.go", patterns: ["ErrNoFoldableRegion", "no foldable region remains"] },
  { feature: "任务380 冷缓存压缩对账日志（压前压后字节+catalog 成本估算）", file: "desktop/cold_cache_compact.go", patterns: ["coldCacheUsageCapture", "bytesBefore", "costAmount", "costCurrency"] },
  { feature: "任务356 手动挡修复按钮不置灰（分档 disabled+confirm+分档 hint）", file: "desktop/frontend/src/components/SessionEventsPanel.tsx", patterns: ["mode === \"manual\" ? busy : busy || entry.busy", "busyConfirm", "busyHintManual"] },
  { feature: "任务297 实验室存储成本卡（开关+两数值；1134 迁 ExperimentalLabSection）", file: "desktop/frontend/src/components/ExperimentalLabSection.tsx", patterns: ["SetColdCacheCompactMinBytes(kb * 1024)", "SetColdCacheCompactIdleMinutes(h * 60)"] },
  { feature: "任务347 驻留并入缓存调优第四块+LRU 容量字段（1134 迁 ExperimentalLabSection）", file: "desktop/frontend/src/components/ExperimentalLabSection.tsx", patterns: ["SetSessionGraphCacheCapacity(v)", "SetExperimentalActiveTabResident(on)"] },
  { feature: "任务347 view 报告图缓存生效容量（196fix2 契约读回；tl2053 设置页整合换代，键行+类型行双锚；tl2058 S2 类型行随 settingsview 迁包换代拆分；tl2502 搬迁 settings_flight.go 随 settings_app.go 拆分换代）", file: "desktop/app_lifecycle.go", patterns: ["agent.SetSessionGraphCacheCapacity(config.SessionGraphCacheCapacity(cfg))"] },
  { feature: "任务347 view 报告图缓存生效容量·类型行（tl2058 S2 随迁 settingsview）", file: "desktop/internal/desktop/settingsview/views.go", patterns: ["SessionGraphCacheCapacity int"] },
  { feature: "任务345 修复会话列表 会话名兜底+状态+繁忙禁用", file: "desktop/frontend/src/components/SessionEventsPanel.tsx", patterns: ["entry.busy", "statusBusy", "title={entry.path}"] },
  { feature: "任务345 Go 侧 display title 链+Busy 字段", file: "desktop/internal/desktop/session/session_events_wire.go", patterns: ["SessionEventsDisplayTitle", "Busy bool `json:\"busy\"`"], anchorNote: "tl2011 波5 R5a wire 面出包（SessionEventsDisplayTitle 导出名换代）" },
  // 任务 800：346 的用量卡内纵向分组随明细退役**有意删除**（明细权威位=
  // 右侧边栏卡，设置卡回归默认双列「说明左/开关右」）——锚点改钉共享
  // settings-field 双列 grid（设置卡开关行与整个设置页骨架的共同依赖）。
  { feature: "任务346→800 用量卡布局（346 纵向分组退役，共享双列 grid 承担）", file: "desktop/frontend/src/styles.css", patterns: ["grid-template-columns: minmax(180px, 260px) minmax(320px, 1fr)"] },
  { feature: "任务184 监控采样器与 heap profile", file: "desktop/perf_monitor.go", patterns: ["func (a *App) SaveHeapProfile", "func (m *perfMonitor) writeHeapProfile", "perf-sample-", "perfMonitorHeapKept"] },
  { feature: "任务184 窗口指标（Win32 计数器）", file: "desktop/perf_monitor_windows.go", patterns: ["GetProcessMemoryInfo", "GetProcessIoCounters"] },
  { feature: "任务184 session 常驻统计", file: "internal/session/stats.go", patterns: ["func (s *Service) OperationResidency", "func (s *Session) OperationResidency"] },
  { feature: "任务184 设置页入口（1134 迁 ExperimentalLabSection）", file: "desktop/frontend/src/components/ExperimentalLabSection.tsx", patterns: ["perfMonitor", "settings.perfMonitor.heapAction"] },

  // ── 构建配置 ────────────────────────────────────────────────────
  { feature: "release notes 存在", file: "release-notes/FORK-v1.33.0.md", patterns: ["Fork 修复"] },
  { feature: "wails 版本号", file: "desktop/wails.json", patterns: ["1.38.3"] },
  // 任务561 M7：eventsRotation 并入 sessionStore 卡，灯改为双成员 OR——
  // 轮转模式语义原样保留在 OR 的右支（manual/auto 点亮仅 off 置灰）。
  { feature: "任务362 修复会话菜单入口=开关态（722 yaml 化后 onKeys 迁 lab-layout.yaml；tl1309 卡② eventsRotation 迁可观测组，sessionStore 卡灯只挂 sessionStorageNonDefault）", file: "desktop/frontend/src/lab/lab-layout.yaml", patterns: ["onKeys: [sessionStorageNonDefault]", "eventsRotationNonDefault"] },
  // 任务564 pathRules「退役只读」随 tl1487 七组③（用户 2026-11-07 裁决）整卡移除——
  // rail 条目/union id/pane/只读展示行全删，本锚随之失效；删除守卫由 564 守卫测试
  // 的负断言（!panel.includes('{ id: "pathRules"')）继续把守。
  // 任务564 opencodeGoUsage 后端开关门控随撤开关退役（tl1487，29fd8079e：始终打开）——
  // openCodeGoUsageSwitchOn/ExperimentalOpenCodeGoUsage 门控面已不存在；用量查询本体
  // 由 task 163 后端锚（opencode_go_usage.go）继续把守。
  { feature: "任务564 守卫测试（A 级文案↔代码对照 + tl1487 pathRules 整卡移除负断言）", file: "desktop/frontend/src/__tests__/task564-a-copy.test.tsx", patterns: ["!panel.includes('{ id: \"pathRules\"')", "SetExperimentalPathRules", "always available|始终可用|始終可用"] },
  { feature: "任务365 级联审批断链：create 首信即挂 grant（C5）+ 15s 超时再评转父（C6）", file: "desktop/session_collab_create.go", patterns: ["Task 365 C5", "registerCascadeGrant(msg.To, msg.From, msg.ID)"] },
  { feature: "任务2644 投递泵按消息登记委派授权", file: "desktop/session_collab_delivery.go", patterns: ["registerCascadeGrant(msg.To, msg.From, msg.ID)"] },
  { feature: "任务2644 级联审批逐跳核对委派消息与授权代次", file: "internal/control/approval_cascade.go", patterns: ["d.Generation == 0 || d.MessageID != sender.messageID", "now.grant == h.grant"] },
  { feature: "任务365 C6 unattended 超时 cascade 再评", file: "internal/control/autopilot_approval.go", patterns: ["cascade re-evaluation missed", "cascaded to task source"] },
  { feature: "任务367 C1 hop 单跳恒放行钉死（对照表入码）", file: "internal/agent/cascade_hop.go", patterns: ["single-hop delegation is always allowed", "depth <= 1"] },
  { feature: "任务367 C2 父侧决策留痕 slog", file: "internal/control/controller.go", patterns: ["cascade %s by parent %s"] },
  { feature: "任务366 153 合并下条可达性：merge-all 交叉提示（S1）+ 隐藏原因位日志（S2）", file: "desktop/frontend/src/components/ComposerGuidanceShelf.tsx", patterns: ["guidanceMergeNextUnavailableAll", "guidance-merge-next] hidden", "mergeNextActive = onMergeNext && index < items.length - 1"] },
  { feature: "任务374fix 乐观写读回链测试钉死（Set→Settings→JSON+序列化+wiring）", file: "desktop/optimistic_write_view_test.go", patterns: ["TestOptimisticWriteRoundTripThroughSettingsView", "TestSandboxViewAlwaysSerializesOptimisticWrite"] },
  { feature: "任务381 快速切换 staging 目录可配置+复位", file: "desktop/version_switch.go", patterns: ["func stagingRoot()", "staging_dir"] },
  { feature: "任务381 staging 读取点全收敛", file: "desktop/restart_update.go", patterns: ["stagingRoot()"] },
  { feature: "任务383 #2 workbench 项目分组入口（header 菜单 group 项）", file: "desktop/frontend/src/components/ProjectTreeAddControls.tsx", patterns: ["new-project-group", "onGroup"] },
  { feature: "任务383 #5 classic footer icon-only（tl1450 起 creation 臂已删，sr-only 形态即唯一形态）+#8 automation→heartbeat 文案统一", file: "desktop/frontend/src/App.tsx", patterns: ["<span className=\"sr-only\">{t(\"sidebar.trash\")}</span>", "heartbeat.scheduler"] },
  { feature: "任务383 #10 layout 枚举注释两值一致（tl1450 后） + 十条裁决验收 harness（#2 菜单接线 / #8 locale 去重守卫）", file: "desktop/frontend/src/__tests__/task383-layout-consistency.test.tsx", patterns: ["new-project-group", "Go normalizer emits exactly the two canonical values", "no longer defines sidebar.automation"] },
  { feature: "任务375 collab unknown 状态自解释 hint（status+talk 回执+FORK）", file: "internal/agent/session_collab_tools.go", patterns: ["unknown = this process cannot see the session", "targetStatusHint", "authoritative dispatch evidence"] },
  { feature: "任务387 跨会话换模型增强：非己拒绝+审计行+effort note+actionable 列表", file: "internal/agent/session_control_tool.go", patterns: ["calling session itself", "cross-session model change", "old_model", "resets to the new model"] },
  { feature: "任务387 unknown-model actionable 列表包装", file: "desktop/session_collab_roster.go", patterns: ["wrapUnknownModelErr", "available models on that session"] },
  // 任务 569 + 579：desktop 空闲开轮桥（接 Bot/ACP RunInboxTurn）。锚点按链路
  // 登记——桥本体（N 常量 + active-tab 判据 + RunInboxTurn 接桥 + 579 有界预算）、
  // pump drainOnce 的接线点、579 去开关（桥始终打开，唯一剩余门是守卫④互斥）、
  // 控制器侧失效路径留痕 + 5/15/45s 有界重试 + 用尽可见（570 状态面新结局）。
  // 少任何一个都会退回「降级 follow-up 静默死锁 / 4s 无限重试 / 无痕滞留」。
  { feature: "任务569 空闲开轮桥本体（RunInboxTurn 接桥+active-tab 判据）", file: "desktop/internal/desktop/session/session_collab_idle_turn.go", patterns: ["SessionCollabIdleTurnDelay", "target.ActiveTab", "RunInboxTurn", "SweepTargets"], anchorNote: "tl2011 波C2' 状态机核出包（RunInboxTurn 接桥语义经 view.run 回调字段保留）" },
  { feature: "任务569 pump 接线（drainOnce 每拍过桥）", file: "desktop/session_collab_pump.go", patterns: ["p.sweepIdleInboxTurns(time.Now())"] },
  { feature: "任务579 去开关（桥始终打开；3 次有界预算+守卫④互斥门保留）", file: "desktop/internal/desktop/session/session_collab_idle_turn.go", patterns: ["IdleTurnMaxAttempts", "IdleTurnSweepActive", "recordOpeningFailure"], anchorNote: "tl2011 波C2'（常量/函数导出+方法小写共存形态）" },
  { feature: "任务579 控制器侧失效路径留痕+有界重试（5/15/45s，上限 3 次）", file: "internal/control/inbox_dispatch.go", patterns: ["inboxDispatchRuntimePending", "inboxRuntimeRetryBackoff", "scheduleInboxRuntimeRetry", "SetOnInboxDispatchExhausted"] },
  { feature: "任务579 用尽可见（get_message_status 新结局 open_retry_exhausted）", file: "internal/sessioncollab/receipt.go", patterns: ["ReceiptOpenRetryExhausted", "open_retry_exhausted"] },
  // 任务 585：已投递 follow-up 不重入。锚点按链路登记——turn 完成结算消费
  // durability 半（退回无条件 park Uncertain 会复活已应用消息：重启窗 authority
  // stale 每次更新重启必发，实测 2026-10-07 四次重启各留 WARN+残留）、泵
  // settled-receipt 防重投与其结局分类器（邮件游标丢 ack 后的重投闸）。少任何
  // 一个都会退回「重启后已处理消息重复注入」。
  { feature: "任务585 turn 完成结算消费 durability 半（transcript 已落盘即结算不 park；durability 位五参形态）", file: "internal/control/inbox.go", patterns: ["snapshotCompletion", "inbox turn transcript durable before metadata update failed", "c.snapshotWithDurability(true, false, false, false, false)"] },
  { feature: "任务585 泵 settled-receipt 防重投（已结算消息跳过重投并补结算游标）", file: "desktop/internal/desktop/session/collab_delivery_core.go", patterns: ["SettledReceipt", "already settled by a prior pass"], anchorNote: "tl2011 波C1 投递纯核出包（SettledReceipt 注入字段+skip 段落点；root drain 段 sessioncollab.DeliveryReceiptSettled 消费留 main）" },
  { feature: "任务585 结算结局分类器（仅 failed_retrying 非终态）", file: "internal/sessioncollab/receipt.go", patterns: ["func DeliveryReceiptSettled"] },
  // 任务 581：用户提交不可丢。两个锚点按链路登记——用户手发提交在 running/finishing
  // 门上 park 排队（退回 runGuarded 会重新出现「受理即静默蒸发」的 580 断裂形态）、
  // desktop 提交受理链分段计时留痕（580 事发三无盲区的观测面）。少任何一个都会
  // 退回「拒收无痕 / 卡死无定位」。
  { feature: "任务581 用户手发提交 running/finishing 门 park 不丢（Submit 族直提路径）", file: "internal/control/controller.go", patterns: ["every function below admits user-authored text", "user-authored input parks behind a running turn"] },
  { feature: "任务581 desktop 提交受理链分段留痕（四段计时，阈值 2s Warn；tl2010e 慢警迁 tabcore 换代）", file: "desktop/internal/desktop/tabcore/types.go", patterns: ["SubmitAdmissionSlowWarn", "submit admission stage slow"] },
  // 任务 580：消息边界渲染信号链。两个锚点按链路登记——inbox 项被消费为新轮输入时
  // 广播 UserInput（wire 协议唯一「用户消息进会话」通道；退回无事件会重现「消费后
  // 正文无用户行」）、切回 resident 快路径先对 meta fingerprint 核对新鲜度（退回无
  // 核对会重现「切出切回零拉取零 reconcile 不刷新」）。少任何一个都会退回 580 双症状。
  // tl2151 方案B随件（包147）：emitInboxUserInput 增第4参 mergedSegments（结构化
  // segments 数据面线程化）——守卫/同步两调用点字面随之带参，功能不变（锚随件更新，
  // build 链兜底二度实锤：滚合带 Go 签名/调用点变化必随件扫锚）。
  { feature: "任务580 inbox 开轮消费广播 UserInput（守卫+同步两路径共用；tl1152 回执带 durable CreatedAt 戳）", file: "internal/control/inbox_run.go", patterns: ["func (c *Controller) emitInboxUserInput", "Kind: event.UserInput", "c.emitInboxUserInput(itemID, display, at, mergedSegments, msgID)", "c.emitInboxUserInput(id, textutil.FirstTrimmed(env.DisplayText, env.SubmitText), meta.CreatedAt, env.Extra[mergedSegmentsExtraKey], msgID)"] },
  { feature: "任务580 切回 resident 先核 meta fingerprint 再决定零拉取（tl1518 门扩 caller-skip 面：callerSkipOwesFreshnessGate）", file: "desktop/frontend/src/lib/useController.ts", patterns: ["residentStale = !residentSurfaceFresh(resident, freshMeta)", "if (residentStale) {", "skipHistory = false;"] },
  { feature: "任务388 autopilot 代批上下文感知：两档 scope+自然语言 manifest（tail-kept 有界）", file: "internal/control/autopilot_approval.go", patterns: ["autopilotProxyContext", "PROXY SCOPE: level 1", "PROXY SCOPE: level 2", "PROXY MANIFEST"] },
  // 任务 433：recovery fence 无副作用工具白名单。三个锚点按链路登记——
  // 白名单表本体（bash 走 shellsafe 只读判定，fail closed）、中断即判未生效
  // 的 finish 钩子、prompt 收尾把 outcome-unknown 降级 not_started 的重分类。
  // 少任何一个都会退回「弹面板等人点」或「误导模型去核实不存在的副作用」。
  { feature: "任务433 fence 无副作用白名单判定（枚举表+shellsafe 只读 bash）", file: "internal/agent/tool_recovery_records.go", patterns: ["noSideEffectTools", "interruptedCallSideEffectFree", "bashCommandSideEffectFree", "IsPermissionReader"] },
  { feature: "任务433 白名单中断自动判未生效+notice 留痕", file: "internal/agent/tool_recovery_records.go", patterns: ["resolveSideEffectFreeInterruptedCalls", "autoResolveSideEffectFreeRecord", "noticeCodeSideEffectFreeAutoResolved"] },
  { feature: "任务433 prompt 收尾未决重分类（unknown→not_started）", file: "internal/agent/interrupted_recovery.go", patterns: ["reclassifySideEffectFreeUnknowns", "interruptedSummarySideEffectFree"] },
  { feature: "任务389 catalog 空闲 CPU 修复：30s 循环→fsnotify watch 单点移植（上游 #10603）", file: "desktop/session_catalog_watch.go", patterns: ["func (a *App) watchSessionCatalog", "5 * time.Minute"] },
  { feature: "任务389 循环移除守护", file: "desktop/session_catalog_lifecycle.go", patterns: ["watchSessionCatalog(ctx, catalog)"] },
  { feature: "任务386 markdown cache 碰撞守卫 backstop 测试（消费比对 miss 语义）", file: "desktop/frontend/src/__tests__/markdown-history.test.tsx", patterns: ["fidelity backstop at the store boundary", "treats the collision as a miss"] },
  // 任务421 switch-tab ancillary effort 补取止血：EffortForTab 必须经超时上限+缓存兜底包装，
  // 直读函数不得被 binding 面直接调用。锚点锁「包装入口 + 上限常量 + 三态测试」，
  // 上游 merge 若把 EffortForTab 还原成直读（无上限），7-15s 坏样本会无声复发。
  { feature: "任务421 effort 补取超时上限+缓存兜底（tl2087 域迁：机器本体 internal/desktop/effort/fetch.go，壳留根）", file: "desktop/internal/desktop/effort/fetch.go", patterns: ["readTimeout = 2 * time.Second", "serving cached value"] },
  { feature: "任务421 读机器绑定壳留根（tl2087）", file: "desktop/effort_fetch.go", patterns: ["func (a *App) EffortForTab(tabID string) EffortInfo"] },
  { feature: "任务421 直读函数让位包装（app.go 不再直连 binding；tl2087 映射核迁 effort.InfoForEntry）", file: "desktop/app_effort.go", patterns: ["func (a *App) effortForTabDirect(tabID string) EffortInfo"] },
  { feature: "任务421 三态测试（超时兜底/冷缓存缺省/正常刷新）", file: "desktop/effort_fetch_test.go", patterns: ["TestEffortForTabTimeoutServesCachedValue", "TestEffortForTabTimeoutWithoutCacheServesDefault", "TestEffortForTabNormalReadRefreshesCache"] },
  // tl1526（2026-11-09 17:06 卡死定案三刀）：canonical 解析降级先行（fast-fail
  // 窗口+后台补解析）、目录扫描身份键有界+缓存（逐组件 CreateFile 风暴消音）、
  // 启动 reconcile 波预算打满 defer 异步队列。少任何一刀，饱和盘下加载链要么
  // 每路径同步等 250ms、要么扫描无界、要么主界面等完整扫描。
  { feature: "tl1526 sandbox canonical 降级先行（fast-fail 窗口）", file: "internal/sandbox/canonical.go", patterns: ["canonicalFastFailWindow", "canonical path resolution degraded-first armed", "degraded_first"] },
  { feature: "tl1526 目录身份键有界+缓存（lexical 降级档）", file: "internal/sessioncatalog/path_identity.go", patterns: ["pathIdentityResolveBudget", "lexical_fallback", "pathIdentityWalkBounded"] },
  { feature: "tl1526 启动 reconcile 波预算 defer 异步队列（预算测试缝留根）", file: "desktop/session_catalog_lifecycle.go", patterns: ["sessionCatalogStartupReconcileBudget"] },
  { feature: "tl1526 启动 reconcile 波预算 defer 异步队列（波调度，包143 ①catalog C1c 迁包）", file: "desktop/internal/desktop/session/session_catalog_startup.go", patterns: ["RunStartupReconcileWave", "deferred_to_async_queue"] },
  // 任务148/334 切换不重建运行时链路（effort+model 并集）。锚点锁「同族目标切换零重建、
  // 活跃 turn 不拒绝、轮内不换线」：agent 侧两道覆盖门（effort 词表门 / model 同族门+目的地
  // 覆盖）、请求冻结捕获目的地（切换轮间生效）、boot resolver 接缝（快路径构造与全量重建
  // 同形）、desktop 两条分派接缝、活跃 turn 钉子族。上游 merge 若把 SetEffortForTab/
  // SetModelForTab 还原成无条件 Build+swap，活跃 turn 切换会退回拒绝/秒级重建。
  // 注：wt-148-perrequest-config 分支 6ad9b6ecb 登记过 effort 三锚（指向
  // effort_fast_path_active_turn_test.go）；该文件未进主线，本块按本分支实际文件名
  // 携入并扩展 model 侧，后并线时二选一保留。
  { feature: "任务334 agent 侧 per-request effort 覆盖（词表门+请求侧读取+拒绝留痕）", file: "internal/agent/effort_override.go", patterns: ["func (a *Agent) SetSessionEffortOverride(level string) bool", "func (a *Agent) effortOverrideForRequest() string", "provider-not-effort-varying"] },
  { feature: "任务334 desktop 侧 effort fast path 分派（fast-per-request 接缝；tl2087 域迁 switch.go）", file: "desktop/internal/desktop/effort/switch.go", patterns: ["SetSessionEffortOverride(string) bool"] },
  { feature: "任务148 agent 侧 per-request model 覆盖（602 演进：家族门移除，仅目的地读取+拒绝留痕）", file: "internal/agent/model_override.go", patterns: ["func (a *Agent) SetSessionModelOverride(ref string, extras ModelOverrideExtras) bool", "func (a *Agent) providerForRequest() provider.Provider"] },
  { feature: "任务148 请求冻结捕获目的地（切换轮间生效、轮内不换线）", file: "internal/agent/sampling_request.go", patterns: ["func (s samplingRequest) destination(a *Agent) provider.Provider", "dest := a.providerForRequest()"] },
  { feature: "任务148 boot resolver 接缝（快路径构造与全量重建同形）", file: "internal/boot/boot.go", patterns: ["ModelResolver: resolveModelResolver(effectiveResolver, cfg, proxySpec)"] },
  { feature: "任务148 desktop 侧 model fast path 分派（SetSessionModelOverride 接缝；签名演进为 cfg 入参形态随锚换代）", file: "desktop/app_model.go", patterns: ["SetSessionModelOverride(string, agent.ModelOverrideExtras) bool", "func (a *App) resolveTabModelRef(tab *WorkspaceTab, cfg *config.Config, name string)"] },
  { feature: "任务148 活跃 turn 钉子族（effort/model 快路径先于活跃工作守卫；602 演进为跨族放行）", file: "desktop/model_fast_path_active_turn_test.go", patterns: ["TestSetEffortForTabFastPathAheadOfActiveWorkGuard", "TestSetModelForTabFastPathAheadOfActiveWorkGuard"] },
  // 任务602 跨 provider 切模型热替换（148 同族门移除后的目的地全域跟随）。锚点锁四层机制：
  // ①agent 标量重绑——override 携带 entry 派生标量（pricing/窗口/输出上限/高速白名单），
  //   destination* accessor 族读取；②协议读点目的地化——塑形面（reasoning replay/压缩窗口
  //   模式/native tool search）全部读 providerForRequest，跨族不再借构造期协议；③control
  //   身份原子重绑——SetModelIdentity（ref/label/balance/图片门），active* accessor 族；
  //   ④desktop persona 边界门（tl1963 已随 persona 拼接层整体移除，锚点退役）。
  // 上游 merge 若还原同族门（prov.Name 相等）或把读点改回 a.svc.prov，跨族切换会静默
  // 带上错误协议塑形/错误计费归属。
  { feature: "任务602 override 携带 entry 派生标量（destination* accessor 族+家族门移除）", file: "internal/agent/model_override.go", patterns: ["type ModelOverrideExtras struct", "func (a *Agent) destinationModelRef() string", "func (a *Agent) destinationPricing() *provider.Pricing", "func (a *Agent) destinationContextWindow() int"] },
  { feature: "任务602 协议读点目的地化（塑形面跟随请求目的地）", file: "internal/agent/reasoning_replay.go", patterns: ["dest := a.providerForRequest()", "provider.DecideReasoningReplay(dest, result.assistantMessage(), result.reasoningComplete)"] },
  { feature: "任务602 工具 schema 塑形目的地化（ SupportsTools/NativeToolSearch 按目的地）", file: "internal/agent/finalization.go", patterns: ["dest := a.providerForRequest()", "if !provider.SupportsTools(dest)"] },
  { feature: "任务602 窗口学习组合以目的地为配置输入（effectiveContextWindow 走 destinationContextWindow）", file: "internal/agent/output_budget.go", patterns: ["cfg := a.destinationContextWindow()"] },
  // 任务 1008 扩了签名（图片门外加音频门 audioInput，desktop/app_model.go 接口声明与调用点同步）——
  // 锚点随签名演进，功能本体未变（1005/982 同款锚点过期判读）。tl1787 续作再加视频门 videoInput
  // （controller.go:1563 实证，SetModelIdentity 图片+音频+视频三门形态）。
  { feature: "任务602 control 身份原子重绑（SetModelIdentity 图片+音频门 + active* accessor 族）", file: "internal/control/controller.go", patterns: ["func (c *Controller) SetModelIdentity(ref, label, balanceURL, balanceKey string, imageInput, audioInput, videoInput *bool)", "func (c *Controller) activeModelRef() string", "func (c *Controller) activeBalance() (url, key string)"] },
  // tl1963：任务602 desktop persona 边界门随 persona 拼接层整体移除（用户
  // 20261203 拍板清理上游遗留），锚点退役——见 包137-交付-tl1963-1967-20261203.md。
  { feature: "任务602 desktop extras/identity 派生（镜像 boot 的标量折叠；签名演进为 cfg 入参形态随锚换代）", file: "desktop/app_model.go", patterns: ["func modelSwitchExtras(cfg *config.Config, ref string, entry *config.ProviderEntry)", "boot.HighSpeedModelsFor(cfg, entry.HighSpeedModels)"] },
  { feature: "任务602 跨族钉子族（活跃 turn 跨族快路径/身份重绑/tl1963 v4-pro 快路径钉）", file: "desktop/model_fast_path_active_turn_test.go", patterns: ["TestSetModelForTabCrossProviderFastPathDuringActiveWork", "TestSetModelForTabCrossProviderRebindsControllerIdentity", "TestSetModelForTabDeepSeekV4ProTakesFastPath"] },
  // 任务601 GLM 接入 per-request effort（334 词表门的 GLM 补全）。锚点锁两个机制：
  // ①探针词表——GLM 无显式 supported_efforts 时 PerRequestEfforts 必须等于
  // normalizeGLMEffort 输出域（探针空 ⇒ agent 词表门拒收 ⇒ 退回全量重建，实测
  // 5.3s/次）；②Stream 请求门旁路——resolved capability 被裁剪成二元
  // enabled|disabled，而 wire 层靠 reasoning_effort 承载 low..max，旁路缺席会让
  // 已 armed 的会话覆盖在下一轮直接报错。上游若还原裁剪或删旁路，GLM 切 effort
  // 退回 5 秒级重建或轮内失败。
  { feature: "任务601 GLM per-request effort 探针词表（对齐 normalizeGLMEffort 输出域，显式声明优先；探针判据扩 protocol==\"glm\" 直连形态）", file: "internal/provider/openai/mimo_request_effort.go", patterns: ["var zhipuRequestEffortVocabulary", "if (protocol == \"glm\" || IsZhipu(baseURL)) && !hasExplicitSupportedEfforts(configured) {"] },
  { feature: "任务601 GLM strength 请求门旁路本体（镜像 configuredEffort boot 例外）", file: "internal/provider/openai/effort.go", patterns: ["func (c *client) admitsGLMStrengthOverride(effort string) bool"] },
  { feature: "任务601 Stream 请求门接线（Validate 拒绝时经旁路复核）", file: "internal/provider/openai/openai.go", patterns: ["c.reasoning.Validate(c.model, req.EffortOverride); err != nil && !c.admitsGLMStrengthOverride(req.EffortOverride)"] },
  { feature: "任务601 GLM effort 验收测试（探针词表+strength 端到端到线）", file: "internal/provider/openai/effort_override_test.go", patterns: ["TestEffortOverrideGLMVocabulary", "TestEffortOverrideGLMStrengthsReachWire"] },
  // 任务606 MiMo effort none 裂缝修复（探针放行 none 而 Stream/boot 门拒绝的
  // 双门错位，与 601 的 zhipu 裂缝同机制）。修法与 601 不同：GLM 的二元裁剪是
  // 上游契约只能加旁路，MiMo 的 capability 缺 none 属漏列，直接补数据——
  // ①capability 词表：MiMo 分支列进 none（关思考档，normalizeMimoEffort 输出域
  // 成员），Stream reasoning.Validate 与 New 构造两道门自然通过；缺 none 时
  // armed 覆盖下一轮必报 UNSUPPORTED_REASONING_EFFORT，持久化 effort=none 则
  // New 直接失败；②New boot 白名单：MiMo 专属 case 收 none/low/medium/high
  // （generic OpenAI 枚举曾拒 none）；③探针面显式声明优先（镜像 GLM 分支，
  // 与 DeclaredReasoning 的 capability 替换同面）。上游若还原任一环，none 档
  // 切换重新出现「看似成功、下一条消息报错」的持续破中间态。
  { feature: "任务606 MiMo capability 补 none 档（探针词表=capability=normalizeMimoEffort 输出域）", file: "internal/provider/openai/reasoning_capability.go", patterns: ["case protocol == \"\" && IsMiMo(cfg.BaseURL):", "ReasoningOptions(\"\", \"none\", \"low\", \"medium\", \"high\")"] },
  { feature: "任务606 New boot 白名单 MiMo 专属 case（none 合法，显式声明覆盖）", file: "internal/provider/openai/openai.go", patterns: ["case protocol == \"\" && IsMiMo(cfg.BaseURL) && effort != \"\":", "uses MiMo thinking; effort must be none, low, medium, or high"] },
  { feature: "任务606 MiMo 探针面显式声明优先（镜像 GLM 分支）", file: "internal/provider/openai/mimo_request_effort.go", patterns: ["IsMiMo(baseURL) && !hasExplicitSupportedEfforts(configured)"] },
  { feature: "任务606 MiMo effort 验收测试（none 端到端到线+双门+显式声明拒绝）", file: "internal/provider/openai/effort_override_test.go", patterns: ["TestEffortOverrideMiMoNoneReachesWire", "TestEffortOverrideMiMoDeclaredEffortsRuleBothGates"] },
  // 任务 245：面板记忆键域级归一。三个锚点锁「键只经 workspacePanelMemoryRoot 产出」：
  // 映射函数本体（global→单键分支）+ 两条接线点（App 与 composition）的调用形状。
  // 上游若重新引入 `?? state.meta?.cwd` 兜底，Global 域面板记忆会重新按会话碎裂。
  { feature: "任务245 面板键域级映射（global 单键 + cwd 兜底禁入）", file: "desktop/frontend/src/store/layout.ts", patterns: ["export function workspacePanelMemoryRoot(scope: string | undefined, workspaceRoot: string | undefined): string {", "if (scope === \"global\") return \"\";"] },
  { feature: "任务245 面板键归一接线（App 侧）", file: "desktop/frontend/src/App.tsx", patterns: ["workspacePanelMemoryRoot(activeTab?.scope, activeTab?.workspaceRoot)"] },
  // 20261206（包141 随件换代）：composition 侧锚退役——useAppSessionComposition
  // 已被 tl2043 批2 围栏手术整删（可达性复核不可达），App 侧锚（上条）独守该接线。
  // 任务260 侧边栏「产物」「参考」两个 dock tab（复用任务114 聚合，挂 todoSidebar 实验族开关）：
  // 锚点锁「dock 面板组件存在 + App 两 tab 接线经 dockTabVisible 门控 + 模式可持久化」，
  // 上游若砍掉 tab 行或让模式被 normalize 吞掉，侧边栏扩展就静默缩回四 tab。
  { feature: "任务260 会话产物/参考 dock 面板（单变体复用 114 聚合）", file: "desktop/frontend/src/components/SessionSideFilesPanel.tsx", patterns: ["export function SideFilesDockPanel", "collectSessionSideFiles(items)"] },
  { feature: "任务260 App dock 两 tab 接线（门控+标签+体渲染）", file: "desktop/frontend/src/App.tsx", patterns: ["dockTabVisible(\"artifacts\")", "dockTabVisible(\"references\")", "SideFilesDockPanel"] },
  { feature: "任务260 dock 模式域级扩展（artifacts/references 可持久化+开关门）", file: "desktop/frontend/src/store/layout.ts", patterns: ["export function dockModeWithinSidebarGates"] },
  // 任务261 composer 历史导航安全化（上游 #10425，实验开关默认关）：锚点锁
  // 「↑ 触发收窄选项存在 + Composer 双接线（收窄判定+时钟面板）+ 渲染表落键」。
  // 上游若回退 ArrowUp 触发条件或砍掉渲染行，误触替换与开关自灭都会复发。
  { feature: "任务261 ↑ 触发收窄选项（默认关=旧行为）", file: "desktop/frontend/src/lib/composerKeyboard.ts", patterns: ["upStartsOnlyFromEmpty"] },
  { feature: "任务261 Composer 接线（收窄判定+时钟历史面板）", file: "desktop/frontend/src/components/Composer.tsx", patterns: ["upStartsOnlyFromEmpty: historyPickerEnabled", "<PromptHistoryPicker"] },
  { feature: "任务261 开关渲染表落键（防保存丢失）", file: "internal/config/render.go", patterns: ["experimental_prompt_history_picker"] },
  // 任务128 会话自主创建新项目：工具（52=纯分配 / 128=创建+once 写授权+项目注册）+
  // host 注册接线（executeOne ctx stamping → desktop 注册项目并开后台 tab）。
  // 三处锚点锁住整条链——丢任何一环，agent 建的项目就静默退化为「仅返回路径」。
  { feature: "任务128 open_isolated_worktree_project 工具（创建+once 写授权+注册边界）", file: "internal/tool/builtin/open_worktree_project.go", patterns: ["WorktreeProjectOpenerFromContext", "hostRegistered", "create_worktree = allocation only"] },
  { feature: "任务128 agent 侧 opener 传递（executeOne ctx stamping）", file: "internal/agent/execute_one.go", patterns: ["WithWorktreeProjectOpener(cctx, a.svc.worktreeProjectOpener)"] },
  { feature: "任务128 desktop 注册实现（项目 topic+后台 tab+幂等防重复）", file: "desktop/worktree_project_opener.go", patterns: ["func (o appWorktreeProjectOpener) OpenIsolatedWorktreeProject", "visibleProjectTabIDForRoot", "openProjectTabInactive"] },
  { feature: "任务128 boot Options 字段（host 能力下发）", file: "internal/boot/boot.go", patterns: ["WorktreeProjectOpener tool.WorktreeProjectOpener"] },

  // ── 任务 172：意见箱触达策略（T1 完成时 + T2 插话时 + 面板打开目录）───
  { feature: "任务172 nudge 子开关全链路（config 字段+父开关优先）", file: "internal/config/desktop_preferences.go", patterns: ["experimental_feedback_nudge", "func (c *Config) FeedbackNudgeEnabled()"] },
  { feature: "任务172 渲染表登记（漏渲染表=保存被静默丢弃）", file: "internal/config/render.go", patterns: ["experimental_feedback_nudge"] },
  { feature: "任务172 T1/T2 双触发+防死循环闸门", file: "internal/agent/feedback_nudge.go", patterns: ["FeedbackNudgeMarker", "feedbackNudgeCooldownTurns", "feedbackNudgeMaxPerTurn"] },
  { feature: "任务172 run_loop 注入点（T1 完成时 + T2 插话后）", file: "internal/agent/run_loop.go", patterns: ["maybeNudgeFeedbackCompletion", "maybeNudgeFeedbackSteer"] },
  { feature: "任务172 App 绑定 GetFeedbackInboxPath（先建目录再回路径）", file: "desktop/feedback.go", patterns: ["func (a *App) GetFeedbackInboxPath", "builtin.FeedbackInboxDir()"] },
  { feature: "任务172 面板打开目录按钮（清空左侧，复用 RevealPath）", file: "desktop/frontend/src/components/FeedbackPanel.tsx", patterns: ["feedbackInbox.openDir", "app.RevealPath(dir)"] },
  { feature: "任务172 设置页触达子项+开销说明文案", file: "desktop/frontend/src/locales/zh.ts", patterns: ["settings.feedbackNudge", "settings.feedbackNudgeHint"] },
  // ── 任务 530：turn 闭合回信提醒钩子（173 的覆盖件）──────────────
  { feature: "任务530 提醒本体（扫描+MarkNotified 一次性+可见注入）", file: "internal/agent/collab_reply_nudge.go", patterns: ["CollabReplyNudgeMarker", "owedRequireReplies", "MarkNotified(me, m.ID+\":\"+collabReplyNudgeKind)", "HostGeneratedUserMessage(a.withTurnPreferences(collabReplyNudgeMessage(due)))"] },
  { feature: "任务530 run_loop 注入点（172 T1 之前，欠回信优先拿轮次）", file: "internal/agent/run_loop.go", patterns: ["maybeNudgeCollabReply"] },
  { feature: "任务530 Options→svc 接线（nil=逐字零行为；gofmt 对齐后改锚 struct 字段声明形态）", file: "internal/agent/services.go", patterns: ["collabReplyNudge *CollabReplyNudgeConfig"] },
  { feature: "任务530 开关全链（config 字段+渲染表+setter）", file: "internal/config/config.go", patterns: ["session_collab_reply_nudge"] },
  // tl1741（3ae58d0e54）撤 collab 总开关常开后，dial（SessionCollabReplyNudge）是回信提醒唯一接线
  // 条件（boot.go 现场注释自证）——锚点随条件换代，resolver 后补半边未变。
  { feature: "任务530 boot 接线（tl1741 起 dial 唯一条件，executor 后补 resolver）", file: "internal/boot/boot.go", patterns: ["collabReplyNudge.ResolveSessionPath = executor.SessionPath", "if cfg.Agent.SessionCollabReplyNudge {"] },
  { feature: "任务530 已读未回扫描的存储读口（settled 不消失）", file: "internal/sessioncollab/sessioncollab.go", patterns: ["func (s *MailStore) InboxMessages"] },
  { feature: "任务530 面板开关+三语文案", file: "desktop/frontend/src/locales/zh.ts", patterns: ["settings.sessionCollabReplyNudge", "settings.sessionCollabReplyNudgeHint"] },
  // ── 任务 549：投影失效窗口治理（观测补口 + 失效即重建 + 面板语义）──
  // 三条都是行为修正：失效日志+重建 kick 被「函数还在但逻辑被顶掉」式 merge
  // 静默回退时，canonical 级读数暴涨会无痕复发，故逐条登记。
  { feature: "任务549 失效观测（带原因的结构化丢弃日志）", file: "internal/agent/preflight.go", patterns: ["func (a *Agent) invalidateProjection(reason string)", "agent: context projection invalidated", "agent: context projection not restored"] },
  { feature: "任务549 失效即重建（kick 门控+单飞）", file: "internal/agent/preflight.go", patterns: ["func (a *Agent) kickProjectionRebuild", "a.sess.rebuildPending.CompareAndSwap(false, true)", "projectionRebuildTimeout"] },
  // 任务549 content_edit rewind 触发者字段锚随 save_dag_plan.go 整删退役（DAG 写路径慢车道退役：tl1227 链裁决，tl1280① b69c9d53c 删核心 10 文件）；失效观测/重建面由 549 preflight 两锚继续把守。
  { feature: "任务549 面板失效标注（后端字段；742 波 gofmt 对齐后三空格形态）", file: "internal/agent/context_status.go", patterns: ["ProjectionValid   bool"] },
  { feature: "任务549 桌面桥接 projectionValid", file: "desktop/context_maintenance.go", patterns: ["json:\"projectionValid\""] },
  // 任务549 锚换代（tl1925 随件）：projectedTokens 读取上提进共享纯函数 resolveContextDisplayMetrics（lib/contextPanelUtils.ts），四面共用；面板仍守失效徽标与单源接入。
  { feature: "任务549 面板主读数 projected+失效徽标（tl1925 换代至共享单源）", file: "desktop/frontend/src/components/ContextPanel.tsx", patterns: ["context-panel__projection-stale", "resolveContextDisplayMetrics(context, info)"] },
  { feature: "任务549 共享 projectedTokens 单源实现（tl1925 拆分承接）", file: "desktop/frontend/src/lib/contextPanelUtils.ts", patterns: ["export function resolveContextDisplayMetrics", "context?.maintenance?.projectedTokens ?? 0"] },
  { feature: "任务549 失效标注三语文案", file: "desktop/frontend/src/locales/zh.ts", patterns: ["context.projectionInvalid", "context.projectionInvalidTitle"] },
  // ── 任务 545：会话 cwd 跟随会话（2026-10-06）────────────────────
  // 共享解析（546 同源）+ 实验开关（默认关，渲染表防静默丢）+ CLI/serve 两处接线。
  { feature: "任务545 会话项目根解析（meta.WorkspaceRoot，546 共用语义）", file: "internal/agent/session_workspace.go", patterns: ["func SessionWorkspaceRoot", "meta.WorkspaceRoot"] },
  { feature: "任务545 开关全链（config 字段 + 渲染表显式渲染）", file: "internal/config/config.go", patterns: ["experimental_session_cwd_follow"] },
  { feature: "任务545 渲染表（81/123 防丢：关态也渲染）", file: "internal/config/render.go", patterns: ["experimental_session_cwd_follow"] },
  { feature: "任务545 CLI resume 接线（显式 --dir 优先，关态零行为）", file: "internal/cli/session_cwd.go", patterns: ["func resumeWorkspaceRootOverride", "ExperimentalSessionCwdFollow"] },
  { feature: "任务545 serve 忙碌换绑接线（目标会话项目根 pin）", file: "internal/serve/session_cwd.go", patterns: ["func sessionCwdFollowRootOverride"] },
  { feature: "任务545 serve 构建缝（rootOverride 覆盖继承根）", file: "internal/serve/multisession.go", patterns: ["buildTaggedWithOptions", "sessionCwdFollowRootOverride(targetPath)"] },

  // ── 任务 570：投递可见性（c1 回执+查询 / c2 只读 peek，2026-10-07）────
  // 发送方对投递失败曾经完全无感知（queued 恒绿灯、降级回执无人能读）。
  // 泵定局写回执 → 按 id 查询 → 只读 peek 自己信箱，三处少一处链路就断。
  { feature: "任务570 c1 投递回执存储（结局词汇+attempts 续接+原子写）", file: "internal/sessioncollab/receipt.go", patterns: ["RecordDeliveryReceipt", "func (s *MailStore) DeliveryReceipt", "ReceiptFailedRetrying", "ValidDeliveryReceiptOutcome"] },
  { feature: "任务570 c1 泵定局写回执（降级/注入/拒绝/重试四类落盘）", file: "desktop/session_collab_delivery.go", patterns: ["p.recordDeliveryReceipt", "RecordReceipt: p.recordDeliveryReceipt"], anchorNote: "tl2011 波C1：CollabDelivery.RecordReceipt 注入字段迁 desktop/internal/desktop/session/collab_delivery_core.go；写回执 pump 方法留根" },
  { feature: "任务570 c1 get_message_status 查询工具（双方可查+pending 不假绿）", file: "internal/agent/collab_message_status_tool.go", patterns: ["NewGetMessageStatusTool", "get_message_status", "receiptStatusSemantics"] },
  { feature: "任务570 c2 peek_own_inbox 只读自读信箱（不 Claim 不写游标）", file: "internal/agent/collab_inbox_peek_tool.go", patterns: ["NewPeekOwnInboxTool", "peek_own_inbox", "peekInboxPreview"] },
  { feature: "任务570 c2 自读信箱的一次锁定读口（行+游标单次读，只读）", file: "internal/sessioncollab/sessioncollab.go", patterns: ["func (s *MailStore) InboxWithCursor"] },
  { feature: "任务570 两工具注册（协作工具集内无条件）", file: "internal/boot/boot.go", patterns: ["agent.NewGetMessageStatusTool(collab)", "agent.NewPeekOwnInboxAliasTool(collab)"] },
  { feature: "任务570 talk_to_session 增量字段（deliveryOutcome=pending+面板降级可见）", file: "internal/agent/session_collab_tools.go", patterns: ["deliveryOutcome", "steerDegradedByPanel", "deliveryDegradedByPanel"] },
  // ── 任务 152：todo 树状任务系统（2026-09-30）────────────────────
  // schema/校验在 evidence（树状状态机 + 终态 + 层级 ID），工具面在 builtin/todo，
  // agent 侧树列表跳过扁平 normalizer，前端树渲染 + 归档区——五处都要在。
  { feature: "任务152 树状校验状态机+终态+层级 ID（Go）", file: "internal/evidence/evidence.go", patterns: ["validateTreeSerialTodos", "func HierarchicalTodoIDs", "func TodoTerminalStatus", "ParentID string `json:\"parent_id,omitempty\"`"] },
  { feature: "任务152 todo_write 工具面（parent_id schema+归档迁移守卫）", file: "internal/tool/builtin/todo.go", patterns: ["\"parent_id\":{\"type\":\"string\",\"description\":\"Task 152 tree", "cannot be archived straight from", "cannot jump from in_progress to archived"] },
  { feature: "任务152 树列表跳过扁平 normalizer（tl1354 收敛进 evidence.NormalizeSerialTodoInput：显式 parent 树经 hasExplicitTodoParents 短路扁平整形）", file: "internal/agent/agent.go", patterns: ["todos = evidence.NormalizeSerialTodoInput(todos)"] },
  { feature: "任务152 前端树数据层（终态/深度/层级码/批次归档分区）", file: "desktop/frontend/src/lib/todoVisibility.ts", patterns: ["export function todoTerminalStatus", "export function todoTreeDepths", "export function todoHierarchyCodes", "export function partitionTodoBatches"] },
  { feature: "任务152 面板树渲染+归档区 TSX", file: "desktop/frontend/src/components/TodoPanel.tsx", patterns: ["function TodoTree", "function TodoArchive", "todobar__archive-toggle", "todobar__caret"] },
  { feature: "任务152 树/归档 CSS（theme token）", file: "desktop/frontend/src/styles.css", patterns: [".todobar__item--deep", ".todobar__caret", ".todobar__code", ".todobar__archive-toggle"] },
  { feature: "任务152 压缩摘要任务树快照段", file: "internal/agent/compact.go", patterns: ["## Task tree"] },
  // M4a zcodebridge：reasonix→zcode 实时注入通道（spawn app-server --stdio，
  // 冻结面 = 握手 fail-closed + session/list + sendText + session/events afterSeq）。
  // 接线锚点锁三处：env 门、双启动点、协议闸门——任一被 merge 丢掉 = 静默失联。
  { feature: "M4a zcodebridge 客户端与握手 fail-closed", file: "internal/zcodebridge/zcodebridge.go", patterns: ["ErrProtocolMismatch", "func Open(", "func (b *Bridge) handshake("] },
  { feature: "M4a zcodebridge sendText/events 冻结面", file: "internal/zcodebridge/inject.go", patterns: ["DeliveryStartNow", "requestedDelivery", "func (b *Bridge) SendText("] },
  { feature: "M4a zcodebridge serve 接线（env 门+启动点）", file: "internal/serve/zcodebridge.go", patterns: ["REASONIX_ZCODE_BRIDGE", "func (s *Server) startZcodeBridge()", "runZcodeBridge"] },
  { feature: "M4a zcodebridge 双启动调用点", file: "internal/serve/serve.go", patterns: ["s.startZcodeBridge()"] },
  // bus#3 邮件→注入接线：zcode 角色信箱投递成功后经 zcodebridge 给运行中会话
  // 打实时提醒（queue 语义）。失败语义 = 邮件留在收件箱（不丢不重），zcode 会话
  // 自觉轮询兜底。锚点锁四处：busmcp 回调面、两处投递点、serve 注入器——任一被
  // merge 丢掉 = reasonix→zcode「实时」半环静默断裂（只剩轮询）。
  { feature: "bus3 busmcp 投递后注入回调面", file: "internal/busmcp/inject.go", patterns: ["type MailInjector interface", "func (s *Server) notifyInjector("] },
  { feature: "bus3 event 投递点接线", file: "internal/busmcp/busmcp.go", patterns: ["s.notifyInjector(s.eventTarget, msg)"] },
  { feature: "bus3 send/spawn 投递点接线", file: "internal/busmcp/tools.go", patterns: ["rt.bus.notifyInjector(msg.To, msg)"] },
  { feature: "bus3 serve 注入器（queue 语义+邮件留存兜底）", file: "internal/serve/zcodebridgeinject.go", patterns: ["func injectBusMailVia(", "zcodebridge.DeliveryQueue", "mail stays in inbox"] },
  { feature: "bus3 serve 接线注入器与桥 workspace 解析", file: "internal/serve/serve.go", patterns: ["Injector: zcodeMailInjector{s: s}", "zcodeBridgeWorkspace atomic.Pointer[string]"] },
  // ── bus#1：talk_to_session 放行 zcode- 合成联系人（reasonix 会话可发信 bus）──
  // 三处锚点锁整条链：agent 侧目录未命中后的 bus 联系人回退（放行本体）、config 侧
  // 联系人表/信箱目录的 live 解析（唯一数据面）、busmcp 复用同一张校验表（单源，
  // 防端点与 agent 两侧判表规则漂移）。丢任何一环，回退要么失活要么与端点不一致。
  { feature: "bus#1 talk_to_session 放行 zcode- 合成联系人（agent 回退）", file: "internal/agent/session_collab_tools.go", patterns: [
    "BusContacts func() []string",
    "func (t talkToSessionTool) resolveBusContact",
    "resolved, busOK := t.resolveBusContact(p.To)",
    "if !busOK {",
    "viaBus = true",
    "mail := t.mailStoreFor(viaBus)",
    "func (t talkToSessionTool) mailStoreFor(viaBus bool)",
    "if viaBus {",
    "busDir, limit := config.BusMailSettingsLive()",
    "dir = busDir",
    "return sessioncollab.NewMailStoreWithHopLimit(dir, limit)",
  ] },
  { feature: "bus#1 bus 联系人表 live 解析与角色表单源校验（config）", file: "internal/config/bus.go", patterns: ["func ValidateBusRoles", "func BusContactsLive", "func BusMailDirLive", "var BusRolePattern"] },
  { feature: "bus#1 busmcp 复用 config 角色表校验（单源）", file: "internal/busmcp/busmcp.go", patterns: ["config.ValidateBusRoles(cfg.Roles)"] },

  // ── 任务 428：ask 面板投递门（2026-10-01）────────────────────────
  // 现场面：折叠条到了、面板从未弹出（turn 运行中 ask 双向干等）。
  // 两条吞没路径都要在：C1 残留 cancelRequested 不吞 ask（judgeAskArrival）、
  // C2 兼容激活不清空存活 prompt 等待（decideActivationPrompt，#6429 锚点
  // 语义保持）；打点三方按 prompt id + turn id 关联：前端 feature=ask-panel、
  // Go [ask-panel] emit 行、406 interrupted-turn-recovery 记录。
  { feature: "任务428 ask 面板投递门纯判定（C1/C2）", file: "desktop/frontend/src/lib/askPanelGate.ts", patterns: ["export function judgeAskArrival", "clearCancelResidue", "export function decideActivationPrompt", "resetPromptAnchor"] },
  { feature: "任务428 ask 面板投递门 reducer 接线", file: "desktop/frontend/src/lib/useController.ts", patterns: ["judgeAskArrival(", "decideActivationPrompt({", "reportAskPanelVerdict", "\"ask-panel\""] },
  { feature: "任务428 ask 打点（Go emit 侧）", file: "internal/control/controller.go", patterns: ["[ask-panel] ask request emitted", "[ask-panel] ask request emit failed"] },

  // 任务436（20261001 批十小件）：过长用户侧消息默认折叠限高。（任务437 心跳续跑锚点随 437 分支登记）
  { feature: "任务436 用户消息折叠限高（组件+阈值）", file: "desktop/frontend/src/components/Message.tsx", patterns: ["USER_MSG_FOLD_LINE_THRESHOLD", "estimateUserMessageLines", "msg-fold--clamped", "msg-fold__toggle"] },
  { feature: "任务436 用户消息折叠 CSS", file: "desktop/frontend/src/styles.css", patterns: [".msg-fold--clamped", ".msg-fold__toggle"] },
  // 任务446（20261002 批十一）：排队引导消息 hover 浮层预览（436 估行器抽轻量 lib 供复用）。
  { feature: "任务446 估行器轻量抽出（lib/messageFold）", file: "desktop/frontend/src/lib/messageFold.ts", patterns: ["USER_MSG_FOLD_LINE_THRESHOLD", "estimateUserMessageLines", "0x2e7f"] },
  { feature: "任务446 排队引导 hover 浮层（组件）", file: "desktop/frontend/src/components/ComposerGuidanceShelf.tsx", patterns: ["guidanceRowIsTruncated", "GUIDANCE_ROW_VISIBLE_LINES", "openHoverCard", "guidance-hover-preview"] },
  { feature: "任务446 排队引导 hover 浮层 CSS", file: "desktop/frontend/src/styles.css", patterns: [".guidance-hover-preview", "data-clipped"] },
  // 任务466（20261006）：引导队列全选（头栏三态勾选，与单选同一闸门）+ 批量栏丢弃按钮横排修复。
  { feature: "任务466 引导队列全选（头栏三态+共享闸门）", file: "desktop/frontend/src/components/ComposerGuidanceShelf.tsx", patterns: ["onToggleSelectAll", "composer-guidance-head__selectall", "rowSelectable"] },
  { feature: "任务466 批量丢弃按钮横排（专用文本按钮类）", file: "desktop/frontend/src/styles.css", patterns: [".composer-guidance-batchbar__dismiss", "white-space: nowrap"] },
  { feature: "任务466 全选接线（composer 全/无切换）", file: "desktop/frontend/src/components/Composer.tsx", patterns: ["toggleGuidanceSelectAll"] },
  // 任务 339（上游 #10970 并用）：replay 预算双保险的第二道——触顶有出路。
  // 锚点锁「所有权证明→内存折叠→失败原样透出」的形状：fold 只在 ledger 仍
  // 等于本 runtime 基线时触发（防丢别的 writer 的新 turn），DAG 日志与非
  // limit 错误一律原样拒绝；auto 旋进 cap 分支带上游 fold-only-if-shrinks
  // 纪律（折不缩则留+可检索 WARN）。
  { feature: "任务339 replay 超限 Save 自救（所有权证明+内存折叠）", file: "internal/agent/save_replay_rescue.go", patterns: [
    "func (s *Session) rescueReplayLimitedEventLog(",
    "errors.As(cause, &limitErr)",
    "diskRevision != base.revision",
    "compact-replay-limit",
  ] },
  { feature: "任务339 Save probe 修复路径接线", file: "internal/agent/save.go", patterns: [
    "s.rescueReplayLimitedEventLog(path, msgs, rescueDigest, err)",
  ] },
  { feature: "任务339 classify 路径接线", file: "internal/agent/save_listing_projection.go", patterns: [
    "s.rescueReplayLimitedEventLog(path, msgs, digest, err)",
  ] },
  { feature: "任务339 auto cap 折叠缩水守卫（上游 fold-only-if-shrinks；判据收敛为 EventsFoldProfitable 调用形态，tl1285 起实测收益 probes 接管终裁）", file: "internal/agent/session_events.go", patterns: [
    "fold would not shrink it",
    "if EventsFoldProfitable(logSize, contentBytes) {",
  ] },
  // 任务 340（上游 #10778 / #10254）：中断轮保留 provider 真错误。四道闸：
  // wire 契约常量（前端按 kind==="cancelled" 区分用户停止与真失败）、持久化
  // 摘要（写时脱敏，reload 后真错误仍在）、历史 notice 拼接、live reducer
  // 透出（吞错误分支补 warn 行）——任何一道被 merge 丢掉，#10254 复发。
  { feature: "任务340 FailureKindCancelled wire 契约常量", file: "internal/provider/failure_diagnostic.go", patterns: [
    "FailureKindCancelled = \"cancelled\"",
    "d.Kind = FailureKindCancelled",
  ] },
  { feature: "任务340 中断轮持久化真错误摘要（写时脱敏+定长）", file: "internal/agent/agent.go", patterns: [
    "func interruptedFailureSummary(",
    "secrets.RedactError(err)",
    "FailureSummary:          failureSummary",
  ] },
  { feature: "任务340 历史 reload notice 携带失败摘要", file: "desktop/internal/desktop/history/history_notice_rows.go", patterns: [
    "recovery.FailureSummary != \"\"",
    "detail += recovery.FailureSummary",
  ], anchorNote: "tl2071 行转换器族出包（interruptedTurnHistoryNotice→InterruptedTurnNotice 迁 dhist；patterns 不变）" },
  { feature: "任务340 live reducer 中断分支透出真错误（cancelled 除外）", file: "desktop/frontend/src/lib/useController.ts", patterns: [
    "e.diagnostic.kind !== \"cancelled\" && !s.streamInterruptNoticeShown",
  ] },
  // 任务437（20261001 批十小件）：心跳复用已有会话续跑。（任务436 折叠限高锚点随 436 分支登记）
  { feature: "任务437 心跳续跑模式（Go 引擎）", file: "desktop/internal/desktop/heartbeat/engine.go", patterns: ["reuseSession,omitempty", "ReuseMode", "FreshConversationMode"] },
  { feature: "任务437 心跳续跑（agent 工具面）", file: "internal/tool/builtin/heartbeat_tasks.go", patterns: ["ReuseSession", "reuseSession"] },
  { feature: "任务437 心跳续跑（前端开关+绑定行）", file: "desktop/frontend/src/custom/features/heartbeat/HeartbeatTaskEditor.tsx", patterns: ["reuseSession", "heartbeat-editor__bound-topic"] },
  { feature: "任务437 心跳续跑 CSS", file: "desktop/frontend/src/custom/features/heartbeat/heartbeat.css", patterns: [".heartbeat-reuse-badge", ".heartbeat-editor__bound-id"] },
  // 任务 249：GC 经 servepool 网关的显式接管必须先过 desktop 弹窗闸门——
  // pooled serve 是子进程，marker watcher 只覆盖租约冲突路径；无租约冲突时
  // 旧链路 204 静默成功、桌面零反馈。锚点锁三处：网关拦截（转发前闸门）、
  // 桌面闸门（复用弹窗桥 + 接受即释放租约）、启动接线——丢任何一环 =
  // GC 接管再次静默成功。
  { feature: "任务249 网关接管闸门（转发前拦截）", file: "internal/servepool/gateway.go", patterns: ["takeoverGate TakeoverGateFunc", "gateTakeover(w, r, id)", "tail == \"takeover-session\""] },
  { feature: "任务249 桌面接管闸门（弹窗桥 + 释放租约）", file: "desktop/servepool_takeover_gate.go", patterns: ["func (a *App) servePoolTakeoverGate", "registerTakeoverPending(marker)", "func (a *App) yieldTabsToGatewayTakeover"] },
  { feature: "任务249 闸门接线（startServePool）", file: "desktop/servepool_host.go", patterns: ["a.installServePoolTakeoverGate(gw)"] },
  // 任务 276：输入框易失焦。三探针（epoch bump / IME 组合被打断 / 焦点恢复
  // 被取消）统一走 composer-focus 通道落 desktop.log；修复 b = focus 落位
  // 校验 + 有界帧内重试 + 禁用翻转自愈（runtimeState.unknown 等瞬时态静默
  // 夺焦后归还）。锚点锁探针与自愈两侧——merge 丢任何一侧，复发即失证据。
  { feature: "任务276 焦点三探针（composer-focus 通道）", file: "desktop/frontend/src/components/Composer.tsx", patterns: ["draft epoch bumped", "focus restore cancelled by draft epoch", "focus restore exhausted retries"] },
  { feature: "任务276 IME 组合打断探针", file: "desktop/frontend/src/lib/useComposerImeGuard.ts", patterns: ["ime composition interrupted by focus loss", "ime composition interrupted by unmount"] },
  { feature: "任务276 禁用翻转焦点自愈", file: "desktop/frontend/src/components/Composer.tsx", patterns: ["focus restored after disable flip", "composerInputWasFocusedRef"] },
  // 任务 278：快捷指令弹窗宽度链（核心加宽 3ccd3d2b9，此处钉住防顶掉）——
  // wide shell 持有宽度（900px+视口兜底）、内容块填充不设内层下限、行内
  // 内容列可收缩（min-width:0 防超长无空格内容把行撑出横向滚动条）。
  { feature: "任务278 快捷指令弹窗宽度链", file: "desktop/frontend/src/styles.css", patterns: ["settings-quick-commands--wide {\n  width: 100%;", "settings-quick-commands__row > textarea.mem-input {\n  flex: 2 1 52%;", "任务 278 防反弹"] },
  // 任务656：外壳 900px→1100px（视口兜底 min(..., 100vw-32px) 不变，278 的
  // 「视口兜底」语义原样保留，只放大默认宽度）。
  // 任务721：width 单写从未真正生效——同元素 .modal 的 max-width:440px 恒钳制
  // （max-width 胜 width，与级联顺序/特异性无关），须 width+max-width 双写。
  { feature: "任务278+656+721 wide 弹窗外壳（1100px 双写+视口兜底）", file: "desktop/frontend/src/components/ProviderAccessSettings.css", patterns: ["width: min(1100px, calc(100vw - 32px));\n  max-width: min(1100px, calc(100vw - 32px));"] },
  // 任务 323：multi_edit 引导——正文裁决是描述改文案（不放 AGENTS.md/技能）：
  // multi_edit 前置 WHEN TO USE 触发句、edit_file 尾部互引，加中文触发词
  // （172 惯例）。锚点锁双侧指路，merge 静默丢任一侧即报。
  { feature: "任务323 multi_edit WHEN TO USE 触发句+中文触发词", file: "internal/tool/builtin/multiedit.go", patterns: ["WHEN TO USE: modifying 2+ places in the same file", "INSTEAD of chained edit_file calls", "同文件多处修改", "批量修改"] },
  { feature: "任务323 edit_file 尾部互引 multi_edit", file: "internal/tool/builtin/editfile.go", patterns: ["For multiple edits in one file (同文件多处修改), prefer multi_edit (atomic batch)"] },
  // 任务 324：反馈触发规则定稿（2026-09-26 用户批准）内嵌 submit_feedback
  // 描述——4 触发全带证据 / 5 不触发 / 三闸（≤2 条每会话、≤5 行带标签、
  // ≥5 分钟或 ≥3 轮才投）。低噪声优先：merge 丢规则段即失守，锚点锁死。
  { feature: "任务324 submit_feedback 4 触发+5 不触发", file: "internal/tool/builtin/feedback.go", patterns: ["(A) a tool or guard misbehaved", "(B) docs or a tool description contradicts actual behavior", "3+ times in a row", "(D) the user explicitly asks", "nice-to-have suggestions", "a topic already in the inbox"] },
  { feature: "任务324 submit_feedback 成本三闸+172 中文触发词保留", file: "internal/tool/builtin/feedback.go", patterns: ["at most 2 notes per session", "at most 5 lines", "[bug], [gap], or [docs]", "5+ minutes or 3+ wasted rounds", "意见箱, 反馈, 记一条意见"] },
  // 任务 348：会话身份与职责结构化字段（三层架构角色字段化）。锁三处——
  // ①枚举闭集（human|main|sub|heartbeat|system，无第七种私造值）②presence-
  // based 写入（旧调用不清新字段=零迁移）③通讯录行带出（omitempty 形状
  // 不变）。merge 丢任一处，字段会静默退化回纯 purpose 而构建不红。
  { feature: "任务348 身份枚举闭集+扫描器带出", file: "internal/sessioncollab/sessioncollab.go", patterns: ["IdentityHeartbeat", "NormalizeIdentityType", "ScanDirMeta", "identityType,omitempty"] },
  { feature: "任务348 SetSessionDuty presence 写入", file: "internal/agent/branch.go", patterns: ["func SetSessionDuty(", "identity_type,omitempty"] },
  { feature: "任务348 工具面加参与通讯录行导出", file: "internal/agent/session_collab_tools.go", patterns: ["SetSessionDuty(session, p.Purpose", "identityDomain,omitempty"] },
  // 任务 396（上游 #11311 → #11327）：Windows 非 UTF-8 code page 的 shell 输出
  // 乱码。解码收口在 RunForeground（转录/工具卡的唯一输出来源），级联 = 严格
  // UTF-8 直通 → 控制台输出码页 → ANSI 码页 →（中文系统）GB18030，全拒则回落
  // 原文字节。锚点锁三处：入口接线、Windows 码页候选映射、回落语义——丢任何
  // 一处，GBK 输出重新以 U+FFFD 进转录。
  { feature: "任务396 shell 输出码页解码（RunForeground 收口）", file: "internal/shellrun/runner.go", patterns: ["decodeConsoleOutput(collector.combined.String())", "utf8SafeTrimTail(combined, tool.OutputTailMaxBytes)"] },
  { feature: "任务396 Windows 码页候选映射（控制台输出码页优先）", file: "internal/shellrun/codepage_windows.go", patterns: ["windows.GetConsoleOutputCP", "encodingForCodePage", "chineseSupersetDecoder"] },
  { feature: "任务396 解码失败回落原文（不阻断不崩）", file: "internal/shellrun/codepage.go", patterns: ["utf8.ValidString(raw)", "tryDecodeCodePage", "return raw"] },
  // 任务 397（上游 #11329/#11323/#11247）：MemoryBench 评测有效性。三处对照中
  // 两处同源修复：mb-contradiction 负向匹配词边界（"pnpm install" 含子串
  // "npm install"，裸负向=结构性永假）+ memory-off 对照臂空隔离 state home
  // （种子不再落在 agent 经 shell env 可读的磁盘路径）。#11323 经核对 fork 已
  // 隔离（verify.sh 延迟投放+临时 workdir），锚点锁修复两处——被 merge 丢掉
  // 即评测数字重新失真。
  { feature: "任务397 mb-contradiction 负向匹配词边界", file: "benchmarks/memorybench/tasks/mb-contradiction/verify.sh", patterns: ["grep -qE \"(^|[^A-Za-z])npm install\""] },
  { feature: "任务397 memory-off 臂空隔离 state home", file: "cmd/e2ebench/memorybench.go", patterns: ["e2ebench-memoff-", "cfg.policy == \"memory-off\""] },
  // 任务 401（上游 #11168 → #11188）：侧栏品牌 logo 随主题强调色着色。svg 资产
  // 不动，改成 masked span 用 --accent 上色；锚点锁三处——App.tsx 渲染点两形态
  // 不再出 <img>、CSS 用 var(--accent) 走 SVG mask、暗色 brightness/invert 规则
  // 不再认领 .sidebar__brand-logo（否则强调色被压成纯白）。丢任何一处，logo
  // 回退成固定品牌蓝或被反相成白。20261206（包141 随件换代）：SidebarRegion
  // 渲染点锚退役——该文件已被 tl2043 批2 围栏手术整删，渲染点并入 App.tsx 单锚。
  { feature: "任务401 侧栏 logo 强调色 mask（App.tsx 渲染点）", file: "desktop/frontend/src/App.tsx", patterns: ["<span role=\"img\" aria-label=\"Reasonix\" className=\"sidebar__brand-logo sidebar__brand-logo--workbench\" />", "<span role=\"img\" aria-label=\"Reasonix\" className=\"sidebar__brand-logo\" />"] },
  { feature: "任务401 侧栏 logo 强调色 mask（CSS 上色与暗色规则解绑）", file: "desktop/frontend/src/styles.css", patterns: ["background-color: var(--accent);", "-webkit-mask-image: url(\"./assets/logo-wordmark.svg\");", ":root[data-theme=\"dark\"] .welcome__brand-logo {"] },
  // 任务 358（上游 #11168 同源）：新建对话按钮随主题色。实现本就走 --grad /
  // --accent-text 主题变量派生（零 CSS 改动），锚点锁合同测试存续——测试钉住
  // 按钮五个变体块零硬编码色 + 深浅主题对照矩阵（light 蓝 #2f5fa8 / dark 默认
  // 橙 #d97757 / graphite 橙 #ff6a3d/#ff5a2c），测试被删或断言松动即红。
  { feature: "任务358 新建对话按钮主题随动合同测试", file: "desktop/frontend/src/__tests__/sidebar-new-button-theme.test.ts", patterns: ["base button paints var(--grad)", "no sidebar__new block carries the retired fixed blue #0153e5", ":root derives --grad from var(--accent) (theme flow-through)"] },
  // 任务 400（上游 #11272 → #11282）：会话历史加载失败显示原因。固定文案升级为
  // 「摘要 + 读端自身错误」——锚点锁四处：hydrateFailureDetail 纯函数（无因不拼、
  // 同文不重）、loadTimed 错误入参 historyLoadCause 接线、hydrate_error 走 detail
  // 模板而 local_notice 保摘要、resume/channel 捕获错误透传 failSessionNavigation。
  // 丢任何一处，banner Details 重新只剩固定标题，真实因由再次不可见。
  { feature: "任务400 失败原因合成 helper", file: "desktop/frontend/src/lib/hydrateErrorState.ts", patterns: ["export function hydrateFailureReason", "export function hydrateFailureDetail", "reason === summary"] },
  { feature: "任务400 历史读端错误入 hydrate_error", file: "desktop/frontend/src/lib/useController.ts", patterns: ["(err) => { historyLoadCause = err; }", "historyLoadCause,", "text: t(\"history.failedLoadHistory\")"] },
  { feature: "任务400 导航失败透传 cause", file: "desktop/frontend/src/lib/useController.ts", patterns: ["tabId: string, cause?: unknown", "failSessionNavigation(navigationSeq, targetTabId, resumeErr)", "failSessionNavigation(navigationSeq, tabId, channelErr)"] },
  { feature: "任务400 详情文案三语 i18n", file: "desktop/frontend/src/locales/zh.ts", patterns: ["history.failedLoadHistoryDetail", "history.failedOpenSessionDetail", "{reason}"] },
  // 任务 320：跨会话收件箱（历史查询/筛选/保留期 + 五桶聚合 + revision/
  // dismiss 落库两契约）。锁索引核心、传输层 Prune/History、只读查询工具、
  // boot 注册、Wails 面、面板组件与 locale——任一侧被上游 merge 摘掉，
  // 收件箱都会静默少一块而构建不红。
  { feature: "任务320 收件箱索引核心（五桶/保留/revision）", file: "internal/collabinbox/collabinbox.go", patterns: ["func (s *Store) List(", "BucketAutomation", "ApplyRetention", "revisionOf"] },
  { feature: "任务320 传输层 History+PruneInbox+Kind", file: "internal/sessioncollab/sessioncollab.go", patterns: ["func (s *MailStore) History", "PruneInbox", "Kind string"] },
  { feature: "任务320 query_collab_mail 只读查询工具", file: "internal/agent/query_collab_mail_tool.go", patterns: ["query_collab_mail", "applyRetention=false"] },
  { feature: "任务320 查询工具 boot 注册", file: "internal/boot/boot.go", patterns: ["NewQueryCollabMailAliasTool(collab)"] },
  { feature: "任务320 Wails 收件箱面", file: "desktop/internal/desktop/collab/collab_inbox_app.go", patterns: ["func ListMail(", "func Decide(", "func SetRetention("] },
  { feature: "任务320 收件箱面板组件", file: "desktop/frontend/src/components/CollabInboxPanel.tsx", patterns: ["collab-inbox-panel__bucket", "SetCollabMailRetention", "ListCollabMailChains"] },
  { feature: "任务320 收件箱三语 locale", file: "desktop/frontend/src/locales/zh.ts", patterns: ["collabInbox.title", "collabInbox.bucket.approval"] },
  // 任务 320 UI 规格（20261002 用户钦定）：面板入口进左下角图标行（与回收站/
  // 自动化/设置同排，邮箱图标）。锁 App.tsx 接线与三语键——图标行是常驻入口，
  // 被 merge 摘掉则面板退回仅设置可达。
  { feature: "任务320 左下角图标行入口（邮箱图标+开合接线；856 两图标合一进 CollabHub，未读数为邮箱语义残留）", file: "desktop/frontend/src/App.tsx", patterns: ["setCollabHubOpen(true)", "sidebar.collabHub", "collabInboxUnread"] },
  { feature: "任务320 图标行入口三语 locale", file: "desktop/frontend/src/locales/zh.ts", patterns: ["sidebar.collabInbox"] },
  // 任务 409 群聊式协作视图（20261009）：只读观察窗——聚合面（Go）+ 面板组件
  // + 图标行入口 + 三语。状态词汇必须与 get_session_status 同源
  // （CollabStatusRecords），任一侧被 merge 摘掉则视图报错或各说各话。
  { feature: "任务409 共享忙闲判定导出", file: "internal/agent/session_collab_tools.go", patterns: ["func CollabStatusRecords("] },
  { feature: "任务409 Wails 只读聚合面", file: "desktop/collab.go", patterns: ["func (a *App) GetCollabViewOverview(", "func (a *App) ListCollabChannels(", "func (a *App) ReadCollabChannel("] },
  { feature: "任务409 聚合面测试（≥3 会话/四态/往来只算已投递）", file: "desktop/collab_view_app_test.go", patterns: ["TestGetCollabViewOverviewAggregatesRoster", "TestCollabViewCardForPicksCurrentCard"] },
  { feature: "任务409 群聊面板组件", file: "desktop/frontend/src/components/CollabGroupPanel.tsx", patterns: ["collab-group-panel__session", "GetCollabViewOverview", "COLLAB_GROUP_POLL_MS"] },
  { feature: "任务409 面板测试（≥3 同屏/空态/失败≠空态）", file: "desktop/frontend/src/__tests__/collab-group-panel.test.tsx", patterns: ["acceptance: ≥3", "must never render as the healthy empty state"] },
  { feature: "任务409 图标行群聊入口（856 合一：MessagesSquare 保留为 CollabHub 图标）", file: "desktop/frontend/src/App.tsx", patterns: ["MessagesSquare size={16}", "setCollabHubOpen(true)", "sidebar.collabHub"] },
  { feature: "任务409 三语 locale（856 侧栏键改名 collabHub；面板状态键不变）", file: "desktop/frontend/src/locales/zh.ts", patterns: ["sidebar.collabHub", "collabGroup.state.unknown", "collabGroup.note"] },
  { feature: "任务409 面板 CSS", file: "desktop/frontend/src/styles.css", patterns: [".collab-group-panel__state--running", ".collab-group-panel__fanoutcell--read"] },
  // 任务 320 余段（20261003）：a 的面板侧日期升/降切换——索引层 Query.Order
  // 双序早已在，缺的是 Wails 透传与面板控件；锁 Go 参数、控件类与三语键，
  // 任一侧被摘则排序切换静默失灵。
  { feature: "任务320 面板日期排序切换（Wails 透传）", file: "desktop/internal/desktop/collab/collab_inbox_app.go", patterns: ["order string", "Order:            order"] },
  { feature: "任务320 面板日期排序切换（控件+透传）", file: "desktop/frontend/src/components/CollabInboxPanel.tsx", patterns: ["collab-inbox-panel__ordertoggle", "collabInbox.order.${name}", "showDismissed, order)"] },
  { feature: "任务320 面板日期排序切换三语 locale", file: "desktop/frontend/src/locales/zh.ts", patterns: ["collabInbox.order.desc", "collabInbox.order.asc"] },
  // 任务 320 遗留 #1（320n）：图标行收件箱未读徽标——只读计数 Wails 方法
  // （applyRetention=false，徽标路径绝不 prune）+ 面板开合刷新 hook + 按钮接线。
  { feature: "任务320n 未读徽标只读计数 Wails 方法", file: "desktop/internal/desktop/collab/collab_inbox_app.go", patterns: ["func CountUnread(", "Unread: true"] },
  { feature: "任务320n 未读徽标 hook 与绑定", file: "desktop/frontend/src/components/CollabInboxPanel.tsx", patterns: ["useCollabInboxUnreadCount", "CountUnreadCollabMail"] },
  { feature: "任务320n 图标行按钮徽标接线", file: "desktop/frontend/src/App.tsx", patterns: ["useCollabInboxUnreadCount", "sidebar__utility-badge"] },
  // 任务 349：群聊通道——channel 实体（SQLite+md 导出）+ 发布订阅展开单发
  // （复用 309 MailStore，铁律 8 无第二投递通道）+ per-recipient delivered/
  // read + 429 治理（错峰/followup/小时上限）+ 取消消息（20261002 增量：
  // 发送方墓碑 + 拦 queued + 在途 drain 投递前重查；已投递副本不追回）。
  // 锁实体层、四工具与注册。
  { feature: "任务349 channel 实体+展开单发+429 治理", file: "internal/collabchannel/collabchannel.go", patterns: ["DrainFanout", "ErrHourlyCap", "ExportMarkdown", "s.mail.Deliver("] },
  { feature: "任务349 取消消息（墓碑+拦 queued+在途重查）", file: "internal/collabchannel/collabchannel.go", patterns: ["func (s *Store) Cancel(", "ErrNotSender", "state != \"queued\"", "cancelled_at"] },
  { feature: "任务349 四工具（查看/获取/发送/取消）", file: "internal/agent/channel_tools.go", patterns: ["channel_list", "channel_read", "channel_send", "channel_cancel", "channelSpawn"] },
  { feature: "任务349 四工具 boot 注册（tl2178 channel 七合一换代：channel(action=...) 聚合件+旧名别名过渡）", file: "internal/boot/boot.go", patterns: ["agent.NewChannelTool(collab)"] },
  // 任务 349 挂账 note①（20261003 增量，inbox 群标识）：fan-out 落箱信带
  // 群来源戳（channel 名，投递时点快照），收件箱索引透出 Channel 条目字段，
  // 面板以 #名 chip 标注列表行与对话链条目——群消息不再与点对点信无法区分
  // （chf_ 前缀混显挂账收口）。戳只做来源呈现，不动 320 五桶分类（那是
  // Kind 戳 note② 的职责，由 409view 分支承载，合并时两条 Deliver 字段取并集）。
  { feature: "任务349n1 fan-out 群来源戳（传输字段+投递打戳）", file: "internal/sessioncollab/sessioncollab.go", patterns: ["Channel string"] },
  { feature: "任务349n1 DrainFanout 投递带频道名", file: "internal/collabchannel/collabchannel.go", patterns: ["JOIN channels c ON c.id = m.channel_id", "Channel: j.channel"] },
  { feature: "任务349n1 收件箱条目群标识（索引+面板 chip）", file: "internal/collabinbox/collabinbox.go", patterns: ["Channel string", "Channel:      m.Channel"] },
  { feature: "任务349n1 面板群标识 chip（列表行+对话链）", file: "desktop/frontend/src/components/CollabInboxPanel.tsx", patterns: ["collab-inbox-panel__channel", "#{entry.channel}"] },
  // 任务 448（384 组件层收尾 + 445 调研借鉴 B1/B3）：更早历史请求的闸收敛为
  // 「hasOlder + loading 两态」，四个入口共用 historyOlderGates 一份判定；触发
  // 半径改两视口预取。锚点锁共享谓词本体 + 四个调用点各自的接线——任何一个
  // 入口被改回自带 `running`/`olderHistoryError` 闸，384 的 controller 层解锁就
  // 又被组件层挡死（445 调研 §2.3 的同形复发）。
  { feature: "任务448 更早历史闸单一判定（共享谓词+预取半径）", file: "desktop/frontend/src/lib/historyOlderGates.ts", patterns: ["export function canRequestOlderHistory", "export function olderHistoryTriggerPx", "state.hasOlderHistory !== false"] },
  { feature: "任务448 滚动/按钮/自动填充闸接线", file: "desktop/frontend/src/components/Transcript.tsx", patterns: ["canRequestOlderHistory({ hasOlderHistory, loadingOlderHistory })", "olderHistoryTriggerPx(element.clientHeight)"] },
  { feature: "任务448 加载更早按钮可见性接线", file: "desktop/frontend/src/components/TranscriptViewport.tsx", patterns: ["canRequestOlderHistory({ hasOlderHistory: projection.hasOlderHistory, loadingOlderHistory })"] },
  { feature: "任务448 问题跳转闸接线", file: "desktop/frontend/src/lib/useTranscriptHistoryNavigation.ts", patterns: ["canRequestOlderHistory({ loadingOlderHistory })"] },
  { feature: "任务448 wheel/key 触发共用预取半径", file: "desktop/frontend/src/lib/useTranscriptKernel.ts", patterns: ["olderHistoryTriggerPx(element.clientHeight)"] },
  // 任务448收尾（445 调研 §1.5-2）：组件层闸拒绝留痕。此前组件层拒绝零日志，
  // 装机取证只能靠 history.older-request 缺席反推；现在 explain 回答"为什么拒"、
  // 发射器转换式去重（同因连续拒绝只记首条），接入 controller 同域 history-paging。
  { feature: "任务448收尾 闸拒绝留痕（explain+转换式发射器）", file: "desktop/frontend/src/lib/historyOlderGates.ts", patterns: ["export function explainOlderHistoryGate", "export function createOlderHistoryGateLogger"] },
  { feature: "任务448收尾 requestOlder 拒绝分支接线 history-paging", file: "desktop/frontend/src/components/Transcript.tsx", patterns: ["reportOlderGateBlock.current?.(", "explainOlderHistoryGate({ hasOlderHistory, loadingOlderHistory })", 'reportFrontendLog("history-paging"'] },
  // 任务445修复：identity-retry 绕过 loading 闸。切模型 snapshot bump revision →
  // 在途更早页时代错配 → retry 重入时外层仍持有 historyOlderLoading，旧闸把
  // 重试短路成静默丢弃（"older page abandoned"，用户需再滚一次）。锚点锁
  // isRetry 绕行条件 + retry 发射点仍在（缺一即红）。
  { feature: "任务445 identity-retry 绕过 loading 闸（isRetry 短路修复）", file: "desktop/frontend/src/lib/useController.ts", patterns: ["if (!isRetry && state?.historyOlderLoading) {", "const generationMatches = sameGeneration(sessionGeneration, current.meta?.sessionGeneration);", "if (sameTranscript && generationMatches && !isRetry) return await loadOlder(targetTabId, targetTurn, trigger, true);"] },
  // 任务441：排队引导消息六点手柄拖拽排序，替换 266-A 的上移/下移按钮。
  // 锚点锁两半：手柄是唯一拖源（卡片本体不再 draggable）+ 落点仍走既有
  // onMove 持久化；CSS 单列一条（merge 丢手柄样式=拖拽入口不可见）。
  { feature: "任务441 排队引导拖拽手柄（接线）", file: "desktop/frontend/src/components/ComposerGuidanceShelf.tsx", patterns: ["GripVertical", "draggable", "onDragStart", "onMove("] },
  { feature: "任务441 拖拽手柄 CSS", file: "desktop/frontend/src/styles.css", patterns: [".composer-guidance-item__handle {", ".composer-guidance-item__handle--dragging"] },
  // 任务442：上下文容量+额度弹窗（composer 指示器浮层）。锚点锁四层：
  // 纯模型（分段归一/provider 门/更多事件）→ 浮层渲染（分段条/额度卡/更多）
  // → Go 构成访问器与面板接线 → 浮层 CSS（auto-merge 静默丢块高发区）。
  // 丢任何一层：分段条消失或额度卡对非 opencode-go provider 误显示。
  { feature: "任务442 浮层数据模型（分段归一+provider 门+更多事件）", file: "desktop/frontend/src/lib/contextGaugePopup.ts", patterns: ["compositionSegments", "normalizeShares", "isOpencodeGoProvider", "OPEN_CONTEXT_OVERVIEW_EVENT"] },
  { feature: "任务442 构成分段条+额度卡浮层（渲染）", file: "desktop/frontend/src/components/ContextWindowRing.tsx", patterns: ["context-composition__bar", "context-quota__card", "context-ring-popover__more", "GetOpenCodeGoUsage"] },
  { feature: "任务442 Go 构成访问器", file: "internal/agent/context_composition.go", patterns: ["func (a *Agent) ContextComposition", "computeContextComposition", "skillToolNames"] },
  { feature: "任务442 ContextPanel 构成/ProviderName 类型面（tl2010e 迁 tabcore 换代）", file: "desktop/internal/desktop/tabcore/types.go", patterns: ["Composition *ContextCompositionInfo", "ProviderName string"] },
  { feature: "任务442 浮层 CSS（分段条+额度卡+更多）", file: "desktop/frontend/src/styles.css", patterns: [".context-composition__bar", ".context-quota__card", ".context-ring-popover__more"] },
  // 任务443：用量分析「推理」计数口径（267 vs 700K 疑似漏统计）。根因=面板 Token 构成
  // 是最近一轮口径，会话累计推理从未暴露。锚点锁三层：
  // Go 累计字段 → 前端口径选择器 → 三语文案/CSS。丢任何一层都会让
  // 「推理 267」重新变成无解释的裸数字（或把数据源缺失误显示成 0 推理）。
  { feature: "任务443 ContextPanel 会话累计推理字段", file: "desktop/tabs.go", patterns: ["SessionReasoningTokens", "info.SessionReasoningTokens = usage.ReasoningTokens"] },
  { feature: "任务443 推理口径标注选择器", file: "desktop/frontend/src/components/ContextPanel.tsx", patterns: ["reasoningScopeNote", "context.typeNoteSessionReasoning", "context.typeNoteReasoningMissing", "context.typeScopeTurn"] },
  { feature: "任务443 口径标注文案（三语）", file: "desktop/frontend/src/locales/zh.ts", patterns: ["context.typeScopeTurn", "context.typeNoteSessionReasoning", "context.typeNoteReasoningMissing"] },
  { feature: "任务443 口径标注 CSS", file: "desktop/frontend/src/styles.css", patterns: [".context-panel__type-note", ".context-panel__type-note:empty"] },
  // 任务 325：autopilot 只能在 yolo 审批模式下开启（用户 2026-09-25 裁决）。
  // 锁三处——闸门本体、四个开启入口的接线、前端按码本地化。merge 丢掉接线
  // 会重新出现「autopilot 挂着但审批是 ask/auto」的无人值守中间态。
  { feature: "任务325 autopilot yolo 闸门（判定+反向联动+通知码）", file: "desktop/autopilot_gate.go", patterns: ["func autopilotGateAllowed", "func gateRestoredAutopilotDefaults", "func closeAutopilotForOffYolo", "\"autopilot_requires_yolo\"", "\"autopilot_closed_off_yolo\""] },
  { feature: "任务325 开启入口接线（恢复/新标签/选择器/审批切换；477/544 起为六元组含 ask 超时对+自动续跑开关；465 起选择器档位以 effectiveApproval 自动满足 yolo 前置（assumed_yolo 记录决策），门仍在此落点）", file: "desktop/autopilot_gate.go", patterns: ["func gateRestoredAutopilotDefaults(on bool", "closeAutopilotForOffYolo("] },
  // 任务 544：ask 答复后自动续跑（实验子选项，默认关）。锁四处——控制层触发
  // 与排除集、每回合标记、boot 透传、desktop 六元组接线与设置面。merge 丢掉
  // 任何一环都会退回「答复后停等用户连发两次继续」的现场形态。
  { feature: "任务544 ask 答复后自动续跑（控制层触发+排除集+一次性标记）", file: "internal/control/ask_auto_continue.go", patterns: ["func (o *turnOrchestrator) maybeAskAutoContinueTurn", "askAutoContinueNoticeCode = \"ask_auto_continue\"", "consumeTurnAskAnswered", "ErrAutopilotAskUnanswered", "RecoveryPauseError", "FinalReadinessError"] },
  { feature: "任务544 三处答复置位点（人工/477 拒绝/低风险自答）", file: "internal/control/controller.go", patterns: ["c.markTurnAskAnswered(askDecisionSummary(questions, answers))", "c.markTurnAskAnswered(askDecisionSummary(pending.questions, answers))", "AutopilotAskAutoContinue bool"] },
  { feature: "任务544 回合起点清标记（标记恰好覆盖一个回合）", file: "internal/control/turn_orchestrator.go", patterns: ["c.clearTurnAskAnswered()", "maybeAskAutoContinueTurn(ctx, err)"] },
  { feature: "任务544 desktop 六元组接线（默认快照+闸门+反向联动；tl2010e 字段导出换代）", file: "desktop/autopilot_gate.go", patterns: ["askAutoContinue bool, approvalMode string", "tab.AutopilotAskAutoContinue = false"] },
  { feature: "任务544 设置面+三语（开关读写；tl2058 S2 类型行随 settingsview 迁包换代拆分）", file: "desktop/settings_app.go", patterns: ["func (a *App) SetDesktopAutopilotAskAutoContinue(enabled bool) error"] },
  { feature: "任务544 设置面+三语·类型行（tl2058 S2 随迁 settingsview）", file: "desktop/internal/desktop/settingsview/views.go", patterns: ["ExperimentalAutopilotAskAutoContinue bool `json:\"experimentalAutopilotAskAutoContinue\"`"] },
  // 任务325 设置默认值前置校验（拒绝非 yolo）随 tl1741（3ae58d0e54）撤开关退役：SetDesktopAutopilot
  // 整函数退役（新会话恒默认 unattended，max_runtime 护栏键保留），替代语义=恢复路径仍过 325 闸门
  // （gateRestoredAutopilotDefaults 锚继续把守）；tl1756 台账（65b4368de2）预判退役候选，
  // 本条按 orphaned 口径退役（REASONIX.md Pre-existing failures 三裁口，引退役 commit）。
  // { feature: "任务325 设置默认值前置校验（拒绝非 yolo）", file: "desktop/settings_app.go", patterns: ["autopilot requires the yolo approval mode"] },
  { feature: "任务325 拒绝/关闭提示按码本地化", file: "desktop/frontend/src/lib/controllerNotices.ts", patterns: ["autopilot_requires_yolo: \"notice.autopilotRequiresYolo\"", "autopilot_closed_off_yolo: \"notice.autopilotClosedOffYolo\""] },
  // 任务 327：自动化任务运行次数上限 maxRuns（单次 = N 的特例、跑满自动禁用）。
  // 锁计费点/自禁用、合并与「重开=重置计数」收口、schema 前向保护——丢掉合并
  // 那条，引擎刚禁用的任务下一 tick 会被磁盘上的 enabled=true 复活。
  { feature: "任务327 maxRuns 引擎（触发即计数+跑满自禁用）", file: "desktop/internal/desktop/heartbeat/engine.go", patterns: ["func (e *HeartbeatEngine) SpendRunBudget", "func BudgetExhausted", "MaxRuns int", "RunsUsed int"] },
  { feature: "任务327 maxRuns 持久化合并与重开重置", file: "desktop/internal/desktop/heartbeat/heartbeat_store.go", patterns: ["update.RunsUsed >= tasks[i].MaxRuns && !update.Enabled", "diskTask.RunsUsed > out[i].RunsUsed", "重开 = 重置计数"] },
  { feature: "任务327 maxRuns schema 前向保护", file: "desktop/internal/desktop/heartbeat/engine.go", patterns: ["const SchemaVersion = 5"] }, // tl2172 4→5 迁移（priority 字段）随件换锚
  // tl2391（20261220）：引擎统一时钟读数口——真实调度器回放验证件的唯一生产
  // 改动。var 在 host.go（注入面），调用点在 engine.go；上游 merge 若把 timeNow()
  // 静默还原成裸 time.Now()，回放测试会因时钟不可注入而失效。
  { feature: "tl2391 引擎时钟读数口 var（host.go 注入面）", file: "desktop/internal/desktop/heartbeat/host.go", patterns: ["var timeNow = time.Now"] },
  { feature: "tl2391 时钟读数口调用点（Tick 判定 + LastRunAt 置位）", file: "desktop/internal/desktop/heartbeat/engine.go", patterns: ["now := timeNow()", "t.LastRunAt = timeNow().UnixMilli()"] },
  { feature: "tl2391 真实调度器回放测试（漏跑/扣次归因：等待档×3/defer/睡眠×3/提交失败/原因矩阵/同分去重守护）", file: "desktop/internal/desktop/heartbeat/heartbeat_miss_replay_test.go", patterns: ["TestReplayWaitTiers", "TestReplayTimeoutDefer", "TestReplaySleepResume", "TestReplaySubmitFailBudgetDrain", "TestReplaySkipReasonMatrix", "TestReplayCronSameMinuteDedupGuard"] },

  // tl2392（2026-12-20）：零用例不报通过——exit 0 但明确未运行任何测试的
  // 验证命令不得计入通过证据。判定符号在 evidence（输出特征+分类器）、
  // agent（dispatch 分类）、completion（报告/宣称）；上游 merge 若把
  // IsNoTestsRun 调用或 no_tests 分类静默还原为纯退出码判定，零用例盲区
  // 即回归——TestBuildZeroCaseRunDoesNotProveTheChange 是破坏即红面。
  // tl2487（c0062fcab8 扩容批）：goTestOutputShowsNoTests 被 InduceGoTestFacts
  // 逐包归纳六类架构替代（旧启发式函数退役），锚换代为新判定入口。
  { feature: "tl2392 零用例输出判定（go test 固定摘要特征，fail-open；tl2487 逐包归纳六类换代）", file: "internal/evidence/verification_output.go", patterns: ["func IsNoTestsRun", "bashSegmentIsTestRunner"] },
  { feature: "tl2487 逐包归纳（InduceGoTestFacts 文本+-json 双流 + JudgeTestHits）", file: "internal/evidence/go_test_facts.go", patterns: ["func InduceGoTestFacts", "func JudgeTestHits"] },
  { feature: "tl2392 dispatch 分类（exit 0 零用例→no_tests，退出码缺失→not_run）", file: "internal/agent/tool_dispatch.go", patterns: ["evidence.IsNoTestsRun(bashCommandFromArgs(plan.evidenceArgs), detailed.Output)", "tool.ShellVerificationNoTests"] },
  { feature: "tl2392 完成报告（no_tests_run 缺口 + no_tests 不计通过）", file: "internal/completion/report.go", patterns: ["GapNoTestsRun", "evidence.VerificationNoTests"] },
  { feature: "tl2392 宣称核验（零用例运行的 verified 宣称不背书）", file: "internal/completion/claim.go", patterns: ["executed no tests"] },
  { feature: "tl2392 破坏即红用例（旧纯退出码分类下此组判 done）", file: "internal/completion/report_test.go", patterns: ["TestBuildZeroCaseRunDoesNotProveTheChange", "TestBuildRerunningForRealClearsTheZeroCaseGap"] },
  { feature: "tl2392 前端结果卡（no_tests 状态 + 三语文案 + 旧记录缺字段兼容）", file: "desktop/frontend/src/lib/turnResult.ts", patterns: ["no_tests", "completion.checkNoTests", "noTests: v.noTests === true"] },

  { feature: "任务327 maxRuns agent 工具面", file: "internal/tool/builtin/heartbeat_tasks.go", patterns: ["\"maxRuns\":{\"type\":\"integer\"", "\"runsUsed\": true", "maxRuns: integer budget"] },
  { feature: "任务327 maxRuns 编辑器（无限/单次/自定义 N）", file: "desktop/frontend/src/custom/features/heartbeat/HeartbeatTaskEditor.tsx", patterns: ["heartbeat.maxRunsUnlimited", "heartbeat.maxRunsOnce", "data-testid=\"heartbeat-max-runs-input\""] },
  { feature: "任务327 类型徽标（纯派生一次性/k·N/周期+终态，tl2172 替换 MaxRunsBadge）", file: "desktop/frontend/src/custom/features/heartbeat/HeartbeatPanel.tsx", patterns: ["heartbeat-type-badge", "heartbeat-type-badge--done", "heartbeat.typeOnce"] },
  { feature: "任务327 类型徽标 CSS（tl2172 替换 MaxRunsBadge）", file: "desktop/frontend/src/custom/features/heartbeat/heartbeat.css", patterns: [".heartbeat-type-badge", ".heartbeat-type-badge--fixed", ".heartbeat-type-badge--recurring"] },
  // 任务 326/547 autopilot 启动守护整功能退役（tl1211，a510424d2）：mutateTasks 迁入
  // heartbeat_store.go 后整删 autopilot_guard.go 及其测试（698+769 行）——ensure/对账/
  // 自关闭/权限隔离/设置链（setter+render+UI）在仓库已无任何存活点（2026-11-10 全量
  // 甄别核实），原 326 七条 + 547 四条锚随件删除。唯一遗留=旧盘守护任务的一次性收敛
  // 清扫 sweepLegacyAutopilotGuardTasks（heartbeat_store.go，heartbeat_legacy_guard_sweep_test.go
  // 把守），非功能面不设锚。

  // 任务 917（2026-10-15）：S1 底座彻底退役（785 最小档后的彻底档）——
  // baseproc 远程门、底座 stdio 子命令消费面、boot 消费点全部删除，pidalive
  // 叶子（任务 511）保留。

  // 任务 399：会话内 Ctrl+F 搜索（对照上游 #11230→#11236）。四件套锁：
  // 行级检索纯逻辑（数据面搜索，虚拟滚动下 DOM 搜索会漏未挂载行）、
  // 搜索条 UI、行高亮 context 接线、快捷键注册 + 代码块域隔离——
  // 丢任何一环 = Ctrl+F 回归为 webview 原生搜索或折叠内容不可搜。
  { feature: "任务399 行级检索逻辑", file: "desktop/frontend/src/lib/transcriptFind.ts", patterns: ["buildTranscriptFindIndex", "searchTranscriptFind", "shouldIgnoreFindShortcutTarget", "TRANSCRIPT_FIND_HIT_CAP"] },
  { feature: "任务399 搜索条组件", file: "desktop/frontend/src/components/TranscriptFindBar.tsx", patterns: ["TranscriptFindBar", "focusSignal", "onPrev"] },
  { feature: "任务399 行高亮 context", file: "desktop/frontend/src/components/TranscriptBlockView.tsx", patterns: ["useTranscriptFindHighlight", "transcript__row--find-active", "data-find-active"] },
  { feature: "任务399 Ctrl+F 快捷键注册（代码块域隔离）", file: "desktop/frontend/src/App.tsx", patterns: ["transcript.find", "shouldIgnoreFindShortcutTarget", "setTranscriptFindPulse"] },
  // 任务 398（上游 #11006 → #10893）：plan 执行消息 id 复用防护 + 损坏会话保持可打开。
  // 锚点锁四处：写端 durable id 集拒绝（唯一权威，externalHistory 时投影为空）、
  // 读端投影 keep-first（重复 complete 不再 damagedPayload 拒开）、
  // history/search 索引 keep-first（重复不再中断索引重建）、
  // checkpoint 携带 MessageIDs + 版本 3（旧 checkpoint 无此字段必须重建，
  // 否则写端拒绝集被播成空 = 盲区复活）。丢任何一处，重复 id 日志重新不可打开
  // 或写端重新放行复用。
  { feature: "任务398 写端 durable id 集拒绝", file: "internal/session/session.go", patterns: ["identities := s.messageIDs.changeFor(commit)", "identities.duplicate != \"\"", "s.messageIDs.apply(identities)"] },
  { feature: "任务398 身份集模型", file: "internal/session/message_identities.go", patterns: ["type messageIdentities map[string]struct{}", "func (ids messageIdentities) changeFor", "duplicateMessageError"] },
  { feature: "任务398 读端投影 keep-first", file: "internal/session/projection.go", patterns: ["a repeat already on disk keeps the id's", "return nil"] },
  { feature: "任务398 历史/搜索索引 keep-first", file: "internal/session/history_index.go", patterns: ["repeated message/complete keeps the id's first record", "state.positions[strings.TrimSpace(body.Message.ID)]"] },
  { feature: "任务398 id 集跨重开存续（Task 1013 bolt cache 退役后收敛进活跃 store：messageIDs 双读入点 admit；版本3 语义注释留在 recovery_store.go 头）", file: "internal/session/store.go", patterns: ["state.messageIDs.admit(commit)", "state.messageIDs.admit(recent)"] },

  // 任务511 复发断根把 pidAlive 双平台实现迁入零依赖叶子包 internal/baseproc/pidalive/
  //（解 config→sessioncollab 导入环）——任务 917 底座退役后该叶子包保留
  // （collabinbox/sessioncollab 仍依赖），锚不随 baseproc 删除。
  { feature: "任务511 pid 孤儿判定 pidAlive（双平台）", file: "internal/baseproc/pidalive/pidalive_windows.go", patterns: ["func Alive(pid int) bool", "os.FindProcess(pid)"] },

  // ── 任务 450 重启宽限窗（方案 A：停心跳 → 宽限 10s → 到期 Cancel → 谁断谁续）────
  // 旧守卫是「任一他 tab 忙即拒」；宽限窗是重启族三入口（发布/回滚/普通重启）
  // 的唯一出口。任何一道被 merge 顶掉，restart_update 退回永拒，或中断他
  // 会话却不补偿续跑（450 变 435 放大器）。
  { feature: "450 宽限窗主体（停心跳/轮询/到期取消/有界收束）", file: "desktop/restart_update.go", patterns: ["func (a *App) clearRestartPath", "restartGraceWait = 10 * time.Second", "restartStopHeartbeat(a)", "restartForcedMarker = \"超时强制\""] },
  { feature: "450 不替用户否决（pending prompt 永不 Cancel）", file: "desktop/restart_update.go", patterns: ["RuntimeStatus().PendingPrompt", "forcedPrompt"] },
  { feature: "450 三入口同窗（发布+回滚+普通重启；任务520起普通重启核心=restartActiveVersionExempt，四入口：+工具纯重启）", file: "desktop/restart_update.go", patterns: ["func (a *App) restartActiveVersionExempt", "report := a.clearRestartPath(callerSession)", "forced := a.clearRestartPath(callerSession)", "restartStartLauncher", "restartQuit"] },
  { feature: "520 纯重启动作（工具面重启并继续：marker+名册+豁免，不换版本不发布）", file: "desktop/autonomous_update.go", patterns: ["restartMarkerReasonToolRestart = \"restart\"", "func (c autonomousUpdateController) RestartOnly", "stageAutonomousUpdateResume(callerSession)", "restartActiveVersionExempt(callerSession, restartMarkerReasonToolRestart)"] },
  { feature: "520 工具面 schema/接口（restart action 进枚举，接口补 RestartOnly）", file: "internal/tool/builtin/autonomous_update.go", patterns: ["\"list_versions\",\"set_target\",\"execute\",\"restart\"", "controller.RestartOnly(ctx, caller)"] },
  { feature: "450 回滚入口共窗", file: "desktop/version_switch.go", patterns: ["forced := a.clearRestartPath(callerSession)", "forced.forcedNote()"] },
  { feature: "450 工具面结果显形强制说明", file: "desktop/autonomous_update.go", patterns: ["forcedNote"] },
  { feature: "450 谁断谁续（被打断会话无条件入 254 名册）", file: "desktop/autonomous_update_resume.go", patterns: ["func (a *App) stageInterruptedByRestart", "whoever we interrupted, we resume"] },
  { feature: "450n2 名册口径统一（入册/消费 sessionRuntimeKey 归一化）", file: "desktop/autonomous_update_resume.go", patterns: ["sessionRuntimeKey(state.Sessions[i].Path) == key", "sessionRuntimeKey(entry.Path) == sessionKey"] },
  { feature: "450n2 窄窗测试（两口径拼写不等、归一化后命中）", file: "desktop/restart_resume_normalize_test.go", patterns: ["TestResumeRosterMatchesAcrossPathForms", "TestStageInterruptedByRestartDedupesAcrossPathForms"] },

  // ── 任务 435 断后恢复链（名册会话续跑不落 fence + 未入册防静默丢）────
  // 450 管「重启之前」能否出发，435 管「重启之后」恢复质量。缺了 settle，
  // 被续跑的会话照样弹「中断的工具需要核实」等人；缺了未入册显形，拨盘
  // off/非 autopilot 调用者被重启打断后无声消失。任何一道被 merge 顶掉，
  // 「谁断谁续」就断在最后一公里。
  { feature: "435 agent 层结算（interrupted_by_restart 主方结算）", file: "internal/agent/tool_recovery_actions.go", patterns: ["restartResumeResolution = \"interrupted_by_restart\"", "func (a *Agent) ResolveInterruptedByRestart"] },
  { feature: "435 control 层委托（控制器结算入口，nil 安全）", file: "internal/control/tool_recovery.go", patterns: ["func (c *Controller) SettleRestartInterruptedEffects", "ResolveInterruptedByRestart()"] },
  { feature: "435 名册消费点接线（settle 先于续跑提交，面板不亮）", file: "desktop/autonomous_update_resume.go", patterns: ["type restartFenceSettler interface", "func (a *App) settleRestartFenceForTab", "a.settleRestartFenceForTab(tab)", "restartResumeSubmit func(a *App, tabID, prompt string) error"] },
  { feature: "435 未入册显形（1545 防静默丢标记）", file: "desktop/restart_update.go", patterns: ["restartUnstagedMarker = \"未入册\"", "report.unstaged = append(report.unstaged, sp)", "interrupted but NOT staged for auto-resume"] },
  { feature: "435 调用者未入册工具面显形", file: "desktop/autonomous_update.go", patterns: ["callerStaged := a.stageAutonomousUpdateResume(callerSession)", "NOT staged for auto-resume"] },

  // ── 任务 451：history 慢分相打点 + planner/尾读缓存（2026-10-02）──────
  // 打点件是验收基建（phases 一行可 grep 重建）；A 缓存三道闸（校验命中 /
  // 写侧失效 / 单飞+上限）与 C 单飞都要在 merge 后存活，否则 planner-turns
  // 相位退回每请求整读 12MB。
  { feature: "任务451 history 切片分相打点（historySliceTrace）", file: "desktop/history_slice_timing.go", patterns: ["historySliceSlowLogMs", "desktop: history slice timing", "func (t *historySliceTrace) run("] },
  { feature: "任务451 A：planner 侧车缓存（mtime+size 校验+单飞+上限）", file: "desktop/internal/desktop/session/sessions_planner_display_cache.go", patterns: ["LoadCachedSessionPlannerDisplays", "PlannerDisplayCacheMaxEntries", "PlannerDisplayCacheInflight"] },
  { feature: "任务451 A：写侧失效（save/remove 双出口清条目）", file: "desktop/internal/desktop/session/session_titles.go", patterns: ["InvalidateSessionPlannerDisplayCache(dir)"] },
  { feature: "任务451 C：尾读缓存单飞（inflight 共享冷读）", file: "desktop/internal/desktop/history/history_time_overlay.go", patterns: ["historyTimeOverlayInflight", "delete(historyTimeOverlayCache.inflight, cacheKey)"] }, // tl2013 波2 随件换代：file 路径随 history 包迁位（patterns 不变）
  // 任务451 B（2026-10-09）：history 最新页暖缓存 + idle 预取——冷读常态
  // 0.8-2.2s 的 page-cut 大头按会话身份整页存住（stat 校验+LRU 8+只缓存
  // 最新页形状）；预取循环只在 startup 武装、前台轮/构建中一律让路。
  { feature: "任务451 B：history 最新页暖缓存（stat 身份校验+LRU+最新页形状闸）", file: "desktop/internal/desktop/history/history_warm_page.go", patterns: ["func StoreWarmPage", "func LookupWarmPage", "WarmPageMaxEntries = 8", "mtimeNs == info.ModTime().UnixNano()"], anchorNote: "tl2071 行转换器族出包（LRU+stat 身份迁 dhist 泛型 WarmPageCache；形状闸/类型绑定胶水留根 history_warm_page_shims.go 原名）" },
  { feature: "任务451 B：idle 预取循环（startup 武装+前台让路+冷候选轮）", file: "desktop/history_idle_prefetch.go", patterns: ["startHistoryIdlePrefetch", "historyIdlePrefetchRound", "historyIdlePrefetchTurns", "anyTabRuntimeWork"] },
  // 任务451 B 续做（2026-10-10）：最新页 turns 跨端常量一致锚。预取页只有与
  // 切换流程请求同形才会被暖缓存命中；前端任一侧把 60 改了而不同步后端，
  // 预取形状静默失配、缓存全 miss 回冷读（无正确性问题但优化静默失效）。
  { feature: "任务451 B：turns 跨端一致锚·后端预取（=60）", file: "desktop/history_idle_prefetch.go", patterns: ["historyIdlePrefetchTurns = 60"] },
  { feature: "任务451 B：turns 跨端一致锚·前端 useController（=60）", file: "desktop/frontend/src/lib/useController.ts", patterns: ["const HISTORY_PAGE_TURNS = 60"] },
  { feature: "任务451 B：turns 跨端一致锚·前端 historyPaging（=60）", file: "desktop/frontend/src/lib/historyPaging.ts", patterns: ["const HISTORY_PAGE_TURNS = 60"] },

  // 任务456（20261003 P1 用户直令）：desktop 重启恢复链自死锁——自家 UI 与自家后台
  // 运行时互不认识（租约同进程持有但 attach 被拒），接管只扫 serve 报「no resident
  // serve」死局。三方向：①恢复先核销残留记录再拉起运行时；②接管扫本机租约可收编；
  // ③报错带 pid 存活检测与清理指引。合并丢了任一环，重启后同款死锁会复发。
  { feature: "456 ① 恢复去重+核销（拉起前清残留）", file: "desktop/session_lease_reconcile.go", patterns: ["func dedupeRestoredTabEntries", "func (a *App) reconcileRestoredSessionKeys", "reconcileRestoredSessionLeaseRecords"] },
  { feature: "456 ① 原语（锁空闲才核销，双源清理）", file: "internal/agent/session_lease.go", patterns: ["func ClearStaleSessionLeaseInfo"] },
  { feature: "456 ① 僵尸豁免接线（reclaim 前释放僵尸持有者）", file: "desktop/app_lease.go", patterns: ["releaseZombieSessionLeaseHoldersForKey(sessionRuntimeKey(path), tab)", "zombieLeaseHolderLocked(candidate, key)"] },
  { feature: "456 ② 接管本地租约回退（非 no resident serve）", file: "desktop/session_takeover.go", patterns: ["adoptLocalLeaseHeldSession(tab, path)", "desktop-local"] },
  { feature: "456 ③ pid 存活指引", file: "desktop/session_lease_reconcile.go", patterns: ["func localLeaseHolderGuidance", "taskkill /PID", "(dead)", "(alive)"] },

  // 任务411（20261001 批十收尾）：快速切换版本治理——出包自动清理 + 面板删除历史版本。
  // 保留规则只实现一次（installlayout.PruneVersionTrees，含 current.json 指向硬跳过），
  // 出包脚本经 tools/prune-versions 调它；合并丢了任一环都会让 versions/ 重新堆积。
  { feature: "任务411 versions 保留规则（保留 N + current 指向硬跳过）", file: "internal/installlayout/prune.go", patterns: ["func PruneVersionTrees", "keep must be >= 0", "name == active"] },
  { feature: "任务411 出包脚本接自动清理（--keep/REASONIX_VERSIONS_KEEP）", file: "scripts/build-local-installer.sh", patterns: ["tools/prune-versions", "--keep", "REASONIX_VERSIONS_KEEP"] },
  { feature: "任务411 面板删除历史版本（Go 绑定拒绝 current/运行中版本）", file: "desktop/version_switch.go", patterns: ["func (a *App) DeleteInstalledVersion", "is the active version", "running from"] },
  { feature: "任务411 面板删除入口+确认交互（TSX）", file: "desktop/frontend/src/components/VersionSwitchDialog.tsx", patterns: ["versionSwitchDeleteConfirm", "onDelete", "btn--danger"] },
  { feature: "任务411 面板删除接线（App.tsx handler）", file: "desktop/frontend/src/App.tsx", patterns: ["handleDeleteVersion", "DeleteInstalledVersion(version)"] },

  // 任务455fix（20261003）：boot canonical 化收敛为 sandbox 有界+缓存单实现。
  // confine.go realPath 与 write_path.go ResolveAbsPath 原是同一逐级
  // EvalSymlinks 逻辑的两份无界实现，allow_write 里一条死网络盘会让每次
  // boot 各吃满一次 SMB 重连预算（实测 ~21s）。共享引擎提供 250ms 有界超时、
  // 30s TTL 缓存（含失败）与并发单飞；审批身份复核走 ResolveAbsPathFresh
  // 旁路缓存。上游 merge 若恢复了任何一份无界双实现，上述保障即失效。
  { feature: "任务455fix 共享有界 canonical 引擎（250ms 超时+30s TTL 缓存含失败+并发单飞）", file: "internal/sandbox/canonical.go", patterns: ["func resolveCanonicalPath", "canonicalFlights", "canonicalCacheStore", "unreachable network drive?", "canonicalResolveTimeoutBudget = 250 * time.Millisecond"] },
  { feature: "任务455fix boot 两处 canonicalizer 收敛委托 + 审批复核旁路缓存", file: "internal/sandbox/write_path.go", patterns: ["resolveCanonicalPath(path)", "ResolveAbsPathFresh(approved)"] },
  { feature: "任务455fix builtin realPath 委托共享实现（消双实现）", file: "internal/tool/builtin/confine.go", patterns: ["sandbox.ResolveAbsPath(path)"] },

  // 任务460（20261003）：会话打开与 boot 配置路径上残余的无界 walk 收敛到
  // 455fix 有界引擎（internal/sandbox/canonical.go）或按同模式加 250ms 预算。
  // workspacelease 身份解析每个 tab boot 必经；pathidentity.Canonical 是保存
  // 路径键与桌面单实例身份；boot 三点覆盖附加目录授权、root 去重键、工作目录
  // .git 走查。任一处被 merge 回退成无界 EvalSymlinks/Stat，死 NAS 就重新让
  // 会话打开挂满一次 SMB 重连预算（~21s）。
  { feature: "任务460 workspacelease 身份解析接有界引擎 + .git 走查预算回退", file: "internal/workspacelease/lease.go", patterns: ["sandbox.ResolveAbsPath(abs)", "boundedGitWorktreeRoot", "identityResolveBudget"] },
  { feature: "任务460 pathidentity.Canonical 委托共享有界引擎", file: "internal/pathidentity/path.go", patterns: ["sandbox.ResolveAbsPath(key)"] },
  { feature: "任务460 boot 附加目录校验/root 去重键/git-root 走查三项加界", file: "internal/boot/boot.go", patterns: ["boundedStat", "errStatTimeout", "sandbox.ResolveAbsPath(dir)", "sandbox.ResolveAbsPath(path)", "boundedNearestGitRoot"] },

  // ── 任务461 P2-P5（收件箱/工具体验四件，2026-10-03）──────────────────
  // P2：更新重启标记——只有更新驱动的重启才允许 auto-resume 家族开闸；
  // tabs.go 恢复点的门禁调用与标记文件本体都是 fork 特有接线，merge 丢任一
  // 半边都会退化回「任何启动都自动唤醒会话」的 461 原症状。
  { feature: "任务461-P2 更新重启标记（写点+消费门禁）", file: "desktop/update_restart_marker.go", patterns: ["func writeUpdateRestartMarker", "func updateRestartResumeAllowed", "update-restart-marker.json"] },
  { feature: "任务461-P2 恢复点门禁 + 中断工具不重放兜底", file: "desktop/tabs.go", patterns: ["resumeAllowed := updateRestartResumeAllowed()", "tabHasInterruptedToolCall(tab)"] },
  // P3：失败消息一键重发（复用 edit 的 rewind+submit 通道）。
  { feature: "任务461-P3 失败消息重发按钮", file: "desktop/frontend/src/components/Message.tsx", patterns: ["onResend", "msg__resend"] },
  // P4：收件箱 from/to 过滤下拉（选项=会话名，hover=项目›分组›会话名›contact_id）。
  { feature: "任务461-P4 收件箱 from/to 过滤下拉", file: "desktop/frontend/src/components/CollabInboxPanel.tsx", patterns: ["CollabSessionDirectory", "sessionHoverLabel"] },
  // P5：受管路径预授权双栏布局（介绍左/开关右；styles.css 是 merge 静默丢块高发区）。
  { feature: "任务461-P5 受管路径预授权双栏布局 CSS", file: "desktop/frontend/src/styles.css", patterns: [".autopilot-preapprove-subblock .set-seg {\n  justify-self: end;"] },
  // P6：长 turn 中 send 被拒（ErrTurnRunning）自动降级——durable guidance 队列
  // 兜底、不弹 Send failed、去向提示与 turn 状态对齐。merge 丢 reducer 或丢
  // 拦截点都会退化回「失败弹窗 + 消息丢失」的 461-P6 原症状。
  { feature: "任务461-P6 send 被拒自动降级（不弹失败面/去向提示/turn 状态对齐）", file: "desktop/frontend/src/lib/useController.ts", patterns: ["degradeRunningTurnSubmit", "composer.degradedSteer", "composer.degradedQueued"] },
  { feature: "任务461-P6 降级 reducer（气泡不标失败+权威 running 对齐）", file: "desktop/frontend/src/lib/turnSubmissionFailure.ts", patterns: ["reduceSubmitDegraded"] },
  // P7：三级终止交互——L1 优雅/L2 宽限倒计时/L3 强制放弃。丢任一半边都会退化
  // 回「卡死的 turn 永远占着 UI」或「点一下就把工具强杀」的单级世界。
  // tl2567 重设计（用户拍板一次点击停止）：三级升级链退役，单次取消+30s 有界
  // 自动收尾；停止按钮视图机 idle→stopping→unconfirmed→settled。旧 grace/armed/
  // force 锚随语义退役，换新形态锚——丢任一半边都会退回「点几下强杀工具」或
  // 「超时后 UI 假成功」。
  { feature: "tl2567 单次取消停止（CancelStopIfTurn 目标校验+单一有界自动收尾）", file: "internal/control/stop_escalation.go", patterns: ["func (c *Controller) CancelStopIfTurn", "stopFinalizeAfter", "armStopEscalationLocked"] },
  { feature: "任务461-P7 执行器强制放弃 watchdog（忽略取消的工具记录+隔离）", file: "internal/agent/execute_batch.go", patterns: ["executeOneWithForce", "forcedToolOutput"] },
  { feature: "任务461-P7 强制信号 ctx 通路（独立 force ctx）", file: "internal/agent/run_force.go", patterns: ["WithStopForce", "StopForceDone"] },
  { feature: "tl2567 停止按钮视图机（idle→stopping→unconfirmed→settled，stopButtonView 判据，无倒计时无阶梯文案）", file: "desktop/frontend/src/components/Composer.tsx", patterns: ["stopButtonView", "composer.stopStopping", "composer.stopUnconfirmedHint"] },
  // P9：引导队列注入点扩展——工具间隙把队头 followup 以 steer 语义拉入当前
  // turn（≤1 工具周期被模型看到）。丢任一半边都会退化回「等 turn 结束才投递」。
  { feature: "任务461-P9 工具间隙注入 hook（agent 循环 gap 触发）", file: "internal/agent/run_loop.go", patterns: ["a.toolRoundGap()"] },
  { feature: "任务461-P9 间隙派发（队头 TrySteerInboxItem 同路+合并组随行）", file: "internal/control/inbox_dispatch.go", patterns: ["bindAgentToolRoundGap", "dispatchQueuedAtToolGap", "maybeMergeInboxDispatchGroup(meta)"] },

  // ── 任务 440/447 运行面板（composer 胶囊）──────────────────────────
  // 输入框下实时面板：447 胶囊（形态载体）+ 440 跨 tab 合并/停止/空态。
  // 上游 merge 丢掉任一锚点都会让「看不到什么在跑」回归，逐文件登记。
  { feature: "任务447 胶囊悬浮窗（运行两节+已结束目录+历史查看）", file: "desktop/frontend/src/components/CapsulePanel.tsx", patterns: ["CapsuleIndicator", "groupCapsuleJobs", "formatCapsuleElapsed"] },
  { feature: "任务440 全运行面合并与来源停止（跨 tab+分离会话）", file: "desktop/frontend/src/components/CapsulePanel.tsx", patterns: ["mergeCapsuleWork", "splitCapsuleEntries", "onCancelRuntimeJob(entry.tabId, entry.job.id)"] },
  { feature: "任务440 面板接线（runtimes 过滤 active tab + per-tab 停止）", file: "desktop/frontend/src/App.tsx", patterns: ["capsuleRuntimes={backgroundRuntimes.filter(", "onCapsuleCancelRuntimeJob={cancelRuntimeJob}"] },
  { feature: "任务440 空态（无运行任务明确显示，不静默收缩）", file: "desktop/frontend/src/styles.css", patterns: [".capsule-panel__running-empty", ".capsule-panel__origin"] },
  // 任务440 时长实时跳动行为钉：丢了会让「已运行时长」退化成静态快照（打开
  // 时刻的值不再推进），用户无法判断任务是否仍在推进。
  { feature: "任务440 时长实时跳动行为钉（打开注册秒级定时器/触发推进/关闭清理）", file: "desktop/frontend/src/__tests__/capsule-panel.test.tsx", patterns: ["时长实时跳动：面板打开且运行中每秒刷新（任务 440 ①）", "定时器触发后时长标签实时跳动（+3s）", "面板关闭时清理秒级刷新定时器"] },
  // 任务558（wt-558-subagent-panel，2026-10-06）：已结束目录限高 + 删除记录
  //（含文件清理）+ 默认折叠。删除是「记录+文件」双清（收敛式，缺件容忍），
  // merge 顶掉任一环都会退化成「只藏行不删文件」或「12 项平铺撑满整屏」。
  { feature: "任务558 删除原语（单条/清空已结束，sidecar 收敛清理）", file: "internal/agent/subagent_store.go", patterns: ["func DeleteSubagentArtifact", "func DeleteEndedSubagents", "func removeSubagentArtifactFiles"] },
  { feature: "任务558 桌面桥接（DeleteSubagentRecord/ClearEndedSubagents）", file: "desktop/subagents_app.go", patterns: ["func (a *App) DeleteSubagentRecord", "func (a *App) ClearEndedSubagents"] },
  { feature: "任务558 面板折叠与删除入口（默认折叠+会话内记住+nonce 重拉）", file: "desktop/frontend/src/components/CapsulePanel.tsx", patterns: ["const [endedExpanded, setEndedExpanded] = useState(false)", "data-capsule-ended-expanded={endedExpanded}", "deleteRecord", "clearEnded"] },
  { feature: "任务558 已结束列表限高+内部滚动", file: "desktop/frontend/src/styles.css", patterns: [".capsule-panel__list", "max-height: min(46vh, 430px)", "overscroll-behavior: contain"] },
  { feature: "任务558 行为钉测试（折叠默认/两段确认删除/重拉目录）", file: "desktop/frontend/src/__tests__/capsule-panel.test.tsx", patterns: ["已结束目录默认折叠，行不渲染", "两段确认后删除调用恰好一次", "删除/清空成功后经 nonce 触发目录重拉"] },
  // tl1435（wt-tl1435，2026-11-06）：运行中区收工作流子代理——两段数据源单
  // 源化。PrepareFresh 派发即落盘 running meta（无转录卡子代理的实时登记面，
  // 工作流节点是活例），前端把 running 态持久化视图折进运行中区（与已结束
  // 区同源 ListSubagentsByParent）+5s 轮询补实时性。merge 顶掉任一环都会退
  // 回「运行中不可见、结束才出现」。
  { feature: "tl1435 派发即登记（PrepareFresh 落盘 running meta，失败即派发失败）", file: "internal/agent/subagent_store.go", patterns: ["mark new subagent %q running"] },
  { feature: "tl1435 运行中区同源合并（running 态持久化视图折进运行段，transcript 卡 ref 去重）", file: "desktop/frontend/src/lib/subagentDirectory.ts", patterns: ["mergePersistedRunningSubagents", "persistedRunningDirectoryEntry"] },
  { feature: "tl1435 面板接线（同源合并+5s 轮询补 transcript 触发不到的实时性）", file: "desktop/frontend/src/components/SubagentsDockPanel.tsx", patterns: ["mergePersistedRunningSubagents", "SUBAGENTS_PERSISTED_POLL_MS"] },
  // tl1443（wt-tl1443，2026-11-06）：recovery fork 全链路决策打点（纯观测面）。
  // 冲突携带双方 digest+账本写者、进程内账本提交环反查对手写路径、每个恢复
  // 出口一行「controller: recovery fork decision」、doctor 全工作区分叉普查。
  // merge 顶掉任一环 = 分叉重新变回「只知道发生了、不知道谁触发谁写的盘」。
  { feature: "tl1443 冲突双方身份证据（digest 三元组+账本写者归类）", file: "internal/agent/save_conflict_identity.go", patterns: ["type SnapshotConflictIdentity struct", "func LedgerWriterOrigin"] },
  { feature: "tl1443 冲突构造点填身份（三处）", file: "internal/agent/save.go", patterns: ["Identity:         newSnapshotConflictIdentity(baseState, nextDigest, existingDigest, ledger)", "newSnapshotConflictIdentity(baseState, nextDigest, existingDigest, ledger)"] },
  { feature: "tl1443 进程内账本提交环（对手写者归因）", file: "internal/agent/save_ledger_trace.go", patterns: ["func noteLedgerCommit", "func RecentLedgerCommit"] },
  { feature: "tl1443 决策行与字段（fork_decision/fork_reason/双方三元组/刹车窗/对手写路径）", file: "internal/control/recovery_fork_trace.go", patterns: ["controller: recovery fork decision", "\"fork_decision\", t.decision", "\"src_rev\", c.BaseRevision", "\"brake_seq\", b.seq", "\"peer_trigger\", p.origin.trigger"] },
  { feature: "tl1443 fork_trigger 枚举表（调用栈→写路径）", file: "internal/control/recovery_fork_trigger.go", patterns: ["var forkTriggerRows = []forkFrameRow{", "func ForkTriggerForFunction", "{\"(*App).tabSnapshotLoop\", forkTriggerTabAutosave}"] },
  { feature: "tl1443 梯子出口接线（包装+逐出口 decide）", file: "internal/control/controller.go", patterns: ["trace := c.beginForkTrace(path, mode, saveErr)", "trace.decide(forkDecisionFork, forkReasonDiverged)", "trace.decide(forkDecisionAdopt, forkReasonBrake)"] },
  { feature: "tl1443 保存路径冲突检出点（rewrite 升级/tool checkpoint）", file: "internal/control/snapshot_same_revision.go", patterns: ["traceConflictEscalation(s, path, err, forkReasonPendingRewrite, rewriteErr, checkpoint)", "traceConflictEscalation(s, path, err, \"\", err, true)"] },
  { feature: "tl1443 doctor 全工作区分叉普查（按日/按触发源/按成因）", file: "internal/doctor/recovery_trace.go", patterns: ["func collectRecoveryForks", "func forkCensusDescends", "recovery forks (all workspaces)"] },
  // 任务462：跨会话消息卡显示双方对话名（contact_id 降为 hover）。解析层丢
  // 了会退回裸 sc_id；降级与 hover 断言丢了会掩盖「id 丢失/空白渲染」回归。
  { feature: "任务462 contact_id→会话名 解析层（TTL 缓存+降级短 id）", file: "desktop/frontend/src/lib/collabContactNames.ts", patterns: ["refreshCollabContactNames", "collabDisplayLabel", "shortContactId"] },
  { feature: "任务462 消息卡 meta 双方会话名（id 进 hover）", file: "desktop/frontend/src/components/Message.tsx", patterns: ["msg.collabRoute", "useCollabContactNames"] },
  { feature: "任务462 收件箱路由/会话链会话名+hover id", file: "desktop/frontend/src/components/CollabInboxPanel.tsx", patterns: ["contactDisplayName", "contactHoverLabel"] },
  { feature: "任务462 测试（有名/降级/hover 保留 id/改名同步）", file: "desktop/frontend/src/__tests__/collab-contact-names.test.tsx", patterns: ["hover keeps the full sender contact_id", "degrades to the truncated id", "the label follows the new title"] },
  // P14 SetActiveTab 移出锁等待（2026-10-04）：切 tab 等锁 p50=28.1s → 锁忙立即切换
  { feature: "P14 锁忙哨兵（errSavePathBusy 零波及接口 + 锁忙立即切换）", file: "internal/control/controller.go", patterns: ["errSavePathBusy"] },
  { feature: "P14 agent save try-lock（持锁贯穿保存临界区）", file: "internal/agent/save.go", patterns: ["SaveSnapshotIfPathFree", "tryLockSessionSavePath", "savePathLockFree"] },
  // X3/X4（wt-zcode-x3，2026-10-04）：中断核实卡显式清除 + autopilot 传递链三断点
  { feature: "X3 显式清除 agent 层（dismiss 结算+回滚规则）", file: "internal/agent/tool_recovery_actions.go", patterns: ["ResolveToolRecoveryDismissed", "dismissed_by_user"] },
  { feature: "X3 guard 拆分 + dismiss 过行门（closed/rotating 分报，running 放行 dismiss）", file: "internal/control/tool_recovery.go", patterns: ["session is closed", "session is switching", 'req.Action != "dismiss"'] },
  // 任务519（wt-519-recovery-card，2026-10-06）撤销 X3 前端半：核实卡降级为
  // 不可交互记录行，dismiss 按钮随交互面整体退役（后端 dismiss 结算语义由上
  // 面两条 X3 锚继续保护，serve API 兼容不破坏）。merge 若把按钮带回来，前端
  // 会重新出现「需要人工核实」的交互卡——519 测试与锚会一起拦。
  { feature: "519 面板降级：无按钮/无 resolve 调用（前端测试钉死）", file: "desktop/frontend/src/__tests__/x3x4-autopilot-view-and-recovery-dismiss.test.ts", patterns: ["panel must not call the resolve action API (task 519)", "panel must not wire any per-call action (task 519)", "must no longer carry the review-interaction key"] },
  { feature: "519 记录行三语中性文案（不再出现「需要核实」标题）", file: "desktop/frontend/src/locales/zh.ts", patterns: ['"toolRecovery.title": "中断的工具调用记录"'] },
  { feature: "X4 断点 A 初始构建补传 autopilot 三元组（tl2010e 字段导出换代；tl2087 装配面迁 effort_wiring.go）", file: "desktop/effort_wiring.go", patterns: ["Autopilot:                  tab.Autopilot", "AutopilotApprovalGrace:     tab.AutopilotApprovalGrace", "AutopilotAskTimeoutEnabled: tab.AutopilotAskTimeoutEnabled"] },
  { feature: "X4 断点 B 后端视图携带 autopilot（tl2010e 迁 tabcore 换代）", file: "desktop/internal/desktop/tabcore/types.go", patterns: ['if s.Autopilot {\n\t\treturn "autopilot"'] },
  { feature: "X4 断点 B 前端 normalize 放行 autopilot", file: "desktop/frontend/src/lib/types.ts", patterns: ['mode === "autopilot"'] },
  { feature: "X4 toggle 判据锚（preference/approval/applied 一行）", file: "desktop/app_modes.go", patterns: ["desktop: autopilot toggle"] },

  // ── P19（wt-zcode-p19r）──────────────────────────────────────────
  // drain_inbox 的 H1 层键是「会话转录路径」而非 contact id：上游若回退成传
  // contact id，收件箱静默失联且 *.inbox 残渣重新落包目录。
  { feature: "P19 drain_inbox 收件箱层传真实会话路径", file: "internal/agent/drain_inbox_tool.go", patterns: ["drainInboxFromSessionInbox(t.cfg.currentSessionPath(), p.Source, settle, remaining)"] },
  // heap pprof 间隔可调键：上游无此键，merge 后丢失只会让间隔退回硬编码，静默。
  { feature: "P19 heap pprof 间隔配置键接线", file: "desktop/perf_monitor.go", patterns: ["perfMonitorHeapDefaultSeconds", "PerfMonitorHeapIntervalSeconds", "time.NewTicker(m.heapInterval)"] },

  // ── 任务469（wt-469-ask-reliability）─────────────────────────────
  // fence/gap 队列位于 P16 收据行之前：ask 被吞必须「可见 + 可自愈」。锚钉
  // 判定纯函数与打点行——合并丢失只会退回静默吞 ask 的断点形态。
  { feature: "469 fence 判定纯函数（丢弃规则逐字保留；丢弃结果收敛为 reconcile 布尔位形态）", file: "desktop/frontend/src/lib/askPanelGate.ts", patterns: ["judgePromptFenceArrival", "return { action: \"drop\", reason: \"epoch-fence\", reconcile: true };"] },
  { feature: "469 fence 丢弃打点+权威对账（ask-panel 行+meta 刷新+重放）", file: "desktop/frontend/src/lib/useController.ts", patterns: ["prompt dropped by stale fence", "schedulePromptFenceReconcile"] },
  { feature: "469 projector 卡住 prompt 上报（gap 修复放弃不吞面板）", file: "desktop/frontend/src/lib/turnEventProjection.ts", patterns: ["onPromptsStranded", "reportStrandedPrompts", "turn-events-gap-repair-epoch-mismatch"] },
  // ── 485（wt-485-lease-release）──────────────────────────────────
  // detached/idle 释放链必须连 tab 的 session lease 一起放（2026-10-05 泄漏
  // 根因）：merge 若顶掉这段，锁句柄随 runtime 释放泄漏、会话永久 busy，
  // 且无冲突标记无编译错误。
  { feature: "485 P0 detached 释放链补 lease 释放（tl2010e 方法降级换代）", file: "desktop/detached_idle_release.go", patterns: ["if old := tabSwapSessionLease(tab, nil); old != nil {", "old.Release()"] },
  // P1 兜底靠「tracker 在唯一汇合点登记 tab 租约」才成立：store 丢登记则兜
  // 底失明，孤儿锁永远无人释放。
  { feature: "485 P1 租约 tracker 汇合点接线（tl2010e 迁 tabcore 换代）", file: "desktop/internal/desktop/tabcore/types.go", patterns: ["syncSessionLeaseTracker(t, key)"] },
  { feature: "485 P1 孤儿自持租约扫描器", file: "desktop/session_lease_leak_sweep.go", patterns: ["orphan in-process session lease released", "sessionLeaseLeakDecision", "agent.SessionLeaseActiveOwnerKeys()"] },
  // agent 侧活动租约键快照是 P1 的数据源，静默回退会让扫描空转。
  { feature: "485 P1 agent 活动租约键快照", file: "internal/agent/session_lease.go", patterns: ["func SessionLeaseActiveOwnerKeys()"] },
  // collab 拒绝退避 + 自持文案：回退则拒绝日志风暴与「另一个窗口」误导复现。
  { feature: "485 P2 collab 拒绝重试退避", file: "desktop/session_collab_pump.go", patterns: ["collabRetryDelay", "deferContactRetry", "p.drain(true, pass)"] },
  { feature: "485 P2 自持 busy 文案去误导", file: "desktop/app_lease.go", patterns: ["already open in this Reasonix instance"] },
  // ── 483（wt-483-optimistic-parallel）─────────────────────────────
  // optimistic_write 的子代理间半边（上游提案 #12052 对照实现）：两处 gate
  // 若被上游 merge 顶掉，双未声明 write_paths 的子代理重新互等串行（实测
  // 干等 30 分钟），且无冲突标记无编译错误。
  { feature: "483 optimistic 子代理间写路径 gate 整体抬升（canStartLocked）", file: "internal/agent/scheduler.go", patterns: ["Task 483: optimistic-parallel mode lifts the subagent-vs-subagent"] },
  { feature: "483 排队 whole-writer 优先权仅保守态生效", file: "internal/agent/claim_live.go", patterns: ["if !s.optimistic.Load() && req.Writer {"] },
  { feature: "483 pump FIFO barrier 仅保守态置位", file: "internal/agent/scheduler.go", patterns: ["the barrier is conservative-only"] },
  // Realize/MarkOpaque 回退成无条件拒绝，则 optimistic 下先写者反被后跑者的
  // whole 声明挡死（负值转移），且切回保守后记录 gate 失效。
  { feature: "483 optimistic Realize 记录不拒绝", file: "internal/agent/scheduler.go", patterns: ["under optimistic-parallel (task 483) the realize is", "if !optimistic {"] },
  { feature: "483 optimistic MarkOpaque 记录不拒绝", file: "internal/agent/scheduler.go", patterns: ["Under optimistic-parallel (task 483) the upgrade is recorded"] },
  { feature: "任务483 调度器并行矩阵测试", file: "internal/agent/scheduler_optimistic_parallel_test.go", patterns: ["TestOptimisticUndeclaredSubagentsRunInParallel", "TestConservativeUndeclaredSubagentsStillSerialize", "TestOptimisticDeclaredUndeclaredPairRuns", "TestOptimisticRealizeRecordsWithoutRefusal"] },

  // ── 任务501（wt-501-heap-high）───────────────────────────────────
  // 阈值高峰快照是 499 内存膨胀取证的先行件：60s 定时池滚动 3 份会冲掉膨胀
  // 现场快照，高峰池（heap-high- 前缀、7 天保留）与防风暴门（单调新高水线 +
  // 30 分钟冷却）是本任务的全部特征。merge 若顶掉，取证能力静默回退且无编译
  // 错误——锚定触发判定形状、两池分离过滤与配置键。
  { feature: "501 高峰快照触发与防风暴门（单调新高水线+冷却）", file: "desktop/perf_monitor.go", patterns: ["func (m *perfMonitor) maybeCaptureHeapHigh", "if tier <= m.heapHighPeakTier && now.Sub(m.lastHeapHighAt) < perfMonitorHeapHighCooldown {", "func (m *perfMonitor) writeHeapHighProfile"] },
  { feature: "501 两池分离（定时池滚动不触 heap-high，每日清理接管 7 天保留）", file: "desktop/perf_monitor.go", patterns: ["perfMonitorHeapHighPrefix", "strings.HasPrefix(name, perfMonitorHeapHighPrefix)"] },
  { feature: "501 配置键双面开关+阈值钳制", file: "internal/config/config.go", patterns: ["experimental_heap_high_profile", "perf_monitor_heap_high_threshold_mb", "PerfMonitorHeapHighDefaultMB"] },
  // ── 任务528（wt-528-heap-threshold-ui）──────────────────────────
  // 501 的阈值原本只能手改 config.toml（提示文案却写「可调」）。本任务补 UI
  // 链路：setter 双写 [desktop] mirror、渲染表 mirror 行、设置面板数值输入
  // （关闭态禁用）。若 merge 顶掉任一环，保存会被静默丢弃或输入框消失且无
  // 编译错误——锚定双写、mirror 渲染行、视图回读与前端输入。
  { feature: "528 heap 阈值 setter 双写（[agent] + [desktop] mirror）", file: "internal/config/edit.go", patterns: ["c.Desktop.PerfMonitorHeapHighThresholdMB = mb", "c.Agent.PerfMonitorHeapHighThresholdMB = mb"] },
  { feature: "528 heap 阈值渲染表 mirror 行", file: "internal/config/render.go", patterns: ["perf_monitor_heap_high_threshold_mb = %d   # desktop: settings-view mirror of [agent] perf_monitor_heap_high_threshold_mb (task 528; 0 = built-in default 6144)"] },
  { feature: "528 heap 阈值视图回读+App setter（tl2058 S2 视图回读随 settingsview 迁包换代拆分；导出名 PerfMonitorHeapHighThresholdForView；tl2065 收拢随迁 binds_settings.go）", file: "desktop/binds_settings.go", patterns: ["func (a *App) SetPerfMonitorHeapHighThresholdMB"] },
  { feature: "528 heap 阈值视图回读（tl2058 S2 随迁 settingsview）", file: "desktop/internal/desktop/settingsview/projection.go", patterns: ["func PerfMonitorHeapHighThresholdForView"] },
  { feature: "528 heap 阈值前端输入（关闭态禁用+重启提示；1134 迁 ExperimentalLabSection）", file: "desktop/frontend/src/components/ExperimentalLabSection.tsx", patterns: ["await app.SetPerfMonitorHeapHighThresholdMB(perfHeapHighThreshold)", "disabled={busy || !Boolean(s.experimentalHeapHighProfile)}"] },
  // ── 378B1（wt-378b1-recall-lazy）────────────────────────────────
  // 召回索引懒构建+缓存是 378 基线内存治理的第一件：Load 去预构建、首召构建
  // 缓存、失效即换快照。若被 merge 顶回「Load 预构建」，无编译错误、行为仍
  // 正确，但 boot/压缩重建/每次记忆写入重新背上全量读取+分词（阶段 A 实测
  // cum 289MB）——锚定懒构建时序、缓存门与两枚行为测试。
  { feature: "378B1 召回索引懒构建（Load 不再预构建+首召缓存）", file: "internal/memory/memory.go", patterns: ["recallMu    sync.Mutex", "func (s *Set) recallIndex()", "378B1: Load no longer builds it eagerly"] },
  { feature: "378B1 AutoRecall 走缓存索引（每轮召回零重建）", file: "internal/memory/recall_index.go", patterns: ["lazily on the first recall and cached on the Set (378B1)", "return autoRecallIndexed(s.recallIndex(), result, opts)"] },
  { feature: "378B1 行为钉（懒构建时序+换快照失效）", file: "internal/memory/recall_index_test.go", patterns: ["TestLoadDefersRecallIndexBuildUntilFirstRecall", "TestRecallIndexInvalidationIsSnapshotSwap", "TestRecallIndexEmptyStoreBuildsOnce"] },

  // ── 任务505（wt-505-session-wall）────────────────────────────────
  // 会话图墙 = 铁律8双路径的增强路径：palette 保底「最近会话」切片(12行)
  // 不动，「跳转会话」入口+网格卡片墙挂在 experimental_session_wall 后
  // (默认关)。锚定调色板门（off=同数组引用/锚点缺失=追加不消失）、分组
  // 排序纯函数（项目桶+时间桶+活跃降序）与开关渲染表——merge 若顶掉，
  // 增强面静默消失且无编译错误。
  { feature: "505 palette 门（off=同引用/on=重载运行时右侧/缺锚追加）", file: "desktop/frontend/src/lib/sessionWall.ts", patterns: ["export function insertSessionWallEntry", "if (!enabled) return cmds;", "cmds.findIndex((c) => c.id === \"cmd-reload-runtime\")"] },
  { feature: "505 图墙分组排序（项目桶/时间桶/活跃降序）", file: "desktop/frontend/src/lib/sessionWall.ts", patterns: ["export function groupSessionsForWall", "export function applySessionWallQuery", "sessionActivityTime(b) - sessionActivityTime(a)"] },
  { feature: "505 图墙面板（网格卡片墙+搜索+双分组模式）", file: "desktop/frontend/src/components/SessionWallPanel.tsx", patterns: ["session-wall__grid", "applySessionWallQuery(sessions, query)", "groupSessionsForWall(filtered, mode"] },
  { feature: "505 开关渲染表行", file: "internal/config/render.go", patterns: ["experimental_session_wall"] },

  // 任务482（wt-482-fence-removal，2026-10-05）：tool recovery fence 拦截已退役。
  // 这些锚保护的 NOT 是 fence 本体（已删），而是「删除后必须继续存活」的共用面：
  // 上游 merge 若把 fence 拦截带回来、或把下面的保留件当死代码删掉，都会静默破坏
  // unattended 判定 / 老会话加载 / 跨会话分类。
  { feature: "482 fence 退役：unattended 判定仍依赖豁免函数（拆留件）", file: "internal/agent/run_loop.go", patterns: ["a.turn.unattended = a.autopilot || toolRecoveryExempt(ctx)"] },
  { feature: "482 fence 退役：豁免函数与 ctx 载体保留", file: "internal/agent/tool_recovery_records.go", patterns: ["func toolRecoveryExempt(ctx context.Context) bool", "func WithToolApprovalMode(", "func WithUnattendedRun(", "a.resolveSideEffectFreeInterruptedCalls()"] },
  { feature: "482 fence 退役：tool_recovery 不在 host 白名单（铁律3）", file: "internal/boot/agent_preset.go", patterns: ["the former \"tool_recovery\" host-control entry"] },
  { feature: "482 fence 退役：记录态类型保留（老会话加载依赖）", file: "internal/event/recovery.go", patterns: ["type RecoveryStatus struct", "RequiresUserDecision"] },
  { feature: "482 fence 退役：老会话 runtime/recovery 投影保留", file: "internal/session/projection.go", patterns: ["func projectRuntimeRecovery"] },
  { feature: "482 fence 退役：跨会话 recovery_required 分类保留", file: "internal/agent/session_subscribe.go", patterns: ["case \"recovery_required\":"] },
  { feature: "482 fence 退役：turn 终态常量保留", file: "internal/event/turn_status.go", patterns: ['TurnRecoveryRequired TurnStatus = "recovery_required"'] },

  // 任务519（wt-519-recovery-card，2026-10-06）：核实卡移除（X5 a1 结算前移）。
  // agent 构造（会话加载）即结算无副作用白名单遗留记录——降级后的记录行不再
  // 为只读遗留记录停留；写类记录保持未决（审计事实，S9 勿动）。merge 若顶掉
  // 构造期结算，崩溃重启后的只读记录会重新挂进记录行直到下一轮对话。
  { feature: "519 构造期结算白名单遗留记录（agent.New 收尾调用）", file: "internal/agent/agent.go", patterns: ["Task 519（核实卡移除，X5 a1 结算前移）", "a.resolveSideEffectFreeInterruptedCalls()"] },
  { feature: "519 行为钉（构造即结算+写类保持未决）", file: "internal/agent/tool_recovery_side_effect_free_test.go", patterns: ["TestNewSettlesLeftoverSideEffectFreeRecords", "write-capable leftover must stay pending"] },

  // 任务531 三条硬锚随 tl1933 子代理三档整体退役（<subagent-policy> 瞬态块、
  // write_paths 引导句与文案钉测试同生共死）；唯一保留的派发指导句已并入
  // 常驻 TaskTool.Description()（internal/agent/task.go），由 retired_subagent_
  // policy_test.go 的 TaskToolDescriptionIncludesConsolidatedDelegationGuidance
  // 把守，此处不再需要文件级锚。

  // 任务508（wt-508-session-metrics，2026-10-06）：list_addressable_sessions 的
  // include_stats 门控（eventsBytes/turns/lastActivityAt）。心跳轮换审计（509）
  // 依赖这条「一次调用拿大小/轮次」的一等公民通道；全部字段是纯文件元数据
  // （一次 os.Stat + 已读 meta 侧车的 turns），零正文解码。merge 若顶掉门控，
  // 工具静默退回无统计状态且无编译错误——锚定门控指针行、stat 助手、turns
  // 接力与门控默认关/开行为钉。
  { feature: "508 include_stats 门控行字段（指针nil=不加键，关时行shape不变）", file: "internal/agent/session_collab_tools.go", patterns: ["EventsBytes    *int64 `json:\"eventsBytes,omitempty\"`", "if includeStats {", "payload[\"stats\"] ="] },
  { feature: "508 stat 助手（只 stat 主事件日志，零正文解码，口径=脚本）", file: "internal/agent/session_collab_tools.go", patterns: ["func sessionEventLogStats(sessionPath string) (eventsBytes, lastActivityAtMS int64)", "store.SessionEventLog(sessionPath)"] },
  { feature: "508 turns 从 meta 侧车接力（scanAddressable 单读携带）", file: "internal/agent/session_collab_tools.go", patterns: ["info.Turns = m.Turns"] },
  { feature: "508 sessioncollab 侧 Turns 透传（ScanDirMeta 拷贝）", file: "internal/sessioncollab/sessioncollab.go", patterns: ["Turns:          info.Turns,"] },
  { feature: "508 行为钉（门控默认关=零键/开=对账读数/缺失文件=0）", file: "internal/agent/session_collab_stats_test.go", patterns: ["TestListAddressableSessionsStatsOffByDefault", "TestListAddressableSessionsStatsOnDemand", "TestListAddressableSessionsStatsMissingEventLog"] },

  // 任务667（wt-667，2026-10-09）：get_session_status 的 include_tasks_and_subagents
  // 可选门控（默认 false 零回归）。数据源纪律=440 面板/557 胶囊同一运行时状态层，
  // 宿主探针在 CLI/测试为 nil 时诚实 known=false 不伪装空集。merge 若顶掉门控，
  // AI 派单后无法自查活跃子代理数（zcode 9 路误判复发）且无编译错误——锚定
  // 参数行、明细渲染、desktop 同源读取、boot 接线与零回归行为钉。
  { feature: "667 include_tasks_and_subagents 门控参数（默认 false 零回归）", file: "internal/agent/session_collab_tools.go", patterns: ["IncludeTasksAndSubagents bool `json:\"include_tasks_and_subagents\"`", "record[\"workDetail\"] = sessionWorkDetailSection"] },
  { feature: "667 workDetail 明细渲染（任务行+子代理行，durationMs/batch，诚实 known=false）", file: "internal/agent/session_work_detail.go", patterns: ["func sessionWorkDetailSection", "len(subagents) is the live active count", "this host did not wire a runtime work-detail probe"] },
  { feature: "667 desktop 同源读取（ctrl.Jobs 跳 interrupted=440 口径 + RunningSubagents 按 tab 过滤=557 口径）", file: "desktop/session_work_detail.go", patterns: ["func (a *App) collabSessionWorkDetail", "job.Status == \"interrupted\"", "a.RunningSubagents()"] },
  { feature: "667 boot 探针接线（Options.OnSessionWorkDetail → collab 配置）", file: "internal/boot/boot.go", patterns: ["OnSessionWorkDetail agent.SessionWorkDetailFunc", "SessionWorkDetail: opts.OnSessionWorkDetail"] },
  { feature: "667 行为钉（无参黄金字节零回归/跨会话明细/无探针与运行时不可见 known=false）", file: "internal/agent/session_status_work_detail_test.go", patterns: ["TestGetSessionStatus667NoFlagByteIdentical", "TestGetSessionStatus667WorkDetailEnrichment", "TestGetSessionStatus667WorkDetailWithoutProbe", "TestGetSessionStatus667WorkDetailRuntimeInvisible"] },
  { feature: "667 与 440/557 面板同源对账钉（逐行一致+批次键透传+detached 可达）", file: "desktop/session_work_detail_test.go", patterns: ["TestCollabSessionWorkDetailSameSourceAsPanels", "ParentToolCallID: \"call_9\"", "sc_detached"] },

  // ── 任务499（wt-499-memory-fix）──────────────────────────────────
  // 桌面版内存膨胀（10-05 现场 14.6GB heap）的持有链两环：graph cache 无字节
  // 上限 + 全仓无失效点。字节上限（总 2048MiB / 单体 1024MiB，账目=st.size）
  // 与关闭失效（关 tab / detached 释放 / 删会话三钩子调 InvalidateSessionGraph）
  // 是本件的全部特征。merge 若顶掉，闭会话图形重新无限滞留且无编译错误——
  // 锚定逐出守卫、失效导出与三处钩子、配置键。
  { feature: "499 cache 字节上限两层（LRU 逐出永不逐 just-put/单体超限拒绝入场）", file: "internal/agent/save_session_graph_cache.go", patterns: ["func sessionGraphCacheEvictOverbudgetLocked", "sessionGraphCacheEntryRefusals.Add(1)", "func SessionGraphCacheByteStats"] },
  { feature: "499 关会话即失效（InvalidateSessionGraph 导出）", file: "internal/agent/save_session_graph_cache.go", patterns: ["func InvalidateSessionGraph(sessionPath string) (freedBytes int64, ok bool)", "func SessionGraphCacheInvalidations"] },
  { feature: "499 失效钩子三落点（关tab/detached释放/删会话）", file: "desktop/tabs.go", patterns: ["invalidated session graph cache on tab close"] },
  { feature: "499 失效钩子 detached 释放", file: "desktop/detached_idle_release.go", patterns: ["invalidated session graph cache on detached release"] },
  { feature: "499 失效钩子删会话", file: "desktop/app_session_delete.go", patterns: ["invalidated session graph cache on session delete"] },
  { feature: "499 配置键字节上限双键+渲染", file: "internal/config/config.go", patterns: ["session_graph_cache_max_mb", "session_graph_cache_entry_max_mb"] },

  // 任务410 Sentinel 降维版（硬禁区底线+出口 secret 扫描，yolo 下也生效）。
  // 三个锚各护一面：前置检查调用点（被顶掉=底线失效）、零模型参与源码断言
  // （被顶掉=LLM 依赖可能静默回流）、用户全局配置段（被顶掉=开关无法持久）。
  { feature: "任务410 审批链固定前置检查（Auto Guard/MCP 快路径/普通门之前）", file: "internal/agent/execute_one.go", patterns: ["sentinel.CheckToolCall(plan.permName, plan.permArgs, a.svc.workspaceRoot)"] },
  { feature: "任务410 零模型参与源码断言（import 白名单）", file: "internal/sentinel/zero_model_test.go", patterns: ["TestSentinelPackageImportsAreModelFree", "allowedImports"] },
  { feature: "任务410 [sentinel] 用户全局配置段（hard_forbidden 默认开+exit_scan 实验开关）", file: "internal/config/config.go", patterns: ["SentinelConfig", "hard_forbidden", "exit_scan"] },
  { feature: "任务410 boot 装配（开关+保护路径+审计 JSONL）", file: "internal/boot/boot.go", patterns: ["sentinel.SetHardForbidden", "sentinel.SetAuditPath"] },
  // ── 任务463（wt-zcode-463 已合入；本锚 wt-463-collapse-all 补登记）──
  // 「收起全部工作过程」折叠/展开双向开关：composer 按钮方向由 transcript
  // 经 workProcessFoldState store 上报的真实折叠状态驱动。merge 若顶掉
  // store 或上报接线，按钮静默退回单向（只收起不展开）且无编译错误——
  // 锚定 store 三导出、聚合纯函数、双向渲染与事件、上报/注销接线、三语。
  { feature: "463 折叠状态 store（上报/注销/订阅三导出）", file: "desktop/frontend/src/lib/workProcessFoldState.ts", patterns: ["export function publishWorkProcessFoldState", "export function clearWorkProcessFoldState", "export function useWorkProcessFoldAggregate"] },
  { feature: "463 全折叠聚合纯函数（手动混合态不误报）", file: "desktop/frontend/src/lib/transcriptRows.ts", patterns: ["export function allWorkProcessesCollapsed("] },
  { feature: "463 composer 双向按钮（方向标记+事件分叉+文案切换）", file: "desktop/frontend/src/components/Composer.tsx", patterns: ["data-fold-state={allFoldsCollapsed ? \"collapsed\" : \"expanded\"}", "allFoldsCollapsed ? \"reasonix:expand-all-folds\" : \"reasonix:collapse-all-folds\"", "const foldToggleLabel = allFoldsCollapsed ? t(\"composer.expandAll\") : t(\"composer.collapseAll\");"] },
  { feature: "463 transcript 状态上报+注销+展开接线", file: "desktop/frontend/src/components/Transcript.tsx", patterns: ["publishWorkProcessFoldState(tabId, {", "return () => clearWorkProcessFoldState(boundTabId);", "const handleExpandAll = useTranscriptCommand(() => {", "window.addEventListener(\"reasonix:expand-all-folds\", onExpandAll);"] },
  { feature: "463 三语文案 zh", file: "desktop/frontend/src/locales/zh.ts", patterns: ["\"composer.expandAll\": \"展开全部工作过程\""] },
  { feature: "463 三语文案 zh-TW", file: "desktop/frontend/src/locales/zh-TW.ts", patterns: ["\"composer.expandAll\": \"全部展開工作過程\""] },
  { feature: "463 三语文案 en", file: "desktop/frontend/src/locales/en.ts", patterns: ["\"composer.expandAll\": \"Expand all work processes\""] },
  { feature: "463 双向开关测试存续", file: "desktop/frontend/src/__tests__/fold-toggle-button.test.tsx", patterns: ["allWorkProcessesCollapsed", "reasonix:expand-all-folds"] },
  // ── 任务465（wt-465-autopilot-4th；两维矩阵 + X4 断点 C）──
  // 第一维【询问/自动/Yolo/autopilot】×第二维【常规/计划/目标】：autopilot
  // 隐含 yolo，档位切换自动满足 325 前置并留痕（assumed_yolo）；goal×autopilot
  // 合法同开，合成标签不再承载全部状态（wire 裸旗）；「+」菜单运行中不可点的
  // 缺口由模式条第四档承接；desktopTabEntry 补 autopilot 列，重启忠实保留。
  // merge 若顶掉任一环：档位静默失效 / 重启丢旗 / goal 被清——均无编译错误。
  { feature: "465 断点C desktopTabEntry autopilot 列（持久化 decl tl2010e 迁 tabcore+恢复写入换代）", file: "desktop/tabs_persistence_types.go", patterns: ["Autopilot:   tab.Autopilot,"] },
	{ feature: "465 断点C desktopTabEntry autopilot 列 decl（tl2010e 迁 tabcore）", file: "desktop/internal/desktop/tabcore/types.go", patterns: ["Autopilot bool `json:\"autopilot,omitempty\"`"] },
  { feature: "465 恢复路径双源+325 再过门（tl2010e 字段导出换代）", file: "desktop/app_tabs.go", patterns: ["entry.Autopilot || sidecarAutopilot", "tab.Autopilot, tab.AutopilotMaxRuntime, tab.AutopilotApprovalGrace"] },
  { feature: "465 档位自动满足 yolo+双留痕（slog assumed_yolo+notice）", file: "desktop/app_modes.go", patterns: ["effectiveApproval = control.ToolApprovalYolo", "\"assumed_yolo\", assumedYolo", "NoticeCodeAutopilotAssumedYolo, autopilotAssumedYoloText"] },
  { feature: "465 两维独立：dim-2 播种不清旗（tl2010e 字段导出换代）", file: "desktop/app_modes.go", patterns: ["autopilotOn, autopilotRuntime, autopilotGrace := tab.Autopilot, tab.AutopilotMaxRuntime, tab.AutopilotApproval", "\"autopilot_pre\", wasAutopilot, \"autopilot_post\", autopilotOn"] },
  { feature: "465 门文件新 notice 码（决策记录）", file: "desktop/autopilot_gate.go", patterns: ["NoticeCodeAutopilotAssumedYolo = \"autopilot_assumed_yolo\"", "autopilotAssumedYoloText"] },
  // tl1933：SubagentPolicy 字段随三档退役摘除后该行 gofmt 对齐收窄（多空格→
  // 单空格），锚随件换代——Autopilot 字段与赋值行本身语义不变（465 原锚）。
  { feature: "465 wire 裸旗（tl2010e 字段导出换代）", file: "desktop/app_tab_status.go", patterns: ["Autopilot bool `json:\"autopilot,omitempty\"`", "Autopilot:              snap.Autopilot,"] },
  { feature: "465 TabMeta 裸旗赋值（tl2010e 字段导出换代）", file: "desktop/tabs.go", patterns: ["Autopilot: tab.Autopilot,"] },
  { feature: "465 profile 裸旗（两维底层状态同时在）", file: "desktop/frontend/src/lib/composerProfile.ts", patterns: ["autopilot: boolean", "function profileAutopilot(raw: boolean | undefined, label: CollaborationMode): boolean", "autopilot: profileAutopilot(meta.autopilot, collaborationMode)"] },
  { feature: "465 模式条第四档（按钮+滑块跟随裸旗）", file: "desktop/frontend/src/components/Composer.tsx", patterns: ["composer-modebar__item--autopilot", "data-mode={autopilotModeOn ? \"autopilot\" : toolApprovalMode}", "onClick={() => chooseTaskMode(\"autopilot\")}"] },
  { feature: "465 徽章只承载第二维+菜单 autopilot 撤出", file: "desktop/frontend/src/components/Composer.tsx", patterns: ["(planModeOn || goalModeOn)", "任务 465 两维矩阵：autopilot 移入模式条第四档（第一维）"] },
  { feature: "465 四格布局（网格+滑块四等分+yolo 配色）", file: "desktop/frontend/src/styles.css", patterns: ['.composer-modebar--approval[data-autopilot="on"] {', "width: calc((100% - 4px) / 4);", '.composer-modebar[data-mode="autopilot"] {'] },
  { feature: "465 owner 分支（autopilot 档不清 goal+离 yolo 镜像联动）", file: "desktop/frontend/src/app-runtime/composerModeOwner.ts", patterns: ["request.kind === \"collaboration\" && request.mode === \"autopilot\"", "patch.autopilot = false;"] },
  { feature: "465 档位排干对账（普通工具卡精确清卡）", file: "desktop/frontend/src/lib/useController.ts", patterns: ['(visible.kind ?? "tool") === "tool"'] },
  { feature: "465 三语文案 zh", file: "desktop/frontend/src/locales/zh.ts", patterns: ["\"notice.autopilotAssumedYolo\": \"Autopilot 已开启：审批自动切到 Yolo（决策已记录）。\""] },
  { feature: "465 三语文案 zh-TW", file: "desktop/frontend/src/locales/zh-TW.ts", patterns: ["\"notice.autopilotAssumedYolo\": \"Autopilot 已開啟：審批自動切到 Yolo（決策已記錄）。\""] },
  { feature: "465 三语文案 en", file: "desktop/frontend/src/locales/en.ts", patterns: ['"notice.autopilotAssumedYolo": "Autopilot on: approval switched to YOLO automatically (decision recorded)."'] },
  { feature: "465 notice 按码本地化映射", file: "desktop/frontend/src/lib/controllerNotices.ts", patterns: ["autopilot_assumed_yolo: \"notice.autopilotAssumedYolo\""] },
  { feature: "465 两维矩阵测试存续", file: "desktop/frontend/src/__tests__/task465-two-axis-matrix.test.ts", patterns: ["goalAutopilotProfile.autopilot", "不得清 goal", "executeComposerMode"] },
  { feature: "465 Go 门矩阵测试存续（四档自动满足/两维独立/断点C）", file: "desktop/autopilot_gate_test.go", patterns: ["TestAutopilotTierPreservesTaskDimension", "TestRestoreTabEntryCarriesAutopilotFlag", "NoticeCodeAutopilotAssumedYolo"] },

  // ── 任务546 新建会话「沿用最近会话的目录」──
  // cwd 语义必须单源：选取可用性判定走 545 的 SessionWorkspaceRoot，merge
  // 若另起炉灶（自写 stat/绝对性判断）即为两套机制。菜单无候选不出现、
  // 失效回落必须带可见提示（不静默）、主 + 按钮行为不变。
  { feature: "任务546 最近活动会话 cwd 选取（复用545共用解析）", file: "internal/agent/session_workspace.go", patterns: ["func LatestSessionWorkspaceRoot", "SessionWorkspaceRoot(info.Path)"] },
  { feature: "任务546 Wails 绑定（本机会话目录枚举，不跨设备）", file: "desktop/latest_session_workspace_shells.go", patterns: ["func (a *App) LatestSessionWorkspace", "a.knownSessionDirs()"], anchorNote: "装配体 LatestSessionWorkspaceFrom 迁 desktop/internal/desktop/session/latest_session_workspace.go（tl2011 波3a C2；壳留 App 取数+委托）" },
  { feature: "任务546 TabBar 下拉（主按钮不变+无候选不出现）", file: "desktop/frontend/src/components/TabBar.tsx", patterns: ["onFetchLastSessionWorkspace", "tabbar__new-caret", "last-session-workspace"] },
  { feature: "任务546 失效回落可见提示", file: "desktop/frontend/src/App.tsx", patterns: ["tabBar.lastCwdFallback"] },
  { feature: "任务546 AppRuntime 挂载点接线（20261206 包141 随件换代：AppRuntimeView 已被 tl2043 批0 围栏手术整删，锚迁 App.tsx 存活落点）", file: "desktop/frontend/src/App.tsx", patterns: ["onNewTabInWorkspace"] },
  { feature: "任务546 桥接声明", file: "desktop/frontend/src/lib/bridge.ts", patterns: ["LatestSessionWorkspace(): Promise<LastSessionWorkspaceInfo>"] },
  { feature: "任务546 locale zh", file: "desktop/frontend/src/locales/zh.ts", patterns: ["tabBar.lastCwd"] },
  { feature: "任务546 locale zh-TW", file: "desktop/frontend/src/locales/zh-TW.ts", patterns: ["tabBar.lastCwd"] },
  { feature: "任务546 locale en", file: "desktop/frontend/src/locales/en.ts", patterns: ["tabBar.lastCwd"] },
  { feature: "任务546 下拉样式（styles/ 拆分迁 mode-classic.css）", file: "desktop/frontend/src/styles/mode-classic.css", patterns: [".tabbar__new-caret", ".tabbar__newmenu-path"] },
  { feature: "任务546 测试存续（含失效对立输入）", file: "internal/agent/session_workspace_test.go", patterns: ["TestLatestSessionWorkspaceRootStaleDirectoryReportedNotSilentlySkipped"] },
  // ── 任务550（wt-550-ghost-topic）侧栏闪现与修复横幅（机制验收 2026-10-06 修订版）──
  // 四个锚各护一条机制：merge 丢掉任何一条，「半持久化幽灵」就会复发——
  // 索引写失败重新被 `_ =` 吞掉（①）、三源失配重新不可查询（②）、可见性
  // 判据重新依赖时序/修复态（③）、横幅重新回退旧字段 repairPending（①）。
  { feature: "550① 索引写失败不吞（计数+结构化日志，两处写入点）", file: "desktop/app_modes.go", patterns: ["topicIndexWriteFailures.Add(1)", "new-session topic index write failed", "first-turn topic index write failed"] },
  { feature: "550② 三源对账（tabs↔topic-state↔会话文件，失配可查询不自动删）", file: "desktop/topic_inventory.go", patterns: ["func (a *App) ReconcileTopicInventory", "func (a *App) GetTopicInventoryMismatches", "topicInventoryIndexTopicWithoutSessions"] },
  { feature: "550② 启动加载时对账接线", file: "desktop/session_catalog_lifecycle.go", patterns: ["logTopicInventorySummary(a.reconcileTopicInventory(ctx))"] },
  { feature: "550② catalog 零会话 tombstone 可分离读（对账依赖）", file: "internal/sessioncatalog/catalog.go", patterns: ["func (c *Catalog) GetTopicWithSessionCount"] },
  { feature: "550③ 项目树可见性单一稳定判据（运行时行，包144 tl2077 迁包）", file: "desktop/internal/desktop/session/session_catalog_view.go", patterns: ["func RuntimeTopicRowIsBlank"] },
  { feature: "550③ 项目树可见性单一稳定判据（目录行，包143 ①catalog C1b 迁包）", file: "desktop/internal/desktop/session/session_catalog_topic_rows.go", patterns: ["func OrdinaryTreeHidesBlankShell"] },
  { feature: "550① 修复横幅只信精确字段（去掉 repairPending 回退）", file: "desktop/frontend/src/lib/sessionCatalogPresentation.ts", patterns: ["(repairActive ?? 0) > 0"] },
  { feature: "550 横幅回退链对立输入测试存续", file: "desktop/frontend/src/__tests__/session-catalog-notice.test.ts", patterns: ["must never resurrect the legacy repairPending"] },
  // ── 任务498（wt-498-projectiondb-v2）：projectiondb v2 路线收口——
  // 「验证式单次原子替换 + 中断即弃、幂等重跑」。v1 三件基建
  // （integrity/rebuild_resume/rebuild_validation）fork 从未拥有，
  // 此处锚定 v2 语义三件套：中断语义成文、崩溃残留清扫、
  // 校验实质化（新连接从磁盘重读，页缓存不得掩盖损坏）。
  { feature: "498 中断语义成文 + 崩溃残留清扫", file: "internal/projectiondb/projectiondb.go", patterns: ["cleanOrphanRebuildResidues", "discard on interrupt, idempotent rerun"] },
  { feature: "498 校验实质化（新连接磁盘重读判决）", file: "internal/projectiondb/projectiondb.go", patterns: ["func validateReplacementFile", "mode=ro&immutable=1", "mask on-disk corruption"] },
  { feature: "498 中断注入测试四件（取消/残留清扫/备份保留/校验失败不替换）", file: "internal/projectiondb/projectiondb_test.go", patterns: ["TestRebuildCancellationKeepsOldDatabaseAndCleansSibling", "TestRebuildSweepsCrashResidueBeforeRebuilding", "TestRebuildKeepsRetainedBackupsWhileSweepingSiblings", "TestRebuildValidationFailureDoesNotSwap"] },
  // ── 任务567 ask 链路读数埋点 + 工具卡占位态 ──
  // 后端三处 slog 检查点（entry/prompt_lock/ask_emit）支撑弹窗延时的桌面端
  // 二分归因；merge 若顶掉：埋点静默消失，84s 归因重新不可做。
  { feature: "567 ask 链路三检查点 slog（entry/prompt_lock/ask_emit）", file: "internal/control/controller.go", patterns: ["[ask-panel] ask chain checkpoint", "\"stage\", \"entry\"", "\"stage\", \"prompt_lock\"", "\"stage\", \"ask_emit\""] },
  // 前端 ask 卡 pending 占位替换「JSON 入参原文+跑秒」的误导呈现（567 调研
  // 报告第七节）；merge 若顶掉：占位回退成「看起来像卡死」的工具卡。
  { feature: "567 ask 卡 pending 占位判据", file: "desktop/frontend/src/components/ToolCard.tsx", patterns: ["const askPending = item.name === \"ask\" && item.status === \"running\";"] },
  { feature: "567 占位三语文案 zh", file: "desktop/frontend/src/locales/zh.ts", patterns: ["\"tool.askWaiting\": \"等待用户确认…\""] },
  { feature: "567 占位三语文案 zh-TW", file: "desktop/frontend/src/locales/zh-TW.ts", patterns: ["\"tool.askWaiting\": \"等待使用者確認…\""] },
  { feature: "567 占位三语文案 en", file: "desktop/frontend/src/locales/en.ts", patterns: ["\"tool.askWaiting\": \"waiting for your answer…\""] },
  { feature: "567 占位态测试存续", file: "desktop/frontend/src/__tests__/tool-card-ask-pending.test.tsx", patterns: ["pending ask card shows the waiting placeholder", "pending ask card does not render the raw args JSON"] },

  // ── 任务504→651（wt-651，2026-10-09）─────────────────────────────
  // 对话标签权限指示三档（651：badge | off | background，默认 badge；
  // 504 布尔键 experimental_tab_mode_tint 退役为 legacy 别名）。背景色档
  // 10% 低透明底色代替 plan/goal/auto/yolo 文本徽章，且与徽章统一权威
  // 色 token（651 追加）。merge 若顶掉阶梯纯函数或 CSS 映射段，background
  // 档下标签静默退回「无徽章无底色」（506 压缩档起徽章本就不渲染，无编
  // 译错误）——锚定阶梯纯函数与写入点、CSS 五档映射与色源统一、三档
  // 开关门与色板映射测试、新旧配置键渲染行。
  { feature: "504 色调阶梯纯函数（审批档压过协作档，autopilot 居首）", file: "desktop/frontend/src/components/TabBar.tsx", patterns: ["export type TabModeTint", "export function tabModeTintFor", "data-mode-tint={modeTint ?? undefined}"] },
  { feature: "504 CSS 五档映射与低透明底色（badge/off 档=属性不存在零匹配；styles/ 拆分迁 mode-classic.css）", file: "desktop/frontend/src/styles/mode-classic.css", patterns: [".tabbar .tabbar__tab[data-mode-tint=\"yolo\"] { --tab-tint-color: var(--mode-yolo-bg); }", ".tabbar .tabbar__tab[data-mode-tint]:not(.tabbar__tab--active)"] },
  { feature: "651 三档开关门（badge|off|background，默认 badge；504 布尔门退役）", file: "desktop/frontend/src/lib/labFlags.ts", patterns: ["normalizeTabPermissionIndicator", "applyTabPermissionIndicator", "badge"] },
  { feature: "651 色源统一（tint 与徽章同 token，禁裸色值；styles/ 拆分迁 mode-classic.css）", file: "desktop/frontend/src/styles/mode-classic.css", patterns: [".tabbar .tabbar__tab[data-mode-tint=\"plan\"] { --tab-tint-color: var(--mode-plan-fg); }", ".tabbar .tabbar__tab[data-mode-tint=\"goal\"] { --tab-tint-color: var(--mode-goal-fg); }"] },
  { feature: "504 四档映射与色板测试（两两不同色）", file: "desktop/frontend/src/__tests__/tabbar-tab-mode-tint.test.tsx", patterns: ["tabModeTintFor(\"autopilot\", \"yolo\")", "五档色值两两不同"] },
  { feature: "504 配置键渲染行（fixed-key-set 规则）", file: "internal/config/render.go", patterns: ["experimental_tab_mode_tint"] },

  // ── 任务 552:标签页概览面板（放大镜左侧入口:搜索 + 打开的标签页 + 最近关闭）──
  // 锚定搜索算法五档加权、最近关闭栈上限与去重、行内关闭防误触、三套 chrome
  // 入口接线、App 关闭漏斗入栈与 topic 导航重开、三语文案。
  { feature: "552 搜索算法（AND 过滤+五档加权+稳定排序）", file: "desktop/frontend/src/lib/tabOverviewSearch.ts", patterns: ["export function filterAndRankTabSearchItems", "return score + 120;", "return score + 90;", "return score + 70;", "return score + 40;", "return score + 20;"] },
  { feature: "552 最近关闭栈（上限8/同身份去重置顶/重开即剪除）", file: "desktop/frontend/src/lib/tabOverviewModel.ts", patterns: ["export const RECENT_CLOSED_TAB_LIMIT = 8", "export function pushRecentClosedTab", "export function pruneRecentClosedTabs", "export function tabReopenIdentity"] },
  { feature: "552 面板组件（两组+行内×防误触+60s 相对时间刷新）", file: "desktop/frontend/src/components/TabOverviewPanel.tsx", patterns: ["tab-overview__item-close", "event.stopPropagation();", "window.setInterval(() => setNow(Date.now()), 60_000)", "tabOverview.searchPlaceholder"] },
  { feature: "552 三套 chrome 入口接线（放大镜左侧）", file: "desktop/frontend/src/components/AppChrome.tsx", patterns: ["{tabOverview}", "tabOverview?: ReactNode"] },
  { feature: "552 App 接线（关闭漏斗入栈+topic 导航重开）", file: "desktop/frontend/src/App.tsx", patterns: ["pushRecentClosedTab(current, closedTabSnapshot, Date.now())", "pruneRecentClosedTabs(current, tabMetas)", "kind: \"topic\", scope, workspaceRoot, topicId, sessionPath"] },
  { feature: "552 测试存续（搜索加权+面板行为）", file: "desktop/frontend/src/__tests__/tab-overview-model.test.ts", patterns: ["filterAndRankTabSearchItems", "pushRecentClosedTab", "stopPropagation"] },
  { feature: "552 三语文案 zh", file: "desktop/frontend/src/locales/zh.ts", patterns: ["\"tabOverview.searchPlaceholder\": \"搜索标签页…\"", "\"tabOverview.recentlyClosed\": \"最近关闭的标签页\""] },
  { feature: "552 三语文案 en", file: "desktop/frontend/src/locales/en.ts", patterns: ["\"tabOverview.searchPlaceholder\": \"Search tabs…\"", "\"tabOverview.recentlyClosed\": \"Recently closed\""] },
  { feature: "552 三语文案 zh-TW", file: "desktop/frontend/src/locales/zh-TW.ts", patterns: ["\"tabOverview.searchPlaceholder\": \"搜尋標籤頁…\"", "\"tabOverview.recentlyClosed\": \"最近關閉的標籤頁\""] },

  // 任务560（wt-560-loading-copy，2026-10-07）：会话加载分阶段文案 + 预期时长。
  // 后端只发布既有埋点阶段名（纯内存 sync.Map，锁内零 IO）；前端轮询映射为
  // 「读取会话索引 / 还原消息历史」两态主标题，未知阶段回落通用文案。
  { feature: "任务560 阶段名→文案映射与兜底", file: "desktop/frontend/src/lib/sessionLoadPhase.ts", patterns: ["live-index-load", "cold-eventlog", "sessionRecovery.loadingHistory"] },
  { feature: "任务560 横幅分阶段主标题+等待行+loadingHint", file: "desktop/frontend/src/components/SessionRecoveryBanner.tsx", patterns: ["historyLoadPhaseKey(phase)", "sessionRecovery.waitedSeconds", "sessionRecovery.loadingHint", "session-recovery__wait"] },
  { feature: "任务560 后端阶段发布注册表（纯内存零 IO）", file: "desktop/history_slice_timing.go", patterns: ["historyLoadPhases", "func (a *App) HistoryLoadPhase"] },
  { feature: "任务560 三语文案 zh", file: "desktop/frontend/src/locales/zh.ts", patterns: ["\"sessionRecovery.loadingIndex\": \"正在读取会话索引…\""] },
  { feature: "任务560 三语文案 zh-TW", file: "desktop/frontend/src/locales/zh-TW.ts", patterns: ["\"sessionRecovery.loadingIndex\": \"正在讀取會話索引…\""] },
  { feature: "任务560 三语文案 en", file: "desktop/frontend/src/locales/en.ts", patterns: ["\"sessionRecovery.loadingIndex\": \"Reading session index…\""] },

  // ── 任务 512 提示音速率/截断/曲目 ──────────────────────────────────────
  { feature: "512 1.25× 速率 + 截断常量（598：3s 改 10s）", file: "desktop/frontend/src/lib/sound.ts", patterns: ["UPDATE_CHIME_PLAYBACK_RATE = 1.25", "UPDATE_CHIME_MAX_PLAY_MS = 10000", "UPDATE_CHIME_FADE_OUT_S = 0.2", "pointermove is listed"] },
  { feature: "512 马里奥资产版权守卫（公开构建条件导入）", file: "desktop/frontend/src/lib/sound.ts", patterns: ["__CHIME_LOCAL_ASSETS__", "../assets/sounds/mario-theme.wav?url"] },
  { feature: "512 曲目下拉（公开构建仅 Nokia；1134 迁 ExperimentalLabSection）", file: "desktop/frontend/src/components/ExperimentalLabSection.tsx", patterns: ["SetUpdateChimeTune(value)", "settings.updateChimeTune"] },
  { feature: "512 曲目配置字段+归一化（Go）", file: "internal/config/desktop_preferences.go", patterns: ["update_chime_tune"] },
  { feature: "512 曲目 setter（Go）", file: "internal/config/edit.go", patterns: ["func (c *Config) SetUpdateChimeTune", "func (c *Config) UpdateChimeTuneMode"] },
  { feature: "512 三语文案 zh", file: "desktop/frontend/src/locales/zh.ts", patterns: ["\"settings.updateChimeTune\": \"提示音曲目\"", "\"settings.updateChimeTune.mario\": \"超级马里奥\""] },
  { feature: "512 三语文案 zh-TW", file: "desktop/frontend/src/locales/zh-TW.ts", patterns: ["\"settings.updateChimeTune\": \"提示音曲目\"", "\"settings.updateChimeTune.mario\": \"超級瑪利歐\""] },
  { feature: "512 三语文案 en", file: "desktop/frontend/src/locales/en.ts", patterns: ["\"settings.updateChimeTune\": \"Chime melody\"", "\"settings.updateChimeTune.mario\": \"Super Mario\""] },
  { feature: "512 速率/截断测试存续", file: "desktop/frontend/src/__tests__/task512-chime-rate-interrupt.test.ts", patterns: ["UPDATE_CHIME_PLAYBACK_RATE", "UPDATE_CHIME_MAX_PLAY_MS"] },

  // ── 任务 598 提示音收尾（马里奥本地构建判定 + 截断 10s）───────────────
  { feature: "598 本地构建启用马里奥资产（build-local-installer 导出 env，默认 1）", file: "scripts/build-local-installer.sh", patterns: ["REASONIX_CHIME_LOCAL_ASSETS:-1"] },
  { feature: "598 公开构建摇除马里奥（define 折叠守卫，修 512 摇除失守）", file: "desktop/frontend/src/lib/sound.ts", patterns: ["if (typeof __CHIME_LOCAL_ASSETS__ === \"undefined\") return null;", "if (!__CHIME_LOCAL_ASSETS__) return null;"] },
  { feature: "598 截断 10 秒三语 zh", file: "desktop/frontend/src/locales/zh.ts", patterns: ["最长播放 10 秒"] },
  { feature: "598 截断 10 秒三语 zh-TW", file: "desktop/frontend/src/locales/zh-TW.ts", patterns: ["最長播放 10 秒"] },
  { feature: "598 截断 10 秒三语 en", file: "desktop/frontend/src/locales/en.ts", patterns: ["Plays for at most 10 seconds"] },

  // ── 任务562 实验室三档徽章（推荐/可选/未稳定/已退役；621 修正计数 46→48）──
  { feature: "任务562 Go 档位注册表（渲染表同源，含已退役项）", file: "internal/config/render.go", patterns: ["var labFeatureTiers = []labFeatureTier{", "labNonFeatureKeys", "labSpecialKeys"] },
  // 任务562 门禁测试随件退役（1072 裁决，51580cebe：render_artifact 退役时整删 render_lab_tiers_test.go）；档位门禁语义由前端 task562-experiment-tiers.test.ts 计数钉（562 验收测试条）+ render.go labFeatureTiers 注册表锚继续把守。
  // tl1844 锚形状化（tl1818 纪律：修锚不修逻辑+归因注明）：LAB_TIER_COUNTS 改
  // 活注册表归并导出后常量字面行不复存在，快照子串 patterns（stable: 9/unstable: 7）
  // 换结构存在性（deriveLabTierCounts 归并函数）；数值一致性归 task562①/1005①/
  // task704-switch⑦「活分布 ≡ LAB_TIER_COUNTS」自洽钉把守（tl1831d2 报告候选
  // C），本锚退为「机制存在性」防线。案C 第 10 处漏跟（848/849 红）即本锚快照
  // 形态+feature 文案带数值所致，文案一并去数值（数值进锚=下次升档必红的定时器）。
  { feature: "任务562 前端档位镜像（单一展示事实源；tl1844 起 LAB_TIER_COUNTS 由活注册表归并导出，计数锚形状化——数值一致性归 562 自洽钉，本锚只钉机制存在性）", file: "desktop/frontend/src/lib/experimentTiers.ts", patterns: ["LAB_TIER_COUNTS", "deriveLabTierCounts", "LAB_WALL_PICKS", "EXPERIMENT_FEATURE_TIERS"] },
  { feature: "任务562 徽章组件（纯展示；621 加档位 tooltip）", file: "desktop/frontend/src/components/TierBadge.tsx", patterns: ["LAB_TIER_LABEL_KEYS", "LAB_TIER_DESC_KEYS", "title={t(LAB_TIER_DESC_KEYS[tier])}", "lab-tier-badge--"] },
  { feature: "任务562 设置页 rail+成员开关接线（774 徽章聚合 + 1134 rail 迁 ExperimentalLabSection；tl1487 一组③撤 modelCapabilityFilter retired 只读行，第三锚随之退役）", file: "desktop/frontend/src/components/ExperimentalLabSection.tsx", patterns: ["labEntryBadgeTier(labLayoutResolved.layout, entry.id)", "labLabel(\"autopilot\""] },
  { feature: "任务562 图墙精选区（16 项同源徽章，563 再扩卡片）", file: "desktop/frontend/src/components/LabPicksWall.tsx", patterns: ["LAB_WALL_PICKS.map", "<TierBadge", "satisfies Readonly<Record<LabWallPickId, string>>"] },
  { feature: "任务562 图墙挂载于引导弹窗", file: "desktop/frontend/src/components/ForkFeaturesIntroDialog.tsx", patterns: ["<LabPicksWall t={t} />"] },
  // tl1844 锚形状化（tl1818 纪律修锚不修逻辑+归因）：原快照锚钉完整计数断言串
  // （=== 9/52/28/7/0），案C 升档 51/29→52/28 漏跟即红（848/849，d2 实锤）。
  // 计数一致性已由 task562①「活分布 ≡ LAB_TIER_COUNTS」自洽钉把守（tl1844
  // 换代），本锚 patterns 换自洽断言结构串，feature 文案去具体数值。
  { feature: "任务562 验收测试（计数/图墙/Go同源比对/locale；621 豁免式比对；tl1844 锚形状化：计数快照串→「活分布 ≡ LAB_TIER_COUNTS」自洽断言结构串，案C 第 10 处漏跟后按 tl1818 纪律修锚不修逻辑）", file: "desktop/frontend/src/__tests__/task562-experiment-tiers.test.ts", patterns: ["LAB_TIER_COUNTS.stable === counts.stable", "config-only exemption", "display/json-bridge/container exemptions", "agree on every shared tier"] },
  // 任务621：徽章只挂主控开关行 +「（实验）」后缀清零（2026-10-08 用户口径）。
  { feature: "任务621 徽章只挂主控开关行（1134 迁 ExperimentalLabSection；tl1487 coldCacheCompact 转 labLabel 主控行，裸 label 兄弟行减一）", file: "desktop/frontend/src/components/ExperimentalLabSection.tsx", patterns: ["label={t(\"settings.researchBudget\")}", "label={t(\"settings.perfMonitor\")}", "label={t(\"settings.collabGuidanceMerge\")}", "labLabel(\"tabModeTint\"", "labLabel(\"coldCacheCompact\""] },
  { feature: "任务621 验收测试（单徽章/主控行钉/后缀清零/tooltip/三语）", file: "desktop/frontend/src/__tests__/task621-lab-tier-badges.test.ts", patterns: ["no feature carries more than one pane badge", "sibling/dial rows render bare labels", "carries no experimental text marker", "title={t(LAB_TIER_DESC_KEYS[tier])}"] },
  // 任务 468：高速模型 UI 接线（318 收尾）。三处缺口各一道锚：render 渲染行
  // （缺了 = 手写配置被保存抹掉）、provider 级 setter、弹框勾选草稿链。
  { feature: "468 render 渲染行（full + project delta 双路径）", file: "internal/config/render.go", patterns: ["high_speed_models = %s", "len(p.HighSpeedModels) > 0"] },
  { feature: "468 provider 级 setter（config + desktop 桥接）", file: "internal/config/edit.go", patterns: ["func (c *Config) SetProviderModelHighSpeed"] },
  { feature: "468 desktop 桥接 setter（tl2065 收拢随迁 binds_settings.go）", file: "desktop/binds_settings.go", patterns: ["func (a *App) SetProviderModelHighSpeed", "applyModelConfigChange"] },
  { feature: "468 弹框勾选（总闸联动隐藏）", file: "desktop/frontend/src/components/ProviderModelDialog.tsx", patterns: ["highSpeedSwitchOn", "high-speed-model-toggle"] },
  { feature: "468 编辑器草稿透传（保存不抹掉）+ 行内实时徽标（tl2494 拆 ProviderEditorModelPicker/ProviderModelDraftPicker 独立组件随件换代拆锚：状态行留 SettingsPanel、行内徽标迁 Picker）", file: "desktop/frontend/src/components/SettingsPanel.tsx", patterns: ["highSpeedModelNames"] },
  { feature: "468 行内实时徽标（tl2494 迁 Picker）", file: "desktop/frontend/src/components/ProviderEditorModelPicker.tsx", patterns: ["high-speed-row-badge"] },
  { feature: "468 前后端测试存续", file: "desktop/frontend/src/__tests__/task468-high-speed-model.test.tsx", patterns: ["high-speed-model-toggle", "connection save"] },


  // ── 任务563 图墙 16 项三要素 + 弹窗详情（表B 第6/7列 + 实时状态 + 建议开启角标）──
  { feature: "任务563 图墙卡片三要素（徽章/一句话效果/实时状态）", file: "desktop/frontend/src/components/LabPicksWall.tsx", patterns: ["lab-picks-wall__card-effect", "lab-picks-wall__card-state", "useLabWallOn()", "suggestEnable(EXPERIMENT_FEATURE_TIERS[id], on)"] },
  { feature: "任务563 详情弹窗（portal 挂 body 防 529 裁剪，Escape 仅关顶层）", file: "desktop/frontend/src/components/LabPickDetailDialog.tsx", patterns: ["createPortal(", "document.body", 'addEventListener("keydown", onKey, true)'] },
  { feature: "任务563 图墙实时状态经 context（钉死挂载串不动，features 数组派生）", file: "desktop/frontend/src/lib/labWallOn.ts", patterns: ["LabWallOnContext", "labWallOnFor"] },
  { feature: "任务563 表B 文案运行时数据（yaml labPicks 段，词不带货）", file: "desktop/frontend/src/lib/forkFeaturesYaml.ts", patterns: ["labPicks: LabPickCopy[]", "labPickCopyFor"] },
  { feature: "任务563 建议开启规则（仅推荐档且未开启，纯函数单源）", file: "desktop/frontend/src/lib/experimentTiers.ts", patterns: ["export function suggestEnable(tier: LabTier, on: boolean): boolean"] },
  { feature: "任务563 状态提供方（ExperimentalSection 从 features 派生，合并卡成员读自身键；1134 迁 ExperimentalLabSection）", file: "desktop/frontend/src/components/ExperimentalLabSection.tsx", patterns: ["LabWallOnContext.Provider value={labWallOnById}", "features.find((f) => f.id === pick)", "Boolean(s.experimentalRestartUpdate)"] },
  { feature: "任务563 验收测试（三要素/弹窗/角标两态/新增项不进墙/表B逐字）", file: "desktop/frontend/src/__tests__/task563-lab-picks-wall.test.ts", patterns: ["byte-equal to xlsx 表B cols 6/7", "recommended + off ⇒ badge shows", "simulated new tier item is absent from LAB_WALL_PICKS"] },
  // ── 任务578 按钮样式一档（变体类补定义，纯 CSS，既有 token）──
  { feature: "任务578 btn--secondary 变体（20 处引用，次要按钮配色）", file: "desktop/frontend/src/styles.css", patterns: [".btn--secondary {", ".btn--secondary:hover {", ".btn--secondary:disabled:hover {"] },
  { feature: "任务578 btn--sm / btn--icon 变体（与 btn--small 独立，不互为别名）", file: "desktop/frontend/src/styles.css", patterns: [".btn--sm {", ".btn--icon {"] },
  { feature: "任务578 窗口控制 min/max 变体 hover（--close 红色 hover 已随上游在位）", file: "desktop/frontend/src/styles.css", patterns: [".windows-window-control--minimize:hover,", ".windows-window-control--maximize:hover,"] },
  { feature: "任务578 防复发 check-class-contract.mjs（四断言：类名差集/Tailwind 专项/硬编码色/豁免）", file: "desktop/frontend/scripts/check-class-contract.mjs", patterns: ["BASELINE_WHITELIST", "TAILWIND_EXEMPT_FILES", "HARDCOLOR_WHITELIST", "--self-test", "--emit-baseline"] },
  { feature: "任务578 防复发接线（进 check-all-parallel 并行组）", file: "desktop/frontend/scripts/check-all-parallel.mjs", patterns: ["check:class-contract"] },
  // ── 任务553 后台任务完成 → 唤起空闲父会话续轮（机制级：默认关 + 预算 + 让位）──
  { feature: "任务553 jobs 完成观察者与非清空 peek（观察者 m.mu 外触发；stalled 警告不算完成）", file: "internal/jobs/jobs.go", patterns: ["func (m *Manager) AddCompletionObserver", "func (m *Manager) HasCompletedNotesForSession", "item.jobID == \"\""] },
  { feature: "任务553 唤醒控制器（coalesce 合并窗/滚动窗口预算/会话级节流/同 job 去重/让位双检/三路径日志）", file: "internal/control/job_wake.go", patterns: ["scheduleWakeTurnLocked", "budget_exhausted", "noticeWakeYield(\"turn_running\")", "hasPendingUserWork", "runSyntheticTurnWithRawDisplay"] },
  { feature: "任务553 生命周期接线（New 注册观察者/close 反注册/finish 钩子重踢）", file: "internal/control/controller.go", patterns: ["initBackgroundJobWake", "shutdownBackgroundJobWake", "wakeKickAfterTurnFinished"] },
  { feature: "任务553 / tl2625 默认唤醒配置四键（铁律 2；预算不可经配置拆除）", file: "internal/config/config.go", patterns: ["wake_idle_session", "wake_max_turns_per_window", "BackgroundJobWakeIdleSession", "BackgroundJobWakeMaxTurnsPerWindow"] },
  { feature: "任务553 / tl2625 全量渲染默认唤醒，差量保留显式关闭", file: "internal/config/render.go", patterns: ["wake_idle_session = %t", "bg.WakeIdleSession != nil && !*bg.WakeIdleSession", "lines = append(lines, \"wake_idle_session = false\\n\")"] },
  { feature: "任务553 验收测试（端到端见摘要/预算降级/节流/让位重踢/合并一轮/默认关等价/跨会话隔离）", file: "internal/control/job_wake_test.go", patterns: ["TestBackgroundWakeEndToEndModelSeesSummary", "TestBackgroundWakeBudgetExhaustsToNoticeOnly", "TestBackgroundWakeYieldsToRunningTurnThenKicksAfterFinish", "TestBackgroundWakeMergesCompletionsIntoOneTurn", "TestBackgroundWakeDisabledKeepsLegacyBehavior"] },
  { feature: "任务553 让位提示（yield notice 单发/新批次复位）与唤醒轮转录标识（导出 marker+判定）", file: "internal/control/job_wake.go", patterns: ["NoticeCodeBackgroundJobWakeYielded", "noticeWakeYield", "BackgroundWakeTurnMarker", "func IsBackgroundJobWakeTurnContent"] },
  { feature: "任务553 desktop 转录投影——唤醒轮标注为自动续轮（不引用模型面 prompt），非 wake 指引走原路径", file: "desktop/internal/desktop/history/history_notice_rows.go", patterns: ["IsBackgroundJobWakeTurnContent", "BackgroundWakeTurnMarker"], anchorNote: "tl2071 行转换器族出包（hostGuidanceRows→HostGuidanceRows 迁 dhist；patterns 不变）" },
  { feature: "任务553 让位提示与投影标注的验收测试", file: "internal/control/job_wake_test.go", patterns: ["TestBackgroundWakeYieldNoticeOncePerCompletionBatch"] },
  { feature: "任务553 desktop 投影验收测试（标注行不泄漏 prompt；非 wake 回归）", file: "desktop/history_host_guidance_wake_test.go", patterns: ["TestHistoryHostGuidanceLabelsBackgroundWakeTurn"] },
  // ── 任务540 GC 派生子会话（serve 域实验开关，默认关）──
  { feature: "任务540 config 开关（[serve] 段铁律 2 默认关；lab 门禁豁免登记）", file: "internal/config/config.go", patterns: ["ExperimentalGCChildSession bool `toml:\"experimental_gc_child_session\"`"] },
  { feature: "任务540 render 注释示例形式（显式开才发射活键）", file: "internal/config/render.go", patterns: ["experimental_gc_child_session = true", "# experimental_gc_child_session = false", "\"experimental_gc_child_session\":"] },
  { feature: "任务540 control 文件分支（tl1280 起 in-log 分叉随写路径慢车道退役：每次 Branch 即产文件，forceFile 退化为恒真入参，锚换 BranchToFile 强制文件分叉调用形态）", file: "internal/control/branch_ops.go", patterns: ["func (c *Controller) BranchToFile", "func (c *Controller) branchTip", "return c.branchTip(name, true)"] },
  { feature: "任务540 serve 端点（bindMu+切换围栏+mirrored 拒绝+单一租约 rebind+SessionChanged 广播）", file: "internal/serve/spawn_child_session.go", patterns: ["func (s *Server) spawnChildSession", "s.ctl().BranchToFile", "s.rebindSessionLease", "rejectMirroredForegroundLocked"] },
  { feature: "任务540 fail-closed 挂载与能力宣告（关=不挂路由+不宣告，与 540 前 mux 应答逐字一致）", file: "internal/serve/serve.go", patterns: ["if s.gcChildSession"] },
  { feature: "任务540 capabilities 条件追加 child-session", file: "internal/serve/capabilities.go", patterns: ["s.gcChildSession", "\"child-session\""] },
  { feature: "任务540 验收测试（关闭态零行为/开态派生+租约跟随+源可回切）", file: "internal/serve/spawn_child_session_test.go", patterns: ["TestSpawnChildSessionDisabledIsZeroBehavior", "TestSpawnChildSessionDerivesResumableChild"] },
  // ── 任务509 归档前置门（软开关默认关）：delete_session 在目标收件箱还有
  // queued≠已读 条目时拒绝归档——tl 509 验收② 的「无未消费消息前置检查」
  // 落进进程内归档路径（workspace plan 脚本之外的第二道）。逐机制锚定，
  // merge 丢任一半边即报警；开关关闭 = 行为逐字节回退。
  { feature: "任务509 delete_session 未消费消息门（Peek 探针 fail-closed + confirm 拒绝 + dry-run/留痕上报）", file: "internal/agent/delete_session_tool.go", patterns: ["unconsumedMailCount", "unconsumed inbox message", "fails closed", "mailGate"] },
  { feature: "任务509 门配置字段（软开关默认关）+ boot 装配", file: "internal/config/config.go", patterns: ["SessionCollabDeleteUnreadGate bool `toml:\"session_collab_delete_unread_gate\"`"] },
  { feature: "任务509 render 无条件渲染行（防手改键被重写静默丢弃）", file: "internal/config/render.go", patterns: ["session_collab_delete_unread_gate = %v"] },
  { feature: "任务509 boot 接线（boot 快照，翻转重启生效）", file: "internal/boot/boot.go", patterns: ["DeleteUnreadGate: cfg.Agent.SessionCollabDeleteUnreadGate"] },
  { feature: "任务509 验收测试（门关放行不回退/未读拒 confirm/dry-run 上报/Ack 消费放行/无信箱放行/核验失败拒）", file: "internal/agent/session_collab_delete_unread_gate_test.go", patterns: ["TestDeleteSessionGateOffKeepsLegacyBehavior", "TestDeleteSessionGateRefusesUnconsumedConfirm", "TestDeleteSessionGateDryRunReportsUnconsumed", "TestDeleteSessionGatePassesWhenConsumed", "TestDeleteSessionGateFailsClosedOnUnreadableInbox"] },
  { feature: "任务509 config 往返测试（默认关 + 无条件渲染 + 显式 TOML）", file: "internal/config/session_collab_delete_unread_gate_test.go", patterns: ["TestSessionCollabDeleteUnreadGateDefaultsOff", "TestRenderSessionCollabDeleteUnreadGate"] },
  // ── 任务604 图墙详情弹窗「设置位置」提示（562 注册表旁映射 + 无路径不渲染）──
  { feature: "任务604 设置位置映射（挂 562 注册表：组+卡 DictKey 标签键，与 rail 同源）", file: "desktop/frontend/src/lib/experimentTiers.ts", patterns: ["LAB_SETTINGS_LOCATION", "Partial<Record<LabWallPickId, readonly [DictKey, DictKey]>>"] },
  { feature: "任务604 弹窗设置位置行（可选 prop，无路径整行不渲染）", file: "desktop/frontend/src/components/LabPickDetailDialog.tsx", patterns: ["settingsPath?: readonly string[] | null", "lab-pick-dialog__path", "{settingsPath && settingsPath.length > 0 ? ("] },
  { feature: "任务604 图墙接线（设置 → 实验室 → 组 → 卡 四段路径，段落全复用既有键）", file: "desktop/frontend/src/components/LabPicksWall.tsx", patterns: ["function settingsPathFor", "t(\"settings.tab.experimental\")", "settingsPath={settingsPathFor(t, openPick)}"] },
  { feature: "任务604 设置位置行 CSS（merge 丢块高发区）", file: "desktop/frontend/src/styles.css", patterns: [".lab-pick-dialog__path {", ".lab-pick-dialog__path-label {", ".lab-pick-dialog__path-arrow {"] },
  { feature: "任务604 验收测试（抽 3 项路径逐字 + rail 真源逐项锚定 + 三语 + 无路径不显示；sessionWall 卡名随布局演进为「会话与任务面板」，路径逐字锚同步）", file: "desktop/frontend/src/__tests__/task604-lab-picks-settings-path.test.ts", patterns: ["设置 → 实验室 → 界面 → 会话与任务面板", "every location names an existing layout entry (rail truth; 任务722 布局数据为准)", "simulated pure-display pick has no location entry"] },
  // ── 任务426 工具安全元数据单一真源 + 权限判定单点收敛 ──
  { feature: "426 安全元数据单一事实源（builtinSafety 登记表 + SafetyOf/SafetyOfName 唯一读取点，自研定论见头注释）", file: "internal/tool/safety.go", patterns: ["var builtinSafety = map[string]SafetySpec{", "func SafetyOfName(name string) SafetySpec", "func SafetyOf(t Tool) SafetySpec"] },
  { feature: "426 契约守卫（清单缺登记即红 + 与收敛前三份散落清单逐字面等价）", file: "internal/tool/safety_contract_test.go", patterns: ["TestBuiltinSafetyMetadataContract", "TestSafetyMetadataEquivalenceWithLegacyLists", "TestSafetyOfFallbackDerivation"] },
  { feature: "426 权限面改接（IsFileMutationTool 读元数据，不再自持名单）", file: "internal/permission/permission.go", patterns: ["tool.SafetyOfName(toolName).FileMutation"] },
  { feature: "426 并发分组改接（barrier 五名名单元数据化，分类器优先序保留）", file: "internal/agent/execute_batch.go", patterns: ["spec.ReadOnly && spec.ConcurrentSafe"] },
  { feature: "426 模式姿态单点（approvalModeFallback 三处 switch 收敛 + 兜底重放单实现）", file: "internal/control/approval.go", patterns: ["func approvalModeFallback(mode string) (permission.Decision, bool)", "func (a *approvalManager) policyAllowsUnderWriterFallbackLocked"] },
  { feature: "426 矩阵逐态测试（headless 16 格 + 交互旁路 + fresh/autopilot/sentinel 底线）", file: "internal/control/approval_mode_matrix_test.go", patterns: ["TestMatrixHeadlessGate", "TestMatrixInteractiveBypassShortcut", "TestMatrixSentinelFenceSurvivesEveryMode"] },
  { feature: "426 三处消费者同步断言（并发分组/权限规则面/UI 事件字段与同一 spec 相等）", file: "internal/agent/safety_consumers_sync_test.go", patterns: ["TestSafetyConsumersStayInSyncWithMetadata", "TestClassifierToolsKeepPriorityOverStaticMetadata"] },
  { feature: "426 sentinel 镜像同步守护（生产依赖面不变，测试侧对表）", file: "internal/sentinel/forbidden_sync_test.go", patterns: ["TestFileMutationMirrorMatchesSafetyMetadata"] },
  { feature: "426 UI 透出（eventwire 风险字段镜像）", file: "internal/eventwire/tool.go", patterns: ["json:\"riskLevel,omitempty\"", "json:\"destructive,omitempty\""] },
  // ── 任务408 异步决策点回访（待批卡片；默认关，机制级登记）──
  { feature: "408 持久卡片队列（三态闭环 + TTL 超时 + 容量封顶 + 损坏自愈）", file: "internal/pendingcards/pendingcards.go", patterns: ["StateResolved", "StateTimeout", "StateWithdrawn", "func (q *Queue) SweepExpired", "DefaultMaxCards"] },
  { feature: "408 决策点接线（ask/审批/写目录三路入队 + 三路超时结算 + 批完结算）", file: "internal/control/pending_cards.go", patterns: ["func (c *Controller) notePendingCard", "func (c *Controller) expirePendingCard", "func (c *Controller) WithdrawPendingCardChecked", "func (c *Controller) PendingDecisionCards"] },
  { feature: "408 默认关等价与三态回归测试", file: "internal/control/pending_cards_test.go", patterns: ["TestPendingCardsOffKeepsLegacyBehavior", "TestPendingCardWithdrawAsk", "TestPendingCardTimeoutClosesCard", "TestPendingCardsSurviveRestartAndSweepExpired"] },
  { feature: "408 配置开关与 TTL（无条件渲染行 + 隔离 home 开关测试）", file: "internal/config/config.go", patterns: ["experimental_pending_cards", "pending_card_ttl_minutes"] },
  { feature: "408 运行态计数面（badge 数据源，开关关恒 0）", file: "internal/event/runtime_state.go", patterns: ["PendingCards int `json:\"pendingCards,omitempty\"`"] },
  // ── 任务663 一键分析产品化：卡顿支持/进度可见/重启按钮/真崩溃入口 + ⑤命名 ⑥一等公民 ──
  // 锚点锁整条分析家族：Go 侧 hang 门（doctor 判定触发器）与 pending-crash
  // 启动快照（真崩溃唯一入口）、进度状态机、会话命名；前端三个入口共用的
  // 门控/进度/重启面。丢任何一环 = 对应场景退回「点击无响应/静默上报」。
  { feature: "663 Go hang 门控+同管道（①⑥）", file: "desktop/crash_analysis_hang.go", patterns: ["func responsivenessVerdictIsHang", "func (a *App) StartHangAnalysis", "func buildHangAnalysisInstruction", "ResponsivenessSilenceAfter"] },
  { feature: "663 Go 进度跟踪+会话命名（②⑤）", file: "desktop/crash_analysis.go", patterns: ["func observeCrashAnalysisRun", "func (a *App) CrashAnalysisProgress", "func crashAnalysisSessionTitle", "crash-analysis: started"] },
  { feature: "663 Go pending-crash 启动快照（④）", file: "desktop/crash_pending.go", patterns: ["func (a *App) snapshotPendingCrashForAnalysis", "func (a *App) PendingCrashSnapshot", "func pendingReportToAnalysisPayload"] },
  { feature: "663 启动接线（快照先于 flush）", file: "desktop/app_lifecycle.go", patterns: ["a.snapshotPendingCrashForAnalysis()"] },
  { feature: "663 前端进度面+重启按钮（②③）", file: "desktop/frontend/src/lib/crash.ts", patterns: ["function paintAnalysisProgress", "export function restartButton", "export function analyzeEntryButton"] },
  { feature: "663 前端 hang 入口（⑥）", file: "desktop/frontend/src/lib/hangPrompt.ts", patterns: ["export function shouldSurfaceHangPrompt", "export function installHangAnalysisWatch"] },
  { feature: "663 前端 pending-crash 入口（④）", file: "desktop/frontend/src/lib/pendingCrashEntry.ts", patterns: ["export function installPendingCrashAnalysisEntry", "export function shouldSurfacePendingCrash"] },
  { feature: "663 验收测试（hang 门/状态机/快照/进度/重启）", file: "desktop/crash_analysis_hang_test.go", patterns: ["TestResponsivenessVerdictIsHang", "TestObserveCrashAnalysisRunStateMachine", "TestStartHangAnalysisRefusesWithoutSourceExplicitly"] },
  { feature: "任务805 v4→v3 迁移器内核（双模式计划器）", file: "internal/session/v4import_plan.go", patterns: ["func PlanV4Import", "V4ImportModeIncremental", "func diffLegacyAgainstV4", "func bridgeSessionIDForPath"] },
  { feature: "任务805 v4→v3 迁移器执行器（安全五件套）", file: "internal/session/v4import_migrate.go", patterns: ["func RunV4Import", "func backupV4ImportTargets", "func newV4ImportJournal", "func verifyV4ImportTarget", "SourceTreeFingerprint(ctx, plan.V4Root)"] },
  { feature: "任务805 桌面迁移绑定壳（v4 回填 + 773 v5 导入面板对接；包143 manage 簇二刷 M1 实现迁包，导出方法与串行化锁留根）", file: "desktop/session_storage_migration_shells.go", patterns: ["func (a *App) PlanSessionV4Backfill", "func (a *App) RunSessionV4Backfill", "func (a *App) PlanSessionV5Import", "func (a *App) RunSessionV5Import", "session.RunSessionV5Import(a.ctx)"] },
  { feature: "任务805 桌面迁移实现体（包143 manage 簇二刷 M1 迁 internal/desktop/session；内核包经 sessionmigration 别名调用）", file: "desktop/internal/desktop/session/session_storage_migration_app.go", patterns: ["sessionmigration.PlanV5Import", "sessionmigration.RunV4Import", "func V4BackfillV3Dirs"] },
  { feature: "任务805 迁移 UI（两段确认+进度+反馈）", file: "desktop/frontend/src/components/SessionMigrationSection.tsx", patterns: ["app.PlanSessionV4Backfill", "app.RunSessionV4Backfill", "sessionStorageMigrationProgress", "settings.migration.backupDone"] },
  { feature: "任务805 推荐档=v3（徽章+文案+档位锁；tl1337 会话存储卡迁 ExperimentalLabSection，v3 档推荐徽章随锚换代）", file: "desktop/frontend/src/components/ExperimentalLabSection.tsx", patterns: ["<TierBadge tier=\"recommended\" translator={t} />", "disabled={busy || migrationRunning}"] },

  // ── 任务1102 产品文档静态站（GitHub Pages）接入 ─────────────────────
  // 前端接线点：docsSite.ts 持有跳转常量与 openProductDocs；命令面板「产品文档」
  // 项（cmd-product-docs）与 F1 快捷键（help.docs.open）都经它打开系统浏览器。
  // 静态站本体（docs-site/）另有 docs-site-pages.yml 发布链路，合并上游时若被
  // 静默删掉这两个文件，产品文档入口会变死链。
  { feature: "任务1102 前端接线点（URL 常量 + openProductDocs）", file: "desktop/frontend/src/lib/docsSite.ts", patterns: ["export const DOCS_SITE_BASE_URL", "export function openProductDocs", "openExternal(DOCS_SITE_BASE_URL)"] },
  { feature: "任务1102 命令面板「产品文档」项 + F1 快捷键接线", file: "desktop/frontend/src/App.tsx", patterns: ["cmd-product-docs", "openProductDocs()", "help.docs.open"] },
  { feature: "任务1102 F1 快捷键定义（help.docs.open）", file: "desktop/frontend/src/lib/keyboardShortcuts.ts", patterns: ['action: "help.docs.open"', 'allPlatforms({ key: "F1" })'] },
  { feature: "任务1102 静态站发布链路（GitHub Pages workflow）", file: ".github/workflows/docs-site-pages.yml", patterns: ["docs-site/", "actions/deploy-pages"] },

  // ── tl1485e（2026-11-10）：左栏「1 个月」显示链断环——注册表壳行必须携带
  // catalog 活动值。FE 五处 lastActivityAt||createdAt 回落（topicActivityAt/
  // projectTreeTopicMetaLine/hoverCard/topicActivityTime + ProjectTree.tsx:1905
  // 行内联），壳行只带 createdAt 时按创建年龄显示（tl1485 现场形态）。merge
  // 顶掉任一壳行的赋值即复发。
  { feature: "tl1485e 壳行活动值一体取（GetTopic 单查询回 path+activity，包144 tl2077 迁包）", file: "desktop/internal/desktop/session/session_catalog_metadata_topics.go", patterns: ["func CatalogSessionShellForTopic", "LastActivityAt: shellActivity"] },
  { feature: "tl1485e 置顶壳行同源修复（包144 tl2077 迁包，元数据投影侧）", file: "desktop/internal/desktop/session/session_catalog_metadata_topics.go", patterns: ["shellPath, shellActivity := CatalogSessionShellForTopic", "LastActivityAt: shellActivity"] },
  { feature: "tl1485e 置顶壳行同源修复（包144 tl2077 迁包，置顶壳侧一拆二）", file: "desktop/internal/desktop/session/session_catalog_tree_snapshot.go", patterns: ["shellPath, shellActivity := CatalogSessionShellForTopic", "LastActivityAt: shellActivity"] },

  // ── tl1819 P8 短期锚：release notes embed 链（防 rename 静默破坏）────
  // 消费链：release-notes/embed.go `//go:embed releases.json` → package
  // releasenotes → internal/productdocs/docs.go import + 运行时
  // fs.ReadFile(releaseNotesFS, "releases.json")。三处必须同钉：embed.go 或
  // 目录改名后 //go:embed 的通配形态/新文件名会让构建照过、changelog 要到
  // 运行时才炸（docs.go 的文件名字面量与 embed 指令一旦失配即静默断供）。
  { feature: "tl1819 release notes embed 指令（文件名精确钉）", file: "release-notes/embed.go", patterns: ["//go:embed releases.json", "var Content embed.FS"] },
  { feature: "tl1819 release notes 数据源存在性（embed 本体）", file: "release-notes/releases.json", patterns: ["\"schemaVersion\":"] },
  { feature: "tl1819 release notes 消费链（import + 运行时读取字面量）", file: "internal/productdocs/docs.go", patterns: ["releasenotes \"reasonix/release-notes\"", "releasenotes.Content", "fs.ReadFile(releaseNotesFS, \"releases.json\")"] },

  // ── tl1841 变更同步 A：会话换位登记链收口（清单×白名单×投影通知）────
  // 三张登记表/通知点缺一即复发「转正换位无归档销毁」（tl1748 承诺在换位链
  // 失效）与「cancel 重启投影 drop」。差集属性本体由包级守卫测试
  // TestSessionBackupAllowlistGateCoversStaticInventory 钉（新增数据侧车两处
  // 清单同 commit 登记）；此处锚段防上游 merge 静默丢行。
  { feature: "tl1841 preserve 入会话工件清单（G1/G6：删除/换位/迁移三链随行）", file: "internal/store/session.go", patterns: ["SessionConflictPreserveLog(sessionPath)"] },
  { feature: "tl1841 归档白名单补登三侧车（G2：转正先归档后换位）", file: "internal/agent/session_selfheal.go", patterns: ["strings.TrimPrefix(store.SessionConflictPreserveLogSuffix, \".\")", "strings.TrimPrefix(store.SessionSpliceLedgerSuffix, \".\")", "strings.TrimPrefix(store.SessionRewriteAttributionLogSuffix, \".\")"] },
  { feature: "tl1841 差集门禁守卫（清单×白名单新增即红）", file: "internal/agent/session_backup_allowlist_gate_tl1841_test.go", patterns: ["TestSessionBackupAllowlistGateCoversStaticInventory", "TestSessionBackupAllowlistGateRedOnInjectedSidecar"] },
  { feature: "tl1841 cancel 截断通知投影层（G3 对齐 rewind）", file: "internal/control/controller.go", patterns: ["c.executor.InvalidateProjectionIfStale()"] },

  // ── tl1837 压缩/折叠关键读数持久化（compactmetrics sidecar 三链登记+写点）──
  // desktop.log 轮转即丢的读数（buckets 分项/fold 计划 vs 实际/压缩比）落
  // <stem>.compactmetrics.jsonl。三链同 commit：store 清单一行生效删除/换位/
  // 迁移，备份白名单管转正先归档，sidecarsweep 形态表管孤儿扫描；写点锚
  // 防 merged/diff 时静默丢行。差集属性本体由包级守卫测试与
  // TestShapeTableCoversStoreConstructors 钉。
  { feature: "tl1837 compactmetrics 入会话工件清单（删除/换位/迁移三链随行）", file: "internal/store/session.go", patterns: ["SessionCompactMetricsLog(sessionPath)", "SessionCompactMetricsLogSuffix"] },
  { feature: "tl1837 归档白名单补登 compactmetrics（转正先归档后换位）", file: "internal/agent/session_selfheal.go", patterns: ["strings.TrimPrefix(store.SessionCompactMetricsLogSuffix, \".\")"] },
  { feature: "tl1837 sidecarsweep 形态表接 compactmetrics（孤儿扫描面）", file: "internal/sidecarsweep/classify.go", patterns: ["compact-metrics-log"] },
  { feature: "tl1837 指标写点（fold done+buckets 落侧车；计划/拒绝/失败同族）", file: "internal/agent/compact_install.go", patterns: ["foldDoneMetricsRecord(in.trigger, tele, in.sourceTokens,", "recordCompactMetrics"] },

  // ── tl1925 资源单位与模型显示选项 A+C 收口（四族唯一真相源 + 静态防回退门禁）──
  { feature: "tl1925 字节单位唯一真相源与固定刻度辅助", file: "desktop/frontend/src/lib/format.ts", patterns: ["export function formatBytes(", "export function pickBytesUnit(", "export function formatBytesInUnit("] },
  { feature: "tl1925 进程表 WS/RSS 平台口径与合计行", file: "desktop/frontend/src/components/ResourcePanel.tsx", patterns: ["resourcePanel.col.memoryWs", "resourcePanel.col.memoryRss", "res-row-total"] },
  { feature: "tl1925 上下文/64KB 同量纲刻度/缓存1位80-60 单源", file: "desktop/frontend/src/lib/contextPanelUtils.ts", patterns: ["export function resolveContextDisplayMetrics(", "export function cacheHitPercentTone(", "if (pct >= 60) return \"notice\""] },
  { feature: "tl1925 模型名三档 API（多斜杠保护+触发钮消歧）", file: "desktop/frontend/src/lib/modelRefLabel.ts", patterns: ["export function parseModelRef(", "export function formatModelRefFull(", "export function formatModelNameOnly(", "export function formatModelCompactTrigger("] },
  { feature: "tl1925 设置页默认模型 effort 走 EffortMenuDomain（tl2087 域迁 effort.DefaultModelDomain）", file: "desktop/internal/desktop/effort/domain.go", patterns: ["func DefaultModelDomain(", "config.EffortMenuDomain(entry)"] },
  { feature: "tl1925 选项 C 显示一致性防回退门禁接线", file: "desktop/frontend/scripts/check-all-parallel.mjs", patterns: ["check:display-consistency", "scripts/check-display-consistency.mjs"] },

  // ── tl1937 监控页规划——HeapInuseMB 指标呈现（双曲线 + 资源面板堆在用）──
  { feature: "tl1937 监控页 WS+Go HeapInuse 双曲线与断流降级", file: "desktop/frontend/src/components/PerfMemorySection.tsx", patterns: ["export function buildPerfMemoryChartModel(", "data-series=\"heapInuse\"", "data-testid=\"perf-chart-error\""] },
  { feature: "tl1937 资源面板 Go 运行时堆在用（HeapInuse）与占比呈现", file: "desktop/frontend/src/components/ResourcePanel.tsx", patterns: ["resourcePanel.runtime.heapInuse", "res-runtime-heap-inuse", "formatRatioPercent"] },
  { feature: "tl1937 Go ResourceRuntimeMemory 补齐 HeapInuseBytes 透出", file: "desktop/resource_snapshot.go", patterns: ["HeapInuseBytes uint64", "HeapInuseBytes: mem.HeapInuse"] },

  // ── tl2059 events 老化治理（aging lane 防增量 + 存量名单工具）──
  { feature: "tl2059 aging lane 两级开关（tl2279 转正：两键退役 tombstone 承接 tl2041 先例+lane 随 tick 恒跑自动归档）", file: "internal/config/config_key_warn.go", patterns: ["deprecatedConfigKeys", "experimental_events_aging_archive"] },
  { feature: "tl2059 aging lane 判据与 pass（免 fold 收益门直取 L2；主 sweep 让位）", file: "desktop/events_idle_sweep.go", patterns: ["func eventsAgingDecision(", "func runEventsAgingLanePass(", "eventsAgingIdleDays"] },
  { feature: "tl2059 子目录盲区修复收集器（有界递归）", file: "desktop/events_idle_sweep.go", patterns: ["func eventsAgingCollectDir(", "eventsAgingMaxWalkDepth"] },
  { feature: "tl2059 归档原语 WithReason（归档头自描述溯源）", file: "internal/agent/session_events_zst.go", patterns: ["func CompressSessionEventLogZstWithReason("] },
  { feature: "tl2059 存量名单工具（只读，零执行旗）", file: "cmd/eventsagingscan/main.go", patterns: ["func classifySlug(", "func candidacyReason("] },

  // ── tl2192 route 建议面退役工具防幽灵（双真相源收口：对账点+渲染校验+静态门禁）──
  // 建议面引用的工具必须与注册表对账：BuildCatalog 对账点清退役连接工具的
  // 建议字段，渲染端 KnownTools 二道校验，scripts/check-route-suggestion-tools.mjs
  // 静态拦「建议面引用退役名单」（名单 SSOT=internal/tool/retired.go）。
  // 三锚任一被上游 merge 静默丢弃即幽灵引导复发（connect_tool_source 判例）。
  { feature: "tl2192 BuildCatalog 生成时连接建议对账点（唯一对账）", file: "internal/capability/catalog.go", patterns: ["func reconcileConnectGuidance(", "reconcileConnectGuidance(out, toolNamesOf(opts.Tools))"] },
  { feature: "tl2192 渲染端建议子句存在性校验（KnownTools 二道门）", file: "internal/capability/capability.go", patterns: ["func (d RouteDecision) suggestionToolAllowed(", "proxyGuidanceAllowed := d.suggestionToolAllowed(", "connectGuidance := e.ConnectTool != \"\" && d.suggestionToolAllowed(e.ConnectTool)"] },
  { feature: "tl2192 退役名单 SSOT 建档（mjs 门禁数据源）", file: "internal/tool/retired.go", patterns: ["var RetiredTools = map[string]string{", "\"connect_tool_source\""] },
  { feature: "tl2192 建议面退役工具静态门禁脚本", file: "scripts/check-route-suggestion-tools.mjs", patterns: ["parseRetiredTools", "SUGGESTION_SURFACE_FILES", "RETIRED tool suggested"] },

  // ── tl2210 静态左移四门（tl2202 A 级 P1-P4；写时/合并时点拦截，出包链不加轮次）──
  // P1 taint barrier：登记制 SSOT（远端污点入口逐函数校验 DotDot barrier，
  // tl2169「guard 挂派生 key」反例精确红）；P2 make 尺寸算术棘轮（红档基线
  // 豁免+绿档 cap-hint 只计数）；P3 CodeQL open 告警登记对账（#370 认知漂移
  // 判例制度化，fail-closed）；P4 测试面单协议黑名单禁令（否定形态空基线）。
  // 四门任一被上游 merge 静默丢弃=左移面坍塌回「Release 重扫才知道」。
  { feature: "tl2210 P1 污点入口 SSOT 建档（mjs 门禁数据源，登记纪律在头注）", file: "internal/security/taintentry.go", patterns: ["var TaintEntryFuncs = map[string]string{", "internal/agent/session_replay_cache.go:replaySessionEventLogForRead", "internal/tasklist/db.go:Open"] },
  { feature: "tl2210 P1 path-injection barrier 覆盖门禁脚本", file: "scripts/check-taint-path-barriers.mjs", patterns: ["parseTaintEntryFuncs", "const GUARD_RE = /strings\\.Contains", "UNGUARDED SINK"] },
  { feature: "tl2210 P2 make 尺寸算术棘轮基线（46 条存量 reason 全登记+双实现对账台账）", file: "scripts/make-size-baseline.json", patterns: ["\"reconciliation\"", "\"paren_balanced_implementation\": 46"] },
  { feature: "tl2210 P2 make 尺寸算术棘轮脚本（红档基线豁免/绿档 cap-hint 只计数/fail-closed）", file: "scripts/check-make-size-arithmetic.mjs", patterns: ["classifyMakeArgs", "UNREGISTERED exact-size arithmetic", "RECOVERED"] },
  { feature: "tl2210 P3 CodeQL open 告警登记表（#370 创门判例；条目随 open 告警增减，钉 policy 形状不钉空表）", file: "scripts/codeql-open-alerts.json", patterns: ["founding_precedent", "\"max_exemption_days\": 90"] },
  { feature: "tl2210 P3 open 告警对账脚本（未登记红/过期红/fail-closed/shrink）", file: "scripts/check-codeql-open-alerts.mjs", patterns: ["UNREGISTERED OPEN", "EXPIRED", "fail-closed"] },
  { feature: "tl2210 P4 测试面单协议黑名单禁令脚本（否定形态空基线，生产面不扫）", file: "desktop/frontend/scripts/check-test-url-scheme.mjs", patterns: ["NEGATED_STARTS_WITH_RE", "BLACKLIST-NEGATION SHAPE", "SELF_TEST_EXEMPT"] },

  // tl2261（2026-12-17）turncontrol 死包退役钉：全仓零导入方，头注自述前置=上游
  // #9692 对齐——宪法 II 独立演进后永假。防回流：包内任一文件重现即红。
  { feature: "tl2261 turncontrol 死包已删（防回流钉：包不存在）", fileMustBeAbsent: "internal/turncontrol/server.go" },

  // tl2386（2026-12-20）历史索引超限治理：假空结果与反复全量重建两防线。
  // ①覆盖判据单源——桌面 binds_history.go 与 agent history 工具 tool.go 共用
  //   CoverageIncomplete，refreshStatus 在 wipe 空窗抬 Pending；任一端改回手写
  //   公式或判据丢失=假空回归（清空后报「完整空结果」）。
  // ②防循环——wipe 前体积持久标记（history_state V2 列），重建后未收敛则
  //   降级逐出不再清空；Open 启动检查同守。机制被删=wipe→重建→wipe 循环回归。
  { feature: "tl2386 覆盖完整性判据单源（桌面/工具共用，空窗抬 Pending）·判据本体", file: "internal/historycatalog/coverage.go", patterns: ["func CoverageIncomplete(status Status) bool"] },
  { feature: "tl2386 覆盖完整性判据单源（桌面/工具共用，空窗抬 Pending）·空窗抬升状态", file: "internal/historycatalog/catalog.go", patterns: ["wipePending atomic.Bool"] },
  { feature: "tl2386 索引超限防循环（wipe 无效降级逐出 + 持久标记）", file: "internal/historycatalog/govern.go", patterns: ["oversizeWipeExhausted", "wipeConvergenceFloorPercent", "setOversizeWipeMark"] },

];

// Run the checklist against `root` (defaults to the full CHECKS manifest).
// Returns { failed, results, total }; the CLI entry below renders it exactly
// as the pre-refactor script did. Exported for the smoke test (tl1626 档D).
export function runIntegrityChecks(root, checks = CHECKS) {
  const results = [];
  let failed = 0;
  for (const check of checks) {
    // tl2261 负向锚：fileMustBeAbsent —— 退役文件/包重现即红（防回流钉）。
    if (check.fileMustBeAbsent) {
      if (existsSync(join(root, check.fileMustBeAbsent))) {
        failed += 1;
        results.push(`REGRESSED     ${check.fileMustBeAbsent} present (retired anchor: ${check.feature})`);
      } else {
        results.push(`OK            ${check.feature}`);
      }
      continue;
    }
    const path = join(root, check.file);
    if (!existsSync(path)) {
      failed += 1;
      results.push(`MISSING FILE  ${check.file}  (${check.feature})`);
      continue;
    }
    // Normalise CRLF so multi-line patterns match on Windows checkouts too.
    const content = readFileSync(path, "utf8").replace(/\r\n/g, "\n");
    const missing = check.patterns.filter((p) => !content.includes(p));
    if (missing.length > 0) {
      failed += 1;
      results.push(`MISSING       ${check.file}  (${check.feature})\n  patterns: ${missing.map((p) => JSON.stringify(p)).join(", ")}`);
    } else {
      results.push(`OK            ${check.feature}`);
    }
  }
  return { failed, results, total: checks.length };
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const { failed, results, total } = runIntegrityChecks(ROOT);
  for (const line of results) process.stdout.write(line + "\n");
  process.stdout.write(`\n${total - failed}/${total} checks passed.\n`);
  if (failed > 0) {
    process.stdout.write(
      "\nFork-only features are missing from the working tree — likely dropped by an\n"
      + "upstream auto-merge (no conflict markers, no build errors). Recover from the\n"
      + "feature's origin commit (git log --all --oneline -- <file>) and re-run.\n",
    );
    process.exit(1);
  }
}

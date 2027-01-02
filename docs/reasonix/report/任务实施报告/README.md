# 任务实施报告

按原序号归档各 TL 件的实施证据（改前后文件映射、行数、命中与失败明细、代表性反例、严格 repolint、基线差异与未测项）。

---

## tl2667 · RX 超长测试拆分与精简 · 控制器、启动与命令行 4 个文件

- **日期**：2027-01-02　**基点**：`origin/main-v2-stable` @ `aa58db8fd8`（开工基点 `f8e95f696a`，pr173 滚合后 rebase 至最新）　**分支**：`Linearl/eelpout`　**PR**：#181
- **范围**：仅改测试及其必要登记（`tools/repolint/baseline.json`）。产品代码零改动；不删用例、不弱化断言、不缩短等待、不压缩排版凑行数。
- **测试文件类型诊断**：4 个源文件均为纯 Go（`_test.go`）→ 仅跑相关包编译与测试；TypeScript 不适用。
- **拆分纪律**：control 先 input 后 controller（避免同包抢改）；先按场景完整搬移（纯搬移，函数体逐字节不动），表中列明的精简（controller 重复 HOME 隔离步骤提炼）另交独立提交。tl2672 未滚合（git log 无该件），controller 按当前主线拆，后续冲突由合并方处理。

### 总览（改前后文件映射与行数）

| 原序号 | 原文件 | 拆前行数 | 拆后文件（行数） | 精简后行数 |
|---|---|---:|---|---|
| 23 | `internal/control/input_test.go` | 1,560 | `input_test.go`(619 共享辅助+命令/技能/子代理调用)、`input_compose_test.go`(259 compose 语言/标记/钩子上下文)、`input_commands_test.go`(458 goal/memory/submit 命令分发)、`input_strip_test.go`(252 前缀剥离/合成消息) | — |
| 1 | `internal/control/controller_test.go` | 5,481 | `controller_test.go`(579 共享测试辅助+决策/上下文/作业)、`controller_session_test.go`(349 会话生命周期)、`controller_goal_state_test.go`(235 目标侧车)、`controller_snapshot_recovery_test.go`(938 快照恢复/中断轮次/恢复交接)、`controller_recovery_adoption_test.go`(539 历史采纳/冲突/通知)、`controller_planner_test.go`(489 新会话守卫/两模型规划器)、`controller_mcp_test.go`(614 MCP 管理)、`controller_approval_test.go`(944 权限/审批)、`controller_turn_test.go`(405 轮次执行/守卫 panic)、`controller_commands_test.go`(535 命令重载/缓存) | 588/349/235/938/539/489/611/944/405/507 |
| 2 | `internal/boot/boot_test.go` | 4,526 | `boot_test.go`(684 假 provider 5 族统一登记+请求辅助+双子进程入口)、`boot_build_test.go`(484 Build 核心/无头门)、`boot_subagent_test.go`(534 子代理构建)、`boot_provider_test.go`(298 NewProvider 契约)、`boot_skills_env_test.go`(551 技能/令牌/环境块)、`boot_surface_test.go`(692 工具契约面 TL2623/能力分发/系统提示)、`boot_permission_test.go`(446 remember 权限规则)、`boot_migration_test.go`(488 配置迁移)、`boot_plugins_test.go`(530 插件规格/目录根) | — |
| 3 | `internal/cli/chat_tui_test.go` | 4,411 | `chat_tui_test.go`(249 TestMain+中键粘贴子进程入口+共享辅助)、`chat_tui_render_test.go`(780 渲染/事件摄取/气泡)、`chat_tui_commands_test.go`(437 clear/cls/status 与面板)、`chat_tui_approval_test.go`(383 回卷选择/审批横幅)、`chat_tui_input_test.go`(763 终端输入键鼠/剪贴板/粘贴)、`chat_tui_prefs_test.go`(305 effort/language/currency 命令)、`chat_tui_queue_test.go`(288 提问队列/输入回看)、`chat_tui_scroll_test.go`(289 视图滚动/清屏)、`chat_tui_paste_test.go`(342 折叠粘贴/斜杠提交)、`chat_tui_quit_test.go`(702 退出手势/异步退出时序) | — |

拆出文件全部 ≤1,500 行（最大 `chat_tui_render_test.go` 780 / `chat_tui_input_test.go` 763）。共享测试辅助（fakeTurnRunner、waitIdle、isolateControlConfigHome、noticeSink、recordingProvider、5 族假 provider 注册器、TestMain、TestHelperProcess、TestRememberPermissionRuleProcessHelper、TestMiddleClickPasteCommandHelper）各保留单份定义于原文件，逐位未动；TL2569 规则未放宽。

### 三点比对（拆前 / 纯搬移后 / 精简后）

`go test -list '.*'` 测试名比对——**零丢失**（sorted name set 相等）：

| 包 | 列名数 | 拆前 vs 纯搬移后 | 拆前 vs 精简后 | rebase 后复核 |
|---|---:|---|---|---|
| internal/control | 1,497 | 零差异 | 零差异 | 零差异 |
| internal/boot | 364 | 零差异 | — | 零差异 |
| internal/cli | 1,132 | 零差异 | — | 零差异 |

`go test -count=1 -json` 完整包比对——**实际展开子用例、通过/失败/跳过数零差异**（name→status map 逐项相等）：

| 包 | pass | skip | fail | 三阶段差异 |
|---|---:|---:|---:|---|
| internal/control | 2,049 | 7 | 2 | 0（2 失败 = 既有 flake `TestAutopilotCascadeDecision/leave_at_expiry`，已在新基线由 pr173 真修，rebase 后不再复现） |
| internal/boot | 415 | 8 | 0 | 0 |
| internal/cli | 1,470 | 10 | 0 | 0 |

### 命中与失败明细

- 跳过 25 条（三包合计）逐条同因：Windows symlink 权限（"A required privilege is not held"）6 条、POSIX 绝对路径平台限制 1 条（`TestSubmitSlashPathDiagnosticStartsTurnWithFileContext`：`input_test.go` 注释明示 POSIX runner 覆盖）、subprocess helper 正常运行不触发（`TestExtensionFakeSidecarHelperProcess`/`TestACPFakeSidecarHelperProcess`/`TestMiddleClickPasteCommandHelper` 等）、其余为既有平台/环境跳过。**无新增跳过**。
- 失败明细（拆前即有）：`TestAutopilotCascadeDecision/leave_at_expiry` 2 例 = 既有 flake（记忆与全局裁定均登记 ~50% 基线红；pr173 已修 claimAskExpiry 锁内复核，rebase 后新基线全绿）。
- 本机重载 flake 族（基点 A/B 实证同红、单跑 `-count=5` 全绿，非本件引入）：control `TestRunShell_*`/`TestRunPDFTextCommandCapsStderr`/`TestToolRecoveryCrashAfterEffect`、cli `TestServeStartsWithMissingProviderKey`、boot `TestBuildAdditionalDirsAllowWriterAndPreserveToolSchemas`（两 Build 捕获间 shell 后端探测竞态）、tool/builtin `TestBashCancelKillsGitBashHereDocPython`/`TestViewImage*`。判定口径：单跑绿 + 基点 A/B 同红 ⇒ 环境负载，不算新增。

### 代表性反例（受控反例检查并还原，证明误改会失败）

| 源文件 | 反例位置 | 操作 | 结果 |
|---|---|---|---|
| input_test.go | `input_compose_test.go` `TestComposePlanModeMarker` | 断言期望值翻转 | 该测试 FAIL（`input_compose_test.go:16`）后还原 |
| controller_test.go | `controller_commands_test.go` `TestReloadCommandsFromFilesystem` | 断言期望值翻转 | 该测试 FAIL（`controller_commands_test.go:90`）后还原 |
| boot_test.go | `boot_surface_test.go` `TestToolContractDocCoversDefaultBootSurfaces`（TL2623 契约） | 契约标题断言翻转 | 该测试 FAIL（`boot_surface_test.go:61`）后还原 |
| chat_tui_test.go | `chat_tui_quit_test.go` `TestDoubleCtrlCQuit` | 异步退出断言翻转 | 该测试 FAIL（`chat_tui_quit_test.go:128`）后还原 |

### 进程副作用 / 子进程 / 环境变量 / 全局替换复核（清理与重复执行）

`go test -count=2` 重复执行全绿（同进程连跑两遍复核 t.Setenv/t.Cleanup/全局替换复位）：
- boot：`TestRememberPermissionRuleSerializesCrossProcessWriters`（re-exec `TestRememberPermissionRuleProcessHelper`）、`TestRememberPermissionRuleSerializesConcurrentWriters`、`TestRememberPermissionRuleCreatesWorkspaceConfig`、`TestRememberPermissionRuleUsesWorkspaceRoot`。
- cli：`TestMiddleClickPasteCommandsFilterRegisteredCredentials`、`TestReadPrimarySelectionRequestsTextAndPreservesNewlines`（re-exec `TestMiddleClickPasteCommandHelper` + `newPasteCommand` 全局替换 + `secrets.RegisterCredentialEnvKeys`）、`TestMiddleClickTmuxReadFailureIsSilent`（`readTmuxPasteBuffer` 全局替换）、异步退出时序族 `TestDoubleCtrlCQuit`/`TestSecondCtrlCQuitsAfterCancelIsAlreadyRequested`/`TestCtrlCClearsThenDoublePressQuits`/`TestSlashQuitExit`/`TestQuitGesturesRouteThroughShutdown`/`TestCtrlZResetsMouseTrackingBeforeSuspend`/`TestEscCancelsRunningTurnWithCompletionOpen`。
- control：HOME/env 隔离族 `TestReloadCommands*`（isolateHome 四件套）、`TestRemoveMCPServerRemovesUnconnectedLazyPlaceholder`（AppData=Roaming 变体覆盖）、`TestAddMCPServerWritesGlobalConfig*`、`TestConfiguredMCPNames*`。

### 严格 repolint 与基线差异

`go run ./tools/repolint` clean（6227 基线命中）。`go run ./tools/repolint -strict` 逐文件核对：4 个源文件及全部拆出文件无 test-file-size 新债，essay 仅两处随代码迁移的既有债（见下）。

`tools/repolint/baseline.json`（仅本件条目，limits==Σ per-file 不变量成立）：
- **test-file-size 旧额度全清**（拆后全部 ≤1,500）：input 60 + controller 3,981 + boot 3,026 + chat_tui 2,911 = **-9,978**，`limits.test-file-size` 25,044→15,066 按基点重算。
- **essay 总量 22,390 不变，按内容去向登记**：controller 2→1 残留（`recoveryTranscriptPaths` tl1652 注释留守原文件）+1 搬出（`TestSessionSwapWaitsForRecoveryHandoff` 内注释随用例迁至 `controller_snapshot_recovery_test.go`）；boot 1→0 残留 +1 搬出（`TestBuildMigratesLegacySessionsFromConfigSessionDir` 内注释随用例迁至 `boot_migration_test.go`）；chat_tui 7 随 TestMain 留存；input 无 essay。**无额度转给新文件（新文件零 test-file-size 额度；essay 条目即实际命中的按实分类）、无整仓重录（未跑 -update）、未动他件条目**。

### 未测项

- 有平台限制的跳过项（symlink 权限 6 条、POSIX 绝对路径 1 条）按原样保留未验（不新增跳过、不只跑新文件）；Windows 本机无法覆盖 POSIX runner 行为，由对应平台 CI 承载。
- 桌面侧/前端面不在本件范围（本件 4 个源文件均为纯 Go 测试）。
- tl2672（在飞，gauge 增量化）未滚合，不在本件验证面。

### 包验收清单

- [x] `go test -list '.*'` 三包测试名零丢失（1,497/364/1,132）
- [x] `go test -count=1 -json` 三包展开子用例与通过/失败/跳过三阶段零差异
- [x] 每源文件 1 例受控反例 FAIL 实证并还原（4/4）
- [x] 进程副作用/子进程/env/全局替换用例 `-count=2` 复核清理与幂等
- [x] `go run ./tools/repolint` clean；test-file-size 旧额度全清并下修总量；essay 按内容去向登记总量不变
- [x] `go build ./...`、`go vet` 受影响包绿
- [x] `check-architecture.mjs` clean、`check-docs-links.mjs` clean、`check-injection-entrypoints.mjs` OK、`check-wails-pin.sh` 0、`check-govulncheck.mjs --validate` 有效
- [x] golangci-lint（v2.12.2 同钉）基点 A/B：13+83 条计数一致，本件零新增
- [x] 测试文件 ≤1,500 行（TL2569 未放宽）；产品代码零改动

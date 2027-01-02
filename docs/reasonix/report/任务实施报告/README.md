# 任务实施报告

按原序号归档各 TL 件的实施证据（改前后文件映射、行数、命中与失败明细、代表性反例、严格 repolint、基线差异与未测项）。

---

## tl2664 · RX 超长测试拆分与精简 · 扩展、接入和维护工具 8 个文件

- **日期**：2027-01-02　**基点**：`origin/main-v2-stable` @ `f8e95f696a`　**分支**：`Linearl/stargazer`
- **范围**：仅改测试及其必要登记（`tools/repolint/baseline.json`）。产品代码零改动；不删用例、不弱化断言、不缩短等待、不压缩排版凑行数。
- **测试文件类型诊断**：8 个源文件均为纯 Go（`_test.go`）→ 仅跑相关包编译与测试；TypeScript 不适用。
- **拆分纪律**：先按场景完整搬移（纯搬移，函数体逐字节不动），表中列明的精简另交独立提交（bot/repair 各 1 笔）。

### 总览（改前后文件映射与行数）

| 原序号 | 原文件 | 拆前行数 | 拆后文件（行数） | 精简后行数 |
|---|---|---:|---|---|
| 24 | `internal/recovery/gate_test.go` | 1,546 | `gate_test.go`(1122 故障武装/分类/评审器/权限矩阵+共享假 Reviewer)、`gate_episode_test.go`(436 episode 预算/代际/模式/恢复) | — |
| 19 | `internal/plugin/plugin_test.go` | 1,785 | `plugin_test.go`(543 client/transport/tools-list)、`plugin_start_policy_test.go`(789 start policy/stdio 生命周期,含 TestHelperProcess)、`plugin_launch_auth_test.go`(486 身份/启动授权/出站扫描) | — |
| 14 | `internal/hook/hook_test.go` | 2,035 | `hook_test.go`(885 配置加载/命令规范化+共享辅助)、`hook_windows_shell_test.go`(308 Windows shell/spawner/解码)、`hook_run_claude_test.go`(864 Run 生命周期/Claude 面/超时指引) | — |
| 12 | `internal/acp/server_test.go` | 2,220 | `server_test.go`(923 共享 harness+生命周期/命令广告)、`server_session_config_test.go`(886 会话配置/轴/加载)、`server_prompt_lifecycle_test.go`(446 提示生命周期/清理) | — |
| 6 | `internal/provider/openai/openai_test.go` | 2,772 | `openai_test.go`(1120 请求构造/序列化兼容)、`openai_stream_test.go`(1258 响应/流式)、`openai_thinking_effort_test.go`(416 effort/thinking 配置) | — |
| 10 | `internal/installsource/install_source_test.go` | 2,520 | `install_source_test.go`(611 TestMain+共享辅助+skill)、`install_source_mcp_test.go`(493 MCP)、`install_source_remote_test.go`(332 URL/GitHub 抓取)、`install_source_github_test.go`(458 GitHub marketplace)、`install_source_uninstall_test.go`(682 卸载/本地可执行/计划 ID) | — |
| 7 | `internal/bot/gateway_test.go` | 2,719 | `gateway_test.go`(1033 共享 fakes/构造+核心生命周期/队列/控制面)、`gateway_allowlist_test.go`(296 准入/角色)、`gateway_commands_test.go`(687 快捷指令/命令)、`gateway_session_test.go`(745 会话/租约/恢复) | 1037/286/677/742 |
| 11 | `internal/repair/update_test.go` | 2,410 | `update_test.go`(1171 准备/协调/标记健康)、`update_rollback_test.go`(1248 回滚/发布成员) | 1117/1200 + `update_test_helpers_test.go`(18) |

拆出文件全部 ≤1,500 行（最大 `openai_stream_test.go` 1258）。`internal/plugin/plugin_test_helpers_test.go`、`internal/repair/update_test_helpers_test.go` 等既有/新增测试辅助均按实际分类核对为测试文件，无一超限。TL2569 规则未放宽。

### 三点比对（拆前 → 纯搬移后 → 精简后）

`go test -list '.*'` 测试名集合 + `go test -count=1 -json` 全包展开子用例比对（八包逐一按完整清单核对，零命中未验）：

| 包 | 测试名（前→后，丢/增） | 展开子用例（前→后） | 拆前 pass/skip/fail | 纯搬移后 | 精简后 | 结果 |
|---|---|---|---|---|---|---|
| recovery | 74→74（0/0） | 140→140 | 214/0/0 | 同态 | — | 全等 |
| plugin | 309→309（0/0） | 43→43 | 348/4/0 | 同态 | — | 全等 |
| hook | 141→141（0/0） | 82→82 | 214/9/0 | 同态 | — | 全等 |
| acp | 167→167（0/0） | 20→20 | 187/0/0 | 同态 | — | 全等 |
| openai | 227→227（0/0） | 221→221 | 448/0/0 | 同态 | — | 全等 |
| installsource | 89→89（0/0） | 21→21 | 104/5/1 | 同态 | — | 全等 |
| bot | 136→136（0/0） | 13→13 | 149/0/0 | 同态 | 149/0/0 同态 | 全等 |
| repair | 197→197（0/0） | 17→17 | 197/11/6 | 同态 | 197/11/6 同态 | 全等 |

逐用例 status 字典（test→pass/fail/skip）与拆前 `json_equal=True`（含子用例）；`-list` 名序因拆文件而变，名集合零丢失零新增。失败与跳过明细见下「未测项」——全部为拆前即有的平台限制，前后逐例同名同因。

**重复执行/清理复核**（含全局替换与子进程的用例）：
- repair（`repairExecutable` 全局替换收敛进 `stubRepairExecutable` 后）：`go test -count=2` 两轮仅同 6 例符号链接权限预存红，无新增失败。
- bot（logger/gateway 公共构造收敛后）：`go test -count=2` 全绿。
- plugin（TestHelperProcess 子进程 re-exec、incrementHelperCounter 计数文件）：TestHelperProcess 原样留驻 `plugin_start_policy_test.go`，全包测试两轮（拆后完整跑 + 精简后 bot/repair 复跑）无态污染。

### 代表性反例（受控反例检查，逐源文件）

每个原文件选代表性差异断言，改坏→跑该用例确认 FAIL→还原→确认恢复绿，证明误改会失败：

| 原序号 | 反例用例（所在拆出文件） | 受控改动 | 结果 | 还原后 |
|---|---|---|---|---|
| 24 | `TestHighRiskClassifierKeepsOrdinaryAndMCPPermissionPathsSeparate/git_push`（gate_test，完整权限矩阵） | 表行 `want: true`→`false` | FAIL（IsHighRiskMutation = true, want false） | 绿 |
| 24 | `TestReviewerRejectBudgetResetsAcrossPlanTurns`（gate_episode_test，搬出件） | 期望串 `attempt 1/3`→`attempt 9/3` | FAIL（want a fresh reviewer budget） | 绿 |
| 19 | `TestUserAuthorizedMCPHintedReaderIsAuthorizedForSubagents`（plugin_launch_auth_test，搬出件） | `!echo.ReadOnly()` 反转 | FAIL（reader missing or not read-only） | 绿 |
| 14 | `TestWindowsPOSIXShellInvocationPreservesQuotedScript`（hook_windows_shell_test，搬出件） | wantArgs `-c`→`-d` | FAIL（args 比对失败） | 绿 |
| 12 | `TestServeSessionConfigSwitchesModelAndEffort`（server_session_config_test，搬出件） | `CurrentModelID != "fast"`→`!= "WRONG-MODEL"` | FAIL | 绿 |
| 6 | `TestStreamRetriesThenSucceeds`（openai_stream_test，搬出件） | `i.Max != provider.MaxRetries`→`!= 999` | FAIL（RetryInfo.Max 比对失败） | 绿 |
| 10 | `TestPlanLocalMCPJSON`（install_source_mcp_test，搬出件） | `Transport != "stdio"`→`!= "WRONG-TRANSPORT"` | FAIL（first action 比对失败） | 绿 |
| 7 | `TestGatewaySessionOptionsUseConnectionToolApprovalOverride`（gateway_session_test，搬出件） | `mode != "yolo"`→`!= "WRONG-MODE"` | FAIL（lark session options） | 绿 |
| 7 | `TestGatewayAdminRoleRequiredForProjectIndexCommands`（gateway_allowlist_test，精简后走 newTestGateway 构造） | `len(sent) != 1`→`!= 99` | FAIL（want permission denial） | 绿 |
| 11 | `TestFileUpdateRollbackCompensatesOnPartialFailure`（update_rollback_test，搬出件） | 期望内容 `"new-desktop"`→`"WRONG-DESKTOP"` | FAIL（compensated reasonix-desktop） | 绿 |
| 11 | `TestReconcilePendingFileUpdateCancelsPreparedReleaseUnit`（update_test，保留件） | `prepared target changed` 期望 `"old"`→`"WRONG"` | FAIL | 绿 |

### 严格 repolint 与基线差异

`go run ./tools/repolint` → **clean**（6223 基线命中，82 desktop 豁免，1 procenum 豁免）。全仓无新违规。

基线差异（只动本件 8 个源文件相关条目 + limits 总量按基点重算；无整仓重录、无额度转新文件）：
- **test-file-size 旧额度全清**（拆后无一文件超 1,500 行）：gate_test 46 + plugin_test 285 + hook_test 535 + server_test 720 + openai_test 1272 + install_source_test 1020 + gateway_test 1219 + update_test 910 = **6,007**。
- `limits.test-file-size`：**25,044 → 19,037**（按基点重算，即基点总量减本件消除额度）。
- **essay 额度按内容去向登记，总量 7 不变**（即基点持平）：`acp/server_test.go` 1（残留）+ `installsource/install_source_test.go` 2→1（其一随内容搬出）+ `installsource/install_source_remote_test.go` 1（搬出）+ `plugin/plugin_start_policy_test.go` 4（搬出）。原 `plugin_test.go` essay 4 条目随内容迁至 `plugin_start_policy_test.go`，非额度转移新文件，是同一批注释块的实测重量登记。
- `limits.essay` 22,390 不变。其他规则条目未触碰。

### 未测项（平台限制待验，与拆前同名同因，不得新增跳过）

全部 skip/fail 均为拆前既有平台限制，前后逐例一致（89+309+141+167+227+74+136+197 名单全量核对）：

- **Windows 符号链接权限**（本机未开开发者模式，`A required privilege is not held by the client`）：
  - repair 6 FAIL（`TestReadLastRepairRejectsRestoreBackupParentSymlinkEscape`、`TestRepairMutationLockConvergesSymlinkAliases`、`TestRestoreConfigSnapshotPreservesSymlinkThroughUndo`、`TestUndoLastRepairRejectsLinkDifferentFromVerifiedBackup`、`TestUndoLastRepairRestoresDanglingSymlink`、`TestUndoLastRepairRestoresSymlink`）——待 Unix/提权环境验。
  - installsource 1 FAIL（`TestApplyLocalSkillLinkMode` 同因）+ 3 SKIP（`TestCopyMaterializesInRootSymlinkedCommands`、`TestCopyRefusesUnmaterializableSymlinkCommands`、`TestFailedReplaceKeepsExistingPluginInstall`）。
  - repair 6 SKIP（`TestClaimPendingAppBundleUpdateHandoffRejectsStagingSymlinkEscape`、`TestCopyFileWithHashRejectsSymlinkSource`、`TestInspectCanQuarantineDanglingProjectConfigSymlink`、`TestInstalledUpdateStateRejectsSymlinkedParentEscape`、`TestPendingUpdateRejectsBackupSymlinkEscape`、`TestPrepareFileUpdateRejectsSymlinkReleaseFile`、`TestRepairPlanTreePayloadStateIDHashesAppleDoubleSymlink`）。
- **POSIX shell/可执行位/模式位**（Windows 不适用）：plugin 2 SKIP（`TestStdioUsesConfiguredPATHForCommandLookup`、`TestStdioFallsBackToShellPATHForCommandLookup`，POSIX shell fixture）+ 1 SKIP（`TestStdioShellPATHProbeFiltersEnvWhenEnabled`）；hook 9 SKIP（`TestDefaultSpawner`、`TestDefaultSpawnerOutputCap` 等 POSIX shell/Bash 依赖）；installsource 2 SKIP（`TestApplyCopiedPluginPreservesExecutableHookCommand` POSIX 可执行位、`TestApplyLinkSkillRejectsEscape` Windows 绝对路径语义）；repair 3 SKIP（`TestRepairPlanTreeContentStateIDIncludesPOSIXMode`、`TestRepairPlanTreePayloadStateIDIgnoresPOSIXMode`、`TestVerifyAppBundleUpdateHandoffReplacementAcceptsModeOnlyCopy` POSIX mode 位）。
- **环境门控**：plugin 1 SKIP（`TestChromeDevtoolsMCPLive`，需 `REASONIX_LIVE_CHROME_MCP=1` 真机冒烟）——待真机环境验。

以上均「另记待验」；本件零新增跳过、零新增诊断，拆前拆后 skip 原因逐条同文。

### 已被他件拆分部分的去向核实

表内 8 个源文件之外的同包兄弟测试文件（`update_debris_test.go`、`gateway_lock_test.go`、`plugin_test_helpers_test.go` 等）系此前他件拆出，本件未搬动、未改名、未合并，覆盖原样保留。bot 邻居共享 `newFakeAdapter`/`fakeAdapter`/`gatewayFakeProvider`/`sentMessages` 等留在 `gateway_test.go` 未动（邻居引用零改动）；recovery 共享假 Reviewer（`staticReviewer`/`reviewerFunc`/`capturingReviewer`/`errReviewer`）与完整权限矩阵整表留 `gate_test.go`；plugin `TestHelperProcess`、installsource `TestMain` 各留原包唯一驻点。真实主线先行新增的回归用例随纯搬移原样保留（测试名零丢失为证）。

### 提交清单（按包，一 PR 一件）

`bb32894896` recovery 拆分 + `b36235e26d` gofmt 收尾；`44ed76cbdf` repair 拆分；`1d311db252` hook 拆分；`ce77d0ba11` installsource 拆分；`f5986d43a1` acp 拆分；`af224bea60` openai 拆分；`58faa54189` plugin 拆分；`67e224c976` bot 拆分；`fc53accc29` repair 精简；`1e76550704` bot 精简；`c21cdc88c0` repolint 基线收口。

### 包验收清单同步（tl2664）

- [x] 拆前/纯搬移后/精简后 `go test -list '.*'` + `go test -count=1 -json` 三点比对，测试名与展开子用例零丢失，通过/失败/跳过数与原因全等
- [x] 每源文件代表性差异断言受控反例检查并还原（11 例，见上表）
- [x] 进程副作用/子进程/环境变量/全局替换用例清理与重复执行复核（repair `-count=2`、bot `-count=2`、plugin TestHelperProcess）
- [x] 测试文件类型诊断：纯 Go，只跑相关包编译与测试；TypeScript 不适用
- [x] 测试文件全部 ≤1,500 行，TL2569 规则未放宽
- [x] 仅改测试及必要登记，产品代码零改动，无删用例/弱化断言/缩短等待/压缩排版
- [x] 本件旧额度移除 + 基点总量重算，严格 repolint clean
- [x] 未测项（平台限制）另记待验，零新增跳过

# tl2362 交付说明 · E 自动驾驶六项运行设置传递核对及重建路径收敛

日期：2026-12-22 · 分支 `fix-tl2362` · 基点 `dbc8124916`（main-v2-stable tip）
工作树：`github-repo/worktrees/wt-tl2362` · 状态：**E0+E1+E2 全部完成，未合入、未出包**
（归档目录既有 `./DELIVERY.md` 属 tl2413 主线携带文件，与本件无关；本件说明落本文件。）

## 提交清单（按路径独立回退）

| commit | 内容 |
|---|---|
| `b8a5e0b9de` | E0：`desktop/tl1804_autopilot_arm_test.go` → `tl1804_autopilot_entry_test.go`（改名恢复三条被 `_arm` 架构后缀过滤的用例），夹具随 tl2010e 导出化更新，第三条用例配置前提对齐（显式 0s=无有效时限形态），repolint baseline 纯改名迁移（essay 6→6） |
| `27d9c0fc57` | E1：六项传播对照测试 `desktop/tl2362_runtime_settings_test.go`（4 红证+3 绿证） |
| `8651c8f807` | E2a：`tabs.go` snapshotTabRuntimeLocked 补第六项（快照漏传，红证①④） |
| `1ac06bf0db` | E2b：`effort_wiring.go` NewEffortBootOptions 从原标签装配第六项（红证③） |
| `ce6f5a0e27` | E2c：`app_modes.go` SetCollaborationModeForTab 第六项从 tab 播种（红证②） |
| `23e4f74887` | E2d：验收件⑦关闭对照+⑧effort 回退重建整链 |
| `6608da191d` | repolint：注释收紧+baseline 最小迁移（tabs.go file-size 13310→13312，修复本体 2 行） |

## E0 读数

- 红证复核：windows/amd64 下 `tl1804_autopilot_arm_test.go` 落 IgnoredGoFiles，`go test -list '^TestTl1804'` 零命中（与任务书描述一致；control 包同族 6 条已由 tl2389 恢复，桌面 3 条归本件）
- 修复后：`-list` 三条全入选（TierJoinArmsLiveAutopilotPosture / JoinThenLeaveRoundTrip / TierJoinWithoutBoundStaysAttended），逐条实跑 PASS（1.82s / 0.25s / 0.21s）
- 第三条用例前提自证：显式 `AutopilotMaxRuntime="0s"` 保存后回读 `desktopAutopilotDefaults` 降级为关（日志 preference_on=false max_runtime=0s）；产品默认值未动

## E1 六项对照表（红/绿证据）

六项固定顺序：Autopilot / AutopilotMaxRuntime / AutopilotApprovalGrace / AutopilotAskTimeoutEnabled / AutopilotAskWait / AutopilotAskAutoContinue。红证失败输出全部精确命中第六项（AskAutoContinue:false），前五项传播正常。

| # | 路径（相对 desktop/） | 红证 | 绿证 | E2 处置 |
|---|---|---|---|---|
| 1 | 快照 `tabs.go` snapshotTabRuntimeLocked | ① 往返丢第六项 | — | E2a 修 |
| 2 | 清空重建 `app_session_delete.go` clearSessionBuildOptions | ④ 接收端写了第六项、源头=快照漏传 | — | E2a 修后转绿 |
| 3 | effort 装配 `effort_wiring.go` NewEffortBootOptions | ③ 只装配前五项 | — | E2b 修 |
| 4 | 协作模式切换 `app_modes.go` SetCollaborationModeForTab | ② plan/goal/normal 把第六项写回 false（局部变量零值声明未播种） | — | E2c 修 |
| 5 | 重绑装配 `app_session_rebind.go` rebindCandidateBuildOptions | — | ⑤ source 六项全装配（手工构造快照绕开漏传） | 接收端无缺口，E2a 后随之全绿 |
| 6 | 初建 `tabs.go` boot.Options 字面量 | — | 代码核对：六项齐全 | 无需改 |
| 7 | 切模型 `app_model.go` buildModelSwitchController | — | 代码核对：六项齐全（tab.Autopilot* 直读） | 无需改 |
| 8 | join 向当下控制器 `autopilot_gate.go` armAutopilotLivePosture | — | 代码核对：ArmAutopilotPosture 带第六项 | 无需改 |
| 9 | 重启恢复 `app_tabs.go`（清零段+reconcile） | — | ⑥ 正对照（六项偏好开恢复=偏好值）+关闭对照（bound=0s 全零不复活） | 无需改 |
| 10 | 退出/清零 `autopilot_gate.go` gateRestoredAutopilotDefaults / closeAutopilotForTier | — | 代码核对：拒绝即全清六项、tier 离开清零六项（语义正确） | 无需改 |

## E2 修改内容与安全论证

1. **E2a 快照**：第六项随前五项写入现有运行快照（`tab.AutopilotAskAutoContinue` 直传），沿用 snapshot/BootOptions 不增第二结构。跨审批安全：接收端 `gateRestoredAutopilotDefaults` 拒绝非 yolo 即全清六项；恢复关闭对照（E1⑥）已绿。清空重建、重绑、接管三条消费方随之全绿。
2. **E2b effort**：从原标签装配（`tab.Autopilot*`，与前五项同源），同强度/热切换不进此函数（原控制器不变），加锁顺序与异步回调时机零改动。
3. **E2c 播种**：`autopilotAskAutoContinue := tab.AutopilotAskAutoContinue`（同一锁内读取）；autopilot 档显式进入仍经 gateRestoredAutopilotDefaults 重判、偏好关分支照旧清零——退出动作语义零改动，未混入退出路径。
4. **关闭对照（E2.3）**：⑦ 关态输入经快照/effort/清空三装配面原样传播为关——修复是传播真值，不是「一律补 true」。
5. **整链验证（⑧）**：effort 快路径 decline → 后台回退重建 → settle 轮询等待真实控制器替换 → 断言替换发生 + 六项保持 + 替换控制器 unattended 姿态（`-count=3` 稳定）。

## 单列现场（只读，未改）

- **settings 重建路径**（`settings_app.go` buildSettingReplacementController，约 1157-1255）：boot.Options 字面量无任何 Autopilot 字段。reload=true 走 `rebuildTabRuntime`→boot.Rebuild（autopilot 姿态由控制器层迁移承载）；reload=false（legacy boot.Build）六项全零。任务书明确「未确认重新应用全局偏好的时机前不改」——按只读记录，**未决项移交**。
- **接管整链**（`binds_session_takeover.go`）：source=snapshotTabRuntimeLocked（红证①同根因），E2a 后 source 带第六项；整链接管重建需 HTTP/lease 环境未单测，其装配面接收（buildSessionRebindCandidate 族）由⑤覆盖。

## 复测清单读数（任务书命令实测）

| 命令 | 读数 |
|---|---|
| `go -C desktop env GOOS GOARCH` | windows amd64 |
| `go -C desktop list -f '{{.IgnoredGoFiles}}' .` 含 tl1804 计数 | 0（不再被忽略） |
| `go -C desktop test -list '^TestTl1804' .` | 三条全入选 |
| desktop 定向大 run `Tl1795|Tl1804|Tl2245|RuntimeSettings2362|Effort|Rebind|Takeover` | ok 78.187s（exit 0） |
| `go test -run 'AskAutoContinue|Autopilot' ./internal/control ./internal/config ./internal/boot` | control ok 19.449s / config ok 0.732s / boot [no tests to run]（exit 0） |
| `go -C desktop test ./internal/desktop/effort ./internal/desktop/tabcore .` | effort ok 0.452s / tabcore ok 0.512s / desktop 全包 ok 1312.175s（exit 0，928-2696s 实测包络内） |
| `go test ./internal/control ./internal/config ./internal/boot`（全量） | control ok 490.273s / config ok 53.575s / boot ok 399.875s（exit 0） |
| `node scripts/check-fork-integrity.mjs` | 900/900 passed |
| `node scripts/check-architecture.mjs` | clean（244 Go 包+995 TS） |
| `go run ./tools/repolint`（严格） | clean（唯一迁移=tabs.go file-size +2） |
| `go -C desktop vet .` | 0 |
| 异步路径 ×3（⑧整链+②切模式） | ok（-count=3） |

## 测试名清单

- E0：TestTl1804TierJoinArmsLiveAutopilotPosture / TestTl1804JoinThenLeaveRoundTrip / TestTl1804TierJoinWithoutBoundStaysAttended
- E1/E2：TestRuntimeSettings2362SnapshotRoundTripCarriesSixFields / TestRuntimeSettings2362CollabModeSwitchKeepsSixFields / TestRuntimeSettings2362EffortBootOptionsCarrySixFields / TestRuntimeSettings2362ClearSessionOptionsCarrySixFields / TestRuntimeSettings2362RebindOptionsCarrySixFieldsFromSource / TestRuntimeSettings2362RestoreReappliesPreferenceSixFields / TestRuntimeSettings2362RestoreClosedPreferenceStaysCleared / TestRuntimeSettings2362ClosedSwitchStaysClosedAcrossAssembly / TestRuntimeSettings2362EffortFallbackRebuildKeepsSixFieldsAndPosture

## 风险与回退

运行时代码三处按 commit 独立 revert（E2a/E2b/E2c 各一笔）；revert 后 E1 红证测试即恢复红（可作回退验证）。E0/E1 测试与 E2 运行时代码解耦，revert 运行时不动测试。Non-goals 全部遵守：未动高危审批、超时决策、YOLO 准入、恢复策略、默认时限、持久化格式、sidecar、用户设置；未引入通用状态框架；未扩大任何自动批准范围（第六项只影响「异常停止后续跑一次」，其内核条件由既有 `internal/control/ask_auto_continue_test.go` 看守）。

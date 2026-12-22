# tl2361 交付说明（DELIVERY）

## 任务与阶段 / 已交付范围

- **任务**：tl2361【空闲额度储备 D】统一 SSH 连接发起与等待，重试隔离上一轮错误（P3 · 会话协作与远程）
- **已交付**：D0（旧测试路径阻碍修复，独立 commit）+ D1（统一准备/发起/等待共用函数）+ D2（三入口迁移 + 行为测试）+ 验收矩阵全部三组时序 ×3 与破坏对照
- **剩余项**：无代码剩余。实际 SSH 装机验证未做（本件验收=内存重放，不触真实 SSH；装机归协调线）
- 注：本文件路径在 main-v2-stable 上被 tl2413 回执占用（疑似误提交遗留），本工作树按本件覆盖，不影响其他件

## 工作树 / 分支 / 基点 / SHA

- 工作树：`github-repo/worktrees/wt-tl2361`
- 分支：`fix-tl2361`
- 基点：`dbc8124916`（main-v2-stable HEAD，2026-12-22；任务书基准行号 0534d13562 仅定位用，已按最新代码核对符号）
- commit：
  - D0：`bf2683c5b6`（remote-project-tree 测试路径随迁 tl2070 包内新落点 + 补代次拒绝检查，36/36 绿）
  - D1/D2：见分支顶端 commit（store 共用函数 + 三入口迁移 + 行为测试）
- 工作树状态：干净（交付时）

## 旧行为复现（先红证，内存重放，未触真实 SSH）

红证临时文件（已删，摘要如下）在修复前实测：

```text
FAIL R1 retry after prior failure waits for the fresh result: expected success, got failed-old-error
FAIL R2 unconditional connecting write must not clear the credential prompt: expected present, got missing
```

- R1：上一轮 stopped+error 后再次点击，`waitForRemoteConnection` 立即以旧错 reject（根因：`store/remote.ts` 等待函数以「当前快照」判定，重试时快照还是上一轮的失败）
- R2：App 入口旧逻辑无条件 `applyStatus(connecting)` 清旧错，把已挂出的 pending_secret 凭据提示一并清掉（applyStatus 对同主机非 pending 状态清提示）

## 新行为结果（D1 共用函数 `connectAndAwaitRemoteHost`）

`desktop/frontend/src/store/remote.ts` 新增：

- 按任务书五类发起前实况分流（待答提示→不发起只等待真实结果；connecting/reconnecting→复用等待；connected/degraded→直接返回；仅旧 stopped+error→保存旧对象+写本轮唯一临时 connecting 再发起；无状态/无错停止→直接发起）
- **基线感知等待**（`awaitFreshRemoteConnection`）：只有状态对象**引用**离开基线（新事件到达）才判定终态，进入时先读现状——旧错快照与已有提示都不能提前结束本次；事件先到也认
- 临时 connecting 对象按**对象引用**回滚（且要求无新提示），不按 state 字符串；后到的真实 connecting/停止/认证/终态全部保留
- 发起直接拒绝/等待超时向原调用者传出真实错误；默认 60 秒与 `RemoteConnectionTimeoutError` 沿用；计时器与订阅在 settle 后清理
- 按主机短暂持有的 in-flight 表防相邻双击重复发起；settle（成功/失败/超时）均释放，引用比较防误删新一轮
- 单纯等待函数 `waitForRemoteConnection` 原样保留给不负责发起的调用者；状态库零反向导入

D2 三入口迁移（原行为全保留）：

| 入口 | 迁移后 |
|---|---|
| `App.tsx` connectRemoteWorkspace | 调共用函数；timeout 分支（断开重试）与其他错误（主机状态弹层）原样；remoteWorkspaceLaunchGate 请求序号不动 |
| `ProjectTreeRemoteGroups.tsx` openRemoteWindow | 删渲染闭包 statuses 判据，共用函数内部 getState；publishNavigationIntent → OpenRemoteWorkspace（原主机原目录）顺序不动 |
| `RemoteConnectWizard.tsx` connect | 首次/重试共用；「连接调用返回后记录检测」打点嵌进 launch 回调保持原序；CheckRemotePlatform 仍只在成功后；失败保留提示与 busy 清理 |

`RemoteHostsPage.tsx`、`RemotePanel.tsx` 只发起不等待，按任务书不扩入。

## 测试名与通过数（全部内存重放）

| 文件 | 读数 |
|---|---|
| `remote-store.test.ts` | **70 passed, 0 failed**（原 32 + 新 38：三组时序 ×3 两种到达顺序、pending_secret/pending_hostkey 两待答态、发起直接拒绝+按引用回滚、拒绝但事件已到不回滚、超时回滚+释放后重试、degraded、同主机双击、两主机并行、新事件同为 connecting、无错 stopped、破坏对照 3 条） |
| `remote-project-tree.test.tsx` | **41 passed, 0 failed**（36 源码锚含 D0 随迁与共用函数→导航→开窗断言 + 5 行为锚观察开窗实参：`OpenRemoteWorkspace:tree-host:/repo` 与 connect→导航→开窗顺序） |
| `remote-connect-wizard.test.tsx` | **88 passed, 0 failed**（82 原有 + 6 新增 third harness：launch 先返回的旧错重试场景——旧行为从未覆盖的到达顺序） |
| `remote-workspace-launch.test.ts` | 5 passed, 0 failed（最后请求胜出基线核对） |
| `pnpm test:remote` 其余文件 | remote-error-ux 9、remote-hosts-page 18、add-project-entries 12、remote-secret-dialog 5、remote-server-panel 16、remote-running-reconcile 18、remote-session-cache 10、remote-tab-opened 9、statusbar-workspace 76、remote-panel-large-dir 53 全绿 |
| `pnpm typecheck` | exit 0 |
| `pnpm build` | 16 项前置检查全 PASS（含 wails regen 后 check:bridge-signatures）；vite build 绿 |
| bundle 预算（check-bundle-budget） | 初跑 3 条红（本件共用函数/接线进 initial 静态面）→ 同笔 no-drip 抬线后全 PASS：initial gzip 505.4/506.4、largest initial chunk 268.1/269.1、initial raw 2727.2/2728.2（均照棘轮先例实测+1.0） |
| `pnpm test:typecheck` | 29 条基线外诊断全部来自 tl2370/tl2413 既有测试文件（WireEvent/Action 事件域，本件未触碰、不 import store/remote，主线遗留）；**本件三测试文件 0 条新增诊断** |
| Go 侧关联 | `go test -run TestRemoteTab .`（desktop 包，独立 GOCACHE）ok 22.2s——本件零 Go 改动，仅基线核对 |

### 时序 ×3 读数

- 旧失败→新成功：顺序 A（事件后到）×3 绿、顺序 B（事件先到，等待先读现状）×3 绿
- 旧失败→新失败：顺序 A ×3 绿（只传播 fresh failure）、顺序 B ×3 绿
- 上表三组均在 `remote-store.test.ts` 常驻断言（每轮标签含 round 0/1/2）

### 破坏对照（常驻断言，验证测试能抓三类回归）

1. 撤掉旧错处理（旧行为变体）→ `BREAKING-CONTROL 1` 断言证实旧错用例会红 ✓
2. 无条件写 connecting → `BREAKING-CONTROL 2` 断言证实凭据提示用例会红 ✓
3. 无条件回滚（不看引用）→ `BREAKING-CONTROL 3` 断言证实新状态保留用例会红 ✓

## 预存失败（无关失败对照基线，非本件新红）

- `remote-session-surface.test.tsx`：**基线即红**（stash 本件全部改动后对照实测，基线同样 FAIL，时序脆弱——失败断言集合在基线与本件下均漂移，崩溃点在该文件自身 approval 段 `dialog!` 空引用）。本件未触碰该组件与域。已在 test:remote 链分列，不并入本件读数。建议另立件修。
- `pnpm test:typecheck`：29 条基线外诊断（tl2370-progress-card 21 条 WireEvent/Action 域 + tl2413 系列 8 条），文件均在 main-v2-stable 既有、本件未触碰且不 import 本件改动面，属主线遗留（tl2370/tl2413 合入时基线登记未同步）。候拍板：是否另立件修/登记 scripts/tsc-test-baseline.json。
- 主线 `DELIVERY.md` 被 tl2413 回执占用（疑误提交遗留），本工作树已按本件覆盖——合并点需留意两件对该文件的冲突。

## 环境注记

- 新树 `desktop/frontend/node_modules` 按交接规范建目录联接指到主仓（锁文件一致）；`wailsjs` 由 `wails generate module`（pinned CLI `~/go/bin/wails.exe`）在本树生成——gitignored 契约件，不入 commit
- Go 测试用独立 GOCACHE（`%TEMP%\gocache-iso-tl2361`）

## 未测项目 / 需要装机的路径 / 风险及回退

- **未测**：真实 SSH 主机（任务书明确验收=内存重放，禁真实连接）；装机后协调线在获准测试主机上重试原路径（上一轮失败→再点→本轮成功/失败）
- **风险**：低。共用函数只改前端等待语义；Go 连接管理、认证、主机信任、SFTP、代次协议、超时默认值均未动（任务书 non-goals 全部遵守）
- **回退**：先撤三入口迁移（App/ProjectTreeRemoteGroups/RemoteConnectWizard 各自还原为旧发起+等待调用）及其测试段，再撤 `store/remote.ts` 共用函数段；D0（bf2683c5b6）独立有效可单独保留
- **tl 状态**：in_progress（本次领取 note 已更新）；完整实现交指定合入方合入后同笔写 done——本件不自行 merge

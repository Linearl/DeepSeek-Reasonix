<<<<<<< HEAD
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
=======
# tl2420 交付回执：任务库「目标版本」字段+任务面板排期列落地

- 交付：2026-12-22 · rx线 实施代理 · 分支 **feat-tl2420-target-pack**（wt-tl2420，基线=main-v2-stable tip dbc8124916）
- 实施依据：`docs/reasonix/tasklist/任务书/tl2420-body-v2.md`（九项拍板定稿）+ tl2419 调研报告
- 段4 按拍板只出「待主会话改写文档清单」（§八），不改共享 AGENTS.md
- commit：
  - **9b92fd74d3** 段2 Go 读写通道：读侧 TasklistTaskRow.TargetPack/QueryFilters.TargetPack/ListTasklistVersions（旧库无列探测降级读不崩）、写侧 SaveRequest.TargetPack→tl.py set --target（released 拒改 tl.py 权威兜底+Go 形态白名单先拒）、hash 纳入 targetPack（护栏2 覆盖排期）；破坏即红测试 6 项；repolint -update 同笔登记；bridge-signatures main 253→255 同笔（TasklistVersion/VersionsResult）
  - **61369b4c66** 段3 前端：目标版本列/行内下拉/筛选/详情弹窗全链（bridge 四接口可选+TasklistVersion(s)+AppBindings.ListTasklistVersions；Panel colSpan 8→9+cellMenu target 分支 released 置灰+versions 降级；Modal 六字段+快捷态迁保排期；filterMemory 增 number 字段通道=7 字段口径；export 8→9 列；三语 9 键）；tl2420 前端测试 13 断言；11 处 harness 注入+tl1746 双桩；bundle 棘轮同笔自抬 ×2（deferred 935.3→936.7 / zh locale 146.8→147.8，兑现包167 预抬嘱托）
  - **02c2b0e34b** 本回执
  - **fec386457f** bundle 棘轮自抬脚本本体（补笔：抬线数值落 check-bundle-budget.mjs，注释含实测值与依据）

段1（tl.py 技能）在 `%APPDATA%\reasonix\skills\ll-tasklist-management\tl.py`（技能目录，不进 wt）；迁移测试 `docs/reasonix/tasklist/scripts/test_tl2420_target_pack.py`（workspace 仓，未 commit，留主会话处置）。分支共 5 笔（含本回执与补笔），工作树干净。

## 一、四段完成度

- **段1 tl 库与迁移：100%**。`_MIN_SCHEMA` 增 versions 表+target_pack 列（新库一步到位）；`conn(write=True)` 幂等升级 `_ensure_target_schema`（旧库首次写命令自动加列；读路径 `_has_target_pack` 探测降级）；`tl migrate-target --from-xlsx --packs [--apply]`；`tl set <号> --target <pack>|clear`（released 双向锁）；`tl list --target <pack>|none`；`tl version list|seed|lock|set|add`；doctor 增 target 引用完整性；`_export_xlsx` 总表/待办加只读「目标版本」列（SYNC_COLS 白名单不变，代码级零触碰）。
- **段2 Go 通道：100%**。读：Row.TargetPack/Filters.TargetPack（0=不过滤/-1=未排期/>0=包号；旧库无列：包号筛选恒空集、未排期=全量）/ListTasklistVersions（旧库 HasTable=false 空数组）。写：tasklistTargetDiff（负值/形态白名单拒）→tlpyTargetArgv（target-only `set --target=<v>`）；tasklistContentHash 含 targetPack。
- **段3 前端：100%**（见 commit 61369b4c66 描述）。
- **段4**：只出清单（§八）。

## 二、迁移前后对账读数

- 前置：滚动备份 5 份确认 + 显式快照 `.reasonix/tasklist/tasklist.db.pre-tl2420-20261222-213551`（11,104,256 B）。
- dry-run：包167「矩阵 22 件 → 将写 22」；包168「矩阵 7 件 → 将写 6、重复指针跳过 1[2413]」（20261221 拍板 2413 归 167）。
- apply：versions seed 22 行 + target_pack 回填 **28 件**（167=22、168=6）。
- 逐件集合对账：矩阵包167 主号集 [2256,2314,2368,2369,2370,2401,2402,2403,2405,2406,2407,2408,2409,2410,2411,2412,2413,2414,2415,2416,2417,2418] 与 `tl list --target 167` **集合相等=True**；168 去指针 [2359,2360,2361,2362,2421,2423] 相等=True；未排期池零误收。
- versions：22 行；唯一 planned=168；167=released（1.38.3-20261222-2020/2026-12-22，矩阵实况「已出包候装机」）；165=void（1031 作废）。

## 三、验收 7 条逐条读数（任务书 §三）

1. **迁移零丢失** ✅：见上节（22/6 集合全等；`--target none` 零误收）。
2. **versions** ✅：seed 22 行逐行对齐矩阵总览；`tl version lock 167` 幂等 no-op；`tl set 2401 --target 168` 被拒（来源包 released 拒改走）+ `tl set 2422 --target 167` 被拒（目标包 released 拒新排），提示均含解锁出路（`tl version set <包> --status planned`）。
3. **面板** ✅：前端 13 断言全绿（列/下拉/筛选/落库/旧库 nil 形态）；写落面板打开的库=tl2401 口径（target 步与 status 步同一 runStep(tlEnv)，TL_DIR/TL_DB 同源注入）；旧库全链读不崩（Go R2+前端 R8+既有全族在旧形态 fixture 全绿）。
4. **sync 白名单** ✅：技能测试 T11（xlsx 目标版本列手改脏值 777→sync dry-run 零差异）+T11b（167 归属未污染）；生产库 sync dry-run 差异全为 title（export clean_title 既有差异，与本件无关）。
5. **回归门** ✅：`tl doctor` 通过（target_pack 引用完整 28 件）；tl 子命令冒烟全跑；repolint 严格模式 exit 0；tsc 本件引入 0 条；vite build 过+bundle 门 RC=0；三语互等（zh Record<DictKey> 编译期门）；wails regen+check-bridge-signatures（main 255）/check-bridge-json-tags（99 接口）/check-app-method-ratchet 全过；Go Tasklist 全族 ok 8.4s。
6. **破坏即红** ✅：缺包拒（技能 T4+生产库读数）；released 双向锁拒（T5/T5c/T5d）；Go 形态白名单零 spawn（负值/溢出拒且 stub 零调用）+stale hash 外部改库拒（真实 sqlite 改 fixture 构造冲突）。
7. **tl.py 技能测试** ✅：test_tl2420_target_pack.py **16 PASS/0 FAIL**（含双向锁 T5c/T5d）；tl2363 回归 **30 PASS/0 FAIL**；tl2190/tl2269 测试与本件无改动面交集（未跑）。

## 四、与实施书的偏差（以代码实况为准）

1. **双向锁**：验收2 字面只测「lock 167 后 167 件改 168 被拒」（目标包方向）；实现中发现只锁该方向会漏「从 released 包改走/清空」——已补双向拒并补测（T5c/T5d）。生产库验收期间一次误改 2401 已走「解锁→改回→重锁」正道回滚，changelog 全程留痕；由此沉淀勘误区路径（§八表后提示）。
2. **wire 可选形态**：三接口 targetPack 用 TS 可选（filters 全可选同款 wire 先例；Go→TS 恒发无 omitempty，TS 构造面缺省=0=未排期）——json-tags 门 99 接口一致过；11 处既有 harness 语义兼容（缺省读数=未排期）。
3. **migrate-target 回填不受 released 拒改限制**：迁移=初始化历史事实（167 已出包仍回填 22 件）；常规改排走 set --target（双向锁所在）。命令头注释写明。
4. **xlsx「目标版本」列**：落实为「导出含只读展示列+SYNC_COLS 不变」（总表/待办 10→11 列）。
5. **tl.py edit 不加 --target**：实施书段1 只点名 set；Go 走 set --target。

## 五、遗留项（非阻塞，候拍板报数）

1. **预存 tsc 诊断 29 条**（纪律 10 报数）：tl2370-progress-card.test.tsx 21 条（WireEvent↔Action）+tl2413 族 8 条——两文件本件零触碰（git status 干净），属基线红，归属非本件。
2. **desktop 全量 go test 并发 flaky**：TestEnsureBlankTabStartsProjectRuntimeWithCurrentWorkspaceContext 全量 120s 超时挂（栈在 TestMain→environment.RunProbes），单跑本 wt 与干净 wt-tl2423 均过（5.1s/4.5s）；与本件机制无交集，候查不阻塞。
3. **tl.py 三副本**：技能副本（权威）已改；仓 builtincontent 副本本就落后（Dec 6），按既有惯例未动，待主会话定同步批次。
4. **出包链自动化二期**：lock 人工命令已就绪；进出包脚本自动 lock+claims 对账=拍板 non-goal。
5. 迁移后已 `tl export` 刷新 xlsx/html 视图（2359 行含目标版本列）。
6. 2056/1308 阵亡自报：无（全程存活；残盘=wt 3 笔 commit+技能目录 tl.py+workspace 测试文件）。

## 六、待主会话改写清单（段4）

| # | 文档 | 改写内容 |
|---|---|---|
| 1 | workspace 根 `AGENTS.md` 纪律 8 ⑥ | 「版本计划矩阵该包行同步」→「出包收尾跑 `tl version lock <包> --version <串> --date <日>` 锁包+核对 `tl list --target <包>` vs notes claims（半自动：共用支/无支件人工）」；同包返修重出=`tl version set <包> --version <新>` |
| 2 | `docs/reasonix/handoff/AGENTS.md` 版本计划矩阵节 | 整节改写：矩阵冻结（20261222 只读归档）；排期查 `tl list --target`/面板目标版本列；新增包=`tl version add <pack>`；禁再编辑 xlsx |
| 3 | `docs/reasonix/tasklist/README.md` | 新增目标版本节：字段语义（NULL=未排期/planned 可排/released 锁定）、set --target/list --target/version 子命令、migrate-target、sync 只读列 |
| 4 | `docs/AGENTS.md` / `docs/README.md` | 矩阵指针语句改「排期=tl 任务库 target_pack（面板列/tl list --target）」 |
| 5 | `docs/reasonix/统一术语表.md` | 新词条「目标版本（target_pack）/版本登记表（versions）」+矩阵词条标冻结 |
| 6 | `docs/reasonix/项目历史决策.md` | tl2419 九项拍板+tl2420 落地与双向锁增补记录 |
| 7 | `scripts/update_index.py:184` | INDEX 矩阵链接改排期查询说明 |
| 8 | zcode 记忆 `version-content-matrix-maintenance` | 改写/归档：「计划表=tl target_pack 禁新建 md/xlsx」新口径+双向锁纪律 |
| 9 | 矩阵 xlsx 冻结动作本体 | 改冻结名/移 archive + 头部加「已冻结 20261222，SSOT=tl 任务库 target_pack」注记（迁移读数基线已留 `tmp/logs/tl2420-matrix-read.txt`） |
| 10 | `docs/collab/zcode/` 派单惯例句 | from-main.md 新块起：派单登记改 `tl edit <号> --target <包>`（面板/CLI），不再登矩阵 |

**勘误区路径（建议随 §六 文档写入）**：已出包件确需返修改排 = `tl version set <包> --status planned --note <理由>` 解锁 → `tl set <号> --target <新包>` → `tl version lock <包>` 重锁（changelog 全程留痕）。

## 七、验收复现入口

- 技能测试：`cd docs/reasonix/tasklist/scripts && python test_tl2420_target_pack.py`（16 PASS）
- Go：`cd github-repo/worktrees/wt-tl2420/desktop && go test . -run 'Tasklist|TlpyTarget'`
- 前端：`cd github-repo/worktrees/wt-tl2420/desktop/frontend && node scripts/tsx-test.mjs src/__tests__/tl2420-target-version.test.tsx`（13 PASS）
- 生产库：`tl list --target 167`（22）/`tl list --target 168`（6）/`tl version list`（22 行）/`tl doctor`
>>>>>>> feat-tl2420-target-pack

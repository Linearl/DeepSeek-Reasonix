# tl2443 交付回执：写权限 stale 误报「消息未被受理」与 wa heal 实际受理矛盾（红绿双横幅同刻冲突）

> 注：DELIVERY.md 在 main-v2-stable 上为各件覆盖复用的回执文件，本件按惯例整文件覆盖为本件回执。

分支：`fix-tl2443-stale-banner`（自 main-v2-stable tip `bf68574e50` 建工作树 `wt-tl2443`）· 20261223 · 排包168 队尾

分段 commit（各自可回退）：
- `66dd69cc25` — 互斥收敛实现（live/水合/投影/增量四通路 + repolint baseline）
- `9c73e1f27f` — 破坏即红对偶测试 + 1296/heads 既有红修绿
- （第三段）DELIVERY.md 本回执

## 1. 所选方案与代码实况依据

**所选：方向①「挂后自动撤回」形态 + 方向②互斥显示的组合——前端互斥撤红，Go 零改动。**

代码实况依据（按任务书「授权按代码实况择优」）：

1. **红 notice 的 emit 在 control 层 admission gate，同步于 submit 调用栈内**：`internal/control/session_write_authority.go:72`（`submitCommandOrTurn`）与 `internal/control/admission_guard.go:430`（`admitGuardedTurn`）两点。方向①的「heal 先行」若走 desktop submit 前探测+heal，需改 7 个 submit 调用面（`binds_turn.go` 7 处 `retryTabTurnAfterStaleWriteAuthority` 调用点）+inbox dispatch 面，且 probe→submit 之间的竞态窗口仍会红绿并存，前端互斥兜底不可省——改面大且触碰 control 层拒绝语义（该 notice 是所有 frontend 的唯一拒绝提示）。
2. **绿 notice 是 heal 成功+受理事实的权威信号，且 Go 侧已在受理事实验证后才 emit**：`binds_turn.go:2274-2281`（retry `retryStarted` 才发）、`binds_turn.go:828-837`（inbox 面先 `inboxItemState` 验证 delivery，仍 stranded 则不发绿——`TestHealedNoticeStaysSilentWhenItemStaysQueued` 锁定）。绿到达前端即撤红 =「挂后自动撤回」，无需前端再触发 heal（wa heal 机制本体不动 = non-goal 达成）。
3. **heal 失败路径绿不发出**：`TestSubmitToTabResultDropsOnceWhenHealDeclined`、`TestHealedNoticeStaysSilentWhenItemStaysQueued` 两枚 Go 既有对偶锁定。红留存 =「未被受理」事实，文案不改（若软化成「正在恢复中」会在 heal declined 场景撒谎——declined 时没有恢复在进行）。
4. 「等待 heal 短超时」不需要新增：heal+retry 的绿就是 heal 结果的权威信号；Go 侧 retry cooldown 300ms 既有。

## 2. 改动面（分段 commit）

### commit 1：互斥收敛实现（live/水合/投影/增量四通路 + repolint baseline）

| 文件 | 改动 |
|---|---|
| `desktop/frontend/src/lib/controllerNotices.ts` | 新增 `retractStaleWriteAuthorityForRecovery`（live 逐条版：绿到达撤其之前最近一条未撤红，遇上一条绿即停防越界错撤）与 `retractSupersededStaleWriteAuthorityNotices`（批量成对版：record store 整段投影用，与逐条版同序列等价，贪心最近匹配）。落盘事件流不动（append-only），纯视图层收敛 |
| `desktop/frontend/src/lib/useController.ts` | live 通路接入：`case "notice"` 在 append 后对 `write_authority_auto_recovered` 撤红；水合通路接入：`historyMessagesToItems` 通用 notice 分支同款（重载后视图一致） |
| `desktop/frontend/src/lib/transcriptStore.ts` | record store 投影面三处接入：`rebuildProjection`（整段重投影批量成对收敛）、`prependRecords`（增量 prepend，红绿对可跨新旧段边界）、`appendRecords`（增量 append，无绿时批量函数原引用返回=快路径零额外成本） |
| `tools/repolint/baseline.json` | file-size 三处：总 176898→176933、`transcriptStore.ts` 666→692、`useController.ts` 8267→8276。净增 35 行=四通路接线+机制注释（tl2443 修复本体），file-size 属 essay 类走 `-update` 自动通道（纪律 10c③） |

### commit 2：破坏即红对偶测试 + 既有红修绿

| 文件 | 改动 |
|---|---|
| `desktop/frontend/src/__tests__/notice-write-authority-tl2443.test.ts` | 新增（验收①②③对偶+等价锁，详见 §3） |
| `desktop/frontend/src/__tests__/notice-write-authority-1296.test.ts` | **既有红修绿**：头部加 `await preloadLocale("en")` |
| `desktop/frontend/src/__tests__/controller-notices-heads.test.ts` | **既有红修绿**：同款 |

**既有红根因（非本件引入，tip 上即红，stash 对照实证）**：tl2116（`4af1f4c4c7`）把 `locales/en.ts` 改为按需懒加载后，裸 tsx 直跑环境里 `DICTS.en` 未落定、`t()` 兜底返回 key 本身——`localizedNoticeText` 映射断言转红。两文件同款修法（直跑入口先显式 preload）。tl1909 runtime baseline 未登记这两个 suite（runner 语义=未登记失败即 fail fast），tip 上全量门禁实际是红的；本件顺手修绿，同根因、零行为风险。

## 3. 验收对偶读数（`notice-write-authority-tl2443.test.ts`，×3 全绿）

| 验收项 | 断言 | 读数 |
|---|---|---|
| ① heal 成功对偶 | 注入 stale→recovered 序列：红撤回（0 条残留）+绿恰 1 条（消息恰受理一次） | PASS ×3 |
| ① heal 失败对偶 | 仅 stale 无绿：红留存=「未被受理」事实；无关 notice 到达绝不触发撤红 | PASS ×3 |
| ② 红绿同刻并存=红（互斥性） | 绿到达后 items 无未撤红；互斥永不翻转成撤绿；第二条绿到达不越界撤上一个 heal 对左侧的红 | PASS ×3 |
| 等价锁 | 单步版（live）与批量版（投影）9 组序列两两等价（含多红一绿只撤最近、成对互斥、绿不删） | PASS ×3 |
| 水合面 | `historyMessagesToItems` 与 live 同语义：红绿对撤红、孤立红留存 | PASS ×3 |
| 文案/映射不回归 | 两 code 映射仍生效、措辞原样（heal 失败场景「未被受理」是事实，不软化） | PASS ×3 |

## 4. 同机制横幅面全量清单（纪律：修一处必答同机制几处）

| 面 | 触发 | 处置结论 |
|---|---|---|
| **send/dispatch（本件主面）** | 发消息/收件派发受理路径 stale：control 层 gate 先 emit 红，desktop heal+retry 成功受理后 emit 绿，红不撤=矛盾 | **本件修**（互斥撤红，live+投影双通路覆盖） |
| **autosave** | 自动保存撞 stale | **不改**：tl2191「静默让位」（`binds_workspace.go:155`，仅 autosave+stale 收窄面）行为不变；Go 回归 `autosave_stale_yield_test.go` 全绿（`TestReportTabSnapshotErrorAutosaveStaleYieldsSilently`/`TestReportTabSnapshotErrorStaleNarrowingFaces`）——不回退实证 |
| **model change / effort / switching sessions / rebuilding settings（动作前保存）** | 动作前 durable save 撞 stale | **不改，结论=横幅=事实**：`snapshotTabForAction` 失败即动作中止（`app_model.go:414-416` `return err` 等），横幅「Session save failed before <动作>」与「动作未执行」事实一致，非误报。无 heal+成功追认链路，不存在红绿并存形态 |
| **inbox dispatch（tl1296 面）** | 收件箱派发路径 stale | **本件修覆盖**：同一互斥语义按 code 收敛（绿=`emitInboxAuthorityHealedNotice` 验证 delivery 后才发；heal declined 时绿不发、红留存=事实） |

## 5. 门禁读数

| 门禁 | 读数 |
|---|---|
| 新增/改动测试 ×3（偶发类口径，同路径三连跑） | tl2443 新测试 ×3 全绿、1296 ×3 全绿、heads 全绿 |
| 受影响面既有测试族 | `transcript-store` / `transcript-store-eviction` / `transcript-store-recent-active` / `transcript-store-resident-policy` 全绿；Go 侧 `reasonix/desktop` 定向（WriteAuthority/AutosaveStale/StaleYield/HealStaysSilent/HealthySurfaces）`ok 8.682s` |
| 全量前端测试 | `run-tests.mjs --keep-going` 全量跑（读数见 §6 第 5 条） |
| `internal/control` 包级测试 | `-timeout 25m` 下 `ok 643.890s` 全绿（首次 10m 默认超时 FAIL 为环境性：本机+独立 GOCACHE 编译 643.89s>600s 默认门，非断言红；本件 Go 零改动。提示：control 包本机跑包级需 `-timeout 25m` 以上） |
| repolint（不带 -update 复跑） | `clean`，EXIT=0（baseline diff 仅 §2 三处 file-size） |
| tsc 基线外诊断 | **本件改动文件+新测试 0 条**。tip 既有 33 条非本件引入（tl2370-progress-card 21 / tl2413 族 8 / tl2420 3 / refcard 1，全为近期滚合件测试文件），按「随件报数」纪律在此报数，不扩范围修，候主会话拍板是否另立案 |
| Go 侧改动 | 零（non-goals 全达成：不动 wa heal 机制/recovery-promote 链路/pre-repair 备份/tl1493 不复活） |

## 6. 已知边界与遗留

1. **分页边界**：红绿对跨越 record store 窗口页边界（红在上一页绿在下一页）时，`appendRecords` 增量互斥依赖两段都在驻留集内；绿早于其配对红翻入窗口的极端次序下互斥由 `rebuildProjection` 整段收敛兜底。红绿同刻（相差秒级）实际同页，边界形态为防御性覆盖。
2. **多红一绿语义**：用户连发多条全被拒（多条红）+一次 heal 只重试队首（一条绿）时，绿只撤最近一条红，更早的红保留——那些消息确实未受理（用户未重发），保留=事实。
3. **tip 既有 tsc 33 条**（§5）：tl2370/tl2413/tl2420 滚合件测试文件遗留，候拍板另立案或登记 baseline。
4. **tl1909 baseline 过期条目**：`tl1459-goal-notice-localization.test.ts` 现实测 PASS（RECOVERED），可由 tl1908 shrinkage 任务摘除，本件不动 baseline 登记语义。
5. **全量前端测试读数**：`run-tests.mjs` 发现 1112 suite（另 47 个归专属脚本）；本机两次后台全量跑均被宿主回收（第二次跑至 625/1112，其内 433 个 suite 汇总全绿、7 个 suite 报 UNREGISTERED_FAIL：ask-card-layout / checkpoint-turn-transcript / composer-inbox-recovery / mode-css-split / screenshot-overlay-follow / settings-rotation-panel / task181-guidance-edit-fulltext）。**归属判定（同 base 精确对照实证）**：在 bf68574e50（本件 base，无本件改动）工作树上单跑这 7 个 suite，5 个同红（checkpoint-turn-transcript 与 task181 在本件 HEAD 单跑 PASS）——**全部为 base 既有红/环境抖动，非本件引入**；tl1909 runtime baseline 未登记它们，tip 上全量门禁本就非绿。全量收敛留待滚合点门禁/CI。
6. **internal/control 包读数**：`-timeout 25m` 重跑 `ok 643.890s` 全绿——首次 10m 默认超时 FAIL 为环境性（本机+独立 GOCACHE 编译+Windows 慢盘，643.89s>600s 默认门），非断言红；本件 Go 零改动。提示：control 包在本机跑包级测试需 `-timeout 25m` 以上。

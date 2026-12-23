<<<<<<< HEAD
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
=======
# DELIVERY · tl2430 · 引用气泡卡片形态振荡（三态振荡，P2，前端件）

> 注：DELIVERY.md 在分支上为各件覆盖复用的回执文件，本件按惯例整文件覆盖为
> tl2430 回执。

- 分支：`fix-tl2430-refcard-oscillation`（基线 main-v2-stable tip `bf68574e50`，含 tl2429/2428 滚合）
- 工作树：`github-repo/worktrees/wt-tl2430`
- 日期：2026-12-23

## 一、排查入口实证（数据层 / 渲染层定谳）

**定谳：数据层（H1+H3 复合），H2（兜底时成时败）排除为主因。**

三方互证证据链（任务书排查入口=抓同一消息行不同时刻 row.item 快照比对，以下为静态代码+生产数据等价实证）：

1. **代码链路**：
   - 渲染入口 `useTranscriptRowRenderer.tsx:161-163`：`row.item.refSummary ? parseRefSummary(...) : detectReopenRefCards(submitText, text, t)`——卡存亡取决于行上两字段；
   - 乐观行带 refSummary（useController case "user"，发送现场 dispatch）；**页面重建行一律不带**（`historyMessagesToItems` 与 transcriptStore `convertRecord` 同构——refSummary 是内存字段不进历史持久化，tl2413 R6 拍板口径）；
   - 回合结束 `history_rebase` 按 id 折叠乐观行（tl2256 R4 K9 `durableRowPageTwinByID`）→ 页面行接管 → **refSummary 随被折叠行丢弃**（H1 证实）。
2. **生产 desktop.log**（`%APPDATA%/reasonix/logs/desktop/desktop.log.1`）：`09:54:42.651` 埋点 `mode=rebase reason=twin_fold_by_id kind=user messageId=01MAG9ABQZ13S6WY3GESV7ZKMW`——09:47 消息（「B组…占位{1}」+2 图）的乐观行在回合结束被折叠，实锤 H3 行源交替。
3. **磁盘 transcript + .display.json sidecar**：该消息 `RawContent` = 条目行内联形态（`{1} [会话指针] …\n\nB组：…`）；sidecar 以 sha256(Content) 键命中，记录=发送现场 token 形态（`B组：…`，无条目行）。两形态喂给 fallback 的互证判定（A25 `headLinesConflictWithDisplay`）结果**相反**：raw 形态判伪头→不出卡（10:47 纯文本+条目行内联）；token 形态出卡（10:58 回归）。sidecar 写在 Go 回合收尾（defer），与前端拉页存在**时序窗**（09:54:42 折叠时拉页先于 sidecar 落盘→raw；10:52 后续拉页命中→token）。
4. **H2 排除依据**：`detectReopenRefCards`/`parseSubmitHeadRefBlock` 对给定输入纯确定性（无随机/时序依赖）——「时成时败」源于输入（行数据）分叉，非解析器自身不稳定。测试 §0 用真实模板行实证两形态判定分叉。

**振荡时序全链还原**：09:47 发送（乐观行 refSummary→卡片+重叠，截图1）→ 09:54:42 回合结束 rebase 折叠进 raw 形态页行（sidecar 时序窗）→ 纯文本+条目行内联（10:47 截图4）→ 10:52:13 下一回合 rebase fresh 拉页命中 sidecar（token 形态，fallback 出卡）→ 卡片+重叠回归（10:58 截图5）。

## 二、H3 分叉面升级发现（任务书候拍板条款的处置）

**分叉面确实大于引用卡片，但实证可见面可被本件修复全覆盖，就地收敛、不升级排查范围**：

- text 形态分叉（条目行内联 vs token）本质影响**整个气泡正文显示**，不止卡。但该分叉**只发生在带引用的行**（普通消息 RawContent==发送显示稿，两读法字节同；带引用消息 RawContent=提交稿含条目行，与显示稿分叉）——分叉面恰好与 refSummary 持有行重合。
- 本件把发送面（摘要+显示稿）随 messageId 一并过户给接管页行，**in-session 可见面全覆盖**；text 分叉的根（Go 侧 sidecar 写时序 vs 拉页）残留为时序窗内一次性瞬态（下一次 fresh 拉页自愈，且因摘要在场不再引起卡片翻面）。若需根修 Go 侧时序（sidecar 写提前到 turn_done 前，或拉页指纹含 sidecar 版本），另立项（涉及 binds_turn defer 时序/transcriptStore 指纹面，超出本前端件范围）。

## 三、所选档位与依据

**档2（数据层收敛）前端适配面**（协调线倾向档2，代码实况确认可行且最小）：

- **不做 Go 侧持久化**（档2 原文的「随消息持久化」）：tl2256 R4 已拍板「内存字段，不进历史持久化」；重启场景由 fallback 在 sidecar 已落盘的 token 形态行上**确定性**出卡（重启时 sidecar 早已写完，时序窗不存在），两形态读取兼容。Go 侧持久化反而制造第二真相源（summary 双写）。
- **做**：页面到达五通道按 messageId 把被替换行上的发送面（refSummary+显示稿）过户给接管行——`history`（水合）/`history_page`(replace)/`history_replace`（切回重建）/`history_rebase`（回合结束折叠，主现场）/`history_prepend`（首页落空前缀折叠）。
- **与 tl2256 R4 勿双写核查**：R4 拥有身份链（submissionId→messageId 原位替换，发送→受理 seam）；本件拥有折叠/换页 seam（live 行→页行接管）。不同 transition、同一字段单源（只在发送现场产出一次），复用 R4 的 messageId 作过户键=「不另造第三种键」（R6），无双写。
- **A31/B21 红线**：只认 messageId 身份精确相等，**绝不按正文同文补挂**（测试 §5c/§5f 钉死）；行自带摘要不被覆盖（§5e）；无 id 页行（legacy）不回填（§5d，行为不变）。
- **A24/A25 零改动**：`detectReopenRefCards`/`parseSubmitHeadRefBlock` 字节未动；本件不碰渲染层判定、不碰 CSS（tl2429 面不越界）。

## 四、改动清单与分段 commit

| 文件 | 内容 |
|---|---|
| `desktop/frontend/src/lib/refSendFace.ts`（新增，61 行） | `RefSendFace` 类型 + `refSendFacesByMessageId`（索引）+ `backfillRefSendFaces`（过户），完整机制头注在场。独立成模块原因见 §七 |
| `desktop/frontend/src/lib/useController.ts`（净 +19 行） | 五个页面到达 case 接线过户调用 |
| `tools/repolint/baseline.json` | file-size 基线最小增量登记（§七） |
| `desktop/frontend/src/__tests__/tl2430-refcard-oscillation.test.ts`（新增） | 验收测试（§五） |

分段 commit（各自可回退）：
1. `1245276382` — 修复本体：refSendFace.ts 新模块 + useController 五通道接线 + repolint 基线登记
2. `0ed7efba11` — bundle 抬线（no-drip 独立报备）：initial raw 2728.2→2729.2 KiB
3. `f25627f728` — 验收测试：tl2430-refcard-oscillation.test.ts
4. 本回执 DELIVERY.md

## 五、验收逐条（对照任务书 v2）

| # | 验收项 | 结果 |
|---|---|---|
| 1 | **形态收敛硬门**：连续回合（≥3）+切窗/切会话+重启后形态稳定不振荡 | **过**。§1 主链=三截图场景回放（发送→受理→raw 形态页折叠→token 形态页折叠）每步存活行卡片态不变；§2 history_replace=切窗面；§3 history=重启水合面；§4 history_prepend=tl2016 重启面。四通道各 ×3 独立跑，3/3 全过；第五通道 history_page(replace) 与 history_replace 同构复用同一 helper 接线已覆盖（未单列测试） |
| 2 | live/历史形态一致（拍板形态=卡片） | **过**。折叠/换页/水合后存活行 refSummary 在场=卡片形态；raw 形态页行 text 随面收敛为发送现场显示稿（无「卡片+条目行内联」第三形态，§5b-2） |
| 3 | **破坏即红对偶** | **过（实证）**。①工作树临时禁用 rebase 通道回填→测试在全部 ×3 振荡点转红（run1/2/3「摘要过户」「卡可解析」「链式过户」+replace 通道）→恢复后 61/0 绿、工作树干净；②§5a：空索引回填=修复前行为+§0：raw 形态 fallback 互证 null=不出卡——合成振荡现场 |
| 4 | 偶发类验收 ×3 | **过**。主链同路径 ×3（3/3 全过）；四通道各 ×3 |
| 5 | A24/A25 保守语义回归 | **过**。判定函数零改动；§0 钉 raw 形态互证 null 原样；既有 tl2413 族（41/16/26）全绿 |

## 六、门禁与验证读数

| 门 | 读数 |
|---|---|
| tl2430 新测试 | **61 passed, 0 failed**（最终态 ×3 复跑 3/3 同读数） |
| 既有回归（折叠族/引用族/id 族/重启族） | tl1902-user-page-live-twin 12、tl1902-user-row-zero-face 全过、tl1712 13、tl2256-durable-id-admission 42、tl2016 14、tl2413-ref-cards 41、tl2413-ref-summary-identity 16、tl2413-ref-bubble-dom 26——全 0 failed |
| 全量 __tests__ 跑批 | **受影响面 229 文件全录（import useController 全集，逐文件 90s 硬超时 ×4 并行）**：218 PASS / 7 RED / 4 TIMEOUT。**10 异常逐一双端对照甄别，0 个可归因本件**——明细见下方跑批补记 |

### 跑批补记（20261223 229 文件受影响面）

**RED 7 件甄别**（对照基线=主仓同 tip bf68574e50）：

| 件 | 双端读数 | 判定 |
|---|---|---|
| tl1141-concise-live-status | base 43/1 = mine 43/1 | tip 预存（同读数） |
| tl1066-steer-image | base 26/1 = mine 26/1 | tip 预存（同读数） |
| topic-activation | base 30/1 = mine 30/1 | tip 预存（同读数） |
| transcript-process-fold* | base 52/2 = mine 52/2（同两断言） | tip 预存 |
| checkpoint-turn-transcript | base 1/2 ↔ mine 3/0↔1/2 翻飞 | 负载抖动 |
| pending-prompt-stale-status | base 95/0→94/1（同码两次）↔ mine 94/1 | 时序抖动（150ms 定时器件，base 自身翻飞） |
| work-status-running-duration | base 15/1 ↔ mine 16/0 | 负载抖动（mine 反而全绿） |
| tl2056r1-turn-finalize-stall | mine solo 42/0 ↔ 批内 41/1 | 负载抖动 |

**TIMEOUT 4 件甄别**：

| 件 | 证据 | 判定 |
|---|---|---|
| tl2100-tool-storm-nested-update | 双端前台 540s 各测：断言 **8/8 双端全过**，进程退出双端挂死（rc=124/543s 与 124/541s）；测试零触及本件面（0 个 history_*/refSummary 引用，风暴只派 tool_dispatch） | tip 预存退出挂起（与本件无执行层因果） |
| tl2100-subagent-storm-nested-update | 同族件，0 个本件面引用；批内同形态超时 | 同上（同族预存） |
| transcript-process-fold | solo 82s(mine)/123s(base) 完成但 2 断言双端同挂 | tip 预存 2 失败（批内超时=负载慢） |
| tl2370-progress-card | mine solo 断言 **87/0 全过**+退出挂起（tl2100 同族形态）；base 对照失效（该文件在会话期间被其他线从主仓工作树删除——主仓为共享区，非本件行为） | mine 断言全绿，无本件可归因面 |

**方法论附注**：①双端对照的「基线」=主仓工作树（共享区），会话期间观测到被外部改动一次（tl2370 文件 13:35 tsc 可见→14:55 消失）；已采读数在采集时刻各自成立。②MSYS `timeout` 对 node 子进程 TERM 不可靠（挂死件须 PS Kill(true) 树杀）。③tl2100 族/tl2370 的「断言全过+进程退出挂死」形态为 tip 存在的测试基建问题（无 unmount 清理的挂件残留句柄），建议另立测试基建小修件，不混入本缺陷件。
| tsc 基线门 | 与基线提交（无本件改动）诊断**零差异**（tip 存量 33 条全在测试文件，主仓同 tip 对照确认预存） |
| repolint 严格模式 | **exit 0 clean**（6378 baselined, 82 desktop-exempt） |
| bundle 预算门 | **全绿**（抬线后 11 项全 PASS）：initial raw 2728.8/2729.2 KiB、initial gzip 505.7/506.4、deferred chunks 935.7/936.7、其余 8 项不动全过；抬线+1.0 照 09-30 步长规则（no-drip 独立 commit `0ed7efba11`） |
| 偶发 ×3 口径 | 主链 3/3、四通道各 ×3 全过 |

## 七、repolint 基线差异登记（10c 双通道，候追认）

`useController.ts` 基线重量 8267（tip 原状 9067 行，超限存量已 grandfathered），本件五通道接线净增即顶破——**本地不可修**（净增压到 ≤0 需外移存量代码=小问题大重构，违反「小问题不上大重构」）。处置：helper 抽独立模块 `refSendFace.ts`（61 行新文件，干净）把增量从 +31 压到 +19，余量走 `-update` 自动通道登记：文件级 8267→8286、仓总量 176898→176917（同 +19）。依据：增量=本缺陷件的数据层收敛接线，落在已拥有 reducer 页面到达面的文件；9000 行 reducer 的拆分是独立重构件，不混入 P2 缺陷修。

## 八、遗留与候拍板

1. **（候拍板，低优）** Go 侧 sidecar 写（binds_turn defer）与前端拉页的时序窗根修：需把 sidecar 写提前到 turn_done 前，或拉页指纹纳入 sidecar 版本——涉及 Go 收尾时序/transcriptStore 指纹面，超出本件 non-goals。本件已把可见面收敛（摘要在场即出卡+显示稿过户），残留瞬态=时序窗内单帧 text 形态差异（下一次 fresh 拉页自愈，卡片不翻面）。
2. **（不在本件面）** 卡片+图片重叠布局=tl2429（截图1/3 重叠形态），本件零 CSS 改动。
3. 附带对话卡（transcript 卡）重开态不可证（tl2413 原口径）不虚构——重开场景只还原编号卡，与本件振荡面无关。

## 九、non-goals 核对

- 不动条目行数据模型与 {N} 编号规则 ✓（字段只在内存行间过户，模型零改动）
- 不动卡片布局 ✓（零 CSS）
- 不动标题/摘要取材 ✓
- 不动 fallback 保守语义（A24/A25）✓（`submitHeadRefBlock.ts`/渲染器判定字节未动）
>>>>>>> fix-tl2430-refcard-oscillation

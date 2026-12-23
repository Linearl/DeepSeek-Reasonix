# tl2435 交付回执：信箱清理失败和结果未知时明确反馈，防止重复删除

- 分支：`fix-tl2435b-inbox-clear-feedback`（基线 bf68574e50，即任务书核对的最新稳定线 tip）
- 分段 commit：
  - `89d92c960a` feat——四态反馈实现 + 三语 8 键 + CSS 状态槽（5 文件，+251/−36）
  - `51ae976754` test——验收矩阵三行×全路径 + 反例契约（486 行）
  - `5bfaf24a8e` chore——bundle 抬线 no-drip + repolint file-size 基线登记
- 任务书：`docs/reasonix/tasklist/任务书/tl2435-body.md`；评估报告清单第 4 项（#mail）
- 环境：Windows 10.0.26300 / Node v24.3.0 / wt-tl2435b（frontend node_modules=主仓 junction）

## ⚠️ 事故记录：原工作树 wt-tl2435 被并行会话踩踏（必须报协调线）

实施中途发现 **wt-tl2435 上有另一会话在做 tl2434（fix-tl2434-turn-tally）**：它切走了分支、写入了自己的 11 文件改动，且两会话的 git stash 栈互踩——我 stash 后 pop 到了对方的 stash，我自己的 stash 被对方 pop/drop 后丢失（fsck 扫 unreachable commit 未寻回）。

处置：放弃 wt-tl2435（留给 tl2434），改在新建的 **wt-tl2435b** 上从 bf68574e50 完整重放全部改动并重新走完全部验证。分支名从任务书约定的 `fix-tl2435-inbox-clear-feedback` 改为 `fix-tl2435b-inbox-clear-feedback`（原名被 tl2434 会话占用中，不强抢）。旧 wt 内我方文件已全部消失、无残留需要清理；tl2434 的改动未被我触碰（除一次 stash/pop 往返，内容已原样还原在该 wt 工作树）。

**教训建议**（供协调线沉淀）：wt 独占纪律需在派单时显式带 wt 名；git stash 在共享 wt 上是危险操作（栈是全局的，两会话并发 stash/pop 必然互踩），多会话并行期应禁用 stash、改用 `git diff > patch` 存档。

## 交付范围逐条读数

| 任务书条目 | 实现 | 证据 |
|---|---|---|
| ① 原操作位置及时显示处理中/成功/失败/结果待确认 | 维护行反馈槽 `.collab-inbox-panel__cleanstatus`，四态全在原地 | 测试②③段 statusSlot 断言 |
| ① 清除上次成功提示和旧计时器 | runCleanAction 入口清 note/ack 两计时器+旧状态 | 测试②「失败后再操作」无遗留失败、成功提示保留期后消失 |
| ① 读屏可感知 | failed=role=alert；其余 role=status+aria-live=polite | 测试断言 role 属性逐态 |
| ① 错误保留到用户处置，不回显内部异常 | 失败/未知不自动消失；失败附「知道了」键；异常原文只进 reportFrontendLog | 测试②「persists until dealt」「NOT echoes secret-internal-detail」 |
| ② 成功按回执更新列表和移除数 | setSnapshot(result.snapshot)+成功文案带 removed | 测试②「Cleaned 3」「Cleared — removed 5」+列表断言 |
| ② 明确失败保留列表与筛选 | 失败不动 snapshot/选择/筛选 | 测试②「keeps the list / keeps the selection」 |
| ② 回执丢失提示「未能确认清理结果」，只读刷新 | unknown 文案+「刷新核对」按钮仅调 refresh()（List 读口） | 测试③「exactly one read」「NEVER re-issues the delete call」 |
| ② 刷新不推断成功、禁止自动重发 | 无任何自动重发路径；迟到回执一律不应用仅留痕 | 测试③ late receipt 三断言 |
| ③ 全库确认保留+allTotal 优先+缺数省略确数 | allTotal!==undefined 用确数文案，否则 NoTotal 文案（范围句保留） | 测试①「all 6 archive entries」/「omits the count」 |
| ③ 区分筛选/已选/已加载与实际删除 | 确认只报全库数；筛选/已选数不进对话框；成功移除数单独回执 | 测试①「does not mix in the selection count」 |

## 验收矩阵结果（全过）

| 矩阵行 | 结果 |
|---|---|
| 全库 6/筛选 2/选择 1/缺 allTotal | 展示 6 ✓；缺 allTotal 不写确数 ✓；取消 0 请求 ✓；重复点击恰 1 次 ✓ |
| 成功/移除 0/明确拒绝/失败后再操作 | 状态准确 ✓；无遗留成功提示（保留期后消失+新操作清除）✓；保留期与清理条件下拉不受影响 ✓ |
| 丢回执→刷新成功/失败→旧请求迟到 | 显示结果未知 ✓；刷新只读 ✓；旧响应不覆盖更新视图 ✓；无重复删除（全程 1 次删除调用）✓ |

反例（任务书钦定，均已实测红后还原）：
- **吞异常仅记日志**：注释掉 `setCleanFeedback({kind:"failed"})` → 测试死于 `② failure uses role=alert`（actual 'status'，失败提示未渲染）。
- **刷新再次调用删除接口**：unknown 槽刷新按钮改调 `b.CleanCollabMailNow()` → 测试死于 `verify-refresh NEVER re-issues the delete call`（actual 1, expected 2）。
- 两形态还原后全绿复验通过。

## 门禁读数

- **测试**：`node scripts/tsx-test.mjs src/__tests__/tl2435-inbox-clear-feedback.test.tsx` 绿，**×3 连跑全绿**（回执竞态=偶发口径）；回归 6 件（collab-inbox-delete/failure/panel/degraded/batch-dispose + task620-ui-fixes）全绿。
- **tsc**（`node scripts/tsc-test-gate.mjs`）：本件基线外诊断 **0**；全仓 33 条均为预存（tl2420 等非本件文件，tip 同值）。
- **构建**：`vite build` exit 0；`check-bundle-budget.mjs` 全 PASS——initial raw 2728.3/2729.2 KiB（超 0.1 触线，照 09-30 步长 **+1.0 no-drip 抬线**至 2729.2，独立 commit `5bfaf24a8e` 报备）；其余 gzip/懒边界各线全过。
- **三语互等**：三语 key 集合运行时互等 PASS（7002 keys）；tl2435 新增 8 键三语齐备 PASS；配色全走主题 token（--danger/--warn/--fg-dim），浅/深/自定义主题自动跟随。
- **repolint 严格模式**：`go run ./tools/repolint`（不带 -update）**exit 0**（6378 baselined findings 全量绿）。本件对 file-size 的增量经 `-update` 登记（essay 类自动通道）：CollabInboxPanel.tsx 1753→1918 行，justify 见下。

## 候拍板 / 遗留

1. **CollabInboxPanel.tsx 巨石化**（候拍板）：tip 上已 1753 行（grandfathered 953/800），本件四态反馈净增 165 行至 1918。拆分不在本件范围（任务书 non-goals 限定反馈与防重复）；建议 tl2439 布局复用入口时一并议「反馈槽+清理状态机抽独立模块」，或另立重构任务。
2. **unknown 锁定范围**（自主决策，报备）：结果未知期间只禁两条清理路径按钮，不禁批量删除/已读/保留期等（它们不是删除路径、批量删除另有独立确认；最小影响面原则）。装机验证如认为应扩大锁定面，一行改动可调。
3. **unknown 进入时机=15s 回执窗口**（自主决策，报备）：桌面 IPC 正常毫秒级回包，15s 已极保守；测试经 props 注入短窗口。如装机认为需要更短/更长，改 `collabCleanAckTimeoutMs` 常量即可。
4. 处理中态为文案（「正在清理…」）+按钮禁用，无进度条（清理是单次 IPC 调用无进度事件，无从做真进度）。

## 未覆盖项

- 真机（Reasonix 桌面壳内）人工走查未做（本代理无桌面壳环境）：浅色/深色主题下状态槽视觉、读屏（NVDA）实际播报效果，建议装机验收时肉眼复核——CSS 全走 token、role/aria-live 已按 ARIA 规范落，风险低。
- Chains/派发视图下触发清理的入口只有维护行（视图无关），已由组件级测试覆盖；派发视图自身无清理入口，不在矩阵内。

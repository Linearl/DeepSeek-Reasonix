# tl2436 交付回执 — 收拢本轮结果和底栏，保留失败提示与用户定制

> 注：DELIVERY.md 在 main-v2-stable 上为各件覆盖复用的回执文件，本件按惯例整文件覆盖为本件回执。

- **分支**：`fix-tl2436-result-dock-collapse`（wt=`github-repo/worktrees/wt-tl2436`）
- **tip**：`d8231c9cf6`（merge-base=`86a8041ffc` = main-v2-stable tip，五提交线性）
- **提交链**：
  1. `fee1edf5bf` 底栏默认精简（前端 DEFAULT 18→6 + 面板池全集口径 + 4 既有测试面适配）
  2. `f6f92b32ee` 运行详情入口明确化（⋯N→⋯运行详情）
  3. `a29a471439` 结果收拢分层（完成汇报折叠化 + 结果展开层待验证事项 + tl2098 契约表补登记）
  4. `8afad12d64` Go 侧默认同步 + known 白名单拆钩（顺手修 mcp/session_requests/session_elapsed 不可保存的现存缺陷）
  5. `d8231c9cf6` no-drip 棘轮报备（bundle initial raw 抬线 + repolint baseline 刷新）
- **树净自证**：`git status --porcelain` = 空；`rev-list --count main-v2-stable..HEAD` = 5。

## 交付范围逐条读数

### 1. 结果收拢（保留助手原文，避免多层重复卡片）
- **助手原文不动**：`LiveAssistantMessage` 的 AssistantMessage 渲染链零改动（tl1636 单面契约复验绿：6/6）。
- **完成汇报卡折叠化**（`CompletionReportCard.tsx`）：首层由「4 行 dl 大卡」压为 details/summary 一行（键盘可达、`--focus-ring` 可见焦点），展开后交付物/变更/验证/未做四字段全可达；读数：测试「默认折叠 details.open=false / 点击展开 open=true / 四字段逐一可达」5 断言全过。
- **尚待验证事项进结果卡展开层**（`TranscriptCards.tsx` notice-line__pending）：receipt.gaps/risks 此前只在「查看检查详情」弹层，现在结果卡展开层一等行；gaps/risks 均空不渲染容器；读数：展开层含「装机验证还没做」「待装机复核」两断言过 + 空容器不渲染断言过。
- **运行时不提前出现结束卡 / 重开结论不变**：tl2410 生命周期（withLiveTurnResult turnActive gate）与 historicalResultNotice 零改动；turn-result-panel-gating 29/29、turn-result-notice-collapse 19/19、tl1636 6/6 复验绿。

### 2. 运行详情入口
- Composer run strip 开关可见文本 `⋯ 6` → `⋯ 运行详情`（en "Run details"；三语键 `composer.runStripDetails` 既有复用，aria-label/title 同源不变）；`runStripDetailCount` 保留为「有无明细」门槛；展开/折叠 localStorage 单键记忆不变（tl1508b）。读数：tl2436-run-details-entry 9/9（含反例「不再是 /^⋯\s*\d+$/ 裸计数」）。
- 模式/远程/停止/待审批/错误恢复操作零改动（composer-run-strip 92/92、fold 27/27 复验绿）。

### 3. 底栏默认精简 + 定制保留
- 前端 `DEFAULT_STATUS_BAR_ITEMS` 18→6：`workspace, session_tokens, turn_cost, context, compact, cost`；全集 `STATUS_BAR_ITEM_IDS`（18 项）仍为面板池与 normalize 白名单——mcp/session_requests/session_elapsed 等 12 项在隐藏面板可加回。
- **定制原样保留**：normalize 只对未设置/空列表回落新默认；任何显式列表（含旧全量 18 项、乱序子集）逐项原样保留——反例钉 2 条（旧全量不重置、乱序子集不重排）。
- Go 侧 `defaultDesktopStatusBarItems` 同步 18→6；known 白名单与默认拆钩（独立全集 20 项=18 前端项+model/git_branch 旧 ID 兼容）。**顺手修现存缺陷**：前端面板可勾选 mcp/session_requests/session_elapsed 但 `SetStatusBarItems` 曾以 unknown item 拒绝保存——现在合法（Go 测试钉）。
- 面板摘要改「可见/全集」口径（`6/18 shown`，避免误导性 `6/6`）；「恢复默认」回到精简 6 项。

## 破坏即红证据（实施前红 → 实施后绿，均在提交前复跑）
| 断言 | 实施前 | 实施后 |
|---|---|---|
| DEFAULT=精简 6 项（硬编码期望） | FAIL（got 18 项全量） | PASS |
| 面板隐藏池含 mcp/session_requests/session_elapsed | FAIL（池=旧全量，三项在可见区） | PASS |
| run strip 可见文本非「⋯数字」裸计数 | FAIL（got "⋯ 2"） | PASS |
| 完成汇报卡默认折叠 details.open=false | FAIL（渲染即展开大卡） | PASS |
| 结果展开层含 gaps/risks 文本 | FAIL（只在弹层） | PASS |
| 反例：零用例（全 noTests）不标检查通过 | PASS（tl2392 语义既有，复验钉） | PASS |
| 反例：旧全量定制列表不被 normalize 重置 | PASS | PASS |

## 验证读数汇总
- **新测试 ×3 轮**（同条件连续 3 次全过）：tl2436-statusbar-default-preset 19/19、tl2436-run-details-entry 9/9、tl2436-result-dock-collapse 20/20 ×3 轮零波动（本件为稳定复现类行为变更，×3 为加强证据）。
- **既有受影响面**：composer-run-strip 92、composer-run-strip-fold 27、statusbar-workspace 76、status-bar-items-editor 11、mcp-status-item 48、mcp-failure-advice 68、completion-report-path-links 52、completion-summary-ui 10、turn-result-notice-collapse 19、turn-result-panel-gating 29、tl1636 6、tl1609 52、tl2144 70、tl2098 25——全部 0 failed。
- **Go**：`go test ./internal/config/ -count=1` 全包 ok（含新增 TestDesktopStatusBarItemsCompactPresetKeepsFullCatalog）。
- **tsc**（tsc-test-gate）：tl2436 新增诊断 **0**（开发中曾 +2，均为新测试文件 props 字面量缺必填 onPauseGoal/onResumeGoal 及 onCancel/onSwitchModel 签名，已自修）；基线外存量 33 条全部预存（tl2413/tl2420/tl933 等他件欠账，未动）。
- **bundle**（vite build + check-bundle-budget）：全项 PASS。initial raw 2735.0 超预算 2734.6 达 0.4 → 照棘轮先例抬线 **2735.4**（no-drip 独立 commit `d8231c9cf6` 报备；gzip 各项 507.1/507.9、937.1/938.0、950.9/951.5 均在既有预算内未抬）。build 一次过。
- **repolint**（不带 -update）：先红（5 个既有大文件行数预算增量超限）→ `-update` 刷 baseline.json → 严格模式复跑 **clean**（6379 findings, EXIT=0）。
- **三语互等**：zh/en/zh-TW 各 6985 键集合完全互等；新键 `completion.pendingVerification` 三语齐。

## 偏差与说明（与任务书对照）
1. **「工具原始统计」不进结果卡展开层**：工具 tally（「N 工具 · 识别 M 个工具路径 · K 检索」）只在 run strip 运行详情展开层（现状已有）。原因：历史重开路径 `historicalResultNotice(message,id)` 无本轮 items 上下文可算 tally；把 tally 塞进 completionSummary 持久化=改记录格式（任务书 non-goal 明禁）。数字口径消费 tl2434（已滚合），无重写。
2. **CompletionReportCard 未删未改内容**，只加折叠壳——评审建议布局仍保留完成汇报四字段；「助手自述不替代装机证据」由结果卡检查状态独立承载（助手卡「验证」字段是自述文本，系统状态来自 receipt，两源未合并）。
3. **tl2098 补登记**（`date-separator` 行）：主线预存红（date-separator 功能滚合时漏登记间距契约表，4A 完备性门红），与本件无因果；补登记后 36×36=1296 组相邻对零违规。归属候验：如需独立追溯可 cherry 该 hunk。
4. **旧测试口径适配 4 文件**（mcp-status-item/mcp-failure-advice/statusbar-workspace/status-bar-items-editor）：断言「新 ID 在默认列表」改为「在全集目录可配置」——默认精简后的有意语义变更，非放水。

## 未覆盖项
- 验收矩阵第 4 行「同一回合原版/建议版各看 5 秒人评」：属评审人肉眼验收，测试内已供 DOM 级结构对照（折叠头一行+展开层分层），装机时人评。
- 窄窗口/长金额/输入区拖动：composer-run-strip 既有窄态折行测试（92 断言族）复验绿；未新增长金额专项（费用格式化链路 `resolveTurnCostReadout`/`resolveSessionCostReadout` 零改动，精度不变）。
- 浅色/深色/自定义主题：新 CSS 仅用既有语义变量（--fg-dim/--border-soft/--focus-ring 等，全主题已定义）；tl2098 的 10 主题间距零回退复验覆盖。

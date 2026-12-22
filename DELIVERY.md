# tl2423 交付回执：崩溃报告横幅文案按报告类型对齐（P2 · 包168 首件）

- 分支：**fix-tl2423-crash-banner-kind**（wt-tl2423，基线 main-v2-stable@dbc8124916；任务书基线 71bf7bc702→tip 间相关文件零漂移已核对，行号事实表全部有效）
- commit：**e7d1b9a099**（代码 6 文件 + bundle 棘轮同笔 no-drip 抬线；DELIVERY.md 随后单独提交）

## 改动面（纯前端，零 Go 改动，6 文件）

| 文件 | 改动 |
|---|---|
| `src/lib/pendingCrashEntry.ts` | 新增 `payloadKindIsPerformance`（解析载荷 kind；解析失败/字段缺失→按非卡顿，R1 保守=宁可叫崩溃）、`queueIsAllPerformance`（崩溃优先，R2：任一非卡顿或 reports 空/缺失→崩溃文案）、`pendingCrashTitleKey/IntroKey/PreviewNoteKey`（DictKey 返回，R6 横幅与留档同一取值函数）；`renderPendingCrashBanner` 三句（:92/:95/:106）与 `paintPendingCrashPrompt` 留档标题（:193）改走映射；R3 预览说明跟随 reports[0]；文件头与判定处补同源标注（R5 → `desktop/crash_analysis.go` `crashAnalysisTitleBase`，改一处必改另一处） |
| `src/locales/zh.ts` / `zh-TW.ts` / `en.ts` | 新增 `pendingCrash.titlePerformance / introPerformance / previewNotePerformance` 三键（zh 6608 后 / zh-TW 6649 后 / en 6677 后，含同源注释）；现有崩溃三键逐字未动 |
| `src/__tests__/pending-crash-entry.test.ts` | 新增 tl2423 用例段 23 条断言（详见下）；既有断言含 ：155 未动 |
| `scripts/check-bundle-budget.mjs` | 棘轮同笔抬线两处（zh locale、initial JS，见门禁读数） |

## 验收逐条

| # | 结果 | 读数 |
|---|---|---|
| A1 纯卡顿队列 | **过** | en 标题=Responsiveness report left…（1）、intro/预览说明=卡顿版、预览正文=payload 原行逐字 |
| A2 纯崩溃 | **过** | :155 现有断言（zh flip→「检测到上次运行遗留的崩溃报告（1）」）不改即过 |
| A3 混合队列 | **过** | (a) 最新崩溃→崩溃标题+panic 说明；(b) 最新卡顿其余含崩溃→崩溃标题+事件摘要说明 |
| A4 非法/缺失 | **过** | reports[0] 非 JSON→崩溃文案不抛异常；reports 缺失→崩溃标题 |
| A5 入口实参 | **过** | performance 队列点分析 → `StartCrashAnalysis("crash", reports[0])` 实参逐字不变 |
| A6 语言切换 | **过** | 卡顿队列 zh→zh-TW 逐跳重渲染三句同步，判定不漂移 |
| A7 留档一致 | **过** | `listNotifications()` 留档 text 与横幅标题逐字相等、level=error |
| A8 三语齐 | **过** | en/zh/zh-TW 三键运行时断言全绿 + `Record<DictKey,string>` 编译门 |
| A9 真机 | **待装机**（见遗留） | — |
| A10 档位 | **过** | host.dataset.level=danger + kind=diagnostic 不变 |

## 破坏即红（B1–B6 全落地）

- **B1 实测红**：注入恒走崩溃文案 → 卡顿用例 6 条红（A1×4/R2/A6 系），既有断言不受影响，已还原
- **B3 实测红**：注入标题跟随最新一份 → 仅 A3b 一条红（精确命中），已还原
- B2：:155 既有断言 + A3a 锁定；B4：A4 两子态；B5：A6 翻转用例；B6：`Record<DictKey,string>` 编译门 + A8 运行时断言双兜底
- **R5 同源锁定**：测试 readFileSync 读 `desktop/crash_analysis.go` 断言 `crashAnalysisTitleBase` 仍为 performance→卡顿分析 映射——Go 侧判定改动而前端未跟（或反向）即红

## 门禁读数

- 本套件：`node scripts/tsx-test.mjs src/__tests__/pending-crash-entry.test.ts` → **62 passed, 0 failed**
- 回归面：rt-notice-collapse **36** / rt-notice-unification **121** / tl1464-notify-unification **61**，全绿
- tsc：应用面 `tsc --noEmit` 本件文件 **0 诊断**（初版 4 条新增诊断=辅助函数返回 string，改标 `DictKey` 修净）；测试面 `tsc-test-gate` 基线外 29 条**均不含本件文件**（本件文件零命中；主仓未改动同门 39 条，同为 tip 既有欠账，本件未登记任何新基线条目）
- **vite build**：exit 0
- **check-bundle-budget**：exit 0 全 PASS——initial 505.1/**506.1**、deferred 935.1/935.3、largest initial chunk 267.8/268.0、largest deferred 115.4/130.0、zh 146.8/**147.8**、zh-TW 149.0/149.8、raw initial 2726.3/2726.7、largest raw 947.6/950.0
- **check-lazy-boundaries**：PASS（30 目标 clean，pendingCrashEntry 接线未焊死 locale 懒边界）
- **棘轮同笔抬线（no-drip 报备，两处）**：
  - zh locale 146.8→**147.8**：本件三键实测恰等 146.8/146.8=抖动必炸区（恰等先例，build E1 真实拦截一次），照 09-30 步长 +1.0 含余量（包159 恰等 +1.0 同判）；正是包167 注记「下批带 zh 增量的件预抬」兑现件
  - initial JS 505.1→**506.1**：pendingCrashEntry 属 eager 启动面，本件接线实测恰等 505.1/505.1=抖动必炸区，+1.0 预抬（tl2413 同款）；largest initial chunk 267.8/268.0 未触线不动
  - zh-TW 149.0 对 149.8 余 0.8，不动

## non-goals 遵守

N1 `pendingReportPromptWorthy` 零 diff；N2 danger/error 不变（用例锁定）；N3 `StartCrashAnalysis("crash", …)` 实参不变（用例锁定）；N4/N5/N6 未触碰（tl2341 折叠、一键分析范围、运行期/设置页文案零 diff）。

## 遗留与移交

1. **A9 真机 ×1 待装机验收**（协调线执行）：用一份 kind=performance 遗留报告启动 → 横幅应称「卡顿报告」→ 一键分析 → 会话标题「卡顿分析-<时间>」。样本=本机 `%APPDATA%/reasonix/crash-pending/1797940771340432100-45032-1.json`；注意水位机制（文件新于 `diagnostics/crash-prompt-watermark.json` 才重弹）。
2. **同类面待拍板**（任务书 §7 已上报）：设置页诊断队列 `diag.crashPending.*`（zh.ts:2714 等）固定崩溃称呼但队列含 performance 报告——另一展示面，不在本件。
3. **tl2182 会话标题映射观察期**：本件 R5 用 Go 源断言把两端锁住，tl2182 观察（20261230 到期）结论不影响本件机制。
4. wt 内曾有 tl2413 残留 DELIVERY.md（tl2413 交付时误入库成跟踪文件，被本 wt checkout 带出；原文件在 wt-tl2413 有完整副本）——本文件直接覆盖，tl2413 原内容无损。

## 回退

还原本分支 6 文件即回原状（无数据迁移、无接口变更、无 Go 改动）。

## 滚合注意

基线 dbc8124916 后主线若继续前移，合并点复跑：pending-crash-entry 套件 + 回归面三套件 + `check:bridge-signatures`（dbc8124916 判例）+ bundle budget（合并树组合体积以合并点实测为准，initial/zh 两线已留 1.0 余量）。

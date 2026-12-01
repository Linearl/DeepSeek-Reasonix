# TPS 读数双口径呈现契约（tl1911）

- 立项：tl1911（TPS-A 口径统一 + 精度标注），2026-12-01
- 证据底本：工作区 `docs/reasonix/report/TPS显示点全量盘点-口径与算法-20261201.md`（7 显示点 / 5 套口径全景）
- 竞品对照：better-er/dsh-live-token-stats（DeepSeek 生态插件，估算带 `~`、结算后 usage 校准、估算/实际/偏差% 三字段对账）
- 下游引用：tl1912（TPS-C 子代理接线）、tl1913（TPS-B 估算算法升级）、tl1914（TPS-D 压缩卡对账）——三件的呈现面一律遵循本契约
- 非目标：不引入 tokenizer（归 TPS-B）；不改①状态栏与⑤探测的真值算法；子代理⑥⑦接线与压缩卡对账 UI 分别归 C/D

---

## 一、背景：为什么是双口径

provider 的 usage **只在流结束时**给出 completion tokens（`internal/provider/openai/openai.go` / `anthropic.go` 的流末聚合），流式过程中没有逐 token 增量。因此「过程实时速率」与「区间结算速率」在结构上就是两个口径，不是冗余：

| 口径 | 何时可得 | 数据源 | 用途 |
|---|---|---|---|
| **过程估算** | 流式中（每 chunk） | 本地字符数 ÷ 折算比 | 实时速度（「正在生成有多快」） |
| **区间真值** | 请求结束（usage 到达） | provider 报告 | 结算口径（唯一权威） |

## 二、呈现契约四条（本文档核心）

### C1 估算带 `~`，真值不带

- **速率族读数**（`tokens/s` / `tok/s` / `t/s`）：估算值一律前缀 `~`（如 `~53 tokens/s`），真值一律裸值（如 `48 tok/s`）。用符号区分精度，不靠文案解释。选 `~` 而非 `≈`：与子代理读数⑥⑦既有形态（`~N tok/s`）及竞品 dsh 一致，且单字符不挤读数行。
- **TPS 显示面上的 token 计数腿**（run-strip/压缩读数的 `{tokens}` 腿）：参与估算（流中含 ÷4 折算尾巴）时同样带 `~`；纯真值时不带。
- **真值判定**：只有 provider usage 校准过的数字才允许裸值呈现。禁止把估算冒充真值。

### C2 结算后 usage 校准

- 流中显示估算 `~N`；该请求的 usage 到达后，读数切换为真值 `N`（run-strip 的既有机制：`turnDoneAt` 后分子切换为 provider 真值差、`turnArgChars` 清零防双计；状态栏 `lastRequestTps` 走 usage 事件线）。
- 校准必然不可得的场合（如压缩卡：压缩 usage 当前不上卡），**永久**保持 `~` 估算面，不假装真值——TPS-D 若取到 usage 才允许在该面落地真值态。

### C3 详情可对账（估算 / 实际 / 偏差%）

- 承载对账的详情面（TPS-D 的压缩卡 hover 详情区，及后续扩展详情区）呈现三字段：`估算 ~N / 实际 M / 偏差 P%`，偏差 = `Math.round((est - actual) / actual * 100)`，带正负号（如 `+8%` / `-12%` / `0%`，正=估高、负=估低）；统一由前端 `lib/tokenEstimate.ts` 的 `computeEstimateReconciliation(estimated, actual)` 计算，避免各面各自实现取整/符号分叉。
- 对账字段只在「估算 > 0 且实际 > 0」时渲染；实际不可得时明确降级为仅估算（C2 的诚实原则），不渲染空的「实际」腿。
- 估算算法升级（TPS-B）后，对账数字是验收「中文场景偏差显著小于 ÷4」的量化证据链，格式不变。

### C3 附则：符号族边界（防误伤既有面）

- token/费用计数芯片（session_tokens / turn_tokens / cost 等）沿用既有 `≈` 估算标注族（tl1729 双面同源钉），**不在**本契约改造范围；本契约的 `~` 只约束 TPS 速率读数族与其所在显示面的 token 计数腿。
- 两族并存是有意为之：`≈` = 计数估算（历史族），`~` = 速率/流式读数估算（本契约族）。若未来统一符号，须单独立项过 tl1729 同源测试族回归，不随 TPS 件顺带改。

## 三、双密度估算唯一真相源（tl1911 收口 → tl1913 升级）

估算算法由 tl1911 收口为单点维护，tl1913（TPS-B 一级）由 ÷4 升级为**双密度字符折算**（ASCII `0.3` / CJK `0.6` token/char，逐段保留未取整值累加，展示时统一取整，零依赖零资产）：

| 侧 | 唯一符号 | 位置 |
|---|---|---|
| 前端 | `ASCII_TOKENS_PER_CHAR = 0.3` / `CJK_TOKENS_PER_CHAR = 0.6` + `isCJKCodePoint()` + `estimateRawTokensFromText()` / `estimateTokensFromText()` / `estimateTokensFromChars()` + `computeEstimateReconciliation()` | `desktop/frontend/src/lib/tokenEstimate.ts` |
| Go（压缩 meter） | `compactionLiveASCIITokensPerChar = 0.3` / `compactionLiveCJKTokensPerChar = 0.6` + `isCJKCodePoint()` + `estimateLiveTokensFromCounts()` / `estimateLiveTokensFromText()` | `internal/agent/compact_live.go` |

- 前端全部流式估算点（Composer run-strip、useController 回合收尾快照）只允许经 `lib/tokenEstimate.ts` 调用，禁止再写裸 `/ 4` 或内联系数。
- Go 压缩 meter 只经 `compactionLiveASCIITokensPerChar` / `compactionLiveCJKTokensPerChar` 引用，按 chunk 累加 `(asciiRunes, cjkRunes)` 整数计数（零浮点漂移、保留未取整和）。
- **工具调用偏差口径（tl1913 对齐 dsh-live-token-stats）**：服务端官方计费模板在工具调用时会额外计入模板与 call id 开销（竞品实测单工具约 +40~60 token、双工具约 +70~80 token）。前端 ② run-strip 通过 `turnArgChars` 将流式工具参数计入分子（不伪造模板开销），并在 `composer.runStripEstimateHint`（② run-strip 与 ③ 上下文环 popover 悬停提示）明示该偏差；请求结束后由 provider usage 实际值校准。
- **跨端漂移防线（破坏即红对偶钉）**：
  - Go 测试读前端 `tokenEstimate.ts` 抽取 `ASCII_TOKENS_PER_CHAR`、`CJK_TOKENS_PER_CHAR` 与 `isCJKCodePoint` 范围，与 Go 侧比对（`internal/agent/compact_live_test.go`）；
  - 前端测试读 `compact_live.go` 抽取 Go 常量与 CJK 范围，与前端比对（`desktop/frontend/src/__tests__/tl1911-tps-dual-caliber.test.ts`）。
  - 任一侧单独改值，另一侧测试立即红——未来换算法时两侧同改才可能全绿。
- 其他语义不同的 ÷4 点（计费遥测 `run_usage.go`/`agent.go estimateTokensFromBytes`、缓存画像 `cache_shape.go`、置顶文件 `pinned_files.go` 等）是**计费/预算**口径，非显示读数口径，不并入本真相源。

## 四、7 显示点的契约落点（全量扫查结论）

| # | 显示点 | 口径 | 契约落点 |
|---|---|---|---|
| ① | 状态栏 turn_tps | 真值（usage 线）/ 估算回退 | 真值裸值；回退（`lastTurnOutputEstimated` 或 `usage?.estimated`）带 `~`；title 注明双口径 |
| ② | run-strip（输入框下） | 在飞估算 / 结算真值 | 在飞 `~tokens · ~tps`；结算后无 `~`（除非 `lastTurnOutputEstimated`） |
| ③ | 上下文环 popover | 同②透传 | 同②（同一 `runMetrics` 对象，无独立算法） |
| ④ | 压缩卡（liveReadout + 500ms 前 tokens 降级腿 + hover 指标） | 纯估算（chars÷4，usage 不上卡） | 模板级 `~`：`~{tokens} tokens · ~{tps} tokens/s`、`~{tokens} tokens`、`~{n} tokens/s`、`~{n} tokens`；真值行（释放量/摘要输入）不带 |
| ⑤ | provider 探测 | 真值（实测 output tokens） | 裸值，不变 |
| ⑥ | 子代理工具卡 | 估算（TPS-C 接线） | 既有 `~N tok/s` 形态即契约形态 |
| ⑦ | 状态栏任务表 popover | 估算（TPS-C 接线） | 同⑥ |

## 五、三语文案口径

- 术语统一：**估算**（estimate）vs **实际**（actual）。禁用「精确值/真实值/准确值」等与「实际」混用的词。
- `composer.runStripEstimateHint`（三语）改写为契约表述：`~` 前缀 = 流式估算（字符折算），请求结束后以实际用量校准；无 `~` = 实际值。
- `status.tpsTitle`（三语）补一句双口径说明（`~` 前缀表示估算）。
- 压缩卡模板（`compaction.liveReadout` / `metricsTpsValue` / `metricsTokensValue`）在模板内携带 `~`——这三个面的数值恒为估算，符号属模板而非运行时拼接。

## 六、验收矩阵（tl1911）

| # | 验收项 | 钉 |
|---|---|---|
| A1 | ÷4 单点：前端无裸 `/ 4` 估算点（run-strip + 回合收尾快照） | `tokenEstimate.ts` 唯一入口；`compact_live_test.go` + `tl1911` 前端测试双向镜像钉 |
| A2 | 跨端漂移即红 | 单改任一侧常量，对侧镜像测试失败 |
| A3 | 在飞 run-strip/上下文环带 `~`，结算真值不带 | composer-run-strip 测试（`~10 tokens/s` / 结算 `104 tokens` 无前缀） |
| A4 | 状态栏估算回退带 `~`、usage 真值不带 | statusbar-workspace 测试（`~20 t/s` / `20 t/s` / `35 t/s`） |
| A5 | 压缩卡三处模板带 `~`、真值行（释放量/摘要输入）不带 | task973/task1559 精确串钉 + tl1689 键面钉 |
| A6 | 三语键齐备且术语统一 | tl1911 三语断言 + 既有三语键检查 |
| A7 | 既有门禁绿 | tsc 0、tsc-test-gate 基线外 0、改动面测试族全绿、check-comment-leak、check-docs-links |

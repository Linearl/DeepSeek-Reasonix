# 成本/费用双层精度与单源呈现契约（tl1922 / Cost-A）

- 立项：tl1922（Cost-A 成本口径统一批：契约 + `costReadout.ts` 收口 + `EntriesBySource` 解脱钩 + 混币分组 + 2027 法定节假日表），2026-12-02
- 证据底本：工作区 `docs/reasonix/issues/reports/tl1915-成本费用口径族盘点与统一建议-20261201.md`（13 显示点 / 12 项不一致全景）
- 方法论对照：`docs/superpowers/specs/2026-12-01-tps-dual-caliber-contract.md`（TPS-A 四层契约结构）
- 非目标：不改单价表内容本身；不接入 provider 账单 API；不动 DeepSeek Balance 通道；不改动 TPS 速率族（`~`）。

---

## 一、呈现契约五条（Cost-A 核心）

### K1 真实度与 `≈` 符号契约

1. **Provider 官方实时读数**（钱包余额 `Balance`，及未来若接入 provider API 实报实扣金额 `quote.estimated === false`）：**永不带 `≈`**（裸值，如 `¥110.00`）。
2. **本地价表估算费用**（所有由本地价表 `CostQuote` 或标量算出的会话费用、单轮费用、分来源费用，无论 token 是否实报）：**一律带 `≈` 前缀**（如 `≈¥0.0042`、`≈$1.25`）。
3. **Token 同时为估算态（流中断等 `usage.estimated === true` / `context.estimated === true`）**：保持单 `≈`（绝不叠 `≈≈`），在 tooltip / 详情口径行叠加提示「用量与费用均为估算」。
4. **与 TPS 族的符号族边界**：速率族保持 `~`（`~53 tok/s`），费用/计数族保持 `≈`（`≈¥0.0042`），两族互不踩踏。

### K2 精度、零态与空态契约

1. **统一金额精度**：全桌面费用面（含状态栏 `turn_cost`，撤销 `fractionDigits: 2` 截断特例）统一走唯一规则：`0 < amount < 1` 固定 **4 位小数**，`amount >= 1` 固定 **2 位小数**；所有调用点显式传 `locale`。
2. **权威零态（重置归零 / `partial_priced` 总额为 0）**：固定 **2 位小数裸零（不带 `≈`）**，如 `¥0.00` / `$0.00`；后端 `resetZeroCostQuote` 沿用当前会话/显式显示币种（缺省落 `CNY`）。
3. **空态 / 不可估算（`unavailable` / 无费用记录）**：
   - 窄槽（状态栏芯片）统一 `-`；
   - 详槽（右侧概览 / 圆环弹层）统一「费用不可估算」；
   - Tab 悬停卡在权威归零、空态或 `unavailable` 时隐藏费用行；
   - 严禁在任何槽位泄漏混币前/异常前的旧标量；
   - `turn_cost` 零调用时状态栏渲染 `-`、圆环隐藏整行，不再渲染伪零 `¥0.00`。

### K3 前端唯一投影真相源（`costReadout.ts`）

- 前端全部桌面费用面（状态栏会话费/本次费、右侧概览会话费/悬停明细/按来源、圆环弹层会话费/本次费、Tab 悬停卡会话费）统一经 `desktop/frontend/src/lib/costReadout.ts` 的三个纯函数投影：
  - `resolveSessionCostReadout(input, t, locale)`
  - `resolveTurnCostReadout(input, t, locale)`
  - `resolveSourceCostReadout(input, t, locale)`
- **单时钟收口（补齐 `tl1729` 两处漏改）**：
  - `ContextWindowRing` 会话费用改消费 runtime props `context`，重置费用后同时触发 `loadInfo(true)` 与 `refreshContextForTab(tabId)`；
  - `TabHoverCard` 透传完整 `sessionCostQuote` / `sessionCostComplete` / `estimated` 与 `locale`；
  - `useController.ts` 在 `case "context"` 允许权威零态与 `bucketed`/`unavailable` 覆写清零旧 `s.sessionCost`；
  - 移除 `ContextPanel` 用单次 `usage.costQuote` 兜底会话费用的越界回落。

### K4 混币分组与分来源同源契约（Cost-B）

1. **混币（`bucketed`）**：详槽统一 `多币种 ≈$0.0123 + ¥0.8500`，窄槽（状态栏）统一 `≈$0.0123 + ¥0.8500`；旧宿主无 `originalTotals` 时回退 `多币种`。
2. **分来源明细（`Sources`）**：Go 后端不再手工 `float64` 累加 `src.SessionCost` 或存货币符号，直接复用 `CostLedger.EntriesBySource()`（`internal/billing/ledger.go`）按当前显示币种调 `billing.AggregateQuotes`，保证 ISO 币种码、显式切币与钱包提示联动、混币分桶、且分来源之和严格等于会话总额。
3. **单轮费用（`turnCost`）**：前端 `useController` 通过 `accumulateTurnCost` 按 ISO 币种分桶累计 `turnCostByCurrency`，彻底杜绝单轮跨币种 `float64` 直加。

### K5 可对账性披露与 2027 节假日表（Cost-D）

1. 右侧概览 `session-cost-popover` 详情区增补口径披露：「按本地价表与请求完成时刻估算，非供应商实扣账单」。
2. `internal/billing/catalog.go` 补录 2027 法定节假日（国办发明电〔2026〕10 号，2026-11-05 发布）：元旦 1/1、春节 2/5-2/9（除夕至初四）、清明 4/5、劳动 5/1、端午 6/9、中秋 9/15、国庆 10/1-10/3；调休补班日（1/31、2/14、5/8、9/26、10/9）不得标入假日表。

---

## 二、验收矩阵（tl1922）

| # | 验收项 | 钉 |
|---|---|---|
| A1 | 生产态（`quote.estimated: true, context.estimated: false`）下状态栏 / 右侧概览 / 圆环弹层 / Tab 悬停卡四面逐字符一致带 `≈` | `tl1922-cost-readout-contract.test.tsx` + `tl1729-session-cost-single-source.test.tsx` |
| A2 | 重置归零四面一致：状态栏 `¥0.00` 裸零 / 右侧概览 `¥0.00` 裸零 / 圆环同步 `¥0.00` 裸零 / Tab 悬停行消失；USD 会话归 `$0.00` | `tl1922-cost-readout-contract.test.tsx` + `desktop/session_cost_reset_test.go` |
| A3 | 单轮费用 `<1` 4 位小数带 `≈`、零调用呈 `-`（不伪零）、单轮混币 USD+CNY 分组展示不直加 | `tl1922-cost-readout-contract.test.tsx` + `statusbar-workspace.test.tsx` |
| A4 | 分来源费用复用 `EntriesBySource()`，切币/钱包提示与总额联动、存 ISO 码、混币不直加 | `desktop/tabs_telemetry_test.go` |
| A5 | 2027-01-01 等法定假日走低峰 1×、普通工作日 2027-01-04 走高峰 2×、5 个补班日不进假日表且周末 1× | `internal/billing/catalog_test.go` |
| A6 | 门禁全绿：`go test ./internal/billing/...`、`desktop` 计费测试族、前端测试族、`check-all-parallel`（class-contract / reachability-freeze / bridge-json-tags / color-ratchet）、`tsc` + `tsc-test-gate` | CI & 本地全量读数 |

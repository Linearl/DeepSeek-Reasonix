# DELIVERY — tl2432 缓存调优从保存到生效全程可核验，区分回放设置与内存预算

分支 `fix-tl2432-cache-tuning-verify`（基线 = main-v2-stable tip `bf68574e50`；任务书行号基线 `e25ce9dc7c` → tip 对本件相关文件零 diff，行号基线有效）。

## 分段 commit

| 件 | sha | 内容 |
|---|---|---|
| ① Go | `51ef7e72c5` | DesktopStartupSettings 补填 Task161 预算四字段 + 随件 Go 读回测试 |
| ② 接线 | `fab1539127` | applyCacheTuningFromSettings 真实桌面入口 + types.ts 四字段 + 启动日志行 |
| ③ 抬线 | `fcf19ef141` | bundle initial raw 2728.2→2731.8（no-drip 独立报备） |
| ④ UI | `9747d192f7` | 状态徽章 + MiB + 0=默认24 三语 + 删卡尾重启提示 |
| ⑤ 测试 | `cfa0194e43` | 行为套件 60 断言 + UI/三语互等 33 断言 |

## 破损现场（实况核对，与任务书口径一致）

- `app-runtime/useDesktopPreferences.ts`（唯一推送三项预算处）**零生产调用**——只有测试引用；`reachability-baseline.json` 第 58 行钉着该文件。tl2432 未复用它，也未为其挂载旧钩子。
- 缺口是**双断**：Go 侧 `DesktopStartupSettingsView` 的 Task161 字段（views.go 1018–1022「Applied by the frontend on startup」）声明了但任何加载路径不填；前端真实入口（`App.tsx applyDesktopPreferences`，启动同步与设置保存的唯一汇合点）不读不推。`internal/config/edit.go` 的 `SetTranscriptCacheTuning` 注释「Go is storage-only: the frontend applies them to resourceBudgets on boot」——启动应用本来就是约定，从未落地。
- tl2311 资产（版本化快照 `currentResourceBudgetSnapshot`、`applyBudgetSnapshot` 乱序拒绝、原地收缩）**原样复用**，未重复建设。

## 交付三条逐条读数

### 交付1 实际桌面入口复现（逐项记录）

- **持久化值**：`[desktop] experimental_cache_tuning / max_cached_tabs / history_body_budget_mb / markdown_budget_mb` + `[agent] experimental_active_tab_resident`。
- **启动响应**：`DesktopStartupSettings`（`desktop/settings_app.go` 补填段，本件新增 4 行填充）→ `applyDesktopPreferences`（App.tsx 启动 effect）→ `applyCacheTuningFromSettings`（`src/lib/cacheTuningEntry.ts`）→ store 实例。
- **更新事件**：设置页 apply（`SettingsPanel runApply`：写 setter → reload → onChanged）→ `applyDesktopPreferences(settings)`（App.tsx onChanged 分支）→ 同一入口函数。保存链天然带读回确认（reload 失败 → runApply catch → setErr，不调 applyDesktopPreferences）。
- **快照版本**：`resourceBudgets.snapshotVersion` 单调，仅实际变化时 +1；`applyBudgetSnapshot` 拒绝 version ≤ 已应用值。
- **缓存实例上限**：`TranscriptStore.stats().maxResidentSessions / bodyBudgetBytes / markdownBudgetBytes / budgetVersion`（测试全程断言实例而非模块常量）。

### 交付2 设置页状态标注

- 四态徽章（`TuningStatusBadge`，行级）：**使用中**（绿；`cacheTuningAppliedState` 读 `effective*` 生效值比对保存值——tl2311 单一真相源，接线索开时自动退回「已保存」，UI 不为断链说谎）/ **已保存**（neutral；title 注明开关关期间用默认值）/ **尚未确认…**（黄；写盘+读回在飞）/ **保存失败**（红；`applyTuning` 从 apply 返回值落态，失败永不报已应用）。文字承载语义+色点辅助+`role="status"`，不只靠颜色。
- **MiB**：正文/渲染两处 `<span>MiB</span>`；hint 同步（192MB→192 MiB 等）。
- **开关关闭保留自定义值、实际用默认值**：Go 测试（关后读回 20/512/512 保留）+ 行为测试（实例 24/192/256）。接线在入口函数内做显式归零（`{0,0,0}`），不依赖开关判断遗漏。
- **驻留上限 0 = 恢复默认 24**：按现有预算函数语义（tl2311 commit `4832e78d49` 明确「覆盖值 0 重置语义」为修复，非新决定）；查无相反的有效产品决定，故直接调整 locale——「0 = 不限制」（zh/en）与「0 = 不限制」（zh-TW）三语改为「0 = 恢复默认 24」，徽章特例文案「使用中 · 默认 24」。

### 交付3 分开读回与重启提示

- **活跃会话驻留策略**：`experimentalActiveTabResident`（boot 快照本就含读回 settings_app.go:156）→ `setResidentPolicy` 免重启翻转；独立开关，不门控预算推送（测试 §7：仅切驻留时预算停默认）。
- **回放缓存容量**：`sessionGraphCacheCapacity`（Settings 视图报有效值 0-in-file→3）——**本件未改其链路**：启动推送（`app_lifecycle.go:281`）与保存即推送（`binds_settings.go:1274`，task 196fix2 契约）均为既有正确路径，行上各读各键各写各 setter，徽章按「保存成功即使用中」渲染。
- **重启提示只在确需项**：接线后本卡全部项目（开关、三项预算、活跃驻留、回放缓存）保存即生效 → 卡尾整行「⚠️ 修改后需重启」删除，`settings.cacheTuning.restartHint` 键三语同删（残余引用零）；`dagCacheHint` 保留「写入即生效，无需重启」——回放不再被卡尾提示误导。旧死钩子时代的「重启后生效」文案（cacheTuningHint/inactiveHint）同步改为「立即生效，无需重启」。

## 验收矩阵结果

| 矩阵行 | 结果 | 证据 |
|---|---|---|
| 关闭调优并保存 20/512/512，冷启动与切换开关 | **过** | 行为套件 §3 ×3 轮：开→实例 20/512MiB/512MiB，关→24/192MiB/256MiB，再开→20（无重启）；Go 测试读回（调优形态/关闭保值/缺省零值）。切换生效时机=保存链 onChanged 即时；冷启动=boot 快照即生效。淘汰行为=§5 跨上限驱逐 |
| 运行中调小，驻留 20→0，连续保存并倒序送达 | **过** | §4：归零恢复 24、version 单调 bump、旧版本推送被拒且 24 保持；§5：三会话跨上限（1 pinned+2 evictable，上限 1）逐最旧独立会话，当前页 pin 存活+投影完整，markdown pin 选区存活；§6：2048 MiB=2147483648 正值 |
| 读回失败、字段缺省、仅切活跃驻留、回放 3→4 后重读失败 | **过** | 源码钉（boot catch 路径零推送调用——失败不报已应用）；§7 缺省（undefined）不动上限且不 bump 版本、明确归零恢复默认；仅切驻留预算停默认；UI 测试失败徽章永不落「已保存」；回放行免重启不挂重启提示 |

**反例（破坏即红）**：注释掉 App.tsx 的 `applyCacheTuningFromSettings(settings)` 调用 → `FAIL source pin: the real entry pushes the tuning snapshot`（59 passed, 1 FAILED）→ 恢复调用 → 60 passed。反例对偶也进了套件（§2：仅表单回显零调用时实例必须不变；接线后同快照必须推动实例）。

## 交付检查读数

- 行为套件 `tl2432-cache-tuning-entry.test.ts`：**60 passed**（时序类开关切换内含同路径 ×3 轮）；跑法 `node scripts/tsx-test.mjs`（自带 locale/CSS stub）。
- UI/三语套件 `tl2432-cache-tuning-ui.test.ts`：**33 passed**；三语 cacheTuning 键集合互等（zh/en/zh-TW 差集为空），status 七键三语齐。
- 回归：`task427-lab-merge` + `resource-budget-snapshot`（tl2311）41 passed——tl2311 验收未失效。
- Go：`go test ./desktop/ -run TestDesktopStartupSettings…` ok（含既有启动设置回归）；`go run ./tools/repolint`（不带 -update）**exit 0**（两轮：Go 改动后与终跑）。
- tsc 基线外诊断：**33 条 = 干净 tip（wt-build148）同数**，归属 tl2413/tl2420 等其它在办分支存量；本件新文件引入的 2 条（TS6133 未使用变量）已当场修掉，**本件净增 0**。
- vite build ok；`check-bundle-budget.mjs` 全 PASS：initial raw **2730.8 / 2731.8 KiB**（触红 2728.2 后按棘轮先例实测+1.0 抬线，no-drip 独立 commit 件③；懒边界守卫：ExperimentalSection 徽章族与三语 status 键走 lazy chunk 不进 initial）；largest initial chunk raw 950.0 内。
- 配色：徽章走主题状态变量（--ok/--warn/--danger/--accent）+ lab-tier-badge 同形制，浅色/深色/自定义主题同源（CSS 变量机制保证；三主题肉眼核对留装机验收）。

## 环境与未覆盖项

- 环境：Windows wt-tl2432（node_modules 联接主仓 frontend）；测试均 node 直跑，无真机。
- 未覆盖（装机验收点）：①真机冷启动前后对照与三主题肉眼核对；②SettingsPanel runApply 的 DOM 级端到端（源码钉+文本断言代替——仓库无 App 级渲染测试先例，渲染整个 App 成本过高）；③「2048 MiB 换算保持正值」在装机真机上的 UI 显示（测试层面已覆盖字节换算）。
- 与观察中的 tl2311 关系：只复用其出口（`currentResourceBudgetSnapshot`/`applyBudgetSnapshot`），未改其语义；其回归套件全绿。发现旧验收失效时反馈原件——当前无失效。
- 回退：还原件②（App.tsx 调用+entry 模块）与件①（Go 填充）即恢复旧路径；用户配置（config.toml 数值与开关）全程只读不写，无需迁移。

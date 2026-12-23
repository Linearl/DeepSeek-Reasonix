# DELIVERY · tl2434 · 分清改动文件与工具记录，说明待办已结束数与折叠范围

- 分支：`fix-tl2434-turn-tally`（基线 `main-v2-stable` tip = `bf68574e50`，无漂移）
- 工作树：`github-repo/worktrees/wt-tl2434`（node_modules 联接指主仓 frontend，未 pnpm install）
- 分段 commit（各自可回退）：
  - `6394f269c4` — turnToolTally 路径段条件渲染 + 三语文案分源（退役 `transcript.tally.files`、`todo.pendingGroup` 两键）
  - `18053edaf3` — todoVisibility（todoEndedProgress / todoFocusGroupInfo / 进行中单元不折叠）+ TodoPanel（徽标「已结束 done/total」、组标题位置+数量+组数）
  - `601532b823` — 验收测试两件 + 既有 7 面断言更新 + 两处 i18n 字典冷启动竞态门 + task270 结构位定位
  - `d7b8ee3897` — bundle 预算 no-drip 抬线 2728.2→2729.7（独立报备）
- 禁止本分支自行 merge（合并由用户指定会话执行）。

## 交付范围逐条读数

1. **结果行 vs 工具统计分源**——
   - 混合样本（15 次 exec_command 无路径调用 × 部分差异 2 文件 +62 −0）：工具统计读 **「15 工具 · 0 检索」**（路径段整段省略，不含「文件/路径/改动」字样）；结果行读 **「已记录改动 2 个文件 · +62 −0 · 记录不完整」**；文件明细折叠卡头同文案（turnEditListHeader 同键）。两来源词汇面不相交（「改动」只在结果行、「工具」只在统计行）。
   - 仅读取样本：**「4 工具 · 识别 2 个工具路径 · 1 检索」**（en `identified 2 tool paths`）——路径列语义=「工具参数里识别到的路径」，非改动文件数。
   - 检索列零读数保留：检索计数来自工具名白名单=完整证据，与路径列的证据缺口不同质（任务书只禁「改动零」误推）。
2. **待办进度与折叠**——徽标 **「已结束 5/8」**（终止态口径=completed+archived+abandoned，验收第 3 行序列实测）；首组 **「已结束 1 项」**、尾组 **「后面还有 4 项」**（位置+数量，不按状态命名）；子树组标题 **「后面还有 2 项 · 1 组」/「已结束 3 项 · 2 组」**（items 计子树成员、units=折叠行数、subtreeUnits>0 才附组数）。
3. **窗口与顺序**——当前项+向后两项不变（TODO_FOCUS_LOOKAHEAD=2 未动）；展开后八项原序可达（jsdom 断言全八项按原始顺序出现）；纯层新增保证：含 in_progress 成员的单元永不折叠进组（退化批次防御）。
4. **四种呈现**——实时（TodoPanel）与历史/封存（TodoDockEmptyState→同一 TodoTree 单元）同一组标题同一焦点窗（jsdom 断言「后面还有 4 项」两处一致）；展开/折叠态各有断言。回合统计历史/实时两面共用 turnTallyText 单点（tl1155 行模型断言同绿）。

## 验收矩阵结果

| 输入 | 通过条件 | 结果 |
|---|---|---|
| 15 无路径调用 + 部分差异 2 文件 +62−0；再测仅读取、完整零改动、完全无记录 | 两来源可区分；只有完整记录足以证实时才表示零；无证据不写零 | ✅ tl2434-turn-source-labels 13 断言全绿（zh+en） |
| 部分差异与未记录同回合 5 秒辨识 | 评审人能说出已记录 2 文件/统计不全/没有检查记录/找到待处理项 | ✅ 面件齐备：结果行「已记录改动 2 个文件 · 记录不完整」+ 检查行「未记录检查」（既有键）+ 徽标/尾组定位待处理项；人评走查留装机验收，演示样本=测试内 noPathCalls+partialDiff 构造器 |
| 完成/进行中/完成/待处理/完成/归档/放弃/待处理 | 已结束 5/8；首组 1 项、显示第 2–4 项、尾组 4 项仅末项待处理；展开八项原序可达 | ✅ tl2434-todo-progress-fold 纯层+jsdom 双覆盖 |
| 根任务带子树、全部结束、空列表、切回历史回合 | 区分组与项、折叠不吞进行中、文件数不替代检查结果 | ✅ 子树组数 / 全结束平铺无组头 / 空列表面板 null / 封存记录同面 / 文件数与「未记录检查」并存互不替代 |

**反例守卫（破坏即红）**：
- 混合样本统计文案出现「文件」段或「改动」→ 断言禁止（恢复「改动 0 文件」即红）；
- 折叠标题出现「待处理」→ 实时面与封存记录逐标题断言禁止（恢复「待处理 4 项」即红）；
- 部分零文件样本写「无文件净改动」或「0 个文件」→ 显式断言禁止；
- 结果行恢复「已统计」措辞 → 断言禁止。

## 门禁读数

| 门 | 结果 |
|---|---|
| 受影响测试面 ×15 | 单跑全绿；干净 ×3 终扫日志 `tmp/logs/tl2434-test-x3-clean.log` |
| `tsc --noEmit -p tsconfig.json`（app 级） | exit 0，零诊断 |
| tsc-test-gate（tsconfig.test.json） | 基线外 33 条，**全部位于非本件文件**（tl2370 21、tl2413×6、tl2420 3、refcard-inline-overlap 1——tip 上他人在飞件漂移，先在于基线；对照实验：撤本件 tracked 改动 35 条，多出 2 条=撤实现后本件新测试的 TS2305/TS2724 实验态伪影）。**本件触及文件 0 条** |
| vite build | exit 0 |
| check-bundle-budget | 抬线后全 PASS；initial raw 实测 2728.7 / 2729.7（+0.5 KiB=todoFocusGroupInfo/todoEndedProgress/条件渲染分支码量；zh/zh-TW/en 字典 chunk 与 deferred app chunks 全在各自预算内，无新 initial 依赖） |
| repolint（不带 -update） | exit 0，clean |
| 三语互等 | 类型级保证（Dict=Record<DictKey,string>，app tsc 全绿=键集一致）；新键占位符三语一致（{n}/{g}/{done}/{total}） |
| 配色/键盘/状态表达 | 纯文案+结构改动，无新颜色；状态不只靠颜色（文字状态 chip + caret + aria-expanded）；组开关为真 button 可聚焦 |

## 干净 ×3 终扫说明

首轮 ×3 扫描 R3 出现 2 条假红，根因=该轮与我做 tsc tip 对照的 `git stash push/pop` 时间窗重叠，测试跑在「新测试+旧实现」混合树上——恰是混合样本守卫设计要抓的形态，非代码偶发；单件复跑 5 连绿，另起无并发干扰的干净 ×3 终扫（见日志）。

## 事故记录：stash 交叉（已完全恢复，两树无损）

期间为验证 notice-collapse 失败用了 `git stash`/`git stash pop`；stash ref 在同仓多 worktree 间共享，并行在办的 tl2435 会话（wt-tl2435）同时刻也做了 stash 操作，造成双树改动互换（本件 10 件改动落到对方树、对方 5 件落到本树）。已按「双侧 diff 存档（`tmp/wt-swap-tl2434-tl2435/` 两 patch）→ 双侧 checkout 还原 → 交叉回贴」完全还原，归属校验通过（本树含 tl2434 标记、对方树含 CollabInboxPanel +251/−36 原量）。**教训：同仓多 worktree 各会话禁用 `git stash`（共享 ref 栈），统一走临时分支或 patch 文件。建议进 memory/细则。**

## 偏差与未覆盖项

1. **检索零读数保留**（最小变更，见交付范围 1 第三点）。
2. **「工具详情」落点**：按回合统计条（turn-actions + run strip，同 turnTallyText 单点）落位；ProcessFoldHeader 只显工具数本就不含文件列，未动。
3. **5 秒辨识（验收第 2 行）**属人评走查，机器侧提供等价面件与演示样本；装机验收用测试内混合样本构造器回放。
4. **tl2436 交接**：标签已语义化（已记录改动/记录不完整/后面还有 N 项/识别 N 个工具路径），演示数据在 `tl2434-turn-source-labels.test.ts` 顶部构造器；布局未动（Non-goal）。
5. 回退仅影响展示层，无 sidecar/历史数据迁移。

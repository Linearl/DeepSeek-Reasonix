# tl2437 交付回执 — 右侧栏窄宽度下保留八个入口的完整标签

> 注：DELIVERY.md 在 main-v2-stable 上为各件覆盖复用的回执文件，本件按惯例整文件覆盖为本件回执。

- 分支：`fix-tl2437-rail-labels`（wt=worktrees/wt-tl2437，自 main-v2-stable tip `86a8041ffc` 建树）· 20261223
- 基点 merge-base：`86a8041ffc`（20261223 棘轮合并点）；tip：`a3f2e87b4d`（领先基点 8 commits，树净——`git status --porcelain` 空）
- 目标包：包169 · 版本待定

## 分段 commit

| sha | 断点 |
|---|---|
| `c34b4daeef` | R1 样式面：窄档双层 @container ≤304px + count 徽标样式 + tab 焦点环 |
| `236bc60be8` | R1 结构面：subagents tab 数量拆 `__tab-count` 徽标 + aria-label 恒全名 |
| `cc317c2ba9` | R1 静态守护：31 断言（后随 R2 扩到 32） |
| `85c440f2a0` | R2 样式面扩展：EN 长译文换行降级提升 wrap 三档全域 + stretch |
| `1658ba7cca` | R2 静态守护扩展：32 断言 + tl2090b 等分钉兼容（flex-basis 显式复述） |
| `6b7f635d7b` | R2 DOM bench：219 断言（宽度矩阵/三语/反例复现/W4） |
| `c63ddcb3a2` | tl2090b 断言③语义精确化（等分钉只约束显式 flex-basis 块） |
| `5728ca908a` | no-drip bundle 抬线：initial raw 2734.6→2736.2（实测 2735.2） |
| `a3f2e87b4d` | repolint -update：App.tsx file-size 预算 7490→7501（净增 11 行） |

## 交付范围逐条读数

1. **按右栏容器可用宽度排版** ✓ — 三档契约（`.workbench-dock` 为 inline-size 容器查询源）：
   - ≤304px 窄档 4+4：svg 装饰图标折叠、tab 衬距 11→6、图文 gap 归零 → 文字位 246px=40.5px ≥ 两字 26px（125% 字号 32.5 亦足）；断点 304=两层全图文下限 min(base 305, theme 308)−1，305-307 全图文零截断带，无「截一刀」中间带。
   - 305-607 全图文 4+4：既有 quarter 格原样；≥608 单行 8 个：tl2090b 校准锚原样（bench W1 @608/[8]/零截断 实测通过）。
2. **数量放不下移面板标题 + 完整可访问名称与提示** ✓ — 数量从 label 文字（`任务 · 12`）拆为独立 `__tab-count` span：宽档显示、窄档 display:none；tab `aria-label`/`title` 恒挂 `subagentsTabLabel` 全名；面板标题「已结束 · N」随面板常驻（SubagentsDockPanel 源码钉+静态件 ⑤）。**说明**：mock bench 已结束目录恒空（bridgeBrowserMock 在案），大数量的 DOM 实测不可注入，数量可查性走结构级守护（aria-label 结构钉+面板标题源码钉+CSS 窄档隐藏断言），bench 断言 aria-label 存在且含功能名。
3. **八项入口、选中态、键盘顺序** ✓ — bench W4：待办选中跨 246→320→608→224→246 断点连续；焦点落 tab + `:focus-visible` outline（accent token）新增；八 tab DOM 序=概/文/改/远/待/产/参/任。
4. **极端放大或长译文降级** ✓ — 换行降级（`white-space: normal`+`overflow-wrap: anywhere`+居中）为 wrap 三档全域规则：zh 两字三档单行全放得下（26 ≤ 40.5/29/27.5）永不触发、零 zh 回归；EN 长词（References≈62px）在窄档实测换行 6/8 行数>1、在 305-607/≥608 从 ellipsis 截断升级为完整换行。**字号 125% 真实机制=WebView2 ZoomFactor**（desktop/internal/desktop/window/zoom_factor.go，CSS 布局域恒等）——bench 以 DPR 1.25 复跑 246 通过；`--global-font-scale` 无运行时写入方，合成注入形态在 608 档的截断为装机不可达已知边界（bench INFO 记录不设门）。

## 验收矩阵读数（bench/tl2437-rail-labels.mjs，219 断言 ×3 全绿）

- 宽度 224/246/264/288（窄档 4+4 零截断+svg 折叠）/312/320/607（全图文零截断）/608/660（单行 [8] 零截断），默认中文：全部完整名称直接可读；待办/任务第 5/8 位可辨 ✓；607=[4,4] 与 608=[8] 分界锐利、tab 全落 dock 边界内（无错位）零重叠（无闪动可测代理）✓；304↔305 相邻 1px 分界锐利 ✓。
- 三语 zh/zh-TW/en × 100%/125% × 246/320/608：零截断零重叠零 page error ✓；可访问名完整（aria-label 显式或文字隐式）✓；count 窄档隐藏 ✓；EN 降级布局已记录（窄档换行触发、其余档换行完整）✓。
- 拖动跨断点+主题+大额费用：选中态连续 ✓；default/light/dark ×246 标签完整恒定 ✓；概览读数 47 元素零横向裁切（tl2344 长金额回归，sample ≈¥0.1287/87.0%）✓。
- 反例（任务书要求断言必须能失败）：反例A 仅保留图标→label 隐藏 8/8 复现；反例B 还原 246 全图文（衬 22+svg 14+gap 6→文字位≈10.5px）→truncated 8/8 复现；测量管线区分「文字被切」（svg 可见+truncated）与「图标折叠」（svg display none）两形态 ✓。

## 门禁读数

| 门 | 结果 |
|---|---|
| 静态守护 tl2437 | 32 passed / 0 failed |
| DOM bench | 219 passed / 0 failed，同条件 ×3 连跑全绿（219/219/219） |
| tl2090 / tl2090b / tl1425 / subagent-panel / side-dock×3 / right-dock-mode / side-files / context-metrics | 全绿（0 failed；tl2090b 断言③按 c63ddcb3a2 语义精确化后通过） |
| tsc-test-gate | 本件基线外新增 **0**（gate 计 33 条全为存量；主线同门 39 条在案，工作树状态不同不可直比） |
| vite build + check-bundle-budget | exit 0；initial raw 2735.2/2736.2（抬线 +1.6=实测+1.0 棘轮先例）；initial gzip 506.9/507.9、deferred 936.9/938.0、largest raw 950.4/951.5 全绿 |
| repolint 严格模式（不带 -update） | exit 0（clean: 6379 baselined / 82 desktop-exempt / 1 procenum-exempt）；-update 抬线仅 App.tsx file-size 7490→7501（本件净增 11 行，独立 commit a3f2e87b4d） |
| 三语互等 | 八入口键 zh/zh-TW/en 键集合一致（静态件 ⑦）；本件零文案改动（只用现有键），bench W3 三语实测通过 |
| 偶发路径 | bench 曾出 zh-TW 字典懒加载偶发空测，修复（显式 waitFor）后 ×3 稳定全绿 |

## 与任务书的偏差与未覆盖项

1. **tl2090b 断言③语义精确化**（c63ddcb3a2）：tl2437 全域高度块不能带 flex 复述（同特异性源序在后会覆盖 608 档 12.5% 单行格、破坏校准锚），故旧钉「每条 wrap tab 块必须带等分 flex-basis」精确化为「显式声明处必须 25%/12.5% + 显式声明块 ≥4 存在性」。守护意图（等分只允许 25%/12.5%）不变。
2. **大数量后缀 DOM 实测不可达**（mock 已结束目录恒空），走结构级守护；装机初验建议补一眼「任务 · N 窄档隐藏+面板标题计数」真机形态。
3. **合成字号形态在 608 档的截断**为装机不可达边界（真实 125% 走 ZoomFactor、CSS 域恒等），bench INFO 记录不设门；若未来 `--global-font-scale` 接线运行时，需重开该档降级设计。
4. 环境说明：bench playwright 1.66 需 chromium 1259 未装，用本地 chromium-1255 经 `REASONIX_PLAYWRIGHT_CHROMIUM` 兜底（bench 内置该环境变量通道）；vite build 产物已生成于 dist/。

## Non-goals 合规

不重命名不删功能（键与面板标题原样）；不强制加宽整栏（窄档收的是 tab 内部空间）；不改会话指标计算（tl2344 只做回归读数）；配色全走主题 token（--fg-faint/--accent 等），浅/深/默认三态实测恒定。

# tl2439 交付回执：信箱先读后管，收起维护操作并保留筛选与阅读位置

> 注：DELIVERY.md 在 main-v2-stable 上为各件覆盖复用的回执文件，本件按惯例整文件覆盖为本件回执。

- 工作树：`github-repo/worktrees/wt-tl2439`（分支 `fix-tl2439-inbox-read-first`，自 main-v2-stable tip `86a8041ffc` 创建）· 20261223
- merge-base：`86a8041ffc`（= 滚合时主线 tip）
- 任务书：tl2439（P2，评审清单第 8 项，随包 169 · 版本日期待定）
- 同域衔接：tl2435（已滚合，清理四态反馈）——本件只搬控件不改其语义

## 分段 commit（断点制，各自可回退）

| sha | 段 | 内容 |
|---|---|---|
| `2f1983449a` | 段1 | 组件+CSS+三语+门禁配套（scroll-writer 白名单收编、repolint 基线随件 4 行；7 文件 +240/-97） |
| `9bdb9acdf3` | 段2 | 新破坏即红件 tl2439-inbox-read-first + 既有五件适配折叠壳（6 文件 +475/-9） |
| 段3 | 回执 | 本文件（DELIVERY.md 覆盖式） |

树净自证：段3 提交后 `git status --porcelain` 为空（`node_modules` 联接与 `wailsjs` 生成物均 gitignored，不入库）。

## 交付范围逐条读数

| 任务书条目 | 落点与证据 |
|---|---|
| ① 信件页优先显示信件、审批/提及和常用筛选；列表/对话链/派发记录都有入口 | 维护行整体迁出头部之后；读序 = 视图工具条（List/Chains/Dispatches）→ 五桶（含审批/提及）→ 排序 → 发信方/收信方 combobox + 显示已隐藏 → 信件。测试行①逐项断言（审批桶查询带桶参、审批状态行随桶出现、chains/dispatch 各自可达）。 |
| ① 保留期、条件、立即清理、全库清空收进原面板「管理信箱」 | `CollabInboxPanel.tsx`：原任务716② 维护行 JSX 原样迁入 `manageOpen &&` 条件区（filters 之后、列表之前），控件与行为零改动只搬家；`__maint` 类名保留钉住样式与既有查询面。 |
| ② 日常阅读与维护分开；只有主动多选时展示批量操作与选择数量 | 多选复选框/全选行/浮动条本就由 `multi` 态条件渲染（未动）；本件补「明确区分已选、筛选命中与全库」：批量条三数同条（`已选 n` + `筛选命中 m` + `全库 k`；allTotal 缺席不渲染全库段，绝不拿筛选数冒充全库数）。测试行②断言三段文案互异且计数正确。 |
| ② 管理入口键盘可发现，关闭后焦点返回触发点 | 真按钮 + `aria-expanded`/`aria-controls`；区域内 Esc 收起并 `focus()` 回触发点；展开不抢焦点。测试行③：可聚焦、aria 接线、Esc 回焦、展开不抢焦点四断言。 |
| ③ 保留发信方/收信方/显示已隐藏/排序/分页及滚动锚点 | 筛选与排序全是组件状态，开合管理不触碰；测试行②：切审批桶后开合管理 → 桶 `--on` 态保持（反例红线）、审批状态行保持、排序选中段保持、显示已隐藏保持；懒加载分页（resetPaging/growPage/onPanelScroll）未动。 |
| ③ 名单刷新或目标消失时就近返回，不跳到顶 | 锚定补偿（`useLayoutEffect` 逐渲染基线）：管理区/全选行增删高度当拍同额补偿 `scrollTop`；其余高度变化（虚拟列表重测、新信到达）不介入交浏览器原生 anchoring；面板关→开不补偿。测试行②：scrollTop=300 下开关管理/进出多选/新信 refetch 全程不被重置；补偿算术以 `offsetHeight` 桩验证（展开 +240 / 收起 −240 / 近顶钳 0）。 |
| tl2435 语义不回退 | 四态反馈状态机、unknown 锁定、只读「刷新核对」、全库确数（allTotal）、失败不回显内部异常——代码零改动；tl2435 测试文件仅加「初始展开管理区」一步，断言逐条未动、全绿。 |

## 验收矩阵对照

| 任务书行 | 结果 |
|---|---|
| 从信件页找审批信、切提及与其他视图；读信路径不经过清空操作 | 过（测试行①：收起态 `__maint`/`__clearall`/`__cleannow`/保留下拉完全不在 DOM；三视图/筛选/排序/详情可达） |
| 长列表中段开关管理、进出多选、期间到达新信 | 过（测试行②：原筛选与定位保留、读写请求零增量、选择数与范围一致） |
| 键盘展开管理 + 全库确认/取消/已知失败/回执丢失 | 过（测试行③：全库二次确认用 allTotal、取消零副作用、失败 role=alert 不回显异常、unknown→只读刷新→恰 1 次删除调用） |
| 反例：默认阅读顺序仍能聚焦隐藏清空按钮 / 收起管理丢筛选 | 两反例均由 DOM 缺席与状态保持断言把守；变异取证见下 |

## 反例失败证据（破坏即红三组变异，均还原后复绿）

| 变异 | 红态断言 |
|---|---|
| A：维护区恒渲染（`{true && (`） | `① collapsed: the maintenance region is not in the DOM at all` |
| B：closeManage 复位桶（丢筛选） | `② collapsing manage keeps the bucket filter (counter-example red line)` |
| C：锚定补偿失效（`if (false)`） | `② anchor math: expanding inserts 240px above → scrollTop +240` |

环境：Windows 10.0.26300 / Node v24.3.0 / fresh wt（`node_modules` 联接主仓 frontend、`wailsjs` 由 `wails generate module` 生成，均 gitignored）。

## 测试读数

- tl2439 新件同条件连续 3 次：全绿（本件为稳定复现类，20261216 口径 ×1 即可，×3 为附带保险）。
- 关联族全绿：tl2435 / collab-inbox-panel / collab-inbox-delete / batch-dispose / failure / degraded / stale-first / task649 / tl2140 / hub-interactions / dispatch / tl2084 / tl2121 / tl2232 / task620（+tl2439 共 16 族）。
- 预存红（与本件无关）：`collab-hub-panel.test.tsx`「honest empty directory」时序竞态——暂存本件全部改动后于干净 tip 复跑同红，实锤与 tl2439 无关；另 `tsc` 33 条基线外诊断为基点同数（tl2448 回执口径）。

## 门禁读数

| 门 | 结果 |
|---|---|
| `tsc-test-gate.mjs` | 与基点 33 条逐一相同（diff 为空），零新增 |
| `check-all-parallel.mjs` | 17/17 PASS（fresh wt 先 `wails generate module` 补 gitignored 绑定；scroll-writer 白名单收编见下） |
| `vite build` | exit 0 |
| `check-bundle-budget.mjs` | 10 线全 PASS：initial gzip 506.9/507.9（同基点值）、deferred 937.4/938.0、largest deferred chunk 115.4/130.0、largest initial chunk 268.6/269.1、render-blocking CSS none、app-shell CSS 142.5/145.4、zh 147.3/147.8、zh-TW 149.5/149.8、raw 总量 2733.9/2734.6、largest initial raw 950.2/951.5（增量 0.2~0.6 KiB 级，全预算内，无抬线需要） |
| 三语互等 | collabInbox 94 键三文件集合逐一相等、零重复；新增 manageToggle / manageHint / scopeFiltered / scopeAll 四键三语齐 |
| `repolint`（clean，不带 -update） | exit 0（净增行走 `-update` 自动通道收编：CollabInboxPanel.tsx 1118→1211、collab-inbox-panel.test.tsx 403→422、repo 总量 file-size 177193→177286 / test-file-size 57293→57312，共 4 条基线行；file-size 属 essay/复杂度族，按纪律 10c 走自动通道） |
| `check-single-scroll-writer` | OK（CollabInboxPanel 按既有模式入 `ALLOWED_RAW_SCROLLTOP` 白名单并附来源注释：自身滚动面的锚定补偿写入，转写面之外独立 surface；此前该文件只读 scrollTop） |
| CSS 门 | syntax / color-ratchet（122=基线）/ z-index / display-consistency 全过；新样式全走主题 token |
| 配色三主题 | CSS 一律 token+color-mix（与 tl2435 反馈槽同法），浅/深/自定义自动跟随；人工肉眼三主题截图留装机验证线 |

## 与任务书的偏差说明

- 任务书所引行号（CollabInboxPanel.tsx:1047–1106, 1199–1245）按评估基线定位；实际主线 tip 该面板已 1918 行、tl2435 已滚合，行号漂移——以代码实况为准（清空范围说明 tl2302 版保留、四态反馈 tl2435 版保留）。
- 「只有主动多选时展示批量操作与选择数量」在现态已由 `multi` 态承载（复选框/全选/浮动条本就条件渲染），本件未重构该面，只补三数区分标注。
- 任务书「偶发路径同条件连续通过 3 次」：本件无偶发类路径（20261216 口径稳定类 ×1 即可），×3 为附带保险。

## 同机制影响面与 non-goals

- 不新开管理页面、不改信件协议/已读语义/保留规则/清空权限（non-goals 全守）；未在真实信箱执行写操作（全部内存 fake bindings）。
- 同机制（阅读路径上方 UI 块增删推移内容）扫描：面板内其余条件块——审批状态行（bucket=approval 才出现）、错误细条/失败块（读取失败才出现）——同为列表上方可变块，但出现均伴随数据重取（内容本身要换），「就近返回」无既存锚点可保，不纳入本件补偿面（越界扩面风险大于收益）；如装机实测出现「错误细条弹出把信件顶走难接受」，另立项接同一补偿机器。

## 未覆盖项

1. 真实浏览器中滚动补偿的视觉终点（jsdom 无布局，仅验证机制算术与「不被重置」；视觉锚定终验留装机）。
2. 三主题人工肉眼截图（CSS 全 token 化，理论上自动跟随；属装机验证线动作）。
3. Esc 优先级：详情弹窗开着时其 document capture 相先拦 Esc，管理区收不到（代码层保证，无专测）。

## 回滚

逐段可回退：`git revert 9bdb9acdf3`（段2 测试；测试依赖段1 折叠壳，单独 revert 会红）/ `git revert 2f1983449a`（段1 功能面，回退即恢复原布局：维护行回阅读路径顶部，清空确认/失败提示/四态反馈逻辑不受影响）。段3 回执无代码变更无需回退。

## 滚合提示

段1 与段2 需同滚（段2 测试依赖段1 折叠壳）；`tools/repolint/baseline.json` 与 scroll-writer 白名单随段1，缺一即合并点门禁红。滚合后合并点 bundle 门照常兜底（本件单支增量 0.2~0.6 KiB 级，多支叠加超线走既有棘轮惯例）。

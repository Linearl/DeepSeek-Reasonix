# tl2438 交付回执（链式滚合版）：命令面板打开/关闭连贯，退场立即交还键盘焦点

日期：2026-12-24 链式 rebase　|　域：UI与交互　|　P2　|　前端件　|　目标包：包169（版本待定）

## 一、分支与提交（链式滚合后）

| 项 | 值 |
|---|---|
| 工作树 | `github-repo/worktrees/wt-tl2438` |
| 分支 | `fix-tl2438-palette-focus` |
| rebase 目标 | `fe537cd456`（tl2433b 重放支滚合后主线 tip，含 repolint file-size 棘轮 177357 + bundle deferred 棘轮 938.1） |
| 链式后 tip | 见交付时回执（rebase 完成 + DELIVERY 提交后自证） |
| merge-base（对 origin/main-v2-stable） | `fe537cd456`（rebase 后即主线 tip） |
| 树净自证 | `git status --porcelain` 为空（见交付时回执附验） |

### 链式滚合分段 commit（rebase 重放后 sha）
（旧 sha → 链式后 sha 以回执为准）

| 旧 sha | 内容 |
|---|---|
| `bf91163045` → `58a06e8406` | 验收测试先红：三关闭路径焦点交还 / 退场层禁交互+aria / 快速重开×3 / 减动直关 / 源码契约（71 通过 23 红） |
| `f138218067` → `3f4e96191b` | 实现：曾开常挂载 + 退场即交还焦点 + 退场层 inert/aria/JS 门 + 退场 120ms fast 档 + graphite closing 修复 |
| `f19dc7c092` → `1c7b80b0b0` | 测试增补：R1 内建对照组（立即卸载形态下退场画面断掉，证明行为断言区分力） |
| `56194f7214` → `750d8a1b58` | 测试清理：删未使用 typeText / 多余 trigger 绑定（tsc 基线外诊断归零） |

### 链式滚合背景（2026-12-24）

初版交付时 tl2433 未滚合，本分支基于其 tip `a504672f1e` 开发（旧回执偏差说明存档于初版
`4806bb454e`）。后主线由重放支 `fix-tl2433b-palette-async-replay` 滚合 tl2433（tip=`fe537cd456`），
重放版与旧 tl2433 形态有差异（App.openPalette seq 门、初始化边沿重写、52 断言族同名测试进主线）。
本支经 `git rebase --onto origin/main-v2-stable a504672f1e` 链式重放，冲突解决与语义合并见下节。

### 冲突解决与语义合并（CommandPalette.tsx 两处 + DELIVERY.md）

1. **inputCallbackRef 块**：取我方删除（tl2438 顺序 bug 修复——其 focus 在 mutation 阶段先于
   layout effect 的触发点抓取，重放版同样存在该顺序问题，删除即修复），JSX `ref` 回归对象 ref；
   同步清掉合并器错位产生的重复 `returnFocusRef` 声明（保留一条，注释合并 tl2306③+tl2438 双语义）。
2. **useLayoutEffect 开闭边沿块**：注释两边合壁（重放版「tl2306③ 开边沿照旧抓呼出前焦点」+
   tl2438 关闭侧交还/抓取顺序说明）；代码体双方本就同源（open 分支一致），closing 分支（tl2438
   独有）完整保留。**Esc 即时还焦点（重放版 keydown handler）与 closing 边沿兜底共存幂等**：
   Esc 路径 handler 先还（焦点已出面板）→ closing 边沿见焦点在外部不动；遮罩/命令跳转/Enter
   三路径由 closing 边沿覆盖。
3. **DELIVERY.md**：主线现为 tl2436 回执（覆盖式文件），按覆盖式语义重写为本件链式滚合版。

### App.tsx seq 门 × paletteEverOpened 并存核验（全文件核对结论）

- 主线重放版 `paletteOpenSeqRef`/`openPalette` seq 门（迟到响应不覆盖新一轮快照）完整保留；
  `paletteEverOpened` 常挂载（渲染期置位 + 挂载点 `{paletteEverOpened && …}`）完整注入。
- 两者**正交**：seq 门管「异步响应写不写 store」，常挂载管「宿主卸不卸载子树」，无共享状态。
- 时序推演：首开（seq=1 → Suspense chunk 到 → 挂载轮即 open 边沿）／关闭（open=false，宿主不卸，
  组件内退场 120ms+焦点交还）／退场中重开（seq++，旧 timer clearTimer 中断，旧 seq 迟到响应被门拦）
  ——三条链各自自洽，测试复跑实证。

## 二、改动面（4 文件，零 Go 改动）

| 文件 | 改动 |
|---|---|
| `desktop/frontend/src/components/CommandPalette.tsx` | closing 态三路拒收 + 关闭边沿焦点交还 + 退场 120ms + JS 门 |
| `desktop/frontend/src/App.tsx` | `{paletteOpen && …}` → 曾开常挂载（`paletteEverOpened` 只进不退） |
| `desktop/frontend/src/styles.css` | palette 退场 `--dur-normal`→`--dur-fast`；palette 遮罩退场同步 + `pointer-events:none`；graphite 主题 closing 动画修复 |
| `desktop/frontend/src/__tests__/tl2438-command-palette-focus.test.tsx` | 新增验收测试（97 断言） |

## 三、交付范围逐条读数

### 1. 区分已关闭与仍可见的短暂退场
- 键盘捕获：document keydown listener 随 `open=false` 的 effect 清理**当下释放**（tl2433 既有结构，本件未动，测试补了行为断言：退场中间帧 Enter 不执行）。
- 焦点约束/点击拦截：退场层（open=false 但 mounted=true 的 ≤120ms 窗口）**当轮**起 `inert`（React 19 布尔属性）+ `aria-hidden` + `pointer-events:none`（CSS）+ 条目/esc/expand/input 的 JS open 门（旧 WebView 兜底）。读屏不再访问（aria-hidden 在 backdrop 根）。
- 焦点交还：关闭边沿（layout effect 同步）判焦点归属——焦点仍在面板内或落 body（Esc/遮罩路径）→ 立即交还呼出前元素；命令跳转已让新目标持焦点（activeElement 在面板外）→ 不抢。三条关闭路径 ×3 全绿。
- **顺带修复的隐性顺序 bug**：tl2306③ 的 returnFocusRef 抓取发生在 layout effect，而 input 的 callback ref 在 mutation 阶段先 focus——抓到的「触发点」其实是 input 自己（旧 App 条件挂载下 input 卸载后 `isConnected=false` 恒不还焦点，从未暴露）。本件删除 inputCallbackRef 的 focus 行为（常挂载后「DOM 晚于 effect」场景消失），input 改对象 ref，抓取顺序天然正确。

### 2. 复用 useMountTransition / 快速重开 / 懒加载
- 复用 `useMountTransition`（未改 hook）：open 翻 true 时 `clearTimer()`——退场未结束重开不被旧计时器卸载。App 曾开常挂载后重开连做 3 次：单面板、宿主 DOM 节点跨开关保持（未重挂）、新边沿清词/高亮首项/抢焦点，旧 items 迟到返回不破坏（tl2433 语义复证）。
- 首次打开前懒加载保留：`paletteEverOpened` 初始 false，lazy chunk 依旧首次 ⌘K 才拉取；开启一次后常驻（`mounted=false` 渲染 null，零开销）。
- 退场完成/被中断清理：计时器到期自然清、中断走 clearTimer（hook 既有），keydown listener 随 open 翻 false 清——关闭后按 Enter/方向键/Esc 零行为（测试覆盖）。

### 3. 居中锚点与时长档位
- 居中不变（`.drawer-backdrop:has(> .palette)` 既有规则未动），出入共用同一锚点（in/out keyframes 同一元素同一 transform 原点）。
- 时长对照（评审建议：入场 160 / 退场 120）：

| 态 | 现状（评估基线） | 本件后 | 档位 |
|---|---|---|---|
| native 入场 | 160ms（字面量） | **160ms 不动**（恰为评审建议值，未新增私有档） | — |
| native 退场 | 200ms（`--dur-normal`） | **120ms（`--dur-fast`）** | tl1798 fast 档 |
| JS 卸载计时 | 200ms（私有字面量） | **120ms = `DUR_FAST * 1000`**（motion.ts 共享 token，与 CSS 同源） | tl1798 fast 档 |
| graphite 入场 | 200ms（`--dur-normal`，主题覆写） | 不动 | normal 档 |
| graphite 退场 | **bug：被主题段入场动画覆盖，退场反向弹入** | 修复：显式 `palette-out var(--dur-fast)` | fast 档 |

- 遮罩退场与面板同步 120ms（仅 palette 场景，选择器 `:has(> .palette)` 限定，不影响 drawer 等其他遮罩）。未定稿时长调整空间保留：改档位值只动 token，不新增私有常量。

## 四、验收矩阵与测试读数

测试：`node scripts/tsx-test.mjs src/__tests__/tl2438-command-palette-focus.test.tsx` → **97 passed, 0 failed**。

| 验收矩阵 | 用例 | 读数 |
|---|---|---|
| 快捷键打开，Esc/遮罩/命令跳转关闭 | 首帧可输入；退场中间帧（40ms<120ms）面板仍在（连续画面）且 inert+aria-hidden；触发点/新目标立即获焦点；退场层无二次提交、无点击穿透 | Esc ×3、遮罩 ×3、跳转 ×3 全绿 |
| 退场未结束重开连做 3 次 + 旧回调返回 | 全程单面板、宿主节点不重挂、词与高亮正确、旧 timer 不卸载新面板、关闭后无监听/计时器残留（按键零行为） | ×3 全绿 |
| 减弱动画/动画取消/主题切换/动画事件未到 | 减动（matchMedia reduce）10ms 内卸载无等待、焦点不困；非减动下 jsdom 从不派发 animationend 仍按时长卸载（计时器兜底，轮询断言「终将关闭」） | ×3 全绿 |
| 三语/主题/键盘焦点可见 | 本件**零文字改动**（diff 不含 locales；`palette.*` 三语各 38 键互等）；零新增颜色（全 var token，浅/深/graphite 跟随既有机制）；焦点可见性沿用 `:focus` 既有样式，状态表达不靠颜色（inert/aria-hidden 为结构语义） | 互等确认 |

**破坏即红证据（先红后修 + 反例回放）**：
- 先红：实现前基线跑同文件 **71 passed / 23 failed**（焦点交还 6、inert/aria 6、退场层二次提交 3、卸载窗口 6、源码契约 8——23 条全落本件交付点）。
- R1「恢复父层立即卸载」：App.tsx 临时改回 `{paletteOpen && (` → 源码断言红（已恢复）；另设**内建对照组**（`legacy-host`）：立即卸载形态下中间帧 `hostNode === null` 必然成立，证明常挂载组「中间帧仍在」断言有区分力。
- R2「仅延后关闭但仍响应回车/点击」：临时删两处条目 onClick 的 open 门 → `[esc r1-r3] item click and Enter during exit do not re-run` **三轮全红**（已恢复）。
- R3「删焦点交还」：先红阶段自然覆盖（23 红中 6 条焦点类）。

## 五、门禁读数（2026-12-24 链式滚合合并树复跑）

| 门 | 读数 | 判定 |
|---|---|---|
| tl2438 全套 | **97 passed, 0 failed**（Esc/遮罩/跳转/重开/减动各 ×3 时序） | PASS |
| 主线版 tl2433 52 断言族 | **52 passed, 0 failed**（重放版语义在合并树无回退：Esc handler 即时还焦点 + closing 边沿幂等共存实测成立） | PASS |
| 存量 palette 族 | css **10/0**、interactions **18/0**（主线重放支扩至 18 断言）、tl1462 **39/0**、tl1773 **5/0** | PASS |
| vite build | exit 0 | — |
| check-bundle-budget | **10/10 PASS**：initial 507.2/507.9；deferred app chunks **938.2/938.2**（合并树实测贴线超 0.1，**棘轮 938.1→938.2 no-drip `5b75c0236e`**）；largest deferred 115.4/130；initial raw 2737.4/2738.2；largest initial raw 951.2/951.5 | PASS（含抬线） |
| repolint 严格模式 | **exit 0 clean**（合并树实测 App.tsx file-size 7519/7510、repo total 177366/177357，**棘轮 177357→177366 no-drip `77ebd9bdc1`**；照主线 ff8e9817e2/fe537cd456 先例按合并树实测精确钉线） | PASS（含棘轮） |
| 三语互等 | 本件 diff 零 locale 文件；`palette.*` 三语互等既有 | PASS |
| tsc | 链式滚合未重跑（本件改动文件零类型诊断在初版已证，rebase 未引入新 TS 面；bridge.ts 环境性诊断同初版判据） | 沿用初版 |

**链式滚合专记**：初版门禁读数（2026-12-23，旧基线）存档于 git 历史 `4806bb454e`；上表为 rebase
onto `fe537cd456` 后的合并树实测。repolint/bundle 两笔棘轮独立 no-drip commit，报备派活方=主会话。

## 六、Non-goals 遵守与回退

- 只改命令面板：session-wall/wf-panel 等共用 `palette-in/out` keyframes 的面板未动；drawer 等其他遮罩的 closing 时长未动。
- 不改检索来源与命令权限；动画时长未变成操作等待时间（关闭语义当轮生效，动画纯视觉层）。
- 回退路径：可退回「无动画立即关闭」（App 层改回条件挂载 + 组件删 inert/门/交还即回到评估基线行为，但**焦点交还建议保留**——它是修复而非装饰）；**不能退回焦点丢失或重复执行**（任务书红线）。
- 试验结论移交 tl2442：closing 边沿同步交还 vs rAF 延帧判定、120ms 档实际手感，待装机对照。

## 七、遗留与未覆盖

- jsdom 不模拟 inert 的交互阻止与 focusin 派发：inert 的真机行为（WebView2）未实测，靠 JS open 门兜底并在测试中覆盖门逻辑；装机验收建议点验退场层点击。
- prefers-reduced-motion 全局塌缩块（`animation-duration:0.01ms`）与 JS `wait=0` 双保险已存在，本件未动；真机减动路径未实测（同上，装机点验）。
- repolint 67 条与 tsc bridge.ts 1 条为环境性欠账，**未登记任何 baseline**（两通道禁混纪律：不属本件，不由本件代登）。

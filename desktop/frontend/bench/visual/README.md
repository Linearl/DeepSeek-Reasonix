# 样式截图 diff 防线 · 操作卡（tl1865 MVP）

> 依据：《样式截图diff防线-调研-20261129》§7 拍板项 1-A（立项）/ 2-A（操作卡形态，观察期 2-4 周后候升出包硬门）/ 3-A（MVP 范围收窄）。
> 本文件就是那张「可手动复跑的操作卡」：不接 CI、不接出包链，靠执行者按卡跑。

## 1. 这道防线拦什么、不拦什么

**机制定性：非预期视觉变化探测器（基线=已知好状态），不是对错判定器。**

| 拦（价值面） | 不拦（边界面） |
|---|---|
| 域外误伤：改 A 面把 B 面挤歪/改色，diff 全量亮红并定位截图 | 初发缺陷：基线与 bug 同生，diff 绿（基线本身就是错的） |
| 修后复发：视觉修复落基线后又被碰坏 | 「该改没改」：像素没变就不红 |
| 挪页/重构夹带走样：diff 亮出「此处变了」提前暴露 | 行为面：不可见逻辑、onClick 丢失等 |
| 可见元素的 merge 静默丢失 | 对比度族：由姊妹门（computed-style 对比度断言，另立单件候拍板）负责 |

## 2. 前置条件（一次性）

1. **prod dist 已构建**（本门跑的是构建产物，不是 dev server）：
   ```
   cd desktop/frontend && pnpm build
   ```
   **纪律：任何视觉改动之后、跑 diff 之前，必须先重新 build**——dist 与源码不同步时本门会静默比旧 UI。这是本门已知的「基线时效」软肋，靠操作纪律兜底（后续若误报率数据支持升门，可在出包链内强制先 build）。
2. **playwright chromium 已装**（playwright 1.65.1 需要 chromium-1255）：
   ```
   cd desktop/frontend && PLAYWRIGHT_BROWSERS_PATH=.pw-browsers node node_modules/playwright/cli.js install chromium
   ```
   装到仓内 `.pw-browsers/`（已 gitignore，约 200MB；与 bench 其余浏览器测试同一目录约定）。CI 已有同款安装步骤（ci.yml `Install browser runtimes`）。

## 3. 跑法（三步 + 首装检查）

都在 `desktop/frontend/` 目录下执行：

```bash
# ⓪ 首装检查（.pw-browsers 被摘/新机首跑必做——否则撞 playwright exe 不存在，
#    tl1881 实测闭环；已装会秒过）
[ -d .pw-browsers ] || PLAYWRIGHT_BROWSERS_PATH=.pw-browsers node node_modules/playwright/cli.js install chromium

# ① 首跑 / 合法视觉改动后刷基线（--update-snapshots = 重写基线并全绿）
pnpm test:visual -- --update-snapshots
# 等价展开：node node_modules/playwright/cli.js test -c bench/visual/playwright.config.mjs --update-snapshots

# ② 日常校验（无 flag，与基线像素比对，任何超容噪差异=红）
pnpm test:visual

# ③ 红了看报告（像素差区域高亮：actual/expected/diff 三图对照）
node node_modules/playwright/cli.js show-report playwright-report-visual
```

可选旋钮（环境变量，都有默认值）：

| 变量 | 默认 | 含义 |
|---|---|---|
| `REASONIX_VISUAL_MAX_DIFF_RATIO` | `0` | 单张截图允许的最大差异像素比例。**默认逐像素严格**：红绿对照实测 12px 侧栏内边距位移仅改变 0.35% 像素（pixelmatch 口径 5,565/1.6M），业界惯例 0.01 会把它吞掉——而这类局部几何回归正是本门要拦的主面。放宽须有实测依据并登记 |
| `REASONIX_VISUAL_EPOCH` | `1764336000000` | 页内冻结时钟的纪元毫秒（2025-11-28T12:00:00Z）。mock 消息时间戳按启动时刻播种、侧栏有「3m ago」类相对标签——墙钟一走基线就漂（实测一次 58px 差异）。页内冻结 `Date` 后所有时间派生渲染确定化，零产品码改动。**改这个值=所有含时间渲染的基线必须重生成** |
| `REASONIX_VISUAL_GROUP` | `all` | `settings` / `main` 只跑单 pass |
| `REASONIX_VISUAL_PORT` | `4693` | preview server 端口 |
| `REASONIX_VISUAL_HEADED` | （空） | `1` = 开真实窗口（排障用） |

运行耗时参考：全量约 2-3 分钟（26+ 张截图，12s 启动 settle × 2 pass）。

## 4. 基线快照入库策略

| 项 | 策略 |
|---|---|
| **是否入 git** | **入库**。`bench/visual/snapshots/*.png` 是这道防线的「真相源」，不提交=防线不存在 |
| 体积 | 26-28 张 × 100-300KB ≈ 3-8MB，一次性（git 首次提交）；日常增量只有真正变化的几张 |
| **更新流程** | 合法视觉改动（你自己改的 UI）→ 重新 build → 跑 `--update-snapshots` → **基线变更与代码改动放同一个 commit**（与 check-css-color-ratchet 的「同 commit 降基线」同款纪律） |
| **假红（误报）治理** | 环境漂移（chromium 升级、Windows 字体渲染变化）会导致批量假红：先跑 `--update-snapshots` 确认全部差异为环境级（同批全红、diff 分布均匀），再统一刷基线并在 commit message 注明「环境漂移刷基线」。真异常（个别红、局部块状 diff）走修复流程 |
| **动态内容冻结（已内置）** | ① 页内 `Date` 冻结（`REASONIX_VISUAL_EPOCH`，见上表）；② `toHaveScreenshot` 自带禁 CSS 动画+等连续两帧一致；③ 截图链既有 stale-frame 治理（两 pass 隔离/viewport 双切/12s settle）原样在役。验收读数：同基线容噪 0 连跑三次全绿（50.0s/50.1s/50.5s），逐像素零 diff |
| 不入库 | `test-results/`（红测的 actual/expected/diff 工件）、`playwright-report-visual/`（html 报告）——均为单次运行产物，已在 `desktop/frontend/.gitignore` 登记 |
| 已知软肋 | 本门比对的是 `dist` 构建产物，**dist 过期时静默比旧 UI**。靠 §2-1 的 build 纪律兜底 |

## 5. 与既有 26 张人眼走查（screenshot-settings.mjs / task 335）的关系

**并存复用，不替换。** 同一套实测骨架（两 pass 隔离、12s settle、viewport 双切逼帧、settings-load-error Retry）从 `screenshot-settings.mjs` 原样移植到 `visual-baseline.spec.mjs`（移植处均保留判例注释）：

| | screenshot-settings.mjs（人眼走查） | bench/visual（本卡，机器 diff） |
|---|---|---|
| 输出 | 26 张 PNG 落 `tasks/ui-shots/` 供 view_image 主观验收 | 与基线的像素 diff 判定，红=非预期视觉变化 |
| 回答的问题 | 「这个界面好不好看、体验对不对」 | 「这个界面和已知好状态是否一致」 |
| 断点行为 | 单张失败 SKIP 继续（走查要尽量采全） | 红即停（门禁不许静默 SKIP） |
| 主题 | 跟随宿主（当前默认暗） | `colorScheme: dark` 显式钉死（MVP 范围） |
| mock 场景 | 同一 `?mock=deepseek_upgrade&bench=1&platform=windows` | 同左 |

截图命名刻意对齐（`app-main` / `settings-NN-<tab>` / `lab-detail-<card>` / `app-main-after-settings`），两边可交叉引用。

## 6. 误报率观察期（本卡的存续目的）

- 每次跑完在 commit/汇报里记录：绿/红张数、触发原因（合法改动刷基线 / 环境漂移 / 真异常）。
- 观察 2-4 周：误报率可接受 → 立件升 `scripts/build-local-installer.sh` 第三道硬门（先 warn 后阻断）；不可接受 → 调容噪阈值或收窄截图面。
- 期间本门**零强制力**（不挂任何链），漏跑是已知常态——这正是观察期要量化的数据。

## 7. MVP 范围（拍板项 3-A）与 Non-goals

- **做**：暗主题（单）+ 设置页全走查（标签取自构建本身，改名不会静默漏页）+ 主对话面（含 settings 往返后的主面），单视口 1600×1000、单 DPI。
- **不做**：多主题×亮暗全量；onboarding mock 场景；CI/出包链接线；对比度姊妹门；真机 CDP 截图棘轮（DPI 不确定，真机保留给运行时行为验证）。

## 8. 候需求登记：reduce 态视觉基线（tl2294，2026-12-17，仅登记未实作）

**候选需求**：`prefers-reduced-motion: reduce` 态下的视觉基线——应用内有随系统 reduce 态改变渲染形态的面（动画降级/骨架屏替代等），当前门只覆盖默认态。

**现状边界**：本门现有两层防抖——`toHaveScreenshot` 自带 `animations: "disabled"`（截图时禁 CSS 动画/过渡）+ spec 内 frame forcing——只保证「截图那一刻动画冻结」，**不等于** reduce 态渲染路径被覆盖：`bootToShell` 建的 context 未设 `reducedMotion`，应用侧读 `prefers-reduced-motion` 分支（JS 驱动的降级/替代渲染）仍走默认态。

**实作形态（候选，未做）**：playwright 原生支持 context 级 `reducedMotion: "reduce"`。候选做法二选一——① 加第二个 project（同 spec、不同 snapshot 后缀如 `*-reduced`）；② 环境旋钮 `REASONIX_VISUAL_REDUCED_MOTION=1` 切换 context 选项，基线目录分组。需先盘点应用内真正响应 reduce 态的渲染面再定截图范围，避免整批基线翻倍而覆盖面不变。

**触发条件**：出现「reduce 态渲染回退」类缺陷、或某视觉改动以 reduce 分支为交付物时，再立实作件。登记时不占观察期数据，不算防线缺口。

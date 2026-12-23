# DELIVERY · tl2429 · 包167 装机验证小修（节1 引用卡重叠 + 节2 打开方式图标）

> 注：DELIVERY.md 在 main-v2-stable 上为各件覆盖复用的回执文件；本 tip 版本
> 带有 tl2361/tl2420 滚合遗留的未解冲突标记（历史脏状态，非本件引入），本件
> 按惯例整文件覆盖为本件回执。

- 分支：`fix-tl2429-refcard-overlap`（基线 main-v2-stable tip `d4625c7fca`）
- 工作树：`github-repo/worktrees/wt-tl2429`
- 分段 commit（各自可回退）：
  - 节1：`eb57f9ffff` — 引用卡与内联图片重叠（必修）
  - 节2：`72f7ebfcc6` — 路径 chip「打开方式 ▸」补 FolderOpen 图标（建议项）
- 禁止本分支自行 merge（合并由用户指定会话执行）。

## 节1（必修）：引用气泡卡片与内联图片重叠

**根因（file:line 级）**：`desktop/frontend/src/styles.css` 中 `.msg-refcard`
（原 5987 行，`display: flex`）与更靠后的 `.msg-attachment` 基础规则（6459 行，
`display: grid; grid-template-columns: 38px minmax(0,1fr); height: 64px`）同特
异性（0-1-0），后者胜出。引用卡 4 个子元素（slot/icon/main/copy）按 2 列 grid
摆成 2x2：标题区（`.msg-attachment__main`）折到第 2 行第 1 列（仅 38px 宽 →
标题截断为「人…」），且卡片 `height: 64px` 固定、第 2 行内容溢出卡外，与下方
`msg-attachments` 图片附件行重叠。实测（修复前）：main bottom 118.4px > 图片区
top 104.4px，重叠 14px；与用户截图（clipboard-20261223-094752）形态一致。

**修复（布局层最小修）**：覆盖规则选择器提为 `.msg-attachment.msg-refcard`
（0-2-0 稳赢 0-1-0，不依赖文件顺序）。卡片信息结构/图片渲染零改动（non-goals
遵守）。修复后实测：display=flex，main 单行入卡（bottom 79.9 < 卡底 108.4），
与图片区零重叠。

**验收逐条读数**（`src/__tests__/refcard-inline-overlap.test.ts`，playwright
真实浏览器 + 真实 styles.css，渲染 Message.tsx 实际 DOM 结构，getBoundingClientRect
重叠检测；19 passed 0 failed）：
1. 复现路径（引用卡+2 图）：卡/标题区/文字行与图片区及每张图片均不重叠；标题
   区不溢出卡底（main 91.9 ≤ 卡 108.4）；标题文字完整落在卡内 —— 全 PASS；
2. 三组合回归：纯引用（B，4 断言 PASS）、纯图片（C，2 断言 PASS）、引用+多图+
   文件卡（D，4 断言 PASS）；
3. 破坏即红双向验证：临时撤修复 → 11 failed 8 passed；恢复 → 19 passed。测试
   内置回退注入用例（`.msg-attachments .msg-refcard { display: grid }`）证明检
   测器能抓到重叠形态。
- 复现路径修复后截图：`tmp/reviews/tl2429/复现路径-修复后布局.png`（相对
  global-workspace 根；卡片单行完整、图片行独立占位）。

## 节2（建议）：路径 chip 右键「打开方式 ▸」补图标

**根因**：`desktop/frontend/src/components/githubLink.tsx` 的 `open-with`
submenu 项漏传 `icon`——ContextMenu 的 submenu 类型本就支持 icon 字段
（ContextMenu.tsx `{item.icon}` 渲染），缺省导致该行无图标、与同级四项不对齐。

**修复**：补 `icon: <FolderOpen size={13} />`——与标签页右键菜单同名项
（TopicbarMoreMenuContent.tsx 480 行 `icon={FolderOpen}`）同款图标、与同级项
（ExternalLink/FolderOpen/Copy/Save 均 size=13）同尺寸。二级菜单功能内容零改动
（tl2407 面 non-goal 遵守）。

**验收读数**（`src/__tests__/local-path-click-e2e.test.tsx` 用例 4 扩展 2 断言；
全文件 44 passed 0 failed）：
- 「Open with ▸」触发行含 `svg.lucide-folder-open`（PASS）；
- level-1 全部 5 个菜单项图标 width 全等 "13"（`["13","13","13","13","13"]`）——
  视觉对齐（PASS）；
- 破坏即红双向验证：临时撤 icon → 1 failed；恢复 → 44 passed。

## 交付检查（逐项）

| 项 | 读数 |
|----|------|
| tsc 基线外诊断 | 0（`npx tsc --noEmit` exit 0，零诊断） |
| check-all-parallel | 17/17 PASS（含 bridge-signatures；fresh wt 先 `wails generate module` 补 gitignored 绑定后过绿） |
| vite build | exit 0 |
| bundle 预算 | 全 PASS：initial JS gzip 505.5/506.4、deferred 935.7/936.7、largest deferred 115.4/130.0、largest initial 268.3/269.1、app-shell CSS 142.3/145.4、zh 147.0/147.8、zh-TW 149.2/149.8 |
| bundle 差值（vs 基线 d4625c7f 同法 build） | gzip 口径各项持平；initial raw JS+CSS 2728.1 vs 2728.0（**+0.1 KiB**，CSS 注释 3 行；预算余量内） |
| 三语互等 | `final-readiness-locale.test.ts` PASS（zh/en/zh-TW 对齐；本件未改 locale） |
| repolint 严格模式 | exit 0（clean，6379 baselined / 82+1 exempted） |

## 遗留说明

- fresh worktree 环境：`node_modules`、`wailsjs` 为联接/生成物（均 gitignored，
  不进 commit）；后续在同 wt 再跑 check-all-parallel 前若 bindings 失效需重跑
  `wails generate module`（desktop/ 目录下执行）。
- jsdom 无真实布局，节1 重叠检测按任务书口径走 playwright 真实浏览器（优先
  PLAYWRIGHT_EXECUTABLE_PATH > msedge > chrome > 内置 chromium），CI Windows
  runner 自带 Edge 可跑。
- DELIVERY.md 在 tip 上的历史冲突标记随本件覆盖消除（本分支内）；main-v2-stable
  上该文件脏状态待滚合时一并收敛。

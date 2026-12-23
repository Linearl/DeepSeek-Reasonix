# tl2428 交付：tl2314-earlier-dom 测试在裸 tsx 入口跑崩（React is not defined）

- 分支：`fix-tl2428-earlier-dom-react`（基于 main-v2-stable tip `d4625c7fca`）
- commit：见下方 git log；代码改动仅 1 个文件：`desktop/frontend/src/__tests__/tl2314-earlier-dom.test.tsx`
- 注：本文件（DELIVERY.md）在 main-v2-stable 上为历史误提交遗留（含未解决冲突标记），沿 tl2361 先例按本件覆盖，滚合时不应带上。
- 未 merge：留分支待滚合令。

## 根因（机制级）

主 `tsconfig.json` 有 `"exclude": ["src/__tests__"]`。两条入口的 JSX 转换行为分裂：

| 入口 | tsconfig | JSX runtime | 结果 |
|------|----------|-------------|------|
| `node scripts/tsx-test.mjs`（门禁/CI 统一面） | 显式传 `tsconfig.tsx-runner.json`（exclude: []，jsx=react-jsx） | automatic | 绿 |
| `npx tsx <file>`（裸直跑） | 自动发现主 tsconfig.json，但测试文件被 exclude 过滤，jsx 设置不生效 | esbuild 回落 classic（`React.createElement`） | 无 React 绑定即崩 |

即：**门禁并非漏跑此文件**（ci-test-plan.mjs `discoveredTests` 自动发现全部 `.test.tsx?`，注释明确记载 exclude 陷阱、刻意统一 runner 面）；破损出在裸 tsx 直跑入口与门禁入口行为不一致。任务书根因两方向均命中——配置差异是环境机制，缺 React 绑定是文件缺陷，本件修后者（最小档）。

## 修复内容（3 处）

1. 文件头补入口契约行（同族格式含 `--tsconfig`；任务书示例省略了该参数，按同族实际格式补全——不带它的裸跑正是踩 exclude 陷阱的入口）：
   `// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2314-earlier-dom.test.tsx`
2. `import { act } from "react"` → `import React from "react"`。
3. 4 处 `act(` → `React.act(`（click/settle/render/unmount）。**偏离任务书字面说明**：任务书允许「补 import 不动 act」，但那样 React 在 tsc（react-jsx + noUnusedLocals: true）视角是未使用导入，会产生 1 条基线外 TS6133；改用 `React.act`（react@19.3.1 已验证存在）让 React 被真实引用，classic/automatic 双兼容且零 tsc 新增，与同目录已过门禁参照文件（question-jump-bar 的 `React.useState`）同款风格。

## 验收读数

1. **修前红**：`npx tsx src/__tests__/tl2314-earlier-dom.test.tsx` → `ReferenceError: React is not defined`（58:15，与任务书逐字一致），EXIT=1。
2. **修后绿-标准入口**：`node scripts/tsx-test.mjs src/__tests__/tl2314-earlier-dom.test.tsx` → `tl2314 pending query, switch, cancel and user gesture passed`，EXIT=0。
3. **修后绿-裸入口**：`npx tsx src/__tests__/tl2314-earlier-dom.test.tsx` → 同输出，EXIT=0。
4. **测试族全绿**（标准入口一次 5 文件，FAMILY_EXIT=0）：transcript-find-bar **59/59**、tl2314-earlier-dom、tl2314-earlier-search、tl2314-reversible-page-retention（PASS, 80 retained）、tl2314-earlier-jump（顺带，含 ×3 复现）全过。
5. **破坏即红对偶**：临时删 `import React from "react"` 行（grep 确认删净）→ 裸入口复现 `ReferenceError: React is not defined`，EXIT=1 → 还原，diff 与修复态一致（10+/5-）。测试真实跑在崩溃路径上，非假绿。
6. **tsc 基线外报数**（纪律 10）：`node scripts/tsc-test-gate.mjs tsconfig.test.json` 修前（stash 干净 tip）= **32 条**，修后 = **32 条**，earlier-dom 相关 = **0 行**。**本次修复零基线外新增**；存量 32 条在 tl2370/tl2413/tl2420 等其他文件（TS6133/TS2352/TS2345 等），归 tl2417 tsc-legacy-debt 口，非本件范围。

## 同类面清单与候拍板项（不自行扩大）

- **同类面 = 493 个文件**：`src/__tests__/*.tsx` 中用 JSX 但无 `import React`/`import * as React` 的文件共 493 个（含 `tl2314-earlier-jump.test.tsx`），全部标准入口绿、裸 tsx 直跑会崩同错。
- **候拍板：裸 tsx 直跑入口是否进门禁**
  - A（维持现状，推荐）：门禁只保 runner 面；本件已把出问题文件修成双入口健壮，其余文件不进裸跑入口即无暴露面。代价：裸跑单文件排障仍会踩崩。
  - B：门禁补裸跑入口 → 493 文件全炸红，等于强制全测试面补 React 绑定（≈493 文件机械改动 + 未使用导入处置），方向级扩大，需单独立项。
  - `tl2314-earlier-jump.test.tsx` 同破损（标准入口绿不影响门禁），是否随批补绑定随选项 B 一并拍板。

## non-goals 遵守

- 未动产品代码（tl2314 功能面测试全绿）；未动测试框架/未迁 vitest；find-bar 偶发红未立案（本轮 59/59 全绿复证）。

## 环境备注

- wt 前端 node_modules 为指向主仓的 junction（未 pnpm install）。
- 复现/验证命令均在 `desktop/frontend` 下执行。

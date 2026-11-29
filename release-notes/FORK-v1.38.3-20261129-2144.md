# Reasonix Fork 桌面版 v1.38.3-20261129-2144 — Release Notes（过程包）

> 基线：包124（v1.38.3-20261129-2033，构建点 `ab1258b5e5`）。
> 构建点：`07193b3fb5`（本包全部 rx 侧直提，零新分支；含包124 收尾文档 commits）。
> <!-- claims: -->
> **Fork 与上游差异全览**：见 [FORK-vs-upstream.md](./FORK-vs-upstream.md)。

## 概览

侧栏字号体系与间距三档收口包：**项目标题/会话标题全面接入字体 5 档**（含 workbench 布局 10 处漏网）、**特大档「分组反超项目」层级 bug 修复**、**间距按拍板值重构为 8/6/5 三档**；顺带清掉 typography 契约 20 条过时断言与 mode-css-split 预存红。

## ✨ 本包内容（3 支直提）

- **字号跟档收口**（`553bafcbf4` + `07193b3fb5`①）：workbench 侧栏正文级 10 处裸 14/15px（区块标题/置顶标题/项目行×3/会话行×2）+ 第三处 `--project-tree-project-font: 15px` 变量 + L2 项目标题 `13.5px` 全部改 `calc(px × var(--font-scale))` 等值替换——**5 档切换项目标题与会话标题全部跟随**；特大档下 L1 分组（走变量）反超 L2 项目（写死）的层级 bug 消除。
- **间距三档**（`07193b3fb5`②③，20261129 用户拍板 demo 过审）：顶层项目分组间 **10→8px**、项目块间 **10→6px**、会话域任意相邻（分组/会话/嵌套）**新增 5px**（children 作用域拆分同选择器两值；折叠动画结构已核，首子 margin 被 inner overflow 裁剪不露缝）；行高与展开块底不动。
- **mode-css-split 预存红清零**（`2ff58dcb5d`）：tabbar hover-card 经典族 8 块从共享 styles.css 字节级搬回 mode-classic.css（原每布局白加载），leftover 回到 declared 3 条，测试 13/0。
- **测试面**：typography-overflow-contract 过时断言清理 20 红→0（177/0）；mode-css-split 13/0；text-size 10/0；project-tree 族 PASS。
- **包124 收尾随包**：notes 版本行校准（2033）、bundle 棘轮报备、#9518 锚换代（tl1869 随件）。

## ⬆️ 升级提醒

1. 覆盖安装即可，数据兼容；无迁移。
2. 字号 5 档与间距三档为纯样式改动，无行为变化。
3. 未验证项：GC 手机端联调（进行中）；启动错峰（tl1868）效果观察期。

## 📦 安装

覆盖安装 `v1.38.3-20261129-2144`；单包细节见本文件，差异全览见 FORK-vs-upstream.md。

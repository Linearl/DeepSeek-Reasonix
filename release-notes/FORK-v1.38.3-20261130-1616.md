# Reasonix Fork 桌面版 v1.38.3-20261130-1616 — Release Notes（过程包）

> 基线：包128（v1.38.3-20261130-0842）。
> 构建点：`1616 构建时 HEAD`（本包全部 rx 侧直提，零新分支）。
> <!-- claims: -->
> **Fork 与上游差异全览**：见 [FORK-vs-upstream.md](./FORK-vs-upstream.md)。

## 概览

**包124 巡检批量收口包**（8 件一次清空）：防线挂链修正、serve 日志泄漏两行、gate 域观测计数、删除组子树语义、compact 视频计量、前端小修、mock 域补缺、workspace 配置盘点。

## ✨ 本包内容

- **tl1877 serve 日志泄漏两行**：Invalidate 补 serveLog Close + spawn 覆写前清旧值——crash→respawn 轮不再泄漏 drainer/句柄（连带 Windows 文件占住导致新实例 rotate 全失败的 J 类静默失效）。
- **tl1878 gate 域一级观测**：runtime assembly 双付/90s 退化/等待命中三聚合计数（slog 落盘，纯计数不改 last-writer-wins 语义）——二级扩 gate 候数据。
- **tl1879 防线挂链两件**：known-failures 2 条包归属修正（go test -json Package 字段实证）+ organization 两测试挂 test:workspace 链。
- **tl1880 删除组子树语义**：delete-sessions 改 inheritedMemberIDs（嵌套组显 9 删 9 不再 0），空组恒确认不静默删壳，源码钉断言。
- **tl1882 compact 补 Video 计量**：videoEstimateTokens 字节启发式（60MB≈45K token）接入 census/tail/prompt 拆分三处——60MB 视频不再对 fold 预算全盲。
- **tl1881 前端小修**：9px 圆角字面量收口 `--radius-md` + 视觉门 README 首装步骤。
- **tl1883 mock 域**：补 ChannelRemoveMember（dev shell「移除成员」TypeError 判例）+ Channel 系 14 必选对账断言。
- **tl1884 workspace 配置**：hooks AGENTS.md 假承诺三处删改（实际配置面=settings hooks）+ permissions.allow 8→2 条一次性盘点。

## ⬆️ 升级提醒

1. 覆盖安装即可；全部为修复与观测增强，无新配置项。
2. 未验证项：GC 手机端联调（进行中）。

## 📦 安装

覆盖安装 `v1.38.3-20261130-1616`；差异全览见 FORK-vs-upstream.md。

# Reasonix Fork 桌面版 v1.38.3-20261130-2117 — Release Notes（过程包）

> 基线：包129（v1.38.3-20261130-1616）。
> 构建点：`2117 构建时 HEAD`（本包全部 rx 侧直提，零新分支）。
> <!-- claims: -->
> **Fork 与上游差异全览**：见 [FORK-vs-upstream.md](./FORK-vs-upstream.md)。

## 概览

**包130 写证据门状态门 + 会话文件定位 + 存量附件迁移三件套**：编辑门从「跨轮约束」改为「状态门」（同轮 read 即可 edit，zcode 式）、`get_session_info` 补 filePaths 伴生文件组、历史附件迁移产品化进实验室存储组附件卡。

## ✨ 本包内容

- **tl1892 写证据门→状态门**（用户拍板）：`evidenceObservationBoundary` 恒读 ledger 当前 sequence——同轮 read 计入证据，轮次/batch 变量从证据面退役；preflight 恒延迟到执行时判；Recovery 文案换代。task-789 开关收窄为仅控 bash/shell 写降级。验收：同轮 read→edit 放行、读过被改仍拦 STALE、未读仍拦、bash 读不算——契约测试反转 5 处全绿。
- **tl1893 会话文件定位**：`get_session_info` 加 `filePaths` 字段（main/dir/events/turns/displayIndex/eventIndex/meta/inboxDir/recovery/attachmentsDir + `exists` 实证）——Agent 不再全盘 find 找会话伴生文件。
- **tl1894 存量附件迁移 Go 化**（1875② 交付缺口补齐）：`attachment_migrate.go`（scan dry-run → 逐文件备份 → 字符串级替换 → 原子写回 → verify 大 dataURL=0 + 引用可还原，幂等）+ 桥两 App 方法（confirm 门）+ 实验室存储组附件卡迁移区（扫描/执行/结果行）+ 三语 i18n。附件本体按各会话 meta 的 workspace_root 落位。
- **1875 归位修复**：附件剥离开关卡误排 observability 组 + 未登记 LAB_PANE_IDS 触发整份布局回退（双错）——独立卡归位存储组，union/白名单/默认布局同构同步，旧挂点摘除。
- **tl1713 幽灵防线测试删除**（用户拍板）：治本 tl1889 已除病根（tl1587 段预算二分钉死），实测同场景 fold 正常收纳 2197 条——原「载体墙必拒」测试防已不存在的幽灵，删除；低收益门机制保留，谓词/Healthy/Overflow/ParkRetry 四测继续钉。
- **包130 bundle 棘轮**：3446.5 → 3447.5（实测 3446.7 超 0.2 照先例 +1.0）。

## ⬆️ 升级提醒

1. 覆盖安装即可；写证据门行为变化（同轮 read 即可 edit）为体验增强，无新配置项。
2. 实验室 → 存储组新增「附件剥离」卡与「存量附件迁移」区（实验特性，未稳定档）。
3. 未验证项：GC 手机端联调（进行中）。

## 📦 安装

覆盖安装 `v1.38.3-20261130-2117`；差异全览见 FORK-vs-upstream.md。

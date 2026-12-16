# 架构总览：分层地图与治理现状

> 本文件是 fork 的**系统分层地图**：全局分层、zcode 四层语言对照、横向能力落点、治理现状与差距摘要。
> 门禁操作细节见 [ARCHITECTURE_CONTEXT.md](./ARCHITECTURE_CONTEXT.md)（结构治理门禁说明书）；
> 会话/transcript/ACP 等专题见各自文档。本文件由 tl2282（2026-12-16）补立，中文版先行。

## 一、系统分层地图（现状）

Reasonix CLI（含 desktop 宿主、ACP 入口）按职责分四层。与教科书分层不同，
这里是**先有实装、后补地图**：层与层的边界由结构治理门禁（§四）渐进收紧，
而不是由包目录预先声明。

```
入口层（谁启动、谁装配）
  cmd/reasonix（主入口）· cmd/reasonix-launcher · internal/boot（装配）
  internal/acp（ACP v1 stdio 入口）· internal/serve、servepool（远程服务）
  desktop/（Wails 桌面宿主）· desktoplauncher

交互层（人机界面，不含业务状态机）
  internal/cli（TUI/子命令，148 个非测试文件 / 约 7.3 万行）
  desktop/frontend（React 前端，ts/lib + ts/store + ts/components + ts/app-shell 分层）

应用核心层（业务状态机与调度）
  internal/agent（agent loop）· session / sessioncontext / sessioncontent / sessioninbox
  turncontrol / turnevent / turntrace（turn 生命周期）
  tool + tool/builtin（工具系统）· permission / planmode / runtimepolicy（权限与模式）
  subagentmailbox / collabchannel / collabinbox（子代理与协作）
  memory / checkpoint / recovery（记忆、检查点、恢复）· hook / skill / workflow（扩展）
  jobs / taskmonitor / heartbeatcfg（后台任务）· compact 见 sessioncontext

基础设施层（外部副作用收口）
  store / projectiondb（存储）· proc / shellrun / shellsafe / filelock / readcoord（进程与文件）
  netclient / sysproxy（网络）· provider / boundedllm（模型接入）
  mcplaunch / mcpregistry / mcpinteraction（MCP）· telemetry / runjournal（观测）
  config / secrets / installlayout（配置与安装布局）

契约（跨边界语义收口，目前点状分布）
  internal/plancontract · taskcontract · extensioncontract
  各包导出面（无统一契约归档；`api.go` 命名文件全仓仅 1 处，契约散在包接口里）
```

## 二、对照 zcode 四层语言的映射

zcode `architecture.md`（CLI 架构设计 v2）用四层表达：`contracts / core / adapters / bootstrap`。
两套语言的对应关系与差距：

| zcode 层 | 职责 | rx 落点 | 差距 |
| --- | --- | --- | --- |
| `contracts/` | 跨边界 port/event/error/capability 稳定 schema，单一收口、零业务依赖 | 仅 3 个点状契约包（plancontract/taskcontract/extensioncontract）+ 各包导出面 | **无统一契约层**；跨边界语义散落，新消费者需翻包 |
| `core/` | 业务状态机（session/turn/agent loop/tool/permission/compact/rewind/subagent/mailbox/memory/hooks） | `internal/agent、session*、turn*、tool、permission、subagentmailbox、memory、hook、skill…` | 概念齐备且已实装（含 zcode 待拆的 compact/rewind/mailbox lifecycle）；缺的是显式「core 不碰 I/O」边界约束 |
| `adapters/` | 文件系统/子进程/网络/SQLite/provider/MCP 等副作用实现，只能经 contracts 暴露 | `store、proc、shellrun、netclient、provider、mcplaunch、fileutil*…` | 副作用基本收敛在基础设施包，但「只经契约暴露」未强制；`internal/cli` 仍可直连基础设施 |
| `bootstrap/` | 组合根：装配、入口、进程边界 | `cmd/reasonix、internal/boot、desktoplauncher、internal/acp、serve` | 较清晰；`go-host-import` 红线已保证生产包不反向依赖宿主 |

**读法提示**：zcode 是「先画图纸后施工」（大量接口停在候选阶段），rx 是「先住人后补图」。
上表「差距」列多数是**图纸完备度**差距，不是功能差距；功能面上 rx 反而更全
（zcode 待拆清单里的 Subagent/Mailbox、Compact/Rewind、FileWriteAdapter 等 rx 均已实装并踩过坑）。

## 三、横向能力对照（zcode §5 → rx 落点）

| zcode 横向能力 | rx 落点 | 备注 |
| --- | --- | --- |
| Logger / Trace | `runjournal、turntrace、trajectory、telemetry、crashreport` | trace 贯穿 turn/tool；隐私脱敏走 telemetry 侧约定 |
| Config | `config、runtimepolicy、installlayout` | 层级合并存在；来源追踪弱于 zcode 设计（安全配置溯源未显式） |
| Storage 五层 | `store`（事实）、`projectiondb`（视图）、`attachment/sessioncontent`（大内容）、`config`、`memory` | EventStore=transcript 事件日志 + context sidecar（per_msg_hashes 等），投影可重建且有校验 |
| Feature Gate | `runtimepolicy、ablation` | 本地优先，无远程 gate 依赖 |
| i18n | `i18n` | 错误码/i18n key 没有 zcode 设计的「先稳定错误类型再本地化」分层 |
| Network | `netclient、sysproxy` | 超时/代理/取消收口；provider、MCP、websearch 复用 |

## 四、治理现状（与 ARCHITECTURE_CONTEXT.md 互补，此处只放读数）

- **模块注册表**：`architecture-policy.json` 现登记 **17 个模块、2 条方向红线**；对照 `internal/` 实有 **140 个包**，覆盖率约 12%。
- **硬红线（零存量）**：`go-host-import`（生产包不得 import 宿主）、`go-testonly`、`go-cycles`（internal 导入图禁环）。
- **TS 红线**：`ts-kernel-no-presentation` 15 条存量基线；`--strict` 全量审计报 5 条，均为 kernel/store → components 方向。
- **repolint 棘轮**：单文件 800 行天花板 + 存量基线。`internal/cli` 存量显著超线：`chat_tui.go` 5,103 行、`cli.go` 2,857 行（均属棘轮登记存量）。
- **深导入红线**：`deep-import:<模块>` 机制已建、当前无模块声明 `publicEntrypoints`，即**尚未启用**。
- **依赖面读数**：`internal/cli` 传递依赖 148 个 internal 包（几乎全图连通）；装配关系清晰（`cmd/reasonix/main.go` 直接 import `internal/cli`，生产包不反向依赖宿主）。

## 五、差距与演进方向（摘要）

1. **契约面**：把跨边界语义从各包 `api.go` 收出统一 contracts 面（或按 zcode 模式立契约目录），新接口强制登记成熟度（L0-L3 可选引入）。
2. **分层约束**：四层的「core 不碰 I/O」「adapter 只经契约暴露」目前靠自觉与评审；可借 `directionRules` 把层间依赖写成机器红线（先测存量、登记基线、再渐进收紧）。
3. **瘦身**：`internal/cli` 7.3 万行是历史债务聚集地，按职责拆包（TUI 渲染 / 子命令 / 会话接管 / setup / upgrade）比继续堆叠成本低。
4. **覆盖面**：模块注册表从 17 → 核心包全覆盖，`deep-import` 随 `publicEntrypoints` 声明逐模块启用。

以上每项的**量化差距、代价评估与修复范围候选**见体检报告
[ARCHITECTURE_AUDIT.zh-CN.md](./ARCHITECTURE_AUDIT.zh-CN.md)（同分支交付）。
可视化见 [architecture-overview.html](./architecture-overview.html)（单文件，可离线打开）。

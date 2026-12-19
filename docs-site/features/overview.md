<!--meta title="上游特性（Reasonix 本身）" desc="认识会话、上下文、权限、检查点和多端入口，分清通用能力与 Linearl 增强。" navOrder=1 -->

# 上游特性（Reasonix 本身）

本页介绍从上游继承的基础能力，并标出 Linearl 版的增强。第一次使用请从[安装桌面版](../getting-started/install.html)开始，想查协作、自动驾驶和手机连接可看 [fork 特性](key-features.html)。

## 多模型 · 可组合

- 内置 DeepSeek 预设。可在「设置 → 模型服务」配置兼容的服务地址和模型。
- 可分别为规划和执行选择模型。
- 图片输入、联网搜索等能力取决于模型和服务商配置。

## 会话体验

- 同时打开多个会话，切换转录和轨迹视图。Linearl 版扩展了命令面板，按 `Ctrl+K` 可搜索会话、任务面板和协作中心。
- 会话分支（`/branch`）、切换（`/switch`）、重命名、导出（Markdown / JSON / PDF / 图片）。
- 长会话历史搜索与按需加载更早记录。
- 输入框草稿支持跨重启恢复（fork 增强）。

## 上下文工程

- 启动时提供环境摘要。长会话会先精简旧的工具输出，再按需压缩上下文。
- 自动压缩阈值可配（`reasonix config compact-ratio`，默认 80%）。
- `/compact` 手动压缩，`/context` 查看占用。Linearl 版可按轮显示上下文预算。

## 权限与沙箱

- 普通写入没有既有授权时，Ask 会先要求确认。Auto 和 YOLO 可能直接写入，显式禁止仍有效。Plan 用于先审阅计划，执行前请核对[权限与审批](../getting-started/first-run.html#权限与审批)。
- 可在桌面端管理允许写入的目录（fork 增强）。只给可信任务授予 shell 权限。
- 模型凭据保存在全局目录。项目中的普通 `.env` 文件不享有同等保护，详见[配置项参考](../reference/config.html)。

## 检查点与恢复

- 编辑工具修改文件前可保存检查点（checkpoint）。用 `/rewind` 选择回合并核对可恢复的文件。恢复依赖成功保存的快照，不能保证撤销 shell 命令、超出快照限制的改动或外部操作。
- 会话异常退出后，可尝试重新打开会话。若出现多个恢复副本，Linearl 版提供[预览、比对和合并](../troubleshooting/logs.html#数据恢复)。
- 程序版本切换和会话恢复是不同操作，降级前请先[核对格式并备份](../getting-started/install.html#升级)。

## 扩展与自动化

- MCP server 提供工具、提示词和资源；Extension Protocol Sidecar 可拦截运行时事件、提供 Provider 与结构化 UI，经版本化插件包分发。
- 斜杠命令、hooks、skills 均可用户级自定义。
- 计划任务 / 心跳自动化，每条任务可指定 provider 与模型（fork 增强）。

## 多端

同一本地引擎支持以下使用方式。桌面包、独立命令行和上游扩展的[安装渠道](../getting-started/install.html)不同。

| 入口 | 形态 |
| --- | --- |
| CLI / TUI | 终端交互、一次性任务（`reasonix run`）、脚本化（`-p`） |
| 桌面端 | Wails GUI，项目树 + 多标签会话 + 设置中心 |
| 浏览器 | 本地 serve 或远程网关接入 |
| 编辑器 | ACP 协议接入 VS Code 等编辑器 |

## 下一步

- [fork 特性（三维定位+完整清单）](key-features.html)
- [配置项参考](../reference/config.html)

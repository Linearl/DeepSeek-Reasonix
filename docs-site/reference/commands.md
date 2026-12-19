<!--meta title=命令参考 desc=CLI 子命令、常用启动参数与会话内斜杠命令速查。 -->

# 命令参考

这些命令在终端中运行。只用桌面端可直接查看[首次运行](../getting-started/first-run.html)。完整参数说明见仓库 [`docs/CLI.zh-CN.md`](https://github.com/Linearl/DeepSeek-Reasonix/blob/main-v2-stable/docs/CLI.zh-CN.md)。

## CLI 子命令

| 命令 | 作用 |
| --- | --- |
| `reasonix` | 启动交互式 TUI 会话 |
| `reasonix init` | 显示初始化指引。要生成项目指令文件，在交互会话中使用 `/init` |
| `reasonix setup` | 配置 provider / 模型（`--local` 管理项目配置） |
| `reasonix run "任务"` | 运行一次性任务，支持管道输入。`--auto` 可放行普通写入，详见表后说明 |
| `reasonix -p "问题"` | 只输出最终结果（适合脚本），可加 `--output-format json` |
| `reasonix config currency` | 配置费用展示币种（auto / CNY / USD） |
| `reasonix config compact-ratio` | 配置自动压缩阈值（`--local` 写项目覆盖） |
| `reasonix upgrade` | 本 fork 时间戳构建只检查新版。`--check` 和 `--force` 都不会安装或重装 |
| `reasonix doctor` | 检查配置、桌面派生状态与常见安装问题 |
| `reasonix doctor repair` | 预览配置问题，确认后另加 `--apply` 才会修复 |
| `reasonix acp` | 启动 ACP 后端（VS Code 扩展使用） |
| `reasonix serve` | 启动浏览器接入 |

**一次性任务的权限。** `reasonix run` 与 `reasonix -p` 没有现场审批。默认拒绝未获授权的普通写入。`--auto` 等同于 `--permission-mode auto`，两者不能一起用。Auto 允许普通写入，匹配明确询问规则的操作会被拒绝。YOLO 可以跳过普通询问，但明确禁止、沙箱限制和要求本人当次确认的操作仍受约束。参见[权限与审批](../getting-started/first-run.html#权限与审批)。

**检查更新。** 时间戳构建无法联系发行渠道时也可能返回退出码 0，请读输出确认是否查到新版。随桌面版附带的 CLI 通过[桌面升级](../getting-started/install.html#升级)更新。

## 常用启动参数

| 参数 | 用途 |
| --- | --- |
| `--model NAME` | 选择 provider 或 `provider/model` |
| `--effort LEVEL` | 覆盖推理强度 |
| `--max-steps N` | 工具调用轮数上限；`0` 为自动 |
| `--dir PATH` | 切换 workspace 根目录 |
| `--add-dir PATH` | 增加允许写入的目录（可重复） |
| `-c` / `--continue` | 恢复最近一次会话 |
| `-r` / `--resume [QUERY]` | 会话选择器 / 恢复匹配会话 |
| `--copy` | 复制会话到可写副本继续 |
| `--allowed-tools RULES` | 当前会话额外的权限 allow 规则 |
| `--permission-mode MODE` | 指定启动时的权限模式 |
| `--yolo` | YOLO 模式启动 |
| `--ablate SUBSYSTEMS` | 基准对照：关闭某子系统测成功率归因 |
| `--trajectory PATH` | 记录完整事件流 JSONL（离线回放归因） |

## 会话内斜杠命令

输入框中输入 `/` 唤起命令列表。内置高频命令（权威清单见 `internal/cli/slash_registry.go`）：

| 命令 | 作用 |
| --- | --- |
| `/new` / `/clear` / `/cls` | 新会话 / 丢弃上下文 / 只清屏 |
| `/compact` | 立即压缩上下文 |
| `/context` | 查看上下文占用 |
| `/rewind` | 选择检查点，核对会话和可恢复的文件范围 |
| `/resume` | 恢复历史会话 |
| `/branch` / `/switch` | 会话分支 / 切换分支 |
| `/model` / `/provider` | 切换模型 / provider |
| `/effort` | 调整推理强度 |
| `/preset` | 切换工作模式（别名 `/work-mode`、`/profile`） |
| `/todo` / `/goal` | 待办面板 / 目标持续执行 |
| `/mcp` / `/plugins` / `/skills` / `/hooks` | MCP / 插件 / 技能 / 钩子管理 |
| `/sandbox` | 查看与调整沙箱状态 |
| `/memory` / `/remember` / `/forget` | 记忆查看与写入 |
| `/migrate` | 旧数据迁移（`--from` 指定旧目录） |
| `/export` | 导出会话（Markdown / JSON / PDF / 图片） |
| `/status` | 当前状态总览 |
| `/theme` / `/language` / `/currency` | 外观与本地化 |
| `/verbose` | 详细 reasoning 显示 |
| `/help` | 全部命令帮助 |

除内置命令外，`<Reasonix home>/commands/` 与项目 `.reasonix/commands/` 下的 Markdown 文件也是自定义斜杠命令。

## 下一步

- [配置项参考](config.html)
- [快捷键](../getting-started/shortcuts.html)

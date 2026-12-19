<!--meta title=日志与诊断 desc="定位日志、导出反馈、排查更新失败并保护会话数据。" -->

# 日志与诊断

如果刚才更新失败，先看[应用内更新卡住](#应用内更新卡住)。遇到会话缺失，请先核对[数据目录](../reference/config.html#目录位置)，保留原文件。

## 日志位置

桌面端按 `Ctrl+K`（macOS 用 `Cmd+K`），搜索「打开日志目录」。先记下问题发生时间、版本、系统和复现步骤，再查对应时段的错误。

会话数据与应用日志分开存放。Windows 全局目录默认为 `%APPDATA%\reasonix`，若单独设置了状态目录，请按[配置项参考](../reference/config.html)核对。

## 导出诊断包

命令面板里选择「导出日志」，等待打包完成，打开导出的压缩包检查内容。首次反馈可只提供复现步骤和相关报错。分享前请移除密钥、令牌、账号、私人路径和无关对话。

CLI 的 `--trajectory PATH` 会把运行过程记录为 JSONL，可能包含提问、工具参数和输出。仅在确需分析运行过程时记录，切勿直接公开完整文件。

## 诊断命令

已安装命令行工具时，可在对应项目目录运行下列只读检查。

```sh
reasonix doctor            # 检查配置、桌面派生状态和常见安装问题
reasonix doctor catalogs   # 检查会话及任务索引
reasonix doctor repair     # 预览配置修复
reasonix report list       # 列出本地待处理的 CLI 崩溃报告
```

确认预览结果并备份配置后，`reasonix doctor repair --apply` 才会执行全局配置修复。项目配置需要额外指定 `--project`。如需撤销最近一次配置修复，可用 `reasonix doctor repair --undo`。

## 应用内更新卡住

「设置 → 更新」或顶部横幅提示上次更新未完成（如 `pending update already exists`、`awaiting startup health`）时，按顺序处理。

1. 点击横幅或设置里的「放弃上次更新」，再点「重试」。
2. 没有该按钮或重试失败，保存工作，完全退出应用，重启后再试一次应用内更新。
3. 仍然失败，前往 [Linearl 最新正式发行页](https://github.com/Linearl/DeepSeek-Reasonix/releases/latest)，核对仓库、版本和平台。使用安装器的用户请退出应用，再按原路径**覆盖安装，不要先卸载**。保留安装目录有助于识别上次未完成的更新。本 fork 的发布流程不提供签名保证，来源存疑时请停止。
4. Windows 安装器显示 `Reasonix layout activation failed` 时，展开安装详情，复制 `Reasonix layout activator output:` 下方的错误内容，脱敏后随反馈提交。

若你运行的是时间戳构建，`reasonix upgrade --force` 也只检查新版，不能用来重装。便携版请核对[发行资产和安装方式](../getting-started/install.html)，不要把不同版本的解压文件混在一起。

## 数据恢复

1. 核对当前项目、账号和状态目录。准备修复时先完全退出应用，备份会话目录中的所有文件，包含事件日志、会话快照和相关元数据。
2. 会话和任务的 Catalog 是用于查询的索引。列表为空时可用 `reasonix doctor catalogs` 检查，避免直接删除文件。
3. 若有多个恢复副本，在「设置 → 存储与路径 → 对话版本管理」预览分支、核对记录数，再选择是否合并。合并后重新打开会话，检查较早和最新的消息是否齐全。

旧版本迁移请看[配置项参考](../reference/config.html#旧版本迁移)。手动处理备份前请先了解[会话合并规程](session-merge.html)，只修改一个 `.jsonl` 文件可能无法恢复对话。

## 下一步

- [常见问题 FAQ](faq.html)
- [配置项参考](../reference/config.html)

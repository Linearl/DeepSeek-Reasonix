<!--meta title="常见问题 FAQ" desc="识别 Linearl 发行版，排查模型配置、写入权限、会话恢复和更新问题。" -->

# 常见问题 FAQ

## 安装与版本

**本 fork 和上游是什么关系？**

Linearl 版从 [esengine/DeepSeek-Reasonix](https://github.com/esengine/DeepSeek-Reasonix) 分出，独立维护。两个版本可能共用本地数据目录。切回上游或旧版前先退出应用，备份[配置和会话](../reference/config.html#目录位置)，核实目标版本能否读取当前会话格式。

**怎么选稳定版本？**

以 [Linearl 最新正式发行页](https://github.com/Linearl/DeepSeek-Reasonix/releases/latest) 为准。时间戳标识构建时间，内部测试包也可能使用相同格式。Windows x64 用户建议选择安装器和经典桌面风格。本 fork 的发行流程不提供代码签名，核对来源后再安装。见[安装与升级](../getting-started/install.html)。

**桌面端和 CLI 要分别配置吗？**

默认共用全局配置。若两端看到的模型不同，核对是否使用相同的用户目录、`REASONIX_HOME` 和程序版本。终端里的 `reasonix` 也可能来自上游安装渠道。

## 配置与凭据

**API Key 保存在什么地方？**

模型服务的密钥存放在 `<Reasonix home>/.env`，`config.toml` 只保存对应的变量名。项目里的普通 `.env` 不享有全局凭据文件的读取保护。不要把密钥粘贴到对话、截图或反馈中。见[配置项参考](../reference/config.html)。

**改了项目配置，为什么还在连旧地址？**

一般配置项由命令行优先指定，项目配置通常优先于全局配置。**同名 provider 例外**，优先使用全局定义。检查全局 `config.toml` 中的服务商名称和地址。项目可用不同的名字补充服务商。见[配置优先级](../reference/config.html#配置优先级)。

**从旧版本升级后找不到会话怎么办？**

先核对状态目录是否变更，保留原始文件。需要补迁移时参见[旧版本迁移](../reference/config.html#旧版本迁移)。旧版自定义目录的 `/migrate --from` 只导入会话。

## 日常使用

**命令面板怎么打开？**

按 `Ctrl+K`（macOS 用 `Cmd+K`）搜索会话、任务面板或协作中心。`F1` 打开产品文档。更多操作见[快捷键](../getting-started/shortcuts.html)。

**想减少审批，Auto 会直接改文件吗？**

会。没有额外规则时，Ask 需要确认普通写入，Auto 和 YOLO 可以直接写入。工具规则明确要求询问时，交互式 Auto 仍会询问，`reasonix run --auto` 无人应答会拒绝，YOLO 可跳过普通询问。明确禁止或要求本人当次确认的操作仍受限制。离开电脑前请核对[权限与审批](../getting-started/first-run.html#权限与审批)和[自动驾驶的超时处理](../features/key-features.html#away)。

**刚才的操作可以撤销吗？**

用 `/rewind` 核对可恢复的内容。文件恢复依赖编辑前成功保存的快照。shell 命令的副作用、超出快照限制的文件和已发送的外部消息都不保证能恢复。重要修改前先提交或备份。

**长会话被压缩后，如何保留关键决定？**

把决定写入项目文档或记忆。用 `/context` 查看占用、`/compact` 手动压缩、`reasonix config compact-ratio` 调整阈值。

**多个会话同时写一个项目会互相等待吗？**

默认在同一工作区内串行写入。开启「乐观并行」后，写入时会检查目标内容是否已经发生变化。若两个任务都要改同一文件，建议分开执行，减少返工。

## 故障

**应用更新卡住或提示 pending update？**

先「放弃上次更新」再「重试」，仍有问题时退出并重启。最后再从 [Linearl 正式发行页](https://github.com/Linearl/DeepSeek-Reasonix/releases/latest)下载同平台安装器覆盖安装，**不要先卸载**。详见[应用内更新卡住](logs.html#应用内更新卡住)。

**怀疑配置或安装有问题？**

安装了 CLI 时先用 `reasonix doctor` 检查。`reasonix doctor repair` 默认仅预览配置修复，应用更改需要另加 `--apply`。见[诊断命令](logs.html#诊断命令)。

**会话列表空了或提示 Catalog 损坏？**

先核对数据目录，备份文件后查看[数据恢复步骤](logs.html#数据恢复)。列表索引和原始会话文件用途不同，请保留会话、事件日志和相关元数据。

## 下一步

- [日志与诊断](logs.html)
- [回到首页](../)

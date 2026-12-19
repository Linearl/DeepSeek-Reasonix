<!--meta title=安装 desc="从 Linearl 正式发行页选择桌面安装包，核对平台、签名与更新方式。" navOrder=1 -->

# 安装

打开 [Linearl 桌面版最新正式发行页](https://github.com/Linearl/DeepSeek-Reasonix/releases/latest)，确认仓库名为 `Linearl/DeepSeek-Reasonix`，展开页面下方的 **Assets**。大多数 Windows 电脑使用 x64，选 `Reasonix-windows-amd64-installer.exe`。安装后建议用**经典桌面风格**。

> **下载前请核对来源。** 本 fork 的发布流程生成未签名的桌面安装包和归档，不提供 Windows 代码签名或 Apple 公证。系统提示发布者未知时，请先核对下载地址、版本和文件名。来源存疑就停止安装。

## 桌面端 {#desktop}

先在系统信息里查看处理器架构。下表列出常见资产名，实际可用文件以该次发行页为准。选安装包时跳过 GitHub 自动生成的 Source code 源码压缩包。

| 系统 | 选择与安装 |
| --- | --- |
| Windows x64 | 运行上面的安装器。要用便携版，下载 `Reasonix-windows-amd64.zip`，完整解压后再启动 |
| Windows ARM64 | 选文件名含 `windows-arm64` 的安装器或便携包 |
| macOS | Intel 与 Apple Silicon 均可选 `Reasonix-darwin-universal.dmg`，打开后将应用拖入「应用程序」。也可按架构选对应的 ZIP |
| Linux x64 | Debian 或 Ubuntu 选 `.deb`，需要解压运行时选 `.tar.gz` |

本项目重点验证 Windows x64 桌面版的经典布局。其他平台和布局请先查看对应的发行说明。打开应用后，按[首次运行](first-run.html)配置模型并试发一条消息。

## 系统要求

- 桌面端需要平台对应的 WebView 运行环境。Windows 使用 WebView2，Linux 需要 WebKitGTK。安装桌面包无需准备 Go 或 Node.js。
- 发起对话前需要能访问所选的模型服务，并准备好该服务要求的凭据。

## 升级

在桌面端打开「设置 → 更新」检查新版。也可以从 [Linearl 正式发行页](https://github.com/Linearl/DeepSeek-Reasonix/releases/latest)下载同平台安装器。先保存工作，退出应用，再覆盖安装。更新卡住请按[更新故障处理步骤](../troubleshooting/logs.html#应用内更新卡住)操作，**不要先卸载**。

时间戳构建的命令行工具运行 `reasonix upgrade` 时只检查新版。`--check` 和 `--force` 都不会安装或重装。请看输出区分「已是最新」「发现新版」和「暂时无法检查」，网络失败也可能返回退出码 0。要更新随桌面版附带的命令行工具，请更新桌面版。

**准备降级或切换到上游版本时**，先退出应用，备份[配置和会话目录](../reference/config.html#目录位置)，再核对目标版本的存储格式。旧版可能拒绝加载升级后的会话。请保留能读原数据的程序和备份，避免让旧程序直接操作唯一副本。

## CLI / TUI {#cli}

需要 Linearl 版的命令行工具时，先看桌面包内是否附带 `reasonix`，或按下面的源码步骤构建。发行页未必另列独立 CLI 压缩包和 `SHA256SUMS`。

以下是**上游项目**的终端安装渠道。只在明确需要上游 CLI 时选择其一，安装后注意检查终端实际调用的是哪个版本。

```sh
npm i -g reasonix
brew install esengine/reasonix/reasonix   # macOS
```

## VS Code 扩展 {#vscode}

上游扩展会调用本机的 `reasonix acp` 后端。使用前确认终端能找到你想使用的 CLI，并核对扩展版本与后端的兼容性。

- VS Code 可从 [Visual Studio Marketplace](https://marketplace.visualstudio.com/items?itemName=SivanLiu.reasonix-agent) 获取。
- VSCodium 或 Eclipse Theia 可从 [Open VSX Registry](https://open-vsx.org/extension/SivanLiu/reasonix-agent) 获取。
- 扩展 ID 为 `SivanLiu.reasonix-agent`。

## 从源码构建 {#source}

准备 Git、Make、兼容的 shell 与 Go 工具链。当前仓库要求 Go 1.26，具体版本见 `go.mod`。以下命令从本 fork 的稳定分支构建 CLI。

```sh
git clone --branch main-v2-stable https://github.com/Linearl/DeepSeek-Reasonix.git
cd DeepSeek-Reasonix
make build      # CLI 输出到 bin/reasonix 或 bin/reasonix.exe
```

如需交叉编译 CLI，可另运行 `make cross`。构建桌面端还需 Node.js 24、pnpm 10、平台 WebView 开发依赖及 Wails CLI。请先查看 [桌面构建说明](https://github.com/Linearl/DeepSeek-Reasonix/blob/main-v2-stable/desktop/README.md)，再从仓库根目录运行以下命令。

```sh
make wails-install
cd desktop
wails build
```

## 下一步

- [首次运行 · 配置模型并检查连接](first-run.html)
- [快捷键 · 打开命令面板和设置](shortcuts.html)

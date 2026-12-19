<!--meta title=配置项参考 desc=Reasonix 配置文件位置、优先级、常用分区与凭据存放规则。 -->

# 配置项参考

桌面端和命令行默认共用全局目录（Reasonix home）。如果两边的模型列表或会话不同，先核对它们实际使用的目录。完整路径说明见仓库 [`docs/CONFIG_PATHS.zh-CN.md`](https://github.com/Linearl/DeepSeek-Reasonix/blob/main-v2-stable/docs/CONFIG_PATHS.zh-CN.md)。

## 目录位置

| 平台 | Reasonix home |
| --- | --- |
| Windows | `%APPDATA%\reasonix` |
| macOS | `~/.reasonix` |
| Linux | `~/.reasonix` |

- `REASONIX_HOME` 适合测试或便携使用，可把配置、状态和缓存等放在指定目录下。
- `REASONIX_STATE_HOME` 只改变会话、归档、记忆等运行状态的存放位置（下表的 `<state root>`），全局配置和凭据仍在 Reasonix home。
- `REASONIX_CACHE_HOME` 可覆盖缓存目录。Windows 默认使用 `%LOCALAPPDATA%\reasonix\cache`。

备份前请先退出程序。若设置过独立状态目录，请把它和全局配置目录一起备份。备份可能包含凭据和对话内容，请妥善保管。

## 目录内容速查

| 数据 | 路径 |
| --- | --- |
| 全局配置 | `<Reasonix home>/config.toml` |
| 全局 provider 凭据 | `<Reasonix home>/.env` |
| 全局斜杠命令 | `<Reasonix home>/commands/` |
| 全局 skills | `<Reasonix home>/skills/` |
| 全局 hooks | `<Reasonix home>/settings.json` |
| 会话 | `<state root>/sessions/` |
| 归档 | `<state root>/archive/` |
| 记忆 | `<state root>/memory/` 与 `<state root>/projects/` |

## 配置优先级

同一选项在多处设置时，多数普通配置项按以下顺序取值，越靠前优先级越高。

```text
命令行参数
> 项目 ./reasonix.toml
> 全局 <Reasonix home>/config.toml
> 兼容读取的旧全局配置
> 内置默认值
```

**同名模型服务商是例外。** 合并 `[[providers]]` 时，用户全局定义优先，项目只能补充全局没有的名称。例如全局和项目都定义了 `name = "work"`，只改项目里的 `base_url`，连接地址仍取全局定义。需要仅给当前项目换地址时，可用另一个名称添加服务商，再选择该服务商的模型。这个规则只针对服务商合并。

## 全局 `config.toml` 常用内容

下列片段用于辨认配置字段。请按实际开通的服务和模型填写，保留自己的现有配置。

```toml
config_version = 1
default_model = "deepseek/deepseek-v4-flash"
language = "zh"

[ui]
theme = "auto"
show_turn_usage = true        # TUI 每轮 token/费用回执

[desktop]
provider_access = ["deepseek"]

[[providers]]
name        = "deepseek"
kind        = "anthropic"
base_url    = "https://api.deepseek.com/anthropic"
models      = ["deepseek-v4-flash", "deepseek-v4-pro"]
default     = "deepseek-v4-flash"
api_key_env = "DEEPSEEK_API_KEY"
web_search  = true
```

- **API Key 只保存在全局 `.env`**。`config.toml` 里使用 `api_key_env` 指向密钥名。仅在项目 `.env` 或终端环境里设置同名变量，不能替代全局凭据。请通过「设置 → 模型服务」或 `reasonix setup` 保存密钥。
- 自定义 provider 的 `api_key_env` 由名称稳定生成（如 `LOCAL_GATEWAY_API_KEY`），同名 provider 重启后仍读同一凭据槽位。
- 桌面端自定义 provider 表单里的「API 地址」按完整请求地址写入 `request_url`，不会被追加路径。

全局凭据文件受到读取保护。项目内的普通 `.env` 不享有同等保护。Windows 上尤其要谨慎授予 shell 权限，只允许可信命令，分享日志前移除凭据。

## 常用配置命令

```sh
reasonix config currency           # 查看/设置费用展示币种（auto|CNY|USD）
reasonix config compact-ratio      # 查看/设置自动压缩阈值（30–85%，默认 80%）
reasonix config compact-ratio --local 75   # 写入项目级覆盖
```

## 旧版本迁移

v1.8.1 起启动时自动做一次性非破坏性迁移（旧文件保留）。补救场景在任意前端运行 `/migrate`；旧 v0.x 自定义数据目录用 `/migrate --from "D:\OldReasonix"`（只导入 sessions）。

## 下一步

- [命令参考](commands.html)
- [日志与诊断](../troubleshooting/logs.html)

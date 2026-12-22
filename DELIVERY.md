# tl2421 交付回执 · 通知/投票定向推送筛选——rx 端拉取带身份参数（方案 A，P2）

- 分支：**feat-tl2421-targeted-push**（wt-tl2421，基线 main-v2-stable@dbc8124916）
- commit：见分支 tip（单笔提交，源码+测试+本回执同笔）
- NAS 端已先行实现完毕（本件只落 rx 端 §5 改动清单）；客户端零过滤逻辑，过滤全在服务端

## 改动清单（任务书 §5 逐条）

| # | 任务书要求 | 落点 |
|---|---|---|
| 1 | fetchNotifications/fetchPolls 的 getJSON URL 追加 `?install_id=<id>&platform=<os/arch>` | `desktop/internal/desktop/devnotify/poller.go`：新增 `fetchURL(base, path)` 统一拼参（`net/url.Values` 编码），两个 fetch 都走它 |
| 2 | 复用 PollerConfig.InstallID | 直接复用，未动签名 |
| 3 | platform 复用 telemetry 的 os/arch 拼装，抽公共函数或小复制，禁新依赖 | `desktop/telemetry_app.go` 新增 `beaconPlatform()`（返回 `runtime.GOOS + "-" + runtime.GOARCH`），beacon 信封（binds_diagnostics.go deliverBeacons）与 poller 装配（dev_notify_app.go）共用，两通道不漂移；零新依赖（runtime/net/url 均 stdlib） |
| 4 | VotePayload 之外不新增身份字段 | 未加 wire 类型字段；仅 `PollerConfig` 加 `Platform string` 配置项（进程内，非上送 JSON 新结构） |
| 5 | 拉取失败降级行为不变（fail-closed silent-degrading） | PollOnce 失败保缓存逻辑逐字未动；身份不可用只省参数（→服务端匿名口径），fetch 本身不因身份失败 |

## 隐私语义（任务书 §3）

拉取从匿名升级为带匿名 UUID install_id + os/arch platform，与同进程既有先例同级（vote 已带 install_id+public_ip、beacon 已带 install_id+platform），无实质扩张。出包时 release notes 注明一句。

## 验收读数（devnotify 包 `-count=1 -v` 全绿，10/10 PASS）

新增 4 用例（`desktop/internal/desktop/devnotify/devnotify_test.go`）：

| 用例 | 钉住什么 | 读数 |
|---|---|---|
| `TestPoller_FetchCarriesInstallIDAndPlatform` | **URL 带参+平台全串**：/t/notifications 与 /t/polls 各恰好一次请求，`install_id` = telemetry uuid、`platform` = `windows-amd64`（os/arch 全串 dash 形，非 slash 形）、无多余参数 | PASS |
| `TestPoller_FetchBackwardCompatNoParams` | **向后兼容**：无 InstallID/Platform 的旧版形态 → 两端点 RawQuery 逐字为空（=任务书 §4.2 匿名请求，服务端只回无定向条目） | PASS |
| `TestPoller_InstallIDFailureDegradesToPlatformOnly` | 降级路径：install_id 取失败 → 该参数省略、platform 仍在（`platform=darwin-arm64`），fetch 不因身份失败 | PASS |
| `TestPoller_TargetedFilterEndToEnd` | **端到端一条**：mock 服务端按 §4.2 过滤——带匹配 install_id 的 poller 收到 定向+广播 两条；无参旧客户端只收广播一条（禁回退全量）；**B1 反向断言**：带 install_id 但不在定向列内 → 拿不到定向件（过滤被绕过即红）；客户端存服务端原样返回（零客户端过滤） | PASS |

既有 6 用例（启动零同步拉取/已读去重/action 白名单/投票捎带/IP 解析降级/NAS 不可达静默）全绿未破。

## 门禁读数

- **go vet**（`./internal/desktop/devnotify/` + desktop 根包）：**0 诊断**（VET_OK；曾抓出 telemetry_app.go 缺 runtime import 一处并已修——devnotify 包测试覆盖不到主包，vet 是唯一能拦它的门）
- **repolint 严格模式**（不带 -update）：**exit 0 clean**（6374 baselined + 82 desktop baseline 豁免 + 1 procenum 豁免，与基线持平；新增字段注释曾 4 行超 3 行上限红、总账 22569>22568，当场缩到 3 行清红，**未走 -update**）
- **包级测试**：devnotify 全包 10/10 PASS；desktop 根包受影响面（`-run 'Telemetry|Beacon|DevNotify'`）PASS 24.8s；根包全量测试未跑（改动仅注释函数抽取+装配接线+import，vet 已全包编译过）
- **gofmt**：5 个改动文件 clean

## 改动文件

- `desktop/internal/desktop/devnotify/poller.go`（+Platform 字段/+fetchURL/getJSON 参数名 url→rawurl 防包名遮蔽）
- `desktop/telemetry_app.go`（+beaconPlatform()/+runtime import）
- `desktop/binds_diagnostics.go`（信封 Platform 改走 beaconPlatform()，1 行）
- `desktop/dev_notify_app.go`（装配加 Platform: beaconPlatform()，4 行）
- `desktop/internal/desktop/devnotify/devnotify_test.go`（+4 用例）
- `DELIVERY.md`（本回执）

## 破坏即红对照（任务书 §6 rx 侧可测半边）

- B1「带 install_id 但定向不含它→不返回」：端到端用例 outsider 分支（rx 侧半边；服务端本体在 NAS 端验收）
- B2「匿名请求回全量→红」：端到端用例 legacy 分支（mock 服务端匿名只回无定向件，若客户端兼容路径回归导致行为变化即红）
- B3/B4：NAS 端过滤逻辑与本件无共面（客户端无 target 列概念，不适用）

## non-goals 遵守

未做客户端过滤、未动 /t/beacon 统计链路与 /purge、未动通知 UI、未加账号/版本范围筛选、VotePayload 未动。

# Reasonix Fork 桌面版 1.38.3-20261220-1031 — Release Notes（包165 内部包）

> 基线：包164 = `1.38.3-20261219-1830`（出包点 5262811cc1，已装机验收 1830 healthy）。
> 出包点：`main-v2-stable` tip = `be1b6e49d9`；范围 5262811cc1..be1b6e49d9 = **4 支滚合**（+随件群：repolint 基线逐滚/desktop-dep grandfathering/bridge 登记 event 6/判例注释修正）。

## 本包主线：读侧性能终局 + GC 联调缺口批 + 分组写入治理

### ⚡ tl2171 读侧流式解码三期：byte-offset 增量投影（merge 929d66813b）

events-cursor 型侧车（~300B：offset+ordinal+锚）——断点续放终局形态：恢复会话不再从 0 重放，从上次读取位置续读。惰性建索引=首载重放副产品零额外解码；strict size+mtime 双锚；damaged/缺失/截断/字节翻转/offset 越界/脏尾/跨机错位六场景全部安全回退全量重放（删侧车文件即回旧路径，DP-0032 零违序——凭据零落盘、既有 sidecar 校验链零触碰）。评估双门前置（tl2170 二期 verified+sidecar 代价评估经用户拍板）。装机复验点=大会话重启后首载耗时（对照打点）。

### 🤝 tl2377 GC 联调缺口 A+B（merge cd22765e7b）

- **缺口A**：虚拟项目 `GET /p/<id>/models` 路由上线（handleVirtual 白名单）——GC 代理模式模型菜单从 501 变真实列表，与项目级同构（BuildModelsView 单实现 SSOT，同 config 下逐 entry DeepEqual 对拍实证）。
- **缺口B**：models 响应每 entry 补 `effort` 域（键集=桌面 EffortDomainView 惯例 supported/levels/aliasFold；真源=EffortMenuDomain，不可 honour 的档位不进菜单）——GC 端 effort 按模型动态过滤（tl2375）数据源到位。

### 🗂 tl2358 会话分组写入复用版本重试（merge 75ddee570e）

冲突后保留按标题选择的意图：加入/单移/批移三路径全部迁入 session 域共用 mutateSessionGroupsCas[R] 唯一版本重试循环（**Go 分组重试实现 4→1**）。根因修复=冲突重读按原始 id/title 查找不换锚（原缺陷：第二轮把按标题查找偷偷换成上轮生成的临时 ID，同名异 ID 组场景把主题塞错组）；必测矩阵六行 25 条全 PASS（含同名异 ID 冲突注入×3）。

### 🤖 tl2382 /composer-profile 支持 autopilot 协作档（merge be1b6e49d9）

GC 联调缺口 D——serve 端点补齐第四协作档：偏好门（[desktop] 偏好未开 autopilot 不生效档位回落，无界无人值守绝不隐式启动）+隐含 yolo（自动满足前置，assumed yolo 留痕）+goal×autopilot 合法同开（dim-2 存活，合成标签 plan>goal>autopilot>normal 仅为展示层）+运行时五参数偏好派生+X4 判据锚日志。全部组合现成 posture 入口（ApplyComposerProfile 签名零动）。GC 端 tl2380/2375 零改动。

## 门禁读数（实录）

- 每滚 integrity（885/885→888/888 锚随迁）+repolint 逐滚；**本包起 repolint 严格模式进滚合门禁链**（AGENTS.md 10c：检出不带 -update、EXIT 用 PIPESTATUS 读真码——tl2358 判例固化，检出点从 pre-push 提前到交付+滚合点）。
- tl2358 曾触发 desktop-dep 增量门（session→tabcore 第 34 条）——orchestration 引用唯一通道=desktop-dep-baseline 手编 grandfathering（CrossDomains 只管域↔域，判例已入册 AGENTS.md 10c+memory）。
- 各支合并树定向复跑全绿：tl2171 cursor 族 8/8+store 侧车三链/tl2377 TL2377 六件（serve 3+servepool 3）+501 对偶/tl2358 GroupRetry2358 14 PASS+旧四项保形/tl2382 九件（serve 6+control 3）+既有 composer-profile 保形。
- 预存申报：app-method 棘轮 2080>2041（勘查点同值基线红非本件）/control 包默认 10m 超时不够（负载时长特性，45m 档绿）/30m 档本机边缘抖动（装机候空闲档）。

## 挂账

- 缺口C（代理模式 tabs 桥模型/权限切换动作）：缓，候 GC 代理模式实测确认直连不够用再立项。
- GC 联调六验证点（gc线 已备，GC debug 包已装平板）：模型切换/effort 动态过滤/autopilot/协作 4 档/移除接管后代理模式全链路/懒加载分层。
- tl2322 readBack 键转正观察 20270101 到期（监控归协调线）；tl2318 readBack 五点重核候到期一并。

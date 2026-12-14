# DeepSeek-Reasonix（Linearl 维护分支）

> **上游项目见 → [esengine/DeepSeek-Reasonix](https://github.com/esengine/DeepSeek-Reasonix)**。
> 本仓库是其**长期维护的功能超集分支**：早期追齐上游版本；上游转入仅维护态并于 2026-11-12 公告停止维护后，本 fork 转为**独立演进**——持续修复与优化，并承载上游未合并的体验与效率特性。
> 版本节奏：`1.38.3-YYYYMMDD-HHMM` 时间戳构建，每包配 release notes。

## English TL;DR

A **long-term maintained, feature-superset fork** of [esengine/DeepSeek-Reasonix](https://github.com/esengine/DeepSeek-Reasonix):

- **Independent evolution.** We tracked multiple major upstream releases before upstream went maintenance-only; upstream has since announced end of maintenance (2026-11-12). Today we cherry-pick the fixes worth having instead of merging whole releases, and no longer file upstream issues/PRs.
- **Stability first**: timestamped builds (`1.38.3-YYYYMMDD-HHMM`) with per-build release notes, machine-level verification, and default-off experimental switches so the default experience stays predictable.
- **Track record**: 95 issues + 84 pull requests contributed upstream before it closed; everything not merged upstream stays maintained here.

**How we develop it**: benchmark against the best and judge for ourselves; observability first (stability means a bug can be *seen, located, and proven*); automation (autopilot, multi-session collaboration, a human-AI split with the zcode execution line); and self-iteration — the agent is a daily user too, but **a human still decides what gets adopted**.

---

## 中文速览（TL;DR）

- **上游功能的超集，已独立演进**——早期追齐过多个大版本；上游 2026-11-12 停止维护后不再整批跟进、也不再向上游提 issue/PR，改为按需 cherry-pick 修复、吸收机制。上游有的我们基本都有；我们有的（多会话协作、项目分组、群聊、autopilot…）上游不一定有。
- **长期维护**——不是临时补丁仓：持续 bug 修复、体验优化、装机级验证；**发版节奏约每周一包**。**重点维护 desktop 桌面版**（CLI 改动随源码进仓库，不单独出包）。
- **累计向上游贡献 95 个 issue + 84 个 PR**（上游关闭反馈通道前）；对上游有价值的修复留在这里长期维护。

## 介绍视频

**2 分 03 秒看完这个 fork**——为什么存在、与上游的关系、独有特性一览：[▶ 播放介绍视频](https://linearl.github.io/DeepSeek-Reasonix/)（文档站首页内嵌播放）。

---

## 1. 为什么会有这个分支（摘要）

上游 `main-v2` 在 1.35~1.38.12 与 Electron 迁移期两轮问题爆发（大量 crash/regression/升级断裂，issue 曾批量关闭而非修复），**1.38.3 是两轮爆发之间的稳定窗口**——本 fork 停留此基线（Wails），把稳定性做扎实。我们需要的能力（项目分组、颜色筛选等）长期得不到上游合并，追齐版本的冲突成本也高于收益，因此从「追齐」转为「独立演进」：好修复照 cherry-pick，不再整批合并。

> 完整历史、定位与开发方法（含标杆对标、可观测性优先、自动化与自迭代的完整论述）见 **[docs/PROJECT-BACKGROUND.zh-CN.md](./docs/PROJECT-BACKGROUND.zh-CN.md)**。

## 2. 独有改进一览

按主题归纳（逐版本明细见 [`release-notes/FORK-vs-upstream.md`](./release-notes/FORK-vs-upstream.md) 差异台账 22 张版本表）：

| 主题 | 你能得到什么 | 入口 | 主维度 |
|---|---|---|---|
| **多会话协作** | 同时指挥多个 AI 分身干活：从**左下角·协作中心**进——给其他会话发消息、派任务、看谁在线、**开群聊拉群讨论**、收发文件，像拉群一样组织分工；**群聊可重命名/置顶/搜索定位、审批信全留痕、一键导出诊断日志包、副管理员建群+人类免扰开关；steer/合并消息/跨会话转发中的技能指令显示徽章；任意来源长消息可折叠**；**GC 手机端经网关查主工作区会话可用**（冷启动 503 排队共享+真实数据面+网关告警刷屏治理；GC 端分组树与桌面对齐+缓存命中）▲ | 左下角·协作中心 | 好用 |
| **上下文与压缩** | **冷对话压缩双通道**——①项目右键菜单**一键压缩冷对话**（超过指定时间的老对话，用更省的模型压），②**冷却前自动预压**（用对话原模型压好，下次启动成本更低、不卡首响）；**局部压缩**（聊天中途精准补压，不动最近内容，保持短上下文，更经济，模型注意力更集中）；**大对话压缩不再白烧**（超限自动走分块不试错+分段进度悬浮可见+换会话秒级止损）+ **冷启动秒级算准上下文**（不再误报超限）；**首屏 JS 体积 -33%**（非首屏功能按需加载，打开更快更省）；右上角按钮、输入框 `/compact`、远程接口等多处入口任选，效果完全一致；压缩进度随时可查 | 默认生效 + 实验室·提效 | 高效 |
| **项目与会话管理** | 支持将多个项目归入一个**项目分组**，项目内会话支持**会话分组**且会话分组可嵌套；**对话可跨项目迁移**；项目支持标颜色快速筛选；删错了从回收站一键恢复；**工作区支持远程（SFTP）文件浏览**——双栏目录树+富只读预览，不用把文件拉到本地；**大目录不再卡死爆错**——万级条目虚拟化（只渲染可见行）+分块渐进上屏（进度条可见）+传输超时放宽+中断不丢已收条目+缓存手动刷新；**ReadDir 分页流式（每页 400 条短突发+「加载更多」）+重连指数退避熔断（135 轮风暴封死）** ▲ | 默认生效 + 实验室·界面 | 好用 |
| **任务面板** | 内置任务管理模块，包含技能（提供脚本工具供外部 agent 工具使用）和工具列表（reasonix 优先使用内置工具），按 **Ctrl+Shift+K** 打开任务总览（或通过命令面板访问）：所有任务的编号、状态、优先级、标题一张表看完，搜索即达；干到哪一步一目了然 | 实验室·可观测性 | 透明 |
| **记忆系统** | AI 记得住你说过的话：重要偏好自动记住、跨会话也能想起；**比原版多一层自动机制**——相关记忆到点自动召回、旧记忆自动降权保鲜，不用手动翻；记忆可检索、可翻旧账、可一键清理归档 | 默认生效 | 好用 |
| **实验室（实验特性）** | 新功能先试后用：所有实验特性集中一页，分**稳定 / 推荐 / 可选 / 未稳定**四档标注——稳定档多数已替你默认开好（个别如「完全访问」按你的需求自选），开关旁写明何时生效、如何回退，随时试随时关；支持**一键批量打开推荐档**，不用逐个开；**全量条目可搜索**（pane 内条目如「级联审批」也已收录，别名精确+子串两段匹配） | 设置→实验室 | 透明 |
| **更新与版本** | 更新无感：下载、铺包、重启一气呵成；出问题可一键切回旧版本；每个版本都有公开的更新清单；**可管理的匿名使用统计（遥测）**——只收集版本/平台/功能计数用于体验精简，不碰对话内容，设置→更新→更新偏好随时开关 | 设置→本地服务 | 好用 |
| **启动与性能** | 打开更快：同一项目的对话启动**从 33 秒缩到 1 秒内**可交互——原理是同一项目里第一个对话初始化后，后续对话**直接复用已建好的运行环境**，不再重复初始化；多个标签同时开不互相卡；**大会话切标签页不再卡顿**（单次持锁 850ms→10ms，约 80 倍）；**大会话重开缓存命中提速约 9 倍**（增量摘要恢复），命中/未命中原因日志一行可查 ▲ | 默认生效 | 高效 |
| **稳定性** | 更少崩溃、更少卡死：崩溃前有两道防线自动止血；回合卡住超过 45 秒自动干预、不再无限转圈；回合结束后状态条即时落「已工作」、不再滞留「工作中」，停止按钮不再空转（45s 收尾看门狗）；**白屏崩溃从泵类源头根治（#185 机制上不可达）**；**远端会话流式同源根治（#185 定时炸弹消除，流式渲染 -99%）**；**投影失效不再全量回退**（书签锚定恢复，重开零 LLM 钱）；**压缩中收消息不再整轮作废（分段数档位制 31→7）**；**压缩中切页回来进度卡恢复**；**大会话重开不再静默挂死（hydrate 60s 看门狗）**；**压缩分段数回归合理（31 段过细→7 段档位制）不再整轮作废白烧（分段进度悬浮可见）**；重复显示的消息从机制上根治；**消息重复/被顶掉复发第二根收口（在场证据门+丢弃埋点可查证）**；整理、移动会话时内容先备份再操作、**不会覆盖丢失**；**跨项目 @ 引用 v2——外部文件路径直接注入本回合、坏路径两类明确提示（消息照发）不再静默失败** | 默认生效 | 好用 |
| **存储治理** | 聊天记录自动瘦身：久不用的旧对话自动**压缩归档**，体积省 99%（实测 **737MB → 8.4MB**）——翻旧对话内容一点不少、照样秒开 | 默认生效 | 高效 |
| **成本口径** | 花费看得明白：所有页面的费用数字口径一致、不再两处对不上；时间、资源单位可按你的习惯切换显示 | 设置项 | 透明 |
| **安全** | 第三方依赖漏洞持续清零（安全告警批次治理）；内容拦截发生时自动保留现场，出问题能快速查清为什么 | 内部流程/设置 | 透明 |
| **经典布局保留** | 老用户不迁就：经典布局**完整保留**——多数特性都做在经典布局上；**多标签页同时开多个对话**，同类工具里独一份 | 布局切换 | 好用 |
| **界面打磨** | 细节更顺眼：侧栏不再漂移错位、跳转条不遮挡内容、状态提示更清爽无干扰、模型选择一眼可读；收起右栏后标题栏三点贴边跟随、右栏上下文窗口徽章文案精简（hover 存全称）；**消息流留白五档分档不再贴合、群聊面板跳底钮+关键字搜索、合并消息自动折叠、右上角按钮不再重叠、dock 标签三档自适应；任务/历史/收件箱大列表虚拟化（500+ 项滚动 30-57 FPS）**；**对话链回放可读全文并搜索；三处搜索（项目栏/设置/任务面板）历史记录统一+命中高亮直接画词；标签页总览卡片化（最后活动时间+类型图标）** | 默认生效 | 好用 |

## 3. 安装与使用

1. **下载**：[Releases](https://github.com/Linearl/DeepSeek-Reasonix/releases) 选 `1.38.3-YYYYMMDD-HHMM` 时间戳包（每包配 release notes）。**推荐使用最新正式 Release**。
2. **升级**：覆盖安装即可；回滚用 状态栏「快速切换版本」按钮（需先在 设置 → 实验室 开启「重启更新」），或安装旧时间戳包。
3. **特性开关**：改变体验的新特性默认关闭，位于 设置 → 实验室；性能/稳定性类内部改进直接生效。
4. 存储格式与官方版兼容；**不要回退到 1.34/1.38.1 以下**（会话格式单向升级，旧构建拒绝加载，文件不损坏）。

> **推荐「经典桌面风格」**：fork 特性以经典布局为基准开发，其他布局（workbench 等）功能可能略有缺失。

## 4. 开发方法（摘要）

一句话版：**向最好的学但独立判断**（机制不合用就拆，如 recovery fence 在六家竞品中无对应即移除）；**可观测性优先**（bug 要能被看见、定位、证明）；**自动化**（autopilot、多会话协作、zcode 执行线的人机分工）；**自迭代**（agent 也是日常用户，主动报告与立项）——但**采纳与否由人决定**。

> 完整版（3.1 标杆对标 / 3.2 观测与反馈 / 3.3 组织方式）见 **[docs/PROJECT-BACKGROUND.zh-CN.md](./docs/PROJECT-BACKGROUND.zh-CN.md)**。

## 5. 仓库结构与构建

| 路径 | 说明 |
|---|---|
| `FORK.md` | 结构化纪律（开发判据/新特性规范/出包检查清单的权威文件） |
| `release-notes/` | 每包增量 notes + `FORK-vs-upstream.md` 逐版本差异台账 + `WRITING-GUIDE.md` 写作规范 |
| `docs/` | `RELEASE-GUIDE.zh-CN.md`（发版流程）· `PROJECT-BACKGROUND.zh-CN.md`（项目背景完整版） |
| `scripts/check-fork-integrity.mjs` | 合并上游后的完整性核对（每次合并必跑） |
| `scripts/check-architecture.mjs` | 结构红线（基线增量报告） |
| `desktop/` | 桌面端（独立 Go module + 前端） |

### 从源码构建

```bash
bash scripts/desktop-build.sh windows/amd64 <版本号>   # wails 官方管线 + ldflags 版本注入，产出 NSIS 安装器
```

构建依赖 wails CLI + NSIS；agent 环境需注入 `~/go/bin` 等 PATH（详见 `docs/RELEASE-GUIDE.zh-CN.md`）。构建前先更新对应 release notes。

## 6. 欢迎提 issue

- **在这个仓库提**：使用体验、bug、特性建议都欢迎——响应快、装机验证、修复直接进时间戳包。
- **建议用内置 gh 技能提**：让 agent 先做问题分析（日志取证、源码定位、复现步骤）再产出高质量 issue/PR——分析到位的修得快。
- 报 bug 附上：时间戳包版本 + 复现步骤 + `logs/desktop/desktop.log` 片段，能大幅缩短定位时间。
- 上游已于 2026-11-12 关闭反馈通道，**不再向上游提 issue/PR**；有价值的修复会留在本仓库持续维护。

---

*本 fork 与上游 DeepSeek-Reasonix 并行维护；上游项目介绍与授权协议见 [上游 README](https://github.com/esengine/DeepSeek-Reasonix#readme)。*

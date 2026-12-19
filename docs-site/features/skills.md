<!--meta title="内置 skill 介绍" desc="按用途查找内置技能，了解何时点名、需要什么条件，以及怎样安全地先查后改。" navOrder=4 -->

# 内置 skill 介绍

技能（skill）是一份可以复用的操作说明。遇到对应场景，助手可以按需加载。想指定做法时，直接在普通会话里点名。下面按五类列出当前源码内置的 23 个技能，旧安装包中的清单可能不同。

## 先试一次任务查询 {#tasklist}

打开[任务面板](key-features.html#tasks)，确定要查全局库还是某个项目库。在对应工作区的会话里提出要求，例如下面这句。

> 请用 ll-tasklist-management 查当前项目中优先级为 P1、仍在进行的任务。只列编号和标题，不修改任务库。请说明查的是哪个项目。

把结果和面板中的同一数据源、同一筛选条件对照。技能提供的是操作步骤，仍需要可用的任务库、`tl.py` 和相应的访问权限。缺少条件时，先确认工作区和工具路径，避免直接改动数据库文件。

## fork 开发流程（7 个） {#workflow}

这些技能用于维护 fork 和安排迭代。只想使用桌面版时，可直接看[关键特性详介](key-features.html)。

| 来源 | skill | 用途 |
| --- | --- | --- |
| fork | `ll-workflow-core` | 从统一入口选择需求、开发、审计、修复或分支管理等流程 |
| fork | `ll-fork-guide` | 了解 fork 的开发约定、构建检查和交付流程。当前产品取舍见[项目宪法](https://github.com/Linearl/DeepSeek-Reasonix/blob/main-v2-stable/CONSTITUTION.md) |
| fork | `ll-iteration-intake` | 迭代收口（阶段 1/3）：把意见箱、崩溃残留、性能告警、tasklist 状态、上游动向扫成需求初稿 |
| fork | `ll-iteration-plan` | 迭代规划（阶段 2/3）：需求排序、定单轮开发范围、会话分工、分支与验收标准 |
| fork | `ll-iteration-dev` | 并行 worktree 开发（阶段 3/3）：主会话分解任务、建 worktree、派开发会话、拉取式收货、合并与发版 |
| fork | `ll-iteration-audit-fix` | 跨会话对抗式审计与修复：「查找者 / 对抗审查者」对子逐范围审计，审计阶段严格只读 |
| fork | `ll-iteration-review` | 方案评审三档分级：S 轻量迭代 / M 标准互评 / L 重专家团双提案双复查 |

## 协作与版本管理（4 个） {#collaboration}

| 来源 | skill | 用途 |
| --- | --- | --- |
| fork | `ll-tasklist-management` | 用任务管理脚本查询、立项、更新状态和检查任务库，见[查询示例](#tasklist) |
| fork | `ll-zcode-collaboration` | Reasonix 与 zcode 协同开发流水线：handoff 书写、心跳+留言板通信、并行子代理逐件交付、逐件审计不攒批 |
| fork | `ll-update` | 在已配置的版本目录中准备和切换桌面程序，切换前先备份会话数据 |
| fork | `desktop-automation` | 桌面版 UI 自动化自验：在受信任的调试环境用 Playwright 做导航、点击、截图与断言 |

## 通用工程实践（6 个） {#engineering}

| 来源 | skill | 用途 |
| --- | --- | --- |
| fork | `gh-issue-submit` | 提交高质量 issue：发现仓库模板、查重（含已关闭）、源码调研定位根因并给分级修复建议 |
| fork | `gh-issue-triage` | issue 分诊闭环：收集、分类、修复、以测试与 commit 验证，只有带证据才关闭 |
| fork | `collect_issues` | 把本地意见箱的未处理反馈逐条分析分类，转成 tasklist 里的任务 |
| fork | `dogfood` | 系统性探索与测试一个应用，找出 bug、体验问题与其他毛病 |
| fork | `feature-boundary-planner` | 把一处行为改动映射到 UI 载体、状态归属、协议命令、持久化与验证方式，做影响面分析 |
| fork | `react-best-practices` | React / Next.js 性能优化实践（Vercel Engineering，MIT）：组件、数据获取、bundle 优化 |

## 调研与分析（3 个） {#research}

| 来源 | skill | 用途 |
| --- | --- | --- |
| fork | `deep-research` | 多源深度调研：把问题拆成独立子问题并行取证，只保留有出处的结论，最终收敛成一份书面结论 |
| fork | `data-analytics` | 有据可查的量化分析：质量检查、指标诊断、KPI 设计，每条建议都指向一个数字 |
| fork | `memory-search` | 跨会话轨迹分析：找重复出现的错误、工具使用模式、执行链与提示词习惯 |

## 自诊断与配置（3 个） {#diagnosis}

| 来源 | skill | 用途 |
| --- | --- | --- |
| fork | `ll-memory-distill` | 归类和合并重复记忆，清理前先核对独有信息与拟修改的条目 |
| fork | `ll-cdp-reasonix-debug` | 在已授权的调试环境中检查桌面界面，定位面板问题并还原现场 |
| 上游 | `reasonix-guide` | 自诊断指南：排查与配置各能力面——skills 的优先级与发现目录、命令覆盖顺序、hooks 事件等（继承自上游官方） |

## 怎么用

- **描述目标**。例如“对比这两份数据的差异，给每项结论附上依据”。需要指定方法时可补一句“使用 `data-analytics`”。
- **说明执行范围**。例如“只输出问题单草稿，不提交”。涉及对外发布、切换版本或整理记忆时，先检查拟执行的步骤与备份。
- **核对来源**。在「设置 → Agent Skills」查看本机发现的技能。仓库中的[内置技能目录](https://github.com/Linearl/DeepSeek-Reasonix/tree/main-v2-stable/internal/skill/builtincontent)可查具体手册，[嵌入清单](https://github.com/Linearl/DeepSeek-Reasonix/blob/main-v2-stable/internal/skill/builtincontent/embed.go)可确认当前源码随程序提供哪些技能。

## 自定义

项目目录和用户目录都可以提供自定义技能。遇到同名技能时，先确认当前加载的是哪份内容。目录和查找顺序见 [reasonix-guide](https://github.com/Linearl/DeepSeek-Reasonix/tree/main-v2-stable/internal/skill/builtincontent/reasonix-guide)。

## 下一步

- [关键特性详介](key-features.html)
- [全部特性一览表](feature-index.html)

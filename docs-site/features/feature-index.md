<!--meta title="fork 特性一览表" desc="按历史编号查找功能的现行入口、实验室档位和已撤销的设置。" navOrder=3 -->

# 全部特性一览表

已有编号可用浏览器查找，例如搜 `315` 找到协作中心。要按工作目标查用法，请直接看[群聊点名](key-features.html#chat)、[离开前检查](key-features.html#away)、[手机连接准备](key-features.html#phone)、[任务面板](key-features.html#tasks)或[跨页查找](key-features.html#history)。

## 编号规则

百位对应分配编号时的分组。设置移动或撤销后仍保留原编号，现行入口看最右列。新版功能未必有旧编号。

| 段 | 分组 | 范围 | 说明 |
| --- | --- | --- | --- |
| 1xx | 自动化 | 101-110 | 心跳、跨会话协作、智能自动化等 |
| 2xx | 记忆与上下文 | 201 | 置顶记忆索引化 |
| 3xx | 提效 | 301-315 | 压缩、预算、消息合并、快捷指令等 |
| 4xx | 界面 | 401-430 | 视图、标签页、检索、子代理面板等 |
| 5xx | 可观测性 | 501-505 | 监控、用量监测、日志管理 |
| 6xx | 开发调试 | 601-602 | CDP 端口、噪音分诊 |
| 7xx | 存储 | 701-706 | 存储版本、归档、闲置释放、内存上限 |
| 8xx | 基础设施 | 801-812 | 运行时复用、工具优化、路径规则等 |
| 9xx | 已释放增强 | 901-906 | 已移出实验室面板、成为正式能力的 fork 增强 |

## 徽章四档

| 徽章 | 如何理解 |
| --- | --- |
| <span class="badge badge-stable">已转正</span> | 已稳定。部分入口常显，涉及权限或监听的功能仍需按需启用 |
| <span class="badge badge-recommended">推荐</span> | 可优先试用，是否开启看应用内的实际设置 |
| <span class="badge badge-optional">可选</span> | 按使用场景选择 |
| <span class="badge badge-unstable">未稳定</span> | 仍在打磨，行为可能变化 |

表中「已移除」和「旧编号」用于追溯旧设置。除明确写出入口的项目外，可在「设置 → 实验室」按名称查找。档位和默认开关是两件事，版本差异见[更新日志](../changelog/)。

## 一览

### 自动化

| 编号 | 特性 | 徽章 | 现在去哪里找 |
| --- | --- | --- | --- |
| <span class="fnum">101</span> | [自动驾驶](key-features.html#away) | <span class="badge badge-stable">已转正</span> | 会话输入框模式栏 |
| <span class="fnum">102</span> | 自动折叠跨会话消息 | <span class="badge badge-recommended">推荐</span> | 自动化 → 跨会话协作 |
| <span class="fnum">103</span> | [跨会话协作](key-features.html#chat) | <span class="badge badge-stable">已转正</span> | 协作中心，操作偏好在自动化 → 跨会话协作 |
| <span class="fnum">104</span> | [完全访问（yolo）](key-features.html#away) | <span class="badge badge-stable">已转正</span> | 会话输入框模式栏 |
| <span class="fnum">105</span> | 梦境整理 | 已移除 | 旧版实验已退役 |
| <span class="fnum">106</span> | [决策模式提取](key-features.html#away) | <span class="badge badge-optional">可选</span> | 自动化 → 智能自动化 |
| <span class="fnum">107</span> | 心跳任务后台化 | <span class="badge badge-recommended">推荐</span> | 自动化 → 智能自动化 |
| <span class="fnum">108</span> | 模型提前结束续轮提醒 | <span class="badge badge-stable">已转正</span> | 自动化 → 智能自动化 |
| <span class="fnum">109</span> | 普通对话续跑（实验） | <span class="badge badge-stable">已转正</span> | 自动化 → 智能自动化 |
| <span class="fnum">110</span> | 智能自动化 | <span class="badge badge-optional">可选</span> | 自动化 |

### 记忆与上下文

| 编号 | 特性 | 徽章 | 现在去哪里找 |
| --- | --- | --- | --- |
| <span class="fnum">201</span> | 置顶记忆索引化 | <span class="badge badge-recommended">推荐</span> | 提效 → 安全 / 成本控制 |

### 提效

| 编号 | 特性 | 徽章 | 现在去哪里找 |
| --- | --- | --- | --- |
| <span class="fnum">301</span> | 乐观并行 | <span class="badge badge-recommended">推荐</span> | 提效 → 上下文治理 |
| <span class="fnum">302</span> | 分片压缩并行化 | <span class="badge badge-optional">可选</span> | 提效 → 上下文治理 |
| <span class="fnum">303</span> | 每轮上下文预算 | <span class="badge badge-recommended">推荐</span> | 提效 → 上下文治理 |
| <span class="fnum">304</span> | 主动压缩冷却（可配） | <span class="badge badge-recommended">推荐</span> | 提效 → 上下文治理 |
| <span class="fnum">305</span> | [缓存调优](key-features.html#history) | <span class="badge badge-optional">可选</span> | 提效 → 上下文治理 |
| <span class="fnum">306</span> | 允许指定压缩模型 | <span class="badge badge-stable">已转正</span> | 模型偏好中的「冷压缩模型」 |
| <span class="fnum">307</span> | 消息合并 | <span class="badge badge-recommended">推荐</span> | 提效 → 安全 / 成本控制 |
| <span class="fnum">308</span> | 心跳会话轮换 | <span class="badge badge-optional">可选</span> | 提效 → 安全 / 成本控制 |
| <span class="fnum">309</span> | 安全 / 成本控制 | <span class="badge badge-recommended">推荐</span> | 提效，按子项设置 |
| <span class="fnum">310</span> | 高速模型 | <span class="badge badge-optional">可选</span> | 提效 → 模型策略 |
| <span class="fnum">311</span> | [快捷指令](key-features.html#shortcuts) | <span class="badge badge-recommended">推荐</span> | 提效 → 交互与呈现 |
| <span class="fnum">312</span> | 轨迹状态 | <span class="badge badge-stable">已转正</span> | 提效 → 交互与呈现 |
| <span class="fnum">313</span> | 回答风格 | <span class="badge badge-recommended">推荐</span> | 提效 → 交互与呈现 |
| <span class="fnum">314</span> | 交互与呈现 | <span class="badge badge-recommended">推荐</span> | 提效 |
| <span class="fnum">315</span> | [协作中心](key-features.html#chat) | <span class="badge badge-stable">已转正</span> | 左侧栏底部，或 `Ctrl+Shift+H` |

### 界面

| 编号 | 特性 | 徽章 | 现在去哪里找 |
| --- | --- | --- | --- |
| <span class="fnum">401</span> | 启动遮罩 | <span class="badge badge-stable">已转正</span> | 启动时自动显示 |
| <span class="fnum">402</span> | 启动与加载 | 已移除 | 旧设置卡已撤销，见 401 |
| <span class="fnum">403</span> | 标签页管理 | <span class="badge badge-recommended">推荐</span> | 界面 |
| <span class="fnum">404</span> | 分栏 | <span class="badge badge-recommended">推荐</span> | 界面 → 视图布局 |
| <span class="fnum">405</span> | 轨迹视图 | <span class="badge badge-recommended">推荐</span> | 可观测性 → 运行可观测 |
| <span class="fnum">406</span> | 左边栏悬停展开 | <span class="badge badge-recommended">推荐</span> | 界面 → 视图布局 |
| <span class="fnum">407</span> | 右边栏悬停展开 | <span class="badge badge-recommended">推荐</span> | 界面 → 视图布局 |
| <span class="fnum">408</span> | 对话权限下拉框 | <span class="badge badge-recommended">推荐</span> | 界面 → 视图布局 |
| <span class="fnum">409</span> | 表格按栏宽换行 | <span class="badge badge-recommended">推荐</span> | 界面 → 视图布局 |
| <span class="fnum">410</span> | 发送目标下拉框 | <span class="badge badge-optional">可选</span> | 界面 → 视图布局 |
| <span class="fnum">411</span> | 流式滚动平滑跟随 | <span class="badge badge-recommended">推荐</span> | 界面 → 视图布局 |
| <span class="fnum">412</span> | 草稿优化 | <span class="badge badge-recommended">推荐</span> | 界面 → 视图布局 |
| <span class="fnum">413</span> | 视图布局 | <span class="badge badge-recommended">推荐</span> | 界面 |
| <span class="fnum">414</span> | 侧栏增强 | <span class="badge badge-recommended">推荐</span> | 界面 |
| <span class="fnum">415</span> | 历史选择器 | <span class="badge badge-recommended">推荐</span> | 界面 → 检索与历史 |
| <span class="fnum">416</span> | [搜索历史提问](key-features.html#history) | <span class="badge badge-recommended">推荐</span> | 界面 → 检索与历史 |
| <span class="fnum">417</span> | [自动加载](key-features.html#history) | <span class="badge badge-recommended">推荐</span> | 界面 → 检索与历史 |
| <span class="fnum">418</span> | [检索与历史](key-features.html#history) | <span class="badge badge-recommended">推荐</span> | 界面 |
| <span class="fnum">419</span> | [会话图墙](key-features.html#wall) | <span class="badge badge-stable">已转正</span> | `Ctrl+K` → 跳转会话 |
| <span class="fnum">420</span> | 工作流面板 | <span class="badge badge-stable">已转正</span> | `Ctrl+K` → 工作流面板 |
| <span class="fnum">421</span> | 子代理面板 | <span class="badge badge-stable">已转正</span> | 有子代理任务时查看面板与详情 |
| <span class="fnum">422</span> | 子代理详情视图 | <span class="badge badge-stable">已转正</span> | 有子代理任务时查看面板与详情 |
| <span class="fnum">423</span> | 子代理委派档位 | 旧编号 | 旧版子代理实验页已移除 |
| <span class="fnum">424</span> | 子代理进度吞吐 | <span class="badge badge-stable">已转正</span> | 有子代理任务时查看面板与详情 |
| <span class="fnum">425</span> | 任务完成摘要 | <span class="badge badge-recommended">推荐</span> | 界面 → 会话与任务面板 |
| <span class="fnum">426</span> | [输入框草稿持久化](key-features.html#input) | <span class="badge badge-stable">已转正</span> | 输入框自动保存，存储异常时退回内存 |
| <span class="fnum">427</span> | [选区快捷操作](key-features.html#input) | <span class="badge badge-stable">已转正</span> | 选中文字后查看快捷操作 |
| <span class="fnum">428</span> | [输入与选区](key-features.html#input) | 已移除 | 旧设置页已撤销，见 426、427 |
| <span class="fnum">429</span> | 意见箱 | <span class="badge badge-recommended">推荐</span> | 界面 → 更新与反馈 |
| <span class="fnum">430</span> | 重启更新 | <span class="badge badge-recommended">推荐</span> | 界面 → 更新与反馈 |

### 可观测性

| 编号 | 特性 | 徽章 | 现在去哪里找 |
| --- | --- | --- | --- |
| <span class="fnum">501</span> | 监控（会话 + 性能） | <span class="badge badge-recommended">推荐</span> | 可观测性 → 运行可观测 |
| <span class="fnum">502</span> | GLM Plan 用量 | <span class="badge badge-recommended">推荐</span> | 可观测性 → 用量监测 |
| <span class="fnum">503</span> | OpenCode Go 用量 | <span class="badge badge-recommended">推荐</span> | 可观测性 → 用量监测 |
| <span class="fnum">504</span> | 用量监测 | <span class="badge badge-recommended">推荐</span> | 可观测性 |
| <span class="fnum">505</span> | 日志管理 | <span class="badge badge-optional">可选</span> | 可观测性 |

### 开发调试

| 编号 | 特性 | 徽章 | 现在去哪里找 |
| --- | --- | --- | --- |
| <span class="fnum">601</span> | CDP 调试端口 | <span class="badge badge-stable">已转正</span> | 设置 → 本地服务，默认关闭 |
| <span class="fnum">602</span> | 崩溃 lifecycle 噪音分诊 | 已移除 | 旧版调试开关已退役 |

### 存储

| 编号 | 特性 | 徽章 | 现在去哪里找 |
| --- | --- | --- | --- |
| <span class="fnum">701</span> | [存储版本](key-features.html#storage) | <span class="badge badge-stable">已转正</span> | 存储 → 会话存储，已锁定 v3 |
| <span class="fnum">702</span> | 修复会话 | <span class="badge badge-stable">已转正</span> | 可观测性 → 运行可观测 |
| <span class="fnum">703</span> | 数据目录 | <span class="badge badge-unstable">未稳定</span> | 存储 |
| <span class="fnum">704</span> | [冷会话归档（zstd）](key-features.html#archive) | <span class="badge badge-recommended">推荐</span> | 存储 → 冷会话归档 |
| <span class="fnum">705</span> | 后台会话闲置释放 | <span class="badge badge-recommended">推荐</span> | 基础设施 → 资源治理 |
| <span class="fnum">706</span> | Go 软内存上限 | 旧编号 | 内存回收策略见基础设施 → 资源治理 |

### 基础设施

| 编号 | 特性 | 徽章 | 现在去哪里找 |
| --- | --- | --- | --- |
| <span class="fnum">801</span> | 运行时复用池 | <span class="badge badge-stable">已转正</span> | 自动生效 |
| <span class="fnum">802</span> | ACP 常驻监听 | 旧编号 | 设置 → 本地服务 |
| <span class="fnum">803</span> | 路径规则 | 已移除 | 旧卡已撤销，管理已授权写目录见 [905](#f-905) |
| <span class="fnum">804</span> | 孤儿资源回收清理 | <span class="badge badge-recommended">推荐</span> | 基础设施 → 资源治理 |
| <span class="fnum">805</span> | [本地服务](key-features.html#phone) | <span class="badge badge-recommended">推荐</span> | 基础设施 → 资源治理，再到设置 → 本地服务 |
| <span class="fnum">806</span> | 编辑证据门宽松模式 | <span class="badge badge-recommended">推荐</span> | 基础设施 → 工具优化 |
| <span class="fnum">807</span> | multi_edit 直注 | <span class="badge badge-recommended">推荐</span> | 基础设施 → 工具优化 |
| <span class="fnum">808</span> | 能力组披露与 session_hub 聚合 | <span class="badge badge-stable">已转正</span> | 自动生效，无需开启 |
| <span class="fnum">809</span> | multi_edit 错误详情增强 | <span class="badge badge-recommended">推荐</span> | 基础设施 → 工具优化 |
| <span class="fnum">810</span> | multi_edit 证据门连坐收窄 | <span class="badge badge-recommended">推荐</span> | 基础设施 → 工具优化 |
| <span class="fnum">811</span> | multi_edit 跳过失败项 | <span class="badge badge-recommended">推荐</span> | 基础设施 → 工具优化 |
| <span class="fnum">812</span> | 工具优化（工具表开关） | <span class="badge badge-recommended">推荐</span> | 基础设施 |

### 9xx · 已释放增强（正式能力）

这些能力可以从对应入口使用，编号保留在此供追溯。

| 编号 | 能力 | 入口 |
| --- | --- | --- |
| <span class="fnum">901</span> | 项目分组（折叠状态跨重启保持） | 项目树头部「新建分组」；项目右键「移动到分组」 |
| <span class="fnum">902</span> | 项目颜色筛选与排序（多选） | 项目树头部调色板按钮 |
| <span class="fnum">903</span> | 合并恢复副本管理（主线/总计/共有/独有/孤立计数，可预览、比对、勾选合并） | 设置 → 存储与路径 → 对话版本管理 |
| <span class="fnum">904</span> | 计划任务模型覆盖（每条心跳任务单独指定 provider / 模型） | 侧边栏「自动化」→ 任务编辑 |
| <span class="fnum">905</span> | 已授权写目录（会话、项目、全局三层，优先选满足需要的最小范围） | 设置 → 沙箱 → 写目录三层 |
| <span class="fnum">906</span> | 只读研究预算加倍（`extend_research_budget`，轮次预算 10→20→40→80） | 只读调研触发软预算收敛后自动可用 |


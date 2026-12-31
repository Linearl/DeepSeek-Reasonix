# 工具合约

读取覆盖、源版本观察和操作级写入守卫各自独立。普通 `inspect`/`range` 部分读取
不阻塞终答；显式 `intent=full` 和 host Stop 仍保留有界完成约束。恢复及兼容说明见
[读取证据生命周期](READ_EVIDENCE_LIFECYCLE.zh-CN.md)。

<a href="./TOOL_CONTRACT.md">English</a>

下表只列 `tool.BuiltinContractEntries()` 返回的编译期工具。`Read-only` 取自工具的 `ReadOnly()`，用于宿主调度。启动注册、首轮直显和实际执行权限各有条件，见下文。

| 工具 | Read-only | 说明 |
| --- | --- | --- |
| `bash` | false | 执行 shell 命令并返回标准输出和错误输出。主对话申请工作区外写入时，须用 `additional_write_dirs` 指明最小目录集并提供 `justification`。子代理限制见下文。 |
| `bash_output` | true | 读取后台 `bash` 或 `task` job 自上次读取后的新增输出和状态。不阻塞。等待家族选用：本工具是自身后台任务的非阻塞增量读；`wait` 是阻塞收全量的收集器；等协作对端条件用 `event_wait`；发信等单个回复用 `talk_to_session(wait=true)`；信箱读写用 `mailbox`。 |
| `claim_check` | true | 检查指定范围内的存在性断言，返回结论、证据、命中数和跳过数。遇到不可读项时标记不确定。 |
| `code_index` | true | 轻量内置代码符号索引；优先使用 `lsp_*` 或代码图 MCP，缺失时用它兜底。 |
| `complete_step` | true | 用证据记录已批准计划中一个步骤的完成情况。 |
| `compress` | true | 压缩当前模型可见对话中选定的范围，不删除可见历史。仅在用户明确要求压缩上下文时使用；锚点必须是某条真实用户消息中唯一、精确的原文片段。 |
| `create_goal` | true | 创建会话目标及验收标准。已有活动目标时拒绝替换。 |
| `create_worktree` | false | 从当前 HEAD 创建隔离的 Git 工作树和交付分支，返回工作树路径和源仓库标识。 |
| `delete_range` | false | 用精确 start/end 文本锚点删除文件中的连续范围。 |
| `delete_symbol` | false | 用 Go AST 删除 Go 源文件中的命名符号。 |
| `edit_file` | false | 将文件中的唯一精确字符串替换为另一个字符串。 |
| `extend_research_budget` | true | 收到只读调研预算提醒后，说明理由并申请增加本轮预算。 |
| `glob` | true | 查找匹配 glob pattern 的文件。无依赖的 glob 应同轮下发。 |
| `grep` | true | 在文件或目录下按正则搜索文本。无依赖的搜索应同轮下发。 |
| `heartbeat_task_enable` | false | 按 ID 启停心跳任务，须提交最新的 `expected_revision`。 |
| `heartbeat_task_list` | true | 列出桌面心跳任务、下次运行时间和当前配置修订号。 |
| `heartbeat_task_upsert` | false | 新建或按已提供字段更新心跳任务。修订号冲突时先重新读取。 |
| `inspect_worktree_merge` | true | 检查工作树能否合回源分支，列出脏文件、冲突和阻塞原因。 |
| `kill_shell` | false | 终止后台 `bash` 或 `task` job。 |
| `ls` | true | 列出目录条目，可递归。无依赖的目录读取应同轮下发。 |
| `merge_worktree_back` | false | 使用合并准备步骤返回的精确标识合回工作树，拒绝目标已变化的请求。 |
| `move_file` | false | 移动或重命名文件。 |
| `multi_edit` | false | 对单个文件原子应用多个编辑。 |
| `notebook_edit` | false | 编辑 Jupyter notebook 的单个 cell。 |
| `open_isolated_worktree_project` | false | 将受管理的隔离工作树作为会话工作区打开。 |
| `prepare_worktree_merge` | true | 合并前重新检查状态并返回源端和目标端标识。 |
| `read_file` | true | 按可分页的行号格式读取文本文件。`intent` 声明意图：`inspect`（无范围时的默认，有界预览）、`range`（有 offset/limit 时的默认，指定窗口）、`full`（扫描全文并分页到结尾）。续页时把结果里的 `cursor` 原样传回，由宿主定位到确切的下一位，无需自行计算 offset。无依赖的读取应同轮下发。 |
| `screenshot` | false | 在 Windows 上截取指定顶层窗口，按写入权限保存 PNG。其他平台返回不支持的原因。 |
| `set_quick_commands` | false | 查看或修改桌面输入框的快捷命令。需要桌面宿主。 |
| `submit_feedback` | true | 向本地意见箱记录一条 Reasonix 产品反馈。 |
| `todo_read` | true | 以 JSON 读取当前结构化任务清单（content、status、step_id、level）。在调用 todo_write 的 `ops` 之前、或此前的 todo_write 已被上下文压缩掉时使用，确保编辑的是真实清单而不是凭记忆猜测。 |
| `todo_write` | true | 记录并更新当前工作的结构化任务清单。小改动优先用 `ops`（按 step_id 做 replace/insert/delete/move，先调用 todo_read）；只有整体重写才发送完整的 `todos`。用于规划多步工作并展示进度：同一时刻只保留一个 in_progress，并在每项完成的当下就置为 completed（不要攒着一起改）。单步的琐碎任务可跳过。条目另可携带 `owner`（归属哪个执行者）与 `running`（并行执行者正在处理）——仅作协同元数据，永远不改变状态、也不参与串行校验。 |
| `update_goal` | true | 按证据报告当前目标应继续、已完成或需要用户解阻。仅限活动目标回合。 |
| `view_image` | true | 按路径读取本地 PNG、JPEG、GIF 或 WebP，通过结构化图片通道交给视觉模型。最大 3 MiB、4000 万像素，沿用读取权限。 |
| `wait` | true | 等待后台 job 完成并返回最终输出。等待家族选用：本工具是自身后台任务的阻塞全量读；`bash_output` 是非阻塞增量替代；等协作对端条件用 `event_wait`；发信等单个回复用 `talk_to_session(wait=true)`；信箱读写用 `mailbox`。 |
| `web_fetch` | true | 通过 HTTP/HTTPS 获取 URL 文本内容。 |
| `workflow_define` | false | 创建或替换工作流定义，校验通过后保存。 |
| `workflow_get` | true | 按标识读取已保存的工作流 JSON 定义。 |
| `workflow_list` | true | 列出已保存工作流及节点、关卡等摘要。 |
| `workflow_run` | false | 启动已保存的工作流并返回运行标识。 |
| `workflow_status` | true | 查询工作流运行、各节点状态和完成报告。 |
| `write_file` | false | 写入文件内容，必要时创建父目录。 |

## Schema 快照

运行 `go test ./internal/tool -run TestBuiltinToolContractDocumentation` 核对中英文两表。
测试双向比对名称和只读标记，检查说明非空及 JSON 规范化结果，并在内存中分别模拟缺行、重复行、
加入退役名和翻转标记。用途由人工维护，参数以注册工具的实际 schema 为准。

## 默认 Full Boot Surface

`TestTL2456BootContracts` 在隔离环境中捕获发给模拟模型的首轮请求，并读取基础、经济、
宿主回调和扩展设置四组完整注册清单。`tool.KnownToolNames()` 供诊断识别，还包含条件工具、
兼容名和角色专用名。识别名称不授予权限。基础与经济两组均注册 100 项，首轮直显以下 17 项。

`agent`, `ask`, `bash`, `bash_output`, `complete_step`, `compress`, `create_goal`, `edit_file`, `kill_shell`, `read_file`, `session_hub`, `todo_write`, `update_goal`, `use_capability`, `view_image`, `wait`, `write_file`

实际请求取决于所启用的工具和本轮上下文。后台任务工具依赖任务管理器，`create_goal` 需要目标创建器，
`update_goal` 需要活动目标记录器，规划时隐藏 `complete_step`。`web_search` 需要可用搜索模型、
联网模式和允许该工具的白名单。已注册工具也可以通过 `use_capability` 按需调用。

`multi_edit` 在基础组已经注册。主对话首轮是否直显由启动时的 `experimental_multi_edit_injection`
决定，缺省时沿用 `experimental_tool_optimizations`。两键都缺省时，通过 `use_capability`
调用 `tool:multi_edit`。关闭直显仍保留注册和写入检查。工具白名单与角色限制仍可排除该工具。

### 条件注册差异表

下表按样本列出相对基础组新增的注册项。`host` 提供宿主回调并允许创建和删除会话，
`extended` 开启扩展设置但不提供这些回调。表内只有 `restart_update` 加入首轮直显。
扩展组的首轮还会直显基础组已有的 `multi_edit`。宿主回调组注册 108 项，直显 17 项。扩展组注册 112 项，直显 19 项。

| 样本 | 工具 | Read-only | 注册条件与用途 |
| --- | --- | --- | --- |
| host | `create_collab_session` | false | `OnCreateCollabSession` 与 `session_collab_allow_create` 共同允许创建会话。 |
| host | `delete_session` | false | `OnDeleteSession` 与 `session_collab_allow_delete` 共同允许移除会话。 |
| host | `manage_sessions` | false | `OnManageSessions` 提供会话与分组管理。 |
| host | `move_topic_to_group` | false | `OnMoveTopicToGroup` 提供话题移组。 |
| host | `rename_session` | false | `OnRenameSession` 启用 `rename(action=session)` 兼容名。 |
| host | `rename_topic` | false | `OnRenameSession` 启用 `rename(action=topic)` 兼容名。 |
| host | `trash_list` | true | 删除门已放行且提供 `OnTrashList` 时可列出回收站。 |
| host | `trash_restore` | false | 删除门已放行且提供 `OnTrashRestore` 时可恢复回收站条目。 |
| extended | `compress_ranges` | true | `experimental_model_ranges_compact` 注册区间折叠，执行还需 `experimental_ranges_compact`。 |
| extended | `curate_context` | true | `experimental_curate_context` 允许用摘要替换已处理的工具结果。 |
| extended | `decision_pattern_solidify` | false | `experimental_decision_patterns` 提供决策模式固化。 |
| extended | `drain_inbox` | false | `experimental_collab_background_delivery` 启用 `mailbox(action=drain)` 兼容名。 |
| extended | `generate_image` | false | `desktop.experimental_image_gen` 注册图像生成工具。 |
| extended | `generate_speech` | false | `desktop.experimental_tts` 注册语音合成工具。 |
| extended | `read_session_tail` | true | `session_collab_allow_read_tail` 允许读取其他会话尾部。 |
| extended | `recall` | true | `experimental_recall_tool` 允许回读已折叠的内容。 |
| extended | `restart_update` | false | `desktop.experimental_autonomous_update` 注册并直显更新工具。 |
| extended | `session_control` | false | `experimental_session_control` 允许停止会话或切换模型。 |
| extended | `session_release` | false | `experimental_session_control` 允许释放会话。 |
| extended | `ui_interact` | false | `experimental_ui_driver` 注册窗口交互操作，仅 Windows 支持执行。 |

`subscribe_session` 另需 `experimental_event_trigger`，这项独立订阅服务不在四组样本中。
图像和语音生成还需在执行时具备相应模型连接。

### 角色和动作

| 工具与字段 | 识别的枚举值 | 使用条件 |
| --- | --- | --- |
| `use_capability.action` | `list`, `search`, `inspect`, `call`, `decline` | 优先搜索并检查目标契约，再调用。 |
| `agent.action` | `dispatch`, `list` | 委派子任务或查询可用类型。 |
| `history.operation` | `search`, `around` | 检索命中项并读取附近消息。 |
| `docs.operation` | `search`, `read`, `list` | 检索或阅读内置文档。 |
| `memory.operation` | `search`, `read`, `list` | 检索或读取已保存的事实。 |
| `mailbox.action` | `peek`, `drain`, `query`, `batch_dispose` | 仅指定的消费者可执行 `drain`。 |
| `mailbox.mode` | `archive`, `delete` | 仅用于 `batch_dispose`。 |
| `rename.action` | `session`, `topic`, `self` | 前两项需要宿主改名回调。 |
| `session_hub.mode` | `full`, `outline` | 仅在 `tail` 可用时指定读尾方式。 |

- 主对话 `bash` 接受 `command`、`description`、`timeout`、`run_in_background`、
  `preserve_background_processes`、`additional_write_dirs` 和 `justification`。
  申请写入的目录必须具体，不能包含通配符，目录列表非空时须说明理由。
- 可写和只读子代理拿到 `bash` 时都只能传前台 `command`。需要额外目录授权时请父代理申请。
  只读子代理还须通过命令只读判定。若宿主沙箱无法限制写入根目录，显式指定 `write_paths`
  可能使子代理拿不到 `bash`。启用只读回退时仍执行只读判定。
  沙箱拒绝写入后，把所需目录交给父代理。遇到超时，可拆成较短的前台命令，或请父代理处理。
- 规划器使用 `submit_plan` 和只读调研工具，不提供 `bash` 或文件写工具。
  `complete_subtask` 用于子代理回报，`review_report` 供评审流程使用。
- `session_hub.action` 只列目标已注册的动作。`tail` 依赖 `read_session_tail`，
  `create` 依赖 `create_collab_session`。`rename.action=self` 仅允许父代理使用已绑定的当前会话标题写入器，
  `session` 和 `topic` 需宿主改名回调。
- `mailbox.action` 支持 `peek`、`query` 和 `batch_dispose`。清理的 `mode` 可选
  `archive` 或 `delete`，默认 `dry_run=true` 只预览。后台交付默认关闭，只有宿主投递泵可消费。
  为让旧调用方获得具体拒绝原因和 `peek` 替代提示，仍识别 `drain` 参数。
  启动时开启后台交付后，`drain` 默认消费，`settle=false` 不推进游标。

## 统一 Boot 工具面

宿主按实际写入和验证动作核对证据。闭环修改需在最后一次相关写入后复查、验证并用
`complete_step` 附证签收。只读回答也要遵守必需的 Skill/MCP 路由。结构化评审中的路径
必须有宿主观测到的读取或差异证据。

双模型 Planner 与全部 task/fleet 子 Agent 同样使用 `use_capability`（且从不暴露直接
`mcp__*` schema）。Planner 与普通可写子 Agent 可调用已安装或项目配置 MCP，不要求
`readOnlyHint`；Planner 将 `destructiveHint` 留给 Executor，普通子 Agent 走可信 MCP 路径
（实时授权复核 + 仅显式 deny）。writer/destructive 调用仍会串行并按 mutation 记录，继续受
证据、工作区租约和闭环门禁约束。严格只读子 Agent 共享同一代理 schema 与 Host 连接，但执行仍要求 `readOnlyHint` 且
非 destructive。双模型会给 Planner 与 Executor 分别挂载独立代理 frontend，确保规划阶段
发现的 capability 在 handoff 后仍可直接调用；两者 ledger/audit 隔离，但共享 Host 连接。
单模型会话不启用独立 Planner。

`use_capability` 使用固定 schema。优先用 `search(query)` 搜索，再用 `inspect` 核对准确的
能力 ID 与参数，最后 `call`。相互独立的 `list`、`search`、`inspect` 可并行只读查询。
`action=list` 用于查看精简的诊断清单，其中包含已配置 MCP 服务器的排序摘要。
解析阶段不会展开每个缓存工具的说明，也不会启动服务器。需要某个已启用服务器的实时或缓存工具目录时，
对对应 `mcp-server:<name>` 使用 `action=inspect`，同样不会启动服务器。对未连接服务器的
`action=call` 只生成惰性目标；Plan 只会对真实目标重新检查显式阶段 opt-out，服务器进程只在
权限门禁与 PreToolUse Hook 放行之后才启动。按需启动的
子进程随会话存活（不会随单次调用结束而退出）；`action=inspect` 对已连接服务器列出实时工具，未连接
时只读取缓存 schema，绝不启动进程。无 schema 缓存的服务器首次发现走 `mcp-server:` id 的
`action=call`：解析为受门禁保护的连接目标（权限名为独立的
`mcp_connect__<server>`；例如精确拒绝规则 `deny = ["mcp_connect__github"]`
会在进程启动前拦截），放行后连接并返回实时工具目录。MCP 工具名规则仍为精确匹配，
`mcp__github__*` 不是工具名通配规则。安装 MCP 即授权 Planner 使用其非 destructive 工具；
第三方若错误省略 `destructiveHint`，远程副作用属于用户安装信任范围。每次 connect 或
`tools/call` 前，frontend 都会再次复核当前 runtime 的 enable、授权与精确 Host 连接身份；另一个
项目/tab 在共享 Host 上的同名 client 会在进程、网络或工具分发前被拒绝。

固定代理的 provider 可见 name、description、schema 与顺序不会随 MCP inventory 变化。

frontend 绑定当前会话 reader 后，同一个固定代理还会列出只读能力
`session:tool_result`。它按 UTF-8 字节偏移分页读取某条工具结果的本地完整副本，不新增
top-level schema。调用必须提供 `tool_call_id`；新截断标记还会给出稳定 `result_ref`，重复
call ID 时必须用它消除歧义。`offset` 默认 0，`limit` 默认 16KiB、最大 24KiB。响应先返回
`result_ref`、实际 offset、`next_offset`、`total_bytes`、完整 SHA-256 与 `complete`，随后是
原文页。reader 只绑定当前 Agent session，clone capability frontend 时不会继承父 reader。
已经拥有 `use_capability` 的受限子 Agent 只能读取自己的结果；allowed-tools 配置若完全没有
该代理，不会为了回读而扩大工具面。

### 按需工具和兼容名

基础组还注册会话检索工具（`history`、`list_sessions`、`read_session`）、产品帮助（`docs`）、
记忆工具（`memory`、`remember`、`forget`）、任务查询（`tasklist`）、命令（`slash_command`）、
来源和技能工具（`install_source`、`install_skill`、`read_skill`、`run_skill`、`read_only_skill`）
及委派工具（`task`、`read_only_task`、`parallel_tasks`、`fleet`、`read_subagent_result`、
`explore`、`research`、`review`、`security_review`）。`send_message` 需要子代理消息通道
和会话目录，子代理不继承该工具。

`session_hub` 聚合 `talk_to_session`、`list_addressable_sessions`、`get_session_status`、
`set_session_purpose`、`get_message_status`、`task_card` 和 `extend_research_budget`，并按条件
加入读尾和创建会话动作。`event_wait` 等待对端状态，`read_collab_status` 读取协作事件。
`get_session_info`、`list_session_versions`、`adopt_session_version` 和 `session_remind`
分别用于元数据、版本查询与采用、会话提醒。

兼容名仍转发到聚合工具。`peek_own_inbox` 和 `query_collab_mail` 对应 `mailbox`，
`set_session_title` 对应 `rename`，`lsp_definition`、`lsp_diagnostics`、`lsp_hover`、
`lsp_references` 对应 `lsp`，`channel_create`、`channel_list`、`channel_read`、
`channel_send`、`channel_cancel`、`channel_invite` 和 `channel_set_deputy` 对应 `channel`。
其余条件兼容名见上表。已退役的 `connect_tool_source` 不再注册。

`parallel_tasks` 与 `fleet` 会为每个已持久化子 Agent 返回公平分配的预览和稳定的
`Subagent reference`，使合并结果始终低于单工具输出上限。`read_subagent_result`
按 UTF-8 字节偏移分页读取某个引用对应的完整最终答案，因此长篇并行调研无需一次性全部
注入父会话也不会丢失。引用只允许在当前会话 lineage 和工作区内读取。

已持久化的子 Agent 结果还会携带明确的 `status`（`completed`、`partial`、`failed` 或
`cancelled`）和 `retryable` 标志。部分完成或失败的子 Agent 可能仍带有最后一条可见回答和
引用：用 `read_subagent_result` 查看，用原有 `task` / `run_skill` 的 `continue_from` 参数
继续可重试的任务。`session:tool_result` 只用于普通工具输出，不用于读取子 Agent transcript。

`TestBootToolContractMatchesProviderVisibleSurface` 逐项比较启动注册表的可见契约与实际请求的工具名、说明和规范化 schema。只读标记来自注册表。

## 参数错误与恢复

宿主在 extension 拦截、权限审批、hook、写入租约、子代理执行和工具分发前校验真实目标参数。
extension 替换调用后仍须重新解析和校验。参数不合法属于“工具未执行”的普通错误，不是权限拒绝；
修正参数后，任意后续调用都可以再次尝试，无需 inspect 或新用户轮次解锁。
正确调用仍须通过正常的权限与执行检查。

错误保留目标工具名、schema 指纹、违规字段路径和
`argument_validation:<tool>:<fingerprint>:<category>` 诊断标识。
反馈明确参数应位于直接工具的输入根对象，还是 capability 调用的 `arguments` 内。
只有单层包装的内层对象符合真实契约（含条件校验）时，才可能给出不含参数值的多余
`arguments` 包装提示。这只是建议：诊断不会自动拆包、转换类型、补字段或执行参数。
合法的 `arguments` 字段及 skill 嵌套契约保持不变，空值/null 的既有校验兼容也保持不变。

capability 解析前返回的输入错误，在外层 schema 能确认违规时也获得统一反馈。
成功解析的调用不会新增外层校验门；目标不可用和授权错误保留自己的原因。
宿主 schema 编译失败属于配置问题，不要求模型改写参数修复；第三方 MCP 的既有
schema 编译失败回退策略不变。

`inspect` 继续用于查询契约，不再承担解锁职责。schema 专用错误计数和第三次失败锁定已移除。
连续三个等价失败批次由现有通用 storm breaker 给出软性收敛提示；同一批次多个调用不累计为多个轮次，
出现成功结果时按既有行为重置失败序列。只有参数错误时，反馈要求纠正参数，而不是禁止绕过权限。
仍无法纠正时，模型可以说明“工具参数生成失败”及未完成工作，这不代表任务已完成。
真实权限、Plan、hook 和写入循环限制仍然有效。

收敛依靠提示。当 `MaxSteps=0` 且未配置显式预算时，不保证固定轮次内强制停止；
用户配置的轮次/支出限制及取消机制仍然有效。不新增修复模型请求、供应商开关或工具 schema 变化。
错误反馈限制为 4 KiB，追加在失败工具结果中，不重写此前消息或稳定的 provider 前缀。
新增反馈会消耗上下文 token；历史错误文本保留原样。

参数校验、失败、跳过及远程分发计数保持原有含义，内部包装诊断不重复计数。
metrics 中旧的 `capability_loop_guard.RepeatFailures` 和 `BlockedCalls` 字段继续保留兼容，
但新运行不再递增它们，也不将它们重新解释为 storm 干预次数；后者仍使用现有 `loop_guard` Notice。
无需迁移会话或配置；降级会恢复旧版错误恢复行为，但不改变已存储会话。

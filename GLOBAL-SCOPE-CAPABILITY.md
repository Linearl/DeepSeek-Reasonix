# Global 作用域能力清单（tl2531 · 20261227）

GC（GrandCouncil 平板）代理模式会打的**全部**端点，在 **Global 作用域**（虚拟项目 `/p/global/*`）下由谁处理。
基准清单=GrandCouncil 仓 `app/src/main/kotlin/com/grandcouncil/remote/api/ReasonixApi.kt`（@GET/@POST 全量）＋
serve 端路由注册表 `internal/serve/serve.go`（650–712 行）交叉核对。
真实项目作用域（`/p/<projectId>/*`）不受本件影响：网关按需 spawn 项目 serve 后原样转发（tl2474 语义，non-goal 保持不动）。

## 归属决策

**附件与待办走 desktop 内联（与 /inbox/items 同一范式），不建 Global 等价后端。**

理由：
1. Global 原生会话本来就由 desktop 主进程直接持有（holding tab 的 controller），桌面切模型/effort/审批模式/附件存取都是**现成能力**（`SetModelForTab` / `SetEffortForTab` / `SetToolApprovalModeForTab` / `SetComposerProfileForTab` / `control.SaveImageBytesInRoot` / `control.OpenAttachmentImageInRoot`）。
2. 再造一个「Global 后端 serve」= 同一会话状态的第二真相源（AGENTS.md 失败模式九族之①），还要解决生命周期/端口/租约一整套 serve 才有的问题——为五个端点引入一个进程不可接受。
3. 实现形态=网关级 `VirtualSessionGate`（`gateway_virtual_session_ops.go`），与 task 539 inbox gate（`gateway_inbox.go`）同构：**先问 gate，gate 不接再走项目 serve 转发**，真实项目转发路径字节不变。

## 清单表

「现状」=包170（修复前）；「归属」=修复后。✅=本件接线；⛔=有意不接线（有理由）；—=代理模式不经过。
「错误体契约」列=拒绝/失败时的 状态码+error 字段原文（GC 文案分流对照基准，跨仓契约 20261227；成功路径不列——上传 200 `{"ref":…}`、切挡 204、composer-profile 200 `{"drainedApprovalIDs":[…]}`、todos 200 数组）。

| # | 端点（GC 调用点） | 修复前现状 | 归属（修复后） | 错误体契约（拒绝时） | 说明 |
|---|---|---|---|---|---|
| 1 | `GET /manifest` | 通（网关根级） | desktop 内联（原有） | — | `handleManifest`；连接入口，不在 `/p/` 下 |
| 2 | `GET /p/<id>/sessions` | 通 | VirtualSource.Sessions（原有） | 501/503 原有族（error 有） | Global=desktop 会话目录列表（`globalServePoolSessions`） |
| 3 | `POST /p/<id>/resume` | 通 | handleVirtualResume（原有） | 原有族 | GC 绑定会话（tl2323 起 GC 经 global 条目读真实项目也走此） |
| 4 | `GET /p/<id>/history` | 通 | History hook（原有，tl2323） | 原有族 | 正文源 |
| 5 | `GET /p/<id>/events` | 通（keepalive-only） | serveVirtualEvents（原有，tl2244） | 503 `{"error":…}` | 无事件泵；真事件源=tl2221（未排） |
| 6 | `GET /p/<id>/status` | 通（默认视图） | serveVirtualStatus（原有，tl2244） | 503 `{"error":…}` | |
| 7 | `GET /p/<id>/context` | 通（零值 gauge） | serveVirtualContext（原有，tl2244） | 503 `{"error":…}` | 零窗口=客户端隐藏量表 |
| 8 | `POST /p/<id>/heartbeat` | 通 204 | 原有（tl2244） | — | |
| 9 | `POST /p/<id>/inbox/items` | 通 | desktop inbox gate（原有，task 539/tl2264） | 400 `no_session_bound` / 409 `session_not_held` / 409 `inbox_unavailable`（原有） | 代理模式**发送通道**；本件范式来源 |
| 10 | `GET /p/<id>/models` | 通 | serveVirtualModels（原有，tl2377） | 500 `{"error":…}` | 共享 `serve.BuildModelsView`（SSOT） |
| 11 | `GET /p/<id>/todos` | **501**（转发选择器只认项目 serve） | ✅ desktop gate 内联；gate 拒绝→原有转发链（hook→serve→501） | 未绑定→501 `no_session_bound`（**包170 既有原文**）；无目标→501 `no_forward_target`（**包170 既有 error 原文**，code 为包171 补）；Global 未持有→200 `[]` | 待办是运行态：desktop 持有→controller todos；Global 未持有→`[]`（无则空不报错）；真实项目未持有→转发（不动） |
| 12 | `POST /p/<id>/attachments`（传图） | **501**「no forward target」←用户实测报障 | ✅ desktop gate 内联：存入会话工作区 `.reasonix/attachments/` 回 `{"ref"}`；真实项目未持有→转发（不动） | 未绑定→400 `no_session_bound`；无目标→501 `no_forward_target`（error **包170 原文未动**）；超大→413 `attachment_too_large`；坏 base64→400 `bad_base64`；存盘失败→400 `attachment_save_failed` | wire=serve 同款（base64 入/@ref 出/50 MiB 上限） |
| 13 | `GET /p/<id>/attachment?path=`（读回） | **501** | ✅ desktop gate 内联（平铺包含/图片白名单/无 symlink），200+Mime+Cache-Control | 未绑定→400 `no_session_bound`；无目标→501 `no_forward_target`；越界/非白名单→404 `attachment_not_found`；root 未知→400 `workspace_root_unknown` | tab 关了也能读（root=Global 工作区），对齐真实项目行为 |
| 14 | `POST /p/<id>/model`（切模型） | **501**（路由不存在）←用户实测 | ✅ desktop gate：持有→`SetModelForTab`，204；未持有 Global→409；真实项目→转发 | 400 `missing_model_ref`（serve 同文）／400 `switch_refused`（unknown model 等）／409 `switch_failed`（忙/冲突）／409 `session_not_held`／501 `no_forward_target`（model switches）／400 `bad_request_body` | body `{"ref"}` |
| 15 | `POST /p/<id>/tool-approval-mode`（权限模式） | **501**（路由不存在）←用户实测 | ✅ desktop gate：`SetToolApprovalModeForTab`，204 | 400 `bad_mode`（serve 同文）＋#14 公共族（no_target 名词=approval-mode switches） | body `{"mode"}`；大小写归一=serve 同款 |
| 16 | `POST /p/<id>/composer-profile`（三轴合一） | **501**（路由不存在） | ✅ desktop gate：`SetComposerProfileForTab`，200 `{"drainedApprovalIDs":[…]}` | 400 `bad_collaboration_mode`（serve 同文）／503 `composer_profile_failed`＋#14 公共族 | GC tl2380 三轴合一；不接它=审批/plan 切换半修 |
| 17 | `POST /p/<id>/submit`（/effort 思考强度） | **501**（路由不存在）←用户实测 | ✅ desktop gate：拦截 `/effort <level>`→`SetEffortForTab`（204）、`/model <ref>`（serve 文本命令同族）；其余输入→501 | 400 `missing_effort_level`（serve 同文）／501 `submit_not_supported`（指向已存在的 /inbox/items）＋#14 公共族 | GC effortCommand 就是 POST /submit（SessionRepository.kt:140）；回合消息走 #9，不经过这里 |
| 18 | `GET /projects` | 路由不存在 501 | ⛔ 不接线 | 501 `route_not_implemented` 族（见下节） | 单 serve 直连模式专用；代理模式用 manifest+逐项目 sessions |
| 19 | `POST /p/<id>/new` | 路由不存在 501 | ⛔ 不接线（代理新建走 `POST /tabs/open`） | 同上 | GC 代理模式新建会话走根级 tabs 桥（tl2222），桌面代建 |
| 20 | `POST /p/<id>/delete-session` | 路由不存在 501 | ⛔ 暂不接线（GC 代理 UI 未调用；桌面侧已有删除路径） | 同上 | GC 要做远程删除时另立项 |
| 21 | `POST /p/<id>/cancel` | 路由不存在 501 | ⛔ 不接线（代理取消走 `POST /tabs/<id>/cancel`） | 同上 | 根级 tabs 桥已有（tl2222） |
| 22 | `POST /p/<id>/approve` / `answer` / `bypass` | 路由不存在 501 | ⛔ 不接线（**上游不可达**） | 同上 | 审批事件经 /events 下发，虚拟 scope 目前 keepalive-only（#5）；事件泵（tl2221）落地前无调用方；落地后重评 |
| 23 | `GET /p/<id>/capabilities` | 路由不存在 501 | ⛔ 保持 501（tl2220 GC 台账判例） | 501 `route_not_implemented` 族 | |
| 24 | `POST /p/<id>/spawn-child-session` | 路由不存在 501 | ⛔ 不接线 | 同上 | serve 实验开关能力；虚拟 scope 无 controller |
| 25 | `POST /p/<id>/plan` | 路由不存在 501 | ⛔ 不接线（正通道=#16） | 同上 | GC tl2380 起协作模式统一走 composer-profile |
| 26 | `GET /tabs` / `POST /tabs/open` / `POST /tabs/<id>/close` / `POST /tabs/<id>/cancel` / `POST /tabs/<id>/inbox` / `GET /tabs/<id>/prompts` | 通 | 根级 tabs 桥（原有，tl2222/2515/2516） | 原有族 | 不在 `/p/` 命名空间 |
| 27 | `GET /runtime-states` 等其余 serve 路由 | 路由不存在 501 | ⛔ 不接线 | 501 `route_not_implemented` 族 | GC 代理模式不调用（ReasonixApi.kt 无对应方法） |

## 501/400 判别 + code 注册表（任务书第 3 条 + 跨仓契约 20261227 / GC 补充两点）

**本节是 rx↔GC 接口契约基准**：GC 按 `code` 字面匹配做文案分流（GC 仓 30b2caa 起 code 优先，无 code 才按 error 字串兜底）。**code 一经交付即为契约，不得改名**；废弃某 code 只能新增另一 code 并保留旧 code 一个版本的兼容期。**后续新增拒绝路径必须更新本表**。

既有错误体 error 原文全部保持（tl2529 兜底分流依赖）；区分通过新增 `code` 字段（additive，不含 code 的旧客户端零影响）。

### 包170 既有 code（GC 正在消费，未动）

| code | HTTP | error 原文（逐字自实现处） | 出现端点 |
|---|---|---|---|
| `session_not_held` | 409 | `session not held by the desktop; open it as a desktop tab (POST /tabs/open), then resend` | #9 inbox（gateway.go handleVirtualInbox）；包171 起新写端点 #14–17 复用同 code 同文 |
| `no_session_bound` | 400 | `no session bound (POST /resume first)` | #9 inbox 无绑定；包171 起 #12/#14–17 会话级端点无绑定复用同 code 同文；#11 todos 无绑定同 code 但 **HTTP 501**（`no pooled session bound; POST /resume first, then GET /todos`） |
| `inbox_unavailable` | 501 | `virtual project has no inbox injector` | #9（gate 未装） |
| `inbox_not_submitted` | 409 | 动态 err 文本（Marshal 兜底原文=`inbox enqueue failed`） | #9 注入失败族 |
| `session_required` | 400 | `explicit session reference required (?session=<name\|path>)` | #4 history |
| `session_not_found` | 400 | `session not found in this scope's session directories` | #4 history |
| `ambiguous_session` | 409 | `session name resolves to multiple allowed session directories; use the full path from the matching project's /sessions row` | #4/#11/#12/#14–17 裸名歧义 |
| `inbox_idempotency_target_conflict` | 409 | `this operation key was already submitted to a different session; replay it against the original target or issue a new key` | #26 tabs/inbox 族（gateway_inbox_target.go） |
| `missing_input` | 400 | `missing input` | #9 |
| （无 code，error-only） | 501 | `virtual project has no history renderer` | #4 |
| （无 code，error-only） | 503 | `project serve not ready` | 转发族（forwardToServe） |

### 包171 新增 code（本件交付，随包171 起 GC 可按字面分流）

| code | HTTP | error 原文（逐字自实现处） | 出现端点 |
|---|---|---|---|
| `route_not_implemented` | 501 | `virtual project supports GET /sessions, POST /resume, GET /history, GET /events, GET /status, GET /context, GET /todos, POST /heartbeat, POST /inbox/items, GET /models, POST /attachments, GET /attachment, POST /model, POST /tool-approval-mode, POST /composer-profile, POST /submit only`（**前缀=包170 原文**，尾部追加 4 路由） | 一切未注册路由（#18–25、#27） |
| `no_forward_target` | 501 | 附件/待办：`bound session is not backed by a pooled project serve; attachments have no forward target` / `…; todos have no forward target`（**包170 原文未动**）；新写端点同句族新名词：`model switches` / `approval-mode switches` / `composer-profile switches` / `submit commands` | #11–17（gate 未答且无项目 serve） |
| `bad_request_body` | 400 | `read request body: <err>` | #12/#14–17 |
| `workspace_root_unknown` | 400 | `workspace root unknown` | #12/#13 |
| `missing_data` | 400 | `data field required (base64-encoded image)` | #12 |
| `bad_base64` | 400 | `invalid base64 data` | #12 |
| `attachment_too_large` | 413 | `file too large (max 50 MiB): <control.ErrImageAttachmentTooLarge 文本>` | #12 |
| `attachment_save_failed` | 400 | 动态 err 文本（含「pasted data is not a supported image」等分类） | #12 |
| `attachment_not_found` | 404 | 动态 err 文本（containment/白名单分类） | #13 |
| `attachment_read_failed` | 500 | 动态 err 文本 | #13 |
| `session_not_ready` | 409 | 动态 err 文本（controller 未就绪） | #11（gate 在但 tab controller 未就绪） |
| `missing_model_ref` | 400 | `missing model ref`（serve 同文） | #14、#17（/model 命令） |
| `bad_mode` | 400 | `mode must be ask, auto, or yolo`（serve 同文） | #15 |
| `bad_collaboration_mode` | 400 | `collaboration mode must be normal, plan, goal, or autopilot`（serve 同文） | #16 |
| `composer_profile_failed` | 503 | 动态 err 文本 | #16 |
| `missing_effort_level` | 400 | `missing effort level`（serve 同文） | #17 |
| `submit_not_supported` | 501 | `turn submission on the virtual scope rides POST /inbox/items; POST /submit carries only the /effort and /model commands here` | #17（非命令输入） |
| `switch_refused` | 400 | 动态 err 文本（unknown model / not configurable / must be 族） | #14–17 |
| `switch_failed` | 409 | 动态 err 文本（active work / session in use / 冲突族） | #14–17 |
| `op_not_implemented` | 501 | `unknown session op <op>`（防御性，正常不可达） | gate 内部 |
| `virtual_session_op_failed` | — | `virtual session op failed`（Marshal 兜底，map[string]string 下不可达） | 全部 gate 错误 |

## 错误体变更清单（滚合时随件给 GC 线回板）

1. **未改动（原文逐字保留）**：`bound session is not backed by a pooled project serve; attachments have no forward target`／`…; todos have no forward target`／`no session bound (POST /resume first)`／`no pooled session bound; POST /resume first, then GET /todos`／`project serve not ready`／`virtual project supports … only`（前缀）／`session not held by the desktop; …`。
2. **仅追加**：上述错误体新增 `"code"` 字段（route_not_implemented/no_forward_target/no_session_bound 等）。
3. **路由清单追加**：`virtual project supports …` 尾部新增 `POST /model, POST /tool-approval-mode, POST /composer-profile, POST /submit` 四项。
4. **全新字串**（新端点专属，见包171 新增 code 表）：#14–17 各拒绝文案；`missing model ref`/`missing effort level`/`mode must be ask, auto, or yolo`/`collaboration mode must be …` 四条与 serve 同文。

## 「依赖 tl2532」项（本件不实施）

- **思考强度/权限模式的会话元数据落盘形态**：本件的三写端点全部走桌面**现成**切换路径，会话日志形态=桌面今天的样子，没有新事件类型。tl2532（会话元数据补思考强度/权限模式）落地后，Global 原生会话与真实项目会话的元数据形态才需要统一补齐——届时若引入新事件类型，由 tl2532 评估，本件不预埋。
- **`GET /events` 真实事件泵**（审批卡/运行态推送到 GC 代理 Global）：依赖 tl2221，未排期；落地后上表 #22 的 approve/answer/bypass 需重评。

## 候立项（GC 线附带建议，评估后未纳入本件）

- **项目冷启动期网关早答复**：真实项目 stopped→首个请求网关 `mgr.Open` 阻塞至 spawn 超时后 503 `project serve not ready`；GC 上传超时 20s < 冷启动 ~28s，客户端先超时只看到「网络错误」。要做「启动中」明确答复（503+Retry-After）需要 mgr.Open 的非阻塞探测+在飞标记，属新机制（宪法三问/四问未过），标候立项不在本件顺手做。

## 破坏即红

`internal/servepool/gateway_virtual_session_ops_tl2531_test.go`：Global 原生会话路径下 attachments 上传/读回、todos、model、tool-approval-mode、composer-profile、submit(/effort) 各一条——去掉 gate 接线（或整个新路由族）即回 501 变红；另有 501 code 判别两条、gate 先于转发/拒绝后回落转发两条（真实项目回归护栏）、未绑定 400、路由清单文案一条。
`desktop/servepool_virtual_session_gate_tl2531_test.go`：desktop gate 的存/读/待办/写四族 + 路由族（持有/未持有 Global/真实项目拒绝）。

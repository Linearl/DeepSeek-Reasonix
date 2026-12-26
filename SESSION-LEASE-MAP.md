# tl2530 · desktop 会话租约/持有者判定入口清单（SESSION-LEASE-MAP）

基线 ae25e55290（main-v2-stable tip）。行号以该基线为准。

## 0. 机制速览

- **会话租约本体**：`internal/agent/session_lease.go`。跨进程独占 = OS 文件锁（`tryTakeSessionLeaseLock`）+ 磁盘身份记录 `<session>.lease.json`（`SessionLeaseInfo{WriterID, PID, …}`，`publishSessionLeaseOwner` 写入）。取锁失败时 `SessionLeaseError.Info` 从磁盘读出持有者身份。
- **desktop 进程**：tab 的 controller 在 desktop 进程内取租约（PID=desktop pid，WriterID=desktop writer）。
- **项目 serve 进程**：`internal/servepool.Manager.spawn`（servepool.go:628 起）为项目派生 `reasonix-cli serve`（父进程=desktop，Job Object 收摊；spawn 时写 `serve.spawn` 派生登记表 = serve pid + owner desktop pid + image path，`reap_orphan.go:28`）。serve 端对被 GC 远程打开/恢复的会话取租约（PID=serve pid）。
- **desktop 与自家 serve 互不认识**：desktop 的本进程 runtime 注册表（`binds_session_runtime.go` `runtimeBySessionKey`）只登记 desktop 自己的 tab/detached runtime；serve 持有的租约在 desktop 眼里与任何第三方进程无异。

## 1. 租约判定入口全集（期望持有者）

| # | 入口 | 位置 | 触发 | 期望持有者 | 对「自家 serve 持有」的现行处置 |
|---|------|------|------|-----------|------------------|
| 1 | `leaseReclaimDecision` | desktop/app_lease.go:215 | reclaim 许可的纯判定核心 | 本进程 (PID+WriterID 双匹配)；orphanReclaim 开且持有者进程已死=孤儿可收回；其余=外来 | 外来（serve pid 活着）→ 不可收回 |
| 2 | `canReclaimCurrentProcessSessionLease` | desktop/app_lease.go:239 | 租约被拒后评估能否 reclaim | 本进程 zombie 可让位；活外来者尊重 | serve=活外来者 → 拒绝 reclaim（行为正确，但缺收养通道） |
| 3 | `ensureTabSessionLeaseForRebuild` | desktop/app_lease.go:182 | **tab controller 构建/重建的汇合点**（tabs.go:5476 主构建；model/effort/settings/MCP 等全部 rebuild 入口） | desktop 本 tab | **判外来 → 横幅 leftover（本次事故主入口）** |
| 4 | `tabEnsureSessionLease` | desktop/tabs_downgraded.go:1027 | #3 内部实际取租约 | desktop 本 tab | 同上 |
| 5 | `acquireCandidateSessionLease` | desktop/app_session_rebind.go:597 | rebind 候选 controller 取租约（会话切换/rebind 路径） | desktop 本 tab | 判外来 → userFacing 错误 |
| 6 | `claimSessionRuntime` | desktop/binds_session_runtime.go:295 | 构建前认领本进程 runtime 注册表 | desktop 本进程 registry（serve 不在其中 → miss，落到 #3） | miss（非判定错误，但无 serve 概念） |
| 7 | `reserveSessionRuntimePath` | desktop/binds_session_runtime.go:201 | rebuild 前路径预留 | 本 tab；同 key 本进程他 tab 持有 → 拒 | 不涉跨进程（错误无 Info → 不触发文案） |
| 8 | `deferredRebuildLeaseLooksFree` | desktop/binds_runtime.go:1793 | 延迟重建的只读探测 | desktop 本 tab | serve 持有 → probe=false → 延迟重建永不自动触发 |
| 9 | `tabHandoffSessionLease` | desktop/tabs_downgraded.go:65 | 恢复分支交接租约 | desktop 本 tab | 判外来 → 报错 |
| 10 | session takeover（desktop 侧） | desktop/binds_session_takeover.go:272、desktop/session_takeover.go:172 | 远程接管授权流程 | 授权后 desktop 持有 | handoff 预约形态，不经本判定 |
| 11 | write authority（session 包） | desktop/internal/desktop/session/session_write_authority.go:79 | 写权威切换 | desktop | 判外来 → 拒绝写权威 |
| 12 | 会话删除 | desktop/app_session_delete.go:103-107、desktop/binds_session_catalog.go:210-213 | 删除前确保租约 | desktop | 判外来 → 拒删 |
| 13 | 会话切换 transition | desktop/binds_session_transition.go:37-42 | 目标会话租约 | desktop 目标 tab | 判外来 → 拒切 |
| 14 | 恢复分支 recovery | desktop/binds_session_recovery.go:419-440 | recovery branch 取租约 | desktop | 判外来 → 报错 |
| 15 | session rebind | desktop/app_session_rebind.go:211 | rebind 租约错误面 | desktop | userFacing 错误 |
| 16 | turn 提交 | desktop/binds_turn.go:2321 | 提交时租约错误分类 | desktop | 归类为租约冲突 |
| 17 | 历史读取（只读） | desktop/binds_history.go:1670/1812/1902/2876/2896、desktop/binds_session_listing.go:441 | 列表/历史读，不取租约 | 只读无租约要求 | 持有状态仅作展示分支 |
| 18 | UI 投影 | desktop/internal/desktop/session/session_lease_guard.go、session_lease_holder.go | StartupErr/租约状态→runtime view/横幅 | 展示层 | 渲染 #3/#5 的错误文本 |
| 19 | 手动收养通道 | desktop/servepool_host.go:562 `RequestOwnershipFromRemote` | 侧栏「请求获取所有权」 | desktop 从自家 serve 拿回 | 已存在但 (a) 前端无调用点 (b) 按 topicID 当 name 传（serve 按 transcript base name 解析，形态不匹配）(c) 不接入打开路径 |
| 20 | 孤儿回收 | internal/servepool/reap_orphan.go `orphanDecision` | desktop 启动时回收死 desktop 的 serve | owner dead + serve alive + image 匹配 | 只管 owner 已死的真孤儿 |

## 2. 把「本 desktop 派生的 serve」判成外来持有者的位置（事故清单）

| 位置 | 触发条件 | 用户看到 |
|------|---------|---------|
| desktop/app_lease.go:125（`sessionLeaseBusyError.Error`） | 租约 Info.PID ≠ desktop pid（line 118-127 分支：只要不是本 pid 就走 leftover 文案） | 「启动错误：this session is held by a leftover background process (pid N); restart the desktop … or run taskkill /PID N …」 |
| desktop/app_lease.go:215 `leaseReclaimDecision` | info.PID≠self 或 writer≠own；orphanReclaim 关（默认）或 serve 活着 | （纯判定，无文案；决定 #2 拒绝） |
| desktop/app_lease.go:239-252 | #2 拒绝 → ensure/rebind 失败 | 同上（经 #18 投影） |
| desktop/app_session_rebind.go:610 | acquire 失败且不可 reclaim | 同上文案 |
| desktop/binds_runtime.go:1811 | probe 遇非本进程持有 | （无文案；延迟重建被压制） |

**根因一句话**：desktop 的租约判定只有三态——本进程 / 孤儿（owner 已死）/ 外来活进程；「本 desktop 用 servepool 派生、且 desktop 对其持有完整生杀权威（Job Object + serve.spawn 登记 + token）的项目 serve」被归入第三态。desktop/serves 独占语义本身没有错——错在 desktop 打开路径没有「自家 serve 持有时先请它让出」的通道（任务书假设「接管模式遗留的独占持有模型」**成立**：desktop 标签视图与其派生的项目 serve 是两个运行时，租约系统把互相视为外来者；desktop 端缺的不是新语义，而是既有 release-session 通道与打开路径的接线）。

## 3. 期望行为与理由

**期望**：远程（GC /tabs/open）或本地在未运行项目里打开一个标签之后，desktop 点开该标签应能直接打开并对话。

**理由与方案**：
- desktop 对自家 serve 有完整权威（spawn 记录 `serve.spawn`、Job Object 生杀权、per-project token），serve 端也早有 `POST /release-session`（internal/serve/serve.go:2097：仅释放当前绑定会话、turn 运行中拒绝 409、无预约释放后 desktop 下次写路径自取）。desktop 打开路径缺的只是：识别持有者=自家 serve → 调 release-session → 重试取租约。
- 独占语义保持不变（non-goal）：收养成功 = serve 让出、desktop 接管（GC 侧后续提交将得到明确租约冲突——desktop 用户主动点开=用户选择把会话拿回桌面）；serve 正在跑回合时拒绝让出，desktop 横幅指向真实下一步（等回合结束），不杀进程。
- 判据跨切换存活、取后端权威登记表（servepool.Manager 内存态 `p.cmd`，spawn 写入/stop 清除；desktop 重启时 Job 已收摊全部自家 serve，内存态为空与事实一致），不比 pid 孤证、不依赖 lease.json 是否被复用污染。

## 4. 横幅文案方向

- 自家 serve 持有（收养失败：serve 回合运行中）→ 「会话正由本桌面为此项目启动的后台运行时处理（pid N），等待其当前回合结束后重试；desktop 重新打开该会话时它通常会让出」——不再出现 taskkill/重启建议。
- 自家 serve 持有（收养其他失败）→ 同样标明自家后台运行时身份 + 稍后重试；重启桌面（会收摊 serve pool）作为最后手段保留。
- 真外来进程（第三方 CLI/另一实例）→ 保留现行 leftover 文案（重启 reap 孤儿 + taskkill 仍是对真孤儿/外来者的可行出路）。

## 5. `--token` 明文令牌评估（只评估，不实施）

**结论：风险成立但等级中低（本机攻击面），非本件修复范围，建议另立小件。**

- 现状：`internal/servepool/servepool.go` spawn 命令行带 `--token <token>`（servepool.go:645-651）；同 token 也已落盘 `serve.token`（0600，spawn 前写入）。Windows 上任何能列进程命令行的本机进程（WMI/`wmic`/`Get-CimInstance`/ETW）可读该 token；拿到 token 即可直连该 serve 的 127.0.0.1 端口读写会话。
- 缓解现状：serve 只绑 127.0.0.1（`--addr 127.0.0.1:0`），不暴露 LAN——攻击者需本机执行权限；而本机执行权限本身已能直接读会话文件与 `serve.token`（0600 但同用户可读）。因此**该 token 不是权限边界**：能读命令行的进程与能读 token 文件/会话文件的进程是同一信任级。真实增量风险≈0（不新增可越权面），主要是纵深防御与日志卫生问题（ps/进程列表里长期躺着活令牌）。
- 业界通行做法：敏感参数走 stdin/env/临时文件传递（如 `gh` 用 `GH_TOKEN` env、docker 用 config 文件）。本项目已有现成替身：token 已写入 0600 的 `serve.token` 文件，serve 端支持从文件读 token 即可把命令行里的 `--token` 摘掉（env 传递次之；stdin 在 detach+重定向下实现成本更高）。改动面：spawn 参数、serve 端 auth 读取顺序、桌面更新 helper 同类命令行核查。
- 建议：另立 P3 小件（纵深防御族）；不建议在本件顺带改（auth 读取顺序属于 serve 启动面，独立验证更稳）。

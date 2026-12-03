# Reasonix Fork: main-v2-stable

> **这是什么**：**长期维护的 fork 分支**——保留我们确实需要、但上游不一定会合并的特性；**2026-10-05 起不再追齐上游版本**（见下节更新）。
> **⭐ 决策宪法（最高优先级）**：`CONSTITUTION.md`——定位**三维**（v2 2026-11-17：多端并入好用） / 四条宪法 / 12 条判据 / 不做清单 / 已定决策台账。与本文件冲突时以其为准。
> **演进口径（2026-11-06 用户定）**：**独立演进，不再 merge 上游；上游 fix 仅作参考**（周扫心跳甄别安全/数据完整性/崩溃三类）。
> **当前基线**：官方 `v1.38.3`（2026-09-09 追齐 1.38.2~1.38.3，283 个上游提交；**此后停止追齐**）。
> **上游差异台账（逐版本，权威）**：`release-notes/FORK-vs-upstream.md`
> **各版本 release notes**：`release-notes/FORK-vX.Y.Z.md`
> **完整性核对清单**：`scripts/check-fork-integrity.mjs`（fork 特有锚点防丢；上游对照项随追齐终止降级）

## 与上游的关系（决策，2026-09-10 定；**2026-10-05 重大更新**）

> **⚠️ 2026-10-05 更新（用户拍板，方向性转变）**：
> 1. **不再追齐上游版本**——上游已入维护态（以 bug fix 为主），且追齐的冲突成本过高（classic 布局、fork 魔改面）。用户原话：「不做版本追齐是肯定的（冲突太多），但是上游实现的思路可以参考。」
> 2. **思路参考与单点吸收保留**：上游实现思路（如 #10257 的 session / content store / projection）**可以参考、可选择性 cherry-pick**（bug fix 通道），但须**渐进接入、切片化落地、每片可独立验证与回退**（用户：不想面对问题爆发）。
> 3. **classic 布局保留**（不退役；减法候选 R3 作废）。
> 4. **追齐类工作暂停/降级**：上游版本对照、上游 PR 本地体现核对、追齐 merge 流程。
> 5. **下方 2026-09-10 三原则中，第 1 条「保持对齐」已被本更新取代**；第 2/3 条仍有效（限单点/思路层）。

> **⚠️ 2026-11-03 更新（用户拍板，上游跟进口径细化 + 路线拍板）**：
> 1. **1.38.3 之后，上游我们只跟 bug 修复**——cherry-pick 通道仅收 bug fix；上游新特性/重构不再吸收。
> 2. **studio 线更新只参考、不照搬**——上游 studio 分支的演进（MCP Apps 宿主扩展、#12584 Intelligent UI、#11564 render_chart 内联渲染等）**一律只作设计输入参考**，禁止直接移植或照搬实现；fork 相关能力按自己的路线（MCP Apps 插件生态）自建。
> 3. **UI 交互能力路线拍板（同日）**：走 **MCP Apps 插件生态**路线（对齐 zcode UI Plugin 同款官方协议），形态为**内置插件、用户可选装、默认勾选**——不做 host 内建全家桶；不管上游 #11564「host 内建、不做插件」的裁决（已分道扬镳，两条路线并行）。
> 4. 背景评估锚点：fork 已继承上游 MCP Apps 宿主（MCPAppCard/AppBridge/appregistry，零改动）；差距 = 六个宿主扩展 API（callServerTool/sendMessage/updateModelContext/registerTool/widgetState/ui.surfaces）+ sampling，按插件生态需求逐项补齐。

**长期并行，不废弃。**（历史：2026-09-10 三原则）

1. ~~**保持对齐**~~ —— **已被 2026-10-05 更新取代**。（原：持续追齐上游版本；每次 merge 逐文件论证、保留魔改、双向 tree 比对。）
2. **吸收合理改进**（仍有效，限单点/思路层）—— 上游的重构或修复只要更优就采用，**哪怕它会替换掉我们自己的实现**。例：路径身份统一（#9511）、远程准入栅栏（#8749 系列）。
3. **向上游反馈**（仍有效，可选）—— 对有上游价值的能力以**高质量 issue + PR** 回馈；上游吸收后不必长期自己背（例：会话移交 #9692 覆盖 #8749）。

**为什么不能简单回归上游**：我们需要的部分特性上游不一定会合并（项目分组 #9222、颜色筛选 #9221 至今 open）。「不合并」不等于「不协作」——反馈与吸收仍在，但版本追齐已终止。

## 结构性纪律（2026-09-13，任务 38 沉淀）

追齐上游不只是"解 merge 冲突"，还有一层更隐蔽的成本：**我们自己制造的分叉**。任务 38 做 App.tsx 结构收敛时，反复撞到同一类问题，因此固化以下纪律。

### 1. 搬代码前，先查上游在目标位置有没有同名文件

```bash
git ls-tree -r --name-only upstream/main-v2 -- <目标路径>/ | grep -i <关键词>
```

**为什么**：任务 38 有**两批**（`sidebarIm`、`noticePreview`）都是"把代码从 App.tsx 搬到新文件"，而**上游早已在 `app-runtime/` / `app-shell/` 有做同一件事的文件**。结果是同一逻辑两套实现并存（`sidebarIm` 那次是 618 行两份），merge 时两份都要处理 —— **搬迁本为收敛，反而制造了新分叉**。

**正确顺序**：查上游 → 有则**先比对、把 fork 独有的部分并进去**；没有才新建文件。

### 2. 文本比对只作线索，不是判决

同名不等于重复。已见过的失效模式：

- **共享前缀**：`DesktopNavigationIntent` 文本上与上游一致，实际 fork 版**多三个 union 分支**（比对只看到第一支，因为那一支里恰好有分号）。
- **参数差异**：`sidebarImConnectionsFromBot` 只差一个 `nativeRuntime` 参数 —— 恰恰说明**上游才是新版**，fork 抄的是旧版。
- **行为不同**：`sameStringList` / `errorMessage` / `baseName` 两边都在，实现不同（上游更健壮），**盲目取上游会改变应用行为**。

**结论**：脚本给出候选，**逐个人读**后再决定是"删拷贝"、"取上游"还是"保留差异"。

### 3. 每次动 App.tsx 前后，跑这两个审计

| 脚本 | 查什么 | 基线 |
|---|---|---|
| `desktop/frontend/scripts/check-app-state-wiring.mjs` | App.tsx 里**被读却无人写 / 被写却无人读**的 state | 30 个 useState 全部正常 |
| `desktop/frontend/scripts/check-duplicate-definitions.mjs` | 同名导出定义在**多个文件** | 2 个（均为合理同名） |

两者都接了 `check:app-layers`（`build` 链里会跑），输出是**信号**不是门禁。**数字变大就说明又抄了一份或又漏接了一处**。

### 4. 结构收敛的真实目标

任务 38 的验收曾写作"`App.tsx` ≤200 行"，实测后修正为：**这靠分批搬状态达不到**（5380 行里 state 声明只占约 50 行，大头是 JSX 与 129 个 `useCallback`）。**≤200 行属于"重写成 `AppRuntime` 形态"，挂到 Electron 迁移（任务 61）一并达成**；本任务的实际价值是**持续消除双源**——它挖出的都是真缺陷（恒 0 的 epoch、两个 flag 驱动同一 footer、重复的上游探测）。

## 这个 fork 提供了什么

相对上游的差异规模：**314 个文件、+23320/-1083 行**（截至 v1.38.3）。

### 桌面 UI

| 能力 | 入口 / 说明 |
|---|---|
| **本地服务器 / 远程网关** | 设置 → 集成与连接 → 本地服务：开关远程网关、看监听地址、一键复制 gateway token；手机端（GrandCouncil）/ Tailscale 接入 |
| **已授权写目录面板** | 设置 → 权限：查看/增删会话级与用户全局写目录，可切换到窗口内任意会话管理 |
| **合并恢复副本** | **设置 → 存储与路径 → 工作阶段版本与副本 →「查看并合并会话副本…」**。列出所有带 recovery 副本的工作阶段，每行给 **主线 / 总计 / 共有 / 独有 / 孤立（主线已缺失）** 五项计数 —— **「独有」= 仅存在于该副本、未并入主线的事件数，数值大就说明那边有会丢的工作**；可先「**预览分支**」并「**查看尾部消息（确认现场）**」，再勾选「**合并所选**」（另有全量扫描 / 刷新）。合并把落选链中主链缺失的前缀段 graft 进新主线；**被完全覆盖的副本**归档进可恢复的回收区；**副本未覆盖当前记录时拒绝合并**。 |
| **项目分组**（fork 特有，#9222） | 项目树头部「新建分组」+ 项目右键「移动到分组」；**可折叠，状态跨重启保持** |
| **颜色筛选与排序**（#9221） | 项目树头部调色板按钮：按颜色筛选/排序，**支持多选**（上游只有设色数据层，无筛选 UI） |
| **搜索历史提问** | 长会话内搜索并跳转历史提问，滚到顶部加载更早历史 |
| **输入框草稿持久化** | 草稿 / 粘贴块 / 附件路径跨重启不丢（localStorage + `pagehide` 落盘，256KiB 上限） |
| **Topicbar 更多菜单** | 懒加载溢出菜单：导出会话（markdown/json/pdf/image）、复制、变更坞、终端、会话摘要 |
| **计划任务 / 心跳** | 侧边栏「自动化」：provider / model 可配置 |
| **子代理进度 TPS** | 工具 / 子代理卡片实时显示 `~N tok/s` 流式吞吐 |
| **桌面日志轮转** | `logs/desktop/desktop.log` 4MB 轮转、25 份上限（GUI 无控制台时的诊断日志） |

### Agent / 上下文

| 能力 | 说明 |
|---|---|
| **只读轮次预算加倍** | `extend_research_budget` 工具：软预算触发收敛后可 10→20→40→80（每 turn ≤3 次，时间闸门同步加倍） |
| **每轮上下文预算行** | 每轮注入 `<context-budget>41k/128k (32%)</context-budget>`；临近阈值时提示把关键决策写进项目文档 |
| **每轮当前时间锚** | 每轮 user 消息头部注入 `<current-time>…</current-time>`（RFC3339+英文星期+显式中文日期周几，914），长会话/隔夜会话不再靠历史推算时间（664）；中文锚防模型误读英文周几缩写（当日周四被误判周一两起事故）；缓存尾段追加、不碰稳定前缀 |
| **路径作用域规则** | `.reasonix/rules/**/*.md` + `paths:` frontmatter，按工作区实际文件清单过滤后折进系统提示；项目规则遮蔽同名用户规则 |
| **乐观并发写入** | 写工具可选 `expected` 基线参数，内容不匹配即 stale-content 拒绝，替代整工作区串行锁 |
| **派发指导单一真相源**（tl1933） | 子代理委派三档（经济/均衡/效率）退役：派发指导句并入常驻 `TaskTool.Description()`（共享读取面合并、独立域并行），并发/成本控制交给 `max_subagent_concurrency` 等硬护栏；每轮省 249–693 tokens 瞬态注入 |
| **高速模型执行模式** | 勾选「高速模型」后每轮注入 `<exec-speed-mode>high …指令…</exec-speed-mode>`（指令整体在元素内，664 修正闭合标签位置） |
| **分片压缩并行化** | 分块压缩片段走有界 worker pool（此前串行），超窗时半切递归 |
| **任务完成摘要** | 后台作业完成通知携带结果摘要（400 字符、CJK 安全、单行化） |
| **hook 作用域** | `HookConfig.AppliesTo`：`main` 跳过子代理、`subagent` 仅子代理（修「`match:*` hook 冻结子代理全部工具」缺陷） |
| **跨会话 unknown 状态自解释**（task 375） | `get_session_status` 的 unknown 记录与 `talk_to_session` 的回执在目标进程不可见时各带 hint：**unknown ≠ idle/dead**——先对照 lastActivity、再读目标 inbox.jsonl tail（权威派发证据），queued 只是入箱确认而非送达证明 |

### 服务端 / 远程

| 能力 | 说明 |
|---|---|
| **serve pool + 单入口网关** | 按项目懒启动 serve，`/p/<project-id>/*` 反向代理，bearer token，空闲回收 |
| **独立 CLI 网关** | `reasonix serve --pool`：headless Linux / NAS（systemd）托管 |
| **多项目会话浏览** | `GET /projects` 只读浏览器（读同一份 desktop-projects.json） |
| **图片上传端点** | `POST /attachments`（≤64MiB base64）→ 返回 `.reasonix/attachments/...` ref |
| **会话所有权移交** | `/release-session`、`/takeover-session` + 心跳过期自动释放 + `.takeover-request` marker |
| **`heldBy` 会话占用暴露** | `/sessions` 返回带 `heldBy`；列表 8 并发 preview + 非阻塞标题 |

### 配置

| 能力 | 说明 |
|---|---|
| **推理档位协议扩展** | GLM low/medium/high/**max**、MiMo none/low/medium/high、Kimi K3 专属档位归一化 |
| **用户全局公共写目录** | `[sandbox] allow_global`：跨项目免审批写目录 |

### fork 独有包（上游无此目录）

`internal/rules`、`internal/safego`、`internal/jsonutil`、`internal/servepool`

### 特性 × 设置入口 × 日志覆盖（2026-09-14 盘点）

设置的 22 个 tab 定义在 `desktop/frontend/src/components/SettingsNavigation.tsx` 的
`SETTINGS_NAV_TABS`。盘点结论：**28 项特性里只有 2 项有专属设置页、4 项有设置项，其余 22 项没有任何
UI 入口** —— 所以对大部分 fork 特性，**日志是唯一的可观测手段**，这也是本轮加强日志的原因。

| 特性 | 设置入口 | 日志覆盖（2026-09-14 后） |
|---|---|---|
| 本地服务器 / 远程网关 | ✅ 设置 → 连接 → **本地服务**（fork-only tab） | ✅ gateway access log + `feature=servepool` 生命周期 |
| serve pool + 单入口网关 | ✅ 同上 | ✅ spawn / 空闲回收 / degraded 退避 |
| 独立 CLI 网关（`reasonix serve --pool`） | ❌ CLI | ⚠️ 同上（无 GUI） |
| 已授权写目录面板 | ✅ 设置 → 权限 → 本会话已授权写目录 | ⚠️ 待补（`allow_global` 命中） |
| 用户全局公共写目录（`allow_global`） | ⚠️ 设置 → sandbox | ⚠️ 待补 |
| 会话所有权移交 / `heldBy` | ❌ serve 命令 + HTTP | ✅ `session_ownership.go` 原有 10 处 + `/sessions` 每响应一条汇总（`feature=session-ownership`） |
| 多项目会话浏览（`GET /projects`） | ❌ HTTP | ❌ |
| 图片上传端点（`POST /attachments`） | ❌ HTTP | ❌ |
| 合并恢复副本 | ❌ 会话右键菜单 | ✅ 已有 |
| 项目分组（#9222） | ❌ 项目树头部 | ✅ 创建 / 移动 / 折叠展开（`feature=project-groups`；折叠状态跨重启持久化，故必须留痕） |
| 颜色筛选与排序（#9221） | ❌ 项目树头部 | ✅ 筛选应用/清空 + 结果可见数（`feature=project-colour-filter`） |
| 搜索历史提问 | ❌ 长会话内 | ❌ |
| 输入框草稿持久化 | ❌ 自动 | ✅ 三处静默失败：读不出 / 写失败（降级内存）/ 超 256KiB 未持久化（`feature=draft`） |
| Topicbar 更多菜单 | ❌ | ❌ |
| 子代理委派档位 | ⚠️ 设置 → 子代理 + 输入框「+」 | ❌ |
| 子代理进度 TPS | ❌ | ❌ |
| 计划任务 / 心跳 | ❌ 侧边栏「自动化」 | ⚠️ 部分 |
| 桌面日志轮转 | ❌ | ✅ 本机制（4MB × 25） |
| 只读轮次预算加倍 | ❌ 工具 | ✅ 每次扩展记 rounds/remaining（`feature=research-budget`） |
| 每轮上下文预算行 | ❌ | ✅ Debug 级，含 advisory 标志（`feature=context-budget`） |
| 路径作用域规则 | ❌ | ❌ |
| 乐观并发写入（`expected`） | ❌ 工具参数 | ⚠️ 部分 |
| 高速模型执行模式 | ⚠️ 设置 → `settings.highSpeedModel` | ❌ |
| 分片压缩并行化 | ❌ | ✅ 每次运行的形状：chunks / concurrency / minCalls / budget（`feature=compaction-parallel`） |
| 任务完成摘要 | ❌ | ❌ |
| hook 作用域（`AppliesTo`） | ⚠️ 设置 → hooks | ⚠️ 部分 |
| 推理档位协议扩展 | ⚠️ 设置 → 模型 | ⚠️ 部分 |
| 历史分页 / 上翻加载 | ❌ | ✅ 计时落盘（`458cf74b6`）+ 三种失败原因与快切命中（`feature=history-paging`，`3accbc984`） |

**日志约定（新增，2026-09-14）**

1. **级别**：`REASONIX_DESKTOP_LOG=info|debug|trace`（默认 `info`）。设在环境变量而非设置项，因为要排查的失败往往发生在设置 UI 可用之前，且复现时用户本来就在改环境。
2. **前缀**：fork 特性相关的日志带 `"feature", "<name>"` 字段（`servepool` / `history-paging` / `sandbox-allow-global` …），便于 grep，也便于与上游行为区分。
3. **计时**：跨进程/跨 IPC 的阶段用 `desktop/tab_timing.go` 的 `ReportTabSwitchTiming` 落盘（前端 → 后端单向、fire-and-forget、低于阈值丢弃）。**加计时通道优先于读代码猜**——2026-09-14 切 tab 慢的定位就是靠它一次定死的。

## 数据兼容红线

- 不修改 `*.jsonl`、`*.events.jsonl`（WAL）、`*.meta`、`*.context.json` schema。
- 不修改 checkpoint v3 格式。
- 不修改 `config_version`。
- 不修改 CLI / ACP / 扩展协议 / Provider 请求序列化。
- 不改默认数据路径：`~/.reasonix` / `%APPDATA%\reasonix`。
- 不修改 `desktop/updater*.go`、`desktop/internal/update/`、`internal/repair/update.go`。

## 新特性开发规范（2026-09-16，依据上游 discussion #10269 教训）

上游 Electron 迁移（#9988）后的负反馈链（#10222 升级断裂、#10106 黑窗、#10171「先把基础做好」）说明：**架构野心若大于执行质量与用户退路，会直接反噬稳定用户**。fork 开发新特性时遵守：

1. **破坏性变更必须留退路**
   - 动存储布局 / 安装布局 / 会话格式前先问：旧版能否回退？回不来则**双写 + 验证再切**，禁止一刀切。
   - fork 无自动更新：文档写清手动安装/回退路径，不让用户自己撞墙。
2. **新能力默认实验开关**
   - 凡改变默认行为 → `experimental_*` 开关，**默认关**；关闭时零回归、可 A/B 对比。
   - 开关全链路：config → setter → **渲染表** → UI（任务 81/123 踩过漏渲染表的坑）。
   - 开关若**只在启动时读取**（如会话存储 v4 在 boot 建 bridge、boot 期注册的工具），保存后必须**主动提示 + 提供一键重启**，不能只写一行「需重启生效」让用户自己关掉再打开（2026-09-16 落地：设置页 banner + `App.RestartDesktop`，且**不**依赖 `experimental_restart_update` 门控）。
3. **先收敛再扩功能**
   - 一个 worktree 一条线；合并前跑完整验证（build + tsc + fork-integrity + 关键路径手测）。
   - 连续大改后留「稳住」窗口，不立刻叠下一批（对齐 #10171 社区诉求）。
4. **启动/打包链路先搜现成防护**
   - 黑窗根因是 launcher 未用仓库里已有的 `proc.Command()`。动启动链 / staging / 重启（任务 81/129）时禁止裸 `exec.Command` / 裸路径拼接，先 `git grep` 现成工具。
   - 出包验证覆盖：安装、升级、回滚、首启、无黑窗。
5. **权限与并发：默认可放开，不叠更严的锁**
   - 上游工作区整锁是效率痛点；fork 已有乐观并发写（#9213）与 `allow_global`。新特性涉及写权限时优先并行/目录级授权。
6. **保住 fork 独有「好用的旧东西」**
   - 经典布局、项目分组、颜色筛选等不轻易退役；合并上游必跑 `check-fork-integrity.mjs`，防静默丢样式/能力。
7. **双通道意识**
   - 版本号对齐上游但**不自动追最新**；上游不稳时停在稳定基线（1.38.3 策略）。
   - 架构级实验（Electron 线、session-v4 等）先本地包验证，不进默认 fork release。

8. **双方案并存：上游方案作保底，我们的更优方案作实验特性**（2026-09-17 用户确立）
   - 遇到「上游已有一个实现，而我们认为还有更好做法」时，**不要二选一，两个都要**：
     - **保底路径 = 上游已探索过的方案**（默认行为）。它经过上游验证、零额外维护成本，且**追齐上游时天然对齐**。
     - **增强路径 = 我们的更优方案**，挂在 `experimental_*` 开关后（**默认关**），开关打开时才替换/叠加保底行为。
   - **关闭开关时，UI 与行为应与上游一致**；打开开关才体现 fork 独有交互。
   - **落地要求**：
     - 增强路径须在 `scripts/check-fork-integrity.mjs` **登记锚点**（防被 merge 静默丢弃，同第 6 条）。
     - 保底路径必须**保持可用**——不得因为加了增强就删掉上游入口（按钮 / 菜单项 / 快捷键等）。
     - 任务单里要**同时写明两条路径的行为与验收**，不能只写增强路径。
   - **为什么值得这么做**：这条同时消解了「fork 魔改 vs 追齐上游」的长期矛盾——**默认路径即上游路径**，创新被隔离在开关之后，merge 时不必再为独有交互反复打补丁或手工恢复。
   - **实例（任务 160，2026-09-17）**：加载更早消息。上游已把该交互改为**按钮驱动**（`chat-older` 按钮，时在 `components/Transcript.tsx`，现位于 `components/TranscriptViewport.tsx`），fork 原有滚动触发因 `towardHistory` 要求 `scrollTop` 严格变小而在「已在顶部」时失效。**决策：默认补上上游的按钮（保底路径）**，**滚动触发改为 `experimental_auto_load_older` 开关控制（增强路径，默认关）**。

9. **新特性优先走实验特性落地，保留兼容行为**（2026-09-28 用户确立）
   - **次序规定**：新特性**默认路径 = 实验特性**（`experimental_*` 开关，默认关），而不是「先当默认行为上线、出问题再补开关」。第 2 条管的是「改变默认行为要开关」，本条把范围扩到**特性本身**——凡 fork 新增的能力，一律先挂在实验开关后试运行。
   - **保留兼容行为**：特性上线后，**关闭开关的旧行为路径必须始终可用且逐位不变**（不删旧入口、不迁移用户数据到新路径不可逆）；确需替换旧路径时按第 1 条「留退路」与第 8 条「双方案并存」执行。
   - **验收**：每件新特性任务单必须同时给出「开关开」与「开关关」两态验收（关=现状逐位一致）；未写关态验收的不收件。
   - **例外（范围限定）**：**不影响使用体验的新特性不强制做实验室开关**——判据是「用户可感知的行为/UI 是否变化」。内部性能优化、日志与可观测、测试与守卫、纯后端正确性修复等**用户无感**的改动，直接落地即可（开关反而制造配置噪音）；只有**改变默认行为或用户可见交互**的才必须走 `experimental_*`。拿不准时按第 2 条从严（先开关）。
   - **为什么**：上游的教训是把未收敛的行为直接推给全部用户；我们用开关把风险隔在默认路径之外——**默认永远是用户熟悉的那个应用**。

**参考**：discussion #10269 主贴（xiaokay2099）+ 本 fork 作者评论（Linearl：双通道 / 实验开关 / 双写 / 并行写与路径审批痛点）。

## 工具面生效通道边界（2026-10-25，tl-1195 前置核实沉淀）

**一句话：provider-visible 工具集只在 boot 期定格；运行期让工具面变化的唯一权威通道是新会话 / 重建运行时（重启）。压缩边界不刷新工具面；MCP / 插件的增删启停全部实时生效，且根本不触碰 provider 面。**

事实链（锚点核对于 `0f21c811a`，行号漂移以符号名为准）：

1. **provider 面一次定格**：boot 期 `applyUnifiedProviderToolSurface` → `Registry.SetProviderVisibleTools`（`internal/boot/boot.go:3016/3151`，全仓非测试唯一调用点）；运行期无任何代码再改 allowlist。`Agent.SetTools`（`internal/agent/agent.go:739`）语义就绪（下一请求生效）但全仓零调用者。
2. **MCP / 插件不占 provider 面**：内置 + MCP + 插件工具全部注册进 registry 供 `use_capability` 单点分发，provider 面只见核心工具 + use_capability。MCP server 增删 / 按会话启停 / 重连 / 服务端动态 `tools/list_changed` 均**实时生效**（registry 层换 adapter + 分发权撤授），不需要 reload，也不改变 provider schema——`internal/agent/mcp_dynamic_tools_test.go:144` 显式断言动态刷新前后 provider schema 字节不变。
3. **改 provider 面的唯一来源 = 设置开关**（工具优化聚合页族：multi_edit 直注 / restart_update / 能力组披露 / readBack 等），生效通道按设计就是「启动时定格，改开关需重建运行时（重启）生效」（各开关 hint 原文），与本文件「新特性开发规范」第 2 条（banner + 一键重启）一致。
4. **压缩边界不刷新工具面是现状语义，不是缺陷**：`TestCompactionDoesNotTearToolSurface`（`compact_tool_surface_atomicity_971_test.go:97`，971 断言②）钉死「压缩 pass 前后可见集与 schemaRev 逐位不变」。压缩点刷新工具面的完整方案（压缩边界钩子 + pendingToolRebuild + admission 入口兑现 + 动态守卫测试）已按 tl-1195 前置核实评估为**暂缓**：运行期无真实换面场景（见 2/3），机制成本与「低频设置开关免一次重启」的问题轻重错配，且竞品（主流 agent 会话）工具面一律会话定格 + 重启生效，无一做压缩边界换面。将来若出现真实的运行期换面场景，先重启该评估，勿凭空零散接线。

✅ **文案债已还清（2026-10-29 tl1251，`90fad33f84`，选「改文案」路线）**：工具优化聚合页三语文案（`settings.toolOptHub.effect/.pending/.warning`）已修复——现文案明示「两个生效点：新会话 / 恢复重启；/compact 只重建对话前缀、不重建工具表，改动需重启」，`task971-tool-opt-hub.test.ts` 逐字断言同步。历史背景：旧文案曾承诺「/compact 即可生效」，后端并无该快捷通道。

## 远程仓库（双远程说明，2026-11-26 tl1825 定稿）

本仓配置三个远程；**fork 日常与出包只用 `origin`**，`mirror` 是可检索镜像，`upstream` 仅历史参考（已停止维护，不再 merge）。

| 远程 | 仓库 | 角色 |
|---|---|---|
| `origin` | `Linearl/DeepSeek-Reasonix` | **fork 主仓 / 出包仓**：`main-v2-stable` 推送目标；fork release tag、`release-fork.yml` workflow、GitHub Release 全在这里 |
| `mirror` | `Linearl/reasonix` | **独立镜像仓，保留不删**：唯一存在目的 = **可被检索** |
| `upstream` | `esengine/DeepSeek-Reasonix` | 上游原仓，2026-11-12 停止维护；仅作历史对照，不再推送 |

**mirror 为什么保留**：GitHub 仓库搜索对 fork 仓库默认 `fork: false` 过滤——`origin` 是从 esengine fork 来的，在默认搜索里搜不到；`mirror` 是独立建仓（无 fork 关系），能出现在搜索结果中，是本 fork 在 GitHub 上被检索到的唯一入口（2026-11-17 实测实锤）。

**分工口径**：出包一律推 `origin`（见下方发布清单第 4/5/6 步）；`mirror` 不用于出包、不跑 CI，仅作可检索镜像。

## Release 与安装

- fork 仓库自行出 release 包，走正常安装流程覆盖官方安装。
- **版本号必须与上游对齐**：fork 在两个上游版本之间修多少 bug 都不自增，上游发新版才跟进。
- **包版本带构建时间戳**（2026-09-16 起）：本分支会长期停在 `1.38.3`，多个包共用同一版本号无法区分，
  因此包版本采用 `1.38.3-YYYYMMDD-HHMM`，**精确到分钟**（不到秒），例如 `1.38.3-20260916-1205`。
  于是 `versions/<name>/` 目录天然唯一，可回退到指定的那一次构建。两点约束：① 格式受
  `installlayout.versionDirRE` 限制，**只接受 `-` 后缀，不接受 `+`**；② release notes 文件名
  与包版本同名（`FORK-v1.38.3-20260916-1205.md`），workflow 的精确名查找直接命中，无需额外映射。
- 关闭自动更新：`[desktop] check_updates = false`。
- 不要删除/替换 `reasonix-update-helper.exe`。
- 回迁官方：优先官方安装器覆盖安装；也可重新开启 `check_updates` 等官方更高版本自动更新。

### Fork release 产物

- CLI：`bash scripts/fork-release.sh [version]` 本地构建多平台 CLI（unsigned）。
- Desktop：`.github/workflows/release-fork.yml` 手动触发，构建 unsigned 安装包/归档并发布到 fork 的 GitHub Release。
- 注意：fork release 不做 MINISIGN/SignPath/Apple 签名，不生成 `latest.json`，不镜像 R2；因此 fork 版请走手动安装，不要依赖自动更新。

## 验证状态（2026-09-10 更新）

- [x] `go build ./...` 主 module 与 `cd desktop && go build ./...` 均通过。
- [x] `scripts/fork-release.sh`（CLI release 构建脚本）。
- [x] `.github/workflows/release-fork.yml`（unsigned desktop release workflow，手动触发）。
- [x] 本地安装包：`scripts/build-local-installer.sh`（rsrc 图标注入 + wails build + NSIS）。
- [x] 测试：`internal/agent` / `internal/control` / `internal/recovery` / `evidence` / `tool/builtin` / `goaleval` / `boot` 全绿；desktop 定向（ServePool / Heartbeat / Settings / Remote / Admission）通过。
- [x] `tsc --noEmit` 0 错误；`node scripts/check-fork-integrity.mjs` **31/31**。
- [x] v1.38.3 已发布（tag `desktop-v1.38.3` + 9 平台产物）。

0. **合入扫描（2026-09-24 事故后新增，最先做）**：确认没有「做完没合就出包」——
   ```bash
   git branch --no-merged main-v2-stable --format='%(refname:short)' | grep -E '^(develop|wt-|feat/)'
   ```
   **非空即禁止出包**，除非明确裁剪范围并把未合分支逐个写进 release notes「本版未含」。
   事故实录：09-23 AB 基线定格（`ace410487`）后 15 个任务（批六 8 + 零散 7，含 196 图缓存修复）全在分支未合，
   `v1.38.3-20260924-1255` 照样出包 → 装机不含任何新交付、196 修复缺席致切 tab 慢。核查报告：
   `global-workspace/tasks/20260923并行开发-批次6/fork开发-批六未合缺口核查-20260924.md`

## 实验室 tier 升档 SOP（tl1844 清单化；tl1831d2 报告候选 D）

权威源 `internal/config/render.go` `labFeatureTiers` ⇄ 前端镜像 `experimentTiers.ts` `EXPERIMENT_FEATURE_TIERS`。**tl1844 起**计数常量（`LAB_TIER_COUNTS`）由注册表归并导出、fork-integrity tier 锚形状化（只钉机制存在性，数值一致性归自洽钉）——单键升档（案C 型）的**必改面只剩 5 处**，其余联动自动跟随或红点指位：

1. `internal/config/render.go`：该条目 `LabTierXxx` 翻档（权威源）。
2. `desktop/frontend/src/lib/experimentTiers.ts`：注册表条目值 + 条目注（拍板归因写条目注，不写史注——史注已移 git）。
3. `desktop/frontend/src/lab/lab-layout.yaml`：成员 `tier:`。
4. `desktop/frontend/src/lab/labLayoutDefault.ts`：成员 `tier:`（yaml 镜像，task722 逐项相等钉把守）。
5. `desktop/frontend/src/__tests__/task705-*.test.ts`（及各特性 own 测试的档位值钉，如 task707:123）：该特性档位**值**断言——值变才跟，红即精确指本行。

**自动跟随（零改动）**：`LAB_TIER_COUNTS`（导出）、task562 计数自洽钉、task1005 自洽钉、task707/tl1746 比对钉、fork-integrity :1485/:1490 tier 锚（形状化）。**伴随登记/退役（非纯升档）才需**：562③ 豁免清单（id 增删）、Go 条目棘轮下界与成员棘轮下界（有意增删随件调）。**验证**：`node scripts/check-fork-integrity.mjs` + `npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/task562-experiment-tiers.test.ts`（另 1005/705/707/704-switch 定向）须全绿；漏改 2–4 任意一处 → task562 布局漂移/双侧一致断言红并逐 id 指名（tl1844 突变实测）。

## 发布前检查清单（fork desktop）

1. **代码**：`git status` 干净 → `go build ./...` → `cd desktop && go build ./...` → `cd desktop/frontend && npx tsc --noEmit` → `node scripts/check-fork-integrity.mjs`（须全绿）
1b. **⚠️ 内存门禁（用户 2026-10-05 立；2026-10-06 厘清「准入 / 后验」两段）**：
   - **① 出包前（准入）**：**已知重大内存缺陷的修复必须已合并进包**（代码层面）—— 即「**不带着已定位的泄漏出包**」。判定依据 = 修复 commit 已在 `main-v2-stable`（`git merge-base --is-ancestor <sha> HEAD` 为真），**不是**核对运行曲线；
   - **② 出包后（后验）**：**装机后核对内存增长曲线** —— `%APPDATA%\reasonix\logs\perf\perf-sample-<YYYYMMDD>.jsonl`（5 分钟一条采样）的 `workingSetMb` / `heapInuseMb`，在等量负载下**不得单调增长**：
     - **健康基线（2026-10-03 / 10-04 实测）**：WS 峰值 ≈ **2.7GB**、heapInuse ≈ **2.6GB**、线程 ≤ 80、句柄 ≤ 1500；
   - **不合格实例（2026-10-05 实测，用户被迫重启系统）**：WS **7637MB** / heapInuse **14573MB** / private 15135MB / 线程 **227** / 句柄 **2771** —— 6.5 小时单调增零回落（`sessionDAGState.applyMessage` 占堆 68.6%，全量 JSON 解码）⇒ **任务 499**；
   - **门禁规则（2026-10-06 修正表述）**：**出包前** = 「**任务 499 的修复已合并进 `main-v2-stable`**」（不带着已定位的泄漏出包）；**出包后** = 装机跑曲线核对基线，不达标 ⇒ 判定修复未生效、进入下一轮定位+修复。用户原话：「这个内存泄漏问题**下次出包前要解掉**，否则我们的包就存在重大缺陷」。
   - **⚠️ 逻辑澄清（2026-10-06，用户指出）**：**运行曲线只能由「已装机的包」产生** ⇒ **不能当作「出包前」的通过条件**（否则是先有鸡还是先有蛋）。正确分工 = 「**修复进包**（前闸）」+「**曲线核对**（后验）」；后验不达标 ⇒ **判定修复未生效，进入下一轮定位+修复**，而不是"回滚出包"。

1c. **config.toml 键一致性抽查（任务 321 新增，2026-10-07）**：出包前用构建产物做一次启动冒烟——
   ```bash
   REASONIX_HOME=<临时目录> ./reasonix doctor 2>&1 | grep -E "unknown key|deprecated key"
   ```
   必须**无输出**（加载链的键感知零误报 = config.toml 键面与 render 表/example.toml 一致）；再抽查本版**新增或改名的 2~3 个键**：`reasonix.example.toml` 中的注释行、render 渲染值、`config --help` 文案三者能对上（防「render 表改了 example 没跟 / help 没跟」两类漂移）。感知机制本体见 `internal/config/config_key_warn.go`（未知/废弃键 warn，不阻断不改写）。

2. **文档**：`release-notes/FORK-vX.Y.Z.md` 含本版全部改动；`release-notes/FORK-vs-upstream.md` 台账同步；`desktop/wails.json` 的 `productVersion` 与 tag 版本一致
   - **在 `1.38.3` 上出带时间戳的包时**：notes 文件名与包版本同名（`FORK-v1.38.3-YYYYMMDD-HHMM.md`），
     **只写「本版新增」**（该包相对上一版包的差异）+ 升级提醒，**基线内容一律引用
     [`FORK-v1.38.3.md`](release-notes/FORK-v1.38.3.md)**。**不要整份拷贝**——拷贝会把
     v1.38.2 ~ v1.38.3 的追齐内容重复到发布页，把本版真正改了什么埋掉（2026-09-16 修）。
3. **⚠️ 前置硬检查（2026-10-06 踩坑沉淀）**：出包前**必须确认工作树干净** —— `git status --short` **输出为空**（**尤其不得有 `UU` 未解决冲突**）。
   - **实测教训（2026-10-06 00:25）**：合并线正在解决 506 合并冲突（`UU`：`App.tsx` / `SettingsPanel.tsx` / `labFlags.ts`）时，主对话误以为"482/499 已入主线即可出包"而启动了 `build-local-installer.sh` —— 所幸在 `[1/3] rsrc` 阶段即被察觉并终止，**未进入 Go/前端编译**，无坏产物。
   - **规则**：**看到树不干净（`M`/`A`/`UU`/`??`）就停下来**；若是合并进行中 ⇒ **等合并线给出"树净 + 合并后验证读数"再构建**。
3b. **本地包**（推荐先跑一遍）：`nohup bash scripts/build-local-installer.sh > /tmp/build.log 2>&1 & disown`（**加** `preserve_background_processes`；前台 115s 会被 SIGTERM，MSYS 无 `setsid`）→ 装后**逐项验证**（对应规则 4 的出包验证要求）：
   - **安装**：覆盖安装成功，快捷方式/图标正常
   - **升级**：从上一包升级后数据完好（会话、配置、项目）
   - **回滚**：能退回上一版本继续用（对应规则 1「留退路」）
   - **首次启动**：冷启动直达主界面，不卡启动页
   - **无黑窗**：Windows 启动瞬间不闪 console 窗口（#10106 同类问题的验收项）
4. **推送**：`git push origin main-v2-stable`
5. **tag**：先 `gh release delete desktop-vX.Y.Z -R Linearl/DeepSeek-Reasonix`（**不带** `--cleanup-tag`）→ 删远端 tag → 再推 tag。顺序反了会把重推的同名 tag 一并删掉
6. **dispatch**：`gh workflow run release-fork.yml -R Linearl/DeepSeek-Reasonix -f tag=desktop-vX.Y.Z`
7. **验证**：`gh release view desktop-vX.Y.Z -R Linearl/DeepSeek-Reasonix`，确认 9 平台产物齐全

**两个必背的坑**：① `gh` 默认解析到 upstream（esengine）→ 必须显式 `-R Linearl/DeepSeek-Reasonix`，否则 404；② fine-grained PAT 会 403 → 用 `env -u GITHUB_TOKEN gh ...` 切 keyring OAuth token。

## Bundle 预算棘轮规则（2026-09-20 用户定，改自 +0.1 旧规）

改 locale/CSS 等前端产物导致 `check-bundle-budget.mjs` 超限时，**一次放宽到位，步长加大**：
- gzip 类（zh / zh-TW / deferred app-shell CSS）：**+1.0 KiB**（实测值 + 1 headroom，取一位小数；2026-09-30 用户指令：原 +0.5 步长在构建间字节微抖下频繁精确边界炸——批八出包连炸 zh-TW/initial JS 两次，步长翻倍根治）
- raw 类（initial raw JS+CSS）：**+10 KiB**
- 每次上调在预算行旁注释：哪个任务加的、实测值多少、新步长依据
- 禁止按 +0.1 挤牙膏式上调——反复撞墙浪费时间（2026-09-20 合并批连撞 CSS/locale/raw 三道）
- **多任务批量构建豁免档（2026-11-06 用户补充）**：单次构建含**多个任务**（凑批出包，如 4~8 件/包）时，撞线后的单次预算提升可按任务数**翻倍放大**，**至多为基础步长的 8 倍**（如 gzip 1.0 KiB → 至多 8.0 KiB）——多任务共同增量摊到一次抬线里，避免逐件连撞
- **贴卡余量 < 下批改动量 ⇒ 提前抬，不等炸**（2026-10-05 派活方裁决）：余量进入「下批必炸」区间且下批已知有前端面时，按步长一次到位预抬。**正面实证（2026-10-05，501 合并）**：495 后预抬 initial 513→514、zh 88.5→89.5，501 三语 hint 落地实测 512.8/514.0、88.4/89.5——**若不预抬两线皆炸**（512.8>513.0、88.4>88.5）；同判据补抬 zh-TW 89.9→90.9（实测 89.7 余量 0.2）亦获追认

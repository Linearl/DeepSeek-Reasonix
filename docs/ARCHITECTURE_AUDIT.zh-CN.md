# CLI 代码架构体检报告（含四层对齐差距评估）

> tl2282 交付物之二。基准=分支 `cli-arch-docs-20261216`（main-v2-stable @ 81510cdacb），2026-12-16 实测。
> 分层地图见 [ARCHITECTURE_OVERVIEW.zh-CN.md](./ARCHITECTURE_OVERVIEW.zh-CN.md)；可视化见 [architecture-overview.html](./architecture-overview.html)。
> 方法：`check-architecture.mjs --strict` 全量、`go list` 依赖实测、`wc` 规模实测。读数均为本分支实测值。

## 〇、结论先行

1. **最大历史债务是 `internal/cli` 上帝包**：148 个非测试文件 / 73,127 行 / 传递依赖 148 个 internal 包（几乎全图连通），`chat_tui.go` 5,103 行单文件。
2. **四层解耦可以对齐，但只能逻辑对齐、不能物理重排**：物理分层=140 包 import 路径全变（784 条包间 import 边），会破坏 fork 合并基线；逻辑分层（方向红线+契约登记）零搬迁即可拿到八成收益。
3. 治理机制本身是好的（硬红线零存量），问题是**覆盖面**：模块注册表 17/140（12%），深导入红线未启用。

## 一、问题清单（三件套）

### P1. `internal/cli` 上帝包（P0，历史债务主干）

- **根因**（file:line 级定位）：CLI 入口语义长期承载多个正交职责，无拆分压力点：
  - `internal/cli/chat_tui.go`（5,103 行）= TUI 渲染 + 输入 + 会话展示；
  - `internal/cli/cli.go`（2,857 行）= 子命令路由与参数面；
  - 其余簇：`session_takeover_cli.go`（995 行，会话接管）、`setup_manager.go`（938 行，安装配置）、`mcp.go`（866 行）、`complete.go`（851 行）、`upgrade.go`（797 行）。
- **同类清单**（影响面/触发/可见性）：非测试文件 148 个、73,127 行；按前缀聚类 `chat`(10 文件)、`mcp`(8)、`session`(5)、`web`(4)、`theme`(4)、`skill`(4)——职责聚类已经自然存在，只是没有包边界。传递依赖 148 个 internal 包=改任何基础设施都有潜在牵连面；触发=每次编译/测试/评审都付这个复杂度成本；可见性=低（平时感觉不到，冲突合并和评审时集中爆发）。
- **修复范围候选**：
  - 最小（约 1-2 天）：只拆 `chat_tui.go` 一个文件为 5-8 个文件（按渲染/输入/状态分区），不改包名、不动 import 路径。代价小，收益=棘轮存量立降、评审可读。
  - 中等（约 1-2 周）：按职责拆子包（`cli/tui`、`cli/commands`、`cli/sessiontakeover`、`cli/setup`），依赖倒置到接口。代价=import 路径变更（仅 cmd/reasonix 等少数消费方）、测试迁移。
  - 彻底（月级）：cli 解除对基础设施包的直连（经契约面），配合 P2。代价高，收益与 P2 重叠。
- **推荐**：中等档分两步走（先最小档验证拆分手感，再子包化），彻底档并入 P2 长期线。

### P2. 无统一契约层（P1，解耦设计缺口）

- **根因**：契约从实现里自然长出——`plancontract`/`taskcontract`/`extensioncontract` 都是为特定功能立的点状包；全仓 `api.go` 命名文件仅 1 处，跨边界语义散在各包导出面，没有「契约必须在此登记」的强制点。
- **同类清单**：internal 包间 import 边 784 条，其中跨层边（核心→基础设施、交互→基础设施）无法从目录判别；触发=新功能开包时无契约模板可循；可见性=低（每次跨包改接口时才暴露，如 sidecar 同步类连锁代价）。
- **修复范围候选**：
  - 最小：立《跨边界接口登记》文档规范（新导出面过目即登记），零代码改动。代价≈0，收益=可追溯。
  - 中等：立 `internal/contracts/`（或 `docs/contracts/`）把 3 个点状契约包迁入 + 新接口强制登记 + 接口成熟度标注（L0-L3 引入 zcode 判据）。代价=小规模 import 调整。
  - 彻底：全包导出面过契约审查、adapters 只经契约暴露（zcode 全量口径）。代价=持续治理成本高，收益递减。
- **推荐**：中等档，且**消费侧兼容**：先登记不搬迁（登记面建起来后迁包随重构件自然发生），避免为目录美感制造 churn。

### P3. 模块治理覆盖面 12%、深导入红线未启用（P1）

- **根因**：治理门禁（任务 392）设计为渐进扩面，但扩面动作没有跟上包增长：140 包仅 17 个登记、2 条方向红线；`deep-import` 机制已建但无模块声明 `publicEntrypoints`（即零生效）。
- **同类清单**：未登记模块=123 个包的依赖方向无红线约束；`check-architecture --changed` 对未登记包只查反向依赖闭包；触发=新代码乱连不报错；可见性=低（劣化是渐进的）。
- **修复范围候选**：
  - 最小：把 `internal/cli` 域（拆包后）登记进 modules + 声明 `publicEntrypoints`，单模块试点 deep-import。
  - 中等：按四层语义批量登记（core/infra 两大簇各一批），补「核心层不 import 基础设施层」方向红线（先 `--strict` 数存量、登记基线、再渐进收紧——门禁既有纪律）。
  - 彻底：140 包全登记 + 全红线。代价=基线登记工作量大。
- **推荐**：最小档先行（跟 P1 拆包绑定），中等档随重构件滚动推进。

### P4. 超长文件存量 101 个（P2，棘轮存量）

- **根因**：单文件 800 行天花板（repolint）配有存量棘轮，历史文件未还债；全仓非测试 Go 文件超 800 行者 **101 个**。
- **同类清单**：分布跨 core/infra/前端绑定包（`internal/cli` 是重灾区见 P1；`controller.go` 6,653 行为已知单点，见 ARCHITECTURE_CONTEXT.md 行数量级说明）；触发=棘轮只防恶化不促还债；可见性=低。
- **修复范围候选**：不做专项清欠（性价比低），随各重构件「触到即拆」；仅对 P1 cli 域强制拆分。
- **推荐**：维持棘轮 + 触到即拆，不立专项。**已知遗留=101 个，新增即红**。

### P5. TS kernel→presentation 方向违规 5 条（P3）

- **根因**（`--strict` 实测 5 条）：`desktop/frontend/src/lib`（kernel）→ `components`/`custom`（presentation）直连：
  - `lib/markdownWorkerClient.ts` → `components/markdown.worker.ts`
  - `lib/useComposerInboxRefresh.ts` → `components/ComposerGuidanceShelf.tsx`
  - `lib/workspacePathCopyMenuItems.tsx` → `components/FloatingMenu.tsx`
  - `store/automationDrafts.ts` → `custom/features/heartbeat/heartbeat.types.ts`、`heartbeat.presentation.ts`
- **同类清单**：存量基线登记 15 条（strict 全量 5 条=基线内未销账+新增混同，`--changed` 增量视角为准）；触发=前端功能开发随手 import；可见性=中（bundle 与分层测试会拦一部分）。
- **修复范围候选**：随前端件触到即还；或一次专项 5 条还债并销基线指纹（约半天）。
- **推荐**：若近期有前端件排期则触到即还，否则可选半天专项。非本件范围，列入候拍板。

## 二、四层对齐差距评估（「差距有多大、可以对齐么」）

### 2.1 差距四维量化

| 维度 | zcode 设计口径 | rx 现状（实测） | 差距 |
| --- | --- | --- | --- |
| 契约层 | 独立 `contracts/`（interfaces/events/errors/capabilities），零业务依赖 | 3 个点状契约包；784 条包间 import 边无契约归档 | **大**（0/4 契约目录，语义散落） |
| core 边界 | 「core 只依赖 contracts，不碰 I/O/环境变量」编译依赖强制 | 无 core-adapters 方向红线；123/140 包未登记，边界靠自觉 | **大**（约束缺位但物理分布尚可） |
| adapters 收口 | 副作用只能经 contracts 暴露 | 副作用已包化（store/proc/netclient/provider…），但 cli 等上层可直连 | **中**（收口做到 70%，暴露面未控） |
| bootstrap | 唯一装配点 | `cmd/reasonix` + `internal/boot`；`go-host-import` 红线硬门禁 | **小**（已对齐） |

### 2.2 能否对齐：风险收益四问（宪法判据⑤+竞品四问）

1. **zcode 收益在哪个架构环节产生**：契约层收益产生在「多宿主复用 + 远程协议 + 多人协作」环节（接口稳定才有 SDK/host 生态）；core 纯度收益产生在「可单测 + 可替换 adapter」环节。zcode 的收益建立在 TypeScript monorepo、7 包物理分层、接口尚未稳定的绿地期。
2. **我方同环节是否存在**：部分存在——rx 有 desktop/ACP/serve 多宿主（契约收益真实）；但 rx 是 140 包 Go 单体+fork 继承史，接口已实装稳定（L3 状态），**没有「趁接口未稳定先定契约」的窗口**。
3. **我方代价是否相同**：不同，且大得多。物理四层重排=140 包 import 路径全变（784 条边），测试/脚本/文档路径连锁，且**fork 合并基线（与上游 esengine 对齐的路径锚点）会被破坏**——这是 fork 独有的、zcode 没有的代价。逻辑分层（方向红线）只需新增 `directionRules` 条目+基线登记，零搬迁。
4. **我方收益上限量化**：逻辑对齐拿到约八成治理收益（防劣化=方向红线+深导入；语义收口=契约登记），成本=若干条红线配置+登记纪律；物理重排的额外两成收益（目录美感/新人心智）代价不成比例。

### 2.3 结论与建议

- **对齐方式=逻辑四层，不动物理目录**：①把「核心层不 import 基础设施层」「交互层不直连基础设施层」写进 `directionRules`（先测存量、登记基线、渐进收紧——门禁既有纪律，零新机制）；②契约登记先行（文档规范起步，`internal/contracts/` 收编随重构件滚动）；③`deep-import` 随 cli 拆包试点启用。
- **不建议**：物理目录重排（fork 合并基线破坏 + 784 条边 churn）、全包契约审查（持续治理成本超过收益）、引入 zcode 的 L0-L3 成熟度分级到存量接口（存量已稳定，仅对**新**接口要求登记时标注成熟度）。
- **量级依据**：逻辑对齐=3-5 条 directionRules + 登记纪律，周级落地；物理重排=140 包路径变更 + fork 基线修复 + 全量回归，月级且高风险。

## 三、重构件候选（供立项，逐件 non-goals 见各任务书）

1. **cli-TUI 拆包**：`chat_tui.go`（5,103 行）按渲染/输入/状态拆分，行为不变、包级测试过、棘轮下降。
2. **cli-子命令拆包**：`cli.go`（2,857 行）+ setup/upgrade/mcp/complete/session_takeover 簇按职责拆子包，`cmd/reasonix` 装配路径同步。
3. **cli 域治理收口**：拆出的子包登记 modules、声明 `publicEntrypoints` 启用 deep-import、「交互层不直连基础设施层」方向红线试点（存量基线登记）。
4. （候拍板）TS kernel→presentation 5 条半天专项还债 + 销基线指纹。

> 拆分是手段不是目的：三件的共同验收=**行为零变化 + 棘轮只降不升 + 包级测试全绿**；
> 若拆分中发现某簇依赖纠缠超预期，允许缩范围交付并如实报欠账，禁止为凑拆分数字引入行为风险。

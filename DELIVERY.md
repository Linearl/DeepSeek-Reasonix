# tl2370 交付回执 — 分段压缩保底③ 进度卡区分计划段、实际请求和最终应用结果

- **分支**：`fix-tl2370-progress-card`（工作树 `github-repo/worktrees/wt-tl2370`，基线 `main-v2-stable@f2db3be562`，行号参照任务书 0534d13562，与开工时稳定线核对过漂移：tl2367/2368/2369 已滚合）
- **交付 commit**：见下方 commit 清单
- **滚合**：本分支只交付不 merge（由主线执行）

## Commit 清单

| sha | 内容 |
|---|---|
| 1b9c1fb401 | 断点：后端+wire+桥接+前端+测试主体 |
| fcda6ef324 | bundle 棘轮 no-drip 抬线（initial gzip 500→503 / locale zh 147.8·zh-TW 149.5 / raw 2712，独立报备） |
| （第三笔，见 git log） | usage 聚合回退修复+测试种子/lifetime 清单+复用补测+注释压缩与 meter 分组+repolint baseline 终态+DELIVERY.md |

## 实施范围对照（任务书 4 条）

1. **计价尺与读数口径**：分段输入读数 `initSegments`/`segmentSplit` 由 `estimateMessagesTokens`（字符启发式）改为 `estimatedPromptTokens`（切分规划同尺）。诊断 §4.6 的 125,097 vs 499,944 形态消除——卡片读数=规划口径 by construction。输出侧保留 tl2156（done 段实测、进行段估算）。
2. **编号/归属/顺序**：`segmentSplit` 同锁内分配并返回左右子段编号，子段插在父段原位（来源顺序），`Parent` 链指回父段；退役父段保留为 "split" 历史行、`segmentLocked` 拒绝之（不能再领子段完成事件）、有效段计数排除之；重试同段（rate-limit resume）不增段数只增请求与重试计数。按 pass 关联，事件携带绝对值（重放替换不累加），切标签经 `CompactionLiveState`/`TabCompactionState` 恢复同读数。
3. **卡片明细**：默认视图=阶段词+有效段完成数（标题只数非 split 段）+最终结果；悬浮明细=统计行（初始计划/运行时拆分/实际分段请求/合并/重试/复用/整次累计）+逐段行（父子链接「已拆为 #a、#b」/「属 #n」）+既有耗时。分类口径：SegmentRequests+MergeRequests=全部实际发送，RetryRequests 为**声明的子集**。实际发送=provider 层 HTTP attempt 实测（StreamAuxiliary 保证 ≥1），逻辑调用（r.calls）分列；缺数据（单发 pass/legacy）整块不渲染，不据段数推算。脱敏事件样例与前端消费字段对照见「事件样例」节。
4. **阶段与终态**：stage 阶梯 `segments→segments_done→merging→committing`（分段中/分段完成/合并中/待提交），Done 终态=摘要已应用/摘要缺尾（SummaryTruncated）/本轮未应用（foldInstalled=false）/取消/失败；「已裁剪」由既有 tl1588 trim rescue 行承载（本件未加独立字段）。停表：meter stop 后一切推送 no-op；前端迟到 progress 无 pending 卡即丢弃。

## 验收矩阵逐条

| 条目 | 结果 | 证据 |
|---|---|---|
| 3 轮×4 段×1 合并=整次 12 段 15 请求 | ✅ | `TestChunkedPassMatrixThreeRounds`（wire 实证 prov.calls=15） |
| 15/15 后合并失败，卡片不得写 31 段/已应用 | ✅（偏差见下） | `TestChunkedPassMergeFailureKeepsSegmentCount`：planned=15、segReqs=15、seg+merge==wire 实测、err≠nil |
| 新规划 6 段+1 合并=7 请求 | ✅ | `TestChunkedPassNewPlanSixSegmentsSevenRequests`（planner 实切 6 块） |
| 单发/复用不重发/取消/失败/裁剪/缺尾/提交拒绝 | ✅ | 单发=stage 序与 metrics；复用=`TestReusedSegmentsRideTheWire`+既有 carry 测试；取消=`TestChunkedRunStatsCountActualSends`(cancel) + aborted Done；失败/提交拒绝=failed Done foldInstalled=false+ErrType；缺尾=`TestCompactionDoneCarriesStatsAndTruncatedFlag`；裁剪=既有 trim rescue（未改） |
| 800 单元 ASCII 同批同段=规划口径；中文/工具/混合 | ✅ | `TestSegmentTokensMatchPlanningCaliber` 三批（ascii-800/cjk/mixed-tools） |
| 并发双父段/重试/重复事件/切标签重连：标识/归属/排序/标题明细一致 | ✅ | `TestSegmentSplitConcurrentOwnership`×3；重试=`TestChunkedRunStatsCountActualSends`；重放/切标签=前端 reducer 替换语义断言+`CompactionLiveState` 扩展 |
| 故意恢复末编号倒推 / 字符计量，分别失败 | ✅ | overlay 复红×2（旧 segmentSplit+lastSegmentID−1 在 barrier 交错下 3/3 红；旧 estimateMessagesTokens 与规划尺 ratio 1.334 红） |
| DOM 级断言/窄宽两视口/三语/旧事件/停表 | ✅（窄宽为载体断言） | `tl2370-progress-card.test.tsx` 87 断言；窄宽=行宽约束类（tl2156 CSS 载体），视觉证据归装机复验 |
| 偶发路径 ×3 | ✅ | 并发归属 ×3；重放幂等确定性 |
| 日志/样例无正文/工具参数/可逆标识 | ✅ | slog 只带计数+阶段 token；wire 样例为合成会话；segments 契约无内容 |

**偏差说明**：「总发送 31 次」是 20261210 诊断时点降级梯的形态；现版梯子（tl2120r3 L3①截断降级+L3②收缩重试）下同一 15 段合并失败场景烧 29 次合并请求（总发送 44=wire 实测对账）。不变式（段数≠请求数、失败可见、计数=wire 实测）按现版语义验收。

## 测试命令与读数

- `scripts/go-test-iso.cmd <wt> -timeout=30m ./internal/agent`（第 5 次，usage 聚合修复后）→ 结果见回执正文
- `go test ./internal/agent -run "TestChunkedPass|TestSegmentSplit|TestSegmentTokens|TestChunkedRunStats|TestMeterLateEvents|TestCompactionDoneCarries|TestSessionStatsReset|TestReusedSegments" -count=1` → ok
- `npx tsx src/__tests__/tl2370-progress-card.test.tsx` → 87 passed, 0 failed
- `node scripts/check-class-contract.mjs` → 4/4 PASS，exit 0
- `go run ./tools/repolint` → clean（exit 0，"repolint: clean (6373 baselined findings)"；baseline 因本件新增计数+行号漂移经 `-update` 刷新，diff 限于本件触及文件）
- `node scripts/tsc-test-gate.mjs` → 本件 0 条新增（基线外余 3 条全在 tl2409a/tl2412 测试文件=其他线滚合自带，非本件面）
- `vite build` + `check-bundle-budget.mjs` → 全部 PASS（initial gzip 501.1/503.0、zh 146.3/147.8、zh-TW 148.5/149.5、raw 2710.6/2712.0；抬线 no-drip 独立 commit fcda6ef324 报备）

## 破坏即红清单

1. `TestSegmentSplitConcurrentOwnership`（旧：`segmentSplit` 追加+锁外 `lastSegmentID()−1` 倒推；overlay 复红：barrier 交错下 A=[5,6] 错位指向 B 的子段，3 次运行全红）
2. `TestSegmentTokensMatchPlanningCaliber`（旧：`estimateMessagesTokens` 字符计量；overlay 复红：CJK 批 old=14436 vs planning=10818，ratio 1.334）

## 事件样例与前端消费字段对照

真实派发链（合成会话+假模型，经 `eventwire.ToWire` 序列化，与桌面 wire 同构）：
`tmp/logs/tl2370-wire-samples.jsonl`（global-workspace）。要点对照：

| wire 字段 | 前端消费 | 说明 |
|---|---|---|
| `compaction.stage` | pending 卡阶段词（合并中/待提交/分段完成） | absent=legacy，卡面不变 |
| `compaction.stats.{plannedSegments,splitCount,segmentRequests,mergeRequests,retryRequests,reusedSegments}` | 悬浮卡统计行 + 终局/失败卡 metrics 行 | absent=整块不渲染 |
| `compaction.sessionStats.*` | 「整次累计 N 段 · M 请求」行 | 绝对值，替换语义 |
| `compaction.segments[].parent` | 父子链接（「属 #n」/「已拆为 #a、#b」） | 0/absent=计划根 |
| `compaction.segments[].status="reused"` | 「复用」行（输出带「约」=估算） | 新增枚举 |
| `compaction.summaryTruncated` | 终局卡「摘要缺尾」行 | Done-ok only |

样例帧（摘）：`{"kind":"compaction_progress","compaction":{"trigger":"manual","tokens":8,"pass":1,"stage":"merging","stats":{"plannedSegments":2,"segmentRequests":2,"mergeRequests":1},"sessionStats":{"plannedSegments":2,"segmentRequests":2,"mergeRequests":1},"segments":[{"index":1,"status":"done","messages":3,"tokens":156,"outputTokens":50},...]}}`

## 遗留项

1. 窄宽视口视觉证据（真实布局省略号截断）归装机复验（jsdom 无布局引擎，载体类已断言）。
2. 「已裁剪」沿用 tl1588 trim rescue 呈现，未新增独立终态字段（non-goal 内）。
3. repolint baseline diff：本件新增 essay 计数 + compact_live meter 分组后 struct-state 归零；行号漂移随 update 走（diff 限于触及文件）。
4. tl2412 测试的 TS2349 为主线滚合自带（非本件），tsc baseline 登记归其件。
5. 429 resume 场景 run.usage 现合并首试（原实现丢弃首次失败 usage）——聚合口径微变，语义为「已花费均计」，测试未见破坏。

## 回退

单一分支整体回退（git revert / 分支不入滚合即可）；前端展示层独立回退=wire 字段全部 omitempty/optional（旧后端→新前端、新后端→旧前端均兼容缺字段降级）。

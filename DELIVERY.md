# tl2406 交付回执 — 记忆索引畸形行永生机制治理

- **分支**：`fix-tl2406-malformed-index`（基于 main-v2-stable @ f2db3be562）
- **工作树**：`github-repo/worktrees/wt-tl2406/`
- **状态**：开发完成，验收 6 条全部落地（读数见下），未 merge（按纪律交分支）

## 交付面

### B 段（核心）断永生 + 流式化
| 文件 | 内容 |
|---|---|
| `internal/memory/index_limits.go` | **阈值常量单源 + 结构判据**（tl2405 消费，见下） |
| `internal/memory/index_scan.go` | 流式逐行扫描器（任意行长内存有界；UTF-16 BOM 拒绝；截断上报） |
| `internal/memory/index_flush_tl2406.go` | `flushIndexIn` 流式重写（两遍扫描：classify → execute）+ 写入侧自愈 |
| `internal/memory/store_index.go` | `indexLinesExceptIn` 流式化（删除整读 `readIndexIn`） |
| `internal/memory/store.go` | 旧 `flushIndexIn` 移除（指针注释） |

### A 段存量治理工具
| 文件 | 内容 |
|---|---|
| `internal/memory/reclaim.go` | `ReportMalformedIndex`（只读报表，任意文件含备份）/ `ReclaimMalformedIndex`（备份→重建→隔离→原子发布，幂等） |
| `cmd/memoryindexreclaim/main.go` | CLI 入口（`-file` / `-dir -report` / `-dir -execute`） |

### 测试件（4 个新增测试文件）
`index_scan_tl2406_test.go`（8 测试）、`index_flush_tl2406_test.go`（6 测试）、`reclaim_tl2406_test.go`（6 测试）、`reclaim_memory_tl2406_test.go`（1 内存安全门）

## 阈值常量单源（供 tl2405 消费）

位置：`internal/memory/index_limits.go`
- **`ManagedIndexLineMaxBytes = 4096`**（导出）——索引行字节上限。tl2406 用于「巨行」判定（≥此值的非托管行隔离）；**tl2405 写入侧上限请直接消费此常量，勿另设**。
- `indexScanBufferBytes = 64*1024`（包私有）——扫描器缓冲。
- `ReclaimedDirName = "_reclaimed"`（导出）——隔离目录名。
- 结构判据 `indexTargetRe`（`- [x](name.md)` 无需 em-dash）与分类器 `classifyIndexLine` 亦在此文件，tl2405 若需「长度只是巨行子类标记」的语义直接复用。

## B 段修法评估定案（任务书 §四.B 三候选）

- **选定：候选 1 写入侧自愈（flushIndexIn 内联处置）**。理由：畸形行的全部代价集中在写路径（Save/Archive/Delete/reindex 每次整读两次+双副本）；在 flush 内联处置让畸形行在第一次写入时即被重建/隔离，断根且无需独立入口；正常文件只多一个正则+长度检查，零额外开销。
- **候选 2 读取侧瘦身：在代码现状下天然成立，无需实现**。注入链（`Load → ListAll → IndexFrom/RenderInjectionIndex`）从条目文件本体渲染，不读 MEMORY.md；畸形行从不进入 session-context。此为实况核实（非假设）。
- **候选 3 文件级自愈：冗余，不另建**。候选 1 已让每次写入自带治理，超阈值文件在下次写入即收敛；再加阈值触发器是第二真相源。
- **附带修复**：`flushIndexIn` 与 `indexLinesExceptIn` 整读全部流式化（内存放大器本体，tl2404 事故路径），峰值内存 O(64KB 缓冲) 与输入体积无关。

## 任务书偏差（以代码实况为准）

1. **验收 3 的 `decisionPatternsIndexLines`**：该函数（`internal/agent/decision_pattern_block.go`）解析的是**决策模式固化文件**（DP-NNNN），与 MEMORY.md 无耦合；`effectiveDecisionPatternCount`（decision_solidify.go）同属 DP 链。MEMORY.md 真正的注入链是 `Store.IndexFrom / RenderInjectionIndex`（条目本体渲染）——验收 3 按此实测（回收前后逐字节一致）。
2. **数据源**：`memory/_backup/MEMORY-bloated-4.2GB-20261221-0952.md.bak` 与健康版对照**均已不在盘上**（全盘 `.zcode/cli/memories` 与 tmp 搜索无 `.bak`）——按任务书预授权改用**等比缩小样本**（9,050,836 字节、77 行：60 空行 + 8 条 ~1MB 巨行 + 6 健康托管行 + 短孤儿，生成器 `global-workspace/tmp/scripts/tl2406-gen-sample.py`）。
3. **当前真实 MEMORY.md**（33.5KB、227 行）：**221 行全部健康托管、零畸形零巨行**（tl2404 止血后已恢复健康；任务书 §四.A 所述「12 条非托管行」批次已不存在）→ A 段重建路径以 fixture 测试验证（`TestFlushRebuildsDamagedLineWithLiveTarget`），真实库无需清理，report 模式确认零写入。
4. **「巨行重建失败」处置补充**：任务书两分类（可重建 / 真孤儿）之外，实测第三态「有 `](name.md)` 结构但目标文件不存在且巨行」（4.2GB 批次 277 条族）——若降级为保留则永生未断。定案：**巨行+重建失败 → 一并隔离**；短行+重建失败 → 保留+响亮日志（热路径不删手工内容）。
5. **`internal/agent/memory.go:23` 已不存在**：整文件常驻点已随架构演进消失（现 `Set.Index` 由条目池渲染）；本件消除的是写路径残余的整读放大器。

## 验收 6 条读数

| # | 验收 | 结果 | 证据 |
|---|---|---|---|
| 1 | 破坏即红 | ✅ | `TestSaveQuarantinesGiantUnmanagedLine` / `TestSaveQuarantinesGiantLineWithDeadTarget`：4MB/12MB 巨行 fixture 一次 Save 后 `Contains(巨行前缀)` 反断言 + 体积 <64KB + `_reclaimed` 记录含行号/字节数 + 健康行零丢失 |
| 2 | 存量清理 | ✅ | `TestReclaimExecutesAndPreservesEntries`（List() name 集合前后一致）+ 等比样本 CLI 端到端：**9,050,836B → 896B**，8 巨行隔离、6 健康行+标题保留、`_reclaimed/` 含 quarantine+backup+头注 |
| 3 | 注入链不受影响 | ✅ | `TestReclaimInjectionChainUnchanged`：回收前后 `RenderInjectionIndex` 与 `Index()` 逐字节一致（偏差说明见上 #1） |
| 4 | 失败隔离 | ✅ | `TestReclaimBackupFailureAborts`（备份失败 → err + MEMORY.md 字节不变）+ `TestFlushFailureIsolationOnQuarantineError`（隔离写失败 → flush 中止零变化，解除障碍后下次写入自愈重试成功） |
| 5 | 回归门 | 见下 | go vet 0 诊断；repolint（不带 -update）exit 0；包级全量测试全绿（读数见下） |
| 6 | 内存安全门 | ✅ | 动态：`TestReclaimAllocSublinearInInputSize`——输入 8×（1.5MB→12MB），TotalAlloc 增量比 **1.85**（线性应为 8×，阈值 5×）读数 316KB vs 585KB；静态：`TestNoWholeFileIndexReads` 断言包源码无 `ReadFileUTF8/os.ReadFile/io.ReadAll` 对 MEMORY.md 的整读模式 |

## 测试命令与读数

```
scripts\go-test-iso.cmd <wt> "-count=1" "-run=TestScan" ./internal/memory        → ok 1.095s
scripts\go-test-iso.cmd <wt> "-count=1" "-run=TestFlush" ./internal/memory       → ok 1.340s
scripts\go-test-iso.cmd <wt> "-count=1" "-run=TestSaveQuarantines" ...           → ok 0.738s
scripts\go-test-iso.cmd <wt> "-count=1" "-run=TestReclaim" ./internal/memory     → ok 2.006s
scripts\go-test-iso.cmd <wt> "-count=1" "-timeout=25m" ./internal/memory         → 包级全量（读数见下方补记）
go run ./tools/repolint（不带 -update）                                          → exit 0（读数见下方补记）
go vet ./internal/memory ./cmd/memoryindexreclaim                                → 0 诊断
```

## Commit 清单

| sha | 内容 |
|---|---|
| `b62ee5885a` | B 段：flushIndexIn 流式重写断永生 + 常量单源 + 流式扫描器（7 文件，+1160/−81） |
| `c5f600bddf` | A 段：Reclaim API + cmd/memoryindexreclaim + 内存安全门（4 文件，+761） |
| `69ffbf3aa4` | style：gofmt 补课 tl2296 缩进残留（5 文件，与本件逻辑无关的既有格式偏差顺带修正） |
| `b0cca075bb` | docs：本回执 |

## 终验读数补记（定稿代码）

- 包级全量：`scripts\go-test-iso.cmd <wt> "-count=1" "-timeout=25m" ./internal/memory` → **EXITCODE=0**（ok，无 FAIL 无 panic）
- repolint（不带 -update）：**"repolint: clean (6369 baselined findings, 82 exempted by desktop baseline, 1 exempted by procenum baseline)"，REPOLINT_EXIT=0**
- go vet（internal/memory + cmd/memoryindexreclaim）：**0 诊断**（Go 件无 tsc 流程，类型诊断报数以 go vet 基线外行数为准 = 0）
- 分族读数：TestScan ok 1.095s / TestFlush ok 1.340s / TestSaveQuarantines ok 0.738s / TestReclaim ok 2.006s（均 -count=1 隔离 GOCACHE）

## 遗留项

1. **tl2405 消费契约**：写入侧上限取 `ManagedIndexLineMaxBytes`；fresh 行 desc 截断逻辑在 tl2405 内实现（现 renderIndexLine 的 `oneLine(m.Description)` 仍无截断——托管行替换路径不受本件阈值影响，属 tl2405 范围）。
2. **真实 4.2GB 备份不在盘上**：若后续找回原件，可直接 `memoryindexreclaim -file <原件>` 只读报表（流式，安全）。
3. **flush 热路径的重复 Warn**：含畸形行的库在清理前每次写入都会打一条聚合 Warn——这是响亮日志的预期行为，清理后消失。
4. **rebuild 的 frontmatter title 覆盖**：重建行以条目文件 frontmatter 的 name/title 为准（`rebuildIndexLine`），若畸形行与本体元数据冲突以本体为准——符合「条目本体是权威源」。

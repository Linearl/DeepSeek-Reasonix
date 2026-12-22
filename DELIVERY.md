# tl2405 交付回执 — 记忆系统大小治理：索引行/条目长度上限+写入大小闸

- **分支**：`fix-tl2405-memory-size-governance`（基于 main-v2-stable @ 0b4dd7a59e，含 tl2406 滚合件）
- **工作树**：`github-repo/worktrees/wt-tl2405/`
- **状态**：开发完成，验收 5 条全部落地（读数见下），未 merge（按纪律交分支）
- 约定沿用 tl2406：本文件为分支随附回执，滚合后由下一件覆盖。

## 交付面

| 文件 | 内容 |
|---|---|
| `internal/memory/index_limits.go` | **新增 4 个写入侧阈值常量**（与 tl2406 既有常量同文件单源）+ `enforceMemorySizeCaps`（Save 入口字段截断+响亮日志）+ `CheckIndexLineBudget`（单行总长结构性拒绝） |
| `internal/memory/store_v2.go` | `SaveWithOptions` 接入 caps（截断→单行预算拒绝→既有校验，全部在落盘前，净 +6 行） |
| `internal/memory/store.go` | `displayTitle` 收口 `IndexTitleMaxRunes`（单一咽喉点，持久索引/prompt 索引/召回/pinned 四面同享）；`renderIndexLine` desc 截断（遗留超长条目每次重写自愈） |
| `internal/memory/index_flush_tl2406.go` | flush 写回侧**文件级大小闸**：产物将超 `IndexFileMaxBytes` 时只拒巨行（≥`ManagedIndexLineMaxBytes`）追加，正常条目永远放行；流式写入器加字节记账（不新增任何读文件代码，静态流式门零风险） |
| `internal/memory/size_governance_tl2405_test.go` | 6 个新用例（破坏即红/字段截断/结构性拒绝/闸降级/闸不阻断/截断回路） |

## 常量归属（DP-0049 单源声明）

**消费 tl2406 导出**：`ManagedIndexLineMaxBytes = 4096`（写入侧单行预算+闸的巨行判据，与读侧隔离共用同一值）；`classifyIndexLine`/`ReclaimedDirName` 本件未新增消费面。

**本件新增常量（全部定义在 `internal/memory/index_limits.go`，grep 全仓仅此一处）**：

| 常量 | 值 | 依据 |
|---|---|---|
| `IndexTitleMaxRunes` | 80 | 任务书量级「title ≤80 字符」；提取链既有上限附近，合法标题零触碰 |
| `IndexDescriptionMaxRunes` | 200 | 任务书量级；注入层既有 150（`InjectionDescriptionRunes`），持久索引略放宽（人读+扫描器读，不进前缀） |
| `FactBodyMaxRunes` | 20000 | tl2406 第二轮取证上限：513 次真实写入 >20k = 0 条，合法写入永不截断 |
| `IndexFileMaxBytes` | 2MB | 任务书「如 2MB」；≈500 条满预算行/≈6600 条健康行，健康库（tl2404 时实测 ~34KB）远离它，触发即病理 |

单源 grep 读数：`ManagedIndexLineMaxBytes/IndexTitleMaxRunes/IndexDescriptionMaxRunes/FactBodyMaxRunes/IndexFileMaxBytes` 五个定义行全部仅存在于 `internal/memory/index_limits.go`（24/40/47/54/62 行），全仓无第二定义、无包外引用。

## 验收 5 条读数

| # | 验收 | 结果 | 证据 |
|---|---|---|---|
| 1 | 破坏即红 | ✅ | `TestSaveTruncatesOversizedDescriptionIndexLine`：1.8M 字符「锟」（≈5.4MB，tl2404 同款字节形态）desc 走 `Save`。**修复前红**（断点1=bc306a1d93）：`MEMORY.md max index line is 5400047 bytes, over the 4096-byte budget`；同批 `TestSaveTruncatesOversizedTitleAndBody`（title 500 字符原样）、`TestIndexSizeGateSkipsGiantAppendKeepsNormal`（巨行追加无闸）、`TestNormalEntriesSurviveTruncationRoundTrip` 全数 FAIL。**修复后全绿**：行 ≤4096、desc ≤201 字符（含省略号）、`Read`/`List` 可检索、Warn 日志（含 `truncated` 字样）被断言捕获 |
| 2 | 正常条目零影响 | ✅ | 既有记忆测试族全绿（包级全量 ok，读数见下）；截断后条目 `Read`/`List()`/`renderIndexLine` 三路可检索（`TestNormalEntriesSurviveTruncationRoundTrip`） |
| 3 | 常量单源 | ✅ | grep 读数见上节；tl2406/tl2405 两件滚合后同组阈值仅 `index_limits.go` 一处定义 |
| 4 | 闸不阻断 | ✅ | `TestIndexSizeGateSkipsGiantAppendKeepsNormal`：2.1MB 手写 prose fixture（>2MB 阈值）上 flush 巨行 5MB 追加被拒、normal 行保留、产物 <预算+64KB、`size gate` Warn 存在；端到端 `TestSaveSucceedsOnOverBudgetIndexFile`：超阈值 fixture 上正常 `Save` 成功且索引行落盘 |
| 5 | 回归门 | ✅ | `go vet ./internal/memory` 0 诊断；`go run ./tools/repolint`（不带 -update）exit 0 = `repolint: clean (6369 baselined findings, 82 exempted by desktop baseline, 1 exempted by procenum baseline)`；包级全量 ok（终验行见下）；类型诊断数：纯 Go 件、前端零改动，tsc 不适用=0 |

**测试命令与读数**（GOCACHE=`%TEMP%\gocache-iso-tl2405`）：

```
go test -count=1 -run='TestSaveTruncates|TestCheckIndexLineBudget|TestIndexSizeGate|TestSaveSucceedsOnOverBudget|TestNormalEntriesSurvive' ./internal/memory   → 修复前 FAIL×4（红取证）；修复后 ok 1.656s
go test -count=1 -timeout=30m ./internal/memory                                                                                                               → ok 529.281s（重构前树首跑）；最终树终验 ok 700.353s
go vet ./internal/memory                                                                                                                                      → 0 诊断
go run ./tools/repolint（不带 -update）                                                                                                                        → exit 0 clean
go build ./...                                                                                                                                                → exit 0
```

## 任务书偏差（以代码实况为准）

1. **单行总长拒绝阈值取 4096 而非任务书例值 1KB**：交付契约（tl2406 已滚合）规定写入侧上限直接消费 `ManagedIndexLineMaxBytes`，禁第二真相源（DP-0049）；且读侧（tl2406）以同值判巨行，写入侧若用 1KB 会造出「写侧合规、读侧隔离」的双口径。
2. **「oneLine/displayTitle 写入路径加 truncate」的落点修正**：实况 `oneLine` 是 frontmatter/召回/注入/pinned 多用途共享件（keywords/triggers 也走它），在其内部加 200 字符帽会改变召回语义（违反 non-goal「不改记忆召回/注入业务语义」）。改为：字段级截断在 `Save` 入口（`enforceMemorySizeCaps`，持久值自愈）+ 渲染位截断（`displayTitle`/`renderIndexLine`），对齐既有 `InjectionDescriptionRunes`/`PinnedIndexDescriptionRunes` 的「消费点自截」模式。
3. **truncate 优先、reject 兜底的实现形态**：reject 仅用于「截断后仍不可能合规」的结构形态（失控 name 等，`CheckIndexLineBudget`，落盘前 fail-fast）。经字段截断+slug 限长后正常路径在数学上到不了 4096，该分支为防御性死保险，以单测直接驱动（`TestCheckIndexLineBudgetRejectsStructuralOverflow`，6KB name 构造）。
4. **计数暴露=Warn 日志计数字段**：包内无 metrics 设施（usage_stats 是召回 JSON 台账、prometheus 只在 bot 域），对齐 tl2406 惯例——闸 Warn 携 `lines/bytes/file_bytes/budget`，截断 Warn 携 `fields`（`title:1234` 形态原字符数）与 `caps`。
5. **keywords/triggers 不设帽**（non-goal 召回语义，且不进 MEMORY.md 行）：已知边界=直接 API 调用者可写入超长 keywords 使 fact 文件/FTS 变大——一次性负载、非永生机制（tl2406 流式化后内存有界），登记遗留观察不扩面。

## repolint 棘轮抬线报备（no-drip）

`tools/repolint/baseline.json` 同笔抬线，全部为本件 +6 净行（`SaveWithOptions` 接入 caps）的算术增量，无新增语义债、无桌面依赖（desktop-dep 不涉及）：

- `internal/memory/store_v2.go`：function-size 14→20（134→140 行）、complexity 15→16（45→46）、file-size 240→246（1040→1046 行）
- repo limits：complexity 2806→2807、function-size 19820→19826
- **附带 shrink-only 收紧**：`internal/memory/store.go` 82→32、repo file-size 176272→176228——tl2406 从 store.go 移除旧 flushIndexIn（−81 行）后未重生成快照的历史虚高，本次 `-update` 自动回归（棘轮只紧不松，方向正确）
- 备选方案说明：可通过对 `SaveWithOptions` 做行为无关抽取把增量消到零，但在缺陷修复件里重构高规格写入主函数风险大于收益，按纪律 10c 走 `-update` 自动通道。

## Commit 清单

| sha | 内容 |
|---|---|
| `bc306a1d93` | test-tl2405: 破坏即红用例+阈值常量（先红取证，行为级 FAIL×4） |
| 见 git log | fix-tl2405: 写入侧截断+单行预算拒绝+flush 大小闸（实现全绿） |
| 见 git log | 棘轮·repolint baseline 同笔抬线（store_v2 +6 净行增量；store.go 82→32 shrink 回归；no-drip 报备） |
| 见 git log | docs-tl2405: 本回执 |

## 遗留项

- keywords/triggers 超长写入边界（偏差 5）：观察项，如需收口另立项（帽值建议对齐 desc 或单列，须过竞品/语义三问）。
- `renderQualifiedIndexLine`（prompt 索引，内存态派生面）desc 未设帽：displayTitle 收口后 title 已有界；desc 的持久值经本件 Save 截断后必 ≤201 字符，仅「从未重存的遗留文件」可能在一次 Index() 渲染中变大（一次性、有界、下次保存自愈），不在任务书三面内，未扩面。

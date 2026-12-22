# tl2418 交付回执 — 证据门凭证覆盖不全时合并本回合窗口重判＋恢复指引补「省略凭证」出口

- **分支**：`fix-tl2418-evidence-gate-window`
- **工作树**：`github-repo/worktrees/wt-tl2418/`
- **基线**：main-v2-stable @ `0b4dd7a59e`（开工时 tip；作业期间主线已前进至 `b68b5772e0`（滚合 tl2415），按纪律**未 merge / 未 rebase**，由用户指定会话滚合）
- **状态**：R1–R4 全部落地（R5 未做，见偏差），A1–A6 / B1–B7 验收见下，repolint 严格模式 exit 0

## 交付面

| 文件 | 变更 |
|---|---|
| `internal/agent/source_token.go` | R1 合并回退：凭证有效（本文件非 Absent、快照一致）但覆盖不全时，并入 `eligibleObservations`（同路径、同快照、上次成功写入后、批次边界前）后重经 `evidenceCoversTarget` 重判；通过则 `NoteSourceToken` 照常绑定。合并侧沿用 tl2250 `WholeFile` 剔除 `WindowOnly` 口径。R2 Recovery 补第二出口「省略 source_token」 |
| `internal/agent/operation_evidence.go` | 唯一调用点补传 `boundary`（`checkCitedSourceToken` 签名增参） |
| `internal/agent/operation_lifecycle.go` | R3 `allowedRecoveryFor`：`WriteEvidenceStale` 分支增 `omit_source_token` |
| `internal/tool/operation_diagnostic.go` | R3 新常量 `RecoveryOmitSourceToken = "omit_source_token"` |
| `internal/tool/recovery_steps.go` | R2 第 3 步改条件表述：仅当单次读覆盖全部被改行才引凭证，否则省略（保留 tl2328 gloss「receipt string」） |
| `internal/agent/execute_batch.go` | 同族文案同步（任务书交叉约束建议项）：连带跳过屏障第 2 步补「多区间未覆盖则省略 source_token」 |
| `internal/tool/builtin/{multiedit,editfile,writefile}.go` | R4 `source_token` 参数说明补「省略则按本回合全部已读窗口校验；引用须覆盖全部被改行」 |
| `internal/boot/testdata/golden/*.json` | R4 golden 重生成（tool_schemas / provider_request / prefix_shape；ToolSchemaTokens 10352→10437，前缀 hash 变＝下次启动一次性前缀缓存 miss） |
| 测试件 | 新增 `internal/agent/source_token_merge_tl2418_test.go`（A1/A2/A3/A6 端到端 + B1–B6 对偶 + 空快照实参形态）、`internal/tool/builtin/source_token_desc_tl2418_test.go`（A5 锁定）、`internal/agent/source_token_test.go` 增 A4/R3 对偶两条 |

## 段落与 Commit 清单

| sha | 段 | 内容 |
|---|---|---|
| `9340d6c6d8` | 第一段 R2+R3 | 恢复文案补「省略凭证」出口（source_token.go + recovery_steps.go）＋ allowed_recovery 增 `omit_source_token`（operation_diagnostic.go + operation_lifecycle.go）＋ A4/R3 对偶测试 |
| `e0f96f3ada` | 第二段 R1+R4 | 凭证部分覆盖时并入本回合窗口重判（source_token.go + operation_evidence.go）＋ 三工具说明同步＋ golden 快照＋ A1/A2/A3/A6/B1–B6 测试＋ A5 锁定测试 |
| `6fbc849a5d` | 文案同步 | execute_batch.go 连带跳过屏障第 2 步补「或省略凭证」（任务书交叉约束 tl1218/tl2328 建议项） |
| `ead199d0e9` | 测试补全 | 空快照实参形态（Snapshot=""）合并回退用例 |
| `d6a38795b6` | 收尾 | effect_compaction 断言纳入恒定 schema 偏移（见「任务书偏差」#8）+ write_file 真实工具端到端合并用例 |
| 本文件 | docs | DELIVERY.md |

## 验收（A1–A6）

| # | 验收 | 结果 | 证据（测试名 / 读数） |
|---|---|---|---|
| A1 | 正例：两次不相交区间读（同快照）后 `multi_edit` 引其中一张凭证通过；账本记录被引凭证 | ✅ | 端到端 `TestMultiEditAcrossDisjointRangesPassesCitingTheHeadToken`（真实 read_file×2 + multi_edit，双处落盘 + `op.SourceTokens` 含头部 token）；unit `TestMergeFallbackCompletesAPartialTokenCoveringOneRange`（含操作账本断言） |
| A2 | 通用路径回归：不传凭证仍通过 | ✅ | 端到端 `TestMultiEditAcrossDisjointRangesPassesWithoutToken` |
| A3 | 单区间回归：`edit_file` 引凭证照旧通过 | ✅ | 端到端 `TestEditFileSingleRangeCitingTokenStillPasses`（+ 既有 tl1762 `TestSourceTokenPaysForLineRangeEditNextRound` 绿） |
| A4 | 报错出口：凭证有效但覆盖不全时 Recovery 含「省略 source_token」出口，`allowed_recovery` 含新动作 | ✅ | `TestPartialTokenRecoveryNamesTheOmitExit`（output 含 "omit source_token" + `AllowedRecovery` 含 `omit_source_token`）；对偶 `TestOmitSourceTokenOnlyOfferedForStaleEvidence` |
| A5 | 说明同步：三写工具 `source_token` 描述含新说明，golden 一致 | ✅ | `TestSourceTokenSchemasNameTheOmitExit`（三工具 schema 均含新句）；`TestGoldenBaseline` 重生成后复跑 ok（golden 仅 edit_file / write_file 在基线内；multi_edit 由 `experimental_multi_edit_injection` 门控不在 golden 列表，schema 断言覆盖） |
| A6 | 真机：复现 20261221 场景（跨区间修改引头部凭证）×1 一次通过 | ✅（进程内真实工具链） | `TestMultiEditAcrossDisjointRangesPassesCitingTheHeadToken`：30 行文件，range 读 1–6 与 24–27，`multi_edit` 改 l03/l26 引头部凭证，首轮通过双改落盘。未走付费 LLM 会话（无 live API 调用） |

## 破坏即红（B1–B7）

| # | 对偶场景 | 结果 | 测试 |
|---|---|---|---|
| B1 | 凭证指向另一个文件：仍 `source_token_unknown` | ✅ | `TestUnknownAndForeignTokensStillProveNothingWithOtherWindowsPresent`（foreign 部分）+ 既有 `TestSourceTokenForAnotherFileProvesNothing` |
| B2 | 其它窗口来自旧快照：仍拒 | ✅ | `TestMergeFallbackRejectsWindowsFromAnOldSnapshot` |
| B3 | 被引凭证快照与当前不一致：仍拒（fresh 窗口不救） | ✅ | `TestStaleCitedTokenIsNotRescuedByFreshOtherWindows` + 既有 `TestSourceTokenFromAnotherVersionIsRejectedOnce` |
| B4 | 合并窗口在批次边界之后（同批后置读）：不计入，仍拒 | ✅ | `TestMergeFallbackDoesNotCountAReadThatHasNotRunYet`（multi_edit 原子性：整笔被拦） |
| B5 | `write_file` 整文件覆盖：WindowOnly（命令回填/编辑读回）不得借合并获授权 | ✅ | `TestMergeFallbackDoesNotAuthorizeWholeFileFromWindowOnlyWindows` + 既有 `TestPartialSourceTokenCannotCoverAWholeFileReplace` |
| B6 | 伪造或未知凭证：仍拒 | ✅ | `TestUnknownAndForeignTokensStillProveNothingWithOtherWindowsPresent`（invented 部分）+ 既有 `TestInventedSourceTokenIsRejected` |
| B7 | 既有测试全绿：`internal/agent`、`internal/tool`、`internal/evidence`、`internal/boot` | 见「终验读数补记」（含主线预存红/环境敏感说明） | — |

**修复前红→后绿证据**（stash R1 实现仅留测试）：`TestMergeFallbackCompletesAPartialTokenCoveringOneRange`、`TestMergeFallbackWorksForWholeFileWhenRemainingLinesWereReallyRead`、`TestMultiEditAcrossDisjointRangesPassesCitingTheHeadToken` 三条在 R1 前均 FAIL，恢复 R1 后全 PASS（定向族 68 PASS / 0 FAIL）。

## 调用方实参形态（checkCitedSourceToken 唯一调用点 operation_evidence.go:125）

| 写工具 | 凭证参数 | 测试 |
|---|---|---|
| `edit_file`（单区间 / line_range） | 有 | `TestEditFileSingleRangeCitingTokenStillPasses`（+ 既有 `TestSourceTokenPaysForLineRangeEditNextRound`、`linerange_edit_test.go`） |
| `multi_edit`（多区间） | 有 | `TestMultiEditAcrossDisjointRangesPassesCitingTheHeadToken` / `…WithoutToken` / `TestMergeFallback…` 各 unit |
| `write_file`（覆盖已有文件，WholeFile） | 有 | `TestMergeFallbackWorksForWholeFileWhenRemainingLinesWereReallyRead` / `TestMergeFallbackDoesNotAuthorizeWholeFileFromWindowOnlyWindows` / 既有 `TestSourceTokenProvesTheVersionBeingReplaced` |
| `notebook_edit` | **无该参数**（`notebookedit.go` schema 无 `source_token`，全仓仅 editfile/multiedit/writefile 三处 schema 接受） | 不适用 |
| 实参边界形态 | Snapshot 非空 / 空（`TestMergeFallbackHandlesEmptySnapshotForm`）；WholeFile 真/假；token 空（走通用路径）/非空（凭证路径） | 已覆盖 |

## 测试命令与读数

```
export GOCACHE=%TEMP%\gocache-iso-tl2418（隔离）
go test ./internal/agent -count=1 -timeout 240s -run 'TestMergeFallback|TestMultiEditAcrossDisjointRanges|TestEditFileSingleRangeCitingToken|TestStaleCitedToken|TestUnknownAndForeignTokens|TestPartialTokenRecovery|TestOmitSourceToken|TestSourceToken|TestEvidence|TestStateGate|TestWriteEvidence|TestOperationRejection|TestOperationStops|TestMutationBarrier|TestReread'
  → ok  reasonix/internal/agent  1.007s  （68 PASS / 0 FAIL）
go test ./internal/tool/builtin -count=1 -run 'TestSourceTokenSchemasNameTheOmitExit|TestEditFile|TestMultiEdit|TestWriteFile'
  → ok  reasonix/internal/tool/builtin  2.139s  （79 PASS / 0 FAIL）
REASONIX_UPDATE_GOLDEN=1 go test ./internal/boot -run TestGoldenBaseline -count=1 → ok 9.470s（重生成）
go test ./internal/boot -run TestGoldenBaseline -count=1 → ok（复验一致）
go run ./tools/repolint（不带 -update） → exit 0 "repolint: clean (6369 baselined findings, 82 exempted by desktop baseline, 1 exempted by procenum baseline)"
B7 包级串行读数 → 见下方「终验读数补记」
```

## 任务书偏差（以代码实况为准）

1. **R3 case 拆分**：任务书 `operation_lifecycle.go:158` 的 case 同时覆盖 `WriteEvidenceStale / WriteEvidenceMissing / ReadSourceChanged` 三 code。`omit_source_token` 只在「凭证有效但覆盖不全」（`WriteEvidenceStale`）时是真实出口——`WRITE_EVIDENCE_MISSING` / `READ_SOURCE_CHANGED` 无凭证可省，按纪律「错误文案给的下一步必须已存在」拆 case，仅 `WriteEvidenceStale` 增该动作；对偶 `TestOmitSourceTokenOnlyOfferedForStaleEvidence` 锁定。
2. **`notebook_edit` 无 `source_token` 参数**：grep 全仓 schema 仅 `edit_file` / `multi_edit` / `write_file` 接受（`citedSourceToken` 泛解析但工具不接受该参数）；任务书「若有」按无处理。
3. **R5 未做**：任务书所述可选（`available_receipts` 点名 `use_receipt:r_xxx`）。R1 已根治覆盖不全（多区间一次通过），R2/R3 出口已具；`use_receipt:` 形态只在 verification 家族使用（`completestep_receipts.go`），给写操作新增第二套 receipt 语义属机制扩展且非本件目标，故跳过。
4. **A6 真机**：以进程内真实工具链（真实 `read_file` + `multi_edit` + 磁盘文件 + 生产证据门）复现 20261221 场景并一次通过；未调 live LLM（无付费调用）。
5. **`execute_batch.go:43-47` 第 2 步**：任务书说「建议同步」——已同步补「or omit source_token」（commit `6fbc849a5d`）。
6. **`operation_lifecycle.go` 既有 4 行注释 / `source_token.go` 新增注释**：repolint essay 3 行上限压行（不改语义），随第二段提交前压行完成。
7. **golden**：`tool_schemas.json` 仅 `edit_file` / `write_file` 两处 source_token 描述（`multi_edit` 由 `experimental_multi_edit_injection` 门控不在基线）；`prefix_shape.json` 的 ToolsHash/PrefixHash 随 schema 变更，**ToolSchemaTokens 10352→10437（+85）＝下次启动一次性前缀缓存 miss 代价**，属可接受文案成本，报备。
8. **`internal/boot/effect_compaction_test.go` 断言适配（主线测试文件，报备）**：R4 的三工具 schema 描述让每个 provider 请求恒定 +85 dense tokens（mock 3 字符=1 token），把该测试「溢出后下一次 summary 必须缩小」的边缘判定对 (37843→38050，涨 207) 推过线——二分定位：基线树 `0b4dd7a59e` / 主线 tip `b68b5772e0` 均 PASS，仅本分支 FAIL；还原 golden 不复现、还原 builtin schema 即 PASS → schema 描述恒定平移是直接原因。压缩机制本身健康（序列显示 38050 溢出后下一步 29463 正常收缩），属断言对 schema 恒定偏移的耦合脆弱。修法：断言改为「溢出边界后第一个入窗 summary 必须显著小于溢出值（256 slack）」，保留 #9818 钉（真回归＝成功尺寸贴近溢出值仍红；原断言反而放过平台型回归）；基线树（`b68b5772e0` 套新断言）验证兼容，×3 稳定绿（1.6-2.1s）。

## 终验读数补记（定稿代码，串行独占）

- **B7 四包终验**（GOCACHE=$TEMP/gocache-iso-tl2418，-count=1，-timeout 600-900s）：
  - `internal/evidence` → **ok 1.678s**（EXIT_EVIDENCE=0）
  - `internal/tool/...` → tool **ok 2.559s**、sessiontool **ok 1.636s**、builtin 唯一 FAIL=`TestBashHereDocIssue5624CommandsReturnPromptly` 负载计时（**隔离单跑 PASS** ok 3.071s——环境敏感实锤，非本件）
  - `internal/boot` → **ok 434.130s**（EXIT_BOOT2=0，含修后 effect_compaction；对比修前 643s FAIL）
  - `internal/agent` → **唯一 FAIL=`TestPendingStateManifestCoversRepository`（tl2406 预存红，见预存红 #1）**，其余全绿（815.230s，无超时 panic；负载敏感的 `TestMissingReasoningWarnStateConcurrentSameIncidentWarnsOnce` 本轮通过）
- 定向族（agent 最终版）：**70 PASS / 0 FAIL**（ok 0.989s）；builtin 定向：79 PASS / 0 FAIL（ok 2.139s）
- `TestEffectSummaryOverflowShrinksNextSummaryThroughRealBuild` ×3 绿（1.648s / 1.705s / 1.656s，修后）+ 基线树（`b68b5772e0` 套新断言）兼容 PASS
- repolint（不带 -update）：**exit 0** `repolint: clean (6369 baselined findings, 82 exempted by desktop baseline, 1 exempted by procenum baseline)`（三轮复验）
- go vet（internal/agent + internal/tool + internal/tool/builtin）：**0 诊断**

## 预存红 / 环境说明（非本件引入）

1. **`internal/agent` 主线预存红 `TestPendingStateManifestCoversRepository`**：基线 `0b4dd7a59e`（tl2406 滚合）新增 `internal/memory/index_flush_tl2406.go` 的 `indexStreamWriter.pending` 字段未登记 `internal/agent/pending_state_manifest_tl1652.go`，门禁报 `+ internal\memory\index_flush_tl2406.go indexStreamWriter.pending`。本件未触碰 memory/manifest（主线 `8efba1515d` 同样未登记）。建议另立小件补登记（disposition=dispExplicitDrop 或 dispShutdownFlush 由 tl2406 owner 定）。
2. **`internal/tool/builtin` 环境敏感计时**：`TestBashHereDocIssue5624CommandsReturnPromptly` 在机器负载下两子用例 2.11s / 2.41s 超 2s 阈值（bash heredoc，与本件零关联；输出与功能断言全过，仅计时）；**隔离单跑 PASS**（ok 3.071s，无 FAIL）——负载敏感环境问题实锤。
3. **`internal/agent` 既有并发/文件锁测试在负载下易超时**（`TestMissingReasoningWarnStateConcurrentSameIncidentWarnsOnce` 等），与证据门零交集。

## 遗留项

1. 主线 `TestPendingStateManifestCoversRepository` 预存红建议另立件修（tl2406 归属）。
2. 滚合后跑主线组合态复验：**滚合冲突预判已做**——主线 `0b4dd7a59e..b68b5772e0`（tl2405/tl2414/tl2370/tl2416/tl2405docs/tl2415 六滚合，39 文件）与本件 16 文件交付面**零交集**（`git diff --name-only` grep 无命中），无冲突风险；golden 若滚合点另有 schema 变动需合并点重生成。
3. R5（`use_receipt` 点名）未做，如需另立件。

# tl2359 交付 · B1+B2 完整验收

**任务**：【空闲额度储备 B】为桌面 WireEvent 增补 Go 发送与前端消费字段核对（P3，排包168）
**阶段**：完整 B1+B2（本次正式开发，非短窗口）
**分支**：`test-tl2359`　**基点**：`dbc812491659ae7fa070fe430197139065b4f737`（main-v2-stable tip，2026-12-22）
**当前 SHA**：见文末提交记录　**工作树**：`github-repo/worktrees/wt-tl2359`（提交后干净）
**未合入**：仅交开发分支，未 merge / 未推送 / 未出包（等待指定合入方）

## 改动面（共 5 处，全为新增测试与检查，零产品代码改动）

| 文件 | 内容 |
|---|---|
| `desktop/internal/desktop/tabcore/wire_contract_2359_test.go` | B1 Go 半边：真实 `ToWireTabWithSubmission` 三形态产出 × 样例子集比较 × 缺席约束 × 突变对照 + `TestWireContract2359Regen` 样例再生入口（env 门，默认只读） |
| `desktop/internal/desktop/tabcore/testdata/wire-user-input-2359.json` | B1 共同样例（Go 实发 × 前端消费单一事实源；emittedAt 归一 1750000000000） |
| `desktop/frontend/src/__tests__/tl2359-wire-contract.test.ts` | B1 前端半边：读同一样例直接送 reducer + `keyof WireEvent` 编译期约束 + 历史页场景 + 突变对照 |
| `desktop/frontend/scripts/check-wire-contract.mjs` | B2 子检查：TS 编译器 AST（WireEvent + RecoveryEventFields）× Go 三层显式标签集合差 + `--selftest` 12 项突变对照 |
| `desktop/frontend/scripts/check-all-parallel.mjs` | B2 接线：`check:wire-contract` 进并行检查链（原桥脚本未动、保持单独可用） |

## B1 证据：Go 实发 × 前端真实消费同源

**三形态**（固定 tab-2359 / epoch-2359 / 代次 7，事件 `event.Event{Kind: UserInput, Text: "question-2359", ItemID: "inbox-2359", MessageID: "m-2359"}`）：
- **plain**：空 submission → `WireEventTab` 本体，无 `submissionId`，`messageId="m-2359"`
- **correlated**：`submit-2359` → 包 `CorrelatedWireEventTab` 外层，`submissionId="submit-2359"`
- **legacy**：MessageID 空 → 无 `messageId` 键（omitempty 字节兼容面）；三形态均无 `msgId`

**测试读数**：
- `TestWireContract2359`（含 `mutation-msgId-rename-is-rejected` / `mutation-unknown-key-injection-passes` 子测试）：PASS（`go -C desktop test -v -run WireContract2359 ./internal/desktop/tabcore` 实际运行确认）
- `tl2359-wire-contract.test.ts`：**51 passed, 0 failed**（S1 键值缺席 / S2 三形态真实进 reducer 含前后状态检查 / S3 已加载历史页入列方向 / S4 先事件后历史 / S5 异 ID 同文 2 行对照 / S6 无 ID 兼容 / S7 突变对照 / OBS 输入顺序观察）

**旧失败摘要（破坏即红实证）**：
1. 样例回放 tl2356 修复前形态（messageId→msgId 改名）→ 红 `样例 plain case 缺 messageId——带 id 形态必须显式固定该键`
2. 并存形态（保留 messageId 额外拼 msgId）→ 红 `case plain: 样例键 "msgId" 在实际 wire 输出中不存在`
3. 前端 S7：改名副本被校验器点名 `messageId 缺失` + `未知键 msgId`；并存 msgId 被点名；注入无关新键（`futureOptionalField`）校验通过与 reducer 消费不受影响（正向对照绿）
4. 两层防线：样例完整性自检（缺依赖键红）+ 子集比较（样例键在实际输出不存在红）；实际输出新增无关键不参与比较（允许演进）

## B2 证据：顶层字段来源检查（含继承与嵌入）

**主检查**：`node scripts/check-wire-contract.mjs` → PASS：TS 传输键 60（WireEvent 57 + RecoveryEventFields 继承 3）/ Go 可发键 62（eventwire.Event 51 + WireEventTab 10 + CorrelatedWireEventTab 1）；`TS−Go=∅`；`messageId` 双侧在场；Go 独有键恰为 `runtimeState, sessionCurrent`（信息性放行）——与任务书预估完全一致。继承存在性、`types.ts:555` 同行双字段（制表符形态）由 AST 解析覆盖并带哨兵断言。

**selftest 12 项突变对照**（`--selftest`，同一检查函数、内存副本、不写盘）：当前源通过 / TS 改名退回 msgId 红（点名 msgId）/ 删 extends RecoveryEventFields 红 / 丢外层嵌入红（submissionId 失源）/ 两侧删 messageId 红（双侧断言路径）/ 仅 Go messageId 键漂移红（集合差路径）/ Go 新增可选字段通过 / Go 无标签字段红 / 未知嵌入红 / types.ts 解析为空红 / **git 回放 `26f844998a^` types.ts（msgId 旧键形态）红**。日常检查不依赖 Git（回放项不可达时其余 11 项即独立确定性对照）。

**真实旧形态红摘要**（回放单独执行）：`前端独有键（TS 声明但 Go 发不出）1 个：msgId` + `WireEvent 缺 messageId 声明`，exit 1。

**接线**：`check-all-parallel.mjs` 17 项全过（`check:wire-contract` 1.2s；bridge-json-tags / bridge-signatures / fork-integrity 900/900 / architecture 全绿——tl72/tl1842 桥检查原样保留未动）。

## 验证读数汇总

| 检查 | 命令 | 结果 |
|---|---|---|
| eventwire 包级 | `go test -count=1 ./internal/eventwire` | ok 1.784s（含 tl2256 `TestToWireUserInputCarriesMessageID` 通过） |
| tabcore 包级 | `go -C desktop test -count=1 -timeout 30m ./internal/desktop/tabcore` | ok（独立 GOCACHE） |
| 前端三文件 | `tsx-test.mjs` tl2359 + tl2256 + tl2256r2 | **51 + 42 + 19 = 112 passed, 0 failed** |
| typecheck | `pnpm test:typecheck` | tl2359 相关 **0** 诊断；29 条基线外为**预存**（tl2370 21 + tl2413 系列 8，主线 tip 预存，与本件无关，分列待主线处理） |
| 并行检查链 | `check-all-parallel.mjs` | 17/17 PASS（wire-contract 新增在内） |
| 绑定核对 | wails generate module（`~/go/bin/wails.exe`）+ 三脚本 | signatures OK 1004/1004、json-tags OK 97、fork-integrity 900/900、architecture clean |
| build | `pnpm build` | exit 0，耗时 145s；bundle budgets 全 PASS 且与基线持平（initial JS gzip 505.0/505.1 KiB、deferred 935.0/935.3 KiB 等）——本件改动（测试/检查脚本）不进 vite 产物，**bundle 零增量**；type 新增诊断 0 |

## 已覆盖部分免改造证据

- **tl2356 msgId/messageId 错配修复不重做**：`26f844998a` 经 `git merge-base --is-ancestor` 确认为基点祖先；现行 `types.ts` 已是 `messageId` 真键（4 消费点已对齐）；`wire_message_id_tl2256_test.go` 在 eventwire 包级测试中通过。本件只增核对，不动该修复。
- **tl72/tl1842 桥检查保留**：仓根 `scripts/` 零改动（`git diff HEAD --stat -- scripts/` 空），两桥脚本独立运行全绿。
- **eventwire/tl2355 既有测试沿用**：`wire_message_id_tl2256_test.go`、`wire_turn_user_message_tl2355_test.go` 原样在库原样通过，未重复改造。

## 另记观察（不并入本件修复，交协调线核对）

任务书记录（基准 `0534d13562`）：「先 history_replace 后 event 可见两条；反向先 event 后 history_rebase 只留 m-other 一条（未匹配到 ID 后仍可能按文本折叠）」。

**最新代码（基点 dbc8124916）实测**：
- 先 history_replace(m-other, 同文) 后 event(m-2359, 同文)：**2 行**（与任务书一致，已固化为 S5 断言）；
- 先 event(m-2359, 同文, 带 itemId) 后 history_rebase(m-other, 同文)：**2 行都保留**（h0-0:m-other + u0:m-2359）——与任务书基准描述**不同**。原因：tl2256r4 (B3) 给 `userLiveRowPageTwin`（surfaceAdmission.ts）加了 `!item.messageId` guard——带 id live 行一律不进文本孪生，异 id 同文=不同消息绝不按正文折叠；其注释自证旧「异 ID 同文退回文本比较」是 3/3 只剩 M1 的漏显 bug（guard 是防同文误删承重墙，破坏即红对偶钉在 tl2256r4 用例）。
- 无 id live 行（hostAnnounced 形态）+ 同文页行：文本折叠照旧（rebase 后折剩页行 1 行）——tl1712/tl1902 路径现状保持。

结论：任务书描述的「反向只留一条」在当前主线已被 tl2256r4 guard 取代（带 id 行为按身份各自保留，漏显 bug 已修）。reducer 未做任何改动；两个观察值（带 id 2 行 / 无 id 1 行）均在 `tl2359-wire-contract.test.ts` OBS 块以非断言输出记录，请协调线核对真实业务预期。

## Non-goals 遵守与回退

未改收发协议、GC、Wails 生成物、reducer 产品逻辑、消息 ID 生成、历史投影、运行时性能、现有基线；未引入新编译依赖（B2 子检查只消费 frontend 已安装的 typescript）；无前端环境时的检查流程未变（子检查 `--selftest` 突变对照独立于 Git 历史）。
回退：整支 revert 即回到基点（本件零产品代码改动）；或按块回退 B2 接线（check-all-parallel.mjs 一处）/ B1 测试与样例（三个新文件）。tl2356 原修复（26f844998a）不受影响。

## 预存失败与未测项

- typecheck 29 条基线外诊断为 tl2370/tl2413 系列预存（主线 tip 带病，本件未触及对应文件），按纪律分列，不在本件修。
- 桌面根包（`desktop` 包级 928s-2696s 档）未跑——本件未改任何产品代码，改动面全在 tabcore 测试 / 前端测试 / 检查脚本，包级跑 tabcore + eventwire 已覆盖改动直接触及的 Go 面。
- 时序类 ×3：本件无新时序逻辑（纯契约核对），未适用 ×3；对照类稳定性以 mutation 子测试固定。

## tl 状态与下一步

tl2359 = in_progress（完整 B1+B2 已交付，**不标 done**——滚合由指定合入方执行，合入后同笔写 done + 合入 SHA）。下一条命令：合入方 `git -C <主仓> merge test-tl2359` 前先过三证核验（ancestry / wt 干净 / rev-list 非零）。

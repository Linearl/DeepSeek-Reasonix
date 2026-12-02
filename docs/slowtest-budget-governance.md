# desktop 慢测性能预算治理设计（tl1944，先采集不阻断）

- 任务：tl1944（P2，测试基建）。分支 `feat-tl1944`（基点 750176f30b）。
- 定位：known-failures 里因慢放行的 desktop 条目此前只有治本前病态口径的单跑取样值，无治本后量化基线、无趋势跟踪、无预算门槛、无分片依据。本设计补齐这条链：**登记 → 基线 → 趋势告警（仅警告）→ 分片策略（设计）**。
- 本轮边界：**先不阻断**——超预算只打 `SLOWTEST_BUDGET_WARN`，恒 exit 0；转阻断需批次拍板（§6.4）。
- 交付物：`scripts/desktop-slowtest-baseline.json`（基线）+ `scripts/collect-desktop-slowtests.mjs`（采集脚本，discover/collect/check 三段，可复跑）+ 本文档。

## 1. 背景与机制

### 1.1 病态变慢与治本（tl1862，已完成）

desktop 全包 30m 门禁超时的根因是病态变慢非断言红（挂死排查报告 20261128）：每个走 boot 链的测试都可能触发同步 shell 全量探测（probeBash 逐候选起真实 bash.exe，单次 1.8-7s），而测试环境把探测缓存结构性击穿——每个测试 fresh REASONIX_HOME 清空持久 probe 缓存、进程级 inventory 30s TTL 过期即全量重探，3925 测试 × 1.87s ≈ 122 分钟，30m 门禁超时的 victim 无差别（挂住用例每轮不同、单跑全绿）。

治本（tl1862 M1）已落地：`desktop/main_test.go:142-168` TestMain 整包钉死 shell 解析（`PinResolveShellForTest` 短路 ResolveShell + `PinShellProbeForTest` 恒真探针兜底），并有验收测试 `TestTestMainShellPinIsActive` 钉「probeBash 子进程 == 0」。

### 1.2 由此产生的口径分叉

known-failures 现有登记值（56.97s 等）是 **治本前病态口径** 的单跑取样（测试自身触发探测风暴）。治本后同一条测试的耗时口径完全不同。两个口径不可直接对比，但各有用途：

| 口径 | 数值来源 | 用途 |
|------|---------|------|
| 治本前病态口径（实测 2026-11-28） | known-failures reason 字段登记值 | 历史；证明「因慢放行」当时的严重程度 |
| 治本后健康口径（实测，本轮 tl1944 采集） | `scripts/desktop-slowtest-baseline.json` P50/P95 | 趋势跟踪、预算门槛、分片装箱的唯一权威口径 |

### 1.3 测量口径（重要，趋势纵向可比的保证）

- 采集方式：`go test -json -run '^<Test>$' -count=<R> <pkg>` 定向单跑，取**测试级 Elapsed**（纯运行时长，不含编译/链接/TestMain setup）。`-count=R` 在同一测试二进制进程内把目标测试跑 R 遍（TestMain 每进程一次）：第 1 遍进程冷态、第 2-R 遍热态，秒级-分钟级慢测下热身系统差相对小；P50 取中间值天然抗单侧偏置，P95 保守取高。
- Elapsed 精度 10ms（go test -json 秒值两位小数），对秒级~分钟级慢测足够。
- 与全包跑内 Elapsed 横向可比性有限（全包跑缓存热态）；但 known-failures 旧登记值同为单跑取样，**纵向口径一致**。分片装箱（§7）按本口径外推全包耗时需乘拥挤系数（见 §7.2 推演标注）。
- 前提：TestMain shell pin 生效（治本在位）。pin 被移除则本基线口径失效——这也是「治本退役时必须重采基线」的联动条件（§8）。

## 2. 步骤 1：known-failures 因慢放行登记清单（现状盘点）

来源：`scripts/known-failures.json`（读于 2026-12-02）。共 8 条 entries，其中 **因慢放行 7 条**（测试级 6 + 包级 1）；另 1 条（`internal/control` TestRunShell_HeredocCancelReleasesTurn）是断言红非慢因，不属本登记范围。

| # | package | test | 现状耗时（登记值，治本前病态口径·实测 2026-11-28） | family | 退役条件 |
|---|---------|------|--------------------------------------------------|--------|---------|
| 1 | reasonix/desktop/cmd/windows-resource | TestStampExecutableSupportsWindowsReleaseArchitectures | 56.97s（round1.log 单跑取样） | windows-resource 出包族（多架构重编译） | 出包族提速或拆分后复核 |
| 2 | reasonix/desktop | TestLegacyClassicLayoutQuickClicksSerializeWorkspaceRebuild | 42.27s（round2.log） | rebuild 链族（多轮 workspace rebuild） | rebuild 链提速后复核 |
| 3 | reasonix/desktop | TestCompactReconcilesStaleWorkspaceBeforeCompaction | 41.05s（round2.log） | rebuild 链族（compact 前 reconcile） | 同上 |
| 4 | reasonix/desktop | TestWorkbenchLayoutQuickClicksSerializeWorkspaceRebuild | 38.33s（round2.log，报告 §二「最大 38.3s」即此条） | rebuild 链族 | 同上 |
| 5 | reasonix/desktop | TestEffortCommandUsesPinnedSessionOwnerBeforeStaleWorkspaceRoot | 33.40s（round2.log；该轮 FAIL 属病态挤压断言窗口，串行健康环境同族 count=3 全绿——tl1846 判例） | rebuild 链族（时敏 victim 候选） | 同上 |
| 6 | reasonix/desktop | TestEnsureBlankTabStartsProjectRuntimeWithCurrentWorkspaceContext | 28.73s（round3.log） | boot 链族 | boot 链提速后复核 |
| 7 | reasonix/desktop（包级，无 test 字段） | （包级聚合=30m 超时 victim 无差别） | 全包 30m 超时；病态口径推演 3925×1.87s≈122min | 包级（探测风暴） | **tl1862 M1 治本已落地，按其 reason 本条应退役**（需批次拍板；本任务不改 known-failures.json，仅登记建议） |

登记纪律核对（tl1819/tl1879/tl1909 既有防线）：每条带 source + registered；`--validate-locations` 静态可匹配校验在位；本任务**不增删改** known-failures.json（只盘点），无新登记需求——慢测放行走的是已有条目。

## 3. 步骤 2：Top-N 慢测识别与 P50/P95 基线

### 3.1 识别（discover）

全包跑一遍 `go test -json -count=1 ./...`（cwd=`desktop/`，独立 module），解析顶层测试（Test 名不含 `/`）的 pass/fail/skip 事件 Elapsed，降序取 Top-18。识别口径=单次全包跑（缓存热态、受当轮环境争用影响）；分位由下一步定向重采样提供。

### 3.2 采样（collect）

对清单每条：`go test -json -run '^<Test>$' -count=5 <pkg>`（5 个独立样本），P50/P95 线性插值；同时采对照测试 `TestTestMainShellPinIsActive`（治本验收守卫，纯内存断言，治本后应 <0.2s）估计环境争用——对照 P50 超过 2s 判 `contention_suspected`，整轮读数标注偏高。

### 3.3 首轮实测结果

<!-- DATA_SECTION_START（tl1944 首轮实测，落数后替换本注释区） -->

环境标注（实测）：对照测试 `TestTestMainShellPinIsActive` P50=0ms（<10ms Elapsed 精度下限，纯内存断言）→ `contention_suspected=false`，本轮读数环境正常；discover 全包 wall clock 795.9s 低于 tl1789 在案下限（928s）同向佐证。任务书预警的宿主并发构建争用在 collect 时段已缓解。所有读数均为实测（go test -json Elapsed）；标注「推演」的仅 §7.2 分片拥挤系数等外推项。采样总耗时 610.6s（18 条 × 5 次定向单跑 + 对照）。

#### Top-18 慢测 P50/P95（治本后健康口径，定向单跑 -count=5，实测 2026-12-02，全部 last=pass）

| # | package :: test | P50 (ms) | P95 (ms) | cv | budget_ms | known-failures 旧登记值（病态口径） |
|---|-----------------|----------|----------|-----|-----------|--------------------------------------|
| 1 | cmd/windows-resource :: TestStampExecutableSupportsWindowsReleaseArchitectures | 1880 | 1968 | 0.033 | 2952 | 56.97s |
| 2 | cmd/update-helper :: TestNativeEndpointIsolationAndHandoff | 1970 | 2132 | 0.057 | 3198 | —（范围外附带发现，见下） |
| 3 | TestWorkbenchLayoutQuickClicksSerializeWorkspaceRebuild | 3360 | 3674 | 0.070 | 5511 | 38.33s |
| 4 | TestClearSessionCancelsRunningRuntimeAndKeepsTopic | 7280 | 7338 | 0.011 | 11007 | — |
| 5 | TestHistoryPageOlderTurnsRefillFullHistory | 9580 | 10060 | 0.031 | 15090 | — |
| 6 | TestEffortCommandUsesPinnedSessionOwnerBeforeStaleWorkspaceRoot | 5370 | 5422 | 0.211 | 8133 | 33.40s |
| 7 | TestSteerForTabReconcilesStaleWorkspaceBeforeRejectingIdleGuidance | 2910 | 3206 | 0.056 | 4809 | — |
| 8 | TestLegacyClassicLayoutQuickClicksSerializeWorkspaceRebuild | 2730 | 3026 | 0.080 | 4539 | 42.27s |
| 9 | TestCompactReconcilesStaleWorkspaceBeforeCompaction | 2420 | 2684 | 0.069 | 4026 | 41.05s |
| 10 | TestEnsureTabControllerWorkspaceRebuildsStaleWorkspace | 2680 | 2762 | 0.031 | 4143 | — |
| 11 | TestDeleteSessionClearsRemovedRuntimeSessionPath | 2060 | 2096 | 0.052 | 3144 | — |
| 12 | TestEnsureTabControllerWorkspaceWarnsWhenPinnedSessionSwitchesWorkspace | 2540 | 2660 | 0.067 | 3990 | — |
| 13 | TestForkKeepsProjectWorkspaceContext | 6580 | 11268 | 0.319 | 16902 | — |
| 14 | TestRewindReinjectsProjectWorkspaceContext | 5650 | 6886 | 0.108 | 10329 | — |
| 15 | TestClearActiveSessionRuntimeSupersedesInFlightStartupBuild | 8300 | 11362 | 0.238 | 17043 | — |
| 16 | TestClearActiveSessionRuntimeReleasesResourcesWhenTabReplaced | 5780 | 6920 | 0.097 | 10380 | — |
| 17 | TestClearSessionRemovesRunningJobArtifacts | 5880 | 7700 | 0.136 | 11550 | — |
| 18 | cmd/update-helper :: TestRunVersionedUpdateRelaunchesLauncherNotOldDesktop | 880 | 1112 | 0.365 | 1668 | — |

读数质量：18 条 cv 中位数 ≈0.07，仅 5 条 cv>0.2（#6/#13/#15/#18——样本内单次离群放大 P95，属 boot/rebuild 链固有重 IO 波动 + 5 样本粒度粗；趋势复采时以 P50 为主判据、P95 为辅）。budget_ms = ceil(P95 × 1.5)，已显式落基线条目，可人工收紧（棘轮只减不增）。

#### 治本前后对照（known-failures 因慢放行的 5 条实测复核，全部 last=pass）

| test | 治本前登记值（病态口径，实测 2026-11-28） | 治本后 P50/P95（本轮实测） | 收敛倍数 |
|------|------------------------------------------|---------------------------|---------|
| TestLegacyClassicLayoutQuickClicksSerializeWorkspaceRebuild | 42.27s | 2730 / 3026 ms | ~14x |
| TestCompactReconcilesStaleWorkspaceBeforeCompaction | 41.05s | 2420 / 2684 ms | ~16x |
| TestWorkbenchLayoutQuickClicksSerializeWorkspaceRebuild | 38.33s | 3360 / 3674 ms | ~11x |
| TestEffortCommandUsesPinnedSessionOwnerBeforeStaleWorkspaceRoot | 33.40s | 5370 / 5422 ms | ~6x |
| TestStampExecutableSupportsWindowsReleaseArchitectures（windows-resource） | 56.97s | 1880 / 1968 ms（定向单跑） | ~29x（见口径注） |
| TestEnsureBlankTabStartsProjectRuntimeWithCurrentWorkspaceContext（boot 链） | 28.73s | 未进 Top-18（discover 全包内 <5380ms 截断线） | >5x |

口径注：TestStampExecutable 的定向单跑 1.9s vs discover 全包内 61.4s——该测试本身跑多架构 stamp 断言（1.9s 实测），全包跑时与其他包并行争用被放大 30 倍+；known-failures 登记值 56.97s 是病态期单跑取样（含探测风暴）。三口径并列说明：基线口径（定向单跑）测「测试自身工作」，discover 口径测「全包共站环境下的表现」，分片装箱（§7）需要后者量级——装箱输入按 discover 口径估算更保守。

#### discover 全包跑参考（实测 2026-12-02 21:23，基点 750176f30b）

- 全包 wall clock：**795.9s（≈13.3 分钟，实测）**——低于 tl1789 在案 dev 机区间下限（928s），佐证本轮时段环境已脱离争用窗口、tl1862 治本生效。
- 采样测试总数：244 条顶层测试（3925 为含子测试总数）；`go test` exit=1（1 条测试级 fail，见下方「附带发现」）；非 JSON 行 0。
- Top-18 排序（discover 单次全包口径，分位以 collect 定向重采样为准）：

| # | package :: test | discover 单跑 (ms) | known-failures 交叉 |
|---|-----------------|--------------------|---------------------|
| 1 | cmd/windows-resource :: TestStampExecutableSupportsWindowsReleaseArchitectures | 61410 | 登记值 56.97s（治本前病态口径） |
| 2 | cmd/update-helper :: TestNativeEndpointIsolationAndHandoff | 33740（**fail**） | 无（见附带发现） |
| 3 | TestWorkbenchLayoutQuickClicksSerializeWorkspaceRebuild | 10830 | 登记值 38.33s |
| 4 | TestClearSessionCancelsRunningRuntimeAndKeepsTopic | 10320 | 无 |
| 5 | TestHistoryPageOlderTurnsRefillFullHistory | 10240 | 无 |
| 6 | TestEffortCommandUsesPinnedSessionOwnerBeforeStaleWorkspaceRoot | 8890 | 登记值 33.40s |
| 7 | TestSteerForTabReconcilesStaleWorkspaceBeforeRejectingIdleGuidance | 6970 | 无 |
| 8 | TestLegacyClassicLayoutQuickClicksSerializeWorkspaceRebuild | 6850 | 登记值 42.27s |
| 9 | TestCompactReconcilesStaleWorkspaceBeforeCompaction | 6840 | 登记值 41.05s |
| 10 | TestEnsureTabControllerWorkspaceRebuildsStaleWorkspace | 6670 | 无 |
| 11 | TestDeleteSessionClearsRemovedRuntimeSessionPath | 6580 | 无 |
| 12 | TestEnsureTabControllerWorkspaceWarnsWhenPinnedSessionSwitchesWorkspace | 6540 | 无 |
| 13 | TestForkKeepsProjectWorkspaceContext | 6500 | 无 |
| 14 | TestRewindReinjectsProjectWorkspaceContext | 6330 | 无 |
| 15 | TestClearActiveSessionRuntimeSupersedesInFlightStartupBuild | 5690 | 无 |
| 16 | TestClearActiveSessionRuntimeReleasesResourcesWhenTabReplaced | 5600 | 无 |
| 17 | TestClearSessionRemovesRunningJobArtifacts | 5570 | 无 |
| 18 | cmd/update-helper :: TestRunVersionedUpdateRelaunchesLauncherNotOldDesktop | 5380 | 无 |

**治本效果实证（实测）**：known-failures 登记的 4 条 desktop rebuild 链慢测（治本前单跑取样 42.27s / 41.05s / 38.33s / 33.40s），本轮全包内单跑实测降至 6.3-10.8s——量级收敛 ~4-6x，tl1862 M1 治本（TestMain shell pin）生效直接可见。known-failures 第 6 条（boot 链 TestEnsureBlankTabStartsProjectRuntime，登记值 28.73s）未进本轮 Top-18（<5.38s 截断线），同样佐证。

**附带发现（范围外，仅登记观察）**：`cmd/update-helper :: TestNativeEndpointIsolationAndHandoff` 本轮全包跑 **fail（33.74s）**。known-failures.json 现有 8 条无此条目。按预存红登记制应走登记或修复流程（tl1944 不增删 known-failures.json，此处仅记录发现；collect 将对其重采样复核是否稳定红）。

<!-- DATA_SECTION_END -->

## 4. 基线文件形态（对齐 tsc-test-baseline）

`scripts/desktop-slowtest-baseline.json`：

```jsonc
{
  "_meta": {
    "note": "...",          // 登记制说明 + 先不阻断声明
    "generated": "YYYY-MM-DD",  // 每轮采集刷新（顶层=当前轮）
    "commit": "<sha10>",        // 同上
    "task": "tl1944",
    "action": "init",
    "scope": "reasonix/desktop + reasonix/desktop/cmd/windows-resource（desktop 域 Go 顶层测试）",
    "method": "...",            // §1.3 口径的机器可读版
    "runnerFaces": ["collect-desktop-slowtests.mjs (discover/collect/check)"],
    "count": 18,
    "control": { "test": "...", "p50_ms": ..., "contention_suspected": false },  // 环境争用观测
    "history": [ /* 旧轮次快照：generated/commit/task/action/count/note；顶层刷新时旧值追加于此（对齐 tsc-test-baseline 形态） */ ]
  },
  "entries": {
    "reasonix/desktop::TestXxx": {
      "runs": 5, "min_ms": ..., "max_ms": ...,
      "p50_ms": ..., "p95_ms": ..., "mean_ms": ..., "cv": ...,
      "budget_ms": ...,          // 趋势门槛（§6.1 推导，可人工收紧）
      "family": "...",           // known-failures reason 家族标注（§2 表）
      "last_action": "pass",
      "known_failure": true,     // 与 known-failures.json 交叉引用
      "registered": "YYYY-MM-DD",
      "source": "tl1944 / collect-desktop-slowtests.mjs 实测（-run 锚定 -count=5 定向单跑）",
      "prev_p50_ms": ..., "prev_p95_ms": ..., "prev_generated": "..."   // 仅复采轮出现
    }
  }
}
```

对齐点：顶层 `_meta.generated/commit` 为本轮、旧值进 `_meta.history`（tsc-test-baseline 同款）；条目 `registered/source` 必带（known-failures 登记纪律同款）；加载 fail-closed；条目只增不删（收缩退役人工核对后删行）。

## 5. 采集脚本与复跑

`scripts/collect-desktop-slowtests.mjs`（node，零依赖，风格对齐 check-known-failures.mjs；`--self-test` 覆盖分位插值/事件解析/Top-N 稳定排序/merge/checkBudgets 纯函数）。

下次批次复跑（三步，全部可独立执行）：

```bash
# 1) 识别 Top-N（全包跑一遍，估 10-40 分钟，后台跑）
node scripts/collect-desktop-slowtests.mjs discover --top 18 --out tmp/desktop-slowtests-list.json
# 2) 定向采样（18 条 × 5 次，估 20-90 分钟，后台跑）——直接刷新基线
node scripts/collect-desktop-slowtests.mjs collect --list tmp/desktop-slowtests-list.json \
  --runs 5 --baseline scripts/desktop-slowtest-baseline.json --task tlXXXX \
  --note "本轮环境标注（如：宿主并发构建 / 错峰）"
# 3) 趋势告警（只警告不阻断）
node scripts/collect-desktop-slowtests.mjs check --baseline scripts/desktop-slowtest-baseline.json
```

错峰要求：宿主并发构建时段读数偏高（首轮已实证，见 §3.3 环境标注）；趋势判断优先在空闲时段复测，`control.contention_suspected=true` 的轮次告警仅作线索不作结论。

## 6. 趋势告警机制（本轮先不阻断）

### 6.1 门槛定义

- 逐条预算 `budget_ms`：首轮 = `ceil(该条 P95 × 1.5)`（覆盖 go test Elapsed 固有抖动；CI 判例：internal/boot 四连跑 133s→180s 即 1.35x spread，runner variance alone）。预算显式落进条目、可人工收紧（棘轮向下）。
- 触发：本轮 P50 或 P95 > budget_ms → `SLOWTEST_BUDGET_WARN`。

### 6.2 判定语义（防假阳/假阴）

- **MISS 提示**：基线条目本轮缺席 → `SLOWTEST_BUDGET_MISS`（防「没跑=没超」假象，语义对齐 known-failures RECOVERED 的「实跑才能谈已愈」前提）。
- **争用豁免（人工）**：`control.contention_suspected=true` 轮次的 WARN 只作线索，脚本不自动豁免（保持判定确定性），由人结合 control 读数复核。
- **连续性要求**：单轮 WARN 不升级；连续 2 轮（不同时段）同条 WARN 才立「慢测回归」跟进项。

### 6.3 告警通道（现状→演进）

1. 现状（本轮）：stdout WARN 行（门禁/批处理日志可见）+ exit 0。
2. 演进位（未实施，候选）：批次心跳/周报汇总 check 输出；`pr-build-gate` desktop 腿尾部追加 check 步（仅注警不改退出码）。

### 6.4 转阻断准入（候拍板，本轮不执行）

条件齐备再拍：① 基线经一次错峰复测验证稳定（cv < 0.5）；② budget_ms 经批次确认；③ 告警通道有消费方（心跳/周报接住）。届时 check 模式加 `--strict`（WARN 计数>0 → exit 1），门禁接线处同步登记。

## 7. 分片执行策略（设计，未实施）

### 7.1 现状

desktop module 测试在单 shard 跑。在案量化（ci.yml desktop-go 腿注释，tl1789 基线/tl1807 批次）：desktop 全包 wall clock dev 机 928s-2696s、独占机 1212s、争用机 2696.480s（runner variance 单独就 1.35x 级）；CI 预算已显式声明 `go test -timeout=60m ./...`（tl1807：「budget must be a declared property of the run, not an accident of runner speed」）。known-failures 包级 30m 放行条目正是旧 30m 门禁超时的补丁遗产。CI 根 module 已有按域拆腿先例（ci.yml Windows smoke 列显式包清单、internal/control 独立腿防 I/O 争用），desktop 侧无对应拆分——本设计把粒度从包级预算细化到测试级预算，为后续分片提供装箱输入。

### 7.2 装箱设计（推演，待基线多轮校准后实施）

- 输入：基线 entries 的 P95（缺省 500ms 兜底）。
- 装箱：P95 降序贪心入 K 箱，目标箱间 `ΣP95` 均衡（最大箱 / 最小箱 < 1.3）。
- **族约束**：同族测试固定同箱（rebuild 链族共享热态，拆箱会互相冷启动放大；§2 family 列即装箱分组依据）。
- 实现路径候选：`go test -run '^(T1|T2|...)$'`（正则清单，直白但正则长）；或 `go test -list '.*'` 产物按箱索引（改动小）。GitHub Actions matrix K=3~4 起。
- 每箱 timeout：`ΣP95 × 3 + 5m`（×3 覆盖拥挤系数：单跑口径→全包共箱口径的热态放大 + runner variance 1.35x + 余量）。**此系数是推演**，等首轮分片实测标定后收紧。
- 退役联动：分片落地且稳定后，known-failures 包级条目（§2 #7）应退役——单 shard 30m 超时不再存在，放行补丁失去保护对象。

### 7.3 non-goals

不做测试粒度重排（go test 包内顺序不可控）；不引入第三方 test-sharding 工具（先用现有机制——`-run` 正则 + matrix，符合「先用现有机制不造新机制」）；不在本轮动 CI（分片实施是独立批次）。

## 8. 维护与退役联动

- **复跑**：§5 三步；基线顶层 generated/commit 自动刷新，历史进 `_meta.history`。
- **治本退役联动**：known-failures 包级条目退役（tl1862 reason 既定）与分片落地（§7.2）二选一先发生即可提请退役评审。
- **口径变更联动**：TestMain shell pin 被移除/改动 → 本基线口径失效，必须重采并换 history 世代。
- **清单收缩**：Top-N 中某条治本提速后，人工核对后从基线删行（条目只减不增），known-failures 对应条目同步评审退役。

## 9. 宪法对照

- **服务维度**：高效（测试反馈环与 CI 时长是开发效率直接构成）；透明（慢测耗时从 known-failures reason 散文变为量化基线+趋势，可审计）。
- **减法**：不新增常驻机制——基线是数据文件、脚本是按需工具、告警是注释性输出；分片实施后反而退役一条 known-failures 放行补丁。
- **new mechanism 准入对照（竞品三问）**：门禁基线制竞品先例=仓内 tsc-test-baseline / runtime-test-baseline / architecture-baseline / known-failures 四套在役（同族复用，不造新语义）；分片竞品先例=go test 官方 `-run`/-list + CI matrix（同族复用）；无自研生命周期，无新增开关，无侧存储。收益不可移植风险低（全部消费端是日志与人工）。
- **non-goals**：见 §3/§6.4/§7.3 各节标注；本轮不阻断、不动 CI、不改 known-failures.json、不测子测试粒度。

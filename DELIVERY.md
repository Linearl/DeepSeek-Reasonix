# tl2427 交付：CodeQL allocation-size-overflow 6 处治理（P2，alerts #830-835）

- 分支：`fix-tl2427-codeql-alloc`（基于 main-v2-stable tip `d4625c7fca`，含 PR134/PR135 滚合）
- 工作树：`github-repo/worktrees/wt-tl2427`
- 判例：tl2176（commit `87b41905a0`，historyChainMaxItems=500k 具名常量钳制）+ 记忆 `codeql-allocation-bounding`（上限必须提为具名常量，CodeQL 静态证明不认无常量上界的 clamp）
- 注：tip 上 DELIVERY.md 原为 tl2361/tl2420 两份回执的冲突标记残留（`<<<<<<< HEAD … >>>>>>> feat-tl2420-target-pack`，疑似历次误提交遗留），本件按惯例覆盖为本件回执；合并点若两件同改此文件需人工裁决。

## 一、行号漂移核对

开工时逐处核对，6 处全部与 alert 行号精确匹配，**无漂移**。

## 二、逐处修法表

| Alert | 位置（文件:行，改造前） | 分配形态 | 修法 | barrier 常量 | 值 |
|-------|------------------------|---------|------|-------------|-----|
| #835 | internal/agent/projection_graft_reanchor_tl2366.go:280 | slice cap hint（`len(lines)+1`） | 具名常量 + 显式钳制 hint | `summaryReanchorMaxLines` | 1_000_000 |
| #834 | internal/agent/projection.go:1057 | slice cap hint（`len(body)+len(grafted)`） | 提取 helper `concatGraftedBody`，hint 钳制 | `graftMigratedMaxMessages` | 500_000 |
| #833 | internal/plugin/transport_stdio.go:499 | slice cap hint（`len(env)+1`） | 具名常量 + 显式钳制 hint | `envMergeMaxEntries` | 100_000 |
| #832 | internal/plugin/known_overrides.go:131 | map size hint（`len(existing)+1`） | 具名常量 + 显式钳制 hint | `defaultEnvMaxEntries` | 100_000 |
| #830/#831 | internal/boot/boot.go:3933 | map size hint（`len(out)+len(extra)`，双 alert 同行） | 具名常量 + 显式钳制 hint | `uniquePathsMaxEntries` | 100_000 |

**形态论证**：6 处全部是**容量提示**（slice cap / map size hint），不是 length 分配——hint 钳制后 append/map 自动增长兜底，**所有输入（含超界敌意输入）输出逐字节不变，零行为变化**。常量值选择：可达输入上界（wrapper 数十行 / 投影 ≤ 40 万条渲染历史上界 / OS 环境变量上限 / root 列表数十条）远低于 cap；同时具名常量让 CodeQL 静态证明分配有界（同 tl2176 已 closed 先例）。

## 三、破坏即红读数

三个新测试文件，均含超 barrier 输入必走钳制的对偶断言：

| 测试 | 包 | 断言方式 | 结果 |
|------|-----|---------|------|
| TestTl2427SetEnvValueClampsOversizeAllocation | plugin | 100_005 条 env → len 完整 + `cap(got)>len(got)`（钳制使初始 cap=100_000 < 需求，append 必增长；拆钳制则 cap==len 零增长） | PASS |
| TestTl2427MergeDefaultEnvOversizePreservesEntries | plugin | 100_003 条 map → 全量保留+新 key（map hint 不可观测，行为级；形态门禁归 CodeQL） | PASS |
| TestTl2427ConcatGraftedBodyClampsOversizeAllocation | agent | body 500_005+grafted 6 → len 完整、顺序正确 + `cap>len` 真红断言 | PASS |
| TestTl2427ReanchorOversizeWrapperPreservesContent | agent | 100 万行 wrapper → covered 平移正确、全部行保留（cap hint 不可观测，行为级） | PASS |
| TestTl2427AppendUniquePathsOversizePreservesDedup | boot | 60000 同键 base + 40006 同键 extra → 去重语义完整（行为级；重复键命中 canonical 缓存，测试 0.07s） | PASS |

**拆钳制实证红**（破坏即红有效性验证，setEnvValue 实测）：
```
--- FAIL: TestTl2427SetEnvValueClampsOversizeAllocation (0.01s)
    alloc_barrier_tl2427_test.go:46: 拆钳制即红: 初始分配未被钳制（cap=100006 len=100006 — append 零增长说明 len(env)+1 直通了 make）
```
还原后复绿。concatGraftedBody 同机制断言（cap>len），同证。

## 四、门禁读数

| 门禁 | 结果 |
|------|------|
| go build 三受影响包 | 0 错误 |
| go vet 三受影响包 | 0 诊断 |
| gofmt（本件 8 文件） | 全干净 |
| repolint 严格模式（不带 -update） | `repolint: clean (6378 baselined findings, 82 exempted by desktop baseline, 1 exempted by procenum baseline)`，exit 0 |
| 三包定向测试（独立 GOCACHE `%TEMP%\gocache-iso-tl2427`，-count=1） | `ok reasonix/internal/agent 693.8s` / `ok reasonix/internal/plugin 53.3s` / `ok reasonix/internal/boot 431.6s`，EXIT=0；注释压缩后当前版本 5 项 tl2427 测试复跑全 PASS |

### repolint 基线重刷说明（纪律 10c）

- 我新增的 9/6 行注释块已先压缩至 ≤3 行（新代码自身合规）；剩余为**功能代码净增行数**推高的 budget 类：projection.go essay 125→137 / file-size 1022→1039、boot.go file-size 3818→3829、repo 总量 essay +12 / file-size +28 / complexity **-2**（helper 提取后反降）。
- 走 `-update` 自动通道（纪律 10c③：essay/复杂度类自动通道；判例 tl2296w4「滚合随件 repolint 基线重刷」），baseline.json 随件提交，diff 仅上述条目无意外。

## 五、随件改动（commit message 同步注明）

1. **boot.go gofmt 补课**：3149 行结构体字面量对齐为 tip 既有偏差（stash 验证非本件引入）；本件改了该文件，按 tl2296「style 补课」先例顺带修正。
2. **projection.go helper 提取**：#834 的 migrated 构造（system 前缀扫描 + 三段 append）提为 `concatGraftedBody`，行为等价、cap 可观测。
3. **DELIVERY.md 覆盖**：见文首注。

## 六、CodeQL 复扫

云端复扫在推送后自动触发；本件静态论证=6 处分配尺寸均变为「具名常量钳制后的有界表达式」，与 tl2176 已 closed 的同规则形态一致，待 CI Release 扫描确认告警转 closed。

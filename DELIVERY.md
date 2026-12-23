# tl2427r2 交付回执：CodeQL allocation-size-overflow #836-841 形态升级——tl2427 钳制式被否决，升级 tl2207 单一 len 认证形态

> 注：DELIVERY.md 在 main-v2-stable 上为各件覆盖复用的回执文件，本件按惯例整文件覆盖为本件回执（tip 原文含 tl2430/tl2443 回执冲突残留标记 `<<<<<<< HEAD`/`>>>>>>> fix-tl2430-refcard-oscillation`，本覆盖一并清除）。

分支：`fix-tl2427r2-single-len`（自 main-v2-stable tip `8898978e75` 建工作树 `wt-tl2427r2`）· 20261223

## 1. 为什么返工：定谳证据链

tl2427 的「len 求和 + 具名常量钳制」形态被**新版 CodeQL 否决**：alert #836-841（6 个 alert，5 处代码位，`boot.go appendUniquePaths` 双 alert 同行——与 tl2427 时 #830/#831 同款分布）**精确落在钳制代码的求和项上**。定谳 token：#836 = `internal/agent/projection.go:993:22-34` = `len(grafted)`（`hint := len(body) + len(grafted)` 的求和项）。

这与 tl2207（`cf4a5b7b54`）历史完全同构：tl2176 首版「钳制 n 后保留 make(n+1) 算术」被 #370 六轮复扫持续标记，改**单一 len 形态**（尺寸位无任何加减算术）后 closed 永不再红。仓库认证先例：`internal/tool/builtin/linerange_edit.go:81`——「容量提示只取单一 len（无加减算术，32 位下不可溢出）；实际长度由 append 摊销兜底，行为不变」，六轮复扫未再红。

**结论：钳制式在本仓 allocation 族已两代实证不可闭（#370、#836-841），唯一两次认证 closed 的形态 = 尺寸位无算术。本件将 tl2427 的 5 处钳制式全部升级为单一 len 形态。**

## 2. 逐处形态对照（旧 → 新）

| # | alert | 位置 | 旧（tl2427 钳制式） | 新（tl2207 单一 len） |
|---|---|---|---|---|
| 1 | #836 | `internal/agent/projection.go` `concatGraftedBody` | `hint := len(body)+len(grafted)`; `if hint > graftMigratedMaxMessages(500k)`; `make(..., 0, hint)` | `make([]provider.Message, 0, len(body))`；常量删除 |
| 2 | — | `internal/agent/projection_graft_reanchor_tl2366.go:288` `reanchorSummaryWrapperContent` | `hint := len(lines)+1`; `if hint > summaryReanchorMaxLines(1M)`; `make(..., 0, hint)` | `make([]string, 0, len(lines))`；常量删除 |
| 3 | — | `internal/plugin/transport_stdio.go:508` `setEnvValue` | `hint := len(env)+1`; `if hint > envMergeMaxEntries(100k)`; `make(..., 0, hint)` | `make([]string, 0, len(env))`；常量删除 |
| 4 | — | `internal/plugin/known_overrides.go:138` `mergeDefaultEnv` | `hint := len(existing)+1`; `if hint > defaultEnvMaxEntries(100k)`; `make(map, hint)` | `make(map[string]string, len(existing))`；常量删除 |
| 5 | 双 alert 同行 | `internal/boot/boot.go:3940` `appendUniquePaths` | `hint := len(out)+len(extra)`; `if hint > uniquePathsMaxEntries(100k)`; `make(map, hint)` | `make(map[string]struct{}, len(out))`；常量删除 |

5 个常量（500k/1M/100k×3）连同钳制分支全部删除：单一 len 形态下 `len(x)` 上限即既有 slice/map 长度，不可溢出，钳制失去存在语义（减法优先；先例 linerange_edit.go 同样无常量）。5 处均沿先例注释形态注明「实际长度由 append/map 摊销兜底，行为不变」。

## 3. 测试改写说明

原 tl2427 破坏即红族的「cap>len 真红断言」在单一 len 形态下失效（`cap==len(body)` 起步，append 增长后 cap 断言失去判别力），按任务书要求改写为「hint 取值=单一 len 且无算术」的可执行断言，两层：

**层 1：go/parser 形态守卫（破坏即红，tl2207 `history_delta_allocshape_test.go` 同款配方，各包新增 `allocshape_tl2427_test.go`）**
- 判据①：治理函数体内**任何 `len()` 不得作为加减二元运算的操作数**（抓钳制式回归 `hint := len(a)+len(b)` / `len(a)+1`——正是 #836-841 的落点形态，钳制救不了）。
- 判据②：make 尺寸/容量位禁任何算术（含一元负号），抓直通式回归 `make(T, 0, len(a)+1)`。
- 假绿护栏：治理函数定位失败即 Fatal（防改名后守卫空转）；函数内未见 make 即 Fatal（分配点丢失）。
- 覆盖：agent `concatGraftedBody`+`reanchorSummaryWrapperContent`；plugin `setEnvValue`+`mergeDefaultEnv`；boot `appendUniquePaths`。

**破坏即红实证**：临时将 `concatGraftedBody` 回退 tl2427 钳制式（`hint := len(body)+len(grafted)`+钳制），守卫当场红——`allocshape_tl2427_test.go:88: projection.go:988: len() as operand of binary +——钳制式求和形态回归`，与 CodeQL alert #836 落点同形态。验后立即复原，复原后全绿。

**层 2：行为等价回归（原三包 `alloc_barrier_tl2427_test.go` 改写）**
- 可达输入逐字节回归保留；「超界输入钳制必走」段删除（钳制已不存在，无验证对象），收敛为「hint < 实际需求」的 **append/map 摊销兜底回归**（这是单一 len 形态的行为承诺）：concat 3000+5 条零截断保序、reanchor 5000 行 wrapper +1 声明行完整、setEnvValue 5000+1 条零截断、mergeDefaultEnv 3000+1 条全保留、appendUniquePaths 3000+2001 条去重保序。原 50 万条级循环随之收敛，测试显著提速。

## 4. 同机制影响面（已修 ≠ 已排查）

全仓仍有约 80 处 `make` 尺寸/容量位含 len 算术的形态（`internal/acp/dispatch.go:549`、`internal/agent/compact_ranges.go:737` 等），**均未被本轮 #836-841 及此前各轮 alert 标记**（CodeQL 按可达无界输入逐处判定，非一刀切；其中多处输入结构有界，如 `len(cfg.Providers)+4`）。本件治理范围以 alert 落位为准，形态守卫只挂本件 5 个治理函数——全仓铺开属新立项面（动面大、需逐处行为核对），不由本件擅自扩大，候主会话拍板是否立项。

## 5. 门禁读数

| 门 | 读数 |
|---|---|
| go build 三包 | 零红 |
| go vet 三包 | 零红（含 _test） |
| gofmt | 本件 11 文件全净；三包偏差文件 36 个均为 tip 提交预存（8 个甄别件逐一 `git show 8898978e75:<f> \| gofmt -d` 实证预存，全为 import 排序类轻微偏差；主仓工作树 gofmt 读数 29 因含他线在飞 staged 改动不可作基线，已弃用） |
| TestTl2427 六件 | 三包全绿（agent 3 件 1.6s / plugin 3 件 0.24s / boot 2 件 0.30s） |
| 破坏即红实证 | 回退钳制式当场红：`projection.go:988: len() as operand of binary +`（与 alert #836 同形态）；复原后全绿 |
| repolint 严格（不带 -update） | **exit 0 clean**（6379 baselined, 82 desktop-exempt；本件净 -20 行零新增） |
| plugin 全量 | ok 55.9s |
| agent 全量 | 首跑 FAIL 601.3s＝**默认 600s 包级超时杀进程，非断言红**（首跑三包并行+agent 冷缓存拖慢，`testing.go:2101` 栈=timeout panic 形态；tl2427 旧交付同包 693.8s ok 亦证需 >600s）。带 `-timeout 25m` 单包重跑：**ok 652.844s，零失败（FAIL 行计数 0），AGENT_EXIT=0**——归因坐实（执行时长 652.8s>600s，首跑必被默认 timeout 杀） |
| boot 全量 | ok 469.4s |

独立 GOCACHE（`%TEMP%\gocache-iso-tl2427r2*`）隔离跑批防并发写幻象；首跑三包并行，agent 超时后改单包顺序重跑（失败模式⑧：给出归因假设后重试，非机械重跑）。

## 6. CodeQL 云端确认

候推送后 CI 复扫确认（本件未推送；#836-841 关闭以云端扫描为准）。形态依据：5 处全部收敛为「尺寸位无算术」= 本仓唯一两度认证 closed 形态（tl2207 #370 六轮复扫 + linerange_edit.go:81 先例）。

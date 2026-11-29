# 门禁元数据盘点台账

> 政策与判级标准：`docs/gate-metadata-retirement.md`（tl1756）。本台账只记逐轮盘点结果与拍板记录。
> 清零率 = 累计已退役 ÷（累计已退役 + 当前存量）；退役数在拍板执行后于下一轮盘点更新。
> 盘点工具：`scripts/gate-metadata-audit.mjs`（只读，不是门禁；`--with-tsc` 为全量非增量深验，与门禁同参同解析器）。

---

## 轮次 1（2026-11-23，wt-tl1756 首轮试点）

盘点执行点：分支 `feat-tl1756` @ `1025eb668d`（基点 `baeb97db2f`，起点 6dd0591243=main-v2-stable tip）；执行人 tl1756 实施线。

### 1. tsc 豁免（desktop/frontend/scripts/tsc-test-baseline.json）

- 存量：163 文件 / 226 对 file+错误码（批量登记 2026-10-10，任务 745）。
- 深验：已完成（全量非增量 `tsc --noEmit --pretty false -p tsconfig.test.json`，解析复用门禁导出的 `parseDiagnostics`）。
- 判级：仍需要 154 文件｜含 stale 候选 9 文件 10 对｜悬空 0｜待深验 0。

**可退役候选清单（候拍板，只列不删；逐对拍板前建议修一处核一处）**：

| # | 文件 | 豁免对 | 关联重构波证据（欠账大概率已还清的成因） |
|---|---|---|---|
| 1 | `src/__tests__/collab-inbox-degraded.test.tsx` | TS2741 | 协作信箱类型面近期多轮改动（tl1238 后续链） |
| 2 | `src/__tests__/collab-inbox-failure.test.tsx` | TS2741 | 同上 |
| 3 | `src/__tests__/collab-inbox-panel.test.tsx` | TS2741 | 同上 |
| 4 | `src/__tests__/composer-stop-unknown.test.tsx` | TS6133+TS6192 | tl1765(修一) `bfc85d7c16` 整文件重写，76/76 绿 |
| 5 | `src/__tests__/external-opener.test.tsx` | TS6133 | 任务1100 `f0a47035ac` 重写 topicbar 面 |
| 6 | `src/__tests__/project-tree-organization-races.test.tsx` | TS2339 | tl1149b 返修② `0d9f0a0ced` 语义适配重写 |
| 7 | `src/__tests__/provider-image-input.test.tsx` | TS2322 | tl1424e-4 `eb746b1fdb` 显式清钉（b 类 2 钉清零件） |
| 8 | `src/__tests__/task603-tool-optimizations.test.ts` | TS2305 | tl1487七组 `f8ff88b791` pathRules 整链退役 |
| 9 | `src/__tests__/transcript-viewport.test.tsx` | TS2304 | 预存红清理② `b5b553ddba` 重写修复，53/53 三连绿 |

**拍板请求 A**：若确认退役，从 `entries` 删除上表 10 对并同步 `_meta.pairs` 226→216（门禁「条目只减不增」语义不变）。

### 2. fork-integrity 判例（scripts/check-fork-integrity.mjs CHECKS）

- 存量：847 条 / 1927 锚 / 432 文件（任务书口径 856 为任务创建时点数字）。
- 机械判级：绿 842｜锚失效 5｜文件缺失 0。
- 钉龄（登记行 git blame）：0-29 天=69｜30-89 天=778｜90-179=0｜≥180=0｜未知=0；最大钉龄 86 天 = 判例库爆发登记期（2026-08 下旬）起点，与 QA 报告「57→847 持续涨」一致；**「钉龄>180 天半年人工审计」条款首轮无对象**。

**门禁红 5 条人工判定（证据齐）**：

| # | 判例（文件/缺失锚） | 判定 | 证据 |
|---|---|---|---|
| 1 | #9572 摘要安全前缀（compact_projection.go 缺 `trigger != CompactionTriggerManual`） | **换代候选**（功能在，锚过时） | tl1719 `4f23aadec3` 把 13 处 manual 类分支归一为 `IsManualClassTrigger`；新形态在场 L1328/1354/1488 |
| 2 | 任务530 boot 接线（boot.go 缺 `sessionCollabEnabled(cfg) && cfg.Agent.SessionCollabReplyNudge`） | **换代候选** | tl1741 有意撤 `sessionCollabEnabled` 门（boot.go L4365 注释「随撤开关删除——跨会话协作无条件启用」）；回信提醒本体在 L2356 `if cfg.Agent.SessionCollabReplyNudge` |
| 3 | 任务325 设置默认值前置校验（settings_app.go 缺 `autopilot requires the yolo approval mode`） | **退役候选**（有意删除） | tl1741 `3ae58d0e54`（用户令实验室瘦身，64 文件 −2749 行）整函数删除 `SetDesktopAutopilot` 含该校验；残留面：前端 `SettingsPanel.tsx` L1176 与 `task325-autopilot-yolo.test.ts` L55 仍保留对该已删拒绝文案的匹配——拍板退役时顺带核对 |
| 4 | 任务562 前端档位镜像（experimentTiers.ts 缺 `unstable: 3`） | **换代候选** | 现值 9/51/26/4/0=90；tl1718③ `132b188fc8` 计数 89→90 时漏更 fork-integrity 锚（commit 声明的「计数钉同步」只覆盖了测试面基线钉） |
| 5 | 任务562 验收测试（task562 test 缺 9/50/25/3 计数断言；L170 现值 9/51/26/4） | **换代候选** | 同上 |

**拍板请求 B**：退役 #3 一条（从 CHECKS 删除；如拍板保留残留面清理则另立小件）。
**拍板请求 C**：换代 #1/#2/#5 三条改锚（建议新锚：①`IsManualClassTrigger(trigger)`；②`if cfg.Agent.SessionCollabReplyNudge {`；③L170 现值断言 9/51/26/4/0）；#4 一条建议**改稳定锚形态**（如 `retired: 0,` 所在的档位表结构锚）或维持计数锚但绑定同步纪律——计数锚已是**同类第三次假告警复发**（前判例 `016c10d33d`），建议二选一候拍板。

### 3. 人工判定抽样（15 条，fork 钉龄最旧）

抽样=钉龄最旧 15 条（`--sample=15`，全为 86 天档；2 条无出处标签归未知钉龄桶机制外备注）：#9222 分组 CSS、#9221 颜色筛选 CSS/锚点、heartbeat 编辑器样式（无出处）、#9518 计数后端、projectGroups 存储层（无出处）、#9580 草稿持久化/v2、#9521 TPS chip/状态字段、#9468 reload fallback、#9592 P2 hook/细化、#9070 heartbeat 模型覆盖、#9520 系统提示契约。
判定：**15/15 仍需要**（浅判口径：锚全绿 + 出处可溯 + 功能仍为 fork 活面）；深判（功能价值层）门槛钉龄>180 天，首轮无对象。

### 4. 清零率（本轮起算）

| 源 | 存量 | 累计退役 | 清零率 |
|---|---|---|---|
| tsc 豁免 | 226 对 | 0 | 0.00% |
| fork-integrity 判例 | 847 条 | 0 | 0.00% |

### 5. 本轮机制发现（不改动，候拍板/记档）

1. **562 计数锚假告警同类第三次复发**（`016c10d33d`→本轮×2 条）——建议 `docs/upstream-merge-checklist.md` 升档步骤补一条「晋升/退役提交必须 grep fork-integrity 中本任务计数锚」，或改锚避计数（二选一，候拍板）。
2. **「修债忘删豁免」是实测漂移模式**：tsc 10 对候选全部对应近期重构波的修复（tl1765/tl1424e-4/tl1487/预存红清理② 等），豁免层没人回头清——机制价值实证。
3. **钉龄语义再确认**：判例库主体 90 天内登记，「半年钉龄审计」条款要到 2027-02 下旬才首次有对象；blame 钉龄随单行换代重置（机制文档 §3 已声明，非本轮偏差）。

### 6. 拍板回执区（拍板后填写）

- [x] 请求 A（tsc 10 对退役）：**被 tl1807 批次刷新吸收**（2026-11-25 全量重建基数 578 对，候选名单失效；对应欠账经「还清随件退役」通道在 11-25→11-28 间陆续落地，见轮次 2 §1）。
- [x] 请求 B（任务325 锚退役）：**tl1818 执行**——`1e5f62e4d7`「门禁余红裁定 6/6：任务325 设置默认值前置校验锚退役（orphaned）」。
- [x] 请求 C（#1/#2/#5 改锚+#4 形态选择）：**tl1818+tl1844 执行**——#9572 采纳建议锚 `req.mustFree || !IsManualClassTrigger(trigger)`（`90f9afd132` 裁定 4/6）；任务530 采纳建议锚 `if cfg.Agent.SessionCollabReplyNudge {`（`0af60271ec` 裁定 5/6）；562×2 选「改稳定锚形态」= tl1844 `76c4ee3a1f` 计数锚形状化（LAB_TIER_COUNTS 结构锚，数值一致性归 562 自洽钉）。
- [x] 发现 1（升档 checklist 补锚同步 vs 改锚避计数）：**择路闭环**——562 面选了「改锚避计数」（形状化）路线；「升档 grep 纪律」未采纳，记档（后续换代件如 8db487776e 仍靠裁定链兜底，见轮次 2 §4.1）。

---

## 轮次 2（2026-11-28，wt-tl1756 复盘点）

盘点执行点：分支 `feat-tl1756` @ `17a21f465b`（=main-v2-stable tip，tl1859 合入后）；执行人 tl1756 实施线（第二轮）。
环境备注：worktree 首跑因缺 gitignored 生成物 `wailsjs` 使 `check:bridge-signatures` 必红且 tsc 基线外诊断 28 条（含 bridge 类型链断裂放大的假诊断，如 `src/lib/bridge.ts` TS2307）——补生成物后复跑降到 23 条并经主仓同 tip 对照 **byte 级一致（双树实锤）**：这 23 条是 tip 预存漂移（涉事文件最后触碰 11-27/28，晚于 tl1807 刷新 11-25，属「刷新后 3 天再漂移」，非本件引入，登记需批次拍板不在本件范围，见 §4.5）；深验候选读数两跑一致（悬空/stale 判定不受基线外噪音影响）。**后续 worktree 盘点/验收建树后第一步先补 `wailsjs`**。

### 1. tsc 豁免（desktop/frontend/scripts/tsc-test-baseline.json）

- **基数换代**：tl1807 批次刷新（2026-11-25，578 对/385 文件全量重建）取代轮次 1 的 226 对基数，清零率基数随之重置为 578（刷新=一次性重新立账，非退役；轮次 1 候选 A 的 10 对随刷新进入新基数）。
- 存量（本轮实测）：380 文件 / 572 对（entries 实算）。
- 期间随件退役：578→572 净 **6 对 / 5 文件**（tl701 同步 ×3 `271623fe95`、tl1826 批含撤 Task-151 residency 测试随件还清与部分回补、tl1741x cdp TS6133 `1a8219606f`，逐笔见 `git log -- desktop/frontend/scripts/tsc-test-baseline.json`）——「还清随件退役」通道运转正常，但暴露 `_meta` 计数失同步（见 §4.2）。
- 深验（全量 tsc，`--with-tsc` 与门禁同参同解析器）：仍需要 378 文件｜**含 stale 候选 1 文件 1 对**｜**悬空 1 文件 2 对**｜待深验 0。

**可退役候选清单（候拍板，只列不删）**：

| # | 文件 | 豁免对 | 判级 | 证据 |
|---|---|---|---|---|
| 1 | `src/__tests__/tl1703-startup-splash-first-frame.test.ts` | TS2307+TS2345 | 悬空（登记文件已删） | `existsSync`=false；机械层即可判定 |
| 2 | `src/__tests__/tl1776-stream-append-tail-bounce.test.tsx` | TS6133 | stale（诊断已消失） | 全量 tsc 输出无该 file+code；同文件 TS18047/TS2440 两对仍需要（文件活） |

### 2. fork-integrity 判例（scripts/check-fork-integrity.mjs CHECKS）

- 存量（本轮实测）：857 条 / 1944 锚 / 439 文件，**全绿 857/857**（轮次 1 的 5 条门禁红零遗留）。
- 轮次 1 五红闭环对账（65b4368de2→17a21f465b 逐条比对）：

| 轮次 1 红条目 | 闭环方式 | 执行件 |
|---|---|---|
| #9572 摘要安全前缀 | 换代（采纳轮次 1 建议锚） | tl1818 `90f9afd132`（裁定 4/6） |
| 任务530 boot 接线 | 换代（采纳轮次 1 建议锚） | tl1818 `0af60271ec`（裁定 5/6） |
| 任务325 设置默认值前置校验 | **退役**（orphaned，轮次 1 请求 B） | tl1818 `1e5f62e4d7`（裁定 6/6） |
| 任务562 前端档位镜像 | 换代+**锚形状化**（轮次 1 建议「改稳定锚形态」路线） | tl1844 `76c4ee3a1f` |
| 任务562 验收测试 | 同上形状化 | tl1844 `76c4ee3a1f` |

- 增删对账：847→857 = **退役 1**（任务325）+ **新增 11**（tl1819×3 / tl1837×4 / tl1841×4）+ 换代 10（517×2、530、562×2 改形态重登记；#9572、#9520、347 gofmt、602 签名、465/325 再过门同 label 改锚）。
- 钉龄分桶：0-29=87｜30-89=749｜**90-179=21（首次非零）**｜≥180=0｜未知=0——半年钉龄抽样的前置计数开始累积，180 天阈值约 2027-05 下旬首次触发。

### 3. 清零率（tl1807 重置基数口径）

| 源 | 基数 | 现存量 | 累计退役 | 清零率 |
|---|---|---|---|---|
| tsc 豁免 | 578 对（2026-11-25 tl1807 立账） | 572 | 6（随件通道） | **1.04%** |
| fork-integrity | 847 条（2026-11-23 轮次 1） | 857 | 1（任务325，tl1818） | **0.12%** |

复跑命令（清零率段应复现上表）：`node scripts/gate-metadata-audit.mjs --with-tsc --retired-tsc=6 --retired-fork=1`。
注：本口径的「累计退役」含随件通道（tl701/tl1782/tl1826/tl1741x 等主件内的还清退役），非全部经 tl1756 拍板流——机制定位即如此：盘点端只读计数，退役动作发生在各主件。

### 4. 本轮机制发现

1. **562 计数锚漏更问题已择路根治**：轮次 1 发现「同类第三次复发」候拍板二选一后，tl1844 走「改锚避计数」（形状化）路线；换代前最后一次计数锚假告警为 M1 升级漏更（`8db487776e`，靠裁定链兜底修正）。此后 562 面不再有纯计数锚，同类复发面收敛。
2. **`_meta` 计数漂移（本轮发现并顺手同步）**：`_meta.pairs`=574 vs entries 实算 572、`_meta.files`=385 vs 380——退役随件改了 `entries` 未同步 `_meta`（tl1826-merge/tl1741x 段引入）。门禁本体不读 `_meta`（`tsc-test-gate.mjs` 零引用），纯台账字段失真；本轮按 tl701 同步先例（`271623fe95`）同步 574→572、385→380。
3. **worktree 环境税**：gitignored `wailsjs` 缺失 → `check:bridge-signatures` 必红 + tsc 基线外假诊断 28 条（bridge 类型链断裂放大 TS7006/TS2339 族）；盘盘点/验收类任务建树后第一步补生成物（本轮两跑对照实证：深验候选读数不受该噪音影响，门禁绿判定受影响）。
4. **悬空检测低成本价值再实证**：tl1703 测试文件删除后 2 对条目悬空，机械层（不跑 tsc）即可发现——月度机械盘点节奏够用，深验只需复核 stale 类。
5. **「基线外新增即红」门在刷新后 3 天即积累 23 条新漂移**（tl1817/tl1840/tl1848/tl1855r2/heartbeat-rebind 等测试面新增未登记，双树实锤见环境备注）——单靠「还清随件退役」只出不进，**进侧（新测试的类型诊断）没有对应的随件登记纪律**是当前主要漏点；tl1807「无自动刷新通道+批次拍板立账」设计下，建议后续派单在「新增测试面」件的验收清单里加一行「有类型诊断→随件报数候拍板」，否则每次刷新后都会重演本次 23 条式积累。

### 5. 拍板请求（本轮新增）

- **请求 D**：tsc 候选 2 文件 3 对退役（§1 表 #1 悬空 2 对 + #2 stale 1 对）——拍板后从 `entries` 删除对应行并同步 `_meta`（退役后 572→569、380→379：tl1703 整文件行删 −1 文件 −2 对，tl1776 仅删 TS6133 一对文件行保留）。

---

## 轮次 3（2026-11-29，wt-tl1864 断钉体检维度接入）

盘点执行点：分支 `feat-tl1864` @ `5edbdb2e9d`（基点=main-v2-stable tip `0cb68fa3ef`）；执行人 tl1864 实施线。
本轮范围=tl1864 断钉机制自动化一期（用户 20261129 拍板：调研建议 A+一期收窄）：盘点端（`scripts/gate-metadata-audit.mjs`）新增 fork-integrity 值漂移两维度——①弱定位清单 ②空白漂移哨兵，机械只读、不阻断、月度随盘点产出（政策文档 §4 已补形态说明）。tsc / reachability 本轮不重盘（本件零改动，读数沿用轮次 2 口径，`--source=all` 随时可跑）。
复跑命令：`node scripts/gate-metadata-audit.mjs --source=fork-integrity --retired-fork=1`。

### 1. fork-integrity 判例（scripts/check-fork-integrity.mjs CHECKS）

- 存量（本轮实测）：857 条 / 1944 锚 / 439 文件，**全绿 857/857**（与轮次 2 持平）。
- 钉龄分桶：0-29=87｜30-89=747｜90-179=23｜≥180=0｜未知=0（30-89 −2、90-179 +2 自然累积；180 天阈值约 2027-05 下旬首次触发不变）。

### 2. tl1864 维度①：弱定位清单（首跑读数）

- **弱定位 653/1944 = 33.6%**（阈值=单锚在目标文件 includes 命中数≥2；与调研报告 §3.1 底数一致）。
- 直方图：×2=271 ×3=165 ×4=88 ×5=50 ×6=24 ×7=21 ×8=6 ×9=4 ×10=4 ×11=4 ×12=1 ×13=2 ×14=1 ×15=2 ×16=1 ×17=2 ×22=1 ×26=1 ×29=1 ×58=1 ×376=1——17→20 自然断档即极端阈值 ≥20 的定档依据（调研报告 §3.1 粗分桶 8-17×24 与精确直方图合计 29 有 ±5 出入，以脚本精确直方图为准）。
- 极端弱锚（≥20）5 条，Top10：

| # | 锚（截断） | 命中 | 文件 | 判例 |
|---|---|---|---|---|
| 1 | `white-space: nowrap` | 376 | desktop/frontend/src/styles.css | 任务466 批量丢弃按钮横排 |
| 2 | `.project-tree__group` | 58 | styles.css | #9222 项目分组 CSS（调研同日实测 56→本轮 58，工作树在两次扫查间有推进） |
| 3 | `contentSnapshotCache` | 29 | internal/agent/recovery_gc.go | 任务92③ 内容快照/overlap LRU |
| 4 | `return nil` | 26 | internal/session/projection.go | 任务398 读端投影 keep-first |
| 5 | `contentOverlapCache` | 22 | internal/agent/recovery_gc.go | 任务92③ |
| 6 | `sessionInfo` | 18 | desktop/frontend/src/components/ContextPanel.tsx | 285 信息面展示接线 |
| 7 | `perfMonitor` | 18 | desktop/frontend/src/components/ExperimentalLabSection.tsx | 任务184 |
| 8 | `recordReceipt` | 17 | desktop/session_collab.go | 任务570（调研附录 A #17 同款样本） |
| 9 | `timedSubmitStage` | 17 | desktop/turn_submission_app.go | 任务581 四段计时 |
| 10 | `v4BridgePeers` | 16 | internal/control/session_v4_bridge.go | 任务155 |

- 语义（调研报告 §3.1）：`includes` 语义下锚匹配 N 处 = 该锚对「此 feature 是否存活」的证明力退化为 1/N；极端弱锚（如 `return nil`）防丢能力≈0。
- **处置边界**：弱锚清单是盘点产物，只列不删；处置动作（改稳定锚形态/退役/形状标注）属「修锚」层，归二期候拍板（调研报告 §7 拍板项 2 维度③④），本轮无新增拍板请求。

### 3. tl1864 维度②：空白漂移哨兵（首跑读数）

- **0 判例 / 0 锚**——基线干净：当前无「原文匹配失败但空白归一化后命中」的锚。
- 口径说明：哨兵不是独立警报面——归一化扫描只在锚原文缺失（门禁红）时才跑，因此 `space-drift>0` 必然出现在门禁红内，作用是**把门禁红细分为「空白漂移（改格式重新对齐即可）vs 内容真缺失（换代/退役）」**两类换代动作，判例=任务347 空格漂移曾被 integrity 锚拦下（当时靠人工分辨，现在哨兵直出）。
- 判级行已并入 human 输出（`空白漂移 N`），后续轮次 >0 即按上句人工分辨。

### 4. 清零率（口径不变，tl1807/轮次 1 基数）

| 源 | 现存量 | 累计退役 | 清零率 |
|---|---|---|---|
| fork-integrity 判例 | 857 条 | 1（任务325，tl1818） | **0.12%** |

### 5. 本轮机制发现

1. **弱锚直方图随代码增长自然漂移**：`.project-tree__group` 56→58（调研实测→本轮实扫，两次扫查间工作树有推进）——逐轮记直方图即可承载调研 §3.3 维度③「锚匹配数历史漂移（1→N 退化追踪）」，无需新机制；退化加速（如某锚跨轮翻倍）可作为二期形状标注的优先级输入。
2. **哨兵与门禁红的耦合关系**（设计确认）：space-drift 判级只在门禁红时可能出现，盘点端绿=哨兵必 0；本轮 0 读数与 857/857 全绿自洽，互为佐证。
3. **预存红顺手修复**：自测两断言硬编码 tsc 基数（380 文件/572 对）因 tl1756 批次拍板 `6e925b9287`（基线刷到 388/586）过时，主仓同 tip 复现确认非本件引入；已改为从基线 SSOT 动态取数，批次刷新不再打断自测。

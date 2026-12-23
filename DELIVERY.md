# tl2448 交付回执：实验室批量开关推荐档缺口三段合一件（批量层实证+徽章层摘行+家族子键层补徽章）

> 注：DELIVERY.md 在 main-v2-stable 上为各件覆盖复用的回执文件，本件按惯例整文件覆盖为本件回执。

- 分支：`fix-tl2448-lab-bulk-gap`（自 main-v2-stable tip `0e44265fec` 建工作树 `wt-tl2448`）· 20261223
- 任务书：tl2448（P2，20261223 用户拍板方案 A+徽章层 a 案+家族子键层补注册，随包 168 出包前落地）
- 分析报告：`docs/reasonix/issues/reports/调研报告【非诊断】/实验室推荐档批量开启缺口分析-20261223.md`

## 分段 commit（断点制，各自可回退）

| sha | 段 | 内容 |
|---|---|---|
| `eda6629246` | 附带收口 | check-bundle-budget 棘轮冲突残留修复（tl2432/tl2430 同日双抬线滚合冲突标记阻塞出包链，取 max=2731.8） |
| `bc9377f54b` | 段2 | stalledIntentNudge/standardContinuation 两行摘除+概要同步+task1099 断言换代（+31/-54） |
| `825c24519d` | 段3 | sessionCollab 家族子键登记面重建+徽章面+562/1005/2069 断言换代+repolint 基线随件（8 文件，+48/-10） |

## 段1：批量层——主线现值已满足拍板意图，零代码变更（实证记录）

**重大偏差说明：分析报告的缺口清单与 main-v2-stable 现值不符。** 逐项实测核对：

- 报告声称「labBulkSetters 33 项登记 vs 表A 62 项、12 项推荐子项静默跳过」。**实测主线 tip：setter 52 项、excluded 5 项；表A 62 项；推荐档 38 项 → PlanLabBulk(recommended/on) 输出 Targets=37 + Skipped 仅 3 条（fullAccess/cdpDebugPort=danger_gate、messageMerge=not_bool_switch），零 no_bulk_setter。**
- 报告缺口 12 项清单逐项核对：11 项布尔 setter **全部在位**（pinnedIndex tl1193b 20261029 入表、multiEdit 族 tl-1218 20261028、toolOptimizations/editEvidenceRelaxed 20261019-21 等，git blame 实锤）；messageMerge 在 labBulkExcluded:245 正确排除。**全部不是缺口。**
- 任务书要求的破坏即红门 `TestLabBulkSettersCoverRecommended`：**等价门已存在且覆盖面更大**——`TestLabBulkSettersRegistryHygiene`（lab_bulk_test.go:233，tl1006 首版 20261019 即含覆盖率检查段:248-264）遍历表A **推荐档+可选档**强制 setter∪excluded 二选一，缺失即红。不新增子集重复测试（防双真相源）。

**验收读数**：临时枚举测试（跑后即删）输出：`表A 总数=62 推荐=38 stable=2；Targets=37；11 项 watched 全部 inTargets=true；Skipped=3 条全部带显式原因码；setter=52 excluded=5`。internal/config 全量 `ok 66.5s`。

结论：段1 拍板意图（推荐档批量全生效+防复发门）主线已满足，本件不重复落地。报告偏差疑源：装机版弹窗截图可能来自旧版本（用户实装包基线），或登记数统计口径有误——建议协调线知悉，若装机复验仍现 skip.no_bulk_setter 请回传弹窗明细逐项核对。

## 段2：徽章层 a 案——摘行（sha bc9377f54b）

按 tl1569 拍板语义收口「摘徽章不摘行」执行缺口：

- `ExperimentalLabSection.tsx`：「后台与续跑」族卡内 stalledIntentNudge/standardContinuation 两个开关行整块摘除（tl1569 已定「[agent] 正式键恒开摘实验徽章」，行还在卡里可切换=拍板语义与渲染现状自相矛盾）；smartAutomation 卡顶部概要列表（set-lab-brief）同步摘该两项（概要不提卡里不存在的开关）。
- **不动面**：SetStalledIntentNudge/SetStandardContinuation 的 Go API（binds_settings.go）、配置键（config.go/edit.go/render 渲染行）、boot 消费链、卡灯 onKeys 灯键（tl1569 出表时既定口径）、settingsViewTypes 字段、locale 键（brief 孤儿键保留不删，无引用无碍）。
- 测试随件换代：task1099 ② 行正钉改**负钉防回潮**（裸 label/labLabel 两形态+卡内 setter 接线负钉；正则锚定行尾引号，settings.*Hint 兄弟键不误伤）；④ setter 接线清单摘两条；头注更新。

**验收读数**：task1099 `51 passed, 0 failed`。

## 段3：家族子键层——sessionCollabBackground/ReplyNudge 补徽章（sha 825c24519d）

- **Go 端登记面**（internal/config/render.go）：表A 重建 `{"sessionCollab", LabTierStable, []string{"session_collab_background", "session_collab_reply_nudge"}, "automation"}`——主键 experimental_session_collab 退役不变（tl1741 拍板：无开关无批量面），renderKeys 仅收拍板两活键；labSpecialKeys 补两键 owner 登记（非 experimental_ 前缀实验室键此前漏账）；labBulkExcluded 显式登记 `sessionCollab: no_bulk_setter`（stable 档进批量计划不走静默兜底；TestLabBulkSettersRegistryHygiene 反向门禁 excluded⊆表A 亦满足）。
- **前端徽章面**：experimentTiers.ts 两子键同名注册 tier=stable 跟家族（类型联合+注册表）；ExperimentalLabSection.tsx 两行 label 包 labLabel 出稳定徽章（此前硬编码 t() 从未有徽章=报告附录「徽章层」根因）。默认关语义不变（档位只表达成熟度；行级开关不接 labStableLocked，collabHub 特例豁免同口径）。
- 测试随件换代：562 ③ feOnly 精确清单（sessionCollab 出→两侧共享；两子键 id 入 feOnly）；1005 Go 表断言随拍板换代（sessionCollab 条目负钉→正钉 renderKeys 恰两键+主键退役负钉维持）；2069 ⑥ 行键闭包正则补 labLabel 形态（floor guard 12 键不因徽章包装跌出）。
- 批量面零行为变化实证：excluded 登记后 PlanLabBulk 各 scope 的 Targets 集合不变（TestLabBulkRecommendedOffCoversFourStableAndNotSilent / TestLabBulkStableScopeTargetsBulkableStable 全绿；sessionCollab 经 excluded 落 Skipped 带显式原因码）。

## 门禁读数

| 门 | 结果 |
|---|---|
| Go internal/config 全量 | `ok 66.5s`（独立 GOCACHE=%TEMP%\gocache-iso-tl2448） |
| Go lab 族定向（TestLabBulk*/TestLabStable*/TestRetiredLab*/TestExperimentalKeys*/TestLabOwner*/TestLabMirror*） | 全绿 11.5s |
| gofmt（两改动文件） | 干净（render.go/lab_bulk.go gofmt -l 零输出；仓内 5 个他文件预存 gofmt 漂移基点同值非本件） |
| repolint 严格模式（不带 -update 复验） | **exit 0**；基线 -update 随件 5 处 file-size（render.go +8=段3 登记净增走复杂度自动通道 AGENTS.md 10c③；ExperimentalLabSection -30=段2 摘行；projection.go/boot.go 两处预存余额 shrink 收口；limits 总额跟随） |
| 前端关联测试族（lab/experiment/tier/settings/collab 等 61 套件） | 全绿（1005 21+2069 233+562 46+1099 51 等；621 15/16 见预存红清单） |
| 前端基线运行集 run-tests.mjs | ask-card-layout 1 失败=**预存红**（基点复现实锤：selection 摘要断言 expected "" got "none"，与本件无交集） |
| tsc 基线外诊断 | 33 条=基点同数（tl2413/tl2420 等他件测试文件预存，**本件零新增**） |
| vite build | exit 0（分段 commit 后重跑） |
| check-bundle-budget | 脚本可运行（冲突修复）；raw 线 2731.8 预算内；gzip 线 506.9 KiB 超 506.4 预算 0.5 KiB=**预存红**（基点临时补丁复跑同值 506.9 实锤，见预存红清单第 5 条） |

## 预存红清单（基点 0e44265fec 复现实锤，均与本件无交集，不修）

1. **task621 ②** `sibling/dial rows render bare labels`：activeTabResident 行被 tl2432（在飞 wt-tl2432，缓存调优卡行级状态徽章件）改成 JSX 复合 label（tuningBadge），621 裸 label 断言过时——归 tl2432 线收口。
2. **ask-card-layout.test.ts** selection 摘要断言：基点同红。
3. **tsc 基线外 33 条**：tl2413/tl2420 等他件测试文件，基点同数。
4. **check-bundle-budget 冲突残留**：已由本件附带收口（eda6629246）——此项是主线 tip 阻塞缺陷（tl2432 2731.8/tl2430 2729.2 同日双抬线滚合时未解决），修复前任何出包构建的 budget 门必炸；**请协调线转告 tl2432/tl2430 线核认取值**（本件按棘轮 no-drip 取 max=2731.8）。
5. **gzip 线预存超线**：initial JavaScript gzip 506.9 KiB > 预算 506.4 KiB（超 0.5 KiB）——基点（临时补丁修复冲突标记后）复跑同值 506.9 实锤，**非本件引入**（本件前端净减 ~17 行）。候拍板：①抬线 no-drip 独立报备（建议归出包前统一处理或 tl2432/tl2430 线——两件抬 raw 线时 gzip 线未同步，疑似滚合冲突中丢失）；②维持现状（出包脚本若硬卡 gzip 门则包 168 出包前必处理）。本件不代抬（超三段拍板范围）。

## 同机制影响面与 non-goals

- 同机制（家族子键徽章）扫描：sessionCollab 卡其余子项（hopLimit/gates 五键/mail defaults/daily limit/delete_unread_gate/registry_shell_cleanup）仍为无独立徽章的参数/子开关行——**不在拍板范围**（拍板仅列 Background/ReplyNudge 两子项），维持 tl1741「活键无实验室独立登记」口径；renderKeys 未收全家族键即为此（不越拍板扩大）。
- messageMerge 三态键批量排除不动；tl1569/tl2039 档位史决策不动；徽章渲染契约（621 恰一枚）不变。
- sessionCollabReplyNudge 行的 on/off 按钮文案键复用 `settings.sessionCollab.on/off`（父键文案，现值如此）——顺手发现未动（超范围，候后续卫生批）。
- locale brief 孤儿键（stalledIntentNudge/standardContinuation × 三语）保留未删（无引用无碍，删除会产生三语 diff 噪音）。

## 回滚

逐段可回退：`git revert bc9377f54b`（段2）/ `git revert 825c24519d`（段3）/ `git revert eda6629246`（budget 修复；不建议回退——回退即恢复出包链阻塞）。段1 零代码变更无需回退。

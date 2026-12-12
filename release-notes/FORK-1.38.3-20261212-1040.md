# FORK-1.38.3-20261212-1040（内部包）

包149：**装机反馈返修+安全加固+实验室开关退役包**（**6 支滚合**+rx 实验室档位整治 WIP 合入+出包门三红修复随件）——**CodeQL 9 项 open 告警清零**（tl2176）+**repair-on-load 误伤活回合根治**（tl2168 P1 用户线事故）+**tps 口径归一**（tl2177）+**划选三层拦截门返修**（tl2144r3 二报收口）+**session_hub 开关退役**（tl2179 宪法减法转正）+**项目文件夹迁移三层修复**（tl2180）；随件合入 rx 实验室档位整治（safetyCostControl retired，dec-63c3c85b04a1e611）。

<!-- claims: fix-tl2176,fix-tl2168,fix-tl2177,fix-tl2179,fix-tl2180,fix-tl2144r3 -->

> 内部包（非 Release）。基线 = 包148 装机版 `v1.38.3-20261211-2350`（build r8 tip `216306fe31` 系，已正式 Release）。**任务号-分支名对照**：fix-tl2176=tl2176、fix-tl2168=tl2168、fix-tl2177=tl2177、fix-tl2179=tl2179、fix-tl2180=tl2180、fix-tl2144r3=tl2144 r3。**claims 虚胖修正判例**：初稿 16 支混入包148 已滚 10 支（tl2163/2169/2158/2155/2174/2175/2172/2156/2157/2146——ancestry gate W=0 EMPTY/分支名 ERROR 全拦，tl1760 防线实证有效），定稿以基线→build point 全量 commit 清单为准。

## 一、安全加固（tl2176，CodeQL 9 项 open 告警清零）

**go/path-injection×6**：agent 重放缓存/前缀缓存/事件日志读面 logPath 直接 DotDotCheck 形态守卫（tl1999/tl2021/tl2052 同 recipe——tl2169 旧 barrier 挂派生 key 不切断 sink taint 是被标机制根因，guard 改落 sink 上游同一数据流变量）+6 件穿越拼法对偶测试（校验拒绝折进既有回退全量路径，缓存正确性零变化）。
**go/allocation-size-overflow×1**：historyDelta historyChain make 显式钳制 500k 上界（可达输入 ≤400k 渲染历史上界远低于 cap 零行为变化）+超界对偶。
**js/incomplete-url-scheme-check×1**：tl2159 测试 href 断言对齐生产 markdownUrlTransform 白名单恒等判定。
静态论证=同形态先例告警号（#342/#348-351/#353-354）已 closed 收口，9 项转 closed 待下次 Release 扫描确认。

## 二、P1 用户线事故根治（tl2168 repair-on-load 误伤）

**形态修正声明**——调研员1 给定「跳过捏造」方向被 control 契约钉实锤否决（活回合并发 load 必见 unknown 态占位=设计内形态，事故毒性在持久化不在视图）；v2=占位保留视图+持久化降级 view-only（normalizedViewOnly 字段+save 两道门：repairPending 豁免拔「占位上盘重写风暴」毒根/appendOnly 追加关闭）；崩溃残留路径逐字节零变化；tl2103 熔断不计数（设计性幂等≠不收敛）。观察期建议 watching 起算滚合日。

## 三、体验返修（tl2177+tl2144r3+tl2180）

- **tl2177 运行条 tps 口径归一**：分母=模型请求在途墙钟（修工具密集 turn 3 万+ tokens/s 失真；connecting 开段/retrying+cancelling 关段/tool_dispatch 子代理参数流式收编）+停止键零延迟反馈（stopInitiatedAt 点击即置位，修 1.6s 无反馈判例）+tooltip 三语双落位（composer.runStripEstimateHint+status.tpsTitle 各归其位）。
- **tl2144r3 划选二报返修**：**三层独立拦截门定谳**（r2 修的 marker/扫描根全在门下游）——门A z 序恒定拦（工具条弹出但被 hub 面板盖住=「不弹」真身，提层 1303）+门B 信件弹窗 selector 缺口+门C selectionMenuGate 按功能拆门（拆功能非绕门）；同类收口 .context-menu；**候拍板两项**=信件弹窗 CopyButton 缺口/.channel-chat__menu 同机制缺口。
- **tl2180 项目文件夹迁移三层修复**（ANC 两轮迁移坐实）：前端 key 重写+relocatedRoots 持久化映射（SSOT 回迁环守卫）+slug 目录 sidecar 扫描+活 tab 重对齐+跨项目唯一归属收敛；事务性钉死（失败零改动）。

## 四、宪法减法（tl2179 session_hub 开关退役+rx 档位整治合入）

- **tl2179 session_hub 开关退役**（宪法 D13 判据一转正，用户 20261211 拍板）：开关本体消亡+常开注册+九件从 use_capability 撤下（kind=tool 89→80）+deprecated 承接存量手写键+实验键下限 105→104+实验室 UI 行下线（lab-layout/experimentTiers/labLightKeys 随行退役）。
- **rx 实验室档位整治 WIP 合入**（tl1569 第4轮 dec-63c3c85b04a1e611，8 文件）：safetyCostControl 档位 optional→retired 随件落地（出包合并排障由 WIP 存档分支 wip-rx-lab-overhaul-20261211 正常合入收场）；fork-integrity 任务517 档位锚字面随换代更新（判例=档位整治类滚合必扫 experimentTiers 锚族）。

## 五、质量账

- 满载终验 171 ok+3 红确定性红已随 fix-fix149（7fa7c0d9f3）收口：GroupInspectCardSession 目录行形态/DirectoryOnlyGroups/ArgumentRecoveryProxyLayers 三红均非产品回归（tl2179 常开化 stub 场景卡挂载变化+shadow 组卡渲染器退役），定谳 file:line 见交付报告；逐笔合并点门禁全程（tsc-test-gate 拦 TS2367×3/TS2741×1 随件修）。
- **tl2179 三证纪律⑨第三形态判例**：回写补课声明滚合 sha 实为他件（tl2168）——防线=滚合声明前必跑 merge-base is-ancestor 本件 sha。
- **claims 虚胖判例**（见头部注）：出包链 ancestry gate EMPTY/ERROR 全拦实证防线有效；**claims 口径=只列基线后真 delta 支**。
- 预存红申报累计十四笔+tl1204 一行修（base 同红证据在案）zcode 自留收口。

## 六、装机验收清单（rx/用户）

1. 设置→关于：版本 `1.38.3-20261212-1040`（从 2350 直升无 breaking）
2. **repair 误伤**（tl2168）：调研员1 同场景（大会话在途工具+并发 load）不再挂死；崩溃残留照旧捏占位防丢
3. **tps 口径**（tl2177）：工具密集回合不再显示 3 万+ tokens/s；停止键即时反馈
4. **划选**（tl2144r3）：群聊/信件两面划选菜单弹出（**复测注明具体面**：hub 聊天视图 vs 群聊 tab）
5. **迁移**（tl2180）：项目文件夹迁移后分组归属保留+旧条目不复活+会话绑定跟随
6. **session_hub 退役**（tl2179）：九件内化为 session_hub action；实验键消亡+存量键 deprecated 提示；实验室 UI 无 session_hub 开关行
7. **安全**（tl2176）：CodeQL 9 项转 closed（下次 Release 扫描确认）
8. **rx 档位整治**（WIP 合入）：实验室档位面 safetyCostControl=retired 形态与 rx 自身预期一致（rx 自验收）

## 七、候拍板与包150 候排

- **包148 装机打回返修候下批**：tl2146 r2 时间戳重戳+tl2172 R1 可视化徽章（rx 分流在案）
- **tl2160 批2**+Excel 式内联编辑：批1 已随 148 装机 verified——候启动（纳入 149 后滚动批或 150 候裁）
- **tl2170 二期**：统一 tl2132R2/tl2169 两缓存层（叠层冗余候选）+digest 重算 40ms 残留顺路
- tl2116 挂载位置候拍板；信件弹窗 CopyButton 缺口+.channel-chat__menu 同机制缺口候下一笔
- 随件修清单十四笔+tl1204 一行修候收口

# FORK-1.38.3-20261212-1040（内部包）

包149：**装机反馈返修+读路径性能+安全加固包**——**CodeQL 9 项 open 告警清零**（tl2176）+**repair-on-load 误伤活回合根治**（tl2168 P1 用户线事故）+**GC↔desktop 历史同步增量化**（tl2163，payload gzip 降 93.3%/71.6%）+**读侧流式解码一期**（tl2169，重复 load 7.7×）+**流式 Markdown 长任务根除**（tl2158，1127ms longtask 物理消失）+**tps 口径归一**（tl2177）+**image-context 泄露面验证+防御补齐**（tl2155）+**会话视图位置打点**（tl2174 纯观测）+**MD 删除线误伤修复**（tl2175）+**session_hub 开关退役**（tl2179 宪法减法转正）+**自动化页类型徽章+优先级+筛选排序**（tl2172）+**项目文件夹迁移三层修复**（tl2180）+**划选三层拦截门返修**（tl2144r3 二报收口）。

<!-- claims: fix-tl2176,fix-tl2168,feat-tl2163,feat-tl2169,feat-tl2158,fix-tl2177,feat-tl2155,feat-tl2174,fix-tl2175,fix-tl2179,feat-tl2172,fix-tl2180,fix-tl2144r3,feat-tl2156,feat-tl2157,feat-tl2146 -->

> 内部包（非 Release）。基线 = 包148 装机版 `v1.38.3-20261211-2350`（build r8 tip `216306fe31` 系，已正式 Release 发布途中）。**任务号-分支名对照**：fix-tl2176=tl2176、fix-tl2168=tl2168、feat-tl2163=tl2163（GC 侧分支 feat-tl2163-history-delta 交 GC 线）、feat-tl2169=tl2169、feat-tl2158=tl2158、fix-tl2177=tl2177、feat-tl2155=tl2155、feat-tl2174=tl2174、fix-tl2175=fix-tl2175-md-single-tilde（rx 自改交付）、fix-tl2179=tl2179、feat-tl2172=tl2172+R1、fix-tl2180=tl2180、fix-tl2144r3=tl2144 r3、feat-tl2156=tl2156、feat-tl2157=tl2157、feat-tl2146=tl2146（时间戳补面，r2 时间戳重戳返修候下批——本包不含其返修）。

## 一、安全加固（tl2176，CodeQL 9 项 open 告警清零）

**go/path-injection×6**：agent 重放缓存/前缀缓存/事件日志读面 logPath 直接 DotDotCheck 形态守卫（tl1999/tl2021/tl2052 同 recipe——tl2169 旧 barrier 挂派生 key 不切断 sink taint 是被标机制根因，guard 改落 sink 上游同一数据流变量）+6 件穿越拼法对偶测试（校验拒绝折进既有回退全量路径，缓存正确性零变化）。
**go/allocation-size-overflow×1**：historyDelta historyChain make 显式钳制 500k 上界（可达输入 ≤400k 渲染历史上界远低于 cap 零行为变化）+超界对偶。
**js/incomplete-url-scheme-check×1**：tl2159 测试 href 断言对齐生产 markdownUrlTransform 白名单恒等判定。
静态论证=同形态先例告警号（#342/#348-351/#353-354）已 closed 收口，9 项转 closed 待下次 Release 扫描确认。

## 二、读路径与压缩根治（tl2168+tl2169+tl2120r3 前批，P1）

- **tl2168 repair-on-load 误伤活回合根治**（用户线事故）：**形态修正声明**——调研员1 给定「跳过捏造」方向被 control 契约钉实锤否决（活回合并发 load 必见 unknown 态占位=设计内形态，事故毒性在持久化不在视图）；v2=占位保留视图+持久化降级 view-only（normalizedViewOnly 字段+save 两道门：repairPending 豁免拔「占位上盘重写风暴」毒根/appendOnly 追加关闭）；崩溃残留路径逐字节零变化；tl2103 熔断不计数（设计性幂等≠不收敛）。观察期建议 watching 起算滚合日。
- **tl2169 读侧流式解码一期**（拍板 A）：**基线实锤比任务书假设更深**——schema-1 重放从不产出 state=双缓存结构性 100% 不命中；修=schema-1 读侧重放结果缓存+只增长续放 magpie 形态+镜像失效+512MiB/条 LRU4+一键回退。**重复 load 314ms→40ms（7.7×）、增长续放 313ms→47ms（6.7×）**。
- **tl2132R2 锁风暴复发返修**（观察期复发打回）：load 路径缓存真空另一面（P18-R1 图缓存永 miss 全价重放）——schema-1 前缀缓存+尾部增量重放+hasher O(1)+legacy-ids 死工清理（50-111ms/load→0）；包级甄别闭环（consolidate damaged-miss 修复+回归钉）。
- **tl2120r3 分段压缩三段根治**（拍板 A 全包，前批随 148 装机复核中）：L1 切分尺可加化（不可加性 schema 灌水 10×实锤=16 段乱排真根因，用户长度估计假说成立）+L2 携带面增量续接+L3 三级降级；2.3M=4-5 段 ladder。

## 三、性能与体验（tl2163+tl2158+tl2177+tl2174）

- **tl2163 GC↔desktop 历史同步增量化**（双仓）：哈希链游标对账+差量信封（reset 回退三路径非一刀切）+TURN_DONE/SSE 重连差量对账；**payload gzip 刷新/重开降 93.3%、追加一轮降 71.6%**。GC 侧分支交 GC 线。
- **tl2158 流式 Markdown 长任务根除**（issue #119）：P3=parse 移入现有 markdown worker——主线程零 micromark/normalizeMath，**1127ms longtask 物理消失**；latest-wins 节流；parity golden 74 背书逐字节一致。
- **tl2177 运行条 tps 口径归一**：分母=模型请求在途墙钟（修工具密集 turn 3 万+ tokens/s 失真）+停止键零延迟反馈+tooltip 三语双落位。

## 四、返修与治理（tl2144r3+tl2172+tl2179+tl2180+tl2175+tl2174+tl2155+tl2156/tl2157/tl2146 前）

- **tl2144r3 划选二报返修**：**三层独立拦截门定谳**（r2 修的 marker/扫描根全在门下游）——门A z 序恒定拦（工具条弹出但被 hub 面板盖住=「不弹」真身，提层 1303）+门B 信件弹窗 selector 缺口+门C selectionMenuGate 按功能拆门（拆功能非绕门）；同类收口 .context-menu。
- **tl2172**：自动化页类型徽章+优先级+筛选排序（schemaVersion 4→5）——**R1 返修（可视化徽章+缺徽章 bug）候下批**，本包含批1 交付。
- **tl2179 session_hub 开关退役**（宪法减法转正）：开关本体消亡+常开注册+九件从 use_capability 撤下（kind=tool 89→80）+deprecated 承接+实验键下限 105→104。
- **tl2180 项目文件夹迁移三层修复**（ANC 两轮迁移坐实）：前端 key 重写+relocatedRoots 持久化映射（SSOT 回迁环守卫）+slug 目录 sidecar 扫描+活 tab 重对齐+跨项目唯一归属收敛；事务性钉死（失败零改动）。
- **tl2175 MD 删除线 singleTilde 关闭**：时间区间 `2.0~28.3s` 误伤修复（rx 自改交付，用户令即时合并）。
- **tl2174 会话视图位置打点**（纯观测六族源标识，1s 合并+分钟上限；喂 tl2131/tl2017）。
- **tl2155 image-context 防御补齐**：泄露面验证（用户澄清方向证实：主显示路径不存在）+兜底面双侧注册表补齐；扫描器盲区判例（尾部 append 无尾缝字面量逃过 seam 扫描）。
- **tl2156 进度卡文案三点+tl2157 失败态接线+tl2146 时间戳补面**（前批随 148 装机；**tl2146 r2 时间戳重戳返修候下批**）。

## 五、质量账

- 满载终验读数见出包台账（跑动中回填）；逐笔合并点门禁全程（tsc-test-gate 拦 TS2367×3/TS2741×1 随件修）。
- **出包门判例账（包148 八轮）**：主仓 WIP 拦 integrity→干净 wt 绕行；漏滚 tl2172（ancestry 拦=checklist⑤ 防线）；任务327 三锚漂移；claims 分支名笔误；E1b 分支守卫→wt 顶名舞步。
- **tl2179 三证纪律⑨第三形态判例**：回写补课声明滚合 sha 实为他件（tl2168）——防线=滚合声明前必跑 merge-base is-ancestor 本件 sha。
- 预存红申报累计十四笔+tl1204 一行修（base 同红证据在案）zcode 自留收口。

## 六、装机验收清单（rx/用户）

1. 设置→关于：版本 `1.38.3-20261212-1040`（从 2350 直升无 breaking）
2. **repair 误伤**（tl2168）：调研员1 同场景（大会话在途工具+并发 load）不再挂死；崩溃残留照旧捏占位防丢
3. **读路径性能**（tl2169）：大会话重复 load 读数显著下降（7.7×）；增长续放不整段重读
4. **切 tab**（tl2132R2）：无 60s 超时；desktop.log 锁等待单次切 tab ≤2 条且 wait_ms<500
5. **分段压缩**（tl2120r3，前批装机复核中）：段数 4-5 ladder+时长<5min+切 tab 不作废
6. **流式渲染**（tl2158）：长回答流式无卡顿（longtask parse 帧消失）
7. **tps 口径**（tl2177）：工具密集回合不再显示 3 万+ tokens/s；停止键即时反馈
8. **GC 客户端**（tl2163）：进会话页/刷新流量显著下降；断线重连回退全量不丢数据
9. **划选**（tl2144r3）：群聊/信件两面划选菜单弹出（**复测注明具体面**：hub 聊天视图 vs 群聊 tab）
10. **迁移**（tl2180）：项目文件夹迁移后分组归属保留+旧条目不复活+会话绑定跟随
11. **徽章筛选**（tl2172）：自动化页类型徽章+优先级+筛选排序（R1 可视化徽章候下批）
12. **安全**（tl2176）：CodeQL 9 项转 closed（下次 Release 扫描确认）
13. **session_hub 退役**（tl2179）：九件内化为 session_hub action；实验键消亡+存量键 deprecated 提示
14. **注入块剥净+MD 删除线+导出**（tl2155/tl2175/tl2154 前批复核续）

## 七、候拍板与包150 候排

- **tl2160 批2**+第 14 项（Excel 式内联编辑）：批1 已随 148 装机 verified——候启动（纳入 149 滚动批或 150 候裁）
- **tl2170 二期**：统一 tl2132R2/tl2169 两缓存层（叠层冗余候选）+digest 重算 40ms 残留顺路
- tl2116 挂载位置候拍板；信件弹窗 CopyButton 缺口+.channel-chat__menu 同机制缺口候下一笔
- 随件修清单十四笔+tl1204 一行修候收口；tl2146 r2 时间戳重戳返修候派（下批）

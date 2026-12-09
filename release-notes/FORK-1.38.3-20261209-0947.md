# FORK-1.38.3-20261209-0947（内部包）

包146：**压缩体验与渲染一致性包**——**投影失效恢复根治**（tl2128 摘要书签锚定：侧车哈希失配不再全量回退，书签锚定重建零 LLM 钱[实测 billed 60 vs 全量 4907]+回退态 fold 只取增量[3.25M 全量重压路径死亡]+全量/局部摘要结构性判别）+**压缩过程体验**（tl2126 Q3 快照对账豁免 system-only 变更[memory 刷新不再整轮作废 16 段]+Q2 切 tab 恢复在压进度卡；tl2130 局部压缩起点 fail-closed 守护；tl2134 压缩卡标题状态机）+**决策模式注入恒驻**（tl2136 改 system prompt 尾恒注入——局部压缩吞注入块根治）+**技能徽章三面接入**（tl2124 steer/合并卡/imSource）+**长消息统一折叠**（tl2125 五套口径闭合）+**NAS 开发者通知+投票客户端**（tl2116）+**流式与渲染一致性**（tl2131 流式回弹根治/tl2135 深色表格底线感知补偿/tl2138 模型选择器纯模型名）+**遥测解析修复**（tl2123 699 丢失→0）+**跳底钮居中返修**（tl2109）。方法棘轮 2036→2038（tl2116 刚性+2 补记账）。

<!-- claims: feat-tl2128,feat-tl2126,feat-tl2124-badge,feat-tl2125,feat-tl2123,feat-tl2116-nas,feat-tl2127,fix-tl2120-unit-alignment,fix-tl2128-test-adaptation,feat-tl2131,feat-tl2130,feat-tl2134,feat-tl2137,feat-tl2135,feat-tl2136,fix-model-trigger-label -->

> 内部包（非 Release）。基线 = 包145 装机版构建点（fbc6f2e4e4 一带，装机版 v1.38.3-20261209-0000/0349 claims 已含 tl2099/2115/2116→2117/2117→2118/2120/2121/2122）。范围 16 支滚合（首八支+末批八支）+随件（tl2109 返修居中/reachability 登记棘轮 2038 补记账/出包 checklist ②④）。**任务号-分支名对照**：feat-tl2124-badge=tl2124、feat-tl2123=tl2123、feat-tl2116-nas=tl2116、feat-tl2127=tl2127、feat-tl2125=tl2125、feat-tl2126=tl2126、feat-tl2128=tl2128、fix-tl2120-unit-alignment=tl2120 返修随件（包145 已含滚合，包146 装机复测）、fix-tl2128-test-adaptation=tl2128 换代适配件、feat-tl2130=tl2130、feat-tl2131=tl2131、feat-tl2134=tl2134、feat-tl2137=tl2137、feat-tl2135=tl2135、feat-tl2136=tl2136、fix-model-trigger-label=tl2138（rx 自改交付）。

## 一、投影失效恢复根治（tl2128，P1 核心——新17 3.25M/941K 全价重算事故族闭环）

①**摘要书签锚定恢复投影**：侧车链式前缀哈希失配不再直接全量回退——扫侧车投影体找最新全量摘要书签（`<compaction-summary>` 标签闭合+内容完整校验须有全量锚）重建 sys+摘要链+canonical[C:]——只花本地拼装零 LLM 钱（**实测恢复后 billed=60 vs 全量 4907**）。**现场核实修正派单口径**：摘要在本仓唯一持久形态=侧车投影体（canonical 主记录不含摘要消息，新17 dump 510 条 0 包装实证）——恢复道扫侧车体语义不变落点更准。恢复道限 V4+ 侧车+kept-stale 不触发（最小爆炸半径）。
②**回退态 fold 只取增量 De**：visibleInputForFold 门（0<CoveredCount≤len+overflow/foreign 排除）——回退态压缩输入=最新全量摘要+其后消息，3.25M 全量重压路径死亡。
③**全量/局部摘要结构性判别**（拍板 a 先 b 后不双验）：a=kind 显式标记（full|range）直接认定；b=结构性判别（摘要前除 system/更旧摘要链无原文=全量）仅无 kind 存量走；formatSummaryMessage 加 kind 参数（3 生产点+58 夹具随件）；破坏即红去 a 去 b 各一。
登记偏差（测试钉+报告登记）：重建保留整条摘要链而非仅锚（ranges 笔记段覆盖保护）。sidecar 零变化（kind 自描述行不触 schema+SummaryHash 断言钉）。
**换代适配件已随包滚合**（fix-tl2128-test-adaptation）：三代投影 fail-closed 测试换代 4 件闭环（主夹具改恢复断言+无书签/残缺书签两变体迁移 fail-closed+两改名对齐新语义）。

## 二、压缩过程体验（tl2126，装机 B 组实测 Q2/Q3）

- **Q3 stale 快照口径（核心）**：压缩 16 段分钟级窗口期间 memory/system prompt 刷新→快照判定过宽→整轮作废。**选型①快照对账豁免 system-only 变更**（量级依据：对齐既有「system 变更≠对话变更」语义零新机制/同包 3 函数 vs 跨包新并发原语/refresh 立即生效 vs 分钟级延迟）；单源核心 prefixMatchesIgnoringLeadingSystems（投影函数薄包装行为零变化）+version 退役内容 hash 权威（same-version tamper 仍 fail closed）；中间态裸对账禁用。**验收：压缩期间注入 memory refresh 不作废+破坏即红双面实锤+刷新内容照常进系统提示**。
- **Q2 进度卡切 tab 丢失**：tl1657 机制三缺口（switchTab 不跑 reconcile/合成丢进度/wire 缺 Segments）——不新造 store，切 tab 回来恢复在压状态与段进度悬浮卡（31 断言绿）。

## 三、局部压缩守护与标题状态机（tl2130+tl2134，定稿口径版）

- **tl2130 局部压缩起点守护**（用户拍板推翻「顶线保链」旧方向后定稿——T5-合法：顶线/紧急全量吞整链是要的行为）：compactRangesFoldLocked 在 segStart 之后加 fail-closed 守护——视图存在摘要包装文本（双标签俱全）而 isCompactionSummary 不认（=segStart 停在更老锚或起点不可信）→decline 拒因带出（summary-recognition-failure），不再静默错位折叠；检查域=最新已认锚之后区间，顶线/紧急全量整链重组一根手指未动。sidecar 零变化，+35 行两文件。
- **tl2134 压缩卡标题状态机**（用户拍板三候选「作废机制不动」最小方案）：压缩 Done 但段仍有在飞工作（压缩后思考续流/投影未切）→标题显「压缩中」（复用现成键三语齐），完成态沉降「上下文已压缩」现状；选卡改读段内最后一张压缩卡（tl1648 终局留痕不再遮蔽同段 pending 轮次）；fold/投影机制零改动，预览面/水合卡逐字节不变。

## 四、决策模式注入恒驻（tl2136，方案 B 三点拍板）

决策模式注入块从消息尾状态机注入改 **system prompt 尾段恒注入**（skills 后通讯录段前；boot 主路径+memoryReload 两重组点一致追加）：①**局部压缩只动消息区、system 天然免疫——「局部压缩吞注入块」根治**；②删整套 arm/CAS 消费状态机（恒注入无双份过渡），恒一份 1KB 零历史累积；③旧对话一次全量压缩后自然可用（块不进 boot 闭包旧底稿，重组从权威源现读+幂等剥离防重复）。golden system_prompt.txt 一次性更新，两实验室开关保留原样。

## 五、技能徽章三面接入（tl2124，用户拍板「三面都应该有」）

steer 面（SteerGuidanceBody 接 InvocationRichText 覆盖实时气泡/723 展开/unapplied_steer 三分支）+合并消息卡展开分段+imSource 跨会话消息（Message.tsx:268 清空改 undefined——blame 定谳原清空=旧配对器误判守卫非防重复渲染设计）。数据面定谳：steer/合并面无结构化 invocations→统一 metadata 白名单 leading-slash fallback（未登记名纯文本禁硬造）。三面红绿 36/36+tl1947/tl2108/golden/task258/task758/task811 回归 15 套全绿。

## 六、长消息统一折叠（tl2125，用户拍板通用口径）

折叠原语统一=shouldFoldLongMessage 比较原语单一真相源+分档阈值（摘要条轨底门 14 行任意来源常开/collab 面 705 开关 8 行早折叠档保留/clamp 轨 14 行用户行+steer 气泡+unapplied notice 新接/合并轨解析命中默认折叠）——**五套口径与四个永不折叠面全部闭合**（rx Q4 到达态 F 组 MutationObserver 逐批观测实证挂载即折叠无全文帧/collab 回信携合并体形态补轨）；57/57 全轨+破坏即红六轮实证；随件修 2 预存红。

## 七、NAS 开发者通知+投票客户端（tl2116）

随机轮询（启动 [0,1h) 随机延迟+每 3h 随机时刻，禁启动同步拉取破即红）+通知 uuid 已读去重持久化+动作闭集白名单（open_url/open_webview/set_setting）+投票 UI 改票合并往返+public_ip 自报（6h TTL 低频缓存失败降级）。默认关实验键（豁免表登记+档位候 rx）+D14 纯域包 devnotify+单一委托壳（方法棘轮 2038）+NAS 不可达静默降级。面板已就绪（挂载入口候 rx 拍板 UI 准则 9）。

## 八、流式与渲染一致性（tl2131+tl2135+tl2138）

- **tl2131 流式输出向上回弹根治**：correctAnchor 尾步仅对 tail-sync 装阅读态贴底门（四腿见证：测得在底/tl1776 floor/tl1776c smooth-transit/writer 送达位——全不中=读者已离底拒写零位移）；豁免 composer-resize/display-change 宽度族；副产物修复 writer.attach 同代重挂不再清账。阅读态零位移实测（修前被拽 +91px 回弹复现→修复后纹丝不动）。
- **tl2135 深色主题 Markdown 表格末行底线感知补偿**（定谳=非结构性缺失，像素扫描实锤暗档格线亮度差仅 ~24 灰阶被读成缺失）：dark 上下文表格边框升用 --border-2 强边框 token（forced+auto 双分支），深色亮度差 24→48，浅色逐字节不回归；破即红三通道红证实证。
- **tl2138 模型选择器 trigger 恒显纯模型名**（rx 自改交付，用户两连拍板「只显示模型名」）：删同名多连接 provider 前缀（原 tl1925 C3 消歧设计推翻），消歧由 hover tooltip+下拉分组头承载；tooltip/aria-label/下拉分组头全名面零改动。

## 九、修复与随件

- **tl2123**：ReportTabSwitchTiming 遥测解析 699 丢失→0/699（双端各半：前端 roundPhaseMs 取整+Go float64 normalize[NaN/Inf/负值/溢出防护]；tl2122 三信号同款风险实锤已修+97 整型方法全量扫描无第三处）。
- **tl2109 返修**：跳底钮水平居中（右下贴边→margin auto，单聊视图共用生效）。
- **tl2137 测试隔离根治**（纯测试件）：SessionEventLogZst/TranscriptZst 并发物化断言去时序化（Windows 文件竞争 flaky——tl2110 同族竞速断言用例缺陷定性，断言钉机制不变量[非 rename 错误/.damaged 旁移/终态∉payload 集硬红]，败者 *os.LinkError 精确判定显式计数不静默）；满载三进程 3/3 ok+注入固定共享 tmp 红证 10/10 稳定红。
- **随件**：reachability-baseline 登记 tl2116 待挂载组件两文件+DevNotificationsPanel 12 类基础样式（类契约抓漏）+tl2116 wailsjs regen+tl2116 PendingVotes manifest 补登（满载门禁实锤预存欠账）。

## 十、质量账

- 满载统一终验（最终 tip 根模块全量，**预存红清零口径**）：首跑 170 ok+2 FAIL 包当日清零——①config `TestExperimentalKeysAllRegisteredInLedgers`：tl2116 `experimental_dev_notifications` 键漏登记三表（宪法 IV 自产欠账）→labNonFeatureKeys 豁免登记（档位候 rx 先例=tl2122 beacon）；②agent canonical symlink 两用例满载 flaky→定谳=tl1526 降级引擎×上游严格断言的 fork 自产耦合（一次 250ms 预算超时武装 30s 快败窗→窗内 cache miss 降级放行未解析路径，fresh_walks_total=0 实锤），修=导出测试缝 WidenCanonicalResolutionForTest（照 shell_testhook 先例，扫窗+放宽预算 restore 保持断言严格）——复跑读数见出包台账。
- 方法棘轮 2033→2038（tl2116 刚性+2 补记账；tl2119 +3 已随包145 记账口径沿革）；integrity 873/873 全程绿；bundle 十口径 PASS（含 tl2115 降线新基线）。

## 十一、装机验收清单（rx/用户）

1. 设置→关于：版本 `1.38.3-<BUILD_TS>`（从 20261209-0349 直升无 breaking）
2. **投影恢复**：曾「投影失效回退全量」的会话重开→书签锚定恢复（不再全量重算）；压缩失败重试不再丢全部进度
3. **压缩过程**：压缩期间收消息/切 tab 不再整轮作废；切 tab 回来进度卡恢复；分段数沿档位递增（tl2120 修复装机实证——2.2M≈4-5 段沿 125K→250K→500K→750K）；压缩后思考续流期间压缩卡显「压缩中」→沉降回「已压缩」（tl2134）
4. **决策模式注入**：新会话即时可用；旧对话一次全量压缩后可用；局部压缩后注入块仍在（tl2136）
5. **技能徽章**：steer 注入/合并消息/跨会话转发中的技能指令显示徽章（三面）；用户消息行回归
6. **长消息折叠**：任意来源长消息可折叠/展开（用户/协作/合并/steer/imSource 全轨）；到达即折叠（无全文帧）
7. **NAS 通知+投票**（默认关，实验档位 rx 定）：通知到达展示+已读去重+投票改票；设置页「装机统计」文案字段如实含 IP 明示
8. **流式与渲染**：长回答流式滚动阅读态不再向上回弹；深色主题 Markdown 表格末行底线可见；模型选择器 trigger 纯模型名（hover 见全名）
9. **遥测**：启动计时遥测恢复（不再 699 条/周期全丢）；跳底钮水平居中；导出日志后台打包回归

## 十二、候拍板与包147 候排

- P1 剩余波3：ProjectTree/ChannelChatPanel 虚拟化+实验室空卡清理+@modified 过滤（候 tl2122 遥测满 2 周数据驱动——观察期至 20261223）
- ReportTabSwitchTiming 解析修复（tl2123 已滚）装机复测；tl2011-2013 搁置候裁；泄漏条目清理 B→A 候批（tl2127 报告）；tl2116 面板挂载入口（UI 准则 9）+实验档位 rx 定；tl2137 遗留观察=ensure 对 rename 类错误不上重试（候观察不代立）

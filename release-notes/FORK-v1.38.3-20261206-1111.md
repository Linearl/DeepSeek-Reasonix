# FORK-v1.38.3-20261206-1111（内部包）

包141：**实验室设置页整改两批+撤开关三面**（本包最大用户可见面）+ **分包重构 C 批收官**（四包落地 4/4）+ **manifest 门禁规约化**（行号锚退役）+ CodeQL 三条 + 独立修复族十二支。分包主链 D/E/F1/G+tl2026 后置包142（用户 20261206 拍板「先出包，剩余任务随包142」）。

<!-- claims: feat-tl2035,feat-tl2032,feat-tl2033,feat-tl2031,feat-tl2022,feat-tl2024-impl,feat-tl2024,feat-tl2037,feat-tl2038,feat-tl2039,feat-tl2040,feat-tl2042,feat-tl2036,feat-tl2041,feat-tl2043,feat-tl2044,feat-tl2045,feat-tl2048,feat-tl2051,feat-tl2052,feat-tl2053,feat-tl2054,feat-tl2050,feat-tl2010e,feat-tl2010f,feat-tl2046,feat-tl2047,feat-tl2049 -->

> 内部包（非 Release）。基线 = 包140 前置构建点 `b8700f7b53`（0909 staged）。tl2011（D 批 session 77 文件）/tl2012（E 批 remote 38 文件）在飞随包142。

## 一、实验室设置页整改（用户 8+8 截图逐条指派）

- **tl2039 一批八项**（纯布局/徽章，零行为）：压缩说明行退役+主动压缩带头卡+缓存调优卡+乐观并行卡+四处徽章升推荐+pinnedIndex 升推荐（Go 渲染表同步翻档）；562 双登记 yaml≡default 卡灯一致性零变化。
- **tl2053 二批**：A 类四条（工具表横幅 5 并 1+生效类去重/会话监控+性能监控合「监控」卡/更新 5 项一卡三组/标签页管理收拢「标签栏」「侧栏」两卡）；B 类三条（宪法 D13 稳定功能强制常开，删 false 分支）：**子代理页三开关恒开**（详情双态删保底/进度吞吐恒显）、**输入与选区页移除+两能力恒开**（草稿恒持久化——「存储异常自动降级纯内存」保底保留、选区快捷操作恒开）、**会话图墙恒开**（工作流三卡不动）。旧配置值忽略（deprecated WARN 承接）。
- **tl2054 lifecycleNoiseGate 崩溃噪音门整体移除**（Task 377 退役，用户拍板删除档；847 修法①③独立保留零改动）。
- **tl2050 CSS 域 harness 修复**：styles.css 疑似不平衡花括号致对账 harness 产生 492KB 合成块——mode-css-split 收口。
- **随件：rangesCompact「主动局部压缩」徽章升推荐**（用户拍板；Go render.go+experimentTiers+lab-layout 三侧同步；仅展示档位，开关默认关与运行时门禁不变）+ 562 双棘轮随 tl2054 退役实测校正（Go 表 68→67/合并卡成员 64→63）。
- **装机提示**：实验室页更干净——撤掉的开关都是「本来就建议开着」的项，现在恒开；「主动局部压缩」显示为推荐档（仍默认关）。

## 二、分包重构 C 批收官（内部质量，四包落地）

- **tl2010e+tl2010f（tl2055）tabcore 收口**：43 方法 AST 改写完成——**四包落地 4/4**（procutil/appstate/appruntime/tabcore）、main 违例 0、tabcore 80 方法、29 降级函数纯度复扫 0 可回位（拍板①纯类型包形态实锤稳定）；D/E 导出面快照（65 类型/95 函数/70 方法/36 var）随树为包142 消费基线。
- **tl2043 slop 审计 P1 批 0-3**：四批累计**净删 15,134 行**（177 触点文件）；不可达树 103→23 文件（删 80，余 23=批4 剩余 19+必保 4）；批2 漏网 2 测试由 tsc-test-gate 兜底抓获整删（词级清单人工过目必漏/gate 兜底必要层）。批4 剩余面+批F 基线退役随包142。
- **tl2041 实验开关清理批**：真死键 3 删+墓碑 6 删+trace_as_state 迁移写实+三表 owner 列（74+21+20 条目）+gate 缺 owner 即红+负例；计数实测 122→112 occurrences/111→103 unique。
- **tl2049 manifest tl1652 门禁规约化**：**行号锚退役改符号锚**（file+Type.field）——六轮「行号漂移→随件重钉」churn（20261124/包136~139/包141）形态级终结，行号漂移不再红（字段增删/改名照旧红，门禁语义不变）；扫描器 Pass 2（ast.Inspect 全文件）补匿名/局部结构体盲区 3 处，登记 285→289；七锚欠账定性修正=行号保鲜欠账非未登记。
- **tl2042 投影重建状态保全**：测试 1 复现实锤刷额度漏洞真实存在（重建落全新 state 不带 Recall+Generation++）——FoldAnchor=covered prefix hash 绑定+inheritRecallLedger 三处单一源，每代新额度设计不动守卫钉死；B 段 fold_ranges_degraded episode 内去重不误报；sidecar 零 schema bump。

## 三、安全与观测（CodeQL 三条）

- **tl2051 #352 go/clear-text-logging**：autonomous_update 链 slog session 字段脱敏——sessionLogPrefix（sha256 前 8 hex）复用零新机制，A 层 restart 链 11 处续接（resume 7+restart_update 3+update_restart_marker 1）；TestRestartChainSessionLogsRedactCallerSession 破坏即红。
- **tl2052 #353/#354 go/path-injection**：session_checkpoint_drift.go 检测器入 DotDot barrier 双守卫（tl1999/tl2021 同款修法）。

## 四、独立修复与体验（十二支）

- **tl2022 朗读 TTS 无声**：开关切换无声需重启——系统链无看门狗 speaking 卡死 toggle 死锁+mimo cancelled 分支泄漏 ABCD 四项修复（看门狗按「引擎事件活性+utterance 长度放宽」非固定 15s，防 200 字长读被掐）。
- **tl2024impl checkpoint 漂移检测**（方案 A，用户拍板②）：读侧三门（快拒+digest+mtime）+横幅提示+实验室存储组独立卡（默认关深链可用）+boot 原子门免重启；写路径零触碰。
- **tl2035 侧栏长文本粘贴块默认折叠**（≥8 行同源阈值，对齐跨会话消息原则）。
- **tl2032/tl2033 悬浮卡两件**：项目行 hover 显示路径（用户段脱敏）/会话数/最近活跃；对话行显示上下文长度（.jsonl.meta 基线口径零新增写路径；无实测答 nil 不拿 0 冒充）。
- **tl2031 输入框工具栏收起态隐藏 tok/s 徽标**（展开态保留，布局零破坏）。
- **tl2036 高级压缩行为基座**：实验室冷前抢压改回原模型 lane+未配压缩模型时右键 fallback 用对话模型（门口拒绝退役+显示门拆分）。
- **tl2037 高级压缩 UI 纯文案**：两折叠改名「高级运行设置 - 冷压缩/- 子代理」三语（同名点错防呆）。
- **tl2038 Global 视图一键压缩冷对话**：批量并发 ≤5 硬钳+波间 30s+环境变量逃生口+逐波 start-done 日志+单失败不断批；50 冷会话实测 10 波×5。
- **tl2040 实验室/设置打开慢长尾治理**：消费同帧提交 flushSync+settingsLoadTimeline 五时刻双时钟+longtask 环形观测器+verdictHint（覆盖率分档归因）。
- **tl2044 子代理中断保底**：最后 N 条工具活动摘要补读口+孤儿对账写中断终笔+gate 放宽。
- **tl2045 回合尾部时序修复**。
- **tl2046 append-only 大文件读协调前缀版本锚**：超采样上限文件以头部 4KB sha256+size 组 Identity——events.jsonl 类运行日志分页续读可界定版本；头部改写/size 缩小仍拦（拦截语义不弱化）。
- **tl2047 任务面板**：0 命中显示空表格（表头+空表体，删文字说明行）+搜索支持编号匹配（编号精确命中+标题含数字串双通道）。
- **tl2048 desktop 预存红四件**：effort 措辞漂移/beacon 断言脱节/diet 陈旧钉/project-tree 顺序性闪红。

## 五、随件与门禁

- integrity 锚换代三笔（tl2043 围栏删件欠账收账：任务245 composition 侧退役/任务401 SidebarRegion 渲染点退役/任务546 挂载点迁 App.tsx——860/860）；manifest 合成 289 条（tabcore 迁移 9 条换位+HookFlushDisplay 新增）；三语 locale 双写 TS1117 随件（姊妹件并集解）；theme 三测试 Middleware 跟改。
- 出包前置电池十阶段全绿实录：双模块 build/vet+integrity 860/860+manifest 门禁+config 40.4s+agent 包全量 473.7s+builtin 230.7s+desktop 定向+tabcore+tsc gate clean+task562 46/46+tl2047 harness 18/18。

## 已知事项

- 分包主链 D/E/F1/G+tl2026（方法棘轮）后置**包142**（用户 20261206 拍板）；tl2043 批4 剩余面（19 文件 1529 行）+批F 基线退役随包142。
- 预存红沿用：transcriptKernel writeAndFinish=5 / remote-project-tree Go 锚 / tl1450 chunk prefetch / TestConnectionReuseBaseline（tl1327 域） / desktop 包级满载偶发 flake（定向复跑双绿定性）。
- 内部包无 breaking；实验室撤开关面旧配置值忽略（deprecated WARN 承接）；「主动局部压缩」档位展示升推荐但默认仍关（压缩路径逐字节一致铁律不变）。

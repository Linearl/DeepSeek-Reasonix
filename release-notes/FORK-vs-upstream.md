# Fork 与上游差异台账（FORK-vs-upstream）

> **维护规则**：每个 fork 版本一张表，列出相较上游的全部改进点；若某改进**已被上游吸收**，在"上游吸收状态"列注明（吸收版本/PR），避免重复维护或误判仍为 fork 独有。
> 新版本发布时：在台账**追加新表**，并在该版 release note 中引用本文件（`release-fork.yml` 模板已内置此要求）。
> 数据源：各版 `FORK-vX.Y.Z.md` release notes、上游 release 页（esengine/DeepSeek-Reasonix）、PR/issue 台账。
> **实验化评估**：哪些魔改适合做成实验特性、哪些不适合、开关怎么命名，见 [`FORK-features-experiment-assessment.md`](FORK-features-experiment-assessment.md)（任务 98，2026-09-13；2026-09-15 随 README 的 fork 说明传入仓库，此后以仓库版本为准）。

---

## v1.38.3-20261217-2330（2026-12-17 发版，覆盖 12-10 → 12-17；内容=包159 20261217-2030 + tl2296 波2/波3 随滚；上游仍为 1.38.3 基线）

| 改进点 | 来源 | 上游吸收状态 |
|---|---|---|
| CodeQL path-injection 批量治理波1-3：agent 域 151 条/desktop 域 152 条/control+checkpoint+memory 域 62 条=365 条 alert 对应 235 函数入口 DotDotCheck barrier（100 文件，taintentry 登记 246）；波4 推进中 | tl2296 w1-w3 | fork 独有 |
| CodeQL reflected-xss 单点修复（writeJSONStatus 走 Marshal+兜底 coded 体；防御纵深非可利用漏洞） | tl2297 | fork 独有 |
| Dependabot 4 PR 全合：Vite 8.4.2（critical 四处锁全≥修复版）/Wails 2.17.2 等；mvdan/sh 回退 3.14.1 规避上游 3.15 确定性回归 | tl2298 | fork 独有 |
| tab 滚动位置按 tab 记忆恢复（未贴底切回停留原位，切面伪影不再误当读者意图） | tl2287r2 | fork 独有 |
| 网关 502 状态分裂根治：running 态探活收敛+dial 失败同步 respawn+GET/HEAD 重发一次 | tl2300 | fork 独有 |
| 任务面板返修两件：新建任务弹窗四点（空白根因+领域下拉+优先级徽章+状态三态）/统计饼图四点（150px+图例联动 hover） | tl2292/tl2281r1 | fork 独有 |
| 评审五条小修：信箱清空全库口径/ask 超时恢复默认/窄栏单列/表头防断行/命令面板三修 | tl2302 | fork 独有 |
| 其他：预存红清零（updater 族 RECOVERED）/视觉门 golden 基线刷新 7 张/TS 架构门 strict 清零（241 Go 包+977 TS 文件） | tl2295/tl2294/tl2286 | fork 独有 |

## v1.38.3-20261217-1035（2026-12-17 出包，包158，基线包157；上游仍为 1.38.3 基线）

| 改进点 | 来源 | 上游吸收状态 |
|---|---|---|
| GC 桌面代理模式收官：审批/回答透传三端点（approve/deny/answer+requestId 幂等+鉴权矩阵扩展+409 诚实错误码）——GC 从「只看」到「可操作」 | tl2222 阶段3 | fork 独有 |
| 分组树显示治本四件：Group 键恒在+/tabs 补 group+归组同步写 organization 治本+扫码连接地址三合一（下拉/管理面/地址簿） | tl2266/tl2265/tl2293/tl2205 | fork 独有 |
| 消息日期分隔条（今天/昨天/绝对日期；虚拟列表不漂移） | tl2272 | fork 独有 |
| tab 切换滚底修复（瞬时定位状态机）+贴底回弹根治（五波复发族终结：近底停驻真空带） | tl2287/tl2131 | fork 独有 |
| @ 会话指针引用（sessions: 指针+通讯录二级面板+chip 可移除去重；只传指针不注入内容） | tl2173 | fork 独有 |
| 工具面聚合：lsp 四合一/channel 七合一/rename 三合一，工具数 100→89（旧名弃用别名过渡） | tl2178 | fork 独有 |
| 桌面 UI 六件：统一 toast/通知层+任务面板统计图（条形↔饼图）+信件页可搜索 combobox+接管横幅 in-flow 化+自动保存 stale 静默让位+reduced-motion 门补强 | tl2274/tl2281/tl2232/tl2189/tl2191/tl2273 | fork 独有 |
| 其他：events 老化转正自动归档/崩溃上报端点门控默认停发（死域）/死码清理批（179 垫片+影子账户）/repolint 进程枚举三锚/CLI 架构文档 | tl2279/tl2262/tl2261/tl2278/tl2282 | fork 独有 |

## v1.38.3-20261216-1530（2026-12-16 出包，包157，基线包156；上游仍为 1.38.3 基线）

| 改进点 | 来源 | 上游吸收状态 |
|---|---|---|
| 远程大目录断连根治 R8/R9：heal 门有界退避重建（4 次封顶零风暴）+尾斜杠等价形态透明自愈（NAS 换盘后服务端只认带尾斜杠路径） | tl2188r8/r9 | fork 独有 |
| GC Global 收件箱发送端点补齐（POST /p/global/inbox/items，发消息不再 501） | tl2264 | fork 独有 |
| 上下文读数按会话版本号缓存：长会话基准（8000 条）67.4ms→71.4µs（≈944×） | tl2255 | fork 独有 |
| 进程树轮询降频：10Hz 全系统快照→500ms 轻枚举，实测单核 85.5%→4.68%（18-21×） | tl2258 | fork 独有 |
| 持久消息 id 下沉数据层（双绘/漏渲染族从启发式堆叠转身份驱动；sidecar 零口径变化） | tl2256 | fork 独有 |
| 计划内退出登记表：崩溃判定唯一化只认「无登记的消亡」，误报族 5 件（tl847/873/876/1002/1530）收编 | tl2259 | fork 独有 |
| 图片附件 50MiB 预算闸：粘贴/截图/拖拽等 10 条桥路全过闸+三语提示+存量超限诚实注记 | tl2277 | fork 独有 |
| 其他：投影写口对账断言（只观测）+持久投递编号统一恢复对账 | tl2257/tl2260 | fork 独有 |

## v1.38.3-20261216-0820（2026-12-16 出包，包156，基线包155；上游仍为 1.38.3 基线）

| 改进点 | 来源 | 上游吸收状态 |
|---|---|---|
| 桌面代理模式 rx 端点六项（远程打字机一期）：看/开/关标签页+读内容流+打字注入+取消（三级停止继承；来源标记/不抢焦点/只关遥控空闲页全带测试锁） | tl2222 | fork 独有 |
| 压缩双缺陷根治：失败候选预览即时回滚（「消息显示两遍」止步）+必拒候选事前拦截（每 10 分钟白烧摘要请求止步） | tl2216r2 | fork 独有 |
| 工具可靠性三修：编辑证据门全文授权+MCP 断线后台退避重连+YOLO 默认恢复错位修复 | tl2250/tl2246/tl2245 | fork 独有 |
| 任务面板批2 七项：h1-h3 目录跳转/面板内新建/CSV 导出（BOM）/watching 徽章/状态与优先级 Excel 式内联编辑等 | tl2160 | fork 独有 |
| 虚拟项目桌面标签下发补齐（GC 列表 desktopLabel 0/96 全空修复） | tl2217 C-6 | fork 独有 |
| 其他：heap dump 滚留条数可配置（1-180）/删除回执明示「已移入系统回收站」/跳转条预览卡 300px+agent 段/一键分析命名修正 | tl2164/tl2184/tl2251/tl2182 | fork 独有 |

## v1.38.3-20261216-0214（2026-12-16 出包，包155，基线包154 20261215-0618；上游仍为 1.38.3 基线）

| 改进点 | 来源 | 上游吸收状态 |
|---|---|---|
| 远程文件浏览 EOF 根治 R7：DirPager 分页器接判活自愈口（陈旧连接先治愈再开通道）+回退「目录 30 秒冷却」误伤防御 | tl2188r7 | fork 独有 |
| 启动状态恢复竞态根治（恢复意图一次性装载+localStorage 镜像通道退役单一真相源） | tl2238 | fork 独有 |
| 冷缓存重启零复扫：压缩决策备忘持久化，重启首轮 parked 74-80→0-3（单轮最长 406 秒消除） | tl2239 | fork 独有 |
| GC 手机协作三件：会话列表桌面标签字段+虚拟项目四端点（浏览 Global 不再 501）+spawn 冷启动预算 30s→120s/死进程秒级判活 | tl2217/tl2244/tl2240 | fork 独有 |
| 弹窗限高系统化（85vh+内容滚动+操作条钉底）+项目树对比度分层（14 主题档 AA） | tl2248/tl2249 | fork 独有 |
| 信件页三件：未读计数快照化+列表索引缓存 266.9ms→8.7ms（31×）+下拉修复 | tl2231-33 | fork 独有 |
| @D:\ 输入下拉：盘根路径不再误判裸名搜索，正常弹目录候选 | tl2214r2b | fork 独有 |
| 其他：预存红清零/合并点门禁复跑（desktop 3621 测试五段全量跑通）/桌面代理模式阶段1 调研 | tl2234/tl2253/tl2221 | fork 独有 |

## v1.38.3-20261215-0618（2026-12-15 出包，基线包153 20261214-1230；上游仍为 1.38.3 基线）

| 改进点 | 来源 | 上游吸收状态 |
|---|---|---|
| 大目录策略面根治：ReadDir 分页/流式（DirPager 自有 wire 子集）+指数退避熔断（135 轮风暴双封死）——服务端真凶定谳后客户端策略面唯一有效防御 | tl2188r5/包154 | fork 独有 |
| 渲染层机制统一修复：投递活性对账（五站两端 seq×cursor 三表周期对账 pull 自愈）+四门洞辅修——漏/重复/顺序/流式共用一条机制根治 | tl2216/包154 | fork 独有 |
| @D:\ 外部绝对路径目录列表（形状闸+≤100 帽） | tl2214r2/包154 | fork 独有 |
| 网关访问日志（device-id+503 文案+spawn 三态事件行） | tl2219/包154 | fork 独有 |
| 网关 /events 501+语义体（止 GC 旧版 3s 重连循环） | tl2220/包154 | fork 独有 |
| 启动激活竞态本体根治（激活 tab 双真相源单一化） | 153 候注号/包154 | fork 独有 |
| tl1204 守卫口径校准（writeAndFinish 外部直写点判环） | 153 候注号/包154 | fork 独有 |
| MiniMax/GLM 价目表 8 条（元/百万 tokens CNY） | tl2224/包154 | fork 独有 |
| 前端测试面四批销账 87 件+批5 甄别必修 0（flake 放行 7+预存 rot 候下批 4） | rot154/包154 | fork 独有 |
| GC 线三笔线性链（分组下发/缓存/缺口补丁）+GC 端消费配对 | tl2225/2228/包154 | fork 独有 |

## v1.38.3-20261214-1230（2026-12-14 出包，基线包152 20261214-0300；上游仍为 1.38.3 基线）

| 改进点 | 来源 | 上游吸收状态 |
|---|---|---|
| GC 经网关冷启动 503 竞态 singleflight（Open 同项目并发排队共享 leader 结果，不引新依赖） | tl2211/包153 | fork 独有 |
| GC 虚拟项目会话数据面接通（目录错位定谳+静默空成功退役+错误通道契约） | tl2212/包153 | fork 独有 |
| config deprecated key 告警进程级每键限频（滚动窗刷屏治理） | tl2213/包153 | fork 独有 |
| 大目录渲染堆叠返修（directDomUpdates 缺失定谳+18 枚行布局几何互斥哨兵） | tl2199r2/包153 | fork 独有 |
| 跨项目 @ 引用 v2：外部绝对路径注入本回合+坏路径两类 coded warn 三语提示+提示可见性升级（LevelWarn 出折叠区） | tl2214/包153 | fork 独有 |

## v1.38.3-20261214-0300（2026-12-14 出包，基线包151 20261213-0230；上游仍为 1.38.3 基线）

| 改进点 | 来源 | 上游吸收状态 |
|---|---|---|
| 大目录远程浏览三连修：SFTP 传输韧性（symlink 串行 Stat 删除+列目录超时 10s→2min+取消/超时交付已收前缀不整丢） | tl2188r3/包152 | fork 独有 |
| 大目录渲染分层：RemotePanel 虚拟化接线（12K 条目挂载 30 行）+分块渐进上屏（400 条/块+进度条）+缓存手动刷新出口 | tl2199/包152 | fork 独有 |
| 缓存命中路径 9.2× 提速（hasherState O(1) 摘要恢复接线；分配次数降 88.6×）+R2 影子缓存写读一致化（默认零成本） | tl2170/包152 | fork 独有 |
| 缓存命中率观测面：每次 load 恰一行 `cache: load` 打点（hit/miss+失效原因封闭枚举，desktop.log 可 grep） | tl2200/包152 | fork 独有 |
| 消息重复渲染复发根治：孪生折叠加序列增长在场证据门+四调用点收口+user 行丢弃埋点 | tl1902/包152 | fork 独有 |
| 跨项目 @ 引用诚实提示：未命中 token 含绝对路径信号时 turn 路径明确提示（防误报形态限定） | tl2208/包152 | fork 独有 |
| CodeQL #370（allocation-size-overflow）真修：钳制式换 10-05 批成功形态+go/parser 形态对偶哨兵，实测转 fixed | tl2207/包152 | fork 独有 |
| 测试健康度治理：预存红台账两门（fail-closed）+desktop-test 接裁决器+僵尸测试退役三件 | tl2206/包152 | fork 独有 |
| 静态左移四门：污点入口屏障/make 尺寸算术登记/CodeQL open 告警对账（fail-closed）/测试文件单协议黑名单 | tl2210/包152 | fork 独有 |

## v1.38.3-20261210-2336（2026-12-10 发版，覆盖 11-29 → 12-10；上游仍为 1.38.3 基线）

| 改进点 | 来源 | 上游吸收状态 |
|---|---|---|
| 局部压缩（ranges 链保真）：只压上一摘要之后的新增内容，前摘要段保留，上下文水位大幅回落；缺口 gap fold 回合尾勤快低水位 | tl2130/包146 | fork 独有 |
| 分段压缩 ladder 根治：sizes 公式 tokens/bytes 单位错位修复+digest ceiling 口径统一+封顶挂钩窗口——2.3M 实测 16 段→5 段递增可辨；fragment 截断对等重试+独立基底 | tl2120r2/包147 | fork 独有 |
| 摘要书签锚定恢复：投影哈希失配不再全量回退（实测重建代价 billed 60 vs 全价 4907），回退态 fold 只取增量；全量/局部摘要结构性判别 | tl2128/包146 | fork 独有 |
| 摘要持久化权威迁移（canonical 主记录权威/侧车降级缓存）——**随包148**，本表先记不入本包 | tl2152 | fork 独有 |
| 首屏包体 gzip 730.7→487.4 KiB（-33%）：Popover 击穿点抽离+dev mock 拆出+懒词典+非首屏懒加载 | tl2117/包145 | fork 独有 |
| 远程文件浏览：SFTP 双栏树+富只读预览，零新前端依赖+路径守卫+32MiB LRU | tl2119/包145 | fork 独有 |
| 三面板虚拟化：挂载行 600→14-25（-95~-97%），FPS 5→30-57 | tl2121/包145 | fork 独有 |
| 远端 #185 定时炸弹清零：六面事件直通 settle-paced（-99.2%）+帧级批刷 | tl2118/包145 | fork 独有 |
| 协作群聊补全：建群工具+免扰+副管理员分配 | tl2099/包145 | fork 独有 |
| 遥测 beacon 三信号：可管理匿名统计（设置→更新→更新偏好），IP 明示字段如实 | tl2122/包145 | fork 独有 |
| 懒加载 manualChunks 路由分割+四线棘轮 no-drip 下调锁定 | tl2115/包145 | fork 独有 |
| 决策模式注入恒驻 system prompt 尾：局部压缩吞注入块根治，旧对话一次压缩后可用 | tl2136/包146 | fork 独有 |
| 长消息统一折叠五套口径闭合+到达态 MutationObserver 实证 | tl2125/包146 | fork 独有 |
| 流式回弹根治（阅读态零位移，修前被拽 +91px） | tl2131/包146 | fork 独有 |
| 深色主题 Markdown 表格末行/底线感知补偿 | tl2135/包146 | fork 独有 |
| 模型选择器 trigger 恒纯模型名（消歧走 hover） | tl2138/包146 | fork 独有 |
| 遥测解析修复 ReportTabSwitchTiming float→int（699 丢失→0/699） | tl2123/包146 | fork 独有 |
| 锁写放大治本：投影对账换台账读，单次持锁 850ms→10ms（~80x），锁持有者打点 17 调用面 | tl2132/包147 | fork 独有 |
| 注入块泄露收口：TransientUserBlockTags 补注册+接缝正则+前端镜像双向相等 | tl2133/包147 | fork 独有 |
| 合并卡方案 B：结构化 segments 逐段 stamp+逐段折叠继承单条渲染器+来源名三面 | tl2151/2143/包147 | fork 独有 |
| 对话链回放全文：160 rune 截断/无折叠/搜索只吃首行三修，旧数据两形态兼容 | tl2147/包147 | fork 独有 |
| 复制+划选两通道八面 marker+复制钮五面；技能徽章/时间戳/搜索粒度/搜索历史补面 | tl2144/2145/2146/2148/2142/包147 | fork 独有 |
| 原生样式整治 B：anchored-popover 弹层通用底子+分组皮肤+select 漏网清零 | tl2140/包147 | fork 独有 |
| 标签页总览卡片化（皮肤四件+活动时间+彩底图标） | tl2139/包147 | fork 独有 |
| 会话老化治理：aging lane 两级键+存量归档 77 件释放 148.4MiB | tl2059/包142 | fork 独有 |
| 回合卡死保险丝两层：settle 看门狗 45s+收尾状态翻转四道门（「已工作」过去态+停止反馈） | tl2056/包142+143 | fork 独有 |
| 分包重构 D14 收官：方法棘轮五连降 2127→195（SCC）/2033 锁定，App 方法短路禁令宪法 D14 生效 | 包139-144 | fork 独有 |
| React #185 死循环修复+可恢复崩溃屏（恢复界面不中断后台任务） | tl2029/2030/包140 | fork 独有 |
| CodeQL 真修归零（#352-358 七条改写可证明形式，防护语义零变更） | tl2051/2052/2076/包141+143 | fork 独有 |
| 导出器 schema2 退役门修复（doctor export 全断收口）——**随包148** | tl2154 | fork 独有 |

## v1.38.3-20261129-0010（2026-11-29 发版，覆盖 11-21 → 11-29；上游仍为 1.38.3 基线）

| 改进点 | 来源 | 上游吸收状态 |
|---|---|---|
| 同项目对话装配复用（池键放宽 root-only）：已有初始化对话后初始化阶段 33s→0.5-0.9s、prompt 段 30s→20ms 内（打开到可用随之明显缩短，未到秒级；错峰串行化 tl1868 在途） | tl1859 | fork 独有 |
| 数据完整性战役：压缩失配点前历史原样保留+定点重建；takeover 整文件重写改投影协同信号 | 包118 | fork 独有 |
| 换位链「覆盖不再是销毁」：conflict-preserved 进 sidecar 白名单，副本转正先归档后换位 | tl1841/包119 | fork 独有 |
| 「未归档缺口」假横幅根治（对账竞态掐除+回读自愈） | 包120 | fork 独有 |
| ask 时序自锁修复（seq 缺口+gap queue+drain 空转三条件合取，个别机器「点了没反应」） | 包121 | fork 独有 |
| 消息渲染五写入者归一（surfaceAdmission 单一准入闸，双绘/重入/漏渲终结，重放去重 217-234× 提速） | tl1802/包115 | fork 独有 |
| 代码扫描七告警清零（path-injection HasPrefix/unsafe-quoting 引号转义×4/clear-text-logging 污点源摘除） | 包122 | fork 独有 |
| CodeQL 七告警修复 + 压缩进度条回合尾部 + ACP 行样式返修 | tl1857/1858/1855r2 | fork 独有 |
| 出包声明机器核验门（claims 行 SSOT+祖先性校验，虚报自动拒绝）+ 包级守卫差集门禁 | tl1760 系/包113/119 | fork 独有 |
| 任务面板（只读铁律双断言：sqlite mode=ro+静态 SQL 扫描零命中） | 包108 | fork 独有 |
| 压缩观测：分桶日志+summary 缓存命中读数（800K miss vs hit 成本差可对账） | tl1770/包112 | fork 独有 |
| 注入段中文短句化防 provider 秒拒（十案例实证）+ 徽标蒸发修复 + 孤立组显示名反查 | tl1742/包117/116 | fork 独有 |
| 停止按钮去文字纯色阶（L1 琥珀脉冲/L2 红渐深/L3 定格，aria-label 保留） | tl1847 | fork 独有 |
| 远程接管 reasonix 侧适配 R1-R6 + GC 联调修复两件（闸门租约判定/实例日志落盘）——**GC 手机端联调进行中** | tl1854/1866/1867 | fork 独有（未完待续） |
| 启动同 root 多 tab 冷装配错峰串行化（立项 tl1868，未入本版） | tl1868 | 计划中 |

## v1.38.3-20261120-1645（2026-11-20 发版，覆盖 11-15 → 11-20；上游仍为 1.38.3 基线）

> 补注：上一发版 desktop-v1.38.3-20261115-0841 当时未及记表，其增量已并入下表；原「2016 发版」预写表升级为本表（2016 当时未实际发版）。

| 改进点 | 来源 | 上游吸收状态 |
|---|---|---|
| issue #94 三类稳定性问题收口：消息响应错位（重启恢复不拿旧快照）/ 消息渲染异常（新消息必渲染+切回即显示+ledger 对账门）/ 压缩异常（触发与读数同一把尺） | tl1705 等 | fork 独有 |
| 压缩不丢回合（同步等待+失败不丢回合+连续 3 次才停重试）+ 分块压缩不再静默 | tl1669/1675 | fork 独有 |
| 压后视图 86.6%→28.9%（保留最近 2 轮逐字、旧轮次收纳）+ 缓存失效同源下降 | tl1695 | fork 独有 |
| 右栏读数同一把尺（全量记录标注+真失败强制重算）+ 图片计价证伪（估算偏差>30% 切 canonical） | tl1670/1656 | fork 独有 |
| 压缩进度非零 tps+悬停数据卡（耗时/平均 tps/折叠数/释放量/摘要命中）+ 压缩卡归位回合收尾后 | tl1689/1687/1701 | fork 独有 |
| 消息可靠性：回合结束消息排队、引导消息 ↪ 进历史、压缩中消息注入、切回即显示 | 包95/97 系列 | fork 独有 |
| 启动遮罩首帧即显示（修复开启态异步 flag 裸奔窗口，不新增开关） | tl1703 | fork 独有 |
| 重启恢复注入与压缩竞态根治（23 处裸 conversation.Add 收口排队门，上界 5min）+ 重启双渲染/思考块不渲染（指纹门+reanchorEpoch） | tl1648x/1653x | fork 独有 |
| 投影 sidecar 修复主体四件（只认主路径+备份隔离+迁移双门+lineage 打点） | tl1651r2 | fork 独有 |
| boot 热路径修复（开机不再重读 880+ 记忆文件抢锁，新口径 P95=1932ms） | tl1683 | fork 独有 |
| 协调线回复切回不渲染（live 读路径外部写入盲，ledger 对账门冷读兜底） | tl1705 | fork 独有 |
| 侧栏漂移行级锚定 + 跳转条遮挡修复 + hop 上限文案可见化 | tl1699r2/1704/1697 | fork 独有 |
| issue #94 三类稳定性收口（重启恢复不拿旧快照/新消息必渲染/压缩触发与读数同一把尺） | 包101/102 系 | fork 独有 |
| 压缩体验重做：压缩进度悬停数据卡（耗时/tps/折叠数/释放量）+ 压缩卡归位回合收尾 | tl1689/1687/1701 | fork 独有 |
| 压缩收纳通道根治：pressure 砍区放宽（折旧轮全折+保最新2轮+二次下限校验） | tl1713fix | fork 独有 |
| 压缩入口归一化五收敛一（单核心+trigger 标签+compress 进工具枚举 87） | tl1719 | fork 独有 |
| 尾部保留新口径 32K/3回合 + 记忆索引注入瘦身启动（两阶段） | tl1717/tl1733 | fork 独有 |
| effort 切换恢复秒切（复用池接线）+ 模型列表即时刷新 | tl1660/1654r2 | fork 独有 |
| 更新检查走系统代理（OS 代理检测）+ 无感升级一键铺包重启 | tl1690/issue96 | fork 独有 |
| 侧栏滚动保持（贴底 re-pin+非贴底行级 LineAnchor）+ 跳转条包含块基准不被输入框遮挡 | tl1699/1704 | fork 独有 |
| 会话目录迁移收口（旧顶层 sessions 全迁+tab 指针改写+加载失败重试降级） | tl1708 | fork 独有 |
| 删除封条路径守卫（会话仓库院墙内校验，code scanning 三条清零）+ 改写归因完成即落盘（277 处登记门禁） | tl1681/1652 | fork 独有 |
| hop 上限可见化（拒绝文案三面给真实上限与出路） | tl1697 | fork 独有 |
| 选中即翻译/解释扩展到用户消息（对称化）+ 表格一键复制/下载 | 包95 系列 | fork 独有 |
| 「新建项目分组」更名「新建会话组」（中/英/繁） | 用户 20261119 | fork 独有 |

---

## v1.38.3-20261109-2143（2026-11-09 发版，覆盖 10-12 → 11-09；上游仍为 1.38.3 基线）

| 改进点 | 来源 | 上游吸收状态 |
|---|---|---|
| 停止链全入口升级梯子（30s 自动升 force）+ 同形零进展循环自动打断（cause 可见） | tl1514 | fork 独有 |
| 「发消息后全局卡死」身份头防护风暴根治（存量坏会话打开自动复活） | tl1407 | fork 独有 |
| 装机挂死根治：读路径与保存锁解耦（保存被占时各面板 <100ms 响应） | 包85 | fork 独有 |
| 对话早停/fork 分叉根治（窗口跟搬家走、身份继承、信件归位） | tl1403 | fork 独有 |
| 工作流编排：定义管理页签 + `/workflow` 命令 + 暂停/恢复 + 可观测 | tl1300/1306 | fork 独有 |
| 项目分组任意嵌套 + 侧栏批量归档/移动 | 批24 系列 | fork 独有 |
| 消息投递三形态丢失根治（不丢/不重/空闲 30s 自动开工）+ 切回即显示 | tl1339/1518 | fork 独有 |
| 记忆召回 FTS5 增量索引（重启不重建）+ 召回阈值分离 + 同义词触发通道 | tl1349 | fork 独有 |
| 实验室三档分级（推荐 47/可选 25/未稳定 5/稳定 9 共 86 项） | tl1487 | fork 独有 |
| 版本管理面板全链（打开路径同源权威、降级副本标注、展开态保持、切换生效） | tl1415 系列 | fork 独有 |
| DAG 索引一次性退役（296 会话校验零失败，首启自动迁移带备份） | tl1227 系列 | fork 独有 |
| 大会话冷启动：resolve 239.5→61.1ms、内存 147.8→5.1MB | tl1228 | fork 独有 |
| 「!!」开头不再误执行终端命令；autopilot 切换失效根治 | tl1274/1240 | fork 独有 |
| 群聊两大死路根治（邀请检索失效、群主退群死锁→解散可用） | tl1236 | fork 独有 |
| 用量面板（按来源/按类型看花费与缓存命中）+ 轮询治理六项 | 批47 系列 | fork 独有 |
| 产品文档站 v2 整体改版（changelog 补齐早期 Release、功能页重组） | 批53 系列 | fork 独有 |
| 输入框窄态一行化/分割线、拖拽提示统一、滚动锚定不跳动、贴底稳定 | tl1508/1243 等 | fork 独有 |
| 账本摘要编码规范化（消除写权限 CAS 表示漂移）+ 停靠回合持久重放 | tl1459F2/1357b | fork 独有 |

---

## 实验特性可用状态：`dream` / `distill`（2026-09-17，任务 150）

> 分支 `wt-A`（基线 `main-v2-stable@47df65743`）。开关 `[agent] experimental_dream`（默认 false）。

| 工具 | 状态 | 实测（修复前 → 修复后） |
|---|---|---|
| `distill` | **可用**（此前完全失效） | 修复前恒 **0 提名**：scanner 与真实转录格式不匹配，工具序列恒空。修复后 30 天窗（global-workspace 项目）：候选序列 **425** 条、被通用过滤 **1439** 条、提名 **12** 条（榜首 `memory:remember→bash`、`bash→memory:remember`、`mcp-tool:exa/web_search_exa→bash`） |
| `dream` | **可用**（此前半可用） | 修复前 7 天 58 会话仅命中 1 条（marker 太窄 + 中文 slug 被剥离 ⇒ 多条偏好撞同一文件名被判重复）。修复后 7 天窗命中 2 条，文件名保留可辨识中文（`dream-落盘调研报告-提上游-issue-pr-…-5684f0`），内容 hash 防同名碰撞 |

**修复要点**（`internal/agent/dream_distill.go`）：

1. `scanSessionJSONL` 读真实转录形态：`role="tool"` 结果行（顶层 `name`）与 `assistant.tool_calls[]`（顶层 `name`，兼容 OpenAI `function.name`）；两路只取一路，避免同一次调用被计两次。
2. `use_capability` 调用按解析出的 `capability_id` 记录（`mcp-tool:exa/web_search_exa`、`memory:remember`），否则提名永远只是 `bash→use_capability`。
3. 提名过滤：序列须含 **≥2 种工具**且**至少一个非通用工具**（bash/read_file/write_file/edit_file/grep/ls/todo_write/ask/wait/update_goal 及 `tool:*` 能力视为通用）。
4. `slugifyDreamFact` 保留各语言文字并按 rune 截断；`dreamFactName` 追加 6 位内容 hash，中文偏好不再塌成 `dream-fact` 而被误判重复。

**已知边界**：提名归纳仍基于工具序列，不涉及用户请求语义；`distill` 的提名是草稿（人工确认后落 skill），不自动安装。

---

## v1.38.3-20261017-0646（2026-10-17，批 36 + 37；上游 5ba6eb4b6）

| 域 | 改进 | 上游吸收状态 |
|---|---|---|
| 存储 | 存储版本锁定 v3：面板仅 v3 可选（v4/v5 禁用留档位高亮），805 一次性迁移入口保留，带 v4 数据升级用户可见迁移引导（916） | fork 独有 |
| 稳定性 | 大 prompt 首响应治理：响应头等待期 30s 起发进度提示（header_wait_slow，与 body-prefill 阶段结构性区分）；连续 2 次响应头超时止损（无效循环 20min→10min）+可行动建议（927） | fork 独有 |
| UI | transcript 流式滚动回弹修复：手势冻结锚回拨+首对齐豁免被陈旧锚穿透两腿修，新增 anchor-stale 诊断 outcome（931） | fork 独有 |
| 观测 | 概览面板最下方 events 文件大小行（挂实验室-可观测性-监控开关，同源采样零新增 IO）（932） | fork 独有 |
| 安全 | code-scanning 18 条清零：15× unsafe-quoting 改 strconv.Quote 断链 + 3× cache-poisoning 移除 workflow_dispatch 触发器+提权通道禁共享缓存（935，合入后重扫自动 fixed） | fork 独有 |
| 工程 | 验收自动化体系一期：结构化验收清单 docs/ACCEPTANCE_CHECKLIST.zh-CN.md + switch-cost 门（切 tab/模型/effort 耗时读数+阈值判定）（909）；依赖批量清偿（go/npm 五 PR+mermaid 12+dbus v5.2.4 Windows 修复） | fork 独有 |

---

## v1.38.3-20261016-2039（2026-10-16，批 34 + 35 + 929/930；上游 f8a09feec）

| 域 | 改进 | 上游吸收状态 |
|---|---|---|
| P0 修复 | transcript gate 空 arguments 毒丸三刀：gate 放行归一 {} + 修复器覆盖已执行调用 + 写入侧双层归一——中毒会话装机自动解毒无需修数据（930）；上游同款 #10648/#10693 已由 #10731 归档路线修复，fork 最小修与之互补 | 上游同款已修（#10731 归档路线），fork 走最小修互补 |
| 稳定性 | 网关 ~304s 确定性 RST 熔断（同 reason 3 连+耗时窗±5s）+观测信号 internal_error 不再压平 premature_eof+prefill 60s 进度提示（929）；canonical 风暴三刀（大小写折叠+容量 8192+TTL 长缓存）+closing_tab per-tab 5s 降级防全进程强杀（928） | fork 独有 |
| 性能 | 压缩单飞化（压前反升断除：maintaining 门+parkedTurns FIFO）（920）；锁内 IO 剥离（diff DeepEqual 快路径 12.8×+digest 增量 47.2ms→635ns）（923）；events 存量空闲期兜底 rotate（死会话 103.5→45.6MB 回 cap）（921） | fork 独有 |
| 可靠性 | 886 两机制：inFlight 残留 cancelTurnStart+clearStaleTurnReservation 自愈+579 桥盲区 ctrl 兜底（922）；boot 门 ParseCache+免扫修复（919 PARTIAL，装机后下期周报验证） | fork 独有 |
| 新能力 | DAG 编排引擎 MVP（internal/workflow 库层：五型节点+strong 门支配性+执行语义全测试）（685）；工作流可视化面板（自绘 SVG+实验开关+fixture 演示）（686） | fork 独有 |
| 技能 | react-best-practices / feature-boundary-planner / dogfood / desktop-automation（CDP 桌面自动化）四技能（681/682/683） | fork 独有 |

---

## v1.38.3-20261012-0045（2026-10-12，批 23 + wave2；基线 1600）

| 域 | 改进 | 上游吸收状态 |
|---|---|---|
| 实验室 | 单徽章聚合 / 搜索直达 / 界面组 14→9 合并卡 / 参数卡规范 / 专业+通俗风格 | fork 独有 |
| 用量监测 | GLM Plan 侧栏卡 + OpenCode Go 卡按 provider 条件显示（planFamily 注册表） | fork 独有 |
| 稳定性 | 幽灵运行态根治（自愈桥+卡死形态检测）/ 切模型钳制 / 简洁模式双根因 / hang 族收口 | fork 独有 |
| agent 可靠性 | 工具报错自愈引导（SelfHealNote+正确用法提示+future removal 警告） | fork 独有 |
| 生态 | ACP 双端接线（默认关）/ 外部协作总线 externalCollabBus / v5 导入器 / 存储四档稳定化 | fork 独有 |
| 修复 | 崩溃误报排水 / pid 脱敏 / ClearSession 预存红 / 674 测试缝 / tsconfig 统一 | fork 独有 |
| 工程 | app.go 拆分 15 文件 / integrity 868 / JS 棘轮 559.2 | fork 独有 |

---

## v1.38.3-20261011-1145（2026-10-11，批 21/21.5/22/22.5 增补；基线 1600）

> ⚠️ 台账欠账说明：20260921-1600 之后至本表之间的过程包（20261010-0040/1415/2015、20261011-0255/0700）尚未逐包建表，细节见各时间戳 notes 文件；本表列 1145 收录的发版级增量（批 21~22.5 四批）。

| 域 | 改进 | 上游吸收状态 |
|---|---|---|
| 设置实验室 | 单徽章聚合（最高档）；搜索覆盖实验室条目；分类 chips 精简；参数卡规范（无任务后缀+档位徽章） | fork 独有 |
| 界面 | 「专业+通俗」内置输出风格；风格面板目录入口；编辑读回（readBack）升推荐档 | fork 独有 |
| 稳定性 | 切模型 max_tokens 按目标模型钳制；简洁模式思考展开双根因修复；手动折叠意图持久化；hang 误报族收口（崩溃积压排水+更新退出豁免+复制按钮）；长任务渲染卡顿两大源消除（issue #43）；一键分析不再改写发起会话标题（修复中） | fork 独有 |
| 并发与 race | race 检测清零（5 处跨测试数据竞争+接管/代理锁补锁）；bindMu 释放顺序修复 | fork 独有 |
| 会话存储 | session_storage 四档稳定化（双写写放大 306 倍根治→增量尾追）；**v5 会话导入器 CLI**（sessions import-v5，dry-run+备份+校验） | fork 独有 |
| 工程 | CodeQL 门禁激活且告警清零（6 条分诊+护栏）；15 条历史预存测试红清零；vet 全仓清零；app.go 7846 行拆 15 文件（纯移动）；integrity 锚点 872/872 | fork 独有 |
| 修复 | issue #39/#42/#43 关闭（abnormal_exit 归因字段/一键分析首条渲染/长任务卡顿）；实验开关批量合并与旧键清理 | fork 独有 |

---

## v1.38.3-20260921-1600（2026-09-21，正式发版，覆盖 1205 以来 20 包）

> 发版范围 `desktop-v1.38.3-20260916-1205` → `-20260921-1600`（约 190 提交）。逐包说明见各时间戳 notes 文件；本表列发版级增量。

### 大会话性能（切换 / 保存 / 首开）

| 改动 | 开关 | 默认 | 说明 |
|---|---|---|---|
| **v4 稀疏索引 + 尾部窗口重放** | 随 `session_storage` 相关档位 | — | 首开 71.7s→亚秒（23.1×）；索引层 32×；写保护三道口子保证零截断（端到端测试固定） |
| **切 tab 并行化 + 分段计时** | 无（常开） | — | 辅助数据并行批次；`switch-out` / `resume` 分段日志与缓存否决原因 |
| **保存重放理由具名** | 无（日志） | — | `reason=nil_cache\|generation\|damaged\|tail_truncated\|…` 七失配因；装机实测 nil_cache 占主，下一版修 |
| **v4 records 自动 compact** | 随 v4 | — | records 上限死锁根治 |
| **host 性能监控 + eventsMb 口径** | `experimental_perf_monitor` | off | heap profile 采样；eventsMb 不计回收区（实测 2.0GB→0.8GB） |
| **缓存大小调整** | `experimental_cache_tuning` | off | 驻留 tab / 正文缓存 / 渲染缓存上限 |

### 多会话协作

| 改动 | 开关 | 默认 | 说明 |
|---|---|---|---|
| **跨会话通信面板 + hop 上限** | `experimental_session_collab` | **off** | 总开关真接线（工具族注册）；hop 上限 3~1000（默认 5 = 旧行为逐字不变），双向执行，拒绝文案动态报当前值 |
| **会话管理与发信可靠性** | 随总开关 | — | 重命名 / 移分组 / 批量创建 / 指定模型 / 首条消息；身份登记 / 幽灵项目 / 权限继承 / 回信引导 |
| **provider 显示与 hidden** | 无 | — | display_name 三级解析；`hidden = true` 全界面隐藏而 ref 可解析（零迁移）；CLI picker 同步 |
| **内置 ll-iteration 三件套** | 随包内置 | — | intake（吸收 feedback_analysis）/ plan / parallel-dev（⚠️ 依赖协作开关）；`gh-issue-triage` 由 github-issue-triage 更名 |

### 修复

| 改动 | 说明 |
|---|---|
| **自动化任务「立即执行」** | 等待窗口 10s→等控制器信号（60s 上限）；新会话进侧栏列表 |
| **其他** | 内置根可见性 / 引导消息合并 / Trace-as-State / 资源治理 / agent 中断收敛等，见 `FORK-v1.38.3-20260921-1500.md` |

---

## v1.38.3-20260916-1205（2026-09-16）

> 本版在 `1.38.3` 基线上追加，**不含上游追齐**。包版本起采用构建时间戳（见下第 3 条）。

### 功能魔改

| 魔改 | 开关 | 默认 | 承载文件 | 上游吸收状态 |
|---|---|---|---|---|
| **会话存储 v4（实验）** | `session_storage` = `legacy`\|`v4`（另有环境变量 `REASONIX_SESSION_STORAGE` 优先） | **`legacy`** | `internal/config/config.go`、`paths.go`、`edit.go`、`render.go`；`internal/control/session_v4_bridge.go`；`internal/boot/boot.go`；`SettingsPanel.tsx` | N/A（fork 独有；规格见 `docs/compose/spec/session-v4-experiment.md`） |
| **需重启设置的一键重启** | 无（通用机制） | **常开** | `desktop/restart_update.go`（`App.RestartDesktop`）、`SettingsPanel.tsx`（banner）、`lib/bridge.ts` | N/A（fork 独有）。**刻意不挂在 `experimental_restart_update` 门控上**——那个实验守的是「发布并切换版本」的危险半边 |

**会话存储的写入语义（易误读，特此写明）**：v4 是**双写** —— `sessions/` 仍是 agent 持续写入的主转录，`sessions-v4/` 是每次落盘的全量替换镜像；空闲浏览历史优先读 v4、未命中回退 v3。因此**切回 `legacy` 不丢内容**。依据：`internal/boot/boot.go:592-604`（两种模式都保留 `config.SessionDir()`，仅 v4 时另建 bridge），`config.ActiveSessionDir()` 目前**零调用点**（预留 API）。

### 发布链与仓库治理

| 变更 | 说明 | 承载文件 |
|---|---|---|
| **包版本带构建时间戳** | 本分支长期停在 `1.38.3`，多个包共用版本号无法区分 ⇒ 版本改为 `1.38.3-YYYYMMDD-HHMM`（**到分钟**）。受 `installlayout.versionDirRE` 约束：**只接受 `-` 后缀，不接受 `+`**；`versions/<name>/` 因此唯一、可回退到指定构建 | `scripts/build-local-installer.sh`、`FORK.md`（Release 与安装节）、`README.md` |
| **release notes 按包同名分发** | `FORK-v1.38.3-20260916-1205.md` 与包版本同名，workflow 精确名查找直接命中 | `release-notes/`、`.github/workflows/release-fork.yml` |
| **仓库默认分支改为 `main-v2-stable`** | 原先默认分支是 `main-v2`，导致 GitHub 首页显示的是**另一个分支**的 README（改在 stable 上的文档首页看不到） | GitHub 仓库设置 |
| **`README.md` 补「About this fork」入口** | 指向用户向特性清单 `release-notes/FORK-features-intro.md`（13 条）+ 说明构建时间戳 | `README.md` |
| **issue 模板按 fork 定位裁剪** | 去掉上游的 v2/v3 版本线下拉（本 fork 只有一条线）、加 `needs-triage`、加「仅 Windows amd64 桌面」说明；同时**保留**上游的 `render: shell` 等改进 | `.github/ISSUE_TEMPLATE/{bug_report,feature_request,config}.yml` |

### 本轮修复（fork 语义）

| 修复 | 根因 | 承载文件 |
|---|---|---|
| **`session_storage` 之前根本存不进配置** | 该键在**顶层 `Config`**（不在 `[desktop]`），而渲染器从不写它 ⇒ 手改 `config.toml` 的那行会被**下一次设置保存静默丢弃**，实验开不起来。渲染覆盖守卫只遍历 `c.Desktop`，故从未报错 | `internal/config/render.go`（两处顶层调用点）、`render_coverage_test.go` |
| **设置侧栏「实验特性」无图标、与邻居不对齐** | `settingsTabIcon` 的 switch **没有 `experimental` 分支** ⇒ 返回 `undefined`。返回类型是 `ReactNode`（容许 `undefined`），**TypeScript 从不报错**。补分支同时加 `default` 兜底 | `desktop/frontend/src/components/SettingsNavigation.tsx` |
| **release notes 查找会静默降级** | workflow 找不到对应 notes 时**静默 fallback 到 `FORK-v1.31.3.md`** ⇒ 把 1.31.3 的说明发到 1.38.3 的发布页。现改为认识时间戳形式，再找不到就 `exit 1` | `.github/workflows/release-fork.yml` |

## v1.38.3 之后（2026-09-16，并行三线第二波）

以下为 9-16 合入 `main-v2-stable` 的并行第一波「三线」（每线一个 worktree，主控合并）。

| 改动 | commit | 说明 |
|---|---|---|
| **任务 127 并行全权写根** | `4a605d842` | `experimental_parallel_full_access`（默认关）+ `REASONIX_PARALLEL_FULL_ACCESS=1`：信任受管 worktree 根为写面，免逐次审批 |
| **任务 128 `open_isolated_worktree_project`** | `39e198820` | agent 可调用的隔离 worktree 建项目工具（一次性写授权）；默认不建桌面 tab |
| **任务 115 dream / distill** | `8bbdb2c3d` | `[agent] experimental_dream`（默认 false）驱动记忆整理工具；**distill 只写 nomination，不自动装 skill** |
| **任务 51 收件箱** | `067cfefce` | 短窗去重 + 回放栅栏（≥90%）提示 |
| **任务 116 skills 随包安装** | `bfedff0d8` | 启动时把随包 playbook 装到 `<reasonix-home>/skills/`（**已有不覆盖**） |
| **任务 112 完成汇报卡片** | `a18a807b3` | 消息尾四字段解析为结构化卡片渲染 |

## v1.38.3 之后（2026-09-15，并行三线第一波）

以下为 9-15 合入的并行第一波。三线各自一个 worktree，主控合并后统一出包。

| 改动 | commit | 说明 |
|---|---|---|
| **会话 v4 实验入口点** | `665b99ebf` | `BindFresh` / `Continue` / `Open` 三条入口接通（`internal/session` 包 + content 层）；`session_storage` 默认 `legacy` |
| **任务 67 双写提示** | `da7435be9` | 双实例写入提示在控制层与桌面层双侧收口关闭 |
| **任务 52 冲突可见 / worktree 工具 / 审批档位** | `97110c379` / `e21510bc9` / `933bfbac5` / `5a7af9b81` | fleet preflight 暴露 worktree 合并冲突；把 create/inspect/prepare/merge worktree 做成 agent 工具；可配置的无人值守审批决策档 + 接线与「轻路径」钉住 |
| **任务 125 启动与首帧计时** | `57c2c1152` / `2026d4135` | 前端 transcript 首帧与几何测量耗时；Go 侧 `Build` 内分阶段计时 |
| **任务 121 意见箱** | `aad78b55c` | agent `submit_feedback` 工具 + 侧栏意见箱面板（实验，默认关） |
| **任务 123 第二阶段** | `a9cd4c328` | 后台 fingerprint 重算 + 加权 LRU（切 tab 卡顿的后续优化） |
| **任务 126 / 120 / 119 桌面细节** | `1e5458b1e` / `2385c127a` / `c60e50771` | 跨重启恢复上次活动 tab；按 `workspaceRoot` 记住右坞 tab；右键最大化 40/50/60 宽度预设 |
| **zh-TW 预算 ratchet** | `90eccd69a` | C 线文案后 zh-TW locale 预算上调至 71.5 KiB（按实测值，注释写明依据） |

## v1.38.3 之后新增的 fork 魔改（2026-09-13 补登，含实验开关与承载文件）

> 本表是任务 97 要求的形式：**除"fork 状态 / 上游吸收状态"外，增加「开关」「默认」「承载文件」三列**，
> 以便判断哪些魔改适合实验化（任务 98）。**「开关」列为「常开」表示无开关、行为直接生效**。

| 魔改 | 开关 | 默认 | 承载文件 | 上游吸收状态 |
|---|---|---|---|---|
| **任务 60** Trace-as-State 压缩改造（摘要含推理痕迹 / 卡点路由重读 / 两个折叠护栏） | `[agent] trace_as_state`（`experimental` 语义） | **关** | `internal/agent/compact.go`、`compact_projection.go`、`storm_breaker.go`、`goal_run_boundary.go` | N/A（fork 独有，理论依据 arXiv 2609.02702） |
| **任务 70** 分栏（标签组，最多两组） | 无（关闭时 `display: contents` 零回归） | **常开** | `desktop/frontend/src/lib/splitView.ts`、`App.tsx`、`Composer.tsx`、`TabBar.tsx`、`styles.css` | N/A（fork 独有） |
| **任务 81** 重启并更新（关闭 → 发布本地构建 → launcher 重启） | `[desktop] experimental_restart_update` | **关** | `desktop/restart_update.go`、`internal/tool/restart_update.go`、`internal/tool/builtin/restart_update.go`、`StatusBar.tsx` | N/A（fork 独有；上游走 Electron 自更新，见 #10222） |
| **任务 69** 强制归档入口 | 无 | **常开** | `desktop/`（归档路径）+ 前端菜单 | N/A（fork 独有；上游曾删该入口） |
| **任务 23** `todo_write` 串行校验（拒绝无 in_progress / in_progress 越位） | 无 | **常开** | `internal/tool/builtin/todo_write.go` 系 | ⏳ 上游未吸收 |
| **任务 90** 链拼接增强（选主线后把落败链中主线缺失的前缀段 graft 到新主线头部） | 无（行为增强，随时可用） | **常开** | `internal/agent/recovery_prefix_gap.go`、`recovery_prefix_graft.go`、`recovery_consolidate.go` | N/A（fork 独有） |
| **任务 21** v1.38.1 上游 bug 回归修复（代码侧） | 无 | **常开** | 见 v1.38.1 各表 | 部分已合入上游 |
| **状态栏默认 `text`**（上游默认 `icon`） | 无 | **`text`** | `App.tsx`、`app-runtime/useDesktopPreferences.ts`、`lib/statusBarItems.ts` | ⏳ 上游为 `icon` + 一次性升级；**fork 无测试守卫（2026-09-13 修）** |
| **平台与最大化共享 chrome store**（任务 38 第一批） | 无 | **常开** | `App.tsx`、`store/windowChrome.ts` | N/A（结构收敛） |
| **刷新信号 store**（任务 38 第三批） | 无 | **常开** | `store/refreshSignals.ts`、`App.tsx` | N/A（结构收敛） |

**注**：任务 38 的两行不是功能魔改，而是**为降低 merge 冲突面做的结构收敛**——登记在此是为了让"fork 与上游的差异清单"完整，便于任务 98 评估时区分「功能魔改」与「结构收敛」。

**⚠️ 测试守卫缺口（任务 97 待办）**：上表中**只有任务 60 / 81 有开关默认关闭的语义**，其余多为「常开」且**多数没有断言 fork 语义的测试**。任务 97 的剩余工作就是逐项检查测试是断言 fork 语义还是上游语义，把后者改过来。

## v1.38.3（2026-09-09 追齐 1.38.2~1.38.3，283 commits）

| 改进点 | fork 状态 | 上游吸收状态 |
|---|---|---|
| 图片能力判定：官方 DeepSeek 端点 provider 层保守（仅固定 vision SKU 直接可用），逐模型 override 驱动 wire 门控与能力解析器 | ✅ fork 语义（无 SKU 硬编码） | ⏳ 上游改为「非 text 模型即继承 vision」，fork 不采用（会让相似名静默继承） |
| GLM 强度档（low/medium/high/max → `reasoning_effort`） | ✅ fork 移植到上游 `applyReasoning` | N/A（上游 GLM 仍二元 thinking） |
| 旧推理档位别名迁移（`medium`/`xhigh` → `high`） | ✅ fork 保留 | ✅ 上游新增 `migrateStoredDeepSeekEffort` |
| 状态栏默认值 `text` | ✅ fork 保留 | ⏳ 上游改为 `icon` + 一次性升级 |
| jobs 拆包（`jobs`/`start`/`runtime_state`/`artifacts`/`evidence`） | 🔄 采用上游结构 + 保留 `resultDigest`/TPS/rate | ✅ 上游原生 |
| `#9221` 项目颜色筛选 | ✅ 移植到上游拆分的 ProjectTree | N/A（fork 独有） |
| `#9222` 项目分组 | 🔄 采用上游 `ProjectTreeGroupRows` + `useProjectTreeOrganization` | ✅ 上游等价实现 |
| `#9567` 接管钉尾 | ✅ 按上游 kernel 适配（`setScrollMode("tail-follow")`） | N/A（fork 独有） |
| merge 静默丢失的 13 个文件（11 agent 测试 + 2 Topicbar 组件） | ✅ 已恢复 | N/A（merge 冲突取删除侧所致） |
| fork 独有 `goalSubmit.ts` | ✅ 已恢复 | N/A（上游删除该模块） |
| App.tsx 组合边界（`check-app-entry-contract`） | 🔄 fork 显式豁免 `FORK_MONOLITH_APP` | ⏳ 上游要求 <200 行 + 组合 AppRuntime |
| 构建预算（deferred CSS / locale chunk） | ✅ 按实测重定（122.0 / 66.0 / 66.5 KiB） | N/A（上游自身上调到 120.4） |

## v1.38.3 之后（2026-09-10，尚未随发布出去）

以下为 9-10 当天的提交：代码已完成、本地包已构建，**尚未进 release**。

| 改动 | commit | 说明 |
|---|---|---|
| **项目分组 UI 恢复 + 折叠**（#9222） | `f90030abc` / `997a3d1ad` / `64914655e` | 追齐 1.38.3 时上游的**会话级分组**占用了同一渲染位置，fork 的**项目级分组**接线被顶掉（头部按钮消失、`lib/projectGroups.ts` 成孤儿）。恢复：头部「新建分组」+ 右键「移动到分组」+ 组标题**可折叠**（状态持久化）+ 标题样式与会话组对齐 |
| **路径去重收敛上游**（#9511） | `d971fc063` | 我们自己的 `3382bcf01` 在 merge 时被保留、叠在上游 `8466f2089` 之上；那层 `strings.ToLower` 无条件折叠会在**大小写敏感卷**上误合并。删除，统一交给上游 `UniqueDirectoryTargets` |
| **压缩分片并行化**（#9885） | `d560dfcdb` | 此前**只在 PR 分支**、`main-v2-stable` 根本没有（一直在跑串行压缩）。有界 worker pool + 索引写槽保证合并顺序 |
| **远程准入栅栏**（#8749 跟进） | `7ef173b7e` | 上游 `5b371e4dd` 依赖 **7 个提交的链**，整串移植。远程 turn 准入绑定「探测实际跑过的连接」，重连中途替换 Serve 不再用陈旧模型设置跑一轮 |
| **上下文焦虑措辞**（任务 11 / #9624） | `8c304899c` | 静态策略段 + 临近态动态行补上「把关键决策写进项目文档」这半句可操作建议 |
| **检查脚本守卫项目组接线** | `08812ba83` | `check-fork-integrity.mjs` 新增 UI 接线项（此前只覆盖 CSS 与存储层，正是被静默删掉的那部分） |
| **FORK.md 重写** | `b7f902738` | 入口文档此前停留在 v1.31.3（「只含 3 个提交」），与实际 314 文件差异严重不符 |

### 补记：此前只在代码里、台账未列的能力

| 能力 | 代码位置 | 说明 |
|---|---|---|
| `#9518` 分组计数后端权威 | `ProjectTreeOrganization.tsx` | 计数徽标恒为后端完整成员数，不随 classic 预览 / 分页缩水 |
| `#9580` 草稿持久化 | `lib/composerDraftPersistence.ts` | 草稿 / 粘贴块 / 附件路径跨重启不丢（150ms 防抖 + `pagehide` 落盘） |
| `#9520` 上下文预算行 | `internal/agent/context_budget_block.go` | 每轮注入 `<context-budget>`，临近阈值追加收敛引导 |
| `#9521` 子代理 TPS | `ToolCard.tsx` / `useController.ts` | 工具与子代理卡片显示 `~N tok/s` |
| `#9522` 任务完成摘要 | `internal/jobs/result_digest.go` | 完成通知带 400 字符结果摘要（CJK 安全、单行化） |
| `#9572` 摘要安全前缀 | `compact_projection.go` | 自动压缩把摘要输入截到平衡安全前缀，防请求 + 响应超窗 |
| `#9592` hook 只读声明 | `internal/hook/hook.go` / `runner.go` | `mutatesWorkspace:false` 的只读 hook 不再触发工作区覆盖保护 |
| 会话分组折叠持久化 | `ProjectTreeOrganization.tsx` / `lib/projectGroups.ts` | 折叠此前只存组件内存（每次重开全部展开），现在精确还原 |
| `internal/rules` 路径作用域规则 | `internal/rules/rules.go`（261 行 + 测试） | `.reasonix/rules/**/*.md` + `paths:` frontmatter；**此前台账无记录** |
| 桌面日志轮转 | `desktop/desktop_log.go` | 4MB 轮转 / 25 份上限 |
| servepool 池 + 网关 | `internal/servepool/*` / `desktop/servepool_host.go` | 按项目懒启动 serve、`/p/<id>/*` 反代、bearer token、空闲回收 |
| 会话恢复副本合并 | `internal/agent/recovery_consolidate.go` / `desktop/recovery_consolidate.go` | **设置 → 存储与路径 → 工作阶段版本与副本**：列出带 recovery 副本的工作阶段（主线 / 总计 / 共有 / 独有 / 孤立 计数），可预览分支 + 查看尾部消息，再勾选「合并所选」；落选链中主链缺失的前缀段被 graft 进新主线；**被完全覆盖的副本**归档进可恢复的回收区；副本未覆盖当前记录时拒绝合并 |

## v1.38.1（2026-09-08 整体追齐）

| 改进点 | fork 状态 | 上游吸收状态 |
|---|---|---|
| 超长会话压缩死锁双修复（thinking 摘要空 + GLM 无数字超窗） | ✅ fork 修复 | ✅ 上游已合并（#9882） |
| 分段压缩并行化（~4× 提速）+ fragment 超窗半切 | ✅ fork 增强 | ⏳ PR #9885 OPEN |
| Ask 重放循环修复（#9693 对齐） | ✅ 取上游原生 | ✅ 原生 |
| catalog 大小写双目录账目错位修复 | ✅ 数据+代码 | ⏳ 上游 path_identity 为不同方案 |
| 幻影引用 TopicbarMoreMenu 清理 | ✅ fork 修复 | N/A（fork 残留） |
| overlay store 类型修复（SettingsInitialFocus） | ✅ fork 修复 | N/A（fork 增强） |
| AppRuntime 大重构适配 | 🔄 阶段 1.5 | N/A |

### v1.38.1 实测回归修复（2026-09-08 二批，commit b28cf270f / 6ea488bbe / 1f8c3fe50 / a99b4303e）

| 问题 | 根因 | 修复 |
|---|---|---|
| 7 项 UI 回归（未分组/乐观写入/会话授权写目录/子代理委派/本地服务页/搜索历史/经典风格选项） | merge 时 fix-i18n-keys.py 用 Title-Case 英文 fallback 覆盖 fork 文案值（185 个）+ 15 个 keys 被删 | 回填 fork 旧值 + 恢复 keys（三语言） |
| 项目栏上方按钮跟上游 | merge 用上游 TopicbarSessionActions 替换 fork TopicbarMoreMenu 三件套 | 恢复 fork 三件套，回退接线 |
| 经典（classic）布局选项消失 | 上游 1.38 删除选项，fork 类型/渲染仍在 | 恢复 options 数组 |
| styles.css 丢 topicbar__more / recovery-copies 样式 | merge 取上游 | 恢复 6 块 |
| **恢复副本异常增生 + 对话分叉**（10 分钟 8 副本、单会话 110 副本文件、desktop.log 17 次 diverged） | resume 时多条 leading system（fresh prompt+memory 段）不落盘，`messagesWithoutLeadingSystem` 只剥 1 条 → `CloneWithMessagesIfCompatible` 判不兼容 → fallback `NewSession` **丢持久化基线** → 每轮 checkpoint 判 diverged → fork recovery branch | `messagesWithoutLeadingSystem` 剥全部连续头部 system（对齐投影层语义），resume 继承基线走正常 CAS |
| TestWritableHooksReserveWholeParentWorkspace 失败（预存） | fork 提前实装的 #9592 排除段与上游 v1.38.1 最终设计冲突 | 回退**排除段**；#9592 的 **P2 声明仍保留**（`mutatesWorkspace:false` 的只读 hook 不触发工作区覆盖保护，见上方补记表） |
| TestMalformedToolArgsReturnHostValidationContract 失败（预存） | fork `repairTruncatedToolCallArgs` 把完整但非法的 args 一律修成 `{}`，吞掉上游验证纠错契约 | 只修真截断（闭合未终止 string/括号+去尾逗号），完整非法原样放行 |
| 11 个孤儿测试破坏 agent 包构建 | 引用未移植实现（#9521/#9522 等） | `git rm`（内容存 *.go.hold，移植实现后恢复） |

### v1.38.1 封版批次（2026-09-09，commit 57e8e98bc / 5c048217b）

| 问题 | 根因 | 修复 |
|---|---|---|
| **经典风格仍不持久化**（用户实测） | `ApplyUserConfigUpgradesOnStartup`（pricing.go:284）启动迁移把 `layout_style="classic"` 强写 `workbench`（上游 1.38 下架经典风格），fork 保留 classic 选项 → 每次启动被抹 | 移除该迁移段（fork 分歧点），测试改断言 classic 保留；此前 `862438ec7` 的读侧 overlay 修错了层 |
| **自定义模型图片开关被锁**（deepseek-v4.1 等新 SKU，用户实测） | 两层 SKU 硬编码：① capability resolver 对官方 deepseek 非 vision-exp 一律标「协议限制」+ `EnableAllowed=false`（前端走此分支）② wire 层 `DeepSeekImageInputAllowed` 固定 SKU 门控（openai/anthropic/responses 三个构建点共用） | ① 删除 resolver 特判 ② wire 层改为 fork 语义：已知纯文本（flash/pro）硬禁 + vision-exp 保留无 metadata 默认 + **其余模型信任 capability metadata 与用户 override** ③ 删除前端 deepseek.com fallback。原则：桌面版发布永远落后官方 API，不硬编码 SKU 挡新模型 |
| 模型列表添加后未落盘（v4.1） | 编辑器 deferred save（添加只改表单 state，需再点表单「保存」）；叠加「活跃会话时保存被拒」的误导 | 模型列表 dirty 时显示未保存提示（en/zh/zh-TW）；「活跃会话禁止改配置」记入跟踪项待评估 |

## v1.34.0（2026-08-31，合并上游 v1.33.0→v1.34.0；2026-09-07 重发布追加）

| 改进点 | 来源 PR | 上游吸收状态 |
|---|---|---|
| GLM 思考强度档暴露 | #9642 | fork 独有 |
| 搜索历史提问面板样式恢复 | #9218 | fork 独有 |
| 健康会话无法关闭/归档修复 | #9617 | fork 独有 |
| 交付验收框间歇缺失修复（ctx 竞态） | #9601 | fork 独有 |
| 超 1M 会话压缩失败 ContextLimitError→chunked 回退 | — | fork 独有（与上游 #9572 同根因家族） |
| 目标评估器空响应暂停（boundedllm 忽略 ChunkReasoning） | #9679 系 | 🔄 已提上游 PR #9679（OPEN） |
| 拖拽排序自动复位修复（manual 序渲染权威源回归 desktop-projects.json，catalog 只供条目数据） | — | fork 独有（2026-09-07 补） |
| GLM preset 深度思考档（bridge） | — | fork 独有 |

---

## v1.33.0（2026-08-29，合并上游 v1.32.1→v1.33.0→main-v2 bba8f8eb6）

| 改进点 | 来源 PR | 上游吸收状态 |
|---|---|---|
| 历史加载 reload fallback | #9468 | fork 独有 |
| kill_shell 终止持锁子代理 | #9564 | fork 独有 |
| MiMo 截断响应污染历史 HTTP 400 | #9566 | 🔄 已提上游 PR #9679（OPEN） |
| 会话改名左侧树不同步（#8280 残留） | — | fork 独有 |
| 项目分组 classic/creation 布局渲染（#9222 完善 + CSS 恢复） | #9222 | fork 独有 |
| 活跃 turn 流式对齐（逐项滚动，不再三块复用） | #9565 | ✅ 已合入上游 main-v2（f6e639c7b） |

## v1.32.0（2026-08-29，合并上游 v1.32.0）

| 改进点 | 说明 | 上游吸收状态 |
|---|---|---|
| （本版以吸收上游为主：远程 SSH 工作区、持久有序回合、对话导航） | 保留 fork 全部增强 | 上游已吸收我们 5 个 PR：#9158/#9374/#9376/#9155/#9032 |

## v1.31.4（2026-08-27）

| 改进点 | 来源 PR | 上游吸收状态 |
|---|---|---|
| 实时引导（耗时工具执行期间可继续对话） | — | fork 独有 |
| MiMo 推理档位自动检测 | — | fork 独有 |
| serve 多项目会话浏览（GET /projects）+ 图片上传（POST /attachments） | — | fork 独有（GC/移动端依赖） |
| 压缩后自动刷新持久记忆 | #9376 | ✅ 上游合并（v1.32.0 吸收） |
| 已授权写目录管理 + 全局公共目录 | #9167 → #9174/#9175 | fork 独有 |
| 项目分组 + 项目颜色筛选/排序 | #9222/#9221 | fork 独有 |
| 损坏 branch-meta 自动重建 | #9155 | ✅ 上游合并（v1.32.0 吸收） |
| 17 项体验修复（混合命令误拦、bundle 预算、shell contract、归档死循环、GFM 流式渲染等） | — | fork 独有（个别随后续版本随上游演进） |

## v1.31.3（fork 独立版起点）

| 改进点 | 来源 PR | 上游吸收状态 |
|---|---|---|
| 子代理三档委派（保守/均衡/激进，会话级持久化 + CLI 斜杠命令） | #9004 | fork 独有 |
| 并行写入安全检查（路径级并行 + 期望值校验） | #9213 #9111 | fork 独有（#9111 改进思路已被 #9137 部分吸收） |
| 长会话压缩阈值可降至 30%、保留量随阈值联动（DeepSeek 缓存涨价对策） | #9158 | ✅ 上游合并（v1.32.0 吸收） |
| 切换会话无感、秒开（#9016 家族） | #9016 | fork 独有 |
| 分组内归档单会话 / 残留后台任务不卡归档 / 恢复失败不复活+强制归档 | #9374 系 | 部分 ✅（#9374 已随 v1.32.0 吸收；归档体验细节为 fork 增强） |
| 会话滚动稳定 / 提问定位条不密集 | — | fork 独有 |

## v1.30.0（2026-08-20，基于上游 v1.30.0）

| 改进点 | 来源 PR | 上游吸收状态 |
|---|---|---|
| 项目分组标题字号 | #9032 | ✅ 已合入上游（desktop-v1.30.0，merge 3f70dca6） |
| 写入冲突按路径判定（吸收 #9107/#9111 思路） | #9137（SivanCola 实现） | ✅ 上游实现（原始 PR credit 保留） |

## v1.28.0（2026-08-18，基于上游 v1.28.0）

| 改进点 | 来源 PR | 上游吸收状态 |
|---|---|---|
| （无独立改进项——累计/issue 贡献，仅致谢） | — | — |

## v1.25.4（2026-08-16，基于上游 v1.25.4）

| 改进点 | 来源 PR | 上游吸收状态 |
|---|---|---|
| 项目树拖拽排序 | #8608 | 上游已含（功能由 SivanCola #8958 整合实现，release notes 仍 credit 本 PR） |
| 项目内会话分组折叠 | #8699 | 同上（#8958 实现） |
| 折叠项目活跃指示器 | #8598 | 同上（#8958 实现） |

## 服务端（serve/servepool）专属能力（多版本累计）

| 能力 | 说明 | 上游吸收状态 |
|---|---|---|
| servepool 多实例管理 + 网关（cookie 认证、421 修复、stale 端口清理） | #8995 家族 fork 增强 | fork 独有 |
| 会话所有权生命周期（takeover 协议、心跳 90s 自动释放、GC/远程端让渡） | 2026-09-06/07 | fork 独有 |
| release-session `to` 参数可选（纯释放语义） | 2026-09-06 | fork 独有 |

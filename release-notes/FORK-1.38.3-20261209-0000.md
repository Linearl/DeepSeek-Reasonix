# FORK-1.38.3-20261209-0000（内部包）

包144：**历史债务清偿收官包+质量大年**——D14 分包收官（catalog C3/C4 接力+misc 乙档+E 批波3 编排段批1-7+泵链+effort 段，**方法棘轮五连降 2127→2033 锁定**）+**React#185 崩溃根治**（wire 泵 settle-paced bump，机制上不可达）+**压缩线四连修**（分段压缩三缺陷+拍板四增量/冷启动投影估算 136.8×→1×/合并投影失效消费侧兼容）+**回合卡死族收口**（repair 循环熔断+hydrate 看门狗/recovery fence 超时释放/守卫去静默/canceling 徽章诊断）+**协作中心体验三件**（信件留痕/群聊名称六需求/跳底+搜索）+**安全双告警清理**（CodeQL #359/#360 state=fixed）+**满载存量红按族整治**（known-failures family_caps fail-closed 防线，14 包满载 `unregistered_fail=0`）。

<!-- claims: feat-tl2077,feat-tl2081,feat-tl2083,feat-tl2080,feat-tl2069b,feat-tl2078b,feat-tl2090,feat-tl2090b,feat-tl2056r2,feat-tl2094,feat-tl2056r3,feat-tl2095,feat-tl2088,fix/dp-meta-recompute,feat-tl2075fix,feat-tl2087,feat-tl2102,feat-tl2097,feat-tl2103,feat-tl2106,feat-tl2098,feat-tl2111,feat-tl2105,feat-tl2108,feat-tl2110,feat-tl2107,feat-tl2104,feat-tl2105b,feat-tl2109,feat-tl2112,feat-tl2100,feat-tl2113 -->

> 内部包（非 Release）。基线 = 包143 推讫点 `d36c416f6b`。范围三十二支滚合（含补滚一支/拍板增量一支/安全清理一支），`zcode_inflight --base d36c416f6b` 候验收滚合=0 防漏滚核验通过。

## 一、D14 分包收官（方法棘轮五连降 2127→2033）

- **catalog C3/C4 接力**（tl2077）：CatalogViewHost 实读 ~19 方法迁 session 域，runtime 1748→62 行；**integrity 872 新基数**（两轮锚一拆二随域登记）。
- **misc 卷细分乙档**（tl2078b）：4 新卷+并入 9 处 159 方法，字节级 213/213 全等三源证据，历史首次 gofmt clean。
- **E 批波3 编排段**（tl2083 批1-7+泵链收尾批）：7 文件+泵链 ~2,800 行 hooks 扩面 16 面独立会话，全范围覆盖收官余量清零；**棘轮 -31 锁 2050**。
- **effort 段迁移**（tl2087）：app_effort 875→207/effort_fetch 351→29 净 **-1061 行域逻辑出包，棘轮 2050→2035 锁定**；随件 `conversationEpoch` 生命周期清单补登记（tl2107 包级守卫暴露）。
- 满载基线账：方法棘轮 2127（包143 末）→2100→2083→2081→2050→2035→**2033 锁定**；integrity 871→**873**（锚一拆二+新增随域登记）；fork-integrity 873/873 全绿。

## 二、React#185 崩溃根治（tl2100·P1 用户拍板 A 并入）

**wire 泵逐事件 bump ×大会话慢渲染** → 每次 commit 尾 root 永有 pending lane → nestedUpdateCount 连续 50 轮撞线抛 #185（tl2029 单点修复治标未治泵类源头，同族第二形态复发实证）。修法 **settle-paced bump**：首 bump 立即渲染（离散派发零变化），渲染在途期只标脏，post-commit effect 排干——每 commit 收尾 root 干净、计数清零，**#185 机制上不可达**。拍板 A 并入：subagent live store notify 同款三态 pace（uSES 走非计数 lane 实证修正红绿判据，#185 断言保留作 belt）。主/subagent 双 harness 破坏即红双向+稳定性三连；满载 160 ok/12 FAIL 逐包甄别**零真回归**。

## 三、压缩线四连修（分段压缩停机事故族）

- **tl2105 三缺陷**：①窗饱和指纹（provider 计费唯一可信信号）fail-fast 跳 2x 预算重试——单请求白烧 4′20″ 形态终结；②超限片 replay-safe 切分（chunkDigestTokenCeiling×8 钳 32 片）——分块 15 块全量 prefill 11′36″ 形态终结；③conversationEpoch 换代计数+pass 边界失速检查——控制面换绑烧 13 请求作废形态终结+轮预算 5min→20min。
- **tl2105b 拍板四增量**：指数表动态化（窗口/8 起 ×2 cap 窗口×3/4）；oversized 规划位点封顶前预判（实施中暴露结构性盲区：#9572 safe cap 钳 94% 窗致 post-cap 预判永不触发）+latch 条件复位（超预算分块成功保闩/单发成功清闩 tl1587 原语义）；**per-segment 悬浮卡片**（段台账→CompactionProgress 携 Segments 纯计数→pending 卡 Tooltip 分段进度）；贪婪最老前缀分组递归收敛。
- **tl2107 冷启动投影估算**：判据链没读投影 sidecar（全量重放按未折计价）——消费侧兼容单点修复（校验过才按视图计价，fail-closed 回退），**实测 136.8×误报→1×**。
- **tl2106 合并投影失效**：pre-repair 副本合并前插全程零 sidecar 处理→billed 回退全量 3.25M 现场——消费侧兼容 `migrateGraftedPrependedPrefixHash` 语料逐槽对齐（sidecar 零变化），合并后投影 restored。

## 四、回合卡死族收口（tl2056 三层+tl2103+tl2094）

- **tl2056r2**：recovery fence 无超时释放（fence_wait_ms=342140 等 5.7 分钟装机复发）——超时释放+全生命周期日志增强。
- **tl2056r3**：第 3 例正常回合现场定谳——守卫丢弃去静默+机理钉（turnId 守卫静默丢）。
- **tl2103 repair 循环卡死**：migrate 误判 origin=host 裸形态→同文件 222 次重修→repairPending 全量重写+锁内 fresh load 排队**饿死 hydrate**——修法三层（migrate 跳 Host origin+同签名 repair 熔断阈值 3+前端 hydrate 60s 看门狗横幅）。
- **tl2094**：canceling 泄漏→徽章粘死诊断+healer 扩第三形态。

## 五、协作中心体验三件+群聊增强

- **tl2081 信件留痕 A+B**：ask 审批信留痕+自动化身份注册（decidedBy 七态）。
- **tl2097 群聊名称六需求**：左栏右键菜单/群名原地编辑/详情抽屉名称字段/按名实时过滤/置顶排序/面板规格对齐+外点守卫收口（channelChatOverrides 展示层覆盖+置顶唯一写面）。
- **tl2109 跳底+搜索**：消息流悬浮「跳到底部」钮+关键字搜索定位（类微信口径，ChannelStreamTools 共用件群聊/单聊双视图三 locale）。
- **tl2113 导出日志后台打包**：双入口误跳用量统计且不导出（两导航信号打架）→zcode 同款后台打包 zip（logs+诊断三快照+manifest 失败零残留）+非阻塞 toast 流+RevealPath 仅成功回调后台化（挂死判例红线）+防并发重入+三 locale+HelpMenuButton 弹层收口随件；59 断言+破坏即红三对照全过；bridge 并账 eventwire 40→41（tl2105b CompactionSegment 漏登如实补）。
- **tl2108 合并消息折叠**：steer 三态渲染旁路定谳（组件默认折叠正确但现场没走到它）——MergedMessageCard 共享组件接入 SteerCard，Go 侧零改动；契约对偶 golden 双侧同源。
- **tl2081 遮罩三件**（tl2084/2085/2086 随包143 预支）装机面回归。

## 六、UI 修复群（用户报障逐条）

tl2080 frameless 右上角 help×dock-toggle 重叠（A 修法让位 202px）/tl2090 dock tab 图标化返修+三档规格补差（特别宽一行 8 个全文字档 608px 断点实测）/tl2098 消息流留白整改（CSS 变量五档单源+1225 组相邻对 0 违规+全主题收口）/tl2102「本轮结果」统计条回合进行中提前弹出修复/tl2088 设置搜索跳转滚动定位。

## 七、安全与质量防线

- **tl2112 CodeQL 双 high 清理**：#360 clear-text-logging（污点链实证 config APIKeyEnv→slog，修=errKind 分类+纯字面量屏障禁抑制绕过，21 子用例破坏即红）+#359 escapeRegExp 全元字符补全——**复扫 state=fixed**（随件收口 tl2097⑥ 漏同步的 tl2084 测试断言预存红）。
- **tl2104 满载存量红按族整治**：五族处置（acp 42 处死锁门收口/boot golden 重算 diff 仅 tl1978/control 修 30m defer 死锁等）+**known-failures family_caps fail-closed 防线**（超限/未声明族/漏标族全拦截）+14 包满载 R3 `unregistered_fail=0 GATE_RC=0`——满载红从此「要么修要么登记带上限，无第三态」。
- **tl2110**：TestConnectionReuseBaseline 用例双重缺陷定谳修复（假实验对照+wavelBarrier 确定性改造，三跑+50 连跑+40 轮并发全绿）。
- **tl2095**：满载存量红面排查基线归档+分诊台账（主仓零改动）。
- **tl2111**：Switcher.pending 生命周期清单登记补账（守卫红→绿双证）。

## 八、设置与观测

tl2069b 实验室搜索别名 42 键全额登记（方案 A 用户批准）/tl2089 决策模式提取链三根因修复+验收 18 origin 排除守护/tl2075fix todos 折叠复发根治（修法甲+丙）。

## 九、已知遗留（随包145 候排）

tl2092 远程文件浏览（调研 done，档 B 3.5-5 人日候立项）/tl1552 GC 残余（跨线）/tl2011-2013 分包批次 D-F 残盘处置/tl1980 观测二期（block）。

## 十、装机验收清单（rx/用户）

1. 设置→关于：版本 `1.38.3-<BUILD_TS>`（从 2359 直升无 breaking）
2. **React#185**：大会话+工具风暴场景不再白屏崩溃（崩溃屏恢复键回归抽查 tl2030 面）
3. **压缩线**：大会话压缩不再出现「压缩 failed/conversation changed 整轮作废」；压缩中 pending 卡悬浮显示分段进度（点击展开）；冷启动大会话不再误报投影超限横幅
4. **回合卡死族**：长回合结束≤60s 必翻态（超时出横幅可操作）；曾卡「工作中」会话重开不再静默挂死
5. **协作中心**：右键重命名/置顶/搜索跳底三件套（群聊+单聊）；合并消息默认折叠点击展开；审批信留痕可见
6. **UI 报障回归**：右上角 help/dock 不再重叠；dock tab 三档宽度；消息流相邻块间距（截图①②形态）
7. CodeQL：复扫 #359/#360 state=fixed（推送后 CI 自动）
8. **导出日志**：帮助菜单/调色板点「导出日志」→不跳页+「正在导出日志中」toast→完成后 toast 带路径+自动打开文件管理器定位（`~/.reasonix/export-log/`）

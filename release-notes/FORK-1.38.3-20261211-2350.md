# FORK-1.38.3-20261211-2350（内部包）

包148：**锁写放大与读路径性能根治包**——**分段压缩失败族三段根治**（tl2120r3 拍板 A 全包）+**load 路径双缓存根治切 tab 60s 超时**（tl2132R2+tl2169 叠层）+**流式 Markdown 长任务根除**（tl2158）+**GC↔desktop 历史同步增量化**（tl2163 双仓）+**摘要持久化权威迁移**（tl2152）+**导出器 schema2 门退役**（tl2154）+合并卡方案 B（tl2151+tl2143）+对话链回放全文（tl2147）+复制划选两面返修（tl2144r2）+进度卡失败态（tl2157）+image-context 防御补齐（tl2155）+任务面板批1（tl2159）+自动化页徽章筛选（tl2172）+原生样式 B（tl2140）+标签页卡片化（tl2139）+注入泄露收口（tl2133）+MD 删除线 singleTilde 关闭（tl2175）+进度卡文案三点（tl2156）+会话视图打点（tl2174）+远程文件四点+日志打点（tl2167）。tl2160/tl2173/tl2170-2171/tl2116 挂载不进本包归后续。

<!-- claims: fix-tl2120r3,fix-tl2132r2,feat-tl2169,feat-tl2158,feat-tl2163,feat-tl2152,fix-tl2154,feat-tl2151,feat-tl2143,feat-tl2147,fix-tl2144r2,feat-tl2157,feat-tl2155,feat-tl2159,feat-tl2172,feat-tl2140,feat-tl2139,feat-tl2133,fix-tl2175-md-single-tilde,feat-tl2156,feat-tl2174,feat-tl2167,feat-tl2132,feat-tl2144,feat-tl2145,feat-tl2146,feat-tl2148,feat-tl2149,feat-tl2150,feat-tl2142 -->

> 内部包（非 Release）。基线 = 包147 装机版构建点 `64f303d111`（装机版 v1.38.3-20261210-2336 verified 13/watching 1/done 1，已正式 Release）。**任务号-分支名对照**：fix-tl2120r3=tl2120 三轮返修、fix-tl2132=tl2132 r1（包147 内已滚，claims 补链完整性）、fix-tl2132r2=tl2132 R2、fix-tl2144=tl2144 r1、fix-tl2144r2=tl2144 r2、其余同名同号；tl2175=rx 自改交付（fix-tl2175-md-single-tilde 用户令即时合并）；tl2156 归属更正后 zcode 接办。

## 一、分段压缩失败族三段根治（tl2120r3，P1 聚焦件——拍板 A 全包）

**诊断四读数实锤——用户长度估计假说成立**：真病因=guardedSummaryInputTokens 单元计量不可加（每次打包整份 tool schema ≈12K tokens），909K fold 逐单元求和灌水 ≈10.4M（10 倍）→16 段乱排 12.5K~223.7K；「合成绿真实红」机制=旧测试空 tool registry（schema 灌水不存在）——失败模式总纲①双真相源同族第二形态（r1=tokens/bytes 错位）。
- **L1**：切分尺换可加 estimatedPromptTokens（schema 归请求 admission 管）+四读数打点——**2.3M fold=4-5 段粗段可辨**（带满 20 schema 真实判定链 fixture 堵合成绿真实红）。
- **L2**：纯内存携带面（session_extract_carry_tl2120r3.go 新文件）：stale 失败收编已完成段 digest+coveredPrefixHash 内容锚（tl2128 书签面复用，sidecar 零触碰）——下一 pass 只补缺失段+尾部增量，resume 原地续接，**切 tab/护栏过期不再整轮作废**。
- **L3**：merge 输出撞 provider 顶三级降级：①截断文本+尾部 marker 收编②逐段截顶收缩输入③二分兜底（08:26 flash 现场「二分到叶 no-progress」死因对症）。
- 验收四条对照：①段数 4-5 ladder ✓（管线级实锤）②截断重试对等+半分裂恢复 ✓ ③「150K 爆输出 vs 800K 收住」成因 file:line 在册 ✓ ④复压一次成功=装机复验项（交付侧确定性证据齐）。
- 装机复验清单 5 条见交付报告；admission 钳 MaxTokens 观察项续盯（包147 申报，本现场证伪但对声明 8192 目的地仍有效）。

## 二、load 路径双缓存（tl2132R2+tl2169，P1——切 tab 60s 超时根治叠层）

- **tl2132R2 锁风暴复发返修**（观察期第 2 天真实复发）：r1 修 listing 投影一面/本轮补 **load 路径缓存真空**另一面——tl1227 单路径化后 sessionEventLogState 无人生产→P18-R1 图缓存永远 miss→每次 LoadSession 全价 wire 重放（现场同会话 80 秒 45 次 mode=full+load:full 连环互踩 20+条+save 被挤秒级）。修=schema-1 前缀缓存（LRU4+byte 上界+头指纹/mtime 双守卫）+尾部增量重放（折叠单一 helper+MessageIndex 链校验防篡改强度同全量）+hasher 状态恢复摘要 O(1)+legacy-ids 死工清理（50-111ms/load→0）。回退 REASONIX_REPLAY_PREFIX_CACHE=0。包级甄别闭环（consolidate promote replace 重写 damaged 漏网→修复+回归钉→终轮仅 1 负载型放行）。
- **tl2169 读侧流式解码一期**（拍板 A）：**基线实锤比任务书假设更深**——schema-1 重放从不产出 state=双缓存结构性 100% 不命中（非失效过频是无缓存可失效）。修=schema-1 读侧重放结果缓存+只增长续放 magpie 形态+Resumed 薄包装调用方零改动+镜像失效+512MiB/条 LRU4+总账面驱逐+一键回退。**重复 load 314ms→40ms（7.7×）、增长续放 313ms→47ms（6.7×）**；六破坏即红全绿；包级两轮 815s/1285s 全绿。
- **合并点整合**（两缓存形状重叠叠层冲突实锤）：tl2169 replay cache 为默认服务层/R2 前缀缓存降级为其禁用态回退层（REASONIX_EVENT_LOG_REPLAY_CACHE=0 时走 R2 层）；统一候选 tl2170 二期。

## 三、P1 其余

- **tl2158 流式 Markdown 长任务根除**（issue #119）：P3=流式 parse 移入现有 markdown worker——主线程零 micromark/normalizeMath，**1127ms longtask 物理消失**；latest-wins 节流（worker 吞吐即天然节流阀）；parity golden 74 断言背书逐字节一致。
- **tl2163 GC↔desktop 历史同步增量化**（双仓）：X-History-Cursor 哈希链对账（前缀+内容双钉）+差量信封（倒带/改写/畸形一律 reset 全量非一刀切）+TURN_DONE/SSE 重连差量对账；**payload gzip 刷新/重开降 93.3%、追加一轮降 71.6%**（验收 ≥70% 红钉）。GC 侧分支 feat-tl2163-history-delta 交分支名（GC 线裁决合并）。
- **tl2152 摘要持久化权威迁移**：全量压缩摘要 canonical 主记录为权威/侧车降级投影缓存（B 尾部追加拍板形态）——删侧车/分叉**零 LLM 自愈**；局部压缩不改/分块中间 fragments 不落 fail-closed/不回填历史；sidecar 字节口径零变化（零一次性成本）。
- **tl2154 导出器 schema2 门退役**（A 路线）：tl1227 收尾遗漏——schema2 全仓无赋 true 点恒 false=门永不开启死代码，doctor export 全断修复；消费者清单回板裁 A（v1 导出=文档承诺回滚出口保住）。

## 四、P2 治理与体验批

- **tl2159 任务面板批1**：详情弹窗（md 渲染天然 sanitize+编辑保存+复制全文+changelog 时间线）+**写通道 tl.py 子进程五层注入防线**+三护栏+色块徽章+500 懒加载+搜索扩 title+body；批2（tl2160）接口预留面已列——**批2 等 2159 装机验证后启动（用户拍板）**。
- **tl2144r2 划选两面返修**（用户实测报障）：群聊/信件 marker+行身份+扫描根双臂 query；端到端真实菜单三面弹出+mutation 三连；复测指引回板（App.tsx:8068 enabled 门五项）。
- **tl2157 进度卡失败态接线**：失败 Done 直带 errType 封闭类+活窗分段快照+双信号收敛；通道级停摆布 event-heartbeat 探针候下例判读。
- **tl2155 image-context 泄露面验证+防御补齐**：**用户澄清「脚本没执行没注入」方向证实**——生成链条件可达、默认原生视觉全程短路=主显示路径不存在；兜底面缺口防御补齐双侧注册表；扫描器盲区判例（尾部 append 无尾缝字面量逃过 seam 扫描）。
- **tl2172 自动化页类型徽章+优先级+筛选排序**：schemaVersion 4→5 迁移+纯派生替换 MaxRunsBadge+三下拉 AND 叠加+排序四态。
- **tl2140 原生样式 B**+**tl2139 标签页卡片化**+**tl2133 注入泄露收口**+**tl2175 MD 删除线 singleTilde 关闭**（时间区间误伤修复）+**tl2156 进度卡文案三点**（完成态实测值 readout 同源回填不造假+宽度溢出 min-content 根因修）+**tl2174 会话视图打点**（纯观测六族源标识喂 tl2131/tl2017）+**tl2167 远程文件四点+日志打点 13 行家族**（ExitCode 恒 0 掩埋机制发现+误分类收紧——NAS permission denied 排查解锁钥匙）。

## 五、质量账

- 满载统一终验读数见出包台账（跑动中回填）；逐笔合并点门禁全程（tsc-test-gate/CSS 三门/bundle/bridge-signatures/fork-integrity）。
- **合并点拦截累计**：TS2367×3（字面量窄化）/TS2741×1（fixture 缺 label）均随件修；**tl2132R2×tl2169 两缓存叠层冲突实锤解**（tl2169 默认层/R2 回退层，统一候 tl2170）。
- 预存红申报累计十二笔+tl1204 一行修（base 同红证据在案）zcode 自留收口。
- 装机后验收动作：**tl2120 验收4 新17 复压**（段数 4-5/无中断→升 verified）、**tl2152 删侧车端到端自愈复验**、**tl2132 切 tab 观察期重起算**。

## 六、装机验收清单（rx/用户）

1. 设置→关于：版本 `1.38.3-20261211-2350`（从 2336 直升无 breaking）
2. **分段压缩（聚焦）**：新17 大会话手动压缩→段数 4-5 沿 ladder 递增+时长<5 分钟+切 tab 不作废（增量续接）+复压一次成功
3. **切 tab 性能**：大会话切 tab 无 60s 超时（desktop.log `save-path lock waited` 单次切 tab ≤2 条且 wait_ms<500；full load 次数≤2）
4. **流式渲染**：长回答流式无卡顿（performance.longtask parse 帧消失）
5. **GC 客户端**：进会话页/刷新流量显著下降（增量同步生效；老 serve 回退路径保留）
6. **摘要权威**：全量压缩后摘要界面可见；删侧车重启重建不回退全量
7. **导出**：doctor session --export-v1 对 flat 会话导出成功（门退役修复）
8. **合并卡方案 B**：默认折叠展开逐条（徽章/复制/时间戳/划选全继承）；旧会话逐字节一致
9. **对话链回放**：全文可见+折叠+搜索命中自展开
10. **复制划选**：群聊/信件两面划选菜单弹出（r2 返修复测——若仍不弹观察 App.tsx:8068 enabled 门五项）
11. **进度卡**：压缩失败后 N 秒内切「压缩失败」态（不再假「压缩中」计时）；完成态输出 tokens 为实测值
12. **任务面板**：详情弹窗四功能+色块徽章+500 懒加载续载
13. **自动化页**：类型徽章+优先级+筛选排序
14. **远程文件**：右键菜单下载/属性+图片预览+字体对齐；**permission denied 复现一次**→desktop.log 有 serve log tail 诊断原文（日志打点验收）
15. **MD 渲染**：时间区间 `2.0~28.3s` 不再误划删除线
16. **注入块**：历史转录剥净（image-context 兜底面+decision-patterns）

## 七、候拍板与后续批次

- **tl2160**：等 2159 装机验证通过后启动（用户拍板）
- **tl2173**（会话指针引用）/tl2170-2171（读侧二三期——二期顺路统一两缓存层）：排包149
- **tl2116 DevNotificationsPanel 挂载位置**：候您拍板（组件就绪）
- 信件阅读弹窗同机制缺口（tl2144r2 报告）候下一笔；随件修清单十二笔+tl1204 一行修候收口
- tl2172 行为变更声明：「无 maxRuns 不渲染徽标」→「周期」徽章属任务书要求替换非回归

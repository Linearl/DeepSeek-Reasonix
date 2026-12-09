# DRAFT-包147（版本占位 v1.38.3-<BUILD_TS>，候 tl2120r2 滚合后定稿改名）

包147：**新17 对话超窗分段压缩失败根治包**（用户定版聚焦）——**tl2120r2 返修双现象根治**（①16 段不按拍板① ladder 递增[128/256/512/768 应 4-5 段实测均 ≈150K]——sizes ladder 未生效真根因修复；②分段摘要输出撞 8192 截断整轮中断——分段路径与单发对等重试/输出收缩策略，「150K 段爆输出 vs 800K 段 3534 收住」成因 file:line 级解释）+同包 **14 件体验与治理批**（tl2129 盘点拆项九件+原生样式整治+锁写放大治本+注入泄露收口+合并卡方案 B）。tl2152（摘要持久化权威迁移）**不进本包**（用户拍板归包148）。

<!-- claims: fix-tl2120r2,feat-tl2142,feat-tl2143,feat-tl2151,feat-tl2144,feat-tl2145,feat-tl2146,feat-tl2147,feat-tl2148,feat-tl2149,feat-tl2150,feat-tl2139,feat-tl2140,feat-tl2133,feat-tl2132 -->

> 内部包（非 Release）。基线 = 包146 装机版构建点 64f303d111（装机版 v1.38.3-20261209-1746 active healthy，5 项自动验收过）。**任务号-分支名对照**：fix-tl2120r2=tl2120 返修（聚焦件）、feat-tl2151=tl2143 方案 B 续件（A 显示面已随 2143 滚）、其余同名同号。

## 一、分段压缩失败根治（tl2120r2，聚焦件——装机复验两异常返修，rx 补丁27）

- **现象A（16 段不按 ladder 递增）真根因**：r1 的 chunkDigestTokenCeiling=max(budget×8, min(tiers))=125K——250K/500K/750K 粗档全高于 ceiling 被 splitChunksToDigestCeiling 剁回最小档再撞 maxDigestSafeChunks=16 封顶（16 段×~144K=2.3M 与现场逐位吻合）。**r1 假绿判例**：验收只钉切分单级没钉全管线。修=ceiling 取 max(budget×8, 最大档×2)（×2 容住 overlap 加宽：cap 档 750K 经加宽到 800K，首跑实测定余量）。**修复读数：2.3M fold/1M 窗=5 段 [~700K,~800K,~500K,~250K,~150K]，ladder 递增可辨**（管线级请求断言）。
- **现象B（分段摘要撞 8192 整轮中断）成因链（用户疑点 file:line 必答）**：①输出大小随独特事实密度+指令语义走，不随输入大小——单发 800K→3534 收住=compactionInstruction 带 supersede/dedupe（compact.go:132）；fragment 模板反 dedupe「capture everything」（session_extract.go:81）。②r1 形态 fragment 请求被 summaryRequest 无条件叠单发基底（「Be exhaustive」+「## Task tree 全量 reproduce」无界输出需求）双 spec 合流→密段写穿 8192。③**rx 疑点「分段走 summarize 无重试」不成立**：fragment→foldToSummary→runCompactionSummary→summarizeOnce 双倍预算重试+半分裂，与单发完全对等（wire 级实锤：恰 1 条 MaxTokens=16384）。修=standaloneBriefingInstruction 识别 fragment/merge 模板首行，完整规格原样放行不叠基底。④「整轮中断」真机制=16 段长跑≫5min awaitBound→CAS 失配整轮作废（非单段截断即死），随 A 修复收回。
- **验收四条对照**：①5 段 ladder 可辨（管线级断言）✓ ②截断重试对等+半分裂恢复双绿 ✓ ③成因 file:line 见上 ✓ ④复压一次成功=装机复验项，交付侧证据=ladder 断言+截断对偶+整包绿 ✓。破坏即红：r1 公式还原实跑红（ceiling=125K<750K 断言）→还原回绿。
- **新观察项（装机复验核，另案候选）**：admission 把 MaxTokens 钳到 provider 声明 MaxOutputTokens（output_budget.go:919-921）——目的地声明 8192 时 16384 重试被钳成同预算重放（结构性无效）。装机复验若见 8192×2 连发即此面。
- 系统性教训：6 处 fixture 以「请求大小/单发 lead」隐式钉死旧段形几何，全部随件改按指令形态判别（改段形的件滚合前 grep 阈值与 lead 常量可枚举）。

## 二、压缩与协作体验批（tl2142~2151，tl2129 盘点拆项+方案 B）

- **tl2147 对话链全文读口**（A 选型）：回放气泡吃全文+折叠（messageFold 单一真相源）+搜索索引全量+命中自展开；Go DirectChainEntry+Body 零额外扫描，旧数据两形态兼容零迁移。
- **tl2151 合并卡方案 B**（补丁25 定稿）：结构化 segments 数据面（Go Extra[mergedSegmentsV1] 逐段 stamp 只加不改，ledger replay 自动随行）+折叠容器逐段渲染面（现有单条渲染器全继承：徽章/复制/时间戳/划选/逐段折叠）+编辑类禁用；降级路径 innerHTML 字节钉=旧存量逐字节一致。tl2143 A 显示面（标题来源名/分段头人话化/剥头）同包已滚保留。
- **tl2144 复制+划选两通道**：划选 marker 八面+复制钮五面（剪贴板实测）；折叠态默认视图零改动。
- **tl2145 技能徽章补两面**：host 注入块+notice 接 InvocationRichText（no-badge 零 DOM 断言）。
- **tl2146 时间戳补面**：host CardTime 直补+压缩卡墙钟锚全链（createdAt 可选字段只加不改，零迁移零 sidecar 成本，单 commit revert 可回退）。
- **tl2148 搜索粒度统一**：CSS Custom Highlight API 零 DOM 画词+折叠面承接+2.6s 常量单一源。
- **tl2149 imSource 折叠补格**：定谳 T3 已由 tl2125 闭合，纯测试补格 16 断言。
- **tl2150 尾巴三项**：steer 编辑通道 non-goal 裁决（四条依据）+编辑铅笔核验通过（26 断言+Go 事实链）+a11y role 五面。
- **tl2142 搜索历史六件套抽象**：useSearchHistoryField 三处接线统一+任务面板分域键 search:history:tasklist。

## 三、稳定性与治理批

- **tl2132 锁写放大治本**（切 tab 60s 超时根治）：投影对账换台账读（消双真相源）**单次持锁 850ms→10ms ~80x**+锁持有者打点 17 调用面（wait_ms>500 能答谁持有——tl2103 repair 定谳通道开启）；行为变化披露=ghost 场景投影发布拒绝→放行（下一 turn-end 自愈，save CAS 防线不变）。
- **tl2133 注入泄露收口**：TransientUserBlockTags 补注册 decision-patterns（retired）+旧注入器块尾接缝专属正则连缝消费+前端镜像同步（双向相等钉死）；两代际机械签名全量扫描零第二例。
- **tl2140 原生样式整治 B 方案**：anchored-popover 弹层通用底子（7 裸/半裸面转正）+details/checkbox/table 分组皮肤+select 真漏网 0 定谳（审计名单系静态判定未算 JSX 嵌套）+元素级兜底关 tl1874 复发通道。
- **tl2139 标签页总览卡片化**：panel 皮肤四件+活动时间树查找诚实降级+彩底图标+放大镜。

## 四、质量账

- tl2120r2 整包满载第四轮 431.910s 纯绿 0 FAIL（与 r1 基线 427s 同量级）；主会话复跑 ladder 管线级断言 PASS 实证+截断重试对偶绿。
- 逐件合并点门禁全程（前端 tsc-test-gate/三道 CSS 门/bundle 口径；Go 定向+包级）；合并点拦截 3 度（TS2367×2/TS2741）均随件修复。
- 15 支滚合序：2142→2143→2151→2147→2144→2145→2146→2148→2149→2150→2139→2140→2133→2132→2120r2（fix-tl2120r2 聚焦件末滚）。
- 满载统一终验读数见出包台账（候跑）。

## 五、装机验收清单（rx/用户）

1. 设置→关于：版本 `1.38.3-<BUILD_TS>`（从 1746 直升无 breaking）
2. **分段压缩（聚焦）**：新17 大会话 2.3M 手动压缩→段数 ≈4-5 段沿 ladder 递增（128/256/512/768）；单段撞 8192 有对等重试不再「本轮已中断」；复压一次成功
3. **合并卡方案 B**：合并卡默认折叠，展开逐条（名字/徽章/复制/时间戳/划选全继承）；旧会话合并卡渲染与改版前一致（降级路径）
4. **对话链回放**：全文可见不截断 160 rune；长链折叠展开；搜索命中折叠体自展开
5. **复制+划选**：notice/host/压缩卡/工具卡/群聊/对话链全通道复制与划选
6. **技能徽章**：host 注入块+notice 两面新接徽章；no-badge 面零变化
7. **时间戳**：host 注入块与压缩卡卡下时间戳（旧数据无时间不显示不报错）
8. **搜索**：主转录子串闪高亮对齐群聊 2.6s；折叠面命中承接
9. **稳定性**：大会话切 tab 不再 60s 超时（锁持有者日志可查）；注入块历史转录剥净
10. **原生样式**：弹层底子/分组皮肤/select 兜底（浅深主题截图候装机）
11. 标签页总览卡片化+活动时间；a11y role 五面

## 六、候拍板与包148 候排

- **tl2152 摘要持久化权威迁移**（在飞，用户拍板不进 147 归包148 首件）
- 随件修清单六笔（task705×2 字面/task556/composer-image-capability/tl1565 lightbox/composer-draft-rewrite）候收口
- reasonix-image-context（尾部追加块注册候选）候裁决；泄漏清理 B→A 候批；tl2116 挂载入口候 rx

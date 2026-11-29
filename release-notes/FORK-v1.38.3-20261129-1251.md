# 包124 release notes — v1.38.3-20261129-2033

> 基线：包123（v1.38.3-20261129-0010，构建点 `4653fb2b9e`）
> 构建点：`ab1258b5e5`+notes commit（四分支滚合+**rx 侧三支直提修正**；r1 integrity 拦 #9518 锚漂移→tl1869 随件换代 1c9acacef0+r2 bundle 恰等触线→棘轮+1.0→**r3 rc=0**——两轮门禁真实拦截全为 rx 直提漏随件）
> 执行线：zcode 开发线（含 zcode 新 GC 线首批后的第二条产线节奏：调研立项→拍板→实施→滚合同日内闭环）
> <!-- claims: feat-tl1863,feat-tl1864,feat-tl1868,feat-tl1865 -->

## 一、启动性能（P1，包123 装机实测发现当日闭环）

### tl1868 启动同 root 多 tab 冷装配错峰串行化
- **根因双实锤**：①startupBootConcurrency=2 全局 leg 计数无同 root 维度（tabs.go:4480）②槽信号量罩面不全——懒构建/新建/deferred rebuild 走无槽旁路（tabs.go:4593/deferred_rebuild.go:423），装机日志第三路先于骨架发布开跑=旁路实例
- **修复**：串行化放汇流点装配入口——新增 runtime_assembly_gate.go（enterRuntimeAssemblyGate 按池键协调：首到场者 leader 直接冷建，其余同键有界等待 90s 超时兜底自行冷装配；release defer 覆盖 boot 失败/被取代/panic 全退路；跨 root 不串行）
- **实测**：重复 prompt 冷路径 90.7s（3×~30s 各付全价）→30.0s（1×），省 67% CPU/IO；首 tab 可用时间不变；tl1859 池键/写侧语义零改动（断言全绿）
- 8 件测试含破坏即红对偶（gate 拆/恒放行即红）+leader 零等待+超时兜底专测；真机 Global 4 tab 对照候下一轮装机回填（观测面=gate 日志两行），回填后可升 verified

## 二、防线建设（复盘 S2/S6 两线调研→拍板→实施同日闭环）

### tl1864 断钉机制自动化一期（扩展现有盘点端，零新机制）
- **弱定位清单**：fork-integrity 逐锚命中数扫描——实测 653/1944=33.6% 锚得太松（极端弱锚 5 条，`white-space: nowrap` 主文件命中 376 处=防丢能力趋零）；阈值弱≥2/极端≥20 经直方图自然断档定档
- **空白漂移哨兵**：space-drift 判级（missing-file>missing-pattern>space-drift>ok）——把门禁红细分为「改格式对齐 vs 内容真缺失」（判例=任务347 空格漂移形态）；首跑 0/0 基线干净
- 台账轮次 3+政策 §4 月度形态（与 tl1756 同节奏）；顺手修自测 2 条预存红（tsc 基线数硬编码过时→SSOT 动态取数）；自测 19/19

### tl1865 样式截图 diff 防线 MVP·操作卡形态
- **bench/visual 四件**：playwright.config（workers1/dark/1600×1000/dsf1/chromium 完整版钉死保跨跑可比）+visual-baseline.spec（toHaveScreenshot，两 pass 隔离/12s settle/viewport 双切逼帧判例移植）+preview-server+操作卡 README；基线 23 张 2.3MB 入库（快照=真相源，基线与代码同 commit 对齐 color-ratchet 纪律）；零新依赖（playwright 1.65.1 自带 pixelmatch）
- **红绿对照**：还原态容噪 0 连跑×3 全绿逐像素零 diff；红测 26px 侧栏位移逮住 5,565px 差；还原复跑绿
- **两处确定性收口**：①容噪默认 0 逐像素严格（业界 0.01 会吞 26px 位移——局部几何回归恰是主拦截面）②时钟冻结 REASONIX_VISUAL_EPOCH（冻结 Date 零产品码治 58px 真抖动，仅主面 2 张变 21 张设置页零变精确印证动态面）
- 与 26 张人眼走查并存复用不替换（人眼管好不好看，本门管和已知好状态是否一致）；操作卡跑 2-4 周量误报率后升出包链硬门候拍板

## 三、UI

### tl1863 侧栏视觉两件（小红书笔记对照拍板第 1 档）
- 分组呼吸感：项目块/自定义分组相邻 margin-top:10px（改前组间=组内=0px；组内密度与行高 28/34 不动）
- 圆角档位归一：--radius 9px→var(--radius-md)，删 graphite/aurora/:root 4 处主题覆盖漂移；消费方 14 处全走 var(--radius) 引用（aurora 实测 12px→8px，改 token 全局生效）

## 四、rx 侧测试修正（直提三支，zcode 复验全绿）

- **tl1869 会话分组嵌套顶层计数**（63370adbb7，P2 用户 Mac 实测报障 20:00 当晚修）：badge/迁移框 memberCount 只计直属 topicIds 不聚合子组（A[B4+C5] 显示 0 应为 9）→ 改 inheritedMemberIDs 递归聚合（工具已存在未接线）；organization PASS+races 14/0+tl1260 20/0 全绿；Mac 实测候装机
- **项目树字号接 text-size 档位**（f2671c0746）：project-tree-project-font 裸 px 改 calc(var(--font-scale))（13.5/12.5 两处，注释声称 compose 实际漏乘）；Mac 实测档位切换项目树不变
- **预存红清理④**（ab1258b5e5）：typography 20 红清零（177/177）——tl1450 删 mode-creation.css 时测试漏跟 20 断言；metric 幽灵类 6 条+creation 专属 14 条删除，共享保证保留；对齐 tl1424③ 先例
- zcode 主线复验：三门禁绿（棘轮 122=122/token 契约 379/tsc clean）+tsx runner 三件全绿（typography 177/177+organization PASS+races 14/0——node:assert 族用 tsx runner 非 vitest，判例「tsx-test 不展开 glob」再现）

## 五、文档（他线/随件）

- v8 changelog 定稿回填（e0dcea3aa6）+包123 版本号注册（cbe20b878a）+release 秒开口径勘误（28341f20f5，随 tl1865 分支）

## 门禁读数（主线复验）

- 色值棘轮 122=122 / token 契约 28 files·379 tokens / tsc-test-gate clean（1072 条被基线吸收）/ TL1868×8+TL1859×2 全绿 / 盘点端自测 19/19+弱锚清单实跑与交付一致

# 包134 release notes — v1.38.3-20261202-1620

- 日期：2026-12-02
- 基线：v1.38.3-20261202-1107（包133）
- 构建：`scripts/build-local-installer.sh`（**rc=0 staged v1.38.3-20261202-1620**；r2 raw 棘轮自抬 3474.7 终版+tl1898 md 渲染接入增量）
- <!-- claims: feat-tl1921,feat-tl1922,feat-tl1924,feat-tl1925,feat-tl1926,feat-tl1923,feat-tl1927,feat-tl1928,feat-tl1898,feat-tl1914 -->

## 概览

**包134 = 显示一致性收口 + 成本口径统一 + 门禁剩余清偿**：rx 三族调研（1915/1916/1917）落地 + tl1908 上浮缺陷小修 + 子代理面板交互/流式两件 + Sentinel 警告改造 + tl1898 打回修复——13 支交付全滚合（含 1913/1910/1922/1923/1925/1926/1927/1928 等）。

## ✨ 本包内容

### 💰 Cost-A 成本口径统一批（tl1922，用户拍板全按建议）

- 双层精度契约：官方实时余额永不带 ≈、本地价表估算统一带 ≈、权威归零 2 位裸零、全费用面统一 `<1` 4 位/`≥1` 2 位小数
- 前端唯一投影纯函数 `costReadout.ts` 收口 tl1729 漏改两面（圆环自取 RPC/Tab 悬停裸标量）+ 重置归零四面失步修复（状态栏滞留旧值）
- 混币按 ISO 币种分桶（杜绝 USD/CNY float64 直加）；复用 `CostLedger.EntriesBySource()` 解分来源与总额脱钩
- **⏰2027 法定节假日表补录**（国办发明电〔2026〕10 号官方源：元旦 1/1、春节 2/5-2/9、清明 4/5、劳动 5/1、端午 6/9、中秋 9/15、国庆 10/1-3；五补班日不标）——2027-01-01 起 2× 误计价消除（原 35 天时效风险）

### 🧹 tl1926 死代码复核清理（判据先行：忘接线不清理/退役残留清理/语义钩子登记）

- 13 条全量溯源复核表（每条带引入 commit+动机判定+四选一处置）；清理 2 批净减 188 行（EffortSwitcher 退役组件+StatusBar.modelLabel 死 prop 链+伴随死文案）
- **疑似漏接 4 项单列候拍板未清理**（用户判据执行）——追踪终态：3 项已被后续接线件顺路解决（effortAutoTitle/ToolCard i18n=tl1925 E1/E3；goal notice=tl1921），1 项（HeapInuseMB 过桥）合理保留候监控页规划——**面清零**
- 三账本同步收缩：class-contract 白名单 49→48+reachability 104→103+tsc-test-baseline 586→585

### ⏰ tl1924 时间时长格式化选项 B 收口（用户拍板选项 B）

- `durationFormat.ts`+`messageTimestamp.ts` 唯一真相源 5 档收口：状态栏任务表/胶囊面板/目标徽章裸英文改三语 `formatDurationLabel`；**工具卡断崖跳变修复**（新档 formatCompactDurationMs：`<1s` 保 ms/1s-60s 一位小数平滑进位，运行中→完成不再跳裸毫秒）；相对时间分叉收敛（heartbeat 委托+TabOverviewPanel 摘除跨界导入）；裸 `toLocaleDateString` 违背 tl1547 改 formatCalendarDate+13 处 `toLocaleString` 收口走 app locale；dayLabel 4 处收敛；套餐倒计时三语化+`<1m` 0m 修正
- grep 验证主界面零裸英文零裸 locale 调用+防漂移源码门禁；38 文件全回归族绿

### 🔍 tl1925 资源单位与模型显示选项 A+C 收口（60 处矩阵全核验）

- **字节统一 formatBytes**（M1-M17：WS/RSS 显式标注+进程树合计行+MiB/KiB 清零+HeapAlloc 误译修正+下载进度去重 mb()）
- **百分比四档对齐**（P1-P25：上下文三路分裂消解——145%/23%/截顶 100% 统一走 resolveContextDisplayMetrics；**64KB 目录注入刻度字节÷Token 异量纲修正** 51.2%→15.4%；**OpenCode Go 配额统一已用%** 消同屏方向相反；null 诚实显 `—`；缓存命中率统一 1 位小数+80/60 色阶）
- **模型名 modelRefLabel 三档扩展**（D1-D15：修通触发钮查表 miss+多斜杠截坏 `openrouter/anthropic/claude-sonnet-4` 不再截成 `claude-sonnet-4`+UsageStats 裸 slug/裸英文 default 消除）
- **effort 统一 EffortMenuDomain**（E1-E11：修设置页内置协议全置灰/远程双「自动」重复；删死码 EffortSwitcher.tsx 与 StatusBar.modelLabel；ToolCard effort i18n 修正）
- **选项 C 门禁**：新增 `check-display-consistency.mjs` 12 规则（9/9 破坏即红自测）接入 check-all-parallel（门禁 14→15 项）

### 🤖 tl1927+tl1928 任务面板子代理两件（rx 新立项）

- **tl1927 详情补输入框**：复用左侧 SendSubagentMessage 同源通道零新协议（抽共享组件 SubagentMailComposer）+canSendMessage 语义守卫（已结束/翻转立即卸载+只读脚注）+三语过时文案退役三组键；117 断言测试
- **tl1928 流式渲染诊断+双层修复**：诊断两层叠加（Go merger 内容 delta 共用 250ms 攒批窗+渲染层详情视图 2000ms 轮询丢弃实时推送）→ 事件层拆 50ms delta 窗专供内容+渲染层内存态流式纯合成模块（首快照前零延迟+落盘去重+防误杀）+详情页/主区回放面接 Transcript live 通道；顺手修 tl1912 调度隐患（首非零 TPS 心跳不再被 0-rate 相位切换抢占）；45 断言含破坏即红

### 🛡 tl1923 Sentinel 禁用警告改造（A+C 用户拍板）

- **载体取证实锤**：重放载体=planner-display sidecar（非三件套本体）；**A 不落盘**：`event.Event` 加 Transient bool（hostAnnounced tl1712 先例）+Emit 与 tl1400 去重零改动（重启后首装告知一次保留）+turn_events 短路+display buffer 跳过写+读侧逐字过滤存量行（17293 行实测仅 2 命中将隐藏）
- **C 设置页常驻指示**：sentinelDisabledRules 只读回读双快照（无 setter 不动配置语义）+安全/成本控制卡只读行三语+空集合面；验收 5 条全 PASS

### 🎯 tl1898 打回修复（用户实测不能拖拽）

- **真凶实锤**：`touch-action:none` 只写在 dragging 态——Pointer Events 规范 UA 在 pointerdown 时刻按当时 touch-action 决定手势归属，中途改 CSS 无效；真机 rest 态 auto → WebView2 判滚动 → pointercancel → 拖拽永不激活（合成 jsdom 绕过 UA 手势层故 31/31 全绿不代表真机——**判例：手势类交互必须真浏览器层验证**）
- 修复：touch-action 上移 rest 态+容差按 pointerType 分级（touch 12px/mouse 6px）+拖拽期 contextmenu 屏蔽；Playwright Chromium+CDP `Input.dispatchTouchEvent` 真实触摸管线验证 9/9 全绿（修复前反证双杀）

### ✅ tl1921 tl1908 上浮 3 真实缺陷独立小修

- ①labFlags 补回 tl1741 merge 冲突丢失的 reportFrontendLog 第 3 实参（20 个 flag 模板串）
- ②tl1277 回补主题包 6 条 `!important` 补 `:not(--takeover)` 排除选择器（接管按钮底色不再被覆盖）
- ③tl1472 goal_created/goal_disarmed 前端漏接补映射+三语（17→19 键）；三对应测试转绿（27/8/44）+baseline 8→5 收缩

## 📊 门禁与测试读数

- check-all-parallel **15/15**（新增第 15 门 check-display-consistency 12 规则）；integrity 858–865/858–865（随件锚换代+登记）；棘轮 122=122；token 契约 379；tsc 0；bundle 四线终版 705.5/414.9/3466.9/1511.2（tl1922+tl1925 两支各自自抬后合并线统一落棘轮取大者）
- 各支定向读数：tl1921 三测试转绿（27/8/44）+baseline 收缩 3；tl1925 矩阵 60 处核验+新门禁 9/9 自测；tl1914 21/21；tl1927 117/0；tl1928 45/0+双层验证；tl1924 15/15+grep 主界面零裸英文

## ⬆️ 升级提醒

- **tl1901（包133 已含）安全姿态**：CDP 默认关——升级后可在设置 → 本地服务 页核验
- **tl1922 计费修正**：2027-01-01 起 DeepSeek 节假日计价正确（不再误 2×）；混币显示分列不再相加
- **tl1913/tl1924 显示口径**：中文 tok/s 估算上升、工具卡完成耗时改可读格式——属预期修正
- **tl1928**：任务面板子代理输出改逐段流式（观感与主对话一致）

# Reasonix Fork 桌面版 1.38.3-20261219-1830 — Release Notes（包164 内部包）

> 基线：包162/163 合批 = `desktop-v1.38.3-20261219-0500`（正式 Release，出包点 900fcda390）。
> 出包点：`main-v2-stable` tip = `5262811cc1`；范围 900fcda390..5262811cc1 = **10 支滚合**（+integrity 锚换代随件 1f48301f39+repolint 逐滚随件群）。

## 本包主线：GC 联调前置件 + 观测基建二期 + 体验修

### 🤝 GC 联调前置（tl2355 旗舰）

- **feat-tl2355**（merge 6a240047b8）：TURN_STARTED 事件携带 `userMessage{id,role,content,timestamp}`——wire 增量（可缺席）+链A admission 穿线（早于落盘，id 空=append 才 mint 既有语义）+链B run_loop 填充（与落盘行共用 durable id，ledger 抑制重复投递）；破坏即红三面红→绿实证+新测试 7 绿（eventwire 2+control 3+agent 2）+agent 812s 满载+三 GOOS+tsc 0。GC 端（tl2354）已按契约实施，联调候本包装机；代理模式透传链已核查（remote pump→serve /events→eventwire 唯一序列化→RawMessage 整帧透传，直连/代理两通道自动携带）。
- **feat-tl2356**（merge ea5b8102be）：K9 身份闸前端字段失配对齐——核实实锤=wire 键 `messageId`（eventwire/event.go:62）而前端类型声明误写 `msgId`（types.ts:519）+useController 4 消费点同错+测试 fixtures 同错自洽=既有测试全绿的真通道假绿根源；`e.msgId` 恒 undefined→K9 门无条件放行恒走 legacy 启发式→tl2256 双绘防护与同文误杀防护双双失效。修=前端消费侧对齐真键（wire 契约不动）；红→绿实证 7 FAIL→96/0（三套件）+R3 真实 twin_fold_by_id 折叠日志+邻接 13 套件全绿+tsc 0+bundle 门 10/10。随件 no-drip 抬线 d9042bfb90=deferred 本地预算线 900→934.2 KiB（base tip 净树实测已 933.3 超线，照包144 棘轮先例 +1.0；CI 线 950 不动）。

### 🔭 观测基建二期（tl1980 四模块）

- **feat-tl1980**（merge ca66c2b6c2）：①脱敏体系 internal/obsredact（凭据/密钥对/Windows+POSIX 用户路径规则+slog 转义形态+1MiB 行界+超长占位）三出口接线（desktop.log/desktop-alerts.log/serve.log）②metrics 趋势 TrendLog（logs/metrics/trend.jsonl 1MB×7）+TurnTraceTrend 进程级累计+metrics-trend.mjs（boot 分段/按天增量/突增检测）③跨进程 span turntrace.SpanNote/Link+serve reqTraceMiddleware（X-Reasonix-Req-Id→serve-recv 形态校验防注入）+turn-trace.mjs 多源归并跨源去重④观测面板 observe-panel.mjs 离线自包含 HTML（趋势表+sparkline+瀑布含 hop 高亮+关联树，渲染侧脱敏镜像桌面 UI 零触碰）；token 样本三出口零残留实证+脚本 41/41 绿+Go 包级全量 ok+三 GOOS。

### ⚙️ 启动加速与体验修

- **fix-tl1860**（merge 42946822d0）：config 装配三层缓存方案 B——L1 进程池（generation/失效广播）+L2 每项目拼装+L3 磁盘快照（键=sha256 内容+构建标识+结构版本；**硬边界：凭据零落盘**，.env 每次现场解析）；boot.go 接线（7 迁移+LoadBootRuntimeSnapshotForRoot，迁移锁外防 userEditMu 重入死锁）+打点行 `config: boot assembly`；LKG 回退等价 golden+装配池对偶（A 刷新→B 零污染+突变验证必红）；分支验收三层 11 用例+MCPJSON+desktop 复用族 175.6s+config 83.1s+boot 778.2s+GOOS 6/6；真机启动 8.2s 对照留装机验收读打点。
- **fix-tl2341**（merge bf95cd28ec）：rt-notice 横幅族折叠统一——rtNoticeCollapseToggle 唯一折叠工厂（CSS-only class 切换/DOM 全保留/collapsed 胶囊避让 composer/aria 跟踪/repaint 状态回退），rtNoticeMount 末尾自动挂统一 toggle=新卡默认带折叠防第三卡复发；crash.ts 私有实现删除改调统一工厂；红→绿 36/0。观察期 20261219→20270102（装机复验点=rt-notice 三卡折叠钮齐全）。随件=integrity 锚「674 折叠前端」collapseFaceToggle→rtNoticeCollapseToggle 换代登记（1f48301f39）。
- **fix-tl2348**（merge 1d5dc47019）：GitHub hover 预览卡补强（只增不减对齐 ChatGPT 卡信息密度）——①owner 头像 60px 圆角②四格统计图标+数字+标签（Contributors Link rel=last 解析/Issues/Stars/Forks）③语言构成色条（Linguist 56 色值+灰回退 top5+其他 逐段 tooltip+aria）④缓存 TTL 1h 三端点同键+增强失败缓存 null（降级仓库二次 hover 零请求）；合并树复跑 github-link-rendering 30/30+rich-link-context-menu 51/51+tsc 0+三语增量<0.1K。
- **fix-tl2350**（merge 7ee6fe93d7）：Markdown 表格末行底线折叠段偶发丢失修复（浅色复发·深色面 tl2135 同形态免疫）——定谳=截图像素扫描实锤外框底线两表全缺+左竖线中途截断（陈旧段特征）而内部横线正常=border-collapse 外框段绘制器易失；修=外框底线改走 .md-table-scroll 包装器元素边框（块绘制路径随盒子重绘）+末行 border-bottom:none 让位防双线+dark 并入 tl2135 强边框组；契约钉修前 9 FAIL→12/12+bench 145 断言 ×3（偶发 ×3 口径）+全主题 24 档+tl2135 18/18+app-shell CSS gzip 逐字节同基线（bundle 零增量）；原始偶发四种构造未复现如实申报（按截图证据链修向，装机观察候验）。

### 🧹 分包 D/E 批（tl1942 收官波）与报错指引

- **fix-tl2011**（merge b98d9dae58）：session 域 8 件拆 31 文件（13003 行，全部<800 行——纯移动+行为快照全同）。
- **fix-tl2012**（merge ee7531163b）：remote 域 3 件拆 15 文件（5516 行）+tl2065 旧卷头注释重钉随件。
- **fix-tl2328**（merge 575797c207）：工具报错恢复指引步骤化补强（接线 7 面——报错文案给的「下一步」必须真实存在口径）。

## 门禁读数（实录）

- integrity **885/885**（每滚随跑，tl2341 换代锚随件修正后）；repolint 基线逐滚刷新（末笔 5262811cc1）。
- 各支合并树定向复跑全绿：tl2355 三包 7 新测试+tsc exit 0／tl1860 config 36.6s+boot 34.6s+装配池 1.78s／tl2350 契约钉 12/12+tl2135 18/18／tl2356 96/0（42+19+35）／tl2348 30/30+51/51。
- bundle：tl2350 零增量（CSS 逐字节同基线）；tl2356 no-drip 抬线 934.2（独立报备）；tl2348 报真实增量 +2.3K（deferred 聚合预存超线申报候棘轮决策）。
- 预存申报（两边同红甄别）：control TL2222p3 时序竞速偶发／desktop instanceidentity 满载假红（隔离 ×3 ok）／tsc-test-gate 30 条漂移（tl2281/tl2274/tl2256r3 系基线树同跑同红）／theme-surface 启动红（.pw-browsers 空目录+playwright 升版）。

## 挂账

- tl2318 本体已 verified（20261218，issue#128 零码分析+回帖）；其「readBack 键五点重核」收尾代理随宿主重启灭失，候重派（P3 非阻塞）。
- tl2322 readBack 键转正观察（blocked，20270101 到期，监控归协调线）。
- deferred chunk 构成盘点候派（+76.8 溯源，出包 build 时顺手读）。

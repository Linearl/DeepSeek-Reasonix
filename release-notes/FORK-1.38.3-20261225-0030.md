# Reasonix Fork 桌面版 1.38.3-20261225-0030 — Release Notes（包169）

<!-- claims: fix-tl2433b-palette-async-replay,fix-tl2436-result-dock-collapse,fix-tl2437-rail-labels,fix-tl2438-palette-focus,fix-tl2439-inbox-read-first,fix-tl2440-first-connect-recovery,fix-tl2441-visual-rules,fix-tl2442-waiting-feedback,fix-tl2449-recovery-fork-notice,fix-tl2450-purpose-injection,fix-tl2451-dependabot-upgrades,fix-tl2452-index-line-cap,fix-tl2453-usecap-search-deny,pr-145-cost-currency,pr-143-minimax-effort,pr-140-midturn-compact,fix-tl2461-dependabot-version-prs,fix-tl2462-nudge-constant-on,fix-tl2463-sender-avatar,fix-tl2464-chat-height,fix-tl2465-usage-card-remove,fix-tl2467-steer-refcard,fix-tl2468-mimo-token-plan,fix-tl2469-usecap-cr-injection,fix-tl2470-verification-loop,fix-tl2471-archived-shell,fix-tl2431-analyzed-mark -->

> 基线：包168 = `1.38.3-20261223-2100`（ancestry auto 推导）。
> 出包点：`main-v2-stable` tip=e72d6202b2；范围 = 2100 之后 **27 支滚合**（史上最大包：桌面体验 9 + 需求报障 5 + 执行引擎 5 + 安全质量 8）。

## 桌面体验九件

1. **缓存调优/底栏/侧栏/信箱四件体验评估收口**（tl2436/2437/2439/2464）：本轮结果收拢折叠一行化+底栏默认 18→6（面板池可加回）；侧栏窄宽度三档容器查询契约（≤304 窄档完整标签）；信箱维护区收进「管理信箱」折叠区+阅读位置锚定；高分辨率下聊天视图不再大片空白（.channel-chat 撑满父级）。
2. **命令面板双件**（tl2433 重放+tl2438 链式）：异步刷新保留搜索词/焦点/键盘选中（重放版干净落地）；曾开常挂载+退场即交还键盘焦点+inert/aria/JS 门三层拒收+graphite 主题退场修复。
3. **统一视觉规则**（tl2441）：信息层级/状态语义非颜色通道/焦点环三落点 token 化（color-ratchet 122 持平零裸值）；DESIGN.md ⑤章节沉淀检查清单。
4. **等待即界面**（tl2442）：9 处平滑滚动减动统一（motion.ts scrollBehavior 两态）；ResourcePanel/TasklistPanel 忙碌表态+失败重试；四面板退场收编 120ms fast 档；resident 会话切回秒切恢复。
5. **聊天发送者头像**（tl2463）：会话与人类双侧头像+自定义（96px PNG 规一化），群聊详情开关默认关；Image→initials→icon 三级回退。

## 需求与报障五件

6. **首次接入失败可恢复**（tl2440）：错误四分类+重试/改配置/放弃三出口；写入审批讲清目录/期限/后果（主目录警告紧邻确认）。
7. **recovery 分叉显式告知**（tl2449）：分叉即横幅卡（warn 级，分叉事实+历史范围读数两向文案：不含分叉点前 N 条明写）+「查看版本」谱系入口（可切回）；toast 文案主语纠正（去「所有内容均已保留」误导）。
8. **归档空壳对话修复**（tl2471）：投影对账——任意滞后快照不得把已归档 topic 插回 Global 分组；批量/force 入口并入修复；还原即自愈。
9. **steer 消息引用卡片**（tl2467）：mid-turn 插话中 [N] 渲染会话引用卡片（悬停/跳转/重开识别同用户消息）；有卡才剥头，复制保真；notice 语义不变。
10. **崩溃报告已分析标记**（tl2431）：eventId 级标记持久化+横幅徽标+「再次分析」话术；重复分析 Info 打点；现场文件零删除。

## 执行引擎五件

11. **会话职责注入 system prompt**（tl2450，用户拍板口径收紧版）：职责段池外 per-session 现拼（复用池恒不含，A6 复用不串对偶）；新会话启动注入，旧对话只在全局压缩后刷新（withDuty 显式判据，Resume 面不注入）。
12. **stalledIntentNudge/standardContinuation 常开收口**（tl2462）：三 toml 键+死接口三层清（tl1741 先例「清分支优于写死 true」）；功能本体不动（有界 nudge+ExplicitFlow 全保留）。
13. **/compact 直通压缩**（tl2460，PR#140）：轮次运行中工具轮间隙执行，不经模型语义理解。
14. **记账死循环修复**（tl2470）：complete_step verification 三方案齐做——operation_id 透出+turn 边界自动关联+env 容差快速通道（防冒领）。
15. **use_capability 传输层 \r 注入修复**（tl2469）+**只读代理搜索拒绝修复**（tl2453）：SSOT 值面 CR 剥离双层接线；只读/规划器 search 与 list/inspect 同构放行（可见范围不放大）。

## 安全质量八件

16. **Dependabot 告警全清**（tl2451+tl2466）：parse5 DoS(high) 8.1.1 override+hono 三 workers 升版+domutils 6 条清零（audit 6→0）。
17. **五支版本 PR 合并**（tl2461=PR#136/137/138/139/141）：mermaid 13 大版本契约 10 语料探针平价（SVG foreignObject 6→0 更优，deferred −78KiB 净改善）+npm 8 包+go 8 包+codeql-action。
18. **MiniMax effort 五档统一**（tl2459，PR#143）：移除 M3 二元判定与模型白名单。
19. **零价段币种中性**（tl2458，PR#145）：无定价模型不再污染会话币种显示。
20. **记忆索引线三线上限统一**（tl2452）：renderQualifiedIndexLine 复用 150 上限常量（零平行常量）+防分叉门禁。

## 门禁读数（实录，合并点与分支终态）

| 门禁 | 读数 |
|---|---|
| 27 支逐支三证 | 27/27 ANCESTOR_OK（tl version lock SSOT 锁定 released） |
| 合并点 integrity | 逐件 899/899（tl2465 锚随件换代守护逮住漏登记实证） |
| 合并点 repolint 严格 | 每件 EXIT=0 clean；棘轮收敛均 no-drip 独立 commit（file-size 177347/complexity 2802/TranscriptCards 收编/controller 8841） |
| 合并点 bundle | 逐件 10/10 PASS；deferred 940.1（净改善件 −78.3 后叠加）；zh-TW 150.8；pre-push hook repolint 拦截实录 1 次（tl2467 前端 per-file 顶破，滚合点收编） |
| Go 全量 | desktop/config/agent/boot/control/memory/evidence 逐件在案（隔离缓存 go-test-iso；预存环境红清单申报候立案） |
| 前端套件 | 逐件 tsx-test.mjs 全绿（tl2441 39/tl2437 32/tl2433 52/tl2438 97/tl2442 87/tl2463 87/tl2467 32 等）；tsc 基线外 39 条全在他件预存 |
| golden | boot golden tl2450 收紧版随支再生成（provider 可见面，TestGoldenBaseline 验证模式绿） |

## 装机验收交接（协调线）

1. 缓存调优卡/底栏精简/侧栏窄档：默认视图变化点对照（2436 底栏 18→6 面板池可加回）
2. 命令面板：退场动画+焦点交还（Esc/遮罩/跳转三路径）；异步补充不丢词
3. 信箱：管理折叠区展开/收起；阅读位置锚定
4. 高分辨率：聊天视图满高（>780px 视口）
5. 头像：群聊详情开关（默认关）+双侧头像+上传自定义
6. 分叉告知：构造 recovery 分叉场景看横幅卡+查看版本入口（真机 ×3 留验证线，机制级自动化已替代）
7. 职责注入：新会话带 purpose 后首轮请求 grep session-duty 段；复用路径不串（A6 已自动化）
8. 常开收口：旧 config 带三键启动不报错；实验室无 nudge 开关行
9. 崩溃报告：分析后徽标+再次分析话术；重复分析 Info 日志
10. mimo 额度：tp- key 配置后额度卡显示（真机留验证线，mock 已钉）

## 遗留与候案

- tl2450 Resume 面收紧后 /new /clear 基座 reload(false) 推论偏差已申报（语义更正确）
- 候立案：tl1367 源码钉改新卷（tl2011 拆卷漏跟）/tl1066+tl2413-inbox-queue-guard 基线预存红/Go test 慢盘环境红清单（root acp/agent/boot 10m timeout）/分类器 env 前缀盲区（tl2470 申报）/live⊂disk 反方向 adopt 通道（tl2449 路线③候选）（Go test 慢盘环境红部分已登记 known-failures.json，其余候立案归各自任务台账）
- tl2448 段2 pane 开关行用户目击终确认待回收

# Reasonix Fork 桌面版 1.38.3-20261226-2030 — Release Notes（包170）

<!-- claims: feat-tl2514-precise-history,feat-tl2515-targeted-delivery,feat-tl2516-pending-snapshot,fix-tl2508-injection-ssot,fix-tl2474-gateway-todos,fix-tl2474-p1p2,feat-tl2473-image-gen,fix-tl2500-responses-roundtrip,fix-tl2487-test-hit,fix-tl2502-startup-slow,fix-tl2493-local-server-first,fix-tl2494-model-pill,fix-tl2495-inbox-pill,fix-tl2496-draft-pill,fix-tl2510-truncated-tooltip,fix-tl2511-sidebar-max400,fix-tl2485-steer-badge,fix-tl2482-inbox-sticky,fix-tl2481-mimo-yearly,fix-tl2480-avatar-presets,fix-tl2464r-chat-padding,fix-tl1234-computer-use-hook -->

> 基线：包169 = `1.38.3-20261225-0030`（ancestry auto 推导）。
> 出包点：`main-v2-stable` tip=b50cc1b8ec；范围 = 0030 之后 **22 支滚合**（多端协作 4 + GC 网关批次 1 + 执行引擎 3 + 性能稳定 1 + UI 交互 11 + 基建 2；另有 GC 端 APK 侧五件随 GrandCouncil 仓独立出包，不入本包 claims）。

## 多端协作四件（RX×GC 联调基建）

1. **按项目和会话精确读取历史**（tl2514）：显式 `?session=` 未命中/跨项目 definite miss 404 绝不退回前台会话；无参 history 400 session_required；歧义 409；bindVersion（writerInstance#generation）进 /tabs 与 open，close/cancel 过期 409 bind_conflict/turn_changed 零副作用——标签重绑/换回合冲突下操作目标可校验。
2. **桌面定向投递与查收**（tl2515）：网关 POST /tabs/{tabId}/inbox + GET /tabs/{tabId}/inbox/receipt；桌面提交三重围栏（捕获核实→最终入队处重捕对比→ExpectedSessionPath），拒收即终局不转投普通项目；同键换目标 409 冲突、8 goroutine 并发同键只入 1 条；去重期限=回执 168h TTL+512 条/会话。
3. **恢复待处理请求按请求核对**（tl2516）：control 终态台账（approve/deny/answer/dismiss 决议落可按 requestId 回查的权威终态行，FIFO 512，取消/超时不写=缺席不可考）；servepool GET /tabs/{tabId}/prompts 快照与 /prompts/{rid} 对账路由；桌面桥快照/逐题作答 v2/决议对账四态（pending/resolved/resolved_unknown/unknown）。
4. **GC 与 rx 系统注入消息可见性对齐 SSOT**（tl2508）：internal/injectionvisibility 包 rules.json go:embed 唯一真相源（15 类 action/codes/leads/tags+严格加载 fail-open 降级+生成器）；rx Go 收口+前端改消费生成件；GC 下发通道 serve 端点+capability+checksum 契约（mismatch 回退 fail-open）。

## GC 网关缺陷批次（tl2474，两支滚合）

5. **/todos 转发缺口**：servepool 网关 `/p/<id>/todos` 透传真实项目（serve 端点已有）。
6. **P1 图片上传 501 修复**：网关注册 `/p/{id}/attachments`（POST）与 `/p/{id}/attachment`（GET），转发到绑定会话归属的项目 serve——GC 代理模式传图不再 501；A6 对偶：501 缺注册契约钉死（未注册路由族永不变静默 404/假 200）+200 修复红先证据。
7. **P2 Global 会话轮次恒 0 修复**：desktop 宿主 globalServePoolSessions 对 catalog 行 Turns≤0 按阶梯补算（SessionPreviewCached 优先/SessionPreview 兜底/正数才覆盖），与 /projects、/sessions 三路径同一口径。
8. **A5 Global todos 接线**：网关虚拟 Global /todos 走 attachments 同款 owning-serve 转发（VirtualSource.Todos 钩子优先保留；无绑定会话 501 显式 JSON 带下一步指引，禁静默 404）；GC 查待办前须先 POST /resume 绑定。
   遗留：A1 传图真机端到端、A3 断流定位（网关日志+真机复现）留 GC 新包装机后联调；P4 摘要重复已归 tl2501（GC 渲染面）。

## 执行引擎三件

9. **图片生成第一期**（tl2473）：`generate_image` 内置工具（MiniMax 异步任务流+OpenAI images/generations 双协议）；生图连接零新配置键（isImageGenModel 全命中判定）；key 现读轮换免重启；落盘 `.reasonix/attachments/generated-*.png` refs 协议可再附+dataURL vision 直看；`experimental_image_gen` 默认关（boot 门控+实验室 optional 档重启生效）；错误面八分支可读指引。
10. **OpenAI 官方 Responses 端点 400 修复**（tl2500，tl871 同族）：reasoning item 完整 round-trip（capture 放宽存服务端完成态 raw+回放 vendor 感知，summaryRequired 端点不回放空壳）；api.openai.com 进 summaryRequired 白名单兜底存量无 raw 历史。
11. **测试验收按实际命中判定**（tl2487）：evidence 逐包归纳六类架构替代（InduceGoTestFacts 文本+-json 双流）+JudgeTestHits（go test 逐包+pytest exit 5 约定，其余运行器不可判定不猜测）；IsNoTestsRun 重写；workflow Gate 可选 require_tests any|all（旧模板零迁移，未命中落 gate_failed 不进 fixer 循环不声称通过）。

## 性能与稳定性一件

12. **冷启动慢三线索**（tl2502）：①effort 冷启预热（tab 恢复完成即后台顺序预热三项，首读命中快路径；根因=609/1161 双缺口叠加，首读被弃成本 9265ms）②settings 并发单飞（Go 侧 settingsBuildFlight 在飞合流，前端零改动；双跑根因=App.tsx 两 effect 各自拉全量）③version_change 增量评估=读侧不可行已写明代价上限（fold 写者磁盘游标候选另立项）。

## UI 与交互十一件

13. **设置「本地服务」首帧常显**（tl2493）：入口恒显+骨架三卡；experimental_local_server 开关全链退役；网关/ACP/CDP 三卡药丸开关（真实回显，逐卡 busy+seq，ACP/CDP 亮重启横幅）；配对区默认折叠隐私（QR 展开才生成+链接掩码）。
14. **模型服务药丸开关+反选**（tl2494）：服务商组总开关/列表行首药丸/全选清空反选/发现弹窗锁定已添加；纯函数按稳定 ID 集合运算（双反选恒等+默认模型不漂移）。
15. **协作信件四处药丸开关**（tl2495）：幂等去重+已读回执/圆环浮层明细/显示已隐藏改药丸（44px 热区，显式携带旧值防覆盖）；83/83 三块矩阵与对偶红线。
16. **六处草稿设置改药丸开关**（tl2496）：高速模型/authHeader/noProxy/远程 SSH/定时任务 goalMode/reuseSession 共用同一 switch 面；草稿 Save 才落语义保留。
17. **侧栏标题按需 tooltip**（tl2510，tl2483 方案 A）：orca 同款 ResizeObserver 实测截断判定（sharedResizeObserver 单例+TruncatedTreeLabel 组件）；compact 恒出原生 title 退役，aria-label 无条件保底。
18. **侧栏宽度上限 300→400**（tl2511，tl2483 方案 B）：60 组合态矩阵实测全 PASS（chat 保底恒成立/dock 无挤压/264 下限档零影响/tl2437 三档契约平移不破）。
19. **steer 技能徽章回归根修**（tl2485）：segments→徽章 JSX 组装全库收敛单份（组装点分裂+数据依赖不对称根因）；R4 新文件即红防回潮。
20. **信箱两缺陷**（tl2482）：顶部筛选区 sticky 常驻；协作中心跨视图保活已加载页/筛选/scrollTop（重挂还原零列表请求，关闭即清）。
21. **mimo 额度卡年订显示**（tl2481）：按 period 时长判窗口名（>40 天=年度，三语），缺失/非法回 monthly 不崩；plan_usage_mimo.go 拆件。
22. **聊天头像预设库**（tl2480）：内置 12 个几何/色块 SVG 预设+AvatarPickerDialog 网格（4 列）+自定义入库复用；不造第二真相源（写回既有映射）；空库降级 initials 链不动。
23. **高分辨率聊天视图留白返修**（tl2464r）：@media(min-height:781px) 留白与壳头/tools 同值对齐；仅 Hub 壳直接子级+高视口生效=≤780px 零回归。

## 基建与工程两件

24. **computer-use hook 复发补修**（tl1234，方案 A+B）：激活态持久化+模式感知放行消除每消息冷启动（普通消息 146-164ms 零 spawn vs 旧 640-699ms ×3）；宿主 stderrFor 超时文案按事件类别分流（观察类不再谎称 fail-closed）；skill 仓 bat 快路径（findstr 防 >4KB 截断）+manifest timeout 15000+11 例沙箱测试（skill_pkg 仓另行收口）。
25. **出包收尾只读核对**（tl2488）：`tl_release_reconcile.py` 三列差异对账（tl 排期↔notes claims↔versions，GC 独立交付/纯 PR/作废版本单列）；tl 版本排期 SSOT 迁 target_pack（旧版本矩阵冻结 tl2420）。

## GC 端 APK 侧五件（GrandCouncil 仓独立出包，不入 claims）

- tl2475 会话页空白/待办列表/摘要渲染与上传断流韧性；tl2476 配置健壮性（error 独占渲染+启用禁用开关）；tl2477 effort 切换断链修复（effortCommand 送达 serve）；tl2478 消息时间戳渲染；tl2479 构建信息注入 BuildConfig（versionName 可辨识装机）。
- tl2483 侧栏折行调研（产出对照报告，方案 A/B 即上两件）；tl2486 tl 返修次数聚合视图（tasklist 工具面）。

---
**质量门读数**：servepool 134 PASS/0 FAIL（主会话隔离 GOCACHE 复跑 ok 62.7s）；integrity 901/901；repolint 严格模式 exit 0（零基线增宽）；desktop 定向族合并树 ok；desktop 全包 3 红均经基线 a80de5a6a1 对照判预存/负载敏感（TestACPListenConfigRidesBothSettingsViews、TestLabBulkApplyWritesUserConfig 稳定预存，TestRebuildSessionCatalog 隔离 ×3 过负载敏感）。

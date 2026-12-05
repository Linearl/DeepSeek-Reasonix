# FORK-v1.38.3-20261205-0900（内部包）

包140 前置包：**#185 崩溃修复+可恢复崩溃屏**（用户现场两连崩止血优先）+ 包140 一波其余五支（方向 lint/M4 五档/折叠地图/appstate 两段/C 批续作随件）。tabcore 原子相链（tl2010d/D/E/F1/G）后置包141（用户拍板：修燃眉之急先装机）。

<!-- claims: feat-tl2029,feat-tl2023,feat-tl2027,feat-tl2028,feat-tl2010b,feat-tl2010c -->

> 内部包（非 Release）。基线 = 包139 构建点 `db4005d7dc33`（0235 staged）。tl2031/tl2010d/tl2024impl 在飞不进本包。

## 一、崩溃双防线（用户现场两连崩止血，本包核心）

- **tl2029 React #185 死循环修复**：根因=ContextMenu 定位 effect 的 setPosition 无同值守卫（clampMenuPoint 恒返新对象）+ 调用点 items/onClose 每渲新引用——菜单开着时宿主每次重渲（tab 切换/running tick/流式 delta）必 +1 嵌套 commit，风暴累积过 50 熔断全树；与装机现场 minified 栈逐支吻合。修=sameMenuPoint 值守卫（AnchoredPopover 同族惯用法）+ items 摘 deps + onClose useCallback；**Profiler commit 计数钉死 20→10 破坏即红**；474 处同机制全仓扫描无漏网。
- **tl2030 崩溃屏可恢复化**：ErrorBoundary 改可重置——「恢复界面（不中断后台任务）」按钮落展开报告面重启键左侧（用户现场定版），点击 resetKey++ 整树重挂载=bridge 重订阅+tab.hydrate 全链重走，**引擎与后台任务不动**；同帧 1.5s 再崩回退全屏报告模式（恢复按钮隐藏）防死循环；初始横幅保持原样（一键分析/复制）。
- **装机提示**：装上本包后，右键菜单开着时切 tab/流式更新不再白屏；万一再撞渲染错，展开报告点「恢复界面」即可，**不用重启、后台任务不中断**。

## 二、分包重构 C 批续两段（tabcore 链前置铺垫）

- **tl2010b appstate Group-2 全量**：17 主类型+9 伴生下沉 appstate_types.go（ConfigSnapshot/PendingUpdateTarget/WakeArbiter/EffortPhase 系等）——**app.go 出边 51→37（-27%）、巨簇 301→299**。
- **tl2010c appruntime 包落地**：EventChannel 常量真相源下沉（main 留别名）+ BootContext 纯函数下沉 + tabcoreHost 15 方法接口设计定稿（main 侧可编译形态）——**四包之三达成**（procutil✓/appstate✓/appruntime✓/tabcore 半）。
- tabcore 本体=不可再分原子相（198 符号闭包+91 文件改名波强制同 commit），tl2010d 整段预算后置包141；宪法 D14 依赖方向机械钉已随 tl2027 在位。

## 三、独立修复

- **tl2028 MiniMax-M4 effort 五档识别**：IsMiniMaxM31→IsMiniMaxEffortScale 推广（m3.1*∪m4*）+ api.minimax.cn 域补齐 + capability 四调用点（含 wire 映射）+ boot 校验 + config 文案——探针 14/14 PASS（M4 五档过/disabled 拒/M3 仍拒/M3.1 回归/.cn 同五档）。
- **tl2023 折叠地图最小形态**：折叠回执卡展开体笔记 #n 源位置可点，点击滚动到本折原文段（卡片顺序承载区间映射；纯前端零 wire；39 断言+破坏即红）。
- **tl2027 desktop 依赖方向 lint**：desktop-dep/desktop-shell-symbol 两规则挂 layers.go + 指纹基线快照（9 条豁免）+ 指纹专用门防 -update 吸收——活体破坏即红实测 exit1（宪法 D14 机械钉②）。

## 四、随件

- manifest 重钉×3（tl2010b 9 处/tl2010c 现值未漂/tl2010b 合并 app.go 5 锚漂 1——722f1581b0）；
- theme 三测试调用点跟改（Middleware 去方法化）+ WakeLedgerFor 签名随下沉同步（a71d41a64d）+ bridge 检查器两处映射迁新域；
- 出包前置门禁实录：claims 校验/architecture clean/integrity 864/864。

## 已知事项

- tabcore 原子相（tl2010d）/D/E/F1/G 批后置**包141**；tl2031（收起态 tok/s 徽标）/tl2024impl（漂移检测）在飞随包141。
- 预存红沿用：sessioncatalog repair / store 拼写警察 / beacon 断言文案 / diet 钉子 fixture / TestConnectionReuseBaseline（tl1327 域）。

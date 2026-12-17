# FORK-1.38.3-20261217-1035（内部包）

包158：**GC 桌面代理模式收官（审批/回答透传+分组树显示治本）+消息阅读体验四件+工具面聚合（100→89）+events 老化转正+死码清理批**——全批 24 号收官，21 支滚合（20 特性+CLI 文档）。

<!-- claims: feat-tl2191,fix-tl2189,chore-tl2261,feat-tl2173,feat-tl2232,feat-tl2178,fix-tl2287,feat-tl2274,feat-tl2281,fix-tl2262,feat-tl2278,feat-tl2279,feat-tl2272,feat-tl2222p3,fix-tl2131,feat-tl2293,feat-tl2205,fix-tl2265,feat-tl2273,feat-tl2266,cli-arch-docs-20261216 -->

> 内部包（非 Release）。基线 = 包157 出包点（20261216-1530，tip 81510cdacb）。

## 一、GC 桌面代理模式收官（「GC 可用」Release 主体）

- **审批/回答透传三端点（tl2222 阶段3）**：approve/deny/answer 三端点+TabAction 骨架透传设备身份+鉴权矩阵扩展+PendingAskQuestions 只读快照+requestId 幂等缓存+409 诚实错误码族+tl2081 信件留痕——GC 远程接管从「只看」到「可操作」，退役门三件套 rx 侧闭环。
- **分组树显示治本四件**：manifest `ProjectState.Group` 键恒在（tl2266）+ `GET /tabs` 补 group 字段（tl2265）+ **归属同步写入 organization 治本件（tl2293**：前端归组从只写 localStorage 补全为 catalog 同步写+旧数据迁移停写）+扫码连接地址三合一（tl2205：下拉可视化+齿轮管理面+地址簿，legacy 迁移）——桌面归组一次，GC 分组树即可见。

## 二、消息与阅读体验四件

- **消息日期分隔条（tl2272）**：今天/昨天/绝对日期分段，跨天出条同日唯一，虚拟列表不漂移。
- **tab 切换滚底修复（tl2287，P1 滚动族）**：切回 tab 恢复瞬时定位（tailLandingPending 状态机+smooth 动画 landing 豁免），流式 smooth 逐字节不变。
- **贴底回弹根治（tl2131，五波复发族）**：贴底态判定补「近底停驻」真空带（gap≤96px 判贴边停驻，向上 passive restore 拒写+零位移重锚），反复拽回模式终结。
- **@ 会话指针引用（tl2173）**：Composer @菜单新增 sessions: 项+通讯录二级面板（搜索/键盘导航/短 id 消歧），发送只传指针不注入内容，chip 可移除去重。

## 三、工具面聚合与治理

- **工具三组合一（tl2178）**：lsp 四合一/channel 七合一/rename 三合一（聚合件 action 剥壳转发+旧名弃用别名过渡），**工具数 100→89**，catalog 撤出 14 旧名。
- **死码清理批（tl2261）**：turncontrol 死包删+179 零引用垫片删+runway_shadow 影子账户全链删（比任务书深两层）+fork-integrity 负向锚防回流。
- **events 老化转正（tl2279）**：删 agingScan/archive 两级开关改达判据自动归档（>30d∧超 cap→zst），tombstone 兼容+护栏全留（限流/白名单/打点）。
- **repolint 进程枚举三锚（tl2278）**：ticker×全系统快照/循环内 tasklist/轮询上界三类红线入 CI 门——tl2258 实测 85.5% 单核无门禁存活判例的防复发门。
- **崩溃上报端点门控（tl2262）**：crash.reasonix.io 已死域，`[telemetry]` 门控默认停发（四发送面收口）+pending 队列 cap10/TTL14d+手动面置灰三语。

## 四、桌面 UI 改进六件

- **统一 toast/通知层（tl2274）**：noticeQueue 共享 store（三族分区+id 去重 upsert+TTL sweep+同屏 cap5），三面板外壳零改动。
- **任务面板可视化（tl2281）**：统计子卡片条形↔饼图切换（conic-gradient 零依赖）+跨会话记忆+命中/全库真总数计数。
- **信件页 combobox（tl2232）**：发信方/收信方下拉支持搜索（可搜索 combobox 替代手滚）。
- **接管横幅遮挡修复（tl2189）**：fixed 浮层改 in-flow 挂 chat-pane 顶（结构性不可能再遮）+30s 无交互折叠呼吸 chip+可拖拽持久化。
- **自动保存 stale 静默让位（tl2191）**：自动保存撞上写权限转移瞬态不再弹错误横幅（预期行为非故障），真失败仍提醒（对偶用例守护）。
- **reduced-motion 门补强（tl2273）**：CI motion 门补 animation 半边断言+内置 web UI 三页补全局块。

## 五、CLI 架构文档（tl2282）

CLI 架构文档三件套（docs-only）。

## 升级提醒

1. 装机验收清单见台账《包158出包台账与交验板-20261217》：GC 分组树显示（桌面归组→GC 可见）/阶段3 审批透传/日期分隔/滚底/工具聚合数（100→89）为重点复验点；
2. 工具聚合后旧工具名进入弃用别名过渡期——依赖旧名的自动化流程请逐步迁移到聚合件新名；
3. 内部包（非 Release），不推送 tag/CI。

## 安装

staging 内部安装：`restart_update` → `set_target "staging"` → `execute`。

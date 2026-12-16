# FORK-1.38.3-20261216-1530（内部包）

包157：**大目录断连根治+上下文读数千倍加速+持久消息 id+投影/投递双结构解+进程树降频+计划内退出登记+图片 50MiB 闸**——调研批次 9 件全落地+tl2188 装机返修 R8/R9。10 支滚合。

<!-- claims: fix-tl2188r8,fix-tl2188r9,fix-tl2264,fix-tl2258,feat-tl2257,feat-tl2259,fix-tl2255,feat-tl2256,feat-tl2260,fix-tl2277 -->

> 内部包（非 Release）。基线 = 包156 构建点（20261216-0820，tip 651d59696a）。

## 一、远程大目录断连根治（tl2188 R8+R9·装机实测复发返修）

R8：heal 门从「首触限定」放宽为**有界退避重建**（初始+立即+2 次 paced=4 次建立封顶，250/500ms 退避，零风暴）；R9：**尾斜杠等价形态透明自愈**——NAS 迁移换硬盘后服务端对裸路径 OPENDIR/STAT 稳定崩、尾斜杠稳定活（22 秒同窗双向对照实锤），预算穷尽后自动换 `dir+"/"` 重试，用户侧零感知（fallback 打点装机可见）。续页撞断连如实报错走前端重试（内联自愈撤回：重建返回头页=错页）。装机复验：列大目录/展开 anc_data 自动恢复，日志见 `opendir trailing-slash fallback result=OK`。

## 二、GC 手机端可用性（tl2264）

虚拟项目（Global）`POST /p/global/inbox/items` 补齐（复用 inboxGate 注入链：202+receipt/Source 标记/无会话诚实 409）——GC 给 Global 项目发消息不再 501。

## 三、性能两件（实测读数驱动）

- **上下文读数按会话版本号缓存（tl2255）**：读数/投影校验 verdict/消息快照三层 memo（version 键控+并发单飞），长会话基准 8000 条 **67.4ms→71.4µs（≈944×）**；零 sidecar 变化纯消费侧。
- **进程树轮询降频（tl2258）**：每条 shell 命令的进程树跟踪 10Hz 全系统快照（实测负载 85.5% 单核，多代理并发自我强化放大器）→ 500ms 轻枚举+GetProcessTimes 留给 kill 时刻+records 活树剪枝，**实测 4.68%（18-21×）**。

## 四、结构解两件（复发族根治）

- **持久消息 id 下沉数据层（tl2256）**：eventwire/HistoryMessage 投影面透传+take-once slot 时序桥（announce==落盘同一 id）+前端 K9 单键幂等闸（带 id 跳过文本孪生，无 id 旧数据逐字节现状）——双绘/漏渲染族（10+ 件）从启发式堆叠转身份驱动；sidecar 零口径变化。
- **计划内退出登记表（tl2259）**：`internal/plannedexit` 单一登记（一次性消费+TTL+水位+跨进程 filelock），崩溃判定器唯一化只认「无登记的消亡」——崩溃误报族 5 件（tl847/873/876/1002/1530）的分散豁免全部收编；healthy 相位消亡改判崩溃（装机初验关注项）。

## 五、观测与投递两件

- **投影写口对账断言（tl2257，只观测）**：canonical 改写 10 条 sidecar 持久化出口挂点，落盘后 projectionValid 必真否则 ERROR 打点（检索键 `ERROR + tl2257`）——观察期重点=recall_ledger/receipt_blocked（无前置门）。
- **持久投递编号+统一恢复对账（tl2260）**：inbox 条目可选投递状态字段+按 id 精确销账+统一 reconcile 钩子（五形态注册，引导重放/漏清扫族根治）；residueMatcher 退役观察保留 legacy 兜底。

## 六、图片附件 50MiB 预算闸（tl2277）

既有 64MiB 单件上限对齐 **50MiB**（mimo 上限口径）+粘贴/剪贴板/截图/拖拽/文件选择/channel/serve 上传**10 条桥路全部过闸**（修 OS 路径拖拽静默降级 bug+serve 上传对齐）+前端 file.size 预检+三语提示；存量 >50MiB 件组装时诚实注记不静默。引用化（file-ref）维持不做。

## 升级提醒

1. 装机验收清单见台账《包157出包台账与交验板-20261216》（tl2188 零 EOF/tl2256 不双绘/图片闸/tl2260 引导不重放/tl2259 误报面五复验点）；
2. tl2259 起崩溃判定只认「无登记的消亡」——healthy 相位消亡将**首次如实面呈**（过去被静默吞掉），初验期报告量可能上升，属预期；
3. 内部包（非 Release），不推送 tag/CI。

## 安装

staging 内部安装：`restart_update` → `set_target "staging"` → `execute`。

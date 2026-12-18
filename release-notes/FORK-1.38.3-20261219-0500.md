# FORK-1.38.3-20261219-0500（内部包）

包162：**双绘三轮返修收官（assistant 正文面双源收敛）+扫码 QR 缺端口修复+会话指标紧凑布局+解析容错加固+安全批收官波（path-injection 波4 长尾 83 条）**——4 支滚合+波4。

<!-- claims: fix-tl2270,fix-tl2325,fix-tl2344,fix-tl2256r3,feat-tl2296w4 -->

> 内部包（非 Release）。基线 = 包160 出包点（20261218-0950，tip ac09ec6634——包161 GPT 线件 tl2314/2290/2291/2324/2320/2308/tl2326 已随主线滚合在 0950..ac09ec6634 区间外单独出包说明：GPT 线件经包161 批次滚合线直提，本包基线仍以 0950 起算覆盖 160 后增量）。

## 一、双绘三轮返修收官（tl2256 R3，P1）

**根因（file:line）**：合并点（history_rebase/history_prepend）上 **assistant 行是唯一无跨链判定行种**——live `a:<turnId>:<ordinal>` 与页 `he:/h:` 永不碰撞→retainedLiveTail 全保留→同文本两份 msg__body 同构气泡；触发链=turn 结算清 activeTurnId/live（a:* 留尾区）→投影器 reset/epoch 翻代/tl2313 空闲刷新→rebase（与包161 装机复现同路径）。

修=①水合 assistant 行透传 durable messageId（三转换点，wire 半边 R1 已就位）②surfaceAdmission 新判定 assistantLiveRowPageTwin（id 优先+multiset 差集增长证据签名孪生+配额上限+streaming 硬护栏=漏流式结构性防线）③rebase 全量/prepend 首页落空前缀接线④退役观察清单第 9 项。R3 dual-render 35/35（修前 7 红）+DOM 4/4+四轮返修共存全绿。**遗留如实交底**：重放物化路径 assistant 面未闭（需回合 GUID 上水合行，动持久化违 DP-0032，候 wire 扩展一并收敛；现场证据链不含此形态）。

## 二、扫码 QR 缺端口修复（tl2325，P1）

buildServeConnectURLFromBase 出口内新增 appendServeListenPort——裸本地主机无显式端口→补「**当前监听端口**」（真源=status.port 动态读零硬编码，改端口重启刷新即生效）；显式端口原样；tunnel 域名不动。与 tl2316R2 resolveBaseScheme 正交半边（先拼头后补端口）。四形态断言+三出口一致（QR svg/展示 code/剪贴板同源 qrURL）。

## 三、会话指标自适应紧凑布局（tl2344，P2）

前四项（命中/费用/时间/请求数）两两装 summary-pair+换行判定 flex:1 1 max-content（tl2343 同款）+min-width:0 收缩兜底+中缝竖线伪元素化+≤319 容器块移除 summary 条目。bench 真浏览器 37 例全绿（大额费用≈¥1,234,567,890.12 逐字完整@222px 四行退让）。方案差异登记=min-width 等宽与内容判定 Chromium 不可兼得取内容判定优先。

## 四、安全批收官波（tl2296 波4）

path-injection 长尾 **83 条**（76 唯一 sink 点/26 文件/19 域）→DotDotCheck barrier 50 函数+taintentry 累计 **296**（波1 151+波2 152+波3 62+波4 83=**448/452 条全域治理**）；checkpoint 域 9 条正确跳过归 tl2317 形态适配面（零码实核：desktop 域 153 条已被查询原生识别转 fixed——"125 条未消"为旧扫描误读失败模式⑦）；唯一真漏 config/path_access.go 2 函数补漏+预防性登记随件。

## 五、测试与门禁（tl2270）

kill_windows_test 注释语义与 os/exec 行为对齐（cmd.Wait 只等直接子进程——go1.26.3 官方文档核实）+断言补强改 PID 直证孙进程死亡（原「Wait 8s 返回」证明不了树杀净）+同类扫描漂移仅 2 处均已修。

## 升级提醒

1. **覆盖安装即可**：数据/会话/记忆目录完全兼容。
2. **path-injection 治理全域收官**：波1-4 共 448 条，CodeQL 重扫后 open 预期仅余 checkpoint 9 条（barrier 形态适配面）+js/xss 小尾巴。
3. **内部包（非 Release）**，不推送 tag/CI。

## 安装

staging 内部安装：`restart_update` → `set_target "staging"` → `execute`。

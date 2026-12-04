# FORK-v1.38.3-20261204-1435（内部包）

包138：ranges 族收口（载体改造+recall+命名清理）+ sqp 二批（CodeQL 双 error 真修+dompurify 抬钉）+ 遥测客户端全链 + 测试卫生。

<!-- claims: feat-tl1990,feat-tl1979-r2,feat-tl1996,feat-tl1992,feat-tl1993,feat-tl1995,feat-tl1999,feat-tl2000,feat-tl1998,ea07a22d1c,cec220048b,99f76de686 -->

> 内部包（非 Release）。基线 = 包137 构建点 `957a018c50`（2332 staged；远端已推 `cec220048b`）。

## 一、ranges 族三件（摘要请求载体 + recall + 命名）

- **tl1992 摘要请求载体改造（追加式）**：折叠摘要请求从独立全价请求改为主对话追加式（前缀缓存命中，折叠段只付缓存读价）；指令+笔记响应**零落主记录**（canonical/transcript/投影三处零残留）；E3 turn/恢复四组合 + 中断回退零模型调用（canonical 从不修改，回退=丢弃笔记恢复视图）；**组卡 5→2**（第三轮拍板：veto 开关退役、模型始终有选择权、E11 合并式征询为唯一折叠路径、`ranges_fold_reminder_veto` 键退役走 1954/1933 先例）；E7 笔记带源位置引用 #n；E9 折叠全链路日志（断链即红）；E12 thinking 双保险沿用。
- **tl1993 recall 增强**：ranges 折叠段纳入召回检索——消费侧兼容三层（指纹差分 folded/visible 分解 + 搜索排除可见段 + 笔记 ref 越界诚实拒因，先红后绿）；**机制勘误**：任务书原病根假设（折叠不推进 CoveredCount）被实机复现推翻，真病根 = E7 ref 视图坐标与 recall canonical 坐标错位；零 sidecar 新字段。
- **tl1995 DAG 命名遗留清理**：session_dag.go → session_eventlog.go + 全仓 dag 字样清理（纯改名零行为；workflow 真 DAG 域 128 行按三类裁定保留；缓存键能不改就不改）。

## 二、sqp 二批（GitHub 告警收口）

- **tl1999 CodeQL 双 error 真修**：#347 降级日志改常量族字符串（无值绑定 type switch 斩断 ctrl→日志数据流）；#342 DotDot barrier（查询源 TaintedPathCustomizations.qll 认可形状）——tl1972 两招失败原因已机制级写清（inline 注释不被认可 / HasSuffix+os.Stat 不在 SanitizerGuard 清单）；合法覆盖+恶意穿越双向用例。
- **tl2000 dompurify 抬钉 3.4.16→3.5.0**：关 dependabot #221 high/#220 medium；changelog 判无 breaking（唯一消费方 mermaid 逐条对照）。

## 三、遥测客户端全链

- **tl1998**：install_id（随机 UUID，零可识别信息）+ boot/daily/counters 三类 payload POST /t/beacon + **启动后随机延迟 0~3600s**（用户拍板降端点并发）+ opt-out fail-closed 四通道（DO_NOT_TRACK / REASONIX_TELEMETRY / 开发构建 / CI）+ 设置折叠区开关默认开；content-free 红线（不收内容/路径/用户名/主机名）；daily claim 发送成功才写。

## 四、测试卫生

- **tl1996**：desktop TestResolveTasklistDBPath 过期期望更新（tl1746 Q2 SSOT，desktop 包预存红清零、整包 1303s 首次全绿）+ boot 构造隔离（真根因=tl1683/tl1706 击穿构造：scanFactFiles 静默跳过→快路径返 nil→警告永不发；保守修复候追认）。

## 五、随件

- manifest 重钉×3（1977 save.go import 漂移 / 1979 tabs.go 漂移+FlushCount 登记 / 1993+1995 滚合后 4 项叠加漂移）——manifest 门全程裁判到位。
- A×B 式撞面为零（ranges 族三件派单时已按依赖排序：1992→1993 串行，1995 并行）。

## 六、装机验证提示

1. tl1979：真实回合 turn-trace 导出（end 双打 WARN 跳过非 fatal）。
2. tl1990：搜索「CP1」「MiMo TP」列出对应连接模型。
3. tl1992/1993：ranges 折叠笔记带 #n 源引用；recall 搜折叠段内容可召回。
4. tl1995：全仓源码无 dag 字样残留；事件回放行为零变化。
5. tl1998：默认遥测 boot JSON（mock/tcpdump 验证）；开关在折叠区；DO_NOT_TRACK=1 零上报。
6. tl1999：推送后 CodeQL #347/#342 归零核对（协调线）。

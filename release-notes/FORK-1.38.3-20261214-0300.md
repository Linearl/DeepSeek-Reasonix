# FORK-1.38.3-20261214-0300（内部包）

包152：**大目录远程浏览三连修包**——**74K 文件目录从必爆变可用**（tl2199 渲染层分块上屏/虚拟化/刷新出口，与已随包151 的 tl2188r3 传输韧性三主件拼齐全链，WinSCP 源码级调研定稿修法）+**缓存命中路径提速 9.2×**（tl2170 缩水版，分配次数降 88.6×）+**缓存命中率观测面**（tl2200，为什么没命中一行日志定谳）+**消息重复渲染复发根治**（tl1902 P1）+**跨项目 @ 引用诚实提示**（tl2208）+**CodeQL #370 真修转 fixed**（tl2207，前代钳制修法被证伪后换 10-05 批成功形态）+**测试健康度治理**（tl2206 D-1）+**静态左移四门**（tl2210）。

<!-- claims: fix-tl2207,fix-tl2206,fix-tl2208,fix-tl1902,fix-tl2210,fix-tl2200,fix-tl2170,fix-tl2199 -->

> 内部包（非 Release）。基线 = 包151 `v1.38.3-20261213-0230`（tip `a6fea433cc`）。**任务号-分支名对照**：八支一号一支直对照（fix-tl2207=tl2207、fix-tl2206=tl2206、fix-tl2208=tl2208、fix-tl1902=tl1902、fix-tl2210=tl2210、fix-tl2200=tl2200、fix-tl2170=tl2170、fix-tl2199=tl2199）。**tl2188r3 不在本包 claims**：其 merge 点=a6fea433cc 即本包基线（内容已随包151 build 0230 装机），重复 claim=zero-delivery（tl1724 判例，ancestry 门拦证实）。本包滚合件全部 20261213-14 宿主重启后经 WIP-NOTES 冷恢复续接收口。

## 一、大目录远程浏览三连修（tl2188r3+tl2199，P1 用户实测 74,489 文件目录仍爆 EOF 的根治）

- **tl2188r3 传输韧性**（WinSCP 不分页=业界共识，原「分页」预设被双线调研推翻）：symlink 串行 Stat 删除（READDIR 协议自带 attrs，74K symlink RTT 放大器归零）+workspaceListTimeout 10s→2min（唯一真传输杀手）+中断交付（取消/超时返回已收前缀+ErrPartial，双 surface partial 上屏不再全丢报错卡）。
- **tl2199 渲染层三主件**（Cyberduck 交付层分块+VS Code listView 虚拟化+FileZilla 缓存刷新三形态）：RemotePanel 文件树接 tl2121 虚拟化（12,000 条目挂载 30 行）+分块渐进上屏（400 条/块 seq 对账+树顶「加载中 N/M 条」进度条）+缓存刷新出口（手动按钮+断连重连自动失效整树重列）。破坏即红双 demo 实红（摘分块 4 红/摘虚拟化 3 红均还原回绿）。

## 二、性能与可观测（tl2170+tl2200）

- **tl2170 缩水版**（P3 降格决议落地）：缓存命中路径固定成本 **22.25ms→2.43ms（9.2×）、分配 10725→121（88.6×）**（hasherState O(1) 摘要恢复接线，装机口径命中 160-233ms→0.508ms）+R2 影子缓存写读一致化（默认配置零写零读零成本——修前每次 load 白付一份克隆）。
- **tl2200 命中率观测面**：tl2169 replay cache 每次 load 恰一行 Info 打点（`cache: load` mode/reason 封闭七值枚举，desktop.log 可 grep）——「这个会话为什么每次全价加载」从猜变查；归因判读对照表随交付报告。

## 三、复发根治与诚实报错（tl1902+tl2208+tl2207）

- **tl1902 消息重复渲染归一化收口**（P1 复发件）：孪生折叠加「序列增长在场证据门」——页面与前缀持平时零份误杀结构性不可达不折叠、rewind 放行、四调用点收口+user 行丢弃埋点（`mode=reason` 可 grep）；破坏即红新钉 A-G。
- **tl2208 跨项目 @ 引用诚实提示**：@ token 未命中且含绝对路径信号时 turn 路径明确提示「跨项目引用未解析」（只提示不解析；ResolveRefs 本体零改动=CLI/TUI/inbox 三面零变化；@mention/@email/盘符定位形防误报）。
- **tl2207 CodeQL #370 真修**：tl2176 钳制式被 ≥6 轮重扫证伪，改 10-05 批成功形态（去 len+1 算术）+go/parser 形态对偶哨兵（再写回旧形态即红）；**gh 实测 12-13 起转 fixed（origin open=0）**。

## 四、质量基建（tl2206+tl2210）

- **tl2206 测试健康度治理**（D-1 T1-T15）：预存红台账两门（check-prered-ledger+known-failures 裁决器接 desktop-test，fail-closed）+webkit 整测等三件退役+composer-run-strip 等换代登记。
- **tl2210 静态左移 P1-P4**（评估全可行落地）：污点入口屏障门（SSOT taintentry.go 11 入口）+make 尺寸算术登记门（红档豁免制，双实现对账 14→46 全登记）+CodeQL open 告警对账门（未登记 open=红+fail-closed）+测试文件单协议黑名单门（1088 文件零误报）。

## 五、质量账

- 满载终验读数见出包台账；九笔逐笔合并点门禁全程（integrity 877→884 七新锚）；tl2170×tl2200 同文件双改写按受影响 harness 三族合流验证（TL2200 5+TL2170 6+TL2169 6 全 PASS）。
- 预存红申报：checkpoint-turn-transcript 前端满载首跑 2 用例红=负载型 flake（solo 3/3 绿，同 TestSaveSnapshot/remote-session-surface 族）；agent 满载 TestSaveSnapshotZeroByteCheckpointHealsFromWAL=Windows 文件锁并发争用（隔离 -count=3 三连 PASS）；remote-session-surface 高负载 3 断言双侧复测 101/101。——tl2234 收口复核（20261215）：三笔均负载型 flake 甄别（solo 绿双证在案），非断言红无登记对象，收口；checkpoint 三件 tl2234 复跑仍绿。
- 环境判例：主仓共享 node_modules 预存空目录伤两例（picocolors/@babel/core，先于本件存在）已 offline 重装恢复（32.8s）。
- **欠账登记**：包150/包151 notes 文件缺档（checklist① 口径），候补写；本包 notes 恢复逐包节奏。

## 六、装机验收清单（rx/用户）

1. 设置→关于：版本 `1.38.3-20261214-0300`（从 0230 直升无 breaking）
2. **大目录**（tl2188r3+tl2199）：`1.程序代码/`（74,489 文件）连续浏览 10 分钟零 EOF+partial 上屏形态观察（超时/取消时已收条目照常显示）；RemotePanel 万级目录首屏即现+滚动推进+「加载中 N/M 条」进度条+刷新钮生效
3. **缓存性能**（tl2170）：大会话二次 load 读数显著下降；desktop.log `cache: load` 行可 grep（tl2200）
4. **消息重复**（tl1902）：复现原报障路径（乐观回显+历史回放并存）不再双份/顶掉；desktop.log 可见 `user-row` 丢弃埋点
5. **跨项目 @**（tl2208）：引用他项目文件路径时明确提示未解析；@mention/@email 不误报
6. **CodeQL**（tl2207）：#370 保持 closed（origin open=0 已实测）
7. **回归面**：HP 目录/正常目录浏览零回归（test:remote 15 套件含新钉）

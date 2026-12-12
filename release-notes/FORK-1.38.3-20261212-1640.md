# FORK-1.38.3-20261212-1640（内部包）

包150：**装机反馈返修+复发根治批**（**6 支滚合**）——**切tab 完整 boot 风暴三面同根根治**（tl2181 P1）+**SSH 断连透明自愈**（tl2188 P1）+**压缩历史时间戳返修**（tl2146 r2）+**自动化页徽章 chip 化**（tl2172 R1）+**远程面板强截两处修复**（tl2187）+**estimateHastBytes 主线程 longtask 根除**（tl2185）。基线=包149 `v1.38.3-20261212-1040`（build point `848700049a`）。

<!-- claims: fix-tl2146r2,fix-tl2172r1,fix-tl2181,fix-tl2185,feat-tl2187,fix-tl2188 -->

> 内部包（非 Release）。**任务号-分支名对照**：fix-tl2146r2=tl2146 r2、fix-tl2172r1=tl2172 R1、fix-tl2181=tl2181、fix-tl2185=tl2185、feat-tl2187=tl2187、fix-tl2188=tl2188。

## 一、P1 双件（复发根治）

- **tl2181 切tab 完整 boot 风暴+读数归 0+内存冲高（三面同根）**：根因定谳四候选翻转——复用键失效不成立（池键 root-only/evict 不清池/事故窗实测复用命中），真凶=**tl297/380 冷缓存循环 headless 腿裸 boot.Build 绕 363A 池**（事故窗 121 次 `cold cache compact parked`，每 3.5-6.7s 一轮全额冷建+全量转录解码，evict/snapshot bump 活动戳使 park re-arm 成风暴=「25 秒 5 轮 boot」真身）；修四项=①headless 腿接池（风暴轮 prompt 组装 2.4-4.7s→复用轮 18-50ms）②读数降级链（ctrl==nil 先服 tab 读数缓存+`NoReading` wire 字段 omitempty 兼容旧前端，无值显「未知」不显 0%）③前端容量卡/窗口环未知态三语④memoryReload 指纹记忆化（stat 级+互斥，每 Resume 无条件全额重建清除）。破坏即红=最小回退 3 测失败（`used=0≠cached 55200` 读数丢失实锤）。
- **tl2188 SSH connection lost: EOF 间歇断连透明自愈**：根因=绿联 NAS sshd 杀 SFTP 子系统而 SSH transport 仍活（「transport 活+会话死」**中毒句柄**——pkg/sftp 缓存 connectionLostError 后每操作 0ms 即败永不自愈；keepalive 30s 已存在排除缺失说）。修四件=①sftpfs.IsConnLost 判活谓词②Client.WithSFTP 家族错误命中→poke 立即强制重连（不等 keepalive）+有界等 10s 新连接+**透明重试一次**+五段日志链（tl2167 打点不回退）③bootstrap.Conn+WithSFTP（EnsureServe 首步 home 解析走自愈口）④desktop 11 个文件 op 全收口。破坏即红=sshtest KillSFTPSessions 注入中毒句柄裸句柄稳定报错→WithSFTP 恢复+窗口耗尽交还原错误不挂死+desktop 接线钉×2。

## 二、返修三件（装机反馈）

- **tl2146 r2 压缩历史时间戳**：根因=任务998 时代兜底 `createdAt: m.createdAt ?? Date.now()` 被批1 显示面照亮（缺时间历史告警卡全漂成「这次打开的时刻」）+Go 四类 notice 行构造点不填 CreatedAt；修=前端撤兜底降级不显示（**绝不用当前时刻冒充历史时刻**）+Go 三构造族透传 m.CreatedAt；sidecar 零变化（读路径 only，旧载荷降级零一次性成本）。
- **tl2172 R1 自动化页徽章 chip 化**：批1 徽章非「没实现」而是被 `heartbeat.css:458` meta 行 flatten 规则**特异性拍平成灰字**；修=两徽章脱借 scope-tag 自持 lab-tier 同款 chip 视觉语言（类型三态三色+优先级 P0-P3 四色，color-mix token 全 var() 未复活实验室面）。
- **tl2187 远程面板强截两处**：①错误横幅 ellipsis 三连吞尾→换行+overflow-wrap 全文显示 ②文件树条目截断真机制=**纵向** max-height:45% 滚动边界裁半行+空预览面占整块空白→无预览时树占满 body/选中挂 preview-open 恢复 45/55（该态字节级不变）+dir/file title hover 全名。

## 三、性能残留一件

- **tl2185 estimateHastBytes 主线程 longtask 根除**（fork issue #120，tl2158 同族残留）：worker parse 通道随结果回传 bytes，主线程两调用方改拷 `result.bytes`，全量 AST walk 生产面 import 清零（无兜底、无估式）；parity golden 74 背书不破。

## 四、质量账

- 六件全滚推讫（远端 tip=399c8286a4），逐笔「merge→set done→tl commit→push」单链硬执行+主会话复跑全绿（tl2146r2 前端 8/8+tl998 15/15+Go history ok；tl2172r1 57/57；tl2181 前端 11/11+internal/boot 2.279s+desktop 2.982s；tl2185 pipeline 76/76+history 60/60+streaming-worker 35/35；tl2187 23/23+tl2167 18/18；tl2188 三路定向绿）+合并点门禁（tsc-test-gate clean×6+integrity 873/873×6）。
- **rx 哨兵竞态误报撤回事件**：tl2188「漏回写」点名经 audit_log 实证系 ~80s 竞态窗口误报，rx 撤回致歉+哨兵加 60s 宽限二次复核+升级预案计数清零；滚合回板 status 行三字段硬约束在案执行。
- 随件收口：tl2167 属性卡断言 KiB→KB 漏改（基线红 stash 实锤）+tl998 断言随真源换代（tl2151 平移 CardTime）。
- 判例新增：grep 管道参数误传致 go-test-iso 假红甄别（真包 ok 在同日志）；代理交付未 commit 残盘（17 脏文件）唤醒补交闭环；wt 复用必 regen wailsjs（wails CLI 全路径）。
- 预存红申报：desktop 根包全电池超时=环境慢+Workbench 文件锁 flake（tl2188 代理申报，与本件零交集判据在报告 §8.1）。

## 五、装机验收清单（rx/用户）

1. 设置→关于：版本 `1.38.3-20261212-1640`（从 1040 直升无 breaking）
2. **切tab**（tl2181）：切回大会话不再「重新 boot」（应 <1s 或 assembly reuse 命中）；右侧上下文读数恢复真实值（55.2K/1M 量级）不再 0%；无读数时显「未知/–」；反复切 tab×5 观察内存峰值（报障时 4GB，改善幅度留读数）
3. **longtask 复现步骤**（tl2185，rx 点名）：打开含大量 markdown 的大会话并触发流式回答→DevTools performance 面观察主线程——estimateHastBytes 长任务帧应消失（335ms 级不再现）；issue #120 场景不复发
4. **徽章截图位**（tl2172 R1-a，rx 点名）：自动化页任务列表截图三类型徽章（一次性灰/固定次数蓝/周期绿）+已设优先级四色（P0 红/P1 橙/P2 蓝/P3 灰）
5. **时间戳**（tl2146 r2）：重启后压缩历史告警卡时间戳=事件真实时刻（复现原报障路径：先触发 provider 失败/中断产生告警卡→重启→核对时间戳不漂）
6. **远程面板**（tl2187）：原三截图场景复测——错误横幅完整显示全文、树条目不吞尾（或 hover 全名）、无预览时列表下方无大片空白
7. **NAS 断连**（tl2188）：NAS 连续浏览 10 分钟零 connection lost 错误卡（或断连时透明自愈无感）；desktop.log 有 stale sftp detected→recovered 日志链
8. 随件回归：远程文件属性卡单位显示 KB（tl2167 断言收口面）

## 六、候拍板项（带全选项）

1. **CLI fs 三处同机制面**（internal/cli/remote_connect.go:642/678/722，tl2188 同族）：
   | 选项 | 内容 | 代价 | 风险 | 建议 |
   |---|---|---|---|---|
   | A | 下个小件换 WithSFTP 自愈口 | 小（同一入口复用） | 低 | **推荐** |
   | B | 维持现状 | 零 | CLI 一次性进程重跑即愈 | — |
2. **initial dial 失败即停语义**（tl2188 报障日志 11:35:01 握手 EOF 那类）：
   | 选项 | 内容 | 代价 | 风险 | 建议 |
   |---|---|---|---|---|
   | A | 瞬时握手错误（非 auth/host-key）自动重试 3 次退避再停 | 失败反馈延迟最多数秒 | 低（有界） | **推荐**（可并包150 后小批或独立小件） |
   | B | 维持现状（手动重连） | 零 | 需手动干预 | — |
3. **NAS 侧核查清单 7 项**（tl2188 报告 §6，ClientAliveInterval/MaxStartups 等）：需用户/运维上 NAS 核查，客户端侧不阻塞
4. **tl2146 legacy 平铺回放链**：批1 Go 读时填充实测真实会话零流量（事件文件均快照形态）——候选减法收口（退役）或保留，候裁

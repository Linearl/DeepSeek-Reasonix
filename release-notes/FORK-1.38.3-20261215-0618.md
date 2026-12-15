# FORK-1.38.3-20261215-0618（内部包）

包154：**大目录策略面根治+渲染层机制统一修复包**——**74K 目录「一次性 ReadDir 被服务端掐断」死路封死**（tl2188r5 ReadDir 分页/流式+指数退避熔断，绿联 sftp-server 真凶定谳后客户端策略面唯一有效防御）+**渲染层四面统一修复**（tl2216，P1——投递活性对账+四门洞辅修，漏/重复/顺序/流式共用一条机制根治）+**@D:\ 外部绝对路径目录列表修复**（tl2214r2）+**网关访问日志增强**（tl2219，device-id+503 文案+spawn 事件行）+**网关 /events 语义**（tl2220，501+语义体止 GC 重连循环）+**启动激活竞态本体根治**（tl2193 残留，双真相源单一化）+**tl1204 守卫口径校准**（writeAndFinish 外部直写点判环）+**MiniMax/GLM 价目表 8 条**（tl2224）+**前端测试面四批销账**（rot154，87 件陈年积案+批5 甄别必修 0）+**GC 线三笔线性链验收合并**（tl2225 分组下发/tl2228 缓存/4d57fbcb57 缺口补丁）。

<!-- claims: fix-startup-race,fix-tl2216,fix-tl2224,fix-rot154,6bee9f3ec4 -->

> 内部包（非 Release）。基线 = 包153 `v1.38.3-20261214-1230`（tip `2b204265c9`）。**任务号-分支名对照**：fix-startup-race=启动竞态根治（153 候注号）、fix-tl2216=tl2216、fix-tl2224=tl2224、fix-rot154=rot154 四批销账+批5 甄别、6bee9f3ec4=GC 线三笔线性链（tl2225+2228+4d57fbcb57，直接 merge 名入 claims 防 unresolvable）。**claims 口径（tl1724 zero-delivery 判例）**：tl2188r5/tl2214r2/tl2219/tl2220/tl1204-guard 五支 merge 点在本包基线前（0786df1ffa 前），其内容已滚入主线但 zero-delivery 不重复 claim（同 tl2188r3 判例），本包实际净新交付=上述 5 支 claims+文书笔。**tl2215 调研件 A/B 双线合成权威版**已由 tl2216 承接落地。

## 一、大目录策略面根治（tl2188r5，P1 服务端真凶定谳后唯一有效防御）

- **S1 ReadDir 分页/流式**：pkg/sftp v1.13.13 无公开增量 API 实证排除 re-list+skip 死路→sftpfs.DirPager 自有 readdir-only wire 子集（INIT/OPENDIR/READDIR/CLOSE ~300 行），stat/read/write 共享 pkg/sftp SSOT 守住；持久句柄每页 400 条短突发首屏即上屏+「加载更多」用户节奏续拉——**不再一发式 ReadDir 74K 条目**（绿联自研 sftp-server 0.2-0.3s 断连真凶规避）。
- **S2 重连退避升级**：poke 指数阶梯 500ms→8s cap+同 op 连败熔断三连→15s 冷却 fail-fast——135 轮重连风暴拨号侧+燃料口双封死。

## 二、渲染层机制统一修复（tl2216，P1）

P0-1 主修=投递活性对账（五站两端既有读数 Go 账本 seq×前端游标三表周期对账→两种停滞幂等触发 pull 自愈——push 通道零活性契约 G1 四面共同前提的机制根治）+四门洞辅修（G2 游标不回拨/G8 仪器兼容/G5 strip 双权威/G4 尾邻孪生同文互认——tl1902 零份面保守收口）。四面破坏即红 20/20 逐面摘修复实操往返。

## 三、体验与协议小件（tl2214r2/tl2219/tl2220/启动竞态/tl1204）

- tl2214r2 @D:\ 外部绝对路径目录列表（形状闸+≤100 帽，@foo 行为零改动）；
- tl2219 网关访问日志（device-id+503 文案+spawn 三态事件行）；
- tl2220 网关 /events 501+语义体（GC 旧版 3s 重连循环止步）；
- 启动激活竞态本体根治（tl2193 残留：后端唯一权威+tabs:restored 强制重对齐）；
- tl1204 守卫口径校准（writeAndFinish 外部直写点判环，内核内部恢复点增减不再误报）。

## 四、数据与测试面（tl2224/rot154/GC 链）

- tl2224 MiniMax 4 条+GLM 4 条价目表（元/百万 tokens CNY，数值锁死测试）；
- rot154 前端测试面四批销账 87 件+批5 甄别必修 0（7 件 flake 放行+4 件预存 rot 候下批）；
- GC 线三笔线性链验收合并（tl2225/2228/4d57fbcb57 缺口补丁，GC 端分组树对齐+缓存命中）。

## 五、质量账

- 满载甄别（出包前置）：根模块全量绿（插曲静默死亡二跑成功 188 包 0 FAIL）+前端甄别沿用包152 证据链（87 rot 定性归本包销账）；
- 出包链：integrity 884/884 每笔合并点+双生构建前门 PASS+**build rc=0**+staging 校验一致；
- 预存红申报：tsc 1 条 wailsjs/go/models 缺失（多件同款）+tsc 4 条 lazy chunk jsdom 不落+tl1769r2-hover-card 族 3 件（ProjectTree 悬浮卡 await 窗）+use-controller-send-fallback 1 件（ask/reconcile 双真相源竞态）——均基线同红非本包回归；——tl2234 收口（20261215）：tsc wailsjs 1 条=fresh worktree 缺 gitignore 生成物的环境税（有生成物环境零诊断，tl2234 tsc gate 实跑 clean 实证）；tsc lazy chunk 4 条+ScreenshotOverlay 5 条 bind 断言=rot154 批2/批3 懒拆窗/并集读销账已收口（tl2234 复跑 composer-screenshot 24/24+emoji-picker 498/498 绿实证）；hover-card 族 3 件+use-controller-send-fallback 1 件=tl2234 实跑定谳红，已登记 runtime-test-baseline（9 entries 在册）候 rot 下批；tsc 基线外残留 3 条（tl2216 未使用声明）已随 tl2234 修归零。
- 出包链 process 判例：Q1 误判「已滚合件重滚」警觉（Already up to date 语义确认）+rot154 死循环 13+ 轮停轮令+tl2224 174min 空转 TaskStop 接管收口+B1-a 范围收窄（源码级 threshold 不可行废弃→脚本层）。

## 六、装机验收清单（rx/用户）

1. 设置→关于：版本 `1.38.3-20261215-0618`（从 1230 直升无 breaking）
2. **大目录策略面**（tl2188r5）：NAS `1.程序代码/`（74K）连续浏览 10 分钟零 connection lost+零 EOF+断连场景不再无限重连（指数退避+熔断生效）；首屏 400 条+「加载更多」渐进
3. **渲染层四面**（tl2216）：漏/重复/顺序/流式四类症状复发观察（投递活性对账自愈日志可见）；user 行零份面保护（tl1902 族）
4. **@D:\ 外部绝对路径**（tl2214r2）：@D:\ 弹根目录列表（≤100 条）；@foo 行为零改动
5. **启动竞态**（153 候注号）：启动激活 tab 一致（前端只读后端权威）；截图保存不落错项目
6. **GC 联调**（tl2219/2220+GC 链）：GC 端分组树对齐「1.常用/2.不常用」+访问日志 device-id/503 文案可查+/events 不再 404 重连循环
7. **价目表**（tl2224）：计费面显示 MiniMax/GLM 两价（cache/input/output 三列）

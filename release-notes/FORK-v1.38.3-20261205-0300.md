# FORK-v1.38.3-20261205-0300（内部包）

包139：分包重构三批（A 练兵批/C 中枢首段/B 批三域）+ 冷会话修复族（血缘识别/session_release）+ Diet 误裁剪 + restart 回合边界 + 贴底族第 4 次复发 + 压缩模型分派 + 一键压缩冷对话 + 前缀精简 -70% + 侧栏字号归一 + 三门删除 + CodeQL path-injection。

<!-- claims: feat-tl2003,feat-tl2004,feat-tl2015,feat-tl2016,feat-tl2017,feat-tl2018,feat-tl2019,feat-tl2020,feat-tl2021,feat-tl1998,feat-tl2001,feat-tl2002,feat-tl1942-a,feat-tl2010,feat-tl2009 -->

> 直提随件（非分支不进 claims）：tl2025 前缀精简（REASONIX.md -70%）、tl2006 overrides 死块删除、tl2029/tl2030 立项（包140 首波）。

> 内部包（非 Release）。基线 = 包138 构建点 `b520b0e3a8`（1515 staged；远端已推 `202c171c48`）。

## 一、分包重构三批（tl1942 主链，D14 宪法判据随本包生效）

- **批次 A（tl1942a）外围壳层 107 文件**：55 出根+52 留根（绑定壳 20+锚定延迁 25），根级 1251→1131；20 个 internal/desktop/* 新包；实测速率 8-10 文件/时（叶子域）。
- **批次 C 首段（tl2010）中枢下沉**：procutil 全量（44 文件 70 调用点 AST codemod）+ tabcore 遥测族 + appstate 嵌入组 8 类；**机制级发现：巨簇成环 fabric=App 方法体散布（2,188 方法/331 文件）**，SCC<100 判据移 G 批（壳收拢=断环末刀），C 批判据改「四包+出边归零+巨簇≤250」（用户拍板）。
- **批次 B 第一段（tl2009）三域**：heartbeat（Host 28 闭包注入替代 app 直调）/collab（实现全出根+20 绑定壳）/bot（hub DI+状态机+forwarder）；速率 ~2,200 行/时（中域惩罚显现）。
- **宪法 D14 随包落地**：desktop App 短路禁令（域逻辑进子包/壳只委托/新增 App 方法随件报数归类）+ 目标层次四条（参考 anc_host_rebuild_v2 三层模型）+ 机械钉 tl2026/tl2027 已立项。

## 二、冷会话修复族（用户数据修复通道）

- **tl2003 冷会话丢历史三联**：promote 落 repairlog 锚（PromoteRecoveryBranchToMain 归档后写 promote_recovery_branch，锚查找单一真相源）+ 合并扫描锚定前接 + fence 对账主动回填；④盲写防护两轮实测后保守回退（真洞=events.jsonl 权威源遮蔽），真防线=合并规程页（docs-site/troubleshooting/session-merge.md 随包发布）+ 漂移检测 tl2024 立项。
- **tl2004 血缘合并识别 + session_release**：目录名血缘声明即血缘证明（存量无锚备份现场解锁，**243 条备份可在版本管理面板 UI 内直合恢复**）+ 内容级校验准入（消息 id 零冲突+衔接点时间线自洽）+ 锚在而时间线不一致 fail-closed；session_release 复合 API（孤儿 lease 清扫+快照缓存显式失效，锁永不越权抢）。

## 三、上下文/压缩族

- **tl2015 Diet 误裁剪**：重启后实测锚丢失 actual=0 退估算高估 ~60% 误判超窗——修①锚 base 回退腿 ②估算段禁自动 Diet（WARN 候人工确认）③偏差>30% 估算禁作裁剪依据。
- **tl2002 压缩模型分派改造**：摘要请求前缀对齐（热会话命中前缀缓存）+ 分派（命中→对话模型/miss→冷压缩模型）+ 「压缩模型」语义钉死 miss 场景 + cache_read 留档 + 命中率<80% 兜底 WARN；experimental_compact_model 键退役（decode-only 墓碑，1954 先例）。
- **tl2001 一键压缩冷对话**：项目右键批量（冷批量=压缩模型口径，tl707 链零新代码）+ 并发≤5+冷却/400KB 门限可配置+sidecar 口径零变化。
- **tl2019 ranges 触发兜底对齐规格**：删三门（prefix-bloat-valve/segment-over-cap/geometry-gate 同尺同删）+ 笔记预算封顶 1024→4096 固定；触发条件收敛回规格 4 条。
- **tl2017 贴底族第 4 次复发**：A 腿贴底保护兜底（reader 贴底态下 non-tail-write restore 不得压过贴底）+ B 腿 fold/折叠写入延迟到回合间隙（流式只评估不执行）——tl1984 看门狗 74/0 零回归。

## 四、渲染/界面族

- **tl2016 restart 回合边界**：F1 hydrate 改判 rebase+F3 restart_update 前终结当前回合——重启后新内容渲染在新回合，切 tab 恢复不算修复口径达成。
- **tl2020 侧栏字号归一**：双真相源合一（--project-tree-project-font 单源，18:59 口径三档）+主题联动补齐+裸 px 不乘 --font-scale 顺带修复。
- **tl2025 REASONIX.md 前缀精简一期**：38,889B→11,632B（-70%）——预存红清单 31 记录迁 known-failures.json（双真相源消灭）+Conventions 机械压缩（判断性全保留）+配套查询脚本+防回流测试。**前缀变更→装机后首会话缓存全 miss 属预期一次性成本**。

## 五、安全与测试卫生

- **tl2021 CodeQL path-injection 4 条真修**：DotDot barrier（#348-351，tl1999 同款）+穿越串真区分器负验证。
- **tl2018 遥测零上报闭环**：客户端双缺陷修复（X-Beacon-Key 鉴权头 401+platform 连字符形 422），真网验收 /t/recent total=7>0；服务端 counters 白名单缺口已报协调线（用户拍板 A）。
- **tl1998 返修三件**：X-Beacon-Key 鉴权头（ldflags 可覆盖）+发送链路日志落盘（调度/POST/五道拒绝全打点）+TestBeacon 10/10。
- **tl2006 overrides 死配置块删除**：pnpm 不读 package.json.overrides，钉源唯一化 pnpm-workspace.yaml。
- **Middleware 壳去 App 方法化**（tl2009 合并随件）：func(http.Handler) http.Handler 非 JSON 可序列化形态不再进 Wails 绑定面（死绑定清零）。

## 六、随件

- manifest 重钉×6（tl2016 6 锚/tl2019 撞行号/tl2001 2691/tl2004 7644/tl1942a 22 处/tl2009 12 锚+PendingTopics 新登记+heartbeat 陈旧行删除）——manifest 门全程裁判到位；integrity 锚随件（1942a 3 处/2009 13 锚）。
- wailsjs regen 双判例随件：ThemeAssetMiddleware 死绑定清除；模型命名空间化（沿 A 批形态）。

## 已知事项

- 预存红 4 条（三点对照均非本批引入）：sessioncatalog repair/store 拼写警察（包138 台账已记）+beacon 日志文案过期+diet 钉子 fixture 过期（tl2010 定性）——修复随包140。
- 装机验收提示：tl2004 交付后 243 条存量备份可 UI 内直合恢复（版本管理面板「合并回主线」，无需退出进程）；tl2025 前缀 miss 一次性；tl2018 counters 事件候服务端白名单修订后生效（boot/daily 正常）。

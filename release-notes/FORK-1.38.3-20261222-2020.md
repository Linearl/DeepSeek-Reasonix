# Reasonix Fork 桌面版 1.38.3-20261222-2020 — Release Notes（包167）

<!-- claims: fix-tl2412-search-ux,feat-tl2407-openwith-submenu,feat-tl2408-copy-submenu,feat-tl2409a-reference-groundwork,feat-tl2413-ref-bubble,fix-tl2256r4-identity-chain,fix-tl2368-segment-planning,fix-tl2369-conflict-resume,fix-tl2370-progress-card,fix-tl2401-write-channel-dbpath,fix-tl2402-flaky-rejection-test,fix-tl2405-memory-size-governance,fix-tl2406-malformed-index,fix-tl2410-completion-gate,fix-tl2411-refblock-strip,fix-tl2414-title-entryline,fix-tl2415-sidecar-shapes,fix-tl2416-alive-gate-log,fix-tl2417-tsc-legacy-debt,fix-tl2418-evidence-gate-window,fix-tl2422-manifest-register -->

> 基线：包166 = `1.38.3-20261221-1215`（`--verify-baseline auto` 推导）。
> 出包点：`main-v2-stable` tip；范围 = 1215 之后 **21 支滚合**（输入框引用升级批A+批B 2 + 分段压缩保底三连 3 + 稳定性/交互修复 9 + 记忆治理 2 + 证据门 1 + 尾随手件 4）。

## 新功能：输入框引用升级（批A + 批B，tl2409a + tl2413）

- **批A 引用地基与安全**（tl2409a）：标签页 / 会话行 / 会话分组 / 项目 / 项目分组**五类对象直接拖进输入框**，光标处留 `{N}` 占位符、输入框上方列引用条目（编号一经分配不重排）；`@` / `#` 触发从「只能句尾」放宽到空白/换行处仍可触发且只替换触发 token；移除条目三选一（同时删除正文 N 处 / 仅移除条目 / 取消）；自动生成字段做 `@` 可逆编码——项目路径里的 `@scope\pkg` 或标题含 `@xxx` 不再被后端当成文件读取请求去读盘；草稿持久化保存引用条目（纯引用草稿也不丢）。
- **批B 气泡内引用卡片**（tl2413）：用户气泡里 `{N}` 原位渲染为引用卡片（编号+类型图标+标题，一号一卡、升序、重复使用只出一张）；会话重开后从提交稿头部还原同样的卡（证据不足时宁少画、不删字）；**编辑重发引用保真**（改正文不丢原引用段，首版只改正文、换引用另发新消息）；两条各带 `{1}` 的消息不再因队列合并变成两个 `{1}`（含编号引用项禁手工合并并提示，自动合并按来源分段保留）。身份关联沿用 tl2256 R4 消息身份链，不另造新键。
- **引用前缀剥离修补**（tl2411）：剥引用前缀漏掉的 audio / video / path-instructions 三种块并入统一白名单（清单单源化，全仓零第二份硬编码清单）。
- **条目行不进标题/摘要**（tl2414）：自动标题与会话列表摘要的取材排除编号引用条目行，正文含 `{N}` 的句子逐字保留。

## 上下文压缩：分段压缩保底三连（tl2368 + tl2369 + tl2370）

- **保底①按实际折叠区间统一规划**（tl2368）：消除跨轮重复切分与漏段。
- **保底②提交冲突安全续跑**（tl2369）：提交冲突后保留已验证摘要安全续跑；合并失败明确降级并停止无效重试。
- **保底③进度卡区分计划段/实际请求/最终结果**（tl2370）：进度卡按「规划估算」与「实际请求」两个口径分开列示（不据段数推算请求数、不把字符数当 token）；父子段链接「已拆为 #a、#b」/「属 #n」；阶段阶梯 分段中→分段完成→合并中→待提交 与终态（摘要已应用/缺尾/本轮未应用/取消/失败）停表；迟到事件不把结束态翻回运行中。

## 稳定性与交互修复

1. **消息身份链补齐**（tl2256 R4）：切回运行中会话后主问题与同轮补充重复渲染修复——桌面直发与同轮补充补齐消息 ID（`submissionId → messageId` 回送更新临时行、不再追加），双侧 ID 不同绝不按正文折叠。
2. **「本轮结果」卡不再在回合进行中弹出**（tl2410）：completion notice 挂载门三信号同源收口 + reducer 顶层出口统一摘卡——「工作中」与「本轮结果」永不同屏。
3. **正文路径 chip 右键菜单「打开方式 ▸」二级化**（tl2407）：一级菜单恒定 6 行不随打开方式发现结果变化（修复「鼠标移过去时被动态插入项顶走、落点变成打开编辑器」的误点）；二级三态（发现中/失败空/就绪），发现结果模块级共享缓存。
4. **标签页右键「复制 ▸」子菜单**（tl2408）：复制对话名称 / 会话路径 / 日志路径 / 会话 ID 四叶归拢进二级菜单。
5. **搜索 UX 四要点 + 跳转链返修**（tl2412 + tl2314）：输入防抖兜底 300ms、精确搜索按钮、上限文案精确、「继续搜完」按钮；多标签切回后跳转不过去的四断点修复（补页滞后重问/rAF 跨帧重测/让位误杀有界重试/远段取消保留）。
6. **任务面板写通道双层缺口修复**（tl2401）：自定义库路径下写落「面板打开的库」（之前写通道自 tl2159 起从未真正跑通——缺脚本路径+缺库路径锚定）。
7. **预存竞态测试修复**（tl2402）：TestPassthroughTurnEndedRejectionTL2222p3 确定性双臂闸门。
8. **证据门凭证覆盖不全时合并本回合窗口重判**（tl2418）：multi_edit 跨区间修改引单张 source_token 不再被误拒（有效凭证覆盖不全时并入同快照的合格观测重判）；恢复指引补「省略凭证」出口 + allowed_recovery 增 `omit_source_token`；三写工具 source_token 说明同步（golden 重生成）。
9. **plannedexit alive 门 PID 复用误判补具名日志**（tl2416，tl2403 评估建议①）：误判跳过分支加 Warn 具名日志，吞没变可观测，零行为改动。
10. **sidecarsweep 形态表补登 events-cursor 两形态**（tl2415）：`*.events-cursor.json` 与 `*.guardian.events-cursor.json` 不再落 unknown 分类（修 TestShapeTableCoversStoreConstructors 确定性红）。
11. **manifest 补登 indexStreamWriter.pending**（tl2422）：tl2406 漏登记的 tl1652 manifest 形态（TestPendingStateManifestCoversRepository 修红）。
12. **tsc-test-gate 存量 41 条清零**（tl2417）：基线外诊断全修（40 条测试面真缺陷 + bridge.ts fresh-checkout 容错补盖），探针验证增量门零回归。

## 记忆系统治理（tl2406 + tl2405）

- **畸形索引行永生机制治理**（tl2406）：flushIndexIn 流式重写——判据=结构可解析性（非长度）；损坏行+条目本体存活→幂等重建，巨行（≥4KB）→隔离 `_reclaimed/` 可回滚；隔离失败中止 flush 零变化+响亮日志下次自愈；整读全部流式化（峰值内存 O(64KB) 与输入体积无关）；A 段交付 `memoryindexreclaim` 回收 CLI。
- **写入侧大小治理**（tl2405）：truncate 优先于 reject（title/desc/body 截断）、单行预算结构拒绝、flush 文件级 2MB 闸只拒巨行放行正常条目；阈值常量单源 `internal/memory/index_limits.go`。

## 评估件（非代码）

- **tl2403 Vouch peek PID 复用窗口评估**：结论=有用可简化（非必需修复）——窗口真实存在但量级 1e-5~1e-4/次；建议①补日志（已落 tl2416）；身份硬化候普通批次。

## 门禁读数（实录）

| 门禁 | 读数 |
|---|---|
| 21 支逐支三证核验 | 21/21 通过（is-ancestor+rev-list），零漏滚 |
| 合并点 fork-integrity | 逐件 900/900 |
| 合并点 repolint 严格模式 | 每件 EXIT=0 clean（6374 baselined findings） |
| 合并点 bundle 门 | 10 项 PASS（initial 505.0/505.1 · zh 146.8/146.8 · zh-TW 149.0/149.8 · raw 2725.7/2726.7） |
| 棘轮独立 commit（no-drip） | initial 500→501.0（382af01da0）· repolint baseline bridge.ts 2891→2892（7b1c1b0e7e）· zh-TW 148.8→149.8（e88251a6ba）· raw 2722.8→2726.7（5bd8b46b31）· 支内 tl2370/tl2413 抬线 |
| agent 全量 | 逐件「并发过载超时」以定向族代替（tl2414/2413/2410 判例）；tl2422 串行 agent 全量 ok 747.4s；tl2405 agent 全量 ok 700.353s |
| 出包链门 | ancestry auto 推导（基线=1215 notes 入库提交）+ 真实数据冒烟门（build 内自动） |

## 已知边界与遗留

1. tl2413 遗留 5 项（真机段 / 全包分包复跑候合并点 / Composer 挂载链 / A25 附带卡重开态 / jsdom 输入模拟边界）——真机复验点随本包装机。
2. tl2414 摘要链不剥引用块（tl2411 同族缺口，另案）。
3. tl2417 申报：tl2274 tip 既有红（另案清障）。
4. tl2418 遗留：boot 测试中 TestPendingStateManifestCoversRepository 已由 tl2422 修（本包内）；R5（use_receipt: 写操作）未做。
5. bundle 存量归属追查（tl2121 预留空间去向）候件。

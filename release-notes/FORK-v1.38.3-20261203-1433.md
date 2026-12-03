# FORK v1.38.3-20261203-1433 Release Notes（内部包）

- <!-- claims: feat-tl1951,feat-tl1958,feat-tl1948,feat-tl1928-live4,feat-tl1933-remove,feat-tl1919,feat-tl1956,feat-tl1950,feat-tl1954,11c2d2080e,9d6894d9dc,8c55d5bb73,06a2bee866,1d1138f023,50a7c2a801 -->

> 基线：包135（v1.38.3-20261203-0219，构建点 cda3c1f336）。本包 15 支 claims 全部合入（ancestry 门 ok=15/missing=0；上午 8 支分支已删，以 merge 第二父 sha 作 claim）。执行线：zcode 开发线主会话协调 15 支子代理交付 + 两处冲突并集解；tl 状态回写归协调线，本线未改。

## claims 一览（15 支）

| 支 | merge | 内容 |
|---|---|---|
| feat-tl1943-batch2（sha 11c2d2080e） | b14e59cc8c | **TS 架构债二批 7 条运行时辩解 + desktopLayoutStyle 2 条守规**：toolGroupKind 级判定下移 lib（真解树）+2 死条件直尺收缩；architecture-baseline 15 条收敛 |
| feat-tl1946（sha 9d6894d9dc） | fda8458905 | **记忆巩固纪律进 PolicyBlock**：+265B/2.33% 前缀，1488≤1600B，3 语 boot golden；遵循「前缀变更只在压缩点刷新」原则（boot.go reusePrompt 整段复用） |
| feat-tl1907（sha 8c55d5bb73） | ac7732a37d | **任务面板筛选器按项目独立记忆 + 重置按钮**（存量分支 rebase 收编，43 文件） |
| feat-tl1918-frontend（sha 06a2bee866） | ea433b3ea4 | **pre-repair 勾选器接通底部检查库 / 合并回主线**（r2 打回件） |
| feat-tl1949（sha 1d1138f023） | c4f1fa86b0 | **多行选区按钮条锚定取末行 rect + 凸屏翻转兜取**（156/156 + 破坏即红） |
| feat-tl1955（sha 50a7c2a801） | b23906b9f1 | **修复重启 Diet 自检两处估算虚高**：占位图走 ClassifyImage 分流归零；coldShapeTokens 字节×0.25 + 图片估算单源 |
| feat-tl1951 | 911b2c9d3f | **子代理失败回执保全 agentId + 部分正文**（前台 + 后台通知双路径；流式输出截断恢复路径） |
| feat-tl1958 | bf206a3f7f | **解释/翻译弹层内容复用主对话 Markdown 管线渲染**（补做 tl1930③ 虚报缺口） |
| feat-tl1948 | d5173230e0 | **move_topic_to_group 跨项目 legacy 会话降级归组**：修双 filepath.Dir 剥离根因 + 消费侧无降级 + 裸路径报错三语化（15 文件） |
| feat-tl1928-live4 | be0c40f430 | **子代理流式渲染统一真相源**（第 4 轮返修）：后台子代理跨轮存活 + 对话流 ToolCard TPS + 输入框胶囊 TPS 三处同源（91/91 DOM 用例） |
| feat-tl1933-remove | 1e87773a16 | **拆除子代理三档配置**（方案 A 减法优先）：Go 内核面 40 文件 + Desktop 面 43 文件 + tombstone 兼容钉，85 文件 +278/−1482；integrity 868→865（任务 531 三锚随件退役） |
| feat-tl1919 | 9befa84ef3 | **版本面板 pre-repair 副本批量 dry-run 扫描预判 + 一键只对可合并项执行**：新增 CheckPreRepairMergeability 与合并共享同一判定核（8/8 + 10/10 同源一致性，31/31 前端） |
| feat-tl1956 | 04d3d4959b | **打开会话 30s 黑盒补分段日志**（agent/control/desktop 三层分段打点 + 慢段 WARN + 限频；子代理额度耗尽，主会话代提交检查点） |
| feat-tl1950 | b89ced37a9 | **子代理终态唤醒复用方案 A**：五块短板全通 + CacheSessionIdentity + tl1953 统一后端原语（统一路由 DeliverOrWake / 代际隔离 ExecutionID / 只读持久化 / 目录按 ref 归并） |
| feat-tl1954 | dcbe9fbb35 | **live-compact（边做边压）全量退役删除**（用户终裁「效果不清楚、全是副作用」）：34 文件 +180/−3001，sidecar 与 config 均留 decode-only 墓碑（对偶测试钉） |

## 直提（3 笔，随包）

| commit | 内容 |
|---|---|
| 3e5ff0933e | fix(test)：清偿 4 条 tsc-test-gate 基线外预存诊断 + 基线减 1 对。`rollingReset` 为 12-02 两笔撞行吞掉的真 bug（自 12-02 起该倒计时断言未在跑） |
| da137c535e | chore(bundle)：四线棘轮自抬（见下） |
| 2b6b1f4b63 | chore(tl1652)：manifest 25 项行号漂移随件重钉（字段语义全未变） |

## 门禁与测试读数（构建点 2b6b1f4b63，合入时读数）

- **ancestry 门**：ok=15 patchid=0 drifted=0 missing=0 empty=0
- **前端**：tsc 应用代码 0 诊断；tsc-test-gate clean（1072 条存量被基线吸收，pairs 585→584）；check-all-parallel 15/15
- **bundle 棘轮终版**：initial JS gzip 717.8/718.8、largest chunk gzip 426.2/427.2、raw 3522.9/3524.8、largestRaw 1552.6/1553.6、zh 140.6/141.5、zh-TW 142.7/143.7
- **integrity**：865 锚（tl1933 随件退役任务 531 三锚；465 锚 gofmt 换代）
- **manifest（tl1652）**：ok（25 项行号刷新后）
- **全量 Go 包级测试**（独立 GOCACHE，-count=1）：`internal/agent` 586s / `control` 族 8 包 / `desktop` 1520s / `cmd/*` 4 包——本包欠账全部清零；剩余红项逐条定性见下

### 预存红申报（全部在不含本包的基线 cda3c1f336 上复跑对照，失败文案逐字相同）

| 用例 | 包 | 基线 | 定性 |
|---|---|---|---|
| TestBuildMemoryMigrationFailureWarnsAndContinues | internal/boot | 同红 | 预存（夹具依赖本机模型 API key） |
| TestConnectionReuseBaseline | internal/provider | 同红 | 预存（时敏连接复用基线） |
| TestResolveTasklistDBPath | desktop | 同红 | 预存（DB 路径 docs/→.reasonix/ 迁移后测试未随件） |
| TestAutopilotReversibleAsk* / HighRiskAsk* ×4 | internal/control | 单跑绿 | 时敏抖动，×1 ok |
| TestTL1951NonTaskAndSuccessCompletionNotesKeepOneLineFormat | internal/jobs | 单跑绿 ×3 | 时敏抖动 |
| TestReloadProjectTreeSessionsScopedToRequestedScope / TestEnqueueSteerEmitsDegradedNoticeOnQueuedFollowup | desktop | 单跑绿 ×3，族内 ok | 全量 1500+ 并发时敏抖动 |

### 合并期冲突解决（2 处，均并集）

- tl1950 × tl1951 `internal/agent/task.go`：取 1950 新调用 prepareTranscriptRunWithSpec，其后保留 1951 的 ensureAgentID/markRunStart（必须在 run 就位后）；tl1951 两条 ephemeral 只读用例前提被 1950 短板 3 合法换代，改为持久化 sa_ 断言（更严）。
- tl1954 × tl1933 `internal/config/render.go`：同一插入点各加退役墓碑条目，两段都留。

## 装机验收提示

1. **tl1928（第 4 轮，rx 两次打回件）**：跑一个长输出后台子代理，对话流 task 工具卡 / 右侧「任务与子代理」面板 / 输入框入口三处 TPS 应同步跳动，父轮结束后后台子代理不卡「已停止」。
2. **tl1948（用户报障路径）**：对原报障的两个跨项目 Heartbeat 会话重试 `move_topic_to_group`，应成功归入 global。
3. **tl1950**：主区打开已结束子代理 → send_message 唤醒 → 右侧面板零双栏重影、回放面自动切入实时流；父会话切 Plan 模式后原 writer 子代理唤醒应为只读。
4. **tl1954**：旧会话 `.context.json` 含 `live_compact` 字段应静默忽略、不触发 rebuild；旧 `reasonix.toml` 含 `experimental_live_compact` 加载不报错、保存后掉行。
5. **tl1933**：旧 `reasonix.toml` 含 `experimental_subagent_policy` / `subagent_policy` 加载不报错、保存后掉行。
6. **tl1919**：版本面板 47 项真实大会话批量扫描耗时（合成样本 7.2s / 前端 446–606ms，真实需实测）。

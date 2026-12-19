# 观测日志 schema（tl1979 观测基建一期）

> 权威源：本文件 + `scripts/check-log-schema.mjs`（feature 枚举与代码一致性校验，改名/新增标签不更新本文件即门禁红）。
> 适用范围：desktop.log（4MB×25 滚动）、`<session>.telemetry.json`、turn 观测脚本（`scripts/turn-trace.mjs`、`scripts/turn-metrics.mjs`）。

## 1. 三面总览

| 面 | 载体 | 一期形态 |
|---|---|---|
| logs | desktop.log（slog TextHandler） | 结构化行 + 新增 `trace_id/span/phase/dur_ms/deltas/ts` 字段 |
| traces | 同一 desktop.log（feature=turn-trace 行） | 5 环节 span（begin/end 对），`scripts/turn-trace.mjs` → Chrome trace JSON |
| metrics | `<session>.telemetry.json` 的 `turnTrace` 块 | turn 级计数（delta/skip/间隔桶/锁等待），`scripts/turn-metrics.mjs` 查询 |

## 2. 日志行 schema（logs 面）

slog TextHandler 基础形态：`time=<RFC3339> level=<LEVEL> msg="<msg>" key=value ...`（含空格的值带引号）。

### 2.1 通用字段（既有，零变化）

| 字段 | 含义 |
|---|---|
| `time` / `level` / `msg` | slog 标准三件 |
| `feature` | fork 标签族（§4 枚举），可 grep、可与上游行为区分 |
| `detail` | 自由 k=v 串（前端经 ReportFrontendLog 通道的行） |

### 2.2 turn-trace span 行新字段（tl1979 新增，只增不改）

| 字段 | 含义 | 约束 |
|---|---|---|
| `trace_id` | = turn_id（天然关联键） | 必填；缺失即 schema 漂移 |
| `span` | 环节枚举，§3 五值 | 必填 |
| `phase` | `begin` \| `end` | 必填 |
| `dur_ms` | stage 内时长（end 行 = last-begin；begin 行 = 0） | ≥0 整数 |
| `deltas` | stage 内 text/reasoning 增量计数 | ≥0 整数 |
| `ts` | 仅前端行：前端钟 unix 毫秒（binding 异步，不能借 Go 落盘钟） | 前端行必填 |

两种行形态：

```
# Go 侧（internal/turntrace 产出）：
time=... msg="desktop: turn trace span" feature=turn-trace trace_id=<turnId> span=<stage> phase=begin|end dur_ms=<n> deltas=<n>

# 前端侧（lib/turnTrace.ts 经 reportFrontendLog 产出；字段在 detail 的 k=v 串里）：
time=... msg="desktop: frontend span" feature=turn-trace detail="phase=begin|end trace_id=<turnId> span=<stage> ts=<unix-ms> dur_ms=<n> deltas=<n>"
```

### 2.3 turn-metrics 回传行（前端三 stage 计数的落盘通道）

```
time=... msg="desktop: frontend turn" feature=turn-metrics detail="trace_id=<turnId> tab=<tabId> sub_deltas=<n> commit_deltas=<n> flush_count=<n> fence_drops=<n> replay_skips=<n>[ evicted=1]"
```

desktop 侧 `ReportFrontendLog` 特判（boot-timeline 同款先例）解析后并入 telemetry 累计面；该行同时是 app 崩溃前 telemetry 未落时的兜底源（`scripts/turn-metrics.mjs --log`）。

## 3. traces：五环节 span 模型

`trace_id = turn_id`；五个 span 枚举（顺序 = 流水线序）：

| span | 落点 | 进程 |
|---|---|---|
| `wire-arrive` | `internal/turnevent/ledger.go` appendLocked（增量首次获得 turn 身份处） | Go |
| `bridge-enqueue` | `desktop/tabs.go` emitRuntimeEvent（wails 桥入队，tl1970 盲区一侧） | Go |
| `subscription-deliver` | `useController.ts` handleWireEvent 入口 | 前端 |
| `reducer-commit` | `useController.ts` dispatchTo（reducer 应用后） | 前端 |
| `render-flush` | rAF 帧边界冲刷（帧近似，uiPerf 同款口径） | 前端 |

**频率纪律（红线）**：text/reasoning 增量**绝不逐条打行**——只计数 + wire-arrive 间隔桶（lt50/lt200/lt1000/ge1000 ms）。每 stage 每回合至多 begin/end 两行（约 10 行/回合 + 1 行汇总）。

**丢弃语义**：subscription-deliver 计的是「订阅真实送达」（含其后被 epoch/generation fence 或 replay 判定丢掉的事件）——交付与采纳是两个边界；被丢的事件另计 `fence_drops` / `replay_skips`（turn-metrics 汇总行），故「sub_deltas 远大于 commit_deltas」即「送达了但被闸拒」的直接读数。Go 侧 bridge-enqueue 同理在入队边界，wails 发送后的前端侧结果由前端三 span 承接。

**end 语义**：该 stage 的「最后活动」或「回合终态穿越」先到先关（Go 侧 turn_done Observe 或 desktop 收口 TakeTurnSummary 取先者；前端侧在收口帧边界）。begin 无 end = 回合未收口（脚本聚合时显式报错）。

**红线：span 只记 meta**——trace_id/tabId/计数/毫秒边界；**任何消息正文、路径、prompt 内容不得进 span 行**（与既有 metrics 隐私口径一致）。

**跨钟说明**：Go stage 用 slog 行时间；前端 stage 用行内 `ts=`。同机同墙钟源，聚合脚本不跨钟对齐（Perfetto 中 5 条 span 各自绝对时间即可读瀑布）。

## 4. feature 标签枚举（校验脚本钉与代码一致）

以下清单由 `node scripts/check-log-schema.mjs` 与代码双向核对：**代码里的字面量标签必须在本清单；本清单的每一项必须能在代码中找到**（否则门禁红）。

### 4.1 前端（desktop/frontend/src，`reportFrontendLog(...)` / turnTrace `report(...)` 首参字面量）

<!-- FEATURE-LIST:frontend -->
ask-panel
assistant-row
boot-timeline
collab-group
collab-inbox
collabDispatch
compaction
composer-focus
delivery-watchdog
desktop-prefs
draft
event-heartbeat
event-seq
history-paging
lab
layout-switch
management-surface
overlays
project-colour-filter
project-group-assign
project-groups
project-tree
runtime-sync
scroll-follow
send
session-monitor
sessionWall
settings
speech
stream-fence
tab-restore
tab-switch
trash-page
transcript-position
turn-finalize-watchdog
turn-trace
turn_actions_diag
turn-metrics
turn-runtime
turn-watchdog
turnid-guard
user-row
workflowDefinitions
workflowPanel
workflowTemplates
<!-- /FEATURE-LIST:frontend -->

### 4.2 Go（internal/ + desktop/，slog `"feature", "<字面量>"`）

<!-- FEATURE-LIST:go -->
acp-listen
catalog-reconcile
catalog-repair
compaction-parallel
context-budget
managed_paths_preapprove
research-budget
sandbox-allow-global
servepool
session-ownership
turn-trace
<!-- /FEATURE-LIST:go -->

动态标签说明：前端 feature 名经 reportFrontendLog → ReportFrontendLog binding 原样落 slog（`feature=<名>`），无 Go 侧第二套枚举；新增标签只需改代码 + 本清单两处。

## 5. metrics：telemetry.json 的 turnTrace 块

`<session>.telemetry.json`（既有文件，Version 维持 3，`omitempty` 旧读端兼容）新增：

```jsonc
{
  "version": 3,
  "readFiles": [...],
  "usage": {...},
  "turnTrace": {                      // tl1979 新增（可选）
    "turns": [                        // bounded 32 回合，到达序
      {
        "turnId": "turn_abc",
        "wireDeltas": 42,             // Go: wire-arrive 增量计数
        "bridgeDeltas": 42,           // Go: bridge-enqueue 增量计数
        "gapBuckets": [30,8,3,1],     // wire-arrive 间隔桶 lt50/lt200/lt1000/ge1000
        "wireBeginMs": ..., "wireLastMs": ..., "bridgeBeginMs": ..., "bridgeLastMs": ...,
        "subDeltas": 42,              // 前端: subscription-deliver
        "commitDeltas": 40,           // 前端: reducer-commit
        "flushCount": 12,             // 前端: render-flush 帧数
        "fenceDrops": 1,              // 前端: stream-fence 丢弃
        "replaySkips": 0              // 前端: replay 已渲染跳过
      }
    ],
    "iostate": {                      // 进程级累计（tl1977 iostate 随快照带出，非 per-turn）
      "canonicalTimeouts": 0, "lockWaits": 3, "lockWaitMaxMs": 850
    }
  }
}
```

**锁等待口径**：`lockWaits/lockWaitMaxMs` 是**进程级累计**（save 路径锁等待 WARN 阈值以上次数与峰值，tl1977 既有计数器），随每次快照带出——不按回合/会话精确归属，作趋势读数用。

**落盘选型**：telemetry.json（弃 turns.jsonl checkpoint 扩展）——理由见交付报告 §2：desktop 进程同时够到 Go 侧两 stage 与前端三 stage（ReportFrontendLog 钩子）；turns.jsonl 由 internal/turnevent 写，desktop/前端计数无写路径。

查询：

```bash
node scripts/turn-metrics.mjs --telemetry <session>.telemetry.json [--turn <turnId>]
node scripts/turn-metrics.mjs --log <desktop.log> [--turn <turnId>]   # 崩溃兜底源
```

## 6. traces 查询（Chrome trace JSON）

```bash
node scripts/turn-trace.mjs --turn <turnId> --log <desktop.log 或目录> --out trace.json
# trace.json → chrome://tracing 或 https://ui.perfetto.dev 打开看瀑布图
```

破坏即红（验收 5）：缺 trace_id / 字段损坏 / begin 无 end / turn 无 span → 显式报错非零退出，不产出错误图。

唯一容忍例外（tl1979 r2 防御层）：同 trace_id+span 的 end 行且 dur_ms/deltas 与上一条已配对 end **逐值相同** → 按重复落行 stderr WARN 跳过、非 fatal（历史滚动日志里可能留有 r2 修打点前的双行：`internal/turntrace` 已修为每 stage 每回合恰一条 end）；数值不同仍是真孤儿，照旧红。

## 7. 滚动策略核查（logs-3）

- 现状：`desktop_log.go:19-20` 4MB/份 × 25 份 ≈ 100MB 硬顶。
- 增量估算：span 行 ≤12 行/回合（10 span + 1 汇总 + 偶发 fence/replay 行），约 150B/行 ≈ 1.8KB/回合；重度使用 ~100 回合/天 ≈ **0.2MB/天**，远低于任务书按 +20-30%（≈5MB/天）的保守口径。
- 结论：**无需调整**。体积增量只是让 4MB/份更早滚出，硬顶（100MB）与备份份数不变——滚出的是最老日志而非溢出磁盘；tl1970 类排查窗口（数小时）不受影响。

## 8. metrics 趋势：trend.jsonl（tl1980 模块 1）

`<MemoryUserDir>/logs/metrics/trend.jsonl`（1MB×7 滚动，独立文件族）：进程级累计计数行，**cumulative-since-boot**——一行 = 自启动起的累计快照，跨 boot 对比/按天增量由查询脚本折算。

```bash
node scripts/metrics-trend.mjs --file <trend.jsonl|目录> [--days N] [--compare <dateA>,<dateB>]
```

行 schema（`applog.TrendRow`，脚本侧 `TREND_METRICS` 同名单）：

| 字段 | 语义 |
|---|---|
| `ts` / `boot` / `ver` | 行时刻 / 进程启动 unix ms（分段键）/ 版本串 |
| `turns` | 回合收口数（Go 侧首见语义——重复 TurnDone 不重复计） |
| `wire` / `bridge` / `sub` / `commit` / `flush` | 五环节增量累计（与 §5 窗口记录并行，互不替代） |
| `fenceDrops` / `replaySkips` | 前端丢弃/跳过累计（突增告警对象） |
| `gapLt50/200/1000/ge1000` | wire-arrive 间隔桶累计 |
| `lockWaits` / `lockWaitMaxMs` | iostate 进程级快照（行时刻直读） |
| `hydrateCount` / `hydrateMaxMs` / `hydrateLastMs` | tab hydrate 次数/峰值/最近（boot timeline 进程级累计） |

- **触发与节流**：回合收口（Go/前端并入 hub 时）触发，最小写间隔 60s；闲置进程不产行。崩溃最多丢最近一个节流窗的增量（趋势口径可接受）。
- **按天增量折算**：每行增量 = 本行累计 − 同 boot 上一行累计（脚本 `dayBuckets`），归入本行日期；隔夜静默窗口增量为 0 归后一天（计数只在活动时前进，归账无损）。
- **突增检测**：当日增量 ≥ max(3 × 前 ≤7 天中位数, 3) 标记（中位数偶数取下中位，确定性优先）。
- 落盘失败静默（best-effort，绝不连累 turn 主路径）。

## 9. 观测出口脱敏（tl1980 模块 4，硬边界）

`internal/obsredact`：**每一个落进观测面的字节**都过脱敏边界——desktop.log（全量 + std log）、desktop-alerts.log、serve.log 三出口接线；前端通道行（reportFrontendLog）经 slog 汇入同出口，一并覆盖。

规则（Go 侧 `rules` 表与面板 JS 镜像 `redactHtml` 同表维护，改名/增删必须两侧同步）：

| 类 | 形态 → 替换 |
|---|---|
| Bearer / Basic | `Bearer <token≥12>` / `Basic <b64≥12>` → `[redacted]` |
| 供 应 商 key | `sk-…` → `sk-[redacted]`；`gh[pousr]_…`/`github_pat_…`；`AKIA…`；`AIza…`；`eyJ.x.y`(JWT) → `[redacted-…]` |
| 密钥键值对 | `(api[_-]?key\|token\|secret\|password\|passwd\|pwd\|credential\|authorization…)[=:]"value≥6"` → `key=[redacted]`（值类排除空白/引号/括号，`password= (unset)` 不误伤） |
| 用户路径 | `X:\Users\<name>\…` → `X:\Users\<user>\…`（含 slog 引号内 `\\` 双反斜杠转义形态）；`/home/<name>`、`/Users/<name>` → `<user>` |

- **实现形态**：io.Writer 边界逐行替换（非逐打点行）——std log/panic 文本等绕过 slog 属性面的输出同被覆盖。行界缓冲有界（1MiB）；**超长行整行丢弃出占位符**，绝不原样穿透（硬边界 stance）。
- **红线不变**：span/link/trend 行只记 id/计数/毫秒/状态枚举（§2.2/§3），本层是纵深防御而非唯一防线。
- **已知边界（诚实申报）**：不回溯改写已落盘的历史字节（滚动自然淘汰）；`\b` 词边界语义下词中片段（如 `turn_sk-…`）不命中 sk- 规则——id 生成面无凭据形态，属可接受残留。
- 破坏即红：构造含 token 样本验证出口无泄漏（obsredact/applog/servepool 三处测试 + 面板渲染镜像测试）。

## 10. 跨进程 span（tl1980 模块 3）

trace 身份跨进程传播：**desktop → serve HTTP 跳**（远程会话/servepool 场景）。非 OTel（无 collector 常驻，任务书 non-goal）；自建最小形态 = 一个请求头 + 两个传输 span + 一行关联，脚本按 trace_id 归并。

```
desktop（POST 出站）                     serve（handler 入口）
serve-send begin ── X-Reasonix-Req-Id ──▶ serve-recv begin
serve-send end(90ms, ok)                 serve-recv end(88ms, ok)
                                          （turn 内五环节 span 照旧：
                                           wire-arrive→serve.log，
                                           bridge-enqueue+前端三 span→desktop.log）
```

| 项 | 语义 |
|---|---|
| `X-Reasonix-Req-Id` | 请求头，`req_<16hex>`（serve 侧 `validReqTraceID` 只认本形态——外来头值不进观测行） |
| `serve-send` / `serve-recv` | 传输 span（`internal/turntrace.SpanNote`），行同 §2.2 形态（deltas 恒 0）+ `status=ok/redirect/client-error/server-error`（end 行） |
| `desktop: turn trace link` | 关联行：`trace_id=<child> relation=<enum> parent=<id>`；现枚举 `subagent`（internal/agent 派发点：parent=父 agent 身份，trace_id=子 ref） |
| 频率纪律 | 每个 POST 恰两行（GET/事件泵/SSE 不打点）；每行/派发一行 |

- **查询**：`node scripts/turn-trace.mjs --turn <turn_id|req_id> --log <desktop.log 目录> --serve-log <serve.log 目录> --out trace.json`——多来源按 trace_id 归并、跨源逐值全同行去重、传输 span 落 hop 槽位（tid=5+）、links 进 `otherData`。
- **诚实边界（known limitation）**：req id 与 turn id 的关联目前**无显式边**（submit 202 时 turn id 尚未由 ledger 派生，不做时间窗启发式采纳——误导性关联数据比缺失更糟）；req 瀑布（send→recv 传输跳）与 turn 瀑布（五环节）各自成图，按时间轴邻接人工对读。子代理关联是 agent 身份粒度（parent agent ↔ 子 ref），非 turn 粒度。
- CLI 直连 serve 走浏览器客户端，无 CLI 侧 HTTP 打点面（non-goal）。

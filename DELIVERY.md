# DELIVERY — tl2422 manifest 漏登记补行（tl2406 随件欠账）

- 日期：2026-12-22
- 分支：`fix-tl2422-manifest-register`（自 main-v2-stable tip `445e56f2d2` 起）
- 任务：tl2406 滚合引入的 `indexStreamWriter.pending` 未登记 tl1652 manifest，
  `TestPendingStateManifestCoversRepository` 确定性红（P2 小块修复；出包167 前必修）。

## 改动清单

| 文件 | 改动 |
|------|------|
| `internal/agent/pending_state_manifest_tl1652.go` | 登记 `indexStreamWriter.pending`（dispExplicitDrop），+4 行（3 行注释 + 1 行登记），无其他改动 |

登记判据（为何 dispExplicitDrop）：`pending` 是 tl2406 流式重写器的「尾部空行合帧计数」——
连续空行先计数不落笔，遇非空行统一落、`finish()` 直接丢弃以复现旧 `TrimRight` 尾语义。
写目标是一次性 staging 文件：崩溃即弃、MEMORY.md 原文未动，下次 flush 全量重跑自愈重建；
源数据（盘上 MEMORY.md + 记忆文件）零丢失，非跨进程待落盘态。与已有判例
`coalescer.pending`（事件合帧瞬态）同族。

## 验收读数（隔离 GOCACHE `%TEMP%\gocache-iso-tl2422*`）

| 项 | 结果 |
|----|------|
| 修前红 | `TestPendingStateManifestCoversRepository` FAIL（30.67s），唯一未登记项=`internal\memory\index_flush_tl2406.go indexStreamWriter.pending`，与任务书一致 |
| 修后绿 | 同测试 `ok reasonix/internal/agent`（34.29s；复跑命中缓存 2.20s） |
| internal/memory 全量 | `ok reasonix/internal/memory 278.147s` EXIT=0 |
| internal/agent 全量（串行重跑） | `ok reasonix/internal/agent 747.423s` EXIT=0（-timeout 25m；首跑与 memory 全量同机并发 600.575s 包级默认超时 FAIL＝资源争抢假象，串行复跑证伪） |
| 破坏即红 | 临时移除登记行 → 同测试 FAIL exit 1，报错正是 `+ internal\memory\index_flush_tl2406.go indexStreamWriter.pending`；恢复后转绿。门禁对「移除登记行→必红」成立 |
| repolint（不带 -update） | `repolint: clean (6374 baselined findings, 82 exempted by desktop baseline, 1 exempted by procenum baseline)` EXIT=0 |

注：首版登记注释 5 行触发 repolint essay 超 3 行限制（净超 1 行），压缩为 3 行后绿——
未走 `-update` 抬线通道，净减行方案优先。

## internal/agent 全量读数

- 首跑与 memory 全量同机并发 → 600.575s 包级 10m 默认超时 FAIL＝资源争抢假象（非代码红；
  tl2406 滚合时 agent 全量 EXITCODE=0 在案）。
- 串行重跑（-timeout 25m）→ `ok reasonix/internal/agent 747.423s` EXIT=0。

## 偏差与遗留

- 无代码行为改动（manifest 表纯登记，方向三 durable-at-write 计数=2 不变）。
- 验收口径为串行读数；并发超时为跑法问题，不计入预存红。

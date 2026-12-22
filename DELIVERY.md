# tl2415 交付回执 — sidecarsweep 形态表补登 events-cursor 两形态

- **分支**：`fix-tl2415-sidecar-shapes`
- **基线**：`main-v2-stable` @ `8efba1515d`（滚合 fix-tl2370）
- **工作树**：`github-repo/worktrees/wt-tl2415/`
- **实现 commit**：`713838dcc5a0625d62d4a0ae600693ed9ee40b79`
- **状态**：修复完成，未 merge（按纪律交分支）

## 根因

tl2171/tl2397 把读侧重放断点游标 `<stem>.events-cursor.json` 与
`<stem>.guardian.events-cursor.json` 登记进 `store.SessionSidecarFiles` /
`SessionGuardianSidecarFiles`（随删除链同 commit 生效），但
`internal/sidecarsweep/classify.go` 的 `suffixTable` 未同步登记这两个形态 →
`TestShapeTableCoversStoreConstructors` 把两形态判为 `unrecognized` 落入
`dr.Unknown`，确定性预存红。

## 修法（2 文件，+32 行）

| 文件 | 改动 |
|---|---|
| `internal/sidecarsweep/classify.go` | `suffixTable` 补一行 `{store.SessionEventCursorSuffix, store.SessionEventCursorSuffix, "event-cursor", classData, formStem, false}`（拼写取 store 单一来源常量，非字面量）；同后缀 formStem 经既有 guardian 级联（`<id>.guardian.<kind>`）**一行同时覆盖 master 与 guardian 两形态** |
| `internal/sidecarsweep/scan_test.go` | 新增 `TestEventCursorShapesRegistered`：逐形态断言 `classData/event-cursor`、`owner`、`masterStem`、`moveDefault`（master 与 guardian 级联各一用例） |

## 验收读数

### 1. 修前红（基线 `8efba1515d`，未改代码）
命令：`GOCACHE=%TEMP%\gocache-iso-tl2415 go test ./internal/sidecarsweep -run TestShapeTableCoversStoreConstructors -count=1 -v`

```
scan_test.go:163: 形态表漏接（落入不明）: 20261101-010101.100000000-testmodel.events-cursor.json
scan_test.go:163: 形态表漏接（落入不明）: 20261101-010101.100000000-testmodel.guardian.events-cursor.json
--- FAIL: TestShapeTableCoversStoreConstructors (0.19s)
FAIL	reasonix/internal/sidecarsweep
```

### 2. 修后绿
```
--- PASS: TestShapeTableCoversStoreConstructors (0.57s)
--- PASS: TestEventCursorShapesRegistered (0.00s)
PASS
ok  	reasonix/internal/sidecarsweep	1.838s
```
包级全量：`go test ./internal/sidecarsweep -count=1` → `ok reasonix/internal/sidecarsweep 2.245s`；`go vet ./internal/sidecarsweep` 零诊断。

### 3. 破坏即红对偶
把 `classify.go` 新增的形态表行临时移除（保留新增测试），复跑同两条测试：

```
scan_test.go:163: 形态表漏接（落入不明）: ...testmodel.events-cursor.json
scan_test.go:163: 形态表漏接（落入不明）: ...testmodel.guardian.events-cursor.json
--- FAIL: TestShapeTableCoversStoreConstructors (0.12s)
scan_test.go:187: ...events-cursor.json: class=5 kind="unrecognized", want classData/event-cursor
scan_test.go:187: ...guardian.events-cursor.json: class=5 kind="unrecognized", want classData/event-cursor
--- FAIL: TestEventCursorShapesRegistered (0.00s)
FAIL	reasonix/internal/sidecarsweep
```
恢复该行后两条测试齐绿（读数见 §2）。

### 4. repolint 严格模式（不带 -update）
命令：`go run ./tools/repolint`
```
repolint: clean (6374 baselined findings, 82 exempted by desktop baseline, 1 exempted by procenum baseline)
EXIT=0
```
（初版注释写了 4 行，触发 essay 规则超 3 行浮动注释上限且 classify.go essay 预算已由 package doc 占满 12/12；压到 3 行后干净，无 baseline 抬线。）

## 任务书偏差 / 说明

1. **「两形态」用一行 formStem 覆盖而非两行**：`<stem>.events-cursor.json` 与
   `<stem>.guardian.events-cursor.json` 共享同一 store 常量后缀
   `SessionEventCursorSuffix`，后者由形态表既有 guardian 级联
   （`<id>.guardian.<kind>`）派生 owner/masterStem，与 `.events.jsonl` 等
   同族一行覆盖两形态的先例一致；单行避免同一语义两处登记（双真相源）。
   破坏即红证据 = 去掉该行两形态同时红（§3）。
2. **新增测试** `TestEventCursorShapesRegistered` 为额外回归锚：既有
   `TestShapeTableCoversStoreConstructors` 只判「不落不明/不误报孤儿」，
   新增测试另行钉死两形态的 owner/masterStem/moveDefault 派生，防后续改
   错归属面。

## 遗留

- 无。测试面未改动 store 侧；`internal/store` 无需复跑（仅消费未改动）。

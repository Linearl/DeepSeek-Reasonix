# tl2360 交付说明 · MCP 状态比较覆盖失败原因、授权变化与复制内容

- 分支：`fix-tl2360`（工作树 `github-repo/worktrees/wt-tl2360`）
- 基点：`dbc8124916`（main-v2-stable @ 2026-12-22；任务书行号基准 0534d13562 已过时，符号以最新代码核对无误）
- 提交：`49030c4cef`（5 files changed, 293 insertions(+), 15 deletions(-)）
- 注：归档目录 `./DELIVERY.md` 为 tl2413 已入库历史回执，本件说明另立文件，不覆盖。

## 根因（一句话）

`lib/mcpStatus.ts` 的 `mcpServersSignature` 只拼接 `name:status:runtimeState:availability`，不含 `error` 与 `authStatus`；同名服务连续失败、仅错误原文或授权状态变化时签名不变，`store/mcpStatus.ts` 的 publish 门直接丢弃新快照——失败数仍为 1，但建议弹窗的分类、错误原文详情与复制内容全部停留在第一次失败的旧值。

## 修复（最小改动，单比较入口）

1. `desktop/frontend/src/lib/mcpStatus.ts`：`mcpServersSignature` 替换为显式相等函数 `sameMcpStatusSnapshot(previous, next)`。数组长度 → 按原顺序逐项比较 `name`/`status`/`runtimeState`/`availability`（后两项沿用旧签名的空值归一 `?? ""`）；仅当 `status === "failed"` 再比较 `authStatus` 与完整 `error`（`?? ""` 空值归一与展示回退语义一致；逐字符 `===`，不 trim、不转小写、不比较摘要）；任一差异立即 `return false`。未拼接分隔符、未排序、未深比整对象、未另存错误缓存。
2. `desktop/frontend/src/store/mcpStatus.ts`：publish 门换用 `sameMcpStatusSnapshot(get().servers, next)`。保留非数组处理（`Array.isArray → []`）与 tl1496b 顺序（成功读数先清 `failStreak`/`paused`，再判断内容，相同则不替换 servers）。
3. UI 组件（StatusBar / McpFailureAdvicePopover）零改动：store 替换 servers 后，弹窗按名称保持展开（`detailsFor === server.name`），pre 与 `writeClipboardText` 参数自然携带新原文。

## 先红后绿（红证摘要）

新增测试全部走 `useMcpStatusStore.getState().publish(...)`（旧用例 setState 绕过 publish 无法证明门本身；本件红证打在真实比较入口上）。

- `mcp-status-item.test.tsx` 改动前跑：**38 passed, 4 failed**——4 条红证（同名失败仅换 error 引用未换、入库快照仍旧原文、仅换 authStatus 引用未换、authStatus 撤销引用未换）。
- `mcp-failure-advice.test.tsx` 改动前跑：**59 passed, 9 failed**——9 条红证（分类不刷新、展开详情旧原文、复制参数旧原文、场景 b/c 全链断）。

## 修复后读数（同一命令）

```
node scripts/tsx-test.mjs src/__tests__/mcp-status-item.test.tsx      → 48 passed, 0 failed, 48 total
node scripts/tsx-test.mjs src/__tests__/mcp-failure-advice.test.tsx   → 68 passed, 0 failed, 68 total
node scripts/tsx-test.mjs src/__tests__/poll-bound-sameface.test.tsx  → 27 passed, 0 failed
```

基线 31/48/27 → 48/68/27（mcp-status-item：−2 旧签名测试 + 8 相等函数测试 + 11 publish 区 = 48；advice：+20 DOM 级 = 68）。旧测试保留，无删除语义（57–58 行签名等价测试改写为相等函数等价测试，语义保持）。

## 破坏即红对偶（验收矩阵末行验证）

- 临时去掉 `error` 比较 → mcp-status-item 3 条 error 相关红 + advice 7 条红 ✓
- 临时去掉 `authStatus` 比较 → 恰好仅 authStatus 相关 4 条红（error 相关保持绿，互斥对应性成立）✓
- 轮询保护（2 秒下限、在途复用、连续 3 次失败暂停、聚焦恢复）由 `poll-bound-sameface.test.tsx` 27 项全过保留 ✓

## 验收矩阵逐行对应

| 场景 | 覆盖测试 |
|---|---|
| a `command not found` → `timeout` | mcp-status-item tl2360 区（计数 1、引用改变）+ advice 场景 a（分类 command-unavailable → network、详情与复制均为新原文） |
| `timeout: A` → `timeout: B`（含换行 `:` `\|`） | advice 场景 b（同为 network、逐字符更新、不错误折叠、同名不关闭重开） |
| 原文不变单改 authStatus 再恢复 | mcp-status-item + advice 场景 c（auth 优先、撤销回原建议） |
| 相同内容新数组 / connected 仅无关字段变化 | mcp-status-item 对照两条（引用保持；暂停中恢复读数仍清 paused 与 failStreak） |
| 重排、增删、failed → connected | mcp-status-item reorder 两条 + advice 场景 e（名称排序、计数 2→1、最后一项恢复才收起） |
| 去掉任一新增判断 | 上节破坏即红对偶 |

## 类型与体积

- `pnpm typecheck`：通过（exit 0）。fresh wt 先在独立树 `desktop/` 内 `wails generate module` 生成绑定（未跨树混用）。
- `pnpm test:typecheck`：**29 条基线外诊断为基点预存**（stash 改动后基点同跑同样 29 条），全部集中在 tl2370-progress-card / tl2413-* 六个他人测试文件；本件三个文件新增类型诊断 = **0**。该 29 条为 tl2370/tl2413 合入后基线未随件登记的欠账，归属原任务，不在本件代登记。
- `pnpm build`（check-all-parallel + tsc + vite build + check-bundle-budget）：exit 0，bundle 门全 PASS（改动动态）。
- **bundle 差值（改动前 → 改动后，同命令两次完整 build）**：initial JS gzip 505.0 → 505.0（0）；deferred chunks 935.0 → 935.0（0）；largest initial chunk 267.7 → 267.8（+0.1）；initial raw 2725.7 → 2726.0（+0.3）；largest initial raw 947.0 → 947.2（+0.2）；CSS/zh/zh-TW 全部 0。无抬线、无超预算（最小余量 0.1~0.3 KiB 档全部保持）。
- `repolint`（不带 -update）：clean（6374 baselined, 82 desktop-exempt, 1 procenum-exempt），exit 0。
- 包级回归（test:all 分段，test:typecheck 单独已跑见上）：`test:updater` **5 项 FAIL 为基点预存红**（stash 后基点同跑同样 5 FAIL，崩点 `banner-apply` 空引用；updater-shared-state 与 mcpStatus 零 import 关系，第三笔他人欠账，分列不代修）；其余段见回归日志读数。

## Non-goals 核对

未改 MCP 重连、权限、认证、协议、轮询间隔、管理抽屉布局、国际化与持久化；去重保留（相同内容不刷新）；tl2246 传输重连不在本件；无错误文本进入新增日志/快照文件/遥测（断言仅存在于测试内存）。

## 验证方式标注

前端 DOM 级验证（jsdom + 真实 Zustand store + publish 路径 + clipboard writeText 参数捕获，未写系统剪贴板）。**无桌面实测，不代签装机**；交验建议：受控失败服务两次不同原文失败，观察弹窗分类/详情/复制同步。

## 回退

比较函数与 store 调用方同提交，单 commit revert 即回旧行为（签名拼接语义等价回退）。

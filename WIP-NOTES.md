# WIP-NOTES tl2287 R2（冷恢复锚，2026-12-17）

（本文件上一次内容=tl1902 完结留档，指针仍在：`docs/reasonix/handoff/包152-交付-tl1902-20261213.md`。）

分支 `fix-tl2287r2`，基线 main-v2-stable tip `8f4eda529c`（含 62221ed5f1 系滚合）。**代码零改动**（完成根因定位，尚未动手）。R2 口径唯一源=`tl.py show 2287` body 的「返修增量 R2」段。

## ① 当前进度

- 已读：tl2287 body（R2 段）、R1 滚合 `6b01d0904d` 全 diff、R1 测试 `desktop/frontend/src/__tests__/tl2287-tab-switch-instant-landing.test.tsx`（P1–P7）、`lib/useTranscriptKernel.ts` 全文、`lib/transcriptKernel.ts` replaceSurface/observeNativeScroll/restoreLanding/correctAnchor/scrollToTail 段、`components/Transcript.tsx` restoreLanding 三调用链、`app-shell/TranscriptPaneResidency.tsx`、R1 handoff `docs/reasonix/handoff/包158-交付-tl2287-20261217.md`（§八 D1–D5）。
- **未开始**：代码改写、测试改写、破坏即红用例。下一步按 ③ 执行。

## ② 关键发现（R2 语义改写要点）

1. **单 Transcript 实例模型成立**：`TranscriptPaneResidency.tsx` 文件头自注 NOT ACTIVE 未接线；真实切 tab=单 kernel `replaceSurface`（`transcriptKernel.ts:350`），scroller DOM 复用（scrollTop 带出向遗留值），入向块窗口晚一帧挂载。
2. **replaceSurface 本体已 R2 兼容，不需要改**：`bottomBySession===true → tail+tailLandingPending armed`（=已贴底 tab 原位=底，R1 smooth 豁免保留）；else → storedAnchor（block，读者原位）。R1 的「tail 锚 armed」语义保留，**要删的是下面三条把未贴底 tab 拉底的路径**（同一根因：切面窗口的 viewport 实测把出向遗留 scrollTop/钳制伪影当读者意图）：
   - **路径 a（主嫌疑）：tl1241 measured demotion** `transcriptKernel.ts:610-635`。`anchorValue.kind!=="tail" && isViewportAtBottom(measuredViewport)` → 读者 block 锚降级 tail + **`tailLandingPendingValue=true`（R1 在此 armed）** → 拉底，且 `anchors.set(session, tail)` **把存储的阅读位锚也覆盖掉**（此后每次切回都拉底=用户实测形态）。调用方=hook `restoreLanding`（`useTranscriptKernel.ts:591-613` 传实测几何），三链全在 `Transcript.tsx`：798（surfaceCommitToken paint-ready）/ 825-828（landedSurfaceRef 首帧）/ 830-832（tailRetry）。出向遗留 scrollTop ≥ 入向 maxScroll 时浏览器钳到入向底 → demotion 误触发。**R2 改法：删该 demotion 分支（含 :623 arming 行）**——tl1241 想修的 leak-A 场景在切面恢复路径被 R2 语义反转（tab 自身记忆赢）。
   - **路径 b：tl2017 at-bottom-guard** `transcriptKernel.ts:952-1029`。settleGeometry（`useTranscriptKernel.ts:548-559`）给 restore 事务传 viewport 事实；钳制伪影贴底时 `stickyBottomPinned=true` + `restorePullGuard`（M < scrollTop-4）→ cancel restore + intent→tail + 立即 re-pin 拉底。**R2 改法：把 `surfaceRestoreFirst`（=1088 行 `this.surfaceRestoreKey===active.anchor.blockKey`）计算提前到 guard（992 行）之前，at-bottom-guard 与 park-guard 都加 `!surfaceRestoreFirst` scope**（只豁免切面恢复首笔校正；流式 passive restore 场景 byte 级不变）。注意 1089 行有消费 surfaceRestoreKey 的既有逻辑（`if (surfaceRestoreFirst && viewport) this.surfaceRestoreKey = null`），前移后勿重复消费。
   - **路径 c：tl2131 bottom-park-guard** `transcriptKernel.ts:1039-1068`。同伪影 `parkedNearFloor` → cancel + 重锚到伪影位（位置丢失）。同 b 一起加 scope。
3. **R1 测试 P1–P7 全部 R2 兼容不需改写**（P1/P2 贴底 tab 瞬时落底=R2 保留面；P3 reader 原位已绿但只测了「切面 scrollTop 恰=M」形态——真实链路切面 scrollTop=出向遗留/钳制值，P3 未覆盖）。R1 handoff §八 D4 明确 restoreLanding 未传 viewport 进守卫是裁量过的；R2 改的是 correctAnchor 带 viewport 的路径，不违背。
4. **tl2131 边界（已确认）**：不动 writer.restore 锚位回写/流式 reader-gap-guard/park 腿的流式语义；本件只在「切面恢复首笔」退出两 guard。tl2131 新件 P9（viewport 缺席路径）不涉及。
5. tl1241 测试改写点：`__tests__/tl1241-bottom-landing-fix.test.ts` S2（:120-134「measured-at-bottom demotes stale block anchor to tail」）、S2b（:198 同断言）按 R2 改写为「block 锚赢、恢复原位」；S1（贴底实测）/S2c（无测量不降级）预期不动。tl2017/tl2131 既有测试预期是流式 passive restore 场景，scope 后应仍绿，红了再按 R2 改写并在回执列清单。

## ③ 重启后第一步（按序执行）

1. `git -C github-repo/worktrees/wt-tl2287r2 status --porcelain` 核树净 → 按下述动手，**边做边 commit**。
2. kernel 改写（`desktop/frontend/src/lib/transcriptKernel.ts`）：
   a. 删 restoreLanding measured demotion 分支（610-635）；
   b. correctAnchor：surfaceRestoreFirst 前移，tl2017 at-bottom-guard（992）+ tl2131 bottom-park-guard（1039）加 `!surfaceRestoreFirst`。
3. 测试：tl2287 件新增**破坏即红 P8**：非贴底 tab（scrollTop=M，如 height=10000/M=4000）切走再切回、切面 scrollTop=底（height=10000/top=9500 钳制伪影形态），断言 scrollTop≈M 且 !=bottom、零 `pinTail accepted` 写、intent=reader、`kernel.anchor.kind==="block"`、`tailLandingPending===false`；再补一条切面 scrollTop=任意非底 L 的变体。tl1241 S2/S2b 随语义改写。
4. 跑定向族批：tl2287/tl1241/tl1341/tl1187/tl1204×2/tl2131×2/tl2017/tl1984/transcript-kernel×2/task267/task753/task931 → tsc 门（基线 11 条存量欠账，本件归属 0）→ vite build+check-bundle-budget（前端面改动必跑；zh-TW 线已抬 148.5）。
5. 红证：临时摘 surfaceRestoreFirst scope → P8 应红 → 恢复绿。
6. 回执给协调线：分支+sha+复跑读数+R1/tl1241 测试改写清单。**不自行滚合、不写 tl done**。

## ④ 环境要点

- worktree=`github-repo/worktrees/wt-tl2287r2`（主仓 detached 是旧树假象，一切操作在 wt）。
- 前端单测：`cd desktop/frontend && npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/<file>`，**勿用 vitest**。
- 时敏测试满载偶发红：隔离复跑 ×2 定谳，勿机械重试。
- kernel 私有字段名=`tailLandingPendingValue`（getter `tailLandingPending` 同名会 TS2300，勿改回）。
- tsc 门：`desktop/frontend/scripts/tsc-test-gate.mjs`；bundle 门：`check-bundle-budget.mjs`。

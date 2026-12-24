// Run: node scripts/tsx-test.mjs src/__tests__/tl2442-instant-switch-back.test.ts
//
// tl2442 验收 ③（会话切回落点）—— 切回会话保留阅读位置、不重播历史的
// 入口面回归保护：
//   resident 会话切回跳过导航遮罩（秒切恢复）。1.38.3 合并适配期
//   enqueueTabSwitch 的驻留判定被硬编码 `targetCached = false`（fork helper
//   absent upstream），导致每次切回都罩导航面、驻留内容被遮罩盖住一拍——
//   「切回会话」从秒切退化成等一拍。本契约钉住三件事：
//   ① 硬编码 false 不回潮；
//   ② 遮罩决策消费 itemsForTab 驻留判据（bf2370e47d 语义，经 render 期
//      赋值的 ref 读取，避免不稳定箭头进 useCallback deps）；
//   ③ switchTab 侧的有界信任保留链（tl1518 preserveTargetSurface/
//      preserveCachedHistory + 指纹对账）仍在——遮罩只管「显不显等待面」，
//      内容新鲜度由 hydrate 链独立裁决。
//
// 阅读位置/不重播的机制面由既有族保护（tl1204/tl1341/tl2287 restoreLanding
// 协议 + transcript-store 驻留），本契约不重复。
//
// 破坏即红锚：回填 `targetCached = false` → ①②红；删 itemsForTabRef 赋值 → ②红。

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function section(label: string) {
  process.stdout.write(`\n== ${label}\n`);
}

const here = fileURLToPath(new URL(".", import.meta.url));
const read = (rel: string) => readFileSync(new URL(`../../${rel}`, import.meta.url), "utf8");

const appTsx = read("src/App.tsx");
const controller = read("src/lib/useController.ts");

section("① 硬编码 false 不回潮");
ok(!/const targetCached = false/.test(appTsx),
  "enqueueTabSwitch 无 `targetCached = false` 硬编码");

section("② 遮罩决策消费驻留判据");
ok(appTsx.includes("itemsForTabRef.current(tabId)?.length"),
  "targetCached 经 itemsForTabRef 读目标 tab 驻留行数");
ok(/const itemsForTabRef = useRef\(itemsForTab\);/.test(appTsx)
  && /itemsForTabRef\.current = itemsForTab;/.test(appTsx),
  "itemsForTabRef render 期赋值在场（不稳定箭头不进 useCallback deps）");
ok(appTsx.includes("const masked = !targetCached;"),
  "mask 决策仍由 targetCached 单点驱动");

section("③ 内容新鲜度由 hydrate 链独立裁决（tl1518 有界信任保留）");
ok(controller.includes("const preserveTargetSurface = hasLocalItems || sameSession || adoptUnboundLiveSurface;"),
  "switchTab preserveTargetSurface 有界信任链在场");
ok(controller.includes("const preserveCachedHistory = hasLocalItems || targetResidentInStore;"),
  "preserveCachedHistory（含 transcript store 驻留）在场");
ok(appTsx.includes("itemsForTab,"),
  "控制器 itemsForTab 已在 App 解构（驻留判据的真实来源）");

process.stdout.write(`\ntl2442 instant switch-back: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exitCode = 1;

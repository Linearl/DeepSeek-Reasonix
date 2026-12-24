// Run: node scripts/tsx-test.mjs src/__tests__/tl2442-reduced-motion-scroll.test.ts
//
// tl2442 验收 ④ —— 减动路径统一：9 处直接 `behavior: "smooth"` 滚动全部消费
// 共享减动判断（motion.ts scrollBehavior），系统减动时直接定位、不强制平滑；
// 高亮与定位反馈与滚动档解耦（调用方同步置高亮，两种档位下都保留）。
//
// 现场基线（评估报告 20261223，行号按本分支基线 d5d62a5f3c 核对）：
//   components/ExperimentalLabSection.tsx ×3（组跳转/rail 深链/pane 命中行）
//   components/SettingsPanel.tsx ×2（接入步骤定位 ×2）
//   components/TasklistTaskModal.tsx ×1（正文目录跳转）
//   components/ChannelStreamTools.tsx ×1（流内消息定位，高亮在调用方）
//   components/editors/LineNumberCode.tsx ×2（行定位主路径/估算回退）
//
// 豁免（非缺陷，各自带受控减动分支，不进本契约）：
//   lib/smoothTailFollow.ts —— tl1165 跟随器自带 reduced-motion-instant 退化；
//   lib/transcriptViewportWriter.ts —— landing 写绕过 smooth 门（tl2287）。
//
// 验收矩阵对应行：「系统减动开关两态及运行中切换，逐个触发 9 处和跟随分支 →
// 减动时无强制平滑、平移和多余延时，定位与可见反馈仍在」。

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

// ── 可控 matchMedia 垫片：prefersReducedMotion() 每次调用实时读，运行中
//    切换开关 = 直接翻 reducedMotion 标志（无需 reload）。
let reducedMotion = false;
function installMatchMediaStub() {
  const media = () => ({
    matches: reducedMotion,
    media: "(prefers-reduced-motion: reduce)",
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  });
  (globalThis as { window?: unknown }).window = { matchMedia: media };
}
installMatchMediaStub();

// ── ① motion.ts 导出 scrollBehavior()（软 import：helper 缺席 = 优雅红，
//     不让整件用例 import 崩掉吞掉后续源码契约断言）。
type MotionModule = typeof import("../lib/motion");
let motion: MotionModule | null = null;
let importError = "";
try {
  motion = await import("../lib/motion");
} catch (err) {
  importError = err instanceof Error ? err.message : String(err);
}

section("① scrollBehavior 共享判断存在");
ok(motion !== null && typeof motion?.scrollBehavior === "function",
  `motion.ts exports scrollBehavior()${importError ? ` (import failed: ${importError})` : ""}`);

section("② 系统减动两态与运行中切换（每次滚动实时判定）");
if (motion?.scrollBehavior) {
  reducedMotion = false;
  ok(motion.scrollBehavior() === "smooth", "reduce=off → behavior 'smooth'（正常手感不变）");
  reducedMotion = true;
  ok(motion.scrollBehavior() === "auto", "reduce=on → behavior 'auto'（直接定位，无强制平滑）");
  // 运行中切换：不重载进程，翻标志后下一次调用立即反映新态。
  reducedMotion = false;
  ok(motion.scrollBehavior() === "smooth", "运行中切回 off → 下一次滚动恢复 smooth");
  reducedMotion = true;
  ok(motion.scrollBehavior() === "auto", "运行中切到 on → 下一次滚动立即减动");
  reducedMotion = false;
} else {
  ok(false, "reduce=off → 'smooth'（helper 缺席）");
  ok(false, "reduce=on → 'auto'（helper 缺席）");
  ok(false, "运行中切换两态（helper 缺席）");
  ok(false, "运行中切换到 on（helper 缺席）");
}

// ── ③ 源码契约：9 处调用点消费 scrollBehavior()，且不再出现无条件
//     `behavior: "smooth"` 字面量。新增同形态调用点必须走 helper（count
//     按文件钉总数，新增第 4 处 lab 滚动而不计数 = 红）。
section("③ 9 处滚动调用点统一消费减动判断（源码契约）");
const here = fileURLToPath(new URL(".", import.meta.url));
const readFromRoot = (rel: string) => readFileSync(new URL(`../../${rel}`, import.meta.url), "utf8");

const SITES: Array<{ file: string; count: number; motionImport: string }> = [
  { file: "src/components/ExperimentalLabSection.tsx", count: 3, motionImport: '../lib/motion' },
  { file: "src/components/SettingsPanel.tsx", count: 2, motionImport: '../lib/motion' },
  { file: "src/components/TasklistTaskModal.tsx", count: 1, motionImport: '../lib/motion' },
  { file: "src/components/ChannelStreamTools.tsx", count: 1, motionImport: '../lib/motion' },
  { file: "src/components/editors/LineNumberCode.tsx", count: 2, motionImport: '../../lib/motion' },
];

for (const site of SITES) {
  let src = "";
  try {
    src = readFromRoot(site.file);
  } catch (err) {
    ok(false, `${site.file} readable (${err instanceof Error ? err.message : err})`);
    continue;
  }
  const literalCount = (src.match(/behavior:\s*["']smooth["']/g) ?? []).length;
  const helperCount = (src.match(/scrollBehavior\(\)/g) ?? []).length;
  const imported = src.includes(`from "${site.motionImport}"`) && src.includes("scrollBehavior");
  ok(literalCount === 0, `${site.file} 无无条件 behavior:"smooth" 字面量（现 ${literalCount} 处）`);
  ok(helperCount === site.count, `${site.file} scrollBehavior() 消费 = ${site.count} 处（现 ${helperCount} 处）`);
  ok(imported, `${site.file} 已从 ${site.motionImport} 引入 scrollBehavior`);
}

// ── ④ 豁免件仍自带受控减动分支（非缺陷，防误转）。
section("④ 豁免件自证");
ok(readFromRoot("src/lib/smoothTailFollow.ts").includes("reduced-motion-instant"),
  "smoothTailFollow 保留自身 reduced-motion-instant 退化分支（tl1165，不转 helper）");

process.stdout.write(`\ntl2442 reduced-motion scroll: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exitCode = 1;

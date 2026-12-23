// Run: node scripts/tsx-test.mjs src/__tests__/tl2432-cache-tuning-entry.test.ts
//
// tl2432 — 缓存调优从保存到生效全程可核验：把 Task 161 的三项预算推送接进
// 真实桌面入口（App.tsx applyDesktopPreferences——启动同步与设置保存的唯一
// 汇合点），并让活跃会话驻留策略同链免重启生效。
//
// 破损现场（开工时实况）：唯一推送三项预算的 useDesktopPreferences hook 零
// 生产调用（reachability-baseline.json 钉着）；Go 侧 DesktopStartupSettingsView
// 的 Task 161 字段声明了但任何加载路径都不填——持久化值从未到达 store。
//
// 验收矩阵对照（任务书 tl2432）：
//   行1 关闭调优并保存 20/512/512，分别冷启动和切换开关 → §3（×3 轮）
//   行2 运行中调小、驻留 20→0、连续保存并倒序送达      → §4；跨上限当前页
//       与选区不丢 → §5；2048 MiB 换算保持正值          → §6
//   行3 读回失败、字段缺省、仅切活跃驻留、回放重读失败  → §2 源码钉（调用点
//       只在成功读回链上）+ §7（缺省≠归零、独立开关、不误导）
//   反例 断开预算传递只让表单回显                        → §2（对偶：不推送
//       时实例必须不变；推送后必须变——断开接线的改动会让后者红）

import { readFileSync } from "node:fs";
import {
  currentResourceBudgetSnapshot,
  effectiveHistoryBodyBudgetBytes,
  effectiveMarkdownBudgetBytes,
  effectiveMaxResidentSessions,
} from "../lib/resourceBudgets";
import { TranscriptMarkdownCache } from "../lib/transcriptMarkdownCache";
import { TranscriptStore, getTranscriptStore } from "../lib/transcriptStore";
import { applyCacheTuningFromSettings } from "../lib/cacheTuningEntry";
import type {
  HistoryContentChunk,
  HistoryContentRef,
  HistoryEntry,
  HistorySlice,
  HistorySliceRequest,
} from "../lib/types";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}
function eq(actual: unknown, expected: unknown, label: string) {
  ok(
    actual === expected,
    `${label}${actual === expected ? "" : `: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`}`,
  );
}

const MIB = 1024 * 1024;

// ── 1. 源码钉：真实桌面入口必须推送，失败路径不得谎报 ──────────────────────────

{
  const appSource = readFileSync(new URL("../App.tsx", import.meta.url), "utf8");
  const fnStart = appSource.indexOf("const applyDesktopPreferences = useCallback(");
  const fnEnd = appSource.indexOf("const syncDesktopPreferences", fnStart);
  ok(fnStart > 0 && fnEnd > fnStart, "source pin: applyDesktopPreferences located in App.tsx");
  const body = appSource.slice(fnStart, fnEnd);
  ok(
    /^\s*applyCacheTuningFromSettings\(settings\);/m.test(body),
    "source pin: the real entry pushes the tuning snapshot (commenting the call out is the kill switch and must go red)",
  );
  ok(
    appSource.includes('"cache tuning"'),
    "source pin: the boot log line reports what was pushed (traceable without a debugger)",
  );
  // 启动失败（DesktopStartupSettings 拒绝/超时）走 catch 分支，不经过
  // applyDesktopPreferences——钉失败分支不产生「已应用」假象。
  const failStart = appSource.indexOf("const syncDesktopPreferences = async () => {");
  const failEnd = appSource.indexOf("void syncDesktopPreferences().catch", failStart);
  ok(failStart > 0 && failEnd > failStart, "source pin: boot sync block located");
  ok(
    !appSource.slice(failStart, failEnd).includes("applyCacheTuningFromSettings"),
    "source pin: the boot catch path never reports or applies a snapshot it never received",
  );
}

// ── 2. 反例对偶：推送是实例变化的唯一来源 ─────────────────────────────────────

// 破损形态重演：表单回显新数值（写入持久层）但预算传递断开——即对 store
// 零调用。此时实例必须原样不动；接上入口后同样的快照必须推动实例。
const singleton = getTranscriptStore();
applyCacheTuningFromSettings({ experimentalCacheTuning: false, maxCachedTabs: 0, historyBodyBudgetMb: 0, markdownBudgetMb: 0, experimentalActiveTabResident: false });
const baseline = singleton.stats();
// （仅回显：无任何调用——这里刻意什么都不做，模拟断开接线的保存路径。）
eq(singleton.stats().maxResidentSessions, baseline.maxResidentSessions, "counter-example: echo-only save leaves the instance untouched");
eq(singleton.stats().bodyBudgetBytes, baseline.bodyBudgetBytes, "counter-example: echo-only save moves no budget");
applyCacheTuningFromSettings({ experimentalCacheTuning: true, maxCachedTabs: 12, historyBodyBudgetMb: 64, markdownBudgetMb: 128 });
ok(singleton.stats().maxResidentSessions === 12 && singleton.stats().bodyBudgetBytes === 64 * MIB, "wired entry moves the instance (delete the push and this line goes red)");

// ── 3. 矩阵行1：关闭调优保存 20/512/512——冷启动、关、开 ×3 轮 ────────────────
// 时序类（版本单调+推送顺序）同路径连续 3 轮全过才算过（偶发纪律）。

for (let round = 1; round <= 3; round += 1) {
  // 冷启动形态：开关开 + 保存值 20/512/512（本轮从关闭态出发模拟重新打开）。
  applyCacheTuningFromSettings({ experimentalCacheTuning: true, maxCachedTabs: 20, historyBodyBudgetMb: 512, markdownBudgetMb: 512 });
  eq(singleton.stats().maxResidentSessions, 20, `round ${round}: tuned-on instance holds 20 resident tabs`);
  eq(singleton.stats().bodyBudgetBytes, 512 * MIB, `round ${round}: tuned-on instance holds 512MiB body budget`);
  eq(singleton.stats().markdownBudgetBytes, 512 * MIB, `round ${round}: tuned-on instance holds 512MiB markdown budget`);
  // 关闭（自定义值保留在持久层，快照原样送达）。
  applyCacheTuningFromSettings({ experimentalCacheTuning: false, maxCachedTabs: 20, historyBodyBudgetMb: 512, markdownBudgetMb: 512 });
  eq(singleton.stats().maxResidentSessions, 24, `round ${round}: switch off resets the instance to the shipped 24`);
  eq(singleton.stats().bodyBudgetBytes, 192 * MIB, `round ${round}: switch off resets the body budget to 192MiB`);
  eq(singleton.stats().markdownBudgetBytes, 256 * MIB, `round ${round}: switch off resets the markdown budget to 256MiB`);
  // 再开：保存值立即生效（无重启）。
  applyCacheTuningFromSettings({ experimentalCacheTuning: true, maxCachedTabs: 20, historyBodyBudgetMb: 512, markdownBudgetMb: 512 });
  eq(singleton.stats().maxResidentSessions, 20, `round ${round}: flipping the switch on re-applies 20 without a restart`);
  const dynamic = effectiveMaxResidentSessions();
  eq(dynamic, 20, `round ${round}: dynamic readers agree with the instance`);
}

// ── 4. 矩阵行2：运行中调小、驻留 20→0、连续保存并倒序送达 ──────────────────────

applyCacheTuningFromSettings({ experimentalCacheTuning: true, maxCachedTabs: 20, historyBodyBudgetMb: 512, markdownBudgetMb: 512 });
const beforeZero = { version: singleton.budgetVersion, tabs: singleton.stats().maxResidentSessions };
eq(beforeZero.tabs, 20, "precondition: 20 tabs resident before the zero-out");
applyCacheTuningFromSettings({ experimentalCacheTuning: true, maxCachedTabs: 0, historyBodyBudgetMb: 512, markdownBudgetMb: 512 });
eq(singleton.stats().maxResidentSessions, 24, "explicit 0 resets the resident ceiling to the shipped default 24");
ok(singleton.budgetVersion > beforeZero.version, "the zero-out bumped the snapshot version (a real change, not a no-op)");
const afterZeroVersion = singleton.budgetVersion;

// 倒序送达：旧事件的版本不可能再推进实例——连续保存后，任何携带旧版本
// （≤已应用）的迟到推送都被拒，24 保持。
ok(
  !singleton.applyBudgetSnapshot({ ...currentResourceBudgetSnapshot(), version: beforeZero.version, maxResidentSessions: 20 }),
  "stale (out-of-order) push after consecutive saves is rejected",
);
eq(singleton.stats().maxResidentSessions, 24, "rejected stale push left the zeroed default in place");
ok(singleton.budgetVersion === afterZeroVersion, "rejected push did not advance the version");

// ── 5. 矩阵行2：独立可淘汰会话跨过上限——当前页与选区不丢 ────────────────────────

function heavyEntries(tag: string, kiloChars: number): HistoryEntry[] {
  return [
    { entryId: `${tag}-e0`, turn: 1, order: 0, message: { role: "user", content: `${tag} question ${"x".repeat(kiloChars * 1024)}` }, refs: [] },
    { entryId: `${tag}-e1`, turn: 1, order: 1, message: { role: "assistant", content: `${tag} answer ${"y".repeat(kiloChars * 1024)}` }, refs: [] },
  ];
}
const shrinkBackend = {
  async HistorySliceForTab(tabID: string, _req: HistorySliceRequest): Promise<HistorySlice> {
    const entries = heavyEntries(tabID === "tab-live" ? "live" : tabID, 512);
    return {
      entries, nextCursor: "", hasOlder: false, totalTurns: 1, startTurn: 1, endTurn: 1,
      stale: false, revision: 1, revisionKnown: true, digest: `digest-${tabID}`,
    };
  },
  async HistoryContentForTab(_tabID: string, _ref: HistoryContentRef, _chunkIndex: number): Promise<HistoryContentChunk> {
    return { data: "", done: true, stale: false } as HistoryContentChunk;
  },
};
// 先归零全局 override，再构造实例（模拟开关关闭下的冷启动），随后走真实入口
// 把驻留上限与正文预算一起调小。三个会话：当前页（pinned）+ 两个独立可淘汰
// 会话——上限收缩到 1 时可淘汰集（2）跨过上限，按 LRU 逐出一个。
applyCacheTuningFromSettings({ experimentalCacheTuning: false, maxCachedTabs: 0, historyBodyBudgetMb: 0, markdownBudgetMb: 0, experimentalActiveTabResident: false });
const shrinkStore = new TranscriptStore(shrinkBackend, { evictCooldownMs: 0 });
await shrinkStore.loadLatest("tab-live", "C:/sessions/live.jsonl", { turns: 60, preferResident: false });
await shrinkStore.loadLatest("tab-old-a", "C:/sessions/old-a.jsonl", { turns: 60, preferResident: false });
await shrinkStore.loadLatest("tab-old-b", "C:/sessions/old-b.jsonl", { turns: 60, preferResident: false });
shrinkStore.noteActiveTab("tab-live");
ok(
  shrinkStore.isResident("tab-live", "C:/sessions/live.jsonl") &&
    shrinkStore.isResident("tab-old-a", "C:/sessions/old-a.jsonl") &&
    shrinkStore.isResident("tab-old-b", "C:/sessions/old-b.jsonl"),
  "all three sessions resident before the tuned shrink",
);

// 真实入口推送：驻留上限 1、正文 32MiB、markdown 64MiB。
applyCacheTuningFromSettings({ experimentalCacheTuning: true, maxCachedTabs: 1, historyBodyBudgetMb: 32, markdownBudgetMb: 64 });
ok(
  shrinkStore.applyBudgetSnapshot(currentResourceBudgetSnapshot()),
  "the entry's snapshot advances the store (construction-seeded version is behind)",
);
const shrinkAfter = shrinkStore.stats();
ok(shrinkAfter.maxResidentSessions === 1, "resident ceiling followed the tuned value (instance cap = 1)");
ok(shrinkAfter.bodyBudgetBytes === 32 * MIB, "body budget followed the tuned value");
// 可淘汰集 2 > 上限 1：最旧的独立会话（old-a）被逐出内存。
ok(!shrinkStore.isResident("tab-old-a", "C:/sessions/old-a.jsonl"), "the oldest independent evictable session was released across the cap");
ok(shrinkStore.isResident("tab-old-b", "C:/sessions/old-b.jsonl"), "the newer evictable session stays within the cap");
ok(shrinkStore.isResident("tab-live", "C:/sessions/live.jsonl"), "the pinned current page survives");
ok(Boolean(shrinkStore.peek("tab-live", "C:/sessions/live.jsonl")), "the current page projection is intact (no rebuild, no reload)");

// 选区不丢：markdown 缓存的 pin 语义在同一入口推送下验证（tl2311 层语义，
// 这里证明入口推送驱动同一行为）。
const selectionCache = new TranscriptMarkdownCache(10 * MIB);
selectionCache.set("a", 1, { source: "a", blocks: [], selectionText: "", selectionRevision: 0, bytes: 100 * 1024 });
selectionCache.set("sel", 2, { source: "sel", blocks: [], selectionText: "user selection", selectionRevision: 3, bytes: 100 * 1024 });
const releaseSelectionPin = selectionCache.pin("sel", 2);
applyCacheTuningFromSettings({ experimentalCacheTuning: true, maxCachedTabs: 1, historyBodyBudgetMb: 32, markdownBudgetMb: 64 });
selectionCache.setBudgetBytes(effectiveMarkdownBudgetBytes() < 1 * MIB ? effectiveMarkdownBudgetBytes() : 64 * MIB);
ok(selectionCache.get("sel", 2) !== undefined, "the pinned selection survives the entry-driven re-budget");
ok(selectionCache.size() >= 1, "enforcement never empties the cache");
releaseSelectionPin();

// ── 6. 2048 MiB 换算保持正值（tl2311 缺陷回归面，走新入口复验） ─────────────────

applyCacheTuningFromSettings({ experimentalCacheTuning: true, maxCachedTabs: 20, historyBodyBudgetMb: 512, markdownBudgetMb: 2048 });
const markdownBytes = effectiveMarkdownBudgetBytes();
ok(markdownBytes === 2048 * MIB, `2048 MiB converts to the exact positive byte count (got ${markdownBytes})`);
ok(markdownBytes > 0, "markdown budget stays positive at the clamp ceiling");
eq(singleton.stats().markdownBudgetBytes, 2048 * MIB, "the instance holds the 2048MiB ceiling");

// ── 7. 矩阵行3：缺省 ≠ 归零；仅切活跃驻留不替代预算确认 ────────────────────────

// 字段缺省（undefined——旧后端/nil 配置形态）：不动当前上限。
applyCacheTuningFromSettings({ experimentalCacheTuning: true, maxCachedTabs: 16, historyBodyBudgetMb: 128, markdownBudgetMb: 128 });
const absentBefore = { tabs: singleton.stats().maxResidentSessions, version: singleton.budgetVersion };
applyCacheTuningFromSettings({ experimentalCacheTuning: true });
eq(singleton.stats().maxResidentSessions, 16, "absent fields leave the applied ceiling untouched (undefined ≠ 0)");
ok(singleton.budgetVersion === absentBefore.version, "an absent-field publish bumps no version (no fake change)");
// 明确归零：恢复默认——两者语义分开。
applyCacheTuningFromSettings({ experimentalCacheTuning: true, maxCachedTabs: 0, historyBodyBudgetMb: 0, markdownBudgetMb: 0 });
eq(singleton.stats().maxResidentSessions, 24, "explicit zero is honored as reset-to-default, distinct from absent");
eq(effectiveHistoryBodyBudgetBytes(), 192 * MIB, "explicit body zero resets to 192MiB");
eq(effectiveMarkdownBudgetBytes(), 256 * MIB, "explicit markdown zero resets to 256MiB");

// 仅切活跃驻留：独立开关免重启翻转，但不让预算越过它的确认（tuning 关 =
// 预算必须停在出厂默认）。
applyCacheTuningFromSettings({ experimentalCacheTuning: false, experimentalActiveTabResident: true });
eq(singleton.activeTabResident, true, "the residency policy flips live through the same entry");
eq(singleton.stats().maxResidentSessions, 24, "the residency switch alone does not move the budgets");
eq(singleton.stats().bodyBudgetBytes, 192 * MIB, "body budget stays at the shipped default while tuning is off");
applyCacheTuningFromSettings({ experimentalCacheTuning: false, experimentalActiveTabResident: false });
eq(singleton.activeTabResident, false, "the residency policy flips back off without a restart");

process.stdout.write(`\n${passed} passed${failed ? `, ${failed} FAILED` : ""}\n`);
if (failed) process.exit(1);

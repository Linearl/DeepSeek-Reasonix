// Run: tsx src/__tests__/tl2056r1-turn-finalize-stall.test.tsx
// tl2056 R1（回合收尾状态不翻·turn finalize 看门狗）前端面验收。
// 权威源：tl show 2056「返修 R1（20261207 开启，随包143）」章节。
//
// 验收逐条落钉：
//   [追加①] 破坏即红对偶：verdict 判定 + reducer 翻态面逐门钉；去掉看门狗
//            （verdict.fire 恒 false / reducer case 移除）本文件必红（双态
//            实测见交付报告）。
//   [追加②] 正常回合回归：无 stall（工作面已收/统计未到/静默不足）零触发。
//   [追加③] 现场复现路径 DOM 级：stall 翻态后折叠头离开「工作中」
//            （「工作了」过去态）+ transcript 根 data-finalize-stall +
//            工具卡 data-testid="tool-card-unverified"（复用包142 面）。
//   [可选验收已并入] 停止 no-op receipt 消费：reason="stop_receipt" 走同一
//            翻态面 + notice.turnAlreadyEnded 文案在词典。
//   [原③] unknown/unverified 与进行中 DOM 可区分：包142 testid 回归。
//
// 骨架：钉 1-2 直接驱动 reducer/verdict（tl2056-tool-unverified 同款）；
// 钉 3 用 transcript-dom-harness 整树渲染（work-status-running-duration 同款）。

import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/" });
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
try {
  Object.defineProperty(dom.window.navigator, "language", { value: "zh-CN", configurable: true });
} catch {
  /* fall back to en dict */
}

let passed = 0;
let failed = 0;
function ok(cond: boolean, label: string) {
  if (cond) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}
function eq(actual: unknown, expected: unknown, label: string) {
  const match = actual === expected;
  if (!match) process.stdout.write(`        expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
  ok(match, label);
}

const { initialState, reducer, turnWorkingFacesPresent, turnFinalizeStallVerdict, TURN_FINALIZE_STALL_MS } = await import("../lib/useController");
import type { Item, State } from "../lib/useController";
import { tFor, preloadLocale } from "../lib/i18n";
await preloadLocale("zh");
// 模块级 t() 读 currentLocale 镜像（由 LocaleProvider 渲染同步）；钉4 断言
// 不依赖渲染期，直接用显式 locale 翻译器读 zh 词典。
const zhT = tFor("zh");

type ToolItem = Extract<Item, { kind: "tool" }>;

const userText = "干个活";
const userItem = { kind: "user", id: "u-1", text: userText } as Item;
const runningTool = { kind: "tool", id: "t-1", name: "bash", args: "{}", readOnly: false, status: "running" } as Item;
const doneTool = { kind: "tool", id: "t-2", name: "read_file", args: "{}", readOnly: true, status: "done" } as Item;
const streamingAssistant = { kind: "assistant", id: "a-1", text: "", reasoning: "", streaming: true, reasoningComplete: false } as Item;

// 现场（20261207 11:39）两段子路径的公共超集形态：回合已收（activeTurnId 清）
// 但残留 running 工具面——「工作中」仍走表。
function stuckState(extra: Partial<State> = {}): State {
  return {
    ...initialState,
    items: [userItem, runningTool],
    ...extra,
  };
}

function toolOf(s: State, id: string): ToolItem | undefined {
  return s.items.find((it): it is ToolItem => it.kind === "tool" && it.id === id);
}

console.log("\ntl2056r1 turn-finalize stall（返修 R1）");

// ── 钉1：turnWorkingFacesPresent 三层并集（标签真来源）──────────────────────
{
  console.log("\n[1] working faces union（segmentHasRunningWork 同源判定）");
  ok(turnWorkingFacesPresent({ running: true, turnActive: false, live: undefined, items: [] }), "会话级 running 算工作面");
  ok(turnWorkingFacesPresent({ running: false, turnActive: true, live: undefined, items: [] }), "turnActive 算工作面");
  ok(turnWorkingFacesPresent({ running: false, turnActive: false, live: { id: "a-1" } as State["live"], items: [] }), "live assistant 指针算工作面");
  ok(turnWorkingFacesPresent({ running: false, turnActive: false, live: undefined, items: [runningTool] }), "残留 running 工具项算工作面（现场子路径 b）");
  ok(!turnWorkingFacesPresent({ running: false, turnActive: false, live: undefined, items: [doneTool] }), "全部收口后无工作面");
}

// ── 钉2：verdict 判定逐门（破坏即红锚——去掉任一门/去 fire 即红）────────────
{
  console.log("\n[2] turnFinalizeStallVerdict gates");
  const N = TURN_FINALIZE_STALL_MS;
  const now = 10_000_000;
  const quietAt = (ms: number) => now - ms;

  // 会话级卡：本回合统计已到 + 静默 ≥N → fire（现场会话级形态）
  const sessionStuck: State = { ...stuckState({ running: true, turnActive: true, activeTurnId: "t2", completionSummary: { turnId: "t2" } as State["completionSummary"] }) };
  eq(turnFinalizeStallVerdict(sessionStuck, quietAt(N + 1_000), now).fire, true, "会话级卡+本回合统计已到+静默≥N → fire");

  // 残留工作面：回合已收（activeTurnId 清）→ fire（现场子路径 b）
  const transcriptStuck = stuckState();
  eq(turnFinalizeStallVerdict(transcriptStuck, quietAt(N + 1_000), now).fire, true, "回合已收+残留 running 工具+静默≥N → fire");

  // 静默不足
  eq(turnFinalizeStallVerdict(transcriptStuck, quietAt(N - 1_000), now).fire, false, "静默<N 不触发");
  // 无活动戳（无证据不判）
  eq(turnFinalizeStallVerdict(transcriptStuck, 0, now).fire, false, "无活动戳不触发（宁可漏报不误伤）");

  // 假阳性钉：长静默 bash——running 卡但统计还是上一回合的（t1≠t2）→ 不 fire
  const longBash: State = { ...stuckState({ running: true, turnActive: true, activeTurnId: "t2", completionSummary: { turnId: "t1" } as State["completionSummary"] }) };
  eq(turnFinalizeStallVerdict(longBash, quietAt(N * 4), now).fire, false, "统计未到本回合（长静默 bash）静默再久也不触发");

  // 假阳性钉：正常回合刚收完（无工作面）
  eq(turnFinalizeStallVerdict({ ...stuckState(), items: [userItem, doneTool] }, quietAt(N * 4), now).fire, false, "工作面全收口（正常收尾）不触发");

  // 用户门豁免：待用户裁决是合法非 idle
  eq(turnFinalizeStallVerdict({ ...stuckState(), approval: { tool: "bash" } as State["approval"] }, quietAt(N * 4), now).fire, false, "approval 挂起不触发");
  eq(turnFinalizeStallVerdict({ ...stuckState(), ask: { id: "q1" } as State["ask"] }, quietAt(N * 4), now).fire, false, "ask 挂起不触发");
  eq(turnFinalizeStallVerdict({ ...stuckState(), pendingPrompt: true }, quietAt(N * 4), now).fire, false, "pendingPrompt 不触发");
  eq(turnFinalizeStallVerdict({ ...stuckState(), cancelRequested: true }, quietAt(N * 4), now).fire, false, "cancelRequested（停止流程自持）不触发");
}

// ── 钉3：reducer 翻态面（sweep 与 stop_receipt 同一条路径）───────────────────
{
  console.log("\n[3] reducer turn_finalize_stall");
  const stuck = stuckState({ running: false, turnActive: false, activeTurnId: undefined, live: { id: "a-1" } as State["live"] });
  const stuckItems = [...stuck.items, streamingAssistant];

  const flipped = reducer({ ...stuck, items: stuckItems }, { type: "turn_finalize_stall", reason: "sweep" });
  eq(flipped.finalizeStall, true, "翻态后 episode 标记挂上");
  eq(flipped.running, false, "running 翻 false");
  eq(flipped.turnActive, false, "turnActive 翻 false");
  eq(flipped.cancellable, false, "cancellable 翻 false");
  eq(flipped.live, undefined, "live 指针解除");
  eq(flipped.currentAssistant, undefined, "currentAssistant 清除");
  const flippedTool = toolOf(flipped, "t-1");
  eq(flippedTool?.status, "unverified", "running 工具项翻 unverified（复用包142「结果待核验」面）");
  const settledAssistant = flipped.items.find((it) => it.kind === "assistant") as Extract<Item, { kind: "assistant" }> | undefined;
  eq(settledAssistant?.streaming, false, "流式 assistant 置结算（streaming=false）");
  eq(settledAssistant?.reasoningComplete, true, "流式 assistant 置结算（reasoningComplete=true）");

  // 幂等：翻态后工作面消失，二次 dispatch 返回同一引用（零打扰）
  eq(reducer(flipped, { type: "turn_finalize_stall", reason: "sweep" }), flipped, "二次 dispatch 幂等（同一引用）");

  // 用户门 reducer 侧再守一道
  const gated = stuckState({ approval: { tool: "bash" } as State["approval"] });
  eq(reducer(gated, { type: "turn_finalize_stall" }), gated, "approval 挂起 reducer 不翻");
  const cancelling = stuckState({ cancelRequested: true });
  eq(reducer(cancelling, { type: "turn_finalize_stall" }), cancelling, "cancelRequested reducer 不翻（停止流程自持）");

  // 可选验收已并入：stop_receipt 走同一翻态面
  const viaStop = reducer(stuckState(), { type: "turn_finalize_stall", reason: "stop_receipt" });
  eq(viaStop.finalizeStall, true, "stop_receipt 路径同样翻态");
  eq(toolOf(viaStop, "t-1")?.status, "unverified", "stop_receipt 路径工具项同样翻 unverified");

  // episode 清除：新回合开始
  const nextTurn = reducer(viaStop, { type: "event", e: { kind: "turn_started", turnId: "t3" } } as Parameters<typeof reducer>[1]);
  eq(nextTurn.finalizeStall, undefined, "turn_started 清除 stall 标记");
  eq(nextTurn.running, true, "turn_started 正常起跑（回归）");
}

// ── 钉4：可选项文案在词典（stop no-op receipt 的「回合已结束」反馈）──────────
{
  console.log("\n[4] locale notice.turnAlreadyEnded");
  const text = zhT("notice.turnAlreadyEnded");
  ok(typeof text === "string" && text.length > 0 && text !== "notice.turnAlreadyEnded", "zh 词典有 notice.turnAlreadyEnded（回合已结束反馈）");
  ok((text as string).includes("回合已结束"), "文案含「回合已结束」");
}

// ── 钉5：DOM 级（现场复现路径闭环）──────────────────────────────────────────
{
  console.log("\n[5] DOM：翻态后离开「工作中」+ data-finalize-stall + 待核验徽标");
  const { createTranscriptHarness } = await import("./transcript-dom-harness");
  type Harness = Awaited<ReturnType<typeof createTranscriptHarness>>;
  const readyZh = async (h: Harness, key: string) => {
    // Each harness owns an SSR module graph separate from the Node dictionary above.
    Object.defineProperty(h.dom.window.navigator, "language", { value: "zh-CN", configurable: true });
    const locale = await h.loadModule<typeof import("../lib/i18n")>("/src/lib/i18n.tsx");
    eq(locale.detectLocale(""), "zh", `${key} 会话画面使用简体中文`);
    await locale.preloadLocale("zh");
    const markdown = await h.loadModule<typeof import("../components/Markdown")>("/src/components/Markdown.tsx");
    await markdown.preloadMarkdownHistory();
    await h.loadModule("/src/components/ImageViewer.tsx");
    await h.loadModule("/src/components/TranscriptQuestionNavigator.tsx");
  };
  const header = async (h: Harness) => {
    const label = () => h.container.querySelector(".turn-collapse__label")?.textContent?.trim() ?? "";
    await h.waitFor(() => Boolean(label()) && !label().includes("transcript."), "折叠头显示已翻译的文字");
    return label();
  };

  // 三组共用同一份 Vite 模块图。用 React key 分开挂载，检查真实根节点已替换，
  // 避免把上一组残留的标题或空白画面当成本组结果。
  const harness = await createTranscriptHarness();
  const mount = async (key: string, items: Item[], props: { running: boolean; finalizeStall?: boolean }) => {
    const previous = harness.container.querySelector(".transcript-shell");
    await readyZh(harness, key);
    await harness.render(items, { key, ...props });
    await harness.waitFor(() => {
      const current = harness.container.querySelector(".transcript-shell");
      return !!current && current !== previous && !!current.textContent?.includes(userText);
    }, `${key} 组独立挂载并显示用户消息`);
  };
  try {
    // 对照组（stall 前）：running 工具 + running=true → 折叠头「工作中」
    await mount("running", [userItem, runningTool], { running: true });
    const runningLabel = await header(harness);
    ok(runningLabel.includes("工作中") && !runningLabel.includes("已工作") && !runningLabel.includes("工作了"),
      `对照组应显示「工作中」，实际为「${runningLabel}」`);
    eq(harness.container.querySelector("[data-finalize-stall]"), null, "对照组：无 data-finalize-stall 根锚");
    eq(harness.container.querySelector('[data-testid="tool-card-unverified"]'), null, "对照组：无待核验徽标");

    // 实验组（stall 翻态后）：unverified 工具 + finalizeStall → 「已工作」+根锚+徽标
    const flippedItems: Item[] = [userItem, { ...runningTool, status: "unverified" } as Item, doneTool];
    await mount("stalled", flippedItems, { running: false, finalizeStall: true });
    const label = await header(harness);
    ok(!label.includes("工作中"), "实验组：折叠头不再渲染「工作中」（误导解除）");
    ok(label.includes("已工作"), `实验组应显示「已工作」，实际为「${label}」`);
    ok(harness.container.querySelector(".transcript-shell[data-finalize-stall='true']") !== null, "实验组：transcript 根 data-finalize-stall=true（DOM 级证据锚）");
    ok(harness.container.querySelector('[data-testid="tool-card-unverified"]') !== null, "实验组：工具卡渲染「结果待核验」徽标（包142 面复用）");

    // 正常回归组：done 工具 + 无 stall → 无锚无徽标（追加②零新 UI）
    await mount("done", [userItem, doneTool], { running: false });
    eq(harness.container.querySelector("[data-finalize-stall]"), null, "正常回归：无 stall 无根锚");
    eq(harness.container.querySelector('[data-testid="tool-card-unverified"]'), null, "正常回归：无待核验徽标");
  } finally {
    await harness.unmount();
    await harness.close();
  }
}

console.log(`\n${passed} passed, ${failed} failed`);
process.exit(failed > 0 ? 1 : 0);
